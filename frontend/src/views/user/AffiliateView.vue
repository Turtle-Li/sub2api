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
            <p class="text-xs font-medium text-gray-500 dark:text-slate-400">{{ t('affiliate.stats.availableQuota') }}</p>
            <p class="mt-1.5 text-3xl font-bold tracking-tight tabular-nums text-emerald-600 dark:text-emerald-400">
              {{ formatCurrency(detail.aff_quota) }}
            </p>
          </div>

          <div class="lg:pl-6">
            <p class="text-xs font-medium text-gray-500 dark:text-slate-400">{{ t('affiliate.stats.totalQuota') }}</p>
            <p class="mt-1.5 text-3xl font-bold tracking-tight tabular-nums text-gray-900 dark:text-white">
              {{ formatCurrency(detail.aff_history_quota) }}
            </p>
            <p v-if="detail.aff_frozen_quota > 0" class="mt-1 text-xs text-amber-600 dark:text-amber-400">
              {{ t('affiliate.stats.frozenQuota') }}: {{ formatCurrency(detail.aff_frozen_quota) }}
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
              <p class="text-xs font-semibold uppercase tracking-wider text-violet-600 dark:text-violet-300">{{ t('affiliate.tips.title') }}</p>
              <ul class="mt-2.5 grid gap-2 text-xs leading-relaxed text-gray-600 dark:text-slate-300 sm:grid-cols-3">
                <li class="flex gap-2">
                  <span class="font-mono text-violet-500 dark:text-violet-400">01</span>
                  <span>{{ t('affiliate.tips.line1') }}</span>
                </li>
                <li class="flex gap-2">
                  <span class="font-mono text-violet-500 dark:text-violet-400">02</span>
                  <span>{{ t('affiliate.tips.line2', { rate: `${formattedRebateRate}%` }) }}</span>
                </li>
                <li class="flex gap-2">
                  <span class="font-mono text-violet-500 dark:text-violet-400">03</span>
                  <span>{{ t('affiliate.tips.line3') }}</span>
                </li>
                <li v-if="detail.aff_frozen_quota > 0" class="flex gap-2 sm:col-span-3">
                  <span class="font-mono text-amber-500 dark:text-amber-400">04</span>
                  <span>{{ t('affiliate.tips.line4') }}</span>
                </li>
              </ul>
            </div>
          </div>
        </section>

        <!-- Transfer Action Strip -->
        <section class="rounded-3xl border border-gray-200/80 bg-white p-6 dark:border-white/[0.08] dark:bg-[#1b202e]/90">
          <div class="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
            <div>
              <h2 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('affiliate.transfer.title') }}</h2>
              <p class="mt-1 text-sm text-gray-500 dark:text-slate-400">{{ t('affiliate.transfer.description') }}</p>
            </div>
            <button
              class="inline-flex shrink-0 items-center justify-center gap-2 rounded-2xl bg-gray-900 px-5 py-2.5 text-sm font-semibold text-white transition-all hover:bg-gray-800 disabled:cursor-not-allowed disabled:opacity-45 dark:bg-white dark:text-[#07080c] dark:hover:bg-slate-200"
              :disabled="transferring || detail.aff_quota <= 0"
              @click="transferQuota"
            >
              <Icon v-if="transferring" name="refresh" size="sm" class="animate-spin" />
              <Icon v-else name="dollar" size="sm" />
              <span>{{ transferring ? t('affiliate.transfer.transferring') : t('affiliate.transfer.button') }}</span>
            </button>
          </div>
          <p v-if="detail.aff_quota <= 0" class="mt-3 text-xs text-amber-600 dark:text-amber-400">
            {{ t('affiliate.transfer.empty') }}
          </p>
        </section>

        <!-- Invitees Table -->
        <section class="space-y-4">
          <h2 class="text-lg font-semibold tracking-tight text-gray-900 dark:text-white">{{ t('affiliate.invitees.title') }}</h2>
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
                  <td class="px-4 py-3.5 text-right font-mono font-semibold text-emerald-600 dark:text-emerald-400">{{ formatCurrency(item.total_rebate) }}</td>
                  <td class="px-5 py-3.5 font-mono text-xs text-gray-500 dark:text-slate-400">{{ formatDateTime(item.created_at) || '-' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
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
import type { UserAffiliateDetail } from '@/types'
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
const transferring = ref(false)
const detail = ref<UserAffiliateDetail | null>(null)

const inviteLink = computed(() => {
  if (!detail.value) return ''
  if (typeof window === 'undefined') return `/register?aff=${encodeURIComponent(detail.value.aff_code)}`
  return `${window.location.origin}/register?aff=${encodeURIComponent(detail.value.aff_code)}`
})

// Rebate rate is a percentage in the range [0, 100]; backend already clamps it.
// We trim trailing zeros (e.g. 20.00 → "20", 12.50 → "12.5") for a cleaner UI.
const formattedRebateRate = computed(() => {
  const v = detail.value?.effective_rebate_rate_percent ?? 0
  const rounded = Math.round(v * 100) / 100
  return Number.isInteger(rounded) ? String(rounded) : rounded.toString()
})

function formatCount(value: number): string {
  return value.toLocaleString()
}

async function loadAffiliateDetail(silent = false): Promise<void> {
  if (!silent) {
    loading.value = true
  }
  try {
    detail.value = await userAPI.getAffiliateDetail()
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t('affiliate.loadFailed')))
  } finally {
    if (!silent) {
      loading.value = false
    }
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

async function transferQuota(): Promise<void> {
  if (!detail.value || detail.value.aff_quota <= 0 || transferring.value) return
  transferring.value = true
  try {
    const resp = await userAPI.transferAffiliateQuota()
    appStore.showSuccess(t('affiliate.transfer.success', { amount: formatCurrency(resp.transferred_quota) }))
    await Promise.all([
      loadAffiliateDetail(true),
      authStore.refreshUser().catch(() => undefined),
    ])
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t('affiliate.transferFailed')))
  } finally {
    transferring.value = false
  }
}

onMounted(() => {
  void loadAffiliateDetail()
})
</script>
