import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { initI18n } from '@/i18n'
import { apiClient } from '@/api/client'
import { keysAPI } from '@/api/keys'
import StudioAgentGuide from './StudioAgentGuide.vue'
import { useAppStore } from '@/stores/app'
import type { ApiKey } from '@/types'
import { studioGuide, type StudioGuideKind } from './guides'

vi.mock('@/api/client', () => ({
  apiClient: {
    get: vi.fn(),
  },
}))

vi.mock('@/api/keys', () => ({
  keysAPI: {
    list: vi.fn(),
    create: vi.fn(),
  },
}))

const mockApiGet = vi.mocked(apiClient.get)
const mockKeysList = vi.mocked(keysAPI.list)
const mockKeysCreate = vi.mocked(keysAPI.create)

const base = 'https://gateway.example/v1'
let wrapper: VueWrapper | undefined

async function open(kind: StudioGuideKind, hideTrigger = false) {
  const pinia = createPinia()
  setActivePinia(pinia)
  useAppStore().apiBaseUrl = base
  wrapper = mount(StudioAgentGuide, {
    props: { kind, hideTrigger },
    attachTo: document.body,
    global: {
      plugins: [pinia],
      stubs: { RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } },
    },
  })
  if (hideTrigger) {
    const vm = wrapper.vm as unknown as { openDialog: () => void }
    vm.openDialog()
  } else {
    await wrapper.get('button[aria-haspopup="dialog"]').trigger('click')
  }
  await flushPromises()
}

function dialogButton(label: string) {
  const node = [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')]
    .find(button => button.textContent?.trim() === label)
  expect(node).toBeDefined()
  return node!
}

beforeAll(() => initI18n())
beforeEach(() => {
  vi.stubGlobal('fetch', vi.fn(() => { throw new Error('guide must be local') }))
  mockApiGet.mockReset()
  mockKeysList.mockReset()
  mockKeysCreate.mockReset()
  // Default: empty channels to verify graceful fallback to /keys link.
  mockApiGet.mockResolvedValue({ data: { channels: [] } })
  mockKeysList.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 10, pages: 0 })
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe.each(['image', 'video'] as const)('%s studio guide dialog', kind => {
  const envVar = kind === 'image' ? 'SUB2_IMAGE_API_KEY' : 'SUB2_VIDEO_API_KEY'
  const label = kind === 'image' ? '生图' : '生视频'

  it('renders a compact trigger and falls back cleanly to /keys + .env when no media group is available', async () => {
    await open(kind)
    expect(wrapper!.text()).toContain('接入 AI')
    expect(wrapper!.text()).not.toContain('管理生图 Key')
    expect(wrapper!.text()).not.toContain('管理生视频 Key')
    const dialog = document.querySelector('[role="dialog"]')!
    expect(dialog.textContent).toContain('API 密钥')
    expect(dialog.textContent).toContain('.env')
    expect(dialog.textContent).toContain(envVar)
    expect(dialog.textContent).toContain('切勿直接粘贴到 AI 聊天框')
    expect(dialog.querySelector('a[href="/keys"]')).not.toBeNull()
    expect(dialog.textContent).not.toMatch(/管理生图 Key|管理生视频 Key/)
  })

  it('supports quick-creating a regular API key bound to the recommended unified group and copies it separately from the AI guide', async () => {
    const saved = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
    vi.stubGlobal('isSecureContext', true)

    const unifiedGroupId = kind === 'image' ? 101 : 202
    const createdSecret = kind === 'image' ? 'sk-img-unified-secret-987654' : 'sk-vid-unified-secret-654321'
    mockApiGet.mockResolvedValue({
      data: {
        channels: [
          { id: unifiedGroupId, name: `${label}聚合分组`, recommended: true },
          { id: unifiedGroupId + 1, name: `${label}备用分组` },
        ],
      },
    })
    mockKeysCreate.mockResolvedValue({
      id: 88,
      user_id: 1,
      key: createdSecret,
      name: `${label}聚合-AI接入`,
      group_id: unifiedGroupId,
      status: 'active',
      ip_whitelist: [],
      ip_blacklist: [],
      created_at: '2026-12-03T10:00:00Z',
      updated_at: '2026-12-03T10:00:00Z',
    } as ApiKey)

    try {
      await open(kind)
      const select = document.querySelector<HTMLSelectElement>(`#guide-${kind}-group`)!
      expect(select).not.toBeNull()
      expect(Number(select.value)).toBe(unifiedGroupId)

      dialogButton(`一键创建${label}聚合 Key`).click()
      await flushPromises()

      expect(mockKeysCreate).toHaveBeenCalledWith(`${label}聚合-AI接入`, unifiedGroupId)

      // Copy .env line independently
      dialogButton('复制 .env 行').click()
      await flushPromises()
      expect(writeText).toHaveBeenCalledWith(`${envVar}=${createdSecret}`)

      // Copy raw key independently
      dialogButton('仅复制 Key').click()
      await flushPromises()
      expect(writeText).toHaveBeenCalledWith(createdSecret)

      // The Markdown guide sent to AI must NEVER contain the plaintext API key
      const guideText = document.querySelector<HTMLTextAreaElement>(`#guide-${kind}-text`)!.value
      expect(guideText).not.toContain(createdSecret)
      dialogButton('复制给 AI').click()
      await flushPromises()
      expect(writeText).toHaveBeenLastCalledWith(guideText)
    } finally {
      if (saved) Object.defineProperty(navigator, 'clipboard', saved)
      else Reflect.deleteProperty(navigator, 'clipboard')
    }
  })

  it('reuses an existing active key on the recommended group without requiring a duplicate key', async () => {
    const unifiedGroupId = kind === 'image' ? 301 : 402
    const existingSecret = 'sk-existing-active-11223344'
    mockApiGet.mockResolvedValue({
      data: {
        channels: [{ id: unifiedGroupId, name: `${label}聚合分组`, recommended: true }],
      },
    })
    mockKeysList.mockResolvedValue({
      items: [
        {
          id: 77,
          user_id: 1,
          key: existingSecret,
          name: '已有聚合Key',
          group_id: unifiedGroupId,
          status: 'active',
          ip_whitelist: [],
          ip_blacklist: [],
          created_at: '2026-12-01T00:00:00Z',
          updated_at: '2026-12-01T00:00:00Z',
        } as ApiKey,
      ],
      total: 1,
      page: 1,
      page_size: 10,
      pages: 1,
    })

    await open(kind)
    const dialog = document.querySelector('[role="dialog"]')!
    expect(dialog.textContent).toContain('当前分组已有可用 Key')
    expect(dialog.textContent).toContain('已有聚合Key')
    expect(dialog.textContent).not.toContain(existingSecret) // Masked by default
    expect(dialogButton('再建一把普通 Key')).toBeDefined()
    expect(dialogButton('复制 .env 行')).toBeDefined()
    expect(dialogButton('仅复制 Key')).toBeDefined()
  })

  it('supports hideTrigger mode controlled via exposed openDialog', async () => {
    await open(kind, true)
    expect(wrapper!.find('button[aria-haspopup="dialog"]').exists()).toBe(false)
    expect(document.querySelector('[role="dialog"] textarea')).not.toBeNull()
  })

  it('copies exactly the preview; fallback selects the entire guide, without any fetch', async () => {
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
      dialogButton('复制给 AI').click()
      await flushPromises()
      expect(writeText).toHaveBeenCalledWith(expected)
      dialogButton('已复制').click()
      await flushPromises()
      expect(document.body.textContent).toContain('已选中全文')
      expect(text.selectionStart).toBe(0)
      expect(text.selectionEnd).toBe(expected.length)
      expect(document.activeElement).toBe(text)
      expect(fetch).not.toHaveBeenCalled()
    } finally {
      if (saved) Object.defineProperty(navigator, 'clipboard', saved)
      else Reflect.deleteProperty(navigator, 'clipboard')
    }
  })

  it('downloads just the preview as a Markdown file without a fetch', async () => {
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
    expect(files).toEqual([`${kind}-studio-guide.md`])
    expect(blob?.type).toContain('text/markdown')
    const actual = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader()
      reader.onload = () => resolve(String(reader.result))
      reader.onerror = reject
      reader.readAsText(blob!)
    })
    expect(actual).toBe(expected)
    expect(fetch).not.toHaveBeenCalled()
  })
})
