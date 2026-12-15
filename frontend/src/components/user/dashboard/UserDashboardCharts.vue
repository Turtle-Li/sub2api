<template>
  <div class="grid grid-cols-1 gap-5 lg:grid-cols-12">
    <!-- Left 7 cols: Trend chart with integrated pill range & granularity controls -->
    <div class="us-stat-tile relative flex flex-col justify-between overflow-hidden p-5 lg:col-span-7">
      <div v-if="loading" class="absolute inset-0 z-10 flex items-center justify-center bg-black/35 backdrop-blur-sm">
        <LoadingSpinner size="md" />
      </div>

      <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
        <div>
          <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('dashboard.tokenUsageTrend') }}</h3>
          <p class="mt-0.5 text-xs text-gray-500 dark:text-zinc-400">{{ startDate }} → {{ endDate }}</p>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <div class="inline-flex items-center rounded-full border border-gray-200 bg-gray-50 p-0.5 text-[11px] dark:border-white/10 dark:bg-white/[0.04]">
            <button
              type="button"
              class="rounded-full px-2.5 py-1 font-medium transition-colors"
              :class="activePreset === '7d' ? 'bg-gray-900 text-white dark:bg-white/15 dark:text-white' : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'"
              @click="applyPreset(6, 'day')"
            >
              7D
            </button>
            <button
              type="button"
              class="rounded-full px-2.5 py-1 font-medium transition-colors"
              :class="activePreset === '30d' ? 'bg-gray-900 text-white dark:bg-white/15 dark:text-white' : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'"
              @click="applyPreset(29, 'day')"
            >
              30D
            </button>
            <button
              type="button"
              class="rounded-full px-2.5 py-1 font-medium transition-colors"
              :class="granularity === 'hour' ? 'bg-gray-900 text-white dark:bg-white/15 dark:text-white' : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'"
              @click="toggleGranularity('hour')"
            >
              {{ t('dashboard.hour') }}
            </button>
          </div>
          <button
            type="button"
            :disabled="loading"
            :title="t('common.refresh')"
            class="inline-flex h-7 w-7 items-center justify-center rounded-full border border-gray-200 bg-white text-gray-500 transition-colors hover:text-gray-900 dark:border-white/10 dark:bg-white/[0.04] dark:text-zinc-400 dark:hover:text-white"
            @click="$emit('refresh')"
          >
            <Icon name="refresh" size="xs" :class="loading ? 'animate-spin' : ''" />
          </button>
        </div>
      </div>

      <div class="h-56 w-full">
        <Line v-if="trendChartData" :data="trendChartData" :options="lineOptions" />
        <div v-else class="flex h-full items-center justify-center text-sm text-gray-500 dark:text-zinc-400">
          {{ t('dashboard.noDataAvailable') }}
        </div>
      </div>
    </div>

    <!-- Right 5 cols: Model Spend Share Horizontal Progress Bars (Style A 02-dashboard.png) -->
    <div class="us-stat-tile relative flex flex-col justify-between overflow-hidden p-5 lg:col-span-5">
      <div v-if="loading" class="absolute inset-0 z-10 flex items-center justify-center bg-black/35 backdrop-blur-sm">
        <LoadingSpinner size="md" />
      </div>

      <div class="mb-4 flex items-center justify-between gap-2">
        <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('dashboard.modelDistribution') }}</h3>
        <span class="font-mono text-[11px] text-gray-400 dark:text-zinc-500">Top {{ rankedModels.length }}</span>
      </div>

      <div v-if="rankedModels.length > 0" class="flex-1 space-y-4">
        <div v-for="(item, idx) in rankedModels" :key="item.model" class="space-y-1.5">
          <div class="flex items-center justify-between gap-2 text-xs">
            <span class="truncate font-mono font-medium text-gray-900 dark:text-zinc-100" :title="item.model">
              {{ item.model }}
            </span>
            <span class="shrink-0 font-mono tabular-nums text-gray-500 dark:text-zinc-400" :title="`${formatNumber(item.requests)} req · ${formatTokens(item.total_tokens)} tokens`">
              <span class="text-gray-700 dark:text-zinc-200">{{ item.share }}%</span>
              <span class="mx-1 text-gray-300 dark:text-zinc-600">·</span>
              <span class="text-emerald-600 dark:text-emerald-400">${{ formatCost(item.actual_cost) }}</span>
            </span>
          </div>
          <div class="h-1.5 w-full overflow-hidden rounded-full bg-gray-100 dark:bg-white/[0.07]">
            <div
              class="h-full rounded-full transition-all duration-500"
              :class="barGradients[idx % barGradients.length]"
              :style="{ width: `${Math.max(item.share, 4)}%` }"
            ></div>
          </div>
          <div class="flex items-center justify-between font-mono text-[10.5px] tabular-nums text-gray-400 dark:text-zinc-500">
            <span>{{ formatNumber(item.requests) }} req · {{ formatTokens(item.total_tokens) }} tok</span>
            <span>{{ t('dashboard.standard') }} ${{ formatCost(item.cost) }}</span>
          </div>
        </div>
      </div>
      <div v-else class="flex flex-1 items-center justify-center py-10 text-sm text-gray-500 dark:text-zinc-400">
        {{ t('dashboard.noDataAvailable') }}
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import Icon from '@/components/icons/Icon.vue'
import { Line } from 'vue-chartjs'
import type { TrendDataPoint, ModelStat } from '@/types'
import {
  formatCostFixed as formatCost,
  formatDateLocalInput,
  formatNumberLocaleString as formatNumber,
  formatTokensK as formatTokens,
} from '@/utils/format'
import {
  Chart as ChartJS,
  CategoryScale,
  LinearScale,
  PointElement,
  LineElement,
  Title,
  Tooltip,
  Legend,
  Filler,
} from 'chart.js'

ChartJS.register(CategoryScale, LinearScale, PointElement, LineElement, Title, Tooltip, Legend, Filler)

const props = defineProps<{
  loading: boolean
  startDate: string
  endDate: string
  granularity: string
  trend: TrendDataPoint[]
  models: ModelStat[]
}>()

const emit = defineEmits([
  'update:startDate',
  'update:endDate',
  'update:granularity',
  'dateRangeChange',
  'granularityChange',
  'refresh',
])

const { t } = useI18n()

const barGradients = [
  'bg-gradient-to-r from-violet-500 to-sky-400',
  'bg-gradient-to-r from-indigo-400 to-violet-400',
  'bg-gradient-to-r from-emerald-400 to-cyan-400',
  'bg-gradient-to-r from-fuchsia-400 to-rose-400',
  'bg-gradient-to-r from-amber-400 to-orange-400',
]

const activePreset = computed(() => {
  if (props.granularity === 'hour') return 'hour'
  const diffDays = Math.round(
    (new Date(props.endDate).getTime() - new Date(props.startDate).getTime()) / 86400000
  )
  return diffDays >= 25 ? '30d' : '7d'
})

function applyPreset(daysBack: number, nextGranularity: 'day' | 'hour') {
  const end = formatDateLocalInput(new Date())
  const start = formatDateLocalInput(new Date(Date.now() - daysBack * 86400000))
  emit('update:startDate', start)
  emit('update:endDate', end)
  emit('update:granularity', nextGranularity)
  emit('dateRangeChange', { startDate: start, endDate: end })
}

function toggleGranularity(nextGranularity: 'day' | 'hour') {
  emit('update:granularity', nextGranularity)
  emit('granularityChange')
}

const rankedModels = computed(() => {
  const list = [...(props.models || [])].sort(
    (a, b) => (b.actual_cost || b.total_tokens) - (a.actual_cost || a.total_tokens)
  )
  const totalBase = list.reduce((sum, m) => sum + (m.actual_cost > 0 ? m.actual_cost : m.total_tokens), 0) || 1
  return list.slice(0, 5).map((m) => {
    const val = m.actual_cost > 0 ? m.actual_cost : m.total_tokens
    return {
      ...m,
      share: Math.round((val / totalBase) * 100),
    }
  })
})

const trendChartData = computed(() => {
  if (!props.trend?.length) return null
  return {
    labels: props.trend.map((p) => p.date),
    datasets: [
      {
        label: 'Total Tokens',
        data: props.trend.map((p) => p.total_tokens),
        borderColor: '#a78bfa',
        backgroundColor: (ctx: any) => {
          const chart = ctx.chart
          const { ctx: canvasCtx, chartArea } = chart
          if (!chartArea) return 'rgba(167, 139, 250, 0.16)'
          const grad = canvasCtx.createLinearGradient(0, chartArea.top, 0, chartArea.bottom)
          grad.addColorStop(0, 'rgba(167, 139, 250, 0.28)')
          grad.addColorStop(1, 'rgba(167, 139, 250, 0.01)')
          return grad
        },
        fill: true,
        tension: 0.38,
        borderWidth: 2.2,
        pointRadius: 3,
        pointHoverRadius: 5,
        pointBackgroundColor: '#e9d5ff',
        pointBorderColor: '#8b5cf6',
      },
      {
        label: 'Cache Read',
        data: props.trend.map((p) => p.cache_read_tokens || 0),
        borderColor: '#38bdf8',
        backgroundColor: 'transparent',
        fill: false,
        tension: 0.38,
        borderWidth: 1.5,
        borderDash: [4, 4],
        pointRadius: 0,
        pointHoverRadius: 4,
      },
    ],
  }
})

const lineOptions = {
  responsive: true,
  maintainAspectRatio: false,
  interaction: { mode: 'index' as const, intersect: false },
  plugins: {
    legend: {
      display: true,
      align: 'end' as const,
      labels: {
        color: '#9ca3af',
        boxWidth: 8,
        boxHeight: 8,
        usePointStyle: true,
        font: { size: 11 },
      },
    },
    tooltip: {
      backgroundColor: 'rgba(13, 15, 24, 0.94)',
      borderColor: 'rgba(255, 255, 255, 0.12)',
      borderWidth: 1,
      titleColor: '#f5f5f7',
      bodyColor: '#d4d4dc',
      padding: 10,
      callbacks: {
        label: (ctx: any) => `${ctx.dataset.label}: ${formatTokens(ctx.parsed.y)}`,
      },
    },
  },
  scales: {
    x: {
      grid: { display: false },
      ticks: { color: '#71717a', font: { size: 11 } },
      border: { display: false },
    },
    y: {
      grid: { color: 'rgba(255, 255, 255, 0.05)' },
      ticks: {
        color: '#71717a',
        font: { size: 11 },
        callback: (v: any) => formatTokens(Number(v)),
      },
      border: { display: false },
    },
  },
}
</script>
