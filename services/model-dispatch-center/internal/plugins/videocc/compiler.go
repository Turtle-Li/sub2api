package videocc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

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
		base := baseline{}
		for _, m := range reg.Models {
			if m.ID == id {
				base.Model = m
			}
		}
		for _, x := range reg.SKUs {
			if x.Model == id {
				base.SKUs = append(base.SKUs, x)
			}
		}
		for _, g := range groups {
			g.Cards = slices.DeleteFunc(slices.Clone(g.Cards), func(c Card) bool { return c.Model != id })
			if slices.Contains(g.Allow, id) {
				g.Allow = []string{id}
			} else {
				g.Allow = nil
			}
			base.Groups = append(base.Groups, g)
		}
		var p plugin.Proposal
		var err error
		switch {
		case list[0].Missing:
			if list[0].Risk != plugin.L2 || len(list) != 1 {
				return nil, errPolicy
			}
			p, err = v.delistProposal(list[0], reg.Models, groups)
		case list[0].Restore:
			p, err = restore(list, base, c.PriorDelist)
		default:
			if caps == nil {
				a, e := v.Main.GetCapabilities(ctx)
				if e != nil {
					return nil, e
				}
				caps = &a
			}
			p, err = v.compile(ctx, list, reg.Models, base, *caps)
		}
		if errors.Is(err, errPolicy) {
			p = plugin.Proposal{Domain: v.Domain(), Observations: list, Risk: plugin.L3, Summary: err.Error()}
		} else if err != nil {
			return nil, err
		}
		p.Before = plugin.JSON(base)
		if p.Action == "delist_model" || p.Action == "restore_model" {
			p.Required = 2
		}
		out = append(out, p)
	}
	return out, nil
}

func (v *Plugin) compile(ctx context.Context, list []plugin.Observation, models []Spec, b baseline, c mainclient.Capabilities) (plugin.Proposal, error) {
	id := list[0].Model
	m := b.Model
	m.PreDelist = ""
	fresh := m.ID == ""
	p := plugin.Proposal{Domain: v.Domain(), Action: "update_price", Kind: "调价", Risk: plugin.L1, Observations: list}
	if fresh != list[0].NewModel || !fresh && m.Status != "active" && m.Status != "canary" {
		return p, errPolicy
	}
	payload := Payload{Dry: true, SKUs: slices.Clone(b.SKUs)}
	var text, summary strings.Builder
	var additions []SKU
	for _, o := range list {
		var d detail
		if json.Unmarshal(o.Detail, &d) != nil || o.Risk >= plugin.L3 || d.SKU.Model != id || d.SKU.ID != o.SKU || unfamiliar(d.Description) {
			return p, errPolicy
		}
		p.Risk = max(p.Risk, o.Risk)
		fmt.Fprintf(&text, "%s: %s\n", o.SKU, d.Description)
		idx := slices.IndexFunc(payload.SKUs, func(x SKU) bool { return x.ID == o.SKU })
		if idx < 0 {
			if len(o.Previous) != 0 {
				return p, errPolicy
			}
			additions = append(additions, d.SKU)
			continue
		}
		old := &payload.SKUs[idx]
		if len(o.Previous) != 1 || rat(old.Cost).Cmp(rat(o.Previous[0])) != 0 || old.Unit != d.SKU.Unit {
			return p, errPolicy
		}
		// A metadata repair cannot bypass the five-percent pricing gate.
		if !o.Repair || materialCostChange(old.Cost, d.SKU.Cost) {
			old.Cost = d.SKU.Cost
		}
		old.Material = d.SKU.Material
	}
	if fresh {
		family, _, _ := strings.Cut(id, "-")
		t, ok := templateFor(id, family, models)
		if !ok {
			return p, errPolicy
		}
		x, err := v.AI.extract(ctx, text.String(), t, c)
		if err != nil {
			return p, err
		}
		m = x.Spec
		m.ID = id
		m.Family = family
		m.Origin = origin
		m.Status = "canary"
		m.Res = nil
		m.Priority = max(0, t.Priority-1)
		if err = enforceFamily(&m); err != nil {
			return p, err
		}
		if x.Frames != m.Frames || x.Media != m.Media || x.Combined != m.Combined || x.Exclusive != m.Exclusive {
			summary.WriteString("分析建议与系列规则不同，已按协议校正首尾帧、参考素材和互斥能力。\n")
		}
		if exceedsTemplate(x, t) {
			summary.WriteString("部分建议超出同变体旧模板，请核对规格。\n")
		}
		m.Mode = "base_plus_second"
		if slices.ContainsFunc(additions, func(x SKU) bool { return x.Unit == "second" }) {
			if x.Granularity == "per_request" && !slices.ContainsFunc(additions, func(s SKU) bool { return s.Unit == "request" }) {
				return p, errPolicy // unresolved evidence, never price a possible flat fee by the second
			}
			m.Mode = "per_second"
		}
		p.Kind = "上线"
	}
	if !slices.Contains(c.Video.Adapters, m.Adapter) {
		return p, errPolicy
	}
	// The site forbids coupling a capability repair to a resolution expansion.
	// Re-observe the outstanding additions against the repaired revision.
	if !fresh && needsRepair(m) && familyDrift(m) {
		additions = nil
		payload.SKUs = slices.Clone(b.SKUs)
	}
	if len(additions) > 0 {
		var e error
		m, e = MergeModelSpec(m, additions, c.Video.Resolutions)
		if e != nil {
			return p, e
		}
		for _, x := range additions {
			if !slices.Contains(c.Video.Materials, x.Material) || x.Unit != "request" && x.Unit != "second" {
				return p, errPolicy
			}
			x.Min = m.Min
			x.Max = m.Max
			x.Granularity = "per_" + x.Unit
			x.Low = ceil(mul(rat(x.Cost), rat("0.5")), 100)
			x.High = ceil(mul(rat(x.Cost), rat("2")), 100)
			payload.SKUs = append(payload.SKUs, x)
		}
	}
	if !fresh && needsRepair(b.Model) && len(m.Res) == len(b.Model.Res) {
		if enforceFamily(&m) != nil {
			return p, errPolicy
		}
		metadata(&m)
		p.Kind = "规格修复"
	}
	slices.SortFunc(payload.SKUs, func(a, b SKU) int { return strings.Compare(a.ID, b.ID) })
	payload.Model = m
	p.StructureHash, p.CostHash = digests(payload.SKUs)
	before, _ := digests(b.SKUs)
	if fresh || p.StructureHash != before || p.Kind == "规格修复" {
		p.Action = "upsert_model"
		p.Risk = plugin.L2
		if !fresh && len(m.Res) > len(b.Model.Res) {
			p.Kind = "扩档"
			// A separate observation will reprice the old tiers. Publishing
			// their new costs here would consume that change without repricing.
			for i, x := range payload.SKUs {
				for _, old := range b.SKUs {
					if x.ID == old.ID {
						payload.SKUs[i].Cost = old.Cost
					}
				}
			}
			p.StructureHash, p.CostHash = digests(payload.SKUs)
		} else if p.Kind == "调价" {
			p.Kind = "路由更新"
		}
	}
	if slices.Contains(m.Res, "4k") {
		p.Required = 2
	}
	if v.tariffs(&p, &payload, b, &summary) != nil {
		return p, errPolicy
	}
	p.Video = plugin.JSON(payload)
	p.Summary = fmt.Sprintf("模型：%s（%s）\n声明规格：%d–%d 秒 · %s · 参考图 %d / 音频 %d / 视频 %d\n", id, p.Kind, m.Min, m.Max, strings.Join(m.Res, "/"), m.Images, m.Audios, m.Videos) + summary.String()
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
			return p, errPolicy
		}
	}
	if json.Unmarshal(proof, &prev) != nil || prev.Model.ID != m.ID || m.Status != "delisted" || m.PreDelist != "" && m.PreDelist != prev.Model.Status || prev.Model.Status != "active" && prev.Model.Status != "canary" {
		return p, errPolicy
	}
	m.Status = prev.Model.Status
	m.PreDelist = ""
	m.ReplacementModel = ""
	m.DelistedAt = nil
	m.PlazaNoticeUntil = nil
	v := Payload{Model: m, Dry: true, Updates: []Update{}}
	ids := []int64{}
	for _, u := range prev.Updates {
		i := slices.IndexFunc(b.Groups, func(g Group) bool { return g.ID == u.ID })
		if i < 0 || !b.Groups[i].Managed || u.Allow != "remove" || len(b.Groups[i].Cards) != 1 || m.Status == "canary" && !b.Groups[i].Canary {
			return p, errPolicy
		}
		ids = append(ids, u.ID)
		v.Updates = append(v.Updates, Update{ID: u.ID, Revision: b.Groups[i].revisionFor(m.ID), Allow: "add", Owner: "dispatch", Tiers: map[string]N{}})
	}
	p.Video = plugin.JSON(v)
	p.Summary = fmt.Sprintf("%s 的供应已稳定恢复。仅恢复下架前分组 %v 的授权，保留原价和人工设置，清除下架公告及替代推荐。", m.ID, ids)
	return p, nil
}
