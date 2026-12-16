import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import UserDashboardStudioHero from '../UserDashboardStudioHero.vue'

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

    // Links to CLI setup and fixed /teams route (never 404 /team)
    const links = wrapper.findAll('a').map((a) => a.attributes('data-to'))
    expect(links).toContain('/settings/cli')
    expect(links).toContain('/teams')
    expect(links).not.toContain('/team')
  })
})
