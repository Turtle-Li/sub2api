<template>
  <div class="space-y-6">
    <!-- Pending Approval Reminders Banner (Managers) -->
    <div
      v-if="isManager && (pendingVoiceRequests ?? 0) > 0"
      data-test="overview-pending-voice-reminder"
      class="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-rose-200/90 bg-gradient-to-r from-rose-50/90 via-amber-50/40 to-white px-4 py-3.5 shadow-sm dark:border-rose-500/30 dark:from-rose-500/15 dark:via-amber-500/10 dark:to-dark-800"
    >
      <div class="flex items-center gap-3">
        <span class="relative flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-rose-500/15 text-rose-600 dark:bg-rose-500/20 dark:text-rose-300">
          <svg class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
            <path stroke-linecap="round" stroke-linejoin="round" d="M14.857 17.082a23.848 23.848 0 005.454-1.31A8.967 8.967 0 0118 9.75v-.7V9A6 6 0 006 9v.75a8.967 8.967 0 01-2.312 6.022c1.733.64 3.56 1.085 5.455 1.31m5.714 0a24.255 24.255 0 01-5.714 0m5.714 0a3 3 0 11-5.714 0" />
          </svg>
          <span class="absolute -right-0.5 -top-0.5 flex h-2.5 w-2.5">
            <span class="absolute inline-flex h-full w-full animate-ping rounded-full bg-rose-400 opacity-75" />
            <span class="relative inline-flex h-2.5 w-2.5 rounded-full bg-rose-500" />
          </span>
        </span>
        <div class="min-w-0">
          <p class="text-sm font-semibold text-gray-900 dark:text-white">
            {{ isEnLocale ? `${pendingVoiceRequests} pending voice asset approval request(s)` : `有 ${pendingVoiceRequests} 条声纹资产配额申请待审批` }}
          </p>
          <p class="mt-0.5 text-xs text-gray-600 dark:text-gray-300">
            {{ isEnLocale ? 'Review member requests in the Voice Assets tab so they can start cloning.' : '请及时前往「声纹资产」审批成员提交的配额申请。' }}
          </p>
        </div>
      </div>
      <button
        type="button"
        data-test="overview-go-voices-approval-btn"
        class="btn btn-primary btn-sm !rounded-xl"
        @click="emit('navigate-voices')"
      >
        {{ isEnLocale ? 'Review Now' : '立即审批' }}
      </button>
    </div>

    <!-- Member scoped notice -->
    <div
      v-if="!isManager"
      class="rounded-xl border border-blue-200 bg-blue-50/70 px-4 py-3 text-sm text-blue-800 dark:border-blue-900/50 dark:bg-blue-950/30 dark:text-blue-200"
    >
      {{ t('team.overview.memberNotice') }}
    </div>

    <!-- Seat Subscription Summary Card (visible when team uses seat_subscription mode) -->
    <div
      v-if="isSeatMode"
      data-test="overview-subscription-card"
      class="rounded-xl border border-indigo-200/80 bg-gradient-to-r from-indigo-50/70 via-white to-white p-5 dark:border-indigo-900/50 dark:from-indigo-950/30 dark:via-dark-800 dark:to-dark-800"
    >
      <div class="flex flex-wrap items-start justify-between gap-4">
        <div class="space-y-1">
          <div class="flex flex-wrap items-center gap-2">
            <span class="inline-flex rounded-full bg-indigo-100 px-2.5 py-0.5 text-xs font-medium text-indigo-700 dark:bg-indigo-900/60 dark:text-indigo-300">
              {{ t('team.subscription.badgeSeatMode') }}
            </span>
            <span v-if="activeCycle" class="text-sm font-semibold text-gray-900 dark:text-white">
              {{ t('team.subscription.activeCycleTitle', { no: activeCycle.cycle_no }) }}
            </span>
            <span v-else class="text-sm font-semibold text-amber-700 dark:text-amber-300">
              {{ t('team.subscription.noActiveCycleTitle') }}
            </span>
          </div>
          <p v-if="activeCycle" class="text-xs text-gray-500 tabular-nums dark:text-gray-400">
            {{ t('team.subscription.expiresAt') }}：{{ formatDateTime(activeCycle.expires_at) }}（{{ t('team.subscription.remainingPrefix') }} {{ formatRemainingCountdown(activeCycle.expires_at, locale) }}）·
            {{ t('team.subscription.expiryNoRolloverHint', { days: activeCycle.cycle_days }) }}
          </p>
        </div>

        <div v-if="isManager && subscriptionWritesEnabled && team.status === 'active'" class="flex flex-wrap gap-2">
          <button
            type="button"
            class="btn btn-primary btn-xs"
            data-test="overview-redeem-btn"
            @click="emit('navigate-billing', 'redeem')"
          >
            {{ t('team.subscription.redeemBtn') }}
          </button>
        </div>
      </div>

      <!-- Manager overview metrics -->
      <div v-if="isManager && activeCycle" class="mt-4 grid gap-3 sm:grid-cols-3">
        <div class="rounded-lg border border-gray-100 bg-white/90 p-3 dark:border-dark-700 dark:bg-dark-800/80">
          <p class="text-[11px] text-gray-500 dark:text-gray-400">{{ t('team.subscription.seatsProgress') }}</p>
          <p class="mt-1 text-base font-semibold tabular-nums text-gray-900 dark:text-white">
            {{ activeCycle.assigned_seat_count ?? 0 }} / {{ activeCycle.seat_count ?? 0 }}
          </p>
        </div>
        <div class="rounded-lg border border-gray-100 bg-white/90 p-3 dark:border-dark-700 dark:bg-dark-800/80">
          <p class="text-[11px] text-gray-500 dark:text-gray-400">{{ t('team.subscription.perSeatQuota') }}</p>
          <p class="mt-1 text-base font-semibold tabular-nums text-gray-900 dark:text-white">
            {{ formatDecimalCredit(activeCycle.default_seat_quota, subCurrency) }}
          </p>
        </div>
        <div class="rounded-lg border border-gray-100 bg-white/90 p-3 dark:border-dark-700 dark:bg-dark-800/80">
          <p class="text-[11px] text-gray-500 dark:text-gray-400">{{ t('team.subscription.overagePoolTitle') }}</p>
          <p class="mt-1 text-base font-semibold tabular-nums text-gray-900 dark:text-white">
            {{ formatDecimalCredit(activeCycle.pool?.remaining ?? '0', subCurrency) }}
            <span class="text-xs font-normal text-gray-400">
              / {{ formatDecimalCredit(activeCycle.pool?.quota ?? '0', subCurrency) }}
            </span>
          </p>
        </div>
      </div>

      <!-- Member personal seat progress -->
      <div v-if="mySeat" class="mt-4 rounded-lg border border-indigo-100 bg-white/90 p-3.5 dark:border-indigo-900/40 dark:bg-dark-800/80">
        <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
          <span class="font-semibold text-gray-900 dark:text-white">
            {{ t('team.subscription.mySeatTitle', { no: mySeat.seat_no }) }}
          </span>
          <span class="tabular-nums text-gray-600 dark:text-gray-300">
            {{ t('team.subscription.seatRemaining') }}
            <strong class="text-gray-900 dark:text-white">{{ formatDecimalCredit(mySeat.remaining_amount, subCurrency) }}</strong>
            / {{ formatDecimalCredit(mySeat.quota_limit, subCurrency) }}
          </span>
        </div>
        <div class="mt-2 flex h-2 w-full overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700">
          <div
            class="h-full bg-indigo-500 transition-all"
            :style="{ width: `${computeQuotaProgress(mySeat.used_amount, mySeat.reserved_amount, mySeat.quota_limit).usedPct}%` }"
          />
          <div
            v-if="Number(mySeat.reserved_amount) > 0"
            class="h-full bg-amber-400 transition-all"
            :style="{ width: `${computeQuotaProgress(mySeat.used_amount, mySeat.reserved_amount, mySeat.quota_limit).reservedPct}%` }"
          />
        </div>
        <div class="mt-1.5 flex flex-wrap items-center justify-between gap-2 text-[11px] text-gray-500 tabular-nums dark:text-gray-400">
          <span>
            {{ t('team.subscription.seatUsed') }} {{ formatDecimalCredit(mySeat.used_amount, subCurrency) }}
            <template v-if="Number(mySeat.reserved_amount) > 0">
              · {{ t('team.subscription.seatReserved') }} {{ formatDecimalCredit(mySeat.reserved_amount, subCurrency) }}
            </template>
          </span>
          <span>{{ t('team.subscription.expiresAt') }}：{{ formatDateTime(mySeat.expires_at) }}</span>
        </div>
      </div>
      <div
        v-else-if="!isManager && activeCycle"
        class="mt-3 rounded-lg border border-amber-200 bg-amber-50/80 px-3 py-2 text-xs text-amber-800 dark:border-amber-900/50 dark:bg-amber-950/30 dark:text-amber-200"
      >
        {{ t('team.subscription.mySeatUnassigned') }}
      </div>
    </div>

    <!-- Top KPI cards -->
    <div class="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
      <div
        v-if="isManager"
        class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800"
      >
        <div class="flex items-start justify-between gap-2">
          <div>
            <p class="text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('team.overview.walletBalance') }}</p>
            <p class="mt-2 text-2xl font-semibold tracking-tight text-gray-900 tabular-nums dark:text-white">
              {{ formatCredit(wallet?.balance) }}
            </p>
          </div>
          <span
            class="inline-flex rounded-full px-2.5 py-0.5 text-xs font-medium"
            :class="team.status === 'active'
              ? 'bg-emerald-50 text-emerald-700 ring-1 ring-emerald-500/20 dark:bg-emerald-950/40 dark:text-emerald-300'
              : 'bg-amber-50 text-amber-700 ring-1 ring-amber-500/20 dark:bg-amber-950/40 dark:text-amber-300'"
          >
            {{ t(`team.status.${team.status}`) }}
          </span>
        </div>
        <div class="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-xs text-gray-500 tabular-nums dark:text-gray-400">
          <span>{{ t('team.overview.frozenBalance') }}: {{ formatCredit(wallet?.frozen_balance) }}</span>
          <span>{{ t('team.overview.refundablePaid') }}: {{ formatCredit(wallet?.wallet_available_paid) }}</span>
        </div>
        <div v-if="writesEnabled && team.status === 'active'" class="mt-4 flex flex-wrap gap-2">
          <button type="button" class="btn btn-primary btn-xs !rounded-lg" @click="emit('navigate-billing', 'recharge')">
            {{ t('team.overview.quickRecharge') }}
          </button>
          <button
            v-if="isOwner"
            type="button"
            class="btn btn-secondary btn-xs !rounded-lg"
            @click="emit('navigate-billing', 'transfer')"
          >
            {{ t('team.overview.quickTransfer') }}
          </button>
        </div>
      </div>

      <div class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800">
        <p class="text-xs font-medium text-gray-500 dark:text-gray-400">
          {{ t('team.overview.periodSpend', { days: trendDays }) }}
        </p>
        <p class="mt-2 text-2xl font-semibold tracking-tight text-gray-900 tabular-nums dark:text-white">
          {{ formatCredit(overview?.debited_amount) }}
        </p>
        <p class="mt-3 text-xs text-gray-500 tabular-nums dark:text-gray-400">
          Token: {{ formatTokens((overview?.input_tokens ?? 0) + (overview?.output_tokens ?? 0)) }}
        </p>
      </div>

      <div class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800">
        <p class="text-xs font-medium text-gray-500 dark:text-gray-400">
          {{ t('team.overview.periodRequests', { days: trendDays }) }}
        </p>
        <p class="mt-2 text-2xl font-semibold tracking-tight text-gray-900 tabular-nums dark:text-white">
          {{ (overview?.request_count ?? 0).toLocaleString() }}
        </p>
        <p class="mt-3 text-xs text-gray-500 tabular-nums dark:text-gray-400">
          Cache Read: {{ formatTokens(overview?.cache_read_tokens) }}
        </p>
      </div>

      <div class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800">
        <p class="text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('team.overview.cacheHitRate') }}</p>
        <p class="mt-2 text-2xl font-semibold tracking-tight text-gray-900 tabular-nums dark:text-white">
          {{ formatCacheHitRate(overview?.cache_hit_rate) }}
        </p>
        <div v-if="isManager" class="mt-3 text-xs text-gray-500 dark:text-gray-400">
          {{ t('team.overview.billingTimezone') }}: {{ team.billing_timezone || 'Asia/Shanghai' }}
        </div>
      </div>
    </div>

    <!-- Team / Self Budget Watermarks & Quick Policy Meta -->
    <div class="grid gap-4 lg:grid-cols-3">
      <div class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm lg:col-span-2 dark:border-dark-700 dark:bg-dark-800">
        <div class="mb-4 flex items-center justify-between">
          <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('team.overview.budgetTitle') }}</h3>
          <div class="inline-flex rounded-lg border border-gray-200 p-0.5 text-xs dark:border-dark-600">
            <button
              type="button"
              class="rounded-md px-2.5 py-1 transition"
              :class="trendDays === 7 ? 'bg-gray-900 text-white dark:bg-white dark:text-gray-900' : 'text-gray-600 dark:text-gray-300'"
              @click="changeDays(7)"
            >
              7D
            </button>
            <button
              type="button"
              class="rounded-md px-2.5 py-1 transition"
              :class="trendDays === 30 ? 'bg-gray-900 text-white dark:bg-white dark:text-gray-900' : 'text-gray-600 dark:text-gray-300'"
              @click="changeDays(30)"
            >
              30D
            </button>
          </div>
        </div>

        <div class="grid gap-4 sm:grid-cols-2">
          <BudgetProgressBar
            :label="t('team.common.daily')"
            :spent="isManager ? team.daily_spent : selfMember?.daily_spent"
            :cap="isManager ? team.daily_budget_cap : selfMember?.daily_budget_cap"
            :alert-threshold-pct="isManager ? team.alert_threshold_pct : selfMember?.alert_threshold_pct"
          />
          <BudgetProgressBar
            :label="t('team.common.monthly')"
            :spent="isManager ? team.monthly_spent : selfMember?.monthly_spent"
            :cap="isManager ? team.monthly_budget_cap : selfMember?.monthly_budget_cap"
            :alert-threshold-pct="isManager ? team.alert_threshold_pct : selfMember?.alert_threshold_pct"
          />
        </div>

        <!-- Lightweight Trend Bar Chart -->
        <div class="mt-6">
          <div class="mb-2 flex items-center justify-between text-xs text-gray-500 dark:text-gray-400">
            <span>{{ t('team.overview.trendTitle') }}</span>
            <span v-if="loadingTrend">{{ t('common.loading') }}</span>
          </div>
          <div
            v-if="trend.length === 0"
            class="flex h-28 items-center justify-center rounded-lg bg-gray-50 text-xs text-gray-400 dark:bg-dark-900/60"
          >
            {{ t('team.common.noData') }}
          </div>
          <div v-else class="flex h-32 items-end gap-1.5 rounded-lg bg-gray-50 px-3 pb-2 pt-4 dark:bg-dark-900/60">
            <div
              v-for="point in trend"
              :key="point.key"
              class="group relative flex flex-1 flex-col items-center justify-end h-full"
              :title="`${point.key} | ${formatCredit(point.debited_amount)} | Cache ${formatCacheHitRate(point.cache_hit_rate)}`"
            >
              <div
                class="w-full max-w-[24px] rounded-t bg-primary-500/85 transition group-hover:bg-primary-600"
                :style="{ height: `${Math.max(6, (point.debited_amount / maxTrendDebit) * 100)}%` }"
              />
              <span class="mt-1 hidden text-[10px] text-gray-400 sm:block">
                {{ point.key.slice(5) }}
              </span>
            </div>
          </div>
        </div>
      </div>

      <!-- Governance Meta -->
      <div class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800">
        <div class="flex items-start justify-between gap-2">
          <div class="min-w-0">
            <h3 class="truncate text-sm font-semibold text-gray-900 dark:text-white">{{ team.name }}</h3>
            <p v-if="team.description || team.slug" class="mt-1 truncate text-xs text-gray-500 dark:text-gray-400">{{ team.description || team.slug }}</p>
          </div>
          <span class="shrink-0 rounded-full bg-violet-50 px-2 py-0.5 text-[11px] font-medium text-violet-700 dark:bg-violet-500/15 dark:text-violet-300">
            {{ t(`team.roles.${team.role}`) }}
          </span>
        </div>
        <dl class="mt-4 space-y-3 border-t border-gray-100 pt-4 text-xs dark:border-dark-700">
          <div v-if="isManager" class="flex items-center justify-between gap-2">
            <dt class="text-gray-500 dark:text-gray-400">{{ isEnLocale ? 'Team Concurrency Pool / RPM' : '团队并发总池 / RPM' }}</dt>
            <dd class="font-semibold tabular-nums text-gray-900 dark:text-white">
              {{ (team.effective_concurrency ?? team.concurrency) || t('team.common.unlimited') }} / {{ team.rpm_limit || t('team.common.unlimited') }}
            </dd>
          </div>
          <div v-if="isManager" class="flex items-center justify-between gap-2">
            <dt class="text-gray-500 dark:text-gray-400">{{ t('team.overview.allowedGroups') }}</dt>
            <dd class="font-medium tabular-nums text-gray-900 dark:text-white">
              {{ availableGroups.length > 0 ? `${availableGroups.length}` : t('team.overview.publicGroupsDefault') }}
            </dd>
          </div>
          <div v-if="!isManager && selfMember" class="flex items-center justify-between gap-2">
            <dt class="text-gray-500 dark:text-gray-400">{{ isEnLocale ? 'My Team Effective Concurrency' : '我的团队生效并发' }}</dt>
            <dd class="font-semibold tabular-nums text-gray-900 dark:text-white">
              {{ selfMemberEffectiveConcurrency || t('team.common.unlimited') }}
              <span v-if="selfMember.rpm_limit" class="font-normal text-gray-400"> / RPM {{ selfMember.rpm_limit }}</span>
            </dd>
          </div>
          <div v-if="!isManager && selfMember" class="flex items-center justify-between gap-2 text-[11px] text-gray-500 dark:text-gray-400">
            <dt>{{ isEnLocale ? 'Allocation vs Personal' : '团队配额 / 个人并发' }}</dt>
            <dd class="tabular-nums">
              {{ selfMember.concurrency_limit > 0 ? selfMember.concurrency_limit : (isEnLocale ? 'Pool' : '共享池') }}
              · {{ isEnLocale ? 'Personal' : '个人' }} {{ selfMember.personal_effective_concurrency || '—' }}
            </dd>
          </div>
        </dl>
        <p class="mt-3 rounded-xl bg-gray-50/90 px-3 py-2 text-[11px] leading-4 text-gray-500 dark:bg-dark-900/60 dark:text-gray-400">
          {{
            isEnLocale
              ? 'Team traffic uses max(member allocation, personal concurrency) capped by the team pool. Personal wallet requests never use team concurrency.'
              : '团队请求按「成员配额与个人并发取较高值」生效并受团队总池约束；走个人钱包时仅按个人并发计算。'
          }}
        </p>
        <div class="mt-4 space-y-2 border-t border-gray-100 pt-4 dark:border-dark-700">
          <button
            v-if="isManager && writesEnabled && team.status === 'active'"
            type="button"
            class="btn btn-primary btn-sm w-full !rounded-xl"
            data-test="overview-quick-invite-btn"
            @click="emit('navigate-invite')"
          >
            {{ t('team.overview.quickInvite') }}
          </button>
          <router-link
            to="/keys"
            class="btn btn-secondary btn-sm flex w-full items-center justify-center gap-1.5 !rounded-xl"
          >
            <span>{{ isEnLocale ? 'Manage Unified API Keys' : '前往统一管理我的 API 密钥' }}</span>
            <span aria-hidden="true">→</span>
          </router-link>
        </div>
      </div>
    </div>

    <!-- Personal CLI Team Billing & Fallback Preference Card (Visible to all team members) -->
    <div
      data-test="team-cli-billing-preferences"
      class="rounded-xl border border-emerald-200/80 bg-gradient-to-r from-emerald-50/60 via-white to-white p-5 dark:border-emerald-500/25 dark:from-emerald-950/25 dark:via-dark-800 dark:to-dark-800"
    >
      <div class="flex flex-wrap items-center justify-between gap-4">
        <div class="min-w-0 flex-1 space-y-1">
          <div class="flex flex-wrap items-center gap-2">
            <span class="inline-flex rounded-full bg-emerald-100 px-2.5 py-0.5 text-[11px] font-semibold text-emerald-700 dark:bg-emerald-500/20 dark:text-emerald-300">
              {{ isEnLocale ? 'CLI Billing Priority' : 'CLI 优先扣团队' }}
            </span>
            <h3 class="text-sm font-semibold text-gray-900 dark:text-white">
              {{ isEnLocale ? 'CLI Team Billing & Personal Fallback' : 'CLI 团队扣费与个人余额回退' }}
            </h3>
          </div>
          <p class="text-xs leading-relaxed text-gray-600 dark:text-gray-300">
            {{
              isEnLocale
                ? 'Your CLI calls automatically charge this team balance first. By default, requests fail with an error when team balance or budget is insufficient instead of silently charging your personal wallet.'
                : '加入团队后，你的 CLI 调用默认自动优先从本团队余额扣费。默认关闭自动回退，团队余额或预算不足时会直接提示错误，不会在未告知情况下扣个人钱包。'
            }}
          </p>
          <p v-if="cliPrefMessage" class="text-xs font-medium" :class="cliPrefError ? 'text-rose-600 dark:text-rose-400' : 'text-emerald-600 dark:text-emerald-400'">
            {{ cliPrefMessage }}
          </p>
        </div>

        <div class="flex shrink-0 flex-wrap items-center gap-3">
          <label class="inline-flex cursor-pointer items-center gap-2.5 select-none">
            <span class="text-xs font-medium text-gray-700 dark:text-gray-200">
              {{ isEnLocale ? 'Fallback to personal wallet' : '团队余额不足时自动扣个人钱包' }}
            </span>
            <button
              type="button"
              role="switch"
              :aria-checked="cliPersonalFallback"
              :disabled="cliPrefLoading || cliPrefLoadFailed || cliPrefSaving || team.status !== 'active'"
              data-test="team-cli-personal-fallback-toggle"
              class="relative inline-flex h-6 w-11 shrink-0 items-center rounded-full transition-colors focus:outline-none focus:ring-2 focus:ring-emerald-500/50 disabled:cursor-not-allowed disabled:opacity-50"
              :class="cliPersonalFallback ? 'bg-emerald-500' : 'bg-gray-300 dark:bg-dark-600'"
              @click="toggleCliPersonalFallback"
            >
              <span
                class="inline-block h-4 w-4 transform rounded-full bg-white shadow transition-transform"
                :class="cliPersonalFallback ? 'translate-x-6' : 'translate-x-1'"
              />
            </button>
          </label>

          <router-link
            to="/settings/cli"
            class="rounded-lg border border-gray-200 px-3 py-1.5 text-xs font-medium text-gray-700 transition-colors hover:bg-gray-100 dark:border-dark-600 dark:text-gray-200 dark:hover:bg-dark-700"
          >
            {{ isEnLocale ? 'CLI Setup' : '前往 CLI 配置' }}
          </router-link>
        </div>
      </div>
    </div>

    <!-- Top Members & Top Projects -->
    <div v-if="isManager" class="grid gap-4 lg:grid-cols-2">
      <div class="rounded-xl border border-gray-200 bg-white p-5 dark:border-dark-700 dark:bg-dark-800">
        <h3 class="mb-3 text-sm font-semibold text-gray-900 dark:text-white">{{ t('team.overview.topMembers') }}</h3>
        <div v-if="topMembers.length === 0" class="py-6 text-center text-xs text-gray-400">
          {{ t('team.common.noData') }}
        </div>
        <div v-else class="divide-y divide-gray-100 dark:divide-dark-700">
          <div
            v-for="row in topMembers.slice(0, 5)"
            :key="String(row.key ?? 'none')"
            class="flex items-center justify-between py-2.5 text-sm"
          >
            <div class="min-w-0 pr-3">
              <p class="truncate font-medium text-gray-900 dark:text-white">{{ memberLabel(row.key) }}</p>
              <p class="text-xs text-gray-500 tabular-nums dark:text-gray-400">
                {{ row.request_count }} req · Cache {{ formatCacheHitRate(row.cache_hit_rate) }}
              </p>
            </div>
            <span class="font-semibold tabular-nums text-gray-900 dark:text-white">
              {{ formatCredit(row.debited_amount) }}
            </span>
          </div>
        </div>
      </div>

      <div class="rounded-xl border border-gray-200 bg-white p-5 dark:border-dark-700 dark:bg-dark-800">
        <h3 class="mb-3 text-sm font-semibold text-gray-900 dark:text-white">{{ t('team.overview.topProjects') }}</h3>
        <div v-if="topProjects.length === 0" class="py-6 text-center text-xs text-gray-400">
          {{ t('team.common.noData') }}
        </div>
        <div v-else class="divide-y divide-gray-100 dark:divide-dark-700">
          <div
            v-for="row in topProjects.slice(0, 5)"
            :key="String(row.key ?? 'none')"
            class="flex items-center justify-between py-2.5 text-sm"
          >
            <div class="min-w-0 pr-3">
              <p class="truncate font-medium text-gray-900 dark:text-white">
                {{ row.key || t('team.reports.unattributed') }}
              </p>
              <p class="text-xs text-gray-500 tabular-nums dark:text-gray-400">
                {{ row.request_count }} req · Cache {{ formatCacheHitRate(row.cache_hit_rate) }}
              </p>
            </div>
            <span class="font-semibold tabular-nums text-gray-900 dark:text-white">
              {{ formatCredit(row.debited_amount) }}
            </span>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { teamAPI } from '@/api/team'
import type {
  Team,
  TeamAvailableGroup,
  TeamMember,
  TeamReportBreakdownItem,
  TeamReportMetrics,
  TeamReportTrendItem,
  TeamSubscriptionView,
  TeamWallet,
} from '@/types/team'
import BudgetProgressBar from './BudgetProgressBar.vue'
import {
  buildReportRange,
  computeQuotaProgress,
  formatCacheHitRate,
  formatCredit,
  formatDateTime,
  formatDecimalCredit,
  formatRemainingCountdown,
  formatTokens,
  isTeamManagerRole,
  isTeamOwnerRole,
} from '../utils'

const props = defineProps<{
  team: Team
  wallet: TeamWallet | null
  members: TeamMember[]
  currentUserId?: number
  pendingVoiceRequests?: number
  availableGroups: TeamAvailableGroup[]
  subscription?: TeamSubscriptionView | null
  writesEnabled: boolean
  subscriptionWritesEnabled?: boolean
}>()

const emit = defineEmits<{
  (event: 'navigate-billing', action: 'recharge' | 'transfer' | 'redeem'): void
  (event: 'navigate-invite'): void
  (event: 'navigate-voices'): void
}>()

const { t, locale } = useI18n()
const isEnLocale = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))

const cliPersonalFallback = ref(false)
const cliPrefSaving = ref(false)
const cliPrefMessage = ref('')
const cliPrefError = ref(false)

const trendDays = ref<7 | 30>(7)
const loadingTrend = ref(false)
const overview = ref<TeamReportMetrics | null>(null)
const trend = ref<TeamReportTrendItem[]>([])
const topMembers = ref<TeamReportBreakdownItem[]>([])
const topProjects = ref<TeamReportBreakdownItem[]>([])

const isManager = computed(() => isTeamManagerRole(props.team.role))
const isOwner = computed(() => isTeamOwnerRole(props.team.role))
const selfMember = computed(() => {
  if (props.currentUserId) {
    const exact = props.members.find((m) => m.user_id === props.currentUserId)
    if (exact) return exact
  }
  return props.members.find((m) => !m.details_redacted) || props.members[0] || null
})
const selfMemberEffectiveConcurrency = computed(() => {
  const m = selfMember.value
  if (!m) return 0
  if (typeof m.effective_team_concurrency === 'number') return m.effective_team_concurrency
  if (m.concurrency_limit <= 0) return 0
  return Math.max(m.concurrency_limit, m.personal_effective_concurrency || 0)
})
const isSeatMode = computed(
  () => (props.subscription?.billing_mode || props.team.billing_mode) === 'seat_subscription'
)
const activeCycle = computed(() => props.subscription?.active_cycle || null)
const mySeat = computed(() => props.subscription?.my_seat || selfMember.value?.seat || null)
const subCurrency = computed(
  () => props.subscription?.currency || props.team.subscription_summary?.currency || 'USD'
)

const memberMap = computed(() => {
  const m = new Map<string, TeamMember>()
  for (const item of props.members) {
    m.set(String(item.user_id), item)
  }
  return m
})

const maxTrendDebit = computed(() => {
  const max = trend.value.reduce((acc, item) => Math.max(acc, item.debited_amount || 0), 0)
  return max > 0 ? max : 1
})

function memberLabel(rawKey: string | null): string {
  if (!rawKey) return t('team.reports.unattributed')
  const member = memberMap.value.get(rawKey)
  if (!member) return `#${rawKey}`
  return member.username ? `${member.username} (${member.email})` : member.email || `#${rawKey}`
}

async function loadAnalytics() {
  loadingTrend.value = true
  try {
    const range = buildReportRange(trendDays.value === 7 ? '7d' : '30d')
    const [ov, tr] = await Promise.all([
      teamAPI.getReportOverview(props.team.id, range),
      teamAPI.getReportTrend(props.team.id, range),
    ])
    overview.value = ov
    trend.value = tr
    if (isManager.value) {
      const [mList, pList] = await Promise.all([
        teamAPI.getReportBreakdown(props.team.id, { ...range, dimension: 'member' }),
        teamAPI.getReportBreakdown(props.team.id, { ...range, dimension: 'project' }),
      ])
      topMembers.value = mList
      topProjects.value = pList
    } else {
      topMembers.value = []
      topProjects.value = []
    }
  } catch {
    // Non-fatal overview fetch error; keep prior values cleared cleanly
    overview.value = null
    trend.value = []
  } finally {
    loadingTrend.value = false
  }
}

function changeDays(days: 7 | 30) {
  if (trendDays.value === days) return
  trendDays.value = days
  void loadAnalytics()
}

const cliPrefLoading = ref(false)
const cliPrefLoadFailed = ref(false)
let cliPrefGen = 0

async function loadCliPreferences() {
  if (typeof teamAPI.getMyPreferences !== 'function') return
  const teamId = props.team.id
  const gen = ++cliPrefGen
  cliPrefLoading.value = true
  cliPrefLoadFailed.value = false
  cliPrefMessage.value = ''
  cliPrefError.value = false
  try {
    const prefs = await teamAPI.getMyPreferences(teamId)
    if (gen !== cliPrefGen || props.team.id !== teamId) return
    cliPersonalFallback.value = Boolean(prefs?.cli_personal_fallback)
  } catch {
    if (gen !== cliPrefGen || props.team.id !== teamId) return
    cliPrefLoadFailed.value = true
    cliPrefError.value = true
    cliPrefMessage.value = isEnLocale.value
      ? 'Unable to load CLI fallback preference. Please refresh.'
      : '无法加载 CLI 偏好设置，请刷新重试。'
  } finally {
    if (gen === cliPrefGen) {
      cliPrefLoading.value = false
    }
  }
}

async function toggleCliPersonalFallback() {
  if (cliPrefLoading.value || cliPrefLoadFailed.value || cliPrefSaving.value || typeof teamAPI.updateMyPreferences !== 'function') return
  const teamId = props.team.id
  const gen = ++cliPrefGen
  const nextVal = !cliPersonalFallback.value
  cliPrefSaving.value = true
  cliPrefMessage.value = ''
  cliPrefError.value = false
  try {
    const res = await teamAPI.updateMyPreferences(teamId, { cli_personal_fallback: nextVal })
    if (gen !== cliPrefGen || props.team.id !== teamId) return
    cliPersonalFallback.value = Boolean(res?.cli_personal_fallback)
    cliPrefMessage.value = cliPersonalFallback.value
      ? (isEnLocale.value
          ? 'Saved: CLI will fall back to your personal wallet when team funds are insufficient.'
          : '已开启：团队余额或预算不足时，CLI 将自动改用个人钱包扣费。')
      : (isEnLocale.value
          ? 'Saved: CLI will block instead of charging your personal wallet when team funds run low.'
          : '已关闭：团队余额或预算不足时直接提示错误，不会自动扣个人钱包。')
  } catch {
    if (gen !== cliPrefGen || props.team.id !== teamId) return
    cliPrefError.value = true
    cliPrefMessage.value = isEnLocale.value ? 'Failed to update preference. Please retry.' : '保存偏好失败，请稍后重试。'
  } finally {
    if (gen === cliPrefGen) {
      cliPrefSaving.value = false
    }
  }
}

watch(
  () => [props.team.id, props.team.role],
  () => {
    void loadAnalytics()
    void loadCliPreferences()
  },
  { immediate: true }
)
</script>
