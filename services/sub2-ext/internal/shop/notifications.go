package shop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/shopaction"
	infraerrors "github.com/Turtle-Li/sub2-ext/internal/shoperrors"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const claimNotificationSQL = ` ((status IN ('PENDING','FAILED') AND attempts<8 AND next_attempt_at<=now()) OR (status='SENDING' AND claimed_at<=now()-interval '2 minutes')) `

type notification struct {
	ID, OrderID                int64
	Revision, Attempts         int
	Event, Channel, ClaimToken string
}
type noticeContent struct {
	Subject string `json:"subject,omitempty"`
	HTML    string `json:"html,omitempty"`
	Message string `json:"message,omitempty"`
}

func (s *ShopService) RetryNotification(ctx context.Context, id int64, channel string) (*ShopOrderDetail, error) {
	if channel != "email" && channel != "feishu" {
		return nil, infraerrors.BadRequest("SHOP_NOTIFICATION_CHANNEL_INVALID", "无效的通知渠道")
	}
	_, err := transact(ctx, s, func(tx pgx.Tx) (bool, error) {
		var jobID int64
		var status string
		var busy bool
		err := tx.QueryRow(ctx, `SELECT id,status,COALESCE(claimed_at>now()-interval '2 minutes',false) FROM shop_notifications WHERE order_id=$1 AND channel=$2 ORDER BY id DESC LIMIT 1 FOR UPDATE`, id, channel).Scan(&jobID, &status, &busy)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, infraerrors.BadRequest("SHOP_NOTIFICATION_NOT_FOUND", "当前订单没有该通知")
		}
		if err != nil {
			return false, err
		}
		if status == "SENT" {
			return true, nil
		}
		if status == "SENDING" && busy {
			return false, infraerrors.Conflict("SHOP_NOTIFICATION_SENDING", "通知正在发送，请稍后刷新")
		}
		_, err = tx.Exec(ctx, `UPDATE shop_notifications SET status='PENDING',attempts=0,error_kind='',claim_token='',claimed_at=NULL,next_attempt_at=now(),updated_at=now() WHERE id=$1`, jobID)
		return true, err
	})
	if err != nil {
		return nil, err
	}
	return s.Order(ctx, id, 0, true)
}
func (s *ShopService) RecoverNotifications(ctx context.Context) error {
	ids, err := s.orderIDs(ctx, `SELECT id FROM shop_notifications WHERE`+claimNotificationSQL+`ORDER BY next_attempt_at,id LIMIT 20`)
	if err != nil {
		return err
	}
	var first error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		job := notification{ID: id, ClaimToken: uuid.NewString()}
		err = s.db.QueryRow(ctx, `UPDATE shop_notifications SET status='SENDING',claim_token=$2,claimed_at=now(),attempts=attempts+1,updated_at=now() WHERE id=$1 AND`+claimNotificationSQL+`RETURNING order_id,event,revision,channel,attempts`, id, job.ClaimToken).Scan(&job.OrderID, &job.Event, &job.Revision, &job.Channel, &job.Attempts)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		sendErr := s.sendNotification(ctx, &job)
		_, err = transact(ctx, s, func(tx pgx.Tx) (bool, error) {
			if sendErr != nil {
				_, e := tx.Exec(ctx, `UPDATE shop_notifications SET status='FAILED',error_kind='DELIVERY_UNAVAILABLE',next_attempt_at=$3,claim_token='',claimed_at=NULL,updated_at=now() WHERE id=$1 AND claim_token=$2 AND status='SENDING'`, id, job.ClaimToken, time.Now().Add(time.Duration(1<<min(job.Attempts, 6))*time.Minute))
				return false, e
			}
			tag, e := tx.Exec(ctx, `UPDATE shop_notifications SET status='SENT',error_kind='',sent_at=now(),claim_token='',claimed_at=NULL,updated_at=now() WHERE id=$1 AND claim_token=$2 AND status='SENDING'`, id, job.ClaimToken)
			if e != nil || tag.RowsAffected() == 0 {
				return false, e
			}
			_, e = tx.Exec(ctx, `UPDATE ext_shop_payment_mirror SET notification_payloads=notification_payloads-$2::text WHERE order_id=$1`, job.OrderID, strconv.FormatInt(job.ID, 10))
			return true, e
		})
		if err != nil {
			return err
		}
		if sendErr != nil && first == nil {
			first = sendErr
		}
	}
	return first
}
func shopFrontendURL(base, path string) string {
	base = strings.TrimRight(base, "/")
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return path
	}
	return base + path
}
func (s *ShopService) sendNotification(ctx context.Context, job *notification) error {
	o, err := s.liveState(ctx, job.OrderID)
	if err != nil {
		return err
	}
	f, err := getFulfillment(ctx, s.db, job.OrderID, false)
	if err != nil {
		return err
	}
	if f.UserID != o.UserID {
		return orderNotFound()
	}
	p, err := shopSnapshot(f)
	if err != nil {
		if job.Channel != "feishu" {
			return err
		}
		p = ShopProduct{Name: "商品配置待复核"}
	}
	var rendered noticeContent
	frontend := o.FrontendURL
	if frontend == "" {
		if err = s.db.QueryRow(ctx, `SELECT frontend_url FROM ext_shop_sync_state WHERE singleton`).Scan(&frontend); err != nil {
			return err
		}
	}
	switch job.Channel {
	case "feishu":
		if o.PaidAt == nil || (job.Event != "action_review" && !shopPaidActionAllowed(&o.ShopOrder) && f.Status != ShopCompleted) {
			return nil
		}
		event := "代充订单已付款"
		if job.Event == "input_received" {
			event = "代充资料已提交"
		} else if p.FulfillmentMode == ShopAccountDelivery {
			event = "成品号已付款，待交付"
		}
		if shopAutomaticFulfillment(p) {
			event = "商城订单已付款，自动交付中"
		}
		if job.Event == "action_review" || p.Name == "商品配置待复核" {
			event = "商城自动交付待复核"
		}
		rendered.Message = fmt.Sprintf("%s\n订单：%s\n商品：%s\n金额：CNY %.2f\n处理状态：%s\n后台：%s", event, o.OutTradeNo, p.Name, o.PayAmount, f.Status, shopFrontendURL(frontend, fmt.Sprintf("/admin/shop/orders/%d", o.ID)))
	case "email":
		if job.Event == "request_input" && (f.Status != ShopNeedsInput || f.Revision != job.Revision || !shopPaidActionAllowed(&o.ShopOrder)) {
			return nil
		}
		if job.Event == "complete" {
			if f.Status != ShopCompleted || o.Status != "COMPLETED" {
				return nil
			}
			d := ShopOrderDetail{OrderID: o.ID}
			if err = s.attachShopAutomation(ctx, &d, false); err != nil {
				return err
			}
			if d.Automation != nil && d.Automation.Status != shopaction.Succeeded {
				return nil
			}
		}
		// Leave sensitive delivery pending while a financial review is still open.
		if o.FinancialReviewHeld {
			return financeHeld()
		}
		subject, body := "商城订单已完成", "<p>您的商城订单已完成。</p>"
		if job.Event == "request_input" {
			subject = "商城订单需要补充资料"
			body = "<p>请打开订单补充资料：</p><pre style=\"white-space:pre-wrap\">" + html.EscapeString(f.StatusNote) + "</pre>"
		}
		body += "<p>商品：" + html.EscapeString(p.Name) + "<br>订单：" + html.EscapeString(o.OutTradeNo) + "</p>"
		links := "<p><a href=\"" + html.EscapeString(shopFrontendURL(frontend, fmt.Sprintf("/shop/orders/%d", o.ID))) + "\">查看订单</a></p>"
		if p.GuideKey != "" {
			links += "<p><a href=\"" + html.EscapeString(shopFrontendURL(frontend, fmt.Sprintf("/shop/orders/%d#usage-guide", o.ID))) + "\">查看使用指南</a></p>"
		}
		if job.Event == "complete" && f.DeliveryCiphertext != "" {
			content, err := s.decrypt(o.ID, "delivery", 1, f.DeliveryCiphertext)
			if err != nil {
				return err
			}
			delivery := "<h3>交付信息</h3><pre style=\"white-space:pre-wrap;overflow-wrap:anywhere\">" + html.EscapeString(shopDeliveryContent(p, content)) + "</pre>"
			if len(body)+len(delivery)+len(links) <= 131072 {
				body += delivery
			}
		}
		rendered.Subject, rendered.HTML = subject, body+links
	default:
		return errors.New("unknown shop notification channel")
	}
	payload, err := s.stageNotice(ctx, job, rendered)
	if err != nil {
		return err
	}
	key := fmt.Sprintf("shop:notify:%s:%d", job.Channel, job.ID)
	if job.Channel == "feishu" {
		return s.core.ShopFeishu(ctx, o.ID, payload.Message, key)
	}
	return s.core.ShopEmail(ctx, o.ID, payload.Subject, payload.HTML, key)
}
func (s *ShopService) stageNotice(ctx context.Context, job *notification, p noticeContent) (noticeContent, error) {
	return transact(ctx, s, func(tx pgx.Tx) (noticeContent, error) {
		var owned bool
		if err := tx.QueryRow(ctx, `SELECT status='SENDING' AND claim_token=$2 FROM shop_notifications WHERE id=$1 FOR UPDATE`, job.ID, job.ClaimToken).Scan(&owned); err != nil {
			return noticeContent{}, err
		}
		if !owned {
			return noticeContent{}, errors.New("shop notification lease lost")
		}
		var saved string
		key := strconv.FormatInt(job.ID, 10)
		if err := tx.QueryRow(ctx, `SELECT COALESCE(notification_payloads->>$2,'') FROM ext_shop_payment_mirror WHERE order_id=$1 FOR UPDATE`, job.OrderID, key).Scan(&saved); err != nil {
			return noticeContent{}, err
		}
		if saved != "" {
			raw, err := s.decrypt(job.OrderID, "notification:"+key, 1, saved)
			if err != nil {
				return noticeContent{}, err
			}
			var out noticeContent
			err = json.Unmarshal([]byte(raw), &out)
			return out, err
		}
		raw, err := json.Marshal(p)
		if err != nil {
			return noticeContent{}, err
		}
		enc, err := s.encrypt(job.OrderID, "notification:"+key, 1, string(raw))
		if err != nil {
			return noticeContent{}, err
		}
		_, err = tx.Exec(ctx, `UPDATE ext_shop_payment_mirror SET notification_payloads=notification_payloads||jsonb_build_object($2::text,$3::text) WHERE order_id=$1`, job.OrderID, key, enc)
		return p, err
	})
}
