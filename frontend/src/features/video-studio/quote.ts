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
