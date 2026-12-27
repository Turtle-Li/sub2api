//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestPaymentStatsPostgresGroupingAndRank(t *testing.T) {
	ctx := context.Background()
	client := testEntTx(t).Client()
	// Exercise the real column types without other integration fixtures.
	_, err := client.ExecContext(ctx, `CREATE TEMPORARY TABLE payment_orders ON COMMIT DROP AS
		SELECT id, user_id, user_email, payment_type, pay_amount, paid_at, provider_snapshot, status
		FROM public.payment_orders WITH NO DATA`)
	require.NoError(t, err)
	svc := service.NewPaymentService(client, nil, nil, nil, nil, nil, nil, nil, nil)
	empty, err := svc.GetDashboardStats(ctx, 0)
	require.NoError(t, err)
	require.Len(t, empty.DailySeries, 30)
	require.NotNil(t, empty.TopUsers)
	require.NotNil(t, empty.PaymentMethods)
	require.Empty(t, empty.TotalAmount)
	_, err = client.ExecContext(ctx, `INSERT INTO payment_orders VALUES
		(1, 1, 'first', 'stripe', 10.01, CURRENT_DATE, '{"currency":" usd "}', 'COMPLETED'),
		(2, 1, 'later', 'stripe', 5.00, CURRENT_DATE - INTERVAL '1 second', '{"currency":"USD"}', 'PAID'),
		(3, 2, 'two', 'alipay', 3, CURRENT_DATE - INTERVAL '1 second', '{"currency":"bad!"}', 'RECHARGING'),
		(4, 3, 'three', 'alipay', 4, CURRENT_DATE - INTERVAL '1 second', NULL, 'COMPLETED'),
		(5, 4, 'four', 'other', 90, CURRENT_DATE, '{}', 'FAILED'),
		(6, 5, 'five', 'other', 90, NULL, '{}', 'PENDING'),
		(7, 6, 'six', 'other', 90, CURRENT_DATE - INTERVAL '5 days', '{}', 'PAID'),
		(8, 7, 'seven', 'other', 90, NULL, '{}', 'PAID')`)
	require.NoError(t, err)
	got, err := svc.GetDashboardStats(ctx, 3)
	require.NoError(t, err)
	require.Equal(t, 4, got.TotalCount)
	require.Equal(t, 1, got.PendingOrders)
	require.Equal(t, 1, got.TodayCount)
	require.Equal(t, service.CurrencyAmounts{"CNY": 7, "USD": 15.01}, got.TotalAmount)
	require.Equal(t, service.CurrencyAmounts{"USD": 10.01}, got.TodayAmount)
	require.Equal(t, service.CurrencyAmounts{"CNY": 3.5, "USD": 7.51}, got.AvgAmount)
	require.Equal(t, []service.PaymentMethodStat{
		{Type: "alipay", Amount: service.CurrencyAmounts{"CNY": 7}, Count: 2},
		{Type: "stripe", Amount: service.CurrencyAmounts{"USD": 15.01}, Count: 2},
	}, got.PaymentMethods)
	require.Equal(t, []service.TopUserStat{{UserID: 1, Email: "first", Amount: 15.01}}, got.TopUsers["USD"])
	require.Len(t, got.DailySeries, 3)
	require.Empty(t, got.DailySeries[0].Amount)
	require.Equal(t, service.CurrencyAmounts{"CNY": 7, "USD": 5}, got.DailySeries[1].Amount)
	require.Equal(t, service.DailyStats{Date: time.Now().Format("2006-01-02"), Amount: service.CurrencyAmounts{"USD": 10.01}, Count: 1}, got.DailySeries[2])
	_, err = client.ExecContext(ctx, `INSERT INTO payment_orders SELECT n, n, 'user', 'stripe', n, CURRENT_DATE, '{"currency":"USD"}'::jsonb, 'PAID' FROM generate_series(20,32) n`)
	require.NoError(t, err)
	got, err = svc.GetDashboardStats(ctx, 3)
	require.NoError(t, err)
	require.Len(t, got.TopUsers["CNY"], 2)
	require.Len(t, got.TopUsers["USD"], 10)
	require.EqualValues(t, 32, got.TopUsers["USD"][0].UserID)
	require.EqualValues(t, 23, got.TopUsers["USD"][9].UserID)
}
