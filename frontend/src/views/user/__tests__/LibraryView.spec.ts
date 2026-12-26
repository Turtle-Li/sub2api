import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as libraryApi from '@/api/library'
import type { LibraryDetail, LibraryMeta, LibraryPage } from '@/api/library'
import { formatItemStat } from '@/features/library/formatters'
import { LIBRARY_HANDOFF_STORAGE_KEY, readLibraryWorkbenchHandoff } from '@/features/library/handoff'
import LibraryView from '../LibraryView.vue'

vi.mock('@/components/layout/AppLayout.vue', () => ({
  default: { template: '<main class="mock-layout"><slot /></main>' },
}))

const copySpy = vi.fn()
vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({
    copied: { value: false },
    copyToClipboard: copySpy,
  }),
}))

const mockMeta: LibraryMeta = {
  enabled: true,
  profile_name: 'cn_ecom_media_app_full_media',
  media_base_url: 'https://cdn.example.test/library/content',
  counts: {
    skills: 735,
    ads: 1606,
    aso: 788,
    playbooks: 52,
    directions: 32,
  },
  facets: {
    skills: { categories: ['UI', '平面', '动效', '视频'], badges: ['值得装', '看场景备选'] },
    ads: { categories: ['效率工具', '电商带货'], kinds: ['video', 'photo'] },
    aso: { categories: ['效率', '工具'] },
    playbooks: { categories: ['增长策略'] },
  },
}

const mockSkillsPage: LibraryPage = {
  enabled: true,
  tab: 'skills',
  total: 3,
  page: 1,
  page_size: 24,
  has_more: false,
  items: [
    {
      id: 'skill:hero-ui-1',
      title: 'Anthropic Frontend Design',
      cat: 'UI',
      badge: '值得装',
      stars: 12400,
      oneliner: '高对比视觉系统与排版节奏',
      has_ab_image: true,
      media_urls: {
        thumb: 'https://cdn.example.test/hero1-thumb.jpg',
        on_img: 'https://cdn.example.test/hero1-on.jpg',
        off_img: 'https://cdn.example.test/hero1-off.jpg',
      },
    },
    {
      id: 'skill:hero-poster-2',
      title: 'Baoyu Poster Craft',
      cat: '平面',
      badge: '值得装',
      stars: 5300,
      oneliner: '中文海报与电商主图构图',
      has_ab_image: true,
      media_urls: {
        thumb: 'https://cdn.example.test/hero2-thumb.jpg',
        on_img: 'https://cdn.example.test/hero2-on.jpg',
        off_img: 'https://cdn.example.test/hero2-off.jpg',
      },
    },
    {
      id: 'skill:gallery-motion-3',
      title: 'Motion Kit Pro',
      cat: '动效',
      badge: '看场景备选',
      has_ab_video: true,
      media_urls: {
        thumb: 'https://cdn.example.test/gal3-thumb.jpg',
      },
    },
  ],
}

const mockAdsPage: LibraryPage = {
  enabled: true,
  tab: 'ads',
  total: 1,
  page: 1,
  page_size: 25,
  has_more: false,
  items: [
    {
      id: 'ad:o_slide1',
      title: '极简图文轮播拆解',
      cat: '电商带货',
      kind: 'photo',
      plays: 1250000,
      slides_count: 2,
      media_urls: {
        thumb: 'https://cdn.example.test/ad-slide-1.jpg',
        slides: [
          'https://cdn.example.test/ad-slide-1.jpg',
          'https://cdn.example.test/ad-slide-2.jpg',
        ],
      },
    },
  ],
}

const mockAsoPage: LibraryPage = {
  enabled: true,
  tab: 'aso',
  total: 1,
  page: 1,
  page_size: 18,
  has_more: false,
  items: [
    {
      id: 'aso:6473753684',
      title: 'FocusFlow 专注清单',
      cat: '效率',
      rev: 180000,
      media_urls: {
        icon: 'https://cdn.example.test/aso-icon.png',
        thumbs: [
          'https://cdn.example.test/aso-t1.jpg',
          'https://cdn.example.test/aso-t2.jpg',
          'https://cdn.example.test/aso-t3.jpg',
        ],
        shots: [
          'https://cdn.example.test/aso-s1.jpg',
          'https://cdn.example.test/aso-s2.jpg',
          'https://cdn.example.test/aso-s3.jpg',
        ],
      },
    },
  ],
}

const mockSkillDetail: LibraryDetail = {
  enabled: true,
  tab: 'skills',
  item: {
    ...mockSkillsPage.items[0],
    visual_vibe: '编辑部杂志高对比暗夜风',
    best_for: '落地页与作品展示站',
    avoid_when: '重度后台表单页',
  },
  content_markdown: '## 实测亮点\n- 层次分明\n\n> 实测通过率高',
  handoff: {
    ref_id: 'skill:hero-ui-1',
    ai_prompt: '我想使用 [skill:hero-ui-1] 完成页面设计',
    cli_show: 'ttapi library show skill:hero-ui-1 --json',
    cli_install: 'ttapi library install skill:hero-ui-1 --host auto',
    zero_install_prompt: '使用高对比排版约束完成页面设计',
    workbench_targets: ['image-studio', 'creative-canvas'],
  },
}

const mockAdDetail: LibraryDetail = {
  enabled: true,
  tab: 'ads',
  item: mockAdsPage.items[0],
  content_markdown: '## 前 3 秒钩子\n强对比痛点直击',
  handoff: {
    ref_id: 'ad:o_slide1',
    ai_prompt: '请参考 [ad:o_slide1] 改写小红书图文',
    cli_show: 'ttapi library show ad:o_slide1 --json',
    cli_fetch: 'ttapi library fetch ad:o_slide1 --out ./ref',
    workbench_targets: ['image-studio'],
  },
}

const mockAsoDetail: LibraryDetail = {
  enabled: true,
  tab: 'aso',
  item: mockAsoPage.items[0],
  content_markdown: '## 首屏构图\n居中大字卖点',
  handoff: {
    ref_id: 'aso:6473753684',
    ai_prompt: '请参考 [aso:6473753684] 生成商店页主图',
    cli_show: 'ttapi library show aso:6473753684 --json',
    cli_fetch: 'ttapi library fetch aso:6473753684 --out ./ref',
    workbench_targets: ['image-studio'],
  },
}

let wrapper: VueWrapper | null = null
let router: Router

async function mountLibrary(initialPath = '/library/skills') {
  const pinia = createPinia()
  setActivePinia(pinia)
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/library/:tab(skills|ads|aso|playbooks|directions)?', name: 'Library', component: LibraryView },
      { path: '/image-studio', name: 'ImageStudio', component: { template: '<div>ImageStudio</div>' } },
      { path: '/creative-canvas', name: 'CreativeCanvas', component: { template: '<div>Canvas</div>' } },
    ],
  })
  await router.push(initialPath)
  await router.isReady()

  wrapper = mount(LibraryView, {
    attachTo: document.body,
    global: {
      plugins: [pinia, router],
    },
  })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  copySpy.mockReset()
  sessionStorage.clear()
  vi.spyOn(libraryApi, 'getLibraryMeta').mockResolvedValue(mockMeta)
  vi.spyOn(libraryApi, 'listLibraryItems').mockImplementation(async (params) => {
    if (params.tab === 'ads') return mockAdsPage
    if (params.tab === 'aso') return mockAsoPage
    return mockSkillsPage
  })
  vi.spyOn(libraryApi, 'getLibraryItem').mockImplementation(async (id) => {
    if (id.startsWith('ad:')) return mockAdDetail
    if (id.startsWith('aso:')) return mockAsoDetail
    return mockSkillDetail
  })
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  document.body.innerHTML = ''
  vi.restoreAllMocks()
})

describe('LibraryView visual gallery', () => {
  it('formats real catalog stats accurately across channels', () => {
    expect(formatItemStat(mockSkillsPage.items[0], 'skills')).toBe('★ 12.4k')
    expect(formatItemStat(mockAdsPage.items[0], 'ads')).toBe('1.3M 播放')
    expect(formatItemStat({ id: 'ad:mid1', plays: 38500 }, 'ads')).toBe('3.9万 播放')
    expect(formatItemStat({ id: 'ad:mid2', plays: 385000 }, 'ads')).toBe('39万 播放')
    expect(formatItemStat({ id: 'ad:evergreen', days: 120 }, 'ads')).toBe('常青 120 天')
    expect(formatItemStat(mockAsoPage.items[0], 'aso')).toBe('$180K/月')
  })

  it('renders deduplicated hero pair with in-place ON/OFF toggle and instant AI copy', async () => {
    const w = await mountLibrary('/library/skills')

    // Hero pair gets the first 2 compare-enabled items; gallery below only renders the remaining 1.
    expect(w.findAll('.lib-hero-card')).toHaveLength(2)
    expect(w.findAll('.lib-skill-card')).toHaveLength(1)
    expect(w.text()).not.toContain('TTAPI / LIBRARY')

    // Toggle first hero card from ON to OFF in place.
    const firstHero = w.findAll('.lib-hero-card')[0]
    expect(firstHero.get('img').attributes('src')).toBe('https://cdn.example.test/hero1-on.jpg')
    await firstHero.findAll('.lib-ab-switch button')[1].trigger('click')
    expect(firstHero.get('img').attributes('src')).toBe('https://cdn.example.test/hero1-off.jpg')

    // Instant card-level AI copy without forcing detail modal open.
    await firstHero.get('.lib-cta-pill').trigger('click')
    expect(copySpy).toHaveBeenCalledTimes(1)
    expect(copySpy.mock.calls[0][0]).toContain('skill:hero-ui-1')
    expect(document.querySelector('.lib-modal-backdrop')).toBeNull()
  })

  it('opens split-screen Skills modal with clip-path curtain, exclusive side view, and workbench handoff', async () => {
    const w = await mountLibrary('/library/skills')
    await w.findAll('.lib-hero-stage')[0].trigger('click')
    await flushPromises()

    const modal = document.querySelector('.lib-modal-backdrop')
    expect(modal).not.toBeNull()
    // Lightbox must stay strictly closed on modal open.
    expect(document.querySelector('.lib-lightbox-backdrop')).toBeNull()

    // Curtain uses clip-path rather than width distortion, and side view is hidden.
    const overlay = document.querySelector('.lib-curtain-layer.is-overlay') as HTMLElement
    expect(overlay.style.clipPath).toContain('inset(')
    expect(document.querySelector('.lib-side-compare')).toBeNull()

    // Switch to side-by-side mode: curtain disappears, side view appears.
    const segButtons = Array.from(document.querySelectorAll<HTMLButtonElement>('.lib-seg-btn'))
    segButtons.find((btn) => btn.textContent?.includes('并排对比'))?.click()
    await flushPromises()
    expect(document.querySelector('.lib-curtain-stage')).toBeNull()
    expect(document.querySelector('.lib-side-compare')).not.toBeNull()

    // Switch action dock to zero-install prompt and copy.
    const dockTabs = Array.from(document.querySelectorAll<HTMLButtonElement>('.lib-dock-tab'))
    dockTabs.find((btn) => btn.textContent?.includes('零安装'))?.click()
    await flushPromises()
    document.querySelector<HTMLButtonElement>('.lib-dock-primary-row .lib-btn')?.click()
    expect(copySpy).toHaveBeenLastCalledWith('使用高对比排版约束完成页面设计', '已复制零安装 Prompt')

    // Handoff to Image Studio stages sessionStorage and navigates.
    const studioBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('.lib-workbench-btns button'))
      .find((btn) => btn.textContent?.includes('生图工作台'))
    studioBtn?.click()
    await flushPromises()

    const staged = readLibraryWorkbenchHandoff()
    expect(staged?.ref_id).toBe('skill:hero-ui-1')
    expect(staged?.reference_image_urls).toContain('https://cdn.example.test/hero1-on.jpg')
    expect(sessionStorage.getItem(LIBRARY_HANDOFF_STORAGE_KEY)).toBeTruthy()
    expect(router.currentRoute.value.path).toBe('/image-studio')
    expect(router.currentRoute.value.query.from_library).toBe('skill:hero-ui-1')
  })

  it('switches Ads carousel slides accurately and keeps Lightbox closed by default', async () => {
    const w = await mountLibrary('/library/ads')
    expect(w.findAll('.lib-ad-card')).toHaveLength(1)
    expect(w.text()).toContain('1.3M 播放')

    await w.get('.lib-ad-card').trigger('click')
    await flushPromises()

    expect(document.querySelector('.lib-lightbox-backdrop')).toBeNull()
    const mainImg = () => document.querySelector<HTMLImageElement>('.lib-carousel-main img')?.getAttribute('src')
    expect(mainImg()).toBe('https://cdn.example.test/ad-slide-1.jpg')

    const thumbs = document.querySelectorAll<HTMLButtonElement>('.lib-thumb-strip .lib-strip-item')
    expect(thumbs).toHaveLength(2)
    thumbs[1].click()
    await flushPromises()
    expect(mainImg()).toBe('https://cdn.example.test/ad-slide-2.jpg')
  })

  it('renders ASO 3-phone showcase and supports explicit full-res Lightbox keyboard navigation', async () => {
    const w = await mountLibrary('/library/aso')
    expect(w.findAll('.lib-aso-card')).toHaveLength(1)
    expect(w.findAll('.lib-phone-slot')).toHaveLength(3)
    expect(w.text()).toContain('$180K/月')

    await w.get('.lib-aso-stage-deck').trigger('click')
    await flushPromises()

    // Lightbox is strictly closed until user explicitly triggers it.
    expect(document.querySelector('.lib-lightbox-backdrop')).toBeNull()

    const lightboxBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('.lib-stage-chip'))
      .find((btn) => btn.textContent?.includes('无损原图灯箱'))
    lightboxBtn?.click()
    await flushPromises()

    expect(document.querySelector('.lib-lightbox-backdrop')).not.toBeNull()
    expect(document.querySelector('.lib-lightbox-counter')?.textContent).toContain('1 / 3')

    // ArrowRight moves to shot 2; first Escape closes only Lightbox; second Escape closes modal.
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight' }))
    await flushPromises()
    expect(document.querySelector('.lib-lightbox-counter')?.textContent).toContain('2 / 3')

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(document.querySelector('.lib-lightbox-backdrop')).toBeNull()
    expect(document.querySelector('.lib-modal-backdrop')).not.toBeNull()

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(document.querySelector('.lib-modal-backdrop')).toBeNull()
  })

  it('shows graceful empty state when library feature is disabled', async () => {
    vi.mocked(libraryApi.getLibraryMeta).mockResolvedValueOnce({ enabled: false, counts: {} })
    const w = await mountLibrary('/library/skills')
    expect(w.text()).toContain('灵感与实测库尚未开启')
    expect(w.text()).toContain('LIBRARY_ENABLED=true')
  })
})
