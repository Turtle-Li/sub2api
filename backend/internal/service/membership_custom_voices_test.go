package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMembershipCustomVoiceLimits(t *testing.T) {
	c := MembershipCatalog{Revision: 1}
	for level, want := range []int{1, 1, 2, 2, 3, 4, 5} {
		require.Equal(t, want, DefaultMaxCustomVoices(level))
		c.Tiers = append(c.Tiers, MembershipTier{Level: level})
	}
	require.Equal(t, 1, DefaultMaxCustomVoices(-1))
	require.Equal(t, 1, DefaultMaxCustomVoices(7))
	require.NoError(t, c.Validate())
	for _, n := range []int{-1, 0, 20, 21} {
		c.Tiers[1].MaxCustomVoices = &n
		if n < 0 || n > 20 {
			require.Error(t, c.Validate())
		} else {
			require.NoError(t, c.Validate())
		}
	}
}

type unavailableVoiceMembership struct{ MembershipStore }

func (unavailableVoiceMembership) Get(context.Context, int64) (*Membership, error) {
	return nil, errors.New("read failed")
}

func TestVoiceQuotaWalletFallbackOnlyWithoutMembershipStore(t *testing.T) {
	w := DefaultAudioWallet()
	w.MaxVoicesPerUser = 9
	s := new(CreativeCapabilityService)
	limit, err := s.MaxCustomVoices(t.Context(), 7, w)
	require.NoError(t, err)
	require.Equal(t, 9, limit)
	s.membership = unavailableVoiceMembership{}
	_, err = s.MaxCustomVoices(t.Context(), 7, w)
	require.ErrorContains(t, err, "read failed")
}
