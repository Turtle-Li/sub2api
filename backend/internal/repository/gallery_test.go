package repository

import (
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGallerySourceRequiresCompletedOwner(t *testing.T) {
	for kind, pattern := range map[string]string{
		"video_job":     `video_studio_jobs WHERE user_id=\$1 AND id::text=\$2 AND state='completed'.*media_deleted_at IS NULL`,
		"image_job":     `batch_image_jobs j JOIN batch_image_items.*j.user_id=\$1 AND j.batch_id=\$2 AND j.status='completed'.*output_deleted_at IS NULL`,
		"canvas_export": `canvas_export_jobs WHERE user_id=\$1 AND id::text=\$2 AND status='completed'`,
		"digital_asset": `digital_assets a JOIN digital_asset_items.*a.owner_user_id=\$1 AND a.public_id=\$2 AND a.owner_space='personal' AND a.status='ready'.*v.media_sha256=i.sha256`,
	} {
		t.Run(kind, func(t *testing.T) {
			db, m, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			m.ExpectQuery(pattern).WithArgs(7, "asset").WillReturnError(sql.ErrNoRows)
			_, err = NewGalleryRepository(db).Source(t.Context(), 7, kind, "asset")
			require.ErrorIs(t, err, service.ErrGallerySource)
			require.NoError(t, m.ExpectationsWereMet())
		})
	}
}

func TestGalleryReportThresholdAndOwnership(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	repo := NewGalleryRepository(db)
	lock := func() {
		m.ExpectBegin()
		m.ExpectQuery("SELECT id,COALESCE.*FOR UPDATE").WithArgs("abc").WillReturnRows(sqlmock.NewRows([]string{"id", "user", "status", "source", "type", "url"}).AddRow(9, 7, "published", "image_job", "image", "url"))
	}
	for _, n := range []int64{0, 1} {
		lock()
		m.ExpectExec("INSERT INTO gallery_reports.*ON CONFLICT DO NOTHING").WithArgs(9, 2, "spam", "").WillReturnResult(sqlmock.NewResult(1, n))
		if n > 0 {
			m.ExpectQuery(`UPDATE gallery_items SET report_count=report_count\+1,status=CASE WHEN report_count\+1 >= \$2 THEN 'hidden_reported'`).WithArgs(9, 3).WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow("hidden_reported"))
		}
		m.ExpectCommit()
		item, err := repo.Mutate(t.Context(), "abc", service.GalleryMutation{Action: "report", Actor: 2, Reason: "spam", Threshold: 3})
		require.NoError(t, err)
		require.Equal(t, n > 0, item.Status == "hidden_reported")
	}
	lock()
	m.ExpectRollback()
	_, err = repo.Mutate(t.Context(), "abc", service.GalleryMutation{Action: "withdraw", Actor: 2})
	require.ErrorIs(t, err, service.ErrGalleryNotFound)
	require.NoError(t, m.ExpectationsWereMet())
}

func TestGalleryInsertDuplicateRollsBackAcceptance(t *testing.T) {
	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	m.ExpectBegin()
	m.ExpectQuery("SELECT id FROM users.*FOR UPDATE").WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	m.ExpectQuery("SELECT EXISTS.*gallery_user_bans.*gallery_guideline_acceptances").WithArgs(7, "v1").WillReturnRows(sqlmock.NewRows([]string{"banned", "accepted"}).AddRow(false, false))
	m.ExpectExec("INSERT INTO gallery_guideline_acceptances").WithArgs(7, "v1").WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectQuery("INSERT INTO gallery_items.*ON CONFLICT DO NOTHING RETURNING created_at").WillReturnError(sql.ErrNoRows)
	m.ExpectRollback()
	err = NewGalleryRepository(db).Insert(t.Context(), &service.GalleryItem{UserID: 7}, "v1", true)
	require.ErrorIs(t, err, service.ErrGalleryDuplicate)
	require.NoError(t, m.ExpectationsWereMet())
}

func TestGalleryR2SignedUploadAndDelete(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requirePath := "/gallery/community/public/images/gal_test.webp"
		if r.URL.Path != requirePath || !strings.Contains(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=fixture/") {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			if string(b) != "marked" || r.Header.Get("Content-Type") != "image/webp" {
				t.Error("wrong object")
			}
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Error(r.Method)
		}
		calls.Add(1)
	}))
	defer srv.Close()
	store, err := NewS3BackupStoreFactory()(t.Context(), &service.BackupS3Config{Endpoint: srv.URL, Region: "auto", Bucket: "gallery", AccessKeyID: "fixture", SecretAccessKey: "fixture", ForcePathStyle: true})
	require.NoError(t, err)
	file := t.TempDir() + "/public.webp"
	require.NoError(t, os.WriteFile(file, []byte("marked"), 0600))
	key := "community/public/images/gal_test.webp"
	_, err = store.UploadFile(t.Context(), key, file, "image/webp")
	require.NoError(t, err)
	require.NoError(t, store.Delete(t.Context(), key))
	// Verify UploadFileWithCacheControl forwards Cache-Control header to S3/R2.
	var receivedCacheControl string
	srvCC := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedCacheControl = r.Header.Get("Cache-Control")
		w.WriteHeader(http.StatusOK)
	}))
	defer srvCC.Close()
	storeCC, err := NewS3BackupStoreFactory()(t.Context(), &service.BackupS3Config{Endpoint: srvCC.URL, Region: "auto", Bucket: "gallery", AccessKeyID: "fixture", SecretAccessKey: "fixture", ForcePathStyle: true})
	require.NoError(t, err)
	s3Store, ok := storeCC.(*S3BackupStore)
	require.True(t, ok)
	_, err = s3Store.UploadFileWithCacheControl(t.Context(), key, file, "image/webp", "public, max-age=31536000, immutable")
	require.NoError(t, err)
	require.Equal(t, "public, max-age=31536000, immutable", receivedCacheControl)
}

func TestGalleryRankingSQLAndEngagementMutations(t *testing.T) {
	popularSQL := galleryOrderSQL("popular")
	require.Contains(t, popularSQL, "g.view_count*1 + g.like_count*6 + g.download_count*10 + g.remix_count*16")
	require.True(t, strings.HasPrefix(popularSQL, "(g.view_count*1 + g.like_count*6 + g.download_count*10 + g.remix_count*16) DESC"))

	recommendedSQL := galleryOrderSQL("recommended")
	require.Contains(t, recommendedSQL, "g.view_count*1 + g.like_count*6 + g.download_count*10 + g.remix_count*16")
	require.Contains(t, recommendedSQL, "POWER(GREATEST(0.0, EXTRACT(EPOCH FROM (now() - g.created_at)) / 86400.0) + 2.0, 1.15)")
	require.Equal(t, recommendedSQL, galleryOrderSQL(""))
	require.Equal(t, recommendedSQL, galleryOrderSQL("featured"))

	require.Equal(t, "g.created_at DESC,g.id DESC", galleryOrderSQL("latest"))

	db, m, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	repo := NewGalleryRepository(db)

	m.ExpectBegin()
	m.ExpectQuery("SELECT id,COALESCE.*FOR UPDATE").WithArgs("gal_1").WillReturnRows(
		sqlmock.NewRows([]string{"id", "user", "status", "source", "type", "url"}).AddRow(9, 0, "published", "official", "video", "url"),
	)
	m.ExpectQuery(`UPDATE gallery_items SET view_count=view_count\+1 WHERE id=\$1 RETURNING view_count`).WithArgs(9).WillReturnRows(
		sqlmock.NewRows([]string{"view_count"}).AddRow(12),
	)
	m.ExpectCommit()
	viewed, err := repo.Mutate(t.Context(), "gal_1", service.GalleryMutation{Action: "view"})
	require.NoError(t, err)
	require.Equal(t, int64(12), viewed.Views)

	m.ExpectBegin()
	m.ExpectQuery("SELECT id,COALESCE.*FOR UPDATE").WithArgs("gal_1").WillReturnRows(
		sqlmock.NewRows([]string{"id", "user", "status", "source", "type", "url"}).AddRow(9, 0, "published", "official", "video", "url"),
	)
	m.ExpectQuery(`UPDATE gallery_items SET download_count=download_count\+1 WHERE id=\$1 RETURNING download_count`).WithArgs(9).WillReturnRows(
		sqlmock.NewRows([]string{"download_count"}).AddRow(4),
	)
	m.ExpectCommit()
	downloaded, err := repo.Mutate(t.Context(), "gal_1", service.GalleryMutation{Action: "download"})
	require.NoError(t, err)
	require.Equal(t, int64(4), downloaded.Downloads)

	require.NoError(t, m.ExpectationsWereMet())
}
