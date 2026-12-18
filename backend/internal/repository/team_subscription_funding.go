package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

// The latest *activated* cycle, not an entirely missed schedule, defines
// post-expiration access. Rejoining does not revive a removed member's seat.
const teamHadExpiredSeatSQL = `EXISTS(SELECT 1 FROM (
 SELECT c0.id,c0.status,c0.expires_at FROM team_subscription_cycles c0 JOIN team_subscription_ledger l
 ON l.cycle_id=c0.id AND l.entry_type='cycle_activated' WHERE c0.team_id=t.id ORDER BY c0.cycle_no DESC LIMIT 1
 ) last JOIN team_subscription_seats previous ON previous.cycle_id=last.id AND previous.assigned_user_id=b.member_user_id
 WHERE last.status<>'revoked' AND last.expires_at<=statement_timestamp() AND m.status='active' AND m.joined_at<last.expires_at)`

type teamFundingState struct {
	policy, scope                                 string
	version                                       int64
	cycle, seat, member                           *int64
	assignment                                    int64
	previouslySeated                              bool
	seatAvailable, poolAvailable, walletAvailable decimal.Decimal
}

type teamFundingSplit struct{ Seat, Pool, Wallet decimal.Decimal }

// ValidateAndStampTeamBalanceAdmission executes the authoritative final admission gate
// for a balance-mode team API key under the same FOR NO KEY UPDATE OF teams lock used by
// CLI reservations. Because the caller has already written both its Redis wallet lease and
// Redis budget leases BEFORE acquiring this team lock, validating PG + Redis inflight here
// strictly serializes CLI vs balance-mode API key admission for both wallet balance and
// daily/monthly budgets (preventing any cross-store double allocation).
func (r *apiKeyRepository) ValidateAndStampTeamBalanceAdmission(
	ctx context.Context,
	key *service.APIKey,
	estimate float64,
	dims []service.TeamBudgetDimension,
) (time.Time, error) {
	if r == nil || r.sql == nil || key == nil || key.Team == nil {
		return time.Time{}, service.ErrTeamBillingUnavailable
	}
	db, ok := r.sql.(*sql.DB)
	if !ok || db == nil {
		return r.StampTeamBalanceAdmission(ctx, key)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = tx.Rollback() }()

	teamID := key.Team.TeamID
	var at time.Time
	err = tx.QueryRowContext(ctx, `WITH eligible AS MATERIALIZED (
		SELECT t.id FROM teams t
		JOIN team_api_key_bindings b ON b.api_key_id=$2 AND b.team_id=t.id AND b.status='active'
		JOIN api_keys k ON k.id=b.api_key_id AND (k.user_id=t.principal_user_id OR (b.key_scope='member' AND k.user_id=b.member_user_id)) AND k.deleted_at IS NULL AND k.status='active'
		WHERE t.id=$1 AND t.principal_user_id=$3 AND t.billing_mode='balance' AND t.status='active' AND t.deleted_at IS NULL
		FOR NO KEY UPDATE OF t
	) SELECT clock_timestamp() FROM eligible`, teamID, key.ID, key.UserID).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, service.ErrTeamBillingUnavailable
	}
	if err != nil {
		return time.Time{}, err
	}

	// Lock principal user row in canonical lock order (teams -> users) and verify unified
	// available cash balance = balance - frozen_balance - reserved_wallet - redisWalletInflight >= 0.
	// Note: this request's own estimate is ALREADY recorded in redisWalletInflight when estimate > 0.
	var balance, frozen, bonus decimal.Decimal
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(u.balance, 0), COALESCE(u.frozen_balance, 0), COALESCE(u.bonus_balance, 0)
		FROM users u
		WHERE u.id = $1 AND u.status = 'active' AND u.deleted_at IS NULL
		FOR NO KEY UPDATE OF u`, key.UserID).Scan(&balance, &frozen, &bonus)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, service.ErrTeamBillingUnavailable
	}
	if err != nil {
		return time.Time{}, err
	}
	if !bonus.IsZero() {
		return time.Time{}, service.ErrTeamSettlementUnavailable
	}

	var reservedWallet decimal.Decimal
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(reserved_wallet), 0)
		FROM team_subscription_funding_holds
		WHERE team_id = $1 AND status = 'held' AND lease_expires_at > $2`, teamID, at).Scan(&reservedWallet); err != nil {
		return time.Time{}, err
	}

	redisWalletInflight, err := service.ReadCLITeamRedisWalletInflight(ctx, key.UserID)
	if err != nil {
		return time.Time{}, err
	}
	eps := decimal.New(1, -8)
	// When estimate > 0, reserveInflight has already added estimate into redisWalletInflight.
	// Requiring remaining >= -eps guarantees balance - frozen - reservedWallet - sum(all inflight incl. self) >= 0.
	remaining := balance.Sub(frozen).Sub(reservedWallet).Sub(redisWalletInflight)
	if estimate <= 0 && !remaining.IsPositive() {
		return time.Time{}, service.ErrTeamInsufficientBalance
	}
	if estimate > 0 && remaining.Add(eps).IsNegative() {
		return time.Time{}, service.ErrTeamInsufficientBalance
	}

	// Authoritative cross-store budget cap re-verification under the same team lock.
	// dims contains ALL applicable dimensions (including those where the stale auth snapshot
	// had Cap <= 0). If PG now has a positive cap on a dimension that was NOT leased in Redis
	// (d.Cap <= 0 && estimate > 0), fail closed so the caller releases its leases and re-admits
	// with a fresh auth snapshot that registers the Redis budget lease for that dimension.
	if len(dims) > 0 {
		dimsJSON, err := json.Marshal(dims)
		if err != nil {
			return time.Time{}, err
		}
		caps, err := readTeamReservationBudgetCaps(ctx, tx, teamID, dimsJSON, len(dims))
		if err != nil {
			return time.Time{}, err
		}
		activeDims := make([]service.TeamBudgetDimension, 0, len(dims))
		activeCaps := make([]decimal.Decimal, 0, len(dims))
		for i, d := range dims {
			capVal := caps[i]
			if !capVal.IsPositive() {
				continue
			}
			if d.Cap <= 0 && estimate > 0 {
				return time.Time{}, service.ErrTeamBillingUnavailable
			}
			activeDims = append(activeDims, d)
			activeCaps = append(activeCaps, capVal)
		}
		if len(activeDims) > 0 {
			redisBudgets, err := service.ReadCLITeamRedisBudgetInflightForDims(ctx, teamID, activeDims)
			if err != nil {
				return time.Time{}, err
			}
			for i, d := range activeDims {
				capVal := activeCaps[i]
				dimJSON, err := json.Marshal([]map[string]any{{"Scope": d.Scope, "ID": d.ID, "Period": d.Period, "Key": d.Key}})
				if err != nil {
					return time.Time{}, err
				}
				var pgPending decimal.Decimal
				if err = tx.QueryRowContext(ctx, `SELECT
					COALESCE((SELECT spent_amount FROM team_budget_counters WHERE team_id=$1 AND scope_type=$2 AND scope_id=$3 AND period_type=$4 AND period_key=$5), 0)
					+ COALESCE((SELECT SUM(estimate_amount) FROM team_subscription_funding_holds WHERE team_id=$1 AND status='held' AND lease_expires_at>$6 AND budget_dimensions @> $7::jsonb), 0)
					+ COALESCE((SELECT SUM(held_amount) FROM cli_team_budget_holds WHERE team_id=$1 AND status='held'
						AND (($2='team' AND $3=$1) OR ($2='member' AND member_user_id=$3))
						AND (($4='daily' AND daily_key=$5) OR ($4='monthly' AND monthly_key=$5))), 0)`,
					teamID, d.Scope, d.ID, d.Period, d.Key, at, string(dimJSON)).Scan(&pgPending); err != nil {
					return time.Time{}, err
				}
				total := pgPending.Add(redisBudgets[i])
				if total.GreaterThan(capVal.Add(eps)) {
					return time.Time{}, service.TeamBudgetExceeded(d)
				}
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return time.Time{}, err
	}
	return at, nil
}

// Serialize a legacy admission with first subscription activation. A queued
// balance bill can later prove it was admitted before the cutover, while a
// stale balance-mode auth snapshot cannot authorize a new post-cutover send.
func (r *apiKeyRepository) StampTeamBalanceAdmission(ctx context.Context, key *service.APIKey) (time.Time, error) {
	q, ok := r.sql.(teamQueryer)
	if !ok || key == nil || key.Team == nil {
		return time.Time{}, service.ErrTeamBillingUnavailable
	}
	var at time.Time
	err := q.QueryRowContext(ctx, `WITH eligible AS MATERIALIZED (
  SELECT t.id FROM teams t JOIN team_api_key_bindings b ON b.api_key_id=$2 AND b.team_id=t.id AND b.status='active'
  JOIN api_keys k ON k.id=b.api_key_id AND (k.user_id=t.principal_user_id OR (b.key_scope='member' AND k.user_id=b.member_user_id)) AND k.deleted_at IS NULL AND k.status='active'
  WHERE t.id=$1 AND t.principal_user_id=$3 AND t.billing_mode='balance' AND t.status='active' AND t.deleted_at IS NULL
  FOR NO KEY UPDATE OF t
 ) SELECT clock_timestamp() FROM eligible`, key.Team.TeamID, key.ID, key.UserID).Scan(&at)
	return at, err
}

func (f teamFundingState) authorize() error {
	if f.cycle == nil {
		if f.policy != service.TeamOverageWallet {
			return service.ErrTeamSubscriptionExpired
		}
		if f.scope == "member" && !f.previouslySeated {
			return service.ErrTeamSeatNotAssigned
		}
		return nil
	}
	if f.scope == "member" && f.seat == nil {
		return service.ErrTeamSeatNotAssigned
	}
	if f.scope == "service" && f.policy == service.TeamOverageBlock {
		return service.ErrTeamServiceKeyFunding
	}
	return nil
}

func (f teamFundingState) split(amount decimal.Decimal) (out teamFundingSplit, err error) {
	if err = f.authorize(); err != nil {
		return
	}
	if f.cycle != nil {
		out.Seat = decimal.Min(amount, f.seatAvailable)
		if f.policy != service.TeamOverageBlock {
			out.Pool = decimal.Min(amount.Sub(out.Seat), f.poolAvailable)
		}
	}
	if f.policy == service.TeamOverageWallet {
		out.Wallet = decimal.Min(amount.Sub(out.Seat).Sub(out.Pool), f.walletAvailable)
	}
	if out.Seat.Add(out.Pool).Add(out.Wallet).LessThan(amount) {
		switch f.policy {
		case service.TeamOverageBlock:
			err = service.ErrTeamSeatQuotaExceeded
		case service.TeamOveragePool:
			err = service.ErrTeamOveragePoolExhausted
		default:
			err = service.ErrTeamInsufficientBalance
		}
	}
	return
}

func teamFundingRead(ctx context.Context, q teamQueryer, key *service.APIKey, now time.Time) (f teamFundingState, err error) {
	if !key.IsSeatSubscriptionKey() {
		return f, service.ErrTeamBillingUnavailable
	}
	var asOf *time.Time
	if !now.IsZero() {
		asOf = &now
	}
	project, override, resolved := key.TeamFundingProject()
	groupID := key.GroupID
	if d := key.BundleDecision; d != nil {
		if key.GroupID == nil || *key.GroupID != d.LeafGroupID || d.Endpoint.Async {
			return f, service.ErrTeamBillingUnavailable
		}
		if err = lockBundleFunding(ctx, q, key.ID, *d, true); err != nil {
			return f, err
		}
		groupID = &d.EntryGroupID
	}
	err = q.QueryRowContext(ctx, `SELECT t.overage_policy,t.subscription_policy_version,b.key_scope,c.id,s.id,b.member_user_id,COALESCE(s.assignment_version,0),`+teamHadExpiredSeatSQL+`,
 COALESCE(s.quota_limit-s.used_amount-s.reserved_amount,0),COALESCE(c.overage_pool_quota-c.overage_pool_used-c.overage_pool_reserved,0),
 GREATEST(0,u.balance-u.frozen_balance-COALESCE((SELECT SUM(h.reserved_wallet) FROM team_subscription_funding_holds h WHERE h.team_id=t.id
 AND h.status='held' AND h.lease_expires_at>admission.at),0))
 FROM teams t CROSS JOIN (SELECT COALESCE($4::timestamptz,statement_timestamp()) AS at) admission
 JOIN users u ON u.id=t.principal_user_id AND u.status='active' AND u.deleted_at IS NULL AND u.bonus_balance=0
 JOIN team_api_key_bindings b ON b.team_id=t.id AND b.api_key_id=$2 AND b.status='active'
 JOIN api_keys k ON k.id=b.api_key_id AND (k.user_id=u.id OR (b.key_scope='member' AND k.user_id=b.member_user_id)) AND k.deleted_at IS NULL AND k.status='active'
  AND (k.expires_at IS NULL OR k.expires_at>admission.at) AND (k.quota<=0 OR k.quota_used<k.quota)
 JOIN groups g ON g.id=COALESCE($6::bigint,k.group_id) AND g.status='active' AND g.deleted_at IS NULL AND g.subscription_type<>'subscription'
 LEFT JOIN team_members m ON m.team_id=t.id AND m.user_id=b.member_user_id
 LEFT JOIN users actor ON actor.id=m.user_id AND actor.status='active' AND actor.deleted_at IS NULL
 LEFT JOIN team_projects p ON p.team_id=t.id AND p.id=$7 AND p.status='active'
 LEFT JOIN team_subscription_cycles c ON c.team_id=t.id AND c.status='active' AND c.starts_at<=admission.at AND c.expires_at>admission.at
 LEFT JOIN team_subscription_seats s ON s.cycle_id=c.id AND s.assigned_user_id=b.member_user_id AND b.key_scope='member'
 WHERE t.id=$1 AND t.status='active' AND t.deleted_at IS NULL AND t.billing_mode='seat_subscription' AND u.id=$3
 AND ($6::bigint IS NULL OR k.group_id=$6)
 AND (NOT g.is_exclusive OR EXISTS(SELECT 1 FROM user_allowed_groups a WHERE a.user_id=u.id AND a.group_id=g.id))
 AND (t.allowed_group_ids='[]'::jsonb OR t.allowed_group_ids @> jsonb_build_array(g.id))
 AND b.member_user_id IS NOT DISTINCT FROM $5::bigint AND (b.key_scope='service' OR (b.key_scope='member' AND m.status='active' AND actor.id IS NOT NULL
  AND (m.allowed_group_ids='[]'::jsonb OR m.allowed_group_ids @> jsonb_build_array(g.id))))
 AND (NOT $9::boolean OR (($7::bigint IS NULL OR p.id IS NOT NULL) AND
  (CASE WHEN $8::boolean THEN b.allow_header_project_override AND p.id IS NOT NULL AND (b.allowed_project_ids='[]'::jsonb OR b.allowed_project_ids @> jsonb_build_array(p.id))
  ELSE b.default_project_id IS NOT DISTINCT FROM $7::bigint END)))`,
		key.Team.TeamID, key.ID, key.UserID, asOf, key.Team.MemberUserID, groupID, project, override, resolved).Scan(&f.policy, &f.version, &f.scope, &f.cycle, &f.seat, &f.member, &f.assignment, &f.previouslySeated, &f.seatAvailable, &f.poolAvailable, &f.walletAvailable)
	if errors.Is(err, sql.ErrNoRows) {
		err = service.ErrTeamBillingUnavailable
	}
	return
}

func (r *apiKeyRepository) subscriptionFundingTx(ctx context.Context, fn func(*sql.Tx) error) error {
	db, ok := r.sql.(*sql.DB)
	if !ok || db == nil {
		return service.ErrTeamBillingUnavailable
	}
	return NewTeamWorkspaceRepository(db, nil, nil).write(ctx, fn)
}

func (r *apiKeyRepository) maybeAdvanceTeamFundingCycle(ctx context.Context, key *service.APIKey) error {
	var needed bool
	q, ok := r.sql.(teamQueryer)
	if !ok {
		return service.ErrTeamBillingUnavailable
	}
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM team_subscription_cycles WHERE team_id=$1 AND status='scheduled'
 AND starts_at<=statement_timestamp() AND expires_at>statement_timestamp())`, key.Team.TeamID).Scan(&needed); err != nil {
		return err
	}
	if !needed {
		return nil
	}
	return r.subscriptionFundingTx(ctx, func(tx *sql.Tx) error {
		if _, err := teamSubscriptionLock(ctx, tx, key.Team.TeamID); err != nil {
			return err
		}
		_, _, err := lockAndAdvanceTeamSubscription(ctx, tx, key.Team.TeamID)
		return err
	})
}

func (r *apiKeyRepository) CheckTeamSubscriptionFunding(ctx context.Context, key *service.APIKey) error {
	q, ok := r.sql.(teamQueryer)
	if !ok {
		return service.ErrTeamBillingUnavailable
	}
	f, err := teamFundingRead(ctx, q, key, time.Time{})
	if err != nil {
		return err
	}
	if f.cycle == nil {
		if err = r.maybeAdvanceTeamFundingCycle(ctx, key); err != nil {
			return err
		}
		if f, err = teamFundingRead(ctx, q, key, time.Time{}); err != nil {
			return err
		}
	}
	_, err = f.split(decimal.New(1, -8))
	return err
}

func (r *apiKeyRepository) ReserveTeamSubscriptionFunding(ctx context.Context, key *service.APIKey, token string, estimate float64, dims []service.TeamBudgetDimension, ttl time.Duration) error {
	return r.subscriptionFundingTx(ctx, func(tx *sql.Tx) error {
		teamID := key.Team.TeamID
		if _, err := teamSubscriptionLock(ctx, tx, teamID); err != nil {
			return err
		}
		now, _, err := lockAndAdvanceTeamSubscription(ctx, tx, teamID)
		if err != nil {
			return err
		}
		f, err := teamFundingRead(ctx, tx, key, now)
		if err != nil {
			return err
		}
		if f.seat != nil {
			if _, err = tx.ExecContext(ctx, `SELECT id FROM team_subscription_seats WHERE id=$1 FOR UPDATE`, *f.seat); err != nil {
				return err
			}
		}
		// Refunds / other wallet mutations take a user lock; refresh the available
		// wallet under the same lock before admitting any fallback hold.
		if f.policy == service.TeamOverageWallet {
			if _, err = tx.ExecContext(ctx, `SELECT id FROM users WHERE id=$1 FOR NO KEY UPDATE`, key.UserID); err != nil {
				return err
			}
			if f, err = teamFundingRead(ctx, tx, key, now); err != nil {
				return err
			}
		}
		amount := decimal.NewFromFloat(estimate).RoundCeil(8)
		split, err := f.split(amount)
		if err != nil {
			return err
		}
		// Authoritative budget reservations travel with this durable hold. The
		// team lock serializes them with committed counter increments, avoiding
		// a partial cross-store reservation when Redis or PostgreSQL is down.
		if dims == nil {
			dims = []service.TeamBudgetDimension{}
		}
		dimsJSON, err := json.Marshal(dims)
		if err != nil {
			return err
		}
		caps, err := readTeamReservationBudgetCaps(ctx, tx, teamID, dimsJSON, len(dims))
		if err != nil {
			return err
		}
		for i, d := range dims {
			cap := caps[i]
			if !cap.IsPositive() {
				continue
			}
			var pending decimal.Decimal
			dim, err := json.Marshal([]map[string]any{{"Scope": d.Scope, "ID": d.ID, "Period": d.Period, "Key": d.Key}})
			if err != nil {
				return err
			}
			if err = tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT spent_amount FROM team_budget_counters WHERE team_id=$1 AND scope_type=$2 AND scope_id=$3 AND period_type=$4 AND period_key=$5),0)
    + COALESCE((SELECT SUM(estimate_amount) FROM team_subscription_funding_holds WHERE team_id=$1 AND status='held' AND lease_expires_at>$6 AND budget_dimensions @> $7::jsonb),0)
    + COALESCE((SELECT SUM(held_amount) FROM cli_team_budget_holds WHERE team_id=$1 AND status='held'
        AND (($2='team' AND $3=$1) OR ($2='member' AND member_user_id=$3))
        AND (($4='daily' AND daily_key=$5) OR ($4='monthly' AND monthly_key=$5))),0)`,
				teamID, d.Scope, d.ID, d.Period, d.Key, now, string(dim)).Scan(&pending); err != nil {
				return err
			}
			if pending.Add(amount).GreaterThan(cap) || pending.GreaterThanOrEqual(cap) {
				return service.TeamBudgetExceeded(d)
			}
		}
		if f.seat != nil && split.Seat.IsPositive() {
			if _, err = tx.ExecContext(ctx, `UPDATE team_subscription_seats SET reserved_amount=reserved_amount+$2 WHERE id=$1`, *f.seat, split.Seat); err != nil {
				return err
			}
		}
		if f.cycle != nil && split.Pool.IsPositive() {
			if _, err = tx.ExecContext(ctx, `UPDATE team_subscription_cycles SET overage_pool_reserved=overage_pool_reserved+$2 WHERE id=$1`, *f.cycle, split.Pool); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO team_subscription_funding_holds(hold_token,team_id,api_key_id,member_user_id,cycle_id,seat_id,assignment_version,policy_version,overage_policy,
   budget_dimensions,estimate_amount,reserved_seat,reserved_pool,reserved_wallet,admitted_at,lease_expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11,$12,$13,$14,$15,$16)`,
			token, teamID, key.ID, f.member, f.cycle, f.seat, f.assignment, f.version, f.policy, string(dimsJSON), amount, split.Seat, split.Pool, split.Wallet, now, now.Add(ttl))
		return err
	})
}

// The cache snapshot describes attribution and the request's budget windows;
// it cannot be the authority for caps changed before the team lock was taken.
func readTeamReservationBudgetCaps(ctx context.Context, tx *sql.Tx, teamID int64, dimensions []byte, count int) ([]decimal.Decimal, error) {
	if count == 0 {
		return nil, nil
	}
	var raw []byte
	err := tx.QueryRowContext(ctx, `WITH requested AS (
 SELECT doc->>'Scope' AS scope, (doc->>'ID')::bigint AS id, doc->>'Period' AS period, ord
 FROM jsonb_array_elements($2::jsonb) WITH ORDINALITY AS d(doc,ord)
 ) SELECT jsonb_agg(CASE d.period
    WHEN 'daily' THEN COALESCE(t.daily_budget_cap,m.daily_budget_cap,b.daily_budget_cap,p.daily_budget_cap)
    WHEN 'monthly' THEN COALESCE(t.monthly_budget_cap,m.monthly_budget_cap,b.monthly_budget_cap,p.monthly_budget_cap)
   END ORDER BY d.ord)
 FROM requested d
 LEFT JOIN teams t ON d.scope='team' AND t.id=$1 AND t.id=d.id
 LEFT JOIN team_members m ON d.scope='member' AND m.team_id=$1 AND m.user_id=d.id AND m.status='active'
 LEFT JOIN team_api_key_bindings b ON d.scope='api_key' AND b.team_id=$1 AND b.api_key_id=d.id AND b.status='active'
 LEFT JOIN team_projects p ON d.scope='project' AND p.team_id=$1 AND p.id=d.id AND p.status='active'`, teamID, string(dimensions)).Scan(&raw)
	if err != nil {
		return nil, err
	}
	var values []*decimal.Decimal
	if err = json.Unmarshal(raw, &values); err != nil || len(values) != count {
		return nil, service.ErrTeamBillingUnavailable.WithCause(err)
	}
	caps := make([]decimal.Decimal, count)
	for i, value := range values {
		if value == nil {
			return nil, service.ErrTeamGatewayPolicy
		}
		caps[i] = *value
	}
	return caps, nil
}

func (r *apiKeyRepository) RenewTeamSubscriptionFunding(ctx context.Context, teamID int64, token string, ttl time.Duration) (bool, error) {
	q, ok := r.sql.(interface {
		ExecContext(context.Context, string, ...any) (sql.Result, error)
	})
	if !ok {
		return false, service.ErrTeamBillingUnavailable
	}
	res, err := q.ExecContext(ctx, `UPDATE team_subscription_funding_holds SET lease_expires_at=clock_timestamp()+$3::bigint*interval '1 second',updated_at=clock_timestamp()
 WHERE team_id=$1 AND hold_token=$2 AND status='held' AND lease_expires_at>clock_timestamp()`, teamID, token, int64(ttl/time.Second))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (r *apiKeyRepository) ReleaseTeamSubscriptionFunding(ctx context.Context, teamID int64, token string) error {
	return r.subscriptionFundingTx(ctx, func(tx *sql.Tx) error {
		if _, err := teamSubscriptionLock(ctx, tx, teamID); err != nil {
			return err
		}
		var id int64
		var cycle, seat *int64
		var status string
		err := tx.QueryRowContext(ctx, `SELECT id,cycle_id,seat_id,status FROM team_subscription_funding_holds WHERE team_id=$1 AND hold_token=$2`, teamID, token).Scan(&id, &cycle, &seat, &status)
		if errors.Is(err, sql.ErrNoRows) || err == nil && status != "held" {
			return nil
		}
		if err != nil {
			return err
		}
		for _, lock := range []struct {
			q  string
			id *int64
		}{
			{`SELECT id FROM team_subscription_cycles WHERE id=$1 FOR UPDATE`, cycle},
			{`SELECT id FROM team_subscription_seats WHERE id=$1 FOR UPDATE`, seat},
			{`SELECT id FROM team_subscription_funding_holds WHERE id=$1 FOR UPDATE`, &id},
		} {
			if lock.id != nil {
				if _, err = tx.ExecContext(ctx, lock.q, *lock.id); err != nil {
					return err
				}
			}
		}
		var sq, pq decimal.Decimal
		if err = tx.QueryRowContext(ctx, `SELECT reserved_seat,reserved_pool FROM team_subscription_funding_holds WHERE id=$1`, id).Scan(&sq, &pq); err != nil {
			return err
		}
		if err = releaseTeamFundingAmounts(ctx, tx, cycle, seat, sq, pq); err != nil {
			return err
		}
		if err = recordTeamFundingTail(ctx, tx, teamID, id, cycle, seat, sq.Add(pq)); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE team_subscription_funding_holds SET status='released',reserved_seat=0,reserved_pool=0,reserved_wallet=0,updated_at=clock_timestamp() WHERE id=$1`, id)
		return err
	})
}

func releaseTeamFundingAmounts(ctx context.Context, tx *sql.Tx, cycle, seat *int64, sq, pq decimal.Decimal) error {
	if seat != nil && sq.IsPositive() {
		if _, err := tx.ExecContext(ctx, `UPDATE team_subscription_seats SET reserved_amount=reserved_amount-$2 WHERE id=$1`, *seat, sq); err != nil {
			return err
		}
	}
	if cycle != nil && pq.IsPositive() {
		if _, err := tx.ExecContext(ctx, `UPDATE team_subscription_cycles SET overage_pool_reserved=overage_pool_reserved-$2 WHERE id=$1`, *cycle, pq); err != nil {
			return err
		}
	}
	return nil
}

func recordTeamFundingTail(ctx context.Context, tx *sql.Tx, teamID, holdID int64, cycle, seat *int64, amount decimal.Decimal) error {
	if cycle == nil || !amount.IsPositive() {
		return nil
	}
	var closed bool
	if err := tx.QueryRowContext(ctx, `SELECT status IN ('expired','revoked') OR expires_at<=clock_timestamp() FROM team_subscription_cycles WHERE id=$1`, *cycle).Scan(&closed); err != nil {
		return err
	}
	if !closed {
		return nil
	}
	return teamSubscriptionEvent(ctx, tx, teamID, cycle, seat, nil, "funding_tail_expired", fmt.Sprintf("hold:%d:expired-tail", holdID), amount, "funding_hold", fmt.Sprint(holdID), nil)
}

func (r *apiKeyRepository) ReadTeamSubscriptionUsage(ctx context.Context, key *service.APIKey) (any, error) {
	q, ok := r.sql.(teamQueryer)
	if !ok {
		return nil, service.ErrTeamBillingUnavailable
	}
	if err := r.maybeAdvanceTeamFundingCycle(ctx, key); err != nil {
		return nil, err
	}
	var doc json.RawMessage
	err := q.QueryRowContext(ctx, `SELECT jsonb_build_object('currency',`+teamSubscriptionCurrency+`,'state',CASE WHEN c.id IS NULL THEN 'inactive' ELSE 'active' END,
  'expires_at',`+teamUTC("c.expires_at")+`,'seat',CASE WHEN s.id IS NOT NULL THEN jsonb_build_object('seat_no',s.seat_no,'quota_limit',s.quota_limit::text,
   'used_amount',s.used_amount::text,'reserved_amount',s.reserved_amount::text,'remaining_amount',GREATEST(0,s.quota_limit-s.used_amount-s.reserved_amount)::numeric(20,8)::text) END)
  FROM teams t JOIN team_api_key_bindings b ON b.api_key_id=$2 AND b.team_id=t.id AND b.status='active'
  LEFT JOIN team_subscription_cycles c ON c.team_id=t.id AND `+teamSubscriptionCurrent+`
  LEFT JOIN team_subscription_seats s ON s.cycle_id=c.id AND s.assigned_user_id=b.member_user_id AND b.key_scope='member'
  WHERE t.id=$1 AND t.billing_mode='seat_subscription'`, key.Team.TeamID, key.ID).Scan(&doc)
	return doc, err
}
