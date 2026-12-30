package videocc

import (
	"context"
	"fmt"
	"maps"
	"math/big"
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
	return Price{
		PerSec: t[res],
		Base:   t[res+":base"],
		Step:   t[res+":step"],
		Min:    m.Min,
	}
}

func writeTierPrice(t map[string]N, res string, p Price) {
	delete(t, res)
	delete(t, res+":base")
	delete(t, res+":step")
	if p.HasPerSec() {
		t[res] = p.PerSec
	}
	if p.HasRamp() {
		t[res+":base"] = p.Base
		t[res+":step"] = p.Step
	}
}

// priceNotBelow checks every second in [Min, Max] so hybrid crossover curves
// can never invert adjacent resolution tiers in the middle of the range.
func priceNotBelow(low, high Price, m Spec) bool {
	if !low.Valid() || !high.Valid() {
		return false
	}
	for s := m.Min; s <= m.Max; s++ {
		if rat(low.At(s)).Cmp(rat(high.At(s))) >= 0 {
			return true
		}
	}
	return false
}

// priceStrictlyAbove reports whether a lower resolution costs strictly more than
// a higher resolution at any second in [Min, Max].
func priceStrictlyAbove(low, high Price, m Spec) bool {
	if !low.Valid() || !high.Valid() {
		return false
	}
	for s := m.Min; s <= m.Max; s++ {
		if rat(low.At(s)).Cmp(rat(high.At(s))) > 0 {
			return true
		}
	}
	return false
}

func strictlyLower(next, prev Price, m Spec) bool {
	if !next.Valid() || !prev.Valid() {
		return false
	}
	anyLess := false
	for s := m.Min; s <= m.Max; s++ {
		cmp := next.atRat(s).Cmp(prev.atRat(s))
		if cmp > 0 {
			return false
		}
		if cmp < 0 {
			anyLess = true
		}
	}
	return anyLess
}

func materialCostChange(old, next N) bool {
	return rat(next).Cmp(mul(rat(old), rat("1.05"))) >= 0 || rat(next).Cmp(mul(rat(old), rat("0.95"))) <= 0
}

func appliesTo(g Group, m Spec, fresh bool) bool {
	return g.Managed && (m.Status != "canary" || g.Canary) && (fresh && g.Canary || !fresh && slices.Contains(g.Allow, m.ID))
}

func deterministicTierTarget(rules Rules, tier Payload, res string, factor N) (Price, error) {
	m := tier.Model
	sup := analyzeTierSupply(tier, res)
	if !sup.AnyFull {
		return Price{}, fmt.Errorf("no full coverage for %s", res)
	}
	var secCost, reqCost N
	if sup.SecFull {
		secCost = sup.WorstSec.Cost
	}
	if sup.ReqFull {
		reqCost = sup.WorstReq.Cost
	}
	if secCost == "" && reqCost == "" {
		// Mixed partial windows (e.g. per-second covers 10-45s, per-request covers 5-9s):
		// fall back to worst per-second/request cost across the entire range.
		var worstCost = rat("0")
		for s := m.Min; s <= m.Max; s++ {
			if c, ok := worstCellCheapestCost(tier, res, s); ok && c.Cmp(worstCost) > 0 {
				worstCost = c
			}
		}
		reqCost = N(worstCost.FloatString(6))
	}
	return rules.PriceTier(secCost, reqCost, reqCost, factor, res, m.Min, m.Max)
}

func allowedPricingModes(sup tierSupply, baseline Price) []string {
	switch {
	case sup.ReqFull && (!sup.SecFull || baseline.Shape() == "base_plus_second"):
		return []string{"base_plus_second"}
	case sup.SecFull && sup.ReqFull:
		return []string{"per_second", "hybrid_ramp"}
	case sup.SecFull:
		return []string{"per_second"}
	default:
		return nil // partial windows: deterministic only
	}
}

func optionalDecrease(reason string) bool {
	return reason == "per_sec_recovered" || reason == "overprice_or_drop" || reason == "severe_overprice"
}

func reasonKey(group int64, tier string) string {
	return fmt.Sprintf("%s#%d", tier, group)
}

// For a previously sold lower tier only, prove that retaining its old
// curve would invert a newly available higher tier. Ordinary discounts
// (including ties on a brand new tier) keep their cooldown.
func requiredLadderCut(old, m Spec, res string, prev Price, next map[string]N) bool {
	if !slices.Contains(old.Res, res) {
		return false
	}
	shared := Spec{Min: max(old.Min, m.Min), Max: min(old.Max, m.Max)}
	low := priceAt(next, m, res)
	if !strictlyLower(low, prev, shared) {
		return false
	}
	ordered := tierOrder(nil, m.Res)
	required := false
	for _, hi := range ordered[slices.Index(ordered, res)+1:] {
		if slices.Contains(old.Res, hi) {
			continue
		}
		high := priceAt(next, m, hi)
		if !high.Valid() || priceNotBelow(low, high, m) {
			return false
		}
		_, restored := old.ArchivedResolutions[hi]
		if priceStrictlyAbove(prev, high, shared) || restored && priceNotBelow(prev, high, shared) {
			required = true
		}
	}
	return required
}

// Fit a cent-rounded ramp above the low tier (+1 cent) and no lower
// than the existing high tier or its floor-safe baseline. Check every
// duration because the binding constraint can be a hybrid crossover.
func liftedTierTarget(m Spec, low, current, baseline Price) Price {
	required := func(sec int) *big.Rat {
		return maxRat(addRat(low.atRat(sec), rat("0.01")), maxRat(current.atRat(sec), baseline.atRat(sec)))
	}
	base := ceil(required(m.Min), 100)
	step := rat("0.01")
	for sec := m.Min + 1; sec <= m.Max; sec++ {
		step = maxRat(step, divRat(subRat(required(sec), rat(base)), big.NewRat(int64(sec-m.Min), 1)))
	}
	slope := ceil(step, 100)
	base = ceil(maxRat(rat(base), mul(rat(slope), big.NewRat(int64(m.Min), 1))), 100)
	return Price{Min: m.Min, Base: base, Step: slope}
}

// A recovered per-second arm can cross the old request ramp at long
// durations. Keep the old ramp as the upper bound where it is cheaper.
func recoveryTarget(m Spec, cur, target Price) Price {
	if cur.Shape() == "base_plus_second" && target.HasPerSec() && cur.Min == m.Min && target.atRat(m.Max).Cmp(cur.atRat(m.Max)) > 0 {
		hybrid := Price{Min: m.Min, PerSec: target.PerSec, Base: cur.Base, Step: cur.Step}
		if validateRetailCurve(hybrid, m.Min, m.Max) {
			return hybrid
		}
	}
	return target
}

// Derive audit and cooldown facts from the final keys, after all group and ladder fixes.
func recordRetailChanges(p *plugin.Proposal, b baseline, m Spec, u Update, reasons map[string]string) (bool, error) {
	card, _ := originalCard(b, u.ID)
	old, next := tiers(card), u.Tiers
	if len(next) == 0 {
		next = old
	}
	decreased := false
	for _, res := range m.Res {
		prev, price := priceAt(old, b.Model, res), priceAt(next, m, res)
		changed := !pricesEqual(price, prev) || rampShift(price, prev)
		if changed && !validateRetailCurve(price, m.Min, m.Max) {
			return false, policyReason("分组 #%d 的 %s 档位零售曲线不合规。", u.ID, res)
		}
		if !changed {
			continue
		}
		key := m.ID + ":" + res
		reason := reasons[res]
		if reason == "" {
			reason = "min_seconds_shift"
		}
		if p.RepriceReasons == nil {
			p.RepriceReasons = map[string]string{}
		}
		p.RepriceReasons[reasonKey(u.ID, key)] = reason
		if !slices.Contains(p.RetailTiers, key) {
			p.RetailTiers = append(p.RetailTiers, key)
		}
		required := (reason == "per_sec_recovered" || reason == "ladder") && requiredLadderCut(b.Model, m, res, prev, next)
		if required {
			p.RequiredLadderCuts = append(p.RequiredLadderCuts, reasonKey(u.ID, key))
		}
		if (reason == "ladder" || required) && !slices.Contains(p.LadderTiers, key) {
			p.LadderTiers = append(p.LadderTiers, key)
		}
		lower := retailLower(price, prev, m, b.Model)
		if lower || prev.Shape() != price.Shape() || reason == "floor_guard" || reason == "degraded_to_request" || reason == "ladder_lift" {
			p.Risk = max(p.Risk, plugin.L2)
		}
		if lower {
			decreased = true
			for i := range p.Observations {
				if p.Observations[i].Tier == key {
					p.Observations[i].Lower = true
				}
			}
		}
	}
	return decreased, nil
}

// Evaluate all groups before changing the shared cost. Supports pure per-second,
// pure per-request (base+step), hybrid ramp (no flat cap), L2 price drops, and
// optional GPT-6.3-Astra pricing strategy advisor guarded by deterministic big.Rat checks.
func (v *Plugin) tariffs(ctx context.Context, p *plugin.Proposal, z *Payload, b baseline) (string, error) {
	m := z.Model
	fresh := b.Model.ID == ""
	oldSpec := b.Model
	if fresh {
		oldSpec = m
	}
	structural := !fresh && !slices.Equal(b.Model.Res, m.Res)
	audit := dailyAudit(p.Observations)
	old := Payload{Model: b.Model, SKUs: b.SKUs}
	floor := v.Rules.Floor()
	for i := range p.Observations {
		p.Observations[i].Lower = false
	}
	for _, g := range b.Groups {
		if !appliesTo(g, m, fresh) {
			continue
		}
		if audit && (len(g.Cards) != 1 || g.Cards[0].Owner != "dispatch" || g.Cards[0].Lock != nil && time.Now().Before(*g.Cards[0].Lock)) {
			continue
		}
		if len(g.Cards) > 1 || !fresh && len(g.Cards) != 1 {
			return "", policyReason("分组 #%d 需要唯一价卡，当前有 %d 张。", g.ID, len(g.Cards))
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
		return "", policyReason("无可写受管分组，请检查 %d 个分组的白名单和灰度权限。", len(b.Groups))
	}
	cards := map[int64]Card{}
	factors := map[int64]N{}
	minFactor := N("1")
	for _, g := range b.Groups {
		if len(g.Cards) == 1 {
			cards[g.ID] = g.Cards[0]
		}
		factors[g.ID] = g.Factor
	}
	for _, u := range z.Updates {
		if plugin.Positive(factors[u.ID]) && rat(factors[u.ID]).Cmp(rat(minFactor)) < 0 {
			minFactor = factors[u.ID]
		}
	}

	// Pre-compute deterministic baselines and decide which (group, resolution) pairs require pricing updates.
	baselines := map[string]Price{}
	resNeedsAdvisor := map[string]bool{}
	allowedModes := map[string][]string{}
	var groups []pricingGroup
	for _, u := range z.Updates {
		tu := tiers(cards[u.ID])
		curMap := map[string]Price{}
		for _, res := range m.Res {
			curMap[res] = priceAt(tu, oldSpec, res)
		}
		groups = append(groups, pricingGroup{current: curMap, reasons: map[string]string{}})
	}

	ordered := tierOrder(nil, m.Res)
	for idx, res := range ordered {
		tier := tierPayload(*z, res, b)
		sup := analyzeTierSupply(tier, res)
		if !sup.AnyFull {
			if e := upstreamCoverage(*z, b, p.Observations); e != nil {
				return "", e
			}
			if m.Videos > 0 {
				nvTier := tier
				nvTier.Model.Videos = 0
				if nvSKU, hasNV := primarySKU(nvTier, res); hasNV {
					return "", policyReason("%s 档位缺少支持参考视频的主渠道（当前主渠道 %s 仅支持无参考视频），已暂停自动更新。", res, nvSKU.ID)
				}
			}
			return "", policyReason("%s 档位缺少覆盖 %d–%d 秒及画幅 %v 的主渠道，候选 %s。", res, m.Min, m.Max, m.Ratios, skuNames(z.SKUs, res))
		}
		target, err := deterministicTierTarget(v.Rules, tier, res, minFactor)
		if err != nil {
			return "", policyReason("%s 档位 SKU %s 的成本、时长或加价规则无效。", res, sup.BestRep.ID)
		}
		allowedModes[res] = allowedPricingModes(sup, target)
		baselines[res] = target

		_, restoring := b.Model.ArchivedResolutions[res]
		added := !restoring && !slices.Contains(b.Model.Res, res)
		oldTier := tierPayload(old, res, b)
		prev, had := primarySKU(oldTier, res)
		x := sup.BestRep
		if restoring {
			for _, s := range b.SKUs {
				if s.ID == x.ID {
					prev, had = s, true
					break
				}
			}
		}
		hadLiveSecBefore := slices.ContainsFunc(b.SKUs, func(s SKU) bool {
			return s.Res == res && s.Unit == "second" && live(s)
		})
		hasLiveSecNow := slices.ContainsFunc(z.SKUs, func(s SKU) bool {
			return s.Res == res && s.Unit == "second" && live(s)
		})
		hadArchivedSec := restoring && slices.ContainsFunc(b.SKUs, func(s SKU) bool { return s.Res == res && s.Unit == "second" && s.Status == "archived" })
		secRecovered := !added && !hadLiveSecBefore && !hadArchivedSec && hasLiveSecNow
		degradedToReq := !added && (hadLiveSecBefore || hadArchivedSec) && !hasLiveSecNow && sup.ReqFull
		approvedSpike := slices.ContainsFunc(z.SKUs, func(s SKU) bool { return s.Res == res && slices.Contains(p.ApprovedSpikeSKUs, s.ID) })
		rising := had && prev.Unit == x.Unit && rat(x.Cost).Cmp(rat(prev.Cost)) > 0 && (!restoring || materialCostChange(prev.Cost, x.Cost))

		for i := range z.Updates {
			u := &z.Updates[i]
			reasons := groups[i].reasons
			card := cards[u.ID]
			cur := groups[i].current[res]
			if added {
				reasons[res] = "new_tier"
				resNeedsAdvisor[res] = true
				continue
			}
			if audit && !validateRetailCurve(cur, m.Min, m.Max) {
				reasons[res], resNeedsAdvisor[res] = "invalid_curve", true
				continue
			}
			if !cur.Valid() {
				return "", policyReason("分组 #%d 的 %s 档位原售价无效，无法安全改价。", u.ID, res)
			}
			unchanged := cur
			unchanged.Min = m.Min // unchanged keys still shift the ramp under the new spec
			floorOK := coverageAt(tier, res, unchanged, factors[u.ID], floor)
			overpriced := isTierOverpriced(tier, res, unchanged, v.Rules)
			needHybridShift := sup.SecFull && sup.ReqFull && target.IsHybrid() && cur.Shape() == "per_second" && overpriced
			needDegradeReprice := degradedToReq && cur.Shape() != "base_plus_second"
			if !floorOK || needDegradeReprice {
				if structural && rising && !restoring && !needDegradeReprice && !approvedSpike && !secRecovered {
					// Defer rising cost on unrelated tier during structural expansion.
					continue
				}
				if card.Owner != "dispatch" {
					return "", policyReason("分组 #%d 的 %s 档位需调整售价以满足 30%% 地板或按次退化；人工价卡不允许自动修改，请单独核价。", u.ID, res)
				}
				resNeedsAdvisor[res] = true
				if needDegradeReprice {
					reasons[res] = "degraded_to_request"
				} else {
					reasons[res] = "floor_guard"
				}
				continue
			}
			canOptimize := card.Owner == "dispatch" && (card.Lock == nil || !time.Now().Before(*card.Lock))
			if audit {
				if idx > 0 && heldByLadder(m, groups[i].current[ordered[idx-1]], cur, target) {
					continue
				}
				switch {
				case overpriced && exceedsAuditCap(tier, res, cur):
					reasons[res] = "severe_overprice"
				case cur.Shape() == "base_plus_second" && sup.SecFull:
					reasons[res] = "per_sec_recovered"
				case imbalancedRamp(cur, target, m):
					reasons[res] = "ramp_imbalance"
				case overpriced:
					reasons[res] = "overprice_or_drop"
				default:
					continue
				}
				resNeedsAdvisor[res] = true
				continue
			}
			// A retained tier may still be on a fallback ramp even when its
			// per-second SKU is already active. A safe archived tier returning
			// with its original supply retains its approved price.
			if canOptimize && cur.Shape() == "base_plus_second" && sup.SecFull && (overpriced || (!restoring || secRecovered) && unchanged.atRat(m.Min).Cmp(target.atRat(m.Min)) > 0) {
				reasons[res], resNeedsAdvisor[res] = "per_sec_recovered", true
				continue
			}
			if rising {
				atTarget := unchanged.atRat(m.Min).Cmp(target.atRat(m.Min)) >= 0 && unchanged.atRat(m.Max).Cmp(target.atRat(m.Max)) >= 0
				if !atTarget {
					if structural && !restoring && !approvedSpike {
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
					if card.Owner != "dispatch" {
						return "", policyReason("分组 #%d 的 %s 档位需上调售价；人工价卡不允许自动修改，请单独核价。", u.ID, res)
					}
					reasons[res] = "cost_rise"
					resNeedsAdvisor[res] = true
				}
				continue
			}
			// Break old "raise-only" lock: allow L2 repricing on dispatch-managed cards when
			// existing or post-drop tariff exceeds overprice guardrails or requires hybrid ramp shift.
			if canOptimize && !structural && (needHybridShift || overpriced) {
				reasons[res] = "overprice_or_drop"
				if exceedsAuditCap(tier, res, cur) {
					reasons[res] = "severe_overprice"
				}
				resNeedsAdvisor[res] = true
			}
		}
	}

	// Propagate mandatory increases upwards before consulting the advisor.
	// Baselines are shared across groups, but only the affected cards may move.
	for i, u := range z.Updates {
		g := &groups[i]
		card := cards[u.ID]
		if !fresh && !structural && card.Owner == "dispatch" && (card.Lock == nil || !time.Now().Before(*card.Lock)) {
			for idx := 1; idx < len(ordered); idx++ {
				low, high := ordered[idx-1], ordered[idx]
				if !priceNotBelow(g.current[low], g.current[high], oldSpec) {
					continue
				}
				for _, r := range []string{low, high} {
					g.reasons[r], resNeedsAdvisor[r] = "ladder_inversion", true
				}
				p.Risk = max(p.Risk, plugin.L2)
			}
		}
		for idx, low := range ordered {
			switch g.reasons[low] {
			case "degraded_to_request", "floor_guard", "cost_rise", "ladder_lift", "ladder_inversion", "ramp_imbalance":
			default:
				continue
			}
			lowP := baselines[low]
			if lift, ok := g.lifts[low]; ok {
				lowP = lift
			}
			for _, high := range ordered[idx+1:] {
				cur := g.current[high]
				cur.Min = m.Min
				// A simultaneous mandatory change (e.g. both Kling tiers
				// degraded) may already solve the inversion. Preserve its
				// independent recovery reason and cooldown evidence.
				planned := cur
				mandatory := g.reasons[high] == "degraded_to_request" || g.reasons[high] == "floor_guard" || g.reasons[high] == "cost_rise" || g.reasons[high] == "ladder_inversion" || g.reasons[high] == "ramp_imbalance"
				if mandatory {
					planned = baselines[high]
				}
				if lift, ok := g.lifts[high]; ok {
					planned = lift
				}
				if !cur.Valid() || !priceNotBelow(lowP, planned, m) {
					continue
				}
				if card.Owner != "dispatch" || card.Lock != nil && time.Now().Before(*card.Lock) {
					return "", policyReason("分组 #%d 的 %s 档位需联动抬升，人工或锁定价卡禁止修改。", u.ID, high)
				}
				target := liftedTierTarget(m, lowP, cur, baselines[high])
				if !validateRetailCurve(target, m.Min, m.Max) || !coverageAt(tierPayload(*z, high, b), high, target, factors[u.ID], floor) || priceNotBelow(lowP, target, m) {
					return "", policyReason("分组 #%d 的 %s 档位无法安全抬升至 %s 之上。", u.ID, high, low)
				}
				if g.lifts == nil {
					g.lifts = map[string]Price{}
				}
				g.lifts[high] = target
				if !mandatory {
					g.reasons[high] = "ladder_lift"
				}
				resNeedsAdvisor[high] = true
				if !slices.Contains(allowedModes[high], "base_plus_second") {
					allowedModes[high] = append(allowedModes[high], "base_plus_second")
				}
				p.Risk = max(p.Risk, plugin.L2)
			}
		}
	}

	// Optional high-intelligence pricing strategy advisor (e.g. gpt-6.3-astra medium),
	// strictly validated by deterministic big.Rat floor, monotonicity and ladder guardrails.
	var advisorNote string
	var advised map[string]Price
	var advisorTiers []string
	for _, res := range tierOrder(nil, m.Res) {
		if resNeedsAdvisor[res] && len(allowedModes[res]) > 0 {
			advisorTiers = append(advisorTiers, res)
		}
	}
	if len(advisorTiers) > 0 && v.AI.PricingAdvisorEnabled && v.AI.Base != "" && v.AI.Model != "" {
		advice, err := v.AI.advisePricing(ctx, *z, b, minFactor, v.Rules, advisorTiers, allowedModes, groups, baselines)
		if err == nil {
			advised = advice.Prices
			effortTag := ""
			if advice.Effort != "" && advice.Effort != "none" {
				effortTag = "/" + advice.Effort
			}
			if advice.Summary != "" {
				advisorNote = fmt.Sprintf("**AI定价策略（%s%s）**：%s", advice.Model, effortTag, advice.Summary)
			} else {
				advisorNote = fmt.Sprintf("**AI定价策略（%s%s）**：已通过 30%% 硬地板与阶梯校验并采纳建议售价", advice.Model, effortTag)
			}
		} else {
			advisorNote = fmt.Sprintf("**定价回退提示**：AI 策略顾问未采纳（%s），已自动采用确定性 30%% 地板基线公式", short(err.Error()))
		}
	}

	// Apply low to high so optional recovery cannot undo a still-needed
	// ladder lift on a later refresh while the lower tier is request-only.
	for idx, res := range ordered {
		if !resNeedsAdvisor[res] {
			continue
		}
		target := baselines[res]
		if price, ok := advised[res]; ok {
			target = price
		}
		tier := tierPayload(*z, res, b)
		_, restoring := b.Model.ArchivedResolutions[res]
		added := !restoring && !slices.Contains(b.Model.Res, res)

		for i := range z.Updates {
			u := &z.Updates[i]
			reasonTag := groups[i].reasons[res]
			if reasonTag == "" {
				continue
			}
			card := cards[u.ID]
			cur := groups[i].current[res]
			if !added {
				if card.Owner != "dispatch" {
					continue
				}
				gTarget := target
				if _, ok := advised[res]; !ok {
					if lift, ok := groups[i].lifts[res]; ok {
						gTarget = lift
					} else if reasonTag == "per_sec_recovered" || reasonTag == "severe_overprice" {
						gTarget = recoveryTarget(m, cur, target)
					}
				}
				// Re-check per-group factor floor in case group has a lower factor than baseline.
				if !coverageAt(tier, res, gTarget, factors[u.ID], floor) {
					gtPrice, gErr := deterministicTierTarget(v.Rules, tier, res, factors[u.ID])
					if gErr != nil {
						return "", policyReason("分组 #%d 的 %s 档位无法在倍率 %s 下生成合规价格。", u.ID, res, factors[u.ID])
					}
					gTarget = gtPrice
				}
				// For pure cost rise without shape change or drop, never lower one component to raise another.
				nextP := gTarget
				if reasonTag == "cost_rise" && cur.Shape() == gTarget.Shape() && gTarget.HasRamp() && !gTarget.IsHybrid() {
					if rat(cur.Base).Cmp(rat(nextP.Base)) > 0 {
						nextP.Base = cur.Base
					}
					if rat(cur.Step).Cmp(rat(nextP.Step)) > 0 {
						nextP.Step = cur.Step
					}
				}
				// A deterministic fallback may also cross the old curve. An optional
				// optimization is never a reason to raise any shared duration.
				if optionalDecrease(reasonTag) && !strictlyLower(nextP, cur, Spec{Min: max(m.Min, oldSpec.Min), Max: min(m.Max, oldSpec.Max)}) {
					continue
				}
				if reasonTag == "per_sec_recovered" && idx > 0 {
					low := ordered[idx-1]
					lowP := groups[i].current[low]
					lowP.Min = m.Min
					if len(u.Tiers) != 0 {
						lowP = priceAt(u.Tiers, m, low)
					}
					retained := cur
					retained.Min = m.Min
					if priceNotBelow(lowP, nextP, m) && !priceNotBelow(lowP, retained, m) {
						delete(groups[i].reasons, res)
						continue
					}
				}
				if pricesEqual(cur, nextP) {
					continue
				}
				if len(u.Tiers) == 0 {
					u.Tiers = tiers(card)
				}
				writeTierPrice(u.Tiers, res, nextP)
			} else {
				if len(u.Tiers) == 0 {
					u.Tiers = tiers(card)
				}
				gTarget := target
				if !coverageAt(tier, res, gTarget, factors[u.ID], floor) {
					if gtPrice, gErr := deterministicTierTarget(v.Rules, tier, res, factors[u.ID]); gErr == nil {
						gTarget = gtPrice
					}
				}
				writeTierPrice(u.Tiers, res, gTarget)
			}
		}
	}

	// Preserve ladder monotonicity when adding higher tiers (lower tier cannot exceed higher tier).
	for i := range z.Updates {
		u := &z.Updates[i]
		card := cards[u.ID]
		if !fresh && len(m.Res) > 1 && card.Owner == "dispatch" && (card.Lock == nil || !time.Now().Before(*card.Lock)) {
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
				if !lowP.Valid() || !highP.Valid() || !priceNotBelow(lowP, highP, m) {
					continue
				}
				lowTier := tierPayload(*z, lowRes, b)
				targetLow, err := deterministicTierTarget(v.Rules, lowTier, lowRes, factors[u.ID])
				targetLow = recoveryTarget(m, lowP, targetLow)
				if err != nil || !strictlyLower(targetLow, lowP, m) || priceNotBelow(targetLow, highP, m) || !coverageAt(lowTier, lowRes, targetLow, factors[u.ID], floor) {
					continue
				}
				if len(u.Tiers) == 0 {
					u.Tiers = tiers(card)
				}
				writeTierPrice(u.Tiers, lowRes, targetLow)
				cur = u.Tiers
				if groups[i].reasons[lowRes] != "ladder_inversion" {
					groups[i].reasons[lowRes] = "ladder"
				}
				p.Risk = max(p.Risk, plugin.L2)
			}
		}
		t := u.Tiers
		if len(t) == 0 {
			t = tiers(card)
		} else if card.Lock != nil && time.Now().Before(*card.Lock) {
			return "", policyReason("分组 #%d 的价卡锁定至 %s，禁止修改价格或档位。", u.ID, card.Lock.Format(time.RFC3339))
		}
		if _, err := recordRetailChanges(p, b, m, *u, groups[i].reasons); err != nil {
			return "", err
		}
		if !checkWithFloor(*z, Update{Tiers: t}, factors[u.ID], floor, b) {
			p.Reason = fmt.Sprintf("分组 #%d 最低倍率 %s 下，档位 %v 的 %d–%d 秒报价未覆盖成本 × %s。", u.ID, factors[u.ID], m.Res, m.Min, m.Max, addRat(rat("1"), rat(floor)).FloatString(2))
			p.Kind = "财务隔离"
			p.Risk = plugin.L3
		}
		if len(m.Res) > 1 && p.Risk < plugin.L3 && (fresh || card.Owner == "dispatch") {
			for idx := 0; idx < len(ordered)-1; idx++ {
				lowRes, highRes := ordered[idx], ordered[idx+1]
				touched := fresh ||
					groups[i].reasons[lowRes] != "" || groups[i].reasons[highRes] != "" ||
					!slices.Contains(b.Model.Res, lowRes) || !slices.Contains(b.Model.Res, highRes) ||
					(len(u.Tiers) > 0 && (slices.Contains(p.RetailTiers, m.ID+":"+lowRes) || slices.Contains(p.RetailTiers, m.ID+":"+highRes)))
				if !touched {
					continue
				}
				lowP, highP := priceAt(t, m, lowRes), priceAt(t, m, highRes)
				inverted := priceStrictlyAbove(lowP, highP, m) || (fresh || audit || groups[i].reasons[lowRes] == "ladder_inversion") && priceNotBelow(lowP, highP, m)
				if lowP.Valid() && highP.Valid() && inverted {
					p.Reason = fmt.Sprintf("分组 #%d 的 %s 与 %s 档位在 %d–%d 秒区间存在分辨率倒挂（低档售价高于高档），已隔离待人工核价。", u.ID, lowRes, highRes, m.Min, m.Max)
					p.Kind = "阶梯倒挂隔离"
					p.Risk = plugin.L3
					break
				}
			}
		}
	}
	if audit && p.Action == "update_price" {
		z.Updates = slices.DeleteFunc(z.Updates, func(u Update) bool { return len(u.Tiers) == 0 })
	}
	if p.Action == "update_price" && slices.ContainsFunc(z.Updates, func(u Update) bool { return len(u.Tiers) == 0 }) {
		p.Action = "upsert_model"
		p.Risk = max(p.Risk, plugin.L2)
		if len(p.RetailTiers) == 0 && p.Kind == "调价" {
			p.Kind = "成本更新"
		}
	}
	return advisorNote, nil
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
