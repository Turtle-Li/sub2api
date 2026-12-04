package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTeamGatewaySettlementRequiresAdmissionAndTransactionalRepository(t *testing.T) {
	key := &APIKey{ID: 2, Key: "sk-team-fixture", Team: &APIKeyTeamSnapshot{TeamID: 4, TeamStatus: StatusActive, BindingStatus: StatusActive, KeyScope: "service"}}
	p := &postUsageBillingParams{
		APIKey: key, User: &User{ID: 6, Email: "team-principal-4@team.sub2api.invalid"},
		Account: &Account{ID: 8}, Cost: &CostBreakdown{TotalCost: 2, ActualCost: 2},
	}
	cmd := buildUsageBillingCommand("fixture", nil, p)
	require.Nil(t, cmd.TeamBilling, "a classified credential alone is not proof of admission")
	_, err := applyUsageBilling(t.Context(), "fixture", nil, p, &billingDeps{}, nil)
	require.ErrorIs(t, err, ErrTeamSettlementUnavailable)
	key.TeamAttribution = &ResolvedTeamAttribution{at: time.Now()}
	cmd = buildUsageBillingCommand("fixture", nil, p)
	require.NotNil(t, cmd.TeamBilling)
	require.Equal(t, key.TeamAttribution.at, cmd.TeamBilling.At)
	require.True(t, cmd.DisallowBonusBalance)
	_, err = postUsageBilling(t.Context(), p, nil)
	require.ErrorIs(t, err, ErrTeamSettlementUnavailable)
	_, err = applyUsageBilling(t.Context(), "fixture", nil, p, &billingDeps{}, nil)
	require.ErrorIs(t, err, ErrTeamSettlementUnavailable)
}
