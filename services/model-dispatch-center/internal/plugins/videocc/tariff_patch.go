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
	var protectedWhy error
	changed := map[string]bool{}
	for _, res := range m.Res {
		x, ok := primarySKU(tierPayload(*z, res, b), res)
		if !ok {
			if e := upstreamCoverage(*z, b, p.Observations); e != nil {
				return e
			}
			return policyReason("%s 档位缺少覆盖 %d–%d 秒及画幅 %v 的 %s 主渠道，候选 %s。", res, m.Min, m.Max, m.Ratios, m.Mode, skuNames(z.SKUs, res))
		}
		prev, had := primarySKU(tierPayload(old, res, b), res)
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
			return policyReason("分组 #%d 需要唯一价卡，当前有 %d 张。", g.ID, len(g.Cards))
		}
		if fresh {
			if !g.Canary || card.Model != "" {
				continue
			}
			u.Allow = "add"
		}
		protected := !fresh && (card.Owner != "dispatch" || card.Lock != nil && card.Lock.After(time.Now()))
		if protected {
			lock := ""
			if card.Lock != nil && card.Lock.After(time.Now()) {
				lock = "，锁至 " + card.Lock.Format(time.RFC3339)
			}
			protectedWhy = policyReason("分组 #%d 的 %s（SKU %s）为人工价卡或锁定中（归属 %s%s），禁止自动改价。", g.ID, p.Observations[0].Tier, p.Observations[0].SKU, card.Owner, lock)
		}
		if protected && p.Action == "update_price" {
			continue
		}
		t := tiers(card)
		written := false
		for _, res := range m.Res {
			x, _ := primarySKU(tierPayload(*z, res, b), res)
			price := priceAt(t, m, res)
			if changed[res] && !protected {
				next, err := v.Rules.Price(x.Cost, m.Mode, res, m.Min, m.Max)
				if err != nil {
					return policyReason("%s 档位 SKU %s 成本 %s、时长 %d–%d 秒或加价规则无效。", res, x.ID, x.Cost, m.Min, m.Max)
				}
				if !fresh && slices.Contains(b.Model.Res, res) && !plugin.Positive(price.Base) {
					return policyReason("分组 #%d 的 %s 档位原售价无效，无法安全改价。", g.ID, res)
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
			for _, alt := range z.SKUs {
				if slices.ContainsFunc(p.Observations, func(o plugin.Observation) bool { return o.SKU == alt.ID }) && alt.Res == res && alt.Unit == "request" && x.Unit == "second" && (alt.Status == "active" || alt.Status == "canary") {
					safe := window(alt, price, g.Factor)
					if safe == "无" {
						safe = "没有满足毛利地板的时长"
					} else {
						safe += " 内均满足毛利地板"
					}
					fmt.Fprintf(text, "  • 内部按次调控/备选 %s（%s/次）：%s（分组 #%d，仅限适用素材和画幅）。\n", alt.ID, money(alt.Cost), safe, g.ID)
				}
			}
		}
		if !check(*z, Update{Tiers: t}, g.Factor, b) {
			if protected {
				return protectedWhy
			}
			p.Reason = fmt.Sprintf("分组 #%d 最低倍率 %s 下，档位 %v 的 %d–%d 秒报价未覆盖成本 × 1.20。", g.ID, g.Factor, m.Res, m.Min, m.Max)
			p.Kind = "财务隔离"
			p.Risk = plugin.L3
		}
		if written {
			u.Tiers = t
		}
		z.Updates = append(z.Updates, u)
	}
	if len(z.Updates) == 0 {
		if protectedWhy != nil {
			return protectedWhy
		}
		return policyReason("无可写受管分组（状态 %s，检查 %d 个分组的白名单和灰度权限）。", m.Status, len(b.Groups))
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
