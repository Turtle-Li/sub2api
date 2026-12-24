package videocc

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func modelBase(reg Registry, groups []Group, id string) baseline {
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
		if len(g.Cards) == 0 {
			g.Cards = nil
		}
		if id == wanID {
			if prices := g.HybridVideoPrices[wanTarget]; prices != nil {
				g.HybridVideoPrices = map[string]map[string]N{wanTarget: prices}
			} else {
				g.HybridVideoPrices = nil
			}
			g.Allow = slices.DeleteFunc(slices.Clone(g.Allow), func(v string) bool { return v != wanTarget && v != id })
		} else {
			g.HybridVideoPrices = nil
			if slices.Contains(g.Allow, id) {
				g.Allow = []string{id}
			} else {
				g.Allow = nil
			}
		}
		base.Groups = append(base.Groups, g)
	}
	return base
}

// Ignore only group-wide CAS counters. Card revision, price, ownership, lock,
// target grants, group policies, model and SKU set must all still match.
func fingerprint(b baseline) string {
	slices.SortFunc(b.SKUs, func(x, y SKU) int { return strings.Compare(x.ID, y.ID) })
	slices.SortFunc(b.Groups, func(x, y Group) int {
		if x.ID < y.ID {
			return -1
		}
		if x.ID > y.ID {
			return 1
		}
		return 0
	})
	for i, g := range b.Groups {
		b.Groups[i].Revision = 0
		for j := range g.Cards {
			g.Cards[j].Revision = 0
		}
	}
	return plugin.Hash(plugin.JSON(b))
}

func (*Plugin) TariffHash(p plugin.Proposal) string {
	var z Payload
	var old baseline
	if json.Unmarshal(p.Video, &z) != nil || json.Unmarshal(p.Before, &old) != nil {
		return ""
	}
	for i := range z.Updates {
		z.Updates[i].Revision = 0
	}
	return plugin.Hash(plugin.JSON([]any{p.Action, p.Required, z, fingerprint(old)}))
}

func (*Plugin) Rebase(p plugin.Proposal, c plugin.MainCatalog) (plugin.Proposal, error) {
	var reg Registry
	var groups []Group
	var old baseline
	var z Payload
	if json.Unmarshal(c.Registry, &reg) != nil || json.Unmarshal(c.Groups, &groups) != nil || json.Unmarshal(p.Before, &old) != nil || json.Unmarshal(p.Video, &z) != nil {
		return p, errors.New("主站目录或冻结快照无法解析")
	}
	current := modelBase(reg, groups, z.Model.ID)
	before := plugin.JSON(current)
	if fingerprint(old) != fingerprint(current) {
		return p, errors.New("主站模型规格、SKU、分组授权或价卡已变化，需重新审批")
	}
	if !validTierPatch(p, z, current) {
		return p, errors.New("档位、保留售价或人工价卡保护条件不符，需重新审批")
	}
	for i, u := range z.Updates {
		idx := slices.IndexFunc(groups, func(g Group) bool { return g.ID == u.ID })
		if idx < 0 {
			return p, errors.New("目标分组已移除")
		}
		z.Updates[i].Revision = groups[idx].revisionFor(z.Model.ID)
	}
	p.Video = plugin.JSON(z)
	p.Before = before
	return p, nil
}
