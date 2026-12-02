// Package bonusbalance owns the transaction and lock protocol shared by rewards
// and metered billing. Callers must hold the user's row before locking buckets.
package bonusbalance

import (
	"context"
	"database/sql"
	"time"

	"github.com/shopspring/decimal"
)

type Bucket struct {
	ID        int64           `json:"id"`
	Key       string          `json:"bucket_key"`
	Granted   decimal.Decimal `json:"-"`
	Consumed  decimal.Decimal `json:"-"`
	Remaining decimal.Decimal `json:"-"`
	Reserved  decimal.Decimal `json:"-"`
	Expires   time.Time       `json:"expires_at"`
}

type Queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func LockUser(ctx context.Context, tx *sql.Tx, userID int64) (main decimal.Decimal, err error) {
	err = tx.QueryRowContext(ctx, `SELECT balance FROM users WHERE id=$1 AND deleted_at IS NULL FOR NO KEY UPDATE`, userID).Scan(&main)
	return
}

func list(ctx context.Context, q Queryer, uid int64, lock bool) ([]Bucket, error) {
	query := `SELECT id,bucket_key,granted_amount,consumed_amount,remaining_amount,expires_at,reserved_amount FROM bonus_balance_buckets WHERE user_id=$1 AND status='active'`
	if !lock {
		query += ` AND expires_at > NOW() AND remaining_amount > 0`
	}
	query += ` ORDER BY expires_at,id`
	if lock {
		query += ` FOR UPDATE`
	}
	rows, err := q.QueryContext(ctx, query, uid)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	buckets := make([]Bucket, 0)
	for rows.Next() {
		var b Bucket
		if err := rows.Scan(&b.ID, &b.Key, &b.Granted, &b.Consumed, &b.Remaining, &b.Expires, &b.Reserved); err != nil {
			return nil, err
		}
		buckets = append(buckets, b)
	}
	return buckets, rows.Err()
}

func Active(ctx context.Context, q Queryer, uid int64) ([]Bucket, error) {
	return list(ctx, q, uid, false)
}

func Sum(buckets []Bucket) decimal.Decimal {
	total := decimal.Zero
	for _, b := range buckets {
		total = total.Add(b.Remaining)
	}
	return total
}

func settle(ctx context.Context, tx *sql.Tx, uid int64, b Bucket, event, source, ref, notes string, amount decimal.Decimal, actor any, at time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO bonus_credit_ledger(user_id,bucket_id,bucket_key,event_type,source_type,source_ref,amount,expires_at,notes,operator_id,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, uid, b.ID, b.Key, event, source, ref, amount, b.Expires, notes, actor, at)
	return err
}

// ExpireLocked returns live, already locked buckets in debit order. It does not
// update the user row; the caller must synchronize the total before committing.
func ExpireLocked(ctx context.Context, tx *sql.Tx, uid int64, now time.Time) ([]Bucket, bool, error) {
	buckets, err := list(ctx, tx, uid, true)
	if err != nil {
		return nil, false, err
	}
	live := buckets[:0]
	changed := false
	for _, b := range buckets {
		if b.Expires.After(now) {
			live = append(live, b)
			continue
		}
		if _, err = tx.ExecContext(ctx, `UPDATE bonus_balance_buckets SET status='expired',expired_amount=expired_amount+remaining_amount,remaining_amount=0,settled_at=$2,updated_at=$2 WHERE id=$1`, b.ID, now); err != nil {
			return nil, false, err
		}
		if b.Remaining.IsPositive() {
			if err = settle(ctx, tx, uid, b, "expired", "system_expire", b.Key, "", b.Remaining.Neg(), nil, now); err != nil {
				return nil, false, err
			}
		}
		changed = true
	}
	return live, changed, nil
}

func SyncLocked(ctx context.Context, tx *sql.Tx, uid int64, total decimal.Decimal) error {
	_, err := tx.ExecContext(ctx, `UPDATE users SET bonus_balance=$2,updated_at=NOW() WHERE id=$1`, uid, total)
	return err
}

// A new grant can reopen a spent or revoked bucket before its original expiry.
// The earlier revocation stays in its accumulator and audit trail.
func GrantLocked(ctx context.Context, tx *sql.Tx, uid int64, key string, expiry, now time.Time, amount decimal.Decimal, source, ref, notes string, actor any) (Bucket, error) {
	b := Bucket{Key: key}
	err := tx.QueryRowContext(ctx, `INSERT INTO bonus_balance_buckets AS b(user_id,bucket_key,expires_at,granted_amount,remaining_amount) VALUES($1,$2,$3,$4,$4)
 ON CONFLICT(user_id,bucket_key) DO UPDATE SET granted_amount=b.granted_amount+$4,remaining_amount=b.remaining_amount+$4,status='active',settled_at=NULL,updated_at=NOW()
 WHERE b.status IN ('active','consumed','revoked') AND b.expires_at>$5 RETURNING id,expires_at`, uid, key, expiry, amount, now).Scan(&b.ID, &b.Expires)
	if err != nil {
		return b, err
	}
	return b, settle(ctx, tx, uid, b, "grant", source, ref, notes, amount, actor, now)
}

func RevokeLocked(ctx context.Context, tx *sql.Tx, uid int64, b Bucket, now time.Time, reason string, actor int64) error {
	if _, err := tx.ExecContext(ctx, `UPDATE bonus_balance_buckets SET status='revoked',revoked_amount=revoked_amount+remaining_amount,remaining_amount=0,settled_at=$2,updated_at=$2 WHERE id=$1`, b.ID, now); err != nil {
		return err
	}
	if b.Reserved.IsPositive() {
		if _, err := tx.ExecContext(ctx, `UPDATE batch_image_bonus_allocations a SET revoke_unused=TRUE FROM batch_image_bonus_funding f
WHERE a.batch_id=f.batch_id AND a.bucket_id=$1 AND f.state='held'`, b.ID); err != nil {
			return err
		}
	}
	return settle(ctx, tx, uid, b, "revoked", "admin_revoke", b.Key, reason, b.Remaining.Neg(), actor, now)
}

// Deduct leaves the common no-bonus case as one UPDATE without consulting the
// bucket table. PostgreSQL rechecks the guard under the row lock if a grant won.
func Deduct(ctx context.Context, tx *sql.Tx, uid int64, cost decimal.Decimal, disallow bool) (after decimal.Decimal, sufficient, bonusChanged bool, bonusDeducted decimal.Decimal, err error) {
	query := `UPDATE users SET balance=balance-$2,updated_at=NOW() WHERE id=$1 AND deleted_at IS NULL`
	if !disallow {
		query += ` AND bonus_balance=0`
	}
	err = tx.QueryRowContext(ctx, query+` RETURNING balance`, uid, cost).Scan(&after)
	if err == nil {
		return after, !after.IsNegative(), false, decimal.Zero, nil
	}
	if err != sql.ErrNoRows || disallow {
		return
	}
	var main, stored decimal.Decimal
	err = tx.QueryRowContext(ctx, `SELECT balance,bonus_balance FROM users WHERE id=$1 AND deleted_at IS NULL FOR NO KEY UPDATE`, uid).Scan(&main, &stored)
	if err != nil {
		return
	}
	if stored.IsZero() {
		err = tx.QueryRowContext(ctx, query+` RETURNING balance`, uid, cost).Scan(&after)
		return after, !after.IsNegative(), false, decimal.Zero, err
	}
	var now time.Time
	if err = tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return
	}
	live, expired, lockErr := ExpireLocked(ctx, tx, uid, now)
	if lockErr != nil {
		err = lockErr
		return
	}
	before := Sum(live)
	sufficient = main.Add(before).GreaterThanOrEqual(cost)
	left := cost
	for _, b := range live {
		if !left.IsPositive() {
			break
		}
		used := decimal.Min(left, b.Remaining)
		if !used.IsPositive() {
			continue
		}
		_, err = tx.ExecContext(ctx, `UPDATE bonus_balance_buckets SET remaining_amount=remaining_amount-$2,consumed_amount=consumed_amount+$2,
   status=CASE WHEN remaining_amount=$2 AND reserved_amount=0 THEN 'consumed' ELSE 'active' END,
   settled_at=CASE WHEN remaining_amount=$2 AND reserved_amount=0 THEN $3::timestamptz ELSE NULL END,updated_at=$3 WHERE id=$1`, b.ID, used, now)
		if err != nil {
			return
		}
		left = left.Sub(used)
	}
	bonusDeducted = cost.Sub(left)
	remaining := before.Sub(bonusDeducted)
	// Avoid firing the permanent-wallet balance trigger on a bonus-only debit.
	if left.IsZero() {
		err = SyncLocked(ctx, tx, uid, remaining)
		after = main.Add(remaining)
	} else {
		err = tx.QueryRowContext(ctx, `UPDATE users SET balance=balance-$2,bonus_balance=$3,updated_at=NOW() WHERE id=$1 RETURNING balance+bonus_balance`, uid, left, remaining).Scan(&after)
	}
	return after, sufficient, expired || !stored.Equal(before), bonusDeducted, err
}
