package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"
)

func dispatchTiers(c *ChannelModelPricing, m ccModelSpec) map[string]float64 {
	t := tiersOf(c)
	if c != nil && len(t) == 0 && len(m.Resolutions) == 1 && c.PerRequestPrice != nil {
		t[m.Resolutions[0]] = *c.PerRequestPrice
	}
	return t
}

func (p *dispatchPlan) checkCard(action string, u dispatchUpdate, c *ChannelModelPricing) {
	if action == "adopt_manual_card" {
		// Ownership alone changes. A price edit requires its own subsequent plan.
		if c == nil || c.ManagedBy != "manual" && c.ManagedBy != "" || u.Action != "keep" || len(u.Tiers) != 0 || u.CardRevision == nil || *u.CardRevision != c.PricingRevision || u.CardHash != ccHash(c) {
			p.block("MANUAL_CARD_MISMATCH")
		}
		return
	}
	if u.CardRevision != nil || u.CardHash != "" {
		p.block("invalid_group_update")
	}
	if c != nil && c.ManagedBy != "dispatch" && (len(u.Tiers) > 0 || action == "update_price") {
		p.block("MANUAL_OWNED_CARD")
	}
}

func (p *dispatchPlan) checkCooldown(recentChange, recentCut, decrease bool) {
	if recentChange {
		p.block("price_change_cooldown")
	}
	if recentCut && decrease {
		p.block("price_decrease_cooldown")
	}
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
	ccVideoCatalog.RLock()
	defer ccVideoCatalog.RUnlock()
	snap := ccVideoCatalog.snapshot
	if snap.state("") != "fresh" || len(ccVideoCatalog.pendingLoss) > 0 || len(snap.Models) == 0 || len(snap.ActiveSKUs[model]) > 0 {
		return false
	}
	for _, sku := range r.skus[model] {
		_, known := snap.Models[sku.ID]
		_, newSKU := snap.Discovered[sku.ID]
		if known || newSKU || snap.Conflicts[sku.ID] {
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
