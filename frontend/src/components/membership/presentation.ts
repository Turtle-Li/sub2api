import { useI18n } from 'vue-i18n'
import type { Membership, MembershipLevel, MembershipTierInfo } from '@/types/membership'

export const levelTag = (level: MembershipLevel) => `Lv.${level}`

export function useTierLabels() {
  const { t, locale } = useI18n()
  const title = (level: MembershipLevel, tiers: MembershipTierInfo[]) => tiers.find(tier => tier.level === level)?.display_name || t(`membership.levels.${level}`)
  const amount = (value: number) => value.toLocaleString(locale.value, { maximumFractionDigits: 8 })
  return { title, amount }
}

/**
 * What a member may see: the effective tier and, only while the level follows
 * recharges, the single next open goal. Wider (admin or legacy) responses are
 * narrowed here so no later names, thresholds or notes leak into member views.
 */
export function memberScope(data: Membership) {
  const goal = data.manual_level === null ? data.next_upgrade : null
  const pick = (level: MembershipLevel | undefined) => level === undefined ? undefined : data.tiers.find(tier => tier.level === level)
  return { goal, current: pick(data.level), next: pick(goal?.level) }
}

/** Status sentence when there is no upgrade goal to show. */
export function idleStatusKey(data: Membership) {
  if (data.manual_level !== null) return 'membership.manualProgress'
  if (data.level === 6) return 'membership.highest'
  return data.level > 0 ? 'membership.topPublished' : 'membership.unpublished'
}
