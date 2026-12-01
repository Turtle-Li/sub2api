//go:build integration

package repository

import (
	"database/sql"
	"io/fs"
	"net/url"
	"testing"
	"testing/fstest"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestGoodPutWanMigration296FreshAndUpgrade(t *testing.T) {
	t.Run("fresh chain", func(t *testing.T) {
		// TestMain applied the complete embedded migration chain to an empty DB.
		assertWanDurationConstraints(t, integrationDB)
	})
	t.Run("upgrade from 295", func(t *testing.T) {
		ctx := t.Context()
		name := "upgrade_295_" + uuid.New().String()[:8]
		_, err := integrationDB.ExecContext(ctx, `CREATE DATABASE `+pq.QuoteIdentifier(name))
		require.NoError(t, err)
		dsn, err := url.Parse(integrationDSN)
		require.NoError(t, err)
		dsn.Path = "/" + name
		db, err := sql.Open("postgres", dsn.String())
		require.NoError(t, err)
		t.Cleanup(func() { _ = db.Close() }) // Testcontainers removes the whole cluster.

		prior := fstest.MapFS{}
		files, err := fs.Glob(migrations.FS, "*.sql")
		require.NoError(t, err)
		for _, file := range files {
			if file[:3] <= "295" {
				body, err := migrations.FS.ReadFile(file)
				require.NoError(t, err)
				prior[file] = &fstest.MapFile{Data: body}
			}
		}
		require.NoError(t, applyMigrationsFS(ctx, db, prior))
		var last, check string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT MAX(filename) FROM schema_migrations`).Scan(&last))
		require.Equal(t, "295_workbuddy_video_jobs.sql", last)
		require.NoError(t, db.QueryRowContext(ctx, `SELECT pg_get_constraintdef(oid) FROM pg_constraint
			WHERE conrelid='goodput_video_jobs'::regclass AND conname='goodput_video_jobs_check1'`).Scan(&check))
		require.Contains(t, check, "billed_seconds >= 4")
		oldJob := uuid.NewString()
		require.NoError(t, insertWanMigrationFixture(t, db, oldJob, service.GoodPutH3Model, 5, 4))
		require.Error(t, insertWanMigrationFixture(t, db, uuid.NewString(), service.GoodPutWanVideoModel, 5, 2))

		require.NoError(t, ApplyMigrations(ctx, db))
		assertWanDurationConstraints(t, db)
		var seconds, billed int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT seconds,billed_seconds FROM goodput_video_jobs WHERE id=$1`, oldJob).Scan(&seconds, &billed))
		require.Equal(t, 5, seconds)
		require.Equal(t, 4, billed)
	})
}

func assertWanDurationConstraints(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := t.Context()
	var checks []string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT ARRAY(SELECT conname::text FROM pg_constraint
		WHERE conrelid='goodput_video_jobs'::regclass AND conname IN ('goodput_video_jobs_check1','goodput_video_jobs_billed_seconds_check'))`).Scan(pq.Array(&checks)))
	require.Equal(t, []string{"goodput_video_jobs_billed_seconds_check"}, checks)
	for _, n := range []int{2, 30} {
		id := uuid.NewString()
		require.NoError(t, insertWanMigrationFixture(t, db, id, service.GoodPutWanVideoModel, n, n))
		_, err := db.ExecContext(ctx, `DELETE FROM goodput_video_jobs WHERE id=$1`, id)
		require.NoError(t, err)
	}
	for _, bad := range []struct{ requested, billed int }{{1, 1}, {31, 30}, {4, 2}, {4, 5}} {
		model := service.GoodPutH3Model
		if bad.requested != 4 {
			model = service.GoodPutWanVideoModel
		}
		err := insertWanMigrationFixture(t, db, uuid.NewString(), model, bad.requested, bad.billed)
		var check *pq.Error
		require.ErrorAs(t, err, &check)
		require.Equal(t, pq.ErrorCode("23514"), check.Code)
	}
}

func insertWanMigrationFixture(t *testing.T, db *sql.DB, id, model string, seconds, billed int) error {
	t.Helper()
	_, err := db.ExecContext(t.Context(), `INSERT INTO goodput_video_jobs
		(id,user_id,api_key_id,group_id,account_id,model,seconds,billed_seconds,hold_amount,reference_amount,
		 rate_multiplier,currency,account_rate,account_quota_cost,account_quota_daily,account_quota_weekly,account_request_count,state)
		VALUES ($1,1,1,1,1,$2,$3,$4,1,1,1,'USD',1,0,false,false,0,'completed')`, id, model, seconds, billed)
	return err
}
