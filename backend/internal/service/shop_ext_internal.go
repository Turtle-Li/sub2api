package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/lib/pq"
)

const ExtShopInternalPrefix = "/internal/v1/shop"
const extShopIdempotencyTTL = 168 * time.Hour

var errExtShopOrderNotFound = infraerrors.NotFound("NOT_FOUND", "Shop order not found")

// ExtShopOrder is the complete payment projection shared with the extension.
// Never return the Ent order (it also has provider and product snapshots).
type ExtShopOrder struct {
	OrderID             int64      `json:"order_id"`
	OutTradeNo          string     `json:"out_trade_no"`
	UserID              int64      `json:"user_id"`
	UserEmail           string     `json:"user_email"`
	UserName            string     `json:"user_name"`
	PaymentType         string     `json:"payment_type"`
	Status              string     `json:"status"`
	PayAmount           float64    `json:"pay_amount"`
	PaidAt              *time.Time `json:"paid_at"`
	CompletedAt         *time.Time `json:"completed_at"`
	ExpiresAt           time.Time  `json:"expires_at"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
	FinancialReviewHeld bool       `json:"financial_review_held"`
}

type ExtShopState struct {
	ExtShopOrder
	FrontendURL string `json:"frontend_url"`
}

type ExtShopSyncQuery struct {
	UpdatedAfter *time.Time
	AfterID      int64
	Limit        int
}

type ExtShopSyncPage struct {
	Orders           []ExtShopOrder `json:"orders"`
	FrontendURL      string         `json:"frontend_url"`
	HasMore          bool           `json:"has_more"`
	NextUpdatedAfter *time.Time     `json:"next_updated_after"`
	NextAfterID      int64          `json:"next_after_id"`
}

func extShopProject(o *dbent.PaymentOrder, held bool) ExtShopOrder {
	return ExtShopOrder{OrderID: o.ID, OutTradeNo: o.OutTradeNo, UserID: o.UserID, UserEmail: o.UserEmail, UserName: o.UserName,
		PaymentType: o.PaymentType, Status: o.Status, PayAmount: o.PayAmount, PaidAt: o.PaidAt, CompletedAt: o.CompletedAt,
		ExpiresAt: o.ExpiresAt, CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt, FinancialReviewHeld: held}
}

func (s *ShopService) extShopFrontendURL(ctx context.Context) string {
	if s.settings == nil {
		return ""
	}
	return s.settings.GetFrontendURL(ctx)
}

func (s *ShopService) SyncExtShopOrders(ctx context.Context, q ExtShopSyncQuery) (ExtShopSyncPage, error) {
	if q.Limit < 1 || q.Limit > 200 || q.AfterID < 0 {
		return ExtShopSyncPage{}, shopInternalInvalid("Invalid shop sync query")
	}
	page := ExtShopSyncPage{Orders: make([]ExtShopOrder, 0, q.Limit), NextUpdatedAfter: q.UpdatedAfter, NextAfterID: q.AfterID, FrontendURL: s.extShopFrontendURL(ctx)}
	tx, err := s.client.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ExtShopSyncPage{}, err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	query := client.PaymentOrder.Query().Where(paymentorder.OrderTypeEQ(payment.OrderTypeManualShop))
	if q.UpdatedAfter != nil {
		query.Where(paymentorder.Or(paymentorder.UpdatedAtGT(*q.UpdatedAfter), paymentorder.And(paymentorder.UpdatedAtEQ(*q.UpdatedAfter), paymentorder.IDGT(q.AfterID))))
	} else if q.AfterID != 0 {
		query.Where(paymentorder.IDGT(q.AfterID))
	}
	rows, err := query.Order(paymentorder.ByUpdatedAt(), paymentorder.ByID()).Limit(q.Limit + 1).All(ctx)
	if err != nil {
		return ExtShopSyncPage{}, err
	}
	if len(rows) > q.Limit {
		page.HasMore = true
		rows = rows[:q.Limit]
	}
	if len(rows) > 0 {
		ids := make([]int64, len(rows))
		for i, o := range rows {
			ids[i] = o.ID
		}
		held, err := extShopReviewFlags(ctx, client, ids)
		if err != nil {
			return ExtShopSyncPage{}, err
		}
		for _, o := range rows {
			page.Orders = append(page.Orders, extShopProject(o, held[o.ID]))
		}
		last := rows[len(rows)-1]
		page.NextUpdatedAfter, page.NextAfterID = &last.UpdatedAt, last.ID
	}
	return page, tx.Commit()
}

func extShopReviewFlags(ctx context.Context, client *dbent.Client, ids []int64) (map[int64]bool, error) {
	rows, err := client.QueryContext(ctx, `SELECT order_id, `+unifiedRefundOrderReviewCount+` > 0 FROM UNNEST($1::bigint[]) AS requested(order_id)`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	held := make(map[int64]bool, len(ids))
	for rows.Next() {
		var id int64
		var flag bool
		if err := rows.Scan(&id, &flag); err != nil {
			return nil, err
		}
		held[id] = flag
	}
	return held, rows.Err()
}

func extShopOrder(ctx context.Context, client *dbent.Client, id int64, lock bool) (*dbent.PaymentOrder, error) {
	var order *dbent.PaymentOrder
	var err error
	if lock {
		order, err = lockUnifiedRefundOrder(ctx, client, id)
	} else {
		order, err = client.PaymentOrder.Query().Where(paymentorder.IDEQ(id), paymentorder.OrderTypeEQ(payment.OrderTypeManualShop)).Only(ctx)
	}
	if dbent.IsNotFound(err) || (err == nil && order.OrderType != payment.OrderTypeManualShop) {
		return nil, errExtShopOrderNotFound
	}
	return order, err
}

func (s *ShopService) ExtShopOrderState(ctx context.Context, id int64) (ExtShopState, error) {
	frontend := s.extShopFrontendURL(ctx)
	tx, err := s.client.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ExtShopState{}, err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	order, err := extShopOrder(ctx, client, id, false)
	if err != nil {
		return ExtShopState{}, err
	}
	held, err := unifiedRefundOrderNeedsReview(ctx, client, id)
	if err != nil {
		return ExtShopState{}, err
	}
	return ExtShopState{ExtShopOrder: extShopProject(order, held), FrontendURL: frontend}, tx.Commit()
}

type ExtShopCompleteRequest struct {
	IdempotencyKey string         `json:"idempotency_key"`
	ExpectedPaidAt time.Time      `json:"expected_paid_at"`
	CompletedAt    time.Time      `json:"completed_at"`
	AuditEvent     string         `json:"audit_event"`
	AuditActor     string         `json:"audit_actor"`
	AuditDetail    map[string]any `json:"audit_detail"`
}

type ExtShopCompleteReceipt struct {
	OrderID     int64     `json:"order_id"`
	Status      string    `json:"status"`
	CompletedAt time.Time `json:"completed_at"`
}

type ExtShopAuditRequest struct {
	IdempotencyKey string         `json:"idempotency_key"`
	Event          string         `json:"event"`
	Actor          string         `json:"actor"`
	Detail         map[string]any `json:"detail"`
}

type ExtShopEmailRequest struct {
	OrderID        int64  `json:"order_id"`
	Subject        string `json:"subject"`
	HTMLBody       string `json:"html_body"`
	IdempotencyKey string `json:"idempotency_key"`
}

type ExtShopFeishuRequest struct {
	OrderID        int64  `json:"order_id"`
	Message        string `json:"message"`
	IdempotencyKey string `json:"idempotency_key"`
}

type ExtShopAuditReceipt struct {
	Recorded bool `json:"recorded"`
}
type ExtShopNotificationReceipt struct {
	Sent bool `json:"sent"`
}

func shopInternalInvalid(message string) error {
	return infraerrors.BadRequest("INVALID_REQUEST", message)
}

func extShopTextOK(s string, max int) bool {
	return strings.TrimSpace(s) != "" && len(s) <= max && !strings.ContainsRune(s, 0)
}

// Keep the idempotency claim, local mutations and receipt in the same DB
// transaction. No separate coordinator lease can outlive a failed shop write.
// Notifications also use this to serialize sends and replay confirmed successes;
// SMTP/Feishu cannot rule out duplicates after an ambiguous upstream ACK.
func extShopWrite[T any](ctx context.Context, s *ShopService, caller, scope, path, key string, orderID int64, lock bool, input any, op func(*dbent.Client, *dbent.PaymentOrder) (T, error)) (T, error) {
	var zero T
	if !extGrantKey.MatchString(key) {
		return zero, ErrIdempotencyKeyInvalid
	}
	fingerprint, err := BuildIdempotencyFingerprint(http.MethodPost, ExtShopInternalPrefix+path, caller, input)
	if err != nil {
		return zero, err
	}
	tx, err := s.client.Tx(ctx)
	if err != nil {
		return zero, err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	order, err := extShopOrder(ctx, client, orderID, lock)
	if err != nil {
		return zero, err
	}
	hash := HashIdempotencyKey(key)
	res, err := client.ExecContext(ctx, `INSERT INTO idempotency_records
  (scope,idempotency_key_hash,request_fingerprint,status,expires_at,created_at,updated_at)
  VALUES ($1,$2,$3,$4,NOW()+INTERVAL '7 days',NOW(),NOW())
  ON CONFLICT (scope,idempotency_key_hash) DO UPDATE SET request_fingerprint=EXCLUDED.request_fingerprint,
   status=EXCLUDED.status,expires_at=EXCLUDED.expires_at,updated_at=NOW(),response_status=NULL,response_body=NULL,error_reason=NULL,locked_until=NULL
   WHERE idempotency_records.expires_at <= NOW()`, scope, hash, fingerprint, IdempotencyStatusProcessing)
	if err != nil {
		return zero, ErrIdempotencyStoreUnavail.WithCause(err)
	}
	claimed, err := res.RowsAffected()
	if err != nil {
		return zero, ErrIdempotencyStoreUnavail.WithCause(err)
	}
	if claimed == 0 {
		cached, err := extShopReplay[T](ctx, client, scope, hash, fingerprint)
		if err != nil {
			return zero, err
		}
		return cached, tx.Commit()
	}
	result, err := op(client, order)
	if err != nil {
		return zero, err
	}
	body, err := json.Marshal(result)
	if err != nil {
		return zero, ErrIdempotencyStoreUnavail.WithCause(err)
	}
	_, err = client.ExecContext(ctx, `UPDATE idempotency_records SET status=$3,response_status=200,response_body=$4,
  expires_at=clock_timestamp()+($5*INTERVAL '1 second'),updated_at=clock_timestamp()
  WHERE scope=$1 AND idempotency_key_hash=$2`, scope, hash, IdempotencyStatusSucceeded, string(body), int64(extShopIdempotencyTTL/time.Second))
	if err != nil {
		return zero, ErrIdempotencyStoreUnavail.WithCause(err)
	}
	if err = tx.Commit(); err != nil {
		return zero, ErrIdempotencyStoreUnavail.WithCause(err)
	}
	return result, nil
}

func extShopReplay[T any](ctx context.Context, client *dbent.Client, scope, hash, fingerprint string) (T, error) {
	var result T
	rows, err := client.QueryContext(ctx, `SELECT request_fingerprint,status,response_body FROM idempotency_records WHERE scope=$1 AND idempotency_key_hash=$2`, scope, hash)
	if err != nil {
		return result, ErrIdempotencyStoreUnavail.WithCause(err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return result, ErrIdempotencyStoreUnavail.WithCause(rows.Err())
	}
	var stored, state string
	var body sql.NullString
	if err = rows.Scan(&stored, &state, &body); err != nil {
		return result, ErrIdempotencyStoreUnavail.WithCause(err)
	}
	if stored != fingerprint {
		return result, ErrIdempotencyKeyConflict
	}
	if state != IdempotencyStatusSucceeded || !body.Valid {
		return result, ErrIdempotencyInProgress
	}
	if err = json.Unmarshal([]byte(body.String), &result); err != nil {
		return result, ErrIdempotencyStoreUnavail.WithCause(err)
	}
	return result, rows.Err()
}

// The idempotency cache expires after seven days. The locked order and
// original audit event are the durable evidence for a lost completion ACK.
func replayExtShopCompletion(o *dbent.PaymentOrder, req ExtShopCompleteRequest, auditMatches bool) (ExtShopCompleteReceipt, error) {
	if !auditMatches || o.OrderType != payment.OrderTypeManualShop || o.Status != OrderStatusCompleted || o.UserID <= 0 ||
		o.PaidAt == nil || !o.PaidAt.Equal(req.ExpectedPaidAt) || o.CompletedAt == nil ||
		!o.CompletedAt.Equal(req.CompletedAt.Truncate(time.Microsecond)) {
		return ExtShopCompleteReceipt{}, infraerrors.Conflict("SHOP_ALREADY_COMPLETED_REVIEW", "订单已完成，交付回执待人工核对")
	}
	return ExtShopCompleteReceipt{o.ID, o.Status, *o.CompletedAt}, nil
}

func (s *ShopService) CompleteExtShopOrder(ctx context.Context, caller string, id int64, req ExtShopCompleteRequest) (ExtShopCompleteReceipt, error) {
	if req.ExpectedPaidAt.IsZero() || req.CompletedAt.IsZero() || req.CompletedAt.Before(req.ExpectedPaidAt) ||
		!extShopTextOK(req.AuditEvent, 50) || !extShopTextOK(req.AuditActor, 100) {
		return ExtShopCompleteReceipt{}, shopInternalInvalid("Invalid shop completion")
	}
	req.ExpectedPaidAt, req.CompletedAt = req.ExpectedPaidAt.UTC(), req.CompletedAt.UTC()
	return extShopWrite(ctx, s, caller, "ext:shop:complete", "/orders/"+strconv.FormatInt(id, 10)+"/complete", req.IdempotencyKey, id, true, req, func(client *dbent.Client, o *dbent.PaymentOrder) (ExtShopCompleteReceipt, error) {
		if o.Status == OrderStatusCompleted {
			detail, err := json.Marshal(req.AuditDetail)
			if err != nil {
				return ExtShopCompleteReceipt{}, err
			}
			rows, err := client.QueryContext(ctx, `SELECT 1 FROM payment_audit_logs WHERE order_id=$1 AND action=$2 AND operator=$3 AND detail=$4 LIMIT 1`, strconv.FormatInt(id, 10), req.AuditEvent, req.AuditActor, string(detail))
			if err != nil {
				return ExtShopCompleteReceipt{}, err
			}
			defer func() { _ = rows.Close() }()
			matched := rows.Next()
			if err := rows.Err(); err != nil {
				return ExtShopCompleteReceipt{}, err
			}
			return replayExtShopCompletion(o, req, matched)
		}
		if !shopPaidActionAllowed(o) || !o.PaidAt.Equal(req.ExpectedPaidAt) {
			return ExtShopCompleteReceipt{}, infraerrors.Conflict("SHOP_PAYMENT_NOT_ACTIONABLE", "订单支付状态不可操作")
		}
		if err := ensureShopFinancialFence(ctx, client, id); err != nil {
			return ExtShopCompleteReceipt{}, err
		}
		order, err := client.PaymentOrder.UpdateOneID(id).SetStatus(OrderStatusCompleted).SetCompletedAt(req.CompletedAt).Save(ctx)
		if err != nil {
			return ExtShopCompleteReceipt{}, err
		}
		if err = writePaymentAuditTx(ctx, client, id, req.AuditEvent, req.AuditActor, req.AuditDetail); err != nil {
			return ExtShopCompleteReceipt{}, err
		}
		return ExtShopCompleteReceipt{id, order.Status, *order.CompletedAt}, nil
	})
}

func (s *ShopService) AuditExtShopOrder(ctx context.Context, caller string, id int64, req ExtShopAuditRequest) (ExtShopAuditReceipt, error) {
	if !extShopTextOK(req.Event, 50) || !extShopTextOK(req.Actor, 100) {
		return ExtShopAuditReceipt{}, shopInternalInvalid("Invalid shop audit")
	}
	return extShopWrite(ctx, s, caller, "ext:shop:audit", "/orders/"+strconv.FormatInt(id, 10)+"/audit", req.IdempotencyKey, id, true, req, func(client *dbent.Client, _ *dbent.PaymentOrder) (ExtShopAuditReceipt, error) {
		err := writePaymentAuditTx(ctx, client, id, req.Event, req.Actor, req.Detail)
		return ExtShopAuditReceipt{Recorded: err == nil}, err
	})
}

func (s *ShopService) SendExtShopEmail(ctx context.Context, caller string, req ExtShopEmailRequest) (ExtShopNotificationReceipt, error) {
	if req.OrderID <= 0 || !extShopTextOK(req.Subject, 256) || strings.ContainsAny(req.Subject, "\r\n") || !extShopTextOK(req.HTMLBody, 128<<10) {
		return ExtShopNotificationReceipt{}, shopInternalInvalid("Invalid shop email")
	}
	return extShopWrite(ctx, s, caller, "ext:shop:email", "/notifications/email", req.IdempotencyKey, req.OrderID, false, req, func(_ *dbent.Client, order *dbent.PaymentOrder) (ExtShopNotificationReceipt, error) {
		if s.email == nil || strings.TrimSpace(order.UserEmail) == "" {
			return ExtShopNotificationReceipt{}, extShopNotifyError(nil)
		}
		err := s.email.SendEmail(ctx, order.UserEmail, req.Subject, req.HTMLBody)
		if err != nil {
			return ExtShopNotificationReceipt{}, extShopNotifyError(err)
		}
		return ExtShopNotificationReceipt{Sent: true}, nil
	})
}

func (s *ShopService) SendExtShopFeishu(ctx context.Context, caller string, req ExtShopFeishuRequest) (ExtShopNotificationReceipt, error) {
	if req.OrderID <= 0 || !extShopTextOK(req.Message, 4096) {
		return ExtShopNotificationReceipt{}, shopInternalInvalid("Invalid shop Feishu message")
	}
	return extShopWrite(ctx, s, caller, "ext:shop:feishu", "/notifications/feishu", req.IdempotencyKey, req.OrderID, false, req, func(_ *dbent.Client, _ *dbent.PaymentOrder) (ExtShopNotificationReceipt, error) {
		if s.feishu == nil {
			return ExtShopNotificationReceipt{}, extShopNotifyError(nil)
		}
		err := s.feishu.SendText(ctx, req.Message)
		if err != nil {
			return ExtShopNotificationReceipt{}, extShopNotifyError(err)
		}
		return ExtShopNotificationReceipt{Sent: true}, nil
	})
}

func extShopNotifyError(cause error) error {
	return infraerrors.ServiceUnavailable("SHOP_NOTIFICATION_UNAVAILABLE", "Shop notification could not be sent").WithCause(cause)
}

func shopPaidActionAllowed(o *dbent.PaymentOrder) bool {
	return o.OrderType == payment.OrderTypeManualShop && o.PaidAt != nil && o.Status == OrderStatusPaid
}

func ensureShopFinancialFence(ctx context.Context, client *dbent.Client, orderID int64) error {
	held, err := unifiedRefundOrderNeedsReview(ctx, client, orderID)
	if err != nil {
		return fmt.Errorf("read shop financial review fence: %w", err)
	}
	if held {
		return infraerrors.Conflict("SHOP_FINANCIAL_REVIEW", "订单存在支付或退款复核，请先核对资金状态")
	}
	return nil
}
