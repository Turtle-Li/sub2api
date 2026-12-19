package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var (
	_ service.CLITeamBillingStore = (*cliOAuthRepository)(nil)
	_ service.CLITeamHoldStore    = (*cliOAuthRepository)(nil)
)

// ReserveCLITeamHold reserves team principal wallet funds and daily/monthly budget caps
// inside a serialized DB transaction before executing synchronous CLI work (e.g. TTS).
func (r *cliOAuthRepository) ReserveCLITeamHold(
	ctx context.Context,
	teamID, principalUID, actorUID int64,
	holdRef string,
	holdAmount float64,
	model string,
) error {
	if r == nil || r.db == nil {
		return service.ErrTeamBillingUnavailable
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, _, err := cliTeamReserveHoldTx(ctx, tx, teamID, principalUID, actorUID, holdRef, holdAmount, model); err != nil {
		return err
	}
	return tx.Commit()
}

// ReleaseCLITeamHold releases a previously reserved synchronous CLI team hold on failure.
func (r *cliOAuthRepository) ReleaseCLITeamHold(
	ctx context.Context,
	teamID, principalUID, actorUID int64,
	holdRef string,
	holdAmount float64,
) error {
	if r == nil || r.db == nil {
		return service.ErrTeamBillingUnavailable
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, _, err := cliTeamReleaseHoldTx(ctx, tx, teamID, principalUID, actorUID, holdRef, holdAmount); err != nil {
		return err
	}
	return tx.Commit()
}

// FindActiveCLITeam resolves the user's single active team membership and billing policy.
func (r *cliOAuthRepository) FindActiveCLITeam(ctx context.Context, userID int64) (*service.ActiveCLITeamProfile, error) {
	if r == nil || r.db == nil || userID <= 0 {
		return nil, nil
	}
	var p service.ActiveCLITeamProfile
	var teamModelsJSON, memberModelsJSON []byte
	p.UserID = userID
	err := r.db.QueryRowContext(ctx, `SELECT
		t.id, t.name, t.principal_user_id,
		COALESCE(NULLIF(m.role, ''), 'member'),
		COALESCE(NULLIF(CASE WHEN t.timezone_effective_at <= NOW() THEN t.pending_billing_timezone ELSE t.billing_timezone END, ''), 'Asia/Shanghai'),
		COALESCE(NULLIF(t.billing_mode, ''), 'balance'),
		COALESCE(NULLIF(t.overage_policy, ''), 'block'),
		COALESCE(m.cli_personal_fallback, FALSE),
		m.daily_budget_cap::double precision, m.monthly_budget_cap::double precision,
		t.daily_budget_cap::double precision, t.monthly_budget_cap::double precision,
		COALESCE(t.allowed_models, '[]'::jsonb),
		COALESCE(m.allowed_models, '[]'::jsonb),
		CASE WHEN pu.concurrency <= 0 THEN 0 ELSE GREATEST(pu.concurrency, COALESCE((SELECT mt.reference_concurrency FROM user_membership_status ums JOIN membership_tiers mt ON mt.level = ums.level WHERE ums.user_id = pu.id), pu.concurrency)) END,
		COALESCE(pu.rpm_limit, 0),
		COALESCE(m.concurrency_limit, 0),
		CASE WHEN mu.concurrency <= 0 THEN 0 ELSE GREATEST(mu.concurrency, COALESCE((SELECT mt.reference_concurrency FROM user_membership_status ums JOIN membership_tiers mt ON mt.level = ums.level WHERE ums.user_id = mu.id), mu.concurrency)) END,
		COALESCE(m.rpm_limit, 0)
	FROM team_members m
	JOIN teams t ON t.id = m.team_id
	JOIN users pu ON pu.id = t.principal_user_id AND pu.status = 'active' AND pu.deleted_at IS NULL
	JOIN users mu ON mu.id = m.user_id AND mu.status = 'active' AND mu.deleted_at IS NULL
	WHERE m.user_id = $1
	  AND m.status = 'active'
	  AND COALESCE(m.wallet_enabled, TRUE) = TRUE
	  AND t.status = 'active'
	  AND t.deleted_at IS NULL
	ORDER BY m.joined_at ASC, m.id ASC
	LIMIT 1`, userID).Scan(
		&p.TeamID, &p.TeamName, &p.PrincipalUserID,
		&p.MemberRole,
		&p.BillingTimezone,
		&p.BillingMode, &p.OveragePolicy,
		&p.PersonalFallback,
		&p.MemberDailyCap, &p.MemberMonthlyCap,
		&p.TeamDailyCap, &p.TeamMonthlyCap,
		&teamModelsJSON, &memberModelsJSON,
		&p.TeamEffectiveConcurrency, &p.TeamRPMLimit,
		&p.MemberConcurrencyLimit, &p.MemberPersonalConcurrency, &p.MemberRPMLimit,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(teamModelsJSON, &p.TeamAllowedModels)
	_ = json.Unmarshal(memberModelsJSON, &p.MemberAllowedModels)
	return &p, nil
}

// ReadCLITeamLiveSpend reads live (uncached) team principal available balance
// (balance - frozen_balance - active subscription reserved_wallet) and authoritative
// day/month spend from team_budget_counters + active cli_team_budget_holds +
// active team_subscription_funding_holds. Any DB error fails closed.
func (r *cliOAuthRepository) ReadCLITeamLiveSpend(ctx context.Context, profile *service.ActiveCLITeamProfile) (service.CLITeamLiveSpendSnapshot, error) {
	var snap service.CLITeamLiveSpendSnapshot
	if r == nil || r.db == nil || profile == nil || profile.PrincipalUserID <= 0 {
		return snap, nil
	}

	err := r.db.QueryRowContext(ctx, `SELECT GREATEST(
			0,
			COALESCE(u.balance, 0) - COALESCE(u.frozen_balance, 0) - COALESCE((
				SELECT SUM(h.reserved_wallet)
				FROM team_subscription_funding_holds h
				WHERE h.team_id = $2 AND h.status = 'held' AND h.lease_expires_at > NOW()
			), 0)
		)::double precision
		FROM users u
		WHERE u.id = $1 AND u.status = 'active' AND u.deleted_at IS NULL`,
		profile.PrincipalUserID, profile.TeamID).Scan(&snap.TeamBalance)
	if errors.Is(err, sql.ErrNoRows) {
		return snap, nil
	}
	if err != nil {
		return snap, err
	}

	needCaps := profile.MemberDailyCap > 0 || profile.MemberMonthlyCap > 0 || profile.TeamDailyCap > 0 || profile.TeamMonthlyCap > 0
	if !needCaps {
		return snap, nil
	}

	dailyKey, monthlyKey := cliTeamBudgetPeriodKeys(profile.BillingTimezone, time.Now())

	// 1. Authoritative settled counters (O(1) PK lookups via team_budget_counters).
	if err := r.db.QueryRowContext(ctx, `SELECT
		COALESCE(MAX(spent_amount) FILTER (WHERE scope_type='team' AND scope_id=$1 AND period_type='daily' AND period_key=$3), 0)::double precision,
		COALESCE(MAX(spent_amount) FILTER (WHERE scope_type='team' AND scope_id=$1 AND period_type='monthly' AND period_key=$4), 0)::double precision,
		COALESCE(MAX(spent_amount) FILTER (WHERE scope_type='member' AND scope_id=$2 AND period_type='daily' AND period_key=$3), 0)::double precision,
		COALESCE(MAX(spent_amount) FILTER (WHERE scope_type='member' AND scope_id=$2 AND period_type='monthly' AND period_key=$4), 0)::double precision
	FROM team_budget_counters
	WHERE team_id = $1
	  AND ((period_type = 'daily' AND period_key = $3) OR (period_type = 'monthly' AND period_key = $4))`,
		profile.TeamID, profile.UserID, dailyKey, monthlyKey).Scan(
		&snap.TeamDailySpend, &snap.TeamMonthSpend, &snap.MemberDailySpend, &snap.MemberMonthSpend,
	); err != nil {
		return snap, err
	}

	// 2. Authoritative in-flight CLI holds (indexed on active team/member holds).
	var heldTeamDay, heldTeamMonth, heldMemDay, heldMemMonth float64
	if err := r.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(held_amount) FILTER (WHERE daily_key = $3), 0)::double precision,
		COALESCE(SUM(held_amount) FILTER (WHERE monthly_key = $4), 0)::double precision,
		COALESCE(SUM(held_amount) FILTER (WHERE member_user_id = $2 AND daily_key = $3), 0)::double precision,
		COALESCE(SUM(held_amount) FILTER (WHERE member_user_id = $2 AND monthly_key = $4), 0)::double precision
	FROM cli_team_budget_holds
	WHERE team_id = $1 AND status = 'held' AND monthly_key = $4`,
		profile.TeamID, profile.UserID, dailyKey, monthlyKey).Scan(
		&heldTeamDay, &heldTeamMonth, &heldMemDay, &heldMemMonth,
	); err != nil {
		return snap, err
	}
	snap.TeamDailySpend += heldTeamDay
	snap.TeamMonthSpend += heldTeamMonth
	snap.MemberDailySpend += heldMemDay
	snap.MemberMonthSpend += heldMemMonth

	// 3. Authoritative in-flight team API-key funding holds matched strictly per period dimension.
	dimTeamDay := teamSubHoldDimensionJSON("team", profile.TeamID, "daily", dailyKey)
	dimTeamMonth := teamSubHoldDimensionJSON("team", profile.TeamID, "monthly", monthlyKey)
	dimMemDay := teamSubHoldDimensionJSON("member", profile.UserID, "daily", dailyKey)
	dimMemMonth := teamSubHoldDimensionJSON("member", profile.UserID, "monthly", monthlyKey)
	var subTeamDay, subTeamMonth, subMemDay, subMemMonth float64
	if err := r.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(estimate_amount) FILTER (WHERE budget_dimensions @> $2::jsonb), 0)::double precision,
		COALESCE(SUM(estimate_amount) FILTER (WHERE budget_dimensions @> $3::jsonb), 0)::double precision,
		COALESCE(SUM(estimate_amount) FILTER (WHERE budget_dimensions @> $4::jsonb), 0)::double precision,
		COALESCE(SUM(estimate_amount) FILTER (WHERE budget_dimensions @> $5::jsonb), 0)::double precision
	FROM team_subscription_funding_holds
	WHERE team_id = $1 AND status = 'held' AND lease_expires_at > NOW()`,
		profile.TeamID, dimTeamDay, dimTeamMonth, dimMemDay, dimMemMonth).Scan(&subTeamDay, &subTeamMonth, &subMemDay, &subMemMonth); err != nil {
		return snap, err
	}
	snap.TeamDailySpend += subTeamDay
	snap.TeamMonthSpend += subTeamMonth
	snap.MemberDailySpend += subMemDay
	snap.MemberMonthSpend += subMemMonth

	return snap, nil
}
