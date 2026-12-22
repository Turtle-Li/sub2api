package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
)

func recordPublication(ctx context.Context, tx *sql.Tx, revision string, v *dispatchVideo, old, nextModel ccModelSpec, before, after map[int64]dispatchGroup) error {
	prev, err := json.Marshal(before)
	if err != nil {
		return err
	}
	next, err := json.Marshal(after)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO dispatch_publications(revision_id,prior_groups,result_groups) VALUES($1,$2::jsonb,$3::jsonb)`, revision, string(prev), string(next)); err != nil {
		return err
	}
	modelID := nextModel.ID
	if modelID == "" && v != nil {
		modelID = v.Model.ID
	}
	oldPriced := old.pricedSpec()
	for _, u := range v.Updates {
		original := dispatchTiers(before[u.Group].card(modelID), oldPriced)
		updated := dispatchTiers(after[u.Group].card(modelID), nextModel)
		if len(updated) == 0 {
			updated = u.Tiers
		}
		oldTariff := ccTariff{model: modelID, spec: old, userPrices: original, factor: 1}
		newTariff := ccTariff{model: modelID, spec: nextModel, userPrices: updated, factor: 1}
		// Record every resolution price change (including archive-restored tiers and
		// implicit ramp changes from MinSeconds updates) under the canonical resolution tier key.
		for _, res := range nextModel.Resolutions {
			if !slices.Contains(oldPriced.Resolutions, res) {
				continue
			}
			oldSec, oldBS, oldOK := validCCTierTariffKeys(original, res)
			oldHasLegacySec := !oldSec && (oldTariff.userSecondPrice(res, false) > 0 || oldTariff.userSecondPrice(res, true) > 0)
			if oldHasLegacySec {
				oldSec = true
				oldOK = true
			}
			newSec, newBS, newOK := validCCTierTariffKeys(updated, res)
			if !oldOK || !newOK {
				continue
			}
			shapeChanged := oldSec != newSec || oldBS != newBS
			keysChanged := shapeChanged || oldHasLegacySec ||
				(oldSec && original[res] != updated[res]) ||
				(oldBS && (original[res+":base"] != updated[res+":base"] || original[res+":step"] != updated[res+":step"]))
			rampShift := (oldBS || newBS) && old.MinSeconds != nextModel.MinSeconds
			if !keysChanged && !rampShift {
				continue
			}
			var anyLower, anyHigher bool
			loSec := max(old.MinSeconds, nextModel.MinSeconds)
			hiSec := min(old.MaxSeconds, nextModel.MaxSeconds)
			for _, hasVideo := range []bool{false, true} {
				for sec := loSec; sec <= hiSec; sec++ {
					_, _, _, _, oldU, ok1 := oldTariff.resolveUserCharge(res, sec, old.MinSeconds, hasVideo)
					_, _, _, _, newU, ok2 := newTariff.resolveUserCharge(res, sec, nextModel.MinSeconds, hasVideo)
					if ok1 && ok2 {
						if newU < oldU {
							anyLower = true
						} else if newU > oldU {
							anyHigher = true
						}
					}
				}
			}
			if !anyLower && !shapeChanged && !oldHasLegacySec {
				for _, tk := range []string{res, res + ":base", res + ":step"} {
					if original[tk] > 0 && updated[tk] > 0 && updated[tk] < original[tk] {
						anyLower = true
						break
					}
				}
			}
			if !shapeChanged && !anyLower && !anyHigher && !(keysChanged && !oldHasLegacySec) {
				continue
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO dispatch_price_changes(revision_id,group_id,model_id,tier,decrease) VALUES($1,$2,$3,$4,$5)`, revision, u.Group, modelID, res, anyLower); err != nil {
				return err
			}
		}
	}
	return nil
}

// Replay the inverse of the publication chain only when the live cards still
// match its result. Never replace an intervening manual edit during rollback.
func rollbackGroups(ctx context.Context, tx *sql.Tx, from, target string, strict bool, reverted *[]string) (map[int64]dispatchGroup, map[int64]dispatchGroup, error) {
	before, after := map[int64]dispatchGroup{}, map[int64]dispatchGroup{}
	groups, err := dispatchGroups(ctx, tx, true)
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{}
	for from != target {
		if seen[from] || from == "" {
			return nil, nil, revisionConflict()
		}
		seen[from] = true
		*reverted = append(*reverted, from)
		var parent string
		var prev, next []byte
		err = tx.QueryRowContext(ctx, `SELECT COALESCE(r.parent_id,''),p.prior_groups,p.result_groups FROM video_model_registry_revisions r LEFT JOIN dispatch_publications p ON p.revision_id=r.id WHERE r.id=$1`, from).Scan(&parent, &prev, &next)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, revisionConflict()
		}
		if err != nil {
			return nil, nil, err
		}
		if strict && (parent != target || len(prev) == 0) {
			return nil, nil, revisionConflict()
		}
		from = parent
		if len(prev) == 0 {
			continue
		}
		var prior, result map[int64]dispatchGroup
		if json.Unmarshal(prev, &prior) != nil || json.Unmarshal(next, &result) != nil || prior == nil || result == nil || len(prior) != len(result) {
			return nil, nil, revisionConflict()
		}
		for id, want := range result {
			live, ok := groups[id]
			if !ok || prior[id].ID != id || strict && live.Revision != want.Revision || ccHash(live.Allow) != ccHash(want.Allow) || ccHash(live.Cards) != ccHash(want.Cards) {
				return nil, nil, revisionConflict()
			}
			if _, ok = before[id]; !ok {
				before[id] = live
			}
			live.Allow, live.Cards = prior[id].Allow, prior[id].Cards
			live.Revision = before[id].Revision + 1
			groups[id] = live
			after[id] = live
		}
	}
	return before, after, nil
}
