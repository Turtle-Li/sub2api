<template>
  <div class="flex flex-wrap items-center gap-1.5">
    <span
      :class="[
        'inline-flex items-center gap-1 rounded-md px-2 py-0.5 text-xs font-medium tabular-nums',
        statusClass
      ]"
    >
      <!-- Four-square grid icon -->
      <svg class="h-3 w-3 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
        <path stroke-linecap="round" stroke-linejoin="round" d="M3.75 6A2.25 2.25 0 016 3.75h2.25A2.25 2.25 0 0110.5 6v2.25a2.25 2.25 0 01-2.25 2.25H6a2.25 2.25 0 01-2.25-2.25V6zM3.75 15.75A2.25 2.25 0 016 13.5h2.25a2.25 2.25 0 012.25 2.25V18a2.25 2.25 0 01-2.25 2.25H6A2.25 2.25 0 013.75 18v-2.25zM13.5 6a2.25 2.25 0 012.25-2.25H18A2.25 2.25 0 0120.25 6v2.25A2.25 2.25 0 0118 10.5h-2.25a2.25 2.25 0 01-2.25-2.25V6zM13.5 15.75a2.25 2.25 0 012.25-2.25H18a2.25 2.25 0 012.25 2.25V18A2.25 2.25 0 0118 20.25h-2.25A2.25 2.25 0 0113.5 18v-2.25z" />
      </svg>
      <span class="font-mono">{{ current }}</span>
      <span class="text-gray-400 dark:text-gray-500">/</span>
      <span class="font-mono">{{ max }}</span>
    </span>
    <span
      v-if="hasTeam"
      :title="teamTooltip"
      data-testid="user-team-concurrency-pill"
      :class="[
        'inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium tabular-nums ring-1 ring-inset',
        teamStatusClass
      ]"
    >
      <span class="text-[10px] font-semibold">团</span>
      <span class="font-mono">{{ teamCurrent }}</span>
      <span class="opacity-50">/</span>
      <span class="font-mono">{{ teamMaxDisplay }}</span>
    </span>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'

const props = withDefaults(
  defineProps<{
    current: number
    max: number
    teamName?: string
    teamCurrent?: number
    teamEffectiveMax?: number
    teamMemberLimit?: number
    teamTotalMax?: number
  }>(),
  {
    teamName: '',
    teamCurrent: 0,
    teamEffectiveMax: 0,
    teamMemberLimit: 0,
    teamTotalMax: 0,
  }
)

const hasTeam = computed(() => Boolean(props.teamName || (props.teamTotalMax ?? 0) > 0 || (props.teamEffectiveMax ?? 0) > 0))

const teamMaxDisplay = computed(() => {
  if ((props.teamEffectiveMax ?? 0) > 0) return String(props.teamEffectiveMax)
  if ((props.teamTotalMax ?? 0) > 0) return String(props.teamTotalMax)
  return '∞'
})

const teamTooltip = computed(() => {
  const parts: string[] = []
  if (props.teamName) parts.push(`所属团队：${props.teamName}`)
  parts.push(`团队在途：${props.teamCurrent ?? 0} / 单人生效上限 ${teamMaxDisplay.value}`)
  if ((props.teamMemberLimit ?? 0) > 0) {
    parts.push(`成员分配 ${props.teamMemberLimit}（与个人有效并发 ${props.max} 取高）`)
  } else {
    parts.push('成员未单独设限（共享团队总并发池）')
  }
  if ((props.teamTotalMax ?? 0) > 0) {
    parts.push(`团队总池上限：${props.teamTotalMax}`)
  }
  return parts.join(' · ')
})

// Status color based on usage
const statusClass = computed(() => {
  const { current, max } = props

  if (current >= max && max > 0) {
    return 'bg-red-100 text-red-700 dark:bg-red-900/30 dark:text-red-400'
  }
  if (current > 0) {
    return 'bg-yellow-100 text-yellow-700 dark:bg-yellow-900/30 dark:text-yellow-400'
  }
  return 'bg-gray-100 text-gray-600 dark:bg-gray-800 dark:text-gray-400'
})

const teamStatusClass = computed(() => {
  const cur = props.teamCurrent ?? 0
  const cap = props.teamEffectiveMax || props.teamTotalMax || 0
  if (cap > 0 && cur >= cap) {
    return 'bg-red-50 text-red-700 ring-red-500/25 dark:bg-red-950/40 dark:text-red-300 dark:ring-red-400/30'
  }
  if (cur > 0) {
    return 'bg-violet-100 text-violet-700 ring-violet-500/30 dark:bg-violet-500/20 dark:text-violet-200 dark:ring-violet-400/35'
  }
  return 'bg-violet-50/80 text-violet-700/85 ring-violet-500/20 dark:bg-violet-500/10 dark:text-violet-300/90 dark:ring-violet-400/20'
})
</script>
