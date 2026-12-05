<template>
  <div class="space-y-1">
    <div class="flex items-center justify-between gap-2 text-xs">
      <span class="text-gray-500 dark:text-gray-400">{{ label }}</span>
      <span class="font-medium tabular-nums" :class="textClass">
        <template v-if="state.hasCap">
          {{ formatCredit(spent) }} / {{ formatCredit(cap) }}
          <span class="ml-1 text-[11px] opacity-80">({{ Math.round(state.percent) }}%)</span>
        </template>
        <template v-else>
          {{ formatCredit(spent) }} / {{ t('team.common.unlimited') }}
        </template>
      </span>
    </div>
    <div v-if="state.hasCap" class="h-1.5 w-full overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700">
      <div
        class="h-full rounded-full transition-all duration-300"
        :class="barClass"
        :style="{ width: `${state.clampedPercent}%` }"
      />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { computeBudgetState, formatCredit } from '../utils'

const props = withDefaults(
  defineProps<{
    label: string
    spent?: number
    cap?: number
    alertThresholdPct?: number
  }>(),
  {
    spent: 0,
    cap: 0,
    alertThresholdPct: 80,
  }
)

const { t } = useI18n()

const state = computed(() => computeBudgetState(props.spent, props.cap, props.alertThresholdPct))

const barClass = computed(() => {
  if (state.value.tone === 'danger') return 'bg-red-500'
  if (state.value.tone === 'warning') return 'bg-amber-500'
  return 'bg-primary-500'
})

const textClass = computed(() => {
  if (state.value.tone === 'danger') return 'text-red-600 dark:text-red-400'
  if (state.value.tone === 'warning') return 'text-amber-600 dark:text-amber-400'
  return 'text-gray-700 dark:text-gray-200'
})
</script>
