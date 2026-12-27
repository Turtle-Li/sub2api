import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import CharacterCastStudio from '../CharacterCastStudio.vue'
import type { CharacterCardBundle } from '@/types/digitalAsset'

vi.mock('@/api/digitalAsset', () => ({
  digitalAssetAPI: {
    fetchAuthorizedBlobUrl: vi.fn().mockResolvedValue(''),
  },
}))

const personalChar: CharacterCardBundle = {
  asset: {
    id: 'da_cc_p1',
    asset_type: 'character_card',
    owner_space: 'personal',
    access_scope: 'personal',
    can_manage: true,
    can_share: true,
    name: '林小雅',
    tags: ['赛博'],
    status: 'ready',
    source_kind: 'native',
    created_at: '2026-12-27T10:00:00Z',
    updated_at: '2026-12-27T10:00:00Z',
  },
  handle: '小雅',
  mention_token: '@小雅',
  role_title: '都市女侦探',
  gender: 'female',
  age_range: '24岁',
  style_tags: ['电影写实'],
  appearance_prompt: '齐肩黑直发，米色风衣',
  reference_images: [],
  voice: {
    voice_id: 'cv_1',
    name: '小雅声纹',
    accessible: true,
    source: 'custom_voice',
  },
  completeness: {
    has_portrait: true,
    has_turnaround: true,
    has_plate_video: false,
    has_voice: true,
    has_prompt: true,
    score: 80,
  },
}

const teamChar: CharacterCardBundle = {
  ...personalChar,
  asset: {
    ...personalChar.asset,
    id: 'da_cc_t1',
    owner_space: 'team',
    access_scope: 'team',
    owner_team_name: '品牌视觉组',
    name: '星河主播',
  },
  handle: '星河',
  mention_token: '@星河',
  role_title: '品牌官方数字人',
  completeness: {
    has_portrait: true,
    has_turnaround: false,
    has_plate_video: true,
    has_voice: true,
    has_prompt: true,
    score: 80,
  },
}

describe('CharacterCastStudio', () => {
  it('renders cast posters, filters by space & search query, and emits launch events', async () => {
    const wrapper = mount(CharacterCastStudio, {
      props: {
        characters: [personalChar, teamChar],
        loading: false,
        disabled: false,
      },
    })

    expect(wrapper.text()).toContain('林小雅')
    expect(wrapper.text()).toContain('@小雅')
    expect(wrapper.text()).toContain('星河主播')
    expect(wrapper.text()).toContain('团队 · 品牌视觉组')

    // Filter to team-owned only
    const tabs = wrapper.findAll('[role="tab"]')
    const teamTab = tabs.find(t => t.text().includes('团队自有'))
    expect(teamTab).toBeTruthy()
    await teamTab!.trigger('click')
    expect(wrapper.text()).toContain('星河主播')
    expect(wrapper.text()).not.toContain('林小雅')

    // Reset to all & search by @handle
    await tabs[0]!.trigger('click')
    await wrapper.get('input[type="search"]').setValue('@小雅')
    expect(wrapper.text()).toContain('林小雅')
    expect(wrapper.text()).not.toContain('星河主播')

    // Emit launch event from card footer
    const launchBtns = wrapper.get('[data-test="character-card-da_cc_p1"]').findAll('.cc-launch-btn')
    await launchBtns[0]!.trigger('click')
    expect(wrapper.emitted('launch')?.[0]).toEqual(['image', personalChar])

    // Emit create event
    await wrapper.get('[data-test="open-create-character-card-btn"]').trigger('click')
    expect(wrapper.emitted('create')).toHaveLength(1)
  })
})
