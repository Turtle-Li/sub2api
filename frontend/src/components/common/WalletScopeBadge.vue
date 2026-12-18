<template>
  <span class="inline-flex max-w-full flex-wrap items-center gap-1">
    <span
      v-if="isTeam"
      :class="teamBadgeClass"
      :title="teamTooltip"
      data-testid="wallet-scope-badge-team"
    >
      <svg class="h-3 w-3 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true">
        <path stroke-linecap="round" stroke-linejoin="round" d="M16 19v-1.2a3.2 3.2 0 0 0-3.2-3.2H7.2A3.2 3.2 0 0 0 4 17.8V19" />
        <circle cx="10" cy="8.5" r="3" />
        <path stroke-linecap="round" stroke-linejoin="round" d="M20 19v-1.1a3 3 0 0 0-2.1-2.85M15.8 5.7a3 3 0 0 1 0 5.6" />
      </svg>
      <span class="min-w-0 truncate">{{ teamLabel }}</span>
      <span
        v-if="isTeamThenPersonal"
        class="ml-0.5 shrink-0 rounded bg-amber-500/20 px-1 py-px text-[9px] font-semibold leading-tight text-amber-700 dark:bg-amber-400/20 dark:text-amber-300"
        data-testid="wallet-scope-badge-auto-fallback"
      >
        {{ isEn ? 'Auto' : '兜底' }}
      </span>
    </span>
    <span
      v-else-if="showPersonal"
      :class="personalBadgeClass"
      :title="isEn ? 'Billed to Personal Wallet (Personal concurrency only)' : '仅个人钱包扣费（团队并发不参与）'"
      data-testid="wallet-scope-badge-personal"
    >
      <svg class="h-3 w-3 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true">
        <path stroke-linecap="round" stroke-linejoin="round" d="M3.75 7.5A2.25 2.25 0 0 1 6 5.25h12A2.25 2.25 0 0 1 20.25 7.5v9A2.25 2.25 0 0 1 18 18.75H6A2.25 2.25 0 0 1 3.75 16.5v-9Z" />
        <path stroke-linecap="round" stroke-linejoin="round" d="M15.75 12h4.5m-2.25 0h.008v.008H18V12Z" />
      </svg>
      <span>{{ isEn ? 'Personal' : '个人钱包' }}</span>
    </span>
    <span
      v-if="fallback"
      :class="fallbackBadgeClass"
      :title="isEn ? 'Team balance/budget exceeded; billed to personal wallet automatically' : '团队余额或预算不足，已自动回退个人余额扣费'"
      data-testid="wallet-scope-badge-fallback"
    >
      <svg class="h-3 w-3 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" aria-hidden="true">
        <path stroke-linecap="round" stroke-linejoin="round" d="M9 15 3 9m0 0 6-6M3 9h12a6 6 0 0 1 0 12h-3" />
      </svg>
      <span>{{ isEn ? 'Personal fallback' : '回退个人' }}</span>
    </span>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

const props = withDefaults(
  defineProps<{
    scope?: 'personal' | 'team' | string | null
    billingMode?: 'personal' | 'team' | 'team_then_personal' | string | null
    teamId?: number | null
    teamName?: string | null
    fallback?: boolean
    size?: 'xs' | 'sm'
    showPersonal?: boolean
  }>(),
  {
    scope: null,
    billingMode: null,
    teamId: null,
    teamName: null,
    fallback: false,
    size: 'xs',
    showPersonal: true,
  }
)

const { locale } = useI18n()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))

const isTeamThenPersonal = computed(() => props.billingMode === 'team_then_personal')
const isTeam = computed(
  () =>
    props.billingMode === 'team' ||
    props.billingMode === 'team_then_personal' ||
    props.scope === 'team' ||
    (props.teamId != null && props.teamId > 0)
)

const teamLabel = computed(() => {
  const name = props.teamName?.trim()
  if (name) return name
  return isEn.value ? 'Team Wallet' : '团队钱包'
})

const teamTooltip = computed(() => {
  const name = props.teamName?.trim()
  if (isTeamThenPersonal.value) {
    if (isEn.value) {
      return name
        ? `Team First (${name}) · Falls back to personal wallet if team balance/budget is insufficient`
        : 'Team First · Falls back to personal wallet if insufficient'
    }
    return name
      ? `优先扣团队钱包（${name}），余额或预算不足时自动回退个人钱包`
      : '优先团队钱包，余额或预算不足时自动回退个人钱包'
  }
  if (isEn.value) {
    return name ? `Team Wallet Only · ${name}` : 'Team Wallet Only'
  }
  return name ? `仅团队钱包扣费 · ${name}` : '仅团队钱包扣费'
})

const sizeClasses = computed(() =>
  props.size === 'sm' ? 'px-2 py-0.5 text-[11px] gap-1' : 'px-1.5 py-0.5 text-[10.5px] gap-1'
)

const teamBadgeClass = computed(() => [
  'inline-flex max-w-full min-w-0 items-center rounded-md font-medium ring-1 ring-inset',
  isTeamThenPersonal.value
    ? 'bg-indigo-500/12 text-indigo-700 ring-indigo-500/25 dark:bg-indigo-500/15 dark:text-indigo-300 dark:ring-indigo-400/30'
    : 'bg-violet-500/12 text-violet-700 ring-violet-500/20 dark:bg-violet-500/15 dark:text-violet-300 dark:ring-violet-400/25',
  sizeClasses.value,
])

const personalBadgeClass = computed(() => [
  'inline-flex shrink-0 items-center rounded-md font-medium bg-gray-100/90 text-gray-600 ring-1 ring-inset ring-gray-200/80 dark:bg-white/[0.06] dark:text-zinc-300 dark:ring-white/[0.08]',
  sizeClasses.value,
])

const fallbackBadgeClass = computed(() => [
  'inline-flex shrink-0 items-center rounded-md font-medium bg-amber-500/12 text-amber-700 ring-1 ring-inset ring-amber-500/25 dark:bg-amber-500/15 dark:text-amber-300 dark:ring-amber-400/30',
  sizeClasses.value,
])
</script>
