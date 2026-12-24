//go:build unit

package repository

import (
	"context"
	"database/sql"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func newMockAPIKeyWalletRepo(t *testing.T) (*apiKeyRepository, sqlmock.Sqlmock, func()) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	entClient := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	repo := newAPIKeyRepositoryWithSQL(entClient, db)
	return repo, mock, func() { _ = db.Close() }
}

func expectWalletPolicyPrelude(
	mock sqlmock.Sqlmock,
	userID, keyID, groupID int64,
	teamID, principalID int64,
	memberRole string,
	allowMemberCreate bool,
	memberAllowedGroups string,
) {
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT user_id, group_id FROM api_keys WHERE id=\$1 AND deleted_at IS NULL FOR NO KEY UPDATE`).
		WithArgs(keyID).
		WillReturnRows(sqlmock.NewRows([]string{"user_id", "group_id"}).AddRow(userID, groupID))
	mock.ExpectQuery(`SELECT EXISTS\s*\(SELECT 1 FROM team_principals WHERE user_id=\$1\)`).
		WithArgs(userID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery(`SELECT t\.id, t\.principal_user_id, m\.role, COALESCE\(m\.wallet_enabled, TRUE\), t\.allow_member_create_key, t\.max_api_keys, m\.max_api_keys, m\.allowed_group_ids`).
		WithArgs(userID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "principal_user_id", "role", "wallet_enabled", "allow_member_create_key", "max_api_keys", "member_max_api_keys", "allowed_group_ids"}).
			AddRow(teamID, principalID, memberRole, true, allowMemberCreate, 100, 20, []byte(memberAllowedGroups)))
}

func TestSyncUnifiedAPIKeyWalletPolicy_MemberCanToggleFallbackOnExistingActiveBindingWhenCreateDisabled(t *testing.T) {
	t.Parallel()
	repo, mock, cleanup := newMockAPIKeyWalletRepo(t)
	defer cleanup()

	expectWalletPolicyPrelude(mock, 42, 101, 5, 2, 200, "member", false, "[]")
	mock.ExpectQuery(`SELECT team_id, status, suspension_reason FROM team_api_key_bindings WHERE api_key_id=\$1`).
		WithArgs(int64(101)).
		WillReturnRows(sqlmock.NewRows([]string{"team_id", "status", "suspension_reason"}).AddRow(int64(2), "active", ""))
	mock.ExpectQuery(`SELECT is_exclusive, subscription_type FROM groups WHERE id=\$1`).
		WithArgs(int64(5)).
		WillReturnRows(sqlmock.NewRows([]string{"is_exclusive", "subscription_type"}).AddRow(false, "standard"))
	mock.ExpectQuery(`SELECT\s+\(jsonb_array_length\(t\.allowed_group_ids\)=0`).
		WithArgs(int64(2), int64(5), false, int64(200)).
		WillReturnRows(sqlmock.NewRows([]string{"team_wl", "team_excl"}).AddRow(true, true))
	mock.ExpectExec(`UPDATE team_api_key_bindings`).
		WithArgs(int64(101), (*int64)(nil)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO api_key_wallet_policies`).
		WithArgs(int64(101), service.WalletBillingModeTeam).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO team_audit_logs`).
		WithArgs(int64(2), int64(42), "key.wallet_policy", "api_key", int64(101)).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := repo.SyncUnifiedAPIKeyWalletPolicy(context.Background(), 42, 101, nil, service.WalletBillingModeTeam, nil)
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSyncUnifiedAPIKeyWalletPolicy_ReturnsSpecificActionableErrors(t *testing.T) {
	t.Parallel()

	t.Run("regular member binding new key when allow_member_create_key is false", func(t *testing.T) {
		repo, mock, cleanup := newMockAPIKeyWalletRepo(t)
		defer cleanup()

		expectWalletPolicyPrelude(mock, 42, 102, 5, 2, 200, "member", false, "[]")
		mock.ExpectQuery(`SELECT team_id, status, suspension_reason FROM team_api_key_bindings WHERE api_key_id=\$1`).
			WithArgs(int64(102)).
			WillReturnError(sql.ErrNoRows)
		mock.ExpectRollback()

		err := repo.SyncUnifiedAPIKeyWalletPolicy(context.Background(), 42, 102, nil, service.WalletBillingModeTeamThenPersonal, nil)
		require.ErrorIs(t, err, service.ErrTeamMemberKeyCreateDisabled)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("exclusive group not authorized to team when switching to team_then_personal", func(t *testing.T) {
		repo, mock, cleanup := newMockAPIKeyWalletRepo(t)
		defer cleanup()

		expectWalletPolicyPrelude(mock, 1, 1031, 52, 2, 200, "owner", true, "[]")
		mock.ExpectQuery(`SELECT team_id, status, suspension_reason FROM team_api_key_bindings WHERE api_key_id=\$1`).
			WithArgs(int64(1031)).
			WillReturnError(sql.ErrNoRows)
		mock.ExpectQuery(`SELECT is_exclusive, subscription_type FROM groups WHERE id=\$1`).
			WithArgs(int64(52)).
			WillReturnRows(sqlmock.NewRows([]string{"is_exclusive", "subscription_type"}).AddRow(true, "standard"))
		mock.ExpectQuery(`SELECT\s+\(jsonb_array_length\(t\.allowed_group_ids\)=0`).
			WithArgs(int64(2), int64(52), true, int64(200)).
			WillReturnRows(sqlmock.NewRows([]string{"team_wl", "team_excl"}).AddRow(true, false))
		mock.ExpectRollback()

		err := repo.SyncUnifiedAPIKeyWalletPolicy(context.Background(), 1, 1031, nil, service.WalletBillingModeTeamThenPersonal, nil)
		require.ErrorIs(t, err, service.ErrTeamExclusiveGroupNotAuthorized)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("exclusive group not authorized to team when switching to strict team mode", func(t *testing.T) {
		repo, mock, cleanup := newMockAPIKeyWalletRepo(t)
		defer cleanup()

		expectWalletPolicyPrelude(mock, 1, 103, 52, 2, 200, "owner", true, "[]")
		mock.ExpectQuery(`SELECT team_id, status, suspension_reason FROM team_api_key_bindings WHERE api_key_id=\$1`).
			WithArgs(int64(103)).
			WillReturnRows(sqlmock.NewRows([]string{"team_id", "status", "suspension_reason"}).AddRow(int64(2), "active", ""))
		mock.ExpectQuery(`SELECT is_exclusive, subscription_type FROM groups WHERE id=\$1`).
			WithArgs(int64(52)).
			WillReturnRows(sqlmock.NewRows([]string{"is_exclusive", "subscription_type"}).AddRow(true, "standard"))
		mock.ExpectQuery(`SELECT\s+\(jsonb_array_length\(t\.allowed_group_ids\)=0`).
			WithArgs(int64(2), int64(52), true, int64(200)).
			WillReturnRows(sqlmock.NewRows([]string{"team_wl", "team_excl"}).AddRow(true, false))
		mock.ExpectRollback()

		err := repo.SyncUnifiedAPIKeyWalletPolicy(context.Background(), 1, 103, nil, service.WalletBillingModeTeam, nil)
		require.ErrorIs(t, err, service.ErrTeamExclusiveGroupNotAuthorized)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("group outside team whitelist when switching to team_then_personal", func(t *testing.T) {
		repo, mock, cleanup := newMockAPIKeyWalletRepo(t)
		defer cleanup()

		expectWalletPolicyPrelude(mock, 1, 1041, 9, 2, 200, "owner", true, "[]")
		mock.ExpectQuery(`SELECT team_id, status, suspension_reason FROM team_api_key_bindings WHERE api_key_id=\$1`).
			WithArgs(int64(1041)).
			WillReturnError(sql.ErrNoRows)
		mock.ExpectQuery(`SELECT is_exclusive, subscription_type FROM groups WHERE id=\$1`).
			WithArgs(int64(9)).
			WillReturnRows(sqlmock.NewRows([]string{"is_exclusive", "subscription_type"}).AddRow(false, "standard"))
		mock.ExpectQuery(`SELECT\s+\(jsonb_array_length\(t\.allowed_group_ids\)=0`).
			WithArgs(int64(2), int64(9), false, int64(200)).
			WillReturnRows(sqlmock.NewRows([]string{"team_wl", "team_excl"}).AddRow(false, true))
		mock.ExpectRollback()

		err := repo.SyncUnifiedAPIKeyWalletPolicy(context.Background(), 1, 1041, nil, service.WalletBillingModeTeamThenPersonal, nil)
		require.ErrorIs(t, err, service.ErrTeamGroupNotAllowed)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("group outside member whitelist when switching to team_then_personal", func(t *testing.T) {
		repo, mock, cleanup := newMockAPIKeyWalletRepo(t)
		defer cleanup()

		expectWalletPolicyPrelude(mock, 42, 1042, 9, 2, 200, "member", true, "[1,2]")
		mock.ExpectQuery(`SELECT team_id, status, suspension_reason FROM team_api_key_bindings WHERE api_key_id=\$1`).
			WithArgs(int64(1042)).
			WillReturnError(sql.ErrNoRows)
		mock.ExpectQuery(`SELECT is_exclusive, subscription_type FROM groups WHERE id=\$1`).
			WithArgs(int64(9)).
			WillReturnRows(sqlmock.NewRows([]string{"is_exclusive", "subscription_type"}).AddRow(false, "standard"))
		mock.ExpectQuery(`SELECT\s+\(jsonb_array_length\(t\.allowed_group_ids\)=0`).
			WithArgs(int64(2), int64(9), false, int64(200)).
			WillReturnRows(sqlmock.NewRows([]string{"team_wl", "team_excl"}).AddRow(true, true))
		mock.ExpectRollback()

		err := repo.SyncUnifiedAPIKeyWalletPolicy(context.Background(), 42, 1042, nil, service.WalletBillingModeTeamThenPersonal, nil)
		require.ErrorIs(t, err, service.ErrTeamGroupNotAllowed)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("group outside team whitelist when switching to strict team mode", func(t *testing.T) {
		repo, mock, cleanup := newMockAPIKeyWalletRepo(t)
		defer cleanup()

		expectWalletPolicyPrelude(mock, 1, 104, 9, 2, 200, "owner", true, "[]")
		mock.ExpectQuery(`SELECT team_id, status, suspension_reason FROM team_api_key_bindings WHERE api_key_id=\$1`).
			WithArgs(int64(104)).
			WillReturnRows(sqlmock.NewRows([]string{"team_id", "status", "suspension_reason"}).AddRow(int64(2), "active", ""))
		mock.ExpectQuery(`SELECT is_exclusive, subscription_type FROM groups WHERE id=\$1`).
			WithArgs(int64(9)).
			WillReturnRows(sqlmock.NewRows([]string{"is_exclusive", "subscription_type"}).AddRow(false, "standard"))
		mock.ExpectQuery(`SELECT\s+\(jsonb_array_length\(t\.allowed_group_ids\)=0`).
			WithArgs(int64(2), int64(9), false, int64(200)).
			WillReturnRows(sqlmock.NewRows([]string{"team_wl", "team_excl"}).AddRow(false, true))
		mock.ExpectRollback()

		err := repo.SyncUnifiedAPIKeyWalletPolicy(context.Background(), 1, 104, nil, service.WalletBillingModeTeam, nil)
		require.ErrorIs(t, err, service.ErrTeamGroupNotAllowed)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("subscription group rejected for team_then_personal mode", func(t *testing.T) {
		repo, mock, cleanup := newMockAPIKeyWalletRepo(t)
		defer cleanup()

		expectWalletPolicyPrelude(mock, 1, 1051, 12, 2, 200, "owner", true, "[]")
		mock.ExpectQuery(`SELECT team_id, status, suspension_reason FROM team_api_key_bindings WHERE api_key_id=\$1`).
			WithArgs(int64(1051)).
			WillReturnError(sql.ErrNoRows)
		mock.ExpectQuery(`SELECT is_exclusive, subscription_type FROM groups WHERE id=\$1`).
			WithArgs(int64(12)).
			WillReturnRows(sqlmock.NewRows([]string{"is_exclusive", "subscription_type"}).AddRow(false, "subscription"))
		mock.ExpectRollback()

		err := repo.SyncUnifiedAPIKeyWalletPolicy(context.Background(), 1, 1051, nil, service.WalletBillingModeTeamThenPersonal, nil)
		require.ErrorIs(t, err, service.ErrTeamSubscriptionGroupUnsupported)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("subscription group rejected for strict team mode", func(t *testing.T) {
		repo, mock, cleanup := newMockAPIKeyWalletRepo(t)
		defer cleanup()

		expectWalletPolicyPrelude(mock, 1, 105, 12, 2, 200, "owner", true, "[]")
		mock.ExpectQuery(`SELECT team_id, status, suspension_reason FROM team_api_key_bindings WHERE api_key_id=\$1`).
			WithArgs(int64(105)).
			WillReturnRows(sqlmock.NewRows([]string{"team_id", "status", "suspension_reason"}).AddRow(int64(2), "active", ""))
		mock.ExpectQuery(`SELECT is_exclusive, subscription_type FROM groups WHERE id=\$1`).
			WithArgs(int64(12)).
			WillReturnRows(sqlmock.NewRows([]string{"is_exclusive", "subscription_type"}).AddRow(false, "subscription"))
		mock.ExpectRollback()

		err := repo.SyncUnifiedAPIKeyWalletPolicy(context.Background(), 1, 105, nil, service.WalletBillingModeTeam, nil)
		require.ErrorIs(t, err, service.ErrTeamSubscriptionGroupUnsupported)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("read-only ValidateUnifiedAPIKeyWalletPolicy rejects unauthorized exclusive group without locking or writes", func(t *testing.T) {
		repo, mock, cleanup := newMockAPIKeyWalletRepo(t)
		defer cleanup()

		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT user_id, group_id FROM api_keys WHERE id=\$1 AND deleted_at IS NULL$`).
			WithArgs(int64(107)).
			WillReturnRows(sqlmock.NewRows([]string{"user_id", "group_id"}).AddRow(int64(1), int64(5)))
		mock.ExpectQuery(`SELECT EXISTS\s*\(SELECT 1 FROM team_principals WHERE user_id=\$1\)`).
			WithArgs(int64(1)).
			WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
		mock.ExpectQuery(`SELECT t\.id, t\.principal_user_id, m\.role, COALESCE\(m\.wallet_enabled, TRUE\), t\.allow_member_create_key, t\.max_api_keys, m\.max_api_keys, m\.allowed_group_ids`).
			WithArgs(int64(1)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "principal_user_id", "role", "wallet_enabled", "allow_member_create_key", "max_api_keys", "member_max_api_keys", "allowed_group_ids"}).
				AddRow(int64(2), int64(200), "owner", true, true, 100, 20, []byte("[]")))
		mock.ExpectQuery(`SELECT team_id, status, suspension_reason FROM team_api_key_bindings WHERE api_key_id=\$1`).
			WithArgs(int64(107)).
			WillReturnRows(sqlmock.NewRows([]string{"team_id", "status", "suspension_reason"}).AddRow(int64(2), "active", ""))
		mock.ExpectQuery(`SELECT is_exclusive, subscription_type FROM groups WHERE id=\$1`).
			WithArgs(int64(52)).
			WillReturnRows(sqlmock.NewRows([]string{"is_exclusive", "subscription_type"}).AddRow(true, "standard"))
		mock.ExpectQuery(`SELECT\s+\(jsonb_array_length\(t\.allowed_group_ids\)=0`).
			WithArgs(int64(2), int64(52), true, int64(200)).
			WillReturnRows(sqlmock.NewRows([]string{"team_wl", "team_excl"}).AddRow(true, false))
		mock.ExpectRollback()

		targetGroupID := int64(52)
		err := repo.ValidateUnifiedAPIKeyWalletPolicy(context.Background(), 1, 107, &targetGroupID, service.WalletBillingModeTeamThenPersonal, nil)
		require.ErrorIs(t, err, service.ErrTeamExclusiveGroupNotAuthorized)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("suspended binding by moderation returns ErrTeamKeyBindingSuspended", func(t *testing.T) {
		repo, mock, cleanup := newMockAPIKeyWalletRepo(t)
		defer cleanup()

		expectWalletPolicyPrelude(mock, 1, 106, 5, 2, 200, "owner", true, "[]")
		mock.ExpectQuery(`SELECT team_id, status, suspension_reason FROM team_api_key_bindings WHERE api_key_id=\$1`).
			WithArgs(int64(106)).
			WillReturnRows(sqlmock.NewRows([]string{"team_id", "status", "suspension_reason"}).AddRow(int64(2), "suspended", "moderation"))
		mock.ExpectQuery(`SELECT is_exclusive, subscription_type FROM groups WHERE id=\$1`).
			WithArgs(int64(5)).
			WillReturnRows(sqlmock.NewRows([]string{"is_exclusive", "subscription_type"}).AddRow(false, "standard"))
		mock.ExpectQuery(`SELECT\s+\(jsonb_array_length\(t\.allowed_group_ids\)=0`).
			WithArgs(int64(2), int64(5), false, int64(200)).
			WillReturnRows(sqlmock.NewRows([]string{"team_wl", "team_excl"}).AddRow(true, true))
		mock.ExpectRollback()

		err := repo.SyncUnifiedAPIKeyWalletPolicy(context.Background(), 1, 106, nil, service.WalletBillingModeTeam, nil)
		require.ErrorIs(t, err, service.ErrTeamKeyBindingSuspended)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}
