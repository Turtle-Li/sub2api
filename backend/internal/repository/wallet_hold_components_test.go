package repository

import (
	"database/sql"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func expectWalletLock(mock sqlmock.Sqlmock, userID int64, balance, frozen, paid, frozenPaid string, migrated bool) {
	mock.ExpectQuery(`SELECT balance::text, COALESCE.*wallet_available_paid::text, wallet_frozen_paid::text.*FROM users.*FOR NO KEY UPDATE`).
		WithArgs(userID).WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen", "paid", "frozen_paid", "bonus", "active", "components", "rollout"}).
		AddRow(balance, frozen, paid, frozenPaid, "0", true, migrated, migrated))
}

func expectRolloutOffHold(mock sqlmock.Sqlmock, userID int64, cash string, balance float64) {
	expectWalletLock(mock, userID, "20", "0", "5", "0", true)
	mock.ExpectQuery("SELECT enabled FROM wallet_hold_component_rollout WHERE singleton").
		WillReturnRows(sqlmock.NewRows([]string{"enabled"}).AddRow(false))
	mock.ExpectQuery(`UPDATE users SET balance = balance - \$2::numeric, frozen_balance = COALESCE\(frozen_balance,0\) \+ \$2::numeric, updated_at = NOW\(\).*status='active'.*balance >= \$2::numeric RETURNING balance, frozen_balance`).
		WithArgs(userID, cash).WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen"}).AddRow(balance, cash))
}

func expectFrozenProtection(mock sqlmock.Sqlmock, userID int64, reserved, paid, tracked string) {
	mock.ExpectQuery(`SELECT COALESCE\(SUM\(reserved_paid_amount \+ reserved_gift_amount\),0\)::text.*SUM\(paid_amount\).*FROM wallet_hold_components.*state='held'.*FROM payment_wallet_fundings`).
		WithArgs(userID).WillReturnRows(sqlmock.NewRows([]string{"reserved", "paid", "tracked"}).AddRow(reserved, paid, tracked))
}

func expectFrozenWalletSnapshot(mock sqlmock.Sqlmock, userID int64, balance, frozen, frozenPaid string, team bool) {
	mock.ExpectQuery(`SELECT COALESCE\(u.balance, 0\)::text.*FROM users u.*FOR NO KEY UPDATE OF u`).
		WithArgs(userID).WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen", "paid", "team", "components"}).
		AddRow(balance, frozen, frozenPaid, team, true))
}

const walletLookupSQL = `SELECT id, user_id, total_amount::text.*FROM wallet_hold_components WHERE hold_scope=\$1 AND hold_key=\$2.*FOR UPDATE`
const walletSettleSQL = `UPDATE users SET balance = balance \+ \$2::numeric - \$3::numeric, frozen_balance = .* - \$4::numeric, wallet_available_paid = wallet_available_paid \+ \$5::numeric - \$6::numeric, wallet_frozen_paid = wallet_frozen_paid - \$7::numeric, wallet_component_version = wallet_component_version \+ 1.*RETURNING balance, frozen_balance`

func expectPaidWalletSettlement(mock sqlmock.Sqlmock, userID int64, scope, key, cash, captured, released string, balance float64) {
	expectWalletLock(mock, userID, "10", cash, "0", cash, true)
	mock.ExpectQuery(walletLookupSQL).WithArgs(scope, key).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "total", "paid", "unpaid", "bonus", "state"}).
			AddRow(8, userID, cash, cash, "0", "0", "held"))
	mock.ExpectQuery(walletSettleSQL).WithArgs(userID, released, "0", cash, released, "0", cash).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen"}).AddRow(balance, 0))
	state := "captured"
	if captured == "0" {
		state = "released"
	}
	mock.ExpectQuery(`UPDATE wallet_hold_components SET state=.*captured_total=.*released_total=.*settled_at=NOW\(\).*WHERE id=\$1 AND state='held' RETURNING id`).
		WithArgs(int64(8), state, captured, captured, "0", "0", released, released, "0", "0").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(8))
}

func TestWalletHoldExactSplit(t *testing.T) {
	d := decimal.RequireFromString
	hold := walletHoldAmounts{d("8.00000002"), d("3.00000001"), d("5.00000001"), d("2.00000001")}
	for _, tc := range []struct {
		actual, paid, unpaid, refundPaid, refundUnpaid, extra, extraPaid string
	}{
		{"0", "0", "0", "3.00000001", "5.00000001", "0", "0"},
		{"1", "1", "0", "2.00000001", "5.00000001", "0", "0"},
		{"3.00000002", "3.00000001", "0.00000001", "0", "5", "0", "0"},
		{"9.00000003", "3.00000001", "5.00000001", "0", "0", "1.00000001", "0.00000001"},
	} {
		t.Run(tc.actual, func(t *testing.T) {
			s := hold.split(d(tc.actual), d("2"), d("0.00000001"))
			require.Equal(t, []string{tc.paid, tc.unpaid, tc.refundPaid, tc.refundUnpaid, tc.extra, tc.extraPaid},
				[]string{s.captured.paid.String(), s.captured.unpaid.String(), s.released.paid.String(), s.released.unpaid.String(), s.extra.String(), s.extraPaid.String()})
			require.Equal(t, "0.00000001", s.released.bonus.String())
			require.True(t, hold.total.Equal(s.captured.total.Add(s.released.total)))
			require.True(t, d(tc.actual).Equal(s.captured.total.Add(s.extra)))
		})
	}
}

func TestWalletHoldLegacyNoTables(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectBegin()
	tx, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer tx.Rollback()
	expectWalletLock(mock, 42, "10", "6", "1", "4", false)
	mock.ExpectQuery(`SELECT COALESCE.*'0' FROM payment_wallet_fundings`).WithArgs(42).
		WillReturnRows(sqlmock.NewRows([]string{"reserved", "paid", "tracked"}).AddRow("2", "2", "0"))
	mock.ExpectExec(`SELECT set_config\('sub2api.wallet_event_kind', 'legacy_hold_settle', true\)`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(walletSettleSQL).WithArgs(42, "3", "0", "4", "1", "0", "2").
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen"}).AddRow(13, 2))
	mock.ExpectExec(`SELECT set_config\('sub2api.wallet_event_kind', '', true\)`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	b, f, err := settlePersonalWalletWithComponentsTx(t.Context(), tx, 42, bgmWalletHold("old"), decimal.NewFromInt(4), decimal.NewFromInt(1), decimal.Zero)
	require.NoError(t, err)
	require.Equal(t, []float64{13, 2}, []float64{b, f})
	require.NoError(t, tx.Commit())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestWalletHoldRolloutMissingIsNotInsufficientBalance(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectBegin()
	tx, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer tx.Rollback()
	expectWalletLock(mock, 42, "10", "0", "3", "0", true)
	mock.ExpectQuery("SELECT enabled FROM wallet_hold_component_rollout WHERE singleton").
		WillReturnRows(sqlmock.NewRows([]string{"enabled"}))
	_, _, err = holdPersonalWalletWithComponentsTx(t.Context(), tx, 42, bgmWalletHold("missing"), decimal.NewFromInt(1), decimal.Zero)
	require.ErrorContains(t, err, "wallet hold component rollout row missing")
	require.NotErrorIs(t, err, sql.ErrNoRows)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestWalletHoldLegacyNoRowsClearsEvent(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	mock.ExpectBegin()
	tx, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer tx.Rollback()
	expectWalletLock(mock, 42, "10", "0", "3", "0", false)
	mock.ExpectQuery(`SELECT COALESCE.*'0' FROM payment_wallet_fundings`).WithArgs(42).
		WillReturnRows(sqlmock.NewRows([]string{"reserved", "paid", "tracked"}).AddRow("0", "0", "0"))
	mock.ExpectExec(`SELECT set_config\('sub2api.wallet_event_kind', 'legacy_hold_settle', true\)`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(walletSettleSQL).WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen"}))
	mock.ExpectExec(`SELECT set_config\('sub2api.wallet_event_kind', '', true\)`).WillReturnResult(sqlmock.NewResult(0, 1))
	_, _, err = settlePersonalWalletWithComponentsTx(t.Context(), tx, 42, bgmWalletHold("old"), decimal.NewFromInt(1), decimal.Zero, decimal.Zero)
	require.ErrorIs(t, err, sql.ErrNoRows)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestWalletHoldRejectsReplaysAndOwnershipMismatch(t *testing.T) {
	for _, tc := range []struct {
		owner int64
		state string
	}{
		{42, "captured"}, {42, "released"}, {43, "held"},
	} {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() })
		mock.ExpectBegin()
		tx, err := db.BeginTx(t.Context(), &sql.TxOptions{})
		require.NoError(t, err)
		expectWalletLock(mock, 42, "10", "9", "0", "1", true)
		mock.ExpectQuery(walletLookupSQL).WithArgs("canvas_bgm", "bgm:a").WillReturnRows(sqlmock.NewRows([]string{"id", "owner", "cash", "paid", "unpaid", "bonus", "state"}).AddRow(1, tc.owner, "1", "1", "0", "0", tc.state))
		mock.ExpectRollback()
		_, _, err = settlePersonalWalletWithComponentsTx(t.Context(), tx, 42, bgmWalletHold("a"), decimal.NewFromInt(1), decimal.Zero, decimal.Zero)
		require.ErrorIs(t, err, service.ErrFrozenHoldConflict)
		require.NoError(t, tx.Rollback())
		require.NoError(t, mock.ExpectationsWereMet())
	}
}
