package videocc

import (
	"bytes"
	"encoding/json"
	"maps"
	"math/big"
	"slices"
	"strings"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

// StripOptionalDecreases never re-enters the compiler or either AI advisor.
// Rebase checks the frozen cards, ownership and SKU evidence against this catalog.
func (v *Plugin) StripOptionalDecreases(p plugin.Proposal, cur plugin.MainCatalog) (plugin.Proposal, bool) {
	if len(p.RepriceReasons) == 0 || p.Action != "upsert_model" && p.Action != "update_price" || p.Risk >= plugin.L3 {
		return p, false
	}
	alt, err := v.Rebase(p, cur)
	var b baseline
	var z Payload
	if err != nil || json.Unmarshal(alt.Before, &b) != nil || json.Unmarshal(alt.Video, &z) != nil || b.Model.ID == "" {
		return p, false
	}
	alt.Observations = slices.Clone(p.Observations)
	for i := range alt.Observations {
		alt.Observations[i].Lower = false
	}
	alt.RetailTiers, alt.LadderTiers, alt.RepriceReasons, alt.RequiredLadderCuts = nil, nil, nil, nil
	stripped := false
	for i := range z.Updates {
		u := &z.Updates[i]
		card, ok := originalCard(b, u.ID)
		if !ok {
			return p, false
		}
		old := tiers(card)
		reasons := map[string]string{}
		for _, res := range z.Model.Res {
			reason := p.RepriceReasons[reasonKey(u.ID, z.Model.ID+":"+res)]
			reasons[res] = reason
			if !optionalDecrease(reason) || len(u.Tiers) == 0 || slices.Contains(p.RequiredLadderCuts, reasonKey(u.ID, z.Model.ID+":"+res)) {
				continue
			}
			prev, next := priceAt(old, b.Model, res), priceAt(u.Tiers, z.Model, res)
			if card.Owner != "dispatch" || !retailLower(next, prev, z.Model, b.Model) {
				continue
			}
			preserved := prev
			if prev.HasRamp() && z.Model.Min > prev.Min {
				// Shift the ramp line, not the lower envelope: the per-second
				// arm may still be cheaper at the new origin of a hybrid.
				ramp := prev
				ramp.PerSec = ""
				preserved.Min = z.Model.Min
				preserved.Base = ceil(ramp.atRat(preserved.Min), 100)
				if preserved.IsHybrid() && rat(preserved.Base).Cmp(mul(rat(preserved.PerSec), big.NewRat(int64(preserved.Min), 1))) <= 0 {
					preserved.PerSec = ""
				}
			}
			writeTierPrice(u.Tiers, res, preserved)
			delete(reasons, res)
			stripped = true
		}
		if maps.Equal(u.Tiers, old) {
			u.Tiers = map[string]N{}
		}
		if len(u.Tiers) == 0 {
			alt.Action = "upsert_model"
		}
		// Even restored keys may lower prices implicitly if the ramp origin moved.
		if lower, err := recordRetailChanges(&alt, b, z.Model, *u, reasons); err != nil || lower {
			return p, false
		}
		if card.Owner == "dispatch" {
			t := u.Tiers
			if len(t) == 0 {
				t = old
			}
			ordered := tierOrder(nil, z.Model.Res)
			for j := 1; j < len(ordered); j++ {
				if priceStrictlyAbove(priceAt(t, z.Model, ordered[j-1]), priceAt(t, z.Model, ordered[j]), z.Model) {
					return p, false
				}
			}
		}
	}
	beforeStructure, beforeCost := digests(b.SKUs)
	alt.StructureHash, alt.CostHash = digests(z.SKUs)
	if !stripped || len(alt.RetailTiers) == 0 && beforeStructure == alt.StructureHash && beforeCost == alt.CostHash && bytes.Equal(plugin.JSON(b.Model), plugin.JSON(z.Model)) {
		return p, false
	}
	if len(alt.RetailTiers) == 0 && alt.Kind == "调价" {
		alt.Kind = "成本更新"
	}
	alt.Risk, alt.Mode, alt.Remediated = plugin.L2, "l2", true
	alt.Video = plugin.JSON(z)
	if v.CheckPlan(alt, "1") != nil {
		return p, false
	}
	alt.Diff, alt.View = diff(b, z), cardView(b, z)
	const note = "调价冷却中，已撤回可选降价，保留其余变更。"
	alt.View.Notes = append(alt.View.Notes, arbitrationNotes(alt)...)
	alt.View.Notes = append(alt.View.Notes, note)
	alt.Summary = strings.TrimSpace(heading + alt.Diff + "\n" + strings.Join(alt.View.Notes, "\n"))
	return alt, true
}
