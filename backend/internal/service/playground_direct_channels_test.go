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
	require.False(t, IsPlaygroundTextModel(PlazaModel{Name: "lyria-4", Platform: PlatformGemini}))
}

func TestValidateWebChatOnlyAnthropicBody_BlocksToolsAndAgents(t *testing.T) {
	// Clean pure chat requests pass
	require.NoError(t, ValidateWebChatOnlyAnthropicBody([]byte(`{"model":"claude-sonnet-5-6","stream":true,"max_tokens":1024,"messages":[{"role":"user","content":"你好"}]}`)))
	require.NoError(t, ValidateWebChatOnlyAnthropicBody([]byte(`{"model":"claude-sonnet-5-6","tools":[],"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}`)))

	// Any tool declaration, tool_choice, MCP, container, or tool_use/tool_result block is strictly rejected
	blocked := []string{
		`{"model":"claude-sonnet-5-6","tools":[{"name":"bash","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"claude-sonnet-5-6","tool_choice":{"type":"auto"},"messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"claude-sonnet-5-6","mcp_servers":[{"name":"fs","url":"https://example.test"}],"messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"claude-sonnet-5-6","container":"cnt_123","messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"claude-sonnet-5-6","messages":[{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"bash","input":{}}]}]}`,
		`{"model":"claude-sonnet-5-6","messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}]}`,
	}
	for _, payload := range blocked {
		require.ErrorIs(t, ValidateWebChatOnlyAnthropicBody([]byte(payload)), ErrPlaygroundWebChatOnly, payload)
	}
}

func TestResolvePlaygroundAnthropicDirectChannel_IsolatedWebChatOnlyAndSonnetDefault(t *testing.T) {
	cfg := &config.Config{}
	acctRepo := &directChannelAccountRepoStub{
		byPlatform: map[string][]Account{
			PlatformAnthropic: {
				{
					ID: 248, Name: "AIAPI CLI Relay", Platform: PlatformAnthropic, Type: AccountTypeAPIKey,
					Status: StatusActive, Schedulable: true, Priority: 1, GroupIDs: []int64{10},
					Credentials: map[string]any{
						"api_key": "sk-cli",
						"model_mapping": map[string]any{
							"claude-opus-5-6":   "claude-opus-5-6",
							"claude-sonnet-5-6": "claude-sonnet-5-6",
						},
					},
				},
				{
					ID: 234, Name: "Claude 网页直连 (ClewdR)", Platform: PlatformAnthropic, Type: AccountTypeAPIKey,
					Status: StatusActive, Schedulable: true, Priority: 5, GroupIDs: []int64{56},
					Extra: map[string]any{AccountExtraPlaygroundWebChatOnlyKey: true},
					Credentials: map[string]any{
						"api_key":  "clewdr-secret",
						"base_url": "http://172.26.0.217:8484",
						"model_mapping": map[string]any{
							"claude-haiku-5-5":  "claude-haiku-5-5",
							"claude-sonnet-5-6": "claude-sonnet-5-6",
						},
					},
				},
			},
		},
	}
	groupRepo := &directChannelGroupRepoStub{
		active: []Group{
			{ID: 10, Name: "Claude MAX", Platform: PlatformAnthropic, Status: StatusActive, SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 1.5, ClaudeCodeOnly: true},
			{
				ID: 56, Name: "Claude 网页对话", Platform: PlatformAnthropic, Status: StatusActive,
				SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 0.5, IsExclusive: true,
				ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"claude-sonnet-5-6", "claude-haiku-5-5"}},
			},
		},
	}

	keys := NewAPIKeyService(nil, nil, groupRepo, nil, nil, nil, cfg)
	gwSvc := &GatewayService{
		accountRepo:    acctRepo,
		billingService: NewBillingService(cfg, nil),
		cfg:            cfg,
	}

	ch, err := gwSvc.ResolvePlaygroundAnthropicDirectChannel(t.Context(), keys, nil, &User{ID: 7})
	require.NoError(t, err)
	require.Equal(t, PlaygroundDirectChannelAnthropic, ch.ChannelID)
	require.Equal(t, "Anthropic Claude", ch.Name)
	require.Equal(t, int64(56), ch.PricingGroup.ID)
	require.Equal(t, 0.5, ch.EffectiveRateMultiplier)
	require.Len(t, ch.Accounts, 1)
	require.Equal(t, int64(234), ch.Accounts[0].ID)
	require.Equal(t, "claude-sonnet-5-6", ch.DefaultModel)
	require.Len(t, ch.Models, 2)
	require.Equal(t, "claude-sonnet-5-6", ch.Models[0].ID)
	require.Equal(t, "claude-haiku-5-5", ch.Models[1].ID)

	// Guard: ordinary scheduling and GatewayService.Forward reject playground_web_chat_only accounts outside web-chat context.
	webAcct := ch.Accounts[0]
	require.False(t, gwSvc.isAccountAllowedForPlatform(t.Context(), webAcct, PlatformAnthropic, false))
	require.True(t, gwSvc.isAccountAllowedForPlatform(WithPlaygroundWebChatOnly(t.Context()), webAcct, PlatformAnthropic, false))

	cleanParsed, err := ParseGatewayRequest(NewRequestBodyRef([]byte(`{"model":"claude-sonnet-5-6","messages":[{"role":"user","content":"hi"}]}`)), PlatformAnthropic)
	require.NoError(t, err)
	_, err = gwSvc.Forward(t.Context(), nil, webAcct, cleanParsed)
	require.ErrorIs(t, err, ErrPlaygroundWebChatOnly)

	toolParsed, err := ParseGatewayRequest(NewRequestBodyRef([]byte(`{"model":"claude-sonnet-5-6","tools":[{"name":"bash","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"hi"}]}`)), PlatformAnthropic)
	require.NoError(t, err)
	_, err = gwSvc.Forward(WithPlaygroundWebChatOnly(t.Context()), nil, webAcct, toolParsed)
	require.ErrorIs(t, err, ErrPlaygroundWebChatOnly)
}
