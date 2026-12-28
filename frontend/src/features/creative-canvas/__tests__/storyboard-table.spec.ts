import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { shallowRef } from 'vue'
import BoardTopbar from '../BoardTopbar.vue'
import StoryboardTableView from '../StoryboardTableView.vue'
import { createCanvasImageThumbCache, type ImageThumbStatus } from '../imageThumbCache'
import { useCanvasDocOps } from '../useCanvasDocOps'
import type { CreativeCanvas, CanvasDocument } from '../types'

const uid = (n: number) => `b0000000-0000-4000-8000-${String(n).padStart(12, '0')}`
const shot = { id: uid(1), kind: 'video-draft' as const, x: 50, y: 0, title: '甲', prompt: '推近' }
const doc: CanvasDocument = {
  viewport: { x: 0, y: 0, zoom: 1 }, nodes: [
    { id: uid(2), kind: 'group', title: '场一', x: 100, y: 0, width: 750, height: 450 },
    shot, { ...shot, id: uid(3), title: '乙', x: 500 },
    { ...shot, id: uid(4), title: '丙', x: 800 },
    { id: uid(5), kind: 'image', x: -500, y: 0, image: { route: 0, batchId: 'job', itemId: 'img', index: 0 } },
  ], edges: [{ source: uid(5), target: uid(3), role: 'first_frame' }, { source: uid(3), target: shot.id }],
}
const board: CreativeCanvas = { id: uid(6), title: '故事', revision: 1, updated_at: '', document: doc, assets: { [uid(5)]: { available: true } }, attempts: [] }

function setup(initial: { status: ImageThumbStatus; url: string } = { status: 'ready', url: 'blob:frame' }) {
  const live = shallowRef(doc)
  const commit = vi.fn()
  const editor = useCanvasDocOps(shallowRef(board), live, commit)
  const thumbCache = createCanvasImageThumbCache()
  vi.spyOn(thumbCache, 'ensure').mockResolvedValue()
  const thumb = shallowRef(initial)
  vi.spyOn(thumbCache, 'get').mockImplementation(() => thumb.value)
  const wrapper = mount(StoryboardTableView, { props: { doc, board, thumbCache, characterBundles: [],
    onChangeNode: editor.changeNode, onCommitEdit: commit } })
  return { wrapper, live, commit, thumb, thumbCache }
}

describe('分镜表', () => {
  it('首帧等待期间只显示骨架，失败可重试，命中后保留预览事件', async () => {
    const { wrapper, thumb, thumbCache } = setup({ status: 'idle', url: '' })
    const preview = wrapper.get('button.story-preview')
    expect(thumbCache.ensure).toHaveBeenCalledOnce()
    for (const status of ['idle', 'loading'] as const) {
      thumb.value = { status, url: '' }
      await wrapper.vm.$nextTick()
      expect(preview.find('.story-preview-shimmer').exists()).toBe(true)
      expect(preview.text()).toBe('')
    }
    for (const status of ['unavailable', 'error'] as const) {
      thumb.value = { status, url: '' }
      await wrapper.vm.$nextTick()
      expect(preview.text()).toContain('首帧暂不可用')
    }
    await preview.trigger('click')
    expect(thumbCache.ensure).toHaveBeenCalledTimes(2)
    thumb.value = { status: 'ready', url: 'blob:recovered' }
    await wrapper.vm.$nextTick()
    expect(preview.get('img').attributes('src')).toBe('blob:recovered')
    expect(preview.find('.story-preview-shimmer').exists()).toBe(false)
    await preview.trigger('click')
    expect(wrapper.emitted('previewImage')).toEqual([[uid(5)]])
    wrapper.unmount()
  })

  it('按中心点分组，连线优先于横坐标，三项批量操作只带本组 ID', async () => {
    const { wrapper } = setup()
    const groups = wrapper.findAll('section')
    expect(groups[0].text()).toContain('场一')
    expect(groups[0].text()).toContain('已定帧 1')
    expect(groups[1].text()).toContain('未分组镜头')
    expect(groups[1].findAll('tbody tr')).toHaveLength(1)
    const ids = [uid(3), uid(1)]
    for (const [i, name] of ['openBatchKeyframes', 'openBatchQueue', 'openBatchVoiceover'].entries()) {
      await groups[0].findAll('header button')[i].trigger('click')
      expect(wrapper.emitted(name)).toEqual([[ids]])
    }
    const row = groups[0].get('tbody tr')
    await row.get('img').trigger('click')
    expect(wrapper.emitted('previewImage')).toEqual([[uid(5)]])
    await row.get('[data-frame]').trigger('click')
    expect(wrapper.emitted('openBatchKeyframes')?.at(-1)).toEqual([[uid(3)]])
    await row.get('[data-locate]').trigger('click')
    expect(wrapper.emitted('locateNode')).toEqual([[uid(3)]])
    wrapper.unmount()
  })

  it('沿用编辑器行内更新与失焦提交，并反映画布改动', async () => {
    const { wrapper, live, commit } = setup()
    const input = wrapper.get('textarea[aria-label="首帧提示词"]')
    await input.setValue('一叶孤舟')
    await input.trigger('blur')
    expect(live.value.nodes.find(n => n.id === uid(3))?.keyframe_prompt).toBe('一叶孤舟')
    expect(commit).toHaveBeenCalledOnce()
    await wrapper.setProps({ doc: { ...doc, nodes: [{ ...shot, keyframe_prompt: '晨光' }] } })
    expect((wrapper.get('textarea[aria-label="首帧提示词"]').element as HTMLTextAreaElement).value).toBe('晨光')
    await wrapper.setProps({ doc: { ...doc, nodes: [] } })
    await wrapper.get('button').trigger('click')
    expect(wrapper.emitted('openDirector')).toHaveLength(1)
    wrapper.unmount()
  })

  it('仅打开画布后展示可切换的顶栏标签', async () => {
    const wrapper = mount(BoardTopbar, { props: { board, boards: [], title: board.title, dirty: false, busy: false,
      conflict: false, canUndo: false, canRedo: false, canCreateDraft: false, canCompare: false } })
    const tabs = wrapper.findAll('[role="tab"]')
    expect(tabs[0].attributes('aria-selected')).toBe('true')
    await tabs[1].trigger('click')
    expect(wrapper.emitted('update:viewMode')).toEqual([['table']])
    await wrapper.setProps({ viewMode: 'table' })
    expect(tabs[1].attributes('aria-selected')).toBe('true')
    await wrapper.setProps({ board: null })
    expect(wrapper.find('[role="tablist"]').exists()).toBe(false)
    wrapper.unmount()
  })
})
