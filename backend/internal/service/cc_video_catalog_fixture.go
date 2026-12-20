//go:build unit || integration

package service

import (
	"context"
	"database/sql"
	"time"
)

// InstallCCCatalogFixture supplies deterministic procurement data to external
// test packages. Integration tests also bootstrap the real registry pointer.
func InstallCCCatalogFixture(ctx context.Context, db *sql.DB) (func(), error) {
	if db != nil {
		if err := NewDispatchRuntime(db, nil, nil, &MediaPublishService{}).refresh(ctx); err != nil {
			return nil, err
		}
	}
	ccVideoCatalog.Lock()
	prev := ccVideoCatalog.snapshot
	ccVideoCatalog.snapshot = &ccCatalogSnapshot{SyncedAt: time.Now().UTC(), DefaultGroupRatio: 1, ActiveSKUs: currentRegistry().skus}
	ccVideoCatalog.Unlock()
	return func() { ccVideoCatalog.Lock(); ccVideoCatalog.snapshot = prev; ccVideoCatalog.Unlock() }, nil
}
