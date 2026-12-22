package service

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestDispatchLeaseBounds(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	d := &DispatchRuntime{db: db}
	for _, ttl := range []int{0, 1, 30, 180, 600, 601} {
		valid := ttl >= 1 && ttl <= 600
		if valid {
			mock.ExpectQuery("INSERT INTO dispatch_leases").WithArgs("dispatch_leader", "holder", ttl).WillReturnRows(sqlmock.NewRows([]string{"holder", "expires", "token"}).AddRow("holder", time.Now().Add(time.Duration(ttl)*time.Second), 1))
		}
		_, err = d.lease(t.Context(), []byte(fmt.Sprintf(`{"lease_key":"dispatch_leader","holder_id":"holder","ttl_seconds":%d}`, ttl)))
		require.Equal(t, valid, err == nil, "ttl=%d: %v", ttl, err)
	}
	require.NoError(t, mock.ExpectationsWereMet())
}

func expectLegacyLease(mock sqlmock.Sqlmock) {
	mock.ExpectExec("LOCK TABLE dispatch_leases").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT holder_id,fencing_token").WillReturnRows(sqlmock.NewRows([]string{"holder", "token", "valid"}))
}
func expectPublicationStatus(mock sqlmock.Sqlmock, status string) {
	mock.ExpectQuery("WITH done AS").WithArgs("site", sqlmock.AnyArg(), status).WillReturnRows(sqlmock.NewRows([]string{"done"}).AddRow(true))
}

type tierPolicyAccounts struct{ AccountRepository }

func TestDispatchTierGuardBoundaries(t *testing.T) {
	for _, id := range []string{CCVideo20Model, CCVideoKling45RefModel} {
		old, g, req := tierPolicyFixture(t, id)
		m := req.Video.Model
		prev := old.models[id]
		card := &g.Cards[0]
		u := req.Video.Updates[0]
		if id == CCVideoKling45RefModel {
			u.Tiers = dispatchTiers(card, prev) // explicit manual-card writes remain protected
		}
		for _, owner := range []string{"", "manual"} {
			card.ManagedBy = owner
			var allowed dispatchPlan
			allowed.checkCard("upsert_model", u, card, prev, m)
			require.Empty(t, allowed.Blockers)
			require.Contains(t, allowed.Denials, "manual_card_tier_change_requires_l2")
			require.Equal(t, owner, patchDispatchGroup(g, m, u).card(id).ManagedBy)
			for k, v := range u.Tiers {
				if _, ok := dispatchTiers(card, prev)[k]; !ok {
					continue
				}
				var denied dispatchPlan
				u.Tiers[k] = v + .000001
				denied.checkCard("upsert_model", u, card, prev, m)
				require.Contains(t, denied.Blockers, "MANUAL_OWNED_CARD")
				u.Tiers[k] = v
			}
			until := time.Now().Add(time.Hour)
			card.LockedUntil = &until
			var locked dispatchPlan
			locked.checkCard("upsert_model", u, card, prev, m)
			require.Contains(t, locked.Blockers, "MANUAL_OWNED_CARD")
			card.LockedUntil = nil
		}
		for _, mutate := range []func(*ccModelSpec){func(m *ccModelSpec) { m.Resolutions = nil }, func(m *ccModelSpec) { m.MaxPromptChars-- }, func(m *ccModelSpec) { m.ProtocolAdapter = "cc_invalid" }, func(m *ccModelSpec) { m.Resolutions = []string{"480p", "4k"}; m.MaxSeconds++ }} {
			req.Video.Model = m
			mutate(&req.Video.Model)
			_, err := candidateRegistry(old, req)
			require.Error(t, err)
		}
	}
}

func TestDispatchTierLossEvidence(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	id := CCVideoKling45RefModel
	old, _, req := tierPolicyFixture(t, id)
	removed := removedTiers(old.models[id], req.Video.Model)
	x := old.skus[id][1]
	for _, source := range []string{"gone", "active", "pending", "known", "discovered", "conflict", "expired", "empty"} {
		s := &ccCatalogSnapshot{SyncedAt: time.Now(), Models: map[string]ccCatalogEntry{"other": {}}, ActiveSKUs: map[string][]ccSKU{id: {req.Video.SKUs[0]}}}
		var pending map[string]bool
		switch source {
		case "active":
			s.ActiveSKUs[id] = old.skus[id]
		case "pending":
			pending = map[string]bool{"other": true}
		case "known":
			s.Models[x.ID] = ccCatalogEntry{}
		case "discovered":
			s.Discovered = map[string]ccCatalogEntry{x.ID: {}}
		case "conflict":
			s.Conflicts = map[string]bool{x.ID: true}
		case "expired":
			s.SyncedAt = time.Now().Add(-time.Hour)
		case "empty":
			s.Models = nil
		}
		ccVideoCatalog.Lock()
		ccVideoCatalog.snapshot = s
		ccVideoCatalog.pendingLoss = pending
		ccVideoCatalog.Unlock()
		require.Equal(t, source == "gone", tierShrinkEvidence(old, id, removed), source)
	}
	p := dispatchPlan{Expires: time.Now().Add(time.Minute), Gate: dispatchGate{OK: true}, Blockers: []string{"TIER_SHRINK_EVIDENCE_STALE"}}
	require.EqualError(t, checkApply(dispatchApply{}, dispatchIdentity{}, savedDispatchPlan{Plan: p}, p), "TIER_SHRINK_EVIDENCE_STALE")
}

func TestDispatchLegacyNVIsBoundToPreviousTier(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	id := CCVideoFlashModel
	old, g, req := tierPolicyFixture(t, id)
	r, err := candidateRegistry(old, req)
	require.NoError(t, err)
	m := r.models[id]
	ccVideoCatalog.Lock()
	ccVideoCatalog.snapshot = freshCCFixture(r)
	ccVideoCatalog.Unlock()
	for _, scenario := range []string{"legacy", "new-model", "new-tier", "previous-all", "inactive", "no-refs"} {
		prev := *old
		prior := m
		xs := slices.Clone(old.skus[id])
		prev.models = map[string]ccModelSpec{}
		prev.skus = map[string][]ccSKU{id: xs}
		switch scenario {
		case "new-tier":
			prior.Resolutions = []string{"480p"}
		case "previous-all":
			xs[len(xs)-1].Material = "all"
		case "inactive":
			for i := range xs {
				if xs[i].Resolution == "720p" {
					xs[i].Status = "archived"
				}
			}
		case "no-refs":
			prior.MaxReferenceVideos = 0
		}
		if scenario != "new-model" {
			prev.models[id] = prior
		}
		want := scenario == "legacy"
		require.Equal(t, want, legacyNVOnlyTier(&prev, id, "720p"), scenario)
		p := dispatchPlan{Margin: dispatchMap{}}
		p.auditDispatchTariff(&prev, m, r.skus[id], dispatchTiers(g.card(id), m), 1)
		require.Equal(t, want, len(p.Blockers) == 0, scenario)
		_, a := ccTestCard(id)
		require.Equal(t, want, dispatchRouteOK(t.Context(), &prev, r, m, g, req.Video.Updates[0], a), scenario)
	}
}

func (tierPolicyAccounts) DispatchCatalogueAccounts(_ context.Context, _ *sql.Tx, ids []int64) (map[int64][]VideoStudioCatalogueAccount, error) {
	a := ccTestAccount()
	a.GroupIDs = ids
	return map[int64][]VideoStudioCatalogueAccount{50: {{Account: *a, HasAPIKey: true}}}, nil
}

type tierPolicyArg func(driver.Value) bool

func (f tierPolicyArg) Match(v driver.Value) bool { return f(v) }

func tierPolicyFixture(t *testing.T, id string) (*registrySnapshot, dispatchGroup, dispatchProposal) {
	t.Helper()
	m := compiledSeed.models[id]
	skus := slices.Clone(compiledSeed.skus[id])
	prices := map[string]float64{"480p": .30, "720p": .36}
	nextPrices := map[string]float64{}
	if id == "seedance-2.6" {
		m = compiledSeed.models[CCVideoModel]
		m.ID = id
		m.Resolutions = []string{"720p"}
		m.Label = "Seedance 2.6"
		x := compiledSeed.skus[CCVideoModel][0]
		x.LogicalModel = id
		x.ID = "cc-sd2.6-720"
		x.Resolution = "720p"
		x.Material = "all"
		x.UpstreamCost = .30
		x.BaselineCostMin = .1
		x.BaselineCostMax = .6
		skus = []ccSKU{x}
		prices = map[string]float64{"720p": .54}
	}
	if id == CCVideoKling45RefModel {
		prices = map[string]float64{"480p:base": 4.4, "480p:step": .18, "1080p:base": 7, "1080p:step": .3}
	}
	if id == CCVideo20Model {
		prices = map[string]float64{"720p:base": 5.10, "720p:step": .18}
	}
	old, err := compileRegistry("policy-"+t.Name(), 1, VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 1, Models: []ccModelSpec{m}, SKUs: skus})
	require.NoError(t, err)
	m = old.models[id]
	g := dispatchGroup{ID: 50, Factor: 1, Rate: 1, Managed: true, Allow: GroupModelAllowlist{Enabled: true, Models: []string{id}}, Updated: time.Now().UTC()}
	g = patchDispatchGroup(g, m, dispatchUpdate{Tiers: prices})
	g.Cards[0].ManagedBy = ""
	switch id {
	case CCVideoKling45RefModel:
		m.Resolutions = []string{"480p"}
		at := time.Now().UTC()
		m.ArchivedResolutions = map[string]time.Time{"1080p": at}
		for i := range skus {
			if skus[i].Resolution == "1080p" {
				skus[i].Status, skus[i].ArchivedAt = "archived", &at
			}
		}
	case CCVideoFlashModel:
		for i, x := range skus {
			if x.UpstreamUnit == "request" {
				skus[i].UpstreamCost = 3.30
			} else if x.Resolution == "720p" {
				skus[i].UpstreamCost = .16
			}
		}
	case CCVideo20Model:
		m.Resolutions = []string{"480p", "720p"}
		x := skus[1]
		x.ID = "cc-sd2-480"
		x.Resolution = "480p"
		x.UpstreamCost = 1.50
		x.BaselineCostMin = .75
		x.BaselineCostMax = 3
		x.Status = "canary"
		skus = append(skus, x)
		nextPrices = map[string]float64{"480p:base": 2.70, "480p:step": .10, "720p:base": 5.10, "720p:step": .18}
	case "seedance-2.6":
		g.Cards[0].ManagedBy = "dispatch"
		m.Resolutions = []string{"720p", "1080p", "4k"}
		m.Tags = []string{"最高4K"}
		skus[0].UpstreamCost = .25
		for _, r := range []string{"1080p", "4k"} {
			x := skus[0]
			x.ID = "cc-sd2.6-" + r
			x.Resolution = r
			x.UpstreamCost = .30
			if r == "4k" {
				x.UpstreamCost = .40
			}
			x.Status = "canary"
			skus = append(skus, x)
		}
		nextPrices = map[string]float64{"720p": .45, "1080p": .54, "4k": .72}
	}
	u := dispatchUpdate{Group: 50, Expected: g.Revision, Owner: "dispatch", Action: "keep", Tiers: nextPrices}
	req := dispatchProposal{Domain: "video.cc", Site: "site", Proposal: "prop", Action: "upsert_model", Requested: "l2", Required: 2, Video: &dispatchVideo{Model: m, SKUs: skus, Dry: true, Updates: []dispatchUpdate{u}}}
	return old, g, req
}

// The DB boundary is mocked; run the real planner, lease-fenced transaction,
// registry refresh, account routing, post-commit tariff audit and receipt.
func TestDispatchTierPolicyPublish(t *testing.T) {
	for _, id := range []string{CCVideoKling45RefModel, CCVideoFlashModel, "seedance-2.6", CCVideo20Model, "recovered-before-commit"} {
		t.Run(id, func(t *testing.T) {
			resetCCVideoCatalogForTest(t)
			original := currentRegistry()
			t.Cleanup(func() { installRegistry(original) })
			recoverTier := id == "recovered-before-commit"
			if recoverTier {
				id = CCVideoKling45RefModel
			}
			old, g, req := tierPolicyFixture(t, id)
			installRegistry(old)
			next, err := candidateRegistry(old, req)
			require.NoError(t, err)
			snap := freshCCFixture(next)
			snap.ActiveSKUs = map[string][]ccSKU{}
			snap.Models = map[string]ccCatalogEntry{}
			for _, x := range req.Video.SKUs {
				if x.Status == "archived" {
					continue
				}
				snap.ActiveSKUs[id] = append(snap.ActiveSKUs[id], x)
				snap.Models[x.ID] = ccCatalogEntry{ModelPrice: x.UpstreamCost, SupportsReferenceVideo: x.Material == "all"}
			}
			ccVideoCatalog.Lock()
			ccVideoCatalog.snapshot = snap
			ccVideoCatalog.Unlock()
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			d := NewDispatchRuntime(db, nil, nil, &MediaPublishService{accountRepo: tierPolicyAccounts{}})
			raw := func(v any) string { b, e := json.Marshal(v); require.NoError(t, e); return string(b) }
			exec := func(q string) { mock.ExpectExec(q).WillReturnResult(sqlmock.NewResult(0, 1)) }
			groups := func(g dispatchGroup) {
				mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "managed", "canary", "rev", "rate", "independent", "video", "factor", "allow", "cards", "at"}).AddRow(g.ID, g.Name, g.Managed, g.Canary, g.Revision, g.Rate, g.Independent, g.VideoRate, g.Factor, raw(g.Allow), raw(g.Cards), g.Updated))
			}
			checks := func() {
				groups(g)
				mock.ExpectQuery("SELECT process_id,slot").WillReturnRows(sqlmock.NewRows([]string{"id", "slot", "version", "capability", "last"}).AddRow("gateway", "api", "v2", RegistryCapability, time.Now()))
				mock.ExpectQuery("SELECT count.*dispatch_idempotency").WillReturnRows(sqlmock.NewRows([]string{"count", "recent"}).AddRow(0, false))
				for _, x := range req.Video.SKUs {
					if x.Status == "archived" {
						continue
					}
					mock.ExpectQuery("SELECT EXISTS.*dispatch_price_observations").WithArgs(x.ID, x.UpstreamCost).WillReturnRows(sqlmock.NewRows([]string{"stable"}).AddRow(true))
					if x.Status == "canary" {
						mock.ExpectQuery("SELECT EXISTS.*dispatch_probe_ledger").WillReturnRows(sqlmock.NewRows([]string{"passed"}).AddRow(true))
					}
				}
				prevPrices := dispatchTiers(g.card(id), old.models[id])
				for k, v := range req.Video.Updates[0].Tiers {
					if prevPrices[k] > 0 && prevPrices[k] != v && !isTierLadderCorrection(req.Action, old.models[id], req.Video.Model, prevPrices, req.Video.Updates[0].Tiers, k) {
						mock.ExpectQuery("SELECT COALESCE.*dispatch_price_changes").WillReturnRows(sqlmock.NewRows([]string{"change", "cut"}).AddRow(false, false))
					}
				}
			}
			checks()
			exec("INSERT INTO dispatch_idempotency")
			identity := dispatchIdentity{Site: "site", Writes: true, L1: true, Revision: old.id, Version: 1}
			result, err := d.plan(t.Context(), identity, []byte(raw(req)))
			require.NoError(t, err)
			p, ok := result.(dispatchPlan)
			require.True(t, ok)
			require.True(t, p.Dry, "%v", p.Blockers)
			require.Equal(t, "L2", p.Risk)
			require.False(t, p.Eligible)
			if id == CCVideoKling45RefModel {
				require.Contains(t, p.Denials, "tier_shrink_requires_l2")
			}
			if id == "seedance-2.6" {
				require.Contains(t, p.Denials, "tier_ladder_reprice_requires_l2")
			}
			if id == CCVideo20Model {
				require.Contains(t, p.Denials, "manual_card_tier_change_requires_l2")
			}
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT pointer_version .*FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(1))
			exec("SELECT key FROM settings")
			expectDispatchIdentity(mock, old.id, 1)
			mock.ExpectQuery("SELECT request_hash,response_json").WillReturnRows(sqlmock.NewRows([]string{"hash", "receipt"}))
			mock.ExpectQuery("SELECT response_json FROM dispatch_idempotency").WillReturnRows(sqlmock.NewRows([]string{"saved"}).AddRow(raw(savedDispatchPlan{req, p})))
			checks()
			pointer := sqlmock.NewRows([]string{"id", "version"})
			capture := tierPolicyArg(func(v driver.Value) bool { pointer.AddRow(v, 2); return true })
			persisted := sqlmock.NewRows([]string{"payload", "sha", "cap"})
			capturePayload := tierPolicyArg(func(v driver.Value) bool {
				var actual VideoModelRegistryPayload
				s, ok := v.(string)
				if !ok || json.Unmarshal([]byte(s), &actual) != nil || actual.Models[0].SpecSHA256 != next.models[id].SpecSHA256 {
					return false
				}
				if id != CCVideoKling45RefModel && raw(actual) != raw(next.payload) {
					return false
				}
				next.payload = actual
				persisted.AddRow(v, ccHash(actual), actual.RequiredCapability)
				return true
			})
			mock.ExpectExec("INSERT INTO video_model_registry_revisions").WithArgs(capture, old.id, capturePayload, tierPolicyArg(func(v driver.Value) bool { return v == ccHash(next.payload) }), next.payload.RequiredCapability, "dispatch").WillReturnResult(sqlmock.NewResult(0, 1))
			exec("UPDATE video_model_registry_models")
			exec("INSERT INTO video_model_registry_models")
			exec("UPDATE video_model_registry_pointer")
			exec("INSERT INTO video_studio_price_directory")
			exec("INSERT INTO dispatch_publications")
			u := req.Video.Updates[0]
			after := patchDispatchGroup(g, req.Video.Model, u)
			prevPrices := dispatchTiers(g.card(id), old.models[id])
			for k, v := range u.Tiers {
				if prevPrices[k] > 0 && prevPrices[k] != v {
					exec("INSERT INTO dispatch_price_changes")
				}
			}
			exec("SELECT set_config")
			mock.ExpectExec("UPDATE groups SET model_pricing").WithArgs(raw(after.Cards), raw(after.Allow), g.ID, g.Revision).WillReturnResult(sqlmock.NewResult(0, 1))
			if recoverTier {
				recover := tierPolicyArg(func(driver.Value) bool {
					ccVideoCatalog.Lock()
					ccVideoCatalog.pendingLoss = map[string]bool{"recheck": true}
					ccVideoCatalog.Unlock()
					return true
				})
				mock.ExpectExec("INSERT INTO dispatch_idempotency").WithArgs(recover, sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
			} else {
				exec("INSERT INTO dispatch_idempotency")
			}
			expectLegacyLease(mock)
			if recoverTier {
				mock.ExpectRollback()
			} else {
				mock.ExpectCommit()
				mock.ExpectQuery("SELECT active_revision_id,pointer_version").WillReturnRows(pointer)
				mock.ExpectQuery("SELECT payload,sha256").WillReturnRows(persisted)
				mock.ExpectQuery("SELECT EXISTS.*video_model_registry_pointer").WillReturnRows(sqlmock.NewRows([]string{"matches"}).AddRow(true))
				groups(after)
				expectPublicationStatus(mock, publicationVerified)
			}
			result, err = d.apply(t.Context(), "apply", dispatchApply{Site: "site", Key: "write", Domain: req.Domain, Proposal: req.Proposal, PlanID: p.ID, PlanHash: p.Hash, Execution: "l2_approved", Expected: p.Revisions, Video: req.Video, Approval: dispatchApproval{Channel: "feishu", Approver: "owner", At: time.Now(), Action: "approved"}})
			if recoverTier {
				require.EqualError(t, err, "TIER_SHRINK_EVIDENCE_STALE")
				require.Equal(t, old.id, currentRegistry().id)
			} else {
				require.NoError(t, err)
				res, ok := result.(dispatchResult)
				require.True(t, ok)
				require.True(t, res.Verified)
				if id == "seedance-2.6" {
					require.Equal(t, "dispatch", after.card(id).ManagedBy)
				} else {
					require.Empty(t, after.card(id).ManagedBy)
				}
				require.Equal(t, next.payload.SKUs, currentRegistry().skus[id])
				if id == CCVideoFlashModel || id == CCVideoKling45RefModel {
					require.Equal(t, g.Cards, after.Cards)
				} else {
					require.Equal(t, u.Tiers, dispatchTiers(after.card(id), req.Video.Model))
				}
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestDispatchAutoUnavailableGate(t *testing.T) {
	newPlan := func(old *registrySnapshot, next *registrySnapshot, g dispatchGroup, req dispatchProposal) (dispatchIdentity, savedDispatchPlan, dispatchApply) {
		id := req.Video.Model.ID
		revs := dispatchRevisions{ID: old.id, Version: old.version, Groups: map[string]int64{g.key(id): g.Revision}}
		plan := dispatchPlan{
			ID:        "plan_auto",
			Hash:      "hash_auto",
			Site:      "site",
			Domain:    "video.cc",
			SpecHash:  next.models[id].SpecSHA256,
			Expires:   time.Now().Add(10 * time.Minute),
			Dry:       true,
			Risk:      "L2",
			Revisions: revs,
			Gate:      dispatchGate{OK: true},
		}
		identity := dispatchIdentity{Site: "site", Writes: true, L1: false, Revision: old.id, Version: old.version}
		apply := dispatchApply{
			Site:      "site",
			Key:       "apply_auto",
			Domain:    "video.cc",
			Proposal:  req.Proposal,
			PlanID:    plan.ID,
			PlanHash:  plan.Hash,
			Execution: "auto_unavailable",
			Expected:  revs,
			Video:     req.Video,
			Approval:  dispatchApproval{Channel: "auto_unavailable", Approver: "system", At: time.Now().UTC(), Action: "auto_prop"},
		}
		return identity, savedDispatchPlan{Proposal: req, Plan: plan}, apply
	}

	t.Run("pure_archive_allowed_with_l1_disabled", func(t *testing.T) {
		old, g, req := tierPolicyFixture(t, CCVideoKling45RefModel)
		next, err := candidateRegistry(old, req)
		require.NoError(t, err)
		identity, saved, apply := newPlan(old, next, g, req)
		groups := map[int64]dispatchGroup{g.ID: g}
		require.NoError(t, checkApplyWithContext(apply, identity, saved, saved.Plan, old, next, groups))

		// Wrong approval actor must still be rejected.
		badRef := apply
		badRef.Approval.Approver = "feishu-user"
		require.EqualError(t, checkApplyWithContext(badRef, identity, saved, saved.Plan, old, next, groups), "APPROVAL_REQUIRED")

		// Stale shrink evidence must still block with 409.
		stale := saved.Plan
		stale.Blockers = []string{"TIER_SHRINK_EVIDENCE_STALE"}
		require.EqualError(t, checkApplyWithContext(apply, identity, saved, stale, old, next, groups), "TIER_SHRINK_EVIDENCE_STALE")
	})

	t.Run("delist_model_allowed_with_l1_disabled", func(t *testing.T) {
		old, g, _ := tierPolicyFixture(t, CCVideoKling45RefModel)
		m := old.models[CCVideoKling45RefModel]
		req := dispatchProposal{
			Domain:    "video.cc",
			Site:      "site",
			Proposal:  "prop_delist",
			Action:    "delist_model",
			Requested: "l2",
			Required:  2,
			Video:     &dispatchVideo{Model: m, Dry: true, Updates: []dispatchUpdate{{Group: g.ID, Expected: g.Revision, Owner: "dispatch", Action: "remove"}}},
		}
		next, err := candidateRegistry(old, req)
		require.NoError(t, err)
		identity, saved, apply := newPlan(old, next, g, req)
		groups := map[int64]dispatchGroup{g.ID: g}
		require.NoError(t, checkApplyWithContext(apply, identity, saved, saved.Plan, old, next, groups))

		stale := saved.Plan
		stale.Blockers = []string{"DELIST_EVIDENCE_STALE"}
		require.EqualError(t, checkApplyWithContext(apply, identity, saved, stale, old, next, groups), "DELIST_EVIDENCE_STALE")
	})

	t.Run("rejects_expansion_cost_or_price_edits", func(t *testing.T) {
		for _, id := range []string{CCVideo20Model, "seedance-2.6", CCVideoFlashModel} {
			old, g, req := tierPolicyFixture(t, id)
			next, err := candidateRegistry(old, req)
			require.NoError(t, err)
			identity, saved, apply := newPlan(old, next, g, req)
			require.EqualError(t, checkApplyWithContext(apply, identity, saved, saved.Plan, old, next, map[int64]dispatchGroup{g.ID: g}), "AUTO_UNAVAILABLE_NOT_ELIGIBLE", id)
		}

		// Pure shrink mixed with a retained SKU cost edit must be rejected.
		old, g, req := tierPolicyFixture(t, CCVideoKling45RefModel)
		req.Video.SKUs[0].UpstreamCost += 0.10
		next, err := candidateRegistry(old, req)
		require.NoError(t, err)
		identity, saved, apply := newPlan(old, next, g, req)
		require.EqualError(t, checkApplyWithContext(apply, identity, saved, saved.Plan, old, next, map[int64]dispatchGroup{g.ID: g}), "AUTO_UNAVAILABLE_NOT_ELIGIBLE")

		// Pure shrink mixed with a retained tier price edit must be rejected.
		old, g, req = tierPolicyFixture(t, CCVideoKling45RefModel)
		req.Video.Updates[0].Tiers["480p:base"] = 4.6
		next, err = candidateRegistry(old, req)
		require.NoError(t, err)
		identity, saved, apply = newPlan(old, next, g, req)
		require.EqualError(t, checkApplyWithContext(apply, identity, saved, saved.Plan, old, next, map[int64]dispatchGroup{g.ID: g}), "AUTO_UNAVAILABLE_NOT_ELIGIBLE")
	})

	t.Run("batch_replan_approval_timestamp_window", func(t *testing.T) {
		old, g, req := tierPolicyFixture(t, CCVideo20Model)
		next, err := candidateRegistry(old, req)
		require.NoError(t, err)
		identity, saved, apply := newPlan(old, next, g, req)
		// Simulates a card issued 3.5h ago (30m left of 4h TTL) clicked 5s before replan.
		saved.Plan.Expires = time.Now().Add(30 * time.Minute)
		apply.Execution = "l2_approved"
		apply.Approval = dispatchApproval{
			Channel:  "feishu",
			Approver: "owner",
			At:       time.Now().UTC().Add(-5 * time.Second),
			Action:   "act_batch_item",
		}
		groups := map[int64]dispatchGroup{g.ID: g}
		require.NoError(t, checkApplyWithContext(apply, identity, saved, saved.Plan, old, next, groups))

		// Stale (>30m old click) or future (>1m ahead) approvals must still be rejected.
		stale := apply
		stale.Approval.At = time.Now().UTC().Add(-40 * time.Minute)
		require.EqualError(t, checkApplyWithContext(stale, identity, saved, saved.Plan, old, next, groups), "APPROVAL_REQUIRED")

		future := apply
		future.Approval.At = time.Now().UTC().Add(2 * time.Minute)
		require.EqualError(t, checkApplyWithContext(future, identity, saved, saved.Plan, old, next, groups), "APPROVAL_REQUIRED")
	})
}
