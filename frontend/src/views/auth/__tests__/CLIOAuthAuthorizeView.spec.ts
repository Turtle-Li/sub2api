import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { reactive } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import CLIOAuthAuthorizeView from '../CLIOAuthAuthorizeView.vue'
import type { CLIAuthorization, CLIConsentPreview } from '@/api/cli'

const { auth, previewAuthorization, authorize, routeState, assign } = vi.hoisted(() => ({
  auth: { isAdmin: false, user: { email: 'creator@example.com' } },
  previewAuthorization: vi.fn(),
  authorize: vi.fn(),
  assign: vi.fn(),
  routeState: { current: {} as { fullPath: string; query: Record<string, unknown> } }
}))

vi.mock('vue-router', () => ({ useRoute: () => routeState.current }))
vi.mock('@/api/cli', () => ({ cliAPI: { previewAuthorization, authorize } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, locale: { value: 'zh' } }) }))

const request: CLIAuthorization = {
  response_type: 'code',
  client_id: 'sub2_cli',
  redirect_uri: 'http://127.0.0.1:54321/callback',
  scope: 'account:read canvas:read media:image:read',
  state: 'opaque-state-123',
  code_challenge: 'a'.repeat(43),
  code_challenge_method: 'S256',
  device_name: 'MacBook-Pro'
}

const preview: CLIConsentPreview = {
  client_id: 'sub2_cli',
  client_name: 'Sub2 Creative CLI',
  device_name: 'MacBook-Pro',
  redirect_uri: request.redirect_uri,
  resource: 'urn:sub2api:cli:v1',
  requested_scopes: [
    {
      id: 'account:read',
      label_zh: '账号摘要',
      label_en: 'Account summary',
      description_zh: '查看余额与可用能力',
      description_en: 'View balances and available capabilities',
      read_only: true
    },
    {
      id: 'canvas:read',
      label_zh: '查看画布',
      label_en: 'Read canvases',
      description_zh: '查看创意画布列表与详情',
      description_en: 'List and inspect creative canvases',
      read_only: true
    },
    {
      id: 'media:image:read',
      label_zh: '查看图片任务',
      label_en: 'Read image jobs',
      description_zh: '查看生图任务与下载产物',
      description_en: 'View image jobs and download results',
      read_only: true
    }
  ]
}

const redirectURL = `${request.redirect_uri}?code=opaque-code&state=${request.state}`
const originalLocation = window.location
const mounted: VueWrapper[] = []

function render() {
  const wrapper = mount(CLIOAuthAuthorizeView, {
    global: { stubs: { Icon: true, RouterLink: true } }
  })
  mounted.push(wrapper)
  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  routeState.current = reactive({
    fullPath: '/oauth/cli/authorize?req=1',
    query: { ...request }
  })
  previewAuthorization.mockResolvedValue({ ...preview })
  authorize.mockResolvedValue({ redirect_url: redirectURL })
  Object.defineProperty(window, 'location', {
    configurable: true,
    value: { ...originalLocation, assign }
  })
})

afterEach(() => {
  mounted.splice(0).forEach(w => w.unmount())
  Object.defineProperty(window, 'location', { configurable: true, value: originalLocation })
})

describe('CLIOAuthAuthorizeView', () => {
  it('loads preview, allows narrowing granted scopes, and redirects back to loopback callback', async () => {
    const wrapper = render()
    await flushPromises()

    expect(previewAuthorization).toHaveBeenCalledWith(request)
    expect(wrapper.get('[data-testid="client-name"]').text()).toBe('Sub2 Creative CLI')
    expect(wrapper.get('[data-testid="device-name"]').text()).toBe('MacBook-Pro')
    expect(wrapper.get('[data-testid="redirect-uri"]').text()).toBe(request.redirect_uri)

    // Uncheck media:image:read to verify scope narrowing
    const checkbox = wrapper.get('[data-testid="scope-option-media:image:read"] input[type="checkbox"]')
    await checkbox.trigger('change')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(authorize).toHaveBeenCalledWith({
      authorization: request,
      approved: true,
      scopes: ['account:read', 'canvas:read']
    })
    expect(assign).toHaveBeenCalledWith(redirectURL)
  })

  it('rejects non-loopback redirect_uri before calling preview API', async () => {
    routeState.current.query.redirect_uri = 'https://evil.example.com/callback'
    const wrapper = render()
    await flushPromises()

    expect(previewAuthorization).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('cli.invalidRequest')
  })

  it('rejects localhost hostname in redirect_uri (requires numeric loopback IP)', async () => {
    routeState.current.query.redirect_uri = 'http://localhost:54321/callback'
    const wrapper = render()
    await flushPromises()

    expect(previewAuthorization).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('cli.invalidRequest')
  })

  it('submits denial decision and redirects with error', async () => {
    const denyURL = `${request.redirect_uri}?error=access_denied&state=${request.state}`
    authorize.mockResolvedValueOnce({ redirect_url: denyURL })

    const wrapper = render()
    await flushPromises()

    await wrapper.get('[data-testid="deny"]').trigger('click')
    await flushPromises()

    expect(authorize).toHaveBeenCalledWith({
      authorization: request,
      approved: false,
      scopes: []
    })
    expect(assign).toHaveBeenCalledWith(denyURL)
  })

  it('blocks navigation if server returns redirect_url with mismatched origin or path', async () => {
    authorize.mockResolvedValueOnce({ redirect_url: 'http://127.0.0.1:9999/other?code=abc' })

    const wrapper = render()
    await flushPromises()

    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(assign).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('cli.invalidRedirect')
  })
})
