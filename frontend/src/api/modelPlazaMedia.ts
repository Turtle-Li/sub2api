import { apiClient } from './client'

export type MediaPlazaKind = 'image' | 'video' | 'digital_human' | 'tts'

export type MediaPlazaAvailability = 'available' | 'temporarily_unavailable' | 'delisted'

export type MediaPlazaPricingMode =
  | 'per_image'
  | 'per_second'
  | 'base_plus_second'
  | 'per_video'
  | 'per_million_chars'

export interface MediaPlazaRate {
  group: number
  user: number | null
  media_independent: number | null
  effective: number
}

export interface MediaPlazaPricingTier {
  label: string
  min?: number
  max?: number
  price_per_second?: number
  base_seconds?: number
  base_price?: number
  step_price?: number
  price_per_video?: number
}

export interface MediaPlazaPerImagePricing {
  mode: 'per_image'
  currency: string
  tiers: Array<{ label: string; min: number; max: number }>
}

export interface MediaPlazaPerSecondPricing {
  long_clip_threshold_seconds?: number
  long_clip_surcharge_multiplier?: number
  mode: 'per_second'
  currency: string
  tiers: Array<{
    label: string
    price_per_second?: number
    base_seconds?: number
    base_price?: number
    step_price?: number
  }>
}

export interface MediaPlazaBasePlusSecondPricing {
  mode: 'base_plus_second'
  currency: string
  tiers: Array<{
    label: string
    price_per_second?: number
    base_seconds?: number
    base_price?: number
    step_price?: number
  }>
}

export interface MediaPlazaPerVideoPricing {
  mode: 'per_video'
  currency: string
  tiers: Array<{ label: string; price_per_video: number }>
}

export interface MediaPlazaPerMillionCharsPricing {
  mode: 'per_million_chars'
  currency: string
  price_per_million_chars: number
  display_per_10k_chars: number
}

export type MediaPlazaPricing =
  | MediaPlazaPerImagePricing
  | MediaPlazaPerSecondPricing
  | MediaPlazaBasePlusSecondPricing
  | MediaPlazaPerVideoPricing
  | MediaPlazaPerMillionCharsPricing

export interface MediaPlazaExample {
  resolution?: string
  seconds?: number
  size?: string
  count?: number
  chars?: number
  amount: number
  amount_max?: number
  currency: string
}

export interface MediaPlazaLimits {
  min_seconds?: number
  max_seconds?: number
  default_seconds?: number
  resolutions?: string[]
  image_sizes?: string[]
  sizes?: string[]
  crop_modes?: string[]
  supports_plate_video?: boolean
  supports_portrait_image?: boolean
  max_reference_images?: number
  max_reference_audios?: number
  max_reference_videos?: number
  char_counting_rule?: string
}

export interface MediaPlazaOfficialPrice {
  tier: string
  amount: number
  currency: string
  unit: string
  source_name: string
  source_url: string
  verified_on: string
}

export interface MediaPlazaModel {
  id: string
  label: string
  provider: string
  recommended?: boolean
  tags?: string[]
  best_for?: string
  availability?: MediaPlazaAvailability
  replacement_model?: string
  delisted_at?: string
  plaza_notice_until?: string
  pricing?: MediaPlazaPricing
  example?: MediaPlazaExample
  limits?: MediaPlazaLimits
  official?: MediaPlazaOfficialPrice[]
}

export interface MediaPlazaGroup {
  id: number
  name: string
  description: string
  kind: MediaPlazaKind
  is_exclusive: boolean
  via_bundle_only: boolean
  rate: MediaPlazaRate
  models: MediaPlazaModel[]
}

export interface MediaPlazaBundleSlot {
  capability: string
  endpoint: string
  match: string
  pattern?: string
  leaf_group_id: number
  leaf_group_name?: string
  leaf_kind: 'chat' | 'image' | 'video' | 'digital_human' | 'tts' | 'stt'
  model_count: number
  model_preview: string[]
}

export interface MediaPlazaBundle {
  id: number
  name: string
  description: string
  tier: string
  is_exclusive: boolean
  revision: number
  billing: 'leaf'
  slots: MediaPlazaBundleSlot[]
}

export interface MediaPlazaCatalog {
  revision: string
  groups: MediaPlazaGroup[]
  bundles: MediaPlazaBundle[]
}

export async function getModelPlazaMedia(): Promise<MediaPlazaCatalog> {
  const { data } = await apiClient.get<MediaPlazaCatalog>('/model-plaza/media')
  return data
}
