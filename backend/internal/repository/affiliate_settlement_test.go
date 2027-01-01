package repository

import (
	"context"
	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"regexp"
	"testing"
	"time"
)

func affiliateTestRepo(t *testing.T) (*affiliateRepository, sqlmock.Sqlmock) {
	t.Helper()
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, m.ExpectationsWereMet()); _ = db.Close() })
	return &affiliateRepository{client: dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))}, m
}
func expectAffiliateWalletCredit(m sqlmock.Sqlmock, amount string) {
	m.ExpectExec("SELECT set_config.*affiliate_auto_credit").WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectExec(regexp.QuoteMeta("UPDATE users SET balance=balance+$1,updated_at=NOW() WHERE id=$2 AND deleted_at IS NULL")).WithArgs(amount, 7).WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectExec("SELECT set_config.*''").WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectExec("INSERT INTO user_affiliate_ledger.*balance_after.*aff_quota_after.*aff_frozen_quota_after.*aff_history_quota_after.*'auto_credit'").WillReturnResult(sqlmock.NewResult(1, 1))
}

func TestAffiliateAccrueImmediateOrFrozen(t *testing.T) {
	for _, hours := range []int{0, 168} {
		t.Run((time.Duration(hours) * time.Hour).String(), func(t *testing.T) {
			r, m := affiliateTestRepo(t)
			m.ExpectBegin()
			m.ExpectQuery("SELECT id FROM users.*FOR UPDATE").WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
			m.ExpectQuery("SELECT user_id FROM user_affiliates.*FOR UPDATE").WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
			m.ExpectQuery("SELECT COALESCE.*cancelled_amount").WithArgs(7, 5).WillReturnRows(sqlmock.NewRows([]string{"used"}).AddRow("1.5"))
			m.ExpectExec("UPDATE user_affiliates SET aff_history_quota=.*aff_frozen_quota=.*CASE").WithArgs("2.5", 7, hours).WillReturnResult(sqlmock.NewResult(0, 1))
			m.ExpectExec("INSERT INTO user_affiliate_ledger.*'accrue'.*'frozen'.*'settled'.*make_interval").WithArgs(7, "2.5", 5, nil, nil, "redeem_code", hours).WillReturnResult(sqlmock.NewResult(1, 1))
			if hours == 0 {
				expectAffiliateWalletCredit(m, "2.5")
			}
			m.ExpectCommit()
			amount, reason, err := r.AccrueQuotaWithSource(context.Background(), service.AffiliateAccrual{InviterID: 7, InviteeID: 5, Amount: 5, PerInviteeCap: 4, FreezeHours: hours, SourceType: "redeem_code"})
			require.NoError(t, err)
			require.Empty(t, reason)
			require.Equal(t, 2.5, amount)
		})
	}
}

func TestAffiliateTeamGuardAllSources(t *testing.T) {
	team := int64(42)
	for _, kind := range []string{"team_admin_adjust", "team_recharge"} {
		r, m := affiliateTestRepo(t)
		for _, id := range []int64{5, 6, 7} {
			m.ExpectBegin()
			reason := "self_invite"
			if id == 7 {
				reason = "same_team_member"
				m.ExpectQuery("SELECT EXISTS.*team_members.*status='active'").WithArgs(team, id).WillReturnRows(sqlmock.NewRows([]string{"active"}).AddRow(true))
			}
			m.ExpectCommit()
			amount, got, err := r.AccrueQuotaWithSource(context.Background(), service.AffiliateAccrual{InviterID: id, InviteeID: 5, InitiatorID: 6, Amount: 2, SourceType: kind, SourceTeamID: &team})
			require.NoError(t, err)
			require.Zero(t, amount)
			require.Equal(t, reason, got)
		}
	}
}

func expectAffiliateCancellation(m sqlmock.Sqlmock, delta string, full bool, id int64) {
	m.ExpectExec("UPDATE user_affiliate_ledger SET cancelled_amount=").WithArgs(delta, full, id).WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectExec("UPDATE user_affiliates SET aff_frozen_quota=GREATEST.*aff_history_quota=GREATEST").WithArgs(delta, 7).WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectExec("INSERT INTO user_affiliate_ledger.*'clawback'.*'cancelled'").WithArgs(7, delta, 5, 10, 42, "team_recharge").WillReturnResult(sqlmock.NewResult(1, 1))
}

func TestAffiliateBatchSettlesNetAndCancelsRefunded(t *testing.T) {
	r, m := affiliateTestRepo(t)
	m.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id", "uid", "source", "order", "team", "kind", "amount", "cancelled", "status"}).
		AddRow(1, 7, 5, 10, 42, "team_recharge", "3.5", "0.5", "REFUNDED").
		AddRow(2, 7, 5, 11, nil, "payment_balance", "6", "1.5", "PARTIALLY_REFUNDED")
	m.ExpectQuery(regexp.QuoteMeta(dueAffiliateSQL)).WithArgs(0, 200).WillReturnRows(rows)
	m.ExpectQuery("SELECT id FROM users.*FOR UPDATE").WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	expectAffiliateCancellation(m, "3", true, 1)
	m.ExpectExec("UPDATE user_affiliate_ledger SET settlement_status='settled'.*frozen_until=NULL").WithArgs(2).WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectExec("UPDATE user_affiliates SET aff_frozen_quota=GREATEST").WithArgs("4.5", 7).WillReturnResult(sqlmock.NewResult(0, 1))
	expectAffiliateWalletCredit(m, "4.5")
	m.ExpectCommit()
	n, ids, err := r.SettleFrozenQuotas(context.Background(), 0, 200)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	require.Equal(t, []int64{7}, ids)
}

func TestAffiliateClawbackCumulativePartialThenFull(t *testing.T) {
	ctx := context.Background()
	r, m := affiliateTestRepo(t)
	m.ExpectBegin()
	tx, err := r.client.Tx(ctx)
	require.NoError(t, err)
	ctx = dbent.NewTxContext(ctx, tx)
	for _, tc := range []struct {
		current, delta string
		full           bool
	}{{"0", "0.33333333", false}, {"0.33333333", "", false}, {"0.33333333", "0.66666667", true}} {
		m.ExpectQuery("SELECT .*source_order_id=.*settlement_status='frozen'.*FOR UPDATE").WithArgs(10).WillReturnRows(sqlmock.NewRows([]string{"id", "uid", "source", "order", "team", "kind", "amount", "cancelled", "status"}).AddRow(1, 7, 5, 10, 42, "team_recharge", "1", tc.current, ""))
		if tc.delta != "" {
			expectAffiliateCancellation(m, tc.delta, tc.full, 1)
		}
		require.NoError(t, r.ClawbackFrozenRebateForOrderTx(ctx, 10, 1, 3, tc.full))
	}
	m.ExpectCommit()
	require.NoError(t, tx.Commit())
	_, err = affiliateCancellationTarget(decimal.NewFromInt(1), 1, 0, false)
	require.Error(t, err)
}
