<template>
  <AppLayout>
    <div class="mx-auto max-w-6xl space-y-8 pb-10">
      <!-- Editorial Header -->
      <header class="border-b border-gray-200/80 pb-6 dark:border-white/[0.08]">
        <div class="inline-flex items-center gap-2 rounded-full border border-violet-500/20 bg-violet-500/10 px-3 py-1 text-xs font-medium text-violet-600 dark:text-violet-300">
          <Icon name="dollar" size="xs" />
          <span>{{ t('affiliate.stats.rebateRate') }}</span>
        </div>
        <h1 class="mt-2.5 text-2xl font-semibold tracking-tight text-gray-900 dark:text-white sm:text-3xl">
          {{ t('affiliate.title') }}
        </h1>
        <p class="mt-1.5 max-w-2xl text-sm text-gray-500 dark:text-slate-400">
          {{ t('affiliate.description') }}
        </p>
      </header>

      <div v-if="loading" class="flex justify-center py-16">
        <div
          class="h-8 w-8 animate-spin rounded-full border-2 border-violet-500 border-t-transparent"
        ></div>
      </div>

      <template v-else-if="detail">
        <!-- Frameless Editorial 4-Column Metric Strip -->
        <section class="grid grid-cols-2 gap-y-6 border-b border-gray-200/80 pb-7 dark:border-white/[0.08] lg:grid-cols-4 lg:divide-x lg:divide-gray-200/80 lg:dark:divide-white/[0.08]">
          <div class="pr-4">
            <p class="text-xs font-medium text-gray-500 dark:text-slate-400">
              {{ t('affiliate.stats.rebateRate') }}
            </p>
            <p class="mt-1.5 text-3xl font-bold tracking-tight tabular-nums text-violet-600 dark:text-violet-300">
              {{ formattedRebateRate }}<span class="ml-0.5 text-lg font-medium">%</span>
            </p>
            <p class="mt-1 text-xs text-gray-400 dark:text-slate-500">
              {{ t('affiliate.stats.rebateRateHint') }}
            </p>
          </div>

          <div class="lg:px-6">
            <p class="text-xs font-medium text-gray-500 dark:text-slate-400">{{ t('affiliate.stats.invitedUsers') }}</p>
            <p class="mt-1.5 text-3xl font-bold tracking-tight tabular-nums text-gray-900 dark:text-white">
              {{ formatCount(detail.aff_count) }}
            </p>
          </div>

          <div class="pr-4 lg:px-6">
            <p class="text-xs font-medium text-gray-500 dark:text-slate-400">{{ t('affiliate.stats.frozenQuota') }}</p>
            <p class="mt-1.5 text-3xl font-bold tracking-tight tabular-nums text-amber-600 dark:text-amber-400">
              {{ formatCurrency(detail.aff_frozen_quota) }}
            </p>
            <p class="mt-1 text-xs text-gray-400 dark:text-slate-500">
              {{ freezeCycleHint }}
            </p>
          </div>

          <div class="lg:pl-6">
            <p class="text-xs font-medium text-gray-500 dark:text-slate-400">{{ t('affiliate.stats.autoCreditedQuota') }}</p>
            <p class="mt-1.5 text-3xl font-bold tracking-tight tabular-nums text-emerald-600 dark:text-emerald-400">
              {{ formatCurrency(autoCreditedQuota) }}
            </p>
            <p class="mt-1 text-xs text-gray-400 dark:text-slate-500">
              {{ t('affiliate.stats.totalQuota') }}: {{ formatCurrency(detail.aff_history_quota) }}
            </p>
          </div>
        </section>

        <!-- Invite Code & Link Spotlight Stage -->
        <section class="relative overflow-hidden rounded-3xl border border-gray-200/80 bg-white p-6 dark:border-white/[0.08] dark:bg-[#1b202e]/90 sm:p-8">
          <div
            aria-hidden="true"
            class="pointer-events-none absolute -top-24 left-1/2 h-52 w-[480px] -translate-x-1/2 rounded-full opacity-0 blur-3xl dark:opacity-100"
            style="background: radial-gradient(circle, rgba(139, 92, 246, 0.2), rgba(56, 189, 248, 0.08) 55%, transparent 75%)"
          ></div>

          <div class="relative space-y-6">
            <div class="grid gap-5 md:grid-cols-2">
              <div class="space-y-2">
                <p class="text-xs font-medium uppercase tracking-wider text-gray-500 dark:text-slate-400">{{ t('affiliate.yourCode') }}</p>
                <div class="flex flex-col items-stretch gap-2 rounded-2xl border border-gray-200 bg-gray-50/80 p-2 pl-4 dark:border-white/[0.1] dark:bg-[#131723]/90 sm:flex-row sm:items-center">
                  <code class="min-w-0 break-all font-mono text-sm font-semibold text-gray-900 dark:text-white sm:flex-1 sm:truncate">{{ detail.aff_code }}</code>
                  <button
                    class="inline-flex w-full items-center justify-center gap-1.5 rounded-xl bg-gray-900 px-4 py-2 text-xs font-semibold text-white transition-colors hover:bg-gray-800 dark:bg-white dark:text-[#07080c] dark:hover:bg-slate-200 sm:w-auto sm:shrink-0"
                    @click="copyCode"
                  >
                    <Icon name="copy" size="sm" />
                    <span>{{ t('affiliate.copyCode') }}</span>
                  </button>
                </div>
              </div>

              <div class="space-y-2">
                <p class="text-xs font-medium uppercase tracking-wider text-gray-500 dark:text-slate-400">{{ t('affiliate.inviteLink') }}</p>
                <div class="flex flex-col items-stretch gap-2 rounded-2xl border border-gray-200 bg-gray-50/80 p-2 pl-4 dark:border-white/[0.1] dark:bg-[#131723]/90 sm:flex-row sm:items-center">
                  <code class="min-w-0 break-all font-mono text-sm text-gray-700 dark:text-slate-200 sm:flex-1 sm:truncate">{{ inviteLink }}</code>
                  <button
                    class="inline-flex w-full items-center justify-center gap-1.5 rounded-xl bg-gray-900 px-4 py-2 text-xs font-semibold text-white transition-colors hover:bg-gray-800 dark:bg-white dark:text-[#07080c] dark:hover:bg-slate-200 sm:w-auto sm:shrink-0"
                    @click="copyInviteLink"
                  >
                    <Icon name="copy" size="sm" />
                    <span>{{ t('affiliate.copyLink') }}</span>
                  </button>
                </div>
              </div>
            </div>

            <!-- Subtle Rules Grid -->
            <div class="rounded-2xl border border-gray-200/70 bg-gray-50/70 p-4 dark:border-white/[0.07] dark:bg-white/[0.025]">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <p class="text-xs font-semibold uppercase tracking-wider text-violet-600 dark:text-violet-300">{{ t('affiliate.tips.title') }}</p>
                <span class="inline-flex items-center gap-1.5 rounded-full bg-emerald-500/10 px-2.5 py-0.5 text-[11px] font-medium text-emerald-700 dark:text-emerald-300">
                  <span class="h-1.5 w-1.5 rounded-full bg-emerald-500"></span>
                  {{ t('affiliate.autoCreditBadge') }}
                </span>
              </div>
              <ul class="mt-3 grid gap-3 text-xs leading-relaxed text-gray-600 dark:text-slate-300 sm:grid-cols-2">
                <li class="flex gap-2.5">
                  <span class="font-mono text-violet-500 dark:text-violet-400">01</span>
                  <span>{{ t('affiliate.tips.line1') }}</span>
                </li>
                <li class="flex gap-2.5">
                  <span class="font-mono text-violet-500 dark:text-violet-400">02</span>
                  <span>{{ t('affiliate.tips.line2', { rate: `${formattedRebateRate}%` }) }}</span>
                </li>
                <li class="flex gap-2.5">
                  <span class="font-mono text-emerald-600 dark:text-emerald-400">03</span>
                  <span>{{ autoCreditRuleLine }}</span>
                </li>
                <li class="flex gap-2.5">
                  <span class="font-mono text-amber-500 dark:text-amber-400">04</span>
                  <span>{{ t('affiliate.tips.line4') }}</span>
                </li>
              </ul>
            </div>
          </div>
        </section>

        <!-- Records & Invitees Switchable Section -->
        <section class="space-y-4">
          <div class="flex flex-wrap items-center justify-between gap-3">
            <div class="inline-flex rounded-2xl border border-gray-200/80 bg-gray-100/80 p-1 dark:border-white/[0.08] dark:bg-white/[0.04]">
              <button
                type="button"
                data-test="affiliate-tab-records"
                :class="[
                  'inline-flex items-center gap-2 rounded-xl px-4 py-1.5 text-sm font-medium transition-all',
                  activeTab === 'records'
                    ? 'bg-white text-gray-900 shadow-sm dark:bg-[#23293a] dark:text-white'
                    : 'text-gray-500 hover:text-gray-800 dark:text-slate-400 dark:hover:text-slate-200'
                ]"
                @click="activeTab = 'records'"
              >
                <span>{{ t('affiliate.records.title') }}</span>
                <span class="rounded-full bg-gray-100 px-2 py-0.5 text-xs tabular-nums text-gray-600 dark:bg-white/[0.08] dark:text-slate-300">
                  {{ rebateRecords.length }}
                </span>
              </button>
              <button
                type="button"
                data-test="affiliate-tab-invitees"
                :class="[
                  'inline-flex items-center gap-2 rounded-xl px-4 py-1.5 text-sm font-medium transition-all',
                  activeTab === 'invitees'
                    ? 'bg-white text-gray-900 shadow-sm dark:bg-[#23293a] dark:text-white'
                    : 'text-gray-500 hover:text-gray-800 dark:text-slate-400 dark:hover:text-slate-200'
                ]"
                @click="activeTab = 'invitees'"
              >
                <span>{{ t('affiliate.invitees.title') }}</span>
                <span class="rounded-full bg-gray-100 px-2 py-0.5 text-xs tabular-nums text-gray-600 dark:bg-white/[0.08] dark:text-slate-300">
                  {{ detail.invitees.length }}
                </span>
              </button>
            </div>

            <button
              type="button"
              class="inline-flex items-center gap-1.5 rounded-xl border border-gray-200/80 bg-white px-3 py-1.5 text-xs font-medium text-gray-600 transition-colors hover:bg-gray-50 dark:border-white/[0.08] dark:bg-[#1b202e]/90 dark:text-slate-300 dark:hover:bg-white/[0.06]"
              :disabled="refreshing"
              @click="refreshAffiliateDetail"
            >
              <Icon name="refresh" size="xs" :class="refreshing ? 'animate-spin' : ''" />
              <span>{{ t('common.refresh') }}</span>
            </button>
          </div>

          <!-- Rebate Records Table -->
          <template v-if="activeTab === 'records'">
            <div
              v-if="rebateRecords.length === 0"
              data-test="affiliate-records-empty"
              class="rounded-3xl border border-dashed border-gray-200 bg-gray-50/50 px-6 py-12 text-center text-sm text-gray-500 dark:border-white/[0.1] dark:bg-white/[0.015] dark:text-slate-400"
            >
              {{ t('affiliate.records.empty') }}
            </div>
            <div
              v-else
              data-test="affiliate-records-table"
              class="overflow-x-auto rounded-3xl border border-gray-200/80 bg-white dark:border-white/[0.08] dark:bg-[#1b202e]/90"
            >
              <table class="w-full min-w-[720px] text-left text-sm">
                <thead>
                  <tr class="border-b border-gray-100 text-xs uppercase tracking-wider text-gray-500 dark:border-white/[0.08] dark:text-slate-400">
                    <th class="px-5 py-3.5 font-medium">{{ t('affiliate.records.columns.source') }}</th>
                    <th class="px-4 py-3.5 font-medium">{{ t('affiliate.records.columns.invitee') }}</th>
                    <th class="px-4 py-3.5 text-right font-medium">{{ t('affiliate.records.columns.amount') }}</th>
                    <th class="px-4 py-3.5 font-medium">{{ t('affiliate.records.columns.status') }}</th>
                    <th class="px-5 py-3.5 font-medium">{{ t('affiliate.records.columns.createdAt') }}</th>
                  </tr>
                </thead>
                <tbody class="divide-y divide-gray-100 dark:divide-white/[0.06]">
                  <tr
                    v-for="item in rebateRecords"
                    :key="item.id"
                    class="transition-colors hover:bg-gray-50/60 dark:hover:bg-white/[0.02]"
                  >
                    <td class="px-5 py-3.5">
                      <div class="flex flex-wrap items-center gap-1.5">
                        <span :class="sourceBadgeClass(item.source_type)">
                          {{ sourceTypeLabel(item.source_type) }}
                        </span>
                        <span
                          v-if="item.source_team_name"
                          class="inline-flex items-center rounded-md border border-indigo-200/80 bg-indigo-50/80 px-2 py-0.5 text-xs font-medium text-indigo-700 dark:border-indigo-400/20 dark:bg-indigo-500/10 dark:text-indigo-300"
                        >
                          {{ item.source_team_name }}
                        </span>
                      </div>
                    </td>
                    <td class="px-4 py-3.5">
                      <div class="font-medium text-gray-900 dark:text-white">{{ item.invitee_email || '-' }}</div>
                      <div v-if="item.invitee_username" class="text-xs text-gray-500 dark:text-slate-400">
                        {{ item.invitee_username }}
                      </div>
                    </td>
                    <td class="px-4 py-3.5 text-right font-mono tabular-nums">
                      <div
                        :class="[
                          'font-semibold',
                          item.settlement_status === 'cancelled'
                            ? 'text-gray-400 line-through dark:text-slate-500'
                            : 'text-emerald-600 dark:text-emerald-400'
                        ]"
                      >
                        {{ formatCurrency(item.settlement_status === 'cancelled' ? item.amount : item.effective_amount) }}
                      </div>
                      <div
                        v-if="item.cancelled_amount > 0 && item.settlement_status !== 'cancelled'"
                        class="text-xs text-rose-500 dark:text-rose-400"
                      >
                        {{ t('affiliate.records.cancelledPartial', { amount: formatCurrency(item.cancelled_amount) }) }}
                      </div>
                    </td>
                    <td class="px-4 py-3.5">
                      <span :class="statusBadgeClass(item.settlement_status)">
                        {{ statusLabel(item.settlement_status) }}
                      </span>
                      <div v-if="item.settlement_status === 'frozen' && item.frozen_until" class="mt-1 font-mono text-xs text-gray-500 dark:text-slate-400">
                        {{ t('affiliate.records.expectedAt', { time: formatDateTime(item.frozen_until) }) }}
                      </div>
                      <div v-else-if="item.settlement_status === 'settled' && item.settled_at" class="mt-1 font-mono text-xs text-gray-500 dark:text-slate-400">
                        {{ t('affiliate.records.creditedAt', { time: formatDateTime(item.settled_at) }) }}
                      </div>
                    </td>
                    <td class="px-5 py-3.5 font-mono text-xs text-gray-500 dark:text-slate-400">
                      {{ formatDateTime(item.created_at) || '-' }}
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </template>

          <!-- Invitees Table -->
          <template v-else>
            <div
              v-if="detail.invitees.length === 0"
              class="rounded-3xl border border-dashed border-gray-200 bg-gray-50/50 px-6 py-12 text-center text-sm text-gray-500 dark:border-white/[0.1] dark:bg-white/[0.015] dark:text-slate-400"
            >
              {{ t('affiliate.invitees.empty') }}
            </div>
            <div v-else class="overflow-x-auto rounded-3xl border border-gray-200/80 bg-white dark:border-white/[0.08] dark:bg-[#1b202e]/90">
              <table class="w-full min-w-[560px] text-left text-sm">
                <thead>
                  <tr class="border-b border-gray-100 text-xs uppercase tracking-wider text-gray-500 dark:border-white/[0.08] dark:text-slate-400">
                    <th class="px-5 py-3.5 font-medium">{{ t('affiliate.invitees.columns.email') }}</th>
                    <th class="px-4 py-3.5 font-medium">{{ t('affiliate.invitees.columns.username') }}</th>
                    <th class="px-4 py-3.5 text-right font-medium">{{ t('affiliate.invitees.columns.rebate') }}</th>
                    <th class="px-5 py-3.5 font-medium">{{ t('affiliate.invitees.columns.joinedAt') }}</th>
                  </tr>
                </thead>
                <tbody class="divide-y divide-gray-100 dark:divide-white/[0.06]">
                  <tr
                    v-for="item in detail.invitees"
                    :key="item.user_id"
                    class="transition-colors hover:bg-gray-50/60 dark:hover:bg-white/[0.02]"
                  >
                    <td class="px-5 py-3.5 font-medium text-gray-900 dark:text-white">{{ item.email || '-' }}</td>
                    <td class="px-4 py-3.5 text-gray-600 dark:text-slate-300">{{ item.username || '-' }}</td>
                    <td class="px-4 py-3.5 text-right font-mono font-semibold tabular-nums text-emerald-600 dark:text-emerald-400">{{ formatCurrency(item.total_rebate) }}</td>
                    <td class="px-5 py-3.5 font-mono text-xs text-gray-500 dark:text-slate-400">{{ formatDateTime(item.created_at) || '-' }}</td>
                  </tr>
                </tbody>
              </table>
            </div>
          </template>
        </section>
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import userAPI from '@/api/user'
import type { AffiliateUserRebateRecord, UserAffiliateDetail } from '@/types'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { useClipboard } from '@/composables/useClipboard'
import { formatCurrency, formatDateTime } from '@/utils/format'
import { extractApiErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const { copyToClipboard } = useClipboard()

const loading = ref(true)
const refreshing = ref(false)
const activeTab = ref<'records' | 'invitees'>('records')
const detail = ref<UserAffiliateDetail | null>(null)

const inviteLink = computed(() => {
  if (!detail.value) return ''
  if (typeof window === 'undefined') return `/register?aff=${encodeURIComponent(detail.value.aff_code)}`
  return `${window.location.origin}/register?aff=${encodeURIComponent(detail.value.aff_code)}`
})

const formattedRebateRate = computed(() => {
  const v = detail.value?.effective_rebate_rate_percent ?? 0
  const rounded = Math.round(v * 100) / 100
  return Number.isInteger(rounded) ? String(rounded) : rounded.toString()
})

const autoCreditedQuota = computed(() => {
  if (!detail.value) return 0
  if (typeof detail.value.auto_credited_quota === 'number') {
    return detail.value.auto_credited_quota
  }
  return Math.max(0, (detail.value.aff_history_quota ?? 0) - (detail.value.aff_frozen_quota ?? 0))
})

const freezeHours = computed(() => {
  const hours = detail.value?.rebate_freeze_hours
  return typeof hours === 'number' && hours >= 0 ? hours : 168
})

const formattedFreezeDuration = computed(() => {
  const hours = freezeHours.value
  if (hours <= 0) return t('affiliate.freezeDuration.instant')
  if (hours % 24 === 0) {
    return t('affiliate.freezeDuration.days', { days: hours / 24, hours })
  }
  return t('affiliate.freezeDuration.hours', { hours })
})

const freezeCycleHint = computed(() => {
  if (freezeHours.value <= 0) {
    return t('affiliate.stats.frozenQuotaInstantHint')
  }
  return t('affiliate.stats.frozenQuotaAutoHint', { duration: formattedFreezeDuration.value })
})

const autoCreditRuleLine = computed(() => {
  if (freezeHours.value <= 0) {
    return t('affiliate.tips.line3Instant')
  }
  return t('affiliate.tips.line3', { duration: formattedFreezeDuration.value })
})

const rebateRecords = computed<AffiliateUserRebateRecord[]>(() => detail.value?.records ?? [])

function formatCount(value: number): string {
  return value.toLocaleString()
}

function sourceTypeLabel(sourceType: string): string {
  const key = sourceType || 'legacy'
  return t(`affiliate.sourceTypes.${key}`, t('affiliate.sourceTypes.legacy'))
}

function sourceBadgeClass(sourceType: string): string {
  const base = 'inline-flex items-center rounded-full px-2.5 py-0.5 text-xs font-medium'
  if (sourceType === 'team_recharge' || sourceType === 'team_admin_adjust') {
    return `${base} bg-violet-50 text-violet-700 dark:bg-violet-500/15 dark:text-violet-300`
  }
  if (sourceType === 'redeem_code') {
    return `${base} bg-sky-50 text-sky-700 dark:bg-sky-500/15 dark:text-sky-300`
  }
  if (sourceType === 'admin_recharge') {
    return `${base} bg-amber-50 text-amber-700 dark:bg-amber-500/15 dark:text-amber-300`
  }
  return `${base} bg-gray-100 text-gray-700 dark:bg-white/[0.08] dark:text-slate-200`
}

function statusLabel(status: string): string {
  if (status === 'frozen') return t('affiliate.settlementStatus.frozen')
  if (status === 'cancelled') return t('affiliate.settlementStatus.cancelled')
  return t('affiliate.settlementStatus.settled')
}

function statusBadgeClass(status: string): string {
  const base = 'inline-flex items-center rounded-full px-2.5 py-0.5 text-xs font-medium'
  if (status === 'frozen') {
    return `${base} bg-amber-50 text-amber-700 dark:bg-amber-500/15 dark:text-amber-300`
  }
  if (status === 'cancelled') {
    return `${base} bg-rose-50 text-rose-700 dark:bg-rose-500/15 dark:text-rose-300`
  }
  return `${base} bg-emerald-50 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300`
}

async function loadAffiliateDetail(silent = false): Promise<void> {
  if (!silent) {
    loading.value = true
  }
  try {
    const next = await userAPI.getAffiliateDetail()
    detail.value = next
    if ((next.records?.length ?? 0) === 0 && (next.invitees?.length ?? 0) > 0) {
      activeTab.value = 'invitees'
    }
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t('affiliate.loadFailed')))
  } finally {
    if (!silent) {
      loading.value = false
    }
  }
}

async function refreshAffiliateDetail(): Promise<void> {
  if (refreshing.value) return
  refreshing.value = true
  try {
    await Promise.all([
      loadAffiliateDetail(true),
      authStore.refreshUser().catch(() => undefined),
    ])
  } finally {
    refreshing.value = false
  }
}

async function copyCode(): Promise<void> {
  if (!detail.value?.aff_code) return
  await copyToClipboard(detail.value.aff_code, t('affiliate.codeCopied'))
}

async function copyInviteLink(): Promise<void> {
  if (!inviteLink.value) return
  await copyToClipboard(inviteLink.value, t('affiliate.linkCopied'))
}

onMounted(() => {
  void loadAffiliateDetail()
})
</script>
