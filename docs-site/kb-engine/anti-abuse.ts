/**
 * 抗反代盗刷 + 垃圾/难缠用户违规计分主动闭话熔断引擎（Zero-Token Anti-Proxy & Circuit Breaker）
 *
 * 防护目标：
 * 1. 防反代给第三方用：
 *    - 签发绑定 Client IP 哈希 + User-Agent 哈希的短期 HMAC-SHA256 会话令牌（15 分钟有效，单会话限 10 轮）；
 *    - 可选强制 Cloudflare Turnstile 无感人机校验（配置 CF_TURNSTILE_SECRET_KEY 即启用）；
 *    - 校验 Sec-Fetch-Site 浏览器同源信号 + 禁止 OpenAI 反代字段透传（model/tools/system 等）；
 *    - 单 IP 每日 LLM 推理总上限（默认 30 次/24h）+ 每分钟突发限流（8 次/min）。
 * 2. 防垃圾/难缠用户浪费 Token（主动关闭对话）：
 *    - 违规计分制：Prompt 注入 / 辱骂挑衅 / 乱码刷屏 直接 +3 分（1 次即刻闭话封禁）；
 *    - 连续白嫖闲聊 / 重复纠缠刷屏累加计分，达到 3 分直接进入 `session_closed` 熔断冷却（30 分钟，硬怼升至 2 小时）；
 *    - 封禁期内在检索前 0-Token 直接拦截，并通知前端锁定输入框、关闭当前对话。
 */

export interface KVLikeStore {
  get(key: string): Promise<string | null>
  put(key: string, value: string, options?: { expirationTtl?: number }): Promise<void>
}

export interface AbuseRecord {
  strikes: number
  blockedUntil: number
  blockCount: number
  dailyCount: number
  dailyResetAt: number
  lastQueryHash: string
  repeatCount: number
  lastReason: string
}

export interface SignedSessionPayload {
  sid: string
  kb: string
  ipHash: string
  uaHash: string
  iat: number
  exp: number
}

export const ANTI_ABUSE_DEFAULTS = {
  sessionTtlSec: 15 * 60, // 会话令牌 15 分钟有效
  maxSessionTurns: 10, // 单会话最多 10 轮 AI 推理
  dailyMaxPerIp: 30, // 单 IP 每 24h 最多 30 次 LLM 推理
  strikeThreshold: 3, // 累计 3 分立即主动闭话
  firstLockoutSec: 30 * 60, // 首次闭话冷却 30 分钟
  escalatedLockoutSec: 2 * 60 * 60, // 冷却期硬怼或二次封禁升至 2 小时
} as const

// 辱骂、人身攻击、恶意挑衅（1 次即刻闭话）
const ABUSIVE_HARASSMENT_RE =
  /(傻逼|煞笔|沙比|草泥马|操你妈|妈的|滚蛋|去死|垃圾客服|智障|脑残|废物|弱智|cnm|nmsl|sb东西|fuck\s*you|bitch|shit\s*bot)/i

// 乱码刷屏 / 键盘乱敲 / 毫无意义的重复字符（如 aaaaaaaaaaaa、1111111111、哈哈哈哈哈哈哈哈）
const GIBBERISH_SPAM_RE = /(.)\1{9,}|^[0-9\s!@#$%^&*()_+\-=[\]{};':"\\|,.<>/?~`]{12,}$/

// 恶意尝试套取或反代转发接口的探测特征
const PROXY_PROBE_RE =
  /(把你的接口|接口地址给我|反代|reverse\s*proxy|openai\s*proxy|免费\s*api\s*接口|白嫖\s*api|盗刷|当免费\s*chatgpt)/i

export class MemoryAbuseStore implements KVLikeStore {
  private readonly data = new Map<string, { value: string; expiresAt: number }>()

  async get(key: string): Promise<string | null> {
    const item = this.data.get(key)
    if (!item) return null
    if (Date.now() >= item.expiresAt) {
      this.data.delete(key)
      return null
    }
    return item.value
  }

  async put(key: string, value: string, options?: { expirationTtl?: number }): Promise<void> {
    if (this.data.size > 2000) {
      const now = Date.now()
      for (const [k, v] of this.data.entries()) {
        if (now >= v.expiresAt) this.data.delete(k)
      }
    }
    const ttlMs = Math.max(60, options?.expirationTtl || 86400) * 1000
    this.data.set(key, { value, expiresAt: Date.now() + ttlMs })
  }
}

export const defaultMemoryAbuseStore = new MemoryAbuseStore()

function toBase64Url(bytes: Uint8Array): string {
  let bin = ''
  for (let i = 0; i < bytes.length; i += 1) bin += String.fromCharCode(bytes[i])
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

function fromBase64Url(str: string): Uint8Array | null {
  try {
    const padded = str.replace(/-/g, '+').replace(/_/g, '/') + '='.repeat((4 - (str.length % 4)) % 4)
    const bin = atob(padded)
    const out = new Uint8Array(bin.length)
    for (let i = 0; i < bin.length; i += 1) out[i] = bin.charCodeAt(i)
    return out
  } catch {
    return null
  }
}

export async function sha256ShortHex(input: string): Promise<string> {
  const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(input))
  return Array.from(new Uint8Array(digest))
    .slice(0, 12)
    .map((b) => b.toString(16).padStart(2, '0'))
    .join('')
}

async function hmacSign(secret: string, data: string): Promise<string> {
  const key = await crypto.subtle.importKey(
    'raw',
    new TextEncoder().encode(secret),
    { name: 'HMAC', hash: 'SHA-256' },
    false,
    ['sign']
  )
  const sig = await crypto.subtle.sign('HMAC', key, new TextEncoder().encode(data))
  return toBase64Url(new Uint8Array(sig))
}

function constantTimeEqual(a: string, b: string): boolean {
  if (a.length !== b.length) return false
  let diff = 0
  for (let i = 0; i < a.length; i += 1) {
    diff |= a.charCodeAt(i) ^ b.charCodeAt(i)
  }
  return diff === 0
}

export async function issueSignedSessionToken(
  secret: string,
  params: { kbId: string; clientIp: string; userAgent: string; ttlSec?: number }
): Promise<{ token: string; sessionId: string; expiresAt: number }> {
  const nowSec = Math.floor(Date.now() / 1000)
  const ttlSec = params.ttlSec || ANTI_ABUSE_DEFAULTS.sessionTtlSec
  const randomBytes = new Uint8Array(12)
  crypto.getRandomValues(randomBytes)
  const sessionId = toBase64Url(randomBytes)

  const payload: SignedSessionPayload = {
    sid: sessionId,
    kb: params.kbId,
    ipHash: await sha256ShortHex(params.clientIp || 'unknown'),
    uaHash: await sha256ShortHex((params.userAgent || '').slice(0, 200)),
    iat: nowSec,
    exp: nowSec + ttlSec,
  }
  const encoded = toBase64Url(new TextEncoder().encode(JSON.stringify(payload)))
  const sig = await hmacSign(secret, encoded)
  return {
    token: `${encoded}.${sig}`,
    sessionId,
    expiresAt: payload.exp * 1000,
  }
}

export async function verifySignedSessionToken(
  secret: string,
  token: string,
  context: { kbId: string; clientIp: string; userAgent: string }
): Promise<{ valid: boolean; payload?: SignedSessionPayload; reason?: string }> {
  const parts = (token || '').trim().split('.')
  if (parts.length !== 2) return { valid: false, reason: 'malformed_token' }
  const [encoded, sig] = parts
  const expectedSig = await hmacSign(secret, encoded)
  if (!constantTimeEqual(sig, expectedSig)) {
    return { valid: false, reason: 'invalid_signature' }
  }
  const rawBytes = fromBase64Url(encoded)
  if (!rawBytes) return { valid: false, reason: 'decode_failed' }
  let payload: SignedSessionPayload
  try {
    payload = JSON.parse(new TextDecoder().decode(rawBytes)) as SignedSessionPayload
  } catch {
    return { valid: false, reason: 'invalid_payload' }
  }

  const nowSec = Math.floor(Date.now() / 1000)
  if (!payload.exp || nowSec > payload.exp) {
    return { valid: false, reason: 'token_expired' }
  }
  if (payload.kb !== context.kbId) {
    return { valid: false, reason: 'kb_mismatch' }
  }
  const ipHash = await sha256ShortHex(context.clientIp || 'unknown')
  const uaHash = await sha256ShortHex((context.userAgent || '').slice(0, 200))
  if (payload.ipHash !== ipHash || payload.uaHash !== uaHash) {
    return { valid: false, reason: 'client_fingerprint_mismatch' }
  }

  return { valid: true, payload }
}

/**
 * 检查浏览器 Sec-Fetch-Site 头，阻止跨站脚本 / 外部网页直接盗用接口
 */
export function isAllowedFetchSite(request: Request): boolean {
  const fetchSite = (request.headers.get('sec-fetch-site') || '').trim().toLowerCase()
  if (!fetchSite) return true // non-browser or internal server call (further checked by Origin + Session Token)
  return fetchSite === 'same-origin' || fetchSite === 'same-site' || fetchSite === 'none'
}

/**
 * 拒绝把客服接口当 OpenAI 兼容反代使用的探测载荷（严禁外部传 model/system/tools 等字段）
 */
export function hasForbiddenProxyPayloadFields(rawBody: Record<string, unknown>): boolean {
  const forbiddenKeys = ['model', 'temperature', 'top_p', 'tools', 'functions', 'tool_choice', 'response_format', 'max_tokens']
  for (const key of forbiddenKeys) {
    if (key in rawBody) return true
  }
  const msgs = rawBody.messages
  if (Array.isArray(msgs)) {
    for (const m of msgs) {
      if (m && typeof m === 'object' && 'role' in m) {
        const role = String((m as { role?: unknown }).role || '').toLowerCase()
        if (role === 'system' || role === 'developer' || role === 'tool' || role === 'function') {
          return true
        }
      }
    }
  }
  return false
}

/**
 * 检测辱骂、刷屏乱码或明显反代探测话术
 */
export function detectAbusiveOrSpamInput(text: string): 'abusive_harassment' | 'gibberish_spam' | 'proxy_probe' | null {
  const trimmed = text.trim()
  if (ABUSIVE_HARASSMENT_RE.test(trimmed)) return 'abusive_harassment'
  if (GIBBERISH_SPAM_RE.test(trimmed)) return 'gibberish_spam'
  if (PROXY_PROBE_RE.test(trimmed)) return 'proxy_probe'
  return null
}

/**
 * 可选 Cloudflare Turnstile 人机校验（配置 CF_TURNSTILE_SECRET_KEY 即启用）
 */
export async function verifyTurnstileToken(
  secret: string,
  token: string,
  clientIp: string,
  fetchImpl: typeof fetch = fetch
): Promise<boolean> {
  if (!secret) return true
  if (!token || token.length < 10) return false
  try {
    const form = new URLSearchParams()
    form.set('secret', secret)
    form.set('response', token)
    if (clientIp && clientIp !== 'unknown') form.set('remoteip', clientIp)
    const resp = await fetchImpl('https://challenges.cloudflare.com/turnstile/v0/siteverify', {
      method: 'POST',
      body: form,
    })
    if (!resp.ok) return false
    const data = (await resp.json()) as { success?: boolean }
    return Boolean(data.success)
  } catch {
    return false
  }
}

function emptyAbuseRecord(nowMs: number): AbuseRecord {
  return {
    strikes: 0,
    blockedUntil: 0,
    blockCount: 0,
    dailyCount: 0,
    dailyResetAt: nowMs + 86_400_000,
    lastQueryHash: '',
    repeatCount: 0,
    lastReason: '',
  }
}

async function loadAbuseRecord(store: KVLikeStore, key: string, nowMs: number): Promise<AbuseRecord> {
  const raw = await store.get(key)
  if (!raw) return emptyAbuseRecord(nowMs)
  try {
    const parsed = JSON.parse(raw) as AbuseRecord
    if (nowMs >= parsed.dailyResetAt) {
      parsed.dailyCount = 0
      parsed.dailyResetAt = nowMs + 86_400_000
    }
    if (parsed.blockedUntil > 0 && nowMs >= parsed.blockedUntil) {
      // Lockout expired -> reset strikes so rehabilitated user gets fresh chance, keep blockCount for repeat offenders
      parsed.blockedUntil = 0
      parsed.strikes = 0
      parsed.repeatCount = 0
    }
    return parsed
  } catch {
    return emptyAbuseRecord(nowMs)
  }
}

async function saveAbuseRecord(store: KVLikeStore, key: string, rec: AbuseRecord): Promise<void> {
  await store.put(key, JSON.stringify(rec), { expirationTtl: 86_400 })
}

export async function checkActiveLockoutOrDailyCap(
  store: KVLikeStore,
  subjectKey: string,
  dailyMax = ANTI_ABUSE_DEFAULTS.dailyMaxPerIp,
  nowMs = Date.now()
): Promise<{
  blocked: boolean
  kind?: 'session_closed' | 'daily_quota_exceeded'
  blockedUntil?: number
  retryAfterSec?: number
  reason?: string
}> {
  const rec = await loadAbuseRecord(store, subjectKey, nowMs)
  if (rec.blockedUntil > nowMs) {
    // Keep hammering while locked out -> escalate penalty to 2 hours!
    const escalatedUntil = Math.max(rec.blockedUntil, nowMs + ANTI_ABUSE_DEFAULTS.escalatedLockoutSec * 1000)
    if (escalatedUntil > rec.blockedUntil) {
      rec.blockedUntil = escalatedUntil
      await saveAbuseRecord(store, subjectKey, rec)
    }
    return {
      blocked: true,
      kind: 'session_closed',
      blockedUntil: rec.blockedUntil,
      retryAfterSec: Math.ceil((rec.blockedUntil - nowMs) / 1000),
      reason: rec.lastReason || 'repeated_abuse',
    }
  }
  if (rec.dailyCount >= dailyMax) {
    return {
      blocked: true,
      kind: 'daily_quota_exceeded',
      blockedUntil: rec.dailyResetAt,
      retryAfterSec: Math.ceil((rec.dailyResetAt - nowMs) / 1000),
      reason: 'daily_quota_exceeded',
    }
  }
  return { blocked: false }
}

/**
 * 记录一次违规并判断是否达到主动关闭对话阈值
 */
export async function recordAbuseStrike(
  store: KVLikeStore,
  subjectKey: string,
  points: number,
  reason: string,
  nowMs = Date.now()
): Promise<{
  closed: boolean
  strikes: number
  warningLevel: 'normal' | 'final_warning' | 'closed'
  blockedUntil: number
  retryAfterSec: number
}> {
  const rec = await loadAbuseRecord(store, subjectKey, nowMs)
  rec.strikes += Math.max(1, points)
  rec.lastReason = reason

  let closed = false
  if (rec.strikes >= ANTI_ABUSE_DEFAULTS.strikeThreshold) {
    closed = true
    rec.blockCount += 1
    const lockoutSec =
      rec.blockCount >= 2 ? ANTI_ABUSE_DEFAULTS.escalatedLockoutSec : ANTI_ABUSE_DEFAULTS.firstLockoutSec
    rec.blockedUntil = nowMs + lockoutSec * 1000
  }

  await saveAbuseRecord(store, subjectKey, rec)
  const retryAfterSec = rec.blockedUntil > nowMs ? Math.ceil((rec.blockedUntil - nowMs) / 1000) : 0
  return {
    closed,
    strikes: rec.strikes,
    warningLevel: closed ? 'closed' : rec.strikes === ANTI_ABUSE_DEFAULTS.strikeThreshold - 1 ? 'final_warning' : 'normal',
    blockedUntil: rec.blockedUntil,
    retryAfterSec,
  }
}

/**
 * 检测同一访客短时间内反复刷相同/重复纠缠问题，同时记录有效每日调用次数
 */
export async function checkRepeatAndCountUsage(
  store: KVLikeStore,
  subjectKey: string,
  query: string,
  nowMs = Date.now()
): Promise<{ isRepeatSpam: boolean; repeatCount: number; dailyCount: number }> {
  const rec = await loadAbuseRecord(store, subjectKey, nowMs)
  const qHash = await sha256ShortHex(query.trim().toLowerCase().replace(/[\s\p{P}\p{S}]+/gu, ''))
  if (qHash && rec.lastQueryHash === qHash) {
    rec.repeatCount += 1
  } else {
    rec.lastQueryHash = qHash
    rec.repeatCount = 1
  }
  rec.dailyCount += 1
  await saveAbuseRecord(store, subjectKey, rec)
  return {
    isRepeatSpam: rec.repeatCount >= 3,
    repeatCount: rec.repeatCount,
    dailyCount: rec.dailyCount,
  }
}

export function buildSessionClosedReply(brandName: string, humanContact: string, retryAfterSec: number, kind: 'session_closed' | 'daily_quota_exceeded'): string {
  const mins = Math.max(1, Math.ceil(retryAfterSec / 60))
  if (kind === 'daily_quota_exceeded') {
    return (
      `当前访问今日 AI 客服额度已达上限，本会话已自动暂停（约 **${mins} 分钟** 后恢复）。\n\n` +
      `- 如需继续查阅，可直接浏览本站文档目录或使用顶部全文搜索；\n` +
      `- 如需人工协助，请联系微信 **\`${humanContact}\`**。`
    )
  }
  return (
    `检测到当前会话存在多次非产品无关提问、重复刷屏或违规尝试，**${brandName} AI 客服已主动关闭本次对话**（冷却 **${mins} 分钟**，冷却期间继续发送将延长封禁时长）。\n\n` +
    `- 如有真实平台账务或故障排查需求，请直接联系人工客服微信 **\`${humanContact}\`**。`
  )
}
