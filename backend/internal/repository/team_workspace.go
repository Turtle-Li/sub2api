package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type TeamWorkspaceRepository struct {
	affiliate      *service.AffiliateService
	db             *sql.DB
	concurrency    *service.ConcurrencyService
	balance        *service.BillingCacheService
	groupRateCache interface{ InvalidateUserGroupRates(int64) }
}

func NewTeamWorkspaceRepository(db *sql.DB, concurrency *service.ConcurrencyService, balance *service.BillingCacheService) *TeamWorkspaceRepository {
	return &TeamWorkspaceRepository{db: db, concurrency: concurrency, balance: balance}
}

func ProvideTeamWorkspaceRepository(db *sql.DB, concurrency *service.ConcurrencyService, balance *service.BillingCacheService, groupRates service.UserGroupRateRepository, affiliate *service.AffiliateService) *TeamWorkspaceRepository {
	repo := NewTeamWorkspaceRepository(db, concurrency, balance)
	repo.affiliate = affiliate
	repo.groupRateCache, _ = groupRates.(interface{ InvalidateUserGroupRates(int64) })
	return repo
}

type teamAccess struct {
	principalID, ownerID int64
	status, role         string
	walletEnabled        bool
}

func (a teamAccess) manager() bool {
	return a.role == "owner" || a.role == "admin" || a.role == "site_admin"
}

type teamQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readTeamAccess(ctx context.Context, q teamQueryer, teamID, actor int64, siteAdmin, lock bool) (a teamAccess, err error) {
	query := `SELECT t.principal_user_id,t.owner_user_id,t.status,
		CASE WHEN $3::boolean THEN 'site_admin' ELSE m.role END,
		CASE WHEN $3::boolean THEN TRUE ELSE COALESCE(m.wallet_enabled,TRUE) END
		FROM teams t
		JOIN users u ON u.id=$2 AND u.status='active' AND u.deleted_at IS NULL
		LEFT JOIN team_members m ON m.team_id=t.id AND m.user_id=u.id AND m.status='active'
		WHERE t.id=$1 AND (($3::boolean AND u.role='admin') OR (NOT $3::boolean AND m.role IS NOT NULL))`
	if lock {
		query += ` FOR NO KEY UPDATE OF t`
	}
	err = q.QueryRowContext(ctx, query, teamID, actor, siteAdmin).Scan(&a.principalID, &a.ownerID, &a.status, &a.role, &a.walletEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		return a, service.ErrTeamNotFound
	}
	if err != nil || !lock {
		return a, err
	}
	// A waited row lock may retain a joined membership from its statement
	// snapshot. Recheck in a new statement after obtaining the team lock.
	return readTeamAccess(ctx, q, teamID, actor, siteAdmin, false)
}

func translateTeamError(err error) error {
	var pg *pq.Error
	if errors.As(err, &pg) && pg.Code == "23505" {
		if pg.Constraint == "idx_team_members_single_active_user" {
			return service.ErrUserAlreadyInTeam
		}
		return service.ErrTeamConflict
	}
	if errors.As(err, &pg) && pg.Constraint == "team_principal_protected" {
		return service.ErrTeamPrincipalProtected
	}
	return err
}

func (r *TeamWorkspaceRepository) write(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = fn(tx); err != nil {
		return translateTeamError(err)
	}
	return translateTeamError(tx.Commit())
}

func teamAudit(ctx context.Context, tx *sql.Tx, teamID, actor int64, action, targetType string, targetID int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO team_audit_logs(team_id,actor_user_id,action,target_type,target_id) VALUES($1,$2,$3,$4,$5::bigint::text)`, teamID, actor, action, targetType, targetID)
	return err
}

const teamEmptyPredicate = `(
	u.balance = 0 AND u.frozen_balance = 0 AND u.wallet_available_paid = 0 AND u.wallet_frozen_paid = 0
	AND NOT EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = t.id AND tm.user_id <> t.owner_user_id)
	AND NOT EXISTS (SELECT 1 FROM team_api_key_bindings tb WHERE tb.team_id = t.id AND tb.status <> 'revoked')
	AND NOT EXISTS (SELECT 1 FROM team_wallet_ledger tl WHERE tl.team_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM team_payment_orders tpo WHERE tpo.team_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM payment_orders po WHERE po.user_id = t.principal_user_id)
	AND NOT EXISTS (SELECT 1 FROM wallet_principal_events wpe WHERE wpe.user_id = t.principal_user_id)
	AND NOT EXISTS (SELECT 1 FROM team_usage_attributions tua WHERE tua.team_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM cli_team_budget_holds bh WHERE bh.team_id = t.id)
	AND NOT EXISTS (SELECT 1 FROM team_subscription_cycles c WHERE c.team_id=t.id)
 AND NOT EXISTS (SELECT 1 FROM team_redeem_codes c WHERE c.used_by_team_id=t.id OR c.bind_team_id=t.id)
 AND NOT EXISTS (SELECT 1 FROM usage_logs ul WHERE ul.user_id = t.principal_user_id)
)`

var teamView = `jsonb_build_object('id',t.id,'slug',t.slug,'name',t.name,'description',t.description,
	'owner_user_id',t.owner_user_id,'status',t.status,'role',$2::text,'allow_member_create_key',t.allow_member_create_key,'created_at',t.created_at,'updated_at',t.updated_at,
	'owner_email',COALESCE((SELECT ou.email FROM users ou WHERE ou.id=t.owner_user_id AND ou.deleted_at IS NULL),''),
	'owner_username',COALESCE((SELECT ou.username FROM users ou WHERE ou.id=t.owner_user_id AND ou.deleted_at IS NULL),''),
	'member_count',(SELECT COUNT(*) FROM team_members tm WHERE tm.team_id=t.id AND tm.status='active'),
	'allowed_group_ids',t.allowed_group_ids,
	'exclusive_group_ids',COALESCE((SELECT jsonb_agg(g.id ORDER BY g.id) FROM user_allowed_groups uag JOIN groups g ON g.id=uag.group_id WHERE uag.user_id=t.principal_user_id AND g.is_exclusive=TRUE AND g.status='active' AND g.deleted_at IS NULL),'[]'::jsonb))
	|| ` + teamSubscriptionSummary("$2::text") + `
	|| CASE WHEN $2::text IN ('owner','admin','site_admin') THEN jsonb_build_object(
	'billing_timezone',t.billing_timezone,'pending_billing_timezone',t.pending_billing_timezone,'timezone_effective_at',t.timezone_effective_at,
	'daily_budget_cap',t.daily_budget_cap,'monthly_budget_cap',t.monthly_budget_cap,'alert_threshold_pct',t.alert_threshold_pct,
	'low_balance_alert_threshold',t.low_balance_alert_threshold,
	'max_members',t.max_members,'max_api_keys',t.max_api_keys,'concurrency',u.concurrency,'rpm_limit',u.rpm_limit,
	'max_custom_voices',t.max_custom_voices,
	'storage_quota_mb',t.storage_quota_mb,
	'effective_concurrency',CASE WHEN u.concurrency<=0 THEN 0 ELSE GREATEST(u.concurrency,COALESCE((SELECT mt.reference_concurrency FROM user_membership_status ums JOIN membership_tiers mt ON mt.level=ums.level WHERE ums.user_id=t.principal_user_id),u.concurrency)) END,
	'membership_level',COALESCE((SELECT ums.level FROM user_membership_status ums WHERE ums.user_id=t.principal_user_id),0),
	'membership_concurrency',(SELECT mt.reference_concurrency FROM user_membership_status ums JOIN membership_tiers mt ON mt.level=ums.level WHERE ums.user_id=t.principal_user_id),
	'membership_max_custom_voices',COALESCE((SELECT COALESCE(mt.max_custom_voices,ums.level) FROM user_membership_status ums JOIN membership_tiers mt ON mt.level=ums.level WHERE ums.user_id=t.principal_user_id),0),
	'effective_max_custom_voices',CASE WHEN t.max_custom_voices<=0 THEN 0 ELSE GREATEST(t.max_custom_voices,COALESCE((SELECT COALESCE(mt.max_custom_voices,ums.level) FROM user_membership_status ums JOIN membership_tiers mt ON mt.level=ums.level WHERE ums.user_id=t.principal_user_id),0)) END,
	'membership_storage_quota_mb',COALESCE((SELECT mt.media_storage_quota_mb FROM user_membership_status ums JOIN membership_tiers mt ON mt.level=ums.level WHERE ums.user_id=t.principal_user_id),512),
	'effective_storage_quota_mb',CASE WHEN t.storage_quota_mb<=0 THEN 0 ELSE GREATEST(t.storage_quota_mb,COALESCE((SELECT mt.media_storage_quota_mb FROM user_membership_status ums JOIN membership_tiers mt ON mt.level=ums.level WHERE ums.user_id=t.principal_user_id),512)) END,
	'used_storage_bytes',(SELECT COALESCE(SUM(dai.byte_size),0) FROM digital_asset_items dai JOIN digital_assets da ON da.id=dai.asset_id WHERE da.owner_space='team' AND da.owner_team_id=t.id AND da.deleted_at IS NULL),
	'used_custom_voices',(SELECT COUNT(*) FROM user_custom_voices ucv WHERE ucv.team_id=t.id AND ucv.deleted_at IS NULL AND ucv.status IN ('pending','ready','pending_reconcile')),
	'pending_voice_capacity_requests',(SELECT COUNT(*) FROM team_voice_capacity_requests vcr WHERE vcr.team_id=t.id AND vcr.status='pending'),
	'balance',u.balance,'frozen_balance',u.frozen_balance,
	'group_rate_factor',t.group_rate_factor,
	'group_rate_multipliers',COALESCE((SELECT jsonb_object_agg(r.group_id::text,r.rate_multiplier) FROM user_group_rate_multipliers r WHERE r.user_id=t.principal_user_id),'{}'::jsonb),
	'can_delete',` + teamEmptyPredicate + `,
	'allowed_models',t.allowed_models,'invoice_profile',t.invoice_profile) || ` + teamBudgetProjection("team", "t.id") + ` ELSE '{}'::jsonb END`

func teamDocument(ctx context.Context, q teamQueryer, teamID int64, role string) (json.RawMessage, error) {
	return teamDocumentWithWallet(ctx, q, teamID, role, true)
}

func teamDocumentWithWallet(ctx context.Context, q teamQueryer, teamID int64, role string, walletEnabled bool) (json.RawMessage, error) {
	var doc json.RawMessage
	err := q.QueryRowContext(ctx, `SELECT (`+teamView+`) || jsonb_build_object('my_wallet_enabled',$3::boolean) FROM teams t JOIN users u ON u.id=t.principal_user_id WHERE t.id=$1`, teamID, role, walletEnabled).Scan(&doc)
	return doc, err
}

func (r *TeamWorkspaceRepository) Create(ctx context.Context, actor int64, input service.TeamCreate) (json.RawMessage, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	var doc json.RawMessage
	err := r.write(ctx, func(tx *sql.Tx) error {
		var role, mode string
		var canCreateTeam bool
		if err := tx.QueryRowContext(ctx, `SELECT u.role,u.can_create_team,COALESCE(p.billing_mode,'balance') FROM users u
			LEFT JOIN user_team_creation_policies p ON p.user_id=u.id WHERE u.id=$1
			AND u.status='active' AND u.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM team_principals WHERE user_id=u.id)`, actor).Scan(&role, &canCreateTeam, &mode); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return service.ErrTeamForbidden
			}
			return err
		}
		if role != service.RoleAdmin && !canCreateTeam {
			return service.ErrTeamCreatePermissionRequired
		}
		if mode == service.TeamBillingSeat {
			if err := requireTeamSubscriptionWrites(ctx, tx, false); err != nil {
				return err
			}
		}
		teamID, err := createTeamWorkspaceTx(ctx, tx, actor, input, "UTC", mode)
		if err != nil {
			return err
		}
		doc, err = teamDocument(ctx, tx, teamID, "owner")
		return err
	})
	if err == nil {
		service.InvalidateCLITeamBillingCache(actor)
	}
	return doc, err
}

func requireSingleTeamMembershipTx(ctx context.Context, tx *sql.Tx, userID, excludeTeamID int64) error {
	var lockedID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 AND status='active' AND deleted_at IS NULL FOR UPDATE`, userID).Scan(&lockedID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamForbidden
		}
		return err
	}
	var exists bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM team_members m
		JOIN teams t ON t.id = m.team_id
		WHERE m.user_id = $1
		  AND m.status <> 'removed'
		  AND t.status <> 'archived'
		  AND ($2 <= 0 OR m.team_id <> $2)
	)`, userID, excludeTeamID).Scan(&exists)
	if err != nil {
		return err
	}
	if exists {
		return service.ErrUserAlreadyInTeam
	}
	return nil
}

func createTeamWorkspaceTx(ctx context.Context, tx *sql.Tx, actor int64, input service.TeamCreate, timezone, mode string) (int64, error) {
	if err := requireSingleTeamMembershipTx(ctx, tx, actor, 0); err != nil {
		return 0, err
	}
	var teamID, principal int64
	if err := tx.QueryRowContext(ctx, `SELECT nextval(pg_get_serial_sequence('teams','id'))`).Scan(&teamID); err != nil {
		return 0, err
	}
	email := fmt.Sprintf("team-principal-%d%s", teamID, service.TeamPrincipalEmailDomain)
	if err := tx.QueryRowContext(ctx, `INSERT INTO users(email,password_hash,role,status,balance,bonus_balance,concurrency,rpm_limit,balance_notify_enabled,restrict_public_groups)
		VALUES($1,'!TEAM_PRINCIPAL_NO_LOGIN!','user','active',0,0,$2,0,FALSE,FALSE) RETURNING id`, email, service.DefaultTeamConcurrency).Scan(&principal); err != nil {
		return 0, err
	}
	for _, statement := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO teams(id,slug,name,description,owner_user_id,principal_user_id,billing_timezone,billing_mode,overage_policy,max_custom_voices,storage_quota_mb) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'block',$9,$10)`, []any{teamID, input.Slug, input.Name, input.Description, actor, principal, timezone, mode, service.DefaultTeamMaxCustomVoices, service.DefaultTeamStorageQuotaMB}},
		{`INSERT INTO team_principals(user_id,team_id) VALUES($1,$2)`, []any{principal, teamID}},
		{`INSERT INTO team_members(team_id,user_id,role,concurrency_limit) VALUES($1,$2,'owner',0)`, []any{teamID, actor}},
	} {
		if _, err := tx.ExecContext(ctx, statement.query, statement.args...); err != nil {
			return 0, err
		}
	}
	if err := teamAudit(ctx, tx, teamID, actor, "team.create", "team", teamID); err != nil {
		return 0, err
	}
	return teamID, nil
}

func teamJSONRows(ctx context.Context, q teamQueryer, query string, args ...any) ([]json.RawMessage, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := []json.RawMessage{}
	for rows.Next() {
		var row json.RawMessage
		if err = rows.Scan(&row); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func (r *TeamWorkspaceRepository) List(ctx context.Context, actor int64, siteAdmin bool, after int64, limit int) ([]json.RawMessage, error) {
	const roleView = `CASE WHEN $2::boolean THEN 'site_admin' ELSE m.role END`
	const walletEnabledView = `CASE WHEN $2::boolean THEN TRUE ELSE COALESCE(m.wallet_enabled,TRUE) END`
	const memberAllowedGroupsView = `CASE WHEN $2::boolean THEN '[]'::jsonb ELSE COALESCE(m.allowed_group_ids,'[]'::jsonb) END`
	rows, err := r.db.QueryContext(ctx, `SELECT t.principal_user_id, (`+strings.ReplaceAll(teamView, "$2::text", "("+roleView+")")+`) || jsonb_build_object('my_wallet_enabled',`+walletEnabledView+`,'my_allowed_group_ids',`+memberAllowedGroupsView+`) FROM teams t
		JOIN users u ON u.id=t.principal_user_id JOIN users actor ON actor.id=$1 AND actor.status='active' AND actor.deleted_at IS NULL
		LEFT JOIN team_members m ON m.team_id=t.id AND m.user_id=actor.id AND m.status='active'
		WHERE t.id>$3 AND (($2::boolean AND actor.role='admin') OR (NOT $2::boolean AND m.role IS NOT NULL AND t.status<>'archived' AND t.deleted_at IS NULL))
		ORDER BY t.id LIMIT $4`, actor, siteAdmin, after, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := []json.RawMessage{}
	principals := []int64{}
	for rows.Next() {
		var principalID int64
		var doc json.RawMessage
		if err = rows.Scan(&principalID, &doc); err != nil {
			return nil, err
		}
		principals = append(principals, principalID)
		result = append(result, doc)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if siteAdmin && len(result) > 0 && r.concurrency != nil {
		batch := make([]service.UserWithConcurrency, len(principals))
		for i, pid := range principals {
			batch[i] = service.UserWithConcurrency{ID: pid, MaxConcurrency: 1}
		}
		if loadMap, loadErr := r.concurrency.GetUsersLoadBatch(ctx, batch); loadErr == nil {
			for i, pid := range principals {
				current := 0
				if info := loadMap[pid]; info != nil {
					current = info.CurrentConcurrency
				}
				var obj map[string]any
				if err := json.Unmarshal(result[i], &obj); err == nil {
					obj["current_concurrency"] = current
					if patched, err := json.Marshal(obj); err == nil {
						result[i] = patched
					}
				}
			}
		}
	}
	return result, nil
}

func (r *TeamWorkspaceRepository) Get(ctx context.Context, teamID, actor int64, siteAdmin bool) (json.RawMessage, error) {
	a, err := readTeamAccess(ctx, r.db, teamID, actor, siteAdmin, false)
	if err != nil {
		return nil, err
	}
	return teamDocumentWithWallet(ctx, r.db, teamID, a.role, a.walletEnabled)
}

func (r *TeamWorkspaceRepository) Update(ctx context.Context, teamID, actor int64, input service.TeamUpdate) (json.RawMessage, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	var doc json.RawMessage
	var fence *service.UserConcurrencyAuthorizationFenceMutation
	err := r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actor, false, true)
		if err != nil {
			return err
		}
		if a.role != "owner" {
			return service.ErrTeamForbidden
		}
		if a.status != "active" {
			return service.ErrTeamInactive
		}
		// Security guard: platform-governed team quotas (concurrency, rpm_limit, max_members, max_api_keys)
		// cannot be self-elevated by a team owner. Downward tightening or keeping the same value remains allowed;
		// raising quotas requires membership tier upgrades or site-admin approval via AdminUpdateQuotas.
		var curMaxMembers, curMaxAPIKeys, curConcurrency, curRPMLimit int
		if err = tx.QueryRowContext(ctx, `SELECT t.max_members, t.max_api_keys, u.concurrency, u.rpm_limit
			FROM teams t JOIN users u ON u.id = t.principal_user_id
			WHERE t.id = $1`, teamID).Scan(&curMaxMembers, &curMaxAPIKeys, &curConcurrency, &curRPMLimit); err != nil {
			return err
		}
		if input.MaxMembers != nil && *input.MaxMembers > curMaxMembers {
			return service.ErrTeamQuotaElevationForbidden
		}
		if input.MaxAPIKeys != nil && *input.MaxAPIKeys > curMaxAPIKeys {
			return service.ErrTeamQuotaElevationForbidden
		}
		if input.Concurrency != nil && curConcurrency > 0 && *input.Concurrency > curConcurrency {
			return service.ErrTeamQuotaElevationForbidden
		}
		if input.RPMLimit != nil && curRPMLimit > 0 && (*input.RPMLimit == 0 || *input.RPMLimit > curRPMLimit) {
			return service.ErrTeamQuotaElevationForbidden
		}
		// Skip redundant writes on users if values are unchanged.
		effectiveConcurrencyInput := input.Concurrency
		if effectiveConcurrencyInput != nil && *effectiveConcurrencyInput == curConcurrency {
			effectiveConcurrencyInput = nil
		}
		effectiveRPMInput := input.RPMLimit
		if effectiveRPMInput != nil && *effectiveRPMInput == curRPMLimit {
			effectiveRPMInput = nil
		}
		if input.MaxMembers != nil {
			now, err := teamSubscriptionNow(ctx, tx)
			if err != nil {
				return err
			}
			active, err := AdvanceTeamSubscriptionCyclesTx(ctx, tx, teamID, now)
			if err != nil {
				return err
			}
			var minimum int
			if err = tx.QueryRowContext(ctx, `SELECT GREATEST(COALESCE((SELECT seat_count FROM team_subscription_cycles WHERE id=$2),0),
    (SELECT COUNT(*) FROM team_members WHERE team_id=$1 AND status<>'removed'))`, teamID, active).Scan(&minimum); err != nil {
				return err
			}
			if *input.MaxMembers < minimum {
				return service.ErrTeamSeatLimit
			}
		}
		var models []byte
		var profile []byte
		if input.InvoiceProfile != nil {
			profile, err = json.Marshal(input.InvoiceProfile)
			if err != nil {
				return err
			}
		}
		if input.AllowedModels != nil {
			models, err = json.Marshal(input.AllowedModels)
			if err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE teams SET
			name=COALESCE($2,name),description=COALESCE($3,description),daily_budget_cap=COALESCE($4,daily_budget_cap),
			monthly_budget_cap=COALESCE($5,monthly_budget_cap),alert_threshold_pct=COALESCE($6,alert_threshold_pct),
			low_balance_alert_threshold=COALESCE($7,low_balance_alert_threshold),allow_member_create_key=COALESCE($8,allow_member_create_key),
			max_members=COALESCE($9,max_members),max_api_keys=COALESCE($10,max_api_keys),allowed_models=COALESCE($11::jsonb,allowed_models),
			invoice_profile=COALESCE($12::jsonb,invoice_profile),updated_at=NOW() WHERE id=$1`, teamID, input.Name, input.Description, input.DailyBudgetCap, input.MonthlyBudgetCap, input.AlertThresholdPct, input.LowBalanceAlertThreshold, input.AllowMemberCreateKey,
			input.MaxMembers, input.MaxAPIKeys, nullableTeamJSON(models), nullableTeamJSON(profile)); err != nil {
			return err
		}
		if input.BillingTimezone != nil {
			if _, err = tx.ExecContext(ctx, `UPDATE teams SET billing_timezone=CASE WHEN timezone_effective_at<=NOW() THEN pending_billing_timezone ELSE billing_timezone END,
				pending_billing_timezone=$2, timezone_effective_at=((date_trunc('month',NOW() AT TIME ZONE CASE WHEN timezone_effective_at<=NOW() THEN pending_billing_timezone ELSE billing_timezone END)+interval '1 month') AT TIME ZONE CASE WHEN timezone_effective_at<=NOW() THEN pending_billing_timezone ELSE billing_timezone END)
				WHERE id=$1`, teamID, *input.BillingTimezone); err != nil {
				return err
			}
		}
		if effectiveConcurrencyInput != nil || effectiveRPMInput != nil {
			var locked int64
			if err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 FOR NO KEY UPDATE`, a.principalID).Scan(&locked); err != nil {
				return err
			}
			if effectiveConcurrencyInput != nil && r.concurrency != nil {
				fence, err = r.concurrency.BeginUserConcurrencyAuthorizationFenceMutation(ctx, locked)
				if err != nil {
					return err
				}
			}
			if _, err = tx.ExecContext(ctx, `SELECT set_config('sub2api.team_workspace_mutation','team_settings',true)`); err != nil {
				return err
			}
			if effectiveConcurrencyInput != nil {
				if _, err = tx.ExecContext(ctx, `SELECT set_config('sub2api.concurrency_event_kind','SET',true),set_config('sub2api.concurrency_event_target',$1::int::text,true)`, *effectiveConcurrencyInput); err != nil {
					return err
				}
			}
			if _, err = tx.ExecContext(ctx, `UPDATE users SET concurrency=COALESCE($2,concurrency),rpm_limit=COALESCE($3,rpm_limit),updated_at=NOW() WHERE id=$1`, locked, effectiveConcurrencyInput, effectiveRPMInput); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `SELECT enqueue_auth_cache_invalidation(key) FROM api_keys WHERE user_id=$1 AND deleted_at IS NULL`, locked); err != nil {
				return err
			}
		}
		if err = teamAudit(ctx, tx, teamID, actor, "team.update", "team", teamID); err != nil {
			return err
		}
		doc, err = teamDocument(ctx, tx, teamID, a.role)
		return err
	})
	if fence != nil {
		finish := fence.Committed
		if err != nil {
			finish = fence.RolledBack
		}
		if fenceErr := finish(ctx); fenceErr != nil {
			slog.Error("team concurrency authorization fence synchronization failed", "team_id", teamID, "error", fenceErr)
		}
	}
	if err == nil {
		service.InvalidateAllCLITeamBillingCache()
	}
	return doc, err
}

func (r *TeamWorkspaceRepository) AdminUpdateQuotas(ctx context.Context, teamID, actor int64, input service.TeamAdminQuotasUpdate) (json.RawMessage, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	var doc json.RawMessage
	var fence *service.UserConcurrencyAuthorizationFenceMutation
	err := r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actor, true, true)
		if err != nil {
			return err
		}
		if a.role != "site_admin" {
			return service.ErrTeamForbidden
		}
		if a.status == "archived" {
			return service.ErrTeamInactive
		}
		if input.MaxMembers != nil {
			now, err := teamSubscriptionNow(ctx, tx)
			if err != nil {
				return err
			}
			active, err := AdvanceTeamSubscriptionCyclesTx(ctx, tx, teamID, now)
			if err != nil {
				return err
			}
			var minimum int
			if err = tx.QueryRowContext(ctx, `SELECT GREATEST(COALESCE((SELECT seat_count FROM team_subscription_cycles WHERE id=$2),0),
    (SELECT COUNT(*) FROM team_members WHERE team_id=$1 AND status<>'removed'))`, teamID, active).Scan(&minimum); err != nil {
				return err
			}
			if *input.MaxMembers < minimum {
				return service.ErrTeamSeatLimit
			}
		}
		if input.MaxMembers != nil || input.MaxAPIKeys != nil || input.MaxCustomVoices != nil || input.StorageQuotaMB != nil {
			if _, err = tx.ExecContext(ctx, `UPDATE teams SET
				max_members=COALESCE($2,max_members),
				max_api_keys=COALESCE($3,max_api_keys),
				max_custom_voices=COALESCE($4,max_custom_voices),
				storage_quota_mb=COALESCE($5,storage_quota_mb),
				updated_at=NOW()
				WHERE id=$1`, teamID, input.MaxMembers, input.MaxAPIKeys, input.MaxCustomVoices, input.StorageQuotaMB); err != nil {
				return err
			}
		}
		if input.Concurrency != nil || input.RPMLimit != nil {
			var locked int64
			if err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 FOR NO KEY UPDATE`, a.principalID).Scan(&locked); err != nil {
				return err
			}
			if input.Concurrency != nil && r.concurrency != nil {
				fence, err = r.concurrency.BeginUserConcurrencyAuthorizationFenceMutation(ctx, locked)
				if err != nil {
					return err
				}
			}
			if _, err = tx.ExecContext(ctx, `SELECT set_config('sub2api.team_workspace_mutation','team_settings',true)`); err != nil {
				return err
			}
			if input.Concurrency != nil {
				if _, err = tx.ExecContext(ctx, `SELECT set_config('sub2api.concurrency_event_kind','SET',true),set_config('sub2api.concurrency_event_target',$1::int::text,true)`, *input.Concurrency); err != nil {
					return err
				}
			}
			if _, err = tx.ExecContext(ctx, `UPDATE users SET concurrency=COALESCE($2,concurrency),rpm_limit=COALESCE($3,rpm_limit),updated_at=NOW() WHERE id=$1`, locked, input.Concurrency, input.RPMLimit); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `SELECT enqueue_auth_cache_invalidation(key) FROM api_keys WHERE user_id=$1 AND deleted_at IS NULL`, locked); err != nil {
				return err
			}
		}
		if err = teamAudit(ctx, tx, teamID, actor, "team.admin.quotas", "team", teamID); err != nil {
			return err
		}
		doc, err = teamDocument(ctx, tx, teamID, "site_admin")
		return err
	})
	if fence != nil {
		finish := fence.Committed
		if err != nil {
			finish = fence.RolledBack
		}
		if fenceErr := finish(ctx); fenceErr != nil {
			slog.Error("team admin quota concurrency fence synchronization failed", "team_id", teamID, "error", fenceErr)
		}
	}
	if err == nil {
		service.InvalidateAllCLITeamBillingCache()
	}
	return doc, err
}

func (r *TeamWorkspaceRepository) SetStatus(ctx context.Context, teamID, actor int64, siteAdmin bool, status string) error {
	if status != "archived" && (!siteAdmin || (status != "active" && status != "suspended")) {
		return service.ErrTeamInvalid
	}
	err := r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actor, siteAdmin, true)
		if err != nil {
			return err
		}
		if a.role != "owner" && a.role != "site_admin" {
			return service.ErrTeamForbidden
		}
		if a.status == status {
			return nil
		}
		if a.status == "archived" {
			return service.ErrTeamInactive
		}
		if _, err = tx.ExecContext(ctx, `UPDATE teams SET status=$2::text,deleted_at=CASE WHEN $2::text='archived' THEN NOW() ELSE NULL END,updated_at=NOW() WHERE id=$1`, teamID, status); err != nil {
			return err
		}
		if status == "archived" {
			// Revert all unified user-owned keys for this team's members back to personal wallet billing.
			if _, err = tx.ExecContext(ctx, `UPDATE api_key_wallet_policies wp
				SET billing_mode = 'personal', updated_at = NOW()
				FROM api_keys k
				JOIN team_members tm ON tm.user_id = k.user_id AND tm.team_id = $1
				WHERE wp.api_key_id = k.id
				  AND wp.billing_mode <> 'personal'`, teamID); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `DELETE FROM team_api_key_bindings b
				USING api_keys k
				WHERE b.api_key_id = k.id
				  AND b.team_id = $1
				  AND b.key_scope = 'member'
				  AND k.user_id = b.member_user_id`, teamID); err != nil {
				return err
			}
			// Release single-team partial unique constraint so former members of an archived team can join/create another team.
			if _, err = tx.ExecContext(ctx, `UPDATE team_members SET status='removed',removed_at=COALESCE(removed_at,NOW()),updated_at=NOW() WHERE team_id=$1 AND status<>'removed'`, teamID); err != nil {
				return err
			}
			// Revoke unconsumed voice quota grants, stamp revoked_at on consumed grants (preventing 4xx
			// in-flight refunds from reactivating them), and reject pending requests on team archive.
			if _, err = tx.ExecContext(ctx, `UPDATE team_voice_quota_requests
				SET status = CASE WHEN status = 'pending' THEN 'rejected' WHEN consumed_count > 0 THEN 'consumed' ELSE 'revoked' END,
				    approved_count = CASE WHEN status = 'pending' THEN 0 ELSE consumed_count END,
				    revoked_at = COALESCE(revoked_at, NOW()),
				    review_note = CASE WHEN review_note = '' THEN '团队已归档，系统自动关闭申请/撤销未使用许可' ELSE review_note END,
				    reviewed_at = COALESCE(reviewed_at, NOW()),
				    updated_at = NOW()
				WHERE team_id = $1 AND revoked_at IS NULL AND status IN ('pending', 'approved', 'consumed')`, teamID); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE team_voice_capacity_requests
				SET status = 'cancelled',
				    review_note = CASE WHEN review_note = '' THEN '团队已归档，系统自动关闭扩容申请' ELSE review_note END,
				    reviewed_at = COALESCE(reviewed_at, NOW()),
				    updated_at = NOW()
				WHERE team_id = $1 AND status = 'pending'`, teamID); err != nil {
				return err
			}
			// Queue already-settled ready team voices for upstream slot reclamation via VoiceUpstreamReaper.
			// Do NOT destroy in-flight pending/pending_reconcile rows here: TransitionVoice will persist
			// their upstream ID, settle billing, and immediately mark them disabled_locally for the reaper.
			if _, err = tx.ExecContext(ctx, `UPDATE user_custom_voices
				SET status = CASE WHEN upstream_voice_id <> '' THEN 'disabled_locally' ELSE 'deleted' END,
				    deleted_at = COALESCE(deleted_at, NOW()),
				    updated_at = NOW()
				WHERE team_id = $1 AND deleted_at IS NULL AND status = 'ready'`, teamID); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, `SELECT set_config('sub2api.team_workspace_mutation','team_settings',true)`); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE users SET status=CASE WHEN $2='active' THEN 'active' ELSE 'disabled' END,updated_at=NOW() WHERE id=$1`, a.principalID, status); err != nil {
			return err
		}
		return teamAudit(ctx, tx, teamID, actor, "team."+status, "team", teamID)
	})
	if err == nil {
		service.InvalidateAllCLITeamBillingCache()
	}
	return err
}

func (r *TeamWorkspaceRepository) Delete(ctx context.Context, teamID, actor int64, siteAdmin bool) error {
	var principalID int64
	err := r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actor, siteAdmin, true)
		if err != nil {
			return err
		}
		if a.role != "owner" && a.role != "site_admin" {
			return service.ErrTeamForbidden
		}
		principalID = a.principalID
		var locked int64
		if err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 FOR NO KEY UPDATE`, a.principalID).Scan(&locked); err != nil {
			return err
		}
		var canDelete bool
		if err = tx.QueryRowContext(ctx, `SELECT `+teamEmptyPredicate+` FROM teams t JOIN users u ON u.id=t.principal_user_id WHERE t.id=$1`, teamID).Scan(&canDelete); err != nil {
			return err
		}
		if !canDelete {
			return service.ErrTeamDeleteNotEmpty
		}
		if _, err = tx.ExecContext(ctx, `SELECT set_config('sub2api.team_workspace_mutation','team_delete',true)`); err != nil {
			return err
		}
		for _, stmt := range []struct {
			query string
			arg   int64
		}{
			{`UPDATE user_custom_voices SET team_id=NULL WHERE team_id=$1 AND status='deleted'`, teamID},
			{`DELETE FROM team_voice_capacity_requests WHERE team_id=$1`, teamID},
			{`DELETE FROM team_voice_quota_requests WHERE team_id=$1`, teamID},
			{`DELETE FROM cli_team_budget_holds WHERE team_id=$1`, teamID},
			{`DELETE FROM team_budget_alert_outbox WHERE team_id=$1`, teamID},
			{`DELETE FROM team_budget_counters WHERE team_id=$1`, teamID},
			{`DELETE FROM team_audit_logs WHERE team_id=$1`, teamID},
			{`DELETE FROM team_invitations WHERE team_id=$1`, teamID},
			{`DELETE FROM team_api_key_bindings WHERE team_id=$1`, teamID},
			{`DELETE FROM api_keys WHERE user_id=$1`, a.principalID},
			{`DELETE FROM team_projects WHERE team_id=$1`, teamID},
			{`DELETE FROM team_members WHERE team_id=$1`, teamID},
			{`DELETE FROM team_principals WHERE team_id=$1`, teamID},
			{`DELETE FROM user_allowed_groups WHERE user_id=$1`, a.principalID},
			{`DELETE FROM user_group_rate_multipliers WHERE user_id=$1`, a.principalID},
			{`DELETE FROM teams WHERE id=$1`, teamID},
			{`DELETE FROM users WHERE id=$1`, a.principalID},
		} {
			if _, err = tx.ExecContext(ctx, stmt.query, stmt.arg); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil && principalID > 0 {
		r.invalidateWallet(ctx, principalID)
		service.InvalidateAllCLITeamBillingCache()
	}
	return err
}

func (r *TeamWorkspaceRepository) TransferOwner(ctx context.Context, teamID, actor, target int64) error {
	if target <= 0 || actor == target {
		return service.ErrTeamInvalid
	}
	return r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actor, false, true)
		if err != nil {
			return err
		}
		if a.role != "owner" || a.ownerID != actor {
			return service.ErrTeamForbidden
		}
		if a.status != "active" {
			return service.ErrTeamInactive
		}
		var eligible bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM team_members m JOIN users u ON u.id=m.user_id WHERE m.team_id=$1 AND m.user_id=$2 AND m.status='active' AND u.status='active' AND u.deleted_at IS NULL)`, teamID, target).Scan(&eligible); err != nil {
			return err
		}
		if !eligible {
			return service.ErrTeamNotFound
		}
		for _, query := range []string{
			`UPDATE team_members SET role='admin',updated_at=NOW() WHERE team_id=$1 AND user_id=$3 AND $2>0`,
			`UPDATE team_members SET role='owner',updated_at=NOW() WHERE team_id=$1 AND user_id=$2 AND $3>0`,
			`UPDATE teams SET owner_user_id=$2,updated_at=NOW() WHERE id=$1 AND owner_user_id=$3`,
		} {
			if _, err = tx.ExecContext(ctx, query, teamID, target, actor); err != nil {
				return err
			}
		}
		return teamAudit(ctx, tx, teamID, actor, "team.transfer_owner", "user", target)
	})
}

func (r *TeamWorkspaceRepository) invalidateWallet(ctx context.Context, ids ...int64) {
	if r.balance == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	for _, id := range ids {
		if err := r.balance.InvalidateUserBalanceWithFence(ctx, id); err != nil {
			slog.Error("team wallet cache invalidation failed", "user_id", id, "error", err)
		}
	}
}
