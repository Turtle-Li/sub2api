<template>
  <AppLayout>
    <div class="mx-auto max-w-7xl space-y-5 pb-20">
      <!-- Page Header -->
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <div class="flex flex-wrap items-center gap-2.5">
            <h1 class="text-xl font-semibold tracking-tight text-gray-900 dark:text-white">
              {{ t('rewards.admin.title') }}
            </h1>
            <span
              v-if="revision > 0"
              class="rounded-full bg-gray-100 px-2.5 py-0.5 font-mono text-xs font-medium text-gray-600 dark:bg-dark-700 dark:text-dark-300"
            >
              {{ t('rewards.admin.revisionBadge', { revision }) }}
            </span>
          </div>
          <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">
            {{ t('rewards.admin.subtitle') }}
          </p>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <button
            type="button"
            class="rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-xs font-medium text-gray-700 transition-colors hover:bg-gray-50 disabled:opacity-45 dark:border-dark-700 dark:bg-dark-800 dark:text-dark-200 dark:hover:bg-dark-700"
            :disabled="!hasUnsavedChanges || publishing"
            @click="discardDraft"
          >
            {{ t('rewards.admin.resetDraftButton') }}
          </button>
          <button
            type="button"
            data-test="admin-rewards-publish-btn"
            class="rounded-xl bg-primary-600 px-4 py-2 text-xs font-semibold text-white shadow-sm transition-colors hover:bg-primary-700 disabled:cursor-not-allowed disabled:opacity-45"
            :disabled="!draft || !hasUnsavedChanges || publishing"
            @click="openPublishReview"
          >
            {{ t('rewards.admin.publishButton') }}
            <span v-if="diffRows.length > 0" class="ml-1 rounded-full bg-white/20 px-1.5 py-0.5 text-[10px]">
              {{ diffRows.length }}
            </span>
          </button>
        </div>
      </div>

      <!-- Compact Captcha Status & 409 Conflict Banner -->
      <div
        v-if="captchaStatus"
        class="flex items-center gap-2.5 rounded-xl border px-4 py-2 text-xs"
        :class="
          captchaStatus.configured
            ? 'border-emerald-200 bg-emerald-50/70 text-emerald-800 dark:border-emerald-800/60 dark:bg-emerald-950/30 dark:text-emerald-200'
            : 'border-amber-200 bg-amber-50/80 text-amber-800 dark:border-amber-800/60 dark:bg-amber-950/30 dark:text-amber-200'
        "
      >
        <span class="h-2 w-2 shrink-0 rounded-full" :class="captchaStatus.configured ? 'bg-emerald-500' : 'bg-amber-500'" />
        <span>
          {{
            captchaStatus.configured
              ? t('rewards.admin.captchaWarningConfigured', { provider: captchaStatus.active_provider || 'configured' })
              : t('rewards.admin.captchaWarningMissing')
          }}
        </span>
      </div>

      <div
        v-if="conflictError"
        class="flex flex-col gap-3 rounded-2xl border border-rose-200 bg-rose-50/90 p-4 sm:flex-row sm:items-center sm:justify-between dark:border-rose-800/60 dark:bg-rose-950/30"
      >
        <div>
          <h3 class="text-sm font-semibold text-rose-800 dark:text-rose-200">{{ t('rewards.admin.publishDialog.conflictTitle') }}</h3>
          <p class="mt-0.5 text-xs text-rose-700 dark:text-rose-300">{{ t('rewards.admin.publishDialog.conflictDesc') }}</p>
        </div>
        <button
          type="button"
          class="shrink-0 rounded-xl bg-rose-600 px-3.5 py-2 text-xs font-semibold text-white hover:bg-rose-700"
          @click="loadAll"
        >
          {{ t('rewards.admin.publishDialog.reloadLatest') }}
        </button>
      </div>

      <!-- KPI Overview Strip (Always Scannable) -->
      <div v-if="stats" class="grid gap-3.5 sm:grid-cols-2 lg:grid-cols-4">
        <div class="rounded-2xl border border-gray-200/80 bg-white p-4 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
          <div class="text-xs text-gray-500 dark:text-dark-400">{{ t('rewards.admin.kpi.todayIssued') }}</div>
          <div class="mt-1 text-xl font-bold text-gray-900 dark:text-white">${{ stats.today_issued_credit.toFixed(2) }}</div>
          <div class="mt-2 h-1.5 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700">
            <div class="h-full rounded-full bg-primary-600" :style="{ width: `${budgetPercent}%` }" />
          </div>
          <div class="mt-1 text-[11px] text-gray-400">
            {{ t('rewards.admin.kpi.budgetProgress', { used: `$${stats.today_issued_credit.toFixed(2)}`, budget: `$${stats.daily_global_credit_budget.toFixed(2)}` }) }}
          </div>
        </div>
        <div class="rounded-2xl border border-gray-200/80 bg-white p-4 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
          <div class="text-xs text-gray-500 dark:text-dark-400">{{ t('rewards.admin.kpi.activePool') }}</div>
          <div class="mt-1 text-xl font-bold text-emerald-600 dark:text-emerald-400">${{ stats.active_bonus_pool_total.toFixed(2) }}</div>
          <div class="mt-1 text-[11px] text-gray-500 dark:text-dark-400">{{ t('rewards.admin.kpi.activeUsers', { count: stats.active_bonus_user_count }) }}</div>
        </div>
        <div class="rounded-2xl border border-gray-200/80 bg-white p-4 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
          <div class="text-xs text-gray-500 dark:text-dark-400">{{ t('rewards.admin.kpi.expired7d') }}</div>
          <div class="mt-1 text-xl font-bold text-amber-600 dark:text-amber-400">${{ stats.expired_last_7d_credit.toFixed(2) }}</div>
          <div class="mt-1 text-[11px] text-gray-500 dark:text-dark-400">{{ stats.today_date }}</div>
        </div>
        <div class="rounded-2xl border border-gray-200/80 bg-white p-4 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
          <div class="text-xs text-gray-500 dark:text-dark-400">{{ t('rewards.admin.kpi.todayActivity') }}</div>
          <div class="mt-1 text-xl font-bold text-gray-900 dark:text-white">
            {{ stats.today_checkin_count + stats.today_lottery_draws + stats.today_farm_exchanges + stats.today_minigame_claims }}
          </div>
          <div class="mt-1 text-[11px] text-gray-500 dark:text-dark-400">
            {{ t('rewards.admin.kpi.activityBreakdown', { checkin: stats.today_checkin_count, lottery: stats.today_lottery_draws, exchange: stats.today_farm_exchanges, game: stats.today_minigame_claims }) }}
          </div>
        </div>
      </div>

      <!-- Split Settings Layout: Left Directory with Live Status Dots + Right Focused Panel -->
      <div class="grid gap-5 lg:grid-cols-12">
        <!-- Left Nav Sidebar -->
        <nav class="lg:col-span-3">
          <div class="flex gap-1.5 overflow-x-auto rounded-2xl border border-gray-200/80 bg-white p-2 shadow-sm lg:sticky lg:top-4 lg:flex-col dark:border-dark-700 dark:bg-dark-800/90">
            <button
              v-for="item in navItems"
              :key="item.key"
              type="button"
              class="flex shrink-0 items-center justify-between gap-2.5 rounded-xl px-3 py-2.5 text-left text-xs font-semibold transition-all"
              :class="
                activeTab === item.key
                  ? 'bg-primary-50 text-primary-700 ring-1 ring-primary-200 dark:bg-primary-950/40 dark:text-primary-300 dark:ring-primary-800/60'
                  : 'text-gray-600 hover:bg-gray-50 hover:text-gray-900 dark:text-dark-300 dark:hover:bg-dark-700/60 dark:hover:text-white'
              "
              @click="selectTab(item.key)"
            >
              <span class="flex items-center gap-2 truncate">
                <span>{{ item.icon }}</span>
                <span class="truncate">{{ item.label }}</span>
              </span>
              <span
                v-if="item.enabled !== undefined"
                class="h-2 w-2 shrink-0 rounded-full"
                :class="item.enabled ? 'bg-emerald-500 shadow-[0_0_6px_rgba(16,185,129,0.7)]' : 'bg-gray-300 dark:bg-dark-600'"
              />
            </button>
          </div>
        </nav>

        <!-- Right Focused Editor -->
        <div class="min-w-0 lg:col-span-9">
          <div v-if="loading && !draft" class="h-72 animate-pulse rounded-2xl border border-gray-200 bg-gray-100/70 dark:border-dark-700 dark:bg-dark-800/70" />

          <template v-else-if="draft">
            <!-- 1. General Switches, Presets & Risk Control -->
            <div v-if="activeTab === 'general'" class="space-y-5">
              <!-- Quick Presets -->
              <section class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.cards.presetsTitle') }}</h2>
                  <div class="flex flex-wrap gap-2">
                    <button type="button" class="rounded-lg border border-gray-200 px-3 py-1.5 text-xs font-medium text-gray-700 hover:bg-gray-50 dark:border-dark-700 dark:text-dark-200 dark:hover:bg-dark-700" @click="applyPreset('conservative')">
                      🛡️ {{ t('rewards.admin.cards.presetConservative') }}
                    </button>
                    <button type="button" class="rounded-lg border border-primary-200 bg-primary-50/70 px-3 py-1.5 text-xs font-medium text-primary-700 hover:bg-primary-100 dark:border-primary-800 dark:bg-primary-950/30 dark:text-primary-300" @click="applyPreset('balanced')">
                      ⚖️ {{ t('rewards.admin.cards.presetBalanced') }}
                    </button>
                    <button type="button" class="rounded-lg border border-amber-200 bg-amber-50/70 px-3 py-1.5 text-xs font-medium text-amber-800 hover:bg-amber-100 dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-200" @click="applyPreset('festival')">
                      🎉 {{ t('rewards.admin.cards.presetFestival') }}
                    </button>
                  </div>
                </div>
              </section>

              <!-- Module Master Switches -->
              <section class="space-y-3 rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.sections.moduleSwitches') }}</h2>
                <div class="grid gap-2.5 text-xs sm:grid-cols-2">
                  <label class="flex items-center justify-between gap-3 rounded-xl bg-gray-50 p-3 dark:bg-dark-900/60">
                    <span class="font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.sections.enableAll') }}</span>
                    <input v-model="draft.enabled" type="checkbox" class="h-4 w-4 rounded text-primary-600" />
                  </label>
                  <label class="flex items-center justify-between gap-3 rounded-xl bg-gray-50 p-3 dark:bg-dark-900/60">
                    <span>{{ t('rewards.admin.sections.enableCheckin') }}</span>
                    <input v-model="draft.checkin_enabled" type="checkbox" class="h-4 w-4 rounded text-primary-600" />
                  </label>
                  <label class="flex items-center justify-between gap-3 rounded-xl bg-gray-50 p-3 dark:bg-dark-900/60">
                    <span>{{ t('rewards.admin.sections.enableLottery') }}</span>
                    <input v-model="draft.lottery_enabled" type="checkbox" class="h-4 w-4 rounded text-primary-600" />
                  </label>
                  <label class="flex items-center justify-between gap-3 rounded-xl bg-gray-50 p-3 dark:bg-dark-900/60">
                    <span>{{ t('rewards.admin.sections.enableFarm') }}</span>
                    <input v-model="draft.farm_enabled" type="checkbox" class="h-4 w-4 rounded text-primary-600" />
                  </label>
                  <label class="flex items-center justify-between gap-3 rounded-xl bg-gray-50 p-3 dark:bg-dark-900/60">
                    <span>{{ t('rewards.admin.sections.enableMinigames') }}</span>
                    <input v-model="draft.minigames_enabled" type="checkbox" class="h-4 w-4 rounded text-primary-600" />
                  </label>
                  <label v-if="draft.cards" class="flex items-center justify-between gap-3 rounded-xl bg-indigo-50/70 p-3 dark:bg-indigo-950/30">
                    <span class="font-medium text-indigo-900 dark:text-indigo-200">{{ t('rewards.admin.cards.enableCards') }}</span>
                    <input v-model="draft.cards.enabled" type="checkbox" class="h-4 w-4 rounded text-primary-600" />
                  </label>
                </div>
              </section>

              <!-- Core Eligibility & Budget (Essential 4 Controls Exposed) -->
              <section class="space-y-4 rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.sections.eligibilityTitle') }}</h2>
                <div class="grid gap-3.5 sm:grid-cols-2 lg:grid-cols-4">
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.minTotalRecharged') }}</span>
                    <input v-model.number="draft.eligibility.min_total_recharged" type="number" min="0" step="1" class="input mt-1 w-full text-xs" />
                  </label>
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.minMembershipLevel') }}</span>
                    <input v-model.number="draft.eligibility.min_membership_level" type="number" min="0" max="6" class="input mt-1 w-full text-xs" />
                  </label>
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.matchMode') }}</span>
                    <select v-model="draft.eligibility.match_mode" class="input mt-1 w-full text-xs">
                      <option value="or">{{ t('rewards.admin.sections.matchModeOr') }}</option>
                      <option value="and">{{ t('rewards.admin.sections.matchModeAnd') }}</option>
                    </select>
                  </label>
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.dailyBudget') }}</span>
                    <input v-model.number="draft.anti_abuse.daily_global_credit_budget" type="number" min="0" step="1" class="input mt-1 w-full text-xs" />
                  </label>
                </div>

                <label class="flex items-center justify-between gap-3 rounded-xl bg-gray-50 p-3 text-xs dark:bg-dark-900/60">
                  <span class="font-medium text-gray-800 dark:text-dark-100">{{ t('rewards.admin.sections.requireCaptcha') }}</span>
                  <input v-model="draft.anti_abuse.require_captcha" type="checkbox" class="h-4 w-4 rounded text-primary-600" />
                </label>

                <!-- Collapsible Advanced Risk Drawer -->
                <div class="rounded-xl border border-gray-200/80 dark:border-dark-700">
                  <button
                    type="button"
                    class="flex w-full items-center justify-between px-4 py-2.5 text-left text-xs font-semibold text-gray-700 dark:text-dark-200"
                    @click="advancedRiskOpen = !advancedRiskOpen"
                  >
                    <span>⚙️ {{ t('rewards.admin.cards.advancedRiskToggle') }}</span>
                    <span>{{ advancedRiskOpen ? '▲' : '▼' }}</span>
                  </button>
                  <div v-if="advancedRiskOpen" class="grid gap-3 border-t border-gray-100 p-4 sm:grid-cols-2 lg:grid-cols-3 dark:border-dark-700">
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.minChallengeDelay') }}</span>
                      <input v-model.number="draft.anti_abuse.min_challenge_delay_ms" type="number" min="0" step="100" class="input mt-1 w-full text-xs" />
                    </label>
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.maxCheckinsPerIp') }}</span>
                      <input v-model.number="draft.anti_abuse.max_checkins_per_ip_daily" type="number" min="1" class="input mt-1 w-full text-xs" />
                    </label>
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.maxActiveBonus') }}</span>
                      <input v-model.number="draft.anti_abuse.max_active_bonus_balance" type="number" min="0" step="0.1" class="input mt-1 w-full text-xs" />
                    </label>
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.timezone') }}</span>
                      <input v-model="draft.timezone" type="text" class="input mt-1 w-full text-xs" />
                    </label>
                    <label class="block text-xs sm:col-span-2">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.expireWeeks') }}</span>
                      <input v-model.number="draft.bonus_policy.expire_weeks_after_bucket" type="number" min="1" max="12" class="input mt-1 w-32 text-xs" />
                      <span class="mt-1 block text-[11px] text-gray-400">{{ t('rewards.admin.sections.expireWeeksHint') }}</span>
                    </label>
                    <label class="block text-xs sm:col-span-3">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.ledgerRetentionDays') }}</span>
                      <input v-model.number="draft.bonus_policy.ledger_retention_days" type="number" min="7" max="365" class="input mt-1 w-32 text-xs" />
                      <span class="mt-1 block text-[11px] text-gray-400">{{ t('rewards.admin.sections.ledgerRetentionHint') }}</span>
                    </label>
                  </div>
                </div>
              </section>
            </div>

            <!-- 2. Check-in & 7-Tier Matrix -->
            <div v-else-if="activeTab === 'checkin'" class="space-y-5" :class="{ 'opacity-60': !draft.checkin_enabled }">
              <section class="space-y-4 rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.sections.checkinBaseTitle') }}</h2>
                <div class="grid gap-3.5 sm:grid-cols-2 lg:grid-cols-4">
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.rewardMode') }}</span>
                    <select v-model="draft.checkin.reward_mode" class="input mt-1 w-full text-xs">
                      <option value="random_range">{{ t('rewards.admin.sections.modeRandom') }}</option>
                      <option value="fixed">{{ t('rewards.admin.sections.modeFixed') }}</option>
                    </select>
                  </label>
                  <label v-if="draft.checkin.reward_mode === 'fixed'" class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.fixedCredit') }}</span>
                    <input v-model.number="draft.checkin.fixed_credit" type="number" min="0" step="0.01" class="input mt-1 w-full text-xs" />
                  </label>
                  <template v-else>
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.minCredit') }}</span>
                      <input v-model.number="draft.checkin.min_credit" type="number" min="0" step="0.01" class="input mt-1 w-full text-xs" />
                    </label>
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.maxCredit') }}</span>
                      <input v-model.number="draft.checkin.max_credit" type="number" min="0" step="0.01" class="input mt-1 w-full text-xs" />
                    </label>
                  </template>
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.cycleDays') }}</span>
                    <input v-model.number="draft.checkin.cycle_days" type="number" min="3" max="31" class="input mt-1 w-full text-xs" />
                  </label>
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.streakBonusCredit') }}</span>
                    <input v-model.number="draft.checkin.streak_bonus_credit" type="number" min="0" step="0.01" class="input mt-1 w-full text-xs" />
                  </label>
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.streakBonusTickets') }}</span>
                    <input v-model.number="draft.checkin.streak_bonus_lottery_tickets" type="number" min="0" class="input mt-1 w-full text-xs" />
                  </label>
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.dailyWaterDrops') }}</span>
                    <input v-model.number="draft.checkin.daily_water_drops" type="number" min="0" class="input mt-1 w-full text-xs" />
                  </label>
                </div>
              </section>

              <!-- Configurable Daily Extra Perks -->
              <section class="space-y-4 rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                <div class="flex flex-wrap items-center justify-between gap-3">
                  <div>
                    <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.sections.dailyBonusTitle') }}</h2>
                    <div class="mt-2 flex flex-wrap items-center gap-2 text-xs">
                      <span class="text-gray-500 dark:text-dark-400">{{ t('rewards.admin.sections.dailyBonusMode') }}</span>
                      <select v-model="draft.checkin.daily_bonus_mode" class="input w-48 py-1 text-xs">
                        <option value="random_one">{{ t('rewards.admin.sections.dailyBonusModeRandom') }}</option>
                        <option value="fixed_all">{{ t('rewards.admin.sections.dailyBonusModeFixed') }}</option>
                        <option value="disabled">{{ t('rewards.admin.sections.dailyBonusModeDisabled') }}</option>
                      </select>
                    </div>
                  </div>
                  <button
                    type="button"
                    class="rounded-xl border border-gray-200 px-3 py-1.5 text-xs font-medium text-gray-700 hover:bg-gray-50 dark:border-dark-700 dark:text-dark-200 dark:hover:bg-dark-700"
                    @click="addDailyBonusItemRow"
                  >
                    + {{ t('rewards.admin.sections.addDailyBonusItem') }}
                  </button>
                </div>

                <div
                  v-if="draft.checkin.daily_bonus_items && draft.checkin.daily_bonus_items.length > 0"
                  class="overflow-x-auto"
                  :class="{ 'opacity-55': draft.checkin.daily_bonus_mode === 'disabled' }"
                >
                  <table class="w-full min-w-[580px] text-left text-xs">
                    <thead>
                      <tr class="border-b border-gray-100 text-gray-500 dark:border-dark-700 dark:text-dark-400">
                        <th class="pb-2 font-medium">{{ t('rewards.admin.sections.prizeName') }}</th>
                        <th class="pb-2 font-medium">{{ t('rewards.admin.sections.prizeType') }}</th>
                        <th class="pb-2 font-medium">{{ t('rewards.admin.sections.prizeAmount') }}</th>
                        <th class="pb-2 font-medium">{{ t('rewards.admin.sections.prizeWeight') }}</th>
                        <th class="pb-2 font-medium">{{ t('rewards.admin.sections.prizeEnabled') }}</th>
                        <th class="pb-2 text-right font-medium" />
                      </tr>
                    </thead>
                    <tbody class="divide-y divide-gray-100 dark:divide-dark-700/60">
                      <tr v-for="(item, idx) in draft.checkin.daily_bonus_items" :key="item.id">
                        <td class="py-2 pr-2">
                          <input v-model="item.name" type="text" maxlength="100" class="input w-36 text-xs" />
                        </td>
                        <td class="py-2 pr-2">
                          <select v-model="item.type" class="input w-32 text-xs">
                            <option value="water_drops">{{ t('rewards.center.prizeTypes.water_drops') }}</option>
                            <option value="farm_coins">{{ t('rewards.center.prizeTypes.farm_coins') }}</option>
                            <option value="card_shards">{{ t('rewards.center.prizeTypes.card_shards') }}</option>
                            <option value="lottery_ticket">{{ t('rewards.center.prizeTypes.lottery_ticket') }}</option>
                          </select>
                        </td>
                        <td class="py-2 pr-2">
                          <input v-model.number="item.amount" type="number" min="1" class="input w-20 text-xs" />
                        </td>
                        <td class="py-2 pr-2">
                          <input v-model.number="item.weight" type="number" min="0" class="input w-20 text-xs" />
                        </td>
                        <td class="py-2 pr-2">
                          <input v-model="item.enabled" type="checkbox" class="h-4 w-4 rounded text-primary-600" />
                        </td>
                        <td class="py-2 text-right">
                          <button type="button" class="text-rose-500 hover:underline" @click="draft.checkin.daily_bonus_items!.splice(idx, 1)">×</button>
                        </td>
                      </tr>
                    </tbody>
                  </table>
                </div>
                <p v-else class="text-xs text-gray-400 dark:text-dark-500">
                  {{ t('rewards.admin.sections.dailyBonusEmpty') }}
                </p>
              </section>

              <section class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.sections.levelMultipliersTitle') }}</h2>
                <div class="mt-3 overflow-x-auto">
                  <table class="w-full min-w-[500px] text-left text-xs">
                    <thead>
                      <tr class="border-b border-gray-100 text-gray-500 dark:border-dark-700 dark:text-dark-400">
                        <th class="pb-2 font-medium">{{ t('rewards.admin.sections.levelCol') }}</th>
                        <th class="pb-2 font-medium">{{ t('rewards.admin.sections.multiplierCol') }}</th>
                        <th class="pb-2 font-medium">{{ t('rewards.admin.sections.makeupCol') }}</th>
                        <th class="pb-2 font-medium">{{ t('rewards.admin.sections.farmPlotsCol') }}</th>
                      </tr>
                    </thead>
                    <tbody class="divide-y divide-gray-100 dark:divide-dark-700/60">
                      <tr v-for="lvl in 7" :key="lvl - 1">
                        <td class="py-2 font-semibold text-gray-900 dark:text-white">Lv.{{ lvl - 1 }} · {{ tierLabels[lvl - 1] }}</td>
                        <td class="py-2"><input :value="Math.round((draft.checkin.level_multipliers_bps[lvl - 1] ?? 10000) / 100)" type="number" min="10" max="1000" class="input w-24 text-xs" @input="setMultiplierPercent(lvl - 1, ($event.target as HTMLInputElement).value)" /></td>
                        <td class="py-2"><input v-model.number="draft.checkin.monthly_makeup_protection_by_level[lvl - 1]" type="number" min="0" max="10" class="input w-20 text-xs" /></td>
                        <td class="py-2"><input v-model.number="draft.farm.plots_by_level[lvl - 1]" type="number" min="1" max="16" class="input w-20 text-xs" /></td>
                      </tr>
                    </tbody>
                  </table>
                </div>
              </section>
            </div>

            <!-- 3. Lottery Pool (Clean 4-Column List + Slide-Over Edit Drawer) -->
            <div v-else-if="activeTab === 'lottery'" class="space-y-4 rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90" :class="{ 'opacity-60': !draft.lottery_enabled }">
              <div class="flex flex-wrap items-center justify-between gap-3">
                <div>
                  <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.sections.lotteryPoolTitle') }}</h2>
                  <div class="mt-1 flex flex-wrap items-center gap-3 text-xs text-gray-500 dark:text-dark-400">
                    <span>{{ t('rewards.admin.sections.totalWeight', { weight: lotteryEnabledTotalWeight }) }}</span>
                    <span class="font-semibold text-emerald-700 dark:text-emerald-300">
                      {{ t('rewards.admin.sections.expectedCost', { cost: `$${lotteryExpectedCreditCost.toFixed(4)}` }) }}
                    </span>
                  </div>
                </div>
                <div class="flex items-center gap-2.5">
                  <label class="flex items-center gap-2 text-xs">
                    <span class="text-gray-600 dark:text-dark-300">{{ t('rewards.admin.sections.dailyDrawLimit') }}</span>
                    <input v-model.number="draft.lottery.daily_draw_limit" type="number" min="1" max="100" class="input w-18 text-xs" />
                  </label>
                  <button
                    type="button"
                    class="rounded-xl border border-primary-300 bg-primary-50 px-3 py-1.5 text-xs font-semibold text-primary-700 hover:bg-primary-100 dark:border-primary-700 dark:bg-primary-950/30 dark:text-primary-300"
                    @click="addPrizeRow"
                  >
                    + {{ t('rewards.admin.sections.addPrize') }}
                  </button>
                </div>
              </div>

              <div class="divide-y divide-gray-100 rounded-xl border border-gray-200/70 dark:divide-dark-700 dark:border-dark-700">
                <div
                  v-for="(prize, idx) in draft.lottery.prizes"
                  :key="prize.id"
                  class="flex flex-wrap items-center justify-between gap-3 px-4 py-3 text-xs"
                >
                  <div class="min-w-0">
                    <div class="font-semibold text-gray-900 dark:text-white">{{ prize.name }}</div>
                    <div class="mt-0.5 text-[11px] text-gray-500 dark:text-dark-400">
                      {{ t(`rewards.center.prizeTypes.${prize.type}`) }} ·
                      {{ prize.type === 'bonus_credit' ? `$${prize.amount}` : `×${prize.amount}` }}
                      <span v-if="prize.item_key"> ({{ prize.item_key }})</span>
                    </div>
                  </div>
                  <div class="flex items-center gap-3">
                    <span class="font-mono font-semibold text-gray-700 dark:text-dark-200">{{ prizeProbability(prize).toFixed(2) }}%</span>
                    <input v-model="prize.enabled" type="checkbox" class="h-4 w-4 rounded text-primary-600" />
                    <button
                      type="button"
                      class="rounded-lg border border-gray-200 px-2.5 py-1 text-[11px] font-medium text-gray-700 hover:bg-gray-50 dark:border-dark-600 dark:text-dark-200 dark:hover:bg-dark-700"
                      @click="editingPrizeIdx = idx"
                    >
                      {{ t('rewards.admin.cards.editDrawerTitle') }}
                    </button>
                    <button type="button" class="text-rose-500 hover:underline" @click="draft.lottery.prizes.splice(idx, 1)">×</button>
                  </div>
                </div>
              </div>
            </div>

            <!-- 4. Farm & Mini-Games (Sub-Pills: Farm / Exchange / Minigames) -->
            <div v-else-if="activeTab === 'farm'" class="space-y-4">
              <div class="flex flex-wrap gap-1.5">
                <button
                  v-for="sub in farmSubTabs"
                  :key="sub.key"
                  type="button"
                  class="rounded-full px-3.5 py-1.5 text-xs font-semibold transition-colors"
                  :class="farmSubTab === sub.key ? 'bg-gray-900 text-white dark:bg-white dark:text-gray-900' : 'bg-white text-gray-600 ring-1 ring-gray-200 dark:bg-dark-800 dark:text-dark-300 dark:ring-dark-700'"
                  @click="farmSubTab = sub.key"
                >
                  {{ sub.label }}
                </button>
              </div>

              <section v-if="farmSubTab === 'crops'" class="space-y-4 rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                <div class="grid gap-3.5 sm:grid-cols-3">
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.waterSpeedup') }}</span>
                    <input v-model.number="draft.farm.water_speedup_percent" type="number" min="1" max="80" class="input mt-1 w-full text-xs" />
                  </label>
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.pestLimit') }}</span>
                    <input v-model.number="draft.farm.daily_pest_clear_limit" type="number" min="0" max="50" class="input mt-1 w-full text-xs" />
                  </label>
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.pestCoins') }}</span>
                    <input v-model.number="draft.farm.pest_clear_coins" type="number" min="0" class="input mt-1 w-full text-xs" />
                  </label>
                </div>

                <div class="divide-y divide-gray-100 rounded-xl border border-gray-200/70 dark:divide-dark-700 dark:border-dark-700">
                  <div v-for="(crop, idx) in draft.farm.crops" :key="crop.key" class="flex flex-wrap items-center justify-between gap-3 px-4 py-3 text-xs">
                    <div>
                      <div class="font-semibold text-gray-900 dark:text-white">{{ crop.name }} <span class="font-mono text-[10px] text-gray-400">({{ crop.key }})</span></div>
                      <div class="mt-0.5 text-[11px] text-gray-500">{{ crop.grow_minutes }} min · Cost {{ crop.seed_cost }} → Yield {{ crop.harvest_coins }}</div>
                    </div>
                    <div class="flex items-center gap-3">
                      <input v-model="crop.enabled" type="checkbox" class="h-4 w-4 rounded text-primary-600" />
                      <button type="button" class="rounded-lg border border-gray-200 px-2.5 py-1 text-[11px] font-medium dark:border-dark-600" @click="editingCropIdx = idx">
                        {{ t('rewards.admin.cards.editDrawerTitle') }}
                      </button>
                    </div>
                  </div>
                </div>
              </section>

              <section v-else-if="farmSubTab === 'exchange'" class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                <div class="divide-y divide-gray-100 rounded-xl border border-gray-200/70 dark:divide-dark-700 dark:border-dark-700">
                  <div v-for="(ex, idx) in draft.farm.exchange_items" :key="ex.id" class="flex flex-wrap items-center justify-between gap-3 px-4 py-3 text-xs">
                    <div>
                      <div class="font-semibold text-gray-900 dark:text-white">{{ ex.name }}</div>
                      <div class="mt-0.5 text-[11px] text-gray-500">{{ ex.target_type }} · {{ ex.cost_coins }} 🍊 → {{ ex.reward_amount }} · {{ ex.weekly_limit }}/wk</div>
                    </div>
                    <div class="flex items-center gap-3">
                      <input v-model="ex.enabled" type="checkbox" class="h-4 w-4 rounded text-primary-600" />
                      <button type="button" class="rounded-lg border border-gray-200 px-2.5 py-1 text-[11px] font-medium dark:border-dark-600" @click="editingExchangeIdx = idx">
                        {{ t('rewards.admin.cards.editDrawerTitle') }}
                      </button>
                    </div>
                  </div>
                </div>
              </section>

              <section v-else class="space-y-4 rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                <div class="flex items-center justify-between">
                  <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.sections.minigamesTitle') }}</h2>
                  <label class="flex items-center gap-2 text-xs">
                    <input v-model="draft.minigames.daily_claim_enabled" type="checkbox" class="h-4 w-4 rounded text-primary-600" />
                    <span>{{ t('rewards.admin.sections.minigameDailyEnabled') }}</span>
                  </label>
                </div>
                <div class="grid gap-3.5 sm:grid-cols-3">
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.minigameCoins') }}</span>
                    <input v-model.number="draft.minigames.daily_reward_coins" type="number" min="0" class="input mt-1 w-full text-xs" />
                  </label>
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.minigameDrops') }}</span>
                    <input v-model.number="draft.minigames.daily_reward_water_drops" type="number" min="0" class="input mt-1 w-full text-xs" />
                  </label>
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.minigameCredit') }}</span>
                    <input v-model.number="draft.minigames.daily_reward_bonus_credit" type="number" min="0" step="0.01" class="input mt-1 w-full text-xs" />
                  </label>
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.thresholdTurtle') }}</span>
                    <input v-model.number="draft.minigames.thresholds.turtle_run" type="number" min="1" class="input mt-1 w-full text-xs" />
                  </label>
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.threshold2048') }}</span>
                    <input v-model.number="draft.minigames.thresholds['2048']" type="number" min="2" class="input mt-1 w-full text-xs" />
                  </label>
                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.sections.thresholdMinesweeper') }}</span>
                    <input v-model.number="draft.minigames.thresholds.minesweeper" type="number" min="1" class="input mt-1 w-full text-xs" />
                  </label>
                </div>
              </section>
            </div>

            <!-- 5. Card Collection Config, 75-Card Catalog & Pipeline Monitor -->
            <div v-else-if="activeTab === 'cards'" class="space-y-4">
              <div class="flex flex-wrap gap-1.5">
                <button
                  v-for="sub in cardSubTabs"
                  :key="sub.key"
                  type="button"
                  class="rounded-full px-3.5 py-1.5 text-xs font-semibold transition-colors"
                  :class="cardSubTab === sub.key ? 'bg-gray-900 text-white dark:bg-white dark:text-gray-900' : 'bg-white text-gray-600 ring-1 ring-gray-200 dark:bg-dark-800 dark:text-dark-300 dark:ring-dark-700'"
                  @click="selectCardSubTab(sub.key)"
                >
                  {{ sub.label }}
                </button>
              </div>

              <!-- 5a. Drop Rates & Shard Economy -->
              <template v-if="cardSubTab === 'config' && draft.cards">
                <section class="space-y-4 rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                  <div class="flex flex-wrap items-center justify-between gap-3">
                    <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.cards.apiDropTitle') }}</h2>
                    <label class="flex items-center gap-2 text-xs font-semibold">
                      <input v-model="draft.cards.enabled" type="checkbox" class="h-4 w-4 rounded text-primary-600" />
                      <span>{{ t('rewards.admin.cards.enableCards') }}</span>
                    </label>
                  </div>

                  <label class="block text-xs">
                    <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.cards.assetsBaseUrl') }}</span>
                    <input v-model="draft.cards.card_assets_base_url" type="text" placeholder="https://cdn.example.com/cards" class="input mt-1 w-full text-xs" />
                    <span class="mt-1 block text-[11px] text-gray-400">{{ t('rewards.admin.cards.assetsBaseUrlHint') }}</span>
                  </label>

                  <div class="grid gap-3.5 sm:grid-cols-2 lg:grid-cols-4">
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.cards.holoChance') }}</span>
                      <input :value="toPct(draft.cards.holo_chance)" type="number" min="0" max="100" step="0.5" class="input mt-1 w-full text-xs" @input="draft.cards.holo_chance = fromPct(($event.target as HTMLInputElement).value)" />
                    </label>
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.cards.apiDailyCap') }}</span>
                      <input v-model.number="draft.cards.sources.api_usage.daily_soft_cap" type="number" min="0" max="1000" class="input mt-1 w-full text-xs" />
                    </label>
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.cards.apiMaxChance') }}</span>
                      <input :value="toPct(draft.cards.sources.api_usage.max_chance)" type="number" min="0" max="100" step="0.5" class="input mt-1 w-full text-xs" @input="draft.cards.sources.api_usage.max_chance = fromPct(($event.target as HTMLInputElement).value)" />
                    </label>
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.cards.imageMultiplier') }}</span>
                      <input v-model.number="draft.cards.sources.api_usage.image_multiplier" type="number" min="0" max="10" step="0.1" class="input mt-1 w-full text-xs" />
                    </label>
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.cards.farmDailyCap') }}</span>
                      <input v-model.number="draft.cards.sources.farm_harvest.daily_soft_cap" type="number" min="0" max="1000" class="input mt-1 w-full text-xs" />
                    </label>
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.cards.checkinDailyChance') }}</span>
                      <input :value="toPct(draft.cards.sources.checkin.daily_chance)" type="number" min="0" max="100" step="1" class="input mt-1 w-full text-xs" @input="draft.cards.sources.checkin.daily_chance = fromPct(($event.target as HTMLInputElement).value)" />
                    </label>
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.cards.lotteryChance') }}</span>
                      <input :value="toPct(draft.cards.sources.lottery.chance)" type="number" min="0" max="100" step="1" class="input mt-1 w-full text-xs" @input="draft.cards.sources.lottery.chance = fromPct(($event.target as HTMLInputElement).value)" />
                    </label>
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.admin.cards.minigameChance') }}</span>
                      <input :value="toPct(draft.cards.sources.minigame.chance)" type="number" min="0" max="100" step="1" class="input mt-1 w-full text-xs" @input="draft.cards.sources.minigame.chance = fromPct(($event.target as HTMLInputElement).value)" />
                    </label>
                  </div>
                </section>

                <!-- 5-Tier Weights + Shards + Pack Pricing -->
                <section class="space-y-4 rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                  <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.cards.rarityWeightsTitle') }}</h2>
                  <div class="overflow-x-auto">
                    <table class="w-full min-w-[460px] text-left text-xs">
                      <thead>
                        <tr class="border-b border-gray-100 text-gray-500 dark:border-dark-700">
                          <th class="pb-2">Rarity</th>
                          <th class="pb-2">Weight</th>
                          <th class="pb-2">Salvage 💎</th>
                          <th class="pb-2">Holo Upgrade 💎</th>
                        </tr>
                      </thead>
                      <tbody class="divide-y divide-gray-100 dark:divide-dark-700/60">
                        <tr v-for="r in RARITY_LIST" :key="r">
                          <td class="py-2 font-semibold">{{ t(`rewards.cards.rarity.${r}`) }}</td>
                          <td class="py-2"><input v-model.number="draft.cards.rarity_weights[r]" type="number" min="0" step="0.1" class="input w-24 text-xs" /></td>
                          <td class="py-2"><input v-model.number="draft.cards.salvage_shards[r]" type="number" min="0" class="input w-24 text-xs" /></td>
                          <td class="py-2"><input v-model.number="draft.cards.holo_upgrade_shards[r]" type="number" min="0" class="input w-28 text-xs" /></td>
                        </tr>
                      </tbody>
                    </table>
                  </div>

                  <div class="grid gap-3.5 border-t border-gray-100 pt-4 sm:grid-cols-3 dark:border-dark-700">
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.cards.packAllTitle') }} (💎)</span>
                      <input v-model.number="draft.cards.packs.all.cost_shards" type="number" min="1" class="input mt-1 w-full text-xs" />
                    </label>
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.cards.packSeriesTitle') }} (💎)</span>
                      <input v-model.number="draft.cards.packs.series.cost_shards" type="number" min="1" class="input mt-1 w-full text-xs" />
                    </label>
                    <label class="block text-xs">
                      <span class="font-medium text-gray-700 dark:text-dark-200">{{ t('rewards.cards.packPremiumTitle') }} (💎)</span>
                      <input v-model.number="draft.cards.packs.premium.cost_shards" type="number" min="1" class="input mt-1 w-full text-xs" />
                    </label>
                  </div>
                </section>
              </template>

              <!-- 5b. 75-Card Catalog Management -->
              <section v-else-if="cardSubTab === 'catalog'" class="space-y-4 rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.cards.catalogTitle', { count: cardCatalog.length }) }}</h2>
                  <input v-model="catalogSearch" type="text" placeholder="Search code / name / id..." class="input w-56 text-xs" />
                </div>
                <div class="max-h-[460px] divide-y divide-gray-100 overflow-y-auto rounded-xl border border-gray-200/70 dark:divide-dark-700 dark:border-dark-700">
                  <div v-for="c in filteredCatalog" :key="c.card_id" class="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-xs">
                    <div class="min-w-0">
                      <div class="flex items-center gap-2">
                        <span class="font-mono text-[11px] text-gray-400">{{ c.code }}</span>
                        <span class="font-semibold text-gray-900 dark:text-white">{{ c.name }}</span>
                        <span class="rounded bg-gray-100 px-1.5 py-0.5 text-[10px] uppercase dark:bg-dark-700">{{ c.rarity }}</span>
                        <span v-if="c.has_popout" class="rounded bg-fuchsia-100 px-1.5 py-0.5 text-[10px] font-semibold text-fuchsia-700 dark:bg-fuchsia-900/40 dark:text-fuchsia-300">3D {{ c.popout_mode }}</span>
                      </div>
                      <div class="mt-0.5 truncate text-[11px] text-gray-500">{{ c.series_key }} · holders: {{ c.holders }} · v{{ c.image_version }}</div>
                    </div>
                    <div class="flex items-center gap-2">
                      <span class="rounded-full px-2 py-0.5 text-[10px] font-semibold" :class="c.enabled ? 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300' : 'bg-gray-100 text-gray-500 dark:bg-dark-700'">
                        {{ c.enabled ? 'ON' : 'OFF' }}
                      </span>
                      <button type="button" class="rounded-lg border border-gray-200 px-2.5 py-1 text-[11px] font-medium dark:border-dark-600" @click="openCatalogDrawer(c)">
                        {{ t('rewards.admin.cards.editDrawerTitle') }}
                      </button>
                    </div>
                  </div>
                </div>
              </section>

              <!-- 5c. Pipeline Stats & Manual Card/Shard Grant -->
              <div v-else class="space-y-4">
                <section v-if="cardStats" class="space-y-3 rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                  <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.cards.statsTitle') }}</h2>
                  <div class="grid gap-3 sm:grid-cols-4 text-xs">
                    <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-900/60">
                      <div class="text-gray-500">Queue</div>
                      <div class="mt-1 font-mono text-base font-bold">{{ cardStats.pipeline.queue_len }} / {{ cardStats.pipeline.queue_cap }}</div>
                    </div>
                    <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-900/60">
                      <div class="text-gray-500">Persisted / Dropped</div>
                      <div class="mt-1 font-mono text-base font-bold">{{ cardStats.pipeline.persisted_events }} / {{ cardStats.pipeline.dropped_full + cardStats.pipeline.dropped_breaker }}</div>
                    </div>
                    <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-900/60">
                      <div class="text-gray-500">Collectors / 100%</div>
                      <div class="mt-1 font-mono text-base font-bold">{{ cardStats.collectors.users_with_cards }} / {{ cardStats.collectors.users_completed }}</div>
                    </div>
                    <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-900/60">
                      <div class="text-gray-500">Packs / Holo Today</div>
                      <div class="mt-1 font-mono text-base font-bold">{{ cardStats.today.packs_opened }} / {{ cardStats.today.holo_upgrades }}</div>
                    </div>
                  </div>
                </section>

                <section class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                  <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.cards.grantTitle') }}</h2>
                  <div class="mt-3 grid gap-3 sm:grid-cols-3">
                    <input v-model.number="cardGrantForm.user_id" type="number" min="1" placeholder="User ID" class="input text-xs" />
                    <input v-model="cardGrantForm.card_id" type="text" placeholder="card_id (optional)" class="input text-xs" />
                    <input v-model.number="cardGrantForm.shards" type="number" min="0" placeholder="Shards (optional)" class="input text-xs" />
                    <input v-model.number="cardGrantForm.packs" type="number" min="0" placeholder="Gift Packs (optional)" class="input text-xs" />
                    <input v-model="cardGrantForm.reason" type="text" placeholder="Reason (required)" class="input text-xs" />
                    <div class="flex items-center justify-between gap-2">
                      <label class="flex items-center gap-1.5 text-xs"><input v-model="cardGrantForm.is_holo" type="checkbox" class="h-4 w-4 rounded" /><span>Holo</span></label>
                      <button type="button" class="rounded-xl bg-indigo-600 px-4 py-2 text-xs font-semibold text-white hover:bg-indigo-700 disabled:opacity-45" :disabled="grantingCard || !cardGrantForm.user_id || !cardGrantForm.reason.trim()" @click="handleGrantCard">
                        {{ t('rewards.admin.buckets.grantSubmit') }}
                      </button>
                    </div>
                  </div>
                </section>
              </div>
            </div>

            <!-- 6. Weekly Buckets Monitor & Manual Grant -->
            <div v-else class="space-y-5">
              <!-- Bonus Credit Grants & Rough Cost Estimate -->
              <section class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                <div class="flex flex-wrap items-center justify-between gap-2.5">
                  <div>
                    <h2 class="text-sm font-semibold text-gray-900 dark:text-white">
                      {{ t('rewards.admin.buckets.costSummary.title') }}
                    </h2>
                    <p v-if="bonusCostRangeLabel" class="mt-0.5 text-[11px] text-gray-500 dark:text-dark-400">
                      {{ t('rewards.admin.buckets.costSummary.settledDays', { count: bonusCostLedger?.completed_dates.length || 0, range: bonusCostRangeLabel }) }}
                    </p>
                  </div>
                  <div class="flex items-center gap-1.5">
                    <button
                      type="button"
                      class="rounded-lg px-2.5 py-1 text-xs font-medium transition-colors"
                      :class="bonusCostDays === 7 ? 'bg-primary-600 text-white' : 'border border-gray-200 text-gray-600 hover:bg-gray-50 dark:border-dark-700 dark:text-dark-300 dark:hover:bg-dark-700'"
                      @click="switchBonusCostDays(7)"
                    >
                      {{ t('rewards.admin.buckets.costSummary.range7d') }}
                    </button>
                    <button
                      type="button"
                      class="rounded-lg px-2.5 py-1 text-xs font-medium transition-colors"
                      :class="bonusCostDays === 30 ? 'bg-primary-600 text-white' : 'border border-gray-200 text-gray-600 hover:bg-gray-50 dark:border-dark-700 dark:text-dark-300 dark:hover:bg-dark-700'"
                      @click="switchBonusCostDays(30)"
                    >
                      {{ t('rewards.admin.buckets.costSummary.range30d') }}
                    </button>
                    <button
                      type="button"
                      class="rounded-lg border border-gray-200 px-2.5 py-1 text-xs font-medium text-gray-600 hover:bg-gray-50 disabled:opacity-45 dark:border-dark-700 dark:text-dark-300 dark:hover:bg-dark-700"
                      :disabled="bonusCostLoading"
                      @click="loadBonusCostLedger"
                    >
                      {{ t('rewards.common.refresh') }}
                    </button>
                  </div>
                </div>

                <div v-if="bonusCostLoading && !bonusCostLedger" class="mt-4 h-20 animate-pulse rounded-xl bg-gray-100/80 dark:bg-dark-700/60" />

                <div
                  v-else-if="!bonusCostLedger || bonusCostLedger.completed_dates.length === 0"
                  class="mt-3 rounded-xl bg-gray-50 px-3.5 py-3 text-xs text-gray-500 dark:bg-dark-900/50 dark:text-dark-400"
                >
                  {{ t('rewards.admin.buckets.costSummary.noSettledData') }}
                </div>

                <div v-else class="mt-4 space-y-3.5">
                  <div class="grid gap-3 md:grid-cols-2">
                    <!-- Grants Summary -->
                    <div class="rounded-xl border border-gray-100 bg-gray-50/70 p-3.5 dark:border-dark-700 dark:bg-dark-900/40">
                      <div class="text-[11px] font-medium text-gray-500 dark:text-dark-400">
                        {{ t('rewards.admin.buckets.costSummary.totalGranted') }}
                      </div>
                      <div class="mt-1 font-mono text-lg font-bold text-gray-900 dark:text-white">
                        {{ formatLedgerAmount(bonusGrantsTotal) }}
                      </div>
                      <div v-if="bonusGrantsBySource.length > 0" class="mt-2.5 flex flex-wrap gap-1.5">
                        <span
                          v-for="item in bonusGrantsBySource"
                          :key="item.source"
                          class="rounded-lg bg-white px-2 py-0.5 text-[11px] text-gray-700 ring-1 ring-gray-200/80 dark:bg-dark-800 dark:text-dark-200 dark:ring-dark-700"
                        >
                          {{ formatBonusSourceLabel(item.source) }}: <strong class="font-mono">{{ formatLedgerAmount(item.amount) }}</strong>
                        </span>
                      </div>
                    </div>

                    <!-- Consumed & Rough Cost by Currency -->
                    <div class="rounded-xl border border-gray-100 bg-gray-50/70 p-3.5 dark:border-dark-700 dark:bg-dark-900/40">
                      <div class="text-[11px] font-medium text-gray-500 dark:text-dark-400">
                        {{ t('rewards.admin.buckets.costSummary.consumedAndCost') }}
                      </div>
                      <div v-if="bonusCostLedger.bonus_cost_summary.length === 0" class="mt-2 text-xs text-gray-400 dark:text-dark-400">
                        {{ t('rewards.admin.buckets.costSummary.noConsumption') }}
                      </div>
                      <div v-else class="mt-2 space-y-2.5">
                        <div
                          v-for="row in bonusCostLedger.bonus_cost_summary"
                          :key="row.currency"
                          class="rounded-lg bg-white p-2.5 ring-1 ring-gray-200/80 dark:bg-dark-800 dark:ring-dark-700"
                        >
                          <div class="flex flex-wrap items-baseline justify-between gap-2 text-xs">
                            <span class="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-gray-700 dark:bg-dark-700 dark:text-dark-200">
                              {{ row.currency }}
                            </span>
                            <div class="flex flex-wrap items-center gap-3 text-[11px] text-gray-600 dark:text-dark-300">
                              <span>
                                {{ t('rewards.admin.buckets.costSummary.consumedCredits') }}:
                                <strong class="font-mono text-gray-900 dark:text-white">{{ formatCurrencyAmount(row.bonus_usage_credits, row.currency) }}</strong>
                              </span>
                              <span>
                                {{ t('rewards.admin.buckets.costSummary.estimatedCost') }}:
                                <strong class="font-mono text-amber-600 dark:text-amber-400">{{ formatCurrencyAmount(row.bonus_upstream_cost, row.currency) }}</strong>
                              </span>
                            </div>
                          </div>
                          <div v-if="Object.keys(row.bonus_upstream_cost_by_source || {}).length > 0" class="mt-2 flex flex-wrap gap-1.5">
                            <span
                              v-for="[src, val] in Object.entries(row.bonus_upstream_cost_by_source)"
                              :key="src"
                              class="rounded bg-gray-50 px-1.5 py-0.5 text-[10px] text-gray-600 dark:bg-dark-900/60 dark:text-dark-300"
                            >
                              {{ formatBonusSourceLabel(src) }}: <span class="font-mono">{{ formatCurrencyAmount(val, row.currency) }}</span>
                            </span>
                          </div>
                        </div>
                      </div>
                    </div>
                  </div>
                  <p class="text-[11px] text-gray-400 dark:text-dark-400">
                    {{ t('rewards.admin.buckets.costSummary.disclaimer') }}
                  </p>
                </div>
              </section>

              <section class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.buckets.manualGrantTitle') }}</h2>
                <div class="mt-3 grid gap-3 sm:grid-cols-4">
                  <input v-model.number="grantForm.user_id" type="number" min="1" :placeholder="t('rewards.admin.buckets.grantUserId')" class="input text-xs" />
                  <input v-model.number="grantForm.amount" type="number" min="0.01" step="0.01" :placeholder="t('rewards.admin.buckets.grantAmount')" class="input text-xs" />
                  <input v-model="grantForm.notes" type="text" :placeholder="t('rewards.admin.buckets.grantNotes')" class="input text-xs" />
                  <button type="button" class="rounded-xl bg-emerald-600 px-4 py-2 text-xs font-semibold text-white hover:bg-emerald-700 disabled:opacity-45" :disabled="granting || !grantForm.user_id || grantForm.amount <= 0" @click="handleManualGrant">
                    {{ t('rewards.admin.buckets.grantSubmit') }}
                  </button>
                </div>
              </section>

              <section class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
                <div class="flex flex-wrap items-center gap-2.5">
                  <input v-model="bucketFilter.email" type="text" :placeholder="t('rewards.admin.buckets.searchEmail')" class="input w-48 text-xs" @keyup.enter="loadBuckets(1)" />
                  <input v-model="bucketFilter.bucket_key" type="text" :placeholder="t('rewards.admin.buckets.searchBucket')" class="input w-36 text-xs" @keyup.enter="loadBuckets(1)" />
                  <select v-model="bucketFilter.status" class="input w-32 text-xs" @change="loadBuckets(1)">
                    <option value="">{{ t('rewards.admin.buckets.statusAll') }}</option>
                    <option value="active">{{ t('rewards.admin.buckets.statusActive') }}</option>
                    <option value="consumed">{{ t('rewards.admin.buckets.statusConsumed') }}</option>
                    <option value="expired">{{ t('rewards.admin.buckets.statusExpired') }}</option>
                    <option value="revoked">{{ t('rewards.admin.buckets.statusRevoked') }}</option>
                  </select>
                  <button type="button" class="rounded-xl bg-gray-900 px-3.5 py-2 text-xs font-semibold text-white dark:bg-primary-600" @click="loadBuckets(1)">
                    {{ t('rewards.common.refresh') }}
                  </button>
                </div>
                <div class="mt-4 overflow-x-auto">
                  <table class="w-full min-w-[700px] text-left text-xs">
                    <thead>
                      <tr class="border-b border-gray-100 text-gray-500 dark:border-dark-700 dark:text-dark-400">
                        <th class="pb-2">{{ t('rewards.admin.buckets.columns.user') }}</th>
                        <th class="pb-2">{{ t('rewards.admin.buckets.columns.bucket') }}</th>
                        <th class="pb-2 text-right">{{ t('rewards.admin.buckets.columns.granted') }}</th>
                        <th class="pb-2 text-right">{{ t('rewards.admin.buckets.columns.consumed') }}</th>
                        <th class="pb-2 text-right">{{ t('rewards.admin.buckets.columns.remaining') }}</th>
                        <th class="pb-2">{{ t('rewards.admin.buckets.columns.expires') }}</th>
                        <th class="pb-2">{{ t('rewards.admin.buckets.columns.status') }}</th>
                        <th class="pb-2 text-right">{{ t('rewards.admin.buckets.columns.actions') }}</th>
                      </tr>
                    </thead>
                    <tbody class="divide-y divide-gray-100 dark:divide-dark-700/60">
                      <tr v-for="b in buckets" :key="b.id">
                        <td class="py-2.5"><div class="font-medium text-gray-900 dark:text-white">{{ b.username || `#${b.user_id}` }}</div><div class="text-[11px] text-gray-400">{{ b.user_email }}</div></td>
                        <td class="py-2.5 font-mono text-[11px]">{{ b.bucket_key }}</td>
                        <td class="py-2.5 text-right font-mono">${{ b.granted_amount.toFixed(2) }}</td>
                        <td class="py-2.5 text-right font-mono text-gray-500">${{ b.consumed_amount.toFixed(2) }}</td>
                        <td class="py-2.5 text-right font-mono font-semibold text-emerald-600 dark:text-emerald-400">${{ b.remaining_amount.toFixed(2) }}</td>
                        <td class="py-2.5 font-mono text-[11px] text-gray-500">{{ formatTime(b.expires_at) }}</td>
                        <td class="py-2.5"><span class="rounded-full bg-gray-100 px-2 py-0.5 text-[10px] font-semibold uppercase dark:bg-dark-700">{{ b.status }}</span></td>
                        <td class="py-2.5 text-right">
                          <button v-if="b.status === 'active' && b.remaining_amount > 0" type="button" class="rounded-lg border border-rose-200 px-2.5 py-1 text-[11px] font-medium text-rose-600 hover:bg-rose-50 dark:border-rose-800 dark:text-rose-300" @click="openRevokeDialog(b)">
                            {{ t('rewards.admin.buckets.revokeButton') }}
                          </button>
                        </td>
                      </tr>
                    </tbody>
                  </table>
                </div>
              </section>
            </div>
          </template>
        </div>
      </div>

      <!-- Slide-Over Drawers for Prize / Crop / Exchange / Catalog Item -->
      <Teleport to="body">
        <div
          v-if="editingPrize || editingCrop || editingExchange || editingCatalogCard"
          class="fixed inset-0 z-50 flex justify-end bg-black/45 backdrop-blur-xs"
          @click.self="closeDrawers"
        >
          <div class="flex h-full w-full max-w-md flex-col justify-between overflow-y-auto border-l border-gray-200 bg-white p-6 shadow-2xl dark:border-dark-700 dark:bg-dark-900">
            <div class="space-y-4">
              <div class="flex items-center justify-between">
                <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.cards.editDrawerTitle') }}</h3>
                <button type="button" class="text-sm text-gray-400 hover:text-gray-600" @click="closeDrawers">✕</button>
              </div>

              <!-- Prize Editor -->
              <template v-if="editingPrize">
                <label class="block text-xs"><span class="font-medium">{{ t('rewards.admin.sections.prizeName') }}</span><input v-model="editingPrize.name" class="input mt-1 w-full text-xs" /></label>
                <label class="block text-xs">
                  <span class="font-medium">{{ t('rewards.admin.sections.prizeType') }}</span>
                  <select v-model="editingPrize.type" class="input mt-1 w-full text-xs">
                    <option value="bonus_credit">{{ t('rewards.center.prizeTypes.bonus_credit') }}</option>
                    <option value="farm_coins">{{ t('rewards.center.prizeTypes.farm_coins') }}</option>
                    <option value="water_drops">{{ t('rewards.center.prizeTypes.water_drops') }}</option>
                    <option value="rare_seed">{{ t('rewards.center.prizeTypes.rare_seed') }}</option>
                  </select>
                </label>
                <label class="block text-xs"><span class="font-medium">{{ t('rewards.admin.sections.prizeAmount') }}</span><input v-model.number="editingPrize.amount" type="number" step="0.01" class="input mt-1 w-full text-xs" /></label>
                <label class="block text-xs"><span class="font-medium">{{ t('rewards.admin.sections.prizeWeight') }}</span><input v-model.number="editingPrize.weight" type="number" min="0" class="input mt-1 w-full text-xs" /></label>
                <label class="block text-xs"><span class="font-medium">{{ t('rewards.admin.sections.prizeItemKey') }}</span><input v-model="editingPrize.item_key" placeholder="cache_lotus" class="input mt-1 w-full text-xs" /></label>
              </template>

              <!-- Crop Editor -->
              <template v-else-if="editingCrop">
                <label class="block text-xs"><span class="font-medium">Name</span><input v-model="editingCrop.name" class="input mt-1 w-full text-xs" /></label>
                <label class="block text-xs"><span class="font-medium">Seed Cost</span><input v-model.number="editingCrop.seed_cost" type="number" min="0" class="input mt-1 w-full text-xs" /></label>
                <label class="block text-xs"><span class="font-medium">Grow Minutes</span><input v-model.number="editingCrop.grow_minutes" type="number" min="1" class="input mt-1 w-full text-xs" /></label>
                <label class="block text-xs"><span class="font-medium">Harvest Coins</span><input v-model.number="editingCrop.harvest_coins" type="number" min="1" class="input mt-1 w-full text-xs" /></label>
              </template>

              <!-- Exchange Editor -->
              <template v-else-if="editingExchange">
                <label class="block text-xs"><span class="font-medium">Name</span><input v-model="editingExchange.name" class="input mt-1 w-full text-xs" /></label>
                <label class="block text-xs"><span class="font-medium">Cost Coins</span><input v-model.number="editingExchange.cost_coins" type="number" min="1" class="input mt-1 w-full text-xs" /></label>
                <label class="block text-xs"><span class="font-medium">Reward Amount</span><input v-model.number="editingExchange.reward_amount" type="number" step="0.01" min="0.01" class="input mt-1 w-full text-xs" /></label>
                <label class="block text-xs"><span class="font-medium">Weekly Limit</span><input v-model.number="editingExchange.weekly_limit" type="number" min="1" class="input mt-1 w-full text-xs" /></label>
              </template>

              <!-- Catalog Card Editor -->
              <template v-else-if="editingCatalogCard">
                <div class="rounded-lg bg-gray-50 px-3 py-2 font-mono text-[11px] dark:bg-dark-800">{{ editingCatalogCard.card_id }} · {{ editingCatalogCard.code }}</div>
                <label class="block text-xs"><span class="font-medium">Name</span><input v-model="editingCatalogCard.name" class="input mt-1 w-full text-xs" /></label>
                <label class="block text-xs"><span class="font-medium">Lore</span><textarea v-model="editingCatalogCard.lore" rows="3" class="input mt-1 w-full text-xs" /></label>
                <div class="grid grid-cols-2 gap-3">
                  <label class="block text-xs"><span class="font-medium">Image Version</span><input v-model.number="editingCatalogCard.image_version" type="number" min="1" class="input mt-1 w-full text-xs" /></label>
                  <label class="block text-xs">
                    <span class="font-medium">Popout Mode</span>
                    <select v-model="editingCatalogCard.popout_mode" class="input mt-1 w-full text-xs">
                      <option value="none">none</option>
                      <option value="top">top</option>
                      <option value="right">right</option>
                    </select>
                  </label>
                </div>
                <label class="flex items-center gap-2 text-xs"><input v-model="editingCatalogCard.has_popout" type="checkbox" class="h-4 w-4 rounded" /><span>Enable 3D Popout Foreground</span></label>
                <label class="flex items-center gap-2 text-xs"><input v-model="editingCatalogCard.enabled" type="checkbox" class="h-4 w-4 rounded" /><span>Enabled in Drop Pool</span></label>
                <button type="button" class="w-full rounded-xl bg-primary-600 px-4 py-2 text-xs font-semibold text-white hover:bg-primary-700 disabled:opacity-45" :disabled="savingCatalog" @click="saveCatalogCard">
                  {{ savingCatalog ? t('common.saving') : t('rewards.admin.publishDialog.confirm') }}
                </button>
              </template>
            </div>

            <button v-if="!editingCatalogCard" type="button" class="mt-6 w-full rounded-xl bg-gray-900 px-4 py-2 text-xs font-semibold text-white dark:bg-primary-600" @click="closeDrawers">
              OK
            </button>
          </div>
        </div>
      </Teleport>

      <!-- Publish Diff Review Modal -->
      <Teleport to="body">
        <div v-if="publishModalOpen" class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-sm" @click.self="publishModalOpen = false">
          <div class="w-full max-w-2xl rounded-2xl border border-gray-200 bg-white p-6 shadow-2xl dark:border-dark-700 dark:bg-dark-900">
            <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.publishDialog.title') }}</h3>
            <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">{{ t('rewards.admin.publishDialog.desc') }}</p>
            <div class="mt-4 max-h-72 overflow-y-auto rounded-xl border border-gray-200 dark:border-dark-700">
              <table v-if="diffRows.length > 0" class="w-full text-left text-xs">
                <thead class="bg-gray-50 text-gray-500 dark:bg-dark-800 dark:text-dark-400">
                  <tr>
                    <th class="px-3 py-2 font-medium">{{ t('rewards.admin.publishDialog.fieldCol') }}</th>
                    <th class="px-3 py-2 font-medium">{{ t('rewards.admin.publishDialog.oldCol') }}</th>
                    <th class="px-3 py-2 font-medium">{{ t('rewards.admin.publishDialog.newCol') }}</th>
                  </tr>
                </thead>
                <tbody class="divide-y divide-gray-100 dark:divide-dark-700/60">
                  <tr v-for="row in diffRows" :key="row.path">
                    <td class="px-3 py-2 font-mono text-[11px]">{{ row.path }}</td>
                    <td class="px-3 py-2 font-mono text-[11px] text-gray-500">{{ row.oldVal }}</td>
                    <td class="px-3 py-2 font-mono text-[11px] font-semibold text-primary-600 dark:text-primary-400">{{ row.newVal }}</td>
                  </tr>
                </tbody>
              </table>
              <p v-else class="p-6 text-center text-xs text-gray-400">{{ t('rewards.admin.publishDialog.noChanges') }}</p>
            </div>
            <div class="mt-5 flex justify-end gap-2">
              <button type="button" class="rounded-xl border border-gray-200 px-4 py-2 text-xs font-medium text-gray-700 dark:border-dark-700 dark:text-dark-200" @click="publishModalOpen = false">{{ t('rewards.common.cancel') }}</button>
              <button type="button" class="rounded-xl bg-primary-600 px-4 py-2 text-xs font-semibold text-white hover:bg-primary-700 disabled:opacity-45" :disabled="publishing || diffRows.length === 0" @click="confirmPublish">
                {{ publishing ? t('common.saving') : t('rewards.admin.publishDialog.confirm') }}
              </button>
            </div>
          </div>
        </div>
      </Teleport>

      <!-- Revoke Modal -->
      <Teleport to="body">
        <div v-if="revokeTarget" class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-sm" @click.self="revokeTarget = null">
          <div class="w-full max-w-md rounded-2xl border border-gray-200 bg-white p-6 shadow-2xl dark:border-dark-700 dark:bg-dark-900">
            <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('rewards.admin.buckets.revokePromptTitle') }}</h3>
            <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">{{ revokeTarget.user_email }} · {{ revokeTarget.bucket_key }} · ${{ revokeTarget.remaining_amount.toFixed(2) }}</p>
            <textarea v-model="revokeReason" rows="3" :placeholder="t('rewards.admin.buckets.revokeReasonPlaceholder')" class="input mt-4 w-full text-xs" />
            <div class="mt-4 flex justify-end gap-2">
              <button type="button" class="rounded-xl border border-gray-200 px-4 py-2 text-xs font-medium dark:border-dark-700" @click="revokeTarget = null">{{ t('rewards.common.cancel') }}</button>
              <button type="button" class="rounded-xl bg-rose-600 px-4 py-2 text-xs font-semibold text-white hover:bg-rose-700 disabled:opacity-45" :disabled="!revokeReason.trim() || revoking" @click="confirmRevoke">{{ t('rewards.admin.buckets.revokeButton') }}</button>
            </div>
          </div>
        </div>
      </Teleport>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import { useAppStore } from '@/stores'
import { rewardsAPI } from '@/api/rewards'
import type {
  AdminBonusBucketItem,
  AdminBonusCostLedgerResponse,
  AdminCardCatalogItem,
  AdminCardStatsResponse,
  AdminRewardsStats,
  CardCatalogItem,
  CardRarity,
  RewardLotteryPrizeConfig,
  RewardSystemConfig,
} from '@/types/rewards'

const RARITY_LIST: CardRarity[] = ['common', 'rare', 'epic', 'legendary', 'mythic']
const tierLabels = ['普通', '白银', '黄金', '白金', '钻石', '星耀', '王者']

const { t } = useI18n()
const appStore = useAppStore()

const loading = ref(false)
const publishing = ref(false)
const conflictError = ref(false)
const revision = ref(0)
const captchaStatus = ref<{ configured: boolean; active_provider: string } | null>(null)
const originalConfig = ref<RewardSystemConfig | null>(null)
const draft = ref<RewardSystemConfig | null>(null)
const stats = ref<AdminRewardsStats | null>(null)

const activeTab = ref<'general' | 'checkin' | 'lottery' | 'farm' | 'cards' | 'buckets'>('general')
const farmSubTab = ref<'crops' | 'exchange' | 'minigames'>('crops')
const cardSubTab = ref<'config' | 'catalog' | 'stats'>('config')
const advancedRiskOpen = ref(false)
const publishModalOpen = ref(false)

const editingPrizeIdx = ref<number | null>(null)
const editingCropIdx = ref<number | null>(null)
const editingExchangeIdx = ref<number | null>(null)
const editingCatalogCard = ref<CardCatalogItem | null>(null)
const savingCatalog = ref(false)

const cardCatalog = ref<AdminCardCatalogItem[]>([])
const catalogSearch = ref('')
const cardStats = ref<AdminCardStatsResponse | null>(null)
const cardGrantForm = reactive({ user_id: 0, card_id: '', is_holo: false, shards: 0, packs: 0, reason: '' })
const grantingCard = ref(false)

const buckets = ref<AdminBonusBucketItem[]>([])
const bucketFilter = reactive({ email: '', bucket_key: '', status: '' })
const bonusCostDays = ref<7 | 30>(7)
const bonusCostLoading = ref(false)
const bonusCostLedger = ref<AdminBonusCostLedgerResponse | null>(null)
let bonusCostRequestSeq = 0
const grantForm = reactive({ user_id: 0, amount: 0.5, notes: '' })
const granting = ref(false)
const revokeTarget = ref<AdminBonusBucketItem | null>(null)
const revokeReason = ref('')
const revoking = ref(false)

const navItems = computed(() => [
  { key: 'general' as const, icon: '🛡️', label: t('rewards.admin.tabs.general'), enabled: draft.value?.enabled },
  { key: 'checkin' as const, icon: '📅', label: t('rewards.admin.tabs.checkin'), enabled: draft.value?.checkin_enabled },
  { key: 'lottery' as const, icon: '🎁', label: t('rewards.admin.tabs.lottery'), enabled: draft.value?.lottery_enabled },
  { key: 'farm' as const, icon: '🌱', label: t('rewards.admin.tabs.farm'), enabled: draft.value?.farm_enabled },
  { key: 'cards' as const, icon: '✦', label: t('rewards.admin.cards.tabLabel'), enabled: draft.value?.cards?.enabled },
  { key: 'buckets' as const, icon: '📒', label: t('rewards.admin.tabs.buckets') },
])

const farmSubTabs = computed(() => [
  { key: 'crops' as const, label: t('rewards.admin.sections.cropsTitle') },
  { key: 'exchange' as const, label: t('rewards.admin.sections.exchangeTitle') },
  { key: 'minigames' as const, label: t('rewards.admin.sections.minigamesTitle') },
])

const cardSubTabs = computed(() => [
  { key: 'config' as const, label: t('rewards.admin.cards.apiDropTitle') },
  { key: 'catalog' as const, label: t('rewards.admin.cards.catalogTitle', { count: cardCatalog.value.length || 75 }) },
  { key: 'stats' as const, label: t('rewards.admin.cards.statsTitle') },
])

const editingPrize = computed(() =>
  editingPrizeIdx.value !== null && draft.value ? draft.value.lottery.prizes[editingPrizeIdx.value] || null : null,
)
const editingCrop = computed(() =>
  editingCropIdx.value !== null && draft.value ? draft.value.farm.crops[editingCropIdx.value] || null : null,
)
const editingExchange = computed(() =>
  editingExchangeIdx.value !== null && draft.value ? draft.value.farm.exchange_items[editingExchangeIdx.value] || null : null,
)

const filteredCatalog = computed(() => {
  const q = catalogSearch.value.trim().toLowerCase()
  if (!q) return cardCatalog.value
  return cardCatalog.value.filter(
    (c) =>
      c.card_id.toLowerCase().includes(q) ||
      c.code.toLowerCase().includes(q) ||
      c.name.toLowerCase().includes(q) ||
      c.series_key.toLowerCase().includes(q),
  )
})

const budgetPercent = computed(() => {
  if (!stats.value || stats.value.daily_global_credit_budget <= 0) return 0
  return Math.min(100, Math.round((stats.value.today_issued_credit / stats.value.daily_global_credit_budget) * 100))
})

const bonusGrantsBySource = computed(() => {
  const totals = new Map<string, number>()
  for (const item of bonusCostLedger.value?.global_reward_grants || []) {
    const val = Number.parseFloat(item.granted_credits)
    if (!Number.isFinite(val)) continue
    totals.set(item.source_type, (totals.get(item.source_type) || 0) + val)
  }
  return Array.from(totals.entries())
    .map(([source, amount]) => ({ source, amount }))
    .sort((a, b) => b.amount - a.amount)
})

const bonusGrantsTotal = computed(() => bonusGrantsBySource.value.reduce((sum, item) => sum + item.amount, 0))

const bonusCostRangeLabel = computed(() => {
  const dates = bonusCostLedger.value?.completed_dates || []
  if (dates.length === 0) return ''
  const newest = dates[0]
  const oldest = dates[dates.length - 1]
  return oldest === newest ? newest : `${oldest} ~ ${newest}`
})

function formatShanghaiDate(ms: number): string {
  const parts = new Intl.DateTimeFormat('en-CA', {
    timeZone: 'Asia/Shanghai',
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  }).formatToParts(new Date(ms))
  const get = (type: string) => parts.find((p) => p.type === type)?.value || '00'
  return `${get('year')}-${get('month')}-${get('day')}`
}

function formatLedgerAmount(val: number | string): string {
  const n = typeof val === 'number' ? val : Number.parseFloat(val)
  return Number.isFinite(n) ? n.toFixed(2) : '0.00'
}

function formatCurrencyAmount(val: number | string, currency: string): string {
  const symbol = currency === 'CNY' ? '¥' : '$'
  return `${symbol}${formatLedgerAmount(val)}`
}

function formatBonusSourceLabel(source: string): string {
  const key = `rewards.admin.buckets.costSummary.sources.${source}`
  const translated = t(key)
  return translated === key ? source : translated
}

const lotteryEnabledTotalWeight = computed(() =>
  (draft.value?.lottery.prizes || []).reduce((acc, p) => acc + (p.enabled && p.weight > 0 ? p.weight : 0), 0),
)

const lotteryExpectedCreditCost = computed(() => {
  const totalW = lotteryEnabledTotalWeight.value
  if (totalW <= 0) return 0
  return (draft.value?.lottery.prizes || []).reduce((acc, p) => {
    if (!p.enabled || p.weight <= 0 || p.type !== 'bonus_credit') return acc
    return acc + (p.weight / totalW) * p.amount
  }, 0)
})

function prizeProbability(prize: RewardLotteryPrizeConfig): number {
  if (!prize.enabled || prize.weight <= 0 || lotteryEnabledTotalWeight.value <= 0) return 0
  return (prize.weight / lotteryEnabledTotalWeight.value) * 100
}

function toPct(val: number): number {
  return Number(((val || 0) * 100).toFixed(2))
}

function fromPct(raw: string): number {
  const n = Number(raw)
  if (!Number.isFinite(n)) return 0
  return Math.max(0, Math.min(1, Number((n / 100).toFixed(4))))
}

function cloneConfig(cfg: RewardSystemConfig): RewardSystemConfig {
  const cloned = JSON.parse(JSON.stringify(cfg)) as RewardSystemConfig
  if (!cloned.bonus_policy.ledger_retention_days) {
    cloned.bonus_policy.ledger_retention_days = 30
  }
  if (!cloned.checkin.daily_bonus_mode) {
    cloned.checkin.daily_bonus_mode = cloned.checkin.daily_bonus_items?.length ? 'random_one' : 'disabled'
  }
  if (!Array.isArray(cloned.checkin.daily_bonus_items)) {
    cloned.checkin.daily_bonus_items = []
  }
  return cloned
}

function addDailyBonusItemRow() {
  if (!draft.value) return
  if (!Array.isArray(draft.value.checkin.daily_bonus_items)) {
    draft.value.checkin.daily_bonus_items = []
  }
  draft.value.checkin.daily_bonus_items.push({
    id: `bonus_${Date.now().toString(36)}`,
    name: '图鉴星屑',
    type: 'card_shards',
    amount: 8,
    weight: 20,
    enabled: true,
  })
}

function flattenDiff(a: unknown, b: unknown, prefix = ''): Array<{ path: string; oldVal: string; newVal: string }> {
  if (a === b) return []
  if (typeof a !== 'object' || typeof b !== 'object' || a === null || b === null || Array.isArray(a) || Array.isArray(b)) {
    if (JSON.stringify(a) === JSON.stringify(b)) return []
    return [{ path: prefix || 'config', oldVal: JSON.stringify(a), newVal: JSON.stringify(b) }]
  }
  const keys = new Set([...Object.keys(a as Record<string, unknown>), ...Object.keys(b as Record<string, unknown>)])
  const diffs: Array<{ path: string; oldVal: string; newVal: string }> = []
  for (const k of keys) {
    const nextPath = prefix ? `${prefix}.${k}` : k
    diffs.push(...flattenDiff((a as Record<string, unknown>)[k], (b as Record<string, unknown>)[k], nextPath))
  }
  return diffs
}

const diffRows = computed(() => (!originalConfig.value || !draft.value ? [] : flattenDiff(originalConfig.value, draft.value)))
const hasUnsavedChanges = computed(() => diffRows.value.length > 0)

function applyPreset(preset: 'conservative' | 'balanced' | 'festival') {
  if (!draft.value) return
  if (preset === 'conservative') {
    draft.value.anti_abuse.daily_global_credit_budget = 250
    draft.value.anti_abuse.max_active_bonus_balance = 8
    draft.value.checkin.min_credit = 0.2
    draft.value.checkin.max_credit = 0.5
    draft.value.checkin.streak_bonus_credit = 0.5
  } else if (preset === 'balanced') {
    draft.value.anti_abuse.daily_global_credit_budget = 500
    draft.value.anti_abuse.max_active_bonus_balance = 15
    draft.value.checkin.min_credit = 0.3
    draft.value.checkin.max_credit = 1.0
    draft.value.checkin.streak_bonus_credit = 1.0
  } else {
    draft.value.anti_abuse.daily_global_credit_budget = 1000
    draft.value.anti_abuse.max_active_bonus_balance = 25
    draft.value.checkin.min_credit = 0.5
    draft.value.checkin.max_credit = 1.5
    draft.value.checkin.streak_bonus_credit = 2.0
  }
}

function setMultiplierPercent(index: number, raw: string) {
  if (!draft.value) return
  const pct = Number(raw)
  if (!Number.isFinite(pct)) return
  draft.value.checkin.level_multipliers_bps[index] = Math.round(pct * 100)
}

function addPrizeRow() {
  if (!draft.value) return
  draft.value.lottery.prizes.push({
    id: `prize_${Date.now().toString(36)}`,
    name: '新奖项',
    type: 'bonus_credit',
    amount: 0.1,
    weight: 10,
    enabled: true,
  })
  editingPrizeIdx.value = draft.value.lottery.prizes.length - 1
}

function closeDrawers() {
  editingPrizeIdx.value = null
  editingCropIdx.value = null
  editingExchangeIdx.value = null
  editingCatalogCard.value = null
}

function openCatalogDrawer(item: AdminCardCatalogItem) {
  editingCatalogCard.value = {
    card_id: item.card_id,
    series_key: item.series_key,
    code: item.code,
    name: item.name,
    rarity: item.rarity,
    lore: item.lore,
    sources: [...item.sources],
    image_key: item.image_key,
    image_version: item.image_version,
    popout_mode: item.popout_mode,
    has_popout: item.has_popout,
    sort_order: item.sort_order,
    enabled: item.enabled,
  }
}

async function saveCatalogCard() {
  if (!editingCatalogCard.value) return
  if (!editingCatalogCard.value.has_popout) {
    editingCatalogCard.value.popout_mode = 'none'
  }
  savingCatalog.value = true
  try {
    const res = await rewardsAPI.updateAdminCard(editingCatalogCard.value.card_id, revision.value, editingCatalogCard.value)
    revision.value = res.revision
    editingCatalogCard.value = null
    await loadCardCatalog()
    appStore.showSuccess(t('rewards.admin.publishDialog.publishSuccess', { revision: res.revision }))
  } catch (err: any) {
    if (err?.status === 409 || err?.response?.status === 409) {
      conflictError.value = true
    } else {
      appStore.showError(err?.message || t('common.unknownError'))
    }
  } finally {
    savingCatalog.value = false
  }
}

function discardDraft() {
  if (originalConfig.value) {
    draft.value = cloneConfig(originalConfig.value)
    conflictError.value = false
  }
}

function openPublishReview() {
  publishModalOpen.value = true
}

async function confirmPublish() {
  if (!draft.value || publishing.value) return
  publishing.value = true
  conflictError.value = false
  try {
    const res = await rewardsAPI.publishAdminConfig(revision.value, draft.value)
    revision.value = res.revision
    captchaStatus.value = res.captcha_status
    originalConfig.value = cloneConfig(res.config)
    draft.value = cloneConfig(res.config)
    publishModalOpen.value = false
    appStore.showSuccess(t('rewards.admin.publishDialog.publishSuccess', { revision: res.revision }))
  } catch (err: any) {
    if (err?.status === 409 || err?.response?.status === 409) {
      conflictError.value = true
      publishModalOpen.value = false
    } else {
      appStore.showError(err?.message || t('common.unknownError'))
    }
  } finally {
    publishing.value = false
  }
}

function selectTab(key: typeof activeTab.value) {
  activeTab.value = key
  if (key === 'buckets') {
    if (buckets.value.length === 0) {
      void loadBuckets(1)
    }
    if (!bonusCostLedger.value && !bonusCostLoading.value) {
      void loadBonusCostLedger()
    }
  }
  if (key === 'cards' && cardSubTab.value === 'catalog' && cardCatalog.value.length === 0) {
    void loadCardCatalog()
  }
}

function switchBonusCostDays(days: 7 | 30) {
  if (bonusCostDays.value === days && bonusCostLedger.value) return
  bonusCostDays.value = days
  void loadBonusCostLedger()
}

async function loadBonusCostLedger() {
  const seq = ++bonusCostRequestSeq
  bonusCostLoading.value = true
  try {
    let res: AdminBonusCostLedgerResponse
    if (bonusCostDays.value === 7) {
      res = await rewardsAPI.getAdminBonusCostLedger()
    } else {
      // 对齐后端 FinanceLedgerLatestCompletedDay: today(now - 1h) - 1d
      const latestCompletedMs = Date.now() - 25 * 60 * 60 * 1000
      const fromMs = latestCompletedMs - 29 * 24 * 60 * 60 * 1000
      res = await rewardsAPI.getAdminBonusCostLedger({
        from: formatShanghaiDate(fromMs),
        to: formatShanghaiDate(latestCompletedMs),
      })
    }
    if (seq === bonusCostRequestSeq) {
      bonusCostLedger.value = res
    }
  } catch (err: any) {
    if (seq === bonusCostRequestSeq) {
      appStore.showError(err?.message || t('common.unknownError'))
    }
  } finally {
    if (seq === bonusCostRequestSeq) {
      bonusCostLoading.value = false
    }
  }
}

function selectCardSubTab(key: typeof cardSubTab.value) {
  cardSubTab.value = key
  if (key === 'catalog' && cardCatalog.value.length === 0) void loadCardCatalog()
  if (key === 'stats') void loadCardStats()
}

async function loadCardCatalog() {
  try {
    const res = await rewardsAPI.getAdminCardCatalog()
    cardCatalog.value = res.items || []
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  }
}

async function loadCardStats() {
  try {
    cardStats.value = await rewardsAPI.getAdminCardStats()
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  }
}

async function handleGrantCard() {
  if (!cardGrantForm.user_id || !cardGrantForm.reason.trim()) return
  grantingCard.value = true
  try {
    await rewardsAPI.grantAdminCards({
      user_id: cardGrantForm.user_id,
      card_id: cardGrantForm.card_id.trim() || undefined,
      is_holo: cardGrantForm.card_id.trim() ? cardGrantForm.is_holo : undefined,
      shards: cardGrantForm.shards > 0 ? cardGrantForm.shards : undefined,
      packs: cardGrantForm.packs > 0 ? cardGrantForm.packs : undefined,
      reason: cardGrantForm.reason.trim(),
    })
    appStore.showSuccess(t('rewards.admin.cards.grantSuccess'))
    cardGrantForm.card_id = ''
    cardGrantForm.shards = 0
    cardGrantForm.packs = 0
    cardGrantForm.reason = ''
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  } finally {
    grantingCard.value = false
  }
}

async function loadBuckets(page = 1) {
  try {
    const res = await rewardsAPI.getAdminBuckets({
      page,
      page_size: 20,
      email: bucketFilter.email.trim() || undefined,
      bucket_key: bucketFilter.bucket_key.trim() || undefined,
      status: bucketFilter.status || undefined,
    })
    buckets.value = res.items || []
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  }
}

async function handleManualGrant() {
  if (!grantForm.user_id || grantForm.amount <= 0) return
  granting.value = true
  try {
    await rewardsAPI.grantAdminBonus({
      user_id: grantForm.user_id,
      amount: grantForm.amount,
      notes: grantForm.notes.trim() || 'Admin manual grant',
    })
    appStore.showSuccess(t('rewards.admin.buckets.grantSuccess'))
    grantForm.notes = ''
    await Promise.all([loadBuckets(1), rewardsAPI.getAdminStats().then((s) => { stats.value = s })])
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  } finally {
    granting.value = false
  }
}

function openRevokeDialog(bucket: AdminBonusBucketItem) {
  revokeTarget.value = bucket
  revokeReason.value = ''
}

async function confirmRevoke() {
  if (!revokeTarget.value || !revokeReason.value.trim()) return
  revoking.value = true
  try {
    await rewardsAPI.revokeAdminBucket(revokeTarget.value.id, revokeReason.value.trim())
    appStore.showSuccess(t('rewards.admin.buckets.revokeSuccess'))
    revokeTarget.value = null
    await Promise.all([loadBuckets(1), rewardsAPI.getAdminStats().then((s) => { stats.value = s })])
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  } finally {
    revoking.value = false
  }
}

function formatTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

async function loadAll() {
  loading.value = true
  conflictError.value = false
  try {
    const [cfgRes, statsRes] = await Promise.all([rewardsAPI.getAdminConfig(), rewardsAPI.getAdminStats()])
    revision.value = cfgRes.revision
    captchaStatus.value = cfgRes.captcha_status
    originalConfig.value = cloneConfig(cfgRes.config)
    draft.value = cloneConfig(cfgRes.config)
    stats.value = statsRes
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  void loadAll()
})
</script>
