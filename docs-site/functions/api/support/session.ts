/**
 * Cloudflare Pages Function: POST /api/support/session
 *
 * 颁发短期防反代签名会话令牌（HMAC-SHA256，绑定 Client IP + UA 指纹 + KB ID，15 分钟有效）：
 * - 校验 Origin 白名单 + Sec-Fetch-Site 浏览器同源头；
 * - 若配置了 CF_TURNSTILE_SECRET_KEY，同步完成 Cloudflare Turnstile 人机校验；
 * - 若未配置 TTAPI_SUPPORT_SESSION_SECRET，平滑返回 session_required=false（本地静态预览零阻塞）。
 */

import { DEFAULT_KB_REGISTRY } from '../../../kb-engine/registry.ts'
import { isAllowedRequestOrigin } from '../../../kb-engine/guardrails.ts'
import {
  isAllowedFetchSite,
  issueSignedSessionToken,
  verifyTurnstileToken,
} from '../../../kb-engine/anti-abuse.ts'

interface SessionEnv {
  TTAPI_ALLOWED_ORIGINS?: string
  TTAPI_SUPPORT_SESSION_SECRET?: string
  CF_TURNSTILE_SECRET_KEY?: string
}

interface SessionRequestBody {
  kb_id?: string
  turnstile_token?: string
}

export const onRequestPost = async (context: {
  request: Request
  env: SessionEnv
}): Promise<Response> => {
  if (!isAllowedFetchSite(context.request)) {
    return new Response(
      JSON.stringify({ error: 'forbidden_fetch_site', message: '不允许的跨站调用。' }),
      { status: 403, headers: { 'content-type': 'application/json; charset=utf-8' } }
    )
  }

  let body: SessionRequestBody = {}
  try {
    body = await context.request.json()
  } catch {
    body = {}
  }

  const profile = DEFAULT_KB_REGISTRY.get(body.kb_id)
  if (!profile) {
    return new Response(
      JSON.stringify({ error: 'unknown_kb', message: '未知的知识库标识。' }),
      { status: 404, headers: { 'content-type': 'application/json; charset=utf-8' } }
    )
  }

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

  const turnstileSecret = (context.env?.CF_TURNSTILE_SECRET_KEY || '').trim()
  if (turnstileSecret) {
    const humanOk = await verifyTurnstileToken(turnstileSecret, body.turnstile_token || '', ip)
    if (!humanOk) {
      return new Response(
        JSON.stringify({ error: 'turnstile_failed', message: '安全人机验证未通过，请刷新页面重试。' }),
        { status: 403, headers: { 'content-type': 'application/json; charset=utf-8' } }
      )
    }
  }

  const secret = (context.env?.TTAPI_SUPPORT_SESSION_SECRET || '').trim()
  if (!secret) {
    return new Response(
      JSON.stringify({
        ok: true,
        kb_id: profile.kbId,
        session_required: false,
        session_token: '',
      }),
      { headers: { 'content-type': 'application/json; charset=utf-8', 'cache-control': 'no-store' } }
    )
  }

  const issued = await issueSignedSessionToken(secret, {
    kbId: profile.kbId,
    clientIp: ip,
    userAgent: ua,
  })

  return new Response(
    JSON.stringify({
      ok: true,
      kb_id: profile.kbId,
      session_required: true,
      session_token: issued.token,
      session_id: issued.sessionId,
      expires_at: issued.expiresAt,
    }),
    { headers: { 'content-type': 'application/json; charset=utf-8', 'cache-control': 'no-store' } }
  )
}
