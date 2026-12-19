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
	Key       string            `json:"idempotency_key"`
	Site      string            `json:"site_instance_id"`
	Domain    string            `json:"domain"`
	Proposal  string            `json:"proposal_id"`
	PlanID    string            `json:"plan_id"`
	PlanHash  string            `json:"plan_hash"`
	Execution string            `json:"execution_mode"`
	Mode      string            `json:"mode"`
	Approval  dispatchApproval  `json:"approval_ref"`
	Expected  dispatchRevisions `json:"expected_revisions"`
	Video     *dispatchVideo    `json:"video_payload"`
	LLM       *dispatchLLM      `json:"llm_payload"`
	Target    string            `json:"target_registry_revision_id"`
	Reason    string            `json:"reason"`
	Force     bool              `json:"force_override_manual"`
}
type dispatchResult struct {
	Applied    bool             `json:"applied"`
	Idempotent bool             `json:"idempotent"`
	New        string           `json:"new_registry_revision_id"`
	Previous   string           `json:"previous_registry_revision_id"`
	Version    int64            `json:"new_pointer_version"`
	Groups     map[string]int64 `json:"new_group_pricing_revisions"`
	Verified   bool             `json:"readback_verified"`
}

func approvalJSON(a dispatchApproval) string { raw, _ := json.Marshal(a); return string(raw) }

func checkApply(b dispatchApply, i dispatchIdentity, stored savedDispatchPlan, live dispatchPlan) error {
	p, req := stored.Plan, stored.Proposal
	if p.ID != b.PlanID || p.Hash != b.PlanHash || p.Site != i.Site || req.Proposal != b.Proposal || req.Domain != b.Domain || ccHash(b.Video) != ccHash(req.Video) || ccHash(b.LLM) != ccHash(req.LLM) || !time.Now().Before(p.Expires) {
		return reject(409, "PLAN_MISMATCH")
	}
	if !live.Gate.OK {
		return &DispatchError{409, "CAPABILITY_GATE_BLOCKED", live.Gate}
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
	case "l2_approved":
		a := b.Approval
		if a.Channel != "feishu" || a.Approver == "" || a.Action == "" || a.At.Before(p.Expires.Add(-15*time.Minute-time.Second)) || a.At.After(time.Now().Add(time.Minute)) {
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
	g.Allow.Models = slices.Clone(g.Allow.Models)
	switch u.Action {
	case "remove":
		g.Allow.Models = slices.DeleteFunc(g.Allow.Models, func(x string) bool { return x == m.ID })
	case "add":
		if !slices.Contains(g.Allow.Models, m.ID) {
			g.Allow.Models = append(g.Allow.Models, m.ID)
		}
	}
	if m.orderable() && len(u.Tiers) > 0 {
		c := cloneOrInitModelCard(g.card(m.ID), PlatformOpenAI, m.ID, BillingModeVideo, PricingCurrencyCNY)
		c.ManagedBy = "dispatch"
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
	hash := ccHash([]any{op, b})
	key := "write:" + b.Key
	err = tx.QueryRowContext(ctx, `SELECT request_hash,response_json FROM dispatch_idempotency WHERE idempotency_key=$1`, key).Scan(&digest, &raw)
	if err == nil {
		var res dispatchResult
		if digest != hash || json.Unmarshal(raw, &res) != nil {
			return nil, revisionConflict()
		}
		if !res.Verified {
			return nil, reject(409, "VERIFY_PENDING")
		}
		res.Idempotent = true
		return res, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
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
		before, after, err = rollbackGroups(ctx, tx, old.id, target)
		if err != nil {
			return nil, err
		}
		online, err := processes(ctx, tx)
		if err != nil {
			return nil, err
		}
		if gate := gateFor(online, next.payload.RequiredCapability); !gate.OK {
			return nil, &DispatchError{409, "CAPABILITY_GATE_BLOCKED", gate}
		}
	} else {
		if err = tx.QueryRowContext(ctx, `SELECT response_json FROM dispatch_idempotency WHERE idempotency_key=$1 AND domain='plan' AND created_at>now()-interval '15 minutes'`, b.PlanID).Scan(&raw); err != nil || json.Unmarshal(raw, &saved) != nil {
			return nil, reject(409, "PLAN_MISMATCH")
		}
		groups, err := dispatchGroups(ctx, tx, true)
		if err != nil {
			return nil, err
		}
		live, next, err = d.publish.dispatchPlan(ctx, tx, i, old, saved.Proposal, groups)
		if err != nil {
			return nil, err
		}
		if err = checkApply(b, i, saved, live); err != nil {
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
	if b.Domain == "video.cc" {
		if err = activate(ctx, tx, old, next, op == "apply"); err != nil {
			return nil, err
		}
		if op == "apply" {
			if err = recordPublication(ctx, tx, next.id, b.Video, before, after); err != nil {
				return nil, err
			}
		}
		res.New = next.id
		res.Version = next.version
		// Wake listeners before changing the allowlist, and again after commit: a
		// listener that read through MVCC before commit must not miss the new pointer.
		d.broadcast(ctx, registryChanged)
		for _, g := range after {
			if err = writeDispatchGroup(ctx, tx, g, before[g.ID].Revision); err != nil {
				return nil, err
			}
		}
	} else {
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
	raw, _ = json.Marshal(res)
	if _, err = tx.ExecContext(ctx, `INSERT INTO dispatch_idempotency(idempotency_key,domain,request_hash,response_json,approval_ref,reason) VALUES($1,$2,$3,$4::jsonb,$5::jsonb,$6)`, key, domain, hash, string(raw), approvalJSON(b.Approval), b.Reason); err != nil {
		return nil, err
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
		if err = d.verifyPublish(verifyCtx, next, after, b.Video); err != nil {
			rollbackCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			defer stop()
			if err = d.compensate(rollbackCtx, old, next, before); err != nil {
				return nil, reject(500, "APPLY_ROLLBACK_FAILED")
			}
			return nil, reject(500, "APPLY_VERIFY_ROLLBACK")
		}
	} else {
		actual, e := readLLMPublication(verifyCtx, d.db, b.LLM, false)
		if e != nil || ccHash(actual) != ccHash(llmAfter) {
			rollbackCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			defer stop()
			if d.compensateLLM(rollbackCtx, b.LLM, llmBefore, llmAfter) != nil {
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
	raw, _ = json.Marshal(res)
	_, err = d.db.ExecContext(verifyCtx, `UPDATE dispatch_idempotency SET response_json=$2::jsonb WHERE idempotency_key=$1`, key, string(raw))
	return res, err
}
func (d *DispatchRuntime) verifyPublish(ctx context.Context, r *registrySnapshot, expected map[int64]dispatchGroup, v *dispatchVideo) error {
	if err := d.refresh(ctx); err != nil {
		return err
	}
	if cur := currentRegistry(); cur.id != r.id || cur.version != r.version {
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
	if v != nil && r.models[v.Model.ID].orderable() {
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
		if m.orderable() {
			if !dispatchRouteOK(ctx, r, m, g, dispatchUpdate{Group: id, Action: "keep"}, accounts[id]) {
				return revisionConflict()
			}
			p := dispatchPlan{Margin: dispatchMap{"primary_checks": []dispatchMap{}, "fallback_windows": []dispatchMap{}}}
			p.auditDispatchTariff(m, r.available(m.ID, false), tiersOf(g.card(m.ID)), g.Factor)
			if len(p.Blockers) > 0 {
				return revisionConflict()
			}
		}
	}
	return nil
}
func (d *DispatchRuntime) compensate(ctx context.Context, old, next *registrySnapshot, before map[int64]dispatchGroup) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var id string
	if err = tx.QueryRowContext(ctx, `SELECT active_revision_id FROM video_model_registry_pointer WHERE singleton FOR UPDATE`).Scan(&id); err != nil {
		return err
	}
	if id != next.id {
		return revisionConflict()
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
