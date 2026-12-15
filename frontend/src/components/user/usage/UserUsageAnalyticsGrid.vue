<template>
  <div class="space-y-3">
    <!-- Single Full-Width Apple/Jimeng Proportional Bar (Zero Heavy Chart Boxes) -->
    <div class="space-y-2.5">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-2">
          <div class="inline-flex rounded-full border border-gray-200 bg-white p-0.5 text-[11px] dark:border-white/10 dark:bg-white/[0.04]">
            <button
              type="button"
              class="rounded-full px-2.5 py-0.5 font-medium transition-colors"
              :class="dimension === 'model' ? 'bg-gray-900 text-white dark:bg-white/15 dark:text-white' : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'"
              @click="dimension = 'model'"
            >
              {{ t('dashboard.modelDistribution') }}
            </button>
            <button
              type="button"
              class="rounded-full px-2.5 py-0.5 font-medium transition-colors"
              :class="dimension === 'endpoint' ? 'bg-gray-900 text-white dark:bg-white/15 dark:text-white' : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'"
              @click="dimension = 'endpoint'"
            >
              {{ t('usage.endpointDistribution') }}
            </button>
            <button
              type="button"
              class="rounded-full px-2.5 py-0.5 font-medium transition-colors"
              :class="dimension === 'group' ? 'bg-gray-900 text-white dark:bg-white/15 dark:text-white' : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'"
              @click="dimension = 'group'"
            >
              {{ t('admin.dashboard.groupDistribution') }}
            </button>
          </div>

          <span class="hidden text-xs text-gray-400 dark:text-zinc-500 sm:inline">
            {{ isEn ? 'Click any segment to filter activity' : '点击任意色段可快速筛选下方流水' }}
          </span>
        </div>

        <div class="flex items-center gap-2">
          <div class="inline-flex rounded-full border border-gray-200 bg-white p-0.5 text-[10.5px] dark:border-white/10 dark:bg-white/[0.04]">
            <button
              type="button"
              class="rounded-full px-2 py-0.5 font-medium transition-colors"
              :class="modelMetric === 'actual_cost' ? 'bg-gray-900 text-white dark:bg-white/15 dark:text-white' : 'text-gray-500 dark:text-zinc-400'"
              @click="$emit('update:modelMetric', 'actual_cost')"
            >
              {{ isEn ? 'Cost' : '按费用' }}
            </button>
            <button
              type="button"
              class="rounded-full px-2 py-0.5 font-medium transition-colors"
              :class="modelMetric === 'tokens' ? 'bg-gray-900 text-white dark:bg-white/15 dark:text-white' : 'text-gray-500 dark:text-zinc-400'"
              @click="$emit('update:modelMetric', 'tokens')"
            >
              Token
            </button>
          </div>

          <button
            v-if="trendData.length > 0"
            type="button"
            class="rounded-full border border-gray-200 bg-white px-2.5 py-1 text-[11px] font-medium text-gray-600 transition-colors hover:border-gray-300 hover:text-gray-900 dark:border-white/10 dark:bg-white/[0.04] dark:text-zinc-300 dark:hover:border-white/25 dark:hover:text-white"
            @click="showTrend = !showTrend"
          >
            {{ showTrend ? (isEn ? 'Hide Trend' : '收起趋势') : (isEn ? 'Trend Curve' : '趋势曲线') }}
          </button>
        </div>
      </div>

      <!-- Segmented Proportional Bar -->
      <div v-if="activeSegments.length > 0" class="space-y-2">
        <div class="flex h-2.5 w-full overflow-hidden rounded-full bg-gray-200/70 p-0.5 dark:bg-white/[0.06]">
          <button
            v-for="(seg, idx) in activeSegments"
            :key="seg.key"
            type="button"
            class="h-full first:rounded-l-full last:rounded-r-full transition-opacity hover:opacity-85"
            :class="[segmentBarClasses[idx % segmentBarClasses.length], idx > 0 ? 'ml-0.5' : '']"
            :style="{ width: `${Math.max(seg.share, 3)}%` }"
            :title="`${seg.label} · ${seg.metricText} (${seg.share}%)`"
            @click="handleSegmentClick(seg)"
          ></button>
        </div>

        <div class="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-[11.5px]">
          <button
            v-for="(seg, idx) in activeSegments"
            :key="`legend-${seg.key}`"
            type="button"
            class="inline-flex items-center gap-1.5 rounded-full px-1.5 py-0.5 font-mono text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-950 dark:text-zinc-300 dark:hover:bg-white/[0.06] dark:hover:text-white"
            @click="handleSegmentClick(seg)"
          >
            <span class="h-2 w-2 rounded-full" :class="segmentDotClasses[idx % segmentDotClasses.length]"></span>
            <span class="max-w-[180px] truncate">{{ seg.label }}</span>
            <span class="text-gray-400 dark:text-zinc-500">{{ seg.metricText }} ({{ seg.share }}%)</span>
          </button>
        </div>
      </div>
      <div v-else class="flex h-10 items-center text-xs text-gray-400 dark:text-zinc-500">
        {{ modelLoading || endpointLoading || chartsLoading ? t('common.loading') : t('dashboard.noDataAvailable') }}
      </div>
    </div>

    <!-- Optional Collapsible Trend Area Curve -->
    <div v-if="showTrend && trendData.length > 0" class="rounded-2xl border border-gray-200/80 bg-white/70 p-4 dark:border-white/[0.08] dark:bg-white/[0.02]">
      <div class="mb-2 flex items-center justify-between text-xs">
        <span class="font-medium text-gray-700 dark:text-zinc-200">{{ t('dashboard.tokenUsageTrend') }}</span>
        <span class="font-mono text-[11px] text-gray-400 dark:text-zinc-500">{{ startDate }} → {{ endDate }}</span>
      </div>
      <div class="h-40 w-full">
        <Line v-if="trendChartData" :data="trendChartData" :options="lineOptions" />
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Line } from 'vue-chartjs'
import { formatTokensK as formatTokens } from '@/utils/format'
import type { EndpointStat, GroupStat, ModelStat, TrendDataPoint } from '@/types'
import {
  Chart as ChartJS,
  CategoryScale,
  LinearScale,
  PointElement,
  LineElement,
  Tooltip,
  Filler,
} from 'chart.js'

ChartJS.register(CategoryScale, LinearScale, PointElement, LineElement, Tooltip, Filler)

const props = defineProps<{
  models: ModelStat[]
  endpoints: EndpointStat[]
  groups: GroupStat[]
  trendData: TrendDataPoint[]
  modelMetric: 'tokens' | 'actual_cost'
  modelLoading: boolean
  endpointLoading: boolean
  chartsLoading: boolean
  startDate: string
  endDate: string
}>()

const emit = defineEmits<{
  'update:modelMetric': [value: 'tokens' | 'actual_cost']
  selectModel: [model: string]
  selectGroup: [groupId: number]
}>()

const { t, locale } = useI18n()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const dimension = ref<'model' | 'endpoint' | 'group'>('model')
const showTrend = ref(false)

const segmentBarClasses = [
  'bg-gradient-to-r from-violet-500 to-indigo-400',
  'bg-gradient-to-r from-sky-400 to-cyan-400',
  'bg-gradient-to-r from-emerald-400 to-teal-400',
  'bg-gradient-to-r from-fuchsia-400 to-rose-400',
  'bg-gradient-to-r from-amber-400 to-orange-400',
]

const segmentDotClasses = [
  'bg-violet-400',
  'bg-sky-400',
  'bg-emerald-400',
  'bg-fuchsia-400',
  'bg-amber-400',
]

interface SegmentItem {
  key: string
  label: string
  value: number
  share: number
  metricText: string
  model?: string
  groupId?: number
}

const activeSegments = computed<SegmentItem[]>(() => {
  const byCost = props.modelMetric === 'actual_cost'
  if (dimension.value === 'model') {
    const raw = [...(props.models || [])].sort((a, b) =>
      byCost ? (b.actual_cost || 0) - (a.actual_cost || 0) : (b.total_tokens || 0) - (a.total_tokens || 0)
    )
    const total = raw.reduce((s, m) => s + (byCost ? m.actual_cost || 0 : m.total_tokens || 0), 0) || 1
    return raw.slice(0, 5).map((m) => {
      const val = byCost ? m.actual_cost || 0 : m.total_tokens || 0
      return {
        key: m.model,
        label: m.model,
        value: val,
        share: Math.round((val / total) * 100),
        metricText: byCost ? `$${formatCost(m.actual_cost)}` : formatTokens(m.total_tokens || 0),
        model: m.model,
      }
    })
  }
  if (dimension.value === 'endpoint') {
    const raw = [...(props.endpoints || [])].sort((a, b) => (b.requests || 0) - (a.requests || 0))
    const total = raw.reduce((s, e) => s + (e.requests || 0), 0) || 1
    return raw.slice(0, 5).map((e) => ({
      key: e.endpoint,
      label: e.endpoint,
      value: e.requests || 0,
      share: Math.round(((e.requests || 0) / total) * 100),
      metricText: `${(e.requests || 0).toLocaleString()} req`,
    }))
  }
  const raw = [...(props.groups || [])].sort((a, b) =>
    byCost ? (b.actual_cost || 0) - (a.actual_cost || 0) : (b.total_tokens || 0) - (a.total_tokens || 0)
  )
  const total = raw.reduce((s, g) => s + (byCost ? g.actual_cost || 0 : g.total_tokens || 0), 0) || 1
  return raw.slice(0, 5).map((g) => {
    const val = byCost ? g.actual_cost || 0 : g.total_tokens || 0
    return {
      key: String(g.group_id || g.group_name),
      label: g.group_name || `#${g.group_id}`,
      value: val,
      share: Math.round((val / total) * 100),
      metricText: byCost ? `$${formatCost(g.actual_cost)}` : formatTokens(g.total_tokens || 0),
      groupId: g.group_id,
    }
  })
})

function handleSegmentClick(seg: SegmentItem) {
  if (seg.model) emit('selectModel', seg.model)
  else if (seg.groupId) emit('selectGroup', seg.groupId)
}

const trendChartData = computed(() => {
  if (!props.trendData?.length) return null
  return {
    labels: props.trendData.map((p) => p.date),
    datasets: [
      {
        label: 'Total Tokens',
        data: props.trendData.map((p) => p.total_tokens),
        borderColor: '#a78bfa',
        backgroundColor: 'rgba(167, 139, 250, 0.16)',
        fill: true,
        tension: 0.38,
        borderWidth: 2,
        pointRadius: 2.5,
      },
    ],
  }
})

const lineOptions = {
  responsive: true,
  maintainAspectRatio: false,
  plugins: { legend: { display: false } },
  scales: {
    x: { grid: { display: false }, ticks: { color: '#71717a', font: { size: 11 } }, border: { display: false } },
    y: {
      grid: { color: 'rgba(255,255,255,0.05)' },
      ticks: { color: '#71717a', font: { size: 11 }, callback: (v: any) => formatTokens(Number(v)) },
      border: { display: false },
    },
  },
}

function formatCost(val: number): string {
  const n = Number(val || 0)
  if (n >= 10) return n.toFixed(2)
  if (n >= 1) return n.toFixed(3)
  return n.toFixed(4)
}
</script>
