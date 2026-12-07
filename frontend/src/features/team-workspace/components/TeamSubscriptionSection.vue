<template>
  <div class="space-y-6">
    <!-- Top Seat Subscription Banner / Summary -->
    <div class="rounded-xl border border-gray-200 bg-white p-5 dark:border-dark-700 dark:bg-dark-800">
      <div class="flex flex-wrap items-start justify-between gap-4">
        <div>
          <div class="flex flex-wrap items-center gap-2">
            <h3 class="text-base font-semibold text-gray-900 dark:text-white">
              {{ t('team.subscription.title') }}
            </h3>
            <span
              class="inline-flex rounded-full px-2.5 py-0.5 text-xs font-medium"
              :class="isSeatMode
                ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-950/40 dark:text-indigo-300'
                : 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'"
            >
              {{ isSeatMode ? t('team.subscription.badgeSeatMode') : t('team.subscription.badgeBalanceMode') }}
            </span>
          </div>
          <p v-if="!subscriptionWritesEnabled" class="mt-1.5 text-xs text-amber-700 dark:text-amber-300">
            {{ t('team.subscription.writesDisabledHint') }}
          </p>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <button type="button" class="btn btn-secondary btn-xs" @click="emit('refresh')">
            {{ t('team.common.refresh') }}
          </button>
          <button
            v-if="subscriptionWritesEnabled && team.status === 'active'"
            type="button"
            class="btn btn-primary btn-sm"
            data-test="team-open-redeem-btn"
            @click="showRedeemDialog = true"
          >
            {{ t('team.subscription.redeemBtn') }}
          </button>
        </div>
      </div>

      <!-- Active Cycle Metrics -->
      <div v-if="activeCycle" class="mt-5 space-y-4">
        <div class="rounded-xl border border-indigo-100 bg-indigo-50/50 p-4 dark:border-indigo-900/40 dark:bg-indigo-950/20">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex items-center gap-2">
              <span class="text-sm font-semibold text-gray-900 dark:text-white">
                {{ t('team.subscription.activeCycleTitle', { no: activeCycle.cycle_no }) }}
              </span>
              <span class="inline-flex rounded-full bg-emerald-100 px-2 py-0.5 text-[11px] font-medium text-emerald-700 dark:bg-emerald-950/60 dark:text-emerald-300">
                {{ t('team.subscription.cycleStatuses.active') }}
              </span>
            </div>
            <div class="text-xs font-medium text-indigo-700 tabular-nums dark:text-indigo-300">
              {{ t('team.subscription.expiresAt') }}：{{ formatDateTime(activeCycle.expires_at) }}（{{ t('team.subscription.remainingPrefix') }} {{ formatRemainingCountdown(activeCycle.expires_at, locale) }}）
            </div>
          </div>
          <p class="mt-1.5 text-xs text-gray-600 dark:text-gray-300">
            {{ t('team.subscription.expiryNoRolloverHint', { days: activeCycle.cycle_days }) }}
          </p>

          <div class="mt-4 grid gap-4 sm:grid-cols-3">
            <div class="rounded-lg bg-white/80 p-3 dark:bg-dark-800/80">
              <p class="text-[11px] text-gray-500 dark:text-gray-400">{{ t('team.subscription.seatsProgress') }}</p>
              <p class="mt-1 text-lg font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ activeCycle.assigned_seat_count ?? 0 }} / {{ activeCycle.seat_count ?? 0 }}
              </p>
            </div>
            <div class="rounded-lg bg-white/80 p-3 dark:bg-dark-800/80">
              <p class="text-[11px] text-gray-500 dark:text-gray-400">{{ t('team.subscription.perSeatQuota') }}</p>
              <p class="mt-1 text-lg font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ formatDecimalCredit(activeCycle.default_seat_quota, currency) }}
              </p>
            </div>
            <div class="rounded-lg bg-white/80 p-3 dark:bg-dark-800/80">
              <p class="text-[11px] text-gray-500 dark:text-gray-400">{{ t('team.subscription.overagePoolTitle') }}</p>
              <p class="mt-1 text-lg font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ formatDecimalCredit(activeCycle.pool?.remaining ?? '0', currency) }}
                <span class="text-xs font-normal text-gray-400">
                  / {{ formatDecimalCredit(activeCycle.pool?.quota ?? '0', currency) }}
                </span>
              </p>
              <p v-if="Number(activeCycle.pool?.reserved ?? 0) > 0" class="mt-0.5 text-[11px] text-amber-600 tabular-nums dark:text-amber-400">
                {{ t('team.subscription.poolReserved') }}: {{ formatDecimalCredit(activeCycle.pool?.reserved, currency) }}
              </p>
            </div>
          </div>
        </div>
      </div>

      <!-- No Active Cycle Notice -->
      <div
        v-else
        class="mt-4 rounded-xl border border-dashed border-gray-200 bg-gray-50/70 p-4 text-xs text-gray-500 dark:border-dark-600 dark:bg-dark-900/40 dark:text-gray-400"
      >
        <p class="font-medium text-gray-700 dark:text-gray-200">{{ t('team.subscription.noActiveCycleTitle') }}</p>
        <p class="mt-1">{{ t('team.subscription.noActiveCycleDesc') }}</p>
      </div>

      <!-- Overage Policy Selector (Owner only, visible when team is in seat_subscription mode) -->
      <div
        v-if="isSeatMode"
        class="mt-5 border-t border-gray-100 pt-5 dark:border-dark-700"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <h4 class="text-xs font-semibold uppercase tracking-wide text-gray-500 dark:text-gray-400">
            {{ t('team.subscription.policyTitle') }}
          </h4>
          <span v-if="!isOwner" class="text-[11px] text-gray-400">仅团队 Owner 可调整</span>
        </div>

        <div class="mt-3 grid gap-3 sm:grid-cols-3">
          <button
            v-for="opt in policyOptions"
            :key="opt"
            type="button"
            class="rounded-xl border p-3.5 text-left transition"
            :class="selectedPolicy === opt
              ? 'border-primary-500 bg-primary-50/60 ring-1 ring-primary-500/40 dark:border-primary-400 dark:bg-primary-950/30'
              : 'border-gray-200 hover:border-gray-300 dark:border-dark-600 dark:hover:border-dark-500'"
            :disabled="!canEditPolicy || savingPolicy"
            :data-test="`policy-option-${opt}`"
            @click="handleSelectPolicy(opt)"
          >
            <p class="text-xs font-semibold text-gray-900 dark:text-white">
              {{ t(`team.subscription.policies.${opt}`) }}
            </p>
            <p class="mt-1 text-[11px] leading-4 text-gray-500 dark:text-gray-400">
              {{ t(`team.subscription.policies.${opt}Desc`) }}
            </p>
          </button>
        </div>

        <p
          v-if="selectedPolicy === 'fallback_balance'"
          class="mt-2.5 text-xs text-amber-700 dark:text-amber-300"
        >
          {{ t('team.subscription.policyFallbackWarning') }}
        </p>
      </div>
    </div>

    <!-- Active Cycle Seats Table -->
    <div
      v-if="activeCycle && seats.length > 0"
      class="rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800"
    >
      <div class="flex items-center justify-between border-b border-gray-100 px-5 py-4 dark:border-dark-700">
        <h3 class="text-sm font-semibold text-gray-900 dark:text-white">
          {{ t('team.subscription.seatsTableTitle') }}
        </h3>
        <span class="text-xs text-gray-500 tabular-nums dark:text-gray-400">
          {{ activeCycle.assigned_seat_count ?? 0 }} / {{ activeCycle.seat_count ?? seats.length }}
        </span>
      </div>
      <div class="overflow-x-auto">
        <table class="min-w-full divide-y divide-gray-100 text-sm dark:divide-dark-700">
          <thead class="bg-gray-50/70 text-left text-xs font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
            <tr>
              <th class="px-5 py-3">{{ t('team.subscription.seatNoCol') }}</th>
              <th class="px-4 py-3">{{ t('team.subscription.seatAssigneeCol') }}</th>
              <th class="px-4 py-3 min-w-[240px]">{{ t('team.subscription.seatQuotaCol') }}</th>
              <th class="px-4 py-3">{{ t('team.subscription.expiresAt') }}</th>
              <th class="px-5 py-3 text-right">{{ t('team.common.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-for="seat in seats" :key="seat.id" class="hover:bg-gray-50/60 dark:hover:bg-dark-700/30">
              <td class="px-5 py-3 font-mono text-xs font-semibold text-gray-800 dark:text-gray-200">
                #{{ seat.seat_no }}
              </td>
              <td class="px-4 py-3 text-xs">
                <template v-if="seat.assigned_user_id">
                  <p class="font-medium text-gray-900 dark:text-white">
                    {{ resolveSeatMemberName(seat) }}
                  </p>
                  <p class="text-[11px] text-gray-500 dark:text-gray-400">
                    {{ resolveSeatMemberSub(seat) }}
                  </p>
                </template>
                <span v-else class="inline-flex rounded-full bg-gray-100 px-2 py-0.5 text-[11px] text-gray-500 dark:bg-dark-700 dark:text-gray-400">
                  {{ t('team.subscription.seatUnassignedLabel') }}
                </span>
              </td>
              <td class="px-4 py-3">
                <div class="flex items-center justify-between text-[11px] tabular-nums">
                  <span class="text-gray-600 dark:text-gray-300">
                    {{ t('team.subscription.seatUsed') }} {{ formatDecimalCredit(seat.used_amount, currency) }}
                    <span v-if="Number(seat.reserved_amount) > 0" class="text-amber-600 dark:text-amber-400">
                      + {{ t('team.subscription.seatReserved') }} {{ formatDecimalCredit(seat.reserved_amount, currency) }}
                    </span>
                  </span>
                  <span class="font-medium text-gray-900 dark:text-white">
                    {{ t('team.subscription.seatRemaining') }} {{ formatDecimalCredit(seat.remaining_amount, currency) }} / {{ formatDecimalCredit(seat.quota_limit, currency) }}
                  </span>
                </div>
                <div class="mt-1.5 flex h-1.5 w-full overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700">
                  <div
                    class="h-full transition-all"
                    :class="seatBarClass(seat)"
                    :style="{ width: `${computeQuotaProgress(seat.used_amount, seat.reserved_amount, seat.quota_limit).usedPct}%` }"
                  />
                  <div
                    v-if="Number(seat.reserved_amount) > 0"
                    class="h-full bg-amber-400 transition-all"
                    :style="{ width: `${computeQuotaProgress(seat.used_amount, seat.reserved_amount, seat.quota_limit).reservedPct}%` }"
                  />
                </div>
              </td>
              <td class="px-4 py-3 text-xs text-gray-500 tabular-nums dark:text-gray-400">
                {{ formatDateTime(seat.expires_at) }}
              </td>
              <td class="px-5 py-3 text-right">
                <button
                  v-if="canManageSeat(seat) && subscriptionWritesEnabled && team.status === 'active'"
                  type="button"
                  class="btn btn-secondary btn-xs"
                  :data-test="`assign-seat-btn-${seat.id}`"
                  @click="openAssignModal(seat)"
                >
                  {{ t('team.subscription.assignSeatBtn') }}
                </button>
                <span v-else class="text-xs text-gray-400">—</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Scheduled & Recent Cycles -->
    <div v-if="scheduledCycles.length > 0 || recentCycles.length > 0" class="grid gap-6 lg:grid-cols-2">
      <div class="rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
        <div class="border-b border-gray-100 px-5 py-3.5 dark:border-dark-700">
          <h3 class="text-sm font-semibold text-gray-900 dark:text-white">
            {{ t('team.subscription.scheduledTitle') }}
          </h3>
        </div>
        <div class="divide-y divide-gray-100 text-xs dark:divide-dark-700">
          <p v-if="scheduledCycles.length === 0" class="px-5 py-5 text-center text-gray-400">
            {{ t('team.common.noData') }}
          </p>
          <div v-for="c in scheduledCycles" :key="c.id" class="flex items-center justify-between gap-3 px-5 py-3">
            <div>
              <p class="font-medium text-gray-900 dark:text-white">
                #{{ c.cycle_no }} · {{ c.seat_count }} 席 × {{ formatDecimalCredit(c.default_seat_quota, currency) }}
              </p>
              <p class="mt-0.5 text-[11px] text-gray-500 tabular-nums dark:text-gray-400">
                {{ formatDateTime(c.starts_at) }} → {{ formatDateTime(c.expires_at) }}（{{ c.cycle_days }}天）
              </p>
            </div>
            <span class="inline-flex rounded-full bg-blue-50 px-2 py-0.5 text-[11px] font-medium text-blue-700 dark:bg-blue-950/40 dark:text-blue-300">
              {{ t(`team.subscription.cycleStatuses.${c.status}`) }}
            </span>
          </div>
        </div>
      </div>

      <div class="rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
        <div class="border-b border-gray-100 px-5 py-3.5 dark:border-dark-700">
          <h3 class="text-sm font-semibold text-gray-900 dark:text-white">
            {{ t('team.subscription.recentCyclesTitle') }}
          </h3>
        </div>
        <div class="divide-y divide-gray-100 text-xs dark:divide-dark-700">
          <p v-if="recentCycles.length === 0" class="px-5 py-5 text-center text-gray-400">
            {{ t('team.common.noData') }}
          </p>
          <div v-for="c in recentCycles" :key="c.id" class="flex items-center justify-between gap-3 px-5 py-3">
            <div>
              <p class="font-medium text-gray-900 dark:text-white">
                #{{ c.cycle_no }} · {{ c.seat_count }} 席 × {{ formatDecimalCredit(c.default_seat_quota, currency) }}
              </p>
              <p class="mt-0.5 text-[11px] text-gray-500 tabular-nums dark:text-gray-400">
                {{ formatDateTime(c.starts_at) }} → {{ formatDateTime(c.expires_at) }}
              </p>
            </div>
            <span
              class="inline-flex rounded-full px-2 py-0.5 text-[11px] font-medium"
              :class="c.status === 'revoked'
                ? 'bg-red-50 text-red-700 dark:bg-red-950/40 dark:text-red-300'
                : 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'"
            >
              {{ t(`team.subscription.cycleStatuses.${c.status}`) }}
            </span>
          </div>
        </div>
      </div>
    </div>

    <!-- Subscription Events Ledger -->
    <div
      v-if="isSeatMode || ledger.length > 0"
      class="rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800"
    >
      <div class="flex items-center justify-between border-b border-gray-100 px-5 py-4 dark:border-dark-700">
        <h3 class="text-sm font-semibold text-gray-900 dark:text-white">
          {{ t('team.subscription.ledgerTitle') }}
        </h3>
        <button type="button" class="btn btn-secondary btn-xs" @click="loadLedger(true)">
          {{ t('team.common.refresh') }}
        </button>
      </div>
      <div class="overflow-x-auto">
        <table class="min-w-full divide-y divide-gray-100 text-sm dark:divide-dark-700">
          <thead class="bg-gray-50/70 text-left text-xs font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
            <tr>
              <th class="px-5 py-3">时间</th>
              <th class="px-4 py-3">事件类型</th>
              <th class="px-4 py-3 text-right">变动额度</th>
              <th class="px-5 py-3">关联</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-if="ledger.length === 0">
              <td colspan="4" class="px-5 py-6 text-center text-xs text-gray-400">
                {{ t('team.subscription.ledgerEmpty') }}
              </td>
            </tr>
            <tr v-for="item in ledger" :key="item.id">
              <td class="px-5 py-3 text-xs text-gray-500 tabular-nums">{{ formatDateTime(item.created_at) }}</td>
              <td class="px-4 py-3 text-xs font-medium text-gray-800 dark:text-gray-200">
                {{ ledgerTypeLabel(item.entry_type) }}
              </td>
              <td
                class="px-4 py-3 text-right text-xs font-semibold tabular-nums"
                :class="Number(item.amount) > 0
                  ? 'text-emerald-600 dark:text-emerald-400'
                  : Number(item.amount) < 0
                    ? 'text-red-600 dark:text-red-400'
                    : 'text-gray-500'"
              >
                {{ Number(item.amount) > 0 ? '+' : '' }}{{ formatDecimalCredit(item.amount, currency) }}
              </td>
              <td class="px-5 py-3 text-xs text-gray-500 dark:text-gray-400">
                <span v-if="item.ref_id" class="font-mono">{{ item.ref_type }}:{{ item.ref_id }}</span>
                <span v-else-if="item.cycle_id">周期 #{{ item.cycle_id }}</span>
                <span v-else>—</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-if="nextAfter != null" class="border-t border-gray-100 px-5 py-3 text-center dark:border-dark-700">
        <button type="button" class="btn btn-secondary btn-xs" @click="loadLedger(false)">
          {{ t('team.common.loadMore') }}
        </button>
      </div>
    </div>

    <!-- Redeem Code Dialog -->
    <TeamRedeemCodeDialog
      :show="showRedeemDialog"
      mode="team"
      :team-id="team.id"
      :initial-code="initialRedeemCode"
      @close="handleCloseRedeemDialog"
      @redeemed="handleRedeemed"
    />

    <!-- Seat Assign Dialog -->
    <BaseDialog
      :show="!!assignTargetSeat"
      :title="assignTargetSeat ? t('team.subscription.assignModalTitle', { no: assignTargetSeat.seat_no }) : ''"
      width="normal"
      @close="assignTargetSeat = null"
    >
      <div v-if="assignTargetSeat" class="space-y-4">
        <div
          v-if="Number(assignTargetSeat.used_amount) > 0"
          class="rounded-xl border border-amber-200 bg-amber-50/80 p-3 text-xs text-amber-800 dark:border-amber-900/50 dark:bg-amber-950/30 dark:text-amber-200"
        >
          {{
            t('team.subscription.assignInheritWarning', {
              used: formatDecimalCredit(assignTargetSeat.used_amount, currency),
              remaining: formatDecimalCredit(assignTargetSeat.remaining_amount, currency),
            })
          }}
        </div>

        <div>
          <label class="input-label">{{ t('team.subscription.assignSelectMember') }}</label>
          <select v-model="assignMemberId" class="input mt-1 w-full text-sm" data-test="assign-seat-member-select">
            <option :value="0">{{ t('team.subscription.assignReleaseOption') }}</option>
            <option
              v-for="m in assignableMembers"
              :key="m.user_id"
              :value="m.user_id"
            >
              {{ m.username || `#${m.user_id}` }} ({{ m.email || `UID ${m.user_id}` }}) · {{ t(`team.roles.${m.role}`) }}
            </option>
          </select>
        </div>
      </div>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="assignTargetSeat = null">
            {{ t('team.common.cancel') }}
          </button>
          <button
            type="button"
            class="btn btn-primary"
            :disabled="assigningSeat"
            data-test="assign-seat-confirm-btn"
            @click="submitAssignSeat"
          >
            {{ assigningSeat ? t('team.common.saving') : t('team.common.confirm') }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <TotpStepUpDialog :controller="stepUp" />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import TeamRedeemCodeDialog from './TeamRedeemCodeDialog.vue'
import { teamAPI } from '@/api/team'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { useStepUp } from '@/composables/useStepUp'
import type {
  Team,
  TeamMember,
  TeamOveragePolicy,
  TeamSubscriptionLedgerEntry,
  TeamSubscriptionSeat,
  TeamSubscriptionView,
} from '@/types/team'
import {
  computeQuotaProgress,
  extractTeamErrorMessage,
  formatDateTime,
  formatDecimalCredit,
  formatRemainingCountdown,
  isTeamOwnerRole,
} from '@/features/team-workspace/utils'

const props = defineProps<{
  team: Team
  members: TeamMember[]
  subscription: TeamSubscriptionView | null
  subscriptionWritesEnabled: boolean
  initialRedeemCode?: string
  openRedeemNonce?: number
}>()

const emit = defineEmits<{
  (e: 'refresh'): void
  (e: 'clear-redeem-code'): void
}>()

const { t, te, locale } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const stepUp = useStepUp()

const policyOptions: TeamOveragePolicy[] = ['block', 'overage_pool', 'fallback_balance']

const isOwner = computed(() => isTeamOwnerRole(props.team.role))
const isSeatMode = computed(
  () => (props.subscription?.billing_mode || props.team.billing_mode) === 'seat_subscription'
)
const currency = computed(() => props.subscription?.currency || props.team.subscription_summary?.currency || 'USD')
const activeCycle = computed(() => props.subscription?.active_cycle || null)
const scheduledCycles = computed(() => props.subscription?.scheduled_cycles || [])
const recentCycles = computed(() => props.subscription?.recent_cycles || [])
const seats = computed(() => props.subscription?.seats || [])
const selectedPolicy = computed<TeamOveragePolicy>(
  () => props.subscription?.overage_policy || props.team.overage_policy || 'block'
)
const canEditPolicy = computed(
  () => isOwner.value && props.subscriptionWritesEnabled && props.team.status === 'active'
)

const showRedeemDialog = ref(false)
const savingPolicy = ref(false)
const assignTargetSeat = ref<TeamSubscriptionSeat | null>(null)
const assignMemberId = ref<number>(0)
const assigningSeat = ref(false)

const ledger = ref<TeamSubscriptionLedgerEntry[]>([])
const nextAfter = ref<number | null>(null)

const memberById = computed(() => {
  const map = new Map<number, TeamMember>()
  for (const m of props.members) {
    map.set(m.user_id, m)
  }
  return map
})

const currentUserId = computed(() => authStore.user?.id ?? 0)

function resolveSeatMemberName(seat: TeamSubscriptionSeat): string {
  if (seat.assigned_user_id == null) return ''
  const m = memberById.value.get(seat.assigned_user_id)
  return m?.username || seat.assigned_username || `#${seat.assigned_user_id}`
}

function resolveSeatMemberSub(seat: TeamSubscriptionSeat): string {
  if (seat.assigned_user_id == null) return ''
  const m = memberById.value.get(seat.assigned_user_id)
  return m?.email || seat.assigned_email || `UID ${seat.assigned_user_id}`
}

function canManageSeat(seat: TeamSubscriptionSeat): boolean {
  if (isOwner.value) return true
  if (props.team.role !== 'admin') return false
  if (seat.assigned_user_id == null) return true
  if (seat.assigned_user_id === currentUserId.value) return false
  const holder = memberById.value.get(seat.assigned_user_id)
  return holder?.role === 'member'
}

const assignableMembers = computed(() => {
  const occupiedOther = new Set<number>()
  for (const s of seats.value) {
    if (s.assigned_user_id != null && s.id !== assignTargetSeat.value?.id) {
      occupiedOther.add(s.assigned_user_id)
    }
  }
  return props.members.filter((m) => {
    if (m.status !== 'active') return false
    if (occupiedOther.has(m.user_id)) return false
    if (!isOwner.value) {
      // Admin may only assign regular members (never owner/admin/self)
      if (m.role !== 'member' || m.user_id === currentUserId.value) return false
    }
    return true
  })
})

function seatBarClass(seat: TeamSubscriptionSeat): string {
  const tone = computeQuotaProgress(seat.used_amount, seat.reserved_amount, seat.quota_limit).tone
  if (tone === 'danger') return 'bg-red-500'
  if (tone === 'warning') return 'bg-amber-500'
  return 'bg-primary-500'
}

function ledgerTypeLabel(entryType: string): string {
  const key = `team.subscription.ledgerTypes.${entryType}`
  return te(key) ? t(key) : entryType
}

async function loadLedger(reset = false) {
  try {
    const after = reset ? 0 : (nextAfter.value ?? 0)
    const res = await teamAPI.listSubscriptionLedger(props.team.id, { after, limit: 30 })
    if (reset) {
      ledger.value = res.items
    } else {
      ledger.value = [...ledger.value, ...res.items]
    }
    nextAfter.value = res.next_after
  } catch {
    if (reset) {
      ledger.value = []
      nextAfter.value = null
    }
  }
}

async function handleSelectPolicy(nextPolicy: TeamOveragePolicy) {
  if (!canEditPolicy.value || nextPolicy === selectedPolicy.value) return
  if (props.subscription?.policy_version == null) return
  savingPolicy.value = true
  try {
    const req = () =>
      teamAPI.updateSubscriptionPolicy(props.team.id, {
        overage_policy: nextPolicy,
        expected_policy_version: props.subscription!.policy_version!,
      })
    if (nextPolicy === 'fallback_balance') {
      await stepUp.run(req)
    } else {
      await req()
    }
    appStore.showSuccess(t('team.subscription.policyUpdated'))
    emit('refresh')
    void loadLedger(true)
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    savingPolicy.value = false
  }
}

function openAssignModal(seat: TeamSubscriptionSeat) {
  assignTargetSeat.value = seat
  assignMemberId.value = seat.assigned_user_id ?? 0
}

async function submitAssignSeat() {
  if (!assignTargetSeat.value) return
  assigningSeat.value = true
  try {
    await teamAPI.assignSeat(props.team.id, assignTargetSeat.value.id, {
      user_id: assignMemberId.value > 0 ? assignMemberId.value : null,
      expected_assignment_version: assignTargetSeat.value.assignment_version,
    })
    appStore.showSuccess(t('team.subscription.assignSuccess'))
    assignTargetSeat.value = null
    emit('refresh')
    void loadLedger(true)
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    assigningSeat.value = false
  }
}

function handleCloseRedeemDialog() {
  showRedeemDialog.value = false
  emit('clear-redeem-code')
}

function handleRedeemed() {
  emit('refresh')
  void loadLedger(true)
}

watch(
  () => props.team.id,
  () => {
    void loadLedger(true)
  }
)

watch(
  () => props.openRedeemNonce,
  (val) => {
    if (val && val > 0 && props.subscriptionWritesEnabled && props.team.status === 'active') {
      showRedeemDialog.value = true
    }
  }
)

onMounted(() => {
  void loadLedger(true)
  if (props.initialRedeemCode && props.subscriptionWritesEnabled && props.team.status === 'active') {
    showRedeemDialog.value = true
  }
})
</script>
