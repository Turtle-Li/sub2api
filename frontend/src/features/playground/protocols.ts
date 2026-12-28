import type {
  PlaygroundCatalogModel,
  PlaygroundMessage,
  PlaygroundParams,
  PlaygroundProtocol,
  PlaygroundReasoningEffort,
  PlaygroundStreamEvent,
} from './types'
import { normalizePlaygroundError } from './errors'

export interface ConversationTurn {
  role: 'user' | 'assistant'
  content: string
}

export interface BuildProtocolRequestInput {
  keyId: number
  model: PlaygroundCatalogModel
  protocol: PlaygroundProtocol
  sessionId: string
  turns: ConversationTurn[]
  params: PlaygroundParams
  managedWallet?: boolean
}

export interface BuiltProtocolRequest {
  /** Relative path appended to API base URL (e.g. /playground/keys/12/v1/messages). */
  path: string
  /** Clean JSON body to POST to the Playground mirrored gateway route. */
  body: Record<string, unknown>
}

const EFFORT_TO_ANTHROPIC_BUDGET: Record<PlaygroundReasoningEffort, number> = {
  low: 2048,
  medium: 8192,
  high: 16384,
  xhigh: 24576,
}

const EFFORT_TO_GEMINI_BUDGET: Record<PlaygroundReasoningEffort, number> = {
  low: 2048,
  medium: 8192,
  high: 16384,
  xhigh: 24576,
}

export function resolveGeminiThinkingLevel(
  modelName: string,
  effort: PlaygroundReasoningEffort,
  supportedLevels?: string[]
): string {
  const desired = effort === 'xhigh' ? 'high' : effort
  const normalizedSupported = (supportedLevels ?? []).map((lv) => lv.trim().toLowerCase()).filter(Boolean)

  if (normalizedSupported.length > 0) {
    if (normalizedSupported.includes(desired)) {
      return desired.toUpperCase()
    }
    if (desired === 'medium' && normalizedSupported.includes('high')) {
      return 'HIGH'
    }
    if (normalizedSupported.includes('high')) {
      return 'HIGH'
    }
    return normalizedSupported[0].toUpperCase()
  }

  // Fallback aligned with backend service/gemini_compat_thinking.go:140
  const name = modelName.trim().toLowerCase().replace(/^models\//, '')
  const supportsMedium =
    name.includes('flash') ||
    name.startsWith('gemini-3.1-pro') ||
    name === 'gemini-4-carbon'
  if (desired === 'medium' && !supportsMedium) {
    return 'HIGH'
  }
  return desired.toUpperCase()
}

function isOpenAIReasoningMaxCompletionModel(modelName: string): boolean {
  const lower = modelName.trim().toLowerCase()
  return (
    lower.startsWith('o1') ||
    lower.startsWith('o3') ||
    lower.startsWith('o4') ||
    lower.startsWith('gpt-5') ||
    lower.startsWith('gpt-6') ||
    lower.includes('codex')
  )
}

export function extractConversationTurns(messages: PlaygroundMessage[]): ConversationTurn[] {
  return messages
    .filter((m) => {
      if (m.role === 'user') return m.content.trim().length > 0
      return m.status === 'done' && m.content.trim().length > 0
    })
    .map((m) => ({
      role: m.role,
      content: m.content,
    }))
}

export function buildProtocolRequest(input: BuildProtocolRequestInput): BuiltProtocolRequest {
  const { keyId, model, protocol, sessionId, turns, params, managedWallet } = input
  const caps = model.capabilities
  const basePath = managedWallet ? '/playground/wallet' : `/playground/keys/${keyId}`
  const systemText = params.systemPrompt.trim()
  const maxTokens = Math.max(64, Math.floor(params.maxTokens || 4096))

  const thinkingActive = Boolean(
    params.thinkingEnabled && caps.supports_thinking && caps.thinking_mode !== 'none'
  )

  const allowTemp =
    caps.allows_temperature && !(thinkingActive && caps.forbid_sampling_when_thinking)
  const allowTopP =
    caps.allows_top_p && !(thinkingActive && caps.forbid_sampling_when_thinking)

  if (protocol === 'anthropic_messages') {
    const body: Record<string, unknown> = {
      model: model.name,
      stream: true,
      max_tokens: maxTokens,
    }

    const cacheEnabled =
      params.promptCachingEnabled &&
      caps.supports_prompt_cache &&
      caps.prompt_cache_mode === 'anthropic_explicit'

    const cacheControl: Record<string, unknown> =
      params.cacheTTL === '1h'
        ? { type: 'ephemeral', ttl: '1h' }
        : { type: 'ephemeral' }

    if (systemText) {
      if (cacheEnabled) {
        body.system = [{ type: 'text', text: systemText, cache_control: cacheControl }]
      } else {
        body.system = systemText
      }
    }

    let lastUserIndex = -1
    for (let i = turns.length - 1; i >= 0; i--) {
      if (turns[i].role === 'user') {
        lastUserIndex = i
        break
      }
    }

    body.messages = turns.map((turn, idx) => {
      if (cacheEnabled && idx === lastUserIndex) {
        return {
          role: turn.role,
          content: [{ type: 'text', text: turn.content, cache_control: cacheControl }],
        }
      }
      return {
        role: turn.role,
        content: turn.content,
      }
    })

    if (thinkingActive) {
      if (caps.thinking_mode === 'anthropic_adaptive') {
        body.thinking = { type: 'adaptive' }
        const adaptiveEffort =
          params.reasoningEffort === 'xhigh' ? 'max' : params.reasoningEffort
        body.output_config = { effort: adaptiveEffort }
      } else {
        const budget = Math.max(
          1024,
          Math.floor(params.thinkingBudget || EFFORT_TO_ANTHROPIC_BUDGET[params.reasoningEffort])
        )
        body.thinking = { type: 'enabled', budget_tokens: budget }
        if (maxTokens <= budget) {
          body.max_tokens = budget + 2048
        }
      }
    } else {
      // Never send both temperature and top_p together when forbidden by model capabilities.
      if (allowTemp && params.temperature !== null) {
        body.temperature = params.temperature
      } else if (allowTopP && params.topP !== null) {
        body.top_p = params.topP
      }
      if (!caps.forbid_temp_and_top_p_together && allowTopP && params.topP !== null) {
        body.top_p = params.topP
      }
    }

    return {
      path: `${basePath}/v1/messages`,
      body,
    }
  }

  if (protocol === 'openai_responses') {
    const body: Record<string, unknown> = {
      model: model.name,
      stream: true,
      max_output_tokens: maxTokens,
      input: turns.map((turn) => ({
        role: turn.role,
        content: turn.content,
      })),
    }

    if (systemText) {
      body.instructions = systemText
    }

    if (thinkingActive && caps.thinking_mode === 'openai_effort') {
      body.reasoning = {
        effort: params.reasoningEffort,
        summary: 'auto',
      }
    }

    if (allowTemp && params.temperature !== null) {
      body.temperature = params.temperature
    }
    if (allowTopP && params.topP !== null) {
      body.top_p = params.topP
    }

    if (params.promptCachingEnabled && caps.supports_prompt_cache) {
      body.prompt_cache_key = `pg-${sessionId.slice(0, 32)}`
    }

    return {
      path: `${basePath}/v1/responses`,
      body,
    }
  }

  if (protocol === 'gemini_native') {
    const generationConfig: Record<string, unknown> = {
      maxOutputTokens: maxTokens,
    }
    if (allowTemp && params.temperature !== null) {
      generationConfig.temperature = params.temperature
    }
    if (allowTopP && params.topP !== null) {
      generationConfig.topP = params.topP
    }

    if (thinkingActive) {
      if (caps.thinking_mode === 'gemini_level') {
        generationConfig.thinkingConfig = {
          includeThoughts: true,
          thinkingLevel: resolveGeminiThinkingLevel(
            model.name,
            params.reasoningEffort,
            caps.supported_thinking_levels
          ),
        }
      } else {
        generationConfig.thinkingConfig = {
          includeThoughts: true,
          thinkingBudget: Math.max(
            512,
            Math.floor(params.thinkingBudget || EFFORT_TO_GEMINI_BUDGET[params.reasoningEffort])
          ),
        }
      }
    }

    const body: Record<string, unknown> = {
      contents: turns.map((turn) => ({
        role: turn.role === 'assistant' ? 'model' : 'user',
        parts: [{ text: turn.content }],
      })),
      generationConfig,
    }

    if (systemText) {
      body.systemInstruction = {
        parts: [{ text: systemText }],
      }
    }

    const encodedModel = encodeURIComponent(model.name)
    return {
      path: `${basePath}/v1beta/models/${encodedModel}:streamGenerateContent?alt=sse`,
      body,
    }
  }

  // Default: openai_chat
  const chatMessages: Array<{ role: string; content: string }> = []
  if (systemText) {
    chatMessages.push({ role: 'system', content: systemText })
  }
  for (const turn of turns) {
    chatMessages.push({ role: turn.role, content: turn.content })
  }

  const body: Record<string, unknown> = {
    model: model.name,
    stream: true,
    stream_options: { include_usage: true },
    messages: chatMessages,
  }

  if (isOpenAIReasoningMaxCompletionModel(model.name)) {
    body.max_completion_tokens = maxTokens
  } else {
    body.max_tokens = maxTokens
  }

  if (thinkingActive) {
    if (caps.thinking_mode === 'openai_effort') {
      body.reasoning_effort = params.reasoningEffort
    } else if (caps.thinking_mode === 'gemini_level') {
      body.reasoning_effort = resolveGeminiThinkingLevel(
        model.name,
        params.reasoningEffort,
        caps.supported_thinking_levels
      ).toLowerCase()
    } else if (caps.thinking_mode === 'anthropic_adaptive') {
      body.reasoning_effort =
        params.reasoningEffort === 'xhigh' ? 'max' : params.reasoningEffort
    } else if (
      caps.thinking_mode === 'anthropic_budget' ||
      caps.thinking_mode === 'gemini_budget'
    ) {
      const budget = Math.max(1024, Math.floor(params.thinkingBudget || 8192))
      body.reasoning_effort = budget <= 2048 ? 'low' : budget <= 8192 ? 'medium' : 'high'
    }
  }

  if (allowTemp && params.temperature !== null) {
    body.temperature = params.temperature
  }
  if (allowTopP && params.topP !== null) {
    body.top_p = params.topP
  }

  return {
    path: `${basePath}/v1/chat/completions`,
    body,
  }
}

function num(v: unknown): number | undefined {
  return typeof v === 'number' && Number.isFinite(v) && v >= 0 ? v : undefined
}

function asObj(v: unknown): Record<string, unknown> | null {
  return v !== null && typeof v === 'object' && !Array.isArray(v)
    ? (v as Record<string, unknown>)
    : null
}

/**
 * Stateful SSE frame parser supporting arbitrary UTF-8 chunk boundaries across
 * all 4 Sub2API text protocols.
 */
export class PlaygroundSSEParser {
  private lineBuffer = ''
  private pendingCR = false
  private currentEvent = ''
  private dataLines: string[] = []
  private pendingAnthropicStopReason?: string
  private readonly protocol: PlaygroundProtocol

  constructor(protocol: PlaygroundProtocol) {
    this.protocol = protocol
  }

  push(chunk: string): PlaygroundStreamEvent[] {
    const events: PlaygroundStreamEvent[] = []
    if (!chunk) return events

    let start = 0
    if (this.pendingCR) {
      this.pendingCR = false
      if (chunk[0] === '\n') {
        start = 1
      }
    }

    for (let i = start; i < chunk.length; i++) {
      const ch = chunk[i]
      if (ch === '\r') {
        this.lineBuffer += chunk.slice(start, i)
        this.processLine(this.lineBuffer, events)
        this.lineBuffer = ''
        if (i + 1 < chunk.length) {
          if (chunk[i + 1] === '\n') {
            i++
          }
        } else {
          this.pendingCR = true
        }
        start = i + 1
      } else if (ch === '\n') {
        this.lineBuffer += chunk.slice(start, i)
        this.processLine(this.lineBuffer, events)
        this.lineBuffer = ''
        start = i + 1
      }
    }

    if (start < chunk.length) {
      this.lineBuffer += chunk.slice(start)
    }

    return events
  }

  flush(): PlaygroundStreamEvent[] {
    const events: PlaygroundStreamEvent[] = []
    this.pendingCR = false
    if (this.lineBuffer.length > 0) {
      this.processLine(this.lineBuffer, events)
      this.lineBuffer = ''
    }
    this.dispatchFrame(events)
    return events
  }

  private processLine(line: string, out: PlaygroundStreamEvent[]) {
    if (line === '') {
      this.dispatchFrame(out)
      return
    }
    if (line.startsWith(':')) {
      return
    }
    if (line.startsWith('event:')) {
      this.currentEvent = line.slice(6).trim()
      return
    }
    if (line.startsWith('data:')) {
      const raw = line.slice(5)
      this.dataLines.push(raw.startsWith(' ') ? raw.slice(1) : raw)
    }
  }

  private dispatchFrame(out: PlaygroundStreamEvent[]) {
    if (this.dataLines.length === 0) {
      this.currentEvent = ''
      return
    }
    const eventName = this.currentEvent
    const rawData = this.dataLines.join('\n').trim()
    this.currentEvent = ''
    this.dataLines = []

    if (!rawData) return
    if (rawData === '[DONE]') {
      // `[DONE]` is only a valid terminal sentinel for OpenAI Chat Completions streams.
      // Anthropic requires `message_stop`, OpenAI Responses requires `response.completed`,
      // and Gemini Native requires `candidates[0].finishReason`.
      if (this.protocol === 'openai_chat') {
        out.push({ type: 'done' })
      }
      return
    }

    let parsed: Record<string, unknown>
    try {
      const candidate = JSON.parse(rawData)
      if (!candidate || typeof candidate !== 'object' || Array.isArray(candidate)) {
        return
      }
      parsed = candidate as Record<string, unknown>
    } catch {
      return
    }

    if (eventName === 'error' || parsed.type === 'error' || parsed.error) {
      out.push({
        type: 'error',
        error: normalizePlaygroundError(0, parsed),
      })
      return
    }

    switch (this.protocol) {
      case 'openai_chat':
        this.parseOpenAIChat(parsed, out)
        break
      case 'openai_responses':
        this.parseOpenAIResponses(eventName, parsed, out)
        break
      case 'anthropic_messages':
        this.parseAnthropicMessages(eventName, parsed, out)
        break
      case 'gemini_native':
        this.parseGeminiNative(parsed, out)
        break
    }
  }

  private parseOpenAIChat(data: Record<string, unknown>, out: PlaygroundStreamEvent[]) {
    if (typeof data.model === 'string' && data.model) {
      out.push({ type: 'meta', responseModel: data.model })
    }

    const choices = Array.isArray(data.choices) ? data.choices : []
    const first = asObj(choices[0])
    const delta = asObj(first?.delta)

    if (delta) {
      const reasoning =
        typeof delta.reasoning_content === 'string'
          ? delta.reasoning_content
          : typeof delta.reasoning === 'string'
            ? delta.reasoning
            : ''
      if (reasoning) {
        out.push({ type: 'thinking_delta', text: reasoning })
      }
      if (typeof delta.content === 'string' && delta.content) {
        out.push({ type: 'text_delta', text: delta.content })
      }
    }

    const usage = asObj(data.usage)
    if (usage) {
      const promptDetails = asObj(usage.prompt_tokens_details)
      const completionDetails = asObj(usage.completion_tokens_details)
      out.push({
        type: 'usage',
        inputTokens: num(usage.prompt_tokens) ?? num(usage.input_tokens),
        outputTokens: num(usage.completion_tokens) ?? num(usage.output_tokens),
        cacheReadTokens:
          num(promptDetails?.cached_tokens) ?? num(usage.prompt_cache_hit_tokens),
        cacheCreationTokens: num(usage.prompt_cache_miss_tokens) ? 0 : undefined,
        reasoningTokens: num(completionDetails?.reasoning_tokens),
        inputIncludesCache: true,
      })
    }

    if (typeof first?.finish_reason === 'string' && first.finish_reason) {
      out.push({ type: 'done', finishReason: first.finish_reason })
    }
  }

  private parseOpenAIResponses(
    eventName: string,
    data: Record<string, unknown>,
    out: PlaygroundStreamEvent[]
  ) {
    const type = typeof data.type === 'string' ? data.type : eventName

    if (type === 'response.created' || type === 'response.in_progress') {
      const resp = asObj(data.response)
      if (resp) {
        const responseId = typeof resp.id === 'string' ? resp.id : undefined
        const responseModel = typeof resp.model === 'string' ? resp.model : undefined
        if (responseId || responseModel) {
          out.push({ type: 'meta', responseId, responseModel })
        }
      }
      return
    }

    if (
      type === 'response.reasoning_summary_text.delta' ||
      type === 'response.reasoning_text.delta'
    ) {
      if (typeof data.delta === 'string' && data.delta) {
        out.push({ type: 'thinking_delta', text: data.delta })
      }
      return
    }

    if (type === 'response.output_text.delta') {
      if (typeof data.delta === 'string' && data.delta) {
        out.push({ type: 'text_delta', text: data.delta })
      }
      return
    }

    if (type === 'response.failed') {
      const resp = asObj(data.response)
      out.push({
        type: 'error',
        error: normalizePlaygroundError(0, resp?.error ?? data),
      })
      return
    }

    if (type === 'response.completed' || type === 'response.incomplete') {
      const resp = asObj(data.response)
      if (resp) {
        const responseId = typeof resp.id === 'string' ? resp.id : undefined
        const responseModel = typeof resp.model === 'string' ? resp.model : undefined
        if (responseId || responseModel) {
          out.push({ type: 'meta', responseId, responseModel })
        }
        const usage = asObj(resp.usage)
        if (usage) {
          const inputDetails = asObj(usage.input_tokens_details)
          const outputDetails = asObj(usage.output_tokens_details)
          out.push({
            type: 'usage',
            inputTokens: num(usage.input_tokens),
            outputTokens: num(usage.output_tokens),
            cacheReadTokens: num(inputDetails?.cached_tokens),
            reasoningTokens: num(outputDetails?.reasoning_tokens),
            inputIncludesCache: true,
          })
        }
      }
      const incompleteDetails = asObj(resp?.incomplete_details)
      const incompleteReason =
        typeof incompleteDetails?.reason === 'string' && incompleteDetails.reason.trim()
          ? incompleteDetails.reason.trim()
          : undefined
      out.push({
        type: 'done',
        finishReason:
          type === 'response.incomplete' ? incompleteReason || 'incomplete' : 'stop',
      })
    }
  }

  private parseAnthropicMessages(
    eventName: string,
    data: Record<string, unknown>,
    out: PlaygroundStreamEvent[]
  ) {
    const type = typeof data.type === 'string' ? data.type : eventName

    if (type === 'message_start') {
      const msg = asObj(data.message)
      if (msg) {
        if (typeof msg.model === 'string' && msg.model) {
          out.push({ type: 'meta', responseModel: msg.model })
        }
        const usage = asObj(msg.usage)
        if (usage) {
          const cacheCreation = asObj(usage.cache_creation)
          out.push({
            type: 'usage',
            inputTokens: num(usage.input_tokens),
            outputTokens: num(usage.output_tokens),
            cacheCreationTokens: num(usage.cache_creation_input_tokens),
            cacheReadTokens: num(usage.cache_read_input_tokens),
            cacheCreation5mTokens: num(cacheCreation?.ephemeral_5m_input_tokens),
            cacheCreation1hTokens: num(cacheCreation?.ephemeral_1h_input_tokens),
            inputIncludesCache: false,
          })
        }
      }
      return
    }

    if (type === 'content_block_delta') {
      const delta = asObj(data.delta)
      if (!delta) return
      if (delta.type === 'thinking_delta' && typeof delta.thinking === 'string') {
        out.push({ type: 'thinking_delta', text: delta.thinking })
      } else if (delta.type === 'text_delta' && typeof delta.text === 'string') {
        out.push({ type: 'text_delta', text: delta.text })
      }
      return
    }

    if (type === 'message_delta') {
      const usage = asObj(data.usage)
      if (usage) {
        const cacheCreation = asObj(usage.cache_creation)
        out.push({
          type: 'usage',
          inputTokens: num(usage.input_tokens),
          outputTokens: num(usage.output_tokens),
          cacheCreationTokens: num(usage.cache_creation_input_tokens),
          cacheReadTokens: num(usage.cache_read_input_tokens),
          cacheCreation5mTokens: num(cacheCreation?.ephemeral_5m_input_tokens),
          cacheCreation1hTokens: num(cacheCreation?.ephemeral_1h_input_tokens),
          inputIncludesCache: false,
        })
      }
      const delta = asObj(data.delta)
      if (typeof delta?.stop_reason === 'string' && delta.stop_reason) {
        // Record stop_reason but wait for explicit `message_stop` before signaling completion.
        this.pendingAnthropicStopReason = delta.stop_reason
      }
      return
    }

    if (type === 'message_stop') {
      out.push({ type: 'done', finishReason: this.pendingAnthropicStopReason })
      this.pendingAnthropicStopReason = undefined
    }
  }

  private parseGeminiNative(data: Record<string, unknown>, out: PlaygroundStreamEvent[]) {
    if (typeof data.modelVersion === 'string' && data.modelVersion) {
      out.push({ type: 'meta', responseModel: data.modelVersion })
    }

    const candidates = Array.isArray(data.candidates) ? data.candidates : []
    const first = asObj(candidates[0])
    const content = asObj(first?.content)
    const parts = Array.isArray(content?.parts) ? content.parts : []

    for (const rawPart of parts) {
      const part = asObj(rawPart)
      if (!part || typeof part.text !== 'string' || !part.text) continue
      if (part.thought === true) {
        out.push({ type: 'thinking_delta', text: part.text })
      } else {
        out.push({ type: 'text_delta', text: part.text })
      }
    }

    const meta = asObj(data.usageMetadata)
    if (meta) {
      const thoughts = num(meta.thoughtsTokenCount) ?? 0
      const candidatesTokens = num(meta.candidatesTokenCount) ?? 0
      // Gemini bills thoughts tokens at output token pricing.
      const totalOutput = candidatesTokens + thoughts
      out.push({
        type: 'usage',
        inputTokens: num(meta.promptTokenCount),
        outputTokens: totalOutput > 0 ? totalOutput : undefined,
        reasoningTokens: thoughts > 0 ? thoughts : undefined,
        cacheReadTokens: num(meta.cachedContentTokenCount),
        inputIncludesCache: true,
      })
    }

    const promptFeedback = asObj(data.promptFeedback)
    if (typeof promptFeedback?.blockReason === 'string') {
      const blockReason = promptFeedback.blockReason.trim()
      if (blockReason && blockReason.toUpperCase() !== 'BLOCK_REASON_UNSPECIFIED') {
        out.push({ type: 'done', finishReason: `content_filter:${blockReason}` })
        return
      }
    }

    if (typeof first?.finishReason === 'string' && first.finishReason) {
      out.push({ type: 'done', finishReason: first.finishReason })
    }
  }
}
