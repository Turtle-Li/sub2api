package repository

import (
	"context"
	"database/sql"
	"fmt"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

func (r *affiliateRepository) ListUserRebates(ctx context.Context, uid int64) ([]service.AffiliateUserRebateRecord, error) {
	rows, err := clientFromContext(ctx, r.client).QueryContext(ctx, `SELECT a.id,COALESCE(a.source_type,''),a.source_team_id,COALESCE(t.name,''),
 COALESCE(u.email,''),COALESCE(u.username,''),a.amount,a.cancelled_amount,GREATEST(a.amount-a.cancelled_amount,0),
 a.settlement_status,a.frozen_until,a.settled_at,a.created_at FROM user_affiliate_ledger a
 LEFT JOIN teams t ON t.id=a.source_team_id LEFT JOIN users u ON u.id=a.source_user_id
 WHERE a.user_id=$1 AND a.action='accrue' ORDER BY a.created_at DESC,a.id DESC LIMIT 100`, uid)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := make([]service.AffiliateUserRebateRecord, 0)
	for rows.Next() {
		var v service.AffiliateUserRebateRecord
		if err := rows.Scan(&v.ID, &v.SourceType, &v.SourceTeamID, &v.SourceTeamName, &v.InviteeEmail, &v.InviteeUsername, &v.Amount, &v.CancelledAmount, &v.EffectiveAmount, &v.SettlementStatus, &v.FrozenUntil, &v.SettledAt, &v.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

func affiliateScalar(ctx context.Context, q affiliateQueryExecer, out any, query string, args ...any) error {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return sql.ErrNoRows
	}
	return rows.Scan(out)
}

func (r *affiliateRepository) AccrueQuotaWithSource(ctx context.Context, a service.AffiliateAccrual) (amount float64, reason string, err error) {
	err = r.withTx(ctx, func(ctx context.Context, c *dbent.Client) error {
		var e error
		amount, reason, e = accrueAffiliateTx(ctx, c, a)
		return e
	})
	return
}

func accrueAffiliateTx(ctx context.Context, q affiliateQueryExecer, a service.AffiliateAccrual) (float64, string, error) {
	if a.Amount <= 0 {
		return 0, "zero_amount", nil
	}
	if a.InviterID == a.InviteeID || a.InviterID == a.InitiatorID {
		return 0, "self_invite", nil
	}
	if a.SourceTeamID != nil {
		var active bool
		if err := affiliateScalar(ctx, q, &active, `SELECT EXISTS(SELECT 1 FROM team_members WHERE team_id=$1 AND user_id=$2 AND status='active')`, *a.SourceTeamID, a.InviterID); err != nil {
			return 0, "", err
		}
		if active {
			return 0, "same_team_member", nil
		}
	}
	// Lock the wallet before its affiliate totals. Serialize cap checks across all channels.
	var id int64
	if err := affiliateScalar(ctx, q, &id, "SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", a.InviterID); err != nil {
		if err == sql.ErrNoRows {
			return 0, "inactive_inviter", nil
		}
		return 0, "", err
	}
	if err := affiliateScalar(ctx, q, &id, "SELECT user_id FROM user_affiliates WHERE user_id=$1 FOR UPDATE", a.InviterID); err != nil {
		return 0, "", err
	}
	amount := decimal.NewFromFloat(a.Amount).Round(8)
	if a.PerInviteeCap > 0 {
		var used decimal.Decimal
		if err := affiliateScalar(ctx, q, &used, `SELECT COALESCE(SUM(GREATEST(amount-cancelled_amount,0)),0) FROM user_affiliate_ledger WHERE user_id=$1 AND source_user_id=$2 AND action='accrue'`, a.InviterID, a.InviteeID); err != nil {
			return 0, "", err
		}
		amount = decimal.Min(amount, decimal.NewFromFloat(a.PerInviteeCap).Sub(used).Round(8))
	}
	if !amount.IsPositive() {
		return 0, "cap_reached", nil
	}
	_, err := q.ExecContext(ctx, `UPDATE user_affiliates SET aff_history_quota=aff_history_quota+$1,
 aff_frozen_quota=aff_frozen_quota+CASE WHEN $3::integer>0 THEN $1::numeric ELSE 0 END,updated_at=NOW() WHERE user_id=$2`, amount, a.InviterID, a.FreezeHours)
	if err != nil {
		return 0, "", err
	}
	_, err = q.ExecContext(ctx, `INSERT INTO user_affiliate_ledger(user_id,action,amount,source_user_id,source_order_id,source_team_id,source_type,settlement_status,frozen_until,settled_at)
 VALUES($1,'accrue',$2,$3,$4,$5,NULLIF($6,''),CASE WHEN $7::integer>0 THEN 'frozen' ELSE 'settled' END,
 CASE WHEN $7>0 THEN NOW()+make_interval(hours => $7) END, CASE WHEN $7<=0 THEN NOW() END)`, a.InviterID, amount, a.InviteeID, a.SourceOrderID, a.SourceTeamID, a.SourceType, a.FreezeHours)
	if err != nil {
		return 0, "", err
	}
	if a.FreezeHours <= 0 {
		if err := autoCreditAffiliate(ctx, q, affiliateEntry{User: a.InviterID, SourceUser: &a.InviteeID, Order: a.SourceOrderID, Team: a.SourceTeamID, Source: a.SourceType}, amount); err != nil {
			return 0, "", err
		}
	}
	return amount.InexactFloat64(), "", nil
}

type affiliateEntry struct {
	ID, User                int64
	SourceUser, Order, Team *int64
	Source, OrderStatus     string
	Amount, Cancelled       decimal.Decimal
}

func autoCreditAffiliate(ctx context.Context, q affiliateQueryExecer, e affiliateEntry, amount decimal.Decimal) error {
	if _, err := q.ExecContext(ctx, "SELECT set_config('sub2api.wallet_event_kind', 'affiliate_auto_credit', true)"); err != nil {
		return err
	}
	res, err := q.ExecContext(ctx, `UPDATE users SET balance=balance+$1,updated_at=NOW() WHERE id=$2 AND deleted_at IS NULL`, amount, e.User)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("affiliate wallet update affected %d: %v", n, err)
	}
	if _, err = q.ExecContext(ctx, "SELECT set_config('sub2api.wallet_event_kind', '', true)"); err != nil {
		return err
	}
	res, err = q.ExecContext(ctx, `INSERT INTO user_affiliate_ledger(user_id,action,amount,source_user_id,source_order_id,source_team_id,source_type,settlement_status,settled_at,balance_after,aff_quota_after,aff_frozen_quota_after,aff_history_quota_after)
 SELECT u.id,'auto_credit',$1,$3,$4,$5,NULLIF($6,''),'settled',NOW(),u.balance,a.aff_quota,a.aff_frozen_quota,a.aff_history_quota
 FROM users u JOIN user_affiliates a ON a.user_id=u.id WHERE u.id=$2`, amount, e.User, e.SourceUser, e.Order, e.Team, e.Source)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("affiliate snapshot affected %d: %v", n, err)
	}
	return nil
}
