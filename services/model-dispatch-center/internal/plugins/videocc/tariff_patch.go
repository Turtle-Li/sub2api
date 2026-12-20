package videocc

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func tiers(c Card) map[string]N {
	t := maps.Clone(c.Tiers)
	if t == nil {
		t = map[string]N{}
	}
	for k, v := range c.Tiers {
		if res, ok := strings.CutSuffix(k, ":nv:second"); ok && t[res] == "" {
			t[res] = v
			delete(t, k)
		}
	}
	return t
}
func priceAt(t map[string]N, m Spec, res string) Price {
	if m.Mode == "base_plus_second" {
		return Price{t[res+":base"], t[res+":step"], m.Min}
	}
	return Price{Base: t[res], Min: m.Min}
}

func materialCostChange(old, next N) bool {
	return rat(next).Cmp(mul(rat(old), rat("1.05"))) >= 0 || rat(next).Cmp(mul(rat(old), rat("0.95"))) <= 0
}
func (v *Plugin) tariffs(p *plugin.Proposal, z *Payload, b baseline, text *strings.Builder) error {
	m := z.Model
	fresh := b.Model.ID == ""
	old := Payload{Model: b.Model, SKUs: b.SKUs}
	changed := map[string]bool{}
	for _, res := range m.Res {
		x, ok := primarySKU(*z, res)
		if !ok {
			return errPolicy
		}
		prev, had := primarySKU(old, res)
		// New backups (including cheaper ones) never set the retail price.
		changed[res] = fresh || !slices.Contains(b.Model.Res, res) || had && prev.ID == x.ID && rat(prev.Cost).Cmp(rat(x.Cost)) != 0 && p.Kind != "扩档"
	}
	if p.Action == "update_price" && !slices.Contains(slices.Collect(maps.Values(changed)), true) {
		p.Action = "upsert_model"
		p.Kind = "路由更新"
		p.Risk = plugin.L2
	}
	for _, g := range b.Groups {
		if !g.Managed || m.Status == "canary" && !g.Canary || !fresh && !slices.Contains(g.Allow, m.ID) {
			continue
		}
		u := Update{ID: g.ID, Owner: "dispatch", Allow: "keep", Revision: g.revisionFor(m.ID), Tiers: map[string]N{}}
		var card Card
		if len(g.Cards) == 1 {
			card = g.Cards[0]
		} else if !fresh || len(g.Cards) > 1 {
			return errPolicy
		}
		if fresh {
			if !g.Canary || card.Model != "" {
				continue
			}
			u.Allow = "add"
		}
		protected := !fresh && (card.Owner != "dispatch" || card.Lock != nil && card.Lock.After(time.Now()))
		if protected && p.Action == "update_price" {
			continue
		}
		t := tiers(card)
		written := false
		for _, res := range m.Res {
			x, _ := primarySKU(*z, res)
			price := priceAt(t, m, res)
			if changed[res] && !protected {
				next, err := v.Rules.Price(x.Cost, m.Mode, res, m.Min, m.Max)
				if err != nil {
					return err
				}
				if !fresh && slices.Contains(b.Model.Res, res) && !plugin.Positive(price.Base) {
					return errPolicy
				}
				tier := m.ID + ":" + res
				if (rat(next.Base).Cmp(rat(price.Base)) != 0 || rat(next.Step).Cmp(rat(price.Step)) != 0) && !slices.Contains(p.RetailTiers, tier) {
					p.RetailTiers = append(p.RetailTiers, tier)
				}
				if rat(next.Base).Cmp(rat(price.Base)) < 0 || rat(next.Step).Cmp(rat(price.Step)) < 0 {
					p.Risk = plugin.L2
					for i, o := range p.Observations {
						if o.Tier == m.ID+":"+res {
							p.Observations[i].Lower = true
						}
					}
				}
				if next.Step != "" {
					t[res+":base"] = next.Base
					t[res+":step"] = next.Step
				} else {
					t[res] = next.Base
				}
				price = next
				written = true
			}
			unit := "秒"
			sale := fmt.Sprintf("¥%s/秒", price.Base)
			if price.Step != "" {
				unit = "次"
				sale = fmt.Sprintf("起步 ¥%s（含 %d 秒），续秒 ¥%s", price.Base, m.Min, price.Step)
			}
			fmt.Fprintf(text, "分组 #%d · %s 售价：%s（主渠道 %s 上游成本 ¥%s/%s）\n", g.ID, res, sale, x.ID, x.Cost, unit)
			for _, n := range []int{5, 15} {
				s := max(m.Min, min(n, m.Max))
				fmt.Fprintf(text, "  • %ds 示例：%s\n", s, plugin.Example(price.At(s), x.at(s)))
			}
			for _, alt := range z.SKUs {
				if alt.Res == res && alt.Unit == "request" && x.Unit == "second" && (alt.Status == "active" || alt.Status == "canary") {
					safe := window(alt, price, g.Factor)
					if safe == "无" {
						safe = "没有满足毛利地板的时长"
					} else {
						safe += " 内均满足毛利地板"
					}
					fmt.Fprintf(text, "  • 内部按次调控/备选 %s（¥%s/次）：%s；比主渠道更省钱且合规：%s（仅限适用素材和画幅）。\n", alt.ID, alt.Cost, safe, savings(alt, x, price, g.Factor))
				}
			}
		}
		if !check(*z, Update{Tiers: t}, g.Factor) {
			if protected {
				return errPolicy
			}
			p.Kind = "财务隔离"
			p.Risk = plugin.L3
		}
		if written {
			u.Tiers = t
		} else {
			fmt.Fprintf(text, "分组 #%d 只更新路由或规格，价卡和归属不变。\n", g.ID)
		}
		z.Updates = append(z.Updates, u)
	}
	if len(z.Updates) == 0 {
		return errPolicy
	}
	return nil
}
func savings(alt, primary SKU, p Price, f N) string {
	end := min(alt.Max, primary.Max, 120)
	for s := max(alt.Min, primary.Min, p.Min); s <= end; s++ {
		if Floor(p.At(s), alt.at(s), f) && rat(alt.at(s)).Cmp(rat(primary.at(s))) < 0 {
			return fmt.Sprintf("%d–%ds", s, end)
		}
	}
	return "无"
}
