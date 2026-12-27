package shop

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Turtle-Li/sub2-ext/internal/shopaction"
	infraerrors "github.com/Turtle-Li/sub2-ext/internal/shoperrors"
	"slices"
)

const (
	shopDaypassCheckoutKey = "daypass_checkout"
	shopLegacyCardBatch    = 128
)

type ShopDaypassCheckout struct {
	shopaction.DaypassCardSelection
	KeySuffix string `json:"key_suffix,omitempty"`
}

type ShopDaypassCards struct {
	ServerTime int64             `json:"server_time"`
	Cards      []ShopDaypassCard `json:"cards"`
}

func snapshotDaypassCheckout(f *fulfillment) (*ShopDaypassCheckout, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(f.ProductSnapshot, &object); err != nil {
		return nil, infraerrors.Conflict("SHOP_SNAPSHOT_INVALID", "订单续费快照异常，请联系客服")
	}
	raw, ok := object[shopDaypassCheckoutKey]
	if !ok {
		return nil, nil
	}
	var checkout ShopDaypassCheckout
	if json.Unmarshal(raw, &checkout) != nil || !checkout.Valid() ||
		(checkout.Action == shopaction.DaypassNewCard && checkout.KeySuffix != "") ||
		(checkout.Action == shopaction.DaypassRenewCard && (!shopKeySuffix.MatchString(checkout.KeySuffix) || checkout.CardID >= f.OrderID)) {
		return nil, infraerrors.Conflict("SHOP_SNAPSHOT_INVALID", "订单续费快照异常，请联系客服")
	}
	return &checkout, nil
}

func (s *ShopService) daypassCardsAdapter(p ShopProduct) (shopDaypassGateway, error) {
	if !nativeShopProduct(p) || p.ID != s.daypassCfg.ProductID {
		return nil, infraerrors.BadRequest("SHOP_DAYPASS_PRODUCT_REQUIRED", "该商品不支持选卡")
	}
	a, err := s.actionAdapter(p.PaymentActions[0])
	adapter, ok := a.(*shopDaypassAdapter)
	if err != nil || !ok {
		return nil, shopDaypassCardsUnavailable()
	}
	return adapter.gateway, nil
}

func shopDaypassCardsUnavailable() error {
	return infraerrors.ServiceUnavailable("SHOP_DAYPASS_CARDS_UNAVAILABLE", "暂时无法读取 DeepSeek 卡片，请稍后重试")
}

func shopDaypassCardUnavailable() error {
	return infraerrors.Conflict("SHOP_DAYPASS_CARD_UNAVAILABLE", "这张卡已无法续费，请重新选卡")
}

func (s *ShopService) BuyerDaypassCards(ctx context.Context, userID, productID int64) (*ShopDaypassCards, error) {
	p, err := s.checkoutProduct(ctx, productID)
	if err != nil {
		return nil, err
	}
	if !shopProductAllowedForUser(*p, userID) {
		return nil, infraerrors.NotFound("SHOP_PRODUCT_NOT_FOUND", "商品不存在或已下架")
	}
	gateway, err := s.daypassCardsAdapter(*p)
	if err != nil {
		return nil, err
	}
	result := &ShopDaypassCards{Cards: make([]ShopDaypassCard, 0)}
	cardIndexes := make(map[int64]int)
	legacyTerms := make(map[int64]int)
	lastOrders := make(map[int64]int64)
	var before int64
	for {
		rows, err := matchingDaypassActions(ctx, s.db, shopCardSource{userID, productID}, 0, before)
		if err != nil {
			return nil, fmt.Errorf("load buyer card proofs: %w", err)
		}
		query := shopDaypassCardQuery{UserID: userID, IncludeBound: before == 0}
		for _, row := range rows {
			if days, verified := shopLegacyCardProof(row, productID); verified {
				query.LegacyOrders = append(query.LegacyOrders, row.OrderID)
				legacyTerms[row.OrderID] = days
			}
		}
		if query.IncludeBound || len(query.LegacyOrders) != 0 {
			list, err := gateway.BuyerCards(ctx, query)
			if err != nil {
				return nil, shopDaypassCardsUnavailable()
			}
			result.ServerTime = list.ServerTime
			for _, card := range list.Cards {
				if i, exists := cardIndexes[card.CardID]; exists {
					result.Cards[i] = card.ShopDaypassCard
				} else {
					cardIndexes[card.CardID] = len(result.Cards)
					result.Cards = append(result.Cards, card.ShopDaypassCard)
				}
				lastOrders[card.CardID] = card.LastOrderID
			}
		}
		if len(rows) < shopLegacyCardBatch {
			break
		}
		before = rows[len(rows)-1].OrderID
	}
	for i := range result.Cards {
		if days := legacyTerms[lastOrders[result.Cards[i].CardID]]; days != 0 {
			result.Cards[i].LastDays = days
		}
	}
	slices.SortFunc(result.Cards, compareShopDaypassCards)
	return result, nil
}

func compareShopDaypassCards(a, b ShopDaypassCard) int {
	// Alphabetically active, expired, scheduled is not presentation order.
	statusOrder := map[string]int{"active": 0, "scheduled": 1, "expired": 2}
	if order := cmp.Compare(statusOrder[a.Status], statusOrder[b.Status]); order != 0 {
		return order
	}
	switch a.Status {
	case "active":
		if order := cmp.Compare(a.ExpiresAt, b.ExpiresAt); order != 0 {
			return order
		}
	case "scheduled":
		if order := cmp.Compare(a.NextStartsAt, b.NextStartsAt); order != 0 {
			return order
		}
	default:
		if order := cmp.Compare(b.ExpiresAt, a.ExpiresAt); order != 0 {
			return order
		}
	}
	return cmp.Compare(a.CardID, b.CardID)
}

func (s *ShopService) resolveDaypassCheckout(ctx context.Context, q querier, p ShopProduct, req CheckoutSelection) (*ShopDaypassCheckout, error) {
	if !nativeShopProduct(p) {
		if req.Daypass != nil {
			return nil, infraerrors.BadRequest("SHOP_DAYPASS_PRODUCT_REQUIRED", "该商品不支持选卡")
		}
		return nil, nil
	}
	if req.Daypass == nil || !req.Daypass.Valid() {
		return nil, infraerrors.BadRequest("SHOP_DAYPASS_SELECTION_REQUIRED", "请选择续费或另购；续费时需选一张卡")
	}
	gateway, err := s.daypassCardsAdapter(p)
	if err != nil {
		return nil, err
	}
	if err := gateway.ReadyCards(ctx, p.DurationValue); err != nil {
		return nil, shopDaypassCardsUnavailable()
	}
	checkout := &ShopDaypassCheckout{DaypassCardSelection: *req.Daypass}
	query := shopDaypassCardQuery{UserID: req.UserID, CardID: checkout.CardID}
	if checkout.CardID != 0 {
		proof, err := lookupShopLegacyCardProof(ctx, q, shopCardSource{req.UserID, p.ID}, checkout.CardID)
		if err != nil {
			return nil, err
		}
		if proof {
			query.LegacyOrders = []int64{checkout.CardID}
		}
	}
	list, err := gateway.BuyerCards(ctx, query)
	if checkout.CardID != 0 && errors.Is(err, errShopDaypassCard) {
		return nil, shopDaypassCardUnavailable()
	}
	if err != nil {
		return nil, shopDaypassCardsUnavailable()
	}
	if checkout.CardID != 0 {
		if len(list.Cards) != 1 || list.Cards[0].CardID != checkout.CardID {
			return nil, shopDaypassCardUnavailable()
		}
		checkout.KeySuffix = list.Cards[0].KeySuffix
	}
	return checkout, nil
}

type shopCardSource struct{ userID, productID int64 }

func shopLegacyCardProof(row *actionRow, productID int64) (int, bool) {
	snapshot, err := decodeShopAction(row)
	if err != nil || snapshot.Binding.Adapter != shopaction.Native ||
		snapshot.Request.Order.ProductID != productID || snapshot.DaypassBuyer != nil {
		return 0, false
	}
	return shopNativeSKU(snapshot.Request.Params).selection().DurationDays, true
}

func matchingDaypassActions(ctx context.Context, q querier, scope shopCardSource, exact, before int64) ([]*actionRow, error) {
	rows, err := q.Query(ctx, `SELECT `+actionColumns+` FROM shop_order_actions a JOIN shop_fulfillments f USING(order_id) JOIN ext_shop_payment_mirror m USING(order_id) WHERE a.status='SUCCEEDED' AND m.status='COMPLETED' AND f.product_id=$1 AND f.user_id=$2 AND m.user_id=$2 AND ($3::bigint=0 OR a.order_id=$3) AND ($4::bigint=0 OR a.order_id<$4) ORDER BY a.order_id DESC LIMIT $5`, scope.productID, scope.userID, exact, before, shopLegacyCardBatch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*actionRow{}
	for rows.Next() {
		a, e := scanAction(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func lookupShopLegacyCardProof(ctx context.Context, q querier, scope shopCardSource, cardID int64) (bool, error) {
	rows, err := matchingDaypassActions(ctx, q, scope, cardID, 0)
	if err != nil || len(rows) != 1 {
		return false, err
	}
	_, ok := shopLegacyCardProof(rows[0], scope.productID)
	return ok, nil
}
