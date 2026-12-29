import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { reactive } from 'vue'
import galleryZh from '@/i18n/locales/zh/fork/gallery'
import GalleryFeed from '../GalleryFeed.vue'
import { galleryAPI, type GalleryItem } from '@/api/gallery'

const mockPush = vi.fn()
const mockReplace = vi.fn()
const mockRoute = reactive<{ query: Record<string, string> }>({ query: {} })
const mockAuth = reactive({ isAuthenticated: true, user: { id: 42 } })

vi.mock('vue-router', () => ({
  useRoute: () => mockRoute,
  useRouter: () => ({ push: mockPush, replace: mockReplace }),
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => mockAuth,
}))

vi.mock('@/composables/useUserShellTheme', () => ({
  useUserShellTheme: () => ({ userTheme: 'dark' }),
}))

const i18n = createI18n({
  legacy: false,
  locale: 'zh',
  messages: { zh: { gallery: galleryZh } },
})

function makeItem(overrides: Partial<GalleryItem> = {}): GalleryItem {
  return {
    public_id: 'gal_demo_1',
    source_type: 'video_job',
    status: 'published',
    is_featured: true,
    title: '雨夜听剑：废柴剑修一剑破苍穹',
    subtitle: '45 秒国风玄幻漫剧',
    channel: 'drama',
    tags: ['国风仙侠'],
    author_name: '创***',
    model: 'Kling 4.5',
    ratio: '9:16',
    duration_ms: 45_000,
    prompt_public: true,
    prompt: '暴雨悬崖古殿前，少年剑客一剑破苍穹。',
    media_type: 'video',
    media_url: 'https://gallery-cdn.ttapi.cloud/case-library/videos/a1_kling_xianxia_45s.mp4',
    poster_url: 'https://gallery-cdn.ttapi.cloud/case-library/posters/a1_kling_xianxia_45s.webp',
    watermark_mode: 'dynamic_dual',
    like_count: 18,
    remix_count: 5,
    liked: false,
    is_owner: false,
    created_at: '2026-12-29T12:00:00Z',
    ...overrides,
  }
}

describe('GalleryFeed', () => {
  beforeEach(() => {
    mockRoute.query = {}
    mockAuth.isAuthenticated = true
    mockPush.mockReset()
    mockReplace.mockReset()
    vi.restoreAllMocks()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('renders zero <video> tags on the masonry grid and omits forbidden jargon', async () => {
    const listSpy = vi.spyOn(galleryAPI, 'listItems').mockResolvedValue({
      items: [makeItem()],
      total: 1,
      has_more: false,
      guideline_version: 'v1',
    })

    const wrapper = mount(GalleryFeed, {
      global: {
        plugins: [i18n],
        stubs: { RouterLink: true, Teleport: true, Icon: true },
      },
    })
    await flushPromises()

    expect(listSpy).toHaveBeenCalledWith(
      expect.objectContaining({ channel: 'featured', sort: 'featured', limit: 16, offset: 0 }),
      expect.any(AbortSignal)
    )
    expect(wrapper.findAll('video')).toHaveLength(0)
    expect(wrapper.find('[data-test="gallery-card-gal_demo_1"]').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('共 1 件作品')
    expect(wrapper.text()).not.toContain('快速播放')
    expect(wrapper.text()).not.toContain('R2')
    expect(wrapper.text()).not.toContain('FastStart')
  })

  it('filters by 2-layer channel and topic tag', async () => {
    const listSpy = vi.spyOn(galleryAPI, 'listItems').mockResolvedValue({
      items: [makeItem()],
      total: 1,
      has_more: false,
      guideline_version: 'v1',
    })

    const wrapper = mount(GalleryFeed, {
      global: {
        plugins: [i18n],
        stubs: { RouterLink: true, Teleport: true, Icon: true },
      },
    })
    await flushPromises()

    await wrapper.get('[data-test="gallery-channel-drama"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-test="gallery-tag-国风仙侠"]').trigger('click')
    await flushPromises()

    expect(listSpy).toHaveBeenLastCalledWith(
      expect.objectContaining({ channel: 'drama', tag: '国风仙侠' }),
      expect.any(AbortSignal)
    )
  })

  it('loads watermarked video only after opening detail modal and supports remix + report auto-hide', async () => {
    vi.spyOn(galleryAPI, 'listItems').mockResolvedValue({
      items: [makeItem()],
      total: 1,
      has_more: false,
      guideline_version: 'v1',
    })
    const remixSpy = vi.spyOn(galleryAPI, 'remixItem').mockResolvedValue({ remix_count: 6 })
    const reportSpy = vi.spyOn(galleryAPI, 'reportItem').mockResolvedValue({ reported: true, hidden: true })

    const wrapper = mount(GalleryFeed, {
      global: {
        plugins: [i18n],
        stubs: { RouterLink: true, Teleport: true, Icon: true },
      },
    })
    await flushPromises()

    await wrapper.get('[data-test="gallery-card-gal_demo_1"]').trigger('click')
    await flushPromises()

    const video = wrapper.get('[data-test="gallery-detail-video"]')
    expect(video.attributes('src')).toBe('https://gallery-cdn.ttapi.cloud/case-library/videos/a1_kling_xianxia_45s.mp4')

    await wrapper.get('[data-test="gallery-report-trigger"]').trigger('click')
    await wrapper.get('[data-test="gallery-report-submit"]').trigger('click')
    await flushPromises()

    expect(reportSpy).toHaveBeenCalledWith('gal_demo_1', expect.objectContaining({ reason: '违规或不当内容' }))
    expect(wrapper.find('[data-test="gallery-card-gal_demo_1"]').exists()).toBe(false)

    // Verify remix handoff on a fresh mount
    const wrapper2 = mount(GalleryFeed, {
      global: {
        plugins: [i18n],
        stubs: { RouterLink: true, Teleport: true, Icon: true },
      },
    })
    await flushPromises()
    await wrapper2.get('[data-test="gallery-card-gal_demo_1"]').trigger('click')
    await flushPromises()
    await wrapper2.get('[data-test="gallery-remix-btn"]').trigger('click')
    await flushPromises()

    expect(remixSpy).toHaveBeenCalledWith('gal_demo_1')
    expect(mockPush).toHaveBeenCalledWith({ path: '/video-studio' })
  })

  it('shows isomorphic masonry skeletons immediately on mount and appends pagination without reshuffling existing columns', async () => {
    let resolvePage1!: (val: { items: GalleryItem[]; total: number; has_more: boolean; guideline_version: string }) => void
    const listSpy = vi
      .spyOn(galleryAPI, 'listItems')
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            resolvePage1 = resolve
          })
      )
      .mockResolvedValueOnce({
        items: [
          makeItem({ public_id: 'gal_5', ratio: '16:9' }),
          makeItem({ public_id: 'gal_6', ratio: '9:16' }),
        ],
        total: 6,
        has_more: false,
        guideline_version: 'v1',
      })

    const wrapper = mount(GalleryFeed, {
      global: {
        plugins: [i18n],
        stubs: { RouterLink: true, Teleport: true, Icon: true },
      },
    })

    // Skeletons appear immediately before API resolves
    expect(wrapper.find('[data-test="gallery-skeleton"]').exists()).toBe(true)
    expect(wrapper.findAll('[data-test="gallery-skeleton-card"]')).toHaveLength(12)

    resolvePage1({
      items: [
        makeItem({ public_id: 'gal_1', ratio: '16:9' }),
        makeItem({ public_id: 'gal_2', ratio: '9:16' }),
        makeItem({ public_id: 'gal_3', ratio: '3:4' }),
        makeItem({ public_id: 'gal_4', ratio: '16:9' }),
      ],
      total: 6,
      has_more: true,
      guideline_version: 'v1',
    })
    await flushPromises()

    expect(wrapper.find('[data-test="gallery-skeleton"]').exists()).toBe(false)

    // Record initial column index for every page-1 card
    const colOf = (id: string) =>
      wrapper.get(`[data-test="gallery-card-${id}"]`).element.closest('[data-col]')?.getAttribute('data-col')
    const beforeCols = ['gal_1', 'gal_2', 'gal_3', 'gal_4'].map(colOf)

    await wrapper.get('[data-test="gallery-load-more"]').trigger('click')
    await flushPromises()

    expect(listSpy).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[data-test="gallery-card-gal_5"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="gallery-card-gal_6"]').exists()).toBe(true)
    // Existing cards never reshuffle columns after pagination append
    expect(['gal_1', 'gal_2', 'gal_3', 'gal_4'].map(colOf)).toEqual(beforeCols)
  })

  it('starts muted hover preview strictly after 1200ms dwell, enforces single active preview, and cleans up on leave', async () => {
    vi.useFakeTimers()
    const matchMediaSpy = vi.spyOn(window, 'matchMedia').mockImplementation((query: string) => ({
      matches: query.includes('hover: hover') || query.includes('pointer: fine'),
      media: query,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn(),
    }) as MediaQueryList)
    try {
      vi.spyOn(galleryAPI, 'listItems').mockResolvedValue({
        items: [
          makeItem({ public_id: 'gal_a' }),
          makeItem({ public_id: 'gal_b', media_url: 'https://gallery-cdn.ttapi.cloud/case-library/videos/t1_kling_beasts_20s.mp4' }),
        ],
        total: 2,
        has_more: false,
        guideline_version: 'v1',
      })

      const wrapper = mount(GalleryFeed, {
        global: {
          plugins: [i18n],
          stubs: { RouterLink: true, Teleport: true, Icon: true },
        },
      })
      await flushPromises()

      const cardA = wrapper.get('[data-test="gallery-card-gal_a"]')
      const cardB = wrapper.get('[data-test="gallery-card-gal_b"]')

      await cardA.trigger('mouseenter')
      vi.advanceTimersByTime(600)
      await flushPromises()
      expect(wrapper.findAll('[data-test="gallery-hover-preview-video"]')).toHaveLength(0)

      vi.advanceTimersByTime(650)
      await flushPromises()
      const previewA = wrapper.findAll('[data-test="gallery-hover-preview-video"]')
      expect(previewA).toHaveLength(1)
      expect((previewA[0].element as HTMLVideoElement).muted).toBe(true)

      // Moving to card B stops A and allows at most 1 preview video globally
      await cardA.trigger('mouseleave')
      await cardB.trigger('mouseenter')
      expect(wrapper.findAll('[data-test="gallery-hover-preview-video"]')).toHaveLength(0)

      vi.advanceTimersByTime(1250)
      await flushPromises()
      const previewB = wrapper.findAll('[data-test="gallery-hover-preview-video"]')
      expect(previewB).toHaveLength(1)
      expect(previewB[0].attributes('src')).toContain('t1_kling_beasts_20s.mp4')

      await cardB.trigger('mouseleave')
      await flushPromises()
      expect(wrapper.findAll('[data-test="gallery-hover-preview-video"]')).toHaveLength(0)
    } finally {
      matchMediaSpy.mockRestore()
      vi.useRealTimers()
    }
  })
})
