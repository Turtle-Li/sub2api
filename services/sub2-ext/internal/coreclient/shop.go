package coreclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const shopPrefix = "/internal/v1/shop"

type ShopOrder struct {
	ID                  int64      `json:"order_id"`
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
type ShopState struct {
	ShopOrder
	FrontendURL string `json:"frontend_url"`
}
type ShopPage struct {
	Orders           []ShopOrder `json:"orders"`
	FrontendURL      string      `json:"frontend_url"`
	HasMore          bool        `json:"has_more"`
	NextUpdatedAfter *time.Time  `json:"next_updated_after"`
	NextAfterID      int64       `json:"next_after_id"`
}
type ShopCompletion struct {
	Key            string         `json:"idempotency_key"`
	ExpectedPaidAt time.Time      `json:"expected_paid_at"`
	CompletedAt    time.Time      `json:"completed_at"`
	Event          string         `json:"audit_event"`
	Actor          string         `json:"audit_actor"`
	Detail         map[string]any `json:"audit_detail,omitempty"`
}
type ShopCompletionReceipt struct {
	ID          int64     `json:"order_id"`
	Status      string    `json:"status"`
	CompletedAt time.Time `json:"completed_at"`
}
type ShopAudit struct {
	Key    string         `json:"idempotency_key"`
	Event  string         `json:"event"`
	Actor  string         `json:"actor"`
	Detail map[string]any `json:"detail,omitempty"`
}

func (c *Client) shopRequest(ctx context.Context, method, path string, body, out any) error {
	var raw []byte
	var err error
	if body != nil {
		raw, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	status, data, err := c.request(ctx, method, shopPrefix+path, "", raw, 8*time.Second)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		var e struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		return &HTTPError{Status: status, Code: e.Error.Code, Message: e.Error.Message}
	}
	if err = json.Unmarshal(data, out); err != nil {
		return errors.New("invalid Core shop response")
	}
	return nil
}
func (c *Client) ShopSync(ctx context.Context, after *time.Time, id int64) (ShopPage, error) {
	var out ShopPage
	q := url.Values{"limit": {"200"}}
	if after != nil {
		q.Set("updated_after", after.Format(time.RFC3339Nano))
	}
	if id != 0 {
		q.Set("after_id", strconv.FormatInt(id, 10))
	}
	err := c.shopRequest(ctx, http.MethodGet, "/orders/sync?"+q.Encode(), nil, &out)
	if err == nil && (out.Orders == nil || out.HasMore && (len(out.Orders) == 0 || out.NextUpdatedAfter == nil || out.NextAfterID <= 0)) {
		err = errors.New("invalid Core shop sync cursor")
	}
	return out, err
}
func (c *Client) ShopState(ctx context.Context, id int64) (ShopState, error) {
	var wire struct {
		ShopState
		Held *bool `json:"financial_review_held"`
	}
	err := c.shopRequest(ctx, http.MethodGet, fmt.Sprintf("/orders/%d/state", id), nil, &wire)
	if err == nil && (wire.ID != id || wire.Held == nil || wire.Status == "" || wire.UserID <= 0 || wire.UpdatedAt.IsZero()) {
		return ShopState{}, errors.New("invalid Core shop order state")
	}
	if wire.Held != nil {
		wire.FinancialReviewHeld = *wire.Held
	}
	return wire.ShopState, err
}
func (c *Client) ShopComplete(ctx context.Context, id int64, in ShopCompletion) (ShopCompletionReceipt, error) {
	var out ShopCompletionReceipt
	err := c.shopRequest(ctx, http.MethodPost, fmt.Sprintf("/orders/%d/complete", id), in, &out)
	if err == nil && (out.ID != id || out.Status != "COMPLETED" || out.CompletedAt.IsZero()) {
		err = errors.New("invalid Core shop completion receipt")
	}
	return out, err
}
func (c *Client) ShopAudit(ctx context.Context, id int64, in ShopAudit) error {
	var out struct {
		Recorded bool `json:"recorded"`
	}
	err := c.shopRequest(ctx, http.MethodPost, fmt.Sprintf("/orders/%d/audit", id), in, &out)
	if err == nil && !out.Recorded {
		return errors.New("invalid Core shop audit receipt")
	}
	return err
}
func (c *Client) ShopEmail(ctx context.Context, id int64, subject, html, key string) error {
	return c.shopSend(ctx, "email", struct {
		ID      int64  `json:"order_id"`
		Subject string `json:"subject"`
		HTML    string `json:"html_body"`
		Key     string `json:"idempotency_key"`
	}{id, subject, html, key})
}
func (c *Client) ShopFeishu(ctx context.Context, id int64, message, key string) error {
	return c.shopSend(ctx, "feishu", struct {
		ID      int64  `json:"order_id"`
		Message string `json:"message"`
		Key     string `json:"idempotency_key"`
	}{id, message, key})
}
func (c *Client) shopSend(ctx context.Context, channel string, in any) error {
	var out struct {
		Sent bool `json:"sent"`
	}
	err := c.shopRequest(ctx, http.MethodPost, "/notifications/"+channel, in, &out)
	if err == nil && !out.Sent {
		return errors.New("invalid Core shop notification receipt")
	}
	return err
}
