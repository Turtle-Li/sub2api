<template>
  <AppLayout>
    <div class="user-orders mx-auto max-w-6xl space-y-6">
      <!-- Modern Frameless Header -->
      <header class="flex flex-wrap items-end justify-between gap-4">
        <div class="space-y-1.5">
          <div class="flex flex-wrap items-center gap-2.5">
            <h1 class="text-2xl font-semibold tracking-tight text-gray-900 dark:text-white sm:text-[26px]">
              {{ t('payment.orders.title') }}
            </h1>
            <span class="inline-flex items-center gap-1 rounded-full border border-gray-200/80 bg-white/90 px-3 py-1 text-xs text-gray-500 dark:border-white/[0.1] dark:bg-white/[0.05] dark:text-[#b2b9c9]">
              共 <span class="font-semibold tabular-nums text-gray-900 dark:text-white">{{ pagination.total }}</span> 笔订单
            </span>
          </div>
          <p class="text-sm text-gray-500 dark:text-[#98a1b5]">
            {{ isEnLocale ? 'Track balance top-ups, subscriptions, and shop fulfillment' : '查看余额充值、站内订阅与商城履约记录' }}
          </p>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <RouterLink
            v-if="canShowShopEntry"
            to="/shop"
            class="btn btn-secondary h-9 rounded-full px-4 text-xs font-medium"
          >前往商城</RouterLink>
          <button
            v-if="canShowPaymentEntry"
            class="btn btn-primary h-9 rounded-full px-4 text-xs font-semibold"
            @click="router.push('/purchase')"
          >{{ t('payment.result.backToRecharge') }}</button>
        </div>
      </header>
      <!-- Filters -->
      <details
        :open="filtersInitiallyOpen"
        class="rounded-3xl border border-gray-200/80 bg-white/95 p-5 shadow-sm transition-colors dark:border-white/[0.095] dark:bg-[#1b202e]/90 dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.06)]"
      >
        <summary class="flex cursor-pointer list-none items-center justify-between text-sm font-semibold text-gray-900 focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-violet-500 dark:text-white">
          <span class="inline-flex items-center gap-2">
            <span>筛选订单</span>
            <span
              v-if="activeFilterCount"
              class="inline-flex items-center rounded-full bg-violet-50 px-2.5 py-0.5 text-xs font-medium text-violet-700 dark:border dark:border-violet-400/25 dark:bg-violet-500/15 dark:text-violet-200"
            >已选 {{ activeFilterCount }} 项</span>
          </span>
          <span class="text-xs font-normal text-gray-400 dark:text-[#858ea3]">展开 / 收起</span>
        </summary>
        <div class="mt-4 grid items-end gap-3.5 sm:grid-cols-2 xl:grid-cols-[repeat(4,minmax(0,1fr))_38px]">
          <div class="min-w-0 space-y-1.5"><p class="text-xs font-medium text-gray-500 dark:text-[#98a1b5]">支付状态</p><Select :aria-label="t('payment.orders.status')" v-model="currentFilter" :options="statusFilters" class="w-full" @change="handleFilterChange" /></div>
          <div class="min-w-0 space-y-1.5"><p class="text-xs font-medium text-gray-500 dark:text-[#98a1b5]">订单类型</p><Select v-model="orderTypeFilter" :options="[{ value: '', label: '全部订单类型' }, { value: 'manual_shop', label: '商城订单' }, { value: 'balance', label: '余额充值' }, { value: 'subscription', label: '站内订阅' }, { value: 'reset_card', label: '重置卡' }]" aria-label="订单类型" class="w-full" @change="handleFilterChange" /></div>
          <div class="min-w-0 space-y-1.5"><p class="text-xs font-medium text-gray-500 dark:text-[#98a1b5]">履约状态</p><Select v-model="fulfillmentFilter" :options="fulfillmentOptions" :aria-label="t('payment.orderOps.fulfillmentFilterLabel')" class="w-full" @change="handleFilterChange" /></div>
          <div class="min-w-0 space-y-1.5"><p class="text-xs font-medium text-gray-500 dark:text-[#98a1b5]">发票状态</p><Select v-model="invoiceFilter" :options="invoiceOptions" :aria-label="t('payment.invoice.currentStatus')" class="w-full" @change="handleFilterChange" /></div>
          <button type="button" @click="fetchOrders()" :disabled="loading" class="btn btn-secondary h-[38px] w-[38px] rounded-xl p-0" :title="t('common.refresh')" :aria-label="t('common.refresh')">
            <Icon name="refresh" size="sm" :class="loading ? 'animate-spin' : ''" />
          </button>
        </div>
      </details>

      <!-- Table -->
      <OrderTable :orders="orders" :loading="loading">
        <template #payment-status="{ row }">
          <div class="space-y-1">
            <OrderStatusBadge
              :data-test="`order-status-${row.id}`"
              :status="row.status"
              :cancellation-pending="isCancellationPending(row)"
            />
            <OrderLifecycleBadge
              v-if="row.status !== 'PAID' || paymentFact(row) !== 'PAID'"
              :data-test="`order-payment-fact-${row.id}`"
              kind="payment"
              :value="paymentFact(row)"
            />
          </div>
        </template>
        <template #actions="{ row }">
          <div class="flex flex-wrap items-center gap-1.5">
            <button type="button" class="btn btn-secondary h-[30px] rounded-lg px-2.5 py-0 text-xs" @click="openDetails(row)">{{ t('common.view') }}</button>
            <template v-if="row.status === 'PENDING'">
              <template v-if="isCancellationPending(row)">
                <span
                  :data-test="`order-cancellation-pending-${row.id}`"
                  class="inline-flex h-[30px] items-center gap-1.5 rounded-lg border border-amber-200 bg-amber-50 px-2.5 text-xs font-medium text-amber-800 dark:border-amber-400/25 dark:bg-amber-500/15 dark:text-amber-200"
                  role="status"
                >
                  <Icon name="sync" size="xs" />
                  {{ t('payment.orderOps.cancellationPending') }}
                </span>
                <button
                  :data-test="`retry-cancel-order-${row.id}`"
                  type="button"
                  class="btn btn-secondary h-[30px] rounded-lg border-red-200 px-2.5 py-0 text-xs text-red-700 hover:border-red-300 hover:bg-red-50 dark:border-red-400/25 dark:text-red-300 dark:hover:border-red-400/40 dark:hover:bg-red-500/15"
                  :disabled="cancellingOrderId === row.id"
                  @click="handleCancel(row)"
                >
                  <Icon name="sync" size="xs" />
                  {{ t('payment.orderOps.retryCancellation') }}
                </button>
              </template>
              <span
                v-else-if="isConfirmationPending(row)"
                :data-test="`order-confirmation-pending-${row.id}`"
                class="inline-flex h-[30px] items-center gap-1.5 rounded-lg border border-sky-200 bg-sky-50 px-2.5 text-xs font-medium text-sky-800 dark:border-sky-400/25 dark:bg-sky-500/15 dark:text-sky-200"
                role="status"
              >
                <Icon name="sync" size="xs" class="animate-spin" />
                {{ t('payment.orderOps.confirmationPending') }}
              </span>
              <span
                v-else-if="isPaymentDeadlineReached(row)"
                :data-test="`order-expiry-checking-${row.id}`"
                class="inline-flex h-[30px] items-center gap-1.5 rounded-lg border border-gray-200 bg-gray-50 px-2.5 text-xs font-medium text-gray-700 dark:border-white/[0.1] dark:bg-white/[0.06] dark:text-[#d5dce8]"
                role="status"
              >
                <Icon name="sync" size="xs" class="animate-spin" />
                {{ t('payment.orderOps.paymentExpiryChecking') }}
              </span>
              <template v-else>
                <span
                  :data-test="`order-countdown-${row.id}`"
                  class="inline-flex h-[30px] items-center gap-1 rounded-lg bg-violet-50 px-2.5 text-xs font-semibold tabular-nums text-violet-700 dark:border dark:border-violet-400/25 dark:bg-violet-500/15 dark:text-violet-200"
                  :title="t('payment.orderOps.paymentExpiresIn', { time: paymentCountdown(row) })"
                >
                  <Icon name="clock" size="xs" />
                  {{ paymentCountdown(row) }}
                </span>
                <button
                  :data-test="`continue-payment-${row.id}`"
                  type="button"
                  class="inline-flex h-[30px] items-center justify-center gap-1.5 rounded-lg bg-violet-600 px-3 text-xs font-medium text-white transition-colors hover:bg-violet-500 disabled:cursor-not-allowed disabled:opacity-50 dark:bg-violet-500 dark:text-white dark:hover:bg-violet-400"
                  :disabled="resumingOrderId === row.id"
                  @click="continuePayment(row)"
                >
                  <Icon name="creditCard" size="xs" />
                  {{ resumingOrderId === row.id ? t('common.processing') : t('payment.continuePayment') }}
                </button>
                <button
                  :data-test="`cancel-order-${row.id}`"
                  type="button"
                  class="btn btn-secondary h-[30px] rounded-lg border-red-200 px-2.5 py-0 text-xs text-red-700 hover:border-red-300 hover:bg-red-50 dark:border-red-400/25 dark:text-red-300 dark:hover:border-red-400/40 dark:hover:bg-red-500/15"
                  :disabled="cancellingOrderId === row.id"
                  @click="handleCancel(row)"
                >
                  <Icon name="x" size="xs" />
                  {{ t('payment.orders.cancel') }}
                </button>
              </template>
            </template>
            <button v-if="canRequestRefund(row)" @click="openRefundDialog(row)" class="inline-flex h-[30px] items-center gap-1 rounded-lg px-2 text-xs font-medium text-violet-600 transition-colors hover:bg-violet-50 dark:text-violet-300 dark:hover:bg-violet-500/15">
              <Icon name="dollar" size="xs" />
              <span>{{ t('payment.orders.requestRefund') }}</span>
            </button>
            <button v-if="canOpenInvoice(row)" @click="openInvoiceDialog(row)" class="inline-flex h-[30px] items-center gap-1 rounded-lg px-2 text-xs font-medium text-sky-600 transition-colors hover:bg-sky-50 dark:text-sky-300 dark:hover:bg-sky-500/15">
              <Icon :name="row.invoice?.status === 'ISSUED' ? 'mail' : 'document'" size="xs" />
              <span>{{ invoiceActionLabel(row) }}</span>
            </button>
          </div>
        </template>
      </OrderTable>

      <!-- Pagination -->
      <Pagination
        v-if="pagination.total > 0"
        :page="pagination.page"
        :total="pagination.total"
        :page-size="pagination.page_size"
        @update:page="handlePageChange"
        @update:pageSize="handlePageSizeChange"
      />
    </div>

    <BaseDialog :show="!!detailOrder" :title="t('payment.orderOps.detail')" @close="closeDetails">
      <div v-if="detailOrder" class="space-y-5">
        <section data-test="order-detail-purchase" class="space-y-3">
          <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('payment.orderOps.purchaseInfo') }}</h3>
          <dl class="grid grid-cols-1 gap-3 border-b border-gray-100 pb-3.5 text-sm dark:border-white/[0.08] sm:grid-cols-2">
            <div>
              <dt class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.orderId') }}</dt>
              <dd class="mt-0.5 font-mono text-gray-900 dark:text-white">#{{ detailOrder.id }}</dd>
            </div>
            <div class="min-w-0 sm:col-span-2">
              <dt class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.orderNo') }}</dt>
              <dd class="mt-1.5 flex min-w-0 items-start justify-between gap-2 rounded-xl border border-gray-100 bg-gray-50/90 px-3 py-2 dark:border-white/[0.08] dark:bg-[#131723]/80">
                <code data-test="detail-order-number" class="min-w-0 break-all font-mono text-xs text-gray-900 dark:text-white">{{ detailOrder.out_trade_no }}</code>
                <button
                  type="button"
                  class="inline-flex shrink-0 items-center gap-1 text-xs font-medium text-violet-600 hover:text-violet-700 dark:text-violet-300 dark:hover:text-violet-200"
                  @click="copyOrderNumber(detailOrder.out_trade_no)"
                >
                  <Icon name="copy" size="xs" />
                  {{ t('payment.orderOps.copyOrder') }}
                </button>
              </dd>
            </div>
          </dl>
          <OrderPurchaseSnapshot :order="detailOrder" :show-title="false" :show-financials="false" />
        </section>

        <section data-test="order-detail-financials" class="space-y-3 border-t border-gray-100 pt-4 dark:border-white/[0.08]">
          <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('payment.orderOps.amountAndDiscount') }}</h3>
          <dl class="grid grid-cols-1 gap-3 text-sm sm:grid-cols-2">
            <div>
              <dt class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.payAmount') }}</dt>
              <dd class="font-semibold text-gray-900 dark:text-white">{{ formatOrderAmount(detailOrder.pay_amount, detailOrder.currency) }}</dd>
            </div>
            <div v-if="detailOrder.order_type === 'balance'">
              <dt class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.creditedAmount') }}</dt>
              <dd class="font-semibold text-gray-900 dark:text-white">${{ detailOrder.amount.toFixed(2) }}</dd>
            </div>
            <div v-if="detailOrder.product_snapshot?.price != null">
              <dt class="text-gray-500 dark:text-[#98a1b5]">{{ t(detailOrder.order_type === 'reset_card' ? 'payment.orderOps.resetCardTotalPrice' : 'payment.orderOps.listPrice') }}</dt>
              <dd class="text-gray-900 dark:text-white">{{ formatOrderAmount(detailOrder.product_snapshot.price, detailOrder.product_snapshot.currency || (detailOrder.order_type === 'balance' ? detailOrder.currency : 'USD')) }}</dd>
            </div>
            <template v-if="detailPaymentDiscount">
              <div>
                <dt class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orderOps.paymentCoupon') }}</dt>
                <dd><code class="font-mono text-gray-900 dark:text-white">{{ detailPaymentDiscount.code }}</code></dd>
              </div>
              <div>
                <dt class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orderOps.originalPayment') }}</dt>
                <dd class="text-gray-900 dark:text-white">{{ formatOrderAmount(Number(detailPaymentDiscount.original_amount), detailPaymentDiscount.currency) }}</dd>
              </div>
              <div>
                <dt class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orderOps.paymentDiscount') }}</dt>
                <dd class="text-emerald-700 dark:text-emerald-300">-{{ formatOrderAmount(Number(detailPaymentDiscount.discount_amount), detailPaymentDiscount.currency) }}</dd>
              </div>
              <div>
                <dt class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orderOps.finalPayment') }}</dt>
                <dd class="font-semibold text-gray-900 dark:text-white">{{ formatOrderAmount(Number(detailPaymentDiscount.pay_amount), detailPaymentDiscount.currency) }}</dd>
              </div>
            </template>
          </dl>
        </section>

        <section data-test="order-detail-status" class="space-y-3 border-t border-gray-100 pt-4 dark:border-white/[0.08]">
          <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('payment.orderOps.statusAndFulfillment') }}</h3>
          <div class="flex flex-wrap gap-2">
            <OrderStatusBadge :status="detailOrder.status" :cancellation-pending="isCancellationPending(detailOrder)" />
            <OrderLifecycleBadge kind="payment" :value="paymentFact(detailOrder)" />
            <OrderLifecycleBadge kind="fulfillment" :value="fulfillmentFact(detailOrder)" />
          </div>
          <p v-if="detailOrder.invoice" class="text-sm text-gray-600 dark:text-[#b2b9c9]">
            {{ t('payment.invoice.currentStatus') }}: {{ t(`payment.invoice.status.${detailOrder.invoice.status.toLowerCase()}`) }}
          </p>
          <p v-if="detailOrder.needs_manual_review" class="text-sm text-amber-700 dark:text-amber-300">{{ t('payment.orderOps.reviewRequired') }}</p>
        </section>

        <section data-test="order-detail-timeline" class="space-y-3 border-t border-gray-100 pt-4 dark:border-white/[0.08]">
          <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('payment.orderOps.timeline') }}</h3>
          <dl class="grid grid-cols-1 gap-3 text-sm sm:grid-cols-2">
            <div><dt class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.createdAt') }}</dt><dd class="text-gray-900 dark:text-white">{{ formatOrderDateTime(detailOrder.created_at) }}</dd></div>
            <div v-if="detailOrder.paid_at"><dt class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.admin.paidAt') }}</dt><dd class="text-gray-900 dark:text-white">{{ formatOrderDateTime(detailOrder.paid_at) }}</dd></div>
            <div v-if="detailOrder.completed_at"><dt class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orderOps.fulfillment.fulfilled') }}</dt><dd class="text-gray-900 dark:text-white">{{ formatOrderDateTime(detailOrder.completed_at) }}</dd></div>
          </dl>
          <div v-if="canRequestRefund(detailOrder) || canOpenInvoice(detailOrder)" class="flex flex-wrap gap-2 border-t border-gray-100 pt-3 dark:border-white/[0.08]">
            <button v-if="canRequestRefund(detailOrder)" type="button" class="btn btn-secondary btn-sm" @click="openRefundFromDetails(detailOrder)">{{ t('payment.orders.requestRefund') }}</button>
            <button v-if="canOpenInvoice(detailOrder)" type="button" class="btn btn-secondary btn-sm" @click="openInvoiceFromDetails(detailOrder)">{{ invoiceActionLabel(detailOrder) }}</button>
          </div>
          <p
            v-if="selfRefundUnavailableNote(detailOrder)"
            data-test="detail-self-refund-note"
            class="rounded-xl border border-gray-200/80 bg-gray-50/80 px-3 py-2 text-xs text-gray-600 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-[#98a1b5]"
          >
            {{ selfRefundUnavailableNote(detailOrder) }}
          </p>
        </section>
      </div>
    </BaseDialog>
    <!-- Cancel Confirm Dialog -->
    <BaseDialog
      :show="!!cancelTarget"
      :title="t('payment.orders.cancel')"
      width="narrow"
      :close-on-escape="cancellingOrderId === null"
      :close-on-click-outside="cancellingOrderId === null"
      :show-close-button="cancellingOrderId === null"
      @close="closeCancelDialog"
    >
      <div v-if="cancelTarget" class="space-y-4">
        <div class="flex items-start gap-3 rounded-2xl border border-red-100 bg-red-50/70 p-3.5 dark:border-red-400/25 dark:bg-red-500/10">
          <span class="flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-red-100 text-red-600 dark:bg-red-500/20 dark:text-red-300">
            <Icon name="x" size="sm" />
          </span>
          <div class="min-w-0">
            <p class="text-sm font-medium text-gray-900 dark:text-white">{{ t('payment.confirmCancel') }}</p>
            <p class="mt-1 text-xs leading-5 text-gray-600 dark:text-[#b2b9c9]">{{ t('payment.orderOps.cancelNotice') }}</p>
          </div>
        </div>
        <dl class="space-y-2 rounded-2xl border border-gray-100 bg-gray-50 p-3.5 text-sm dark:border-white/[0.08] dark:bg-[#131723]/80">
          <div class="flex items-start justify-between gap-4">
            <dt class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.orderNo') }}</dt>
            <dd class="max-w-[65%] break-all text-right font-mono text-xs text-gray-900 dark:text-white">{{ cancelTarget.out_trade_no }}</dd>
          </div>
          <div class="flex items-center justify-between gap-4">
            <dt class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.payAmount') }}</dt>
            <dd class="font-semibold text-gray-900 dark:text-white">{{ currencySymbol(cancelTarget.currency) }}{{ cancelTarget.pay_amount.toFixed(2) }}</dd>
          </div>
        </dl>
        <p v-if="cancelError" data-test="cancel-order-error" class="rounded-xl border border-red-200 bg-red-50 p-3 text-sm text-red-700 dark:border-red-400/25 dark:bg-red-500/15 dark:text-red-300" role="alert">
          {{ cancelError }}
        </p>
      </div>
      <template #footer>
        <div class="flex justify-end gap-3">
          <button data-test="dismiss-cancel-order" class="btn btn-secondary" :disabled="!!cancellingOrderId" @click="closeCancelDialog">{{ t('payment.orderOps.keepOrder') }}</button>
          <button data-test="confirm-cancel-order" class="btn btn-danger" :disabled="!!cancellingOrderId" @click="confirmCancel">{{ cancellingOrderId ? t('common.processing') : t('payment.orders.cancel') }}</button>
        </div>
      </template>
    </BaseDialog>

    <BaseDialog
      :show="!!resumedPayment"
      :title="resumeDialogTitle"
      width="normal"
      mobile-sheet
      @close="closeResumedPayment"
    >
      <PaymentStatusPanel
        v-if="resumedPayment"
        :key="`${resumedPayment.orderId}-${resumedPayment.createdAt}`"
        :order-id="resumedPayment.orderId"
        :amount="resumedPayment.amount"
        :pay-amount="resumedPayment.payAmount"
        :qr-code="resumedPayment.qrCode"
        :expires-at="resumedPayment.expiresAt"
        :payment-type="resumedPayment.paymentType"
        :pay-url="resumedPayment.payUrl"
        :checkout-frame-url="resumedPayment.checkoutFrameUrl"
        :allow-checkout-frame="true"
        :order-type="resumedPayment.orderType"
        :currency="resumedPayment.currency"
        :out-trade-no="resumedPayment.outTradeNo"
        :mobile-alipay-deep-link="resumedPayment.alipayMobilePrecreateDeepLink"
        :payment-discount="resumedPayment.paymentDiscount"
        :wechat-jsapi="resumedWechatJsapi"
        @done="closeResumedPayment"
        @settled="onResumedPaymentSettled"
        @success="onResumedPaymentSuccess"
      />
    </BaseDialog>

    <!-- Refund Dialog -->
    <BaseDialog
      :show="!!refundTarget"
      :title="t('payment.orders.requestRefund')"
      :close-on-escape="!actionLoading"
      :close-on-click-outside="!actionLoading"
      :show-close-button="!actionLoading"
      @close="closeRefundDialog"
    >
      <div v-if="refundTarget" class="space-y-4">
        <div class="rounded-2xl border border-gray-100 bg-gray-50 p-4 dark:border-white/[0.08] dark:bg-[#131723]/80">
          <div class="flex justify-between text-sm">
            <span class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.orderId') }}</span>
            <span class="font-mono text-gray-900 dark:text-white">#{{ refundTarget.id }}</span>
          </div>
          <div class="mt-2 flex justify-between text-sm">
            <span class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.payAmount') }}</span>
            <span class="text-gray-900 dark:text-white">{{ formatOrderAmount(refundTarget.pay_amount, refundTarget.currency) }}</span>
          </div>
          <div v-if="refundTarget.self_refund_deadline" class="mt-2 flex justify-between text-xs">
            <span class="text-gray-500 dark:text-[#98a1b5]">{{ t('payment.orders.selfRefundDeadline') }}</span>
            <span class="font-mono text-gray-700 dark:text-slate-300">{{ formatOrderDateTime(refundTarget.self_refund_deadline) }}</span>
          </div>
        </div>
        <p class="rounded-xl border border-amber-200/80 bg-amber-50/80 px-3.5 py-2.5 text-xs leading-5 text-amber-800 dark:border-amber-400/20 dark:bg-amber-500/10 dark:text-amber-200">
          {{ selfRefundPolicyNotice }}
        </p>
        <div>
          <label class="input-label">{{ t('payment.refundReason') }}</label>
          <textarea v-model="refundReason" rows="3" class="input mt-1 w-full" :placeholder="t('payment.refundReasonPlaceholder')" />
        </div>
      </div>
      <template #footer>
        <div class="flex justify-end gap-3">
          <button class="btn btn-secondary" :disabled="actionLoading" @click="closeRefundDialog">{{ t('common.cancel') }}</button>
          <button class="btn btn-primary" :disabled="actionLoading || !refundReason.trim()" @click="confirmRefund">{{ actionLoading ? t('common.processing') : t('payment.orders.requestRefund') }}</button>
        </div>
      </template>
    </BaseDialog>

    <InvoiceRequestDialog
      :show="!!invoiceTarget"
      :order="invoiceTarget"
      :submitting="invoiceSubmitting"
      @close="closeInvoiceDialog"
      @submit="submitInvoiceRequest"
    />
  </AppLayout>
</template>

<script setup lang="ts">
import { ref, reactive, computed, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useAppStore } from '@/stores'
import { paymentAPI } from '@/api/payment'
import { extractApiErrorCode, extractI18nErrorMessage, extractMappedI18nErrorMessage } from '@/utils/apiError'
import type { CreateInvoiceRequest, PaymentOrder, WechatJSAPIPayload } from '@/types/payment'
import AppLayout from '@/components/layout/AppLayout.vue'
import Pagination from '@/components/common/Pagination.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import OrderTable from '@/components/payment/OrderTable.vue'
import InvoiceRequestDialog from '@/components/payment/InvoiceRequestDialog.vue'
import OrderPurchaseSnapshot from '@/components/payment/OrderPurchaseSnapshot.vue'
import OrderLifecycleBadge from '@/components/payment/OrderLifecycleBadge.vue'
import OrderStatusBadge from '@/components/payment/OrderStatusBadge.vue'
import PaymentStatusPanel from '@/components/payment/PaymentStatusPanel.vue'
import { fulfillmentFact, paymentFact } from '@/components/payment/orderPresentation'
import {
  clearQueuedPaymentCancellation,
  decidePaymentLaunch,
  queuePaymentCancellation,
  readQueuedPaymentCancellationIds,
  type PaymentRecoverySnapshot,
} from '@/components/payment/paymentFlow'
import { FeatureFlags, isPaymentEntryVisible, resolveFeatureFlag } from '@/utils/featureFlags'
import { isMobileDevice } from '@/utils/device'
import { formatOrderDateTime } from '@/components/payment/orderUtils'
import { currencySymbol, formatPaymentAmount } from '@/components/payment/currency'

const { t, locale } = useI18n()
const isEnLocale = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const router = useRouter()
const appStore = useAppStore()
const canShowShopEntry = computed(() => resolveFeatureFlag(appStore.cachedPublicSettings, FeatureFlags.shopEntry))

// Recharge CTA stays gated on the loaded payment switch; the presentation-only
// entry switch additionally hides it while keeping this history page reachable.
const canShowPaymentEntry = computed(
  () => Boolean(appStore.cachedPublicSettings?.payment_enabled) && isPaymentEntryVisible(),
)

const loading = ref(false)
const actionLoading = ref(false)
const orders = ref<PaymentOrder[]>([])
const refundEligibleProviders = ref<Set<string>>(new Set())
const filtersInitiallyOpen = typeof window !== 'undefined' && typeof window.matchMedia === 'function' ? window.matchMedia('(min-width: 768px)').matches : true
const currentFilter = ref('')
const fulfillmentFilter = ref('')
const invoiceFilter = ref('')
const detailOrder = ref<PaymentOrder | null>(null)
const orderTypeFilter = ref('')
const activeFilterCount = computed(() => [currentFilter.value, orderTypeFilter.value, fulfillmentFilter.value, invoiceFilter.value].filter(Boolean).length)
const detailPaymentDiscount = computed(() => detailOrder.value?.product_snapshot?.payment_discount)
const fulfillmentOptions = computed(() => [
  { value: '', label: t('payment.orderOps.allFulfillments') },
  ...['PENDING', 'FAILED', 'FULFILLED', 'NOT_STARTED'].map(value => ({ value, label: t(`payment.orderOps.fulfillment.${value.toLowerCase()}`) })),
])
const invoiceOptions = computed(() => [
  { value: '', label: t('payment.invoice.admin.allStatuses') },
  { value: 'NONE', label: t('payment.invoice.admin.notRequested') },
  ...['PENDING', 'PROCESSING', 'ISSUED', 'REJECTED'].map(value => ({ value, label: t(`payment.invoice.status.${value.toLowerCase()}`) })),
])
function handleFilterChange() { pagination.page = 1; fetchOrders() }
let detailRequestSequence = 0
function closeDetails() { detailRequestSequence++; detailOrder.value = null }
async function openDetails(order: PaymentOrder) {
  if (order.order_type === 'manual_shop') { await router.push(`/shop/orders/${order.id}`); return }
  const sequence = ++detailRequestSequence
  detailOrder.value = order
  try {
    const response = await paymentAPI.getOrder(order.id)
    if (sequence === detailRequestSequence && detailOrder.value?.id === order.id) detailOrder.value = response.data
  } catch {
    if (sequence === detailRequestSequence && detailOrder.value?.id === order.id) appStore.showError(t('common.error'))
  }
}
async function copyOrderNumber(value: string) {
  try { await navigator.clipboard.writeText(value); appStore.showSuccess(t('common.success')) }
  catch { appStore.showError(t('payment.orderOps.copyFailed')) }
}

function formatOrderAmount(amount: number, currency?: string): string {
  return formatPaymentAmount(amount, currency)
}
const cancelTarget = ref<PaymentOrder | null>(null)
const cancellingOrderId = ref<number | null>(null)
const cancelError = ref('')
const resumingOrderId = ref<number | null>(null)
const resumedPayment = ref<PaymentRecoverySnapshot | null>(null)
const resumedWechatJsapi = ref<WechatJSAPIPayload | undefined>()
const now = ref(Date.now())
const confirmationPendingOrderIds = ref<Set<number>>(new Set())
const cancellationPendingOrderIds = ref<Set<number>>(new Set())
const locallyCancelledOrderIds = ref<Set<number>>(new Set())
const cancellationRequestInFlight = new Set<number>()
const cancellationRequestRetryAt = new Map<number, number>()
const refundTarget = ref<PaymentOrder | null>(null)
const refundReason = ref('')
const invoiceTarget = ref<PaymentOrder | null>(null)
const invoiceSubmitting = ref(false)
const pagination = reactive({ page: 1, page_size: 20, total: 0 })

const statusFilters = computed(() => [
  { value: '', label: t('common.all') },
  { value: 'PENDING', label: t('payment.status.pending') },
  { value: 'COMPLETED', label: t('payment.status.completed') },
  { value: 'FAILED', label: t('payment.status.failed') },
  { value: 'REFUNDED', label: t('payment.status.refunded') },
])

let listRequest = 0
async function fetchOrders(options: { silent?: boolean } = {}) {
  const request = ++listRequest
  loading.value = true
  try {
    const res = await paymentAPI.getMyOrders({
      page: pagination.page,
      page_size: pagination.page_size,
      status: currentFilter.value || undefined,
      fulfillment_status: fulfillmentFilter.value || undefined,
      order_type: orderTypeFilter.value || undefined,
      invoice_status: invoiceFilter.value || undefined,
    })
    if (request !== listRequest) return
    orders.value = applyCancellationFence(res.data.items || [])
    pagination.total = res.data.total || 0
    refreshPaymentLifecycle()
  } catch (err: unknown) {
    if (!options.silent) {
      appStore.showError(extractI18nErrorMessage(err, t, 'payment.errors', t('common.error')))
    }
  } finally {
    if (request === listRequest) loading.value = false
  }
}

function handlePageChange(page: number) { pagination.page = page; fetchOrders() }
function handlePageSizeChange(size: number) { pagination.page_size = size; pagination.page = 1; fetchOrders() }

function isConfirmationPending(order: PaymentOrder): boolean {
  return confirmationPendingOrderIds.value.has(order.id)
}

function isCancellationPending(order: PaymentOrder): boolean {
  return order.cancellation_pending === true || cancellationPendingOrderIds.value.has(order.id)
}

function applyCancellationFence(items: PaymentOrder[]): PaymentOrder[] {
  const next = new Set(cancellationPendingOrderIds.value)
  const locallyCancelled = new Set(locallyCancelledOrderIds.value)
  const result = items.map((order) => {
    if (locallyCancelled.has(order.id)) {
      if (order.status === 'PENDING') return { ...order, status: 'CANCELLED' as const, cancellation_pending: false }
      locallyCancelled.delete(order.id)
    }
    if (order.status !== 'PENDING') {
      next.delete(order.id)
      if (typeof window !== 'undefined') clearQueuedPaymentCancellation(window.localStorage, order.id)
      return order
    }
    if (!next.has(order.id)) return order
    return { ...order, cancellation_pending: true }
  })
  cancellationPendingOrderIds.value = next
  locallyCancelledOrderIds.value = locallyCancelled
  return result
}

function setConfirmationPending(orderId: number, pending: boolean) {
  const next = new Set(confirmationPendingOrderIds.value)
  if (pending) next.add(orderId)
  else next.delete(orderId)
  confirmationPendingOrderIds.value = next
}

function paymentRemainingSeconds(order: PaymentOrder): number {
  const expiresAt = Date.parse(order.expires_at)
  if (!Number.isFinite(expiresAt)) return 0
  return Math.max(0, Math.floor((expiresAt - now.value) / 1000))
}

function paymentCountdown(order: PaymentOrder): string {
  const seconds = paymentRemainingSeconds(order)
  const minutes = Math.floor(seconds / 60)
  return `${String(minutes).padStart(2, '0')}:${String(seconds % 60).padStart(2, '0')}`
}

function isPaymentDeadlineReached(order: PaymentOrder): boolean {
  return paymentRemainingSeconds(order) <= 0
}

function canContinuePayment(order: PaymentOrder): boolean {
  return order.status === 'PENDING'
    && !isCancellationPending(order)
    && !isConfirmationPending(order)
    && !isPaymentDeadlineReached(order)
}

function canRetryCancellation(order: PaymentOrder): boolean {
  return order.status === 'PENDING' && !isConfirmationPending(order)
}

function updateOrder(updated: PaymentOrder) {
  if (updated.status !== 'PENDING') {
    const next = new Set(cancellationPendingOrderIds.value)
    next.delete(updated.id)
    cancellationPendingOrderIds.value = next
    paymentSyncStates.delete(updated.id)
    setConfirmationPending(updated.id, false)
    if (typeof window !== 'undefined') clearQueuedPaymentCancellation(window.localStorage, updated.id)
  } else if (isCancellationPending(updated)) {
    updated = { ...updated, cancellation_pending: true }
  }
  orders.value = orders.value.map(order => order.id === updated.id ? updated : order)
  if (detailOrder.value?.id === updated.id) detailOrder.value = updated
}

function markCancellationPending(orderId: number) {
  const next = new Set(cancellationPendingOrderIds.value)
  next.add(orderId)
  cancellationPendingOrderIds.value = next
  const current = orders.value.find(order => order.id === orderId)
  if (current) updateOrder({ ...current, cancellation_pending: true })
  setConfirmationPending(orderId, false)
}

function clearCancellationPending(orderId: number) {
  const next = new Set(cancellationPendingOrderIds.value)
  next.delete(orderId)
  cancellationPendingOrderIds.value = next
}

function settleLocallyCancelledOrder(orderId: number) {
  clearCancellationPending(orderId)
  setConfirmationPending(orderId, false)
  const locallyCancelled = new Set(locallyCancelledOrderIds.value)
  locallyCancelled.add(orderId)
  locallyCancelledOrderIds.value = locallyCancelled
  if (typeof window !== 'undefined') clearQueuedPaymentCancellation(window.localStorage, orderId)
  cancellationRequestRetryAt.delete(orderId)
  const current = orders.value.find(order => order.id === orderId)
  if (current) updateOrder({ ...current, status: 'CANCELLED', cancellation_pending: false })
  else void fetchOrders({ silent: true })
}

function settleAlreadyPaidOrder(orderId: number) {
  clearCancellationPending(orderId)
  setConfirmationPending(orderId, true)
  const locallyCancelled = new Set(locallyCancelledOrderIds.value)
  locallyCancelled.delete(orderId)
  locallyCancelledOrderIds.value = locallyCancelled
  if (typeof window !== 'undefined') clearQueuedPaymentCancellation(window.localStorage, orderId)
  cancellationRequestRetryAt.delete(orderId)
  void fetchOrders({ silent: true })
}

function handleCancel(order: PaymentOrder) {
  if (cancellingOrderId.value || !canRetryCancellation(order)) return
  cancelError.value = ''
  cancelTarget.value = order
}

function closeCancelDialog() {
  if (!cancellingOrderId.value) {
    cancelTarget.value = null
    cancelError.value = ''
  }
}

async function confirmCancel() {
  const target = cancelTarget.value
  if (!target || cancellingOrderId.value || !canRetryCancellation(target)) return
  cancellingOrderId.value = target.id
  cancelError.value = ''
  if (typeof window !== 'undefined') {
    queuePaymentCancellation(window.localStorage, target.id)
    cancellationRequestRetryAt.delete(target.id)
  }
  try {
    const response = await paymentAPI.cancelOrder(target.id)
    const message = response.data?.message
    if (message === 'cancelled') {
      settleLocallyCancelledOrder(target.id)
      if (cancelTarget.value?.id === target.id) cancelTarget.value = null
      return
    }
    if (message === 'already_paid') {
      settleAlreadyPaidOrder(target.id)
      if (cancelTarget.value?.id === target.id) cancelTarget.value = null
      return
    }
    throw { reason: 'CANCEL_RESPONSE_INVALID' }
  } catch (err: unknown) {
    // A lost response can still become a server-side cancellation. Keep the
    // durable intent and fence resume until a cancel retry resolves it.
    markCancellationPending(target.id)
    cancellationRequestRetryAt.set(target.id, Date.now() + CANCELLATION_REQUEST_RETRY_INTERVAL_MS)
    cancelError.value = extractMappedI18nErrorMessage(
      err,
      t,
      'payment.errors',
      t('payment.orderOps.cancelFailedRetry'),
    )
  } finally {
    if (cancellingOrderId.value === target.id) cancellingOrderId.value = null
  }
}

async function continuePayment(order: PaymentOrder) {
  if (!canContinuePayment(order) || resumingOrderId.value) return
  resumingOrderId.value = order.id
  try {
    const response = await paymentAPI.resumeOrder(order.id)
    const decision = decidePaymentLaunch(response.data, {
      visibleMethod: response.data.payment_type || order.payment_type,
      orderType: order.order_type,
      isMobile: isMobileDevice(),
      now: Date.now(),
    })
    if (decision.kind === 'unhandled' || !decision.paymentState.orderId) {
      throw new Error('invalid resumed payment order')
    }
    resumedWechatJsapi.value = decision.kind === 'wechat_jsapi' ? decision.jsapi : undefined
    resumedPayment.value = decision.paymentState
  } catch (err: unknown) {
    const code = extractApiErrorCode(err)
    if (code === 'PAYMENT_CANCELLATION_PENDING') {
      markCancellationPending(order.id)
      refreshPaymentLifecycle()
      void fetchOrders()
    } else if (code === 'PAYMENT_CONFIRMATION_PENDING') {
      setConfirmationPending(order.id, true)
      refreshPaymentLifecycle()
      void fetchOrders()
    } else {
      appStore.showError(extractI18nErrorMessage(err, t, 'payment.errors', t('common.error')))
    }
  } finally {
    if (resumingOrderId.value === order.id) resumingOrderId.value = null
  }
}

const resumeDialogTitle = computed(() => {
  if (resumedPayment.value?.paymentType === 'alipay') return t('payment.methods.alipay')
  if (resumedPayment.value?.paymentType === 'wxpay') return t('payment.methods.wxpay')
  return t('payment.checkoutTitle')
})

function closeResumedPayment() {
  resumedPayment.value = null
  resumedWechatJsapi.value = undefined
  void fetchOrders()
}

function onResumedPaymentSettled(outcome: 'success' | 'cancelled' | 'expired') {
  const orderId = resumedPayment.value?.orderId
  if (outcome === 'cancelled' && orderId) {
    // The payment panel emits this only after the local cancellation commit.
    settleLocallyCancelledOrder(orderId)
    return
  }
  void fetchOrders()
}

function onResumedPaymentSuccess(paid?: Pick<PaymentOrder, 'id' | 'order_type'>) {
  if (paid?.order_type !== 'manual_shop' || paid.id !== resumedPayment.value?.orderId) return
  closeResumedPayment()
  void router.push(`/shop/orders/${paid.id}`)
}

const ORDER_STATUS_POLL_INTERVAL_MS = 3000
const CANCELLATION_REQUEST_RETRY_INTERVAL_MS = 15000
type PaymentSyncState = { inFlight: boolean; nextAttemptAt: number }
const paymentSyncStates = new Map<number, PaymentSyncState>()
let paymentLifecycleTimer: ReturnType<typeof setInterval> | null = null

function shouldSynchronizePaymentOrder(order: PaymentOrder): boolean {
  return order.status === 'PENDING'
    && (isCancellationPending(order) || isConfirmationPending(order) || isPaymentDeadlineReached(order))
}

function flushQueuedPaymentCancellations() {
  if (typeof window === 'undefined') return
  const now = Date.now()
  for (const orderId of readQueuedPaymentCancellationIds(window.localStorage)) {
    if (cancellationRequestInFlight.has(orderId)) continue
    if ((cancellationRequestRetryAt.get(orderId) || 0) > now) continue
    markCancellationPending(orderId)
    cancellationRequestInFlight.add(orderId)
    cancellationRequestRetryAt.set(orderId, now + CANCELLATION_REQUEST_RETRY_INTERVAL_MS)
    void paymentAPI.cancelOrder(orderId)
      .then((response) => {
        if (response.data?.message === 'cancelled') {
          settleLocallyCancelledOrder(orderId)
          return
        }
        if (response.data?.message === 'already_paid') {
          settleAlreadyPaidOrder(orderId)
        }
      })
      .catch(() => {
        // A transport failure cannot prove that cancellation did not commit.
        // Retain the durable intent and keep this order fenced from resume.
      })
      .finally(() => cancellationRequestInFlight.delete(orderId))
  }
}

async function synchronizePaymentOrder(order: PaymentOrder, state: PaymentSyncState) {
  const deadlineReached = isPaymentDeadlineReached(order)
  try {
    // Cancellation and confirmation projections are local database reads. Only
    // a browser deadline invokes the provider-verification endpoint.
    const response = deadlineReached
      ? await paymentAPI.verifyOrder(order.out_trade_no)
      : await paymentAPI.getOrder(order.id)
    updateOrder(response.data)
    if (deadlineReached) void fetchOrders()
  } catch (err: unknown) {
    const code = extractApiErrorCode(err)
    if (code === 'PAYMENT_CANCELLATION_PENDING') {
      markCancellationPending(order.id)
    } else if (code === 'PAYMENT_CONFIRMATION_PENDING') {
      setConfirmationPending(order.id, true)
    }
  } finally {
    state.inFlight = false
  }
}

function refreshPaymentLifecycle() {
  now.value = Date.now()
  flushQueuedPaymentCancellations()
  const activeOrderIds = new Set<number>()
  orders.value.forEach(order => {
    if (!shouldSynchronizePaymentOrder(order)) return
    activeOrderIds.add(order.id)
    const state = paymentSyncStates.get(order.id) || { inFlight: false, nextAttemptAt: 0 }
    paymentSyncStates.set(order.id, state)
    if (state.inFlight || state.nextAttemptAt > now.value) return
    state.inFlight = true
    state.nextAttemptAt = now.value + ORDER_STATUS_POLL_INTERVAL_MS
    void synchronizePaymentOrder(order, state)
  })
  for (const orderId of paymentSyncStates.keys()) {
    if (!activeOrderIds.has(orderId)) paymentSyncStates.delete(orderId)
  }
}

function openRefundDialog(order: PaymentOrder) { refundTarget.value = order; refundReason.value = '' }

function openRefundFromDetails(order: PaymentOrder) {
  closeDetails()
  openRefundDialog(order)
}

function closeRefundDialog() {
  if (actionLoading.value) return
  refundTarget.value = null
  refundReason.value = ''
}

async function confirmRefund() {
  if (!refundTarget.value || !refundReason.value.trim()) return
  actionLoading.value = true
  try {
    await paymentAPI.requestRefund(refundTarget.value.id, { reason: refundReason.value.trim() })
    appStore.showSuccess(t('common.success'))
    refundTarget.value = null
    refundReason.value = ''
    await fetchOrders()
  } catch (err: unknown) {
    appStore.showError(extractI18nErrorMessage(err, t, 'payment.errors', t('common.error')))
  } finally {
    actionLoading.value = false
  }
}

const selfRefundWindowDays = computed(() => {
  const days = appStore.cachedPublicSettings?.user_refund_window_days
  return typeof days === 'number' && days >= 0 ? days : 7
})

const selfRefundPolicyNotice = computed(() => {
  if (selfRefundWindowDays.value <= 0) {
    return t('payment.orders.selfRefundPolicyUnusedOnly')
  }
  return t('payment.orders.selfRefundPolicyDays', { days: selfRefundWindowDays.value })
})

function canRequestRefund(order: PaymentOrder): boolean {
  if (typeof order.self_refund_eligible === 'boolean') {
    return order.self_refund_eligible
  }
  if (order.status !== 'COMPLETED' || order.refund_amount > 0) return false
  if (order.invoice?.status === 'ISSUED') return false
  if (!order.provider_instance_id) return false
  return refundEligibleProviders.value.has(order.provider_instance_id)
}

function selfRefundUnavailableNote(order: PaymentOrder): string {
  if (order.order_type !== 'balance' || order.status !== 'COMPLETED' || order.refund_amount > 0) {
    return ''
  }
  if (order.self_refund_eligible !== false || !order.self_refund_ineligible_reason) {
    return ''
  }
  const reason = order.self_refund_ineligible_reason
  if (reason === 'REFUND_WINDOW_EXPIRED') {
    return t('payment.orders.selfRefundUnavailable', {
      reason: t('payment.errors.REFUND_WINDOW_EXPIRED', { days: selfRefundWindowDays.value }),
    })
  }
  const known = t(`payment.errors.${reason}`, '')
  if (!known || known === `payment.errors.${reason}`) {
    return ''
  }
  return t('payment.orders.selfRefundUnavailable', { reason: known })
}

function canOpenInvoice(order: PaymentOrder): boolean {
  return Boolean(order.invoice || invoiceOrderEligible(order))
}

function invoiceActionLabel(order: PaymentOrder): string {
  if (!order.invoice) return t('payment.invoice.request')
  if (order.invoice.status === 'REJECTED' && invoiceOrderEligible(order)) return t('payment.invoice.correct')
  if (order.invoice.status === 'ISSUED') return t('payment.invoice.viewDelivery')
  return t('payment.invoice.viewProgress')
}

function invoiceOrderEligible(order: PaymentOrder): boolean {
  return order.invoice_eligible ?? (
    order.status === 'COMPLETED' &&
    !order.needs_manual_review &&
    order.refund_amount === 0 &&
    (order.refund_requested_amount ?? 0) === 0 &&
    order.pay_amount > 0
  )
}

function openInvoiceDialog(order: PaymentOrder) {
  invoiceTarget.value = order
}

function openInvoiceFromDetails(order: PaymentOrder) {
  closeDetails()
  openInvoiceDialog(order)
}

function closeInvoiceDialog() {
  if (!invoiceSubmitting.value) invoiceTarget.value = null
}

async function submitInvoiceRequest(payload: CreateInvoiceRequest) {
  const target = invoiceTarget.value
  if (!target || invoiceSubmitting.value) return
  invoiceSubmitting.value = true
  try {
    const res = await paymentAPI.createInvoiceRequest(target.id, payload)
    if (invoiceTarget.value === target) invoiceTarget.value = { ...target, invoice: res.data }
    appStore.showSuccess(t('payment.invoice.submitted'))
    await fetchOrders()
  } catch (err: unknown) {
    appStore.showError(extractI18nErrorMessage(err, t, 'payment.errors', t('common.error')))
  } finally {
    invoiceSubmitting.value = false
  }
}

async function loadRefundEligibility() {
  try {
    const res = await paymentAPI.getRefundEligibleProviders()
    refundEligibleProviders.value = new Set(res.data.provider_instance_ids || [])
  } catch { /* ignore — default to hiding refund button */ }
}

onMounted(() => {
  flushQueuedPaymentCancellations()
  void fetchOrders()
  void loadRefundEligibility()
  paymentLifecycleTimer = setInterval(refreshPaymentLifecycle, 1000)
})

onUnmounted(() => {
  if (paymentLifecycleTimer) clearInterval(paymentLifecycleTimer)
  paymentLifecycleTimer = null
  paymentSyncStates.clear()
  cancellationRequestInFlight.clear()
  cancellationRequestRetryAt.clear()
  locallyCancelledOrderIds.value = new Set()
})
</script>
<style scoped>
.user-orders summary {
  min-height: 32px;
  align-content: center;
}
</style>
