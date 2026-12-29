package repository

import (
	"database/sql"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func libraryRepoMock(t *testing.T) (service.LibraryCommunityRepository, sqlmock.Sqlmock) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, m.ExpectationsWereMet()); _ = db.Close() })
	return NewLibraryCommunityRepository(db), m
}
func expectLibraryLock(m sqlmock.Sqlmock) {
	m.ExpectBegin()
	m.ExpectQuery("SELECT id FROM users WHERE id=.+ FOR UPDATE").WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
}
func TestLibraryCommunityQuotaAndDuplicate(t *testing.T) {
	for _, tc := range []struct {
		source string
		limit  int
	}{{"github", 10}, {"original", 5}} {
		r, m := libraryRepoMock(t)
		expectLibraryLock(m)
		m.ExpectQuery("SELECT count.*library_community_skills").WithArgs(7, tc.source, 0).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(tc.limit))
		m.ExpectRollback()
		require.ErrorIs(t, r.SaveSkill(t.Context(), 7, &service.LibraryCommunitySkill{SourceType: tc.source}, true), service.ErrLibraryCommunityQuota)
	}
	r, m := libraryRepoMock(t)
	expectLibraryLock(m)
	m.ExpectQuery("SELECT count.*library_community_skills").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	m.ExpectQuery("INSERT INTO library_community_skills").WillReturnError(&pq.Error{Code: "23505", Constraint: "uq_library_community_skills_active_github_repo"})
	m.ExpectRollback()
	require.ErrorIs(t, r.SaveSkill(t.Context(), 7, &service.LibraryCommunitySkill{SourceType: "github"}, true), service.ErrLibraryCommunityDuplicate)
}
func TestLibraryCommunityAttachmentBounds(t *testing.T) {
	for _, tc := range []struct{ count, total int }{{10, 10}, {1, 5<<20 - 1}} {
		r, m := libraryRepoMock(t)
		m.ExpectBegin()
		m.ExpectQuery("SELECT id,octet_length.*FOR UPDATE").WithArgs(7, "cskill:orig-abcdef").WillReturnRows(sqlmock.NewRows([]string{"id", "len"}).AddRow(3, 1))
		m.ExpectQuery("SELECT count.*sum.*library_community_skill_files").WithArgs(3).WillReturnRows(sqlmock.NewRows([]string{"count", "total"}).AddRow(tc.count, tc.total))
		m.ExpectRollback()
		require.ErrorIs(t, r.ChangeFile(t.Context(), 7, "cskill:orig-abcdef", &service.LibraryCommunityFile{Content: []byte("a")}, 0), service.ErrLibraryCommunitySize)
	}
}
func TestLibraryCommunityImportAndReorderRollback(t *testing.T) {
	r, m := libraryRepoMock(t)
	expectLibraryLock(m)
	m.ExpectExec("INSERT INTO library_user_favorites.*ON CONFLICT DO NOTHING").WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectQuery("SELECT count.*library_user_favorites").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(301))
	m.ExpectRollback()
	require.ErrorIs(t, r.UpdateFavorites(t.Context(), 7, []string{"skill:a"}, false), service.ErrLibraryFavoritesFull)
	m.ExpectBegin()
	m.ExpectExec("UPDATE library_collections.*user_id=").WithArgs(7, 42).WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectQuery("SELECT COUNT.*library_collection_items").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	m.ExpectExec("UPDATE library_collection_items SET position").WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectRollback()
	require.ErrorIs(t, r.ChangeItems(t.Context(), 7, 42, nil, false, []string{"skill:a", "skill:c"}), service.ErrLibraryCommunityChanged)
}
func TestLibraryCommunityCloneAndVisibility(t *testing.T) {
	r, m := libraryRepoMock(t)
	m.ExpectBegin()
	m.ExpectQuery("SELECT id .*visibility IN .* FOR SHARE").WithArgs("private").WillReturnError(sql.ErrNoRows)
	m.ExpectRollback()
	_, err := r.CloneCollection(t.Context(), 7, "private", "new")
	require.ErrorIs(t, err, service.ErrLibraryCommunityMissing)
	m.ExpectBegin()
	m.ExpectQuery("SELECT id .*visibility IN .* FOR SHARE").WithArgs("link").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(3))
	m.ExpectQuery("INSERT INTO library_collections.*RETURNING id").WithArgs(7, "new", 3).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(12))
	m.ExpectExec("INSERT INTO library_collection_items.*note,position").WithArgs(12, 3).WillReturnResult(sqlmock.NewResult(0, 4))
	m.ExpectCommit()
	id, err := r.CloneCollection(t.Context(), 7, "link", "new")
	require.NoError(t, err)
	require.EqualValues(t, 12, id)
	m.ExpectQuery("SELECT f.rel_path.*status<>'deleted'.*preview_token=.*status='approved'").WithArgs("", "wrong", 0, false, 11).WillReturnError(sql.ErrNoRows)
	_, err = r.File(t.Context(), "", 11, service.LibraryCommunityAccess{Token: "wrong"})
	require.ErrorIs(t, err, service.ErrLibraryCommunityMissing)
}
