package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubUnifiedTeamAuth struct {
	authorizeErr error
	budgetErr    error
	balances     map[int64]float64
}

func (s *stubUnifiedTeamAuth) AuthorizeTeamGatewayKey(_ context.Context, key *service.APIKey, _ []string) (*service.APIKey, error) {
	if s.authorizeErr != nil {
		return nil, s.authorizeErr
	}
	clone := *key
	return &clone, nil
}

func (s *stubUnifiedTeamAuth) CheckTeamGatewayBudget(_ context.Context, _ *service.APIKey) error {
	return s.budgetErr
}

func (s *stubUnifiedTeamAuth) EffectiveBalanceForAuth(_ context.Context, user *service.User) (float64, error) {
	if s.balances != nil {
		if v, ok := s.balances[user.ID]; ok {
			return v, nil
		}
	}
	return user.Balance, nil
}

func newTestUnifiedKey(mode string, teamBalance float64, personalBalance float64) *service.APIKey {
	memberID := int64(42)
	groupID := int64(7)
	owner := &service.User{
		ID:          42,
		Email:       "member@example.com",
		Status:      service.StatusActive,
		Role:        service.RoleUser,
		Balance:     personalBalance,
		Concurrency: 6,
	}
	principal := &service.User{
		ID:          9001,
		Email:       "team-principal-1@team.sub2api.invalid",
		Status:      service.StatusActive,
		Role:        service.RoleUser,
		Balance:     teamBalance,
		Concurrency: 50,
	}
	return &service.APIKey{
		ID:                500,
		UserID:            owner.ID,
		OwnerUserID:       owner.ID,
		OwnerUser:         owner,
		User:              owner,
		TeamPrincipalUser: principal,
		GroupID:           &groupID,
		Group: &service.Group{
			ID:               groupID,
			Status:           service.StatusActive,
			Platform:         service.PlatformOpenAI,
			SubscriptionType: service.SubscriptionTypeStandard,
		},
		Key:               "sk-unified-routing-test-0001",
		Status:            service.StatusActive,
		WalletBillingMode: mode,
		Team: &service.APIKeyTeamSnapshot{
			TeamID:                    1,
			PrincipalUserID:           principal.ID,
			TeamStatus:                service.StatusActive,
			BillingMode:               service.TeamBillingBalance,
			MemberUserID:              &memberID,
			MemberUserStatus:          service.StatusActive,
			MemberStatus:              service.StatusActive,
			MemberRole:                "member",
			MemberPersonalConcurrency: 6,
			IsUnifiedKey:              true,
			KeyScope:                  "member",
			BindingStatus:             service.StatusActive,
			Member:                    service.TeamScopeLimits{ConcurrencyLimit: 5},
		},
	}
}

func runResolveOnRoute(method, fullPath, reqPath string, key *service.APIKey, auth any, cfg *config.Config, skipBilling bool) (*service.APIKey, bool, int) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	var resolved *service.APIKey
	var admitted bool
	r.Handle(method, fullPath, func(c *gin.Context) {
		resolved, admitted = teamGate.ResolveAPIKey(c, key, auth, cfg, skipBilling, false)
		if admitted {
			c.Status(http.StatusOK)
		}
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, reqPath, nil)
	r.ServeHTTP(w, req)
	return resolved, admitted, w.Code
}

func TestResolveAPIKeyUnifiedWalletModes(t *testing.T) {
	cfg := &config.Config{RunMode: config.RunModeStandard}

	t.Run("personal mode ignores team state and uses personal concurrency", func(t *testing.T) {
		key := newTestUnifiedKey(service.WalletBillingModePersonal, 500, 10)
		resolved, admitted, status := runResolveOnRoute(http.MethodPost, "/v1/chat/completions", "/v1/chat/completions", key, &stubUnifiedTeamAuth{}, cfg, false)
		require.True(t, admitted)
		require.Equal(t, http.StatusOK, status)
		require.Nil(t, resolved.Team)
		require.Equal(t, int64(42), resolved.UserID)
		require.Equal(t, 6, resolved.User.EffectiveConcurrency())
	})

	t.Run("team_then_personal uses team when team balance and budget are sufficient", func(t *testing.T) {
		key := newTestUnifiedKey(service.WalletBillingModeTeamThenPersonal, 500, 10)
		resolved, admitted, status := runResolveOnRoute(http.MethodPost, "/v1/chat/completions", "/v1/chat/completions", key, &stubUnifiedTeamAuth{}, cfg, false)
		require.True(t, admitted)
		require.Equal(t, http.StatusOK, status)
		require.NotNil(t, resolved.Team)
		require.Equal(t, int64(9001), resolved.UserID)
		require.Equal(t, 50, resolved.User.EffectiveConcurrency())
	})

	t.Run("team_then_personal falls back to personal when team balance is exhausted", func(t *testing.T) {
		key := newTestUnifiedKey(service.WalletBillingModeTeamThenPersonal, 0, 25)
		resolved, admitted, status := runResolveOnRoute(http.MethodPost, "/v1/chat/completions", "/v1/chat/completions", key, &stubUnifiedTeamAuth{}, cfg, false)
		require.True(t, admitted)
		require.Equal(t, http.StatusOK, status)
		require.Nil(t, resolved.Team)
		require.Equal(t, int64(42), resolved.UserID)
		require.Equal(t, 6, resolved.User.EffectiveConcurrency())
		require.Equal(t, 25.0, resolved.User.Balance)
	})

	t.Run("team_then_personal falls back to personal when team budget is exceeded", func(t *testing.T) {
		key := newTestUnifiedKey(service.WalletBillingModeTeamThenPersonal, 500, 25)
		auth := &stubUnifiedTeamAuth{budgetErr: service.ErrTeamInsufficientBalance}
		resolved, admitted, status := runResolveOnRoute(http.MethodPost, "/v1/chat/completions", "/v1/chat/completions", key, auth, cfg, false)
		require.True(t, admitted)
		require.Equal(t, http.StatusOK, status)
		require.Nil(t, resolved.Team)
		require.Equal(t, int64(42), resolved.UserID)
	})

	t.Run("team_then_personal falls back to personal when member removed or endpoint unsupported", func(t *testing.T) {
		key := newTestUnifiedKey(service.WalletBillingModeTeamThenPersonal, 500, 25)
		key.Team = nil
		key.TeamPrincipalUser = nil
		resolved, admitted, status := runResolveOnRoute(http.MethodPost, "/v1/chat/completions", "/v1/chat/completions", key, &stubUnifiedTeamAuth{}, cfg, false)
		require.True(t, admitted)
		require.Equal(t, http.StatusOK, status)
		require.Nil(t, resolved.Team)
		require.Equal(t, int64(42), resolved.UserID)

		key2 := newTestUnifiedKey(service.WalletBillingModeTeamThenPersonal, 500, 25)
		resolved2, admitted2, status2 := runResolveOnRoute(http.MethodPost, "/v1/videos", "/v1/videos", key2, &stubUnifiedTeamAuth{}, cfg, false)
		require.True(t, admitted2)
		require.Equal(t, http.StatusOK, status2)
		require.Nil(t, resolved2.Team)
		require.Equal(t, int64(42), resolved2.UserID)
	})

	t.Run("strict team mode fails closed when user is no longer in team or policy denied", func(t *testing.T) {
		key := newTestUnifiedKey(service.WalletBillingModeTeam, 500, 100)
		key.Team = nil
		key.TeamPrincipalUser = nil
		resolved, admitted, status := runResolveOnRoute(http.MethodPost, "/v1/chat/completions", "/v1/chat/completions", key, &stubUnifiedTeamAuth{}, cfg, false)
		require.False(t, admitted)
		require.Nil(t, resolved)
		require.Equal(t, http.StatusForbidden, status)
	})

	t.Run("member wallet disabled fails closed on strict team mode and falls back on team_then_personal", func(t *testing.T) {
		auth := &stubUnifiedTeamAuth{authorizeErr: service.ErrTeamMemberWalletDisabled}

		strictKey := newTestUnifiedKey(service.WalletBillingModeTeam, 500, 100)
		strictKey.Team.MemberWalletDisabled = true
		resolvedStrict, admittedStrict, statusStrict := runResolveOnRoute(http.MethodPost, "/v1/chat/completions", "/v1/chat/completions", strictKey, auth, cfg, false)
		require.False(t, admittedStrict)
		require.Nil(t, resolvedStrict)
		require.Equal(t, http.StatusForbidden, statusStrict)

		fallbackKey := newTestUnifiedKey(service.WalletBillingModeTeamThenPersonal, 500, 100)
		fallbackKey.Team.MemberWalletDisabled = true
		resolvedFallback, admittedFallback, statusFallback := runResolveOnRoute(http.MethodPost, "/v1/chat/completions", "/v1/chat/completions", fallbackKey, auth, cfg, false)
		require.True(t, admittedFallback)
		require.Equal(t, http.StatusOK, statusFallback)
		require.Nil(t, resolvedFallback.Team)
		require.Equal(t, int64(42), resolvedFallback.UserID)
	})
}
