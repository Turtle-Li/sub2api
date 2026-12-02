package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/bonusbalance"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *userRepository) GetActiveBonusBuckets(ctx context.Context, uid int64) ([]service.UserBonusBucket, error) {
	out := make([]service.UserBonusBucket, 0)
	if r.sql == nil {
		return out, nil
	}
	buckets, err := bonusbalance.Active(ctx, r.sql, uid)
	if err != nil {
		return nil, err
	}
	for _, b := range buckets {
		out = append(out, service.UserBonusBucket{ID: b.ID, BucketKey: b.Key, GrantedAmount: b.Granted.InexactFloat64(), RemainingAmount: b.Remaining.InexactFloat64(), ExpiresAt: b.Expires})
	}
	return out, nil
}

func (r *userRepository) GetMeteredBalance(ctx context.Context, uid int64) (float64, time.Time, error) {
	if r.sql == nil {
		u, err := r.GetByID(ctx, uid)
		if err != nil {
			return 0, time.Time{}, err
		}
		return u.Balance, time.Time{}, nil
	}
	rows, err := r.sql.QueryContext(ctx, `SELECT u.balance+COALESCE(b.total,0), b.expiry FROM users u LEFT JOIN LATERAL (
 SELECT SUM(remaining_amount) total,MIN(expires_at) expiry FROM bonus_balance_buckets
 WHERE user_id=u.id AND status='active' AND remaining_amount>0 AND expires_at>NOW() AND u.bonus_balance>0
 ) b ON TRUE WHERE u.id=$1 AND u.deleted_at IS NULL`, uid)
	if err != nil {
		return 0, time.Time{}, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err = rows.Err(); err != nil {
			return 0, time.Time{}, err
		}
		return 0, time.Time{}, service.ErrUserNotFound
	}
	var balance float64
	var expiry sql.NullTime
	err = rows.Scan(&balance, &expiry)
	return balance, expiry.Time, err
}

func (r *userRepository) DeductMeteredBalance(ctx context.Context, uid int64, amount float64, disallow bool) (float64, error) {
	db, ok := r.sql.(interface {
		BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
	})
	if !ok {
		return 0, errors.New("metered balance requires a database transaction")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	_, _, _, bonus, err := bonusbalance.Deduct(ctx, tx, uid, usageBillingAmount(amount), disallow)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, service.ErrUserNotFound
	}
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return bonus.InexactFloat64(), nil
}

// GetPermanentBalance is the funding snapshot for paid media sharing a gateway.
func (r *userRepository) GetPermanentBalance(ctx context.Context, uid int64) (float64, error) {
	if db, ok := r.sql.(interface {
		QueryRowContext(context.Context, string, ...any) *sql.Row
	}); ok {
		var balance float64
		err := db.QueryRowContext(ctx, `SELECT balance FROM users WHERE id=$1 AND deleted_at IS NULL`, uid).Scan(&balance)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, service.ErrUserNotFound
		}
		return balance, err
	}
	u, err := r.GetByID(ctx, uid)
	if err != nil {
		return 0, err
	}
	return u.Balance, nil
}
