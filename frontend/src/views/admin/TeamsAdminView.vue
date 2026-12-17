<template>
  <AppLayout>
    <div class="mx-auto max-w-7xl space-y-6">
      <div class="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 class="text-xl font-semibold text-gray-900 dark:text-white">{{ t('team.admin.title') }}</h1>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('team.admin.subtitle') }}</p>
        </div>
        <button
          v-if="adminTab === 'teams'"
          type="button"
          class="btn btn-secondary btn-sm"
          :disabled="loading"
          @click="loadTeams"
        >
          {{ t('team.common.refresh') }}
        </button>
      </div>

      <!-- Admin Sub-Navigation Tabs -->
      <div class="border-b border-gray-200 dark:border-dark-700">
        <nav class="-mb-px flex gap-2" aria-label="Team Admin Tabs">
          <button
            type="button"
            class="border-b-2 px-4 py-2.5 text-sm font-medium transition"
            :class="adminTab === 'teams'
              ? 'border-primary-600 text-primary-600 dark:border-primary-400 dark:text-primary-400'
              : 'border-transparent text-gray-500 hover:border-gray-300 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200'"
            data-test="admin-tab-teams"
            @click="adminTab = 'teams'"
          >
            {{ t('team.admin.tabTeams') }}
          </button>
          <button
            type="button"
            class="border-b-2 px-4 py-2.5 text-sm font-medium transition"
            :class="adminTab === 'redeem_codes'
              ? 'border-primary-600 text-primary-600 dark:border-primary-400 dark:text-primary-400'
              : 'border-transparent text-gray-500 hover:border-gray-300 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200'"
            data-test="admin-tab-redeem-codes"
            @click="adminTab = 'redeem_codes'"
          >
            {{ t('team.admin.tabRedeemCodes') }}
          </button>
        </nav>
      </div>

      <!-- Enterprise Redeem Codes Panel -->
      <AdminTeamRedeemCodesPanel v-if="adminTab === 'redeem_codes'" />

      <!-- Teams Table -->
      <div v-else class="rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
        <div class="overflow-x-auto">
          <table class="min-w-full divide-y divide-gray-100 text-sm dark:divide-dark-700">
            <thead class="bg-gray-50/70 text-left text-xs font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
              <tr>
                <th class="px-5 py-3">团队</th>
                <th class="px-4 py-3">Owner UID</th>
                <th class="px-4 py-3">{{ t('team.common.status') }}</th>
                <th class="px-4 py-3">{{ t('team.admin.billingModeCol') }}</th>
                <th class="px-4 py-3">钱包余额</th>
                <th class="px-4 py-3">分组与倍率</th>
                <th class="px-5 py-3 text-right">{{ t('team.common.actions') }}</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
              <tr v-if="loading">
                <td colspan="7" class="px-5 py-8 text-center text-xs text-gray-400">{{ t('common.loading') }}</td>
              </tr>
              <tr v-else-if="teams.length === 0">
                <td colspan="7" class="px-5 py-8 text-center text-xs text-gray-400">{{ t('team.admin.teamListEmpty') }}</td>
              </tr>
              <tr v-for="team in teams" :key="team.id" class="hover:bg-gray-50/60 dark:hover:bg-dark-700/30">
                <td class="px-5 py-3.5">
                  <p class="font-medium text-gray-900 dark:text-white">{{ team.name }}</p>
                  <p class="text-xs font-mono text-gray-500 dark:text-gray-400">#{{ team.id }}<template v-if="team.slug"> · {{ team.slug }}</template></p>
                </td>
                <td class="px-4 py-3.5 font-mono text-xs text-gray-600 dark:text-gray-300">#{{ team.owner_user_id }}</td>
                <td class="px-4 py-3.5">
                  <span
                    class="inline-flex whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-medium"
                    :class="team.status === 'active'
                      ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300'
                      : team.status === 'suspended'
                        ? 'bg-amber-50 text-amber-700 dark:bg-amber-950/40 dark:text-amber-300'
                        : 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-gray-400'"
                  >
                    {{ t(`team.status.${team.status}`) }}
                  </span>
                </td>
                <td class="px-4 py-3.5 text-xs">
                  <span
                    class="inline-flex whitespace-nowrap rounded-md px-2 py-0.5 font-medium"
                    :class="team.billing_mode === 'seat_subscription'
                      ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-950/40 dark:text-indigo-300'
                      : 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'"
                  >
                    {{ team.billing_mode === 'seat_subscription' ? t('team.subscription.badgeSeatMode') : t('team.subscription.badgeBalanceMode') }}
                  </span>
                  <div v-if="team.subscription_summary?.active_cycle_id" class="mt-1 text-[11px] tabular-nums text-gray-500 dark:text-gray-400">
                    {{ team.subscription_summary.assigned_seat_count }}/{{ team.subscription_summary.seat_count }} 席 ·
                    {{ t('team.subscription.expiresPrefix') }} {{ formatDateTime(team.subscription_summary.expires_at) }}
                  </div>
                  <div v-else-if="team.billing_mode === 'seat_subscription'" class="mt-1 text-[11px] text-amber-600 dark:text-amber-400">
                    {{ t('team.subscription.pendingActivationTitle') }}
                  </div>
                </td>
                <td class="px-4 py-3.5 text-xs tabular-nums">
                  <div class="font-semibold text-gray-900 dark:text-white">
                    ${{ formatCredit(team.balance) }}
                  </div>
                  <div v-if="(team.frozen_balance ?? 0) > 0" class="mt-0.5 text-gray-400">
                    冻结: ${{ formatCredit(team.frozen_balance) }}
                  </div>
                </td>
                <td class="px-4 py-3.5 text-xs">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <span class="inline-flex whitespace-nowrap rounded-md bg-emerald-50 px-2 py-0.5 font-medium text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300">
                      {{ t('team.admin.publicGroupsOpenTag') }}
                    </span>
                    <span
                      v-if="team.group_rate_factor != null"
                      :data-test="`team-global-factor-badge-${team.id}`"
                      class="inline-flex whitespace-nowrap rounded-md bg-indigo-50 px-2 py-0.5 font-medium text-indigo-700 dark:bg-indigo-950/40 dark:text-indigo-300"
                    >
                      {{ t('team.admin.globalFactorBadge', { factor: team.group_rate_factor }) }}
                    </span>
                    <span
                      v-if="customRateCount(team) > 0"
                      class="inline-flex whitespace-nowrap rounded-md bg-primary-50 px-2 py-0.5 font-medium text-primary-700 dark:bg-primary-950/40 dark:text-primary-300"
                    >
                      {{ t('team.admin.customRateCount', { count: customRateCount(team) }) }}
                    </span>
                    <span
                      v-if="(team.exclusive_group_ids?.length ?? 0) > 0"
                      class="inline-flex whitespace-nowrap rounded-md bg-purple-50 px-2 py-0.5 font-medium text-purple-700 dark:bg-purple-950/40 dark:text-purple-300"
                    >
                      {{ t('team.admin.exclusiveGroupCount', { count: team.exclusive_group_ids?.length ?? 0 }) }}
                    </span>
                  </div>
                  <div class="mt-1 text-[11px] tabular-nums text-gray-400">
                    并发 {{ team.effective_concurrency ?? team.concurrency ?? '—' }}
                    <span v-if="team.membership_level"> (Lv.{{ team.membership_level }})</span>
                    · RPM {{ team.rpm_limit || t('team.common.unlimited') }}
                    · 声纹 {{ team.membership_max_custom_voices ?? 0 }}
                  </div>
                </td>
                <td class="px-5 py-3.5 text-right">
                  <div class="inline-flex flex-wrap justify-end gap-1.5">
                    <button
                      type="button"
                      class="btn btn-secondary btn-xs"
                      :data-test="`admin-team-sub-btn-${team.id}`"
                      @click="subscriptionTeam = team"
                    >
                      {{ t('team.admin.subscriptionBtn') }}
                    </button>
                    <button
                      v-if="team.status !== 'archived'"
                      type="button"
                      class="btn btn-secondary btn-xs"
                      :data-test="`admin-team-quotas-btn-${team.id}`"
                      @click="openQuotasModal(team)"
                    >
                      配额/并发
                    </button>
                    <button
                      v-if="team.status !== 'archived'"
                      type="button"
                      class="btn btn-primary btn-xs"
                      @click="openAdjustModal(team)"
                    >
                      {{ t('team.admin.adjustWalletBtn') }}
                    </button>
                    <button
                      v-if="team.status !== 'archived'"
                      type="button"
                      class="btn btn-secondary btn-xs"
                      @click="openGroupsModal(team)"
                    >
                      {{ t('team.admin.allowedGroupsBtn') }}
                    </button>
                    <button type="button" class="btn btn-secondary btn-xs" @click="openWalletDrawer(team)">
                      流水
                    </button>
                    <button
                      v-if="team.status !== 'archived'"
                      type="button"
                      class="btn btn-secondary btn-xs"
                      @click="openStatusModal(team)"
                    >
                      {{ t('team.admin.statusBtn') }}
                    </button>
                    <button
                      v-if="team.can_delete"
                      type="button"
                      class="btn btn-xs border border-red-300 bg-red-50 text-red-700 hover:bg-red-100 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300"
                      @click="deleteTeamTarget = team"
                    >
                      {{ t('team.admin.deleteBtn') }}
                    </button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- Team Balance Deposit / Deduct Modal (Aligned with UserBalanceModal) -->
      <BaseDialog :show="!!adjustTeam" :title="t('team.admin.adjustTitle')" width="normal" @close="adjustTeam = null">
        <form v-if="adjustTeam" id="admin-team-adjust-form" class="space-y-4" @submit.prevent="submitAdjust">
          <div class="flex items-center gap-3 rounded-xl bg-gray-50 p-4 dark:bg-dark-900/60">
            <div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-primary-100 text-base font-semibold text-primary-700 dark:bg-primary-950/60 dark:text-primary-300">
              {{ Array.from(adjustTeam.name)[0]?.toUpperCase() || 'T' }}
            </div>
            <div class="min-w-0 flex-1">
              <p class="truncate font-medium text-gray-900 dark:text-white">{{ adjustTeam.name }}</p>
              <p class="mt-0.5 text-xs tabular-nums text-gray-500 dark:text-gray-400">
                当前余额: ${{ formatCredit(currentAdjustBalance) }}
                <span v-if="(adjustWalletSnapshot?.frozen_balance ?? adjustTeam.frozen_balance ?? 0) > 0">
                  · 冻结: ${{ formatCredit(adjustWalletSnapshot?.frozen_balance ?? adjustTeam.frozen_balance) }}
                </span>
              </p>
            </div>
          </div>

          <!-- Deposit / Deduct Switch -->
          <div class="inline-flex rounded-lg border border-gray-200 bg-gray-50 p-0.5 text-xs dark:border-dark-600 dark:bg-dark-900/60">
            <button
              type="button"
              class="rounded-md px-3.5 py-1.5 font-medium transition"
              :class="adjustForm.mode === 'deposit'
                ? 'bg-emerald-600 text-white shadow-sm'
                : 'text-gray-600 hover:text-gray-900 dark:text-gray-300 dark:hover:text-white'"
              @click="setAdjustMode('deposit')"
            >
              {{ t('team.admin.modeDeposit') }}
            </button>
            <button
              type="button"
              class="rounded-md px-3.5 py-1.5 font-medium transition"
              :class="adjustForm.mode === 'deduct'
                ? 'bg-red-600 text-white shadow-sm'
                : 'text-gray-600 hover:text-gray-900 dark:text-gray-300 dark:hover:text-white'"
              @click="setAdjustMode('deduct')"
            >
              {{ t('team.admin.modeDeduct') }}
            </button>
          </div>

          <!-- Quick Presets (Deposit only) -->
          <div v-if="adjustForm.mode === 'deposit'" class="flex flex-wrap gap-1.5">
            <button
              v-for="preset in [500, 1000, 2000, 5000]"
              :key="preset"
              type="button"
              class="rounded-lg border border-gray-200 px-2.5 py-1 text-xs font-medium tabular-nums transition hover:border-primary-500 hover:text-primary-600 dark:border-dark-600"
              @click="applyAdjustPreset(preset)"
            >
              +${{ preset }}
            </button>
          </div>

          <div>
            <label class="input-label">
              {{ adjustForm.mode === 'deposit' ? t('team.admin.adjustAmount') : t('team.admin.deductAmount') }}
            </label>
            <div class="relative mt-1">
              <div class="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 font-medium text-gray-500">$</div>
              <input
                v-model.number="adjustForm.amount"
                type="number"
                step="0.01"
                min="0.01"
                required
                class="input w-full pl-8"
                @input="regenerateAdjustIdem"
              />
            </div>
          </div>

          <div
            v-if="adjustForm.amount > 0"
            class="rounded-xl border border-blue-200 bg-blue-50/80 px-4 py-3 dark:border-blue-800/70 dark:bg-blue-950/40"
          >
            <div class="flex items-center justify-between text-sm">
              <span class="text-gray-700 dark:text-gray-300">{{ t('team.admin.newBalancePreview') }}:</span>
              <span class="font-bold tabular-nums text-gray-900 dark:text-white">
                ${{ formatCredit(estimatedNewBalance) }}
              </span>
            </div>
          </div>

          <div>
            <label class="input-label">{{ t('team.admin.adjustReason') }}</label>
            <input
              v-model.trim="adjustForm.reason"
              required
              maxlength="240"
              class="input mt-1 w-full"
              :placeholder="t('team.admin.adjustReasonPlaceholder')"
            />
          </div>

          <details v-if="adjustForm.mode === 'deposit'" class="rounded-lg border border-gray-200/80 px-3 py-2 text-xs dark:border-dark-600">
            <summary class="cursor-pointer font-medium text-gray-500 dark:text-gray-400">
              {{ t('team.admin.adjustOptionalAccounting') }}
            </summary>
            <div class="mt-3 grid gap-3 sm:grid-cols-2">
              <div>
                <label class="input-label">{{ t('team.admin.adjustPaidNote') }}</label>
                <input v-model.number="adjustForm.paid_amount" type="number" step="0.01" min="0" class="input mt-1 w-full" />
              </div>
              <div>
                <label class="input-label">{{ t('team.admin.adjustBonusNote') }}</label>
                <input v-model.number="adjustForm.bonus_amount" type="number" step="0.01" min="0" class="input mt-1 w-full" />
              </div>
            </div>
          </details>
        </form>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="adjustTeam = null">{{ t('team.common.cancel') }}</button>
            <button
              type="submit"
              form="admin-team-adjust-form"
              class="btn"
              :class="adjustForm.mode === 'deposit' ? 'bg-emerald-600 text-white hover:bg-emerald-700' : 'bg-red-600 text-white hover:bg-red-700'"
              :disabled="submittingAdjust || !(adjustForm.amount > 0) || !adjustForm.reason"
            >
              {{ submittingAdjust ? t('team.common.saving') : t('team.common.confirm') }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <!-- Group Rate Multipliers & Optional Exclusive Grants Modal (Aligned with UserAllowedGroupsModal) -->
      <BaseDialog :show="!!groupsTeam" :title="t('team.admin.allowedGroupsTitle')" width="wide" @close="groupsTeam = null">
        <div v-if="groupsTeam" class="space-y-5">
          <div class="flex items-center gap-3 rounded-xl bg-gradient-to-r from-primary-50 to-indigo-50 p-4 dark:from-primary-950/30 dark:to-indigo-950/20">
            <div class="flex h-11 w-11 shrink-0 items-center justify-center rounded-xl bg-white text-base font-semibold text-primary-600 shadow-sm dark:bg-dark-700 dark:text-primary-400">
              {{ Array.from(groupsTeam.name)[0]?.toUpperCase() || 'T' }}
            </div>
            <div class="min-w-0 flex-1">
              <p class="truncate font-semibold text-gray-900 dark:text-white">{{ groupsTeam.name }} (#{{ groupsTeam.id }})</p>
              <p class="mt-0.5 text-xs text-gray-600 dark:text-gray-400">{{ t('team.admin.allowedGroupsHint') }}</p>
            </div>
          </div>

          <!-- Global Group Rate Factor (applies to all non-overridden groups, including future groups) -->
          <div class="rounded-xl border border-indigo-200/80 bg-indigo-50/40 p-4 dark:border-indigo-900/60 dark:bg-indigo-950/20">
            <div class="flex flex-wrap items-start justify-between gap-3">
              <div class="min-w-0 flex-1">
                <div class="flex items-center gap-2">
                  <span class="h-2 w-2 rounded-full bg-indigo-500" />
                  <h4 class="text-xs font-semibold text-indigo-950 dark:text-indigo-200">
                    {{ t('team.admin.globalRateFactorTitle') }}
                  </h4>
                </div>
                <p class="mt-1 text-[11px] leading-5 text-indigo-800/80 dark:text-indigo-300/80">
                  {{ t('team.admin.globalRateFactorHint') }}
                </p>
              </div>
              <div class="flex items-center gap-2 text-xs">
                <label class="whitespace-nowrap font-medium text-indigo-900 dark:text-indigo-200">
                  {{ t('team.admin.globalRateFactorLabel') }}
                </label>
                <input
                  v-model.trim="globalRateFactorInput"
                  type="number"
                  step="0.001"
                  min="0.0001"
                  data-test="team-global-rate-factor-input"
                  class="input !py-1.5 !text-xs w-36 tabular-nums"
                  :placeholder="t('team.admin.globalRateFactorPlaceholder')"
                />
                <button
                  v-if="globalRateFactorInput !== ''"
                  type="button"
                  data-test="team-global-rate-factor-clear"
                  class="btn btn-secondary btn-xs whitespace-nowrap"
                  @click="globalRateFactorInput = ''"
                >
                  {{ t('team.admin.globalRateFactorClear') }}
                </button>
              </div>
            </div>
          </div>

          <div class="max-h-[420px] space-y-5 overflow-y-auto pr-1">
            <!-- Public Standard Groups (Always Open) -->
            <div v-if="publicStandardGroups.length > 0" class="space-y-2.5">
              <div class="flex items-center gap-2">
                <span class="h-2 w-2 rounded-full bg-emerald-500" />
                <h4 class="text-xs font-semibold text-gray-700 dark:text-gray-300">
                  {{ t('team.admin.publicGroupsSection') }}
                </h4>
                <span class="text-xs text-gray-400">({{ publicStandardGroups.length }})</span>
              </div>

              <div
                v-for="g in publicStandardGroups"
                :key="g.id"
                class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-emerald-200/80 bg-emerald-50/40 px-4 py-3 dark:border-emerald-900/50 dark:bg-emerald-950/15"
              >
                <div class="flex min-w-0 items-center gap-3">
                  <span class="flex h-5 w-5 shrink-0 items-center justify-center rounded-md bg-emerald-500 text-white">
                    <svg class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="3">
                      <path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" />
                    </svg>
                  </span>
                  <div class="min-w-0">
                    <p class="truncate text-sm font-medium text-gray-900 dark:text-white">{{ g.name }}</p>
                    <p class="text-xs text-gray-500 dark:text-gray-400">
                      {{ g.platform }} · {{ t('team.admin.defaultRateLabel') }}:
                      <span class="font-medium text-gray-700 dark:text-gray-300">{{ g.rate_multiplier }}x</span>
                      · {{ t('team.admin.effectiveRateLabel') }}:
                      <span
                        class="font-semibold tabular-nums"
                        :class="previewEffectiveRate(g).source === 'custom'
                          ? 'text-primary-700 dark:text-primary-300'
                          : previewEffectiveRate(g).source === 'global'
                            ? 'text-indigo-700 dark:text-indigo-300'
                            : 'text-gray-700 dark:text-gray-300'"
                      >
                        {{ previewEffectiveRate(g).rate }}x
                      </span>
                      <span class="ml-1 text-[11px] text-gray-400">
                        ({{ effectiveRateSourceLabel(previewEffectiveRate(g).source) }})
                      </span>
                    </p>
                  </div>
                </div>

                <div class="flex items-center gap-2 text-xs">
                  <label class="text-gray-500 dark:text-gray-400">{{ t('team.admin.customRateLabel') }}</label>
                  <input
                    v-model="groupRateInputs[g.id]"
                    type="number"
                    step="0.001"
                    min="0.001"
                    class="input !py-1.5 !text-xs w-24 tabular-nums"
                    :placeholder="String(previewEffectiveRate(g).globalOrDefaultRate)"
                  />
                </div>
              </div>
            </div>

            <!-- Exclusive Standard Groups (Optional Grants) -->
            <div v-if="exclusiveStandardGroups.length > 0" class="space-y-2.5">
              <div class="flex items-center gap-2">
                <span class="h-2 w-2 rounded-full bg-purple-500" />
                <h4 class="text-xs font-semibold text-gray-700 dark:text-gray-300">
                  {{ t('team.admin.exclusiveGroupsSection') }}
                </h4>
                <span class="text-xs text-gray-400">
                  ({{ selectedExclusiveIds.length }}/{{ exclusiveStandardGroups.length }})
                </span>
              </div>

              <div
                v-for="g in exclusiveStandardGroups"
                :key="g.id"
                class="flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-3 transition"
                :class="selectedExclusiveIds.includes(g.id)
                  ? 'border-primary-400 bg-primary-50/40 dark:border-primary-600 dark:bg-primary-950/20'
                  : 'border-gray-200 bg-white dark:border-dark-600 dark:bg-dark-800'"
              >
                <label class="flex min-w-0 cursor-pointer items-center gap-3">
                  <input
                    v-model="selectedExclusiveIds"
                    type="checkbox"
                    :value="g.id"
                    class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500"
                  />
                  <div class="min-w-0">
                    <div class="flex items-center gap-1.5">
                      <span class="truncate text-sm font-medium text-gray-900 dark:text-white">{{ g.name }}</span>
                      <span class="rounded-full bg-purple-100 px-2 py-0.5 text-[10px] font-medium text-purple-700 dark:bg-purple-900/40 dark:text-purple-300">
                        专属
                      </span>
                    </div>
                    <p class="text-xs text-gray-500 dark:text-gray-400">
                      {{ g.platform }} · {{ t('team.admin.defaultRateLabel') }}:
                      <span class="font-medium text-gray-700 dark:text-gray-300">{{ g.rate_multiplier }}x</span>
                      <template v-if="selectedExclusiveIds.includes(g.id)">
                        · {{ t('team.admin.effectiveRateLabel') }}:
                        <span
                          class="font-semibold tabular-nums"
                          :class="previewEffectiveRate(g).source === 'custom'
                            ? 'text-primary-700 dark:text-primary-300'
                            : previewEffectiveRate(g).source === 'global'
                              ? 'text-indigo-700 dark:text-indigo-300'
                              : 'text-gray-700 dark:text-gray-300'"
                        >
                          {{ previewEffectiveRate(g).rate }}x
                        </span>
                        <span class="ml-1 text-[11px] text-gray-400">
                          ({{ effectiveRateSourceLabel(previewEffectiveRate(g).source) }})
                        </span>
                      </template>
                    </p>
                  </div>
                </label>

                <div v-if="selectedExclusiveIds.includes(g.id)" class="flex items-center gap-2 text-xs">
                  <label class="text-gray-500 dark:text-gray-400">{{ t('team.admin.customRateLabel') }}</label>
                  <input
                    v-model="groupRateInputs[g.id]"
                    type="number"
                    step="0.001"
                    min="0.001"
                    class="input !py-1.5 !text-xs w-24 tabular-nums"
                    :placeholder="String(previewEffectiveRate(g).globalOrDefaultRate)"
                  />
                </div>
              </div>
            </div>
          </div>
        </div>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="groupsTeam = null">{{ t('team.common.cancel') }}</button>
            <button type="button" class="btn btn-primary" :disabled="submittingGroups" @click="submitAllowedGroups">
              {{ submittingGroups ? t('team.common.saving') : t('team.common.save') }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <!-- Status Update Modal -->
      <BaseDialog :show="!!statusTeam" :title="t('team.admin.statusTitle')" width="normal" @close="statusTeam = null">
        <div v-if="statusTeam" class="space-y-4">
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ statusTeam.name }} (#{{ statusTeam.id }})</p>
          <select v-model="nextStatus" class="input w-full">
            <option value="active">{{ t('team.status.active') }}</option>
            <option value="suspended">{{ t('team.status.suspended') }}</option>
            <option value="archived">{{ t('team.status.archived') }}（不可恢复）</option>
          </select>
        </div>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="statusTeam = null">{{ t('team.common.cancel') }}</button>
            <button type="button" class="btn btn-primary" :disabled="submittingStatus" @click="submitStatus">
              {{ submittingStatus ? t('team.common.saving') : t('team.common.confirm') }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <!-- Admin Team Quotas & Concurrency Modal -->
      <BaseDialog :show="!!quotasTeam" title="调整团队配额与并发" width="normal" @close="quotasTeam = null">
        <form v-if="quotasTeam" id="admin-team-quotas-form" class="space-y-4" @submit.prevent="submitQuotas">
          <div class="rounded-lg bg-gray-50 p-3 text-xs text-gray-600 dark:bg-dark-900/60 dark:text-gray-300">
            <div class="font-medium text-gray-900 dark:text-white">{{ quotasTeam.name }} (#{{ quotasTeam.id }})</div>
            <div class="mt-1 text-[11px] text-gray-500 dark:text-gray-400">
              当前会员等级 Lv.{{ quotasTeam.membership_level ?? 0 }} · 有效并发 {{ quotasTeam.effective_concurrency ?? quotasTeam.concurrency ?? 5 }}
              <span v-if="quotasTeam.membership_concurrency">（会员保底 {{ quotasTeam.membership_concurrency }}）</span>
              · 声纹配额 {{ quotasTeam.membership_max_custom_voices ?? 0 }}
            </div>
          </div>
          <div class="grid gap-4 sm:grid-cols-2">
            <div>
              <label class="input-label">团队基础并发上限（1–10000）</label>
              <input v-model.number="quotasForm.concurrency" type="number" min="1" max="10000" required class="input mt-1 w-full" />
            </div>
            <div>
              <label class="input-label">团队 RPM 上限（0=不限）</label>
              <input v-model.number="quotasForm.rpm_limit" type="number" min="0" max="1000000" required class="input mt-1 w-full" />
            </div>
            <div>
              <label class="input-label">最大成员数（1–1000）</label>
              <input v-model.number="quotasForm.max_members" type="number" min="1" max="1000" required class="input mt-1 w-full" />
            </div>
            <div>
              <label class="input-label">最大 API Key 数（1–5000）</label>
              <input v-model.number="quotasForm.max_api_keys" type="number" min="1" max="5000" required class="input mt-1 w-full" />
            </div>
          </div>
          <p class="text-[11px] text-gray-500 dark:text-gray-400">
            注：团队实际生效并发取「基础并发」与「会员等级保底并发」两者较高值；普通团队管理员无法自行调高上述配额。
          </p>
        </form>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="quotasTeam = null">{{ t('team.common.cancel') }}</button>
            <button type="submit" form="admin-team-quotas-form" class="btn btn-primary" :disabled="submittingQuotas">
              {{ submittingQuotas ? t('team.common.saving') : t('team.common.save') }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <!-- Confirm Delete Empty Team Modal -->
      <BaseDialog :show="!!deleteTeamTarget" :title="t('team.admin.deleteTitle')" width="normal" @close="deleteTeamTarget = null">
        <p v-if="deleteTeamTarget" class="text-sm text-gray-700 dark:text-gray-200">
          {{ t('team.admin.deleteConfirm', { name: deleteTeamTarget.name }) }}
        </p>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="deleteTeamTarget = null">{{ t('team.common.cancel') }}</button>
            <button
              type="button"
              class="btn bg-red-600 text-white hover:bg-red-700"
              :disabled="deletingTeam"
              @click="submitDeleteTeam"
            >
              {{ deletingTeam ? t('team.common.saving') : t('team.common.confirm') }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <!-- Wallet & Ledger Inspection Modal -->
      <BaseDialog :show="!!ledgerTeam" :title="ledgerTeam ? `${ledgerTeam.name} · 钱包与流水` : ''" width="wide" @close="ledgerTeam = null">
        <div v-if="ledgerTeam" class="space-y-4">
          <div v-if="ledgerWallet" class="grid gap-3 rounded-lg bg-gray-50 p-3 text-xs sm:grid-cols-3 dark:bg-dark-900/60">
            <div>余额: <strong class="tabular-nums">${{ formatCredit(ledgerWallet.balance) }}</strong></div>
            <div>冻结: <strong class="tabular-nums">${{ formatCredit(ledgerWallet.frozen_balance) }}</strong></div>
            <div>可退实付: <strong class="tabular-nums">${{ formatCredit(ledgerWallet.wallet_available_paid) }}</strong></div>
          </div>
          <div class="max-h-96 overflow-y-auto">
            <table class="min-w-full divide-y divide-gray-100 text-xs dark:divide-dark-700">
              <thead>
                <tr class="text-left text-gray-500">
                  <th class="py-2 pr-3">时间</th>
                  <th class="py-2 pr-3">类型</th>
                  <th class="py-2 pr-3 text-right">变动额</th>
                  <th class="py-2 pr-3 text-right">余额</th>
                  <th class="py-2">备注</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
                <tr v-if="ledgerEntries.length === 0">
                  <td colspan="5" class="py-6 text-center text-gray-400">{{ t('team.common.noData') }}</td>
                </tr>
                <tr v-for="entry in ledgerEntries" :key="`${entry.source}:${entry.id}`">
                  <td class="py-2 pr-3 text-gray-500 tabular-nums">{{ formatDateTime(entry.created_at) }}</td>
                  <td class="py-2 pr-3">{{ entry.entry_type }}</td>
                  <td class="py-2 pr-3 text-right font-semibold tabular-nums" :class="entry.amount >= 0 ? 'text-emerald-600' : 'text-red-600'">
                    {{ entry.amount >= 0 ? '+' : '' }}{{ formatCredit(entry.amount) }}
                  </td>
                  <td class="py-2 pr-3 text-right tabular-nums">{{ formatCredit(entry.balance_after) }}</td>
                  <td class="py-2 text-gray-500">{{ entry.metadata?.reason || entry.ref_id || '—' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
        <template #footer>
          <button type="button" class="btn btn-secondary" @click="ledgerTeam = null">{{ t('team.common.close') }}</button>
        </template>
      </BaseDialog>

      <AdminTeamSubscriptionDialog
        :team="subscriptionTeam"
        @close="subscriptionTeam = null"
        @updated="loadTeams"
      />

      <TotpStepUpDialog :controller="stepUp" />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import AdminTeamRedeemCodesPanel from '@/components/admin/team/AdminTeamRedeemCodesPanel.vue'
import AdminTeamSubscriptionDialog from '@/components/admin/team/AdminTeamSubscriptionDialog.vue'
import { adminTeamAPI } from '@/api/team'
import { getAll as getAllAdminGroups } from '@/api/admin/groups'
import { useAppStore } from '@/stores/app'
import { useStepUp } from '@/composables/useStepUp'
import type { AdminGroup } from '@/types'
import type { Team, TeamAdminAllowedGroupInput, TeamLedgerEntry, TeamStatus, TeamWallet } from '@/types/team'
import {
  extractTeamErrorMessage,
  formatCredit,
  formatDateTime,
  generateIdempotencyKey,
  roundRateMultiplier,
} from '@/features/team-workspace/utils'

const { t } = useI18n()
const appStore = useAppStore()
const stepUp = useStepUp()

const adminTab = ref<'teams' | 'redeem_codes'>('teams')
const subscriptionTeam = ref<Team | null>(null)

const loading = ref(false)
const teams = ref<Team[]>([])
const adminGroups = ref<AdminGroup[]>([])

const adjustTeam = ref<Team | null>(null)
const adjustWalletSnapshot = ref<TeamWallet | null>(null)
const submittingAdjust = ref(false)
const adjustIdempotencyKey = ref('')
const adjustForm = reactive({
  mode: 'deposit' as 'deposit' | 'deduct',
  amount: 0,
  paid_amount: undefined as number | undefined,
  bonus_amount: undefined as number | undefined,
  reason: '',
})

const groupsTeam = ref<Team | null>(null)
const globalRateFactorInput = ref('')
const groupRateInputs = reactive<Record<number, string>>({})
const selectedExclusiveIds = ref<number[]>([])
const submittingGroups = ref(false)

const quotasTeam = ref<Team | null>(null)
const submittingQuotas = ref(false)
const quotasForm = reactive({
  concurrency: 5,
  rpm_limit: 0,
  max_members: 50,
  max_api_keys: 200,
})

const parsedGlobalRateFactor = computed<number | null>(() => {
  const raw = globalRateFactorInput.value.trim()
  if (!raw) return null
  const num = Number(raw)
  if (!Number.isFinite(num) || num <= 0) return null
  return num
})

function previewEffectiveRate(group: AdminGroup): {
  rate: number
  globalOrDefaultRate: number
  source: 'custom' | 'global' | 'default'
} {
  const factor = parsedGlobalRateFactor.value
  const globalOrDefaultRate =
    factor !== null ? roundRateMultiplier(group.rate_multiplier * factor) : group.rate_multiplier
  const customRaw = (groupRateInputs[group.id] || '').trim()
  if (customRaw) {
    const customNum = Number(customRaw)
    if (Number.isFinite(customNum) && customNum > 0) {
      return { rate: roundRateMultiplier(customNum), globalOrDefaultRate, source: 'custom' }
    }
  }
  if (factor !== null) {
    return { rate: globalOrDefaultRate, globalOrDefaultRate, source: 'global' }
  }
  return { rate: group.rate_multiplier, globalOrDefaultRate, source: 'default' }
}

function effectiveRateSourceLabel(source: 'custom' | 'global' | 'default'): string {
  if (source === 'custom') return t('team.admin.effectiveSourceCustom')
  if (source === 'global') return t('team.admin.effectiveSourceGlobal')
  return t('team.admin.effectiveSourceDefault')
}

const statusTeam = ref<Team | null>(null)
const nextStatus = ref<TeamStatus>('active')
const submittingStatus = ref(false)

const deleteTeamTarget = ref<Team | null>(null)
const deletingTeam = ref(false)

const ledgerTeam = ref<Team | null>(null)
const ledgerWallet = ref<TeamWallet | null>(null)
const ledgerEntries = ref<TeamLedgerEntry[]>([])

const standardAdminGroups = computed(() =>
  adminGroups.value.filter((g) => g.subscription_type !== 'subscription' && g.status === 'active')
)
const publicStandardGroups = computed(() => standardAdminGroups.value.filter((g) => !g.is_exclusive))
const exclusiveStandardGroups = computed(() => standardAdminGroups.value.filter((g) => g.is_exclusive))

const currentAdjustBalance = computed(() => adjustWalletSnapshot.value?.balance ?? adjustTeam.value?.balance ?? 0)
const estimatedNewBalance = computed(() => {
  const delta = adjustForm.mode === 'deposit' ? Math.abs(Number(adjustForm.amount) || 0) : -Math.abs(Number(adjustForm.amount) || 0)
  const next = currentAdjustBalance.value + delta
  return Math.abs(next) < 1e-10 ? 0 : next
})

function customRateCount(team: Team): number {
  return Object.keys(team.group_rate_multipliers || {}).length
}

async function loadTeams() {
  loading.value = true
  try {
    teams.value = await adminTeamAPI.listTeams({ limit: 100 })
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    loading.value = false
  }
}

function regenerateAdjustIdem() {
  adjustIdempotencyKey.value = generateIdempotencyKey('admin-deposit')
}

function setAdjustMode(mode: 'deposit' | 'deduct') {
  adjustForm.mode = mode
  regenerateAdjustIdem()
}

function applyAdjustPreset(val: number) {
  adjustForm.mode = 'deposit'
  adjustForm.amount = val
  regenerateAdjustIdem()
}

async function openAdjustModal(team: Team) {
  adjustTeam.value = team
  adjustForm.mode = 'deposit'
  adjustForm.amount = 0
  adjustForm.paid_amount = undefined
  adjustForm.bonus_amount = undefined
  adjustForm.reason = ''
  regenerateAdjustIdem()
  adjustWalletSnapshot.value = await adminTeamAPI.getWallet(team.id).catch(() => null)
}

async function submitAdjust() {
  if (!adjustTeam.value || !(adjustForm.amount > 0)) return
  submittingAdjust.value = true
  try {
    const signedAmount = adjustForm.mode === 'deposit' ? Math.abs(Number(adjustForm.amount)) : -Math.abs(Number(adjustForm.amount))
    await stepUp.run(() =>
      adminTeamAPI.adjustWallet(adjustTeam.value!.id, {
        amount: signedAmount,
        reason: adjustForm.reason,
        idempotency_key: adjustIdempotencyKey.value || generateIdempotencyKey('admin-deposit'),
        ...(adjustForm.mode === 'deposit' && adjustForm.paid_amount !== undefined && adjustForm.paid_amount !== null && String(adjustForm.paid_amount) !== ''
          ? { paid_amount: Number(adjustForm.paid_amount) }
          : {}),
        ...(adjustForm.mode === 'deposit' && adjustForm.bonus_amount !== undefined && adjustForm.bonus_amount !== null && String(adjustForm.bonus_amount) !== ''
          ? { bonus_amount: Number(adjustForm.bonus_amount) }
          : {}),
      })
    )
    appStore.showSuccess(t('team.admin.adjustSuccess'))
    adjustTeam.value = null
    await loadTeams()
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    submittingAdjust.value = false
  }
}

async function openGroupsModal(team: Team) {
  groupsTeam.value = team
  globalRateFactorInput.value =
    team.group_rate_factor !== undefined && team.group_rate_factor !== null ? String(team.group_rate_factor) : ''
  if (adminGroups.value.length === 0) {
    adminGroups.value = await getAllAdminGroups().catch(() => [])
  }
  for (const k of Object.keys(groupRateInputs)) {
    delete groupRateInputs[Number(k)]
  }
  const existingRates = team.group_rate_multipliers || {}
  for (const g of standardAdminGroups.value) {
    const val = existingRates[String(g.id)]
    groupRateInputs[g.id] = val !== undefined && val !== null ? String(val) : ''
  }
  selectedExclusiveIds.value = [...(team.exclusive_group_ids || [])]
}

async function submitAllowedGroups() {
  if (!groupsTeam.value) return
  const rawFactor = globalRateFactorInput.value.trim()
  let factorOptions: { group_rate_factor?: number; clear_group_rate_factor?: boolean }
  if (rawFactor === '') {
    factorOptions = { clear_group_rate_factor: true }
  } else {
    const parsedFactor = Number(rawFactor)
    if (!Number.isFinite(parsedFactor) || parsedFactor < 0.0001 || parsedFactor >= 1_000_000) {
      appStore.showError(t('team.admin.globalRateFactorInvalid'))
      return
    }
    factorOptions = { group_rate_factor: parsedFactor }
  }

  submittingGroups.value = true
  try {
    const grants: TeamAdminAllowedGroupInput[] = []
    for (const g of publicStandardGroups.value) {
      const raw = (groupRateInputs[g.id] || '').trim()
      if (!raw) continue
      const parsed = Number(raw)
      if (Number.isFinite(parsed) && parsed > 0) {
        grants.push({ group_id: g.id, rate_multiplier: parsed })
      }
    }
    for (const gid of selectedExclusiveIds.value) {
      const raw = (groupRateInputs[gid] || '').trim()
      const parsed = raw ? Number(raw) : undefined
      grants.push({
        group_id: gid,
        ...(parsed && Number.isFinite(parsed) && parsed > 0 ? { rate_multiplier: parsed } : {}),
      })
    }
    await stepUp.run(() => adminTeamAPI.updateAllowedGroups(groupsTeam.value!.id, grants, factorOptions))
    appStore.showSuccess(t('team.admin.allowedGroupsSaved'))
    groupsTeam.value = null
    await loadTeams()
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    submittingGroups.value = false
  }
}

function openQuotasModal(team: Team) {
  quotasTeam.value = team
  quotasForm.concurrency = team.concurrency ?? 5
  quotasForm.rpm_limit = team.rpm_limit ?? 0
  quotasForm.max_members = team.max_members ?? 50
  quotasForm.max_api_keys = team.max_api_keys ?? 200
}

async function submitQuotas() {
  if (!quotasTeam.value) return
  submittingQuotas.value = true
  try {
    await stepUp.run(() =>
      adminTeamAPI.updateQuotas(quotasTeam.value!.id, {
        concurrency: Number(quotasForm.concurrency) || 1,
        rpm_limit: Number(quotasForm.rpm_limit) || 0,
        max_members: Number(quotasForm.max_members) || 1,
        max_api_keys: Number(quotasForm.max_api_keys) || 1,
      })
    )
    appStore.showSuccess(t('team.common.save'))
    quotasTeam.value = null
    await loadTeams()
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    submittingQuotas.value = false
  }
}

function openStatusModal(team: Team) {
  statusTeam.value = team
  nextStatus.value = team.status
}

async function submitStatus() {
  if (!statusTeam.value) return
  submittingStatus.value = true
  try {
    await stepUp.run(() => adminTeamAPI.updateStatus(statusTeam.value!.id, nextStatus.value))
    appStore.showSuccess(t('team.admin.statusUpdated'))
    statusTeam.value = null
    await loadTeams()
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    submittingStatus.value = false
  }
}

async function submitDeleteTeam() {
  if (!deleteTeamTarget.value) return
  deletingTeam.value = true
  try {
    await stepUp.run(() => adminTeamAPI.deleteTeam(deleteTeamTarget.value!.id))
    appStore.showSuccess(t('team.admin.deleteSuccess'))
    deleteTeamTarget.value = null
    await loadTeams()
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    deletingTeam.value = false
  }
}

async function openWalletDrawer(team: Team) {
  ledgerTeam.value = team
  ledgerWallet.value = null
  ledgerEntries.value = []
  try {
    const [w, rows] = await Promise.all([
      adminTeamAPI.getWallet(team.id),
      adminTeamAPI.listWalletLedger(team.id, { offset: 0, limit: 50 }),
    ])
    ledgerWallet.value = w
    ledgerEntries.value = rows
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  }
}

onMounted(() => {
  void loadTeams()
})
</script>
