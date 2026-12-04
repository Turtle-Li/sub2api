package migrations_test

import (
	"context"
	"sync"
	"testing"

	"github.com/Turtle-Li/sub2-ext/internal/migrations"
	"github.com/Turtle-Li/sub2-ext/internal/testpg"
	"github.com/stretchr/testify/require"
)

func TestEmbeddedMigrationPG(t *testing.T) {
	ctx := context.Background()
	pool := testpg.Open(t)
	var g sync.WaitGroup
	results := make(chan error, 3)
	for range 3 {
		g.Go(func() { results <- migrations.Apply(ctx, pool) })
	}
	g.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM ext_schema_migrations WHERE name='001_init_ext_infra.sql' AND length(sha256)=64`).Scan(&count))
	require.Equal(t, 1, count)
	for _, name := range []string{"ext_internal_nonces", "ext_outbox_jobs", "idx_ext_internal_nonces_expires_at", "idx_ext_outbox_jobs_pending", "idx_ext_outbox_jobs_age", "idx_ext_outbox_jobs_retry_age"} {
		var exists bool
		require.NoError(t, pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, name).Scan(&exists))
		require.True(t, exists, name)
	}
	_, err := pool.Exec(ctx, `UPDATE ext_schema_migrations SET sha256='tampered'`)
	require.NoError(t, err)
	require.ErrorContains(t, migrations.Apply(ctx, pool), "checksum mismatch")
}
