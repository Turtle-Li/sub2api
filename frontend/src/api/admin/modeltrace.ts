import { apiClient } from '../client'
import type { AccountPlatform, AccountType } from '@/types'

export interface ModelTraceRecord {
  detected_model: string
  detector?: 'lm-detector'
  probability: number
  probability_status?: 'reference_calibrated' | 'unavailable'
  latency_ms: number
  tested_at: string
  error?: string
  requests?: ModelTraceRequestRecord[]
  expected_model?: string
  match_status?: 'match' | 'mismatch' | 'inconclusive' | 'uncovered'
  mismatch_severity?: 'minor' | 'severe'
  account_paused?: boolean
  account_resumed?: boolean
  recovery_confirmations?: number
  recovery_confirm_target?: number
  notification_status?: 'sent' | 'failed' | 'cooldown' | 'disabled' | 'dry_run'
  action_error?: string
}

export interface ModelTraceAutoPauseState {
  active: boolean
  paused_at: string
  next_probe_at: string
  trigger_model: string
  expected_model: string
  detected_model: string
  severity?: string
  retry_count?: number
  recovery_confirmations?: number
  recovery_confirm_target?: number
  last_recovery_confirm_at?: string
}

export interface ModelTraceRequestRecord {
  id: string
  started_at: string
  endpoint?: string
  latency_ms: number
  first_token_ms?: number
  input_tokens: number
  output_tokens: number
  usage_reported: boolean
  error?: string
  valid_sample: boolean
}

export interface ModelTraceModelConfig {
  latest?: ModelTraceRecord
  history?: ModelTraceRecord[]
  task?: ModelTraceTask
}

export interface ModelTraceTask {
  id: string
  status: 'queued' | 'running' | 'completed' | 'failed'
  created_at: string
  updated_at: string
  error?: string
}

export interface ModelTraceMonitorItem {
  enabled?: boolean
  account_id: number
  account_name: string
  platform: AccountPlatform
  type: AccountType
  schedulable?: boolean
  last_run_at?: string
  auto_pause?: ModelTraceAutoPauseState
  models: Record<string, ModelTraceModelConfig>
}

export interface ModelTraceExternalModelState {
  reasoning_effort?: string
  latest?: ModelTraceRecord
  history?: ModelTraceRecord[]
  had_abnormal_alert?: boolean
}

export interface ModelTraceExternalMonitorItem {
  target_id: string
  account_label: string
  source_host?: string
  last_run_at?: string
  models: Record<string, ModelTraceExternalModelState>
}

export interface UpdateModelTraceConfigRequest {
  models?: string[]
  enabled?: boolean
}

export interface ModelTraceGlobalConfig {
  enabled: boolean
  probe_count: number
  interval_seconds: number
  reasoning_effort: string
  cron_expression: string
  notify_on_mismatch: boolean
  pause_on_mismatch: boolean
  auto_recover_paused_account: boolean
  auto_recovery_cooldown_hours: number
  notification_cooldown_minutes: number
  allowed_detections: Record<string, string[]>
}

export const modelTraceAPI = {
  async listMonitors(): Promise<ModelTraceMonitorItem[]> {
    const { data } = await apiClient.get<ModelTraceMonitorItem[]>('/admin/modeltrace/monitors')
    return data
  },
  async getGlobalConfig(): Promise<ModelTraceGlobalConfig> {
    const { data } = await apiClient.get<ModelTraceGlobalConfig>('/admin/modeltrace/global-config')
    return data
  },
  async updateGlobalConfig(cfg: ModelTraceGlobalConfig): Promise<{ success: boolean; config: ModelTraceGlobalConfig }> {
    const { data } = await apiClient.put<{ success: boolean; config: ModelTraceGlobalConfig }>('/admin/modeltrace/global-config', cfg)
    return data
  },
  async updateAccountConfig(accountId: number, reqData: UpdateModelTraceConfigRequest): Promise<void> {
    await apiClient.put(`/admin/modeltrace/accounts/${accountId}`, reqData)
  },
  async removeAccountMonitor(accountId: number): Promise<void> {
    await apiClient.delete(`/admin/modeltrace/accounts/${accountId}`)
  },
  async probeModel(accountId: number, modelId: string): Promise<ModelTraceTask> {
    const { data } = await apiClient.post<ModelTraceTask>(`/admin/modeltrace/accounts/${accountId}/models/run`, null, { params: { model: modelId } })
    return data
  },
  async listExternalMonitors(): Promise<ModelTraceExternalMonitorItem[]> {
    const { data } = await apiClient.get<{ monitors?: ModelTraceExternalMonitorItem[] }>('/admin/modeltrace/external/monitors')
    return Array.isArray(data?.monitors) ? data.monitors : []
  },
  async deleteExternalMonitor(targetId: string): Promise<void> {
    await apiClient.delete(`/admin/modeltrace/external/monitors/${encodeURIComponent(targetId)}`)
  },
}

export default modelTraceAPI
