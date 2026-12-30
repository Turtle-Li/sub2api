package videocc

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

type AuditFinding struct {
	Model              string
	GroupID            int64
	Resolution, Owner  string
	Locked             bool
	Code, Summary      string
	Actionable, Severe bool
}

type AuditReport struct {
	CheckedModels int
	Findings      []AuditFinding
	AuditObs      []plugin.Observation
	Warnings      []string
}

func dailyAudit(obs []plugin.Observation) bool {
	return len(obs) > 0 && strings.HasPrefix(obs[0].Policy, plugin.DailyPriceAuditPolicy)
}

func minimumRampStep(cur, target Price) N {
	step := floorCents(mul(rat(target.Step), rat("0.70")))
	if rat(step).Cmp(rat("0.05")) < 0 {
		step = "0.05"
	}
	_, step = boundRamp(cur.Base, step, cur.Min)
	return step
}

func imbalancedRamp(cur, target Price, m Spec) bool {
	return cur.Shape() == "base_plus_second" && target.Shape() == "base_plus_second" &&
		(m.Max > m.Min && rat(cur.Step).Cmp(rat(minimumRampStep(cur, target))) < 0 ||
			rat(cur.Base).Cmp(mul(rat(target.Base), rat("1.15"))) > 0)
}

// Core's cooldown exception is stricter than the configurable review threshold.
func exceedsAuditCap(tier Payload, res string, cur Price) bool {
	for sec := tier.Model.Min; sec <= tier.Model.Max; sec++ {
		cost, ok := worstCellCheapestCost(tier, res, sec)
		if ok && cur.atRat(sec).Cmp(mul(cost, rat("3.60"))) > 0 {
			return true
		}
	}
	return false
}

func heldByLadder(m Spec, low, cur, target Price) bool {
	return low.Valid() && !priceNotBelow(low, cur, m) && priceNotBelow(low, recoveryTarget(m, cur, target), m)
}

// Normalize once so audit and approval use the same upstream units, conflict
// isolation, ownership, duration evidence and per-model snapshot hash.
func (v *Plugin) AuditCatalog(s plugin.UpstreamSnapshot) (AuditReport, error) {
	var report AuditReport
	obs, err := v.Normalize(s)
	if err != nil {
		return report, err
	}
	var reg Registry
	var groups []Group
	if json.Unmarshal(s.Catalog.Registry, &reg) != nil || json.Unmarshal(s.Catalog.Groups, &groups) != nil || len(reg.Models) == 0 {
		return report, errors.New("无有效在售目录或分组数据")
	}
	by := map[string][]plugin.Observation{}
	for _, o := range obs {
		if o.CleanupKey == "" && !o.Restore && !o.ReenableSKU && o.RestoreRes == "" && len(o.Previous) == 1 {
			by[o.Model] = append(by[o.Model], o)
		}
	}
	now := time.Now()
	for _, m := range reg.Models {
		if m.Status != "active" && m.Status != "canary" {
			continue
		}
		report.CheckedModels++
		b := modelBase(reg, groups, m.ID)
		liveModel := Payload{Model: m}
		var evidence []plugin.Observation
		safe := true
		for _, o := range by[m.ID] {
			var d detail
			if o.ModelHasRawL3 || o.Risk >= plugin.L3 || json.Unmarshal(o.Detail, &d) != nil || !live(d.SKU) || len(o.Costs) != 1 {
				safe = false
				continue
			}
			if rat(o.Costs[0]).Cmp(mul(rat(o.Previous[0]), rat("1.50"))) >= 0 {
				safe = false
			}
			liveModel.SKUs = append(liveModel.SKUs, d.SKU)
			o.Structural, o.Risk, o.Internal = true, plugin.L2, false
			o.Policy = plugin.DailyPriceAuditPolicy + o.Policy
			evidence = append(evidence, o)
		}
		for _, x := range b.SKUs {
			if live(x) && !slices.ContainsFunc(liveModel.SKUs, func(y SKU) bool { return x.ID == y.ID }) {
				safe = false
			}
		}
		if !safe || len(evidence) == 0 {
			report.Warnings = append(report.Warnings, m.ID+" 通道缺失、冲突或成本暴涨，交由常规巡检确认。")
			safe = false
		}
		if m.HybridTargetModel != "" {
			if safe && checkHybrid(liveModel, b.Groups, v.Rules.Floor()) != nil {
				report.Warnings = append(report.Warnings, m.ID+" 绑定模型的只读价卡未通过盈利窗口校验。")
			}
			continue
		}
		actionable := false
		for _, g := range b.Groups {
			if !appliesTo(g, m, false) {
				continue
			}
			if len(g.Cards) != 1 {
				report.Findings = append(report.Findings, AuditFinding{Model: m.ID, GroupID: g.ID, Code: "invalid_curve", Severe: true, Summary: "缺少唯一有效价卡，请人工核价"})
				continue
			}
			card := g.Cards[0]
			locked := card.Lock != nil && now.Before(*card.Lock)
			t := tiers(card)
			ordered := tierOrder(nil, m.Res)
			for i, res := range ordered {
				tier := tierPayload(liveModel, res, b)
				cur := priceAt(t, m, res)
				sup := analyzeTierSupply(tier, res)
				target, targetErr := deterministicTierTarget(v.Rules, tier, res, g.Factor)
				add := func(code, msg string, severe bool) {
					canFix := safe && targetErr == nil && card.Owner == "dispatch" && !locked
					report.Findings = append(report.Findings, AuditFinding{Model: m.ID, GroupID: g.ID, Resolution: res, Owner: card.Owner, Locked: locked, Code: code, Summary: msg, Severe: severe, Actionable: canFix})
					actionable = actionable || canFix
				}
				if !validateRetailCurve(cur, m.Min, m.Max) {
					add("invalid_curve", "售价曲线无效或不满足递增与凹性约束", true)
				}
				if !cur.Valid() {
					continue
				}
				var low Price
				if i > 0 {
					low = priceAt(t, m, ordered[i-1])
					if priceNotBelow(low, cur, m) {
						add("resolution_inversion", fmt.Sprintf("%s 售价达到或超过 %s", ordered[i-1], res), true)
					}
				}
				if !sup.AnyFull {
					continue
				}
				if !coverageAt(tier, res, cur, g.Factor, v.Rules.Floor()) {
					add("floor_breach", "最低倍率下未覆盖成本加价地板", true)
				}
				if targetErr != nil || heldByLadder(m, low, cur, target) {
					continue
				}
				if isTierOverpriced(tier, res, cur, v.Rules) {
					add("severe_overprice", fmt.Sprintf("售价超过虚高线，%d 秒现价 ¥%s，基线 ¥%s", m.Max, cur.atRat(m.Max).FloatString(2), target.atRat(m.Max).FloatString(2)), true)
				}
				if sup.SecFull && cur.Shape() == "base_plus_second" {
					add("stale_fallback_ramp", "按秒通道已覆盖全时长，仍沿用按次阶梯", false)
				} else if imbalancedRamp(cur, target, m) {
					add("ramp_imbalance", "按次起步价过高或续秒步长过低", false)
				}
			}
		}
		if actionable {
			report.AuditObs = append(report.AuditObs, evidence...)
		}
	}
	return report, nil
}
