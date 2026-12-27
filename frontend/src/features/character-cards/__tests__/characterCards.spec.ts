import { describe, expect, it, beforeEach } from 'vitest'
import {
  buildCharacterPromptInjection,
  buildTurnaroundPrompt,
  consumeCharacterWorkbenchHandoff,
  mergeCharacterPrompt,
  saveCharacterWorkbenchHandoff,
} from '../handoff'
import type { CharacterCardBundle } from '@/types/digitalAsset'

const sampleBundle: CharacterCardBundle = {
  asset: {
    id: 'da_cc_demo01',
    asset_type: 'character_card',
    owner_space: 'personal',
    access_scope: 'personal',
    can_manage: true,
    can_share: true,
    name: '林小雅',
    description: '赛博都市侦探',
    tags: ['电影写实'],
    status: 'ready',
    source_kind: 'native',
    created_at: '2026-12-27T10:00:00Z',
    updated_at: '2026-12-27T10:00:00Z',
  },
  handle: '小雅',
  mention_token: '@小雅',
  role_title: '赛博都市女侦探',
  gender: 'female',
  age_range: '24岁',
  style_tags: ['电影写实', '35mm胶片'],
  appearance_prompt: '齐肩黑直发，琥珀色眼眸，身着米白色风衣',
  negative_prompt: '避免浓妆',
  personality: '冷静克制',
  prompt_snippet: '齐肩黑直发，琥珀色眼眸，身着米白色风衣',
  cover_media: {
    source_asset_id: 'da_cc_demo01',
    source_kind: 'self',
    item_id: 11,
    slot: 'portrait',
    mime_type: 'image/png',
    asset_uri: 'asset://da_cc_demo01#portrait',
    content_path: '/api/v1/assets/da_cc_demo01/items/11/content',
  },
  reference_images: [
    {
      source_asset_id: 'da_cc_demo01',
      source_kind: 'self',
      item_id: 11,
      slot: 'portrait',
      mime_type: 'image/png',
      asset_uri: 'asset://da_cc_demo01#portrait',
      content_path: '/api/v1/assets/da_cc_demo01/items/11/content',
    },
  ],
  plate_video: null,
  voice: {
    voice_id: 'cv_xiaoya',
    voice_asset_id: 'da_v_xiaoya',
    name: '小雅原声',
    style_instruction: '冷静笃定，微带磁性',
    accessible: true,
    source: 'custom_voice',
  },
  completeness: {
    has_portrait: true,
    has_turnaround: false,
    has_plate_video: false,
    has_voice: true,
    has_prompt: true,
    score: 60,
  },
}

beforeEach(() => {
  sessionStorage.clear()
})

describe('Character Card Handoff & Prompt Helpers', () => {
  it('builds structured prompt injection and deduplicates repeated merges', () => {
    const injected = buildCharacterPromptInjection(sampleBundle)
    expect(injected).toContain('@小雅')
    expect(injected).toContain('齐肩黑直发')
    expect(injected).toContain('35mm胶片')

    const mergedOnce = mergeCharacterPrompt('在雨夜霓虹街头行走', sampleBundle)
    expect(mergedOnce).toContain('@小雅')
    expect(mergedOnce).toContain('在雨夜霓虹街头行走')

    const mergedTwice = mergeCharacterPrompt(mergedOnce, sampleBundle)
    expect(mergedTwice).toBe(mergedOnce)
  })

  it('builds professional turnaround sheet prompt', () => {
    const prompt = buildTurnaroundPrompt(sampleBundle)
    expect(prompt).toContain('角色三视图设定板')
    expect(prompt).toContain('林小雅')
    expect(prompt).toContain('齐肩黑直发')
  })

  it('stores and consumes one-shot workbench handoff strictly by accepted target', () => {
    saveCharacterWorkbenchHandoff('audio_tts', sampleBundle)

    // Wrong target must not consume the handoff.
    expect(consumeCharacterWorkbenchHandoff(['image', 'video'])).toBeNull()

    const consumed = consumeCharacterWorkbenchHandoff(['audio_tts'])
    expect(consumed).not.toBeNull()
    expect(consumed?.voice_id).toBe('cv_xiaoya')
    expect(consumed?.voice_style_instruction).toBe('冷静笃定，微带磁性')
    expect(consumed?.reference_images).toHaveLength(1)

    // Second consume returns null.
    expect(consumeCharacterWorkbenchHandoff(['audio_tts'])).toBeNull()
  })
})
