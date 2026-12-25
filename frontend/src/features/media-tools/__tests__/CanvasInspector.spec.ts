import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import * as api from '@/api/mediaTools'
import CanvasInspector from '@/features/creative-canvas/CanvasInspector.vue'
import { createWorkspaceDurationStore } from '@/features/video-studio/mediaDuration'
import type { CanvasNodeDoc } from '@/features/creative-canvas/types'
import type { VideoJob } from '@/features/video-studio/api'
import { plugins, quota, setupLocale } from './fixtures'

const image = { route: 0, batchId: 'job', itemId: 'item', index: 0 }
let wrapper: VueWrapper
beforeAll(setupLocale)
afterEach(() => { wrapper.unmount(); vi.restoreAllMocks() })
function inspect(node: Partial<CanvasNodeDoc>, available = true) {
  vi.spyOn(api, 'getMediaToolsQuota').mockResolvedValue(quota)
  wrapper = mount(CanvasInspector, {
    props: {
      node: { id: 'n1', kind: 'image', x: 0, y: 0, ...node },
      asset: { available, job: node.kind === 'video' ? { id: 'job', status: 'completed' } as VideoJob : undefined },
      sourceNode: null, branchCount: 0, takes: [], durations: createWorkspaceDurationStore(),
    },
    attachTo: document.body, global: { plugins: plugins(), stubs: { NodeVoiceoverSection: true, NodeDigitalHumanSection: true } },
  })
}
const menu = () => document.querySelector('.media-tools-menu')
async function toggle() {
  await wrapper.get('[data-media-tools]').trigger('click')
  await flushPromises()
}
describe('inspector free tools', () => {
  it('groups the three actions, handles Escape and outside clicks, and emits a selection', async () => {
    inspect({ image })
    expect(wrapper.findAll('[data-media-tools]')).toHaveLength(1)
    expect(menu()).toBeNull()
    await toggle()
    expect(menu()?.querySelectorAll('button')).toHaveLength(3)
    expect(menu()?.textContent).toContain('图片剩余 13/17')
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(menu()).toBeNull()
    await toggle()
    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    await flushPromises()
    expect(menu()).toBeNull()
    await toggle()
    menu()!.querySelectorAll('button')[1].click()
    expect(wrapper.emitted('mediaTool')).toEqual([['n1', 'inpaint']])
  })
  it('does not offer unavailable images', () => {
    inspect({ image }, false)
    expect(wrapper.find('[data-media-tools]').exists()).toBe(false)
  })
  it.each([{ kind: 'video' as const }, { voiceover_audio_id: 'voice' }])('offers transcription for %o', async node => {
    inspect(node)
    await toggle()
    expect(menu()?.querySelectorAll('button')).toHaveLength(1)
    expect(menu()?.textContent).toContain('转写剩余 7/9')
    menu()!.querySelector('button')!.click()
    expect(wrapper.emitted('mediaTool')).toEqual([['n1', 'transcribe']])
  })
})
