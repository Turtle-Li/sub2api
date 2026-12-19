<template>
  <span class="inline-flex max-w-full flex-wrap items-center gap-1">
    <template v-if="variant === 'cost-tag'">
      <span
        v-if="isTeam"
        :class="costTagTeamClass"
        :title="teamTooltip"
        :aria-label="teamTooltip"
        data-testid="wallet-scope-badge-team"
      >
        {{ isEn ? 'T' : '团' }}
      </span>
      <span
        v-else-if="showPersonal"
        :class="costTagPersonalClass"
        :title="personalTooltip"
        :aria-label="personalTooltip"
        data-testid="wallet-scope-badge-personal"
      >
        {{ isEn ? 'P' : '个' }}
      </span>
    </template>
    <template v-else>
      <span
        v-if="isTeam"
        :class="teamBadgeClass"
        :title="teamTooltip"
        :aria-label="teamTooltip"
        data-testid="wallet-scope-badge-team"
      >
        <svg
          :class="iconSizeClass"
          viewBox="0 0 24 24"
          fill="none"
          aria-hidden="true"
          data-testid="wallet-scope-icon-team"
        >
          <circle cx="12" cy="8.25" r="3.1" fill="currentColor" fill-opacity="0.22" stroke="currentColor" stroke-width="1.75" />
          <path
            d="M6.8 19.2v-1.15a4.6 4.6 0 0 1 4.6-4.6h1.2a4.6 4.6 0 0 1 4.6 4.6v1.15"
            stroke="currentColor"
            stroke-width="1.75"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
          <circle cx="5.75" cy="10.2" r="2.05" stroke="currentColor" stroke-width="1.5" opacity="0.78" />
          <path
            d="M2.6 18.6v-.65a3.1 3.1 0 0 1 2.45-3.03"
            stroke="currentColor"
            stroke-width="1.5"
            stroke-linecap="round"
            opacity="0.78"
          />
          <circle cx="18.25" cy="10.2" r="2.05" stroke="currentColor" stroke-width="1.5" opacity="0.78" />
          <path
            d="M21.4 18.6v-.65a3.1 3.1 0 0 0-2.45-3.03"
            stroke="currentColor"
            stroke-width="1.5"
            stroke-linecap="round"
            opacity="0.78"
          />
        </svg>
        <span v-if="showTeamLabel" class="min-w-0 truncate">{{ teamLabel }}</span>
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
        :title="personalTooltip"
        :aria-label="personalTooltip"
        data-testid="wallet-scope-badge-personal"
      >
        <svg
          :class="iconSizeClass"
          viewBox="0 0 24 24"
          fill="none"
          aria-hidden="true"
          data-testid="wallet-scope-icon-personal"
        >
          <circle cx="12" cy="8.4" r="3.45" fill="currentColor" fill-opacity="0.2" stroke="currentColor" stroke-width="1.8" />
          <path
            d="M5.4 19.35v-1.1a5.8 5.8 0 0 1 5.8-5.8h1.6a5.8 5.8 0 0 1 5.8 5.8v1.1"
            stroke="currentColor"
            stroke-width="1.8"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
        </svg>
      </span>
    </template>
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
    iconOnly?: boolean
    variant?: 'default' | 'cost-tag'
  }>(),
  {
    scope: null,
    billingMode: null,
    teamId: null,
    teamName: null,
    fallback: false,
    size: 'xs',
    showPersonal: true,
    iconOnly: false,
    variant: 'default',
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

const teamLabel = computed(() => props.teamName?.trim() || '')
const showTeamLabel = computed(() => !props.iconOnly && teamLabel.value.length > 0)

const personalTooltip = computed(() =>
  isEn.value
    ? 'Personal Wallet (Personal concurrency only)'
    : '个人钱包扣费（仅个人并发）'
)

const teamTooltip = computed(() => {
  const name = teamLabel.value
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
    return name ? `Team Wallet · ${name}` : 'Team Wallet'
  }
  return name ? `团队钱包扣费 · ${name}` : '团队钱包扣费'
})

const iconSizeClass = computed(() =>
  props.size === 'sm' ? 'h-3.5 w-3.5 shrink-0' : 'h-3 w-3 shrink-0'
)

const teamBadgeClass = computed(() => [
  'inline-flex max-w-full min-w-0 items-center justify-center font-medium ring-1 ring-inset transition-colors',
  isTeamThenPersonal.value
    ? 'bg-indigo-500/12 text-indigo-700 ring-indigo-500/25 dark:bg-indigo-500/15 dark:text-indigo-300 dark:ring-indigo-400/30'
    : 'bg-violet-500/12 text-violet-700 ring-violet-500/25 dark:bg-violet-500/15 dark:text-violet-300 dark:ring-violet-400/30',
  showTeamLabel.value || isTeamThenPersonal.value
    ? (props.size === 'sm' ? 'rounded-full px-2 py-0.5 text-[11px] gap-1' : 'rounded-full px-1.5 py-0.5 text-[10.5px] gap-1')
    : (props.size === 'sm' ? 'h-5 w-5 rounded-full' : 'h-[18px] w-[18px] rounded-full'),
])

const personalBadgeClass = computed(() => [
  'inline-flex shrink-0 items-center justify-center rounded-full bg-sky-500/10 text-sky-600 ring-1 ring-inset ring-sky-500/20 transition-colors dark:bg-sky-400/12 dark:text-sky-300 dark:ring-sky-400/25',
  props.size === 'sm' ? 'h-5 w-5' : 'h-[18px] w-[18px]',
])

const costTagTeamClass =
  'inline-flex shrink-0 items-center justify-center rounded px-1 py-px font-sans text-[10px] font-semibold leading-tight ring-1 ring-inset bg-violet-100 text-violet-700 ring-violet-200 dark:bg-violet-500/20 dark:text-violet-300 dark:ring-violet-500/30'

const costTagPersonalClass =
  'inline-flex shrink-0 items-center justify-center rounded px-1 py-px font-sans text-[10px] font-semibold leading-tight ring-1 ring-inset bg-sky-50 text-sky-600 ring-sky-200/80 dark:bg-sky-500/15 dark:text-sky-300 dark:ring-sky-500/25'

const fallbackBadgeClass = computed(() => [
  'inline-flex shrink-0 items-center rounded-md font-medium bg-amber-500/12 text-amber-700 ring-1 ring-inset ring-amber-500/25 dark:bg-amber-500/15 dark:text-amber-300 dark:ring-amber-400/30',
  props.size === 'sm' ? 'px-2 py-0.5 text-[11px] gap-1' : 'px-1.5 py-0.5 text-[10.5px] gap-1',
])
</script>
