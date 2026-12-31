import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'

import HomeView from '../HomeView.vue'
import {
  FINAL_CTA_REEL,
  HERO_AMBIENT_REEL,
  HERO_SHOWCASE_CASES,
  HOME_FEATURED_CASES,
  HOME_PIPELINE_STAGES,
  HOME_SECTION_VISUALS,
} from '@/components/home/homeShowcaseData'
import { HOME_CASE_LIBRARY_ITEMS } from '@/components/home/homeCaseLibraryData'
import { MODEL_SERIES_TEMPLATES } from '@/features/model-catalog/series'
import type { LibraryPublicPreview } from '@/api/library'
import type { PublicModelCatalog } from '@/features/model-catalog/api'

const mockGetLibraryPublicPreview = vi.fn<() => Promise<LibraryPublicPreview>>()
const mockGetPublicModelCatalog = vi.fn<() => Promise<PublicModelCatalog>>()

vi.mock('@/api/library', () => ({
  getLibraryPublicPreview: () => mockGetLibraryPublicPreview(),
}))

vi.mock('@/features/model-catalog/api', () => ({
  getPublicModelCatalog: () => mockGetPublicModelCatalog(),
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
    useI18n: () => ({ t: (key: string) => key, locale: { value: 'zh' } }),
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

describe('HomeView TTAI cinema redesign', () => {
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
    mockGetPublicModelCatalog.mockResolvedValue({
      revision: 'rev-home',
      currency: 'CNY',
      usd_to_cny_rate: 7,
      chat: {
        models: [
          {
            id: 'gpt-6.3-astra',
            label: 'GPT-6.3 Astra',
            vendor: 'openai',
            best_input_per_million: 2.4,
            best_output_per_million: 12,
            best_currency: 'CNY',
            min_rate_multiplier: 0.3,
            has_payg: true,
            has_subscription: false,
            channels: [],
          },
          {
            id: 'deepseek-v4-pro',
            label: 'DeepSeek V4 Pro',
            vendor: 'deepseek',
            best_input_per_million: 0.2,
            best_output_per_million: 0.8,
            best_currency: 'CNY',
            min_rate_multiplier: 0.2,
            has_payg: true,
            has_subscription: false,
            channels: [],
          },
        ],
      },
      image: {
        models: [
          {
            id: 'gpt-image-2.6-flare',
            label: 'GPT Image 2.6 Flare',
            vendor: 'openai',
            currency: 'CNY',
            min_price: 0.2,
            tiers: [
              { label: '1K', min: 0.2, max: 0.2 },
              { label: '4K', min: 0.2, max: 0.2 },
            ],
          },
        ],
      },
      video: {
        models: [
          {
            id: 'seedance-2.6',
            label: 'Seedance 2.6',
            vendor: 'bytedance',
            pricing_mode: 'per_second',
            currency: 'CNY',
            min_seconds: 5,
            max_seconds: 30,
            supports_frames: true,
            tiers: [
              { label: '720p', price_per_second: 0.29 },
              { label: '1080p', price_per_second: 0.54 },
              { label: '4k', price_per_second: 0.72 },
            ],
          },
          {
            id: 'echo',
            label: '数字人 · Echo',
            vendor: 'digital_human',
            category: 'digital_human',
            pricing_mode: 'per_second',
            currency: 'CNY',
            min_seconds: 5,
            max_seconds: 180,
            tiers: [{ label: '原片无损画幅', price_per_second: 0.12 }],
          },
        ],
      },
      tts: {
        models: [
          {
            id: 'qwen-audio-3.1-tts-plus',
            label: '千问 TTS',
            vendor: 'qwen',
            currency: 'CNY',
            price_per_10k_chars: 2,
            price_per_million_chars: 200,
          },
        ],
        voice_clone: { enabled: true, price_per_voice: 0.5, currency: 'CNY' },
      },
      bgm: {
        models: [
          { id: 'suno-v6.1', label: 'Suno V6.1', vendor: 'suno', currency: 'CNY', price_per_track: 0.756 },
        ],
        preset_count: 6,
      },
    })
    vi.spyOn(window, 'matchMedia').mockReturnValue({ matches: true } as MediaQueryList)
  })

  it('defaults site branding to TTAPI and renders 4 hero filmstrip reels with ambient reel active by default', () => {
    const wrapper = mountTtaiHome()

    expect(wrapper.get('[data-testid="ttai-home"]').text()).toContain('TTAPI')
    expect(wrapper.get('[data-testid="locale-switcher"]').attributes('data-reload-on-change')).toBe('false')
    const modeTabs = wrapper.findAll('[data-test="hero-mode-tab"]')
    expect(modeTabs).toHaveLength(4)
    expect(wrapper.text()).toContain('home.ttai.hero.ambientReelTag')
  })

  it('switches active hero cinema reel and reveals CLI snippet on CLI tab', async () => {
    const wrapper = mountTtaiHome()

    const tabs = wrapper.findAll('[data-test="hero-mode-tab"]')
    await tabs[1].trigger('click')
    expect(tabs[1].attributes('aria-selected')).toBe('true')
    expect(wrapper.text()).toContain('AI 漫剧')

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

    mockGetLibraryPublicPreview.mockImplementationOnce(() => new Promise(() => {}))
    const warmWrapper = mountTtaiHome()
    expect(warmWrapper.find('[data-test="home-library-skeleton"]').exists()).toBe(false)
    expect(warmWrapper.get('[data-test="home-library-spotlight"]').text()).toContain('Impeccable')
  })

  it('ignores bare TTAPI site_subtitle override and renders descriptive hero subtitle instead', () => {
    const wrapper = mountTtaiHome({ site_name: 'TTAPI', site_subtitle: 'TTAPI' })

    expect(wrapper.get('.tt-stage-sub').text().trim()).toBe('home.ttai.hero.subtitle')
  })

  it('switches 5-step connected pipeline cinema including automated comic drama and links to series pages', async () => {
    const wrapper = mountTtaiHome()

    const pipeline = wrapper.get('[data-test="home-pipeline-cinema"]')
    await pipeline.get('[data-test="pipeline-step-comic-drama"]').trigger('click')
    expect(pipeline.text()).toContain('home.ttai.pipeline.s5.title')
    expect(pipeline.text()).toContain('home.ttai.pipeline.upcomingNote')

    const links = pipeline.findAllComponents(RouterLinkStub).map((l) => l.props('to'))
    expect(links).toContain('/model-plaza/series/seedance-2-6')
  })

  it('hydrates visual model series gallery from live /catalog API and links to series detail pages', async () => {
    const wrapper = mountTtaiHome({ model_plaza_enabled: true, model_plaza_require_auth: false })
    await flushPromises()

    const gallery = wrapper.get('[data-test="home-model-series-gallery"]')
    expect(gallery.find('[data-test="home-series-card-seedance-2-6"]').exists()).toBe(true)
    expect(gallery.text()).toContain('¥0.29 / s 起')
    expect(gallery.text()).toContain('0.2× 实付')

    await gallery.get('[data-test="series-filter-digital_human"]').trigger('click')
    expect(gallery.find('[data-test="home-series-card-digital-human"]').exists()).toBe(true)
    expect(gallery.find('[data-test="home-series-card-seedance-2-6"]').exists()).toBe(false)

    // Extensible Featured Case Gallery renders comic drama + digital human + commercial showcases
    const cases = wrapper.get('[data-test="home-case-gallery"]')
    expect(cases.find('[data-test="home-case-card-case-comic-swordsman"]').exists()).toBe(true)
    expect(cases.find('[data-test="home-case-card-case-digital-presenter"]').exists()).toBe(true)
  })

  it('uses every homepage image and video asset strictly once with zero cross-section reuse', () => {
    const posterUsage = new Map<string, string[]>()
    const videoUsage = new Map<string, string[]>()

    const record = (map: Map<string, string[]>, asset: string | undefined, slot: string) => {
      if (!asset) return
      const existing = map.get(asset) || []
      existing.push(slot)
      map.set(asset, existing)
    }

    record(posterUsage, HERO_AMBIENT_REEL.poster, 'hero.ambient')
    record(videoUsage, HERO_AMBIENT_REEL.video, 'hero.ambient')
    record(posterUsage, FINAL_CTA_REEL.poster, 'cta.ambient')
    record(videoUsage, FINAL_CTA_REEL.video, 'cta.ambient')

    for (const item of HERO_SHOWCASE_CASES) {
      record(posterUsage, item.poster, `hero.tab.${item.id}`)
      record(videoUsage, item.video, `hero.tab.${item.id}`)
    }
    for (const stage of HOME_PIPELINE_STAGES) {
      record(posterUsage, stage.poster, `pipeline.${stage.id}`)
      record(videoUsage, stage.video, `pipeline.${stage.id}`)
    }
    for (const series of MODEL_SERIES_TEMPLATES) {
      record(posterUsage, series.poster, `series.${series.slug}`)
      record(videoUsage, series.video, `series.${series.slug}`)
    }
    for (const item of HOME_FEATURED_CASES) {
      record(posterUsage, item.poster, `cases.${item.id}`)
      record(videoUsage, item.video, `cases.${item.id}`)
    }
    for (const item of HOME_CASE_LIBRARY_ITEMS) {
      record(posterUsage, item.poster, `caseLibrary.${item.id}`)
      record(videoUsage, item.videoUrl, `caseLibrary.${item.id}`)
    }
    record(posterUsage, HOME_SECTION_VISUALS.cliPipeline, 'cli.pipeline')
    record(posterUsage, HOME_SECTION_VISUALS.cliSecurity, 'cli.security')
    record(posterUsage, HOME_SECTION_VISUALS.teamStudio, 'team.studio')

    const duplicatePosters = [...posterUsage.entries()].filter(([, slots]) => slots.length > 1)
    const duplicateVideos = [...videoUsage.entries()].filter(([, slots]) => slots.length > 1)

    expect(duplicatePosters).toEqual([])
    expect(duplicateVideos).toEqual([])
  })
})
