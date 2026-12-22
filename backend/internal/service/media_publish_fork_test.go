//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

type publishTestAuthCache struct {
	APIKeyAuthCacheInvalidator
	events     *[]string
	groupCalls []int64
}

func (c *publishTestAuthCache) InvalidateAuthCacheByGroupID(_ context.Context, groupID int64) {
	c.groupCalls = append(c.groupCalls, groupID)
	if c.events != nil {
		*c.events = append(*c.events, "invalidate_group:"+formatInt64(groupID))
	}
}

func formatInt64(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

type publishTestRepo struct {
	groupRepo   *mediaPlazaTestGroupRepo
	accountRepo *mediaPlazaTestAccountRepo
	settingRepo *mediaPlazaTestSettingRepo
	dbCheckFn   func(model string) MediaPublishDBConstraintCheck
	minRate     *float64
	events      *[]string
	failApply   error
	applyCount  int
	lastTxInput MediaPublishApplyTxInput
}

func (r *publishTestRepo) CheckVideoDBConstraints(_ context.Context, model string) (MediaPublishDBConstraintCheck, error) {
	if r.dbCheckFn != nil {
		return r.dbCheckFn(model), nil
	}
	return MediaPublishDBConstraintCheck{Supported: true, VideoJobsOK: true, CCJobsOK: true}, nil
}

func (r *publishTestRepo) MinUserGroupRate(_ context.Context, _ int64) (*float64, error) {
	return r.minRate, nil
}

func (r *publishTestRepo) ListGroupAccountIDs(_ context.Context, groupID int64) ([]int64, error) {
	var ids []int64
	for id, a := range r.accountRepo.accounts {
		if a != nil && slices.Contains(a.GroupIDs, groupID) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

func (r *publishTestRepo) ApplyPublishAtomic(_ context.Context, in MediaPublishApplyTxInput) error {
	r.applyCount++
	r.lastTxInput = in
	if r.events != nil {
		*r.events = append(*r.events, "tx_apply_and_outbox")
	}
	if r.failApply != nil {
		return r.failApply
	}
	now := time.Now().UTC().Add(time.Second)

	// Verify CAS timestamps first before mutating anything (atomic semantics).
	if in.Group != nil {
		g := r.groupRepo.groups[in.Group.GroupID]
		if g == nil {
			return ErrGroupNotFound
		}
		if !g.UpdatedAt.UTC().Truncate(time.Microsecond).Equal(in.Group.ExpectedUpdatedAt.UTC().Truncate(time.Microsecond)) {
			return ErrMediaPublishConflict
		}
	}
	for _, ap := range in.Accounts {
		a := r.accountRepo.accounts[ap.AccountID]
		if a == nil {
			return ErrAccountNotFound
		}
		if !a.UpdatedAt.UTC().Truncate(time.Microsecond).Equal(ap.ExpectedUpdatedAt.UTC().Truncate(time.Microsecond)) {
			return ErrMediaPublishConflict
		}
	}
	if in.Policy != nil {
		cur := r.settingRepo.values[mediaStudioPolicySetting]
		if cur != in.Policy.ExpectedRaw {
			return ErrMediaPublishConflict
		}
	}

	// Commit mutations mirroring jsonb_set / key deletion on credentials.model_mapping.
	if in.Group != nil {
		g := r.groupRepo.groups[in.Group.GroupID]
		if in.Group.UpdateAllowlist {
			g.ModelAllowlist = in.Group.NewAllowlist
		}
		if in.Group.UpdateModelPricing {
			g.ModelPricing = in.Group.NewModelPricing
		}
		if in.Group.UpdateVideoModelPrices {
			g.VideoModelPrices = in.Group.NewVideoModelPrices
		}
		g.UpdatedAt = now
	}
	for _, ap := range in.Accounts {
		a := r.accountRepo.accounts[ap.AccountID]
		if a.Credentials == nil {
			a.Credentials = map[string]any{}
		}
		if ap.DeleteModelMapping {
			delete(a.Credentials, "model_mapping")
		} else {
			a.Credentials["model_mapping"] = ap.NewModelMapping
		}
		a.UpdatedAt = now
	}
	if in.Policy != nil {
		r.settingRepo.values[mediaStudioPolicySetting] = in.Policy.NewRaw
	}
	return nil
}

type publishTestSchedulerCache struct {
	SchedulerCache
	events *[]string
}

func (c *publishTestSchedulerCache) SetAccount(_ context.Context, account *Account) error {
	if account != nil {
		*c.events = append(*c.events, fmt.Sprintf("sync_scheduler_snapshot:%d", account.ID))
	}
	return nil
}

type publishHarness struct {
	svc            *MediaPublishService
	repo           *publishTestRepo
	groupRepo      *mediaPlazaTestGroupRepo
	accountRepo    *mediaPlazaTestAccountRepo
	settingRepo    *mediaPlazaTestSettingRepo
	settingSvc     *SettingService
	authCache      *publishTestAuthCache
	schedulerCache *publishTestSchedulerCache
	events         []string
}

func newPublishHarness(t *testing.T) *publishHarness {
	t.Helper()
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	imgPrice := 0.25
	ttsPrice := 120.0
	g45 := &Group{
		ID: 45, Name: "生图钱包", Platform: PlatformOpenAI, Status: StatusActive,
		SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true, AllowBatchImageGeneration: true,
		RateMultiplier: 1.0, ImagePrice1K: &imgPrice,
		ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"gpt-image-2"}},
		UpdatedAt:      t0,
	}
	g50 := &Group{
		ID: 50, Name: "统一视频", Platform: PlatformOpenAI, Status: StatusActive,
		SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true,
		RateMultiplier: 1.0,
		ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{CCVideoModel}},
		ModelPricing: []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{CCVideoModel}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY,
			Intervals: []PricingInterval{
				{TierLabel: "480p", PerRequestPrice: ptrF64(0.36)},
				{TierLabel: "720p", PerRequestPrice: ptrF64(0.55)},
				{TierLabel: "1080p", PerRequestPrice: ptrF64(0.85)},
			},
		}},
		UpdatedAt: t0,
	}
	g51 := &Group{
		ID: 51, Name: "配音钱包", Platform: PlatformComposite, Status: StatusActive,
		SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 1.0,
		AudioTTSPricePerMillionChars: &ttsPrice,
		ModelAllowlist:               GroupModelAllowlist{Enabled: true, Models: []string{"tts-1"}},
		UpdatedAt:                    t0,
	}
	g52 := &Group{
		ID: 52, Name: "视频创作聚合", Platform: PlatformComposite, Status: StatusActive,
		SubscriptionType: SubscriptionTypeStandard, IsExclusive: true, RateMultiplier: 1.0,
		UpdatedAt: t0,
	}

	ccAcct := &Account{
		ID: 262, Name: "cc-main", GroupIDs: []int64{50}, Concurrency: 4,
		Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{
			"base_url": CCVideoOrigin,
			"api_key":  "cc-secret",
			"model_mapping": map[string]any{
				"cc-sd2.5-480":    "cc-sd2.5-480",
				"custom-keep-key": "custom-keep-key",
				"non-string-meta": 42,
			},
		},
		Extra:     map[string]any{"openai_cc_video_supported": true},
		UpdatedAt: t0,
	}

	groupRepo := &mediaPlazaTestGroupRepo{groups: map[int64]*Group{45: g45, 50: g50, 51: g51, 52: g52}}
	accountRepo := &mediaPlazaTestAccountRepo{accounts: map[int64]*Account{262: ccAcct}}
	settingRepo := &mediaPlazaTestSettingRepo{values: map[string]string{
		mediaPublishConsoleEnabledSetting: "true",
		modelPlazaMediaProjectionSetting:  `{"enabled":true,"include_published_bundles":true}`,
		imageStudioWalletSetting:          `{"group_id":45,"account_ids":[3]}`,
		audioStudioWalletSetting:          `{"group_id":51,"account_ids":[]}`,
	}}
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			VideoStudioEnabled:        true,
			VideoStudioUnifiedGroupID: 50,
			CCVideoEnabled:            true,
		},
	}
	settingSvc := NewSettingService(settingRepo, cfg)
	graph := BundleGraph{
		Enabled:  true,
		MaxDepth: 2,
		Groups:   map[int64]*Group{45: g45, 50: g50, 51: g51, 52: g52},
		Bundles: map[int64]*VirtualBundle{
			52: {
				GroupID: 52, Name: "视频创作聚合", State: "published", Tier: "scenario_l2", Revision: 3,
				Published: []BundleRoute{
					{ID: 1, SlotKey: "video_studio", Capability: "video", Endpoint: "videos", MatchType: "any", TargetID: 50, Priority: 10, Enabled: true},
				},
			},
		},
	}
	apiKeySvc := &APIKeyService{apiKeyRepo: &mediaPlazaTestAPIKeyRepo{graph: graph}, groupRepo: groupRepo}

	h := &publishHarness{
		groupRepo:   groupRepo,
		accountRepo: accountRepo,
		settingRepo: settingRepo,
		settingSvc:  settingSvc,
	}
	h.authCache = &publishTestAuthCache{events: &h.events}
	h.schedulerCache = &publishTestSchedulerCache{events: &h.events}
	h.repo = &publishTestRepo{
		groupRepo:   groupRepo,
		accountRepo: accountRepo,
		settingRepo: settingRepo,
		events:      &h.events,
	}
	h.svc = NewMediaPublishService(h.repo, groupRepo, accountRepo, settingSvc, apiKeySvc, nil, nil, h.authCache, h.schedulerCache, nil, cfg)
	return h
}

func TestMediaPublish_StageLiveIdempotentAndUnlistLifecycle(t *testing.T) {
	h := newPublishHarness(t)

	// 1. STAGE: write pricing + sync explicit CC SKUs, keep out of allowlist => hidden on all 5 surfaces.
	stageReq := MediaPublishPlanRequest{
		Kind:    "video",
		Model:   CCVideoKling45Model,
		GroupID: 50,
		Phase:   MediaPublishPhaseStage,
		Pricing: &MediaPublishPricingInput{
			Currency: PricingCurrencyCNY,
			Tiers:    map[string]float64{"480p": 0.45, "1080p": 1.25},
		},
		Upstream: &MediaPublishUpstreamInput{
			AccountIDs: []int64{262},
			Mode:       MediaPublishUpstreamSyncExplicit,
		},
	}
	stagePlan, err := h.svc.Plan(t.Context(), stageReq)
	require.NoError(t, err)
	require.Empty(t, stagePlan.Blockers)
	require.NotEmpty(t, stagePlan.PlanID)
	require.False(t, stagePlan.Surfaces.APIGateway)
	require.False(t, stagePlan.Surfaces.WebStudio)
	require.False(t, stagePlan.Surfaces.CLI)
	require.False(t, stagePlan.Surfaces.ModelPlaza)
	require.Len(t, stagePlan.Surfaces.Bundles, 1)
	require.False(t, stagePlan.Surfaces.Bundles[0].Reachable)
	require.Equal(t, "leaf_allowlist", stagePlan.Surfaces.Bundles[0].Reason)

	stageRes, err := h.svc.Apply(t.Context(), MediaPublishApplyRequest{
		MediaPublishPlanRequest: stageReq,
		PlanID:                  stagePlan.PlanID,
		Confirm:                 true,
	})
	require.NoError(t, err)
	require.True(t, stageRes.Applied)
	require.False(t, stageRes.Noop)

	// Verify tx+outbox happened STRICTLY BEFORE scheduler snapshot sync and authCache invalidation (Low #6).
	require.Equal(t, []string{"tx_apply_and_outbox", "sync_scheduler_snapshot:262", "invalidate_group:50", "invalidate_group:52"}, h.events)
	require.Equal(t, []int64{50, 52}, stageRes.Invalidated)

	// H2: Raw credentials["model_mapping"] preserved unrelated string AND non-string keys, and kept api_key intact.
	rawMap, hasExplicit := rawAccountModelMapping(h.accountRepo.accounts[262])
	require.True(t, hasExplicit)
	require.Equal(t, "cc-sd2.5-480", rawMap["cc-sd2.5-480"])
	require.Equal(t, "custom-keep-key", rawMap["custom-keep-key"])
	require.EqualValues(t, 42, rawMap["non-string-meta"])
	require.Equal(t, "cc-secret", h.accountRepo.accounts[262].Credentials["api_key"])
	for _, sku := range ccActiveSKUs(CCVideoKling45Model) {
		require.Equal(t, sku.ID, rawMap[sku.ID])
	}
	require.False(t, h.groupRepo.groups[50].ModelAllowlist.Allows(CCVideoKling45Model))

	// H1: Saved policy raw JSON MUST NOT materialize code-seeded defaults (e.g. wan3.0-video / minimax/h3).
	rawPolicy := h.settingRepo.values[mediaStudioPolicySetting]
	require.NotContains(t, rawPolicy, GoodPutWanVideoModel)
	require.NotContains(t, rawPolicy, GoodPutH3Model)
	require.Contains(t, rawPolicy, CCVideoKling45Model)

	// 2. LIVE: add to allowlist + enable policy in one atomic tx => all 5 surfaces become visible!
	liveReq := MediaPublishPlanRequest{
		Kind:    "video",
		Model:   CCVideoKling45Model,
		GroupID: 50,
		Phase:   MediaPublishPhaseLive,
	}
	livePlan, err := h.svc.Plan(t.Context(), liveReq)
	require.NoError(t, err)
	require.Empty(t, livePlan.Blockers)
	require.True(t, livePlan.Surfaces.APIGateway)
	require.True(t, livePlan.Surfaces.WebStudio)
	require.True(t, livePlan.Surfaces.CLI)
	require.True(t, livePlan.Surfaces.ModelPlaza)
	require.True(t, livePlan.Surfaces.Bundles[0].Reachable)

	liveRes, err := h.svc.Apply(t.Context(), MediaPublishApplyRequest{
		MediaPublishPlanRequest: liveReq,
		PlanID:                  livePlan.PlanID,
		Confirm:                 true,
	})
	require.NoError(t, err)
	require.True(t, liveRes.Applied)
	require.True(t, h.groupRepo.groups[50].ModelAllowlist.Allows(CCVideoKling45Model))

	// 3. Repeated apply with same plan_id MUST be an idempotent no-op (not 409, no extra tx).
	prevApplies := h.repo.applyCount
	repeatRes, err := h.svc.Apply(t.Context(), MediaPublishApplyRequest{
		MediaPublishPlanRequest: liveReq,
		PlanID:                  livePlan.PlanID,
		Confirm:                 true,
	})
	require.NoError(t, err)
	require.False(t, repeatRes.Applied)
	require.True(t, repeatRes.Noop)
	require.True(t, repeatRes.Idempotent)
	require.Equal(t, prevApplies, h.repo.applyCount)

	// 4. UNLIST: pause policy + remove from allowlist => hidden on all 5 surfaces.
	unlistReq := MediaPublishPlanRequest{
		Kind:    "video",
		Model:   CCVideoKling45Model,
		GroupID: 50,
		Phase:   MediaPublishPhaseUnlist,
	}
	unlistPlan, err := h.svc.Plan(t.Context(), unlistReq)
	require.NoError(t, err)
	require.Empty(t, unlistPlan.Blockers)
	require.False(t, unlistPlan.Surfaces.APIGateway)
	require.False(t, unlistPlan.Surfaces.WebStudio)
	require.False(t, unlistPlan.Surfaces.ModelPlaza)
	require.False(t, unlistPlan.Surfaces.Bundles[0].Reachable)

	unlistRes, err := h.svc.Apply(t.Context(), MediaPublishApplyRequest{
		MediaPublishPlanRequest: unlistReq,
		PlanID:                  unlistPlan.PlanID,
		Confirm:                 true,
	})
	require.NoError(t, err)
	require.True(t, unlistRes.Applied)
	require.False(t, h.groupRepo.groups[50].ModelAllowlist.Allows(CCVideoKling45Model))
	pol, err := h.settingSvc.CurrentMediaCatalogueDisplay(t.Context())
	require.NoError(t, err)
	require.True(t, pol.Models.Model(MediaStudioVideo, CCVideoKling45Model).Disabled)
}

func TestMediaPublish_ConcurrentDriftReturns409WithoutPartialWriteOrCacheInvalidation(t *testing.T) {
	req := MediaPublishPlanRequest{
		Kind:    "video",
		Model:   CCVideoKling45Model,
		GroupID: 50,
		Phase:   MediaPublishPhaseLive,
		Pricing: &MediaPublishPricingInput{
			Currency: PricingCurrencyCNY,
			Tiers:    map[string]float64{"480p": 0.45, "1080p": 1.25},
		},
		Upstream: &MediaPublishUpstreamInput{AccountIDs: []int64{262}, Mode: MediaPublishUpstreamSyncExplicit},
	}

	for _, drift := range []string{"group", "account", "policy"} {
		t.Run("drift_"+drift, func(t *testing.T) {
			h := newPublishHarness(t)
			plan, err := h.svc.Plan(t.Context(), req)
			require.NoError(t, err)
			require.Empty(t, plan.Blockers)

			switch drift {
			case "group":
				h.groupRepo.groups[50].UpdatedAt = h.groupRepo.groups[50].UpdatedAt.Add(5 * time.Second)
			case "account":
				h.accountRepo.accounts[262].UpdatedAt = h.accountRepo.accounts[262].UpdatedAt.Add(5 * time.Second)
			case "policy":
				h.settingRepo.values[mediaStudioPolicySetting] = `{"image":{},"video":{"seedance-2.5":{"disabled":true,"official_prices":{}}}}`
			}

			_, err = h.svc.Apply(t.Context(), MediaPublishApplyRequest{
				MediaPublishPlanRequest: req,
				PlanID:                  plan.PlanID,
				Confirm:                 true,
			})
			require.Error(t, err)
			require.Equal(t, http.StatusConflict, infraerrors.Code(err))
			require.Equal(t, 0, h.repo.applyCount, "drifted apply must not write")
			require.Empty(t, h.authCache.groupCalls, "drifted apply must not invalidate authCache")
		})
	}

	t.Run("M3_unrelated_account_timestamp_change_does_not_cause_false_409", func(t *testing.T) {
		h := newPublishHarness(t)
		keepReq := MediaPublishPlanRequest{
			Kind:    "video",
			Model:   CCVideoKling45Model,
			GroupID: 50,
			Phase:   MediaPublishPhaseStage,
			Pricing: &MediaPublishPricingInput{Currency: PricingCurrencyCNY, Tiers: map[string]float64{"480p": 0.45, "1080p": 1.25}},
			// Upstream mode omitted => keep; account 262 is NOT mutated and MUST NOT be hashed into plan_id.
		}
		plan, err := h.svc.Plan(t.Context(), keepReq)
		require.NoError(t, err)
		require.Empty(t, plan.Revisions.Accounts)

		// Unrelated account heartbeat updates updated_at concurrently.
		h.accountRepo.accounts[262].UpdatedAt = h.accountRepo.accounts[262].UpdatedAt.Add(10 * time.Second)
		res, err := h.svc.Apply(t.Context(), MediaPublishApplyRequest{
			MediaPublishPlanRequest: keepReq,
			PlanID:                  plan.PlanID,
			Confirm:                 true,
		})
		require.NoError(t, err)
		require.True(t, res.Applied)
	})

	t.Run("tx_rollback_never_invalidates_auth_cache", func(t *testing.T) {
		h := newPublishHarness(t)
		plan, err := h.svc.Plan(t.Context(), req)
		require.NoError(t, err)
		h.repo.failApply = errors.New("simulated pg rollback")

		_, err = h.svc.Apply(t.Context(), MediaPublishApplyRequest{
			MediaPublishPlanRequest: req,
			PlanID:                  plan.PlanID,
			Confirm:                 true,
		})
		require.Error(t, err)
		require.Empty(t, h.authCache.groupCalls, "rolled back tx must never touch authCache")
	})
}

func TestMediaPublish_ReviewHardeningRegressions(t *testing.T) {
	t.Run("B1_empty_cc_account_blocks_accidental_narrowing_and_explicit_convert_keeps_all_cc_models", func(t *testing.T) {
		h := newPublishHarness(t)
		delete(h.accountRepo.accounts[262].Credentials, "model_mapping")

		req := MediaPublishPlanRequest{
			Kind:    "video",
			Model:   CCVideoKling45Model,
			GroupID: 50,
			Phase:   MediaPublishPhaseStage,
			Pricing: &MediaPublishPricingInput{Tiers: map[string]float64{"480p": 0.45, "1080p": 1.25}},
			Upstream: &MediaPublishUpstreamInput{
				AccountIDs: []int64{262},
				Mode:       MediaPublishUpstreamSyncExplicit,
			},
		}
		// Without ConvertEmptyToExplicit => MUST block with UPSTREAM_MODE_SWITCH_REQUIRED.
		blocked, err := h.svc.Plan(t.Context(), req)
		require.NoError(t, err)
		require.Contains(t, blocked.Blockers, "UPSTREAM_MODE_SWITCH_REQUIRED")

		// With ConvertEmptyToExplicit=true => seeds ALL active CC SKUs across seedance + kling so other models remain routable!
		req.Upstream.ConvertEmptyToExplicit = true
		converted, err := h.svc.Plan(t.Context(), req)
		require.NoError(t, err)
		require.Empty(t, converted.Blockers)

		_, err = h.svc.Apply(t.Context(), MediaPublishApplyRequest{
			MediaPublishPlanRequest: req,
			PlanID:                  converted.PlanID,
			Confirm:                 true,
		})
		require.NoError(t, err)
		acct := h.accountRepo.accounts[262]
		require.True(t, currentRegistry().allowsSKU(acct, CCVideoModel, "cc-sd2.5-480"), "existing seedance-2.5 SKU must remain allowed")
		require.True(t, currentRegistry().allowsSKU(acct, CCVideoKling45Model, "cc-kling-4.5-480"), "kling-4.5 SKU must be allowed")
	})

	t.Run("B1_empty_tts_account_stays_noop_and_multigroup_account_is_blocked", func(t *testing.T) {
		h := newPublishHarness(t)
		t0 := h.groupRepo.groups[51].UpdatedAt
		// Empty mapping TTS account already supports tts-1 via defaults => no narrowing patch!
		h.accountRepo.accounts[301] = &Account{
			ID: 301, GroupIDs: []int64{51}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Status: StatusActive, Schedulable: true,
			Credentials: map[string]any{"api_key": "tts-k"},
			UpdatedAt:   t0,
		}
		plan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind:     "tts",
			Model:    "tts-1",
			GroupID:  51,
			Phase:    MediaPublishPhaseLive,
			Upstream: &MediaPublishUpstreamInput{AccountIDs: []int64{301}, Mode: MediaPublishUpstreamSyncExplicit},
		})
		require.NoError(t, err)
		require.Empty(t, plan.Blockers)
		for _, d := range plan.Diffs {
			require.NotEqual(t, "account", d.Entity, "empty TTS account must not be narrowed to single model")
		}

		// Multi-group shared account MUST be blocked with ACCOUNT_SHARED_ACROSS_GROUPS.
		h.accountRepo.accounts[301].GroupIDs = []int64{10, 51}
		sharedPlan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind:     "tts",
			Model:    "tts-1",
			GroupID:  51,
			Phase:    MediaPublishPhaseLive,
			Upstream: &MediaPublishUpstreamInput{AccountIDs: []int64{301}, Mode: MediaPublishUpstreamSyncExplicit},
		})
		require.NoError(t, err)
		require.Contains(t, sharedPlan.Blockers, "ACCOUNT_SHARED_ACROSS_GROUPS")
	})

	t.Run("H3_disabled_allowlist_is_never_flipped_on_by_add", func(t *testing.T) {
		h := newPublishHarness(t)
		h.groupRepo.groups[60] = &Group{
			ID: 60, Name: "open-tts", Platform: PlatformComposite, Status: StatusActive,
			SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 1.0,
			AudioTTSPricePerMillionChars: ptrF64(100),
			ModelAllowlist:               GroupModelAllowlist{Enabled: false, Models: nil},
			UpdatedAt:                    h.groupRepo.groups[51].UpdatedAt,
		}
		h.accountRepo.accounts[302] = &Account{
			ID: 302, GroupIDs: []int64{60}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Status: StatusActive, Schedulable: true, Credentials: map[string]any{"api_key": "k"},
			UpdatedAt: h.groupRepo.groups[60].UpdatedAt,
		}
		plan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind: "tts", Model: "tts-1", GroupID: 60, Phase: MediaPublishPhaseLive,
		})
		require.NoError(t, err)
		require.Contains(t, plan.Warnings, "ALLOWLIST_DISABLED_ALL_ALLOWED")
		for _, d := range plan.Diffs {
			require.NotEqual(t, "models_list_config", d.Field, "must not flip disabled allowlist to enabled")
		}
	})

	t.Run("H4_wildcard_allowlist_blocks_silent_unlist_and_case_insensitive_remove_works", func(t *testing.T) {
		h := newPublishHarness(t)
		// Wildcard retains kling-4.5 even after exact removal => blocker!
		h.groupRepo.groups[50].ModelAllowlist.Models = []string{CCVideoModel, "kling-*"}
		wildcardPlan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind: "video", Model: CCVideoKling45Model, GroupID: 50, Phase: MediaPublishPhaseUnlist,
		})
		require.NoError(t, err)
		require.Contains(t, wildcardPlan.Blockers, "ALLOWLIST_PATTERN_RETAINS_MODEL")

		// Case-variant entry ("Kling-4.5") IS removed cleanly on unlist.
		h.groupRepo.groups[50].ModelAllowlist.Models = []string{CCVideoModel, "Kling-4.5"}
		casePlan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind: "video", Model: CCVideoKling45Model, GroupID: 50, Phase: MediaPublishPhaseUnlist,
		})
		require.NoError(t, err)
		require.Empty(t, casePlan.Blockers)
		require.NotEmpty(t, casePlan.Diffs)
	})

	t.Run("H5_tts_pricing_writes_model_card_without_changing_group_shared_rate", func(t *testing.T) {
		h := newPublishHarness(t)
		origShared := *h.groupRepo.groups[51].AudioTTSPricePerMillionChars
		h.accountRepo.accounts[303] = &Account{
			ID: 303, GroupIDs: []int64{51}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Status: StatusActive, Schedulable: true,
			Credentials: map[string]any{"api_key": "k", "model_mapping": map[string]any{"tts-1": "tts-1"}},
			UpdatedAt:   h.groupRepo.groups[51].UpdatedAt,
		}
		req := MediaPublishPlanRequest{
			Kind:    "tts",
			Model:   "tts-1",
			GroupID: 51,
			Phase:   MediaPublishPhaseLive,
			Pricing: &MediaPublishPricingInput{Currency: PricingCurrencyCNY, Tiers: map[string]float64{"default": 88.5}},
		}
		plan, err := h.svc.Plan(t.Context(), req)
		require.NoError(t, err)
		require.Empty(t, plan.Blockers)
		_, err = h.svc.Apply(t.Context(), MediaPublishApplyRequest{
			MediaPublishPlanRequest: req,
			PlanID:                  plan.PlanID,
			Confirm:                 true,
		})
		require.NoError(t, err)
		// Group-wide shared TTS price must remain untouched!
		require.Equal(t, origShared, *h.groupRepo.groups[51].AudioTTSPricePerMillionChars)
		card := matchGroupModelPricing(h.groupRepo.groups[51], "tts-1")
		require.NotNil(t, card)
		require.Equal(t, BillingModePerRequest, card.BillingMode)
		require.InDelta(t, 88.5, *card.PerRequestPrice, 1e-9)
	})

	t.Run("M1_stage_rejects_explicit_allowlist_add", func(t *testing.T) {
		h := newPublishHarness(t)
		plan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind:      "video",
			Model:     CCVideoKling45Model,
			GroupID:   50,
			Phase:     MediaPublishPhaseStage,
			Allowlist: MediaPublishAllowlistAdd,
			Pricing:   &MediaPublishPricingInput{Tiers: map[string]float64{"480p": 0.45, "1080p": 1.25}},
		})
		require.NoError(t, err)
		require.Contains(t, plan.Blockers, "STAGE_CANNOT_ALLOWLIST")
	})

	t.Run("M2_auto_all_checks_margin_across_all_group_cc_models", func(t *testing.T) {
		h := newPublishHarness(t)
		// seedance-2.5 in group 50 is underpriced below upstream cost, while target kling-4.5 is profitably priced!
		h.groupRepo.groups[50].ModelPricing[0].Intervals = []PricingInterval{
			{TierLabel: "480p", PerRequestPrice: ptrF64(0.05)},
			{TierLabel: "720p", PerRequestPrice: ptrF64(0.05)},
			{TierLabel: "1080p", PerRequestPrice: ptrF64(0.05)},
		}
		plan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind:    "video",
			Model:   CCVideoKling45Model,
			GroupID: 50,
			Phase:   MediaPublishPhaseStage,
			Pricing: &MediaPublishPricingInput{Tiers: map[string]float64{"480p": 2.0, "1080p": 4.0}},
			Upstream: &MediaPublishUpstreamInput{
				AccountIDs: []int64{262},
				Mode:       MediaPublishUpstreamAutoAll,
			},
		})
		require.NoError(t, err)
		require.Contains(t, plan.Blockers, "NEGATIVE_MARGIN_AUTO_ALL")
		require.NotNil(t, plan.Margin.Worst)
		require.Equal(t, CCVideoModel, plan.Margin.Worst.Model)
	})

	t.Run("M4_foreign_account_id_is_blocked", func(t *testing.T) {
		h := newPublishHarness(t)
		h.accountRepo.accounts[999] = &Account{
			ID: 999, GroupIDs: []int64{99}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Status: StatusActive, Schedulable: true,
			Credentials: map[string]any{"base_url": CCVideoOrigin, "api_key": "other"},
			Extra:       map[string]any{"openai_cc_video_supported": true},
			UpdatedAt:   h.groupRepo.groups[50].UpdatedAt,
		}
		plan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind:     "video",
			Model:    CCVideoKling45Model,
			GroupID:  50,
			Phase:    MediaPublishPhaseStage,
			Pricing:  &MediaPublishPricingInput{Tiers: map[string]float64{"480p": 0.45, "1080p": 1.25}},
			Upstream: &MediaPublishUpstreamInput{AccountIDs: []int64{999}, Mode: MediaPublishUpstreamSyncExplicit},
		})
		require.NoError(t, err)
		require.Contains(t, plan.Blockers, "ACCOUNT_NOT_IN_GROUP")
	})
}

func TestMediaPublish_AllFiveMandatoryGuards(t *testing.T) {
	t.Run("group_shape_guard_blocks_non_video_in_group_50", func(t *testing.T) {
		h := newPublishHarness(t)
		plan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind:      "video",
			Model:     "gpt-5-chat",
			GroupID:   50,
			Phase:     MediaPublishPhaseLive,
			Allowlist: MediaPublishAllowlistAdd,
		})
		require.NoError(t, err)
		require.Contains(t, plan.Blockers, "GROUP_SHAPE_BROKEN")
		require.Contains(t, plan.Blockers, "CODE_CAPABILITY_MISSING")
	})

	t.Run("group_shape_guard_blocks_text_model_in_image_wallet_45", func(t *testing.T) {
		h := newPublishHarness(t)
		plan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind:      "image",
			Model:     "gpt-5",
			GroupID:   45,
			Phase:     MediaPublishPhaseLive,
			Allowlist: MediaPublishAllowlistAdd,
		})
		require.NoError(t, err)
		require.Contains(t, plan.Blockers, "GROUP_SHAPE_BROKEN")
	})

	t.Run("group_shape_guard_blocks_non_tts_in_audio_wallet_51", func(t *testing.T) {
		h := newPublishHarness(t)
		plan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind:      "tts",
			Model:     "gpt-5",
			GroupID:   51,
			Phase:     MediaPublishPhaseLive,
			Allowlist: MediaPublishAllowlistAdd,
		})
		require.NoError(t, err)
		require.Contains(t, plan.Blockers, "GROUP_SHAPE_BROKEN")
	})

	t.Run("cc_base_plus_step_missing_step_is_blocker", func(t *testing.T) {
		h := newPublishHarness(t)
		plan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind:    "video",
			Model:   CCVideoKling45RefModel,
			GroupID: 50,
			Phase:   MediaPublishPhaseStage,
			Pricing: &MediaPublishPricingInput{
				Currency: PricingCurrencyCNY,
				Tiers:    map[string]float64{"480p:base": 2.0, "1080p:base": 4.0},
			},
		})
		require.NoError(t, err)
		require.Contains(t, plan.Blockers, "PRICING_INVALID")
	})

	t.Run("migration_missing_is_blocker", func(t *testing.T) {
		h := newPublishHarness(t)
		h.repo.dbCheckFn = func(model string) MediaPublishDBConstraintCheck {
			return MediaPublishDBConstraintCheck{Supported: false, CCJobsOK: false, VideoJobsOK: true}
		}
		plan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind:    "video",
			Model:   CCVideoKling45Model,
			GroupID: 50,
			Phase:   MediaPublishPhaseStage,
			Pricing: &MediaPublishPricingInput{Tiers: map[string]float64{"480p": 0.45, "1080p": 1.25}},
		})
		require.NoError(t, err)
		require.Contains(t, plan.Blockers, "MIGRATION_MISSING")
	})

	t.Run("negative_margin_blocks_explicit_and_auto_all", func(t *testing.T) {
		h := newPublishHarness(t)
		lowPriceReq := MediaPublishPlanRequest{
			Kind:    "video",
			Model:   CCVideoKling45Model,
			GroupID: 50,
			Phase:   MediaPublishPhaseStage,
			Pricing: &MediaPublishPricingInput{Tiers: map[string]float64{"480p": 0.05, "1080p": 0.05}},
			Upstream: &MediaPublishUpstreamInput{
				AccountIDs: []int64{262},
				Mode:       MediaPublishUpstreamSyncExplicit,
			},
		}
		explicit, err := h.svc.Plan(t.Context(), lowPriceReq)
		require.NoError(t, err)
		require.Equal(t, "blocker", explicit.Margin.Status)
		require.NotNil(t, explicit.Margin.Worst)
		require.NotContains(t, explicit.Warnings, "NEGATIVE_MARGIN")
		require.Contains(t, explicit.Blockers, "NEGATIVE_MARGIN")

		lowPriceReq.Upstream.Mode = MediaPublishUpstreamAutoAll
		blockPlan, err := h.svc.Plan(t.Context(), lowPriceReq)
		require.NoError(t, err)
		require.Equal(t, "blocker", blockPlan.Margin.Status)
		require.Contains(t, blockPlan.Blockers, "NEGATIVE_MARGIN_AUTO_ALL")
	})
}

func TestMediaPublish_Round2ReviewRegressions(t *testing.T) {
	// H-NEW-1: TTS shared group rate is USD-settled. Readiness must report USD,
	// publishing without changing price must NOT rewrite it into a CNY card, and
	// explicit USD pricing must bill identically to CalculateAudioCost at runtime.
	t.Run("H_NEW_1_tts_usd_fallback_preserves_currency_and_runtime_billing_parity", func(t *testing.T) {
		h := newPublishHarness(t)
		sharedUSD := 15.0
		h.groupRepo.groups[51].AudioTTSPricePerMillionChars = &sharedUSD
		h.accountRepo.accounts[303] = &Account{
			ID: 303, GroupIDs: []int64{51}, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Status: StatusActive, Schedulable: true,
			Credentials: map[string]any{"api_key": "k", "model_mapping": map[string]any{"tts-1": "tts-1"}},
			UpdatedAt:   h.groupRepo.groups[51].UpdatedAt,
		}

		// 1. Readiness reports USD currency and audio_tts_price_per_million_chars storage.
		ready, err := h.svc.Readiness(t.Context(), "tts", "tts-1")
		require.NoError(t, err)
		require.Len(t, ready.Items, 1)
		require.Equal(t, PricingCurrencyUSD, ready.Items[0].Checks.Pricing.Currency)
		require.Equal(t, "audio_tts_price_per_million_chars", ready.Items[0].Checks.Pricing.Storage)
		require.InDelta(t, 15.0, ready.Items[0].Checks.Pricing.CurrentTiers["default"], 1e-9)

		// 2. Submitting TTS pricing with missing currency MUST be blocked with PRICING_INVALID and rejected on Apply.
		badCurReq := MediaPublishPlanRequest{
			Kind:    "tts",
			Model:   "tts-1",
			GroupID: 51,
			Phase:   MediaPublishPhaseLive,
			Pricing: &MediaPublishPricingInput{Tiers: map[string]float64{"default": 15.0}},
		}
		badCurPlan, err := h.svc.Plan(t.Context(), badCurReq)
		require.NoError(t, err)
		require.Contains(t, badCurPlan.Blockers, "PRICING_INVALID")
		_, err = h.svc.Apply(t.Context(), MediaPublishApplyRequest{
			MediaPublishPlanRequest: badCurReq,
			PlanID:                  badCurPlan.PlanID,
			Confirm:                 true,
		})
		require.ErrorIs(t, err, ErrMediaPublishBlocked)

		// 3. Submitting same USD fallback price (15.0 USD) is a pricing no-op (no spurious CNY card).
		noopPlan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind:    "tts",
			Model:   "tts-1",
			GroupID: 51,
			Phase:   MediaPublishPhaseLive,
			Pricing: &MediaPublishPricingInput{Currency: PricingCurrencyUSD, Tiers: map[string]float64{"default": 15.0}},
		})
		require.NoError(t, err)
		require.Empty(t, noopPlan.Blockers)
		for _, d := range noopPlan.Diffs {
			require.NotContains(t, d.Field, "model_pricing")
		}

		// 4. Explicit USD override writes a USD per_request card whose runtime CNY settlement
		// matches CalculateAudioCost(USD -> CNY) with zero ~7x underbilling.
		bill := NewBillingService(&config.Config{}, nil)
		bill.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 7.25})
		resolver := NewModelPricingResolver(nil, bill)

		// Before: 100k chars (0.1M) at shared $15/M => $1.50 * 7.25 = ¥10.875.
		beforeCost := bill.CalculateAudioCost("tts", 0.1, &audioPriceConfig{TTSPerMChars: &sharedUSD}, 1.0)
		require.InDelta(t, 15.0*0.1*7.25, beforeCost.ActualCost, 1e-9)

		// Publish per-model override at $20/M USD.
		usdReq := MediaPublishPlanRequest{
			Kind:    "tts",
			Model:   "tts-1",
			GroupID: 51,
			Phase:   MediaPublishPhaseLive,
			Pricing: &MediaPublishPricingInput{Currency: PricingCurrencyUSD, Tiers: map[string]float64{"default": 20.0}},
		}
		usdPlan, err := h.svc.Plan(t.Context(), usdReq)
		require.NoError(t, err)
		require.Empty(t, usdPlan.Blockers)
		_, err = h.svc.Apply(t.Context(), MediaPublishApplyRequest{
			MediaPublishPlanRequest: usdReq,
			PlanID:                  usdPlan.PlanID,
			Confirm:                 true,
		})
		require.NoError(t, err)

		card := matchGroupModelPricing(h.groupRepo.groups[51], "tts-1")
		require.NotNil(t, card)
		require.Equal(t, PricingCurrencyUSD, card.Currency)

		// Runtime CalculateCostUnified on the newly authored card must settle $20 * 0.1 * 7.25 = ¥14.50,
		// identical to CalculateAudioCost with $20/M USD.
		gw := &OpenAIGatewayService{billingService: bill, resolver: resolver}
		gid := int64(51)
		key := &APIKey{GroupID: &gid, Group: h.groupRepo.groups[51]}
		resolved := gw.resolveOpenAIChannelPricing(t.Context(), "tts-1", key)
		require.NotNil(t, resolved)
		require.Equal(t, BillingModePerRequest, resolved.Mode)
		afterCost, err := bill.CalculateCostUnified(CostInput{
			Ctx: t.Context(), Model: "tts-1", GroupID: &gid, Group: h.groupRepo.groups[51],
			UsageUnits: 0.1, SizeTier: "tts", RateMultiplier: 1.0, Resolver: resolver, Resolved: resolved,
		})
		require.NoError(t, err)
		expectedAt20USD := bill.CalculateAudioCost("tts", 0.1, &audioPriceConfig{TTSPerMChars: ptrF64(20.0)}, 1.0)
		require.InDelta(t, expectedAt20USD.ActualCost, afterCost.ActualCost, 1e-9)
		require.InDelta(t, 20.0*0.1*7.25, afterCost.ActualCost, 1e-9)
	})

	t.Run("H_NEW_1_non_cc_video_fallback_reports_usd_and_rejects_wrong_currency", func(t *testing.T) {
		h := newPublishHarness(t)
		h.groupRepo.groups[50].VideoModelPrices = map[string]map[string]float64{
			GoodPutWanVideoModel: {"480p": 0.10, "720p": 0.20, "1080p": 0.40},
			MuseVideoModel:       {"720p": 0.30},
		}

		// Wan uses USD video_model_prices: readiness reports USD and blocks CNY writes.
		wanCheck := h.svc.evaluatePricingCheck(MediaPlazaKindVideo, GoodPutWanVideoModel, h.groupRepo.groups[50])
		require.Equal(t, PricingCurrencyUSD, wanCheck.Currency)
		require.Equal(t, "video_model_prices", wanCheck.Storage)
		wanBadPlan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind:    "video",
			Model:   GoodPutWanVideoModel,
			GroupID: 50,
			Phase:   MediaPublishPhaseStage,
			Pricing: &MediaPublishPricingInput{Currency: PricingCurrencyCNY, Tiers: map[string]float64{"720p": 1.5}},
		})
		require.NoError(t, err)
		require.Contains(t, wanBadPlan.Blockers, "PRICING_INVALID")

		// Muse fallback reports USD and blocks empty currency when writing model_pricing.
		museCheck := h.svc.evaluatePricingCheck(MediaPlazaKindVideo, MuseVideoModel, h.groupRepo.groups[50])
		require.Equal(t, PricingCurrencyUSD, museCheck.Currency)
		require.Equal(t, "video_model_prices", museCheck.Storage)
		museBadPlan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind:    "video",
			Model:   MuseVideoModel,
			GroupID: 50,
			Phase:   MediaPublishPhaseStage,
			Pricing: &MediaPublishPricingInput{Tiers: map[string]float64{"720p": 0.35}},
		})
		require.NoError(t, err)
		require.Contains(t, museBadPlan.Blockers, "PRICING_INVALID")
	})

	// M-NEW-1: Stage MUST hide unlaunched models (Disabled=true) even when group allowlist is
	// disabled (open) or matched by a wildcard pattern, while preserving already-live models.
	t.Run("M_NEW_1_stage_hides_unlaunched_model_under_open_or_wildcard_allowlist", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			allowlist GroupModelAllowlist
		}{
			{name: "allowlist_disabled", allowlist: GroupModelAllowlist{Enabled: false}},
			{name: "wildcard_match", allowlist: GroupModelAllowlist{Enabled: true, Models: []string{CCVideoModel, "kling-*"}}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				h := newPublishHarness(t)
				h.groupRepo.groups[50].ModelAllowlist = tc.allowlist
				plan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
					Kind:    "video",
					Model:   CCVideoKling45Model,
					GroupID: 50,
					Phase:   MediaPublishPhaseStage,
					Pricing: &MediaPublishPricingInput{Currency: PricingCurrencyCNY, Tiers: map[string]float64{"480p": 0.45, "1080p": 1.25}},
				})
				require.NoError(t, err)
				require.False(t, plan.Surfaces.WebStudio, "unlaunched staged model must stay hidden")
				require.False(t, plan.Surfaces.ModelPlaza, "unlaunched staged model must stay hidden")
				var sawDisabled bool
				for _, d := range plan.Diffs {
					if d.Entity == "policy" {
						if afterPol, ok := d.After.(MediaStudioModelPolicy); ok && afterPol.Disabled {
							sawDisabled = true
						}
					}
				}
				require.True(t, sawDisabled, "stage must write Disabled=true for unlaunched model")
			})
		}

		// Already-live model with explicit enabled policy entry stays enabled when staged for re-pricing.
		h := newPublishHarness(t)
		h.groupRepo.groups[50].ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{CCVideoModel, CCVideoKling45Model}}
		h.settingRepo.values[mediaStudioPolicySetting] = `{"video":{"kling-4.5":{"disabled":false}}}`
		repricePlan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind:    "video",
			Model:   CCVideoKling45Model,
			GroupID: 50,
			Phase:   MediaPublishPhaseStage,
			Pricing: &MediaPublishPricingInput{Currency: PricingCurrencyCNY, Tiers: map[string]float64{"480p": 0.50, "1080p": 1.35}},
		})
		require.NoError(t, err)
		for _, d := range repricePlan.Diffs {
			require.NotEqual(t, "policy", d.Entity, "already-live model must not be disabled by stage repricing")
		}
	})

	// Low #2: Non-keep upstream mode with empty account_ids MUST block with UPSTREAM_ACCOUNTS_REQUIRED.
	t.Run("Low2_empty_upstream_account_ids_blocks_instead_of_selecting_all", func(t *testing.T) {
		h := newPublishHarness(t)
		plan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind:     "video",
			Model:    CCVideoKling45Model,
			GroupID:  50,
			Phase:    MediaPublishPhaseStage,
			Pricing:  &MediaPublishPricingInput{Currency: PricingCurrencyCNY, Tiers: map[string]float64{"480p": 0.45, "1080p": 1.25}},
			Upstream: &MediaPublishUpstreamInput{AccountIDs: []int64{}, Mode: MediaPublishUpstreamSyncExplicit},
		})
		require.NoError(t, err)
		require.Contains(t, plan.Blockers, "UPSTREAM_ACCOUNTS_REQUIRED")
		for _, d := range plan.Diffs {
			require.NotEqual(t, "account", d.Entity)
		}
	})

	// Low #4: Enforces the 128-entry policy domain limit matching UpdateMediaStudioPolicy.
	t.Run("Low4_policy_domain_limit_128_blocks_new_entry", func(t *testing.T) {
		h := newPublishHarness(t)
		videoPol := make(map[string]MediaStudioModelPolicy, 128)
		for i := 0; i < 128; i++ {
			videoPol[fmt.Sprintf("existing-model-%03d", i)] = MediaStudioModelPolicy{Disabled: true}
		}
		raw, err := json.Marshal(MediaStudioPolicy{Video: videoPol})
		require.NoError(t, err)
		h.settingRepo.values[mediaStudioPolicySetting] = string(raw)

		plan, err := h.svc.Plan(t.Context(), MediaPublishPlanRequest{
			Kind:    "video",
			Model:   CCVideoKling45Model,
			GroupID: 50,
			Phase:   MediaPublishPhaseStage,
			Pricing: &MediaPublishPricingInput{Currency: PricingCurrencyCNY, Tiers: map[string]float64{"480p": 0.45, "1080p": 1.25}},
		})
		require.NoError(t, err)
		require.Contains(t, plan.Blockers, "POLICY_LIMIT_EXCEEDED")
	})

	// Fifth/Sixth Codex review P1-01: manual media publish & admin group update cannot introduce
	// v4 hybrid tariffs (standard or legacy :nv/:av/:all:second + ramp) before registry reaches v4.
	t.Run("V4_hybrid_tariff_blocked_until_registry_v4_and_kept_across_dispatch_updates", func(t *testing.T) {
		original := currentRegistry()
		t.Cleanup(func() { installRegistry(original) })

		v2Payload := original.payload
		v2Payload.RequiredCapability = 2
		v2Reg, err := compileRegistry("media-publish-v2", 1, v2Payload)
		require.NoError(t, err)
		installRegistry(v2Reg)

		h := newPublishHarness(t)
		hybridReq := MediaPublishPlanRequest{
			Kind:    "video",
			Model:   CCVideoKling45Model,
			GroupID: 50,
			Phase:   MediaPublishPhaseStage,
			Pricing: &MediaPublishPricingInput{
				Currency: PricingCurrencyCNY,
				Tiers: map[string]float64{
					"480p":       0.45,
					"480p:base":  5.30,
					"480p:step":  0.06,
					"1080p":      1.25,
					"1080p:base": 8.30,
					"1080p:step": 0.09,
				},
			},
			Upstream: &MediaPublishUpstreamInput{
				AccountIDs: []int64{262},
				Mode:       MediaPublishUpstreamSyncExplicit,
			},
		}
		planV2, err := h.svc.Plan(t.Context(), hybridReq)
		require.NoError(t, err)
		require.Contains(t, planV2.Blockers, "CAPABILITY_GATE_BLOCKED")
		_, err = h.svc.Apply(t.Context(), MediaPublishApplyRequest{
			MediaPublishPlanRequest: hybridReq,
			PlanID:                  planV2.PlanID,
			Confirm:                 true,
		})
		require.Error(t, err)
		require.Equal(t, 0, h.repo.applyCount)

		// All three legacy per-second suffixes paired with base+step must hit CAPABILITY_GATE_BLOCKED
		// in both Plan and Apply under v2.
		for _, legacyKey := range []string{"480p:nv:second", "480p:av:second", "480p:all:second"} {
			legacyReq := hybridReq
			legacyReq.Pricing = &MediaPublishPricingInput{
				Currency: PricingCurrencyCNY,
				Tiers: map[string]float64{
					legacyKey:   0.45,
					"480p:base": 5.30,
					"480p:step": 0.06,
					"1080p":     1.25,
				},
			}
			legacyPlan, err := h.svc.Plan(t.Context(), legacyReq)
			require.NoError(t, err)
			require.Contains(t, legacyPlan.Blockers, "CAPABILITY_GATE_BLOCKED", "legacy key %s must require v4", legacyKey)
			_, err = h.svc.Apply(t.Context(), MediaPublishApplyRequest{
				MediaPublishPlanRequest: legacyReq,
				PlanID:                  legacyPlan.PlanID,
				Confirm:                 true,
			})
			require.Error(t, err, "legacy key %s Apply must be rejected under v2", legacyKey)
			require.Equal(t, 0, h.repo.applyCount)
		}

		// Plain admin group pricing update path must reject all runtime-active v4 tariffs under v2
		// (including sub-cent step=0.005, zero standard key + legacy second key, and wildcard match)
		// with 409 CAPABILITY_GATE_BLOCKED, while NOT blocking unrelated non-video wildcard cards.
		assertCapBlocked := func(name string, cards []ChannelModelPricing) {
			t.Helper()
			_, err := normalizeGroupModelPricing(PlatformOpenAI, cards)
			require.Error(t, err, "%s must be blocked under v2", name)
			var appErr *infraerrors.ApplicationError
			require.ErrorAs(t, err, &appErr, "%s must return ApplicationError", name)
			require.Equal(t, int32(http.StatusConflict), appErr.Code, "%s status", name)
			require.Equal(t, "CAPABILITY_GATE_BLOCKED", appErr.Reason, "%s reason", name)
		}
		v4Card := []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{CCVideoKling45Model}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY,
			Intervals: []PricingInterval{
				{TierLabel: "480p:nv:second", PerRequestPrice: ptrF64(0.45)},
				{TierLabel: "480p:base", PerRequestPrice: ptrF64(5.30)},
				{TierLabel: "480p:step", PerRequestPrice: ptrF64(0.06)},
				{TierLabel: "1080p", PerRequestPrice: ptrF64(1.25)},
			},
		}}
		assertCapBlocked("legacy_nv_second_hybrid", v4Card)
		assertCapBlocked("sub_cent_step_hybrid", []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{CCVideoKling45Model}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY,
			Intervals: []PricingInterval{
				{TierLabel: "480p", PerRequestPrice: ptrF64(0.45)},
				{TierLabel: "480p:base", PerRequestPrice: ptrF64(5.30)},
				{TierLabel: "480p:step", PerRequestPrice: ptrF64(0.005)},
				{TierLabel: "1080p", PerRequestPrice: ptrF64(1.25)},
			},
		}})
		assertCapBlocked("zero_std_key_with_legacy_second_hybrid", []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{CCVideoKling45Model}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY,
			Intervals: []PricingInterval{
				{TierLabel: "480p", PerRequestPrice: ptrF64(0)},
				{TierLabel: "480p:nv:second", PerRequestPrice: ptrF64(0.45)},
				{TierLabel: "480p:base", PerRequestPrice: ptrF64(5.30)},
				{TierLabel: "480p:step", PerRequestPrice: ptrF64(0.06)},
				{TierLabel: "1080p", PerRequestPrice: ptrF64(1.25)},
			},
		}})
		assertCapBlocked("wildcard_cny_video_hybrid", []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{"kling-4.5*"}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY,
			Intervals: []PricingInterval{
				{TierLabel: "480p", PerRequestPrice: ptrF64(0.45)},
				{TierLabel: "480p:base", PerRequestPrice: ptrF64(5.30)},
				{TierLabel: "480p:step", PerRequestPrice: ptrF64(0.06)},
				{TierLabel: "1080p", PerRequestPrice: ptrF64(1.25)},
			},
		}})
		// Non-video wildcard per_request card must NOT be falsely blocked by CC video v4 gate (P2-01).
		_, err = normalizeGroupModelPricing(PlatformOpenAI, []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{"*"}, BillingMode: BillingModePerRequest, Currency: PricingCurrencyCNY,
			PerRequestPrice: ptrF64(1.0),
		}})
		require.NoError(t, err)

		// Once the active registry has persisted v4 capability, Plan has zero blockers and Apply commits cleanly.
		v4Payload := original.payload
		v4Payload.RequiredCapability = 4
		v4Reg, err := compileRegistry("media-publish-v4", 2, v4Payload)
		require.NoError(t, err)
		installRegistry(v4Reg)

		planV4, err := h.svc.Plan(t.Context(), hybridReq)
		require.NoError(t, err)
		require.Empty(t, planV4.Blockers, "unexpected blockers under v4: %v", planV4.Blockers)
		applyRes, err := h.svc.Apply(t.Context(), MediaPublishApplyRequest{
			MediaPublishPlanRequest: hybridReq,
			PlanID:                  planV4.PlanID,
			Confirm:                 true,
		})
		require.NoError(t, err)
		require.True(t, applyRes.Applied)
		require.Equal(t, 1, h.repo.applyCount)
		// Plain admin group pricing update also passes under v4.
		_, err = normalizeGroupModelPricing(PlatformOpenAI, v4Card)
		require.NoError(t, err)

		// Subsequent unrelated dispatch cost update must preserve capability v4.
		otherModel := v4Reg.models[CCVideoModel]
		otherSKUs := slices.Clone(v4Reg.skus[CCVideoModel])
		nextReg, err := candidateRegistry(v4Reg, dispatchProposal{
			Domain: "video.cc", Site: "site", Proposal: "unrelated-cost", Action: "upsert_model", Requested: "l2", Required: 2,
			Video: &dispatchVideo{
				Model:   otherModel,
				SKUs:    otherSKUs,
				Updates: []dispatchUpdate{{Group: 50, Expected: 1, Owner: "dispatch", Action: "keep"}},
			},
		})
		require.NoError(t, err)
		require.Equal(t, 4, nextReg.payload.RequiredCapability)
	})
}
