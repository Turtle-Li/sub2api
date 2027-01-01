package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentproviderinstance"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

func selfRefundAnchor(o *dbent.PaymentOrder) time.Time {
	if o.CompletedAt != nil {
		return *o.CompletedAt
	}
	if o.PaidAt != nil {
		return *o.PaidAt
	}
	return o.CreatedAt
}

func checkSelfRefundWindow(o *dbent.PaymentOrder, days int, now time.Time) error {
	if days > 0 && now.After(selfRefundAnchor(o).Add(time.Duration(days)*24*time.Hour)) {
		return infraerrors.BadRequest("REFUND_WINDOW_EXPIRED", fmt.Sprintf("已超过 %d 天自助退款期限", days)).WithMetadata(map[string]string{"window_days": strconv.Itoa(days)})
	}
	return nil
}

func checkSelfRefundFunding(f *paymentWalletFunding, u *dbent.User, used bool) error {
	if f == nil || u == nil {
		return infraerrors.Forbidden("REFUND_REQUIRES_MANUAL_REVIEW", "缺少订单资金溯源记录，请联系人工审核")
	}
	eps := decimal.New(1, -8)
	if used || !f.RefundedPaid.IsZero() || !f.ReclaimedGift.IsZero() || !f.ReservedPaid.IsZero() || !f.ReservedGift.IsZero() ||
		decimal.NewFromFloat(u.WalletAvailablePaid).Add(eps).LessThan(f.Paid) || decimal.NewFromFloat(u.Balance).Add(eps).LessThan(f.Paid.Add(f.Gift)) {
		return infraerrors.BadRequest("REFUND_ORDER_ALREADY_USED", "订单余额已使用，不支持自助退款")
	}
	return nil
}

func (s *PaymentService) validateSelfRefundWallet(ctx context.Context, c *dbent.Client, o *dbent.PaymentOrder, lock bool) error {
	if err := checkSelfRefundWindow(o, s.settingService.GetUserRefundWindowDays(ctx), time.Now()); err != nil {
		return err
	}
	f, u, err := loadPaymentWalletRefundState(ctx, c, o.ID, o.UserID, lock)
	if errors.Is(err, errRefundAccountingMissing) {
		return checkSelfRefundFunding(nil, nil, false)
	}
	if err != nil {
		return err
	}
	if err := checkSelfRefundFunding(f, u, false); err != nil {
		return err
	}
	var used bool
	err = scanTeamPaymentRow(ctx, c, &used, `SELECT EXISTS(SELECT 1 FROM usage_logs WHERE user_id=$1 AND created_at >= $2 AND actual_cost>0)
 OR EXISTS(SELECT 1 FROM team_wallet_ledger WHERE entry_type='personal_transfer_in' AND actor_user_id=$1 AND created_at >= $2)`, o.UserID, selfRefundAnchor(o))
	if err != nil {
		return err
	}
	return checkSelfRefundFunding(f, u, used)
}

// UserOrderPresentations adds user-only refund eligibility to the existing batched invoice projection.
func (s *PaymentService) UserOrderPresentations(ctx context.Context, uid int64, orders []*dbent.PaymentOrder) (map[int64]PaymentOrderInvoicePresentation, error) {
	result, err := s.InvoiceOrderPresentations(ctx, orders)
	if err != nil || len(orders) == 0 {
		return result, err
	}
	days := s.settingService.GetUserRefundWindowDays(ctx)
	now := time.Now()
	var candidates []*dbent.PaymentOrder
	for _, o := range orders {
		if o == nil {
			continue
		}
		p := result[o.ID]
		if days > 0 && o.OrderType == payment.OrderTypeBalance {
			deadline := selfRefundAnchor(o).Add(time.Duration(days) * 24 * time.Hour)
			p.SelfRefundDeadline = &deadline
		}
		switch {
		case o.UserID != uid || o.OrderType != payment.OrderTypeBalance:
			p.SelfRefundIneligibleReason = "INVALID_ORDER_TYPE"
		case refundAlreadySettled(o):
			p.SelfRefundIneligibleReason = "REFUND_ALREADY_SETTLED"
		case o.Status != OrderStatusCompleted:
			p.SelfRefundIneligibleReason = "INVALID_STATUS"
		case !refundStateValid(o):
			p.SelfRefundIneligibleReason = "INVALID_REFUND_STATE"
		default:
			manual, e := paymentOrderRequiresManualRefund(o)
			switch {
			case e != nil:
				p.SelfRefundIneligibleReason = "INVALID_PRODUCT_SNAPSHOT"
			case manual:
				p.SelfRefundIneligibleReason = "REFUND_REQUIRES_MANUAL_REVIEW"
			case p.Invoice != nil && p.Invoice.Status == InvoiceStatusIssued:
				p.SelfRefundIneligibleReason = "REFUND_INVOICED_ORDER"
			case checkSelfRefundWindow(o, days, now) != nil:
				p.SelfRefundIneligibleReason = "REFUND_WINDOW_EXPIRED"
			default:
				candidates = append(candidates, o)
			}
		}
		result[o.ID] = p
	}
	if len(candidates) == 0 {
		return result, nil
	}
	instances, err := s.entClient.PaymentProviderInstance.Query().Where(paymentproviderinstance.AllowUserRefundEQ(true)).Select(paymentproviderinstance.FieldID, paymentproviderinstance.FieldProviderKey).All(ctx)
	if err != nil {
		return nil, err
	}
	providers := make(map[int64]string, len(instances))
	for _, inst := range instances {
		providers[inst.ID] = inst.ProviderKey
	}
	eligible := make([]*dbent.PaymentOrder, 0, len(candidates))
	for _, o := range candidates {
		if selfRefundProviderAllowed(o, providers) {
			eligible = append(eligible, o)
			continue
		}
		p := result[o.ID]
		p.SelfRefundIneligibleReason = "USER_REFUND_DISABLED"
		result[o.ID] = p
	}
	if len(eligible) == 0 {
		return result, nil
	}
	u, err := refundWalletUser(ctx, s.entClient, uid, false)
	if err != nil {
		return nil, err
	}
	funding, err := s.selfRefundFundings(ctx, uid, eligible)
	if err != nil {
		return nil, err
	}
	latest, err := latestSelfRefundSpend(ctx, s.entClient, uid)
	if err != nil {
		return nil, err
	}
	for _, o := range eligible {
		p := result[o.ID]
		e := checkSelfRefundFunding(funding[o.ID], u, !latest.IsZero() && !latest.Before(selfRefundAnchor(o)))
		p.SelfRefundEligible = e == nil
		if e != nil {
			p.SelfRefundIneligibleReason = infraerrors.Reason(e)
		}
		result[o.ID] = p
	}
	return result, nil
}

func selfRefundProviderAllowed(o *dbent.PaymentOrder, providers map[int64]string) bool {
	id := strings.TrimSpace(psStringValue(o.ProviderInstanceID))
	key := ""
	if snapshot := psOrderProviderSnapshot(o); snapshot != nil {
		key = snapshot.ProviderKey
		if key == payment.TypeUnifiedPay {
			return false
		}
		if other := strings.TrimSpace(snapshot.ProviderInstanceID); other != "" {
			if id != "" && !strings.EqualFold(id, other) {
				return false
			}
			id = other
		}
	}
	n, err := strconv.ParseInt(id, 10, 64)
	actual, ok := providers[n]
	return err == nil && ok && (key == "" || strings.EqualFold(key, strings.TrimSpace(actual)))
}

func (s *PaymentService) selfRefundFundings(ctx context.Context, uid int64, orders []*dbent.PaymentOrder) (map[int64]*paymentWalletFunding, error) {
	args := []any{uid}
	marks := make([]string, 0, len(orders))
	for _, o := range orders {
		args = append(args, o.ID)
		marks = append(marks, "$"+strconv.Itoa(len(args)))
	}
	rows, err := s.entClient.QueryContext(ctx, `SELECT payment_order_id,paid_credit_amount,gift_credit_amount,refunded_paid_amount,reclaimed_gift_amount,reserved_paid_amount,reserved_gift_amount FROM payment_wallet_fundings WHERE user_id=$1 AND payment_order_id IN (`+strings.Join(marks, ",")+")", args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := make(map[int64]*paymentWalletFunding, len(orders))
	for rows.Next() {
		f := &paymentWalletFunding{UserID: uid}
		if err := rows.Scan(&f.OrderID, &f.Paid, &f.Gift, &f.RefundedPaid, &f.ReclaimedGift, &f.ReservedPaid, &f.ReservedGift); err != nil {
			return nil, err
		}
		result[f.OrderID] = f
	}
	return result, rows.Err()
}

func latestSelfRefundSpend(ctx context.Context, c *dbent.Client, uid int64) (time.Time, error) {
	var latest time.Time
	for _, query := range []string{
		"SELECT created_at FROM usage_logs WHERE user_id=$1 AND actual_cost>0 ORDER BY created_at DESC LIMIT 1",
		"SELECT created_at FROM team_wallet_ledger WHERE actor_user_id=$1 AND entry_type='personal_transfer_in' ORDER BY created_at DESC LIMIT 1",
	} {
		rows, err := c.QueryContext(ctx, query, uid)
		if err != nil {
			return latest, err
		}
		if rows.Next() {
			var at time.Time
			if err = rows.Scan(&at); err == nil && at.After(latest) {
				latest = at
			}
		} else {
			err = rows.Err()
		}
		_ = rows.Close()
		if err != nil {
			return latest, err
		}
	}
	return latest, nil
}
