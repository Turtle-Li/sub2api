package videocc

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

func (x SKU) at(s int) N {
	if x.Unit == "second" {
		return N(mul(rat(x.Cost), big.NewRat(int64(s), 1)).FloatString(8))
	}
	return x.Cost
}

type tierSupply struct {
	SecFull  bool
	WorstSec SKU
	ReqFull  bool
	WorstReq SKU
	AnyFull  bool
	BestRep  SKU // representative SKU (prefer full-coverage per-second, then full-coverage per-request)
}

func tierSKUCandidates(p Payload, res, unitFilter string) []SKU {
	var out []SKU
	for _, x := range p.SKUs {
		if x.Model != p.Model.ID || x.Res != res ||
			x.Status != "active" && x.Status != "canary" ||
			!plugin.Positive(x.Cost) ||
			!ledgerPrecision(x.Cost) ||
			x.Material != "all" && !(x.Material == "nv" && p.Model.Videos == 0) {
			continue
		}
		if unitFilter != "" && x.Unit != unitFilter {
			continue
		}
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b SKU) int {
		if n := rat(a.Cost).Cmp(rat(b.Cost)); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

func worstFullCoverageSKU(p Payload, candidates []SKU) (SKU, bool) {
	if p.Model.Min < 1 || p.Model.Max > 120 || p.Model.Min > p.Model.Max || len(candidates) == 0 {
		return SKU{}, false
	}
	ratios := p.Model.Ratios
	if len(ratios) == 0 {
		ratios = []string{""}
	}
	var worst SKU
	for _, r := range ratios {
		for s := p.Model.Min; s <= p.Model.Max; s++ {
			var best SKU
			var bestCost *big.Rat
			for _, x := range candidates {
				if x.Min <= s && s <= x.Max && (len(x.Ratios) == 0 || slices.Contains(x.Ratios, r)) {
					c := rat(x.at(s))
					if bestCost == nil || c.Cmp(bestCost) < 0 {
						best = x
						bestCost = c
					}
				}
			}
			if best.ID == "" {
				return SKU{}, false
			}
			if worst.ID == "" || rat(best.Cost).Cmp(rat(worst.Cost)) > 0 {
				worst = best
			}
		}
	}
	return worst, worst.ID != ""
}

// analyzeTierSupply inspects all active/canary SKUs for a resolution tier across
// every (ratio, video, second) cell, returning per-second coverage, per-request
// coverage, and combined coverage.
func analyzeTierSupply(p Payload, res string) tierSupply {
	m := p.Model
	if m.Min < 1 || m.Max > 120 || m.Min > m.Max {
		return tierSupply{}
	}
	secCands := tierSKUCandidates(p, res, "second")
	reqCands := tierSKUCandidates(p, res, "request")
	allCands := tierSKUCandidates(p, res, "")

	var s tierSupply
	s.WorstSec, s.SecFull = worstFullCoverageSKU(p, secCands)
	s.WorstReq, s.ReqFull = worstFullCoverageSKU(p, reqCands)
	if s.SecFull || s.ReqFull {
		s.AnyFull = true
	} else {
		_, s.AnyFull = worstFullCoverageSKU(p, allCands)
	}
	switch {
	case s.SecFull && m.Mode == "per_second":
		s.BestRep = s.WorstSec
	case s.ReqFull && m.Mode == "base_plus_second":
		s.BestRep = s.WorstReq
	case s.SecFull:
		s.BestRep = s.WorstSec
	case s.ReqFull:
		s.BestRep = s.WorstReq
	case s.AnyFull && len(allCands) > 0:
		s.BestRep = allCands[0]
	}
	return s
}

func primarySKU(p Payload, res string) (SKU, bool) {
	sup := analyzeTierSupply(p, res)
	if sup.BestRep.ID != "" {
		return sup.BestRep, true
	}
	return SKU{}, false
}

// worstCellCheapestCost returns the maximum (across ratios and video material modes)
// of the cheapest available SKU cost at duration s.
func worstCellCheapestCost(p Payload, res string, s int) (*big.Rat, bool) {
	m := p.Model
	ratios := m.Ratios
	if len(ratios) == 0 {
		ratios = []string{""}
	}
	var worst *big.Rat
	for _, r := range ratios {
		for _, video := range []bool{false, true} {
			if video && m.Videos == 0 {
				continue
			}
			var best *big.Rat
			for _, x := range p.SKUs {
				if x.Model != m.ID || x.Res != res ||
					!(x.Material == "all" || !video && x.Material == "nv") ||
					(x.Status != "active" && x.Status != "canary") ||
					!plugin.Positive(x.Cost) || !ledgerPrecision(x.Cost) ||
					(len(x.Ratios) > 0 && !slices.Contains(x.Ratios, r)) ||
					s < x.Min || s > x.Max {
					continue
				}
				c := rat(x.at(s))
				if best == nil || c.Cmp(best) < 0 {
					best = c
				}
			}
			if best == nil {
				return nil, false
			}
			if worst == nil || best.Cmp(worst) > 0 {
				worst = best
			}
		}
	}
	return worst, worst != nil
}

// isTierOverpriced reports whether a tier's current retail tariff exceeds the
// configured overpricing thresholds against live optimal upstream costs.
func isTierOverpriced(p Payload, res string, price Price, rules Rules) bool {
	m := p.Model
	if !price.Valid() || m.Min < 1 || m.Max < m.Min {
		return false
	}
	sup := analyzeTierSupply(p, res)
	if !sup.AnyFull {
		return false
	}
	if price.Shape() == "per_second" && !sup.ReqFull {
		limit := addRat(rat("1"), rat(rules.OverpricePerSec()))
		if c, ok := worstCellCheapestCost(p, res, m.Min); ok && c.Sign() > 0 {
			sale := rat(price.At(m.Min))
			return sale.Cmp(mul(c, limit)) > 0
		}
		return false
	}
	reqLimit := addRat(rat("1"), rat(rules.OverpriceRequest()))
	secLimit := addRat(rat("1"), rat(rules.OverpricePerSec()))
	for s := m.Min; s <= m.Max; s++ {
		c, ok := worstCellCheapestCost(p, res, s)
		if !ok || c.Sign() <= 0 {
			continue
		}
		sale := rat(price.At(s))
		if sale.Cmp(mul(c, reqLimit)) > 0 {
			return true
		}
		if price.Shape() == "per_second" && sup.SecFull && s == m.Min && sale.Cmp(mul(c, secLimit)) > 0 {
			return true
		}
	}
	return false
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

// Only a previously approved, live nv-only tier can inherit this exception.
func tierPayload(p Payload, res string, old baseline) Payload {
	if p.Model.Videos > 0 && old.Model.ID == p.Model.ID && old.Model.Videos > 0 && (slices.Contains(old.Model.Res, res) || !old.Model.ArchivedResolutions[res].IsZero()) {
		nv := false
		for _, x := range old.SKUs {
			if x.Model != p.Model.ID || x.Res != res || !live(x) && !(x.Status == "archived" && x.ArchivedAt != nil && old.Model.ArchivedResolutions[res].Equal(*x.ArchivedAt)) {
				continue
			}
			if x.Material != "nv" {
				return p
			}
			nv = true
		}
		if nv {
			p.Model.Videos = 0
		}
	}
	return p
}

func live(x SKU) bool {
	return (x.Status == "active" || x.Status == "canary") && plugin.Positive(x.Cost) && ledgerPrecision(x.Cost)
}

func validTierKeysMap(t map[string]N, m Spec) bool {
	allowed := map[string]bool{}
	for _, r := range m.Res {
		allowed[r] = true
	}
	for r := range m.ArchivedResolutions {
		allowed[r] = true
	}
	for k, v := range t {
		r, suf, has := strings.Cut(k, ":")
		if !allowed[r] || !plugin.Positive(v) {
			return false
		}
		if has && suf != "base" && suf != "step" {
			return false
		}
	}
	for r := range allowed {
		p := priceAt(t, m, r)
		if !p.Valid() {
			return false
		}
	}
	return true
}

func check(p Payload, u Update, f N, previous ...baseline) bool {
	return checkWithFloor(p, u, f, DefaultFloorMarkup, previous...)
}

func checkWithFloor(p Payload, u Update, f, floorMarkup N, previous ...baseline) bool {
	var old baseline
	if len(previous) > 0 {
		old = previous[0]
	}
	m := p.Model
	if m.Min < 1 || m.Max < m.Min || m.Max > 120 || len(m.Res) == 0 || !plugin.Positive(f) {
		return false
	}
	if m.Mode != "per_second" && m.Mode != "base_plus_second" {
		return false
	}
	if !validTierKeysMap(u.Tiers, m) {
		return false
	}
	for _, res := range m.Res {
		price := priceAt(u.Tiers, m, res)
		if !price.Valid() {
			return false
		}
		tier := tierPayload(p, res, old)
		if !analyzeTierSupply(tier, res).AnyFull || !coverageAt(tier, res, price, f, floorMarkup) {
			return false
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
			Group int64  `json:"group_id"`
			SKU   string `json:"primary_sku"`
			OK    bool   `json:"ok"`
		} `json:"primary_checks"`
	}
	if json.Unmarshal(p.Video, &v) != nil || json.Unmarshal(plan.Revisions, &rev) != nil {
		return false
	}
	if v.Model.HybridTargetModel != "" && p.Action != "archive_model" && p.Action != "delist_model" {
		var b baseline
		if len(v.Updates) != 0 || p.Required < 6 || plan.Risk != "L2" || plan.Eligible || json.Unmarshal(p.Before, &b) != nil || json.Unmarshal(plan.Margin, &summary) != nil || len(summary.Checks) == 0 {
			return false
		}
		if p.Action == "restore_model" {
			v.SKUs = b.SKUs
		}
		type checkKey struct {
			group int64
			sku   string
		}
		expected := map[checkKey]bool{}
		count := 0
		for _, g := range b.Groups {
			if hybridGroup(g, v.Model) {
				count++
				for _, sku := range v.SKUs {
					if live(sku) {
						expected[checkKey{g.ID, sku.ID}] = true
					}
				}
				n, ok := rev.Groups[fmt.Sprintf("%d:%s", g.ID, v.Model.ID)]
				if !ok || n != g.Revision {
					return false
				}
			}
		}
		for _, check := range summary.Checks {
			key := checkKey{check.Group, check.SKU}
			if !check.OK || !expected[key] {
				return false
			}
			delete(expected, key)
		}
		return count > 0 && count == len(rev.Groups) && len(expected) == 0
	}
	if p.Action == "archive_model" {
		return plan.Risk == "L2" && !plan.Eligible && len(v.Updates) == 0 && rev.Groups != nil && len(rev.Groups) == 0
	}
	if p.Action == "adopt_manual_card" {
		if plan.Risk != "L2" || plan.Eligible || len(v.SKUs) != 0 || !v.Dry || len(v.Updates) == 0 || rev.Groups == nil || len(rev.Groups) != len(v.Updates) {
			return false
		}
		seen := map[int64]bool{}
		for _, u := range v.Updates {
			if seen[u.ID] || u.Allow != "keep" || len(u.Tiers) != 0 || u.Owner != "dispatch" || u.CardRevision == nil || u.CardHash == "" {
				return false
			}
			seen[u.ID] = true
			n, ok := rev.Groups[fmt.Sprintf("%d:%s", u.ID, v.Model.ID)]
			if !ok || n != u.Revision {
				return false
			}
		}
		return true
	}
	if p.Action == "delist_model" {
		if !validDelist(p, v) || plan.Risk != "L2" || plan.Eligible || rev.Groups == nil || len(rev.Groups) != len(v.Updates) {
			return false
		}
	} else if (p.Action == "restore_model" || p.Action == "upsert_model" || p.Cleanup()) && (plan.Risk != "L2" || plan.Eligible) {
		return false
	} else if len(v.Updates) > 0 && (json.Unmarshal(plan.Margin, &summary) != nil || len(summary.Checks) == 0) {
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

func originalCard(b baseline, group int64) (Card, bool) {
	for _, g := range b.Groups {
		if g.ID == group && len(g.Cards) == 1 {
			return g.Cards[0], true
		}
	}
	return Card{}, false
}

func pricesEqual(a, b Price) bool {
	return a.Shape() == b.Shape() &&
		rat(a.PerSec).Cmp(rat(b.PerSec)) == 0 &&
		rat(a.Base).Cmp(rat(b.Base)) == 0 &&
		rat(a.Step).Cmp(rat(b.Step)) == 0
}

func rampShift(next, prev Price) bool {
	return next.Min != prev.Min && (next.HasRamp() || prev.HasRamp())
}

// Match Core: compare only shared durations, with each curve's own origin.
func retailLower(next, prev Price, m, old Spec) bool {
	if !next.Valid() || !prev.Valid() {
		return false
	}
	for s := max(old.Min, m.Min); s <= min(old.Max, m.Max); s++ {
		if next.atRat(s).Cmp(prev.atRat(s)) < 0 {
			return true
		}
	}
	return next.Shape() == prev.Shape() && (rat(next.PerSec).Cmp(rat(prev.PerSec)) < 0 || rat(next.Base).Cmp(rat(prev.Base)) < 0 || rat(next.Step).Cmp(rat(prev.Step)) < 0)
}

func tierHasArchiveEvidence(b baseline, next Spec, obs []plugin.Observation, res string) bool {
	if slices.ContainsFunc(obs, func(o plugin.Observation) bool {
		return o.ShrinkRes == res && o.Model == next.ID && o.Risk == plugin.L2
	}) {
		return true
	}
	if len(obs) == 0 || next.Videos <= 0 {
		return false
	}
	// NV-loss archival requires that this tier historically had at least one live
	// `all` SKU (never archive a legacy nv-only tier as "nv loss"), that no live
	// `all` SKU remains upstream, and that every still-present formerly-`all` SKU
	// has a stability-confirmed `nv` observation in obs (not just a 1-poll flag).
	var hadLiveAll, confirmedNV bool
	for _, x := range b.SKUs {
		if x.Model != next.ID || x.Res != res || !live(x) {
			continue
		}
		if x.Material == "all" {
			hadLiveAll = true
		}
		if slices.Contains(obs[0].Unavailable, x.ID) {
			continue
		}
		mat := x.Material
		if slices.Contains(obs[0].NoVideo, x.ID) {
			mat = "nv"
		}
		if mat == "all" {
			return false
		}
		if x.Material == "all" {
			okObs := slices.ContainsFunc(obs, func(o plugin.Observation) bool {
				if o.SKU != x.ID || o.Model != next.ID {
					return false
				}
				var d detail
				return json.Unmarshal(o.Detail, &d) == nil && d.SKU.Material == "nv"
			})
			if !okObs {
				return false
			}
			confirmedNV = true
		}
	}
	return hadLiveAll && confirmedNV
}

// Recheck the frozen proposal, including cards created before a policy upgrade.
func validTierPatch(p plugin.Proposal, v Payload, b baseline) bool {
	if p.Action != "upsert_model" && p.Action != "update_price" {
		return true
	}
	if len(v.Model.Res) == 0 || slices.ContainsFunc(v.SKUs, func(x SKU) bool {
		if at, ok := v.Model.ArchivedResolutions[x.Res]; ok {
			return at.IsZero() || slices.Contains(v.Model.Res, x.Res) || x.Status != "archived" || x.ArchivedAt == nil || !at.Equal(*x.ArchivedAt)
		}
		return !slices.Contains(v.Model.Res, x.Res) || x.ArchivedAt != nil
	}) {
		return false
	}
	for r, at := range b.Model.ArchivedResolutions {
		if next, ok := v.Model.ArchivedResolutions[r]; ok {
			if !at.Equal(next) {
				return false
			}
			continue
		}
		if !slices.Contains(v.Model.Res, r) || !slices.ContainsFunc(p.Observations, func(o plugin.Observation) bool { return o.RestoreRes == r && o.Model == v.Model.ID }) {
			return false
		}
	}
	for _, s := range b.SKUs {
		_, was := b.Model.ArchivedResolutions[s.Res]
		at, now := v.Model.ArchivedResolutions[s.Res]
		if !now && !was {
			continue
		}
		if now {
			s.Status, s.ArchivedAt = "archived", &at
		} else {
			s.Status, s.ArchivedAt = "active", nil
		}
		if !slices.ContainsFunc(v.SKUs, func(x SKU) bool {
			want := s
			if was && !now {
				if x.Min >= v.Model.Min && x.Max <= v.Model.Max && x.Min <= x.Max {
					want.Min, want.Max = x.Min, x.Max
				}
				if x.Material == "all" || x.Material == "nv" {
					want.Material = x.Material
				}
				want.Cost = x.Cost
				want.Low = x.Low
				want.High = x.High
				if x.Status == "disabled" && want.Unit == "second" &&
					slices.ContainsFunc(p.Observations, func(o plugin.Observation) bool { return slices.Contains(o.Unavailable, want.ID) }) &&
					slices.ContainsFunc(v.SKUs, func(other SKU) bool { return other.Res == want.Res && live(other) }) {
					want.Status = "disabled"
				}
			}
			return reflect.DeepEqual(x, want)
		}) {
			return false
		}
	}
	structural := b.Model.ID != "" && !slices.Equal(b.Model.Res, v.Model.Res)
	if structural && (p.Action != "upsert_model" || p.Risk != plugin.L2 || p.Mode != "" && p.Mode != "l2") {
		return false
	}
	for _, r := range b.Model.Res {
		if !slices.Contains(v.Model.Res, r) && (v.Model.ArchivedResolutions[r].IsZero() || !tierHasArchiveEvidence(b, v.Model, p.Observations, r)) {
			return false
		}
	}
	for _, u := range v.Updates {
		card, exists := originalCard(b, u.ID)
		old := tiers(card)
		for _, r := range v.Model.Res {
			prev := priceAt(old, b.Model, r)
			next := priceAt(u.Tiers, v.Model, r)
			if len(u.Tiers) == 0 {
				next = priceAt(old, v.Model, r)
			}
			changed := !pricesEqual(prev, next) || rampShift(next, prev)
			if (changed || card.Owner == "dispatch" && len(u.Tiers) > 0) && !validateRetailCurve(next, v.Model.Min, v.Model.Max) {
				return false
			}
			if !changed {
				continue
			}
			if exists && card.Owner != "dispatch" && (prev.Valid() || slices.Contains(b.Model.Res, r)) {
				return false
			}
			if prev.Valid() && (prev.Shape() != next.Shape() || retailLower(next, prev, v.Model, b.Model)) && (p.Risk < plugin.L2 || p.Mode == "l1") {
				return false
			}
		}
		if !exists {
			if b.Model.ID != "" {
				return false
			}
			continue
		}
		if p.Action == "update_price" && card.Owner != "dispatch" {
			return false
		}
		if len(u.Tiers) == 0 {
			if p.Action == "update_price" || structural && slices.ContainsFunc(v.Model.Res, func(r string) bool {
				return !slices.Contains(b.Model.Res, r) && b.Model.ArchivedResolutions[r].IsZero()
			}) {
				return false
			}
			continue
		}
		if card.Lock != nil && time.Now().Before(*card.Lock) || !structural && card.Owner != "dispatch" || p.Kind == "成本更新" {
			return false
		}
		// Every archived resolution must retain exact prices unchanged.
		for k, price := range old {
			r, _, _ := strings.Cut(k, ":")
			if !slices.Contains(v.Model.Res, r) {
				if v.Model.ArchivedResolutions[r].IsZero() || u.Tiers[k] != price {
					return false
				}
			}
		}
	}
	return true
}

func (src *Plugin) CheckPlan(p plugin.Proposal, f N) error {
	var v Payload
	if p.Action == "delist_model" {
		if json.Unmarshal(p.Video, &v) != nil || !validDelist(p, v) {
			return errors.New("下架申请不符合二级审批要求")
		}
		return nil
	}
	bad := errors.New("主渠道加价地板或价卡保护校验失败")
	if json.Unmarshal(p.Video, &v) != nil || len(v.Updates) == 0 && v.Model.HybridTargetModel == "" && p.Action != "restore_model" && p.Action != "archive_model" {
		return bad
	}
	var before baseline
	if json.Unmarshal(p.Before, &before) != nil || !validTierPatch(p, v, before) {
		return bad
	}
	if p.Cleanup() {
		if p.Mode != "l2" || p.Risk != plugin.L2 || p.PureArchive || len(p.Observations) != 1 {
			return bad
		}
		want, err := src.cleanup(p.Observations[0], before)
		if err != nil || p.Action != want.Action || !reflect.DeepEqual(p.Video, want.Video) {
			return bad
		}
	}
	if p.Action == "adopt_manual_card" {
		if p.Mode != "l2" || p.Risk != plugin.L2 || len(v.SKUs) != 0 || !v.Dry || len(v.Updates) == 0 {
			return bad
		}
		seen := map[int64]bool{}
		now := time.Now()
		for _, u := range v.Updates {
			if seen[u.ID] {
				return bad
			}
			seen[u.ID] = true
			gIdx := slices.IndexFunc(before.Groups, func(g Group) bool { return g.ID == u.ID })
			if gIdx < 0 {
				return bad
			}
			g := before.Groups[gIdx]
			if !g.Managed || (g.Enabled != nil && !*g.Enabled) || !slices.Contains(g.Allow, v.Model.ID) || len(g.Cards) != 1 {
				return bad
			}
			card := g.Cards[0]
			if card.Owner == "dispatch" || card.Currency != "CNY" || (card.Lock != nil && now.Before(*card.Lock)) || u.Allow != "keep" || len(u.Tiers) != 0 || u.Owner != "dispatch" || u.CardRevision == nil || *u.CardRevision != card.CardRevision || u.CardHash == "" || u.CardHash != card.Hash {
				return bad
			}
		}
		return nil
	}
	if p.Action == "restore_model" {
		if p.Mode != "l2" || p.Risk != plugin.L2 || len(v.SKUs) != 0 || !v.Dry {
			return bad
		}
		v.SKUs = before.SKUs
	}
	floor := src.Rules.Floor()
	if v.Model.HybridTargetModel != "" && p.Action != "archive_model" {
		if p.Required < 6 || p.Risk != plugin.L2 || p.Mode != "l2" || !v.Dry {
			return bad
		}
		return checkHybrid(v, before.Groups, floor)
	}
	groupFactors := map[int64]N{}
	for _, g := range before.Groups {
		if plugin.Positive(g.Factor) {
			groupFactors[g.ID] = g.Factor
		}
	}
	for _, u := range v.Updates {
		if p.Action == "restore_model" && (u.Allow != "add" || len(u.Tiers) > 0) {
			return bad
		}
		if len(u.Tiers) == 0 {
			card, _ := originalCard(before, u.ID)
			u.Tiers = tiers(card)
		}
		gf := f
		if own, ok := groupFactors[u.ID]; ok {
			// Use each group's own effective factor when present (P2-04), but never looser than Core's f for single-group cards.
			if len(v.Updates) == 1 && rat(f).Cmp(rat(own)) < 0 {
				gf = f
			} else {
				gf = own
			}
		}
		if !checkWithFloor(v, u, gf, floor, before) {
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
	var b baseline
	_ = json.Unmarshal(p.Before, &b)
	want := v.Model
	skus := v.SKUs
	if p.Action == "delist_model" {
		if !validDelist(p, v) || !verifyDelist(v, reg.Models, groups, revs) {
			return false
		}
		want.Status = "delisted"
		want.ReplacementModel = v.ReplacementModel
		skus = b.SKUs
	} else if p.Action == "restore_model" || p.Action == "archive_model" || p.Action == "adopt_manual_card" {
		skus = b.SKUs
	} else if len(v.Updates) == 0 && v.Model.HybridTargetModel == "" {
		return false
	}
	found := false
	for _, got := range reg.Models {
		if got.ID != want.ID {
			continue
		}
		if found {
			return false
		}
		found = true
		// Only newly archived tiers receive a server-assigned timestamp. Keep
		// pre-existing timestamps bound and require every SKU to agree with Core.
		for r := range want.ArchivedResolutions {
			if _, existed := b.Model.ArchivedResolutions[r]; existed {
				continue
			}
			at := got.ArchivedResolutions[r]
			if at.IsZero() || !slices.Contains(b.Model.Res, r) {
				return false
			}
			want.ArchivedResolutions[r] = at
			for i, x := range skus {
				if x.Res == r {
					skus[i].ArchivedAt = &at
				}
			}
		}
		if p.Action == "delist_model" {
			got.DelistedAt = nil
			got.PlazaNoticeUntil = nil
		}
		got.PreDelist = ""
		want.PreDelist = ""
		got.Hash = ""
		want.Hash = ""
		if !reflect.DeepEqual(got, want) {
			return false
		}
	}
	if !found {
		return false
	}
	actual := slices.DeleteFunc(slices.Clone(reg.SKUs), func(x SKU) bool { return x.Model != want.ID })
	if len(actual) != len(skus) {
		return false
	}
	for _, x := range skus {
		if !slices.ContainsFunc(actual, func(y SKU) bool {
			if rat(x.Cost).Cmp(rat(y.Cost)) != 0 || rat(x.Low).Cmp(rat(y.Low)) != 0 || rat(x.High).Cmp(rat(y.High)) != 0 {
				return false
			}
			y.Cost = x.Cost
			y.Low = x.Low
			y.High = x.High
			return reflect.DeepEqual(x, y)
		}) {
			return false
		}
	}
	if want.HybridTargetModel != "" {
		if len(v.Updates) > 0 {
			return false
		}
		after := modelBase(reg, groups, want.ID)
		if !reflect.DeepEqual(after.Groups, b.Groups) {
			return false
		}
	}
	if len(revs) != len(v.Updates) {
		return false
	}
	// A correct revision on the requested groups does not prove that the
	// publisher didn't accidentally grant the model to another group.
	if len(p.Before) > 0 {
		seen := map[int64]bool{}
		for _, g := range groups {
			if seen[g.ID] {
				return false
			}
			seen[g.ID] = true
			if slices.ContainsFunc(v.Updates, func(u Update) bool { return u.ID == g.ID }) {
				continue
			}
			idx := slices.IndexFunc(b.Groups, func(old Group) bool { return old.ID == g.ID })
			var prev Group
			if idx >= 0 {
				prev = b.Groups[idx]
			}
			if slices.Contains(g.Allow, want.ID) != slices.Contains(prev.Allow, want.ID) {
				return false
			}
			cards := slices.DeleteFunc(slices.Clone(g.Cards), func(card Card) bool { return card.Model != want.ID })
			if len(cards) != len(prev.Cards) || len(cards) > 0 && !reflect.DeepEqual(cards, prev.Cards) {
				return false
			}
		}
		for _, g := range b.Groups {
			if !seen[g.ID] && (len(g.Cards) > 0 || slices.Contains(g.Allow, want.ID)) {
				return false
			}
		}
	}
	for _, u := range v.Updates {
		idx := slices.IndexFunc(groups, func(g Group) bool { return g.ID == u.ID })
		if idx < 0 {
			return false
		}
		g := groups[idx]
		rev := revs[fmt.Sprintf("%d:%s", u.ID, want.ID)]
		if !g.Managed || g.Enabled != nil && !*g.Enabled || rev != u.Revision+1 || g.revisionFor(want.ID) != rev || slices.Contains(g.Allow, want.ID) != (u.Allow != "remove") {
			return false
		}
		cards := slices.DeleteFunc(slices.Clone(g.Cards), func(c Card) bool { return c.Model != want.ID })
		if len(u.Tiers) == 0 {
			j := slices.IndexFunc(b.Groups, func(x Group) bool { return x.ID == g.ID })
			if j < 0 || len(cards) != len(b.Groups[j].Cards) {
				return false
			}
			for n, c := range cards {
				old := b.Groups[j].Cards[n]
				if p.Action == "adopt_manual_card" {
					if c.Owner != "dispatch" || c.Revision != rev || c.CardRevision != rev || c.Hash == "" || c.Hash == old.Hash {
						return false
					}
					old.Owner = "dispatch"
					old.Revision = rev
					old.CardRevision = rev
					old.Hash = c.Hash
				} else {
					c.Revision = old.Revision
				}
				if !reflect.DeepEqual(c, old) {
					return false
				}
			}
			continue
		}
		if len(cards) != 1 {
			return false
		}
		card := cards[0]
		owner := "dispatch"
		if orig, ok := originalCard(b, u.ID); ok {
			owner = orig.Owner
			if !reflect.DeepEqual(card.Lock, orig.Lock) {
				return false
			}
		}
		if card.Revision != rev || card.CardRevision != 0 && card.CardRevision != rev || card.Owner != owner || card.Mode != want.Mode || card.Currency != "CNY" || len(card.Tiers) != len(u.Tiers) {
			return false
		}
		for k, x := range u.Tiers {
			if rat(x).Cmp(rat(card.Tiers[k])) != 0 {
				return false
			}
		}
	}
	return true
}

// Require an affordable offer (per-second or per-request) for every advertised
// combination, matching Core's per-second optimal SKU margin audit.
func coverage(p Payload, res string, price Price, f N) bool {
	return coverageAt(p, res, price, f, DefaultFloorMarkup)
}

func coverageAt(p Payload, res string, price Price, f, floorMarkup N) bool {
	if !price.Valid() {
		return false
	}
	m := p.Model
	ratios := m.Ratios
	if len(ratios) == 0 {
		ratios = []string{""}
	}
	for _, r := range ratios {
		for _, video := range []bool{false, true} {
			if video && m.Videos == 0 {
				continue
			}
			for s := m.Min; s <= m.Max; s++ {
				if !slices.ContainsFunc(p.SKUs, func(x SKU) bool {
					return x.Model == m.ID && x.Res == res &&
						(x.Material == "all" || !video && x.Material == "nv") &&
						(x.Status == "active" || x.Status == "canary") &&
						(len(x.Ratios) == 0 || slices.Contains(x.Ratios, r)) &&
						s >= x.Min && s <= x.Max &&
						FloorAt(price.At(s), x.at(s), f, floorMarkup)
				}) {
					return false
				}
			}
		}
	}
	return true
}

func hybridGroup(g Group, m Spec) bool {
	return g.Managed && (g.Enabled == nil || *g.Enabled) && slices.Contains(g.Allow, m.HybridTargetModel) && (m.Status != "canary" || g.Canary)
}
func checkHybrid(v Payload, groups []Group, floor N) error {
	m := v.Model
	if m.ID != wanID || m.Family != "wan" || m.Adapter != "cc_wan_v1" || m.HybridTargetModel != wanTarget || len(v.Updates) > 0 || len(m.Res) == 0 || m.Mode != "per_second" {
		return policyReason("混合通道绑定或只读售价契约不符")
	}
	found := false
	for _, g := range groups {
		if !hybridGroup(g, m) {
			continue
		}
		found = true
		for _, res := range m.Res {
			per := g.HybridVideoPrices[m.HybridTargetModel][res]
			if !plugin.Positive(per) || !plugin.Positive(g.Factor) {
				return policyReason("分组 #%d 缺少 %s 现网售价或倍率", g.ID, res)
			}
			seen := false
			for _, sku := range v.SKUs {
				if !live(sku) || sku.Res != res {
					continue
				}
				seen = true
				if sku.Model != m.ID || sku.Min < m.Min || sku.Max > m.Max || sku.Min > sku.Max || sku.Unit != "request" && sku.Unit != "second" || sku.Granularity != "per_"+sku.Unit || !plugin.Positive(sku.Cost) {
					return policyReason("SKU %s 证据不完整", sku.ID)
				}
				// Sales accrue by second. For fixed and linear procurement the highest
				// duration is the best case, so a failure there rules out the entire SKU.
				if !FloorAt((Price{PerSec: per, Min: m.Min}).At(sku.Max), sku.at(sku.Max), g.Factor, floor) {
					return policyReason("分组 #%d SKU %s 全时长低于成本加价地板，需停用", g.ID, sku.ID)
				}
			}
			if !seen {
				return policyReason("%s 缺少可用 SKU", res)
			}
		}
	}
	if !found {
		return policyReason("缺少已授权的受管万相分组或灰度分组")
	}
	return nil
}
