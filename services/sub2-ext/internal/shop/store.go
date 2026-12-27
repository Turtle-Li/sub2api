package shop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	infraerrors "github.com/Turtle-Li/sub2-ext/internal/shoperrors"
	"github.com/jackc/pgx/v5"
)

type scanner interface{ Scan(...any) error }
type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

const productColumns = `id,name,category,summary,description,price_fen,duration_value,duration_unit,fulfillment_mode,input_format,input_url,input_instructions,guide_key,enabled,sort_order,revision,created_at,updated_at,payment_actions,sku_config,delivery_config,allowed_user_ids`

type productRow struct {
	ShopProduct
	PriceFen                                  int64
	PaymentActions, SkuConfig, DeliveryConfig []byte
	AllowedUserIDsCol                         []int64
}

func scanProduct(row scanner) (ShopProduct, error) {
	var p productRow
	err := row.Scan(&p.ID, &p.Name, &p.Category, &p.Summary, &p.Description, &p.PriceFen, &p.DurationValue, &p.DurationUnit, &p.FulfillmentMode, &p.InputFormat, &p.InputURL, &p.InputInstructions, &p.GuideKey, &p.Enabled, &p.SortOrder, &p.Revision, &p.CreatedAt, &p.UpdatedAt, &p.PaymentActions, &p.SkuConfig, &p.DeliveryConfig, &p.AllowedUserIDsCol)
	if err != nil {
		return ShopProduct{}, err
	}
	return shopProductDTO(&p), nil
}
func (s *ShopService) catalogProduct(p ShopProduct, admin bool) ShopProduct {
	if !admin {
		return s.publicCatalogProduct(p)
	}
	if len(p.SKUs) == 0 && validShopDaypassProduct(p) {
		p.ConcurrencyOptions = legacyShopSKUOptions(true)
	}
	return p
}
func (s *ShopService) Products(ctx context.Context, admin bool) ([]ShopProduct, error) {
	return s.ProductsForUser(ctx, 0, admin)
}
func (s *ShopService) ProductsForUser(ctx context.Context, userID int64, admin bool) ([]ShopProduct, error) {
	rows, err := s.db.Query(ctx, `SELECT `+productColumns+` FROM shop_products WHERE ($1 OR enabled) ORDER BY sort_order,id`, admin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ShopProduct{}
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			return nil, err
		}
		if !admin && !shopProductAllowedForUser(p, userID) {
			continue
		}
		out = append(out, s.catalogProduct(p, admin))
	}
	return out, rows.Err()
}
func (s *ShopService) Product(ctx context.Context, id int64, admin bool) (*ShopProduct, error) {
	return s.ProductForUser(ctx, id, 0, admin)
}
func (s *ShopService) ProductForUser(ctx context.Context, id, userID int64, admin bool) (*ShopProduct, error) {
	p, err := scanProduct(s.db.QueryRow(ctx, `SELECT `+productColumns+` FROM shop_products WHERE id=$1 AND ($2 OR enabled)`, id, admin))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, infraerrors.NotFound("SHOP_PRODUCT_NOT_FOUND", "商品不存在或已下架")
	}
	if err != nil {
		return nil, err
	}
	if !admin && !shopProductAllowedForUser(p, userID) {
		return nil, infraerrors.NotFound("SHOP_PRODUCT_NOT_FOUND", "商品不存在或已下架")
	}
	p = s.catalogProduct(p, admin)
	return &p, nil
}
func (s *ShopService) SaveProduct(ctx context.Context, id int64, p ShopProduct) (*ShopProduct, error) {
	p.SKUID = ""
	if err := normalizeShopSKUs(&p); err != nil {
		return nil, err
	}
	fen, err := normalizeShopProduct(&p)
	if err != nil {
		return nil, err
	}
	if err = s.normalizePaymentActions(&p); err != nil {
		return nil, err
	}
	if err = normalizeShopDeliveryConfig(&p); err != nil {
		return nil, err
	}
	if err = normalizeShopAllowedUserIDs(&p); err != nil {
		return nil, err
	}
	actions, err := json.Marshal(p.PaymentActions)
	if err != nil {
		return nil, infraerrors.BadRequest("SHOP_ACTION_PARAMS_INVALID", "动作参数无效")
	}
	catalog, err := json.Marshal(shopSKUConfig{SKUs: p.SKUs, DefaultSKUID: p.DefaultSKUID})
	if err != nil {
		return nil, infraerrors.BadRequest("SHOP_SKU_INVALID", "SKU 配置无效")
	}
	delivery, err := json.Marshal(p.DeliveryConfig)
	if err != nil {
		return nil, err
	}
	updateWhitelist := p.AllowedUserIDs != nil
	var allowedArg []int64
	if p.AllowedUserIDs != nil && len(*p.AllowedUserIDs) > 0 {
		allowedArg = *p.AllowedUserIDs
	}
	args := []any{p.Name, p.Category, p.Summary, p.Description, fen, p.DurationValue, p.DurationUnit, p.FulfillmentMode, p.InputFormat, p.InputURL, p.InputInstructions, p.GuideKey, actions, catalog, delivery, p.Enabled, p.SortOrder}
	var row pgx.Row
	if id == 0 {
		row = s.db.QueryRow(ctx, `INSERT INTO shop_products(name,category,summary,description,price_fen,duration_value,duration_unit,fulfillment_mode,input_format,input_url,input_instructions,guide_key,payment_actions,sku_config,delivery_config,enabled,sort_order,allowed_user_ids) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18) RETURNING `+productColumns, append(args, allowedArg)...)
	} else {
		row = s.db.QueryRow(ctx, `UPDATE shop_products SET (name,category,summary,description,price_fen,duration_value,duration_unit,fulfillment_mode,input_format,input_url,input_instructions,guide_key,payment_actions,sku_config,delivery_config,enabled,sort_order)=($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17), allowed_user_ids=CASE WHEN $18 THEN $19::bigint[] ELSE allowed_user_ids END, revision=revision+1,updated_at=now() WHERE id=$20 AND revision=$21 RETURNING `+productColumns, append(args, updateWhitelist, allowedArg, id, p.Revision)...)
	}
	out, err := scanProduct(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, shopConflict()
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

type fulfillment struct {
	ID, OrderID, UserID, ProductID                                int64
	ProductSnapshot                                               json.RawMessage
	Status                                                        string
	Revision, InputRevision                                       int
	InputCiphertext, InputAccount, DeliveryCiphertext, StatusNote string
	InputSubmittedAt, CompletedAt                                 *time.Time
	CreatedAt                                                     time.Time
}

const fulfillmentColumns = `f.id,f.order_id,f.user_id,f.product_id,f.product_snapshot,f.status,f.revision,f.input_revision,COALESCE(f.input_ciphertext,''),f.input_account,COALESCE(f.delivery_ciphertext,''),f.status_note,f.input_submitted_at,f.completed_at,f.created_at`

func (f *fulfillment) scanArgs() []any {
	return []any{&f.ID, &f.OrderID, &f.UserID, &f.ProductID, &f.ProductSnapshot, &f.Status, &f.Revision, &f.InputRevision, &f.InputCiphertext, &f.InputAccount, &f.DeliveryCiphertext, &f.StatusNote, &f.InputSubmittedAt, &f.CompletedAt, &f.CreatedAt}
}
func getFulfillment(ctx context.Context, q querier, id int64, lock bool) (*fulfillment, error) {
	sql := `SELECT ` + fulfillmentColumns + ` FROM shop_fulfillments f WHERE f.order_id=$1`
	if lock {
		sql += " FOR UPDATE"
	}
	var f fulfillment
	if err := q.QueryRow(ctx, sql, id).Scan(f.scanArgs()...); err != nil {
		return nil, err
	}
	return &f, nil
}
func lockShopFulfillment(ctx context.Context, tx pgx.Tx, id int64) (*fulfillment, error) {
	f, err := getFulfillment(ctx, tx, id, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, orderNotFound()
	}
	return f, err
}
func shopSnapshot(f *fulfillment) (ShopProduct, error) {
	var p ShopProduct
	err := json.Unmarshal(f.ProductSnapshot, &p)
	if err != nil || p.ID != f.ProductID || p.Currency != "CNY" || (p.FulfillmentMode != ShopSessionTopup && p.FulfillmentMode != ShopAccountDelivery) {
		return p, infraerrors.Conflict("SHOP_SNAPSHOT_INVALID", "订单商品快照异常，请联系客服")
	}
	p.Concurrency = shopProductConcurrency(p)
	return p, nil
}
func transact[T any](ctx context.Context, s *ShopService, run func(pgx.Tx) (T, error)) (T, error) {
	var zero T
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return zero, err
	}
	defer func() {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = tx.Rollback(c)
	}()
	out, err := run(tx)
	if err != nil {
		return zero, err
	}
	if err = tx.Commit(ctx); err != nil {
		return zero, err
	}
	return out, nil
}
func queueShopNotification(ctx context.Context, tx pgx.Tx, f *fulfillment, event, channel string) error {
	_, err := tx.Exec(ctx, `INSERT INTO shop_notifications(order_id,event,revision,channel) VALUES($1,$2,$3,$4) ON CONFLICT(order_id,event,revision,channel) DO NOTHING`, f.OrderID, event, f.Revision, channel)
	return err
}
func shopPaidActionAllowed(o *coreclient.ShopOrder) bool {
	return o.Status == "PAID" && o.PaidAt != nil
}
func shopEffectiveStatus(o *coreclient.ShopOrder, f *fulfillment) string {
	if !shopPaidActionAllowed(o) && o.Status != "COMPLETED" && (o.PaidAt != nil || o.Status != "PENDING") {
		return ShopClosed
	}
	return f.Status
}
func shopPaymentFence(o *coreclient.ShopOrder) error {
	if !shopPaidActionAllowed(o) {
		return paymentUnavailable()
	}
	if o.FinancialReviewHeld {
		return financeHeld()
	}
	return nil
}

const mirrorColumns = `m.order_id,m.out_trade_no,m.user_id,m.user_email,m.user_name,m.payment_type,m.status,m.pay_amount,m.paid_at,m.completed_at,COALESCE(m.expires_at,'epoch'),m.order_created_at,m.order_updated_at,m.financial_review_held`

func mirrorScan(o *coreclient.ShopOrder) []any {
	return []any{&o.ID, &o.OutTradeNo, &o.UserID, &o.UserEmail, &o.UserName, &o.PaymentType, &o.Status, &o.PayAmount, &o.PaidAt, &o.CompletedAt, &o.ExpiresAt, &o.CreatedAt, &o.UpdatedAt, &o.FinancialReviewHeld}
}
func (s *ShopService) readMirror(ctx context.Context, id int64) (coreclient.ShopOrder, error) {
	var o coreclient.ShopOrder
	err := s.db.QueryRow(ctx, `SELECT `+mirrorColumns+` FROM ext_shop_payment_mirror m WHERE order_id=$1`, id).Scan(mirrorScan(&o)...)
	return o, err
}
func upsertMirror(ctx context.Context, tx pgx.Tx, o coreclient.ShopOrder, observed time.Time, live bool) error {
	if o.ID <= 0 || o.UserID <= 0 || o.OutTradeNo == "" || o.Status == "" || o.CreatedAt.IsZero() || o.UpdatedAt.IsZero() {
		return fmt.Errorf("invalid Core payment projection")
	}
	// Live state can refresh financial_review_held without a payment-order timestamp change.
	_, err := tx.Exec(ctx, `INSERT INTO ext_shop_payment_mirror AS m(order_id,out_trade_no,user_id,user_email,user_name,payment_type,status,pay_amount,paid_at,completed_at,expires_at,order_created_at,order_updated_at,financial_review_held,synced_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
 ON CONFLICT(order_id) DO UPDATE SET out_trade_no=EXCLUDED.out_trade_no,user_id=EXCLUDED.user_id,user_email=EXCLUDED.user_email,user_name=EXCLUDED.user_name,payment_type=EXCLUDED.payment_type,status=EXCLUDED.status,pay_amount=EXCLUDED.pay_amount,paid_at=EXCLUDED.paid_at,completed_at=EXCLUDED.completed_at,expires_at=EXCLUDED.expires_at,order_created_at=EXCLUDED.order_created_at,order_updated_at=EXCLUDED.order_updated_at,financial_review_held=EXCLUDED.financial_review_held,synced_at=EXCLUDED.synced_at
 WHERE m.order_updated_at < EXCLUDED.order_updated_at OR (m.order_updated_at=EXCLUDED.order_updated_at AND m.synced_at<=EXCLUDED.synced_at AND ($16 OR EXCLUDED.financial_review_held))`, o.ID, o.OutTradeNo, o.UserID, o.UserEmail, o.UserName, o.PaymentType, o.Status, o.PayAmount, o.PaidAt, o.CompletedAt, o.ExpiresAt, o.CreatedAt, o.UpdatedAt, o.FinancialReviewHeld, observed, live)
	return err
}
