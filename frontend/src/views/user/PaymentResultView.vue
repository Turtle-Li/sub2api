<template>
  <div
    class="relative flex min-h-screen items-center justify-center overflow-hidden bg-gray-50 px-4 dark:bg-[#131620]"
    :class="compactReturn ? 'py-5' : 'py-10'"
    :data-test="compactReturn ? 'compact-payment-result' : undefined"
  >
    <!-- Soft Charcoal Ambient Glow (Full Page) -->
    <div v-if="!compactReturn" class="pointer-events-none fixed inset-0 z-0 hidden overflow-hidden dark:block" aria-hidden="true">
      <div class="absolute -left-24 -top-24 h-[380px] w-[380px] rounded-full bg-violet-500/[0.16] blur-[110px]" />
      <div class="absolute -bottom-24 -right-20 h-[360px] w-[360px] rounded-full bg-sky-400/[0.12] blur-[110px]" />
    </div>

    <div
      class="relative z-10 w-full max-w-md"
      :class="compactReturn ? 'space-y-3' : 'space-y-6 rounded-3xl border border-gray-200/80 bg-white/95 p-7 shadow-lg shadow-gray-900/[0.04] backdrop-blur-xl dark:border-white/[0.1] dark:bg-[#1b202e]/90 dark:shadow-[0_24px_64px_-24px_rgba(0,0,0,0.6),inset_0_1px_0_rgba(255,255,255,0.07)]'"
      aria-live="polite"
    >
      <!-- Loading -->
      <div v-if="loading" class="flex items-center justify-center py-20">
        <div class="h-8 w-8 animate-spin rounded-full border-4 border-violet-500 border-t-transparent"></div>
      </div>
      <template v-else>
        <!-- Status Icon -->
        <div class="text-center">
          <div v-if="isSuccess"
            class="mx-auto flex h-20 w-20 items-center justify-center rounded-full border border-emerald-200 bg-emerald-50 dark:border-emerald-400/25 dark:bg-emerald-500/15">
            <svg class="h-10 w-10 text-emerald-500 dark:text-emerald-300" fill="none" viewBox="0 0 24 24" stroke="currentColor"
              stroke-width="2">
              <path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" />
            </svg>
          </div>
          <div v-else-if="isPending"
            class="mx-auto flex h-20 w-20 items-center justify-center rounded-full border border-amber-200 bg-amber-50 dark:border-amber-400/25 dark:bg-amber-500/15">
            <div class="h-10 w-10 animate-spin rounded-full border-4 border-amber-500 border-t-transparent dark:border-amber-300 dark:border-t-transparent"></div>
          </div>
          <div v-else-if="isUnknown" class="mx-auto flex h-20 w-20 items-center justify-center rounded-full border border-gray-200 bg-gray-100 dark:border-white/[0.1] dark:bg-white/[0.06]">
            <span class="text-3xl font-semibold text-gray-500 dark:text-[#b2b9c9]">?</span>
          </div>
          <div v-else
            class="mx-auto flex h-20 w-20 items-center justify-center rounded-full border border-rose-200 bg-rose-50 dark:border-rose-400/25 dark:bg-rose-500/15">
            <svg class="h-10 w-10 text-rose-500 dark:text-rose-300" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
              <path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" />
            </svg>
          </div>
          <h2 class="mt-4 font-bold tracking-tight text-gray-900 dark:text-white" :class="compactReturn ? 'text-lg' : 'text-2xl'">
            {{ statusTitle }}
          </h2>
          <p v-if="statusHint" class="mt-2 text-sm text-gray-500 dark:text-[#98a1b5]">{{ statusHint }}</p>
        </div>
        <template v-if="!compactReturn">
        <!-- Order Info -->
        <div v-if="order" class="rounded-2xl border border-gray-100 bg-gray-50/90 p-5 dark:border-white/[0.08] dark:bg-[#131723]/80">
          <div class="space-y-3 text-sm">
            <div v-if="hasOrderId(order)" class="flex items-start justify-between gap-3">
              <span class="shrink-0 text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.orderId') }}</span>
              <span class="min-w-0 text-right font-medium text-gray-900 dark:text-white">#{{ order.id }}</span>
            </div>
            <div v-if="order.out_trade_no" class="flex items-start justify-between gap-3">
              <span class="shrink-0 text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.orderNo') }}</span>
              <div class="flex min-w-0 items-start justify-end gap-1">
                <code data-test="payment-result-page-order-number" class="min-w-0 break-all text-right font-mono text-xs text-gray-900 dark:text-white">{{ order.out_trade_no }}</code>
                <button
                  data-test="copy-payment-result-page-order"
                  type="button"
                  class="inline-flex shrink-0 rounded-lg p-1 text-gray-500 hover:bg-gray-100 hover:text-gray-700 dark:text-[#98a1b5] dark:hover:bg-white/[0.08] dark:hover:text-white"
                  :aria-label="t('common.copy')"
                  :title="t('common.copy')"
                  @click="copyOrderNumber(order.out_trade_no)"
                >
                  <Icon name="copy" size="xs" />
                </button>
              </div>
            </div>
            <div v-if="hasAmountFields(order) && order.order_type === 'balance'" class="flex justify-between">
              <span class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.baseAmount') }}</span>
              <span class="font-medium tabular-nums text-gray-900 dark:text-white">{{ formatGatewayAmount(baseAmount) }}</span>
            </div>
            <div v-if="hasAmountFields(order) && order.order_type === 'balance' && Number(order.fee_rate) > 0" class="flex justify-between">
              <span class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.fee') }} ({{ order.fee_rate }}%)</span>
              <span class="font-medium tabular-nums text-gray-900 dark:text-white">{{ formatGatewayAmount(feeAmount) }}</span>
            </div>
            <div v-if="hasAmountFields(order)" class="flex justify-between">
              <span class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.payAmount') }}</span>
              <span class="font-bold tabular-nums text-violet-600 dark:text-violet-300">{{ formatGatewayAmount(order.pay_amount) }}</span>
            </div>
            <div v-if="hasAmountFields(order) && order.order_type === 'balance' && order.amount !== order.pay_amount" class="flex justify-between">
              <span class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.creditedAmount') }}</span>
              <span class="font-medium tabular-nums text-gray-900 dark:text-white">${{ order.amount.toFixed(2) }}</span>
            </div>
            <div v-if="hasPaymentType(order)" class="flex justify-between">
              <span class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.paymentMethod') }}</span>
              <span class="font-medium text-gray-900 dark:text-white">{{ t(paymentMethodI18nKey(order.payment_type), normalizedOrderPaymentType(order.payment_type)) }}</span>
            </div>
            <div v-if="order.status" class="flex justify-between">
              <span class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.status') }}</span>
              <OrderStatusBadge :status="displayOrderStatus(order.status)" />
            </div>
          </div>
          <p v-if="isPaidFulfillmentFailure" class="mt-4 text-sm text-amber-700 dark:text-amber-300">{{ t('payment.result.paidButFulfillmentFailed') }}</p>
          <p v-else-if="isManualReview" class="mt-4 text-sm text-amber-700 dark:text-amber-300">{{ t('payment.result.paidManualReview') }}</p>
        </div>
        <!-- EasyPay return info (when no order loaded) -->
        <div v-else-if="returnInfo" class="rounded-2xl border border-gray-100 bg-gray-50/90 p-5 dark:border-white/[0.08] dark:bg-[#131723]/80">
          <div class="space-y-3 text-sm">
            <div v-if="returnInfo.outTradeNo" class="flex items-start justify-between gap-3">
              <span class="shrink-0 text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.orderId') }}</span>
              <div class="flex min-w-0 items-start justify-end gap-1">
                <code data-test="payment-result-page-return-order-number" class="min-w-0 break-all text-right font-mono text-xs text-gray-900 dark:text-white">{{ returnInfo.outTradeNo }}</code>
                <button
                  data-test="copy-payment-result-page-return-order"
                  type="button"
                  class="inline-flex shrink-0 rounded-lg p-1 text-gray-500 hover:bg-gray-100 hover:text-gray-700 dark:text-[#98a1b5] dark:hover:bg-white/[0.08] dark:hover:text-white"
                  :aria-label="t('common.copy')"
                  :title="t('common.copy')"
                  @click="copyOrderNumber(returnInfo.outTradeNo)"
                >
                  <Icon name="copy" size="xs" />
                </button>
              </div>
            </div>
            <div v-if="returnInfo.money" class="flex justify-between">
              <span class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.payAmount') }}</span>
              <span class="font-medium tabular-nums text-gray-900 dark:text-white">{{ formatGatewayAmount(Number(returnInfo.money) || 0) }}</span>
            </div>
            <div v-if="returnInfo.type" class="flex justify-between">
              <span class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.paymentMethod') }}</span>
              <span class="font-medium text-gray-900 dark:text-white">{{ t(paymentMethodI18nKey(returnInfo.type), normalizedOrderPaymentType(returnInfo.type)) }}</span>
            </div>
          </div>
        </div>
        <p v-if="isBoundShopSuccess" role="status" class="mt-4 text-center text-sm text-gray-500 dark:text-[#98a1b5]">正在进入订单…</p>
        <!-- Actions -->
        <div v-if="!isBoundShopSuccess" class="flex flex-wrap gap-3">
          <button class="btn flex-1 rounded-full border border-gray-200 bg-white text-gray-700 hover:bg-gray-50 dark:border-white/[0.12] dark:bg-white/[0.06] dark:text-[#e2e7f2] dark:hover:bg-white/[0.12]" @click="router.push('/purchase')">{{ t('payment.result.backToRecharge') }}</button>
          <button v-if="canRefresh" class="btn flex-1 rounded-full border border-gray-200 bg-white text-gray-700 hover:bg-gray-50 dark:border-white/[0.12] dark:bg-white/[0.06] dark:text-[#e2e7f2] dark:hover:bg-white/[0.12]" @click="refreshNow">{{ t('payment.qr.refreshStatus') }}</button>
          <button class="btn flex-1 rounded-full bg-gray-900 font-semibold text-white hover:bg-gray-800 dark:bg-white dark:text-[#11141d] dark:hover:bg-[#edeff5]" @click="router.push('/orders')">{{ t('payment.result.viewOrders') }}</button>
        </div>
        </template>
      </template>
    </div>
  </div>
</template>

<script setup lang="ts">
import { isManualShopPaymentConfirmed } from '@/components/payment/manualShopPayment'
import { ref, computed, onBeforeUnmount, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import OrderStatusBadge from '@/components/payment/OrderStatusBadge.vue'
import Icon from '@/components/icons/Icon.vue'
import {
  PAYMENT_RECOVERY_STORAGE_KEY,
  clearResetCardCheckoutAttempt,
  clearPaymentRecoverySnapshot,
  readPaymentRecoverySnapshot,
  type PaymentRecoverySnapshot,
} from '@/components/payment/paymentFlow'
import { usePaymentStore } from '@/stores/payment'
import { useAuthStore } from '@/stores/auth'
import { useSubscriptionStore } from '@/stores/subscriptions'
import { paymentAPI } from '@/api/payment'
import { notifyMembershipChanged } from '@/api/membership'
import type { PublicOrderVerifyResult } from '@/api/payment'
import type { OrderStatus, PaymentOrder } from '@/types/payment'
import { formatPaymentAmount, normalizePaymentCurrency } from '@/components/payment/currency'
import { normalizePaymentMethodForDisplay, paymentMethodI18nKey } from './paymentUx'
import { paymentFact, fulfillmentFact } from '@/components/payment/orderPresentation'
import { PAYMENT_RETURN_READY_MESSAGE, isPaymentPopup, readPaymentPopupContext } from '@/components/payment/embeddedPaymentReturn'

const i18n = useI18n()
const { t } = i18n
const route = useRoute()
const router = useRouter()
const paymentStore = usePaymentStore()
const authStore = useAuthStore()
const subscriptionStore = useSubscriptionStore()
const embeddedReturn = typeof window !== 'undefined' && window.parent !== window
const popupReturn = typeof window !== 'undefined' && isPaymentPopup()
const compactReturn = embeddedReturn || popupReturn

type ResolvedOrder = PaymentOrder | PublicOrderVerifyResult

const order = ref<ResolvedOrder | null>(null)
const recovery = ref<PaymentRecoverySnapshot | null>(null)
const shopReturnOrderId = ref(0)
const isBoundShopSuccess = computed(() => !compactReturn
  && hasOrderId(order.value)
  && order.value.id === shopReturnOrderId.value
  && isManualShopPaymentConfirmed(order.value))
const loading = ref(true)
const knownContext = ref(false)
const retryExhausted = ref(false)
const currency = ref('CNY')

interface ReturnInfo {
  outTradeNo: string
  money: string
  type: string
  tradeStatus: string
}
const returnInfo = ref<ReturnInfo | null>(null)

// A paid order is not necessarily fulfilled yet. Only COMPLETED means the
// balance or subscription/reset-card entitlement was actually delivered.
const PENDING_STATUSES = new Set(['PENDING', 'CREATED', 'WAITING', 'PROCESSING', 'PAID', 'RECHARGING'])
const STATUS_REFRESH_INTERVAL_MS = 2000
const STATUS_REFRESH_MAX_ATTEMPTS = 15

let statusRefreshTimer: ReturnType<typeof setTimeout> | null = null
let activeRefresh: (() => Promise<ResolvedOrder | null>) | null = null
let refreshInFlight = false
let fulfillmentRefreshStarted = false
const refreshAttempts = ref(0)
let lifecycleGeneration = 0
let disposed = false

/** 充值金额 = pay_amount / (1 + fee_rate/100)，fee_rate=0 时等于 pay_amount */
const baseAmount = computed(() => {
  if (!hasAmountFields(order.value)) return 0
  const feeRate = Number(order.value.fee_rate) || 0
  if (feeRate <= 0) return order.value.pay_amount ?? 0
  return Math.round((order.value.pay_amount / (1 + feeRate / 100)) * 100) / 100
})

/** 手续费 = pay_amount - baseAmount */
const feeAmount = computed(() => {
  if (!hasAmountFields(order.value)) return 0
  const feeRate = Number(order.value.fee_rate) || 0
  if (feeRate <= 0) return 0
  return Math.round((order.value.pay_amount - baseAmount.value) * 100) / 100
})

const localeCode = computed(() => {
  const raw = i18n.locale as unknown
  if (typeof raw === 'string') return raw
  if (raw && typeof raw === 'object' && 'value' in raw) {
    return String((raw as { value?: string }).value || '')
  }
  return undefined
})

const isSuccess = computed(() => normalizeOrderStatus(order.value?.status) === 'COMPLETED' || isManualShopPaymentConfirmed(order.value))

const isPaidFulfillmentFailure = computed(() => {
  return !!order.value && paymentFact(order.value) === 'PAID' && fulfillmentFact(order.value) === 'FAILED'
})

const isManualReview = computed(() => {
  return !!order.value && paymentFact(order.value) === 'PAID' && Boolean(order.value.needs_manual_review)
})

const isProviderSuccessReturn = computed(() => {
  const status = readRouteQueryString('status').trim().toLowerCase()
  return status === 'success' && (
    readRouteOrderId() > 0
    || readRouteQueryString('resume_token') !== ''
    || readRouteQueryString('out_trade_no') !== ''
  )
})

const isPending = computed(() => {
  if (isSuccess.value || isPaidFulfillmentFailure.value || isManualReview.value) return false
  if (!knownContext.value) return false
  if (order.value) {
    // Once the server has recorded PAID or RECHARGING, a finite refresh
    // budget must not turn that payment into a false failure. The user can
    // manually resume checks while delivery is still being reconciled.
    return paymentFact(order.value) === 'PAID'
    || isPendingStatus(order.value.status)
    || (isProviderSuccessReturn.value && !isTerminalStatus(order.value.status))
  }
  // A route order id, resume token, or recovered checkout is sufficient
  // context to keep polling after the first lookup races the provider.
  return !retryExhausted.value
})

const isUnknown = computed(() => !order.value && (!knownContext.value || retryExhausted.value))
const canRefresh = computed(() => !!activeRefresh && (isPending.value || isUnknown.value))

const statusTitle = computed(() => {
  if (isSuccess.value) {
    return t('payment.result.success')
  }
  if (isPending.value) {
    return t('payment.result.processing')
  }
  if (isUnknown.value) {
    return t('payment.result.unknown')
  }
  if (isPaidFulfillmentFailure.value) {
    return t('payment.result.paidButFulfillmentFailed')
  }
  if (isManualReview.value) {
    return t('payment.result.paidManualReview')
  }
  return t('payment.result.failed')
})

const statusHint = computed(() => {
  if (isManualShopPaymentConfirmed(order.value)) return '付款已确认，请在商城订单查看人工交付进度。'
  if (isPaidFulfillmentFailure.value || isManualReview.value) return ''
  if (isPending.value) return t('payment.result.processingHint')
  if (isUnknown.value) return t('payment.result.unknown')
  return ''
})

function normalizedOrderPaymentType(paymentType: string): string {
  return normalizePaymentMethodForDisplay(paymentType || '') || paymentType || ''
}

function formatGatewayAmount(value: number): string {
  return formatPaymentAmount(value, currency.value, localeCode.value)
}

async function copyOrderNumber(value: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(value)
  } catch {
    // The full value remains selectable when the browser denies clipboard access.
  }
}

let shopRedirectStarted = false
function setResolvedOrder(nextOrder: ResolvedOrder | null): void {
  if (!nextOrder) return
  order.value = nextOrder
  knownContext.value = true
  retryExhausted.value = false
  if ('currency' in nextOrder && nextOrder.currency) {
    currency.value = normalizePaymentCurrency(nextOrder.currency)
  }
  refreshAfterFulfillment(nextOrder)
  if (!shopRedirectStarted && isBoundShopSuccess.value && hasOrderId(nextOrder)) {
    shopRedirectStarted = true
    void router.push(`/shop/orders/${nextOrder.id}`)
  }
}

function refreshAfterFulfillment(nextOrder: ResolvedOrder): void {
  if (fulfillmentRefreshStarted || normalizeOrderStatus(nextOrder.status) !== 'COMPLETED') {
    return
  }
  fulfillmentRefreshStarted = true
  if ('order_type' in nextOrder && nextOrder.order_type === 'subscription') {
    if (authStore.isAuthenticated) {
      void subscriptionStore.fetchActiveSubscriptions(true).catch(() => {
        // A refresh failure must not change the confirmed order status.
      })
    }
    return
  }
  if ('order_type' in nextOrder && nextOrder.order_type !== 'balance') {
    return
  }

  void authStore.refreshUser().catch(() => {
    // The order result remains authoritative even if refreshing profile data fails.
  })
}

function hasOrderId(nextOrder: ResolvedOrder | null): nextOrder is ResolvedOrder & { id: number } {
  return !!nextOrder && typeof nextOrder.id === 'number' && nextOrder.id > 0
}

function hasAmountFields(nextOrder: ResolvedOrder | null): nextOrder is ResolvedOrder & { amount: number; pay_amount: number; fee_rate: number } {
  return !!nextOrder
    && typeof nextOrder.amount === 'number'
    && typeof nextOrder.pay_amount === 'number'
    && typeof nextOrder.fee_rate === 'number'
}

function hasPaymentType(nextOrder: ResolvedOrder | null): nextOrder is ResolvedOrder & { payment_type: string } {
  return !!nextOrder && typeof nextOrder.payment_type === 'string' && nextOrder.payment_type.trim() !== ''
}

function normalizeOrderStatus(status: string | null | undefined): string {
  return String(status || '').trim().toUpperCase()
}

function displayOrderStatus(status: string): OrderStatus {
  return normalizeOrderStatus(status) as OrderStatus
}

function isPendingStatus(status: string | null | undefined): boolean {
  return PENDING_STATUSES.has(normalizeOrderStatus(status))
}

function isTerminalStatus(status: string | null | undefined): boolean {
  return ['COMPLETED', 'CANCELLED', 'EXPIRED', 'FAILED'].includes(normalizeOrderStatus(status))
}
function readRouteQueryString(key: string): string {
  const value = route.query[key]
  if (Array.isArray(value)) {
    return typeof value[0] === 'string' ? value[0] : ''
  }
  return typeof value === 'string' ? value : ''
}

function readRouteOrderId(): number {
  const value = Number(readRouteQueryString('order_id'))
  return Number.isSafeInteger(value) && value > 0 ? value : 0
}

function isCentralProviderReturn(): boolean {
  const method = readRouteQueryString('method').trim().toLowerCase()
  return readRouteQueryString('channel_out_trade_no') !== ''
    || readRouteQueryString('trade_no') !== ''
    || readRouteQueryString('app_id') !== ''
    || method.startsWith('alipay.')
}

function isCurrentLifecycle(generation: number): boolean {
  return !disposed && generation === lifecycleGeneration
}

function hasTrustedLegacyDirectProviderMarker(): boolean {
  // Legacy direct providers use this exact browser-return marker. Central
  // provider metadata is deliberately not accepted as an order lookup grant.
  return !isCentralProviderReturn() && readRouteQueryString('trade_status').trim() !== ''
}

function restoreRecoverySnapshot(context: {
  resumeToken: string
  routeOrderId: number
  routeOutTradeNo: string
}): PaymentRecoverySnapshot | null {
  if (typeof window === 'undefined') {
    return null
  }

  const rawSnapshot = window.localStorage.getItem(PAYMENT_RECOVERY_STORAGE_KEY)
  if (!rawSnapshot) {
    return null
  }

  if (context.resumeToken) {
    return readPaymentRecoverySnapshot(rawSnapshot, {
      resumeToken: context.resumeToken,
    })
  }

  if (context.routeOrderId > 0) {
    return readPaymentRecoverySnapshot(rawSnapshot, {
      orderId: context.routeOrderId,
    })
  }

  if (context.routeOutTradeNo && !isCentralProviderReturn()) {
    const matchingLocalOrder = readPaymentRecoverySnapshot(rawSnapshot, {
      outTradeNo: context.routeOutTradeNo,
    })
    if (matchingLocalOrder) {
      return matchingLocalOrder
    }
  }

  // The fixed unified return URL commonly contains provider-side order IDs.
  // They are not Sub2's local out_trade_no; resume the active local checkout
  // instead of allowing provider metadata to redirect us to another order.
  return readPaymentRecoverySnapshot(rawSnapshot)
}

async function resolveOrderFromResumeToken(resumeToken: string): Promise<ResolvedOrder | null> {
  try {
    const result = await paymentAPI.resolveOrderPublicByResumeToken(resumeToken)
    return result.data
  } catch (_err: unknown) {
    return null
  }
}

async function resolveOrderFromOutTradeNo(outTradeNo: string): Promise<ResolvedOrder | null> {
  const generation = lifecycleGeneration
  try {
    const result = await paymentAPI.verifyOrder(outTradeNo)
    return receivedPersonalOrder(result.data, generation)
  } catch (_err: unknown) {
    if (disposed) return null
    try {
      const result = await paymentAPI.verifyOrderPublic(outTradeNo)
      return result.data
    } catch (_innerErr: unknown) {
      return null
    }
  }
}

function clearStatusRefreshTimer(): void {
  if (statusRefreshTimer !== null) {
    clearTimeout(statusRefreshTimer)
    statusRefreshTimer = null
  }
}

async function pollOrderById(orderId: number): Promise<PaymentOrder | null> {
  if (orderId <= 0) return null
  const generation = lifecycleGeneration
  try {
    return receivedPersonalOrder(await paymentStore.pollOrderStatus(orderId), generation)
  } catch (_err: unknown) {
    return null
  }
}

// Only the authenticated lookup can establish ownership. Public callbacks, even
// ones visited by a signed-in user, never invalidate that user's membership.
function receivedPersonalOrder(order: PaymentOrder | null, generation: number) {
  if (isCurrentLifecycle(generation) && order?.order_type === 'balance' && normalizeOrderStatus(order.status) === 'COMPLETED' && authStore.user && authStore.user.id === order.user_id) {
    notifyMembershipChanged(order.user_id)
  }
  return order
}

function recoveryMatch(nextOrder?: ResolvedOrder | null): { orderId?: number; resumeToken?: string } | undefined {
  const orderId = nextOrder && hasOrderId(nextOrder) ? nextOrder.id : recovery.value?.orderId
  const resumeToken = recovery.value?.resumeToken || readRouteQueryString('resume_token')
  return orderId || resumeToken
    ? { orderId: orderId || undefined, resumeToken: resumeToken || undefined }
    : undefined
}

function clearRecoveryForTerminal(nextOrder?: ResolvedOrder | null): void {
  if (!nextOrder || typeof window === 'undefined') return
  const status = normalizeOrderStatus(nextOrder.status)
  const wasExplicitlyUnpaidTerminal = paymentFact(nextOrder) === 'UNPAID'
    && ['CANCELLED', 'EXPIRED', 'FAILED'].includes(status)
  // Automatic fulfillment stays recoverable until completed; manual shop
  // checkout ends at trusted PAID. Never clear recovery from browser hints.
  if (status === 'COMPLETED' || isManualShopPaymentConfirmed(nextOrder) || wasExplicitlyUnpaidTerminal) {
    const match = recoveryMatch(nextOrder)
    if (match) {
      clearPaymentRecoverySnapshot(window.localStorage, PAYMENT_RECOVERY_STORAGE_KEY, match)
    }
    if (nextOrder.order_type === 'reset_card' && hasOrderId(nextOrder)) {
      clearResetCardCheckoutAttempt(window.localStorage, { orderId: nextOrder.id })
    }
  }
}

function shouldContinuePolling(): boolean {
  return !!activeRefresh && isPending.value && refreshAttempts.value < STATUS_REFRESH_MAX_ATTEMPTS
}

function scheduleStatusRefresh(generation = lifecycleGeneration): void {
  if (!isCurrentLifecycle(generation)) return
  clearStatusRefreshTimer()
  if (!shouldContinuePolling()) {
    if (activeRefresh && isPending.value && refreshAttempts.value >= STATUS_REFRESH_MAX_ATTEMPTS) {
      retryExhausted.value = true
    }
    return
  }

  statusRefreshTimer = setTimeout(async () => {
    statusRefreshTimer = null
    if (!isCurrentLifecycle(generation) || refreshInFlight || !activeRefresh) return
    const refresh = activeRefresh
    refreshInFlight = true
    refreshAttempts.value += 1
    try {
      const refreshedOrder = await refresh()
      if (!isCurrentLifecycle(generation)) return
      if (refreshedOrder) {
        setResolvedOrder(refreshedOrder)
        clearRecoveryForTerminal(refreshedOrder)
      }
    } finally {
      if (isCurrentLifecycle(generation)) {
        refreshInFlight = false
      }
    }
    if (!isCurrentLifecycle(generation)) return
    if (shouldContinuePolling()) {
      scheduleStatusRefresh(generation)
    } else if (isPending.value && refreshAttempts.value >= STATUS_REFRESH_MAX_ATTEMPTS) {
      retryExhausted.value = true
    }
  }, STATUS_REFRESH_INTERVAL_MS)
}

async function refreshNow(): Promise<void> {
  const generation = lifecycleGeneration
  if (!isCurrentLifecycle(generation) || !activeRefresh || refreshInFlight) return
  const refresh = activeRefresh
  clearStatusRefreshTimer()
  retryExhausted.value = false
  refreshAttempts.value = 0
  refreshInFlight = true
  try {
    const refreshedOrder = await refresh()
    if (!isCurrentLifecycle(generation)) return
    if (refreshedOrder) {
      setResolvedOrder(refreshedOrder)
      clearRecoveryForTerminal(refreshedOrder)
    }
  } finally {
    if (isCurrentLifecycle(generation)) {
      refreshInFlight = false
    }
  }
  if (isCurrentLifecycle(generation)) {
    scheduleStatusRefresh(generation)
  }
}

async function initialize(): Promise<void> {
  disposed = false
  const generation = ++lifecycleGeneration
  const popupContext = popupReturn ? readPaymentPopupContext() : null
  if (!isCurrentLifecycle(generation)) return
  if (popupReturn && !popupContext) {
    loading.value = false
    return
  }
  const resumeToken = popupReturn ? popupContext?.resumeToken || '' : readRouteQueryString('resume_token')
  const routeOrderId = popupContext?.orderId || readRouteOrderId()
  // The shared recovery snapshot may belong to another tab. It remains usable
  // for legacy status recovery, but cannot identify this return for navigation.
  shopReturnOrderId.value = routeOrderId
  const routeOutTradeNo = popupReturn ? '' : readRouteQueryString('out_trade_no')
  let orderId = routeOrderId
  let resumeLookupFailed = false
  const recoveryStoragePresent = typeof window !== 'undefined'
    && !!window.localStorage.getItem(PAYMENT_RECOVERY_STORAGE_KEY)

  // A syntactically valid route ID is itself enough context to make a finite
  // set of status checks, even if the first request races a webhook or fails.
  if (routeOrderId > 0) {
    knownContext.value = true
  }

  recovery.value = restoreRecoverySnapshot({
    resumeToken,
    routeOrderId,
    routeOutTradeNo,
  })
  if (recovery.value) {
    knownContext.value = true
    orderId ||= recovery.value.orderId
    if (recovery.value.currency) {
      currency.value = normalizePaymentCurrency(recovery.value.currency)
    }
  }

  if (resumeToken) {
    knownContext.value = true
    const resolvedOrder = await resolveOrderFromResumeToken(resumeToken)
    if (!isCurrentLifecycle(generation)) return
    if (resolvedOrder) {
      if (hasOrderId(resolvedOrder)) shopReturnOrderId.value = resolvedOrder.id
      setResolvedOrder(resolvedOrder)
      if (!orderId && hasOrderId(resolvedOrder)) {
        orderId = resolvedOrder.id
      }
    } else {
      resumeLookupFailed = true
    }
  }

  // Only the documented legacy direct-provider marker permits a raw browser
  // out_trade_no lookup. A central-provider return can carry a provider-side
  // number with the same name, so it must use a signed token, local recovery,
  // or an explicit local order id instead.
  const safeLocalOutTradeNo = !!routeOutTradeNo
    && hasTrustedLegacyDirectProviderMarker()
    && (!recoveryStoragePresent || recovery.value?.outTradeNo === routeOutTradeNo)
  const shouldUsePublicOutTradeNo = safeLocalOutTradeNo

  activeRefresh = async (): Promise<ResolvedOrder | null> => {
    if (resumeToken) {
      const resolvedOrder = await resolveOrderFromResumeToken(resumeToken)
      if (!isCurrentLifecycle(generation)) return null
      if (resolvedOrder) {
        if (hasOrderId(resolvedOrder)) shopReturnOrderId.value = resolvedOrder.id
        return resolvedOrder
      }
    }
    if (orderId > 0) {
      return pollOrderById(orderId)
    }
    if (shouldUsePublicOutTradeNo) {
      const resolvedOrder = await resolveOrderFromOutTradeNo(routeOutTradeNo)
      if (isCurrentLifecycle(generation) && hasOrderId(resolvedOrder)) shopReturnOrderId.value = resolvedOrder.id
      return resolvedOrder
    }
    return null
  }

  if (!order.value && orderId > 0) {
    const resolvedOrder = await pollOrderById(orderId)
    if (!isCurrentLifecycle(generation)) return
    setResolvedOrder(resolvedOrder)
  }

  if (!order.value && shouldUsePublicOutTradeNo && (resumeLookupFailed || !resumeToken)) {
    const resolvedOrder = await resolveOrderFromOutTradeNo(routeOutTradeNo)
    if (!isCurrentLifecycle(generation)) return
    if (hasOrderId(resolvedOrder)) shopReturnOrderId.value = resolvedOrder.id
    setResolvedOrder(resolvedOrder)
  }

  if (!isCurrentLifecycle(generation)) return

  if (!order.value && !knownContext.value && safeLocalOutTradeNo) {
    returnInfo.value = {
      outTradeNo: routeOutTradeNo,
      money: readRouteQueryString('money'),
      type: readRouteQueryString('type'),
      tradeStatus: readRouteQueryString('trade_status'),
    }
  }

  if (order.value) {
    clearRecoveryForTerminal(order.value)
    if (isPending.value) {
      scheduleStatusRefresh(generation)
    }
  } else if (knownContext.value) {
    scheduleStatusRefresh(generation)
  }
  loading.value = false
}

onMounted(() => {
  if (embeddedReturn) {
    knownContext.value = true
    loading.value = false
    window.parent.postMessage({ type: PAYMENT_RETURN_READY_MESSAGE }, window.location.origin)
    return
  }
  void initialize()
})

onBeforeUnmount(() => {
  disposed = true
  lifecycleGeneration += 1
  clearStatusRefreshTimer()
  activeRefresh = null
  refreshInFlight = false
})
</script>
