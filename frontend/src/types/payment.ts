/**
 * Payment System Type Definitions
 */

// ==================== Enums / Union Types ====================

export type OrderStatus =
  | 'PENDING'
  | 'PAID'
  | 'RECHARGING'
  | 'COMPLETED'
  | 'EXPIRED'
  | 'CANCELLED'
  | 'FAILED'
  | 'REFUND_REQUESTED'
  | 'REFUNDING'
  | 'REFUND_PENDING'
  | 'PARTIALLY_REFUNDED'
  | 'REFUNDED'
  | 'REFUND_FAILED'

export type PaymentType = 'alipay' | 'wxpay' | 'alipay_direct' | 'wxpay_direct' | 'stripe' | 'easypay' | 'airwallex'

export type OrderType = 'balance' | 'subscription' | 'reset_card' | 'collection' | 'manual_shop'

export type InvoiceStatus = 'PENDING' | 'PROCESSING' | 'ISSUED' | 'REJECTED'

export type InvoiceEmailDeliveryStatus = 'NOT_SENT' | 'PENDING' | 'SENDING' | 'SENT' | 'FAILED'

export type InvoiceTitleType = 'personal' | 'enterprise'

// ==================== Configuration ====================

/** 充值赠送档位：支付金额 ≥ min_amount 时在到账基数上赠送 bonus_percent% */
export interface RechargeBonusTier {
  min_amount: number
  bonus_percent: number
}

export interface PaymentConfig {
  payment_enabled: boolean
  min_amount: number
  max_amount: number
  daily_limit: number
  max_pending_orders: number
  order_timeout_minutes: number
  balance_disabled: boolean
  balance_recharge_multiplier: number
  subscription_usd_to_cny_rate: number
  enabled_payment_types: PaymentType[]
  help_image_url: string
  help_text: string
  banner?: PaymentBanner | null
  stripe_publishable_key: string
}

/** Small, fixed presentation surface for the payment page promotion banner. */
export interface PaymentBanner {
  enabled: boolean
  title?: string
  description?: string
  image_url?: string
  link_url?: string
  button_text?: string
}

export interface MethodLimit {
  currency?: string
  display_name?: string
  daily_limit: number
  daily_used: number
  daily_remaining: number
  single_min: number
  single_max: number
  fee_rate: number
  /** Optional in checkout-info: returned method keys are enabled unless explicitly false. */
  available?: boolean
}

/** Response from /payment/limits API */
export interface MethodLimitsResponse {
  methods: Record<string, MethodLimit>
  global_min: number  // widest min across all methods; 0 = no minimum
  global_max: number  // widest max across all methods; 0 = no maximum
}

/** Response from /payment/checkout-info API — single call for the payment page */
export interface CheckoutInfoResponse {
  methods: Record<string, MethodLimit>
  global_min: number
  global_max: number
  plans: SubscriptionPlan[]
  balance_disabled: boolean
  balance_recharge_multiplier: number
  /** Subscription CNY conversion rate (1 USD = X CNY); 0 = disabled, plan price is charged as-is */
  subscription_usd_to_cny_rate: number
  recharge_fee_rate: number
  recharge_options: RechargeOption[]
  /**
   * "fixed" = the server accepts only the tiers in recharge_options.
   * "custom" = any amount inside global_min/global_max is accepted.
   * Never infer this from an empty tier list: the list is also empty when every
   * configured tier fell outside the visible payment method limits, and in that
   * case the server still rejects everything that is not a configured tier.
   * Absent on older servers, which is why the union includes undefined.
   */
  recharge_mode?: 'fixed' | 'custom'
  /** 充值优惠阶梯与活动文案（旧服务端缺失时按空配置处理）。 */
  recharge_bonus_tiers?: RechargeBonusTier[]
  recharge_bonus_mode?: string
  recharge_bonus_notice?: string
  help_text: string
  help_image_url: string
  banner?: PaymentBanner | null
  stripe_publishable_key: string
  /** When true, Alipay payments on mobile always show the QR code instead of redirecting */
  alipay_force_qrcode?: boolean
  /** When true, official Alipay mobile orders use precreate plus an Alipay app deep link */
  alipay_mobile_precreate_deep_link?: boolean
}

// ==================== Orders ====================

export type PaymentFactStatus = 'PAID' | 'UNPAID'
export type FulfillmentStatus = 'NOT_STARTED' | 'PENDING' | 'FULFILLED' | 'FAILED'
export type RefundEntitlementStatus =
  | 'NOT_APPLICABLE'
  | 'RECLAIMING'
  | 'RECLAIMED'
  | 'RESTORED'
  | 'MANUAL_REVIEW'
  | 'HISTORICAL_UNVERIFIED'

export type RefundRecoveryState =
  | 'WAITING_PROVIDER_BALANCE'
  | 'RETRY_QUEUED'
  | 'PROCESSING'
  | 'MANUAL_REVIEW'
  | 'SUCCEEDED'
  | 'FAILED'

export interface PaymentRefundRecovery {
  state: RefundRecoveryState
  reason_code?: string
  provider_status?: string
  failure_code?: string
  refund_request_id?: string
  amount_fen: number
  currency: string
  can_retry: boolean
  can_confirm_external: boolean
  updated_at?: string
}

export interface OrderProductSnapshot {
  kind?: string
  name?: string
  label?: string
  product_name?: string
  group_name?: string
  group_id?: number
  daily_limit_usd?: number
  weekly_limit_usd?: number
  monthly_limit_usd?: number
  rate_multiplier?: number
  features?: string[]
  description?: string
  currency?: string
  price?: number
  list_price?: number
  pay_amount?: number
  /** Immutable reset-card purchase count; omitted on historical orders. */
  quantity?: number
  /** Immutable unit price of one reset card in the snapshot currency. */
  unit_price?: number
  /** Purchase-time intent only; fulfillment is recorded independently. */
  use_on_purchase?: boolean
  credited_amount?: number
  subscription_days?: number
  validity_days?: number
  validity_unit?: string
  entitlements?: Partial<PlanEntitlements>
  /** Immutable, public-safe payment coupon settlement facts for this order. */
  payment_discount?: PaymentDiscountSnapshot
}

/**
 * The money fields stay as server-issued decimal strings. The browser can
 * format them for display, but must never recalculate the discount.
 */
export interface PaymentDiscountSnapshot {
  code_id: number
  code: string
  original_amount: string
  discount_amount: string
  pay_amount: string
  currency: string
}

export interface PaymentDiscountQuote extends PaymentDiscountSnapshot {
  version: number
  revision: string
}

export interface PaymentCouponQuoteRequest {
  coupon_code: string
  amount: number
  payment_type: string
  order_type: OrderType
  plan_id?: number
  subscription_id?: number
  reset_card_tier_revision?: string
}

export interface PaymentOrder {
  id: number
  user_id: number
  amount: number
  pay_amount: number
  currency?: string
  fee_rate: number
  /** 充值赠送额度（USD），已计入 amount */
  bonus_amount?: number
  payment_type: string
  out_trade_no: string
  status: OrderStatus
  /** The central gateway accepted a close request, but the local order is not terminal yet. */
  cancellation_pending?: boolean
  order_type: OrderType
  created_at: string
  expires_at: string
  paid_at?: string
  completed_at?: string
  refund_amount: number
  /** Amount of the currently pending/failed refund attempt, not settled money. */
  refund_requested_amount?: number
  refund_reason?: string
  refund_requested_at?: string
  refund_requested_by?: number
  refund_request_reason?: string
  plan_id?: number
  subscription_id?: number
  provider_instance_id?: string
  invoice?: PaymentInvoiceRecord
  invoice_eligible?: boolean
  self_refund_eligible?: boolean
  self_refund_ineligible_reason?: string
  self_refund_deadline?: string | null
  payment_status?: PaymentFactStatus
  fulfillment_status?: FulfillmentStatus
  /** Current disposition of benefits after a refund; fulfillment_status remains the historical delivery fact. */
  refund_entitlement_status?: RefundEntitlementStatus
  needs_manual_review?: boolean
  can_open_shop_fulfillment?: boolean
  /** Safe, admin-facing recovery state for the latest unified refund attempt. */
  refund_recovery?: PaymentRefundRecovery
  product_snapshot?: OrderProductSnapshot
  user_email?: string
  user_name?: string
  user_notes?: string
  failed_at?: string
  failed_reason?: string
}

export interface PaymentInvoiceRecord {
  id: number
  order_id: number
  user_id: number
  title_type: InvoiceTitleType
  title: string
  tax_identifier?: string
  recipient_email: string
  recipient_phone?: string
  remark?: string
  amount: number
  currency: string
  status: InvoiceStatus
  revision: number
  provider: string
  provider_invoice_id?: string
  invoice_item_name?: string
  invoice_code?: string
  invoice_number?: string
  document_filename?: string
  document_size_bytes?: number
  document_sha256?: string
  feishu_notification_status?: InvoiceEmailDeliveryStatus
  feishu_retryable?: boolean
  email_retryable?: boolean
  email_delivery_status: InvoiceEmailDeliveryStatus
  email_delivery_attempts: number
  email_delivery_error_kind?: string
  email_delivery_attempted_at?: string
  email_delivered_at?: string
  rejection_reason?: string
  requested_at: string
  processed_at?: string
  issued_at?: string
  created_at: string
  updated_at: string
}

export interface CreateInvoiceRequest {
  title_type: InvoiceTitleType
  title: string
  tax_identifier?: string
  recipient_email: string
  recipient_phone?: string
  remark?: string
}

export interface AdminUpdateInvoiceRequest {
  status: Exclude<InvoiceStatus, 'PENDING'>
  provider?: string
  provider_invoice_id?: string
  invoice_item_name?: string
  invoice_code?: string
  invoice_number?: string
  invoice_pdf?: File
  rejection_reason?: string
}

// ==================== Plans & Channels ====================

export interface SubscriptionPlan {
  eligibility?: PurchaseEligibility
  reset_card_eligibility?: PurchaseEligibility
  /** Read-only reset-card compatibility tier for this plan's subscription group. */
  reset_card_tier?: ResetCardTierPolicy
  id: number
  group_id: number
  group_platform?: string
  group_name?: string
  rate_multiplier?: number
  peak_rate_enabled?: boolean
  peak_start?: string
  peak_end?: string
  peak_rate_multiplier?: number
  daily_limit_usd?: number | null
  weekly_limit_usd?: number | null
  monthly_limit_usd?: number | null
  supported_model_scopes?: string[]
  name: string
  description: string
  price: number
  original_price?: number
  /** Display-only ISO 4217 currency label (e.g. "NZD"); empty means no label */
  currency?: string
  validity_days: number
  validity_unit: string
  /** Stored as JSON string in backend; API layer should parse before use */
  features: string[]
  for_sale: boolean
  sort_order: number
  entitlements?: PlanEntitlements
  discount_percent?: number
  period_label?: string
}

/** A stable, group-scoped reset-card compatibility rule. */
export interface ResetCardTierPolicy {
  group_id: number
  family_key: string
  tier_rank: number
  created_at?: string
  updated_at?: string
}

export type ResetCardExpiryUnit = 'day' | 'week' | 'month'
export type ResetCardDeliveryMode = 'immediate' | 'monthly'

export interface PlanEntitlements {
  purchase_rules?: PurchaseRules
  reset_card_purchase_rules?: PurchaseRules
  reset_card_title?: string
  reset_card_description?: string
  /** Optional standalone reset-card price from the active monthly plan, in credits. */
  reset_card_purchase_price?: number
  balance_bonus: number
  /** Cards granted in each delivery period; for monthly plans this is per calendar month. */
  reset_card_count: number
  /** Omitted legacy values are one-time grants. */
  reset_card_delivery_mode?: ResetCardDeliveryMode
  /** One for immediate grants, or the frozen count of calendar-month deliveries. */
  reset_card_issue_count?: number
  /**
   * A count in reset_card_expiry_unit, not necessarily days — the name is kept
   * for plans stored before units existed, which were all in days. Mirrors the
   * plan's own validity_days/validity_unit pair.
   */
  reset_card_expiry_days: number
  /** Absent on plans saved before units existed, where it means days. */
  reset_card_expiry_unit?: ResetCardExpiryUnit
  /** Minimum user concurrency target; 0 means unchanged. */
  concurrency: number
  message?: string
  /** Admin-selected presentation highlight; does not affect fulfillment. */
  recommended?: boolean
}

/** Private admin-only policy. Customer APIs return only evaluated eligibility. */
export interface PurchaseRules {
  visible_user_ids?: number[]
  min_total_recharge?: number
}

export interface PurchaseEligibility {
  can_purchase: boolean
  visible?: boolean
  required_total_recharge?: number
  current_total_recharge?: number
  reason?: string
}

export interface RechargeOption {
  purchase_rules?: PurchaseRules
  eligibility?: PurchaseEligibility
  amount: number
  /** Display-only list price. The UI derives the discount from this and amount. */
  original_price?: number
  label?: string
  description?: string
  /** Extra balance granted after applying the global recharge multiplier. */
  balance_bonus?: number
  /** Minimum user concurrency target for this exact preset amount. */
  concurrency?: number
  /** Display-only estimated billing multiplier for this tier. */
  estimated_rate_multiplier?: number
  /** Display-only approximate token quantity for this tier. */
  estimated_tokens?: number
  /** Admin-selected presentation highlight; does not affect pricing. */
  recommended?: boolean
  sort_order: number
  enabled: boolean
}

export interface PaymentChannel {
  id: number
  group_id?: number
  name: string
  platform: string
  rate_multiplier: number
  description: string
  models: string[]
  features: string[]
  enabled: boolean
}

// ==================== Providers ====================

export interface ProviderInstance {
  id: number
  provider_key: string
  name: string
  config: Record<string, string>
  supported_types: string[]
  enabled: boolean
  payment_mode: string
  refund_enabled: boolean
  allow_user_refund: boolean
  limits: string
  sort_order: number
}

// ==================== Request / Response ====================

export interface CreateOrderRequest {
  amount: number
  payment_type: string
  order_type: string
  plan_id?: number
  subscription_id?: number
  reset_card_tier_revision?: string
  /** Omitted means one card for compatibility with existing checkout requests. */
  reset_card_quantity?: number
  /** The backend consumes one card transactionally after the purchase succeeds. */
  reset_card_use_on_purchase?: boolean
  return_url?: string
  payment_source?: string
  openid?: string
  wechat_resume_token?: string
  is_mobile?: boolean
  /** Only sent for a fresh, locally quoted checkout; resume tokens own this state. */
  coupon_code?: string
  coupon_revision?: string
}

export type CreateOrderResultType = 'order_created' | 'oauth_required' | 'jsapi_ready'

export interface WechatOAuthInfo {
  authorize_url?: string
  appid?: string
  openid?: string
  scope?: string
  state?: string
  redirect_url?: string
}

export interface WechatJSAPIPayload {
  appId?: string
  timeStamp?: string
  nonceStr?: string
  package?: string
  signType?: string
  paySign?: string
}

export interface CreateOrderResult {
  order_id: number
  status?: OrderStatus
  amount: number
  pay_url?: string
  qr_code?: string
  /** Server-issued Alipay page-pay frame URL; kept separate from QR and hosted links. */
  checkout_frame_url?: string
  client_secret?: string
  intent_id?: string
  currency?: string
  country_code?: string
  payment_env?: string
  pay_amount: number
  fee_rate: number
  bonus_amount?: number
  expires_at: string
  result_type?: CreateOrderResultType
  payment_type?: string
  out_trade_no?: string
  payment_mode?: string
  resume_token?: string
  alipay_mobile_precreate_deep_link?: boolean
  oauth?: WechatOAuthInfo
  jsapi?: WechatJSAPIPayload
  jsapi_payload?: WechatJSAPIPayload
  /** Present on newer servers; the quote remains display-only client state. */
  payment_discount?: PaymentDiscountSnapshot
}

/** Result of the local order-cancellation commit. */
export interface CancelOrderResult {
  /** The order was cancelled locally, or a payment had already won the race. */
  message: 'cancelled' | 'already_paid'
}

export type CurrencyAmounts = Record<string, number>

export interface DailyPaymentStats {
  date: string
  amount: CurrencyAmounts
  count: number
}

export interface PaymentMethodStats {
  type: string
  amount: CurrencyAmounts
  count: number
}

export interface TopUserPaymentStats {
  user_id: number
  email: string
  amount: number
}

export interface DashboardStats {
  today_amount: CurrencyAmounts
  total_amount: CurrencyAmounts
  today_count: number
  total_count: number
  avg_amount: CurrencyAmounts
  daily_series: DailyPaymentStats[]
  payment_methods: PaymentMethodStats[]
  top_users: Record<string, TopUserPaymentStats[]>
}
