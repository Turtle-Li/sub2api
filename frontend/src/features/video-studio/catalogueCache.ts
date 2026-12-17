import type { VideoDurationMode, VideoModel, VideoReferenceKind } from './api'

// Display-only catalogue metadata partitioned by authenticated user in sessionStorage.
// Zero runtime imports so auth store can safely clear cached entries without pulling video API code.
// Never stores or restores quote_id, quotes, size_quotes, official_prices, authorization flags, API keys, prompts, or media.
const prefix = 'video-studio:directory:v1:'
const maxAge = 10 * 60 * 1000
const maxBytes = 64 * 1024
const maxModels = 32

const validProviders = new Set<VideoModel['provider']>(['muse', 'h3', 'kling', 'wan', 'cc', 'goodput'])
const validDurationModes = new Set<VideoDurationMode>(['automatic', 'selectable'])
const validReferenceKinds = new Set<VideoReferenceKind>(['image', 'video', 'audio', 'file'])

interface CachedVideoModelDisplay {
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
const isCCVideoId = (id: string): boolean =>
  id === 'seedance-2.5' ||
  id === 'seedance-2.5-portrait' ||
  id === 'seedance-2.5-flash' ||
  id === 'seedance-2.0' ||
  id === 'seedance-2.0-fast' ||
  id === 'seedance-2.0-mini' ||
  id === 'kling-4.5' ||
  id === 'kling-4.5-ref'

export function isSupportedVideoStudioModel(model: Pick<VideoModel, 'id' | 'provider'>): boolean {
  return (
    (model.provider === 'muse' && model.id === 'muse-video') ||
    (model.provider === 'h3' && model.id === 'minimax/h3') ||
    (model.provider === 'goodput' && isH3VideoId(model.id)) ||
    (model.provider === 'kling' && model.id === 'kling-video-v3') ||
    (model.provider === 'wan' && isWanVideoId(model.id)) ||
    (model.provider === 'cc' && isCCVideoId(model.id))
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
  if (!isSupportedVideoStudioModel({ id: value.id, provider: value.provider as VideoModel['provider'] })) return false
  if (value.duration_mode !== undefined && (typeof value.duration_mode !== 'string' || !validDurationModes.has(value.duration_mode as VideoDurationMode))) return false
  if (!isBoundedInt(value.min_seconds, 0, 600) || !isBoundedInt(value.max_seconds, 0, 600) || !isBoundedInt(value.default_seconds, 0, 600)) return false
  if (value.max_seconds < value.min_seconds) return false
  if (!Array.isArray(value.sizes) || value.sizes.length > 64 || !value.sizes.every(s => typeof s === 'string' && s.length > 0 && s.length <= 64)) return false
  if (typeof value.supports_frames !== 'boolean' || typeof value.supports_seed !== 'boolean') return false
  if (value.supports_combined_frames_and_references !== undefined && typeof value.supports_combined_frames_and_references !== 'boolean') return false
  if (value.supports_audio !== undefined && typeof value.supports_audio !== 'boolean') return false
  if (value.supports_watermark !== undefined && typeof value.supports_watermark !== 'boolean') return false
  if (value.supports_prompt_extend !== undefined && typeof value.supports_prompt_extend !== 'boolean') return false
  if (!isBoundedInt(value.max_references, 0, 64)) return false
  if (value.max_reference_images !== undefined && !isBoundedInt(value.max_reference_images, 0, 64)) return false
  if (value.max_reference_audios !== undefined && !isBoundedInt(value.max_reference_audios, 0, 64)) return false
  if (value.max_reference_videos !== undefined && !isBoundedInt(value.max_reference_videos, 0, 64)) return false
  if (value.max_prompt_chars !== undefined && !isBoundedInt(value.max_prompt_chars, 1, 100000)) return false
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
  const projected: CachedVideoModelDisplay = {
    id: model.id,
    label: model.label,
    provider: model.provider,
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
  const projected = projectDisplayModel(item)
  return {
    id: projected.id,
    label: projected.label,
    provider: projected.provider,
    ...(projected.duration_mode ? { duration_mode: projected.duration_mode } : {}),
    min_seconds: projected.min_seconds,
    max_seconds: projected.max_seconds,
    default_seconds: projected.default_seconds,
    sizes: projected.sizes,
    supports_frames: projected.supports_frames,
    ...(projected.supports_combined_frames_and_references !== undefined
      ? { supports_combined_frames_and_references: projected.supports_combined_frames_and_references }
      : {}),
    supports_seed: projected.supports_seed,
    ...(projected.supports_audio !== undefined ? { supports_audio: projected.supports_audio } : {}),
    ...(projected.supports_watermark !== undefined ? { supports_watermark: projected.supports_watermark } : {}),
    ...(projected.supports_prompt_extend !== undefined ? { supports_prompt_extend: projected.supports_prompt_extend } : {}),
    max_references: projected.max_references,
    ...(projected.max_reference_images !== undefined ? { max_reference_images: projected.max_reference_images } : {}),
    ...(projected.max_reference_audios !== undefined ? { max_reference_audios: projected.max_reference_audios } : {}),
    ...(projected.max_reference_videos !== undefined ? { max_reference_videos: projected.max_reference_videos } : {}),
    ...(projected.max_prompt_chars !== undefined ? { max_prompt_chars: projected.max_prompt_chars } : {}),
    ...(projected.reference_kinds ? { reference_kinds: projected.reference_kinds } : {}),
    ...(projected.billing_strategy ? { billing_strategy: projected.billing_strategy } : {}),
    ...(projected.muse_options ? { muse_options: projected.muse_options } : {}),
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
