package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/bonusbalance"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

// The caller holds the user's row before inspecting the ordered bucket rows.
func reserveBatchImageBonus(ctx context.Context, tx *sql.Tx, cmd *service.BatchImageBalanceHoldCommand, main decimal.Decimal) (decimal.Decimal, error) {
	var now time.Time
	if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return decimal.Zero, err
	}
	live, expired, err := bonusbalance.ExpireLocked(ctx, tx, cmd.UserID, now)
	if err != nil {
		return decimal.Zero, err
	}
	available := bonusbalance.Sum(live)
	hold := usageBillingAmount(cmd.HoldAmount)
	if main.Add(available).LessThan(hold) {
		return decimal.Zero, service.ErrBatchImageInsufficientBalance
	}
	reserved := decimal.Min(available, hold)
	if reserved.IsPositive() {
		if _, err := tx.ExecContext(ctx, `INSERT INTO batch_image_bonus_funding(batch_id,user_id,api_key_id,reserved_bonus) VALUES($1,$2,$3,$4)`, cmd.BatchID, cmd.UserID, cmd.APIKeyID, reserved); err != nil {
			return decimal.Zero, err
		}
		left := reserved
		for _, b := range live {
			part := decimal.Min(left, b.Remaining)
			if !part.IsPositive() {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO batch_image_bonus_allocations(batch_id,bucket_id,amount) VALUES($1,$2,$3)`, cmd.BatchID, b.ID, part); err != nil {
				return decimal.Zero, err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE bonus_balance_buckets SET remaining_amount=remaining_amount-$2,reserved_amount=reserved_amount+$2,updated_at=$3 WHERE id=$1`, b.ID, part, now); err != nil {
				return decimal.Zero, err
			}
			left = left.Sub(part)
			if left.IsZero() {
				break
			}
		}
	}
	if expired || reserved.IsPositive() {
		if err := bonusbalance.SyncLocked(ctx, tx, cmd.UserID, available.Sub(reserved)); err != nil {
			return decimal.Zero, err
		}
	}
	return hold.Sub(reserved), nil
}

// Settlement honors reserved credit even if its week ended while the job ran.
// Unused money only returns to a still-live bucket; otherwise it expires/is revoked.
func finishBatchImageBonus(ctx context.Context, tx *sql.Tx, cmd *service.BatchImageBalanceHoldCommand, capture bool) (reserved, used decimal.Decimal, err error) {
	var state string
	err = tx.QueryRowContext(ctx, `SELECT reserved_bonus,state FROM batch_image_bonus_funding WHERE batch_id=$1 AND user_id=$2 AND api_key_id=$3`, cmd.BatchID, cmd.UserID, cmd.APIKeyID).Scan(&reserved, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return decimal.Zero, decimal.Zero, nil
	}
	if err != nil {
		return
	}
	if state != "held" {
		return reserved, decimal.Zero, errors.New("batch image funding was already finalized")
	}
	if _, err = bonusbalance.LockUser(ctx, tx, cmd.UserID); err != nil {
		return
	}
	state = "released"
	if capture {
		state = "captured"
		used = decimal.Min(reserved, usageBillingAmount(cmd.ActualAmount))
	}
	// Recheck state after taking the user lock so cross-operation retries cannot
	// both capture and release the same reservation.
	var marker string
	err = tx.QueryRowContext(ctx, `UPDATE batch_image_bonus_funding SET state=$2,bonus_cost=$3 WHERE batch_id=$1 AND state='held' RETURNING state`, cmd.BatchID, state, used).Scan(&marker)
	if err != nil {
		return
	}
	var now time.Time
	if err = tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return
	}
	if _, _, err = bonusbalance.ExpireLocked(ctx, tx, cmd.UserID, now); err != nil {
		return
	}
	type allocation struct {
		id           int64
		amount       decimal.Decimal
		revokeUnused bool
	}
	var entries []allocation
	rows, queryErr := tx.QueryContext(ctx, `SELECT b.id,a.amount,a.revoke_unused FROM batch_image_bonus_allocations a JOIN bonus_balance_buckets b ON b.id=a.bucket_id WHERE a.batch_id=$1 ORDER BY b.expires_at,b.id`, cmd.BatchID)
	if queryErr != nil {
		return reserved, used, queryErr
	}
	for rows.Next() {
		var a allocation
		if err = rows.Scan(&a.id, &a.amount, &a.revokeUnused); err != nil {
			_ = rows.Close()
			return
		}
		entries = append(entries, a)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return
	}
	left, allocated := used, decimal.Zero
	for _, a := range entries {
		allocated = allocated.Add(a.amount)
		part := decimal.Min(left, a.amount)
		unused := a.amount.Sub(part)
		left = left.Sub(part)
		_, err = tx.ExecContext(ctx, `WITH changed AS (
  UPDATE bonus_balance_buckets SET reserved_amount=reserved_amount-$2, consumed_amount=consumed_amount+$3,
    remaining_amount=remaining_amount+CASE WHEN status='active' AND NOT $7::boolean THEN $4::numeric ELSE 0 END,
    expired_amount=expired_amount+CASE WHEN status='expired' AND NOT $7 THEN $4 ELSE 0 END,
    revoked_amount=revoked_amount+CASE WHEN status='revoked' OR $7 THEN $4 ELSE 0 END,
    status=CASE WHEN status='active' AND remaining_amount+CASE WHEN $7 THEN 0 ELSE $4 END=0 AND reserved_amount=$2 THEN 'consumed' ELSE status END,
    settled_at=CASE WHEN status='active' AND remaining_amount+CASE WHEN $7 THEN 0 ELSE $4 END=0 AND reserved_amount=$2 THEN $5 ELSE settled_at END,
    updated_at=$5 WHERE id=$1 RETURNING id,user_id,bucket_key,status,expires_at
)
INSERT INTO bonus_credit_ledger(user_id,bucket_id,bucket_key,event_type,source_type,source_ref,amount,expires_at,created_at)
SELECT user_id,id,bucket_key,CASE WHEN $7 THEN 'revoked' ELSE status END,'image_hold_release',$6,-$4,expires_at,$5 FROM changed
WHERE ($7 OR status IN ('expired','revoked')) AND $4>0`, a.id, a.amount, part, unused, now, cmd.BatchID, a.revokeUnused)
		if err != nil {
			return
		}
	}
	if !allocated.Equal(reserved) {
		return reserved, used, errors.New("batch image bonus funding allocations do not match the reservation")
	}
	_, err = tx.ExecContext(ctx, `UPDATE users SET bonus_balance=COALESCE((SELECT SUM(remaining_amount) FROM bonus_balance_buckets WHERE user_id=$1 AND status='active'),0),updated_at=NOW() WHERE id=$1`, cmd.UserID)
	return
}
