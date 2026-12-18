import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { reactive } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import CLIOAuthAuthorizeView from '../CLIOAuthAuthorizeView.vue'
import type { CLIAuthorization, CLIConsentPreview } from '@/api/cli'

const { auth, app, previewAuthorization, authorize, routeState, assign } = vi.hoisted(() => ({
  auth: { isAdmin: false, user: { email: 'creator@example.com', username: 'Creator' } },
  app: {
    siteName: 'My Studio',
    siteLogo: '',
    cachedPublicSettings: null as null | { site_name?: string; site_logo?: string },
    fetchPublicSettings: vi.fn()
  },
  previewAuthorization: vi.fn(),
  authorize: vi.fn(),
  assign: vi.fn(),
  routeState: { current: {} as { fullPath: string; query: Record<string, unknown> } }
}))

vi.mock('vue-router', () => ({ useRoute: () => routeState.current }))
vi.mock('@/api/cli', () => ({ cliAPI: { previewAuthorization, authorize } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/stores/app', () => ({ useAppStore: () => app }))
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
  app.siteName = 'My Studio'
  app.siteLogo = ''
  app.cachedPublicSettings = null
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
  it('renders clean site branding without redundant logos or upstream sub2 text, supports one-click approval, and redirects back', async () => {
    const wrapper = render()
    await flushPromises()

    expect(previewAuthorization).toHaveBeenCalledWith(request)
    expect(wrapper.get('[data-testid="site-brand-name"]').text()).toBe('My Studio')
    expect(wrapper.get('[data-testid="client-name"]').text()).toBe('My Studio CLI')
    expect(wrapper.get('[data-testid="device-name"]').text()).toBe('MacBook-Pro')
    expect(wrapper.find('[data-testid="redirect-uri"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('127.0.0.1')
    expect(wrapper.findAll('img')).toHaveLength(0)
    expect(wrapper.findAll('input[type="checkbox"]')).toHaveLength(0)
    expect(wrapper.findAll('[data-testid="capability-summary"] > li')).toHaveLength(3)
    expect(wrapper.text().toLowerCase()).not.toContain('sub2')
    expect(wrapper.html().toLowerCase()).not.toContain('sub2')

    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(authorize).toHaveBeenCalledWith({
      authorization: request,
      approved: true,
      scopes: ['account:read', 'canvas:read', 'media:image:read']
    })
    expect(assign).toHaveBeenCalledWith(redirectURL)
  })

  it('accepts primary ttapi_cli and urn:ttapi:cli:v1 authorization requests', async () => {
    const ttapiRequest: CLIAuthorization = {
      ...request,
      client_id: 'ttapi_cli',
      resource: 'urn:ttapi:cli:v1'
    }
    routeState.current = reactive({
      fullPath: '/oauth/cli/authorize?req=ttapi',
      query: { ...ttapiRequest }
    })
    previewAuthorization.mockResolvedValue({
      ...preview,
      client_id: 'ttapi_cli',
      client_name: 'TTAPI CLI',
      resource: 'urn:ttapi:cli:v1'
    })

    const wrapper = render()
    await flushPromises()

    expect(previewAuthorization).toHaveBeenCalledWith(ttapiRequest)
    expect(wrapper.get('[data-testid="client-name"]').text()).toBe('TTAPI CLI')
    expect(wrapper.text().toLowerCase()).not.toContain('sub2')
  })

  it('keeps legacy ttai_cli and urn:ttai:cli:v1 authorization requests working', async () => {
    const ttaiRequest: CLIAuthorization = {
      ...request,
      client_id: 'ttai_cli',
      resource: 'urn:ttai:cli:v1'
    }
    routeState.current = reactive({
      fullPath: '/oauth/cli/authorize?req=ttai',
      query: { ...ttaiRequest }
    })
    previewAuthorization.mockResolvedValue({
      ...preview,
      client_id: 'ttai_cli',
      client_name: 'TTAPI CLI',
      resource: 'urn:ttai:cli:v1'
    })

    const wrapper = render()
    await flushPromises()

    expect(previewAuthorization).toHaveBeenCalledWith(ttaiRequest)
    expect(wrapper.get('[data-testid="client-name"]').text()).toBe('TTAPI CLI')
    expect(wrapper.text().toLowerCase()).not.toContain('sub2')
  })

  it('strips upstream Sub2API defaults cleanly even when site settings are unset', async () => {
    app.siteName = 'Sub2API'
    app.siteLogo = '/logo.svg'

    const wrapper = render()
    await flushPromises()

    expect(wrapper.get('[data-testid="site-brand-name"]').text()).toBe('cli.defaultSiteName')
    expect(wrapper.get('[data-testid="client-name"]').text()).toBe('cli.defaultClientName')
    expect(wrapper.findAll('img')).toHaveLength(0)
    expect(wrapper.html().toLowerCase()).not.toContain('sub2')
  })

  it('condenses all 13 creative CLI scopes into 4 concise capability rows', async () => {
    const fullScopes = [
      'account:read',
      'canvas:read',
      'canvas:write',
      'canvas:delete',
      'media:image:read',
      'media:image:create',
      'media:video:read',
      'media:video:create',
      'media:audio:tts',
      'media:audio:bgm',
      'voice:read',
      'voice:enroll',
      'voice:delete'
    ].map(id => ({
      id,
      label_zh: id,
      label_en: id,
      description_zh: id,
      description_en: id,
      read_only: id.endsWith(':read')
    }))

    previewAuthorization.mockResolvedValueOnce({
      ...preview,
      requested_scopes: fullScopes
    })

    const wrapper = render()
    await flushPromises()

    expect(wrapper.findAll('input[type="checkbox"]')).toHaveLength(0)
    expect(wrapper.findAll('[data-testid="capability-summary"] > li')).toHaveLength(4)

    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(authorize).toHaveBeenCalledWith({
      authorization: request,
      approved: true,
      scopes: fullScopes.map(item => item.id)
    })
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
