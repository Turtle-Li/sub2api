import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, ref } from 'vue'
import StudioAgentGuide from './StudioAgentGuide.vue'

const apiGetMock = vi.fn()
const apiPostMock = vi.fn()
const apiDeleteMock = vi.fn()

vi.mock('@/api/client', () => ({
  apiClient: {
    get: (...args: unknown[]) => apiGetMock(...args),
    post: (...args: unknown[]) => apiPostMock(...args),
    delete: (...args: unknown[]) => apiDeleteMock(...args)
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    apiBaseUrl: 'https://api.example.com'
  })
}))

const clipboardResults: boolean[] = []
const clipboardCalls: Array<{ text: string; msg?: string }> = []

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => {
    const copied = ref(false)
    const copyToClipboard = vi.fn(async (text: string, msg?: string) => {
      clipboardCalls.push({ text, msg })
      const ok = clipboardResults.length > 0 ? (clipboardResults.shift() as boolean) : true
      copied.value = ok
      return ok
    })
    return { copyToClipboard, copied }
  }
}))

const BaseDialogStub = defineComponent({
  name: 'BaseDialog',
  props: {
    show: { type: Boolean, required: true },
    title: { type: String, required: true }
  },
  emits: ['close'],
  template: `
    <div v-if="show" data-testid="dialog" :data-title="title">
      <div class="dialog-body"><slot /></div>
      <div class="dialog-footer"><slot name="footer" /></div>
      <button type="button" data-testid="dialog-close" @click="$emit('close')">close</button>
    </div>
  `
})

function mountGuide(kind: 'image' | 'video' = 'image') {
  return mount(StudioAgentGuide, {
    props: { kind },
    global: {
      stubs: {
        BaseDialog: BaseDialogStub,
        Icon: { template: '<span />' },
        RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' }
      }
    }
  })
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

describe('StudioAgentGuide', () => {
  afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); vi.useRealTimers() })
  beforeEach(() => {
    apiGetMock.mockReset()
    apiPostMock.mockReset()
    apiDeleteMock.mockReset()
    clipboardResults.length = 0
    clipboardCalls.length = 0
  })

  it('opens guide without any network request, copies markdown, and falls back to selection on clipboard failure', async () => {
    const wrapper = mountGuide('image')
    const guideBtn = wrapper.findAll('button').find((b) => b.text().includes('AI 调用指南'))!
    await guideBtn.trigger('click')

    expect(apiGetMock).not.toHaveBeenCalled()
    expect(apiPostMock).not.toHaveBeenCalled()
    expect(apiDeleteMock).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="dialog"]').attributes('data-title')).toBe('生图 API 调用指南')

    const textarea = wrapper.find('#guide-image-text').element as HTMLTextAreaElement
    const selectSpy = vi.spyOn(textarea, 'select').mockImplementation(() => {})

    // 成功复制指南
    clipboardResults.push(true)
    await wrapper.findAll('button').find((b) => b.text().includes('复制给 AI'))!.trigger('click')
    await flushPromises()
    expect(clipboardCalls[0].text).toBe(textarea.value)
    expect(wrapper.text()).toContain('已复制')
    expect(apiGetMock).not.toHaveBeenCalled()

    // 剪贴板失败降级
    clipboardResults.push(false)
    await wrapper.findAll('button').find((b) => b.text().includes('已复制') || b.text().includes('复制给 AI'))!.trigger('click')
    await flushPromises()
    expect(selectSpy).toHaveBeenCalled()
    expect(wrapper.text()).toContain('无法使用剪贴板，已选中全文')

    // 下载 .md 无网络请求
    vi.useFakeTimers()
    const createUrlSpy = vi.fn(() => 'blob:guide')
    const revokeSpy = vi.fn()
    vi.stubGlobal('URL', class extends URL {
      static createObjectURL = createUrlSpy
      static revokeObjectURL = revokeSpy
    })
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    await wrapper.findAll('button').find((b) => b.text().includes('下载 .md'))!.trigger('click')
    expect(createUrlSpy).toHaveBeenCalledTimes(1)
    expect(clickSpy).toHaveBeenCalledTimes(1)
    expect(apiGetMock).not.toHaveBeenCalled()

    vi.runOnlyPendingTimers()
    expect(revokeSpy).toHaveBeenCalledWith('blob:guide')
  })

  it('fetches settings only when entering manage keys, supports retry on error, and shows accurate empty state', async () => {
    const wrapper = mountGuide('video')
    apiGetMock.mockRejectedValueOnce({ response: { data: { message: '服务暂不可用' } } })

    const manageBtn = wrapper.findAll('button').find((b) => b.text().includes('管理生视频 Key'))!
    await manageBtn.trigger('click')
    await flushPromises()

    expect(apiGetMock).toHaveBeenCalledTimes(1)
    expect(apiGetMock).toHaveBeenCalledWith('/studio-agent/video/settings')
    expect(wrapper.findAll('[data-testid="dialog"]')).toHaveLength(1)
    expect(wrapper.text()).toContain('服务暂不可用')

    // 重试返回空渠道
    apiGetMock.mockResolvedValueOnce({ data: { channels: [], key: null } })
    await wrapper.findAll('button').find((b) => b.text().includes('重新加载'))!.trigger('click')
    await flushPromises()

    expect(apiGetMock).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('暂无可授权的生视频渠道')
    expect(wrapper.text()).not.toMatch(/JWT|网页钱包/)
  })

  it('enforces max 12 channel selection, guards double-click create, isolates token copy, and clears token on close', async () => {
    const channels = Array.from({ length: 14 }, (_, i) => ({ id: i + 1, name: `渠道-${i + 1}` }))
    apiGetMock.mockResolvedValue({ data: { channels, key: null } })

    const postDeferred = deferred<{ data: { id: number; token: string } }>()
    apiPostMock.mockReturnValueOnce(postDeferred.promise)

    const wrapper = mountGuide('image')
    await wrapper.findAll('button').find((b) => b.text().includes('管理生图 Key'))!.trigger('click')
    await flushPromises()

    const checkboxes = wrapper.findAll('input[type="checkbox"]')
    expect(checkboxes).toHaveLength(14)

    for (let i = 0; i < 12; i++) {
      await checkboxes[i].setValue(true)
    }
    expect(wrapper.text()).toContain('已选 12 / 12')
    expect(checkboxes[12].attributes('disabled')).toBeDefined()
    expect(checkboxes[13].attributes('disabled')).toBeDefined()

    // 双击创建仅触发一次 POST
    const createBtn = wrapper.findAll('button').find((b) => b.text().includes('确认创建 Key'))!
    await createBtn.trigger('click')
    await createBtn.trigger('click')
    expect(apiPostMock).toHaveBeenCalledTimes(1)
    expect(apiPostMock).toHaveBeenCalledWith('/studio-agent/image/keys', {
      group_ids: [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12]
    })

    postDeferred.resolve({ data: { id: 88, token: 'sk-studio-secret-token' } })
    await flushPromises()

    // 一次性显示与复制隔离
    const tokenInput = wrapper.find('input[aria-label="一次性密钥"]').element as HTMLInputElement
    expect(tokenInput.value).toBe('sk-studio-secret-token')

    clipboardResults.push(true, true)
    await wrapper.findAll('button').find((b) => b.text().includes('复制密钥'))!.trigger('click')
    await flushPromises()
    expect(clipboardCalls[0].text).toBe('sk-studio-secret-token')

    // 切回指南后指南复制不含真实 Key
    await wrapper.findAll('[role="tab"]').find((b) => b.text().includes('AI 调用指南'))!.trigger('click')
    await wrapper.findAll('button').find((b) => b.text().includes('复制给 AI'))!.trigger('click')
    await flushPromises()
    expect(clipboardCalls[1].text).not.toContain('sk-studio-secret-token')

    // 再次打开管理面板，不保留上一次密钥
    apiGetMock.mockResolvedValueOnce({ data: { channels, key: { id: 88, channels: channels.slice(0, 12) } } })
    await wrapper.findAll('[role="tab"]').find((b) => b.text().includes('管理生图 Key'))!.trigger('click')
    await flushPromises()
    expect(wrapper.find('input[aria-label="一次性密钥"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('#88')
  })

  it('discards late POST response after dialog closes so token never leaks to next open', async () => {
    const channels = [{ id: 5, name: '生图渠道 A' }]
    apiGetMock.mockResolvedValue({ data: { channels, key: null } })

    const latePost = deferred<{ data: { id: number; token: string } }>()
    apiPostMock.mockReturnValueOnce(latePost.promise)

    const wrapper = mountGuide('image')
    await wrapper.findAll('button').find((b) => b.text().includes('管理生图 Key'))!.trigger('click')
    await flushPromises()

    await wrapper.find('input[type="checkbox"]').setValue(true)
    await wrapper.findAll('button').find((b) => b.text().includes('确认创建 Key'))!.trigger('click')

    // 请求尚未返回时关闭弹窗
    await wrapper.find('[data-testid="dialog-close"]').trigger('click')

    // 迟到的 POST 返回
    latePost.resolve({ data: { id: 99, token: 'sk-late-leaked-token' } })
    await flushPromises()

    // 下一次打开不应出现上次迟到的密钥
    apiGetMock.mockResolvedValueOnce({ data: { channels, key: null } })
    await wrapper.findAll('button').find((b) => b.text().includes('管理生图 Key'))!.trigger('click')
    await flushPromises()
    expect(wrapper.find('input[aria-label="一次性密钥"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('sk-late-leaked-token')
  })

  it('requires explicit revoke confirmation and cancels safely on cancel or dialog close', async () => {
    const channels = [{ id: 1, name: '渠道 1' }]
    apiGetMock.mockResolvedValue({ data: { channels, key: { id: 42, channels } } })
    apiDeleteMock.mockResolvedValue({ data: { revoked: true } })

    const wrapper = mountGuide('video')
    await wrapper.findAll('button').find((b) => b.text().includes('管理生视频 Key'))!.trigger('click')
    await flushPromises()

    // 点击撤销仅打开确认，不发 DELETE
    await wrapper.findAll('button').find((b) => b.text().includes('撤销当前 Key'))!.trigger('click')
    expect(apiDeleteMock).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('确认撤销生视频 Key（#42）')

    // 点击取消不发 DELETE
    await wrapper.findAll('button').find((b) => b.text() === '取消')!.trigger('click')
    expect(apiDeleteMock).not.toHaveBeenCalled()

    // 再次打开确认后直接关窗也不发 DELETE
    await wrapper.findAll('button').find((b) => b.text().includes('撤销当前 Key'))!.trigger('click')
    await wrapper.find('[data-testid="dialog-close"]').trigger('click')
    expect(apiDeleteMock).not.toHaveBeenCalled()

    // 重新打开并确认撤销
    await wrapper.findAll('button').find((b) => b.text().includes('管理生视频 Key'))!.trigger('click')
    await flushPromises()
    await wrapper.findAll('button').find((b) => b.text().includes('撤销当前 Key'))!.trigger('click')
    await wrapper.findAll('button').find((b) => b.text().includes('确认撤销'))!.trigger('click')
    await flushPromises()

    expect(apiDeleteMock).toHaveBeenCalledTimes(1)
    expect(apiDeleteMock).toHaveBeenCalledWith('/studio-agent/video/keys/42')
    expect(wrapper.text()).toContain('选择授权渠道')
  })
})
