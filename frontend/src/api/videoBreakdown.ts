import apiClient from './client'
import { getStoredUserID } from './tokenRefresh'

export type AdapterTier = 'native_av' | 'native_video_frames' | 'contact_sheet'
export type Detector = 'histogram' | 'content'
export type BreakdownStatus = 'queued' | 'preprocessing' | 'transcribing' | 'analyzing' | 'completed' | 'failed'
export interface BreakdownModel {
  id: string
  label: string
  driver: 'gemini_native' | 'openai_compat' | 'local_mlx'
  adapter_tier: AdapterTier
  supports_audio: boolean
  estimated_credits_per_min: number
  max_duration_seconds: number
  priority: number
  tags: string[]
  notes?: string
  available: boolean
}
export interface BreakdownCapabilities {
  enabled: boolean
  max_video_bytes: number
  max_duration_seconds: number
  daily_limit: number
  remaining_today: number
  job_ttl_minutes?: number
  use_media_tools_asr: boolean
  default_model: string
  models: BreakdownModel[]
}
export interface QuoteRequest { duration_seconds: number; model: string }
export interface BreakdownQuote {
  requested_model: string
  resolved_model_id: string
  resolved_label: string
  adapter_tier: string
  supports_audio: boolean
  estimated_credits_min: number
  estimated_credits_max: number
  estimated_seconds_hint: number
  remaining_today: number
}
export interface BreakdownUpload {
  file: File
  model: string
  idempotency_key: string
  detector: Detector
  transcribe: boolean
}
interface ShotRange { shot_id: number | string; start_ms: number; end_ms: number; duration_ms: number }
export interface BreakdownShot extends ShotRange {
  source_type: string
  shot_size: string
  camera_angle?: string
  camera_movement: string
  transition_in?: string
  transition_out: string
  subject_action: string
  lighting_color: string
  on_screen_text: string
  narration: string
  sfx_cue?: string
  clone_blueprint: {
    replaceable_slots: string[]
    first_frame_prompt: string
    video_prompt: string
    video_ref_recommended?: boolean
  }
}
export interface VideoBreakdownResult {
  schema_version: 'video_breakdown.v1'
  global_profile: {
    title?: string
    category: string
    hook_0_3s: string
    visual_style: string
    narrative_formula: string[]
    audio_summary?: string
  }
  shots: BreakdownShot[]
}
export interface BreakdownMarkdown {
  video_md: string
  timeline_md: string
  shot_markdowns: Record<string, string>
}
export interface VideoBreakdownJobSummary {
  job_id: string
  title?: string
  thumbnail_b64?: string
  shot_count?: number
  status: BreakdownStatus
  progress_pct: number
  requested_model: string
  resolved_provider_id: string
  source_meta: Record<string, unknown>
  created_at: string
  updated_at: string
}
export interface VideoBreakdownJob extends VideoBreakdownJobSummary, Partial<BreakdownMarkdown> {
  failover_trace?: { provider_id: string; reason: string }[]
  breakdown?: VideoBreakdownResult
  contact_sheet_b64?: string
  error_code?: string
  error_message?: string
}
export interface CloneRequest {
  style: 'faithful' | 'organic' | 'paid'
  target_product?: string
  target_character?: string
  target_character_card_id?: string
  brand_tone?: string
  preferred_video_model?: string
  use_source_video_ref?: boolean
}
export interface ClonePlan {
  job_id: string
  style: CloneRequest['style']
  summary: string
  character_card_id?: string
  character_name?: string
  character_voice_id?: string
  shots: (ShotRange & {
    recommended_model: string
    recommended_lane: string
    reference_strategy: string
    rewritten_first_frame_prompt: string
    rewritten_video_prompt: string
    rewritten_narration: string
    characters?: {
      character_id: string
      handle?: string
      name?: string
      voice_id?: string
    }[]
  })[]
}
export interface CanvasRequest { board_id?: string; title?: string; use_clone_plan?: boolean; clone_plan?: ClonePlan }
export interface CanvasReceipt { board_id: string; shot_count: number; created: boolean }

const base = '/video-breakdown'
function jobPath(id: string) {
  if (!id || id === '.' || id === '..') throw new TypeError('Invalid job ID')
  return `${base}/jobs/${encodeURIComponent(id)}`
}
function config(signal?: AbortSignal) {
  return { signal, sessionUserId: getStoredUserID() ?? undefined }
}

// The standard response interceptor normally unwraps the envelope already.
async function payload<T>(request: Promise<{ data: T | { code: number; message: string; data: T } }>): Promise<T> {
  const { data } = await request
  if (data && typeof data === 'object' && 'code' in data && 'data' in data) {
    if (data.code !== 0) throw new Error(data.message)
    return data.data
  }
  if (!data || typeof data !== 'object') throw new TypeError('Invalid video breakdown response')
  return data as T
}

export const videoBreakdownAPI = {
  capabilities: (signal?: AbortSignal) => payload<BreakdownCapabilities>(apiClient.get(`${base}/capabilities`, config(signal))),
  quote: (input: QuoteRequest, signal?: AbortSignal) => payload<BreakdownQuote>(apiClient.post(`${base}/quote`, input, config(signal))),
  createJob(input: BreakdownUpload, signal?: AbortSignal) {
    const body = new FormData()
    body.append('file', input.file)
    body.append('model', input.model)
    body.append('idempotency_key', input.idempotency_key)
    body.append('detector', input.detector)
    body.append('transcribe', String(input.transcribe))
    return payload<VideoBreakdownJob>(apiClient.post(`${base}/jobs`, body, {
      ...config(signal), headers: { 'Content-Type': 'multipart/form-data' }, timeout: 130_000, skipAuthReplay: true,
    }))
  },
  listJobs: (signal?: AbortSignal) => payload<{ items: VideoBreakdownJobSummary[] }>(apiClient.get(`${base}/jobs`, config(signal))),
  getJob: (id: string, signal?: AbortSignal) => payload<VideoBreakdownJob>(apiClient.get(jobPath(id), config(signal))),
  markdown: (id: string, signal?: AbortSignal) => payload<BreakdownMarkdown>(apiClient.get(`${jobPath(id)}/markdown`, config(signal))),
  clonePlan: (id: string, input: CloneRequest, signal?: AbortSignal) => payload<ClonePlan>(apiClient.post(
    `${jobPath(id)}/clone-plan`, input, { ...config(signal), skipAuthReplay: true, timeout: 130_000 },
  )),
  toCanvas: (id: string, input: CanvasRequest, signal?: AbortSignal) => payload<CanvasReceipt>(apiClient.post(
    `${jobPath(id)}/to-canvas`, input, { ...config(signal), skipAuthReplay: true },
  )),
}
