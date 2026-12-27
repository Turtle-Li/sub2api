package shop

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestShopProductWhitelistUnit(t *testing.T) {
	open := ShopProduct{ID: 1}
	require.True(t, shopProductAllowedForUser(open, 9))
	require.True(t, shopProductAllowedForUser(open, 88))

	empty := []int64{}
	openEmpty := ShopProduct{ID: 2, AllowedUserIDs: &empty}
	require.True(t, shopProductAllowedForUser(openEmpty, 88))

	only9 := []int64{9}
	restricted := ShopProduct{ID: 3, AllowedUserIDs: &only9}
	require.True(t, shopProductAllowedForUser(restricted, 9))
	require.False(t, shopProductAllowedForUser(restricted, 88))
	require.False(t, shopProductAllowedForUser(restricted, 0))

	pub := publicShopProduct(restricted)
	require.Nil(t, pub.AllowedUserIDs)

	dup := []int64{42, 9, 42, 1}
	p := ShopProduct{AllowedUserIDs: &dup}
	require.NoError(t, normalizeShopAllowedUserIDs(&p))
	require.NotNil(t, p.AllowedUserIDs)
	require.Equal(t, []int64{1, 9, 42}, *p.AllowedUserIDs)

	bad := []int64{9, 0}
	require.Error(t, normalizeShopAllowedUserIDs(&ShopProduct{AllowedUserIDs: &bad}))

	var nilP ShopProduct
	require.NoError(t, normalizeShopAllowedUserIDs(&nilP))
	require.Nil(t, nilP.AllowedUserIDs)
}

func TestShopProductWhitelistPG(t *testing.T) {
	s, _, r := newPGFixture(t)
	ctx := context.Background()

	openProd, err := s.SaveProduct(ctx, 0, ShopProduct{
		Name: "Open Product", Category: "ChatGPT", Price: 100, DurationValue: 1, DurationUnit: "month",
		FulfillmentMode: ShopAccountDelivery, InputFormat: "text", Enabled: true, SortOrder: 10,
	})
	require.NoError(t, err)

	allow9 := []int64{9}
	restrictedProd, err := s.SaveProduct(ctx, 0, ShopProduct{
		Name: "DeepSeek Allowlist Product", Category: "DeepSeek", Price: 6, DurationValue: 1, DurationUnit: "day",
		FulfillmentMode: ShopAccountDelivery, InputFormat: "text", Enabled: true, SortOrder: 20,
		AllowedUserIDs: &allow9,
	})
	require.NoError(t, err)
	require.NotNil(t, restrictedProd.AllowedUserIDs)
	require.Equal(t, []int64{9}, *restrictedProd.AllowedUserIDs)

	// Admin catalog always sees both products including allowlist metadata.
	code, body := signCall(t, r, "GET", "/api/v1/admin/shop/products", "admin", 1, nil)
	require.Equal(t, 200, code, string(body))
	var adminList struct {
		Data []ShopProduct `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &adminList))
	require.Len(t, adminList.Data, 2)
	require.NotNil(t, adminList.Data[1].AllowedUserIDs)
	require.Equal(t, []int64{9}, *adminList.Data[1].AllowedUserIDs)

	// Allowed buyer (uid=9) sees both products, without leaking allowed_user_ids.
	code, body = signCall(t, r, "GET", "/api/v1/shop/products", "user", 9, nil)
	require.Equal(t, 200, code, string(body))
	require.NotContains(t, string(body), "allowed_user_ids")
	var list9 struct {
		Data []ShopProduct `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &list9))
	require.Len(t, list9.Data, 2)

	code, body = signCall(t, r, "GET", fmt.Sprintf("/api/v1/shop/products/%d", restrictedProd.ID), "user", 9, nil)
	require.Equal(t, 200, code, string(body))
	require.NotContains(t, string(body), "allowed_user_ids")

	// Non-whitelisted buyer (uid=88) sees only openProd and gets 404 on restrictedProd.
	code, body = signCall(t, r, "GET", "/api/v1/shop/products", "user", 88, nil)
	require.Equal(t, 200, code, string(body))
	var list88 struct {
		Data []ShopProduct `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &list88))
	require.Len(t, list88.Data, 1)
	require.Equal(t, openProd.ID, list88.Data[0].ID)

	code, body = signCall(t, r, "GET", fmt.Sprintf("/api/v1/shop/products/%d", restrictedProd.ID), "user", 88, nil)
	require.Equal(t, 404, code, string(body))
	require.Contains(t, string(body), "SHOP_PRODUCT_NOT_FOUND")

	code, body = signCall(t, r, "GET", fmt.Sprintf("/api/v1/shop/products/%d/daypass-cards", restrictedProd.ID), "user", 88, nil)
	require.Equal(t, 404, code, string(body))
	require.Contains(t, string(body), "SHOP_PRODUCT_NOT_FOUND")

	// Direct checkout prepare by non-whitelisted buyer is rejected with 403.
	prepDenyBody, _ := json.Marshal(PrepareRequest{
		CheckoutSelection: CheckoutSelection{
			OutTradeNo: "sub2_shop_deny_88", UserID: 88, ProductID: restrictedProd.ID,
			ProductRevision: restrictedProd.Revision, SKU: &ShopSKUSelection{},
		},
		PaymentType: "alipay",
	})
	code, body = signCall(t, r, "POST", "/ext-internal/v1/shop/checkout/prepare", "", 0, prepDenyBody)
	require.Equal(t, 403, code, string(body))
	require.Contains(t, string(body), "SHOP_PRODUCT_NOT_ALLOWED")

	// Allowed buyer (uid=9) completes prepare + bind, and snapshot omits allowed_user_ids.
	prepAllowBody, _ := json.Marshal(PrepareRequest{
		CheckoutSelection: CheckoutSelection{
			OutTradeNo: "sub2_shop_allow_9", UserID: 9, ProductID: restrictedProd.ID,
			ProductRevision: restrictedProd.Revision, SKU: &ShopSKUSelection{},
		},
		PaymentType: "alipay",
	})
	code, body = signCall(t, r, "POST", "/ext-internal/v1/shop/checkout/prepare", "", 0, prepAllowBody)
	require.Equal(t, 200, code, string(body))

	var snapRaw string
	require.NoError(t, s.db.QueryRow(ctx, `SELECT product_snapshot::text FROM ext_shop_checkout_intents WHERE out_trade_no='sub2_shop_allow_9'`).Scan(&snapRaw))
	require.NotContains(t, snapRaw, "allowed_user_ids")

	bindAllowBody, _ := json.Marshal(BindRequest{
		CheckoutSelection: CheckoutSelection{
			OutTradeNo: "sub2_shop_allow_9", UserID: 9, ProductID: restrictedProd.ID,
			ProductRevision: restrictedProd.Revision, SKU: &ShopSKUSelection{},
		},
		OrderID: 9001,
	})
	code, body = signCall(t, r, "POST", "/ext-internal/v1/shop/checkout/bind", "", 0, bindAllowBody)
	require.Equal(t, 200, code, string(body))

	// Pre-staged unbound intent cannot bypass a newly added whitelist on replay or bind.
	prepOpenBody, _ := json.Marshal(PrepareRequest{
		CheckoutSelection: CheckoutSelection{
			OutTradeNo: "sub2_shop_prestage_88", UserID: 88, ProductID: openProd.ID,
			ProductRevision: openProd.Revision, SKU: &ShopSKUSelection{},
		},
		PaymentType: "wxpay",
	})
	code, body = signCall(t, r, "POST", "/ext-internal/v1/shop/checkout/prepare", "", 0, prepOpenBody)
	require.Equal(t, 200, code, string(body))

	_, err = s.db.Exec(ctx, `UPDATE shop_products SET allowed_user_ids=ARRAY[9]::bigint[] WHERE id=$1`, openProd.ID)
	require.NoError(t, err)

	code, body = signCall(t, r, "POST", "/ext-internal/v1/shop/checkout/prepare", "", 0, prepOpenBody)
	require.Equal(t, 403, code, string(body))
	require.Contains(t, string(body), "SHOP_PRODUCT_NOT_ALLOWED")

	bindPrestageBody, _ := json.Marshal(BindRequest{
		CheckoutSelection: CheckoutSelection{
			OutTradeNo: "sub2_shop_prestage_88", UserID: 88, ProductID: openProd.ID,
			ProductRevision: openProd.Revision, SKU: &ShopSKUSelection{},
		},
		OrderID: 9002,
	})
	code, body = signCall(t, r, "POST", "/ext-internal/v1/shop/checkout/bind", "", 0, bindPrestageBody)
	require.Equal(t, 403, code, string(body))
	require.Contains(t, string(body), "SHOP_PRODUCT_NOT_ALLOWED")

	// Legacy admin PUT omitting allowed_user_ids preserves existing whitelist.
	legacyUpdate, _ := json.Marshal(map[string]any{
		"name": "DeepSeek Allowlist Updated", "category": "DeepSeek", "price": 8,
		"duration_value": 1, "duration_unit": "day", "fulfillment_mode": "account_delivery",
		"input_format": "text", "enabled": true, "sort_order": 20, "revision": restrictedProd.Revision,
	})
	code, body = signCall(t, r, "PUT", fmt.Sprintf("/api/v1/admin/shop/products/%d", restrictedProd.ID), "admin", 1, legacyUpdate)
	require.Equal(t, 200, code, string(body))
	var updatedResp struct {
		Data ShopProduct `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &updatedResp))
	require.NotNil(t, updatedResp.Data.AllowedUserIDs)
	require.Equal(t, []int64{9}, *updatedResp.Data.AllowedUserIDs)

	// Explicit empty array clears whitelist and reopens product to all buyers.
	clearUpdate, _ := json.Marshal(map[string]any{
		"name": "DeepSeek Reopened", "category": "DeepSeek", "price": 8,
		"duration_value": 1, "duration_unit": "day", "fulfillment_mode": "account_delivery",
		"input_format": "text", "enabled": true, "sort_order": 20, "revision": updatedResp.Data.Revision,
		"allowed_user_ids": []int64{},
	})
	code, body = signCall(t, r, "PUT", fmt.Sprintf("/api/v1/admin/shop/products/%d", restrictedProd.ID), "admin", 1, clearUpdate)
	require.Equal(t, 200, code, string(body))
	var clearedResp struct {
		Data ShopProduct `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &clearedResp))
	require.Nil(t, clearedResp.Data.AllowedUserIDs)

	code, body = signCall(t, r, "GET", fmt.Sprintf("/api/v1/shop/products/%d", restrictedProd.ID), "user", 88, nil)
	require.Equal(t, 200, code, string(body))
}
