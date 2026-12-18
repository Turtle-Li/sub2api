package service

import "context"

// Published pricing maps are copy-on-write. Pin the maps themselves, never the
// service mutex or the update worker. Async usage recording copies this value.
type pricingTableKey struct{}

func (s *BillingService) freezePricing(ctx context.Context) context.Context {
	p := s.pricingService
	if p == nil {
		return ctx
	}
	p.mu.RLock()
	frozen := &PricingService{cfg: p.cfg, tableRevision: p.tableRevision, pricingData: p.pricingData, dynamicCNYOverrides: p.dynamicCNYOverrides}
	p.mu.RUnlock()
	return context.WithValue(ctx, pricingTableKey{}, frozen)
}
func (s *BillingService) requestTable(ctx context.Context) *PricingService {
	if ctx != nil {
		if p, ok := ctx.Value(pricingTableKey{}).(*PricingService); ok {
			return p
		}
	}
	return s.pricingService
}
func CopyPricingTable(ctx, source context.Context) context.Context {
	if p, ok := source.Value(pricingTableKey{}).(*PricingService); ok {
		return context.WithValue(ctx, pricingTableKey{}, p)
	}
	return ctx
}
func PricingTableRevision(ctx context.Context) uint64 {
	if p, ok := ctx.Value(pricingTableKey{}).(*PricingService); ok {
		return p.tableRevision
	}
	return 0
}
