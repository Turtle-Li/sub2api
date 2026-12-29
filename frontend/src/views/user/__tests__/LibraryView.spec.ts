import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { nextTick, reactive } from 'vue'
import LibraryView from '../LibraryView.vue'
import { clearLibraryListCache } from '@/features/library/listCache'
import type {
  LibraryDetail,
  LibraryItem,
  LibraryMeta,
  LibraryPage,
  LibraryRecommendResult,
} from '@/api/library'

const mockRoute = reactive({
  name: 'Library',
  params: { tab: 'skills' as string },
  query: {} as Record<string, string>,
})

const mockRouter = {
  replace: vi.fn((loc: { params?: { tab?: string }; query?: Record<string, string> }) => {
    if (loc.params?.tab) mockRoute.params.tab = loc.params.tab
    mockRoute.query = { ...(loc.query ?? {}) }
    return Promise.resolve()
  }),
  push: vi.fn(() => Promise.resolve()),
}

vi.mock('vue-router', () => ({
  useRoute: () => mockRoute,
  useRouter: () => mockRouter,
}))

const mockCopy = vi.fn(() => Promise.resolve(true))
vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copyToClipboard: mockCopy }),
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({
    user: { id: 42 },
  }),
}))

const mockGetLibraryMeta = vi.fn<() => Promise<LibraryMeta>>()
const mockListLibraryItems = vi.fn<(...args: unknown[]) => Promise<LibraryPage>>()
const mockGetLibraryItem = vi.fn<(...args: unknown[]) => Promise<LibraryDetail>>()
const mockRecommendLibraryItems = vi.fn<(...args: unknown[]) => Promise<LibraryRecommendResult>>()

vi.mock('@/api/library', () => ({
  getLibraryMeta: (...args: unknown[]) => mockGetLibraryMeta(...(args as [])),
  listLibraryItems: (...args: unknown[]) => mockListLibraryItems(...args),
  getLibraryItem: (...args: unknown[]) => mockGetLibraryItem(...args),
  recommendLibraryItems: (...args: unknown[]) => mockRecommendLibraryItems(...args),
}))

const sampleSkills: LibraryItem[] = [
  {
    id: 'skill:impeccable',
    name: 'Impeccable',
    title: '装上 Impeccable，AI 不再交体面的默认稿',
    cat: 'UI',
    badge: '值得装',
    stars: 124422,
    repo: 'pbakaus/impeccable',
    verdict: '先给页面想一个主意再展开排版配色，从 0 做营销页明显更好看。',
    has_ab_image: true,
    has_ab_video: true,
    domain_tags: ['App与界面', '电商与平面视觉'],
    media_urls: {
      thumb: 'https://cdn.example.test/skills/impeccable-thumb.jpg',
      loop: 'https://cdn.example.test/skills/impeccable-loop.mp4',
      on_img: 'https://cdn.example.test/skills/impeccable-on.jpg',
      off_img: 'https://cdn.example.test/skills/impeccable-off.jpg',
    },
  },
  {
    id: 'skill:anime-motion',
    name: 'Anime Motion',
    title: '细腻的动效设计 Skill',
    cat: '动效',
    badge: '看场景备选',
    stars: 5300,
    verdict: '动效节奏自然流畅，适合交互落地页。',
    has_ab_image: false,
    media_urls: {
      thumb: 'https://cdn.example.test/skills/anime-thumb.jpg',
      loop: 'https://cdn.example.test/skills/anime-loop.mp4',
    },
  },
]

const sampleAds: LibraryItem[] = [
  {
    id: 'ad:o_demo1',
    title: '前 3 秒钩子拆解：爆款短视频模板',
    cat: 'AI图片修图',
    platform: 'tiktok',
    track: 'organic',
    kind: 'video',
    style_tier: 'talking',
    plays: 385000,
    dur: 28,
    one: '开头直击痛点，3 秒拉满完播率。',
    media_urls: {
      thumb: 'https://cdn.example.test/ads/o_demo1.jpg',
      video: 'https://cdn.example.test/ads/o_demo1.mp4',
    },
  },
]

const sampleAso: LibraryItem[] = [
  {
    id: 'aso:123456',
    title: 'SnapEdit Pro',
    cat: '摄影与录像',
    tone: 'dark',
    rev: 120000,
    one: '暗黑实拍对比突出修图前后差异。',
    media_urls: {
      icon: 'https://cdn.example.test/aso/icon.png',
      thumbs: [
        'https://cdn.example.test/aso/t1.jpg',
        'https://cdn.example.test/aso/t2.jpg',
        'https://cdn.example.test/aso/t3.jpg',
      ],
      shots: [
        'https://cdn.example.test/aso/s1.jpg',
        'https://cdn.example.test/aso/s2.jpg',
      ],
    },
  },
]

const baseMeta: LibraryMeta = {
  enabled: true,
  counts: { skills: 735, ads: 1606, aso: 788, playbooks: 52, directions: 32 },
  facets: {
    skills: {
      categories: ['平面', 'UI', '动效', '视频'],
      badges: ['值得装', '看场景备选'],
      domain_tags: ['电商与平面视觉', 'App与界面', '自媒体与动效视频'],
    },
    ads: {
      categories: ['AI图片修图', 'AI视频', '语言学习'],
      platforms: ['tiktok', 'meta', 'instagram'],
      tracks: ['organic', 'paid'],
      style_tiers: ['talking', 'faceless', 'light_pov'],
      kinds: ['video', 'photo'],
    },
    aso: {
      categories: ['摄影与录像', '效率', '健康健美'],
      tones: ['color', 'dark', 'light'],
    },
    playbooks: { categories: ['获客与增长', '产品设计'] },
    directions: { categories: [] },
  },
  facet_counts: {
    skills: {
      categories: { UI: 185, 动效: 176, 平面: 223, 视频: 151 },
      badges: { 值得装: 193 },
      domain_tags: { 电商与平面视觉: 456, App与界面: 430 },
    },
    ads: {
      tracks: { organic: 857, paid: 749 },
      platforms: { tiktok: 768, meta: 749, instagram: 89 },
    },
    aso: {
      tones: { color: 446, dark: 171, light: 171 },
    },
  },
}

let activeWrapper: VueWrapper | null = null

function mountLibrary() {
  activeWrapper = mount(LibraryView, {
    global: {
      stubs: {
        AppLayout: { template: '<div class="app-layout-stub"><slot /></div>' },
        Teleport: true,
      },
    },
  })
  return activeWrapper
}

describe('LibraryView', () => {
  afterEach(() => {
    activeWrapper?.unmount()
    activeWrapper = null
  })

  beforeEach(() => {
    clearLibraryListCache()
    vi.clearAllMocks()
    mockRoute.params.tab = 'skills'
    mockRoute.query = {}
    sessionStorage.clear()
    window.localStorage.removeItem('ttapi:library-ai-search-confirmed:v1')
    mockGetLibraryMeta.mockResolvedValue(baseMeta)
    mockListLibraryItems.mockImplementation(async (params: unknown) => {
      const p = params as { tab?: string; page?: number }
      if (p?.tab === 'ads') {
        return { enabled: true, tab: 'ads', total: 1, page: 1, page_size: 25, has_more: false, items: sampleAds }
      }
      if (p?.tab === 'aso') {
        return { enabled: true, tab: 'aso', total: 1, page: 1, page_size: 18, has_more: false, items: sampleAso }
      }
      return { enabled: true, tab: 'skills', total: 2, page: p?.page ?? 1, page_size: 24, has_more: false, items: sampleSkills }
    })
  })

  it('renders upstream-style gallery without oversized hero pair, showing crisp name, star count, compare button, and verdict', async () => {
    const wrapper = mountLibrary()
    await flushPromises()

    expect(wrapper.find('.lib-hero-pair').exists()).toBe(false)
    const cards = wrapper.findAll('.lib-skills-grid .lib-cd')
    expect(cards).toHaveLength(2)

    expect(cards[0].text()).toContain('Impeccable')
    expect(cards[0].text()).toContain('124k')
    expect(cards[0].text()).toContain('看对比')
    expect(cards[0].text()).toContain('先给页面想一个主意再展开排版配色')

    // Category dock shows ordered Chinese labels with exact counts
    const dockTabs = wrapper.findAll('.lib-dock-tab').map((b) => b.text())
    expect(dockTabs[0]).toContain('全部')
    expect(dockTabs[1]).toContain('界面与网页')
    expect(dockTabs[1]).toContain('185')
    expect(dockTabs[2]).toContain('动效与 3D')
    expect(dockTabs[3]).toContain('平面与品牌')
    expect(dockTabs[4]).toContain('视频创作')

    // No manual "加载更多" button exists (uses automatic infinite scroll)
    expect(wrapper.text()).not.toContain('加载更多')
  })

  it('命中频道同步恢复，软过期静默刷新，回到页面保留计数和卡片', async () => {
    const now = Date.now()
    const clock = vi.spyOn(Date, 'now').mockReturnValue(now)
    try {
      const wrapper = mountLibrary()
      await flushPromises()
      const tabs = wrapper.findAll('.lib-channel-btn')
      const count = tabs[0].get('.lib-channel-count').text()
      await tabs[1].trigger('click')
      await flushPromises()
      await tabs[0].trigger('click')
      expect(wrapper.find('.lib-skel-wrap').exists()).toBe(false)
      expect(wrapper.findAll('.lib-skills-grid .lib-cd')).toHaveLength(2)
      expect(mockListLibraryItems).toHaveBeenCalledTimes(2)
      await tabs[1].trigger('click')
      clock.mockReturnValue(now + 46_000)
      let finish!: (page: LibraryPage) => void
      mockListLibraryItems.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
      await tabs[0].trigger('click')
      expect(mockListLibraryItems).toHaveBeenCalledTimes(3)
      expect(wrapper.find('.lib-skel-wrap').exists()).toBe(false)
      expect(wrapper.findAll('.lib-skills-grid .lib-cd')).toHaveLength(2)
      finish({ enabled: true, tab: 'skills', total: 1, page: 1, page_size: 24, has_more: false, items: sampleSkills.slice(0, 1) })
      await flushPromises()
      expect(wrapper.findAll('.lib-skills-grid .lib-cd')).toHaveLength(1)
      wrapper.unmount()
      mockGetLibraryMeta.mockRejectedValueOnce(new Error('offline'))
      const restored = mountLibrary()
      await nextTick()
      expect(restored.get('.lib-channel-count').text()).toBe(count)
      expect(restored.findAll('.lib-skills-grid .lib-cd')).toHaveLength(1)
      expect(mockListLibraryItems).toHaveBeenCalledTimes(3)
      expect(mockGetLibraryMeta).toHaveBeenCalledTimes(2)
    } finally {
      clock.mockRestore()
    }
  })

  it('后台重验失败时保留可见内容，过期后再切回展示骨架', async () => {
    const now = Date.now()
    const clock = vi.spyOn(Date, 'now').mockReturnValue(now)
    try {
      const wrapper = mountLibrary()
      await flushPromises()
      const tabs = wrapper.findAll('.lib-channel-btn')
      await tabs[1].trigger('click')
      await flushPromises()
      clock.mockReturnValue(now + 46_000)
      mockListLibraryItems.mockRejectedValueOnce(new Error('offline'))
      await tabs[0].trigger('click')
      await flushPromises()
      expect(wrapper.findAll('.lib-skills-grid .lib-cd')).toHaveLength(2)
      expect(wrapper.text()).not.toContain('offline')
      await tabs[1].trigger('click')
      await flushPromises()
      clock.mockReturnValue(now + 180_000)
      mockListLibraryItems.mockImplementationOnce(() => new Promise(() => {}))
      await tabs[0].trigger('click')
      expect(wrapper.find('.lib-skel-wrap').exists()).toBe(true)
    } finally {
      clock.mockRestore()
    }
  })

  it('clears stale items immediately when switching tabs to prevent mismatched fallback flashes', async () => {
    let resolveAds: ((value: LibraryPage) => void) | null = null
    mockListLibraryItems.mockImplementation((params: unknown) => {
      const p = params as { tab?: string }
      if (p?.tab === 'ads') {
        return new Promise<LibraryPage>((resolve) => {
          resolveAds = resolve
        })
      }
      return Promise.resolve({
        enabled: true,
        tab: 'skills',
        total: 2,
        page: 1,
        page_size: 24,
        has_more: false,
        items: sampleSkills,
      })
    })

    const wrapper = mountLibrary()
    await flushPromises()
    expect(wrapper.findAll('.lib-skills-grid .lib-cd')).toHaveLength(2)

    // Switch to Ads tab while ads request is still in-flight
    const adsBtn = wrapper.findAll('.lib-channel-btn').find((b) => b.text().includes('视频推广'))
    expect(adsBtn).toBeDefined()
    await adsBtn!.trigger('click')

    // Must immediately show ads skeleton and zero stale cards (no "暂无预览图" flash)
    expect(wrapper.find('.lib-skel-wrap').exists()).toBe(true)
    expect(wrapper.findAll('.lib-ad-cd')).toHaveLength(0)

    // Resolve ads response
    resolveAds!({
      enabled: true,
      tab: 'ads',
      total: 1,
      page: 1,
      page_size: 25,
      has_more: false,
      items: sampleAds,
    })
    await flushPromises()

    expect(wrapper.find('.lib-skel-wrap').exists()).toBe(false)
    expect(wrapper.findAll('.lib-ad-cd')).toHaveLength(1)
    expect(wrapper.text()).toContain('39万 播放')
  })

  it('supports multi-facet filter popover and sort selection with active filter chips', async () => {
    const wrapper = mountLibrary()
    await flushPromises()

    // Open filter popover
    const filterBtn = wrapper.get('[data-test="library-filter-toggle"]')
    await filterBtn.trigger('click')
    expect(wrapper.find('.lib-fp').exists()).toBe(true)

    // Click "GitHub Star 最高" sort & "电商与平面视觉" domain tag
    const starSortBtn = wrapper.findAll('.lib-fp button').find((b) => b.text().includes('GitHub Star 最高'))
    expect(starSortBtn).toBeDefined()
    await starSortBtn!.trigger('click')
    await flushPromises()

    expect(mockListLibraryItems).toHaveBeenLastCalledWith(
      expect.objectContaining({ tab: 'skills', sort: 'stars' }),
      expect.anything()
    )
    expect(wrapper.find('.lib-fbtn-badge').text()).toBe('1')
    expect(wrapper.find('.lib-act').text()).toContain('按 Star 最高')

    // Click clear all
    const clearBtn = wrapper.find('.lib-act-clear')
    await clearBtn.trigger('click')
    await flushPromises()
    expect(wrapper.find('.lib-act').exists()).toBe(false)
  })

  it('triggers automatic next-page fetch via IntersectionObserver infinite scroll', async () => {
    const observers: Array<{ el: Element; cb: (entries: Array<{ isIntersecting: boolean; intersectionRatio: number }>) => void }> = []
    const originalIO = globalThis.IntersectionObserver

    class MockIO {
      private cb: (entries: Array<{ isIntersecting: boolean; intersectionRatio: number }>) => void
      constructor(cb: (entries: Array<{ isIntersecting: boolean; intersectionRatio: number }>) => void) {
        this.cb = cb
      }
      observe(el: Element) {
        observers.push({ el, cb: this.cb })
      }
      disconnect() {}
    }
    globalThis.IntersectionObserver = MockIO as unknown as typeof IntersectionObserver

    try {
      mockListLibraryItems.mockImplementation(async (params: unknown) => {
        const p = params as { page?: number }
        if (p?.page === 2) {
          return {
            enabled: true,
            tab: 'skills',
            total: 3,
            page: 2,
            page_size: 24,
            has_more: false,
            items: [
              {
                id: 'skill:page2-item',
                name: 'Page2 Skill',
                cat: 'UI',
                verdict: '第二页加载的 Skill',
                media_urls: { thumb: 'https://cdn.example.test/p2.jpg' },
              },
            ],
          }
        }
        return { enabled: true, tab: 'skills', total: 3, page: 1, page_size: 24, has_more: true, items: sampleSkills }
      })

      const wrapper = mountLibrary()
      await flushPromises()
      expect(wrapper.findAll('.lib-skills-grid .lib-cd')).toHaveLength(2)

      // Trigger only the sentinel observer (distinct from tile playback observers)
      const sentinelEntry = observers.find((o) => o.el.classList.contains('lib-sentinel'))
      expect(sentinelEntry).toBeDefined()
      sentinelEntry!.cb([{ isIntersecting: true, intersectionRatio: 1 }])
      await flushPromises()

      expect(mockListLibraryItems).toHaveBeenCalledWith(
        expect.objectContaining({ tab: 'skills', page: 2 }),
        expect.anything()
      )
      expect(wrapper.findAll('.lib-skills-grid .lib-cd')).toHaveLength(3)
      expect(wrapper.text()).toContain('Page2 Skill')
      const tabs = wrapper.findAll('.lib-channel-btn')
      await tabs[1].trigger('click')
      await flushPromises()
      await tabs[0].trigger('click')
      expect(wrapper.text()).toContain('Page2 Skill')
      expect(mockListLibraryItems).toHaveBeenCalledTimes(3)
      const clock = vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 46_000)
      try {
        await tabs[1].trigger('click')
        await flushPromises()
        await tabs[0].trigger('click')
        await flushPromises()
        expect(wrapper.text()).toContain('Page2 Skill')
        expect(mockListLibraryItems.mock.calls.filter(([params]) => (params as { page: number }).page === 2)).toHaveLength(1)
      } finally {
        clock.mockRestore()
      }
    } finally {
      globalThis.IntersectionObserver = originalIO
    }
  })

  it('opens split detail modal with structured array notes and stages workbench handoff', async () => {
    mockGetLibraryItem.mockResolvedValue({
      enabled: true,
      tab: 'skills',
      item: {
        ...sampleSkills[0],
        visual_vibe: ['强视觉母题', '克制精修'],
        best_for: ['营销落地页', '旧页换皮'],
        avoid_when: ['仅跑 polish 变化克制'],
      },
      handoff: {
        ref_id: 'skill:impeccable',
        ai_prompt: '使用 skill:impeccable',
        cli_show: 'ttapi library show skill:impeccable --json',
        cli_install: 'ttapi library install skill:impeccable --host auto',
        workbench_targets: ['image-studio', 'creative-canvas'],
      },
    })

    const wrapper = mountLibrary()
    await flushPromises()

    await wrapper.find('.lib-ab-btn').trigger('click')
    await flushPromises()

    expect(mockGetLibraryItem).toHaveBeenCalledWith('skill:impeccable', expect.anything())
    expect(wrapper.text()).toContain('强视觉母题 · 克制精修')
    expect(wrapper.text()).toContain('· 营销落地页')

    const toStudioBtn = wrapper.findAll('button').find((b) => b.text().includes('生图工作台'))
    expect(toStudioBtn).toBeDefined()
    await toStudioBtn!.trigger('click')

    expect(mockRouter.push).toHaveBeenCalledWith({
      path: '/image-studio',
      query: { from_library: 'skill:impeccable' },
    })
  })

  it('supports bookmarking items into personal favorites shelf and filtering by favorites', async () => {
    window.localStorage.clear()
    const wrapper = mountLibrary()
    await flushPromises()

    expect(wrapper.findAll('.lib-skills-grid .lib-cd')).toHaveLength(2)

    await wrapper.get('[data-test="card-fav-skill:impeccable"]').trigger('click')
    await flushPromises()

    const favToggle = wrapper.get('[data-test="library-favorites-toggle"]')
    expect(favToggle.text()).toContain('1')

    await favToggle.trigger('click')
    await flushPromises()

    const visibleCards = wrapper.findAll('.lib-skills-grid .lib-cd')
    expect(visibleCards).toHaveLength(1)
    expect(visibleCards[0].text()).toContain('Impeccable')
    expect(visibleCards[0].text()).not.toContain('Anime Motion')
    window.localStorage.clear()
  })

  it('never flashes "没有匹配的素材" while initial meta and items are still loading, and fetches both in parallel', async () => {
    let resolveMeta: ((value: LibraryMeta) => void) | null = null
    let resolveItems: ((value: LibraryPage) => void) | null = null

    mockGetLibraryMeta.mockImplementation(
      () =>
        new Promise<LibraryMeta>((resolve) => {
          resolveMeta = resolve
        })
    )
    mockListLibraryItems.mockImplementation(
      () =>
        new Promise<LibraryPage>((resolve) => {
          resolveItems = resolve
        })
    )

    const wrapper = mountLibrary()
    await flushPromises()

    // Both requests fire in parallel instead of waterfalling
    expect(mockGetLibraryMeta).toHaveBeenCalledTimes(1)
    expect(mockListLibraryItems).toHaveBeenCalledTimes(1)

    // While both are in-flight, skeleton is shown and empty state is NEVER flashed
    expect(wrapper.find('.lib-skel-wrap').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('没有匹配的素材')

    // Even after meta resolves while items are still in-flight, still show skeleton, no empty flash
    resolveMeta!({
      ...baseMeta,
      media_base_url: 'https://cdn.example.test/library',
    })
    await flushPromises()
    expect(wrapper.find('.lib-skel-wrap').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('没有匹配的素材')

    // Dynamic preconnect link injected for media CDN origin
    const preconnect = document.head.querySelector('link[rel="preconnect"][href="https://cdn.example.test"]')
    expect(preconnect).not.toBeNull()

    // Once items actually resolve with empty list, THEN empty state is shown
    resolveItems!({
      enabled: true,
      tab: 'skills',
      total: 0,
      page: 1,
      page_size: 24,
      has_more: false,
      items: [],
    })
    await flushPromises()
    expect(wrapper.find('.lib-skel-wrap').exists()).toBe(false)
    expect(wrapper.text()).toContain('没有匹配的素材')
  })

  it('renders graceful disabled state when LIBRARY_ENABLED=false', async () => {
    mockGetLibraryMeta.mockResolvedValue({ enabled: false, counts: {} })
    mockListLibraryItems.mockResolvedValue({
      enabled: false,
      tab: 'skills',
      total: 0,
      page: 1,
      page_size: 24,
      has_more: false,
      items: [],
    })
    const wrapper = mountLibrary()
    await flushPromises()

    expect(wrapper.text()).toContain('灵感与实测库尚未开启')
    expect(wrapper.text()).not.toContain('没有匹配的素材')
  })

  it('prompts permanent-balance confirmation before enabling AI search, scopes AI search to active filters, renders native gallery cards, and supports returning to full gallery', async () => {
    mockRecommendLibraryItems.mockResolvedValue({
      enabled: true,
      mode: 'ai_rerank',
      model: 'gpt-6-luna',
      filtered: true,
      actual_cost: 0.0024,
      currency: 'USD',
      funding_source: 'permanent_balance_only',
      idea: '柔和动效落地页',
      detected_intents: ['视频动效'],
      summary: '在当前筛选范围内精选了 1 个动效参考。',
      items: [
        {
          tab: 'skills',
          item: sampleSkills[1],
          reason: '「Anime Motion」节奏流畅，契合细腻交互动效需求。',
          how_to_use: '点开对比后可直接复制到 AI CLI 试做首屏动效。',
          matched_tags: ['动效'],
          score: 12.5,
        },
      ],
    })
    mockGetLibraryItem.mockResolvedValue({
      enabled: true,
      tab: 'skills',
      item: sampleSkills[1],
      handoff: {
        ref_id: 'skill:anime-motion',
        ai_prompt: '使用 skill:anime-motion',
        cli_show: 'ttapi library show skill:anime-motion --json',
        workbench_targets: ['image-studio'],
      },
    })

    const wrapper = mountLibrary()
    await flushPromises()

    // Pick a category filter first ("动效与 3D" -> cat="动效")
    const motionTab = wrapper.findAll('.lib-dock-tab').find((b) => b.text().includes('动效与 3D'))
    expect(motionTab).toBeDefined()
    await motionTab!.trigger('click')
    await flushPromises()

    // Clicking AI option opens balance confirmation dialog without showing raw model IDs or calling API early
    const aiToggle = wrapper.get('[data-test="library-ai-search-toggle"]')
    expect(aiToggle.text()).toBe('AI')
    expect(aiToggle.attributes('aria-pressed')).toBe('false')
    await aiToggle.trigger('click')
    const confirmBox = wrapper.get('[data-test="library-ai-confirm"]')
    expect(confirmBox.text()).toContain('账户永久余额')
    expect(confirmBox.text()).not.toContain('gpt-')
    expect(mockRecommendLibraryItems).not.toHaveBeenCalled()

    // Regression: mousedown/click INSIDE the Teleported modal must NEVER close it (only clicking backdrop outside closes it)
    const modalEl = confirmBox.element as HTMLElement
    modalEl.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }))
    modalEl.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await flushPromises()
    expect(wrapper.find('[data-test="library-ai-confirm"]').exists()).toBe(true)

    // Clicking the backdrop outside closes the modal cleanly
    const backdropEl = wrapper.get('[data-test="library-ai-confirm-backdrop"]').element as HTMLElement
    backdropEl.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }))
    backdropEl.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await flushPromises()
    expect(wrapper.find('[data-test="library-ai-confirm"]').exists()).toBe(false)

    // Re-open, mousedown + click Accept confirmation -> arms AI search and persists confirmation in localStorage
    await aiToggle.trigger('click')
    const acceptEl = wrapper.get('[data-test="library-ai-confirm-accept"]').element as HTMLElement
    acceptEl.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }))
    acceptEl.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await flushPromises()
    expect(wrapper.find('[data-test="library-ai-confirm"]').exists()).toBe(false)
    expect(window.localStorage.getItem('ttapi:library-ai-search-confirmed:v1')).toBe('1')
    expect(aiToggle.attributes('aria-pressed')).toBe('true')
    expect(aiToggle.classes()).toContain('is-active')
    expect(aiToggle.text()).toBe('AI')
    expect(wrapper.find('[data-test="library-ai-search-bar"]').exists()).toBe(false)

    // Press Enter to run AI search strictly within the active filter ("动效")
    const searchInput = wrapper.get('[data-test="library-search-input"]')
    await searchInput.setValue('柔和动效落地页')
    await searchInput.trigger('keydown.enter')
    await flushPromises()

    expect(mockRecommendLibraryItems).toHaveBeenCalledWith(
      expect.objectContaining({
        idea: '柔和动效落地页',
        tab: 'skills',
        cat: '动效',
        use_ai: true,
      }),
      expect.anything()
    )

    // Native full-size gallery cards + minimal status bar with 返回全部 & 重置
    const bar = wrapper.get('[data-test="library-ai-search-bar"]')
    expect(bar.text()).toContain('当前筛选范围内')
    expect(bar.text()).toContain('本次消耗 $0.0024')
    expect(bar.text()).not.toContain('gpt-6-luna')

    const resultsGrid = wrapper.get('[data-test="library-ai-results-grid"]')
    expect(resultsGrid.findAll('.lib-cd')).toHaveLength(1)
    expect(resultsGrid.text()).toContain('Anime Motion')

    // Click 返回全部 -> immediately returns to regular gallery
    await wrapper.get('[data-test="library-ai-back"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-test="library-ai-search-bar"]').exists()).toBe(false)
    expect(wrapper.findAll('.lib-skills-grid .lib-cd')).toHaveLength(2)

    // Clicking AI toggle while active immediately turns OFF AI search
    await aiToggle.trigger('click')
    await flushPromises()
    expect(aiToggle.attributes('aria-pressed')).toBe('false')
    expect(aiToggle.text()).toBe('AI')

    // Clicking AI toggle again re-enables immediately WITHOUT re-opening confirmation modal (persisted in localStorage)
    await aiToggle.trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-test="library-ai-confirm"]').exists()).toBe(false)
    expect(aiToggle.attributes('aria-pressed')).toBe('true')
    expect(aiToggle.classes()).toContain('is-active')
    expect(aiToggle.text()).toBe('AI')
  })

  it('keeps fixed-width count slots mounted in top channels and category dock before meta resolves (zero CLS)', async () => {
    let resolveMeta: ((value: LibraryMeta) => void) | null = null
    mockGetLibraryMeta.mockImplementation(
      () =>
        new Promise<LibraryMeta>((resolve) => {
          resolveMeta = resolve
        })
    )

    const wrapper = mountLibrary()
    await flushPromises()

    // Before meta resolves, all 4 top channel tabs and 5 skill dock tabs already mount fixed count slots
    const pendingChannelCounts = wrapper.findAll('.lib-channel-count')
    expect(pendingChannelCounts).toHaveLength(4)
    expect(pendingChannelCounts.every((el) => el.classes().includes('is-pending'))).toBe(true)

    const pendingDockCounts = wrapper.findAll('.lib-dock-count')
    expect(pendingDockCounts).toHaveLength(5)
    expect(pendingDockCounts.every((el) => el.classes().includes('is-pending'))).toBe(true)

    // After meta resolves, counts hydrate in place without adding/removing slot nodes
    resolveMeta!(baseMeta)
    await flushPromises()

    const resolvedChannelCounts = wrapper.findAll('.lib-channel-count')
    expect(resolvedChannelCounts).toHaveLength(4)
    expect(resolvedChannelCounts.every((el) => !el.classes().includes('is-pending'))).toBe(true)
    expect(resolvedChannelCounts[0].text()).toBe('735')
    expect(resolvedChannelCounts[1].text()).toBe('1,606')

    const resolvedDockCounts = wrapper.findAll('.lib-dock-count')
    expect(resolvedDockCounts).toHaveLength(5)
    expect(resolvedDockCounts.every((el) => !el.classes().includes('is-pending'))).toBe(true)
    expect(resolvedDockCounts[0].text()).toBe('735')
    expect(resolvedDockCounts[1].text()).toBe('185')
  })
})
