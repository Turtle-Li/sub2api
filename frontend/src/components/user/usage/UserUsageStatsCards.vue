<template>
  <!-- Frameless Jimeng-style Bill Masthead (De-boxed) -->
  <div class="flex flex-col justify-between gap-4 border-b border-gray-200/80 pb-5 dark:border-white/[0.08] lg:flex-row lg:items-end">
    <div class="min-w-0">
      <div class="flex flex-wrap items-center gap-2.5">
        <span class="text-xs font-medium text-gray-500 dark:text-zinc-400">{{ t('usage.totalCost') }}</span>
        <span
          v-if="savedPercent > 0"
          class="rounded-full border border-emerald-500/25 bg-emerald-500/12 px-2 py-0.5 font-mono text-[10.5px] font-medium text-emerald-600 dark:text-emerald-300"
        >
          -{{ savedPercent }}% · {{ isEn ? 'Saved' : '已省' }} ${{ formatCost(savedAmount) }}
        </span>
      </div>

      <div class="mt-2 flex flex-wrap items-baseline gap-3">
        <p class="font-mono text-4xl font-bold leading-none tracking-tight tabular-nums text-gray-900 dark:text-white">
          ${{ formatCost(stats.total_actual_cost) }}
        </p>
        <span
          v-if="savedAmount > 0.0001"
          class="font-mono text-sm tabular-nums text-gray-400 dark:text-zinc-500"
          :class="strikeStandardCost ? 'line-through' : ''"
        >
          ${{ formatCost(stats.total_cost) }}
        </span>
      </div>
    </div>

    <!-- Clean Inline Secondary Metrics (No Heavy Boxes) -->
    <div class="flex flex-wrap items-center gap-x-6 gap-y-2 text-xs">
      <div>
        <span class="text-gray-400 dark:text-zinc-500">{{ t('usage.totalTokens') }}</span>
        <p class="mt-0.5 font-mono text-sm font-semibold tabular-nums text-gray-900 dark:text-zinc-100">
          {{ formatTokens(stats.total_tokens || 0) }}
          <span v-if="(stats.total_cache_tokens || 0) > 0" class="ml-1 text-[11px] font-normal text-sky-600 dark:text-sky-400">
            ({{ t('dashboard.cache') }} {{ formatTokens(stats.total_cache_tokens || 0) }})
          </span>
        </p>
      </div>

      <div class="hidden h-7 w-px bg-gray-200 dark:bg-white/[0.08] sm:block"></div>

      <div>
        <span class="text-gray-400 dark:text-zinc-500">{{ t('usage.totalRequests') }}</span>
        <p class="mt-0.5 font-mono text-sm font-semibold tabular-nums text-gray-900 dark:text-zinc-100">
          {{ (stats.total_requests || 0).toLocaleString() }}
          <span class="ml-1 text-[11px] font-normal text-gray-400 dark:text-zinc-500">
            · ~{{ avgTokensPerRequest }} tok/req
          </span>
        </p>
      </div>

      <div class="hidden h-7 w-px bg-gray-200 dark:bg-white/[0.08] sm:block"></div>

      <div>
        <span class="text-gray-400 dark:text-zinc-500">{{ t('usage.avgDuration') }}</span>
        <p class="mt-0.5 font-mono text-sm font-semibold tabular-nums text-emerald-600 dark:text-emerald-400">
          {{ formatDuration(stats.average_duration_ms || 0) }}
        </p>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { UsageStatsResponse } from '@/types'
import { formatTokensK as formatTokens } from '@/utils/format'

defineOptions({ name: 'UsageStatsCards' })

const props = withDefaults(
  defineProps<{
    stats: UsageStatsResponse
    showAccountCost?: boolean
    strikeStandardCost?: boolean
  }>(),
  {
    showAccountCost: false,
    strikeStandardCost: true,
  }
)

const { t, locale } = useI18n()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))

const savedAmount = computed(() => Math.max(0, (props.stats.total_cost || 0) - (props.stats.total_actual_cost || 0)))
const savedPercent = computed(() => {
  if (!props.stats.total_cost || savedAmount.value <= 0) return 0
  return Math.round((savedAmount.value / props.stats.total_cost) * 100)
})

const avgTokensPerRequest = computed(() => {
  if (!props.stats.total_requests) return '0'
  return formatTokens(Math.round((props.stats.total_tokens || 0) / props.stats.total_requests))
})

function formatCost(val: number): string {
  const n = Number(val || 0)
  if (n >= 10) return n.toFixed(2)
  if (n >= 1) return n.toFixed(3)
  return n.toFixed(4)
}

function formatDuration(ms: number): string {
  const n = Number(ms || 0)
  if (n >= 1000) return `${(n / 1000).toFixed(2)}s`
  return `${Math.round(n)}ms`
}
</script>
