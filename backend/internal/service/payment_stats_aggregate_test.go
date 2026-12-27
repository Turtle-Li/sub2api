package service

import (
	"context"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/stretchr/testify/require"
)

func TestPaymentStatsAggregatesMatchDashboardContract(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	defer func() { _ = client.Close() }()
	s := &PaymentService{entClient: client}
	loc, err := time.LoadLocation("America/Los_Angeles")
	require.NoError(t, err)
	today := time.Date(2026, 3, 9, 0, 0, 0, 0, loc)
	since := today.AddDate(0, 0, -2).Add(12 * time.Hour)
	yesterday := today.Add(-time.Minute)
	first := since.Add(time.Minute)
	orders := []*dbent.PaymentOrder{
		{UserID: 10, UserEmail: "a", PaymentType: "card", PayAmount: 2.01, PaidAt: &first, ProviderSnapshot: map[string]any{"currency": " usd "}},
		{UserID: 10, UserEmail: "a", PaymentType: "card", PayAmount: 3.01, PaidAt: &today, ProviderSnapshot: map[string]any{"currency": "USD"}},
		{UserID: 20, UserEmail: "b", PaymentType: "bank", PayAmount: 1.11, PaidAt: &yesterday, ProviderSnapshot: map[string]any{"currency": "???"}},
	}
	want := &DashboardStats{}
	computeBasicStats(want, orders, today)
	want.PaymentMethods = buildMethodDistribution(orders)
	want.DailySeries = buildDailySeries(orders, since, 2)
	want.TopUsers = buildTopUsers(orders)
	rows := sqlmock.NewRows([]string{"currency", "day", "payment_type", "n", "amount", "today_n", "today_amount", "uid", "email"}).
		AddRow("CNY", nil, nil, 1, 1.11, 0, 0, nil, "").
		AddRow("USD", nil, nil, 2, 5.02, 1, 3.01, nil, "").
		AddRow("CNY", "2026-03-08", nil, 1, 1.11, 0, 0, nil, "").
		AddRow("USD", "2026-03-07", nil, 1, 2.01, 0, 0, nil, "").
		AddRow("USD", "2026-03-09", nil, 1, 3.01, 1, 3.01, nil, "").
		AddRow("USD", nil, "card", 2, 5.02, 1, 3.01, nil, "").
		AddRow("CNY", nil, "bank", 1, 1.11, 0, 0, nil, "").
		AddRow("CNY", nil, nil, 1, 1.11, 0, 0, 20, "b").
		AddRow("USD", nil, nil, 2, 5.02, 0, 0, 10, "a")
	mock.ExpectQuery("WITH paid AS .*GROUP BY GROUPING SETS.*row_number.*WHERE r.rank <=").
		WithArgs(sqlmock.AnyArg(), since, today, "CNY", sqlmock.AnyArg(), topUsersLimit).
		WillReturnRows(rows).RowsWillBeClosed()
	got, err := s.postgresDashboardStats(context.Background(), since, today, 2, []string{OrderStatusCompleted, OrderStatusPaid, OrderStatusRecharging})
	require.NoError(t, err)
	require.Equal(t, want, got)
	require.NoError(t, mock.ExpectationsWereMet())
}
