import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import GroupBadge from '../GroupBadge.vue'
import GroupOptionItem from '../GroupOptionItem.vue'

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => {
        const map: Record<string, string> = {
          'admin.bundles.userKey.suiteBadge': '聚合',
          'admin.bundles.capabilities.chat': '对话',
          'admin.bundles.capabilities.image': '生图',
          'admin.bundles.capabilities.video': '生视频',
          'admin.bundles.capabilities.tts': '配音',
          'admin.groups.rateLabel': '倍率',
        }
        return map[key] ?? key
      },
    }),
  }
})

describe('Bundle group display in GroupOptionItem and GroupBadge', () => {
  it('renders capability badges and bundle tag instead of 1x rate in GroupOptionItem', () => {
    setActivePinia(createPinia())
    const wrapper = mount(GroupOptionItem, {
      props: {
        name: '视频创作',
        platform: 'openai',
        isBundle: true,
        bundleCapabilities: ['chat', 'image', 'video', 'tts'],
        rateMultiplier: 1,
        description: '对话脚本、生图、生视频与配音一站式聚合',
      },
      global: { stubs: { PlatformIcon: true } },
    })

    expect(wrapper.text()).toContain('视频创作')
    expect(wrapper.text()).toContain('聚合')
    expect(wrapper.text()).toContain('对话')
    expect(wrapper.text()).toContain('生图')
    expect(wrapper.text()).toContain('生视频')
    expect(wrapper.text()).toContain('配音')
    expect(wrapper.text()).not.toContain('1x 倍率')
  })

  it('renders inline capability pills on GroupBadge when showCapabilities is true', () => {
    setActivePinia(createPinia())
    const wrapper = mount(GroupBadge, {
      props: {
        name: '视频创作',
        platform: 'openai',
        isBundle: true,
        bundleCapabilities: ['chat', 'image', 'video', 'tts'],
        showCapabilities: true,
        rateMultiplier: 1,
      },
      global: { stubs: { PlatformIcon: true } },
    })

    expect(wrapper.text()).toContain('视频创作')
    expect(wrapper.text()).toContain('对话')
    expect(wrapper.text()).toContain('生图')
    expect(wrapper.text()).toContain('生视频')
    expect(wrapper.text()).toContain('配音')
    expect(wrapper.text()).not.toContain('1x')
  })
})
