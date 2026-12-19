<template>
  <span
    v-if="count > 0"
    data-reminder-badge="true"
    :aria-label="ariaLabel"
    :class="badgeClass"
  >
    <template v-if="!dot">{{ formattedCount }}</template>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'

const props = withDefaults(
  defineProps<{
    count?: number
    dot?: boolean
    corner?: boolean
    size?: 'xs' | 'sm'
    label?: string
  }>(),
  {
    count: 0,
    dot: false,
    corner: false,
    size: 'xs',
    label: '',
  }
)

const formattedCount = computed(() => (props.count > 99 ? '99+' : String(props.count)))

const ariaLabel = computed(() => {
  if (props.label) return props.label
  return `${props.count} pending`
})

const badgeClass = computed(() => {
  if (props.dot) {
    return 'pointer-events-none inline-block h-1.5 w-1.5 shrink-0 rounded-full bg-[#e5484d] ring-1 ring-white/80 dark:ring-[#141824]/90'
  }
  if (props.corner) {
    return 'pointer-events-none inline-flex h-[13px] min-w-[13px] shrink-0 items-center justify-center rounded-full bg-[#e5484d] px-[3px] text-[8.5px] font-semibold leading-none tracking-tight text-white tabular-nums ring-[1.5px] ring-white/95 dark:ring-[#141824]'
  }
  const sizeClass =
    props.size === 'sm'
      ? 'min-w-[17px] h-[17px] px-1.5 text-[10px]'
      : 'min-w-[15px] h-[15px] px-1 text-[9.5px]'
  return [
    'inline-flex shrink-0 items-center justify-center rounded-full bg-[#e5484d]/95 font-semibold leading-none text-white tabular-nums',
    sizeClass,
  ]
})
</script>
