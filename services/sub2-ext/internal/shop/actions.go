package shop

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/shopaction"
	"github.com/jackc/pgx/v5"
)

func (s *ShopService) repairShopActionOutbox(ctx context.Context) error {
	ids, err := s.orderIDs(ctx, `SELECT f.order_id FROM shop_fulfillments f WHERE f.status='QUEUED' AND ((f.product_snapshot->'automatic_fulfillment')='true'::jsonb OR (jsonb_typeof(f.product_snapshot->'payment_actions')='array' AND f.product_snapshot->'payment_actions'<>'[]'::jsonb)) AND NOT EXISTS (SELECT FROM shop_order_actions a WHERE a.order_id=f.order_id) ORDER BY f.id LIMIT 16`)
	if err != nil {
		return err
	}
	var first error
	for _, id := range ids {
		o, err := s.liveState(ctx, id)
		if err == nil {
			_, err = transact(ctx, s, func(tx pgx.Tx) (bool, error) {
				f, err := lockShopFulfillment(ctx, tx, id)
				if err != nil {
					return false, err
				}
				if !shopPaidActionAllowed(&o.ShopOrder) || f.Status != ShopQueued {
					return false, nil
				}
				return true, enqueueShopOrderActionTx(ctx, tx, &o.ShopOrder, f)
			})
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}
func (s *ShopService) orderIDs(ctx context.Context, sql string, args ...any) ([]int64, error) {
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}
func (s *ShopService) RecoverShopActions(ctx context.Context) error {
	var first error
	if s.actionsCfg.Enabled {
		repairCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		first = s.repairShopActionOutbox(repairCtx)
		cancel()
	}
	ids, err := s.orderIDs(ctx, `SELECT a.order_id FROM shop_order_actions a LEFT JOIN ext_shop_payment_mirror m USING(order_id) WHERE a.next_attempt_at<=now() AND (a.lease_until IS NULL OR a.lease_until<=now()) AND (a.status='COMPENSATING' OR a.status IN ('RUNNING','PENDING') AND ($1 OR m.pending_completion IS NOT NULL)) ORDER BY a.next_attempt_at,a.id LIMIT 3`, s.actionsCfg.Enabled)
	if err != nil {
		return err
	}
	for _, id := range ids {
		c, err := s.claimShopAction(ctx, id, time.Now())
		if err == nil && c != nil {
			err = s.executeShopAction(ctx, c)
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}
func (s *ShopService) claimShopAction(ctx context.Context, id int64, now time.Time) (*shopOrderActionClaim, error) {
	stateCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	o, err := s.liveState(stateCtx, id)
	cancel()
	if err != nil {
		// Pre-claim failures must rotate behind other due orders without
		// consuming a delivery attempt or mutating an active lease.
		_, retryErr := s.db.Exec(ctx, `UPDATE shop_order_actions SET
 next_attempt_at=now()+CASE WHEN error_kind='LIVE_STATE_UNAVAILABLE'
 THEN LEAST(interval '15 minutes', GREATEST(interval '30 seconds', (next_attempt_at-updated_at)*2))
 ELSE interval '30 seconds' END,
 error_kind='LIVE_STATE_UNAVAILABLE',updated_at=now()
 WHERE order_id=$1 AND status IN ('PENDING','RUNNING','COMPENSATING')
 AND next_attempt_at<=$2 AND (lease_until IS NULL OR lease_until<=$2)`, id, now)
		return nil, errors.Join(err, retryErr)
	}
	return transact(ctx, s, func(tx pgx.Tx) (*shopOrderActionClaim, error) {
		f, err := lockShopFulfillment(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		row, err := getAction(ctx, tx, id, true)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if (row.Status != shopaction.Pending && row.Status != shopaction.Running && row.Status != shopaction.Compensating) || row.NextAttemptAt.After(now) || (row.LeaseUntil != nil && row.LeaseUntil.After(now)) {
			return nil, nil
		}
		snapshot, decErr := decodeShopAction(row)
		if decErr != nil || f.UserID != o.UserID || snapshot.DaypassBuyer != nil && snapshot.DaypassBuyer.UserID != o.UserID {
			_, err = tx.Exec(ctx, `UPDATE shop_order_actions SET status='REVIEW_REQUIRED',error_kind='SNAPSHOT_INVALID',lease_until=NULL,updated_at=now() WHERE order_id=$1`, id)
			return nil, err
		}
		pending, err := getPending(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		state, reason := shopaction.Running, row.CompensationReason
		switch {
		case pending != nil:
			// Admission uses live state, but an unconfirmed write must try its receipt first.
			if !pending.Auto || row.Status != shopaction.Running {
				return nil, shopConflict()
			}
		case o.Status == "COMPLETED" && reason != "ADMIN_REVOKE":
			// A missing receipt or an old automatic compensation decision
			// cannot override Core's durable completed state.
			return nil, reviewCompletion(ctx, tx, f, true)
		case row.Status == shopaction.Compensating || reason != "":
			state = shopaction.Compensating
		case f.Status == ShopCompleted || f.Status == ShopClosed:
			_, err = tx.Exec(ctx, `UPDATE shop_order_actions SET status='CANCELLED',error_kind='FULFILLMENT_CLOSED',lease_until=NULL,updated_at=now() WHERE order_id=$1`, id)
			return nil, err
		case !shopPaidActionAllowed(&o.ShopOrder) || o.FinancialReviewHeld || !o.PaidAt.Equal(snapshot.Request.Order.PaidAt):
			state, reason = shopaction.Compensating, "FINANCIAL_FENCE"
		case !now.Before(row.DeadlineAt):
			state, reason = shopaction.Compensating, "DELIVERY_EXPIRED"
		}
		if state == shopaction.Compensating && snapshot.Binding.Adapter != shopaction.Native {
			end := shopaction.Review
			if row.Attempts == 0 {
				end = shopaction.Cancelled
			}
			if _, err = tx.Exec(ctx, `UPDATE shop_order_actions SET status=$2,error_kind=$3,compensation_reason=$3,lease_until=NULL,updated_at=now() WHERE order_id=$1`, id, end, reason); err != nil {
				return nil, err
			}
			_, err = tx.Exec(ctx, `UPDATE shop_fulfillments SET status='CLOSED',status_note='自动交付已停止，请联系客服核对售后。',revision=revision+1,updated_at=now() WHERE order_id=$1`, id)
			return nil, err
		}
		if _, err = tx.Exec(ctx, `UPDATE shop_order_actions SET status=$2,compensation_reason=$3,claim_revision=claim_revision+1,attempts=attempts+1,lease_until=$4,updated_at=now() WHERE order_id=$1`, id, state, reason, now.Add(shopActionLease)); err != nil {
			return nil, err
		}
		row, err = getAction(ctx, tx, id, false)
		if err != nil {
			return nil, err
		}
		if f.Status == ShopQueued {
			if _, err = tx.Exec(ctx, `UPDATE shop_fulfillments SET status='PROCESSING',revision=revision+1,updated_at=now() WHERE order_id=$1`, id); err != nil {
				return nil, err
			}
		}
		return &shopOrderActionClaim{row, snapshot, pending}, nil
	})
}
func (s *ShopService) renewShopAction(ctx context.Context, c *shopOrderActionClaim) error {
	tag, err := s.db.Exec(ctx, `UPDATE shop_order_actions SET lease_until=now()+interval '90 seconds',updated_at=now() WHERE order_id=$1 AND claim_revision=$2 AND status IN ('RUNNING','COMPENSATING') AND lease_until>now()`, c.row.OrderID, c.row.ClaimRevision)
	if err == nil && tag.RowsAffected() != 1 {
		return errShopActionLeaseLost
	}
	return err
}
func (s *ShopService) actionHeartbeat(parent context.Context, c *shopOrderActionClaim) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if s.renewShopAction(ctx, c) != nil {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, func() { cancel(); <-done }
}
func (s *ShopService) executeShopAction(ctx context.Context, c *shopOrderActionClaim) error {
	if err := s.renewShopAction(ctx, c); err != nil {
		return err
	}
	ctx, stop := s.actionHeartbeat(ctx, c)
	defer stop()
	if c.pending != nil {
		if err := s.sendCompletion(ctx, c.row.OrderID, c.pending, c); !errors.Is(err, errShopActionCompensate) {
			return err
		}
	}
	adapter, err := s.actionAdapterFor(c.snapshot.Binding, c.row.CompensationReason != "", c.snapshot.DaypassBuyer)
	if err != nil {
		return s.failShopAction(ctx, c, err)
	}
	if c.row.Status == shopaction.Compensating {
		return s.executeShopCompensation(ctx, c, adapter)
	}
	result, err := adapter.Execute(ctx, c.snapshot.Request)
	if err != nil {
		return s.failShopAction(ctx, c, err)
	}
	if !shopaction.ValidResult(c.snapshot.Request, result) {
		return s.failShopAction(ctx, c, &shopaction.Failure{Kind: "RESULT_INVALID"})
	}
	err = s.completeShopAction(ctx, c, &result)
	if errors.Is(err, errShopActionCompensate) {
		return s.executeShopCompensation(ctx, c, adapter)
	}
	return err
}
func (s *ShopService) failShopAction(ctx context.Context, c *shopOrderActionClaim, cause error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	failure := shopaction.Classify(cause)
	status := shopaction.Review
	if failure.Retryable && c.row.Attempts < 16 && (c.row.CompensationReason != "" || time.Now().Before(c.row.DeadlineAt)) {
		status = shopaction.Pending
		if c.row.CompensationReason != "" {
			status = shopaction.Compensating
		}
	}
	delay := min(20*time.Second*time.Duration(1<<min(c.row.Attempts, 7)), time.Hour)
	delay += time.Duration(rand.Int64N(int64(delay/4) + 1))
	delay = max(delay, failure.RetryAfter)
	_, err := transact(ctx, s, func(tx pgx.Tx) (bool, error) {
		f, err := lockShopFulfillment(ctx, tx, c.row.OrderID)
		if err != nil {
			return false, err
		}
		row, err := getAction(ctx, tx, c.row.OrderID, true)
		if err != nil {
			return false, err
		}
		if !ownedShopAction(row, c) {
			return false, errShopActionLeaseLost
		}
		if _, err = tx.Exec(ctx, `UPDATE shop_order_actions SET status=$2,error_kind=$3,next_attempt_at=$4,lease_until=NULL,updated_at=now() WHERE order_id=$1`, f.OrderID, status, failure.Kind, time.Now().Add(delay)); err != nil {
			return false, err
		}
		if status == shopaction.Review {
			note := "自动交付需要客服复核，请勿重复购买。"
			if failure.Kind == "DAYPASS_CARD_UNAVAILABLE" {
				note = "所选卡片暂时无法续费，订单已转客服复核。请勿重复购买。"
			}
			if _, err = tx.Exec(ctx, `UPDATE shop_fulfillments SET status_note=$2,revision=revision+1,updated_at=now() WHERE order_id=$1`, f.OrderID, note); err != nil {
				return false, err
			}
			f.Revision++
			return true, queueShopNotification(ctx, tx, f, "action_review", "feishu")
		}
		return true, nil
	})
	if err != nil {
		return err
	}
	return cause
}
func (s *ShopService) executeShopCompensation(ctx context.Context, c *shopOrderActionClaim, adapter shopaction.Adapter) error {
	revoker, ok := adapter.(shopaction.Revoker)
	if !ok {
		return s.failShopAction(ctx, c, &shopaction.Failure{Kind: "REMOTE_STATE_UNKNOWN"})
	}
	if err := revoker.Revoke(ctx, c.snapshot.Request); err != nil {
		return s.failShopAction(ctx, c, err)
	}
	return s.finishShopRevocation(ctx, c)
}
func (s *ShopService) finishShopRevocation(ctx context.Context, c *shopOrderActionClaim) error {
	_, err := transact(ctx, s, func(tx pgx.Tx) (bool, error) {
		id := c.row.OrderID
		if _, err := lockShopFulfillment(ctx, tx, id); err != nil {
			return false, err
		}
		row, err := getAction(ctx, tx, id, true)
		if err != nil {
			return false, err
		}
		if !ownedShopAction(row, c) || row.Status != shopaction.Compensating {
			return false, errShopActionLeaseLost
		}
		if err = s.audit(ctx, id, "SHOP_ACTION_REVOKED", "system:shop-actions", map[string]any{"action_id": row.ActionKey}); err != nil {
			return false, err
		}
		if _, err = tx.Exec(ctx, `UPDATE shop_order_actions SET status='REVOKED',completed_at=now(),lease_until=NULL,error_kind='',updated_at=now() WHERE order_id=$1`, id); err != nil {
			return false, err
		}
		_, err = tx.Exec(ctx, `UPDATE shop_fulfillments SET status='CLOSED',status_note='此订单的授权已撤销，请联系客服核对售后。',revision=revision+1,updated_at=now() WHERE order_id=$1`, id)
		return true, err
	})
	return err
}
