<template>
  <section class="lab-arena-bar" data-testid="playground-compare-benchmark">
    <div class="lab-arena-metrics">
      <!-- TTFT Comparison -->
      <div class="lab-arena-metric">
        <div class="lab-arena-metric-head">
          <span>{{ t('playground.metrics.ttft') }}</span>
          <strong v-if="summary?.fasterTtft" class="is-teal">{{ summary.fasterTtft }}</strong>
          <span v-else class="opacity-60">—</span>
        </div>
        <div class="lab-arena-bars pg-tabular">
          <div class="lab-arena-bar-row">
            <em class="is-a">A</em>
            <div class="lab-arena-track"><span class="is-a" :style="{ width: `${ttftWidthA}%` }" /></div>
            <code>{{ metricsA?.ttftMs != null ? formatDurationMs(metricsA.ttftMs) : '—' }}</code>
          </div>
          <div class="lab-arena-bar-row">
            <em class="is-b">B</em>
            <div class="lab-arena-track"><span class="is-b" :style="{ width: `${ttftWidthB}%` }" /></div>
            <code>{{ metricsB?.ttftMs != null ? formatDurationMs(metricsB.ttftMs) : '—' }}</code>
          </div>
        </div>
      </div>

      <!-- Throughput TPS Comparison -->
      <div class="lab-arena-metric">
        <div class="lab-arena-metric-head">
          <span>{{ t('playground.metrics.tps') }}</span>
          <strong v-if="summary?.fasterTps" class="is-violet">{{ summary.fasterTps }}</strong>
          <span v-else class="opacity-60">—</span>
        </div>
        <div class="lab-arena-bars pg-tabular">
          <div class="lab-arena-bar-row">
            <em class="is-a">A</em>
            <div class="lab-arena-track"><span class="is-a" :style="{ width: `${tpsWidthA}%` }" /></div>
            <code>{{ metricsA?.tps ? `${metricsA.tps.toFixed(1)}/s` : '—' }}</code>
          </div>
          <div class="lab-arena-bar-row">
            <em class="is-b">B</em>
            <div class="lab-arena-track"><span class="is-b" :style="{ width: `${tpsWidthB}%` }" /></div>
            <code>{{ metricsB?.tps ? `${metricsB.tps.toFixed(1)}/s` : '—' }}</code>
          </div>
        </div>
      </div>

      <!-- Real Cost Comparison -->
      <div v-if="!isSimpleMode" class="lab-arena-metric">
        <div class="lab-arena-metric-head">
          <span>{{ t('playground.arena.costMetric') }}</span>
          <strong v-if="summary?.cheaperCost" class="is-emerald">{{ summary.cheaperCost }}</strong>
          <span v-else class="opacity-60">—</span>
        </div>
        <div class="lab-arena-bars pg-tabular">
          <div class="lab-arena-bar-row">
            <em class="is-a">A</em>
            <div class="lab-arena-track"><span class="is-a" :style="{ width: `${costWidthA}%` }" /></div>
            <code>{{ costA != null ? formatCreditAmount(costA) : '—' }}</code>
          </div>
          <div class="lab-arena-bar-row">
            <em class="is-b">B</em>
            <div class="lab-arena-track"><span class="is-b" :style="{ width: `${costWidthB}%` }" /></div>
            <code>{{ costB != null ? formatCreditAmount(costB) : '—' }}</code>
          </div>
        </div>
      </div>
    </div>

    <!-- Human Verdict Vote Bar -->
    <div class="lab-arena-vote">
      <span class="lab-arena-vote-label">{{ t('playground.arena.verdictLabel') }}</span>
      <div class="lab-seg-pill">
        <button
          type="button"
          class="lab-seg-btn"
          :class="{ 'is-active is-a': vote === 'A' }"
          @click="emit('vote', vote === 'A' ? null : 'A')"
        >
          {{ t('playground.arena.voteA') }}
        </button>
        <button
          type="button"
          class="lab-seg-btn"
          :class="{ 'is-active': vote === 'tie' }"
          @click="emit('vote', vote === 'tie' ? null : 'tie')"
        >
          {{ t('playground.arena.voteTie') }}
        </button>
        <button
          type="button"
          class="lab-seg-btn"
          :class="{ 'is-active is-b': vote === 'B' }"
          @click="emit('vote', vote === 'B' ? null : 'B')"
        >
          {{ t('playground.arena.voteB') }}
        </button>
      </div>

      <button
        v-if="vote === 'A' || vote === 'B'"
        type="button"
        class="lab-ghost-btn is-accent"
        @click="emit('keep-winner', vote)"
      >
        {{ t('playground.arena.keepWinner', { slot: vote }) }}
      </button>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatCreditAmount, formatDurationMs } from '../pricing'
import type { PlaygroundArenaVote, PlaygroundMessageMetrics } from '../types'

const props = defineProps<{
  metricsA: PlaygroundMessageMetrics | null
  metricsB: PlaygroundMessageMetrics | null
  summary: {
    fasterTtft: string
    fasterTps: string
    cheaperCost: string
  } | null
  vote: PlaygroundArenaVote
  isSimpleMode?: boolean
}>()

const emit = defineEmits<{
  vote: [winner: PlaygroundArenaVote]
  'keep-winner': [slot: 'A' | 'B']
}>()

const { t } = useI18n()

function resolveCost(m: PlaygroundMessageMetrics | null): number | null {
  if (!m) return null
  return m.billingAligned ? (m.actualCost ?? m.totalCost) : m.estimatedCost
}

const costA = computed(() => resolveCost(props.metricsA))
const costB = computed(() => resolveCost(props.metricsB))

function ratioWidth(val: number | null | undefined, other: number | null | undefined): number {
  const a = typeof val === 'number' && val > 0 ? val : 0
  const b = typeof other === 'number' && other > 0 ? other : 0
  const maxVal = Math.max(a, b)
  if (maxVal <= 0) return 0
  return Math.max(10, Math.round((a / maxVal) * 100))
}

const ttftWidthA = computed(() => ratioWidth(props.metricsA?.ttftMs, props.metricsB?.ttftMs))
const ttftWidthB = computed(() => ratioWidth(props.metricsB?.ttftMs, props.metricsA?.ttftMs))
const tpsWidthA = computed(() => ratioWidth(props.metricsA?.tps, props.metricsB?.tps))
const tpsWidthB = computed(() => ratioWidth(props.metricsB?.tps, props.metricsA?.tps))
const costWidthA = computed(() => ratioWidth(costA.value, costB.value))
const costWidthB = computed(() => ratioWidth(costB.value, costA.value))
</script>
