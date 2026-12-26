import apiClient from '@/api/client'
import { useAuthStore } from '@/stores/auth'

export type VoiceEnrollScope = 'auto' | 'personal' | 'team'

export interface CustomVoiceSummaryModel {
  readonly id: string
  readonly name?: string
  readonly provider?: string
  readonly enrollment_price?: number
  readonly currency?: string
}

export interface CustomVoiceQuotaPool {
  readonly max: number
  readonly used: number
  readonly remaining: number
}

export interface CustomVoiceTeamQuota {
  readonly team_id: number
  readonly team_name: string
  readonly role: string
  readonly team_base_max?: number
  readonly team_max: number
  readonly team_used: number
  readonly team_reserved?: number
  readonly team_available: number
  readonly my_approved_grants?: number
  readonly can_enroll: boolean
}

export interface CustomVoiceSummary {
  readonly enabled?: boolean
  readonly default_model?: string
  readonly models?: readonly (string | CustomVoiceSummaryModel)[]
  readonly supported_models?: readonly (string | CustomVoiceSummaryModel)[]
  readonly enrollment_price?: number
  readonly currency?: string
  readonly max_voices?: number
  readonly used_voices?: number
  readonly remaining_voices?: number
  readonly personal?: CustomVoiceQuotaPool
  readonly personal_quota?: CustomVoiceQuotaPool
  readonly team?: CustomVoiceTeamQuota | null
  readonly team_quota?: CustomVoiceTeamQuota | null
}

export interface CustomVoiceEnrollBilling {
  readonly payer?: 'personal' | 'team' | string
  readonly sufficient?: boolean
  readonly funding_source?: string
  readonly fell_back_to_personal?: boolean
  readonly insufficient_code?: string
  readonly message?: string
}

export interface CustomVoiceEnrollQuote {
  readonly target_model: string
  readonly enrollment_price: number
  readonly estimated_cost: number
  readonly currency: string
  readonly used_voices: number
  readonly max_voices: number
  readonly requested_scope: VoiceEnrollScope
  readonly owner_scope: 'personal' | 'team' | string
  readonly personal_quota?: CustomVoiceQuotaPool
  readonly team_quota?: CustomVoiceTeamQuota | null
  readonly team_approved_grants?: number
  readonly funding_source?: string
  readonly bonus_balance_allowed?: boolean
  readonly dry_run?: boolean
  readonly billing?: CustomVoiceEnrollBilling
}

export interface CustomVoiceRecord {
  readonly id?: string
  readonly public_id?: string
  readonly voice_id?: string
  readonly name?: string
  readonly preferred_name?: string
  readonly description?: string
  readonly language?: string
  readonly provider?: string
  readonly target_model?: string
  readonly owner_scope?: 'personal' | 'team' | 'team_shared' | string
  readonly team_id?: number | null
  readonly created_at?: string
  readonly updated_at?: string
}

export function resolveCustomVoiceId(v: CustomVoiceRecord): string {
  return (v.public_id || v.voice_id || v.id || '').trim()
}

export function resolveCustomVoiceName(v: CustomVoiceRecord): string {
  return (v.preferred_name || v.name || resolveCustomVoiceId(v)).trim()
}

export function normalizeSummaryModels(summary: CustomVoiceSummary | null): readonly CustomVoiceSummaryModel[] {
  if (!summary) return []
  const raw = summary.models?.length ? summary.models : summary.supported_models ?? []
  const out: CustomVoiceSummaryModel[] = []
  const seen = new Set<string>()
  for (const item of raw) {
    if (typeof item === 'string') {
      const id = item.trim()
      if (!id || seen.has(id)) continue
      seen.add(id)
      out.push({
        id,
        name: id,
        enrollment_price: summary.enrollment_price,
        currency: summary.currency,
      })
    } else if (item && typeof item.id === 'string' && item.id.trim()) {
      const id = item.id.trim()
      if (seen.has(id)) continue
      seen.add(id)
      out.push({
        ...item,
        id,
        name: item.name || id,
        enrollment_price: item.enrollment_price ?? summary.enrollment_price,
        currency: item.currency || summary.currency,
      })
    }
  }
  if (out.length === 0 && summary.default_model?.trim()) {
    const id = summary.default_model.trim()
    out.push({
      id,
      name: id,
      enrollment_price: summary.enrollment_price,
      currency: summary.currency,
    })
  }
  return out
}

function sessionConfig(signal?: AbortSignal) {
  signal?.throwIfAborted()
  const auth = useAuthStore()
  if (!auth.isAuthenticated || !auth.user) {
    throw new DOMException('请先登录音频工作台。', 'AbortError')
  }
  return { signal, sessionUserId: auth.user.id }
}

export const customVoiceStudioApi = {
  async summary(signal?: AbortSignal): Promise<CustomVoiceSummary> {
    const { data } = await apiClient.get<CustomVoiceSummary>('/user/custom-voices/summary', sessionConfig(signal))
    return data
  },

  async list(signal?: AbortSignal): Promise<readonly CustomVoiceRecord[]> {
    const { data } = await apiClient.get<{ readonly items?: readonly CustomVoiceRecord[] }>('/user/custom-voices', sessionConfig(signal))
    return Array.isArray(data?.items) ? data.items : []
  },

  async quoteEnroll(
    payload: { readonly target_model: string; readonly scope?: VoiceEnrollScope },
    signal?: AbortSignal,
  ): Promise<CustomVoiceEnrollQuote> {
    const { data } = await apiClient.post<CustomVoiceEnrollQuote>('/user/custom-voices/enroll/quote', payload, {
      ...sessionConfig(signal),
      timeout: 30_000,
    })
    return data
  },

  async enroll(
    payload: {
      readonly file: File
      readonly target_model: string
      readonly preferred_name: string
      readonly language?: string
      readonly description?: string
      readonly scope?: VoiceEnrollScope
      readonly consent_confirmed: boolean
      readonly idempotency_key: string
    },
    signal?: AbortSignal,
  ): Promise<CustomVoiceRecord> {
    const form = new FormData()
    form.append('file', payload.file, payload.file.name || 'voice-sample.wav')
    form.append('target_model', payload.target_model)
    form.append('preferred_name', payload.preferred_name)
    if (payload.language) form.append('language', payload.language)
    if (payload.description) form.append('description', payload.description)
    if (payload.scope) form.append('scope', payload.scope)
    form.append('consent_confirmed', payload.consent_confirmed ? 'true' : 'false')
    form.append('request_id', payload.idempotency_key)
    const { data } = await apiClient.post<CustomVoiceRecord>('/user/custom-voices', form, {
      ...sessionConfig(signal),
      headers: {
        'Content-Type': 'multipart/form-data',
        'Idempotency-Key': payload.idempotency_key,
      },
      timeout: 120_000,
    })
    return data
  },

  async update(
    voiceId: string,
    payload: { readonly name?: string; readonly description?: string },
    signal?: AbortSignal,
  ): Promise<CustomVoiceRecord> {
    const { data } = await apiClient.patch<CustomVoiceRecord>(
      `/user/custom-voices/${encodeURIComponent(voiceId)}`,
      payload,
      sessionConfig(signal),
    )
    return data
  },

  async remove(voiceId: string, signal?: AbortSignal): Promise<{ readonly id: string; readonly deleted: boolean }> {
    const { data } = await apiClient.delete<{ readonly id: string; readonly deleted: boolean }>(
      `/user/custom-voices/${encodeURIComponent(voiceId)}`,
      sessionConfig(signal),
    )
    return data
  },
}

/**
 * Converts recorded browser audio Blob into standard 16-bit mono PCM WAV
 * so upstream voice enrollment engines accept microphone samples cleanly.
 */
export async function transcodeBlobToWavFile(blob: Blob, filename = 'mic-sample.wav'): Promise<File> {
  const AudioCtx = window.AudioContext || (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
  if (!AudioCtx) {
    return new File([blob], filename.replace(/\.wav$/i, '.webm'), { type: blob.type || 'audio/webm' })
  }
  const ctx = new AudioCtx()
  try {
    const arrayBuffer = await blob.arrayBuffer()
    const decoded = await ctx.decodeAudioData(arrayBuffer.slice(0))
    const targetRate = 24000
    const length = Math.max(1, Math.round(decoded.duration * targetRate))
    const offline = new OfflineAudioContext(1, length, targetRate)
    const src = offline.createBufferSource()
    src.buffer = decoded
    src.connect(offline.destination)
    src.start(0)
    const rendered = await offline.startRendering()
    const samples = rendered.getChannelData(0)
    const wavBuffer = encodeMonoPcm16Wav(samples, targetRate)
    return new File([wavBuffer], filename, { type: 'audio/wav' })
  } finally {
    await ctx.close().catch(() => {})
  }
}

function encodeMonoPcm16Wav(samples: Float32Array, sampleRate: number): ArrayBuffer {
  const dataSize = samples.length * 2
  const buffer = new ArrayBuffer(44 + dataSize)
  const view = new DataView(buffer)
  const writeStr = (offset: number, value: string) => {
    for (let i = 0; i < value.length; i++) view.setUint8(offset + i, value.charCodeAt(i))
  }
  writeStr(0, 'RIFF')
  view.setUint32(4, 36 + dataSize, true)
  writeStr(8, 'WAVE')
  writeStr(12, 'fmt ')
  view.setUint32(16, 16, true)
  view.setUint16(20, 1, true)
  view.setUint16(22, 1, true)
  view.setUint32(24, sampleRate, true)
  view.setUint32(28, sampleRate * 2, true)
  view.setUint16(32, 2, true)
  view.setUint16(34, 16, true)
  writeStr(36, 'data')
  view.setUint32(40, dataSize, true)
  let offset = 44
  for (let i = 0; i < samples.length; i++) {
    const clamped = Math.max(-1, Math.min(1, samples[i] || 0))
    view.setInt16(offset, clamped < 0 ? clamped * 0x8000 : clamped * 0x7fff, true)
    offset += 2
  }
  return buffer
}
