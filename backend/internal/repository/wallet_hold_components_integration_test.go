//go:build integration

package repository

import (
	"database/sql"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func walletHoldExec(t *testing.T, tx *sql.Tx, query string, args ...any) {
	t.Helper()
	_, err := tx.ExecContext(t.Context(), query, args...)
	require.NoError(t, err)
}

// Use in sequential tests whose repositories commit independent transactions.
func enableCommittedWalletHolds(t *testing.T, userIDs ...int64) {
	t.Helper()
	var enabled bool
	require.NoError(t, integrationDB.QueryRowContext(t.Context(), `SELECT enabled FROM wallet_hold_component_rollout WHERE singleton`).Scan(&enabled))
	cleanupCommittedFixture(t, `UPDATE wallet_hold_component_rollout SET enabled=$1 WHERE singleton`, enabled)
	_, err := integrationDB.ExecContext(t.Context(), `UPDATE wallet_hold_component_rollout SET enabled=TRUE WHERE singleton`)
	require.NoError(t, err)
	for _, id := range userIDs {
		cleanupCommittedFixture(t, `DELETE FROM wallet_hold_components WHERE user_id=$1`, id)
	}
}

func assertCommittedWalletHold(t *testing.T, userID int64, scope, key, want string) {
	t.Helper()
	var state string
	require.NoError(t, integrationDB.QueryRowContext(t.Context(), `SELECT COALESCE((SELECT state FROM wallet_hold_components
		WHERE user_id=$1 AND hold_scope=$2 AND hold_key=$3), '')`, userID, scope, key).Scan(&state))
	require.Equal(t, want, state)
}

func walletHoldTestUser(t *testing.T, tx *sql.Tx, paid string) int64 {
	t.Helper()
	var id int64
	require.NoError(t, tx.QueryRowContext(t.Context(), `INSERT INTO users(email,password_hash,balance,wallet_available_paid)
		VALUES($1,'fixture',20,$2) RETURNING id`, uuid.NewString()+"@example.org", paid).Scan(&id))
	return id
}

func walletHoldRefund(t *testing.T, tx *sql.Tx, uid int64) {
	t.Helper()
	walletHoldExec(t, tx, `WITH o AS (INSERT INTO payment_orders(user_id,amount,pay_amount,status,expires_at)
		VALUES($1,2,2,'COMPLETED',NOW()) RETURNING id)
		INSERT INTO payment_wallet_fundings(payment_order_id,user_id,paid_credit_amount,cash_paid_minor,currency,reserved_paid_amount)
		SELECT id,$1,2,200,'CNY',2 FROM o`, uid)
	walletHoldExec(t, tx, `UPDATE users SET frozen_balance=2,wallet_frozen_paid=2 WHERE id=$1`, uid)
}

func assertHoldWallet(t *testing.T, tx *sql.Tx, uid int64, want ...string) {
	t.Helper()
	var balance, frozen, paid, frozenPaid decimal.Decimal
	require.NoError(t, tx.QueryRowContext(t.Context(), `SELECT balance,frozen_balance,wallet_available_paid,wallet_frozen_paid
		FROM users WHERE id=$1`, uid).Scan(&balance, &frozen, &paid, &frozenPaid))
	require.Equal(t, want, []string{balance.String(), frozen.String(), paid.String(), frozenPaid.String()})
}

func assertHoldParts(t *testing.T, tx *sql.Tx, ref walletHoldRef, state string, want ...string) {
	t.Helper()
	var got [8]decimal.Decimal
	var status string
	var settled bool
	require.NoError(t, tx.QueryRowContext(t.Context(), `SELECT state, settled_at IS NOT NULL,
		captured_total,captured_paid,captured_unpaid,captured_bonus,released_total,released_paid,released_unpaid,released_bonus
		FROM wallet_hold_components WHERE hold_scope=$1 AND hold_key=$2`, ref.scope, ref.key).
		Scan(&status, &settled, &got[0], &got[1], &got[2], &got[3], &got[4], &got[5], &got[6], &got[7]))
	require.Equal(t, state, status)
	require.Equal(t, state != "held", settled)
	var parts []string
	for _, v := range got {
		parts = append(parts, v.String())
	}
	require.Equal(t, want, parts)
}

func TestWalletHoldPostgresRolloutLegacyAndTracked(t *testing.T) {
	ctx := t.Context()
	tx := testTx(t)
	d := decimal.RequireFromString
	uid := walletHoldTestUser(t, tx, "2")
	walletHoldRefund(t, tx, uid)
	legacy, tracked := bgmWalletHold("old"), batchImageWalletHold("tracked")
	_, _, err := holdPersonalWalletWithComponentsTx(ctx, tx, uid, legacy, d("6"), decimal.Zero)
	require.NoError(t, err)
	assertHoldWallet(t, tx, uid, "14", "8", "0", "4")
	var count int
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM wallet_hold_components WHERE user_id=$1`, uid).Scan(&count))
	require.Zero(t, count)
	walletHoldExec(t, tx, `UPDATE wallet_hold_component_rollout SET enabled=TRUE`)
	walletHoldExec(t, tx, `UPDATE users SET wallet_available_paid=3 WHERE id=$1`, uid)
	_, _, err = holdPersonalWalletWithComponentsTx(ctx, tx, uid, tracked, d("4"), d("2.25"))
	require.NoError(t, err)
	assertHoldWallet(t, tx, uid, "10", "12", "0", "7")
	assertHoldParts(t, tx, tracked, "held", "0", "0", "0", "0", "0", "0", "0", "0")

	// Of six legacy credits only 7 - 2 (refund) - 3 (tracked) = 2 are paid.
	// Capture one and return one paid plus four unpaid.
	_, _, err = settlePersonalWalletWithComponentsTx(ctx, tx, uid, legacy, d("6"), d("1"), decimal.Zero)
	require.NoError(t, err)
	assertHoldWallet(t, tx, uid, "15", "6", "1", "5")
	walletHoldExec(t, tx, `UPDATE users SET balance=balance-1 WHERE id=$1`, uid)
	assertHoldWallet(t, tx, uid, "14", "6", "0", "5")
	// Pausing new snapshots cannot strand an already tracked hold.
	walletHoldExec(t, tx, `UPDATE wallet_hold_component_rollout SET enabled=FALSE`)
	_, _, err = settlePersonalWalletWithComponentsTx(ctx, tx, uid, tracked, d("4"), d("2"), d("1.25"))
	require.NoError(t, err)
	assertHoldWallet(t, tx, uid, "16", "2", "1", "2")
	assertHoldParts(t, tx, tracked, "captured", "2", "2", "0", "1.25", "2", "1", "1", "1")
	var kind string
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT COUNT(*),MIN(event_kind) FROM wallet_principal_events WHERE user_id=$1`, uid).Scan(&count, &kind))
	require.Equal(t, 1, count)
	require.Equal(t, "legacy_hold_settle", kind)
	_, _, err = settlePersonalWalletWithComponentsTx(ctx, tx, uid, tracked, d("4"), decimal.Zero, decimal.Zero)
	require.ErrorIs(t, err, service.ErrFrozenHoldConflict)
}

func TestWalletHoldPostgresUnpaidAndExtraDebit(t *testing.T) {
	for _, tc := range []struct{ actual, balance, paid, state, captured, released string }{
		{"0", "20", "3", "released", "0", "5"},
		{"2", "18", "3", "captured", "2", "3"},
		{"8.00000001", "11.99999999", "0", "captured", "5", "0"},
	} {
		t.Run(tc.actual, func(t *testing.T) {
			ctx := t.Context()
			tx := testTx(t)
			walletHoldExec(t, tx, `UPDATE wallet_hold_component_rollout SET enabled=TRUE`)
			uid := walletHoldTestUser(t, tx, "0")
			walletHoldRefund(t, tx, uid)
			ref := videoWalletHold(ccVideoTable, uuid.NewString())
			_, _, err := holdPersonalWalletWithComponentsTx(ctx, tx, uid, ref, decimal.NewFromInt(5), decimal.Zero)
			require.NoError(t, err)
			assertHoldWallet(t, tx, uid, "15", "7", "0", "2")
			walletHoldExec(t, tx, `UPDATE users SET wallet_available_paid=3 WHERE id=$1`, uid)
			_, _, err = settlePersonalWalletWithComponentsTx(ctx, tx, uid, ref, decimal.NewFromInt(5), decimal.RequireFromString(tc.actual), decimal.Zero)
			require.NoError(t, err)
			assertHoldWallet(t, tx, uid, tc.balance, "2", tc.paid, "2")
			assertHoldParts(t, tx, ref, tc.state, tc.captured, "0", tc.captured, "0", tc.released, "0", tc.released, "0")
		})
	}
}

func TestWalletHoldPostgresLegacyNoRowsClearsEvent(t *testing.T) {
	ctx := t.Context()
	tx := testTx(t)
	uid := walletHoldTestUser(t, tx, "7")
	_, _, err := settlePersonalWalletWithComponentsTx(ctx, tx, uid, bgmWalletHold("old"), decimal.NewFromInt(1), decimal.Zero, decimal.Zero)
	require.ErrorIs(t, err, sql.ErrNoRows)
	var kind string
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT current_setting('sub2api.wallet_event_kind', true)`).Scan(&kind))
	require.Empty(t, kind)
	walletHoldExec(t, tx, `UPDATE users SET balance=balance-1 WHERE id=$1`, uid)
	var events int
	require.NoError(t, tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM wallet_principal_events WHERE user_id=$1`, uid).Scan(&events))
	require.Zero(t, events)
}

func TestWalletHoldPostgresStatementMarker(t *testing.T) {
	tx := testTx(t)
	uid := walletHoldTestUser(t, tx, "7")
	walletHoldExec(t, tx, `UPDATE users SET balance=balance, frozen_balance=frozen_balance,
		wallet_available_paid=wallet_available_paid, wallet_frozen_paid=wallet_frozen_paid,
		wallet_component_version=wallet_component_version WHERE id=$1`, uid)
	var version int64
	require.NoError(t, tx.QueryRowContext(t.Context(), `SELECT wallet_component_version FROM users WHERE id=$1`, uid).Scan(&version))
	require.Zero(t, version)
	walletHoldExec(t, tx, `UPDATE users SET wallet_component_version=wallet_component_version+50 WHERE id=$1`, uid)
	walletHoldExec(t, tx, `UPDATE users SET balance=balance-2,wallet_component_version=wallet_component_version+1 WHERE id=$1`, uid)
	assertHoldWallet(t, tx, uid, "18", "0", "7", "0")
	walletHoldExec(t, tx, `UPDATE users SET balance=balance-2 WHERE id=$1`, uid)
	assertHoldWallet(t, tx, uid, "16", "0", "5", "0")
	require.NoError(t, tx.QueryRowContext(t.Context(), `SELECT wallet_component_version FROM users WHERE id=$1`, uid).Scan(&version))
	require.Equal(t, int64(3), version)
	_, err := tx.ExecContext(t.Context(), `UPDATE users SET balance=1,wallet_component_version=wallet_component_version+1 WHERE id=$1`, uid)
	require.ErrorContains(t, err, "wallet paid component invariant")
}

func TestWalletHoldPostgresRejectsInvalidComponents(t *testing.T) {
	ctx := t.Context()
	tx := testTx(t)
	uid := walletHoldTestUser(t, tx, "3")
	walletHoldExec(t, tx, `UPDATE wallet_hold_component_rollout SET enabled=TRUE`)
	_, _, err := holdPersonalWalletWithComponentsTx(ctx, tx, uid, bgmWalletHold(uuid.NewString()), decimal.NewFromInt(5), decimal.NewFromInt(1))
	require.NoError(t, err)
	for _, invalid := range []string{
		"paid_amount=4",
		"paid_amount=6, unpaid_amount=-1",
		"captured_bonus=1",
		"settled_at=NOW()",
		"state='released', released_total=5, released_paid=3, released_unpaid=2, released_bonus=1",
		"state='captured', settled_at=NOW(), captured_total=5, captured_paid=3, captured_unpaid=2",
		"state='captured', settled_at=NOW(), captured_total=5, captured_paid=2, captured_unpaid=3, captured_bonus=1",
	} {
		walletHoldExec(t, tx, "SAVEPOINT invalid_component")
		_, err = tx.ExecContext(ctx, "UPDATE wallet_hold_components SET "+invalid+" WHERE user_id=$1", uid)
		var constraint interface{ SQLState() string }
		require.ErrorAs(t, err, &constraint, invalid)
		require.Equal(t, "23514", constraint.SQLState(), invalid)
		walletHoldExec(t, tx, "ROLLBACK TO SAVEPOINT invalid_component")
	}
}

func TestWalletHoldPostgresTeamProtectsRefund(t *testing.T) {
	t.Cleanup(service.SetCLITeamInflightReadersForTest(mockRepoBudgetInflight{}, mockRepoWalletInflight{}))
	owner, _ := teamFixtureUser(t, integrationDB, "user", 0)
	_, team, uid := createTeamWorkspaceFixture(t, integrationDB, owner)
	ctx := t.Context()
	tx := testTx(t)
	walletHoldExec(t, tx, `UPDATE users SET balance=20,wallet_available_paid=7 WHERE id=$1`, uid)
	walletHoldRefund(t, tx, uid)
	for _, capture := range []bool{false, true} {
		id := uuid.NewString()
		ref := "bgm:" + id
		_, _, err := cliTeamReserveHoldTx(ctx, tx, team, uid, owner, ref, 5, "")
		require.NoError(t, err)
		assertHoldWallet(t, tx, uid, "20", "7", "7", "2")
		if capture {
			_, _, err = cliTeamCaptureHoldTx(ctx, tx, team, uid, owner, ref, 5, 3, "cli_bgm", id)
			require.NoError(t, err)
			assertHoldWallet(t, tx, uid, "17", "2", "4", "2")
		} else {
			_, _, err = cliTeamReleaseHoldTx(ctx, tx, team, uid, owner, ref, 5)
			require.NoError(t, err)
			assertHoldWallet(t, tx, uid, "20", "2", "7", "2")
		}
	}
	walletHoldExec(t, tx, `UPDATE users SET frozen_balance=frozen_balance+3 WHERE id=$1`, uid)
	w, err := lockFrozenWalletTx(ctx, tx, uid)
	require.NoError(t, err)
	require.True(t, w.team)
	orphan, err := computeOrphanFrozenInTx(ctx, tx, uid, w)
	require.NoError(t, err)
	require.Equal(t, "3", orphan.String())
	_, _, err = releaseOrphanWalletTx(ctx, tx, uid, w, orphan)
	require.NoError(t, err)
	assertHoldWallet(t, tx, uid, "17", "2", "4", "2")
}

func TestWalletHoldPostgresOrphanProtectsRefundAndTrackedPaid(t *testing.T) {
	ctx := t.Context()
	tx := testTx(t)
	walletHoldExec(t, tx, `UPDATE wallet_hold_component_rollout SET enabled=TRUE`)
	uid := walletHoldTestUser(t, tx, "7")
	walletHoldRefund(t, tx, uid)
	id := uuid.NewString()
	walletHoldExec(t, tx, `INSERT INTO canvas_bgm_jobs(asset_id,user_id,request_id,request_hash,group_id,hold_amount,currency,state,deadline_at)
		VALUES($1,$2,'job','hash',1,3,'CNY','submitting',NOW())`, id, uid)
	_, _, err := holdPersonalWalletWithComponentsTx(ctx, tx, uid, bgmWalletHold(id), decimal.NewFromInt(3), decimal.Zero)
	require.NoError(t, err)
	// Four residual credits, one of them historically attributed as paid.
	walletHoldExec(t, tx, `UPDATE users SET frozen_balance=frozen_balance+4,wallet_frozen_paid=wallet_frozen_paid+1 WHERE id=$1`, uid)
	w, err := lockFrozenWalletTx(ctx, tx, uid)
	require.NoError(t, err)
	orphan, err := computeOrphanFrozenInTx(ctx, tx, uid, w)
	require.NoError(t, err)
	require.Equal(t, "3", orphan.String())
	_, _, err = releaseOrphanWalletTx(ctx, tx, uid, w, orphan)
	require.NoError(t, err)
	assertHoldWallet(t, tx, uid, "20", "6", "4", "5")
}

func TestWalletHoldPostgresBatchBonusSnapshot(t *testing.T) {
	for _, tc := range []struct {
		hold, actual                           float64
		captured, released, bonus, bonusRefund string
	}{
		{5, 4, "1", "1", "3", "0"}, {2, 1, "0", "0", "1", "1"},
	} {
		tx := testTx(t)
		ctx := t.Context()
		uid := walletHoldTestUser(t, tx, "1")
		walletHoldExec(t, tx, `UPDATE wallet_hold_component_rollout SET enabled=TRUE`)
		walletHoldExec(t, tx, `INSERT INTO bonus_balance_buckets(user_id,bucket_key,granted_amount,remaining_amount,expires_at) VALUES($1,'hold',3,3,NOW()+interval '1 day')`, uid)
		walletHoldExec(t, tx, `UPDATE users SET bonus_balance=3 WHERE id=$1`, uid)
		cmd := &service.BatchImageBalanceHoldCommand{BatchID: uuid.NewString(), UserID: uid, APIKeyID: service.ImageStudioWalletOwnerSlot, HoldAmount: tc.hold, ActualAmount: tc.actual}
		_, err := reserveUsageBillingBatchImageBalance(ctx, tx, cmd)
		require.NoError(t, err)
		_, err = captureBatchImageWallet(ctx, tx, cmd)
		require.NoError(t, err)
		assertHoldParts(t, tx, batchImageWalletHold(cmd.BatchID), "captured", tc.captured, tc.captured, "0", tc.bonus, tc.released, "0", tc.released, tc.bonusRefund)
		require.NoError(t, tx.Rollback())
	}
}
