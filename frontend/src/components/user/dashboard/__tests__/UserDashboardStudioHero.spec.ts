import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import UserDashboardStudioHero from '../UserDashboardStudioHero.vue'
import { BRAND_MEDIA } from '@/config/brandMedia'

vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    locale: { value: 'zh' },
    t: (key: string) => key,
  }),
}))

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
  })

  it('renders clean studio showcase and direct CLI/Team entries without placeholder command snippets', () => {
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
  })
})
