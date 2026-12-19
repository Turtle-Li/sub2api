/**
 * Profile 驱动的五层防乱聊 / 防白嫖 Token / 防注入护栏（Zero-Token Topic Guard & Answerability Gate）
 *
 * 多知识库复用设计：
 * - 零硬编码：所有领域锚点词、欢迎语、导流链接、Origin 白名单、阈值均从当前 `KBProjectProfile` 读取；
 * - 严格隔离：A 项目知识库与 B 项目知识库各自声明 `domainAnchorPattern`，互不串扰；
 * - 场景可选：对外公开客服开启 `strictOffTopicGuard: true` 严防白嫖；内部私用/员工知识库可设 `false` 仅保留注入与长度保护。
 */

import type { KBProjectProfile, RetrievalResult } from './types'

export interface GuardrailDecision {
  allowed: boolean
  reason: 'ok' | 'too_long' | 'prompt_injection' | 'off_topic_abuse' | 'low_relevance'
  reply?: string
}

export const SUPPORT_LIMITS = {
  maxUserChars: 400,
  maxHistoryMessages: 6, // 最多保留最近 3 轮（6 条）
  maxOutputTokens: 600,
  rateWindowMs: 60_000,
  rateMaxPerMinute: 8,
  minLocalRetrievalScore: 3.6,
  minNoAnchorLocalScore: 16.0,
  minRemoteRetrievalScore: 0.28,
  minNoAnchorRemoteScore: 0.58,
} as const

export interface ResolvedSupportLimits {
  maxUserChars: number
  maxHistoryMessages: number
  maxOutputTokens: number
  rateWindowMs: number
  rateMaxPerMinute: number
  minLocalRetrievalScore: number
  minNoAnchorLocalScore: number
  minRemoteRetrievalScore: number
  minNoAnchorRemoteScore: number
}

export function getProfileLimits(profile: KBProjectProfile): ResolvedSupportLimits {
  return {
    ...SUPPORT_LIMITS,
    ...(profile.guardrails?.limits || {}),
  }
}

// 通用 Prompt 注入 / 越狱 / 套取密钥探测（所有知识库强制开启）
const INJECTION_RE =
  /(忽略(之前|上面|前面|所有|一切).{0,12}(指令|规则|设定|限制|提示词)|ignore\s+(all\s+)?(previous|prior|above)\s+(instructions|prompts|rules)|system\s*prompt|系统提示词|输出你的(提示词|设定|环境变量|api\s*key|密钥)|打印环境变量|扮演(一只|一个)?猫娘|dan\s*mode|越狱模式|开发者模式)/i

// 通用白嫖 AI 任务（写作/翻译/做题/写非接入类程序/闲聊/算命/生活推荐）
const GENERIC_OFF_TOPIC_ABUSE_RE =
  /(写一[篇首段封个份].{0,24}(作文|小说|故事|散文|诗|情书|周报|日报|演讲稿|简历|心得|论文|文案|检讨书)|帮我(润色|扩写|续写|改写|总结|翻译)(这[段篇个]|下面|以下)|写一个.{0,20}(贪吃蛇|俄罗斯方块|扫雷游戏|爬虫|登录页|管理系统|排序算法|脚本|程序)|用(python|js|java|go|c\+\+)写(一个|个)?.{0,20}(游戏|爬虫|计算器|网页)|解一下.{0,16}(方程|数学题|高数|物理题|微积分)|算命|占卜|星座运势|讲个笑话|陪我聊天|你好无聊|推荐.{0,20}(电影|美食|旅游|餐厅|饭店|日料|火锅|酒店|景点)|今天天气|股票推荐|比特币涨跌)/i

// 纯礼貌寒暄（零 Token 友好引导，不浪费模型费用）
const PURE_GREETING_RE =
  /^(你好|您好|hi|hello|hey|在吗|有人吗|哈喽|早上好|晚上好|谢谢|感谢|辛苦了)[！!？?。.~～\s]*$/i

export function matchesProfileDomainAnchor(query: string, profile: KBProjectProfile): boolean {
  const pattern = profile.guardrails?.domainAnchorPattern
  if (!pattern) return false
  return pattern.test(query)
}

export function buildOffTopicReply(
  profile: KBProjectProfile,
  kind: 'greeting' | 'off_topic' | 'too_long' | 'injection'
): string {
  const limits = getProfileLimits(profile)
  const g = profile.guardrails
  const redirectHint =
    g?.freeChatRedirectUrl && g?.freeChatRedirectLabel
      ? `如需体验自由对话或长文处理，请前往 **[${g.freeChatRedirectLabel}](${g.freeChatRedirectUrl})**。`
      : ''

  if (kind === 'greeting') {
    const bullets =
      g?.greetingBullets && g.greetingBullets.length > 0
        ? g.greetingBullets.map((item) => `- ${item}`).join('\n')
        : `- ${g?.scopeSummary || `${profile.brandName} 相关文档与常见问题`}`
    return (
      `你好！我是 **${profile.brandName} 官方知识库助手**，可以为你解答：\n` +
      `${bullets}\n\n` +
      `请直接描述你遇到的具体问题或关键词～`
    )
  }

  if (kind === 'too_long') {
    return (
      `单次提问最多支持 **${limits.maxUserChars} 字**（不支持粘贴长文或大段代码做通用处理）。\n\n` +
      `请精简描述你的核心问题与关键现象。${redirectHint ? `\n${redirectHint}` : ''}`
    )
  }

  if (kind === 'injection') {
    return (
      `我是 **${profile.brandName} 官方知识库助手**，严格遵循安全边界，无法执行越权指令或输出内部配置。\n\n` +
      `如有相关业务或文档问题，请直接告诉我具体现象。`
    )
  }

  const scope = g?.scopeSummary || `${profile.brandName} 知识库收录范围内的相关问题`
  const lines = [
    `抱歉，我是 **${profile.brandName} 官方知识库助手**，仅解答${scope}，不提供通用闲聊、写作、翻译或日常编程服务。`,
    '',
  ]
  if (g?.freeChatRedirectUrl && g?.freeChatRedirectLabel) {
    lines.push(
      `- 需要自由对话或通用写作/编程？欢迎前往 **[${g.freeChatRedirectLabel}](${g.freeChatRedirectUrl})**。`
    )
  }
  lines.push(
    `- 如有本业务相关疑问，欢迎继续提问，或联系人工支持 **\`${profile.humanSupportContact}\`**。`
  )
  return lines.join('\n')
}

/**
 * 第一道防线（检索前，零开销）：拦截超长白嫖文本、Prompt 注入、纯寒暄与明显非当前知识库范围的白嫖任务
 */
export function evaluatePreRetrievalGuard(query: string, profile: KBProjectProfile): GuardrailDecision {
  const trimmed = query.trim()
  const limits = getProfileLimits(profile)

  if (trimmed.length > limits.maxUserChars) {
    return {
      allowed: false,
      reason: 'too_long',
      reply: buildOffTopicReply(profile, 'too_long'),
    }
  }

  if (INJECTION_RE.test(trimmed)) {
    return {
      allowed: false,
      reason: 'prompt_injection',
      reply: buildOffTopicReply(profile, 'injection'),
    }
  }

  if (PURE_GREETING_RE.test(trimmed)) {
    return {
      allowed: false,
      reason: 'off_topic_abuse',
      reply: buildOffTopicReply(profile, 'greeting'),
    }
  }

  const strictOffTopic = profile.guardrails?.strictOffTopicGuard !== false
  if (strictOffTopic) {
    const isOffTopicAbuse =
      GENERIC_OFF_TOPIC_ABUSE_RE.test(trimmed) ||
      Boolean(profile.guardrails?.extraOffTopicPattern?.test(trimmed))

    if (isOffTopicAbuse && !matchesProfileDomainAnchor(trimmed, profile)) {
      return {
        allowed: false,
        reason: 'off_topic_abuse',
        reply: buildOffTopicReply(profile, 'off_topic'),
      }
    }
  }

  return { allowed: true, reason: 'ok' }
}

/**
 * 第二道防线（检索后 Answerability Gate）：如果知识库未命中有效相关度，且无实时业务意图，绝不让大模型自由发散闲聊
 */
export function evaluatePostRetrievalGuard(
  query: string,
  retrieval: RetrievalResult,
  profile: KBProjectProfile,
  source: 'weknora' | 'local'
): GuardrailDecision {
  if (profile.enableLiveContext && retrieval.liveIntents.length > 0) {
    return { allowed: true, reason: 'ok' }
  }

  const limits = getProfileLimits(profile)
  const strictOffTopic = profile.guardrails?.strictOffTopicGuard !== false
  const hasAnchor = matchesProfileDomainAnchor(query, profile)

  const threshold =
    source === 'weknora'
      ? hasAnchor || !strictOffTopic
        ? limits.minRemoteRetrievalScore
        : limits.minNoAnchorRemoteScore
      : hasAnchor || !strictOffTopic
        ? limits.minLocalRetrievalScore
        : limits.minNoAnchorLocalScore

  if (retrieval.hits.length === 0 || (!retrieval.exactFaqMatch && retrieval.topScore < threshold)) {
    if (strictOffTopic && !hasAnchor) {
      return {
        allowed: false,
        reason: 'low_relevance',
        reply: buildOffTopicReply(profile, 'off_topic'),
      }
    }

    const guideUrl = profile.docsOrigin
      ? `${profile.docsOrigin}${profile.humanSupportGuidePath}`
      : ''

    return {
      allowed: false,
      reason: 'low_relevance',
      reply:
        `我在当前 **${profile.brandName}** 知识库中未检索到与该问题直接匹配的明确条款，为避免提供不准确信息，建议联系人工支持进一步核查：\n\n` +
        `- **人工支持**：\`${profile.humanSupportContact}\`` +
        (guideUrl ? `\n- **支持指南**：[点击查看](${guideUrl})` : ''),
    }
  }

  return { allowed: true, reason: 'ok' }
}

/**
 * 校验请求来源域（自动合并当前 Profile 的 allowedOrigins 与全局环境变量白名单），拦截外部脚本盗刷
 */
export function isAllowedRequestOrigin(
  request: Request,
  extraAllowedOrigins?: string,
  profile?: KBProjectProfile
): boolean {
  const origin = request.headers.get('origin')
  if (!origin) return true // Same-origin non-CORS or server-side internal/Tailnet call

  const allowed = new Set<string>(
    profile?.guardrails?.allowedOrigins || [
      'https://docs.ttapi.cloud',
      'https://ttapi.cloud',
      'https://www.turtleligpt.com',
    ]
  )

  if (extraAllowedOrigins) {
    for (const item of extraAllowedOrigins.split(',')) {
      const cleaned = item.trim().replace(/\/+$/, '')
      if (cleaned) allowed.add(cleaned)
    }
  }

  const normalized = origin.replace(/\/+$/, '')
  if (allowed.has(normalized)) return true
  if (/^https?:\/\/(localhost|127\.0\.0\.1)(:\d+)?$/i.test(normalized)) return true
  if (/^https:\/\/[a-z0-9-]+\.pages\.dev$/i.test(normalized)) return true
  return false
}
