import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { ref } from 'vue'
import type { ApiKey } from '@/types'
import KeysView from '../KeysView.vue'

const {
  listKeys,
  createKey,
  updateKey,
  getPublicSettings,
  getDashboardApiKeysUsage,
  getAvailableGroups,
  getUserGroupRates,
  listTeams,
  listProjects,
  showError,
  showSuccess,
} = vi.hoisted(() => ({
  listKeys: vi.fn(),
  createKey: vi.fn(),
  updateKey: vi.fn(),
  getPublicSettings: vi.fn(),
  getDashboardApiKeysUsage: vi.fn(),
  getAvailableGroups: vi.fn(),
  getUserGroupRates: vi.fn(),
  listTeams: vi.fn(),
  listProjects: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn(),
}))

vi.mock('@/api', () => ({
  keysAPI: {
    list: listKeys,
    create: createKey,
    update: updateKey,
    delete: vi.fn(),
    toggleStatus: vi.fn(),
  },
  authAPI: {
    getPublicSettings,
  },
  usageAPI: {
    getDashboardApiKeysUsage,
  },
  userGroupsAPI: {
    getAvailable: getAvailableGroups,
    getUserGroupRates,
  },
}))

vi.mock('@/api/team', () => ({
  teamAPI: {
    listTeams,
    listProjects,
  },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    cachedPublicSettings: { team_workspace_enabled: true },
    showError,
    showSuccess,
  }),
}))

vi.mock('@/stores/onboarding', () => ({
  useOnboardingStore: () => ({
    isCurrentStep: () => false,
    nextStep: vi.fn(),
  }),
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({
    copyToClipboard: vi.fn(),
  }),
}))

vi.mock('vue-router', async () => {
  const actual = await vi.importActual<typeof import('vue-router')>('vue-router')
  return {
    ...actual,
    useRoute: () => ({ query: {} }),
    useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
  }
})

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key,
      locale: ref('zh'),
    }),
  }
})

function makeKey(overrides: Partial<ApiKey> = {}): ApiKey {
  return {
    id: 1,
    user_id: 10,
    key: 'sk-test-1234',
    name: 'dev-key',
    group_id: 1,
    status: 'active',
    wallet_scope: 'personal',
    wallet_billing_mode: 'personal',
    ip_whitelist: [],
    ip_blacklist: [],
    quota: 0,
    quota_used: 0,
    rate_limit_5h: 0,
    rate_limit_1d: 0,
    rate_limit_7d: 0,
    expires_at: null,
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z',
    ...overrides,
  } as ApiKey
}

function mountKeysView() {
  return mount(KeysView, {
    global: {
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        TablePageLayout: { template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>' },
        DataTable: {
          name: 'DataTable',
          props: ['data', 'columns', 'loading'],
          template: `
            <table>
              <tbody>
                <tr v-for="row in data" :key="row.id" :data-row-id="row.id">
                  <td><slot name="cell-name" :row="row" :value="row.name" /></td>
                </tr>
              </tbody>
            </table>
          `,
        },
        BaseDialog: {
          props: ['show', 'title'],
          template: '<div v-if="show" data-test="dialog"><slot /><slot name="footer" /></div>',
        },
        Select: {
          props: ['modelValue', 'options'],
          emits: ['update:modelValue'],
          template: '<div data-test="group-select" />',
        },
        ConfirmDialog: true,
        BulkEditKeysModal: true,
        UseKeyModal: true,
        Pagination: true,
        GroupBadge: true,
        Icon: true,
        RouterLink: { template: '<a><slot /></a>' },
      },
    },
  })
}

describe('KeysView compact billing wallet switches', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    getPublicSettings.mockResolvedValue({ team_workspace_enabled: true })
    getDashboardApiKeysUsage.mockResolvedValue({ stats: {} })
    getAvailableGroups.mockResolvedValue([
      { id: 1, name: 'Standard', platform: 'anthropic', subscription_type: 'standard', rate_multiplier: 1, status: 'active' },
    ])
    getUserGroupRates.mockResolvedValue({})
    listTeams.mockResolvedValue([
      { id: 2, slug: 'zm', name: '众妙文化', description: '', owner_user_id: 10, status: 'active', role: 'owner', allow_member_create_key: true, created_at: '', updated_at: '' },
    ])
    listProjects.mockResolvedValue([])
    updateKey.mockResolvedValue({})
    createKey.mockResolvedValue({ id: 99, key: 'sk-created' })
  })

  it('switches personal/team and fallback inline in the API key list without a popover menu', async () => {
    const keys = [
      makeKey({ id: 1, name: 'Personal Key', wallet_scope: 'personal', wallet_billing_mode: 'personal' }),
      makeKey({ id: 2, name: 'Team Fallback Key', wallet_scope: 'team', wallet_billing_mode: 'team_then_personal', team_id: 2, team_name: '众妙文化' }),
      makeKey({ id: 3, name: 'Strict Team Key', wallet_scope: 'team', wallet_billing_mode: 'team', team_id: 2, team_name: '众妙文化' }),
    ]
    listKeys.mockResolvedValue({ items: keys, total: 3, page: 1, page_size: 20, pages: 1 })

    const wrapper = mountKeysView()
    await flushPromises()

    // Personal key shows inline Personal|Team switch and hides Fallback chip
    expect(wrapper.find('[data-testid="key-wallet-personal-btn-1"]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.find('[data-testid="key-wallet-team-btn-1"]').attributes('aria-pressed')).toBe('false')
    expect(wrapper.find('[data-testid="key-wallet-fallback-btn-1"]').exists()).toBe(false)

    // Clicking Team switches personal -> team_then_personal directly
    await wrapper.find('[data-testid="key-wallet-team-btn-1"]').trigger('click')
    await flushPromises()
    expect(updateKey).toHaveBeenCalledWith(1, { wallet_billing_mode: 'team_then_personal' })

    // Team fallback key shows Fallback chip ON; clicking toggles to strict team
    const fallbackBtn2 = wrapper.find('[data-testid="key-wallet-fallback-btn-2"]')
    expect(fallbackBtn2.exists()).toBe(true)
    expect(fallbackBtn2.attributes('aria-checked')).toBe('true')
    await fallbackBtn2.trigger('click')
    await flushPromises()
    expect(updateKey).toHaveBeenCalledWith(2, { wallet_billing_mode: 'team' })

    // Strict team key shows Fallback chip OFF; clicking enables team_then_personal
    const fallbackBtn3 = wrapper.find('[data-testid="key-wallet-fallback-btn-3"]')
    expect(fallbackBtn3.exists()).toBe(true)
    expect(fallbackBtn3.attributes('aria-checked')).toBe('false')
    await fallbackBtn3.trigger('click')
    await flushPromises()
    expect(updateKey).toHaveBeenCalledWith(3, { wallet_billing_mode: 'team_then_personal' })

    // Clicking Personal on a team key reverts directly to personal
    await wrapper.find('[data-testid="key-wallet-personal-btn-2"]').trigger('click')
    await flushPromises()
    expect(updateKey).toHaveBeenCalledWith(2, { wallet_billing_mode: 'personal' })
  })

  it('uses compact dual switches in the create API key modal for personal / team_then_personal / team', async () => {
    listKeys.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 20, pages: 0 })

    const wrapper = mountKeysView()
    await flushPromises()

    await wrapper.find('[data-tour="keys-create-btn"]').trigger('click')
    await flushPromises()

    const teamSwitch = wrapper.find('[data-testid="key-form-team-wallet-switch"]')
    expect(teamSwitch.exists()).toBe(true)
    expect(teamSwitch.attributes('aria-checked')).toBe('false')
    expect(wrapper.find('[data-testid="key-form-personal-fallback-switch"]').exists()).toBe(false)

    // Toggle team wallet ON -> enters team_then_personal and reveals fallback switch ON
    await teamSwitch.trigger('click')
    expect(teamSwitch.attributes('aria-checked')).toBe('true')
    const fallbackSwitch = wrapper.find('[data-testid="key-form-personal-fallback-switch"]')
    expect(fallbackSwitch.exists()).toBe(true)
    expect(fallbackSwitch.attributes('aria-checked')).toBe('true')

    // Toggle fallback OFF -> strict team
    await fallbackSwitch.trigger('click')
    expect(fallbackSwitch.attributes('aria-checked')).toBe('false')

    // Toggle team wallet OFF -> personal and hides fallback switch
    await teamSwitch.trigger('click')
    expect(teamSwitch.attributes('aria-checked')).toBe('false')
    expect(wrapper.find('[data-testid="key-form-personal-fallback-switch"]').exists()).toBe(false)
  })
})
