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

  it('switches personal/team in place without reloading the table and keeps fallback inside a non-shifting popover', async () => {
    const keys = [
      makeKey({ id: 1, name: 'Personal Key', wallet_scope: 'personal', wallet_billing_mode: 'personal' }),
      makeKey({ id: 2, name: 'Team Fallback Key', wallet_scope: 'team', wallet_billing_mode: 'team_then_personal', team_id: 2, team_name: '众妙文化' }),
      makeKey({ id: 3, name: 'Strict Team Key', wallet_scope: 'team', wallet_billing_mode: 'team', team_id: 2, team_name: '众妙文化' }),
    ]
    listKeys.mockResolvedValue({ items: keys, total: 3, page: 1, page_size: 20, pages: 1 })
    updateKey.mockImplementation(async (id: number, payload: { wallet_billing_mode?: string }) => ({
      id,
      wallet_billing_mode: payload.wallet_billing_mode,
      wallet_scope: payload.wallet_billing_mode === 'personal' ? 'personal' : 'team',
      team_id: payload.wallet_billing_mode === 'personal' ? null : 2,
      team_name: payload.wallet_billing_mode === 'personal' ? '' : '众妙文化',
    }))

    const wrapper = mountKeysView()
    await flushPromises()
    expect(listKeys).toHaveBeenCalledTimes(1)

    // No inline fallback chip next to any row — all Personal|Team switches stay strictly aligned
    expect(wrapper.find('[data-testid="key-wallet-fallback-btn-1"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="key-wallet-fallback-btn-2"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="key-wallet-fallback-btn-3"]').exists()).toBe(false)

    // Subtle corner dot only appears on team_then_personal row
    expect(wrapper.find('[data-testid="key-wallet-fallback-indicator-1"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="key-wallet-fallback-indicator-2"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="key-wallet-fallback-indicator-3"]').exists()).toBe(false)

    // Clicking Team switches personal -> team_then_personal in place without reloading listKeys
    await wrapper.find('[data-testid="key-wallet-team-btn-1"]').trigger('click')
    await flushPromises()
    expect(updateKey).toHaveBeenCalledWith(1, { wallet_billing_mode: 'team_then_personal' })
    expect(listKeys).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[data-testid="key-wallet-team-btn-1"]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.find('[data-testid="key-wallet-fallback-indicator-1"]').exists()).toBe(true)

    // Clicking an active Team button opens the lightweight popover to toggle fallback without reloading
    await wrapper.find('[data-testid="key-wallet-team-btn-2"]').trigger('click')
    await flushPromises()
    const fallbackBtn2 = document.body.querySelector('[data-testid="key-wallet-fallback-btn-2"]') as HTMLButtonElement | null
    expect(fallbackBtn2).not.toBeNull()
    expect(fallbackBtn2?.getAttribute('aria-checked')).toBe('true')
    fallbackBtn2!.click()
    await flushPromises()
    expect(updateKey).toHaveBeenCalledWith(2, { wallet_billing_mode: 'team' })
    expect(listKeys).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[data-testid="key-wallet-fallback-indicator-2"]').exists()).toBe(false)

    // Clicking active Team button on strict team key opens popover with fallback OFF; toggling enables fallback
    await wrapper.find('[data-testid="key-wallet-team-btn-3"]').trigger('click')
    await flushPromises()
    const fallbackBtn3 = document.body.querySelector('[data-testid="key-wallet-fallback-btn-3"]') as HTMLButtonElement | null
    expect(fallbackBtn3).not.toBeNull()
    expect(fallbackBtn3?.getAttribute('aria-checked')).toBe('false')
    fallbackBtn3!.click()
    await flushPromises()
    expect(updateKey).toHaveBeenCalledWith(3, { wallet_billing_mode: 'team_then_personal' })
    expect(listKeys).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[data-testid="key-wallet-fallback-indicator-3"]').exists()).toBe(true)

    // Clicking Personal reverts directly to personal in place without reloading
    await wrapper.find('[data-testid="key-wallet-personal-btn-2"]').trigger('click')
    await flushPromises()
    expect(updateKey).toHaveBeenCalledWith(2, { wallet_billing_mode: 'personal' })
    expect(listKeys).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[data-testid="key-wallet-personal-btn-2"]').attributes('aria-pressed')).toBe('true')

    wrapper.unmount()
  })

  it('blocks switching personal key on unauthorized exclusive or member-restricted group immediately and flags legacy ineligible team keys', async () => {
    const keys = [
      makeKey({ id: 1, name: 'Personal Key', wallet_scope: 'personal', wallet_billing_mode: 'personal' }),
      makeKey({
        id: 4,
        name: 'Legacy Exclusive Team Key',
        group_id: 52,
        group: { id: 52, name: '测试分组', platform: 'openai', subscription_type: 'standard', is_exclusive: true, rate_multiplier: 1, status: 'active' } as any,
        wallet_scope: 'team',
        wallet_billing_mode: 'team_then_personal',
        team_id: 2,
        team_name: '众妙文化',
      }),
      makeKey({
        id: 5,
        name: 'Personal Exclusive Key',
        group_id: 52,
        group: { id: 52, name: '测试分组', platform: 'openai', subscription_type: 'standard', is_exclusive: true, rate_multiplier: 1, status: 'active' } as any,
        wallet_scope: 'personal',
        wallet_billing_mode: 'personal',
      }),
    ]
    listTeams.mockResolvedValue([
      {
        id: 2,
        slug: 'zm',
        name: '众妙文化',
        description: '',
        owner_user_id: 10,
        status: 'active',
        role: 'owner',
        allow_member_create_key: true,
        exclusive_group_ids: [],
        allowed_group_ids: [],
        my_allowed_group_ids: [],
        created_at: '',
        updated_at: '',
      },
    ])
    listKeys.mockResolvedValue({ items: keys, total: 3, page: 1, page_size: 20, pages: 1 })
    updateKey.mockRejectedValueOnce({ response: { data: { message: '当前团队余额策略受限' } } })

    const wrapper = mountKeysView()
    await flushPromises()

    // Failed backend toggle on eligible key rolls back row 1 to personal without reloading listKeys
    await wrapper.find('[data-testid="key-wallet-team-btn-1"]').trigger('click')
    await flushPromises()
    expect(showError).toHaveBeenCalledWith('当前团队余额策略受限')
    expect(wrapper.find('[data-testid="key-wallet-personal-btn-1"]').attributes('aria-pressed')).toBe('true')
    expect(listKeys).toHaveBeenCalledTimes(1)

    // Clicking Team on a personal key bound to an unauthorized exclusive group is blocked immediately without API call
    showError.mockClear()
    updateKey.mockClear()
    await wrapper.find('[data-testid="key-wallet-team-btn-5"]').trigger('click')
    await flushPromises()
    expect(updateKey).not.toHaveBeenCalled()
    expect(showError).toHaveBeenCalledTimes(1)
    expect(showError.mock.calls[0][0]).toContain('专属分组尚未授权给该团队')
    expect(wrapper.find('[data-testid="key-wallet-personal-btn-5"]').attributes('aria-pressed')).toBe('true')

    // Legacy ineligible team key shows amber warning indicator instead of normal team badge
    const legacyTeamBtn = wrapper.find('[data-testid="key-wallet-team-btn-4"]')
    expect(legacyTeamBtn.classes()).toContain('bg-amber-500')
    expect(wrapper.find('[data-testid="key-wallet-ineligible-indicator-4"]').exists()).toBe(true)

    // Opening popover on legacy ineligible key warns that all requests bill personal and offers one-click revert
    await legacyTeamBtn.trigger('click')
    await flushPromises()
    const lockReason = document.body.querySelector('[data-testid="key-wallet-fallback-lock-reason"]')
    const fallbackBtn4 = document.body.querySelector('[data-testid="key-wallet-fallback-btn-4"]') as HTMLButtonElement | null
    const revertBtn4 = document.body.querySelector('[data-testid="key-wallet-revert-personal-btn-4"]') as HTMLButtonElement | null
    expect(lockReason?.textContent).toContain('实际均走个人钱包')
    expect(lockReason?.textContent).toContain('专属分组尚未授权给该团队')
    expect(fallbackBtn4?.disabled).toBe(true)
    expect(revertBtn4).not.toBeNull()

    updateKey.mockResolvedValueOnce({
      id: 4,
      wallet_billing_mode: 'personal',
      wallet_scope: 'personal',
      team_id: null,
      team_name: '',
    })
    revertBtn4!.click()
    await flushPromises()
    expect(updateKey).toHaveBeenCalledWith(4, { wallet_billing_mode: 'personal' })
    expect(wrapper.find('[data-testid="key-wallet-personal-btn-4"]').attributes('aria-pressed')).toBe('true')

    wrapper.unmount()
  })

  it('blocks enabling team wallet in create modal when selected group is unauthorized for team', async () => {
    getAvailableGroups.mockResolvedValue([
      { id: 52, name: '测试分组', platform: 'openai', subscription_type: 'standard', is_exclusive: true, rate_multiplier: 1, status: 'active' },
    ])
    listTeams.mockResolvedValue([
      {
        id: 2,
        slug: 'zm',
        name: '众妙文化',
        description: '',
        owner_user_id: 10,
        status: 'active',
        role: 'owner',
        allow_member_create_key: true,
        exclusive_group_ids: [],
        allowed_group_ids: [],
        created_at: '',
        updated_at: '',
      },
    ])
    listKeys.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 20, pages: 0 })

    const wrapper = mountKeysView()
    await flushPromises()

    await wrapper.find('[data-tour="keys-create-btn"]').trigger('click')
    await flushPromises()

    const groupSelect = wrapper.findComponent('[data-tour="key-form-group"]')
    groupSelect.vm.$emit('update:modelValue', 52)
    await flushPromises()

    const warnBanner = wrapper.find('[data-testid="key-form-team-ineligible-reason"]')
    expect(warnBanner.exists()).toBe(true)
    expect(warnBanner.text()).toContain('专属分组尚未授权给该团队')

    const teamSwitch = wrapper.find('[data-testid="key-form-team-wallet-switch"]')
    await teamSwitch.trigger('click')
    expect(teamSwitch.attributes('aria-checked')).toBe('false')
    expect(showError).toHaveBeenCalledTimes(1)
    expect(showError.mock.calls[0][0]).toContain('专属分组尚未授权给该团队')

    wrapper.unmount()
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
