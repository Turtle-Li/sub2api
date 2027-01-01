import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import AffiliateView from '../AffiliateView.vue'

const { copyToClipboard, getAffiliateDetail } = vi.hoisted(() => ({
  copyToClipboard: vi.fn(),
  getAffiliateDetail: vi.fn(),
}))

vi.mock('@/api/user', () => ({
  default: {
    getAffiliateDetail,
  },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
  }),
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({
    refreshUser: vi.fn(),
  }),
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copyToClipboard }),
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

describe('AffiliateView', () => {
  const affiliateCode = 'affiliate-code-that-is-long-enough-to-overflow-a-mobile-viewport'

  beforeEach(() => {
    vi.clearAllMocks()
    copyToClipboard.mockResolvedValue(true)
    getAffiliateDetail.mockResolvedValue({
      user_id: 1,
      aff_code: affiliateCode,
      inviter_id: null,
      aff_count: 1,
      aff_quota: 0,
      aff_frozen_quota: 15,
      aff_history_quota: 35,
      rebate_freeze_hours: 168,
      auto_credited_quota: 20,
      effective_rebate_rate_percent: 10,
      invitees: [
        {
          user_id: 2,
          email: 'u***@e***.com',
          username: 'alice',
          created_at: '2026-12-20T08:00:00Z',
          total_rebate: 35,
        },
      ],
      records: [
        {
          id: 101,
          source_type: 'team_recharge',
          source_team_id: 7,
          source_team_name: 'Acme Studio',
          invitee_email: 'u***@e***.com',
          invitee_username: 'alice',
          amount: 15,
          cancelled_amount: 0,
          effective_amount: 15,
          settlement_status: 'frozen',
          frozen_until: '2027-01-09T08:00:00Z',
          settled_at: null,
          created_at: '2027-01-02T08:00:00Z',
        },
      ],
    })
  })

  it('stacks long values and copy controls on mobile while retaining desktop rows', async () => {
    const wrapper = mount(AffiliateView, {
      global: {
        stubs: {
          AppLayout: { template: '<main><slot /></main>' },
          Icon: true,
        },
      },
    })

    await flushPromises()

    const values = wrapper.findAll('code')
    expect(values).toHaveLength(2)
    for (const value of values) {
      expect(value.classes()).toEqual(expect.arrayContaining([
        'min-w-0',
        'break-all',
        'sm:flex-1',
        'sm:truncate',
      ]))
      expect(Array.from(value.element.parentElement?.classList ?? [])).toEqual(expect.arrayContaining([
        'flex-col',
        'items-stretch',
        'sm:flex-row',
        'sm:items-center',
      ]))
    }

    const copyButtons = wrapper.findAll('button').filter((button) =>
      ['affiliate.copyCode', 'affiliate.copyLink'].includes(button.text()),
    )
    expect(copyButtons).toHaveLength(2)
    for (const button of copyButtons) {
      expect(button.classes()).toEqual(expect.arrayContaining([
        'w-full',
        'sm:w-auto',
        'sm:shrink-0',
      ]))
    }

    await copyButtons[0].trigger('click')
    await copyButtons[1].trigger('click')
    await flushPromises()

    expect(copyToClipboard).toHaveBeenNthCalledWith(1, affiliateCode, 'affiliate.codeCopied')
    expect(copyToClipboard).toHaveBeenNthCalledWith(
      2,
      `${window.location.origin}/register?aff=${encodeURIComponent(affiliateCode)}`,
      'affiliate.linkCopied',
    )
  })

  it('removes manual transfer controls and displays auto-credit rebate records with team source', async () => {
    const wrapper = mount(AffiliateView, {
      global: {
        stubs: {
          AppLayout: { template: '<main><slot /></main>' },
          Icon: true,
        },
      },
    })

    await flushPromises()

    expect(wrapper.text()).not.toContain('affiliate.transfer.button')
    expect(wrapper.find('[data-test="affiliate-records-table"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('Acme Studio')
    expect(wrapper.text()).toContain('affiliate.sourceTypes.team_recharge')
    expect(wrapper.text()).toContain('affiliate.settlementStatus.frozen')

    await wrapper.get('[data-test="affiliate-tab-invitees"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('alice')
  })
})
