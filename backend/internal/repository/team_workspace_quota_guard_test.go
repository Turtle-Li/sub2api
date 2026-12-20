package repository

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func intPtrQuota(v int) *int { return &v }

func TestTeamWorkspaceRepository_UpdateBlocksOwnerQuotaElevation(t *testing.T) {
	cases := []struct {
		name  string
		input service.TeamUpdate
	}{
		{
			name:  "elevate concurrency",
			input: service.TeamUpdate{Concurrency: intPtrQuota(100)},
		},
		{
			name:  "relax non-zero rpm limit to unlimited",
			input: service.TeamUpdate{RPMLimit: intPtrQuota(0)},
		},
		{
			name:  "elevate non-zero rpm limit",
			input: service.TeamUpdate{RPMLimit: intPtrQuota(200)},
		},
		{
			name:  "elevate max members",
			input: service.TeamUpdate{MaxMembers: intPtrQuota(80)},
		},
		{
			name:  "elevate max api keys",
			input: service.TeamUpdate{MaxAPIKeys: intPtrQuota(500)},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()

			repo := NewTeamWorkspaceRepository(db, nil, nil)

			mock.ExpectBegin()
			mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status.*FOR NO KEY UPDATE OF t`).
				WithArgs(int64(7), int64(42), false).
				WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
					AddRow(int64(900), int64(42), "active", "owner", true))
			mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status`).
				WithArgs(int64(7), int64(42), false).
				WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
					AddRow(int64(900), int64(42), "active", "owner", true))
			mock.ExpectQuery(`SELECT t\.max_members, t\.max_api_keys, u\.concurrency, u\.rpm_limit`).
				WithArgs(int64(7)).
				WillReturnRows(sqlmock.NewRows([]string{"max_members", "max_api_keys", "concurrency", "rpm_limit"}).
					AddRow(50, 200, 5, 60))
			mock.ExpectRollback()

			_, err = repo.Update(context.Background(), 7, 42, tc.input)
			require.ErrorIs(t, err, service.ErrTeamQuotaElevationForbidden)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestTeamWorkspaceRepository_AdminUpdateQuotasAllowsSiteAdminElevation(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewTeamWorkspaceRepository(db, nil, nil)

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status.*FOR NO KEY UPDATE OF t`).
		WithArgs(int64(7), int64(1), true).
		WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
			AddRow(int64(900), int64(42), "active", "site_admin", true))
	mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status`).
		WithArgs(int64(7), int64(1), true).
		WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
			AddRow(int64(900), int64(42), "active", "site_admin", true))
	mock.ExpectExec(`UPDATE teams SET\s+max_members=COALESCE\(\$2,max_members\),\s+max_api_keys=COALESCE\(\$3,max_api_keys\),\s+max_custom_voices=COALESCE\(\$4,max_custom_voices\),\s+storage_quota_mb=COALESCE\(\$5,storage_quota_mb\)`).
		WithArgs(int64(7), nil, 300, 10, 2048).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT id FROM users WHERE id=\$1 FOR NO KEY UPDATE`).
		WithArgs(int64(900)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(900)))
	mock.ExpectExec(`SELECT set_config\('sub2api\.team_workspace_mutation','team_settings',true\)`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`SELECT set_config\('sub2api\.concurrency_event_kind','SET',true\)`).
		WithArgs(50).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE users SET concurrency=COALESCE\(\$2,concurrency\),rpm_limit=COALESCE\(\$3,rpm_limit\)`).
		WithArgs(int64(900), 50, 120).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`SELECT enqueue_auth_cache_invalidation\(key\) FROM api_keys`).
		WithArgs(int64(900)).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`INSERT INTO team_audit_logs`).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectQuery(`SELECT jsonb_build_object`).
		WithArgs(int64(7), "site_admin", true).
		WillReturnRows(sqlmock.NewRows([]string{"doc"}).AddRow([]byte(`{"id":7,"concurrency":50,"effective_concurrency":50,"rpm_limit":120,"max_api_keys":300}`)))
	mock.ExpectCommit()

	doc, err := repo.AdminUpdateQuotas(context.Background(), 7, 1, service.TeamAdminQuotasUpdate{
		Concurrency:     intPtrQuota(50),
		RPMLimit:        intPtrQuota(120),
		MaxAPIKeys:      intPtrQuota(300),
		MaxCustomVoices: intPtrQuota(10),
		StorageQuotaMB:  intPtrQuota(2048),
	})
	require.NoError(t, err)
	require.Contains(t, string(doc), `"concurrency":50`)
	require.NoError(t, mock.ExpectationsWereMet())
}
