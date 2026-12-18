package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func (r *contentModerationRepository) CountFlaggedByTeamKeySince(ctx context.Context, principal, keyID int64, since time.Time, excludeCyberPolicy bool) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx, `WITH last_auto_ban AS (
	 SELECT MAX(created_at) AS at FROM content_moderation_logs WHERE user_id=$1 AND api_key_id=$2 AND auto_banned=TRUE
	) SELECT COUNT(*) FROM content_moderation_logs WHERE user_id=$1 AND api_key_id=$2 AND flagged=TRUE
	 AND action<>'hash_block' AND mode<>'cyber_log_only' AND mode<>'risk_control_log_only'
	 AND (NOT $4::boolean OR action<>'cyber_policy') AND created_at >= $3
	 AND created_at > COALESCE((SELECT at FROM last_auto_ban),'-infinity'::timestamptz)`, principal, keyID, since, excludeCyberPolicy).Scan(&count)
	return count, err
}

func (r *contentModerationRepository) SuspendFlaggedTeamKey(ctx context.Context, principal, keyID int64) (bool, error) {
	teams := NewTeamWorkspaceRepository(r.db, nil, nil)
	changed := false
	err := teams.write(ctx, func(tx *sql.Tx) error {
		var teamID int64
		err := tx.QueryRowContext(ctx, `SELECT t.id FROM teams t JOIN team_principals p ON p.team_id=t.id AND p.user_id=t.principal_user_id
		 JOIN team_api_key_bindings b ON b.team_id=t.id WHERE p.user_id=$1 AND b.api_key_id=$2 FOR NO KEY UPDATE OF t`, principal, keyID).Scan(&teamID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var id int64
		var isUnified bool
		err = tx.QueryRowContext(ctx, `SELECT k.id, (k.user_id <> $2)
			FROM api_keys k
			JOIN team_api_key_bindings b ON b.api_key_id = k.id AND b.team_id = $3
			WHERE k.id = $1 AND k.deleted_at IS NULL
			  AND (k.user_id = $2 OR (b.key_scope = 'member' AND k.user_id = b.member_user_id))
			FOR NO KEY UPDATE OF k`, keyID, principal, teamID).Scan(&id, &isUnified)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// Convert even a temporary member freeze into a durable moderation hold:
		// ordinary member unfreeze must not restore a key with a moderation strike.
		result, err := tx.ExecContext(ctx, `UPDATE team_api_key_bindings SET status='suspended',suspension_reason='moderation',updated_at=NOW()
		 WHERE api_key_id=$1 AND team_id=$2 AND status<>'revoked' AND suspension_reason<>'moderation'`, id, teamID)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		if !isUnified {
			if _, err = tx.ExecContext(ctx, `UPDATE api_keys SET status='disabled',updated_at=NOW() WHERE id=$1`, id); err != nil {
				return err
			}
		}
		changed = true
		return teamAudit(ctx, tx, teamID, 0, "key.moderation_suspend", "api_key", id)
	})
	return changed && err == nil, err
}
