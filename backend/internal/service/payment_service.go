package service

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"strings"
	"sync"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentproviderinstance"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/Wei-Shaw/sub2api/internal/payment/provider"
	"github.com/Wei-Shaw/sub2api/internal/payment/unifiedpay"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// --- Order Status Constants ---

const (
	OrderStatusPending           = payment.OrderStatusPending
	OrderStatusPaid              = payment.OrderStatusPaid
	OrderStatusRecharging        = payment.OrderStatusRecharging
	OrderStatusCompleted         = payment.OrderStatusCompleted
	OrderStatusExpired           = payment.OrderStatusExpired
	OrderStatusCancelled         = payment.OrderStatusCancelled
	OrderStatusFailed            = payment.OrderStatusFailed
	OrderStatusRefundRequested   = payment.OrderStatusRefundRequested
	OrderStatusRefunding         = payment.OrderStatusRefunding
	OrderStatusRefundPending     = payment.OrderStatusRefundPending
	OrderStatusPartiallyRefunded = payment.OrderStatusPartiallyRefunded
	OrderStatusRefunded          = payment.OrderStatusRefunded
	OrderStatusRefundFailed      = payment.OrderStatusRefundFailed
)

const (
	// defaultMaxPendingOrders and defaultOrderTimeoutMin are defined in
	// payment_config_service.go alongside other payment configuration defaults.
	defaultPageSize     = 20
	maxPageSize         = 100
	topUsersLimit       = 10
	amountToleranceCNY  = 0.01
	paymentGraceMinutes = 5

	orderIDPrefix = "sub2_"
)

const paymentResumeSigningKeyEnv = "PAYMENT_RESUME_SIGNING_KEY"

// --- Types ---

// generateOutTradeNo creates a unique external order ID for payment providers.
// Format: sub2_20250409aB3kX9mQ (prefix + date + 8-char random)
func generateOutTradeNo() string {
	date := time.Now().Format("20060102")
	rnd := generateRandomString(8)
	return orderIDPrefix + date + rnd
}

func generateRandomString(n int) string {
	const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, n)
	for i := range b {
		b[i] = charset[rand.IntN(len(charset))]
	}
	return string(b)
}

type CreateOrderRequest struct {
	ShopSKU         ShopSKUSelection         `json:"-"`
	ShopDaypass     ShopDaypassCardSelection `json:"-"`
	shopProduct     *ShopProduct
	CouponCode      string
	CouponRevision  string
	couponQuote     *PaymentDiscountQuote
	UserID          int64
	Amount          float64
	PaymentType     string
	OpenID          string
	ClientIP        string
	IsMobile        bool
	IsWeChatBrowser bool
	SrcHost         string
	SrcURL          string
	ReturnURL       string
	PaymentSource   string
	OrderType       string
	PlanID          int64
	SubscriptionID  int64
	// ResetCardQuantity defaults to one for reset-card orders. It is kept on
	// the creation request so the idempotency binding and signed OAuth resume
	// path carry the exact purchase terms through checkout.
	ResetCardQuantity      int
	ResetCardUseOnPurchase bool
	// ResetCardTierRevision repeats the tier revision returned by the reset
	// card quote. It is required for new purchases when the source group has a
	// configured tier policy.
	ResetCardTierRevision string
	// IdempotencyKey is accepted only for the initial authenticated request.
	// WeChat OAuth resumes carry the derived hash instead so the raw key never
	// needs to cross the browser redirect boundary.
	IdempotencyKey     string
	IdempotencyKeyHash string
	Locale             string
}

type CreateOrderResponse struct {
	OrderID                       int64                           `json:"order_id"`
	Amount                        float64                         `json:"amount"`
	PayAmount                     float64                         `json:"pay_amount"`
	FeeRate                       float64                         `json:"fee_rate"`
	BonusAmount                   float64                         `json:"bonus_amount"`
	Status                        string                          `json:"status"`
	ResultType                    payment.CreatePaymentResultType `json:"result_type,omitempty"`
	PaymentType                   string                          `json:"payment_type"`
	OutTradeNo                    string                          `json:"out_trade_no,omitempty"`
	PayURL                        string                          `json:"pay_url,omitempty"`
	CheckoutFrameURL              string                          `json:"checkout_frame_url,omitempty"`
	QRCode                        string                          `json:"qr_code,omitempty"`
	ClientSecret                  string                          `json:"client_secret,omitempty"`
	IntentID                      string                          `json:"intent_id,omitempty"`
	Currency                      string                          `json:"currency,omitempty"`
	CountryCode                   string                          `json:"country_code,omitempty"`
	PaymentEnv                    string                          `json:"payment_env,omitempty"`
	OAuth                         *payment.WechatOAuthInfo        `json:"oauth,omitempty"`
	JSAPI                         *payment.WechatJSAPIPayload     `json:"jsapi,omitempty"`
	JSAPIPayload                  *payment.WechatJSAPIPayload     `json:"jsapi_payload,omitempty"`
	ExpiresAt                     time.Time                       `json:"expires_at"`
	PaymentMode                   string                          `json:"payment_mode,omitempty"`
	ResumeToken                   string                          `json:"resume_token,omitempty"`
	AlipayMobilePrecreateDeepLink bool                            `json:"alipay_mobile_precreate_deep_link,omitempty"`
	PaymentDiscount               map[string]any                  `json:"payment_discount,omitempty"`
}

type OrderListParams struct {
	Page               int
	PageSize           int
	Status             string
	OrderType          string
	PaymentType        string
	Keyword            string
	InvoiceStatus      string
	InvoiceEmailStatus string
	PaymentStatus      string
	FulfillmentStatus  string
}

type RefundPlan struct {
	OrderID      int64
	Order        *dbent.PaymentOrder
	RefundAmount float64
	// SettledRefundAmount is the amount already confirmed by the gateway before
	// this attempt.  RefundAmount is always the amount for the current attempt;
	// keeping the two values separate prevents a pending request from consuming
	// the order's remaining refundable allowance.
	SettledRefundAmount float64
	RemainingRefundable float64
	GatewayAmount       float64
	Reason              string
	// ReasonCode and ReasonSummary use the fixed unified-payment refund
	// contract. Reason remains the readable audit/provider text.
	ReasonCode      string
	ReasonSummary   string
	Force           bool
	DeductBalance   bool
	DeductionType   string
	BalanceToDeduct float64
	SubDaysToDeduct int
	SubscriptionID  int64
	// Reviewed refunds carry an immutable server state revision and reserve
	// entitlement effects before any provider network request.
	RequestedCashMinor           *int64
	QuoteRevision                string
	ReviewKind                   string
	WalletPaidToReserve          float64
	WalletGiftToReserve          float64
	SubscriptionSecondsToReserve int64
	SubscriptionNewExpiry        time.Time
	// deductionHeld 表示扣减已在进入 REFUND_PENDING 前执行并保留，终态收敛时不再重复扣减。
	deductionHeld bool
}

type RefundResult struct {
	Success         bool    `json:"success"`
	Warning         string  `json:"warning,omitempty"`
	RequireForce    bool    `json:"require_force,omitempty"`
	BalanceDeducted float64 `json:"balance_deducted,omitempty"`
	SubDaysDeducted int     `json:"subscription_days_deducted,omitempty"`
}

type DashboardStats struct {
	TodayAmount   CurrencyAmounts `json:"today_amount"`
	TotalAmount   CurrencyAmounts `json:"total_amount"`
	TodayCount    int             `json:"today_count"`
	TotalCount    int             `json:"total_count"`
	AvgAmount     CurrencyAmounts `json:"avg_amount"`
	PendingOrders int             `json:"pending_orders"`

	DailySeries    []DailyStats        `json:"daily_series"`
	PaymentMethods []PaymentMethodStat `json:"payment_methods"`
	TopUsers       TopUsersByCurrency  `json:"top_users"`
}

// CurrencyAmounts holds payment amounts keyed by their ISO 4217 currency.
// Amounts in different currencies must never be added together.
type CurrencyAmounts map[string]float64

type DailyStats struct {
	Date   string          `json:"date"`
	Amount CurrencyAmounts `json:"amount"`
	Count  int             `json:"count"`
}

type PaymentMethodStat struct {
	Type   string          `json:"type"`
	Amount CurrencyAmounts `json:"amount"`
	Count  int             `json:"count"`
}

type TopUserStat struct {
	UserID int64   `json:"user_id"`
	Email  string  `json:"email"`
	Amount float64 `json:"amount"`
}

// TopUsersByCurrency contains an independent ranked user list for each
// currency. A single cross-currency leaderboard would be misleading.
type TopUsersByCurrency map[string][]TopUserStat

// --- Service ---

// BalanceAuthorizationCacheInvalidator is the narrow payment-refund boundary
// for a wallet authorization cache. It deliberately does not expose ordinary
// cache reads or writes to PaymentService.
type BalanceAuthorizationCacheInvalidator interface {
	EnsureBalanceAuthorizationCacheInvalidated(context.Context, int64) error
}

type PaymentService struct {
	forkFulfillment               forkPaymentFulfillmentRegistry
	providerMu                    sync.Mutex
	providersLoaded               bool
	entClient                     *dbent.Client
	registry                      *payment.Registry
	loadBalancer                  payment.LoadBalancer
	redeemService                 *RedeemService
	subscriptionSvc               *SubscriptionService
	configService                 *PaymentConfigService
	userRepo                      UserRepository
	groupRepo                     GroupRepository
	resumeService                 *PaymentResumeService
	affiliateService              *AffiliateService
	settingService                *SettingService
	notificationEmailService      *NotificationEmailService
	authCacheInvalidator          APIKeyAuthCacheInvalidator
	balanceAuthorizationCache     BalanceAuthorizationCacheInvalidator
	concurrencyAuthorizationFence *ConcurrencyService
	unifiedPayment                *unifiedpay.Gateway
	refreshUnifiedPaymentKeys     func(context.Context)
	refundNotSentMu               sync.Mutex
	refundNotSent                 map[string]time.Time
	unifiedWebhookInbox           UnifiedWebhookInboxStore
	invoiceFeishuSender           FeishuPaymentTextSender
	shopService                   *ShopService
	resetCardNow                  func() time.Time
	refundReviewNow               func() time.Time
}

func (s *PaymentService) resetCardCurrentTime() time.Time {
	if s != nil && s.resetCardNow != nil {
		return s.resetCardNow()
	}
	return time.Now()
}

func NewPaymentService(entClient *dbent.Client, registry *payment.Registry, loadBalancer payment.LoadBalancer, redeemService *RedeemService, subscriptionSvc *SubscriptionService, configService *PaymentConfigService, userRepo UserRepository, groupRepo GroupRepository, affiliateService *AffiliateService) *PaymentService {
	svc := &PaymentService{entClient: entClient, registry: registry, loadBalancer: newVisibleMethodLoadBalancer(loadBalancer, configService), redeemService: redeemService, subscriptionSvc: subscriptionSvc, configService: configService, userRepo: userRepo, groupRepo: groupRepo, affiliateService: affiliateService}
	svc.resumeService = psNewPaymentResumeService(configService)
	// The invoice workflow owns its own durable delivery state. It reuses only
	// the hardened Vault URL loader and transport from the payment sender.
	svc.invoiceFeishuSender = NewFeishuPaymentTextSender()
	return svc
}

func (s *PaymentService) SetNotificationEmailService(notificationEmailService *NotificationEmailService) {
	s.notificationEmailService = notificationEmailService
}

// SetInvoiceFeishuSender replaces the narrow transport used by the durable
// invoice-request notification worker. It is primarily useful for tests; the
// sender must not classify invoice requests as payment incidents.
func (s *PaymentService) SetInvoiceFeishuSender(sender FeishuPaymentTextSender) {
	if s == nil {
		return
	}
	s.invoiceFeishuSender = sender
}

// SetAuthCacheInvalidator wires the cross-instance auth snapshot invalidator
// after construction. Payment fulfillment updates user concurrency in a DB
// transaction; this hook makes the new value visible without waiting for TTL.
func (s *PaymentService) SetAuthCacheInvalidator(invalidator APIKeyAuthCacheInvalidator) {
	s.authCacheInvalidator = invalidator
}

// SetBalanceAuthorizationCacheInvalidator wires the strict shared balance
// generation fence used by reviewed wallet refunds without widening the
// constructor used throughout legacy tests and integrations.
func (s *PaymentService) SetBalanceAuthorizationCacheInvalidator(invalidator BalanceAuthorizationCacheInvalidator) {
	if s == nil {
		return
	}
	s.balanceAuthorizationCache = invalidator
}

// SetConcurrencyAuthorizationFence configures the P19 Redis admission fence
// from durable benefit-source state. The generated production graph treats an
// error as a startup failure: leaving this unset would let a provider-bound
// refund move money without the strict admission ceiling in effect. Direct
// constructors used by narrow legacy tests may intentionally omit the call.
func (s *PaymentService) SetConcurrencyAuthorizationFence(fence *ConcurrencyService) error {
	if s == nil || s.entClient == nil {
		return errors.New("payment concurrency authorization fence is unavailable")
	}
	if fence == nil {
		return errors.New("payment concurrency authorization fence service is unavailable")
	}
	if err := fence.ConfigureUserConcurrencyAuthorizationFence(
		s.paymentRefundBenefitConcurrencyCeilingSnapshot,
		s.paymentRefundBenefitConcurrencyCeilingForUser,
	); err != nil {
		return fmt.Errorf("configure payment refund concurrency authorization fence: %w", err)
	}
	s.concurrencyAuthorizationFence = fence
	return nil
}

// SetUnifiedPayment wires the optional pay-v1 adapter and its durable Webhook
// inbox without widening the legacy constructor used by unit tests.
func (s *PaymentService) SetUnifiedPayment(gateway *unifiedpay.Gateway, inbox UnifiedWebhookInboxStore) {
	s.unifiedPayment = gateway
	s.unifiedWebhookInbox = inbox
	if s.configService != nil {
		s.configService.SetUnifiedPaymentCapability(gateway)
	}
}

var ErrUnifiedPaymentUnavailable = infraerrors.ServiceUnavailable("UNIFIED_PAYMENT_UNAVAILABLE", "unified payment is temporarily unavailable; please try again later")

func (s *PaymentService) unifiedUnavailableReason() string {
	if s == nil || !s.unifiedPayment.Configured() {
		return string(unifiedpay.RuntimeStateDisabled)
	}
	if reason := s.unifiedPayment.RuntimeStatus().Reason; reason != "" {
		return reason
	}
	return unifiedpay.ReasonVaultAgentUnavailable
}

func (s *PaymentService) adminUnifiedUnavailable() error {
	return ErrUnifiedPaymentUnavailable.WithMetadata(map[string]string{"reason": s.unifiedUnavailableReason()})
}

func (s *PaymentService) requireUnifiedRemote(ctx context.Context, admin bool) error {
	if s != nil && s.unifiedPayment.RemoteReady(ctx) == nil {
		return nil
	}
	if admin {
		return s.adminUnifiedUnavailable()
	}
	return ErrUnifiedPaymentUnavailable
}

func (s *PaymentService) usesUnifiedPayment(ctx context.Context, paymentType string) (bool, error) {
	key, err := s.createOrderProviderKey(ctx, paymentType)
	return key == payment.TypeUnifiedPay, err
}

func (s *PaymentService) createOrderProviderKey(ctx context.Context, paymentType string) (string, error) {
	// An explicit visible-method source can opt back into a configured legacy
	// provider. An empty source preserves the unified default when enabled.
	if s != nil && s.configService != nil {
		source, err := s.configService.resolveVisibleMethodSourceProviderKey(ctx, paymentType)
		if err != nil {
			return "", err
		}
		if source != "" {
			return source, nil
		}
	}
	if s != nil && s.unifiedPayment.Configured() {
		for _, method := range s.unifiedPayment.OwnedPaymentTypes() {
			if NormalizeVisibleMethod(method) == NormalizeVisibleMethod(paymentType) {
				return payment.TypeUnifiedPay, nil
			}
		}
	}
	return "", nil
}

// ApplyUnifiedPaymentPresentation exposes configured unified routes
// through the existing checkout contract without creating a fake provider row
// in Sub2's provider-instance table.
func (s *PaymentService) ApplyUnifiedPaymentPresentation(ctx context.Context, cfg *PaymentConfig, limits *MethodLimitsResponse) error {
	if s == nil || !s.unifiedPayment.Configured() || cfg == nil || !cfg.Enabled {
		return nil
	}
	var methods []string
	for _, method := range s.unifiedPayment.OwnedPaymentTypes() {
		useUnified, err := s.usesUnifiedPayment(ctx, method)
		if err != nil {
			return err
		}
		if !useUnified {
			continue
		}
		methods = append(methods, method)
	}
	for _, method := range methods {
		found := false
		for _, enabled := range cfg.EnabledTypes {
			if NormalizeVisibleMethod(enabled) == method {
				found = true
				break
			}
		}
		if !found {
			cfg.EnabledTypes = append(cfg.EnabledTypes, method)
		}
	}
	if limits == nil {
		return nil
	}
	if limits.Methods == nil {
		limits.Methods = make(map[string]MethodLimits)
	}
	for _, method := range methods {
		limits.Methods[method] = MethodLimits{
			PaymentType: method, Currency: payment.DefaultPaymentCurrency,
			FeeRate: cfg.RechargeFeeRate, SingleMin: cfg.MinAmount,
			SingleMax: cfg.MaxAmount, DailyLimit: cfg.DailyLimit,
		}
	}
	limits.GlobalMin, limits.GlobalMax = pcComputeGlobalRange(limits.Methods)
	return nil
}

// --- Provider Registry ---

// EnsureProviders lazily initializes the provider registry on first call.
func (s *PaymentService) EnsureProviders(ctx context.Context) {
	s.providerMu.Lock()
	defer s.providerMu.Unlock()
	if !s.providersLoaded {
		s.loadProviders(ctx)
		s.providersLoaded = true
	}
}

// RefreshProviders clears and re-registers all providers from the database.
func (s *PaymentService) RefreshProviders(ctx context.Context) {
	s.providerMu.Lock()
	defer s.providerMu.Unlock()
	s.registry.Clear()
	s.loadProviders(ctx)
	s.providersLoaded = true
}

func (s *PaymentService) loadProviders(ctx context.Context) {
	instances, err := s.entClient.PaymentProviderInstance.Query().
		Where(paymentproviderinstance.EnabledEQ(true)).
		All(ctx)
	if err != nil {
		slog.Error("[PaymentService] failed to query provider instances", "error", err)
		return
	}
	for _, inst := range instances {
		cfg, err := s.loadBalancer.GetInstanceConfig(ctx, int64(inst.ID))
		if err != nil {
			slog.Warn("[PaymentService] failed to decrypt config for instance", "instanceID", inst.ID, "error", err)
			continue
		}
		if cfg == nil {
			slog.Warn("[PaymentService] provider instance has no readable runtime config", "instanceID", inst.ID)
			continue
		}
		if inst.PaymentMode != "" {
			cfg["paymentMode"] = inst.PaymentMode
		}
		instID := fmt.Sprintf("%d", inst.ID)
		p, err := provider.CreateProvider(inst.ProviderKey, instID, cfg)
		if err != nil {
			slog.Warn("[PaymentService] failed to create provider for instance", "instanceID", inst.ID, "key", inst.ProviderKey, "error", err)
			continue
		}
		s.registry.Register(p)
	}
}

// --- Helpers ---

func psIsRefundStatus(s string) bool {
	switch s {
	case OrderStatusRefundRequested, OrderStatusRefunding, OrderStatusRefundPending, OrderStatusPartiallyRefunded, OrderStatusRefunded, OrderStatusRefundFailed:
		return true
	}
	return false
}

func psErrMsg(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func psNilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *PaymentService) paymentResume() *PaymentResumeService {
	if s.resumeService != nil {
		return s.resumeService
	}
	return psNewPaymentResumeService(s.configService)
}

func NewLegacyAwarePaymentResumeService(legacyKey []byte) *PaymentResumeService {
	return newLegacyAwarePaymentResumeService(legacyKey)
}

func psNewPaymentResumeService(configService *PaymentConfigService) *PaymentResumeService {
	return newLegacyAwarePaymentResumeService(psResumeLegacyVerificationKey(configService))
}

func newLegacyAwarePaymentResumeService(legacyKey []byte) *PaymentResumeService {
	signingKey, verifyFallbacks := resolvePaymentResumeSigningKeys(legacyKey)
	return NewPaymentResumeService(signingKey, verifyFallbacks...)
}

func psResumeLegacyVerificationKey(configService *PaymentConfigService) []byte {
	if configService == nil {
		return nil
	}
	return configService.encryptionKey
}

func resolvePaymentResumeSigningKeys(legacyKey []byte) ([]byte, [][]byte) {
	signingKey := parsePaymentResumeSigningKey(os.Getenv(paymentResumeSigningKeyEnv))
	if len(signingKey) == 0 {
		if len(legacyKey) == 0 {
			return nil, nil
		}
		return legacyKey, nil
	}
	if len(legacyKey) == 0 || bytes.Equal(legacyKey, signingKey) {
		return signingKey, nil
	}
	return signingKey, [][]byte{legacyKey}
}

func parsePaymentResumeSigningKey(raw string) []byte {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if len(raw) >= 64 && len(raw)%2 == 0 {
		if decoded, err := hex.DecodeString(raw); err == nil && len(decoded) > 0 {
			return decoded
		}
	}
	return []byte(raw)
}

func psSliceContains(sl []string, s string) bool {
	for _, v := range sl {
		if v == s {
			return true
		}
	}
	return false
}

// Subscription validity period unit constants.
const (
	validityUnitWeek     = "week"
	validityUnitWeeks    = "weeks"
	validityUnitMonth    = "month"
	validityUnitMonths   = "months"
	validityUnitQuarter  = "quarter"
	validityUnitQuarters = "quarters"
	validityUnitYear     = "year"
	validityUnitYears    = "years"
)

func psComputeValidityDays(days int, unit string) int {
	switch unit {
	case validityUnitWeek, validityUnitWeeks:
		return days * 7
	case validityUnitMonth, validityUnitMonths:
		return days * 30
	case validityUnitQuarter, validityUnitQuarters:
		return days * 90
	case validityUnitYear, validityUnitYears:
		return days * 365
	default:
		return days
	}
}

func psStartOfDayUTC(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func applyPagination(pageSize, page int) (size, pg int) {
	size = pageSize
	if size <= 0 {
		size = defaultPageSize
	}
	if size > maxPageSize {
		size = maxPageSize
	}
	pg = page
	if pg < 1 {
		pg = 1
	}
	return size, pg
}
