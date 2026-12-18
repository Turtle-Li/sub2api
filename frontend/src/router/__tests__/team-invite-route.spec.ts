import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Router, RouterOptions } from 'vue-router'
import { clearPendingTeamInviteToken, loadPendingTeamInviteToken, savePendingTeamInviteToken } from '@/features/team-workspace/utils'

type NavigationGuard = (
  to: Record<string, any>,
  from: Record<string, any>,
  next: ReturnType<typeof vi.fn>
) => Promise<void>

const routerHarness = vi.hoisted(() => ({
  guard: null as NavigationGuard | null,
  router: null as Router | null,
}))

const authStore = vi.hoisted(() => ({
  checkAuth: vi.fn(),
  isAuthenticated: false,
  isAdmin: false,
  isSimpleMode: false,
  hasPendingAuthSession: false,
}))

const appStore = vi.hoisted(() => ({
  siteName: 'Sub2API',
  backendModeEnabled: false,
  publicSettingsLoaded: true,
  cachedPublicSettings: {
    team_workspace_enabled: true,
  },
  fetchPublicSettings: vi.fn(),
}))

vi.mock('vue-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-router')>()
  return {
    ...actual,
    createWebHistory: vi.fn(() => actual.createMemoryHistory()),
    createRouter: vi.fn((options: RouterOptions) => {
      const router = actual.createRouter(options)
      routerHarness.router = router
      vi.spyOn(router, 'beforeEach').mockImplementation((guard) => {
        routerHarness.guard = guard as NavigationGuard
        return vi.fn()
      })
      return router
    }),
  }
})

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => authStore,
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => appStore,
}))

vi.mock('@/stores/adminSettings', () => ({
  useAdminSettingsStore: () => ({ customMenuItems: [] }),
}))

vi.mock('@/stores/adminCompliance', () => ({
  useAdminComplianceStore: () => ({
    initialized: true,
    fetchStatus: vi.fn(),
    requireAcknowledgement: vi.fn(),
  }),
}))

vi.mock('@/composables/useNavigationLoading', () => ({
  useNavigationLoadingState: () => ({
    startNavigation: vi.fn(),
    endNavigation: vi.fn(),
    isLoading: { value: false },
  }),
}))

vi.mock('@/composables/useRoutePrefetch', () => ({
  useRoutePrefetch: () => ({
    triggerPrefetch: vi.fn(),
    cancelPendingPrefetch: vi.fn(),
    resetPrefetchState: vi.fn(),
  }),
}))

vi.mock('@/api/setup', () => ({
  getSetupStatus: vi.fn().mockResolvedValue({ needs_setup: false }),
}))

describe('team invite route guard', () => {
  beforeAll(async () => {
    await import('@/router')
  })

  beforeEach(() => {
    clearPendingTeamInviteToken()
    authStore.checkAuth.mockReset()
    authStore.isAuthenticated = false
    authStore.isAdmin = false
    authStore.isSimpleMode = false
    authStore.hasPendingAuthSession = false
    appStore.backendModeEnabled = false
    appStore.publicSettingsLoaded = true
  })

  it('persists invite token and redirects unauthenticated user directly to login without entering join view', async () => {
    const resolved = routerHarness.router!.resolve('/teams/join#token=invite-secret-999')
    const next = vi.fn()

    await routerHarness.guard!(resolved, { path: '/' }, next)

    expect(loadPendingTeamInviteToken()).toBe('invite-secret-999')
    expect(next).toHaveBeenCalledWith({
      path: '/login',
      query: { redirect: '/teams/join' },
      replace: true,
    })
  })

  it('redirects authenticated normal user landing on /dashboard to /teams/join when pending invite token exists', async () => {
    authStore.isAuthenticated = true
    authStore.isAdmin = false
    savePendingTeamInviteToken('pending-tok-user')

    const resolved = routerHarness.router!.resolve('/dashboard')
    const next = vi.fn()

    await routerHarness.guard!(resolved, { path: '/login' }, next)

    expect(next).toHaveBeenCalledWith({ path: '/teams/join', replace: true })
  })

  it('redirects authenticated admin landing on /admin/dashboard to /teams/join when pending invite token exists', async () => {
    authStore.isAuthenticated = true
    authStore.isAdmin = true
    savePendingTeamInviteToken('pending-tok-admin')

    const resolved = routerHarness.router!.resolve('/admin/dashboard')
    const next = vi.fn()

    await routerHarness.guard!(resolved, { path: '/login' }, next)

    expect(next).toHaveBeenCalledWith({ path: '/teams/join', replace: true })
  })

  it('allows normal /dashboard navigation when no pending invite token exists', async () => {
    authStore.isAuthenticated = true
    authStore.isAdmin = false

    const resolved = routerHarness.router!.resolve('/dashboard')
    const next = vi.fn()

    await routerHarness.guard!(resolved, { path: '/login' }, next)

    expect(next).toHaveBeenCalledWith()
  })
})
