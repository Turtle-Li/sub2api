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

func priceNotBelow(low, high Price, m Spec) bool {
	if m.Mode == "base_plus_second" {
		return rat(low.Base).Cmp(rat(high.Base)) >= 0 || rat(low.At(m.Max)).Cmp(rat(high.At(m.Max))) >= 0
	}
	return rat(low.Base).Cmp(rat(high.Base)) >= 0
}

func strictlyLower(next, prev Price, m Spec) bool {
	if m.Mode == "base_plus_second" {
		bCmp := rat(next.Base).Cmp(rat(prev.Base))
		sCmp := rat(next.Step).Cmp(rat(prev.Step))
		return bCmp <= 0 && sCmp <= 0 && (bCmp < 0 || sCmp < 0)
	}
	return rat(next.Base).Cmp(rat(prev.Base)) < 0
}

func materialCostChange(old, next N) bool {
	return rat(next).Cmp(mul(rat(old), rat("1.05"))) >= 0 || rat(next).Cmp(mul(rat(old), rat("0.95"))) <= 0
}
func appliesTo(g Group, m Spec, fresh bool) bool {
	return g.Managed && (m.Status != "canary" || g.Canary) && (fresh && g.Canary || !fresh && slices.Contains(g.Allow, m.ID))
}

// Evaluate all groups before changing the shared cost. Only a rise requiring
// a separate retail adjustment is deferred during a structural publication.
func (v *Plugin) tariffs(p *plugin.Proposal, z *Payload, b baseline) error {
	m := z.Model
	fresh := b.Model.ID == ""
	structural := !fresh && !slices.Equal(b.Model.Res, m.Res)
	archiveChange := len(m.ArchivedResolutions) != len(b.Model.ArchivedResolutions) || !maps.Equal(m.ArchivedResolutions, b.Model.ArchivedResolutions)
	old := Payload{Model: b.Model, SKUs: b.SKUs}
	for i := range p.Observations {
		p.Observations[i].Lower = false
	}
	for _, g := range b.Groups {
		if !appliesTo(g, m, fresh) {
			continue
		}
		if len(g.Cards) > 1 || !fresh && len(g.Cards) != 1 {
			return policyReason("分组 #%d 需要唯一价卡，当前有 %d 张。", g.ID, len(g.Cards))
		}
		if fresh && len(g.Cards) > 0 {
			continue
		}
		u := Update{ID: g.ID, Owner: "dispatch", Allow: "keep", Revision: g.revisionFor(m.ID), Tiers: map[string]N{}}
		if fresh {
			u.Allow = "add"
		}
		z.Updates = append(z.Updates, u)
	}
	if len(z.Updates) == 0 {
		return policyReason("无可写受管分组，请检查 %d 个分组的白名单和灰度权限。", len(b.Groups))
	}
	cards := map[int64]Card{}
	factors := map[int64]N{}
	for _, g := range b.Groups {
		if len(g.Cards) == 1 {
			cards[g.ID] = g.Cards[0]
		}
		factors[g.ID] = g.Factor
	}
	for _, res := range m.Res {
		tier := tierPayload(*z, res, b)
		x, ok := primarySKU(tier, res)
		if !ok {
			if e := upstreamCoverage(*z, b, p.Observations); e != nil {
				return e
			}
			if m.Videos > 0 {
				nvTier := tier
				nvTier.Model.Videos = 0
				if nvSKU, hasNV := primarySKU(nvTier, res); hasNV {
					return policyReason("%s 档位缺少支持参考视频的主渠道（当前主渠道 %s 仅支持无参考视频，按次备渠道在短时长下无法覆盖毛利底线），已暂停自动更新。", res, nvSKU.ID)
				}
			}
			return policyReason("%s 档位缺少覆盖 %d–%d 秒及画幅 %v 的主渠道，候选 %s。", res, m.Min, m.Max, m.Ratios, skuNames(z.SKUs, res))
		}
		_, restoring := b.Model.ArchivedResolutions[res]
		added := !restoring && !slices.Contains(b.Model.Res, res)
		prev, had := primarySKU(tierPayload(old, res, b), res)
		if restoring {
			for _, s := range b.SKUs {
				if s.ID == x.ID {
					prev, had = s, true
					break
				}
			}
		}
		// A new backup alone is never a signal to rewrite the retail card.
		if !restoring && !added && (!had || rat(prev.Cost).Cmp(rat(x.Cost)) == 0) {
			continue
		}
		rising := had && rat(x.Cost).Cmp(rat(prev.Cost)) > 0 && (!restoring || materialCostChange(prev.Cost, x.Cost))
		target, err := v.Rules.Price(x.Cost, m.Mode, res, m.Min, m.Max)
		if err != nil {
			return policyReason("%s 档位 SKU %s 的成本、时长或加价规则无效。", res, x.ID)
		}
		for i := range z.Updates {
			u := &z.Updates[i]
			card := cards[u.ID]
			price := priceAt(tiers(card), m, res)
			if !added {
				if !plugin.Positive(price.Base) || m.Mode == "base_plus_second" && !plugin.Positive(price.Step) {
					return policyReason("分组 #%d 的 %s 档位原售价无效，无法安全改价。", u.ID, res)
				}
				atTarget := rat(price.Base).Cmp(rat(target.Base)) >= 0 && (target.Step == "" || rat(price.Step).Cmp(rat(target.Step)) >= 0)
				if coverage(tier, res, price, factors[u.ID]) && (!rising || atTarget) {
					continue
				}
				if structural && rising && !restoring {
					for j, s := range z.SKUs {
						if s.Res != res || s.Unit != x.Unit {
							continue
						}
						for _, prior := range b.SKUs {
							if prior.ID == s.ID && rat(prior.Cost).Cmp(rat(s.Cost)) < 0 {
								z.SKUs[j].Cost = prior.Cost
							}
						}
					}
					break
				}
				if card.Owner != "dispatch" || structural && !restoring {
					return policyReason("分组 #%d 的 %s 档位需上调售价；人工价卡或档位调整单不能修改原价，请单独核价。", u.ID, res)
				}
			}
			if len(u.Tiers) == 0 {
				u.Tiers = tiers(card)
			}
			// Never reduce one component of a base/step pair to raise the other.
			if target.Step != "" {
				if !added && rat(price.Base).Cmp(rat(target.Base)) > 0 {
					u.Tiers[res+":base"] = price.Base
				} else {
					u.Tiers[res+":base"] = target.Base
				}
				if !added && rat(price.Step).Cmp(rat(target.Step)) > 0 {
					u.Tiers[res+":step"] = price.Step
				} else {
					u.Tiers[res+":step"] = target.Step
				}
			} else {
				u.Tiers[res] = target.Base
			}
			key := m.ID + ":" + res
			if !slices.Contains(p.RetailTiers, key) {
				p.RetailTiers = append(p.RetailTiers, key)
			}
		}
	}
	for i := range z.Updates {
		u := &z.Updates[i]
		card := cards[u.ID]
		if !archiveChange && !fresh && len(m.Res) > 1 && card.Owner == "dispatch" && (card.Lock == nil || !time.Now().Before(*card.Lock)) {
			ordered := tierOrder(nil, m.Res)
			cur := u.Tiers
			if len(cur) == 0 {
				cur = tiers(card)
			}
			for idx := len(ordered) - 2; idx >= 0; idx-- {
				lowRes, highRes := ordered[idx], ordered[idx+1]
				if !slices.Contains(b.Model.Res, lowRes) {
					continue
				}
				lowP, highP := priceAt(cur, m, lowRes), priceAt(cur, m, highRes)
				if !plugin.Positive(lowP.Base) || !plugin.Positive(highP.Base) || !priceNotBelow(lowP, highP, m) {
					continue
				}
				lowTier := tierPayload(*z, lowRes, b)
				lowSKU, ok := primarySKU(lowTier, lowRes)
				if !ok {
					continue
				}
				targetLow, err := v.Rules.Price(lowSKU.Cost, m.Mode, lowRes, m.Min, m.Max)
				if err != nil || !strictlyLower(targetLow, lowP, m) || priceNotBelow(targetLow, highP, m) || !coverage(lowTier, lowRes, targetLow, factors[u.ID]) {
					continue
				}
				if len(u.Tiers) == 0 {
					u.Tiers = tiers(card)
				}
				if targetLow.Step != "" {
					u.Tiers[lowRes+":base"] = targetLow.Base
					u.Tiers[lowRes+":step"] = targetLow.Step
				} else {
					u.Tiers[lowRes] = targetLow.Base
				}
				cur = u.Tiers
				key := m.ID + ":" + lowRes
				if !slices.Contains(p.RetailTiers, key) {
					p.RetailTiers = append(p.RetailTiers, key)
				}
				if !slices.Contains(p.LadderTiers, key) {
					p.LadderTiers = append(p.LadderTiers, key)
				}
				p.Risk = max(p.Risk, plugin.L2)
			}
		}
		t := u.Tiers
		if len(t) == 0 {
			t = tiers(card)
		} else if card.Lock != nil && time.Now().Before(*card.Lock) {
			return policyReason("分组 #%d 的价卡锁定至 %s，禁止修改价格或档位。", u.ID, card.Lock.Format(time.RFC3339))
		}
		if !check(*z, Update{Tiers: t}, factors[u.ID], b) {
			p.Reason = fmt.Sprintf("分组 #%d 最低倍率 %s 下，档位 %v 的 %d–%d 秒报价未覆盖成本 × 1.20。", u.ID, factors[u.ID], m.Res, m.Min, m.Max)
			p.Kind = "财务隔离"
			p.Risk = plugin.L3
		}
	}
	if p.Action == "update_price" && slices.ContainsFunc(z.Updates, func(u Update) bool { return len(u.Tiers) == 0 }) {
		p.Action = "upsert_model"
		p.Risk = max(p.Risk, plugin.L2)
		if len(p.RetailTiers) == 0 && p.Kind == "调价" {
			p.Kind = "成本更新"
		}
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
