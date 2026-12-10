import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { initI18n } from '@/i18n'
import { apiClient } from '@/api/client'
import StudioAgentGuide from './StudioAgentGuide.vue'
import { useAppStore } from '@/stores/app'
import type { ApiKey } from '@/types'
import { studioGuide, type StudioGuideKind } from './guides'

vi.mock('@/api/client', () => ({
  apiClient: {
    get: vi.fn(),
    post: vi.fn(),
  },
}))

const mockApiGet = vi.mocked(apiClient.get)
const mockApiPost = vi.mocked(apiClient.post)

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

function findDialogButton(label: string) {
  return [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')]
    .find(button => button.textContent?.trim() === label)
}

async function switchToApiKeyTab() {
  const tab = document.querySelector<HTMLButtonElement>('[role="dialog"] [data-testid="studio-guide-tab-apikey"]')
  expect(tab).not.toBeNull()
  tab!.click()
  await flushPromises()
}

beforeAll(() => initI18n())
beforeEach(() => {
  vi.stubGlobal('fetch', vi.fn(() => { throw new Error('guide must be local') }))
  mockApiGet.mockReset()
  mockApiPost.mockReset()
  mockApiGet.mockResolvedValue({ data: { channels: [], target_channel: null, plain_key: null } })
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe.each(['image', 'video'] as const)('%s studio guide dialog', kind => {
  const label = kind === 'image' ? '生图' : '生视频'

  it('defaults to the one-click AI CLI tab pointing to /cli/skill.md without calling API key settings', async () => {
    const saved = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
    vi.stubGlobal('isSecureContext', true)

    try {
      await open(kind)
      expect(wrapper!.text()).toContain('接入 AI')
      const dialog = document.querySelector('[role="dialog"]')!
      const expectedSkillUrl = `${window.location.origin}/cli/skill.md`

      expect(mockApiGet).not.toHaveBeenCalled()
      expect(dialog.querySelector('[data-testid="studio-guide-tab-cli"]')?.getAttribute('aria-selected')).toBe('true')
      expect(dialog.querySelector('[data-testid="studio-guide-cli-prompt"]')?.textContent).toContain(expectedSkillUrl)
      expect(dialog.querySelector('[data-testid="studio-guide-preview-cli-skill"]')?.getAttribute('href')).toBe(expectedSkillUrl)
      expect(dialog.querySelector('a[href="/settings/cli"]')).not.toBeNull()
      expect(dialog.textContent).not.toMatch(/\.env|SUB2_|sub2|切勿直接粘贴到 AI 聊天框|复制 \.env 行/i)

      dialog.querySelector<HTMLButtonElement>('[data-testid="studio-guide-copy-cli"]')!.click()
      await flushPromises()
      expect(writeText).toHaveBeenCalledTimes(1)
      expect(writeText.mock.calls[0]?.[0]).toContain(expectedSkillUrl)
    } finally {
      if (saved) Object.defineProperty(navigator, 'clipboard', saved)
      else Reflect.deleteProperty(navigator, 'clipboard')
    }
  })

  it('never renders a group selector, raw skill textarea, .env CLI instructions, or sub2 text on the API Key tab', async () => {
    const unifiedGroupId = kind === 'image' ? 45 : 50
    mockApiGet.mockResolvedValue({
      data: {
        channels: [
          { id: unifiedGroupId, name: label, recommended: true },
          { id: unifiedGroupId + 1, name: `${label}其他分组` },
        ],
        target_channel: { id: unifiedGroupId, name: label, recommended: true },
        plain_key: null,
      },
    })

    await open(kind)
    await switchToApiKeyTab()
    expect(wrapper!.text()).toContain('接入 AI')
    const dialog = document.querySelector('[role="dialog"]')!
    expect(dialog.querySelector('textarea')).toBeNull()
    expect(dialog.querySelector('select')).toBeNull()
    expect(dialog.querySelector('button.lg-select-trigger')).toBeNull()
    expect(dialog.textContent).not.toContain(`${label}其他分组`)
    expect(dialog.querySelector('a[href="/keys"]')).not.toBeNull()
    expect(dialog.textContent).toContain('准备 API Key')
    expect(dialog.textContent).toContain('发送 Skill 给 AI')
    expect(dialog.textContent).toContain('复制 Skill 指南')
    expect(dialog.textContent).not.toMatch(/\.env|SUB2_|sub2|切勿直接粘贴到 AI 聊天框|复制 \.env 行/i)
  })

  it('auto-creates and copies the dedicated group key with one click when none exists, then copies without recreating', async () => {
    const saved = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
    vi.stubGlobal('isSecureContext', true)

    const unifiedGroupId = kind === 'image' ? 45 : 50
    const createdSecret = kind === 'image' ? 'sk-img-unified-secret-987654' : 'sk-vid-unified-secret-654321'
    mockApiGet.mockResolvedValue({
      data: {
        channels: [{ id: unifiedGroupId, name: label, recommended: true }],
        target_channel: { id: unifiedGroupId, name: label, recommended: true },
        plain_key: null,
      },
    })
    mockApiPost.mockResolvedValue({
      data: {
        created: true,
        channel: { id: unifiedGroupId, name: label, recommended: true },
        key: {
          id: 88,
          user_id: 1,
          key: createdSecret,
          name: `${label}-AI接入`,
          group_id: unifiedGroupId,
          status: 'active',
          ip_whitelist: [],
          ip_blacklist: [],
          created_at: '2026-12-04T10:00:00Z',
          updated_at: '2026-12-04T10:00:00Z',
        } as ApiKey,
      },
    })

    try {
      await open(kind)
      await switchToApiKeyTab()
      const dialog = document.querySelector('[role="dialog"]')!
      expect(dialog.querySelector('button.lg-select-trigger')).toBeNull()

      // Single button creates and copies key in one click
      dialogButton('创建并复制 Key').click()
      await flushPromises()

      expect(mockApiPost).toHaveBeenCalledTimes(1)
      expect(mockApiPost).toHaveBeenCalledWith(`/studio-agent/${kind}/plain-key`, {})
      expect(writeText).toHaveBeenCalledWith(createdSecret)
      expect(dialog.textContent).toContain('已自动创建')
      expect(dialog.textContent).not.toContain(createdSecret)
      expect(findDialogButton('再建一把')).toBeUndefined()
      expect(findDialogButton('创建并复制 Key')).toBeUndefined()

      // Clicking copy again reuses the created key without calling POST again
      dialogButton('已复制').click()
      await flushPromises()
      expect(mockApiPost).toHaveBeenCalledTimes(1)
      expect(writeText).toHaveBeenCalledTimes(2)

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

  it('shows only a Copy Key action when a dedicated group key already exists and never creates another', async () => {
    const saved = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
    vi.stubGlobal('isSecureContext', true)

    const unifiedGroupId = kind === 'image' ? 45 : 50
    const existingSecret = 'sk-existing-active-11223344'
    mockApiGet.mockResolvedValue({
      data: {
        channels: [
          { id: unifiedGroupId, name: label, recommended: true },
          { id: unifiedGroupId + 9, name: '无关分组' },
        ],
        target_channel: { id: unifiedGroupId, name: label, recommended: true },
        plain_key: {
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
      },
    })

    try {
      await open(kind)
      await switchToApiKeyTab()
      const dialog = document.querySelector('[role="dialog"]')!
      expect(dialog.querySelector('button.lg-select-trigger')).toBeNull()
      expect(dialog.textContent).not.toContain('无关分组')
      expect(dialog.textContent).toContain('已就绪')
      expect(dialog.textContent).toContain('已有聚合Key')
      expect(dialog.textContent).not.toContain(existingSecret)
      expect(findDialogButton('再建一把')).toBeUndefined()
      expect(findDialogButton('一键创建 Key')).toBeUndefined()
      expect(findDialogButton('创建并复制 Key')).toBeUndefined()

      dialogButton('复制 Key').click()
      await flushPromises()
      expect(writeText).toHaveBeenCalledWith(existingSecret)
      expect(mockApiPost).not.toHaveBeenCalled()
    } finally {
      if (saved) Object.defineProperty(navigator, 'clipboard', saved)
      else Reflect.deleteProperty(navigator, 'clipboard')
    }
  })

  it('supports hideTrigger mode controlled via exposed openDialog', async () => {
    await open(kind, true)
    expect(wrapper!.find('button[aria-haspopup="dialog"]').exists()).toBe(false)
    expect(dialogButton('复制给 AI')).toBeDefined()
    await switchToApiKeyTab()
    expect(dialogButton('复制 Skill 指南')).toBeDefined()
  })

  it('copies the skill guide and shows download fallback hint when clipboard is denied', async () => {
    const saved = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
    const writeText = vi.fn().mockResolvedValueOnce(undefined).mockRejectedValueOnce(new Error('denied'))
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
    vi.stubGlobal('isSecureContext', true)
    try {
      await open(kind)
      await switchToApiKeyTab()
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
    await switchToApiKeyTab()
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

  it('uses server-provided custom guide_markdown with resolved {{GATEWAY_V1}} when configured', async () => {
    const saved = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
    vi.stubGlobal('isSecureContext', true)

    mockApiGet.mockResolvedValue({
      data: {
        channels: [],
        target_channel: null,
        plain_key: null,
        guide_markdown: '# Live Custom Skill\nBase: {{GATEWAY_V1}}',
      },
    })
    try {
      await open(kind)
      await switchToApiKeyTab()
      dialogButton('复制 Skill 指南').click()
      await flushPromises()
      expect(writeText).toHaveBeenCalledWith(`# Live Custom Skill\nBase: ${base}`)
    } finally {
      if (saved) Object.defineProperty(navigator, 'clipboard', saved)
      else Reflect.deleteProperty(navigator, 'clipboard')
    }
  })
})
