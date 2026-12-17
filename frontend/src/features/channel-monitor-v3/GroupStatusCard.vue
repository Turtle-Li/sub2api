<template>
  <article class="status-card" data-testid="model-status-card" :data-group-id="group.id">
    <!-- Header: Brand Monogram + Group Name + Health Badge -->
    <header class="flex items-start justify-between gap-3">
      <div class="flex min-w-0 items-center gap-3">
        <span
          class="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border border-gray-200/90 bg-gray-50 font-mono text-xs font-bold tracking-tight text-gray-800 dark:border-white/10 dark:bg-white/[0.05] dark:text-zinc-100"
          aria-hidden="true"
        >
          <span
            class="mr-1 inline-block h-1.5 w-1.5 rounded-full"
            :style="{ backgroundColor: vendorMeta.dotColor }"
          ></span>
          {{ vendorMeta.short }}
        </span>
        <div class="min-w-0">
          <h3
            class="truncate text-[15px] font-semibold tracking-tight text-gray-950 dark:text-white"
            :title="group.name"
          >
            {{ group.name }}
          </h3>
          <p class="mt-0.5 truncate text-[11px] text-gray-400 dark:text-zinc-500">
            {{ vendorDisplayName }}
          </p>
        </div>
      </div>

      <span class="status-badge" :data-state="badgeState">
        <span class="status-badge-dot" :data-state="badgeState"></span>
        <span>{{ stateLabel }}</span>
      </span>
    </header>

    <!-- Compact Metrics Box (aligned with Model Catalog dark inset box) -->
    <div class="mt-4 rounded-xl border border-gray-200/80 bg-gray-50/80 p-3 dark:border-white/[0.07] dark:bg-black/30">
      <div class="mb-2.5 flex items-center justify-between gap-2 text-[10.5px] text-gray-400 dark:text-zinc-500">
        <span class="truncate">{{ windowLabel }}</span>
        <span class="shrink-0 font-mono">{{ checkedLabel }}</span>
      </div>

      <dl class="grid gap-2" :class="cacheVisible ? 'grid-cols-[1.14fr_0.86fr_1.04fr]' : 'grid-cols-2'">
        <div v-for="metric in metrics" :key="metric.key" class="min-w-0">
          <dt class="text-[11px] leading-4 text-gray-500 dark:text-zinc-400">
            {{ t(`channelMonitorV3.cards.${metric.label}`) }}
            <span class="block truncate text-[10px] text-gray-400 dark:text-zinc-500">
              {{ t(`channelMonitorV3.cards.${metric.scope}`) }}
            </span>
          </dt>
          <dd
            class="mt-1 font-semibold tabular-nums tracking-tight text-gray-950 dark:text-white"
            :class="metric.key === 'cache' && !realCacheReady ? 'text-sm leading-7' : 'font-mono text-lg sm:text-xl'"
            :data-metric="metric.key"
            :title="metric.key === 'cache' && realCacheReady ? cacheHourTitle : undefined"
          >
            {{ metric.value }}
          </dd>
          <span
            v-if="metric.key === 'cache'"
            class="mt-0.5 block text-[10px] leading-4 text-gray-400 dark:text-zinc-500"
          >
            {{ realCacheReady ? cacheHourLabel : t('channelMonitorV3.cards.cacheCapabilityWindow') }}
          </span>
        </div>
      </dl>
    </div>

    <!-- 72-Slot Fine History Timeline -->
    <div class="mt-auto pt-4">
      <div class="mb-2 flex items-center justify-between gap-3 text-[11px] text-gray-400 dark:text-zinc-500">
        <span>{{ t('channelMonitorV3.cards.slots', { count: cells.length }) }}</span>
        <span class="font-mono text-[10px] tracking-wide opacity-80" aria-hidden="true">
          {{ t('channelMonitorV3.cards.past') }} → {{ t('channelMonitorV3.cards.now') }}
        </span>
      </div>

      <div
        class="status-timeline"
        :style="{ '--status-cell-count': cells.length }"
        :aria-label="t('channelMonitorV3.cards.slots', { count: cells.length })"
      >
        <button
          v-for="(cell, index) in cells"
          :key="cell.start"
          type="button"
          :tabindex="index === Math.min(focused, cells.length - 1) ? 0 : -1"
          :data-state="cell.status"
          :aria-label="cellLabel(cell)"
          :title="cellLabel(cell)"
          @keydown="moveSlot($event, index)"
          @focus="selected = index; focused = index"
          @blur="selected = null"
          @mouseenter="selected = index"
          @mouseleave="selected = null"
          @click="selected = index; focused = index"
        ></button>
      </div>

      <div
        class="mt-2.5 flex h-5 items-center justify-between gap-2 text-[11px] leading-5"
        role="status"
      >
        <p
          v-if="quota"
          class="flex min-w-0 items-center gap-1.5 truncate font-medium text-amber-700 dark:text-amber-300"
          data-testid="pool-quota-notice"
        >
          <span class="h-1.5 w-1.5 shrink-0 rounded-full bg-amber-500 dark:bg-amber-400" aria-hidden="true"></span>
          <span class="truncate">{{ t(`channelMonitorV3.cards.quota.${quota.state}`) }}</span>
          <span class="opacity-50" aria-hidden="true">·</span>
          <span
            v-if="quota.remaining !== null && quota.remaining > 0"
            class="shrink-0 font-mono tabular-nums"
            data-testid="quota-countdown"
          >
            {{ quota.clock }}
          </span>
          <span v-else class="shrink-0 opacity-90">
            {{ t(`channelMonitorV3.cards.quota.${quota.remaining === 0 ? 'rechecking' : 'unknownReset'}`) }}
          </span>
        </p>
        <p
          v-else
          class="min-w-0 truncate text-gray-500 dark:text-zinc-400"
        >
          {{ selected !== null && cells[selected] ? cellLabel(cells[selected]) : sampleLabel }}
        </p>

        <span
          v-if="quota && selected !== null && cells[selected]"
          class="shrink-0 font-mono text-[10.5px] text-gray-400 dark:text-zinc-500"
        >
          {{ cellLabel(cells[selected]) }}
        </span>
      </div>
    </div>
  </article>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ModelStatusGroup } from '@/api/modelStatus'
import type { PlazaGroupAvailability } from '@/api/modelPlaza'
import { getVendorMeta, vendorLabel } from '@/features/model-catalog/vendors'
import { cacheCapability, quotaNotice } from './statusPresentation'

const props = defineProps<{ group: ModelStatusGroup }>()
const { t, locale } = useI18n()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))

const selected = ref<number | null>(null)
const focused = ref(71)
const now = ref(Date.now())
let clock: ReturnType<typeof setInterval> | undefined

onMounted(() => {
  focused.value = cells.value.length - 1
  clock = setInterval(() => {
    now.value = Date.now()
  }, 1000)
})
onUnmounted(() => {
  if (clock) clearInterval(clock)
})

const resolvedVendor = computed(() => {
  const p = (props.group.platform || '').toLowerCase().trim()
  const name = (props.group.name || '').toLowerCase()
  switch (p) {
    case 'openai':
      return 'openai'
    case 'anthropic':
      return 'anthropic'
    case 'gemini':
      return 'google'
    case 'deepseek':
      return 'deepseek'
    case 'kimi':
      return 'moonshot'
    case 'minimax':
      return 'minimax'
    case 'zhipu':
      return 'zhipu'
    case 'grok':
      return 'xai'
    case 'qwen':
      return 'qwen'
  }
  if (name.includes('claude') || name.includes('anthropic')) return 'anthropic'
  if (name.includes('gpt') || name.includes('codex') || name.includes('openai')) return 'openai'
  if (name.includes('gemini') || name.includes('banana') || name.includes('google')) return 'google'
  if (name.includes('deepseek')) return 'deepseek'
  if (name.includes('qwen') || name.includes('千问') || name.includes('万相')) return 'qwen'
  if (name.includes('kimi') || name.includes('moonshot')) return 'moonshot'
  if (name.includes('minimax') || name.includes('海螺')) return 'minimax'
  if (name.includes('glm') || name.includes('智谱')) return 'zhipu'
  if (name.includes('grok')) return 'xai'
  if (name.includes('seedance') || name.includes('seedream') || name.includes('即梦')) return 'bytedance'
  if (name.includes('kling') || name.includes('可灵')) return 'kling'
  if (name.includes('suno') || name.includes('bgm')) return 'suno'
  if (name.includes('muse')) return 'muse'
  return 'other'
})
const vendorMeta = computed(() => getVendorMeta(resolvedVendor.value))
const vendorDisplayName = computed(() => vendorLabel(resolvedVendor.value, isEn.value))

const status = computed(() => props.group.availability)
const windowLabel = computed(() => {
  const minutes = status.value?.window_minutes ?? 180
  return minutes >= 1440 && minutes % 60 === 0
    ? t('channelMonitorV3.cards.requestWindowHours', { hours: minutes / 60 })
    : t('channelMonitorV3.cards.requestWindow', { minutes })
})
const validPercent = (value: number | null | undefined): value is number =>
  typeof value === 'number' && Number.isFinite(value) && value >= 0 && value <= 100
const validTime = (value: number | null | undefined): value is number =>
  typeof value === 'number' && Number.isFinite(value) && value >= 0
const percent = (value: number | null | undefined) => (validPercent(value) ? `${value.toFixed(1)}%` : '—')
const seconds = (value: number) => `${(value / 1000).toFixed(1)}s`
const requestReady = computed(() => status.value?.request_sample_state === 'ready')
const probeReady = computed(
  () =>
    status.value?.probe_metrics_version === 1 &&
    status.value.probe_enabled &&
    status.value.probe_sample_state === 'ready'
)
const realCacheReady = computed(() => {
  const s = status.value
  const start = Date.parse(s?.cache_hour_start ?? '')
  const end = Date.parse(s?.cache_hour_end ?? '')
  return (
    s?.cache_sample_state === 'ready' &&
    s.cache_scope === 'shared_account_pool' &&
    s.cache_statistic === 'best_complete_hour' &&
    s.cache_lookback_hours === 24 &&
    Number.isFinite(start) &&
    start % 3600000 === 0 &&
    end - start === 3600000 &&
    typeof s.cache_peak_hour_rate === 'number' &&
    Number.isFinite(s.cache_peak_hour_rate) &&
    s.cache_peak_hour_rate >= 0 &&
    s.cache_peak_hour_rate <= 100
  )
})
const capability = computed(() => cacheCapability(status.value, now.value))
const quota = computed(() => quotaNotice(status.value, now.value))
const cacheVisible = computed(() => realCacheReady.value || capability.value !== null)
const badgeState = computed(() =>
  quota.value?.state === 'exhausted' ? 'quota' : status.value?.status ?? 'unknown'
)

const metrics = computed(() => {
  const s = status.value
  const realSuccess = requestReady.value && validPercent(s?.request_success_rate)
  const realTime = requestReady.value && validTime(s?.ttft_p50_ms)
  const probeSuccess = !realSuccess && probeReady.value && validPercent(s?.probe_success_rate)
  const probeTTFT = !s?.shared_probe && !realTime && probeReady.value && validTime(s?.probe_ttft_p50_ms)
  const probeLatency =
    !s?.shared_probe && !realTime && !probeTTFT && probeReady.value && validTime(s?.probe_latency_p50_ms)
  return [
    ...(cacheVisible.value
      ? [
          {
            key: 'cache',
            label: realCacheReady.value ? 'cache' : 'cacheCapability',
            scope: realCacheReady.value ? 'cacheScope' : 'cacheCapabilityScope',
            value: realCacheReady.value
              ? percent(s?.cache_peak_hour_rate)
              : t(`channelMonitorV3.cards.cache${capability.value === 'verified' ? 'Verified' : 'Pending'}`),
            probe: false,
          },
        ]
      : []),
    {
      key: 'success',
      label: probeSuccess ? 'probeSuccess' : 'success',
      scope: probeSuccess ? 'probeScope' : 'groupScope',
      value: realSuccess ? percent(s?.request_success_rate) : probeSuccess ? percent(s?.probe_success_rate) : '—',
      probe: probeSuccess,
    },
    {
      key: 'ttft',
      label: probeTTFT ? 'probeTTFT' : probeLatency ? 'probeLatency' : 'ttft',
      scope: probeTTFT || probeLatency ? 'probeScope' : 'groupScope',
      value:
        realTime && validTime(s?.ttft_p50_ms)
          ? seconds(s.ttft_p50_ms)
          : probeTTFT && validTime(s?.probe_ttft_p50_ms)
            ? seconds(s.probe_ttft_p50_ms)
            : probeLatency && validTime(s?.probe_latency_p50_ms)
              ? seconds(s.probe_latency_p50_ms)
              : '—',
      probe: probeTTFT || probeLatency,
    },
  ]
})

const stateLabel = computed(() =>
  quota.value?.state === 'exhausted'
    ? t('channelMonitorV3.cards.quota.badge')
    : t(`channelMonitorV3.cards.state.${status.value?.status ?? 'unknown'}`)
)
const time = (value: string) =>
  new Date(value).toLocaleTimeString(locale.value, { hour: '2-digit', minute: '2-digit' })
const cacheHourLabel = computed(() =>
  realCacheReady.value
    ? `${new Date(status.value!.cache_hour_start!).toLocaleDateString(locale.value, { month: '2-digit', day: '2-digit' })} ${time(status.value!.cache_hour_start!)}–${time(status.value!.cache_hour_end!)}`
    : ''
)
const cacheHourTitle = computed(() =>
  realCacheReady.value
    ? t('channelMonitorV3.cards.cacheHour', {
        start: new Date(status.value!.cache_hour_start!).toLocaleString(locale.value),
        end: new Date(status.value!.cache_hour_end!).toLocaleString(locale.value),
      })
    : ''
)
const checkedLabel = computed(() =>
  status.value?.checked_at
    ? t(
        `channelMonitorV3.cards.${status.value.source === 'probe' || status.value.source === 'shared_probe' ? 'checked' : 'observed'}`,
        { time: time(status.value.checked_at) }
      )
    : t('channelMonitorV3.cards.noRecent')
)
const sampleLabel = computed(() => {
  if (metrics.value.some((metric) => metric.probe)) return ''
  const key = status.value?.request_sample_state
  if (key === 'ready') return ''
  return t(
    `channelMonitorV3.cards.${key === 'insufficient' ? 'insufficient' : key === 'stale' || !status.value ? 'unavailable' : 'waiting'}`,
    { count: status.value?.min_requests ?? 20 }
  )
})
const cells = computed<PlazaGroupAvailability['cells']>(() =>
  status.value?.cells.length
    ? status.value.cells
    : Array.from({ length: 72 }, (_, i) => ({ start: `unknown-${i}`, status: 'unknown', source: 'none' }))
)
const cellLabel = (cell: PlazaGroupAvailability['cells'][number]) =>
  `${Number.isNaN(Date.parse(cell.start)) ? '' : time(cell.start) + ' · '}${t(`channelMonitorV3.cards.state.${cell.status}`)}`

function moveSlot(event: KeyboardEvent, index: number) {
  const next =
    event.key === 'Home'
      ? 0
      : event.key === 'End'
        ? cells.value.length - 1
        : event.key === 'ArrowLeft'
          ? Math.max(0, index - 1)
          : event.key === 'ArrowRight'
            ? Math.min(cells.value.length - 1, index + 1)
            : null
  if (next === null) return
  event.preventDefault()
  ;(event.currentTarget as HTMLElement).parentElement?.querySelectorAll<HTMLButtonElement>('button')[next]?.focus()
}
</script>

<style scoped>
.status-card {
  @apply flex min-w-0 flex-col rounded-2xl border border-gray-200/80 bg-white p-5 transition-all duration-150 hover:border-gray-300 dark:border-white/[0.08] dark:bg-[rgba(22,26,38,0.88)] dark:hover:border-white/[0.18];
}

.status-badge {
  @apply inline-flex shrink-0 items-center gap-1.5 rounded-full border border-gray-200/80 bg-gray-100/90 px-2.5 py-0.5 text-[11px] font-medium text-gray-600 dark:border-white/10 dark:bg-white/[0.06] dark:text-zinc-300;
}

.status-badge[data-state='operational'],
.status-badge[data-state='observed'],
.status-badge[data-state='insufficient'],
.status-badge[data-state='collecting'] {
  @apply border-emerald-500/25 bg-emerald-500/10 text-emerald-700 dark:border-emerald-400/25 dark:bg-emerald-500/[0.12] dark:text-emerald-300;
}

.status-badge[data-state='errors_observed'],
.status-badge[data-state='degraded'],
.status-badge[data-state='quota'] {
  @apply border-amber-500/30 bg-amber-500/[0.12] text-amber-800 dark:border-amber-400/25 dark:bg-amber-500/15 dark:text-amber-300;
}

.status-badge[data-state='down'] {
  @apply border-red-500/30 bg-red-500/[0.12] text-red-700 dark:border-red-400/25 dark:bg-red-500/15 dark:text-red-300;
}

.status-badge-dot {
  @apply h-1.5 w-1.5 rounded-full bg-gray-400 dark:bg-zinc-500;
}

.status-badge-dot[data-state='operational'],
.status-badge-dot[data-state='observed'],
.status-badge-dot[data-state='insufficient'],
.status-badge-dot[data-state='collecting'] {
  @apply bg-emerald-500 dark:bg-emerald-400;
}

.status-badge-dot[data-state='errors_observed'],
.status-badge-dot[data-state='degraded'],
.status-badge-dot[data-state='quota'] {
  @apply bg-amber-500 dark:bg-amber-400;
}

.status-badge-dot[data-state='down'] {
  @apply bg-red-500 dark:bg-red-400;
}

.status-timeline {
  display: grid;
  grid-template-columns: repeat(var(--status-cell-count, 72), minmax(0, 1fr));
  gap: 2px;
}

.status-timeline > button {
  @apply h-5 min-w-0 rounded-[2px] bg-gray-200 transition-transform duration-100 hover:scale-y-110 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-500 dark:bg-white/[0.10];
}

.status-timeline > button[data-state='operational'],
.status-timeline > button[data-state='observed'],
.status-timeline > button[data-state='insufficient'],
.status-timeline > button[data-state='collecting'] {
  @apply bg-emerald-500/90 dark:bg-emerald-400/85;
}

.status-timeline > button[data-state='errors_observed'],
.status-timeline > button[data-state='degraded'] {
  @apply bg-amber-500 dark:bg-amber-400;
}

.status-timeline > button[data-state='down'] {
  @apply bg-red-500 dark:bg-red-400;
}
</style>
