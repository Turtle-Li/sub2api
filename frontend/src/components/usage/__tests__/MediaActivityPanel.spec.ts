import { flushPromises, mount } from '@vue/test-utils'
import { ref } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import MediaActivityPanel from '../MediaActivityPanel.vue'

const { listAdmin, statsAdmin, getAdminDetail, listUser, statsUser, fetchUserAudioBlob } = vi.hoisted(() => ({
  listAdmin: vi.fn(),
  statsAdmin: vi.fn(),
  getAdminDetail: vi.fn(),
  listUser: vi.fn(),
  statsUser: vi.fn(),
  fetchUserAudioBlob: vi.fn(),
}))

vi.mock('@/api/mediaActivity', () => ({
  mediaActivityAPI: {
    listAdmin,
    statsAdmin,
    getAdminDetail,
    listUser,
    statsUser,
    fetchUserAudioBlob,
  },
}))

vi.mock('vue-i18n', () => ({
  useI18n: () => ({ locale: ref('zh-CN'), t: (k: string) => k }),
}))

beforeEach(() => {
  vi.clearAllMocks()
  listAdmin.mockResolvedValue({
    items: [
      {
        id: 11,
        created_at: '2026-12-17T10:00:00Z',
        updated_at: '2026-12-17T10:00:02Z',
        user_id: 9,
        username: 'alice',
        team_id: 3,
        source: 1,
        source_label: 'cli',
        operation: 4,
        operation_label: 'bgm',
        device_name: 'MacBook Pro',
        resource_id: 'asset-bgm-1',
        model: 'suno-v5',
        status: 3,
        status_label: 'failed',
        http_status: 402,
        error_code: 'TEAM_BALANCE_INSUFFICIENT',
        error_detail: 'team balance insufficient',
        user_error_hint: '团队可用余额不足',
        refund_state: 2,
        refund_label: 'full',
        duration_ms: 420,
        repeat_count: 2,
      },
    ],
    next_cursor: 'cursor-next',
    has_more: true,
  })
  statsAdmin.mockResolvedValue({
    total_requests: 12,
    succeeded_count: 10,
    failed_count: 2,
    in_progress_count: 0,
    review_count: 0,
    success_rate: 83.3,
    total_charged: 15.5,
    avg_duration_ms: 680,
    by_operation: [],
    top_error_codes: [{ error_code: 'TEAM_BALANCE_INSUFFICIENT', count: 2 }],
  })
  listUser.mockResolvedValue({
    items: [
      {
        id: 21,
        created_at: '2026-12-17T10:05:00Z',
        updated_at: '2026-12-17T10:05:03Z',
        user_id: 9,
        source: 1,
        source_label: 'cli',
        operation: 4,
        operation_label: 'bgm',
        resource_id: 'asset-bgm-2',
        model: 'suno-v5',
        status: 2,
        status_label: 'succeeded',
        http_status: 200,
        charged_amount: 1.2,
        currency: 'CNY',
        refund_state: 0,
        refund_label: 'none',
        duration_ms: 1200,
        repeat_count: 1,
      },
    ],
    has_more: false,
  })
  statsUser.mockResolvedValue({
    total_requests: 1,
    succeeded_count: 1,
    failed_count: 0,
    in_progress_count: 0,
    review_count: 0,
    success_rate: 100,
    total_charged: 1.2,
    avg_duration_ms: 1200,
    by_operation: [],
    top_error_codes: [],
  })
})

describe('MediaActivityPanel', () => {
  it('renders admin list, team badge, error filter chips, inline accordion detail, and keyset load-more', async () => {
    getAdminDetail.mockResolvedValue({
      id: 11,
      created_at: '2026-12-17T10:00:00Z',
      updated_at: '2026-12-17T10:00:02Z',
      user_id: 9,
      username: 'alice',
      team_id: 3,
      source: 1,
      source_label: 'cli',
      operation: 4,
      operation_label: 'bgm',
      device_name: 'MacBook Pro',
      grant_id: 'grant_abcd1234',
      operation_id: 'op_team_bgm_11',
      resource_id: 'asset-bgm-1',
      model: 'suno-v5',
      status: 3,
      status_label: 'failed',
      http_status: 402,
      error_code: 'TEAM_BALANCE_INSUFFICIENT',
      error_detail: 'team balance insufficient',
      user_error_hint: '团队可用余额不足',
      refund_state: 2,
      refund_label: 'full',
      duration_ms: 420,
      repeat_count: 2,
    })

    const wrapper = mount(MediaActivityPanel, {
      props: { mode: 'admin' },
      global: { stubs: { RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } } },
    })
    await flushPromises()

    expect(listAdmin).toHaveBeenCalledTimes(1)
    expect(statsAdmin).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('alice')
    expect(wrapper.text()).toContain('TEAM_BALANCE_INSUFFICIENT')
    expect(wrapper.text()).toContain('团队扣费')
    expect(wrapper.text()).toContain('×2')
    expect(wrapper.text()).toContain('加载更多')

    // Click main row to open inline accordion detail and lazy-fetch admin detail
    const row = wrapper.find('[role="button"]')
    expect(row.exists()).toBe(true)
    await row.trigger('click')
    await flushPromises()

    expect(getAdminDetail).toHaveBeenCalledWith(11, '2026-12-17T10:00:00Z')
    const detail = wrapper.find('[data-testid="media-activity-inline-detail"]')
    expect(detail.exists()).toBe(true)
    expect(detail.text()).toContain('op_team_bgm_11')
    expect(detail.text()).toContain('1234')
  })

  it('renders user view with frameless masthead, minimal user detail (no ops IDs), and on-demand audio preview for saved BGM', async () => {
    listUser.mockResolvedValueOnce({
      items: [
        {
          id: 21,
          created_at: '2026-12-17T10:05:00Z',
          updated_at: '2026-12-17T10:05:03Z',
          user_id: 9,
          team_id: 7,
          source: 1,
          source_label: 'cli',
          operation: 4,
          operation_label: 'bgm',
          device_name: 'MacBook Pro',
          grant_id: 'grant_secret9999',
          operation_id: 'op_internal_hidden_1',
          resource_id: 'asset-bgm-2',
          model: 'suno-v5',
          status: 2,
          status_label: 'succeeded',
          http_status: 200,
          charged_amount: 1.2,
          currency: 'USD',
          refund_state: 0,
          refund_label: 'none',
          duration_ms: 1200,
          repeat_count: 1,
        },
      ],
      has_more: false,
    })

    const wrapper = mount(MediaActivityPanel, {
      props: { mode: 'user' },
      global: { stubs: { RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } } },
    })
    await flushPromises()

    expect(listUser).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('BGM 配乐')
    expect(wrapper.text()).toContain('试听音频')
    expect(wrapper.text()).toContain('累计实扣')
    // Header currency aligns with item currency ($) instead of mismatched ¥
    expect(wrapper.text()).toContain('$1.2000')
    expect(wrapper.text()).not.toContain('¥1.2000')
    expect(wrapper.find('[data-testid="media-activity-op-filter"]').exists()).toBe(true)

    // Expand user row: verify incremental details only (zero repetition, NO internal ops fields)
    const row = wrapper.find('[role="button"]')
    expect(row.text()).not.toContain('MacBook Pro')
    await row.trigger('click')
    await flushPromises()

    const detail = wrapper.find('[data-testid="media-activity-inline-detail"]')
    expect(detail.exists()).toBe(true)
    expect(detail.text()).toContain('任务单号')
    expect(detail.text()).toContain('asset-bgm-2')
    expect(detail.text()).toContain('音频已保存，支持在线试听')
    expect(detail.text()).toContain('执行完成 · 已正常结算')
    expect(detail.text()).toContain('2026')
    expect(detail.text()).toContain('团队钱包')
    expect(detail.text()).toContain('MacBook Pro')
    expect(detail.text()).toContain('无退款')
    expect(detail.text()).not.toContain('实际扣费')
    expect(detail.text()).not.toContain('试听音频')
    expect(detail.text()).not.toContain('团队钱包 #7')
    expect(detail.text()).not.toContain('op_internal_hidden_1')
    expect(detail.text()).not.toContain('9999')
    expect(detail.text()).not.toContain('Operation ID')
    expect(detail.text()).not.toContain('Resource ID')
    expect(detail.text()).not.toContain('HTTP 200')
  })

  it('renders capability icons, wallet badges with fallback, meta config chips and wallet scope filtering', async () => {
    listUser.mockResolvedValueOnce({
      items: [
        {
          id: 31,
          created_at: '2026-12-17T10:15:00Z',
          updated_at: '2026-12-17T10:15:04Z',
          user_id: 9,
          team_id: null,
          wallet_scope: 'personal',
          source: 1,
          source_label: 'cli',
          operation: 1,
          operation_label: 'image',
          resource_id: 'img-job-31',
          model: 'nano-banana-2',
          status: 2,
          status_label: 'succeeded',
          http_status: 200,
          charged_amount: 0.08,
          currency: 'USD',
          refund_state: 0,
          refund_label: 'none',
          duration_ms: 4200,
          repeat_count: 1,
          meta: {
            image_count: 2,
            resolution: '1024x1024',
            aspect_ratio: '16:9',
            has_reference_image: true,
            mode: 'image_to_image',
            personal_fallback: true,
          },
        },
      ],
      has_more: false,
    })

    const wrapper = mount(MediaActivityPanel, {
      props: { mode: 'user' },
      global: { stubs: { RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } } },
    })
    await flushPromises()

    expect(wrapper.find('[data-testid="media-op-icon-image"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="wallet-scope-badge-personal"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="wallet-scope-badge-fallback"]').text()).toContain('回退个人')
    expect(wrapper.find('[data-testid="media-meta-chip-31-spec"]').text()).toContain('1024x1024')
    expect(wrapper.find('[data-testid="media-meta-chip-31-cnt"]').text()).toContain('×2张')

    await wrapper.find('[role="button"]').trigger('click')
    await flushPromises()
    const detail = wrapper.find('[data-testid="media-activity-inline-detail"]')
    expect(detail.text()).toContain('画幅 16:9')
    expect(detail.text()).toContain('图生图')
    expect(detail.text()).toContain('团队预算不足，已自动回退个人余额')

    // Click Team Wallet filter pill and confirm wallet_scope is forwarded to list & stats
    await wrapper.get('[data-testid="media-wallet-scope-team"]').trigger('click')
    await flushPromises()
    expect(listUser).toHaveBeenLastCalledWith(
      expect.objectContaining({ wallet_scope: 'team' }),
      expect.any(AbortSignal)
    )
    expect(statsUser).toHaveBeenLastCalledWith(
      expect.objectContaining({ wallet_scope: 'team' }),
      expect.any(AbortSignal)
    )
  })

  it('exposes dedicated specs column, quick-copy task ref, and minute-second duration in admin view', async () => {
    listAdmin.mockResolvedValueOnce({
      items: [
        {
          id: 88,
          created_at: '2026-12-18T14:47:13Z',
          updated_at: '2026-12-18T15:04:23Z',
          finished_at: '2026-12-18T15:04:23Z',
          user_id: 1,
          username: 'lijiayu',
          source: 1,
          source_label: 'cli',
          operation: 2,
          operation_label: 'video',
          device_name: 'Seedance2.5-AB-Test',
          resource_id: '3c65e5c8-3d05-47b4-ad36-5fec9385c5cb',
          model: 'seedance-2.5',
          status: 2,
          status_label: 'succeeded',
          http_status: 202,
          charged_amount: 8.4,
          currency: 'CNY',
          refund_state: 0,
          refund_label: 'none',
          duration_ms: 1030000,
          repeat_count: 1,
          meta: {
            duration_sec: 21,
            resolution: '720x1280',
            mode: 'image_to_video',
            has_reference_image: true,
          },
        },
      ],
      has_more: false,
    })

    const wrapper = mount(MediaActivityPanel, {
      props: { mode: 'admin' },
      global: { stubs: { RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } } },
    })
    await flushPromises()

    expect(wrapper.find('[data-testid="media-admin-specs-col"]').text()).toContain('21s · 720x1280')
    expect(wrapper.find('[data-testid="media-admin-specs-col"]').text()).toContain('图生视频')
    expect(wrapper.find('[data-testid="media-admin-inline-ref"]').text()).toContain('3c65e5c8')
    expect(wrapper.text()).toContain('seedance-2.5')
    expect(wrapper.text()).toContain('17m 10s')
  })
})
