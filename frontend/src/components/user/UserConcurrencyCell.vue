<template>
  <div class="flex flex-wrap items-center gap-1.5">
    <span
      data-testid="user-personal-concurrency-pill"
      :class="[
        'inline-flex items-center gap-1 rounded-md px-2 py-0.5 text-xs font-medium tabular-nums ring-1 ring-inset',
        statusClass
      ]"
    >
      <span class="text-[10px] font-semibold">个</span>
      <span class="font-mono">{{ current }}</span>
      <span class="opacity-50">/</span>
      <span class="font-mono">{{ max }}</span>
    </span>
    <span
      v-if="showTeamPill"
      :title="teamTooltip"
      data-testid="user-team-concurrency-pill"
      :class="[
        'inline-flex items-center gap-1 rounded-md px-2 py-0.5 text-xs font-medium tabular-nums ring-1 ring-inset',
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

// Plan A: keep /admin/users clean at rest; only surface the user's team-channel pill
// when this user currently has live in-flight requests routed through the team wallet.
const showTeamPill = computed(() => (props.teamCurrent ?? 0) > 0)

const isSharedPool = computed(() => (props.teamMemberLimit ?? 0) <= 0 || props.max <= 0)

const teamEffectiveCap = computed(() => {
  if (isSharedPool.value) return props.teamTotalMax ?? 0
  return props.teamEffectiveMax || props.teamTotalMax || 0
})

const teamMaxDisplay = computed(() => {
  if (isSharedPool.value) return '共享'
  if ((props.teamEffectiveMax ?? 0) > 0) return String(props.teamEffectiveMax)
  if ((props.teamTotalMax ?? 0) > 0) return String(props.teamTotalMax)
  return '∞'
})

const teamTooltip = computed(() => {
  const parts: string[] = []
  if (props.teamName) parts.push(`所属团队：${props.teamName}`)
  if (isSharedPool.value) {
    parts.push(`该用户团队通道在途：${props.teamCurrent ?? 0}`)
    if ((props.teamTotalMax ?? 0) > 0) {
      parts.push(`成员未单独设限（共享团队总池 ${props.teamTotalMax}）`)
    } else {
      parts.push('成员未单独设限（共享团队总并发池）')
    }
  } else {
    parts.push(`该用户团队通道在途：${props.teamCurrent ?? 0} / 单人生效上限 ${teamMaxDisplay.value}`)
    if ((props.teamMemberLimit ?? 0) > 0) {
      if (props.max > (props.teamMemberLimit ?? 0)) {
        parts.push(`成员分配 ${props.teamMemberLimit}，按个人有效并发 ${props.max} 取高`)
      } else {
        parts.push(`成员分配 ${props.teamMemberLimit}（与个人有效并发 ${props.max} 取高）`)
      }
    }
    if ((props.teamTotalMax ?? 0) > 0) {
      parts.push(`团队总池上限：${props.teamTotalMax}`)
    }
  }
  return parts.join(' · ')
})

// Status color based on usage
const statusClass = computed(() => {
  const { current, max } = props

  if (current >= max && max > 0) {
    return 'bg-red-100 text-red-700 ring-red-500/25 dark:bg-red-900/30 dark:text-red-400 dark:ring-red-400/25'
  }
  if (current > 0) {
    return 'bg-yellow-100 text-yellow-700 ring-yellow-500/25 dark:bg-yellow-900/30 dark:text-yellow-400 dark:ring-yellow-400/25'
  }
  return 'bg-gray-100 text-gray-600 ring-gray-500/15 dark:bg-gray-800 dark:text-gray-400 dark:ring-white/10'
})

const teamStatusClass = computed(() => {
  const cur = props.teamCurrent ?? 0
  const cap = teamEffectiveCap.value
  if (cap > 0 && cur >= cap) {
    return 'bg-red-100 text-red-700 ring-red-500/25 dark:bg-red-900/30 dark:text-red-400 dark:ring-red-400/25'
  }
  if (cur > 0) {
    return 'bg-yellow-100 text-yellow-700 ring-yellow-500/25 dark:bg-yellow-900/30 dark:text-yellow-400 dark:ring-yellow-400/25'
  }
  return 'bg-gray-100 text-gray-600 ring-gray-500/15 dark:bg-gray-800 dark:text-gray-400 dark:ring-white/10'
})
</script>
