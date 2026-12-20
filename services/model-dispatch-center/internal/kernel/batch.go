package kernel

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/feishu"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

type rebaser interface {
	TariffHash(plugin.Proposal) string
	Rebase(plugin.Proposal, plugin.MainCatalog) (plugin.Proposal, error)
}

func (k *Kernel) planReason(p plugin.Proposal, codes, revision string) string {
	if strings.Contains(codes, "TIER_SHRINK_EVIDENCE_STALE") {
		return "主站目录尚未确认档位下线：目录可能已过期、仍在确认缺失，或通道已恢复或存在冲突。已暂停缩档，等待下一次核实。"
	}
	if strings.Contains(codes, "account_route_unavailable") || strings.Contains(codes, "no_route:") {
		if src, ok := k.Sources[p.Domain].(interface {
			RouteReason(plugin.Proposal, string, string) string
		}); ok {
			raw, _ := k.DB.Meta("availability:" + p.Domain)
			if why := src.RouteReason(p, raw, revision); why != "" {
				return why
			}
		}
	}

	var skus []string
	for _, o := range p.Observations {
		if o.ShrinkRes != "" {
			skus = append(skus, o.Model+" 的 "+o.ShrinkRes+" 档位")
			continue
		}
		skus = append(skus, fmt.Sprintf("%s (%s)", o.SKU, o.Tier))
	}
	why := ""
	for _, entry := range [][2]string{
		{"APPROVAL_REQUIRED", "审批凭证校验未通过（可能已超时或审批时间异常），请重新审批。"},
		{"AUTO_UNAVAILABLE_NOT_ELIGIBLE", "该变更不符合免审批自动下架/缩档条件，已拦截。"},
		{"DISPATCH_WRITES_DISABLED", "主站已暂停自动写入开关，请恢复后再试。"},
		{"STALE_FENCING_TOKEN", "调度中心租约已切换，请稍后重试。"},
		{"account_route_unavailable", "主站未找到可达的授权账号路由，请核对以下档位的账号分组与素材限制。"},
		{"cooldown", "调价仍在冷却期，同档调价须间隔 24 小时、降价须间隔 7 天。"},
		{"card_locked", "目标价卡已锁定，请核对人工定价保护期。"},
		{"manual", "人工价卡未经接管授权，禁止覆盖。"},
		{"daily_limit", "今日新增模型已达 2 项上限。"},
		{"floor", "主站加价未达到采购成本的 20% 地板。"},
		{"negative_margin", "主站预检发现负毛利。"},
		{"CATALOG_UNAVAILABLE", "主站上游目录暂不可用，等待新快照。"},
		{"route_temporarily", "主站路由暂不可用，稍后重新预检。"},
		{"CAPABILITY_GATE_BLOCKED", "主站实例能力门未通过，请核对集群协议版本。"},
		{"capability_matrix_exceeded", "模型规格超出主站允许的能力矩阵。"},
		{"group_not_configured", "目标分组未配置 CC 视频通道。"},
		{"canary_group_required", "灰度模型只能授权灰度分组。"},
		{"unreviewed_group_impact", "存在未纳入本次审批的受影响分组。"},
		{"shared_card", "目标价卡由多个模型共享，禁止单独覆盖。"},
		{"no_route:", "主站缺少覆盖全部时长和参考素材的通道。"},
		{"incomplete_tariff", "价卡档位不完整，请核对起步价和续秒价。"},
		{"invalid_primary:", "主渠道计费单位或成本与档位售价不匹配。"},
		{"invalid_price", "目标档位报价不符合主站定价规则。"},
		{"invalid_group_update", "目标分组未托管或更新字段不符合主站规则。"},
	} {
		if strings.Contains(strings.ToLower(codes), strings.ToLower(entry[0])) {
			why = entry[1]
			break
		}
	}
	if why == "" {
		rawCode := strings.TrimSpace(codes)
		if len(rawCode) > 120 {
			rawCode = rawCode[:120] + "…"
		}
		log.Printf("dispatch unmapped refusal codes=%s", rawCode)
		if rawCode != "" {
			why = fmt.Sprintf("主站拒绝执行（错误码：%s）。", rawCode)
		} else {
			why = "主站预检未返回可执行的风险等级、能力门或试运行结果。"
		}
	}
	return why + "涉及 " + strings.Join(skus, "、")
}

func (k *Kernel) sendRound(ctx context.Context, src plugin.Source, b *store.Batch) error {
	if len(b.AutoExecuted) > 0 {
		var err error
		if fs, ok := k.Notify.(*feishu.Service); ok {
			err = fs.AutoUnavailableNotice(ctx, b.ID, b.AutoExecuted)
		} else {
			err = k.Notify.Alert(ctx, autoUnavailableSummary(b.AutoExecuted))
		}
		if err != nil {
			log.Print("自动下架汇总通知发送失败")
		}
	}
	attention := ""
	if len(b.Attention) > 0 {
		attention = "⚠️ 本轮需关注项（已自动拦截）\n" + strings.Join(b.Attention, "\n")
	}
	switch len(b.Items) {
	case 0:
		if attention != "" {
			return k.Notify.Alert(ctx, attention)
		}
		return nil
	case 1:
		x := b.Items[0]
		x.P.BatchID = ""
		if attention != "" {
			x.P.Summary += "\n\n" + attention
			if x.P.View != nil {
				copied := *x.P.View
				copied.Attention = slices.Clone(b.Attention)
				x.P.View = &copied
			}
		}
		return k.single(ctx, x.P, x.V)
	}
	rb, ok := src.(rebaser)
	if !ok {
		return store.Conflict
	}
	for i, x := range b.Items {
		b.Items[i].Tariff = rb.TariffHash(x.P)
		if b.Items[i].Tariff == "" || x.P.Domain == "video.cc" && x.V.SpecHash == "" {
			return store.Conflict
		}
		if x.V.Expires.Before(b.Expires) {
			b.Expires = x.V.Expires
		}
	}
	b.Hash = b.Digest()
	var snap []byte
	if fs, ok := k.Notify.(*feishu.Service); ok {
		snap = fs.BatchSnapshot(*b)
	} else {
		var lines []string
		for _, x := range b.Items {
			lines = append(lines, x.P.Observations[0].Model+" · "+x.P.Kind+"\n"+x.P.Summary)
		}
		snap = plugin.JSON(store.Attempt{P: plugin.Proposal{ID: b.ID, Domain: src.Domain(), Kind: "批量审批", Summary: strings.Join(lines, "\n") + "\n" + attention}, V: plugin.Plan{ID: b.ID, Hash: b.Hash, Expires: b.Expires}})
	}
	if err := k.DB.QueueBatch(*b, snap); err != nil {
		return err
	}
	return k.flush(ctx)
}

func (k *Kernel) decideBatch(ctx context.Context, a feishu.Action, ref plugin.Approval) error {
	if !a.Valid() || ref.Who == "" || ref.Channel != "feishu" || ref.ID == "" {
		return feishu.Invalid
	}
	b, e := k.DB.Batch(ctx, a.Batch)
	if errors.Is(e, sql.ErrNoRows) {
		return feishu.Invalid
	}
	if e != nil {
		return feishu.Temporary
	}
	if a.Hash != b.Hash {
		return feishu.Invalid
	}
	if !time.Now().Before(b.Expires) {
		return feishu.Expired
	}
	found := false
	pending := false
	for _, x := range b.Items {
		if a.Item != "" && a.Item != x.P.ID {
			continue
		}
		found = true
		if x.State != "pending" {
			if a.Item == "" {
				continue
			}
			switch x.State {
			case "rejected":
				return feishu.AlreadyRejected
			case "failed":
				return feishu.Superseded
			default:
				return feishu.AlreadyApproved
			}
		}
		pending = true
		src := k.Sources[x.P.Domain]
		if src == nil || x.V.Site != k.Main.Site() || x.V.Domain != x.P.Domain || src.CheckPlan(x.P, x.V.Factor) != nil {
			return feishu.Superseded
		}
	}
	if !found {
		return feishu.Invalid
	}
	if !pending {
		return feishu.Superseded
	}
	key := a.EventKey
	if key == "" {
		key = ref.ID
	}
	if e = k.DB.DecideBatch(ctx, b, a.Item, strings.HasPrefix(a.Decision, "reject_"), ref, key); e != nil {
		if errors.Is(e, store.Conflict) {
			if fresh, err := k.DB.Batch(ctx, b.ID); err == nil {
				for _, x := range fresh.Items {
					if x.P.ID == a.Item {
						switch x.State {
						case "approved", "applying", "verified":
							return feishu.AlreadyApproved
						case "rejected":
							return feishu.AlreadyRejected
						}
					}
				}
			}
			return feishu.Superseded
		}
		return feishu.Temporary
	}
	work := func() {
		k.publishing.Lock()
		defer k.publishing.Unlock()
		defer k.signal()
		if err := k.processBatches(context.WithoutCancel(ctx)); err != nil {
			log.Print("批次等待对账或重试")
		}
	}
	if k.Workers != nil {
		k.Workers.Go(work)
	} else {
		work()
	}
	return nil
}

// Must hold publishing through catalog, plan, apply and verification. An
// ambiguous write blocks the next item until normal reconciliation settles it.
func (k *Kernel) processBatches(ctx context.Context) error {
	ids, e := k.DB.ActiveBatches(ctx)
	if e != nil {
		return e
	}
	for _, id := range ids {
		b, e := k.DB.Batch(ctx, id)
		if e != nil {
			return e
		}
		changed := false
		for _, x := range b.Items {
			if x.State != "approved" {
				continue
			}
			if !k.Main.Ready() {
				return mainclient.ErrPaused
			}
			var busy bool
			if e = k.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM proposals WHERE source=? AND status IN ('applying','applied','apply_unknown'))`, x.P.Domain).Scan(&busy); e != nil {
				return e
			}
			if busy {
				break
			}
			if e = k.executeItem(ctx, x, b.Expires); e != nil {
				var handled stopped
				if !errors.As(e, &handled) {
					return e
				}
			}
			changed = true
		}
		b, e = k.DB.Batch(ctx, id)
		if e != nil {
			return e
		}
		done := !slices.ContainsFunc(b.Items, func(x store.BatchItem) bool {
			return x.State == "pending" || x.State == "approved" || x.State == "applying"
		})
		if (changed || done) && b.Message != "" {
			if fs, ok := k.Notify.(*feishu.Service); ok {
				if err := fs.Refresh(ctx, b); err != nil {
					log.Print("批量卡刷新失败")
				}
			}
		}
		if done {
			// An untouched expired card is not an execution; do not send a second alert.
			var err error
			if slices.ContainsFunc(b.Items, func(x store.BatchItem) bool { return x.Approval.ID != "" }) {
				if fs, ok := k.Notify.(*feishu.Service); ok {
					err = fs.BatchReceipt(ctx, b.ID, receipt(b))
				} else {
					err = k.Notify.Alert(ctx, receipt(b))
				}
			}
			if _, e = k.DB.ExecContext(ctx, `UPDATE approval_batches SET receipt_sent=?,receipt_due=unixepoch()+60 WHERE id=?`, err == nil, id); e != nil {
				return e
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (k *Kernel) executeItem(parent context.Context, x store.BatchItem, expires time.Time) error {
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()
	p := x.P
	src := k.Sources[p.Domain]
	rb, ok := src.(rebaser)
	fail := func(why string) error { return k.stop(ctx, p, "approved", "blocked_policy", why) }
	if !ok || x.Approval.ID == "" || x.V.Site != k.Main.Site() || !time.Now().Before(expires) {
		return fail("审批超时、站点不符或审批依据不完整。")
	}
	if h, e := k.DB.Meta("halt:" + p.Domain); e != nil {
		return e
	} else if h != "" {
		return fail("发布域已冻结，请人工对账。")
	}
	c, e := k.Main.GetCatalog(ctx, "")
	if e != nil {
		return k.failure(ctx, p, "approved", e)
	}
	cur, e := rb.Rebase(p, c)
	if e != nil {
		return fail(e.Error())
	}
	if x.Tariff == "" || rb.TariffHash(cur) != x.Tariff {
		return fail("分组价卡、SKU 或授权语义已漂移，未执行。")
	}
	sample, e := src.Fetch(ctx, c)
	if e != nil {
		return fail("无法重新读取上游报价，未执行。")
	}
	obs, e := src.Normalize(sample)
	o := p.Observations[0]
	if e != nil || o.SnapshotHash == "" || !slices.ContainsFunc(obs, func(n plugin.Observation) bool { return n.Model == o.Model && n.SnapshotHash == o.SnapshotHash }) {
		return fail("上游报价、规格或通道集合已变化，需重新审批。")
	}
	path, body, e := src.PlanRequest(cur, c.Site)
	if e != nil {
		return fail("审批请求无法重新构造。")
	}
	plan, e := k.Main.Plan(ctx, path, body)
	if e != nil {
		return k.failure(ctx, p, "approved", e)
	}
	var rev struct {
		ID      string `json:"registry_revision_id"`
		Pointer *int64 `json:"pointer_version"`
	}
	if json.Unmarshal(plan.Revisions, &rev) != nil || rev.ID != c.Revision || rev.Pointer == nil || *rev.Pointer != c.Pointer || plan.ID == "" || plan.Hash == "" || plan.Site != c.Site || plan.Domain != p.Domain || !time.Now().Before(plan.Expires) || !time.Now().Before(expires) {
		return fail("重规划版本与当前主站不一致或审批已过期。")
	}
	if !plan.Dry || !plan.Gate.OK || len(plan.Errors)+len(plan.Blockers) != 0 {
		return fail(k.planReason(cur, string(plugin.JSON([]any{plan.Errors, plan.Blockers})), c.Revision))
	}
	if plan.SpecHash != x.V.SpecHash || p.Domain == "video.cc" && plan.SpecHash == "" || plan.Risk != x.V.Risk || plugin.Rat(plan.Factor).Cmp(plugin.Rat(x.V.Factor)) != 0 || !sameRaw(plan.Normalized, x.V.Normalized) || !sameChecks(plan.Margin, x.V.Margin) {
		return fail("重规划规格、价卡、倍率或风险等级与审批快照不一致。")
	}
	if src.CheckPlan(cur, plan.Factor) != nil {
		return fail("重规划毛利地板未通过。")
	}
	if validator, ok := src.(interface {
		ValidateRevisions(plugin.Proposal, plugin.Plan) bool
	}); ok && !validator.ValidateRevisions(cur, plan) {
		return fail("重规划分组版本或主渠道校验失败。")
	}
	if plan.Expires.After(expires) {
		plan.Expires = expires
	}
	if e = k.DB.Replan(cur, plan); e != nil {
		return e
	}
	return k.applyLocked(ctx, cur, plan, &x.Approval, "approved")
}

func receipt(b store.Batch) string {
	var success, skipped, failed []string
	for _, x := range b.Items {
		name := x.P.Observations[0].Model
		switch x.State {
		case "verified":
			success = append(success, name)
		case "rejected":
			skipped = append(skipped, name)
		case "failed":
			failed = append(failed, name+"："+x.Failure)
		}
	}
	prefix := "✅"
	if len(failed) > 0 {
		prefix = "⚠️"
	}
	return fmt.Sprintf("%s 批量审批执行完成：成功 %d 项（%s），跳过 %d 项（%s），失败 %d 项（%s）", prefix, len(success), strings.Join(success, "、"), len(skipped), strings.Join(skipped, "、"), len(failed), strings.Join(failed, "；"))
}

func autoUnavailableSummary(items []plugin.Proposal) string {
	var lines []string
	lines = append(lines, fmt.Sprintf("🔔 已自动同步下架失效模型/档位（共 %d 项，主站核验通过，无需人工审批）：", len(items)))
	for _, p := range items {
		modelName := ""
		if len(p.Observations) > 0 {
			modelName = p.Observations[0].Model
		}
		kind := p.Kind
		if p.Action == "delist_model" {
			kind = "已自动下架"
		} else if kind == "缩档" {
			kind = "已自动移除失效档位"
		}
		line := fmt.Sprintf("• %s（%s）", modelName, kind)
		if p.Diff != "" {
			first, _, _ := strings.Cut(strings.TrimSpace(p.Diff), "\n")
			if first != "" {
				line += "：" + first
			}
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// Treat omitted JSON fields and explicit JSON null as equivalent across SQLite round-trips.
func sameRaw(a, b json.RawMessage) bool {
	trim := func(raw json.RawMessage) []byte {
		t := bytes.TrimSpace(raw)
		if len(t) == 0 || bytes.Equal(t, []byte("null")) {
			return nil
		}
		return t
	}
	return bytes.Equal(trim(a), trim(b))
}

// The site echoes effective prices and primary costs here, not in spec_hash.
// Check the multiset; group traversal order is not part of the contract.
func sameChecks(a, b json.RawMessage) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	checks := func(raw json.RawMessage) ([]string, bool) {
		var m struct {
			Checks []json.RawMessage `json:"primary_checks"`
		}
		if json.Unmarshal(raw, &m) != nil {
			return nil, false
		}
		var out []string
		for _, row := range m.Checks {
			var fields map[string]json.RawMessage
			if json.Unmarshal(row, &fields) != nil {
				return nil, false
			}
			out = append(out, string(plugin.JSON(fields)))
		}
		slices.Sort(out)
		return out, true
	}
	x, ok := checks(a)
	y, valid := checks(b)
	return ok && valid && slices.Equal(x, y)
}
