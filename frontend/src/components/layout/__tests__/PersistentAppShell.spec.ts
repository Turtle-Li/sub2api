import { enableAutoUnmount, mount } from '@vue/test-utils'
import { defineComponent, h, nextTick, ref } from 'vue'
import { createMemoryHistory, createRouter, useRoute } from 'vue-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import AppLayout from '../AppLayout.vue'
import PersistentAppShell from '../PersistentAppShell.vue'

vi.mock('@/stores', () => ({ useAppStore: () => ({ sidebarCollapsed: false }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { role: 'user' } }) }))
vi.mock('@/stores/onboarding', () => ({ useOnboardingStore: () => ({ setReplayCallback: vi.fn() }) }))
vi.mock('@/composables/useOnboardingTour', () => ({ useOnboardingTour: () => ({ replayTour: vi.fn() }) }))
vi.mock('@/composables/useUserUiVersion', () => ({ useUserUiVersion: () => ({ isNextUi: { value: true } }) }))
vi.mock('../AppHeader.vue', () => ({ default: { template: '<header />' } }))
vi.mock('../AppSidebar.vue', () => ({ default: { template: '<aside />' } }))
vi.mock('@/components/rewards/CardAlbumBookModal.vue', () => ({ default: { template: '<dialog />' } }))

enableAutoUnmount(afterEach)
afterEach(() => document.documentElement.classList.remove('dark'))

function setupRouter() {
  const compact = ref(true)
  const librarySetup = vi.fn()
  const library = defineComponent({
    setup() {
      librarySetup()
      const route = useRoute()
      return () => h(AppLayout, { compact: compact.value }, () => h('section', route.path))
    },
  })
  const normal = defineComponent({ render: () => h(AppLayout, () => h('article', 'Dashboard')) })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/library/:tab?', name: 'Library', component: library },
      { path: '/dashboard', component: normal },
      { path: '/admin/users', component: normal },
    ],
  })
  return { router, compact, librarySetup }
}

describe('PersistentAppShell', () => {
  it('shares chrome, syncs compact padding and preserves Library across channels', async () => {
    const { router, compact, librarySetup } = setupRouter()
    await router.push('/library')
    const wrapper = mount(PersistentAppShell, { global: { plugins: [router], stubs: { transition: true } } })
    await nextTick()
    const root = document.documentElement
    expect(root.dataset.activeShell).toBe('user')
    const chrome = ['.us-app-root', '.user-shell-ambient', 'header', 'aside', 'dialog', 'main']
    const elements = chrome.map(selector => wrapper.get(selector).element)
    expect(wrapper.get('main').classes()).toContain('px-3')
    compact.value = false
    await nextTick()
    expect(wrapper.get('main').classes()).toContain('max-w-[1380px]')
    compact.value = true
    await router.push('/library/ads')
    expect(wrapper.get('section').text()).toBe('/library/ads')
    expect(librarySetup).toHaveBeenCalledOnce()
    expect(wrapper.get('main').classes()).toContain('px-3')
    await router.push('/dashboard')
    expect(wrapper.get('article').text()).toBe('Dashboard')
    expect(wrapper.get('main').classes()).toContain('max-w-[1380px]')
    expect(root.dataset.activeShell).toBe('user')
    chrome.forEach((selector, index) => {
      expect(wrapper.findAll(selector)).toHaveLength(1)
      expect(wrapper.get(selector).element).toBe(elements[index])
    })
    await router.push('/admin/users')
    expect(root.dataset.activeShell).toBeUndefined()
    expect(wrapper.get('main').classes()).toContain('p-4')
    await router.push('/dashboard')
    expect(root.dataset.activeShell).toBe('user')
    wrapper.unmount()
    expect(root.dataset.activeShell).toBeUndefined()
  })

  it('renders a full standalone AppLayout without a provider', async () => {
    const { router } = setupRouter()
    await router.push('/dashboard')
    const wrapper = mount(AppLayout, {
      props: { compact: true },
      slots: { default: '<p>Standalone</p>' },
      global: { plugins: [router] },
    })
    expect(wrapper.get('main p').text()).toBe('Standalone')
    expect(wrapper.get('main').classes()).toContain('px-3')
    expect(wrapper.findAll('header, aside, dialog')).toHaveLength(3)
    expect(document.documentElement.dataset.activeShell).toBe('user')
    wrapper.unmount()
    expect(document.documentElement.dataset.activeShell).toBeUndefined()
  })
})
