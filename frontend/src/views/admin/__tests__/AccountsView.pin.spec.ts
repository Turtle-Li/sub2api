import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent } from 'vue'

import AccountsView from '../AccountsView.vue'
import AccountActionMenu from '@/components/admin/account/AccountActionMenu.vue'
import AccountBulkActionsBar from '@/components/admin/account/AccountBulkActionsBar.vue'

const {
  listAccounts,
  listWithEtag,
  listRuntime,
  setPinned,
  batchSetPinned,
  getBatchTodayStats,
  getBatchUsage,
  getUpstreamBillingProbeSettings,
  getAllProxies,
  getAllGroups,
  listPools,
  showError,
  showSuccess
} = vi.hoisted(() => ({
  listAccounts: vi.fn(),
  listWithEtag: vi.fn(),
  listRuntime: vi.fn(),
  setPinned: vi.fn(),
  batchSetPinned: vi.fn(),
  getBatchTodayStats: vi.fn(),
  getBatchUsage: vi.fn(),
  getUpstreamBillingProbeSettings: vi.fn(),
  getAllProxies: vi.fn(),
  getAllGroups: vi.fn(),
  listPools: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      list: listAccounts,
      listWithEtag,
      listRuntime,
      setPinned,
      batchSetPinned,
      getById: vi.fn(),
      getBatchTodayStats,
      getBatchUsage,
      getUpstreamBillingProbeSettings,
      delete: vi.fn(),
      batchClearError: vi.fn(),
      batchRefresh: vi.fn(),
      setSchedulable: vi.fn(),
      bulkUpdate: vi.fn()
    },
    accountPools: {
      list: listPools
    },
    proxies: { getAllWithCount: getAllProxies },
    groups: { getAll: getAllGroups }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError, showWarning: vi.fn(), showSuccess, showInfo: vi.fn() })
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({ token: 'test-token', isSimpleMode: false })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return { ...actual, useI18n: () => ({ t: (key: string) => key }) }
})

const DataTableStub = defineComponent({
  props: {
    data: { type: Array, default: () => [] },
    columns: { type: Array, default: () => [] },
    loading: Boolean
  },
  template: `
    <div>
      <template v-if="!loading">
        <div v-for="row in data" :key="row.id" :data-account-id="row.id" :data-account-name="row.name">
          <slot name="cell-select" :row="row" />
          <slot name="cell-name" :row="row" :value="row.name" />
          <slot name="cell-actions" :row="row" />
        </div>
      </template>
    </div>
  `
})

const unpinnedRow = {
  id: 101,
  name: 'z-openai-real',
  platform: 'openai',
  type: 'oauth',
  status: 'active',
  schedulable: true,
  pinned: false,
  pinned_at: null,
  concurrency: 3,
  priority: 50,
  group_ids: [],
  extra: {},
  credentials: {}
}

const pinnedRow = {
  id: 102,
  name: 'openai-official-pro',
  platform: 'openai',
  type: 'oauth',
  status: 'active',
  schedulable: true,
  pinned: true,
  pinned_at: '2026-12-19T09:00:00.000000000Z',
  concurrency: 5,
  priority: 10,
  group_ids: [],
  extra: {},
  credentials: {}
}

function mountView(options: { realActionMenu?: boolean } = {}) {
  return mount(AccountsView, {
    attachTo: document.body,
    global: {
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        TablePageLayout: { template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>' },
        DataTable: DataTableStub,
        AccountTableActions: { template: '<div><slot name="after" /></div>' },
        AccountTableFilters: true,
        AccountBulkActionsBar,
        AccountPoolStrip: true,
        Pagination: true,
        ConfirmDialog: true,
        AccountActionMenu: options.realActionMenu ? AccountActionMenu : true,
        ImportDataModal: true,
        ReAuthAccountModal: true,
        AccountTestModal: true,
        AccountStatsModal: true,
        ScheduledTestsPanel: true,
        SyncFromCrsModal: true,
        TempUnschedStatusModal: true,
        ErrorPassthroughRulesModal: true,
        TLSFingerprintProfilesModal: true,
        CreateAccountModal: true,
        EditAccountModal: true,
        BulkEditAccountModal: true,
        PlatformTypeBadge: true,
        AccountCapacityCell: true,
        AccountStatusIndicator: true,
        AccountTodayStatsCell: true,
        AccountGroupsCell: true,
        AccountUsageCell: true,
        UpstreamBillingRateCell: true,
        TotpStepUpDialog: true,
        HelpTooltip: true,
        Icon: true,
        Teleport: options.realActionMenu ? { template: '<div><slot /></div>' } : true
      }
    }
  })
}

describe('AccountsView account pinning', () => {
  beforeEach(() => {
    localStorage.clear()
    listAccounts.mockReset().mockResolvedValue({
      items: [pinnedRow, unpinnedRow],
      total: 2,
      page: 1,
      page_size: 20,
      pages: 1
    })
    listWithEtag.mockReset().mockResolvedValue({ notModified: true, etag: null, data: null })
    listRuntime.mockReset().mockResolvedValue({ items: [], unavailable: [] })
    setPinned.mockReset().mockResolvedValue({ ...unpinnedRow, pinned: true, pinned_at: '2026-12-19T09:10:00.000000000Z' })
    batchSetPinned.mockReset().mockResolvedValue({
      success: 2,
      failed: 0,
      success_ids: [102, 101],
      failed_ids: []
    })
    getBatchTodayStats.mockReset().mockResolvedValue({ stats: {} })
    getBatchUsage.mockReset().mockResolvedValue({ items: {} })
    getUpstreamBillingProbeSettings.mockReset().mockResolvedValue({ enabled: false })
    getAllProxies.mockReset().mockResolvedValue([])
    getAllGroups.mockReset().mockResolvedValue([])
    listPools.mockReset().mockResolvedValue([])
    showError.mockReset()
    showSuccess.mockReset()
  })

  afterEach(() => {
    document.body.innerHTML = ''
  })

  it('toggles pin and unpin from the name cell button and reloads the list', async () => {
    const wrapper = mountView()
    await flushPromises()

    const pinnedBtn = wrapper.find('[data-account-id="102"] [data-testid="account-pin-toggle"]')
    const unpinnedBtn = wrapper.find('[data-account-id="101"] [data-testid="account-pin-toggle"]')
    expect(pinnedBtn.exists()).toBe(true)
    expect(unpinnedBtn.exists()).toBe(true)
    expect(pinnedBtn.attributes('aria-pressed')).toBe('true')
    expect(unpinnedBtn.attributes('aria-pressed')).toBe('false')

    const initialListCalls = listAccounts.mock.calls.length
    await unpinnedBtn.trigger('click')
    await flushPromises()

    expect(setPinned).toHaveBeenCalledWith(101, true)
    expect(showSuccess).toHaveBeenCalledWith('admin.accounts.pinnedSuccess')
    expect(listAccounts.mock.calls.length).toBe(initialListCalls + 1)

    await pinnedBtn.trigger('click')
    await flushPromises()
    expect(setPinned).toHaveBeenCalledWith(102, false)
    expect(showSuccess).toHaveBeenCalledWith('admin.accounts.unpinnedSuccess')

    wrapper.unmount()
  })

  it('keeps the pin button visible in compact view and handles pin errors gracefully', async () => {
    localStorage.setItem('account-compact-view', '1')
    setPinned.mockRejectedValueOnce(new Error('network error'))

    const wrapper = mountView()
    await flushPromises()

    const btn = wrapper.find('[data-account-id="101"] [data-testid="account-pin-toggle"]')
    expect(btn.exists()).toBe(true)

    await btn.trigger('click')
    await flushPromises()

    expect(showError).toHaveBeenCalled()
    expect(btn.attributes('disabled')).toBeUndefined()
    wrapper.unmount()
  })

  it('supports toggling pin from AccountActionMenu', async () => {
    const wrapper = mountView({ realActionMenu: true })
    await flushPromises()

    const actionButtons = wrapper.findAll('[data-account-id="101"] button')
    const moreBtn = actionButtons[actionButtons.length - 1]
    await moreBtn.trigger('click')
    await flushPromises()

    const menuPinBtn = wrapper.find('[data-testid="account-action-toggle-pin"]')
    expect(menuPinBtn.exists()).toBe(true)
    await menuPinBtn.trigger('click')
    await flushPromises()

    expect(setPinned).toHaveBeenCalledWith(101, true)
    wrapper.unmount()
  })

  it('supports batch pin and unpin from AccountBulkActionsBar and preserves failed ids on partial failure', async () => {
    const wrapper = mountView()
    await flushPromises()

    const checkboxes = wrapper.findAll('input[type="checkbox"]')
    expect(checkboxes.length).toBe(2)
    await checkboxes[0].trigger('change')
    await checkboxes[1].trigger('change')
    await flushPromises()

    const bulkPinBtn = wrapper.find('[data-testid="bulk-pin"]')
    const bulkUnpinBtn = wrapper.find('[data-testid="bulk-unpin"]')
    expect(bulkPinBtn.exists()).toBe(true)
    expect(bulkUnpinBtn.exists()).toBe(true)

    await bulkPinBtn.trigger('click')
    await flushPromises()

    expect(batchSetPinned).toHaveBeenCalledWith([102, 101], true)
    expect(showSuccess).toHaveBeenCalledWith('admin.accounts.bulkActions.pinSuccess')
    expect(wrapper.find('[data-testid="bulk-pin"]').exists()).toBe(false)

    // Re-select and test partial failure on unpin
    batchSetPinned.mockResolvedValueOnce({
      success: 1,
      failed: 1,
      success_ids: [102],
      failed_ids: [101],
      errors: [{ account_id: 101, error: 'account not found' }]
    })
    await checkboxes[0].trigger('change')
    await checkboxes[1].trigger('change')
    await flushPromises()

    await wrapper.find('[data-testid="bulk-unpin"]').trigger('click')
    await flushPromises()

    expect(batchSetPinned).toHaveBeenCalledWith([102, 101], false)
    expect(showError).toHaveBeenCalledWith('admin.accounts.bulkActions.pinPartial')
    // Failed id 101 remains selected
    expect(wrapper.find('[data-testid="bulk-unpin"]').exists()).toBe(true)

    wrapper.unmount()
  })
})
