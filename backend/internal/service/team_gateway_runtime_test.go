package service

import (
	"context"
	"errors"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

type teamProjectReaderFunc func(context.Context, int64, string) (*TeamProjectAttribution, error)

func (f teamProjectReaderFunc) ReadTeamGatewayProject(ctx context.Context, id int64, code string) (*TeamProjectAttribution, error) {
	return f(ctx, id, code)
}

func TestTeamGatewayProjectAndPolicy(t *testing.T) {
	team := &APIKeyTeamSnapshot{TeamID: 7, TeamStatus: StatusActive, BindingStatus: StatusActive, KeyScope: "service", BillingTimezone: "UTC"}
	key := &APIKey{ID: 8, Team: team, User: &User{Status: StatusActive}}
	defaultID := int64(9)
	team.DefaultProjectID = &defaultID
	team.Projects = []TeamProjectAttribution{{ID: 9, Code: "default", Status: StatusActive, CostCenter: "billing"}}
	resolved, err := resolveTeamGatewayProject(t.Context(), key, []string{"! ignored !"}, nil)
	require.NoError(t, err)
	require.Equal(t, "billing", resolved.TeamAttribution.project.CostCenter)
	require.Nil(t, key.TeamAttribution)
	team.AllowHeaderProjectOverride = true
	reader := teamProjectReaderFunc(func(_ context.Context, id int64, code string) (*TeamProjectAttribution, error) {
		require.EqualValues(t, 7, id)
		if code != "Valid.Project" {
			return nil, nil
		}
		return &TeamProjectAttribution{ID: 10, Code: code, Status: StatusActive, CostCenter: "stored"}, nil
	})
	for _, headers := range [][]string{{"!"}, {""}, {"Valid.Project", "other"}, {"missing"}} {
		_, err := resolveTeamGatewayProject(t.Context(), key, headers, reader)
		require.ErrorIs(t, err, ErrInvalidTeamProject)
	}
	team.AllowedProjectIDs = []int64{9}
	_, err = resolveTeamGatewayProject(t.Context(), key, []string{"Valid.Project"}, reader)
	require.ErrorIs(t, err, ErrInvalidTeamProject)
	team.AllowedProjectIDs = []int64{9, 10}
	resolved, err = resolveTeamGatewayProject(t.Context(), key, []string{"Valid.Project"}, reader)
	require.NoError(t, err)
	cmd := buildUsageBillingCommand("team-runtime", nil, &postUsageBillingParams{APIKey: resolved, User: key.User, Account: &Account{ID: 1}, Cost: &CostBreakdown{ActualCost: 1}})
	require.Equal(t, "stored", cmd.TeamBilling.Project.CostCenter)
	team.Team.AllowedModels, team.Binding.AllowedModels = []string{"a", "b"}, []string{"b", "c"}
	require.False(t, key.AllowsTeamModel("a"))
	require.True(t, key.AllowsTeamModel("b"))
	require.False(t, key.AllowsTeamModel("c"))
	team.Binding.AllowedModels = []string{"d"}
	require.False(t, key.AllowsTeamModel("b"), "disjoint lists are deny-all, not unrestricted")
	team.Team.AllowedGroupIDs, team.Binding.AllowedGroupIDs = []int64{1, 2}, []int64{2, 3}
	require.False(t, key.AllowsTeamGroup(&Group{ID: 1, Status: StatusActive}))
	require.True(t, key.AllowsTeamGroup(&Group{ID: 2, Status: StatusActive}))
	require.False(t, key.AllowsTeamGroup(&Group{ID: 2, Status: StatusActive, SubscriptionType: SubscriptionTypeSubscription}))
}

type teamBudgetReaderStub struct {
	apiKeyRateLimitLoader
	spent float64
	err   error
	reads int
}

func (r *teamBudgetReaderStub) ReadTeamBudgetCounters(_ context.Context, _ int64, d []TeamBudgetDimension) ([]TeamBudgetCounter, error) {
	r.reads++
	result := make([]TeamBudgetCounter, len(d))
	for i := range result {
		result[i].Spent = r.spent
	}
	return result, r.err
}

func TestTeamGatewayBudgetFallbackAndPrivateRemaining(t *testing.T) {
	reader := &teamBudgetReaderStub{spent: 3}
	s := &BillingCacheService{apiKeyRateLimitLoader: reader}
	member := int64(9)
	key := &APIKey{ID: 12, Team: &APIKeyTeamSnapshot{TeamID: 2, MemberUserID: &member, BillingTimezone: "UTC",
		Team: TeamScopeLimits{DailyBudgetCap: 2}, Member: TeamScopeLimits{DailyBudgetCap: 5}, Binding: TeamScopeLimits{MonthlyBudgetCap: 10}},
		TeamAttribution: &ResolvedTeamAttribution{at: time.Now(), project: &TeamProjectAttribution{ID: 17, TeamScopeLimits: TeamScopeLimits{DailyBudgetCap: 1}}}}
	remaining, err := s.TeamOwnBudgetRemaining(t.Context(), key)
	require.NoError(t, err)
	require.InDelta(t, 2, *remaining, 1e-8, "team and project caps must not be visible")
	for range 3 {
		err = s.CheckTeamBudget(t.Context(), key)
		require.Equal(t, "TEAM_DAILY_BUDGET_EXCEEDED", TeamBillingReason(err))
	}
	require.Equal(t, 2, reader.reads, "fallback reuses the 2-second committed-only snapshot")
	reader = &teamBudgetReaderStub{err: errors.New("database offline")}
	s = &BillingCacheService{apiKeyRateLimitLoader: reader}
	for range 3 {
		require.ErrorIs(t, s.CheckTeamBudget(t.Context(), key), ErrTeamBillingUnavailable)
	}
	require.Equal(t, 1, reader.reads, "circuit breaker protects the unavailable database")
	reader = &teamBudgetReaderStub{}
	s = &BillingCacheService{apiKeyRateLimitLoader: reader}
	_, err = s.ReserveTeamInflight(t.Context(), key, nil, .1)
	require.Equal(t, "BILLING_SERVICE_UNAVAILABLE", infraerrors.Reason(err), "PG alone cannot admit against unseen inflight reservations")
	key.Team.Team.DailyBudgetCap, key.Team.Member.DailyBudgetCap, key.Team.Binding.MonthlyBudgetCap = 0, 0, 0
	remaining, err = s.TeamOwnBudgetRemaining(t.Context(), key)
	require.NoError(t, err)
	require.Nil(t, remaining)
}
