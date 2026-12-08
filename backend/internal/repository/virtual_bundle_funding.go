package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func lockBundleFunding(ctx context.Context, q teamQueryer, keyID int64, d service.ResolvedBundleDecision, team bool) error {
	if tx, ok := q.(*sql.Tx); ok {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared($1)`, bundleGraphLock); err != nil {
			return err
		}
	}
	var raw []byte
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(models_list_config,'{}'::jsonb) FROM groups
	  WHERE id=$1 AND status='active' AND deleted_at IS NULL FOR SHARE`, d.LeafGroupID).Scan(&raw); errors.Is(err, sql.ErrNoRows) {
		return service.ErrBundleNoRoute
	} else if err != nil {
		return err
	}
	var acl service.GroupModelAllowlist
	if err := json.Unmarshal(raw, &acl); err != nil {
		return err
	}
	if !acl.Allows(d.Model) {
		return service.ErrBundleNoRoute
	}
	var routes, revisions []int64
	for _, step := range d.Chain {
		if step.IsBundle {
			routes = append(routes, step.RouteID)
			revisions = append(revisions, step.Revision)
		}
	}
	var allowed bool
	err := q.QueryRowContext(ctx, `SELECT virtual_bundle_path_authorized($1,$2,$3,$4,$5,$6,$7,$8,$9)`, d.EntryGroupID, d.LeafGroupID, keyID, pq.Array(routes), pq.Array(revisions), d.Endpoint.Capability, d.Endpoint.Scope, d.Model, team).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return service.ErrBundleNoRoute
	}
	return nil
}
