import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import TeamVoicesTab from '../components/TeamVoicesTab.vue'

const {
  getTeamVoices,
  createVoiceQuotaRequest,
  reviewVoiceQuotaRequest,
  revokeVoiceQuotaRequest,
  deleteTeamVoice,
  retryTeamVoiceUpstreamDelete,
  createVoiceCapacityRequest,
  cancelVoiceCapacityRequest,
  getUserVoiceSummary,
  listUserCustomVoices,
  showSuccess,
  showError,
} = vi.hoisted(() => ({
  getTeamVoices: vi.fn(),
  createVoiceQuotaRequest: vi.fn(),
  reviewVoiceQuotaRequest: vi.fn(),
  revokeVoiceQuotaRequest: vi.fn(),
  deleteTeamVoice: vi.fn(),
  retryTeamVoiceUpstreamDelete: vi.fn(),
  createVoiceCapacityRequest: vi.fn(),
  cancelVoiceCapacityRequest: vi.fn(),
  getUserVoiceSummary: vi.fn(),
  listUserCustomVoices: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn(),
}))

vi.mock('@/api/team', () => ({
  teamAPI: {
    getTeamVoices,
    createVoiceQuotaRequest,
    reviewVoiceQuotaRequest,
    revokeVoiceQuotaRequest,
    deleteTeamVoice,
    retryTeamVoiceUpstreamDelete,
    createVoiceCapacityRequest,
    cancelVoiceCapacityRequest,
    getUserVoiceSummary,
    listUserCustomVoices,
  },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showSuccess,
    showError,
  }),
}))

beforeEach(() => {
  vi.clearAllMocks()
  getTeamVoices.mockResolvedValue({
    summary: {
      team_id: 7,
      membership_level: 3,
      max_voices: 5,
      used_voices: 1,
      reserved_grants: 1,
      available_voices: 3,
      pending_requests: 1,
      pending_upstream_deletes: 1,
      my_available_grants: 0,
      can_manage: true,
    },
    voices: [
      {
        id: 'cv_team_1',
        voice_id: 'cv_team_1',
        team_id: 7,
        provider: 'dashscope',
        platform: 'openai',
        target_model: 'qwen-audio-3.1-tts-plus',
        name: '官方主播女声',
        status: 'ready',
        created_by_user_id: 42,
        created_by_name: 'alice',
        created_at: '2026-12-17T10:00:00Z',
        updated_at: '2026-12-17T10:00:00Z',
      },
      {
        id: 'cv_team_stuck',
        voice_id: 'cv_team_stuck',
        team_id: 7,
        provider: 'dashscope',
        platform: 'openai',
        target_model: 'qwen-audio-3.1-tts-plus',
        name: '待清上游旧声纹',
        status: 'disabled_locally',
        created_by_user_id: 42,
        created_by_name: 'alice',
        created_at: '2026-12-16T10:00:00Z',
        updated_at: '2026-12-16T10:00:00Z',
      },
    ],
    requests: [
      {
        id: 101,
        team_id: 7,
        requester_user_id: 42,
        requester_name: 'alice',
        requester_email: 'alice@example.com',
        requested_count: 1,
        approved_count: 0,
        consumed_count: 0,
        remaining_count: 0,
        status: 'pending',
        purpose: '产品宣传片配音',
        created_at: '2026-12-17T11:00:00Z',
        updated_at: '2026-12-17T11:00:00Z',
      },
    ],
  })
  retryTeamVoiceUpstreamDelete.mockResolvedValue({
    id: 'cv_team_stuck',
    deleted: true,
    upstream_erased: true,
    status: 'deleted',
  })
})

describe('TeamVoicesTab', () => {
  it('renders team voice quota summary, shared voices, pending upstream cleanup retry, and approval actions', async () => {
    const wrapper = mount(TeamVoicesTab, {
      props: {
        team: {
          id: 7,
          slug: 'demo',
          name: 'Demo Team',
          description: '',
          owner_user_id: 10,
          status: 'active',
          role: 'owner',
          created_at: '2026-12-01T00:00:00Z',
          updated_at: '2026-12-01T00:00:00Z',
        },
        writesEnabled: true,
      },
      global: {
        stubs: {
          BaseDialog: {
            props: ['show', 'title'],
            template: '<div v-if="show"><slot /><slot name="footer" /></div>',
          },
        },
      },
    })

    await flushPromises()

    expect(getTeamVoices).toHaveBeenCalledWith(7)
    expect(wrapper.text()).toContain('官方主播女声')
    expect(wrapper.text()).toContain('cv_team_1')
    expect(wrapper.text()).toContain('待上游清理')
    expect(wrapper.text()).toContain('产品宣传片配音')
    expect(wrapper.find('[data-test="approve-voice-req-101"]').exists()).toBe(true)

    // Clicking retry upstream cleanup invokes API to free provider slot
    const retryBtn = wrapper.findAll('button').find((b) => b.text().includes('重试上游清理'))
    expect(retryBtn).toBeDefined()
    await retryBtn!.trigger('click')
    await flushPromises()
    expect(retryTeamVoiceUpstreamDelete).toHaveBeenCalledWith(7, 'cv_team_stuck')
  })

  it('resets submittingRequest after same-team reload so consecutive submissions keep working', async () => {
    createVoiceQuotaRequest.mockResolvedValue({ id: 201 })

    const wrapper = mount(TeamVoicesTab, {
      props: {
        team: {
          id: 7,
          slug: 'demo',
          name: 'Demo Team',
          description: '',
          owner_user_id: 10,
          status: 'active',
          role: 'member',
          created_at: '2026-12-01T00:00:00Z',
          updated_at: '2026-12-01T00:00:00Z',
        },
        writesEnabled: true,
      },
      global: {
        stubs: {
          BaseDialog: {
            props: ['show', 'title'],
            template: '<div v-if="show"><slot /><slot name="footer" /></div>',
          },
        },
      },
    })

    await flushPromises()

    // First submission
    const openBtn = wrapper.findAll('button').find((b) => b.text().includes('申请团队声纹配额'))
    expect(openBtn).toBeDefined()
    await openBtn!.trigger('click')
    await wrapper.find('textarea').setValue('第一次宣传片配音')
    await wrapper.find('#team-voice-request-form').trigger('submit')
    await flushPromises()

    expect(createVoiceQuotaRequest).toHaveBeenCalledTimes(1)
    expect(showSuccess).toHaveBeenCalledTimes(1)

    // Open modal again in the same team; submit button MUST NOT stay stuck disabled
    await openBtn!.trigger('click')
    const submitBtn = wrapper.findAll('button').find((b) => b.text().includes('提交申请'))
    expect(submitBtn).toBeDefined()
    expect(submitBtn!.attributes('disabled')).toBeUndefined()

    await wrapper.find('textarea').setValue('第二次宣传片配音')
    await wrapper.find('#team-voice-request-form').trigger('submit')
    await flushPromises()

    expect(createVoiceQuotaRequest).toHaveBeenCalledTimes(2)
    expect(createVoiceQuotaRequest).toHaveBeenLastCalledWith(7, {
      requested_count: 1,
      purpose: '第二次宣传片配音',
    })
  })

  it('exposes irreversible revoke button for unrevoked consumed grants and hides it once revoked', async () => {
    getTeamVoices.mockResolvedValue({
      summary: {
        team_id: 7,
        membership_level: 3,
        max_voices: 5,
        used_voices: 1,
        reserved_grants: 0,
        available_voices: 4,
        pending_requests: 0,
        pending_upstream_deletes: 0,
        my_available_grants: 0,
        can_manage: true,
      },
      voices: [],
      requests: [
        {
          id: 102,
          team_id: 7,
          requester_user_id: 42,
          requester_name: 'alice',
          requester_email: 'alice@example.com',
          requested_count: 1,
          approved_count: 1,
          consumed_count: 1,
          remaining_count: 0,
          status: 'consumed',
          purpose: '已完成克隆许可',
          can_revoke: true,
          revoked_at: null,
          created_at: '2026-12-17T11:00:00Z',
          updated_at: '2026-12-17T11:05:00Z',
        },
        {
          id: 103,
          team_id: 7,
          requester_user_id: 42,
          requester_name: 'alice',
          requester_email: 'alice@example.com',
          requested_count: 1,
          approved_count: 1,
          consumed_count: 1,
          remaining_count: 0,
          status: 'consumed',
          purpose: '已禁止退款复用许可',
          can_revoke: false,
          revoked_at: '2026-12-17T12:00:00Z',
          created_at: '2026-12-17T10:00:00Z',
          updated_at: '2026-12-17T12:00:00Z',
        },
      ],
    })
    revokeVoiceQuotaRequest.mockResolvedValue({ id: 102, status: 'consumed', revoked_at: '2026-12-17T12:30:00Z' })

    const wrapper = mount(TeamVoicesTab, {
      props: {
        team: {
          id: 7,
          slug: 'demo',
          name: 'Demo Team',
          description: '',
          owner_user_id: 10,
          status: 'active',
          role: 'owner',
          created_at: '2026-12-01T00:00:00Z',
          updated_at: '2026-12-01T00:00:00Z',
        },
        writesEnabled: true,
      },
      global: {
        stubs: {
          BaseDialog: {
            props: ['show', 'title'],
            template: '<div v-if="show"><slot /><slot name="footer" /></div>',
          },
        },
      },
    })

    await flushPromises()

    const revoke102 = wrapper.find('[data-test="revoke-voice-req-102"]')
    expect(revoke102.exists()).toBe(true)
    expect(revoke102.text()).toContain('禁止退款复用')
    expect(wrapper.find('[data-test="revoke-voice-req-103"]').exists()).toBe(false)

    await revoke102.trigger('click')
    await flushPromises()
    expect(revokeVoiceQuotaRequest).toHaveBeenCalledWith(7, 102, '管理员撤销已占用许可（禁止失败退款复用）')
    expect(showSuccess).toHaveBeenCalled()
    expect(wrapper.find('[data-test="revoke-voice-req-102"]').attributes('disabled')).toBeUndefined()
  })

  it('ignores stale write completion after switching to another team', async () => {
    let resolveSubmit!: (v: unknown) => void
    createVoiceQuotaRequest.mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveSubmit = resolve
        })
    )

    const wrapper = mount(TeamVoicesTab, {
      props: {
        team: {
          id: 7,
          slug: 'team-7',
          name: 'Team 7',
          description: '',
          owner_user_id: 10,
          status: 'active',
          role: 'member',
          created_at: '2026-12-01T00:00:00Z',
          updated_at: '2026-12-01T00:00:00Z',
        },
        writesEnabled: true,
      },
      global: {
        stubs: {
          BaseDialog: {
            props: ['show', 'title'],
            template: '<div v-if="show"><slot /><slot name="footer" /></div>',
          },
        },
      },
    })

    await flushPromises()

    const openBtn = wrapper.findAll('button').find((b) => b.text().includes('申请团队声纹配额'))
    await openBtn!.trigger('click')
    await wrapper.find('textarea').setValue('团队7申请')
    await wrapper.find('#team-voice-request-form').trigger('submit')

    // Switch to team 8 while team 7 submission is still in flight
    await wrapper.setProps({
      team: {
        id: 8,
        slug: 'team-8',
        name: 'Team 8',
        description: '',
        owner_user_id: 11,
        status: 'active',
        role: 'member',
        created_at: '2026-12-01T00:00:00Z',
        updated_at: '2026-12-01T00:00:00Z',
      },
    })
    await flushPromises()

    const callsBeforeResolve = getTeamVoices.mock.calls.length
    resolveSubmit({ id: 999 })
    await flushPromises()

    // Stale completion from team 7 must not trigger success toast or reload team 7
    expect(showSuccess).not.toHaveBeenCalled()
    expect(getTeamVoices.mock.calls.length).toBe(callsBeforeResolve)
  })

  it('renders dual-pool summary and lets team manager request platform voice capacity expansion', async () => {
    getUserVoiceSummary.mockResolvedValue({
      enrollment_price: 0.5,
      enrollment_currency: 'CNY',
      default_enroll_scope: 'team',
      personal_quota: { max: 2, used: 1, remaining: 1 },
    })
    listUserCustomVoices.mockResolvedValue([
      {
        id: 'cv_personal_1',
        provider: 'dashscope',
        platform: 'openai',
        target_model: 'qwen-audio-3.1-tts-plus',
        name: '我的个人声纹',
        status: 'ready',
        owner_scope: 'personal',
        created_at: '2026-12-17T08:00:00Z',
        updated_at: '2026-12-17T08:00:00Z',
      },
    ])
    createVoiceCapacityRequest.mockResolvedValue({
      id: 301,
      team_id: 7,
      requester_user_id: 10,
      current_limit: 5,
      requested_limit: 12,
      status: 'pending',
      reason: '业务扩张需要更多品牌主播音色',
      created_at: '2026-12-20T10:00:00Z',
      updated_at: '2026-12-20T10:00:00Z',
    })

    const wrapper = mount(TeamVoicesTab, {
      props: {
        team: {
          id: 7,
          slug: 'demo',
          name: 'Demo Team',
          description: '',
          owner_user_id: 10,
          status: 'active',
          role: 'owner',
          created_at: '2026-12-01T00:00:00Z',
          updated_at: '2026-12-01T00:00:00Z',
        },
        writesEnabled: true,
      },
      global: {
        stubs: {
          BaseDialog: {
            props: ['show', 'title'],
            template: '<div v-if="show"><slot /><slot name="footer" /></div>',
          },
        },
      },
    })

    await flushPromises()

    expect(wrapper.find('[data-test="dual-pool-voice-card"]').text()).toContain('¥0.50/个')
    expect(wrapper.find('[data-test="personal-voices-section"]').text()).toContain('我的个人声纹')

    await wrapper.get('[data-test="open-voice-capacity-request-btn"]').trigger('click')
    await wrapper.get('[data-test="capacity-requested-limit-input"]').setValue('12')
    await wrapper.get('[data-test="capacity-reason-input"]').setValue('业务扩张需要更多品牌主播音色')
    await wrapper.get('#team-voice-capacity-request-form').trigger('submit')
    await flushPromises()

    expect(createVoiceCapacityRequest).toHaveBeenCalledWith(7, {
      requested_limit: 12,
      reason: '业务扩张需要更多品牌主播音色',
    })
    expect(showSuccess).toHaveBeenCalled()
  })
})
