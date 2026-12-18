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
    size?: 'xs' | 'sm'
    label?: string
  }>(),
  {
    count: 0,
    dot: false,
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
    return 'inline-block h-2 w-2 shrink-0 rounded-full bg-rose-500 ring-2 ring-white dark:ring-[#141824]'
  }
  const sizeClass =
    props.size === 'sm'
      ? 'min-w-[20px] h-5 px-1.5 text-[11px]'
      : 'min-w-[18px] h-[18px] px-1 text-[10px]'
  return [
    'inline-flex shrink-0 items-center justify-center rounded-full bg-rose-500 font-semibold leading-none text-white tabular-nums shadow-sm',
    sizeClass,
  ]
})
</script>
