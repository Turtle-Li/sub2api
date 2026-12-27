package service

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/stretchr/testify/require"
)

func TestDispatchPolicyMembershipAndFamily(t *testing.T) {
	r := compiledSeed
	a := ccTestAccount()
	sku := r.skus[CCVideoModel][0].ID
	a.Credentials["model_mapping"] = map[string]any{"other": "other"}
	require.False(t, r.allowsSKU(a, CCVideoModel, sku))
	policy := map[string]any{"mode": "exact", "allowed_families": []string{"seedance"}, "allowed_adapters": []string{"cc_seedance_v1"}, "policy_revision": int64(3)}
	a.Credentials["cc_sku_policy"] = policy
	require.False(t, r.allowsSKU(a, CCVideoModel, sku))
	policy["mode"] = "registry_managed"
	require.True(t, r.allowsSKU(a, CCVideoModel, sku))
	require.False(t, r.allowsSKU(a, CCVideoModel, "cc-unknown"))
	require.False(t, r.allowsSKU(a, CCVideoKling45Model, r.skus[CCVideoKling45Model][0].ID))
	policy["denied_skus"] = []string{sku}
	require.False(t, r.allowsSKU(a, CCVideoModel, sku))
	delete(policy, "denied_skus")
	policy["allowed_adapters"] = []string{"cc_kling_v1"}
	require.False(t, r.allowsSKU(a, CCVideoModel, sku))
	delete(policy, "allowed_adapters")
	a.Credentials["base_url"] = "https://invalid.example"
	require.False(t, r.allowsSKU(a, CCVideoModel, sku))
	a.Credentials["base_url"] = CCVideoOrigin
	policy["mode"] = "unsupported"
	require.False(t, r.allowsSKU(a, CCVideoModel, sku))
}

func TestDispatchMandatoryCapabilitiesAndHistoricalSeed(t *testing.T) {
	for _, change := range []func(*ccModelSpec){func(m *ccModelSpec) { m.SupportsFrames = false }, func(m *ccModelSpec) { m.SupportsMedia = false }, func(m *ccModelSpec) { m.FrameRefExclusive = false }, func(m *ccModelSpec) { m.SupportsCombinedFramesAndReferences = true }} {
		m := compiledSeed.models[CCVideoModel]
		change(&m)
		require.Error(t, validateCCSpec(m))
	}
	p := seedRegistry()
	p.RequiredCapability = 1
	require.Equal(t, 2, requiredRegistryCapability(p))
	require.False(t, gateFor([]dispatchProcess{{ID: "gateway", Capability: 2}, {ID: "worker", Capability: 1}}, requiredRegistryCapability(p)).OK)
	for j := range p.Models {
		if p.Models[j].ID == CCVideoModel {
			p.Models[j].Resolutions = []string{"480p", "720p", "1080p"}
		}
	}
	_, err := compileRegistry("invalid", 1, p)
	require.Error(t, err)
	p.SKUs = slices.DeleteFunc(p.SKUs, func(s ccSKU) bool { return s.Resolution == "4k" })
	require.Equal(t, 1, requiredRegistryCapability(p))
	p.Models[0].Label = "original seed label"
	old, err := compileRegistry(seedRevision, 1, p)
	require.NoError(t, err)
	old.payload.Models[0].SpecSHA256 = ccHash("previous binary digest")
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	raw, err := json.Marshal(old.payload)
	require.NoError(t, err)
	mock.ExpectQuery("SELECT payload,sha256").WithArgs(seedRevision).WillReturnRows(sqlmock.NewRows([]string{"payload", "sha", "cap"}).AddRow(raw, ccHash(old.payload), 1))
	got, err := readRegistry(t.Context(), db, seedRevision, 19)
	require.NoError(t, err)
	require.Equal(t, old.payload, got.payload)
	require.Equal(t, old.payload.Models[0], got.models[old.payload.Models[0].ID])
	require.EqualValues(t, 19, got.version)
	require.NoError(t, mock.ExpectationsWereMet())
	p.Models[0].Status = "delisted"
	require.Equal(t, 2, requiredRegistryCapability(p))
}

func TestDispatchManualAdoptionAndCooldown(t *testing.T) {
	m := compiledSeed.models[CCVideoModel]
	k, _ := ccTestCard(m.ID)
	g := dispatchGroup{ID: k.Group.ID, Allow: k.Group.ModelAllowlist, Cards: k.Group.ModelPricing, Revision: 12}
	g.Cards[0].ManagedBy = "manual"
	g.Cards[0].PricingRevision = 9
	c := g.card(m.ID)
	u := dispatchUpdate{Group: g.ID, Action: "keep", Expected: 12, Owner: "dispatch", Tiers: tiersOf(c)}
	for _, action := range []string{"upsert_model", "update_price"} {
		var p dispatchPlan
		p.checkCard(action, u, c, m, m)
		require.Contains(t, p.Blockers, "MANUAL_OWNED_CARD")
		p.Site = "site"
		p.Expires = time.Now().Add(time.Minute)
		p.Gate.OK = true
		err := checkApply(dispatchApply{Execution: "l2_approved"}, dispatchIdentity{Site: p.Site}, savedDispatchPlan{Plan: p}, p)
		require.EqualError(t, err, "MANUAL_OWNED_CARD")
	}
	u.Tiers = nil
	var invalid dispatchPlan
	invalid.checkCard("adopt_manual_card", u, c, m, m)
	require.Contains(t, invalid.Blockers, "MANUAL_CARD_MISMATCH")
	u.CardHash, u.CardRevision = ccHash(c), &c.PricingRevision
	var p dispatchPlan
	p.checkCard("adopt_manual_card", u, c, m, m)
	require.Empty(t, p.Blockers)
	adopted := patchDispatchGroup(g, m, u)
	require.Equal(t, "dispatch", adopted.card(m.ID).ManagedBy)
	require.Equal(t, "manual", g.card(m.ID).ManagedBy)
	require.Equal(t, c.Intervals, adopted.card(m.ID).Intervals)
	m.Status = "delisted"
	removed := patchDispatchGroup(g, m, dispatchUpdate{Action: "remove"})
	require.Equal(t, g.Cards, removed.Cards)
	require.Empty(t, removed.Allow.Models)
	for _, tc := range []struct {
		recent, cut, decrease bool
		want                  string
	}{{true, false, false, "price_change_cooldown"}, {true, false, true, "price_change_cooldown"}, {false, true, true, "price_decrease_cooldown"}, {false, true, false, ""}} {
		var check dispatchPlan
		check.checkCooldown(tc.recent, tc.cut, tc.decrease)
		if tc.want == "" {
			require.Empty(t, check.Blockers)
		} else {
			require.Contains(t, check.Blockers, tc.want)
		}
	}
}

func TestDispatchProcurementAndDelistingEvidence(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	k, a := ccTestCard(CCVideoModel)
	blockedPlan := CCVideoPlan{UpstreamModel: "cc-sd2.5-720", Resolution: "720p", Ratio: "16:9", Seconds: 5, FinalAmount: 1.4, SpecSHA256: compiledSeed.models[CCVideoModel].SpecSHA256}
	require.False(t, compiledSeed.canSendCC(ccTestAccount(), CCVideoModel, blockedPlan))
	plan := CCVideoPlan{UpstreamModel: "cc-sd2.5-720", Resolution: "720p", Ratio: "16:9", Seconds: 5, FinalAmount: 1.45, SpecSHA256: compiledSeed.models[CCVideoModel].SpecSHA256}
	require.True(t, compiledSeed.canSendCC(ccTestAccount(), CCVideoModel, plan))
	for _, snap := range []*ccCatalogSnapshot{nil, {SyncedAt: time.Now().Add(-ccCatalogTTL), ActiveSKUs: compiledSeed.skus}} {
		ccVideoCatalog.Lock()
		ccVideoCatalog.snapshot = snap
		ccVideoCatalog.Unlock()
		require.False(t, CCVideoCatalogReady(""))
		require.False(t, compiledSeed.canSendCC(ccTestAccount(), CCVideoModel, plan))
		require.False(t, delistEvidence(compiledSeed, CCVideoModel))
		_, _, ok := ResolveCCVideoQuote(k, CCVideoModel, "1280x720", 5, false, 1, a)
		require.False(t, ok)
	}
	cost, material, ok := NormalizeCCOffer(.2000004, 1.6, []string{"default"}, "仅支持 0 视频")
	require.True(t, ok)
	require.Equal(t, .320001, cost)
	require.Equal(t, "nv", material)
	_, _, ok = NormalizeCCOffer(.2, 1.6, []string{"other"}, "")
	require.False(t, ok)
	const body = `{"success":true,"data":[{"model_name":"cc-sd2.5-720","model_price":0.22,"enable_groups":["default"]},{"model_name":"cc-sd2.5-720","model_price":0.24,"enable_groups":["default"]},{"model_name":"cc-kling-4.5-480","model_price":0.16,"enable_groups":["default"]}]}`
	setCCVideoCatalogSnapshotForTest(t, body)
	snap, _ := currentCCVideoCatalog()
	require.Equal(t, "conflicting", snap.state("cc-sd2.5-720"))
	require.False(t, compiledSeed.canSendCC(ccTestAccount(), CCVideoModel, plan))
	require.Empty(t, ccActiveSKUs(CCVideoModel))
	require.NotEmpty(t, ccActiveSKUs(CCVideoKling45Model))
	require.False(t, delistEvidence(compiledSeed, CCVideoModel))
	setCCVideoCatalogSnapshotForTest(t, strings.ReplaceAll(body, "0.24", "0.22"))
	require.Len(t, ccActiveSKUs(CCVideoModel), 1)
	require.False(t, delistEvidence(compiledSeed, CCVideoModel))
	setCCVideoCatalogSnapshotForTest(t, strings.ReplaceAll(body, "cc-sd2.5-720", "other"))
	require.True(t, delistEvidence(compiledSeed, CCVideoModel))
	require.False(t, compiledSeed.canSendCC(ccTestAccount(), CCVideoModel, plan))
	p := dispatchPlan{Site: "site", Expires: time.Now().Add(time.Minute), Gate: dispatchGate{OK: true}, Dry: true}
	live := p
	live.block("DELIST_EVIDENCE_STALE")
	require.EqualError(t, checkApply(dispatchApply{Execution: "l2_approved"}, dispatchIdentity{Site: p.Site}, savedDispatchPlan{Plan: p}, live), "DELIST_EVIDENCE_STALE")
}

func TestDispatchRestoreOriginalScope(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	model := compiledSeed.models[CCVideoModel]
	removed, err := candidateRegistry(compiledSeed, dispatchProposal{Action: "delist_model", Video: &dispatchVideo{Model: model, ReplacementModel: CCVideoFlashModel}})
	require.NoError(t, err)
	restored, err := candidateRegistry(removed, dispatchProposal{Action: "restore_model", Video: &dispatchVideo{Model: model}})
	require.NoError(t, err)
	require.Equal(t, model, restored.models[model.ID])
	k, _ := ccTestCard(model.ID)
	g := dispatchGroup{ID: k.Group.ID, Managed: true, Allow: k.Group.ModelAllowlist, Cards: k.Group.ModelPricing}
	g.Cards[0].ManagedBy = "manual"
	prior, err := json.Marshal(map[int64]dispatchGroup{g.ID: g})
	require.NoError(t, err)
	current := patchDispatchGroup(g, removed.models[model.ID], dispatchUpdate{Action: "remove"})
	for _, id := range []int64{g.ID, g.ID + 1} {
		mock.ExpectQuery("WITH RECURSIVE lineage").WillReturnRows(sqlmock.NewRows([]string{"status", "prior_groups"}).AddRow(model.Status, prior))
		u := dispatchUpdate{Group: id, Action: "add"}
		var p dispatchPlan
		require.NoError(t, p.validateRestore(t.Context(), db, removed, model, []dispatchUpdate{u}, map[int64]dispatchGroup{id: current}))
		if id == g.ID {
			require.Empty(t, p.Blockers)
			got := patchDispatchGroup(current, model, u)
			require.Equal(t, g.Allow, got.Allow)
			require.Equal(t, g.Cards, got.Cards)
		} else {
			require.Contains(t, p.Blockers, "RESTORE_SCOPE_MISMATCH")
		}
	}
	require.NoError(t, mock.ExpectationsWereMet())
}

func expectDispatchIdentity(mock sqlmock.Sqlmock, revision string, version int64) {
	mock.ExpectQuery("SELECT .*dispatch_site_instance_id").WillReturnRows(sqlmock.NewRows([]string{"site", "writes", "l1", "revision", "version"}).AddRow("site", true, true, revision, version))
}

func TestDispatchReplayCannotFinishActiveVerification(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	d := NewWorkerDispatchRuntime(db, nil)
	b := dispatchApply{Site: "site", Key: "test"}
	raw, err := json.Marshal(dispatchResult{Applied: true, Status: publicationPending, New: seedRevision, Version: 2})
	require.NoError(t, err)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT pointer_version").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(2))
	mock.ExpectExec("SELECT key FROM settings").WillReturnResult(sqlmock.NewResult(0, 1))
	expectDispatchIdentity(mock, seedRevision, 2)
	mock.ExpectQuery("SELECT request_hash,response_json").WithArgs("write:test", "site").WillReturnRows(
		sqlmock.NewRows([]string{"hash", "receipt"}).AddRow(ccHash([]any{"apply", b}), raw))
	mock.ExpectRollback()
	_, err = d.apply(t.Context(), "apply", b)
	require.EqualError(t, err, "VERIFY_PENDING")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDispatchPublicationQueries(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	d := NewWorkerDispatchRuntime(db, nil)
	for _, status := range []string{"NOT_FOUND", publicationVerified, publicationRolledBack, publicationRollbackFailed, publicationPending, "recover", "legacy-pending"} {
		expectDispatchIdentity(mock, seedRevision, 2)
		mock.ExpectBegin()
		rows := sqlmock.NewRows([]string{"response", "updated"})
		state := status
		if status == "recover" || status == "legacy-pending" {
			state = ""
		}
		if status != "NOT_FOUND" {
			raw, _ := json.Marshal(dispatchResult{Applied: true, Status: state, Verified: state == publicationVerified, New: seedRevision, Version: 2})
			rows.AddRow(raw, time.Now())
		}
		mock.ExpectQuery("SELECT response_json,COALESCE").WithArgs("site", "write:test").WillReturnRows(rows)
		if state == "" {
			proof, _ := json.Marshal(newPublicationProof(compiledSeed, nil, nil, llmPublication{}))
			mock.ExpectQuery("SELECT verification,domain").WillReturnRows(sqlmock.NewRows([]string{"proof", "domain"}).AddRow(proof, "video.cc:l2_approved"))
			if status == "recover" {
				expectDispatchIdentity(mock, seedRevision, 2)
				raw, _ := json.Marshal(compiledSeed.payload)
				mock.ExpectQuery("SELECT payload,sha256").WillReturnRows(sqlmock.NewRows([]string{"payload", "sha", "cap"}).AddRow(raw, ccHash(compiledSeed.payload), compiledSeed.payload.RequiredCapability))
				status = publicationVerified
			} else {
				expectDispatchIdentity(mock, seedRevision, 3)
				status = publicationPending
			}
		}
		mock.ExpectRollback()
		got, e := d.Execute(t.Context(), "publications", url.Values{"idempotency_key": {"test"}}, nil)
		require.NoError(t, e)
		result, ok := got.(dispatchResult)
		require.True(t, ok)
		require.Equal(t, status, result.Status)
		require.Equal(t, status == publicationVerified, result.Verified)
	}
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDispatchCompensationAndLeaseCAS(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	mock.ExpectBegin()
	tx, err := db.Begin()
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	ctx := t.Context()
	i := dispatchIdentity{Site: "site", Revision: "r", Version: 5}
	b := dispatchApply{Target: "parent", ExpectedCurrent: "r", ExpectedPointer: 5, SourcePublication: "r", Holder: "A", Fence: 3}
	require.True(t, b.compensation())
	require.EqualError(t, b.checkCompensation(ctx, tx, dispatchIdentity{Revision: "r", Version: 7}), "REVISION_CONFLICT")
	for _, match := range []bool{false, true} {
		mock.ExpectQuery("SELECT EXISTS.*dispatch_idempotency").WithArgs("site", "r", "parent", "5").WillReturnRows(sqlmock.NewRows([]string{"matches"}).AddRow(match))
		require.Equal(t, match, b.checkCompensation(ctx, tx, i) == nil)
	}
	g := dispatchGroup{ID: 8, Revision: 6}
	data, _ := json.Marshal(map[int64]dispatchGroup{8: g})
	mock.ExpectQuery("SELECT g.id,g.name.*FOR UPDATE").WillReturnRows(sqlmock.NewRows(strings.Fields("id name managed canary revision rate independent video factor allow cards video_model_prices updated")).AddRow(8, "group", true, false, 7, 1, false, 1, 1, `{}`, `null`, `{}`, time.Now()))
	mock.ExpectQuery("SELECT COALESCE.*dispatch_publications").WillReturnRows(sqlmock.NewRows([]string{"parent", "prior", "result"}).AddRow("parent", data, data))
	var reverted []string
	_, _, err = rollbackGroups(ctx, tx, "r", "parent", true, &reverted)
	require.EqualError(t, err, "REVISION_CONFLICT")
	for _, tc := range []struct {
		holder    string
		token     int
		valid, ok bool
	}{{"A", 4, true, false}, {"B", 3, true, false}, {"A", 3, false, false}, {"A", 3, true, true}} {
		mock.ExpectExec("LOCK TABLE dispatch_leases").WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectQuery("SELECT holder_id,fencing_token").WillReturnRows(sqlmock.NewRows([]string{"holder", "token", "valid"}).AddRow(tc.holder, tc.token, tc.valid))
		err = b.checkLease(ctx, tx)
		if tc.ok {
			require.NoError(t, err)
		} else {
			require.EqualError(t, err, "STALE_FENCING_TOKEN")
		}
	}
	mock.ExpectRollback()
	require.NoError(t, tx.Rollback())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDispatchLLMApplyWire(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	d := NewWorkerDispatchRuntime(db, nil)
	ctx := adminaccess.WithPrincipal(t.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{GlobalPermissions: []string{"dispatch.apply.llm_observe"}}})
	l := &dispatchLLM{Model: "Org/Model:V2", Input: 2, Output: 3, Markup: .8}
	p := dispatchPlan{Margin: dispatchMap{}}
	p.checkLLM(dispatchProposal{Action: "update_llm_default_price", LLM: l})
	require.Empty(t, p.Blockers)
	require.Contains(t, p.Denials, "llm_requires_l2")
	for _, mode := range []string{"l1", "l2_approved"} {
		expectDispatchIdentity(mock, "r", 2)
		b := dispatchApply{Key: "llm", Site: "site", Domain: "llm", Execution: mode, LLM: l, Approval: dispatchApproval{Channel: "feishu", Approver: "admin", Action: "approve", At: time.Now().UTC()}}
		if mode == "l2_approved" {
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT pointer_version .*FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"v"}).AddRow(2))
			mock.ExpectExec("SELECT key FROM settings").WillReturnResult(sqlmock.NewResult(0, 0))
			expectDispatchIdentity(mock, "r", 2)
			mock.ExpectQuery("SELECT request_hash,response_json").WillReturnRows(sqlmock.NewRows([]string{"hash", "response"}).AddRow(ccHash([]any{"apply", b}), `{"applied":true,"readback_verified":true}`))
			mock.ExpectRollback()
		}
		body, _ := json.Marshal(b)
		got, e := d.Execute(ctx, "apply", nil, body)
		if mode == "l1" {
			require.EqualError(t, e, "FORBIDDEN")
		} else {
			require.NoError(t, e)
			result, ok := got.(dispatchResult)
			require.True(t, ok)
			require.True(t, result.Idempotent)
		}
	}
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDispatchLLMApprovedWriteAndReadback(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	d := NewDispatchRuntime(db, nil, nil, &MediaPublishService{})
	ctx := adminaccess.WithPrincipal(t.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{GlobalPermissions: []string{"dispatch.apply.llm_observe"}}})
	l := &dispatchLLM{Model: "Org/Model:V2", Input: 2, Output: 3, Markup: .8}
	proposal := dispatchProposal{Site: "site", Domain: "llm", Proposal: "proposal", Action: "update_llm_default_price", Requested: "l2", Required: 1, LLM: l}
	rev := dispatchRevisions{ID: seedRevision, Version: 2, Groups: map[string]int64{}}
	plan := dispatchPlan{Site: "site", ID: "plan", Hash: "hash", Revisions: rev, Dry: true, Expires: time.Now().Add(15 * time.Minute)}
	saved, err := json.Marshal(savedDispatchPlan{Proposal: proposal, Plan: plan})
	require.NoError(t, err)
	b := dispatchApply{Key: "llm", Site: "site", Domain: "llm", Proposal: proposal.Proposal, Execution: "l2_approved", Expected: rev, PlanID: plan.ID, PlanHash: plan.Hash, LLM: l, Approval: dispatchApproval{Channel: "feishu", Approver: "admin", Action: "approve", At: time.Now().UTC()}, Holder: "leader", Fence: 7}
	body, err := json.Marshal(b)
	require.NoError(t, err)
	expectDispatchIdentity(mock, seedRevision, 2)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT pointer_version .*FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"v"}).AddRow(2))
	mock.ExpectExec("SELECT key FROM settings").WillReturnResult(sqlmock.NewResult(0, 0))
	expectDispatchIdentity(mock, seedRevision, 2)
	mock.ExpectQuery("SELECT request_hash,response_json").WillReturnRows(sqlmock.NewRows([]string{"hash", "response"}))
	seed, err := json.Marshal(compiledSeed.payload)
	require.NoError(t, err)
	mock.ExpectQuery("SELECT payload,sha256").WithArgs(seedRevision).WillReturnRows(sqlmock.NewRows([]string{"payload", "hash", "cap"}).AddRow(seed, ccHash(compiledSeed.payload), compiledSeed.payload.RequiredCapability))
	mock.ExpectQuery("SELECT response_json FROM dispatch_idempotency").WithArgs("plan").WillReturnRows(sqlmock.NewRows([]string{"plan"}).AddRow(saved))
	mock.ExpectQuery("SELECT g.id,g.name.*FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery("SELECT process_id,slot").WillReturnRows(sqlmock.NewRows([]string{"id", "slot", "version", "capability", "last"}).AddRow("worker", "worker", "v2", RegistryCapability, time.Now()))
	read := func(value any) {
		mock.ExpectQuery("SELECT NULLIF.*FROM settings").WithArgs(SettingKeyCustomModelPricingDefaults, "org/model:v2").WillReturnRows(sqlmock.NewRows([]string{"entry"}).AddRow(value))
	}
	const price = `{"model":"Org/Model:V2","currency":"USD","input_price":0.000002,"output_price":0.000003}`
	read(nil)
	mock.ExpectExec("INSERT INTO settings").WillReturnResult(sqlmock.NewResult(0, 1))
	read(price)
	mock.ExpectExec("INSERT INTO dispatch_idempotency").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("LOCK TABLE dispatch_leases").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT holder_id,fencing_token").WillReturnRows(sqlmock.NewRows([]string{"holder", "token", "valid"}).AddRow("leader", 7, true))
	mock.ExpectCommit()
	read(price)
	mock.ExpectQuery("WITH done AS").WithArgs("site", "write:llm", publicationVerified).WillReturnRows(sqlmock.NewRows([]string{"done"}).AddRow(true))
	got, err := d.Execute(ctx, "apply", nil, body)
	require.NoError(t, err)
	result, ok := got.(dispatchResult)
	require.True(t, ok && result.Verified && !result.Idempotent)
	require.NoError(t, mock.ExpectationsWereMet())
}
