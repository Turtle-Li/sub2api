package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestApplyUsageBillingBatchBalance_DefensivelyDebitsTeamPrincipalNotMember(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	teamID := int64(7)
	principalUID := int64(900)
	memberUID := int64(42)

	mock.ExpectBegin()
	// 1. lockCLITeamTx locks teams row first, then reads team_members in a fresh post-lock statement.
	mock.ExpectQuery(`SELECT\s+t\.principal_user_id.*FROM teams t.*FOR NO KEY UPDATE OF t`).
		WithArgs(teamID, false).
		WillReturnRows(sqlmock.NewRows([]string{
			"principal_user_id", "status", "billing_mode", "overage_policy",
			"tz", "daily_budget_cap", "monthly_budget_cap", "allowed_models",
		}).AddRow(
			principalUID, "active", "balance", "block",
			"Asia/Shanghai", "100", "1000", []byte("[]"),
		))
	mock.ExpectQuery(`SELECT status, COALESCE\(wallet_enabled, TRUE\), daily_budget_cap::text, monthly_budget_cap::text, COALESCE\(allowed_models`).
		WithArgs(teamID, memberUID).
		WillReturnRows(sqlmock.NewRows([]string{"status", "wallet_enabled", "m_daily", "m_monthly", "m_allowed"}).
			AddRow("active", true, nil, nil, []byte("[]")))
	// 2. cliTeamAvailableBalanceWithStatusTx: principal balance & reserved_wallet
	mock.ExpectQuery(`SELECT COALESCE\(u\.balance, 0\), COALESCE\(u\.frozen_balance, 0\), COALESCE\(u\.bonus_balance, 0\)`).
		WithArgs(principalUID, false).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance", "bonus_balance"}).
			AddRow("50.00", "0", "0"))
	mock.ExpectQuery(`SELECT COALESCE\(SUM\(reserved_wallet\), 0\)\s+FROM team_subscription_funding_holds`).
		WithArgs(teamID).
		WillReturnRows(sqlmock.NewRows([]string{"reserved"}).AddRow("0"))
	// 3. UPDATE principal user balance (NOT memberUID 42!)
	mock.ExpectQuery(`UPDATE users\s+SET balance = balance - \$2`).
		WithArgs(principalUID, sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"balance"}).AddRow("49.75"))
	// 4. 4 budget counter upserts (member daily/monthly + team daily/monthly)
	for i := 0; i < 4; i++ {
		mock.ExpectExec(`INSERT INTO team_budget_counters`).
			WillReturnResult(sqlmock.NewResult(0, 1))
	}
	// 5. team_wallet_ledger audit entry
	mock.ExpectExec(`INSERT INTO team_wallet_ledger`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO team_usage_attributions`).
		WithArgs(teamID, "cli_gateway:req-cli-team-1", 0, memberUID, nil, "", "tts-1", "per_request", 0, 0, 0, 0, 0, "0.25").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	tx, err := db.Begin()
	require.NoError(t, err)

	cmds := []*service.UsageBillingCommand{
		{
			RequestID:            "req-cli-team-1",
			APIKeyID:             0,
			UserID:               memberUID,
			BalanceCost:          0.25,
			Model:                "tts-1",
			CLITeamID:            &teamID,
			CLITeamBillingUserID: principalUID,
		},
	}
	applied := []bool{true}
	outcomes := []service.UsageBillingBatchOutcome{
		{Result: &service.UsageBillingApplyResult{Applied: true}},
	}

	err = applyUsageBillingBatchBalance(context.Background(), tx, memberUID, cmds, applied, outcomes)
	require.NoError(t, err)
	require.NotNil(t, outcomes[0].Result.NewBalance)
	require.InDelta(t, 49.75, *outcomes[0].Result.NewBalance, 1e-8)
	require.False(t, outcomes[0].Result.BalanceOverdrafted)
	require.NoError(t, tx.Commit())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestReadTeamBudgetCounters_IncludesActiveCLITeamBudgetHolds(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &apiKeyRepository{sql: db}
	dims := []service.TeamBudgetDimension{
		{Scope: "team", ID: 7, Period: "daily", Key: "2026-12-17", Cap: 10},
		{Scope: "member", ID: 42, Period: "monthly", Key: "2026-12", Cap: 50},
	}

	mock.ExpectQuery(`FROM cli_team_budget_holds h\s+WHERE h\.team_id = \$1 AND h\.status = 'held'`).
		WithArgs(int64(7), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"spent", "generation"}).
			AddRow("8.50000000", int64(3)).
			AddRow("12.25000000", int64(5)))

	counters, err := repo.ReadTeamBudgetCounters(context.Background(), 7, dims)
	require.NoError(t, err)
	require.Len(t, counters, 2)
	require.Equal(t, "8.50000000", counters[0].ExactSpent)
	require.InDelta(t, 8.5, counters[0].Spent, 1e-8)
	require.Equal(t, int64(3), counters[0].Generation)
	require.Equal(t, "12.25000000", counters[1].ExactSpent)
	require.InDelta(t, 12.25, counters[1].Spent, 1e-8)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCLITeamReleaseHoldTx_IsIdempotentWhenAlreadyReleased(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT h\.status, h\.team_id, t\.principal_user_id, h\.member_user_id, h\.daily_key, h\.monthly_key, h\.held_amount\s+FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id\s+WHERE h\.hold_ref = \$1\s+FOR UPDATE OF h`).
		WithArgs("video:cc_video_jobs:job-1").
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}).
			AddRow("released", int64(7), int64(900), int64(42), "2026-12-17", "2026-12", "3.5"))
	// Must NOT run UPDATE users when already released; only returns current snapshot.
	mock.ExpectQuery(`SELECT COALESCE\(balance, 0\), COALESCE\(frozen_balance, 0\) FROM users WHERE id = \$1`).
		WithArgs(int64(900)).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance"}).AddRow(100.0, 0.0))
	mock.ExpectCommit()

	tx, err := db.Begin()
	require.NoError(t, err)
	bal, frozen, err := cliTeamReleaseHoldTx(context.Background(), tx, 7, 900, 42, "video:cc_video_jobs:job-1", 3.5)
	require.NoError(t, err)
	require.InDelta(t, 100.0, bal, 1e-8)
	require.InDelta(t, 0.0, frozen, 1e-8)
	require.NoError(t, tx.Commit())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCLITeamReleaseHoldTx_RejectsWrongPrincipalOrMissingSyncHold(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// 1. Mismatched principal_user_id MUST fail without touching users.
	mock.ExpectBegin()
	mock.ExpectQuery(`FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs("tts:op-1").
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}).
			AddRow("held", int64(7), int64(900), int64(42), "2026-12-17", "2026-12", "1.0"))
	mock.ExpectRollback()

	tx, err := db.Begin()
	require.NoError(t, err)
	_, _, err = cliTeamReleaseHoldTx(context.Background(), tx, 7, 999 /* wrong principal */, 42, "tts:op-1", 1.0)
	require.Error(t, err)
	require.NoError(t, tx.Rollback())

	// 2. Missing hold row for new sync hold type ("tts:" / "voice:") with positive amount MUST fail closed (P2-R01).
	mock.ExpectBegin()
	mock.ExpectQuery(`FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs("tts:op-missing").
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}))
	mock.ExpectRollback()

	tx2, err := db.Begin()
	require.NoError(t, err)
	_, _, err = cliTeamReleaseHoldTx(context.Background(), tx2, 7, 900, 42, "tts:op-missing", 1.0)
	require.Error(t, err)
	require.NoError(t, tx2.Rollback())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestApplyUsageBillingBatchBalance_CapturesPreReservedCLITeamHold(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	teamID := int64(7)
	principalUID := int64(900)
	memberUID := int64(42)
	holdRef := "tts:op-sync-1"

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT h\.status, h\.team_id, t\.principal_user_id, h\.member_user_id, h\.daily_key, h\.monthly_key, h\.held_amount\s+FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs(holdRef).
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}).
			AddRow("held", teamID, principalUID, memberUID, "2026-12-17", "2026-12", "0.50"))
	mock.ExpectQuery(`UPDATE users\s+SET balance = balance - \$2,\s+frozen_balance = COALESCE\(frozen_balance, 0\) - \$1`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), principalUID).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance"}).AddRow("99.60", "0.00"))
	mock.ExpectExec(`UPDATE cli_team_budget_holds\s+SET status = 'settled'`).
		WithArgs(holdRef, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	for i := 0; i < 4; i++ {
		mock.ExpectExec(`INSERT INTO team_budget_counters`).
			WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectExec(`INSERT INTO team_wallet_ledger`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO team_usage_attributions`).
		WithArgs(teamID, "cli_gateway:req-tts-hold-1", 0, memberUID, nil, "", "qwen3-tts", "per_request", 0, 0, 0, 0, 0, "0.4").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	tx, err := db.Begin()
	require.NoError(t, err)

	cmds := []*service.UsageBillingCommand{
		{
			RequestID:            "req-tts-hold-1",
			APIKeyID:             0,
			UserID:               memberUID,
			BalanceCost:          0.40,
			Model:                "qwen3-tts",
			CLITeamID:            &teamID,
			CLITeamBillingUserID: principalUID,
			CLITeamHoldRef:       holdRef,
			CLITeamHoldAmount:    0.50,
		},
	}
	applied := []bool{true}
	outcomes := []service.UsageBillingBatchOutcome{
		{Result: &service.UsageBillingApplyResult{Applied: true}},
	}

	err = applyUsageBillingBatchBalance(context.Background(), tx, memberUID, cmds, applied, outcomes)
	require.NoError(t, err)
	require.NotNil(t, outcomes[0].Result.NewBalance)
	require.InDelta(t, 99.60, *outcomes[0].Result.NewBalance, 1e-8)
	require.NoError(t, tx.Commit())
	require.NoError(t, mock.ExpectationsWereMet())
}

type mockRepoBudgetInflight struct {
	vals []decimal.Decimal
}

func (m mockRepoBudgetInflight) ReadTeamBudgetInflight(_ context.Context, _ int64, _ []service.TeamBudgetDimension) ([]decimal.Decimal, error) {
	return m.vals, nil
}

type mockRepoWalletInflight struct {
	val decimal.Decimal
}

func (m mockRepoWalletInflight) ReadInflightBalance(context.Context, int64) (decimal.Decimal, error) {
	return m.val, nil
}

func TestValidateAndStampTeamBalanceAdmission_BlocksCrossStoreWalletAndBudgetRace(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &apiKeyRepository{sql: db}
	key := &service.APIKey{
		ID:     501,
		UserID: 900,
		Team: &service.APIKeyTeamSnapshot{
			TeamID:      7,
			BillingMode: service.TeamBillingBalance,
		},
	}
	now := time.Now().UTC()

	// Scenario 1 (P1-R02): No budget caps configured; team balance=100, CLI already froze 80,
	// balance API key wrote 80 into Redis wallet inflight -> balance(100)-frozen(80)-redis(80) = -60 < 0 -> REJECTED!
	restore1 := service.SetCLITeamInflightReadersForTest(
		mockRepoBudgetInflight{},
		mockRepoWalletInflight{val: decimal.NewFromInt(80)},
	)
	defer restore1()

	mock.ExpectBegin()
	mock.ExpectQuery(`WITH eligible AS MATERIALIZED`).
		WithArgs(int64(7), int64(501), int64(900)).
		WillReturnRows(sqlmock.NewRows([]string{"clock_timestamp"}).AddRow(now))
	mock.ExpectQuery(`SELECT COALESCE\(u\.balance, 0\), COALESCE\(u\.frozen_balance, 0\), COALESCE\(u\.bonus_balance, 0\)`).
		WithArgs(int64(900)).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance", "bonus_balance"}).AddRow("100.00", "80.00", "0"))
	mock.ExpectQuery(`SELECT COALESCE\(SUM\(reserved_wallet\), 0\)`).
		WithArgs(int64(7), now).
		WillReturnRows(sqlmock.NewRows([]string{"reserved"}).AddRow("0"))
	mock.ExpectRollback()

	_, err = repo.ValidateAndStampTeamBalanceAdmission(context.Background(), key, 80, nil)
	require.ErrorIs(t, err, service.ErrTeamInsufficientBalance)

	// Scenario 2 (P1-R01): Team daily cap=100, PG spent(60)+CLI held(30)=90, balance API key
	// already wrote 30 into Redis budget inflight -> 90+30=120 > 100 -> REJECTED under team lock!
	restore2 := service.SetCLITeamInflightReadersForTest(
		mockRepoBudgetInflight{vals: []decimal.Decimal{decimal.NewFromInt(30)}},
		mockRepoWalletInflight{val: decimal.NewFromInt(30)},
	)
	defer restore2()

	dims := []service.TeamBudgetDimension{
		{Scope: "team", ID: 7, Period: "daily", Key: "2026-12-17", Cap: 100},
	}
	mock.ExpectBegin()
	mock.ExpectQuery(`WITH eligible AS MATERIALIZED`).
		WithArgs(int64(7), int64(501), int64(900)).
		WillReturnRows(sqlmock.NewRows([]string{"clock_timestamp"}).AddRow(now))
	mock.ExpectQuery(`SELECT COALESCE\(u\.balance, 0\), COALESCE\(u\.frozen_balance, 0\), COALESCE\(u\.bonus_balance, 0\)`).
		WithArgs(int64(900)).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance", "bonus_balance"}).AddRow("500.00", "30.00", "0"))
	mock.ExpectQuery(`SELECT COALESCE\(SUM\(reserved_wallet\), 0\)`).
		WithArgs(int64(7), now).
		WillReturnRows(sqlmock.NewRows([]string{"reserved"}).AddRow("0"))
	mock.ExpectQuery(`WITH requested AS`).
		WithArgs(int64(7), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"caps"}).AddRow([]byte(`["100.00000000"]`)))
	mock.ExpectQuery(`FROM team_budget_counters`).
		WithArgs(int64(7), "team", int64(7), "daily", "2026-12-17", now, sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"pg_pending"}).AddRow("90.00000000"))
	mock.ExpectRollback()

	_, err = repo.ValidateAndStampTeamBalanceAdmission(context.Background(), key, 30, dims)
	require.Error(t, err)
	require.Equal(t, "TEAM_DAILY_BUDGET_EXCEEDED", service.TeamBillingReason(err))

	// Scenario 3 (P1-01): Stale auth snapshot had Cap=0 (unbounded, so no Redis budget lease was registered),
	// while PG now enforces a new daily cap=100 -> MUST fail closed with ErrTeamBillingUnavailable!
	staleDims := []service.TeamBudgetDimension{
		{Scope: "team", ID: 7, Period: "daily", Key: "2026-12-17", Cap: 0},
	}
	mock.ExpectBegin()
	mock.ExpectQuery(`WITH eligible AS MATERIALIZED`).
		WithArgs(int64(7), int64(501), int64(900)).
		WillReturnRows(sqlmock.NewRows([]string{"clock_timestamp"}).AddRow(now))
	mock.ExpectQuery(`SELECT COALESCE\(u\.balance, 0\), COALESCE\(u\.frozen_balance, 0\), COALESCE\(u\.bonus_balance, 0\)`).
		WithArgs(int64(900)).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance", "bonus_balance"}).AddRow("500.00", "0", "0"))
	mock.ExpectQuery(`SELECT COALESCE\(SUM\(reserved_wallet\), 0\)`).
		WithArgs(int64(7), now).
		WillReturnRows(sqlmock.NewRows([]string{"reserved"}).AddRow("0"))
	mock.ExpectQuery(`WITH requested AS`).
		WithArgs(int64(7), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"caps"}).AddRow([]byte(`["100.00000000"]`)))
	mock.ExpectRollback()

	_, err = repo.ValidateAndStampTeamBalanceAdmission(context.Background(), key, 30, staleDims)
	require.ErrorIs(t, err, service.ErrTeamBillingUnavailable)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCLITeamHoldStateConflictsAndAmountMismatch(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// 1. Capture on an already 'released' hold MUST fail with ErrFrozenHoldConflict (P1-03).
	mock.ExpectBegin()
	mock.ExpectQuery(`FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs("voice:op-conflict-1").
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}).
			AddRow("released", int64(7), int64(900), int64(42), "2026-12-17", "2026-12", "1.50"))
	mock.ExpectRollback()
	tx1, err := db.Begin()
	require.NoError(t, err)
	_, _, err = cliTeamCaptureHoldTx(context.Background(), tx1, 7, 900, 42, "voice:op-conflict-1", 1.50, 1.50, "cli_gateway", "op-conflict-1")
	require.ErrorIs(t, err, service.ErrFrozenHoldConflict)
	require.NoError(t, tx1.Rollback())

	// 2. Release on an already 'settled' hold MUST fail with ErrFrozenHoldConflict (P1-03).
	mock.ExpectBegin()
	mock.ExpectQuery(`FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs("voice:op-conflict-2").
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}).
			AddRow("settled", int64(7), int64(900), int64(42), "2026-12-17", "2026-12", "1.50"))
	mock.ExpectRollback()
	tx2, err := db.Begin()
	require.NoError(t, err)
	_, _, err = cliTeamReleaseHoldTx(context.Background(), tx2, 7, 900, 42, "voice:op-conflict-2", 1.50)
	require.ErrorIs(t, err, service.ErrFrozenHoldConflict)
	require.NoError(t, tx2.Rollback())

	// 3. Mismatched caller amount vs persisted hold amount MUST fail (P2 hold amount strict check).
	mock.ExpectBegin()
	mock.ExpectQuery(`FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs("tts:op-mismatch").
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}).
			AddRow("held", int64(7), int64(900), int64(42), "2026-12-17", "2026-12", "3.50"))
	mock.ExpectRollback()
	tx3, err := db.Begin()
	require.NoError(t, err)
	_, _, err = cliTeamReleaseHoldTx(context.Background(), tx3, 7, 900, 42, "tts:op-mismatch", 1.00)
	require.Error(t, err)
	require.Contains(t, err.Error(), "mismatch")
	require.NoError(t, tx3.Rollback())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRedisInflightScripts_WalletAndBudgetReadRealLua(t *testing.T) {
	_, cache, _ := newInflightTestEnv(t, true, 60)
	ctx := context.Background()

	// 1. Real Redis Lua: ReserveInflightBalance + ReadInflightBalance + service.ReadCLITeamRedisWalletInflight
	ok, _, err := cache.ReserveInflightBalance(ctx, 900, "req-1", 35.25, 100, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	ok, _, err = cache.ReserveInflightBalance(ctx, 900, "req-2", 14.75, 100, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)

	gotWallet, err := service.ReadCLITeamRedisWalletInflight(ctx, 900)
	require.NoError(t, err)
	require.Equal(t, "50.00000000", gotWallet.StringFixed(8))

	require.NoError(t, cache.ReleaseInflightBalance(ctx, 900, "req-1"))
	gotWallet, err = service.ReadCLITeamRedisWalletInflight(ctx, 900)
	require.NoError(t, err)
	require.Equal(t, "14.75000000", gotWallet.StringFixed(8))

	// 2. Real Redis Lua: AdmitTeamBudget + ReadTeamBudgetInflight + service.ReadCLITeamRedisInflightBudgets
	dims := []service.TeamBudgetDimension{
		{Scope: "team", ID: 7, Period: "daily", Key: "2026-12-17", Cap: 100},
		{Scope: "team", ID: 7, Period: "monthly", Key: "2026-12", Cap: 1000},
		{Scope: "member", ID: 42, Period: "daily", Key: "2026-12-17", Cap: 50},
		{Scope: "member", ID: 42, Period: "monthly", Key: "2026-12", Cap: 500},
	}
	counters := []service.TeamBudgetCounter{
		{ExactSpent: "10.00000000", Spent: 10, Generation: 1},
		{ExactSpent: "10.00000000", Spent: 10, Generation: 1},
		{ExactSpent: "5.00000000", Spent: 5, Generation: 1},
		{ExactSpent: "5.00000000", Spent: 5, Generation: 1},
	}
	blocked, err := cache.AdmitTeamBudget(ctx, 7, dims, counters, "tok-1", 22.5)
	require.NoError(t, err)
	require.Equal(t, 0, blocked)

	gotBudgets, err := service.ReadCLITeamRedisInflightBudgets(ctx, 7, 42, "2026-12-17", "2026-12")
	require.NoError(t, err)
	require.Equal(t, "22.50000000", gotBudgets.TeamDaily.StringFixed(8))
	require.Equal(t, "22.50000000", gotBudgets.TeamMonthly.StringFixed(8))
	require.Equal(t, "22.50000000", gotBudgets.MemberDaily.StringFixed(8))
	require.Equal(t, "22.50000000", gotBudgets.MemberMonthly.StringFixed(8))

	require.NoError(t, cache.ReleaseTeamBudget(ctx, 7, dims, counters, "tok-1", 22.5))
	gotBudgets, err = service.ReadCLITeamRedisInflightBudgets(ctx, 7, 42, "2026-12-17", "2026-12")
	require.NoError(t, err)
	require.True(t, gotBudgets.TeamDaily.IsZero())
}
