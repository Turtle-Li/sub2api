package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTeamSubscriptionMoneyAndPersonalPrefix(t *testing.T) {
	for input, normal := range map[string]string{"0": "0.00000000", "20.5": "20.50000000", "999999999999.12345678": "999999999999.12345678"} {
		amount, err := ParseTeamSubscriptionAmount(input)
		require.NoError(t, err, input)
		require.Equal(t, normal, amount.StringFixed(8))
	}
	for _, input := range []string{"1e2", "-1", "+1", "1.000000001", "1000000000000", " 1", "1,00"} {
		_, err := ParseTeamSubscriptionAmount(input)
		require.ErrorIs(t, err, ErrTeamInvalid, input)
	}
	require.True(t, IsTeamRedeemCode("  tm-opaque  "))
	require.False(t, IsTeamRedeemCode("XTm-opaque"))
}

func TestTeamSubscriptionAmbiguousAttemptRetainsFundingUntilExpiry(t *testing.T) {
	for _, ambiguous := range []bool{false, true} {
		released := false
		stopped := false
		hold := &InflightReservation{
			teamFundingToken: "hold",
			teamRelease:      func(context.Context) { released = true },
			stopTeamRenewal:  func() { stopped = true },
		}
		hold.refs.Store(1)
		if ambiguous {
			hold.RetainTeamFundingUntilExpiry()
		}
		hold.HandlerDone()
		require.True(t, stopped)
		require.Equal(t, !ambiguous, released)
	}
}
