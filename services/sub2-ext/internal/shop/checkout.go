package shop

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/shopaction"
	infraerrors "github.com/Turtle-Li/sub2-ext/internal/shoperrors"
	"github.com/jackc/pgx/v5"
)

type CheckoutSelection struct {
	OutTradeNo      string                           `json:"out_trade_no"`
	UserID          int64                            `json:"user_id"`
	ProductID       int64                            `json:"product_id"`
	ProductRevision int                              `json:"product_revision"`
	SKU             *ShopSKUSelection                `json:"sku"`
	Daypass         *shopaction.DaypassCardSelection `json:"daypass,omitempty"`
}
type PrepareRequest struct {
	CheckoutSelection
	PaymentType string `json:"payment_type"`
}
type BindRequest struct {
	CheckoutSelection
	OrderID int64 `json:"order_id"`
}
type Checkout struct {
	PriceFen      int64                 `json:"price_fen"`
	PublicProduct PublicCheckoutProduct `json:"public_product"`
}
type PublicCheckoutProduct struct {
	ID              int64  `json:"id"`
	Revision        int    `json:"revision"`
	Name            string `json:"name"`
	Summary         string `json:"summary"`
	DurationValue   int    `json:"duration_value"`
	DurationUnit    string `json:"duration_unit"`
	FulfillmentMode string `json:"fulfillment_mode"`
	Concurrency     int    `json:"concurrency,omitempty"`
}

func checkoutResult(p ShopProduct, fen int64) Checkout {
	return Checkout{fen, PublicCheckoutProduct{p.ID, p.Revision, p.Name, p.Summary, p.DurationValue, p.DurationUnit, p.FulfillmentMode, p.Concurrency}}
}
func invalidRequest() error { return infraerrors.BadRequest("INVALID_REQUEST", "请求内容无效") }
func checkoutConflict() error {
	return infraerrors.Conflict("IDEMPOTENCY_KEY_CONFLICT", "idempotency key reused with different payload")
}
func productNotAllowed() error {
	return infraerrors.Forbidden("SHOP_PRODUCT_NOT_ALLOWED", "该商品暂未对当前账号开放购买")
}
func checkProductWhitelistTx(ctx context.Context, q querier, productID, userID int64) error {
	var allowed []int64
	err := q.QueryRow(ctx, `SELECT allowed_user_ids FROM shop_products WHERE id=$1`, productID).Scan(&allowed)
	if errors.Is(err, pgx.ErrNoRows) {
		return shopConflict()
	}
	if err != nil {
		return err
	}
	if len(allowed) > 0 && !shopProductAllowedForUser(ShopProduct{AllowedUserIDs: &allowed}, userID) {
		return productNotAllowed()
	}
	return nil
}
func (r CheckoutSelection) valid() bool {
	return r.OutTradeNo != "" && strings.TrimSpace(r.OutTradeNo) == r.OutTradeNo && len(r.OutTradeNo) <= 64 && !strings.ContainsRune(r.OutTradeNo, 0) && r.UserID > 0 && r.ProductID > 0 && r.ProductRevision > 0 && r.SKU != nil
}
func sameDaypass(a, b *shopaction.DaypassCardSelection) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

type checkoutIntent struct {
	CheckoutSelection
	PaymentType string
	Fen         int64
	Snapshot    json.RawMessage
	BoundID     *int64
}

func loadIntent(ctx context.Context, tx pgx.Tx, trade string) (checkoutIntent, error) {
	var in checkoutIntent
	in.OutTradeNo = trade
	err := tx.QueryRow(ctx, `SELECT user_id,payment_type,product_id,product_revision,sku_selection,daypass_selection,price_fen,product_snapshot,bound_order_id FROM ext_shop_checkout_intents WHERE out_trade_no=$1 FOR UPDATE`, trade).Scan(&in.UserID, &in.PaymentType, &in.ProductID, &in.ProductRevision, &in.SKU, &in.Daypass, &in.Fen, &in.Snapshot, &in.BoundID)
	return in, err
}
func lockCheckout(ctx context.Context, tx pgx.Tx, trade string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,737465702))`, trade)
	return err
}
func (in checkoutIntent) product() (ShopProduct, error) {
	return shopSnapshot(&fulfillment{ProductID: in.ProductID, ProductSnapshot: in.Snapshot})
}
func checkoutMatches(p ShopProduct, req CheckoutSelection) bool {
	if p.ID != req.ProductID || p.Revision != req.ProductRevision {
		return false
	}
	selected := *req.SKU
	purchased := purchasedShopSelection(p)
	if purchased.ID != "" {
		if selected.Concurrency != 0 && selected.Concurrency != p.Concurrency || selected.DurationDays != 0 && (p.DurationUnit != "day" || selected.DurationDays != p.DurationValue) {
			return false
		}
		selected.Concurrency, selected.DurationDays = 0, 0
	} else if purchased != (ShopSKUSelection{}) {
		selected = selected.withNativeDefaults()
	}
	return selected == purchased
}
func (in checkoutIntent) matches(r CheckoutSelection, p ShopProduct) bool {
	return in.UserID == r.UserID && sameDaypass(in.Daypass, r.Daypass) && checkoutMatches(p, r)
}
func (s *ShopService) checkoutSelection(ctx context.Context, q querier, req CheckoutSelection, lock bool) (ShopProduct, error) {
	query := `SELECT ` + productColumns + ` FROM shop_products WHERE id=$1`
	if lock {
		query += " FOR SHARE"
	}
	p, err := scanProduct(q.QueryRow(ctx, query, req.ProductID))
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (!p.Enabled || p.Revision != req.ProductRevision) {
		return ShopProduct{}, shopConflict()
	}
	if err != nil {
		return ShopProduct{}, err
	}
	if !shopProductAllowedForUser(p, req.UserID) {
		return ShopProduct{}, productNotAllowed()
	}
	return s.resolveShopSKU(p, *req.SKU)
}

type checkoutPreflight struct {
	product     ShopProduct
	card        *ShopDaypassCheckout
	legacyProof bool
}

// Scan releases the pool connection before any adapter or cards request.
// The intent probe is a hint only. The locked read below decides idempotency.
func (s *ShopService) preflightCheckout(ctx context.Context, req CheckoutSelection) (checkoutPreflight, error) {
	var out checkoutPreflight
	var exists bool
	err := s.db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM ext_shop_checkout_intents WHERE out_trade_no=$1)", req.OutTradeNo).Scan(&exists)
	if err != nil || exists {
		return out, err
	}
	out.product, err = s.checkoutSelection(ctx, s.db, req, false)
	if err != nil {
		return out, err
	}
	if err = s.requireActionsCheckout(ctx, out.product); err != nil {
		return out, err
	}
	if nativeShopProduct(out.product) && req.Daypass != nil && req.Daypass.Valid() && req.Daypass.CardID != 0 {
		out.legacyProof, err = lookupShopLegacyCardProof(ctx, s.db, shopCardSource{req.UserID, req.ProductID}, req.Daypass.CardID)
		if err != nil {
			return out, err
		}
	}
	out.card, err = s.resolveDaypassCheckout(ctx, out.product, req, out.legacyProof)
	return out, err
}

func (s *ShopService) Prepare(ctx context.Context, req PrepareRequest) (Checkout, error) {
	if err := s.ready(); err != nil {
		return Checkout{}, err
	}
	if !req.valid() || (req.PaymentType != "alipay" && req.PaymentType != "wxpay") {
		return Checkout{}, invalidRequest()
	}
	checked, preflightErr := s.preflightCheckout(ctx, req.CheckoutSelection)
	return transact(ctx, s, func(tx pgx.Tx) (Checkout, error) {
		if err := lockCheckout(ctx, tx, req.OutTradeNo); err != nil {
			return Checkout{}, err
		}
		in, err := loadIntent(ctx, tx, req.OutTradeNo)
		if err == nil {
			p, err := in.product()
			if err != nil {
				return Checkout{}, err
			}
			if in.PaymentType != req.PaymentType || !in.matches(req.CheckoutSelection, p) {
				return Checkout{}, checkoutConflict()
			}
			if in.BoundID == nil {
				if err := checkProductWhitelistTx(ctx, tx, in.ProductID, req.UserID); err != nil {
					return Checkout{}, err
				}
			}
			return checkoutResult(p, in.Fen), nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Checkout{}, err
		}
		// A concurrent, committed intent above wins even if our remote check failed.
		if preflightErr != nil {
			return Checkout{}, preflightErr
		}
		p, err := s.checkoutSelection(ctx, tx, req.CheckoutSelection, true)
		if err != nil {
			return Checkout{}, err
		}
		if !reflect.DeepEqual(checked.product, p) {
			return Checkout{}, shopConflict()
		}
		card := checked.card
		if card != nil && card.CardID != 0 {
			proof, err := lookupShopLegacyCardProof(ctx, tx, shopCardSource{req.UserID, p.ID}, card.CardID)
			if err != nil {
				return Checkout{}, err
			}
			if proof != checked.legacyProof {
				return Checkout{}, shopConflict()
			}
		}
		p.AllowedUserIDs = nil
		raw, err := json.Marshal(p)
		if err != nil {
			return Checkout{}, err
		}
		if card != nil {
			var snapshot map[string]json.RawMessage
			if err = json.Unmarshal(raw, &snapshot); err != nil {
				return Checkout{}, err
			}
			snapshot[shopDaypassCheckoutKey], err = json.Marshal(card)
			if err != nil {
				return Checkout{}, err
			}
			raw, err = json.Marshal(snapshot)
			if err != nil {
				return Checkout{}, err
			}
		}
		fen := int64(math.Round(p.Price * 100))
		_, err = tx.Exec(ctx, `INSERT INTO ext_shop_checkout_intents(out_trade_no,user_id,payment_type,product_id,product_revision,sku_selection,daypass_selection,price_fen,product_snapshot) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, req.OutTradeNo, req.UserID, req.PaymentType, req.ProductID, req.ProductRevision, req.SKU, req.Daypass, fen, raw)
		return checkoutResult(p, fen), err
	})
}
func (s *ShopService) Bind(ctx context.Context, req BindRequest) (Checkout, error) {
	if !req.valid() || req.OrderID <= 0 {
		return Checkout{}, invalidRequest()
	}
	return transact(ctx, s, func(tx pgx.Tx) (Checkout, error) {
		if err := lockCheckout(ctx, tx, req.OutTradeNo); err != nil {
			return Checkout{}, err
		}
		f, err := getFulfillment(ctx, tx, req.OrderID, true)
		if err == nil {
			p, err := shopSnapshot(f)
			if err != nil {
				return Checkout{}, err
			}
			card, err := snapshotDaypassCheckout(f)
			if err != nil {
				return Checkout{}, err
			}
			var daypass *shopaction.DaypassCardSelection
			if card != nil {
				daypass = &card.DaypassCardSelection
			}
			if f.UserID != req.UserID || !checkoutMatches(p, req.CheckoutSelection) || !sameDaypass(daypass, req.Daypass) {
				return Checkout{}, checkoutConflict()
			}
			var trade string
			err = tx.QueryRow(ctx, `SELECT out_trade_no FROM ext_shop_payment_mirror WHERE order_id=$1`, req.OrderID).Scan(&trade)
			if errors.Is(err, pgx.ErrNoRows) {
				state, e := s.core.ShopState(ctx, req.OrderID)
				if e != nil {
					return Checkout{}, publicCoreError(e)
				}
				if state.UserID != req.UserID {
					return Checkout{}, checkoutConflict()
				}
				trade = state.OutTradeNo
				if e = upsertMirror(ctx, tx, state.ShopOrder, time.Now(), true); e != nil {
					return Checkout{}, e
				}
			} else if err != nil {
				return Checkout{}, err
			}
			if trade != req.OutTradeNo {
				return Checkout{}, checkoutConflict()
			}
			return checkoutResult(p, int64(math.Round(p.Price*100))), nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Checkout{}, err
		}
		in, err := loadIntent(ctx, tx, req.OutTradeNo)
		if errors.Is(err, pgx.ErrNoRows) {
			return Checkout{}, infraerrors.NotFound("SHOP_CHECKOUT_INTENT_NOT_FOUND", "商城结账预备记录不存在")
		}
		if err != nil {
			return Checkout{}, err
		}
		p, err := in.product()
		if err != nil {
			return Checkout{}, err
		}
		if !in.matches(req.CheckoutSelection, p) {
			return Checkout{}, checkoutConflict()
		}
		if err := checkProductWhitelistTx(ctx, tx, in.ProductID, in.UserID); err != nil {
			return Checkout{}, err
		}
		if err = bindIntent(ctx, tx, in, req.OrderID); err != nil {
			return Checkout{}, err
		}
		now := time.Now().UTC()
		_, err = tx.Exec(ctx, `INSERT INTO ext_shop_payment_mirror(order_id,out_trade_no,user_id,payment_type,status,pay_amount,order_created_at,order_updated_at) VALUES($1,$2,$3,$4,'PENDING',$5,$6,'epoch') ON CONFLICT(order_id) DO NOTHING`, req.OrderID, in.OutTradeNo, in.UserID, in.PaymentType, float64(in.Fen)/100, now)
		return checkoutResult(p, in.Fen), err
	})
}
func bindIntent(ctx context.Context, tx pgx.Tx, in checkoutIntent, id int64) error {
	if in.BoundID != nil && *in.BoundID != id {
		return checkoutConflict()
	}
	if in.Daypass != nil && in.Daypass.CardID >= id {
		return shopDaypassCardUnavailable()
	}
	tag, err := tx.Exec(ctx, `INSERT INTO shop_fulfillments(order_id,user_id,product_id,product_snapshot) VALUES($1,$2,$3,$4) ON CONFLICT(order_id) DO NOTHING`, id, in.UserID, in.ProductID, in.Snapshot)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return checkoutConflict()
	}
	_, err = tx.Exec(ctx, `UPDATE ext_shop_checkout_intents SET bound_order_id=$2,updated_at=now() WHERE out_trade_no=$1`, in.OutTradeNo, id)
	return err
}
func (s *ShopService) project(ctx context.Context, o coreclient.ShopOrder, observed time.Time, live bool) error {
	_, err := transact(ctx, s, func(tx pgx.Tx) (bool, error) {
		if err := lockCheckout(ctx, tx, o.OutTradeNo); err != nil {
			return false, err
		}
		f, err := getFulfillment(ctx, tx, o.ID, true)
		if errors.Is(err, pgx.ErrNoRows) {
			in, e := loadIntent(ctx, tx, o.OutTradeNo)
			if errors.Is(e, pgx.ErrNoRows) {
				return false, upsertMirror(ctx, tx, o, observed, live)
			}
			if e != nil {
				return false, e
			}
			if in.UserID != o.UserID || in.PaymentType != o.PaymentType || float64(in.Fen)/100 != o.PayAmount {
				return false, checkoutConflict()
			}
			if err = bindIntent(ctx, tx, in, o.ID); err != nil {
				return false, err
			}
			f, err = getFulfillment(ctx, tx, o.ID, true)
		}
		if err != nil {
			return false, err
		}
		if err := upsertMirror(ctx, tx, o, observed, live); err != nil {
			return false, err
		}
		var current coreclient.ShopOrder
		if err := tx.QueryRow(ctx, `SELECT `+mirrorColumns+` FROM ext_shop_payment_mirror m WHERE order_id=$1`, o.ID).Scan(mirrorScan(&current)...); err != nil {
			return false, err
		}
		if f.UserID != current.UserID {
			return false, checkoutConflict()
		}
		if s.paused || f.Status != ShopWaitingPayment || !shopPaidActionAllowed(&current) {
			return false, nil
		}
		next := ShopQueued
		p, err := shopSnapshot(f)
		if err == nil && p.FulfillmentMode == ShopSessionTopup {
			next = ShopWaitingInput
		}
		if _, err = tx.Exec(ctx, `UPDATE shop_fulfillments SET status=$2,revision=revision+1,updated_at=now() WHERE order_id=$1`, o.ID, next); err != nil {
			return false, err
		}
		f.Status = next
		f.Revision++
		if err = enqueueShopOrderActionTx(ctx, tx, &current, f); err != nil {
			return false, err
		}
		return true, queueShopNotification(ctx, tx, f, "paid", "feishu")
	})
	return err
}
func (s *ShopService) liveState(ctx context.Context, id int64) (coreclient.ShopState, error) {
	observed := time.Now()
	o, err := s.core.ShopState(ctx, id)
	if err != nil {
		return o, err
	}
	if err = s.project(ctx, o.ShopOrder, observed, true); err != nil {
		return o, err
	}
	return o, nil
}
