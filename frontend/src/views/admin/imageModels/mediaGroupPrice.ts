import type { ChannelModelPricing, PricingInterval } from '@/api/admin/channels'
import type {
  MediaStudioCCRoutingStatus,
  MediaStudioModelKind,
  MediaStudioVideoPriceStorage,
  VideoPriceMetadata,
} from '@/api/admin/mediaStudio'
import { isCCVideoId } from '@/features/video-studio/legacyCC'
import type { AdminGroup, UpdateGroupRequest } from '@/types'

export type MuseVideoBillingMode = 'per_second' | 'per_request'

export function isMuseVideoModelId(id: string): boolean {
  return id.trim().toLowerCase() === 'muse-video'
}

export interface MediaPriceTarget extends VideoPriceMetadata {
  readonly kind: MediaStudioModelKind
  readonly id: string
  readonly groupId: number
  readonly storage: MediaStudioVideoPriceStorage
  readonly tiers: readonly string[]
  readonly upstreamRouting?: MediaStudioCCRoutingStatus
}

export function isCCVideoTarget(target: MediaPriceTarget): boolean {
  if (target.kind !== 'video' || target.storage !== 'model_pricing' || isMuseVideoModelId(target.id)) return false
  const provider = target.provider || target.upstreamRouting?.provider
  if (provider) return provider === 'cc'
  if (target.upstreamRouting || target.currency === 'CNY') return true
  const mode = target.pricing_mode || target.billing_strategy
  const tiers = target.price_tiers ?? target.tiers
  if (mode === 'base_plus_second' || tiers.some(t => /:(base|step)$/.test(t))) return true
  if (!target.currency && mode === 'per_second' && target.price_tiers?.some(t => /^\d+p$/.test(t))) return true
  return !target.currency && isCCVideoId(normalizeModel(target.id))
}

export function priceTargetTiers(target: MediaPriceTarget): readonly string[] {
  if (!isCCVideoTarget(target)) return target.tiers
  const route = target.upstreamRouting
  const mode = target.pricing_mode || target.billing_strategy || route?.pricing_mode || route?.pricing_model || route?.billing_strategy
  const raw = target.price_tiers?.length ? target.price_tiers : target.tiers.length ? target.tiers : route?.price_tiers ?? Object.keys(route?.tiers ?? {})
  const tiers = raw.map(t => t.trim()).filter(Boolean)
  if (mode !== 'base_plus_second' && mode !== 'per_second') return [...new Set(tiers)]
  const resolutions = [...new Set(tiers.map(t => t.replace(/:(base|step)$/, '')))]
  return mode === 'base_plus_second' ? resolutions.flatMap(r => [`${r}:base`, `${r}:step`]) : resolutions
}

type PriceGroup = Pick<AdminGroup, 'id' | 'platform' | 'updated_at' | 'model_pricing' | 'video_model_prices'>

export interface MediaGroupPriceUpdateOptions {
  readonly billingMode?: MuseVideoBillingMode
}

export type MediaGroupPrice =
  | { readonly editable: false; readonly reason: string }
  | {
    readonly editable: true
    readonly currency: 'CNY' | 'USD'
    readonly managedBy?: 'manual' | 'dispatch'
    readonly billingMode?: MuseVideoBillingMode
    readonly values: Readonly<Record<string, number | null>>
    readonly buildUpdate: (
      edits: Readonly<Record<string, number>>,
      options?: MediaGroupPriceUpdateOptions,
    ) => UpdateGroupRequest | null
  }

const normalizeModel = (id: string) => id.trim().toLowerCase()
const isPrice = (value: number) => Number.isFinite(value) && value > 0
const hasOwn = (object: object, key: string) => Object.prototype.hasOwnProperty.call(object, key)

function blankCard(group: PriceGroup, target: MediaPriceTarget, currency: 'CNY' | 'USD'): ChannelModelPricing {
  return {
    platform: group.platform, models: [target.id], billing_mode: target.kind, currency,
    input_price: null, output_price: null, cache_write_price: null, cache_read_price: null,
    image_input_price: null, image_output_price: null, per_request_price: null,
    intervals: [], time_pricing: null,
  }
}

function priceInterval(tier: string, amount: number, sortOrder: number): PricingInterval {
  return {
    min_tokens: 0, max_tokens: null, tier_label: tier, sort_order: sortOrder, per_request_price: amount,
    input_price: null, output_price: null, cache_write_price: null, cache_read_price: null,
    input_multiplier: null, output_multiplier: null, cache_write_multiplier: null, cache_read_multiplier: null,
  }
}

function ccEffectiveTiers(
  baseTiers: readonly string[],
  card: ChannelModelPricing,
): readonly string[] {
  const intervals = card.intervals ?? []
  const resolutions: string[] = []
  const pushRes = (res: string) => {
    if (res && !resolutions.includes(res)) resolutions.push(res)
  }
  for (const t of baseTiers) pushRes(t.replace(/:(base|step)$/, ''))
  const validTierKey = (label: string) => {
    const parts = label.split(':')
    if (parts.length === 1) return Boolean(parts[0])
    return parts.length === 2 && (parts[1] === 'base' || parts[1] === 'step')
  }
  const existingKeys = new Set(
    intervals
      .filter(i => validTierKey(i.tier_label) && i.per_request_price != null && isPrice(i.per_request_price))
      .map(i => i.tier_label),
  )
  const legacyPerSecRes = new Set(
    intervals
      .filter(i => (i.tier_label.endsWith(':nv:second') || i.tier_label.endsWith(':all:second')) && i.per_request_price != null && isPrice(i.per_request_price))
      .map(i => i.tier_label.split(':')[0]),
  )
  const singleResLegacyScalar = resolutions.length === 1 && intervals.length === 0 && card.per_request_price != null && isPrice(card.per_request_price)
  const out: string[] = []
  for (const res of resolutions) {
    const baseHasRamp = baseTiers.includes(`${res}:base`) || baseTiers.includes(`${res}:step`)
    const cardHasPerSec = existingKeys.has(res) || legacyPerSecRes.has(res) || singleResLegacyScalar
    const cardHasRamp = existingKeys.has(`${res}:base`) || existingKeys.has(`${res}:step`)
    if (cardHasPerSec && cardHasRamp) {
      // Existing hybrid ramp card: expose all three keys.
      out.push(res, `${res}:base`, `${res}:step`)
    } else if (cardHasRamp) {
      // Existing per-request ramp card (including single-tier degradation on per_second models).
      out.push(`${res}:base`, `${res}:step`)
    } else if (cardHasPerSec) {
      // Existing per-second card (including single-tier legacy scalar or :nv/:all:second on base_plus_second models).
      out.push(res)
    } else if (baseHasRamp) {
      out.push(`${res}:base`, `${res}:step`)
    } else {
      out.push(res)
    }
  }
  return out
}

/** Read and update only the bound group's precise billing fields. Never use fallback rates as authored amounts. */
export function readMediaGroupPrice(group: PriceGroup, input: MediaPriceTarget): MediaGroupPrice {
  const baseTiers = priceTargetTiers(input)
  const isCCVideoEarly = isCCVideoTarget(input)
  const cardsEarly = group.model_pricing ?? []
  const idEarly = normalizeModel(input.id)
  const origEarly = isCCVideoEarly
    ? cardsEarly.find(card => card.models.some(name => normalizeModel(name) === idEarly))
    : undefined
  const resolvedTiers = isCCVideoEarly && origEarly
    ? ccEffectiveTiers(baseTiers, origEarly)
    : baseTiers
  const target = { ...input, tiers: resolvedTiers }
  if (target.groupId <= 0 || group.id !== target.groupId || !group.updated_at || !target.tiers.length) {
    return { editable: false, reason: '未取得固定分组或可编辑档位，无法保存本站价。' }
  }
  const expected_updated_at = group.updated_at
  const readValues = (read: (tier: string) => number | null): Record<string, number | null> =>
    Object.fromEntries(target.tiers.map(tier => [tier, read(tier)]))
  function changed(values: Record<string, number | null>, edits: Readonly<Record<string, number>>) {
    const entries = Object.entries(edits)
    if (entries.some(([tier, amount]) => !hasOwn(values, tier) || !isPrice(amount))) return []
    return entries.filter(([tier, amount]) => values[tier] !== amount)
  }

  if (target.storage === 'video_model_prices') {
    const allPrices = group.video_model_prices ?? {}
    const tierPrices = hasOwn(allPrices, target.id) ? allPrices[target.id] : undefined
    const values = readValues(tier => tierPrices?.[tier] ?? null)
    return {
      editable: true, currency: 'CNY', values,
      buildUpdate(edits) {
        const entries = changed(values, edits)
        if (!entries.length) return null
        return { expected_updated_at, video_model_prices: { ...allPrices, [target.id]: { ...tierPrices, ...Object.fromEntries(entries) } } }
      },
    }
  }

  const cards = group.model_pricing ?? []
  const id = normalizeModel(target.id)
  const isCCVideo = isCCVideoTarget(target)
  const isMuseVideo = target.kind === 'video' && isMuseVideoModelId(target.id)
  const matches = cards.filter(card => card.models.some(name => normalizeModel(name) === id))
  const original = matches[0]
  const serverBillingMode: MuseVideoBillingMode | undefined = isMuseVideo
    ? (original?.billing_mode === 'per_request' ? 'per_request' : 'per_second')
    : undefined
  const currency = original
    ? (original.currency || 'USD')
    : (target.kind === 'image' || isCCVideo ? 'CNY' : target.currency || 'USD')
  const compatible = !original || (target.kind === 'image'
    ? currency === 'CNY' && (original.billing_mode === 'image' || original.billing_mode === 'per_request')
    : isCCVideo
      ? original.billing_mode === 'video' && currency === 'CNY'
      : isMuseVideo
        ? (original.billing_mode === 'video' || original.billing_mode === 'per_request') && (currency === 'CNY' || currency === 'USD')
        : original.billing_mode === 'video' && (currency === 'CNY' || currency === 'USD'))
  const wildcard = cards.some(card => card.models.some(name => {
    const pattern = normalizeModel(name)
    return pattern.endsWith('*') && id.startsWith(pattern.slice(0, -1))
  }))
  const tierMatches = (entry: PricingInterval, tier: string) => target.kind === 'image'
    ? entry.tier_label.toUpperCase() === tier
    : entry.tier_label === tier
  const intervals = original?.intervals ?? []
  if (!compatible || matches.length > 1 || wildcard || (currency !== 'CNY' && currency !== 'USD') ||
    target.tiers.some(tier => intervals.filter(interval => tierMatches(interval, tier)).length > 1)) {
    return { editable: false, reason: '现有价卡口径、通配符或分档不能安全拆分，请在原分组核对。' }
  }

  const readCCLegacyPerSecond = (tier: string): number | null => {
    if (tier.includes(':')) return null
    for (const suffix of [':nv:second', ':all:second']) {
      const legacy = intervals.find(interval => interval.tier_label === `${tier}${suffix}`)
      if (legacy?.per_request_price !== undefined && legacy.per_request_price !== null && isPrice(legacy.per_request_price)) {
        return legacy.per_request_price
      }
    }
    if (target.tiers.length === 1 && intervals.length === 0 && original?.per_request_price != null && isPrice(original.per_request_price)) {
      return original.per_request_price
    }
    return null
  }

  const values = readValues(tier => {
    const exact = intervals.find(interval => tierMatches(interval, tier))?.per_request_price
    if (exact !== undefined && exact !== null) return exact
    if (isCCVideo) return readCCLegacyPerSecond(tier)
    return original?.per_request_price ?? null
  })
  return {
    editable: true, currency, billingMode: serverBillingMode, values,
    managedBy: original?.managed_by ?? target.managed_by ?? target.upstreamRouting?.managed_by,
    buildUpdate(edits, options) {
      const entries = changed(values, edits)
      const targetMuseMode = isMuseVideo ? (options?.billingMode ?? serverBillingMode ?? 'per_second') : undefined
      const modeChanged = Boolean(isMuseVideo && targetMuseMode && targetMuseMode !== serverBillingMode)
      if (!entries.length && !modeChanged) return null
      const card = { ...(original ?? blankCard(group, target, currency)), models: [target.id], intervals: [...intervals] }
      if (isMuseVideo && targetMuseMode) {
        const primaryTier = target.tiers[0]
        const editedAmount = primaryTier ? edits[primaryTier] : undefined
        const resolvedAmount = editedAmount !== undefined ? editedAmount : (primaryTier ? values[primaryTier] : null)
        if (resolvedAmount === null || resolvedAmount === undefined || !isPrice(resolvedAmount)) return null
        if (targetMuseMode === 'per_request') {
          card.billing_mode = 'per_request'
          card.currency = 'CNY'
          card.per_request_price = resolvedAmount
          card.intervals = []
        } else {
          card.billing_mode = 'video'
          card.currency = original?.billing_mode === 'video' ? currency : 'USD'
          if (modeChanged || !card.intervals.length) {
            card.per_request_price = resolvedAmount
            card.intervals = []
          } else {
            for (const [tier, amount] of entries) {
              const index = card.intervals.findIndex(interval => tierMatches(interval, tier))
              if (index >= 0) card.intervals[index] = { ...card.intervals[index], per_request_price: amount }
              else card.intervals.push(priceInterval(tier, amount, card.intervals.length))
            }
          }
        }
      } else {
        if (isCCVideo) {
          // Normalize edited resolution tiers and retire obsolete mixed/legacy
          // entries for those resolutions while preserving paired ":base"/":step".
          const targetTierSet = new Set(target.tiers)
          const editedResolutions = new Set(entries.map(([tier]) => tier.split(':')[0]))
          card.intervals = card.intervals.filter(interval => {
            const res = interval.tier_label.split(':')[0]
            if (!editedResolutions.has(res)) return true
            return targetTierSet.has(interval.tier_label)
          })
          card.per_request_price = null
        }
        for (const [tier, amount] of entries) {
          const index = card.intervals.findIndex(interval => tierMatches(interval, tier))
          if (index >= 0) card.intervals[index] = { ...card.intervals[index], per_request_price: amount }
          else if (!isCCVideo && target.kind === 'video' && target.tiers.length === 1 && !intervals.length) card.per_request_price = amount
          else card.intervals.push(priceInterval(tier, amount, card.intervals.length))
        }
      }
      if (!original) return { expected_updated_at, model_pricing: [...cards, card] }
      const otherModels = original.models.filter(name => normalizeModel(name) !== id)
      if (otherModels.length) delete card.id
      return {
        expected_updated_at,
        model_pricing: cards.flatMap(item => item !== original ? [item] : otherModels.length
          ? [{ ...original, models: otherModels }, card]
          : [card]),
      }
    },
  }
}
