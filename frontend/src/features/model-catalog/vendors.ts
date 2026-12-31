import { digitalHumanOrderIndex } from '@/features/video-studio/digitalHumanPolicy'
import type { PublicVideoModel, PublicVideoPriceTier } from './api'

export interface VendorMeta {
  id: string
  labelZh: string
  labelEn: string
  short: string
  dotColor: string
}

const VENDOR_CATALOG: Record<string, VendorMeta> = {
  openai: { id: 'openai', labelZh: 'OpenAI', labelEn: 'OpenAI', short: 'OA', dotColor: '#10b981' },
  anthropic: { id: 'anthropic', labelZh: 'Anthropic', labelEn: 'Anthropic', short: 'CL', dotColor: '#f59e0b' },
  google: { id: 'google', labelZh: 'Google', labelEn: 'Google', short: 'GG', dotColor: '#3b82f6' },
  bytedance: { id: 'bytedance', labelZh: '即梦 / 字节', labelEn: 'ByteDance / Seed', short: 'SD', dotColor: '#38bdf8' },
  kling: { id: 'kling', labelZh: '可灵 Kling', labelEn: 'Kling', short: 'KL', dotColor: '#8b5cf6' },
  deepseek: { id: 'deepseek', labelZh: 'DeepSeek', labelEn: 'DeepSeek', short: 'DS', dotColor: '#6366f1' },
  qwen: { id: 'qwen', labelZh: '通义千问 / 万相', labelEn: 'Qwen / Wan', short: 'QW', dotColor: '#7c3aed' },
  xai: { id: 'xai', labelZh: 'xAI Grok', labelEn: 'xAI Grok', short: 'xA', dotColor: '#94a3b8' },
  minimax: { id: 'minimax', labelZh: 'MiniMax 海螺', labelEn: 'MiniMax', short: 'MM', dotColor: '#ec4899' },
  zhipu: { id: 'zhipu', labelZh: '智谱 GLM', labelEn: 'Zhipu GLM', short: 'ZP', dotColor: '#06b6d4' },
  moonshot: { id: 'moonshot', labelZh: '月之暗面 Kimi', labelEn: 'Moonshot Kimi', short: 'KM', dotColor: '#0ea5e9' },
  tencent: { id: 'tencent', labelZh: '腾讯混元', labelEn: 'Tencent Hunyuan', short: 'HY', dotColor: '#2563eb' },
  suno: { id: 'suno', labelZh: 'Suno AI', labelEn: 'Suno AI', short: 'SN', dotColor: '#f43f5e' },
  muse: { id: 'muse', labelZh: 'Muse', labelEn: 'Muse', short: 'MS', dotColor: '#a855f7' },
  digital_human: { id: 'digital_human', labelZh: '数字人', labelEn: 'Digital Human', short: 'DH', dotColor: '#14b8a6' },
  mistral: { id: 'mistral', labelZh: 'Mistral', labelEn: 'Mistral', short: 'MI', dotColor: '#f97316' },
  meta: { id: 'meta', labelZh: 'Meta Llama', labelEn: 'Meta Llama', short: 'MT', dotColor: '#2563eb' },
  other: { id: 'other', labelZh: '其他厂商', labelEn: 'Other', short: 'AI', dotColor: '#64748b' },
}

export function getVendorMeta(vendor: string): VendorMeta {
  const key = (vendor || 'other').toLowerCase().trim()
  if (VENDOR_CATALOG[key]) return VENDOR_CATALOG[key]
  const clean = key.charAt(0).toUpperCase() + key.slice(1)
  return {
    id: key,
    labelZh: clean,
    labelEn: clean,
    short: key.slice(0, 2).toUpperCase() || 'AI',
    dotColor: '#64748b',
  }
}

export function vendorLabel(vendor: string, isEn: boolean): string {
  const meta = getVendorMeta(vendor)
  return isEn ? meta.labelEn : meta.labelZh
}

export function currencySymbol(currency?: string | null): string {
  return (currency || 'CNY').toUpperCase() === 'USD' ? '$' : '¥'
}

/**
 * Formats a monetary value cleanly: keeps at least 2 decimals for readable
 * prices, up to 4 decimals for micro-prices, trimming trailing noise.
 */
export function formatCatalogMoney(value: number | null | undefined, currency?: string | null): string {
  if (value == null || !Number.isFinite(value)) return '—'
  const sym = currencySymbol(currency)
  if (value === 0) return `${sym}0.00`
  const abs = Math.abs(value)
  if (abs >= 0.01) {
    const fixed4 = Number(value.toFixed(4))
    const str = fixed4.toString()
    const parts = str.split('.')
    if (parts.length === 1) return `${sym}${parts[0]}.00`
    if (parts[1].length < 2) return `${sym}${parts[0]}.${parts[1].padEnd(2, '0')}`
    return `${sym}${str}`
  }
  const fixed6 = Number(value.toFixed(6)).toString()
  return `${sym}${fixed6}`
}

export function formatMoneyRange(minVal: number, maxVal: number, currency?: string | null): string {
  if (Math.abs(maxVal - minVal) < 1e-6) {
    return formatCatalogMoney(minVal, currency)
  }
  return `${formatCatalogMoney(minVal, currency)}–${formatCatalogMoney(maxVal, currency)}`
}

export function formatPerMillionFromToken(
  perToken: number | null | undefined,
  rate: number,
  currency: string,
  usdRate: number
): string {
  if (perToken == null || !Number.isFinite(perToken)) return '—'
  let val = perToken * 1_000_000 * rate
  if (currency.toUpperCase() === 'CNY' && usdRate > 0) {
    val *= usdRate
  }
  return formatCatalogMoney(val, currency)
}

export function formatRateMultiplier(rate: number): string {
  if (!Number.isFinite(rate)) return '1'
  return Number(rate.toFixed(3)).toString()
}

export function isDigitalHumanCatalogModel(model: Pick<PublicVideoModel, 'id' | 'vendor' | 'category'> | null | undefined): boolean {
  if (!model) return false
  if (model.category === 'digital_human') return true
  if ((model.vendor || '').toLowerCase().trim() === 'digital_human') return true
  return digitalHumanOrderIndex(model.id || '') !== 999
}

export function hybridRampSwitchSeconds(
  tier: Pick<PublicVideoPriceTier, 'price_per_second' | 'base_seconds' | 'base_price' | 'step_price'> | null | undefined,
  minSeconds?: number,
  maxSeconds?: number,
): number | null {
  if (!tier) return null
  const perSec = tier.price_per_second
  const basePrice = tier.base_price
  const stepPrice = tier.step_price
  if (
    perSec == null || !Number.isFinite(perSec) || perSec <= 0 ||
    basePrice == null || !Number.isFinite(basePrice) || basePrice <= 0 ||
    stepPrice == null || !Number.isFinite(stepPrice) || stepPrice < 0 ||
    perSec <= stepPrice + 1e-8
  ) {
    return null
  }
  const baseSec = tier.base_seconds ?? minSeconds ?? 4
  const start = Math.max(1, minSeconds ?? baseSec)
  const end = Math.max(start, maxSeconds ?? 180)
  for (let s = start; s <= end; s++) {
    const linear = perSec * s
    const ramp = basePrice + Math.max(0, s - baseSec) * stepPrice
    if (ramp < linear - 1e-6) return s
  }
  return null
}

export function videoDurationPresets(model: PublicVideoModel): number[] {
  const min = model.min_seconds || 5
  const max = model.max_seconds || min
  const def = model.default_seconds || min
  if (min >= max) return [min]
  const switchSec = model.tiers
    .map((t) => hybridRampSwitchSeconds(t, min, max))
    .find((s): s is number => s !== null && s > min && s < max)
  const preferred =
    isDigitalHumanCatalogModel(model) || max >= 120
      ? [def, 30, 60, 120, min, max]
      : switchSec !== undefined
        ? [min, switchSec, max, def, 10, 15]
        : [min, def, 5, 10, 15, max]
  const picked: number[] = []
  for (const sec of preferred) {
    if (sec >= min && sec <= max && !picked.includes(sec)) {
      picked.push(sec)
      if (picked.length >= 4) break
    }
  }
  return picked.sort((a, b) => a - b)
}

export interface VideoCostEstimateOptions {
  longClipThresholdSeconds?: number
  longClipSurchargeMultiplier?: number
}

export function estimateVideoTierCost(
  mode: string,
  tier: PublicVideoPriceTier,
  seconds: number,
  options?: VideoCostEstimateOptions
): number | null {
  if (!tier) return null
  const threshold = options?.longClipThresholdSeconds ?? 0
  const surcharge = options?.longClipSurchargeMultiplier ?? 1
  // Only seconds beyond the threshold carry the long-clip surcharge.
  const extraSeconds = threshold > 0 && surcharge > 1 ? Math.max(0, seconds - threshold) * (surcharge - 1) : 0
  const applyLongFactor = (amount: number): number =>
    Math.round(amount * (1 + extraSeconds / Math.max(1, seconds)) * 1e6) / 1e6

  if (mode === 'per_video' && tier.price_per_video != null) {
    return tier.price_per_video
  }
  const hasPerSec = tier.price_per_second != null && tier.price_per_second > 0
  const hasRamp = tier.base_price != null && tier.base_price > 0 && tier.step_price != null && tier.step_price > 0
  if (hasPerSec && hasRamp) {
    const perSecTotal = tier.price_per_second! * Math.max(1, seconds)
    const baseSec = tier.base_seconds ?? 4
    const extra = Math.max(0, seconds - baseSec)
    const rampTotal = tier.base_price! + extra * tier.step_price!
    return applyLongFactor(Math.min(perSecTotal, rampTotal))
  }
  if (hasRamp) {
    const baseSec = tier.base_seconds ?? 4
    const extra = Math.max(0, seconds - baseSec)
    return applyLongFactor(tier.base_price! + extra * tier.step_price!)
  }
  if (hasPerSec) {
    return applyLongFactor(tier.price_per_second! * Math.max(1, seconds))
  }
  if (tier.price_per_video != null) {
    return tier.price_per_video
  }
  return null
}

export function safeOfficialHref(raw: string): string | undefined {
  try {
    const parsed = new URL(raw)
    return parsed.protocol === 'https:' ? parsed.toString() : undefined
  } catch {
    return undefined
  }
}
