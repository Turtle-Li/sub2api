import { describe, expect, it } from 'vitest'
import { buildProtocolRequest, PlaygroundSSEParser } from '../protocols'
import type { PlaygroundCatalogModel, PlaygroundParams } from '../types'

function makeBaseParams(override?: Partial<PlaygroundParams>): PlaygroundParams {
  return {
    systemPrompt: 'You are a helpful coding assistant.',
    temperature: 0.7,
    topP: 0.9,
    maxTokens: 4096,
    thinkingEnabled: true,
    reasoningEffort: 'high',
    thinkingBudget: 8192,
    promptCachingEnabled: true,
    cacheTTL: '5m',
    ...override,
  }
}

describe('buildProtocolRequest', () => {
  it('builds Anthropic adaptive thinking + last-user-turn cache_control and omits sampling params', () => {
    const model: PlaygroundCatalogModel = {
      name: 'claude-sonnet-4-6',
      platform: 'anthropic',
      supported_protocols: ['anthropic_messages', 'openai_chat'],
      default_protocol: 'anthropic_messages',
      capabilities: {
        supports_thinking: true,
        thinking_mode: 'anthropic_adaptive',
        allows_temperature: true,
        allows_top_p: true,
        forbid_temp_and_top_p_together: true,
        forbid_sampling_when_thinking: true,
        supports_prompt_cache: true,
        prompt_cache_mode: 'anthropic_explicit',
        min_cache_tokens: 1024,
        is_coding_featured: true,
      },
      pricing: null,
      official_pricing: null,
    }

    const req = buildProtocolRequest({
      keyId: 42,
      model,
      protocol: 'anthropic_messages',
      sessionId: 'pg_sess_1',
      turns: [
        { role: 'user', content: 'Turn 1' },
        { role: 'assistant', content: 'Answer 1' },
        { role: 'user', content: 'Turn 2' },
      ],
      params: makeBaseParams({ cacheTTL: '1h' }),
    })

    expect(req.path).toBe('/playground/keys/42/v1/messages')
    expect(req.body.thinking).toEqual({ type: 'adaptive' })
    expect(req.body.output_config).toEqual({ effort: 'high' })
    expect(req.body.temperature).toBeUndefined()
    expect(req.body.top_p).toBeUndefined()
    expect(req.body.system).toEqual([
      {
        type: 'text',
        text: 'You are a helpful coding assistant.',
        cache_control: { type: 'ephemeral', ttl: '1h' },
      },
    ])
    const messages = req.body.messages as Array<{ role: string; content: unknown }>
    expect(messages[0].content).toBe('Turn 1')
    expect(messages[2].content).toEqual([
      {
        type: 'text',
        text: 'Turn 2',
        cache_control: { type: 'ephemeral', ttl: '1h' },
      },
    ])
  })

  it('enforces temperature/top_p mutual exclusion on Anthropic when thinking is off', () => {
    const model: PlaygroundCatalogModel = {
      name: 'claude-3-7-sonnet',
      platform: 'anthropic',
      supported_protocols: ['anthropic_messages'],
      default_protocol: 'anthropic_messages',
      capabilities: {
        supports_thinking: true,
        thinking_mode: 'anthropic_budget',
        allows_temperature: true,
        allows_top_p: true,
        forbid_temp_and_top_p_together: true,
        forbid_sampling_when_thinking: true,
        supports_prompt_cache: true,
        prompt_cache_mode: 'anthropic_explicit',
        min_cache_tokens: 1024,
        is_coding_featured: true,
      },
      pricing: null,
      official_pricing: null,
    }

    const req = buildProtocolRequest({
      keyId: 7,
      model,
      protocol: 'anthropic_messages',
      sessionId: 'pg_sess_2',
      turns: [{ role: 'user', content: 'Hi' }],
      params: makeBaseParams({ thinkingEnabled: false, temperature: 0.4, topP: 0.9 }),
    })

    expect(req.body.temperature).toBe(0.4)
    expect(req.body.top_p).toBeUndefined()
  })

  it('builds OpenAI Responses with reasoning summary and prompt_cache_key, omitting sampling when unsupported', () => {
    const model: PlaygroundCatalogModel = {
      name: 'gpt-5.4-codex',
      platform: 'openai',
      supported_protocols: ['openai_responses', 'openai_chat'],
      default_protocol: 'openai_responses',
      capabilities: {
        supports_thinking: true,
        thinking_mode: 'openai_effort',
        allows_temperature: false,
        allows_top_p: false,
        forbid_temp_and_top_p_together: false,
        forbid_sampling_when_thinking: true,
        supports_prompt_cache: true,
        prompt_cache_mode: 'openai_key',
        min_cache_tokens: 1024,
        is_coding_featured: true,
      },
      pricing: null,
      official_pricing: null,
    }

    const req = buildProtocolRequest({
      keyId: 9,
      model,
      protocol: 'openai_responses',
      sessionId: 'pg_sess_xyz',
      turns: [{ role: 'user', content: 'Implement LRU cache' }],
      params: makeBaseParams({ reasoningEffort: 'xhigh' }),
    })

    expect(req.path).toBe('/playground/keys/9/v1/responses')
    expect(req.body.reasoning).toEqual({ effort: 'xhigh', summary: 'auto' })
    expect(req.body.prompt_cache_key).toBe('pg-pg_sess_xyz')
    expect(req.body.temperature).toBeUndefined()
    expect(req.body.top_p).toBeUndefined()
  })

  it('maps Gemini 3 thinkingLevel strictly to model-supported levels (no MEDIUM on gemini-3-pro-preview)', () => {
    const proPreview: PlaygroundCatalogModel = {
      name: 'gemini-3-pro-preview',
      platform: 'gemini',
      supported_protocols: ['gemini_native', 'openai_chat'],
      default_protocol: 'gemini_native',
      capabilities: {
        supports_thinking: true,
        thinking_mode: 'gemini_level',
        supported_thinking_levels: ['low', 'high'],
        allows_temperature: true,
        allows_top_p: true,
        forbid_temp_and_top_p_together: false,
        forbid_sampling_when_thinking: false,
        supports_prompt_cache: true,
        prompt_cache_mode: 'auto_observed',
        min_cache_tokens: 2048,
        is_coding_featured: true,
      },
      pricing: null,
      official_pricing: null,
    }

    const reqPreview = buildProtocolRequest({
      keyId: 5,
      model: proPreview,
      protocol: 'gemini_native',
      sessionId: 'pg_gem_1',
      turns: [{ role: 'user', content: 'Explain Raft' }],
      params: makeBaseParams({ reasoningEffort: 'medium' }),
    })

    expect(reqPreview.path).toBe(
      '/playground/keys/5/v1beta/models/gemini-3-pro-preview:streamGenerateContent?alt=sse'
    )
    const genPreview = reqPreview.body.generationConfig as Record<string, unknown>
    expect(genPreview.thinkingConfig).toEqual({
      includeThoughts: true,
      thinkingLevel: 'HIGH',
    })

    const pro31: PlaygroundCatalogModel = {
      ...proPreview,
      name: 'gemini-3.1-pro-preview',
      capabilities: {
        ...proPreview.capabilities,
        supported_thinking_levels: ['low', 'medium', 'high'],
      },
    }
    const req31 = buildProtocolRequest({
      keyId: 5,
      model: pro31,
      protocol: 'gemini_native',
      sessionId: 'pg_gem_2',
      turns: [{ role: 'user', content: 'Explain Raft' }],
      params: makeBaseParams({ reasoningEffort: 'medium' }),
    })
    const gen31 = req31.body.generationConfig as Record<string, unknown>
    expect(gen31.thinkingConfig).toEqual({
      includeThoughts: true,
      thinkingLevel: 'MEDIUM',
    })

    // P1-5: When switching Gemini 3 Pro to openai_chat protocol, reasoning_effort must reflect mapped tier
    const reqChatLow = buildProtocolRequest({
      keyId: 5,
      model: proPreview,
      protocol: 'openai_chat',
      sessionId: 'pg_gem_chat_1',
      turns: [{ role: 'user', content: 'Explain Raft' }],
      params: makeBaseParams({ reasoningEffort: 'low' }),
    })
    const reqChatMed = buildProtocolRequest({
      keyId: 5,
      model: proPreview,
      protocol: 'openai_chat',
      sessionId: 'pg_gem_chat_2',
      turns: [{ role: 'user', content: 'Explain Raft' }],
      params: makeBaseParams({ reasoningEffort: 'medium' }),
    })
    expect(reqChatLow.body.reasoning_effort).toBe('low')
    expect(reqChatMed.body.reasoning_effort).toBe('high')
  })
})

describe('PlaygroundSSEParser', () => {
  it('parses split OpenAI Chat SSE chunks with reasoning_content and cached_tokens', () => {
    const parser = new PlaygroundSSEParser('openai_chat')
    const ev1 = parser.push(
      'data: {"model":"deepseek-r1","choices":[{"delta":{"reasoning_content":"Step 1"}}]}\n\n' +
        'data: {"choices":[{"delta":{"content":"Hello '
    )
    const ev2 = parser.push(
      'World"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000,"completion_tokens":50,"prompt_tokens_details":{"cached_tokens":600}}}\n\n' +
        'data: [DONE]\n\n'
    )
    const all = [...ev1, ...ev2, ...parser.flush()]
    expect(all.some((e) => e.type === 'thinking_delta' && e.text === 'Step 1')).toBe(true)
    expect(all.some((e) => e.type === 'text_delta' && e.text === 'Hello World')).toBe(true)
    const usage = all.find((e) => e.type === 'usage')
    expect(usage).toMatchObject({
      inputTokens: 1000,
      outputTokens: 50,
      cacheReadTokens: 600,
      inputIncludesCache: true,
    })
  })

  it('parses OpenAI Responses response.id, reasoning summary, output text, and usage', () => {
    const parser = new PlaygroundSSEParser('openai_responses')
    const events = [
      ...parser.push(
        'event: response.created\ndata: {"type":"response.created","response":{"id":"resp_abc123","model":"gpt-5.4"}}\n\n' +
          'event: response.reasoning_summary_text.delta\ndata: {"type":"response.reasoning_summary_text.delta","delta":"Plan"}\n\n' +
          'event: response.output_text.delta\ndata: {"type":"response.output_text.delta","delta":"Code"}\n\n' +
          'event: response.completed\ndata: {"type":"response.completed","response":{"id":"resp_abc123","usage":{"input_tokens":500,"output_tokens":120,"input_tokens_details":{"cached_tokens":300},"output_tokens_details":{"reasoning_tokens":40}}}}\n\n'
      ),
      ...parser.flush(),
    ]
    expect(events.some((e) => e.type === 'meta' && e.responseId === 'resp_abc123')).toBe(true)
    expect(events.some((e) => e.type === 'thinking_delta' && e.text === 'Plan')).toBe(true)
    expect(events.some((e) => e.type === 'text_delta' && e.text === 'Code')).toBe(true)
    expect(events.find((e) => e.type === 'usage')).toMatchObject({
      inputTokens: 500,
      outputTokens: 120,
      cacheReadTokens: 300,
      reasoningTokens: 40,
      inputIncludesCache: true,
    })
  })

  it('parses Anthropic Messages thinking_delta, 5m/1h cache usage, and requires message_stop for done', () => {
    const parser = new PlaygroundSSEParser('anthropic_messages')
    const partial = [
      ...parser.push(
        'event: message_start\ndata: {"type":"message_start","message":{"model":"claude-sonnet-4-6","usage":{"input_tokens":200,"cache_creation_input_tokens":1200,"cache_read_input_tokens":800,"cache_creation":{"ephemeral_5m_input_tokens":1200}}}}\n\n' +
          'event: content_block_delta\ndata: {"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"Thinking..."}}\n\n' +
          'event: content_block_delta\ndata: {"type":"content_block_delta","delta":{"type":"text_delta","text":"Done!"}}\n\n' +
          'event: message_delta\ndata: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":88}}\n\n'
      ),
    ]
    // Must NOT emit done before explicit message_stop arrives, even if a stray [DONE] frame appears
    expect(partial.some((e) => e.type === 'done')).toBe(false)
    const strayDone = parser.push('data: [DONE]\n\n')
    expect(strayDone.some((e) => e.type === 'done')).toBe(false)

    const finalEvents = [
      ...partial,
      ...parser.push('event: message_stop\ndata: {"type":"message_stop"}\n\n'),
      ...parser.flush(),
    ]
    expect(finalEvents.some((e) => e.type === 'thinking_delta' && e.text === 'Thinking...')).toBe(true)
    expect(finalEvents.some((e) => e.type === 'text_delta' && e.text === 'Done!')).toBe(true)
    expect(finalEvents.find((e) => e.type === 'done')).toMatchObject({
      type: 'done',
      finishReason: 'end_turn',
    })
    const usages = finalEvents.filter((e) => e.type === 'usage')
    expect(usages[0]).toMatchObject({
      inputTokens: 200,
      cacheCreationTokens: 1200,
      cacheReadTokens: 800,
      cacheCreation5mTokens: 1200,
      inputIncludesCache: false,
    })
    expect(usages[1]).toMatchObject({ outputTokens: 88 })
  })

  it('parses Gemini Native thought parts and bills thoughtsTokenCount inside outputTokens', () => {
    const parser = new PlaygroundSSEParser('gemini_native')
    const events = [
      ...parser.push(
        'data: {"modelVersion":"gemini-3-pro","candidates":[{"content":{"parts":[{"thought":true,"text":"Drafting"},{"text":"Final answer"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":900,"candidatesTokenCount":100,"thoughtsTokenCount":50,"cachedContentTokenCount":400}}\n\n'
      ),
      ...parser.flush(),
    ]
    expect(events.some((e) => e.type === 'thinking_delta' && e.text === 'Drafting')).toBe(true)
    expect(events.some((e) => e.type === 'text_delta' && e.text === 'Final answer')).toBe(true)
    expect(events.find((e) => e.type === 'usage')).toMatchObject({
      inputTokens: 900,
      outputTokens: 150,
      reasoningTokens: 50,
      cacheReadTokens: 400,
      inputIncludesCache: true,
    })
  })

  it('preserves all SSE frames when CRLF is split across chunk boundaries', () => {
    const parser = new PlaygroundSSEParser('openai_chat')
    const ev1 = parser.push('data: {"choices":[{"delta":{"content":"Part1"}}]}\r')
    const ev2 = parser.push('\n\r')
    const ev3 = parser.push('\ndata: {"choices":[{"delta":{"content":"Part2"}}]}\r\n\r\ndata: [DONE]\r')
    const ev4 = parser.push('\n\r\n')
    const all = [...ev1, ...ev2, ...ev3, ...ev4, ...parser.flush()]

    const texts = all.filter((e) => e.type === 'text_delta').map((e) => e.text)
    expect(texts).toEqual(['Part1', 'Part2'])
    expect(all.some((e) => e.type === 'done')).toBe(true)
  })
})
