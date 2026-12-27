package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestDigitalAssetPersonalVoiceReadReconcilesOnlyChanges(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	for _, changed := range []bool{false, true, false} {
		mock.ExpectQuery("SELECT EXISTS .*user_custom_voices.*OR EXISTS .*digital_assets da.*OR EXISTS .*digital_asset_shares").
			WithArgs(int64(7)).WillReturnRows(sqlmock.NewRows([]string{"needed"}).AddRow(changed))
		if changed {
			for _, statement := range []string{"INSERT INTO digital_assets", "UPDATE digital_assets da", "UPDATE digital_asset_shares das"} {
				mock.ExpectExec(statement).WithArgs(int64(7)).WillReturnResult(sqlmock.NewResult(0, 1))
			}
		}
		require.NoError(t, reconcilePersonalVoicesOnRead(context.Background(), db, 7))
		require.NoError(t, mock.ExpectationsWereMet())
	}
}

func TestTeamWorkspaceRepository_GetDigitalAssetForUser_EnforcesSpaceAndShareIsolation(t *testing.T) {
	now := time.Now().UTC()
	assetCols := []string{
		"id", "public_id", "asset_type", "owner_space",
		"owner_user_id", "owner_user_name", "owner_team_id", "owner_team_name",
		"created_by_user_id", "created_by_name", "name", "description", "tags",
		"cover_storage_key", "cover_mime_type", "status", "source_kind", "source_ref_id",
		"spec", "created_at", "updated_at",
	}

	t.Run("outsider cannot access unshared personal asset", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		repo := NewTeamWorkspaceRepository(db, nil, nil)

		mock.ExpectQuery(`SELECT[\s\S]+FROM digital_assets da`).
			WithArgs("da_ct_private1").
			WillReturnRows(sqlmock.NewRows(assetCols).AddRow(
				int64(11), "da_ct_private1", "character_turnaround", "personal",
				int64(100), "alice", nil, "",
				int64(100), "alice", "Alice 个人三视图", "", []byte(`[]`),
				"", "", "ready", "native", "", []byte(`{}`), now, now,
			))
		mock.ExpectQuery(`SELECT t\.id, t\.name\s+FROM digital_asset_shares das`).
			WithArgs(int64(11), int64(200), int64(100)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name"}))

		_, err = repo.GetDigitalAssetForUser(context.Background(), 200, "da_ct_private1")
		require.ErrorIs(t, err, service.ErrDigitalAssetNotFound)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("same-team member gets read-only team_shared access to shared personal asset", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		repo := NewTeamWorkspaceRepository(db, nil, nil)

		mock.ExpectQuery(`SELECT[\s\S]+FROM digital_assets da`).
			WithArgs("da_dh_shared1").
			WillReturnRows(sqlmock.NewRows(assetCols).AddRow(
				int64(12), "da_dh_shared1", "digital_human_plate", "personal",
				int64(100), "alice", nil, "",
				int64(100), "alice", "Alice 数字人底片", "", []byte(`["主播"]`),
				"", "", "ready", "native", "", []byte(`{}`), now, now,
			))
		mock.ExpectQuery(`SELECT t\.id, t\.name\s+FROM digital_asset_shares das`).
			WithArgs(int64(12), int64(101), int64(100)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(int64(7), "众妙文化"))
		mock.ExpectQuery(`SELECT id, asset_id, slot`).
			WithArgs("{12}").
			WillReturnRows(sqlmock.NewRows([]string{
				"id", "asset_id", "slot", "sort_order", "title", "mime_type",
				"byte_size", "width", "height", "duration_ms", "storage_key", "sha256",
				"metadata", "created_at", "updated_at",
			}))

		got, err := repo.GetDigitalAssetForUser(context.Background(), 101, "da_dh_shared1")
		require.NoError(t, err)
		require.Equal(t, service.DigitalAssetSpacePersonal, got.OwnerSpace)
		require.Equal(t, service.DigitalAssetAccessScopeTeamShared, got.AccessScope)
		require.False(t, got.CanManage)
		require.False(t, got.CanShare)
		require.NotNil(t, got.SharedTeamID)
		require.Equal(t, int64(7), *got.SharedTeamID)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("cannot share a team-owned asset via SharePersonalAssetToTeam", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		repo := NewTeamWorkspaceRepository(db, nil, nil)

		mock.ExpectBegin()
		// Best-effort personal voice sync (3 statements)
		mock.ExpectExec(`INSERT INTO digital_assets`).WithArgs(int64(100)).WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectExec(`UPDATE digital_assets da`).WithArgs(int64(100)).WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectExec(`UPDATE digital_asset_shares das`).WithArgs(int64(100)).WillReturnResult(sqlmock.NewResult(0, 0))
		// readTeamAccess locks team row
		mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status.*FOR NO KEY UPDATE OF t`).
			WithArgs(int64(7), int64(100), false).
			WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
				AddRow(int64(900), int64(100), "active", "owner", true))
		mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status`).
			WithArgs(int64(7), int64(100), false).
			WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
				AddRow(int64(900), int64(100), "active", "owner", true))
		// Asset is owned by team space, NOT personal space -> rejected!
		mock.ExpectQuery(`SELECT id, owner_space, owner_user_id\s+FROM digital_assets`).
			WithArgs("da_ct_team1").
			WillReturnRows(sqlmock.NewRows([]string{"id", "owner_space", "owner_user_id"}).
				AddRow(int64(50), "team", nil))
		mock.ExpectRollback()

		_, err = repo.SharePersonalAssetToTeam(context.Background(), 100, "da_ct_team1", 7)
		require.ErrorIs(t, err, service.ErrDigitalAssetShareNotAllowed)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestTeamWorkspaceRepository_StorageQuotaEnforcement(t *testing.T) {
	t.Run("team storage quota scales with recharge tier and blocks over-quota upload", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		repo := NewTeamWorkspaceRepository(db, nil, nil)

		// Team base = 1024 MB, recharge tier Lv.2 = 2048 MB -> effective = 2048 MB.
		mock.ExpectQuery(`SELECT id, asset_type, owner_space, owner_user_id, owner_team_id\s+FROM digital_assets`).
			WithArgs("da_dh_team1").
			WillReturnRows(sqlmock.NewRows([]string{"id", "asset_type", "owner_space", "owner_user_id", "owner_team_id"}).
				AddRow(int64(71), "digital_human_plate", "team", nil, int64(7)))
		mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status`).
			WithArgs(int64(7), int64(10), false).
			WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
				AddRow(int64(900), int64(10), "active", "owner", true))
		mock.ExpectQuery(`SELECT\s+COALESCE\(ums\.level, 0\),\s+COALESCE\(t\.storage_quota_mb, \$2\),\s+mt\.media_storage_quota_mb,\s+COALESCE\(t\.max_persistent_assets, \$3\),\s+COALESCE\(t\.assets_disabled, FALSE\),\s+COALESCE\(t\.assets_disabled_reason, ''\)\s+FROM teams t`).
			WithArgs(int64(7), service.DefaultTeamStorageQuotaMB, service.DefaultTeamMaxPersistentAssets).
			WillReturnRows(sqlmock.NewRows([]string{"level", "base_mb", "tier_mb", "max_persistent", "disabled", "reason"}).
				AddRow(2, 1024, 2048, 15, false, ""))
		// Used = 2000 MB, remaining = 48 MB; trying to upload 60 MB must fail with quota exceeded.
		mock.ExpectQuery(`SELECT\s+COALESCE\(\(\s+SELECT SUM\(dai\.byte_size\)[\s\S]+FROM digital_assets da`).
			WithArgs(int64(7)).
			WillReturnRows(sqlmock.NewRows([]string{"used", "persistent_count"}).AddRow(int64(2000)*1024*1024, 4))

		_, err = repo.PrepareDigitalAssetUpload(context.Background(), 10, "da_dh_team1", "plate_video", int64(60)*1024*1024)
		require.ErrorIs(t, err, service.ErrDigitalAssetStorageQuotaExceeded)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("admin-disabled team space blocks uploads with ErrDigitalAssetSpaceDisabled", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		repo := NewTeamWorkspaceRepository(db, nil, nil)

		mock.ExpectQuery(`SELECT id, asset_type, owner_space, owner_user_id, owner_team_id\s+FROM digital_assets`).
			WithArgs("da_dh_team1").
			WillReturnRows(sqlmock.NewRows([]string{"id", "asset_type", "owner_space", "owner_user_id", "owner_team_id"}).
				AddRow(int64(71), "digital_human_plate", "team", nil, int64(7)))
		mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status`).
			WithArgs(int64(7), int64(10), false).
			WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
				AddRow(int64(900), int64(10), "active", "owner", true))
		mock.ExpectQuery(`SELECT\s+COALESCE\(ums\.level, 0\),\s+COALESCE\(t\.storage_quota_mb, \$2\),\s+mt\.media_storage_quota_mb,\s+COALESCE\(t\.max_persistent_assets, \$3\),\s+COALESCE\(t\.assets_disabled, FALSE\),\s+COALESCE\(t\.assets_disabled_reason, ''\)\s+FROM teams t`).
			WithArgs(int64(7), service.DefaultTeamStorageQuotaMB, service.DefaultTeamMaxPersistentAssets).
			WillReturnRows(sqlmock.NewRows([]string{"level", "base_mb", "tier_mb", "max_persistent", "disabled", "reason"}).
				AddRow(2, 1024, 2048, 15, true, "compliance hold"))
		mock.ExpectQuery(`SELECT\s+COALESCE\(\(\s+SELECT SUM\(dai\.byte_size\)[\s\S]+FROM digital_assets da`).
			WithArgs(int64(7)).
			WillReturnRows(sqlmock.NewRows([]string{"used", "persistent_count"}).AddRow(int64(1024), 1))

		_, err = repo.PrepareDigitalAssetUpload(context.Background(), 10, "da_dh_team1", "plate_video", 1024)
		require.ErrorIs(t, err, service.ErrDigitalAssetSpaceDisabled)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("regular member cannot upload to team-owned asset", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		repo := NewTeamWorkspaceRepository(db, nil, nil)

		mock.ExpectQuery(`SELECT id, asset_type, owner_space, owner_user_id, owner_team_id\s+FROM digital_assets`).
			WithArgs("da_dh_team1").
			WillReturnRows(sqlmock.NewRows([]string{"id", "asset_type", "owner_space", "owner_user_id", "owner_team_id"}).
				AddRow(int64(71), "digital_human_plate", "team", nil, int64(7)))
		mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status`).
			WithArgs(int64(7), int64(42), false).
			WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
				AddRow(int64(900), int64(10), "active", "member", true))

		_, err = repo.PrepareDigitalAssetUpload(context.Background(), 42, "da_dh_team1", "plate_video", 1024)
		require.ErrorIs(t, err, service.ErrDigitalAssetForbidden)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}
