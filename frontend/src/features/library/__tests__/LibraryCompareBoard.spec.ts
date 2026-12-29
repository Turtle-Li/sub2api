import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import LibraryCompareBoard from '../LibraryCompareBoard.vue'
import LibraryExcludedBanner from '../LibraryExcludedBanner.vue'

const copyMock = vi.fn()
vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copyToClipboard: copyMock }),
}))

describe('LibraryCompareBoard & LibraryExcludedBanner', () => {
  it('renders structured card fields, emits actions, and handles copy link safely', async () => {
    copyMock.mockReset()
    const wrapper = mount(LibraryCompareBoard, {
      props: {
        items: [
          {
            tab: 'skills',
            item: {
              id: 'skill:vue-ui',
              name: 'Vue Kit',
              card_tier: 'S',
              tier: 'T1',
              badge: '值得装',
              stack: ['vue', 'tailwind'],
              license: 'MIT',
              flags: ['需点名调用'],
              card_best_for: 'Vue 落地页',
              card_avoid: '不适合 React',
              install_cmd: 'npx skills add demo/vue-kit',
            },
          },
          {
            tab: 'skills',
            item: {
              id: 'skill:web-any',
              name: 'Web Any',
              card_tier: 'A',
              stack: ['web-any'],
            },
          },
        ],
      },
      global: {
        stubs: { LibraryMedia: true },
      },
    })

    expect(wrapper.text()).toContain('对比看板')
    expect(wrapper.text()).toContain('2 / 6')
    expect(wrapper.text()).toContain('S · T1 · 值得装')
    expect(wrapper.text()).toContain('vue · tailwind')
    expect(wrapper.text()).toContain('需点名调用')
    expect(wrapper.text()).toContain('npx skills add demo/vue-kit')

    const copyBtn = wrapper.findAll('button').find(b => b.text() === '复制对比链接')
    expect(copyBtn).toBeTruthy()
    await copyBtn!.trigger('click')
    expect(copyMock).toHaveBeenCalledWith(expect.stringContaining('/library/skills?pick=skill:vue-ui,skill:web-any'), '已复制对比链接')

    const removeBtn = wrapper.find('button[aria-label="移除 Vue Kit"]')
    await removeBtn.trigger('click')
    expect(wrapper.emitted('remove')).toEqual([['skill:vue-ui']])
  })

  it('does not throw when copyLink is triggered with empty items', async () => {
    copyMock.mockReset()
    const wrapper = mount(LibraryCompareBoard, {
      props: { items: [] },
      global: { stubs: { LibraryMedia: true } },
    })
    const copyBtn = wrapper.findAll('button').find(b => b.text() === '复制对比链接')
    await copyBtn!.trigger('click')
    expect(copyMock).not.toHaveBeenCalled()
  })

  it('renders excluded warning details and emits alternative open/compare events', async () => {
    const alt = { id: 'skill:impeccable', name: 'Impeccable' }
    const wrapper = mount(LibraryExcludedBanner, {
      props: {
        picked: [],
        warnings: [
          {
            slug: 'superdesign',
            name: 'superdesign',
            repo: 'superdesigndev/superdesign',
            exclude_reason: '仓库已归档不再维护',
            alternative_guidance: '改用 Impeccable',
            alternatives: [alt],
          },
        ],
      },
    })

    expect(wrapper.text()).toContain('官方避坑提醒')
    expect(wrapper.text()).toContain('仓库已归档不再维护')
    const buttons = wrapper.findAll('.pair button')
    expect(buttons).toHaveLength(2)
    await buttons[0].trigger('click')
    await buttons[1].trigger('click')
    expect(wrapper.emitted('open-item')).toEqual([['skill:impeccable']])
    expect(wrapper.emitted('add-compare')).toEqual([[alt]])
  })
})
