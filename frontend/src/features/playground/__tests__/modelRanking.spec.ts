import { describe, expect, it } from 'vitest'
import { pickLatestModelForGroup, sortModelsLatestFirst } from '../modelRanking'
import type { PlaygroundCatalogGroup, PlaygroundCatalogModel } from '../types'

function makeModel(name: string, platform: string): PlaygroundCatalogModel {
  return {
    name,
    platform,
    supported_protocols: ['openai_responses'],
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
}

describe('modelRanking latest-generation defaults', () => {
  it('ranks GPT 6.3 ahead of older GPT generations and mini/codex variants', () => {
    const sorted = sortModelsLatestFirst([
      makeModel('gpt-5.4', 'openai'),
      makeModel('gpt-5.4-mini', 'openai'),
      makeModel('gpt-6.2-sol', 'openai'),
      makeModel('gpt-6.3-astra', 'openai'),
      makeModel('gpt-6.1-terra', 'openai'),
    ])
    expect(sorted.map((m) => m.name)).toEqual([
      'gpt-6.3-astra',
      'gpt-6.2-sol',
      'gpt-6.1-terra',
      'gpt-5.4',
      'gpt-5.4-mini',
    ])
  })

  it('ranks Gemini 4 Neon ahead of 4 Carbon, 4 Argon, and Gemini 3.x', () => {
    const sortedNeon = sortModelsLatestFirst([
      makeModel('gemini-2.5-pro', 'gemini'),
      makeModel('gemini-3.1-pro', 'gemini'),
      makeModel('gemini-3.8-flash', 'gemini'),
      makeModel('gemini-4-carbon', 'gemini'),
      makeModel('gemini-4-argon', 'gemini'),
      makeModel('gemini-4-neon', 'gemini'),
    ])
    expect(sortedNeon.map((m) => m.name)).toEqual([
      'gemini-4-neon',
      'gemini-4-carbon',
      'gemini-4-argon',
      'gemini-3.8-flash',
      'gemini-3.1-pro',
      'gemini-2.5-pro',
    ])
  })

  it('ranks latest Claude 5.6 generation ahead of 5.5 and 4.6', () => {
    const group: PlaygroundCatalogGroup = {
      id: 101,
      name: 'Claude',
      description: '',
      platform: 'anthropic',
      subscription_type: 'standard',
      rate_multiplier: 0.65,
      peak_rate_enabled: false,
      peak_start: '',
      peak_end: '',
      peak_rate_multiplier: 1,
      is_exclusive: false,
      long_context_pricing_enabled: false,
      has_active_subscription: false,
      models: [
        makeModel('claude-sonnet-4-6', 'anthropic'),
        makeModel('claude-opus-4-6', 'anthropic'),
        makeModel('claude-sonnet-5-5', 'anthropic'),
        makeModel('claude-sonnet-5-6', 'anthropic'),
      ],
    }
    expect(pickLatestModelForGroup(group)?.name).toBe('claude-sonnet-5-6')
  })
})
