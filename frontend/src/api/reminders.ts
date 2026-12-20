import { apiClient } from './client'

export type ReminderScope = 'team' | 'admin' | 'user'

export interface PendingReminderItem {
  key: string
  scope: ReminderScope
  target_path: string
  target_tab?: string
  team_id?: number
  team_name?: string
  count: number
}

export interface TeamPendingReminderSummary {
  total: number
  pending_voice_requests: number
}

export interface PendingRemindersSummary {
  total: number
  items: PendingReminderItem[]
  by_path: Record<string, number>
  team: {
    total: number
    by_team_id: Record<string, TeamPendingReminderSummary>
  }
  admin: {
    total: number
    pending_invoice_requests: number
    pending_support_kb_gaps?: number
    pending_team_voice_capacity_requests?: number
  }
}

export const remindersAPI = {
  async getSummary(): Promise<PendingRemindersSummary> {
    const { data } = await apiClient.get<PendingRemindersSummary>('/reminders/summary')
    return data
  },
}
