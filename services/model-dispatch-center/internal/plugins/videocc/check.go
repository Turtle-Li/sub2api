package videocc

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func (x SKU) at(s int) N {
	if x.Unit == "second" {
		return N(mul(rat(x.Cost), big.NewRat(int64(s), 1)).FloatString(8))
	}
	return x.Cost
}

func primarySKU(p Payload, res string) (SKU, bool) {
	var best SKU
	for _, x := range p.SKUs {
		if x.Res != res ||
			x.Status != "active" && x.Status != "canary" ||
			x.Min > p.Model.Min ||
			x.Max < p.Model.Max ||
			!plugin.Positive(x.Cost) ||
			!ledgerPrecision(x.Cost) ||
			x.Material != "all" {
			continue
		}
		if p.Model.Mode == "per_second" && x.Unit != "second" || p.Model.Mode == "base_plus_second" && x.Unit != "request" && x.Unit != "call" {
			continue
		}
		if best.ID == "" || rat(x.Cost).Cmp(rat(best.Cost)) < 0 {
			best = x
		}
	}
	return best, best.ID != ""
}

func window(x SKU, p Price, f N) string {
	first, last := 0, 0
	for s := max(x.Min, p.Min); s <= min(x.Max, 120); s++ {
		if Floor(p.At(s), x.at(s), f) {
			if first == 0 {
				first = s
			}
			last = s
		}
	}
	if first == 0 {
		return "无"
	}
	return fmt.Sprintf("%d–%ds", first, last)
}

func check(p Payload, u Update, f N) bool {
	m := p.Model
	if m.Min < 1 || m.Max < m.Min || m.Max > 120 || len(m.Res) == 0 || !plugin.Positive(f) {
		return false
	}
	for _, res := range m.Res {
		x, ok := primarySKU(p, res)
		if !ok {
			return false
		}
		price := Price{Base: u.Tiers[res], Min: m.Min}
		if m.Mode == "base_plus_second" {
			price.Base = u.Tiers[res+":base"]
			price.Step = u.Tiers[res+":step"]
			if !plugin.Positive(price.Step) {
				return false
			}
		} else if m.Mode != "per_second" {
			return false
		}
		for s := m.Min; s <= m.Max; s++ {
			if !Floor(price.At(s), x.at(s), f) {
				return false
			}
		}
	}
	return true
}

func (*Plugin) ValidateRevisions(p plugin.Proposal, plan plugin.Plan) bool {
	var v Payload
	var rev struct {
		Groups map[string]int64 `json:"group_pricing_revisions"`
	}
	var summary struct {
		Checks []struct {
			OK bool `json:"ok"`
		} `json:"primary_checks"`
	}
	if json.Unmarshal(p.Video, &v) != nil || json.Unmarshal(plan.Revisions, &rev) != nil {
		return false
	}
	if p.Action == "delist_model" {
		if !validDelist(p, v) || plan.Risk != "L2" || plan.Eligible || rev.Groups == nil || len(rev.Groups) != len(v.Updates) {
			return false
		}
	} else if json.Unmarshal(plan.Margin, &summary) != nil || len(summary.Checks) == 0 {
		return false
	}
	for _, c := range summary.Checks {
		if !c.OK {
			return false
		}
	}
	for _, u := range v.Updates {
		n, ok := rev.Groups[fmt.Sprintf("%d:%s", u.ID, v.Model.ID)]
		if !ok || n != u.Revision {
			return false
		}
	}
	return true
}

func (*Plugin) CheckPlan(p plugin.Proposal, f N) error {
	var v Payload
	if p.Action == "delist_model" {
		if json.Unmarshal(p.Video, &v) != nil || !validDelist(p, v) {
			return errors.New("invalid L2 delisting")
		}
		return nil
	}
	bad := errors.New("primary SKU floor failed")
	if json.Unmarshal(p.Video, &v) != nil || len(v.Updates) == 0 {
		return bad
	}
	for _, u := range v.Updates {
		if !check(v, u, f) {
			return bad
		}
	}
	return nil
}

func (*Plugin) Verify(p plugin.Proposal, c plugin.MainCatalog, revs map[string]int64) bool {
	var v Payload
	var groups []Group
	var reg Registry
	if json.Unmarshal(p.Video, &v) != nil || json.Unmarshal(c.Groups, &groups) != nil || json.Unmarshal(c.Registry, &reg) != nil {
		return false
	}
	if p.Action == "delist_model" {
		return validDelist(p, v) && verifyDelist(v, reg.Models, groups, revs)
	}
	if len(v.Updates) == 0 {
		return false
	}
	for _, sku := range v.SKUs {
		if !slices.ContainsFunc(reg.SKUs, func(x SKU) bool {
			return x.ID == sku.ID && x.Model == sku.Model && x.Unit == sku.Unit && rat(x.Cost).Cmp(rat(sku.Cost)) == 0
		}) {
			return false
		}
	}
	for _, u := range v.Updates {
		ok := false
		for _, g := range groups {
			if g.ID != u.ID || !g.Managed || u.Allow == "add" && !slices.Contains(g.Allow, v.Model.ID) {
				continue
			}
			for _, card := range g.Cards {
				if card.Model != v.Model.ID {
					continue
				}
				if card.Revision != revs[fmt.Sprintf("%d:%s", g.ID, card.Model)] ||
					card.Revision <= u.Revision ||
					card.Owner != "dispatch" ||
					card.Mode != v.Model.Mode ||
					card.Currency != "CNY" ||
					len(card.Tiers) != len(u.Tiers) {
					return false
				}
				for k, val := range u.Tiers {
					if rat(val).Cmp(rat(card.Tiers[k])) != 0 {
						return false
					}
				}
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	return true
}
