package shop

import (
	"context"
	"errors"
	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/shopaction"
	"github.com/jackc/pgx/v5"
)

func (s *ShopService) Order(ctx context.Context, orderID, userID int64, admin bool) (*ShopOrderDetail, error) {
	st, err := s.liveState(ctx, orderID)
	if err != nil {
		return nil, publicCoreError(err)
	}
	o := &st.ShopOrder
	if !admin && o.UserID != userID {
		return nil, orderNotFound()
	}
	f, err := getFulfillment(ctx, s.db, orderID, false)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, orderNotFound()
	}
	if err != nil {
		return nil, err
	}
	if f.UserID != o.UserID {
		return nil, orderNotFound()
	}
	detail, err := s.orderDTO(ctx, o, f, admin, !admin)
	if err != nil {
		return nil, err
	}
	if p := detail.Product; p.InputFormat == "session_json" && f.InputCiphertext != "" && f.InputSubmittedAt != nil {
		content, err := s.decrypt(o.ID, "input", f.InputRevision, f.InputCiphertext)
		if err != nil {
			return nil, err
		}
		// Reconstruct the submission-time hints; expiry remains visible to the operator.
		detail.InputCheck, _ = inspectShopSession(content, *f.InputSubmittedAt)
	}
	return detail, nil
}

func (s *ShopService) orderDTO(ctx context.Context, o *coreclient.ShopOrder, f *fulfillment, admin, includeDelivery bool) (*ShopOrderDetail, error) {
	p, err := shopSnapshot(f)
	snapshotValid := err == nil
	if !snapshotValid {
		p = ShopProduct{ID: f.ProductID, Name: "商品配置待复核", Currency: "CNY", Price: o.PayAmount, FulfillmentMode: ShopAccountDelivery}
	}
	state := shopEffectiveStatus(o, f)
	active := shopPaidActionAllowed(o) && !o.FinancialReviewHeld
	canSubmit := active && p.FulfillmentMode == ShopSessionTopup && (state == ShopWaitingInput || state == ShopNeedsInput || state == ShopQueued)
	canWork := snapshotValid && active && !shopAutomaticFulfillment(p) && (state == ShopQueued || state == ShopProcessing) && (p.FulfillmentMode == ShopAccountDelivery || f.InputCiphertext != "")
	d := &ShopOrderDetail{OrderID: o.ID, OutTradeNo: o.OutTradeNo, Product: p, UserID: o.UserID, PayAmount: o.PayAmount, Currency: "CNY", PaymentStatus: o.Status, FulfillmentStatus: state, Revision: f.Revision, InputRevision: f.InputRevision, InputAccount: f.InputAccount, InputSubmittedAt: f.InputSubmittedAt, CreatedAt: o.CreatedAt, PaidAt: o.PaidAt, CompletedAt: f.CompletedAt, StatusNote: f.StatusNote, EmailStatus: "NOT_SENT", AdminNotificationStatus: "NOT_SENT", CanSubmit: canSubmit, CanStart: admin && canWork && state == ShopQueued, CanComplete: admin && canWork, CanRevealInput: admin && canWork && p.FulfillmentMode == ShopSessionTopup}
	if admin {
		d.UserEmail = o.UserEmail
	}
	if snapshotValid && nativeShopProduct(p) {
		d.DaypassCheckout, _ = snapshotDaypassCheckout(f)
	}
	if err = s.attachShopAutomation(ctx, d, admin); err != nil {
		return nil, err
	}
	if !admin {
		automatic := d.Product.AutomaticFulfillment
		d.Product = publicShopProduct(d.Product)
		d.Product.AutomaticFulfillment = automatic
	}
	if d.Automation != nil && d.Automation.Status != shopaction.Succeeded {
		includeDelivery = false
	}
	if includeDelivery && f.Status == ShopCompleted && o.Status == "COMPLETED" && f.DeliveryCiphertext != "" {
		d.DeliveryContent, err = s.decrypt(o.ID, "delivery", 1, f.DeliveryCiphertext)
		if err != nil {
			return nil, err
		}
		d.DeliveryContent = shopDeliveryContent(p, d.DeliveryContent)
	}
	err = s.db.QueryRow(ctx, `SELECT COALESCE((SELECT status FROM shop_notifications WHERE order_id=$1 AND channel='email' ORDER BY id DESC LIMIT 1),'NOT_SENT'), COALESCE((SELECT status FROM shop_notifications WHERE order_id=$1 AND channel='feishu' ORDER BY id DESC LIMIT 1),'NOT_SENT')`, o.ID).Scan(&d.EmailStatus, &d.AdminNotificationStatus)
	return d, err
}

func (s *ShopService) Orders(ctx context.Context, page, pageSize int, status string) (*ShopOrderList, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	out := &ShopOrderList{Items: []ShopOrderDetail{}, Page: page, PageSize: pageSize}
	const filter = ` FROM shop_fulfillments f LEFT JOIN ext_shop_payment_mirror m USING(order_id) WHERE $1='' OR $1=CASE WHEN COALESCE(m.status='COMPLETED' OR (m.status='PAID' AND m.paid_at IS NOT NULL) OR (m.status='PENDING' AND m.paid_at IS NULL),false) THEN f.status ELSE 'CLOSED' END`
	if err := s.db.QueryRow(ctx, `SELECT count(*)`+filter, status).Scan(&out.Total); err != nil {
		return nil, err
	}
	if page-1 > out.Total/pageSize {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `SELECT `+fulfillmentColumns+`, COALESCE(m.order_id,f.order_id),COALESCE(m.out_trade_no,''),COALESCE(m.user_id,f.user_id),COALESCE(m.user_email,''),COALESCE(m.user_name,''),COALESCE(m.payment_type,''),COALESCE(m.status,''),COALESCE(m.pay_amount,0),m.paid_at,m.completed_at,COALESCE(m.expires_at,'epoch'),COALESCE(m.order_created_at,f.created_at),COALESCE(m.order_updated_at,'epoch'),COALESCE(m.financial_review_held,false)`+filter+` ORDER BY f.created_at DESC,f.id DESC OFFSET $2 LIMIT $3`, status, (page-1)*pageSize, pageSize)
	if err != nil {
		return nil, err
	}
	type entry struct {
		f fulfillment
		o coreclient.ShopOrder
	}
	batch := []entry{}
	for rows.Next() {
		var e entry
		if err = rows.Scan(append(e.f.scanArgs(), mirrorScan(&e.o)...)...); err != nil {
			rows.Close()
			return nil, err
		}
		batch = append(batch, e)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for _, e := range batch {
		d, err := s.orderDTO(ctx, &e.o, &e.f, true, false)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, *d)
	}
	return out, nil
}
