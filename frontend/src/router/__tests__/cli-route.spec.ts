import { afterEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ checkAuth: vi.fn(), isAuthenticated: false, isAdmin: false, isSimpleMode: false }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ siteName: 'Sub2API', backendModeEnabled: false, cachedPublicSettings: null }) }))
vi.mock('@/stores/adminSettings', () => ({ useAdminSettingsStore: () => ({ customMenuItems: [] }) }))
vi.mock('@/stores/adminCompliance', () => ({ useAdminComplianceStore: () => ({}) }))
vi.mock('@/composables/useNavigationLoading', () => ({
  useNavigationLoadingState: () => ({ startNavigation: vi.fn(), endNavigation: vi.fn() })
}))
vi.mock('@/composables/useRoutePrefetch', () => ({ useRoutePrefetch: () => ({ triggerPrefetch: vi.fn() }) }))
vi.mock('@/views/auth/LoginView.vue', () => ({ default: { template: '<div>Login</div>' } }))
vi.mock('@/router/title', () => ({ resolveRouteDocumentTitle: () => 'CLI OAuth' }))

afterEach(() => { vi.restoreAllMocks() })

describe('CLI OAuth route', () => {
  it('requires login and preserves the entire CLI authorization query in the login redirect', async () => {
    vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
    const { default: router } = await import('@/router')
    const record = router.getRoutes().find(route => route.name === 'CLIOAuthAuthorize')
    expect(record?.path).toBe('/oauth/cli/authorize')
    expect(record?.meta.requiresAuth).toBe(true)
    expect(record?.meta.requiresAdmin).toBe(false)

    const path = '/oauth/cli/authorize?' + new URLSearchParams({
      response_type: 'code',
      client_id: 'sub2_cli',
      redirect_uri: 'http://127.0.0.1:54321/callback',
      scope: 'account:read canvas:read',
      state: 'state+with&chars',
      code_challenge: 'b'.repeat(43),
      code_challenge_method: 'S256',
      device_name: 'Dev-Mac'
    }).toString()

    await router.push(path)
    expect(router.currentRoute.value.path).toBe('/login')
    expect(router.currentRoute.value.query.redirect).toBe(path)
  })

  it('requires login for the remote CLI device verification route', async () => {
    vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
    const { default: router } = await import('@/router')
    const record = router.getRoutes().find(route => route.name === 'CLIOAuthDevice')
    expect(record?.path).toBe('/oauth/cli/device')
    expect(record?.meta.requiresAuth).toBe(true)
    expect(record?.meta.requiresAdmin).toBe(false)

    await router.push('/oauth/cli/device')
    expect(router.currentRoute.value.path).toBe('/login')
    expect(router.currentRoute.value.query.redirect).toBe('/oauth/cli/device')
  })
})
