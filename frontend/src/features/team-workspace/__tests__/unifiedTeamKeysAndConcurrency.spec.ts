import { describe, expect, it, vi, beforeEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zhTeam from '@/i18n/locales/zh/fork/team'
import WalletScopeBadge from '@/components/common/WalletScopeBadge.vue'
import UserConcurrencyCell from '@/components/user/UserConcurrencyCell.vue'
import TeamKeysTab from '../components/TeamKeysTab.vue'
import TeamMembersTab from '../components/TeamMembersTab.vue'
import type { Team, TeamAvailableGroup, TeamKey, TeamMember, TeamProject } from '@/types/team'

const { listKeysMock, updateKeyMock, revokeKeyMock, listInvitationsMock, updateMemberMock, createInvitationMock, showSuccessMock, showErrorMock } =
  vi.hoisted(() => ({
    listKeysMock: vi.fn(),
    updateKeyMock: vi.fn(),
    revokeKeyMock: vi.fn(),
    listInvitationsMock: vi.fn(),
    updateMemberMock: vi.fn(),
    createInvitationMock: vi.fn(),
    showSuccessMock: vi.fn(),
    showErrorMock: vi.fn(),
  }))

vi.mock('@/api/team', () => ({
  teamAPI: {
    listKeys: listKeysMock,
    updateKey: updateKeyMock,
    revokeKey: revokeKeyMock,
    rotateKey: vi.fn(),
    createKey: vi.fn(),
    listInvitations: listInvitationsMock,
    updateMember: updateMemberMock,
    freezeMember: vi.fn(),
    unfreezeMember: vi.fn(),
    removeMember: vi.fn(),
    createInvitation: createInvitationMock,
    revokeInvitation: vi.fn(),
  },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showSuccess: showSuccessMock,
    showError: showErrorMock,
  }),
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({
    user: { id: 10, email: 'owner@example.com', username: 'owner' },
  }),
}))

function createTestI18n(locale: 'zh' | 'en' = 'zh') {
  return createI18n({
    legacy: false,
    locale,
    fallbackLocale: 'zh',
    messages: {
      zh: {
        team: zhTeam,
        common: { loading: '加载中', cancel: '取消', save: '保存', confirm: '确认' },
        admin: {
          bundles: {
            capabilities: {},
            userKey: {
              standardGroupsOptgroup: '标准分组',
              bundleGroupsOptgroup: '套餐分组',
              suiteBadge: '套件',
              teamSyncHint: '',
            },
          },
          users: {
            concurrencyTierBreakdown: '总上限 {total} = 基础 {base} + 等级 {tier}',
            concurrencyManualFloorBreakdown: '总上限 {total} = max(手动 {base}, 等级 {tier})',
          },
        },
      },
      en: {
        team: zhTeam,
        common: { loading: 'Loading', cancel: 'Cancel', save: 'Save', confirm: 'Confirm' },
      },
    },
  })
}

const baseTeam: Team = {
  id: 2,
  name: '众妙文化',
  slug: 'zhongmiao',
  description: '',
  owner_user_id: 10,
  principal_user_id: 200,
  status: 'active',
  role: 'owner',
  billing_timezone: 'Asia/Shanghai',
  pending_billing_timezone: null,
  timezone_effective_at: null,
  daily_budget_cap: 0,
  monthly_budget_cap: 0,
  daily_spent: 0,
  monthly_spent: 0,
  alert_threshold_pct: 80,
  low_balance_alert_threshold: 0,
  concurrency: 50,
  effective_concurrency: 50,
  rpm_limit: 0,
  max_members: 50,
  max_api_keys: 200,
  allow_member_create_key: true,
  allowed_models: [],
  created_at: '2026-12-01T00:00:00Z',
  updated_at: '2026-12-01T00:00:00Z',
}

const baseGroups: TeamAvailableGroup[] = [
  {
    id: 1,
    name: 'Claude Standard',
    platform: 'anthropic',
    subscription_type: 'standard',
    rate_multiplier: 1,
    effective_rate_multiplier: 1,
    status: 'active',
  },
]

const baseProjects: TeamProject[] = [
  {
    id: 5,
    team_id: 2,
    code: 'proj-ai',
    name: 'AI 研发',
    cost_center: 'CC-01',
    status: 'active',
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z',
  },
]

const baseMembers: TeamMember[] = [
  {
    team_id: 2,
    user_id: 10,
    email: 'owner@example.com',
    username: 'owner',
    role: 'owner',
    status: 'active',
    daily_budget_cap: 0,
    monthly_budget_cap: 0,
    daily_spent: 0,
    monthly_spent: 0,
    alert_threshold_pct: 80,
    concurrency_limit: 0,
    personal_effective_concurrency: 5,
    effective_team_concurrency: 0,
    rpm_limit: 0,
    max_api_keys: 20,
    allowed_group_ids: [],
    allowed_models: [],
    joined_at: '2026-12-01T00:00:00Z',
  },
  {
    team_id: 2,
    user_id: 11,
    email: 'vip@example.com',
    username: 'vip-member',
    role: 'member',
    status: 'active',
    daily_budget_cap: 0,
    monthly_budget_cap: 0,
    daily_spent: 0,
    monthly_spent: 0,
    alert_threshold_pct: 80,
    concurrency_limit: 5,
    personal_effective_concurrency: 12,
    effective_team_concurrency: 12,
    rpm_limit: 0,
    max_api_keys: 10,
    allowed_group_ids: [],
    allowed_models: [],
    joined_at: '2026-12-02T00:00:00Z',
  },
]

describe('Unified team keys & concurrency UI', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    listInvitationsMock.mockResolvedValue([])
  })

  it('WalletScopeBadge renders fallback indicator for team_then_personal mode', () => {
    const wrapper = mount(WalletScopeBadge, {
      props: {
        scope: 'team',
        billingMode: 'team_then_personal',
        teamId: 2,
        teamName: '众妙文化',
      },
      global: { plugins: [createTestI18n('zh')] },
    })

    expect(wrapper.find('[data-testid="wallet-scope-badge-team"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="wallet-scope-icon-team"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('众妙文化')
    expect(wrapper.text()).not.toContain('团队钱包')
    expect(wrapper.find('[data-testid="wallet-scope-badge-auto-fallback"]').text()).toBe('兜底')

    const unnamedTeamWrapper = mount(WalletScopeBadge, {
      props: {
        scope: 'team',
        billingMode: 'team',
        teamId: 2,
      },
      global: { plugins: [createTestI18n('zh')] },
    })
    expect(unnamedTeamWrapper.find('[data-testid="wallet-scope-icon-team"]').exists()).toBe(true)
    expect(unnamedTeamWrapper.text().trim()).toBe('')
    expect(unnamedTeamWrapper.find('[data-testid="wallet-scope-badge-team"]').attributes('title')).toContain('团队钱包')

    const personalWrapper = mount(WalletScopeBadge, {
      props: {
        scope: 'personal',
        billingMode: 'personal',
      },
      global: { plugins: [createTestI18n('zh')] },
    })
    const personalBadge = personalWrapper.find('[data-testid="wallet-scope-badge-personal"]')
    expect(personalBadge.exists()).toBe(true)
    expect(personalWrapper.find('[data-testid="wallet-scope-icon-personal"]').exists()).toBe(true)
    expect(personalBadge.text().trim()).toBe('')
    expect(personalBadge.attributes('title')).toContain('个人钱包')
    expect(personalBadge.attributes('aria-label')).toContain('个人钱包')
    expect(personalWrapper.find('[data-testid="wallet-scope-badge-auto-fallback"]').exists()).toBe(false)
  })

  it('UserConcurrencyCell hides idle team pill, highlights active/capped team usage like personal, and labels shared pool clearly', () => {
    // 1. Active member with per-member limit boosted by personal concurrency (yellow active state)
    const activeMember = mount(UserConcurrencyCell, {
      props: {
        current: 2,
        max: 8,
        teamName: '众妙文化',
        teamCurrent: 3,
        teamMemberLimit: 5,
        teamEffectiveMax: 8,
        teamTotalMax: 50,
      },
      global: { plugins: [createTestI18n('zh')] },
    })

    const personalPill = activeMember.find('[data-testid="user-personal-concurrency-pill"]')
    expect(personalPill.exists()).toBe(true)
    expect(personalPill.text()).toContain('个2/8')
    expect(personalPill.find('svg').exists()).toBe(false)
    const activePill = activeMember.find('[data-testid="user-team-concurrency-pill"]')
    expect(activePill.exists()).toBe(true)
    expect(activePill.text()).toContain('团3/8')
    expect(activePill.classes()).toContain('bg-yellow-100')
    expect(activePill.classes()).toContain('text-yellow-700')
    expect(activePill.attributes('title')).toContain('众妙文化')
    expect(activePill.attributes('title')).toContain('按个人有效并发 8 取高')
    expect(activePill.attributes('title')).toContain('团队总池上限：50')

    // 2. Capped member reaches single-user effective limit (red state)
    const cappedMember = mount(UserConcurrencyCell, {
      props: {
        current: 0,
        max: 5,
        teamName: '众妙文化',
        teamCurrent: 5,
        teamMemberLimit: 5,
        teamEffectiveMax: 5,
        teamTotalMax: 50,
      },
      global: { plugins: [createTestI18n('zh')] },
    })
    const cappedPill = cappedMember.find('[data-testid="user-team-concurrency-pill"]')
    expect(cappedPill.exists()).toBe(true)
    expect(cappedPill.text()).toContain('团5/5')
    expect(cappedPill.classes()).toContain('bg-red-100')
    expect(cappedPill.classes()).toContain('text-red-700')

    // 3. Shared-pool member (teamMemberLimit=0, e.g. team owner) shows '共享' instead of raw 50
    const sharedPoolActive = mount(UserConcurrencyCell, {
      props: {
        current: 0,
        max: 5,
        teamName: '众妙文化',
        teamCurrent: 4,
        teamMemberLimit: 0,
        teamEffectiveMax: 50,
        teamTotalMax: 50,
      },
      global: { plugins: [createTestI18n('zh')] },
    })
    const sharedPill = sharedPoolActive.find('[data-testid="user-team-concurrency-pill"]')
    expect(sharedPill.exists()).toBe(true)
    expect(sharedPill.text()).toContain('团4/共享')
    expect(sharedPill.classes()).toContain('bg-yellow-100')
    expect(sharedPill.attributes('title')).toContain('共享团队总池 50')

    // 4. Shared-pool member hitting team pool cap turns red
    const sharedPoolCapped = mount(UserConcurrencyCell, {
      props: {
        current: 0,
        max: 5,
        teamName: '众妙文化',
        teamCurrent: 50,
        teamMemberLimit: 0,
        teamEffectiveMax: 50,
        teamTotalMax: 50,
      },
      global: { plugins: [createTestI18n('zh')] },
    })
    const sharedCappedPill = sharedPoolCapped.find('[data-testid="user-team-concurrency-pill"]')
    expect(sharedCappedPill.exists()).toBe(true)
    expect(sharedCappedPill.classes()).toContain('bg-red-100')

    // 5. Idle team member (teamCurrent=0) keeps /admin/users clean without a team pill
    const idleTeamMember = mount(UserConcurrencyCell, {
      props: {
        current: 0,
        max: 5,
        teamName: '众妙文化',
        teamCurrent: 0,
        teamMemberLimit: 0,
        teamEffectiveMax: 50,
        teamTotalMax: 50,
      },
      global: { plugins: [createTestI18n('zh')] },
    })
    expect(idleTeamMember.find('[data-testid="user-team-concurrency-pill"]').exists()).toBe(false)

    // 6. Non-team user never shows team pill
    const personalOnly = mount(UserConcurrencyCell, {
      props: {
        current: 1,
        max: 5,
      },
      global: { plugins: [createTestI18n('zh')] },
    })
    expect(personalOnly.find('[data-testid="user-team-concurrency-pill"]').exists()).toBe(false)
  })

  it('TeamKeysTab governs unified keys safely (no rotate, detach label, readonly name/group)', async () => {
    const sampleKeys: TeamKey[] = [
      {
        id: 101,
        team_id: 2,
        name: '统一开发 Key',
        credential_hint: 'sk-abcd...1234',
        key_scope: 'member',
        is_unified_key: true,
        wallet_billing_mode: 'team_then_personal',
        member_user_id: 11,
        group_id: 1,
        default_project_id: 5,
        allow_header_project_override: false,
        allowed_project_ids: [],
        daily_budget_cap: 10,
        monthly_budget_cap: 100,
        daily_spent: 0,
        monthly_spent: 0,
        alert_threshold_pct: 80,
        concurrency_limit: 0,
        rpm_limit: 0,
        allowed_models: [],
        status: 'active',
        expires_at: null,
        created_at: '2026-12-02T00:00:00Z',
        updated_at: '2026-12-02T00:00:00Z',
      },
      {
        id: 102,
        team_id: 2,
        name: 'CI Bot Key',
        credential_hint: 'sk-team-...9999',
        key_scope: 'service',
        is_unified_key: false,
        member_user_id: null,
        group_id: 1,
        default_project_id: null,
        allow_header_project_override: false,
        allowed_project_ids: [],
        daily_budget_cap: 0,
        monthly_budget_cap: 0,
        daily_spent: 0,
        monthly_spent: 0,
        alert_threshold_pct: 80,
        concurrency_limit: 0,
        rpm_limit: 0,
        allowed_models: [],
        status: 'active',
        expires_at: null,
        created_at: '2026-12-02T00:00:00Z',
        updated_at: '2026-12-02T00:00:00Z',
      },
    ]
    listKeysMock.mockResolvedValue(sampleKeys)
    updateKeyMock.mockResolvedValue(sampleKeys[0])

    const wrapper = mount(TeamKeysTab, {
      props: {
        team: baseTeam,
        members: baseMembers,
        projects: baseProjects,
        availableGroups: baseGroups,
        writesEnabled: true,
      },
      global: {
        plugins: [createTestI18n('zh')],
        stubs: {
          RouterLink: {
            props: ['to'],
            template: '<a :href="to"><slot /></a>',
          },
          BaseDialog: {
            props: ['show', 'title'],
            template: '<div v-if="show" data-test="dialog"><slot /><slot name="footer" /></div>',
          },
        },
      },
    })

    await flushPromises()

    const bannerLink = wrapper.find('[data-test="team-keys-goto-unified-create"]')
    expect(bannerLink.exists()).toBe(true)
    expect(bannerLink.attributes('href')).toBe('/keys?create=1&wallet=team_then_personal')

    const rows = wrapper.findAll('tbody tr')
    expect(rows.length).toBe(2)

    // Unified key row: badges, detach button, NO rotate button
    expect(rows[0].text()).toContain('统一密钥')
    expect(rows[0].text()).toContain('优先团队·个人兜底')
    expect(rows[0].find('[data-test="team-key-rotate-btn"]').exists()).toBe(false)
    const detachBtn = rows[0].find('[data-test="team-key-detach-btn"]')
    expect(detachBtn.exists()).toBe(true)
    expect(detachBtn.text()).toContain('移出团队计费')

    // Service key row: keeps rotate & revoke buttons
    expect(rows[1].text()).toContain('服务密钥')
    expect(rows[1].find('[data-test="team-key-rotate-btn"]').exists()).toBe(true)
    expect(rows[1].find('[data-test="team-key-revoke-btn"]').exists()).toBe(true)

    // Open edit modal on unified key and verify name/group omitted on updateKey
    const editButtons = rows[0].findAll('button')
    await editButtons[0].trigger('click')
    await wrapper.find('#team-key-form').trigger('submit')
    await flushPromises()

    expect(updateKeyMock).toHaveBeenCalledTimes(1)
    const patchArg = updateKeyMock.mock.calls[0][2]
    expect(patchArg.name).toBeUndefined()
    expect(patchArg.group_id).toBeUndefined()
    expect(patchArg.daily_budget_cap).toBe(10)
  })

  it('TeamMembersTab displays max(team_limit, personal) badge and live preview in policy modal', async () => {
    const wrapper = mount(TeamMembersTab, {
      props: {
        team: baseTeam,
        members: baseMembers,
        availableGroups: baseGroups,
        writesEnabled: true,
      },
      global: {
        plugins: [createTestI18n('zh')],
        stubs: {
          BaseDialog: {
            props: ['show', 'title'],
            template: '<div v-if="show" data-test="dialog"><slot /><slot name="footer" /></div>',
          },
        },
      },
    })

    await flushPromises()

    expect(wrapper.text()).toContain('团队总池 50 · 新成员默认 5 并发')
    expect(wrapper.text()).toContain('共享团队总池')
    expect(wrapper.text()).toContain('生效并发 12')
    expect(wrapper.text()).toContain('按个人较高值')

    // Open policy modal for member #11 (allocated 5, personal 12)
    const policyButtons = wrapper.findAll('tbody tr')[1].findAll('button')
    await policyButtons[0].trigger('click')

    const preview = wrapper.find('[data-test="member-concurrency-preview"]')
    expect(preview.exists()).toBe(true)
    expect(preview.text()).toContain('12')
  })

  it('TeamMembersTab supports member wallet_enabled toggle and invite default_wallet_enabled preset (default on, opt-out hides caps)', async () => {
    updateMemberMock.mockResolvedValue(undefined)
    createInvitationMock.mockResolvedValue({
      id: 99,
      team_id: 2,
      invite_type: 'link',
      target_email: '',
      role: 'member',
      default_wallet_enabled: false,
      default_daily_cap: 0,
      default_monthly_cap: 0,
      max_uses: 1,
      used_count: 0,
      status: 'active',
      expires_at: '2026-12-25T00:00:00Z',
      created_by_user_id: 10,
      revoked_by_user_id: null,
      revoked_at: null,
      created_at: '2026-12-19T00:00:00Z',
      updated_at: '2026-12-19T00:00:00Z',
      token: 'tok-abc',
    })

    const membersWithDisabled: TeamMember[] = [
      baseMembers[0],
      { ...baseMembers[1], wallet_enabled: false },
    ]
    const wrapper = mount(TeamMembersTab, {
      props: {
        team: baseTeam,
        members: membersWithDisabled,
        availableGroups: baseGroups,
        writesEnabled: true,
      },
      global: {
        plugins: [createTestI18n('zh')],
        stubs: {
          BaseDialog: {
            props: ['show', 'title'],
            template: '<div v-if="show" data-test="dialog"><slot /><slot name="footer" /></div>',
          },
        },
      },
    })

    await flushPromises()

    // 1. Disabled member shows clear disabled badge instead of budget bars
    const disabledCell = wrapper.find('[data-test="member-wallet-disabled-cell"]')
    expect(disabledCell.exists()).toBe(true)
    expect(disabledCell.text()).toContain('团队钱包已禁用')

    // 2. Open policy modal for member #11, toggle wallet_enabled ON and save
    const policyBtn = wrapper.findAll('tbody tr')[1].findAll('button')[0]
    await policyBtn.trigger('click')
    const memberToggle = wrapper.find('[data-test="member-policy-wallet-enabled-toggle"]')
    expect(memberToggle.exists()).toBe(true)
    expect(memberToggle.attributes('aria-checked')).toBe('false')
    await memberToggle.trigger('click')
    expect(memberToggle.attributes('aria-checked')).toBe('true')
    await wrapper.find('#member-policy-form').trigger('submit')
    await flushPromises()

    expect(updateMemberMock).toHaveBeenCalledTimes(1)
    expect(updateMemberMock.mock.calls[0][2].wallet_enabled).toBe(true)

    // 3. Open invite modal: default_wallet_enabled is ON with budget inputs visible; turning OFF hides caps and submits false
    const inviteBtn = wrapper.findAll('button').find((b) => b.text().includes('邀请成员'))
    expect(inviteBtn).toBeDefined()
    await inviteBtn!.trigger('click')
    const inviteToggle = wrapper.find('[data-test="invite-default-wallet-enabled-toggle"]')
    expect(inviteToggle.exists()).toBe(true)
    expect(inviteToggle.attributes('aria-checked')).toBe('true')
    expect(wrapper.find('[data-test="invite-default-budget-fields"]').exists()).toBe(true)

    await inviteToggle.trigger('click')
    expect(inviteToggle.attributes('aria-checked')).toBe('false')
    expect(wrapper.find('[data-test="invite-default-budget-fields"]').exists()).toBe(false)

    await wrapper.find('#team-invite-form').trigger('submit')
    await flushPromises()

    expect(createInvitationMock).toHaveBeenCalledTimes(1)
    expect(createInvitationMock.mock.calls[0][1]).toMatchObject({
      default_wallet_enabled: false,
      default_daily_cap: 0,
      default_monthly_cap: 0,
    })
  })
})
