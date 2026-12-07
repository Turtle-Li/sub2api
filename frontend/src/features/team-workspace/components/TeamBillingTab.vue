<template>
  <div class="space-y-6">
    <!-- Enterprise Seat Subscription Section -->
    <TeamSubscriptionSection
      :team="team"
      :members="members || []"
      :subscription="subscription ?? null"
      :subscription-writes-enabled="Boolean(subscriptionWritesEnabled)"
      :initial-redeem-code="initialRedeemCode"
      :open-redeem-nonce="openRedeemNonce"
      @refresh="emit('refresh-wallet')"
      @clear-redeem-code="emit('clear-redeem-code')"
    />

    <!-- Wallet Header Summary -->
    <div class="rounded-xl border border-gray-200 bg-white p-5 dark:border-dark-700 dark:bg-dark-800">
      <div class="flex flex-wrap items-center justify-between gap-4">
        <div class="grid gap-6 sm:grid-cols-3">
          <div>
            <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('team.overview.walletBalance') }}</p>
            <p class="mt-1 text-2xl font-semibold tabular-nums text-gray-900 dark:text-white">
              {{ formatCredit(wallet?.balance) }}
            </p>
          </div>
          <div>
            <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('team.overview.frozenBalance') }}</p>
            <p class="mt-1 text-lg font-medium tabular-nums text-gray-700 dark:text-gray-200">
              {{ formatCredit(wallet?.frozen_balance) }}
            </p>
          </div>
          <div>
            <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('team.overview.refundablePaid') }}</p>
            <p class="mt-1 text-lg font-medium tabular-nums text-gray-700 dark:text-gray-200">
              {{ formatCredit(wallet?.wallet_available_paid) }}
            </p>
          </div>
        </div>
        <div class="flex flex-wrap gap-2">
          <button
            v-if="writesEnabled && team.status === 'active'"
            type="button"
            class="btn btn-primary btn-sm"
            @click="openRechargeModal"
          >
            {{ t('team.overview.quickRecharge') }}
          </button>
          <button
            v-if="isOwner && writesEnabled && team.status === 'active'"
            type="button"
            class="btn btn-secondary btn-sm"
            @click="openTransferModal"
          >
            {{ t('team.overview.quickTransfer') }}
          </button>
        </div>
      </div>
    </div>

    <!-- Recharge Orders & Enterprise Invoices -->
    <div class="rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
      <div class="flex items-center justify-between border-b border-gray-100 px-5 py-4 dark:border-dark-700">
        <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('team.billing.ordersTitle') }}</h3>
        <button type="button" class="btn btn-secondary btn-xs" @click="loadOrders">
          {{ t('team.common.refresh') }}
        </button>
      </div>
      <div class="overflow-x-auto">
        <table class="min-w-full divide-y divide-gray-100 text-sm dark:divide-dark-700">
          <thead class="bg-gray-50/70 text-left text-xs font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
            <tr>
              <th class="px-5 py-3">{{ t('team.billing.orderNo') }}</th>
              <th class="px-4 py-3 text-right">{{ t('team.billing.payAmount') }}</th>
              <th class="px-4 py-3 text-right">{{ t('team.billing.creditAmount') }}</th>
              <th class="px-4 py-3">{{ t('team.common.status') }}</th>
              <th class="px-4 py-3">{{ t('team.billing.invoiceStatus') }}</th>
              <th class="px-4 py-3">创建时间</th>
              <th class="px-5 py-3 text-right">{{ t('team.common.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-if="orders.length === 0">
              <td colspan="7" class="px-5 py-6 text-center text-xs text-gray-400">{{ t('team.common.noData') }}</td>
            </tr>
            <tr v-for="o in orders" :key="o.id">
              <td class="px-5 py-3 font-mono text-xs text-gray-800 dark:text-gray-200">{{ o.out_trade_no }}</td>
              <td class="px-4 py-3 text-right text-xs tabular-nums">
                {{ o.currency || 'CNY' }} {{ Number(o.pay_amount).toFixed(2) }}
              </td>
              <td class="px-4 py-3 text-right font-medium tabular-nums">{{ formatCredit(o.amount) }}</td>
              <td class="px-4 py-3 text-xs">{{ o.status }}</td>
              <td class="px-4 py-3 text-xs">
                <InvoiceStatusBadge v-if="o.invoice" :status="o.invoice.status" />
                <span v-else class="text-gray-400">{{ t('team.billing.noInvoice') }}</span>
              </td>
              <td class="px-4 py-3 text-xs text-gray-500 tabular-nums">{{ formatDateTime(o.created_at) }}</td>
              <td class="px-5 py-3 text-right">
                <div class="inline-flex gap-1.5">
                  <button
                    v-if="o.status === 'PENDING'"
                    type="button"
                    class="btn btn-secondary btn-xs"
                    @click="verifyExistingOrder(o.out_trade_no)"
                  >
                    刷新支付
                  </button>
                  <button
                    v-if="o.invoice || o.invoice_eligible"
                    type="button"
                    class="btn btn-secondary btn-xs"
                    @click="openInvoiceDialog(o)"
                  >
                    {{ o.invoice ? t('team.billing.viewInvoice') : t('team.billing.requestInvoice') }}
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Combined Wallet & Refund Ledger -->
    <div class="rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
      <div class="flex items-center justify-between border-b border-gray-100 px-5 py-4 dark:border-dark-700">
        <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('team.billing.ledgerTitle') }}</h3>
        <button type="button" class="btn btn-secondary btn-xs" @click="loadLedger(true)">
          {{ t('team.common.refresh') }}
        </button>
      </div>
      <div class="overflow-x-auto">
        <table class="min-w-full divide-y divide-gray-100 text-sm dark:divide-dark-700">
          <thead class="bg-gray-50/70 text-left text-xs font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
            <tr>
              <th class="px-5 py-3">时间</th>
              <th class="px-4 py-3">类型</th>
              <th class="px-4 py-3 text-right">变动额</th>
              <th class="px-4 py-3 text-right">余额（前 → 后）</th>
              <th class="px-5 py-3">关联 / 备注</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-if="ledger.length === 0">
              <td colspan="5" class="px-5 py-6 text-center text-xs text-gray-400">{{ t('team.common.noData') }}</td>
            </tr>
            <tr v-for="entry in ledger" :key="`${entry.source}:${entry.id}`">
              <td class="px-5 py-3 text-xs text-gray-500 tabular-nums">{{ formatDateTime(entry.created_at) }}</td>
              <td class="px-4 py-3 text-xs font-medium text-gray-800 dark:text-gray-200">
                {{ entryTypeLabel(entry.entry_type) }}
              </td>
              <td
                class="px-4 py-3 text-right font-semibold tabular-nums"
                :class="entry.amount >= 0 ? 'text-emerald-600 dark:text-emerald-400' : 'text-red-600 dark:text-red-400'"
              >
                {{ entry.amount >= 0 ? '+' : '' }}{{ formatCredit(entry.amount) }}
              </td>
              <td class="px-4 py-3 text-right text-xs tabular-nums text-gray-600 dark:text-gray-300">
                {{ formatCredit(entry.balance_before) }} → {{ formatCredit(entry.balance_after) }}
              </td>
              <td class="px-5 py-3 text-xs text-gray-500 dark:text-gray-400">
                <span v-if="entry.metadata?.reason">{{ entry.metadata.reason }}</span>
                <span v-else-if="entry.ref_id" class="font-mono">{{ entry.ref_type }}:{{ entry.ref_id }}</span>
                <span v-else>—</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-if="hasMoreLedger" class="border-t border-gray-100 px-5 py-3 text-center dark:border-dark-700">
        <button type="button" class="btn btn-secondary btn-xs" @click="loadLedger(false)">
          {{ t('team.common.loadMore') }}
        </button>
      </div>
    </div>

    <!-- Online Team Recharge Modal -->
    <BaseDialog :show="showRechargeModal" :title="t('team.billing.rechargeTitle')" width="normal" @close="showRechargeModal = false">
      <div v-if="!createdCheckout" class="space-y-4">
        <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('team.billing.rechargeDesc') }}</p>

        <div>
          <label class="input-label">{{ t('team.billing.selectAmount') }}</label>
          <div v-if="publicRechargeOptions.length > 0" class="mt-2 grid grid-cols-2 gap-2 sm:grid-cols-3">
            <button
              v-for="opt in publicRechargeOptions"
              :key="opt.amount"
              type="button"
              class="rounded-lg border p-2.5 text-left transition"
              :class="rechargeForm.amount === opt.amount
                ? 'border-primary-500 bg-primary-50/70 dark:bg-primary-950/30'
                : 'border-gray-200 hover:border-gray-300 dark:border-dark-600'"
              @click="rechargeForm.amount = opt.amount"
            >
              <p class="text-sm font-semibold tabular-nums text-gray-900 dark:text-white">{{ opt.label || `¥${opt.amount}` }}</p>
              <p v-if="opt.balance_bonus && opt.balance_bonus > 0" class="mt-0.5 text-[11px] text-emerald-600 dark:text-emerald-400">
                +{{ formatCredit(opt.balance_bonus) }} 赠额
              </p>
            </button>
          </div>
          <input
            v-else
            v-model.number="rechargeForm.amount"
            type="number"
            min="1"
            step="1"
            class="input mt-1 w-full"
            placeholder="请输入公开充值档位金额"
          />
          <p v-if="selectedOptionBonus > 0" class="mt-1.5 text-xs text-emerald-600 dark:text-emerald-400">
            {{ t('team.billing.bonusPreview', { bonus: formatCredit(selectedOptionBonus), total: formatCredit(selectedOptionTotal) }) }}
          </p>
        </div>

        <div>
          <label class="input-label">{{ t('team.billing.selectMethod') }}</label>
          <select v-model="rechargeForm.payment_type" class="input mt-1 w-full">
            <option v-for="m in enabledPaymentMethods" :key="m.key" :value="m.key">
              {{ m.label }}
            </option>
          </select>
        </div>
      </div>

      <div v-else class="space-y-4">
        <div class="rounded-lg border border-emerald-200 bg-emerald-50/70 p-3 text-xs text-emerald-800 dark:border-emerald-900/50 dark:bg-emerald-950/30 dark:text-emerald-200">
          <p class="font-medium">{{ t('team.billing.checkoutReadyTitle') }}</p>
          <p class="mt-1 font-mono">{{ createdCheckout.out_trade_no }}</p>
          <p class="mt-1 tabular-nums">实付 {{ createdCheckout.pay_amount }} · 预计到账 {{ formatCredit(createdCheckout.amount) }}</p>
        </div>
        <div v-if="createdCheckout.pay_url || createdCheckout.checkout_frame_url" class="flex flex-wrap gap-2">
          <a
            :href="createdCheckout.pay_url || createdCheckout.checkout_frame_url"
            target="_blank"
            rel="noopener noreferrer"
            class="btn btn-primary btn-sm"
          >
            {{ t('team.billing.openPayPage') }}
          </a>
        </div>
        <div v-if="createdCheckout.qr_code" class="rounded-lg border border-gray-200 bg-gray-50 p-3 text-xs break-all font-mono dark:border-dark-600 dark:bg-dark-900">
          {{ createdCheckout.qr_code }}
        </div>
        <button
          v-if="createdCheckout.out_trade_no"
          type="button"
          class="btn btn-secondary btn-sm"
          @click="verifyExistingOrder(createdCheckout.out_trade_no!)"
        >
          {{ t('team.billing.verifyOrderBtn') }}
        </button>
      </div>

      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="showRechargeModal = false">{{ t('team.common.close') }}</button>
          <button
            v-if="!createdCheckout"
            type="button"
            class="btn btn-primary"
            :disabled="submittingRecharge || rechargeForm.amount <= 0 || !rechargeForm.payment_type"
            @click="submitRecharge"
          >
            {{ submittingRecharge ? t('team.common.saving') : t('team.billing.createOrderBtn') }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- Owner Transfer Personal Permanent Balance Modal -->
    <BaseDialog :show="showTransferModal" :title="t('team.billing.transferTitle')" width="normal" @close="showTransferModal = false">
      <form id="team-transfer-form" class="space-y-4" @submit.prevent="submitTransfer">
        <div class="rounded-lg border border-amber-200 bg-amber-50 p-3 text-xs leading-5 text-amber-800 dark:border-amber-900/50 dark:bg-amber-950/30 dark:text-amber-200">
          {{ t('team.billing.transferWarning') }}
        </div>
        <div>
          <label class="input-label">{{ t('team.billing.transferAmount') }}</label>
          <input
            v-model.number="transferForm.amount"
            type="number"
            min="0.01"
            step="0.01"
            required
            class="input mt-1 w-full"
            @input="resetTransferIdemKey"
          />
        </div>
        <div>
          <label class="input-label">{{ t('team.billing.transferReason') }}</label>
          <input v-model.trim="transferForm.reason" maxlength="200" class="input mt-1 w-full" />
        </div>
        <label class="flex cursor-pointer items-start gap-2 text-xs text-gray-700 dark:text-gray-200">
          <input v-model="transferForm.ack" type="checkbox" class="mt-0.5" required />
          <span>{{ t('team.billing.transferAck') }}</span>
        </label>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="showTransferModal = false">{{ t('team.common.cancel') }}</button>
          <button
            type="submit"
            form="team-transfer-form"
            class="btn btn-primary"
            :disabled="submittingTransfer || !transferForm.ack || transferForm.amount <= 0"
          >
            {{ submittingTransfer ? t('team.common.saving') : t('team.billing.transferBtn') }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- Reuse Existing Enterprise Invoice Request Dialog with Team Profile Prefill -->
    <InvoiceRequestDialog
      :show="!!invoiceOrder"
      :order="invoiceOrder"
      :submitting="submittingInvoice"
      :default-profile="teamInvoiceDefaults"
      @close="invoiceOrder = null"
      @submit="submitInvoiceRequest"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import InvoiceRequestDialog from '@/components/payment/InvoiceRequestDialog.vue'
import InvoiceStatusBadge from '@/components/payment/InvoiceStatusBadge.vue'
import TeamSubscriptionSection from './TeamSubscriptionSection.vue'
import { paymentAPI } from '@/api/payment'
import { teamAPI } from '@/api/team'
import { useAppStore } from '@/stores/app'
import type {
  CheckoutInfoResponse,
  CreateInvoiceRequest,
  CreateOrderResult,
  PaymentOrder,
} from '@/types/payment'
import type { Team, TeamLedgerEntry, TeamMember, TeamSubscriptionView, TeamWallet } from '@/types/team'
import {
  extractTeamErrorMessage,
  formatCredit,
  formatDateTime,
  generateIdempotencyKey,
  isTeamOwnerRole,
} from '../utils'

const props = defineProps<{
  team: Team
  wallet: TeamWallet | null
  members?: TeamMember[]
  subscription?: TeamSubscriptionView | null
  writesEnabled: boolean
  subscriptionWritesEnabled?: boolean
  initialAction?: 'recharge' | 'transfer' | 'redeem' | null
  initialRedeemCode?: string
}>()

const emit = defineEmits<{
  (event: 'refresh-wallet'): void
  (event: 'clear-initial-action'): void
  (event: 'clear-redeem-code'): void
}>()

const openRedeemNonce = ref(0)

const { t } = useI18n()
const appStore = useAppStore()
const isOwner = computed(() => isTeamOwnerRole(props.team.role))

const orders = ref<PaymentOrder[]>([])
const ledger = ref<TeamLedgerEntry[]>([])
const ledgerOffset = ref(0)
const hasMoreLedger = ref(false)
const checkoutInfo = ref<CheckoutInfoResponse | null>(null)

const showRechargeModal = ref(false)
const submittingRecharge = ref(false)
const createdCheckout = ref<CreateOrderResult | null>(null)
const rechargeForm = reactive({
  amount: 0,
  payment_type: '',
})

const showTransferModal = ref(false)
const submittingTransfer = ref(false)
const transferIdemKey = ref(generateIdempotencyKey('team-transfer'))
const transferForm = reactive({
  amount: 0,
  reason: '',
  ack: false,
})

const invoiceOrder = ref<PaymentOrder | null>(null)
const submittingInvoice = ref(false)

const teamInvoiceDefaults = computed<Partial<CreateInvoiceRequest> | null>(() => {
  const p = props.team.invoice_profile
  if (!p) return { title_type: 'enterprise' }
  return {
    title_type: p.title_type === 'personal' ? 'personal' : 'enterprise',
    title: p.title || '',
    tax_identifier: p.tax_identifier || '',
    recipient_email: p.recipient_email || '',
    recipient_phone: p.recipient_phone || '',
    remark: p.remark || '',
  }
})

const publicRechargeOptions = computed(() =>
  (checkoutInfo.value?.recharge_options || [])
    .filter((o) => o.enabled)
    .sort((a, b) => a.sort_order - b.sort_order)
)

const enabledPaymentMethods = computed(() => {
  const methods = checkoutInfo.value?.methods || {}
  return Object.entries(methods)
    .filter(([, cfg]) => cfg && cfg.available !== false)
    .map(([key, cfg]) => ({ key, label: cfg.display_name || key }))
})

const selectedOption = computed(() =>
  publicRechargeOptions.value.find((o) => o.amount === rechargeForm.amount) || null
)

const selectedOptionBonus = computed(() => Number(selectedOption.value?.balance_bonus ?? 0))
const selectedOptionTotal = computed(() => {
  const mult = checkoutInfo.value?.balance_recharge_multiplier || 1
  return Number(rechargeForm.amount || 0) * mult + selectedOptionBonus.value
})

function entryTypeLabel(entryType: string): string {
  const key = `team.billing.entryTypes.${entryType}`
  const translated = t(key)
  return translated === key ? entryType : translated
}

async function loadOrders() {
  try {
    orders.value = await teamAPI.listRechargeOrders(props.team.id, { limit: 50 })
  } catch {
    orders.value = []
  }
}

async function loadLedger(reset: boolean) {
  try {
    const nextOffset = reset ? 0 : ledgerOffset.value
    const pageSize = 30
    const rows = await teamAPI.listWalletLedger(props.team.id, { offset: nextOffset, limit: pageSize })
    ledger.value = reset ? rows : [...ledger.value, ...rows]
    ledgerOffset.value = nextOffset + rows.length
    hasMoreLedger.value = rows.length === pageSize
  } catch {
    if (reset) ledger.value = []
    hasMoreLedger.value = false
  }
}

async function openRechargeModal() {
  createdCheckout.value = null
  showRechargeModal.value = true
  if (!checkoutInfo.value) {
    try {
      const { data } = await paymentAPI.getCheckoutInfo()
      checkoutInfo.value = data
    } catch {
      checkoutInfo.value = null
    }
  }
  if (publicRechargeOptions.value.length > 0 && rechargeForm.amount <= 0) {
    rechargeForm.amount = publicRechargeOptions.value[0].amount
  }
  if (enabledPaymentMethods.value.length > 0 && !rechargeForm.payment_type) {
    rechargeForm.payment_type = enabledPaymentMethods.value[0].key
  }
}

async function submitRecharge() {
  submittingRecharge.value = true
  try {
    const returnUrl = typeof window !== 'undefined' ? window.location.href : undefined
    const res = await teamAPI.createRechargeOrder(props.team.id, {
      amount: Number(rechargeForm.amount),
      payment_type: rechargeForm.payment_type,
      return_url: returnUrl,
    })
    createdCheckout.value = res
    await loadOrders()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    submittingRecharge.value = false
  }
}

async function verifyExistingOrder(outTradeNo: string) {
  try {
    await paymentAPI.verifyOrder(outTradeNo)
    await Promise.all([loadOrders(), loadLedger(true)])
    emit('refresh-wallet')
    appStore.showSuccess(t('team.common.refresh'))
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  }
}

function resetTransferIdemKey() {
  transferIdemKey.value = generateIdempotencyKey('team-transfer')
}

function openTransferModal() {
  transferForm.amount = 0
  transferForm.reason = ''
  transferForm.ack = false
  resetTransferIdemKey()
  showTransferModal.value = true
}

async function submitTransfer() {
  if (!transferForm.ack || transferForm.amount <= 0) return
  submittingTransfer.value = true
  try {
    await teamAPI.transferIn(
      props.team.id,
      {
        amount: Number(transferForm.amount),
        acknowledge_non_refundable: true,
        ...(transferForm.reason ? { reason: transferForm.reason } : {}),
      },
      transferIdemKey.value
    )
    appStore.showSuccess(t('team.billing.transferSuccess'))
    showTransferModal.value = false
    await loadLedger(true)
    emit('refresh-wallet')
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    submittingTransfer.value = false
  }
}

function openInvoiceDialog(order: PaymentOrder) {
  invoiceOrder.value = order
}

async function submitInvoiceRequest(payload: CreateInvoiceRequest) {
  if (!invoiceOrder.value) return
  submittingInvoice.value = true
  try {
    await paymentAPI.createInvoiceRequest(invoiceOrder.value.id, payload)
    appStore.showSuccess(t('team.billing.invoiceSubmitted'))
    invoiceOrder.value = null
    await loadOrders()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    submittingInvoice.value = false
  }
}

watch(
  () => props.team.id,
  () => {
    void Promise.all([loadOrders(), loadLedger(true)])
  },
  { immediate: true }
)

watch(
  () => props.initialAction,
  (action) => {
    if (!action) return
    if (action === 'recharge') void openRechargeModal()
    if (action === 'transfer' && isOwner.value) openTransferModal()
    if (action === 'redeem') openRedeemNonce.value += 1
    emit('clear-initial-action')
  },
  { immediate: true }
)
</script>
