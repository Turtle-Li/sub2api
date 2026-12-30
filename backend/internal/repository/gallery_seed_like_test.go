package repository

import (
	"database/sql"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGalleryLikePreservesSeedLikeCount(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := NewGalleryRepository(db)
	m.ExpectBegin()
	m.ExpectQuery("SELECT id,COALESCE.*FOR UPDATE").WithArgs("gal_1").
		WillReturnRows(sqlmock.NewRows([]string{"id", "user", "status", "source", "type", "url"}).
			AddRow(9, 7, "published", "image_job", "image", "url"))
	m.ExpectExec("DELETE FROM gallery_likes WHERE item_id=\\$1 AND user_id=\\$2").WithArgs(9, 2).
		WillReturnResult(sqlmock.NewResult(0, 0))
	m.ExpectExec("INSERT INTO gallery_likes\\(item_id,user_id\\) VALUES\\(\\$1,\\$2\\)").WithArgs(9, 2).
		WillReturnResult(sqlmock.NewResult(1, 1))
	m.ExpectQuery(`UPDATE gallery_items SET like_count=seed_like_count\+\(SELECT count\(\*\) FROM gallery_likes WHERE item_id=\$1\)`).
		WithArgs(9).
		WillReturnRows(sqlmock.NewRows([]string{"like_count"}).AddRow(6))
	m.ExpectCommit()

	item, err := repo.Mutate(t.Context(), "gal_1", service.GalleryMutation{Action: "like", Actor: 2})
	require.NoError(t, err)
	require.True(t, item.Liked)
	require.EqualValues(t, 6, item.Likes)
	require.NoError(t, m.ExpectationsWereMet())
}

func TestGalleryApplySeedLikeGuardsAndIdempotency(t *testing.T) {
	limits := service.GallerySeedLikeLimits{DailyCap: 10, PerItemCap: 5}
	input := service.GallerySeedLikeInput{
		IdempotencyKey: "galbot:v1:gal_1:s1",
		Delta:          1,
		QualityTier:    "A",
		QualityScore:   86,
		Reason:         "strong composition",
		BotActor:       "gallery-auto-like",
	}

	t.Run("success", func(t *testing.T) {
		db, m, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		m.ExpectBegin()
		m.ExpectExec("SELECT pg_advisory_xact_lock").WillReturnResult(sqlmock.NewResult(0, 0))
		m.ExpectQuery("SELECT id, status, report_count, like_count, seed_like_count FROM gallery_items WHERE public_id = \\$1 FOR UPDATE").
			WithArgs("gal_1").
			WillReturnRows(sqlmock.NewRows([]string{"id", "status", "report_count", "like_count", "seed_like_count"}).
				AddRow(11, "published", 0, 2, 0))
		m.ExpectQuery("SELECT COALESCE\\(SUM\\(delta\\), 0\\) FROM gallery_bot_like_events").
			WillReturnRows(sqlmock.NewRows([]string{"sum"}).AddRow(3))
		m.ExpectQuery("SELECT item_id FROM gallery_bot_like_events WHERE idempotency_key = \\$1").
			WithArgs(input.IdempotencyKey).
			WillReturnError(sql.ErrNoRows)
		m.ExpectExec("INSERT INTO gallery_bot_like_events").
			WithArgs(int64(11), input.IdempotencyKey, 1, "A", 86, "strong composition", "gallery-auto-like").
			WillReturnResult(sqlmock.NewResult(1, 1))
		m.ExpectQuery("UPDATE gallery_items\\s+SET seed_like_count = seed_like_count \\+ \\$2").
			WithArgs(int64(11), 1).
			WillReturnRows(sqlmock.NewRows([]string{"like_count", "seed_like_count"}).AddRow(3, 1))
		m.ExpectCommit()

		res, err := NewGalleryRepository(db).ApplySeedLike(t.Context(), "gal_1", input, limits)
		require.NoError(t, err)
		require.True(t, res.Applied)
		require.False(t, res.Duplicate)
		require.EqualValues(t, 3, res.LikeCount)
		require.EqualValues(t, 1, res.SeedLikeCount)
		require.EqualValues(t, 2, res.RealLikeCount)
		require.EqualValues(t, 4, res.TodaySeedLikes)
		require.NoError(t, m.ExpectationsWereMet())
	})

	t.Run("duplicate same item is idempotent", func(t *testing.T) {
		db, m, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		m.ExpectBegin()
		m.ExpectExec("SELECT pg_advisory_xact_lock").WillReturnResult(sqlmock.NewResult(0, 0))
		m.ExpectQuery("SELECT id, status, report_count, like_count, seed_like_count FROM gallery_items").
			WithArgs("gal_1").
			WillReturnRows(sqlmock.NewRows([]string{"id", "status", "report_count", "like_count", "seed_like_count"}).
				AddRow(11, "published", 0, 3, 1))
		m.ExpectQuery("SELECT COALESCE\\(SUM\\(delta\\), 0\\) FROM gallery_bot_like_events").
			WillReturnRows(sqlmock.NewRows([]string{"sum"}).AddRow(4))
		m.ExpectQuery("SELECT item_id FROM gallery_bot_like_events WHERE idempotency_key = \\$1").
			WithArgs(input.IdempotencyKey).
			WillReturnRows(sqlmock.NewRows([]string{"item_id"}).AddRow(11))
		m.ExpectCommit()

		res, err := NewGalleryRepository(db).ApplySeedLike(t.Context(), "gal_1", input, limits)
		require.NoError(t, err)
		require.False(t, res.Applied)
		require.True(t, res.Duplicate)
		require.EqualValues(t, 3, res.LikeCount)
		require.EqualValues(t, 1, res.SeedLikeCount)
		require.NoError(t, m.ExpectationsWereMet())
	})

	t.Run("reported item is ineligible", func(t *testing.T) {
		db, m, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()

		m.ExpectBegin()
		m.ExpectExec("SELECT pg_advisory_xact_lock").WillReturnResult(sqlmock.NewResult(0, 0))
		m.ExpectQuery("SELECT id, status, report_count, like_count, seed_like_count FROM gallery_items").
			WithArgs("gal_1").
			WillReturnRows(sqlmock.NewRows([]string{"id", "status", "report_count", "like_count", "seed_like_count"}).
				AddRow(11, "published", 1, 2, 0))
		m.ExpectQuery("SELECT COALESCE\\(SUM\\(delta\\), 0\\) FROM gallery_bot_like_events").
			WillReturnRows(sqlmock.NewRows([]string{"sum"}).AddRow(0))
		m.ExpectQuery("SELECT item_id FROM gallery_bot_like_events WHERE idempotency_key = \\$1").
			WithArgs(input.IdempotencyKey).
			WillReturnError(sql.ErrNoRows)
		m.ExpectRollback()

		_, err = NewGalleryRepository(db).ApplySeedLike(t.Context(), "gal_1", input, limits)
		require.ErrorIs(t, err, service.ErrGallerySeedLikeIneligible)
		require.NoError(t, m.ExpectationsWereMet())
	})

	t.Run("item cap and daily cap enforced", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			seedCount int64
			todaySum  int64
			wantErr   error
		}{
			{name: "item cap", seedCount: 5, todaySum: 2, wantErr: service.ErrGallerySeedLikeItemCap},
			{name: "daily cap", seedCount: 1, todaySum: 10, wantErr: service.ErrGallerySeedLikeDailyCap},
		} {
			t.Run(tc.name, func(t *testing.T) {
				db, m, err := sqlmock.New()
				require.NoError(t, err)
				defer func() { _ = db.Close() }()

				m.ExpectBegin()
				m.ExpectExec("SELECT pg_advisory_xact_lock").WillReturnResult(sqlmock.NewResult(0, 0))
				m.ExpectQuery("SELECT id, status, report_count, like_count, seed_like_count FROM gallery_items").
					WithArgs("gal_1").
					WillReturnRows(sqlmock.NewRows([]string{"id", "status", "report_count", "like_count", "seed_like_count"}).
						AddRow(11, "published", 0, tc.seedCount, tc.seedCount))
				m.ExpectQuery("SELECT COALESCE\\(SUM\\(delta\\), 0\\) FROM gallery_bot_like_events").
					WillReturnRows(sqlmock.NewRows([]string{"sum"}).AddRow(tc.todaySum))
				m.ExpectQuery("SELECT item_id FROM gallery_bot_like_events WHERE idempotency_key = \\$1").
					WithArgs(input.IdempotencyKey).
					WillReturnError(sql.ErrNoRows)
				m.ExpectRollback()

				_, err = NewGalleryRepository(db).ApplySeedLike(t.Context(), "gal_1", input, limits)
				require.ErrorIs(t, err, tc.wantErr)
				require.NoError(t, m.ExpectationsWereMet())
			})
		}
	})
}

func TestGalleryResetSeedLikePreservesRealLikes(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	m.ExpectBegin()
	m.ExpectQuery("SELECT id, like_count, seed_like_count FROM gallery_items WHERE public_id = \\$1 FOR UPDATE").
		WithArgs("gal_1").
		WillReturnRows(sqlmock.NewRows([]string{"id", "like_count", "seed_like_count"}).AddRow(11, 9, 6))
	m.ExpectExec("INSERT INTO gallery_bot_like_events").
		WithArgs(int64(11), sqlmock.AnyArg(), int64(-6), "rollback", "ops").
		WillReturnResult(sqlmock.NewResult(1, 1))
	m.ExpectQuery("UPDATE gallery_items\\s+SET seed_like_count = 0").
		WithArgs(int64(11)).
		WillReturnRows(sqlmock.NewRows([]string{"like_count"}).AddRow(3))
	m.ExpectCommit()

	res, err := NewGalleryRepository(db).ResetSeedLike(t.Context(), "gal_1", "rollback", "ops")
	require.NoError(t, err)
	require.True(t, res.Reset)
	require.EqualValues(t, 6, res.ClearedDelta)
	require.EqualValues(t, 3, res.LikeCount)
	require.EqualValues(t, 0, res.SeedLikeCount)
	require.EqualValues(t, 3, res.RealLikeCount)
	require.NoError(t, m.ExpectationsWereMet())
}
