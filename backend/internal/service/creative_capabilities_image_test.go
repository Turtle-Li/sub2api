//go:build unit

package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCreativeCapabilitiesWalletModelProjection(t *testing.T) {
	svc, _, _, _, vertex := newTestBatchImagePublicService(true)
	svc.ProviderRegistry = NewBatchImageProviderRegistry(vertex)
	const id = "gemini-2.5-flash-image"
	g := &Group{ID: 45, IsExclusive: true, Status: StatusActive, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true, AllowBatchImageGeneration: true, RateMultiplier: 1, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{id}}, ModelPricing: []ChannelModelPricing{{Models: []string{id}, Currency: PricingCurrencyCNY, BillingMode: BillingModeImage, Intervals: []PricingInterval{{TierLabel: "1K", PerRequestPrice: ptrFloat64(.37)}}}}}
	svc.GroupRepo = &publicBatchImageGroupRepo{groups: map[int64]*Group{45: g}}
	a := testBatchImageAccount(2, AccountTypeServiceAccount)
	a.Credentials["model_mapping"] = map[string]any{id: id}
	svc.AccountRepo = &publicBatchImageAccountRepo{accounts: []Account{a}}
	settings := NewSettingService(&imageStudioSettingTestRepo{value: `{"group_id":45,"account_ids":[2]}`}, svc.Config)
	caps := NewCreativeCapabilityService(settings, svc, nil, nil, svc.Config, nil)
	policy := MediaStudioPolicy{Image: map[string]MediaStudioModelPolicy{id: {OfficialPrices: map[string]MediaStudioOfficialPrice{"1K": {Amount: .5, Currency: PricingCurrencyCNY, Unit: MediaStudioPerImage, SourceName: "Price list", SourceURL: "https://example.org/prices", VerifiedOn: "2026-12-01"}}}}}
	u := &User{ID: 8}
	view, err := caps.imageCapabilities(t.Context(), u, policy)
	require.NoError(t, err)
	require.True(t, view.Enabled)
	require.False(t, view.Delegable)
	require.Len(t, view.Models, 1)
	m := view.Models[0]
	require.Equal(t, id, m.ID)
	require.Equal(t, []string{"1K"}, m.Sizes)
	require.Positive(t, m.MaxReferences)
	require.Equal(t, .5, m.OfficialPrices["1K"].Amount)
	wire, err := json.Marshal(view)
	require.NoError(t, err)
	for _, k := range []string{"account_ids", "account_id", "group_id", "credentials", "model_mapping"} {
		require.NotContains(t, string(wire), k)
	}
	u.AllowedGroups = []int64{45}
	view, err = caps.imageCapabilities(t.Context(), u, policy)
	require.NoError(t, err)
	require.True(t, view.Delegable)
	policy.Image[id] = MediaStudioModelPolicy{Disabled: true}
	view, err = caps.imageCapabilities(t.Context(), u, policy)
	require.NoError(t, err)
	require.Empty(t, view.Models)
	require.False(t, view.Delegable)
}
