package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type syntheticProbeRepo struct {
	AccountRepository
	account *Account
	writes  []string
}

func (r *syntheticProbeRepo) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}
func (r *syntheticProbeRepo) SetError(context.Context, int64, string) error {
	r.writes = append(r.writes, "account_error")
	return nil
}
func (r *syntheticProbeRepo) SetRateLimited(context.Context, int64, time.Time) error {
	r.writes = append(r.writes, "rate_limit")
	return nil
}
func (r *syntheticProbeRepo) SetOverloaded(context.Context, int64, time.Time) error {
	r.writes = append(r.writes, "overload_cooldown")
	return nil
}
func (r *syntheticProbeRepo) SetTempUnschedulable(context.Context, int64, time.Time, string) error {
	r.writes = append(r.writes, "temporary_unschedulable")
	return nil
}
func (r *syntheticProbeRepo) SetModelRateLimit(context.Context, int64, string, time.Time, ...string) error {
	r.writes = append(r.writes, "model_rate_limit")
	return nil
}
func (r *syntheticProbeRepo) UpdateExtra(context.Context, int64, map[string]any) error {
	r.writes = append(r.writes, "extra")
	return nil
}
func (r *syntheticProbeRepo) ClearError(context.Context, int64) error {
	r.writes = append(r.writes, "clear_error")
	return nil
}
func (r *syntheticProbeRepo) UpdateSessionWindow(context.Context, int64, *time.Time, *time.Time, string) error {
	r.writes = append(r.writes, "session_window")
	return nil
}

type syntheticProbeCache struct {
	TempUnschedCache
	writes int
}

func (c *syntheticProbeCache) SetTempUnsched(context.Context, int64, *TempUnschedState) error {
	c.writes++
	return nil
}

func syntheticProbeTestResponse(status int) *http.Response {
	resp := &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":{"type":"upstream_error","message":"upstream unavailable"}}`))}
	resp.Header.Set("Retry-After", "40")
	resp.Header.Set("x-codex-primary-used-percent", "100")
	resp.Header.Set("x-codex-primary-reset-after-seconds", "40")
	return resp
}

func TestAccountTestSyntheticProbeProviderMatrix(t *testing.T) {
	for _, provider := range []struct {
		name, platform, model, mode string
		checkWrite                  map[int]string
	}{
		{"Claude", PlatformAnthropic, "claude-haiku-4-5", "", map[int]string{403: "account_error"}},
		{"OpenAI", PlatformOpenAI, "gpt-5.4-mini", "", map[int]string{401: "account_error", 429: "rate_limit"}},
		{"Grok", PlatformGrok, "grok-4.3", AccountTestModeGrokText, map[int]string{401: "temporary_unschedulable", 403: "temporary_unschedulable", 500: "temporary_unschedulable", 503: "temporary_unschedulable", 529: "temporary_unschedulable"}},
		{"CN", PlatformKimi, "kimi-for-coding", "", map[int]string{401: "account_error"}},
		{"TypeSafe", PlatformTypeSafe, "gpt-5.4-mini", "", map[int]string{401: "account_error", 403: "account_error"}},
		{"compact", PlatformOpenAI, "gpt-5.4-mini", AccountTestModeCompact, map[int]string{401: "account_error", 429: "rate_limit"}},
	} {
		for _, status := range []int{401, 403, 429, 500, 503, 529, 599} {
			t.Run(fmt.Sprintf("%s/%d", provider.name, status), func(t *testing.T) {
				for _, synthetic := range []bool{false, true} {
					account := &Account{ID: 101, Platform: provider.platform, Type: AccountTypeAPIKey, Status: StatusActive, Concurrency: 1,
						Credentials: map[string]any{"api_key": "test-placeholder", "base_url": "https://example.com/v1"}}
					if provider.platform == PlatformKimi {
						account.Credentials["account_mode"] = AccountModeCoding
						account.Credentials["api_protocol"] = APIProtocolChatCompletions
					}
					if status == 599 {
						account.Credentials["custom_error_codes_enabled"] = true
						account.Credentials["custom_error_codes"] = []any{float64(599)}
					}
					repo := &syntheticProbeRepo{account: account}
					upstream := &httpUpstreamRecorder{resp: syntheticProbeTestResponse(status)}
					recorder := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(recorder)
					c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/accounts/101/test", nil)
					if synthetic {
						c.Request = c.Request.WithContext(WithSyntheticProbe(c.Request.Context()))
					}
					svc := &AccountTestService{accountRepo: repo, httpUpstream: upstream, cfg: &config.Config{}}
					require.Error(t, svc.TestAccountConnection(c, account.ID, provider.model, "", provider.mode))
					require.NotNil(t, upstream.lastReq, recorder.Body.String())
					if synthetic {
						require.Empty(t, repo.writes)
						if action := provider.checkWrite[status]; action != "" {
							events := strings.Split(strings.TrimSpace(recorder.Body.String()), "\n\n")
							last := strings.TrimPrefix(events[len(events)-1], "data: ")
							actions := gjson.Get(last, "would_apply").Array()
							require.Contains(t, gjsonActions(actions), action)
						}
					} else if action := provider.checkWrite[status]; action != "" {
						require.Contains(t, repo.writes, action)
					}
				}
			})
		}
	}
}

func TestChannelMonitorV3SyntheticProbeAndRateLimitControl(t *testing.T) {
	for _, tc := range []struct {
		status        int
		write, action string
	}{
		{401, "account_error", "account_error"},
		{403, "account_error", "account_error"},
		{429, "rate_limit", "rate_limit"},
		{500, "", ""},
		{503, "", ""},
		{529, "overload_cooldown", "overload_cooldown"},
		{599, "account_error", "custom_error"},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			account := newAnthropicAPIKeyAccountForTest()
			if tc.status == 599 {
				account.Credentials["custom_error_codes_enabled"] = true
				account.Credentials["custom_error_codes"] = []any{float64(599)}
			}
			repo := &syntheticProbeRepo{account: account}
			cache := &syntheticProbeCache{}
			limit := &RateLimitService{accountRepo: repo, tempUnschedCache: cache, cfg: &config.Config{}}
			upstream := &anthropicHTTPUpstreamRecorder{resp: syntheticProbeTestResponse(tc.status)}
			gateway := newForwardPartialUsageServiceForTest(upstream)
			gateway.accountRepo, gateway.rateLimitService = repo, limit
			probe := &channelMonitorV3GatewayProbe{gateway: gateway}
			result := probe.checkAccount(context.Background(), &Group{ID: 10, Platform: PlatformAnthropic}, "claude-haiku-4-5", account)
			require.NotNil(t, upstream.lastReq)
			require.Equal(t, "failure", result.Outcome)
			require.Empty(t, repo.writes)
			require.Zero(t, cache.writes)
			if tc.action != "" {
				require.Contains(t, result.WouldApply, tc.action)
			}
			response := syntheticProbeTestResponse(tc.status)
			t.Cleanup(func() { _ = response.Body.Close() })
			limit.HandleUpstreamError(context.Background(), account, tc.status, response.Header, []byte(`{"error":{"message":"upstream unavailable"}}`))
			if tc.write == "" {
				require.Empty(t, repo.writes)
			} else {
				require.Contains(t, repo.writes, tc.write)
			}
		})
	}
}

func gjsonActions(values []gjson.Result) []string {
	actions := make([]string, 0, len(values))
	for _, value := range values {
		actions = append(actions, value.String())
	}
	return actions
}

func (r *syntheticProbeRepo) ClearErrorForScheduledTest(_ context.Context, _ *Account) (bool, error) {
	r.writes = append(r.writes, "clear_error")
	return true, nil
}

func (r *syntheticProbeRepo) ClearRateLimitsForScheduledTest(_ context.Context, _ *Account, global, model bool) (bool, error) {
	if global {
		r.writes = append(r.writes, "clear_global_limit")
	}
	if model {
		r.writes = append(r.writes, "clear_model_limit")
	}
	return global || model, nil
}

func TestScheduledTestRecoveryClearsOnlyObservedErrorAndLimits(t *testing.T) {
	future := time.Now().Add(time.Hour)
	for _, tc := range []struct {
		name, status             string
		global, model, synthetic bool
		want                     []string
	}{
		{name: "healthy with independent cooldowns", status: StatusActive},
		{name: "disabled and limited", status: StatusDisabled, global: true, model: true},
		{name: "marked even when limited", status: StatusError, global: true, synthetic: true},
		{name: "error", status: StatusError, want: []string{"clear_error"}},
		{name: "global limited", status: StatusActive, global: true, want: []string{"clear_global_limit"}},
		{name: "model limited", status: StatusActive, model: true, want: []string{"clear_model_limit"}},
		{name: "error and limited", status: StatusError, model: true, want: []string{"clear_error", "clear_model_limit"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := &Account{ID: 1, Status: tc.status, TempUnschedulableUntil: &future, OverloadUntil: &future}
			if tc.global {
				account.RateLimitResetAt = &future
			}
			if tc.model {
				account.Extra = map[string]any{"model_rate_limits": map[string]any{"model": map[string]any{"rate_limit_reset_at": future.Format(time.RFC3339)}}}
			}
			ctx := t.Context()
			if tc.synthetic {
				ctx = WithSyntheticProbe(ctx)
			}
			repo := &syntheticProbeRepo{account: account}
			s := &RateLimitService{accountRepo: repo}
			_, err := s.recoverAccountAfterSuccessfulScheduledTest(ctx, 1)
			require.NoError(t, err)
			require.Equal(t, tc.want, repo.writes)
		})
	}
}

type syntheticProbeRuntimeBlocker struct {
	blocked []string
	cleared []int64
}

func (b *syntheticProbeRuntimeBlocker) BlockAccountScheduling(_ *Account, _ time.Time, reason string) {
	b.blocked = append(b.blocked, reason)
}

func (b *syntheticProbeRuntimeBlocker) ClearAccountSchedulingBlock(accountID int64) {
	b.cleared = append(b.cleared, accountID)
}

type syntheticProbeErrUpstream struct {
	err   error
	calls int
}

func (u *syntheticProbeErrUpstream) Do(*http.Request, string, int64, int) (*http.Response, error) {
	u.calls++
	return nil, u.err
}

func (u *syntheticProbeErrUpstream) DoWithTLS(*http.Request, string, int64, int, *tlsfingerprint.Profile) (*http.Response, error) {
	u.calls++
	return nil, u.err
}

func TestOpenAIAccountTestSyntheticProbeKeepsPluginRouting(t *testing.T) {
	manager := &PluginManager{}
	manager.route.Store(&pluginRoute{pluginID: 1, rolloutPercent: 100, unavailable: "plugin_selected"})
	upstream := &pluginRoutingHTTPUpstream{}
	svc := &AccountTestService{
		pluginManager: manager,
		httpUpstream:  upstream,
	}
	account := &Account{ID: 201, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Concurrency: 1}

	// 普通合成探针（管理员默认测试 / 定时测试）仍应走插件路径，与生产一致。
	req := httptest.NewRequest(http.MethodPost, "https://example.com/v1/responses", nil).
		WithContext(WithSyntheticProbe(context.Background()))
	_, err := svc.doOpenAIAccountTestUpstream(req, "", account, false)
	require.Error(t, err)
	require.Zero(t, upstream.doCalls)

	// 仅显式标记 HTTPUpstreamProbe（如 ModelTrace）才绕过插件直走 HTTPUpstream。
	probeReq := httptest.NewRequest(http.MethodPost, "https://example.com/v1/responses", nil).
		WithContext(WithHTTPUpstreamProbe(WithSyntheticProbe(context.Background())))
	resp, err := svc.doOpenAIAccountTestUpstream(probeReq, "", account, false)
	require.NoError(t, err)
	require.NotNil(t, resp)
	_ = resp.Body.Close()
	require.Equal(t, 1, upstream.doCalls)
}

func TestOpenAIChannelMonitorV3TransportErrorDoesNotMutateOrBlock(t *testing.T) {
	account := &Account{
		ID:          202,
		Name:        "openai-transport-probe",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Concurrency: 1,
		Credentials: map[string]any{
			"api_key":  "test-placeholder",
			"base_url": "https://example.com/v1",
		},
	}
	repo := &syntheticProbeRepo{account: account}
	errUpstream := &syntheticProbeErrUpstream{
		err: errors.New("dial tcp 198.51.100.1:443: connect: connection refused"),
	}
	openaiSvc := &OpenAIGatewayService{
		accountRepo:  repo,
		httpUpstream: errUpstream,
		cfg:          &config.Config{},
	}
	probe := &channelMonitorV3GatewayProbe{openai: openaiSvc}

	result := probe.checkAccount(context.Background(), &Group{ID: 11, Platform: PlatformOpenAI}, "gpt-5.4-mini", account)
	require.Equal(t, 1, errUpstream.calls)
	require.Equal(t, "failure", result.Outcome)
	require.Empty(t, repo.writes)
	require.False(t, openaiSvc.isOpenAIAccountRuntimeBlocked(account))
	require.Contains(t, result.WouldApply, "temporary_unschedulable")

	// 非探针对照组应正常写库并设置内存阻断。
	openaiSvc.tempUnscheduleOpenAITransportError(context.Background(), account, "connection refused", time.Minute)
	require.Contains(t, repo.writes, "temporary_unschedulable")
	require.True(t, openaiSvc.isOpenAIAccountRuntimeBlocked(account))
}

func TestCheckErrorPolicyTempUnschedSyntheticProbeDoesNotCallRuntimeBlocker(t *testing.T) {
	account := &Account{
		ID:       203,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Status:   StatusActive,
		Credentials: map[string]any{
			"temp_unschedulable_enabled": true,
			"temp_unschedulable_rules": []any{
				map[string]any{
					"error_code":       503,
					"keywords":         []any{"upstream overloaded"},
					"duration_minutes": 10,
					"description":      "overload rule",
				},
			},
		},
	}
	repo := &syntheticProbeRepo{account: account}
	cache := &syntheticProbeCache{}
	blocker := &syntheticProbeRuntimeBlocker{}
	limit := &RateLimitService{
		accountRepo:      repo,
		tempUnschedCache: cache,
		runtimeBlocker:   blocker,
		cfg:              &config.Config{},
	}

	probeCtx := WithSyntheticProbe(context.Background())
	res := limit.CheckErrorPolicy(probeCtx, account, http.StatusServiceUnavailable, []byte("upstream overloaded"))
	require.Equal(t, ErrorPolicyTempUnscheduled, res)
	require.Empty(t, repo.writes)
	require.Zero(t, cache.writes)
	require.Empty(t, blocker.blocked)
	require.Contains(t, syntheticProbeActions(probeCtx), "temporary_unschedulable")

	// 非探针对照组应正常通知 runtimeBlocker 并写库写缓存。
	controlRes := limit.CheckErrorPolicy(context.Background(), account, http.StatusServiceUnavailable, []byte("upstream overloaded"))
	require.Equal(t, ErrorPolicyTempUnscheduled, controlRes)
	require.Contains(t, repo.writes, "temporary_unschedulable")
	require.Equal(t, 1, cache.writes)
	require.Equal(t, []string{"temp_unschedulable"}, blocker.blocked)

	// N3：定时测试清除 error 成功后应同步清理内存阻断。
	errAccount := &Account{ID: 203, Status: StatusError}
	repo.account = errAccount
	rec, err := limit.recoverAccountAfterSuccessfulScheduledTest(context.Background(), 203)
	require.NoError(t, err)
	require.True(t, rec.ClearedError)
	require.Equal(t, []int64{203}, blocker.cleared)
}
