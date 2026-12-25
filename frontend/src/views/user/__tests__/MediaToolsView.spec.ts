import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '@/api/mediaTools'
import { plugins, quota, setupLocale } from '@/features/media-tools/__tests__/fixtures'
import MediaToolsView from '../MediaToolsView.vue'

vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
let wrapper: VueWrapper
beforeAll(setupLocale)
beforeEach(() => { vi.spyOn(api, 'getMediaToolsQuota').mockResolvedValue(quota) })
afterEach(() => { wrapper.unmount(); vi.restoreAllMocks() })
async function open() {
  wrapper = mount(MediaToolsView, { attachTo: document.body, global: { plugins: plugins() } })
  await flushPromises()
}
describe('media workbench', () => {
  it('switches four modes and uses the current account limits', async () => {
    await open()
    expect(wrapper.text()).toContain('今日图片 13/17 · 转写 7/9')
    expect(wrapper.text()).toContain('3 MiB')
    expect(wrapper.findAll('[data-tool]')).toHaveLength(4)
    for (const [tool, label] of [['remove-bg', '透明'], ['inpaint', '撤销一笔'], ['face-restore', '修复强度'], ['transcribe', '词级时间戳']]) {
      await wrapper.get(`[data-tool="${tool}"]`).trigger('click')
      expect(wrapper.get('.mt-rail').text()).toContain(label)
    }
    expect(wrapper.get('.mt-rail').text()).toContain('7 MiB')
    expect(wrapper.get('.mt-progress').text()).toContain('7/9')
  })
  it('disables uploads when the service is off and allows recovery', async () => {
    vi.mocked(api.getMediaToolsQuota).mockResolvedValueOnce({ ...quota, enabled: false })
    await open()
    expect(wrapper.get('[role="alert"]').text()).toContain('暂未开启')
    expect(wrapper.find('input[type=file]').exists()).toBe(false)
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(wrapper.find('input[type=file]').exists()).toBe(true)
  })
  it('shows the five CLI commands and both gateway examples', async () => {
    await open()
    await wrapper.get('.mt-guide-trigger').trigger('click')
    await flushPromises()
    const dialog = document.querySelector('[role="dialog"]')!
    expect(dialog.textContent).toContain('ttapi guide --topic tools')
    for (const tool of ['quota', ...api.imageTools, 'transcribe']) expect(dialog.textContent).toContain(`ttapi tools ${tool}`)
    dialog.querySelectorAll<HTMLButtonElement>('.mt-actions button')[1].click()
    await flushPromises()
    for (const part of ['/v1/audio/transcriptions', 'whisper-turbo-free', 'sensevoice-free']) expect(dialog.textContent).toContain(part)
  })
})
