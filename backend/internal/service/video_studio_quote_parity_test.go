//go:build unit

package service

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

// Compare the complete directory, not another call to its table builder, with
// the per-job billing engine used before the durable reservation. Deliberately
// distinguish flat, per-model, tiered-card and Wan's exact-tier pricing.
func TestVideoStudioDirectoryMatchesPerJobBilling(t *testing.T) {
	for _, wallet := range []string{"CNY", "USD"} {
		for _, source := range []string{"flat", "per-model", "CNY", "USD"} {
			for _, id := range studioCatalogue() {
				t.Run(wallet+"/"+source+"/"+id, func(t *testing.T) {
					bill := NewBillingService(&config.Config{}, nil)
					bill.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: wallet, USDToCNYRate: 7.12345})
					s := &OpenAIGatewayService{billingService: bill, resolver: NewModelPricingResolver(nil, bill)}
					flat, perModel, card, tier := .100000001, .222222225, .823456789, .734567891
					g := &Group{ID: 41, Platform: PlatformOpenAI, Status: StatusActive, AllowImageGeneration: true, IsExclusive: true, SubscriptionType: SubscriptionTypeStandard, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{id}}, VideoPrice720P: &flat, RateMultiplier: 1.37}
					if source != "flat" || IsGoodPutWanVideoModel(id) {
						g.VideoModelPrices = map[string]map[string]float64{id: {"480p": .135791357, "720p": perModel, "1080p": 1.357913579}}
					}
					if source == "CNY" || source == "USD" {
						g.ModelPricing = []ChannelModelPricing{{Models: []string{id}, Currency: source, BillingMode: BillingModeVideo, PerRequestPrice: &card, Intervals: []PricingInterval{{TierLabel: "720p", PerRequestPrice: &tier}}}}
					}
					key := &APIKey{UserID: 31, GroupID: &g.ID, Group: g}
					for _, rates := range []struct {
						group, effective, video, expected float64
						independent                       bool
					}{
						{1, 1, 1, 1, false}, {1.37, .73, 2.3, .73, false}, {1.37, .73, 2.3, 2.3, true},
					} {
						g.RateMultiplier, g.VideoRateMultiplier, g.VideoRateIndependent = rates.group, rates.video, rates.independent
						m := studioModel(id)
						require.True(t, s.priceVideoStudioModel(t.Context(), key, &m, resolveVideoRateMultiplier(key, rates.effective)))
						for _, size := range append([]string{""}, m.Sizes...) {
							resolution := VideoBillingResolution720P
							if IsGoodPutWanVideoModel(id) && size != "" {
								resolution = goodPutWanVideoResolutionForModel(id, size)
							} else if IsDigitalHumanVideoModel(id) {
								resolution = DigitalHumanTierForSize(id, size)
							}
							for sec := m.MinSeconds; sec <= m.MaxSeconds; sec++ {
								cost := s.calculateOpenAIVideoCost(t.Context(), id, key, &OpenAIForwardResult{VideoCount: 1, VideoDurationSeconds: sec, VideoResolution: resolution}, rates.expected)
								finalizeUsageCurrency(cost, key, false)
								amount, ok := m.QuoteFor(size, sec)
								require.True(t, ok)
								require.Equal(t, costCurrency(cost), m.Currency)
								require.Equal(t, QuantizeUsageBillingAmount(cost.ActualCost), amount, "size=%s seconds=%d rate=%g", size, sec, rates.expected)
							}
						}
					}
				})
			}
		}
	}
}
