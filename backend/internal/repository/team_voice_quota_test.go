package repository

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestTeamWorkspaceRepository_ReviewTeamVoiceQuotaRequestEnforcesTeamCapacity(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewTeamWorkspaceRepository(db, nil, nil)

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status.*FOR NO KEY UPDATE OF t`).
		WithArgs(int64(7), int64(10), false).
		WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
			AddRow(int64(900), int64(10), "active", "owner", true))
	mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status`).
		WithArgs(int64(7), int64(10), false).
		WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
			AddRow(int64(900), int64(10), "active", "owner", true))
	mock.ExpectQuery(`SELECT requester_user_id, requested_count, status\s+FROM team_voice_quota_requests`).
		WithArgs(int64(55), int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"requester_user_id", "requested_count", "status"}).
			AddRow(int64(42), 2, "pending"))
	mock.ExpectQuery(`SELECT EXISTS`).
		WithArgs(int64(7), int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	// Team has default base cap = 3 even when principal is Lv.0 (effective = max(3, 0) = 3).
	mock.ExpectQuery(`SELECT\s+COALESCE\(ums\.level, 0\),\s+COALESCE\(t\.max_custom_voices, \$3\),\s+COALESCE\(mt\.max_custom_voices, COALESCE\(ums\.level, 0\)\)\s+FROM teams t`).
		WithArgs(int64(7), int64(900), service.DefaultTeamMaxCustomVoices).
		WillReturnRows(sqlmock.NewRows([]string{"level", "base_max", "tier_max"}).AddRow(0, 3, 0))
	// Already 2 used + 0 reserved -> approving 2 would exceed cap 3!
	mock.ExpectQuery(`FROM user_custom_voices\s+WHERE team_id = \$1`).
		WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"used", "pending_upstream"}).AddRow(2, 0))
	mock.ExpectQuery(`FROM team_voice_quota_requests\s+WHERE team_id = \$1`).
		WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"reserved", "pending"}).AddRow(0, 1))
	mock.ExpectRollback()

	_, err = repo.ReviewTeamVoiceQuotaRequest(context.Background(), 7, 10, 55, service.TeamVoiceQuotaRequestReview{
		Action: "approve",
	})
	require.ErrorIs(t, err, service.ErrTeamVoiceQuotaExhausted)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestTeamWorkspaceRepository_ReviewAdminTeamVoiceCapacityRequestApprovesAndRaisesCap(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewTeamWorkspaceRepository(db, nil, nil)
	now := time.Now().UTC()

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT team_id FROM team_voice_capacity_requests WHERE id = \$1`).
		WithArgs(int64(91)).
		WillReturnRows(sqlmock.NewRows([]string{"team_id"}).AddRow(int64(7)))
	// Canonical lock order: readTeamAccess locks teams row first
	mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status.*FOR NO KEY UPDATE OF t`).
		WithArgs(int64(7), int64(1), true).
		WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
			AddRow(int64(900), int64(10), "active", "site_admin", true))
	mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status`).
		WithArgs(int64(7), int64(1), true).
		WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
			AddRow(int64(900), int64(10), "active", "site_admin", true))
	// Then lock capacity request row
	mock.ExpectQuery(`SELECT requested_limit, status\s+FROM team_voice_capacity_requests\s+WHERE id = \$1 AND team_id = \$2\s+FOR UPDATE`).
		WithArgs(int64(91), int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"requested_limit", "status"}).AddRow(12, "pending"))
	// Raise team base cap
	mock.ExpectExec(`UPDATE teams\s+SET max_custom_voices = GREATEST\(max_custom_voices, \$2\), updated_at = NOW\(\)\s+WHERE id = \$1`).
		WithArgs(int64(7), 10).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE team_voice_capacity_requests\s+SET status = 'approved', approved_limit = \$2, review_note = \$3,\s+reviewed_by = \$4`).
		WithArgs(int64(91), 10, "已核实业务规模，先批复 10 个", int64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO team_audit_logs`).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectQuery(`SELECT\s+r\.id, r\.team_id, COALESCE\(t\.name, ''\), r\.requester_user_id`).
		WithArgs(int64(91)).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "team_id", "team_name", "requester_user_id", "requester_name", "requester_email",
			"current_limit", "requested_limit", "approved_limit", "reason", "status",
			"review_note", "reviewed_by", "reviewer_name", "reviewed_at", "created_at", "updated_at",
		}).AddRow(
			int64(91), int64(7), "Demo Team", int64(10), "owner", "owner@example.com",
			3, 12, 10, "品牌批量配音需要更多音色", "approved",
			"已核实业务规模，先批复 10 个", int64(1), "admin", now, now, now,
		))
	mock.ExpectCommit()

	approved := 10
	out, err := repo.ReviewAdminTeamVoiceCapacityRequest(context.Background(), 1, 91, service.TeamVoiceCapacityRequestReview{
		Action:        "approve",
		ApprovedLimit: &approved,
		ReviewNote:    "已核实业务规模，先批复 10 个",
	})
	require.NoError(t, err)
	require.NotNil(t, out)
	require.Equal(t, "approved", out.Status)
	require.NotNil(t, out.ApprovedLimit)
	require.Equal(t, 10, *out.ApprovedLimit)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCLIOAuthRepository_TransitionVoiceFailedRefundsTeamVoiceGrant(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &cliOAuthRepository{db: db}

	mock.ExpectBegin()
	// 1. Peek team/grant/cost
	mock.ExpectQuery(`SELECT user_id, COALESCE\(created_by_user_id, user_id\), team_id, team_voice_grant_id, COALESCE\(enrollment_cost, 0\)`).
		WithArgs(int64(42), "op-voice-1", "pending").
		WillReturnRows(sqlmock.NewRows([]string{"user_id", "actor_id", "team_id", "team_voice_grant_id", "enrollment_cost"}).
			AddRow(int64(900), int64(42), int64(7), int64(88), 1.5))
	// 2. Lock teams row BEFORE mutating voice/grant rows
	mock.ExpectQuery(`SELECT status, deleted_at FROM teams WHERE id = \$1 FOR NO KEY UPDATE`).
		WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"status", "deleted_at"}).AddRow("active", nil))
	// 3. Transition user_custom_voices to failed
	mock.ExpectExec(`UPDATE user_custom_voices\s+SET status=\$4`).
		WithArgs(int64(42), "op-voice-1", "pending", "failed", "", true).
		WillReturnResult(sqlmock.NewResult(0, 1))
	// 4. Release pre-reserved team hold ("voice:op-voice-1") with full ownership validation
	mock.ExpectQuery(`SELECT h\.status, h\.team_id, t\.principal_user_id, h\.member_user_id, h\.daily_key, h\.monthly_key, h\.held_amount\s+FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id\s+WHERE h\.hold_ref = \$1\s+FOR UPDATE OF h`).
		WithArgs("voice:op-voice-1").
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}).
			AddRow("held", int64(7), int64(900), int64(42), "2026-12-17", "2026-12", "1.50"))
	mock.ExpectQuery(`UPDATE users\s+SET frozen_balance = COALESCE\(frozen_balance, 0\) - \$1`).
		WithArgs(sqlmock.AnyArg(), int64(900)).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance"}).AddRow(100.0, 0.0))
	mock.ExpectExec(`UPDATE cli_team_budget_holds\s+SET status = 'released'`).
		WithArgs("voice:op-voice-1").
		WillReturnResult(sqlmock.NewResult(0, 1))
	for i := 0; i < 4; i++ {
		mock.ExpectExec(`INSERT INTO team_budget_counters`).
			WillReturnResult(sqlmock.NewResult(0, 1))
	}
	// 5. Inspect grant (not revoked) + active member -> return 1 slot to approved
	mock.ExpectQuery(`SELECT requester_user_id, status, approved_count, consumed_count, revoked_at\s+FROM team_voice_quota_requests`).
		WithArgs(int64(88)).
		WillReturnRows(sqlmock.NewRows([]string{"requester_user_id", "status", "approved_count", "consumed_count", "revoked_at"}).
			AddRow(int64(42), "consumed", 1, 1, nil))
	mock.ExpectQuery(`SELECT EXISTS`).
		WithArgs(int64(7), int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectExec(`UPDATE team_voice_quota_requests\s+SET consumed_count = \$2, status = 'approved'`).
		WithArgs(int64(88), 0).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	err = repo.TransitionVoice(context.Background(), 42, "op-voice-1", "pending", "failed", "")
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCLIOAuthRepository_TransitionVoiceFailedDoesNotReviveRevokedGrant(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &cliOAuthRepository{db: db}
	revokedAt := time.Now().Add(-time.Minute)

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT user_id, COALESCE\(created_by_user_id, user_id\), team_id, team_voice_grant_id, COALESCE\(enrollment_cost, 0\)`).
		WithArgs(int64(42), "op-voice-revoked", "pending").
		WillReturnRows(sqlmock.NewRows([]string{"user_id", "actor_id", "team_id", "team_voice_grant_id", "enrollment_cost"}).
			AddRow(int64(900), int64(42), int64(7), int64(89), 0.0))
	mock.ExpectQuery(`SELECT status, deleted_at FROM teams WHERE id = \$1 FOR NO KEY UPDATE`).
		WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"status", "deleted_at"}).AddRow("active", nil))
	mock.ExpectExec(`UPDATE user_custom_voices\s+SET status=\$4`).
		WithArgs(int64(42), "op-voice-revoked", "pending", "failed", "", true).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT h\.status, h\.team_id, t\.principal_user_id, h\.member_user_id, h\.daily_key, h\.monthly_key, h\.held_amount\s+FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id`).
		WithArgs("voice:op-voice-revoked").
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}))
	mock.ExpectQuery(`SELECT COALESCE\(balance, 0\), COALESCE\(frozen_balance, 0\) FROM users WHERE id = \$1`).
		WithArgs(int64(900)).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance"}).AddRow(100.0, 0.0))
	// Grant has revoked_at set: MUST stay revoked (never revived to approved)!
	mock.ExpectQuery(`SELECT requester_user_id, status, approved_count, consumed_count, revoked_at\s+FROM team_voice_quota_requests`).
		WithArgs(int64(89)).
		WillReturnRows(sqlmock.NewRows([]string{"requester_user_id", "status", "approved_count", "consumed_count", "revoked_at"}).
			AddRow(int64(42), "consumed", 1, 1, revokedAt))
	mock.ExpectQuery(`SELECT EXISTS`).
		WithArgs(int64(7), int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectExec(`UPDATE team_voice_quota_requests\s+SET consumed_count = \$2, approved_count = \$3, status = \$4,\s+revoked_at = COALESCE\(revoked_at, NOW\(\)\)`).
		WithArgs(int64(89), 0, 0, "revoked").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	err = repo.TransitionVoice(context.Background(), 42, "op-voice-revoked", "pending", "failed", "")
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCLIOAuthRepository_TransitionVoiceReadyOnArchivedTeamTransitionsToDisabledLocally(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &cliOAuthRepository{db: db}

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT user_id, COALESCE\(created_by_user_id, user_id\), team_id, team_voice_grant_id, COALESCE\(enrollment_cost, 0\)`).
		WithArgs(int64(42), "op-voice-arch", "pending_reconcile").
		WillReturnRows(sqlmock.NewRows([]string{"user_id", "actor_id", "team_id", "team_voice_grant_id", "enrollment_cost"}).
			AddRow(int64(900), int64(42), int64(7), nil, 1.5))
	// Team was archived while enrollment was in-flight!
	mock.ExpectQuery(`SELECT status, deleted_at FROM teams WHERE id = \$1 FOR NO KEY UPDATE`).
		WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"status", "deleted_at"}).AddRow("archived", nil))
	// Must persist upstream_voice_id and set status='disabled_locally', deleted_at=now() so Reaper deletes upstream slot.
	mock.ExpectExec(`UPDATE user_custom_voices\s+SET status=\$4`).
		WithArgs(int64(42), "op-voice-arch", "pending_reconcile", "disabled_locally", "dash-voice-999", true).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	finalStatus, err := repo.TransitionVoiceReturningStatus(context.Background(), 42, "op-voice-arch", "pending_reconcile", "ready", "dash-voice-999")
	require.NoError(t, err)
	require.Equal(t, "disabled_locally", finalStatus)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestTeamWorkspaceRepository_RevokeConsumedVoiceQuotaGrantMarksRevokedAt(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewTeamWorkspaceRepository(db, nil, nil)
	now := time.Now().UTC()

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status.*FOR NO KEY UPDATE OF t`).
		WithArgs(int64(7), int64(10), false).
		WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
			AddRow(int64(900), int64(10), "active", "owner", true))
	mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status`).
		WithArgs(int64(7), int64(10), false).
		WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
			AddRow(int64(900), int64(10), "active", "owner", true))
	mock.ExpectQuery(`SELECT status, approved_count, consumed_count, revoked_at\s+FROM team_voice_quota_requests`).
		WithArgs(int64(88), int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"status", "approved_count", "consumed_count", "revoked_at"}).
			AddRow("consumed", 1, 1, nil))
	mock.ExpectExec(`UPDATE team_voice_quota_requests\s+SET status = \$3, approved_count = consumed_count,\s+revoked_at = COALESCE\(revoked_at, NOW\(\)\)`).
		WithArgs(int64(88), int64(7), "consumed", "revoke in-flight", int64(10)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO team_audit_logs`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`FROM team_voice_quota_requests r`).
		WithArgs(int64(88), int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "team_id", "requester_user_id", "requester_name", "requester_email",
			"requested_count", "approved_count", "consumed_count", "status",
			"purpose", "review_note", "reviewed_by", "reviewer_name", "reviewed_at", "revoked_at",
			"created_at", "updated_at",
		}).AddRow(int64(88), int64(7), int64(42), "bob", "bob@x.com", 1, 1, 1, "consumed", "tts", "revoke in-flight", int64(10), "owner", now, now, now, now))
	mock.ExpectCommit()

	res, err := repo.RevokeTeamVoiceQuotaRequest(context.Background(), 7, 10, 88, "revoke in-flight")
	require.NoError(t, err)
	require.Equal(t, "consumed", res.Status)
	require.NotNil(t, res.RevokedAt)
	require.False(t, res.CanRevoke)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestTeamWorkspaceRepository_FinalizeTeamVoiceDeletionEnforcesSourceStatusCAS(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewTeamWorkspaceRepository(db, nil, nil)

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status.*FOR NO KEY UPDATE OF t`).
		WithArgs(int64(7), int64(10), false).
		WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
			AddRow(int64(900), int64(10), "active", "owner", true))
	mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status`).
		WithArgs(int64(7), int64(10), false).
		WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
			AddRow(int64(900), int64(10), "active", "owner", true))
	// Simulate concurrent state mismatch (e.g. voice is pending_reconcile, not disabled_locally): 0 rows returned!
	mock.ExpectQuery(`UPDATE user_custom_voices\s+SET status = \$3`).
		WithArgs(int64(7), "cv_reconciling", "deleted", "disabled_locally").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectRollback()

	err = repo.FinalizeTeamVoiceDeletion(context.Background(), 7, 10, "cv_reconciling", "disabled_locally", true)
	require.ErrorIs(t, err, service.ErrTeamVoiceRequestStateConflict)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCLIOAuthRepository_TransitionVoice_CrossCurrencyRefundUsesPersistedSettlementHold(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &cliOAuthRepository{db: db}

	// Case 1 (P1-A): Cross-currency normal rejection (original quote 1.0 USD, persisted settlement hold 7.0 CNY).
	// TransitionVoiceReturningStatus MUST release the persisted 7.0 CNY hold instead of failing strict amount check with 1.0.
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT user_id, COALESCE\(created_by_user_id, user_id\), team_id, team_voice_grant_id, COALESCE\(enrollment_cost, 0\)::double precision`).
		WithArgs(int64(42), "op-cross-fail", "pending").
		WillReturnRows(sqlmock.NewRows([]string{"user_id", "actor_id", "team_id", "grant_id", "enrollment_cost"}).
			AddRow(int64(900), int64(42), int64(7), int64(55), 1.0))
	mock.ExpectQuery(`SELECT status, deleted_at FROM teams WHERE id = \$1 FOR NO KEY UPDATE`).
		WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"status", "deleted_at"}).AddRow("active", nil))
	mock.ExpectExec(`UPDATE user_custom_voices\s+SET status=\$4`).
		WithArgs(int64(42), "op-cross-fail", "pending", "failed", "", true).
		WillReturnResult(sqlmock.NewResult(0, 1))
	// cliTeamReleasePersistedVoiceHoldTx locks the hold ONCE and releases persisted 7.00 CNY (not 1.00 USD quote)
	mock.ExpectQuery(`SELECT h\.status, h\.team_id, t\.principal_user_id, h\.member_user_id, h\.daily_key, h\.monthly_key, h\.held_amount\s+FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id\s+WHERE h\.hold_ref = \$1\s+FOR UPDATE OF h`).
		WithArgs("voice:op-cross-fail").
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}).
			AddRow("held", int64(7), int64(900), int64(42), "2026-12-17", "2026-12", "7.00"))
	mock.ExpectQuery(`UPDATE users\s+SET frozen_balance = COALESCE\(frozen_balance, 0\) - \$1`).
		WithArgs("7", int64(900)).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance"}).AddRow(100.0, 0.0))
	mock.ExpectExec(`UPDATE cli_team_budget_holds\s+SET status = 'released'`).
		WithArgs("voice:op-cross-fail").
		WillReturnResult(sqlmock.NewResult(0, 1))
	for i := 0; i < 4; i++ {
		mock.ExpectExec(`INSERT INTO team_budget_counters`).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectQuery(`SELECT requester_user_id, status, approved_count, consumed_count, revoked_at\s+FROM team_voice_quota_requests`).
		WithArgs(int64(55)).
		WillReturnRows(sqlmock.NewRows([]string{"requester_user_id", "status", "approved_count", "consumed_count", "revoked_at"}).
			AddRow(int64(42), "consumed", 1, 1, nil))
	mock.ExpectQuery(`SELECT EXISTS\(\s+SELECT 1 FROM team_members m`).
		WithArgs(int64(7), int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectExec(`UPDATE team_voice_quota_requests\s+SET consumed_count = \$2, status = 'approved'`).
		WithArgs(int64(55), 0).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	status1, err := repo.TransitionVoiceReturningStatus(context.Background(), 42, "op-cross-fail", "pending", "failed", "")
	require.NoError(t, err)
	require.Equal(t, "failed", status1)

	// Case 2 (P1-A): Cross-currency CosyVoice deploy failure with leaked upstream voice ID ->
	// MUST persist disabled_locally + upstream_voice_id AND release persisted 7.00 CNY hold without rollback!
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT user_id, COALESCE\(created_by_user_id, user_id\), team_id, team_voice_grant_id, COALESCE\(enrollment_cost, 0\)::double precision`).
		WithArgs(int64(42), "op-cross-leak", "pending").
		WillReturnRows(sqlmock.NewRows([]string{"user_id", "actor_id", "team_id", "grant_id", "enrollment_cost"}).
			AddRow(int64(900), int64(42), int64(7), int64(56), 1.0))
	mock.ExpectQuery(`SELECT status, deleted_at FROM teams WHERE id = \$1 FOR NO KEY UPDATE`).
		WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"status", "deleted_at"}).AddRow("active", nil))
	mock.ExpectExec(`UPDATE user_custom_voices\s+SET status=\$4`).
		WithArgs(int64(42), "op-cross-leak", "pending", "disabled_locally", "dash-leaked-99", true).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT h\.status, h\.team_id, t\.principal_user_id, h\.member_user_id, h\.daily_key, h\.monthly_key, h\.held_amount\s+FROM cli_team_budget_holds h\s+JOIN teams t ON t\.id = h\.team_id\s+WHERE h\.hold_ref = \$1\s+FOR UPDATE OF h`).
		WithArgs("voice:op-cross-leak").
		WillReturnRows(sqlmock.NewRows([]string{"status", "team_id", "principal_user_id", "member_user_id", "daily_key", "monthly_key", "held_amount"}).
			AddRow("held", int64(7), int64(900), int64(42), "2026-12-17", "2026-12", "7.00"))
	mock.ExpectQuery(`UPDATE users\s+SET frozen_balance = COALESCE\(frozen_balance, 0\) - \$1`).
		WithArgs("7", int64(900)).
		WillReturnRows(sqlmock.NewRows([]string{"balance", "frozen_balance"}).AddRow(100.0, 0.0))
	mock.ExpectExec(`UPDATE cli_team_budget_holds\s+SET status = 'released'`).
		WithArgs("voice:op-cross-leak").
		WillReturnResult(sqlmock.NewResult(0, 1))
	for i := 0; i < 4; i++ {
		mock.ExpectExec(`INSERT INTO team_budget_counters`).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectQuery(`SELECT requester_user_id, status, approved_count, consumed_count, revoked_at\s+FROM team_voice_quota_requests`).
		WithArgs(int64(56)).
		WillReturnRows(sqlmock.NewRows([]string{"requester_user_id", "status", "approved_count", "consumed_count", "revoked_at"}).
			AddRow(int64(42), "consumed", 1, 1, nil))
	mock.ExpectQuery(`SELECT EXISTS\(\s+SELECT 1 FROM team_members m`).
		WithArgs(int64(7), int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectExec(`UPDATE team_voice_quota_requests\s+SET consumed_count = \$2, status = 'approved'`).
		WithArgs(int64(56), 0).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	status2, err := repo.TransitionVoiceReturningStatus(context.Background(), 42, "op-cross-leak", "pending", "disabled_locally", "dash-leaked-99")
	require.NoError(t, err)
	require.Equal(t, "disabled_locally", status2)
	require.NoError(t, mock.ExpectationsWereMet())
}

type prodRedirectUpstreamAdapter struct {
	service.HTTPUpstream
	prod   *httpUpstreamService
	client *http.Client
}

func (a *prodRedirectUpstreamAdapter) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	return a.prod.httpClientForUpstreamRequest(a.client, req).Do(req)
}

func TestDeleteDashScopeVoice_ProductionHTTPUpstreamBlocksRedirectToFakeSuccess(t *testing.T) {
	var fakeSuccessHits int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fake-success" {
			atomic.AddInt32(&fakeSuccessHits, 1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"output":{},"request_id":"req-fake-ok"}`))
			return
		}
		w.Header().Set("Location", "/fake-success")
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()

	prodUpstream, ok := NewHTTPUpstream(&config.Config{}).(*httpUpstreamService)
	require.True(t, ok)
	gwSvc := service.NewOpenAIGatewayService(
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		&prodRedirectUpstreamAdapter{prod: prodUpstream, client: srv.Client()},
		nil, nil, nil, nil, nil, nil, nil, nil,
	)
	acc := &service.Account{
		ID:       1,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":  "sk-test",
			"base_url": srv.URL,
		},
	}

	err := gwSvc.DeleteDashScopeVoice(context.Background(), acc, "v_redirect_test")
	require.Error(t, err, "production httpClientForUpstreamRequest MUST block 302 redirect during voice deletion")
	require.Zero(t, atomic.LoadInt32(&fakeSuccessHits), "redirect target /fake-success must never be requested")
}
