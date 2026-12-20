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
	log.Print(text)
	if k.Notify.Alert(ctx, text) != nil {
		log.Print("alert delivery failed")
	}
}

func (k *Kernel) automatic(p plugin.Proposal) bool {
	return k.Mode == "l1" && p.Domain == "video.cc" && p.Action == "update_price" && p.Risk == plugin.L1 && k.Main.L1() && k.DB.Automatic(p.Domain, time.Now())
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
	if err := k.DB.Transition(p.ID, from, to, why); err != nil {
		return err
	}
	k.signal()
	if to == "blocked_policy" {
		if e := k.incident(ctx, p.Domain+":"+p.Observations[0].Model+":policy", plugin.Hash(plugin.JSON(p.Observations))+why, fmt.Sprintf("模型 %s：%s", p.Observations[0].Model, why)); e != nil {
			return e
		}
		return stopped(why)
	}
	if to != "retry_wait" && to != "stale" {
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
	if errors.As(err, &refusal) && refusal.HTTP >= 400 && refusal.HTTP < 500 && refusal.HTTP != 429 && refusal.HTTP != 408 && refusal.Reason != "VERIFY_PENDING" {
		if refusal.Reason == "PLAN_MISMATCH" {
			return k.stop(ctx, p, from, "stale", "审批依据已更新。")
		}
		if strings.Contains(refusal.Reason, "cooldown") || refusal.Reason == "CATALOG_UNAVAILABLE" {
			return k.stop(ctx, p, from, "retry_wait", "调价冷却期未结束或目录暂不可用。")
		}
		return k.stop(ctx, p, from, "blocked_policy", "主站拒绝了操作，请核对权限、策略及版本。")
	}
	if from == "applying" {
		if e := k.DB.Move(p.ID, from, "apply_unknown"); e != nil {
			return e
		}
		return err
	}
	return k.stop(ctx, p, from, "retry_wait", "主站暂不可用，稍后自动重试。")
}

func (k *Kernel) Publish(ctx context.Context, p plugin.Proposal, c plugin.MainCatalog) error {
	if !k.Ready() || c.Site != k.Main.Site() {
		return mainclient.ErrPaused
	}
	src := k.Sources[p.Domain]
	if src == nil || len(p.Observations) == 0 {
		return store.Conflict
	}
	p.ID = "prop_" + plugin.ID()
	p.Risk = max(src.Classify(p), p.Risk)
	p.Mode = "l2"
	if k.automatic(p) {
		p.Mode = "l1"
	}
	now := time.Now().UTC()
	if e := k.DB.Draft(p, now); e != nil {
		return e
	}
	if p.Risk >= plugin.L3 {
		if p.Kind == "财务隔离" {
			return k.stop(ctx, p, "draft", "quarantined_financial", "利润不足，需人工核查。")
		}
		return k.stop(ctx, p, "draft", "blocked_policy", "规格、计费单位或授权范围不明确，请人工核对。")
	}
	path, body, e := src.PlanRequest(p, c.Site)
	if e != nil {
		return k.failure(ctx, p, "draft", e)
	}
	v, e := k.Main.Plan(ctx, path, body)
	if e != nil {
		return k.failure(ctx, p, "draft", e)
	}
	if !k.Main.Ready() {
		return k.failure(ctx, p, "draft", mainclient.ErrPaused)
	}
	if maxTime := now.Add(15 * time.Minute); v.Expires.After(maxTime) {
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
	if strings.Contains(reasons, "DELIST_EVIDENCE_STALE") {
		return k.failure(ctx, p, "draft", mainclient.ErrDelist)
	}
	if rev.Revision != c.Revision || *rev.Pointer != c.Pointer || strings.Contains(reasons, "REVISION_CONFLICT") {
		return k.failure(ctx, p, "draft", mainclient.ErrRevision)
	}
	if !v.Dry || !v.Gate.OK || len(v.Blockers) > 0 || len(v.Errors) > 0 || v.Risk != "L1" && v.Risk != "L2" {
		switch {
		case strings.Contains(reasons, "floor") || strings.Contains(reasons, "negative_margin"):
			return k.stop(ctx, p, "draft", "quarantined_financial", "主站利润校验不通过，需人工复核。")
		case strings.Contains(reasons, "CATALOG_UNAVAILABLE") || strings.Contains(reasons, "cooldown") || strings.Contains(reasons, "daily_limit") || strings.Contains(reasons, "route_temporarily"):
			return k.stop(ctx, p, "draft", "retry_wait", "目录或调价窗口暂不可用。")
		case strings.Contains(reasons, "account_route_unavailable"):
			return k.stop(ctx, p, "draft", "blocked_policy", "没有符合要求的授权账号，请核对分组和账号策略。")
		default:
			return k.stop(ctx, p, "draft", "blocked_policy", "主站能力或授权策略校验未通过，请核对配置。")
		}
	}
	if src.CheckPlan(p, v.Factor) != nil {
		return k.stop(ctx, p, "draft", "quarantined_financial", "价卡、审批级别或毛利地板未通过。")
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
	var snapshot []byte
	if fs, ok := k.Notify.(*feishu.Service); ok {
		snapshot = fs.Snapshot(p, v)
	} else {
		snapshot = plugin.JSON(store.Attempt{P: p, V: v})
	}
	if e = k.DB.QueueCard(p.ID, v.ID, snapshot); e != nil {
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
	attempt, e := k.DB.Lookup(short, a.Plan)
	if errors.Is(e, sql.ErrNoRows) {
		return feishu.Invalid
	}
	if e != nil {
		return feishu.Temporary
	}
	p, v := attempt.P, attempt.V
	if a.Hash != v.Hash || a.Revisions != string(v.Revisions) || v.Site != k.Main.Site() || p.Domain != v.Domain || a.Decision != "approve" && a.Decision != "reject" {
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
