package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func closeVideoCatalogueRows(rows *sql.Rows, result *error) {
	if err := rows.Close(); err != nil {
		*result = errors.Join(*result, err)
	}
}

// The card is already built when this read starts (migration 303). The caller,
// grant and override below are live joins, never part of the shared card.
func (r *apiKeyRepository) VideoStudioCatalogueGroups(ctx context.Context, user, bound int64, shared []int64) (groups []service.VideoStudioCatalogueGroup, retErr error) {
	snapshot := r.videoDirectory.snapshot()
	rows, err := r.sql.QueryContext(ctx, `SELECT d.group_id,d.revision,
   CASE WHEN d.revision IS DISTINCT FROM ($4::jsonb->>d.group_id::text)::bigint THEN d.card END,
   u.restrict_public_groups, a.group_id IS NOT NULL, rate.rate_multiplier
 FROM video_studio_price_directory d JOIN users u ON u.id=$1 AND u.status='active' AND u.deleted_at IS NULL
 LEFT JOIN user_allowed_groups a ON a.user_id=u.id AND a.group_id=d.group_id
 LEFT JOIN user_group_rate_multipliers rate ON rate.user_id=u.id AND rate.group_id=d.group_id
 WHERE ($2::bigint=0 OR d.group_id=$2) AND (a.group_id IS NOT NULL OR
       (NOT u.restrict_public_groups AND (NOT (d.card->>'is_exclusive')::boolean OR d.group_id=ANY($3::bigint[]))))
 ORDER BY CASE WHEN a.group_id IS NULL AND (d.card->>'is_exclusive')::boolean THEN array_position($3::bigint[],d.group_id) ELSE 0 END,
          (d.card->>'sort_order')::integer,d.group_id`, user, bound, pq.Array(shared), snapshot.versions)
	if err != nil {
		return nil, err
	}
	defer closeVideoCatalogueRows(rows, &retErr)
	for rows.Next() {
		var raw []byte
		var id, rev int64
		var row service.VideoStudioCatalogueGroup
		if err := rows.Scan(&id, &rev, &raw, &row.Restricted, &row.Allowed, &row.UserRate); err != nil {
			return nil, err
		}
		row.Group, err = r.videoDirectory.resolve(snapshot, id, rev, raw)
		if err != nil {
			return nil, err
		}
		groups = append(groups, row)
	}
	return groups, rows.Err()
}

// SQL uses this exact Unicode White_Space set instead of the database locale's
// POSIX space class, so its boolean agrees with strings.TrimSpace at dispatch.
const videoCredentialSpace = "\t\n\v\f\r \u0085\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000"

// No proxy, secondary groups, tokens or usable key material are fetched. Quota
// fields are request-local inputs to the ordinary Account.IsSchedulable gate.
func (r *accountRepository) VideoStudioCatalogueAccounts(ctx context.Context, groups []int64) (out map[int64][]service.VideoStudioCatalogueAccount, retErr error) {
	return videoCatalogueAccounts(ctx, r.sql, groups, false)
}

// Dispatch uses the same read projection and account locks as a CC reservation.
func (r *accountRepository) DispatchCatalogueAccounts(ctx context.Context, tx *sql.Tx, ids []int64) (map[int64][]service.VideoStudioCatalogueAccount, error) {
	if tx != nil {
		return videoCatalogueAccounts(ctx, tx, ids, true)
	}
	return r.VideoStudioCatalogueAccounts(ctx, ids)
}
func videoCatalogueAccounts(ctx context.Context, db sqlQueryer, groups []int64, lock bool) (out map[int64][]service.VideoStudioCatalogueAccount, retErr error) {
	query := `SELECT ag.group_id,a.id,a.parent_account_id,jsonb_build_object('base_url',
      CASE WHEN jsonb_typeof(a.credentials->'base_url') IN ('string','number') THEN a.credentials->'base_url' END,
      'openai_capabilities',a.credentials->'openai_capabilities','model_mapping',a.credentials->'model_mapping',
      'cc_sku_policy',a.credentials->'cc_sku_policy'),
      COALESCE(jsonb_typeof(a.credentials->'api_key') IN ('string','number') AND
          btrim(a.credentials->>'api_key',$2) <> '',false),
      (SELECT jsonb_object_agg(q.key,q.value) FROM jsonb_each(a.extra) AS q WHERE starts_with(q.key,'quota_') OR q.key='openai_cc_video_supported'),
      a.expires_at,a.auto_pause_on_expired,a.overload_until,a.rate_limit_reset_at,a.temp_unschedulable_until
 FROM account_groups ag JOIN accounts a ON a.id=ag.account_id
 WHERE ag.group_id=ANY($1::bigint[]) AND a.platform='openai' AND a.type='apikey' AND a.status='active' AND a.schedulable AND a.deleted_at IS NULL
 AND (a.temp_unschedulable_until IS NULL OR a.temp_unschedulable_until<=NOW())`
	if lock {
		query += " ORDER BY a.id FOR SHARE OF a,ag"
	}
	rows, err := db.QueryContext(ctx, query, pq.Array(groups), videoCredentialSpace)
	if err != nil {
		return nil, err
	}
	defer closeVideoCatalogueRows(rows, &retErr)
	out = make(map[int64][]service.VideoStudioCatalogueAccount, len(groups))
	for rows.Next() {
		var gid int64
		var attrs, quota []byte
		a := service.VideoStudioCatalogueAccount{Account: service.Account{Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true}}
		if err := rows.Scan(&gid, &a.ID, &a.ParentAccountID, &attrs, &a.HasAPIKey, &quota, &a.ExpiresAt, &a.AutoPauseOnExpired, &a.OverloadUntil, &a.RateLimitResetAt, &a.TempUnschedulableUntil); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(attrs, &a.Credentials); err != nil {
			return nil, err
		}
		if len(quota) > 0 {
			if err := json.Unmarshal(quota, &a.Extra); err != nil {
				return nil, err
			}
		}
		out[gid] = append(out[gid], a)
	}
	return out, rows.Err()
}
