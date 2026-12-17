package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"unicode/utf8"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
)

var _ service.StudioAgentStore = (*apiKeyRepository)(nil)

// Same transaction and group-count lock as creating a normal API key. The child IDs
// are ledger identities, not bearer secrets. Nothing is issued on a partial failure.
func (r *apiKeyRepository) CreateStudioAgentKey(ctx context.Context, user int64, kind, hash string, channels []service.StudioAgentChannel, maxKeys int) (int64, error) {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	tc := tx.Client()
	ctx = dbent.NewTxContext(ctx, tx)
	var owner int64
	err = scanSingleRow(ctx, tc, `SELECT id FROM users WHERE id=$1 AND status='active' AND deleted_at IS NULL FOR UPDATE`, []any{user}, &owner)
	if err != nil {
		return 0, err
	}
	var id int64
	err = scanSingleRow(ctx, tc, `INSERT INTO studio_agent_keys(user_id,kind,token_hash) VALUES($1,$2,$3) ON CONFLICT DO NOTHING RETURNING id`, []any{user, kind, hash}, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, service.ErrStudioAgentExists
	}
	if err != nil {
		return 0, err
	}
	if maxKeys > 0 {
		var count int
		if err := scanSingleRow(ctx, tc, `SELECT count(*) FROM api_keys WHERE user_id=$1 AND deleted_at IS NULL AND status<>$2 AND key NOT LIKE 'audio-ledger:%' AND key NOT LIKE 'director-ledger:%'`, []any{user, service.StudioAgentRetired}, &count); err != nil {
			return 0, err
		}
		if count+len(channels) > maxKeys {
			return 0, service.ErrAPIKeyCountExceeded
		}
	}
	for _, c := range channels {
		var allowed bool
		err = scanSingleRow(ctx, tc, `SELECT EXISTS(SELECT 1 FROM groups g JOIN users u ON u.id=$1 WHERE g.id=$2 AND g.deleted_at IS NULL AND g.status='active' AND g.subscription_type='standard' AND ((NOT g.is_exclusive AND NOT u.restrict_public_groups) OR EXISTS(SELECT 1 FROM user_allowed_groups a WHERE a.user_id=u.id AND a.group_id=g.id)))`, []any{user, c.ID}, &allowed)
		if err != nil {
			return 0, err
		}
		if !allowed {
			return 0, service.ErrGroupNotAllowed
		}
		label := "AI 生图"
		if kind == "video" {
			label = "AI 生视频"
		}
		name := fmt.Sprintf("%s #%d · %s", label, id, c.Name)
		for len(name) > 99 {
			_, n := utf8.DecodeLastRuneInString(name)
			name = name[:len(name)-n]
		}
		k := service.APIKey{UserID: user, GroupID: &c.ID, Key: service.StudioAgentLedgerPrefix + uuid.NewString(), Name: name, Status: service.StatusActive}
		if err := r.Create(ctx, &k); err != nil {
			return 0, err
		}
		if _, err := tc.ExecContext(ctx, `INSERT INTO studio_agent_key_routes(agent_key_id,group_id,api_key_id) VALUES($1,$2,$3)`, id, c.ID, k.ID); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

const studioAgentLookup = `SELECT a.id,a.user_id,route.group_id,route.name FROM studio_agent_keys a JOIN users u ON u.id=a.user_id AND u.deleted_at IS NULL AND u.status='active' LEFT JOIN LATERAL (SELECT b.group_id,g.name FROM studio_agent_key_routes b JOIN groups g ON g.id=b.group_id AND g.deleted_at IS NULL JOIN api_keys k ON k.id=b.api_key_id AND k.user_id=a.user_id AND k.group_id=b.group_id AND k.deleted_at IS NULL AND k.status IN ('active','quota_exhausted') AND (k.expires_at IS NULL OR k.expires_at>now()) WHERE b.agent_key_id=a.id) route ON true WHERE a.revoked_at IS NULL AND a.kind=$1 AND `

func (r *apiKeyRepository) readStudioAgent(ctx context.Context, query, kind string, arg any) (*service.StudioAgentKey, error) {
	rows, err := r.sql.QueryContext(ctx, query, kind, arg)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var result *service.StudioAgentKey
	for rows.Next() {
		if result == nil {
			result = &service.StudioAgentKey{Channels: []service.StudioAgentChannel{}}
		}
		var id sql.NullInt64
		var name sql.NullString
		if err := rows.Scan(&result.ID, &result.UserID, &id, &name); err != nil {
			return nil, err
		}
		if id.Valid {
			result.Channels = append(result.Channels, service.StudioAgentChannel{ID: id.Int64, Name: name.String})
		}
	}
	return result, rows.Err()
}
func (r *apiKeyRepository) ActiveStudioAgentKey(ctx context.Context, user int64, kind string) (*service.StudioAgentKey, error) {
	return r.readStudioAgent(ctx, studioAgentLookup+`a.user_id=$2 ORDER BY route.group_id`, kind, user)
}
func (r *apiKeyRepository) FindStudioAgentKey(ctx context.Context, kind, hash string) (*service.StudioAgentKey, error) {
	k, err := r.readStudioAgent(ctx, studioAgentLookup+`a.token_hash=$2 ORDER BY route.group_id`, kind, hash)
	if err == nil && k == nil {
		return nil, service.ErrStudioAgentInvalid
	}
	return k, err
}
func (r *apiKeyRepository) StudioAgentBinding(ctx context.Context, kind, hash string, group int64) (int64, int64, error) {
	var user, key int64
	err := scanSingleRow(ctx, r.sql, `SELECT a.user_id,b.api_key_id FROM studio_agent_keys a JOIN studio_agent_key_routes b ON b.agent_key_id=a.id WHERE a.token_hash=$1 AND a.kind=$2 AND a.revoked_at IS NULL AND b.group_id=$3`, []any{hash, kind, group}, &user, &key)
	if errors.Is(err, sql.ErrNoRows) {
		err = service.ErrStudioAgentInvalid
	}
	return user, key, err
}

// Batch-image usage logs may omit group_id. Either an immutable studio-agent route
// or the owning regular API key's current group identifies the channel. Never add different currencies.
func (r *apiKeyRepository) StudioAgentCharges(ctx context.Context, user, key, group int64) ([]service.StudioAgentCharge, error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT u.model,u.currency,count(*),sum(u.actual_cost)
FROM usage_logs u
LEFT JOIN studio_agent_key_routes b ON b.api_key_id=u.api_key_id AND b.group_id=$3
WHERE u.user_id=$1 AND u.api_key_id=$2
AND (
	u.group_id=$3
	OR (
		u.group_id IS NULL
		AND (
			b.api_key_id IS NOT NULL
			OR EXISTS (
				SELECT 1 FROM api_keys k
				WHERE k.id=u.api_key_id AND k.user_id=$1 AND k.group_id=$3 AND k.deleted_at IS NULL
			)
		)
	)
)
AND u.created_at >= now()-interval '30 days' GROUP BY u.model,u.currency ORDER BY u.model,u.currency`, user, key, group)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := []service.StudioAgentCharge{}
	for rows.Next() {
		var item service.StudioAgentCharge
		if err := rows.Scan(&item.Model, &item.Currency, &item.Requests, &item.ChargedAmount); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// Never delete a billing identity on revocation: workers can still settle accepted work.
func (r *apiKeyRepository) RevokeStudioAgentKey(ctx context.Context, user int64, kind string, id int64) error {
	var n int
	err := scanSingleRow(ctx, r.sql, `WITH revoked AS (UPDATE studio_agent_keys SET revoked_at=NOW() WHERE id=$1 AND user_id=$2 AND kind=$3 AND revoked_at IS NULL RETURNING id), retired AS (UPDATE api_keys k SET status=$4,updated_at=NOW() FROM studio_agent_key_routes b JOIN revoked a ON a.id=b.agent_key_id WHERE k.id=b.api_key_id AND k.user_id=$2) SELECT count(*) FROM revoked`, []any{id, user, kind, service.StudioAgentRetired}, &n)
	if err == nil && n != 1 {
		return service.ErrAPIKeyNotFound
	}
	return err
}
