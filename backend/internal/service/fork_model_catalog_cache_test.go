package service

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

type catalogBlockingGroups struct {
	GroupRepository
	started, release chan struct{}
	calls            atomic.Int32
}

func (g *catalogBlockingGroups) ListActive(ctx context.Context) ([]Group, error) {
	if g.calls.Add(1) == 1 {
		close(g.started)
		select {
		case <-g.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, nil
}

func TestForkCatalogInvalidateDuringBuild(t *testing.T) {
	groups := &catalogBlockingGroups{started: make(chan struct{}), release: make(chan struct{})}
	s := &ForkModelCatalogService{groupRepo: groups}
	read := func() <-chan *PublicModelCatalog {
		done := make(chan *PublicModelCatalog, 1)
		go func() {
			c, err := s.GetCatalog(t.Context())
			if err != nil {
				t.Errorf("catalog: %v", err)
			}
			done <- c
		}()
		return done
	}
	first := read()
	<-groups.started
	s.InvalidateCache()
	var fresh *PublicModelCatalog
	select {
	case fresh = <-read():
	case <-time.After(3 * time.Second):
		t.Error("post-commit request joined stale build")
	}
	close(groups.release)
	require.NotSame(t, <-first, fresh)
	cached, err := s.GetCatalog(t.Context())
	require.NoError(t, err)
	require.Same(t, fresh, cached)
	require.EqualValues(t, 2, groups.calls.Load())
}

func TestForkCatalogRegistryFenceAndInvalidation(t *testing.T) {
	original := currentRegistry()
	defer activeRegistry.Store(original)
	s := &ForkModelCatalogService{}
	read := func() *PublicModelCatalog {
		got, err := s.GetCatalog(t.Context())
		require.NoError(t, err)
		return got
	}
	initial := read()
	require.Same(t, initial, read())
	changed := *original
	changed.id = "different-id"
	activeRegistry.Store(&changed)
	next := read()
	require.NotSame(t, initial, next)
	require.Same(t, next, read())
	rollback := changed
	rollback.version++
	activeRegistry.Store(&rollback)
	rebuilt := read()
	require.NotSame(t, next, rebuilt)
	s.InvalidateCache()
	require.NotSame(t, rebuilt, read())
}

func TestMediaPublishAndDispatchRefreshInvalidateBothPlazaCaches(t *testing.T) {
	resetCCVideoCatalogForTest(t)
	start := currentRegistry()
	defer installRegistry(start)
	catalog := &ForkModelCatalogService{}
	plaza := &ModelPlazaMediaService{}
	publish := &MediaPublishService{plazaMediaCache: plaza}
	publish.SetForkCatalogCache(catalog)
	warm := func() {
		plaza.cached = &cachedMediaPlazaBase{}
		_, err := catalog.GetCatalog(t.Context())
		require.NoError(t, err)
		require.NotNil(t, catalog.cached)
	}
	warm()
	publish.invalidatePostCommitCaches(t.Context(), 0, nil, "")
	require.Nil(t, catalog.cached)
	require.Nil(t, plaza.cached)
	warm()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	raw, err := json.Marshal(compiledSeed.payload)
	require.NoError(t, err)
	mock.ExpectQuery("SELECT active_revision_id,pointer_version").WillReturnRows(sqlmock.NewRows([]string{"id", "version"}).AddRow(seedRevision, start.version+1))
	mock.ExpectQuery("SELECT payload,sha256,required_capability").WithArgs(seedRevision).WillReturnRows(sqlmock.NewRows([]string{"payload", "hash", "cap"}).AddRow(raw, ccHash(compiledSeed.payload), compiledSeed.payload.RequiredCapability))
	require.NoError(t, NewDispatchRuntime(db, nil, nil, publish).refresh(t.Context()))
	require.NoError(t, mock.ExpectationsWereMet())
	require.Nil(t, catalog.cached)
	require.Nil(t, plaza.cached)
}
