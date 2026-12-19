package repository

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *TeamWorkspaceRepository) Members(ctx context.Context, teamID, actor, after int64, limit int) ([]json.RawMessage, error) {
	a, err := readTeamAccess(ctx, r.db, teamID, actor, false, false)
	if err != nil {
		return nil, err
	}
	const memberPersonalEffSQL = `CASE WHEN u.id IS NULL THEN 0 WHEN u.concurrency<=0 THEN 0 ELSE GREATEST(u.concurrency,COALESCE((SELECT mt.reference_concurrency FROM user_membership_status ums JOIN membership_tiers mt ON mt.level=ums.level WHERE ums.user_id=u.id),u.concurrency)) END`
	fullMemberRowSQL := `(to_jsonb(m)-'invited_by_user_id') || jsonb_build_object(
		'email',COALESCE(u.email,''),'username',COALESCE(u.username,''),
		'details_redacted',FALSE,
		'personal_effective_concurrency',` + memberPersonalEffSQL + `,
		'effective_team_concurrency',CASE WHEN m.concurrency_limit<=0 THEN 0 WHEN (` + memberPersonalEffSQL + `)<=0 THEN 0 ELSE GREATEST(m.concurrency_limit,` + memberPersonalEffSQL + `) END,
		'seat',(SELECT ` + teamSubscriptionSeatView + ` FROM team_subscription_seats s JOIN team_subscription_cycles c ON c.id=s.cycle_id
   LEFT JOIN users u ON u.id=s.assigned_user_id WHERE s.team_id=m.team_id AND s.assigned_user_id=m.user_id AND ` + teamSubscriptionCurrent + `)) || ` + teamBudgetProjection("member", "m.user_id")
	const peerMemberRowSQL = `jsonb_build_object(
		'team_id',m.team_id,'user_id',m.user_id,'role',m.role,'status',m.status,
		'wallet_enabled',FALSE,
		'email',COALESCE(u.email,''),'username',COALESCE(u.username,''),
		'details_redacted',TRUE,
		'daily_budget_cap',0,'monthly_budget_cap',0,'daily_spent',0,'monthly_spent',0,'alert_threshold_pct',0,
		'concurrency_limit',0,'personal_effective_concurrency',0,'effective_team_concurrency',0,
		'rpm_limit',0,'max_api_keys',0,'allowed_group_ids','[]'::jsonb,'allowed_models','[]'::jsonb,
		'seat',NULL,'joined_at',m.joined_at,'created_at',m.created_at,'updated_at',m.updated_at)`
	return teamJSONRows(ctx, r.db, `SELECT CASE
		WHEN ($3 AND caller.role IN ('owner','admin')) OR m.user_id=$2 THEN `+fullMemberRowSQL+`
		ELSE `+peerMemberRowSQL+`
		END FROM team_members m
		JOIN teams t ON t.id=m.team_id LEFT JOIN users u ON u.id=m.user_id AND u.deleted_at IS NULL
		JOIN team_members caller ON caller.team_id=m.team_id AND caller.user_id=$2 AND caller.status='active'
		WHERE m.team_id=$1 AND (($3 AND caller.role IN ('owner','admin')) OR m.status<>'removed') AND m.user_id>$4
		ORDER BY m.user_id LIMIT $5`, teamID, actor, a.manager(), after, limit)
}

func (r *TeamWorkspaceRepository) UpdateMember(ctx context.Context, teamID, actor, target int64, input service.TeamMemberUpdate) error {
	if input.Role != nil && *input.Role != "admin" && *input.Role != "member" {
		return service.ErrTeamInvalid
	}
	for _, cap := range []*float64{input.DailyBudgetCap, input.MonthlyBudgetCap} {
		if cap != nil && (!service.ValidTeamAmount(*cap) || *cap < 0) {
			return service.ErrTeamInvalid
		}
	}
	for _, v := range []struct {
		n   *int
		max int
	}{{input.AlertThresholdPct, 100}, {input.ConcurrencyLimit, 10000}, {input.RPMLimit, 1000000}, {input.MaxAPIKeys, 5000}} {
		if v.n != nil && (*v.n < 0 || *v.n > v.max) {
			return service.ErrTeamInvalid
		}
	}
	var groups, models []byte
	if input.AllowedGroupIDs != nil {
		if len(*input.AllowedGroupIDs) > 500 {
			return service.ErrTeamInvalid
		}
		for _, id := range *input.AllowedGroupIDs {
			if id <= 0 {
				return service.ErrTeamInvalid
			}
		}
		groups, _ = json.Marshal(*input.AllowedGroupIDs)
	}
	if input.AllowedModels != nil {
		if len(*input.AllowedModels) > 500 {
			return service.ErrTeamInvalid
		}
		for _, model := range *input.AllowedModels {
			if !service.ValidTeamLabel(model, 120) {
				return service.ErrTeamInvalid
			}
		}
		models, _ = json.Marshal(*input.AllowedModels)
	}
	err := r.write(ctx, func(tx *sql.Tx) error {
		_, role, _, err := teamMemberWriteAccess(ctx, tx, teamID, actor, target)
		if err != nil {
			return err
		}
		if role != "owner" && input.Role != nil {
			return service.ErrTeamForbidden
		}
		if _, err = tx.ExecContext(ctx, `UPDATE team_members SET role=COALESCE($3,role),daily_budget_cap=COALESCE($4,daily_budget_cap),
			monthly_budget_cap=COALESCE($5,monthly_budget_cap),alert_threshold_pct=COALESCE($6,alert_threshold_pct),
			concurrency_limit=COALESCE($7,concurrency_limit),rpm_limit=COALESCE($8,rpm_limit),allowed_group_ids=COALESCE($9::jsonb,allowed_group_ids),
			allowed_models=COALESCE($10::jsonb,allowed_models),max_api_keys=COALESCE($11,max_api_keys),
			wallet_enabled=COALESCE($12,wallet_enabled),updated_at=NOW()
			WHERE team_id=$1 AND user_id=$2`, teamID, target, input.Role, input.DailyBudgetCap, input.MonthlyBudgetCap, input.AlertThresholdPct,
			input.ConcurrencyLimit, input.RPMLimit, nullableTeamJSON(groups), nullableTeamJSON(models), input.MaxAPIKeys, input.WalletEnabled); err != nil {
			return err
		}
		// When disabling a member's team wallet access mid-way, automatically downgrade their unified
		// user-owned API keys back to personal mode and park active bindings as personal_mode so they
		// can cleanly re-enable team wallet on individual keys after access is restored.
		if input.WalletEnabled != nil && !*input.WalletEnabled {
			if _, err = tx.ExecContext(ctx, `UPDATE api_key_wallet_policies wp
				SET billing_mode = 'personal', updated_at = NOW()
				FROM api_keys k
				WHERE wp.api_key_id = k.id
				  AND k.user_id = $1
				  AND wp.billing_mode <> 'personal'`, target); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE team_api_key_bindings b
				SET status = 'suspended', suspension_reason = 'personal_mode', updated_at = NOW()
				FROM api_keys k
				WHERE b.api_key_id = k.id
				  AND b.team_id = $1
				  AND b.member_user_id = $2
				  AND b.key_scope = 'member'
				  AND k.user_id = $2
				  AND b.status = 'active'`, teamID, target); err != nil {
				return err
			}
		}
		return teamAudit(ctx, tx, teamID, actor, "member.update", "user", target)
	})
	if err == nil {
		service.InvalidateCLITeamBillingCache(target)
	}
	return err
}

func nullableTeamJSON(v []byte) any {
	if v == nil {
		return nil
	}
	return string(v)
}

func teamMemberWriteAccess(ctx context.Context, tx *sql.Tx, teamID, actor, target int64) (status, role string, a teamAccess, err error) {
	a, err = readTeamAccess(ctx, tx, teamID, actor, false, true)
	if err != nil {
		return
	}
	role = a.role
	if !a.manager() || target == actor {
		err = service.ErrTeamForbidden
		return
	}
	if a.status != "active" {
		err = service.ErrTeamInactive
		return
	}
	var targetRole string
	err = tx.QueryRowContext(ctx, `SELECT role,status FROM team_members WHERE team_id=$1 AND user_id=$2`, teamID, target).Scan(&targetRole, &status)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && status == "removed") {
		err = service.ErrTeamNotFound
	}
	if err == nil && (targetRole == "owner" || (a.role == "admin" && targetRole != "member")) {
		err = service.ErrTeamForbidden
	}
	return
}

func (r *TeamWorkspaceRepository) SetMemberStatus(ctx context.Context, teamID, actor, target int64, status string) error {
	if status != "active" && status != "suspended" && status != "removed" {
		return service.ErrTeamInvalid
	}
	err := r.write(ctx, func(tx *sql.Tx) error {
		before, _, _, err := teamMemberWriteAccess(ctx, tx, teamID, actor, target)
		if err != nil {
			return err
		}
		if before == status {
			return nil
		}
		if status == "active" {
			if err = requireSingleTeamMembershipTx(ctx, tx, target, teamID); err != nil {
				return err
			}
		}
		var active int64
		var now time.Time
		if status == "removed" {
			now, err = teamSubscriptionNow(ctx, tx)
			if err != nil {
				return err
			}
			active, err = AdvanceTeamSubscriptionCyclesTx(ctx, tx, teamID, now)
			if err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE team_members SET status=$3::text,updated_at=NOW(),suspended_at=CASE WHEN $3::text='suspended' THEN NOW() ELSE NULL END,
			removed_at=CASE WHEN $3::text='removed' THEN NOW() ELSE NULL END WHERE team_id=$1 AND user_id=$2`, teamID, target, status); err != nil {
			return err
		}
		if active != 0 {
			if err = teamSubscriptionMemberSeat(ctx, tx, teamID, active, actor, target, now, false); err != nil {
				return err
			}
		}
		// Locks are acquired by API key ID before updating either table.
		// Legacy principal-owned member keys are disabled/revoked as before; unified user-owned
		// keys are NEVER disabled on member freeze/removal — on removal they smoothly revert to
		// personal wallet billing so the user keeps working without replacing credentials.
		if _, err = tx.ExecContext(ctx, `WITH locked AS MATERIALIZED (
			SELECT k.id, (k.user_id = t.principal_user_id) AS is_legacy_principal
			FROM api_keys k
			JOIN team_api_key_bindings b ON b.api_key_id = k.id
			JOIN teams t ON t.id = b.team_id
			WHERE b.team_id = $1 AND b.member_user_id = $2 AND b.key_scope = 'member' AND b.status <> 'revoked'
			ORDER BY k.id FOR NO KEY UPDATE OF k
		), updated_legacy AS (
			UPDATE team_api_key_bindings b
			SET status = CASE WHEN $3::text = 'removed' THEN 'revoked' ELSE $3::text END,
			    suspension_reason = CASE WHEN $3 = 'suspended' THEN 'member_suspended' ELSE '' END,
			    revoked_by_user_id = CASE WHEN $3 = 'removed' THEN $4::bigint END,
			    revoked_at = CASE WHEN $3 = 'removed' THEN NOW() END,
			    updated_at = NOW()
			FROM locked
			WHERE b.api_key_id = locked.id
			  AND locked.is_legacy_principal
			  AND ($3 = 'removed' OR ($3 = 'suspended' AND b.status = 'active') OR ($3 = 'active' AND b.suspension_reason = 'member_suspended'))
			RETURNING b.api_key_id
		)
		UPDATE api_keys k
		SET status = CASE
				WHEN $3 <> 'active' THEN 'disabled'
				WHEN expires_at <= NOW() THEN 'expired'
				WHEN quota > 0 AND quota_used >= quota THEN 'quota_exhausted'
				ELSE 'active'
			END,
			updated_at = NOW()
		FROM updated_legacy
		WHERE k.id = updated_legacy.api_key_id AND k.deleted_at IS NULL`, teamID, target, status, actor); err != nil {
			return err
		}
		switch status {
		case "removed":
			// Revert all unified user-owned keys back to personal wallet billing and detach team bindings.
			if _, err = tx.ExecContext(ctx, `UPDATE api_key_wallet_policies wp
				SET billing_mode = 'personal', updated_at = NOW()
				FROM api_keys k
				WHERE wp.api_key_id = k.id
				  AND k.user_id = $1
				  AND wp.billing_mode <> 'personal'`, target); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `DELETE FROM team_api_key_bindings b
				USING api_keys k
				WHERE b.api_key_id = k.id
				  AND b.team_id = $1
				  AND b.member_user_id = $2
				  AND b.key_scope = 'member'
				  AND k.user_id = $2`, teamID, target); err != nil {
				return err
			}
		case "suspended":
			// Suspend unified bindings (never disabling api_keys) so team-only keys fail closed
			// while team_then_personal keys may continue using the user's personal wallet.
			if _, err = tx.ExecContext(ctx, `UPDATE team_api_key_bindings b
				SET status = 'suspended', suspension_reason = 'member_suspended', updated_at = NOW()
				FROM api_keys k
				WHERE b.api_key_id = k.id
				  AND b.team_id = $1
				  AND b.member_user_id = $2
				  AND b.key_scope = 'member'
				  AND k.user_id = $2
				  AND b.status = 'active'`, teamID, target); err != nil {
				return err
			}
		case "active":
			if _, err = tx.ExecContext(ctx, `UPDATE team_api_key_bindings b
				SET status = 'active', suspension_reason = '', updated_at = NOW()
				FROM api_keys k
				LEFT JOIN api_key_wallet_policies wp ON wp.api_key_id = k.id
				WHERE b.api_key_id = k.id
				  AND b.team_id = $1
				  AND b.member_user_id = $2
				  AND b.key_scope = 'member'
				  AND k.user_id = $2
				  AND b.suspension_reason = 'member_suspended'
				  AND COALESCE(wp.billing_mode, 'personal') <> 'personal'`, teamID, target); err != nil {
				return err
			}
		}
		if status == "suspended" || status == "removed" {
			reason := "成员已被冻结，系统自动撤销未使用的声纹许可"
			if status == "removed" {
				reason = "成员已移出团队，系统自动撤销未使用的声纹许可"
			}
			if err = revokeMemberTeamVoiceGrantsTx(ctx, tx, teamID, target, reason); err != nil {
				return err
			}
		}
		return teamAudit(ctx, tx, teamID, actor, "member."+status, "user", target)
	})
	if err == nil {
		service.InvalidateCLITeamBillingCache(target)
	}
	return err
}

func (r *TeamWorkspaceRepository) Invitations(ctx context.Context, teamID, actor, after int64, limit int) ([]json.RawMessage, error) {
	a, err := readTeamAccess(ctx, r.db, teamID, actor, false, false)
	if err != nil {
		return nil, err
	}
	if !a.manager() {
		return nil, service.ErrTeamForbidden
	}
	return teamJSONRows(ctx, r.db, `SELECT (to_jsonb(i)-'token_hash')||CASE WHEN i.status='active' AND expires_at<=NOW()
		THEN '{"status":"expired"}'::jsonb ELSE '{}'::jsonb END FROM team_invitations i
		WHERE i.team_id=$1 AND i.id>$2 ORDER BY i.id LIMIT $3`, teamID, after, limit)
}

func newTeamToken() (string, string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", "", err
	}
	token := hex.EncodeToString(buf[:])
	return token, teamTokenHash(token), nil
}

func teamTokenHash(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

func cleanTeamInvite(input *service.TeamInviteInput) error {
	if input.Role == "" {
		input.Role = "member"
	}
	if input.MaxUses == 0 {
		input.MaxUses = 1
	}
	if input.ExpiresInHours == 0 {
		input.ExpiresInHours = 72
	}
	input.TargetEmail = strings.ToLower(strings.TrimSpace(input.TargetEmail))
	if (input.Role != "member" && input.Role != "admin") || input.MaxUses < 1 || input.MaxUses > 100 || input.ExpiresInHours < 1 || input.ExpiresInHours > 720 ||
		!service.ValidTeamAmount(input.DefaultDailyCap) || input.DefaultDailyCap < 0 || !service.ValidTeamAmount(input.DefaultMonthlyCap) || input.DefaultMonthlyCap < 0 {
		return service.ErrTeamInvalid
	}
	switch input.InviteType {
	case "link":
		if input.Role != "member" || input.TargetEmail != "" {
			return service.ErrTeamInvalid
		}
	case "email":
		address, err := mail.ParseAddress(input.TargetEmail)
		if err != nil || address.Address != input.TargetEmail || len(input.TargetEmail) > 255 || input.MaxUses != 1 || service.IsInvalidMailDomain(input.TargetEmail) {
			return service.ErrTeamInvalid
		}
	default:
		return service.ErrTeamInvalid
	}
	return nil
}

func (r *TeamWorkspaceRepository) CreateInvite(ctx context.Context, teamID, actor int64, input service.TeamInviteInput) (json.RawMessage, error) {
	if err := cleanTeamInvite(&input); err != nil {
		return nil, err
	}
	token, hash, err := newTeamToken()
	if err != nil {
		return nil, err
	}
	var doc json.RawMessage
	err = r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actor, false, true)
		if err != nil {
			return err
		}
		if !a.manager() || (input.Role == "admin" && a.role != "owner") {
			return service.ErrTeamForbidden
		}
		if a.status != "active" {
			return service.ErrTeamInactive
		}
		defaultWalletEnabled := true
		if input.DefaultWalletEnabled != nil {
			defaultWalletEnabled = *input.DefaultWalletEnabled
		}
		var id int64
		if err = tx.QueryRowContext(ctx, `INSERT INTO team_invitations AS i(team_id,token_hash,invite_type,target_email,role,
			default_wallet_enabled,default_daily_cap,default_monthly_cap,max_uses,expires_at,created_by_user_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NOW()+$10*interval '1 hour',$11)
			RETURNING id,(to_jsonb(i)-'token_hash')||jsonb_build_object('token',$12::text)`, teamID, hash, input.InviteType, input.TargetEmail, input.Role,
			defaultWalletEnabled, input.DefaultDailyCap, input.DefaultMonthlyCap, input.MaxUses, input.ExpiresInHours, actor, token).Scan(&id, &doc); err != nil {
			return err
		}
		return teamAudit(ctx, tx, teamID, actor, "invitation.create", "invitation", id)
	})
	return doc, err
}

func (r *TeamWorkspaceRepository) RevokeInvite(ctx context.Context, teamID, actor, id int64) error {
	return r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actor, false, true)
		if err != nil {
			return err
		}
		if !a.manager() {
			return service.ErrTeamForbidden
		}
		var found int64
		err = tx.QueryRowContext(ctx, `UPDATE team_invitations SET status='revoked',revoked_at=NOW(),revoked_by_user_id=$3,updated_at=NOW()
			WHERE team_id=$1 AND id=$2 AND status='active' AND ($4::boolean OR role='member') RETURNING id`, teamID, id, actor, a.role == "owner").Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamInviteInvalid
		}
		if err != nil {
			return err
		}
		return teamAudit(ctx, tx, teamID, actor, "invitation.revoke", "invitation", id)
	})
}

func (r *TeamWorkspaceRepository) PreviewInvite(ctx context.Context, actor int64, token string) (json.RawMessage, error) {
	if len(token) != 64 {
		return nil, service.ErrTeamInviteInvalid
	}
	var doc json.RawMessage
	err := r.db.QueryRowContext(ctx, `SELECT jsonb_build_object(
		'team_id',t.id,'team_slug',t.slug,'team_name',t.name,'team_description',t.description,
		'role',i.role,'invite_type',i.invite_type,'default_wallet_enabled',i.default_wallet_enabled,'expires_at',i.expires_at,
		'max_uses',i.max_uses,'remaining_uses',GREATEST(i.max_uses-i.used_count,0),
		'already_member',EXISTS(SELECT 1 FROM team_members m WHERE m.team_id=t.id AND m.user_id=u.id AND m.status='active'),
		'already_in_other_team',EXISTS(SELECT 1 FROM team_members m JOIN teams ot ON ot.id=m.team_id WHERE m.user_id=u.id AND m.status<>'removed' AND ot.status<>'archived' AND m.team_id<>t.id),
		'current_team_name',COALESCE((SELECT ot.name FROM team_members m JOIN teams ot ON ot.id=m.team_id WHERE m.user_id=u.id AND m.status<>'removed' AND ot.status<>'archived' AND m.team_id<>t.id ORDER BY m.team_id ASC LIMIT 1),''))
		FROM team_invitations i JOIN teams t ON t.id=i.team_id AND t.status='active'
		JOIN users u ON u.id=$2 AND u.status='active' AND u.deleted_at IS NULL
		WHERE i.token_hash=$1 AND i.status='active' AND i.expires_at>NOW() AND i.used_count<i.max_uses
		AND (i.invite_type='link' OR i.target_email=LOWER(u.email))`, teamTokenHash(token), actor).Scan(&doc)
	if errors.Is(err, sql.ErrNoRows) {
		err = service.ErrTeamInviteInvalid
	}
	return doc, err
}

func (r *TeamWorkspaceRepository) AcceptInvite(ctx context.Context, actor int64, token string) (json.RawMessage, error) {
	if len(token) != 64 {
		return nil, service.ErrTeamInviteInvalid
	}
	var doc json.RawMessage
	err := r.write(ctx, func(tx *sql.Tx) error {
		var teamID, inviteID int64
		if err := tx.QueryRowContext(ctx, `SELECT team_id,id FROM team_invitations WHERE token_hash=$1`, teamTokenHash(token)).Scan(&teamID, &inviteID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return service.ErrTeamInviteInvalid
			}
			return err
		}
		var maxMembers int
		if err := tx.QueryRowContext(ctx, `SELECT max_members FROM teams WHERE id=$1 AND status='active' FOR NO KEY UPDATE`, teamID).Scan(&maxMembers); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return service.ErrTeamInviteInvalid
			}
			return err
		}
		var role, status string
		var existingWalletEnabled bool
		err := tx.QueryRowContext(ctx, `SELECT role,status,COALESCE(wallet_enabled,TRUE) FROM team_members WHERE team_id=$1 AND user_id=$2`, teamID, actor).Scan(&role, &status, &existingWalletEnabled)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if status == "active" {
			doc, err = teamDocumentWithWallet(ctx, tx, teamID, role, existingWalletEnabled)
			return err
		}
		if status == "suspended" {
			return service.ErrTeamInviteInvalid
		}
		if err = requireSingleTeamMembershipTx(ctx, tx, actor, teamID); err != nil {
			return err
		}
		var daily, monthly float64
		var walletEnabled bool
		err = tx.QueryRowContext(ctx, `UPDATE team_invitations i SET used_count=used_count+1,updated_at=NOW(),
			status=CASE WHEN i.used_count+1>=i.max_uses THEN 'exhausted' ELSE i.status END FROM users u
			WHERE i.id=$1 AND u.id=$2 AND u.status='active' AND u.deleted_at IS NULL AND NOT EXISTS(SELECT 1 FROM team_principals p WHERE p.user_id=u.id)
			AND i.status='active' AND i.expires_at>NOW() AND i.used_count<i.max_uses AND (i.invite_type='link' OR i.target_email=LOWER(u.email))
			RETURNING i.role,i.default_daily_cap,i.default_monthly_cap,COALESCE(i.default_wallet_enabled,TRUE)`, inviteID, actor).Scan(&role, &daily, &monthly, &walletEnabled)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamInviteInvalid
		}
		if err != nil {
			return err
		}
		now, err := teamSubscriptionNow(ctx, tx)
		if err != nil {
			return err
		}
		active, err := AdvanceTeamSubscriptionCyclesTx(ctx, tx, teamID, now)
		if err != nil {
			return err
		}
		var members int
		if err = tx.QueryRowContext(ctx, `SELECT max_members,(SELECT count(*) FROM team_members WHERE team_id=$1 AND status<>'removed') FROM teams WHERE id=$1`, teamID).Scan(&maxMembers, &members); err != nil {
			return err
		}
		if members >= maxMembers {
			return service.ErrTeamConflict
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO team_members(team_id,user_id,role,wallet_enabled,daily_budget_cap,monthly_budget_cap,concurrency_limit,joined_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(team_id,user_id) DO UPDATE SET role=EXCLUDED.role,status='active',
			wallet_enabled=EXCLUDED.wallet_enabled,
			daily_budget_cap=EXCLUDED.daily_budget_cap,monthly_budget_cap=EXCLUDED.monthly_budget_cap,
			concurrency_limit=EXCLUDED.concurrency_limit,joined_at=EXCLUDED.joined_at,
			removed_at=NULL,suspended_at=NULL,updated_at=EXCLUDED.joined_at WHERE team_members.status='removed'`,
			teamID, actor, role, walletEnabled, daily, monthly, service.DefaultTeamMemberConcurrency, now); err != nil {
			return err
		}
		if active != 0 {
			if err = teamSubscriptionMemberSeat(ctx, tx, teamID, active, actor, actor, now, true); err != nil {
				return err
			}
		}
		if err = teamAudit(ctx, tx, teamID, actor, "invitation.accept", "invitation", inviteID); err != nil {
			return err
		}
		doc, err = teamDocumentWithWallet(ctx, tx, teamID, role, walletEnabled)
		return err
	})
	if err == nil {
		service.InvalidateCLITeamBillingCache(actor)
	}
	return doc, err
}

var _ service.TeamMemberPreferenceStore = (*TeamWorkspaceRepository)(nil)

func (r *TeamWorkspaceRepository) GetMyMemberPreferences(ctx context.Context, teamID, actor int64) (*service.TeamMemberPreferences, error) {
	if teamID <= 0 || actor <= 0 {
		return nil, service.ErrTeamInvalid
	}
	var out service.TeamMemberPreferences
	out.TeamID = teamID
	out.UserID = actor
	err := r.db.QueryRowContext(ctx, `SELECT COALESCE(m.cli_personal_fallback, FALSE)
		FROM team_members m
		JOIN teams t ON t.id = m.team_id
		WHERE m.team_id = $1 AND m.user_id = $2 AND m.status = 'active' AND t.status <> 'archived'`,
		teamID, actor).Scan(&out.CLIPersonalFallback)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrTeamNotFound
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *TeamWorkspaceRepository) UpdateMyMemberPreferences(ctx context.Context, teamID, actor int64, input service.TeamMemberPreferencesUpdate) (*service.TeamMemberPreferences, error) {
	if teamID <= 0 || actor <= 0 {
		return nil, service.ErrTeamInvalid
	}
	var out service.TeamMemberPreferences
	err := r.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE team_members m
			SET cli_personal_fallback = $3, updated_at = NOW()
			FROM teams t
			WHERE m.team_id = $1 AND m.user_id = $2 AND m.status = 'active'
			  AND t.id = m.team_id AND t.status = 'active'`,
			teamID, actor, input.CLIPersonalFallback)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return service.ErrTeamNotFound
		}
		out = service.TeamMemberPreferences{
			TeamID:              teamID,
			UserID:              actor,
			CLIPersonalFallback: input.CLIPersonalFallback,
		}
		return teamAudit(ctx, tx, teamID, actor, "member.preferences.update", "user", actor)
	})
	if err != nil {
		return nil, err
	}
	service.InvalidateCLITeamBillingCache(actor)
	return &out, nil
}
