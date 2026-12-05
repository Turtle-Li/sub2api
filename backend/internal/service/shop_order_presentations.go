package service

import (
	"context"
	"log/slog"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
)

func (s *PaymentService) AdminOrderPresentations(ctx context.Context, orders []*dbent.PaymentOrder) (map[int64]PaymentOrderInvoicePresentation, error) {
	page, err := s.InvoiceOrderPresentations(ctx, orders)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, order := range orders {
		if order != nil && shopPaidActionAllowed(order) && !page[order.ID].NeedsManualReview && order.CompletedAt == nil {
			ids = append(ids, order.ID)
		}
	}
	if len(ids) == 0 || s.shopService.ModuleState() != "ext" {
		return page, nil
	}
	queryCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	available, err := s.shopService.ext.FulfillmentAvailability(queryCtx, ids)
	if err != nil {
		slog.Warn("shop extension fulfillment availability unavailable", "order_count", len(ids))
		return page, nil
	}
	for _, id := range ids {
		item := page[id]
		item.CanOpenShopFulfillment = available[id]
		page[id] = item
	}
	return page, nil
}
