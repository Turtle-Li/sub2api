package service

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"math/big"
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

func returningTierFixture(t *testing.T, status string) (*registrySnapshot, dispatchGroup, dispatchProposal) {
	t.Helper()
	_, g, req := tierPolicyFixture(t, "seedance-2.6")
	g.Canary = status == "canary"
	v := req.Video
	v.Model.Status = status
	v.Model.MinSeconds = 5
	v.SKUs[0].Status = status
	v.SKUs[0].UpstreamCost, v.SKUs[0].BaselineCostMin, v.SKUs[0].BaselineCostMax = .16, .08, .32
	for i := 1; i < len(v.SKUs); i++ {
		v.SKUs[i].Status = "active"
	}
	backup := v.SKUs[0]
	backup.ID, backup.UpstreamUnit, backup.BillingGranularity = "cc-sd2.6-t-720", "request", "per_request"
	backup.UpstreamCost, backup.BaselineCostMin, backup.BaselineCostMax = 1, .5, 2
	v.SKUs = append(v.SKUs, backup)
	at := time.Now().UTC().Add(-24 * time.Hour)
	m := v.Model
	m.MinSeconds, m.Resolutions, m.ArchivedResolutions = 4, []string{"720p"}, map[string]time.Time{"1080p": at, "4k": at}
	before := slices.Clone(v.SKUs)
	for i := range before {
		s := &before[i]
		s.MinSeconds = 4
		if s.Resolution != "720p" {
			s.Status, s.ArchivedAt, s.Material = "archived", &at, "nv"
		}
	}
	before[0].Status, before[0].Material, before[0].MaxSeconds = "disabled", "nv", 25
	before[0].UpstreamCost, before[0].BaselineCostMin, before[0].BaselineCostMax = .4, .2, .8
	old, err := compileRegistry("return-"+status, 1, VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 4, Models: []ccModelSpec{m}, SKUs: before})
	require.NoError(t, err)
	g = patchDispatchGroup(g, m, v.Updates[0])
	g.Cards[0].ManagedBy = "dispatch"
	v.Updates[0].Expected = g.Revision
	req.Required = 4
	return old, g, req
}

// The DB boundary is mocked; run the real planner, lease-fenced transaction,
// registry refresh, account routing, post-commit tariff audit and receipt.
func TestDispatchTierPolicyPublish(t *testing.T) {
	for _, id := range []string{CCVideoKling45RefModel, CCVideoFlashModel, "seedance-2.6", CCVideo20Model, "recovered-before-commit", "return-active", "return-canary"} {
		t.Run(id, func(t *testing.T) {
			resetCCVideoCatalogForTest(t)
			original := currentRegistry()
			t.Cleanup(func() { installRegistry(original) })
			recoverTier := id == "recovered-before-commit"
			if recoverTier {
				id = CCVideoKling45RefModel
			}
			returning := id == "return-active" || id == "return-canary"
			var old *registrySnapshot
			var g dispatchGroup
			var req dispatchProposal
			if returning {
				old, g, req = returningTierFixture(t, id[len("return-"):])
				id = req.Video.Model.ID
			} else {
				old, g, req = tierPolicyFixture(t, id)
			}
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
				mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "managed", "canary", "rev", "rate", "independent", "video", "factor", "allow", "cards", "video_model_prices", "at"}).AddRow(g.ID, g.Name, g.Managed, g.Canary, g.Revision, g.Rate, g.Independent, g.VideoRate, g.Factor, raw(g.Allow), raw(g.Cards), raw(g.HybridVideoPrices), g.Updated))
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
					if !slices.ContainsFunc(old.skus[id], func(s ccSKU) bool { return s.ID == x.ID }) {
						mock.ExpectQuery("SELECT EXISTS.*dispatch_probe_ledger").WillReturnRows(sqlmock.NewRows([]string{"passed"}).AddRow(true))
					}
				}
				prevPrices := dispatchTiers(g.card(id), old.models[id])
				for k, v := range req.Video.Updates[0].Tiers {
					if prevPrices[k] > 0 && prevPrices[k] != v {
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
			if returning {
				require.Contains(t, p.Denials, "sku_change_requires_l2")
				require.False(t, isAutoUnavailableAction(old, next, req, map[int64]dispatchGroup{g.ID: g}))
			} else if id == "seedance-2.6" {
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

func TestDispatchV2DegradationBaselineUnquarantineAndUnifiedCooldown(t *testing.T) {
	t.Run("P1-01_disabled_degraded_sku_compiles_and_plans", func(t *testing.T) {
		resetCCVideoCatalogForTest(t)
		original := currentRegistry()
		t.Cleanup(func() { installRegistry(original) })

		m := ccModelSpec{
			ID: "seedance-2.5", Family: "seedance", ProtocolAdapter: "cc_seedance_v1", Origin: CCVideoOrigin,
			Status: "active", PricingMode: "per_second", Label: "Seedance 2.5", MinSeconds: 4, MaxSeconds: 15,
			DefaultSeconds: 5, Resolutions: []string{"720p"}, Ratios: []string{"16:9", "9:16"},
			SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true, MaxReferenceImages: 10, MaxPromptChars: 4000,
		}
		skus := []ccSKU{
			{ID: "cc-sd2.5-720", LogicalModel: m.ID, Resolution: "720p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.22, MinSeconds: 4, MaxSeconds: 15, BillingGranularity: "per_second", BaselineCostMin: 0.11, BaselineCostMax: 0.44, Status: "active"},
			{ID: "cc-sd2.5-t-720", LogicalModel: m.ID, Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.20, MinSeconds: 4, MaxSeconds: 15, BillingGranularity: "per_request", BaselineCostMin: 2.10, BaselineCostMax: 8.40, Status: "active"},
		}
		old, err := compileRegistry("p1-01-old", 1, VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 1, Models: []ccModelSpec{m}, SKUs: skus})
		require.NoError(t, err)
		installRegistry(old)

		nextSKUs := slices.Clone(skus)
		nextSKUs[0].Status = "disabled"
		g := dispatchGroup{ID: 50, Factor: 1, Rate: 1, Managed: true, Allow: GroupModelAllowlist{Enabled: true, Models: []string{m.ID}}, Updated: time.Now().UTC()}
		g = patchDispatchGroup(g, old.models[m.ID], dispatchUpdate{Tiers: map[string]float64{"720p": 0.40}})
		g.Cards[0].ManagedBy = "dispatch"

		req := dispatchProposal{
			Domain: "video.cc", Site: "site", Proposal: "degrade-1", Action: "upsert_model", Requested: "l2", Required: 2,
			Video: &dispatchVideo{
				Model: old.models[m.ID], SKUs: nextSKUs, Dry: true,
				Updates: []dispatchUpdate{{Group: 50, Expected: g.Revision, Owner: "dispatch", Action: "keep", Tiers: map[string]float64{"720p:base": 7.60, "720p:step": 0.27}}},
			},
		}
		next, err := candidateRegistry(old, req)
		require.NoError(t, err)
		snap := freshCCFixture(next)
		snap.ActiveSKUs = map[string][]ccSKU{m.ID: {nextSKUs[1]}}
		snap.Models = map[string]ccCatalogEntry{"cc-sd2.5-t-720": {ModelPrice: 4.20, SupportsReferenceVideo: true}}
		ccVideoCatalog.Lock()
		ccVideoCatalog.snapshot = snap
		ccVideoCatalog.Unlock()

		avail := next.available(m.ID, false)
		require.Len(t, avail, 1)
		require.Equal(t, "cc-sd2.5-t-720", avail[0].ID)

		// Archiving a resolution that already contains a disabled SKU must also succeed.
		at := time.Now().UTC()
		archModel := next.models[m.ID]
		archModel.Resolutions = []string{"480p"}
		archModel.ArchivedResolutions = map[string]time.Time{"720p": at}
		archSKUs := slices.Clone(nextSKUs)
		for i := range archSKUs {
			archSKUs[i].Status, archSKUs[i].ArchivedAt = "archived", &at
		}
		require.NoError(t, validateTierLifecycle(next.models[m.ID], next.skus[m.ID], &archModel, archSKUs, "upsert_model", at))
	})

	t.Run("P1-02_baseline_refresh_lifts_price_anomaly_quarantine", func(t *testing.T) {
		resetCCVideoCatalogForTest(t)
		original := currentRegistry()
		t.Cleanup(func() { installRegistry(original) })

		m := ccModelSpec{
			ID: "kling-4.5", Family: "kling", ProtocolAdapter: "cc_kling_v1", Origin: CCVideoOrigin,
			Status: "active", PricingMode: "per_second", Label: "可灵 4.5", MinSeconds: 5, MaxSeconds: 45,
			DefaultSeconds: 5, Resolutions: []string{"1080p"}, Ratios: []string{"16:9", "9:16"},
			SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true, MaxReferenceImages: 2, MaxPromptChars: 4000,
		}
		oldSKU := ccSKU{ID: "cc-kling-4.5-1080", LogicalModel: m.ID, Resolution: "1080p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.45, MinSeconds: 5, MaxSeconds: 45, BillingGranularity: "per_second", BaselineCostMin: 0.225, BaselineCostMax: 0.675, Status: "active"}
		oldReg, err := compileRegistry("p1-02-old", 1, VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 1, Models: []ccModelSpec{m}, SKUs: []ccSKU{oldSKU}})
		require.NoError(t, err)
		installRegistry(oldReg)

		// Live upstream dropped 0.45 -> 0.20 (-55.6%), quarantined under old baseline [0.225, 0.675].
		snap := freshCCFixture(oldReg)
		liveSKU := oldSKU
		liveSKU.UpstreamCost = 0.20
		snap.ActiveSKUs = map[string][]ccSKU{m.ID: {liveSKU}}
		snap.Models = map[string]ccCatalogEntry{oldSKU.ID: {ModelPrice: 0.20, SupportsReferenceVideo: true}}
		snap.priceAlerts = map[string]float64{oldSKU.ID: 0.45}
		ccVideoCatalog.Lock()
		ccVideoCatalog.snapshot = snap
		ccVideoCatalog.Unlock()

		// Under old registry, SKU stays strictly quarantined.
		require.Empty(t, oldReg.available(m.ID, false))

		// L2 candidate updates registered cost & baseline window to [0.10, 0.40].
		newSKU := oldSKU
		newSKU.UpstreamCost = 0.20
		newSKU.BaselineCostMin = 0.10
		newSKU.BaselineCostMax = 0.40
		newReg, err := compileRegistry("p1-02-new", 2, VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 1, Models: []ccModelSpec{m}, SKUs: []ccSKU{newSKU}})
		require.NoError(t, err)

		// Candidate registry immediately sees the unquarantined SKU during Plan & post-install.
		avail := newReg.available(m.ID, false)
		require.Len(t, avail, 1)
		require.InDelta(t, 0.20, avail[0].UpstreamCost, 1e-9)

		// Installing the approved registry recomputes snapshot priceAlerts immediately.
		installRegistry(newReg)
		afterSnap, _ := currentCCVideoCatalog()
		require.Empty(t, afterSnap.priceAlerts)

		// Unapproved spike (0.20 -> 0.60, +200%) must still be quarantined.
		spikeSnap := *afterSnap
		spikeSKU := newSKU
		spikeSKU.UpstreamCost = 0.60
		spikeSnap.ActiveSKUs = map[string][]ccSKU{m.ID: {spikeSKU}}
		require.Contains(t, ccPriceAlerts(afterSnap, &spikeSnap), oldSKU.ID)
	})

	t.Run("P1-05_archive_restore_allows_verified_baseline_refresh", func(t *testing.T) {
		at := time.Now().UTC().Add(-2 * time.Hour)
		oldModel := ccModelSpec{
			ID: "kling-4.5", Family: "kling", ProtocolAdapter: "cc_kling_v1", Origin: CCVideoOrigin,
			Status: "active", PricingMode: "per_second", Label: "可灵 4.5", MinSeconds: 5, MaxSeconds: 45,
			DefaultSeconds: 5, Resolutions: []string{"480p"}, ArchivedResolutions: map[string]time.Time{"1080p": at},
			Ratios: []string{"16:9"}, SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true, MaxReferenceImages: 2, MaxPromptChars: 4000,
		}
		before := []ccSKU{
			{ID: "cc-kling-4.5-480", LogicalModel: oldModel.ID, Resolution: "480p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.16, MinSeconds: 5, MaxSeconds: 45, BillingGranularity: "per_second", BaselineCostMin: 0.08, BaselineCostMax: 0.32, Status: "active"},
			{ID: "cc-kling-4.5-1080", LogicalModel: oldModel.ID, Resolution: "1080p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.45, MinSeconds: 5, MaxSeconds: 45, BillingGranularity: "per_second", BaselineCostMin: 0.23, BaselineCostMax: 0.90, Status: "archived", ArchivedAt: &at},
		}
		restoredModel := oldModel
		restoredModel.Resolutions = []string{"480p", "1080p"}
		restoredModel.ArchivedResolutions = nil
		after := slices.Clone(before)
		after[1].Status, after[1].ArchivedAt = "active", nil
		after[1].UpstreamCost = 0.20
		after[1].BaselineCostMin = 0.10
		after[1].BaselineCostMax = 0.40
		require.NoError(t, validateTierLifecycle(oldModel, before, &restoredModel, after, "upsert_model", time.Now().UTC()))
	})

	t.Run("P1-06_auditCCTier_enforces_per_ratio_coverage", func(t *testing.T) {
		spec := ccModelSpec{
			ID: "seedance-2.0", MinSeconds: 4, MaxSeconds: 15, PricingMode: "base_plus_second",
			Resolutions: []string{"720p"}, Ratios: []string{"16:9", "9:16"},
		}
		skus := []ccSKU{
			{ID: "cheap-16-9", LogicalModel: spec.ID, Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 2.00, MinSeconds: 4, MaxSeconds: 15, Ratios: []string{"16:9"}, Status: "active"},
			{ID: "expensive-all", LogicalModel: spec.ID, Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.00, MinSeconds: 4, MaxSeconds: 15, Status: "active"},
		}
		// Base price ¥3.00 passes 30% floor for ¥2.00 (16:9) but fails for ¥4.00 (9:16, needs >= ¥5.20).
		tariff := ccTariff{model: spec.ID, spec: spec, factor: 1, userPrices: map[string]float64{"720p:base": 3.00, "720p:step": 0.10}}
		check := MediaPublishMarginCheck{Status: "ok", FloorMarkup: CCVideoMinMarkupFloor}
		var worst big.Rat
		check.auditCCTier(tariff, spec, "720p", false, skus, true, &worst)
		require.Equal(t, "blocker", check.Status)
		require.NotNil(t, check.Worst)
		require.Equal(t, "expensive-all", check.Worst.PrimarySKU)
	})

	t.Run("P1-01_ladder_correction_enforces_7d_cooldown", func(t *testing.T) {
		resetCCVideoCatalogForTest(t)
		original := currentRegistry()
		t.Cleanup(func() { installRegistry(original) })

		m := ccModelSpec{
			ID: "seedance-2.6", Family: "seedance", ProtocolAdapter: "cc_seedance_v1", Origin: CCVideoOrigin,
			Status: "active", PricingMode: "per_second", Label: "Seedance 2.6", MinSeconds: 4, MaxSeconds: 15,
			DefaultSeconds: 5, Resolutions: []string{"720p"}, Ratios: []string{"16:9", "9:16"},
			SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true, MaxReferenceImages: 10, MaxPromptChars: 4000,
		}
		oldSKUs := []ccSKU{
			{ID: "cc-sd2.6-720", LogicalModel: m.ID, Resolution: "720p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.30, MinSeconds: 4, MaxSeconds: 15, BillingGranularity: "per_second", BaselineCostMin: 0.15, BaselineCostMax: 0.60, Status: "active"},
		}
		old, err := compileRegistry("p1-01-ladder-old", 1, VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 1, Models: []ccModelSpec{m}, SKUs: oldSKUs})
		require.NoError(t, err)
		installRegistry(old)

		nextModel := m
		nextModel.Resolutions = []string{"720p", "1080p"}
		nextSKUs := []ccSKU{
			{ID: "cc-sd2.6-720", LogicalModel: m.ID, Resolution: "720p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.25, MinSeconds: 4, MaxSeconds: 15, BillingGranularity: "per_second", BaselineCostMin: 0.13, BaselineCostMax: 0.50, Status: "active"},
			{ID: "cc-sd2.6-1080", LogicalModel: m.ID, Resolution: "1080p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.30, MinSeconds: 4, MaxSeconds: 15, BillingGranularity: "per_second", BaselineCostMin: 0.15, BaselineCostMax: 0.60, Status: "active"},
		}
		snap := freshCCFixture(old)
		snap.ActiveSKUs = map[string][]ccSKU{m.ID: nextSKUs}
		snap.Models = map[string]ccCatalogEntry{
			"cc-sd2.6-720":  {ModelPrice: 0.25, SupportsReferenceVideo: true},
			"cc-sd2.6-1080": {ModelPrice: 0.30, SupportsReferenceVideo: true},
		}
		ccVideoCatalog.Lock()
		ccVideoCatalog.snapshot = snap
		ccVideoCatalog.Unlock()

		g := dispatchGroup{ID: 50, Name: "cc", Factor: 1, Rate: 1, Managed: true, Allow: GroupModelAllowlist{Enabled: true, Models: []string{m.ID}}, Updated: time.Now().UTC()}
		g = patchDispatchGroup(g, old.models[m.ID], dispatchUpdate{Tiers: map[string]float64{"720p": 0.54}})
		g.Cards[0].ManagedBy = "dispatch"

		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		d := NewDispatchRuntime(db, nil, nil, &MediaPublishService{accountRepo: tierPolicyAccounts{}})
		req := dispatchProposal{
			Domain: "video.cc", Site: "site", Proposal: "ladder-cooldown-1", Action: "upsert_model", Requested: "l2", Required: 2,
			Video: &dispatchVideo{
				Model: nextModel, SKUs: nextSKUs, Dry: true,
				Updates: []dispatchUpdate{{Group: 50, Expected: g.Revision, Owner: "dispatch", Action: "keep", Tiers: map[string]float64{"720p": 0.45, "1080p": 0.54}}},
			},
		}
		raw := func(v any) string { b, _ := json.Marshal(v); return string(b) }
		mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "managed", "canary", "rev", "rate", "independent", "video", "factor", "allow", "cards", "video_model_prices", "at"}).AddRow(g.ID, g.Name, g.Managed, g.Canary, g.Revision, g.Rate, g.Independent, g.VideoRate, g.Factor, raw(g.Allow), raw(g.Cards), raw(g.HybridVideoPrices), g.Updated))
		mock.ExpectQuery("SELECT process_id,slot").WillReturnRows(sqlmock.NewRows([]string{"id", "slot", "version", "capability", "last"}).AddRow("gateway", "api", "v2", RegistryCapability, time.Now()))
		mock.ExpectQuery("SELECT count.*dispatch_idempotency").WillReturnRows(sqlmock.NewRows([]string{"count", "recent"}).AddRow(0, false))
		for _, x := range nextSKUs {
			mock.ExpectQuery("SELECT EXISTS.*dispatch_price_observations").WithArgs(x.ID, x.UpstreamCost).WillReturnRows(sqlmock.NewRows([]string{"stable"}).AddRow(true))
			if x.ID == "cc-sd2.6-1080" {
				mock.ExpectQuery("SELECT EXISTS.*dispatch_probe_ledger").WillReturnRows(sqlmock.NewRows([]string{"passed"}).AddRow(true))
			}
		}
		// Simulate a price decrease within the last 7 days on 720p: ladder cut must be blocked.
		mock.ExpectQuery("SELECT COALESCE.*dispatch_price_changes").WillReturnRows(sqlmock.NewRows([]string{"change", "cut"}).AddRow(false, true))
		mock.ExpectExec("INSERT INTO dispatch_idempotency").WillReturnResult(sqlmock.NewResult(0, 1))

		res, err := d.plan(t.Context(), dispatchIdentity{Site: "site", Writes: true, L1: true, Revision: old.id, Version: 1}, []byte(raw(req)))
		require.NoError(t, err)
		p, ok := res.(dispatchPlan)
		require.True(t, ok)
		require.False(t, p.Dry)
		require.Contains(t, p.Blockers, "price_decrease_cooldown")
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("P1-02_minimal_update_price_records_cooldown_history", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		spec := ccModelSpec{
			ID: "seedance-2.5", Family: "seedance", ProtocolAdapter: "cc_seedance_v1", Origin: CCVideoOrigin,
			Status: "active", PricingMode: "per_second", Label: "Seedance 2.5", MinSeconds: 5, MaxSeconds: 30,
			DefaultSeconds: 5, Resolutions: []string{"720p"}, Ratios: []string{"16:9"},
		}
		gBefore := dispatchGroup{ID: 50, Factor: 1, Rate: 1, Managed: true, Allow: GroupModelAllowlist{Enabled: true, Models: []string{spec.ID}}, Updated: time.Now().UTC()}
		gBefore = patchDispatchGroup(gBefore, spec, dispatchUpdate{Tiers: map[string]float64{"720p": 0.60}})
		gAfter := patchDispatchGroup(gBefore, spec, dispatchUpdate{Tiers: map[string]float64{"720p": 0.50}})

		mock.ExpectBegin()
		mock.ExpectExec("INSERT INTO dispatch_publications").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("INSERT INTO dispatch_price_changes").WithArgs("rev-2", int64(50), spec.ID, "720p", true).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		tx, err := db.Begin()
		require.NoError(t, err)
		// Minimal update_price request omits Model.Resolutions/Family; recordPublication must use compiled nextModel.
		minimalReq := &dispatchVideo{
			Model:   ccModelSpec{ID: spec.ID},
			Updates: []dispatchUpdate{{Group: 50, Tiers: map[string]float64{"720p": 0.50}}},
		}
		require.NoError(t, recordPublication(t.Context(), tx, "rev-2", minimalReq, spec, spec, map[int64]dispatchGroup{50: gBefore}, map[int64]dispatchGroup{50: gAfter}))
		require.NoError(t, tx.Commit())
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("P1-03_degraded_archived_tier_restores_per_request_only", func(t *testing.T) {
		at := time.Now().UTC().Add(-2 * time.Hour)
		oldModel := ccModelSpec{
			ID: "seedance-2.5", Family: "seedance", ProtocolAdapter: "cc_seedance_v1", Origin: CCVideoOrigin,
			Status: "active", PricingMode: "per_second", Label: "Seedance 2.5", MinSeconds: 5, MaxSeconds: 30,
			DefaultSeconds: 5, Resolutions: []string{"480p"}, ArchivedResolutions: map[string]time.Time{"720p": at},
			Ratios: []string{"16:9"}, SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true, MaxReferenceImages: 10, MaxPromptChars: 4000,
		}
		before := []ccSKU{
			{ID: "cc-sd2.5-480", LogicalModel: oldModel.ID, Resolution: "480p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.18, MinSeconds: 5, MaxSeconds: 30, BillingGranularity: "per_second", BaselineCostMin: 0.09, BaselineCostMax: 0.36, Status: "active"},
			{ID: "cc-sd2.5-720", LogicalModel: oldModel.ID, Resolution: "720p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.22, MinSeconds: 5, MaxSeconds: 30, BillingGranularity: "per_second", BaselineCostMin: 0.11, BaselineCostMax: 0.44, Status: "archived", ArchivedAt: &at},
			{ID: "cc-sd2.5-t-720", LogicalModel: oldModel.ID, Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.20, MinSeconds: 5, MaxSeconds: 30, BillingGranularity: "per_request", BaselineCostMin: 2.10, BaselineCostMax: 8.40, Status: "archived", ArchivedAt: &at},
		}
		restoredModel := oldModel
		restoredModel.Resolutions = []string{"480p", "720p"}
		restoredModel.ArchivedResolutions = nil
		after := slices.Clone(before)
		after[1].Status, after[1].ArchivedAt = "disabled", nil // per-second still missing upstream
		after[2].Status, after[2].ArchivedAt = "active", nil   // per-request restored
		after[2].UpstreamCost = 4.00
		after[2].BaselineCostMin = 2.00
		after[2].BaselineCostMax = 8.00
		require.NoError(t, validateTierLifecycle(oldModel, before, &restoredModel, after, "upsert_model", time.Now().UTC()))

		// Restoring a resolution with zero active/canary SKUs must still be rejected.
		allDisabled := slices.Clone(after)
		allDisabled[2].Status = "disabled"
		require.Error(t, validateTierLifecycle(oldModel, before, &restoredModel, allDisabled, "upsert_model", time.Now().UTC()))
	})

	t.Run("P1-04_auditCCTier_blocks_empty_candidates_on_declared_tier", func(t *testing.T) {
		spec := ccModelSpec{
			ID: "seedance-2.5", MinSeconds: 5, MaxSeconds: 30, PricingMode: "per_second",
			Resolutions: []string{"720p", "1080p"}, Ratios: []string{"16:9"},
		}
		// Only 720p has an active SKU; 1080p has zero routable candidates.
		skus := []ccSKU{
			{ID: "cc-sd2.5-720", LogicalModel: spec.ID, Resolution: "720p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.22, MinSeconds: 5, MaxSeconds: 30, Status: "active"},
		}
		tariff := ccTariff{model: spec.ID, spec: spec, factor: 1, userPrices: map[string]float64{"720p": 0.40, "1080p": 0.60}}
		check := MediaPublishMarginCheck{Status: "ok", FloorMarkup: CCVideoMinMarkupFloor}
		var worst big.Rat
		check.auditCCTier(tariff, spec, "720p", false, skus, true, &worst)
		require.Equal(t, "ok", check.Status)

		check.auditCCTier(tariff, spec, "1080p", false, skus, true, &worst)
		require.Equal(t, "blocker", check.Status)
		require.NotNil(t, check.Worst)
		require.Equal(t, "1080p", check.Worst.Tier)
		require.Equal(t, "unavailable", check.Worst.PrimarySKU)
	})

	t.Run("cross_service_json_plan_degraded_and_hybrid_payload", func(t *testing.T) {
		resetCCVideoCatalogForTest(t)
		original := currentRegistry()
		t.Cleanup(func() { installRegistry(original) })

		m := ccModelSpec{
			ID: "seedance-2.5", Family: "seedance", ProtocolAdapter: "cc_seedance_v1", Origin: CCVideoOrigin,
			Status: "active", PricingMode: "per_second", Label: "Seedance 2.5", MinSeconds: 5, MaxSeconds: 30,
			DefaultSeconds: 5, Resolutions: []string{"480p", "720p"}, Ratios: []string{"16:9", "9:16"},
			SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true, MaxReferenceImages: 10, MaxPromptChars: 4000,
		}
		oldSKUs := []ccSKU{
			{ID: "cc-sd2.5-480", LogicalModel: m.ID, Resolution: "480p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.18, MinSeconds: 5, MaxSeconds: 30, BillingGranularity: "per_second", BaselineCostMin: 0.09, BaselineCostMax: 0.36, Status: "active"},
			{ID: "cc-sd2.5-t-480", LogicalModel: m.ID, Resolution: "480p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.40, MinSeconds: 5, MaxSeconds: 30, BillingGranularity: "per_request", BaselineCostMin: 2.20, BaselineCostMax: 8.80, Status: "active"},
			{ID: "cc-sd2.5-720", LogicalModel: m.ID, Resolution: "720p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.22, MinSeconds: 5, MaxSeconds: 30, BillingGranularity: "per_second", BaselineCostMin: 0.11, BaselineCostMax: 0.44, Status: "active"},
			{ID: "cc-sd2.5-t-720", LogicalModel: m.ID, Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.20, MinSeconds: 5, MaxSeconds: 30, BillingGranularity: "per_request", BaselineCostMin: 2.10, BaselineCostMax: 8.40, Status: "active"},
		}
		old, err := compileRegistry("cross-old", 1, VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 1, Models: []ccModelSpec{m}, SKUs: oldSKUs})
		require.NoError(t, err)
		installRegistry(old)

		snap := freshCCFixture(old)
		snap.ActiveSKUs = map[string][]ccSKU{m.ID: {oldSKUs[0], oldSKUs[1], oldSKUs[3]}}
		snap.Models = map[string]ccCatalogEntry{
			"cc-sd2.5-480":   {ModelPrice: 0.18, SupportsReferenceVideo: true},
			"cc-sd2.5-t-480": {ModelPrice: 4.40, SupportsReferenceVideo: true},
			"cc-sd2.5-t-720": {ModelPrice: 4.20, SupportsReferenceVideo: true},
		}
		ccVideoCatalog.Lock()
		ccVideoCatalog.snapshot = snap
		ccVideoCatalog.Unlock()

		g := dispatchGroup{ID: 50, Name: "cc", Factor: 1, Rate: 1, Managed: true, Allow: GroupModelAllowlist{Enabled: true, Models: []string{m.ID}}, Updated: time.Now().UTC()}
		g = patchDispatchGroup(g, old.models[m.ID], dispatchUpdate{Tiers: map[string]float64{"480p": 0.33, "720p": 0.40}})
		g.Cards[0].ManagedBy = "dispatch"

		// Exact wire JSON format emitted by model-dispatch-center PlanRequest:
		// 480p hybrid ramp (per_sec + base + step), 720p degraded to per-request ramp with disabled per-sec SKU.
		wireJSON := fmt.Sprintf(`{
			"domain":"video.cc","site_instance_id":"site","proposal_id":"prop_cross_1","action":"upsert_model",
			"requested_mode":"l2","required_capability":2,
			"video_payload":{
				"dry_run_probe":true,
				"model_spec":{
					"id":"seedance-2.5","family":"seedance","protocol_adapter":"cc_seedance_v1","origin":"%s",
					"status":"active","pricing_mode":"per_second","label":"Seedance 2.5",
					"min_seconds":5,"max_seconds":30,"default_seconds":5,
					"resolutions":["480p","720p"],"ratios":["16:9","9:16"],
					"supports_frames":true,"supports_media":true,"frame_ref_exclusive":true,
					"max_reference_images":10,"max_prompt_chars":4000
				},
				"skus":[
					{"id":"cc-sd2.5-480","logical_model":"seedance-2.5","resolution":"480p","material":"all","upstream_unit":"second","upstream_cost":0.18,"min_seconds":5,"max_seconds":30,"billing_granularity":"per_second","baseline_cost_min":0.09,"baseline_cost_max":0.36,"status":"active"},
					{"id":"cc-sd2.5-t-480","logical_model":"seedance-2.5","resolution":"480p","material":"all","upstream_unit":"request","upstream_cost":4.40,"min_seconds":5,"max_seconds":30,"billing_granularity":"per_request","baseline_cost_min":2.20,"baseline_cost_max":8.80,"status":"active"},
					{"id":"cc-sd2.5-720","logical_model":"seedance-2.5","resolution":"720p","material":"all","upstream_unit":"second","upstream_cost":0.22,"min_seconds":5,"max_seconds":30,"billing_granularity":"per_second","baseline_cost_min":0.11,"baseline_cost_max":0.44,"status":"disabled"},
					{"id":"cc-sd2.5-t-720","logical_model":"seedance-2.5","resolution":"720p","material":"all","upstream_unit":"request","upstream_cost":4.20,"min_seconds":5,"max_seconds":30,"billing_granularity":"per_request","baseline_cost_min":2.10,"baseline_cost_max":8.40,"status":"active"}
				],
				"group_updates":[{
					"group_id":50,"expected_pricing_revision":%d,"target_managed_by":"dispatch","allowlist_action":"keep",
					"tiers":{"480p":0.33,"480p:base":8.00,"480p:step":0.13,"720p:base":7.60,"720p:step":0.12}
				}]
			}
		}`, CCVideoOrigin, g.Revision)

		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		d := NewDispatchRuntime(db, nil, nil, &MediaPublishService{accountRepo: tierPolicyAccounts{}})
		raw := func(v any) string { b, _ := json.Marshal(v); return string(b) }
		mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "managed", "canary", "rev", "rate", "independent", "video", "factor", "allow", "cards", "video_model_prices", "at"}).AddRow(g.ID, g.Name, g.Managed, g.Canary, g.Revision, g.Rate, g.Independent, g.VideoRate, g.Factor, raw(g.Allow), raw(g.Cards), raw(g.HybridVideoPrices), g.Updated))
		mock.ExpectQuery("SELECT process_id,slot").WillReturnRows(sqlmock.NewRows([]string{"id", "slot", "version", "capability", "last"}).AddRow("gateway", "api", "v2", RegistryCapability, time.Now()))
		mock.ExpectQuery("SELECT count.*dispatch_idempotency").WillReturnRows(sqlmock.NewRows([]string{"count", "recent"}).AddRow(0, false))
		for _, pair := range []struct {
			id   string
			cost float64
		}{{"cc-sd2.5-480", 0.18}, {"cc-sd2.5-t-480", 4.40}, {"cc-sd2.5-t-720", 4.20}} {
			mock.ExpectQuery("SELECT EXISTS.*dispatch_price_observations").WithArgs(pair.id, pair.cost).WillReturnRows(sqlmock.NewRows([]string{"stable"}).AddRow(true))
		}
		mock.ExpectQuery("SELECT COALESCE.*dispatch_price_changes").WillReturnRows(sqlmock.NewRows([]string{"change", "cut"}).AddRow(false, false))
		mock.ExpectQuery("SELECT COALESCE.*dispatch_price_changes").WillReturnRows(sqlmock.NewRows([]string{"change", "cut"}).AddRow(false, false))
		mock.ExpectExec("INSERT INTO dispatch_idempotency").WillReturnResult(sqlmock.NewResult(0, 1))

		res, err := d.plan(t.Context(), dispatchIdentity{Site: "site", Writes: true, L1: true, Revision: old.id, Version: 1}, []byte(wireJSON))
		require.NoError(t, err)
		p, ok := res.(dispatchPlan)
		require.True(t, ok)
		require.True(t, p.Dry, "blockers=%v errors=%v", p.Blockers, p.Errors)
		require.Equal(t, "L2", p.Risk)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("third_review_P1-01_archive_restore_reprice_enforces_cooldown_and_records_history", func(t *testing.T) {
		resetCCVideoCatalogForTest(t)
		original := currentRegistry()
		t.Cleanup(func() { installRegistry(original) })

		at := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
		m := ccModelSpec{
			ID: "seedance-2.5", Family: "seedance", ProtocolAdapter: "cc_seedance_v1", Origin: CCVideoOrigin,
			Status: "active", PricingMode: "per_second", Label: "Seedance 2.5", MinSeconds: 5, MaxSeconds: 30,
			DefaultSeconds: 5, Resolutions: []string{"480p"}, ArchivedResolutions: map[string]time.Time{"720p": at},
			Ratios: []string{"16:9"}, SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true, MaxReferenceImages: 10, MaxPromptChars: 4000,
		}
		oldSKUs := []ccSKU{
			{ID: "cc-sd2.5-480", LogicalModel: m.ID, Resolution: "480p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.18, MinSeconds: 5, MaxSeconds: 30, BillingGranularity: "per_second", BaselineCostMin: 0.09, BaselineCostMax: 0.36, Status: "active"},
			{ID: "cc-sd2.5-720", LogicalModel: m.ID, Resolution: "720p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.22, MinSeconds: 5, MaxSeconds: 30, BillingGranularity: "per_second", BaselineCostMin: 0.11, BaselineCostMax: 0.44, Status: "archived", ArchivedAt: &at},
			{ID: "cc-sd2.5-t-720", LogicalModel: m.ID, Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.20, MinSeconds: 5, MaxSeconds: 30, BillingGranularity: "per_request", BaselineCostMin: 2.10, BaselineCostMax: 8.40, Status: "archived", ArchivedAt: &at},
		}
		old, err := compileRegistry("restore-cd-old", 1, VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 3, Models: []ccModelSpec{m}, SKUs: oldSKUs})
		require.NoError(t, err)
		installRegistry(old)

		nextModel := m
		nextModel.Resolutions = []string{"480p", "720p"}
		nextModel.ArchivedResolutions = nil
		nextSKUs := slices.Clone(oldSKUs)
		nextSKUs[1].Status, nextSKUs[1].ArchivedAt = "disabled", nil
		nextSKUs[2].Status, nextSKUs[2].ArchivedAt = "active", nil

		snap := freshCCFixture(old)
		snap.ActiveSKUs = map[string][]ccSKU{m.ID: {nextSKUs[0], nextSKUs[2]}}
		snap.Models = map[string]ccCatalogEntry{
			"cc-sd2.5-480":   {ModelPrice: 0.18, SupportsReferenceVideo: true},
			"cc-sd2.5-t-720": {ModelPrice: 4.20, SupportsReferenceVideo: true},
		}
		ccVideoCatalog.Lock()
		ccVideoCatalog.snapshot = snap
		ccVideoCatalog.Unlock()

		// Archived 720p retained old per-second price 0.60/s (30s = 18.00); restoring as cheaper base+step (30s = 10.60).
		g := dispatchGroup{ID: 50, Name: "cc", Factor: 1, Rate: 1, Managed: true, Allow: GroupModelAllowlist{Enabled: true, Models: []string{m.ID}}, Updated: time.Now().UTC()}
		g = patchDispatchGroup(g, old.models[m.ID].pricedSpec(), dispatchUpdate{Tiers: map[string]float64{"480p": 0.33, "720p": 0.60}})
		g.Cards[0].ManagedBy = "dispatch"

		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		d := NewDispatchRuntime(db, nil, nil, &MediaPublishService{accountRepo: tierPolicyAccounts{}})
		req := dispatchProposal{
			Domain: "video.cc", Site: "site", Proposal: "restore-cd-1", Action: "upsert_model", Requested: "l2", Required: 4,
			Video: &dispatchVideo{
				Model: nextModel, SKUs: nextSKUs, Dry: true,
				Updates: []dispatchUpdate{{Group: 50, Expected: g.Revision, Owner: "dispatch", Action: "keep", Tiers: map[string]float64{"480p": 0.33, "720p:base": 7.60, "720p:step": 0.12}}},
			},
		}
		raw := func(v any) string { b, _ := json.Marshal(v); return string(b) }
		mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "managed", "canary", "rev", "rate", "independent", "video", "factor", "allow", "cards", "video_model_prices", "at"}).AddRow(g.ID, g.Name, g.Managed, g.Canary, g.Revision, g.Rate, g.Independent, g.VideoRate, g.Factor, raw(g.Allow), raw(g.Cards), raw(g.HybridVideoPrices), g.Updated))
		mock.ExpectQuery("SELECT process_id,slot").WillReturnRows(sqlmock.NewRows([]string{"id", "slot", "version", "capability", "last"}).AddRow("gateway", "api", "v2", RegistryCapability, time.Now()))
		mock.ExpectQuery("SELECT count.*dispatch_idempotency").WillReturnRows(sqlmock.NewRows([]string{"count", "recent"}).AddRow(0, false))
		for _, pair := range []struct {
			id   string
			cost float64
		}{{"cc-sd2.5-480", 0.18}, {"cc-sd2.5-t-720", 4.20}} {
			mock.ExpectQuery("SELECT EXISTS.*dispatch_price_observations").WithArgs(pair.id, pair.cost).WillReturnRows(sqlmock.NewRows([]string{"stable"}).AddRow(true))
		}
		// Core must check 24h/7d cooldown for archive-restored 720p and block on recentCut=true.
		mock.ExpectQuery("SELECT COALESCE.*dispatch_price_changes").WillReturnRows(sqlmock.NewRows([]string{"change", "cut"}).AddRow(false, true))
		mock.ExpectExec("INSERT INTO dispatch_idempotency").WillReturnResult(sqlmock.NewResult(0, 1))

		res, err := d.plan(t.Context(), dispatchIdentity{Site: "site", Writes: true, L1: true, Revision: old.id, Version: 1}, []byte(raw(req)))
		require.NoError(t, err)
		p, ok := res.(dispatchPlan)
		require.True(t, ok)
		require.False(t, p.Dry)
		require.Contains(t, p.Blockers, "price_decrease_cooldown")
		require.NoError(t, mock.ExpectationsWereMet())

		// Also verify recordPublication persists the archive-restored price change into dispatch_price_changes.
		gAfter := patchDispatchGroup(g, nextModel, req.Video.Updates[0])
		mock.ExpectBegin()
		mock.ExpectExec("INSERT INTO dispatch_publications").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("INSERT INTO dispatch_price_changes").WithArgs("rev-restore", int64(50), m.ID, "720p", true).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()
		tx, err := db.Begin()
		require.NoError(t, err)
		require.NoError(t, recordPublication(t.Context(), tx, "rev-restore", req.Video, old.models[m.ID], nextModel, map[int64]dispatchGroup{50: g}, map[int64]dispatchGroup{50: gAfter}))
		require.NoError(t, tx.Commit())
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("third_review_P1-02_min_seconds_change_enforces_cooldown_history_and_manual_card_protection", func(t *testing.T) {
		resetCCVideoCatalogForTest(t)
		original := currentRegistry()
		t.Cleanup(func() { installRegistry(original) })

		m := ccModelSpec{
			ID: "seedance-2.5", Family: "seedance", ProtocolAdapter: "cc_seedance_v1", Origin: CCVideoOrigin,
			Status: "active", PricingMode: "base_plus_second", Label: "Seedance 2.5", MinSeconds: 5, MaxSeconds: 30,
			DefaultSeconds: 5, Resolutions: []string{"720p"}, Ratios: []string{"16:9"},
			SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true, MaxReferenceImages: 10, MaxPromptChars: 4000,
		}
		oldSKUs := []ccSKU{
			{ID: "cc-sd2.5-t-720", LogicalModel: m.ID, Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.20, MinSeconds: 5, MaxSeconds: 30, BillingGranularity: "per_request", BaselineCostMin: 2.10, BaselineCostMax: 8.40, Status: "active"},
		}
		old, err := compileRegistry("minsec-old", 1, VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 1, Models: []ccModelSpec{m}, SKUs: oldSKUs})
		require.NoError(t, err)
		installRegistry(old)

		// Raising MinSeconds 5 -> 10 with identical base=7.60/step=0.12 lowers 15s charge 8.80 -> 8.20.
		nextModel := m
		nextModel.MinSeconds = 10
		nextModel.DefaultSeconds = 10
		nextSKUs := slices.Clone(oldSKUs)
		nextSKUs[0].MinSeconds = 10

		snap := freshCCFixture(old)
		snap.ActiveSKUs = map[string][]ccSKU{m.ID: nextSKUs}
		snap.Models = map[string]ccCatalogEntry{"cc-sd2.5-t-720": {ModelPrice: 4.20, SupportsReferenceVideo: true}}
		ccVideoCatalog.Lock()
		ccVideoCatalog.snapshot = snap
		ccVideoCatalog.Unlock()

		// 1) Dispatch-owned card: must query cooldown and block when recentCut=true.
		gDispatch := dispatchGroup{ID: 50, Name: "cc", Factor: 1, Rate: 1, Managed: true, Allow: GroupModelAllowlist{Enabled: true, Models: []string{m.ID}}, Updated: time.Now().UTC()}
		gDispatch = patchDispatchGroup(gDispatch, old.models[m.ID], dispatchUpdate{Tiers: map[string]float64{"720p:base": 7.60, "720p:step": 0.12}})
		gDispatch.Cards[0].ManagedBy = "dispatch"

		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		d := NewDispatchRuntime(db, nil, nil, &MediaPublishService{accountRepo: tierPolicyAccounts{}})
		req := dispatchProposal{
			Domain: "video.cc", Site: "site", Proposal: "minsec-1", Action: "upsert_model", Requested: "l2", Required: 2,
			Video: &dispatchVideo{
				Model: nextModel, SKUs: nextSKUs, Dry: true,
				Updates: []dispatchUpdate{{Group: 50, Expected: gDispatch.Revision, Owner: "dispatch", Action: "keep", Tiers: map[string]float64{"720p:base": 7.60, "720p:step": 0.12}}},
			},
		}
		raw := func(v any) string { b, _ := json.Marshal(v); return string(b) }
		mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "managed", "canary", "rev", "rate", "independent", "video", "factor", "allow", "cards", "video_model_prices", "at"}).AddRow(gDispatch.ID, gDispatch.Name, gDispatch.Managed, gDispatch.Canary, gDispatch.Revision, gDispatch.Rate, gDispatch.Independent, gDispatch.VideoRate, gDispatch.Factor, raw(gDispatch.Allow), raw(gDispatch.Cards), raw(gDispatch.HybridVideoPrices), gDispatch.Updated))
		mock.ExpectQuery("SELECT process_id,slot").WillReturnRows(sqlmock.NewRows([]string{"id", "slot", "version", "capability", "last"}).AddRow("gateway", "api", "v2", RegistryCapability, time.Now()))
		mock.ExpectQuery("SELECT count.*dispatch_idempotency").WillReturnRows(sqlmock.NewRows([]string{"count", "recent"}).AddRow(0, false))
		mock.ExpectQuery("SELECT EXISTS.*dispatch_price_observations").WithArgs("cc-sd2.5-t-720", 4.20).WillReturnRows(sqlmock.NewRows([]string{"stable"}).AddRow(true))
		mock.ExpectQuery("SELECT COALESCE.*dispatch_price_changes").WillReturnRows(sqlmock.NewRows([]string{"change", "cut"}).AddRow(false, true))
		mock.ExpectExec("INSERT INTO dispatch_idempotency").WillReturnResult(sqlmock.NewResult(0, 1))

		res, err := d.plan(t.Context(), dispatchIdentity{Site: "site", Writes: true, L1: true, Revision: old.id, Version: 1}, []byte(raw(req)))
		require.NoError(t, err)
		p, ok := res.(dispatchPlan)
		require.True(t, ok)
		require.False(t, p.Dry)
		require.Contains(t, p.Blockers, "price_decrease_cooldown")
		require.NoError(t, mock.ExpectationsWereMet())

		// Record publication must log decrease=true even when tier key values are unchanged.
		gAfter := patchDispatchGroup(gDispatch, nextModel, req.Video.Updates[0])
		mock.ExpectBegin()
		mock.ExpectExec("INSERT INTO dispatch_publications").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("INSERT INTO dispatch_price_changes").WithArgs("rev-minsec", int64(50), m.ID, "720p", true).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()
		tx, err := db.Begin()
		require.NoError(t, err)
		require.NoError(t, recordPublication(t.Context(), tx, "rev-minsec", req.Video, old.models[m.ID], nextModel, map[int64]dispatchGroup{50: gDispatch}, map[int64]dispatchGroup{50: gAfter}))
		require.NoError(t, tx.Commit())
		require.NoError(t, mock.ExpectationsWereMet())

		// 2) Manual-owned card with empty u.Tiers must be blocked from implicit MinSeconds repricing.
		gManual := gDispatch
		gManual.Cards = slices.Clone(gDispatch.Cards)
		gManual.Cards[0].ManagedBy = ""
		manualReq := req
		manualReq.Proposal = "minsec-manual"
		manualReq.Video.Updates = []dispatchUpdate{{Group: 50, Expected: gManual.Revision, Owner: "dispatch", Action: "keep"}}
		mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "managed", "canary", "rev", "rate", "independent", "video", "factor", "allow", "cards", "video_model_prices", "at"}).AddRow(gManual.ID, gManual.Name, gManual.Managed, gManual.Canary, gManual.Revision, gManual.Rate, gManual.Independent, gManual.VideoRate, gManual.Factor, raw(gManual.Allow), raw(gManual.Cards), raw(gManual.HybridVideoPrices), gManual.Updated))
		mock.ExpectQuery("SELECT process_id,slot").WillReturnRows(sqlmock.NewRows([]string{"id", "slot", "version", "capability", "last"}).AddRow("gateway", "api", "v2", RegistryCapability, time.Now()))
		mock.ExpectQuery("SELECT count.*dispatch_idempotency").WillReturnRows(sqlmock.NewRows([]string{"count", "recent"}).AddRow(0, false))
		mock.ExpectQuery("SELECT EXISTS.*dispatch_price_observations").WithArgs("cc-sd2.5-t-720", 4.20).WillReturnRows(sqlmock.NewRows([]string{"stable"}).AddRow(true))
		mock.ExpectQuery("SELECT COALESCE.*dispatch_price_changes").WillReturnRows(sqlmock.NewRows([]string{"change", "cut"}).AddRow(false, false))
		mock.ExpectExec("INSERT INTO dispatch_idempotency").WillReturnResult(sqlmock.NewResult(0, 1))

		res2, err := d.plan(t.Context(), dispatchIdentity{Site: "site", Writes: true, L1: true, Revision: old.id, Version: 1}, []byte(raw(manualReq)))
		require.NoError(t, err)
		p2, ok := res2.(dispatchPlan)
		require.True(t, ok)
		require.False(t, p2.Dry)
		require.Contains(t, p2.Blockers, "MANUAL_OWNED_CARD")
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("third_review_P1-04_capability_v4_blocks_mixed_cluster_for_disabled_and_hybrid_cards", func(t *testing.T) {
		resetCCVideoCatalogForTest(t)
		original := currentRegistry()
		t.Cleanup(func() { installRegistry(original) })

		m := ccModelSpec{
			ID: "kling-4.5", Family: "kling", ProtocolAdapter: "cc_kling_v1", Origin: CCVideoOrigin,
			Status: "active", PricingMode: "per_second", Label: "可灵 4.5", MinSeconds: 5, MaxSeconds: 45,
			DefaultSeconds: 5, Resolutions: []string{"1080p"}, Ratios: []string{"16:9"},
			SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true, MaxReferenceImages: 2, MaxPromptChars: 4000,
		}
		oldSKUs := []ccSKU{
			{ID: "cc-kling-4.5-1080", LogicalModel: m.ID, Resolution: "1080p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.25, MinSeconds: 5, MaxSeconds: 45, BillingGranularity: "per_second", BaselineCostMin: 0.13, BaselineCostMax: 0.50, Status: "active"},
			{ID: "cc-kling-4.5-t-1080", LogicalModel: m.ID, Resolution: "1080p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.60, MinSeconds: 5, MaxSeconds: 45, BillingGranularity: "per_request", BaselineCostMin: 2.30, BaselineCostMax: 9.20, Status: "active"},
		}
		old, err := compileRegistry("cap4-old", 1, VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 2, Models: []ccModelSpec{m}, SKUs: oldSKUs})
		require.NoError(t, err)
		installRegistry(old)

		snap := freshCCFixture(old)
		snap.ActiveSKUs = map[string][]ccSKU{m.ID: oldSKUs}
		snap.Models = map[string]ccCatalogEntry{
			"cc-kling-4.5-1080":   {ModelPrice: 0.25, SupportsReferenceVideo: true},
			"cc-kling-4.5-t-1080": {ModelPrice: 4.60, SupportsReferenceVideo: true},
		}
		ccVideoCatalog.Lock()
		ccVideoCatalog.snapshot = snap
		ccVideoCatalog.Unlock()

		g := dispatchGroup{ID: 50, Name: "cc", Factor: 1, Rate: 1, Managed: true, Allow: GroupModelAllowlist{Enabled: true, Models: []string{m.ID}}, Updated: time.Now().UTC()}
		g = patchDispatchGroup(g, old.models[m.ID], dispatchUpdate{Tiers: map[string]float64{"1080p": 0.45}})
		g.Cards[0].ManagedBy = "dispatch"

		// Publishing a 3-key hybrid ramp card must require capability 4 and block while a v3 node is still online.
		hybridReq := dispatchProposal{
			Domain: "video.cc", Site: "site", Proposal: "cap4-hybrid", Action: "update_price", Requested: "l2", Required: 2,
			Video: &dispatchVideo{
				Model: old.models[m.ID], SKUs: oldSKUs, Dry: true,
				Updates: []dispatchUpdate{{Group: 50, Expected: g.Revision, Owner: "dispatch", Action: "keep", Tiers: map[string]float64{"1080p": 0.45, "1080p:base": 8.30, "1080p:step": 0.09}}},
			},
		}
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		d := NewDispatchRuntime(db, nil, nil, &MediaPublishService{accountRepo: tierPolicyAccounts{}})
		raw := func(v any) string { b, _ := json.Marshal(v); return string(b) }
		mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "managed", "canary", "rev", "rate", "independent", "video", "factor", "allow", "cards", "video_model_prices", "at"}).AddRow(g.ID, g.Name, g.Managed, g.Canary, g.Revision, g.Rate, g.Independent, g.VideoRate, g.Factor, raw(g.Allow), raw(g.Cards), raw(g.HybridVideoPrices), g.Updated))
		mock.ExpectQuery("SELECT process_id,slot").WillReturnRows(sqlmock.NewRows([]string{"id", "slot", "version", "capability", "last"}).AddRow("old-gw", "blue", "v3", 3, time.Now()).AddRow("new-gw", "green", "v4", 4, time.Now()))
		mock.ExpectQuery("SELECT count.*dispatch_idempotency").WillReturnRows(sqlmock.NewRows([]string{"count", "recent"}).AddRow(0, false))
		mock.ExpectQuery("SELECT EXISTS.*dispatch_price_observations").WithArgs("cc-kling-4.5-1080", 0.25).WillReturnRows(sqlmock.NewRows([]string{"stable"}).AddRow(true))
		mock.ExpectQuery("SELECT EXISTS.*dispatch_price_observations").WithArgs("cc-kling-4.5-t-1080", 4.60).WillReturnRows(sqlmock.NewRows([]string{"stable"}).AddRow(true))
		mock.ExpectQuery("SELECT COALESCE.*dispatch_price_changes").WillReturnRows(sqlmock.NewRows([]string{"change", "cut"}).AddRow(false, false))
		mock.ExpectExec("INSERT INTO dispatch_idempotency").WillReturnResult(sqlmock.NewResult(0, 1))

		res, err := d.plan(t.Context(), dispatchIdentity{Site: "site", Writes: true, L1: true, Revision: old.id, Version: 1}, []byte(raw(hybridReq)))
		require.NoError(t, err)
		p, ok := res.(dispatchPlan)
		require.True(t, ok)
		require.False(t, p.Dry)
		require.Equal(t, 4, p.Gate.Required)
		require.Contains(t, p.Blockers, "CAPABILITY_GATE_BLOCKED")
		require.NoError(t, mock.ExpectationsWereMet())

		// Publishing a disabled SKU also demands capability 4.
		disabledSKUs := slices.Clone(oldSKUs)
		disabledSKUs[0].Status = "disabled"
		require.Equal(t, 4, requiredRegistryCapability(VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 2, Models: []ccModelSpec{m}, SKUs: disabledSKUs}))
	})

	t.Run("fourth_review_P1-01_v4_capability_floor_persists_across_subsequent_revisions", func(t *testing.T) {
		mA := ccModelSpec{
			ID: "kling-4.5", Family: "kling", ProtocolAdapter: "cc_kling_v1", Origin: CCVideoOrigin,
			Status: "active", PricingMode: "per_second", Label: "可灵 4.5", MinSeconds: 5, MaxSeconds: 45,
			DefaultSeconds: 5, Resolutions: []string{"1080p"}, Ratios: []string{"16:9"},
			SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true, MaxReferenceImages: 2, MaxPromptChars: 4000,
		}
		mB := ccModelSpec{
			ID: "seedance-2.6", Family: "seedance", ProtocolAdapter: "cc_seedance_v1", Origin: CCVideoOrigin,
			Status: "active", PricingMode: "per_second", Label: "Seedance 2.6", MinSeconds: 4, MaxSeconds: 30,
			DefaultSeconds: 5, Resolutions: []string{"720p"}, Ratios: []string{"16:9"},
			SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true, MaxReferenceImages: 10, MaxPromptChars: 4000,
		}
		skus := []ccSKU{
			{ID: "cc-kling-4.5-1080", LogicalModel: mA.ID, Resolution: "1080p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.25, MinSeconds: 5, MaxSeconds: 45, BillingGranularity: "per_second", BaselineCostMin: 0.13, BaselineCostMax: 0.50, Status: "active"},
			{ID: "cc-kling-4.5-t-1080", LogicalModel: mA.ID, Resolution: "1080p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.60, MinSeconds: 5, MaxSeconds: 45, BillingGranularity: "per_request", BaselineCostMin: 2.30, BaselineCostMax: 9.20, Status: "active"},
			{ID: "cc-sd2.6-720", LogicalModel: mB.ID, Resolution: "720p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.30, MinSeconds: 4, MaxSeconds: 30, BillingGranularity: "per_second", BaselineCostMin: 0.15, BaselineCostMax: 0.60, Status: "active"},
		}
		rev1, err := compileRegistry("v4-rev1", 1, VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 2, Models: []ccModelSpec{mA, mB}, SKUs: skus})
		require.NoError(t, err)

		// Step 1: Model A publishes a 3-key hybrid ramp card (no disabled SKUs) -> rev2 rises to v4.
		rev2, err := candidateRegistry(rev1, dispatchProposal{
			Domain: "video.cc", Site: "site", Proposal: "step1", Action: "update_price", Requested: "l2", Required: 2,
			Video: &dispatchVideo{
				Model:   rev1.models[mA.ID],
				Updates: []dispatchUpdate{{Group: 50, Expected: 1, Owner: "dispatch", Action: "keep", Tiers: map[string]float64{"1080p": 0.45, "1080p:base": 8.30, "1080p:step": 0.09}}},
			},
		})
		require.NoError(t, err)
		require.Equal(t, 4, rev2.payload.RequiredCapability)

		// Step 2: Unrelated Model B publishes a pure cost update (empty tiers, no disabled SKUs) -> rev3 MUST stay v4.
		nextBSKUs := []ccSKU{skus[2]}
		nextBSKUs[0].UpstreamCost = 0.28
		rev3, err := candidateRegistry(rev2, dispatchProposal{
			Domain: "video.cc", Site: "site", Proposal: "step2", Action: "upsert_model", Requested: "l2", Required: 2,
			Video: &dispatchVideo{
				Model:   rev2.models[mB.ID],
				SKUs:    nextBSKUs,
				Updates: []dispatchUpdate{{Group: 50, Expected: 2, Owner: "dispatch", Action: "keep"}},
			},
		})
		require.NoError(t, err)
		require.Equal(t, 4, rev3.payload.RequiredCapability)
		require.False(t, gateFor([]dispatchProcess{{ID: "old-v3", Capability: 3}}, rev3.payload.RequiredCapability).OK)
		require.True(t, gateFor([]dispatchProcess{{ID: "new-v4", Capability: 4}}, rev3.payload.RequiredCapability).OK)
	})

	t.Run("fourth_review_P1-02_legacy_second_keys_enforce_cooldown_and_record_history", func(t *testing.T) {
		resetCCVideoCatalogForTest(t)
		original := currentRegistry()
		t.Cleanup(func() { installRegistry(original) })

		m := ccModelSpec{
			ID: "seedance-2.5", Family: "seedance", ProtocolAdapter: "cc_seedance_v1", Origin: CCVideoOrigin,
			Status: "active", PricingMode: "per_second", Label: "Seedance 2.5", MinSeconds: 5, MaxSeconds: 30,
			DefaultSeconds: 5, Resolutions: []string{"720p"}, Ratios: []string{"16:9"},
			SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true, MaxReferenceImages: 10, MaxPromptChars: 4000,
		}
		skus := []ccSKU{
			{ID: "cc-sd2.5-720", LogicalModel: m.ID, Resolution: "720p", Material: "all", UpstreamUnit: "second", UpstreamCost: 0.20, MinSeconds: 5, MaxSeconds: 30, BillingGranularity: "per_second", BaselineCostMin: 0.10, BaselineCostMax: 0.40, Status: "active"},
		}
		old, err := compileRegistry("legacy-key-old", 1, VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 2, Models: []ccModelSpec{m}, SKUs: skus})
		require.NoError(t, err)
		installRegistry(old)

		snap := freshCCFixture(old)
		snap.ActiveSKUs = map[string][]ccSKU{m.ID: skus}
		snap.Models = map[string]ccCatalogEntry{"cc-sd2.5-720": {ModelPrice: 0.20, SupportsReferenceVideo: true}}
		ccVideoCatalog.Lock()
		ccVideoCatalog.snapshot = snap
		ccVideoCatalog.Unlock()

		// Legacy dispatch card storing 720p:nv:second=0.60 migrated downward to standard 720p=0.36.
		g := dispatchGroup{ID: 50, Name: "cc", Factor: 1, Rate: 1, Managed: true, Allow: GroupModelAllowlist{Enabled: true, Models: []string{m.ID}}, Updated: time.Now().UTC()}
		g = patchDispatchGroup(g, old.models[m.ID], dispatchUpdate{Tiers: map[string]float64{"720p:nv:second": 0.60}})
		g.Cards[0].ManagedBy = "dispatch"

		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		d := NewDispatchRuntime(db, nil, nil, &MediaPublishService{accountRepo: tierPolicyAccounts{}})
		req := dispatchProposal{
			Domain: "video.cc", Site: "site", Proposal: "legacy-cut-1", Action: "update_price", Requested: "l2", Required: 2,
			Video: &dispatchVideo{
				Model: old.models[m.ID], SKUs: skus, Dry: true,
				Updates: []dispatchUpdate{{Group: 50, Expected: g.Revision, Owner: "dispatch", Action: "keep", Tiers: map[string]float64{"720p": 0.36}}},
			},
		}
		raw := func(v any) string { b, _ := json.Marshal(v); return string(b) }
		mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "managed", "canary", "rev", "rate", "independent", "video", "factor", "allow", "cards", "video_model_prices", "at"}).AddRow(g.ID, g.Name, g.Managed, g.Canary, g.Revision, g.Rate, g.Independent, g.VideoRate, g.Factor, raw(g.Allow), raw(g.Cards), raw(g.HybridVideoPrices), g.Updated))
		mock.ExpectQuery("SELECT process_id,slot").WillReturnRows(sqlmock.NewRows([]string{"id", "slot", "version", "capability", "last"}).AddRow("gateway", "api", "v4", RegistryCapability, time.Now()))
		mock.ExpectQuery("SELECT count.*dispatch_idempotency").WillReturnRows(sqlmock.NewRows([]string{"count", "recent"}).AddRow(0, false))
		mock.ExpectQuery("SELECT EXISTS.*dispatch_price_observations").WithArgs("cc-sd2.5-720", 0.20).WillReturnRows(sqlmock.NewRows([]string{"stable"}).AddRow(true))
		mock.ExpectQuery("SELECT COALESCE.*dispatch_price_changes").WillReturnRows(sqlmock.NewRows([]string{"change", "cut"}).AddRow(false, true))
		mock.ExpectExec("INSERT INTO dispatch_idempotency").WillReturnResult(sqlmock.NewResult(0, 1))

		res, err := d.plan(t.Context(), dispatchIdentity{Site: "site", Writes: true, L1: true, Revision: old.id, Version: 1}, []byte(raw(req)))
		require.NoError(t, err)
		p, ok := res.(dispatchPlan)
		require.True(t, ok)
		require.False(t, p.Dry)
		require.Contains(t, p.Blockers, "price_decrease_cooldown")
		require.NoError(t, mock.ExpectationsWereMet())

		// And recordPublication must persist the decrease under canonical tier "720p".
		gAfter := patchDispatchGroup(g, old.models[m.ID], req.Video.Updates[0])
		mock.ExpectBegin()
		mock.ExpectExec("INSERT INTO dispatch_publications").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("INSERT INTO dispatch_price_changes").WithArgs("rev-legacy-cut", int64(50), m.ID, "720p", true).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()
		tx, err := db.Begin()
		require.NoError(t, err)
		require.NoError(t, recordPublication(t.Context(), tx, "rev-legacy-cut", req.Video, old.models[m.ID], old.models[m.ID], map[int64]dispatchGroup{50: g}, map[int64]dispatchGroup{50: gAfter}))
		require.NoError(t, tx.Commit())
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("fourth_review_P1-03_locked_dispatch_card_blocks_implicit_min_seconds_reprice", func(t *testing.T) {
		resetCCVideoCatalogForTest(t)
		original := currentRegistry()
		t.Cleanup(func() { installRegistry(original) })

		m := ccModelSpec{
			ID: "seedance-2.5", Family: "seedance", ProtocolAdapter: "cc_seedance_v1", Origin: CCVideoOrigin,
			Status: "active", PricingMode: "base_plus_second", Label: "Seedance 2.5", MinSeconds: 5, MaxSeconds: 30,
			DefaultSeconds: 5, Resolutions: []string{"720p"}, Ratios: []string{"16:9"},
			SupportsFrames: true, SupportsMedia: true, FrameRefExclusive: true, MaxReferenceImages: 10, MaxPromptChars: 4000,
		}
		oldSKUs := []ccSKU{
			{ID: "cc-sd2.5-t-720", LogicalModel: m.ID, Resolution: "720p", Material: "all", UpstreamUnit: "request", UpstreamCost: 4.20, MinSeconds: 5, MaxSeconds: 30, BillingGranularity: "per_request", BaselineCostMin: 2.10, BaselineCostMax: 8.40, Status: "active"},
		}
		old, err := compileRegistry("locked-minsec-old", 1, VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 2, Models: []ccModelSpec{m}, SKUs: oldSKUs})
		require.NoError(t, err)
		installRegistry(old)

		nextModel := m
		nextModel.MinSeconds = 10
		nextModel.DefaultSeconds = 10
		nextSKUs := slices.Clone(oldSKUs)
		nextSKUs[0].MinSeconds = 10

		snap := freshCCFixture(old)
		snap.ActiveSKUs = map[string][]ccSKU{m.ID: nextSKUs}
		snap.Models = map[string]ccCatalogEntry{"cc-sd2.5-t-720": {ModelPrice: 4.20, SupportsReferenceVideo: true}}
		ccVideoCatalog.Lock()
		ccVideoCatalog.snapshot = snap
		ccVideoCatalog.Unlock()

		lockUntil := time.Now().UTC().Add(24 * time.Hour)
		g := dispatchGroup{ID: 50, Name: "cc", Factor: 1, Rate: 1, Managed: true, Allow: GroupModelAllowlist{Enabled: true, Models: []string{m.ID}}, Updated: time.Now().UTC()}
		g = patchDispatchGroup(g, old.models[m.ID], dispatchUpdate{Tiers: map[string]float64{"720p:base": 7.60, "720p:step": 0.12}})
		g.Cards[0].ManagedBy = "dispatch"
		g.Cards[0].LockedUntil = &lockUntil

		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		d := NewDispatchRuntime(db, nil, nil, &MediaPublishService{accountRepo: tierPolicyAccounts{}})
		// Empty u.Tiers + MinSeconds change (5 -> 10) lowers 15s charge 8.80 -> 8.20: must trigger card_locked.
		req := dispatchProposal{
			Domain: "video.cc", Site: "site", Proposal: "locked-minsec-1", Action: "upsert_model", Requested: "l2", Required: 2,
			Video: &dispatchVideo{
				Model: nextModel, SKUs: nextSKUs, Dry: true,
				Updates: []dispatchUpdate{{Group: 50, Expected: g.Revision, Owner: "dispatch", Action: "keep"}},
			},
		}
		raw := func(v any) string { b, _ := json.Marshal(v); return string(b) }
		mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "managed", "canary", "rev", "rate", "independent", "video", "factor", "allow", "cards", "video_model_prices", "at"}).AddRow(g.ID, g.Name, g.Managed, g.Canary, g.Revision, g.Rate, g.Independent, g.VideoRate, g.Factor, raw(g.Allow), raw(g.Cards), raw(g.HybridVideoPrices), g.Updated))
		mock.ExpectQuery("SELECT process_id,slot").WillReturnRows(sqlmock.NewRows([]string{"id", "slot", "version", "capability", "last"}).AddRow("gateway", "api", "v4", RegistryCapability, time.Now()))
		mock.ExpectQuery("SELECT count.*dispatch_idempotency").WillReturnRows(sqlmock.NewRows([]string{"count", "recent"}).AddRow(0, false))
		mock.ExpectQuery("SELECT EXISTS.*dispatch_price_observations").WithArgs("cc-sd2.5-t-720", 4.20).WillReturnRows(sqlmock.NewRows([]string{"stable"}).AddRow(true))
		mock.ExpectQuery("SELECT COALESCE.*dispatch_price_changes").WillReturnRows(sqlmock.NewRows([]string{"change", "cut"}).AddRow(false, false))
		mock.ExpectExec("INSERT INTO dispatch_idempotency").WillReturnResult(sqlmock.NewResult(0, 1))

		res, err := d.plan(t.Context(), dispatchIdentity{Site: "site", Writes: true, L1: true, Revision: old.id, Version: 1}, []byte(raw(req)))
		require.NoError(t, err)
		p, ok := res.(dispatchPlan)
		require.True(t, ok)
		require.False(t, p.Dry)
		require.Contains(t, p.Blockers, "card_locked")
		require.NoError(t, mock.ExpectationsWereMet())
	})
}
