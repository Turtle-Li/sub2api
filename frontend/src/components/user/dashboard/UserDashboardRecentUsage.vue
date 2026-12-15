<template>
  <div class="us-stat-tile overflow-hidden">
    <div class="flex items-center justify-between border-b border-gray-100 px-5 py-4 dark:border-white/[0.07]">
      <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('dashboard.recentUsage') }}</h2>
      <router-link
        to="/usage"
        class="inline-flex items-center gap-1 text-xs font-medium text-violet-600 transition-colors hover:text-violet-500 dark:text-violet-300 dark:hover:text-violet-200"
      >
        {{ t('dashboard.viewAllUsage') }}
        <span aria-hidden="true">→</span>
      </router-link>
    </div>

    <div class="px-5 py-3">
      <div v-if="loading" class="flex items-center justify-center py-12">
        <LoadingSpinner size="lg" />
      </div>
      <div v-else-if="data.length === 0" class="py-8">
        <EmptyState :title="t('dashboard.noUsageRecords')" :description="t('dashboard.startUsingApi')" />
      </div>
      <div v-else class="overflow-x-auto">
        <table class="w-full text-left text-xs">
          <thead>
            <tr class="border-b border-gray-100 text-[11px] font-medium text-gray-400 dark:border-white/[0.06] dark:text-zinc-500">
              <th class="pb-2.5 pr-4 font-medium">{{ t('dashboard.model') }}</th>
              <th class="px-3 pb-2.5 font-medium">Token (In / Out)</th>
              <th class="px-3 pb-2.5 text-right font-medium">{{ t('dashboard.avgResponse') }}</th>
              <th class="pb-2.5 pl-3 text-right font-medium">{{ t('dashboard.actual') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-white/[0.05]">
            <tr
              v-for="log in data"
              :key="log.id"
              class="transition-colors hover:bg-gray-50/70 dark:hover:bg-white/[0.025]"
            >
              <td class="py-3 pr-4">
                <p class="font-mono text-[12.5px] font-medium text-gray-900 dark:text-zinc-100">{{ log.model }}</p>
                <p class="mt-0.5 font-mono text-[10.5px] text-gray-400 dark:text-zinc-500">{{ formatDateTime(log.created_at) }}</p>
              </td>
              <td class="whitespace-nowrap px-3 py-3 font-mono tabular-nums text-gray-600 dark:text-zinc-300">
                {{ formatTokens(log.input_tokens) }} / {{ formatTokens(log.output_tokens) }}
              </td>
              <td class="whitespace-nowrap px-3 py-3 text-right font-mono tabular-nums text-emerald-600 dark:text-emerald-400">
                {{ log.duration_ms ? `${(log.duration_ms / 1000).toFixed(2)}s` : '—' }}
              </td>
              <td class="whitespace-nowrap py-3 pl-3 text-right font-mono font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ usageCurrencySymbol(log) }}{{ formatCost(log.actual_cost) }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import { formatDateTime, formatTokensK as formatTokens } from '@/utils/format'
import { usageCurrencySymbol } from '@/utils/usagePricing'
import type { UsageLog } from '@/types'

defineProps<{
  data: UsageLog[]
  loading: boolean
}>()
const { t } = useI18n()
const formatCost = (c: number) => c.toFixed(4)
</script>
