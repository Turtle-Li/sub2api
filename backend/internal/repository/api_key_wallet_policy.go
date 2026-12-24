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

type unifiedAPIKeyWalletPolicyPlan struct {
	mode           string
	teamID         int64
	teamMaxKeys    int
	memberMaxKeys  int
	hasExisting    bool
	existingTeamID int64
	existingStatus string
	existingReason string
}

// ValidateUnifiedAPIKeyWalletPolicy performs the same read-only eligibility validation as
// SyncUnifiedAPIKeyWalletPolicy without mutating rows, so APIKeyService.Update can fail fast
// before persisting a group change on a team-billed key.
func (r *apiKeyRepository) ValidateUnifiedAPIKeyWalletPolicy(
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
	if mode == service.WalletBillingModePersonal {
		return nil
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = prepareUnifiedAPIKeyWalletPolicyTx(ctx, tx, userID, keyID, groupID, mode, defaultProjectID, false)
	return err
}

func prepareUnifiedAPIKeyWalletPolicyTx(
	ctx context.Context,
	tx *sql.Tx,
	userID, keyID int64,
	groupID *int64,
	mode string,
	defaultProjectID *int64,
	forUpdate bool,
) (*unifiedAPIKeyWalletPolicyPlan, error) {
	keyQuery := `SELECT user_id, group_id FROM api_keys WHERE id=$1 AND deleted_at IS NULL`
	if forUpdate {
		keyQuery += ` FOR NO KEY UPDATE`
	}
	var ownerID int64
	var keyGroupID sql.NullInt64
	if err := tx.QueryRowContext(ctx, keyQuery, keyID).Scan(&ownerID, &keyGroupID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrAPIKeyNotFound
		}
		return nil, err
	}
	if ownerID != userID {
		return nil, service.ErrInsufficientPerms
	}
	if err := rejectTeamPrincipalTx(ctx, tx, ownerID); err != nil {
		return nil, err
	}
	effectiveGroupID := groupID
	if effectiveGroupID == nil && keyGroupID.Valid {
		v := keyGroupID.Int64
		effectiveGroupID = &v
	}

	plan := &unifiedAPIKeyWalletPolicyPlan{mode: mode}
	if mode == service.WalletBillingModePersonal {
		return plan, nil
	}

	// Team or team_then_personal: validate active team membership, wallet permission, group rules, project & key limits.
	teamQuery := `SELECT t.id, t.principal_user_id, m.role, COALESCE(m.wallet_enabled, TRUE), t.allow_member_create_key, t.max_api_keys, m.max_api_keys, m.allowed_group_ids
		FROM team_members m
		JOIN teams t ON t.id = m.team_id
		WHERE m.user_id = $1 AND m.status = 'active' AND t.status = 'active' AND t.deleted_at IS NULL
		ORDER BY m.joined_at ASC, m.id ASC
		LIMIT 1`
	if forUpdate {
		teamQuery += ` FOR NO KEY UPDATE OF t`
	}
	var principalID int64
	var memberRole string
	var memberWalletEnabled bool
	var allowMemberCreate bool
	var memberAllowedGroupsRaw []byte
	err := tx.QueryRowContext(ctx, teamQuery, userID).Scan(
		&plan.teamID, &principalID, &memberRole, &memberWalletEnabled, &allowMemberCreate, &plan.teamMaxKeys, &plan.memberMaxKeys, &memberAllowedGroupsRaw,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrTeamNotFound
	}
	if err != nil {
		return nil, err
	}
	if !memberWalletEnabled {
		return nil, service.ErrTeamMemberWalletDisabled
	}

	plan.hasExisting = true
	err = tx.QueryRowContext(ctx, `SELECT team_id, status, suspension_reason FROM team_api_key_bindings WHERE api_key_id=$1`, keyID).
		Scan(&plan.existingTeamID, &plan.existingStatus, &plan.existingReason)
	if errors.Is(err, sql.ErrNoRows) {
		plan.hasExisting = false
	} else if err != nil {
		return nil, err
	}

	// Allow toggling fallback mode (team <-> team_then_personal) on an already-active binding for this team,
	// while still enforcing allow_member_create_key when binding a new key or reactivating a parked/revoked one.
	alreadyActiveInTeam := plan.hasExisting && plan.existingTeamID == plan.teamID && plan.existingStatus == "active"
	if memberRole == "member" && !allowMemberCreate && !alreadyActiveInTeam {
		return nil, service.ErrTeamMemberKeyCreateDisabled
	}

	var memberAllowedGroupIDs []int64
	if len(memberAllowedGroupsRaw) > 0 {
		_ = json.Unmarshal(memberAllowedGroupsRaw, &memberAllowedGroupIDs)
	}

	// Enforce group eligibility for ALL team billing modes (both strict `team` and `team_then_personal`):
	// a key binds a single group, so allowing team mode on an ineligible group would silently bill personal
	// on 100% of requests while appearing as a team key in the UI.
	if effectiveGroupID != nil && *effectiveGroupID > 0 {
		var exclusive bool
		var subType string
		err := tx.QueryRowContext(ctx, `SELECT is_exclusive, subscription_type FROM groups WHERE id=$1 AND status='active' AND deleted_at IS NULL`, *effectiveGroupID).Scan(&exclusive, &subType)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrTeamInvalid
		}
		if err != nil {
			return nil, err
		}
		if subType != "standard" {
			return nil, service.ErrTeamSubscriptionGroupUnsupported
		}
		var teamWhitelistAllowed, teamExclusiveAllowed bool
		err = tx.QueryRowContext(ctx, `SELECT
			(jsonb_array_length(t.allowed_group_ids)=0 OR t.allowed_group_ids @> jsonb_build_array($2::bigint)),
			(NOT $3 OR EXISTS(SELECT 1 FROM user_allowed_groups g WHERE g.user_id=$4 AND g.group_id=$2))
			FROM teams t WHERE t.id=$1`, plan.teamID, *effectiveGroupID, exclusive, principalID).Scan(&teamWhitelistAllowed, &teamExclusiveAllowed)
		if err != nil {
			return nil, err
		}
		if !teamExclusiveAllowed {
			return nil, service.ErrTeamExclusiveGroupNotAuthorized
		}
		if !teamWhitelistAllowed || (len(memberAllowedGroupIDs) > 0 && !slices.Contains(memberAllowedGroupIDs, *effectiveGroupID)) {
			return nil, service.ErrTeamGroupNotAllowed
		}
	}

	if defaultProjectID != nil && *defaultProjectID > 0 {
		var validProject bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM team_projects WHERE team_id=$1 AND id=$2 AND status='active')`, plan.teamID, *defaultProjectID).Scan(&validProject); err != nil {
			return nil, err
		}
		if !validProject {
			return nil, service.ErrTeamInvalid
		}
	}

	if plan.hasExisting && plan.existingTeamID == plan.teamID {
		// Never allow self-service toggling to clear a moderation or member-freeze hold.
		if plan.existingStatus == "suspended" && plan.existingReason != "" && plan.existingReason != "personal_mode" {
			return nil, service.ErrTeamKeyBindingSuspended
		}
	} else {
		// Check key quotas before adding a new active binding in this team.
		var teamCount, memberCount int
		if err := tx.QueryRowContext(ctx, `SELECT
			COUNT(b.api_key_id),
			COUNT(b.api_key_id) FILTER (WHERE b.member_user_id = $2)
			FROM team_api_key_bindings b
			WHERE b.team_id = $1 AND b.status <> 'revoked'`, plan.teamID, userID).Scan(&teamCount, &memberCount); err != nil {
			return nil, err
		}
		if (plan.teamMaxKeys > 0 && teamCount >= plan.teamMaxKeys) || (plan.memberMaxKeys > 0 && memberCount >= plan.memberMaxKeys) {
			return nil, service.ErrTeamKeyLimit
		}
	}

	return plan, nil
}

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
		plan, err := prepareUnifiedAPIKeyWalletPolicyTx(ctx, tx, userID, keyID, groupID, mode, defaultProjectID, true)
		if err != nil {
			return err
		}

		if plan.mode == service.WalletBillingModePersonal {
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

		if plan.hasExisting && plan.existingTeamID == plan.teamID {
			if plan.existingStatus == "revoked" {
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
			if plan.hasExisting {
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
			) VALUES($1, $2, $3, 'member', 'active', $4, $3)`, keyID, plan.teamID, userID, projVal); err != nil {
				return err
			}
		}

		if _, err := tx.ExecContext(ctx, `INSERT INTO api_key_wallet_policies(api_key_id, billing_mode, updated_at)
			VALUES($1, $2, NOW())
			ON CONFLICT (api_key_id) DO UPDATE SET billing_mode = EXCLUDED.billing_mode, updated_at = NOW()`,
			keyID, plan.mode); err != nil {
			return err
		}
		return teamAudit(ctx, tx, plan.teamID, userID, "key.wallet_policy", "api_key", keyID)
	})
}
