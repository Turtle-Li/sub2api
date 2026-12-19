package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"entgo.io/ent/dialect"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func (r *apiKeyRepository) ReadTeamGatewayProject(ctx context.Context, teamID int64, code string) (*service.TeamProjectAttribution, error) {
	if r.sql == nil {
		return nil, fmt.Errorf("team project database unavailable")
	}
	var raw []byte
	rows, err := r.sql.QueryContext(ctx, `SELECT to_jsonb(p) FROM team_projects p WHERE team_id=$1 AND code=$2 AND status='active'`, teamID, code)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return nil, rows.Err()
	}
	if err := rows.Scan(&raw); err != nil {
		return nil, err
	}
	var result service.TeamProjectAttribution
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

const memberPersonalEffectiveConcurrencySQL = `CASE WHEN u.id IS NULL THEN 0 WHEN u.concurrency<=0 THEN 0 ELSE GREATEST(u.concurrency,COALESCE((SELECT mt.reference_concurrency FROM user_membership_status ums JOIN membership_tiers mt ON mt.level=ums.level WHERE ums.user_id=u.id),u.concurrency)) END`

func (r *apiKeyRepository) attachTeamSnapshot(ctx context.Context, key *service.APIKey) error {
	// Non-Postgres Ent fixtures do not apply PostgreSQL feature migrations.
	if r.client.Driver().Dialect() != dialect.Postgres {
		return nil
	}
	if r.sql == nil {
		return fmt.Errorf("team key classification is unavailable")
	}
	rows, err := r.sql.QueryContext(ctx, `SELECT p.team_id, b.team_id,
		CASE WHEN t.id IS NULL OR b.api_key_id IS NULL THEN NULL ELSE jsonb_build_object(
		 'billing_mode',t.billing_mode,'overage_policy',t.overage_policy,'policy_version',t.subscription_policy_version,
   'subscription_currency',CASE WHEN t.billing_mode='seat_subscription' THEN `+teamSubscriptionCurrency+` END,
   'active_cycle',CASE WHEN c.id IS NOT NULL THEN jsonb_build_object('id',c.id,'expires_at',c.expires_at) END,
   'active_seat',CASE WHEN s.id IS NOT NULL THEN jsonb_build_object('id',s.id,'seat_no',s.seat_no,'assignment_version',s.assignment_version,
      'quota_limit',s.quota_limit::text,'used_amount',s.used_amount::text,'reserved_amount',s.reserved_amount::text,
      'remaining_amount',GREATEST(0,s.quota_limit-s.used_amount-s.reserved_amount)::numeric(20,8)::text) END,
   'had_expired_seat',CASE WHEN t.billing_mode='seat_subscription' AND c.id IS NULL THEN `+teamHadExpiredSeatSQL+` ELSE FALSE END,
   'team_id',t.id,'principal_user_id',t.principal_user_id,'team_status',CASE WHEN t.deleted_at IS NULL THEN t.status ELSE 'archived' END,
		 'billing_timezone',t.billing_timezone,'pending_billing_timezone',t.pending_billing_timezone,
		 'timezone_effective_at',t.timezone_effective_at,'low_balance_alert_threshold',t.low_balance_alert_threshold,
		 'member_user_id',b.member_user_id,'member_user_status',u.status,'member_status',m.status,'member_role',m.role,
		 'member_wallet_disabled',(m.user_id IS NOT NULL AND NOT COALESCE(m.wallet_enabled,TRUE)),
		 'member_personal_concurrency',`+memberPersonalEffectiveConcurrencySQL+`,
		 'is_unified_key',FALSE,
		 'key_scope',b.key_scope,'binding_status',b.status,'default_project_id',b.default_project_id,
		 'allowed_project_ids',b.allowed_project_ids,'allow_header_project_override',b.allow_header_project_override,
		 'team',to_jsonb(t)-'invoice_profile','member',to_jsonb(m),'binding',to_jsonb(b),
		 'projects',COALESCE((SELECT jsonb_agg(to_jsonb(pr)) FROM team_projects pr WHERE pr.team_id=t.id
		     AND (pr.id=b.default_project_id OR b.allowed_project_ids @> jsonb_build_array(pr.id))), '[]'::jsonb)
		) END
		FROM (SELECT $1::bigint AS user_id, $2::bigint AS api_key_id) q
		LEFT JOIN team_principals p ON p.user_id=q.user_id
		LEFT JOIN team_api_key_bindings b ON b.api_key_id=q.api_key_id
		LEFT JOIN teams t ON t.id=p.team_id AND t.id=b.team_id AND t.principal_user_id=q.user_id
		LEFT JOIN team_members m ON m.team_id=t.id AND m.user_id=b.member_user_id
		LEFT JOIN team_subscription_cycles c ON c.team_id=t.id AND `+teamSubscriptionCurrent+`
  LEFT JOIN team_subscription_seats s ON s.cycle_id=c.id AND s.assigned_user_id=b.member_user_id AND b.key_scope='member'
  LEFT JOIN users u ON u.id=b.member_user_id AND u.deleted_at IS NULL`, key.UserID, key.ID)
	if err != nil {
		return fmt.Errorf("classify API key ownership: %w", err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return fmt.Errorf("team key classification returned no row")
	}
	var principalTeam, bindingTeam sql.NullInt64
	var snapshot []byte
	if err := rows.Scan(&principalTeam, &bindingTeam, &snapshot); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	// Legacy principal-owned team key path.
	if principalTeam.Valid || (key.User != nil && service.IsTeamPrincipalEmail(key.User.Email)) {
		if !principalTeam.Valid || !bindingTeam.Valid || principalTeam.Int64 != bindingTeam.Int64 || len(snapshot) == 0 {
			return fmt.Errorf("team key binding is missing or inconsistent")
		}
		var team service.APIKeyTeamSnapshot
		if err := json.Unmarshal(snapshot, &team); err != nil {
			return fmt.Errorf("decode team key policy: %w", err)
		}
		key.Team = &team
		key.WalletBillingMode = service.WalletBillingModeTeam
		return nil
	}

	// Unified user-owned API key path: read api_key_wallet_policies (if migrated).
	if err := r.attachUnifiedTeamSnapshot(ctx, key); err != nil {
		return err
	}
	return nil
}

func (r *apiKeyRepository) attachUnifiedTeamSnapshot(ctx context.Context, key *service.APIKey) error {
	var rawMode string
	policyRows, err := r.sql.QueryContext(ctx, `SELECT billing_mode FROM api_key_wallet_policies WHERE api_key_id = $1`, key.ID)
	if err != nil {
		if isUndefinedTableDBError(err) {
			key.WalletBillingMode = service.WalletBillingModePersonal
			return nil
		}
		return fmt.Errorf("read api key wallet policy: %w", err)
	}
	hasPolicy := policyRows.Next()
	if hasPolicy {
		err = policyRows.Scan(&rawMode)
	}
	closeErr := policyRows.Close()
	if err != nil {
		return fmt.Errorf("scan api key wallet policy: %w", err)
	}
	if closeErr != nil {
		return closeErr
	}
	if !hasPolicy {
		key.WalletBillingMode = service.WalletBillingModePersonal
		return nil
	}
	mode := service.NormalizeWalletBillingMode(rawMode)
	key.WalletBillingMode = mode
	if mode == service.WalletBillingModePersonal {
		return nil
	}
	key.OwnerUserID = key.UserID
	key.OwnerUser = key.User
	personalEff := 0
	if key.User != nil {
		personalEff = key.User.EffectiveConcurrency()
	}

	var snapshotBytes []byte
	var principalID int64
	var principalEmail, principalUsername, principalStatus, principalRole string
	var principalBalance float64
	var principalConc, principalRPMLimit int
	var principalRestrictPublic bool
	var principalAllowedGroups pq.Int64Array

	teamRows, err := r.sql.QueryContext(ctx, `
		WITH target_team AS (
			SELECT m.team_id
			FROM team_members m
			JOIN teams t ON t.id = m.team_id
			WHERE m.user_id = $1
			  AND m.status <> 'removed'
			  AND t.status <> 'archived'
			  AND t.deleted_at IS NULL
			ORDER BY m.joined_at ASC, m.id ASC
			LIMIT 1
		)
		SELECT
			pu.id,
			pu.email,
			COALESCE(pu.username, ''),
			pu.status,
			pu.role,
			COALESCE(pu.balance, 0)::double precision,
			CASE WHEN pu.concurrency <= 0 THEN 0 ELSE GREATEST(pu.concurrency, COALESCE((SELECT mt.reference_concurrency FROM user_membership_status ums JOIN membership_tiers mt ON mt.level = ums.level WHERE ums.user_id = pu.id), pu.concurrency)) END,
			COALESCE(pu.rpm_limit, 0),
			COALESCE(pu.restrict_public_groups, FALSE),
			COALESCE((SELECT array_agg(uag.group_id ORDER BY uag.group_id) FROM user_allowed_groups uag WHERE uag.user_id = pu.id), '{}'::bigint[]),
			jsonb_build_object(
				'billing_mode', t.billing_mode,
				'overage_policy', t.overage_policy,
				'policy_version', t.subscription_policy_version,
				'subscription_currency', CASE WHEN t.billing_mode = 'seat_subscription' THEN `+teamSubscriptionCurrency+` END,
				'active_cycle', CASE WHEN c.id IS NOT NULL THEN jsonb_build_object('id', c.id, 'expires_at', c.expires_at) END,
				'active_seat', CASE WHEN s.id IS NOT NULL THEN jsonb_build_object(
					'id', s.id, 'seat_no', s.seat_no, 'assignment_version', s.assignment_version,
					'quota_limit', s.quota_limit::text, 'used_amount', s.used_amount::text, 'reserved_amount', s.reserved_amount::text,
					'remaining_amount', GREATEST(0, s.quota_limit - s.used_amount - s.reserved_amount)::numeric(20,8)::text
				) END,
				'had_expired_seat', CASE WHEN t.billing_mode = 'seat_subscription' AND c.id IS NULL THEN `+teamHadExpiredSeatSQL+` ELSE FALSE END,
				'team_id', t.id,
				'principal_user_id', t.principal_user_id,
				'team_status', CASE WHEN t.deleted_at IS NULL THEN t.status ELSE 'archived' END,
				'billing_timezone', t.billing_timezone,
				'pending_billing_timezone', t.pending_billing_timezone,
				'timezone_effective_at', t.timezone_effective_at,
				'low_balance_alert_threshold', t.low_balance_alert_threshold,
				'member_user_id', m.user_id,
				'member_user_status', u.status,
				'member_status', m.status,
				'member_role', m.role,
				'member_wallet_disabled', NOT COALESCE(m.wallet_enabled, TRUE),
				'member_personal_concurrency', $3::int,
				'is_unified_key', TRUE,
				'key_scope', 'member',
				'binding_status', COALESCE(b.status, 'active'),
				'default_project_id', b.default_project_id,
				'allowed_project_ids', COALESCE(b.allowed_project_ids, '[]'::jsonb),
				'allow_header_project_override', COALESCE(b.allow_header_project_override, FALSE),
				'team', to_jsonb(t) - 'invoice_profile',
				'member', to_jsonb(m),
				'binding', COALESCE(to_jsonb(b), '{}'::jsonb),
				'projects', COALESCE((
					SELECT jsonb_agg(to_jsonb(pr))
					FROM team_projects pr
					WHERE pr.team_id = t.id
					  AND b.api_key_id IS NOT NULL
					  AND (pr.id = b.default_project_id OR b.allowed_project_ids @> jsonb_build_array(pr.id))
				), '[]'::jsonb)
			)
		FROM target_team tt
		JOIN teams t ON t.id = tt.team_id
		JOIN users pu ON pu.id = t.principal_user_id AND pu.deleted_at IS NULL
		JOIN team_members m ON m.team_id = t.id AND m.user_id = $1
		JOIN users u ON u.id = m.user_id AND u.deleted_at IS NULL
		LEFT JOIN team_api_key_bindings b ON b.api_key_id = $2 AND b.team_id = t.id
		LEFT JOIN team_subscription_cycles c ON c.team_id = t.id AND `+teamSubscriptionCurrent+`
		LEFT JOIN team_subscription_seats s ON s.cycle_id = c.id AND s.assigned_user_id = m.user_id
	`, key.UserID, key.ID, personalEff)
	if err != nil {
		return fmt.Errorf("load unified team snapshot: %w", err)
	}
	defer func() { _ = teamRows.Close() }()
	if !teamRows.Next() {
		if err := teamRows.Err(); err != nil {
			return fmt.Errorf("load unified team snapshot: %w", err)
		}
		// User no longer belongs to any active team; leave Team nil so gateway handles fallback/deny cleanly.
		return nil
	}
	if err := teamRows.Scan(
		&principalID,
		&principalEmail,
		&principalUsername,
		&principalStatus,
		&principalRole,
		&principalBalance,
		&principalConc,
		&principalRPMLimit,
		&principalRestrictPublic,
		&principalAllowedGroups,
		&snapshotBytes,
	); err != nil {
		return fmt.Errorf("scan unified team snapshot: %w", err)
	}
	if err := teamRows.Err(); err != nil {
		return fmt.Errorf("iterate unified team snapshot: %w", err)
	}
	var snap service.APIKeyTeamSnapshot
	if err := json.Unmarshal(snapshotBytes, &snap); err != nil {
		return fmt.Errorf("decode unified team snapshot: %w", err)
	}
	key.Team = &snap
	key.TeamPrincipalUser = &service.User{
		ID:                   principalID,
		Email:                principalEmail,
		Username:             principalUsername,
		Status:               principalStatus,
		Role:                 principalRole,
		Balance:              principalBalance,
		Concurrency:          principalConc,
		RPMLimit:             principalRPMLimit,
		RestrictPublicGroups: principalRestrictPublic,
		AllowedGroups:        []int64(principalAllowedGroups),
	}
	return nil
}

func rejectTeamPrincipalTx(ctx context.Context, tx *sql.Tx, id int64) error {
	var team bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM team_principals WHERE user_id=$1)`, id).Scan(&team); err != nil {
		return err
	}
	if team {
		return service.ErrTeamEndpointNotSupported
	}
	return nil
}
