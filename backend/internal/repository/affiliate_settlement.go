package repository

import (
	"context"
	"database/sql"
	"errors"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
	"sort"
)

const affiliateEntryFields = `a.id,a.user_id,a.source_user_id,a.source_order_id,a.source_team_id,COALESCE(a.source_type,''),a.amount,a.cancelled_amount`

// Lock the payment order before the accrual, as in refund finalization. A locked or
// missing source order must never be treated as an orderless rebate.
const dueAffiliateSQL = `SELECT ` + affiliateEntryFields + `,COALESCE(po.status,'')
 FROM user_affiliate_ledger a
 JOIN users u ON u.id=a.user_id AND u.deleted_at IS NULL
 LEFT JOIN LATERAL (
   SELECT p.status FROM payment_orders p WHERE p.id=a.source_order_id
     AND p.status NOT IN ('REFUND_REQUESTED','REFUND_PENDING','REFUNDING')
     AND p.status IN ('COMPLETED','PARTIALLY_REFUNDED','REFUNDED','REFUND_FAILED')
   FOR UPDATE OF p SKIP LOCKED
 ) po ON true
 WHERE a.action='accrue' AND a.settlement_status='frozen'
 AND a.frozen_until IS NOT NULL AND a.frozen_until<=NOW()
 AND ($1::bigint=0 OR a.user_id=$1)
 AND (a.source_order_id IS NULL OR po.status IS NOT NULL)
 ORDER BY a.frozen_until,a.user_id,a.id LIMIT $2 FOR UPDATE OF a SKIP LOCKED`

func loadAffiliateEntries(ctx context.Context, q affiliateQueryExecer, query string, args ...any) ([]affiliateEntry, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var entries []affiliateEntry
	for rows.Next() {
		var e affiliateEntry
		if err := rows.Scan(&e.ID, &e.User, &e.SourceUser, &e.Order, &e.Team, &e.Source, &e.Amount, &e.Cancelled, &e.OrderStatus); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func (r *affiliateRepository) SettleFrozenQuotas(ctx context.Context, uid int64, limit int) (int, []int64, error) {
	var count int
	var changed []int64
	err := r.withTx(ctx, func(ctx context.Context, c *dbent.Client) error {
		entries, err := loadAffiliateEntries(ctx, c, dueAffiliateSQL, uid, limit)
		if err != nil {
			return err
		}
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].User < entries[j].User })
		var locked int64
		for _, e := range entries {
			if e.User != locked {
				if err := affiliateScalar(ctx, c, &locked, "SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", e.User); err != nil {
					return err
				}
			}
			if e.OrderStatus == service.OrderStatusRefunded {
				if err := cancelAffiliateTx(ctx, c, e, e.Amount); err != nil {
					return err
				}
			} else {
				net := decimal.Max(e.Amount.Sub(e.Cancelled), decimal.Zero)
				if _, err := c.ExecContext(ctx, `UPDATE user_affiliate_ledger SET settlement_status='settled',settled_at=NOW(),frozen_until=NULL,updated_at=NOW() WHERE id=$1`, e.ID); err != nil {
					return err
				}
				if net.IsPositive() {
					if _, err := c.ExecContext(ctx, `UPDATE user_affiliates SET aff_frozen_quota=GREATEST(aff_frozen_quota-$1,0),updated_at=NOW() WHERE user_id=$2`, net, e.User); err != nil {
						return err
					}
					if err := autoCreditAffiliate(ctx, c, e, net); err != nil {
						return err
					}
					if len(changed) == 0 || changed[len(changed)-1] != e.User {
						changed = append(changed, e.User)
					}
				}
			}
			count++
		}
		if uid > 0 {
			var residual decimal.Decimal
			err := affiliateScalar(ctx, c, &residual, `SELECT a.aff_quota FROM users u JOIN user_affiliates a ON u.id=a.user_id
 WHERE u.id=$1 AND u.deleted_at IS NULL AND a.aff_quota>0 FOR UPDATE OF u,a`, uid)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			if _, err := c.ExecContext(ctx, "UPDATE user_affiliates SET aff_quota=0,updated_at=NOW() WHERE user_id=$1", uid); err != nil {
				return err
			}
			if err := autoCreditAffiliate(ctx, c, affiliateEntry{User: uid}, residual); err != nil {
				return err
			}
			if len(changed) == 0 {
				changed = append(changed, uid)
			}
		}
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	return count, changed, nil
}

func affiliateCancellationTarget(amount decimal.Decimal, total, paid float64, full bool) (decimal.Decimal, error) {
	if full {
		return amount, nil
	}
	if paid <= 0 || total < 0 {
		return decimal.Zero, errors.New("invalid affiliate refund basis")
	}
	return decimal.Min(amount, amount.Mul(decimal.NewFromFloat(total)).DivRound(decimal.NewFromFloat(paid), 8)), nil
}

func (r *affiliateRepository) ClawbackFrozenRebateForOrderTx(ctx context.Context, orderID int64, total, paid float64, full bool) error {
	tx := dbent.TxFromContext(ctx)
	if tx == nil {
		return errors.New("affiliate clawback requires refund transaction")
	}
	c := tx.Client()
	entries, err := loadAffiliateEntries(ctx, c, `SELECT `+affiliateEntryFields+`,'' FROM user_affiliate_ledger a
 WHERE a.source_order_id=$1 AND a.action='accrue' AND a.settlement_status='frozen' ORDER BY a.user_id,a.id FOR UPDATE`, orderID)
	if err != nil {
		return err
	}
	for _, e := range entries {
		target, err := affiliateCancellationTarget(e.Amount, total, paid, full)
		if err != nil {
			return err
		}
		if err := cancelAffiliateTx(ctx, c, e, target); err != nil {
			return err
		}
	}
	return nil
}

func cancelAffiliateTx(ctx context.Context, q affiliateQueryExecer, e affiliateEntry, target decimal.Decimal) error {
	delta := target.Sub(e.Cancelled)
	if !delta.IsPositive() {
		return nil
	}
	cancelled := e.Amount.Sub(target).LessThanOrEqual(decimal.New(1, -8))
	if _, err := q.ExecContext(ctx, `UPDATE user_affiliate_ledger SET cancelled_amount=cancelled_amount+$1,
 settlement_status=CASE WHEN $2 THEN 'cancelled' ELSE settlement_status END,
 frozen_until=CASE WHEN $2 THEN NULL ELSE frozen_until END,updated_at=NOW() WHERE id=$3`, delta, cancelled, e.ID); err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, `UPDATE user_affiliates SET aff_frozen_quota=GREATEST(aff_frozen_quota-$1,0),
 aff_history_quota=GREATEST(aff_history_quota-$1,0),updated_at=NOW() WHERE user_id=$2`, delta, e.User); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, `INSERT INTO user_affiliate_ledger(user_id,action,amount,source_user_id,source_order_id,source_team_id,source_type,settlement_status)
 VALUES($1,'clawback',$2,$3,$4,$5,NULLIF($6,''),'cancelled')`, e.User, delta, e.SourceUser, e.Order, e.Team, e.Source)
	return err
}
