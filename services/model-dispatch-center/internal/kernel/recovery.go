package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

func (k *Kernel) apply(ctx context.Context, p plugin.Proposal, v plugin.Plan, a *plugin.Approval, state string) error {
	k.publishing.Lock()
	defer k.publishing.Unlock()
	return k.applyLocked(ctx, p, v, a, state)
}
func (k *Kernel) applyLocked(ctx context.Context, p plugin.Proposal, v plugin.Plan, a *plugin.Approval, state string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
	defer cancel()
	if a == nil && !k.automatic(p) {
		return k.DB.Move(p.ID, state, "expired")
	}
	// Batch items have just been re-fetched and re-planned by executeItem.
	if (p.Cleanup() || p.Domain == "media.price") && p.BatchID == "" {
		kind := "清理"
		if p.Domain == "media.price" {
			kind = "媒体渠道调价"
		}
		src := k.Sources[p.Domain]
		if a == nil || a.Channel != "feishu" || a.Who == "" || a.ID == "" || src == nil || src.CheckPlan(p, v.Factor) != nil {
			return k.stop(ctx, p, state, "stale", kind+"审批依据无效。")
		}
		c, err := k.Main.GetCatalog(ctx, "")
		if err != nil {
			return k.failure(ctx, p, state, err)
		}
		snap, err := src.Fetch(ctx, c)
		if err != nil {
			return k.stop(ctx, p, state, "stale", kind+"前无法核实上游状态。")
		}
		obs, err := src.Normalize(snap)
		o := p.Observations[0]
		if err != nil || o.SnapshotHash == "" || !slices.ContainsFunc(obs, func(n plugin.Observation) bool {
			return n.Model == o.Model && n.CleanupKey == o.CleanupKey && n.SnapshotHash == o.SnapshotHash && n.RetentionDays == o.RetentionDays
		}) {
			if p.Domain == "media.price" {
				return k.stop(ctx, p, state, "stale", "上游成本或价卡依据已变化，已取消调价。")
			}
			return k.stop(ctx, p, state, "stale", "上游已恢复或归档证据变化，已取消清理。")
		}
	}
	if e := k.DB.BeginApply(p, state); e != nil {
		if errors.Is(e, store.Conflict) {
			return k.stop(ctx, p, state, "stale", "审批已过期、状态变化或发布域已冻结。")
		}
		return e
	}
	r, e := k.Main.Apply(ctx, p, v, a)
	if e != nil || !r.Applied {
		if e == nil {
			e = errors.New("缺少提交事实")
		}
		err := k.failure(ctx, p, "applying", e)
		attempt, readErr := k.DB.Lookup(ctx, v.ID)
		if readErr == nil && attempt.State == "apply_unknown" {
			return k.reconcile(ctx, attempt)
		}
		return errors.Join(err, readErr)
	}
	return k.finish(ctx, store.Attempt{P: p, V: v, State: "applying"}, r)
}

// Never replay a write on restart. A negative result while a writer can still
// commit is inconclusive; hold the domain and reservation past the plan TTL.
func (k *Kernel) ReconcileOutstanding(ctx context.Context) error { return k.recover(ctx, true) }
func (k *Kernel) recover(ctx context.Context, startup bool) error {
	if !k.Main.Ready() {
		return mainclient.ErrPaused
	}
	k.publishing.Lock()
	defer k.publishing.Unlock()
	all, e := k.DB.Outstanding(ctx)
	if e != nil {
		return e
	}
	for _, a := range all {
		if a.State == "approved" && (a.P.BatchID != "" || k.activeApprovals.Load() != 0) {
			continue
		}
		if e = k.reconcile(ctx, a); e != nil {
			if _, handled := e.(stopped); handled {
				continue // the transition and any required freeze are durable
			}
			return e
		}
	}
	if startup {
		// In schema v2 writes always pass through BeginApply first.
		_, e = k.DB.ExecContext(ctx, `UPDATE proposals SET status='stale' WHERE status IN ('draft','planned')`)
	}
	if e != nil {
		return e
	}
	return k.processBatches(ctx)
}
func (k *Kernel) reconcile(ctx context.Context, a store.Attempt) error {
	if a.V.Site != k.Main.Site() || a.P.ID == "" || len(a.P.Observations) == 0 || !k.Main.Ready() {
		return mainclient.ErrPaused
	}
	r, e := k.Main.GetPublicationStatus(ctx, "apply_"+a.P.ID)
	if e != nil {
		if ctx.Err() == nil && k.Main.Ready() {
			_ = k.incident(ctx, "reconcile:"+a.P.ID, a.P.ID, "模型 "+a.P.Observations[0].Model+" 的发布结果暂时无法确认，已暂停新发布，正在自动对账。")
		}
		return e
	}
	if r.Status == "NOT_FOUND" {
		if a.State == "applied" {
			return k.halt(ctx, a, "已提交记录在主站缺失，冻结发布，请人工对账。")
		}
		if a.State == "approved" || time.Now().After(a.V.Expires.Add(time.Minute)) {
			return k.stop(ctx, a.P, a.State, "stale", "主站没有提交记录，旧审批已撤销。")
		}
		if a.State == "applying" {
			return k.DB.Move(a.P.ID, a.State, "apply_unknown")
		}
		return nil
	}
	return k.finish(ctx, a, r)
}

// An explicit failed compensation is authoritative even when the status
// endpoint is unreachable or the terminal CAS has not yet become visible.
func (k *Kernel) rollbackFailed(ctx context.Context, a store.Attempt) error {
	err := k.halt(ctx, a, "回滚失败，已冻结发布，请立即人工对账。")
	r, readErr := k.Main.GetPublicationStatus(ctx, "apply_"+a.P.ID)
	if readErr == nil && r.Status != "ROLLBACK_FAILED" {
		readErr = errors.New("主站回滚失败与发布记录不一致，需人工对账")
	}
	return errors.Join(err, readErr)
}
func (k *Kernel) halt(ctx context.Context, a store.Attempt, msg string) error {
	if e := k.DB.Set("halt:"+a.P.Domain, "manual"); e != nil {
		return e
	}
	if e := k.DB.Freeze(a.P.Domain); e != nil {
		return e
	}
	return k.stop(ctx, a.P, a.State, "quarantined_financial", msg)
}
func (k *Kernel) finish(ctx context.Context, a store.Attempt, r mainclient.Result) error {
	p := a.P
	switch r.Status {
	case "ROLLED_BACK":
		return k.stop(ctx, p, a.State, "rolled_back", "主站已回滚本次变更，请核查原因。")
	case "ROLLBACK_FAILED", "APPLY_ROLLBACK_FAILED":
		return k.halt(ctx, a, "回滚失败，已冻结发布，请立即人工对账。")
	case "COMMITTED_VERIFYING":
		if a.State != "applied" {
			return k.DB.Move(p.ID, a.State, "applied")
		}
		return nil
	case "VERIFIED":
		if !r.Applied || !r.Verified {
			return errors.New("主站提交和核验状态不一致")
		}
	case "":
		if !r.Applied || !r.Verified {
			return errors.New("发布仍待核验")
		}
	default:
		return errors.New("未知发布状态")
	}
	if a.State != "applied" {
		if e := k.DB.Move(p.ID, a.State, "applied"); e != nil {
			return e
		}
		a.State = "applied"
	}
	cur, e := k.Main.GetCatalog(ctx, "")
	if e != nil {
		return e
	}
	var prior struct {
		ID      string `json:"registry_revision_id"`
		Pointer int64  `json:"pointer_version"`
	}
	if json.Unmarshal(a.V.Revisions, &prior) != nil {
		return store.Conflict
	}
	src := k.Sources[p.Domain]
	if src == nil {
		return mainclient.ErrPaused
	}
	if p.Domain == "video.cc" && (r.New == "" || r.Old != prior.ID || r.Pointer != prior.Pointer+1 || cur.Revision != r.New || cur.Pointer != r.Pointer) {
		return k.halt(ctx, a, "版本已变化，禁止撤销后继发布，请人工核对。")
	}
	model := p.Observations[0].Model
	at, hash := "", ""
	if p.Domain == "video.cc" {
		var reg struct {
			Models []struct {
				ID   string
				At   string `json:"delisted_at"`
				Hash string `json:"spec_sha256"`
			}
		}
		if json.Unmarshal(cur.Registry, &reg) != nil {
			return errors.New("主站目录解析失败")
		}
		for _, m := range reg.Models {
			if m.ID == model {
				at = m.At
				hash = m.Hash
			}
		}
	}
	if (a.V.SpecHash == "" || p.Domain != "video.cc" || hash == a.V.SpecHash) && src.Verify(p, cur, r.Revisions) {
		if e = k.DB.Verified(p, cur.Revision, time.Now(), at); e != nil {
			return e
		}
		k.signal()
		if p.BatchID != "" {
			return nil
		}
		if k.autoUnavailable(p) {
			return nil
		}
		kind := p.Kind
		if kind == "上线" {
			kind = "灰度上线"
		}
		if p.Action == "delist_model" {
			kind = "下架"
		}
		if p.Domain == "llm" {
			kind = "目录调价"
		}
		if p.Domain == "media.price" {
			kind = "媒体渠道调价"
		}
		k.alert(ctx, fmt.Sprintf("模型 %s 已完成%s，主站回读核验通过。", model, kind))
		return nil
	}
	if p.Domain != "video.cc" || r.Publication == "" || r.Publication != r.New || len(p.Before) == 0 {
		return k.halt(ctx, a, "回读不一致，缺少安全补偿依据，已冻结发布。")
	}
	if e = k.DB.Freeze(p.Domain); e != nil {
		return e
	}
	if e = k.Main.Rollback(ctx, p.ID, r, "readback_mismatch"); e != nil {
		if errors.Is(e, mainclient.ErrPaused) {
			return e
		}
		if errors.Is(e, mainclient.ErrRevision) {
			return k.halt(ctx, a, "补偿时版本发生变化，禁止跨版本回滚，已冻结发布。")
		}
		fact, err := k.Main.GetPublicationStatus(ctx, "rb_"+p.ID)
		if err != nil || fact.Status != "VERIFIED" || fact.New != r.Old {
			return k.halt(ctx, a, "补偿结果未确认，已冻结发布，请立即对账。")
		}
	}
	if e = k.DB.Move(p.ID, "applied", "rolled_back"); e != nil {
		return e
	}
	k.signal()
	if p.BatchID == "" {
		k.alert(ctx, "回读不一致，已安全回滚本次发布："+model)
	}
	return nil
}
