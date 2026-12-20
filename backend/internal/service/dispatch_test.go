//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestDispatchDynamicSeedanceLifecycle(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	ctx := t.Context()
	old := currentRegistry()
	t.Cleanup(func() { installRegistry(old) })
	const model = "seedance-2.6"
	m := old.models[CCVideoModel]
	m.ID = model
	m.MaxPromptChars = 16
	m.Label = "Seedance 2.6"
	m.Resolutions = []string{"480p"}
	sku := old.skus[CCVideoModel][0]
	sku.ID = "cc-sd2.6-480"
	sku.LogicalModel = model
	proposed, err := candidateRegistry(old, dispatchProposal{Action: "upsert_model", Required: 1, Video: &dispatchVideo{Model: m, SKUs: []ccSKU{sku}}})
	require.NoError(t, err)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	raw, err := json.Marshal(proposed.payload)
	require.NoError(t, err)
	mock.ExpectQuery("SELECT active_revision_id,pointer_version").WillReturnRows(sqlmock.NewRows([]string{"id", "version"}).AddRow(proposed.id, proposed.version))
	mock.ExpectQuery("SELECT payload,sha256,required_capability").WithArgs(proposed.id).WillReturnRows(sqlmock.NewRows([]string{"payload", "hash", "cap"}).AddRow(raw, ccHash(proposed.payload), proposed.payload.RequiredCapability))
	require.NoError(t, NewWorkerDispatchRuntime(db, nil).refresh(ctx))
	applyCCVideoCatalogSnapshot(freshCCFixture(proposed))
	require.NoError(t, mock.ExpectationsWereMet())
	require.False(t, ValidVideoStudioPrompt(model, strings.Repeat("镜", 17)))
	k, accounts := ccTestCard(model)
	repo := &ccTestLedger{}
	posts := 0
	downloads := 0
	gw := ccTestGateway(repo, goodPutReconcileTransport{call: func(req *http.Request, id int64) (*http.Response, error) {
		if req.URL.Host == "cdn.example.org" {
			downloads++
			require.Empty(t, req.Header.Get("Authorization"))
			return ccTestHTTP("0000ftypisomtestvideo"), nil
		}
		if req.Method == "POST" {
			posts++
			data, e := io.ReadAll(req.Body)
			require.NoError(t, e)
			require.Contains(t, string(data), sku.ID)
			return ccTestHTTP(`{"status":"RUNNING","task_id":"native"}`), nil
		}
		return ccTestHTTP(`{"status":"SUCCEEDED","object":"https://cdn.example.org/result.mp4"}`), nil
	}})
	models, err := gw.videoStudioModels(ctx, []videoCatalogueWallet{{key: k, factor: 1}})
	require.NoError(t, err)
	require.Len(t, models, 1)
	card := models[0]
	require.Equal(t, model, card.ID)
	require.NotEmpty(t, card.QuoteID)
	raw, err = json.Marshal(card)
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(raw, &fields))
	for _, name := range strings.Fields("id provider family label tags best_for min_seconds max_seconds default_seconds resolutions sizes ratios billing_strategy currency price_tiers supports_frames supports_combined_frames_and_references supports_media frame_ref_exclusive max_reference_images max_reference_audios max_reference_videos max_prompt_chars registry_revision_id") {
		require.Contains(t, fields, name)
	}
	require.Equal(t, proposed.id, fields["registry_revision_id"])
	_, err = gw.SubmitCCVideoJob(ctx, k, &CCVideoRequest{Model: model, Prompt: "waves", Size: "832x480", Seconds: 30, QuoteID: card.QuoteID})
	require.NoError(t, err)
	require.Equal(t, 1, repo.reservations)
	require.Equal(t, proposed.id, repo.job.RegistryRevision)
	require.Contains(t, string(repo.job.SpecSnapshot), sku.ID)
	j := repo.job
	require.NoError(t, VerifyRegistryReservation(ctx, nil, proposed.id, &j, k.Group, 1, accounts))
	other, err := candidateRegistry(proposed, dispatchProposal{Action: "delist_model", Video: &dispatchVideo{Model: old.models[CCVideoModel]}})
	require.NoError(t, err)
	installRegistry(other)
	require.NoError(t, VerifyRegistryReservation(ctx, nil, other.id, &j, k.Group, 1, accounts))
	removed, err := candidateRegistry(other, dispatchProposal{Action: "delist_model", Video: &dispatchVideo{Model: m}})
	require.NoError(t, err)
	installRegistry(removed)
	require.False(t, IsCCVideoModel(model))
	require.True(t, IsCCVideoServable(model))
	delisted, cooling := CCVideoUpstreamStatus(model)
	require.True(t, delisted)
	require.False(t, cooling)
	require.ErrorIs(t, VerifyRegistryReservation(ctx, nil, removed.id, &j, k.Group, 1, accounts), ErrCCQuoteChanged)
	gw.reconcileCCVideo(ctx)
	require.Equal(t, "archiving", repo.job.DeliveryPhase)
	require.True(t, gw.reconcileCCArchive(ctx))
	require.Equal(t, "archived", repo.job.DeliveryPhase)
	gw.reconcileCCVideo(ctx)
	require.Equal(t, "completed", repo.job.State)
	require.Equal(t, 1, repo.finishes)
	require.Equal(t, 1, posts)
	require.Positive(t, downloads)
}

func TestDispatchSwitchesAndProbeLedger(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	d := NewWorkerDispatchRuntime(db, nil)
	for _, op := range []string{"apply", "rollback", "probes"} {
		mock.ExpectQuery("SELECT .*dispatch_site_instance_id").WillReturnRows(sqlmock.NewRows([]string{"site", "writes", "l1", "revision", "version"}).AddRow("site", false, true, "rev", 1))
		_, err = d.Execute(t.Context(), op, nil, nil)
		require.EqualError(t, err, "DISPATCH_WRITES_DISABLED")
		require.Equal(t, 403, err.(*DispatchError).Status)
	}
	for _, field := range []string{"url", "account_id", "headers", "raw_body"} {
		_, err = d.probe(t.Context(), []byte(`{"`+field+`":"forbidden"}`))
		require.EqualError(t, err, "INVALID_REQUEST")
	}
	for _, b := range []probeBudget{{Daily: 9.9}, {Family: 2.9}, {Model: 1.4}} {
		_, err = b.reserve(.11, 1)
		require.EqualError(t, err, "PROBE_BUDGET_EXCEEDED")
		require.Equal(t, 429, err.(*DispatchError).Status)
	}
	b := dispatchProbe{Key: "new", Model: "seedance-2.6", SKU: "cc-sd2.6-480", Hash: "hash", Kind: "video_smoke", Cap: 1}
	for _, dup := range []bool{true, false} {
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT value='true'.*FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"enabled"}).AddRow(true))
		rows := sqlmock.NewRows([]string{"key", "hash", "response"})
		if dup {
			rows.AddRow("other", "other", `{"status":"passed","raw_body":"secret"}`)
		}
		mock.ExpectQuery("SELECT idempotency_key.*24 hours.*FOR UPDATE").WithArgs(b.Key, b.Model, b.SKU, b.Hash, b.Kind).WillReturnRows(rows)
		if !dup {
			mock.ExpectQuery("SELECT COALESCE.*bool_and.*LIMIT 2").WillReturnRows(sqlmock.NewRows([]string{"day", "family", "model", "cool"}).AddRow(0, 0, 0, true))
		}
		mock.ExpectRollback()
		res, e := d.reserveProbe(t.Context(), b, "seedance", .9)
		if dup {
			require.NoError(t, e)
			require.True(t, res.Idempotent)
			raw, _ := json.Marshal(res)
			require.NotContains(t, string(raw), "secret")
		} else {
			require.EqualError(t, e, "PROBE_FAMILY_COOLDOWN")
		}
	}
	require.NoError(t, mock.ExpectationsWereMet())
}
func TestDispatchPlanApplyGuards(t *testing.T) {
	rev := dispatchRevisions{ID: "registry", Version: 3, Groups: map[string]int64{"1:model": 5}}
	i := dispatchIdentity{Site: "site", Writes: true, L1: true, Revision: rev.ID, Version: rev.Version}
	p := dispatchPlan{ID: "plan", Hash: "hash", Site: i.Site, Eligible: true, Dry: true, Expires: time.Now().Add(time.Minute), Revisions: rev, Gate: gateFor([]dispatchProcess{{Capability: 1}}, 1)}
	saved := savedDispatchPlan{Plan: p, Proposal: dispatchProposal{Proposal: "proposal", Requested: "l1", Domain: "video.cc"}}
	b := dispatchApply{Proposal: "proposal", PlanID: p.ID, PlanHash: p.Hash, Execution: "l1", Expected: rev, Domain: "video.cc"}
	require.NoError(t, checkApply(b, i, saved, p))
	live := p
	live.Denials = []string{"MANUAL_OWNED_CARD"}
	require.EqualError(t, checkApply(b, i, saved, live), "MANUAL_OWNED_CARD")
	live = p
	live.Revisions.Groups = map[string]int64{"1:model": 6}
	require.EqualError(t, checkApply(b, i, saved, live), "REVISION_CONFLICT")
	live = p
	live.Gate = gateFor([]dispatchProcess{{Capability: 1}, {ID: "worker", Capability: 0}}, 1)
	require.Len(t, live.Gate.Lagging, 1)
	require.EqualError(t, checkApply(b, i, saved, live), "CAPABILITY_GATE_BLOCKED")
	llm := dispatchProposal{Action: "update_llm_default_price", LLM: &dispatchLLM{Model: "test-model", Input: 2, Output: 5, Markup: .8}}
	plan := dispatchPlan{Margin: dispatchMap{}}
	plan.checkLLM(llm)
	require.False(t, plan.Eligible)
	require.Contains(t, plan.Denials, "llm_requires_l2")
	require.InDelta(t, .8/1.8, plan.Margin["profit_min_margin"], 1e-9)
	llm.LLM.Groups = []dispatchProfit{{Group: 1, Buffer: .6}}
	plan.checkLLM(llm)
	require.Contains(t, plan.Blockers, "invalid_profit_min_margin")
}

type testRedisDispatchPubSub struct{ rdb *redis.Client }

func (p testRedisDispatchPubSub) Publish(ctx context.Context, channel, payload string) error {
	return p.rdb.Publish(ctx, channel, payload).Err()
}
func (p testRedisDispatchPubSub) SetNX(ctx context.Context, key string, value any, ttl time.Duration) (bool, error) {
	return p.rdb.SetNX(ctx, key, value, ttl).Result()
}
func (p testRedisDispatchPubSub) Subscribe(ctx context.Context, channels ...string) (<-chan string, func() error) {
	ps := p.rdb.Subscribe(ctx, channels...)
	out := make(chan string, 16)
	go func() {
		defer close(out)
		for msg := range ps.Channel() {
			if msg != nil {
				out <- msg.Channel
			}
		}
	}()
	return out, ps.Close
}

func TestDispatchBroadcastPricingAndQuarantine(t *testing.T) {
	ctx := t.Context()
	srv := miniredis.RunT(t)
	c := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	defer func() { _ = c.Close() }()
	pubsub := testRedisDispatchPubSub{rdb: c}
	d := NewWorkerDispatchRuntime(nil, pubsub)
	sub := c.Subscribe(ctx, "video_registry_changed", "pricing_overrides_changed")
	defer func() { _ = sub.Close() }()
	_, err := sub.Receive(ctx)
	require.NoError(t, err)
	for _, ch := range []string{registryChanged, pricingChanged} {
		d.broadcast(ctx, ch)
		m, e := sub.ReceiveMessage(ctx)
		require.NoError(t, e)
		require.Equal(t, ch, m.Channel)
	}
	require.True(t, d.ClaimNonce(ctx, "nonce"))
	require.False(t, NewWorkerDispatchRuntime(nil, pubsub).ClaimNonce(ctx, "nonce"))
	srv.FastForward(5 * time.Minute)
	require.True(t, d.ClaimNonce(ctx, "nonce"))
	table := &PricingService{}
	billing := &BillingService{pricingService: table}
	table.SetDynamicPricingOverrides(map[string]CustomModelPricingEntry{"x": {Model: "x", InputPrice: 1}}, 7)
	frozen := billing.freezePricing(ctx)
	table.SetDynamicPricingOverrides(nil, 7)
	async := CopyPricingTable(context.Background(), frozen)
	require.Contains(t, billing.requestTable(async).pricingData, "x")
	require.NotContains(t, table.pricingData, "x")
	require.Less(t, PricingTableRevision(async), PricingTableRevision(billing.freezePricing(ctx)))
	resetCCVideoCatalogForTest(t)
	sku := currentRegistry().skus[CCVideoModel][0]
	sku.UpstreamCost *= 2
	require.True(t, ccPriceAnomaly(sku, 0))
	require.True(t, ccPriceAnomaly(sku, sku.UpstreamCost/2))
	applyCCVideoCatalogSnapshot(&ccCatalogSnapshot{ActiveSKUs: map[string][]ccSKU{CCVideoModel: {sku}}})
	require.False(t, slices.ContainsFunc(ccActiveSKUs(CCVideoModel), func(s ccSKU) bool { return s.ID == sku.ID }))
}

func expectSeedRead(mock sqlmock.Sqlmock) {
	raw, _ := json.Marshal(compiledSeed.payload)
	mock.ExpectQuery("SELECT payload,sha256,required_capability").WithArgs(seedRevision).WillReturnRows(sqlmock.NewRows([]string{"payload", "hash", "cap"}).AddRow(raw, ccHash(compiledSeed.payload), RegistryCapability))
}
func expectLegacyLease(mock sqlmock.Sqlmock) {
	mock.ExpectExec("LOCK TABLE dispatch_leases").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT holder_id,fencing_token").WillReturnRows(sqlmock.NewRows([]string{"holder", "token", "valid"}))
}
func expectPublicationStatus(mock sqlmock.Sqlmock, status string) {
	mock.ExpectQuery("WITH done AS").WithArgs("site", sqlmock.AnyArg(), status).WillReturnRows(sqlmock.NewRows([]string{"done"}).AddRow(true))
}
func TestDispatchRollbackReadbackCompensation(t *testing.T) {
	start := currentRegistry()
	defer installRegistry(start)
	parent := compiledSeed
	latest, e := candidateRegistry(parent, dispatchProposal{Action: "delist_model", Video: &dispatchVideo{Model: parent.models[CCVideoModel]}})
	require.NoError(t, e)
	installRegistry(latest)
	db, mock, e := sqlmock.New()
	require.NoError(t, e)
	defer db.Close()
	d := NewWorkerDispatchRuntime(db, nil)
	exec := func(s string) { mock.ExpectExec(s).WillReturnResult(sqlmock.NewResult(0, 1)) }
	activateRevision := func(r *registrySnapshot, prev string, version int64) {
		exec("UPDATE video_model_registry_models SET status")
		for range r.payload.Models {
			exec("INSERT INTO video_model_registry_models")
		}
		mock.ExpectExec("UPDATE video_model_registry_pointer").WithArgs(r.id, version, prev).WillReturnResult(sqlmock.NewResult(0, 1))
		exec("INSERT INTO video_studio_price_directory")
	}
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT pointer_version .*FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(2))
	exec("SELECT key FROM settings")
	mock.ExpectQuery("SELECT .*dispatch_site_instance_id").WillReturnRows(sqlmock.NewRows([]string{"site", "writes", "l1", "revision", "version"}).AddRow("site", true, false, latest.id, 2))
	mock.ExpectQuery("SELECT request_hash,response_json").WillReturnRows(sqlmock.NewRows([]string{"hash", "response"}))
	mock.ExpectQuery("SELECT COALESCE.*parent_id.*WHERE id").WillReturnRows(sqlmock.NewRows([]string{"parent"}).AddRow(parent.id))
	expectSeedRead(mock)
	mock.ExpectQuery("SELECT g.id,g.name.*FOR UPDATE OF g").WillReturnRows(sqlmock.NewRows([]string{"group"}))
	mock.ExpectQuery("SELECT COALESCE.*dispatch_publications").WillReturnRows(sqlmock.NewRows([]string{"parent", "before", "after"}).AddRow(parent.id, `{}`, `{}`))
	mock.ExpectQuery("SELECT process_id,slot").WillReturnRows(sqlmock.NewRows([]string{"id", "slot", "version", "capability", "last"}).AddRow("worker", "worker", "v2", RegistryCapability, time.Now()))
	activateRevision(parent, latest.id, 2)
	exec("INSERT INTO dispatch_idempotency")
	expectLegacyLease(mock)
	mock.ExpectCommit()
	mock.ExpectQuery("SELECT active_revision_id,pointer_version").WillReturnError(io.ErrUnexpectedEOF)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT active_revision_id,pointer_version FROM .*FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"revision", "version"}).AddRow(parent.id, 3))
	activateRevision(latest, parent.id, 3)
	exec("INSERT INTO dispatch_idempotency")
	expectPublicationStatus(mock, publicationRolledBack)
	mock.ExpectCommit()
	mock.ExpectQuery("SELECT active_revision_id,pointer_version").WillReturnRows(sqlmock.NewRows([]string{"id", "version"}).AddRow(latest.id, 4))
	_, e = d.apply(t.Context(), "rollback", dispatchApply{Site: "site", Domain: "video.cc", Key: "retry", Reason: "audit"})
	require.NoError(t, mock.ExpectationsWereMet())
	require.EqualError(t, e, "APPLY_VERIFY_ROLLBACK")
	require.Equal(t, latest.id, currentRegistry().id)
	require.EqualValues(t, 4, currentRegistry().version)
}
func TestDispatchPlanChecksActualRoutes(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	r := currentRegistry()
	m := r.models[CCVideoModel]
	k, accounts := ccTestCard(m.ID)
	g := dispatchGroup{ID: k.Group.ID, Allow: k.Group.ModelAllowlist, Cards: k.Group.ModelPricing, Factor: 1, Revision: 3}
	u := dispatchUpdate{Group: g.ID, Owner: "dispatch", Action: "keep", Tiers: tiersOf(g.card(m.ID))}
	require.True(t, dispatchRouteOK(t.Context(), r, m, g, u, accounts))
	require.False(t, dispatchRouteOK(t.Context(), r, m, g, u, nil))
	g.Factor = .01
	require.False(t, dispatchRouteOK(t.Context(), r, m, g, u, accounts))
	after := patchDispatchGroup(g, m, u)
	require.Equal(t, "dispatch", after.card(m.ID).ManagedBy)
	require.EqualValues(t, 4, after.card(m.ID).PricingRevision)
	require.Empty(t, g.card(m.ID).ManagedBy)
	m.MaxSeconds = 121
	require.Error(t, validateCCSpec(m))
	m = r.models[CCVideoModel]
	m.ProtocolAdapter = "unsupported"
	require.Error(t, validateCCSpec(m))
}

type dispatchSettingsFake struct {
	SettingRepository
	raw string
}

func (f *dispatchSettingsFake) GetValue(_ context.Context, key string) (string, error) {
	if key == SettingKeyCustomModelPricingDefaults {
		return f.raw, nil
	}
	return "", ErrSettingNotFound
}
func TestDispatchPricingReloadFromSettingRevision(t *testing.T) {
	db, mock, e := sqlmock.New()
	require.NoError(t, e)
	defer db.Close()
	fake := &dispatchSettingsFake{raw: `{"dyn":{"model":"dyn","currency":"USD","input_price":0.002}}`}
	settings := &SettingService{settingRepo: fake}
	prices := &PricingService{}
	settings.SetCustomModelPricingChangeHook(prices.SetDynamicPricingOverrides)
	d := NewDispatchRuntime(db, nil, settings, nil)
	at := time.Now()
	reload := func(force bool) {
		mock.ExpectQuery("SELECT updated_at FROM settings").WithArgs(SettingKeyCustomModelPricingDefaults).WillReturnRows(sqlmock.NewRows([]string{"updated_at"}).AddRow(at))
		d.reloadPricing(t.Context(), force)
	}
	reload(false)
	require.Contains(t, prices.pricingData, "dyn")
	version := prices.tableRevision
	fake.raw = `{}`
	reload(false)
	require.Equal(t, version, prices.tableRevision)
	require.Contains(t, prices.pricingData, "dyn")
	reload(true)
	require.NotContains(t, prices.pricingData, "dyn")
	require.Greater(t, prices.tableRevision, version)
	at = at.Add(time.Second)
	fake.raw = `{"dyn":{"model":"dyn","currency":"USD","input_price":0.003}}`
	reload(false)
	require.Contains(t, prices.pricingData, "dyn")
	require.NoError(t, mock.ExpectationsWereMet())
}
