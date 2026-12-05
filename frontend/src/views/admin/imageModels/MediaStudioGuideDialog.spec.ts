import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  getMediaStudioAgentGuide,
  updateMediaStudioAgentGuide,
  type MediaStudioAgentGuideSnapshot,
} from '@/api/admin/mediaStudio'
import { defaultStudioGuideTemplate } from '@/features/studio-ui/guides'
import MediaStudioGuideDialog from './MediaStudioGuideDialog.vue'

vi.mock('@/api/admin/mediaStudio', () => ({
  getMediaStudioAgentGuide: vi.fn(),
  updateMediaStudioAgentGuide: vi.fn(),
}))

const mockGet = vi.mocked(getMediaStudioAgentGuide)
const mockPut = vi.mocked(updateMediaStudioAgentGuide)

const rev0 = '0'.repeat(64)
const rev1 = 'a'.repeat(64)
const rev2 = 'b'.repeat(64)

function findDialogButton(text: string): HTMLButtonElement {
  const btn = [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')]
    .find(el => el.textContent?.trim() === text)
  expect(btn, `expected button "${text}"`).toBeDefined()
  return btn!
}

describe('MediaStudioGuideDialog', () => {
  beforeEach(() => {
    vi.resetAllMocks()
  })

  afterEach(() => {
    document.body.innerHTML = ''
    vi.restoreAllMocks()
  })

  it('loads default template when uncustomized, saves custom guide, and resets to built-in default', async () => {
    const initial: MediaStudioAgentGuideSnapshot = {
      kind: 'image',
      markdown: '',
      customized: false,
      revision: rev0,
    }
    const saved: MediaStudioAgentGuideSnapshot = {
      kind: 'image',
      markdown: '# 自定义生图指南\n{{GATEWAY_V1}}',
      customized: true,
      revision: rev1,
    }
    const reset: MediaStudioAgentGuideSnapshot = {
      kind: 'image',
      markdown: '',
      customized: false,
      revision: rev2,
    }

    mockGet.mockResolvedValueOnce(initial)
    mockPut.mockResolvedValueOnce(saved).mockResolvedValueOnce(reset)
    vi.spyOn(window, 'confirm').mockReturnValue(true)

    const wrapper = mount(MediaStudioGuideDialog, {
      props: { show: true, initialKind: 'image' },
      attachTo: document.body,
    })
    await flushPromises()

    expect(mockGet).toHaveBeenCalledWith('image', expect.any(AbortSignal))
    const textarea = document.querySelector<HTMLTextAreaElement>('[role="dialog"] textarea')!
    expect(textarea.value).toBe(defaultStudioGuideTemplate('image'))
    expect(findDialogButton('恢复内置默认').disabled).toBe(true)
    expect(findDialogButton('保存并立即生效').disabled).toBe(true)

    textarea.value = '# 自定义生图指南\n{{GATEWAY_V1}}'
    textarea.dispatchEvent(new Event('input'))
    await flushPromises()

    expect(findDialogButton('保存并立即生效').disabled).toBe(false)
    findDialogButton('保存并立即生效').click()
    await flushPromises()

    expect(mockPut).toHaveBeenNthCalledWith(1, {
      kind: 'image',
      markdown: '# 自定义生图指南\n{{GATEWAY_V1}}',
      expected_revision: rev0,
    })
    expect(document.body.textContent).toContain('已自定义覆盖（即时生效）')
    expect(findDialogButton('恢复内置默认').disabled).toBe(false)

    findDialogButton('恢复内置默认').click()
    await flushPromises()

    expect(mockPut).toHaveBeenNthCalledWith(2, {
      kind: 'image',
      markdown: '',
      expected_revision: rev1,
    })
    expect(textarea.value).toBe(defaultStudioGuideTemplate('image'))
    expect(document.body.textContent).toContain('当前使用内置默认模板')

    wrapper.unmount()
  })

  it('preserves draft on 409 revision conflict and allows reloading latest server content', async () => {
    mockGet
      .mockResolvedValueOnce({ kind: 'video', markdown: '# Old', customized: true, revision: rev0 })
      .mockResolvedValueOnce({ kind: 'video', markdown: '# Remote Newer', customized: true, revision: rev1 })
    mockPut.mockRejectedValueOnce({ status: 409, reason: 'STUDIO_AGENT_GUIDE_CHANGED' })

    const wrapper = mount(MediaStudioGuideDialog, {
      props: { show: true, initialKind: 'video' },
      attachTo: document.body,
    })
    await flushPromises()

    const textarea = document.querySelector<HTMLTextAreaElement>('[role="dialog"] textarea')!
    textarea.value = '# My Draft'
    textarea.dispatchEvent(new Event('input'))
    await flushPromises()

    findDialogButton('保存并立即生效').click()
    await flushPromises()

    expect(document.body.textContent).toContain('其他管理员刚刚更新了此指南')
    expect(textarea.value).toBe('# My Draft')

    findDialogButton('重新加载服务端版本').click()
    await flushPromises()
    expect(textarea.value).toBe('# Remote Newer')

    wrapper.unmount()
  })
})
