/**
 * Cloudflare Pages Function: GET /api/support/search?kb_id=ttapi&q=...&top_k=6
 *
 * 多知识库只读检索 API：
 * - 按 `kb_id` 严格隔离检索范围（未知 `kb_id` 直接 404，绝不串库）
 * - 若已配置该 `kb_id` 的 WeKnora 路由则优先走 WeKnora 真向量混合检索，否则（仅 `ttapi`）回退内置本地索引
 */

import kbBundle from '../../../kb-engine/generated/ttapi-kb.mjs'
import { HybridKBRetriever } from '../../../kb-engine/retriever.ts'
import { TTAPI_KB_PROFILE } from '../../../kb-engine/profiles/ttapi.ts'
import { DEFAULT_KB_REGISTRY, resolveWeKnoraRoute } from '../../../kb-engine/registry.ts'
import { queryWeKnoraHybridSearch } from '../../../kb-engine/weknora.ts'
import type { MultiKBWeKnoraEnv } from '../../../kb-engine/registry.ts'
import type { KBChunk, KBFaqItem } from '../../../kb-engine/types.ts'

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

export const onRequestGet = async (context: {
  request: Request
  env?: MultiKBWeKnoraEnv
}): Promise<Response> => {
  const url = new URL(context.request.url)
  const kbIdParam = url.searchParams.get('kb_id')
  const profile = DEFAULT_KB_REGISTRY.get(kbIdParam)

  if (!profile) {
    return new Response(
      JSON.stringify({
        error: 'unknown_kb',
        message: `未注册的知识库标识：${String(kbIdParam || '')}`,
      }),
      { status: 404, headers: { 'content-type': 'application/json; charset=utf-8' } }
    )
  }

  const q = (url.searchParams.get('q') || '').trim().slice(0, 300)
  const topK = Math.min(12, Math.max(1, Number(url.searchParams.get('top_k') || 6) || 6))

  if (!q) {
    return new Response(
      JSON.stringify({
        kb_id: profile.kbId,
        available_kbs: DEFAULT_KB_REGISTRY.listIds(),
        doc_count: profile.kbId === TTAPI_KB_PROFILE.kbId ? kbBundle.doc_count : null,
        chunk_count: profile.kbId === TTAPI_KB_PROFILE.kbId ? kbBundle.chunk_count : null,
        faq_count: profile.kbId === TTAPI_KB_PROFILE.kbId ? kbBundle.faq_count : null,
        hits: [],
      }),
      { headers: { 'content-type': 'application/json; charset=utf-8' } }
    )
  }

  const localRetriever = localRetrievers.get(profile.kbId) || null
  const liveIntents =
    profile.enableLiveContext && localRetriever ? localRetriever.detectLiveIntents(q) : []

  const route = resolveWeKnoraRoute(profile.kbId, context.env)
  let source: 'weknora' | 'local' = 'local'
  let result = null

  if (route) {
    result = await queryWeKnoraHybridSearch(q, route, profile, liveIntents, { matchCount: topK })
    if (result) source = 'weknora'
  }

  if (!result && localRetriever) {
    result = localRetriever.search(q, { topK })
    source = 'local'
  }

  return new Response(
    JSON.stringify({
      kb_id: profile.kbId,
      retrieval_source: source,
      query: result?.query || q,
      confidence: result?.confidence || 'low',
      top_score: result?.topScore || 0,
      live_intents: result?.liveIntents || [],
      hits: result?.hits || [],
    }),
    {
      headers: {
        'content-type': 'application/json; charset=utf-8',
        'cache-control': 'public, max-age=30, s-maxage=60',
      },
    }
  )
}
