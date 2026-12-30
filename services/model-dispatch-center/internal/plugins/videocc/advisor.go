package videocc

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

type pricingAdvisorTierInput struct {
	RepriceReason           string             `json:"reprice_reason"`
	TargetRequestBaseMarkup string             `json:"target_request_base_markup_rate,omitempty"`
	TargetMaxMarkup         string             `json:"target_max_duration_markup_rate,omitempty"`
	PerSecondCeiling        N                  `json:"per_second_ceiling,omitempty"`
	CurrentMin              int                `json:"current_min_seconds,omitempty"`
	Resolution              string             `json:"resolution"`
	AllowedModes            []string           `json:"allowed_modes"`
	AvailableSKUs           []pricingSKUDetail `json:"available_skus"`
	CurrentTariff           *pricingTierOutput `json:"current_tariff,omitempty"`
	BaselineTariff          pricingTierOutput  `json:"baseline_tariff"`
	CostCurve               map[string]string  `json:"best_cost_by_seconds"`
}

type pricingSKUDetail struct {
	ID       string `json:"id"`
	Unit     string `json:"unit"`
	Cost     string `json:"cost_cny"`
	Min      int    `json:"min_seconds"`
	Max      int    `json:"max_seconds"`
	Material string `json:"material"`
}

type pricingSiblingTier struct {
	Resolution    string            `json:"resolution"`
	CurrentTariff pricingTierOutput `json:"current_tariff"`
	CurrentMin    int               `json:"current_min_seconds"`
	SamplePrices  map[string]string `json:"sample_prices"`
}

type pricingAdvisorRequest struct {
	SiblingTiers     []pricingSiblingTier      `json:"sibling_tiers"`
	ModelID          string                    `json:"model_id"`
	MinSeconds       int                       `json:"min_seconds"`
	MaxSeconds       int                       `json:"max_seconds"`
	MinFactor        string                    `json:"min_effective_factor"`
	FloorMarkup      string                    `json:"floor_markup_rate"`
	TargetBaseMarkup string                    `json:"target_base_markup_rate"`
	Tiers            []pricingAdvisorTierInput `json:"tiers"`
}

type pricingTierOutput struct {
	Resolution string `json:"resolution"`
	Mode       string `json:"mode"` // per_second | base_plus_second | hybrid_ramp
	PerSec     string `json:"per_sec,omitempty"`
	Base       string `json:"base,omitempty"`
	Step       string `json:"step,omitempty"`
	Rationale  string `json:"rationale,omitempty"`
}

type pricingAdvisorResponse struct {
	Summary string              `json:"summary"`
	Tiers   []pricingTierOutput `json:"tiers"`
}

type pricingAdvice struct {
	Prices  map[string]Price
	Summary string
	Model   string
	Effort  string
}

func priceToOutput(res string, p Price) pricingTierOutput {
	return pricingTierOutput{
		Resolution: res,
		Mode:       p.Shape(),
		PerSec:     string(p.PerSec),
		Base:       string(p.Base),
		Step:       string(p.Step),
	}
}

func sampleSeconds(minSec, maxSec int) []int {
	candidates := []int{minSec, 5, 10, 15, 20, 30, maxSec}
	var out []int
	for _, s := range candidates {
		if s >= minSec && s <= maxSec && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

func normalizeMoneyN(raw string) (N, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0" || strings.HasPrefix(raw, "0.") && len(raw) > 2 && strings.Trim(raw[2:], "0") == "" {
		return "", true
	}
	n := N(raw)
	if !plugin.Positive(n) {
		return "", false
	}
	_, frac, _ := strings.Cut(raw, ".")
	if len(strings.TrimRight(frac, "0")) > 2 {
		return "", false
	}
	return N(rat(n).FloatString(2)), true
}

type pricingGroup struct {
	lifts   map[string]Price
	current map[string]Price
	reasons map[string]string
}

func (a Analyzer) advisePricing(ctx context.Context, z Payload, b baseline, factor N, rules Rules, targetRes []string, allowedModes map[string][]string, groups []pricingGroup, baselines map[string]Price) (pricingAdvice, error) {
	if !a.PricingAdvisorEnabled || a.Base == "" || a.Model == "" || a.HTTP == nil || len(targetRes) == 0 {
		return pricingAdvice{}, errors.New("pricing advisor disabled")
	}
	if !plugin.Positive(factor) {
		return pricingAdvice{}, errors.New("invalid pricing factor")
	}
	m := z.Model
	orderedAll := tierOrder(nil, m.Res)
	req := pricingAdvisorRequest{
		ModelID:          m.ID,
		MinSeconds:       m.Min,
		MaxSeconds:       m.Max,
		MinFactor:        string(factor),
		FloorMarkup:      string(rules.Floor()),
		TargetBaseMarkup: string(rules.Default()),
	}
	samples := sampleSeconds(m.Min, m.Max)
	for _, res := range orderedAll {
		if !slices.Contains(targetRes, res) {
			seen := map[Price]bool{}
			for _, g := range groups {
				cur := g.current[res]
				if !cur.Valid() || seen[cur] {
					continue
				}
				seen[cur] = true
				sibling := pricingSiblingTier{Resolution: res, CurrentTariff: priceToOutput(res, cur), CurrentMin: cur.Min, SamplePrices: map[string]string{}}
				for _, sec := range samples {
					sibling.SamplePrices[fmt.Sprintf("%ds", sec)] = cur.atRat(sec).FloatString(2)
				}
				req.SiblingTiers = append(req.SiblingTiers, sibling)
			}
			continue
		}
		tier := tierPayload(z, res, b)
		modes := allowedModes[res]
		if len(modes) == 0 {
			return pricingAdvice{}, fmt.Errorf("no allowed modes for %s", res)
		}
		tIn := pricingAdvisorTierInput{
			Resolution:     res,
			AllowedModes:   modes,
			BaselineTariff: priceToOutput(res, baselines[res]),
			CostCurve:      map[string]string{},
		}
		if len(modes) == 1 && modes[0] == "base_plus_second" {
			tIn.TargetRequestBaseMarkup = string(rules.RequestBase())
			tIn.TargetMaxMarkup = string(rules.MaxDur())
		}
		if sup := analyzeTierSupply(tier, res); sup.SecFull {
			tIn.PerSecondCeiling = rules.calcPerSec(sup.WorstSec.Cost, factor, res, m.Min, m.Max)
		}
		for _, g := range groups {
			if reason := g.reasons[res]; reason != "" {
				tIn.RepriceReason = reason
				if lift, ok := g.lifts[res]; ok {
					tIn.BaselineTariff = priceToOutput(res, lift)
				}
				if cur := g.current[res]; cur.Valid() {
					co := priceToOutput(res, cur)
					tIn.CurrentTariff, tIn.CurrentMin = &co, cur.Min
				}
				if optionalDecrease(reason) {
					break
				}
			}
		}
		for _, x := range tier.SKUs {
			if x.Model == m.ID && x.Res == res && live(x) {
				tIn.AvailableSKUs = append(tIn.AvailableSKUs, pricingSKUDetail{
					ID: x.ID, Unit: x.Unit, Cost: string(x.Cost), Min: x.Min, Max: x.Max, Material: x.Material,
				})
			}
		}
		for _, s := range samples {
			if cost, ok := worstCellCheapestCost(tier, res, s); ok {
				tIn.CostCurve[fmt.Sprintf("%ds", s)] = cost.FloatString(4)
			}
		}
		req.Tiers = append(req.Tiers, tIn)
	}
	if len(req.Tiers) == 0 {
		return pricingAdvice{}, errors.New("no tiers to price")
	}

	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"summary": map[string]any{"type": "string"},
			"tiers": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"resolution": map[string]any{"type": "string"},
						"mode":       map[string]any{"type": "string", "enum": []string{"per_second", "base_plus_second", "hybrid_ramp"}},
						"per_sec":    map[string]any{"type": "string"},
						"base":       map[string]any{"type": "string"},
						"step":       map[string]any{"type": "string"},
						"rationale":  map[string]any{"type": "string"},
					},
					"required":             []string{"resolution", "mode", "per_sec", "base", "step", "rationale"},
					"additionalProperties": false,
				},
			},
		},
		"required":             []string{"summary", "tiers"},
		"additionalProperties": false,
	}
	sysPrompt := strings.Join([]string{
		"You are a quantitative pricing strategist for an AI video generation API platform (CNY pricing).",
		"Design retail tariffs for the requested video resolution tiers based ONLY on the structured JSON facts provided.",
		"Hard business & mathematical rules (all verified deterministically after your response):",
		"1. NEVER lose money or drop below the hard markup floor: at min_effective_factor, for EVERY duration s in [min_seconds, max_seconds], sale(s) * min_effective_factor >= (1 + floor_markup_rate) * worst_best_upstream_cost(s).",
		"2. Total sale(s) must strictly increase, but both sale(s)/s and marginal increases must never rise. Require step * min_seconds <= base. Never exceed per_second_ceiling * s when supplied. Only use target_max_duration_markup_rate where provided.",
		"For per_sec_recovered, severe_overprice or overprice_or_drop, sale(s) <= current(s) at EVERY shared duration, using current_min_seconds for the old ramp. No short discount with a long increase.",
		"3. Use ONLY the tier's allowed_modes, with unused prices empty or zero:",
		"   - per_second: set per_sec (>0), base=\"\", step=\"\". User pays per_sec * s.",
		"   - base_plus_second: set per_sec=\"\", base (>0), step (>0). User pays base + (s - min_seconds) * step.",
		"     When base_plus_second is the only mode, anchor the base at target_request_base_markup_rate (normally +50%). Allocate the remaining increase to the per-second step, rising smoothly to target_max_duration_markup_rate (normally +180%). Never front-load +80% into the base with a token few-cent step.",
		"   - hybrid_ramp: set per_sec (>0), base (>0), step (>0) with step < per_sec. User pays min(per_sec * s, base + (s - min_seconds) * step) — linear per-second for short clips, gentle monotonic ramp after crossover, never flat-capped.",
		"Require a true hybrid crossover in (min_seconds,max_seconds]: 0 < step < per_sec, base > per_sec * min_seconds and base + (max_seconds-min_seconds)*step < per_sec * max_seconds.",
		"4. Use all read-only sibling_tiers and their sample_prices. Keep 480p < 720p < 1080p < 4k strictly increasing at EVERY second across all groups. Return only requested tiers, never sibling_tiers.",
		"5. Round all prices to 2 decimal places (CNY). Keep summary concise in Simplified Chinese (<= 100 chars).",
	}, "\n")

	advCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	content, err := a.callStructured(advCtx, "cc_video_pricing_advice", schema, sysPrompt, string(plugin.JSON(req)))
	if err != nil {
		return pricingAdvice{}, err
	}
	var out pricingAdvisorResponse
	if err := plugin.Strict([]byte(stripCodeFence(content)), &out); err != nil {
		return pricingAdvice{}, fmt.Errorf("invalid advisor JSON: %w", err)
	}
	proposed := map[string]Price{}
	for _, item := range out.Tiers {
		if !slices.Contains(targetRes, item.Resolution) {
			return pricingAdvice{}, fmt.Errorf("unexpected tier %s", item.Resolution)
		}
		if _, dup := proposed[item.Resolution]; dup {
			return pricingAdvice{}, fmt.Errorf("duplicate tier %s", item.Resolution)
		}
		perSec, ok1 := normalizeMoneyN(item.PerSec)
		base, ok2 := normalizeMoneyN(item.Base)
		step, ok3 := normalizeMoneyN(item.Step)
		if !ok1 || !ok2 || !ok3 {
			return pricingAdvice{}, fmt.Errorf("invalid price precision for %s", item.Resolution)
		}
		p := Price{PerSec: perSec, Base: base, Step: step, Min: m.Min}
		if !p.Valid() || p.Shape() != item.Mode {
			return pricingAdvice{}, fmt.Errorf("invalid tariff shape for %s", item.Resolution)
		}
		if modes := allowedModes[item.Resolution]; !slices.Contains(modes, item.Mode) {
			return pricingAdvice{}, fmt.Errorf("mode %s disallowed for %s (allowed %v)", item.Mode, item.Resolution, modes)
		}
		proposed[item.Resolution] = p
	}
	if len(proposed) != len(targetRes) {
		return pricingAdvice{}, errors.New("missing advised tiers")
	}

	// Deterministic big.Rat financial guardrails: zero trust in AI math.
	floor := rules.Floor()
	costCap := addRat(rat("1"), rat(rules.OverpriceRequest()))
	for _, input := range req.Tiers {
		res := input.Resolution
		p := proposed[res]
		baseP := baselines[res]
		tier := tierPayload(z, res, b)
		if !coverageAt(tier, res, p, factor, floor) {
			return pricingAdvice{}, fmt.Errorf("tier %s violated %.0f%% floor", res, ratFloat(floor)*100)
		}
		if !validateRetailCurve(p, m.Min, m.Max) || isTierOverpriced(tier, res, p, rules) {
			return pricingAdvice{}, fmt.Errorf("tier %s invalid or overpriced curve", res)
		}
		if len(input.AllowedModes) == 1 && input.AllowedModes[0] == "base_plus_second" && m.Max > m.Min && !optionalDecrease(input.RepriceReason) && input.RepriceReason != "ladder_lift" {
			minStep := minimumRampStep(p, baseP)
			if input.RepriceReason == "ramp_imbalance" && rat(p.Base).Cmp(mul(rat(baseP.Base), rat("1.15"))) > 0 {
				return pricingAdvice{}, fmt.Errorf("%s base still too high", res)
			}
			if rat(p.Step).Cmp(rat(minStep)) < 0 {
				return pricingAdvice{}, fmt.Errorf("%s step below minimum %s", res, minStep)
			}
		}
		ceiling := Price{PerSec: input.PerSecondCeiling, Min: m.Min}
		for s := m.Min; s <= m.Max; s++ {
			sale := p.atRat(s)
			cost, ok := worstCellCheapestCost(tier, res, s)
			if !ok {
				return pricingAdvice{}, fmt.Errorf("tier %s missing cost at %ds", res, s)
			}
			if sale.Cmp(mul(cost, costCap)) > 0 || sale.Cmp(mul(baseP.atRat(s), rat("1.50"))) > 0 || ceiling.HasPerSec() && sale.Cmp(ceiling.atRat(s)) > 0 {
				return pricingAdvice{}, fmt.Errorf("tier %s exceeds ceiling at %ds", res, s)
			}
			for _, g := range groups {
				if g.reasons[res] == "ladder_lift" && sale.Cmp(g.current[res].atRat(s)) < 0 {
					return pricingAdvice{}, fmt.Errorf("tier %s ladder lift decreased price at %ds", res, s)
				}
				if optionalDecrease(g.reasons[res]) && s >= b.Model.Min && s <= b.Model.Max && sale.Cmp(g.current[res].atRat(s)) > 0 {
					return pricingAdvice{}, fmt.Errorf("tier %s optimization increased price at %ds", res, s)
				}
			}
		}
	}
	// Check resolution ladder monotonicity across ALL target groups and ALL seconds (P2-01).
	for _, g := range groups {
		effective := map[string]Price{}
		for _, res := range orderedAll {
			if p, ok := proposed[res]; ok && g.reasons[res] != "" {
				effective[res] = p
			} else if p, ok := g.current[res]; ok && p.Valid() {
				p.Min = m.Min
				effective[res] = p
			}
		}
		for i := 0; i+1 < len(orderedAll); i++ {
			lo, hi := orderedAll[i], orderedAll[i+1]
			lp, okL := effective[lo]
			hp, okH := effective[hi]
			if okL && okH && priceNotBelow(lp, hp, m) {
				return pricingAdvice{}, fmt.Errorf("resolution ladder inverted: %s vs %s", lo, hi)
			}
		}
	}

	summary := strings.TrimSpace(out.Summary)
	if len([]rune(summary)) > 140 {
		summary = string([]rune(summary)[:140]) + "…"
	}
	return pricingAdvice{
		Prices:  proposed,
		Summary: summary,
		Model:   a.Model,
		Effort:  a.ReasoningEffort,
	}, nil
}

func ratFloat(n N) float64 {
	f, _ := rat(n).Float64()
	return f
}
