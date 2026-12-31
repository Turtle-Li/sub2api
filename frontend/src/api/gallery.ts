import { apiClient } from './client'

export type GalleryChannel = 'video' | 'image' | 'drama' | 'digital_human' | 'canvas'
export type GalleryFilterChannel = 'featured' | 'all' | GalleryChannel | 'mine'
export type GallerySort = 'recommended' | 'featured' | 'latest' | 'popular'
export type GallerySourceType = 'video_job' | 'image_job' | 'canvas_export' | 'digital_asset' | 'official'
export type GalleryPublishSourceType = Exclude<GallerySourceType, 'official'>
export type GalleryItemStatus = 'processing' | 'published' | 'failed' | 'hidden_reported' | 'withdrawn' | 'removed'

export interface GalleryItem {
  public_id: string
  user_id?: number
  source_type: GallerySourceType
  source_id?: string
  status: GalleryItemStatus
  is_featured: boolean
  title: string
  subtitle: string
  channel: GalleryChannel
  tags: string[]
  author_name: string
  model: string
  ratio: string
  duration_ms: number
  prompt_public: boolean
  prompt?: string
  media_type: 'video' | 'image'
  media_url: string
  poster_url: string
  watermark_mode: string
  like_count: number
  remix_count: number
  view_count?: number
  download_count?: number
  report_count?: number
  liked: boolean
  is_owner: boolean
  publish_error?: string
  created_at: string
}

export interface GalleryPageResponse {
  items: GalleryItem[]
  total: number
  has_more: boolean
  guideline_version: string
}

export interface GalleryMeStatus {
  guideline_accepted: boolean
  accepted_version: string
  current_version: string
  banned: boolean
  published_count: number
}

export interface GalleryListParams {
  channel?: 'featured' | 'all' | GalleryChannel
  tag?: string
  ratio?: string
  q?: string
  sort?: GallerySort
  status?: string
  limit?: number
  offset?: number
}

export interface GalleryPublishPayload {
  source_type: GalleryPublishSourceType
  source_id: string
  title: string
  subtitle?: string
  channel: GalleryChannel
  tags?: string[]
  prompt_public: boolean
  accept_guidelines?: boolean
}

export interface GalleryPublishSource {
  sourceType: GalleryPublishSourceType
  sourceId: string
  mediaType: 'video' | 'image'
  previewUrl?: string
  defaultTitle?: string
  defaultSubtitle?: string
  defaultChannel?: GalleryChannel
  model?: string
  ratio?: string
  durationMs?: number
  promptPreview?: string
}

export const GALLERY_CHANNELS: ReadonlyArray<{ id: GalleryChannel; labelKey: string }> = [
  { id: 'video', labelKey: 'gallery.channels.video' },
  { id: 'image', labelKey: 'gallery.channels.image' },
  { id: 'drama', labelKey: 'gallery.channels.drama' },
  { id: 'digital_human', labelKey: 'gallery.channels.digital_human' },
  { id: 'canvas', labelKey: 'gallery.channels.canvas' },
]

export const GALLERY_PRESET_TAGS: readonly string[] = [
  '国风仙侠',
  '动漫二次元',
  '影视短剧',
  '电商产品',
  '商业广告',
  '人像摄影',
  '3D 潮玩',
  '自媒体爆款',
  '治愈风景',
  '科幻赛博',
  '海报设计',
]

export const GALLERY_RATIOS: readonly string[] = ['16:9', '9:16', '3:4', '4:3', '1:1']

export const GALLERY_REPORT_REASONS: ReadonlyArray<{ id: string; labelKey: string }> = [
  { id: '违规或不当内容', labelKey: 'gallery.report.reasons.inappropriate' },
  { id: '疑似侵权或搬运', labelKey: 'gallery.report.reasons.copyright' },
  { id: '低质广告或刷屏', labelKey: 'gallery.report.reasons.spam' },
  { id: '其他问题', labelKey: 'gallery.report.reasons.other' },
]

function cleanParams(params?: Record<string, unknown>): Record<string, unknown> | undefined {
  if (!params) return undefined
  const out: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== '') {
      out[k] = v
    }
  }
  return Object.keys(out).length > 0 ? out : undefined
}

export function extractGalleryErrorCode(error: unknown): string {
  const err = error as {
    code?: string
    reason?: string
    response?: { data?: { reason?: string; error?: string; code?: string | number } }
  }
  return String(
    err?.response?.data?.reason ||
      err?.response?.data?.error ||
      err?.reason ||
      err?.code ||
      ''
  ).trim()
}

export function formatGalleryDuration(durationMs?: number): string {
  const ms = Math.max(0, Number(durationMs || 0))
  if (!ms) return ''
  const sec = Math.round(ms / 1000)
  if (sec < 60) return `${sec}s`
  const m = Math.floor(sec / 60)
  const s = sec % 60
  return `${m}:${String(s).padStart(2, '0')}`
}

export const galleryAPI = {
  async listItems(params?: GalleryListParams, signal?: AbortSignal): Promise<GalleryPageResponse> {
    const { data } = await apiClient.get<GalleryPageResponse>('/gallery/items', {
      params: cleanParams(params as Record<string, unknown>),
      signal,
    })
    return data
  },

  async getItem(publicId: string, signal?: AbortSignal): Promise<GalleryItem> {
    const { data } = await apiClient.get<GalleryItem>(
      `/gallery/items/${encodeURIComponent(publicId)}`,
      { signal }
    )
    return data
  },

  downloadUrl(publicId: string): string {
    return `/api/v1/gallery/items/${encodeURIComponent(publicId)}/download`
  },

  async recordView(publicId: string): Promise<{ view_count: number; recorded: boolean } | null> {
    try {
      const { data } = await apiClient.post<{ view_count: number; recorded: boolean }>(
        `/gallery/items/${encodeURIComponent(publicId)}/view`
      )
      return data
    } catch {
      return null
    }
  },

  async remixItem(publicId: string): Promise<{ remix_count: number }> {
    const { data } = await apiClient.post<{ remix_count: number }>(
      `/gallery/items/${encodeURIComponent(publicId)}/remix`
    )
    return data
  },

  async getMyStatus(signal?: AbortSignal): Promise<GalleryMeStatus> {
    const { data } = await apiClient.get<GalleryMeStatus>('/gallery/me/status', { signal })
    return data
  },

  async listMyItems(params?: GalleryListParams, signal?: AbortSignal): Promise<GalleryPageResponse> {
    const { data } = await apiClient.get<GalleryPageResponse>('/gallery/me/items', {
      params: cleanParams(params as Record<string, unknown>),
      signal,
    })
    return data
  },

  async publish(payload: GalleryPublishPayload): Promise<GalleryItem> {
    const { data } = await apiClient.post<GalleryItem>('/gallery/publish', payload, {
      timeout: 30_000,
    })
    return data
  },

  async withdrawItem(publicId: string): Promise<{ status: GalleryItemStatus }> {
    const { data } = await apiClient.delete<{ status: GalleryItemStatus }>(
      `/gallery/items/${encodeURIComponent(publicId)}`
    )
    return data
  },

  async toggleLike(publicId: string): Promise<{ liked: boolean; like_count: number }> {
    const { data } = await apiClient.post<{ liked: boolean; like_count: number }>(
      `/gallery/items/${encodeURIComponent(publicId)}/like`
    )
    return data
  },

  async reportItem(
    publicId: string,
    payload: { reason: string; detail?: string }
  ): Promise<{ reported: boolean; hidden: boolean }> {
    const { data } = await apiClient.post<{ reported: boolean; hidden: boolean }>(
      `/gallery/items/${encodeURIComponent(publicId)}/report`,
      payload
    )
    return data
  },
}

export default galleryAPI
