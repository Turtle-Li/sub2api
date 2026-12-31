import { isOfficialMediaPrice, mediaDiscount, type OfficialMediaPrice } from '@/utils/mediaPrice'
import { isCCVideoId, isWanVideoId, videoDurationMode, type VideoModel } from './api'

export type VideoMaterialMode = 'text' | 'first_frame' | 'first_last_frame' | 'references'
export type VideoOfficialPrice = OfficialMediaPrice & {
  readonly comparison_material_modes?: readonly VideoMaterialMode[]
}

export function isWanVideoModel(model: Pick<VideoModel, 'id' | 'provider'> | null | undefined): boolean {
  return Boolean(model && (model.provider === 'wan' || isWanVideoId(model.id)))
}

export function isCCVideoModel(model: Pick<VideoModel, 'id' | 'provider'> | null | undefined): boolean {
  return Boolean(model && (model.provider ? model.provider === 'cc' : isCCVideoId(model.id)))
}

export function isAutoOptimalVideoModel(model: Pick<VideoModel, 'id' | 'provider' | 'billing_strategy'> | null | undefined): boolean {
  return Boolean(model && model.billing_strategy === 'auto_optimal')
}

export function isBasePlusSecondVideoModel(model: Pick<VideoModel, 'id' | 'provider' | 'billing_strategy'> | null | undefined): boolean {
  return Boolean(model && model.billing_strategy === 'base_plus_second')
}

export function isPerRequestVideoModel(model: Pick<VideoModel, 'billing_strategy'> | null | undefined): boolean {
  return Boolean(model && model.billing_strategy === 'per_request')
}

export interface VideoBasePlusStepQuote {
  readonly minSeconds: number
  readonly baseAmount: number
  readonly stepAmount: number | null
}

export type VideoQuoteCurve =
  | {
      readonly kind: 'per_request'
      readonly amount: number
    }
  | {
      readonly kind: 'base_plus_second'
      readonly minSeconds: number
      readonly maxSeconds: number
      readonly baseAmount: number
      readonly stepAmount: number | null
    }
  | {
      readonly kind: 'hybrid_ramp'
      readonly minSeconds: number
      readonly maxSeconds: number
      readonly shortPerSecond: number
      readonly switchAtSeconds: number
      readonly switchAmount: number
      readonly longStepAmount: number
    }
  | {
      readonly kind: 'per_second'
      readonly minSeconds: number
      readonly maxSeconds: number
      readonly perSecond: number
    }

export interface VideoQuoteMilestone {
  readonly seconds: number
  readonly amount: number
  readonly isSwitch?: boolean
}

function roundQuoteValue(value: number): number {
  return Number(value.toFixed(6))
}

function tableHasPositiveQuote(table: Readonly<Record<string, number>> | undefined): boolean {
  if (!table) return false
  for (const val of Object.values(table)) {
    if (typeof val === 'number' && Number.isFinite(val) && val > 0) return true
  }
  return false
}

/**
 * Returns the preferred priced size for a CC video model in the active mode
 * (preferring 1280x720 when priced, otherwise the first size in `model.sizes`
 * with at least one positive quote).
 */
export function firstPricedSizeForModel(
  model: VideoModel | null | undefined,
  hasReferenceVideo = false,
): string {
  if (!model || !model.sizes?.length) return ''
  const sizeMap = hasReferenceVideo && isCCVideoModel(model)
    ? model.reference_video_size_quotes
    : model.size_quotes
  if (!sizeMap) return ''
  if (model.sizes.includes('1280x720') && tableHasPositiveQuote(sizeMap['1280x720'])) {
    return '1280x720'
  }
  return model.sizes.find((s) => tableHasPositiveQuote(sizeMap[s])) || ''
}

export function pricedSecondsForSize(
  model: VideoModel | null | undefined,
  size: string,
  hasReferenceVideo = false,
): number[] {
  if (!model || !videoQuoteId(model, hasReferenceVideo)) return []
  const table = resolveQuoteTable(model, size, hasReferenceVideo)
  if (!table) return []
  const out: number[] = []
  for (const [secKey, val] of Object.entries(table)) {
    const sec = Number(secKey)
    if (Number.isSafeInteger(sec) && sec > 0 && typeof val === 'number' && Number.isFinite(val) && val > 0) {
      out.push(sec)
    }
  }
  return out.sort((a, b) => a - b)
}

export function videoQuoteBaseAndStep(
  model: VideoModel | null,
  size: string,
  hasReferenceVideo = false,
): VideoBasePlusStepQuote | null {
  if (!model || !isBasePlusSecondVideoModel(model) || !videoQuoteId(model, hasReferenceVideo)) return null
  const minSeconds = model.min_seconds
  if (!Number.isSafeInteger(minSeconds) || minSeconds <= 0) return null
  let effectiveMin = minSeconds
  let baseAmount = videoQuoteAmount(model, size, effectiveMin, hasReferenceVideo)
  if (baseAmount === null && isCCVideoModel(model)) {
    const priced = pricedSecondsForSize(model, size, hasReferenceVideo)
    const fallbackMin = priced.find((s) => s >= minSeconds) ?? priced[0]
    if (fallbackMin !== undefined) {
      effectiveMin = fallbackMin
      baseAmount = videoQuoteAmount(model, size, effectiveMin, hasReferenceVideo)
    }
  }
  if (baseAmount === null) return null
  const nextAmount = videoQuoteAmount(model, size, effectiveMin + 1, hasReferenceVideo)
  const rawStep = nextAmount !== null ? Number((nextAmount - baseAmount).toFixed(8)) : null
  const stepAmount = rawStep !== null && Number.isFinite(rawStep) && rawStep > 0 ? rawStep : null
  return { minSeconds: effectiveMin, baseAmount, stepAmount }
}

/**
 * Analyzes the authoritative per-second quote table for a (model, size) pair and
 * classifies it into per_request, base_plus_second, hybrid_ramp (linear short clip
 * transitioning into a cheaper long-clip ramp), or flat per_second.
 */
export function analyzeVideoQuoteCurve(
  model: VideoModel | null,
  size: string,
  hasReferenceVideo = false,
): VideoQuoteCurve | null {
  if (!model || !videoQuoteId(model, hasReferenceVideo) || (model.currency !== 'CNY' && model.currency !== 'USD')) {
    return null
  }
  if (videoDurationMode(model) === 'automatic' || isPerRequestVideoModel(model)) {
    const amount = videoQuoteAmount(model, size, model.default_seconds, hasReferenceVideo)
    if (amount === null) return null
    return { kind: 'per_request', amount }
  }
  const secs = pricedSecondsForSize(model, size, hasReferenceVideo)
  if (!secs.length) return null
  const minSeconds = secs[0]
  const maxSeconds = secs[secs.length - 1]
  const q = (sec: number) => videoQuoteAmount(model, size, sec, hasReferenceVideo)!

  if (isBasePlusSecondVideoModel(model)) {
    const pair = videoQuoteBaseAndStep(model, size, hasReferenceVideo)
    if (!pair) return null
    return {
      kind: 'base_plus_second',
      minSeconds: pair.minSeconds,
      maxSeconds,
      baseAmount: pair.baseAmount,
      stepAmount: pair.stepAmount,
    }
  }

  const firstAmount = q(minSeconds)
  const shortPerSecond = roundQuoteValue(firstAmount / minSeconds)
  if (secs.length === 1) {
    return { kind: 'per_second', minSeconds, maxSeconds, perSecond: shortPerSecond }
  }

  // Pure linear per-second check
  const linearTol = Math.max(2e-3, shortPerSecond * 1e-3)
  const isPureLinear = secs.every((s) => Math.abs(q(s) - shortPerSecond * s) <= linearTol)
  if (isPureLinear) {
    return { kind: 'per_second', minSeconds, maxSeconds, perSecond: shortPerSecond }
  }

  // Hybrid ramp: linear at shortPerSecond up to switchIdx-1, then cheaper steady step from switchIdx onward
  const switchIdx = secs.findIndex((s, i) => i >= 1 && q(s) < shortPerSecond * s - linearTol)
  if (switchIdx >= 1) {
    const shortPrefixLinear = secs.slice(0, switchIdx).every((s) => Math.abs(q(s) - shortPerSecond * s) <= linearTol)
    if (shortPrefixLinear) {
      const switchAtSeconds = secs[switchIdx]
      const switchAmount = q(switchAtSeconds)
      if (switchIdx < secs.length - 1) {
        const sNext = secs[switchIdx + 1]
        const longStepAmount = roundQuoteValue((q(sNext) - switchAmount) / (sNext - switchAtSeconds))
        const tailLinear =
          longStepAmount >= 0 &&
          longStepAmount < shortPerSecond - 1e-4 &&
          secs.slice(switchIdx).every(
            (s) => Math.abs(q(s) - (switchAmount + (s - switchAtSeconds) * longStepAmount)) <= Math.max(5e-3, shortPerSecond * 2e-3),
          )
        if (tailLinear) {
          return {
            kind: 'hybrid_ramp',
            minSeconds,
            maxSeconds,
            shortPerSecond,
            switchAtSeconds,
            switchAmount,
            longStepAmount,
          }
        }
      } else {
        const prevSec = secs[switchIdx - 1]
        const longStepAmount = roundQuoteValue((switchAmount - q(prevSec)) / (switchAtSeconds - prevSec))
        if (longStepAmount >= 0 && longStepAmount < shortPerSecond - 1e-4) {
          return {
            kind: 'hybrid_ramp',
            minSeconds,
            maxSeconds,
            shortPerSecond,
            switchAtSeconds,
            switchAmount,
            longStepAmount,
          }
        }
      }
    }
  }

  // Pure base + step curve even if billing_strategy wasn't flagged as base_plus_second
  const s1 = secs[1]
  const inferredStep = roundQuoteValue((q(s1) - firstAmount) / (s1 - minSeconds))
  if (
    inferredStep > 0 &&
    firstAmount / minSeconds > inferredStep + 1e-4 &&
    secs.every((s) => Math.abs(q(s) - (firstAmount + (s - minSeconds) * inferredStep)) <= Math.max(5e-3, inferredStep * 2e-2))
  ) {
    return {
      kind: 'base_plus_second',
      minSeconds,
      maxSeconds,
      baseAmount: firstAmount,
      stepAmount: inferredStep,
    }
  }

  return { kind: 'per_second', minSeconds, maxSeconds, perSecond: shortPerSecond }
}

/**
 * Picks up to 4 representative duration milestones with exact totals for quick-read
 * tiered pricing hints (always highlighting the hybrid_ramp break-even second when present).
 */
export function videoQuoteSampleMilestones(
  model: VideoModel | null,
  size: string,
  hasReferenceVideo = false,
  curveOverride?: VideoQuoteCurve | null,
): VideoQuoteMilestone[] {
  const curve = curveOverride === undefined ? analyzeVideoQuoteCurve(model, size, hasReferenceVideo) : curveOverride
  if (!model || !curve || curve.kind === 'per_request') return []
  const secs = pricedSecondsForSize(model, size, hasReferenceVideo)
  if (secs.length < 2) return []
  const min = secs[0]
  const max = secs[secs.length - 1]
  const mid = Math.round((min + max) / 2)
  const candidates: number[] = []
  if (curve.kind === 'hybrid_ramp') {
    candidates.push(min)
    const preSwitch = curve.switchAtSeconds - 1
    if (curve.switchAtSeconds - min >= 8) {
      candidates.push(Math.min(10, Math.round((min + preSwitch) / 2)))
    }
    candidates.push(curve.switchAtSeconds)
    if (max > curve.switchAtSeconds) candidates.push(max)
  } else if (max >= 40) {
    candidates.push(min, 15, 30, max)
  } else if (max >= 20) {
    candidates.push(min, Math.min(10, mid), mid, max)
  } else {
    candidates.push(min, mid, max)
  }
  const available = new Set(secs)
  const unique = [...new Set(candidates.filter((s) => available.has(s)))].sort((a, b) => a - b)
  const switchSec = curve.kind === 'hybrid_ramp' ? curve.switchAtSeconds : null
  return unique
    .map((s) => {
      const amount = videoQuoteAmount(model, size, s, hasReferenceVideo)
      if (amount === null) return null
      return { seconds: s, amount, ...(switchSec === s ? { isSwitch: true } : {}) }
    })
    .filter((item): item is VideoQuoteMilestone => item !== null)
}

export function videoQuoteId(model: VideoModel | null, hasReferenceVideo = false): string {
  if (!model) return ''
  if (hasReferenceVideo && isCCVideoModel(model)) {
    return model.reference_video_quote_id?.trim() || ''
  }
  return model.quote_id?.trim() || ''
}

function defaultCCQuoteSize(model: VideoModel): string {
  if (model.sizes?.includes('1280x720')) return '1280x720'
  return model.sizes?.[0] || '1280x720'
}

function resolveQuoteTable(
  model: VideoModel,
  size: string,
  hasReferenceVideo = false,
): Readonly<Record<string, number>> | undefined {
  if (hasReferenceVideo && isCCVideoModel(model)) {
    const refTable = model.reference_video_size_quotes
    if (!refTable) return undefined
    const effectiveSize = size || defaultCCQuoteSize(model)
    return refTable[effectiveSize]
  }
  if (isCCVideoModel(model)) {
    const effectiveSize = size || defaultCCQuoteSize(model)
    if (model.size_quotes !== undefined) return model.size_quotes[effectiveSize]
    return model.quotes
  }
  return size && model.size_quotes !== undefined ? model.size_quotes?.[size] : model.quotes
}

export function videoQuoteAmount(
  model: VideoModel | null,
  size: string,
  seconds: number,
  hasReferenceVideo = false,
): number | null {
  if (!model || !videoQuoteId(model, hasReferenceVideo) || !Number.isSafeInteger(seconds) || seconds <= 0 ||
    (model.currency !== 'CNY' && model.currency !== 'USD')) return null
  const quotes = resolveQuoteTable(model, size, hasReferenceVideo)
  const value = quotes?.[seconds]
  return typeof value === 'number' && Number.isFinite(value) && value > 0 ? value : null
}

export function videoQuoteUnitRate(
  model: VideoModel | null,
  size: string,
  preferredSeconds?: number,
  hasReferenceVideo = false,
): number | null {
  if (!model || !videoQuoteId(model, hasReferenceVideo) || (model.currency !== 'CNY' && model.currency !== 'USD')) return null
  if (videoDurationMode(model) === 'automatic' || isPerRequestVideoModel(model)) {
    const targetSec = preferredSeconds ?? model.default_seconds
    return videoQuoteAmount(model, size, targetSec, hasReferenceVideo)
      ?? videoQuoteAmount(model, size, model.default_seconds, hasReferenceVideo)
  }
  if (preferredSeconds !== undefined) {
    const selected = videoQuoteAmount(model, size, preferredSeconds, hasReferenceVideo)
    if (selected !== null) return selected / preferredSeconds
    if (isWanVideoModel(model) || isCCVideoModel(model)) return null
  }
  const base = videoQuoteAmount(model, size, model.default_seconds, hasReferenceVideo)
  if (base !== null) return base / model.default_seconds
  const table = resolveQuoteTable(model, size, hasReferenceVideo)
  if (!table) return null
  for (const [secKey, val] of Object.entries(table)) {
    const sec = Number(secKey)
    if (Number.isSafeInteger(sec) && sec > 0 && typeof val === 'number' && Number.isFinite(val) && val > 0) {
      return val / sec
    }
  }
  return null
}

export function videoQuoteComparison(
  model: VideoModel | null,
  size: string,
  seconds: number,
  mode: VideoMaterialMode,
  hasReferenceVideo = false,
) {
  if (!model || !size || isWanVideoModel(model)) return null
  const amount = videoQuoteAmount(model, size, seconds, hasReferenceVideo)
  const reference = model.official_prices?.[size]
  if (amount === null || !isOfficialMediaPrice(reference) || reference.unit === 'image') return null
  const modes = reference.comparison_material_modes
  if (modes !== undefined && (!Array.isArray(modes) || !modes.includes(mode))) return null
  if (reference.unit === 'second' && (videoDurationMode(model) === 'automatic' || isPerRequestVideoModel(model))) return null
  const unitAmount = reference.unit === 'video' ? amount : amount / seconds
  return { reference, unitAmount, discount: mediaDiscount(reference.amount, unitAmount) }
}
