import { isOfficialMediaPrice, mediaDiscount, type OfficialMediaPrice } from '@/utils/mediaPrice'
import { videoDurationMode, type VideoModel } from './api'

export type VideoMaterialMode = 'text' | 'first_frame' | 'first_last_frame' | 'references'
export type VideoOfficialPrice = OfficialMediaPrice & {
  readonly comparison_material_modes?: readonly VideoMaterialMode[]
}

export function videoQuoteAmount(model: VideoModel | null, size: string, seconds: number): number | null {
  if (!model?.quote_id?.trim() || !Number.isSafeInteger(seconds) || seconds <= 0 ||
    (model.currency !== 'CNY' && model.currency !== 'USD')) return null
  const quotes = size && model.size_quotes !== undefined ? model.size_quotes?.[size] : model.quotes
  const value = quotes?.[seconds]
  return typeof value === 'number' && Number.isFinite(value) && value > 0 ? value : null
}

export function videoQuoteComparison(model: VideoModel | null, size: string, seconds: number, mode: VideoMaterialMode) {
  if (!model || !size) return null
  const amount = videoQuoteAmount(model, size, seconds)
  const reference = model.official_prices?.[size]
  if (amount === null || !isOfficialMediaPrice(reference) || reference.unit === 'image') return null
  const modes = reference.comparison_material_modes
  if (modes !== undefined && (!Array.isArray(modes) || !modes.includes(mode))) return null
  if (reference.unit === 'second' && videoDurationMode(model) === 'automatic') return null
  const unitAmount = reference.unit === 'video' ? amount : amount / seconds
  return { reference, unitAmount, discount: mediaDiscount(reference.amount, unitAmount) }
}
