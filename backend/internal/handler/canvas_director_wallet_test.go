package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type directorLedgerKeys struct{ service.APIKeyRepository }

func (directorLedgerKeys) EnsureDirectorLedgerID(context.Context, int64, int64) (int64, error) {
	return 81, nil
}

type directorBillingRecorder struct {
	service.UsageBillingRepository
	commands []*service.UsageBillingCommand
}

func (r *directorBillingRecorder) Apply(_ context.Context, cmd *service.UsageBillingCommand) (*service.UsageBillingApplyResult, error) {
	r.commands = append(r.commands, cmd)
	return &service.UsageBillingApplyResult{Applied: true}, nil
}

type directorTestUpstream struct{ service.HTTPUpstream }

func (directorTestUpstream) Do(*http.Request, string, int64, int) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}, "X-Request-Id": {"director-test"}},
		Body:       io.NopCloser(strings.NewReader(`{"id":"resp_director","object":"response","model":"gpt-5.4","status":"completed","output":[],"usage":{"input_tokens":1000,"output_tokens":100}}`)),
	}, nil
}

func TestCLIDirectorRecordsTeamChargeWithPersonalLedgerKey(t *testing.T) {
	cfg := &config.Config{}
	cfg.Default.RateMultiplier = 1
	recorder := &directorBillingRecorder{}
	gateway := service.NewOpenAIGatewayService(nil, &openAIWSUsageHandlerUsageLogRepoStub{}, recorder,
		nil, nil, nil, nil, cfg, nil, nil, service.NewBillingService(cfg, nil), nil, nil,
		directorTestUpstream{}, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
	h := &OpenAIGatewayHandler{
		gatewayService: gateway,
		apiKeyService:  service.NewAPIKeyService(directorLedgerKeys{}, nil, nil, nil, nil, nil, cfg),
	}
	wallet := &service.CanvasDirectorResolvedWallet{
		PricingGroup: &service.Group{ID: 3, Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 1},
		Models:       []service.CanvasDirectorWalletModel{{ID: "gpt-5.4"}},
		Accounts: []*service.Account{{
			ID: 5, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true,
			Credentials: map[string]any{"api_key": "test", "base_url": "https://api.example.test"},
			Extra:       map[string]any{"openai_passthrough": true},
		}},
	}
	actor := &service.User{ID: 7}
	teamID := int64(23)
	decision := service.CLITeamBillingDecision{TeamID: &teamID, ActorUserID: actor.ID, BillingUserID: 42}
	ctx := service.WithCLIBillingDecision(t.Context(), decision)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	const path = "/api/v1/cli/v1/director/run"
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, path, nil)
	res, err := h.executeDirectorWalletResponses(c, wallet, actor, "gpt-5.4", []byte(`{"model":"gpt-5.4","input":"test","stream":false}`), path, false)
	require.NoError(t, err)
	require.NoError(t, res.BillingErr)
	require.Len(t, recorder.commands, 1)
	cmd := recorder.commands[0]
	require.Equal(t, actor.ID, cmd.UserID)
	require.Equal(t, int64(81), cmd.APIKeyID)
	require.Nil(t, cmd.TeamBilling)
	require.Equal(t, decision.TeamID, cmd.CLITeamID)
	require.Equal(t, decision.BillingUserID, cmd.CLITeamBillingUserID)
	require.True(t, cmd.DisallowBonusBalance)
	require.Positive(t, cmd.BalanceCost)
}

func TestStripDirectorCodexHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("Originator", "codex_cli_rs")
	h.Set("X-Codex-Window-ID", "win_123")
	h.Set("X-OpenAI-Client-User-Agent", "codex/1.0")
	h.Set("User-Agent", "codex_cli_rs/0.1")
	h.Set("X-Client-Request-ID", "11111111-1111-4111-8111-111111111111")

	stripDirectorCodexHeaders(h)

	require.Empty(t, h.Get("Originator"))
	require.Empty(t, h.Get("X-Codex-Window-ID"))
	require.Empty(t, h.Get("X-OpenAI-Client-User-Agent"))
	require.Equal(t, "sub2-director/1.0", h.Get("User-Agent"))
	require.Equal(t, "11111111-1111-4111-8111-111111111111", h.Get("X-Client-Request-ID"))
}

func TestWebDirectorCatalogFallbackWhenWalletUnconfigured(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	gw := &OpenAIGatewayHandler{
		cfg: &config.Config{
			Gateway: config.GatewayConfig{
				CreativeCanvasEnabled: true,
				PlaygroundEnabled:     true,
			},
		},
	}
	r.GET("/director/catalog", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		c.Next()
	}, gw.WebDirectorCatalog(nil))

	req := httptest.NewRequest(http.MethodGet, "/director/catalog", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var body struct {
		Code int `json:"code"`
		Data struct {
			Mode    string `json:"mode"`
			Enabled bool   `json:"enabled"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "playground", body.Data.Mode)
	require.True(t, body.Data.Enabled)
}

func TestPlaygroundWalletCatalogFallbackWhenUnconfigured(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	gw := &OpenAIGatewayHandler{
		cfg: &config.Config{
			Gateway: config.GatewayConfig{
				PlaygroundEnabled: true,
			},
		},
	}
	r.GET("/playground/wallet/catalog", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		c.Next()
	}, gw.PlaygroundWalletCatalog(nil))

	req := httptest.NewRequest(http.MethodGet, "/playground/wallet/catalog", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var body struct {
		Code int `json:"code"`
		Data struct {
			Enabled             bool   `json:"enabled"`
			FundingSource       string `json:"funding_source"`
			BonusBalanceAllowed bool   `json:"bonus_balance_allowed"`
			Models              []any  `json:"models"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.False(t, body.Data.Enabled)
	require.Equal(t, "permanent_balance_only", body.Data.FundingSource)
	require.False(t, body.Data.BonusBalanceAllowed)
	require.Empty(t, body.Data.Models)
}

func TestPlaygroundWalletResponsesUnavailableWhenUnconfigured(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	gw := &OpenAIGatewayHandler{
		cfg: &config.Config{
			Gateway: config.GatewayConfig{
				PlaygroundEnabled: true,
			},
		},
	}
	r.POST("/playground/wallet/v1/responses", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		c.Next()
	}, gw.PlaygroundWalletResponses(nil))

	req := httptest.NewRequest(http.MethodPost, "/playground/wallet/v1/responses", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	require.Contains(t, rec.Body.String(), "WALLET_UNAVAILABLE")
}

type playgroundDirectAccountRepoStub struct {
	service.AccountRepository
	byPlatform map[string][]service.Account
}

func (r *playgroundDirectAccountRepoStub) ListSchedulableByPlatform(_ context.Context, platform string) ([]service.Account, error) {
	return append([]service.Account(nil), r.byPlatform[platform]...), nil
}

type playgroundDirectGroupRepoStub struct {
	service.GroupRepository
	active []service.Group
}

func (r *playgroundDirectGroupRepoStub) ListActive(_ context.Context) ([]service.Group, error) {
	return append([]service.Group(nil), r.active...), nil
}

type playgroundDirectUserRepoStub struct {
	service.UserRepository
	user *service.User
}

func (r *playgroundDirectUserRepoStub) GetByID(_ context.Context, id int64) (*service.User, error) {
	if r.user != nil && r.user.ID == id {
		cp := *r.user
		return &cp, nil
	}
	return nil, service.ErrUserNotFound
}

func TestPlaygroundDirectCatalogReturnsOpenAIAndGeminiPlatformChannels(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	cfg.Gateway.PlaygroundEnabled = true
	cfg.Default.RateMultiplier = 1

	acctRepo := &playgroundDirectAccountRepoStub{
		byPlatform: map[string][]service.Account{
			service.PlatformOpenAI: {
				{
					ID: 1, Name: "openai-key", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
					Status: service.StatusActive, Schedulable: true, Priority: 1,
					Credentials: map[string]any{
						"api_key": "sk-test",
						"model_mapping": map[string]any{
							"gpt-6.3-astra": "gpt-6.3-astra",
							"gpt-5.4":       "gpt-5.4",
						},
					},
				},
			},
			service.PlatformGemini: {
				{
					ID: 2, Name: "gemini-key", Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey,
					Status: service.StatusActive, Schedulable: true, Priority: 1,
					Credentials: map[string]any{
						"api_key": "AIza-test",
						"model_mapping": map[string]any{
							"gemini-4-neon":  "gemini-4-neon",
							"gemini-3.1-pro": "gemini-3.1-pro",
						},
					},
				},
			},
			service.PlatformAnthropic: {
				{
					ID: 234, Name: "Claude 网页直连 (ClewdR)", Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
					Status: service.StatusActive, Schedulable: true, Priority: 1, GroupIDs: []int64{56},
					Extra: map[string]any{service.AccountExtraPlaygroundWebChatOnlyKey: true},
					Credentials: map[string]any{
						"api_key":  "clewdr-test",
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
	groupRepo := &playgroundDirectGroupRepoStub{
		active: []service.Group{
			{ID: 6, Name: "按量", Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 0.3},
			{ID: 9, Name: "按量", Platform: service.PlatformGemini, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 0.4},
			{ID: 56, Name: "Claude 网页对话", Platform: service.PlatformAnthropic, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 0.5, IsExclusive: true},
		},
	}
	userRepo := &playgroundDirectUserRepoStub{
		user: &service.User{ID: 7, Status: service.StatusActive, Balance: 50},
	}

	keys := service.NewAPIKeyService(directorLedgerKeys{}, userRepo, groupRepo, nil, nil, nil, cfg)
	billing := service.NewBillingService(cfg, nil)
	oaSvc := service.NewOpenAIGatewayService(acctRepo, &openAIWSUsageHandlerUsageLogRepoStub{}, nil,
		nil, nil, nil, nil, cfg, nil, nil, billing, nil, nil,
		nil, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
	gwSvc := service.NewGatewayService(acctRepo, groupRepo, &openAIWSUsageHandlerUsageLogRepoStub{}, nil, nil,
		nil, nil, nil, cfg, nil, nil, billing, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	oaHandler := &OpenAIGatewayHandler{cfg: cfg, gatewayService: oaSvc, apiKeyService: keys}
	gwHandler := &GatewayHandler{cfg: cfg, gatewayService: gwSvc, apiKeyService: keys}

	r := gin.New()
	r.GET("/playground/wallet/catalog", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		c.Next()
	}, oaHandler.PlaygroundDirectCatalog(nil, gwHandler, nil))

	req := httptest.NewRequest(http.MethodGet, "/playground/wallet/catalog", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var body struct {
		Code int `json:"code"`
		Data struct {
			Enabled  bool `json:"enabled"`
			Channels []struct {
				ChannelID           string  `json:"channel_id"`
				Platform            string  `json:"platform"`
				Name                string  `json:"name"`
				DefaultModel        string  `json:"default_model"`
				RateMultiplier      float64 `json:"rate_multiplier"`
				BonusBalanceAllowed bool    `json:"bonus_balance_allowed"`
				Models              []struct {
					Name            string `json:"name"`
					DefaultProtocol string `json:"default_protocol"`
				} `json:"models"`
			} `json:"channels"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.True(t, body.Data.Enabled)
	require.Len(t, body.Data.Channels, 3)

	require.Equal(t, "openai", body.Data.Channels[0].ChannelID)
	require.Equal(t, "OpenAI GPT", body.Data.Channels[0].Name)
	require.Equal(t, "gpt-6.3-astra", body.Data.Channels[0].DefaultModel)
	require.Equal(t, "openai_responses", body.Data.Channels[0].Models[0].DefaultProtocol)
	require.False(t, body.Data.Channels[0].BonusBalanceAllowed)

	require.Equal(t, "gemini", body.Data.Channels[1].ChannelID)
	require.Equal(t, "Google Gemini", body.Data.Channels[1].Name)
	require.Equal(t, "gemini-4-neon", body.Data.Channels[1].DefaultModel)
	require.Equal(t, "gemini_native", body.Data.Channels[1].Models[0].DefaultProtocol)
	require.False(t, body.Data.Channels[1].BonusBalanceAllowed)

	require.Equal(t, "anthropic", body.Data.Channels[2].ChannelID)
	require.Equal(t, "Anthropic Claude", body.Data.Channels[2].Name)
	require.Equal(t, "claude-sonnet-5-6", body.Data.Channels[2].DefaultModel)
	require.Equal(t, 0.5, body.Data.Channels[2].RateMultiplier)
	require.Equal(t, "anthropic_messages", body.Data.Channels[2].Models[0].DefaultProtocol)
	require.Len(t, body.Data.Channels[2].Models, 2)
	require.False(t, body.Data.Channels[2].BonusBalanceAllowed)
}

func TestPlaygroundWalletAnthropicRejectsToolsAndStripsAgentHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	cfg.Gateway.PlaygroundEnabled = true

	acctRepo := &playgroundDirectAccountRepoStub{
		byPlatform: map[string][]service.Account{
			service.PlatformAnthropic: {
				{
					ID: 234, Name: "Claude 网页直连 (ClewdR)", Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey,
					Status: service.StatusActive, Schedulable: true, Priority: 1, GroupIDs: []int64{56},
					Extra: map[string]any{service.AccountExtraPlaygroundWebChatOnlyKey: true},
					Credentials: map[string]any{
						"api_key":  "clewdr-test",
						"base_url": "http://172.26.0.217:8484",
						"model_mapping": map[string]any{
							"claude-sonnet-5-6": "claude-sonnet-5-6",
							"claude-haiku-5-5":  "claude-haiku-5-5",
						},
					},
				},
			},
		},
	}
	groupRepo := &playgroundDirectGroupRepoStub{
		active: []service.Group{
			{ID: 56, Name: "Claude 网页对话", Platform: service.PlatformAnthropic, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 0.5, IsExclusive: true},
		},
	}
	userRepo := &playgroundDirectUserRepoStub{
		user: &service.User{ID: 7, Status: service.StatusActive, Balance: 50},
	}

	keys := service.NewAPIKeyService(directorLedgerKeys{}, userRepo, groupRepo, nil, nil, nil, cfg)
	gwSvc := service.NewGatewayService(acctRepo, groupRepo, &openAIWSUsageHandlerUsageLogRepoStub{}, nil, nil,
		nil, nil, nil, cfg, nil, nil, service.NewBillingService(cfg, nil), nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	gwHandler := &GatewayHandler{
		cfg:            cfg,
		gatewayService: gwSvc,
		apiKeyService:  keys,
	}

	r := gin.New()
	r.POST("/playground/wallet/v1/messages", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		c.Next()
	}, gwHandler.PlaygroundWalletAnthropic(nil))

	// Tool declaration must be rejected with 403 WEB_CHAT_ONLY_NO_TOOLS
	reqTools := httptest.NewRequest(http.MethodPost, "/playground/wallet/v1/messages", strings.NewReader(`{"model":"claude-sonnet-5-6","tools":[{"name":"bash","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"hi"}]}`))
	recTools := httptest.NewRecorder()
	r.ServeHTTP(recTools, reqTools)
	require.Equal(t, http.StatusForbidden, recTools.Code)
	require.Contains(t, recTools.Body.String(), "WEB_CHAT_ONLY_NO_TOOLS")

	// Unsupported model (e.g. Opus) must be rejected with 400 MODEL_NOT_SUPPORTED
	reqOpus := httptest.NewRequest(http.MethodPost, "/playground/wallet/v1/messages", strings.NewReader(`{"model":"claude-opus-5-6","messages":[{"role":"user","content":"hi"}]}`))
	recOpus := httptest.NewRecorder()
	r.ServeHTTP(recOpus, reqOpus)
	require.Equal(t, http.StatusBadRequest, recOpus.Code)
	require.Contains(t, recOpus.Body.String(), "MODEL_NOT_SUPPORTED")

	// Header stripping removes agent/SDK identifiers while keeping X-Client-Request-ID
	hdr := http.Header{}
	hdr.Set("User-Agent", "claude-cli/2.1.193")
	hdr.Set("Anthropic-Beta", "claude-code-20250219,interleaved-thinking-2025-05-14")
	hdr.Set("X-Claude-Code", "1")
	hdr.Set("X-Stainless-Lang", "js")
	hdr.Set("X-App", "cli")
	hdr.Set("X-Client-Request-ID", "11111111-1111-4111-8111-111111111111")
	stripAnthropicWebChatHeaders(hdr)
	require.Equal(t, "sub2-playground-web/1.0", hdr.Get("User-Agent"))
	require.Empty(t, hdr.Get("Anthropic-Beta"))
	require.Empty(t, hdr.Get("X-Claude-Code"))
	require.Empty(t, hdr.Get("X-Stainless-Lang"))
	require.Empty(t, hdr.Get("X-App"))
	require.Equal(t, "11111111-1111-4111-8111-111111111111", hdr.Get("X-Client-Request-ID"))
}

func TestPlaygroundWalletGeminiRejectsUnsupportedActionAndModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	cfg.Gateway.PlaygroundEnabled = true

	acctRepo := &playgroundDirectAccountRepoStub{
		byPlatform: map[string][]service.Account{
			service.PlatformGemini: {
				{
					ID: 2, Name: "gemini-key", Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey,
					Status: service.StatusActive, Schedulable: true, Priority: 1,
					Credentials: map[string]any{
						"api_key":       "AIza-test",
						"model_mapping": map[string]any{"gemini-4-neon": "gemini-4-neon"},
					},
				},
			},
		},
	}
	groupRepo := &playgroundDirectGroupRepoStub{
		active: []service.Group{
			{ID: 9, Name: "Gemini", Platform: service.PlatformGemini, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 0.4},
		},
	}
	userRepo := &playgroundDirectUserRepoStub{
		user: &service.User{ID: 7, Status: service.StatusActive, Balance: 50},
	}

	keys := service.NewAPIKeyService(directorLedgerKeys{}, userRepo, groupRepo, nil, nil, nil, cfg)
	gwSvc := service.NewGatewayService(acctRepo, groupRepo, &openAIWSUsageHandlerUsageLogRepoStub{}, nil, nil,
		nil, nil, nil, cfg, nil, nil, service.NewBillingService(cfg, nil), nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	gwHandler := &GatewayHandler{
		cfg:                 cfg,
		gatewayService:      gwSvc,
		geminiCompatService: &service.GeminiMessagesCompatService{},
		apiKeyService:       keys,
	}

	r := gin.New()
	r.POST("/playground/wallet/v1beta/models/*modelAction", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		c.Next()
	}, gwHandler.PlaygroundWalletGemini(nil))

	// Unsupported action
	req1 := httptest.NewRequest(http.MethodPost, "/playground/wallet/v1beta/models/gemini-4-neon:predict", strings.NewReader(`{}`))
	rec1 := httptest.NewRecorder()
	r.ServeHTTP(rec1, req1)
	require.Equal(t, http.StatusForbidden, rec1.Code)

	// Unsupported / image model
	req2 := httptest.NewRequest(http.MethodPost, "/playground/wallet/v1beta/models/gemini-nano-banana-3:generateContent", strings.NewReader(`{"contents":[]}`))
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req2)
	require.Equal(t, http.StatusBadRequest, rec2.Code)
	require.Contains(t, rec2.Body.String(), "MODEL_NOT_SUPPORTED")
}
