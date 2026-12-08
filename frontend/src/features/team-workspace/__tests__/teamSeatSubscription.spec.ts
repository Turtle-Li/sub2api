import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zhTeam from '@/i18n/locales/zh/fork/team'
import {
  computeQuotaProgress,
  extractTeamErrorMessage,
  formatDecimalCredit,
  formatRemainingCountdown,
  isEnterpriseTeamRedeemCode,
  roundRateMultiplier,
} from '../utils'
import TeamRedeemCodeDialog from '../components/TeamRedeemCodeDialog.vue'
import TeamSubscriptionSection from '../components/TeamSubscriptionSection.vue'
import AdminTeamRedeemCodesPanel from '@/components/admin/team/AdminTeamRedeemCodesPanel.vue'
import AdminTeamSubscriptionDialog from '@/components/admin/team/AdminTeamSubscriptionDialog.vue'

const { apiClientMock, appStoreMock, authStoreMock, stepUpRunMock } = vi.hoisted(() => ({
  apiClientMock: {
    get: vi.fn(),
    post: vi.fn(),
    patch: vi.fn(),
    put: vi.fn(),
    delete: vi.fn(),
  },
  appStoreMock: {
    publicSettingsLoaded: true,
    cachedPublicSettings: {
      team_workspace_enabled: true,
      team_seat_subscription_enabled: true,
    },
    showError: vi.fn(),
    showSuccess: vi.fn(),
  },
  authStoreMock: {
    user: { id: 10, role: 'user' },
  },
  stepUpRunMock: vi.fn((fn: () => Promise<unknown>) => fn()),
}))

vi.mock('@/api/client', () => ({
  apiClient: apiClientMock,
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => appStoreMock,
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => authStoreMock,
}))

vi.mock('@/composables/useStepUp', () => ({
  useStepUp: () => ({
    run: stepUpRunMock,
  }),
}))

import { adminTeamAPI, teamAPI } from '@/api/team'

function makeI18n() {
  return createI18n({
    legacy: false,
    locale: 'zh',
    messages: { zh: { team: zhTeam, common: { loading: '加载中' } } },
  })
}

const dialogStubs = {
  BaseDialog: {
    props: ['show', 'title'],
    template: '<div v-if="show" data-test="dialog-stub"><slot /><slot name="footer" /></div>',
  },
  TotpStepUpDialog: { template: '<div />' },
}

describe('team seat subscription utils', () => {
  it('detects TM- enterprise codes and formats decimal credits and progress safely', () => {
    expect(isEnterpriseTeamRedeemCode(' tm-abc-123 ')).toBe(true)
    expect(isEnterpriseTeamRedeemCode('TM-1234')).toBe(true)
    expect(isEnterpriseTeamRedeemCode('PERSONAL-1234')).toBe(false)
    expect(formatDecimalCredit('200.50000000', 'USD')).toBe('$200.50')
    expect(formatDecimalCredit('12.34000000', 'CNY')).toBe('¥12.34')
    expect(computeQuotaProgress('80', '10', '100')).toMatchObject({
      usedPct: 80,
      reservedPct: 10,
      totalPct: 90,
      tone: 'warning',
    })
    expect(extractTeamErrorMessage({ reason: 'TEAM_REDEEM_CODE_USE_WORKSPACE' })).toContain('团队工作区')
    expect(extractTeamErrorMessage({ reason: 'TEAM_SUBSCRIPTION_CYCLE_CHANGED' })).toContain('重新校验')
    expect(extractTeamErrorMessage({ reason: 'TEAM_SEAT_ALREADY_ASSIGNED' })).toContain('1 个席位')
  })
})

describe('teamAPI & adminTeamAPI v2.0 subscription contract', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('calls user subscription and redeem endpoints with frozen v2.0 contract', async () => {
    apiClientMock.post.mockResolvedValueOnce({ data: { code_action: 'seat_subscription', can_redeem: true } })
    await teamAPI.previewRedeemCode(' TM-CODE-1 ', 7)
    expect(apiClientMock.post).toHaveBeenCalledWith(
      '/teams/redeem/preview',
      { code: 'TM-CODE-1', team_id: 7 },
      { skipAuthReplay: true }
    )

    apiClientMock.post.mockResolvedValueOnce({ data: { team: { id: 8 }, subscription: {}, receipt: {} } })
    await teamAPI.redeemCreateTeam({
      code: 'TM-CODE-1',
      slug: 'acme',
      name: 'Acme AI',
      description: 'Enterprise team',
      billing_timezone: 'Asia/Shanghai',
    })
    expect(apiClientMock.post).toHaveBeenLastCalledWith(
      '/teams/redeem/create-team',
      {
        code: 'TM-CODE-1',
        slug: 'acme',
        name: 'Acme AI',
        description: 'Enterprise team',
        billing_timezone: 'Asia/Shanghai',
      },
      { skipAuthReplay: true }
    )

    apiClientMock.get.mockResolvedValueOnce({ data: { team_id: 7, billing_mode: 'seat_subscription' } })
    await teamAPI.getSubscription(7)
    expect(apiClientMock.get).toHaveBeenCalledWith('/teams/7/subscription')

    apiClientMock.patch.mockResolvedValueOnce({
      data: { billing_mode: 'seat_subscription', overage_policy: 'overage_pool', policy_version: 2 },
    })
    await teamAPI.updateSubscriptionPolicy(7, { overage_policy: 'overage_pool', expected_policy_version: 1 })
    expect(apiClientMock.patch).toHaveBeenCalledWith(
      '/teams/7/subscription/policy',
      { overage_policy: 'overage_pool', expected_policy_version: 1 },
      { skipAuthReplay: true }
    )

    apiClientMock.post.mockResolvedValueOnce({ data: { seat: { id: 99 } } })
    const seat = await teamAPI.assignSeat(7, 99, { user_id: 42, expected_assignment_version: 3 })
    expect(seat.id).toBe(99)
    expect(apiClientMock.post).toHaveBeenLastCalledWith(
      '/teams/7/subscription/seats/99/assign',
      { user_id: 42, expected_assignment_version: 3 },
      { skipAuthReplay: true }
    )

    apiClientMock.get.mockResolvedValueOnce({ data: { items: [], next_after: null } })
    const ledger = await teamAPI.listSubscriptionLedger(7, { after: 10, limit: 25 })
    expect(ledger).toEqual({ items: [], next_after: null })
    expect(apiClientMock.get).toHaveBeenLastCalledWith('/teams/7/subscription/ledger', {
      params: { after: 10, limit: 25 },
    })
  })

  it('calls admin redeem code and direct grant/revoke endpoints with v2.0 contract', async () => {
    apiClientMock.get.mockResolvedValueOnce({
      data: { items: [], total: 0, page: 1, page_size: 20, pages: 0 },
    })
    await adminTeamAPI.listRedeemCodes({ status: 'unused', code_action: 'seat_subscription', page: 1, page_size: 20 })
    expect(apiClientMock.get).toHaveBeenCalledWith('/admin/team-redeem-codes', {
      params: { status: 'unused', code_action: 'seat_subscription', page: 1, page_size: 20 },
    })

    apiClientMock.post.mockResolvedValueOnce({ data: { items: [{ id: 1, code: 'TM-SECRET' }] } })
    const created = await adminTeamAPI.createRedeemCodes({
      count: 1,
      code_action: 'topup_pool',
      pool_quota: '500',
      idempotency_key: 'idem-1',
    })
    expect(created[0].code).toBe('TM-SECRET')
    expect(apiClientMock.post).toHaveBeenCalledWith(
      '/admin/team-redeem-codes',
      { count: 1, code_action: 'topup_pool', pool_quota: '500', idempotency_key: 'idem-1' },
      { skipAuthReplay: true }
    )

    apiClientMock.post.mockResolvedValueOnce({ data: { subscription: {}, receipt: {} } })
    await adminTeamAPI.grantTeamSubscription(7, {
      action: 'add_seats',
      seat_count: 3,
      per_seat_quota: '200',
      expected_cycle_id: 11,
      reason: 'contract #1',
      idempotency_key: 'grant-1',
    })
    expect(apiClientMock.post).toHaveBeenLastCalledWith(
      '/admin/teams/7/subscription/grant',
      {
        action: 'add_seats',
        seat_count: 3,
        per_seat_quota: '200',
        expected_cycle_id: 11,
        reason: 'contract #1',
        idempotency_key: 'grant-1',
      },
      { skipAuthReplay: true }
    )

    apiClientMock.post.mockResolvedValueOnce({ data: { cycle: { id: 11 }, subscription: {} } })
    await adminTeamAPI.revokeTeamSubscriptionCycle(7, 11, { reason: 'cancelled', idempotency_key: 'rev-1' })
    expect(apiClientMock.post).toHaveBeenLastCalledWith(
      '/admin/teams/7/subscription/cycles/11/revoke',
      { reason: 'cancelled', idempotency_key: 'rev-1' },
      { skipAuthReplay: true }
    )
  })
})

describe('TeamRedeemCodeDialog component', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('requires all 5 fields before creating a team from an enterprise subscription code', async () => {
    apiClientMock.post
      .mockResolvedValueOnce({
        data: {
          code_action: 'seat_subscription',
          seat_count: 5,
          per_seat_quota: '200.00000000',
          cycle_days: 30,
          cycle_count: 1,
          pool_quota: '0.00000000',
          currency: 'USD',
          expires_at: null,
          allow_create_team: true,
          can_redeem: true,
          reason: null,
          expected_cycle_id: null,
        },
      })
      .mockResolvedValueOnce({
        data: {
          team: { id: 22, name: 'Nova AI', slug: 'nova-ai' },
          subscription: { team_id: 22, billing_mode: 'seat_subscription' },
          receipt: { code_action: 'seat_subscription', affected_cycle_ids: [1] },
        },
      })

    const wrapper = mount(TeamRedeemCodeDialog, {
      props: { show: true, mode: 'create-team' },
      global: { plugins: [makeI18n()], stubs: dialogStubs },
    })

    await wrapper.get('[data-test="team-redeem-code-input"]').setValue('TM-ENTERPRISE-0001')
    await wrapper.get('[data-test="team-redeem-preview-btn"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-test="team-redeem-preview-card"]').exists()).toBe(true)
    expect(wrapper.get('[data-test="team-redeem-submit-btn"]').attributes('disabled')).toBeDefined()

    await wrapper.get('[data-test="redeem-create-name"]').setValue('Nova AI')
    await wrapper.get('[data-test="redeem-create-slug"]').setValue('nova-ai')
    await wrapper.get('[data-test="redeem-create-desc"]').setValue('Engineering workspace')
    await wrapper.get('[data-test="redeem-create-timezone"]').setValue('Asia/Shanghai')

    expect(wrapper.get('[data-test="team-redeem-submit-btn"]').attributes('disabled')).toBeUndefined()
    await wrapper.get('form#team-redeem-create-form').trigger('submit')
    await flushPromises()

    expect(apiClientMock.post).toHaveBeenLastCalledWith(
      '/teams/redeem/create-team',
      {
        code: 'TM-ENTERPRISE-0001',
        name: 'Nova AI',
        slug: 'nova-ai',
        description: 'Engineering workspace',
        billing_timezone: 'Asia/Shanghai',
      },
      { skipAuthReplay: true }
    )
    expect(wrapper.emitted('created')).toHaveLength(1)
  })

  it('allows creating a team via redeem code without providing a slug', async () => {
    apiClientMock.post
      .mockResolvedValueOnce({
        data: {
          code_action: 'seat_subscription',
          seat_count: 5,
          per_seat_quota: '100.00000000',
          cycle_days: 30,
          cycle_count: 1,
          pool_quota: '0.00000000',
          currency: 'USD',
          expires_at: null,
          allow_create_team: true,
          can_redeem: true,
          reason: null,
          expected_cycle_id: null,
        },
      })
      .mockResolvedValueOnce({
        data: {
          team: { id: 23, name: 'Quiet AI', slug: '' },
          subscription: { team_id: 23, billing_mode: 'seat_subscription' },
          receipt: { code_action: 'seat_subscription', affected_cycle_ids: [2] },
        },
      })

    const wrapper = mount(TeamRedeemCodeDialog, {
      props: { show: true, mode: 'create-team' },
      global: { plugins: [makeI18n()], stubs: dialogStubs },
    })

    await wrapper.get('[data-test="team-redeem-code-input"]').setValue('TM-ENTERPRISE-0002')
    await wrapper.get('[data-test="team-redeem-preview-btn"]').trigger('click')
    await flushPromises()

    expect(wrapper.get('[data-test="redeem-create-slug"]').attributes('required')).toBeUndefined()

    await wrapper.get('[data-test="redeem-create-name"]').setValue('Quiet AI')
    await wrapper.get('[data-test="redeem-create-desc"]').setValue('Research team')
    await wrapper.get('[data-test="redeem-create-timezone"]').setValue('Asia/Shanghai')

    expect(wrapper.get('[data-test="team-redeem-submit-btn"]').attributes('disabled')).toBeUndefined()
    await wrapper.get('form#team-redeem-create-form').trigger('submit')
    await flushPromises()

    expect(apiClientMock.post).toHaveBeenLastCalledWith(
      '/teams/redeem/create-team',
      {
        code: 'TM-ENTERPRISE-0002',
        name: 'Quiet AI',
        description: 'Research team',
        billing_timezone: 'Asia/Shanghai',
      },
      { skipAuthReplay: true }
    )
    expect(wrapper.emitted('created')).toHaveLength(1)
  })

  it('passes expected_cycle_id when redeeming add_seats code for an existing team', async () => {
    apiClientMock.post
      .mockResolvedValueOnce({
        data: {
          code_action: 'add_seats',
          seat_count: 2,
          per_seat_quota: '200.00000000',
          cycle_days: null,
          cycle_count: null,
          pool_quota: null,
          currency: 'USD',
          expires_at: null,
          allow_create_team: false,
          can_redeem: true,
          reason: null,
          expected_cycle_id: 77,
        },
      })
      .mockResolvedValueOnce({
        data: {
          subscription: { team_id: 7, billing_mode: 'seat_subscription' },
          receipt: { code_action: 'add_seats', affected_cycle_ids: [77] },
        },
      })

    const wrapper = mount(TeamRedeemCodeDialog, {
      props: { show: true, mode: 'team', teamId: 7 },
      global: { plugins: [makeI18n()], stubs: dialogStubs },
    })

    await wrapper.get('[data-test="team-redeem-code-input"]').setValue('TM-ADD-SEATS')
    await wrapper.get('[data-test="team-redeem-preview-btn"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-test="team-redeem-submit-btn"]').trigger('click')
    await flushPromises()

    expect(apiClientMock.post).toHaveBeenLastCalledWith(
      '/teams/7/subscription/redeem',
      { code: 'TM-ADD-SEATS', expected_cycle_id: 77 },
      { skipAuthReplay: true }
    )
    expect(wrapper.emitted('redeemed')).toHaveLength(1)
  })
})

describe('TeamSubscriptionSection RBAC & policy controls', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    apiClientMock.get.mockResolvedValue({ data: { items: [], next_after: null } })
  })

  it('enforces admin seat assignment boundaries and shows inherited usage warning on reassignment', async () => {
    authStoreMock.user = { id: 20, role: 'user' }
    const wrapper = mount(TeamSubscriptionSection, {
      props: {
        team: {
          id: 7,
          slug: 'acme',
          name: 'Acme',
          description: 'desc',
          owner_user_id: 10,
          status: 'active',
          role: 'admin',
          billing_mode: 'seat_subscription',
          overage_policy: 'block',
          created_at: '',
          updated_at: '',
        },
        members: [
          { id: 1, team_id: 7, user_id: 10, email: 'owner@acme.com', username: 'Owner', role: 'owner', status: 'active' } as any,
          { id: 2, team_id: 7, user_id: 20, email: 'admin@acme.com', username: 'AdminSelf', role: 'admin', status: 'active' } as any,
          { id: 3, team_id: 7, user_id: 30, email: 'alice@acme.com', username: 'Alice', role: 'member', status: 'active' } as any,
        ],
        subscription: {
          team_id: 7,
          currency: 'USD',
          billing_mode: 'seat_subscription',
          overage_policy: 'block',
          policy_version: 2,
          active_cycle: {
            id: 50,
            cycle_no: 1,
            status: 'active',
            starts_at: '2026-12-01T00:00:00Z',
            expires_at: '2026-12-31T00:00:00Z',
            cycle_days: 30,
            seat_count: 3,
            assigned_seat_count: 3,
            default_seat_quota: '200.00000000',
            pool: { quota: '100.00000000', used: '10.00000000', reserved: '0.00000000', remaining: '90.00000000' },
            settled_at: null,
          },
          scheduled_cycles: [],
          recent_cycles: [],
          seats: [
            {
              id: 101,
              cycle_id: 50,
              seat_no: 1,
              assigned_user_id: 10,
              assignment_version: 1,
              quota_limit: '200.00000000',
              used_amount: '0.00000000',
              reserved_amount: '0.00000000',
              remaining_amount: '200.00000000',
              expires_at: '2026-12-31T00:00:00Z',
            },
            {
              id: 102,
              cycle_id: 50,
              seat_no: 2,
              assigned_user_id: 20,
              assignment_version: 1,
              quota_limit: '200.00000000',
              used_amount: '0.00000000',
              reserved_amount: '0.00000000',
              remaining_amount: '200.00000000',
              expires_at: '2026-12-31T00:00:00Z',
            },
            {
              id: 103,
              cycle_id: 50,
              seat_no: 3,
              assigned_user_id: 30,
              assignment_version: 4,
              quota_limit: '200.00000000',
              used_amount: '60.00000000',
              reserved_amount: '0.00000000',
              remaining_amount: '140.00000000',
              expires_at: '2026-12-31T00:00:00Z',
            },
          ],
          my_seat: null,
        },
        subscriptionWritesEnabled: true,
      },
      global: { plugins: [makeI18n()], stubs: dialogStubs },
    })

    await flushPromises()
    // Admin cannot manage Owner's seat (#101) or own seat (#102), only member's seat (#103)
    expect(wrapper.find('[data-test="assign-seat-btn-101"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="assign-seat-btn-102"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="assign-seat-btn-103"]').exists()).toBe(true)

    await wrapper.get('[data-test="assign-seat-btn-103"]').trigger('click')
    expect(wrapper.text()).toContain('$60.00')
    expect(wrapper.text()).toContain('$140.00')
  })

  it('triggers step-up when owner switches overage policy to fallback_balance', async () => {
    authStoreMock.user = { id: 10, role: 'user' }
    apiClientMock.patch.mockResolvedValueOnce({
      data: { billing_mode: 'seat_subscription', overage_policy: 'fallback_balance', policy_version: 3 },
    })

    const wrapper = mount(TeamSubscriptionSection, {
      props: {
        team: {
          id: 7,
          slug: 'acme',
          name: 'Acme',
          description: 'desc',
          owner_user_id: 10,
          status: 'active',
          role: 'owner',
          billing_mode: 'seat_subscription',
          overage_policy: 'block',
          created_at: '',
          updated_at: '',
        },
        members: [],
        subscription: {
          team_id: 7,
          currency: 'USD',
          billing_mode: 'seat_subscription',
          overage_policy: 'block',
          policy_version: 2,
          active_cycle: null,
          scheduled_cycles: [],
          recent_cycles: [],
          seats: [],
          my_seat: null,
        },
        subscriptionWritesEnabled: true,
      },
      global: { plugins: [makeI18n()], stubs: dialogStubs },
    })

    await flushPromises()
    await wrapper.get('[data-test="policy-option-fallback_balance"]').trigger('click')
    await flushPromises()

    expect(stepUpRunMock).toHaveBeenCalledTimes(1)
    expect(apiClientMock.patch).toHaveBeenCalledWith(
      '/teams/7/subscription/policy',
      { overage_policy: 'fallback_balance', expected_policy_version: 2 },
      { skipAuthReplay: true }
    )
  })
})

describe('AdminTeamRedeemCodesPanel component', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('generates topup_pool codes without sending seat/cycle fields and shows one-time plaintext receipt', async () => {
    apiClientMock.get.mockResolvedValue({
      data: { items: [], total: 0, page: 1, page_size: 20, pages: 0 },
    })
    apiClientMock.post.mockResolvedValueOnce({
      data: {
        items: [
          {
            id: 501,
            code: 'TM-1111-2222-3333-4444',
            code_hint: 'TM-****-4444',
            code_action: 'topup_pool',
            status: 'unused',
            seat_count: null,
            per_seat_quota: null,
            cycle_days: null,
            cycle_count: null,
            pool_quota: '300.00000000',
            currency: 'USD',
            allow_create_team: false,
            bind_team_id: null,
            expires_at: null,
            used_by_team_id: null,
            used_by_user_id: null,
            used_at: null,
            notes: '',
            created_by_user_id: 1,
            created_at: '2026-12-07T00:00:00Z',
            updated_at: '2026-12-07T00:00:00Z',
          },
        ],
      },
    })

    const wrapper = mount(AdminTeamRedeemCodesPanel, {
      global: { plugins: [makeI18n()], stubs: dialogStubs },
    })
    await flushPromises()

    await wrapper.get('[data-test="admin-generate-codes-btn"]').trigger('click')
    const selects = wrapper.findAll('form#admin-generate-team-codes-form select')
    await selects[0].setValue('topup_pool')
    const inputs = wrapper.findAll('form#admin-generate-team-codes-form input[inputmode="decimal"]')
    await inputs[0].setValue('300')
    await wrapper.get('form#admin-generate-team-codes-form').trigger('submit')
    await flushPromises()

    expect(apiClientMock.post).toHaveBeenCalledTimes(1)
    const [url, body] = apiClientMock.post.mock.calls[0]
    expect(url).toBe('/admin/team-redeem-codes')
    expect(body).toMatchObject({
      count: 1,
      code_action: 'topup_pool',
      pool_quota: '300',
    })
    expect(body).not.toHaveProperty('seat_count')
    expect(body).not.toHaveProperty('per_seat_quota')
    expect(body).not.toHaveProperty('cycle_days')
    expect(body).not.toHaveProperty('cycle_count')
    expect(body).not.toHaveProperty('allow_create_team')
    expect(wrapper.text()).toContain('TM-1111-2222-3333-4444')
  })
})

describe('v2.1 group_rate_factor & billing mode switching', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('rounds scaled rate multipliers cleanly and formats locale-aware countdowns', () => {
    expect(roundRateMultiplier(0.3 * 0.8)).toBe(0.24)
    expect(roundRateMultiplier(1.2 * 0.7)).toBe(0.84)
    const past = new Date(Date.now() - 60_000).toISOString()
    expect(formatRemainingCountdown(past, 'zh')).toBe('已到期')
    expect(formatRemainingCountdown(past, 'en')).toBe('Expired')
  })

  it('sends group_rate_factor and clear_group_rate_factor via adminTeamAPI.updateAllowedGroups', async () => {
    apiClientMock.put.mockResolvedValue({ data: { ok: true } })

    await adminTeamAPI.updateAllowedGroups(9, [{ group_id: 2, rate_multiplier: 1.1 }], { group_rate_factor: 0.8 })
    expect(apiClientMock.put).toHaveBeenLastCalledWith('/admin/teams/9/allowed-groups', {
      groups: [{ group_id: 2, rate_multiplier: 1.1 }],
      group_rate_factor: 0.8,
    })

    await adminTeamAPI.updateAllowedGroups(9, [], { clear_group_rate_factor: true })
    expect(apiClientMock.put).toHaveBeenLastCalledWith('/admin/teams/9/allowed-groups', {
      groups: [],
      clear_group_rate_factor: true,
    })

    apiClientMock.patch.mockResolvedValueOnce({ data: { id: 9, billing_mode: 'balance' } })
    await adminTeamAPI.updateBillingMode(9, { billing_mode: 'balance', reason: 'switch back' })
    expect(apiClientMock.patch).toHaveBeenLastCalledWith(
      '/admin/teams/9/billing-mode',
      { billing_mode: 'balance', reason: 'switch back' },
      { skipAuthReplay: true }
    )
  })

  it('blocks switching back to balance when active cycles exist and allows when none exist', async () => {
    apiClientMock.get.mockResolvedValueOnce({
      data: {
        team_id: 7,
        currency: 'USD',
        billing_mode: 'seat_subscription',
        overage_policy: 'block',
        policy_version: 1,
        active_cycle: {
          id: 50,
          cycle_no: 1,
          status: 'active',
          cycle_days: 30,
          starts_at: '2026-12-01T00:00:00Z',
          expires_at: '2026-12-31T00:00:00Z',
          seat_count: 5,
          assigned_seat_count: 1,
          default_seat_quota: '200.00000000',
          pool: { quota: '0', used: '0', reserved: '0', remaining: '0' },
        },
        scheduled_cycles: [],
        recent_cycles: [],
        seats: [],
        my_seat: null,
      },
    })

    const blockedWrapper = mount(AdminTeamSubscriptionDialog, {
      props: {
        team: {
          id: 7,
          slug: 'acme',
          name: 'Acme',
          description: '',
          owner_user_id: 1,
          status: 'active',
          role: 'site_admin',
          created_at: '',
          updated_at: '',
          billing_mode: 'seat_subscription',
        },
      },
      global: { plugins: [makeI18n()], stubs: dialogStubs },
    })
    await flushPromises()
    expect(blockedWrapper.get('[data-test="admin-switch-billing-mode-btn"]').attributes('disabled')).toBeDefined()

    apiClientMock.get
      .mockResolvedValueOnce({
        data: {
          team_id: 8,
          currency: 'USD',
          billing_mode: 'seat_subscription',
          overage_policy: 'block',
          policy_version: 2,
          active_cycle: null,
          scheduled_cycles: [],
          recent_cycles: [],
          seats: [],
          my_seat: null,
        },
      })
      .mockResolvedValueOnce({
        data: {
          team_id: 8,
          currency: 'USD',
          billing_mode: 'balance',
          overage_policy: 'block',
          policy_version: 3,
          active_cycle: null,
          scheduled_cycles: [],
          recent_cycles: [],
          seats: [],
          my_seat: null,
        },
      })
    apiClientMock.patch.mockResolvedValueOnce({ data: { id: 8, billing_mode: 'balance' } })

    const allowedWrapper = mount(AdminTeamSubscriptionDialog, {
      props: {
        team: {
          id: 8,
          slug: 'beta',
          name: 'Beta',
          description: '',
          owner_user_id: 1,
          status: 'active',
          role: 'site_admin',
          created_at: '',
          updated_at: '',
          billing_mode: 'seat_subscription',
        },
      },
      global: { plugins: [makeI18n()], stubs: dialogStubs },
    })
    await flushPromises()
    const btn = allowedWrapper.get('[data-test="admin-switch-billing-mode-btn"]')
    expect(btn.attributes('disabled')).toBeUndefined()
    await btn.trigger('click')
    await allowedWrapper.get('[data-test="admin-switch-billing-mode-confirm"]').trigger('click')
    await flushPromises()

    expect(apiClientMock.patch).toHaveBeenCalledWith(
      '/admin/teams/8/billing-mode',
      { billing_mode: 'balance' },
      { skipAuthReplay: true }
    )
    expect(allowedWrapper.emitted('updated')).toHaveLength(1)
  })
})
