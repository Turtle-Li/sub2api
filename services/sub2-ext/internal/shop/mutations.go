package shop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	infraerrors "github.com/Turtle-Li/sub2-ext/internal/shoperrors"
	"github.com/jackc/pgx/v5"
)

func (s *ShopService) audit(ctx context.Context, id int64, event, actor string, detail map[string]any) error {
	key := fmt.Sprintf("shop:audit:%d:%s:%s", id, event, actor)
	return publicCoreError(s.core.ShopAudit(ctx, id, coreclient.ShopAudit{Key: key, Event: event, Actor: actor, Detail: detail}))
}
func (s *ShopService) SubmitInput(ctx context.Context, orderID, userID int64, revision int, content string) (*ShopOrderDetail, error) {
	o, err := s.liveState(ctx, orderID)
	if err != nil {
		return nil, publicCoreError(err)
	}
	if o.UserID != userID {
		return nil, orderNotFound()
	}
	f, err := transact(ctx, s, func(tx pgx.Tx) (*fulfillment, error) {
		f, err := lockShopFulfillment(ctx, tx, orderID)
		if err != nil {
			return nil, err
		}
		if f.UserID != userID {
			return nil, orderNotFound()
		}
		if f.Revision != revision {
			return nil, shopConflict()
		}
		p, err := shopSnapshot(f)
		if err != nil {
			return nil, err
		}
		if !shopPaidActionAllowed(&o.ShopOrder) || p.FulfillmentMode != ShopSessionTopup || (f.Status != ShopWaitingInput && f.Status != ShopNeedsInput && f.Status != ShopQueued) {
			return nil, infraerrors.Conflict("SHOP_INPUT_NOT_ALLOWED", "当前订单不可修改资料")
		}
		if o.FinancialReviewHeld {
			return nil, financeHeld()
		}
		if err = checkNoCompletion(ctx, tx, orderID); err != nil {
			return nil, err
		}
		account, err := validateShopInput(content, p.InputFormat)
		if err != nil {
			return nil, err
		}
		cipher, err := s.encrypt(orderID, "input", f.InputRevision+1, content)
		if err != nil {
			return nil, err
		}
		f.InputRevision++
		f.Revision++
		f.Status = ShopQueued
		f.InputAccount = account
		f.InputCiphertext = cipher
		f.StatusNote = ""
		now := time.Now().UTC()
		f.InputSubmittedAt = &now
		_, err = tx.Exec(ctx, `UPDATE shop_fulfillments SET input_ciphertext=$2,input_account=$3,input_submitted_at=$4,status='QUEUED',status_note='',revision=$5,input_revision=$6,updated_at=now() WHERE order_id=$1`, orderID, cipher, account, now, f.Revision, f.InputRevision)
		if err != nil {
			return nil, err
		}
		if err = queueShopNotification(ctx, tx, f, "input_received", "feishu"); err != nil {
			return nil, err
		}
		return f, s.audit(ctx, orderID, fmt.Sprintf("SHOP_INPUT_SUBMITTED_%d", f.InputRevision), fmt.Sprintf("user:%d", userID), map[string]any{"input_revision": f.InputRevision})
	})
	if err != nil {
		return nil, err
	}
	d, err := s.orderDTO(ctx, &o.ShopOrder, f, false, true)
	if err == nil && d.Product.InputFormat == "session_json" {
		d.InputCheck, _ = inspectShopSession(content, *f.InputSubmittedAt)
	}
	return d, err
}
func (s *ShopService) RevealInput(ctx context.Context, orderID, adminID int64, revision int) (string, int, error) {
	o, err := s.liveState(ctx, orderID)
	if err != nil {
		return "", 0, publicCoreError(err)
	}
	type reveal struct {
		content  string
		revision int
	}
	out, err := transact(ctx, s, func(tx pgx.Tx) (reveal, error) {
		f, err := lockShopFulfillment(ctx, tx, orderID)
		if err != nil {
			return reveal{}, err
		}
		if f.Revision != revision {
			return reveal{}, shopConflict()
		}
		if !shopPaidActionAllowed(&o.ShopOrder) || (f.Status != ShopQueued && f.Status != ShopProcessing) || f.InputCiphertext == "" {
			return reveal{}, infraerrors.Conflict("SHOP_INPUT_UNAVAILABLE", "当前订单没有可读取的资料")
		}
		if o.FinancialReviewHeld {
			return reveal{}, financeHeld()
		}
		if err = checkNoCompletion(ctx, tx, orderID); err != nil {
			return reveal{}, err
		}
		content, err := s.decrypt(orderID, "input", f.InputRevision, f.InputCiphertext)
		if err != nil {
			return reveal{}, err
		}
		if err = s.audit(ctx, orderID, fmt.Sprintf("SHOP_INPUT_REVEALED_%d", f.InputRevision), fmt.Sprintf("admin:%d", adminID), map[string]any{"input_revision": f.InputRevision}); err != nil {
			return reveal{}, err
		}
		return reveal{content, f.InputRevision}, nil
	})
	return out.content, out.revision, err
}
func (s *ShopService) Action(ctx context.Context, id, adminID int64, in ShopActionInput) (*ShopOrderDetail, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if len(in.Note) > 2000 || len(in.DeliveryContent) > 32*1024 || !utf8.ValidString(in.Note+in.DeliveryContent) || strings.ContainsRune(in.Note+in.DeliveryContent, 0) {
		return nil, infraerrors.BadRequest("SHOP_ACTION_INVALID", "备注或交付内容过长或格式无效")
	}
	o, err := s.liveState(ctx, id)
	if err != nil {
		return nil, publicCoreError(err)
	}
	actor := fmt.Sprintf("admin:%d", adminID)
	in.Note = strings.TrimSpace(in.Note)
	stage, err := transact(ctx, s, func(tx pgx.Tx) (*pendingCompletion, error) {
		f, err := lockShopFulfillment(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if f.Revision != in.Revision {
			return nil, shopConflict()
		}
		existing, err := getPending(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if existing != nil {
			if in.Action != "complete" || existing.Auto || existing.Revision != in.Revision || existing.Request.Actor != actor || existing.Note != in.Note || existing.InputRevision != in.InputRevision {
				return nil, shopConflict()
			}
			if existing.Ciphertext != "" {
				content, err := s.decrypt(id, "delivery", 1, existing.Ciphertext)
				if err != nil {
					return nil, err
				}
				if content != in.DeliveryContent {
					return nil, shopConflict()
				}
			}
			return existing, nil
		}
		if !shopPaidActionAllowed(&o.ShopOrder) {
			return nil, infraerrors.Conflict("SHOP_PAYMENT_NOT_ACTIONABLE", "当前支付状态不允许交付")
		}
		if o.FinancialReviewHeld {
			return nil, financeHeld()
		}
		p, err := shopSnapshot(f)
		if err != nil {
			return nil, err
		}
		if shopAutomaticFulfillment(p) {
			return nil, infraerrors.Conflict("SHOP_AUTOMATIC_DELIVERY", "此商品由系统自动交付，请勿人工重复发货")
		}
		if f.Status != ShopQueued && f.Status != ShopProcessing {
			return nil, infraerrors.Conflict("SHOP_STATE_INVALID", "当前订单不允许此操作")
		}
		newRev := f.Revision + 1
		ev := fmt.Sprintf("SHOP_%s_%d", strings.ToUpper(in.Action), newRev)
		switch in.Action {
		case "start":
			if f.Status != ShopQueued {
				return nil, shopConflict()
			}
			if p.FulfillmentMode == ShopSessionTopup && f.InputCiphertext == "" {
				return nil, infraerrors.Conflict("SHOP_INPUT_REQUIRED", "用户尚未提交资料")
			}
			_, err = tx.Exec(ctx, `UPDATE shop_fulfillments SET status='PROCESSING',processed_by=$2,revision=$3,updated_at=now() WHERE order_id=$1`, id, adminID, newRev)
		case "request_input":
			if p.FulfillmentMode != ShopSessionTopup || in.Note == "" {
				return nil, infraerrors.BadRequest("SHOP_NOTE_REQUIRED", "请填写需要用户补充的内容")
			}
			f.InputRevision++
			f.Revision = newRev
			_, err = tx.Exec(ctx, `UPDATE shop_fulfillments SET status='NEEDS_INPUT',status_note=$2,input_ciphertext=NULL,input_account='',input_submitted_at=NULL,input_revision=$3,processed_by=$4,revision=$5,updated_at=now() WHERE order_id=$1`, id, in.Note, f.InputRevision, adminID, newRev)
			if err == nil {
				err = queueShopNotification(ctx, tx, f, "request_input", "email")
			}
		case "complete":
			var cipher string
			if p.FulfillmentMode == ShopSessionTopup {
				if f.InputCiphertext == "" || f.InputRevision != in.InputRevision {
					return nil, shopConflict()
				}
				content, err := s.decrypt(id, "input", f.InputRevision, f.InputCiphertext)
				if err != nil {
					return nil, err
				}
				if p.InputFormat == "session_json" && f.InputSubmittedAt != nil {
					if _, err = inspectShopSession(content, *f.InputSubmittedAt); err != nil {
						return nil, err
					}
				}
			} else {
				if strings.TrimSpace(in.DeliveryContent) == "" {
					return nil, infraerrors.BadRequest("SHOP_DELIVERY_REQUIRED", "请填写账号交付信息")
				}
				cipher, err = s.encrypt(id, "delivery", 1, in.DeliveryContent)
				if err != nil {
					return nil, err
				}
			}
			w := &pendingCompletion{Revision: f.Revision, InputRevision: in.InputRevision, AdminID: adminID, Ciphertext: cipher, Note: in.Note, Request: coreclient.ShopCompletion{Key: fmt.Sprintf("shop:complete:manual:%d:%d", id, newRev), ExpectedPaidAt: *o.PaidAt, CompletedAt: maxTime(time.Now().UTC().Truncate(time.Microsecond), *o.PaidAt), Event: ev, Actor: actor, Detail: map[string]any{"revision": newRev, "input_revision": f.InputRevision}}}
			return w, setPending(ctx, tx, id, w)
		default:
			return nil, infraerrors.BadRequest("SHOP_ACTION_INVALID", "不支持的订单操作")
		}
		if err != nil {
			return nil, err
		}
		return nil, s.audit(ctx, id, ev, actor, map[string]any{"revision": newRev, "input_revision": f.InputRevision})
	})
	if err != nil {
		return nil, err
	}
	if stage != nil {
		if err = s.sendCompletion(ctx, id, stage, nil); err != nil {
			return nil, publicCoreError(err)
		}
	}
	return s.Order(ctx, id, 0, true)
}
func maxTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}
	return a
}
func checkNoCompletion(ctx context.Context, tx pgx.Tx, id int64) error {
	p, err := getPending(ctx, tx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return orderNotFound()
	}
	if err != nil {
		return err
	}
	if p != nil {
		return shopConflict()
	}
	return nil
}
