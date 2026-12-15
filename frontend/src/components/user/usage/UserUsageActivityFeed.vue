<template>
  <div v-if="loading" class="flex items-center justify-center py-16">
    <LoadingSpinner size="lg" />
  </div>

  <div v-else-if="logs.length === 0" class="py-14 text-center text-sm text-gray-500 dark:text-zinc-400">
    {{ t('dashboard.noUsageRecords') }}
  </div>

  <!-- Jimeng / Modern AI Activity Feed + Sticky Inspector Panel (Zero Horizontal Scroll!) -->
  <div v-else class="grid grid-cols-1 gap-4 lg:grid-cols-12">
    <!-- Left 7 cols: Clean Modern Activity Stream -->
    <div class="space-y-2 lg:col-span-7">
      <button
        v-for="log in logs"
        :key="log.id"
        type="button"
        class="group flex w-full items-center justify-between gap-4 rounded-2xl border px-4 py-3.5 text-left transition-all duration-150"
        :class="
          selectedLog?.id === log.id
            ? 'border-violet-400/50 bg-violet-50/70 shadow-sm dark:border-violet-400/45 dark:bg-violet-500/[0.10]'
            : 'border-gray-200/75 bg-white hover:border-gray-300 hover:bg-gray-50/80 dark:border-white/[0.07] dark:bg-white/[0.02] dark:hover:border-white/[0.15] dark:hover:bg-white/[0.045]'
        "
        @click="selectedId = log.id"
      >
        <div class="min-w-0 flex-1">
          <div class="flex flex-wrap items-center gap-2">
            <span class="truncate font-mono text-[13.5px] font-semibold text-gray-900 dark:text-white">
              {{ log.model }}
            </span>
            <span
              v-if="log.group?.name"
              class="rounded-md bg-violet-500/12 px-1.5 py-0.5 text-[10.5px] font-medium text-violet-700 dark:text-violet-300"
            >
              {{ log.group.name }}
            </span>
            <span
              class="rounded-md bg-gray-100 px-1.5 py-0.5 font-mono text-[10px] text-gray-500 dark:bg-white/[0.06] dark:text-zinc-400"
            >
              {{ formatRequestType(log) }}
            </span>
          </div>

          <div class="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[11px] text-gray-500 dark:text-zinc-400">
            <span v-if="log.api_key?.name" class="truncate text-gray-600 dark:text-zinc-300">{{ log.api_key.name }}</span>
            <span v-if="log.inbound_endpoint" class="truncate text-gray-400 dark:text-zinc-500">{{ log.inbound_endpoint }}</span>
            <span>
              {{ formatTokens(log.input_tokens || 0) }} → {{ formatTokens(log.output_tokens || 0) }}
              <span v-if="(log.cache_read_tokens || 0) > 0" class="text-sky-600 dark:text-sky-400">
                · {{ isEn ? 'Cache' : '缓' }} {{ formatTokens(log.cache_read_tokens || 0) }}
              </span>
            </span>
          </div>
        </div>

        <div class="shrink-0 text-right font-mono">
          <p class="text-[13.5px] font-semibold tabular-nums text-gray-900 dark:text-white">
            {{ usageCurrencySymbol(log) }}{{ Number(log.actual_cost || 0).toFixed(4) }}
          </p>
          <p class="mt-1 text-[11px] tabular-nums text-emerald-600 dark:text-emerald-400">
            <span v-if="log.first_token_ms">TTFT {{ log.first_token_ms }}ms · </span>
            <span>{{ formatDuration(log.duration_ms) }}</span>
          </p>
        </div>
      </button>
    </div>

    <!-- Right 5 cols: Sticky Request Inspector Drawer -->
    <aside
      v-if="selectedLog"
      class="h-fit rounded-2xl border border-gray-200/80 bg-white p-5 lg:sticky lg:top-20 lg:col-span-5 dark:border-white/[0.11] dark:bg-[#1b202e]"
    >
      <div class="flex items-start justify-between gap-3 border-b border-gray-100 pb-4 dark:border-white/[0.07]">
        <div class="min-w-0">
          <p class="text-[11px] font-medium uppercase tracking-wider text-gray-400 dark:text-zinc-500">
            {{ isEn ? 'Request Inspector' : '单次调用详情' }}
          </p>
          <h3 class="mt-1 truncate font-mono text-base font-bold text-gray-900 dark:text-white">
            {{ selectedLog.model }}
          </h3>
          <p class="mt-0.5 font-mono text-[11px] text-gray-400 dark:text-zinc-500">
            {{ formatDateTime(selectedLog.created_at) }}
          </p>
        </div>
        <span class="shrink-0 rounded-full border border-emerald-500/25 bg-emerald-500/12 px-2.5 py-0.5 font-mono text-[11px] font-medium text-emerald-600 dark:text-emerald-300">
          {{ usageCurrencySymbol(selectedLog) }}{{ Number(selectedLog.actual_cost || 0).toFixed(4) }}
        </span>
      </div>

      <!-- Key Metrics Mini Strip -->
      <div class="my-4 grid grid-cols-3 gap-2.5">
        <div class="rounded-xl border border-gray-100 bg-gray-50/70 p-2.5 dark:border-white/[0.06] dark:bg-white/[0.025]">
          <p class="text-[10.5px] text-gray-400 dark:text-zinc-500">{{ isEn ? 'Input' : '输入 Token' }}</p>
          <p class="mt-1 font-mono text-sm font-semibold tabular-nums text-gray-900 dark:text-white">
            {{ formatTokens(selectedLog.input_tokens || 0) }}
          </p>
        </div>
        <div class="rounded-xl border border-gray-100 bg-gray-50/70 p-2.5 dark:border-white/[0.06] dark:bg-white/[0.025]">
          <p class="text-[10.5px] text-gray-400 dark:text-zinc-500">{{ isEn ? 'Output' : '输出 Token' }}</p>
          <p class="mt-1 font-mono text-sm font-semibold tabular-nums text-gray-900 dark:text-white">
            {{ formatTokens(selectedLog.output_tokens || 0) }}
          </p>
        </div>
        <div class="rounded-xl border border-gray-100 bg-gray-50/70 p-2.5 dark:border-white/[0.06] dark:bg-white/[0.025]">
          <p class="text-[10.5px] text-gray-400 dark:text-zinc-500">{{ isEn ? 'Cache Read' : '缓存读取' }}</p>
          <p class="mt-1 font-mono text-sm font-semibold tabular-nums text-sky-600 dark:text-sky-400">
            {{ formatTokens(selectedLog.cache_read_tokens || 0) }}
          </p>
        </div>
      </div>

      <!-- Structured KV Breakdown -->
      <dl class="divide-y divide-gray-100 text-xs dark:divide-white/[0.06]">
        <div class="flex items-center justify-between gap-3 py-2.5">
          <dt class="text-gray-500 dark:text-zinc-400">{{ t('usage.apiKeyFilter') }}</dt>
          <dd class="truncate font-medium text-gray-900 dark:text-zinc-100">{{ selectedLog.api_key?.name || '—' }}</dd>
        </div>
        <div class="flex items-center justify-between gap-3 py-2.5">
          <dt class="text-gray-500 dark:text-zinc-400">{{ t('admin.usage.group') }}</dt>
          <dd class="truncate font-mono text-gray-900 dark:text-zinc-100">
            {{ selectedLog.group?.name || '—' }}
            <span v-if="selectedLog.rate_multiplier" class="ml-1 text-violet-500 dark:text-violet-300">({{ selectedLog.rate_multiplier }}x)</span>
          </dd>
        </div>
        <div class="flex items-center justify-between gap-3 py-2.5">
          <dt class="text-gray-500 dark:text-zinc-400">{{ isEn ? 'Endpoint' : '接入端点' }}</dt>
          <dd class="truncate font-mono text-gray-900 dark:text-zinc-100">{{ selectedLog.inbound_endpoint || '—' }}</dd>
        </div>
        <div class="flex items-center justify-between gap-3 py-2.5">
          <dt class="text-gray-500 dark:text-zinc-400">{{ isEn ? 'Latency' : '首字 / 总耗时' }}</dt>
          <dd class="font-mono tabular-nums text-emerald-600 dark:text-emerald-400">
            {{ selectedLog.first_token_ms ? `${selectedLog.first_token_ms}ms` : '—' }} / {{ formatDuration(selectedLog.duration_ms) }}
          </dd>
        </div>
        <div class="flex items-center justify-between gap-3 py-2.5">
          <dt class="text-gray-500 dark:text-zinc-400">{{ isEn ? 'Billed / Standard' : '实扣 / 标准价' }}</dt>
          <dd class="font-mono tabular-nums text-gray-900 dark:text-zinc-100">
            {{ usageCurrencySymbol(selectedLog) }}{{ Number(selectedLog.actual_cost || 0).toFixed(4) }}
            <span class="text-gray-400 dark:text-zinc-500"> / {{ usageCurrencySymbol(selectedLog) }}{{ Number(selectedLog.total_cost || 0).toFixed(4) }}</span>
          </dd>
        </div>
        <div v-if="selectedLog.ip_address" class="flex items-center justify-between gap-3 py-2.5">
          <dt class="text-gray-500 dark:text-zinc-400">IP</dt>
          <dd class="font-mono text-gray-600 dark:text-zinc-300">{{ selectedLog.ip_address }}</dd>
        </div>
      </dl>
    </aside>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import { formatDateTime, formatTokensK as formatTokens } from '@/utils/format'
import { usageCurrencySymbol } from '@/utils/usagePricing'
import { resolveUsageRequestType } from '@/utils/usageRequestType'
import type { UsageLog } from '@/types'

const props = defineProps<{
  logs: UsageLog[]
  loading: boolean
}>()

const { t, locale } = useI18n()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const selectedId = ref<number | null>(null)

watch(
  () => props.logs,
  (list) => {
    if (!list.length) {
      selectedId.value = null
      return
    }
    if (!list.some((item) => item.id === selectedId.value)) {
      selectedId.value = list[0].id
    }
  },
  { immediate: true }
)

const selectedLog = computed(() => props.logs.find((l) => l.id === selectedId.value) ?? props.logs[0] ?? null)

function formatRequestType(log: UsageLog): string {
  const kind = resolveUsageRequestType(log)
  if (kind === 'ws_v2') return 'WS'
  if (kind === 'stream') return isEn.value ? 'Stream' : '流式'
  if (kind === 'sync') return isEn.value ? 'Sync' : '同步'
  return kind.toUpperCase()
}

function formatDuration(ms?: number | null): string {
  if (!ms) return '—'
  if (ms >= 1000) return `${(ms / 1000).toFixed(2)}s`
  return `${Math.round(ms)}ms`
}
</script>
