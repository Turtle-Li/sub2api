package shop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/shopaction"
	"github.com/jackc/pgx/v5"
	"math"
	"strings"
	"time"
	"unicode"
)

func enqueueShopOrderActionTx(ctx context.Context, client pgx.Tx, o *coreclient.ShopOrder, f *fulfillment) error {
	p, snapshotErr := shopSnapshot(f)
	if snapshotErr == nil && !shopAutomaticFulfillment(p) {
		return nil
	}
	identity := sha256.Sum256([]byte(fmt.Sprintf("%s\n%s\n%d\nprimary-delivery", shopDaypassInstance, shopaction.Paid, o.ID)))
	key := "act_" + hex.EncodeToString(identity[:20])
	paid := time.Now().UTC()
	state, kind := shopaction.Pending, ""
	if o.PaidAt != nil {
		paid = o.PaidAt.UTC()
	} else {
		state, kind = shopaction.Review, "PAID_TIME_INVALID"
	}
	snapshot := shopaction.Snapshot{Request: shopaction.Request{Version: shopaction.PaidRequestVersion, Event: shopaction.Paid, ActionID: key, Source: shopDaypassInstance,
		Order: shopaction.Order{ID: o.ID, ProductID: f.ProductID, AmountFen: int64(math.Round(o.PayAmount * 100)), Currency: "CNY", PaidAt: paid}}}
	if p.SKUID != "" && len(p.SKUs) == 1 && p.SKUs[0].ID == p.SKUID {
		sku := p.SKUs[0]
		snapshot.Request.Order.SKU = &shopaction.SKU{ID: sku.ID, Attributes: sku.Attributes, DurationValue: sku.DurationValue, DurationUnit: sku.DurationUnit, Concurrency: sku.Concurrency}
	}
	if snapshotErr != nil || len(p.PaymentActions) != 1 || p.FulfillmentMode != ShopAccountDelivery {
		state, kind = shopaction.Review, "SNAPSHOT_INVALID"
	} else {
		snapshot.Binding = p.PaymentActions[0]
		if !validateActionSnapshot(snapshot.Binding) || snapshot.Binding.Adapter == shopaction.Native && (!validShopDaypassProduct(p) || snapshot.Request.Order.AmountFen != shopProductSKU(p).priceFen()) {
			state, kind = shopaction.Review, "ACTION_INVALID"
			snapshot.Binding.Params = json.RawMessage(`{}`)
		}
		snapshot.Request.Params = snapshot.Binding.Params
	}
	if state == shopaction.Pending && snapshot.Binding.Adapter == shopaction.Native {
		if o.UserID <= 0 || o.UserID > math.MaxInt32 || f.UserID != o.UserID {
			state, kind = shopaction.Review, "ACTION_INVALID"
		} else {
			card, err := snapshotDaypassCheckout(f)
			if err != nil {
				state, kind = shopaction.Review, "DAYPASS_SELECTION_INVALID"
			} else {
				buyer, err := snapshotDaypassBuyer(ctx, client, o, f, card)
				if err != nil {
					return err
				}
				snapshot.Request.Version, snapshot.DaypassBuyer = shopaction.DaypassPaidRequestVersion, buyer
				if card != nil {
					snapshot.Request.Version = shopaction.DaypassCardRequestVersion
				}
			}
		}
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		state, kind = shopaction.Review, "ACTION_INVALID"
		snapshot.Binding = shopaction.Binding{}
		snapshot.Request.Params = nil
		raw, _ = json.Marshal(snapshot)
	}
	digest := sha256.Sum256(raw)
	tag, err := client.Exec(ctx, `INSERT INTO shop_order_actions(order_id,action_key,snapshot,snapshot_hash,deadline_at,status,error_kind) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(order_id) DO NOTHING`, o.ID, key, string(raw), hex.EncodeToString(digest[:]), paid.Add(24*time.Hour), state, kind)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if state == shopaction.Review {
		return queueShopNotification(ctx, client, f, "action_review", "feishu")
	}
	return nil
}

func snapshotDaypassBuyer(ctx context.Context, client pgx.Tx, order *coreclient.ShopOrder, fulfillment *fulfillment, card *ShopDaypassCheckout) (*shopaction.DaypassBuyer, error) {
	buyer := &shopaction.DaypassBuyer{UserID: order.UserID}
	// The numeric ID is authoritative. The optional display name never
	// participates in the lookup and must fit the receiver's safe text format.
	buyer.Username = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, order.UserName))
	runes := []rune(buyer.Username)
	if len(runes) > 64 {
		buyer.Username = string(runes[:64])
	}
	if card != nil {
		buyer.Card = &card.DaypassCardSelection
		if card.CardID != 0 {
			proof, err := lookupShopLegacyCardProof(ctx, client, shopCardSource{order.UserID, fulfillment.ProductID}, card.CardID)
			if err != nil {
				return nil, err
			}
			if proof {
				buyer.PriorOrderID = card.CardID
			}
		}
		return buyer, nil
	}

	rows, err := matchingDaypassActions(ctx, client, shopCardSource{order.UserID, fulfillment.ProductID}, 0, order.ID)
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		if _, ok := shopLegacyCardProof(rows[0], fulfillment.ProductID); ok {
			buyer.PriorOrderID = rows[0].OrderID
		}
	}
	return buyer, nil
}
