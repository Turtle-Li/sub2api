import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { initI18n } from '@/i18n'
import StudioAgentGuide from './StudioAgentGuide.vue'
import { useAppStore } from '@/stores/app'
import { studioGuide, type StudioGuideKind } from './guides'

const base = 'https://gateway.example/v1'
let wrapper: VueWrapper | undefined
function open(kind: StudioGuideKind, hideTrigger = false) {
  const pinia = createPinia()
  setActivePinia(pinia)
  useAppStore().apiBaseUrl = base
  wrapper = mount(StudioAgentGuide, {
    props: { kind, hideTrigger }, attachTo: document.body,
    global: {
      plugins: [pinia],
      stubs: { RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } },
    },
  })
  if (hideTrigger) {
    const vm = wrapper.vm as unknown as { openDialog: () => void }
    vm.openDialog()
    return flushPromises()
  }
  return wrapper.get('button[aria-haspopup="dialog"]').trigger('click')
}
function dialogButton(label: string) {
  const node = [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')]
    .find(button => button.textContent?.trim() === label)
  expect(node).toBeDefined()
  return node!
}

beforeAll(() => initI18n())
beforeEach(() => { vi.stubGlobal('fetch', vi.fn(() => { throw new Error('guide must be local') })) })
afterEach(() => { wrapper?.unmount(); wrapper = undefined; vi.restoreAllMocks(); vi.unstubAllGlobals() })

describe.each(['image', 'video'] as const)('%s studio guide dialog', kind => {
  it('renders a compact trigger and points users to /keys + .env without studio-key management', async () => {
    await open(kind)
    expect(wrapper!.text()).toContain('接入 AI')
    expect(wrapper!.text()).not.toContain('管理生图 Key')
    expect(wrapper!.text()).not.toContain('管理生视频 Key')
    const dialog = document.querySelector('[role="dialog"]')!
    expect(dialog.textContent).toContain('API 密钥')
    expect(dialog.textContent).toContain('.env')
    expect(dialog.textContent).toContain(kind === 'image' ? 'SUB2_IMAGE_API_KEY' : 'SUB2_VIDEO_API_KEY')
    expect(dialog.querySelector('a[href="/keys"]')).not.toBeNull()
    expect(dialog.textContent).not.toMatch(/管理生图 Key|管理生视频 Key/)
  })

  it('supports hideTrigger mode controlled via exposed openDialog', async () => {
    await open(kind, true)
    expect(wrapper!.find('button[aria-haspopup="dialog"]').exists()).toBe(false)
    expect(document.querySelector('[role="dialog"] textarea')).not.toBeNull()
  })

  it('copies exactly the preview; fallback selects the entire guide, without any network operation', async () => {
    const saved = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
    const writeText = vi.fn().mockResolvedValueOnce(undefined).mockRejectedValueOnce(new Error('denied'))
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
    vi.stubGlobal('isSecureContext', true)
    try {
      await open(kind)
      const text = document.querySelector('textarea')!
      const expected = studioGuide(kind, base, window.location.origin)
      expect(text.value).toBe(expected)
      expect(text.readOnly).toBe(true)
      dialogButton('复制给 AI').click(); await flushPromises()
      expect(writeText).toHaveBeenCalledWith(expected)
      dialogButton('已复制').click(); await flushPromises()
      expect(document.body.textContent).toContain('已选中全文')
      expect(text.selectionStart).toBe(0); expect(text.selectionEnd).toBe(expected.length)
      expect(document.activeElement).toBe(text)
      expect(fetch).not.toHaveBeenCalled()
    } finally {
      if (saved) Object.defineProperty(navigator, 'clipboard', saved)
      else Reflect.deleteProperty(navigator, 'clipboard')
    }
  })

  it('downloads just the preview as a Markdown file without a request', async () => {
    let blob: Blob | undefined
    const originalURL = URL
    vi.stubGlobal('URL', class extends originalURL {
      static createObjectURL(value: Blob) { blob = value; return 'blob:guide' }
      static revokeObjectURL() { /* local fixture */ }
    })
    const files: string[] = []
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) { files.push(this.download) })
    await open(kind)
    const expected = document.querySelector('textarea')!.value
    dialogButton('下载 .md').click()
    expect(files).toEqual([`${kind}-studio-guide.md`]); expect(blob?.type).toContain('text/markdown')
    const actual = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader(); reader.onload = () => resolve(String(reader.result)); reader.onerror = reject
      reader.readAsText(blob!)
    })
    expect(actual).toBe(expected); expect(fetch).not.toHaveBeenCalled()
  })
})
