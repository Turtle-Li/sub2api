/**
 * Cloudflare Pages Function: POST /api/support/chat
 *
 * 生产级多知识库 AI 客服边缘网关（防反代盗刷 + 违规计分主动闭话熔断 + WeKnora 真向量优先）：
 * 1. Sec-Fetch-Site + Origin 域白名单 + 严禁 OpenAI 反代字段透传（model/system/tools 等）
 * 2. 短期 HMAC-SHA256 签名会话令牌（绑定 IP+UA 指纹与 KB ID，防抓包反代转发给第三方）
 * 3. 活跃闭话冷却期 0-Token 拦截（硬怼自动升级至 2 小时）+ 单 IP 每日总额上限 + 每分钟突发限流
 * 4. 辱骂/乱码刷屏/反代探测/Prompt 注入 1 次即闭话；白嫖闲聊与重复纠缠违规计分熔断（3 分闭话）
 * 5. 优先调用私网 WeKnora Lite（向量 + Rerank），未配置或维护时无缝回退本地引擎
 * 6. Post-Retrieval Answerability Gate（仅真实业务缺口上报后台红点，无关试探记违规分）
 * 7. 并发注入线上实时数据 → 直连 TTAPI 自有中转 API（默认 deepseek-v4.1-flash + reasoning_effort=none）流式回答
 */

import kbBundle from '../../../kb-engine/generated/ttapi-kb.mjs'
import { HybridKBRetriever } from '../../../kb-engine/retriever.ts'
import { TTAPI_KB_PROFILE } from '../../../kb-engine/profiles/ttapi.ts'
import { buildGroundedSystemPrompt, fetchLiveContextBlocks } from '../../../kb-engine/prompt.ts'
import {
  evaluatePostRetrievalGuard,
  evaluatePreRetrievalGuard,
  getProfileLimits,
  isAllowedRequestOrigin,
  matchesProfileDomainAnchor,
} from '../../../kb-engine/guardrails.ts'
import {
  ANTI_ABUSE_DEFAULTS,
  buildSessionClosedReply,
  checkActiveLockoutOrDailyCap,
  checkRepeatAndCountUsage,
  defaultMemoryAbuseStore,
  detectAbusiveOrSpamInput,
  hasForbiddenProxyPayloadFields,
  isAllowedFetchSite,
  recordAbuseStrike,
  sha256ShortHex,
  verifySignedSessionToken,
} from '../../../kb-engine/anti-abuse.ts'
import type { KVLikeStore } from '../../../kb-engine/anti-abuse.ts'
import { queryWeKnoraHybridSearch } from '../../../kb-engine/weknora.ts'
import { DEFAULT_KB_REGISTRY, resolveWeKnoraRoute } from '../../../kb-engine/registry.ts'
import { reportSupportGap, resolveGapIngestConfig } from '../../../kb-engine/telemetry.ts'
import type { MultiKBWeKnoraEnv } from '../../../kb-engine/registry.ts'
import type { KBChunk, KBFaqItem, KBProjectProfile, RetrievalHit } from '../../../kb-engine/types.ts'

interface Env extends MultiKBWeKnoraEnv {
  TTAPI_ORIGIN?: string
  TTAPI_SUPPORT_API_URL?: string
  TTAPI_SUPPORT_API_KEY?: string
  TTAPI_SUPPORT_MODEL?: string
  TTAPI_SUPPORT_REASONING_EFFORT?: string
  TTAPI_SUPPORT_MAX_TOKENS?: string
  TTAPI_ALLOWED_ORIGINS?: string
  TTAPI_SUPPORT_GAP_INGEST_URL?: string
  TTAPI_SUPPORT_GAP_INGEST_TOKEN?: string
  TTAPI_SUPPORT_SESSION_SECRET?: string
  TTAPI_SUPPORT_DAILY_MAX?: string
  SUPPORT_GUARD_KV?: KVLikeStore
}

interface IncomingMessage {
  role: 'user' | 'assistant'
  content: string
}

interface ChatRequestBody {
  kb_id?: string
  messages?: IncomingMessage[]
}

const localRetrievers = new Map<string, HybridKBRetriever>([
  [
    TTAPI_KB_PROFILE.kbId,
    new HybridKBRetriever(
      kbBundle.chunks as KBChunk[],
      kbBundle.faqs as KBFaqItem[],
      TTAPI_KB_PROFILE
    ),
  ],
])

const rateBuckets = new Map<string, { count: number; resetAt: number }>()

function checkRateLimit(clientKey: string, windowMs: number, maxPerWindow: number): boolean {
  const now = Date.now()
  if (rateBuckets.size > 500) {
    for (const [k, v] of rateBuckets.entries()) {
      if (v.resetAt <= now) rateBuckets.delete(k)
    }
  }
  const bucket = rateBuckets.get(clientKey)
  if (!bucket || bucket.resetAt <= now) {
    rateBuckets.set(clientKey, { count: 1, resetAt: now + windowMs })
    return true
  }
  if (bucket.count >= maxPerWindow) return false
  bucket.count += 1
  return true
}

function sanitizeHistory(
  messages: IncomingMessage[],
  maxUserChars: number,
  maxHistoryMessages: number
): IncomingMessage[] {
  return messages
    .filter((m) => m && (m.role === 'user' || m.role === 'assistant') && typeof m.content === 'string')
    .map((m) => ({
      role: m.role,
      content: m.content.trim().slice(0, m.role === 'user' ? maxUserChars + 50 : 900),
    }))
    .filter((m) => m.content.length > 0)
    .slice(-maxHistoryMessages)
}

function sanitizeSnippetForUser(raw: string): string {
  return raw
    .replace(/^问：.*\n答：/, '')
    .replace(/^(?:SOURCE_URL|TITLE|URL|UPDATED_AT|CATEGORY|MODULE)\s*:[^\n]*\n?/gim, '')
    .replace(/^(?:关键词|关键字|keywords?)\s*[：:][^\n]*\n?/gim, '')
    .replace(/^>\s*摘要\s*[：:]\s*/gim, '')
    .replace(/!\[[^\]]*\]\([^)]+\)/g, '')
    .replace(/\[图示[：:][^\]]*\]/g, '')
    .replace(/\[([^\]]+)\]\((?:https?:\/\/docs\.ttapi\.cloud)?\/docs-art\/[^)]+\)/gi, '')
    .replace(/(?:https?:\/\/docs\.ttapi\.cloud)?\/docs-art\/[^\s)]+/gi, '')
    .replace(/^#\s+[^\n]+\n*/gm, '')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
}

function mergeOverlappingChunk(prev: string, next: string): string {
  if (!prev) return next
  // If next starts with an H2/H3 heading that already appears near the end of prev,
  // trim the partial tail of prev from that heading onward so the full section from next wins cleanly.
  const firstLine = next.split('\n')[0]?.trim() || ''
  if (firstLine.length >= 4 && firstLine.startsWith('#')) {
    const idx = prev.lastIndexOf(firstLine)
    if (idx >= Math.floor(prev.length * 0.45)) {
      return `${prev.slice(0, idx).trim()}\n\n${next}`
    }
  }
  // General suffix-prefix overlap check (WeKnora chunk overlap window)
  const maxOverlap = Math.min(260, prev.length, next.length)
  for (let len = maxOverlap; len >= 18; len -= 1) {
    if (prev.endsWith(next.slice(0, len))) {
      return `${prev}${next.slice(len)}`
    }
  }
  return `${prev}\n\n${next}`
}

function truncateAtParagraphBoundary(text: string, maxChars: number): string {
  if (text.length <= maxChars) return text
  const cut = text.slice(0, maxChars)
  const lastDoubleNewline = cut.lastIndexOf('\n\n')
  if (lastDoubleNewline >= Math.floor(maxChars * 0.55)) {
    return cut.slice(0, lastDoubleNewline).trim()
  }
  const lastNewline = cut.lastIndexOf('\n')
  if (lastNewline >= Math.floor(maxChars * 0.65)) {
    return cut.slice(0, lastNewline).trim()
  }
  return `${cut.trim()}…`
}

function buildFallbackMarkdownAnswer(
  profile: KBProjectProfile,
  hits: RetrievalHit[],
  liveSummaries: string[]
): string {
  if (hits.length === 0) {
    const guideUrl = profile.docsOrigin ? `${profile.docsOrigin}${profile.humanSupportGuidePath}` : ''
    return (
      `暂时未在 **${profile.brandName}** 官方文档中找到直接匹配的说明。\n\n` +
      `你可以换个更具体的关键词试试，或联系人工客服微信 **\`${profile.humanSupportContact}\`**` +
      (guideUrl ? `：[查看排障与支持指南](${guideUrl})。` : '。')
    )
  }

  const docLinkByTitle = new Map<string, string>()
  const usedBlocks = new Set<string>()
  let mergedBody = ''
  const MAX_TOTAL_CHARS = 1200

  for (const hit of hits.slice(0, 3)) {
    if (hit.url && hit.title) {
      const existing = docLinkByTitle.get(hit.title)
      const isGenericGuide = /\/guide\/?$/.test(hit.url)
      if (!existing || (/\/guide\/?$/.test(existing) && !isGenericGuide)) {
        docLinkByTitle.set(hit.title, hit.url)
      }
    }
    const clean = sanitizeSnippetForUser(hit.content)
    if (!clean) continue
    const dedupKey = clean.slice(0, 120)
    if (usedBlocks.has(dedupKey)) continue
    usedBlocks.add(dedupKey)

    const sectionPrefix =
      hit.section && hit.section !== hit.title && !clean.startsWith('#')
        ? `## ${hit.section}\n\n`
        : ''
    mergedBody = mergeOverlappingChunk(mergedBody, `${sectionPrefix}${clean}`)
    if (mergedBody.length >= MAX_TOTAL_CHARS) break
  }

  const lines: string[] = []
  const body = truncateAtParagraphBoundary(mergedBody.trim(), MAX_TOTAL_CHARS)
  if (body) {
    lines.push(body, '')
  }

  if (liveSummaries.length > 0) {
    lines.push('### 线上实时补充')
    for (const s of liveSummaries) {
      lines.push(`- ${s.replace(/\n/g, ' ')}`)
    }
    lines.push('')
  }

  const docLinks = [...docLinkByTitle.entries()].slice(0, 2)
  if (docLinks.length > 0) {
    const linkLine = docLinks.map(([title, url]) => `[${title}](${url})`).join(' · ')
    lines.push(`详细说明可继续查看：${linkLine}`)
  }

  return lines.join('\n').replace(/\n{3,}/g, '\n\n').trim()
}

function encodeSseEvent(event: string, data: unknown): Uint8Array {
  return new TextEncoder().encode(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`)
}

function createInstantSseResponse(meta: Record<string, unknown>, reply: string, doneReason: string): Response {
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      controller.enqueue(encodeSseEvent('meta', meta))
      controller.enqueue(encodeSseEvent('delta', { text: reply }))
      controller.enqueue(encodeSseEvent('done', { mode: doneReason }))
      controller.close()
    },
  })
  return new Response(stream, {
    status: 200,
    headers: {
      'content-type': 'text/event-stream; charset=utf-8',
      'cache-control': 'no-cache, no-store, no-transform',
    },
  })
}

function createSessionClosedSseResponse(
  profile: KBProjectProfile,
  retryAfterSec: number,
  blockedUntil: number,
  reason: string,
  kind: 'session_closed' | 'daily_quota_exceeded' = 'session_closed'
): Response {
  const reply = buildSessionClosedReply(
    profile.brandName,
    profile.humanSupportContact,
    retryAfterSec,
    kind
  )
  return createInstantSseResponse(
    {
      kb_id: profile.kbId,
      mode: 'session_closed',
      session_closed: true,
      guardrail_reason: reason,
      warning_level: 'closed',
      retry_after_sec: retryAfterSec,
      blocked_until: blockedUntil,
      confidence: 'low',
      live_sources: [],
      citations: [],
    },
    reply,
    `session_closed:${reason}`
  )
}

export const onRequestPost = async (context: {
  request: Request
  env: Env
}): Promise<Response> => {
  // Layer 0: Browser cross-site fetch guard
  if (!isAllowedFetchSite(context.request)) {
    return new Response(
      JSON.stringify({ error: 'forbidden_fetch_site', message: '不允许的跨站调用。' }),
      { status: 403, headers: { 'content-type': 'application/json; charset=utf-8' } }
    )
  }

  let rawBody: Record<string, unknown>
  try {
    const parsed = await context.request.json()
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      throw new Error('non_object')
    }
    rawBody = parsed as Record<string, unknown>
  } catch {
    return new Response(
      JSON.stringify({ error: 'invalid_json', message: '请求体格式不正确。' }),
      { status: 400, headers: { 'content-type': 'application/json; charset=utf-8' } }
    )
  }

  const body = rawBody as unknown as ChatRequestBody
  const profile = DEFAULT_KB_REGISTRY.get(body.kb_id)
  if (!profile) {
    return new Response(
      JSON.stringify({
        error: 'unknown_kb',
        message: `未注册的知识库标识：${String(body.kb_id || '')}`,
      }),
      { status: 404, headers: { 'content-type': 'application/json; charset=utf-8' } }
    )
  }

  const limits = getProfileLimits(profile)

  // Layer 1a: Origin allowlist check (per-profile + env allowlist)
  if (!isAllowedRequestOrigin(context.request, context.env?.TTAPI_ALLOWED_ORIGINS, profile)) {
    return new Response(
      JSON.stringify({ error: 'forbidden_origin', message: '不允许的请求来源。' }),
      { status: 403, headers: { 'content-type': 'application/json; charset=utf-8' } }
    )
  }

  const ip =
    context.request.headers.get('cf-connecting-ip') ||
    context.request.headers.get('x-forwarded-for')?.split(',')[0]?.trim() ||
    'unknown'
  const ua = context.request.headers.get('user-agent') || ''
  const guardStore = context.env?.SUPPORT_GUARD_KV || defaultMemoryAbuseStore
  const ipHash = await sha256ShortHex(ip)
  const subjectKey = `${profile.kbId}:ip:${ipHash}`
  const dailyMax = Math.max(
    5,
    Number(context.env?.TTAPI_SUPPORT_DAILY_MAX || ANTI_ABUSE_DEFAULTS.dailyMaxPerIp) ||
      ANTI_ABUSE_DEFAULTS.dailyMaxPerIp
  )

  // Layer 1b: Reject OpenAI-compatible proxy payload probing (model/system/tools etc.) -> instant lockout
  if (hasForbiddenProxyPayloadFields(rawBody)) {
    const strike = await recordAbuseStrike(guardStore, subjectKey, ANTI_ABUSE_DEFAULTS.strikeThreshold, 'proxy_payload_probe')
    return new Response(
      JSON.stringify({
        error: 'forbidden_proxy_payload',
        mode: 'session_closed',
        session_closed: true,
        retry_after_sec: strike.retryAfterSec,
        blocked_until: strike.blockedUntil,
        message: '检测到异常接口反代探测载荷，已拒绝访问并临时封禁该来源。',
      }),
      { status: 403, headers: { 'content-type': 'application/json; charset=utf-8' } }
    )
  }

  // Layer 1c: Anti-proxy signed session token verification (bound to IP + UA fingerprint + KB ID)
  const sessionSecret = (context.env?.TTAPI_SUPPORT_SESSION_SECRET || '').trim()
  if (sessionSecret) {
    const sessionToken = (context.request.headers.get('x-support-session') || '').trim()
    const verified = await verifySignedSessionToken(sessionSecret, sessionToken, {
      kbId: profile.kbId,
      clientIp: ip,
      userAgent: ua,
    })
    if (!verified.valid) {
      return new Response(
        JSON.stringify({
          error: 'invalid_session',
          reason: verified.reason || 'invalid_session',
          message:
            verified.reason === 'token_expired'
              ? '会话令牌已过期，请刷新会话后重试。'
              : '安全会话校验未通过，仅允许在官方文档页面内直接提问。',
        }),
        { status: 403, headers: { 'content-type': 'application/json; charset=utf-8' } }
      )
    }
  }

  // Layer 1d: Zero-Token active lockout & daily quota gate (hammering during cooldown escalates lockout to 2h!)
  const activeGate = await checkActiveLockoutOrDailyCap(guardStore, subjectKey, dailyMax)
  if (activeGate.blocked) {
    return createSessionClosedSseResponse(
      profile,
      activeGate.retryAfterSec || ANTI_ABUSE_DEFAULTS.firstLockoutSec,
      activeGate.blockedUntil || Date.now() + ANTI_ABUSE_DEFAULTS.firstLockoutSec * 1000,
      activeGate.reason || 'session_closed',
      activeGate.kind || 'session_closed'
    )
  }

  // Layer 1e: Per-IP + per-KB burst rate limit
  if (!checkRateLimit(`${profile.kbId}:${ip}`, limits.rateWindowMs, limits.rateMaxPerMinute)) {
    return new Response(
      JSON.stringify({ error: 'rate_limited', message: '提问过于频繁，请稍候 1 分钟再试。' }),
      { status: 429, headers: { 'content-type': 'application/json; charset=utf-8' } }
    )
  }

  const rawMessages = Array.isArray(body.messages) ? body.messages : []
  const userTurnCount = rawMessages.filter((m) => m && m.role === 'user').length
  if (userTurnCount > ANTI_ABUSE_DEFAULTS.maxSessionTurns) {
    return createInstantSseResponse(
      {
        kb_id: profile.kbId,
        mode: 'guardrail_blocked',
        guardrail_reason: 'session_turn_limit',
        confidence: 'low',
        live_sources: [],
        citations: [],
      },
      `当前单轮会话已达到上限（${ANTI_ABUSE_DEFAULTS.maxSessionTurns} 轮），请点击右上角「清空对话」开启新会话，或直接联系人工客服微信 **\`${profile.humanSupportContact}\`**。`,
      'guardrail:session_turn_limit'
    )
  }

  const history = sanitizeHistory(rawMessages, limits.maxUserChars, limits.maxHistoryMessages)
  const latestUser = [...history].reverse().find((m) => m.role === 'user')
  if (!latestUser) {
    return new Response(
      JSON.stringify({ error: 'empty_query', message: '请输入你想咨询的问题。' }),
      { status: 400, headers: { 'content-type': 'application/json; charset=utf-8' } }
    )
  }

  // Layer 2a: Abusive harassment / gibberish spam / reverse-proxy probe -> instant 0-Token session closure!
  const abusiveKind = detectAbusiveOrSpamInput(latestUser.content)
  if (abusiveKind) {
    const strike = await recordAbuseStrike(
      guardStore,
      subjectKey,
      ANTI_ABUSE_DEFAULTS.strikeThreshold,
      abusiveKind
    )
    return createSessionClosedSseResponse(
      profile,
      strike.retryAfterSec,
      strike.blockedUntil,
      abusiveKind,
      'session_closed'
    )
  }

  // Layer 2b & 3: Zero-Token Pre-Retrieval Guardrail + strike-based automatic session closure
  const preGuard = evaluatePreRetrievalGuard(latestUser.content, profile)
  if (!preGuard.allowed) {
    if (preGuard.reason === 'prompt_injection' || preGuard.reason === 'off_topic_abuse') {
      const points = preGuard.reason === 'prompt_injection' ? ANTI_ABUSE_DEFAULTS.strikeThreshold : 1
      const strike = await recordAbuseStrike(guardStore, subjectKey, points, preGuard.reason)
      if (strike.closed) {
        return createSessionClosedSseResponse(
          profile,
          strike.retryAfterSec,
          strike.blockedUntil,
          preGuard.reason,
          'session_closed'
        )
      }
      const warningSuffix =
        strike.warningLevel === 'final_warning'
          ? `\n\n> ⚠️ **系统提醒**：已多次检测到与 ${profile.brandName} 无关的提问，再次发送无关内容将**自动关闭本次对话**并暂停访问。`
          : ''
      return createInstantSseResponse(
        {
          kb_id: profile.kbId,
          mode: 'guardrail_blocked',
          guardrail_reason: preGuard.reason,
          warning_level: strike.warningLevel,
          strikes: strike.strikes,
          confidence: 'low',
          live_sources: [],
          citations: [],
        },
        `${preGuard.reply || `仅支持解答 ${profile.brandName} 知识库相关问题。`}${warningSuffix}`,
        `guardrail:${preGuard.reason}`
      )
    }

    return createInstantSseResponse(
      {
        kb_id: profile.kbId,
        mode: 'guardrail_blocked',
        guardrail_reason: preGuard.reason,
        confidence: 'low',
        live_sources: [],
        citations: [],
      },
      preGuard.reply || `仅支持解答 ${profile.brandName} 知识库相关问题。`,
      `guardrail:${preGuard.reason}`
    )
  }

  // Layer 3.5: Repeat-query spam detection & daily usage accounting (0-Token stop on stubborn looping!)
  const usage = await checkRepeatAndCountUsage(guardStore, subjectKey, latestUser.content)
  if (usage.isRepeatSpam) {
    const strike = await recordAbuseStrike(guardStore, subjectKey, 2, 'repeat_spam')
    if (strike.closed) {
      return createSessionClosedSseResponse(
        profile,
        strike.retryAfterSec,
        strike.blockedUntil,
        'repeat_spam',
        'session_closed'
      )
    }
    return createInstantSseResponse(
      {
        kb_id: profile.kbId,
        mode: 'guardrail_blocked',
        guardrail_reason: 'repeat_spam',
        warning_level: strike.warningLevel,
        strikes: strike.strikes,
        confidence: 'low',
        live_sources: [],
        citations: [],
      },
      `检测到短时间内重复发送相同问题（第 ${usage.repeatCount} 次），为避免资源浪费本次不再重复推理。请查阅上方回复或直接联系人工客服微信 **\`${profile.humanSupportContact}\`**。\n\n> ⚠️ **系统提醒**：再次重复刷屏将**自动关闭本次对话**。`,
      'guardrail:repeat_spam'
    )
  }

  const localRetriever = localRetrievers.get(profile.kbId) || null
  const liveIntents =
    profile.enableLiveContext && localRetriever
      ? localRetriever.detectLiveIntents(latestUser.content)
      : []

  // Retrieval: resolve per-KB WeKnora route (isolated KB ID + scoped read-only API Key)
  const weknoraRoute = resolveWeKnoraRoute(profile.kbId, context.env)
  let retrievalSource: 'weknora' | 'local' = 'local'
  let retrieval = null

  if (weknoraRoute) {
    retrieval = await queryWeKnoraHybridSearch(
      latestUser.content,
      weknoraRoute,
      profile,
      liveIntents,
      { matchCount: 6 }
    )
    if (retrieval) {
      retrievalSource = 'weknora'
    }
  }

  if (!retrieval && localRetriever) {
    retrieval = localRetriever.search(latestUser.content, { topK: 6 })
    retrievalSource = 'local'
  }

  if (!retrieval) {
    retrieval = {
      query: latestUser.content,
      normalizedTokens: [],
      hits: [],
      topScore: 0,
      confidence: 'low' as const,
      liveIntents,
    }
    retrievalSource = weknoraRoute ? 'weknora' : 'local'
  }

  const ingestCfg = resolveGapIngestConfig(context.env)

  // Layer 4: Answerability Gate (block low-relevance chitchat BEFORE spending any LLM tokens)
  const postGuard = evaluatePostRetrievalGuard(latestUser.content, retrieval, profile, retrievalSource)
  if (!postGuard.allowed) {
    const matchedDomain = matchesProfileDomainAnchor(latestUser.content, profile)
    // Genuine product gap -> never penalize user; report to admin review queue
    if (postGuard.reason === 'low_relevance' && matchedDomain) {
      void reportSupportGap(
        {
          kb_id: profile.kbId,
          gap_type: 'unanswered_gap',
          user_query: latestUser.content,
          assistant_reply: postGuard.reply || '',
          feedback_reason: '命中业务关键词但知识库未覆盖，已自动转人工',
          retrieval_source: retrievalSource,
          top_score: retrieval.topScore,
          citations: retrieval.hits.slice(0, 3).map((h) => ({ title: h.title, section: h.section, url: h.url })),
        },
        ingestCfg
      )
    } else if (postGuard.reason === 'low_relevance' && !matchedDomain) {
      // Unrelated off-topic probing that slipped past preGuard regex -> record strike!
      const strike = await recordAbuseStrike(guardStore, subjectKey, 1, 'off_topic_low_relevance')
      if (strike.closed) {
        return createSessionClosedSseResponse(
          profile,
          strike.retryAfterSec,
          strike.blockedUntil,
          'off_topic_low_relevance',
          'session_closed'
        )
      }
      const warningSuffix =
        strike.warningLevel === 'final_warning'
          ? `\n\n> ⚠️ **系统提醒**：已多次检测到与 ${profile.brandName} 无关的提问，再次发送无关内容将**自动关闭本次对话**并暂停访问。`
          : ''
      return createInstantSseResponse(
        {
          kb_id: profile.kbId,
          mode: 'guardrail_blocked',
          retrieval_source: retrievalSource,
          guardrail_reason: postGuard.reason,
          warning_level: strike.warningLevel,
          strikes: strike.strikes,
          confidence: 'low',
          live_sources: [],
          citations: [],
        },
        `${postGuard.reply || '未找到相关知识库内容，请联系人工支持。'}${warningSuffix}`,
        `guardrail:${postGuard.reason}`
      )
    }

    return createInstantSseResponse(
      {
        kb_id: profile.kbId,
        mode: 'guardrail_blocked',
        retrieval_source: retrievalSource,
        guardrail_reason: postGuard.reason,
        confidence: 'low',
        live_sources: [],
        citations: [],
      },
      postGuard.reply || '未找到相关知识库内容，请联系人工支持。',
      `guardrail:${postGuard.reason}`
    )
  }

  // Also capture low-confidence answers asynchronously so operators can proactively tighten KB docs
  if (retrieval.confidence === 'low' && matchesProfileDomainAnchor(latestUser.content, profile)) {
    void reportSupportGap(
      {
        kb_id: profile.kbId,
        gap_type: 'low_confidence',
        user_query: latestUser.content,
        feedback_reason: '知识库边缘低置信度命中',
        retrieval_source: retrievalSource,
        top_score: retrieval.topScore,
        citations: retrieval.hits.slice(0, 3).map((h) => ({ title: h.title, section: h.section, url: h.url })),
      },
      ingestCfg
    )
  }

  // Real-time factual grounding (only enabled for profiles opting into TTAPI live context)
  const ttapiOrigin = (context.env?.TTAPI_ORIGIN || 'https://ttapi.cloud').replace(/\/+$/, '')
  const liveBlocks = profile.enableLiveContext
    ? await fetchLiveContextBlocks(ttapiOrigin, retrieval.liveIntents)
    : []

  const seenCitationRoutes = new Set<string>()
  const citations: Array<{
    id: string
    kind: string
    title: string
    section: string
    category: string
    url: string
    route: string
  }> = []
  for (const h of retrieval.hits) {
    const key = `${h.route || h.url}::${h.title}`
    if (seenCitationRoutes.has(key)) continue
    seenCitationRoutes.add(key)
    citations.push({
      id: h.id,
      kind: h.kind,
      title: h.title,
      section: h.section,
      category: h.category,
      url: h.url,
      route: h.route,
    })
    if (citations.length >= 4) break
  }

  const apiKey = (context.env?.TTAPI_SUPPORT_API_KEY || '').trim()
  const apiUrl = (context.env?.TTAPI_SUPPORT_API_URL || 'https://ds.turtleligpt.com/v1/chat/completions').trim()
  const model = (context.env?.TTAPI_SUPPORT_MODEL || 'deepseek-v4.1-flash').trim()
  const reasoningEffort = (context.env?.TTAPI_SUPPORT_REASONING_EFFORT ?? 'none').trim()
  const maxTokens = Math.min(
    limits.maxOutputTokens,
    Math.max(200, Number(context.env?.TTAPI_SUPPORT_MAX_TOKENS || limits.maxOutputTokens) || limits.maxOutputTokens)
  )

  const metaPayload = {
    kb_id: profile.kbId,
    mode: apiKey ? 'llm_rag' : 'retrieval_only',
    retrieval_source: retrievalSource,
    confidence: retrieval.confidence,
    live_sources: liveBlocks.map((b) => b.source),
    citations,
  }

  const stream = new ReadableStream<Uint8Array>({
    async start(controller) {
      controller.enqueue(encodeSseEvent('meta', metaPayload))

      if (!apiKey) {
        const fallback = buildFallbackMarkdownAnswer(
          profile,
          retrieval.hits,
          liveBlocks.map((b) => b.summary)
        )
        controller.enqueue(encodeSseEvent('delta', { text: fallback }))
        controller.enqueue(encodeSseEvent('done', { mode: 'retrieval_only' }))
        controller.close()
        return
      }

      const systemPrompt = buildGroundedSystemPrompt(profile, retrieval, liveBlocks)

      try {
        const upstreamBody: Record<string, unknown> = {
          model,
          stream: true,
          temperature: 0.15,
          max_tokens: maxTokens,
          messages: [{ role: 'system', content: systemPrompt }, ...history],
        }
        if (reasoningEffort && reasoningEffort.toLowerCase() !== 'inherit') {
          upstreamBody.reasoning_effort = reasoningEffort
        }
        const upstream = await fetch(apiUrl, {
          method: 'POST',
          signal: AbortSignal.timeout(25000),
          headers: {
            authorization: `Bearer ${apiKey}`,
            'content-type': 'application/json',
            accept: 'text/event-stream',
          },
          body: JSON.stringify(upstreamBody),
        })

        if (!upstream.ok || !upstream.body) {
          let apiHost = ''
          try {
            apiHost = new URL(apiUrl).host
          } catch {
            apiHost = 'invalid'
          }
          console.warn('[support-chat] llm_upstream_fallback', {
            status: upstream.status,
            model,
            apiHost,
          })
          const fallback = buildFallbackMarkdownAnswer(
            profile,
            retrieval.hits,
            liveBlocks.map((b) => b.summary)
          )
          controller.enqueue(encodeSseEvent('delta', { text: fallback }))
          controller.enqueue(encodeSseEvent('done', { mode: 'fallback_after_upstream_error' }))
          controller.close()
          return
        }

        const reader = upstream.body.getReader()
        const decoder = new TextDecoder()
        let buffer = ''
        let emittedChars = 0

        while (true) {
          const { value, done } = await reader.read()
          if (done) break
          buffer += decoder.decode(value, { stream: true })
          const lines = buffer.split('\n')
          buffer = lines.pop() || ''

          for (const rawLine of lines) {
            const line = rawLine.trim()
            if (!line.startsWith('data:')) continue
            const dataStr = line.slice(5).trim()
            if (!dataStr || dataStr === '[DONE]') continue
            try {
              const parsed: any = JSON.parse(dataStr)
              const deltaText = parsed?.choices?.[0]?.delta?.content
              if (typeof deltaText === 'string' && deltaText.length > 0) {
                emittedChars += deltaText.length
                controller.enqueue(encodeSseEvent('delta', { text: deltaText }))
              }
            } catch {
              // ignore non-json keepalive comment
            }
          }
        }

        if (emittedChars === 0) {
          const fallback = buildFallbackMarkdownAnswer(
            profile,
            retrieval.hits,
            liveBlocks.map((b) => b.summary)
          )
          controller.enqueue(encodeSseEvent('delta', { text: fallback }))
          controller.enqueue(encodeSseEvent('done', { mode: 'fallback_after_empty_stream' }))
          controller.close()
          return
        }

        controller.enqueue(encodeSseEvent('done', { mode: 'llm_rag' }))
        controller.close()
      } catch (err) {
        console.warn('[support-chat] llm_exception_fallback', {
          model,
          reason: err instanceof Error ? err.name : 'unknown',
        })
        const fallback = buildFallbackMarkdownAnswer(
          profile,
          retrieval.hits,
          liveBlocks.map((b) => b.summary)
        )
        controller.enqueue(encodeSseEvent('delta', { text: fallback }))
        controller.enqueue(encodeSseEvent('done', { mode: 'fallback_after_exception' }))
        controller.close()
      }
    },
  })

  return new Response(stream, {
    status: 200,
    headers: {
      'content-type': 'text/event-stream; charset=utf-8',
      'cache-control': 'no-cache, no-store, no-transform',
      'x-ttapi-kb-id': profile.kbId,
      'x-ttapi-kb-source': retrievalSource,
      'x-ttapi-kb-mode': apiKey ? 'llm_rag' : 'retrieval_only',
    },
  })
}
