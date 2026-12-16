import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import CLIOAuthDeviceView from '../CLIOAuthDeviceView.vue'
import type { CLIDevicePreview } from '@/api/cli'

const { auth, app, previewDeviceAuthorization, decideDeviceAuthorization } = vi.hoisted(() => ({
  auth: { isAdmin: false, user: { email: 'linux@example.com', username: 'LinuxUser' } },
  app: {
    siteName: 'My Studio',
    cachedPublicSettings: null as null | { site_name?: string },
    fetchPublicSettings: vi.fn()
  },
  previewDeviceAuthorization: vi.fn(),
  decideDeviceAuthorization: vi.fn()
}))

vi.mock('@/api/cli', () => ({
  cliAPI: { previewDeviceAuthorization, decideDeviceAuthorization }
}))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/stores/app', () => ({ useAppStore: () => app }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, locale: { value: 'zh' } }) }))
vi.mock('@/utils/format', () => ({ formatDate: (value: string) => value }))

const mockPreview: CLIDevicePreview = {
  client_id: 'sub2_cli',
  client_name: 'Sub2 Creative CLI',
  resource: 'urn:sub2api:cli:v1',
  user_code: 'ABCDE-FGHJK',
  device_name: 'Linux amd64 · Remote CLI',
  requested_scopes: [
    {
      id: 'account:read',
      label_zh: '账号摘要',
      label_en: 'Account summary',
      description_zh: '查看余额与可用能力',
      description_en: 'View balances',
      read_only: true
    },
    {
      id: 'media:image:create',
      label_zh: '生成图片',
      label_en: 'Generate images',
      description_zh: '提交付费生图任务',
      description_en: 'Submit image jobs',
      read_only: false
    },
    {
      id: 'canvas:delete',
      label_zh: '删除画布',
      label_en: 'Delete canvases',
      description_zh: '删除自己的画布',
      description_en: 'Delete canvases',
      read_only: false,
      destructive: true
    }
  ],
  created_at: '2026-12-16T10:00:00Z',
  expires_at: '2026-12-16T10:10:00Z',
  preview_token: 'signed-preview-token'
}

const mounted: VueWrapper[] = []

function render() {
  const wrapper = mount(CLIOAuthDeviceView, {
    global: { stubs: { RouterLink: true } }
  })
  mounted.push(wrapper)
  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  previewDeviceAuthorization.mockResolvedValue({ ...mockPreview })
  decideDeviceAuthorization.mockResolvedValue({ approved: true, grant_id: 'grant-1', scopes: ['account:read'] })
})

afterEach(() => {
  mounted.splice(0).forEach(w => w.unmount())
})

describe('CLIOAuthDeviceView', () => {
  it('requires manual code entry, defaults non-destructive scopes checked, allows unchecking, requires self-confirmation, and avoids sub2 branding', async () => {
    const wrapper = render()
    await flushPromises()

    // Never auto-looks up code on mount.
    expect(previewDeviceAuthorization).not.toHaveBeenCalled()

    const input = wrapper.get('[data-testid="device-code-input"]')
    await input.setValue('abcdefghjk')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(previewDeviceAuthorization).toHaveBeenCalledWith('ABCDE-FGHJK')
    expect(wrapper.get('[data-testid="verified-user-code"]').text()).toBe('ABCDE-FGHJK')
    expect(wrapper.text().toLowerCase()).not.toContain('sub2')

    // Destructive scope is unchecked by default, non-destructive scopes are checked.
    const accountBox = wrapper.get('[data-testid="scope-checkbox-account:read"]').element as HTMLInputElement
    const imageBox = wrapper.get('[data-testid="scope-checkbox-media:image:create"]').element as HTMLInputElement
    const deleteBox = wrapper.get('[data-testid="scope-checkbox-canvas:delete"]').element as HTMLInputElement
    expect(accountBox.checked).toBe(true)
    expect(imageBox.checked).toBe(true)
    expect(deleteBox.checked).toBe(false)

    // User unchecks image creation.
    await wrapper.get('[data-testid="scope-checkbox-media:image:create"]').setValue(false)

    // Attempting to approve without self-confirmation shows error and does not call API.
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(decideDeviceAuthorization).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('cli.deviceConfirmRequired')

    // Check self-confirmation and approve.
    await wrapper.get('[data-testid="confirm-self-checkbox"]').setValue(true)
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(decideDeviceAuthorization).toHaveBeenCalledWith({
      user_code: 'ABCDE-FGHJK',
      preview_token: 'signed-preview-token',
      approved: true,
      scopes: ['account:read']
    })
    expect(wrapper.find('[data-testid="device-completed-state"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('cli.deviceApprovedTitle')
  })

  it('supports explicit denial without requiring self-confirmation', async () => {
    decideDeviceAuthorization.mockResolvedValueOnce({ approved: false })
    const wrapper = render()
    await flushPromises()

    await wrapper.get('[data-testid="device-code-input"]').setValue('ABCDE-FGHJK')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    await wrapper.get('[data-testid="deny"]').trigger('click')
    await flushPromises()

    expect(decideDeviceAuthorization).toHaveBeenCalledWith({
      user_code: 'ABCDE-FGHJK',
      preview_token: 'signed-preview-token',
      approved: false,
      scopes: []
    })
    expect(wrapper.text()).toContain('cli.deviceDeniedTitle')
  })

  it('leaves destructive-only requests completely unchecked until explicitly selected', async () => {
    previewDeviceAuthorization.mockResolvedValueOnce({
      ...mockPreview,
      requested_scopes: [
        {
          id: 'canvas:delete',
          label_zh: '删除画布',
          label_en: 'Delete canvases',
          description_zh: '删除自己的画布',
          description_en: 'Delete canvases',
          read_only: false,
          destructive: true
        },
        {
          id: 'voice:delete',
          label_zh: '删除声纹',
          label_en: 'Delete voices',
          description_zh: '移除自定义声纹',
          description_en: 'Remove voices',
          read_only: false,
          destructive: true
        }
      ]
    })
    const wrapper = render()
    await flushPromises()

    await wrapper.get('[data-testid="device-code-input"]').setValue('ABCDE-FGHJK')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    const cBox = wrapper.get('[data-testid="scope-checkbox-canvas:delete"]').element as HTMLInputElement
    const vBox = wrapper.get('[data-testid="scope-checkbox-voice:delete"]').element as HTMLInputElement
    expect(cBox.checked).toBe(false)
    expect(vBox.checked).toBe(false)

    // Even with self-confirmation checked, approving with 0 scopes must be blocked.
    await wrapper.get('[data-testid="confirm-self-checkbox"]').setValue(true)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(decideDeviceAuthorization).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('cli.selectAtLeastOne')
  })
})
