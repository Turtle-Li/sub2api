/**
 * Tencent WeKnora 官方混合检索客户端适配器
 *
 * 对接接口：POST {WEKNORA_BASE_URL}/api/v1/knowledge-bases/{WEKNORA_KB_ID}/hybrid-search
 * 认证头：X-API-Key: sk-...（仅需 retrieve 只读权限 + KB 白名单）
 *
 * 自动解析 WeKnora 返回的向量+全文+Rerank 切片，并映射回 docs.ttapi.cloud 精确文档 URL。
 */

import type { KBProjectProfile, RetrievalHit, RetrievalResult } from './types'

export interface WeKnoraConfig {
  baseUrl: string
  apiKey: string
  knowledgeBaseId: string
  timeoutMs?: number
}

interface RawWeKnoraChunk {
  id?: string
  chunk_id?: string
  knowledge_id?: string
  knowledge_title?: string
  title?: string
  content?: string
  score?: number
  similarity?: number
  metadata?: Record<string, unknown>
}

function extractDocsUrlFromContent(
  content: string,
  metadata: Record<string, unknown> | undefined,
  profile: KBProjectProfile
): { url: string; route: string; category: string } {
  const metaUrl = typeof metadata?.source_url === 'string' ? metadata.source_url : ''
  const inlineMatch = /SOURCE_URL:\s*(https?:\/\/[^\s\n]+)/i.exec(content)
  const url = metaUrl || inlineMatch?.[1] || `${profile.docsOrigin}/guide/`
  const route = url.startsWith(profile.docsOrigin) ? url.slice(profile.docsOrigin.length) || '/' : '/guide/'
  const category =
    typeof metadata?.category === 'string'
      ? metadata.category
      : (/CATEGORY:\s*([^\n]+)/i.exec(content)?.[1]?.trim() || '官方文档')
  return { url, route, category }
}

function stripSyncHeader(content: string): string {
  return content
    .replace(/^SOURCE_URL:[^\n]*\n?/gim, '')
    .replace(/^CATEGORY:[^\n]*\n?/gim, '')
    .replace(/^MODULE:[^\n]*\n?/gim, '')
    .trim()
}

export async function queryWeKnoraHybridSearch(
  query: string,
  config: WeKnoraConfig,
  profile: KBProjectProfile,
  liveIntents: Array<'pricing' | 'status' | 'cli'>,
  options?: { matchCount?: number; fetchImpl?: typeof fetch }
): Promise<RetrievalResult | null> {
  const fetchImpl = options?.fetchImpl ?? fetch
  const matchCount = options?.matchCount ?? 6
  const base = config.baseUrl.replace(/\/+$/, '')
  const endpoint = `${base}/api/v1/knowledge-bases/${encodeURIComponent(config.knowledgeBaseId)}/hybrid-search`

  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), config.timeoutMs ?? 6000)

  try {
    const resp = await fetchImpl(endpoint, {
      method: 'POST',
      signal: controller.signal,
      headers: {
        'X-API-Key': config.apiKey,
        'Content-Type': 'application/json',
        Accept: 'application/json',
      },
      body: JSON.stringify({
        query_text: query,
        match_count: matchCount,
        knowledge_base_ids: [config.knowledgeBaseId],
      }),
    })

    if (!resp.ok) {
      return null
    }

    const payload: any = await resp.json()
    const rawList: RawWeKnoraChunk[] = Array.isArray(payload?.data)
      ? payload.data
      : Array.isArray(payload?.data?.results)
        ? payload.data.results
        : Array.isArray(payload?.results)
          ? payload.results
          : Array.isArray(payload?.chunks)
            ? payload.chunks
            : []

    const hits: RetrievalHit[] = rawList
      .filter((item) => typeof item?.content === 'string' && item.content.trim().length > 0)
      .slice(0, matchCount)
      .map((item, idx) => {
        const rawContent = item.content || ''
        const { url, route, category } = extractDocsUrlFromContent(rawContent, item.metadata, profile)
        const title = item.knowledge_title || item.title || 'TTAPI 官方文档'
        const score = Number(item.score ?? item.similarity ?? 0.5)
        return {
          kind: 'chunk',
          id: item.chunk_id || item.id || `weknora-${idx}`,
          title,
          section: title,
          category,
          module: typeof item.metadata?.module === 'string' ? item.metadata.module : 'kb',
          url,
          route,
          score: Number.isFinite(score) ? Number(score.toFixed(4)) : 0.5,
          content: stripSyncHeader(rawContent),
          matchedTerms: [],
        }
      })

    const topScore = hits[0]?.score ?? 0
    const confidence: 'high' | 'medium' | 'low' =
      topScore >= 0.62 ? 'high' : topScore >= 0.32 ? 'medium' : 'low'

    return {
      query,
      normalizedTokens: [],
      hits,
      topScore,
      confidence,
      liveIntents,
    }
  } catch {
    return null
  } finally {
    clearTimeout(timer)
  }
}
