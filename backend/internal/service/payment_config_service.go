package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"mime"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentproviderinstance"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	SettingPaymentEnabled      = "payment_enabled"
	SettingPaymentEntryEnabled = "payment_entry_enabled"
	SettingShopEntryEnabled    = "shop_entry_enabled"
	// SettingPaymentReviewedRefundsEnabled is an operator-controlled rollout
	// gate. It stays private and defaults to disabled so reviewed entitlement
	// refunds cannot start until every request-serving generation understands
	// the reservation and cache-fence contracts.
	SettingPaymentReviewedRefundsEnabled = "PAYMENT_REVIEWED_REFUNDS_ENABLED"
	SettingMinRechargeAmount             = "MIN_RECHARGE_AMOUNT"
	SettingMaxRechargeAmount             = "MAX_RECHARGE_AMOUNT"
	SettingDailyRechargeLimit            = "DAILY_RECHARGE_LIMIT"
	SettingOrderTimeoutMinutes           = "ORDER_TIMEOUT_MINUTES"
	SettingMaxPendingOrders              = "MAX_PENDING_ORDERS"
	SettingEnabledPaymentTypes           = "ENABLED_PAYMENT_TYPES"
	SettingLoadBalanceStrategy           = "LOAD_BALANCE_STRATEGY"
	SettingBalancePayDisabled            = "BALANCE_PAYMENT_DISABLED"
	SettingBalanceRechargeMult           = "BALANCE_RECHARGE_MULTIPLIER"
	// SettingSubscriptionUSDToCNYRate 是订阅 CNY 换算汇率（1 USD = X CNY）。
	// 0/未配置 = 关闭换算（订阅按 price 数值直付），显式配置后 CNY 通道订阅按 price × rate 收款。
	SettingSubscriptionUSDToCNYRate      = "SUBSCRIPTION_USD_TO_CNY_RATE"
	SettingRechargeFeeRate               = "RECHARGE_FEE_RATE"
	SettingProductNamePrefix             = "PRODUCT_NAME_PREFIX"
	SettingProductNameSuffix             = "PRODUCT_NAME_SUFFIX"
	SettingHelpImageURL                  = "PAYMENT_HELP_IMAGE_URL"
	SettingHelpText                      = "PAYMENT_HELP_TEXT"
	SettingPaymentBanner                 = "PAYMENT_BANNER"
	SettingCancelRateLimitOn             = "CANCEL_RATE_LIMIT_ENABLED"
	SettingCancelRateLimitMax            = "CANCEL_RATE_LIMIT_MAX"
	SettingCancelWindowSize              = "CANCEL_RATE_LIMIT_WINDOW"
	SettingCancelWindowUnit              = "CANCEL_RATE_LIMIT_UNIT"
	SettingCancelWindowMode              = "CANCEL_RATE_LIMIT_WINDOW_MODE"
	SettingAlipayForceQRCode             = "ALIPAY_FORCE_QRCODE"
	SettingAlipayMobilePrecreateDeepLink = "ALIPAY_MOBILE_PRECREATE_DEEP_LINK"
	SettingRechargeOptions               = "PAYMENT_RECHARGE_OPTIONS"
)

const (
	paymentBannerMaxTitleLength       = 120
	paymentBannerMaxDescriptionLength = 240
	paymentBannerMaxButtonLength      = 40
	paymentBannerMaxURLLength         = 4096
	paymentBannerMaxImageDataURLSize  = 512 * 1024
)

var paymentBannerBase64PayloadPattern = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)

// PaymentBanner is the intentionally small set of presentation controls
// exposed for the payment page. The visual treatment stays in the frontend;
// admins only control the content, destination, and whether it is visible.
type PaymentBanner struct {
	Enabled     bool   `json:"enabled"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	ImageURL    string `json:"image_url,omitempty"`
	LinkURL     string `json:"link_url,omitempty"`
	ButtonText  string `json:"button_text,omitempty"`
}

// Default values for payment configuration settings.
const (
	defaultOrderTimeoutMin  = 30
	defaultMaxPendingOrders = 3
)

// PaymentConfig holds the payment system configuration.
type PaymentConfig struct {
	Enabled bool `json:"enabled"`
	// EntryEnabled controls discovery links only; it is not order authorization.
	EntryEnabled     bool `json:"entry_enabled"`
	ShopEntryEnabled bool `json:"shop_entry_enabled"`
	// SubscriptionEnabled is the server-side order authorization projection of
	// the site billing mode. It is intentionally omitted from the payment config
	// response because public settings already expose the presentation flag.
	SubscriptionEnabled       bool     `json:"-"`
	MinAmount                 float64  `json:"min_amount"`
	MaxAmount                 float64  `json:"max_amount"`
	DailyLimit                float64  `json:"daily_limit"`
	OrderTimeoutMin           int      `json:"order_timeout_minutes"`
	MaxPendingOrders          int      `json:"max_pending_orders"`
	EnabledTypes              []string `json:"enabled_payment_types"`
	BalanceDisabled           bool     `json:"balance_disabled"`
	BalanceRechargeMultiplier float64  `json:"balance_recharge_multiplier"`
	// SubscriptionUSDToCNYRate 为 0 时订阅换算关闭（兼容存量行为）。
	SubscriptionUSDToCNYRate float64 `json:"subscription_usd_to_cny_rate"`
	RechargeFeeRate          float64 `json:"recharge_fee_rate"`
	// RechargeBonusTiers stores the normalized balance recharge promotion tiers.
	RechargeBonusTiers []RechargeBonusTier `json:"recharge_bonus_tiers"`
	// RechargeBonusMode is "bonus" or "discount" after normalization.
	RechargeBonusMode string `json:"recharge_bonus_mode"`
	// RechargeBonusNotice is optional Markdown shown on the recharge page.
	RechargeBonusNotice  string         `json:"recharge_bonus_notice"`
	LoadBalanceStrategy  string         `json:"load_balance_strategy"`
	ProductNamePrefix    string         `json:"product_name_prefix"`
	ProductNameSuffix    string         `json:"product_name_suffix"`
	HelpImageURL         string         `json:"help_image_url"`
	HelpText             string         `json:"help_text"`
	Banner               *PaymentBanner `json:"banner,omitempty"`
	StripePublishableKey string         `json:"stripe_publishable_key,omitempty"`

	// Cancel rate limit settings
	CancelRateLimitEnabled bool   `json:"cancel_rate_limit_enabled"`
	CancelRateLimitMax     int    `json:"cancel_rate_limit_max"`
	CancelRateLimitWindow  int    `json:"cancel_rate_limit_window"`
	CancelRateLimitUnit    string `json:"cancel_rate_limit_unit"`
	CancelRateLimitMode    string `json:"cancel_rate_limit_window_mode"`

	// Force Alipay mobile users to use QR code instead of mobile redirect
	AlipayForceQRCode bool `json:"alipay_force_qrcode"`
	// Use Alipay face-to-face precreate and an app deep link on mobile clients.
	AlipayMobilePrecreateDeepLink bool             `json:"alipay_mobile_precreate_deep_link"`
	RechargeOptions               []RechargeOption `json:"recharge_options"`
	// RechargeOptionsInvalid marks a stored preset list we could not fully
	// parse. Order creation refuses balance top-ups while this is set rather
	// than falling back to free amounts with no entitlements.
	RechargeOptionsInvalid bool `json:"recharge_options_invalid"`
	// UnifiedPayment* are a read-only projection of the runtime/Vault-backed
	// adapter. Secrets and Vault contents are never returned to the admin API.
	UnifiedPaymentEnabled bool     `json:"unified_payment_enabled,omitempty"`
	UnifiedPaymentMethods []string `json:"unified_payment_methods,omitempty"`
}

// UnifiedPaymentCapability lets payment settings resolve a visible method to
// the runtime adapter without pretending it is a database provider instance.
type UnifiedPaymentCapability interface {
	Configured() bool
	OwnedPaymentTypes() []payment.PaymentType
}

// UpdatePaymentConfigRequest contains fields to update payment configuration.
type UpdatePaymentConfigRequest struct {
	Enabled                   *bool    `json:"enabled"`
	EntryEnabled              *bool    `json:"entry_enabled"`
	ShopEntryEnabled          *bool    `json:"shop_entry_enabled"`
	MinAmount                 *float64 `json:"min_amount"`
	MaxAmount                 *float64 `json:"max_amount"`
	DailyLimit                *float64 `json:"daily_limit"`
	OrderTimeoutMin           *int     `json:"order_timeout_minutes"`
	MaxPendingOrders          *int     `json:"max_pending_orders"`
	EnabledTypes              []string `json:"enabled_payment_types"`
	BalanceDisabled           *bool    `json:"balance_disabled"`
	BalanceRechargeMultiplier *float64 `json:"balance_recharge_multiplier"`
	SubscriptionUSDToCNYRate  *float64 `json:"subscription_usd_to_cny_rate"`
	RechargeFeeRate           *float64 `json:"recharge_fee_rate"`
	// A nil slice leaves tiers unchanged; an empty slice clears them.
	RechargeBonusTiers  *[]RechargeBonusTier `json:"recharge_bonus_tiers"`
	RechargeBonusMode   *string              `json:"recharge_bonus_mode"`
	RechargeBonusNotice *string              `json:"recharge_bonus_notice"`
	LoadBalanceStrategy *string              `json:"load_balance_strategy"`
	ProductNamePrefix   *string              `json:"product_name_prefix"`
	ProductNameSuffix   *string              `json:"product_name_suffix"`
	HelpImageURL        *string              `json:"help_image_url"`
	HelpText            *string              `json:"help_text"`
	Banner              *PaymentBanner       `json:"banner"`

	// Cancel rate limit settings
	CancelRateLimitEnabled *bool   `json:"cancel_rate_limit_enabled"`
	CancelRateLimitMax     *int    `json:"cancel_rate_limit_max"`
	CancelRateLimitWindow  *int    `json:"cancel_rate_limit_window"`
	CancelRateLimitUnit    *string `json:"cancel_rate_limit_unit"`
	CancelRateLimitMode    *string `json:"cancel_rate_limit_window_mode"`

	// Force Alipay mobile users to use QR code instead of mobile redirect
	AlipayForceQRCode *bool `json:"alipay_force_qrcode"`
	// Use Alipay face-to-face precreate and an app deep link on mobile clients.
	AlipayMobilePrecreateDeepLink *bool `json:"alipay_mobile_precreate_deep_link"`

	VisibleMethodAlipaySource  *string          `json:"payment_visible_method_alipay_source"`
	VisibleMethodWxpaySource   *string          `json:"payment_visible_method_wxpay_source"`
	VisibleMethodAlipayEnabled *bool            `json:"payment_visible_method_alipay_enabled"`
	VisibleMethodWxpayEnabled  *bool            `json:"payment_visible_method_wxpay_enabled"`
	RechargeOptions            []RechargeOption `json:"recharge_options"`
}

// MethodLimits holds per-payment-type limits.
type MethodLimits struct {
	PaymentType string  `json:"payment_type"`
	DisplayName string  `json:"display_name,omitempty"`
	Currency    string  `json:"currency"`
	FeeRate     float64 `json:"fee_rate"`
	DailyLimit  float64 `json:"daily_limit"`
	SingleMin   float64 `json:"single_min"`
	SingleMax   float64 `json:"single_max"`
}

// MethodLimitsResponse is the full response for the user-facing /limits API.
// It includes per-method limits and the global widest range (union of all methods).
type MethodLimitsResponse struct {
	Methods   map[string]MethodLimits `json:"methods"`
	GlobalMin float64                 `json:"global_min"` // 0 = no minimum
	GlobalMax float64                 `json:"global_max"` // 0 = no maximum
}

type CreateProviderInstanceRequest struct {
	ProviderKey     string            `json:"provider_key"`
	Name            string            `json:"name"`
	Config          map[string]string `json:"config"`
	SupportedTypes  []string          `json:"supported_types"`
	Enabled         bool              `json:"enabled"`
	PaymentMode     string            `json:"payment_mode"`
	SortOrder       int               `json:"sort_order"`
	Limits          string            `json:"limits"`
	RefundEnabled   bool              `json:"refund_enabled"`
	AllowUserRefund bool              `json:"allow_user_refund"`
}

type UpdateProviderInstanceRequest struct {
	Name            *string           `json:"name"`
	Config          map[string]string `json:"config"`
	SupportedTypes  []string          `json:"supported_types"`
	Enabled         *bool             `json:"enabled"`
	PaymentMode     *string           `json:"payment_mode"`
	SortOrder       *int              `json:"sort_order"`
	Limits          *string           `json:"limits"`
	RefundEnabled   *bool             `json:"refund_enabled"`
	AllowUserRefund *bool             `json:"allow_user_refund"`
}
type CreatePlanRequest struct {
	GroupID       int64          `json:"group_id"`
	Name          string         `json:"name"`
	Description   string         `json:"description"`
	Price         float64        `json:"price"`
	OriginalPrice *float64       `json:"original_price"`
	Currency      string         `json:"currency"`
	ValidityDays  int            `json:"validity_days"`
	ValidityUnit  string         `json:"validity_unit"`
	Features      string         `json:"features"`
	ProductName   string         `json:"product_name"`
	ForSale       bool           `json:"for_sale"`
	SortOrder     int            `json:"sort_order"`
	Entitlements  map[string]any `json:"entitlements"`
}

type UpdatePlanRequest struct {
	GroupID       *int64         `json:"group_id"`
	Name          *string        `json:"name"`
	Description   *string        `json:"description"`
	Price         *float64       `json:"price"`
	OriginalPrice *float64       `json:"original_price"`
	Currency      *string        `json:"currency"`
	ValidityDays  *int           `json:"validity_days"`
	ValidityUnit  *string        `json:"validity_unit"`
	Features      *string        `json:"features"`
	ProductName   *string        `json:"product_name"`
	ForSale       *bool          `json:"for_sale"`
	SortOrder     *int           `json:"sort_order"`
	Entitlements  map[string]any `json:"entitlements"`
}

// PaymentConfigService manages payment configuration and CRUD for
// provider instances, channels, and subscription plans.
type PaymentConfigService struct {
	entClient      *dbent.Client
	settingRepo    SettingRepository
	encryptionKey  []byte
	unifiedPayment UnifiedPaymentCapability
}

func (s *PaymentConfigService) SetUnifiedPaymentCapability(capability UnifiedPaymentCapability) {
	if s != nil {
		s.unifiedPayment = capability
	}
}

// NewPaymentConfigService creates a new PaymentConfigService.
func NewPaymentConfigService(entClient *dbent.Client, settingRepo SettingRepository, encryptionKey []byte) *PaymentConfigService {
	return &PaymentConfigService{entClient: entClient, settingRepo: settingRepo, encryptionKey: encryptionKey}
}

// IsPaymentEnabled returns whether the payment system is enabled.
func (s *PaymentConfigService) IsPaymentEnabled(ctx context.Context) bool {
	val, err := s.settingRepo.GetValue(ctx, SettingPaymentEnabled)
	if err != nil {
		return false
	}
	return val == "true"
}

// IsReviewedRefundsEnabled returns the private rollout state for reviewed
// balance and subscription refunds. Missing configuration and repository
// failures deliberately fail closed.
func (s *PaymentConfigService) IsReviewedRefundsEnabled(ctx context.Context) bool {
	if s == nil || s.settingRepo == nil {
		return false
	}
	val, err := s.settingRepo.GetValue(ctx, SettingPaymentReviewedRefundsEnabled)
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(val), "true")
}

// GetPaymentConfig returns the full payment configuration.
func (s *PaymentConfigService) GetPaymentConfig(ctx context.Context) (*PaymentConfig, error) {
	keys := []string{
		SettingPaymentEnabled, SettingPaymentEntryEnabled, SettingShopEntryEnabled, SettingKeySubscriptionEnabled, SettingMinRechargeAmount, SettingMaxRechargeAmount,
		SettingDailyRechargeLimit, SettingOrderTimeoutMinutes, SettingMaxPendingOrders,
		SettingEnabledPaymentTypes, SettingBalancePayDisabled, SettingBalanceRechargeMult, SettingSubscriptionUSDToCNYRate, SettingRechargeFeeRate, SettingLoadBalanceStrategy,
		SettingRechargeBonusTiers, SettingRechargeBonusMode, SettingRechargeBonusNotice,
		SettingProductNamePrefix, SettingProductNameSuffix,
		SettingHelpImageURL, SettingHelpText, SettingPaymentBanner,
		SettingCancelRateLimitOn, SettingCancelRateLimitMax,
		SettingCancelWindowSize, SettingCancelWindowUnit, SettingCancelWindowMode,
		SettingAlipayForceQRCode, SettingAlipayMobilePrecreateDeepLink,
		SettingRechargeOptions,
		SettingPaymentVisibleMethodAlipayEnabled, SettingPaymentVisibleMethodAlipaySource,
		SettingPaymentVisibleMethodWxpayEnabled, SettingPaymentVisibleMethodWxpaySource,
	}
	vals, err := s.settingRepo.GetMultiple(ctx, keys)
	if err != nil {
		return nil, fmt.Errorf("get payment config settings: %w", err)
	}
	return s.GetPaymentConfigFromMap(ctx, vals), nil
}

// GetPaymentConfigFromMap builds PaymentConfig from an already-fetched settings map,
// avoiding an extra settings table round-trip when the caller has loaded GetAll.
func (s *PaymentConfigService) GetPaymentConfigFromMap(ctx context.Context, vals map[string]string) *PaymentConfig {
	cfg := s.parsePaymentConfig(vals)
	if s.unifiedPayment != nil && s.unifiedPayment.Configured() {
		cfg.UnifiedPaymentEnabled = true
		cfg.UnifiedPaymentMethods = append([]string(nil), s.unifiedPayment.OwnedPaymentTypes()...)
	}
	// Load Stripe publishable key from the first enabled Stripe provider instance
	cfg.StripePublishableKey = s.getStripePublishableKey(ctx)
	return cfg
}

func (s *PaymentConfigService) parsePaymentConfig(vals map[string]string) *PaymentConfig {
	rechargeBonusMode, _ := NormalizeRechargeBonusMode(vals[SettingRechargeBonusMode])
	cfg := &PaymentConfig{
		Enabled:                   vals[SettingPaymentEnabled] == "true",
		EntryEnabled:              paymentEntryEnabledFromValue(vals[SettingPaymentEntryEnabled]),
		ShopEntryEnabled:          paymentEntryEnabledFromValue(vals[SettingShopEntryEnabled]),
		SubscriptionEnabled:       !isFalseSettingValue(vals[SettingKeySubscriptionEnabled]),
		MinAmount:                 pcParseFloat(vals[SettingMinRechargeAmount], 1),
		MaxAmount:                 pcParseFloat(vals[SettingMaxRechargeAmount], 0),
		DailyLimit:                pcParseFloat(vals[SettingDailyRechargeLimit], 0),
		OrderTimeoutMin:           pcParseInt(vals[SettingOrderTimeoutMinutes], defaultOrderTimeoutMin),
		MaxPendingOrders:          pcParseInt(vals[SettingMaxPendingOrders], defaultMaxPendingOrders),
		BalanceDisabled:           vals[SettingBalancePayDisabled] == "true",
		BalanceRechargeMultiplier: normalizeBalanceRechargeMultiplier(pcParseFloat(vals[SettingBalanceRechargeMult], defaultBalanceRechargeMultiplier)),
		SubscriptionUSDToCNYRate:  normalizeSubscriptionUSDToCNYRate(pcParseFloat(vals[SettingSubscriptionUSDToCNYRate], 0)),
		RechargeFeeRate:           pcParseFloat(vals[SettingRechargeFeeRate], 0),
		RechargeBonusTiers:        parseRechargeBonusTiers(vals[SettingRechargeBonusTiers]),
		RechargeBonusMode:         rechargeBonusMode,
		RechargeBonusNotice:       vals[SettingRechargeBonusNotice],
		LoadBalanceStrategy:       vals[SettingLoadBalanceStrategy],
		ProductNamePrefix:         vals[SettingProductNamePrefix],
		ProductNameSuffix:         vals[SettingProductNameSuffix],
		HelpImageURL:              vals[SettingHelpImageURL],
		HelpText:                  vals[SettingHelpText],
		Banner:                    parsePaymentBanner(vals[SettingPaymentBanner]),

		CancelRateLimitEnabled: vals[SettingCancelRateLimitOn] == "true",
		CancelRateLimitMax:     pcParseInt(vals[SettingCancelRateLimitMax], 10),
		CancelRateLimitWindow:  pcParseInt(vals[SettingCancelWindowSize], 1),
		CancelRateLimitUnit:    vals[SettingCancelWindowUnit],
		CancelRateLimitMode:    vals[SettingCancelWindowMode],

		AlipayForceQRCode:             vals[SettingAlipayForceQRCode] == "true",
		AlipayMobilePrecreateDeepLink: vals[SettingAlipayMobilePrecreateDeepLink] == "true",
	}
	rechargeOptions, rechargeOptionsIntact := normalizeRechargeOptions(vals[SettingRechargeOptions])
	cfg.RechargeOptions = rechargeOptions
	cfg.RechargeOptionsInvalid = !rechargeOptionsIntact
	if !rechargeOptionsIntact {
		slog.Error("payment recharge options setting could not be fully parsed; balance top-ups are blocked until it is fixed",
			"setting", SettingRechargeOptions,
			"parsed_options", len(rechargeOptions),
		)
	}
	cfg.AlipayMobilePrecreateDeepLink = pcEnvBoolOverride(
		SettingAlipayMobilePrecreateDeepLink,
		cfg.AlipayMobilePrecreateDeepLink,
	)
	if cfg.LoadBalanceStrategy == "" {
		cfg.LoadBalanceStrategy = payment.DefaultLoadBalanceStrategy
	}
	if raw := vals[SettingEnabledPaymentTypes]; raw != "" {
		types := make([]string, 0, len(strings.Split(raw, ",")))
		for _, t := range strings.Split(raw, ",") {
			t = strings.TrimSpace(t)
			if t != "" {
				types = append(types, t)
			}
		}
		cfg.EnabledTypes = NormalizeVisibleMethods(types)
	}
	return cfg
}

// PurchaseEntries reads the two discovery flags from storage, including their legacy defaults.
func (s *PaymentConfigService) PurchaseEntries(ctx context.Context) (map[string]bool, error) {
	keys := []string{SettingPaymentEntryEnabled, SettingShopEntryEnabled}
	vals, err := s.settingRepo.GetMultiple(ctx, keys)
	if err != nil {
		return nil, err
	}
	return map[string]bool{
		SettingPaymentEntryEnabled: paymentEntryEnabledFromValue(vals[SettingPaymentEntryEnabled]),
		SettingShopEntryEnabled:    paymentEntryEnabledFromValue(vals[SettingShopEntryEnabled]),
	}, nil
}

// An absent setting preserves the existing visible entry. Invalid persisted
// values hide discovery links; the independent payment switch is unchanged.
func paymentEntryEnabledFromValue(raw string) bool {
	return raw == "" || raw == "true"
}

func pcEnvBoolOverride(key string, fallback bool) bool {
	raw, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return fallback
	}
	value, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return fallback
	}
	return value
}

func parsePaymentBanner(raw string) *PaymentBanner {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}

	var banner PaymentBanner
	if err := json.Unmarshal([]byte(raw), &banner); err != nil {
		slog.Warn("payment banner setting is not valid JSON; ignoring it", "setting", SettingPaymentBanner, "error", err)
		return nil
	}
	normalized, err := normalizePaymentBanner(banner)
	if err != nil {
		slog.Warn("payment banner setting is invalid; ignoring it", "setting", SettingPaymentBanner, "error", err)
		return nil
	}
	if paymentBannerEmpty(normalized) {
		return nil
	}
	return &normalized
}

func encodePaymentBanner(banner PaymentBanner) (string, error) {
	normalized, err := normalizePaymentBanner(banner)
	if err != nil {
		return "", err
	}
	if paymentBannerEmpty(normalized) {
		return "", nil
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return "", fmt.Errorf("encode payment banner: %w", err)
	}
	return string(encoded), nil
}

func normalizePaymentBanner(input PaymentBanner) (PaymentBanner, error) {
	banner := input
	banner.Title = strings.TrimSpace(banner.Title)
	banner.Description = strings.TrimSpace(banner.Description)
	banner.ImageURL = strings.TrimSpace(banner.ImageURL)
	banner.LinkURL = strings.TrimSpace(banner.LinkURL)
	banner.ButtonText = strings.TrimSpace(banner.ButtonText)

	if len([]rune(banner.Title)) > paymentBannerMaxTitleLength {
		return PaymentBanner{}, fmt.Errorf("banner title must be at most %d characters", paymentBannerMaxTitleLength)
	}
	if len([]rune(banner.Description)) > paymentBannerMaxDescriptionLength {
		return PaymentBanner{}, fmt.Errorf("banner description must be at most %d characters", paymentBannerMaxDescriptionLength)
	}
	if len([]rune(banner.ButtonText)) > paymentBannerMaxButtonLength {
		return PaymentBanner{}, fmt.Errorf("banner button text must be at most %d characters", paymentBannerMaxButtonLength)
	}
	if len(banner.LinkURL) > paymentBannerMaxURLLength {
		return PaymentBanner{}, fmt.Errorf("banner link URL is too long")
	}
	if len(banner.ImageURL) > paymentBannerMaxURLLength && !strings.HasPrefix(strings.ToLower(banner.ImageURL), "data:image/") {
		return PaymentBanner{}, fmt.Errorf("banner image URL is too long")
	}

	if banner.Title == "" && banner.Description == "" && banner.ImageURL == "" && banner.LinkURL == "" && banner.ButtonText == "" {
		banner.Enabled = false
	}
	if banner.Enabled && banner.Title == "" {
		return PaymentBanner{}, fmt.Errorf("banner title is required when the banner is enabled")
	}
	if banner.Enabled && banner.LinkURL == "" {
		return PaymentBanner{}, fmt.Errorf("banner link URL is required when the banner is enabled")
	}
	if banner.LinkURL != "" {
		if err := validatePaymentBannerURL(banner.LinkURL, false); err != nil {
			return PaymentBanner{}, fmt.Errorf("banner link URL: %w", err)
		}
	}
	if banner.ImageURL != "" {
		if err := validatePaymentBannerURL(banner.ImageURL, true); err != nil {
			return PaymentBanner{}, fmt.Errorf("banner image URL: %w", err)
		}
	}
	return banner, nil
}

func paymentBannerEmpty(banner PaymentBanner) bool {
	return !banner.Enabled && banner.Title == "" && banner.Description == "" && banner.ImageURL == "" && banner.LinkURL == "" && banner.ButtonText == ""
}

func validatePaymentBannerURL(value string, allowDataImage bool) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	if strings.IndexFunc(trimmed, func(r rune) bool {
		return r == '\\' || unicode.IsControl(r) || unicode.IsSpace(r)
	}) >= 0 {
		return fmt.Errorf("must not contain whitespace, control characters, or backslashes")
	}
	if strings.HasPrefix(trimmed, "/") {
		if strings.HasPrefix(trimmed, "//") {
			return fmt.Errorf("site-relative paths must not start with //")
		}
		parsed, err := url.Parse(trimmed)
		if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.Opaque != "" {
			return fmt.Errorf("must be a valid site-relative path")
		}
		return nil
	}
	if allowDataImage && strings.HasPrefix(strings.ToLower(trimmed), "data:") {
		if len(trimmed) > paymentBannerMaxImageDataURLSize {
			return fmt.Errorf("data image must be at most %d bytes", paymentBannerMaxImageDataURLSize)
		}
		if !validPaymentBannerDataImageURL(trimmed) {
			return fmt.Errorf("must be a non-empty base64 raster image data URL")
		}
		return nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("must be an absolute http(s) URL or a site-relative path")
	}
	protocol := strings.ToLower(parsed.Scheme)
	if protocol != "http" && protocol != "https" {
		return fmt.Errorf("must use http or https")
	}
	if parsed.User != nil || parsed.Hostname() == "" {
		return fmt.Errorf("must not include credentials and must include a host")
	}
	return nil
}

// validPaymentBannerDataImageURL accepts data URLs emitted by the existing
// image uploader while excluding SVG/XML payloads. Inline SVG is executable
// markup in some embedding contexts; a payment promotion only needs raster
// artwork, so this boundary keeps an admin content field from becoming an
// HTML execution surface.
func validPaymentBannerDataImageURL(value string) bool {
	if !strings.HasPrefix(strings.ToLower(value), "data:") {
		return false
	}
	headerAndPayload := value[len("data:"):]
	header, payload, ok := strings.Cut(headerAndPayload, ",")
	if !ok || payload == "" {
		return false
	}
	parts := strings.Split(header, ";")
	if len(parts) < 2 || !strings.EqualFold(strings.TrimSpace(parts[len(parts)-1]), "base64") {
		return false
	}
	for _, part := range parts[1 : len(parts)-1] {
		if strings.EqualFold(strings.TrimSpace(part), "base64") {
			return false
		}
	}
	mediaType, _, err := mime.ParseMediaType(strings.Join(parts[:len(parts)-1], ";"))
	if err != nil {
		return false
	}
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	if !strings.HasPrefix(mediaType, "image/") || strings.Contains(mediaType, "svg") || strings.HasSuffix(mediaType, "+xml") {
		return false
	}
	return paymentBannerBase64PayloadPattern.MatchString(payload)
}

// getStripePublishableKey finds the publishable key from the first enabled Stripe provider instance.
func (s *PaymentConfigService) getStripePublishableKey(ctx context.Context) string {
	if s.entClient == nil {
		return ""
	}
	instances, err := s.entClient.PaymentProviderInstance.Query().
		Where(
			paymentproviderinstance.EnabledEQ(true),
			paymentproviderinstance.ProviderKeyEQ(payment.TypeStripe),
		).Limit(1).All(ctx)
	if err != nil || len(instances) == 0 {
		return ""
	}
	cfg, err := s.decryptConfig(instances[0].Config)
	if err != nil || cfg == nil {
		return ""
	}
	return cfg[payment.ConfigKeyPublishableKey]
}

// UpdatePaymentConfig updates the payment configuration settings.
// NOTE: This function exceeds 30 lines because each field requires an independent
// nil-check before serialisation — this is inherent to patch-style update patterns
// and cannot be meaningfully decomposed without introducing unnecessary abstraction.
func (s *PaymentConfigService) UpdatePaymentConfig(ctx context.Context, req UpdatePaymentConfigRequest) error {
	if req.BalanceRechargeMultiplier != nil {
		v := *req.BalanceRechargeMultiplier
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			return infraerrors.BadRequest("INVALID_BALANCE_RECHARGE_MULTIPLIER", "balance recharge multiplier must be greater than 0")
		}
		// 6 位小数可容纳实时汇率（如 1 USD = 7.100000 CNY → 0.140845），
		// 到账金额仍按结算币种精度取整，余额不会被放大精度。
		if balanceRechargeMultiplierHasExcessPrecision(v) {
			return infraerrors.BadRequest("INVALID_BALANCE_RECHARGE_MULTIPLIER", "balance recharge multiplier allows at most 6 decimal places")
		}
	}
	if req.SubscriptionUSDToCNYRate != nil {
		v := *req.SubscriptionUSDToCNYRate
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return infraerrors.BadRequest("INVALID_SUBSCRIPTION_USD_TO_CNY_RATE", "subscription USD to CNY rate must be 0 (disabled) or a positive number")
		}
	}
	if req.RechargeFeeRate != nil {
		v := *req.RechargeFeeRate
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 100 {
			return infraerrors.BadRequest("INVALID_RECHARGE_FEE_RATE", "recharge fee rate must be between 0 and 100")
		}
		// Enforce max 2 decimal places
		if math.Round(v*100) != v*100 {
			return infraerrors.BadRequest("INVALID_RECHARGE_FEE_RATE", "recharge fee rate allows at most 2 decimal places")
		}
	}
	rechargeBonusTiersValue, rechargeBonusModeValue, err := s.resolveRechargeBonusUpdate(ctx, req)
	if err != nil {
		return err
	}
	if req.RechargeBonusNotice != nil {
		if err := validateRechargeBonusNotice(*req.RechargeBonusNotice); err != nil {
			return infraerrors.BadRequest("INVALID_RECHARGE_BONUS_NOTICE", err.Error())
		}
	}
	m := make(map[string]string)
	if req.Enabled != nil {
		m[SettingPaymentEnabled] = formatBoolOrEmpty(req.Enabled)
	}
	if req.EntryEnabled != nil {
		m[SettingPaymentEntryEnabled] = formatBoolOrEmpty(req.EntryEnabled)
	}
	if req.ShopEntryEnabled != nil {
		m[SettingShopEntryEnabled] = formatBoolOrEmpty(req.ShopEntryEnabled)
	}
	if req.MinAmount != nil {
		m[SettingMinRechargeAmount] = formatPositiveFloat(req.MinAmount)
	}
	if req.MaxAmount != nil {
		m[SettingMaxRechargeAmount] = formatPositiveFloat(req.MaxAmount)
	}
	if req.DailyLimit != nil {
		m[SettingDailyRechargeLimit] = formatPositiveFloat(req.DailyLimit)
	}
	if req.OrderTimeoutMin != nil {
		m[SettingOrderTimeoutMinutes] = formatPositiveInt(req.OrderTimeoutMin)
	}
	if req.MaxPendingOrders != nil {
		m[SettingMaxPendingOrders] = formatPositiveInt(req.MaxPendingOrders)
	}
	if req.EnabledTypes != nil {
		m[SettingEnabledPaymentTypes] = strings.Join(req.EnabledTypes, ",")
	}
	if req.BalanceDisabled != nil {
		m[SettingBalancePayDisabled] = formatBoolOrEmpty(req.BalanceDisabled)
	}
	if req.BalanceRechargeMultiplier != nil {
		m[SettingBalanceRechargeMult] = formatBalanceRechargeMultiplier(req.BalanceRechargeMultiplier)
	}
	if req.SubscriptionUSDToCNYRate != nil {
		m[SettingSubscriptionUSDToCNYRate] = formatPositiveFloatExact(req.SubscriptionUSDToCNYRate)
	}
	if req.RechargeFeeRate != nil {
		m[SettingRechargeFeeRate] = formatNonNegativeFloat(req.RechargeFeeRate)
	}
	if req.RechargeBonusTiers != nil {
		m[SettingRechargeBonusTiers] = rechargeBonusTiersValue
	}
	if req.RechargeBonusMode != nil {
		m[SettingRechargeBonusMode] = rechargeBonusModeValue
	}
	if req.RechargeBonusNotice != nil {
		m[SettingRechargeBonusNotice] = strings.TrimSpace(*req.RechargeBonusNotice)
	}
	if req.LoadBalanceStrategy != nil {
		m[SettingLoadBalanceStrategy] = derefStr(req.LoadBalanceStrategy)
	}
	if req.ProductNamePrefix != nil {
		m[SettingProductNamePrefix] = derefStr(req.ProductNamePrefix)
	}
	if req.ProductNameSuffix != nil {
		m[SettingProductNameSuffix] = derefStr(req.ProductNameSuffix)
	}
	if req.HelpImageURL != nil {
		m[SettingHelpImageURL] = derefStr(req.HelpImageURL)
	}
	if req.HelpText != nil {
		m[SettingHelpText] = derefStr(req.HelpText)
	}
	if req.Banner != nil {
		encoded, err := encodePaymentBanner(*req.Banner)
		if err != nil {
			return infraerrors.BadRequest("INVALID_PAYMENT_BANNER", err.Error())
		}
		m[SettingPaymentBanner] = encoded
	}
	if req.CancelRateLimitEnabled != nil {
		m[SettingCancelRateLimitOn] = formatBoolOrEmpty(req.CancelRateLimitEnabled)
	}
	if req.CancelRateLimitMax != nil {
		m[SettingCancelRateLimitMax] = formatPositiveInt(req.CancelRateLimitMax)
	}
	if req.CancelRateLimitWindow != nil {
		m[SettingCancelWindowSize] = formatPositiveInt(req.CancelRateLimitWindow)
	}
	if req.CancelRateLimitUnit != nil {
		m[SettingCancelWindowUnit] = derefStr(req.CancelRateLimitUnit)
	}
	if req.CancelRateLimitMode != nil {
		m[SettingCancelWindowMode] = derefStr(req.CancelRateLimitMode)
	}
	if req.AlipayForceQRCode != nil {
		m[SettingAlipayForceQRCode] = formatBoolOrEmpty(req.AlipayForceQRCode)
	}
	if req.AlipayMobilePrecreateDeepLink != nil {
		m[SettingAlipayMobilePrecreateDeepLink] = formatBoolOrEmpty(req.AlipayMobilePrecreateDeepLink)
	}
	if req.VisibleMethodAlipaySource != nil {
		m[SettingPaymentVisibleMethodAlipaySource] = derefStr(req.VisibleMethodAlipaySource)
	}
	if req.VisibleMethodWxpaySource != nil {
		m[SettingPaymentVisibleMethodWxpaySource] = derefStr(req.VisibleMethodWxpaySource)
	}
	if req.VisibleMethodAlipayEnabled != nil {
		m[SettingPaymentVisibleMethodAlipayEnabled] = formatBoolOrEmpty(req.VisibleMethodAlipayEnabled)
	}
	if req.VisibleMethodWxpayEnabled != nil {
		m[SettingPaymentVisibleMethodWxpayEnabled] = formatBoolOrEmpty(req.VisibleMethodWxpayEnabled)
	}
	if req.RechargeOptions != nil {
		encoded, err := encodeRechargeOptions(req.RechargeOptions)
		if err != nil {
			return infraerrors.BadRequest("INVALID_RECHARGE_OPTIONS", err.Error())
		}
		m[SettingRechargeOptions] = encoded
	}
	return s.settingRepo.SetMultiple(ctx, m)
}

func formatBoolOrEmpty(v *bool) string {
	if v == nil {
		return ""
	}
	return strconv.FormatBool(*v)
}

func formatPositiveFloat(v *float64) string {
	if v == nil || *v <= 0 {
		return "" // empty → parsePaymentConfig uses default
	}
	return strconv.FormatFloat(*v, 'f', 2, 64)
}

const balanceRechargeMultiplierMaxDecimals = 6

func balanceRechargeMultiplierHasExcessPrecision(v float64) bool {
	scaled := v * math.Pow(10, balanceRechargeMultiplierMaxDecimals)
	return math.Abs(scaled-math.Round(scaled)) > 1e-6
}

func formatBalanceRechargeMultiplier(v *float64) string {
	if v == nil || *v <= 0 {
		return "" // empty → parsePaymentConfig uses default
	}
	rounded := math.Round(*v*math.Pow(10, balanceRechargeMultiplierMaxDecimals)) / math.Pow(10, balanceRechargeMultiplierMaxDecimals)
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

// formatPositiveFloatExact 保留完整精度，用于汇率等对小数位敏感的配置。
func formatPositiveFloatExact(v *float64) string {
	if v == nil || *v <= 0 {
		return "" // empty → parsePaymentConfig 视为未配置（换算关闭）
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

func formatNonNegativeFloat(v *float64) string {
	if v == nil || *v < 0 {
		return ""
	}
	return strconv.FormatFloat(*v, 'f', 2, 64)
}

func formatPositiveInt(v *int) string {
	if v == nil || *v <= 0 {
		return ""
	}
	return strconv.Itoa(*v)
}

func derefStr(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func splitTypes(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

func joinTypes(types []string) string {
	return strings.Join(types, ",")
}

func pcParseFloat(s string, defaultVal float64) float64 {
	if s == "" {
		return defaultVal
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return defaultVal
	}
	return v
}

func pcParseInt(s string, defaultVal int) int {
	if s == "" {
		return defaultVal
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return defaultVal
	}
	return v
}

func buildVisibleMethodSourceAvailability(instances []*dbent.PaymentProviderInstance) map[string]bool {
	available := make(map[string]bool, 4)
	for _, inst := range instances {
		switch inst.ProviderKey {
		case payment.TypeAlipay:
			if inst.SupportedTypes == "" || payment.InstanceSupportsType(inst.SupportedTypes, payment.TypeAlipay) || payment.InstanceSupportsType(inst.SupportedTypes, payment.TypeAlipayDirect) {
				available[VisibleMethodSourceOfficialAlipay] = true
			}
		case payment.TypeWxpay:
			if inst.SupportedTypes == "" || payment.InstanceSupportsType(inst.SupportedTypes, payment.TypeWxpay) || payment.InstanceSupportsType(inst.SupportedTypes, payment.TypeWxpayDirect) {
				available[VisibleMethodSourceOfficialWechat] = true
			}
		case payment.TypeEasyPay:
			for _, supportedType := range splitTypes(inst.SupportedTypes) {
				switch NormalizeVisibleMethod(supportedType) {
				case payment.TypeAlipay:
					available[VisibleMethodSourceEasyPayAlipay] = true
				case payment.TypeWxpay:
					available[VisibleMethodSourceEasyPayWechat] = true
				}
			}
		}
	}
	return available
}

func applyVisibleMethodRoutingToEnabledTypes(base []string, vals map[string]string, available map[string]bool) []string {
	shouldExpose := map[string]bool{
		payment.TypeAlipay: visibleMethodShouldBeExposed(payment.TypeAlipay, vals, available),
		payment.TypeWxpay:  visibleMethodShouldBeExposed(payment.TypeWxpay, vals, available),
	}

	seen := make(map[string]struct{}, len(base)+2)
	out := make([]string, 0, len(base)+2)
	appendType := func(paymentType string) {
		paymentType = NormalizeVisibleMethod(paymentType)
		if paymentType == "" {
			return
		}
		if _, ok := seen[paymentType]; ok {
			return
		}
		seen[paymentType] = struct{}{}
		out = append(out, paymentType)
	}

	for _, paymentType := range base {
		visibleMethod := NormalizeVisibleMethod(paymentType)
		switch visibleMethod {
		case payment.TypeAlipay, payment.TypeWxpay:
			if shouldExpose[visibleMethod] {
				appendType(visibleMethod)
			}
		default:
			appendType(visibleMethod)
		}
	}

	for _, visibleMethod := range []string{payment.TypeAlipay, payment.TypeWxpay} {
		if shouldExpose[visibleMethod] {
			appendType(visibleMethod)
		}
	}
	return out
}

func visibleMethodShouldBeExposed(method string, vals map[string]string, available map[string]bool) bool {
	enabledKey := visibleMethodEnabledSettingKey(method)
	sourceKey := visibleMethodSourceSettingKey(method)
	if enabledKey == "" || sourceKey == "" || vals[enabledKey] != "true" {
		return false
	}
	source := NormalizeVisibleMethodSource(method, vals[sourceKey])
	return source != "" && available[source]
}
