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
    if (reason === 'TEAM_CREATE_PERMISSION_REQUIRED') return '暂无创建团队权限，请联系管理员分配。'
    if (reason === 'TEAM_INVITATION_INVALID') return '邀请链接无效、已过期、名额已满，或当前登录邮箱与受邀邮箱不匹配。'
    if (reason === 'TEAM_SINGLE_MEMBERSHIP_ONLY') return '每个账号最多只能加入一个团队，请先退出当前团队后再创建或加入新团队。'
    if (reason === 'TEAM_IDEMPOTENCY_CONFLICT') return '请勿重复提交，刷新后重试。'
    if (reason === 'TEAM_DELETE_NOT_EMPTY') return '仅支持删除无其他成员、零余额且无账务/使用记录的空团队，非空团队请使用归档。'
    if (reason === 'TEAM_REDEEM_CODE_USE_WORKSPACE') return '这是企业团队兑换码（TM-），请前往「团队工作区」核销。'
    if (reason === 'TEAM_REDEEM_CODE_UNAVAILABLE') return '兑换码不存在、已失效或当前无权使用。'
    if (reason === 'TEAM_REDEEM_CODE_USED') return '该兑换码已被使用。'
    if (reason === 'TEAM_REDEEM_RATE_LIMITED') return '兑换尝试过于频繁，请稍后再试。'
    if (reason === 'TEAM_SUBSCRIPTION_NO_ACTIVE_CYCLE') return '当前团队暂无生效中的订阅周期，请先开通或续期席位订阅。'
    if (reason === 'TEAM_SUBSCRIPTION_CYCLE_CHANGED') return '团队当前订阅周期刚刚发生变化，请重新校验预览后再确认提交。'
    if (reason === 'TEAM_SEAT_ALREADY_ASSIGNED') return '该成员在当前周期已绑定其他席位，同一成员单期仅可持有 1 个席位。'
    if (reason === 'TEAM_SEAT_LIMIT_EXCEEDED') return '增购后总席位数超过上限（1000）。'
    if (reason === 'TEAM_SEAT_SUBSCRIPTION_DISABLED') return '站点尚未开启企业席位订阅写入开关，请联系站长开启。'
    if (reason === 'TEAM_RECHARGE_METHOD_UNSUPPORTED') return '当前环境不支持个人微信内授权支付，请改选支付宝或在桌面浏览器扫码支付。'
    if (reason === 'INVALID_RECHARGE_OPTION') return '请选择页面中可用的公开充值档位后重试。'
    if (reason === 'PAYMENT_DISABLED' || reason === 'BALANCE_PAYMENT_DISABLED') return '站点暂未开启在线余额充值。'
    if (reason === 'TEAM_WALLET_INSUFFICIENT') return '当前个人永久余额不足，请调整划转金额后重试。'
    if (reason === 'CANCEL_RATE_LIMITED') return '近期取消订单次数过多，请稍后再试。'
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

const PENDING_TEAM_INVITE_KEY = 'sub2_pending_team_invite'
const PENDING_TEAM_INVITE_TTL_MS = 30 * 60 * 1000

export function extractInviteTokenFromInput(raw: string): string {
  const trimmed = (raw || '').trim()
  if (!trimmed) return ''
  const hashMatch = trimmed.match(/[#&?]token=([^&#\s]+)/i)
  if (hashMatch?.[1]) {
    try {
      return decodeURIComponent(hashMatch[1]).trim()
    } catch {
      return hashMatch[1].trim()
    }
  }
  return trimmed
}

export function savePendingTeamInviteToken(token: string): void {
  if (typeof window === 'undefined' || !window.sessionStorage) return
  const normalized = extractInviteTokenFromInput(token)
  if (!normalized) return
  try {
    window.sessionStorage.setItem(
      PENDING_TEAM_INVITE_KEY,
      JSON.stringify({ token: normalized, savedAt: Date.now() })
    )
  } catch {
    // Ignore storage quota or private-mode failures.
  }
}

export function loadPendingTeamInviteToken(): string {
  if (typeof window === 'undefined' || !window.sessionStorage) return ''
  try {
    const raw = window.sessionStorage.getItem(PENDING_TEAM_INVITE_KEY)
    if (!raw) return ''
    const parsed = JSON.parse(raw) as { token?: unknown; savedAt?: unknown } | null
    const token = typeof parsed?.token === 'string' ? parsed.token.trim() : ''
    const savedAt = typeof parsed?.savedAt === 'number' ? parsed.savedAt : 0
    if (!token || !savedAt || Date.now() - savedAt > PENDING_TEAM_INVITE_TTL_MS) {
      window.sessionStorage.removeItem(PENDING_TEAM_INVITE_KEY)
      return ''
    }
    return token
  } catch {
    try {
      window.sessionStorage.removeItem(PENDING_TEAM_INVITE_KEY)
    } catch {
      // Ignore cleanup errors.
    }
    return ''
  }
}

export function clearPendingTeamInviteToken(): void {
  if (typeof window === 'undefined' || !window.sessionStorage) return
  try {
    window.sessionStorage.removeItem(PENDING_TEAM_INVITE_KEY)
  } catch {
    // Ignore storage errors.
  }
}

export function captureTeamInviteTokenFromLocation(hash?: string | null, queryToken?: unknown): string {
  const fromHash = hash ? extractInviteTokenFromInput(hash) : ''
  const rawQuery = Array.isArray(queryToken) ? queryToken[0] : queryToken
  const fromQuery = typeof rawQuery === 'string' ? extractInviteTokenFromInput(rawQuery) : ''
  const token = fromHash || fromQuery
  if (token) {
    savePendingTeamInviteToken(token)
  }
  return token
}

export function sanitizeInternalRedirectPath(path: unknown): string {
  if (typeof path !== 'string') return ''
  const trimmed = path.trim()
  if (!trimmed.startsWith('/') || trimmed.startsWith('//') || trimmed.startsWith('/\\')) {
    return ''
  }
  return trimmed
}

export function buildInviteShareUrl(token: string): string {
  const origin = typeof window !== 'undefined' ? window.location.origin : ''
  // Put token in URL hash fragment so it is never sent in HTTP request path/query logs.
  return `${origin}/teams/join#token=${encodeURIComponent(token)}`
}

export function buildInviteShareMessage(params: {
  teamName: string
  url: string
  expiresAt?: string
  maxUses?: number
  targetEmail?: string
  locale?: string
}): string {
  const isEn = (params.locale || '').toLowerCase().startsWith('en')
  const exp = params.expiresAt ? formatDateTime(params.expiresAt) : ''
  if (isEn) {
    const lines = [`You are invited to join team "${params.teamName}":`, params.url]
    if (params.targetEmail) {
      lines.push(`Restricted to email: ${params.targetEmail} (single-use)`)
    } else if ((params.maxUses ?? 1) === 1) {
      lines.push('Single-use invitation link')
    } else if (params.maxUses) {
      lines.push(`Up to ${params.maxUses} members can join with this link`)
    }
    if (exp && exp !== '—') {
      lines.push(`Valid until: ${exp}`)
    }
    return lines.join('\n')
  }
  const lines = [`邀请你加入团队「${params.teamName}」，点击链接登录或注册后即可加入：`, params.url]
  if (params.targetEmail) {
    lines.push(`仅限邮箱 ${params.targetEmail} 本人使用（单次有效）`)
  } else if ((params.maxUses ?? 1) === 1) {
    lines.push('单次有效，使用后自动失效')
  } else if (params.maxUses) {
    lines.push(`最多可供 ${params.maxUses} 位成员加入，满员后自动失效`)
  }
  if (exp && exp !== '—') {
    lines.push(`有效期至：${exp}`)
  }
  return lines.join('\n')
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

export function isEnterpriseTeamRedeemCode(raw?: string | null): boolean {
  return (raw || '').trim().toUpperCase().startsWith('TM-')
}

export function currencySymbol(currency?: string | null): string {
  const code = (currency || 'USD').trim().toUpperCase()
  if (code === 'CNY' || code === 'RMB') return '¥'
  if (code === 'EUR') return '€'
  return '$'
}

export function formatDecimalCredit(
  value?: string | number | null,
  currency?: string | null,
  digits = 2
): string {
  const num = Number(value ?? 0)
  const prefix = currency ? currencySymbol(currency) : ''
  if (!Number.isFinite(num)) return `${prefix}0.00`
  const abs = Math.abs(num)
  const resolvedDigits = abs > 0 && abs < 0.01 ? 4 : digits
  const formatted = num.toLocaleString(undefined, {
    minimumFractionDigits: resolvedDigits,
    maximumFractionDigits: Math.max(resolvedDigits, 4),
  })
  return `${prefix}${formatted}`
}

export function formatRemainingCountdown(expiresAt?: string | null, locale?: string): string {
  if (!expiresAt) return '—'
  const target = new Date(expiresAt).getTime()
  if (Number.isNaN(target)) return '—'
  const isEn = (locale || '').toLowerCase().startsWith('en')
  const diffMs = target - Date.now()
  if (diffMs <= 0) return isEn ? 'Expired' : '已到期'
  const totalMinutes = Math.floor(diffMs / 60_000)
  const days = Math.floor(totalMinutes / (24 * 60))
  const hours = Math.floor((totalMinutes % (24 * 60)) / 60)
  const minutes = totalMinutes % 60
  if (days > 0) return isEn ? `${days}d ${hours}h` : `${days}天 ${hours}小时`
  if (hours > 0) return isEn ? `${hours}h ${minutes}m` : `${hours}小时 ${minutes}分钟`
  return isEn ? `${Math.max(1, minutes)}m` : `${Math.max(1, minutes)}分钟`
}

export function roundRateMultiplier(value: number): number {
  return Math.round(value * 1_000_000) / 1_000_000
}

export function computeQuotaProgress(
  used?: string | number | null,
  reserved?: string | number | null,
  limit?: string | number | null
) {
  const safeLimit = Number(limit ?? 0)
  const safeUsed = Math.max(0, Number(used ?? 0))
  const safeReserved = Math.max(0, Number(reserved ?? 0))
  if (!Number.isFinite(safeLimit) || safeLimit <= 0) {
    return { usedPct: 0, reservedPct: 0, totalPct: 0, tone: 'neutral' as const }
  }
  const usedPct = Math.min(100, (safeUsed / safeLimit) * 100)
  const reservedPct = Math.min(100 - usedPct, (safeReserved / safeLimit) * 100)
  const totalPct = Math.min(100, ((safeUsed + safeReserved) / safeLimit) * 100)
  const tone = totalPct >= 100 ? ('danger' as const) : totalPct >= 80 ? ('warning' as const) : ('normal' as const)
  return { usedPct, reservedPct, totalPct, tone }
}

export const COMMON_BILLING_TIMEZONES = [
  'Asia/Shanghai',
  'UTC',
  'Asia/Hong_Kong',
  'Asia/Singapore',
  'Asia/Tokyo',
  'America/Los_Angeles',
  'America/New_York',
  'Europe/London',
] as const
