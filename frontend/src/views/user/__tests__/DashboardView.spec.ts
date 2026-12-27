import { flushPromises, shallowMount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import DashboardView from '../DashboardView.vue'

const { refreshUser, getDashboardStats } = vi.hoisted(() => ({
  refreshUser: vi.fn().mockResolvedValue({}),
  getDashboardStats: vi.fn().mockResolvedValue({}),
}))

vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ refreshUser, isSimpleMode: false }) }))
vi.mock('@/composables/useUserUiVersion', async () => {
  const { ref } = await import('vue')
  return { useUserUiVersion: () => ({ isNextUi: ref(false) }) }
})
vi.mock('@/api/user', () => ({ getMyPlatformQuotas: async () => ({}) }))
vi.mock('@/api/usage', () => ({
  usageAPI: {
    getDashboardStats,
    getDashboardTrend: async () => ({ trend: [] }),
    getDashboardModels: async () => ({ models: [] }),
    getByDateRange: async () => ({ items: [] }),
  },
}))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))

describe('DashboardView profile reads', () => {
  it('shares the initial session read and forces a new one on explicit refresh', async () => {
    const wrapper = shallowMount(DashboardView, {
      global: { stubs: { AppLayout: { template: '<div><slot /></div>' } } },
    })
    await flushPromises()
    expect(refreshUser).toHaveBeenCalledTimes(1)
    expect(refreshUser).toHaveBeenCalledWith(false)
    wrapper.getComponent({ name: 'UserDashboardCharts' }).vm.$emit('refresh')
    await flushPromises()
    expect(refreshUser).toHaveBeenLastCalledWith(true)
    expect(getDashboardStats).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })
})
