import { effectScope, watch } from 'vue'
import apiClient, { boundedBlobConfig } from '@/api/client'
import { getStoredUserID } from '@/api/tokenRefresh'
import { useAuthStore } from '@/stores/auth'
import { hasRasterSignature } from '@/utils/batchImageArchive'
import { fetchDirectVideoBlob, type BatchImageContentURLCapability } from '@/utils/batchImageDirect'
import type { VideoOfficialPrice } from './quote'
import { canonicalDigitalHumanId, DIGITAL_HUMAN_CANONICAL_ORDER, DIGITAL_HUMAN_LABELS, publicDigitalHumanModel } from './digitalHumanPolicy'
import { isCCVideoId } from './legacyCC'

export type VideoReferenceKind = 'image' | 'video' | 'audio' | 'file'
export type VideoDurationMode = 'automatic' | 'selectable'

export interface VideoModel {
  readonly id: string
  readonly family?: string
  readonly tags?: string[]
  readonly best_for?: string
  readonly resolutions?: string[]
  readonly ratios?: string[]
  readonly price_tiers?: string[]
  readonly supports_media?: boolean
  readonly frame_ref_exclusive?: boolean
  readonly registry_revision_id?: string
  readonly label: string
  readonly provider: 'muse' | 'h3' | 'kling' | 'wan' | 'cc' | 'digital_human' | 'goodput' // 'goodput' only for the previous server version.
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
  readonly muse_options?: {
    readonly resolution_max_bytes: number
    readonly extra_max_bytes: number
    readonly timeout_max: number
    readonly native_size_max_bytes: number
    readonly video_modes?: readonly ('edit' | 'extend')[]
  }
  readonly quotes: Record<string, number>
  readonly size_quotes?: Readonly<Record<string, Readonly<Record<string, number>>>>
  readonly reference_video_size_quotes?: Readonly<Record<string, Readonly<Record<string, number>>>>
  readonly official_prices?: Readonly<Record<string, VideoOfficialPrice>>
  readonly currency: 'USD' | 'CNY'
  readonly quote_id: string
  readonly reference_video_quote_id?: string
}

export function isH3Video(model: Pick<VideoModel, 'id'>): boolean {
  return model.id === 'minimax/h3' || model.id === 'minimax/h3-fast'
}

export function isWanVideoId(id: string): boolean {
  return (
    id === 'wan/wan3.0-video' ||
    id === 'wan/wan3.0-video-prime' ||
    id === 'wan/wan2.7-t2v' ||
    id === 'wan/wan2.7-i2v' ||
    id === 'wan/wan2.7-r2v'
  )
}

export const DIGITAL_HUMAN_VIDEO_MODELS = DIGITAL_HUMAN_CANONICAL_ORDER
export const DIGITAL_HUMAN_VIDEO_MODEL_IDS = DIGITAL_HUMAN_VIDEO_MODELS

export type DigitalHumanVideoModelId = (typeof DIGITAL_HUMAN_VIDEO_MODEL_IDS)[number]
export type DigitalHumanCropMode = 'avatar_square' | 'none'

export function isDigitalHumanVideoId(id: string): boolean {
  const normalized = canonicalDigitalHumanId(id)
  return (DIGITAL_HUMAN_VIDEO_MODEL_IDS as readonly string[]).includes(normalized)
}

export function isDigitalHumanVideoModel(
  model: Pick<VideoModel, 'id' | 'provider'> | null | undefined,
): boolean {
  return Boolean(model && (!model.provider || model.provider === 'digital_human') && isDigitalHumanVideoId(model.id))
}

export { CC_VIDEO_MODEL_IDS, isCCVideoId } from './legacyCC'
export type VideoStudioModel = VideoModel

type MaterialModel = Pick<VideoModel, 'id' | 'provider' | 'family' | 'supports_media' | 'frame_ref_exclusive' | 'supports_combined_frames_and_references' | 'registry_revision_id'>

export function isCCSeedance(model: MaterialModel | string): boolean {
  if (typeof model === 'string') return isCCVideoId(model) && model.startsWith('seedance-')
  if (model.provider && model.provider !== 'cc') return false
  if (model.family) return model.family.trim().toLowerCase() === 'seedance'
  return model.provider === 'cc' ? model.id.startsWith('seedance-') : isCCSeedance(model.id)
}

export function supportsCombinedVideoMaterials(model: MaterialModel): boolean {
  if (model.frame_ref_exclusive === true) return false
  // Before the registry, stale Seedance catalogues incorrectly advertised combined inputs.
  if (model.frame_ref_exclusive == null && !model.registry_revision_id && model.supports_media == null && isCCSeedance(model.id)) return false
  return model.supports_combined_frames_and_references ?? (model.frame_ref_exclusive === false)
}

export function hasVideoReferenceLimits(model: VideoModel): boolean {
  return model.provider === 'cc' || model.supports_media === true || supportsCombinedVideoMaterials(model) ||
    Boolean(model.max_reference_images || model.max_reference_audios || model.max_reference_videos)
}

export function videoReferenceLimit(model: VideoModel, kind?: VideoReferenceKind): number {
  const total = (model.max_reference_images ?? 0) + (model.max_reference_audios ?? 0) + (model.max_reference_videos ?? 0)
  const limit = Math.max(0, model.max_references ?? total)
  if (!kind || !hasVideoReferenceLimits(model)) return limit
  if (kind === 'image') return model.max_reference_images ?? Math.min(limit, 30)
  if (kind === 'audio') return model.max_reference_audios ?? Math.min(limit, 10)
  if (kind === 'video') return model.max_reference_videos ?? Math.min(limit, 10)
  return limit
}

export function videoReferenceKinds(model: VideoModel): VideoReferenceKind[] {
  const kinds: VideoReferenceKind[] = model.reference_kinds?.length ? [...new Set(model.reference_kinds)] : ['image']
  if (!model.reference_kinds?.length && model.max_reference_audios) kinds.push('audio')
  if (!model.reference_kinds?.length && model.max_reference_videos) kinds.push('video')
  return kinds.filter(kind => videoReferenceLimit(model, kind) > 0)
}

export function videoPromptLimit(
  model: Pick<VideoModel, 'id' | 'provider' | 'max_prompt_chars'> | null,
): { readonly unit: 'chars' | 'bytes'; readonly max: number; readonly maxBytes: number } {
  if (model && (model.max_prompt_chars || model.provider === 'cc' || (!model.provider && isCCVideoId(model.id)))) {
    const max = model.max_prompt_chars && model.max_prompt_chars > 0 ? model.max_prompt_chars : 15000
    return { unit: 'chars', max, maxBytes: Math.max(60000, max * 4) }
  }
  return { unit: 'bytes', max: 8192, maxBytes: 8192 }
}

export function videoModelLabel(model: Pick<VideoModel, 'id' | 'label'> | string): string {
  return videoModelDisplayName(model)
}

export function videoFrameRequestMiB(model: Pick<VideoModel, 'id'>): number | null {
  if (model.id === 'muse-video') return VIDEO_MUSE_REQUEST_MAX_MIB
  return isH3Video(model) || isWanVideoId(model.id) ? 8 : model.id === 'kling-video-v3' ? 4 : null
}

export function videoReferenceMaxBytes(
  model: Pick<VideoModel, 'id'> | string | null | undefined,
  kind: VideoReferenceKind,
): number {
  const id = typeof model === 'string' ? model : model?.id
  return id === 'muse-video' && kind === 'video' ? VIDEO_MUSE_REF_VIDEO_MAX_BYTES : VIDEO_IMAGE_MAX_BYTES
}

export function videoDurationMode(model: Pick<VideoModel, 'id' | 'provider' | 'duration_mode'>): VideoDurationMode {
  if (model.duration_mode === 'automatic') return 'automatic'
  if (model.duration_mode === 'selectable') return 'selectable'
  if (model.provider === 'muse' || model.id === 'muse-video') return 'automatic'
  return 'selectable'
}

const canonicalVideoModelLabels: Readonly<Record<string, string>> = {
  'muse-video': 'Muse',
  'minimax/h3': 'H3',
  'minimax/h3-fast': 'H3 Fast',
  'kling-video-v3': '可灵 3.0',
  'wan/wan3.0-video': '万相 3.0',
  'wan/wan3.0-video-prime': '万相 3.0 高速版',
  'wan/wan2.7-t2v': '万相 2.7 文生',
  'wan/wan2.7-i2v': '万相 2.7 图生',
  'wan/wan2.7-r2v': '万相 2.7 参考生',
  'seedance-2.6': 'Seedance 2.6 Pro',
  'seedance-2.6-flash': 'Seedance 2.6 Flash',
  'seedance-2.6-jm': 'Seedance 2.6',
  'seedance-2.5': 'Seedance 2.5',
  'seedance-2.5-portrait': 'Seedance 2.5 Portrait（人像免审）',
  'seedance-2.5-flash': 'Seedance 2.5 Flash',
  'seedance-2.5-flash-nv': 'Seedance 2.5 Flash Lite',
  'seedance-2.0': 'Seedance 2.0',
  'seedance-2.0-fast': 'Seedance 2.0 Fast',
  'seedance-2.0-mini': 'Seedance 2.0 Mini',
  'kling-4.5': '可灵 4.5',
  'kling-4.5-ref': '可灵 4.5 多图参考',
  'happywan-1.0': 'HappyWan',
  'happywan-1.0-prime': 'HappyWan Prime',
  ...DIGITAL_HUMAN_LABELS,
}

const SEEDANCE_ID_RE = /^seedance-(\d+(?:\.\d+)*)(?:-([a-z0-9-]+))?$/

/** Normalizes legacy auto-generated Seedance labels (e.g. from cached catalogs or unmigrated DB rows) without overriding custom admin names. */
export function normalizeVideoModelLabel(id: string, rawLabel: string): string {
  const trimmedId = id.trim().toLowerCase()
  const label = rawLabel.trim()
  const match = SEEDANCE_ID_RE.exec(trimmedId)
  if (!match) return label
  const [, ver, variant = ''] = match
  if (trimmedId === 'seedance-2.6') {
    if (!label || label.toLowerCase() === trimmedId || label === 'Seedance 2.6') return 'Seedance 2.6 Pro'
  } else if (variant === 'jm') {
    if (
      !label ||
      label.toLowerCase() === trimmedId ||
      label === `Seedance ${ver} 即梦版` ||
      label === `Seedance ${ver}（即梦版）` ||
      label === `Seedance ${ver} jm`
    ) {
      return `Seedance ${ver}`
    }
  } else if (variant === 'flash-nv') {
    if (!label || label.toLowerCase() === trimmedId || label === `Seedance ${ver} flash-nv`) {
      return `Seedance ${ver} Flash Lite`
    }
  } else if (variant === 'portrait') {
    if (
      !label ||
      label.toLowerCase() === trimmedId ||
      label === `Seedance ${ver}（真人人脸免审）` ||
      label === `Seedance ${ver} 人像版`
    ) {
      return `Seedance ${ver} Portrait（人像免审）`
    }
  }
  return label
}

/** Single public display-name resolver across picker, trigger, gallery, detail, and canvas. */
export function videoModelDisplayName(
  model: Pick<VideoModel, 'id' | 'label'> | string,
  knownLabels?: Readonly<Record<string, string>>,
): string {
  if (typeof model === 'string') {
    const trimmed = model.trim()
    if (isDigitalHumanVideoId(trimmed)) return canonicalVideoModelLabels[canonicalDigitalHumanId(trimmed)]
    const known = knownLabels?.[trimmed]?.trim()
    if (known) return normalizeVideoModelLabel(trimmed, known)
    return canonicalVideoModelLabels[trimmed] || normalizeVideoModelLabel(trimmed, '') || trimmed
  }
  if (isDigitalHumanVideoId(model.id)) return canonicalVideoModelLabels[canonicalDigitalHumanId(model.id)]
  const label = typeof model.label === 'string' ? model.label.trim() : ''
  if (label) return normalizeVideoModelLabel(model.id, label)
  const known = knownLabels?.[model.id]?.trim()
  if (known) return normalizeVideoModelLabel(model.id, known)
  return canonicalVideoModelLabels[model.id] || normalizeVideoModelLabel(model.id, '') || model.id
}

export interface VideoMediaInput {
  readonly type: 'first_frame' | 'last_frame' | 'reference_image' | 'reference_video' | 'reference_audio' | 'reference_voice'
  readonly url: string
}

export interface VideoSubmission {
  readonly request_id: string
  readonly model: string
  readonly quote_id: string
  readonly prompt: string
  readonly seconds?: number
  readonly size?: string
  readonly seed?: number
  readonly audio?: boolean
  readonly watermark?: boolean
  readonly prompt_extend?: boolean
  readonly first_frame?: string
  readonly last_frame?: string
  readonly references?: string[]
  readonly media?: VideoMediaInput[]
  readonly native_size?: string
  readonly resolution?: string
  readonly timeout?: number
  readonly extra?: string
  readonly video_mode?: 'edit' | 'extend'
  readonly crop_mode?: DigitalHumanCropMode
  readonly crop_y_ratio?: number
}

export interface VideoJobParameters {
  readonly title?: string
  readonly material_mode: 'text' | 'references' | 'first_frame' | 'first_last_frame'
  readonly reference_count: number
  readonly duration_mode?: VideoDurationMode
  readonly seed?: number
  readonly audio?: boolean
  readonly watermark?: boolean
  readonly prompt_extend?: boolean
  readonly reference_kinds?: VideoReferenceKind[]
  readonly resolution?: string
  readonly native_size?: string
  readonly timeout?: number
  readonly has_extra?: boolean
  readonly video_mode?: 'edit' | 'extend'
  readonly crop_mode?: string
  readonly crop_y_ratio?: number
  readonly input_kind?: string
}

export interface VideoJob {
  readonly id: string
  readonly model: string
  readonly status: 'submitting' | 'queued' | 'running' | 'completed' | 'failed' | 'uncertain' | 'expired'
  readonly phase?: 'archiving' | 'archived' | 'delivery_delayed' | string
  readonly message?: string
  readonly generation_status?: string
  readonly billing_status?: string
  readonly charged?: boolean
  readonly retry_policy?: string
  readonly resubmit_allowed?: boolean
  readonly seconds: number
  readonly actual_duration_ms?: number
  readonly size: string
  readonly created_at: string
  readonly expires_at?: string
  readonly detail?: string
  readonly billing_review?: boolean
  readonly has_poster?: boolean
  readonly poster_expires_at?: string
  readonly charged_amount?: number
  readonly charged_currency?: string
  readonly parameters?: VideoJobParameters
  readonly media_archived?: boolean
  readonly media_size_bytes?: number
}

const base = '/video-studio'
export const VIDEO_CONTENT_MAX_BYTES = 300_000_000 // Matches CC video archive ceiling (300 MB decimal).
export const VIDEO_IMAGE_MAX_BYTES = 8 * 1024 * 1024
export const VIDEO_MUSE_REF_VIDEO_MAX_BYTES = 40 * 1024 * 1024
export const VIDEO_STUDIO_REQUEST_MAX_MIB = 24
export const VIDEO_MUSE_REQUEST_MAX_MIB = 60
export const VIDEO_POSTER_MAX_BYTES = 128 * 1024
const videoTypes = new Set(['video/mp4', 'video/quicktime', 'video/webm', 'video/3gpp'])
const imageTypes = new Set(['image/png', 'image/jpeg', 'image/webp'])

export function acceptsVideoImage(blob: Blob): boolean {
  return blob.size > 0 && blob.size <= VIDEO_IMAGE_MAX_BYTES && imageTypes.has(blob.type)
}

const DIGITAL_ASSET_URI_RE = /^asset:\/\/[A-Za-z0-9._-]+(?:#[A-Za-z0-9._-]+)?$/

export function isDigitalAssetURI(value: string): boolean {
  const clean = String(value || '').trim()
  return DIGITAL_ASSET_URI_RE.test(clean) && !clean.includes('..')
}

export function validateVideoImage(value: string): void {
  if (isDigitalAssetURI(value)) return
  const prefix = /^data:(image\/(?:png|jpeg|webp));base64,/.exec(value)
  if (!prefix) throw new TypeError('请选择 PNG、JPEG 或 WebP 原图，不支持图片链接。')
  const payload = value.slice(prefix[0].length)
  const bytes = payload.length / 4 * 3 - (payload.endsWith('==') ? 2 : payload.endsWith('=') ? 1 : 0)
  if (bytes > VIDEO_IMAGE_MAX_BYTES) throw new RangeError('每张原图不能超过 8 MiB。')
  if (!payload.length || payload.length % 4 !== 0 || !/^[A-Za-z0-9+/]+={0,2}$/.test(payload) ||
      !hasRasterSignature(Uint8Array.from(atob(payload.slice(0, 16)), c => c.charCodeAt(0)), prefix[1])) {
    throw new TypeError('原图数据无效或与图片格式不符。')
  }
}

export const videoReferenceTypes: Record<VideoReferenceKind, readonly string[]> = {
  image: ['image/png', 'image/jpeg', 'image/webp'],
  video: ['video/mp4', 'video/webm', 'video/quicktime'],
  audio: ['audio/mpeg', 'audio/wav'],
  file: ['application/pdf'],
}

export function videoReferenceKindFromMime(mime?: string): VideoReferenceKind | '' {
  const normalized = String(mime || '').trim().toLowerCase().split(';')[0]
  if (!normalized) return ''
  if (normalized.startsWith('image/')) return 'image'
  if (normalized.startsWith('video/')) return 'video'
  if (normalized.startsWith('audio/')) return 'audio'
  if (normalized === 'application/pdf') return 'file'
  return ''
}

export function videoReferenceKind(value: string, declaredMime?: string): VideoReferenceKind | '' {
  if (isDigitalAssetURI(value)) {
    const byMime = videoReferenceKindFromMime(declaredMime)
    if (byMime) return byMime
    const slot = value.includes('#') ? value.slice(value.indexOf('#') + 1).toLowerCase() : ''
    if (slot.includes('video')) return 'video'
    if (slot.includes('audio') || slot.includes('voice')) return 'audio'
    if (slot === 'pdf' || slot === 'document') return 'file'
    return 'image'
  }
  const mime = /^data:([^;,]+);base64,/.exec(value)?.[1]
  return (Object.keys(videoReferenceTypes) as VideoReferenceKind[]).find(kind => videoReferenceTypes[kind].includes(mime || '')) || ''
}

export function validateVideoReference(
  value: string,
  declaredMime?: string,
  maxBytes: number = VIDEO_IMAGE_MAX_BYTES,
): void {
  if (isDigitalAssetURI(value)) {
    const kind = videoReferenceKind(value, declaredMime)
    if (!kind) throw new TypeError('无效的长期数字资产引用格式。')
    return
  }
  const kind = videoReferenceKind(value)
  if (!kind) throw new TypeError('参考素材须为本地 Base64 图片、MP4/WebM/MOV、MP3/WAV 或 PDF，不支持远程地址。')
  if (kind === 'image') { validateVideoImage(value); return }
  const payload = value.slice(value.indexOf(',') + 1)
  const bytes = payload.length / 4 * 3 - (payload.endsWith('==') ? 2 : payload.endsWith('=') ? 1 : 0)
  if (bytes > maxBytes) {
    const limitMiB = Math.round(maxBytes / (1024 * 1024))
    throw new RangeError(kind === 'video' && maxBytes > VIDEO_IMAGE_MAX_BYTES ? `单个参考视频不能超过 ${limitMiB} MiB。` : `每个参考素材不能超过 ${limitMiB} MiB。`)
  }
  if (!payload.length || payload.length % 4 !== 0 || !/^[A-Za-z0-9+/]+={0,2}$/.test(payload)) throw new TypeError('参考素材的 Base64 数据无效。')
  const head = atob(payload.slice(0, 32))
  const valid = kind === 'video'
    ? head.slice(4, 8) === 'ftyp' || head.startsWith('\x1a\x45\xdf\xa3')
    : kind === 'audio'
      ? head.startsWith('ID3') || (head.charCodeAt(0) === 0xff && (head.charCodeAt(1) & 0xe0) === 0xe0) || (head.startsWith('RIFF') && head.slice(8, 12) === 'WAVE')
      : head.startsWith('%PDF-')
  if (!valid) throw new TypeError('参考素材内容与声明格式不符。')
}

/** Outlives the originating image component, but never the draft or active media read. */
export function observeVideoOwner(userId: number, onLoss: () => void): () => void {
  const auth = useAuthStore()
  const scope = effectScope(true)
  scope.run(() => watch(() => auth.isAuthenticated ? auth.user?.id : null, id => {
    if (id !== userId) onLoss()
  }, { flush: 'sync' }))
  const onStorage = (event: StorageEvent) => {
    // Compare the event value too: a peer can log out and back in before this tab runs.
    if (event.key === null || (event.key === 'auth_token' && !event.newValue) ||
        (event.key === 'auth_user' && getStoredUserID(event.newValue) !== userId)) onLoss()
  }
  if (typeof window !== 'undefined') window.addEventListener('storage', onStorage)
  return () => {
    scope.stop()
    if (typeof window !== 'undefined') window.removeEventListener('storage', onStorage)
  }
}

function session(signal?: AbortSignal) {
  signal?.throwIfAborted()
  const auth = useAuthStore()
  if (!auth.isAuthenticated || !auth.user) throw new DOMException('请先登录视频工作台。', 'AbortError')
  return { signal, sessionUserId: auth.user.id }
}

function jobPath(id: string) {
  if (!id || id === '.' || id === '..') throw new TypeError('无效的视频任务编号。')
  return `${base}/jobs/${encodeURIComponent(id)}`
}

export type VideoListStatus = 'all' | 'current' | 'expired'
export type VideoListScope = 'all' | 'wallet'

export const videoStudio = {
  async models(signal?: AbortSignal) {
    const { data } = await apiClient.get<{ enabled: boolean; items: VideoModel[]; registry_revision_id?: string }>(`${base}/models`, session(signal))
    return { ...data, items: (data.items ?? []).map(model => isDigitalHumanVideoModel(model) ? publicDigitalHumanModel(model) : model) }
  },
  async list(cursor?: string, signal?: AbortSignal, status?: VideoListStatus, scope?: VideoListScope) {
    const params: Record<string, string | undefined> = { cursor }
    if (status) params.status = status
    if (scope) params.scope = scope
    return (await apiClient.get<{ items: VideoJob[]; next_cursor?: string }>(`${base}/jobs`, {
      ...session(signal), params,
    })).data
  },
  async create(body: VideoSubmission, signal?: AbortSignal) {
    const config = session(signal)
    if (!/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/.test(body.request_id) ||
        body.request_id === '00000000-0000-0000-0000-000000000000') throw new TypeError('无效的视频提交编号。')
    if (body.first_frame !== undefined) validateVideoImage(body.first_frame)
    if (body.last_frame !== undefined) validateVideoImage(body.last_frame)
    for (const reference of body.references ?? []) {
      const kind = videoReferenceKind(reference)
      validateVideoReference(reference, undefined, kind ? videoReferenceMaxBytes(body.model, kind) : VIDEO_IMAGE_MAX_BYTES)
    }
    for (const item of body.media ?? []) {
      const url = typeof item?.url === 'string' ? item.url.trim() : ''
      if (!url) throw new TypeError('媒体素材地址不能为空。')
      if (!url.startsWith('asset://') && !url.startsWith('data:')) {
        throw new TypeError('媒体素材须为长期资产引用（asset://）或本地上传数据。')
      }
    }
    if ((body.model === 'minimax/h3' || body.model === 'minimax/h3-fast') &&
        new TextEncoder().encode(JSON.stringify(body)).byteLength > VIDEO_IMAGE_MAX_BYTES) {
      throw new RangeError('H3 整个请求（含 Base64 和提示词）不能超过 8 MiB。')
    }
    if (isWanVideoId(body.model) && new TextEncoder().encode(JSON.stringify(body)).byteLength > VIDEO_IMAGE_MAX_BYTES) {
      throw new RangeError(`${videoModelLabel(body.model)} 整个请求（含 Base64 和提示词）不能超过 8 MiB。`)
    }
    if (body.model === 'kling-video-v3' && new TextEncoder().encode(JSON.stringify(body)).byteLength > 4 * 1024 * 1024) {
      throw new RangeError('可灵 3.0 整个请求（含 Base64 和提示词）不能超过 4 MiB。')
    }
    if (body.model === 'muse-video' && new TextEncoder().encode(JSON.stringify(body)).byteLength > VIDEO_MUSE_REQUEST_MAX_MIB * 1024 * 1024) {
      throw new RangeError(`Muse 整个请求（含 Base64 和提示词）不能超过 ${VIDEO_MUSE_REQUEST_MAX_MIB} MiB。`)
    }
    return (await apiClient.post<VideoJob>(`${base}/jobs`, body, {
      ...config, skipAuthReplay: true, timeout: 120_000,
      adapter: 'fetch', fetchOptions: { redirect: 'error' },
    })).data
  },
  async get(id: string, signal?: AbortSignal) {
    return (await apiClient.get<VideoJob>(jobPath(id), session(signal))).data
  },
  async poster(id: string, signal?: AbortSignal): Promise<Blob> {
    const config = session(signal)
    const controller = new AbortController()
    const abort = () => controller.abort(signal?.reason)
    const stop = observeVideoOwner(config.sessionUserId, abort)
    signal?.addEventListener('abort', abort, { once: true })
    try {
      const { data } = await apiClient.get<Blob>(`${jobPath(id)}/poster`, {
        ...config, ...boundedBlobConfig(VIDEO_POSTER_MAX_BYTES), signal: controller.signal,
      })
      controller.signal.throwIfAborted()
      if (!(data?.size > 0) || data.size > VIDEO_POSTER_MAX_BYTES || data.type !== 'image/jpeg') {
        throw new TypeError('未收到有效的 JPEG 封面帧。')
      }
      return data
    } finally {
      signal?.removeEventListener('abort', abort)
      stop()
    }
  },
  // No prefetch, public media URL, or object URL here. The player/download owner disposes its own URL.
  async content(id: string, signal?: AbortSignal): Promise<Blob> {
    const config = session(signal)
    const controller = new AbortController()
    const abort = () => controller.abort(signal?.reason)
    const stop = observeVideoOwner(config.sessionUserId, abort)
    signal?.addEventListener('abort', abort, { once: true })
    try {
      const fetchProxied = async (): Promise<Blob> => {
        const { data } = await apiClient.get<Blob>(`${jobPath(id)}/content`, {
          ...config, ...boundedBlobConfig(VIDEO_CONTENT_MAX_BYTES), signal: controller.signal, timeout: 120_000,
        })
        controller.signal.throwIfAborted()
        if (data?.size > VIDEO_CONTENT_MAX_BYTES) throw new RangeError('视频超过 300 MB 读取上限。')
        if (!(data?.size > 0) || !videoTypes.has(data.type)) throw new TypeError('未收到可用的视频文件。')
        return data
      }
      const requestCapability = async (requestSignal: AbortSignal = controller.signal) =>
        (await apiClient.get<BatchImageContentURLCapability>(`${jobPath(id)}/direct`, {
          ...config, signal: requestSignal,
        })).data
      let capability: BatchImageContentURLCapability | undefined
      try {
        capability = await requestCapability()
      } catch (error) {
        if (controller.signal.aborted) throw error
        const status = typeof error === 'object' && error !== null && 'status' in error ? Number(error.status) : undefined
        if (status === 404 || status === 405 || status === 501) {
          return await fetchProxied()
        }
        throw error
      }
      controller.signal.throwIfAborted()
      if (!capability || capability.direct !== true) {
        return await fetchProxied()
      }
      const blob = await fetchDirectVideoBlob(capability, requestCapability, {
        signal: controller.signal,
        maxBytes: VIDEO_CONTENT_MAX_BYTES,
        sessionUserId: config.sessionUserId,
        timeoutMs: 120_000,
      })
      controller.signal.throwIfAborted()
      if (blob.size > VIDEO_CONTENT_MAX_BYTES) throw new RangeError('视频超过 300 MB 读取上限。')
      if (!(blob.size > 0) || !videoTypes.has(blob.type)) throw new TypeError('未收到可用的视频文件。')
      return blob
    } finally {
      signal?.removeEventListener('abort', abort)
      stop()
    }
  },
}
