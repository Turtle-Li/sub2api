export interface OfficialMediaPrice {
  readonly amount: number
  readonly currency: 'CNY'
  readonly unit: 'image' | 'second' | 'video'
  readonly source_name: string
  readonly source_url: string
  readonly verified_on: string
}

export const mediaPriceBasis = '按常规充值 ¥1 = 1 点对比，不含赠送。'

export function isOfficialMediaPrice(value: unknown): value is OfficialMediaPrice {
  if (!value || typeof value !== 'object' || !('amount' in value) || typeof value.amount !== 'number' ||
    !Number.isFinite(value.amount) || value.amount <= 0 || !('currency' in value) || value.currency !== 'CNY' ||
    !('unit' in value) || (value.unit !== 'image' && value.unit !== 'second' && value.unit !== 'video') ||
    !('source_name' in value) || typeof value.source_name !== 'string' || !value.source_name.trim() || value.source_name.length > 160 ||
    !('source_url' in value) || typeof value.source_url !== 'string' || value.source_url.length > 512 ||
    !('verified_on' in value) || typeof value.verified_on !== 'string' || !/^\d{4}-\d{2}-\d{2}$/.test(value.verified_on)) return false
  try {
    const link = new URL(value.source_url)
    return link.protocol === 'https:' && !!link.hostname && !link.username && !link.password && !link.search
  } catch {
    return false
  }
}

const discounts = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 2 })

/** Use the high end of the quote range to decide whether every actual quote is cheaper. */
export function mediaDiscount(official: number, min: number, max = min): string | null {
  if (![official, min, max].every(Number.isFinite) || min < 0 || max < min || max >= official) return null
  // Round toward the original price rather than advertising a larger saving than quoted.
  const tenth = (amount: number) => Math.ceil(amount / official * 1000 - Number.EPSILON * 1000) / 100
  const lower = tenth(min), upper = tenth(max)
  if (upper >= 10) return null
  return lower === upper ? `${discounts.format(upper)} 折` : `${discounts.format(lower)}–${discounts.format(upper)} 折`
}
