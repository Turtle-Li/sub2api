package service

import (
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestShopExtExpiredCompletionRecoversFromDurableAudit(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	defer func() { _ = client.Close() }()
	s := &ShopService{client: client}
	paid := time.Now().UTC().Truncate(time.Microsecond).Add(-8 * 24 * time.Hour)
	done := paid.Add(time.Minute)
	req := ExtShopCompleteRequest{IdempotencyKey: "shop:complete:auto:11:ref", ExpectedPaidAt: paid, CompletedAt: done,
		AuditEvent: "SHOP_ACTION_COMPLETE", AuditActor: "system:shop-actions", AuditDetail: map[string]any{"action_id": "ref"}}
	for _, match := range []bool{true, false} {
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT .*payment_orders.*FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "status", "order_type", "paid_at", "completed_at"}).AddRow(11, 7, OrderStatusCompleted, payment.OrderTypeManualShop, paid, done))
		mock.ExpectExec("INSERT INTO idempotency_records").WillReturnResult(sqlmock.NewResult(0, 1))
		rows := sqlmock.NewRows([]string{"match"})
		if match {
			rows.AddRow(1)
		}
		mock.ExpectQuery("SELECT 1 FROM payment_audit_logs").WithArgs("11", req.AuditEvent, req.AuditActor, `{"action_id":"ref"}`).WillReturnRows(rows)
		if match {
			mock.ExpectExec("UPDATE idempotency_records").WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
		} else {
			mock.ExpectRollback()
		}
		got, err := s.CompleteExtShopOrder(t.Context(), "shop", 11, req)
		if match {
			require.NoError(t, err)
			require.Equal(t, ExtShopCompleteReceipt{11, OrderStatusCompleted, done}, got)
		} else {
			require.Equal(t, "SHOP_ALREADY_COMPLETED_REVIEW", infraerrors.Reason(err))
		}
		require.NoError(t, mock.ExpectationsWereMet())
	}
}

func TestShopExtExpiredCompletionReceipt(t *testing.T) {
	paid := time.Now().UTC().Truncate(time.Microsecond).Add(-8 * 24 * time.Hour)
	done := paid.Add(time.Minute)
	o := &dbent.PaymentOrder{ID: 11, UserID: 7, Status: OrderStatusCompleted, OrderType: payment.OrderTypeManualShop, PaidAt: &paid, CompletedAt: &done}
	req := ExtShopCompleteRequest{ExpectedPaidAt: paid, CompletedAt: done}
	got, err := replayExtShopCompletion(o, req, true)
	require.NoError(t, err)
	require.Equal(t, ExtShopCompleteReceipt{11, OrderStatusCompleted, done}, got)
	for _, tc := range []struct {
		paid, completed time.Time
		audit           bool
	}{
		{paid, done, false}, {paid.Add(time.Second), done, true}, {paid, done.Add(time.Second), true},
	} {
		req.ExpectedPaidAt, req.CompletedAt = tc.paid, tc.completed
		_, err = replayExtShopCompletion(o, req, tc.audit)
		require.Equal(t, "SHOP_ALREADY_COMPLETED_REVIEW", infraerrors.Reason(err))
	}
}
