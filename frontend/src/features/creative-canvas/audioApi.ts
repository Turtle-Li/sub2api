import apiClient from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import { isCanvasUuid } from './document'

export type CanvasAudioKind = 'tts' | 'bgm' | 'sfx' | 'upload'
export type CanvasAudioSource = 'tts_generated' | 'preset_library' | 'user_upload' | 'ai_bgm_generated'
export type CanvasAudioStatus = 'pending' | 'processing' | 'completed' | 'failed'

export interface CanvasAudioMetadata {
  readonly model?: string
  readonly voice_id?: string
  readonly voice_name?: string
  readonly speed?: number
  readonly text?: string
  readonly prompt?: string
  readonly mood?: string
  readonly instrumental?: boolean
  readonly node_id?: string
  readonly billable_chars?: number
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
  readonly provider: string
  readonly group_id?: number
  readonly group_name?: string
  readonly platform?: string
  readonly price_per_1m_chars?: number
  readonly price_per_request?: number
  readonly currency?: string
  readonly supports_speed: boolean
  readonly supports_custom_voice: boolean
  readonly char_weight_mode?: 'qwen_han2' | 'unicode_rune'
}

export interface AudioStudioVoiceOption {
  readonly id: string
  readonly name: string
  readonly description?: string
  readonly gender?: string
  readonly language?: string
  readonly source: 'system' | 'custom'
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
  readonly models: readonly AudioStudioModel[]
  readonly system_voices: readonly AudioStudioVoiceOption[]
  readonly custom_voices: readonly AudioStudioVoiceOption[]
  readonly preset_bgm_tracks: readonly AudioStudioPresetTrack[]
  readonly bgm_models: readonly AudioStudioModel[]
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

export const audioStudioApi = {
  async catalog(signal?: AbortSignal): Promise<AudioStudioCatalog> {
    const { data } = await apiClient.get<AudioStudioCatalog>(`${base}/catalog`, sessionConfig(signal))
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

  async fetchAssetBlobUrl(id: string, signal?: AbortSignal): Promise<string> {
    if (!isCanvasUuid(id)) throw new TypeError('无效的音频 ID')
    const { data: blob } = await apiClient.get<Blob>(`${base}/assets/${encodeURIComponent(id)}/content`, {
      ...sessionConfig(signal),
      responseType: 'blob',
    })
    return URL.createObjectURL(blob)
  },

  async deleteAsset(id: string, signal?: AbortSignal): Promise<void> {
    if (!isCanvasUuid(id)) throw new TypeError('无效的音频 ID')
    await apiClient.delete(`${base}/assets/${encodeURIComponent(id)}`, sessionConfig(signal))
  },
}
