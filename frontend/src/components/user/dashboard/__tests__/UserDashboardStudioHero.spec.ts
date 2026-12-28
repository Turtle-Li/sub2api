import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import UserDashboardStudioHero from '../UserDashboardStudioHero.vue'
import { BRAND_MEDIA } from '@/config/brandMedia'

const mockGetLibraryMeta = vi.fn()
const mockListLibraryItems = vi.fn()

vi.mock('@/api/library', () => ({
  getLibraryMeta: (...args: unknown[]) => mockGetLibraryMeta(...args),
  listLibraryItems: (...args: unknown[]) => mockListLibraryItems(...args),
}))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({
      locale: { value: 'zh' },
      t: (key: string) => key,
    }),
  }
})

const mockAuthStore = {
  user: {
    username: 'Turtle',
    email: 'turtle@example.com',
    balance: 128.5,
    bonus_balance: 10,
    frozen_balance: 3.5,
  },
}

const mockAppStore = {
  docUrl: 'https://docs.ttapi.cloud',
  cachedPublicSettings: {
    doc_url: 'https://docs.ttapi.cloud',
  },
}

vi.mock('@/stores/app', () => ({
  useAppStore: () => mockAppStore,
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => mockAuthStore,
}))

vi.mock('@/utils/featureFlags', () => ({
  FeatureFlags: {
    payment: 'payment',
    modelPlaza: 'modelPlaza',
    creativeCanvas: 'creativeCanvas',
    videoStudio: 'videoStudio',
    playground: 'playground',
    teamWorkspace: 'teamWorkspace',
  },
  isFeatureFlagEnabled: () => true,
}))

describe('UserDashboardStudioHero', () => {
  beforeEach(() => {
    mockAuthStore.user.frozen_balance = 3.5
    mockGetLibraryMeta.mockReset()
    mockListLibraryItems.mockReset()
    mockGetLibraryMeta.mockResolvedValue({ enabled: false, counts: {} })
    mockListLibraryItems.mockResolvedValue({ enabled: false, tab: 'skills', total: 0, page: 1, page_size: 4, has_more: false, items: [] })
  })

  it('renders clean studio showcase and direct CLI/Team entries without placeholder command snippets', async () => {
    const wrapper = mount(UserDashboardStudioHero, {
      props: {
        stats: {
          today_requests: 120,
          today_actual_cost: 4.25,
          active_api_keys: 2,
        } as any,
        loadingStats: false,
      },
      global: {
        stubs: {
          Icon: { template: '<i />' },
          RouterLink: {
            props: ['to'],
            template: '<a :data-to="typeof to === \'string\' ? to : to?.path"><slot /></a>',
          },
        },
      },
    })

    const text = wrapper.text()
    // No useless placeholder CLI command copy snippets
    expect(text).not.toContain('ANTHROPIC_AUTH_TOKEN')
    expect(text).not.toContain('sk-...')
    expect(text).not.toContain('复制命令')

    // Displays unified balance + frozen indicator + web studios (no redundant membership badge in hero)
    expect(text).toContain('$138.50')
    expect(text).toContain('冻结中 $3.50')
    expect(wrapper.find('[data-test="hero-membership-level"]').exists()).toBe(false)
    expect(text).toContain('网页聚合工坊')

    // Links to CLI setup, fixed /teams route (never 404 /team), digital human studio, and docs
    const links = wrapper.findAll('a').map((a) => a.attributes('data-to'))
    expect(links).toContain('/settings/cli')
    expect(links).toContain('/teams')
    expect(links).not.toContain('/team')
    expect(text).toContain('数字人工作台')
    expect(wrapper.find('[data-test="hero-docs-entry"]').attributes('href')).toBe('https://docs.ttapi.cloud/')

    // Playground card uses its dedicated prism visual instead of reusing sceneAudio
    const playgroundImg = wrapper.find('a[data-to="/playground"] img')
    expect(playgroundImg.exists()).toBe(true)
    expect(playgroundImg.attributes('src')).toBe(BRAND_MEDIA.scenePlayground)
    expect(playgroundImg.attributes('src')).not.toBe(BRAND_MEDIA.sceneAudio)
    expect(wrapper.findAll('[data-test="dashboard-library-showcase"] .grid[aria-hidden] > div')).toHaveLength(4)
    await flushPromises()
    // An explicit disablement removes the reserved section.
    expect(wrapper.find('[data-test="dashboard-library-showcase"]').exists()).toBe(false)
  })

  it('renders live inspiration library showcase with channel switching when LIBRARY_ENABLED=true', async () => {
    mockGetLibraryMeta.mockResolvedValue({
      enabled: true,
      counts: { skills: 735, ads: 1606, aso: 788, playbooks: 58, directions: 90 },
    })
    mockListLibraryItems.mockImplementation(async (params: { tab: string }) => {
      if (params.tab === 'ads') {
        return {
          enabled: true,
          tab: 'ads',
          total: 1606,
          page: 1,
          page_size: 4,
          has_more: true,
          items: [
            {
              id: 'ad:viral-hook',
              title: '3秒反差开场带货短视频',
              platform: 'tiktok',
              plays: 420000,
              media_urls: { thumb: 'https://cdn.example.test/ad.jpg', video: 'https://cdn.example.test/ad.mp4' },
            },
          ],
        }
      }
      return {
        enabled: true,
        tab: 'skills',
        total: 735,
        page: 1,
        page_size: 4,
        has_more: true,
        items: [
          {
            id: 'skill:impeccable',
            name: 'Impeccable',
            cat: 'UI',
            stars: 124000,
            verdict: '先定视觉母题再展开排版配色。',
            media_urls: { thumb: 'https://cdn.example.test/s.jpg', loop: 'https://cdn.example.test/s.mp4' },
          },
        ],
      }
    })

    const wrapper = mount(UserDashboardStudioHero, {
      props: { stats: null, loadingStats: false },
      global: {
        stubs: {
          Icon: { template: '<i />' },
          RouterLink: {
            props: ['to'],
            template: '<a :data-to="typeof to === \'string\' ? to : to?.path"><slot /></a>',
          },
        },
      },
    })
    await flushPromises()

    const showcase = wrapper.get('[data-test="dashboard-library-showcase"]')
    expect(showcase.text()).toContain('灵感与实测库')
    expect(showcase.text()).toContain('3,277 实测案例')
    expect(showcase.text()).toContain('Impeccable')

    await wrapper.get('[data-test="dashboard-library-tab-ads"]').trigger('click')
    await flushPromises()
    expect(mockListLibraryItems).toHaveBeenCalledWith(
      expect.objectContaining({ tab: 'ads', page: 1, page_size: 4, has_video: true }),
      expect.anything(),
    )
    expect(showcase.text()).toContain('3秒反差开场带货短视频')
  })
})
