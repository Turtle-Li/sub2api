package videocc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

type baseline struct {
	Model  Spec
	SKUs   []SKU
	Groups []Group
}

func (v *Plugin) Propose(ctx context.Context, obs []plugin.Observation, c plugin.MainCatalog) ([]plugin.Proposal, error) {
	var reg Registry
	var groups []Group
	if json.Unmarshal(c.Registry, &reg) != nil || json.Unmarshal(c.Groups, &groups) != nil {
		return nil, errors.New("invalid video catalog")
	}
	slices.SortFunc(groups, func(a, b Group) int { return int(a.ID - b.ID) })
	by := map[string][]plugin.Observation{}
	for _, o := range obs {
		by[o.Model] = append(by[o.Model], o)
	}
	var out []plugin.Proposal
	var caps *mainclient.Capabilities
	for _, id := range slices.Sorted(maps.Keys(by)) {
		list := by[id]
		slices.SortFunc(list, func(a, b plugin.Observation) int { return strings.Compare(a.SKU, b.SKU) })
		base := modelBase(reg, groups, id)
		// Short-circuit any model carrying a raw L3 risk (either directly on an
		// observation or propagated from an unstabilized sibling SKU) BEFORE any
		// compilation, AI spec extraction, AI pricing advisor, or AI remediation runs.
		if list[0].CleanupKey == "" && slices.ContainsFunc(list, func(o plugin.Observation) bool {
			return o.Risk >= plugin.L3 || o.ModelHasRawL3
		}) {
			msg := ""
			for _, o := range list {
				if o.ModelRawL3Issue != "" {
					msg = o.ModelRawL3Issue
					break
				}
				if o.Issue != "" {
					msg = o.Issue
					break
				}
			}
			if msg == "" {
				msg = "同模型存在未解除的 L3 异常，已阻断自动处理。"
			}
			p := plugin.Proposal{
				Domain:       v.Domain(),
				Observations: list,
				Risk:         plugin.L3,
				Reason:       msg,
				Summary:      fmt.Sprintf("模型 %s：%s", id, msg),
				Before:       plugin.JSON(base),
			}
			if base.Model.Family == "happywan" || base.Model.Adapter == "cc_happywan_v1" || base.Model.Images > 30 {
				p.Required = max(p.Required, 5)
			}
			if id == wanID {
				p.Required = max(p.Required, 6)
			}
			out = append(out, p)
			continue
		}
		var p plugin.Proposal
		var err error
		switch {
		case list[0].CleanupKey != "":
			if len(list) != 1 {
				err = policyReason("清理必须单独审批。")
				break
			}
			p, err = v.cleanup(list[0], base)
		case list[0].Missing:
			if list[0].Risk != plugin.L2 || len(list) != 1 {
				err = policyReason("缺失证据冲突：%d 条观测，不允许自动下架。", len(list))
				break
			}
			p, err = v.delistProposal(list[0], reg.Models, groups)
		case list[0].Restore:
			if err = spikeBlocker(list); err == nil {
				p, err = restore(list, base, c.PriorDelist)
			}
		default:
			if !slices.ContainsFunc(list, func(o plugin.Observation) bool {
				return o.PriceSpike || o.ReenableSKU || o.Repair || o.Structural || o.Risk >= plugin.L3 || len(o.Previous) != 1 || len(o.Costs) != 1 || materialCostChange(o.Previous[0], o.Costs[0])
			}) {
				continue
			}
			if caps == nil {
				a, e := v.Main.GetCapabilities(ctx)
				if e != nil {
					return nil, e
				}
				caps = &a
			}
			p, err = v.compile(ctx, list, reg.Models, base, *caps)
			if dailyAudit(list) && err == nil {
				if len(p.RetailTiers) == 0 && p.Risk < plugin.L3 {
					continue
				}
				p.Mode, p.Risk = "l2", max(p.Risk, plugin.L2)
			}
		}
		if err == nil && !list[0].Missing && p.Action != "archive_model" {
			var z Payload
			if json.Unmarshal(p.Video, &z) == nil {
				if list[0].Restore {
					z.SKUs = base.SKUs
				}
				err = upstreamCoverage(z, base, list)
			}
		}
		hasRawL3 := slices.ContainsFunc(list, func(o plugin.Observation) bool { return o.Risk >= plugin.L3 || o.ModelHasRawL3 })
		if err == nil && hasRawL3 {
			msg := ""
			for _, o := range list {
				if o.ModelRawL3Issue != "" {
					msg = o.ModelRawL3Issue
					break
				}
				if o.Issue != "" {
					msg = o.Issue
					break
				}
			}
			if msg == "" {
				msg = "同模型存在未解除的 L3 异常，已阻断自动更新。"
			}
			err = policyReason("%s", msg)
		}
		canRemediate := !dailyAudit(list) && !hasRawL3 && !list[0].NewModel && !list[0].Missing && list[0].CleanupKey == "" && id != wanID && base.Model.ID != "" && base.Model.HybridTargetModel == ""
		if errors.Is(err, errPolicy) && canRemediate {
			if v.AI.Base != "" && v.AI.Model != "" && v.AI.HTTP != nil {
				if caps == nil {
					if a, e := v.Main.GetCapabilities(ctx); e == nil {
						caps = &a
					}
				}
				if caps != nil {
					remProp, ok, deferred, aiNote := v.remediateInternal(ctx, list, reg, base, *caps, err.Error())
					if deferred {
						out = append(out, remProp)
						continue
					}
					if ok {
						p = remProp
						p.AIBlocked = true
						err = nil
					} else {
						p.AIBlocked = remProp.AIBlocked
						if aiNote != "" {
							err = policyReason("%s（%s）", err.Error(), aiNote)
						}
					}
				}
			} else {
				p.AIBlocked = true
			}
		}
		if errors.Is(err, errPolicy) {
			p = plugin.Proposal{Domain: v.Domain(), Observations: list, Risk: plugin.L3, Reason: err.Error(), Summary: fmt.Sprintf("模型 %s：%s", id, err), AIBlocked: p.AIBlocked}
		} else if err != nil {
			return nil, err
		}
		p.Before = plugin.JSON(base)
		if p.Action == "delist_model" || p.Action == "restore_model" {
			p.Required = max(p.Required, 2)
		}
		if base.Model.Family == "happywan" || base.Model.Adapter == "cc_happywan_v1" || base.Model.Images > 30 {
			p.Required = max(p.Required, 5)
		}
		if id == wanID {
			p.Required = max(p.Required, 6)
		}
		out = append(out, p)
	}
	return out, nil
}

func spikeBlocker(list []plugin.Observation) error {
	for _, o := range list {
		if o.PriceSpike {
			if len(o.Previous) != 1 || len(o.Costs) != 1 {
				return policyReason("P0 暴涨隔离 %s：成本依据不完整。", o.SKU)
			}
			return policyReason("P0 暴涨隔离 %s：SKU %s 采购价暴涨 ≥50%%（%s → %s），已触发暴涨保护，等待 AI 仲裁保持隔离或重定价恢复。", o.SKU, o.SKU, money(o.Previous[0]), money(o.Costs[0]))
		}
	}
	return nil
}

func (v *Plugin) compile(ctx context.Context, list []plugin.Observation, models []Spec, b baseline, c mainclient.Capabilities) (plugin.Proposal, error) {
	return v.compileWith(ctx, list, models, b, c, nil)
}

func (v *Plugin) compileWith(ctx context.Context, list []plugin.Observation, models []Spec, b baseline, c mainclient.Capabilities, adj *remediationAdjustments) (plugin.Proposal, error) {
	id := list[0].Model
	m := b.Model
	m.PreDelist = ""
	fresh := m.ID == ""
	p := plugin.Proposal{Domain: v.Domain(), Action: "update_price", Kind: "调价", Risk: plugin.L1, Observations: list}
	if adj == nil {
		if err := spikeBlocker(list); err != nil {
			return p, err
		}
	} else {
		p.ApprovedSpikeSKUs = slices.Clone(adj.AllowSpikeSKUs)
		p.QuarantinedSKUs = slices.Clone(adj.KeepQuarantinedSKUs)
		if len(p.QuarantinedSKUs) > 0 {
			p.Reason = adj.Reasoning
		}
		if len(p.ApprovedSpikeSKUs) > 0 {
			p.Mode, p.Risk = "l2", plugin.L2
		}
	}
	if fresh != list[0].NewModel || !fresh && m.Status != "active" && m.Status != "canary" {
		return p, policyReason("注册状态 %q 与新模型标记 %t 冲突。", m.Status, list[0].NewModel)
	}
	payload := Payload{Dry: true, SKUs: slices.Clone(b.SKUs)}
	var text, summary strings.Builder
	var additions []SKU
	addDescs := map[string][]string{}
	var removed []string
	var restored []string
	for _, o := range list {
		if res := o.ShrinkRes; res != "" {
			if fresh || o.Model != id || o.Risk != plugin.L2 || o.Tier != id+":"+res || o.SKU != "missing_tier:"+o.Tier || !slices.Contains(m.Res, res) || slices.Contains(removed, res) {
				return p, policyReason("%s 档位缺失证据与当前模型不一致，已暂停缩档。", res)
			}
			removed = append(removed, res)
			continue
		}
		var d detail
		if json.Unmarshal(o.Detail, &d) != nil || o.Risk >= plugin.L3 || o.ModelHasRawL3 || d.SKU.Model != id || d.SKU.ID != o.SKU || unfamiliar(d.Description) {
			if o.ModelRawL3Issue != "" {
				return p, reason(o.ModelRawL3Issue)
			}
			if o.Issue != "" {
				return p, reason(o.Issue)
			}
			return p, policyReason("%s 的 SKU %s 元数据、协议或模型归属无效。", o.Tier, o.SKU)
		}
		p.Risk = max(p.Risk, o.Risk)
		fmt.Fprintf(&text, "%s: %s\n", o.SKU, d.Description)
		idx := slices.IndexFunc(payload.SKUs, func(x SKU) bool { return x.ID == o.SKU })
		if idx < 0 {
			if len(o.Previous) != 0 {
				return p, policyReason("%s 已登记的 SKU %s 不再存在于主站注册表。", o.Tier, o.SKU)
			}
			additions = append(additions, d.SKU)
			descs := d.Descriptions
			if len(descs) == 0 && d.Description != "" {
				descs = []string{d.Description}
			}
			addDescs[d.SKU.ID] = descs
			continue
		}
		old := &payload.SKUs[idx]
		if o.RestoreRes != "" {
			at, ok := m.ArchivedResolutions[o.RestoreRes]
			if !ok || old.Res != o.RestoreRes || old.Status != "archived" || old.ArchivedAt == nil || !at.Equal(*old.ArchivedAt) {
				return p, policyReason("归档档位与恢复依据不一致。")
			}
			if !slices.Contains(restored, old.Res) {
				restored = append(restored, old.Res)
			}
		}
		if len(o.Previous) != 1 || rat(old.Cost).Cmp(rat(o.Previous[0])) != 0 || old.Unit != d.SKU.Unit {
			return p, policyReason("%s 的 SKU %s 基线不一致：登记成本 %s（观测基线 %v），单位 %s → %s。", o.Tier, o.SKU, old.Cost, o.Previous, old.Unit, d.SKU.Unit)
		}
		if o.ReenableSKU {
			if old.Status != "disabled" || !slices.Contains(m.Res, old.Res) {
				return p, policyReason("%s 的停用状态已变化。", o.SKU)
			}
			old.Status = m.Status
		}
		if o.PriceSpike && (!slices.Contains(p.ApprovedSpikeSKUs, o.SKU) || len(o.Costs) != 1 || rat(d.SKU.Cost).Cmp(rat(o.Costs[0])) != 0) {
			return p, policyReason("%s 暴涨未获明确复核。", o.SKU)
		}
		// A metadata repair cannot bypass the five-percent pricing gate.
		if !o.Repair || o.ReenableSKU || o.RestoreRes != "" || materialCostChange(old.Cost, d.SKU.Cost) {
			old.Cost = d.SKU.Cost
			// If a confirmed price drop/update moves cost outside the legacy baseline window,
			// refresh [baseline_cost_min, baseline_cost_max] under L2 so Core lifts price_anomaly quarantine.
			if o.PriceSpike || plugin.Positive(old.Low) && rat(old.Cost).Cmp(rat(old.Low)) < 0 || plugin.Positive(old.High) && rat(old.Cost).Cmp(rat(old.High)) > 0 {
				old.Low = ceil(mul(rat(old.Cost), rat("0.5")), 100)
				old.High = ceil(mul(rat(old.Cost), rat("2")), 100)
			}
		}
		old.Material = d.SKU.Material
		if d.SKU.Min > 0 && d.SKU.Max >= d.SKU.Min {
			old.Min = d.SKU.Min
			old.Max = d.SKU.Max
		}
	}
	if fresh {
		family, _, _ := strings.Cut(id, "-")
		t, ok := templateFor(id, family, models)
		if !ok {
			return p, policyReason("%s 找不到协议和变体一致的旧模板，无法安全推断规格。", list[0].SKU)
		}
		var x extraction
		var err error
		if family == "wan" {
			x.Spec = t
		} else {
			x, err = v.AI.extract(ctx, text.String(), t, c)
			p.AIBlocked = errors.Is(err, errPolicy)
		}
		if err != nil {
			if errors.Is(err, errPolicy) {
				return p, policyReason("%s（SKU %s）：%s", list[0].Tier, list[0].SKU, err)
			}
			return p, err
		}
		m = x.Spec
		m.ID = id
		m.Family = family
		m.Origin = origin
		m.Status = "canary"
		m.Res = nil
		m.ArchivedResolutions = nil
		m.Priority = computeDisplayPriority(id, family, models)
		if err = enforceFamily(&m); err != nil {
			return p, err
		}
		if x.Frames != m.Frames || x.Media != m.Media || x.Combined != m.Combined || x.Exclusive != m.Exclusive {
			summary.WriteString("分析建议与系列规则不同，已按协议校正首尾帧、参考素材和互斥能力。\n")
		}
		if exceedsTemplate(x, t) {
			summary.WriteString("部分建议超出同变体旧模板，请核对规格。\n")
		}
		if m.Videos > 0 && !slices.ContainsFunc(additions, func(x SKU) bool { return x.Material == "all" }) {
			m.Videos = 0
			summary.WriteString("上游候选通道均不支持参考视频，已自动将视频参考上限校正为 0。\n")
		}
		m.Mode = "base_plus_second"
		if slices.ContainsFunc(additions, func(x SKU) bool { return x.Unit == "second" && (x.Material == "all" || m.Videos == 0) }) {
			if x.Granularity == "per_request" && !slices.ContainsFunc(additions, func(s SKU) bool { return s.Unit == "request" }) {
				return p, policyReason("AI 判断按次，但 SKU %s 仅有按秒证据。", list[0].SKU) // unresolved evidence, never price a possible flat fee by the second
			}
			m.Mode = "per_second"
		}
		if family == "wan" {
			m.Mode = "per_second"
		}
		p.Kind = "上线"
	}
	if !slices.Contains(c.Video.Adapters, m.Adapter) {
		return p, policyReason("主站未开放适配器 %s。", m.Adapter)
	}
	// The site forbids coupling a capability repair to a resolution expansion.
	// Re-observe the outstanding additions against the repaired revision.
	if !fresh && len(removed)+len(restored) == 0 && needsRepair(m) && familyDrift(m) && len(p.ApprovedSpikeSKUs) == 0 && !slices.ContainsFunc(list, func(o plugin.Observation) bool { return o.ReenableSKU }) {
		additions = nil
		payload.SKUs = slices.Clone(b.SKUs)
	}
	if adj != nil {
		if adj.SetMaxReferenceVideos != nil {
			m.Videos = *adj.SetMaxReferenceVideos
		}
		if adj.SetMinSeconds != nil {
			m.Min = *adj.SetMinSeconds
		}
		if adj.SetMaxSeconds != nil {
			m.Max = *adj.SetMaxSeconds
		}
		if m.Default < m.Min {
			m.Default = m.Min
		}
		if m.Default > m.Max {
			m.Default = m.Max
		}
		for _, r := range adj.ArchiveResolutions {
			if slices.Contains(m.Res, r) && !slices.Contains(removed, r) {
				removed = append(removed, r)
			}
		}
		for _, id := range adj.DisableSKUs {
			for i, x := range payload.SKUs {
				if x.ID == id && live(x) {
					payload.SKUs[i].Status = "disabled"
				}
			}
		}
		// Keep active/canary SKU duration windows inside the narrowed model bounds
		// (skip archived and newly-removed resolutions whose SKUs must remain unmodified).
		for i, x := range payload.SKUs {
			if x.Status == "archived" && !slices.Contains(restored, x.Res) || slices.Contains(removed, x.Res) {
				continue
			}
			if x.Min < m.Min {
				payload.SKUs[i].Min = m.Min
			}
			if x.Max > m.Max || x.Max == 0 {
				payload.SKUs[i].Max = m.Max
			}
			if payload.SKUs[i].Min > payload.SKUs[i].Max {
				return p, policyReason("收缩时长至 %d–%d 秒后，SKU %s（%d–%d 秒）无交集。", m.Min, m.Max, x.ID, x.Min, x.Max)
			}
		}
		// Also sync any registered SKU whose upstream material became nv (NoVideo) even if not individually in list.
		if len(list) > 0 && len(list[0].NoVideo) > 0 {
			for i, x := range payload.SKUs {
				if live(x) && !slices.Contains(removed, x.Res) && slices.Contains(list[0].NoVideo, x.ID) {
					payload.SKUs[i].Material = "nv"
				}
			}
		}
	}
	m.ArchivedResolutions = maps.Clone(m.ArchivedResolutions)
	if len(restored) > 0 {
		m.Res = tierOrder(m.Res, restored)
		for _, res := range restored {
			delete(m.ArchivedResolutions, res)
		}
		for i, x := range payload.SKUs {
			if slices.Contains(restored, x.Res) {
				payload.SKUs[i].Status, payload.SKUs[i].ArchivedAt = "active", nil
			}
		}
	}
	if len(removed) > 0 {
		m.Res = slices.DeleteFunc(slices.Clone(m.Res), func(res string) bool { return slices.Contains(removed, res) })
		if len(m.Res) == 0 {
			return p, policyReason("所有原档位均已缺失，请走整模型下架流程。")
		}
		if slices.ContainsFunc(additions, func(x SKU) bool { return slices.Contains(removed, x.Res) }) {
			return p, policyReason("待移除档位仍有新增通道，已暂停缩档。")
		}
		if m.ArchivedResolutions == nil {
			m.ArchivedResolutions = map[string]time.Time{}
		}
		now := time.Now().UTC()
		for _, res := range removed {
			m.ArchivedResolutions[res] = now
		}
		// Archived SKUs must preserve all baseline fields untouched so Core's
		// validateTierLifecycle and validTierPatch verify exact byte identity.
		for i, x := range payload.SKUs {
			if slices.Contains(removed, x.Res) {
				if j := slices.IndexFunc(b.SKUs, func(orig SKU) bool { return orig.ID == x.ID }); j >= 0 {
					payload.SKUs[i] = b.SKUs[j]
				}
			}
		}
		archiveSKUs(payload.SKUs, m.ArchivedResolutions)
	}
	if len(additions) > 0 {
		var e error
		m, e = MergeModelSpec(m, additions, c.Video.Resolutions)
		if e != nil {
			return p, e
		}
		for _, x := range additions {
			if !slices.Contains(c.Video.Materials, x.Material) || x.Unit != "request" && x.Unit != "second" {
				return p, policyReason("%s 档位 SKU %s 的素材 %q 或计费单位 %q 不受支持。", x.Res, x.ID, x.Material, short(x.Unit))
			}
			skuMin, skuMax, durationOK := parseMergedSKUDurationBounds(addDescs[x.ID], m.Min, m.Max)
			if !durationOK {
				return p, policyReason("%s 档位 SKU %s 的上游时长限制与模型区间（%d–%d 秒）无交集。", x.Res, x.ID, m.Min, m.Max)
			}
			x.Min = skuMin
			x.Max = skuMax
			x.Granularity = "per_" + x.Unit
			x.Low = ceil(mul(rat(x.Cost), rat("0.5")), 100)
			x.High = ceil(mul(rat(x.Cost), rat("2")), 100)
			payload.SKUs = append(payload.SKUs, x)
		}
	}
	// If an active resolution lost all per-second SKUs upstream (recorded in Unavailable)
	// while retaining full-coverage per-request SKU(s), mark the missing per-second SKU(s)
	// disabled under L2 so the tier cleanly degrades to per-request base+step pricing.
	if !fresh && len(list) > 0 && len(list[0].Unavailable) > 0 {
		for _, res := range m.Res {
			hasLiveSec := false
			hasMissingSec := false
			hasLiveReq := false
			for _, x := range payload.SKUs {
				if x.Res != res || !live(x) {
					continue
				}
				missing := slices.Contains(list[0].Unavailable, x.ID)
				if x.Unit == "second" {
					if missing {
						hasMissingSec = true
					} else {
						hasLiveSec = true
					}
				} else if x.Unit == "request" && !missing {
					hasLiveReq = true
				}
			}
			if hasMissingSec && !hasLiveSec && hasLiveReq {
				for i, x := range payload.SKUs {
					if x.Res == res && x.Unit == "second" && live(x) && slices.Contains(list[0].Unavailable, x.ID) {
						payload.SKUs[i].Status = "disabled"
					}
				}
			}
		}
	}
	repair := !dailyAudit(list) && !fresh && needsRepair(b.Model) && slices.Equal(m.Res, b.Model.Res)
	if repair {
		if e := enforceFamily(&m); e != nil {
			return p, e
		}
		p.Kind = "规格修复"
	}
	// MergeModelSpec already refreshed additions against the final resolution set.
	refresh := len(restored) > 0 || adj != nil && (m.Min != b.Model.Min || m.Max != b.Model.Max || m.Videos != b.Model.Videos || !slices.Equal(m.Res, b.Model.Res))
	if repair || refresh && len(additions) == 0 {
		metadata(&m)
	}
	if repair || refresh || len(additions) > 0 {
		ordered := tierOrder(nil, m.Res)
		if len(ordered) == 0 || !slices.Contains(m.Tags, "最高"+strings.ToUpper(ordered[len(ordered)-1])) || strings.Contains(m.Best, fourK) != slices.Contains(m.Res, "4k") {
			return p, policyReason("模型 %s 的最高分辨率标签或 4K 提示与最终档位不一致。", m.ID)
		}
	}
	slices.SortFunc(payload.SKUs, func(a, b SKU) int { return strings.Compare(a.ID, b.ID) })
	payload.Model = m
	p.StructureHash, _ = digests(payload.SKUs)
	before, _ := digests(b.SKUs)
	specChanged := adj != nil && (m.Videos != b.Model.Videos || m.Min != b.Model.Min || m.Max != b.Model.Max || m.Default != b.Model.Default)
	if fresh || p.StructureHash != before || p.Kind == "规格修复" || len(removed) > 0 || specChanged {
		p.Action = "upsert_model"
		p.Risk = plugin.L2
		added := !fresh && slices.ContainsFunc(m.Res, func(r string) bool { return !slices.Contains(b.Model.Res, r) })
		switch {
		case adj != nil:
			p.Kind = "策略自愈"
		case added && len(removed) > 0:
			p.Kind = "档位调整"
		case len(removed) > 0:
			p.Kind = "档位归档"
		case len(restored) > 0:
			p.Kind = "档位恢复"
		case added:
			p.Kind = "扩档"
		case slices.ContainsFunc(list, func(o plugin.Observation) bool { return o.ReenableSKU }):
			p.Kind = "通道恢复"
		case p.Kind == "调价":
			p.Kind = "路由更新"
		}
	}
	if slices.Contains(m.Res, "4k") {
		p.Required = 2
	}
	if len(m.ArchivedResolutions)+len(restored) > 0 {
		p.Required = 3
	}
	var advisorNote string
	if m.HybridTargetModel != "" {
		p.Required = max(p.Required, 6)
		p.Risk = plugin.L2
		p.Mode = "l2"
		p.Action = "upsert_model"
		payload.Updates = nil
		if err := checkHybrid(payload, b.Groups, v.Rules.Floor()); err != nil {
			return p, err
		}
		fmt.Fprintf(&summary, "CC 优先通道（绑定 %s，沿用现网售价，其余自动兜底 GoodPut）\n", m.HybridTargetModel)
	} else {
		var e error
		advisorNote, e = v.tariffs(ctx, &p, &payload, b)
		if e != nil {
			return p, e
		}
	}
	if slices.ContainsFunc(payload.SKUs, func(x SKU) bool { return x.Status == "disabled" }) {
		p.Required = max(p.Required, 4)
	}
	for _, u := range payload.Updates {
		for _, res := range m.Res {
			pr := priceAt(u.Tiers, m, res)
			if pr.IsHybrid() || (pr.HasPerSec() && !pr.HasRamp() && m.Mode == "base_plus_second") {
				p.Required = max(p.Required, 4)
			}
		}
	}
	if m.Family == "happywan" || m.Adapter == "cc_happywan_v1" || m.Images > 30 {
		p.Required = max(p.Required, 5)
	}
	p.StructureHash, p.CostHash = digests(payload.SKUs)
	if adj == nil && !fresh && len(removed) > 0 && len(restored)+len(additions)+len(p.RetailTiers) == 0 && p.Action == "upsert_model" && p.Kind == "档位归档" && p.Risk == plugin.L2 {
		expectedSKUs := slices.Clone(b.SKUs)
		archiveSKUs(expectedSKUs, m.ArchivedResolutions)
		expStruct, expCost := digests(expectedSKUs)
		if len(expectedSKUs) > 0 && expStruct == p.StructureHash && expCost == p.CostHash {
			p.PureArchive = true
		}
	}
	if adj != nil {
		if p.Risk >= plugin.L3 {
			return p, policyReason("AI 自愈后的价卡校验仍触发 L3 风险，已拒绝降级放行。")
		}
		p.Remediated = true
		p.Mode = "l2"
		p.Risk = max(p.Risk, plugin.L2)
	}
	p.Video = plugin.JSON(payload)
	p.Diff = diff(b, payload)
	p.View = cardView(b, payload)
	if adj != nil {
		aiNotes := []string{}
		if adj.FailureReason != "" {
			aiNotes = append(aiNotes, "**原阻断原因**："+compactOneLine(adj.FailureReason, 160))
		}
		if adj.Reasoning != "" {
			aiNotes = append(aiNotes, fmt.Sprintf("**AI 决策（%s）**：%s", formatAITag(adj.AIModel, adj.AIEffort), adj.Reasoning))
		}
		if len(adj.DropIncompatibleAdditions) > 0 {
			aiNotes = append(aiNotes, fmt.Sprintf("**暂缓不兼容新增**：`%s`", strings.Join(adj.DropIncompatibleAdditions, "`, `")))
		}
		for _, note := range arbitrationNotes(p) {
			aiNotes = append(aiNotes, note)
			summary.WriteString(note + "\n")
		}
		p.View.Notes = append(aiNotes, p.View.Notes...)
		if adj.Reasoning != "" {
			fmt.Fprintf(&summary, "AI 决策（%s）：%s\n", formatAITag(adj.AIModel, adj.AIEffort), adj.Reasoning)
		}
	}
	if advisorNote != "" {
		p.View.Notes = append(p.View.Notes, advisorNote)
	}
	if note := strings.TrimSpace(summary.String()); note != "" {
		p.View.Notes = append(p.View.Notes, "**提示**："+strings.ReplaceAll(note, "\n", " "))
	}
	p.Summary = strings.TrimSpace(heading + p.Diff + "\n" + summary.String())
	return p, nil
}

func digests(xs []SKU) (string, string) {
	copy := slices.Clone(xs)
	slices.SortFunc(copy, func(a, b SKU) int { return strings.Compare(a.ID, b.ID) })
	cost := map[string]string{}
	for i, x := range copy {
		cost[x.ID] = rat(x.Cost).RatString()
		copy[i].Cost = ""
	}
	return plugin.Hash(plugin.JSON(copy)), plugin.Hash(plugin.JSON(cost))
}

func restore(obs []plugin.Observation, b baseline, proof json.RawMessage) (plugin.Proposal, error) {
	var prev Payload
	m := b.Model
	p := plugin.Proposal{Domain: "video.cc", Action: "restore_model", Kind: "恢复", Risk: plugin.L2, Mode: "l2", Observations: obs}
	for _, o := range obs {
		if o.Risk >= plugin.L3 || !o.Restore || o.Model != m.ID || o.Structural {
			return p, policyReason("恢复时 SKU %s 的规格、计费或归属发生变化，需重新审核。", o.SKU)
		}
	}
	if json.Unmarshal(proof, &prev) != nil || prev.Model.ID != m.ID || m.Status != "delisted" || m.PreDelist != "" && m.PreDelist != prev.Model.Status || prev.Model.Status != "active" && prev.Model.Status != "canary" {
		return p, policyReason("缺少与当前下架时间、模型及原状态匹配的已核验授权记录。")
	}
	m.Status = prev.Model.Status
	m.PreDelist = ""
	m.ReplacementModel = ""
	m.DelistedAt = nil
	m.PlazaNoticeUntil = nil
	v := Payload{Model: m, Dry: true, Updates: []Update{}}
	if m.HybridTargetModel != "" {
		if len(prev.Updates) != 0 || prev.Model.HybridTargetModel != m.HybridTargetModel {
			return p, policyReason("原混合通道授权或目标不一致。")
		}
		v.Updates = nil
		p.Required = 6
		p.Video = plugin.JSON(v)
		p.Diff = fmt.Sprintf("恢复 CC 优先通道（绑定 %s，沿用现网售价，其余自动兜底 GoodPut）", m.HybridTargetModel)
		p.View = &plugin.CardView{Notes: []string{p.Diff}}
		p.Summary = heading + p.Diff
		return p, nil
	}
	ids := []int64{}
	for _, u := range prev.Updates {
		i := slices.IndexFunc(b.Groups, func(g Group) bool { return g.ID == u.ID })
		if i < 0 || !b.Groups[i].Managed || u.Allow != "remove" || len(b.Groups[i].Cards) != 1 || m.Status == "canary" && !b.Groups[i].Canary {
			return p, policyReason("原分组 #%d 不再托管、缺少唯一价卡或不符合灰度授权。", u.ID)
		}
		ids = append(ids, u.ID)
		v.Updates = append(v.Updates, Update{ID: u.ID, Revision: b.Groups[i].revisionFor(m.ID), Allow: "add", Owner: "dispatch", Tiers: map[string]N{}})
	}
	p.Video = plugin.JSON(v)
	status := "正常供应"
	if m.Status == "canary" {
		status = "灰度供应"
	}
	d := details{added: []string{fmt.Sprintf("恢复%s，重新加入原分组白名单 %v", status, ids)}, removed: []string{"撤下下架公示及替代模型提示"}}
	d.retail(b, v)
	d.prices = append(d.prices, "保留原价和人工设置，不修改采购成本。")
	p.Diff = d.String()
	p.View = &plugin.CardView{
		Notes: []string{
			fmt.Sprintf("**恢复**：恢复%s，重新加入原分组白名单 `%v`", status, ids),
			"**价格**：原价卡与采购成本保持不变",
		},
	}
	p.Summary = heading + p.Diff
	return p, nil
}
