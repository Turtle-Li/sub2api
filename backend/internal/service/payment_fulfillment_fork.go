package service

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/shopfulfillment"
	"github.com/Wei-Shaw/sub2api/internal/forkext"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

type paymentOrderFulfiller struct {
	OnPaidTx    func(context.Context, *dbent.Client, *dbent.PaymentOrder) error
	Fulfill     func(context.Context, *dbent.PaymentOrder, paymentFulfillmentLeaseAcquirer) error
	BeforeRetry func(context.Context, *dbent.PaymentOrder) error
}

type forkPaymentFulfillmentRegistry struct {
	once   sync.Once
	values forkext.KeyedRegistry[string, paymentOrderFulfiller]
}

var defaultForkPaymentFulfillers = map[string]func(*PaymentService) paymentOrderFulfiller{
	payment.OrderTypeManualShop: func(s *PaymentService) paymentOrderFulfiller {
		return paymentOrderFulfiller{
			OnPaidTx: func(ctx context.Context, client *dbent.Client, order *dbent.PaymentOrder) error {
				switch s.shopService.ModuleState() {
				case "ext":
					return nil
				case "frozen":
					exists, err := client.ShopFulfillment.Query().Where(shopfulfillment.OrderIDEQ(order.ID)).Exist(ctx)
					if err != nil || !exists {
						return err
					}
				}
				fresh, err := client.PaymentOrder.Get(ctx, order.ID)
				if err != nil {
					return err
				}
				return markShopPaidTx(ctx, client, fresh)
			},
			// Payment confirmation already queued manual fulfillment atomically.
			Fulfill: func(ctx context.Context, order *dbent.PaymentOrder, _ paymentFulfillmentLeaseAcquirer) error {
				if s.shopService.ModuleState() == "ext" {
					go func(id int64) {
						notifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
						defer cancel()
						if err := s.shopService.ext.NotifyOrderChanged(notifyCtx, id); err != nil {
							slog.Warn("shop extension payment notification deferred to sync", "order_id", id, "reason", infraerrors.Reason(err))
						}
					}(order.ID)
				}
				return nil
			},
			BeforeRetry: func(context.Context, *dbent.PaymentOrder) error {
				return infraerrors.BadRequest("SHOP_MANUAL_ACTION_REQUIRED", "请在商城订单中手动处理")
			},
		}
	},
	payment.OrderTypeResetCard: func(s *PaymentService) paymentOrderFulfiller {
		return paymentOrderFulfiller{Fulfill: func(ctx context.Context, order *dbent.PaymentOrder, acquire paymentFulfillmentLeaseAcquirer) error {
			return s.executeResetCardFulfillmentWithLeaseAcquirer(ctx, order.ID, acquire)
		}}
	},
}

var defaultForkAutoRecoverySkippedOrderTypes = []string{payment.OrderTypeManualShop}

func registerForkDefaults(s *PaymentService) {
	for orderType, factory := range defaultForkPaymentFulfillers {
		if err := s.forkFulfillment.values.Register(orderType, factory(s)); err != nil {
			slog.Error("duplicate fork payment fulfiller", "order_type", orderType, "error", err)
		}
	}
}

func (s *PaymentService) forkFulfillers() *forkext.KeyedRegistry[string, paymentOrderFulfiller] {
	s.forkFulfillment.once.Do(func() { registerForkDefaults(s) })
	return &s.forkFulfillment.values
}

func isForkRegisteredPaymentOrderType(orderType string) bool {
	_, ok := defaultForkPaymentFulfillers[orderType]
	return ok
}

func forkAutoRecoverySkippedOrderTypes() []string {
	return slices.Clone(defaultForkAutoRecoverySkippedOrderTypes)
}

func isForkAutoRecoverySkippedOrderType(orderType string) bool {
	return slices.Contains(defaultForkAutoRecoverySkippedOrderTypes, orderType)
}

func (s *PaymentService) runForkOnPaidTx(ctx context.Context, client *dbent.Client, order *dbent.PaymentOrder) error {
	if f, ok := s.forkFulfillers().Lookup(order.OrderType); ok && f.OnPaidTx != nil {
		return f.OnPaidTx(ctx, client, order)
	}
	return nil
}

func (s *PaymentService) runForkBeforeRetry(ctx context.Context, order *dbent.PaymentOrder) error {
	if f, ok := s.forkFulfillers().Lookup(order.OrderType); ok && f.BeforeRetry != nil {
		return f.BeforeRetry(ctx, order)
	}
	return nil
}
