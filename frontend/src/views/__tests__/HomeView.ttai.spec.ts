import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, RouterLinkStub } from '@vue/test-utils'

import HomeView from '../HomeView.vue'

const { appStore, authStore } = vi.hoisted(() => ({
  appStore: {
    cachedPublicSettings: {} as Record<string, unknown>,
    siteName: 'Sub2API',
    siteLogo: '',
    docUrl: '',
    publicSettingsLoaded: true,
    fetchPublicSettings: vi.fn(),
  },
  authStore: {
    isAuthenticated: false,
    isAdmin: false,
    user: null as { email?: string } | null,
    checkAuth: vi.fn(),
  },
}))

vi.mock('@/stores', () => ({
  useAppStore: () => appStore,
  useAuthStore: () => authStore,
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => appStore,
}))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key }),
  }
})

function mountTtaiHome(settings: Record<string, unknown> = {}) {
  appStore.cachedPublicSettings = { ...settings }
  return mount(HomeView, {
    global: {
      stubs: {
        RouterLink: RouterLinkStub,
        LocaleSwitcher: {
          props: ['reloadOnChange'],
          template: '<div data-testid="locale-switcher" :data-reload-on-change="String(reloadOnChange)" />',
        },
        Icon: { template: '<span data-testid="icon" />' },
      },
    },
  })
}

describe('HomeView TTAI redesign', () => {
  beforeEach(() => {
    authStore.isAuthenticated = false
    authStore.isAdmin = false
    authStore.user = null
    appStore.siteName = 'Sub2API'
    appStore.siteLogo = ''
    localStorage.clear()
    vi.spyOn(window, 'matchMedia').mockReturnValue({ matches: true } as MediaQueryList)
  })

  it('defaults site branding to TTAPI even when store holds upstream Sub2API fallback', () => {
    const wrapper = mountTtaiHome()

    expect(wrapper.get('[data-testid="ttai-home"]').text()).toContain('TTAPI')
    expect(wrapper.get('[data-testid="locale-switcher"]').attributes('data-reload-on-change')).toBe('false')
    const modeTabs = wrapper.findAll('[data-test="hero-mode-tab"]')
    expect(modeTabs).toHaveLength(4)
    expect(modeTabs[0].attributes('aria-selected')).toBe('true')
  })

  it('switches active showcase video case and updates stage destination', async () => {
    const wrapper = mountTtaiHome()

    const tabs = wrapper.findAll('[data-test="hero-mode-tab"]')
    await tabs[1].trigger('click')

    expect(tabs[1].attributes('aria-selected')).toBe('true')
    expect(wrapper.text()).toContain('home.ttai.scenes.canvas.cta')

    await tabs[3].trigger('click')
    expect(wrapper.text()).toContain('ttapi director run')
  })

  it('switches flagship CLI workbench terminal tabs across all 4 modes', async () => {
    const wrapper = mountTtaiHome()

    const terminalTabs = wrapper.findAll('[data-test="cli-terminal-tab"]')
    expect(terminalTabs).toHaveLength(4)

    await terminalTabs[1].trigger('click')
    expect(wrapper.find('#cli-workbench').text()).toContain('ttapi image generate')

    await terminalTabs[2].trigger('click')
    expect(wrapper.find('#cli-workbench').text()).toContain('ttapi voice clone')

    await terminalTabs[3].trigger('click')
    expect(wrapper.find('#cli-workbench').text()).toContain('ttapi login --device')
    expect(wrapper.find('#cli-workbench').text()).toContain('/v1/messages')
  })

  it('routes studio, CLI, and team entries through login redirect for guests and directly when signed in', () => {
    const guestWrapper = mountTtaiHome()
    const guestDestinations = guestWrapper
      .findAllComponents(RouterLinkStub)
      .map((link) => link.props('to'))

    expect(guestDestinations).toContainEqual({ path: '/login', query: { redirect: '/teams' } })
    expect(guestDestinations).toContainEqual({ path: '/login', query: { redirect: '/settings/cli' } })
    expect(guestDestinations).toContainEqual({ path: '/login', query: { redirect: '/video-studio' } })

    authStore.isAuthenticated = true
    const authedWrapper = mountTtaiHome()
    const authedDestinations = authedWrapper
      .findAllComponents(RouterLinkStub)
      .map((link) => link.props('to'))

    expect(authedDestinations).toContain('/teams')
    expect(authedDestinations).toContain('/settings/cli')
    expect(authedDestinations).toContain('/video-studio')
  })

  it('exposes official docs link in top navbar (desktop & mobile) and footer for guests when doc_url is configured', () => {
    const emptyWrapper = mountTtaiHome({ doc_url: '' })
    expect(emptyWrapper.find('[data-test="home-nav-docs"]').exists()).toBe(false)
    expect(emptyWrapper.find('[data-test="home-mobile-docs"]').exists()).toBe(false)

    const docsWrapper = mountTtaiHome({ doc_url: 'https://docs.ttapi.cloud' })
    const navLink = docsWrapper.get('[data-test="home-nav-docs"]')
    const mobileLink = docsWrapper.get('[data-test="home-mobile-docs"]')
    expect(navLink.attributes('href')).toBe('https://docs.ttapi.cloud/')
    expect(navLink.attributes('target')).toBe('_blank')
    expect(navLink.attributes('rel')).toContain('noopener')
    expect(mobileLink.attributes('href')).toBe('https://docs.ttapi.cloud/')
  })
})
