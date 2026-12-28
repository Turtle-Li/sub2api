import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'

import HomeView from '../HomeView.vue'
import type { LibraryPublicPreview } from '@/api/library'

const mockGetLibraryPublicPreview = vi.fn<() => Promise<LibraryPublicPreview>>()

vi.mock('@/api/library', () => ({
  getLibraryPublicPreview: () => mockGetLibraryPublicPreview(),
}))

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
    mockGetLibraryPublicPreview.mockResolvedValue({
      enabled: true,
      counts: { skills: 735, ads: 1606, aso: 788 },
      tabs: {
        skills: [
          {
            id: 'skill:impeccable',
            tab: 'skills',
            name: 'Impeccable',
            title: '去 AI 味营销页设计规范',
            category: 'UI',
            badge: '值得装',
            stars: 124422,
            summary: '先定主意再排版，彻底告别模板感',
            media_urls: { thumb: 'https://cdn.example.test/skills/impeccable.jpg' },
          },
        ],
        ads: [
          {
            id: 'ad:o_demo1',
            tab: 'ads',
            title: '3 秒痛点开场爆款拆解',
            category: 'AI图片修图',
            platform: 'tiktok',
            plays: 385000,
            summary: '前 3 秒强反差钩子拉满完播率',
            media_urls: { thumb: 'https://cdn.example.test/ads/o_demo1.jpg' },
          },
        ],
        aso: [
          {
            id: 'aso:123456',
            tab: 'aso',
            name: 'SnapEdit Pro',
            category: '摄影与录像',
            tone: 'dark',
            rev: 120000,
            summary: '暗黑三连屏突出前后对比',
            media_urls: { thumbs: ['https://cdn.example.test/aso/t1.jpg', 'https://cdn.example.test/aso/t2.jpg', 'https://cdn.example.test/aso/t3.jpg'] },
          },
        ],
      },
    })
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
    expect(guestDestinations).toContainEqual({ path: '/login', query: { redirect: '/library' } })
    expect(guestWrapper.find('[data-test="home-library-spotlight"]').exists()).toBe(true)

    authStore.isAuthenticated = true
    const authedWrapper = mountTtaiHome()
    const authedDestinations = authedWrapper
      .findAllComponents(RouterLinkStub)
      .map((link) => link.props('to'))

    expect(authedDestinations).toContain('/teams')
    expect(authedDestinations).toContain('/settings/cli')
    expect(authedDestinations).toContain('/video-studio')
    expect(authedDestinations).toContain('/library')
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

  it('renders clean public live library preview cards on homepage without redundant counts or unlock nagging', async () => {
    const wrapper = mountTtaiHome()
    await flushPromises()

    const spotlight = wrapper.get('[data-test="home-library-spotlight"]')
    expect(spotlight.text()).toContain('Impeccable')
    expect(spotlight.text()).not.toContain('登录解锁')
    expect(spotlight.text()).not.toContain('仅展示')
    expect(spotlight.get('[data-test="home-library-tab-skills"]').text().trim()).toBe('设计 Skill')

    const adsTab = spotlight.get('[data-test="home-library-tab-ads"]')
    await adsTab.trigger('click')
    expect(spotlight.text()).toContain('3 秒痛点开场爆款拆解')

    const cardLinks = spotlight
      .findAllComponents(RouterLinkStub)
      .map((link) => link.props('to'))
    expect(cardLinks).toContainEqual({
      path: '/login',
      query: { redirect: '/library/ads?item=ad%3Ao_demo1' },
    })

    authStore.isAuthenticated = true
    const authedWrapper = mountTtaiHome()
    await flushPromises()
    const authedCardLinks = authedWrapper
      .get('[data-test="home-library-spotlight"]')
      .findAllComponents(RouterLinkStub)
      .map((link) => link.props('to'))
    expect(authedCardLinks).toContainEqual({
      path: '/library/skills',
      query: { item: 'skill:impeccable' },
    })
  })

  it('shows same-height skeleton during cold load, hydrates instantly from SWR cache, and prefers ad-blocker-safe thumbnails', async () => {
    let resolvePreview!: (value: LibraryPublicPreview) => void
    mockGetLibraryPublicPreview.mockImplementationOnce(
      () =>
        new Promise<LibraryPublicPreview>((resolve) => {
          resolvePreview = resolve
        }),
    )

    const wrapper = mountTtaiHome()
    expect(wrapper.find('[data-test="home-library-skeleton"]').exists()).toBe(true)

    resolvePreview({
      enabled: true,
      counts: { skills: 1, ads: 1, aso: 1 },
      tabs: {
        skills: [
          {
            id: 'skill:impeccable',
            tab: 'skills',
            name: 'Impeccable',
            summary: '去 AI 味设计规范',
            media_urls: { thumb: 'https://cdn.example.test/skills/impeccable.jpg' },
            safe_thumb_url: '/api/v1/library/showcase-thumb/0123456789abcdef.jpg',
          },
        ],
        ads: [
          {
            id: 'ad:o_demo1',
            tab: 'ads',
            title: '3 秒痛点开场爆款拆解',
            summary: '强反差开场钩子',
            media_urls: { thumb: 'https://cdn.example.test/ads/media/thumbs/o_demo1.jpg' },
            safe_thumb_url: '/api/v1/library/showcase-thumb/fedcba9876543210.jpg',
          },
        ],
      },
    })
    await flushPromises()

    expect(wrapper.find('[data-test="home-library-skeleton"]').exists()).toBe(false)
    await wrapper.get('[data-test="home-library-tab-ads"]').trigger('click')
    const adImg = wrapper.get('[data-test="home-library-card-ad:o_demo1"] img')
    expect(adImg.attributes('src')).toBe('/api/v1/library/showcase-thumb/fedcba9876543210.jpg')

    // Second visit mounts synchronously from localStorage SWR cache before network settles.
    mockGetLibraryPublicPreview.mockImplementationOnce(() => new Promise(() => {}))
    const warmWrapper = mountTtaiHome()
    expect(warmWrapper.find('[data-test="home-library-skeleton"]').exists()).toBe(false)
    expect(warmWrapper.get('[data-test="home-library-spotlight"]').text()).toContain('Impeccable')
  })
})
