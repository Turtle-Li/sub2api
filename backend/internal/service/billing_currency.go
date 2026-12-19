package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

// ProvideCurrencyAwareBillingService validates the policy before serving traffic.
// Legacy constructors used by tests retain USD behavior. Settings outages retain
// the last successfully read policy; they must never turn CNY debits into USD.
func ProvideCurrencyAwareBillingService(cfg *config.Config, pricing *PricingService, settings *SettingService) (*BillingService, error) {
	s := NewBillingService(cfg, pricing)
	policy, err := settings.GetPricingCurrencySettings(context.Background())
	if err != nil {
		return nil, fmt.Errorf("load pricing currency: %w", err)
	}
	s.currencyPolicy.Store(policy)
	s.currencyPolicyProvider = settings.GetPricingCurrencySettings
	s.SetSettingService(settings)
	return s, nil
}

func (s *BillingService) currentCurrencyPolicy() PricingCurrencySettings {
	if s.currencyPolicyProvider != nil {
		if policy, err := s.currencyPolicyProvider(context.Background()); err == nil {
			s.currencyPolicy.Store(policy)
		}
	}
	if policy, ok := s.currencyPolicy.Load().(PricingCurrencySettings); ok {
		return policy
	}
	return PricingCurrencySettings{SettlementCurrency: "USD", USDToCNYRate: 6.75}
}

func (s *BillingService) SettlementCurrency() string {
	return s.currentCurrencyPolicy().SettlementCurrency
}

// USDToCNYRate returns the active USD->CNY exchange rate configured for the site.
func (s *BillingService) USDToCNYRate() float64 {
	if s == nil {
		return 6.75
	}
	rate := s.currentCurrencyPolicy().USDToCNYRate
	if rate <= 0 {
		return 6.75
	}
	return rate
}

func (s *BillingService) settleCost(cost *CostBreakdown) {
	if cost == nil || cost.settlementCurrency != "" {
		return
	}
	settleCostWithPolicy(cost, s.currentCurrencyPolicy())
}

func settleCostWithPolicy(cost *CostBreakdown, policy PricingCurrencySettings) {
	if policy.USDToCNYRate > 0 {
		cost.usdToCNYRate = policy.USDToCNYRate
	}
	if policy.SettlementCurrency == "CNY" {
		applyCostBreakdownMultiplier(cost, policy.USDToCNYRate)
		cost.settlementCurrency = "CNY"
		cost.settlementRate = policy.USDToCNYRate
	}
}

// Subscription entitlements keep their existing USD quota unit. Use the rate
// captured with this breakdown, not a later settings read, to preserve all
// existing subscription/key windows while wallets change denomination.
func subscriptionCost(cost *CostBreakdown) {
	if cost != nil && cost.settlementCurrency == "CNY" && cost.settlementRate > 0 {
		applyCostBreakdownMultiplier(cost, 1/cost.settlementRate)
		cost.settlementCurrency = "USD"
		cost.settlementRate = 1
	}
}

// Standard OpenAI and Anthropic groups quote USD reference prices and use their
// existing multiplier as CNY per reference dollar. Finalize the same breakdown
// before logging and debiting, so wallet/key/platform usage all omit the extra FX.
// Subscription groups (including wallet fallback) retain their existing units.
func finalizeUsageCurrency(cost *CostBreakdown, key *APIKey, subscription bool) {
	if subscription {
		subscriptionCost(cost)
		return
	}
	if cost == nil || key == nil || key.Group == nil ||
		cost.authoredInCNY ||
		!usesDirectReferenceRate(key.Group) ||
		cost.settlementCurrency != "CNY" || cost.settlementRate <= 0 {
		return
	}
	applyCostBreakdownMultiplier(cost, 1/cost.settlementRate)
	cost.settlementRate = 1
}

func usesDirectReferenceRate(group *Group) bool {
	if group.SubscriptionType != SubscriptionTypeStandard {
		return false
	}
	return group.Platform == PlatformOpenAI || group.Platform == PlatformAnthropic
}

func costCurrency(cost *CostBreakdown) string {
	if cost != nil && cost.settlementCurrency != "" {
		return cost.settlementCurrency
	}
	return "USD"
}

// Account quota is an upstream admission limit, not a customer wallet. Keep
// its existing USD basis so usage_logs.account_stats_cost and legacy USD
// accounts remain unaffected by wallet denomination changes.
func accountQuotaBasis(cost *CostBreakdown) float64 {
	if cost == nil {
		return 0
	}
	if cost.settlementCurrency == "CNY" && cost.settlementRate > 0 {
		return cost.TotalCost / cost.settlementRate
	}
	return cost.TotalCost
}

// costUSDToCNYRate resolves the USD->CNY FX rate for converting an account quota
// basis when an account tracks its quota in CNY.
func costUSDToCNYRate(cost *CostBreakdown, fallbackRate float64) float64 {
	if cost != nil && cost.usdToCNYRate > 0 {
		return cost.usdToCNYRate
	}
	if fallbackRate > 0 {
		return fallbackRate
	}
	if cost != nil && cost.settlementCurrency == "CNY" && cost.settlementRate > 0 {
		return cost.settlementRate
	}
	return 6.75
}

// accountQuotaCostForAccount converts an upstream USD cost into the account's
// configured quota currency ("USD" by default, or "CNY" scaled by usdToCNYRate).
func accountQuotaCostForAccount(usdCost float64, account *Account, usdToCNYRate float64) float64 {
	if usdCost <= 0 {
		return 0
	}
	if account != nil && account.GetQuotaCurrency() == AccountQuotaCurrencyCNY && usdToCNYRate > 0 {
		return usdCost * usdToCNYRate
	}
	return usdCost
}

// pricingCardInUSD normalizes only money, before merging partial overrides with
// the USD catalog. Clone keeps cached/authored prices and all ratios untouched.
func (s *BillingService) pricingCardInUSD(card *ChannelModelPricing) *ChannelModelPricing {
	if card == nil || !strings.EqualFold(strings.TrimSpace(card.Currency), "CNY") {
		return card
	}
	normalized := card.Clone()
	rate := s.currentCurrencyPolicy().USDToCNYRate
	scale := func(value **float64) {
		if *value != nil {
			converted := **value / rate
			*value = &converted
		}
	}
	for _, field := range []**float64{&normalized.InputPrice, &normalized.OutputPrice, &normalized.CacheWritePrice, &normalized.CacheWrite1hPrice, &normalized.CacheReadPrice, &normalized.ImageInputPrice, &normalized.ImageOutputPrice, &normalized.PerRequestPrice} {
		scale(field)
	}
	for i := range normalized.Intervals {
		p := &normalized.Intervals[i]
		for _, field := range []**float64{&p.InputPrice, &p.OutputPrice, &p.CacheWritePrice, &p.CacheWrite1hPrice, &p.CacheReadPrice, &p.PerRequestPrice} {
			scale(field)
		}
	}
	normalized.Currency = "USD"
	return &normalized
}

// Key quota denomination follows the bound group, even if a subscription-group
// request falls back to wallet billing because no entitlement is active.
func keyQuotaCost(cost *CostBreakdown, key *APIKey) float64 {
	if cost == nil {
		return 0
	}
	if key != nil && key.Group != nil && key.Group.IsSubscriptionType() && cost.settlementCurrency == "CNY" && cost.settlementRate > 0 {
		return cost.ActualCost / cost.settlementRate
	}
	return cost.ActualCost
}
