//go:build unit

package service

import (
	"database/sql/driver"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func lifecyclePlaza(t *testing.T) (*ModelPlazaMediaService, *Group) {
	t.Helper()
	resetCCVideoCatalogForTest(t)
	old := currentRegistry()
	installRegistry(compiledSeed)
	t.Cleanup(func() { installRegistry(old) })
	g := &Group{ID: 50, Name: "视频", Platform: PlatformOpenAI, Status: StatusActive, SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true, RateMultiplier: 1,
		ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{CCVideoModel}},
		ModelPricing:   []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{CCVideoModel}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY, Intervals: []PricingInterval{{TierLabel: "480p", PerRequestPrice: ptrF64(.4)}}}}}
	a := &Account{ID: 262, GroupIDs: []int64{50}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"base_url": CCVideoOrigin, "api_key": "fixture"}, Extra: map[string]any{"openai_cc_video_supported": true}}
	cfg := &config.Config{Gateway: config.GatewayConfig{VideoStudioEnabled: true, CCVideoEnabled: true, CCVideoGroupID: 50, VideoStudioUnifiedGroupID: 50}}
	gw := &OpenAIGatewayService{cfg: cfg, accountRepo: &mediaPlazaTestAccountRepo{accounts: map[int64]*Account{a.ID: a}}}
	return NewModelPlazaMediaService(&mediaPlazaTestGroupRepo{groups: map[int64]*Group{50: g}}, NewSettingService(&mediaStudioPolicyMemory{}, cfg), gw, nil, nil, nil, nil, cfg), g
}

func readLifecyclePlaza(t *testing.T, s *ModelPlazaMediaService, availability string) (MediaPlazaModel, string) {
	t.Helper()
	c, err := s.Project(t.Context(), nil, false, nil)
	require.NoError(t, err)
	data, err := json.Marshal(c)
	require.NoError(t, err)
	for _, term := range []string{"upstream", "上游", "冷却", "cooling", "channel", "relay", "渠道", "代理"} {
		require.NotContains(t, strings.ToLower(string(data)), term)
	}
	if availability == "" {
		require.Empty(t, c.Groups)
		return MediaPlazaModel{}, c.Revision
	}
	require.Len(t, c.Groups, 1)
	require.Len(t, c.Groups[0].Models, 1)
	m := c.Groups[0].Models[0]
	require.Equal(t, CCVideoModel, m.ID)
	require.Equal(t, availability, m.Availability)
	if availability == "available" {
		require.NotNil(t, m.Example)
	} else {
		require.Nil(t, m.Example)
	}
	if availability == "delisted" {
		require.Nil(t, m.Pricing.Tiers)
		require.Empty(t, m.Official)
	}
	return m, c.Revision
}

func TestModelPlazaAndPublicCatalogRecommendVisibleSeedance(t *testing.T) {
	s, g := lifecyclePlaza(t)
	r := seedanceTestRegistry(t, "seedance-2.6-jm", "seedance-2.6-flash", "seedance-2.6", "seedance-2.7")
	installRegistry(r)
	applyCCVideoCatalogSnapshot(freshCCFixture(r))
	for _, id := range []string{"seedance-2.6-jm", "seedance-2.6-flash", "seedance-2.6", "seedance-2.7"} {
		g.ModelAllowlist.Models = append(g.ModelAllowlist.Models, id)
		card := g.ModelPricing[0]
		card.Models = []string{id}
		g.ModelPricing = append(g.ModelPricing, card)
	}
	for _, sku := range r.skus["seedance-2.7"] {
		markCCUpstreamModelCooldown(sku.ID, time.Hour)
	}
	items, err := s.projectVideoGroupAt(t.Context(), g, MediaStudioPolicy{}, r, time.Now())
	require.NoError(t, err)
	want := []string{"seedance-2.7", "seedance-2.6", "seedance-2.6-flash", "seedance-2.6-jm", CCVideoModel}
	require.Len(t, items, len(want))
	require.Equal(t, MediaPlazaAvailabilityTemporarilyUnavailable, items[0].model.Availability)
	for i, item := range items {
		require.Equal(t, want[i], item.model.ID)
		require.Equal(t, i == 1, item.model.Recommended, item.model.ID)
	}
	catalog := &ForkModelCatalogService{openAIGateway: s.openAIGateway, mediaService: s}
	public := catalog.buildPublicVideoModels(t.Context(), []*Group{g}, MediaStudioPolicy{}, PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 7.2})
	require.Len(t, public, len(want)-1)
	for i, item := range public {
		require.Equal(t, want[i+1], item.ID)
		require.Equal(t, i == 0, item.Recommended, item.ID)
	}
}

func TestModelPlazaMediaTemporaryRecoveryAndRegistryFence(t *testing.T) {
	s, g := lifecyclePlaza(t)
	_, rev := readLifecyclePlaza(t, s, "available")
	for _, sku := range currentRegistry().skus[CCVideoModel] {
		markCCUpstreamModelCooldown(sku.ID, time.Hour)
	}
	m, paused := readLifecyclePlaza(t, s, "temporarily_unavailable")
	require.NotEmpty(t, m.Limits.Resolutions)
	require.NotEmpty(t, m.Pricing.Tiers)
	require.NotEqual(t, rev, paused)
	for _, sku := range currentRegistry().skus[CCVideoModel] {
		markCCUpstreamModelCooldown(sku.ID, -time.Second)
	}
	readLifecyclePlaza(t, s, "available")
	applyCCVideoCatalogSnapshot(&ccCatalogSnapshot{SyncedAt: time.Now().UTC(), ActiveSKUs: map[string][]ccSKU{}})
	readLifecyclePlaza(t, s, "temporarily_unavailable")
	setCCVideoCatalogSnapshotForTest(t, ccPricingFixture)
	_, recovered := readLifecyclePlaza(t, s, "available")
	copy := *currentRegistry()
	copy.version++
	installRegistry(&copy)
	_, rev2 := readLifecyclePlaza(t, s, "available")
	require.NotEqual(t, recovered, rev2)
	copy2 := copy
	copy2.id = "remote-switch"
	installRegistry(&copy2)
	_, rev3 := readLifecyclePlaza(t, s, "available")
	require.NotEqual(t, rev2, rev3)
	g.ModelPricing[0].Intervals[0].PerRequestPrice = ptrF64(.01)
	s.InvalidateCache()
	readLifecyclePlaza(t, s, "temporarily_unavailable")
}

func TestMediaStudioPolicyPlazaOverrides(t *testing.T) {
	s, _ := lifecyclePlaza(t)
	ctx := t.Context()
	readLifecyclePlaza(t, s, "available")
	change := MediaStudioPolicyChange{ExpectedRevision: mediaStudioPolicyRevision(""), Kind: MediaStudioVideo, Model: CCVideoModel}
	for _, bad := range []MediaStudioModelPolicy{{PlazaStatus: "paused"}, {ReplacementModel: "Bad Model"}, {ReplacementModel: strings.ToUpper(CCVideoModel)}, {PlazaNoticeUntil: "2026-02-29"}, {PlazaNoticeUntil: "2026-01-02T01:00:00Z"}} {
		bad.OfficialPrices = map[string]MediaStudioOfficialPrice{}
		change.Policy = bad
		_, err := s.settingService.UpdateMediaStudioPolicy(ctx, change)
		require.ErrorIs(t, err, ErrMediaStudioPolicyInvalid)
	}
	save := func(status, date string) MediaStudioPolicy {
		change.Policy = MediaStudioModelPolicy{PlazaStatus: status, ReplacementModel: "seedance-2.6", PlazaNoticeUntil: date, OfficialPrices: map[string]MediaStudioOfficialPrice{}}
		snap, err := s.settingService.UpdateMediaStudioPolicy(ctx, change)
		require.NoError(t, err)
		change.ExpectedRevision = snap.Revision
		return snap.Models
	}
	p := save("delisted", "2099-12-31")
	m, _ := readLifecyclePlaza(t, s, "delisted")
	require.Equal(t, "seedance-2.6", m.ReplacementModel)
	require.Equal(t, "2099-12-31T23:59:59Z", m.PlazaNoticeUntil)
	require.Empty(t, p.VideoCatalogue([]VideoStudioModel{studioModel(CCVideoModel)}))
	require.True(t, IsCCVideoServable(CCVideoModel))
	end := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	require.NotEqual(t, plazaVideoRevision(currentRegistry(), p, end.Add(-time.Nanosecond)), plazaVideoRevision(currentRegistry(), p, end))
	save("delisted", "2000-01-01")
	readLifecyclePlaza(t, s, "")
	p = save("hidden", "")
	readLifecyclePlaza(t, s, "")
	require.Len(t, p.VideoCatalogue([]VideoStudioModel{studioModel(CCVideoModel)}), 1)
	save("auto", "")
	readLifecyclePlaza(t, s, "available")
}

type lifecycleArg func(driver.Value) bool

func (f lifecycleArg) Match(v driver.Value) bool { return f(v) }

func expectLifecycleValidation(mock sqlmock.Sqlmock) {
	mock.ExpectQuery("SELECT process_id,slot").WillReturnRows(sqlmock.NewRows([]string{"id", "slot", "version", "capability", "last"}).AddRow("api", "blue", "v2", RegistryCapability, time.Now()))
	mock.ExpectQuery("SELECT count.*dispatch_idempotency").WillReturnRows(sqlmock.NewRows([]string{"count", "recent"}).AddRow(0, false))
}

func TestDispatchDelistPlanDelayedApplyAndPlaza(t *testing.T) {
	s, g := lifecyclePlaza(t)
	setCCVideoCatalogSnapshotForTest(t, `{"success":true,"data":[{"model_name":"cc-kling-4.5-480","model_price":0.16,"enable_groups":["default"]}]}`)
	g.ModelAllowlist.Models = nil
	ctx := t.Context()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	d := &DispatchRuntime{db: db, publish: &MediaPublishService{}}
	i := dispatchIdentity{Site: "site", Writes: true, L1: true, Revision: seedRevision, Version: 1}
	days := 7
	v := &dispatchVideo{Model: compiledSeed.models[CCVideoModel], Updates: []dispatchUpdate{}, Dry: true, ReplacementModel: "seedance-2.6", PlazaNoticeDays: &days}
	b := dispatchProposal{Proposal: "proposal", Site: i.Site, Required: 1, Domain: "video.cc", Requested: "l2", Action: "delist_model", Video: v}
	expectLifecycleValidation(mock)
	blocked, _, err := d.publish.dispatchPlan(ctx, db, i, compiledSeed, b, map[int64]dispatchGroup{50: {ID: 50, Managed: true, Allow: GroupModelAllowlist{Enabled: true, Models: []string{CCVideoModel}}}})
	require.NoError(t, err)
	require.Contains(t, blocked.Blockers, "unreviewed_group_impact")
	expectSeedRead(mock)
	groups := func() { mock.ExpectQuery("SELECT g.id,g.name").WillReturnRows(sqlmock.NewRows([]string{"group"})) }
	exec := func(q string) { mock.ExpectExec(q).WillReturnResult(sqlmock.NewResult(0, 1)) }
	groups()
	expectLifecycleValidation(mock)
	var saved string
	mock.ExpectExec("INSERT INTO dispatch_idempotency").WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), lifecycleArg(func(v driver.Value) bool { saved = v.(string); return true })).WillReturnResult(sqlmock.NewResult(1, 1))
	raw, err := json.Marshal(b)
	require.NoError(t, err)
	result, err := d.plan(ctx, i, raw)
	require.NoError(t, err)
	plan := result.(dispatchPlan)
	require.True(t, plan.Dry)
	require.False(t, plan.Eligible)
	require.Contains(t, plan.Denials, "delist_requires_l2")
	require.Equal(t, "L2", plan.Risk)
	// Replay the actual saved JSON and feed the generated revision back through
	// refresh rather than installing a precomputed candidate in the test.
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT pointer_version .*FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(1))
	exec("SELECT key FROM settings")
	mock.ExpectQuery("SELECT .*dispatch_site_instance_id").WillReturnRows(sqlmock.NewRows([]string{"site", "writes", "l1", "revision", "version"}).AddRow(i.Site, true, true, seedRevision, 1))
	mock.ExpectQuery("SELECT request_hash,response_json").WillReturnRows(sqlmock.NewRows([]string{"hash", "response"}))
	expectSeedRead(mock)
	mock.ExpectQuery("SELECT response_json FROM dispatch_idempotency").WillReturnRows(sqlmock.NewRows([]string{"response"}).AddRow(saved))
	groups()
	expectLifecycleValidation(mock)
	pointer := sqlmock.NewRows([]string{"id", "version"})
	revision := sqlmock.NewRows([]string{"payload", "sha", "cap"})
	var payload string
	mock.ExpectExec("INSERT INTO video_model_registry_revisions").WithArgs(
		lifecycleArg(func(v driver.Value) bool { pointer.AddRow(v, 2); return true }), seedRevision,
		lifecycleArg(func(v driver.Value) bool { payload = v.(string); return true }),
		lifecycleArg(func(v driver.Value) bool { revision.AddRow(payload, v, 2); return true }), 2, "dispatch").WillReturnResult(sqlmock.NewResult(1, 1))
	exec("UPDATE video_model_registry_models SET status")
	for range compiledSeed.payload.Models {
		exec("INSERT INTO video_model_registry_models.*replacement_model,delisted_at,plaza_notice_until")
	}
	exec("UPDATE video_model_registry_pointer")
	exec("INSERT INTO video_studio_price_directory")
	exec("INSERT INTO dispatch_publications")
	exec("INSERT INTO dispatch_idempotency")
	expectLegacyLease(mock)
	mock.ExpectCommit()
	mock.ExpectQuery("SELECT active_revision_id,pointer_version").WillReturnRows(pointer)
	mock.ExpectQuery("SELECT payload,sha256,required_capability").WillReturnRows(revision)
	mock.ExpectQuery("SELECT EXISTS.*video_model_registry_pointer").WillReturnRows(sqlmock.NewRows([]string{"matches"}).AddRow(true))
	expectPublicationStatus(mock, publicationVerified)
	time.Sleep(2 * time.Millisecond)
	approved := time.Now().UTC()
	_, err = d.apply(ctx, "apply", dispatchApply{Key: "apply", Site: i.Site, Domain: b.Domain, Proposal: b.Proposal, PlanID: plan.ID, PlanHash: plan.Hash, Execution: "l2_approved", Approval: dispatchApproval{Channel: "feishu", Approver: "admin", At: approved, Action: "approve"}, Expected: plan.Revisions, Video: v})
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
	r := currentRegistry()
	spec := r.models[CCVideoModel]
	require.Equal(t, plan.SpecHash, spec.SpecSHA256)
	require.NotNil(t, spec.DelistedAt)
	require.False(t, spec.DelistedAt.Before(approved))
	require.Equal(t, spec.DelistedAt.AddDate(0, 0, days), *spec.PlazaNoticeUntil)
	m, _ := readLifecyclePlaza(t, s, "delisted")
	require.Equal(t, v.ReplacementModel, m.ReplacementModel)
	require.NotEmpty(t, m.DelistedAt)
	require.True(t, IsCCVideoServable(m.ID))
	require.False(t, IsCCVideoModel(m.ID))
	readiness, err := (&MediaPublishService{cfg: s.cfg, settingService: s.settingService, groupRepo: s.groupRepo}).Readiness(ctx, "video", "")
	require.NoError(t, err)
	require.True(t, slices.ContainsFunc(readiness.Items, func(item MediaPublishReadinessItem) bool {
		return item.Model == m.ID && item.RegistryStatus == "delisted"
	}))
	require.True(t, slices.ContainsFunc(MediaStudioVideoAdminConfig(s.cfg).Models, func(x MediaStudioAdminVideoModel) bool {
		return x.ID == m.ID && x.RegistryStatus == "delisted" && !x.DispatchEnabled
	}))
	require.NotEqual(t, plazaVideoRevision(r, MediaStudioPolicy{}, approved), plazaVideoRevision(r, MediaStudioPolicy{}, *spec.PlazaNoticeUntil))
	items, err := s.projectVideoGroupAt(ctx, g, MediaStudioPolicy{}, r, *spec.PlazaNoticeUntil)
	require.NoError(t, err)
	require.Empty(t, items)
	manual := MediaStudioPolicy{Video: map[string]MediaStudioModelPolicy{m.ID: {PlazaStatus: "delisted", ReplacementModel: "seedance-3.0"}}}
	items, err = s.projectVideoGroupAt(ctx, g, manual, r, *spec.PlazaNoticeUntil)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "seedance-3.0", items[0].model.ReplacementModel)
	manual.Video[m.ID] = MediaStudioModelPolicy{PlazaStatus: "hidden"}
	items, err = s.projectVideoGroupAt(ctx, g, manual, r, approved)
	require.NoError(t, err)
	require.Empty(t, items)
	other := *g
	other.ID = 51
	other.ModelAllowlist.Models = []string{MuseVideoModel}
	items, err = s.projectVideoGroupAt(ctx, &other, MediaStudioPolicy{}, r, approved)
	require.NoError(t, err)
	require.Empty(t, items)
	restored, err := candidateRegistry(r, dispatchProposal{Action: "restore_model", Video: &dispatchVideo{Model: spec}})
	require.NoError(t, err)
	require.Equal(t, compiledSeed.models[m.ID], restored.models[m.ID])
}

func TestDispatchDelistValidationAndSpecCompatibility(t *testing.T) {
	m := compiledSeed.models[CCVideoModel]
	before := m.SpecSHA256
	m.SpecSHA256 = ""
	require.Equal(t, before, ccHash([]any{m, compiledSeed.skus[m.ID]}))
	v := &dispatchVideo{Model: m}
	_, err := candidateRegistry(compiledSeed, dispatchProposal{Action: "update_price", Video: v})
	require.NoError(t, err)
	b := dispatchProposal{Action: "delist_model", Video: v}
	r, err := candidateRegistry(compiledSeed, b)
	require.NoError(t, err)
	spec := r.models[m.ID]
	require.Equal(t, 14*24*time.Hour, spec.PlazaNoticeUntil.Sub(*spec.DelistedAt))
	for _, days := range []int{-1, 0, 90, 91} {
		v.PlazaNoticeDays = &days
		r, err = candidateRegistry(compiledSeed, b)
		if days < 0 || days > 90 {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, days == 0, r.models[m.ID].PlazaNoticeUntil == nil)
	}
	v.PlazaNoticeDays = nil
	for _, id := range []string{m.ID, "bad id"} {
		v.ReplacementModel = id
		_, err = candidateRegistry(compiledSeed, b)
		require.Error(t, err)
	}
}
