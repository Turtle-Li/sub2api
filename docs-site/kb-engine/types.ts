/**
 * TTAPI Reusable Multi-KB Schema & Types (v1.0)
 *
 * 面向多项目复用的知识库标准契约：
 * 任意新项目只需产出 kb-chunks.json + kb-faq.json (+ 可选 kb-vectors.json)，
 * 即可直接接入同一套混合检索引擎、边缘 SSE 接口与前端客服抽屉。
 */

export interface KBChunk {
  chunk_id: string
  doc_id: string
  title: string
  section: string
  breadcrumb: string[]
  category: string
  module: string
  audience?: string
  keywords: string[]
  url: string
  route: string
  updated_at: string
  char_count: number
  content_hash: string
  content: string
}

export interface KBFaqItem {
  faq_id: string
  doc_id: string
  module: string
  category: string
  question: string
  answer: string
  keywords: string[]
  url: string
  updated_at: string
}

export interface KBChunksPayload {
  schema_version: string
  source: string
  generated_at: string
  doc_count: number
  chunk_count: number
  chunks: KBChunk[]
}

export interface KBFaqPayload {
  schema_version: string
  source: string
  generated_at: string
  faq_count: number
  items: KBFaqItem[]
}

export interface KBVectorPayload {
  schema_version: string
  model: string
  dimensions: number
  vectors: Record<string, number[]>
}

export interface KBGuardrailLimits {
  maxUserChars?: number
  maxHistoryMessages?: number
  maxOutputTokens?: number
  rateWindowMs?: number
  rateMaxPerMinute?: number
  minLocalRetrievalScore?: number
  minNoAnchorLocalScore?: number
  minRemoteRetrievalScore?: number
  minNoAnchorRemoteScore?: number
}

export interface KBGuardrailProfile {
  /** 本项目专属领域锚点正则（命中的提问放行检索，防止误杀合法业务问题） */
  domainAnchorPattern: RegExp
  /** 是否启用严格防白嫖通用闲聊拦截（对外公开客服 true；内部/私用库可设为 false） */
  strictOffTopicGuard?: boolean
  /** 项目额外的非业务白嫖拦截正则（可选） */
  extraOffTopicPattern?: RegExp
  /** 覆盖默认字数、频率与检索相关度阈值（可选） */
  limits?: KBGuardrailLimits
  /** 客服职责范围一句话描述（用于拒答与欢迎文案） */
  scopeSummary?: string
  /** 欢迎语中展示的可解答方向条目 */
  greetingBullets?: string[]
  /** 拒答通用自由问答时，可选引导的跳转地址（例如 TTAPI Playground；无则省略） */
  freeChatRedirectUrl?: string
  freeChatRedirectLabel?: string
  /** 该项目允许调用边缘接口的 Origin 白名单 */
  allowedOrigins?: string[]
}

export interface KBProjectProfile {
  kbId: string
  brandName: string
  docsOrigin: string
  humanSupportContact: string
  humanSupportGuidePath: string
  /** 是否允许拉取 TTAPI 线上实时目录/状态接口（非 TTAPI 项目默认 false，防串扰） */
  enableLiveContext?: boolean
  synonyms: Record<string, string[]>
  liveIntents: {
    pricing: RegExp
    status: RegExp
    cli: RegExp
  }
  guardrails: KBGuardrailProfile
}

export interface RetrievalHit {
  kind: 'faq' | 'chunk'
  id: string
  title: string
  section: string
  category: string
  module: string
  url: string
  route: string
  score: number
  content: string
  matchedTerms: string[]
}

export interface LiveContextBlock {
  source: 'catalog' | 'model-status' | 'cli-manifest'
  label: string
  summary: string
}

export interface RetrievalResult {
  query: string
  normalizedTokens: string[]
  hits: RetrievalHit[]
  topScore: number
  confidence: 'high' | 'medium' | 'low'
  liveIntents: Array<'pricing' | 'status' | 'cli'>
  exactFaqMatch?: boolean
}
