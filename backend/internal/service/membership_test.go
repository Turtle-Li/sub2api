package service

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMembershipCatalogValidation(t *testing.T) {
	good := func() MembershipCatalog {
		c := MembershipCatalog{Revision: 1}
		for i := 0; i <= HighestMembershipLevel; i++ {
			c.Tiers = append(c.Tiers, MembershipTier{Level: i})
		}
		a, b := 0.01, 1e9
		c.Tiers[2].RequiredRecharge = &a
		c.Tiers[6].RequiredRecharge = &b
		return c
	}
	c := good()
	require.NoError(t, c.Validate())
	for _, v := range []float64{-1, 0, 0.001, 0.01, 1e9 + 1, math.NaN(), math.Inf(1)} {
		c := good()
		c.Tiers[6].RequiredRecharge = &v
		require.Error(t, c.Validate())
	}
	for name, change := range map[string]func(*MembershipCatalog){
		"missing revision":      func(c *MembershipCatalog) { c.Revision = 0 },
		"incomplete tier set":   func(c *MembershipCatalog) { c.Tiers = c.Tiers[:6] },
		"duplicate ID":          func(c *MembershipCatalog) { c.Tiers[2].Level = 3 },
		"priced default tier":   func(c *MembershipCatalog) { c.Tiers[0].RequiredRecharge = c.Tiers[2].RequiredRecharge },
		"overlong name":         func(c *MembershipCatalog) { c.Tiers[4].DisplayName = strings.Repeat("金", 33) },
		"overlong note":         func(c *MembershipCatalog) { c.Tiers[0].BenefitNote = strings.Repeat("a", 161) },
		"excessive concurrency": func(c *MembershipCatalog) { n := 10001; c.Tiers[5].ReferenceConcurrency = &n },
	} {
		t.Run(name, func(t *testing.T) { c := good(); change(&c); require.Error(t, c.Validate()) })
	}
}

func TestResolveEffectiveConcurrencyFloorPolicy(t *testing.T) {
	intPtr := func(v int) *int { return &v }

	// Higher tier floor lifts default/lower account concurrency (e.g. recharge 500 -> Gold 10 lifts base 3).
	require.Equal(t, 10, ResolveEffectiveConcurrency(3, intPtr(10)))
	// Manually higher account concurrency always takes precedence over lower tier floor.
	require.Equal(t, 20, ResolveEffectiveConcurrency(20, intPtr(5)))
	require.Equal(t, 20, ResolveEffectiveConcurrency(20, intPtr(10)))
	// Unlimited account concurrency (<= 0) is never narrowed by a tier floor.
	require.Equal(t, 0, ResolveEffectiveConcurrency(0, intPtr(10)))
	require.Equal(t, -1, ResolveEffectiveConcurrency(-1, intPtr(10)))
	// Unset tier concurrency falls back to account concurrency.
	require.Equal(t, 3, ResolveEffectiveConcurrency(3, nil))

	u := &User{ID: 1, Concurrency: 3, MembershipLevel: 2, MembershipConcurrency: intPtr(10)}
	require.Equal(t, 10, u.EffectiveConcurrency())
	u.Concurrency = 20
	require.Equal(t, 20, u.EffectiveConcurrency())
	u.Concurrency = 0
	require.Equal(t, 0, u.EffectiveConcurrency())

	m := &Membership{
		Level:              2,
		AccountConcurrency: 3,
		Tiers: []MembershipTier{
			{Level: 1, ReferenceConcurrency: intPtr(5)},
			{Level: 2, ReferenceConcurrency: intPtr(10)},
		},
	}
	require.Equal(t, 10, m.ResolvedEffectiveConcurrency())
	m.AccountConcurrency = 20
	require.Equal(t, 20, m.ResolvedEffectiveConcurrency())

	svc := &APIKeyService{}
	snap := svc.snapshotFromAPIKey(t.Context(), &APIKey{
		ID:     11,
		UserID: 1,
		User:   &User{ID: 1, Status: StatusActive, Role: RoleUser, Concurrency: 3, MembershipConcurrency: intPtr(10)},
	})
	require.NotNil(t, snap)
	require.Equal(t, 10, snap.User.Concurrency)

	snapManual := svc.snapshotFromAPIKey(t.Context(), &APIKey{
		ID:     12,
		UserID: 2,
		User:   &User{ID: 2, Status: StatusActive, Role: RoleUser, Concurrency: 20, MembershipConcurrency: intPtr(5)},
	})
	require.NotNil(t, snapManual)
	require.Equal(t, 20, snapManual.User.Concurrency)

	snapUnlimited := svc.snapshotFromAPIKey(t.Context(), &APIKey{
		ID:     13,
		UserID: 3,
		User:   &User{ID: 3, Status: StatusActive, Role: RoleUser, Concurrency: 0, MembershipConcurrency: intPtr(10)},
	})
	require.NotNil(t, snapUnlimited)
	require.Equal(t, 0, snapUnlimited.User.Concurrency)
}
