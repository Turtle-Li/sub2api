/**
 * Admin Internal Dispatch Monitor API
 * Read-only endpoints for 3-tier image upscale routing, BatchImage queues,
 * and internal node/credential probes. Never triggers Colab GPU wakeups.
 */

import { apiClient } from '../client'

export type DispatchTimeRange = '15m' | '1h' | '6h' | '24h' | '7d'

export interface OpsDispatchMiniLayer {
  enabled: boolean
  reachable: boolean
  comfy_up: boolean
  remote_status: string
  remote_queue_depth: number
  remote_concurrency: number
  local_in_flight: number
  local_max_concurrent: number
  local_queue_interactive: number
  local_queue_batch: number
  local_max_queue: number
  rtt_ms: number
  probe_error?: string
}

export interface OpsDispatchColabLayer {
  enabled: boolean
  reachable: boolean
  pool_state: string
  driver?: string
  active_worker?: string
  remote_in_flight: number
  remote_queue_depth: number
  idle_remaining_sec: number
  session_age_sec: number
  remote_cooldown_sec: number
  remote_total_completed: number
  remote_total_failed: number
  remote_last_error_code?: string
  local_in_flight: number
  local_max_concurrent: number
  local_waiting: number
  local_max_queue: number
  local_circuit_open: boolean
  local_circuit_remaining_sec: number
  consecutive_worker_errors: number
  prefer_for_batch: boolean
  rtt_ms: number
  probe_error?: string
}

export interface OpsDispatchAliyunLayer {
  enabled: boolean
  local_in_flight: number
  local_waiting: number
  calls_since_boot: number
  monthly_free_quota: number
}

export interface UpscaleLatencySummary {
  mini_p50_ms: number
  mini_p95_ms: number
  colab_p50_ms: number
  colab_p95_ms: number
  aliyun_p50_ms: number
  aliyun_p95_ms: number
}

export interface UpscaleMetricsStats {
  total_requests: number
  succeeded: number
  client_rejected_4xx: number
  failed_5xx: number
  by_layer: Record<string, number>
  by_scale: Record<string, number>
  routes: Record<string, number>
  colab_circuit_trips: number
  latency: UpscaleLatencySummary
}

export interface OpsDispatchBatchImageQueue {
  queued: number
  running: number
  indexing: number
  settling: number
  completed_in_range: number
  failed_in_range: number
  cancelled_in_range: number
  unsettled_hold_count: number
  items_succeeded_in_range: number
  items_failed_in_range: number
}

export interface OpsDispatchBatchProviderStat {
  provider: string
  jobs_total: number
  jobs_completed: number
  jobs_failed: number
  items_succeeded: number
  items_failed: number
  avg_duration_ms: number
  top_error_code?: string
}

export interface OpsDispatchBatchFailureItem {
  batch_id: string
  provider: string
  model: string
  image_size: string
  status: string
  item_count: number
  success_count: number
  fail_count: number
  error_code?: string
  updated_at: string
}

export interface OpsDispatchBatchImageSummary {
  available: boolean
  queue: OpsDispatchBatchImageQueue
  providers: OpsDispatchBatchProviderStat[]
  recent_failures: OpsDispatchBatchFailureItem[]
}

export interface OpsDispatchDependencyItem {
  key: string
  label: string
  status: 'ok' | 'degraded' | 'error' | 'disabled'
  detail?: string
  latency_ms?: number
}

export interface UpscaleDispatcherEMA {
  mini_2k_sec: number
  mini_4k_sec: number
  colab_boot_sec: number
  colab_warm_2k_sec: number
  colab_warm_4k_sec: number
}

export interface UpscaleMakespanDecision {
  at?: string
  action: string
  mini_makespan_sec: number
  hybrid_makespan_sec: number
  saving_sec: number
  mini_only_queued: number
  colab_only_queued: number
  flexible_queued: number
  mini_stalled: boolean
}

export interface UpscaleDispatcherSnapshot {
  enabled: boolean
  central_queue_depth: number
  central_queue_interactive: number
  central_queue_batch: number
  central_queue_requeue: number
  central_max_queue: number
  source_permits_in_use: number
  source_permits_max: number
  mini_in_flight: number
  mini_max_concurrent: number
  colab_in_flight: number
  colab_max_concurrent: number
  colab_warm_cached: boolean
  colab_warm_remaining_sec: number
  colab_prewarming: boolean
  prewarm_backoff_sec: number
  prewarm_triggers_total: number
  min_saving_sec: number
  ema: UpscaleDispatcherEMA
  last_decision: UpscaleMakespanDecision
}

export interface OpsDispatchOverview {
  generated_at: string
  range: DispatchTimeRange
  upscale: {
    mini: OpsDispatchMiniLayer
    colab: OpsDispatchColabLayer
    aliyun: OpsDispatchAliyunLayer
    stats: UpscaleMetricsStats
    dispatcher?: UpscaleDispatcherSnapshot
  }
  batch_image: OpsDispatchBatchImageSummary
  dependencies: OpsDispatchDependencyItem[]
}

export interface UpscaleDispatchEvent {
  id: string
  ts: string
  work_class: 'interactive' | 'batch' | string
  scale: number
  source_width: number
  source_height: number
  target_width: number
  target_height: number
  route_trace: string[]
  final_layer: 'mini' | 'colab' | 'aliyun' | 'none' | string
  status: 'ok' | 'client_error' | 'error' | string
  error_code?: string
  fallback: boolean
  total_ms: number
}

export interface OpsDispatchEventsResponse {
  generated_at: string
  upscale_events: UpscaleDispatchEvent[]
  batch_failures: OpsDispatchBatchFailureItem[]
}

export interface OpsDispatchEventsParams {
  domain?: 'all' | 'upscale' | 'batch_image'
  status?: 'all' | 'ok' | 'error' | 'client_error' | 'fallback'
  layer?: '' | 'mini' | 'colab' | 'aliyun'
  work_class?: '' | 'interactive' | 'batch'
  error_code?: string
  limit?: number
}

export const dispatchMonitorAPI = {
  async getOverview(range: DispatchTimeRange = '1h', signal?: AbortSignal): Promise<OpsDispatchOverview> {
    const { data } = await apiClient.get<OpsDispatchOverview>('/admin/ops/dispatch/overview', {
      params: { range },
      signal,
    })
    return data
  },

  async getEvents(params: OpsDispatchEventsParams = {}, signal?: AbortSignal): Promise<OpsDispatchEventsResponse> {
    const { data } = await apiClient.get<OpsDispatchEventsResponse>('/admin/ops/dispatch/events', {
      params,
      signal,
    })
    return data
  },
}

export default dispatchMonitorAPI
