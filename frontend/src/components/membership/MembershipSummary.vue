<template>
  <div class="summary-host" data-test="membership-summary" :data-level="data.level" :style="tierVars(data.level)"><div class="summary">
    <div class="summary-title flex min-w-0 items-center gap-3">
      <span class="summary-badge"><MembershipBadge :level="data.level" :label="t('membership.badgeLabel', { title: title(data.level, data.tiers) })" class="h-full w-full" /></span>
      <div class="min-w-0">
        <p class="text-xs text-gray-500 dark:text-dark-300">{{ t('membership.title') }}</p>
        <p class="mt-0.5 flex flex-wrap items-baseline gap-x-2 font-semibold">
          <span class="summary-name break-words">{{ title(data.level, data.tiers) }}</span>
          <span class="text-xs font-medium tabular-nums text-gray-500 dark:text-dark-300">{{ levelTag(data.level) }}</span>
        </p>
      </div>
    </div>
    <div class="summary-goal min-w-0" aria-live="polite">
      <template v-if="scope.goal">
        <p class="text-sm text-gray-700 dark:text-dark-200">{{ t('membership.untilNext', { title: title(scope.goal.level, data.tiers), amount: amount(scope.goal.remaining) }) }}</p>
        <div class="summary-xp mt-1.5" :style="next ? tierVars(next, 'next') : undefined" role="progressbar" :aria-label="t('membership.progress')" aria-valuemin="0" :aria-valuemax="scope.goal.target" :aria-valuenow="Math.min(data.total_recharged, scope.goal.target)">
          <span :style="{ width: `${percent}%` }" />
        </div>
      </template>
      <p v-else class="text-sm text-gray-600 dark:text-dark-300">{{ t(idleStatusKey(data)) }}</p>
    </div>
    <RouterLink to="/membership" class="summary-link shrink-0 text-sm font-medium text-primary-700 hover:underline dark:text-primary-300">{{ t('membership.openCenter') }} <span aria-hidden="true">→</span></RouterLink>
  </div></div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Membership } from '@/types/membership'
import MembershipBadge from './MembershipBadge.vue'
import { idleStatusKey, levelTag, memberScope, useTierLabels } from './presentation'
import { tierVars } from './tierArt'

const props = defineProps<{ data: Membership }>()
const { t } = useI18n()
const { title, amount } = useTierLabels()
const scope = computed(() => memberScope(props.data))
const next = computed(() => scope.value.goal?.level)
const percent = computed(() => {
  const goal = scope.value.goal
  return goal && goal.target > 0 ? Math.max(0, Math.min(100, (props.data.total_recharged / goal.target) * 100)) : 0
})
</script>

<style scoped>
/* Narrow: title + link on one row, progress below. Wide: one row. Container-based so it fits any host card. */
.summary-host { container-type: inline-size; }
.summary { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: .75rem 1.5rem; align-items: center; }
.summary-goal { grid-column: 1 / -1; grid-row: 2; }
@container (min-width: 36rem) {
  .summary { grid-template-columns: minmax(8rem, auto) minmax(0, 1fr) auto; }
  .summary-goal { grid-column: auto; grid-row: auto; }
}
.summary-badge { @apply relative grid h-11 w-11 shrink-0 place-items-center rounded-full p-1;
  background: radial-gradient(circle, color-mix(in srgb, var(--tier-glow) 28%, transparent), transparent 72%); }
.summary-name { color: var(--tier-ink); }
/* King: the badge sits on an obsidian coin with a gold rim so Lv.6 reads black-gold even at summary size. */
.summary-host[data-level="6"] .summary-badge { background: radial-gradient(circle at 50% 35%, #2b261e, #0e0d0b 75%); box-shadow: inset 0 0 0 1.5px #c9a24a, 0 2px 6px -2px rgb(20 16 10 / .5); }
.dark .summary-host[data-level="6"] .summary-badge { box-shadow: inset 0 0 0 1.5px #c9a24a, 0 0 10px -3px rgb(201 162 74 / .5); }
.dark .summary-name { color: var(--tier-night); }
.summary-xp { @apply h-2 overflow-hidden rounded-full; background: color-mix(in srgb, var(--tier-core) 8%, #e5e7eb); }
.dark .summary-xp { background: color-mix(in srgb, var(--tier-glow) 12%, #1f2937); }
.summary-xp > span { display: block; height: 100%; border-radius: inherit; background: linear-gradient(90deg, var(--tier-core), var(--next-core, var(--tier-glow))); transition: width .6s ease; }
@media (prefers-reduced-motion: reduce) { .summary-xp > span { transition: none; } }
</style>
