package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

// Team principal wallet semantics MUST stay 100% identical to team_subscription_funding.go
// and team_subscription_settlement.go:
//   - users.balance is the team's gross cash balance (NOT decremented during hold).
//   - users.frozen_balance is the sum of active media/wallet holds inside balance.
//   - team_subscription_funding_holds.reserved_wallet is active team API-key wallet leases.
//   - Available team wallet balance = balance - frozen_balance - SUM(reserved_wallet).
//
// Reservations lock the business row, teams, the hold, then users and counters.
// Settlement locks the existing hold before users. Team holds carry no paid principal.

type cliTeamLockedPolicy struct {
	TeamID            int64
	PrincipalUserID   int64
	ActorUserID       int64
	Timezone          string
	BillingMode       string
	OveragePolicy     string
	TeamDailyCap      decimal.Decimal
	TeamMonthlyCap    decimal.Decimal
	MemberDailyCap    decimal.Decimal
	MemberMonthlyCap  decimal.Decimal
	TeamAllowedJSON   []byte
	MemberAllowedJSON []byte
}

func cliTeamBudgetPeriodKeys(tzName string, now time.Time) (dailyKey, monthlyKey string) {
	loc, err := time.LoadLocation(strings.TrimSpace(tzName))
	if err != nil || loc == nil {
		loc = time.UTC
	}
	local := now.In(loc)
	return local.Format("2006-01-02"), local.Format("2006-01")
}

func cliTeamModelAllowedJSON(raw []byte, model string) bool {
	target := strings.TrimSpace(model)
	if target == "" || len(raw) == 0 {
		return true
	}
	var allowed []string
	if err := json.Unmarshal(raw, &allowed); err != nil || len(allowed) == 0 {
		return true
	}
	// Match the preflight policy, including exact legacy digital-human aliases.
	return (&service.ActiveCLITeamProfile{TeamAllowedModels: allowed}).AllowsModel(target)
}

func quantizeTeamAmount(v float64) decimal.Decimal {
	return usageBillingAmount(v).Round(service.UsageBillingMonetaryScale)
}

func lockCLITeamTx(ctx context.Context, tx *sql.Tx, teamID, principalUID, actorUID int64, requireActiveTeam, requireActiveMember bool) (*cliTeamLockedPolicy, error) {
	var p cliTeamLockedPolicy
	p.TeamID = teamID
	p.ActorUserID = actorUID
	var teamStatus string
	// Lock teams row first, then read team_members in a separate statement after acquiring
	// the lock so membership state never observes a stale pre-lock snapshot (matching readTeamAccess).
	err := tx.QueryRowContext(ctx, `SELECT
		t.principal_user_id, t.status, t.billing_mode, t.overage_policy,
		COALESCE(NULLIF(CASE WHEN t.timezone_effective_at <= NOW() THEN t.pending_billing_timezone ELSE t.billing_timezone END, ''), 'Asia/Shanghai'),
		t.daily_budget_cap, t.monthly_budget_cap, t.allowed_models
	FROM teams t
	WHERE t.id = $1
	  AND ($2::boolean = FALSE OR t.deleted_at IS NULL)
	FOR NO KEY UPDATE OF t`, teamID, requireActiveTeam).Scan(
		&p.PrincipalUserID, &teamStatus, &p.BillingMode, &p.OveragePolicy,
		&p.Timezone,
		&p.TeamDailyCap, &p.TeamMonthlyCap, &p.TeamAllowedJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrTeamForbidden
	}
	if err != nil {
		return nil, err
	}
	if p.PrincipalUserID != principalUID {
		return nil, service.ErrTeamForbidden
	}
	if requireActiveTeam && teamStatus != "active" {
		return nil, service.ErrTeamForbidden
	}

	var memberStatus sql.NullString
	var memberWalletEnabled sql.NullBool
	var mDaily, mMonthly sql.NullString
	mErr := tx.QueryRowContext(ctx, `SELECT status, COALESCE(wallet_enabled, TRUE), daily_budget_cap::text, monthly_budget_cap::text, COALESCE(allowed_models, '[]'::jsonb)
		FROM team_members
		WHERE team_id = $1 AND user_id = $2`, teamID, actorUID).Scan(&memberStatus, &memberWalletEnabled, &mDaily, &mMonthly, &p.MemberAllowedJSON)
	if mErr != nil && !errors.Is(mErr, sql.ErrNoRows) {
		return nil, mErr
	}
	if requireActiveMember && (!memberStatus.Valid || memberStatus.String != "active") {
		return nil, service.ErrTeamForbidden
	}
	if requireActiveMember && memberWalletEnabled.Valid && !memberWalletEnabled.Bool {
		return nil, service.ErrTeamMemberWalletDisabled
	}
	if mDaily.Valid && mDaily.String != "" {
		if d, parseErr := decimal.NewFromString(mDaily.String); parseErr == nil {
			p.MemberDailyCap = d
		}
	}
	if mMonthly.Valid && mMonthly.String != "" {
		if d, parseErr := decimal.NewFromString(mMonthly.String); parseErr == nil {
			p.MemberMonthlyCap = d
		}
	}
	return &p, nil
}

func lockActiveCLITeamTx(ctx context.Context, tx *sql.Tx, teamID, principalUID, actorUID int64, requireActiveMember bool) (*cliTeamLockedPolicy, error) {
	return lockCLITeamTx(ctx, tx, teamID, principalUID, actorUID, true, requireActiveMember)
}

func cliTeamAvailableBalanceTx(ctx context.Context, tx *sql.Tx, teamID, principalUID int64) (balance, frozen, reservedWallet, available decimal.Decimal, err error) {
	return cliTeamAvailableBalanceWithStatusTx(ctx, tx, teamID, principalUID, true)
}

func cliTeamAvailableBalanceWithStatusTx(ctx context.Context, tx *sql.Tx, teamID, principalUID int64, requireActiveUser bool) (balance, frozen, reservedWallet, available decimal.Decimal, err error) {
	var bonus decimal.Decimal
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(u.balance, 0), COALESCE(u.frozen_balance, 0), COALESCE(u.bonus_balance, 0)
		FROM users u
		WHERE u.id = $1
		  AND u.deleted_at IS NULL
		  AND ($2::boolean = FALSE OR u.status = 'active')
		FOR NO KEY UPDATE OF u`, principalUID, requireActiveUser).Scan(&balance, &frozen, &bonus)
	if errors.Is(err, sql.ErrNoRows) {
		return balance, frozen, reservedWallet, available, service.ErrTeamForbidden
	}
	if err != nil {
		return balance, frozen, reservedWallet, available, err
	}
	if requireActiveUser && !bonus.IsZero() {
		return balance, frozen, reservedWallet, available, service.ErrTeamSettlementUnavailable
	}
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(reserved_wallet), 0)
		FROM team_subscription_funding_holds
		WHERE team_id = $1 AND status = 'held' AND lease_expires_at > NOW()`, teamID).Scan(&reservedWallet); err != nil {
		return balance, frozen, reservedWallet, available, err
	}
	redisWalletInflight := decimal.Zero
	if requireActiveUser {
		var inflightErr error
		redisWalletInflight, inflightErr = service.ReadCLITeamRedisWalletInflight(ctx, principalUID)
		if inflightErr != nil {
			return balance, frozen, reservedWallet, available, inflightErr
		}
	}
	available = balance.Sub(frozen).Sub(reservedWallet).Sub(redisWalletInflight)
	if available.IsNegative() {
		available = decimal.Zero
	}
	return balance, frozen, reservedWallet, available, nil
}

func teamSubHoldDimensionJSON(scope string, id int64, period, key string) string {
	b, _ := json.Marshal([]map[string]any{{"Scope": scope, "ID": id, "Period": period, "Key": key}})
	return string(b)
}

// checkCLITeamBudgetCapsTx runs strictly inside a transaction that already holds
// FOR NO KEY UPDATE on teams, serializing concurrent CLI reservations against
// authoritative team_budget_counters + active cli_team_budget_holds +
// period-scoped team_subscription_funding_holds + live Redis balance API inflight.
func checkCLITeamBudgetCapsTx(ctx context.Context, tx *sql.Tx, p *cliTeamLockedPolicy, dailyKey, monthlyKey string, newAmount decimal.Decimal, excludeHoldRef string) error {
	if !newAmount.IsPositive() {
		return nil
	}
	needCaps := p.TeamDailyCap.IsPositive() || p.TeamMonthlyCap.IsPositive() ||
		p.MemberDailyCap.IsPositive() || p.MemberMonthlyCap.IsPositive()
	if !needCaps {
		return nil
	}

	var teamDay, teamMonth, memDay, memMonth decimal.Decimal
	if err := tx.QueryRowContext(ctx, `SELECT
		COALESCE(MAX(spent_amount) FILTER (WHERE scope_type='team' AND scope_id=$1 AND period_type='daily' AND period_key=$3), 0),
		COALESCE(MAX(spent_amount) FILTER (WHERE scope_type='team' AND scope_id=$1 AND period_type='monthly' AND period_key=$4), 0),
		COALESCE(MAX(spent_amount) FILTER (WHERE scope_type='member' AND scope_id=$2 AND period_type='daily' AND period_key=$3), 0),
		COALESCE(MAX(spent_amount) FILTER (WHERE scope_type='member' AND scope_id=$2 AND period_type='monthly' AND period_key=$4), 0)
	FROM team_budget_counters
	WHERE team_id = $1
	  AND ((period_type = 'daily' AND period_key = $3) OR (period_type = 'monthly' AND period_key = $4))`,
		p.TeamID, p.ActorUserID, dailyKey, monthlyKey).Scan(&teamDay, &teamMonth, &memDay, &memMonth); err != nil {
		return err
	}

	var heldTeamDay, heldTeamMonth, heldMemDay, heldMemMonth decimal.Decimal
	if err := tx.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(held_amount) FILTER (WHERE daily_key = $3), 0),
		COALESCE(SUM(held_amount) FILTER (WHERE monthly_key = $4), 0),
		COALESCE(SUM(held_amount) FILTER (WHERE member_user_id = $2 AND daily_key = $3), 0),
		COALESCE(SUM(held_amount) FILTER (WHERE member_user_id = $2 AND monthly_key = $4), 0)
	FROM cli_team_budget_holds
	WHERE team_id = $1 AND status = 'held' AND monthly_key = $4 AND hold_ref <> $5`,
		p.TeamID, p.ActorUserID, dailyKey, monthlyKey, excludeHoldRef).Scan(&heldTeamDay, &heldTeamMonth, &heldMemDay, &heldMemMonth); err != nil {
		return err
	}

	// Include active API-key subscription funding holds matched strictly by each period dimension
	// (matching ReserveTeamSubscriptionFunding) so cross-midnight/cross-month holds never pollute new windows.
	dimTeamDay := teamSubHoldDimensionJSON("team", p.TeamID, "daily", dailyKey)
	dimTeamMonth := teamSubHoldDimensionJSON("team", p.TeamID, "monthly", monthlyKey)
	dimMemDay := teamSubHoldDimensionJSON("member", p.ActorUserID, "daily", dailyKey)
	dimMemMonth := teamSubHoldDimensionJSON("member", p.ActorUserID, "monthly", monthlyKey)
	var subTeamDay, subTeamMonth, subMemDay, subMemMonth decimal.Decimal
	if err := tx.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(estimate_amount) FILTER (WHERE budget_dimensions @> $2::jsonb), 0),
		COALESCE(SUM(estimate_amount) FILTER (WHERE budget_dimensions @> $3::jsonb), 0),
		COALESCE(SUM(estimate_amount) FILTER (WHERE budget_dimensions @> $4::jsonb), 0),
		COALESCE(SUM(estimate_amount) FILTER (WHERE budget_dimensions @> $5::jsonb), 0)
	FROM team_subscription_funding_holds
	WHERE team_id = $1 AND status = 'held' AND lease_expires_at > NOW()`,
		p.TeamID, dimTeamDay, dimTeamMonth, dimMemDay, dimMemMonth).Scan(&subTeamDay, &subTeamMonth, &subMemDay, &subMemMonth); err != nil {
		return err
	}

	// Include live Redis balance-mode API-key inflight budget leases so balance API + CLI
	// share the exact same daily/monthly team and member caps (fails closed if Redis/reader unavailable).
	redisInflight, inflightErr := service.ReadCLITeamRedisInflightBudgets(ctx, p.TeamID, p.ActorUserID, dailyKey, monthlyKey)
	if inflightErr != nil {
		return inflightErr
	}

	eps := decimal.New(1, -8)
	if p.TeamDailyCap.IsPositive() && teamDay.Add(heldTeamDay).Add(subTeamDay).Add(redisInflight.TeamDaily).Add(newAmount).GreaterThan(p.TeamDailyCap.Add(eps)) {
		return service.ErrCLITeamBudgetExceeded
	}
	if p.TeamMonthlyCap.IsPositive() && teamMonth.Add(heldTeamMonth).Add(subTeamMonth).Add(redisInflight.TeamMonthly).Add(newAmount).GreaterThan(p.TeamMonthlyCap.Add(eps)) {
		return service.ErrCLITeamBudgetExceeded
	}
	if p.MemberDailyCap.IsPositive() && memDay.Add(heldMemDay).Add(subMemDay).Add(redisInflight.MemberDaily).Add(newAmount).GreaterThan(p.MemberDailyCap.Add(eps)) {
		return service.ErrCLITeamBudgetExceeded
	}
	if p.MemberMonthlyCap.IsPositive() && memMonth.Add(heldMemMonth).Add(subMemMonth).Add(redisInflight.MemberMonthly).Add(newAmount).GreaterThan(p.MemberMonthlyCap.Add(eps)) {
		return service.ErrCLITeamBudgetExceeded
	}
	return nil
}

// bumpCLITeamBudgetGenerationTx advances team_budget_counters.request_count (with zero spent delta)
// whenever a CLI hold is reserved or released, guaranteeing the Redis Lua generation fence
// strictly increases across every hold/release/settlement transition so stale PG snapshots can
// never overwrite fresher budget observations.
func bumpCLITeamBudgetGenerationTx(ctx context.Context, tx *sql.Tx, teamID, actorUID int64, dailyKey, monthlyKey string) error {
	if teamID <= 0 || dailyKey == "" || monthlyKey == "" {
		return nil
	}
	type counterKey struct {
		scope  string
		id     int64
		period string
		key    string
	}
	dims := []counterKey{
		{scope: "team", id: teamID, period: "daily", key: dailyKey},
		{scope: "team", id: teamID, period: "monthly", key: monthlyKey},
	}
	if actorUID > 0 {
		dims = append(dims,
			counterKey{scope: "member", id: actorUID, period: "daily", key: dailyKey},
			counterKey{scope: "member", id: actorUID, period: "monthly", key: monthlyKey},
		)
	}
	sort.Slice(dims, func(i, j int) bool {
		if dims[i].scope != dims[j].scope {
			return dims[i].scope < dims[j].scope
		}
		if dims[i].id != dims[j].id {
			return dims[i].id < dims[j].id
		}
		if dims[i].period != dims[j].period {
			return dims[i].period < dims[j].period
		}
		return dims[i].key < dims[j].key
	})
	for _, d := range dims {
		if _, err := tx.ExecContext(ctx, `INSERT INTO team_budget_counters
			(team_id, scope_type, scope_id, period_type, period_key, spent_amount, request_count)
			VALUES ($1, $2, $3, $4, $5, 0, 1)
			ON CONFLICT (team_id, scope_type, scope_id, period_type, period_key) DO UPDATE
			SET request_count = team_budget_counters.request_count + 1,
			    updated_at = NOW()`,
			teamID, d.scope, d.id, d.period, d.key); err != nil {
			return err
		}
	}
	return nil
}

// cliTeamReserveHoldTx reserves funds on a team principal using team wallet semantics:
//   - balance is NOT decremented on hold; ONLY frozen_balance increases by holdAmount.
//   - available = balance - frozen_balance - active reserved_wallet >= holdAmount.
//   - enforces billing_mode/overage_policy, allowed_models, and serialized daily/monthly caps.
//   - inserts an authoritative hold row in cli_team_budget_holds.
func cliTeamReserveHoldTx(
	ctx context.Context,
	tx *sql.Tx,
	teamID, principalUID, actorUID int64,
	holdRef string,
	holdAmount float64,
	model string,
) (newBalance, newFrozen float64, err error) {
	p, err := lockActiveCLITeamTx(ctx, tx, teamID, principalUID, actorUID, true)
	if err != nil {
		return 0, 0, err
	}
	if p.BillingMode != "" && p.BillingMode != service.TeamBillingBalance && p.OveragePolicy != service.TeamOverageWallet {
		return 0, 0, service.ErrCLITeamBalanceInsufficient
	}
	if !cliTeamModelAllowedJSON(p.TeamAllowedJSON, model) || !cliTeamModelAllowedJSON(p.MemberAllowedJSON, model) {
		return 0, 0, service.ErrCLITeamModelForbidden
	}

	holdDec := quantizeTeamAmount(holdAmount)
	dailyKey, monthlyKey := cliTeamBudgetPeriodKeys(p.Timezone, time.Now())
	if holdDec.IsPositive() {
		// Insert hold row first and verify uniqueness so duplicate hold_ref can never double-freeze.
		res, err := tx.ExecContext(ctx, `INSERT INTO cli_team_budget_holds
			(hold_ref, team_id, member_user_id, daily_key, monthly_key, held_amount, status)
			VALUES ($1, $2, $3, $4, $5, $6, 'held')
			ON CONFLICT (hold_ref) DO NOTHING`,
			holdRef, teamID, actorUID, dailyKey, monthlyKey, holdDec)
		if err != nil {
			return 0, 0, err
		}
		inserted, err := res.RowsAffected()
		if err != nil {
			return 0, 0, err
		}
		if inserted != 1 {
			return 0, 0, fmt.Errorf("duplicate CLI team budget hold ref %q", holdRef)
		}
	}
	balance, frozen, _, available, err := cliTeamAvailableBalanceTx(ctx, tx, teamID, principalUID)
	if err != nil {
		return 0, 0, err
	}
	if holdDec.IsPositive() && available.LessThan(holdDec) {
		return 0, 0, service.ErrCLITeamBalanceInsufficient
	}

	if err := checkCLITeamBudgetCapsTx(ctx, tx, p, dailyKey, monthlyKey, holdDec, holdRef); err != nil {
		return 0, 0, err
	}

	if holdDec.IsPositive() {
		if err := tx.QueryRowContext(ctx, `UPDATE users
			SET frozen_balance = COALESCE(frozen_balance, 0) + $2,
				wallet_component_version = wallet_component_version + 1, updated_at = NOW()
			WHERE id = $1 AND deleted_at IS NULL
			RETURNING balance, frozen_balance`,
			principalUID, holdDec).Scan(&newBalance, &newFrozen); err != nil {
			return 0, 0, err
		}
		if err := bumpCLITeamBudgetGenerationTx(ctx, tx, teamID, actorUID, dailyKey, monthlyKey); err != nil {
			return 0, 0, err
		}
		return newBalance, newFrozen, nil
	}
	return balance.InexactFloat64(), frozen.InexactFloat64(), nil
}

func isStrictSyncCLITeamHoldRef(holdRef string) bool {
	return strings.HasPrefix(holdRef, "tts:") || strings.HasPrefix(holdRef, "voice:")
}

type cliTeamAttributionMeta struct {
	GroupID     *int64
	Platform    string
	Model       string
	BillingMode string
	ImageCount  int
	TotalCost   decimal.Decimal
}

func cliTeamAttributionRequestID(refType, refID string) string {
	refType = strings.TrimSpace(refType)
	id := refType + ":" + strings.TrimSpace(refID)
	if len(id) <= 128 {
		return id
	}
	return fmt.Sprintf("%s:%x", truncateString(refType, 32), sha256.Sum256([]byte(id)))
}

func cliTeamBillingMode(refType string) string {
	switch refType {
	case "cli_batch_image":
		return "image"
	case "cli_video":
		return "video"
	case "cli_bgm":
		return "bgm"
	case "cli_tts_reconcile":
		return "tts"
	case "cli_voice_reconcile":
		return "voice_enrollment"
	default:
		return "per_request"
	}
}

// Gateway debits have their own attribution writer with API key and token details.
func recordCLITeamAttributionTx(ctx context.Context, tx *sql.Tx, teamID, actorUID int64, refType, refID string, debited decimal.Decimal, meta *cliTeamAttributionMeta) error {
	refType = strings.TrimSpace(refType)
	if teamID <= 0 || !debited.IsPositive() || refType == "" || refType == "cli_gateway" || strings.TrimSpace(refID) == "" {
		return nil
	}
	if meta == nil {
		meta = &cliTeamAttributionMeta{}
	}
	mode := truncateString(meta.BillingMode, 20)
	if mode == "" {
		mode = cliTeamBillingMode(refType)
	}
	var member, group *int64
	if actorUID > 0 {
		member = &actorUID
	}
	if meta.GroupID != nil && *meta.GroupID > 0 {
		group = meta.GroupID
	}
	total := meta.TotalCost
	if !total.IsPositive() {
		total = debited
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO team_usage_attributions (
		team_id, request_id, api_key_id, member_user_id, group_id, platform, model, billing_mode, image_count,
		total_cost, actual_cost, debited_amount, billable_amount, wallet_debited, created_at
	) VALUES (
		$1, $2, 0, $3, $4, LEFT(COALESCE(NULLIF($5,''), (SELECT platform FROM groups WHERE id = $4), ''), 32),
		LEFT($6, 120), $7, $8, $9, $10, $10, $10, $10, NOW()
	) ON CONFLICT (request_id, api_key_id) DO NOTHING`,
		teamID, cliTeamAttributionRequestID(refType, refID), member, group, strings.TrimSpace(meta.Platform),
		strings.TrimSpace(meta.Model), mode, meta.ImageCount, total, debited)
	return err
}

// cliTeamCaptureHoldTx settles a previously reserved team hold:
//   - checks/claims cli_team_budget_holds joined with teams first so duplicate settlement is safely idempotent;
//   - strictly validates persisted team_id, principal_user_id, member_user_id & held_amount;
//   - rejects missing hold rows for new synchronous hold types (tts:, voice:);
//   - releases holdAmount from frozen_balance, deducts actualAmount from balance;
//   - atomically increments team_budget_counters + writes an audit entry in team_wallet_ledger.
func cliTeamCaptureHoldTx(
	ctx context.Context,
	tx *sql.Tx,
	teamID, principalUID, actorUID int64,
	holdRef string,
	holdAmount, actualAmount float64,
	refType, refID string,
) (newBalance, newFrozen float64, err error) {
	return cliTeamCaptureHoldWithMetaTx(ctx, tx, teamID, principalUID, actorUID, holdRef, holdAmount, actualAmount, refType, refID, nil)
}

func cliTeamCaptureHoldWithMetaTx(
	ctx context.Context, tx *sql.Tx, teamID, principalUID, actorUID int64,
	holdRef string, holdAmount, actualAmount float64, refType, refID string, meta *cliTeamAttributionMeta,
) (newBalance, newFrozen float64, err error) {
	holdDec := quantizeTeamAmount(holdAmount)
	actualDec := quantizeTeamAmount(actualAmount)

	var holdStatus string
	var dailyKey, monthlyKey string
	var heldTeamID, heldPrincipalUID, heldMemberID int64
	var persistedHeld decimal.Decimal
	hasHoldRow := false
	err = tx.QueryRowContext(ctx, `SELECT h.status, h.team_id, t.principal_user_id, h.member_user_id, h.daily_key, h.monthly_key, h.held_amount
		FROM cli_team_budget_holds h
		JOIN teams t ON t.id = h.team_id
		WHERE h.hold_ref = $1
		FOR UPDATE OF h`, holdRef).Scan(&holdStatus, &heldTeamID, &heldPrincipalUID, &heldMemberID, &dailyKey, &monthlyKey, &persistedHeld)
	if err == nil {
		hasHoldRow = true
		if heldPrincipalUID != principalUID {
			return 0, 0, fmt.Errorf("cli team hold %q belongs to principal %d, not %d", holdRef, heldPrincipalUID, principalUID)
		}
		if teamID > 0 && heldTeamID != teamID {
			return 0, 0, fmt.Errorf("cli team hold %q belongs to team %d, not %d", holdRef, heldTeamID, teamID)
		}
		if actorUID > 0 && heldMemberID > 0 && heldMemberID != actorUID {
			return 0, 0, fmt.Errorf("cli team hold %q belongs to member %d, not %d", holdRef, heldMemberID, actorUID)
		}
		switch holdStatus {
		case "settled":
			// Same terminal state — idempotent no-op, do not touch users balance/frozen again.
			if qErr := tx.QueryRowContext(ctx, `SELECT COALESCE(balance, 0), COALESCE(frozen_balance, 0) FROM users WHERE id = $1`, principalUID).Scan(&newBalance, &newFrozen); qErr != nil {
				return 0, 0, qErr
			}
			return newBalance, newFrozen, nil
		case "held":
			// Validate authoritative persisted hold amount strictly; never silently accept corrupt zero
			// or mismatched caller hold amounts.
			persistedQ := persistedHeld.Round(service.UsageBillingMonetaryScale)
			if !persistedQ.IsPositive() {
				return 0, 0, fmt.Errorf("cli team hold %q has non-positive persisted amount %s", holdRef, persistedHeld.String())
			}
			eps := decimal.New(1, -8)
			if holdDec.IsPositive() && persistedQ.Sub(holdDec).Abs().GreaterThan(eps) {
				return 0, 0, fmt.Errorf("cli team hold %q amount mismatch: persisted=%s caller=%s", holdRef, persistedQ.String(), holdDec.String())
			}
			holdDec = persistedQ
		default:
			// Opposite terminal state (e.g. 'released'): MUST fail with conflict, never treat as settled!
			return 0, 0, fmt.Errorf("%w: cli team hold %q already in state %q; cannot capture", service.ErrFrozenHoldConflict, holdRef, holdStatus)
		}
	} else if errors.Is(err, sql.ErrNoRows) {
		if isStrictSyncCLITeamHoldRef(holdRef) {
			return 0, 0, fmt.Errorf("missing cli team hold row for %q", holdRef)
		}
		// Legacy pre-migration async media hold fallback: must prove team -> principal ownership before touching wallet.
		if teamID <= 0 {
			return 0, 0, fmt.Errorf("missing cli team hold row and team id for %q", holdRef)
		}
		var verifiedPrincipal int64
		if vErr := tx.QueryRowContext(ctx, `SELECT principal_user_id FROM teams WHERE id = $1`, teamID).Scan(&verifiedPrincipal); vErr != nil || verifiedPrincipal != principalUID {
			return 0, 0, fmt.Errorf("cli team legacy capture ownership mismatch for team %d / principal %d", teamID, principalUID)
		}
	} else {
		return 0, 0, err
	}

	var balDec, frozenDec decimal.Decimal
	if holdDec.IsPositive() || actualDec.IsPositive() {
		err = tx.QueryRowContext(ctx, `UPDATE users
			SET balance = balance - $2,
				frozen_balance = COALESCE(frozen_balance, 0) - $1,
				wallet_available_paid = GREATEST(wallet_available_paid - $2::numeric, 0),
				wallet_component_version = wallet_component_version + 1, updated_at = NOW()
			WHERE id = $3 AND deleted_at IS NULL AND COALESCE(frozen_balance, 0) >= $1
			RETURNING balance, frozen_balance`,
			holdDec, actualDec, principalUID).Scan(&balDec, &frozenDec)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, 0, fmt.Errorf("team wallet frozen balance is insufficient")
		}
		if err != nil {
			return 0, 0, err
		}
	} else {
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(balance, 0), COALESCE(frozen_balance, 0) FROM users WHERE id = $1`, principalUID).Scan(&balDec, &frozenDec); err != nil {
			return 0, 0, err
		}
	}

	if hasHoldRow {
		if _, err = tx.ExecContext(ctx, `UPDATE cli_team_budget_holds
			SET status = 'settled', settled_amount = $2, updated_at = NOW()
			WHERE hold_ref = $1 AND status = 'held'`, holdRef, actualDec); err != nil {
			return 0, 0, err
		}
	} else {
		// Pre-migration legacy hold without a cli_team_budget_holds row.
		heldTeamID = teamID
		heldMemberID = actorUID
		var tz string
		_ = tx.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(CASE WHEN timezone_effective_at <= NOW() THEN pending_billing_timezone ELSE billing_timezone END, ''), 'Asia/Shanghai') FROM teams WHERE id = $1`, teamID).Scan(&tz)
		dailyKey, monthlyKey = cliTeamBudgetPeriodKeys(tz, time.Now())
	}

	if actualDec.IsPositive() && heldTeamID > 0 {
		if err := cliTeamRecordLedgerAndCountersTx(ctx, tx, heldTeamID, heldMemberID, dailyKey, monthlyKey, actualDec, balDec.Add(actualDec), balDec, refType, refID, "cli:"+holdRef); err != nil {
			return 0, 0, err
		}
		if err := recordCLITeamAttributionTx(ctx, tx, heldTeamID, heldMemberID, refType, refID, actualDec, meta); err != nil {
			return 0, 0, err
		}
	} else if hasHoldRow && heldTeamID > 0 {
		if err := bumpCLITeamBudgetGenerationTx(ctx, tx, heldTeamID, heldMemberID, dailyKey, monthlyKey); err != nil {
			return 0, 0, err
		}
	}
	return balDec.InexactFloat64(), frozenDec.InexactFloat64(), nil
}

// cliTeamReleaseHoldTx releases a team hold without touching balance (team wallet semantics).
// Strictly validates persisted team_id, principal_user_id, member_user_id and held_amount.
// cliTeamReleasePersistedVoiceHoldTx releases a voice enrollment team hold using the
// authoritative settlement-currency held_amount persisted when the hold was reserved.
// This keeps user_custom_voices.enrollment_cost in its original quote currency without
// relaxing cliTeamReleaseHoldTx's strict amount check or re-converting at current FX rates.
func cliTeamReleasePersistedVoiceHoldTx(
	ctx context.Context,
	tx *sql.Tx,
	expectedTeamID, principalUID, expectedActorUID int64,
	holdRef string,
	expectPositiveHold bool,
) (newBalance, newFrozen float64, err error) {
	return cliTeamReleaseHoldInternalTx(ctx, tx, expectedTeamID, principalUID, expectedActorUID, holdRef, 0, true, expectPositiveHold)
}

func cliTeamReleaseHoldTx(
	ctx context.Context,
	tx *sql.Tx,
	expectedTeamID, principalUID, expectedActorUID int64,
	holdRef string,
	holdAmount float64,
) (newBalance, newFrozen float64, err error) {
	return cliTeamReleaseHoldInternalTx(ctx, tx, expectedTeamID, principalUID, expectedActorUID, holdRef, holdAmount, false, holdAmount > 0)
}

func cliTeamReleaseHoldInternalTx(
	ctx context.Context,
	tx *sql.Tx,
	expectedTeamID, principalUID, expectedActorUID int64,
	holdRef string,
	holdAmount float64,
	usePersistedAmount bool,
	expectPositiveHold bool,
) (newBalance, newFrozen float64, err error) {
	holdDec := quantizeTeamAmount(holdAmount)

	var holdStatus, dailyKey, monthlyKey string
	var heldTeamID, heldPrincipalUID, heldMemberID int64
	var persistedHeld decimal.Decimal
	hasHoldRow := false
	err = tx.QueryRowContext(ctx, `SELECT h.status, h.team_id, t.principal_user_id, h.member_user_id, h.daily_key, h.monthly_key, h.held_amount
		FROM cli_team_budget_holds h
		JOIN teams t ON t.id = h.team_id
		WHERE h.hold_ref = $1
		FOR UPDATE OF h`, holdRef).Scan(
		&holdStatus, &heldTeamID, &heldPrincipalUID, &heldMemberID, &dailyKey, &monthlyKey, &persistedHeld,
	)
	if err == nil {
		hasHoldRow = true
		if heldPrincipalUID != principalUID {
			return 0, 0, fmt.Errorf("cli team hold %q belongs to principal %d, not %d", holdRef, heldPrincipalUID, principalUID)
		}
		if expectedTeamID > 0 && heldTeamID != expectedTeamID {
			return 0, 0, fmt.Errorf("cli team hold %q belongs to team %d, not %d", holdRef, heldTeamID, expectedTeamID)
		}
		if expectedActorUID > 0 && heldMemberID > 0 && heldMemberID != expectedActorUID {
			return 0, 0, fmt.Errorf("cli team hold %q belongs to member %d, not %d", holdRef, heldMemberID, expectedActorUID)
		}
		switch holdStatus {
		case "released":
			// Same terminal state — idempotent no-op.
			if qErr := tx.QueryRowContext(ctx, `SELECT COALESCE(balance, 0), COALESCE(frozen_balance, 0) FROM users WHERE id = $1`, principalUID).Scan(&newBalance, &newFrozen); qErr != nil {
				return 0, 0, qErr
			}
			return newBalance, newFrozen, nil
		case "held":
			persistedQ := persistedHeld.Round(service.UsageBillingMonetaryScale)
			if !persistedQ.IsPositive() {
				return 0, 0, fmt.Errorf("cli team hold %q has non-positive persisted amount %s", holdRef, persistedHeld.String())
			}
			if !usePersistedAmount {
				eps := decimal.New(1, -8)
				if holdDec.IsPositive() && persistedQ.Sub(holdDec).Abs().GreaterThan(eps) {
					return 0, 0, fmt.Errorf("cli team hold %q amount mismatch: persisted=%s caller=%s", holdRef, persistedQ.String(), holdDec.String())
				}
			}
			holdDec = persistedQ
		default:
			// Opposite terminal state (e.g. 'settled'): MUST fail with conflict, never treat as released!
			return 0, 0, fmt.Errorf("%w: cli team hold %q already in state %q; cannot release", service.ErrFrozenHoldConflict, holdRef, holdStatus)
		}
	} else if errors.Is(err, sql.ErrNoRows) {
		if isStrictSyncCLITeamHoldRef(holdRef) {
			// For zero-cost enrollments (no hold ever created), allow clean no-op; positive quote/amount with missing row fails closed.
			if expectPositiveHold || holdDec.IsPositive() {
				return 0, 0, fmt.Errorf("missing cli team hold row for %q", holdRef)
			}
			if qErr := tx.QueryRowContext(ctx, `SELECT COALESCE(balance, 0), COALESCE(frozen_balance, 0) FROM users WHERE id = $1`, principalUID).Scan(&newBalance, &newFrozen); qErr != nil {
				return 0, 0, qErr
			}
			return newBalance, newFrozen, nil
		}
		if expectedTeamID <= 0 {
			return 0, 0, fmt.Errorf("missing cli team hold row and team id for %q", holdRef)
		}
		var verifiedPrincipal int64
		if vErr := tx.QueryRowContext(ctx, `SELECT principal_user_id FROM teams WHERE id = $1`, expectedTeamID).Scan(&verifiedPrincipal); vErr != nil || verifiedPrincipal != principalUID {
			return 0, 0, fmt.Errorf("cli team legacy release ownership mismatch for team %d / principal %d", expectedTeamID, principalUID)
		}
	} else {
		return 0, 0, err
	}

	if holdDec.IsPositive() {
		err = tx.QueryRowContext(ctx, `UPDATE users
			SET frozen_balance = COALESCE(frozen_balance, 0) - $1,
				wallet_component_version = wallet_component_version + 1, updated_at = NOW()
			WHERE id = $2 AND deleted_at IS NULL AND COALESCE(frozen_balance, 0) >= $1
			RETURNING balance, frozen_balance`,
			holdDec, principalUID).Scan(&newBalance, &newFrozen)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, 0, fmt.Errorf("team wallet frozen balance is insufficient")
		}
		if err != nil {
			return 0, 0, err
		}
	} else {
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(balance, 0), COALESCE(frozen_balance, 0) FROM users WHERE id = $1`, principalUID).Scan(&newBalance, &newFrozen); err != nil {
			return 0, 0, err
		}
	}
	if hasHoldRow {
		if _, err = tx.ExecContext(ctx, `UPDATE cli_team_budget_holds
			SET status = 'released', settled_amount = 0, updated_at = NOW()
			WHERE hold_ref = $1 AND status = 'held'`, holdRef); err != nil {
			return 0, 0, err
		}
		if err = bumpCLITeamBudgetGenerationTx(ctx, tx, heldTeamID, heldMemberID, dailyKey, monthlyKey); err != nil {
			return 0, 0, err
		}
	}
	return newBalance, newFrozen, nil
}

// cliTeamDirectDebitTx deducts directly from a team principal balance (e.g. synchronous TTS/voice/director
// settlement or instant spare-pool BGM). When allowOverdraft is true (post-upstream settlement),
// the debit is always recorded even if balance goes negative or the team was suspended/archived mid-flight
// so completed upstream work is never given for free.
func cliTeamDirectDebitTx(
	ctx context.Context,
	tx *sql.Tx,
	teamID, principalUID, actorUID int64,
	amount float64,
	allowOverdraft bool,
	checkPolicy bool,
	refType, refID, idemKey, model string,
) (newBalance float64, overdrafted bool, err error) {
	return cliTeamDirectDebitWithMetaTx(ctx, tx, teamID, principalUID, actorUID, amount, allowOverdraft, checkPolicy, refType, refID, idemKey, model, nil)
}

func cliTeamDirectDebitWithMetaTx(
	ctx context.Context, tx *sql.Tx, teamID, principalUID, actorUID int64,
	amount float64, allowOverdraft, checkPolicy bool, refType, refID, idemKey, model string, meta *cliTeamAttributionMeta,
) (newBalance float64, overdrafted bool, err error) {
	requireActive := checkPolicy || !allowOverdraft
	p, err := lockCLITeamTx(ctx, tx, teamID, principalUID, actorUID, requireActive, checkPolicy)
	if err != nil {
		return 0, false, err
	}
	if checkPolicy {
		if p.BillingMode != "" && p.BillingMode != service.TeamBillingBalance && p.OveragePolicy != service.TeamOverageWallet {
			return 0, false, service.ErrCLITeamBalanceInsufficient
		}
		if !cliTeamModelAllowedJSON(p.TeamAllowedJSON, model) || !cliTeamModelAllowedJSON(p.MemberAllowedJSON, model) {
			return 0, false, service.ErrCLITeamModelForbidden
		}
	}

	amtDec := quantizeTeamAmount(amount)
	beforeBal, _, _, available, err := cliTeamAvailableBalanceWithStatusTx(ctx, tx, teamID, principalUID, requireActive)
	if err != nil {
		return 0, false, err
	}
	dailyKey, monthlyKey := cliTeamBudgetPeriodKeys(p.Timezone, time.Now())

	if checkPolicy {
		if amtDec.IsPositive() && available.LessThan(amtDec) {
			return 0, false, service.ErrCLITeamBalanceInsufficient
		}
		if err := checkCLITeamBudgetCapsTx(ctx, tx, p, dailyKey, monthlyKey, amtDec, ""); err != nil {
			return 0, false, err
		}
	}

	if !amtDec.IsPositive() {
		return beforeBal.InexactFloat64(), false, nil
	}

	sufficient := available.GreaterThanOrEqual(amtDec)
	if !sufficient && !allowOverdraft {
		return 0, false, service.ErrCLITeamBalanceInsufficient
	}

	var afterBal decimal.Decimal
	if err = tx.QueryRowContext(ctx, `UPDATE users
		SET balance = balance - $2, updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL
		RETURNING balance`, principalUID, amtDec).Scan(&afterBal); err != nil {
		return 0, false, err
	}

	if err = cliTeamRecordLedgerAndCountersTx(ctx, tx, teamID, actorUID, dailyKey, monthlyKey, amtDec, beforeBal, afterBal, refType, refID, idemKey); err != nil {
		return 0, false, err
	}
	if err = recordCLITeamAttributionTx(ctx, tx, teamID, actorUID, refType, refID, amtDec, meta); err != nil {
		return 0, false, err
	}
	return afterBal.InexactFloat64(), !sufficient, nil
}

func cliTeamRecordLedgerAndCountersTx(
	ctx context.Context,
	tx *sql.Tx,
	teamID, actorUID int64,
	dailyKey, monthlyKey string,
	amount, balanceBefore, balanceAfter decimal.Decimal,
	refType, refID, idemKey string,
) error {
	if !amount.IsPositive() || teamID <= 0 {
		return nil
	}
	type counterKey struct {
		scope  string
		id     int64
		period string
		key    string
	}
	dims := []counterKey{
		{scope: "team", id: teamID, period: "daily", key: dailyKey},
		{scope: "team", id: teamID, period: "monthly", key: monthlyKey},
	}
	if actorUID > 0 {
		dims = append(dims,
			counterKey{scope: "member", id: actorUID, period: "daily", key: dailyKey},
			counterKey{scope: "member", id: actorUID, period: "monthly", key: monthlyKey},
		)
	}
	// Deterministic lock order matching applyTeamBillingPostDeductTx.
	sort.Slice(dims, func(i, j int) bool {
		if dims[i].scope != dims[j].scope {
			return dims[i].scope < dims[j].scope
		}
		if dims[i].id != dims[j].id {
			return dims[i].id < dims[j].id
		}
		if dims[i].period != dims[j].period {
			return dims[i].period < dims[j].period
		}
		return dims[i].key < dims[j].key
	})
	for _, d := range dims {
		if _, err := tx.ExecContext(ctx, `INSERT INTO team_budget_counters
			(team_id, scope_type, scope_id, period_type, period_key, spent_amount, request_count)
			VALUES ($1, $2, $3, $4, $5, $6, 1)
			ON CONFLICT (team_id, scope_type, scope_id, period_type, period_key) DO UPDATE
			SET spent_amount = team_budget_counters.spent_amount + EXCLUDED.spent_amount,
				request_count = team_budget_counters.request_count + 1,
				updated_at = NOW()`,
			teamID, d.scope, d.id, d.period, d.key, amount); err != nil {
			return err
		}
	}

	if strings.TrimSpace(idemKey) == "" {
		idemKey = fmt.Sprintf("cli:%s:%s:%d", refType, refID, time.Now().UnixNano())
	}
	if len(idemKey) > 160 {
		idemKey = idemKey[:160]
	}
	var actorArg any
	if actorUID > 0 {
		actorArg = actorUID
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO team_wallet_ledger
		(team_id, entry_type, amount, balance_before, balance_after, actor_user_id, ref_type, ref_id, idempotency_key, metadata)
		VALUES ($1, 'usage_debit', $2, $3, $4, $5, $6, $7, $8, '{"source":"cli"}'::jsonb)
		ON CONFLICT (team_id, idempotency_key) DO NOTHING`,
		teamID, amount.Neg(), balanceBefore, balanceAfter, actorArg, refType, refID, idemKey); err != nil {
		return err
	}
	return nil
}
