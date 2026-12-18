package service

import (
	"context"
	"slices"
	"strings"
)

func scopeMusePlazaGroup(group *Group, pg *PlazaGroup) {
	dedicated := group.IsMuseMediaOnly()
	if !dedicated && !isMusePlazaGroup(pg) {
		return
	}
	pg.CatalogProvider = "muse"
	pg.Models = slices.DeleteFunc(pg.Models, func(model PlazaModel) bool {
		return !IsMuseMediaModel(model.Name) || (dedicated && !group.ModelAllowlist.Allows(model.Name))
	})
}

func isMusePlazaGroup(g *PlazaGroup) bool {
	if g.Platform != PlatformOpenAI || len(g.Models) == 0 {
		return false
	}
	for _, m := range g.Models {
		switch m.Name {
		case legacyMuseTextModel, MuseImageModel, MuseVideoModel:
		default:
			return false
		}
	}
	return true
}

func (s *ModelPlazaService) musePlazaUnitPricing(ctx context.Context, g *Group, pg *PlazaGroup, model string) *PlazaUnitPricing {
	switch model {
	case MuseImageModel:
		pricing := &PlazaUnitPricing{Unit: "image", Quotes: make([]PlazaUnitQuote, 0, 3)}
		for _, size := range []string{ImageBillingSize1K, ImageBillingSize2K, ImageBillingSize4K} {
			if _, price := museImageWalletPriceForGroup(g, size); price > 0 {
				pricing.Quotes = append(pricing.Quotes, PlazaUnitQuote{Label: size, Price: price})
			}
		}
		return pricing
	case MuseVideoModel:
		unit, price, authoredInCNY, ok := s.museVideoPlazaUnitPrice(ctx, g)
		if unit == "" {
			unit = "second"
		}
		pricing := &PlazaUnitPricing{Unit: unit, Quotes: make([]PlazaUnitQuote, 0, 1)}
		if ok {
			if !authoredInCNY && pg.DisplayCurrency == "CNY" {
				price *= pg.DisplayUSDRate
			}
			pricing.Quotes = append(pricing.Quotes, PlazaUnitQuote{Label: VideoBillingResolution720P, Price: price})
		}
		return pricing
	default:
		return nil
	}
}

func (s *ModelPlazaService) museVideoPlazaUnitPrice(ctx context.Context, g *Group) (unit string, price float64, authoredInCNY bool, ok bool) {
	strategy, card, rawPrice, admitted := museVideoGroupPricing(g)
	if !admitted {
		if card != nil && card.BillingMode == BillingModePerRequest {
			return "request", 0, false, false
		}
		return "second", 0, false, false
	}
	if strategy == MuseVideoBillingPerRequest {
		if s.resolver != nil && s.billingService != nil {
			resolved := s.resolver.Resolve(ctx, PricingInput{Model: MuseVideoModel, GroupID: &g.ID, Group: g})
			if resolved.Source == PricingSourceGroup && resolved.Mode == BillingModePerRequest {
				if resolved.authoredInCNY {
					return "request", rawPrice, true, true
				}
				cost, err := s.billingService.calculatePerRequestCost(resolved, CostInput{
					Resolver: s.resolver, RequestCount: 1, UsageUnits: 1, SizeTier: VideoBillingResolution720P, RateMultiplier: 1,
				})
				if err == nil && finitePositiveVideoCost(cost.TotalCost) {
					return "request", cost.TotalCost, false, true
				}
			}
		}
		return "request", rawPrice, card != nil && strings.EqualFold(strings.TrimSpace(card.Currency), PricingCurrencyCNY), true
	}
	if s.resolver != nil && s.billingService != nil {
		resolved := s.resolver.Resolve(ctx, PricingInput{Model: MuseVideoModel, GroupID: &g.ID, Group: g})
		if resolved.Source == PricingSourceGroup || resolved.Source == PricingSourceChannel {
			// A token override bypasses per-second billing; don't advertise a seconds quote for it.
			if resolved.Mode == BillingModeToken {
				return "second", 0, false, false
			}
			// As in calculateOpenAIVideoCost, a model-specific group video card wins.
			if resolved.Source == PricingSourceGroup && resolved.Mode == BillingModeVideo {
				cost, err := s.billingService.calculatePerRequestCost(resolved, CostInput{
					Resolver: s.resolver, UsageUnits: 1, SizeTier: VideoBillingResolution720P, RateMultiplier: 1,
				})
				if err == nil && finitePositiveVideoCost(cost.TotalCost) {
					return "second", cost.TotalCost, false, true
				}
			}
		}
	}
	return "second", rawPrice, false, true
}
