package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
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

func (k *Kernel) alert(ctx context.Context, text string) {
	log.Print(text)
	if k.Notify.Alert(ctx, text) != nil {
		log.Print("alert delivery failed")
	}
}

func (k *Kernel) automatic(p plugin.Proposal) bool {
	return k.Mode == "l1" && p.Domain == "video.cc" && p.Action == "update_price" && p.Risk == plugin.L1 && k.Main.L1() && k.DB.Automatic(p.Domain, time.Now())
}

func (k *Kernel) quarantine(ctx context.Context, p plugin.Proposal, from, msg string) error {
	e := k.DB.Move(p.ID, from, "quarantined")
	model := p.Domain
	if len(p.Observations) > 0 {
		model = p.Observations[0].Model
	}
	k.alert(ctx, fmt.Sprintf("⚠️ 模型 %s 方案已拦截，未改动线上配置：%s", model, msg))
	if e != nil {
		return e
	}
	return errors.New(msg)
}

func (k *Kernel) Publish(ctx context.Context, p plugin.Proposal, c plugin.MainCatalog) error {
	if !k.Main.Ready() || c.Site != k.Main.Site() {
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
		return k.quarantine(ctx, p, "draft", "L3 需人工核查 "+p.Observations[0].Model)
	}
	path, body, e := src.PlanRequest(p, c.Site)
	if e != nil {
		return e
	}
	v, e := k.Main.Plan(ctx, path, body)
	if e != nil {
		return e
	}
	if !k.Main.Ready() {
		return mainclient.ErrPaused
	}
	if maxTime := now.Add(15 * time.Minute); v.Expires.After(maxTime) {
		v.Expires = maxTime
	}
	var rev struct {
		Revision string `json:"registry_revision_id"`
		Pointer  *int64 `json:"pointer_version"`
	}
	if v.ID == "" ||
		v.Hash == "" ||
		v.Site != c.Site ||
		v.Domain != p.Domain ||
		!v.Dry ||
		!v.Gate.OK ||
		len(v.Blockers) > 0 ||
		len(v.Errors) > 0 ||
		v.Risk != "L1" && v.Risk != "L2" ||
		!time.Now().Before(v.Expires) ||
		json.Unmarshal(v.Revisions, &rev) != nil ||
		rev.Revision != c.Revision ||
		rev.Pointer == nil ||
		*rev.Pointer != c.Pointer ||
		src.CheckPlan(p, v.Factor) != nil {
		reason := fmt.Sprintf("主站校验未通过（blockers=%v errors=%v dry_ok=%v gate_ok=%v）", v.Blockers, v.Errors, v.Dry, v.Gate.OK)
		return k.quarantine(ctx, p, "draft", reason)
	}
	if validator, ok := src.(interface {
		ValidateRevisions(plugin.Proposal, plugin.Plan) bool
	}); ok && !validator.ValidateRevisions(p, v) {
		return k.quarantine(ctx, p, "draft", "Plan 主 SKU 或分组版本校验失败")
	}
	if e = k.DB.Planned(p.ID, v); e != nil {
		return e
	}
	if p.Mode == "l1" && k.automatic(p) && v.Eligible && v.Risk == "L1" {
		return k.apply(ctx, p, v, nil, "planned")
	}
	if e = k.DB.Move(p.ID, "planned", "pending_approval"); e != nil {
		return e
	}
	return k.Notify.Card(ctx, p, v)
}

func (k *Kernel) Decide(ctx context.Context, a feishu.Action, ref plugin.Approval) error {
	if !k.Main.Ready() {
		return mainclient.ErrPaused
	}
	p, v, e := k.DB.Pending(a.Plan)
	if e != nil ||
		!a.Matches(v) ||
		v.Site != k.Main.Site() ||
		p.Domain != v.Domain ||
		k.Sources[p.Domain] == nil ||
		k.Sources[p.Domain].CheckPlan(p, v.Factor) != nil ||
		a.Decision != "approve" && a.Decision != "reject" {
		return store.Conflict
	}
	reject := a.Decision == "reject"
	if e = k.DB.Decide(p.ID, ref, reject); e != nil || reject {
		return e
	}
	if k.Workers != nil {
		k.Workers.Go(func() {
			if e := k.apply(ctx, p, v, &ref, "approved"); e != nil {
				log.Print("approved publish needs attention")
			}
		})
		return nil
	}
	return k.apply(ctx, p, v, &ref, "approved")
}

func (k *Kernel) apply(ctx context.Context, p plugin.Proposal, v plugin.Plan, a *plugin.Approval, state string) error {
	k.publishing.Lock()
	defer k.publishing.Unlock()
	// Do not let the callback request ending interrupt verification of a committed write.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
	defer cancel()
	if a == nil && !k.automatic(p) {
		return k.DB.Move(p.ID, state, "expired")
	}
	result, e := k.Main.Apply(ctx, p, v, a)
	if errors.Is(e, mainclient.ErrRevision) {
		if err := k.DB.Move(p.ID, state, "expired"); err != nil {
			return err
		}
		model := p.Domain
		if len(p.Observations) > 0 {
			model = p.Observations[0].Model
		}
		k.alert(ctx, fmt.Sprintf("ℹ️ 模型 %s 审批卡已失效：因为刚刚有其他模型完成上线，主站版本号已更新，下一轮扫描将自动为您生成新版审批卡。", model))
		return e
	}
	if e != nil || !result.Applied {
		log.Printf("dispatch apply rejected proposal=%s applied=%v err=%v", p.ID, result.Applied, e)
		return k.quarantine(ctx, p, state, "上线提交未通过主站校验，未改动线上配置，请核查后重新生成方案")
	}
	if e = k.DB.Move(p.ID, state, "applied"); e != nil {
		return e
	}
	cur, e := k.Main.GetCatalog(ctx, "")
	if e != nil {
		if err := k.DB.Freeze(p.Domain); err != nil {
			return err
		}
		return k.quarantine(ctx, p, "applied", "回读不可用，核查主站")
	}
	ok := result.Verified && cur.Revision == result.New && cur.Pointer == result.Pointer && k.Sources[p.Domain].Verify(p, cur, result.Revisions)
	if ok {
		if err := k.DB.Verified(p, cur.Revision, time.Now()); err != nil {
			return err
		}
		model := p.Domain
		if len(p.Observations) > 0 {
			model = p.Observations[0].Model
		}
		k.alert(ctx, fmt.Sprintf("✅ 模型 %s 已正式上线并完成核验，现在可以在模型广场和视频工作台直接使用了。", model))
		return nil
	}
	if e = k.DB.Freeze(p.Domain); e != nil {
		return e
	}
	k.alert(ctx, fmt.Sprintf("P0 %s %s 回读不符，冻结 L2", p.Domain, p.ID))
	var old struct {
		ID string `json:"registry_revision_id"`
	}
	_ = json.Unmarshal(v.Revisions, &old)
	// Never rewind an unrelated later publish or reuse the video rollback endpoint for LLM.
	if p.Domain != "video.cc" || result.Old == "" || result.Old != old.ID || cur.Pointer > result.Pointer || cur.Revision != result.New && cur.Revision != result.Old {
		return k.quarantine(ctx, p, "applied", "需人工处置，不能安全回滚")
	}
	if e = k.Main.Rollback(ctx, p.ID, result.Old, "readback_mismatch"); e != nil {
		return k.quarantine(ctx, p, "applied", "回滚未确认")
	}
	return k.DB.Move(p.ID, "applied", "rolled_back")
}
