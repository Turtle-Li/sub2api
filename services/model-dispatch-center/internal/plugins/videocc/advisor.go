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
	Resolution     string             `json:"resolution"`
	AllowedModes   []string           `json:"allowed_modes"`
	AvailableSKUs  []pricingSKUDetail `json:"available_skus"`
	CurrentTariff  *pricingTierOutput `json:"current_tariff,omitempty"`
	BaselineTariff pricingTierOutput  `json:"baseline_tariff"`
	CostCurve      map[string]string  `json:"best_cost_by_seconds"`
}

type pricingSKUDetail struct {
	ID       string `json:"id"`
	Unit     string `json:"unit"`
	Cost     string `json:"cost_cny"`
	Min      int    `json:"min_seconds"`
	Max      int    `json:"max_seconds"`
	Material string `json:"material"`
}

type pricingAdvisorRequest struct {
	ModelID          string                    `json:"model_id"`
	MinSeconds       int                       `json:"min_seconds"`
	MaxSeconds       int                       `json:"max_seconds"`
	MinFactor        string                    `json:"min_effective_factor"`
	FloorMarkup      string                    `json:"floor_markup_rate"`
	TargetBaseMarkup string                    `json:"target_base_markup_rate"`
	TargetMaxMarkup  string                    `json:"target_max_duration_markup_rate"`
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
	if raw == "" || raw == "0" || raw == "0.00" {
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

func (a Analyzer) advisePricing(ctx context.Context, z Payload, b baseline, factor N, rules Rules, targetRes []string, allowedModes map[string][]string, groupCurrents []map[string]Price, baselines map[string]Price) (pricingAdvice, error) {
	if !a.PricingAdvisorEnabled || a.Base == "" || a.Model == "" || a.HTTP == nil || len(targetRes) == 0 {
		return pricingAdvice{}, errors.New("pricing advisor disabled")
	}
	var current map[string]Price
	if len(groupCurrents) > 0 {
		current = groupCurrents[0]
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
		TargetMaxMarkup:  string(rules.MaxDur()),
	}
	samples := sampleSeconds(m.Min, m.Max)
	for _, res := range orderedAll {
		if !slices.Contains(targetRes, res) {
			continue
		}
		tier := tierPayload(z, res, b)
		modes := allowedModes[res]
		if len(modes) == 0 {
			modes = []string{"per_second", "base_plus_second", "hybrid_ramp"}
		}
		tIn := pricingAdvisorTierInput{
			Resolution:     res,
			AllowedModes:   modes,
			BaselineTariff: priceToOutput(res, baselines[res]),
			CostCurve:      map[string]string{},
		}
		if cur, ok := current[res]; ok && cur.Valid() {
			co := priceToOutput(res, cur)
			tIn.CurrentTariff = &co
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
		"2. Target ~80%-100%+ markup for standard durations; longer durations on per-request or hybrid tiers should gently increase margin (no flat cap!) without absurd overpricing.",
		"3. Three tariff modes are allowed per resolution tier:",
		"   - per_second: set per_sec (>0), base=\"\", step=\"\". User pays per_sec * s.",
		"   - base_plus_second: set per_sec=\"\", base (>0), step (>0). User pays base + (s - min_seconds) * step.",
		"   - hybrid_ramp: set per_sec (>0), base (>0), step (>0) with step < per_sec. User pays min(per_sec * s, base + (s - min_seconds) * step) — linear per-second for short clips, gentle monotonic ramp after crossover, never flat-capped.",
		"4. Higher resolution must stay strictly more expensive than lower resolution at both min_seconds and max_seconds.",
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
		var p Price
		switch item.Mode {
		case "per_second":
			p = Price{PerSec: perSec, Min: m.Min}
		case "base_plus_second":
			p = Price{Base: base, Step: step, Min: m.Min}
		case "hybrid_ramp":
			p = Price{PerSec: perSec, Base: base, Step: step, Min: m.Min}
		default:
			return pricingAdvice{}, fmt.Errorf("unsupported mode %s", item.Mode)
		}
		if !p.Valid() || p.Shape() != item.Mode {
			return pricingAdvice{}, fmt.Errorf("invalid tariff shape for %s", item.Resolution)
		}
		if modes := allowedModes[item.Resolution]; len(modes) > 0 && !slices.Contains(modes, item.Mode) {
			return pricingAdvice{}, fmt.Errorf("mode %s disallowed for %s (allowed %v)", item.Mode, item.Resolution, modes)
		}
		proposed[item.Resolution] = p
	}
	if len(proposed) != len(targetRes) {
		return pricingAdvice{}, errors.New("missing advised tiers")
	}

	// Deterministic big.Rat financial guardrails: zero trust in AI math.
	floor := rules.Floor()
	for _, res := range targetRes {
		p := proposed[res]
		baseP := baselines[res]
		tier := tierPayload(z, res, b)
		if !coverageAt(tier, res, p, factor, floor) {
			return pricingAdvice{}, fmt.Errorf("tier %s violated %.0f%% floor", res, ratFloat(floor)*100)
		}
		// Prevent absurd runaway pricing: cap at max(3.5x best cost, 2.5x deterministic baseline) for every second.
		for s := m.Min; s <= m.Max; s++ {
			sale := rat(p.At(s))
			cost, ok := worstCellCheapestCost(tier, res, s)
			if !ok {
				return pricingAdvice{}, fmt.Errorf("tier %s missing cost at %ds", res, s)
			}
			upper := maxRat(mul(cost, rat("4.00")), mul(rat(baseP.At(s)), rat("2.50")))
			if sale.Cmp(upper) > 0 {
				return pricingAdvice{}, fmt.Errorf("tier %s price %s at %ds exceeds guardrail %s", res, sale.FloatString(2), s, upper.FloatString(2))
			}
		}
		// Ensure strict monotonic progression with duration.
		prev := rat(p.At(m.Min))
		for s := m.Min + 1; s <= m.Max; s++ {
			cur := rat(p.At(s))
			if cur.Cmp(prev) <= 0 {
				return pricingAdvice{}, fmt.Errorf("tier %s non-monotonic at %ds", res, s)
			}
			prev = cur
		}
	}
	// Check resolution ladder monotonicity across ALL target groups and ALL seconds (P2-01).
	checkGroups := groupCurrents
	if len(checkGroups) == 0 {
		checkGroups = []map[string]Price{{}}
	}
	for _, gCur := range checkGroups {
		effective := map[string]Price{}
		for _, res := range orderedAll {
			if p, ok := proposed[res]; ok {
				effective[res] = p
			} else if p, ok := gCur[res]; ok && p.Valid() {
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
