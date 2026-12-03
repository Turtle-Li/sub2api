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
  const label = kind === 'image' ? '生图' : '生视频'

  it('renders clean compact two-step UI without raw skill textarea, .env CLI instructions, or sub2 text', async () => {
    await open(kind)
    expect(wrapper!.text()).toContain('接入 AI')
    const dialog = document.querySelector('[role="dialog"]')!
    expect(dialog.querySelector('textarea')).toBeNull()
    expect(dialog.querySelector('a[href="/keys"]')).not.toBeNull()
    expect(dialog.textContent).toContain('准备 API Key')
    expect(dialog.textContent).toContain('发送 Skill 给 AI')
    expect(dialog.textContent).toContain('复制 Skill 指南')
    expect(dialog.textContent).not.toMatch(/\.env|SUB2_|sub2|切勿直接粘贴到 AI 聊天框|复制 \.env 行/i)
  })

  it('uses LiquidSelect for groups, quick-creates a key, copies key separately, and copies skill without leaking key', async () => {
    const saved = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
    vi.stubGlobal('isSecureContext', true)

    const unifiedGroupId = kind === 'image' ? 101 : 202
    const createdSecret = kind === 'image' ? 'sk-img-unified-secret-987654' : 'sk-vid-unified-secret-654321'
    mockApiGet.mockResolvedValue({
      data: {
        channels: [
          { id: unifiedGroupId, name: label, recommended: true },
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
      const selectTrigger = document.querySelector<HTMLButtonElement>('[role="dialog"] button.lg-select-trigger')
      expect(selectTrigger).not.toBeNull()
      expect(selectTrigger?.textContent).toContain(label)

      dialogButton('一键创建 Key').click()
      await flushPromises()

      expect(mockKeysCreate).toHaveBeenCalledWith(`${label}聚合-AI接入`, unifiedGroupId)

      // Copy raw key cleanly
      dialogButton('复制 Key').click()
      await flushPromises()
      expect(writeText).toHaveBeenCalledWith(createdSecret)

      // Copy Skill guide separately; must NEVER contain plaintext key or sub2 branding
      const expectedGuide = studioGuide(kind, base, window.location.origin)
      expect(expectedGuide).not.toContain(createdSecret)
      expect(expectedGuide).not.toMatch(/sub2|SUB2_/i)
      dialogButton('复制 Skill 指南').click()
      await flushPromises()
      expect(writeText).toHaveBeenLastCalledWith(expectedGuide)
    } finally {
      if (saved) Object.defineProperty(navigator, 'clipboard', saved)
      else Reflect.deleteProperty(navigator, 'clipboard')
    }
  })

  it('reuses an existing active key on the recommended group and masks it by default', async () => {
    const unifiedGroupId = kind === 'image' ? 301 : 402
    const existingSecret = 'sk-existing-active-11223344'
    mockApiGet.mockResolvedValue({
      data: {
        channels: [{ id: unifiedGroupId, name: label, recommended: true }],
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
    expect(dialog.textContent).toContain('当前分组已有 Key')
    expect(dialog.textContent).toContain('已有聚合Key')
    expect(dialog.textContent).not.toContain(existingSecret)
    expect(dialogButton('再建一把')).toBeDefined()
    expect(dialogButton('复制 Key')).toBeDefined()
  })

  it('supports hideTrigger mode controlled via exposed openDialog', async () => {
    await open(kind, true)
    expect(wrapper!.find('button[aria-haspopup="dialog"]').exists()).toBe(false)
    expect(dialogButton('复制 Skill 指南')).toBeDefined()
  })

  it('copies the skill guide and shows download fallback hint when clipboard is denied', async () => {
    const saved = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
    const writeText = vi.fn().mockResolvedValueOnce(undefined).mockRejectedValueOnce(new Error('denied'))
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
    vi.stubGlobal('isSecureContext', true)
    try {
      await open(kind)
      const expected = studioGuide(kind, base, window.location.origin)
      dialogButton('复制 Skill 指南').click()
      await flushPromises()
      expect(writeText).toHaveBeenCalledWith(expected)
      dialogButton('已复制 Skill，去发给 AI 吧').click()
      await flushPromises()
      expect(document.body.textContent).toContain('下载 .md')
      expect(fetch).not.toHaveBeenCalled()
    } finally {
      if (saved) Object.defineProperty(navigator, 'clipboard', saved)
      else Reflect.deleteProperty(navigator, 'clipboard')
    }
  })

  it('downloads the Turtle Skill Markdown file without any fetch', async () => {
    let blob: Blob | undefined
    const originalURL = URL
    vi.stubGlobal('URL', class extends originalURL {
      static createObjectURL(value: Blob) { blob = value; return 'blob:guide' }
      static revokeObjectURL() { /* local fixture */ }
    })
    const files: string[] = []
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) { files.push(this.download) })
    await open(kind)
    const expected = studioGuide(kind, base, window.location.origin)
    dialogButton('下载 .md').click()
    expect(files).toEqual([`turtle-${kind}-skill.md`])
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
