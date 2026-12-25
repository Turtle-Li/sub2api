import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '@/api/mediaTools'
import MediaToolsQuickModal from '../MediaToolsQuickModal.vue'
import { plugins, quota, setupLocale } from './fixtures'

const input = new Blob(['original'], { type: 'image/png' })
const output = new Blob(['processed'], { type: 'image/png' })
let wrapper: VueWrapper
beforeAll(setupLocale)
beforeEach(() => {
  vi.spyOn(api, 'getMediaToolsQuota').mockResolvedValue(quota)
  HTMLDialogElement.prototype.showModal = vi.fn()
  URL.createObjectURL = vi.fn(() => 'blob:sample')
  URL.revokeObjectURL = vi.fn()
})
afterEach(() => { wrapper.unmount(); vi.restoreAllMocks() })
async function open(extra = {}) {
  wrapper = mount(MediaToolsQuickModal, { props: { source: input, initialTool: 'remove-bg', ...extra }, global: { plugins: plugins(), stubs: { teleport: true } } })
  await flushPromises()
}
describe('quick tools', () => {
  it('preloads the blob, refreshes quota and downloads or passes only the output', async () => {
    const save = vi.fn(), add = vi.fn()
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    vi.spyOn(api, 'runRemoveBg').mockResolvedValue({ blob: output, model: 'BiRefNet', quota: {} })
    await open({ onSaveToAsset: save, onAddToCanvas: add })
    expect(wrapper.get('img').attributes('src')).toBe('blob:sample')
    expect(wrapper.find('input[type=file]').exists()).toBe(false)
    await wrapper.get('.mt-run').trigger('click')
    await flushPromises()
    expect(api.runRemoveBg).toHaveBeenCalledWith(input, expect.any(AbortSignal))
    expect(api.getMediaToolsQuota).toHaveBeenCalledTimes(2)
    for (const action of wrapper.findAll('.mt-stage button')) { await action.trigger('click'); await flushPromises() }
    expect(click).toHaveBeenCalledOnce()
    expect(save).toHaveBeenCalledWith(output)
    expect(add).toHaveBeenCalledWith(output)
  })
  it.each([['media_tools_busy', '队列已满'], ['media_tools_quota_exceeded', '次数已用完'], ['media_tools_unavailable', '暂不可用']])('shows recoverable %s', async (reason, text) => {
    vi.spyOn(api, 'runRemoveBg').mockRejectedValue({ reason })
    await open()
    await wrapper.get('.mt-run').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toContain(text)
    expect(api.getMediaToolsQuota).toHaveBeenCalledTimes(2)
  })
  it('aborts in-flight work and never displays a late result', async () => {
    vi.spyOn(api, 'runRemoveBg').mockImplementation((_input, signal) => new Promise((_, reject) => signal?.addEventListener('abort', () => reject(new Error()))))
    await open()
    await wrapper.get('.mt-run').trigger('click')
    await wrapper.get('.mt-run').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('已停止等待')
    expect(wrapper.findAll('img')).toHaveLength(1)
  })
  it('renders transcript timing and exports SRT', async () => {
    vi.spyOn(api, 'runTranscribe').mockResolvedValue({ model: 'whisper', text: 'hello', srt: '1\nhello', language: 'en', duration_s: 2, infer_ms: 100, rtf: 0.05,
      segments: [{ id: 0, text: 'hello', start: 0, end: 2, words: [{ word: 'hello', start: 1, end: 2 }] }], quota: quota.stt })
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    await open({ source: new Blob(['ID3'], { type: 'audio/mpeg' }), initialTool: 'transcribe' })
    await wrapper.get('.mt-run').trigger('click')
    await flushPromises()
    expect(wrapper.get('.mt-segments').text()).toContain('hello · 1–2 s')
    await wrapper.get('.mt-stage button:last-child').trigger('click')
    expect(click).toHaveBeenCalledOnce()
  })
})
