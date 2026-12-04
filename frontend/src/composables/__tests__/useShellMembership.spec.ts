import { defineComponent, h } from 'vue'
import { createPinia, disposePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createI18n } from 'vue-i18n'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { membershipAPI, notifyMembershipChanged } from '@/api/membership'
import { useAuthStore } from '@/stores/auth'
import { useSelfMembershipStore } from '@/stores/selfMembership'
import { membershipLevels, type Membership, type MembershipLevel } from '@/types/membership'
import en from '@/i18n/locales/en/fork/membership'
import zh from '@/i18n/locales/zh/fork/membership'
import { useShellMembership } from '../useShellMembership'

const http = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), delete: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: http }))

function reply(level: MembershipLevel, name = ''): { data: Membership } {
  return { data: { level, total_recharged: 87654, account_concurrency: 2, manual_level: null, next_upgrade: null,
    tiers: [{ level, display_name: name, reference_concurrency: 18, benefit_note: 'not shell data' }] } }
}
function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(r => { resolve = r })
  return { resolve, promise }
}

const probe = defineComponent({ setup() {
  const { identity } = useShellMembership()
  return () => h('output', JSON.stringify(identity.value))
} })
const roots: ReturnType<typeof createPinia>[] = []
async function open(path = '/dashboard', id: number | null = 17, role: 'user' | 'admin' = 'user') {
  const pinia = createPinia()
  roots.push(pinia)
  const auth = useAuthStore(pinia)
  if (id !== null) auth.$patch({ token: 'fixture', user: { id, role } })
  const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh: { membership: zh }, en: { membership: en } } })
  const router = createRouter({ history: createMemoryHistory(), routes: ['/dashboard', '/keys', '/admin', '/public'].map(path => ({ path,
    component: probe, meta: { requiresAuth: path !== '/public', requiresAdmin: path === '/admin' } })) })
  await router.push(path)
  const wrapper = mount(defineComponent({ render: () => h('div', [h(probe), h(probe)]) }), { global: { plugins: [pinia, router, i18n] } })
  await flushPromises()
  return { auth, router, self: useSelfMembershipStore(pinia), i18n, output: () => wrapper.findAll('output').map(el => JSON.parse(el.text())) }
}
enableAutoUnmount(afterEach)
beforeEach(() => vi.resetAllMocks())
afterEach(() => { roots.splice(0).forEach(disposePinia); vi.restoreAllMocks() })

describe('membership identity on the personal shell', () => {
  it('coalesces consumers and navigations; projects only the effective tier, including Standard', async () => {
    let now = 150_000
    vi.spyOn(Date, 'now').mockImplementation(() => now)
    http.get.mockResolvedValue(reply(0))
    const { router, output, i18n } = await open()
    expect(output()).toEqual(Array(2).fill({ level: 0, displayName: zh.levels[0] }))
    await router.push('/keys'); await flushPromises()
    i18n.global.locale.value = 'en'; await flushPromises()
    expect(output()[0]).toEqual({ level: 0, displayName: en.levels[0] })
    expect(http.get.mock.calls).toEqual([['/user/membership', { sessionUserId: 17 }]])
    now += 60_001
    http.get.mockResolvedValue(reply(4, 'Partner'))
    await router.push('/dashboard'); await flushPromises()
    expect(http.get).toHaveBeenCalledTimes(2)
    expect(output()[0]).toEqual({ level: 4, displayName: 'Partner' })
  })

  it('never reads for guests or public routes, and shows signed-in member identity across both personal and admin routes', async () => {
    http.get.mockResolvedValue(reply(6))
    const { auth, router, output } = await open('/dashboard', null)
    expect(output()[0]).toBeNull()
    await router.push('/public'); auth.$patch({ token: 'fixture', user: { id: 23, role: 'admin' } }); await flushPromises()
    expect(http.get).not.toHaveBeenCalled()
    await router.push('/admin'); await flushPromises()
    expect(output()[0]).toEqual({ level: 6, displayName: zh.levels[6] })
    await router.push('/keys'); await flushPromises()
    expect(output()[0]).toEqual({ level: 6, displayName: zh.levels[6] })
    await router.push('/admin'); await flushPromises()
    expect(output()).toEqual(Array(2).fill({ level: 6, displayName: zh.levels[6] }))
    expect(http.get.mock.calls).toEqual([['/user/membership', { sessionUserId: 23 }]])
  })

  it('clears synchronously on logout and ignores late replies, even after the same ID signs in again', async () => {
    const a = deferred<ReturnType<typeof reply>>(), b = deferred<ReturnType<typeof reply>>()
    http.get.mockReturnValueOnce(a.promise).mockReturnValueOnce(b.promise).mockResolvedValueOnce(reply(2))
    const { auth, self, output } = await open()
    auth.$patch({ user: { id: 28 } }); expect(self.data).toBeNull(); await flushPromises()
    b.resolve(reply(4)); await flushPromises(); expect(output()[0]?.level).toBe(4)
    auth.$patch({ token: null, user: null }); expect(self.data).toBeNull(); await flushPromises(); expect(output()[0]).toBeNull()
    auth.$patch({ token: 'new-session', user: { id: 17 } }); await flushPromises()
    a.resolve(reply(6, 'stale')); await flushPromises()
    expect(output()[0]).toEqual({ level: 2, displayName: zh.levels[2] })
    expect(http.get.mock.calls.map(([, c]) => c.sessionUserId)).toEqual([17, 28, 17])
  })

  it('remains neutral after an error and retries on later activity; malformed levels are not Standard', async () => {
    let now = 10_000
    vi.spyOn(Date, 'now').mockImplementation(() => now)
    http.get.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce({ data: { level: 7, tiers: [] } }).mockResolvedValueOnce(reply(3))
    const { router, self, output } = await open()
    expect(output()[0]).toBeNull(); expect(self.failed).toBe(true)
    await router.push('/keys'); await flushPromises(); expect(http.get).toHaveBeenCalledTimes(1)
    now += 15_001
    await router.push('/dashboard'); await flushPromises(); expect(http.get).toHaveBeenCalledTimes(2); expect(output()[0]).toBeNull()
    await self.read(17, true); await flushPromises(); expect(output()[0]?.level).toBe(3)
  })

  it('hides the old badge immediately when another tab changes the browser session', async () => {
    http.get.mockResolvedValue(reply(5))
    const { self, output, auth } = await open()
    expect(output()[0]?.level).toBe(5)
    localStorage.setItem('auth_token', 'new-session'); localStorage.setItem('auth_user', '{"id":23}')
    try {
      window.dispatchEvent(new StorageEvent('storage', { key: 'auth_user' }))
      expect(self.data).toBeNull(); await flushPromises(); expect(output()[0]).toBeNull()
      expect(http.get).toHaveBeenCalledTimes(1)
      http.get.mockResolvedValue(reply(0)); auth.$patch({ user: { id: 23 } }); await flushPromises()
      expect(output()[0]?.level).toBe(0)
    } finally { localStorage.removeItem('auth_user'); localStorage.removeItem('auth_token') }
  })

  it('honours confirmed changes for this account or the catalog without projecting admin responses', async () => {
    http.get.mockResolvedValue(reply(1)); http.put.mockResolvedValue({ data: reply(6, 'admin response').data })
    const { output } = await open()
    await membershipAPI.assign(28, 6, 'other account'); await flushPromises()
    http.put.mockRejectedValueOnce(new Error('denied'))
    await expect(membershipAPI.assign(17, 6, 'not saved')).rejects.toThrow('denied')
    expect(http.get).toHaveBeenCalledTimes(1)
    http.get.mockResolvedValue(reply(4, '本级名称')); await membershipAPI.assign(17, 4, 'self test'); await flushPromises()
    expect(output()[0]).toEqual({ level: 4, displayName: '本级名称' })
    http.get.mockResolvedValue(reply(2)); http.delete.mockResolvedValue({ data: {} }); await membershipAPI.restore(17); await flushPromises()
    expect(output()[0]?.level).toBe(2)
    http.get.mockResolvedValue(reply(3)); await membershipAPI.publish({ revision: 1, tiers: [] }); await flushPromises()
    expect(output()[0]?.level).toBe(3); expect(http.get).toHaveBeenCalledTimes(4)
    for (const level of membershipLevels) {
      http.get.mockResolvedValue(reply(level)); notifyMembershipChanged(17); await flushPromises()
      expect(output()[0]).toEqual({ level, displayName: zh.levels[level] })
    }
  })
})
