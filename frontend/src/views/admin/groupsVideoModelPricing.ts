import { canonicalDigitalHumanId, digitalHumanOrderIndex } from '@/features/video-studio/digitalHumanPolicy'

export const grokVideoPriceResolutions = [
  { key: '480p', label: '480p' },
  { key: '720p', label: '720p' },
  { key: '1080p', label: '1080p' }
] as const

export const grokVideoPriceFamilies = [
  { key: 'grok-imagine-video', label: 'grok-imagine-video' },
  { key: 'grok-imagine-video-1.5', label: 'grok-imagine-video-1.5' }
] as const

export const digitalHumanVideoPriceFamilies = [
  {
    key: 'echo',
    label: 'echo（数字人 · Echo）',
    defaultPrices: { '480p': 0.12 } as Record<string, number>
  },
  {
    key: 'pulse',
    label: 'pulse（数字人 · Pulse）',
    defaultPrices: { '480p': 0.18, '720p': 0.22, '1080p': 0.36 } as Record<string, number>
  },
  {
    key: 'aura',
    label: 'aura（数字人 · Aura）',
    defaultPrices: { '480p': 0.24, '720p': 0.32, '1080p': 0.48 } as Record<string, number>
  },
  {
    key: 'nova',
    label: 'nova（数字人 · Nova）',
    defaultPrices: { '480p': 0.24, '720p': 0.36, '1080p': 0.48 } as Record<string, number>
  },
  {
    key: 'aria',
    label: 'aria（数字人 · Aria）',
    defaultPrices: { '1080p': 0.68 } as Record<string, number>
  }
] as const

const knownFamilyLabels: Readonly<Record<string, string>> = Object.fromEntries(
  digitalHumanVideoPriceFamilies.map(({ key, label }) => [key, label])
)

export function appendDigitalHumanVideoPriceDefaults(
  form: VideoModelPricesForm
): VideoModelPricesForm {
  for (const item of digitalHumanVideoPriceFamilies) {
    const existing = form[item.key] ?? emptyTiers()
    for (const [tier, value] of Object.entries(item.defaultPrices)) {
      if (existing[tier] === null || existing[tier] === undefined || existing[tier] === '') {
        existing[tier] = value
      }
    }
    form[item.key] = existing
  }
  return form
}

export type VideoModelPrices = Record<string, Record<string, number>>
export type VideoModelPricesForm = Record<string, Record<string, number | string | null>>

function normalizeFamily(value: string): string {
  return canonicalDigitalHumanId(value)
}

function normalizePrice(value: unknown): number | null {
  if (value === null || value === undefined || value === '') return null
  const price = Number(value)
  return Number.isFinite(price) && price >= 0 ? price : null
}

function emptyTiers(): Record<string, number | string | null> {
  return Object.fromEntries(grokVideoPriceResolutions.map(({ key }) => [key, null]))
}

// Keep unknown families from an existing group so a future backend catalog is
// not silently discarded when an operator edits another group setting.
export function createVideoModelPricesForm(
  prices?: VideoModelPrices | null
): VideoModelPricesForm {
  const form: VideoModelPricesForm = {}

  for (const [rawFamily, rawTiers] of Object.entries(prices ?? {})) {
    const family = normalizeFamily(rawFamily)
    if (!family || !rawTiers || typeof rawTiers !== 'object') continue
    form[family] ??= emptyTiers()
    const canonical = rawFamily.trim().toLowerCase() === family
    for (const [rawResolution, rawPrice] of Object.entries(rawTiers)) {
      const price = normalizePrice(rawPrice)
      const resolution = rawResolution.trim().toLowerCase()
      if (price !== null && (canonical || form[family][resolution] == null)) form[family][resolution] = price
    }
  }

  for (const { key } of grokVideoPriceFamilies) {
    form[key] ??= emptyTiers()
  }
  return form
}

export function serializeVideoModelPrices(form: VideoModelPricesForm): VideoModelPrices {
  const result: VideoModelPrices = {}
  for (const [rawFamily, tiers] of Object.entries(form)) {
    const family = normalizeFamily(rawFamily)
    if (!family || !tiers || typeof tiers !== 'object') continue

    const normalizedTiers: Record<string, number> = {}
    for (const [rawResolution, rawPrice] of Object.entries(tiers)) {
      const resolution = rawResolution.trim().toLowerCase()
      const price = normalizePrice(rawPrice)
      if (resolution && price !== null) normalizedTiers[resolution] = price
    }
    if (Object.keys(normalizedTiers).length > 0) result[family] = normalizedTiers
  }
  return result
}

export function videoModelPriceFamilyRows(form: VideoModelPricesForm) {
  const known = new Set<string>(grokVideoPriceFamilies.map(({ key }) => key))
  const extra = Object.keys(form)
    .map(normalizeFamily)
    .filter((family) => family && !known.has(family))
    .sort((a, b) => digitalHumanOrderIndex(a) - digitalHumanOrderIndex(b) || a.localeCompare(b))
    .map((key) => ({ key, label: knownFamilyLabels[key] ?? key }))
  return [...grokVideoPriceFamilies, ...extra]
}
