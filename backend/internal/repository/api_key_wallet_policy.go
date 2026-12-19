package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"entgo.io/ent/dialect"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// SyncUnifiedAPIKeyWalletPolicy persists a user-owned API key's wallet routing mode
// (`personal` | `team` | `team_then_personal`) and synchronizes its team_api_key_bindings governance record.
func (r *apiKeyRepository) SyncUnifiedAPIKeyWalletPolicy(
	ctx context.Context,
	userID, keyID int64,
	groupID *int64,
	billingMode string,
	defaultProjectID *int64,
) error {
	if r.client == nil || r.client.Driver().Dialect() != dialect.Postgres {
		return nil
	}
	db, ok := r.sql.(*sql.DB)
	if !ok || db == nil {
		return service.ErrTeamBillingUnavailable
	}
	mode := service.NormalizeWalletBillingMode(billingMode)
	teams := NewTeamWorkspaceRepository(db, nil, nil)
	return teams.write(ctx, func(tx *sql.Tx) error {
		var ownerID int64
		var keyGroupID sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT user_id, group_id FROM api_keys WHERE id=$1 AND deleted_at IS NULL FOR NO KEY UPDATE`, keyID).Scan(&ownerID, &keyGroupID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return service.ErrAPIKeyNotFound
			}
			return err
		}
		if ownerID != userID {
			return service.ErrInsufficientPerms
		}
		if err := rejectTeamPrincipalTx(ctx, tx, ownerID); err != nil {
			return err
		}
		effectiveGroupID := groupID
		if effectiveGroupID == nil && keyGroupID.Valid {
			v := keyGroupID.Int64
			effectiveGroupID = &v
		}

		if mode == service.WalletBillingModePersonal {
			if _, err := tx.ExecContext(ctx, `INSERT INTO api_key_wallet_policies(api_key_id, billing_mode, updated_at)
				VALUES($1, 'personal', NOW())
				ON CONFLICT (api_key_id) DO UPDATE SET billing_mode = 'personal', updated_at = NOW()`, keyID); err != nil {
				return err
			}
			// Preserve any manager-configured governance binding (budget/project/model rules) by parking it in
			// suspension_reason='personal_mode', without clearing moderation or member-freeze holds.
			if _, err := tx.ExecContext(ctx, `UPDATE team_api_key_bindings
				SET status = 'suspended', suspension_reason = 'personal_mode', updated_at = NOW()
				WHERE api_key_id = $1 AND key_scope = 'member' AND member_user_id = $2 AND status = 'active'`,
				keyID, userID); err != nil {
				return err
			}
			return nil
		}

		// Team or team_then_personal: validate active team membership, wallet permission, group rules, project & key limits.
		var teamID, principalID int64
		var memberRole string
		var memberWalletEnabled bool
		var allowMemberCreate bool
		var teamMaxKeys, memberMaxKeys int
		var memberAllowedGroupsRaw []byte
		err := tx.QueryRowContext(ctx, `SELECT t.id, t.principal_user_id, m.role, COALESCE(m.wallet_enabled, TRUE), t.allow_member_create_key, t.max_api_keys, m.max_api_keys, m.allowed_group_ids
			FROM team_members m
			JOIN teams t ON t.id = m.team_id
			WHERE m.user_id = $1 AND m.status = 'active' AND t.status = 'active' AND t.deleted_at IS NULL
			ORDER BY m.joined_at ASC, m.id ASC
			LIMIT 1
			FOR NO KEY UPDATE OF t`, userID).Scan(
			&teamID, &principalID, &memberRole, &memberWalletEnabled, &allowMemberCreate, &teamMaxKeys, &memberMaxKeys, &memberAllowedGroupsRaw,
		)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamNotFound
		}
		if err != nil {
			return err
		}
		if !memberWalletEnabled {
			return service.ErrTeamMemberWalletDisabled
		}
		var existingTeamID int64
		var existingStatus, existingReason string
		hasExisting := true
		err = tx.QueryRowContext(ctx, `SELECT team_id, status, suspension_reason FROM team_api_key_bindings WHERE api_key_id=$1`, keyID).Scan(&existingTeamID, &existingStatus, &existingReason)
		if errors.Is(err, sql.ErrNoRows) {
			hasExisting = false
		} else if err != nil {
			return err
		}

		// Allow toggling fallback mode (team <-> team_then_personal) on an already-active binding for this team,
		// while still enforcing allow_member_create_key when binding a new key or reactivating a parked/revoked one.
		alreadyActiveInTeam := hasExisting && existingTeamID == teamID && existingStatus == "active"
		if memberRole == "member" && !allowMemberCreate && !alreadyActiveInTeam {
			return service.ErrTeamMemberKeyCreateDisabled
		}

		var memberAllowedGroupIDs []int64
		if len(memberAllowedGroupsRaw) > 0 {
			_ = json.Unmarshal(memberAllowedGroupsRaw, &memberAllowedGroupIDs)
		}

		if effectiveGroupID != nil && *effectiveGroupID > 0 {
			var exclusive bool
			var subType string
			err := tx.QueryRowContext(ctx, `SELECT is_exclusive, subscription_type FROM groups WHERE id=$1 AND status='active' AND deleted_at IS NULL`, *effectiveGroupID).Scan(&exclusive, &subType)
			if errors.Is(err, sql.ErrNoRows) {
				return service.ErrTeamInvalid
			}
			if err != nil {
				return err
			}
			// Team wallet cannot be billed against personal subscription groups.
			if subType != "standard" && mode == service.WalletBillingModeTeam {
				return service.ErrTeamSubscriptionGroupUnsupported
			}
			if subType == "standard" {
				var teamWhitelistAllowed, teamExclusiveAllowed bool
				err = tx.QueryRowContext(ctx, `SELECT
					(jsonb_array_length(t.allowed_group_ids)=0 OR t.allowed_group_ids @> jsonb_build_array($2::bigint)),
					(NOT $3 OR EXISTS(SELECT 1 FROM user_allowed_groups g WHERE g.user_id=$4 AND g.group_id=$2))
					FROM teams t WHERE t.id=$1`, teamID, *effectiveGroupID, exclusive, principalID).Scan(&teamWhitelistAllowed, &teamExclusiveAllowed)
				if err != nil {
					return err
				}
				if mode == service.WalletBillingModeTeam {
					if !teamExclusiveAllowed {
						return service.ErrTeamExclusiveGroupNotAuthorized
					}
					if !teamWhitelistAllowed || (len(memberAllowedGroupIDs) > 0 && !slices.Contains(memberAllowedGroupIDs, *effectiveGroupID)) {
						return service.ErrTeamGroupNotAllowed
					}
				}
			}
		}

		if defaultProjectID != nil && *defaultProjectID > 0 {
			var validProject bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM team_projects WHERE team_id=$1 AND id=$2 AND status='active')`, teamID, *defaultProjectID).Scan(&validProject); err != nil {
				return err
			}
			if !validProject {
				return service.ErrTeamInvalid
			}
		}

		if hasExisting && existingTeamID == teamID {
			// Never allow self-service toggling to clear a moderation or member-freeze hold.
			if existingStatus == "suspended" && existingReason != "" && existingReason != "personal_mode" {
				return service.ErrTeamKeyBindingSuspended
			}
			if existingStatus == "revoked" {
				if _, err := tx.ExecContext(ctx, `SELECT set_config('sub2api.team_key_binding_transition','unified_wallet',true)`); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `UPDATE team_api_key_bindings
				SET status = 'active',
				    suspension_reason = '',
				    default_project_id = CASE WHEN $2::bigint IS NULL THEN default_project_id ELSE NULLIF($2, 0) END,
				    updated_at = NOW()
				WHERE api_key_id = $1`, keyID, defaultProjectID); err != nil {
				return err
			}
		} else {
			// Check key quotas before adding a new active binding in this team.
			var teamCount, memberCount int
			if err := tx.QueryRowContext(ctx, `SELECT
				COUNT(b.api_key_id),
				COUNT(b.api_key_id) FILTER (WHERE b.member_user_id = $2)
				FROM team_api_key_bindings b
				WHERE b.team_id = $1 AND b.status <> 'revoked'`, teamID, userID).Scan(&teamCount, &memberCount); err != nil {
				return err
			}
			if (teamMaxKeys > 0 && teamCount >= teamMaxKeys) || (memberMaxKeys > 0 && memberCount >= memberMaxKeys) {
				return service.ErrTeamKeyLimit
			}
			if hasExisting {
				if _, err := tx.ExecContext(ctx, `DELETE FROM team_api_key_bindings WHERE api_key_id=$1 AND key_scope='member' AND member_user_id=$2`, keyID, userID); err != nil {
					return err
				}
			}
			var projVal any
			if defaultProjectID != nil && *defaultProjectID > 0 {
				projVal = *defaultProjectID
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO team_api_key_bindings(
				api_key_id, team_id, member_user_id, key_scope, status, default_project_id, created_by_user_id
			) VALUES($1, $2, $3, 'member', 'active', $4, $3)`, keyID, teamID, userID, projVal); err != nil {
				return err
			}
		}

		if _, err := tx.ExecContext(ctx, `INSERT INTO api_key_wallet_policies(api_key_id, billing_mode, updated_at)
			VALUES($1, $2, NOW())
			ON CONFLICT (api_key_id) DO UPDATE SET billing_mode = EXCLUDED.billing_mode, updated_at = NOW()`,
			keyID, mode); err != nil {
			return err
		}
		return teamAudit(ctx, tx, teamID, userID, "key.wallet_policy", "api_key", keyID)
	})
}
