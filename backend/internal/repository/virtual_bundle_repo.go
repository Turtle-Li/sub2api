package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

var _ service.VirtualBundleStore = (*apiKeyRepository)(nil)

const bundleGraphLock int64 = 0x5355423242554e44 // one advisory transaction lock for all graph writers

type bundleRouteRevision struct{ group, revision int64 }
type bundleRouteCompileCache struct {
	mu      sync.Mutex
	entries map[bundleRouteRevision]*service.CompiledBundleRoutes
}

func (c *bundleRouteCompileCache) attach(graph *service.BundleGraph) {
	graph.Compiled = make(map[int64]*service.CompiledBundleRoutes, len(graph.Bundles))
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[bundleRouteRevision]*service.CompiledBundleRoutes{}
	}
	for id, b := range graph.Bundles {
		if b.Revision <= 0 {
			continue
		}
		key := bundleRouteRevision{id, b.Revision}
		compiled := c.entries[key]
		if compiled == nil {
			// Bound retained revisions; in-flight requests keep their immutable index.
			if len(c.entries) >= 128 {
				clear(c.entries)
			}
			compiled = service.CompileBundleRoutes(b.Published)
			c.entries[key] = compiled
		}
		graph.Compiled[id] = compiled
	}
}

func (r *apiKeyRepository) bundleTx(ctx context.Context, run func(*sql.Tx) error) error {
	db, ok := r.sql.(*sql.DB)
	if !ok || db == nil {
		return errors.New("bundle repository requires a database")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, bundleGraphLock); err != nil {
		return err
	}
	if err = run(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *apiKeyRepository) ReadBundleGraph(ctx context.Context, root int64, drafts bool) (service.BundleGraph, error) {
	db, ok := r.sql.(*sql.DB)
	if !ok || db == nil {
		return service.BundleGraph{}, errors.New("bundle repository requires a database")
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return service.BundleGraph{}, err
	}
	defer func() { _ = tx.Rollback() }()
	g, err := readBundleGraph(ctx, tx, root, drafts)
	if err != nil {
		return g, err
	}
	if err := tx.Commit(); err != nil {
		return g, err
	}
	if !drafts {
		r.bundleRoutes.attach(&g)
	}
	return g, nil
}

func readBundleGraph(ctx context.Context, tx *sql.Tx, root int64, drafts bool) (service.BundleGraph, error) {
	g := service.BundleGraph{Bundles: map[int64]*service.VirtualBundle{}, Groups: map[int64]*service.Group{}}
	err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT value='true' FROM settings WHERE key=$1),false),
		COALESCE((SELECT CASE value WHEN '3' THEN 3 ELSE 2 END FROM settings WHERE key=$2),2)`, service.SettingKeyVirtualBundleEnabled, service.SettingKeyVirtualBundleMaxDepth).Scan(&g.Enabled, &g.MaxDepth)
	if err != nil {
		return g, err
	}
	// UNION (not UNION ALL) remains bounded even if a damaged legacy graph
	// contains a cycle. Every read runs under one database snapshot.
	rows, err := tx.QueryContext(ctx, `WITH RECURSIVE reachable(id) AS (
		SELECT group_id FROM group_bundles WHERE $1=0 OR group_id=$1
		UNION SELECT r.target_group_id FROM reachable x JOIN group_bundles b ON b.group_id=x.id
		JOIN group_bundle_routes r ON r.bundle_group_id=b.group_id AND (r.revision=b.published_revision AND r.revision<>0 OR $2 AND r.revision=0)
	)
	SELECT g.id,g.name,COALESCE(g.description,''),g.is_exclusive,g.platform,g.subscription_type,
		CASE WHEN g.deleted_at IS NULL THEN g.status ELSE 'deleted' END,
		g.allow_image_generation,g.allow_batch_image_generation,g.allow_messages_dispatch,COALESCE(g.models_list_config,'{}'::jsonb),
		b.tier,b.template_code,b.state,b.published_revision,b.allow_team,b.updated_at,
		CASE WHEN $2 AND b.group_id IS NOT NULL THEN (SELECT COUNT(*) FROM api_keys k WHERE k.group_id=b.group_id AND k.status='active' AND k.deleted_at IS NULL AND (k.expires_at IS NULL OR k.expires_at>now())) ELSE 0 END
	FROM reachable x JOIN groups g ON g.id=x.id LEFT JOIN group_bundles b ON b.group_id=g.id`, root, drafts)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		group := &service.Group{}
		b := &service.VirtualBundle{Draft: []service.BundleRoute{}, Published: []service.BundleRoute{}, Capabilities: []string{}}
		var tier, code, state sql.NullString
		var revision sql.NullInt64
		var allowTeam sql.NullBool
		var updated sql.NullTime
		var acl []byte
		if err = rows.Scan(&group.ID, &group.Name, &group.Description, &group.IsExclusive, &group.Platform, &group.SubscriptionType, &group.Status, &group.AllowImageGeneration, &group.AllowBatchImageGeneration, &group.AllowMessagesDispatch, &acl,
			&tier, &code, &state, &revision, &allowTeam, &updated, &b.ActiveKeyCount); err != nil {
			_ = rows.Close()
			return g, err
		}
		if err = json.Unmarshal(acl, &group.ModelAllowlist); err != nil {
			_ = rows.Close()
			return g, err
		}
		g.Groups[group.ID] = group
		if !state.Valid {
			continue
		}
		b.GroupID, b.Name, b.Description, b.Exclusive = group.ID, group.Name, group.Description, group.IsExclusive
		b.Tier, b.TemplateCode, b.State, b.Revision, b.AllowTeam, b.UpdatedAt = tier.String, code.String, state.String, revision.Int64, allowTeam.Bool, updated.Time
		g.Bundles[group.ID] = b
	}
	if err = rows.Err(); err != nil {
		_ = rows.Close()
		return g, err
	}
	_ = rows.Close()
	if len(g.Bundles) == 0 {
		return g, nil
	}
	ids := make([]int64, 0, len(g.Bundles))
	for id := range g.Bundles {
		ids = append(ids, id)
	}
	rows, err = tx.QueryContext(ctx, `SELECT r.id,r.bundle_group_id,r.revision,r.slot_key,r.capability_domain,r.endpoint_scope,r.model_match_type,r.model_pattern,r.target_group_id,r.priority,r.enabled
		FROM group_bundle_routes r JOIN group_bundles b ON b.group_id=r.bundle_group_id
		WHERE r.bundle_group_id=ANY($1) AND (r.revision=b.published_revision AND r.revision<>0 OR $2 AND r.revision=0) ORDER BY r.priority,r.id`, pq.Array(ids), drafts)
	if err != nil {
		return g, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, rev int64
		var route service.BundleRoute
		if err = rows.Scan(&route.ID, &id, &rev, &route.SlotKey, &route.Capability, &route.Endpoint, &route.MatchType, &route.Pattern, &route.TargetID, &route.Priority, &route.Enabled); err != nil {
			return g, err
		}
		b := g.Bundles[id]
		if rev == 0 {
			b.Draft = append(b.Draft, route)
		} else {
			b.Published = append(b.Published, route)
		}
	}
	if err = rows.Err(); err != nil {
		return g, err
	}
	for id, b := range g.Bundles {
		b.DraftCount, b.PublishedCount = len(b.Draft), len(b.Published)
		b.HasUnpublishedChanges = drafts && !slices.EqualFunc(b.Draft, b.Published, func(a, b service.BundleRoute) bool { a.ID, b.ID = 0, 0; return a == b })
		b.Capabilities = g.DeclaredCapabilities(id, b.Revision == 0)
	}
	return g, nil
}

func (r *apiKeyRepository) WriteBundle(ctx context.Context, id int64, in service.VirtualBundleWrite) (*service.VirtualBundle, error) {
	if err := in.Validate(id == 0); err != nil {
		return nil, err
	}
	var result *service.VirtualBundle
	err := r.bundleTx(ctx, func(tx *sql.Tx) error {
		if id == 0 {
			if err := tx.QueryRowContext(ctx, `INSERT INTO groups(name,description,is_exclusive,platform,subscription_type) VALUES($1,COALESCE($2,''),COALESCE($3,false),'openai','standard') RETURNING id`, strings.TrimSpace(*in.Name), in.Description, in.Exclusive).Scan(&id); err != nil {
				return bundleWriteError(err)
			}
			defaultTier := "scenario_l2"
			if in.TemplateCode != nil {
				for _, template := range service.BundleTemplates() {
					if template.Code == *in.TemplateCode {
						defaultTier = template.Tier
						break
					}
				}
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO group_bundles(group_id,tier,template_code,allow_team) VALUES($1,COALESCE($2,$3),COALESCE($4,''),COALESCE($5,true))`, id, in.Tier, defaultTier, in.TemplateCode, in.AllowTeam); err != nil {
				return err
			}
		} else {
			receipt, err := tx.ExecContext(ctx, `UPDATE group_bundles SET tier=COALESCE($2,tier),template_code=COALESCE($3,template_code),allow_team=COALESCE($4,allow_team),updated_at=clock_timestamp() WHERE group_id=$1 AND updated_at=$5`, id, in.Tier, in.TemplateCode, in.AllowTeam, in.ExpectedUpdatedAt)
			if err != nil {
				return err
			}
			n, err := receipt.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				return service.ErrBundleConflict
			}
			if _, err = tx.ExecContext(ctx, `UPDATE groups SET name=COALESCE($2,name),description=COALESCE($3,description),is_exclusive=COALESCE($4,is_exclusive),updated_at=clock_timestamp() WHERE id=$1 AND deleted_at IS NULL`, id, in.Name, in.Description, in.Exclusive); err != nil {
				return bundleWriteError(err)
			}
		}
		if in.Routes != nil {
			if _, err := tx.ExecContext(ctx, `DELETE FROM group_bundle_routes WHERE bundle_group_id=$1 AND revision=0`, id); err != nil {
				return err
			}
			for _, route := range *in.Routes {
				if id == route.TargetID {
					return service.ErrBundleCycle
				}
				_, err := tx.ExecContext(ctx, `INSERT INTO group_bundle_routes(bundle_group_id,slot_key,capability_domain,endpoint_scope,model_match_type,model_pattern,target_group_id,priority,enabled) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, route.SlotKey, route.Capability, route.Endpoint, route.MatchType, route.Pattern, route.TargetID, route.Priority, route.Enabled)
				if err != nil {
					return bundleWriteError(err)
				}
			}
		}
		graph, err := readBundleGraph(ctx, tx, 0, true)
		if err != nil {
			return err
		}
		if err = graph.ValidateDrafts(); err != nil {
			return err
		}
		if err = graph.Validate(id, true); err != nil {
			return err
		}
		if in.PublishImmediately {
			if err = publishBundle(ctx, tx, graph, id); err != nil {
				return err
			}
		}
		if err = refreshBundleAncestors(ctx, tx, id); err != nil {
			return err
		}
		graph, err = readBundleGraph(ctx, tx, id, true)
		result = graph.Bundles[id]
		return err
	})
	return result, err
}

func bundleWriteError(err error) error {
	var dbErr *pq.Error
	if errors.As(err, &dbErr) {
		switch string(dbErr.Code) {
		case "23503", "23505", "23514", "22001":
			return service.ErrBundleInvalid
		case "40001", "40P01":
			return service.ErrBundleConflict
		}
	}
	return err
}

func publishBundle(ctx context.Context, tx *sql.Tx, graph service.BundleGraph, id int64) error {
	b := graph.Bundles[id]
	if b == nil {
		return service.ErrBundleNotFound
	}
	if err := graph.Validate(id, true); err != nil {
		return err
	}
	active := false
	for _, route := range b.Draft {
		if !route.Enabled {
			continue
		}
		g := graph.Groups[route.TargetID]
		child := graph.Bundles[route.TargetID]
		if g == nil || !g.IsActive() || child != nil && child.State != "published" {
			return service.ErrBundleNoRoute
		}
		active = true
	}
	if !active {
		return service.ErrBundleNoRoute
	}
	next := b.Revision + 1
	if _, err := tx.ExecContext(ctx, `INSERT INTO group_bundle_routes(bundle_group_id,revision,slot_key,capability_domain,endpoint_scope,model_match_type,model_pattern,target_group_id,priority,enabled)
		SELECT bundle_group_id,$2,slot_key,capability_domain,endpoint_scope,model_match_type,model_pattern,target_group_id,priority,enabled FROM group_bundle_routes WHERE bundle_group_id=$1 AND revision=0 ORDER BY priority,id`, id, next); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE group_bundles SET published_revision=$2,state='published',published_at=clock_timestamp(),updated_at=clock_timestamp() WHERE group_id=$1`, id, next)
	return err
}

func refreshBundleAncestors(ctx context.Context, tx *sql.Tx, id int64) error {
	graph, err := readBundleGraph(ctx, tx, 0, false)
	if err != nil {
		return err
	}
	for _, owner := range append([]int64{id}, graph.Ancestors(id)...) {
		values, _ := json.Marshal(graph.DeclaredCapabilities(owner, false))
		if _, err := tx.ExecContext(ctx, `UPDATE group_bundles SET capabilities_cache=$2::jsonb WHERE group_id=$1`, owner, string(values)); err != nil {
			return err
		}
	}
	return nil
}

func (r *apiKeyRepository) PublishBundle(ctx context.Context, id int64) (*service.VirtualBundle, error) {
	return r.changeBundle(ctx, id, func(tx *sql.Tx, g service.BundleGraph) error { return publishBundle(ctx, tx, g, id) })
}

func (r *apiKeyRepository) SetBundleState(ctx context.Context, id int64, state string) (*service.VirtualBundle, error) {
	if state != "published" && state != "disabled" {
		return nil, service.ErrBundleInvalid
	}
	return r.changeBundle(ctx, id, func(tx *sql.Tx, g service.BundleGraph) error {
		if state == "published" {
			if g.Bundles[id].Revision == 0 {
				return service.ErrBundleNoRoute
			}
			if err := g.Validate(id, false); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE group_bundles SET state=$2,updated_at=clock_timestamp() WHERE group_id=$1`, id, state)
		return err
	})
}

func (r *apiKeyRepository) changeBundle(ctx context.Context, id int64, fn func(*sql.Tx, service.BundleGraph) error) (*service.VirtualBundle, error) {
	var out *service.VirtualBundle
	err := r.bundleTx(ctx, func(tx *sql.Tx) error {
		g, err := readBundleGraph(ctx, tx, 0, true)
		if err != nil {
			return err
		}
		if g.Bundles[id] == nil {
			return service.ErrBundleNotFound
		}
		if err = fn(tx, g); err != nil {
			return err
		}
		if err = refreshBundleAncestors(ctx, tx, id); err != nil {
			return err
		}
		g, err = readBundleGraph(ctx, tx, id, true)
		out = g.Bundles[id]
		return err
	})
	return out, err
}

func (r *apiKeyRepository) DeleteBundle(ctx context.Context, id int64) error {
	return r.bundleTx(ctx, func(tx *sql.Tx) error {
		var locked int64
		if err := tx.QueryRowContext(ctx, `SELECT group_id FROM group_bundles WHERE group_id=$1 FOR UPDATE`, id).Scan(&locked); errors.Is(err, sql.ErrNoRows) {
			return service.ErrBundleNotFound
		} else if err != nil {
			return err
		}
		var inUse bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM api_keys WHERE group_id=$1 AND status='active' AND deleted_at IS NULL AND (expires_at IS NULL OR expires_at>now()))
			OR EXISTS(SELECT FROM group_bundle_routes r JOIN group_bundles b ON b.group_id=r.bundle_group_id
			    WHERE r.target_group_id=$1 AND r.revision IN (0,b.published_revision))`, id).Scan(&inUse); err != nil {
			return err
		}
		if inUse {
			return service.ErrBundleInUse
		}
		if _, err := tx.ExecContext(ctx, `UPDATE groups SET deleted_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=$1`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM group_bundles WHERE group_id=$1`, id)
		return err
	})
}

func (r *apiKeyRepository) BundleBatchJobRoutes(ctx context.Context, user, key, entry int64) ([]service.BundleBatchJobRoute, error) {
	if user <= 0 || key <= 0 || entry <= 0 {
		return nil, service.ErrBundleNoRoute
	}
	db, ok := r.sql.(*sql.DB)
	if !ok {
		return nil, service.ErrBundleNoRoute
	}
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT execution_group_id,model FROM batch_image_jobs
		WHERE user_id=$1 AND api_key_id=$2 AND entry_group_id=$3 AND user_deleted_at IS NULL AND execution_group_id IS NOT NULL`, user, key, entry)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var routes []service.BundleBatchJobRoute
	for rows.Next() {
		var route service.BundleBatchJobRoute
		if err := rows.Scan(&route.LeafGroupID, &route.Model); err != nil {
			return nil, err
		}
		routes = append(routes, route)
	}
	return routes, rows.Err()
}

func (r *apiKeyRepository) BundleMediaOwner(ctx context.Context, user, key, entry int64, scope, publicID string) (int64, string, error) {
	if user <= 0 || key <= 0 || entry <= 0 || publicID == "" {
		return 0, "", service.ErrBundleNoRoute
	}
	db, ok := r.sql.(*sql.DB)
	if !ok {
		return 0, "", service.ErrBundleNoRoute
	}
	var leaf int64
	var model string
	if scope == "images_batch" {
		err := db.QueryRowContext(ctx, `SELECT execution_group_id,model FROM batch_image_jobs WHERE batch_id=$1 AND user_id=$2 AND api_key_id=$3 AND entry_group_id=$4 AND execution_group_id IS NOT NULL`, publicID, user, key, entry).Scan(&leaf, &model)
		if errors.Is(err, sql.ErrNoRows) {
			err = service.ErrBundleNoRoute
		}
		return leaf, model, err
	}
	if scope != "videos" {
		return 0, "", service.ErrBundleNoRoute
	}
	parts := []string{}
	for _, table := range []videoJobTable{goodPutVideoTable, hiAPIVideoTable, museStudioVideoTable, workBuddyVideoTable, ccVideoTable} {
		parts = append(parts, fmt.Sprintf(`SELECT group_id,model FROM %s WHERE public_id=$1 AND user_id=$2 AND api_key_id=$3 AND entry_group_id=$4`, table))
	}
	rows, err := db.QueryContext(ctx, strings.Join(parts, " UNION ALL "), publicID, user, key, entry)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err = rows.Err(); err != nil {
			return 0, "", err
		}
		return 0, "", service.ErrBundleNoRoute
	}
	if err = rows.Scan(&leaf, &model); err != nil {
		return 0, "", err
	}
	if rows.Next() {
		return 0, "", service.ErrBundleNoRoute
	}
	return leaf, model, rows.Err()
}
