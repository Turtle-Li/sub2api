<template>
  <span
    class="inline-flex shrink-0 items-center justify-center overflow-hidden transition-colors"
    :class="containerClass"
  >
    <img
      :src="resolvedSrc"
      :alt="alt"
      class="h-full w-full object-contain"
    />
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import ttaiAppIcon from '@/assets/brand/ttai-logo-app-icon.svg'

const props = withDefaults(
  defineProps<{
    src?: string
    alt?: string
    size?: 'sm' | 'md' | 'lg'
  }>(),
  {
    src: '',
    alt: 'TTAPI',
    size: 'md',
  },
)

const resolvedSrc = computed(() => props.src || ttaiAppIcon)

const containerClass = computed(() => {
  const customBorder = props.src
    ? 'border border-gray-200/80 bg-white p-0.5 dark:border-white/[0.14] dark:bg-[#131724]'
    : ''
  if (props.size === 'sm') {
    return `h-8 w-8 rounded-xl ${customBorder}`
  }
  if (props.size === 'lg') {
    return `h-16 w-16 rounded-2xl shadow-lg ${customBorder}`
  }
  return `h-9 w-9 rounded-xl ${customBorder}`
})
</script>
