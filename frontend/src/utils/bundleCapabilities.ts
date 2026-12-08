import type { BundleCapabilityDomain } from '@/types/virtualBundle'

export const CAPABILITY_BADGE_CLASSES: Record<string, string> = {
  chat: 'bg-sky-50 text-sky-700 ring-sky-200 dark:bg-sky-900/30 dark:text-sky-300 dark:ring-sky-800/60',
  image: 'bg-violet-50 text-violet-700 ring-violet-200 dark:bg-violet-900/30 dark:text-violet-300 dark:ring-violet-800/60',
  video: 'bg-amber-50 text-amber-700 ring-amber-200 dark:bg-amber-900/30 dark:text-amber-300 dark:ring-amber-800/60',
  tts: 'bg-emerald-50 text-emerald-700 ring-emerald-200 dark:bg-emerald-900/30 dark:text-emerald-300 dark:ring-emerald-800/60',
  stt: 'bg-teal-50 text-teal-700 ring-teal-200 dark:bg-teal-900/30 dark:text-teal-300 dark:ring-teal-800/60',
  bgm: 'bg-rose-50 text-rose-700 ring-rose-200 dark:bg-rose-900/30 dark:text-rose-300 dark:ring-rose-800/60',
}

export function capabilityBadgeClass(cap: string): string {
  return (
    CAPABILITY_BADGE_CLASSES[cap] ??
    'bg-gray-100 text-gray-700 ring-gray-200 dark:bg-dark-700 dark:text-gray-300 dark:ring-dark-600'
  )
}

/**
 * Given all capabilities declared by a bundle and the subset currently selected
 * in a key form, returns the `allowed_capabilities` payload for create/update:
 * - Selecting all declared capabilities (or none when user leaves inherit mode)
 *   normalizes to `[]` (inherit all current & future bundle capabilities).
 * - Selecting a strict non-empty subset returns that normalized subset.
 */
export function normalizeKeyCapabilitiesPayload(
  declaredCapabilities: readonly string[],
  selectedCapabilities: readonly string[],
  restrictEnabled: boolean
): string[] {
  if (!restrictEnabled) {
    return []
  }
  const declaredSet = new Set(declaredCapabilities)
  const filtered = Array.from(
    new Set(selectedCapabilities.filter((cap) => declaredSet.has(cap)))
  )
  if (filtered.length === 0 || filtered.length >= declaredSet.size) {
    return []
  }
  return filtered
}

export function isBundleCapabilityDomain(value: string): value is BundleCapabilityDomain {
  return value === 'chat' || value === 'image' || value === 'video' || value === 'tts' || value === 'stt' || value === 'bgm'
}
