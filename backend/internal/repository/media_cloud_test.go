package repository

import (
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestMediaCloudExpiryProtectsUnsettledDigitalHumanArchives(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	ctx := t.Context()
	_, err = db.ExecContext(ctx, `
		CREATE TABLE video_studio_jobs (user_id INTEGER, id TEXT, media_size_bytes INTEGER, created_at TIMESTAMP,
			media_object_key TEXT, poster_object_key TEXT, media_deleted_at TIMESTAMP, media_expires_at TIMESTAMP);
		CREATE TABLE cc_video_jobs (user_id INTEGER, studio_request_id TEXT, state TEXT);
		CREATE TABLE digital_human_video_jobs (user_id INTEGER, id TEXT, studio_request_id TEXT, state TEXT);
		INSERT INTO digital_human_video_jobs VALUES
			(7,'direct',NULL,'submitting'),(7,'dh1','studio','pending'),(7,'dh2','reviewing','review'),
			(7,'finished',NULL,'completed'),(7,'dh3','settled','failed'),(8,'dh4','unrelated','pending');
		INSERT INTO cc_video_jobs VALUES (7,'cc','review')`)
	require.NoError(t, err)
	now := time.Now().UTC()
	for _, id := range []string{"direct", "studio", "reviewing", "finished", "settled", "unrelated", "cc"} {
		_, err = db.ExecContext(ctx, "INSERT INTO video_studio_jobs VALUES (7,?,10,?,?,NULL,NULL,?)", id, now, "video/"+id, now.Add(-time.Hour))
		require.NoError(t, err)
	}
	store := NewMediaCloudRepository(db)
	check := func(want ...string) {
		t.Helper()
		assets, err := store.ListExpiredVideoArchives(ctx, now, 100)
		require.NoError(t, err)
		var ids []string
		for _, a := range assets {
			ids = append(ids, a.ID)
		}
		require.ElementsMatch(t, want, ids)
	}
	check("finished", "settled", "unrelated")
	_, err = db.ExecContext(ctx, "UPDATE digital_human_video_jobs SET state='completed' WHERE id IN ('direct','dh2')")
	require.NoError(t, err)
	check("direct", "reviewing", "finished", "settled", "unrelated")
}
