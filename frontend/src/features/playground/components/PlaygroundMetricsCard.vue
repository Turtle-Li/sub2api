<template>
  <div
    class="mt-3 border-t border-slate-200/60 pt-2 text-[11.5px] dark:border-white/8"
    data-testid="playground-metrics-card"
  >
    <!-- Ultra-clean Single-Line Summary Bar -->
    <div class="pg-tabular flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5">
      <div class="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-slate-500 dark:text-slate-400">
        <span v-if="metrics.ttftMs !== null" :title="t('playground.metrics.ttft')">
          <span class="font-mono text-slate-700 dark:text-slate-200">{{ formatDurationMs(metrics.ttftMs) }}</span>
          <span class="ml-0.5 text-[10.5px] opacity-75">{{ t('playground.metrics.ttft') }}</span>
        </span>
        <span
          v-if="metrics.tps !== null && metrics.tps > 0"
          class="font-mono text-teal-700 dark:text-teal-300"
          :title="t('playground.metrics.tps')"
        >
          {{ metrics.tps.toFixed(1) }} tok/s
        </span>
        <span v-if="totalTokens > 0" class="font-mono text-slate-500 dark:text-slate-400">
          {{ formatTokenCount(totalTokens) }} tokens
        </span>
      </div>

      <!-- Right: Cost + Compact Cache Savings Pill + Expand Details -->
      <div class="flex flex-wrap items-center gap-2">
        <template v-if="!isSimpleMode">
          <!-- Compact Cache Hit Savings Pill -->
          <span
            v-if="compactCacheText"
            class="inline-flex items-center gap-1 rounded-full bg-emerald-500/12 px-2 py-0.5 text-[11px] font-medium text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300"
            data-testid="prompt-cache-savings-banner"
          >
            <svg class="h-3 w-3 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2">
              <path stroke-linecap="round" stroke-linejoin="round" d="M13 10V3L4 14h7v7l9-11h-7z" />
            </svg>
            <span>{{ compactCacheText }}</span>
          </span>

          <!-- Settled / Estimated Cost -->
          <span
            v-if="metrics.billingAligned"
            class="inline-flex items-center gap-1 font-mono text-[11.5px] font-semibold text-emerald-700 dark:text-emerald-300"
            :title="t('playground.metrics.alignedBadge')"
            data-testid="billing-aligned-badge"
          >
            <span class="h-1.5 w-1.5 rounded-full bg-emerald-500" aria-hidden="true" />
            <span>
              {{
                metrics.billingType === 1
                  ? t('playground.metrics.subscriptionCost', { cost: formatCreditAmount(metrics.actualCost ?? metrics.totalCost) })
                  : t('playground.metrics.actualCost', { cost: formatCreditAmount(metrics.actualCost) })
              }}
            </span>
          </span>

          <span
            v-else-if="metrics.estimatedCost !== null || metrics.billingPending"
            class="inline-flex items-center gap-1 font-mono text-[11px] text-slate-500 dark:text-slate-400"
          >
            <span
              v-if="metrics.billingPending"
              class="h-1.5 w-1.5 rounded-full bg-teal-500 animate-pulse"
              aria-hidden="true"
            />
            <span v-if="metrics.estimatedCost !== null">
              {{ t('playground.metrics.estimatedCost', { cost: formatCreditAmount(metrics.estimatedCost) }) }}
            </span>
          </span>
        </template>

        <button
          type="button"
          class="rounded-md px-1.5 py-0.5 text-[11px] text-slate-400 transition-colors hover:bg-slate-200/60 hover:text-slate-700 dark:hover:bg-white/10 dark:hover:text-slate-200"
          @click="expanded = !expanded"
        >
          {{ t('playground.metrics.detailsToggle') }}
          <span class="ml-0.5 inline-block transition-transform" :class="expanded ? 'rotate-180' : ''">▾</span>
        </button>
      </div>
    </div>

    <!-- Fallback Group Notice (only when routed to another group) -->
    <div
      v-if="showFallbackNotice"
      class="mt-1.5 rounded-md border border-amber-500/25 bg-amber-500/10 px-2 py-1 text-[11px] text-amber-800 dark:text-amber-200"
    >
      {{ t('playground.metrics.fallbackGroupNotice', { groupId: metrics.settledGroupId }) }}
    </div>

    <!-- Expandable Full Transparency Breakdown -->
    <div
      v-if="expanded"
      class="pg-tabular mt-2 space-y-2 rounded-xl border border-slate-200/75 bg-slate-50/80 p-3 text-[11px] text-slate-600 dark:border-white/10 dark:bg-slate-950/45 dark:text-slate-300"
    >
      <div
        v-if="!isSimpleMode && cacheHitHighlightText"
        class="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-emerald-500/10 px-2.5 py-1.5 text-emerald-800 dark:text-emerald-200"
      >
        <span>{{ cacheHitHighlightText }}</span>
        <span
          v-if="metrics.billingAligned"
          class="rounded bg-emerald-500/15 px-1.5 py-0.5 text-[10px] font-semibold text-emerald-700 dark:text-emerald-300"
        >
          100% Pass-through
        </span>
      </div>
      <div
        v-else-if="!isSimpleMode && metrics.cacheCreationTokens > 0 && metrics.cacheReadTokens === 0"
        class="rounded-lg bg-teal-500/10 px-2.5 py-1.5 text-teal-800 dark:text-teal-200"
      >
        {{ t('playground.metrics.cacheWriteTip', { tokens: formatTokenCount(metrics.cacheCreationTokens) }) }}
      </div>

      <div class="grid grid-cols-2 gap-x-4 gap-y-1.5 sm:grid-cols-4">
        <div>
          <span class="text-slate-400">{{ t('playground.metrics.duration') }}:</span>
          <span class="ml-1 font-mono">{{ formatDurationMs(metrics.durationMs) }}</span>
        </div>
        <div>
          <span class="text-slate-400">{{ t('playground.metrics.input') }}:</span>
          <span class="ml-1 font-mono">{{ formatTokenCount(metrics.inputTokens) }}</span>
        </div>
        <div>
          <span class="text-slate-400">{{ t('playground.metrics.output') }}:</span>
          <span class="ml-1 font-mono">{{ formatTokenCount(metrics.outputTokens) }}</span>
        </div>
        <div v-if="metrics.reasoningTokens > 0">
          <span class="text-slate-400">{{ t('playground.metrics.thinkingTokens') }}:</span>
          <span class="ml-1 font-mono text-indigo-600 dark:text-indigo-300">{{ formatTokenCount(metrics.reasoningTokens) }}</span>
        </div>
        <div>
          <span class="text-slate-400">{{ t('playground.metrics.cacheRead') }}:</span>
          <span class="ml-1 font-mono text-emerald-600 dark:text-emerald-300">{{ formatTokenCount(metrics.cacheReadTokens) }}</span>
        </div>
        <div>
          <span class="text-slate-400">{{ t('playground.metrics.cacheWrite') }}:</span>
          <span class="ml-1 font-mono">{{ formatTokenCount(metrics.cacheCreationTokens) }}</span>
          <span v-if="metrics.cacheCreation5mTokens || metrics.cacheCreation1hTokens" class="ml-1 text-[10px] text-slate-400">
            (5m:{{ formatTokenCount(metrics.cacheCreation5mTokens) }} / 1h:{{ formatTokenCount(metrics.cacheCreation1hTokens) }})
          </span>
        </div>
        <div v-if="metrics.responseModel">
          <span class="text-slate-400">Model:</span>
          <span class="ml-1 font-mono">{{ metrics.responseModel }}</span>
        </div>
        <div v-if="!isSimpleMode && metrics.rateMultiplier !== null">
          <span class="text-slate-400">Rate:</span>
          <span class="ml-1 font-mono">{{ metrics.rateMultiplier }}x</span>
        </div>
      </div>

      <div
        v-if="metrics.clientRequestId"
        class="flex items-center justify-between gap-2 border-t border-slate-200/70 pt-1.5 dark:border-white/10"
      >
        <span class="truncate font-mono text-[10px] text-slate-400">
          ID: {{ metrics.clientRequestId }}
        </span>
        <router-link
          to="/usage"
          class="shrink-0 font-medium text-teal-600 hover:underline dark:text-teal-400"
        >
          {{ t('playground.metrics.viewUsage') }} →
        </router-link>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  formatCreditAmount,
  formatDurationMs,
  formatTokenCount,
} from '../pricing'
import type { PlaygroundMessageMetrics } from '../types'

const props = defineProps<{
  metrics: PlaygroundMessageMetrics
  isSimpleMode?: boolean
}>()

const { t } = useI18n()
const expanded = ref(false)

const totalTokens = computed(
  () =>
    props.metrics.inputTokens +
    props.metrics.outputTokens +
    props.metrics.cacheReadTokens +
    props.metrics.cacheCreationTokens
)

const cacheStats = computed(() => {
  const m = props.metrics
  if (m.cacheReadTokens <= 0) return null
  const savings = m.billingAligned ? m.cacheSavingsActual : m.estimatedCacheSavings
  if (!savings || savings <= 0) return null

  const totalPrompt = m.inputTokens + m.cacheCreationTokens + m.cacheReadTokens
  const ratio =
    m.cacheHitRatio !== null && m.cacheHitRatio > 0
      ? m.cacheHitRatio
      : totalPrompt > 0
        ? m.cacheReadTokens / totalPrompt
        : 0
  return {
    ratioStr: `${(ratio * 100).toFixed(0)}%`,
    ratioPreciseStr: `${(ratio * 100).toFixed(1)}%`,
    savingsStr: formatCreditAmount(savings),
    isSubscription: m.billingType === 1,
  }
})

const compactCacheText = computed(() => {
  if (!cacheStats.value) return ''
  return t('playground.metrics.cacheSavedCompact', {
    savings: cacheStats.value.savingsStr,
    ratio: cacheStats.value.ratioStr,
  })
})

const cacheHitHighlightText = computed(() => {
  if (!cacheStats.value) return ''
  if (cacheStats.value.isSubscription) {
    return t('playground.metrics.cacheSavedSubscription', {
      ratio: cacheStats.value.ratioPreciseStr,
      savings: cacheStats.value.savingsStr,
    })
  }
  return t('playground.metrics.cacheSavedBalance', {
    ratio: cacheStats.value.ratioPreciseStr,
    savings: cacheStats.value.savingsStr,
  })
})

const showFallbackNotice = computed(() => {
  const m = props.metrics
  return Boolean(
    m.billingAligned &&
      m.settledGroupId &&
      m.requestedGroupId &&
      m.settledGroupId !== m.requestedGroupId
  )
})
</script>
