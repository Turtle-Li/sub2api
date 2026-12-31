//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type claudePaidFallbackSettingRepo struct {
	SettingRepository
	values map[string]string
}

func (r *claudePaidFallbackSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	if v, ok := r.values[key]; ok {
		return v, nil
	}
	return "", ErrSettingNotFound
}

func (r *claudePaidFallbackSettingRepo) Set(_ context.Context, key, value string) error {
	if r.values == nil {
		r.values = map[string]string{}
	}
	r.values[key] = value
	return nil
}

type claudePaidFallbackTestAccountRepo struct {
	AccountRepository
	accounts []*Account
}

func (r *claudePaidFallbackTestAccountRepo) GetByID(_ context.Context, id int64) (*Account, error) {
	for _, a := range r.accounts {
		if a.ID == id {
			cp := *a
			return &cp, nil
		}
	}
	return nil, ErrAccountNotFound
}

func (r *claudePaidFallbackTestAccountRepo) ListSchedulableByGroupIDAndPlatform(_ context.Context, groupID int64, platform string) ([]Account, error) {
	return r.ListSchedulableByGroupIDAndPlatforms(context.Background(), groupID, []string{platform})
}

func (r *claudePaidFallbackTestAccountRepo) ListSchedulableByGroupIDAndPlatforms(_ context.Context, groupID int64, platforms []string) ([]Account, error) {
	allow := make(map[string]bool, len(platforms))
	for _, p := range platforms {
		allow[p] = true
	}
	var out []Account
	for _, a := range r.accounts {
		if !allow[a.Platform] || !a.IsSchedulable() {
			continue
		}
		for _, ag := range a.AccountGroups {
			if ag.GroupID == groupID {
				out = append(out, *a)
				break
			}
		}
	}
	return out, nil
}

func (r *claudePaidFallbackTestAccountRepo) ListAllWithFilters(_ context.Context, _, _, _, _ string, groupID int64, _ string) ([]Account, error) {
	var out []Account
	for _, a := range r.accounts {
		if groupID == 0 {
			out = append(out, *a)
			continue
		}
		for _, ag := range a.AccountGroups {
			if ag.GroupID == groupID {
				out = append(out, *a)
				break
			}
		}
	}
	return out, nil
}

type claudePaidFallbackTestGroupRepo struct {
	GroupRepository
	groups map[int64]*Group
}

func (r *claudePaidFallbackTestGroupRepo) GetByIDLite(_ context.Context, id int64) (*Group, error) {
	if g, ok := r.groups[id]; ok {
		cp := *g
		return &cp, nil
	}
	return nil, ErrGroupNotFound
}

type claudePaidFallbackTestCache struct {
	GatewayCache
	sessions map[string]int64
}

func (c *claudePaidFallbackTestCache) GetSessionAccountID(_ context.Context, groupID int64, sessionHash string) (int64, error) {
	if id, ok := c.sessions[sessionHash]; ok {
		return id, nil
	}
	return 0, errors.New("cache miss")
}

func (c *claudePaidFallbackTestCache) SetSessionAccountID(_ context.Context, groupID int64, sessionHash string, accountID int64, _ time.Duration) error {
	if c.sessions == nil {
		c.sessions = make(map[string]int64)
	}
	c.sessions[sessionHash] = accountID
	return nil
}

func (c *claudePaidFallbackTestCache) DeleteSessionAccountID(_ context.Context, groupID int64, sessionHash string) error {
	delete(c.sessions, sessionHash)
	return nil
}

func (c *claudePaidFallbackTestCache) RefreshSessionTTL(_ context.Context, _ int64, _ string, _ time.Duration) error {
	return nil
}

type claudePaidFallbackTestOpsStore struct {
	PaidFallbackOpsStore
	starts  int
	unsents int
}

func (s *claudePaidFallbackTestOpsStore) StartAttempt(_ context.Context, _ PaidFallbackAttempt) error {
	s.starts++
	return nil
}

func (s *claudePaidFallbackTestOpsStore) FinishAttempt(_ context.Context, _, outcome string, _ int) error {
	if outcome == "not_sent" {
		s.unsents++
	}
	return nil
}

func newClaudePaidFallbackFixture(t *testing.T, accounts []*Account, enabled bool) (*GatewayService, *claudePaidFallbackSettingRepo, *claudePaidFallbackTestCache, *claudePaidFallbackTestOpsStore, *Group) {
	t.Helper()
	group := &Group{ID: 7, Name: "claude-main", Platform: PlatformAnthropic, Status: StatusActive, Hydrated: true}
	accountRepo := &claudePaidFallbackTestAccountRepo{accounts: accounts}
	groupRepo := &claudePaidFallbackTestGroupRepo{groups: map[int64]*Group{7: group}}
	cache := &claudePaidFallbackTestCache{sessions: map[string]int64{}}
	settingRepo := &claudePaidFallbackSettingRepo{values: map[string]string{}}
	raw, err := json.Marshal(PaidFallbackSettings{Enabled: enabled, GroupIDs: []int64{7}})
	require.NoError(t, err)
	settingRepo.values[settingKeyPaidFallback] = string(raw)

	opsStore := &claudePaidFallbackTestOpsStore{}
	settings := NewSettingService(settingRepo, nil)
	settings.SetPaidFallbackOpsStore(opsStore)

	cfg := &config.Config{}
	cfg.Gateway.Scheduling.LoadBatchEnabled = true
	svc := &GatewayService{
		accountRepo:    accountRepo,
		groupRepo:      groupRepo,
		cache:          cache,
		cfg:            cfg,
		settingService: settings,
	}
	return svc, settingRepo, cache, opsStore, group
}

func claudePaidFallbackBaseCtx(group *Group) context.Context {
	ctx := context.Background()
	ctx = context.WithValue(ctx, ctxkey.Group, group)
	ctx = WithPaidFallbackAPIKey(ctx, 11)
	ctx = WithPaidFallbackClaudeEligible(ctx)
	return ctx
}

func TestPaidFallbackClaudePlatformValidation(t *testing.T) {
	require.True(t, IsPaidFallbackSupportedPlatform(PlatformAnthropic))
	require.True(t, IsPaidFallbackSupportedPlatform(PlatformOpenAI))
	require.True(t, IsPaidFallbackSupportedPlatform(PlatformDeepseek))
	require.False(t, IsPaidFallbackSupportedPlatform(PlatformGemini))
	require.False(t, IsPaidFallbackSupportedPlatform(PlatformAntigravity))

	require.NoError(t, validatePaidFallbackExtra(PlatformAnthropic, map[string]any{PaidFallbackExtraKey: true}, nil))
	require.Error(t, validatePaidFallbackExtra(PlatformGemini, map[string]any{PaidFallbackExtraKey: true}, nil))
	require.Error(t, validatePaidFallbackExtra(PlatformAntigravity, map[string]any{PaidFallbackExtraKey: true}, nil))
}

func TestPaidFallbackClaudeSelectionAndOrdinaryRecoveryOverridesSticky(t *testing.T) {
	groupID := int64(7)
	ordinary := &Account{
		ID: 1, Name: "claude-ordinary", Platform: PlatformAnthropic, Type: AccountTypeOAuth,
		Status: StatusActive, Schedulable: true, Concurrency: 5, Priority: 1,
		AccountGroups: []AccountGroup{{AccountID: 1, GroupID: groupID}},
	}
	reserve := &Account{
		ID: 2, Name: "claude-reserve", Platform: PlatformAnthropic, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true, Concurrency: 5, Priority: 50,
		Extra:         map[string]any{PaidFallbackExtraKey: true},
		AccountGroups: []AccountGroup{{AccountID: 2, GroupID: groupID}},
	}
	svc, _, cache, opsStore, group := newClaudePaidFallbackFixture(t, []*Account{ordinary, reserve}, true)
	ctx := claudePaidFallbackBaseCtx(group)

	// 1. Ordinary healthy -> always uses ordinary account, never reserve.
	sel, err := svc.SelectAccountWithLoadAwareness(ctx, &groupID, "sess-claude", "claude-sonnet-4-5", nil, "", 100)
	require.NoError(t, err)
	require.EqualValues(t, 1, sel.Account.ID)
	require.Nil(t, sel.paidFallbackPermit)

	// 2. Ordinary rate-limited -> escalates to Claude paid fallback reserve.
	future := time.Now().Add(5 * time.Minute)
	ordinary.RateLimitResetAt = &future
	sel, err = svc.SelectAccountWithLoadAwareness(ctx, &groupID, "sess-claude", "claude-sonnet-4-5", nil, "", 100)
	require.NoError(t, err)
	require.EqualValues(t, 2, sel.Account.ID)
	require.NotNil(t, sel.paidFallbackPermit)

	// Simulate sticky session bound to fallback reserve during outage.
	cache.sessions["sess-claude"] = 2

	// Pre-send check passes while ordinary is still unavailable.
	sendCtx := WithPaidFallbackModelSend(WithPaidFallbackPublicModel(ContextWithSelectionProfitGate(ctx, sel), "claude-sonnet-4-5"))
	finish, err := BeginPaidFallbackHTTPAttempt(sendCtx, 2)
	require.NoError(t, err)
	require.NotNil(t, finish)
	require.Equal(t, 1, opsStore.starts)

	// 3. Ordinary recovers -> pre-send check blocks reserve with ErrPaidFallbackRestartRequired.
	ordinary.RateLimitResetAt = nil
	finish, err = BeginPaidFallbackHTTPAttempt(sendCtx, 2)
	require.ErrorIs(t, err, ErrPaidFallbackRestartRequired)
	require.Nil(t, finish)

	// 4. Next selection with the SAME sticky session bound to reserve (ID=2) MUST
	// immediately return the recovered ordinary account (ID=1) and override sticky.
	sel, err = svc.SelectAccountWithLoadAwareness(ctx, &groupID, "sess-claude", "claude-sonnet-4-5", nil, "", 100)
	require.NoError(t, err)
	require.EqualValues(t, 1, sel.Account.ID, "ordinary recovery must override paid fallback sticky binding")
	require.Nil(t, sel.paidFallbackPermit)
}

func TestPaidFallbackClaudeQuotaAndErrorTriggersAndBoundaries(t *testing.T) {
	groupID := int64(7)
	ordinary := &Account{
		ID: 1, Name: "claude-apikey-ordinary", Platform: PlatformAnthropic, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true, Concurrency: 5, Priority: 1,
		Extra:         map[string]any{"quota_limit": 10.0, "quota_used": 10.0},
		AccountGroups: []AccountGroup{{AccountID: 1, GroupID: groupID}},
	}
	reserve := &Account{
		ID: 2, Name: "claude-reserve", Platform: PlatformAnthropic, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true, Concurrency: 5, Priority: 50,
		Extra:         map[string]any{PaidFallbackExtraKey: true},
		AccountGroups: []AccountGroup{{AccountID: 2, GroupID: groupID}},
	}
	antigravityReserve := &Account{
		ID: 3, Name: "ag-reserve", Platform: PlatformAntigravity, Type: AccountTypeOAuth,
		Status: StatusActive, Schedulable: true, Concurrency: 5, Priority: 1,
		Extra:         map[string]any{PaidFallbackExtraKey: true, "mixed_scheduling": true},
		AccountGroups: []AccountGroup{{AccountID: 3, GroupID: groupID}},
	}
	svc, settingRepo, _, _, group := newClaudePaidFallbackFixture(t, []*Account{ordinary, reserve, antigravityReserve}, true)
	ctx := claudePaidFallbackBaseCtx(group)

	// Quota exceeded on ordinary APIKey triggers native Anthropic reserve only (not Antigravity).
	sel, err := svc.SelectAccountWithLoadAwareness(ctx, &groupID, "", "claude-sonnet-4-5", nil, "", 100)
	require.NoError(t, err)
	require.EqualValues(t, 2, sel.Account.ID, "must select native Anthropic reserve, not Antigravity")

	// Auxiliary endpoint (missing WithPaidFallbackClaudeEligible, e.g. count_tokens) must NOT enter paid fallback.
	auxCtx := WithPaidFallbackAPIKey(context.WithValue(context.Background(), ctxkey.Group, group), 11)
	_, err = svc.SelectAccountWithLoadAwareness(auxCtx, &groupID, "", "claude-sonnet-4-5", nil, "", 100)
	require.ErrorIs(t, err, ErrNoAvailableAccounts)

	// Manual disable (Schedulable=false while StatusActive) must NOT trigger paid fallback.
	ordinary.Extra = map[string]any{}
	ordinary.Schedulable = false
	_, err = svc.SelectAccountWithLoadAwareness(ctx, &groupID, "", "claude-sonnet-4-5", nil, "", 100)
	require.ErrorIs(t, err, ErrNoAvailableAccounts)

	// StatusError with Schedulable=false (e.g. persisted by 401/403) MUST trigger paid fallback.
	ordinary.Status = StatusError
	sel, err = svc.SelectAccountWithLoadAwareness(ctx, &groupID, "", "claude-sonnet-4-5", nil, "", 100)
	require.NoError(t, err)
	require.EqualValues(t, 2, sel.Account.ID)

	// Kill switch blocks pre-send with ErrPaidFallbackSendBlocked (without penalizing reserve).
	settingRepo.values[settingKeyPaidFallback] = `{"enabled":false,"group_ids":[7]}`
	sendCtx := WithPaidFallbackModelSend(WithPaidFallbackPublicModel(ContextWithSelectionProfitGate(ctx, sel), "claude-sonnet-4-5"))
	_, err = BeginPaidFallbackHTTPAttempt(sendCtx, 2)
	require.ErrorIs(t, err, ErrPaidFallbackSendBlocked)

	// handleUpstreamTransportError must pass through ErrPaidFallbackRestartRequired and ErrPaidFallbackSendBlocked untouched.
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	require.ErrorIs(t, svc.handleUpstreamTransportError(ctx, c, reserve, ErrPaidFallbackRestartRequired, OpsUpstreamErrorEvent{}), ErrPaidFallbackRestartRequired)
	require.ErrorIs(t, svc.handleUpstreamTransportError(ctx, c, reserve, ErrPaidFallbackSendBlocked, OpsUpstreamErrorEvent{}), ErrPaidFallbackSendBlocked)
}

func TestGatewayBuildRecordUsageLogSetsPaidFallback(t *testing.T) {
	t.Parallel()
	groupID := int64(10)
	svc := &GatewayService{}
	apiKey := &APIKey{ID: 241, UserID: 1, GroupID: &groupID}
	user := &User{ID: 1}
	result := &ForwardResult{
		RequestID: "req_upstream_1",
		Model:     "claude-opus-5-6",
		Usage:     ClaudeUsage{InputTokens: 100, OutputTokens: 50},
		Duration:  1200 * time.Millisecond,
	}
	cost := &CostBreakdown{TotalCost: 0.08, ActualCost: 0.12}
	ctx := context.WithValue(context.Background(), ctxkey.ClientRequestID, "511a1ec1-feae-4ad6-827e-653b4bb58522")

	cases := []struct {
		name     string
		extra    map[string]any
		wantPaid bool
	}{
		{name: "paid fallback reserve sets paid_fallback=true", extra: map[string]any{PaidFallbackExtraKey: true}, wantPaid: true},
		{name: "malformed paid fallback marker fails closed to true", extra: map[string]any{PaidFallbackExtraKey: "false"}, wantPaid: true},
		{name: "explicit false marker sets paid_fallback=false", extra: map[string]any{PaidFallbackExtraKey: false}, wantPaid: false},
		{name: "ordinary account without marker sets paid_fallback=false", extra: nil, wantPaid: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			acc := &Account{ID: 272, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Extra: tc.extra}
			got := svc.buildRecordUsageLog(ctx, &recordUsageCoreInput{}, result, apiKey, user, acc, nil, "claude-opus-5-6", 1.5, 1.0, 1.0, BillingTypeBalance, false, cost)
			require.NotNil(t, got)
			require.Equal(t, tc.wantPaid, got.PaidFallback)
			require.Equal(t, "client:511a1ec1-feae-4ad6-827e-653b4bb58522", got.RequestID)
			require.EqualValues(t, 272, got.AccountID)
		})
	}
}
