package repository

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

var teamKeyProjection = `(to_jsonb(b)-'suspension_reason')||jsonb_build_object(
	'id',k.id,'name',k.name,'group_id',k.group_id,'key_status',k.status,'expires_at',k.expires_at,
	'is_unified_key',(k.user_id <> t.principal_user_id),
	'wallet_billing_mode',COALESCE((SELECT wp.billing_mode FROM api_key_wallet_policies wp WHERE wp.api_key_id=k.id), CASE WHEN k.user_id=t.principal_user_id THEN 'team' ELSE 'personal' END),
	'allowed_capabilities',COALESCE((SELECT allowed_capabilities FROM api_key_capability_scopes WHERE api_key_id=k.id),'[]'::jsonb),
	'last_used_at',k.last_used_at,
	'credential_hint',CASE WHEN k.user_id=t.principal_user_id THEN 'sk-team-…'||right(k.key,4) ELSE left(k.key,7)||'…'||right(k.key,4) END) || ` + teamBudgetProjection("api_key", "k.id")

const teamKeyFrom = ` FROM team_api_key_bindings b JOIN api_keys k ON k.id=b.api_key_id
	JOIN teams t ON t.id=b.team_id AND (k.user_id=t.principal_user_id OR (b.key_scope='member' AND k.user_id=b.member_user_id)) `

func (r *TeamWorkspaceRepository) Keys(ctx context.Context, teamID, actor, after int64, limit int) ([]json.RawMessage, error) {
	a, err := readTeamAccess(ctx, r.db, teamID, actor, false, false)
	if err != nil {
		return nil, err
	}
	return teamJSONRows(ctx, r.db, `SELECT `+teamKeyProjection+teamKeyFrom+`
	 WHERE b.team_id=$1 AND b.api_key_id>$2 AND ($4 OR b.member_user_id=$5) AND k.deleted_at IS NULL
	 ORDER BY b.api_key_id LIMIT $3`, teamID, after, limit, a.manager(), actor)
}

func (r *TeamWorkspaceRepository) Key(ctx context.Context, teamID, actor, keyID int64) (json.RawMessage, error) {
	a, err := readTeamAccess(ctx, r.db, teamID, actor, false, false)
	if err != nil {
		return nil, err
	}
	return teamKeyDocument(ctx, r.db, teamID, actor, keyID, a.manager())
}

func teamKeyDocument(ctx context.Context, q teamQueryer, teamID, actor, keyID int64, manager bool) (json.RawMessage, error) {
	var doc json.RawMessage
	err := q.QueryRowContext(ctx, `SELECT `+teamKeyProjection+teamKeyFrom+`
	 WHERE b.team_id=$1 AND b.api_key_id=$2 AND ($3 OR b.member_user_id=$4) AND k.deleted_at IS NULL`, teamID, keyID, manager, actor).Scan(&doc)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrTeamNotFound
	}
	return doc, err
}

func (r *TeamWorkspaceRepository) WriteKey(ctx context.Context, teamID, actor, keyID int64, action service.TeamKeyAction, in service.TeamKeyInput) (service.TeamKeyWriteResult, error) {
	var out service.TeamKeyWriteResult
	create := action == service.TeamKeyCreate
	if create != (keyID == 0) || (action != service.TeamKeyCreate && action != service.TeamKeyUpdate && action != service.TeamKeyRotate && action != service.TeamKeyRevoke) {
		return out, service.ErrTeamInvalid
	}
	if err := in.Validate(create); err != nil {
		return out, err
	}
	if action == service.TeamKeyRotate || create {
		var bytes [32]byte
		if _, err := rand.Read(bytes[:]); err != nil {
			return out, err
		}
		out.Key = service.TeamKeyPrefix + hex.EncodeToString(bytes[:])
	}
	err := r.write(ctx, func(tx *sql.Tx) error {
		var exclusive bool
		if in.GroupID != nil {
			// Group before team, then key; never obtain a group lock under the team lock.
			err := tx.QueryRowContext(ctx, `SELECT is_exclusive FROM groups WHERE id=$1 AND status='active'
			 AND subscription_type='standard' AND deleted_at IS NULL FOR SHARE`, *in.GroupID).Scan(&exclusive)
			if errors.Is(err, sql.ErrNoRows) {
				return service.ErrTeamInvalid
			}
			if err != nil {
				return err
			}
		}
		a, err := readTeamAccess(ctx, tx, teamID, actor, false, true)
		if err != nil {
			return err
		}
		if a.status != "active" && action != service.TeamKeyRevoke {
			return service.ErrTeamInactive
		}
		var member sql.NullInt64
		var isUnified bool
		scope := in.KeyScope
		status := "active"
		if create {
			if scope == "" {
				scope = "member"
			}
			if scope == "member" {
				member = sql.NullInt64{Int64: actor, Valid: true}
				if in.MemberUserID != nil {
					member.Int64 = *in.MemberUserID
				}
			} else if in.MemberUserID != nil {
				return service.ErrTeamInvalid
			}
		} else {
			err = tx.QueryRowContext(ctx, `SELECT b.key_scope,b.member_user_id,b.status,(k.user_id<>t.principal_user_id)`+teamKeyFrom+`
			 WHERE b.team_id=$1 AND b.api_key_id=$2 AND ($3 OR b.member_user_id=$4) AND k.deleted_at IS NULL FOR NO KEY UPDATE OF k`,
				teamID, keyID, a.manager(), actor).Scan(&scope, &member, &status, &isUnified)
			if errors.Is(err, sql.ErrNoRows) {
				return service.ErrTeamNotFound
			}
			if err != nil {
				return err
			}
		}
		var memberRole string
		var active bool
		var memberMax int
		var memberGroupIDs []int64
		if member.Valid {
			var groups []byte
			err = tx.QueryRowContext(ctx, `SELECT m.role,m.status='active' AND COALESCE(u.status='active' AND u.deleted_at IS NULL,FALSE),m.max_api_keys,m.allowed_group_ids
			 FROM team_members m LEFT JOIN users u ON u.id=m.user_id WHERE m.team_id=$1 AND m.user_id=$2`, teamID, member.Int64).
				Scan(&memberRole, &active, &memberMax, &groups)
			if errors.Is(err, sql.ErrNoRows) {
				return service.ErrTeamForbidden
			}
			if err != nil {
				return err
			}
			if err = json.Unmarshal(groups, &memberGroupIDs); err != nil {
				return err
			}
		}
		privileged := a.role == "owner" || a.role == "admin" && member.Valid && member.Int64 != actor && memberRole == "member"
		if !privileged {
			// A regular member or an admin managing their own membership cannot
			// raise a key limit, grant a new group after creation, or set policy.
			extra := in
			if create {
				extra.GroupID = nil
				extra.AllowedCapabilities = nil
			}
			if !member.Valid || member.Int64 != actor || extra.ChangesPolicy() {
				return service.ErrTeamForbidden
			}
		}
		if member.Valid && !active && action != service.TeamKeyRevoke {
			return service.ErrTeamForbidden
		}
		if !create && status != "active" && action != service.TeamKeyRevoke {
			return service.ErrTeamConflict
		}
		if in.GroupID != nil {
			var allowed bool
			err = tx.QueryRowContext(ctx, `SELECT (jsonb_array_length(t.allowed_group_ids)=0 OR t.allowed_group_ids @> jsonb_build_array($2::bigint))
			 AND (NOT $3 OR EXISTS(SELECT 1 FROM user_allowed_groups g WHERE g.user_id=t.principal_user_id AND g.group_id=$2))
			 FROM teams t WHERE t.id=$1`, teamID, *in.GroupID, exclusive).Scan(&allowed)
			if err != nil {
				return err
			}
			if !allowed || len(memberGroupIDs) > 0 && !slices.Contains(memberGroupIDs, *in.GroupID) {
				return service.ErrTeamForbidden
			}
		}
		if err := validateTeamKeyProjects(ctx, tx, teamID, in); err != nil {
			return err
		}
		switch action {
		case service.TeamKeyCreate:
			var teamMax, teamCount, memberCount int
			var allowMember bool
			err = tx.QueryRowContext(ctx, `SELECT t.max_api_keys,t.allow_member_create_key,COUNT(b.api_key_id),COUNT(b.api_key_id) FILTER (WHERE b.member_user_id=$2)
			 FROM teams t LEFT JOIN team_api_key_bindings b ON b.team_id=t.id AND b.status<>'revoked' WHERE t.id=$1 GROUP BY t.id`, teamID, member).
				Scan(&teamMax, &allowMember, &teamCount, &memberCount)
			if err != nil {
				return err
			}
			if a.role == "member" && !allowMember {
				return service.ErrTeamForbidden
			}
			if teamCount >= teamMax || member.Valid && memberCount >= memberMax {
				return service.ErrTeamKeyLimit
			}
			err = tx.QueryRowContext(ctx, `INSERT INTO api_keys(user_id,key,name,group_id,expires_at) VALUES($1,$2,$3,$4,$5) RETURNING id`,
				a.principalID, out.Key, in.Name, in.GroupID, in.ExpiresAt).Scan(&keyID)
			if err != nil {
				if mapped := bundleBindingError(err); mapped != nil {
					return mapped
				}
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO team_api_key_bindings(api_key_id,team_id,member_user_id,key_scope,created_by_user_id) VALUES($1,$2,$3,$4,$5)`, keyID, teamID, member, scope, actor); err != nil {
				return err
			}
			if err = setTeamKeyPolicy(ctx, tx, keyID, in); err != nil {
				return err
			}
		case service.TeamKeyUpdate:
			if !isUnified {
				_, err = tx.ExecContext(ctx, `UPDATE api_keys SET name=COALESCE($2,name),group_id=COALESCE($3,group_id),expires_at=COALESCE($4,expires_at),
				 status=CASE WHEN $4::timestamptz IS NOT NULL AND status='expired' THEN 'active' ELSE status END,updated_at=NOW() WHERE id=$1`, keyID, in.Name, in.GroupID, in.ExpiresAt)
				if err != nil {
					if mapped := bundleBindingError(err); mapped != nil {
						return mapped
					}
					return err
				}
			}
			if err = setTeamKeyPolicy(ctx, tx, keyID, in); err != nil {
				return err
			}
		case service.TeamKeyRotate:
			if isUnified {
				return service.ErrTeamForbidden
			}
			if _, err = tx.ExecContext(ctx, `UPDATE api_keys SET key=$2,updated_at=NOW() WHERE id=$1`, keyID, out.Key); err != nil {
				if mapped := bundleBindingError(err); mapped != nil {
					return mapped
				}
				return err
			}
		case service.TeamKeyRevoke:
			if isUnified {
				// Detach unified user-owned key from team billing and revert it smoothly to personal wallet
				// without disabling the member's own API key.
				out.APIKey, err = teamKeyDocument(ctx, tx, teamID, actor, keyID, a.manager())
				if err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, `INSERT INTO api_key_wallet_policies(api_key_id, billing_mode, updated_at)
					VALUES($1, 'personal', NOW())
					ON CONFLICT (api_key_id) DO UPDATE SET billing_mode = 'personal', updated_at = NOW()`, keyID); err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, `DELETE FROM team_api_key_bindings WHERE api_key_id=$1 AND team_id=$2`, keyID, teamID); err != nil {
					return err
				}
				return teamAudit(ctx, tx, teamID, actor, "key.detach", "api_key", keyID)
			}
			if status != "revoked" {
				if _, err = tx.ExecContext(ctx, `UPDATE api_keys SET status='disabled',updated_at=NOW() WHERE id=$1`, keyID); err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, `UPDATE team_api_key_bindings SET status='revoked',suspension_reason='',revoked_by_user_id=$2,revoked_at=NOW(),updated_at=NOW() WHERE api_key_id=$1`, keyID, actor); err != nil {
					return err
				}
			}
		}
		if (action == service.TeamKeyCreate || action == service.TeamKeyUpdate) && in.AllowedCapabilities != nil {
			if err = writeBundleKeyScope(ctx, tx, keyID, *in.AllowedCapabilities); err != nil {
				return err
			}
		}
		out.APIKey, err = teamKeyDocument(ctx, tx, teamID, actor, keyID, a.manager())
		if err != nil {
			return err
		}
		if action == service.TeamKeyRevoke && status == "revoked" {
			return nil
		}
		return teamAudit(ctx, tx, teamID, actor, "key."+string(action), "api_key", keyID)
	})
	if err != nil {
		return service.TeamKeyWriteResult{}, err
	}
	return out, nil
}

func validateTeamKeyProjects(ctx context.Context, tx *sql.Tx, teamID int64, in service.TeamKeyInput) error {
	ids := slices.Clone(in.AllowedProjectIDs)
	if in.DefaultProjectID != nil && *in.DefaultProjectID > 0 {
		ids = append(ids, *in.DefaultProjectID)
	}
	if len(ids) == 0 {
		return nil
	}
	var valid bool
	err := tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM unnest($2::bigint[]) AS p(id)
	 WHERE NOT EXISTS(SELECT 1 FROM team_projects WHERE team_id=$1 AND id=p.id AND status='active'))`, teamID, pq.Array(ids)).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return service.ErrTeamInvalid
	}
	return nil
}

func setTeamKeyPolicy(ctx context.Context, tx *sql.Tx, keyID int64, in service.TeamKeyInput) error {
	var projects, models any
	if in.AllowedProjectIDs != nil {
		b, _ := json.Marshal(in.AllowedProjectIDs)
		projects = string(b)
	}
	if in.AllowedModels != nil {
		b, _ := json.Marshal(in.AllowedModels)
		models = string(b)
	}
	_, err := tx.ExecContext(ctx, `UPDATE team_api_key_bindings SET
	 default_project_id=CASE WHEN $2::bigint IS NULL THEN default_project_id ELSE NULLIF($2,0) END,
	 allowed_project_ids=COALESCE($3::jsonb,allowed_project_ids),allow_header_project_override=COALESCE($4,allow_header_project_override),
	 daily_budget_cap=COALESCE($5,daily_budget_cap),monthly_budget_cap=COALESCE($6,monthly_budget_cap),
	 alert_threshold_pct=COALESCE($7,alert_threshold_pct),concurrency_limit=COALESCE($8,concurrency_limit),rpm_limit=COALESCE($9,rpm_limit),
	 allowed_models=COALESCE($10::jsonb,allowed_models),updated_at=NOW() WHERE api_key_id=$1`,
		keyID, in.DefaultProjectID, projects, in.AllowHeaderProjectOverride, in.DailyBudgetCap, in.MonthlyBudgetCap,
		in.AlertThresholdPct, in.ConcurrencyLimit, in.RPMLimit, models)
	return err
}
