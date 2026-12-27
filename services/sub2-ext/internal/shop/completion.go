package shop

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/shopaction"
	"github.com/jackc/pgx/v5"
)

type pendingCompletion struct {
	Revision      int                       `json:"revision"`
	InputRevision int                       `json:"input_revision"`
	AdminID       int64                     `json:"admin_id,omitempty"`
	Auto          bool                      `json:"auto"`
	Review        bool                      `json:"review,omitempty"`
	Ciphertext    string                    `json:"ciphertext,omitempty"`
	Note          string                    `json:"note,omitempty"`
	Receipt       string                    `json:"receipt,omitempty"`
	ResultKind    string                    `json:"result_kind,omitempty"`
	Request       coreclient.ShopCompletion `json:"request"`
}

func getPending(ctx context.Context, q querier, id int64) (*pendingCompletion, error) {
	var p *pendingCompletion
	err := q.QueryRow(ctx, `SELECT pending_completion FROM ext_shop_payment_mirror WHERE order_id=$1`, id).Scan(&p)
	return p, err
}
func setPending(ctx context.Context, tx pgx.Tx, id int64, p *pendingCompletion) error {
	tag, err := tx.Exec(ctx, `UPDATE ext_shop_payment_mirror SET pending_completion=$2 WHERE order_id=$1`, id, p)
	if err == nil && tag.RowsAffected() != 1 {
		return orderNotFound()
	}
	return err
}
func coreFenceConflict(err error) bool {
	var e *coreclient.HTTPError
	return errors.As(err, &e) && e.Status == 409 && (e.Code == "SHOP_FINANCIAL_REVIEW" || e.Code == "SHOP_PAYMENT_NOT_ACTIONABLE")
}

// A rolling upgrade can still reach Core versions that conflate an expired
// completion receipt with a payment rejection. Confirm that ambiguous 409
// against live Core state before allowing an irreversible revocation.
func (s *ShopService) completionReview(ctx context.Context, id int64, remote error) (bool, error) {
	var e *coreclient.HTTPError
	if !errors.As(remote, &e) || e.Status != 409 {
		return false, nil
	}
	switch e.Code {
	case "SHOP_ALREADY_COMPLETED_REVIEW":
		return true, nil
	case "SHOP_PAYMENT_NOT_ACTIONABLE":
		state, err := s.core.ShopState(ctx, id)
		return state.Status == "COMPLETED", err
	}
	return false, nil
}

func reviewCompletion(ctx context.Context, tx pgx.Tx, f *fulfillment, automatic bool) error {
	if automatic {
		if _, err := tx.Exec(ctx, `UPDATE shop_order_actions SET status='REVIEW_REQUIRED',error_kind='ALREADY_COMPLETED',lease_until=NULL,updated_at=now() WHERE order_id=$1`, f.OrderID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE shop_fulfillments SET status_note='订单已完成，交付回执待人工核对。',updated_at=now() WHERE order_id=$1`, f.OrderID); err != nil {
		return err
	}
	return queueShopNotification(ctx, tx, f, "action_review", "feishu")
}

// Persisted input plus Core's receipt makes retries safe even if either commit's ACK is lost.
// A fence is evidence only when the write endpoint returns one of its two explicit 409s.
func (s *ShopService) sendCompletion(ctx context.Context, id int64, p *pendingCompletion, c *shopOrderActionClaim) error {
	type result struct {
		remote     error
		compensate bool
	}
	out, err := transact(ctx, s, func(tx pgx.Tx) (result, error) {
		f, err := lockShopFulfillment(ctx, tx, id)
		if err != nil {
			return result{}, err
		}
		saved, err := getPending(ctx, tx, id)
		if err != nil {
			return result{}, err
		}
		if saved == nil {
			if f.Status == ShopCompleted {
				return result{}, nil
			}
			return result{}, shopConflict()
		}
		if saved.Request.Key != p.Request.Key || saved.Auto != (c != nil) || f.Revision != saved.Revision {
			return result{}, shopConflict()
		}
		if c != nil {
			row, err := getAction(ctx, tx, id, true)
			if err != nil {
				return result{}, err
			}
			if !ownedShopAction(row, c) || row.Status != shopaction.Running {
				return result{}, errShopActionLeaseLost
			}
		}
		if saved.Review {
			return result{}, financeHeld()
		}
		receipt, remote := s.core.ShopComplete(ctx, id, saved.Request)
		if remote != nil {
			review, err := s.completionReview(ctx, id, remote)
			if err != nil {
				return result{}, err
			}
			if review {
				// Preserve the encrypted delivery and original completion facts.
				saved.Review = true
				if err = setPending(ctx, tx, id, saved); err != nil {
					return result{}, err
				}
				if err = reviewCompletion(ctx, tx, f, c != nil); err != nil {
					return result{}, err
				}
				if c == nil {
					return result{remote: financeHeld()}, nil
				}
				return result{}, nil
			}
			if !coreFenceConflict(remote) {
				return result{}, remote
			}
			if err = setPending(ctx, tx, id, nil); err != nil {
				return result{}, err
			}
			if c == nil {
				return result{remote: remote}, nil
			}
			_, err = tx.Exec(ctx, `UPDATE shop_order_actions SET status='COMPENSATING',compensation_reason='FINANCIAL_FENCE',error_kind='FINANCIAL_FENCE',receipt_ref=$2,updated_at=now() WHERE order_id=$1`, id, saved.Receipt)
			return result{compensate: true}, err
		}
		var operator *int64
		if saved.AdminID != 0 {
			operator = &saved.AdminID
		}
		if _, err = tx.Exec(ctx, `UPDATE shop_fulfillments SET status='COMPLETED',delivery_ciphertext=NULLIF($2,''),completed_at=$3,status_note=$4,input_ciphertext=NULL,processed_by=$5,revision=revision+1,updated_at=now() WHERE order_id=$1`, id, saved.Ciphertext, receipt.CompletedAt, saved.Note, operator); err != nil {
			return result{}, err
		}
		if c != nil {
			if _, err = tx.Exec(ctx, `UPDATE shop_order_actions SET status='SUCCEEDED',result_kind=$2,receipt_ref=$3,completed_at=$4,error_kind='',lease_until=NULL,updated_at=now() WHERE order_id=$1`, id, saved.ResultKind, saved.Receipt, receipt.CompletedAt); err != nil {
				return result{}, err
			}
		}
		// Prevent intermediate PAID mirror from invalidating renewal evidence before the next sync.
		// Do not overwrite a newer terminal state already observed from Core.
		if _, err = tx.Exec(ctx, `UPDATE ext_shop_payment_mirror SET status='COMPLETED',completed_at=$2,synced_at=clock_timestamp() WHERE order_id=$1 AND status='PAID'`, id, receipt.CompletedAt); err != nil {
			return result{}, err
		}
		f.Revision++
		if err = queueShopNotification(ctx, tx, f, "complete", "email"); err != nil {
			return result{}, err
		}
		return result{}, setPending(ctx, tx, id, nil)
	})
	if err != nil {
		return err
	}
	if out.compensate {
		c.row.Status = shopaction.Compensating
		c.row.CompensationReason = "FINANCIAL_FENCE"
		return errShopActionCompensate
	}
	return out.remote
}
func (s *ShopService) completeShopAction(ctx context.Context, c *shopOrderActionClaim, result *shopaction.Result) error {
	id := c.row.OrderID
	var cipher string
	var err error
	if result.Delivery.Kind == "text" {
		cipher, err = s.encrypt(id, "delivery", 1, result.Delivery.Content)
		if err != nil {
			return err
		}
	}
	p, err := transact(ctx, s, func(tx pgx.Tx) (*pendingCompletion, error) {
		f, err := lockShopFulfillment(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		row, err := getAction(ctx, tx, id, true)
		if err != nil {
			return nil, err
		}
		if !ownedShopAction(row, c) || row.Status != shopaction.Running || f.Status != ShopProcessing {
			return nil, errShopActionLeaseLost
		}
		saved, err := getPending(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if saved != nil {
			return saved, nil
		}
		now := time.Now().UTC().Truncate(time.Microsecond)
		if !now.Before(row.DeadlineAt) {
			_, err = tx.Exec(ctx, `UPDATE shop_order_actions SET status='COMPENSATING',compensation_reason='DELIVERY_EXPIRED',error_kind='DELIVERY_EXPIRED',receipt_ref=$2,updated_at=now() WHERE order_id=$1`, id, result.ReceiptID)
			return nil, err
		}
		paid := c.snapshot.Request.Order.PaidAt
		p := &pendingCompletion{Revision: f.Revision, Auto: true, Ciphertext: cipher, Receipt: result.ReceiptID, ResultKind: result.Delivery.Kind, Request: coreclient.ShopCompletion{Key: fmt.Sprintf("shop:complete:auto:%d:%s", id, row.ActionKey), ExpectedPaidAt: paid, CompletedAt: maxTime(now, paid), Event: "SHOP_ACTION_COMPLETE", Actor: "system:shop-actions", Detail: map[string]any{"action_id": row.ActionKey, "receipt_ref": result.ReceiptID}}}
		return p, setPending(ctx, tx, id, p)
	})
	if err != nil {
		return err
	}
	if p == nil {
		c.row.Status = shopaction.Compensating
		c.row.CompensationReason = "DELIVERY_EXPIRED"
		return errShopActionCompensate
	}
	return s.sendCompletion(ctx, id, p, c)
}
func (s *ShopService) recoverManualCompletions(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 32*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT order_id,pending_completion FROM ext_shop_payment_mirror WHERE pending_completion IS NOT NULL AND pending_completion->>'auto'='false' AND pending_completion->>'review' IS DISTINCT FROM 'true' ORDER BY synced_at,order_id LIMIT 4`)
	if err != nil {
		return err
	}
	type item struct {
		id      int64
		pending pendingCompletion
	}
	var batch []item
	for rows.Next() {
		var x item
		if err = rows.Scan(&x.id, &x.pending); err != nil {
			rows.Close()
			return err
		}
		batch = append(batch, x)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	var first error
	for _, x := range batch {
		if ctx.Err() != nil {
			return errors.Join(first, ctx.Err())
		}
		if err = s.sendCompletion(ctx, x.id, &x.pending, nil); err != nil && first == nil {
			first = err
		}
	}
	return first
}
