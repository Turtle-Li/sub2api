<template>
  <svg viewBox="0 0 64 64" class="membership-badge" :class="locked && 'is-locked'" :data-badge="level"
    :role="label ? 'img' : undefined" :aria-label="label || undefined" :aria-hidden="label ? undefined : 'true'" focusable="false">
    <!-- eslint-disable-next-line vue/no-v-html -- static, trusted badge artwork from tierArt.ts -->
    <g v-html="badgeMarkup[level]" />
  </svg>
</template>

<script setup lang="ts">
import type { MembershipLevel } from '@/types/membership'
import { badgeMarkup } from './tierArt'

defineProps<{ level: MembershipLevel; label?: string; locked?: boolean }>()
</script>

<style scoped>
.membership-badge { display: block; overflow: visible; }
.membership-badge.is-locked { filter: grayscale(.85) brightness(1.05) contrast(.8); opacity: .55; }
.dark .membership-badge.is-locked { filter: grayscale(.85) brightness(.85) contrast(.85); opacity: .5; }
</style>
