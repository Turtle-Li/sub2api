package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type teamReloadFunc func(context.Context, *service.APIKey) (*service.APIKey, error)

func (f teamReloadFunc) ReloadTeamGatewayKey(ctx context.Context, key *service.APIKey) (*service.APIKey, error) {
	return f(ctx, key)
}

func TestTeamGatewayWSRefreshPolicyAndModels(t *testing.T) {
	previous := &service.APIKey{Group: &service.Group{}, Team: &service.APIKeyTeamSnapshot{Binding: service.TeamScopeLimits{AllowedModels: []string{"old"}}}}
	latest := &service.APIKey{Group: &service.Group{}, Team: &service.APIKeyTeamSnapshot{Binding: service.TeamScopeLimits{AllowedModels: []string{"new"}}}}
	key, err := refreshTeamWSTurn(t.Context(), teamReloadFunc(func(context.Context, *service.APIKey) (*service.APIKey, error) { return latest, nil }), previous)
	require.NoError(t, err)
	require.Empty(t, blockedOpenAIWSTeamModelCandidate(key, []string{"new"}))
	require.Equal(t, "old", blockedOpenAIWSTeamModelCandidate(key, []string{"new", "old"}))
	_, err = refreshTeamWSTurn(t.Context(), teamReloadFunc(func(context.Context, *service.APIKey) (*service.APIKey, error) {
		return nil, service.ErrTeamGatewayPolicy
	}), previous)
	var closeError *service.OpenAIWSClientCloseError
	require.ErrorAs(t, err, &closeError)
	require.Equal(t, coderws.StatusPolicyViolation, closeError.StatusCode())
}

func TestTeamGatewayCodexBillingReason(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		writer := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(writer)
		c.Request = httptest.NewRequest(method, "/v1/responses", nil)
		c.Request.Header.Set("User-Agent", "codex_cli_rs/0.145.0")
		expectedStatus := http.StatusBadRequest
		if method == http.MethodGet {
			c.Request.Header.Set("Upgrade", "websocket")
			c.Request.Header.Set("Connection", "upgrade")
			expectedStatus = http.StatusUpgradeRequired
		}
		budget := infraerrors.TooManyRequests("TEAM_MEMBER_DAILY_BUDGET_EXCEEDED", "团队成员日预算不足。")
		for _, tc := range []struct {
			err                   error
			code, reason, message string
		}{
			{service.ErrTeamInsufficientBalance, "INSUFFICIENT_BALANCE", "TEAM_INSUFFICIENT_BALANCE", "团队钱包余额不足"},
			{budget, "USAGE_LIMIT_EXCEEDED", "TEAM_MEMBER_DAILY_BUDGET_EXCEEDED", "团队成员日预算不足"},
		} {
			w := httptest.NewRecorder()
			rpc, _ := gin.CreateTestContext(w)
			rpc.Request = c.Request
			status, code, message, _ := billingErrorDetails(tc.err, rpc)
			(&OpenAIGatewayHandler{}).handleStreamingAwareError(rpc, status, code, message, false)
			require.Equal(t, expectedStatus, w.Code)
			require.Equal(t, tc.code, w.Header().Get("X-Sub2-Error-Code"))
			require.Equal(t, tc.reason, w.Header().Get(service.TeamBillingReasonHeader))
			require.Contains(t, w.Body.String(), tc.message)
		}
	}
}

func TestTeamGatewayUsageDoesNotExposeWallet(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/usage", nil)
	c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 5, Team: &service.APIKeyTeamSnapshot{TeamID: 7, BillingTimezone: "UTC", KeyScope: "service"},
		TeamAttribution: &service.ResolvedTeamAttribution{}, User: &service.User{ID: 123, Balance: 654321.987}})
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 123})
	(&GatewayHandler{billingCacheService: &service.BillingCacheService{}}).Usage(c)
	require.Equal(t, http.StatusOK, w.Code)
	require.JSONEq(t, `{"mode":"team_budget","planName":"团队工作区","remaining":null,"usage":null,"daily_usage":null,"model_stats":null}`, w.Body.String())
}

type teamWSRuntimeKeyRepo struct {
	service.APIKeyRepository
	current atomic.Pointer[service.APIKey]
}

func (r *teamWSRuntimeKeyRepo) GetByKeyForAuth(context.Context, string) (*service.APIKey, error) {
	return r.current.Load(), nil
}

type teamWSBalanceCache struct{ service.BillingCache }

func (teamWSBalanceCache) GetUserBalance(context.Context, int64) (float64, error) { return 100, nil }
func (teamWSBalanceCache) ReserveInflightBalance(context.Context, int64, string, float64, float64, time.Duration) (bool, float64, error) {
	return true, 0, nil
}
func (teamWSBalanceCache) ReleaseInflightBalance(context.Context, int64, string) error { return nil }

func TestTeamGatewayWSRejectsNextTurnAfterMemberFrozen(t *testing.T) {
	secondForwarded := make(chan struct{}, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.CloseNow() }()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if _, _, err := conn.Read(ctx); err != nil {
			t.Error(err)
			return
		}
		if err := conn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.completed","response":{"id":"resp_team","model":"gpt-5.1","usage":{"input_tokens":1,"output_tokens":1}}}`)); err != nil {
			t.Error(err)
			return
		}
		if _, _, err := conn.Read(ctx); err == nil {
			secondForwarded <- struct{}{}
		}
	}))
	defer upstream.Close()
	repo := &teamWSRuntimeKeyRepo{}
	cache := &concurrencyCacheMock{
		acquireUserSlotFn:    func(context.Context, int64, int, string) (bool, error) { return true, nil },
		acquireAccountSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil },
	}
	accounts := []service.Account{newOpenAIWSModeHandlerAccount(9951, upstream.URL, service.OpenAIWSIngressModePassthrough)}
	harness := newOpenAIWSModeHandlerWithDependenciesHarness(t, accounts, 3, cache, nil, func(h *OpenAIGatewayHandler, key *service.APIKey, settings *service.SettingService) {
		key.Group = &service.Group{ID: *key.GroupID, Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 1}
		key.User.Concurrency = 1
		key.Status = service.StatusActive
		memberID := int64(43)
		key.Team = &service.APIKeyTeamSnapshot{TeamID: 44, KeyScope: "member", TeamStatus: service.StatusActive, BindingStatus: service.StatusActive, MemberUserID: &memberID, MemberStatus: service.StatusActive, MemberUserStatus: service.StatusActive, BillingTimezone: "UTC"}
		cfg := &config.Config{RunMode: config.RunModeStandard}
		h.apiKeyService = service.ProvideAPIKeyService(repo, nil, nil, nil, nil, nil, cfg, nil, nil, nil, settings)
		resolved, err := h.apiKeyService.AuthorizeTeamGatewayKey(t.Context(), key, nil)
		require.NoError(t, err)
		*key = *resolved
		initial := *key
		repo.current.Store(&initial)
		h.billingCacheService = service.NewBillingCacheService(teamWSBalanceCache{}, nil, nil, nil, nil, nil, &config.Config{RunMode: config.RunModeSimple}, nil)
		t.Cleanup(h.billingCacheService.Stop)
	}, map[string]string{service.SettingKeyTeamWorkspaceEnabled: "true"})
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	payload := []byte(`{"type":"response.create","model":"gpt-5.1","input":"test"}`)
	require.NoError(t, harness.clientConn.Write(ctx, coderws.MessageText, payload))
	_, event, err := harness.clientConn.Read(ctx)
	require.NoError(t, err)
	require.Contains(t, string(event), "response.completed")

	frozen := *repo.current.Load()
	team := *frozen.Team
	team.MemberStatus = "suspended"
	frozen.Team = &team
	repo.current.Store(&frozen)
	require.NoError(t, harness.clientConn.Write(ctx, coderws.MessageText, payload))
	_, _, err = harness.clientConn.Read(ctx)
	require.Equal(t, coderws.StatusPolicyViolation, coderws.CloseStatus(err), "%v", err)
	select {
	case <-harness.handlerDone:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.Empty(t, secondForwarded, "revoked member's next turn must never be forwarded")
}
