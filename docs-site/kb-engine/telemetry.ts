/**
 * AI 客服知识缺口脱敏与上报模块（Self-Evolution Gap Telemetry）
 *
 * 原则：
 * 1. 上报前强制剥离用户可能粘贴的 API Key、Bearer Token、手机号、邮箱与高熵密钥字符串；
 * 2. 仅上报真正需要人工/团队优化知识库的 3 类事件：
 *    - `unanswered_gap`: 命中产品锚点词，但知识库无匹配被迫转人工；
 *    - `low_confidence`: 知识库低置信度命中；
 *    - `thumbs_down`: 用户点「👎 没解决」反馈；
 * 3. 纯闲聊、写诗、Prompt 注入绝不上报，绝不骚扰管理员后台红点。
 */

export type SupportGapType = 'unanswered_gap' | 'low_confidence' | 'thumbs_down'

export interface SupportGapReport {
  kb_id: string
  gap_type: SupportGapType
  user_query: string
  assistant_reply?: string
  feedback_reason?: string
  retrieval_source?: 'weknora' | 'local'
  top_score?: number
  citations?: Array<{ title: string; section?: string; url: string }>
}

export interface GapIngestConfig {
  endpointUrl: string
  ingestToken: string
}

/**
 * 脱敏可能包含在用户提问或回答片段里的敏感信息（API Key / JWT / 邮箱 / 手机号）
 */
export function redactSensitiveText(input: string, maxLen = 600): string {
  const cleaned = (input || '')
    // OpenAI / Sub2 / WeKnora / Anthropic / GitHub / Stripe style keys
    .replace(/\b(sk|pk|rk|ghp|gho|xoxb|tm)-[A-Za-z0-9_-]{12,}\b/gi, '$1-***REDACTED***')
    // Authorization Bearer tokens
    .replace(/(Bearer\s+)[A-Za-z0-9._~+/-]{12,}/gi, '$1***REDACTED***')
    // JWT tokens
    .replace(/\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b/g, '***JWT_REDACTED***')
    // Emails
    .replace(/\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b/g, '***@***.***')
    // Mainland China mobile numbers
    .replace(/(?<!\d)1[3-9]\d{9}(?!\d)/g, '1**********')
    .trim()

  return cleaned.length > maxLen ? `${cleaned.slice(0, maxLen)}…` : cleaned
}

export function resolveGapIngestConfig(env?: {
  TTAPI_ORIGIN?: string
  TTAPI_SUPPORT_GAP_INGEST_URL?: string
  TTAPI_SUPPORT_GAP_INGEST_TOKEN?: string
}): GapIngestConfig | null {
  if (!env) return null
  const token = (env.TTAPI_SUPPORT_GAP_INGEST_TOKEN || '').trim()
  if (!token) return null
  const customUrl = (env.TTAPI_SUPPORT_GAP_INGEST_URL || '').trim()
  const origin = (env.TTAPI_ORIGIN || 'https://ttapi.cloud').replace(/\/+$/, '')
  return {
    endpointUrl: customUrl || `${origin}/api/v1/support/kb-gaps/ingest`,
    ingestToken: token,
  }
}

export async function reportSupportGap(
  report: SupportGapReport,
  config: GapIngestConfig | null,
  fetchImpl: typeof fetch = fetch
): Promise<boolean> {
  if (!config) return false

  const payload = {
    kb_id: (report.kb_id || 'ttapi').trim().slice(0, 64),
    gap_type: report.gap_type,
    user_query: redactSensitiveText(report.user_query, 500),
    assistant_reply: report.assistant_reply ? redactSensitiveText(report.assistant_reply, 1200) : '',
    feedback_reason: report.feedback_reason ? redactSensitiveText(report.feedback_reason, 200) : '',
    retrieval_source: report.retrieval_source || 'local',
    top_score: Number.isFinite(report.top_score) ? Number(report.top_score) : 0,
    citations: Array.isArray(report.citations) ? report.citations.slice(0, 4) : [],
  }

  if (!payload.user_query) return false

  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), 3500)
  try {
    const resp = await fetchImpl(config.endpointUrl, {
      method: 'POST',
      headers: {
        'content-type': 'application/json',
        'x-support-ingest-token': config.ingestToken,
      },
      body: JSON.stringify(payload),
      signal: controller.signal,
    })
    return resp.ok
  } catch {
    return false
  } finally {
    clearTimeout(timer)
  }
}
