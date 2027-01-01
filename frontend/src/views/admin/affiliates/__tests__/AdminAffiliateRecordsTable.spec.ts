import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import AdminAffiliateRecordsTable from '../AdminAffiliateRecordsTable.vue'

const { listInviteRecords, listRebateRecords, listTransferRecords, getUserOverview } = vi.hoisted(() => ({
  listInviteRecords: vi.fn(),
  listRebateRecords: vi.fn(),
  listTransferRecords: vi.fn(),
  getUserOverview: vi.fn(),
}))

vi.mock('@/api/admin/affiliates', () => {
  const affiliatesAPI = { listInviteRecords, listRebateRecords, listTransferRecords, getUserOverview }
  return { affiliatesAPI, default: affiliatesAPI }
})

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn() }),
}))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key,
    }),
  }
})

const TablePageLayoutStub = {
  template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>',
}

const DataTableStub = {
  props: ['columns', 'data'],
  template: `
    <table>
      <tr v-for="(row, index) in data" :key="index" :data-test="'row-' + index">
        <td v-for="column in columns" :key="column.key" :data-test="'cell-' + column.key">
          <slot :name="'cell-' + column.key" :row="row" />
        </td>
      </tr>
    </table>
  `,
}

function mountTable(type: 'invites' | 'rebates' | 'transfers') {
  return mount(AdminAffiliateRecordsTable, {
    props: { type },
    global: {
      stubs: {
        AppLayout: { template: '<main><slot /></main>' },
        TablePageLayout: TablePageLayoutStub,
        DataTable: DataTableStub,
        Pagination: true,
        Icon: true,
        OrderStatusBadge: true,
        BaseDialog: true,
      },
    },
  })
}

function page<T>(items: T[]) {
  return { items, total: items.length, page: 1, page_size: 20, pages: 1 }
}

describe('AdminAffiliateRecordsTable', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
  })

  it('renders non-order rebate accruals with source, settlement status, and empty order fields', async () => {
    listRebateRecords.mockResolvedValue(page([
      {
        ledger_id: 9,
        source_type: 'team_recharge',
        source_team_id: 4,
        source_team_name: 'Core Team',
        settlement_status: 'frozen',
        cancelled_amount: 0,
        frozen_until: '2027-01-09T08:00:00Z',
        settled_at: null,
        order_id: null,
        out_trade_no: '',
        inviter_id: 1,
        inviter_email: 'inviter@example.com',
        inviter_username: 'inviter',
        invitee_id: 2,
        invitee_email: 'invitee@example.com',
        invitee_username: 'invitee',
        order_amount: null,
        pay_amount: null,
        rebate_amount: 2,
        payment_type: '',
        order_status: '',
        created_at: '2026-09-17T08:00:00Z',
      },
    ]))

    const wrapper = mountTable('rebates')
    await flushPromises()

    const row = wrapper.get('[data-test="row-0"]')
    expect(row.get('[data-test="cell-source"]').text()).toContain('affiliate.sourceTypes.team_recharge')
    expect(row.get('[data-test="cell-source"]').text()).toContain('Core Team')
    expect(row.get('[data-test="cell-settlement_status"]').text()).toContain('affiliate.settlementStatus.frozen')
    expect(row.get('[data-test="cell-order"]').text()).toBe('-')
    expect(row.get('[data-test="cell-order_amount"]').text()).toBe('-')
    expect(row.get('[data-test="cell-pay_amount"]').text()).toBe('-')
    expect(row.get('[data-test="cell-payment_type"]').text()).toBe('-')
    expect(row.get('[data-test="cell-order_status"]').text()).toBe('-')
    expect(row.get('[data-test="cell-rebate_amount"]').text()).toBe('$2.00')
    expect(wrapper.find('[data-test="affiliate-withdraw-open"]').exists()).toBe(false)

    await wrapper.get('[data-test="affiliate-filter-source-type"]').setValue('team_recharge')
    await wrapper.get('[data-test="affiliate-filter-settlement-status"]').setValue('frozen')
    await flushPromises()
    expect(listRebateRecords).toHaveBeenLastCalledWith(expect.objectContaining({
      source_type: 'team_recharge',
      settlement_status: 'frozen',
      page: 1,
    }))
  })

  it('lists auto credits, clawbacks, and historical entries without offline withdraw button', async () => {
    listTransferRecords.mockResolvedValue(page([
      {
        ledger_id: 12,
        action: 'auto_credit',
        user_id: 42,
        user_email: 'inviter@example.com',
        username: 'inviter',
        amount: 15,
        balance_after: 35,
        available_quota_after: 0,
        frozen_quota_after: 0,
        history_quota_after: 45,
        snapshot_available: true,
        created_at: '2027-01-02T08:00:00Z',
      },
      {
        ledger_id: 11,
        action: 'clawback',
        user_id: 42,
        user_email: 'inviter@example.com',
        username: 'inviter',
        amount: 5,
        balance_after: null,
        available_quota_after: null,
        frozen_quota_after: null,
        history_quota_after: null,
        snapshot_available: false,
        created_at: '2027-01-01T08:00:00Z',
      },
      {
        ledger_id: 10,
        action: 'withdraw',
        user_id: 42,
        user_email: 'inviter@example.com',
        username: 'inviter',
        amount: 12.5,
        balance_after: 5.5,
        available_quota_after: 7.5,
        frozen_quota_after: 0,
        history_quota_after: 30,
        snapshot_available: true,
        created_at: '2026-09-17T08:00:00Z',
      },
    ]))

    const wrapper = mountTable('transfers')
    await flushPromises()

    expect(wrapper.find('[data-test="affiliate-withdraw-open"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="row-0"] [data-test="cell-action"]').text()).toBe('admin.affiliates.outflowTypes.auto_credit')
    expect(wrapper.get('[data-test="row-1"] [data-test="cell-action"]').text()).toBe('admin.affiliates.outflowTypes.clawback')
    expect(wrapper.get('[data-test="row-2"] [data-test="cell-action"]').text()).toBe('admin.affiliates.outflowTypes.withdraw')

    await wrapper.get('[data-test="affiliate-filter-action"]').setValue('auto_credit')
    await flushPromises()
    expect(listTransferRecords).toHaveBeenLastCalledWith(expect.objectContaining({
      action: 'auto_credit',
      page: 1,
    }))
  })
})
