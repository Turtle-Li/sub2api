package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

// PaymentHandler handles user-facing payment requests.
type PaymentHandler struct {
	paymentService *service.PaymentService
	configService  *service.PaymentConfigService
}

// NewPaymentHandler creates a new PaymentHandler.
func NewPaymentHandler(paymentService *service.PaymentService, configService *service.PaymentConfigService) *PaymentHandler {
	return &PaymentHandler{
		paymentService: paymentService,
		configService:  configService,
	}
}

// GetPaymentConfig returns the payment system configuration.
// GET /api/v1/payment/config
func (h *PaymentHandler) GetPaymentConfig(c *gin.Context) {
	subject, ok := requireAuth(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	cfg, err := h.configService.GetPaymentConfig(ctx)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if cfg.RechargeOptionsInvalid {
		response.ErrorFrom(c, service.ErrPurchaseRulesUnavailable)
		return
	}
	rechargeOptions, err := h.configService.CustomerRechargeOptionsForUser(ctx, subject.UserID, cfg.RechargeOptions)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	cfg.RechargeOptions = rechargeOptions
	if err := h.paymentService.ApplyUnifiedPaymentPresentation(ctx, cfg, nil); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, publicPaymentConfigProjection(cfg))
}

// publicPaymentConfigProjection preserves the established customer config
// shape while keeping payment configuration serialization in one explicit
// user-facing boundary.
func publicPaymentConfigProjection(cfg *service.PaymentConfig) map[string]any {
	if cfg == nil {
		return map[string]any{}
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		return map[string]any{}
	}
	var projected map[string]any
	if err := json.Unmarshal(encoded, &projected); err != nil {
		return map[string]any{}
	}
	return projected
}

// GetPlans returns subscription plans available for sale.
// GET /api/v1/payment/plans
func (h *PaymentHandler) GetPlans(c *gin.Context) {
	subject, ok := requireAuth(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	catalog, err := h.configService.CustomerPaymentCatalogForUser(ctx, subject.UserID, nil)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	// Enrich plans with group platform for frontend color coding
	type planWithPlatform struct {
		ID                   int64                                    `json:"id"`
		GroupID              int64                                    `json:"group_id"`
		GroupPlatform        string                                   `json:"group_platform"`
		GroupName            string                                   `json:"group_name"`
		RateMultiplier       float64                                  `json:"rate_multiplier"`
		PeakRateEnabled      bool                                     `json:"peak_rate_enabled"`
		PeakStart            string                                   `json:"peak_start"`
		PeakEnd              string                                   `json:"peak_end"`
		PeakRateMultiplier   float64                                  `json:"peak_rate_multiplier"`
		Name                 string                                   `json:"name"`
		Description          string                                   `json:"description"`
		Price                float64                                  `json:"price"`
		OriginalPrice        *float64                                 `json:"original_price,omitempty"`
		Currency             string                                   `json:"currency,omitempty"`
		ValidityDays         int                                      `json:"validity_days"`
		ValidityUnit         string                                   `json:"validity_unit"`
		Features             string                                   `json:"features"`
		ProductName          string                                   `json:"product_name"`
		Entitlements         service.PlanEntitlements                 `json:"entitlements"`
		DiscountPercent      float64                                  `json:"discount_percent"`
		PeriodLabel          string                                   `json:"period_label"`
		ForSale              bool                                     `json:"for_sale"`
		SortOrder            int                                      `json:"sort_order"`
		Eligibility          service.PurchaseEligibility              `json:"eligibility"`
		ResetCardEligibility service.ResetCardEligibility             `json:"reset_card_eligibility"`
		ResetCardTier        *service.SubscriptionResetCardTierPolicy `json:"reset_card_tier,omitempty"`
	}
	plans := make([]*dbent.SubscriptionPlan, 0, len(catalog.Plans))
	for _, candidate := range catalog.Plans {
		plans = append(plans, candidate.Plan())
	}
	groupInfo := h.configService.GetGroupInfoMap(ctx, plans)
	result := make([]planWithPlatform, 0, len(catalog.Plans))
	for _, candidate := range catalog.Plans {
		p := candidate.Plan()
		gi := groupInfo[p.GroupID]
		result = append(result, planWithPlatform{
			ID: int64(p.ID), GroupID: p.GroupID,
			GroupPlatform: gi.Platform, GroupName: gi.I18n.LocalizeName(c.GetHeader("Accept-Language"), gi.Name),
			RateMultiplier: gi.RateMultiplier, PeakRateEnabled: gi.PeakRateEnabled,
			PeakStart: gi.PeakStart, PeakEnd: gi.PeakEnd, PeakRateMultiplier: gi.PeakRateMultiplier,
			Name: p.Name, Description: p.Description, Price: p.Price, OriginalPrice: p.OriginalPrice,
			Currency:     p.Currency,
			ValidityDays: p.ValidityDays, ValidityUnit: p.ValidityUnit, Features: p.Features,
			ProductName: p.ProductName, Entitlements: candidate.Entitlements,
			DiscountPercent: service.PlanDiscountPercent(p.Price, p.OriginalPrice),
			PeriodLabel:     service.PlanPeriodLabel(p.ValidityDays, p.ValidityUnit),
			ForSale:         p.ForSale, SortOrder: p.SortOrder,
			Eligibility: candidate.Eligibility, ResetCardEligibility: candidate.ResetCardEligibility,
			ResetCardTier: candidate.ResetCardTier,
		})
	}
	response.Success(c, result)
}

// GetCheckoutInfo returns all data the payment page needs in a single call:
// payment methods with limits, subscription plans, and configuration.
// GET /api/v1/payment/checkout-info
func (h *PaymentHandler) GetCheckoutInfo(c *gin.Context) {
	ctx := c.Request.Context()
	subject, ok := requireAuth(c)
	if !ok {
		return
	}

	// Fetch limits (methods + global range)
	limitsResp, err := h.configService.GetAvailableMethodLimits(ctx)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	// Fetch payment config
	cfg, err := h.configService.GetPaymentConfig(ctx)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if err := h.paymentService.ApplyUnifiedPaymentPresentation(ctx, cfg, limitsResp); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if cfg.RechargeOptionsInvalid {
		response.ErrorFrom(c, service.ErrPurchaseRulesUnavailable)
		return
	}
	catalog, err := h.configService.CustomerPaymentCatalogForUser(ctx, subject.UserID, cfg.RechargeOptions)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	alipayMobilePrecreateDeepLink := false
	if cfg.AlipayMobilePrecreateDeepLink {
		alipayMobilePrecreateDeepLink, err = h.configService.UsesOfficialAlipayVisibleMethod(ctx)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
	}

	// Fetch customer-visible plans with group info. The catalog also evaluates
	// recharge eligibility from the same cumulative-recharge read.
	plans := make([]*dbent.SubscriptionPlan, 0, len(catalog.Plans))
	for _, candidate := range catalog.Plans {
		plans = append(plans, candidate.Plan())
	}
	groupInfo := h.configService.GetGroupInfoMap(ctx, plans)
	planList := make([]checkoutPlan, 0, len(catalog.Plans))
	for _, candidate := range catalog.Plans {
		p := candidate.Plan()
		gi := groupInfo[p.GroupID]
		planList = append(planList, checkoutPlan{
			ID: int64(p.ID), GroupID: p.GroupID,
			GroupPlatform: gi.Platform, GroupName: gi.I18n.LocalizeName(c.GetHeader("Accept-Language"), gi.Name),
			RateMultiplier:  gi.RateMultiplier,
			PeakRateEnabled: gi.PeakRateEnabled, PeakStart: gi.PeakStart,
			PeakEnd: gi.PeakEnd, PeakRateMultiplier: gi.PeakRateMultiplier,
			DailyLimitUSD:  gi.DailyLimitUSD,
			WeeklyLimitUSD: gi.WeeklyLimitUSD, MonthlyLimitUSD: gi.MonthlyLimitUSD,
			ModelScopes: gi.ModelScopes,
			Name:        p.Name, Description: p.Description, Price: p.Price, OriginalPrice: p.OriginalPrice,
			Currency:     p.Currency,
			ValidityDays: p.ValidityDays, ValidityUnit: p.ValidityUnit, Features: parseFeatures(p.Features),
			ProductName: p.ProductName, Entitlements: candidate.Entitlements,
			DiscountPercent: service.PlanDiscountPercent(p.Price, p.OriginalPrice),
			PeriodLabel:     service.PlanPeriodLabel(p.ValidityDays, p.ValidityUnit),
			Eligibility:     candidate.Eligibility, ResetCardEligibility: candidate.ResetCardEligibility,
			ResetCardTier: candidate.ResetCardTier,
		})
	}
	publicRechargeOptions := make([]service.RechargeOption, 0, len(catalog.RechargeOptions))
	for _, candidate := range catalog.RechargeOptions {
		publicRechargeOptions = append(publicRechargeOptions, candidate.Option)
	}

	response.Success(c, checkoutInfoResponse{
		Methods:                       limitsResp.Methods,
		GlobalMin:                     limitsResp.GlobalMin,
		GlobalMax:                     limitsResp.GlobalMax,
		Plans:                         planList,
		BalanceDisabled:               cfg.BalanceDisabled,
		BalanceRechargeMultiplier:     cfg.BalanceRechargeMultiplier,
		SubscriptionUSDToCNYRate:      cfg.SubscriptionUSDToCNYRate,
		RechargeFeeRate:               cfg.RechargeFeeRate,
		RechargeBonusTiers:            cfg.RechargeBonusTiers,
		RechargeBonusMode:             cfg.RechargeBonusMode,
		RechargeBonusNotice:           cfg.RechargeBonusNotice,
		RechargeOptions:               publicRechargeOptions,
		RechargeMode:                  service.RechargeModeForConfig(cfg),
		HelpText:                      cfg.HelpText,
		HelpImageURL:                  cfg.HelpImageURL,
		Banner:                        cfg.Banner,
		StripePublishableKey:          cfg.StripePublishableKey,
		AlipayForceQRCode:             cfg.AlipayForceQRCode,
		AlipayMobilePrecreateDeepLink: alipayMobilePrecreateDeepLink,
	})
}

type checkoutInfoResponse struct {
	Methods                   map[string]service.MethodLimits `json:"methods"`
	GlobalMin                 float64                         `json:"global_min"`
	GlobalMax                 float64                         `json:"global_max"`
	Plans                     []checkoutPlan                  `json:"plans"`
	BalanceDisabled           bool                            `json:"balance_disabled"`
	BalanceRechargeMultiplier float64                         `json:"balance_recharge_multiplier"`
	SubscriptionUSDToCNYRate  float64                         `json:"subscription_usd_to_cny_rate"`
	RechargeFeeRate           float64                         `json:"recharge_fee_rate"`
	RechargeBonusTiers        []service.RechargeBonusTier     `json:"recharge_bonus_tiers"`
	RechargeBonusMode         string                          `json:"recharge_bonus_mode"`
	RechargeBonusNotice       string                          `json:"recharge_bonus_notice"`
	RechargeOptions           []service.RechargeOption        `json:"recharge_options"`
	// RechargeMode is "fixed" when the server only accepts the tiers above, and
	// "custom" when any amount inside the min/max range is accepted. Clients
	// must not infer this from an empty tier list — a tier list can also be
	// empty because every tier fell outside the visible payment method limits.
	RechargeMode                  string                 `json:"recharge_mode"`
	HelpText                      string                 `json:"help_text"`
	HelpImageURL                  string                 `json:"help_image_url"`
	Banner                        *service.PaymentBanner `json:"banner,omitempty"`
	StripePublishableKey          string                 `json:"stripe_publishable_key"`
	AlipayForceQRCode             bool                   `json:"alipay_force_qrcode"`
	AlipayMobilePrecreateDeepLink bool                   `json:"alipay_mobile_precreate_deep_link"`
}

type checkoutPlan struct {
	ID                   int64                                    `json:"id"`
	GroupID              int64                                    `json:"group_id"`
	GroupPlatform        string                                   `json:"group_platform"`
	GroupName            string                                   `json:"group_name"`
	RateMultiplier       float64                                  `json:"rate_multiplier"`
	PeakRateEnabled      bool                                     `json:"peak_rate_enabled"`
	PeakStart            string                                   `json:"peak_start"`
	PeakEnd              string                                   `json:"peak_end"`
	PeakRateMultiplier   float64                                  `json:"peak_rate_multiplier"`
	DailyLimitUSD        *float64                                 `json:"daily_limit_usd"`
	WeeklyLimitUSD       *float64                                 `json:"weekly_limit_usd"`
	MonthlyLimitUSD      *float64                                 `json:"monthly_limit_usd"`
	ModelScopes          []string                                 `json:"supported_model_scopes"`
	Name                 string                                   `json:"name"`
	Description          string                                   `json:"description"`
	Price                float64                                  `json:"price"`
	OriginalPrice        *float64                                 `json:"original_price,omitempty"`
	Currency             string                                   `json:"currency,omitempty"`
	ValidityDays         int                                      `json:"validity_days"`
	ValidityUnit         string                                   `json:"validity_unit"`
	Features             []string                                 `json:"features"`
	ProductName          string                                   `json:"product_name"`
	Entitlements         service.PlanEntitlements                 `json:"entitlements"`
	DiscountPercent      float64                                  `json:"discount_percent"`
	PeriodLabel          string                                   `json:"period_label"`
	Eligibility          service.PurchaseEligibility              `json:"eligibility"`
	ResetCardEligibility service.ResetCardEligibility             `json:"reset_card_eligibility"`
	ResetCardTier        *service.SubscriptionResetCardTierPolicy `json:"reset_card_tier,omitempty"`
}

// parseFeatures accepts the JSON arrays used by purchase snapshots and legacy
// newline-separated descriptions.
func parseFeatures(raw string) []string {
	if raw == "" {
		return []string{}
	}
	var lines []string
	if err := json.Unmarshal([]byte(raw), &lines); err != nil {
		lines = strings.Split(raw, "\n")
	}
	var out []string
	for _, line := range lines {
		if s := strings.TrimSpace(line); s != "" {
			out = append(out, s)
		}
	}
	if out == nil {
		return []string{}
	}
	return out
}

// GetLimits returns per-payment-type limits derived from enabled provider instances.
// GET /api/v1/payment/limits
func (h *PaymentHandler) GetLimits(c *gin.Context) {
	resp, err := h.configService.GetAvailableMethodLimits(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	cfg, err := h.configService.GetPaymentConfig(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if err := h.paymentService.ApplyUnifiedPaymentPresentation(c.Request.Context(), cfg, resp); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, resp)
}

// CreateOrderRequest is the request body for creating a payment order.
type CreateOrderRequest struct {
	CouponCode             string  `json:"coupon_code" binding:"max=32"`
	CouponRevision         string  `json:"coupon_revision" binding:"max=64"`
	Amount                 float64 `json:"amount"`
	PaymentType            string  `json:"payment_type" binding:"required"`
	OpenID                 string  `json:"openid"`
	WechatResumeToken      string  `json:"wechat_resume_token"`
	ReturnURL              string  `json:"return_url"`
	PaymentSource          string  `json:"payment_source"`
	OrderType              string  `json:"order_type"`
	PlanID                 int64   `json:"plan_id"`
	SubscriptionID         int64   `json:"subscription_id"`
	ResetCardTierRevision  string  `json:"reset_card_tier_revision"`
	ResetCardQuantity      int     `json:"reset_card_quantity"`
	ResetCardUseOnPurchase bool    `json:"reset_card_use_on_purchase"`
	IdempotencyKeyHash     string  `json:"-"`
	// IsMobile lets the frontend declare its mobile status directly. When
	// nil we fall back to User-Agent heuristics (which miss iPadOS / some
	// embedded browsers that strip the "Mobile" keyword).
	IsMobile *bool `json:"is_mobile,omitempty"`
}

// CreateOrder creates a new payment order.
// POST /api/v1/payment/orders
func (h *PaymentHandler) CreateOrder(c *gin.Context) {
	subject, ok := requireAuth(c)
	if !ok {
		return
	}

	var req CreateOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	if strings.TrimSpace(req.WechatResumeToken) != "" {
		claims, err := h.paymentService.ParseWeChatPaymentResumeToken(req.WechatResumeToken)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		if err := applyWeChatPaymentResumeClaims(&req, claims); err != nil {
			response.ErrorFrom(c, err)
			return
		}
	}

	mobile := isMobile(c)
	if req.IsMobile != nil {
		mobile = *req.IsMobile
	}
	result, err := h.paymentService.CreateOrder(c.Request.Context(), service.CreateOrderRequest{
		UserID:                 subject.UserID,
		CouponCode:             req.CouponCode,
		CouponRevision:         req.CouponRevision,
		Amount:                 req.Amount,
		PaymentType:            req.PaymentType,
		OpenID:                 req.OpenID,
		ClientIP:               c.ClientIP(),
		IsMobile:               mobile,
		IsWeChatBrowser:        isWeChatBrowser(c),
		SrcHost:                c.Request.Host,
		SrcURL:                 c.Request.Referer(),
		ReturnURL:              req.ReturnURL,
		PaymentSource:          req.PaymentSource,
		OrderType:              req.OrderType,
		PlanID:                 req.PlanID,
		SubscriptionID:         req.SubscriptionID,
		ResetCardTierRevision:  req.ResetCardTierRevision,
		ResetCardQuantity:      req.ResetCardQuantity,
		ResetCardUseOnPurchase: req.ResetCardUseOnPurchase,
		IdempotencyKey:         c.GetHeader("Idempotency-Key"),
		IdempotencyKeyHash:     req.IdempotencyKeyHash,
		Locale:                 c.GetHeader("Accept-Language"),
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

func applyWeChatPaymentResumeClaims(req *CreateOrderRequest, claims *service.WeChatPaymentResumeClaims) error {
	if req == nil || claims == nil {
		return infraerrors.BadRequest("INVALID_WECHAT_PAYMENT_RESUME_TOKEN", "wechat payment resume context is missing")
	}
	openid := strings.TrimSpace(claims.OpenID)
	if openid == "" {
		return infraerrors.BadRequest("INVALID_WECHAT_PAYMENT_RESUME_TOKEN", "wechat payment resume token missing openid")
	}

	paymentType := service.NormalizeVisibleMethod(claims.PaymentType)
	if paymentType == "" {
		paymentType = payment.TypeWxpay
	}
	if req.PaymentType != "" {
		requestPaymentType := service.NormalizeVisibleMethod(req.PaymentType)
		if requestPaymentType != "" && requestPaymentType != paymentType {
			return infraerrors.BadRequest("INVALID_WECHAT_PAYMENT_RESUME_TOKEN", "wechat payment resume token payment type mismatch")
		}
	}
	req.PaymentType = paymentType
	req.OpenID = openid
	req.CouponCode = claims.CouponCode
	req.CouponRevision = claims.CouponRevision

	if strings.TrimSpace(claims.Amount) != "" {
		amount, err := strconv.ParseFloat(strings.TrimSpace(claims.Amount), 64)
		if err != nil || amount <= 0 {
			return infraerrors.BadRequest("INVALID_WECHAT_PAYMENT_RESUME_TOKEN", fmt.Sprintf("invalid resume amount: %s", claims.Amount))
		}
		req.Amount = amount
	}
	if claims.OrderType != "" {
		req.OrderType = claims.OrderType
	}
	if claims.PlanID > 0 {
		req.PlanID = claims.PlanID
	}
	if claims.SubscriptionID > 0 {
		req.SubscriptionID = claims.SubscriptionID
	}
	if strings.TrimSpace(claims.ResetCardTierRevision) != "" {
		req.ResetCardTierRevision = strings.TrimSpace(claims.ResetCardTierRevision)
	}
	// These values must always come from the signed token. In particular, a
	// false use-on-purchase claim must clear a true browser body value.
	req.ResetCardQuantity = claims.ResetCardQuantity
	req.ResetCardUseOnPurchase = claims.ResetCardUseOnPurchase
	if strings.TrimSpace(claims.IdempotencyKeyHash) != "" {
		req.IdempotencyKeyHash = strings.TrimSpace(claims.IdempotencyKeyHash)
	}
	return nil
}

// GetMyOrders returns the authenticated user's orders.
// GET /api/v1/payment/orders/my
func (h *PaymentHandler) GetMyOrders(c *gin.Context) {
	subject, ok := requireAuth(c)
	if !ok {
		return
	}

	page, pageSize := response.ParsePagination(c)
	orders, total, err := h.paymentService.GetUserOrders(c.Request.Context(), subject.UserID, service.OrderListParams{
		Page:              page,
		PageSize:          pageSize,
		Status:            c.Query("status"),
		OrderType:         c.Query("order_type"),
		PaymentType:       c.Query("payment_type"),
		InvoiceStatus:     c.Query("invoice_status"),
		FulfillmentStatus: c.Query("fulfillment_status"),
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	presentations, err := h.paymentService.UserOrderPresentations(c.Request.Context(), subject.UserID, orders)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, sanitizePaymentOrdersForResponse(orders, presentations), int64(total), page, pageSize)
}

// GetOrder returns a single order for the authenticated user.
// GET /api/v1/payment/orders/:id
func (h *PaymentHandler) GetOrder(c *gin.Context) {
	subject, ok := requireAuth(c)
	if !ok {
		return
	}

	orderID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid order ID")
		return
	}

	order, err := h.paymentService.GetOrder(c.Request.Context(), orderID, subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	presentations, err := h.paymentService.UserOrderPresentations(c.Request.Context(), subject.UserID, []*dbent.PaymentOrder{order})
	presentation := presentations[order.ID]
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, sanitizePaymentOrderForResponse(order, presentation))
}

// CreateInvoiceRequest creates or resubmits an invoice request for an eligible
// owned order. Public payment-result endpoints deliberately have no equivalent.
// POST /api/v1/payment/orders/:id/invoice
func (h *PaymentHandler) CreateInvoiceRequest(c *gin.Context) {
	subject, ok := requireAuth(c)
	if !ok {
		return
	}
	orderID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid order ID")
		return
	}
	var req service.CreateInvoiceRequestInput
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	invoice, err := h.paymentService.CreateOrResubmitInvoiceRequest(c.Request.Context(), orderID, subject.UserID, req)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, invoice)
}

// GetInvoiceRequest returns invoice contact data only for the authenticated
// order owner. Anonymous resume/verify APIs remain intentionally invoice-free.
// GET /api/v1/payment/orders/:id/invoice
func (h *PaymentHandler) GetInvoiceRequest(c *gin.Context) {
	subject, ok := requireAuth(c)
	if !ok {
		return
	}
	orderID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid order ID")
		return
	}
	invoice, err := h.paymentService.GetOrderInvoiceRequest(c.Request.Context(), orderID, subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, invoice)
}

// CancelOrder cancels a pending order for the authenticated user.
// POST /api/v1/payment/orders/:id/cancel
func (h *PaymentHandler) CancelOrder(c *gin.Context) {
	subject, ok := requireAuth(c)
	if !ok {
		return
	}

	orderID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid order ID")
		return
	}

	msg, err := h.paymentService.CancelOrder(c.Request.Context(), orderID, subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"message": msg})
}

// RefundRequestBody is the request body for requesting a refund.
type RefundRequestBody struct {
	Reason string `json:"reason"`
}

// RequestRefund submits a refund request for a completed order.
// POST /api/v1/payment/orders/:id/refund-request
func (h *PaymentHandler) RequestRefund(c *gin.Context) {
	subject, ok := requireAuth(c)
	if !ok {
		return
	}

	orderID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "Invalid order ID")
		return
	}

	var req RefundRequestBody
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}

	if err := h.paymentService.RequestRefund(c.Request.Context(), orderID, subject.UserID, req.Reason); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"message": "refund requested"})
}

// GetRefundEligibleProviders returns provider instance IDs that allow user refund.
func (h *PaymentHandler) GetRefundEligibleProviders(c *gin.Context) {
	ids, err := h.configService.GetUserRefundEligibleInstanceIDs(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"provider_instance_ids": ids})
}

// VerifyOrderRequest is the request body for verifying a payment order.
type VerifyOrderRequest struct {
	OutTradeNo string `json:"out_trade_no" binding:"required"`
}

type ResolveOrderByResumeTokenRequest struct {
	ResumeToken string `json:"resume_token" binding:"required"`
}

// VerifyOrder actively queries the upstream payment provider to check
// if payment was made, and processes it if so.
// POST /api/v1/payment/orders/verify
func (h *PaymentHandler) VerifyOrder(c *gin.Context) {
	subject, ok := requireAuth(c)
	if !ok {
		return
	}

	var req VerifyOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}

	order, err := h.paymentService.VerifyOrderByOutTradeNo(c.Request.Context(), req.OutTradeNo, subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	presentation, presentationErr := h.paymentOrderInvoicePresentation(c.Request.Context(), order)
	if presentationErr != nil {
		response.ErrorFrom(c, presentationErr)
		return
	}
	response.Success(c, sanitizePaymentOrderForResponse(order, presentation))
}

// PublicOrderResult is returned after a signed resume-token lookup. The token
// proves possession of the checkout session, so the result keeps the legacy
// frontend contract needed by payment result pages.
type PublicOrderResult struct {
	ID                    int64      `json:"id"`
	OutTradeNo            string     `json:"out_trade_no"`
	Amount                float64    `json:"amount"`
	PayAmount             float64    `json:"pay_amount"`
	FeeRate               float64    `json:"fee_rate"`
	Currency              string     `json:"currency"`
	PaymentType           string     `json:"payment_type"`
	OrderType             string     `json:"order_type"`
	Status                string     `json:"status"`
	CreatedAt             time.Time  `json:"created_at"`
	ExpiresAt             time.Time  `json:"expires_at"`
	PaidAt                *time.Time `json:"paid_at,omitempty"`
	CompletedAt           *time.Time `json:"completed_at,omitempty"`
	RefundAmount          float64    `json:"refund_amount"`
	RefundRequestedAmount float64    `json:"refund_requested_amount"`
	RefundReason          *string    `json:"refund_reason,omitempty"`
	RefundRequestedAt     *time.Time `json:"refund_requested_at,omitempty"`
	RefundRequestedBy     *string    `json:"refund_requested_by,omitempty"`
	RefundRequestReason   *string    `json:"refund_request_reason,omitempty"`
	PlanID                *int64     `json:"plan_id,omitempty"`
}

// PublicOrderVerifyResult is returned by the legacy anonymous out_trade_no
// lookup. Keep this intentionally minimal because out_trade_no is not secret.
type PublicOrderVerifyResult struct {
	OutTradeNo  string     `json:"out_trade_no"`
	Status      string     `json:"status"`
	Paid        bool       `json:"paid"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	PaidAt      *time.Time `json:"paid_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

func buildPublicOrderResult(order *dbent.PaymentOrder) PublicOrderResult {
	return PublicOrderResult{
		ID:                    order.ID,
		OutTradeNo:            order.OutTradeNo,
		Amount:                order.Amount,
		PayAmount:             order.PayAmount,
		FeeRate:               order.FeeRate,
		Currency:              service.PaymentOrderCurrency(order),
		PaymentType:           order.PaymentType,
		OrderType:             order.OrderType,
		Status:                order.Status,
		CreatedAt:             order.CreatedAt,
		ExpiresAt:             order.ExpiresAt,
		PaidAt:                order.PaidAt,
		CompletedAt:           order.CompletedAt,
		RefundAmount:          order.RefundAmount,
		RefundRequestedAmount: order.RefundRequestedAmount,
		RefundReason:          order.RefundReason,
		RefundRequestedAt:     order.RefundRequestedAt,
		RefundRequestedBy:     order.RefundRequestedBy,
		RefundRequestReason:   order.RefundRequestReason,
		PlanID:                order.PlanID,
	}
}

func buildPublicOrderVerifyResult(order *dbent.PaymentOrder) PublicOrderVerifyResult {
	return PublicOrderVerifyResult{
		OutTradeNo:  order.OutTradeNo,
		Status:      order.Status,
		Paid:        publicOrderStatusPaid(order.Status),
		CreatedAt:   order.CreatedAt,
		ExpiresAt:   order.ExpiresAt,
		PaidAt:      order.PaidAt,
		CompletedAt: order.CompletedAt,
	}
}

func publicOrderStatusPaid(status string) bool {
	switch status {
	case service.OrderStatusPaid,
		service.OrderStatusRecharging,
		service.OrderStatusCompleted,
		service.OrderStatusRefundRequested,
		service.OrderStatusRefunding,
		service.OrderStatusRefundPending,
		service.OrderStatusPartiallyRefunded,
		service.OrderStatusRefunded,
		service.OrderStatusRefundFailed:
		return true
	default:
		return false
	}
}

// VerifyOrderPublic keeps the legacy anonymous out_trade_no lookup available as
// a compatibility path for older result pages and staggered deploys.
// POST /api/v1/payment/public/orders/verify
func (h *PaymentHandler) VerifyOrderPublic(c *gin.Context) {
	var req VerifyOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}

	order, err := h.paymentService.VerifyOrderPublic(c.Request.Context(), req.OutTradeNo)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, buildPublicOrderVerifyResult(order))
}

// ResolveOrderPublicByResumeToken resolves a payment order from a signed resume token.
// POST /api/v1/payment/public/orders/resolve
func (h *PaymentHandler) ResolveOrderPublicByResumeToken(c *gin.Context) {
	var req ResolveOrderByResumeTokenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}

	order, err := h.paymentService.GetPublicOrderByResumeToken(c.Request.Context(), req.ResumeToken)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, buildPublicOrderResult(order))
}

// requireAuth extracts the authenticated subject from the context.
// Returns the subject and true on success; on failure it writes an Unauthorized response and returns false.
func requireAuth(c *gin.Context) (middleware2.AuthSubject, bool) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return middleware2.AuthSubject{}, false
	}
	return subject, true
}

// isMobile detects mobile user agents.
func isMobile(c *gin.Context) bool {
	ua := strings.ToLower(c.GetHeader("User-Agent"))
	for _, kw := range []string{"mobile", "android", "iphone", "ipad", "ipod"} {
		if strings.Contains(ua, kw) {
			return true
		}
	}
	return false
}

type PaymentOrderResult struct {
	SelfRefundEligible         bool                          `json:"self_refund_eligible"`
	SelfRefundIneligibleReason string                        `json:"self_refund_ineligible_reason,omitempty"`
	SelfRefundDeadline         *time.Time                    `json:"self_refund_deadline,omitempty"`
	ID                         int64                         `json:"id"`
	UserID                     int64                         `json:"user_id"`
	Amount                     float64                       `json:"amount"`
	PayAmount                  float64                       `json:"pay_amount"`
	FeeRate                    float64                       `json:"fee_rate"`
	Currency                   string                        `json:"currency"`
	PaymentType                string                        `json:"payment_type"`
	OutTradeNo                 string                        `json:"out_trade_no"`
	Status                     string                        `json:"status"`
	OrderType                  string                        `json:"order_type"`
	CreatedAt                  time.Time                     `json:"created_at"`
	ExpiresAt                  time.Time                     `json:"expires_at"`
	PaidAt                     *time.Time                    `json:"paid_at,omitempty"`
	CompletedAt                *time.Time                    `json:"completed_at,omitempty"`
	RefundAmount               float64                       `json:"refund_amount"`
	RefundRequestedAmount      float64                       `json:"refund_requested_amount"`
	RefundReason               *string                       `json:"refund_reason,omitempty"`
	RefundRequestedAt          *time.Time                    `json:"refund_requested_at,omitempty"`
	RefundRequestedBy          *string                       `json:"refund_requested_by,omitempty"`
	RefundRequestReason        *string                       `json:"refund_request_reason,omitempty"`
	PlanID                     *int64                        `json:"plan_id,omitempty"`
	ProviderInstanceID         *string                       `json:"provider_instance_id,omitempty"`
	ProductSnapshot            map[string]any                `json:"product_snapshot,omitempty"`
	PaymentStatus              string                        `json:"payment_status"`
	FulfillmentStatus          string                        `json:"fulfillment_status"`
	RefundEntitlementStatus    string                        `json:"refund_entitlement_status"`
	NeedsManualReview          bool                          `json:"needs_manual_review"`
	CancellationPending        bool                          `json:"cancellation_pending"`
	InvoiceEligible            bool                          `json:"invoice_eligible"`
	Invoice                    *service.PaymentInvoiceRecord `json:"invoice,omitempty"`
}

func sanitizePaymentOrdersForResponse(orders []*dbent.PaymentOrder, presentations map[int64]service.PaymentOrderInvoicePresentation) []PaymentOrderResult {
	out := make([]PaymentOrderResult, 0, len(orders))
	for _, order := range orders {
		if item := sanitizePaymentOrderForResponse(order, presentations[order.ID]); item != nil {
			out = append(out, *item)
		}
	}
	return out
}

func sanitizePaymentOrderForResponse(order *dbent.PaymentOrder, projected ...service.PaymentOrderInvoicePresentation) *PaymentOrderResult {
	if order == nil {
		return nil
	}
	presentation := defaultPaymentOrderInvoicePresentation(order)
	if len(projected) > 0 {
		presentation = projected[0]
	}
	return &PaymentOrderResult{
		SelfRefundEligible:         presentation.SelfRefundEligible,
		SelfRefundIneligibleReason: presentation.SelfRefundIneligibleReason,
		SelfRefundDeadline:         presentation.SelfRefundDeadline,
		ID:                         order.ID,
		UserID:                     order.UserID,
		Amount:                     order.Amount,
		PayAmount:                  order.PayAmount,
		FeeRate:                    order.FeeRate,
		Currency:                   service.PaymentOrderCurrency(order),
		PaymentType:                order.PaymentType,
		OutTradeNo:                 order.OutTradeNo,
		Status:                     order.Status,
		OrderType:                  order.OrderType,
		CreatedAt:                  order.CreatedAt,
		ExpiresAt:                  order.ExpiresAt,
		PaidAt:                     order.PaidAt,
		CompletedAt:                order.CompletedAt,
		RefundAmount:               order.RefundAmount,
		RefundRequestedAmount:      order.RefundRequestedAmount,
		RefundReason:               order.RefundReason,
		RefundRequestedAt:          order.RefundRequestedAt,
		RefundRequestedBy:          order.RefundRequestedBy,
		RefundRequestReason:        order.RefundRequestReason,
		PlanID:                     order.PlanID,
		ProviderInstanceID:         order.ProviderInstanceID,
		ProductSnapshot:            presentation.ProductSnapshot,
		PaymentStatus:              presentation.PaymentStatus,
		FulfillmentStatus:          presentation.FulfillmentStatus,
		RefundEntitlementStatus:    presentation.RefundEntitlementStatus,
		NeedsManualReview:          presentation.NeedsManualReview,
		CancellationPending:        presentation.CancellationPending,
		InvoiceEligible:            presentation.InvoiceEligible,
		Invoice:                    presentation.Invoice,
	}
}

func (h *PaymentHandler) paymentOrderInvoicePresentation(ctx context.Context, order *dbent.PaymentOrder) (service.PaymentOrderInvoicePresentation, error) {
	presentations, err := h.paymentService.InvoiceOrderPresentations(ctx, []*dbent.PaymentOrder{order})
	if err != nil {
		return service.PaymentOrderInvoicePresentation{}, err
	}
	return presentations[order.ID], nil
}

func defaultPaymentOrderInvoicePresentation(order *dbent.PaymentOrder) service.PaymentOrderInvoicePresentation {
	return service.PaymentOrderInvoicePresentation{
		Invoice:                 service.PaymentOrderInvoiceRecord(order),
		ProductSnapshot:         service.SanitizedPaymentOrderProductSnapshot(order),
		PaymentStatus:           service.PaymentOrderPaymentStatus(order),
		FulfillmentStatus:       service.PaymentOrderFulfillmentStatus(order),
		RefundEntitlementStatus: service.DefaultPaymentOrderRefundEntitlementStatus(order),
		InvoiceEligible:         false,
	}
}

func isWeChatBrowser(c *gin.Context) bool {
	return strings.Contains(strings.ToLower(c.GetHeader("User-Agent")), "micromessenger")
}

// ResumeOrder returns the owned original checkout without creating an order.
func (h *PaymentHandler) ResumeOrder(c *gin.Context) {
	subject, ok := requireAuth(c)
	if !ok {
		return
	}
	orderID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || orderID <= 0 {
		response.BadRequest(c, "Invalid order ID")
		return
	}
	result, err := h.paymentService.ResumeOrder(c.Request.Context(), orderID, subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}
