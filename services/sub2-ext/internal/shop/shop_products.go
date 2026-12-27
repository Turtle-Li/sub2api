package shop

import (
	"encoding/json"
	"github.com/Turtle-Li/sub2-ext/internal/shopaction"
	infraerrors "github.com/Turtle-Li/sub2-ext/internal/shoperrors"
	"math"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

func shopProductDTO(p *productRow) ShopProduct {
	var actions []shopaction.Binding
	if len(p.PaymentActions) > 0 && json.Unmarshal(p.PaymentActions, &actions) != nil {
		actions = []shopaction.Binding{{}}
	}
	var catalog shopSKUConfig
	if len(p.SkuConfig) > 0 && json.Unmarshal(p.SkuConfig, &catalog) != nil {
		catalog.SKUs = []ShopSKU{{ID: "invalid-catalog"}}
	}
	var delivery *ShopDeliveryConfig
	if len(p.DeliveryConfig) > 0 && json.Unmarshal(p.DeliveryConfig, &delivery) != nil {
		delivery = nil
	}
	var allowedUserIDs *[]int64
	if len(p.AllowedUserIDsCol) > 0 {
		ids := slices.Clone(p.AllowedUserIDsCol)
		allowedUserIDs = &ids
	}
	return ShopProduct{ID: p.ID, Name: p.Name, Category: p.Category, Summary: p.Summary, Description: p.Description, Price: float64(p.PriceFen) / 100, Currency: "CNY", DurationValue: p.DurationValue, DurationUnit: p.DurationUnit, FulfillmentMode: p.FulfillmentMode, InputFormat: p.InputFormat, InputURL: p.InputURL, InputInstructions: p.InputInstructions, GuideKey: p.GuideKey, Enabled: p.Enabled, SortOrder: p.SortOrder, Revision: p.Revision, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, PaymentActions: actions, AutomaticFulfillment: len(actions) > 0, SKUs: catalog.SKUs, DefaultSKUID: catalog.DefaultSKUID, DeliveryConfig: delivery, AllowedUserIDs: allowedUserIDs}
}

func shopProductAllowedForUser(p ShopProduct, userID int64) bool {
	if p.AllowedUserIDs == nil || len(*p.AllowedUserIDs) == 0 {
		return true
	}
	if userID <= 0 {
		return false
	}
	return slices.Contains(*p.AllowedUserIDs, userID)
}

func normalizeShopAllowedUserIDs(p *ShopProduct) error {
	if p.AllowedUserIDs == nil {
		return nil
	}
	raw := *p.AllowedUserIDs
	if len(raw) > 1000 {
		return infraerrors.BadRequest("SHOP_PRODUCT_WHITELIST_INVALID", "白名单用户数量不能超过 1000")
	}
	cleaned := make([]int64, 0, len(raw))
	for _, uid := range raw {
		if uid <= 0 {
			return infraerrors.BadRequest("SHOP_PRODUCT_WHITELIST_INVALID", "白名单用户 ID 必须为正整数")
		}
		cleaned = append(cleaned, uid)
	}
	slices.Sort(cleaned)
	cleaned = slices.Compact(cleaned)
	p.AllowedUserIDs = &cleaned
	return nil
}

func normalizeShopProduct(p *ShopProduct) (int64, error) {
	p.Name = strings.TrimSpace(p.Name)
	p.Category = strings.TrimSpace(p.Category)
	if p.DurationValue == 0 {
		p.DurationValue = 1
	}
	if p.DurationUnit == "" {
		p.DurationUnit = "month"
	}
	if p.InputFormat == "" {
		p.InputFormat = "session_json"
	}
	if p.InputURL == "" && p.InputFormat == "session_json" {
		p.InputURL = "https://chatgpt.com/api/auth/session"
	}
	p.Currency = "CNY"
	valid := utf8.ValidString(p.Name+p.Category+p.Summary+p.Description+p.InputInstructions) && !strings.ContainsRune(p.Name+p.Category+p.Summary+p.Description+p.InputInstructions+p.InputURL, 0)
	valid = valid && p.Name != "" && utf8.RuneCountInString(p.Name) <= 160 && utf8.RuneCountInString(p.Category) <= 80 && utf8.RuneCountInString(p.Summary) <= 600 && len(p.Description) <= 128*1024 && len(p.InputInstructions) <= 16*1024
	valid = valid && p.DurationValue > 0 && p.DurationValue <= 3650 && (p.DurationUnit == "month" || p.DurationUnit == "day" || p.DurationUnit == "year")
	valid = valid && (p.FulfillmentMode == ShopSessionTopup || p.FulfillmentMode == ShopAccountDelivery) && (p.InputFormat == "session_json" || p.InputFormat == "text") && (p.GuideKey == "" || p.GuideKey == "chatgpt-plus-account" || p.GuideKey == ShopDaypassGuide)
	valid = valid && !math.IsNaN(p.Price) && !math.IsInf(p.Price, 0) && p.Price >= 0 && p.Price <= 1000000 && math.Abs(p.Price*100-math.Round(p.Price*100)) < 0.000001 && (!p.Enabled || p.Price > 0)
	if p.InputURL != "" {
		u, err := url.Parse(p.InputURL)
		valid = valid && err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && len(p.InputURL) <= 2048
	}
	if !valid {
		return 0, infraerrors.BadRequest("SHOP_PRODUCT_INVALID", "请检查商品名称、价格、期限和交付配置")
	}
	return int64(math.Round(p.Price * 100)), nil
}
