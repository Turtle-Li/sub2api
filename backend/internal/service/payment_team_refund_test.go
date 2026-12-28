//go:build unit

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

type paymentTeamInflight struct {
	amount decimal.Decimal
	err    error
}

func (r *paymentTeamInflight) ReadInflightBalance(context.Context, int64) (decimal.Decimal, error) {
	return r.amount, r.err
}

func TestPaymentTeamRefundHistoricalSettlement(t *testing.T) {
	ctx := t.Context()
	svc, order, plan := newUnifiedRefundFixture(t, newUnifiedRefundSQLiteClient(t), payment.TypeAlipay)
	attempt, err := svc.reserveUnifiedRefundAttempt(ctx, plan)
	require.NoError(t, err)
	require.False(t, attempt.EntitlementReserved)
	_, err = svc.entClient.ExecContext(ctx, "CREATE TABLE team_payment_orders(order_id INTEGER PRIMARY KEY,team_id INTEGER); CREATE TABLE teams(id INTEGER PRIMARY KEY,principal_user_id INTEGER)")
	require.NoError(t, err)
	_, err = svc.entClient.ExecContext(ctx, "INSERT INTO teams VALUES(1,$1)", order.UserID)
	require.NoError(t, err)
	_, err = svc.entClient.ExecContext(ctx, "INSERT INTO team_payment_orders VALUES($1,1)", order.ID)
	require.NoError(t, err)
	require.NoError(t, svc.entClient.User.UpdateOneID(order.UserID).SetFrozenBalance(3).Exec(ctx))
	r := &paymentTeamInflight{amount: decimal.NewFromInt(2)}
	t.Cleanup(SetCLITeamInflightReadersForTest(nil, r))
	result, err := svc.applyUnifiedRefundResource(ctx, order.ID, unifiedRefundFixtureResource(attempt, "SUCCEEDED"), "webhook")
	require.NoError(t, err)
	require.Equal(t, 5.0, result.BalanceDeducted)
	require.NotEmpty(t, result.Warning)
	assertUnifiedRefundBalance(t, svc, order, OrderStatusRefunded, 5)
	stored, err := loadUnifiedRefundAttempt(ctx, svc.entClient, order.ID, attempt.ProductRefundNo)
	require.NoError(t, err)
	require.True(t, stored.NeedsManualReview)
}

func TestPaymentTeamRefundNetWallet(t *testing.T) {
	ctx := context.Background()
	svc, order := newReviewedBalanceRefundFixture(t, 100, 0.1)
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := svc.entClient.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	// A legacy personal hold is eligible for review only after rollout.
	exec("UPDATE wallet_hold_component_rollout SET enabled=TRUE")
	exec("UPDATE users SET frozen_balance=15 WHERE id=$1", order.UserID)
	r := &paymentTeamInflight{err: errors.New("redis down")}
	t.Cleanup(SetCLITeamInflightReadersForTest(nil, r))
	for _, ddl := range []string{
		"CREATE TABLE team_payment_orders(order_id INTEGER PRIMARY KEY, team_id INTEGER)",
		"CREATE TABLE teams(id INTEGER PRIMARY KEY, principal_user_id INTEGER)",
		"CREATE TABLE team_subscription_funding_holds(team_id INTEGER, status TEXT, reserved_wallet NUMERIC, lease_expires_at TIMESTAMP)",
	} {
		personal, err := svc.ReviewRefund(ctx, order.ID)
		require.NoError(t, err)
		require.Equal(t, 100.0, personal.EntitlementAmount)
		exec(ddl)
	}
	exec("INSERT INTO teams VALUES(8,$1)", order.UserID)
	exec("INSERT INTO team_payment_orders VALUES($1,8)", order.ID)
	exec("INSERT INTO team_subscription_funding_holds VALUES(8,'held',20,'2999-01-01'),(8,'held',50,'2001-01-01'),(8,'released',50,'2999-01-01'),(9,'held',50,'2999-01-01')")
	// Another refund moved 5 out of balance into frozen_balance already.
	exec("UPDATE users SET wallet_frozen_paid=2 WHERE id=$1", order.UserID)
	exec("INSERT INTO payment_wallet_fundings(payment_order_id,user_id,paid_credit_amount,cash_paid_minor,currency,reserved_paid_amount,reserved_gift_amount) VALUES(-1,$1,2,200,'CNY',2,3)", order.UserID)
	_, err := svc.ReviewRefund(ctx, order.ID)
	require.Error(t, err)
	r.err = nil
	r.amount = decimal.NewFromInt(10)
	review, err := svc.ReviewRefund(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, 60.0, review.Balance.AvailableBalance)
	// With 0.10 paid and 59.90 gift available, 0.06 would need 59.94 gift.
	require.Equal(t, 50.0, review.EntitlementAmount)
	require.Equal(t, 0.05, review.MaxRefundAmount)
	plan, err := svc.PrepareReviewedRefund(ctx, order.ID, review.QuoteRevision, "team refund")
	require.NoError(t, err)
	r.amount = decimal.NewFromInt(70)
	denied, err := svc.ReviewRefund(ctx, order.ID)
	require.NoError(t, err)
	require.False(t, denied.CanRefund)
	require.Zero(t, denied.Balance.AvailablePaidCredit)
	r.amount = decimal.NewFromInt(11)
	_, err = svc.reserveUnifiedRefundAttempt(ctx, plan)
	require.Equal(t, "REFUND_QUOTE_STALE", infraerrors.Reason(err))
	r.err = errors.New("redis down")
	_, err = svc.reserveUnifiedRefundAttempt(ctx, plan)
	require.Error(t, err)
	_, u := loadReviewedBalanceRefundState(t, svc, order)
	require.Equal(t, 100.0, u.Balance)
	r.amount, r.err = decimal.NewFromInt(10), nil
	attempt, err := svc.reserveUnifiedRefundAttempt(ctx, plan)
	require.NoError(t, err)
	require.True(t, attempt.EntitlementReserved)
	_, u = loadReviewedBalanceRefundState(t, svc, order)
	require.Equal(t, 50.0, u.Balance)
	require.Equal(t, 65.0, u.FrozenBalance)
}
