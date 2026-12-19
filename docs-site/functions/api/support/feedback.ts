/**
 * Cloudflare Pages Function: POST /api/support/feedback
 *
 * 接收文档站 AI 客服抽屉的 👍 / 👎 反馈：
 * - 仅对 👎（未解决）且属于已注册知识库的反馈做敏感词脱敏后推送到 Sub2 后台「AI 客服审核」红点池；
 * - 校验 Origin 白名单与输入长度，防止恶意刷爆后台审核列表。
 */

import { DEFAULT_KB_REGISTRY } from '../../../kb-engine/registry.ts'
import { isAllowedRequestOrigin } from '../../../kb-engine/guardrails.ts'
import { isAllowedFetchSite } from '../../../kb-engine/anti-abuse.ts'
import { reportSupportGap, resolveGapIngestConfig } from '../../../kb-engine/telemetry.ts'

interface FeedbackEnv {
  TTAPI_ORIGIN?: string
  TTAPI_ALLOWED_ORIGINS?: string
  TTAPI_SUPPORT_GAP_INGEST_URL?: string
  TTAPI_SUPPORT_GAP_INGEST_TOKEN?: string
}

interface FeedbackBody {
  kb_id?: string
  rating?: 'up' | 'down'
  reason?: string
  user_query?: string
  assistant_reply?: string
  citations?: Array<{ title: string; section?: string; url: string }>
}

export const onRequestPost = async (context: {
  request: Request
  env: FeedbackEnv
}): Promise<Response> => {
  if (!isAllowedFetchSite(context.request)) {
    return new Response(JSON.stringify({ error: 'forbidden_fetch_site' }), {
      status: 403,
      headers: { 'content-type': 'application/json; charset=utf-8' },
    })
  }

  let body: FeedbackBody
  try {
    body = await context.request.json()
  } catch {
    return new Response(JSON.stringify({ error: 'invalid_json' }), {
      status: 400,
      headers: { 'content-type': 'application/json; charset=utf-8' },
    })
  }

  const profile = DEFAULT_KB_REGISTRY.get(body.kb_id)
  if (!profile) {
    return new Response(JSON.stringify({ error: 'unknown_kb' }), {
      status: 404,
      headers: { 'content-type': 'application/json; charset=utf-8' },
    })
  }

  if (!isAllowedRequestOrigin(context.request, context.env?.TTAPI_ALLOWED_ORIGINS, profile)) {
    return new Response(JSON.stringify({ error: 'forbidden_origin' }), {
      status: 403,
      headers: { 'content-type': 'application/json; charset=utf-8' },
    })
  }

  if (body.rating !== 'up' && body.rating !== 'down') {
    return new Response(JSON.stringify({ error: 'invalid_rating' }), {
      status: 400,
      headers: { 'content-type': 'application/json; charset=utf-8' },
    })
  }

  const userQuery = (body.user_query || '').trim().slice(0, 500)
  if (!userQuery) {
    return new Response(JSON.stringify({ error: 'empty_query' }), {
      status: 400,
      headers: { 'content-type': 'application/json; charset=utf-8' },
    })
  }

  let reported = false
  if (body.rating === 'down') {
    const ingestCfg = resolveGapIngestConfig(context.env)
    reported = await reportSupportGap(
      {
        kb_id: profile.kbId,
        gap_type: 'thumbs_down',
        user_query: userQuery,
        assistant_reply: (body.assistant_reply || '').slice(0, 1200),
        feedback_reason: (body.reason || '用户标记未解决').slice(0, 200),
        citations: Array.isArray(body.citations) ? body.citations.slice(0, 4) : [],
      },
      ingestCfg
    )
  }

  return new Response(
    JSON.stringify({
      ok: true,
      rating: body.rating,
      queued_for_review: reported,
    }),
    {
      status: 200,
      headers: { 'content-type': 'application/json; charset=utf-8', 'cache-control': 'no-store' },
    }
  )
}
