package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
)

type dispatchApproval struct {
	Channel  string    `json:"channel"`
	Approver string    `json:"approver_id"`
	At       time.Time `json:"approved_at"`
	Action   string    `json:"card_action_id"`
}
type dispatchApply struct {
	ExpectedCurrent   string            `json:"expected_current_revision_id,omitempty"`
	ExpectedPointer   int64             `json:"expected_current_pointer_version,omitempty"`
	SourcePublication string            `json:"source_publication_id,omitempty"`
	Holder            string            `json:"holder_id,omitempty"`
	Fence             int64             `json:"fencing_token,omitempty"`
	Key               string            `json:"idempotency_key"`
	Site              string            `json:"site_instance_id"`
	Domain            string            `json:"domain"`
	Proposal          string            `json:"proposal_id"`
	PlanID            string            `json:"plan_id"`
	PlanHash          string            `json:"plan_hash"`
	Execution         string            `json:"execution_mode"`
	Mode              string            `json:"mode"`
	Approval          dispatchApproval  `json:"approval_ref"`
	Expected          dispatchRevisions `json:"expected_revisions"`
	Video             *dispatchVideo    `json:"video_payload"`
	LLM               *dispatchLLM      `json:"llm_payload"`
	Target            string            `json:"target_registry_revision_id"`
	Reason            string            `json:"reason"`
	Force             bool              `json:"force_override_manual"`

	MediaPrice *dispatchMediaPrice `json:"media_price_payload,omitempty"`
}
type dispatchResult struct {
	Status      string           `json:"status,omitempty"`
	Publication string           `json:"publication_id,omitempty"`
	Updated     *time.Time       `json:"updated_at,omitempty"`
	Applied     bool             `json:"applied"`
	Idempotent  bool             `json:"idempotent"`
	New         string           `json:"new_registry_revision_id"`
	Previous    string           `json:"previous_registry_revision_id"`
	Version     int64            `json:"new_pointer_version"`
	Groups      map[string]int64 `json:"new_group_pricing_revisions"`
	Verified    bool             `json:"readback_verified"`
}

const (
	dispatchPlanTTL      = 4 * time.Hour
	dispatchApprovalSpan = 30 * time.Minute
)

func approvalJSON(a dispatchApproval) string { raw, _ := json.Marshal(a); return string(raw) }

func checkApply(b dispatchApply, i dispatchIdentity, stored savedDispatchPlan, live dispatchPlan) error {
	return checkApplyWithContext(b, i, stored, live, nil, nil, nil)
}

func checkApplyWithContext(b dispatchApply, i dispatchIdentity, stored savedDispatchPlan, live dispatchPlan, old, next *registrySnapshot, groups map[int64]dispatchGroup) error {
	p, req := stored.Plan, stored.Proposal
	if b.Domain == "media.price" {
		if b.Execution != "l2_approved" || req.Requested != "l2" {
			return reject(403, "APPROVAL_REQUIRED")
		}
		if b.MediaPrice == nil || b.LLM != nil || b.Video != nil || ccHash(b.MediaPrice) != ccHash(req.MediaPrice) {
			return reject(409, "PLAN_MISMATCH")
		}
	}
	if p.ID != b.PlanID || p.Hash != b.PlanHash || p.Site != i.Site || req.Proposal != b.Proposal || req.Domain != b.Domain || ccHash(b.Video) != ccHash(req.Video) || ccHash(b.LLM) != ccHash(req.LLM) || !time.Now().Before(p.Expires) {
		return reject(409, "PLAN_MISMATCH")
	}
	if !live.Gate.OK {
		return &DispatchError{409, "CAPABILITY_GATE_BLOCKED", live.Gate}
	}
	if b.Video != nil && b.Video.Model.HybridTargetModel != "" && (len(b.Video.Updates) != 0 || ccHash(p.Margin) != ccHash(live.Margin)) {
		return reject(409, "PLAN_MISMATCH")
	}
	if b.Force {
		return invalidDispatch()
	}
	for _, code := range []string{"DELIST_EVIDENCE_STALE", "TIER_SHRINK_EVIDENCE_STALE", "ARCHIVE_EVIDENCE_STALE", "MANUAL_OWNED_CARD", "MANUAL_CARD_MISMATCH", "price_change_cooldown", "price_decrease_cooldown"} {
		if slices.Contains(live.Blockers, code) || slices.Contains(p.Blockers, code) {
			return reject(409, code)
		}
	}
	if (req.Action == "adopt_manual_card" || archiveCleanup(req.Action)) && (req.Requested != "l2" || b.Execution != "l2_approved") {
		return reject(403, "APPROVAL_REQUIRED")
	}
	if live.SpecHash != p.SpecHash {
		return reject(409, "PLAN_MISMATCH")
	}
	if b.Expected.ID != i.Revision || b.Expected.Version != i.Version || p.Revisions.ID != i.Revision || p.Revisions.Version != i.Version || !maps.Equal(b.Expected.Groups, p.Revisions.Groups) || !maps.Equal(p.Revisions.Groups, live.Revisions.Groups) || slices.Contains(live.Blockers, "REVISION_CONFLICT") {
		return revisionConflict()
	}
	switch b.Execution {
	case "l1":
		if !i.L1 || b.Domain != "video.cc" {
			return reject(403, "DISPATCH_L1_DISABLED")
		}
		if slices.Contains(live.Denials, "MANUAL_OWNED_CARD") {
			return reject(409, "MANUAL_OWNED_CARD")
		}
		if req.Action == "delist_model" || !p.Eligible || !live.Eligible || req.Requested != "l1" || b.Force {
			return reject(403, "L1_NOT_ELIGIBLE")
		}
	case "auto_unavailable":
		if b.Domain != "video.cc" || !isAutoUnavailableAction(old, next, req, groups) ||
			slices.Contains(live.Denials, "tier_shrink_nv_loss_requires_l2") || slices.Contains(p.Denials, "tier_shrink_nv_loss_requires_l2") {
			return reject(403, "AUTO_UNAVAILABLE_NOT_ELIGIBLE")
		}
		a := b.Approval
		now := time.Now()
		if a.Channel != "auto_unavailable" || a.Approver != "system" || a.Action == "" || a.At.Before(now.Add(-dispatchApprovalSpan)) || a.At.After(now.Add(time.Minute)) {
			return reject(403, "APPROVAL_REQUIRED")
		}
	case "l2_approved":
		a := b.Approval
		// Approval cards stay valid for dispatchPlanTTL (4h), while a.At records when
		// the human actually clicked Approve (shortly before apply/replan). Keep a
		// 30m replay window for serial batch execution without blocking delayed reads.
		now := time.Now()
		if a.Channel != "feishu" || a.Approver == "" || a.Action == "" || a.At.Before(now.Add(-dispatchApprovalSpan)) || a.At.After(now.Add(time.Minute)) {
			return reject(403, "APPROVAL_REQUIRED")
		}
	default:
		return invalidDispatch()
	}
	if len(live.Blockers) > 0 || len(p.Blockers) > 0 || !live.Dry || !p.Dry {
		return reject(409, "PLAN_BLOCKED")
	}
	return nil
}
func lockDispatch(ctx context.Context, tx *sql.Tx, site string) (dispatchIdentity, error) {
	// Same lock order as the reservation: pointer first, groups in ascending order.
	var version int64
	if err := tx.QueryRowContext(ctx, `SELECT pointer_version FROM video_model_registry_pointer WHERE singleton FOR UPDATE`).Scan(&version); err != nil {
		return dispatchIdentity{}, err
	}
	if _, err := tx.ExecContext(ctx, `SELECT key FROM settings WHERE key IN ('dispatch_writes_enabled','dispatch_l1_enabled','dispatch_site_instance_id') ORDER BY key FOR SHARE`); err != nil {
		return dispatchIdentity{}, err
	}
	i, err := identity(ctx, tx)
	if err != nil {
		return i, err
	}
	if !i.Writes {
		return i, reject(403, "DISPATCH_WRITES_DISABLED")
	}
	if site != i.Site {
		return i, revisionConflict()
	}
	return i, nil
}
func activate(ctx context.Context, tx *sql.Tx, old, r *registrySnapshot, create bool) error {
	if create {
		raw, err := json.Marshal(r.payload)
		if err != nil {
			return err
		}
		creator := "dispatch"
		if p := adminaccess.FromContext(ctx); p != nil {
			creator = p.KeyID
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO video_model_registry_revisions(id,parent_id,payload,sha256,required_capability,created_by) VALUES($1,$2,$3::jsonb,$4,$5,$6)`, r.id, old.id, string(raw), ccHash(r.payload), r.payload.RequiredCapability, creator); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE video_model_registry_models SET status='delisted',updated_at=now() WHERE model_id NOT IN (SELECT m->>'id' FROM video_model_registry_revisions v,jsonb_array_elements(v.payload->'models') m WHERE v.id=$1)`, r.id); err != nil {
		return err
	}
	for _, m := range r.payload.Models {
		// cc_video_jobs.model references the public identity, not the private SKU owner.
		// Keep this FK projection out of the registry payload and user catalogue.
		if m.HybridTargetModel != "" {
			if _, err := tx.ExecContext(ctx, `INSERT INTO video_model_registry_models(model_id,family,protocol_adapter,origin,status,pricing_mode,spec_sha256) VALUES($1,$2,$3,$4,$5,'per_second',$6) ON CONFLICT(model_id) DO UPDATE SET status=excluded.status,spec_sha256=excluded.spec_sha256,updated_at=now()`, m.HybridTargetModel, m.Family, m.ProtocolAdapter, m.Origin, m.Status, m.SpecSHA256); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO video_model_registry_models(model_id,family,protocol_adapter,origin,status,pricing_mode,spec_sha256,replacement_model,delisted_at,plaza_notice_until)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(model_id) DO UPDATE SET family=excluded.family,protocol_adapter=excluded.protocol_adapter,origin=excluded.origin,status=excluded.status,pricing_mode=excluded.pricing_mode,spec_sha256=excluded.spec_sha256,
 replacement_model=excluded.replacement_model,delisted_at=excluded.delisted_at,plaza_notice_until=excluded.plaza_notice_until,updated_at=now()`, m.ID, m.Family, m.ProtocolAdapter, m.Origin, m.Status, m.PricingMode, m.SpecSHA256, m.ReplacementModel, m.DelistedAt, m.PlazaNoticeUntil); err != nil {
			return err
		}
	}
	result, err := tx.ExecContext(ctx, `UPDATE video_model_registry_pointer SET active_revision_id=$1,pointer_version=pointer_version+1,activated_at=now() WHERE singleton AND pointer_version=$2 AND active_revision_id=$3`, r.id, old.version, old.id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return revisionConflict()
	}
	// Materialize newly discovered models even if no group row was edited.
	_, err = tx.ExecContext(ctx, `INSERT INTO video_studio_price_directory(group_id,card) SELECT id,video_studio_directory_card(g) FROM groups g WHERE video_studio_directory_card(g) IS NOT NULL ON CONFLICT(group_id) DO UPDATE SET card=excluded.card,revision=DEFAULT WHERE video_studio_price_directory.card IS DISTINCT FROM excluded.card`)
	return err
}
func patchDispatchGroup(g dispatchGroup, m ccModelSpec, u dispatchUpdate) dispatchGroup {
	if m.HybridTargetModel != "" {
		return g
	}
	g.Allow.Models = slices.Clone(g.Allow.Models)
	switch u.Action {
	case "remove":
		g.Allow.Models = slices.DeleteFunc(g.Allow.Models, func(x string) bool { return x == m.ID })
	case "add":
		if !slices.Contains(g.Allow.Models, m.ID) {
			g.Allow.Models = append(g.Allow.Models, m.ID)
		}
	}
	if m.orderable() && u.CardRevision != nil && g.card(m.ID) != nil {
		c := *g.card(m.ID)
		c.ManagedBy = "dispatch"
		c.PricingRevision = g.Revision + 1
		g.Cards = replaceOrAppendModelPricingCard(g.Cards, m.ID, c)
	} else if m.orderable() && len(u.Tiers) > 0 {
		orig := g.card(m.ID)
		c := cloneOrInitModelCard(orig, PlatformOpenAI, m.ID, BillingModeVideo, PricingCurrencyCNY)
		c.ManagedBy = "dispatch"
		if orig != nil {
			c.ManagedBy = orig.ManagedBy
		}
		c.PricingRevision = g.Revision + 1
		c.BillingMode = BillingModeVideo
		c.Currency = PricingCurrencyCNY
		c.PerRequestPrice = nil
		c.Intervals = nil
		for _, key := range slices.Sorted(maps.Keys(u.Tiers)) {
			price := u.Tiers[key]
			c.Intervals = append(c.Intervals, PricingInterval{TierLabel: key, PerRequestPrice: &price, SortOrder: len(c.Intervals)})
		}
		g.Cards = replaceOrAppendModelPricingCard(g.Cards, m.ID, c)
	}
	g.Revision++
	return g
}
func writeDispatchGroup(ctx context.Context, tx *sql.Tx, g dispatchGroup, expected int64) error {
	cards, err := json.Marshal(g.Cards)
	if err != nil {
		return err
	}
	allow, err := json.Marshal(g.Allow)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `SELECT set_config('sub2.dispatch_write','on',true)`); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE groups SET model_pricing=$1::jsonb,models_list_config=$2::jsonb,pricing_revision=pricing_revision+1,updated_at=now() WHERE id=$3 AND pricing_revision=$4 AND deleted_at IS NULL`, string(cards), string(allow), g.ID, expected)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return revisionConflict()
	}
	return nil
}

func (d *DispatchRuntime) apply(ctx context.Context, op string, b dispatchApply) (any, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	i, err := lockDispatch(ctx, tx, b.Site)
	if err != nil {
		return nil, err
	}
	var raw []byte
	var digest string
	// A fresh lease may recover the exact same business write without changing its identity.
	intent := b
	intent.Holder, intent.Fence = "", 0
	hash := ccHash([]any{op, intent})
	key := "write:" + b.Key
	err = tx.QueryRowContext(ctx, `SELECT request_hash,response_json FROM dispatch_idempotency WHERE idempotency_key=$1 AND site_instance_id=$2 FOR UPDATE`, key, b.Site).Scan(&digest, &raw)
	if err == nil {
		var res dispatchResult
		if digest != hash || json.Unmarshal(raw, &res) != nil {
			return nil, revisionConflict()
		}
		if res.Status == publicationRolledBack || res.Status == publicationRollbackFailed {
			return nil, reject(409, res.Status)
		}
		// A replay can race the original post-commit verifier. Only legacy
		// records without a status can be recovered from the stored proof.
		if res.Status == publicationPending {
			return nil, reject(409, "VERIFY_PENDING")
		}
		if !res.Verified {
			ok, e := provePublication(ctx, tx, b.Site, key, res)
			if e != nil {
				return nil, e
			}
			if !ok {
				return nil, reject(409, "VERIFY_PENDING")
			}
			if err = b.checkLease(ctx, tx); err != nil {
				return nil, err
			}
			if err = savePublicationStatus(ctx, tx, b.Site, key, publicationVerified); err != nil {
				return nil, err
			}
			if err = tx.Commit(); err != nil {
				return nil, err
			}
			res.Status, res.Verified = publicationVerified, true
		}
		res.Idempotent = true
		return res, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if op == "rollback" {
		if b.Mode != "" && b.Mode != "compensate_publication" && b.Mode != "rollback_to_revision" {
			return nil, invalidDispatch()
		}
		if b.compensation() {
			if err = b.checkCompensation(ctx, tx, i); err != nil {
				return nil, err
			}
		}
	} else if b.compensation() {
		return nil, invalidDispatch()
	}
	old, err := readRegistry(ctx, tx, i.Revision, i.Version)
	if err != nil {
		return nil, err
	}
	res := dispatchResult{Applied: true, Previous: old.id, New: old.id, Version: i.Version, Groups: map[string]int64{}}
	var next *registrySnapshot
	var saved savedDispatchPlan
	var live dispatchPlan
	var llmBefore, llmAfter llmPublication
	var media *mediaPriceProof
	var reverted []string
	before, after := map[int64]dispatchGroup{}, map[int64]dispatchGroup{}
	domain := b.Domain + ":" + b.Execution
	if op == "rollback" {
		domain = "rollback"
		if b.Reason == "" || b.Video != nil || b.LLM != nil {
			return nil, invalidDispatch()
		}
		target := b.Target
		if target == "" {
			if err = tx.QueryRowContext(ctx, `SELECT COALESCE(parent_id,'') FROM video_model_registry_revisions WHERE id=$1`, old.id).Scan(&target); err != nil {
				return nil, err
			}
		}
		if target == "" || target == old.id {
			return nil, revisionConflict()
		}
		next, err = readRegistry(ctx, tx, target, i.Version+1)
		if err != nil {
			return nil, revisionConflict()
		}
		before, after, err = rollbackGroups(ctx, tx, old.id, target, b.compensation(), &reverted)
		if err != nil {
			return nil, err
		}
		online, err := processes(ctx, tx)
		if err != nil {
			return nil, err
		}
		if gate := gateFor(online, requiredRegistryCapability(next.payload)); !gate.OK {
			return nil, &DispatchError{409, "CAPABILITY_GATE_BLOCKED", gate}
		}
	} else {
		if err = tx.QueryRowContext(ctx, `SELECT response_json FROM dispatch_idempotency WHERE idempotency_key=$1 AND domain='plan' AND created_at>now()-interval '4 hours'`, b.PlanID).Scan(&raw); err != nil || json.Unmarshal(raw, &saved) != nil {
			return nil, reject(409, "PLAN_MISMATCH")
		}
		groups, err := dispatchPlanGroups(ctx, tx, saved.Proposal, true)
		if err != nil {
			return nil, err
		}
		live, next, err = d.publish.dispatchPlan(ctx, tx, i, old, saved.Proposal, groups)
		if err != nil {
			return nil, err
		}
		if err = checkApplyWithContext(b, i, saved, live, old, next, groups); err != nil {
			return nil, err
		}
		if b.Video != nil {
			m := next.models[b.Video.Model.ID]
			for _, u := range b.Video.Updates {
				g := groups[u.Group]
				before[g.ID] = g
				after[g.ID] = patchDispatchGroup(g, m, u)
				res.Groups[g.key(m.ID)] = g.Revision + 1
			}
		}
	}
	switch b.Domain {
	case "video.cc":
		if err = activate(ctx, tx, old, next, op == "apply"); err != nil {
			return nil, err
		}
		if op == "apply" {
			res.Publication = next.id
			if err = recordPublication(ctx, tx, next.id, b.Video, old.models[b.Video.Model.ID], next.models[b.Video.Model.ID], before, after); err != nil {
				return nil, err
			}
		}
		res.New = next.id
		res.Version = next.version
		// Wake listeners before changing the allowlist, and again after commit: a
		// listener that read through MVCC before commit must not miss the new pointer.
		d.broadcast(ctx, registryChanged)
		for _, g := range after {
			if op == "rollback" {
				res.Groups[strconv.FormatInt(g.ID, 10)] = g.Revision
			}
			if err = writeDispatchGroup(ctx, tx, g, before[g.ID].Revision); err != nil {
				return nil, err
			}
		}
	case "media.price":
		media, err = applyMediaPrice(ctx, tx, b.MediaPrice, live.mediaBefore, &res)
		if err != nil {
			return nil, err
		}
	default:
		llmBefore, err = readLLMPublication(ctx, tx, b.LLM, true)
		if err != nil {
			return nil, err
		}
		if err = writeLLM(ctx, tx, b.LLM); err != nil {
			return nil, err
		}
		llmAfter, err = readLLMPublication(ctx, tx, b.LLM, false)
		if err != nil {
			return nil, err
		}
		if !llmAfter.matches(b.LLM) {
			return nil, revisionConflict()
		}
	}
	res.Status = publicationPending
	proof := publicationProof{MediaPrice: media}
	if media == nil {
		proof = newPublicationProof(next, after, b.LLM, llmAfter)
	}
	proof.Reverted = reverted
	evidence, err := json.Marshal(proof)
	if err != nil {
		return nil, err
	}
	raw, _ = json.Marshal(res)
	if _, err = tx.ExecContext(ctx, `INSERT INTO dispatch_idempotency(idempotency_key,domain,request_hash,response_json,approval_ref,reason,site_instance_id,verification) VALUES($1,$2,$3,$4::jsonb,$5::jsonb,$6,$7,$8::jsonb)`, key, domain, hash, string(raw), approvalJSON(b.Approval), b.Reason, b.Site, string(evidence)); err != nil {
		return nil, err
	}
	if err = b.checkLease(ctx, tx); err != nil {
		return nil, err
	}
	if saved.Proposal.Action == "delist_model" && !delistEvidence(old, b.Video.Model.ID) {
		return nil, reject(409, "DELIST_EVIDENCE_STALE")
	}
	if archiveCleanup(saved.Proposal.Action) && !cleanupEvidence(old, next.models[b.Video.Model.ID], saved.Proposal.Action) {
		return nil, reject(409, "ARCHIVE_EVIDENCE_STALE")
	}
	if saved.Proposal.Action == "upsert_model" && b.Video != nil {
		id := b.Video.Model.ID
		if removed := removedTiers(old.models[id], next.models[id]); len(removed) > 0 {
			// Match Plan's evidence rule: unattended auto_unavailable requires strict
			// upstream absence, while human-approved L2 NV-loss archival allows tiers
			// whose live `all` SKUs all degraded to `nv`.
			allowNV := b.Execution == "l2_approved" && next.models[id].MaxReferenceVideos > 0 && slices.Contains(saved.Plan.Denials, "tier_shrink_nv_loss_requires_l2")
			if !tierShrinkEvidenceFor(old, id, removed, allowNV) {
				return nil, reject(409, "TIER_SHRINK_EVIDENCE_STALE")
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	verifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	if b.Domain == "video.cc" {
		d.broadcast(verifyCtx, registryChanged)
		for gid := range after {
			d.publish.invalidatePostCommitCaches(verifyCtx, gid, nil, "")
		}
		if err = d.verifyPublish(verifyCtx, saved.Proposal.Action, old, next, after, b.Video); err != nil {
			rollbackCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			defer stop()
			if err = d.compensate(rollbackCtx, old, next, before, after, b.Site, key); err != nil {
				if e := savePublicationStatus(rollbackCtx, d.db, b.Site, key, publicationRollbackFailed); e != nil {
					return nil, e
				}
				return nil, reject(500, "APPLY_ROLLBACK_FAILED")
			}
			return nil, reject(500, "APPLY_VERIFY_ROLLBACK")
		}
	} else if media != nil {
		media.invalidate(verifyCtx, d.publish)
		if ok, e := media.verify(verifyCtx, d.db, res, false); e != nil || !ok {
			rollbackCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			defer stop()
			if err = d.compensateMediaPrice(rollbackCtx, media, res, b.Site, key); err != nil {
				// Even a failed status CAS must not turn a committed, uncompensated
				// write into a pre-commit revision conflict.
				if e := savePublicationStatus(rollbackCtx, d.db, b.Site, key, publicationRollbackFailed); e != nil {
					return nil, errors.Join(reject(500, "APPLY_ROLLBACK_FAILED"), e)
				}
				return nil, reject(500, "APPLY_ROLLBACK_FAILED")
			}
			return nil, reject(500, "APPLY_VERIFY_ROLLBACK")
		}
	} else {
		actual, e := readLLMPublication(verifyCtx, d.db, b.LLM, false)
		if e != nil || ccHash(actual) != ccHash(llmAfter) {
			rollbackCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			defer stop()
			if d.compensateLLM(rollbackCtx, b.LLM, llmBefore, llmAfter, b.Site, key) != nil {
				if e := savePublicationStatus(rollbackCtx, d.db, b.Site, key, publicationRollbackFailed); e != nil {
					return nil, e
				}
				return nil, reject(500, "APPLY_ROLLBACK_FAILED")
			}
			return nil, reject(500, "APPLY_VERIFY_ROLLBACK")
		}
		d.reloadPricing(verifyCtx, true)
		d.broadcastPricing(verifyCtx)
		for _, g := range b.LLM.Groups {
			d.publish.invalidatePostCommitCaches(verifyCtx, g.Group, nil, "")
		}
	}
	res.Verified = true
	res.Status = publicationVerified
	err = savePublicationStatus(verifyCtx, d.db, b.Site, key, publicationVerified)
	return res, err
}
func (d *DispatchRuntime) verifyPublish(ctx context.Context, action string, old, r *registrySnapshot, expected map[int64]dispatchGroup, v *dispatchVideo) error {
	if err := d.refresh(ctx); err != nil {
		return err
	}
	if cur := currentRegistry(); cur.id != r.id || cur.version != r.version || ccHash(cur.payload) != ccHash(r.payload) {
		return revisionConflict()
	}
	var matches bool
	raw, err := json.Marshal(r.payload)
	if err != nil {
		return err
	}
	if err = d.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM video_model_registry_pointer p JOIN video_model_registry_revisions r ON r.id=p.active_revision_id WHERE p.singleton AND r.id=$1 AND p.pointer_version=$2 AND r.payload=$3::jsonb AND r.sha256=$4 AND r.required_capability=$5)`, r.id, r.version, string(raw), ccHash(r.payload), r.payload.RequiredCapability).Scan(&matches); err != nil {
		return err
	}
	if !matches {
		return revisionConflict()
	}
	if len(expected) == 0 {
		return nil
	}
	groups, err := dispatchGroups(ctx, d.db, false)
	if err != nil {
		return err
	}
	var accounts map[int64][]VideoStudioCatalogueAccount
	if action != "adopt_manual_card" && v != nil && r.models[v.Model.ID].orderable() {
		accounts, err = d.publish.dispatchAccounts(ctx, d.db, v.Updates)
		if err != nil {
			return err
		}
	}
	for id, want := range expected {
		g := groups[id]
		if g.Revision != want.Revision || ccHash(g.Allow) != ccHash(want.Allow) || ccHash(g.Cards) != ccHash(want.Cards) {
			return revisionConflict()
		}
		if v == nil {
			continue
		}
		m := r.models[v.Model.ID]
		if action == "adopt_manual_card" {
			// Ownership-only adoption: verify the readback card actually transitioned to
			// dispatch ownership with matching revision/billing mode/currency (exact price
			// intervals and hash are already bound by ccHash(g.Cards) == ccHash(want.Cards)),
			// without re-auditing the legacy broken tariff that adoption is meant to unblock.
			c := g.card(m.ID)
			if c == nil || c.ManagedBy != "dispatch" || c.PricingRevision != want.Revision || c.BillingMode != BillingModeVideo || c.Currency != PricingCurrencyCNY {
				return revisionConflict()
			}
			continue
		}
		if m.orderable() {
			if !dispatchRouteOK(ctx, old, r, m, g, dispatchUpdate{Group: id, Action: "keep"}, accounts[id]) {
				return revisionConflict()
			}
			p := dispatchPlan{Margin: dispatchMap{"primary_checks": []dispatchMap{}, "fallback_windows": []dispatchMap{}}}
			p.auditDispatchTariff(old, m, r.available(m.ID, false), dispatchTiers(g.card(m.ID), m), g.Factor)
			if len(p.Blockers) > 0 {
				return revisionConflict()
			}
		}
	}
	return nil
}
func (d *DispatchRuntime) compensate(ctx context.Context, old, next *registrySnapshot, before, after map[int64]dispatchGroup, site, key string) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var id string
	var version int64
	if err = tx.QueryRowContext(ctx, `SELECT active_revision_id,pointer_version FROM video_model_registry_pointer WHERE singleton FOR UPDATE`).Scan(&id, &version); err != nil {
		return err
	}
	if id != next.id || version != next.version {
		return revisionConflict()
	}
	if len(after) > 0 {
		groups, e := dispatchGroups(ctx, tx, true)
		if e != nil {
			return e
		}
		for gid, want := range after {
			if groupProof(groups[gid]) != groupProof(want) {
				return revisionConflict()
			}
		}
	}
	if err = activate(ctx, tx, next, old, false); err != nil {
		return err
	}
	for _, g := range before {
		if err = writeDispatchGroup(ctx, tx, g, g.Revision+1); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO dispatch_idempotency(idempotency_key,domain,request_hash,response_json) VALUES('compensate:'||$1::text,'rollback',$1,'{}')`, next.id+":"+strconv.FormatInt(next.version, 10)); err != nil {
		return err
	}
	if err = savePublicationStatus(ctx, tx, site, key, publicationRolledBack); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	d.broadcast(ctx, registryChanged)
	for gid := range before {
		d.publish.invalidatePostCommitCaches(ctx, gid, nil, "")
	}
	return d.refresh(ctx)
}
func writeLLM(ctx context.Context, tx *sql.Tx, l *dispatchLLM) error {
	entry, err := normalizeCustomModelPricingEntry(CustomModelPricingEntry{Model: l.Model, Currency: PricingCurrencyUSD, InputPrice: l.Input / 1e6, OutputPrice: l.Output / 1e6, Source: "dispatch"})
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(map[string]CustomModelPricingEntry{strings.ToLower(l.Model): entry})
	if _, err = tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=(COALESCE(NULLIF(settings.value,'')::jsonb,'{}'::jsonb) || excluded.value::jsonb)::text,updated_at=now()`, SettingKeyCustomModelPricingDefaults, string(raw)); err != nil {
		return err
	}
	for _, u := range l.Groups {
		margin, ok := profitMargin(l.Markup, u.Buffer)
		if !ok {
			return invalidDispatch()
		}
		result, err := tx.ExecContext(ctx, `UPDATE groups SET profit_min_margin=$1,profit_safety_buffer=$2,updated_at=now() WHERE id=$3 AND platform='openai' AND deleted_at IS NULL AND dispatch_managed AND profit_control_enabled`, margin, u.Buffer, u.Group)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n != 1 {
			return revisionConflict()
		}
	}
	return nil
}
