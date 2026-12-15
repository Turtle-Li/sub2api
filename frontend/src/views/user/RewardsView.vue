<template>
  <AppLayout>
    <div class="mx-auto max-w-6xl space-y-6 pb-10">
      <!-- Editorial Header & Action Toolbar -->
      <header class="flex flex-col justify-between gap-4 border-b border-gray-200/80 pb-5 dark:border-white/[0.08] lg:flex-row lg:items-end">
        <div class="space-y-2.5">
          <h1 class="text-2xl font-semibold tracking-tight text-gray-900 dark:text-white sm:text-3xl">
            {{ t('rewards.center.title') }}
          </h1>
          <div v-if="overview?.enabled" class="flex flex-wrap items-center gap-2">
            <span class="inline-flex items-center gap-1.5 rounded-full border border-gray-200/90 bg-white px-3 py-1 text-xs font-medium text-gray-700 dark:border-white/[0.1] dark:bg-white/[0.04] dark:text-slate-200">
              <MembershipBadge :level="badgeLevel" class="h-4 w-4 shrink-0" />
              <span>{{ overview.membership.display_name }}</span>
              <span class="font-mono font-semibold text-violet-600 dark:text-violet-300">
                {{ overview.membership.multiplier_percent }}%
              </span>
            </span>
            <span
              v-if="overview.membership.monthly_makeup_limit > 0"
              class="rounded-full border border-gray-200/80 bg-gray-100/80 px-3 py-1 text-xs text-gray-600 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-slate-300"
            >
              {{ t('rewards.center.makeupProtection', { left: Math.max(0, overview.membership.monthly_makeup_limit - overview.membership.monthly_makeup_used), limit: overview.membership.monthly_makeup_limit }) }}
            </span>
            <span class="hidden rounded-full border border-gray-200/80 bg-gray-100/80 px-3 py-1 text-xs text-gray-600 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-slate-300 sm:inline-flex">
              {{ t('rewards.games.farmStatusUnlocked', { count: overview.membership.unlocked_plots }) }}
            </span>
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <CardAlbumBookEntry
            data-test="rewards-open-album-btn"
            @open="openCardAlbum('gallery')"
          />
          <router-link
            to="/games"
            class="inline-flex items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-xs font-medium text-gray-700 transition-colors hover:bg-gray-50 dark:border-white/[0.1] dark:bg-white/[0.04] dark:text-slate-200 dark:hover:bg-white/[0.08]"
          >
            <svg class="h-3.5 w-3.5 text-violet-600 dark:text-violet-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
              <path stroke-linecap="round" stroke-linejoin="round" d="M14.25 6.087c0-.355.186-.676.401-.959.221-.29.349-.634.349-1.003 0-1.036-1.007-1.875-2.25-1.875s-2.25.84-2.25 1.875c0 .369.128.713.349 1.003.215.283.401.604.401.959v0a.64.64 0 01-.657.643 48.39 48.39 0 01-4.163-.3c.186 1.613.293 3.25.315 4.907a.656.656 0 01-.658.663v0c-.355 0-.676-.186-.959-.401a1.647 1.647 0 00-1.003-.349c-1.036 0-1.875 1.007-1.875 2.25s.84 2.25 1.875 2.25c.369 0 .713-.128 1.003-.349.283-.215.604-.401.959-.401v0c.31 0 .555.26.532.57a48.039 48.039 0 01-.642 5.056c1.518.19 3.058.309 4.616.354a.64.64 0 00.657-.643v0c0-.355-.186-.676-.401-.959a1.647 1.647 0 01-.349-1.003c0-1.035 1.008-1.875 2.25-1.875 1.243 0 2.25.84 2.25 1.875 0 .369-.128.713-.349 1.003-.215.283-.4.604-.4.959v0c0 .333.277.599.61.58a48.1 48.1 0 005.427-.63 48.05 48.05 0 00.582-4.717.532.532 0 00-.533-.57v0c-.355 0-.676.186-.959.401-.29.221-.634.349-1.003.349-1.035 0-1.875-1.007-1.875-2.25s.84-2.25 1.875-2.25c.37 0 .713.128 1.003.349.283.215.604.401.96.401v0a.656.656 0 00.658-.663 48.422 48.422 0 00-.37-5.36c-1.886.342-3.81.574-5.766.689a.578.578 0 01-.61-.58v0z" />
            </svg>
            {{ t('rewards.common.goToGames') }}
          </router-link>
          <button
            type="button"
            class="inline-flex items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-3 py-2 text-xs font-medium text-gray-600 transition-colors hover:bg-gray-50 dark:border-white/[0.1] dark:bg-white/[0.04] dark:text-slate-300 dark:hover:bg-white/[0.08]"
            :disabled="loading"
            :title="t('rewards.common.refresh')"
            @click="refreshAll"
          >
            <svg class="h-3.5 w-3.5" :class="loading && 'animate-spin'" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
              <path stroke-linecap="round" stroke-linejoin="round" d="M16.023 9.348h4.992v-.001M2.985 19.644v-4.992m0 0h4.992m-4.993 0l3.181 3.183a8.25 8.25 0 0013.803-3.7M4.031 9.865a8.25 8.25 0 0113.803-3.7l3.181 3.182m0-4.991v4.99" />
            </svg>
            <span class="hidden sm:inline">{{ t('rewards.common.refresh') }}</span>
          </button>
        </div>
      </header>

      <!-- Loading Skeleton (Height-Matched to Real Bento Layout — Zero Layout Jump) -->
      <div v-if="loading && !overview" class="grid items-start gap-5 lg:grid-cols-12">
        <div class="space-y-5 lg:col-span-7">
          <div class="h-[116px] animate-pulse rounded-3xl border border-gray-200 bg-gray-100/70 dark:border-white/[0.07] dark:bg-[#1b202e]/80" />
          <div class="h-[312px] animate-pulse rounded-3xl border border-gray-200 bg-gray-100/70 dark:border-white/[0.07] dark:bg-[#1b202e]/80" />
        </div>
        <div class="flex h-[444px] flex-col items-center justify-between rounded-3xl border border-gray-200 bg-white/80 p-5 lg:col-span-5 dark:border-white/[0.07] dark:bg-[#1b202e]/80">
          <div class="h-5 w-36 animate-pulse self-start rounded-lg bg-gray-200/70 dark:bg-white/[0.06]" />
          <div class="flex h-[286px] w-[286px] items-center justify-center">
            <div class="relative flex h-[264px] w-[264px] items-center justify-center rounded-full border-[10px] border-amber-200/60 bg-amber-50/40 dark:border-amber-700/35 dark:bg-white/[0.03]">
              <div class="h-12 w-12 animate-spin rounded-full border-2 border-amber-300/60 border-t-amber-500 dark:border-amber-700/50 dark:border-t-amber-400" />
            </div>
          </div>
          <div class="h-10 w-full animate-pulse rounded-xl bg-gray-200/70 dark:bg-white/[0.06]" />
        </div>
      </div>

      <!-- Disabled State -->
      <div
        v-else-if="overview && !overview.enabled"
        class="rounded-3xl border border-gray-200 bg-white p-12 text-center dark:border-white/[0.08] dark:bg-[#1b202e]/85"
      >
        <p class="text-base font-medium text-gray-900 dark:text-white">{{ t('rewards.common.disabledTitle') }}</p>
        <p class="mt-1 text-sm text-gray-500 dark:text-slate-400">{{ t('rewards.common.disabledDesc') }}</p>
      </div>

      <template v-else-if="overview">
        <!-- Eligibility Gate Banner -->
        <div
          v-if="!overview.eligibility.eligible"
          class="flex flex-col gap-3 rounded-2xl border border-amber-200 bg-amber-50/80 px-5 py-3.5 sm:flex-row sm:items-center sm:justify-between dark:border-amber-500/25 dark:bg-amber-500/10"
          data-test="rewards-eligibility-banner"
        >
          <div class="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
            <h2 class="text-xs font-semibold text-amber-900 dark:text-amber-200">
              {{ t('rewards.center.eligibilityBlockedTitle') }}
            </h2>
            <p class="text-xs text-amber-800/90 dark:text-amber-300/90">
              {{
                overview.eligibility.match_mode === 'and'
                  ? t('rewards.center.eligibilityBlockedAnd', {
                      minRecharged: overview.eligibility.min_total_recharged,
                      minLevel: overview.eligibility.min_membership_level,
                      currentRecharged: overview.eligibility.current_recharged.toFixed(2),
                    })
                  : t('rewards.center.eligibilityBlockedOr', {
                      minRecharged: overview.eligibility.min_total_recharged,
                      minLevel: overview.eligibility.min_membership_level,
                      currentRecharged: overview.eligibility.current_recharged.toFixed(2),
                    })
              }}
            </p>
          </div>
          <router-link
            to="/purchase"
            class="inline-flex shrink-0 items-center justify-center rounded-xl bg-amber-500 px-4 py-1.5 text-xs font-semibold text-white transition-colors hover:bg-amber-600 dark:bg-amber-400 dark:text-[#07080c] dark:hover:bg-amber-300"
          >
            {{ t('rewards.common.goToRecharge') }}
          </router-link>
        </div>

        <!-- Balanced Asymmetric Bento: Left (Summary + Daily Check-in) | Right (Lucky Wheel) -->
        <div class="grid items-start gap-5 lg:grid-cols-12">
          <!-- Left Column: Unified Balance/Assets Strip + Daily Check-in -->
          <div
            class="flex flex-col gap-5"
            :class="overview.lottery_enabled ? 'lg:col-span-7' : 'lg:col-span-12'"
          >
            <!-- Unified Balance & Assets Card -->
            <section class="relative overflow-hidden rounded-3xl border border-gray-200/80 bg-white dark:border-white/[0.08] dark:bg-[#1b202e]/90">
              <div
                aria-hidden="true"
                class="pointer-events-none absolute -left-16 -top-16 h-40 w-64 rounded-full opacity-0 blur-3xl dark:opacity-100"
                style="background: radial-gradient(circle, rgba(16, 185, 129, 0.16), transparent 72%)"
              ></div>
              <div class="relative grid divide-y divide-gray-100 sm:grid-cols-12 sm:divide-x sm:divide-y-0 dark:divide-white/[0.07]">
                <!-- Bonus Balance & Weekly Buckets -->
                <div class="p-5 sm:col-span-7">
                  <div class="flex items-center justify-between gap-2">
                    <div class="flex items-center gap-2">
                      <span class="text-xs font-medium text-emerald-700 dark:text-emerald-300">
                        {{ t('rewards.center.activeBonus') }}
                      </span>
                      <span class="rounded-full bg-emerald-50 px-2 py-0.5 text-[10px] font-medium text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300">
                        {{ t('rewards.common.asyncExcludedHint') }}
                      </span>
                    </div>
                    <span class="text-[11px] text-gray-400 dark:text-slate-500">
                      {{ t('rewards.center.activeBonusCap', { cap: formatMoney(overview.bonus_balance.max_active_limit) }) }}
                    </span>
                  </div>

                  <div class="mt-2 flex items-baseline gap-2.5">
                    <span class="text-3xl font-bold tracking-tight tabular-nums text-emerald-700 dark:text-emerald-300" data-test="rewards-bonus-total">
                      {{ formatMoney(overview.bonus_balance.total_remaining) }}
                    </span>
                    <span
                      v-if="overview.bonus_balance.active_buckets.length === 1"
                      class="font-mono text-[11px] text-gray-500 dark:text-slate-400"
                    >
                      {{ overview.bonus_balance.active_buckets[0].bucket_key }} · {{ t('rewards.center.expiresLabel', { time: formatShortTime(overview.bonus_balance.active_buckets[0].expires_at) }) }}
                    </span>
                    <span
                      v-else-if="overview.bonus_balance.active_buckets.length === 0"
                      class="text-xs text-gray-400 dark:text-slate-500"
                    >
                      {{ t('rewards.center.noActiveBonus') }}
                    </span>
                  </div>

                  <div v-if="overview.bonus_balance.active_buckets.length > 1" class="mt-2.5 flex flex-wrap gap-1.5">
                    <div
                      v-for="(bucket, idx) in overview.bonus_balance.active_buckets"
                      :key="bucket.id || bucket.bucket_key"
                      class="inline-flex items-center gap-1.5 rounded-lg border border-emerald-200/70 bg-emerald-50/50 px-2 py-0.5 text-[11px] dark:border-emerald-500/20 dark:bg-emerald-500/10"
                    >
                      <span class="font-mono text-gray-700 dark:text-slate-200">{{ bucket.bucket_key }}</span>
                      <span
                        v-if="idx === 0"
                        class="rounded bg-emerald-600/15 px-1 py-0.5 text-[10px] font-medium text-emerald-700 dark:text-emerald-200"
                      >
                        {{ t('rewards.center.bucketPriorityTag') }}
                      </span>
                      <span class="font-mono font-semibold text-emerald-700 dark:text-emerald-300">{{ formatMoney(bucket.remaining_amount) }}</span>
                      <span class="font-mono text-[10px] text-gray-400 dark:text-slate-400">{{ formatShortTime(bucket.expires_at) }}</span>
                    </div>
                  </div>
                </div>

                <!-- Compact Reward Wallet -->
                <div class="flex flex-col justify-between p-5 sm:col-span-5">
                  <div class="flex items-center justify-between">
                    <span class="text-xs font-medium text-gray-500 dark:text-slate-400">
                      {{ t('rewards.center.walletTitle') }}
                    </span>
                    <router-link to="/games/farm" class="text-[11px] font-medium text-violet-600 hover:underline dark:text-violet-300">
                      {{ t('rewards.games.enterFarm') }} →
                    </router-link>
                  </div>
                  <div class="mt-2.5 grid grid-cols-3 gap-2">
                    <div class="rounded-xl border border-gray-100 bg-gray-50/80 px-2 py-2 text-center dark:border-white/[0.06] dark:bg-white/[0.03]">
                      <div class="text-base font-bold tabular-nums text-gray-900 dark:text-white">{{ overview.wallet.lottery_tickets }}</div>
                      <div class="mt-0.5 text-[10px] text-gray-500 dark:text-slate-400">{{ t('rewards.common.ticketsUnit') }}</div>
                    </div>
                    <div class="rounded-xl border border-gray-100 bg-gray-50/80 px-2 py-2 text-center dark:border-white/[0.06] dark:bg-white/[0.03]">
                      <div class="text-base font-bold tabular-nums text-amber-600 dark:text-amber-400">{{ overview.wallet.farm_coins }}</div>
                      <div class="mt-0.5 text-[10px] text-gray-500 dark:text-slate-400">{{ t('rewards.common.coinsUnit') }}</div>
                    </div>
                    <div class="rounded-xl border border-gray-100 bg-gray-50/80 px-2 py-2 text-center dark:border-white/[0.06] dark:bg-white/[0.03]">
                      <div class="text-base font-bold tabular-nums text-sky-600 dark:text-sky-400">{{ overview.wallet.water_drops }}</div>
                      <div class="mt-0.5 text-[10px] text-gray-500 dark:text-slate-400">{{ t('rewards.common.dropsUnit') }}</div>
                    </div>
                  </div>
                </div>
              </div>
            </section>

            <!-- Daily Check-in Card -->
            <section
              v-if="overview.checkin_enabled"
              class="rounded-3xl border border-gray-200/80 bg-white p-6 dark:border-white/[0.08] dark:bg-[#1b202e]/90"
            >
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="flex flex-wrap items-baseline gap-2.5">
                  <h2 class="text-base font-semibold text-gray-900 dark:text-white">
                    {{ t('rewards.center.checkinCardTitle') }}
                  </h2>
                  <span class="text-xs text-gray-500 dark:text-slate-400">
                    {{
                      t('rewards.center.streakStats', {
                        current: overview.checkin.current_streak,
                        longest: overview.checkin.longest_streak,
                        total: overview.checkin.total_checkins,
                      })
                    }}
                  </span>
                </div>
                <span class="rounded-full border border-gray-200/80 bg-gray-100 px-2.5 py-0.5 font-mono text-[11px] font-medium text-gray-700 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-slate-200">
                  {{
                    t('rewards.center.checkinCycleProgress', {
                      day: overview.checkin.cycle_day,
                      total: overview.checkin.cycle_days,
                    })
                  }}
                </span>
              </div>

              <!-- 7-Day Cycle Stepper -->
              <div class="mt-4 grid grid-cols-4 gap-2 sm:grid-cols-7">
                <div
                  v-for="day in cycleDaySlots"
                  :key="day"
                  class="relative flex flex-col items-center justify-between rounded-2xl border px-2 py-3 text-center transition-all"
                  :class="getDaySlotClass(day)"
                >
                  <span class="font-mono text-[10.5px] font-medium">
                    {{ t('rewards.center.dayLabel', { day }) }}
                  </span>
                  <div class="my-1.5 flex h-7 w-7 items-center justify-center rounded-full" :class="getDayCircleClass(day)">
                    <svg
                      v-if="day <= completedCycleDays"
                      class="h-3.5 w-3.5"
                      fill="none"
                      viewBox="0 0 24 24"
                      stroke="currentColor"
                      stroke-width="2.4"
                    >
                      <path stroke-linecap="round" stroke-linejoin="round" d="M4.5 12.75l6 6 9-13.5" />
                    </svg>
                    <svg
                      v-else-if="day === overview.checkin.cycle_days"
                      class="h-3.5 w-3.5"
                      fill="none"
                      viewBox="0 0 24 24"
                      stroke="currentColor"
                      stroke-width="1.9"
                    >
                      <path stroke-linecap="round" stroke-linejoin="round" d="M21 11.25v8.25a1.5 1.5 0 01-1.5 1.5H5.25a1.5 1.5 0 01-1.5-1.5v-8.25M12 4.875A2.625 2.625 0 109.375 7.5H12m0-2.625V7.5m0-2.625A2.625 2.625 0 1114.625 7.5H12m0 0V21m-8.625-9.75h18c.621 0 1.125-.504 1.125-1.125v-1.5c0-.621-.504-1.125-1.125-1.125h-18c-.621 0-1.125.504-1.125 1.125v1.5c0 .621.504 1.125 1.125 1.125z" />
                    </svg>
                    <span v-else class="text-xs font-semibold">{{ day }}</span>
                  </div>
                  <span
                    v-if="day === overview.checkin.cycle_days"
                    class="rounded-full bg-amber-100 px-1.5 py-0.5 text-[10px] font-semibold text-amber-800 dark:bg-amber-500/20 dark:text-amber-300"
                  >
                    {{ t('rewards.center.milestoneTag') }}
                  </span>
                  <span v-else class="truncate text-[10px] opacity-75">
                    {{ dailyExtraSlotLabel }}
                  </span>
                </div>
              </div>

              <!-- Action Strip -->
              <div class="mt-4 flex flex-col gap-3 rounded-2xl border border-gray-100 bg-gray-50/80 px-4 py-3.5 sm:flex-row sm:items-center sm:justify-between dark:border-white/[0.06] dark:bg-white/[0.03]">
                <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs">
                  <span class="font-medium text-gray-800 dark:text-slate-100">
                    {{
                      t('rewards.center.todayEstimate', {
                        range: checkinEstimateRange,
                        percent: overview.membership.multiplier_percent,
                      })
                    }}
                  </span>
                  <span class="text-[11px] text-gray-500 dark:text-slate-400">
                    {{
                      t('rewards.center.day7Milestone', {
                        days: overview.checkin.cycle_days,
                        credit: formatMoney(overview.checkin.streak_bonus_credit),
                        tickets: overview.checkin.streak_bonus_lottery_tickets,
                      })
                    }}
                  </span>
                </div>
                <button
                  type="button"
                  data-test="rewards-checkin-btn"
                  class="inline-flex shrink-0 items-center justify-center gap-1.5 rounded-xl px-5 py-2.5 text-sm font-semibold transition-all disabled:cursor-not-allowed disabled:opacity-50"
                  :class="
                    overview.checkin.checked_in_today
                      ? 'border border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/15 dark:text-emerald-300'
                      : 'bg-gray-900 text-white hover:bg-gray-800 dark:bg-white dark:text-[#07080c] dark:hover:bg-slate-200'
                  "
                  :disabled="!overview.eligibility.eligible || overview.checkin.checked_in_today || checkingIn"
                  @click="startCheckinFlow"
                >
                  <svg v-if="overview.checkin.checked_in_today" class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
                    <path stroke-linecap="round" stroke-linejoin="round" d="M4.5 12.75l6 6 9-13.5" />
                  </svg>
                  {{ overview.checkin.checked_in_today ? t('rewards.center.checkedInButton') : t('rewards.center.checkinButton') }}
                </button>
              </div>

              <!-- Last Check-in Receipt -->
              <div
                v-if="lastCheckinResult"
                class="mt-3 rounded-xl border border-emerald-200 bg-emerald-50/80 px-3.5 py-2.5 text-xs text-emerald-900 dark:border-emerald-500/25 dark:bg-emerald-500/10 dark:text-emerald-200"
              >
                <span class="font-semibold">{{ t('rewards.center.checkinSuccessTitle') }} · </span>
                <span>
                  {{
                    t('rewards.center.checkinSuccessDesc', {
                      amount: formatMoney(lastCheckinResult.final_credit + lastCheckinResult.streak_bonus_credit),
                      bucket: lastCheckinResult.bucket_key,
                      expires: formatShortTime(lastCheckinResult.expires_at),
                    })
                  }}
                </span>
                <p v-if="lastCheckinResult.balance_capped" class="mt-1 text-amber-700 dark:text-amber-300">
                  {{ t('rewards.center.checkinCappedNote') }}
                </p>
              </div>

              <!-- Recent Check-in Chips -->
              <div v-if="overview.checkin.recent_records.length > 0" class="mt-4 flex flex-wrap gap-1.5 border-t border-gray-100 pt-3.5 dark:border-white/[0.07]">
                <div
                  v-for="rec in overview.checkin.recent_records.slice(0, 6)"
                  :key="rec.checkin_date"
                  class="inline-flex items-center gap-1.5 rounded-lg border border-gray-100 bg-gray-50 px-2.5 py-1 text-[11px] text-gray-600 dark:border-white/[0.06] dark:bg-white/[0.03] dark:text-slate-300"
                >
                  <span class="font-mono">{{ rec.checkin_date }}</span>
                  <span class="font-mono font-semibold text-emerald-600 dark:text-emerald-400">+{{ formatMoney(rec.final_credit + rec.streak_bonus_credit) }}</span>
                </div>
              </div>
            </section>
          </div>

          <!-- Right 5 Cols: Compact Lucky Wheel -->
          <section
            v-if="overview.lottery_enabled"
            class="relative flex flex-col justify-between overflow-hidden rounded-3xl border border-gray-200/80 bg-white p-6 lg:col-span-5 dark:border-white/[0.08] dark:bg-[#1b202e]/90"
            data-test="rewards-lucky-wheel-section"
          >
            <div
              aria-hidden="true"
              class="pointer-events-none absolute -top-20 left-1/2 h-44 w-72 -translate-x-1/2 rounded-full opacity-0 blur-3xl dark:opacity-100"
              style="background: radial-gradient(circle, rgba(139, 92, 246, 0.2), transparent 72%)"
            ></div>
            <div class="relative">
              <div class="flex items-center justify-between gap-2">
                <div class="flex items-center gap-2">
                  <h2 class="text-base font-semibold text-gray-900 dark:text-white">
                    {{ t('rewards.center.lotteryCardTitle') }}
                  </h2>
                  <span class="rounded-full border border-violet-500/20 bg-violet-500/10 px-2.5 py-0.5 font-mono text-[11px] font-semibold text-violet-700 dark:text-violet-300">
                    {{ t('rewards.center.lotteryTicketsLeft', { count: lottery?.tickets ?? overview.wallet.lottery_tickets }) }}
                  </span>
                </div>
                <span v-if="lottery" class="font-mono text-[11px] text-gray-400 dark:text-slate-500">
                  {{ t('rewards.center.lotteryDailyLimit', { used: lottery.daily_draws_used, limit: lottery.daily_draw_limit }) }}
                </span>
              </div>

              <!-- Lucky Wheel Stage (Fixed 286px Height — Never Starts Collapsed or Jumps on Hydration) -->
              <div class="my-3 flex h-[286px] flex-col items-center justify-center">
                <LuckyWheel
                  v-if="lottery && lottery.prizes.length > 0"
                  ref="luckyWheelRef"
                  :prizes="lottery.prizes"
                  :disabled="!canDrawLottery"
                  :hub-text="t('rewards.center.wheelHubStart')"
                  :spinning-label="t('rewards.center.wheelHubSpinning')"
                  :spin-label="t('rewards.center.drawButton')"
                  @spin="handleDrawLottery"
                />
                <div
                  v-else
                  data-test="rewards-wheel-placeholder"
                  class="relative flex h-[264px] w-[264px] items-center justify-center rounded-full border-[10px] border-amber-200/70 bg-gradient-to-br from-amber-50/75 via-white/80 to-emerald-50/50 shadow-inner dark:border-amber-500/25 dark:from-white/[0.04] dark:via-white/[0.02] dark:to-white/[0.04]"
                  aria-busy="true"
                >
                  <div class="flex h-16 w-16 items-center justify-center rounded-full border-2 border-amber-300/70 bg-white/90 shadow-sm dark:border-amber-500/40 dark:bg-[#1b202e]">
                    <span class="h-6 w-6 animate-spin rounded-full border-2 border-amber-300/50 border-t-amber-600 dark:border-amber-500/40 dark:border-t-amber-400" />
                  </div>
                </div>
              </div>
            </div>

            <div class="relative">
              <button
                type="button"
                data-test="rewards-lottery-draw-btn"
                class="w-full rounded-2xl bg-gray-900 px-4 py-2.5 text-sm font-semibold text-white transition-colors hover:bg-gray-800 disabled:cursor-not-allowed disabled:opacity-45 dark:bg-white dark:text-[#07080c] dark:hover:bg-slate-200"
                :disabled="!canDrawLottery || drawing"
                @click="handleDrawLottery"
              >
                {{ drawing ? t('rewards.center.drawingButton') : t('rewards.center.drawButton') }}
              </button>

              <!-- Last Draw Result -->
              <div
                v-if="lastDrawResult"
                class="mt-2.5 rounded-xl border border-violet-200 bg-violet-50/80 px-3 py-2 text-xs text-violet-900 dark:border-violet-500/25 dark:bg-violet-500/10 dark:text-violet-200"
                data-test="rewards-lottery-result"
              >
                <span class="font-semibold">{{ t('rewards.center.drawSuccess', { name: lastDrawResult.prize.name }) }}</span>
                <span class="ml-1.5 opacity-85">{{ formatPrizeValue(lastDrawResult.prize.type, lastDrawResult.prize.amount) }}</span>
              </div>

              <!-- Recent Draws (Compact 2-column grid) -->
              <div v-if="lottery && lottery.recent_records.length > 0" class="mt-3 border-t border-gray-100 pt-2.5 dark:border-white/[0.07]">
                <div class="grid grid-cols-2 gap-x-3 gap-y-1">
                  <div
                    v-for="item in lottery.recent_records.slice(0, 4)"
                    :key="item.id"
                    class="flex items-center justify-between gap-1.5 text-[11px]"
                  >
                    <span class="truncate text-gray-700 dark:text-slate-200">{{ item.prize_name }}</span>
                    <span class="shrink-0 font-mono text-[10px] text-gray-400 dark:text-slate-500">{{ formatShortTime(item.created_at) }}</span>
                  </div>
                </div>
              </div>
            </div>
          </section>
        </div>

        <!-- Bottom: Expiring Bonus Credit Ledger -->
        <section class="rounded-3xl border border-gray-200/80 bg-white p-6 dark:border-white/[0.08] dark:bg-[#1b202e]/90">
          <div class="flex flex-wrap items-center justify-between gap-2.5">
            <div class="flex items-baseline gap-2.5">
              <h2 class="text-base font-semibold text-gray-900 dark:text-white">
                {{ t('rewards.center.ledgerTitle') }}
              </h2>
              <span class="text-[11px] text-gray-400 dark:text-slate-500" data-test="rewards-ledger-retention-hint">
                {{ t('rewards.center.ledgerRetentionHint', { days: ledgerRetentionDays }) }}
              </span>
            </div>
            <div class="inline-flex rounded-xl border border-gray-200/70 bg-gray-100 p-0.5 text-xs dark:border-white/[0.08] dark:bg-white/[0.03]">
              <button
                v-for="filter in ledgerFilters"
                :key="filter.value"
                type="button"
                class="rounded-lg px-2.5 py-1 text-xs font-medium transition-colors"
                :class="
                  ledgerFilter === filter.value
                    ? 'bg-white text-gray-900 shadow-sm dark:bg-white dark:text-[#07080c]'
                    : 'text-gray-500 hover:text-gray-700 dark:text-slate-400 dark:hover:text-slate-200'
                "
                @click="selectLedgerFilter(filter.value)"
              >
                {{ filter.label }}
              </button>
            </div>
          </div>

          <div class="mt-4 overflow-x-auto">
            <table class="w-full min-w-[600px] text-left text-xs">
              <thead>
                <tr class="border-b border-gray-100 text-gray-500 dark:border-white/[0.08] dark:text-slate-400">
                  <th class="pb-2.5 pr-4 font-medium">{{ t('rewards.center.ledgerColumns.time') }}</th>
                  <th class="px-3 pb-2.5 font-medium">{{ t('rewards.center.ledgerColumns.source') }}</th>
                  <th class="px-3 pb-2.5 font-medium">{{ t('rewards.center.ledgerColumns.bucket') }}</th>
                  <th class="px-3 pb-2.5 text-right font-medium">{{ t('rewards.center.ledgerColumns.amount') }}</th>
                  <th class="px-4 pb-2.5 font-medium">{{ t('rewards.center.ledgerColumns.expires') }}</th>
                  <th class="pb-2.5 pl-3 font-medium">{{ t('rewards.center.ledgerColumns.notes') }}</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-gray-100 dark:divide-white/[0.06]">
                <tr v-for="row in ledgerItems" :key="row.id" class="text-gray-700 dark:text-slate-200">
                  <td class="py-2.5 pr-4 font-mono text-[11px] text-gray-500 dark:text-slate-400">{{ formatShortTime(row.created_at) }}</td>
                  <td class="px-3 py-2.5 font-medium">{{ sourceLabel(row.source_type) }}</td>
                  <td class="px-3 py-2.5 font-mono text-[11px]">{{ row.bucket_key }}</td>
                  <td class="px-3 py-2.5 text-right font-mono font-semibold" :class="row.amount >= 0 ? 'text-emerald-600 dark:text-emerald-400' : 'text-amber-600 dark:text-amber-400'">
                    {{ row.amount >= 0 ? `+${formatMoney(row.amount)}` : `-${formatMoney(Math.abs(row.amount))}` }}
                  </td>
                  <td class="px-4 py-2.5 font-mono text-[11px] text-gray-500 dark:text-slate-400">{{ formatShortTime(row.expires_at) }}</td>
                  <td class="py-2.5 pl-3 text-gray-500 dark:text-slate-400">{{ row.notes || '—' }}</td>
                </tr>
                <tr v-if="ledgerItems.length === 0">
                  <td colspan="6" class="py-8 text-center text-gray-400 dark:text-slate-500">
                    {{ t('rewards.center.ledgerEmpty') }}
                  </td>
                </tr>
              </tbody>
            </table>
          </div>

          <div v-if="ledgerTotal > ledgerPageSize" class="mt-3 flex items-center justify-end gap-2 text-xs">
            <button
              type="button"
              class="rounded-lg border border-gray-200 px-2.5 py-1 disabled:opacity-40 dark:border-white/[0.1] dark:text-slate-300"
              :disabled="ledgerPage <= 1"
              @click="loadLedger(ledgerPage - 1)"
            >
              ‹
            </button>
            <span class="font-mono text-gray-500 dark:text-slate-400">{{ ledgerPage }} / {{ Math.ceil(ledgerTotal / ledgerPageSize) }}</span>
            <button
              type="button"
              class="rounded-lg border border-gray-200 px-2.5 py-1 disabled:opacity-40 dark:border-white/[0.1] dark:text-slate-300"
              :disabled="ledgerPage * ledgerPageSize >= ledgerTotal"
              @click="loadLedger(ledgerPage + 1)"
            >
              ›
            </button>
          </div>
        </section>
      </template>

      <!-- Captcha Challenge Modal -->
      <RewardCaptchaModal
        :open="captchaOpen"
        action="checkin"
        :captcha-required="Boolean(overview?.captcha.required)"
        @close="captchaOpen = false"
        @confirmed="submitCheckinWithProof"
      />

      <!-- Check-in Reward Celebration Modal -->
      <Teleport to="body">
        <div
          v-if="rewardModalOpen && lastCheckinResult"
          class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-md"
          data-test="checkin-reward-modal"
          @click.self="rewardModalOpen = false"
        >
          <div class="relative w-full max-w-md overflow-hidden rounded-3xl border border-emerald-200/80 bg-white shadow-2xl dark:border-white/[0.12] dark:bg-[#1b202e]">
            <!-- Top Accent Header -->
            <div class="relative bg-gradient-to-br from-violet-600 via-indigo-600 to-cyan-600 px-6 pb-7 pt-6 text-center text-white">
              <div class="mx-auto flex h-14 w-14 items-center justify-center rounded-2xl bg-white/18 shadow-inner ring-1 ring-white/30">
                <svg class="h-7 w-7 text-amber-200" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M21 11.25v8.25a1.5 1.5 0 01-1.5 1.5H5.25a1.5 1.5 0 01-1.5-1.5v-8.25M12 4.875A2.625 2.625 0 109.375 7.5H12m0-2.625V7.5m0-2.625A2.625 2.625 0 1114.625 7.5H12m0 0V21m-8.625-9.75h18c.621 0 1.125-.504 1.125-1.125v-1.5c0-.621-.504-1.125-1.125-1.125h-18c-.621 0-1.125.504-1.125 1.125v1.5c0 .621.504 1.125 1.125 1.125z" />
                </svg>
              </div>
              <h3 class="mt-3 text-lg font-bold tracking-tight">
                {{ t('rewards.center.checkinSuccessTitle') }}
              </h3>
              <p class="mt-1 text-xs text-white/80">
                {{ t('rewards.center.checkinModalSubtitle', { day: lastCheckinResult.cycle_day }) }}
              </p>
            </div>

            <!-- Reward Breakdown Body -->
            <div class="-mt-4 rounded-t-3xl bg-white px-6 pb-6 pt-5 dark:bg-[#1b202e]">
              <!-- Main Bonus Credit Pill -->
              <div class="rounded-2xl border border-emerald-200/80 bg-emerald-50/70 p-4 text-center dark:border-emerald-500/25 dark:bg-emerald-500/10">
                <div class="text-xs font-medium text-emerald-700 dark:text-emerald-300">
                  {{ t('rewards.center.prizeTypes.bonus_credit') }}
                </div>
                <div class="mt-1 font-mono text-3xl font-extrabold tracking-tight text-emerald-700 dark:text-emerald-300">
                  +{{ formatMoney(lastCheckinResult.final_credit + lastCheckinResult.streak_bonus_credit) }}
                </div>
                <div class="mt-1.5 text-[11px] text-emerald-800/80 dark:text-emerald-200/80">
                  {{
                    t('rewards.center.checkinModalFormula', {
                      base: formatMoney(lastCheckinResult.base_credit),
                      percent: Math.round(lastCheckinResult.multiplier_bps / 100),
                    })
                  }}
                </div>
                <div
                  v-if="lastCheckinResult.streak_bonus_credit > 0"
                  class="mt-1 inline-flex rounded-full bg-amber-100 px-2.5 py-0.5 text-[11px] font-semibold text-amber-800 dark:bg-amber-900/50 dark:text-amber-200"
                >
                  {{
                    t('rewards.center.checkinModalStreakExtra', {
                      day: lastCheckinResult.cycle_day,
                      credit: formatMoney(lastCheckinResult.streak_bonus_credit),
                    })
                  }}
                </div>
              </div>

              <!-- Secondary Item Chips (Configurable Daily Extras + Streak Tickets) -->
              <div
                v-if="checkinModalExtraChips.length > 0"
                class="mt-3 grid gap-2.5"
                :class="checkinModalExtraChips.length > 1 ? 'grid-cols-2' : 'grid-cols-1'"
              >
                <div
                  v-for="chip in checkinModalExtraChips"
                  :key="chip.key"
                  class="flex items-center justify-between rounded-xl border px-3.5 py-2.5 text-xs"
                  :class="chip.boxClass"
                >
                  <span class="truncate font-medium" :class="chip.labelClass">{{ chip.label }}</span>
                  <span class="shrink-0 font-mono font-bold" :class="chip.valueClass">+{{ chip.amount }}</span>
                </div>
              </div>

              <!-- Bucket & Expiry Notice -->
              <p class="mt-3.5 text-center text-[11px] leading-relaxed text-gray-500 dark:text-dark-400">
                {{
                  t('rewards.center.checkinModalBucketNote', {
                    bucket: lastCheckinResult.bucket_key,
                    expires: formatShortTime(lastCheckinResult.expires_at),
                  })
                }}
              </p>

              <p
                v-if="lastCheckinResult.balance_capped"
                class="mt-2 rounded-xl bg-amber-50 px-3 py-2 text-center text-[11px] text-amber-800 dark:bg-amber-950/30 dark:text-amber-200"
              >
                {{ t('rewards.center.checkinCappedNote') }}
              </p>

              <button
                type="button"
                class="mt-5 w-full rounded-xl bg-emerald-600 px-4 py-2.5 text-sm font-semibold text-white shadow-sm transition-colors hover:bg-emerald-700"
                @click="rewardModalOpen = false"
              >
                {{ t('rewards.center.checkinModalConfirm') }}
              </button>
            </div>
          </div>
        </div>
      </Teleport>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import MembershipBadge from '@/components/membership/MembershipBadge.vue'
import LuckyWheel from '@/components/rewards/LuckyWheel.vue'
import RewardCaptchaModal from '@/components/rewards/RewardCaptchaModal.vue'
import CardAlbumBookEntry from '@/components/rewards/CardAlbumBookEntry.vue'
import { useCardAlbumModal } from '@/composables/useCardAlbumModal'
import { useAppStore, useAuthStore } from '@/stores'
import { onRewardsChanged, rewardsAPI } from '@/api/rewards'
import type { MembershipLevel } from '@/types/membership'
import type {
  BonusCreditLedgerItem,
  CaptchaSubmission,
  CheckinResult,
  LotteryDrawResult,
  LotteryOverview,
  RewardPrizeType,
  RewardsOverview,
} from '@/types/rewards'

const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const { openCardAlbum, prefetchCardAlbum } = useCardAlbumModal()
let albumPrefetchTimer: number | null = null

const REWARDS_VIEW_CACHE_KEY = 'sub2api:rewards-view:v1'

interface CachedRewardsView {
  uid: number
  overview: RewardsOverview | null
  lottery: LotteryOverview | null
}

function readCachedRewardsView(uid: number | undefined): CachedRewardsView | null {
  if (!uid || typeof sessionStorage === 'undefined') return null
  try {
    const raw = sessionStorage.getItem(REWARDS_VIEW_CACHE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<CachedRewardsView>
    if (parsed.uid !== uid || !parsed.overview) return null
    return {
      uid,
      overview: parsed.overview,
      lottery: parsed.lottery ?? null,
    }
  } catch {
    return null
  }
}

function writeCachedRewardsView(uid: number | undefined, ov: RewardsOverview | null, lot: LotteryOverview | null): void {
  if (!uid || !ov || typeof sessionStorage === 'undefined') return
  try {
    sessionStorage.setItem(
      REWARDS_VIEW_CACHE_KEY,
      JSON.stringify({ uid, overview: ov, lottery: lot } satisfies CachedRewardsView),
    )
  } catch {
    // Ignore storage failures.
  }
}

const initialCachedRewards = readCachedRewardsView(authStore.user?.id)
const loading = ref(false)
const overview = ref<RewardsOverview | null>(initialCachedRewards?.overview ?? null)
const lottery = ref<LotteryOverview | null>(initialCachedRewards?.lottery ?? null)
const ledgerItems = ref<BonusCreditLedgerItem[]>([])
const ledgerTotal = ref(0)
const ledgerPage = ref(1)
const ledgerPageSize = 10
const ledgerFilter = ref('')
const ledgerRetentionFromApi = ref<number | null>(null)

const captchaOpen = ref(false)
const checkingIn = ref(false)
const lastCheckinResult = ref<CheckinResult | null>(null)
const rewardModalOpen = ref(false)
const prefetchedChallenge = ref<{
  challengeId: string
  issuedAt: number
  minDelayMs: number
  expiresAt: number
} | null>(null)

const luckyWheelRef = ref<InstanceType<typeof LuckyWheel> | null>(null)
const drawing = ref(false)
const lastDrawResult = ref<LotteryDrawResult | null>(null)

const ledgerFilters = computed(() => [
  { value: '', label: t('rewards.center.ledgerFilterAll') },
  { value: 'grant', label: t('rewards.center.ledgerFilterGrant') },
  { value: 'expired', label: t('rewards.center.ledgerFilterExpired') },
  { value: 'revoked', label: t('rewards.center.ledgerFilterRevoked') },
])

const cycleDaySlots = computed(() => {
  const days = overview.value?.checkin.cycle_days || 7
  return Array.from({ length: days }, (_, idx) => idx + 1)
})

const completedCycleDays = computed(() => overview.value?.checkin.cycle_day || 0)

const badgeLevel = computed<MembershipLevel>(() => {
  const raw = Math.round(overview.value?.membership.level ?? 0)
  return Math.max(0, Math.min(6, raw)) as MembershipLevel
})

const checkinEstimateRange = computed(() => {
  const ci = overview.value?.checkin
  if (!ci) return '$0.00'
  if (ci.reward_mode === 'fixed' || Math.abs(ci.estimated_max_credit - ci.estimated_min_credit) < 1e-6) {
    return formatMoney(ci.estimated_min_credit)
  }
  return `${formatMoney(ci.estimated_min_credit)} ~ ${formatMoney(ci.estimated_max_credit)}`
})

const canDrawLottery = computed(() => {
  if (!overview.value?.eligibility.eligible) return false
  const tickets = lottery.value?.tickets ?? overview.value.wallet.lottery_tickets
  if (tickets <= 0) return false
  if (lottery.value && lottery.value.daily_draws_used >= lottery.value.daily_draw_limit) return false
  return true
})

const ledgerRetentionDays = computed(
  () => ledgerRetentionFromApi.value ?? overview.value?.bonus_balance.ledger_retention_days ?? 30,
)

const dailyExtraSlotLabel = computed(() => {
  const ci = overview.value?.checkin
  if (!ci) return t('rewards.center.checkinExtraCreditTag')
  const mode = ci.daily_bonus_mode
  const items = ci.daily_bonus_items || []
  if (mode === 'disabled') return t('rewards.center.checkinExtraCreditTag')
  if (mode === 'random_one') return items.length > 0 ? t('rewards.center.checkinExtraRandomTag') : t('rewards.center.checkinExtraCreditTag')
  if (items.length === 1) {
    const first = items[0]
    const unit =
      first.type === 'water_drops'
        ? t('rewards.common.dropsUnit')
        : first.type === 'farm_coins'
          ? t('rewards.common.coinsUnit')
          : first.type === 'card_shards'
            ? t('rewards.common.shardsUnit')
            : t('rewards.common.ticketsUnit')
    return `+${first.amount}${unit}`
  }
  if (items.length > 1) return t('rewards.center.checkinExtraFixedTag')
  if (ci.daily_water_drops > 0) return `+${ci.daily_water_drops}${t('rewards.common.dropsUnit')}`
  return t('rewards.center.checkinExtraCreditTag')
})

const checkinModalExtraChips = computed(() => {
  const res = lastCheckinResult.value
  if (!res) return []
  const styleByType: Record<string, { boxClass: string; labelClass: string; valueClass: string }> = {
    water_drops: {
      boxClass: 'border-sky-200/70 bg-sky-50/70 dark:border-sky-800/50 dark:bg-sky-950/30',
      labelClass: 'text-sky-800 dark:text-sky-200',
      valueClass: 'text-sky-700 dark:text-sky-300',
    },
    farm_coins: {
      boxClass: 'border-amber-200/70 bg-amber-50/70 dark:border-amber-800/50 dark:bg-amber-950/30',
      labelClass: 'text-amber-800 dark:text-amber-200',
      valueClass: 'text-amber-700 dark:text-amber-300',
    },
    card_shards: {
      boxClass: 'border-fuchsia-200/70 bg-fuchsia-50/70 dark:border-fuchsia-800/50 dark:bg-fuchsia-950/30',
      labelClass: 'text-fuchsia-800 dark:text-fuchsia-200',
      valueClass: 'text-fuchsia-700 dark:text-fuchsia-300',
    },
    lottery_ticket: {
      boxClass: 'border-violet-200/70 bg-violet-50/70 dark:border-violet-800/50 dark:bg-violet-950/30',
      labelClass: 'text-violet-800 dark:text-violet-200',
      valueClass: 'text-violet-700 dark:text-violet-300',
    },
  }
  const chips: Array<{ key: string; label: string; amount: number; boxClass: string; labelClass: string; valueClass: string }> = []
  let extraTicketCount = 0
  if (res.bonus_extra_items && res.bonus_extra_items.length > 0) {
    for (const item of res.bonus_extra_items) {
      if (item.type === 'lottery_ticket') extraTicketCount += item.amount
      const st = styleByType[item.type] || styleByType.water_drops
      chips.push({
        key: `${item.id}-${item.type}`,
        label: item.name || t(`rewards.center.prizeTypes.${item.type}`),
        amount: item.amount,
        ...st,
      })
    }
  } else if (res.bonus_water_drops > 0) {
    chips.push({
      key: 'legacy-water',
      label: t('rewards.center.prizeTypes.water_drops'),
      amount: res.bonus_water_drops,
      ...styleByType.water_drops,
    })
  }
  const streakTickets = Math.max(0, (res.bonus_lottery_tickets || 0) - extraTicketCount)
  if (streakTickets > 0) {
    chips.push({
      key: 'streak-tickets',
      label: t('rewards.center.checkinModalTicketsLabel'),
      amount: streakTickets,
      ...styleByType.lottery_ticket,
    })
  }
  return chips
})

function formatMoney(val: number): string {
  if (!Number.isFinite(val)) return '$0.00'
  return `$${val.toFixed(val > 0 && val < 0.01 ? 4 : 2)}`
}

function formatShortTime(iso: string): string {
  if (!iso) return '—'
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return iso
  const mm = String(date.getMonth() + 1).padStart(2, '0')
  const dd = String(date.getDate()).padStart(2, '0')
  const hh = String(date.getHours()).padStart(2, '0')
  const mi = String(date.getMinutes()).padStart(2, '0')
  return `${mm}-${dd} ${hh}:${mi}`
}

function sourceLabel(source: string): string {
  const key = `rewards.center.sources.${source}`
  const localized = t(key)
  return localized === key ? source : localized
}

function formatPrizeValue(type: RewardPrizeType, amount: number): string {
  if (type === 'bonus_credit') return formatMoney(amount)
  if (type === 'farm_coins') return `+${amount} ${t('rewards.common.coinsUnit')}`
  if (type === 'water_drops') return `+${amount} ${t('rewards.common.dropsUnit')}`
  return `×${amount}`
}

function getDaySlotClass(day: number): string {
  if (day <= completedCycleDays.value) {
    return 'border-emerald-200 bg-emerald-50/70 text-emerald-800 dark:border-emerald-500/25 dark:bg-emerald-500/10 dark:text-emerald-200'
  }
  const nextDay = completedCycleDays.value + 1
  if (!overview.value?.checkin.checked_in_today && day === nextDay) {
    return 'border-violet-400 bg-violet-50/70 text-violet-900 ring-1 ring-violet-400/40 dark:border-violet-400/60 dark:bg-violet-500/15 dark:text-violet-100 dark:ring-violet-400/25'
  }
  return 'border-gray-200/80 bg-white text-gray-500 dark:border-white/[0.07] dark:bg-white/[0.02] dark:text-slate-400'
}

function getDayCircleClass(day: number): string {
  if (day <= completedCycleDays.value) {
    return 'bg-emerald-600 text-white dark:bg-emerald-500'
  }
  const nextDay = completedCycleDays.value + 1
  if (!overview.value?.checkin.checked_in_today && day === nextDay) {
    return 'bg-violet-600 text-white dark:bg-white dark:text-[#07080c]'
  }
  if (day === overview.value?.checkin.cycle_days) {
    return 'bg-amber-100 text-amber-700 dark:bg-amber-900/40 dark:text-amber-300'
  }
  return 'bg-gray-100 text-gray-500 dark:bg-dark-800 dark:text-dark-400'
}

async function loadLedger(page = 1) {
  try {
    const res = await rewardsAPI.getCredits({
      page,
      page_size: ledgerPageSize,
      event_type: ledgerFilter.value || undefined,
    })
    ledgerItems.value = res.items || []
    ledgerTotal.value = res.total || 0
    ledgerPage.value = res.page || page
    if (typeof res.retention_days === 'number' && res.retention_days > 0) {
      ledgerRetentionFromApi.value = res.retention_days
    }
  } catch (err) {
    console.error('Failed to load rewards ledger:', err)
  }
}

function selectLedgerFilter(filter: string) {
  ledgerFilter.value = filter
  void loadLedger(1)
}

async function prefetchSilentCheckinChallenge() {
  if (
    !overview.value ||
    !overview.value.enabled ||
    !overview.value.checkin_enabled ||
    !overview.value.eligibility.eligible ||
    overview.value.checkin.checked_in_today ||
    overview.value.captcha.required
  ) {
    prefetchedChallenge.value = null
    return
  }
  try {
    const ch = await rewardsAPI.createChallenge('checkin')
    const now = Date.now()
    prefetchedChallenge.value = {
      challengeId: ch.challenge_id,
      issuedAt: now,
      minDelayMs: Math.max(0, Number(ch.min_delay_ms || 0)),
      expiresAt: now + Math.max(10, Number(ch.expires_in_seconds || 60) - 8) * 1000,
    }
  } catch {
    prefetchedChallenge.value = null
  }
}

async function refreshAll() {
  loading.value = true
  try {
    // Launch overview, lottery, and ledger in parallel; commit each as soon as it arrives
    // while fixed-height wheel container keeps 0px vertical layout shift.
    const overviewPromise = rewardsAPI.getOverview().then((ov) => {
      overview.value = ov
      if (!ov.enabled || !ov.lottery_enabled) {
        lottery.value = null
      }
      writeCachedRewardsView(authStore.user?.id, overview.value, lottery.value)
      void prefetchSilentCheckinChallenge()
      return ov
    })
    const lotteryPromise = rewardsAPI
      .getLottery()
      .then((lot) => {
        if (!overview.value || (overview.value.enabled && overview.value.lottery_enabled)) {
          lottery.value = lot
          writeCachedRewardsView(authStore.user?.id, overview.value, lottery.value)
        }
        return lot
      })
      .catch(() => null)
    const ledgerPromise = loadLedger(1)

    const [ovResult] = await Promise.allSettled([overviewPromise, lotteryPromise, ledgerPromise])
    if (ovResult.status === 'rejected') {
      throw ovResult.reason
    }
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  } finally {
    loading.value = false
  }
}

async function startCheckinFlow() {
  if (!overview.value || !overview.value.eligibility.eligible || overview.value.checkin.checked_in_today || checkingIn.value) return
  if (overview.value.captcha.required) {
    captchaOpen.value = true
    return
  }
  // Frictionless one-click check-in when interactive captcha is not required.
  checkingIn.value = true
  try {
    let token = prefetchedChallenge.value
    if (!token || Date.now() >= token.expiresAt) {
      const ch = await rewardsAPI.createChallenge('checkin')
      const now = Date.now()
      token = {
        challengeId: ch.challenge_id,
        issuedAt: now,
        minDelayMs: Math.max(0, Number(ch.min_delay_ms || 0)),
        expiresAt: now + Math.max(10, Number(ch.expires_in_seconds || 60) - 8) * 1000,
      }
    }
    prefetchedChallenge.value = null
    const elapsed = Date.now() - token.issuedAt
    if (token.minDelayMs > 0 && elapsed < token.minDelayMs) {
      await new Promise((resolve) => setTimeout(resolve, token.minDelayMs - elapsed + 50))
    }
    await submitCheckinWithProof({ challenge_id: token.challengeId })
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
    checkingIn.value = false
  }
}

async function submitCheckinWithProof(proof: CaptchaSubmission) {
  captchaOpen.value = false
  checkingIn.value = true
  try {
    const res = await rewardsAPI.checkin(proof)
    lastCheckinResult.value = res
    rewardModalOpen.value = true
    if (res.card_drops && res.card_drops.length > 0) {
      appStore.showSuccess(t('rewards.cards.droppedHint', { count: res.card_drops.length }))
    } else {
      appStore.showSuccess(t('rewards.center.checkinSuccessTitle'))
    }
    await refreshAll()
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  } finally {
    checkingIn.value = false
  }
}

async function handleDrawLottery() {
  if (!canDrawLottery.value || drawing.value) return
  drawing.value = true
  lastDrawResult.value = null
  luckyWheelRef.value?.startIdleSpin()

  try {
    const result = await rewardsAPI.drawLottery()
    if (luckyWheelRef.value) {
      await luckyWheelRef.value.landOn(result.prize.id)
    }
    if (result.card_drops && result.card_drops.length > 0) {
      appStore.showSuccess(t('rewards.cards.droppedHint', { count: result.card_drops.length }))
    }
    lastDrawResult.value = result
    appStore.showSuccess(t('rewards.center.drawSuccess', { name: result.prize.name }))
    await refreshAll()
  } catch (err: any) {
    luckyWheelRef.value?.resetSpin()
    appStore.showError(err?.message || t('common.unknownError'))
  } finally {
    drawing.value = false
  }
}

let stopRewardsPageSync: (() => void) | null = null

onMounted(() => {
  void refreshAll()
  albumPrefetchTimer = window.setTimeout(() => {
    prefetchCardAlbum()
  }, 450)
  const listener = onRewardsChanged((reason) => {
    if (reason === 'checkin' && !checkingIn.value) {
      void refreshAll()
    }
  })
  stopRewardsPageSync = listener.off
})

onBeforeUnmount(() => {
  if (albumPrefetchTimer !== null) {
    window.clearTimeout(albumPrefetchTimer)
    albumPrefetchTimer = null
  }
  stopRewardsPageSync?.()
})
</script>
