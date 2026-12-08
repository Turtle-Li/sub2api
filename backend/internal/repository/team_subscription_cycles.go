package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/shopspring/decimal"
)

func teamSubscriptionEvent(ctx context.Context, tx *sql.Tx, teamID int64, cycleID, seatID, actorID *int64, kind, key string, amount decimal.Decimal, refType, refID string, metadata any) error {
	if metadata == nil {
		metadata = map[string]any{}
	}
	blob, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO team_subscription_ledger(team_id,cycle_id,seat_id,entry_type,amount,actor_user_id,ref_type,ref_id,idempotency_key,metadata)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb)`, teamID, cycleID, seatID, kind, amount, actorID, refType, refID, key, string(blob))
	return err
}

func teamSubscriptionInvalidate(ctx context.Context, tx *sql.Tx, teamID int64, users ...int64) error {
	if len(users) == 0 {
		_, err := tx.ExecContext(ctx, `SELECT enqueue_auth_cache_invalidation(k.key) FROM team_api_key_bindings b JOIN api_keys k ON k.id=b.api_key_id WHERE b.team_id=$1 AND k.deleted_at IS NULL`, teamID)
		return err
	}
	for _, id := range users {
		if id == 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, `SELECT enqueue_auth_cache_invalidation(k.key) FROM team_api_key_bindings b JOIN api_keys k ON k.id=b.api_key_id WHERE b.team_id=$1 AND b.member_user_id=$2 AND k.deleted_at IS NULL`, teamID, id); err != nil {
			return err
		}
	}
	return nil
}

func teamSubscriptionNow(ctx context.Context, tx *sql.Tx) (now time.Time, err error) {
	err = tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now)
	return now.UTC(), err
}

// AdvanceTeamSubscriptionCyclesTx requires the team row lock. now is sampled
// from PostgreSQL after obtaining that lock, once for the whole operation.
func AdvanceTeamSubscriptionCyclesTx(ctx context.Context, tx *sql.Tx, teamID int64, now time.Time) (int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,cycle_no,status,starts_at,expires_at,seat_count,default_seat_quota FROM team_subscription_cycles
 WHERE team_id=$1 AND (status='active' OR (status='scheduled' AND starts_at <= $2)) ORDER BY id FOR UPDATE`, teamID, now)
	if err != nil {
		return 0, err
	}
	type cycle struct {
		id         int64
		no, seats  int
		state      string
		start, end time.Time
		quota      decimal.Decimal
	}
	var cycles []cycle
	for rows.Next() {
		var c cycle
		if err = rows.Scan(&c.id, &c.no, &c.state, &c.start, &c.end, &c.seats, &c.quota); err != nil {
			_ = rows.Close()
			return 0, err
		}
		cycles = append(cycles, c)
	}
	if err = rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	_ = rows.Close()
	var active int64
	var expired []cycle
	var next *cycle
	for _, c := range cycles {
		if !now.Before(c.end) {
			expired = append(expired, c)
		} else if c.state == "active" {
			active = c.id
		} else {
			candidate := c
			next = &candidate
		}
	}
	// Lock existing membership rows before any seat rows touched by transition.
	if next != nil {
		if _, err = tx.ExecContext(ctx, `SELECT user_id FROM team_members WHERE team_id=$1 AND status IN ('active','suspended') ORDER BY user_id FOR UPDATE`, teamID); err != nil {
			return 0, err
		}
	}
	for _, c := range expired {
		var amount decimal.Decimal
		if err = tx.QueryRowContext(ctx, `SELECT c.overage_pool_quota-c.overage_pool_used-c.overage_pool_reserved +
   CASE WHEN c.status='scheduled' THEN c.seat_count*c.default_seat_quota ELSE COALESCE((SELECT SUM(quota_limit-used_amount-reserved_amount) FROM team_subscription_seats WHERE cycle_id=c.id),0) END
   - COALESCE((SELECT SUM(amount) FROM team_subscription_ledger WHERE cycle_id=c.id AND entry_type='funding_tail_expired'),0)
   FROM team_subscription_cycles c WHERE id=$1`, c.id).Scan(&amount); err != nil {
			return 0, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE team_subscription_cycles SET status='expired',settled_at=$2,updated_at=$2 WHERE id=$1`, c.id, now); err != nil {
			return 0, err
		}
		if err = teamSubscriptionEvent(ctx, tx, teamID, &c.id, nil, nil, "cycle_expired", fmt.Sprintf("cycle:%d:expired", c.id), amount, "", "", nil); err != nil {
			return 0, err
		}
	}
	if next != nil {
		if err = activateTeamSubscriptionCycle(ctx, tx, teamID, next.id, next.no, next.seats, next.quota, now); err != nil {
			return 0, err
		}
		active = next.id
	}
	if len(expired) > 0 || next != nil {
		if err = teamSubscriptionInvalidate(ctx, tx, teamID); err != nil {
			return 0, err
		}
	}
	return active, nil
}

func activateTeamSubscriptionCycle(ctx context.Context, tx *sql.Tx, teamID, cycleID int64, cycleNo, seats int, quota decimal.Decimal, now time.Time) error {
	// Choose the last actually activated predecessor, not an entirely missed
	// schedule. Preserve prior seat order except that downsizing keeps the owner.
	if _, err := tx.ExecContext(ctx, `WITH previous AS (
  SELECT c.id,c.seat_count FROM team_subscription_cycles c JOIN team_subscription_ledger l ON l.cycle_id=c.id AND l.entry_type='cycle_activated'
  WHERE c.team_id=$1 AND c.cycle_no<$3 ORDER BY c.cycle_no DESC LIMIT 1
 ), candidates AS (
  SELECT m.user_id,ROW_NUMBER() OVER(ORDER BY CASE WHEN (p.id IS NULL OR p.seat_count>$4) AND m.role='owner' THEN 0 ELSE 1 END,
   prior.seat_no NULLS LAST,m.joined_at,m.user_id) AS slot
  FROM team_members m LEFT JOIN previous p ON TRUE LEFT JOIN team_subscription_seats prior ON prior.cycle_id=p.id AND prior.assigned_user_id=m.user_id
  WHERE m.team_id=$1 AND ((p.id IS NULL AND m.status='active') OR (prior.id IS NOT NULL AND m.status IN ('active','suspended')))
 ) INSERT INTO team_subscription_seats(team_id,cycle_id,seat_no,assigned_user_id,quota_limit,assigned_at)
 SELECT $1,$2,g.slot,m.user_id,$5,CASE WHEN m.user_id IS NOT NULL THEN $6::timestamptz END FROM generate_series(1,$4) g(slot) LEFT JOIN candidates m ON m.slot=g.slot`,
		teamID, cycleID, cycleNo, seats, quota, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE team_subscription_cycles SET status='active',updated_at=$2 WHERE id=$1`, cycleID, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE teams SET max_members=GREATEST(max_members,$2) WHERE id=$1 AND max_members<$2`, teamID, seats); err != nil {
		return err
	}
	return teamSubscriptionEvent(ctx, tx, teamID, &cycleID, nil, nil, "cycle_activated", fmt.Sprintf("cycle:%d:activated", cycleID), decimal.Zero, "", "", nil)
}

func teamSubscriptionLock(ctx context.Context, tx *sql.Tx, teamID int64) (string, error) {
	var mode string
	err := tx.QueryRowContext(ctx, `SELECT billing_mode FROM teams WHERE id=$1 FOR NO KEY UPDATE`, teamID).Scan(&mode)
	return mode, err
}

func (r *TeamWorkspaceRepository) maintainTeamSubscriptions(ctx context.Context) error {
	if !runtimegate.SharedWorkAllowed() {
		return nil
	}
	rows, err := r.db.QueryContext(ctx, `SELECT team_id FROM (
  SELECT team_id FROM team_subscription_cycles WHERE (status='active' AND expires_at<=statement_timestamp()) OR (status='scheduled' AND starts_at<=statement_timestamp())
  UNION SELECT team_id FROM team_subscription_funding_holds WHERE status='held' AND lease_expires_at<=statement_timestamp()
 ) candidates ORDER BY team_id LIMIT 100`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	var failures error
	for _, id := range ids {
		if !runtimegate.SharedWorkAllowed() {
			break
		}
		teamCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err = r.write(teamCtx, func(tx *sql.Tx) error {
			if _, err := teamSubscriptionLock(teamCtx, tx, id); err != nil {
				return err
			}
			if !runtimegate.SharedWorkAllowed() {
				return nil
			}
			now, err := teamSubscriptionNow(teamCtx, tx)
			if err != nil {
				return err
			}
			_, err = AdvanceTeamSubscriptionCyclesTx(teamCtx, tx, id, now)
			return err
		})
		if err == nil && runtimegate.SharedWorkAllowed() {
			err = r.write(teamCtx, func(tx *sql.Tx) error {
				if _, err := teamSubscriptionLock(teamCtx, tx, id); err != nil {
					return err
				}
				if !runtimegate.SharedWorkAllowed() {
					return nil
				}
				now, err := teamSubscriptionNow(teamCtx, tx)
				if err != nil {
					return err
				}
				return expireTeamSubscriptionHolds(teamCtx, tx, id, now)
			})
		}
		cancel()
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("team %d: %w", id, err))
		}
	}
	return failures
}

func expireTeamSubscriptionHolds(ctx context.Context, tx *sql.Tx, teamID int64, now time.Time) error {
	// The team row is already locked; release without ever deducting money.
	for _, stmt := range []string{
		`SELECT c.id FROM team_subscription_cycles c WHERE c.id IN (SELECT cycle_id FROM team_subscription_funding_holds WHERE team_id=$1 AND status='held' AND lease_expires_at<=$2) ORDER BY c.id FOR UPDATE`,
		`SELECT s.id FROM team_subscription_seats s WHERE s.id IN (SELECT seat_id FROM team_subscription_funding_holds WHERE team_id=$1 AND status='held' AND lease_expires_at<=$2) ORDER BY s.id FOR UPDATE`,
		`SELECT id FROM team_subscription_funding_holds WHERE team_id=$1 AND status='held' AND lease_expires_at<=$2 ORDER BY id FOR UPDATE`,
		`WITH expired AS (SELECT seat_id,SUM(reserved_seat) AS amount FROM team_subscription_funding_holds WHERE team_id=$1 AND status='held' AND lease_expires_at<=$2 AND seat_id IS NOT NULL GROUP BY seat_id)
   UPDATE team_subscription_seats s SET reserved_amount=s.reserved_amount-expired.amount,updated_at=$2 FROM expired WHERE s.id=expired.seat_id`,
		`WITH expired AS (SELECT cycle_id,SUM(reserved_pool) AS amount FROM team_subscription_funding_holds WHERE team_id=$1 AND status='held' AND lease_expires_at<=$2 AND cycle_id IS NOT NULL GROUP BY cycle_id)
   UPDATE team_subscription_cycles c SET overage_pool_reserved=c.overage_pool_reserved-expired.amount,updated_at=$2 FROM expired WHERE c.id=expired.cycle_id`,
		`INSERT INTO team_subscription_ledger(team_id,cycle_id,seat_id,entry_type,amount,ref_type,ref_id,idempotency_key,metadata)
   SELECT h.team_id,h.cycle_id,h.seat_id,'funding_tail_expired',h.reserved_seat+h.reserved_pool,
     'funding_hold',h.id::text,'hold:'||h.id||':expired-tail','{}'::jsonb
   FROM team_subscription_funding_holds h JOIN team_subscription_cycles c ON c.id=h.cycle_id
   WHERE h.team_id=$1 AND h.status='held' AND h.lease_expires_at<=$2 AND (c.status IN ('expired','revoked') OR c.expires_at<=$2)
     AND h.reserved_seat+h.reserved_pool>0`,
		`UPDATE team_subscription_funding_holds SET status='expired',reserved_seat=0,reserved_pool=0,reserved_wallet=0,updated_at=$2 WHERE team_id=$1 AND status='held' AND lease_expires_at<=$2`,
	} {
		if _, err := tx.ExecContext(ctx, stmt, teamID, now); err != nil {
			return err
		}
	}
	return nil
}

func teamSubscriptionMemberSeat(ctx context.Context, tx *sql.Tx, teamID, cycleID, actor, target int64, now time.Time, assign bool) error {
	var seatID, version int64
	kind := "seat_unassigned"
	query := `UPDATE team_subscription_seats SET assigned_user_id=NULL,assigned_at=NULL,assignment_version=assignment_version+1,updated_at=$3 WHERE cycle_id=$1 AND assigned_user_id=$2 RETURNING id,assignment_version`
	if assign {
		kind = "seat_assigned"
		query = `UPDATE team_subscription_seats SET assigned_user_id=$2,assigned_at=$3,assignment_version=assignment_version+1,updated_at=$3 WHERE id=(
    SELECT id FROM team_subscription_seats WHERE cycle_id=$1 AND assigned_user_id IS NULL AND used_amount=0 AND reserved_amount=0 ORDER BY seat_no LIMIT 1
  ) RETURNING id,assignment_version`
	}
	err := tx.QueryRowContext(ctx, query, cycleID, target, now).Scan(&seatID, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = teamSubscriptionInvalidate(ctx, tx, teamID, target); err != nil {
		return err
	}
	return teamSubscriptionEvent(ctx, tx, teamID, &cycleID, &seatID, &actor, kind, fmt.Sprintf("seat:%d:assignment:%d", seatID, version), decimal.Zero, "member", fmt.Sprint(target), nil)
}
