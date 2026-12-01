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
