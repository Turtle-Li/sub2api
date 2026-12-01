import { computed } from 'vue'
import { i18n } from '@/i18n'
import { membershipLevels } from '@/types/membership'

// Fixture for ?level=0..6 (or level=none for the null / loading fallback), plus optional ?tierName=... for custom titles.
const params = new URLSearchParams(location.search)
const raw = params.get('level') ?? '6'
const customName = params.get('tierName')
const level = membershipLevels.find(id => String(id) === raw) ?? null
export function useShellMembership() {
  return {
    identity: computed(() =>
      level === null ? null : { level, displayName: customName ?? i18n.global.t(`membership.levels.${level}`) }
    ),
  }
}
