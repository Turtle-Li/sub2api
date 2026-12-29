package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type directChannelAccountRepoStub struct {
	AccountRepository
	byPlatform map[string][]Account
}

func (r *directChannelAccountRepoStub) ListSchedulableByPlatform(_ context.Context, platform string) ([]Account, error) {
	return append([]Account(nil), r.byPlatform[platform]...), nil
}

type directChannelGroupRepoStub struct {
	GroupRepository
	active []Group
}

func (r *directChannelGroupRepoStub) ListActive(_ context.Context) ([]Group, error) {
	return append([]Group(nil), r.active...), nil
}

func (r *directChannelGroupRepoStub) GetByID(_ context.Context, id int64) (*Group, error) {
	for i := range r.active {
		if r.active[i].ID == id {
			g := r.active[i]
			return &g, nil
		}
	}
	return nil, ErrGroupNotFound
}

func TestResolvePlaygroundOpenAIDirectChannel_ExcludesCodexOAuthAndRanksLatestFirst(t *testing.T) {
	cfg := &config.Config{}
	cfg.Default.RateMultiplier = 1

	acctRepo := &directChannelAccountRepoStub{
		byPlatform: map[string][]Account{
			PlatformOpenAI: {
				{
					ID: 1, Name: "codex-oauth", Platform: PlatformOpenAI, Type: AccountTypeOAuth,
					Status: StatusActive, Schedulable: true, Priority: 1,
					Credentials: map[string]any{"model_mapping": map[string]any{"gpt-6.3-astra": "gpt-6.3-astra"}},
				},
				{
					ID: 2, Name: "paid-fallback-key", Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
					Status: StatusActive, Schedulable: true, Priority: 1,
					Extra:       map[string]any{"paid_fallback": true},
					Credentials: map[string]any{"model_mapping": map[string]any{"gpt-6.3-astra": "gpt-6.3-astra"}},
				},
				{
					ID: 3, Name: "openai-promo-200", Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
					Status: StatusActive, Schedulable: true, Priority: 5,
					Credentials: map[string]any{
						"api_key": "sk-test",
						"model_mapping": map[string]any{
							"gpt-5.4":             "gpt-5.4",
							"gpt-6.3-astra":       "gpt-6.3-astra",
							"gpt-5.3-codex":       "gpt-5.3-codex",
							"gpt-image-2.6-flare": "gpt-image-2.6-flare",
							"gpt-5.4-2026-08-01":  "gpt-5.4-2026-08-01",
						},
					},
				},
			},
		},
	}
	groupRepo := &directChannelGroupRepoStub{
		active: []Group{
			{ID: 10, Name: "Codex 订阅", Platform: PlatformOpenAI, Status: StatusActive, SubscriptionType: SubscriptionTypeSubscription, RateMultiplier: 1.0},
			{ID: 6, Name: "按量", Platform: PlatformOpenAI, Status: StatusActive, SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 0.3},
		},
	}

	keys := NewAPIKeyService(nil, nil, groupRepo, nil, nil, nil, cfg)
	oaSvc := &OpenAIGatewayService{
		accountRepo:    acctRepo,
		billingService: NewBillingService(cfg, nil),
		cfg:            cfg,
	}

	ch, err := oaSvc.ResolvePlaygroundOpenAIDirectChannel(t.Context(), keys, nil, DefaultCanvasDirectorWallet(), &User{ID: 7})
	require.NoError(t, err)
	require.Equal(t, PlaygroundDirectChannelOpenAI, ch.ChannelID)
	require.Equal(t, "OpenAI GPT", ch.Name)
	require.Equal(t, int64(6), ch.PricingGroup.ID)
	require.Equal(t, 0.3, ch.EffectiveRateMultiplier)
	require.Len(t, ch.Accounts, 1)
	require.Equal(t, int64(3), ch.Accounts[0].ID)
	require.Equal(t, "gpt-6.3-astra", ch.DefaultModel)

	ids := make([]string, 0, len(ch.Models))
	for _, m := range ch.Models {
		ids = append(ids, m.ID)
	}
	require.Equal(t, []string{"gpt-6.3-astra", "gpt-5.4"}, ids)
}

func TestResolvePlaygroundGeminiDirectChannel_APIKeyOnlyAndRanksNeonFirst(t *testing.T) {
	cfg := &config.Config{}
	cfg.Default.RateMultiplier = 1

	acctRepo := &directChannelAccountRepoStub{
		byPlatform: map[string][]Account{
			PlatformGemini: {
				{
					ID: 11, Name: "gemini-oauth", Platform: PlatformGemini, Type: AccountTypeOAuth,
					Status: StatusActive, Schedulable: true, Priority: 1,
					Credentials: map[string]any{"model_mapping": map[string]any{"gemini-4-neon": "gemini-4-neon"}},
				},
				{
					ID: 12, Name: "gemini-api-key", Platform: PlatformGemini, Type: AccountTypeAPIKey,
					Status: StatusActive, Schedulable: true, Priority: 2,
					Credentials: map[string]any{
						"api_key": "AIza-test",
						"model_mapping": map[string]any{
							"gemini-3.1-pro":       "gemini-3.1-pro",
							"gemini-4-neon":        "gemini-4-neon",
							"gemini-3-flash":       "gemini-3-flash",
							"gemini-nano-banana-3": "gemini-nano-banana-3",
							"gemini-3.1-pro-image": "gemini-3.1-pro-image",
							"veo-3.1-generate-001": "veo-3.1-generate-001",
						},
					},
				},
			},
		},
	}
	groupRepo := &directChannelGroupRepoStub{
		active: []Group{
			{ID: 19, Name: "Gemini", Platform: PlatformGemini, Status: StatusActive, SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 0.4},
		},
	}

	keys := NewAPIKeyService(nil, nil, groupRepo, nil, nil, nil, cfg)
	gwSvc := &GatewayService{
		accountRepo:    acctRepo,
		billingService: NewBillingService(cfg, nil),
		cfg:            cfg,
	}

	ch, err := gwSvc.ResolvePlaygroundGeminiDirectChannel(t.Context(), keys, nil, &User{ID: 7})
	require.NoError(t, err)
	require.Equal(t, PlaygroundDirectChannelGemini, ch.ChannelID)
	require.Equal(t, "Google Gemini", ch.Name)
	require.Equal(t, int64(19), ch.PricingGroup.ID)
	require.Equal(t, 0.4, ch.EffectiveRateMultiplier)
	require.Len(t, ch.Accounts, 1)
	require.Equal(t, int64(12), ch.Accounts[0].ID)
	require.Equal(t, "gemini-4-neon", ch.DefaultModel)

	ids := make([]string, 0, len(ch.Models))
	for _, m := range ch.Models {
		ids = append(ids, m.ID)
	}
	require.Equal(t, "gemini-4-neon", ids[0])
	require.NotContains(t, ids, "gemini-nano-banana-3")
	require.NotContains(t, ids, "gemini-3.1-pro-image")
	require.NotContains(t, ids, "veo-3.1-generate-001")
}

func TestResolvePlaygroundGeminiDirectChannel_EmptyMappingFallsBackToAllowlistAndDefaults(t *testing.T) {
	cfg := &config.Config{}
	acctRepo := &directChannelAccountRepoStub{
		byPlatform: map[string][]Account{
			PlatformGemini: {
				{
					ID: 20, Name: "gemini-wildcard-key", Platform: PlatformGemini, Type: AccountTypeAPIKey,
					Status: StatusActive, Schedulable: true, Priority: 1,
					Credentials: map[string]any{"api_key": "AIza-wildcard"},
				},
			},
		},
	}
	groupRepo := &directChannelGroupRepoStub{
		active: []Group{
			{
				ID: 21, Name: "Gemini", Platform: PlatformGemini, Status: StatusActive,
				SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 0.5,
				ModelAllowlist: GroupModelAllowlist{
					Enabled: true,
					Models:  []string{"gemini-4-neon", "gemini-3.1-pro", "gemini-nano-banana-3"},
				},
			},
		},
	}

	keys := NewAPIKeyService(nil, nil, groupRepo, nil, nil, nil, cfg)
	gwSvc := &GatewayService{
		accountRepo:    acctRepo,
		billingService: NewBillingService(cfg, nil),
		cfg:            cfg,
	}

	ch, err := gwSvc.ResolvePlaygroundGeminiDirectChannel(t.Context(), keys, nil, &User{ID: 7})
	require.NoError(t, err)
	require.Equal(t, "gemini-4-neon", ch.DefaultModel)
	require.Len(t, ch.Models, 2)
	require.Equal(t, "gemini-4-neon", ch.Models[0].ID)
	require.Equal(t, "gemini-3.1-pro", ch.Models[1].ID)
}
