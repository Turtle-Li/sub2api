import apiClient from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import { isCanvasUuid } from './document'

export type CanvasAudioKind = 'tts' | 'bgm' | 'sfx' | 'upload'
export type CanvasAudioSource = 'tts_generated' | 'preset_library' | 'user_upload' | 'ai_bgm_generated'
export type CanvasAudioStatus = 'pending' | 'processing' | 'completed' | 'failed'

export type CanvasBGMMode = 'auto' | 'preset_pool' | 'custom_single' | 'custom_dual'

export interface CanvasAudioMetadata {
  readonly model?: string
  readonly voice_id?: string
  readonly voice_name?: string
  readonly speed?: number
  readonly text?: string
  readonly prompt?: string
  readonly mood?: string
  readonly instrumental?: boolean
  readonly lyrics?: string
  readonly vocal_gender?: 'm' | 'f' | ''
  readonly node_id?: string
  readonly billable_chars?: number
  readonly preset_tag?: string
  readonly bgm_mode?: CanvasBGMMode
  readonly batch_id?: string
  readonly take_label?: 'A' | 'B' | string
  readonly sibling_asset_id?: string
  readonly from_spare_pool?: boolean
  readonly energy_curve?: readonly number[]
  readonly intro_ms?: number
  readonly build_ms?: number
  readonly climax_ms?: number
}

export interface AudioStudioBGMPresetTag {
  readonly id: string
  readonly label: string
  readonly category: 'commercial' | 'corporate' | 'cultural' | 'tech' | 'lifestyle' | 'narrative' | string
  readonly description: string
  readonly mood: string
  readonly style_hint?: string
  readonly default_prompt?: string
  readonly anti_japanese_guard?: boolean
  readonly spare_pool_available?: boolean
}

export const BGM_PRESET_TAG_LABELS: Readonly<Record<string, string>> = Object.freeze({
  'ecommerce-promo': '电商宣传',
  'ecommerce-luxury': '高定轻奢',
  'gov-grand': '政企大气',
  'gov-documentary': '人文纪实',
  'guofeng-cultural': '文旅国风',
  'guofeng-epic': '国潮史诗',
  'tech-launch': '科技发布',
  'tech-cyber': '赛博霓虹',
  'warm-healing': '温暖治愈',
  'vlog-sunny': '轻快日常',
  'suspense-twist': '悬疑反转',
  'epic-trailer': '电影预告',
  'youth-energy': '燃情活力',
  'ambient-zen': '禅意留白',
})

export const BGM_CATEGORY_LABELS: Readonly<Record<string, string>> = Object.freeze({
  all: '全部场景',
  commercial: '电商商业',
  corporate: '政企纪实',
  cultural: '文旅国风',
  tech: '科技数码',
  lifestyle: '治愈生活',
  narrative: '影视叙事',
})

export interface AudioStudioBGMPayload {
  readonly model?: string
  readonly preset_tag?: string
  readonly prompt?: string
  readonly mode?: CanvasBGMMode
  readonly mood?: string
  readonly duration_sec?: number
  readonly instrumental?: boolean
  readonly lyrics?: string
  readonly vocal_gender?: 'm' | 'f' | ''
  readonly board_id?: string
  readonly title?: string
  readonly request_id?: string
}

export interface AudioStudioBGMQuote {
  readonly model: string
  readonly provider?: string
  readonly mode: CanvasBGMMode
  readonly preset_tag?: string
  readonly spare_pool_hit: boolean
  readonly takes_count: number
  readonly estimated_cost: number
  readonly pool_miss_cost?: number
  readonly currency: string
  readonly user_balance?: number
  readonly can_fund?: boolean
  readonly funding_source?: string
  readonly bonus_balance_allowed?: boolean
  readonly dry_run?: boolean
}

export interface CanvasAudioAsset {
  readonly id: string
  readonly board_id?: string
  readonly kind: CanvasAudioKind
  readonly source: CanvasAudioSource
  readonly title: string
  readonly mime_type: string
  readonly duration_ms: number
  readonly byte_size: number
  readonly status: CanvasAudioStatus
  readonly model?: string
  readonly voice_id?: string
  readonly metadata?: CanvasAudioMetadata
  readonly billing_request_id?: string
  readonly error_message?: string
  readonly created_at: string
  readonly updated_at: string
  readonly expires_at?: string
}

export interface AudioStudioModel {
  readonly id: string
  readonly name: string
  readonly label?: string
  readonly recommended?: boolean
  readonly tags?: readonly string[]
  readonly best_for?: string
  readonly provider: string
  readonly group_id?: number
  readonly group_name?: string
  readonly platform?: string
  readonly price_per_1m_chars?: number
  readonly price_per_request?: number
  readonly unit_price?: number
  readonly price_unit?: string
  readonly currency?: string
  readonly supports_speed: boolean
  readonly supports_custom_voice: boolean
  readonly char_weight_mode?: 'qwen_han2' | 'unicode_rune'
  readonly spare_pool_discount_ratio?: number
}

export interface AudioStudioVoiceOption {
  readonly id: string
  readonly name: string
  readonly description?: string
  readonly gender?: string
  readonly language?: string
  readonly source: 'system' | 'custom'
  readonly owner_scope?: 'personal' | 'team' | 'team_shared'
  readonly provider?: string
  readonly target_model?: string
  readonly tags?: readonly string[]
}

export interface AudioStudioPresetTrack {
  readonly id: string
  readonly title: string
  readonly mood: string
  readonly duration_ms: number
  readonly preview_url?: string
}

export interface AudioStudioCatalog {
  readonly tts_enabled: boolean
  readonly bgm_enabled: boolean
  readonly vocal_song_enabled?: boolean
  readonly models: readonly AudioStudioModel[]
  readonly system_voices: readonly AudioStudioVoiceOption[]
  readonly custom_voices: readonly AudioStudioVoiceOption[]
  readonly preset_bgm_tracks: readonly AudioStudioPresetTrack[]
  readonly bgm_models: readonly AudioStudioModel[]
  readonly bgm_preset_tags?: readonly AudioStudioBGMPresetTag[]
  readonly user_balance: number
  readonly max_text_runes: number
  readonly max_upload_bytes: number
}

export interface AudioStudioTTSPayload {
  readonly model: string
  readonly text: string
  readonly voice?: string
  readonly speed?: number
  readonly format?: 'mp3' | 'wav' | 'opus' | 'aac' | 'flac'
  readonly group_id?: number
  readonly board_id?: string
  readonly node_id?: string
  readonly title?: string
  readonly language_type?: string
  readonly instructions?: string
  readonly request_id?: string
}

const base = '/audio-studio'

function sessionConfig(signal?: AbortSignal) {
  signal?.throwIfAborted()
  const auth = useAuthStore()
  if (!auth.isAuthenticated || !auth.user) {
    throw new DOMException('请先登录音频工作台。', 'AbortError')
  }
  return { signal, sessionUserId: auth.user.id }
}

const SSML_TAG_RE = /<[^>]+>/g
const HAN_CHAR_RE = /\p{Script=Han}/u

export function countTTSBillableChars(text: string, mode: 'qwen_han2' | 'unicode_rune' = 'unicode_rune'): number {
  const trimmed = text.trim()
  if (!trimmed) return 0
  if (mode === 'qwen_han2') {
    const cleaned = trimmed.replace(SSML_TAG_RE, '')
    let total = 0
    for (const ch of cleaned) {
      total += HAN_CHAR_RE.test(ch) ? 2 : 1
    }
    return total
  }
  return Array.from(trimmed).length
}

export function estimateTTSCost(
  model: AudioStudioModel | null | undefined,
  text: string,
): { readonly chars: number; readonly cost: number | null; readonly currency: string } {
  const currency = model?.currency || 'CNY'
  const chars = countTTSBillableChars(text, model?.char_weight_mode || 'unicode_rune')
  if (!model || chars <= 0) {
    return { chars, cost: null, currency }
  }
  if (typeof model.price_per_request === 'number' && model.price_per_request > 0) {
    return { chars, cost: model.price_per_request, currency }
  }
  if (typeof model.price_per_1m_chars === 'number' && model.price_per_1m_chars > 0) {
    return { chars, cost: (chars / 1_000_000) * model.price_per_1m_chars, currency }
  }
  return { chars, cost: null, currency }
}

export function formatAudioDuration(ms: number | undefined): string {
  if (!ms || !Number.isFinite(ms) || ms <= 0) return ''
  const secs = ms / 1000
  if (secs < 60) {
    return `${secs.toFixed(secs < 10 ? 1 : 0)}s`
  }
  const mins = Math.floor(secs / 60)
  const rem = Math.round(secs % 60)
  return `${mins}:${String(rem).padStart(2, '0')}`
}

export function formatAudioCost(amount: number | null | undefined, currency = 'CNY'): string {
  if (amount == null || !Number.isFinite(amount)) return '按量计费'
  const symbol = currency.toUpperCase() === 'USD' ? '$' : '¥'
  if (amount < 0.0001 && amount > 0) return `< ${symbol}0.0001`
  if (amount < 0.01) return `${symbol}${amount.toFixed(4)}`
  return `${symbol}${amount.toFixed(3)}`
}

export interface GroupedBgmAssetEntry {
  readonly key: string
  readonly primary: CanvasAudioAsset
  readonly takeA: CanvasAudioAsset
  readonly takeB?: CanvasAudioAsset
  readonly isDualTake: boolean
}

/**
 * Aligns a BGM track's climax timestamp with the video's climax offset:
 * start_offset_ms = clamp(bgm.climax_ms - video_climax_offset_ms, 0, max(0, bgm.duration_ms - video_total_ms))
 */
export function computeBgmClimaxStartOffsetMs(
  bgmDurationMs: number,
  bgmClimaxMs: number,
  videoTotalMs: number,
  videoClimaxOffsetMs: number,
): number {
  const safeDur = Math.max(0, Math.round(bgmDurationMs || 0))
  const safeVideoTotal = Math.max(0, Math.round(videoTotalMs || 0))
  const maxOffset = Math.max(0, safeDur - safeVideoTotal)
  const raw = Math.round((bgmClimaxMs || 0) - (videoClimaxOffsetMs || 0))
  return Math.max(0, Math.min(maxOffset, raw))
}

/**
 * Snaps a target manual BGM in-point to the nearest local energy valley (musical breath / phrase boundary)
 * within [target - searchBeforeMs, target + searchAfterMs] to avoid cutting mid-beat or mid-phrase.
 */
export function snapBgmStartToBreathDipMs(
  energyCurve: readonly number[] | undefined,
  bgmDurationMs: number,
  targetStartMs: number,
  maxStartOffsetMs: number,
  searchBeforeMs = 5000,
  searchAfterMs = 5000,
): number {
  const safeMax = Math.max(0, Math.round(maxStartOffsetMs || 0))
  const clampedTarget = Math.max(0, Math.min(safeMax, Math.round(targetStartMs || 0)))
  if (!energyCurve || energyCurve.length < 8 || bgmDurationMs <= 0 || safeMax <= 0) {
    return clampedTarget
  }
  const len = energyCurve.length
  const loMs = Math.max(0, clampedTarget - Math.max(0, searchBeforeMs))
  const hiMs = Math.min(safeMax, clampedTarget + Math.max(0, searchAfterMs))
  const loIdx = Math.max(0, Math.min(len - 1, Math.floor((loMs / bgmDurationMs) * len)))
  const hiIdx = Math.max(loIdx, Math.min(len - 1, Math.ceil((hiMs / bgmDurationMs) * len)))
  let bestIdx = loIdx
  let bestVal = Number.POSITIVE_INFINITY
  for (let i = loIdx; i <= hiIdx; i++) {
    const val = Number.isFinite(energyCurve[i]) ? energyCurve[i]! : 1
    if (val < bestVal) {
      bestVal = val
      bestIdx = i
    }
  }
  const snapped = Math.round(((bestIdx + 0.5) / len) * bgmDurationMs)
  return Math.max(0, Math.min(safeMax, snapped))
}

/**
 * Groups custom dual-take AI BGM assets (Take A + Take B sharing batch_id) into unified cards.
 */
export function groupBgmAssetsByBatch(assets: readonly CanvasAudioAsset[]): GroupedBgmAssetEntry[] {
  const byBatch = new Map<string, CanvasAudioAsset[]>()
  const order: Array<{ type: 'single'; asset: CanvasAudioAsset } | { type: 'batch'; batchId: string }> = []

  for (const asset of assets) {
    const batchId = asset.metadata?.batch_id?.trim()
    if (batchId && asset.source === 'ai_bgm_generated') {
      const existing = byBatch.get(batchId)
      if (existing) {
        existing.push(asset)
      } else {
        byBatch.set(batchId, [asset])
        order.push({ type: 'batch', batchId })
      }
    } else {
      order.push({ type: 'single', asset })
    }
  }

  const result: GroupedBgmAssetEntry[] = []
  for (const entry of order) {
    if (entry.type === 'single') {
      result.push({
        key: entry.asset.id,
        primary: entry.asset,
        takeA: entry.asset,
        isDualTake: false,
      })
      continue
    }
    const list = byBatch.get(entry.batchId) ?? []
    if (list.length === 0) continue
    const explicitA = list.find(a => a.metadata?.take_label?.toUpperCase() === 'A')
    const explicitB = list.find(a => a.metadata?.take_label?.toUpperCase() === 'B')
    const takeA = explicitA ?? list[0]!
    const takeB = explicitB ?? list.find(a => a.id !== takeA.id)
    result.push({
      key: `batch:${entry.batchId}`,
      primary: takeA,
      takeA,
      ...(takeB ? { takeB } : {}),
      isDualTake: Boolean(takeB),
    })
  }
  return result
}

export const audioStudioApi = {
  async catalog(signal?: AbortSignal): Promise<AudioStudioCatalog> {
    const { data } = await apiClient.get<AudioStudioCatalog>(`${base}/catalog`, sessionConfig(signal))
    return data
  },

  async quoteBGM(payload: AudioStudioBGMPayload, signal?: AbortSignal): Promise<AudioStudioBGMQuote> {
    const { data } = await apiClient.post<AudioStudioBGMQuote>(`${base}/bgm/quote`, payload, {
      ...sessionConfig(signal),
      timeout: 30_000,
    })
    return data
  },

  async submitBGM(payload: AudioStudioBGMPayload, signal?: AbortSignal): Promise<CanvasAudioAsset> {
    const { data } = await apiClient.post<CanvasAudioAsset>(`${base}/bgm`, payload, {
      ...sessionConfig(signal),
      timeout: 120_000,
    })
    return data
  },

  async listAssets(
    params?: { readonly board_id?: string; readonly kind?: CanvasAudioKind; readonly limit?: number },
    signal?: AbortSignal,
  ): Promise<readonly CanvasAudioAsset[]> {
    const { data } = await apiClient.get<{ readonly items?: readonly CanvasAudioAsset[] }>(`${base}/assets`, {
      ...sessionConfig(signal),
      params,
    })
    return Array.isArray(data?.items) ? data.items : []
  },

  async getAsset(id: string, signal?: AbortSignal): Promise<CanvasAudioAsset> {
    if (!isCanvasUuid(id)) throw new TypeError('无效的音频 ID')
    const { data } = await apiClient.get<CanvasAudioAsset>(`${base}/assets/${encodeURIComponent(id)}`, sessionConfig(signal))
    return data
  },

  async generateTTS(payload: AudioStudioTTSPayload, signal?: AbortSignal): Promise<CanvasAudioAsset> {
    const { data } = await apiClient.post<CanvasAudioAsset>(`${base}/tts`, payload, {
      ...sessionConfig(signal),
      timeout: 120_000,
    })
    return data
  },

  async uploadAudio(
    file: File,
    options?: { readonly kind?: 'bgm' | 'sfx' | 'upload'; readonly title?: string; readonly board_id?: string; readonly mood?: string },
    signal?: AbortSignal,
  ): Promise<CanvasAudioAsset> {
    const form = new FormData()
    form.append('file', file)
    if (options?.kind) form.append('kind', options.kind)
    if (options?.title) form.append('title', options.title)
    if (options?.board_id) form.append('board_id', options.board_id)
    if (options?.mood) form.append('mood', options.mood)
    const { data } = await apiClient.post<CanvasAudioAsset>(`${base}/upload`, form, {
      ...sessionConfig(signal),
      headers: { 'Content-Type': 'multipart/form-data' },
      timeout: 120_000,
    })
    return data
  },

  async fetchAssetBlob(id: string, signal?: AbortSignal): Promise<Blob> {
    if (!isCanvasUuid(id)) throw new TypeError('无效的音频 ID')
    const { data: blob } = await apiClient.get<Blob>(`${base}/assets/${encodeURIComponent(id)}/content`, {
      ...sessionConfig(signal),
      responseType: 'blob',
    })
    return blob
  },

  async fetchAssetBlobUrl(id: string, signal?: AbortSignal): Promise<string> {
    const blob = await this.fetchAssetBlob(id, signal)
    return URL.createObjectURL(blob)
  },

  async deleteAsset(id: string, signal?: AbortSignal): Promise<void> {
    if (!isCanvasUuid(id)) throw new TypeError('无效的音频 ID')
    await apiClient.delete(`${base}/assets/${encodeURIComponent(id)}`, sessionConfig(signal))
  },
}
