<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vitepress'
import {
  Sparkles,
  X,
  Send,
  Trash2,
  BookOpen,
  Copy,
  Check,
  MessageSquare,
  ArrowUpRight,
  ArrowDown,
  Radio,
  ThumbsUp,
  ThumbsDown,
  ShieldAlert,
} from 'lucide-vue-next'
import kbBundle from '../../../../kb-engine/generated/ttapi-kb.mjs'
import { HybridKBRetriever } from '../../../../kb-engine/retriever'
import { TTAPI_KB_PROFILE } from '../../../../kb-engine/profiles/ttapi'
import {
  SUPPORT_LIMITS,
  evaluatePostRetrievalGuard,
  evaluatePreRetrievalGuard,
} from '../../../../kb-engine/guardrails'
import type { KBChunk, KBFaqItem } from '../../../../kb-engine/types'

interface CitationItem {
  id: string
  kind: 'faq' | 'chunk'
  title: string
  section: string
  category: string
  url: string
  route: string
}

interface ChatMessage {
  id: string
  role: 'user' | 'assistant'
  content: string
  userQuery?: string
  streaming?: boolean
  mode?: 'llm_rag' | 'retrieval_only' | 'local_kb' | 'guardrail_blocked' | 'session_closed'
  liveSources?: string[]
  citations?: CitationItem[]
  feedback?: 'up' | 'down' | null
  feedbackOpen?: boolean
  feedbackSubmitted?: boolean
}

const props = defineProps<{
  open: boolean
  initialQuery?: string
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'consumed-initial-query'): void
}>()

const router = useRouter()

const localRetriever = new HybridKBRetriever(
  kbBundle.chunks as KBChunk[],
  kbBundle.faqs as KBFaqItem[],
  TTAPI_KB_PROFILE
)

const COOLDOWN_STORAGE_KEY = `ttapi_support_closed_until:${TTAPI_KB_PROFILE.kbId}`

const inputText = ref('')
const sending = ref(false)
const copiedWechat = ref(false)
const isComposing = ref(false)
let lastCompositionEndAt = 0
const showScrollBottomBtn = ref(false)
const messages = ref<ChatMessage[]>([])
const drawerEl = ref<HTMLElement | null>(null)
const scrollBox = ref<HTMLElement | null>(null)
const inputEl = ref<HTMLTextAreaElement | null>(null)

// Smooth streaming drip queue so batched/fallback chunks still flow top-to-bottom naturally
let streamRafId: number | null = null
let streamPendingQueue = ''
let streamTargetMsg: ChatMessage | null = null
let streamDoneResolvers: Array<() => void> = []

function resetStreamPump() {
  if (streamRafId !== null && typeof window !== 'undefined') {
    window.cancelAnimationFrame(streamRafId)
    streamRafId = null
  }
  streamPendingQueue = ''
  streamTargetMsg = null
  const resolvers = streamDoneResolvers.splice(0)
  for (const r of resolvers) r()
}

function pumpStreamFrame() {
  streamRafId = null
  if (!streamTargetMsg || !streamPendingQueue) {
    const resolvers = streamDoneResolvers.splice(0)
    for (const r of resolvers) r()
    return
  }
  const backlog = streamPendingQueue.length
  const step = backlog > 240 ? 22 : backlog > 100 ? 12 : backlog > 36 ? 6 : 3
  streamTargetMsg.content += streamPendingQueue.slice(0, step)
  streamPendingQueue = streamPendingQueue.slice(step)
  updateScrollBottomIndicator()
  if (streamPendingQueue.length > 0 && typeof window !== 'undefined') {
    streamRafId = window.requestAnimationFrame(pumpStreamFrame)
  } else {
    const resolvers = streamDoneResolvers.splice(0)
    for (const r of resolvers) r()
  }
}

function enqueueStreamText(msg: ChatMessage, text: string) {
  if (!text) return
  streamTargetMsg = msg
  streamPendingQueue += text
  if (typeof window === 'undefined') {
    msg.content += streamPendingQueue
    streamPendingQueue = ''
    return
  }
  if (streamRafId === null) {
    streamRafId = window.requestAnimationFrame(pumpStreamFrame)
  }
}

function waitStreamDrain(): Promise<void> {
  if (!streamPendingQueue && streamRafId === null) return Promise.resolve()
  return new Promise((resolve) => {
    streamDoneResolvers.push(resolve)
  })
}

// Anti-proxy short-lived signed session token (bound to IP + UA on edge)
const sessionToken = ref('')
const sessionExpiresAt = ref(0)
const sessionRequired = ref(true)

// Active cooldown lock when backend closes the session due to abuse / spam / daily cap
const sessionClosedUntil = ref(0)
const nowTick = ref(Date.now())
let cooldownTimer: number | null = null

const isSessionClosed = computed(() => sessionClosedUntil.value > nowTick.value)
const cooldownRemainingText = computed(() => {
  const sec = Math.max(0, Math.ceil((sessionClosedUntil.value - nowTick.value) / 1000))
  const mins = Math.floor(sec / 60)
  const remSec = sec % 60
  if (mins >= 60) {
    const hours = Math.floor(mins / 60)
    const remMins = mins % 60
    return `${hours} 小时 ${remMins} 分`
  }
  return mins > 0 ? `${mins} 分 ${String(remSec).padStart(2, '0')} 秒` : `${remSec} 秒`
})

function startCooldownTicker() {
  if (typeof window === 'undefined' || cooldownTimer !== null) return
  cooldownTimer = window.setInterval(() => {
    nowTick.value = Date.now()
    if (sessionClosedUntil.value <= nowTick.value) {
      sessionClosedUntil.value = 0
      try {
        window.sessionStorage.removeItem(COOLDOWN_STORAGE_KEY)
      } catch {
        // ignore storage restrictions
      }
      if (cooldownTimer !== null) {
        window.clearInterval(cooldownTimer)
        cooldownTimer = null
      }
    }
  }, 1000)
}

function activateSessionCooldown(retryAfterSec: number, blockedUntil?: number) {
  const target =
    blockedUntil && blockedUntil > Date.now()
      ? blockedUntil
      : Date.now() + Math.max(60, retryAfterSec || 1800) * 1000
  sessionClosedUntil.value = target
  nowTick.value = Date.now()
  if (typeof window !== 'undefined') {
    try {
      window.sessionStorage.setItem(COOLDOWN_STORAGE_KEY, String(target))
    } catch {
      // ignore storage restrictions
    }
    startCooldownTicker()
  }
}

async function ensureSessionToken(forceRefresh = false): Promise<string> {
  if (!sessionRequired.value && !forceRefresh) return ''
  if (!forceRefresh && sessionToken.value && Date.now() < sessionExpiresAt.value - 60_000) {
    return sessionToken.value
  }
  try {
    const resp = await fetch('/api/support/session', {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ kb_id: TTAPI_KB_PROFILE.kbId }),
    })
    if (!resp.ok) return ''
    const data = (await resp.json()) as {
      ok?: boolean
      session_required?: boolean
      session_token?: string
      expires_at?: number
    }
    if (data.session_required === false) {
      sessionRequired.value = false
      sessionToken.value = ''
      return ''
    }
    if (data.session_token) {
      sessionToken.value = data.session_token
      sessionExpiresAt.value = data.expires_at || Date.now() + 14 * 60_000
      return sessionToken.value
    }
  } catch {
    // Static preview / offline mode without Edge Functions
  }
  return ''
}

onMounted(() => {
  if (typeof window !== 'undefined') {
    try {
      const saved = Number(window.sessionStorage.getItem(COOLDOWN_STORAGE_KEY) || '0')
      if (saved > Date.now()) {
        sessionClosedUntil.value = saved
        nowTick.value = Date.now()
        startCooldownTicker()
      }
    } catch {
      // ignore storage restrictions
    }
  }
})

watch(
  drawerEl,
  (el, prev) => {
    if (prev) {
      prev.removeEventListener('wheel', handleDrawerWheel)
    }
    if (el) {
      el.addEventListener('wheel', handleDrawerWheel, { passive: false })
    }
  },
  { flush: 'post' }
)

onBeforeUnmount(() => {
  if (drawerEl.value) {
    drawerEl.value.removeEventListener('wheel', handleDrawerWheel)
  }
  resetStreamPump()
  if (cooldownTimer !== null && typeof window !== 'undefined') {
    window.clearInterval(cooldownTimer)
    cooldownTimer = null
  }
})

const starterQuestions = [
  '点导入到 CCS 没反应怎么办？',
  '为什么账户有钱，生视频却提示余额不足？',
  'Seedance 2.5 首帧和参考图能同时传吗？',
  'Codex 报 429 或 Compact 报错怎么排查？',
  '不登录主账号能查一把 Key 剩多少钱吗？',
  '加入团队后怎么把 Key 切到团队钱包？',
]

function autoResizeInput() {
  const el = inputEl.value
  if (!el) return
  el.style.height = '30px'
  const nextHeight = Math.min(112, Math.max(30, el.scrollHeight))
  el.style.height = `${nextHeight}px`
}

function clearComposer() {
  inputText.value = ''
  if (inputEl.value) {
    inputEl.value.value = ''
    inputEl.value.style.height = '30px'
  }
  void nextTick(() => {
    if (inputEl.value && inputText.value === '') {
      inputEl.value.value = ''
      inputEl.value.style.height = '30px'
    }
  })
}

function updateScrollBottomIndicator() {
  const box = scrollBox.value
  if (!box) {
    showScrollBottomBtn.value = false
    return
  }
  const distanceToBottom = box.scrollHeight - box.scrollTop - box.clientHeight
  showScrollBottomBtn.value = messages.value.length > 0 && distanceToBottom > 90
}

function scrollToBottom(smooth = false) {
  void nextTick(() => {
    const box = scrollBox.value
    if (!box) return
    if (smooth && typeof box.scrollTo === 'function') {
      box.scrollTo({ top: box.scrollHeight, behavior: 'smooth' })
    } else {
      box.scrollTop = box.scrollHeight
    }
    showScrollBottomBtn.value = false
  })
}

function scrollMessageToTop(msgId: string) {
  void nextTick(() => {
    const box = scrollBox.value
    if (!box) return
    const target = box.querySelector<HTMLElement>(`[data-msg-id="${msgId}"]`)
    if (target) {
      const targetTop = Math.max(0, target.offsetTop - 12)
      if (typeof box.scrollTo === 'function') {
        box.scrollTo({ top: targetTop, behavior: 'smooth' })
      } else {
        box.scrollTop = targetTop
      }
    }
    updateScrollBottomIndicator()
  })
}

watch(
  () => [props.open, props.initialQuery] as const,
  async ([val, pendingQ]) => {
    if (val) {
      if (!isSessionClosed.value) {
        void ensureSessionToken()
      }
      await nextTick()
      autoResizeInput()
      if (pendingQ && pendingQ.trim() && !isSessionClosed.value && !sending.value) {
        const q = pendingQ.trim()
        emit('consumed-initial-query')
        void sendQuestion(q)
        return
      }
      if (!isSessionClosed.value) {
        inputEl.value?.focus()
      }
      if (messages.value.length === 0 && scrollBox.value) {
        scrollBox.value.scrollTop = 0
      }
      updateScrollBottomIndicator()
    }
  }
)

function escapeHtml(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

const IMAGE_LINK_RE = /(?:\/docs-art\/|\.(?:webp|png|jpe?g|gif|svg|avif)(?:[?#]|$))/i

function sanitizeChatDisplayMarkdown(raw: string): string {
  return raw
    .replace(/^(?:SOURCE_URL|TITLE|URL|UPDATED_AT|CATEGORY|MODULE)\s*:[^\n]*\n?/gim, '')
    .replace(/^(?:关键词|关键字|keywords?)\s*[：:][^\n]*\n?/gim, '')
    .replace(/^>\s*摘要\s*[：:]\s*/gim, '')
    .replace(/!\[[^\]]*\]\([^)]+\)/g, '')
    .replace(/\[图示[：:][^\]]*\]/g, '')
    .replace(/(?:https?:\/\/docs\.ttapi\.cloud)?\/docs-art\/[^\s)]+/gi, '')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
}

/**
 * 轻量防 XSS Markdown 渲染器（支持加粗、行内代码、代码块、链接与列表；彻底屏蔽装饰图片跳转）
 */
function renderSafeMarkdown(md: string): string {
  const codeBlocks: string[] = []
  let text = sanitizeChatDisplayMarkdown(md).replace(/```([a-zA-Z0-9_-]*)\n([\s\S]*?)```/g, (_, _lang, code) => {
    const idx = codeBlocks.length
    codeBlocks.push(`<pre class="tt-chat-pre"><code>${escapeHtml(code.trimEnd())}</code></pre>`)
    return `@@CODEBLOCK_${idx}@@`
  })

  text = escapeHtml(text)

  // Links [label](https://... or /...) — never render raw image/docs-art links as dead-end anchors
  text = text.replace(/\[([^\]]+)\]\((https?:\/\/[^)\s]+|\/[^)\s]*)\)/g, (_, label, href) => {
    if (IMAGE_LINK_RE.test(href)) {
      return ''
    }
    const isDocsSelf = href.startsWith('https://docs.ttapi.cloud/')
    const finalHref = isDocsSelf ? href.replace('https://docs.ttapi.cloud', '') : href
    return `<a href="${finalHref}" class="tt-chat-link" target="_blank" rel="noopener noreferrer">${label}</a>`
  })

  // Inline code & bold
  text = text.replace(/`([^`]+)`/g, '<code class="tt-chat-code">$1</code>')
  text = text.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')

  // Paragraphs & simple bullet/ordered lines
  const lines = text.split('\n')
  const htmlParts: string[] = []
  for (const line of lines) {
    const trimmed = line.trim()
    if (!trimmed) {
      htmlParts.push('<div class="tt-chat-gap"></div>')
    } else if (trimmed.startsWith('### ')) {
      htmlParts.push(`<div class="tt-chat-h3">${trimmed.slice(4)}</div>`)
    } else if (trimmed.startsWith('## ')) {
      htmlParts.push(`<div class="tt-chat-h2">${trimmed.slice(3)}</div>`)
    } else if (trimmed.startsWith('# ')) {
      htmlParts.push(`<div class="tt-chat-h2">${trimmed.slice(2)}</div>`)
    } else if (trimmed.startsWith('&gt; ')) {
      htmlParts.push(`<div class="tt-chat-quote">${trimmed.slice(5)}</div>`)
    } else if (/^[-*]\s+/.test(trimmed)) {
      htmlParts.push(`<div class="tt-chat-li">• ${trimmed.replace(/^[-*]\s+/, '')}</div>`)
    } else if (/^\d+\.\s+/.test(trimmed)) {
      htmlParts.push(`<div class="tt-chat-li">${trimmed}</div>`)
    } else {
      htmlParts.push(`<p class="tt-chat-p">${trimmed}</p>`)
    }
  }

  let output = htmlParts.join('')
  codeBlocks.forEach((block, idx) => {
    output = output.replace(`@@CODEBLOCK_${idx}@@`, block)
  })
  return output
}

function runLocalKnowledgeFallback(query: string): {
  content: string
  citations: CitationItem[]
  liveSources: string[]
} {
  const preGuard = evaluatePreRetrievalGuard(query, TTAPI_KB_PROFILE)
  if (!preGuard.allowed) {
    return {
      content: preGuard.reply || '仅解答 TTAPI 平台产品相关问题。',
      citations: [],
      liveSources: [],
    }
  }

  const res = localRetriever.search(query, { topK: 5 })
  const postGuard = evaluatePostRetrievalGuard(query, res, TTAPI_KB_PROFILE, 'local')
  if (!postGuard.allowed) {
    return {
      content: postGuard.reply || '未在文档库中检索到相关内容。',
      citations: [],
      liveSources: [],
    }
  }

  const citations: CitationItem[] = res.hits.slice(0, 3).map((h) => ({
    id: h.id,
    kind: h.kind,
    title: h.title,
    section: h.section,
    category: h.category,
    url: h.url,
    route: h.route,
  }))

  if (res.hits.length === 0) {
    return {
      content:
        '暂时没有在官方文档中找到直接匹配的说明。\n\n' +
        '建议换个关键词（例如模型名 `Seedance` / `可灵`、错误码 `401/403/429` 或 `CC Switch`），' +
        '或直接联系人工客服微信 **`Turtle_Li`** 并附上脱敏报错信息：[打开排障模板](/faq/support)。',
      citations: [],
      liveSources: [],
    }
  }

  const parts: string[] = []
  const usedBlocks = new Set<string>()
  let totalChars = 0
  const MAX_TOTAL_CHARS = 1100

  for (const hit of res.hits.slice(0, 3)) {
    const clean = sanitizeChatDisplayMarkdown(hit.content.replace(/^问：.*\n答：/, ''))
      .replace(/^#\s+[^\n]+\n+/m, '')
      .trim()
    if (!clean) continue
    const key = clean.slice(0, 120)
    if (usedBlocks.has(key)) continue
    usedBlocks.add(key)

    const remaining = MAX_TOTAL_CHARS - totalChars
    if (remaining < 160) break
    const cap = parts.length === 0 ? Math.min(780, remaining) : Math.min(400, remaining)
    const excerpt = clean.length > cap ? `${clean.slice(0, cap).trim()}…` : clean
    const heading =
      hit.section && hit.section !== hit.title
        ? `### ${hit.section}`
        : parts.length === 0
          ? `### ${hit.title}`
          : ''
    if (heading) parts.push(heading)
    parts.push(excerpt, '')
    totalChars += excerpt.length
  }

  if (res.liveIntents.includes('pricing')) {
    parts.push('> 实时单价与时长试算请以 [模型广场](https://ttapi.cloud/model-plaza) 当前展示为准。', '')
  }
  if (res.liveIntents.includes('status')) {
    parts.push('> 当前各分组健康状态请直接核对 [模型服务状态页](https://ttapi.cloud/status)。', '')
  }

  parts.push(`如需人工协助核对具体账号或账务，可联系人工客服微信 **\`Turtle_Li\`**。`)

  return {
    content: parts.join('\n').replace(/\n{3,}/g, '\n\n').trim(),
    citations,
    liveSources: res.liveIntents,
  }
}

async function sendQuestion(rawQuestion?: string) {
  const sourceText = rawQuestion !== undefined ? rawQuestion : (inputEl.value?.value ?? inputText.value)
  const text = sourceText.trim()
  if (!text || sending.value || isSessionClosed.value) return

  clearComposer()
  resetStreamPump()
  sending.value = true

  const userMsg: ChatMessage = {
    id: `u-${Date.now()}`,
    role: 'user',
    content: text,
  }
  const initialAssistantMsg: ChatMessage = {
    id: `a-${Date.now() + 1}`,
    role: 'assistant',
    content: '',
    userQuery: text,
    streaming: true,
    citations: [],
    liveSources: [],
    feedback: null,
    feedbackOpen: false,
    feedbackSubmitted: false,
  }

  messages.value.push(userMsg, initialAssistantMsg)
  // Always mutate the Vue reactive proxy stored in messages.value (not the raw object)
  // so every streamed delta renders incrementally in real time.
  const assistantMsg = messages.value[messages.value.length - 1]
  scrollMessageToTop(userMsg.id)

  const payloadMessages = messages.value
    .filter((m) => m.id !== assistantMsg.id && m.content.trim().length > 0)
    .slice(-8)
    .map((m) => ({ role: m.role, content: m.content }))

  const doChatFetch = async (token: string) => {
    const headers: Record<string, string> = {
      'content-type': 'application/json',
      accept: 'text/event-stream',
    }
    if (token) {
      headers['x-support-session'] = token
    }
    return fetch('/api/support/chat', {
      method: 'POST',
      headers,
      body: JSON.stringify({
        kb_id: TTAPI_KB_PROFILE.kbId,
        messages: payloadMessages,
      }),
    })
  }

  try {
    let token = await ensureSessionToken()
    let resp = await doChatFetch(token)

    // Auto-refresh expired session token once without disrupting legitimate users
    if (resp.status === 403 && (resp.headers.get('content-type') || '').includes('application/json')) {
      const errBody = (await resp.clone().json().catch(() => ({}))) as {
        error?: string
        reason?: string
        mode?: string
        retry_after_sec?: number
        blocked_until?: number
        message?: string
      }
      if (errBody.error === 'invalid_session' && errBody.reason === 'token_expired') {
        token = await ensureSessionToken(true)
        if (token) {
          resp = await doChatFetch(token)
        }
      } else if (errBody.mode === 'session_closed') {
        assistantMsg.mode = 'session_closed'
        assistantMsg.content =
          errBody.message || '当前会话已被系统主动关闭，请稍后再试或联系人工客服微信 `Turtle_Li`。'
        activateSessionCooldown(errBody.retry_after_sec || 1800, errBody.blocked_until)
        return
      } else if (errBody.error === 'invalid_session' || errBody.error === 'forbidden_origin') {
        assistantMsg.mode = 'guardrail_blocked'
        assistantMsg.content = errBody.message || '安全会话校验未通过，请刷新当前文档页面后重试。'
        return
      }
    }

    if (resp.status === 429 && (resp.headers.get('content-type') || '').includes('application/json')) {
      const rateBody = (await resp.json().catch(() => ({}))) as { message?: string }
      assistantMsg.mode = 'guardrail_blocked'
      assistantMsg.content = rateBody.message || '提问过于频繁，请稍候 1 分钟再试。'
      return
    }

    const contentType = resp.headers.get('content-type') || ''
    if (!resp.ok || !resp.body || !contentType.includes('text/event-stream')) {
      throw new Error(`edge_unavailable_${resp.status}`)
    }

    const reader = resp.body.getReader()
    const decoder = new TextDecoder()
    let buffer = ''
    let currentEvent = 'message'

    while (true) {
      const { value, done } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })
      const lines = buffer.split('\n')
      buffer = lines.pop() || ''

      for (const rawLine of lines) {
        const line = rawLine.trimEnd()
        if (!line) {
          currentEvent = 'message'
          continue
        }
        if (line.startsWith('event:')) {
          currentEvent = line.slice(6).trim()
          continue
        }
        if (line.startsWith('data:')) {
          const dataStr = line.slice(5).trim()
          try {
            const parsed = JSON.parse(dataStr)
            if (currentEvent === 'meta') {
              assistantMsg.citations = parsed.citations || []
              assistantMsg.liveSources = parsed.live_sources || []
              assistantMsg.mode = parsed.mode
              if (parsed.mode === 'session_closed' || parsed.session_closed) {
                assistantMsg.mode = 'session_closed'
                activateSessionCooldown(parsed.retry_after_sec || 1800, parsed.blocked_until)
              }
            } else if (currentEvent === 'delta' && typeof parsed.text === 'string') {
              enqueueStreamText(assistantMsg, parsed.text)
            }
          } catch {
            // ignore malformed sse fragment
          }
        }
      }
    }

    await waitStreamDrain()

    if (!assistantMsg.content.trim()) {
      const fallback = runLocalKnowledgeFallback(text)
      assistantMsg.citations = fallback.citations
      assistantMsg.liveSources = fallback.liveSources
      assistantMsg.mode = 'local_kb'
      enqueueStreamText(assistantMsg, fallback.content)
      await waitStreamDrain()
    }
  } catch {
    // Seamless client-side hybrid retrieval fallback (works in static preview / offline)
    const fallback = runLocalKnowledgeFallback(text)
    assistantMsg.citations = fallback.citations
    assistantMsg.liveSources = fallback.liveSources
    assistantMsg.mode = 'local_kb'
    enqueueStreamText(assistantMsg, fallback.content)
    await waitStreamDrain()
  } finally {
    assistantMsg.streaming = false
    sending.value = false
    void nextTick(() => updateScrollBottomIndicator())
  }
}

const feedbackReasons = ['信息已过时', '未覆盖此问题', '步骤不够清楚', '回答不准确']

async function submitFeedback(msg: ChatMessage, rating: 'up' | 'down', reason?: string) {
  if (msg.feedbackSubmitted) return
  if (rating === 'down' && !reason) {
    msg.feedback = 'down'
    msg.feedbackOpen = true
    return
  }

  msg.feedback = rating
  msg.feedbackOpen = false
  msg.feedbackSubmitted = true

  try {
    await fetch('/api/support/feedback', {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({
        kb_id: TTAPI_KB_PROFILE.kbId,
        rating,
        reason: reason || '',
        user_query: msg.userQuery || '',
        assistant_reply: msg.content.slice(0, 1200),
        citations: (msg.citations || []).slice(0, 4).map((c) => ({
          title: c.title,
          section: c.section,
          url: c.url,
        })),
      }),
    })
  } catch {
    // Non-blocking feedback; never disrupt chat UX
  }
}

function handleCitationClick(route: string) {
  emit('close')
  void router.go(route)
}

function clearChat() {
  resetStreamPump()
  messages.value = []
  showScrollBottomBtn.value = false
}

async function copyWechat() {
  if (typeof navigator === 'undefined') return
  try {
    await navigator.clipboard.writeText(TTAPI_KB_PROFILE.humanSupportContact)
    copiedWechat.value = true
    window.setTimeout(() => {
      copiedWechat.value = false
    }, 2000)
  } catch {
    copiedWechat.value = false
  }
}

function handleCompositionStart() {
  isComposing.value = true
}

function handleCompositionEnd() {
  isComposing.value = false
  lastCompositionEndAt = typeof performance !== 'undefined' ? performance.now() : Date.now()
  autoResizeInput()
}

function handleDrawerWheel(e: WheelEvent) {
  const box = scrollBox.value
  const target = e.target as Node | null
  // Wheel events on header/footer/empty gaps inside drawer must never scroll the page behind
  if (!box || !target || !box.contains(target)) {
    // Allow scrolling inside multi-line textarea if it overflows
    const ta = inputEl.value
    if (ta && target && ta.contains(target) && ta.scrollHeight > ta.clientHeight) {
      const atTop = ta.scrollTop <= 0 && e.deltaY < 0
      const atBottom = ta.scrollTop + ta.clientHeight >= ta.scrollHeight - 1 && e.deltaY > 0
      if (atTop || atBottom) {
        e.preventDefault()
      }
      return
    }
    e.preventDefault()
    return
  }

  const maxScroll = box.scrollHeight - box.clientHeight
  if (maxScroll <= 0) {
    e.preventDefault()
    return
  }
  const atTop = box.scrollTop <= 0 && e.deltaY < 0
  const atBottom = box.scrollTop >= maxScroll - 1 && e.deltaY > 0
  if (atTop || atBottom) {
    e.preventDefault()
  }
}

function handleKeydown(e: KeyboardEvent) {
  const now = typeof performance !== 'undefined' ? performance.now() : Date.now()
  const isImeEvent = e.isComposing || isComposing.value || e.keyCode === 229 || now - lastCompositionEndAt < 80
  if (isImeEvent) return
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault()
    void sendQuestion()
  }
}
</script>

<template>
  <Teleport to="body">
    <transition name="tt-drawer-fade">
      <div
        v-if="open"
        ref="drawerEl"
        class="tt-support-drawer"
        role="dialog"
        aria-label="TTAPI AI 智能客服"
      >
      <!-- Header -->
      <header class="tt-sd-head">
        <div class="tt-sd-brand">
          <span class="tt-sd-avatar">
            <Sparkles :size="16" />
          </span>
          <div>
            <div class="tt-sd-title">TTAPI 智能客服</div>
            <div v-if="isSessionClosed" class="tt-sd-status is-closed">
              <span class="tt-sd-dot is-closed"></span>
              <span>对话已暂时关闭</span>
            </div>
          </div>
        </div>
        <div class="tt-sd-head-actions">
          <button
            v-if="messages.length > 0"
            type="button"
            class="tt-sd-icon-btn"
            title="清空对话"
            @click="clearChat"
          >
            <Trash2 :size="15" />
          </button>
          <button type="button" class="tt-sd-icon-btn" title="关闭" @click="emit('close')">
            <X :size="16" />
          </button>
        </div>
      </header>

      <!-- Conversation Body -->
      <div class="tt-sd-body-wrap">
        <div ref="scrollBox" class="tt-sd-body" @scroll="updateScrollBottomIndicator">
          <!-- Empty / Welcome State -->
          <div v-if="messages.length === 0" class="tt-sd-welcome">
            <div class="tt-sd-welcome-card">
              <p class="tt-sd-welcome-title">你好！我可以帮你查文档、排报错、选模型</p>
              <p class="tt-sd-welcome-sub">
                支持接入配置、模型选型、CLI 与报错排查，回答均附原文链接。
              </p>
            </div>

            <div v-if="!isSessionClosed" class="tt-sd-starters-label">试试直接问我：</div>
            <div v-if="!isSessionClosed" class="tt-sd-starters">
              <button
                v-for="q in starterQuestions"
                :key="q"
                type="button"
                class="tt-sd-starter-btn"
                @click="sendQuestion(q)"
              >
                <span>{{ q }}</span>
                <ArrowUpRight :size="14" class="tt-sd-starter-arrow" />
              </button>
            </div>
          </div>

          <!-- Messages -->
          <div v-else class="tt-sd-messages">
            <div
              v-for="msg in messages"
              :key="msg.id"
              :data-msg-id="msg.id"
              class="tt-sd-msg"
              :class="msg.role === 'user' ? 'is-user' : 'is-assistant'"
            >
              <div v-if="msg.role === 'user'" class="tt-sd-bubble-user">
                {{ msg.content }}
              </div>

              <div v-else class="tt-sd-bubble-ai">
                <div v-if="msg.liveSources && msg.liveSources.length > 0" class="tt-sd-live-strip">
                  <Radio :size="12" />
                  <span>
                    已同步实时数据：{{
                      msg.liveSources
                        .map((s) => (s === 'catalog' || s === 'pricing' ? '模型价格' : s === 'model-status' || s === 'status' ? '服务状态' : 'CLI 版本'))
                        .join(' · ')
                    }}
                  </span>
                </div>

                <div
                  class="tt-sd-md"
                  v-html="renderSafeMarkdown(msg.content || (msg.streaming ? '正在思考…' : ''))"
                ></div>

                <span v-if="msg.streaming" class="tt-sd-cursor" aria-hidden="true"></span>

                <!-- Grounded Citations -->
                <div v-if="!msg.streaming && msg.citations && msg.citations.length > 0" class="tt-sd-citations">
                  <div class="tt-sd-cit-label">
                    <BookOpen :size="12" />
                    <span>相关文档</span>
                  </div>
                  <div class="tt-sd-cit-list">
                    <button
                      v-for="cit in msg.citations"
                      :key="cit.id + cit.route"
                      type="button"
                      class="tt-sd-cit-card"
                      @click="handleCitationClick(cit.route)"
                    >
                      <div class="tt-sd-cit-meta">{{ cit.category }}</div>
                      <div class="tt-sd-cit-title">
                        {{ cit.title === cit.section ? cit.title : `${cit.title} · ${cit.section}` }}
                      </div>
                    </button>
                  </div>
                </div>

                <!-- Self-Evolution Feedback Bar -->
                <div
                  v-if="!msg.streaming && msg.content && msg.mode !== 'guardrail_blocked' && msg.mode !== 'session_closed'"
                  class="tt-sd-feedback"
                >
                  <template v-if="!msg.feedbackSubmitted">
                    <span class="tt-sd-fb-label">这条回答有帮助吗？</span>
                    <div class="tt-sd-fb-btns">
                      <button
                        type="button"
                        class="tt-sd-fb-btn"
                        :class="{ 'is-active': msg.feedback === 'up' }"
                        title="有帮助"
                        @click="submitFeedback(msg, 'up')"
                      >
                        <ThumbsUp :size="12" />
                        <span>有帮助</span>
                      </button>
                      <button
                        type="button"
                        class="tt-sd-fb-btn"
                        :class="{ 'is-active': msg.feedback === 'down' }"
                        title="没解决，提交反馈帮助完善文档"
                        @click="submitFeedback(msg, 'down')"
                      >
                        <ThumbsDown :size="12" />
                        <span>没解决</span>
                      </button>
                    </div>
                  </template>
                  <span v-else class="tt-sd-fb-done">
                    {{ msg.feedback === 'up' ? '感谢反馈！' : '已收到反馈，感谢帮助我们持续改进。' }}
                  </span>

                  <div v-if="msg.feedbackOpen && !msg.feedbackSubmitted" class="tt-sd-fb-reasons">
                    <button
                      v-for="r in feedbackReasons"
                      :key="r"
                      type="button"
                      class="tt-sd-fb-chip"
                      @click="submitFeedback(msg, 'down', r)"
                    >
                      {{ r }}
                    </button>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>

        <button
          v-if="showScrollBottomBtn"
          type="button"
          class="tt-sd-scroll-bottom"
          aria-label="滚动到底部"
          title="滚动到底部"
          @click="scrollToBottom(true)"
        >
          <ArrowDown :size="14" />
        </button>
      </div>

      <!-- Footer Composer & Human Handoff -->
      <footer class="tt-sd-foot">
        <div v-if="isSessionClosed" class="tt-sd-closed-banner" role="status">
          <ShieldAlert :size="16" class="tt-sd-closed-icon" />
          <div class="tt-sd-closed-body">
            <div class="tt-sd-closed-title">当前对话已由 AI 客服主动关闭</div>
            <div class="tt-sd-closed-sub">
              剩余冷却时间：<strong>{{ cooldownRemainingText }}</strong>。如有真实平台问题，请联系人工微信 <code>Turtle_Li</code>。
            </div>
          </div>
        </div>

        <div v-else class="tt-sd-composer">
          <textarea
            ref="inputEl"
            v-model="inputText"
            rows="1"
            :maxlength="SUPPORT_LIMITS.maxUserChars"
            class="tt-sd-input"
            placeholder="输入你想问的问题…"
            :disabled="sending"
            @input="autoResizeInput"
            @compositionstart="handleCompositionStart"
            @compositionend="handleCompositionEnd"
            @keydown="handleKeydown"
          ></textarea>
          <button
            type="button"
            class="tt-sd-send"
            :disabled="sending || !inputText.trim()"
            aria-label="发送问题"
            @click="sendQuestion()"
          >
            <Send :size="14" />
          </button>
        </div>

        <div class="tt-sd-handoff">
          <span class="tt-sd-handoff-text">
            <MessageSquare :size="12" />
            <span>账务核查或复杂问题：</span>
          </span>
          <div class="tt-sd-handoff-actions">
            <button type="button" class="tt-sd-handoff-btn" @click="copyWechat">
              <Check v-if="copiedWechat" :size="11" />
              <Copy v-else :size="11" />
              <span>{{ copiedWechat ? '已复制 Turtle_Li' : '复制客服微信' }}</span>
            </button>
            <button type="button" class="tt-sd-handoff-btn" @click="handleCitationClick('/faq/support')">
              排障模板
            </button>
          </div>
        </div>
      </footer>
    </div>
  </transition>
  </Teleport>
</template>

<style scoped>
.tt-support-drawer {
  position: fixed;
  right: 22px;
  bottom: 78px;
  z-index: 220;
  width: min(432px, calc(100vw - 28px));
  height: min(630px, calc(100vh - 110px));
  border-radius: 22px;
  border: 1px solid rgba(56, 189, 248, 0.28);
  background-color: var(--vp-c-bg-elv);
  color: var(--tt-text-primary);
  box-shadow: 0 32px 96px -14px rgba(0, 0, 0, 0.72), 0 0 0 1px var(--tt-border-subtle);
  display: flex;
  flex-direction: column;
  overflow: hidden;
  overscroll-behavior: contain;
}

.tt-sd-head {
  padding: 14px 16px;
  border-bottom: 1px solid var(--tt-border-subtle);
  background: var(--tt-hero-glow);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.tt-sd-brand {
  display: flex;
  align-items: center;
  gap: 10px;
}

.tt-sd-avatar {
  width: 34px;
  height: 34px;
  border-radius: 11px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: linear-gradient(135deg, #0284c7, #0d9488);
  color: #ffffff;
  flex-shrink: 0;
}

.tt-sd-title {
  font-size: 14.5px;
  font-weight: 700;
  color: var(--tt-text-primary);
}

.tt-sd-status {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 11.5px;
  color: var(--tt-text-muted);
  margin-top: 2px;
}

.tt-sd-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: #10b981;
}

.tt-sd-dot.is-closed {
  background: #f43f5e;
}

.tt-sd-status.is-closed {
  color: #fb7185;
}

.tt-sd-head-actions {
  display: flex;
  align-items: center;
  gap: 4px;
}

.tt-sd-icon-btn {
  width: 30px;
  height: 30px;
  border-radius: 9px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--tt-text-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: all 0.16s ease;
}

.tt-sd-icon-btn:hover {
  color: var(--tt-text-primary);
  background: var(--vp-c-bg-soft);
  border-color: var(--tt-border-subtle);
}

.tt-sd-body-wrap {
  position: relative;
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.tt-sd-body {
  position: relative;
  flex: 1;
  overflow-y: auto;
  overscroll-behavior: contain;
  -webkit-overflow-scrolling: touch;
  padding: 16px;
}

.tt-sd-scroll-bottom {
  position: absolute;
  right: 16px;
  bottom: 12px;
  width: 30px;
  height: 30px;
  border-radius: 999px;
  border: 1px solid var(--tt-border-strong);
  background: var(--vp-c-bg-elv);
  color: var(--tt-text-secondary);
  box-shadow: 0 6px 18px -4px rgba(0, 0, 0, 0.45);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  z-index: 5;
  transition: border-color 0.15s ease, color 0.15s ease, transform 0.15s ease;
}

.tt-sd-scroll-bottom:hover {
  border-color: var(--vp-c-brand-1);
  color: var(--vp-c-brand-1);
  transform: translateY(-1px);
}

.tt-sd-welcome {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.tt-sd-welcome-card {
  padding: 14px 16px;
  border-radius: 16px;
  border: 1px solid var(--tt-border-subtle);
  background: var(--vp-c-bg-soft);
}

.tt-sd-welcome-title {
  margin: 0 0 6px;
  font-size: 14px;
  font-weight: 700;
  color: var(--tt-text-primary);
}

.tt-sd-welcome-sub {
  margin: 0;
  font-size: 12.8px;
  line-height: 1.65;
  color: var(--tt-text-secondary);
}

.tt-sd-starters-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--tt-text-muted);
}

.tt-sd-starters {
  display: grid;
  gap: 8px;
}

.tt-sd-starter-btn {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 13px;
  border-radius: 12px;
  border: 1px solid var(--tt-border-subtle);
  background: var(--tt-surface-card);
  color: var(--tt-text-primary);
  font-size: 13px;
  font-weight: 500;
  text-align: left;
  cursor: pointer;
  transition: border-color 0.16s ease, background-color 0.16s ease;
}

.tt-sd-starter-btn:hover {
  border-color: var(--vp-c-brand-1);
  background: var(--vp-c-brand-soft);
}

.tt-sd-starter-arrow {
  color: var(--tt-text-muted);
  flex-shrink: 0;
}

.tt-sd-messages {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding-bottom: 120px;
}

.tt-sd-msg.is-user {
  display: flex;
  justify-content: flex-end;
}

.tt-sd-bubble-user {
  max-width: 84%;
  padding: 10px 14px;
  border-radius: 16px 16px 4px 16px;
  background: linear-gradient(135deg, #0284c7, #0d9488);
  color: #ffffff;
  font-size: 13.5px;
  line-height: 1.55;
  word-break: break-word;
}

.tt-sd-bubble-ai {
  padding: 13px 14px;
  border-radius: 4px 16px 16px 16px;
  border: 1px solid var(--tt-border-subtle);
  background: var(--vp-c-bg-soft);
  font-size: 13.5px;
  line-height: 1.65;
  color: var(--tt-text-primary);
}

.tt-sd-live-strip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 9px;
  border-radius: 999px;
  margin-bottom: 8px;
  font-size: 11px;
  font-weight: 600;
  color: var(--tt-accent-mint);
  background: rgba(45, 212, 191, 0.12);
  border: 1px solid rgba(45, 212, 191, 0.25);
}

.tt-sd-md :deep(.tt-chat-p) {
  margin: 0 0 6px;
}

.tt-sd-md :deep(.tt-chat-gap) {
  height: 6px;
}

.tt-sd-md :deep(.tt-chat-h2) {
  font-size: 14px;
  font-weight: 700;
  margin: 10px 0 5px;
  color: var(--tt-text-primary);
}

.tt-sd-md :deep(.tt-chat-h3) {
  font-size: 13.5px;
  font-weight: 700;
  margin: 8px 0 4px;
}

.tt-sd-md :deep(.tt-chat-li) {
  margin: 3px 0;
  padding-left: 4px;
}

.tt-sd-md :deep(.tt-chat-quote) {
  margin: 6px 0;
  padding: 6px 10px;
  border-left: 2px solid var(--vp-c-brand-1);
  background: var(--vp-c-brand-soft);
  border-radius: 0 8px 8px 0;
  font-size: 12.5px;
  color: var(--tt-text-secondary);
}

.tt-sd-md :deep(.tt-chat-code) {
  padding: 1px 5px;
  border-radius: 5px;
  font-family: var(--vp-font-family-mono);
  font-size: 12px;
  background: rgba(148, 163, 184, 0.16);
}

.tt-sd-md :deep(.tt-chat-pre) {
  margin: 8px 0;
  padding: 10px 12px;
  border-radius: 10px;
  overflow-x: auto;
  background: #0b0e14;
  color: #e2e8f0;
  font-size: 12px;
  font-family: var(--vp-font-family-mono);
}

.tt-sd-md :deep(.tt-chat-link) {
  color: var(--vp-c-brand-1);
  font-weight: 600;
  text-decoration: underline;
}

.tt-sd-cursor {
  display: inline-block;
  width: 7px;
  height: 14px;
  background: var(--vp-c-brand-1);
  margin-left: 2px;
  vertical-align: middle;
  animation: tt-blink 0.9s infinite;
}

@keyframes tt-blink {
  50% {
    opacity: 0;
  }
}

.tt-sd-citations {
  margin-top: 12px;
  padding-top: 10px;
  border-top: 1px solid var(--tt-border-subtle);
}

.tt-sd-cit-label {
  display: flex;
  align-items: center;
  gap: 5px;
  font-size: 11.5px;
  font-weight: 650;
  color: var(--tt-text-muted);
  margin-bottom: 7px;
}

.tt-sd-cit-list {
  display: grid;
  gap: 6px;
}

.tt-sd-cit-card {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 8px 10px;
  border-radius: 10px;
  border: 1px solid var(--tt-border-subtle);
  background: var(--tt-surface-card);
  text-align: left;
  cursor: pointer;
  transition: border-color 0.16s ease, background-color 0.16s ease;
}

.tt-sd-cit-card:hover {
  border-color: var(--vp-c-brand-1);
  background: var(--vp-c-brand-soft);
}

.tt-sd-cit-meta {
  font-size: 10.5px;
  font-weight: 600;
  color: var(--vp-c-brand-1);
}

.tt-sd-cit-title {
  font-size: 12.2px;
  font-weight: 600;
  color: var(--tt-text-primary);
  line-height: 1.4;
}

.tt-sd-foot {
  padding: 12px 14px;
  border-top: 1px solid var(--tt-border-subtle);
  background: var(--vp-c-bg-elv);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.tt-sd-composer {
  display: flex;
  align-items: flex-end;
  gap: 8px;
  padding: 6px 8px 6px 12px;
  border-radius: 14px;
  border: 1px solid var(--tt-border-strong);
  background: var(--vp-c-bg-soft);
}

.tt-sd-closed-banner {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 10px 12px;
  border-radius: 12px;
  border: 1px solid rgba(244, 63, 94, 0.35);
  background: rgba(244, 63, 94, 0.08);
  color: var(--tt-text-primary);
}

.tt-sd-closed-icon {
  color: #f43f5e;
  flex-shrink: 0;
  margin-top: 2px;
}

.tt-sd-closed-body {
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.tt-sd-closed-title {
  font-size: 12.5px;
  font-weight: 700;
  color: #fb7185;
}

.tt-sd-closed-sub {
  font-size: 11.5px;
  line-height: 1.5;
  color: var(--tt-text-secondary);
}

.tt-sd-composer:focus-within {
  border-color: var(--vp-c-brand-1);
}

.tt-sd-input {
  flex: 1;
  min-width: 0;
  border: none;
  outline: none;
  resize: none;
  background: transparent;
  color: var(--tt-text-primary);
  font-size: 13.5px;
  line-height: 20px;
  padding: 5px 0;
  margin: 0;
  height: 30px;
  min-height: 30px;
  max-height: 112px;
  box-sizing: border-box;
  overflow-y: auto;
  font-family: inherit;
}

.tt-sd-input::placeholder {
  color: var(--tt-text-muted);
}

.tt-sd-send {
  width: 30px;
  height: 30px;
  border-radius: 9px;
  border: none;
  background: linear-gradient(135deg, #0284c7, #0d9488);
  color: #ffffff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  flex-shrink: 0;
  transition: opacity 0.16s ease;
}

.tt-sd-send:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.tt-sd-handoff {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 11.5px;
  color: var(--tt-text-muted);
}

.tt-sd-handoff-text {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.tt-sd-handoff-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}

.tt-sd-handoff-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px 9px;
  border-radius: 999px;
  border: 1px solid var(--tt-border-subtle);
  background: var(--vp-c-bg-soft);
  color: var(--tt-text-secondary);
  font-size: 11px;
  font-weight: 550;
  cursor: pointer;
}

.tt-sd-handoff-btn:hover {
  border-color: var(--vp-c-brand-1);
  color: var(--vp-c-brand-1);
}

.tt-sd-feedback {
  margin-top: 10px;
  padding-top: 8px;
  border-top: 1px dashed var(--tt-border-subtle);
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

.tt-sd-fb-label,
.tt-sd-fb-done {
  font-size: 11px;
  color: var(--tt-text-muted);
}

.tt-sd-fb-btns {
  display: inline-flex;
  gap: 6px;
}

.tt-sd-fb-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: 999px;
  border: 1px solid var(--tt-border-subtle);
  background: transparent;
  color: var(--tt-text-secondary);
  font-size: 11px;
  cursor: pointer;
  transition: border-color 0.15s ease, color 0.15s ease;
}

.tt-sd-fb-btn:hover,
.tt-sd-fb-btn.is-active {
  border-color: var(--vp-c-brand-1);
  color: var(--vp-c-brand-1);
}

.tt-sd-fb-reasons {
  width: 100%;
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 4px;
}

.tt-sd-fb-chip {
  padding: 3px 9px;
  border-radius: 999px;
  border: 1px solid var(--tt-border-subtle);
  background: var(--vp-c-bg-soft);
  color: var(--tt-text-secondary);
  font-size: 11px;
  cursor: pointer;
}

.tt-sd-fb-chip:hover {
  border-color: var(--vp-c-brand-1);
  color: var(--vp-c-brand-1);
}

.tt-drawer-fade-enter-active,
.tt-drawer-fade-leave-active {
  transition: opacity 0.18s ease, transform 0.18s ease;
}

.tt-drawer-fade-enter-from,
.tt-drawer-fade-leave-to {
  opacity: 0;
  transform: translateY(10px) scale(0.98);
}

@media (max-width: 640px) {
  .tt-support-drawer {
    right: 10px;
    left: 10px;
    bottom: 66px;
    width: auto;
    height: min(76vh, 600px);
  }
}
</style>
