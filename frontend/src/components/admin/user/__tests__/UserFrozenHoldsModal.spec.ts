import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import UserFrozenHoldsModal from '../UserFrozenHoldsModal.vue'
import type { UserFrozenHoldsReport } from '@/api/admin/users'

const apiMocks = vi.hoisted(() => ({
  getFrozenHolds: vi.fn(),
  releaseFrozenHold: vi.fn(),
  retryFrozenHoldArchive: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn(),
  refreshUser: vi.fn(),
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    users: {
      getFrozenHolds: apiMocks.getFrozenHolds,
      releaseFrozenHold: apiMocks.releaseFrozenHold,
      retryFrozenHoldArchive: apiMocks.retryFrozenHoldArchive,
    },
  },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showSuccess: apiMocks.showSuccess,
    showError: apiMocks.showError,
  }),
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({
    user: { id: 1 },
    refreshUser: apiMocks.refreshUser,
  }),
}))

function makeReport(): UserFrozenHoldsReport {
  return {
    user_id: 15,
    balance: 68.64,
    frozen_balance: 2.0,
    wallet_frozen_paid: 0,
    tracked_hold_total: 2.0,
    orphan_frozen_balance: 0,
    items: [
      {
        source: 'cc_video_jobs',
        record_id: '11111111-1111-4111-8111-111111111111',
        public_id: 'ccv_abc123456789',
        native_id: 'vid_native_1',
        model: 'seedance-2.5',
        state: 'review',
        review_reason: 'archive_stalled',
        delivery_phase: 'delivery_failed',
        failure_code: 'download_incomplete',
        archive_attempts: 6,
        upstream_succeeded_at: new Date(Date.now() - 21 * 60 * 60 * 1000).toISOString(),
        allow_retry_archive: true,
        hold_amount: 2.0,
        currency: 'CNY',
        created_at: new Date(Date.now() - 21 * 60 * 60 * 1000).toISOString(),
        releasable: true,
        allow_confirm_captured: false,
      },
    ],
  }
}

describe('UserFrozenHoldsModal', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    apiMocks.getFrozenHolds.mockResolvedValue(makeReport())
    apiMocks.retryFrozenHoldArchive.mockResolvedValue({
      record_id: '11111111-1111-4111-8111-111111111111',
      accepted: true,
    })
    apiMocks.releaseFrozenHold.mockResolvedValue({
      user_id: 15,
      source: 'cc_video_jobs',
      record_id: '11111111-1111-4111-8111-111111111111',
      action: 'release_to_balance',
      amount: 2.0,
      balance: 70.64,
      frozen_balance: 0,
    })
  })

  it('displays CC delivery diagnostics, triggers retry-archive, and sends confirm_unrecoverable on stalled release', async () => {
    const wrapper = mount(UserFrozenHoldsModal, {
      props: {
        show: true,
        user: { id: 15, email: 'user@example.com', balance: 68.64, frozen_balance: 2.0 } as any,
      },
      global: {
        stubs: {
          BaseDialog: {
            template: '<div><slot /><slot name="footer" /></div>',
          },
        },
      },
    })
    await flushPromises()

    expect(wrapper.text()).toContain('归档挂起')
    expect(wrapper.text()).toContain('download_incomplete')
    expect(wrapper.text()).toContain('归档尝试 6 次')
    expect(wrapper.text()).toContain('临近源片过期')

    const retryBtn = wrapper.findAll('button').find(b => b.text().trim() === '重新归档')
    expect(retryBtn).toBeDefined()
    await retryBtn!.trigger('click')
    await flushPromises()
    expect(apiMocks.retryFrozenHoldArchive).toHaveBeenCalledWith(15, {
      source: 'cc_video',
      record_id: '11111111-1111-4111-8111-111111111111',
      reason: '历史异常任务人工核查释放冻结金额',
    })

    const refundBtn = wrapper.findAll('button').find(b => b.text().trim() === '确认丢失并退款')
    expect(refundBtn).toBeDefined()
    await refundBtn!.trigger('click')
    await flushPromises()
    expect(apiMocks.releaseFrozenHold).toHaveBeenCalledWith(15, {
      source: 'cc_video_jobs',
      record_id: '11111111-1111-4111-8111-111111111111',
      action: 'release_to_balance',
      reason: '历史异常任务人工核查释放冻结金额',
      confirm_unrecoverable: true,
    })
  })
})
