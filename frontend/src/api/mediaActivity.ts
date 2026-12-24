import { apiClient } from './client'

export interface MediaActivityMeta {
  image_count?: number
  resolution?: string
  aspect_ratio?: string
  has_reference_image?: boolean
  mode?: string
  duration_sec?: number
  billed_chars?: number
  voice_name?: string
  custom_voice?: boolean
  instrumental?: boolean | null
  style?: string
  personal_fallback?: boolean
}

export interface MediaActivityDigitalHumanAttempt {
  segment_index?: number
  provider?: string
  status?: string
  code?: string
  started_at?: string
  ended_at?: string
  duration_ms?: number
  gpu_name?: string
  worker_name?: string
  cold_start?: boolean
  external_job_id?: string
}

export interface MediaActivityDigitalHumanSegment {
  index: number
  state?: string
  provider?: string
  gpu_name?: string
  start_ms?: number
  end_ms?: number
}

export interface MediaActivityDigitalHumanDispatch {
  job_public_id?: string
  tier?: string
  model?: string
  seconds?: number
  resolution?: string
  size?: string
  input_kind?: string
  is_segmented?: boolean
  state?: string
  dispatch_stage?: string
  active_provider?: string
  final_provider?: string
  provider_label?: string
  external_job_id?: string
  review_reason?: string
  failure_code?: string
  gpu_name?: string
  gpu_pool_hint?: string
  gpu_confirmed?: boolean
  worker_name?: string
  cold_start?: boolean
  colab_live_stage?: string
  provider_started_at?: string
  elapsed_sec?: number
  total_elapsed_sec?: number
  estimated_sec?: number
  estimated_min_sec?: number
  estimated_max_sec?: number
  remaining_min_sec?: number
  remaining_max_sec?: number
  overdue?: boolean
  estimate_basis?: string
  fallback_trace?: MediaActivityDigitalHumanAttempt[]
  segments?: MediaActivityDigitalHumanSegment[]
}

export interface MediaActivityEntry {
  id: number
  created_at: string
  updated_at: string
  finished_at?: string | null
  user_id: number
  user_email?: string
  username?: string
  team_id?: number | null
  team_name?: string
  wallet_scope?: 'personal' | 'team'
  source: number
  source_label: 'cli' | 'web_studio' | 'canvas' | string
  operation: number
  operation_label: 'image' | 'video' | 'digital_human' | 'tts' | 'bgm' | 'voice_enroll' | 'director' | 'other' | string
  digital_human_dispatch?: MediaActivityDigitalHumanDispatch
  grant_id?: string
  device_name?: string
  operation_id?: string
  resource_id?: string
  model?: string
  status: number
  status_label: 'in_progress' | 'succeeded' | 'failed' | 'pending_reconcile' | 'review' | string
  http_status: number
  error_code?: string
  error_detail?: string
  user_error_hint?: string
  hold_amount?: number | null
  charged_amount?: number | null
  currency?: string
  refund_state: number
  refund_label: 'none' | 'partial' | 'full' | string
  duration_ms: number
  repeat_count: number
  meta?: MediaActivityMeta | null
}

export interface MediaActivityListResult {
  items: MediaActivityEntry[]
  next_cursor?: string
  has_more: boolean
}

export interface MediaActivityOpBreakdown {
  operation: number
  label: string
  total: number
  succeeded: number
  failed: number
  charged_sum: number
}

export interface MediaActivityErrorBucket {
  error_code: string
  count: number
}

export interface MediaActivityStats {
  total_requests: number
  succeeded_count: number
  failed_count: number
  in_progress_count: number
  review_count: number
  success_rate: number
  total_charged: number
  avg_duration_ms: number
  by_operation: MediaActivityOpBreakdown[]
  top_error_codes: MediaActivityErrorBucket[]
  degraded?: boolean
  from_rollup?: boolean
}

export interface MediaActivityQueryParams {
  start?: string
  end?: string
  user_id?: number
  team_id?: number
  wallet_scope?: 'personal' | 'team' | ''
  source?: string
  operation?: string
  status?: string
  failures_only?: boolean
  error_code?: string
  grant_id?: string
  resource_id?: string
  cursor?: string
  limit?: number
}

function cleanParams(params: MediaActivityQueryParams): Record<string, unknown> {
  const out: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== '') {
      out[k] = v
    }
  }
  return out
}

export const mediaActivityAPI = {
  async listAdmin(params: MediaActivityQueryParams, signal?: AbortSignal): Promise<MediaActivityListResult> {
    const { data } = await apiClient.get<MediaActivityListResult>('/admin/media-activity', {
      params: cleanParams(params),
      signal,
    })
    return data
  },

  async statsAdmin(params: MediaActivityQueryParams, signal?: AbortSignal): Promise<MediaActivityStats> {
    const { data } = await apiClient.get<MediaActivityStats>('/admin/media-activity/stats', {
      params: cleanParams(params),
      signal,
    })
    return data
  },

  async getAdminDetail(id: number, createdAt?: string): Promise<MediaActivityEntry> {
    const { data } = await apiClient.get<MediaActivityEntry>(`/admin/media-activity/${id}`, {
      params: createdAt ? { created_at: createdAt } : undefined,
    })
    return data
  },

  async listUser(params: MediaActivityQueryParams, signal?: AbortSignal): Promise<MediaActivityListResult> {
    const { data } = await apiClient.get<MediaActivityListResult>('/usage/media-activity', {
      params: cleanParams(params),
      signal,
    })
    return data
  },

  async statsUser(params: MediaActivityQueryParams, signal?: AbortSignal): Promise<MediaActivityStats> {
    const { data } = await apiClient.get<MediaActivityStats>('/usage/media-activity/stats', {
      params: cleanParams(params),
      signal,
    })
    return data
  },

  async fetchUserAudioBlob(assetId: string): Promise<Blob> {
    const { data } = await apiClient.get<Blob>(`/audio-studio/assets/${encodeURIComponent(assetId)}/content`, {
      responseType: 'blob',
    })
    return data
  },
}
