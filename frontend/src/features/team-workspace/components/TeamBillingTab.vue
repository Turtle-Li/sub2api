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
            data-test="team-open-recharge-btn"
            class="btn btn-primary btn-sm"
            @click="openRechargeModal"
          >
            {{ t('team.overview.quickRecharge') }}
          </button>
          <button
            v-if="isOwner && writesEnabled && team.status === 'active'"
            type="button"
            data-test="team-open-transfer-btn"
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
                {{ formatPaymentAmount(Number(o.pay_amount), normalizePaymentCurrency(o.currency), localeCode) }}
              </td>
              <td class="px-4 py-3 text-right font-medium tabular-nums">{{ formatCredit(o.amount) }}</td>
              <td class="px-4 py-3 text-xs">
                <span class="inline-flex rounded-full px-2 py-0.5 text-[11px] font-medium" :class="orderStatusClass(o.status)">
                  {{ orderStatusLabel(o.status) }}
                </span>
              </td>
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
                    data-test="team-order-continue-pay-btn"
                    class="btn btn-primary btn-xs"
                    :disabled="resumingOrderId === o.id"
                    @click="resumeTeamOrder(o.id, o)"
                  >
                    {{ t('team.billing.continuePayBtn') }}
                  </button>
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
              <th class="whitespace-nowrap px-4 py-3">{{ t('team.billing.ledgerActor') }}</th>
              <th class="px-4 py-3 text-right">变动额</th>
              <th class="px-4 py-3 text-right">余额（前 → 后）</th>
              <th class="px-5 py-3">关联 / 备注</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-if="ledger.length === 0">
              <td colspan="6" class="px-5 py-6 text-center text-xs text-gray-400">{{ t('team.common.noData') }}</td>
            </tr>
            <tr v-for="entry in ledger" :key="`${entry.source}:${entry.id}`">
              <td class="px-5 py-3 text-xs text-gray-500 tabular-nums">{{ formatDateTime(entry.created_at) }}</td>
              <td class="px-4 py-3 text-xs font-medium text-gray-800 dark:text-gray-200">
                {{ entryTypeLabel(entry.entry_type) }}
              </td>
              <td class="max-w-52 break-words px-4 py-3 text-xs text-gray-700 dark:text-gray-300">
                {{ ledgerActor(entry) }}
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

    <!-- Online Team Recharge Modal (Unified with Personal Payment Experience) -->
    <BaseDialog
      :show="showRechargeModal"
      :title="rechargeDialogTitle"
      :width="rechargePhase === 'paying' ? 'normal' : 'wide'"
      mobile-sheet
      @close="closeRechargeModal"
    >
      <!-- Loading checkout configuration -->
      <div v-if="loadingCheckout && !checkoutInfo" class="flex items-center justify-center py-12">
        <div class="h-7 w-7 animate-spin rounded-full border-2 border-primary-500 border-t-transparent" />
      </div>

      <!-- Phase 1: Select tier / amount & payment method -->
      <div v-else-if="rechargePhase === 'select'" class="space-y-5">
        <div class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-gray-200/80 bg-gray-50/70 px-3.5 py-2.5 text-xs dark:border-dark-700 dark:bg-dark-900/50">
          <p class="leading-5 text-gray-600 dark:text-gray-300">{{ t('team.billing.rechargeDesc') }}</p>
          <span class="shrink-0 font-medium tabular-nums text-gray-700 dark:text-gray-200">
            {{ t('team.overview.walletBalance') }}：{{ formatCredit(wallet?.balance) }}
          </span>
        </div>

        <div
          v-if="checkoutInfo?.balance_disabled || enabledMethods.length === 0"
          class="rounded-xl border border-dashed border-gray-300 bg-gray-50/60 px-4 py-10 text-center text-sm text-gray-500 dark:border-dark-600 dark:bg-dark-900/40 dark:text-gray-400"
        >
          {{ t('payment.notAvailable', '暂未开启在线支付') }}
        </div>

        <template v-else>
          <!-- Amount / Tier Selector -->
          <div>
            <label class="mb-2 block text-sm font-medium text-gray-700 dark:text-gray-300">
              {{ t('team.billing.selectAmount') }}
            </label>

            <div
              v-if="displayRechargeOptions.length > 0"
              data-test="team-recharge-tier-grid"
              class="grid grid-cols-2 gap-2.5 sm:grid-cols-3"
            >
              <button
                v-for="opt in displayRechargeOptions"
                :key="opt.amount"
                type="button"
                :aria-pressed="rechargeAmount === opt.amount"
                :data-test="`team-recharge-tier-${opt.amount}`"
                class="relative flex flex-col justify-between rounded-xl border p-3 text-left transition-all"
                :class="rechargeAmount === opt.amount
                  ? 'border-primary-500 bg-primary-50/60 shadow-sm ring-1 ring-primary-500/30 dark:border-primary-400 dark:bg-primary-950/30 dark:ring-primary-400/25'
                  : 'border-gray-200 bg-white hover:border-gray-300 dark:border-dark-600 dark:bg-dark-800 dark:hover:border-dark-500'"
                @click="selectRechargeAmount(opt.amount)"
              >
                <span
                  v-if="opt.recommended"
                  class="absolute -top-2 right-2.5 rounded-full bg-primary-600 px-2 py-0.5 text-[10px] font-semibold text-white shadow-sm"
                >
                  {{ t('payment.recommended', '推荐') }}
                </span>

                <div class="min-w-0">
                  <p v-if="opt.label" class="truncate text-xs font-medium text-gray-500 dark:text-gray-400">
                    {{ opt.label }}
                  </p>
                  <div class="mt-0.5 flex flex-wrap items-baseline gap-1.5">
                    <span class="text-lg font-bold tabular-nums text-gray-900 dark:text-white">
                      {{ formatSelectedPaymentAmount(opt.amount) }}
                    </span>
                    <span
                      v-if="opt.original_price && opt.original_price > opt.amount"
                      class="text-xs tabular-nums text-gray-400 line-through dark:text-gray-500"
                    >
                      {{ formatSelectedPaymentAmount(opt.original_price) }}
                    </span>
                  </div>
                </div>

                <div class="mt-2 flex flex-wrap items-center justify-between gap-1 border-t border-gray-100 pt-2 text-[11px] dark:border-dark-700/80">
                  <span class="tabular-nums text-gray-600 dark:text-gray-300">
                    {{ t('payment.creditedBalance', '到账') }}
                    <strong class="font-semibold text-gray-900 dark:text-white">
                      {{ formatCredit(optionCreditedAmount(opt)) }}
                    </strong>
                  </span>
                  <span
                    v-if="optionTotalBonus(opt) > 0"
                    class="rounded bg-emerald-50 px-1.5 py-0.5 font-semibold tabular-nums text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300"
                  >
                    +{{ formatCredit(optionTotalBonus(opt)) }}
                  </span>
                </div>
              </button>
            </div>

            <div
              v-else-if="!acceptsCustomAmount"
              class="rounded-xl border border-dashed border-gray-300 bg-gray-50/60 px-4 py-6 text-center text-xs text-gray-500 dark:border-dark-600 dark:bg-dark-900/40 dark:text-gray-400"
            >
              {{ t('team.billing.noPublicTiers') }}
            </div>

            <!-- Custom amount input when server is in custom mode -->
            <div v-if="acceptsCustomAmount" class="mt-3">
              <label class="input-label !text-xs">{{ t('team.billing.customAmountLabel') }}</label>
              <input
                v-model.number="rechargeForm.amount"
                type="number"
                :min="globalMinAmount > 0 ? globalMinAmount : 1"
                :max="globalMaxAmount > 0 ? globalMaxAmount : undefined"
                step="0.01"
                class="input mt-1 w-full tabular-nums"
                :placeholder="t('team.billing.customAmountPlaceholder')"
              />
            </div>

            <p v-if="amountError" class="mt-2 text-xs text-amber-600 dark:text-amber-300">
              {{ amountError }}
            </p>
          </div>

          <!-- Shared PaymentMethodSelector (Identical to Personal Payment) -->
          <PaymentMethodSelector
            data-test="team-recharge-method-selector"
            :methods="methodOptions"
            :selected="rechargeForm.payment_type"
            @select="rechargeForm.payment_type = $event"
          />

          <!-- Order Summary Strip -->
          <div
            v-if="rechargeAmount > 0"
            class="space-y-2 rounded-xl border border-gray-200/90 bg-gray-50/70 px-4 py-3 text-xs dark:border-dark-700 dark:bg-dark-900/50"
          >
            <div class="flex items-center justify-between gap-4">
              <span class="text-gray-500 dark:text-gray-400">{{ t('team.billing.paySummaryCredit') }}</span>
              <span class="font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ formatCredit(creditedAmount) }}
                <span v-if="totalBonusAmount > 0" class="ml-1 font-medium text-emerald-600 dark:text-emerald-400">
                  (+{{ formatCredit(totalBonusAmount) }})
                </span>
              </span>
            </div>
            <div v-if="feeAmount > 0" class="flex items-center justify-between gap-4">
              <span class="text-gray-500 dark:text-gray-400">{{ t('team.billing.paySummaryFee', { rate: feeRate }) }}</span>
              <span class="tabular-nums text-gray-700 dark:text-gray-200">{{ formatSelectedPaymentAmount(feeAmount) }}</span>
            </div>
            <div class="flex items-center justify-between gap-4 border-t border-gray-200/70 pt-2 dark:border-dark-700">
              <span class="font-medium text-gray-700 dark:text-gray-200">{{ t('team.billing.paySummaryTotal') }}</span>
              <span class="text-base font-bold tabular-nums text-gray-900 dark:text-white">
                {{ formatSelectedPaymentAmount(totalPayAmount) }}
              </span>
            </div>
          </div>

          <div
            v-if="rechargeError"
            role="alert"
            class="rounded-xl border border-red-200 bg-red-50 px-3.5 py-2.5 text-xs text-red-700 dark:border-red-900/60 dark:bg-red-950/30 dark:text-red-300"
          >
            {{ rechargeError }}
          </div>
        </template>
      </div>

      <!-- Phase 2: Shared PaymentStatusPanel (QR code, polling, countdown, cancel, success) -->
      <div v-else-if="payingState" class="space-y-3">
        <div
          v-if="resumingNotice"
          class="rounded-xl border border-amber-200 bg-amber-50/80 px-3.5 py-2.5 text-xs leading-5 text-amber-800 dark:border-amber-900/50 dark:bg-amber-950/30 dark:text-amber-200"
        >
          {{ resumingNotice }}
        </div>
        <PaymentStatusPanel
          data-test="team-recharge-status-panel"
          :order-id="payingState.orderId"
          :amount="payingState.amount"
          :pay-amount="payingState.payAmount"
          :qr-code="payingState.qrCode"
          :expires-at="payingState.expiresAt"
          :payment-type="payingState.paymentType"
          :pay-url="payingState.payUrl"
          :checkout-frame-url="payingState.checkoutFrameUrl"
          :allow-checkout-frame="true"
          :order-type="payingState.orderType || 'balance'"
          :currency="payingState.currency || selectedCurrency"
          :out-trade-no="payingState.outTradeNo"
          :mobile-alipay-deep-link="payingState.alipayMobilePrecreateDeepLink"
          @done="onTeamPaymentDone"
          @success="onTeamPaymentSuccess"
          @settled="onTeamPaymentSettled"
        />
      </div>

      <template v-if="rechargePhase === 'select'" #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="closeRechargeModal">
            {{ t('team.common.cancel') }}
          </button>
          <button
            v-if="!checkoutInfo?.balance_disabled && enabledMethods.length > 0"
            type="button"
            data-test="team-recharge-submit-btn"
            class="btn"
            :class="rechargeSubmitButtonClass"
            :disabled="submittingRecharge || !canSubmitRecharge"
            @click="submitRecharge"
          >
            {{
              submittingRecharge
                ? t('team.common.saving')
                : totalPayAmount > 0
                  ? t('team.billing.createOrderBtn', { amount: formatSelectedPaymentAmount(totalPayAmount) })
                  : t('team.billing.createOrderBtnFallback')
            }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- Owner Transfer Personal Permanent Balance Modal -->
    <BaseDialog :show="showTransferModal" :title="t('team.billing.transferTitle')" width="normal" @close="showTransferModal = false">
      <form id="team-transfer-form" class="space-y-4" @submit.prevent="submitTransfer">
        <!-- Current Personal & Team Balances Summary -->
        <div
          data-test="transfer-balance-summary"
          class="grid grid-cols-2 gap-3 rounded-xl border border-gray-200/90 bg-gray-50/75 p-3.5 dark:border-dark-700 dark:bg-dark-900/50"
        >
          <div class="min-w-0">
            <div class="flex items-center gap-1.5">
              <p class="truncate text-[11px] font-medium text-gray-500 dark:text-gray-400">
                {{ t('team.billing.transferPersonalBalance') }}
              </p>
              <span
                v-if="refreshingPersonalBalance"
                class="inline-block h-3 w-3 animate-spin rounded-full border border-primary-500 border-t-transparent"
              />
            </div>
            <p
              data-test="transfer-personal-balance-value"
              class="mt-1 text-lg font-semibold tabular-nums text-gray-900 dark:text-white"
            >
              {{ formatCredit(personalBalance) }}
            </p>
          </div>
          <div class="min-w-0 border-l border-gray-200/80 pl-3 dark:border-dark-700">
            <p class="truncate text-[11px] font-medium text-gray-500 dark:text-gray-400">
              {{ t('team.billing.transferTeamBalance') }}
            </p>
            <p class="mt-1 text-lg font-semibold tabular-nums text-gray-700 dark:text-gray-200">
              {{ formatCredit(wallet?.balance) }}
            </p>
          </div>
        </div>

        <div class="rounded-lg border border-amber-200 bg-amber-50 p-3 text-xs leading-5 text-amber-800 dark:border-amber-900/50 dark:bg-amber-950/30 dark:text-amber-200">
          {{ t('team.billing.transferWarning') }}
        </div>

        <div>
          <div class="flex items-center justify-between gap-2">
            <label class="input-label mb-0">{{ t('team.billing.transferAmount') }}</label>
            <button
              v-if="maxTransferableAmount > 0"
              type="button"
              data-test="transfer-fill-all-btn"
              class="text-xs font-medium text-primary-600 transition hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300"
              @click="fillMaxTransferAmount"
            >
              {{ t('team.billing.transferAllBtn') }}
            </button>
          </div>
          <input
            v-model.number="transferForm.amount"
            data-test="transfer-amount-input"
            type="number"
            min="0.01"
            :max="maxTransferableAmount > 0 ? maxTransferableAmount : undefined"
            step="0.01"
            required
            class="input mt-1 w-full tabular-nums"
            @input="resetTransferIdemKey"
          />
          <p
            v-if="transferExceedsBalance"
            data-test="transfer-insufficient-hint"
            class="mt-1.5 text-xs text-red-600 dark:text-red-400"
          >
            {{ t('team.billing.transferInsufficientHint', { balance: formatCredit(personalBalance) }) }}
          </p>
          <p
            v-else-if="transferForm.amount > 0"
            class="mt-1.5 text-xs tabular-nums text-gray-500 dark:text-gray-400"
          >
            {{
              t('team.billing.transferAfterPreview', {
                personal: formatCredit(Math.max(0, personalBalance - transferForm.amount)),
                team: formatCredit(Number(wallet?.balance ?? 0) + transferForm.amount),
              })
            }}
          </p>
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
            data-test="transfer-submit-btn"
            class="btn btn-primary"
            :disabled="submittingTransfer || !transferForm.ack || transferForm.amount <= 0 || transferExceedsBalance"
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
import PaymentMethodSelector, { type PaymentMethodOption } from '@/components/payment/PaymentMethodSelector.vue'
import PaymentStatusPanel from '@/components/payment/PaymentStatusPanel.vue'
import { formatPaymentAmount, normalizePaymentCurrency } from '@/components/payment/currency'
import { bindPaymentPopupContext, paymentPopupName } from '@/components/payment/embeddedPaymentReturn'
import {
  buildCreateOrderPayload,
  decidePaymentLaunch,
  getVisibleMethods,
  normalizeVisibleMethod,
  type PaymentRecoverySnapshot,
} from '@/components/payment/paymentFlow'
import {
  METHOD_ORDER,
  getPaymentPopupFeatures,
  isBuiltInAlipayMethod,
  isBuiltInWxpayMethod,
} from '@/components/payment/providerConfig'
import TeamSubscriptionSection from './TeamSubscriptionSection.vue'
import { paymentAPI } from '@/api/payment'
import { teamAPI } from '@/api/team'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { extractApiErrorCode } from '@/utils/apiError'
import { isMobileDevice } from '@/utils/device'
import { normalizeRechargeBonusMode, normalizeRechargeBonusTiers, quoteRechargeBonus } from '@/utils/rechargeBonus'
import type {
  CheckoutInfoResponse,
  CreateInvoiceRequest,
  CreateOrderResult,
  PaymentOrder,
  RechargeOption,
} from '@/types/payment'
import type { Team, TeamLedgerEntry, TeamMember, TeamSubscriptionView, TeamWallet } from '@/types/team'
import {
  extractTeamErrorMessage,
  formatCredit,
  formatDateTime,
  generateIdempotencyKey,
  isTeamOwnerRole,
} from '../utils'

const FALLBACK_CUSTOM_RECHARGE_OPTIONS: RechargeOption[] = [20, 50, 100, 200, 500].map((amount, sort_order) => ({
  amount,
  sort_order,
  enabled: true,
}))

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

const i18n = useI18n()
const { t } = i18n
const appStore = useAppStore()
const authStore = useAuthStore()
const isOwner = computed(() => isTeamOwnerRole(props.team.role))

const localeCode = computed(() => {
  const raw = i18n.locale as unknown
  if (typeof raw === 'string') return raw
  if (raw && typeof raw === 'object' && 'value' in raw) {
    return String((raw as { value?: string }).value || '')
  }
  return undefined
})

const orders = ref<PaymentOrder[]>([])
const ledger = ref<TeamLedgerEntry[]>([])
const membersByUserID = computed(() => new Map(props.members?.map(member => [member.user_id, member])))
const ledgerOffset = ref(0)
const hasMoreLedger = ref(false)
const checkoutInfo = ref<CheckoutInfoResponse | null>(null)
const loadingCheckout = ref(false)

const showRechargeModal = ref(false)
const rechargePhase = ref<'select' | 'paying'>('select')
const submittingRecharge = ref(false)
const resumingOrderId = ref<number | null>(null)
const rechargeError = ref('')
const resumingNotice = ref('')
const payingState = ref<PaymentRecoverySnapshot | null>(null)
const rechargeForm = reactive({
  amount: 0,
  payment_type: '',
})

const showTransferModal = ref(false)
const submittingTransfer = ref(false)
const refreshingPersonalBalance = ref(false)
const transferIdemKey = ref(generateIdempotencyKey('team-transfer'))
const transferForm = reactive({
  amount: 0,
  reason: '',
  ack: false,
})

const invoiceOrder = ref<PaymentOrder | null>(null)
const submittingInvoice = ref(false)

const personalBalance = computed(() => {
  const raw = Number(authStore.user?.balance ?? 0)
  return Number.isFinite(raw) && raw > 0 ? raw : 0
})

const maxTransferableAmount = computed(() => {
  if (personalBalance.value <= 0) return 0
  return Math.floor(personalBalance.value * 100) / 100
})

const transferExceedsBalance = computed(() => {
  const amt = Number(transferForm.amount || 0)
  return amt > 0 && amt > personalBalance.value + 1e-9
})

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

const visibleMethods = computed(() => getVisibleMethods(checkoutInfo.value?.methods || {}))
const enabledMethods = computed(() => {
  const order: readonly string[] = METHOD_ORDER
  return Object.keys(visibleMethods.value).sort((a, b) => {
    const ai = order.indexOf(a)
    const bi = order.indexOf(b)
    return (ai === -1 ? 999 : ai) - (bi === -1 ? 999 : bi)
  })
})

const globalMinAmount = computed(() => Number(checkoutInfo.value?.global_min ?? 0))
const globalMaxAmount = computed(() => Number(checkoutInfo.value?.global_max ?? 0))

const acceptsCustomAmount = computed(() => {
  const mode = checkoutInfo.value?.recharge_mode
  if (mode) return mode === 'custom'
  return (checkoutInfo.value?.recharge_options || []).filter((o) => o.enabled).length === 0
})

const publicRechargeOptions = computed(() => {
  const isAllowed = (value: number) =>
    Number.isFinite(value)
    && value > 0
    && (globalMinAmount.value <= 0 || value >= globalMinAmount.value)
    && (globalMaxAmount.value <= 0 || value <= globalMaxAmount.value)
  return (checkoutInfo.value?.recharge_options || [])
    .filter((o) => {
      if (!o.enabled || !isAllowed(o.amount)) return false
      const visibleUsers = o.purchase_rules?.visible_user_ids
      if (Array.isArray(visibleUsers) && visibleUsers.length > 0) return false
      return true
    })
    .sort((a, b) => a.sort_order - b.sort_order || a.amount - b.amount)
})

const displayRechargeOptions = computed(() => {
  if (publicRechargeOptions.value.length > 0) return publicRechargeOptions.value
  if (!acceptsCustomAmount.value) return []
  return FALLBACK_CUSTOM_RECHARGE_OPTIONS.filter(
    (opt) =>
      (globalMinAmount.value <= 0 || opt.amount >= globalMinAmount.value)
      && (globalMaxAmount.value <= 0 || opt.amount <= globalMaxAmount.value)
  )
})

const rechargeAmount = computed(() => {
  const value = Number(rechargeForm.amount)
  return Number.isFinite(value) && value > 0 ? value : 0
})

const selectedLimit = computed(() => visibleMethods.value[rechargeForm.payment_type])
const selectedCurrency = computed(() => normalizePaymentCurrency(selectedLimit.value?.currency))

function currencyFractionDigits(currency: string): number {
  try {
    return new Intl.NumberFormat(undefined, { style: 'currency', currency }).resolvedOptions().maximumFractionDigits ?? 2
  } catch {
    return 2
  }
}

function roundAmount(value: number, currency: string): number {
  if (!Number.isFinite(value)) return 0
  const factor = 10 ** currencyFractionDigits(currency)
  return Math.round(value * factor) / factor
}

function formatSelectedPaymentAmount(value: number | string): string {
  return formatPaymentAmount(Number(value), selectedCurrency.value, localeCode.value)
}

const balanceRechargeMultiplier = computed(() => {
  const mult = Number(checkoutInfo.value?.balance_recharge_multiplier ?? 1)
  return Number.isFinite(mult) && mult > 0 ? mult : 1
})

const rechargeBonusTiers = computed(() => normalizeRechargeBonusTiers(checkoutInfo.value?.recharge_bonus_tiers))
const rechargeBonusMode = computed(() => normalizeRechargeBonusMode(checkoutInfo.value?.recharge_bonus_mode))

const selectedOption = computed(() =>
  publicRechargeOptions.value.find((o) => o.amount === rechargeAmount.value) || null
)

function quoteForAmount(amountValue: number, presetBonus = 0) {
  const tierQuote = quoteRechargeBonus(rechargeBonusTiers.value, amountValue, {
    multiplier: balanceRechargeMultiplier.value,
    mode: rechargeBonusMode.value,
    currencyDigits: currencyFractionDigits(selectedCurrency.value),
  })
  return {
    payBase: tierQuote.payBase,
    credited: roundAmount(tierQuote.credited + presetBonus, 'USD'),
    bonus: roundAmount(tierQuote.bonus + presetBonus, 'USD'),
  }
}

function optionCreditedAmount(opt: RechargeOption): number {
  return quoteForAmount(opt.amount, Number(opt.balance_bonus ?? 0)).credited
}

function optionTotalBonus(opt: RechargeOption): number {
  return quoteForAmount(opt.amount, Number(opt.balance_bonus ?? 0)).bonus
}

const bonusQuote = computed(() =>
  quoteForAmount(rechargeAmount.value, Number(selectedOption.value?.balance_bonus ?? 0))
)
const payBaseAmount = computed(() => bonusQuote.value.payBase)
const creditedAmount = computed(() => bonusQuote.value.credited)
const totalBonusAmount = computed(() => bonusQuote.value.bonus)

const feeRate = computed(() => Number(checkoutInfo.value?.recharge_fee_rate ?? 0))
const feeAmount = computed(() =>
  feeRate.value > 0 && payBaseAmount.value > 0
    ? Math.ceil(((payBaseAmount.value * feeRate.value) / 100) * 100) / 100
    : 0
)
const totalPayAmount = computed(() =>
  feeRate.value > 0 && payBaseAmount.value > 0
    ? Math.round((payBaseAmount.value + feeAmount.value) * 100) / 100
    : payBaseAmount.value
)

function amountFitsMethod(value: number, methodType: string): boolean {
  const ml = visibleMethods.value[methodType]
  if (!ml || ml.available === false) return false
  if (value <= 0) return true
  if (ml.single_min > 0 && value < ml.single_min) return false
  if (ml.single_max > 0 && value > ml.single_max) return false
  return true
}

const methodOptions = computed<PaymentMethodOption[]>(() =>
  enabledMethods.value.map((type) => {
    const ml = visibleMethods.value[type]
    return {
      type,
      display_name: ml?.display_name,
      fee_rate: ml?.fee_rate ?? 0,
      available: ml?.available !== false && amountFitsMethod(payBaseAmount.value, type),
    }
  })
)

const amountError = computed(() => {
  if (rechargeAmount.value <= 0) return ''
  if (globalMinAmount.value > 0 && rechargeAmount.value < globalMinAmount.value) {
    return t('payment.amountTooLow', { min: formatSelectedPaymentAmount(globalMinAmount.value) })
  }
  if (globalMaxAmount.value > 0 && rechargeAmount.value > globalMaxAmount.value) {
    return t('payment.amountTooHigh', { max: formatSelectedPaymentAmount(globalMaxAmount.value) })
  }
  if (!enabledMethods.value.some((m) => amountFitsMethod(payBaseAmount.value, m))) {
    return t('payment.amountNoMethod', '当前金额暂无可用支付方式')
  }
  const ml = selectedLimit.value
  if (ml) {
    if (ml.single_min > 0 && payBaseAmount.value < ml.single_min) {
      return t('payment.amountTooLow', { min: formatSelectedPaymentAmount(ml.single_min) })
    }
    if (ml.single_max > 0 && payBaseAmount.value > ml.single_max) {
      return t('payment.amountTooHigh', { max: formatSelectedPaymentAmount(ml.single_max) })
    }
  }
  return ''
})

const canSubmitRecharge = computed(() => {
  if (checkoutInfo.value?.balance_disabled) return false
  if (rechargeAmount.value <= 0) return false
  if (!acceptsCustomAmount.value && !selectedOption.value) return false
  if (amountError.value) return false
  if (!rechargeForm.payment_type) return false
  return amountFitsMethod(payBaseAmount.value, rechargeForm.payment_type)
})

const rechargeDialogTitle = computed(() => {
  if (rechargePhase.value !== 'paying') return t('team.billing.rechargeTitle')
  const method = payingState.value?.paymentType || ''
  if (isBuiltInAlipayMethod(method)) return `${t('team.billing.rechargeTitle')} · ${t('payment.methods.alipay', '支付宝')}`
  if (isBuiltInWxpayMethod(method)) return `${t('team.billing.rechargeTitle')} · ${t('payment.methods.wxpay', '微信支付')}`
  return t('team.billing.rechargeTitle')
})

const rechargeSubmitButtonClass = computed(() => {
  const method = rechargeForm.payment_type
  if (isBuiltInAlipayMethod(method)) return 'bg-[#02A9F1] text-white hover:bg-[#0296D8]'
  if (isBuiltInWxpayMethod(method)) return 'bg-[#09BB07] text-white hover:bg-[#08A506]'
  return 'btn-primary'
})

watch(
  methodOptions,
  (opts) => {
    if (opts.length === 0) return
    const current = opts.find((m) => m.type === rechargeForm.payment_type)
    if (!current || !current.available) {
      const firstAvailable = opts.find((m) => m.available) || opts[0]
      if (firstAvailable) {
        rechargeForm.payment_type = firstAvailable.type
      }
    }
  },
  { immediate: true }
)

function selectRechargeAmount(amountValue: number) {
  rechargeForm.amount = amountValue
  rechargeError.value = ''
}

function entryTypeLabel(entryType: string): string {
  const key = `team.billing.entryTypes.${entryType}`
  const translated = t(key)
  return translated === key ? entryType : translated
}

function orderStatusLabel(status: string): string {
  const lower = String(status || '').toLowerCase()
  const key = `payment.status.${lower}`
  const translated = t(key)
  if (translated !== key) return translated
  const fallbackMap: Record<string, string> = {
    pending: '待支付',
    paid: '已支付',
    completed: '已完成',
    cancelled: '已取消',
    expired: '已过期',
    failed: '失败',
    refunded: '已退款',
    recharging: '入账中',
  }
  return fallbackMap[lower] || status
}

function orderStatusClass(status: string): string {
  switch (String(status || '').toUpperCase()) {
    case 'COMPLETED':
      return 'bg-emerald-50 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300'
    case 'PAID':
    case 'RECHARGING':
      return 'bg-sky-50 text-sky-700 dark:bg-sky-500/15 dark:text-sky-300'
    case 'PENDING':
      return 'bg-amber-50 text-amber-700 dark:bg-amber-500/15 dark:text-amber-300'
    case 'FAILED':
      return 'bg-red-50 text-red-700 dark:bg-red-500/15 dark:text-red-300'
    case 'REFUNDED':
    case 'PARTIALLY_REFUNDED':
      return 'bg-violet-50 text-violet-700 dark:bg-violet-500/15 dark:text-violet-300'
    default:
      return 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
  }
}

async function loadOrders() {
  try {
    orders.value = await teamAPI.listRechargeOrders(props.team.id, { limit: 50 })
  } catch {
    orders.value = []
  }
}

function ledgerActor(entry: TeamLedgerEntry) {
  if (!entry.actor_user_id) return '—'
  const member = membersByUserID.value.get(entry.actor_user_id)
  return entry.actor_username || entry.actor_email || member?.username || member?.email || `#${entry.actor_user_id}`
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

function buildHostedRouteUrl(path: string, params: Record<string, string | undefined>): string {
  const query = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v) query.set(k, v)
  }
  const qs = query.toString()
  return qs ? `${path}?${qs}` : path
}

function launchTeamPaymentResult(
  result: CreateOrderResult,
  requestType: string,
  preopenedPopup: Window | null,
  popupName: string
) {
  const closePreopenedPopup = () => {
    if (preopenedPopup && !preopenedPopup.closed) {
      try {
        preopenedPopup.close()
      } catch {
        // Ignore popup close failures.
      }
    }
  }

  const openWindow = (url: string) => {
    if (preopenedPopup && !preopenedPopup.closed) {
      try {
        bindPaymentPopupContext(preopenedPopup, { orderId: result.order_id })
        preopenedPopup.location.href = url
        return
      } catch {
        // Fall back to regular window.open below.
      }
    }
    const win = window.open('', popupName, getPaymentPopupFeatures())
    bindPaymentPopupContext(win, { orderId: result.order_id })
    if (win && !win.closed) win.location.href = url
    else window.location.href = url
  }

  const visibleMethod = normalizeVisibleMethod(result.payment_type || requestType) || requestType
  const stripeRouteUrl = result.client_secret && visibleMethod === 'stripe'
    ? buildHostedRouteUrl('/payment/stripe', {
        order_id: String(result.order_id),
      })
    : ''
  const airwallexRouteUrl = result.client_secret && result.intent_id
    ? buildHostedRouteUrl('/payment/airwallex', {
        order_id: String(result.order_id),
        out_trade_no: result.out_trade_no || undefined,
      })
    : ''

  const decision = decidePaymentLaunch(result, {
    visibleMethod,
    orderType: 'balance',
    isMobile: isMobileDevice(),
    isWechatBrowser: typeof window !== 'undefined' && /MicroMessenger/i.test(window.navigator.userAgent),
    forceQRCode: !!(checkoutInfo.value?.alipay_force_qrcode && visibleMethod === 'alipay'),
    mobilePrecreateDeepLink: checkoutInfo.value?.alipay_mobile_precreate_deep_link === true,
    stripePopupUrl: stripeRouteUrl,
    stripeRouteUrl,
    airwallexRouteUrl,
  })

  if (decision.kind === 'unhandled') {
    closePreopenedPopup()
    rechargeError.value = t('team.billing.channelUnavailable')
    return false
  }

  payingState.value = decision.paymentState
  rechargePhase.value = 'paying'

  if (decision.kind === 'qr_waiting' || decision.kind === 'status_waiting' || decision.kind === 'checkout_frame') {
    closePreopenedPopup()
    return true
  }

  if (decision.kind === 'stripe_popup' && decision.paymentState.payUrl) {
    openWindow(decision.paymentState.payUrl)
    return true
  }
  if (decision.kind === 'stripe_route' && decision.paymentState.payUrl) {
    closePreopenedPopup()
    window.location.href = decision.paymentState.payUrl
    return true
  }
  if (decision.kind === 'airwallex_route' && decision.paymentState.payUrl) {
    closePreopenedPopup()
    window.location.href = decision.paymentState.payUrl
    return true
  }
  if (decision.kind === 'redirect_waiting' && decision.paymentState.payUrl) {
    if (isMobileDevice()) {
      closePreopenedPopup()
      window.location.href = decision.paymentState.payUrl
      return true
    }
    if (visibleMethod === 'alipay') {
      closePreopenedPopup()
      return true
    }
    openWindow(decision.paymentState.payUrl)
  }
  return true
}

async function openRechargeModal() {
  rechargePhase.value = 'select'
  payingState.value = null
  rechargeError.value = ''
  resumingNotice.value = ''
  showRechargeModal.value = true
  loadingCheckout.value = true
  try {
    const { data } = await paymentAPI.getCheckoutInfo()
    checkoutInfo.value = data
  } catch (err) {
    if (!checkoutInfo.value) {
      rechargeError.value = extractTeamErrorMessage(err)
    }
  } finally {
    loadingCheckout.value = false
  }

  const options = displayRechargeOptions.value
  const amountValid = options.some((o) => o.amount === rechargeForm.amount)
  if (options.length > 0 && (!amountValid || rechargeForm.amount <= 0)) {
    const preferred = options.find((o) => o.recommended) || options[0]
    rechargeForm.amount = preferred.amount
  } else if (options.length === 0 && !acceptsCustomAmount.value) {
    rechargeForm.amount = 0
  }

  const firstMethod = methodOptions.value.find((m) => m.available) || methodOptions.value[0]
  if (firstMethod && (!rechargeForm.payment_type || !amountFitsMethod(payBaseAmount.value, rechargeForm.payment_type))) {
    rechargeForm.payment_type = firstMethod.type
  }
}

function closeRechargeModal() {
  const wasPaying = rechargePhase.value === 'paying'
  showRechargeModal.value = false
  rechargePhase.value = 'select'
  payingState.value = null
  resumingNotice.value = ''
  rechargeError.value = ''
  if (wasPaying) {
    void loadOrders()
    emit('refresh-wallet')
  }
}

async function resumeTeamOrder(orderId: number, fallbackOrder?: PaymentOrder, fromConflict = false) {
  resumingOrderId.value = orderId
  rechargeError.value = ''
  resumingNotice.value = fromConflict ? t('team.billing.resumingOrderNotice') : ''
  try {
    const { data } = await paymentAPI.resumeOrder(orderId)
    showRechargeModal.value = true
    const method = normalizeVisibleMethod(data.payment_type || fallbackOrder?.payment_type || '')
      || data.payment_type
      || fallbackOrder?.payment_type
      || ''
    launchTeamPaymentResult(data, method, null, paymentPopupName())
  } catch (err) {
    const msg = extractTeamErrorMessage(err)
    rechargeError.value = msg
    appStore.showError(msg)
  } finally {
    resumingOrderId.value = null
  }
}

async function submitRecharge() {
  if (!canSubmitRecharge.value || submittingRecharge.value) return
  submittingRecharge.value = true
  rechargeError.value = ''
  resumingNotice.value = ''

  const visibleMethod = normalizeVisibleMethod(rechargeForm.payment_type) || rechargeForm.payment_type
  const isWechatBrowser = typeof window !== 'undefined' && /MicroMessenger/i.test(window.navigator.userAgent)
  const popupName = paymentPopupName()
  const preopenedPopup = !isMobileDevice() && visibleMethod === 'stripe'
    ? window.open('', popupName, getPaymentPopupFeatures())
    : null

  const closePreopenedPopup = () => {
    if (preopenedPopup && !preopenedPopup.closed) {
      try {
        preopenedPopup.close()
      } catch {
        // Ignore popup close failures.
      }
    }
  }

  try {
    const sharedPayload = buildCreateOrderPayload({
      amount: rechargeAmount.value,
      paymentType: visibleMethod,
      orderType: 'balance',
      origin: typeof window !== 'undefined' ? window.location.origin : '',
      isMobile: isMobileDevice(),
      isWechatBrowser,
      forceQRCode: !!(checkoutInfo.value?.alipay_force_qrcode && visibleMethod === 'alipay'),
      mobilePrecreateDeepLink: checkoutInfo.value?.alipay_mobile_precreate_deep_link === true,
    })

    const res = await teamAPI.createRechargeOrder(props.team.id, {
      amount: sharedPayload.amount,
      payment_type: sharedPayload.payment_type,
      payment_source: sharedPayload.payment_source,
      return_url: sharedPayload.return_url,
      is_mobile: sharedPayload.is_mobile,
    })

    launchTeamPaymentResult(res, visibleMethod, preopenedPopup, popupName)
    void loadOrders()
  } catch (err: unknown) {
    closePreopenedPopup()
    const code = extractApiErrorCode(err)
    if (code === 'TOO_MANY_PENDING') {
      const anyErr = err as { metadata?: Record<string, unknown>; response?: { data?: { metadata?: Record<string, unknown> } } }
      const metadata = anyErr?.metadata || anyErr?.response?.data?.metadata
      const existingOrderId = Number(metadata?.order_id)
      const fallbackPending = orders.value.find((o) => o.status === 'PENDING')
      const targetOrderId = existingOrderId > 0 ? existingOrderId : fallbackPending?.id
      if (targetOrderId && targetOrderId > 0) {
        await resumeTeamOrder(targetOrderId, fallbackPending, true)
        return
      }
    }
    const msg = extractTeamErrorMessage(err)
    rechargeError.value = msg
    appStore.showError(msg)
  } finally {
    submittingRecharge.value = false
  }
}

function onTeamPaymentSuccess() {
  void Promise.all([loadOrders(), loadLedger(true)])
  emit('refresh-wallet')
}

function onTeamPaymentSettled(outcome: 'success' | 'cancelled' | 'expired') {
  void loadOrders()
  if (outcome === 'success') {
    void loadLedger(true)
    emit('refresh-wallet')
  }
}

function onTeamPaymentDone() {
  closeRechargeModal()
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

function fillMaxTransferAmount() {
  if (maxTransferableAmount.value <= 0) return
  transferForm.amount = maxTransferableAmount.value
  resetTransferIdemKey()
}

async function refreshPersonalBalance() {
  if (typeof authStore.refreshUser !== 'function') return
  refreshingPersonalBalance.value = true
  try {
    await authStore.refreshUser()
  } catch {
    // Keep last known user balance on transient refresh errors.
  } finally {
    refreshingPersonalBalance.value = false
  }
}

function openTransferModal() {
  transferForm.amount = 0
  transferForm.reason = ''
  transferForm.ack = false
  resetTransferIdemKey()
  showTransferModal.value = true
  void refreshPersonalBalance()
}

async function submitTransfer() {
  if (!transferForm.ack || transferForm.amount <= 0 || transferExceedsBalance.value) return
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
    await Promise.all([loadLedger(true), refreshPersonalBalance()])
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
