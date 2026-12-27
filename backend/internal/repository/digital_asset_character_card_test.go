package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestCharacterCardUpdateDigitalAsset(t *testing.T) {
	for _, tc := range []struct {
		name    string
		spec    map[string]any
		owner   int64
		wantErr error
	}{
		{"rename leaves existing spec intact", nil, 11, nil},
		{"full replacement", map[string]any{"handle": " @阿 青 ", "gender": "FEMALE"}, 11, nil},
		{"unknown field", map[string]any{"storage_key": "private"}, 11, service.ErrDigitalAssetInvalid},
		{"team share cannot edit personal card", map[string]any{"handle": "Other"}, 12, service.ErrDigitalAssetForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			repo := NewTeamWorkspaceRepository(db, nil, nil)
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT id, owner_space, owner_user_id, owner_team_id, source_kind, source_ref_id, asset_type, name .*FOR UPDATE").
				WithArgs("da_cc_1").WillReturnRows(sqlmock.NewRows([]string{"id", "owner_space", "owner_user_id", "owner_team_id", "source_kind", "source_ref_id", "asset_type", "name"}).
				AddRow(1, "personal", tc.owner, nil, "native", nil, "character_card", "Old"))
			name := "New"
			if tc.wantErr != nil {
				mock.ExpectRollback()
			} else {
				var specArg any
				stored := []byte(`{"handle":"old","personality":"brave"}`)
				if tc.spec != nil {
					spec, err := service.NormalizeCharacterCardSpec(name, tc.spec)
					require.NoError(t, err)
					stored, err = json.Marshal(spec.Map())
					require.NoError(t, err)
					specArg = stored
				}
				mock.ExpectExec(`UPDATE digital_assets SET name = .*WHEN \$5::jsonb IS NULL THEN spec WHEN asset_type = 'character_card' THEN \$5::jsonb ELSE spec \|\| \$5::jsonb END`).
					WithArgs(1, name, nil, nil, specArg).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectCommit()
				now := time.Now()
				mock.ExpectQuery("SELECT .* FROM digital_assets da").WithArgs("da_cc_1").
					WillReturnRows(sqlmock.NewRows(make([]string, 21)).AddRow(1, "da_cc_1", "character_card", "personal", 11, "alice", nil, "", 11, "alice",
						name, "", []byte("[]"), "", "", "draft", "native", "", stored, now, now))
				mock.ExpectQuery("SELECT das.id, das.asset_id").WithArgs("{1}").WillReturnRows(sqlmock.NewRows([]string{"id"}))
				mock.ExpectQuery("SELECT id, asset_id, slot").WithArgs("{1}").WillReturnRows(sqlmock.NewRows([]string{"id"}))
			}
			a, err := repo.UpdateDigitalAsset(context.Background(), 11, "da_cc_1", service.DigitalAssetUpdate{Name: &name, Spec: tc.spec})
			require.ErrorIs(t, err, tc.wantErr)
			require.NoError(t, mock.ExpectationsWereMet())
			if tc.wantErr == nil {
				if tc.spec == nil {
					require.Equal(t, "old", a.Spec["handle"])
					require.Equal(t, "brave", a.Spec["personality"])
				} else {
					require.Equal(t, "阿青", a.Spec["handle"])
					require.Equal(t, "female", a.Spec["gender"])
					require.NotContains(t, a.Spec, "personality")
				}
			}
		})
	}
}

func TestCharacterCardListScopedBatch(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	repo := NewTeamWorkspaceRepository(db, nil, nil)
	for _, query := range []string{"INSERT INTO digital_assets", "UPDATE digital_assets da", "UPDATE digital_asset_shares das"} {
		mock.ExpectExec(query).WithArgs(11).WillReturnResult(sqlmock.NewResult(0, 0))
	}
	rows := sqlmock.NewRows(make([]string, 25))
	now := time.Now()
	for i, id := range []string{"da_cc_1", "da_cc_2"} {
		rows.AddRow(i+1, id, "character_card", "personal", 12, "alice", nil, "", 12, "alice", "A", "", []byte("[]"), "", "", "draft", "native", "",
			[]byte(`{"handle":"林","bound_voice_asset_id":"da_v_1","bound_voice_name":"hidden","bound_voice_id":"cv_secret"}`), now, now, "team_shared", 7, "Team", "")
	}
	mock.ExpectQuery(`da.asset_type = \$2 .*da.name ILIKE \$3 .*da.description ILIKE \$3 .*da.public_id ILIKE \$3 .*spec->>'handle'.*spec->>'role_title'.*da.owner_user_id <> \$1 ORDER BY .* LIMIT \$4 OFFSET \$5`).
		WithArgs(11, "character_card", "%林%", 50, 0).WillReturnRows(rows)
	mock.ExpectQuery("SELECT id, asset_id, slot").WithArgs("{1,2}").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	// A revoked voice grant must disappear from the generic asset and its bundle.
	mock.ExpectQuery(`FROM digital_asset_shares das .*das.revoked_at IS NULL .*da.asset_type IN .*da.public_id = ANY\(\$2::text\[\]\)`).
		WithArgs(11, `{"da_v_1"}`, 1, 0).WillReturnRows(sqlmock.NewRows(make([]string, 25)))
	items, err := repo.ListUsableDigitalAssets(context.Background(), 11, service.DigitalAssetListFilter{AssetType: "character_card", Query: "林", AccessScope: "team_shared", Limit: 50})
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
	require.Len(t, items, 2)
	for _, a := range items {
		require.False(t, a.CanManage)
		require.False(t, a.CanShare)
		require.NotContains(t, a.Spec, "bound_voice_id")
		require.NotContains(t, a.Spec, "bound_voice_asset_id")
		require.NotContains(t, a.Spec, "bound_voice_name")
		require.Equal(t, []string{"voice_inaccessible"}, a.CharacterCard.MissingBindings)
	}
}

func TestCharacterCardListEditorGrants(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	repo := NewTeamWorkspaceRepository(db, nil, nil)
	for _, query := range []string{"INSERT INTO digital_assets", "UPDATE digital_assets da", "UPDATE digital_asset_shares das"} {
		mock.ExpectExec(query).WithArgs(11).WillReturnResult(sqlmock.NewResult(0, 0))
	}
	rows := sqlmock.NewRows(make([]string, 25))
	now := time.Now()
	rows.AddRow(1, "da_cc_admin", "character_card", "team", nil, "", 7, "T", 11, "Alice", "A", "", []byte("[]"), "", "", "draft", "native", "", []byte("{}"), now, now, "team", 0, "", "admin")
	rows.AddRow(2, "da_cc_view", "character_card", "team", nil, "", 8, "U", 11, "Alice", "B", "", []byte("[]"), "", "", "draft", "native", "", []byte("{}"), now, now, "team", 0, "", "member")
	rows.AddRow(3, "da_cc_self", "character_card", "personal", 11, "Alice", nil, "", 11, "Alice", "C", "", []byte("[]"), "", "", "draft", "native", "", []byte("{}"), now, now, "personal", 0, "", "")
	mock.ExpectQuery("SELECT .*tm.role FROM team_members tm .*tm.status = 'active'.*AS card_team_role").WithArgs(11, "character_card", 50, 0).WillReturnRows(rows)
	mock.ExpectQuery("SELECT id, asset_id, slot").WithArgs("{1,2,3}").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery("SELECT das.id, das.asset_id").WithArgs("{3}").WillReturnRows(sqlmock.NewRows(make([]string, 8)).AddRow(42, 3, 7, "T", 11, "Alice", "use", now))
	items, err := repo.ListUsableDigitalAssets(context.Background(), 11, service.DigitalAssetListFilter{AssetType: "character_card", Limit: 50})
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
	require.Len(t, items, 3)
	require.True(t, items[0].CharacterCard.Asset.CanManage)
	require.False(t, items[0].CharacterCard.Asset.CanShare)
	require.False(t, items[1].CharacterCard.Asset.CanManage)
	require.True(t, items[2].CharacterCard.Asset.CanShare)
	require.Len(t, items[2].CharacterCard.Asset.Shares, 1)
	require.Equal(t, int64(7), items[2].CharacterCard.Asset.Shares[0].TeamID)
}
