import type { TeamRole } from '@/types/team'

export function isTeamManagerRole(role?: TeamRole | null): boolean {
  return role === 'owner' || role === 'admin' || role === 'site_admin'
}

export function isTeamOwnerRole(role?: TeamRole | null): boolean {
  return role === 'owner'
}

export function formatCredit(value?: number | null, digits = 2): string {
  const num = Number(value ?? 0)
  if (!Number.isFinite(num)) return '0.00'
  const abs = Math.abs(num)
  const resolvedDigits = abs > 0 && abs < 0.01 ? 4 : digits
  return num.toLocaleString(undefined, {
    minimumFractionDigits: resolvedDigits,
    maximumFractionDigits: Math.max(resolvedDigits, 4),
  })
}

export function formatTokens(value?: number | null): string {
  const num = Number(value ?? 0)
  if (!Number.isFinite(num) || num <= 0) return '0'
  if (num >= 1_000_000) return `${(num / 1_000_000).toFixed(2)}M`
  if (num >= 1_000) return `${(num / 1_000).toFixed(1)}K`
  return String(Math.round(num))
}

export function formatCacheHitRate(rate?: number | null): string {
  if (rate === null || rate === undefined || !Number.isFinite(rate)) {
    return '—'
  }
  return `${(rate * 100).toFixed(1)}%`
}

export function computeBudgetState(spent: number | undefined, cap: number | undefined, alertPct = 80) {
  const safeCap = Number(cap ?? 0)
  const safeSpent = Math.max(0, Number(spent ?? 0))
  if (safeCap <= 0) {
    return { hasCap: false, percent: 0, clampedPercent: 0, tone: 'neutral' as const }
  }
  const percent = (safeSpent / safeCap) * 100
  const clampedPercent = Math.min(100, Math.max(0, percent))
  const threshold = alertPct > 0 ? alertPct : 80
  if (percent >= 100) {
    return { hasCap: true, percent, clampedPercent, tone: 'danger' as const }
  }
  if (percent >= threshold) {
    return { hasCap: true, percent, clampedPercent, tone: 'warning' as const }
  }
  return { hasCap: true, percent, clampedPercent, tone: 'normal' as const }
}

export function extractTeamErrorMessage(err: unknown, fallback = '操作失败'): string {
  if (!err) return fallback
  if (typeof err === 'string') return err
  if (typeof err === 'object') {
    const anyErr = err as {
      message?: string
      reason?: string
      response?: { data?: { message?: string; reason?: string } }
    }
    const reason = anyErr.reason || anyErr.response?.data?.reason
    const msg = anyErr.message || anyErr.response?.data?.message
    if (reason === 'TEAM_EXPORT_BUSY') return '当前团队正在导出报表，请稍后重试。'
    if (reason === 'TEAM_EXPORT_TOO_LARGE') return '导出数据超过 50,000 行上限，请缩小时间范围后重试。'
    if (reason === 'TEAM_WORKSPACE_DISABLED') return '团队工作区尚未开启，请联系站长在后台启用。'
    if (reason === 'TEAM_IDEMPOTENCY_CONFLICT') return '请勿重复提交，刷新后重试。'
    if (reason === 'TEAM_DELETE_NOT_EMPTY') return '仅支持删除无其他成员、零余额且无账务/使用记录的空团队，非空团队请使用归档。'
    if (msg) return msg
  }
  return fallback
}

export function buildReportRange(preset: '7d' | '30d' | 'month'): { start_at: string; end_at: string } {
  const now = new Date()
  const end = new Date(now.getTime() + 60_000)
  if (preset === 'month') {
    const start = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), 1, 0, 0, 0))
    return { start_at: start.toISOString(), end_at: end.toISOString() }
  }
  const days = preset === '7d' ? 7 : 30
  const start = new Date(now.getTime() - days * 24 * 60 * 60 * 1000)
  return { start_at: start.toISOString(), end_at: end.toISOString() }
}

export function dateInputToRange(startDate: string, endDate: string): { start_at: string; end_at: string } {
  const start = new Date(`${startDate}T00:00:00Z`)
  const endBase = new Date(`${endDate}T00:00:00Z`)
  const end = new Date(endBase.getTime() + 24 * 60 * 60 * 1000)
  return { start_at: start.toISOString(), end_at: end.toISOString() }
}

export function generateIdempotencyKey(prefix = 'team'): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return `${prefix}-${crypto.randomUUID()}`
  }
  return `${prefix}-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`
}

export function buildInviteShareUrl(token: string): string {
  const origin = typeof window !== 'undefined' ? window.location.origin : ''
  // Put token in URL hash fragment so it is never sent in HTTP request path/query logs.
  return `${origin}/teams/join#token=${encodeURIComponent(token)}`
}

export function parseCsvTokens(raw: string): string[] {
  return raw
    .split(/[\n,;]+/)
    .map((s) => s.trim())
    .filter(Boolean)
}

export function triggerBlobDownload(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

export function formatDateTime(value?: string | null): string {
  if (!value) return '—'
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return value
  return d.toLocaleString()
}
