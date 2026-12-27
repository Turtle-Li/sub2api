import { describe, expect, it, vi, beforeEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zhTeam from '@/i18n/locales/zh/fork/team'
import {
  buildInviteShareMessage,
  buildInviteShareUrl,
  clearPendingTeamInviteToken,
  computeBudgetState,
  extractTeamErrorMessage,
  formatCacheHitRate,
  loadPendingTeamInviteToken,
  sanitizeInternalRedirectPath,
  savePendingTeamInviteToken,
} from '../utils'
import BudgetProgressBar from '../components/BudgetProgressBar.vue'
import TeamSwitcherDropdown from '../components/TeamSwitcherDropdown.vue'
import TeamMembersTab from '../components/TeamMembersTab.vue'
import TeamOverviewTab from '../components/TeamOverviewTab.vue'
import TeamWorkspaceView from '@/views/user/TeamWorkspaceView.vue'
import TeamInviteJoinView from '@/views/user/TeamInviteJoinView.vue'

const { apiClientMock, appStoreMock, authStoreMock, routerPushMock, routerReplaceMock, routeMock } = vi.hoisted(() => ({
  apiClientMock: {
    get: vi.fn(),
    post: vi.fn(),
    patch: vi.fn(),
    put: vi.fn(),
    delete: vi.fn(),
  },
  appStoreMock: {
    publicSettingsLoaded: true,
    cachedPublicSettings: { team_workspace_enabled: true, registration_enabled: true },
    fetchPublicSettings: vi.fn().mockResolvedValue(undefined),
    showError: vi.fn(),
    showSuccess: vi.fn(),
  },
  authStoreMock: {
    isAuthenticated: true,
    user: { id: 10, role: 'user', can_create_team: false } as { id: number; role: 'admin' | 'user'; can_create_team?: boolean },
    refreshUser: vi.fn().mockResolvedValue(undefined),
  },
  routerPushMock: vi.fn().mockResolvedValue(undefined),
  routerReplaceMock: vi.fn().mockResolvedValue(undefined),
  routeMock: {
    query: {} as Record<string, string>,
  },
}))

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: routerPushMock, replace: routerReplaceMock }),
  useRoute: () => routeMock,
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

import { adminTeamAPI, teamAPI } from '@/api/team'

describe('team-workspace utils', () => {
  it('computes budget tones accurately for unlimited, normal, warning, and danger', () => {
    expect(computeBudgetState(12, 0, 80)).toMatchObject({ hasCap: false, tone: 'neutral' })
    expect(computeBudgetState(50, 100, 80)).toMatchObject({ hasCap: true, percent: 50, tone: 'normal' })
    expect(computeBudgetState(80, 100, 80)).toMatchObject({ hasCap: true, percent: 80, tone: 'warning' })
    expect(computeBudgetState(125, 100, 80)).toMatchObject({ hasCap: true, clampedPercent: 100, tone: 'danger' })
  })

  it('formats weighted cache hit rate safely without dividing by zero', () => {
    expect(formatCacheHitRate(null)).toBe('—')
    expect(formatCacheHitRate(undefined)).toBe('—')
    expect(formatCacheHitRate(0.752)).toBe('75.2%')
  })

  it('places invitation tokens in URL hash fragment instead of path or query', () => {
    const shareUrl = buildInviteShareUrl('secret+token/123')
    expect(shareUrl).toContain('/teams/join#token=')
    expect(shareUrl).not.toContain('?token=')
  })

  it('persists, reloads, and clears pending invite tokens safely and validates internal redirects', () => {
    clearPendingTeamInviteToken()
    expect(loadPendingTeamInviteToken()).toBe('')
    savePendingTeamInviteToken('https://example.com/teams/join#token=tok-abc-123')
    expect(loadPendingTeamInviteToken()).toBe('tok-abc-123')
    clearPendingTeamInviteToken()
    expect(loadPendingTeamInviteToken()).toBe('')

    expect(sanitizeInternalRedirectPath('/teams/join')).toBe('/teams/join')
    expect(sanitizeInternalRedirectPath('//evil.example/steal')).toBe('')
    expect(sanitizeInternalRedirectPath('https://evil.example/steal')).toBe('')

    const singleMsg = buildInviteShareMessage({
      teamName: '星海研发',
      url: 'https://example.com/teams/join#token=abc',
      maxUses: 1,
      locale: 'zh',
    })
    expect(singleMsg).toContain('星海研发')
    expect(singleMsg).toContain('单次有效')

    const multiMsg = buildInviteShareMessage({
      teamName: '星海研发',
      url: 'https://example.com/teams/join#token=abc',
      maxUses: 10,
      locale: 'zh',
    })
    expect(multiMsg).toContain('最多可供 10 位成员加入')
  })

  it('maps team-specific export and feature error reasons to readable Chinese messages', () => {
    expect(extractTeamErrorMessage({ reason: 'TEAM_EXPORT_BUSY' })).toContain('正在导出')
    expect(extractTeamErrorMessage({ reason: 'TEAM_EXPORT_TOO_LARGE' })).toContain('50,000')
    expect(extractTeamErrorMessage({ reason: 'TEAM_WORKSPACE_DISABLED' })).toContain('尚未开启')
    expect(extractTeamErrorMessage({ reason: 'TEAM_CREATE_PERMISSION_REQUIRED' })).toContain('联系管理员分配')
    expect(extractTeamErrorMessage({ reason: 'TEAM_DELETE_NOT_EMPTY' })).toContain('空团队')
  })
})

describe('teamAPI & adminTeamAPI contract', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('sends Idempotency-Key header and skipAuthReplay on personal transfer-in', async () => {
    apiClientMock.post.mockResolvedValueOnce({ data: { id: 1, amount: 100 } })
    await teamAPI.transferIn(7, { amount: 100, acknowledge_non_refundable: true }, 'idem-123')
    expect(apiClientMock.post).toHaveBeenCalledWith(
      '/teams/7/wallet/transfer-in',
      { amount: 100, acknowledge_non_refundable: true },
      { headers: { 'Idempotency-Key': 'idem-123' }, skipAuthReplay: true }
    )
  })

  it('does not send empty body for body-less member freeze and team archive calls', async () => {
    apiClientMock.post.mockResolvedValue({ data: { ok: true } })
    await teamAPI.freezeMember(7, 42)
    await teamAPI.archiveTeam(7)
    expect(apiClientMock.post).toHaveBeenNthCalledWith(1, '/teams/7/members/42/freeze')
    expect(apiClientMock.post).toHaveBeenNthCalledWith(2, '/teams/7/archive')
  })

  it('calls DELETE endpoints for empty team removal and GET /groups for team available groups', async () => {
    apiClientMock.delete.mockResolvedValue({ data: { ok: true } })
    apiClientMock.get.mockResolvedValueOnce({ data: { items: [{ id: 6, name: '按量', effective_rate_multiplier: 0.3 }] } })
    await teamAPI.deleteTeam(7)
    await adminTeamAPI.deleteTeam(7)
    const groups = await teamAPI.listAvailableGroups(7)
    expect(apiClientMock.delete).toHaveBeenNthCalledWith(1, '/teams/7')
    expect(apiClientMock.delete).toHaveBeenNthCalledWith(2, '/admin/teams/7')
    expect(apiClientMock.get).toHaveBeenCalledWith('/teams/7/groups')
    expect(groups).toHaveLength(1)
    expect(groups[0].effective_rate_multiplier).toBe(0.3)
  })

  it('passes invitation tokens only in POST JSON body', async () => {
    apiClientMock.post.mockResolvedValueOnce({ data: { team_id: 7, team_name: 'Alpha' } })
    await teamAPI.previewInvitation('tok-secret')
    expect(apiClientMock.post).toHaveBeenCalledWith('/teams/invitations/preview', { token: 'tok-secret' })
  })

  it('extracts filename on CSV export and parses JSON Blob errors on busy conflict', async () => {
    const csvBlob = new Blob(['id,model\n1,gpt-5\n'], { type: 'text/csv' })
    apiClientMock.get.mockResolvedValueOnce({
      data: csvBlob,
      headers: { 'content-disposition': 'attachment; filename="team-usage.csv"' },
    })
    const res = await teamAPI.exportReportCsv(7, { start_at: '2026-12-01T00:00:00Z', end_at: '2026-12-04T00:00:00Z' })
    expect(res.filename).toBe('team-usage.csv')
    expect(res.blob).toBe(csvBlob)

    const errBlob = new Blob([JSON.stringify({ code: 409, reason: 'TEAM_EXPORT_BUSY', message: 'busy' })], {
      type: 'application/json',
    })
    apiClientMock.get.mockRejectedValueOnce({ response: { status: 409, data: errBlob } })
    await expect(
      teamAPI.exportReportCsv(7, { start_at: '2026-12-01T00:00:00Z', end_at: '2026-12-04T00:00:00Z' })
    ).rejects.toMatchObject({ reason: 'TEAM_EXPORT_BUSY' })
  })

  it('sends admin wallet adjust payload with skipAuthReplay', async () => {
    apiClientMock.post.mockResolvedValueOnce({ data: { id: 9, amount: 500 } })
    await adminTeamAPI.adjustWallet(7, {
      amount: 500,
      reason: 'WeChat direct transfer',
      idempotency_key: 'adj-1',
      paid_amount: 450,
      bonus_amount: 50,
    })
    expect(apiClientMock.post).toHaveBeenCalledWith(
      '/admin/teams/7/wallet/adjust',
      {
        amount: 500,
        reason: 'WeChat direct transfer',
        idempotency_key: 'adj-1',
        paid_amount: 450,
        bonus_amount: 50,
      },
      { skipAuthReplay: true }
    )
  })
})

describe('BudgetProgressBar component', () => {
  it('renders warning tone when utilization crosses alert threshold', () => {
    const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh: { team: zhTeam } } })
    const wrapper = mount(BudgetProgressBar, {
      props: { label: '日预算', spent: 85, cap: 100, alertThresholdPct: 80 },
      global: { plugins: [i18n] },
    })
    expect(wrapper.text()).toContain('85%')
    expect(wrapper.find('.bg-amber-500').exists()).toBe(true)
  })
})

describe('TeamSwitcherDropdown component', () => {
  it('renders selected team and emits update on option click', async () => {
    const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh: { team: zhTeam } } })
    const teams = [
      {
        id: 1,
        slug: 'alpha',
        name: 'Alpha Studio',
        description: '',
        owner_user_id: 10,
        status: 'active' as const,
        role: 'owner' as const,
        created_at: '',
        updated_at: '',
      },
      {
        id: 2,
        slug: 'beta',
        name: 'Beta Lab',
        description: '',
        owner_user_id: 11,
        status: 'active' as const,
        role: 'member' as const,
        created_at: '',
        updated_at: '',
      },
    ]
    const wrapper = mount(TeamSwitcherDropdown, {
      props: { teams, modelValue: 1, writesEnabled: true, canCreateTeam: true },
      global: {
        plugins: [i18n],
        stubs: { RouterLink: { template: '<a><slot /></a>' } },
      },
    })
    expect(wrapper.text()).toContain('Alpha Studio')
    await wrapper.find('button[aria-haspopup="listbox"]').trigger('click')
    const options = wrapper.findAll('button[role="option"]')
    expect(options).toHaveLength(2)
    await options[1].trigger('click')
    expect(wrapper.emitted('update:modelValue')?.[0]).toEqual([2])
  })

  it('disables create action and renders permission tooltip when user lacks canCreateTeam', async () => {
    const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh: { team: zhTeam } } })
    const teams = [
      {
        id: 1,
        slug: 'alpha',
        name: 'Alpha Studio',
        description: '',
        owner_user_id: 10,
        status: 'active' as const,
        role: 'member' as const,
        created_at: '',
        updated_at: '',
      },
    ]
    const wrapper = mount(TeamSwitcherDropdown, {
      props: { teams, modelValue: 1, writesEnabled: true, canCreateTeam: false },
      global: {
        plugins: [i18n],
        stubs: { RouterLink: { template: '<a><slot /></a>' } },
      },
    })
    await wrapper.find('button[aria-haspopup="listbox"]').trigger('click')
    const createBtn = wrapper.get('[data-test="switcher-create-team-btn"]')
    expect(createBtn.attributes('disabled')).toBeDefined()
    expect(wrapper.get('[data-test="switcher-create-team-tooltip"]').text()).toBe('联系管理员分配')
    await createBtn.trigger('click')
    expect(wrapper.emitted('create')).toBeUndefined()
  })

  it('hides slug subline and falls back to status label when team slug is empty', async () => {
    const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh: { team: zhTeam } } })
    const teams = [
      {
        id: 5,
        slug: '',
        name: 'No Slug Team',
        description: '',
        owner_user_id: 10,
        status: 'active' as const,
        role: 'owner' as const,
        created_at: '',
        updated_at: '',
      },
    ]
    const wrapper = mount(TeamSwitcherDropdown, {
      props: { teams, modelValue: 5, writesEnabled: true, canCreateTeam: true },
      global: {
        plugins: [i18n],
        stubs: { RouterLink: { template: '<a><slot /></a>' } },
      },
    })
    const triggerBtn = wrapper.get('button[aria-haspopup="listbox"]')
    expect(triggerBtn.find('p').exists()).toBe(false)
    await triggerBtn.trigger('click')
    const option = wrapper.get('button[role="option"]')
    expect(option.text()).toContain('No Slug Team')
    expect(option.text()).toContain(zhTeam.status.active)
  })

  it('hides create/join actions and disables dropdown for single team when allowCreateOrJoin is false', () => {
    const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh: { team: zhTeam } } })
    const teams = [
      {
        id: 1,
        slug: 'alpha',
        name: 'Alpha Studio',
        description: '',
        owner_user_id: 10,
        status: 'active' as const,
        role: 'owner' as const,
        created_at: '',
        updated_at: '',
      },
    ]
    const wrapper = mount(TeamSwitcherDropdown, {
      props: { teams, modelValue: 1, writesEnabled: true, canCreateTeam: true, allowCreateOrJoin: false },
      global: {
        plugins: [i18n],
        stubs: { RouterLink: { template: '<a><slot /></a>' } },
      },
    })
    expect(wrapper.find('button[aria-haspopup="listbox"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="switcher-create-or-join-actions"]').exists()).toBe(false)
  })
})

describe('TeamWorkspaceView header, description balance, and creation permission', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    appStoreMock.publicSettingsLoaded = true
    appStoreMock.cachedPublicSettings = { team_workspace_enabled: true }
    authStoreMock.user = { id: 10, role: 'user', can_create_team: false }
    apiClientMock.get.mockResolvedValue({ data: { items: [] } })
  })

  function mountView() {
    const i18n = createI18n({
      legacy: false,
      locale: 'zh',
      messages: { zh: { team: zhTeam, common: { loading: '加载中...' } } },
    })
    return mount(TeamWorkspaceView, {
      global: {
        plugins: [i18n],
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          BaseDialog: {
            props: ['show', 'title'],
            template: '<div v-if="show" data-test="create-dialog"><slot /><slot name="footer" /></div>',
          },
          RouterLink: { template: '<a><slot /></a>' },
          TeamOverviewTab: true,
          TeamMembersTab: true,
          TeamKeysTab: true,
          TeamProjectsReportsTab: true,
          TeamBillingTab: true,
          TeamSettingsTab: true,
        },
      },
    })
  }

  it('refreshes the selected team once and ignores aborted team detail and panel responses', async () => {
    const teams = [1, 2, 3].map(id => ({ id, name: 'Team ' + id, role: 'owner', status: 'active' }))
    let finishMembers!: (result: unknown) => void
    let finishDetail!: (result: unknown) => void
    apiClientMock.get.mockImplementation((url: string) => {
      if (url === '/teams') return Promise.resolve({ data: { items: teams } })
      if (url === '/teams/1/members') return new Promise(resolve => { finishMembers = resolve })
      if (url === '/teams/2') return new Promise(resolve => { finishDetail = resolve })
      const id = Number(url.split('/')[2])
      if (url === '/teams/' + id) return Promise.resolve({ data: teams[id - 1] })
      return Promise.resolve({ data: { team_id: id, items: [{ team_id: id }] } })
    })
    const wrapper = mountView()
    await flushPromises()
    const callsFor = (id: number) => apiClientMock.get.mock.calls.filter(([url]) => url.startsWith('/teams/' + id))
    expect(callsFor(1)).toHaveLength(6)
    const first = callsFor(1)[0][1].signal
    expect(callsFor(1).every(([, config]) => config.signal === first)).toBe(true)

    const vm = wrapper.vm as any
    vm.selectedTeamId = 2
    expect(first.aborted).toBe(true)
    vm.selectedTeamId = 3
    expect(callsFor(2)[0][1].signal.aborted).toBe(true)
    await flushPromises()
    finishDetail({ data: teams[1] })
    finishMembers({ data: { items: [{ team_id: 1 }] } })
    await flushPromises()
    expect(callsFor(2)).toHaveLength(1)
    expect(vm.activeTeam.id).toBe(3)
    expect(vm.members).toEqual([{ team_id: 3 }])
    expect(vm.projects).toEqual([{ team_id: 3 }])
    expect(vm.wallet.team_id).toBe(3)
    expect(vm.subscription.team_id).toBe(3)
    expect(appStoreMock.showError).not.toHaveBeenCalled()
    wrapper.unmount()
    expect(callsFor(3)[0][1].signal.aborted).toBe(true)
  })

  it('omits duplicate workspace h1, balances empty description, and disables create button with tooltip when unauthorized', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.find('h1').exists()).toBe(false)
    const desc = wrapper.get('[data-test="empty-workspace-desc"]')
    expect(desc.classes()).toContain('text-balance')
    expect(desc.classes()).toContain('max-w-xl')

    const createBtn = wrapper.get('[data-test="empty-create-team-btn"]')
    expect(createBtn.attributes('disabled')).toBeDefined()
    expect(createBtn.classes()).toContain('bg-gray-200')
    expect(wrapper.get('[data-test="empty-create-team-tooltip"]').text()).toBe('联系管理员分配')
  })

  it('enables create button and opens dialog when user has can_create_team permission', async () => {
    authStoreMock.user = { id: 10, role: 'user', can_create_team: true }
    const wrapper = mountView()
    await flushPromises()

    const createBtn = wrapper.get('[data-test="empty-create-team-btn"]')
    expect(createBtn.attributes('disabled')).toBeUndefined()
    expect(wrapper.find('[data-test="empty-create-team-tooltip"]').exists()).toBe(false)

    await createBtn.trigger('click')
    expect(wrapper.find('[data-test="create-dialog"]').exists()).toBe(true)
  })

  it('allows creating a team workspace without filling in slug', async () => {
    authStoreMock.user = { id: 10, role: 'user', can_create_team: true }
    apiClientMock.post.mockResolvedValueOnce({
      data: {
        id: 33,
        slug: '',
        name: 'No Slug Studio',
        description: '',
        owner_user_id: 10,
        status: 'active',
        role: 'owner',
        created_at: '',
        updated_at: '',
      },
    })
    const wrapper = mountView()
    await flushPromises()

    await wrapper.get('[data-test="empty-create-team-btn"]').trigger('click')
    const inputs = wrapper.findAll('#create-team-form input')
    expect(inputs).toHaveLength(2)
    expect(inputs[0].attributes('required')).toBeDefined()
    expect(inputs[1].attributes('required')).toBeUndefined()

    await inputs[0].setValue('No Slug Studio')
    await wrapper.get('#create-team-form').trigger('submit')
    await flushPromises()

    expect(apiClientMock.post).toHaveBeenCalledWith('/teams', {
      name: 'No Slug Studio',
    })
  })

  it('hides join-by-invite and create-team header buttons once the user belongs to a team', async () => {
    authStoreMock.user = { id: 10, role: 'user', can_create_team: true }
    const ownedTeam = {
      id: 2,
      slug: 'acme',
      name: 'Acme Enterprise',
      description: '',
      owner_user_id: 10,
      status: 'active',
      role: 'owner',
      created_at: '',
      updated_at: '',
    }
    apiClientMock.get.mockImplementation((url: string) => {
      if (url === '/teams') return Promise.resolve({ data: { items: [ownedTeam] } })
      if (url === '/teams/2') return Promise.resolve({ data: ownedTeam })
      return Promise.resolve({ data: { items: [] } })
    })
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).not.toContain(zhTeam.empty.joinBtn)
    expect(wrapper.find('[data-test="header-create-team-btn"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="header-redeem-create-team-btn"]').exists()).toBe(false)
  })
})

describe('TeamInviteJoinView seamless auth handoff and confirmation card', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    clearPendingTeamInviteToken()
    window.history.replaceState(null, '', '/teams/join')
    appStoreMock.publicSettingsLoaded = true
    appStoreMock.cachedPublicSettings = { team_workspace_enabled: true, registration_enabled: true }
    authStoreMock.isAuthenticated = true
  })

  function mountJoinView() {
    const i18n = createI18n({
      legacy: false,
      locale: 'zh',
      messages: { zh: { team: zhTeam, common: { loading: '加载中...' } } },
    })
    return mount(TeamInviteJoinView, {
      global: {
        plugins: [i18n],
        stubs: {
          AppLayout: { template: '<div data-test="app-layout"><slot /></div>' },
          AuthLayout: { template: '<div data-test="auth-layout"><slot /></div>' },
          RouterLink: {
            props: ['to'],
            template: '<a :data-to="JSON.stringify(to)"><slot /></a>',
          },
        },
      },
    })
  }

  it('saves hash token and redirects unauthenticated guests straight to /login without rendering invite content', async () => {
    authStoreMock.isAuthenticated = false
    window.history.replaceState(null, '', '/teams/join#token=guest-token-64')

    const wrapper = mountJoinView()
    await flushPromises()

    expect(wrapper.find('[data-test="app-layout"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="invite-guest-redirecting"]').exists()).toBe(true)
    expect(loadPendingTeamInviteToken()).toBe('guest-token-64')
    expect(window.location.hash).toBe('')
    expect(routerReplaceMock).toHaveBeenCalledWith({
      path: '/login',
      query: { redirect: '/teams/join' },
    })
  })

  it('preserves saved invite token on 401 preview error and shows single-team conflict state when already in another team', async () => {
    savePendingTeamInviteToken('resume-401-token')
    apiClientMock.post.mockRejectedValueOnce({ status: 401, message: 'Unauthorized' })

    mountJoinView()
    await flushPromises()
    expect(loadPendingTeamInviteToken()).toBe('resume-401-token')

    apiClientMock.post.mockResolvedValueOnce({
      data: {
        team_id: 88,
        team_slug: 'other-team',
        team_name: '其他团队',
        role: 'member',
        invite_type: 'link',
        expires_at: '2026-12-20T00:00:00Z',
        already_member: false,
        already_in_other_team: true,
        current_team_name: '我的企业团队',
      },
    })
    const wrapper2 = mountJoinView()
    await flushPromises()
    expect(wrapper2.find('[data-test="invite-already-in-other-team"]').exists()).toBe(true)
    expect(wrapper2.text()).toContain('我的企业团队')
    expect(wrapper2.find('[data-test="confirm-join-btn"]').exists()).toBe(false)
  })

  it('auto-resumes saved invite token after login, renders team details, and redirects to the joined team', async () => {
    savePendingTeamInviteToken('resume-token-64')
    apiClientMock.post
      .mockResolvedValueOnce({
        data: {
          team_id: 99,
          team_slug: 'star-lab',
          team_name: '星海实验室',
          team_description: '核心研发团队公账空间',
          role: 'member',
          invite_type: 'link',
          expires_at: '2026-12-08T12:00:00Z',
          max_uses: 10,
          remaining_uses: 7,
          already_member: false,
        },
      })
      .mockResolvedValueOnce({ data: { id: 99, slug: 'star-lab' } })

    const wrapper = mountJoinView()
    await flushPromises()

    expect(apiClientMock.post).toHaveBeenCalledWith('/teams/invitations/preview', { token: 'resume-token-64' })
    const card = wrapper.get('[data-test="invite-preview-card"]')
    expect(card.text()).toContain('星海实验室')
    expect(card.text()).toContain('核心研发团队公账空间')
    expect(card.text()).toContain('7 / 10')

    await wrapper.get('[data-test="confirm-join-btn"]').trigger('click')
    await flushPromises()

    expect(apiClientMock.post).toHaveBeenCalledWith('/teams/invitations/accept', { token: 'resume-token-64' })
    expect(loadPendingTeamInviteToken()).toBe('')
    expect(routerPushMock).toHaveBeenCalledWith({ path: '/teams', query: { team: '99' } })
  })
})

describe('TeamMembersTab invitation defaults and presets', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    apiClientMock.get.mockResolvedValue({ data: { items: [] } })
  })

  it('defaults to single-use 24h invite link and supports preset seat/expiry selection', async () => {
    apiClientMock.post.mockResolvedValueOnce({
      data: {
        id: 5,
        team_id: 1,
        invite_type: 'link',
        target_email: '',
        role: 'member',
        max_uses: 10,
        used_count: 0,
        status: 'active',
        expires_at: '2026-12-13T00:00:00Z',
        token: 'created-tok-123',
      },
    })
    const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh: { team: zhTeam } } })
    const wrapper = mount(TeamMembersTab, {
      props: {
        team: {
          id: 1,
          slug: 'alpha',
          name: 'Alpha Studio',
          description: '',
          owner_user_id: 10,
          status: 'active',
          role: 'owner',
          created_at: '',
          updated_at: '',
        },
        members: [],
        availableGroups: [],
        writesEnabled: true,
      },
      global: {
        plugins: [i18n],
        stubs: {
          BaseDialog: {
            props: ['show', 'title'],
            template: '<div v-if="show"><slot /><slot name="footer" /></div>',
          },
        },
      },
    })

    await wrapper.get('[data-test="members-invite-btn"]').trigger('click')
    await wrapper.get('[data-test="invite-uses-preset-10"]').trigger('click')
    await wrapper.get('[data-test="invite-expires-preset-168"]').trigger('click')
    await wrapper.get('#team-invite-form').trigger('submit')
    await flushPromises()

    expect(apiClientMock.post).toHaveBeenCalledWith('/teams/1/invitations', expect.objectContaining({
      invite_type: 'link',
      role: 'member',
      max_uses: 10,
      expires_in_hours: 168,
    }))
  })

  it('shows team owner first to regular members and redacts peer financial/limit columns', () => {
    const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh: { team: zhTeam } } })
    const wrapper = mount(TeamMembersTab, {
      props: {
        team: {
          id: 2,
          slug: 'acme',
          name: 'Acme',
          description: '',
          owner_user_id: 10,
          status: 'active',
          role: 'member',
          created_at: '',
          updated_at: '',
        },
        currentUserId: 42,
        members: [
          {
            id: 2,
            team_id: 2,
            user_id: 42,
            email: 'member@example.com',
            username: 'Alice',
            details_redacted: false,
            daily_spent: 1.5,
            monthly_spent: 10,
            role: 'member',
            status: 'active',
            daily_budget_cap: 20,
            monthly_budget_cap: 200,
            alert_threshold_pct: 80,
            concurrency_limit: 5,
            personal_effective_concurrency: 5,
            effective_team_concurrency: 5,
            rpm_limit: 0,
            allowed_group_ids: [],
            allowed_models: [],
            max_api_keys: 10,
            joined_at: '',
            suspended_at: null,
            removed_at: null,
            created_at: '',
            updated_at: '',
          },
          {
            id: 1,
            team_id: 2,
            user_id: 10,
            email: 'owner@example.com',
            username: 'Boss',
            details_redacted: true,
            daily_spent: 0,
            monthly_spent: 0,
            role: 'owner',
            status: 'active',
            daily_budget_cap: 0,
            monthly_budget_cap: 0,
            alert_threshold_pct: 0,
            concurrency_limit: 0,
            rpm_limit: 0,
            allowed_group_ids: [],
            allowed_models: [],
            max_api_keys: 0,
            joined_at: '',
            suspended_at: null,
            removed_at: null,
            created_at: '',
            updated_at: '',
          },
        ],
        availableGroups: [],
        writesEnabled: true,
      },
      global: { plugins: [i18n] },
    })

    const rows = wrapper.findAll('tbody tr')
    expect(rows).toHaveLength(2)
    expect(rows[0].text()).toContain('Boss')
    expect(rows[0].text()).toContain('owner@example.com')
    expect(rows[0].text()).toContain('仅本人/管理员可见')
    expect(rows[1].text()).toContain('Alice')
    expect(rows[1].find('[data-test="member-self-badge"]').exists()).toBe(true)
  })
})

describe('TeamOverviewTab unobtrusive reminders', () => {
  it('does not render an intrusive top reminder banner inside TeamOverviewTab', async () => {
    const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh: { team: zhTeam } } })
    const wrapper = mount(TeamOverviewTab, {
      props: {
        team: {
          id: 2,
          slug: 'acme',
          name: 'Acme',
          description: '',
          owner_user_id: 10,
          status: 'active',
          role: 'owner',
          created_at: '',
          updated_at: '',
        },
        wallet: null,
        members: [],
        currentUserId: 10,
        pendingVoiceRequests: 3,
        availableGroups: [],
        writesEnabled: true,
      },
      global: {
        plugins: [i18n],
        stubs: { 'router-link': { template: '<a><slot /></a>' } },
      },
    })

    expect(wrapper.find('[data-test="overview-pending-voice-reminder"]').exists()).toBe(false)
  })
})
