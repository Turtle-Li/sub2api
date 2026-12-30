package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"
)

func dispatchTiers(c *ChannelModelPricing, m ccModelSpec) map[string]float64 {
	t := tiersOf(c)
	if c != nil && len(t) == 0 && len(m.Resolutions) == 1 && c.PerRequestPrice != nil {
		t[m.Resolutions[0]] = *c.PerRequestPrice
	}
	return t
}

func (p *dispatchPlan) checkCard(action string, u dispatchUpdate, c *ChannelModelPricing, old, next ccModelSpec) {
	if action == "adopt_manual_card" {
		// Ownership alone changes. A price edit requires its own subsequent plan.
		if c == nil || c.BillingMode != BillingModeVideo || c.Currency != PricingCurrencyCNY ||
			(c.ManagedBy != "manual" && c.ManagedBy != "") || u.Action != "keep" || len(u.Tiers) != 0 ||
			u.CardRevision == nil || *u.CardRevision != c.PricingRevision || u.CardHash != ccHash(c) {
			p.block("MANUAL_CARD_MISMATCH")
		}
		return
	}
	if u.CardRevision != nil || u.CardHash != "" {
		p.block("invalid_group_update")
	}
	if c == nil || c.ManagedBy == "dispatch" {
		return
	}
	if old.ID == next.ID && old.MinSeconds != next.MinSeconds {
		before := dispatchTiers(c, old.pricedSpec())
		for _, res := range old.pricedSpec().Resolutions {
			if _, hasBS, ok := validCCTierTariffKeys(before, res); ok && hasBS {
				p.block("MANUAL_OWNED_CARD")
				return
			}
		}
	}
	if action == "cleanup_tiers" && validArchivePrices(action, old, next, dispatchTiers(c, old), u.Tiers) {
		// The plan independently enforces card locks and exact L2 approval.
		return
	}
	structural := action == "upsert_model" && old.ID == next.ID && len(old.Resolutions) > 0 && !slices.Equal(old.Resolutions, next.Resolutions)
	if structural && len(u.Tiers) == 0 && slices.Equal(slices.Sorted(slices.Values(old.pricedSpec().Resolutions)), slices.Sorted(slices.Values(next.pricedSpec().Resolutions))) {
		return // Archive/restore without touching the original card.
	}
	if len(u.Tiers) == 0 && action != "update_price" && !structural {
		return
	}
	if structural && (c.LockedUntil == nil || !time.Now().Before(*c.LockedUntil)) && retainedPricesMatch(dispatchTiers(c, old), u.Tiers, old.pricedSpec(), next.pricedSpec()) {
		p.deny("manual_card_tier_change_requires_l2")
		return
	}
	p.block("MANUAL_OWNED_CARD")
}

func retainedPricesMatch(before, after map[string]float64, old, next ccModelSpec) bool {
	for k := range before {
		res, suffix, hasSuffix := strings.Cut(k, ":")
		if !slices.Contains(old.Resolutions, res) || (hasSuffix && suffix != "base" && suffix != "step") {
			return false
		}
	}
	for k := range after {
		res, suffix, hasSuffix := strings.Cut(k, ":")
		if !slices.Contains(next.Resolutions, res) || (hasSuffix && suffix != "base" && suffix != "step") {
			return false
		}
	}
	for _, res := range old.Resolutions {
		if _, _, ok := validCCTierTariffKeys(before, res); !ok {
			return false
		}
		retained := slices.Contains(next.Resolutions, res)
		for _, suffix := range []string{"", ":base", ":step"} {
			key := res + suffix
			bv, bOK := before[key]
			av, aOK := after[key]
			if !retained {
				if aOK {
					return false
				}
				continue
			}
			if bOK != aOK || (bOK && av != bv) {
				return false
			}
		}
	}
	for _, res := range next.Resolutions {
		if _, _, ok := validCCTierTariffKeys(after, res); !ok {
			return false
		}
	}
	return true
}

func (p *dispatchPlan) checkCooldown(recentChange, recentCut, decrease bool) {
	if recentChange {
		p.block("price_change_cooldown")
	}
	if recentCut && decrease {
		p.block("price_decrease_cooldown")
	}
}

func tierRank(res string) int {
	switch res {
	case "480p":
		return 1
	case "720p":
		return 2
	case "1080p":
		return 3
	case "4k":
		return 4
	default:
		return 0
	}
}

// Evaluate both cards against the same live supply. A missing target route
// cannot be repaired by changing the retail price. Only previously saleable
// durations count as a loss, but the replacement must cover the entire spec.
func dispatchTierFloor(current *registrySnapshot, before, after ccTariff, res string, skus []ccSKU, factor float64) (covered, recovery bool) {
	old, next := before.spec, after.spec
	before.factor, after.factor = factor, factor
	ratios := next.Ratios
	if len(ratios) == 0 {
		ratios = []string{""}
	}
	for _, video := range []bool{false, true} {
		if video && (next.MaxReferenceVideos == 0 || legacyNVOnlyTier(current, next.ID, res)) {
			continue
		}
		for sec := next.MinSeconds; sec <= next.MaxSeconds; sec++ {
			_, _, _, _, sale, valid := after.resolveUserCharge(res, sec, next.MinSeconds, video)
			if !valid {
				return false, false
			}
			for _, ratio := range ratios {
				best := dispatchBestCost(skus, res, ratio, video, sec)
				if best <= 0 || !meetsCCMarginFloor(best, sale, CCVideoMinMarkupFloor) {
					return false, false
				}
				if !recovery && sec >= old.MinSeconds && sec <= old.MaxSeconds && (!video || old.MaxReferenceVideos > 0) && (len(old.Ratios) == 0 || slices.Contains(old.Ratios, ratio)) {
					_, _, _, _, prev, ok := before.resolveUserCharge(res, sec, old.MinSeconds, video)
					recovery = !ok || !meetsCCMarginFloor(best, prev, CCVideoMinMarkupFloor)
				}
			}
		}
	}
	return true, recovery
}

// A pricing audit cannot obtain an exemption by narrowing the sale window,
// dropping an expensive tier, or substituting a cheaper new upstream SKU.
func dispatchTierSevereAnomaly(current *registrySnapshot, oldTariff, newTariff ccTariff, res string, skus []ccSKU, factor float64) bool {
	old, next := oldTariff.spec, newTariff.spec
	if current == nil || old.ID == "" || old.ID != next.ID || !slices.Contains(old.Resolutions, res) ||
		old.MinSeconds != next.MinSeconds || old.MaxSeconds != next.MaxSeconds ||
		!slices.Equal(old.Resolutions, next.Resolutions) || !slices.Equal(old.Ratios, next.Ratios) || old.MaxReferenceVideos != next.MaxReferenceVideos {
		return false
	}
	ordered := slices.Clone(next.Resolutions)
	slices.SortFunc(ordered, func(a, b string) int { return tierRank(a) - tierRank(b) })
	for _, r := range ordered {
		if covered, _ := dispatchTierFloor(current, oldTariff, newTariff, r, skus, factor); !covered {
			return false
		}
	}
	// Compare sticker prices at factor one. Only the floor uses the group's
	// minimum effective factor. Use the worst of the cheapest covered cells.
	oldTariff.factor, newTariff.factor = 1, 1
	prior := current.available(old.ID, false)
	ratios := next.Ratios
	if len(ratios) == 0 {
		ratios = []string{""}
	}
	limit := big.NewRat(18, 5)
	severe := false
	for sec := next.MinSeconds; sec <= next.MaxSeconds; sec++ {
		var prevOld, prevNew [2]int64
		var prevRes [2]string
		for _, r := range ordered {
			var best, previousBest int64
			materials := []bool{false}
			if next.MaxReferenceVideos > 0 && !legacyNVOnlyTier(current, next.ID, r) {
				materials = append(materials, true)
			}
			for _, video := range materials {
				for _, ratio := range ratios {
					if cost := dispatchBestCost(skus, r, ratio, video, sec); cost > best {
						best = cost
					}
					if r == res {
						cost := dispatchBestCost(prior, r, ratio, video, sec)
						if cost <= 0 {
							return false
						}
						if cost > previousBest {
							previousBest = cost
						}
					}
				}
			}
			// Legacy cards can quote different prices with and without a video.
			for i, video := range materials {
				_, _, _, _, sale, ok := newTariff.resolveUserCharge(r, sec, next.MinSeconds, video)
				if !ok || best <= 0 || sale <= prevNew[i] || big.NewRat(sale, best).Cmp(limit) > 0 {
					return false
				}
				_, _, _, _, before, ok := oldTariff.resolveUserCharge(r, sec, old.MinSeconds, video)
				if !ok {
					return false
				}
				if r == res && big.NewRat(before, previousBest).Cmp(limit) > 0 ||
					prevRes[i] != "" && (r == res || prevRes[i] == res) && prevOld[i] >= before {
					severe = true
				}
				prevOld[i], prevNew[i], prevRes[i] = before, sale, r
			}
		}
	}
	return severe
}

func dispatchBestCost(skus []ccSKU, res, ratio string, video bool, sec int) int64 {
	var best int64
	for _, x := range skus {
		if (x.Status == "active" || x.Status == "canary") && x.matchesCanvas(res, ratio, video) {
			if cost := x.costUnits(sec); cost > 0 && (best == 0 || cost < best) {
				best = cost
			}
		}
	}
	return best
}

// Compare complete curves, including shape changes. A tie on a brand new
// tier still requires L2 but retains the ordinary expansion cooldown.
func isTierLadderCorrection(action string, before, after ccTariff, res string) (correction, required bool) {
	old, next := before.spec, after.spec
	if action != "upsert_model" || old.ID == "" || old.ID != next.ID || !slices.Contains(old.Resolutions, res) || tierRank(res) == 0 {
		return false, false
	}
	for _, hi := range next.Resolutions {
		if tierRank(hi) <= tierRank(res) || slices.Contains(old.Resolutions, hi) {
			continue
		}
		_, restored := old.ArchivedResolutions[hi]
		for sec := next.MinSeconds; sec <= next.MaxSeconds; sec++ {
			_, _, _, _, high, okH := after.resolveUserCharge(hi, sec, next.MinSeconds, false)
			_, _, _, _, low, okL := after.resolveUserCharge(res, sec, next.MinSeconds, false)
			if !okH || !okL || low >= high {
				return false, false
			}
			if sec < old.MinSeconds || sec > old.MaxSeconds {
				continue
			}
			_, _, _, _, prev, ok := before.resolveUserCharge(res, sec, old.MinSeconds, false)
			if ok && prev >= high {
				correction = true
				required = required || restored || prev > high
			}
		}
	}
	return correction, required
}

// Write transactions lock the pointer before the lease. A missing token is
// compatible only on an installation that has never elected a leader.
func (b dispatchApply) checkLease(ctx context.Context, tx *sql.Tx) error {
	var holder string
	var token int64
	var valid bool
	if _, err := tx.ExecContext(ctx, `LOCK TABLE dispatch_leases IN SHARE MODE`); err != nil {
		return err
	}
	err := tx.QueryRowContext(ctx, `SELECT holder_id,fencing_token,expires_at>clock_timestamp() FROM dispatch_leases WHERE lease_key='dispatch_leader' FOR UPDATE`).Scan(&holder, &token, &valid)
	if errors.Is(err, sql.ErrNoRows) {
		if b.Fence == 0 && b.Holder == "" {
			return nil
		}
	} else if err != nil {
		return err
	} else if valid && b.Fence > 0 && b.Fence == token && b.Holder == holder && holder != "" {
		return nil
	}
	return reject(409, "STALE_FENCING_TOKEN")
}

func (b dispatchApply) compensation() bool {
	return b.Mode == "compensate_publication" || b.ExpectedCurrent != "" || b.ExpectedPointer != 0 || b.SourcePublication != ""
}
func (b dispatchApply) checkCompensation(ctx context.Context, tx *sql.Tx, i dispatchIdentity) error {
	if b.ExpectedCurrent != i.Revision || b.ExpectedPointer != i.Version || b.ExpectedPointer <= 0 || b.SourcePublication != i.Revision || b.Target == "" {
		return revisionConflict()
	}
	var matches bool
	// The original write must have produced this exact pointer generation, not
	// just the same revision reached by a later rollback (ABA).
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM dispatch_idempotency w JOIN video_model_registry_revisions r ON r.id=w.response_json->>'new_registry_revision_id'
 JOIN dispatch_publications p ON p.revision_id=r.id WHERE w.site_instance_id=$1 AND w.domain LIKE 'video.cc:%' AND r.id=$2 AND r.parent_id=$3 AND w.response_json->>'new_pointer_version'=$4::text AND w.response_json->>'previous_registry_revision_id'=$3 AND COALESCE(w.response_json->>'status','VERIFIED') NOT IN ('ROLLED_BACK','ROLLBACK_FAILED'))`, i.Site, i.Revision, b.Target, strconv.FormatInt(i.Version, 10)).Scan(&matches)
	if err != nil {
		return err
	}
	if !matches {
		return revisionConflict()
	}
	return nil
}

func delistEvidence(r *registrySnapshot, model string) bool {
	return tierShrinkEvidence(r, model, nil)
}

func sameSKUSet(a, b []ccSKU) bool {
	if len(a) != len(b) {
		return false
	}
	left := slices.Clone(a)
	right := slices.Clone(b)
	cmpID := func(x, y ccSKU) int { return strings.Compare(x.ID, y.ID) }
	slices.SortFunc(left, cmpID)
	slices.SortFunc(right, cmpID)
	return ccHash(left) == ccHash(right)
}

// Allow unattended stop-loss only when upstream channels are confirmed unavailable:
//  1. delist_model (live delistEvidence is already enforced in dispatchPlan)
//  2. pure tier archival: no SKU deletion, price/card writes or unrelated edits.
func isAutoUnavailableAction(old, next *registrySnapshot, req dispatchProposal, groups map[int64]dispatchGroup) bool {
	if req.Domain != "video.cc" || req.Video == nil || old == nil || next == nil {
		return false
	}
	if old.models[req.Video.Model.ID].HybridTargetModel != "" && len(req.Video.Updates) > 0 {
		return false
	}
	if req.Action == "delist_model" {
		return len(req.Video.SKUs) == 0 && !slices.ContainsFunc(req.Video.Updates, func(u dispatchUpdate) bool {
			return u.Action != "remove" || len(u.Tiers) != 0 || u.CardRevision != nil || u.CardHash != ""
		})
	}
	if req.Action != "upsert_model" || len(req.Video.Updates) == 0 {
		return false
	}
	oldModel, exists := old.models[req.Video.Model.ID]
	nextModel, ok := next.models[req.Video.Model.ID]
	if !exists || !ok || !oldModel.orderable() || !nextModel.orderable() {
		return false
	}
	removed := removedTiers(oldModel, nextModel)
	if len(removed) == 0 || len(nextModel.Resolutions) == 0 {
		return false
	}
	want := oldModel
	want.Resolutions = slices.DeleteFunc(slices.Clone(oldModel.Resolutions), func(r string) bool { return slices.Contains(removed, r) })
	want.ArchivedResolutions = maps.Clone(oldModel.ArchivedResolutions)
	if want.ArchivedResolutions == nil {
		want.ArchivedResolutions = map[string]time.Time{}
	}
	want.SpecSHA256 = nextModel.SpecSHA256
	expectedSKUs := slices.Clone(old.skus[oldModel.ID])
	for _, res := range removed {
		at, ok := nextModel.ArchivedResolutions[res]
		if !ok || at.IsZero() {
			return false
		}
		want.ArchivedResolutions[res] = at
		for j := range expectedSKUs {
			if expectedSKUs[j].Resolution == res {
				expectedSKUs[j].Status, expectedSKUs[j].ArchivedAt = "archived", &at
			}
		}
	}
	if ccHash(want) != ccHash(nextModel) || !sameSKUSet(expectedSKUs, next.skus[oldModel.ID]) {
		return false
	}
	for _, u := range req.Video.Updates {
		if u.Action != "keep" || len(u.Tiers) != 0 || u.CardRevision != nil || u.CardHash != "" {
			return false
		}
		g, ok := groups[u.Group]
		if !ok || !g.Managed {
			return false
		}
		c := g.card(oldModel.ID)
		if c == nil {
			return false
		}
	}
	return true
}

func removedTiers(old, next ccModelSpec) []string {
	return slices.DeleteFunc(slices.Clone(old.Resolutions), func(res string) bool { return slices.Contains(next.Resolutions, res) })
}

// A nil scope checks the entire model for delisting. Check both catalog
// projections: a known SKU can reappear as a discovery before activation.
func tierShrinkEvidence(current *registrySnapshot, model string, removed []string) bool {
	return tierShrinkEvidenceFor(current, model, removed, false)
}

// tierShrinkEvidenceFor verifies whether the removed resolutions lack viable
// upstream supply. When allowNVLoss is true (L2 human-approved remediation only,
// never unattended auto_unavailable) and the model requires reference videos,
// a tier whose remaining upstream SKUs all dropped reference-video support (nv)
// is also accepted as valid shrink evidence.
func tierShrinkEvidenceFor(current *registrySnapshot, model string, removed []string, allowNVLoss bool) bool {
	ccVideoCatalog.RLock()
	defer ccVideoCatalog.RUnlock()
	snap := ccVideoCatalog.snapshot
	if current == nil || snap.state("") != "fresh" || len(ccVideoCatalog.pendingLoss) > 0 || len(snap.Models) == 0 {
		return false
	}
	if removed == nil {
		return tierAbsentUpstream(current, snap, model, nil, false)
	}
	for _, res := range removed {
		// Only allow nv-loss archival when the model requires reference videos AND
		// this specific tier historically had at least one live `all` SKU (never a
		// legacy nv-only tier).
		tierHadLiveAll := slices.ContainsFunc(current.skus[model], func(s ccSKU) bool {
			return s.Resolution == res && (s.Status == "active" || s.Status == "canary") && s.Material == "all"
		})
		requireVideo := allowNVLoss && current.models[model].MaxReferenceVideos > 0 && tierHadLiveAll && !legacyNVOnlyTier(current, model, res)
		if !tierAbsentUpstream(current, snap, model, []string{res}, requireVideo) {
			return false
		}
	}
	return true
}

func tierAbsentUpstream(current *registrySnapshot, snap *ccCatalogSnapshot, model string, removed []string, requireVideo bool) bool {
	inScope := func(s ccSKU) bool { return removed == nil || slices.Contains(removed, s.Resolution) }
	if slices.ContainsFunc(snap.ActiveSKUs[model], func(s ccSKU) bool {
		if !inScope(s) {
			return false
		}
		if requireVideo && s.Material != "all" {
			return false
		}
		return true
	}) {
		return false
	}
	for _, sku := range current.skus[model] {
		if !inScope(sku) {
			continue
		}
		entry, known := snap.Models[sku.ID]
		if !known {
			entry, known = snap.Discovered[sku.ID]
		}
		if known {
			if requireVideo && !entry.SupportsReferenceVideo {
				continue
			}
			return false
		}
		if snap.Conflicts[sku.ID] {
			return false
		}
	}
	// A replacement channel can be discoverable before it has a registry ID.
	// Match the same CC naming convention as the dispatch compiler.
	for id, entry := range snap.Discovered {
		if discoveredInScope(id, model, removed) {
			if requireVideo && !entry.SupportsReferenceVideo {
				continue
			}
			return false
		}
	}
	for id := range snap.Conflicts {
		if discoveredInScope(id, model, removed) {
			return false
		}
	}
	return true
}

// Follow the active lineage, not the most recently created revision (it may
// already have been rolled back). Only restore grants actually removed there.
func (p *dispatchPlan) validateRestore(ctx context.Context, q registryReader, current *registrySnapshot, m ccModelSpec, updates []dispatchUpdate, groups map[int64]dispatchGroup) error {
	var status string
	var raw []byte
	if current.models[m.ID].DelistedAt == nil {
		p.block("RESTORE_SCOPE_MISMATCH")
		return nil
	}
	err := q.QueryRowContext(ctx, `WITH RECURSIVE lineage AS (
 SELECT id,parent_id FROM video_model_registry_revisions WHERE id=$1
 UNION SELECT v.id,v.parent_id FROM video_model_registry_revisions v JOIN lineage l ON l.parent_id=v.id
 ) SELECT prior->>'status',d.prior_groups FROM lineage l
 JOIN video_model_registry_revisions parent ON parent.id=l.parent_id
 JOIN video_model_registry_revisions child ON child.id=l.id
 JOIN dispatch_publications d ON d.revision_id=l.id,
 jsonb_array_elements(parent.payload->'models') prior,jsonb_array_elements(child.payload->'models') removed
 WHERE prior->>'id'=$2 AND prior->>'status' IN ('active','canary') AND removed->>'id'=$2 AND removed->>'status'='delisted' AND removed->>'delisted_at'=$3`, current.id, m.ID, current.models[m.ID].DelistedAt.UTC().Format(time.RFC3339Nano)).Scan(&status, &raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var prior map[int64]dispatchGroup
	if err != nil || json.Unmarshal(raw, &prior) != nil || prior == nil || status != m.Status || len(updates) == 0 && len(prior) > 0 {
		p.block("RESTORE_SCOPE_MISMATCH")
		return nil
	}
	for _, u := range updates {
		g := prior[u.Group]
		if !g.Managed || !g.Allow.Enabled || !slices.Contains(g.Allow.Models, m.ID) || !groups[u.Group].Managed || u.Action != "add" || len(u.Tiers) != 0 {
			p.block("RESTORE_SCOPE_MISMATCH")
		}
	}
	return nil
}
