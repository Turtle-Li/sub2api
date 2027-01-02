import { apiClient } from '@/api/client'
import type { UserSupportedModelPricing } from '@/api/channels'
import type { PlazaOfficialPricing, PlazaTimePricing } from '@/api/modelPlaza'
import type { MediaPlazaExample, MediaPlazaOfficialPrice } from '@/api/modelPlazaMedia'

export type CatalogTabKey = 'chat' | 'image' | 'video' | 'digital_human' | 'tts' | 'bgm'

export interface PublicChatChannel {
  group_id: number
  group_name: string
  group_description?: string
  platform: string
  subscription_type: 'standard' | 'subscription' | string
  rate_multiplier: number
  display_currency: 'CNY' | 'USD' | string
  display_usd_rate: number
  peak_rate_enabled?: boolean
  peak_start?: string
  peak_end?: string
  peak_rate_multiplier?: number
  long_context_pricing_enabled: boolean
  long_context_basis?: 'whole_request' | 'marginal' | string
  effective_input_per_million?: number | null
  effective_output_per_million?: number | null
  pricing?: UserSupportedModelPricing | null
  time_pricing?: PlazaTimePricing | null
}

export interface PublicChatModel {
  id: string
  label: string
  vendor: string
  official_pricing?: PlazaOfficialPricing | null
  official_currency?: string
  best_input_per_million?: number | null
  best_output_per_million?: number | null
  best_currency?: string
  min_rate_multiplier: number
  has_payg: boolean
  has_subscription: boolean
  channels: PublicChatChannel[]
}

export interface PublicImagePriceTier {
  label: string
  min: number
  max: number
}

export interface PublicImageModel {
  id: string
  label: string
  vendor: string
  recommended?: boolean
  tags?: string[]
  best_for?: string
  currency: string
  tiers: PublicImagePriceTier[]
  min_price?: number | null
  example?: MediaPlazaExample | null
  sizes?: string[]
  aspect_ratios?: string[]
  max_reference_images?: number
  official?: MediaPlazaOfficialPrice[]
}

export type PublicVideoPricingMode = 'per_second' | 'base_plus_second' | 'per_video'

export interface PublicVideoPriceTier {
  label: string
  price_per_second?: number
  base_seconds?: number
  base_price?: number
  step_price?: number
  price_per_video?: number
}

export interface PublicVideoModel {
  id: string
  label: string
  vendor: string
  category?: string
  recommended?: boolean
  tags?: string[]
  best_for?: string
  pricing_mode: PublicVideoPricingMode | string
  currency: string
  tiers: PublicVideoPriceTier[]
  example?: MediaPlazaExample | null
  min_seconds?: number
  max_seconds?: number
  default_seconds?: number
  resolutions?: string[]
  supports_audio?: boolean
  supports_frames?: boolean
  supports_seed?: boolean
  supports_plate_video?: boolean
  supports_portrait_image?: boolean
  long_clip_threshold_seconds?: number
  long_clip_surcharge_multiplier?: number
  max_reference_images?: number
  max_reference_audios?: number
  max_reference_videos?: number
  official?: MediaPlazaOfficialPrice[]
}

export interface PublicTTSModel {
  id: string
  label: string
  vendor: string
  recommended?: boolean
  tags?: string[]
  best_for?: string
  currency: string
  price_per_10k_chars: number
  price_per_million_chars: number
  char_counting_rule?: string
  example?: MediaPlazaExample | null
  official?: MediaPlazaOfficialPrice[]
}

export interface PublicCatalogVoiceClone {
  enabled: boolean
  price_per_voice: number
  currency: string
  max_voices_per_user?: number
  supported_models?: string[]
}

export interface PublicBGMModel {
  id: string
  label: string
  vendor: string
  recommended?: boolean
  tags?: string[]
  best_for?: string
  currency: string
  price_per_track: number
  spare_pool_price?: number | null
  spare_pool_discount_ratio?: number
}

export interface PublicModelCatalog {
  revision: string
  description?: string
  currency: string
  usd_to_cny_rate: number
  chat: { models: PublicChatModel[] }
  image: { models: PublicImageModel[] }
  video: { models: PublicVideoModel[] }
  tts: {
    models: PublicTTSModel[]
    voice_clone?: PublicCatalogVoiceClone | null
  }
  bgm: {
    models: PublicBGMModel[]
    preset_count: number
  }
}

const CATALOG_CACHE_TTL_MS = 60_000
let cachedCatalog: PublicModelCatalog | null = null
let cachedAt = 0
let inflightCatalog: Promise<PublicModelCatalog> | null = null

export function clearPublicModelCatalogCache(): void {
  cachedCatalog = null
  cachedAt = 0
  inflightCatalog = null
}

function createCatalogAbortError(): Error {
  const err = new Error('Request aborted')
  err.name = 'AbortError'
  ;(err as Error & { code?: string }).code = 'ERR_CANCELED'
  return err
}

function waitWithSignal<T>(promise: Promise<T>, signal?: AbortSignal): Promise<T> {
  if (!signal) return promise
  if (signal.aborted) return Promise.reject(createCatalogAbortError())
  return new Promise<T>((resolve, reject) => {
    const onAbort = () => reject(createCatalogAbortError())
    signal.addEventListener('abort', onAbort, { once: true })
    promise.then(
      (value) => {
        signal.removeEventListener('abort', onAbort)
        resolve(value)
      },
      (err) => {
        signal.removeEventListener('abort', onAbort)
        reject(err)
      },
    )
  })
}

export async function getPublicModelCatalog(options?: {
  signal?: AbortSignal
  force?: boolean
  silent?: boolean
}): Promise<PublicModelCatalog> {
  const skipCache = Boolean(options?.force) || import.meta.env.MODE === 'test'
  const requestConfig = options?.silent ? { skipAuthReplay: true } : {}

  if (!skipCache && cachedCatalog && Date.now() - cachedAt < CATALOG_CACHE_TTL_MS) {
    return waitWithSignal(Promise.resolve(cachedCatalog), options?.signal)
  }
  if (!skipCache && inflightCatalog) {
    return waitWithSignal(inflightCatalog, options?.signal)
  }

  if (skipCache) {
    const { data } = await apiClient.get<PublicModelCatalog>('/catalog', {
      signal: options?.signal,
      ...requestConfig,
    })
    return data
  }

  // Shared in-flight request is intentionally decoupled from any single caller's AbortSignal
  // so unmounting one widget never aborts another subscriber's catalog hydration.
  const req = apiClient
    .get<PublicModelCatalog>('/catalog', requestConfig)
    .then(({ data }) => {
      cachedCatalog = data
      cachedAt = Date.now()
      return data
    })
    .finally(() => {
      if (inflightCatalog === req) {
        inflightCatalog = null
      }
    })
  inflightCatalog = req
  return waitWithSignal(req, options?.signal)
}
