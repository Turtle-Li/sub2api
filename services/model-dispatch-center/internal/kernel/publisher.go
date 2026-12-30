package kernel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/feishu"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

type Notify interface {
	Alert(context.Context, string) error
	Card(context.Context, plugin.Proposal, plugin.Plan) error
}

type Kernel struct {
	RequireRecovery     bool
	reconciled          atomic.Bool
	activeApprovals     atomic.Int64
	once                sync.Once
	wake                chan struct{}
	DelistConfirmWindow time.Duration
	PollRetryDelays     []time.Duration
	DailyAuditEnabled   bool
	DailyAuditHour      int
	Workers             *sync.WaitGroup
	publishing          sync.Mutex
	DB                  *store.Store
	Main                *mainclient.Client
	Sources             map[string]plugin.Source
	Notify              Notify
	Mode                string
	Samples             string
}

func (k *Kernel) Ready() bool {
	return k.Main.Ready() && (!k.RequireRecovery || k.reconciled.Load())
}

func (k *Kernel) alert(ctx context.Context, text string) {
	if e := k.incident(ctx, "", "", text); e != nil {
		log.Print("alert persistence failed")
	}
}

func (k *Kernel) automatic(p plugin.Proposal) bool {
	return k.Mode == "l1" && p.Domain == "video.cc" && p.Action == "update_price" && p.Risk == plugin.L1 && k.Main.L1() && k.DB.Automatic(p.Domain, time.Now())
}

func (k *Kernel) autoUnavailable(p plugin.Proposal) bool {
	return p.Domain == "video.cc" && (p.Action == "delist_model" || p.Action == "upsert_model" && p.PureArchive && len(p.RetailTiers) == 0)
}

func (k *Kernel) events() chan struct{} {
	k.once.Do(func() { k.wake = make(chan struct{}, 1) })
	return k.wake
}
func (k *Kernel) signal() {
	select {
	case k.events() <- struct{}{}:
	default:
	}
}

type stopped string

func (s stopped) Error() string { return string(s) }

func (k *Kernel) stop(ctx context.Context, p plugin.Proposal, from, to, why string) error {
	return k.stopWithDelay(ctx, p, from, to, why, 0)
}

func (k *Kernel) stopWithDelay(ctx context.Context, p plugin.Proposal, from, to, why string, delay time.Duration) error {
	if err := k.DB.StopWithPolicy(p.ID, from, to, why, p.IntentID, delay, p.AIBlocked); err != nil {
		return err
	}
	k.signal()
	if from != "draft" && p.BatchID != "" {
		return stopped(why)
	}
	if to == "blocked_policy" || to == "quarantined_financial" || to == "retry_wait" && from == "draft" {
		if e := k.incident(ctx, p.Domain+":"+p.Observations[0].Model+":policy", plugin.Hash(plugin.JSON(p.Observations))+why, fmt.Sprintf("模型 %s：%s", p.Observations[0].Model, why)); e != nil {
			return e
		}
		return stopped(why)
	}
	if to != "retry_wait" && to != "stale" && !(to == "withdrawn" && k.autoUnavailable(p)) {
		k.alert(ctx, fmt.Sprintf("模型 %s：%s", p.Observations[0].Model, why))
	}
	return stopped(why)
}

func (k *Kernel) failure(ctx context.Context, p plugin.Proposal, from string, err error) error {
	switch {
	case errors.Is(err, mainclient.ErrRevision):
		return k.stop(ctx, p, from, "stale", "主站版本已更新，重新规划。")
	case errors.Is(err, mainclient.ErrDelist):
		return k.stop(ctx, p, from, "withdrawn", "下架依据已失效，模型可能已恢复，已撤销下架申请。")
	case errors.Is(err, mainclient.ErrPaused):
		return k.stop(ctx, p, from, "retry_wait", "租约切换中，重新获取后再规划。")
	}
	var refusal *mainclient.Refusal
	if from == "applying" && errors.As(err, &refusal) && (refusal.Reason == "APPLY_ROLLBACK_FAILED" || refusal.Reason == "ROLLBACK_FAILED") {
		return k.rollbackFailed(ctx, store.Attempt{P: p, State: from})
	}
	if errors.As(err, &refusal) && refusal.HTTP >= 400 && refusal.HTTP < 500 && refusal.HTTP != 429 && refusal.HTTP != 408 && refusal.Reason != "VERIFY_PENDING" {
		if refusal.Reason == "PLAN_MISMATCH" {
			return k.stop(ctx, p, from, "stale", "审批依据已更新。")
		}
		if (k.autoUnavailable(p) || p.Cleanup()) && (refusal.Reason == "TIER_SHRINK_EVIDENCE_STALE" || refusal.Reason == "ARCHIVE_EVIDENCE_STALE") {
			return k.stop(ctx, p, from, "stale", "上游缺失证据已变化，暂停本次操作。")
		}
		if financialBlocker(refusal.Reason) {
			return k.stop(ctx, p, from, "quarantined_financial", k.planReason(p, refusal.Reason, ""))
		}
		if strings.Contains(refusal.Reason, "cooldown") || refusal.Reason == "CATALOG_UNAVAILABLE" || refusal.Reason == "TIER_SHRINK_EVIDENCE_STALE" {
			return k.stopForCoreCooldown(ctx, p, from, k.planReason(p, refusal.Reason, ""), refusal.Reason)
		}
		return k.stop(ctx, p, from, "blocked_policy", k.planReason(p, refusal.Reason, ""))
	}
	if from == "applying" {
		if e := k.DB.Move(p.ID, from, "apply_unknown"); e != nil {
			return e
		}
		return err
	}
	return k.stop(ctx, p, from, "retry_wait", "主站暂不可用，稍后自动重试。")
}

func (k *Kernel) deferProposal(ctx context.Context, id int64, p plugin.Proposal) error {
	if len(p.QuarantinedSKUs) > 0 {
		if p.Domain != "video.cc" || len(p.Observations) == 0 {
			return store.Conflict
		}
		model := p.Observations[0].Model
		fresh, err := k.DB.RecordSpikeQuarantines(p.Domain, model, p.Observations, p.QuarantinedSKUs, p.Reason, time.Now())
		if err != nil {
			return err
		}
		if len(fresh) > 0 {
			k.alert(ctx, fmt.Sprintf("模型 %s：继续隔离暴涨/归档通道 %s。AI 判断：%s。若后续上游降价或规格变化将自动重新评估。", model, strings.Join(fresh, "、"), p.Reason))
		}
	}
	if id == 0 {
		return nil
	}
	if p.HoldUntilChange {
		return k.DB.HoldDeferred(id, p.Reason)
	}
	return k.DB.Defer(id, p.Reason, 24*time.Hour)
}

func (k *Kernel) Publish(ctx context.Context, p plugin.Proposal, c plugin.MainCatalog) error {
	return k.publish(ctx, p, c, true)
}

func financialBlocker(codes string) bool {
	return strings.Contains(codes, "floor") || strings.Contains(codes, "negative_margin")
}

func cooldownDelay(codes string) time.Duration {
	switch {
	case strings.Contains(codes, "price_decrease_cooldown"):
		return 6 * time.Hour
	case strings.Contains(codes, "price_change_cooldown"):
		return 2 * time.Hour
	default:
		return 0
	}
}

func (k *Kernel) stopForCoreCooldown(ctx context.Context, p plugin.Proposal, from, why, codes string) error {
	delay := cooldownDelay(codes)
	if delay > 0 {
		remaining, err := k.DB.RemainingCooldown(p, time.Now(), strings.Contains(codes, "price_decrease_cooldown"))
		if err != nil {
			return err
		}
		if remaining > 0 {
			delay = remaining
		}
	}
	return k.stopWithDelay(ctx, p, from, "retry_wait", why, delay)
}

func (k *Kernel) publish(ctx context.Context, p plugin.Proposal, c plugin.MainCatalog, canStrip bool) error {
	if !k.Ready() || c.Site != k.Main.Site() {
		return mainclient.ErrPaused
	}
	src := k.Sources[p.Domain]
	if src == nil || len(p.Observations) == 0 {
		return store.Conflict
	}
	if p.Deferred {
		return k.deferProposal(ctx, p.IntentID, p)
	}
	p.ID = "prop_" + plugin.ID()
	p.Risk = max(src.Classify(p), p.Risk)
	p.Mode = "l2"
	if k.automatic(p) {
		p.BatchID = ""
		p.Mode = "l1"
	}
	now := time.Now().UTC()
	// Both the local gate (no draft yet) and Core can discover a cooldown.
	cooldown := func(codes string, localDelay time.Duration) error {
		drafted := localDelay == 0
		why := k.planReason(p, codes, c.Revision)
		if fallback, ok := src.(plugin.CooldownFallback); ok && canStrip {
			if alt, changed := fallback.StripOptionalDecreases(p, c); changed {
				if drafted {
					if err := k.DB.Transition(p.ID, "draft", "stale", why); err != nil {
						return err
					}
				}
				alt.IntentID, alt.BatchID, alt.Remediated = p.IntentID, p.BatchID, true
				return k.publish(ctx, alt, c, false)
			}
		}
		if drafted {
			return k.stopForCoreCooldown(ctx, p, "draft", why, codes)
		}
		if p.IntentID == 0 {
			return store.Conflict
		}
		if err := k.DB.Defer(p.IntentID, why, localDelay); err != nil {
			return err
		}
		return stopped(why)
	}
	if code, delay, e := k.DB.DraftWithCooldown(p, now); e != nil {
		if code != "" {
			return cooldown(code, delay)
		}
		return e
	}
	if p.Risk >= plugin.L3 {
		why := p.Reason
		if why == "" {
			why = p.Summary
		}
		if why == "" {
			why = "高风险观测，SKU " + p.Observations[0].SKU + " 无法自动确认。"
		}
		if p.Kind == "财务隔离" {
			return k.stop(ctx, p, "draft", "quarantined_financial", why)
		}
		return k.stop(ctx, p, "draft", "blocked_policy", why)
	}
	path, body, e := src.PlanRequest(p, c.Site)
	if e != nil {
		return k.failure(ctx, p, "draft", e)
	}
	v, e := k.Main.Plan(ctx, path, body)
	if e != nil {
		var refusal *mainclient.Refusal
		if errors.As(e, &refusal) && refusal.HTTP >= 400 && refusal.HTTP < 500 && !financialBlocker(refusal.Reason) && cooldownDelay(refusal.Reason) > 0 {
			return cooldown(refusal.Reason, 0)
		}
		return k.failure(ctx, p, "draft", e)
	}
	if !k.Main.Ready() {
		return k.failure(ctx, p, "draft", mainclient.ErrPaused)
	}
	if maxTime := now.Add(plugin.ApprovalTTL); v.Expires.After(maxTime) {
		v.Expires = maxTime
	}
	var rev struct {
		Revision string `json:"registry_revision_id"`
		Pointer  *int64 `json:"pointer_version"`
	}
	if e = json.Unmarshal(v.Revisions, &rev); e != nil || rev.Pointer == nil || v.Site != c.Site || v.Domain != p.Domain || v.ID == "" || v.Hash == "" || !time.Now().Before(v.Expires) {
		return k.stop(ctx, p, "draft", "retry_wait", "主站方案不完整或已过期。")
	}
	reasons := string(plugin.JSON([]any{v.Blockers, v.Errors}))
	if (k.autoUnavailable(p) || p.Cleanup()) && (strings.Contains(reasons, "TIER_SHRINK_EVIDENCE_STALE") || strings.Contains(reasons, "ARCHIVE_EVIDENCE_STALE") || strings.Contains(reasons, "DELIST_EVIDENCE_STALE")) {
		return k.stop(ctx, p, "draft", "stale", "上游缺失证据已变化，暂停本次操作。")
	}
	if strings.Contains(reasons, "DELIST_EVIDENCE_STALE") {
		return k.failure(ctx, p, "draft", mainclient.ErrDelist)
	}
	if rev.Revision != c.Revision || *rev.Pointer != c.Pointer || strings.Contains(reasons, "REVISION_CONFLICT") {
		return k.failure(ctx, p, "draft", mainclient.ErrRevision)
	}
	tryRemediate := func(failure string) (bool, string, error) {
		if p.Remediated {
			return false, "", nil
		}
		rem, ok := src.(plugin.Remediator)
		if !ok {
			return false, "", nil
		}
		alt, fixed, rerr := rem.Remediate(ctx, p.Observations, c, p, failure)
		p.AIBlocked = !fixed && alt.AIBlocked
		if rerr != nil {
			return false, fmt.Sprintf("AI 自愈调用失败：%s", rerr.Error()), nil
		}
		if !fixed {
			return false, alt.Reason, nil
		}
		if alt.Deferred {
			if e := k.DB.Transition(p.ID, "draft", "stale", alt.Reason); e != nil {
				return true, "", e
			}
			if e := k.deferProposal(ctx, p.IntentID, alt); e != nil {
				return true, "", e
			}
			return true, "", stopped(alt.Reason)
		}
		if e := k.DB.Transition(p.ID, "draft", "stale", "已触发 AI 自愈重构方案"); e != nil {
			return true, "", e
		}
		alt.IntentID = p.IntentID
		alt.BatchID = p.BatchID
		alt.Remediated = true
		alt.AIBlocked = true
		return true, "", k.publish(ctx, alt, c, canStrip)
	}
	if !v.Dry || !v.Gate.OK || len(v.Blockers) > 0 || len(v.Errors) > 0 || v.Risk != "L1" && v.Risk != "L2" {
		switch {
		case strings.Contains(reasons, "TIER_SHRINK_EVIDENCE_STALE"):
			return k.stop(ctx, p, "draft", "retry_wait", k.planReason(p, reasons, c.Revision))
		case financialBlocker(reasons):
			why := k.planReason(p, reasons, c.Revision)
			if handled, diag, rerr := tryRemediate(why + " (" + reasons + ")"); handled {
				return rerr
			} else if diag != "" {
				why += "（" + diag + "）"
			}
			return k.stop(ctx, p, "draft", "quarantined_financial", why)
		case cooldownDelay(reasons) > 0:
			return cooldown(reasons, 0)
		case strings.Contains(reasons, "CATALOG_UNAVAILABLE") || strings.Contains(reasons, "cooldown") || strings.Contains(reasons, "route_temporarily"):
			return k.stop(ctx, p, "draft", "retry_wait", k.planReason(p, reasons, c.Revision))
		default:
			why := k.planReason(p, reasons, c.Revision)
			if v.Gate.OK && !strings.Contains(reasons, "CAPABILITY_GATE_BLOCKED") {
				if handled, diag, rerr := tryRemediate(why + " (" + reasons + ")"); handled {
					return rerr
				} else if diag != "" {
					why += "（" + diag + "）"
				}
			}
			return k.stop(ctx, p, "draft", "blocked_policy", why)
		}
	}
	if err := src.CheckPlan(p, v.Factor); err != nil {
		why := fmt.Sprintf("%s 价卡未通过 %s 倍率下的 30%% 加价地板或授权校验。", p.Observations[0].Tier, v.Factor)
		if handled, diag, rerr := tryRemediate(why); handled {
			return rerr
		} else if diag != "" {
			why += "（" + diag + "）"
		}
		return k.stop(ctx, p, "draft", "quarantined_financial", why)
	}
	if validator, ok := src.(interface {
		ValidateRevisions(plugin.Proposal, plugin.Plan) bool
	}); ok && !validator.ValidateRevisions(p, v) {
		return k.stop(ctx, p, "draft", "blocked_policy", "分组版本或主渠道校验不一致。")
	}
	if e = k.DB.Planned(p.ID, v); e != nil {
		return e
	}
	if p.Mode == "l1" && k.automatic(p) && v.Eligible && v.Risk == "L1" {
		return k.apply(ctx, p, v, nil, "planned")
	}
	if k.autoUnavailable(p) {
		if p.BatchID != "" {
			p.BatchID = ""
			if _, err := k.DB.Exec("UPDATE proposals SET batch_id=NULL WHERE id=?", p.ID); err != nil {
				return err
			}
		}
		ref := &plugin.Approval{Channel: "auto_unavailable", Who: "system", At: time.Now().UTC(), ID: "auto_" + p.ID}
		return k.apply(ctx, p, v, ref, "planned")
	}
	if r := collection(ctx); r != nil {
		if p.BatchID == "" {
			p.BatchID = r.ID
			if _, err := k.DB.Exec("UPDATE proposals SET batch_id=? WHERE id=?", p.BatchID, p.ID); err != nil {
				return err
			}
		}
		r.Items = append(r.Items, store.BatchItem{P: p, V: v, State: "pending"})
		return nil
	}
	return k.single(ctx, p, v)
}
func (k *Kernel) single(ctx context.Context, p plugin.Proposal, v plugin.Plan) error {
	var snapshot []byte
	if fs, ok := k.Notify.(*feishu.Service); ok {
		snapshot = fs.Snapshot(p, v)
	} else {
		snapshot = plugin.JSON(store.Attempt{P: p, V: v})
	}
	var alertIDs []string
	if b := collection(ctx); b != nil {
		alertIDs = b.AlertIDs
	}
	if e := k.DB.QueueCard(p.ID, v.ID, snapshot, alertIDs...); e != nil {
		return e
	}
	return k.flush(ctx)
}

func (k *Kernel) flush(ctx context.Context) error {
	for k.Main.Ready() {
		id, raw, e := k.DB.Outbox(ctx)
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		var msg string
		if fs, ok := k.Notify.(*feishu.Service); ok {
			msg, e = fs.Deliver(ctx, id, raw)
		} else {
			var a store.Attempt
			if e = json.Unmarshal(raw, &a); e == nil {
				e = k.Notify.Card(ctx, a.P, a.V)
			}
		}
		if err := k.DB.Delivered(id, msg, e == nil); err != nil {
			return err
		}
		if e != nil {
			return e
		}
	}
	return mainclient.ErrPaused
}

func decision(a store.Attempt) error {
	switch a.State {
	case "approved", "applying", "applied", "apply_unknown", "verified":
		return feishu.AlreadyApproved
	case "rejected":
		return feishu.AlreadyRejected
	case "expired":
		return feishu.Expired
	case "pending_approval":
		if a.Expired || !time.Now().Before(a.V.Expires) {
			return feishu.Expired
		}
		return nil
	}
	return feishu.Superseded
}
func (k *Kernel) Decide(ctx context.Context, a feishu.Action, ref plugin.Approval) error {
	if !k.Ready() {
		return mainclient.ErrPaused
	}
	short, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	if a.Batch != "" {
		return k.decideBatch(short, a, ref)
	}
	attempt, e := k.DB.Lookup(short, a.Plan)
	if errors.Is(e, sql.ErrNoRows) {
		return feishu.Invalid
	}
	if e != nil {
		return feishu.Temporary
	}
	p, v := attempt.P, attempt.V
	if p.BatchID != "" || a.Hash != v.Hash || a.Revisions != string(v.Revisions) || v.Site != k.Main.Site() || p.Domain != v.Domain || a.Decision != "approve" && a.Decision != "reject" {
		return feishu.Invalid
	}
	if err := decision(attempt); err != nil {
		return err
	}
	if k.Sources[p.Domain] == nil || k.Sources[p.Domain].CheckPlan(p, v.Factor) != nil {
		return feishu.Superseded
	}
	reject := a.Decision == "reject"
	// Cover the gap between the durable approval and its worker acquiring
	// publishing. A later recovery pass may reclaim an orphaned approval.
	k.activeApprovals.Add(1)
	if e = k.DB.DecideContext(short, p.ID, ref, reject); e != nil {
		k.activeApprovals.Add(-1)
		if other, err := k.DB.Lookup(short, a.Plan); err == nil && decision(other) != nil {
			return decision(other)
		}
		return feishu.Temporary
	}
	if reject {
		k.activeApprovals.Add(-1)
		k.signal()
		return nil
	}
	run := func() {
		defer k.activeApprovals.Add(-1)
		if e := k.apply(ctx, p, v, &ref, "approved"); e != nil {
			log.Print("approved publication requires reconciliation")
		}
		k.signal()
	}
	if k.Workers != nil {
		k.Workers.Go(run)
	} else {
		run()
	}
	return nil
}
