import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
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

const mountedWrappers: VueWrapper[] = []
function mountFeed() {
  const wrapper = mount(GalleryFeed, {
    global: {
      plugins: [i18n],
      stubs: { RouterLink: true, Teleport: true, Icon: true },
    },
  })
  mountedWrappers.push(wrapper)
  return wrapper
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
    while (mountedWrappers.length > 0) {
      mountedWrappers.pop()?.unmount()
    }
    vi.restoreAllMocks()
  })

  it('renders zero <video> tags on the masonry grid and omits forbidden jargon', async () => {
    const listSpy = vi.spyOn(galleryAPI, 'listItems').mockResolvedValue({
      items: [makeItem()],
      total: 1,
      has_more: false,
      guideline_version: 'v1',
    })

    const wrapper = mountFeed()
    await flushPromises()

    expect(listSpy).toHaveBeenCalledWith(
      expect.objectContaining({ channel: 'all', sort: 'recommended', limit: 16, offset: 0 }),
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

    const wrapper = mountFeed()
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

    const wrapper = mountFeed()
    await flushPromises()

    await wrapper.get('[data-test="gallery-card-gal_demo_1"]').trigger('click')
    await flushPromises()

    const video = wrapper.get('[data-test="gallery-detail-video"]')
    expect(video.attributes('src')).toBe('https://gallery-cdn.ttapi.cloud/case-library/videos/a1_kling_xianxia_45s.mp4')
    expect(video.attributes('poster')).toBeUndefined()
    expect(video.attributes('preload')).toBe('auto')
    expect(wrapper.text()).not.toContain('工作台个人原片始终无水印')

    const dlBtn = wrapper.get('[data-test="gallery-download-btn"]')
    expect(dlBtn.element.tagName).toBe('BUTTON')
    expect(dlBtn.attributes('target')).toBeUndefined()

    await wrapper.get('[data-test="gallery-report-trigger"]').trigger('click')
    await wrapper.get('[data-test="gallery-report-submit"]').trigger('click')
    await flushPromises()

    expect(reportSpy).toHaveBeenCalledWith('gal_demo_1', expect.objectContaining({ reason: '违规或不当内容' }))
    expect(wrapper.find('[data-test="gallery-card-gal_demo_1"]').exists()).toBe(false)

    // Verify remix handoff on a fresh mount
    const wrapper2 = mountFeed()
    await flushPromises()
    await wrapper2.get('[data-test="gallery-card-gal_demo_1"]').trigger('click')
    await flushPromises()
    await wrapper2.get('[data-test="gallery-remix-btn"]').trigger('click')
    await flushPromises()

    expect(remixSpy).toHaveBeenCalledWith('gal_demo_1')
    expect(mockPush).toHaveBeenCalledWith({ path: '/video-studio' })

    // Verify canvas-origin items automatically route to Infinite Canvas via the single remix button
    mockPush.mockClear()
    vi.spyOn(galleryAPI, 'listItems').mockResolvedValueOnce({
      items: [makeItem({ public_id: 'gal_canvas_1', source_type: 'canvas_export', channel: 'drama' })],
      total: 1,
      has_more: false,
      guideline_version: 'v1',
    })
    const wrapper3 = mountFeed()
    await flushPromises()
    await wrapper3.get('[data-test="gallery-card-gal_canvas_1"]').trigger('click')
    await flushPromises()
    expect(wrapper3.find('[data-test="gallery-remix-canvas-btn"]').exists()).toBe(false)
    await wrapper3.get('[data-test="gallery-remix-btn"]').trigger('click')
    await flushPromises()
    expect(mockPush).toHaveBeenCalledWith({ path: '/creative-canvas' })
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

    const wrapper = mountFeed()

    // Skeletons appear immediately before API resolves
    expect(wrapper.find('[data-test="gallery-skeleton"]').exists()).toBe(true)
    expect(wrapper.findAll('[data-test="gallery-skeleton-card"]')).toHaveLength(12)

    resolvePage1({
      items: [
        makeItem({ public_id: 'gal_1', ratio: '16:9' }),
        makeItem({ public_id: 'gal_2', ratio: '9:16' }),
        makeItem({ public_id: 'gal_3', ratio: '9:16' }),
        makeItem({ public_id: 'gal_4', ratio: '16:9' }),
      ],
      total: 6,
      has_more: true,
      guideline_version: 'v1',
    })
    await flushPromises()

    expect(wrapper.find('[data-test="gallery-skeleton"]').exists()).toBe(false)

    // Sealed row 0 (gal_1 16:9 + gal_2 9:16 + gal_3 9:16) must stay completely locked (0px drift) on pagination append
    const slotRectOf = (id: string) => {
      const slot = wrapper.get(`[data-test="gallery-card-${id}"]`).element.closest('[data-row]') as HTMLElement
      return {
        row: slot.getAttribute('data-row'),
        col: slot.getAttribute('data-col'),
        justified: slot.getAttribute('data-justified'),
        width: parseFloat(slot.style.width),
        height: parseFloat(slot.style.height),
        transform: slot.style.transform,
      }
    }
    const beforeRow0 = ['gal_1', 'gal_2', 'gal_3'].map(slotRectOf)
    expect(beforeRow0.every((r) => r.row === '0' && r.justified === '1')).toBe(true)
    // Uniform row height & zero gap: all items in row 0 share exact height, and 16:9 is >2.5x wider than 9:16
    expect(beforeRow0[0].height).toBe(beforeRow0[1].height)
    expect(beforeRow0[1].height).toBe(beforeRow0[2].height)
    expect(beforeRow0[0].width).toBeGreaterThan(beforeRow0[1].width * 2.5)

    await wrapper.get('[data-test="gallery-load-more"]').trigger('click')
    await flushPromises()

    expect(listSpy).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[data-test="gallery-card-gal_5"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="gallery-card-gal_6"]').exists()).toBe(true)
    // Already-sealed row 0 never shifts or resizes after pagination append
    expect(['gal_1', 'gal_2', 'gal_3'].map(slotRectOf)).toEqual(beforeRow0)
    // Landscape 16:9 items get hero/wide span styling while portrait stays compact single unit
    const spanOf = (id: string) =>
      Number(wrapper.get(`[data-test="gallery-card-${id}"]`).element.closest('[data-col-span]')?.getAttribute('data-col-span'))
    expect(spanOf('gal_1')).toBeGreaterThanOrEqual(2)
    expect(spanOf('gal_2')).toBe(1)
  })

  it('omits ratio dropdown, offers All channel + Recommended/Popular/Latest sorting, records detail view once, and auto-formats storyboard prompts', async () => {
    const storyboardPrompt =
      '史诗怪兽动画大片。0到6秒：深海巨鲸掀起百米巨浪。6到13秒：天空巨龙俯冲。13到20秒：三道光柱对撞。'
    const listSpy = vi.spyOn(galleryAPI, 'listItems').mockResolvedValue({
      items: [makeItem({ public_id: 'gal_story', ratio: '16:9', prompt: storyboardPrompt })],
      total: 1,
      has_more: false,
      guideline_version: 'v1',
    })
    const viewSpy = vi.spyOn(galleryAPI, 'recordView').mockResolvedValue({ view_count: 1, recorded: true })

    const wrapper = mountFeed()
    await flushPromises()

    // Streamlined controls: All channel + Recommended/Popular/Latest sort, no ratio dropdown
    expect(wrapper.find('[data-test="gallery-ratio-select"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="gallery-channel-all"]').text()).toBe('全部')
    expect(wrapper.find('[data-test="gallery-sort-featured"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="gallery-sort-recommended"]').text()).toBe('推荐')
    expect(wrapper.get('[data-test="gallery-sort-popular"]').text()).toBe('最热')
    expect(wrapper.get('[data-test="gallery-sort-latest"]').text()).toBe('最新')

    await wrapper.get('[data-test="gallery-sort-popular"]').trigger('click')
    await flushPromises()
    expect(listSpy).toHaveBeenLastCalledWith(
      expect.objectContaining({ channel: 'all', sort: 'popular' }),
      expect.any(AbortSignal)
    )

    await wrapper.get('[data-test="gallery-sort-latest"]').trigger('click')
    await flushPromises()
    expect(listSpy).toHaveBeenLastCalledWith(
      expect.objectContaining({ channel: 'all', sort: 'latest' }),
      expect.any(AbortSignal)
    )

    await wrapper.get('[data-test="gallery-card-gal_story"]').trigger('click')
    await flushPromises()
    expect(viewSpy).toHaveBeenCalledTimes(1)
    expect(viewSpy).toHaveBeenCalledWith('gal_story')

    const promptLines = wrapper.findAll('[data-test="gallery-detail-prompt"] .tt-gal-prompt-line')
    expect(promptLines).toHaveLength(4)
    expect(wrapper.findAll('[data-test="gallery-detail-prompt"] .tt-gal-prompt-timecode').map((el) => el.text())).toEqual([
      '0到6秒',
      '6到13秒',
      '13到20秒',
    ])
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

      const wrapper = mountFeed()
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

  it('renders processing items gracefully under My Works and polls silently until published', async () => {
    vi.useFakeTimers()
    try {
      mockRoute.query = { channel: 'mine' }
      const listMySpy = vi
        .spyOn(galleryAPI, 'listMyItems')
        .mockResolvedValueOnce({
          items: [
            makeItem({
              public_id: 'gal_async_1',
              status: 'processing',
              media_url: '',
              poster_url: '',
              is_owner: true,
            }),
          ],
          total: 1,
          has_more: false,
          guideline_version: 'v1',
        })
        .mockResolvedValueOnce({
          items: [
            makeItem({
              public_id: 'gal_async_1',
              status: 'published',
              is_owner: true,
            }),
          ],
          total: 1,
          has_more: false,
          guideline_version: 'v1',
        })

      const wrapper = mountFeed()
      await flushPromises()

      expect(listMySpy).toHaveBeenCalledTimes(1)
      expect(wrapper.find('[data-test="gallery-card-state-processing"]').exists()).toBe(true)

      vi.advanceTimersByTime(4100)
      await flushPromises()

      expect(listMySpy).toHaveBeenCalledTimes(2)
      expect(wrapper.find('[data-test="gallery-card-state-processing"]').exists()).toBe(false)
      expect(wrapper.find('img.tt-media-tile-poster').attributes('loading')).toBe('eager')
    } finally {
      vi.useRealTimers()
    }
  })
})
