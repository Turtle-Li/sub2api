import { publicDigitalHumanModel } from './digitalHumanPolicy'
import { isDigitalHumanVideoId, type VideoDurationMode, type VideoModel, type VideoReferenceKind } from './api'
import { isCCVideoId } from './legacyCC'

// Display-only catalogue metadata partitioned by authenticated user in sessionStorage.
// Keep runtime imports free of API and auth dependencies.
// Never stores or restores quote_id, quotes, size_quotes, official_prices, authorization flags, API keys, prompts, or media.
const prefix = 'video-studio:directory:v1:'
const maxAge = 10 * 60 * 1000
const maxBytes = 64 * 1024
const maxModels = 32

const validProviders = new Set<VideoModel['provider']>(['muse', 'h3', 'kling', 'wan', 'cc', 'digital_human', 'goodput'])
const validDurationModes = new Set<VideoDurationMode>(['automatic', 'selectable'])
const validReferenceKinds = new Set<VideoReferenceKind>(['image', 'video', 'audio', 'file'])

interface CachedVideoModelDisplay extends Pick<VideoModel,
  'family' | 'tags' | 'best_for' | 'resolutions' | 'ratios' | 'price_tiers' | 'supports_media' | 'frame_ref_exclusive' | 'registry_revision_id'> {
  readonly id: string
  readonly label: string
  readonly provider: VideoModel['provider']
  readonly duration_mode?: VideoDurationMode
  readonly min_seconds: number
  readonly max_seconds: number
  readonly default_seconds: number
  readonly sizes: string[]
  readonly supports_frames: boolean
  readonly supports_combined_frames_and_references?: boolean
  readonly supports_seed: boolean
  readonly supports_audio?: boolean
  readonly supports_watermark?: boolean
  readonly supports_prompt_extend?: boolean
  readonly crop_modes?: string[]
  readonly default_crop_mode?: string
  readonly supports_plate_video?: boolean
  readonly supports_portrait_image?: boolean
  readonly long_clip_threshold_seconds?: number
  readonly long_clip_surcharge_multiplier?: number
  readonly recommended?: boolean
  readonly max_references: number
  readonly max_reference_images?: number
  readonly max_reference_audios?: number
  readonly max_reference_videos?: number
  readonly max_prompt_chars?: number
  readonly reference_kinds?: VideoReferenceKind[]
  readonly billing_strategy?: string
  readonly muse_options?: NonNullable<VideoModel['muse_options']>
}

const isH3VideoId = (id: string): boolean => id === 'minimax/h3' || id === 'minimax/h3-fast'
const isWanVideoId = (id: string): boolean =>
  id === 'wan/wan3.0-video' ||
  id === 'wan/wan3.0-video-prime' ||
  id === 'wan/wan2.7-t2v' ||
  id === 'wan/wan2.7-i2v' ||
  id === 'wan/wan2.7-r2v'

export function isSupportedVideoStudioModel(
  model: Pick<VideoModel, 'id' | 'provider'> & Partial<Pick<VideoModel, 'sizes' | 'min_seconds' | 'max_seconds'>>,
): boolean {
  if (!model || typeof model.id !== 'string' || !model.id.trim()) return false
  if (model.provider === 'cc') {
    const { sizes, min_seconds: min, max_seconds: max } = model
    if (sizes == null && min == null && max == null) return isCCVideoId(model.id)
    return Array.isArray(sizes) && sizes.length > 0 && sizes.every(s => typeof s === 'string' && s.trim()) &&
      isBoundedInt(min, 1, 600) && isBoundedInt(max, min, 600)
  }
  return (
    (model.provider === 'muse' && model.id === 'muse-video') ||
    (model.provider === 'h3' && model.id === 'minimax/h3') ||
    (model.provider === 'goodput' && isH3VideoId(model.id)) ||
    (model.provider === 'kling' && model.id === 'kling-video-v3') ||
    (model.provider === 'wan' && isWanVideoId(model.id)) ||
    (model.provider === 'digital_human' && isDigitalHumanVideoId(model.id))
  )
}

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value)

const isBoundedInt = (value: unknown, min: number, max: number): value is number =>
  typeof value === 'number' && Number.isSafeInteger(value) && value >= min && value <= max

const isOversized = (raw: string): boolean =>
  raw.length > maxBytes || new TextEncoder().encode(raw).byteLength > maxBytes

function storageKey(userId: number | undefined): string | undefined {
  return userId !== undefined && Number.isSafeInteger(userId) && userId > 0
    ? `${prefix}${userId}`
    : undefined
}

function validMuseOptions(value: unknown): value is NonNullable<VideoModel['muse_options']> {
  return (
    isRecord(value) &&
    isBoundedInt(value.resolution_max_bytes, 1, 1024) &&
    isBoundedInt(value.extra_max_bytes, 1, 32768) &&
    isBoundedInt(value.timeout_max, 1, 3600) &&
    isBoundedInt(value.native_size_max_bytes, 1, 1024)
  )
}

function validCachedModel(value: unknown): value is CachedVideoModelDisplay {
  if (!isRecord(value)) return false
  if (typeof value.id !== 'string' || !value.id || value.id.length > 128) return false
  if (typeof value.label !== 'string' || value.label.length > 128) return false
  if (typeof value.provider !== 'string' || !validProviders.has(value.provider as VideoModel['provider'])) return false
  for (const field of [value.family, value.best_for, value.registry_revision_id]) {
    if (field !== undefined && (typeof field !== 'string' || field.length > 1024)) return false
  }
  for (const list of [value.tags, value.resolutions, value.ratios, value.price_tiers]) {
    if (list !== undefined && (!Array.isArray(list) || list.length > 64 || !list.every(s => typeof s === 'string' && s.length <= 128))) return false
  }
  if (value.frame_ref_exclusive !== undefined && typeof value.frame_ref_exclusive !== 'boolean') return false
  if (value.supports_media !== undefined && typeof value.supports_media !== 'boolean') return false
  if (value.duration_mode !== undefined && (typeof value.duration_mode !== 'string' || !validDurationModes.has(value.duration_mode as VideoDurationMode))) return false
  if (!isBoundedInt(value.min_seconds, 0, 600) || !isBoundedInt(value.max_seconds, 0, 600) || !isBoundedInt(value.default_seconds, 0, 600)) return false
  if (value.max_seconds < value.min_seconds) return false
  if (!Array.isArray(value.sizes) || value.sizes.length > 64 || !value.sizes.every(s => typeof s === 'string' && s.length > 0 && s.length <= 64)) return false
  if (!isSupportedVideoStudioModel({ id: value.id, provider: value.provider as VideoModel['provider'], sizes: value.sizes, min_seconds: value.min_seconds, max_seconds: value.max_seconds })) return false
  if (typeof value.supports_frames !== 'boolean' || typeof value.supports_seed !== 'boolean') return false
  if (value.supports_combined_frames_and_references !== undefined && typeof value.supports_combined_frames_and_references !== 'boolean') return false
  if (value.supports_audio !== undefined && typeof value.supports_audio !== 'boolean') return false
  if (value.supports_watermark !== undefined && typeof value.supports_watermark !== 'boolean') return false
  if (value.supports_prompt_extend !== undefined && typeof value.supports_prompt_extend !== 'boolean') return false
  if (value.crop_modes !== undefined && (!Array.isArray(value.crop_modes) || value.crop_modes.length > 8 || !value.crop_modes.every(s => typeof s === 'string' && s.length <= 32))) return false
  if (value.default_crop_mode !== undefined && (typeof value.default_crop_mode !== 'string' || value.default_crop_mode.length > 32)) return false
  if (value.supports_plate_video !== undefined && typeof value.supports_plate_video !== 'boolean') return false
  if (value.supports_portrait_image !== undefined && typeof value.supports_portrait_image !== 'boolean') return false
  if (value.long_clip_threshold_seconds !== undefined && !isBoundedInt(value.long_clip_threshold_seconds, 1, 600)) return false
  const multiplier = value.long_clip_surcharge_multiplier
  if (multiplier !== undefined && (typeof multiplier !== 'number' || !Number.isFinite(multiplier) || multiplier < 1)) return false
  if (value.recommended !== undefined && typeof value.recommended !== 'boolean') return false
  if (!isBoundedInt(value.max_references, 0, 64)) return false
  if (value.max_reference_images !== undefined && !isBoundedInt(value.max_reference_images, 0, 64)) return false
  if (value.max_reference_audios !== undefined && !isBoundedInt(value.max_reference_audios, 0, 64)) return false
  if (value.max_reference_videos !== undefined && !isBoundedInt(value.max_reference_videos, 0, 64)) return false
  if (value.max_prompt_chars !== undefined && !isBoundedInt(value.max_prompt_chars, 0, 100000)) return false
  if (
    value.reference_kinds !== undefined &&
    (!Array.isArray(value.reference_kinds) ||
      value.reference_kinds.length > 8 ||
      !value.reference_kinds.every(k => typeof k === 'string' && validReferenceKinds.has(k as VideoReferenceKind)))
  ) {
    return false
  }
  if (value.billing_strategy !== undefined && (typeof value.billing_strategy !== 'string' || value.billing_strategy.length > 64)) return false
  if (value.muse_options !== undefined && !validMuseOptions(value.muse_options)) return false
  return true
}

function projectDisplayModel(model: CachedVideoModelDisplay): CachedVideoModelDisplay {
  const { id, label } = model.provider === 'digital_human' ? publicDigitalHumanModel(model) : model
  const projected: CachedVideoModelDisplay = {
    id,
    label,
    provider: model.provider,
    family: model.family,
    tags: model.tags ?? undefined,
    best_for: model.best_for,
    resolutions: model.resolutions ?? undefined,
    ratios: model.ratios ?? undefined,
    price_tiers: model.price_tiers ?? undefined,
    supports_media: model.supports_media,
    frame_ref_exclusive: model.frame_ref_exclusive,
    registry_revision_id: model.registry_revision_id,
    ...(model.duration_mode ? { duration_mode: model.duration_mode } : {}),
    min_seconds: model.min_seconds,
    max_seconds: model.max_seconds,
    default_seconds: model.default_seconds,
    sizes: model.sizes.slice(0, 64),
    supports_frames: model.supports_frames,
    ...(model.supports_combined_frames_and_references !== undefined
      ? { supports_combined_frames_and_references: model.supports_combined_frames_and_references }
      : {}),
    supports_seed: model.supports_seed,
    ...(model.supports_audio !== undefined ? { supports_audio: model.supports_audio } : {}),
    ...(model.supports_watermark !== undefined ? { supports_watermark: model.supports_watermark } : {}),
    ...(model.supports_prompt_extend !== undefined ? { supports_prompt_extend: model.supports_prompt_extend } : {}),
    ...(model.crop_modes ? { crop_modes: [...model.crop_modes] } : {}),
    ...(model.default_crop_mode ? { default_crop_mode: model.default_crop_mode } : {}),
    ...(model.supports_plate_video !== undefined ? { supports_plate_video: model.supports_plate_video } : {}),
    ...(model.supports_portrait_image !== undefined ? { supports_portrait_image: model.supports_portrait_image } : {}),
    ...(model.long_clip_threshold_seconds !== undefined ? { long_clip_threshold_seconds: model.long_clip_threshold_seconds } : {}),
    ...(model.long_clip_surcharge_multiplier !== undefined ? { long_clip_surcharge_multiplier: model.long_clip_surcharge_multiplier } : {}),
    ...(model.recommended !== undefined ? { recommended: model.recommended } : {}),
    max_references: model.max_references,
    ...(model.max_reference_images !== undefined ? { max_reference_images: model.max_reference_images } : {}),
    ...(model.max_reference_audios !== undefined ? { max_reference_audios: model.max_reference_audios } : {}),
    ...(model.max_reference_videos !== undefined ? { max_reference_videos: model.max_reference_videos } : {}),
    ...(model.max_prompt_chars !== undefined ? { max_prompt_chars: model.max_prompt_chars } : {}),
    ...(model.reference_kinds ? { reference_kinds: [...model.reference_kinds] } : {}),
    ...(model.billing_strategy ? { billing_strategy: model.billing_strategy } : {}),
    ...(model.muse_options
      ? {
          muse_options: {
            resolution_max_bytes: model.muse_options.resolution_max_bytes,
            extra_max_bytes: model.muse_options.extra_max_bytes,
            timeout_max: model.muse_options.timeout_max,
            native_size_max_bytes: model.muse_options.native_size_max_bytes,
          },
        }
      : {}),
  }
  return projected
}

function toDisplayVideoModel(item: CachedVideoModelDisplay): VideoModel {
  return {
    ...projectDisplayModel(item),
    // Display cache deliberately strips quotes, size_quotes, reference_video_size_quotes, official_prices, and quote IDs;
    // submission always requires fresh authoritative discovery.
    quotes: {},
    currency: 'CNY',
    quote_id: '',
  }
}

export function readCachedVideoModels(userId: number | undefined): VideoModel[] | undefined {
  const key = storageKey(userId)
  if (!key || typeof sessionStorage === 'undefined') return undefined
  try {
    const raw = sessionStorage.getItem(key)
    if (!raw || isOversized(raw)) {
      if (raw) sessionStorage.removeItem(key)
      return undefined
    }
    const entry: unknown = JSON.parse(raw)
    if (
      !isRecord(entry) ||
      typeof entry.at !== 'number' ||
      !Number.isFinite(entry.at) ||
      entry.at > Date.now() ||
      Date.now() - entry.at >= maxAge ||
      !Array.isArray(entry.items) ||
      entry.items.length === 0 ||
      entry.items.length > maxModels ||
      !entry.items.every(validCachedModel)
    ) {
      sessionStorage.removeItem(key)
      return undefined
    }
    return entry.items.map(toDisplayVideoModel)
  } catch {
    return undefined
  }
}

export function writeCachedVideoModels(userId: number | undefined, models: readonly VideoModel[]): void {
  const key = storageKey(userId)
  if (!key || typeof sessionStorage === 'undefined') return
  const projected = models.filter(isSupportedVideoStudioModel).slice(0, maxModels).map(projectDisplayModel)
  if (!projected.length) {
    clearCachedVideoModels(userId)
    return
  }
  try {
    const raw = JSON.stringify({ at: Date.now(), items: projected })
    if (isOversized(raw)) {
      sessionStorage.removeItem(key)
      return
    }
    sessionStorage.setItem(key, raw)
  } catch {
    /* Storage may be unavailable or full; network discovery remains authoritative. */
  }
}

export function clearCachedVideoModels(userId?: number): void {
  if (typeof sessionStorage === 'undefined') return
  try {
    if (userId !== undefined) {
      const key = storageKey(userId)
      if (key) sessionStorage.removeItem(key)
      return
    }
    const keys: string[] = []
    for (let i = 0; i < sessionStorage.length; i += 1) {
      const name = sessionStorage.key(i)
      if (name?.startsWith(prefix)) keys.push(name)
    }
    for (const name of keys) sessionStorage.removeItem(name)
  } catch {
    /* Optional cache; ignore storage restrictions. */
  }
}
