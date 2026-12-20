import type { RouteLocationRaw } from 'vue-router'
import type { PendingReminderItem, ReminderScope } from '@/api/reminders'

export type ActionableMessageCategory = 'team' | 'invoice' | 'support' | 'system'

export interface ActionableMessageEntry {
  id: string
  key: string
  scope: ReminderScope
  category: ActionableMessageCategory
  count: number
  title: string
  subtitle: string
  to: RouteLocationRaw
}

function buildTargetRoute(item: PendingReminderItem): RouteLocationRaw {
  const path = (item.target_path || '/dashboard').trim() || '/dashboard'
  const query: Record<string, string> = {}
  if (item.target_tab) {
    query.tab = item.target_tab
  }
  if (item.team_id && item.team_id > 0) {
    query.team_id = String(item.team_id)
  }
  return Object.keys(query).length > 0 ? { path, query } : path
}

/**
 * Maps backend PendingReminderItem buckets (from /api/v1/reminders/summary)
 * into user-facing actionable entries for the top-right Message Center.
 *
 * Adding a new backend reminder collector automatically surfaces here with a
 * safe fallback, and registering a dedicated case below gives it tailored copy.
 */
export function buildActionableMessages(
  items: readonly PendingReminderItem[] | null | undefined,
  isEnglish: boolean,
): ActionableMessageEntry[] {
  if (!Array.isArray(items) || items.length === 0) return []

  const entries: ActionableMessageEntry[] = []

  for (const item of items) {
    const count = Number(item?.count || 0)
    if (count <= 0) continue

    const id = `${item.key}:${item.team_id ?? item.target_path}`
    const to = buildTargetRoute(item)
    const teamName = item.team_name?.trim()

    switch (item.key) {
      case 'team_voice_quota_requests':
        entries.push({
          id,
          key: item.key,
          scope: item.scope,
          category: 'team',
          count,
          title: isEnglish
            ? teamName
              ? `Voice quota requests in ${teamName}`
              : 'Team voice quota requests'
            : teamName
              ? `团队「${teamName}」有语音额度申请`
              : '团队语音额度申请待审批',
          subtitle: isEnglish
            ? `${count} pending approval · Open Team Workspace`
            : `${count} 条待审批 · 点击前往团队工作区处理`,
          to,
        })
        break

      case 'admin_invoice_requests':
        entries.push({
          id,
          key: item.key,
          scope: item.scope,
          category: 'invoice',
          count,
          title: isEnglish ? 'Invoice requests awaiting review' : '用户发票申请待审核',
          subtitle: isEnglish
            ? `${count} pending · Open Invoice Queue`
            : `${count} 条待处理 · 点击前往发票队列`,
          to,
        })
        break

      case 'admin_support_kb_gaps':
        entries.push({
          id,
          key: item.key,
          scope: item.scope,
          category: 'support',
          count,
          title: isEnglish ? 'AI support KB gaps awaiting review' : 'AI 客服知识库缺口待审核',
          subtitle: isEnglish
            ? `${count} unresolved items · Open Support Review`
            : `${count} 条待补充 · 点击前往客服审核`,
          to,
        })
        break

      case 'admin_team_voice_capacity_requests':
        entries.push({
          id,
          key: item.key,
          scope: item.scope,
          category: 'team',
          count,
          title: isEnglish
            ? 'Team voice quota expansion requests'
            : '团队声纹上限扩容申请待审批',
          subtitle: isEnglish
            ? `${count} pending · Open Team Management`
            : `${count} 条待审批 · 点击前往团队管理处理`,
          to,
        })
        break

      default:
        entries.push({
          id,
          key: item.key,
          scope: item.scope,
          category: item.scope === 'team' ? 'team' : 'system',
          count,
          title: isEnglish
            ? teamName
              ? `Pending items in ${teamName}`
              : 'Actionable reminders'
            : teamName
              ? `团队「${teamName}」有待处理事项`
              : '有新的待处理提醒',
          subtitle: isEnglish
            ? `${count} pending · Click to open`
            : `${count} 项待处理 · 点击前往查看`,
          to,
        })
        break
    }
  }

  return entries
}
