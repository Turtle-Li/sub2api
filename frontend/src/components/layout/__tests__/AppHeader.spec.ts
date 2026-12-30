import { enableAutoUnmount, flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { useRoute } from 'vue-router'
import { nextTick } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import { __resetUserUiVersionForTest, setUserUiVersion } from '@/composables/useUserUiVersion'
import enCli from '@/i18n/locales/en/fork/cli'
import zhCli from '@/i18n/locales/zh/fork/cli'
import enMembership from '@/i18n/locales/en/fork/membership'
import zhMembership from '@/i18n/locales/zh/fork/membership'
import enRewards from '@/i18n/locales/en/fork/rewards'
import zhRewards from '@/i18n/locales/zh/fork/rewards'
import { tierPalette } from '@/components/membership/tierArt'
import { membershipLevels, type MembershipLevel } from '@/types/membership'
import { useAppStore as useRealAppStore } from '@/stores/app'
import { invalidateRewardChallenge } from '@/utils/rewardChallengeCache'
import AppHeader from '../AppHeader.vue'
import { prefetchRouteTarget } from '@/composables/useRoutePrefetch'

vi.mock('@/composables/useRoutePrefetch', () => ({ prefetchRouteTarget: vi.fn() }))

const { authState, shellState, appState, routeState, rewardsMock } = vi.hoisted(() => ({
  authState: {
    user: {
      id: 1,
      username: '测试用户',
      email: 'member@example.test',
      role: 'user',
      balance: 128.5,
      frozen_balance: 0,
      avatar_url: '',
    },
    isAdmin: false,
    isSimpleMode: false,
    logout: vi.fn(),
    refreshUser: vi.fn().mockResolvedValue(undefined),
  },
  shellState: {
    identity: null as null | { level: MembershipLevel; displayName: string },
  },
  appState: {
    contactInfo: '',
    docUrl: '',
    cachedPublicSettings: null as null | { doc_url: string },
    backendModeEnabled: false,
    toggleMobileSidebar: vi.fn(),
    showSuccess: vi.fn(),
    showError: vi.fn(),
  },
  routeState: {
    name: 'Dashboard',
    path: '/dashboard',
    fullPath: '/dashboard',
    params: {} as Record<string, string>,
    meta: { title: '仪表盘', description: '' } as Record<string, string>,
  },
  rewardsMock: {
    getOverview: vi.fn().mockRejectedValue(new Error('disabled in default test')),
    createChallenge: vi.fn().mockResolvedValue({ challenge_id: 'ch-1', min_delay_ms: 0, expires_in_seconds: 60 }),
    checkin: vi.fn().mockResolvedValue({
      checkin_date: '2026-12-03',
      cycle_day: 4,
      current_streak: 4,
      base_credit: 0.5,
      multiplier_bps: 13000,
      final_credit: 0.65,
      streak_bonus_credit: 0,
      bonus_lottery_tickets: 0,
      bonus_water_drops: 1,
      used_makeup_protection: false,
      balance_capped: false,
      bucket_key: '2026-W49',
      expires_at: '2026-12-13T23:59:59+08:00',
      total_bonus_balance: 2.1,
    }),
  },
}))

vi.mock('@/api/rewards', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/rewards')>()
  return {
    ...actual,
    rewardsAPI: {
      ...actual.rewardsAPI,
      getOverview: rewardsMock.getOverview,
      createChallenge: rewardsMock.createChallenge,
      checkin: rewardsMock.checkin,
    },
  }
})

vi.mock('@/stores', () => ({
  useAppStore: () => appState,
  useAuthStore: () => authState,
  useOnboardingStore: () => ({ replay: vi.fn() }),
}))

vi.mock('@/stores/adminSettings', () => ({
  useAdminSettingsStore: () => ({ customMenuItems: [] }),
}))

vi.mock('vue-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-router')>()
  const { reactive } = await import('vue')
  const route = reactive(routeState)
  return {
    ...actual,
    useRoute: () => route,
    useRouter: () => ({ push: vi.fn() }),
  }
})

vi.mock('@/composables/useShellMembership', async () => {
  const { computed } = await import('vue')
  return { useShellMembership: () => ({ identity: computed(() => shellState.identity) }) }
})

enableAutoUnmount(afterEach)

const makeI18n = (locale: 'zh' | 'en' = 'zh') =>
  createI18n({
    legacy: false,
    locale,
    messages: {
      zh: {
        cli: zhCli,
        membership: zhMembership,
        rewards: zhRewards,
        mediaTools: { menu: '免费工具' },
        common: {
          toggleMenu: '切换菜单',
          userMenu: '用户菜单',
          balance: '余额',
          availableBalance: '可用余额',
          frozenBalance: '冻结金额',
          totalBalance: '总余额',
          contactSupport: '联系客服',
        },
        nav: {
          docs: '文档',
          mediaTools: '媒体工具箱',
          channelStatus: '模型状态',
          modelPlaza: '模型广场',
          profile: '个人资料',
          apiKeys: 'API 密钥',
          github: 'GitHub',
          logout: '退出登录',
        },
        admin: { users: { roles: { user: '用户', admin: '管理员' } } },
        onboarding: { restartTour: '重新引导' },
      },
      en: {
        cli: enCli,
        membership: enMembership,
        rewards: enRewards,
        mediaTools: { menu: 'Free tools' },
        common: {
          toggleMenu: 'Toggle menu',
          userMenu: 'User menu',
          balance: 'Balance',
          availableBalance: 'Available',
          frozenBalance: 'Frozen',
          totalBalance: 'Total',
          contactSupport: 'Contact support',
        },
        nav: {
          docs: 'Docs',
          mediaTools: 'Media tools',
          channelStatus: 'Status',
          modelPlaza: 'Model Plaza',
          profile: 'Profile',
          apiKeys: 'API Keys',
          github: 'GitHub',
          logout: 'Log out',
        },
        admin: { users: { roles: { user: 'User', admin: 'Admin' } } },
        onboarding: { restartTour: 'Restart tour' },
      },
    },
  })

function mountHeader(
  locale: 'zh' | 'en' = 'zh',
  options?: { attachTo?: HTMLElement; enablePlaza?: boolean; publicSettings?: Record<string, unknown> }
) {
  const pinia = createPinia()
  if (options?.enablePlaza || options?.publicSettings) {
    const realAppStore = useRealAppStore(pinia)
    realAppStore.cachedPublicSettings = {
      ...(realAppStore.cachedPublicSettings ?? {}),
      ...(options?.enablePlaza ? { model_plaza_enabled: true, channel_monitor_enabled: true } : {}),
      ...(options?.publicSettings ?? {}),
    } as typeof realAppStore.cachedPublicSettings
  }
  return mount(AppHeader, {
    attachTo: options?.attachTo,
    global: {
      plugins: [pinia, makeI18n(locale)],
      stubs: {
        RouterLink: RouterLinkStub,
        LocaleSwitcher: true,
        SubscriptionProgressMini: true,
        AnnouncementBell: true,
        transition: false,
      },
    },
  })
}

describe('AppHeader subtle member avatar frame & identity pill', () => {
  beforeEach(() => {
    setUserUiVersion('classic')
  })

  afterEach(() => {
    shellState.identity = null
    authState.user.avatar_url = ''
    window.localStorage.clear()
    __resetUserUiVersionForTest()
  })

  it.each(membershipLevels)('renders compact subtle MemberAvatarFrame without LV text or corner badge for Lv.%s', (level) => {
    const fullName = zhMembership.levels[level]
    shellState.identity = { level, displayName: fullName }
    const wrapper = mountHeader()

    const menuBtn = wrapper.find('button[aria-expanded]')
    expect(menuBtn.classes()).toContain('header-user-pill')
    expect(menuBtn.classes()).toContain(`pill-tier-${level}`)
    expect((menuBtn.element as HTMLElement).style.getPropertyValue('--tier-glow')).toBe(tierPalette[level].glow)

    const frame = menuBtn.get('[data-test="member-avatar-frame"]')
    expect(frame.classes()).toContain('maf-xs')
    expect(frame.classes()).toContain('maf-subtle')
    expect(frame.classes()).toContain(`maf-tier-${level}`)
    expect(frame.find('.maf-crest-svg').exists()).toBe(false)
    expect(frame.find('.maf-crown').exists()).toBe(false)
    const avatar = menuBtn.get('[data-test="header-avatar"]')

    if (level >= 1) {
      expect(frame.classes()).toContain('maf-framed')
      expect(frame.find('.maf-subtle-crest').exists()).toBe(true)
      expect(avatar.attributes('data-tier')).toBe(String(level))
    } else {
      expect(frame.classes()).not.toContain('maf-framed')
      expect(frame.find('.maf-subtle-crest').exists()).toBe(false)
      expect(avatar.attributes('data-tier')).toBeUndefined()
    }

    // No intrusive corner badge, no LV tag, and no inline tier chip in the top-right header pill.
    expect(menuBtn.find('[data-test="header-avatar-badge"]').exists()).toBe(false)
    expect(menuBtn.find('[data-badge]').exists()).toBe(false)
    expect(menuBtn.find('[data-test="header-tier-pill"]').exists()).toBe(false)
    expect(menuBtn.text()).not.toContain(`Lv.${level}`)

    const initials = menuBtn.find('[data-test="header-avatar-initials"]')
    expect(initials.exists()).toBe(true)
    expect(initials.text()).toBe('测试')

    expect(menuBtn.text()).toContain('测试用户')
    expect(menuBtn.text()).toContain('用户')

    // Full tier name remains accessible for hover and screen readers.
    const expectedLabel = `当前会员等级：${fullName}（Lv.${level}）`
    expect(menuBtn.attributes('title')).toBe(expectedLabel)
    expect(menuBtn.attributes('aria-label')).toBe(`用户菜单 · ${expectedLabel}`)
  })

  it('opens the dropdown identity card without LV tags or corner badges and links to /membership', async () => {
    shellState.identity = { level: 1, displayName: '白银' }
    const wrapper = mountHeader()

    const menuBtn = wrapper.find('button[aria-expanded]')
    await menuBtn.trigger('click')
    expect(menuBtn.attributes('aria-expanded')).toBe('true')

    const card = wrapper.find('[data-test="membership-shell-card"]')
    expect(card.exists()).toBe(true)
    expect(card.text()).toContain('测试用户')
    expect(card.text()).toContain('member@example.test')
    expect(wrapper.find('[data-test="dropdown-tier-pill"]').text()).toBe('白银')
    expect(card.text()).not.toContain('Lv.1')
    expect(card.find('[data-badge]').exists()).toBe(false)

    const memberLinks = wrapper.findAllComponents(RouterLinkStub).filter((l) => l.props('to') === '/membership')
    expect(memberLinks.length).toBeGreaterThanOrEqual(1)
    expect(wrapper.find('[data-test="dropdown-membership-link"]').text()).toContain('会员中心')
  })

  it('preserves full custom and localized tier titles in hover/screen-reader labels and supports image avatars', () => {
    authState.user.avatar_url = 'https://example.test/avatar.png'
    shellState.identity = { level: 4, displayName: '合伙人' }
    const zhWrapper = mountHeader('zh')
    const zhBtn = zhWrapper.find('button[aria-expanded]')
    const zhFrame = zhBtn.get('[data-test="member-avatar-frame"]')
    expect(zhWrapper.find('img[src="https://example.test/avatar.png"]').exists()).toBe(true)
    expect(zhWrapper.find('[data-test="header-avatar-initials"]').exists()).toBe(false)
    expect(zhFrame.classes()).toContain('maf-framed')
    expect(zhFrame.classes()).toContain('maf-subtle')
    expect((zhFrame.element as HTMLElement).style.getPropertyValue('--tier-glow')).toBe(tierPalette[4].glow)
    expect(zhWrapper.find('[data-test="header-avatar-badge"]').exists()).toBe(false)
    expect(zhBtn.attributes('title')).toBe('当前会员等级：合伙人（Lv.4）')
    expect(zhBtn.attributes('aria-label')).toBe('用户菜单 · 当前会员等级：合伙人（Lv.4）')
    expect(zhBtn.find('[data-test="header-tier-pill"]').exists()).toBe(false)

    shellState.identity = { level: 6, displayName: enMembership.levels[6] }
    const enWrapper = mountHeader('en')
    const enBtn = enWrapper.find('button[aria-expanded]')
    const enFrame = enBtn.get('[data-test="member-avatar-frame"]')
    expect(enFrame.classes()).toContain('maf-tier-6')
    expect(enFrame.classes()).toContain('maf-subtle')
    expect(enFrame.find('.maf-crown').exists()).toBe(false)
    expect(enBtn.attributes('title')).toBe('Membership level: Supreme (Lv.6)')
    expect(enBtn.attributes('aria-label')).toBe('User menu · Membership level: Supreme (Lv.6)')
    expect(enBtn.find('svg[data-badge="6"]').exists()).toBe(false)

    shellState.identity = { level: 0, displayName: zhMembership.levels[0] }
    const l0PhotoWrapper = mountHeader('zh')
    const l0Frame = l0PhotoWrapper.get('[data-test="member-avatar-frame"]')
    expect(l0PhotoWrapper.find('img[src="https://example.test/avatar.png"]').exists()).toBe(true)
    expect(l0Frame.classes()).not.toContain('maf-framed')
  })

  it('keeps a clean neutral header and dropdown when shell identity is absent', async () => {
    const wrapper = mountHeader()
    const menuBtn = wrapper.find('button[aria-expanded]')
    const avatar = menuBtn.get('[data-test="header-avatar"]')

    expect(wrapper.find('[data-test="header-avatar-badge"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="header-tier-pill"]').exists()).toBe(false)
    expect(wrapper.find('[data-badge]').exists()).toBe(false)
    expect(avatar.attributes('data-tier')).toBeUndefined()
    const initials = menuBtn.find('[data-test="header-avatar-initials"]')
    expect(initials.exists()).toBe(true)
    expect(menuBtn.attributes('aria-label')).toBe('用户菜单')
    expect(menuBtn.attributes('title')).toBeUndefined()

    await menuBtn.trigger('click')
    expect(wrapper.find('[data-test="dropdown-tier-pill"]').exists()).toBe(false)
    expect(wrapper.findAllComponents(RouterLinkStub).some((l) => l.props('to') === '/membership')).toBe(false)
  })
})

describe('AppHeader responsive width constraints and keyboard accessibility', () => {
  beforeEach(() => {
    setUserUiVersion('classic')
  })

  afterEach(() => {
    shellState.identity = null
    authState.user.username = '测试用户'
    authState.user.role = 'user'
    authState.user.avatar_url = ''
    appState.docUrl = ''
    routeState.name = 'Dashboard'
    routeState.path = '/dashboard'
    routeState.meta = { title: '仪表盘', description: '' }
    window.localStorage.clear()
    __resetUserUiVersionForTest()
  })

  it('folds top-bar secondary links into the user menu below sm while keeping all actions, touch targets and membership badge accessible for 320px', async () => {
    appState.docUrl = 'https://docs.example.test/guide'
    shellState.identity = { level: 3, displayName: '白金会员' }
    const wrapper = mountHeader('zh', { enablePlaza: true })

    const row = wrapper.get('header > div')
    expect(row.classes()).toContain('min-w-0')

    // Top-bar secondary links stay hidden below sm so 320px keeps menu + bell + locale + subscription + avatar within viewport.
    const topStatus = wrapper.get('[data-test="header-channel-status"]')
    const topPlaza = wrapper.get('[data-test="header-model-plaza"]')
    const topCli = wrapper.get('[data-test="header-ai-cli"]')
    const topDocs = wrapper.get('a[href="https://docs.example.test/guide"]')
    for (const el of [topStatus, topPlaza, topCli, topDocs]) {
      expect(el.classes()).toContain('hidden')
      expect(el.classes()).toContain('sm:flex')
      expect(el.classes()).toContain('whitespace-nowrap')
    }

    // Subtle avatar frame stays intact on the avatar trigger without corner badge clutter.
    const menuBtn = wrapper.get('button[aria-expanded]')
    expect(menuBtn.attributes('aria-haspopup')).toBe('menu')
    expect(menuBtn.find('[data-test="member-avatar-frame"]').classes()).toContain('maf-subtle')
    expect(menuBtn.find('[data-test="header-avatar-badge"]').exists()).toBe(false)

    // Opening the user menu exposes all folded shortcuts on narrow screens with 40px touch height and viewport-bounded dropdown.
    await menuBtn.trigger('click')
    const dropdown = wrapper.get('.dropdown')
    expect(dropdown.classes()).toContain('max-w-[calc(100vw-1rem)]')

    const mobileShortcuts = dropdown.get('[data-test="dropdown-mobile-shortcuts"]')
    expect(mobileShortcuts.classes()).toContain('sm:hidden')

    const statusLink = mobileShortcuts.findAllComponents(RouterLinkStub).find((l) => l.props('to') === '/monitor')
    const plazaLink = mobileShortcuts.findAllComponents(RouterLinkStub).find((l) => {
      const to = l.props('to') as { path?: string }
      return to?.path === '/model-plaza'
    })
    const cliLink = mobileShortcuts.findAllComponents(RouterLinkStub).find((l) => l.props('to') === '/settings/cli')
    const docsLink = mobileShortcuts.get('[data-test="dropdown-docs-link"]')

    expect(statusLink?.exists()).toBe(true)
    expect(statusLink?.classes()).toContain('min-h-[40px]')
    expect(plazaLink?.exists()).toBe(true)
    expect(plazaLink?.classes()).toContain('min-h-[40px]')
    expect(cliLink?.exists()).toBe(true)
    expect(cliLink?.classes()).toContain('min-h-[40px]')
    expect(docsLink.attributes('href')).toBe('https://docs.example.test/guide')
    expect(docsLink.classes()).toContain('min-h-[40px]')
  })

  it('truncates long desktop title/description and bounds right-side labels to prevent 1280px English admin overflow while preserving 1400px+ layout', () => {
    appState.docUrl = 'https://docs.example.test/guide'
    authState.user.username = 'VeryLongAdminAccountName@example.test'
    authState.user.role = 'admin'
    routeState.name = 'AdminImageModels'
    routeState.path = '/admin/image-models'
    routeState.meta = {
      title: 'Image and video management',
      description: 'Manage image and video workspace models using existing permissions and billing.',
    }

    const wrapper = mountHeader('en', { enablePlaza: true })

    // Left title container must shrink/truncate instead of forcing shrink-0 overflow at 1280px with expanded sidebar.
    const leftGroup = wrapper.get('header > div > div:first-child')
    expect(leftGroup.classes()).toContain('min-w-0')
    expect(leftGroup.classes()).toContain('flex-1')
    expect(leftGroup.classes()).not.toContain('shrink-0')

    const heading = wrapper.get('h1')
    const description = wrapper.get('header p')
    expect(heading.classes()).toContain('truncate')
    expect(heading.attributes('title')).toBe('Image and video management')
    expect(description.classes()).toContain('truncate')
    expect(description.attributes('title')).toBe(
      'Manage image and video workspace models using existing permissions and billing.'
    )

    // Secondary nav labels collapse to icon-only with accessible title/aria-label across sm/md/lg/xl (640px..1399px), restoring labels at 1400px+.
    for (const selector of [
      '[data-test="header-channel-status"]',
      '[data-test="header-model-plaza"]',
      '[data-test="header-ai-cli"]',
      'a[href="https://docs.example.test/guide"]',
    ]) {
      const el = wrapper.get(selector)
      expect(el.attributes('title')).toBeTruthy()
      expect(el.attributes('aria-label')).toBeTruthy()
      const labelSpan = el.get('span')
      expect(labelSpan.classes()).toContain('hidden')
      expect(labelSpan.classes()).not.toContain('sm:inline')
      expect(labelSpan.classes()).toContain('min-[1400px]:inline')
    }

    // Username and role labels stay bounded and truncated across 768px (md), 1280px (xl), and 1400px+.
    const nameBlock = wrapper.get('button[aria-expanded] .md\\:block')
    expect(nameBlock.classes()).toContain('min-w-0')
    for (const selector of ['[data-test="header-username"]', '[data-test="header-user-role"]']) {
      const line = nameBlock.get(selector)
      expect(line.classes()).toContain('truncate')
      expect(line.classes()).toContain('max-w-[6rem]')
      expect(line.classes()).toContain('xl:max-w-[7.5rem]')
      expect(line.classes()).toContain('min-[1400px]:max-w-[10rem]')
    }
  })

  it('closes the user dropdown on Escape and restores keyboard focus to the trigger button', async () => {
    const wrapper = mount(AppHeader, {
      attachTo: document.body,
      global: {
        plugins: [createPinia(), makeI18n('zh')],
        stubs: {
          RouterLink: RouterLinkStub,
          LocaleSwitcher: true,
          SubscriptionProgressMini: true,
          AnnouncementBell: true,
          transition: { props: ['name'], template: '<slot />' },
        },
      },
    })

    const menuBtn = wrapper.get('button[aria-expanded]')
    await menuBtn.trigger('click')
    expect(menuBtn.attributes('aria-expanded')).toBe('true')
    expect(wrapper.find('.dropdown').exists()).toBe(true)

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await wrapper.vm.$nextTick()

    expect(menuBtn.attributes('aria-expanded')).toBe('false')
    expect(wrapper.find('.dropdown').exists()).toBe(false)
    expect(document.activeElement).toBe(menuBtn.element)
  })
})

describe('AppHeader dropdown quick check-in', () => {
  function readyHeader() {
    rewardsMock.getOverview.mockResolvedValue({
      enabled: true,
      checkin_enabled: true,
      eligibility: { eligible: true },
      checkin: { checked_in_today: false, current_streak: 1 },
      captcha: { required: false },
    })
    return mountHeader('zh')
  }

  afterEach(() => {
    invalidateRewardChallenge()
    sessionStorage.clear()
    authState.isSimpleMode = false
    appState.backendModeEnabled = false
    rewardsMock.getOverview.mockReset().mockRejectedValue(new Error('disabled in default test'))
    rewardsMock.createChallenge.mockClear()
    rewardsMock.checkin.mockClear()
    appState.showSuccess.mockClear()
    appState.showError.mockClear()
  })

  it('reuses one pending challenge for hover, focus, dropdown open and immediate check-in', async () => {
    let finish!: (value: unknown) => void
    rewardsMock.createChallenge.mockReturnValueOnce(new Promise((resolve) => { finish = resolve }))
    const wrapper = readyHeader()
    const menu = wrapper.get('button[aria-expanded]')
    await menu.trigger('mouseenter')
    await flushPromises()
    expect(rewardsMock.createChallenge).toHaveBeenCalledWith('checkin')
    await menu.trigger('focus')
    await menu.trigger('click')
    await wrapper.get('[data-test="dropdown-quick-checkin-btn"]').trigger('click')
    expect(rewardsMock.createChallenge).toHaveBeenCalledTimes(1)
    expect(rewardsMock.checkin).not.toHaveBeenCalled()
    finish({ challenge_id: 'hover', min_delay_ms: 0, expires_in_seconds: 60 })
    await flushPromises()
    expect(rewardsMock.checkin).toHaveBeenCalledWith({ challenge_id: 'hover' })
    expect(rewardsMock.createChallenge).toHaveBeenCalledTimes(1)
  })

  it.each(['INVALID_CHALLENGE', 'RATE_LIMITED'])('handles quick check-in rejection %s', async (reason) => {
    rewardsMock.checkin.mockRejectedValueOnce({ reason, message: 'rejected' })
    const wrapper = readyHeader()
    await wrapper.get('button[aria-expanded]').trigger('click')
    await flushPromises()
    if (reason === 'INVALID_CHALLENGE') {
      rewardsMock.createChallenge.mockResolvedValueOnce({ challenge_id: 'fresh', min_delay_ms: 0, expires_in_seconds: 60 })
    }
    const button = wrapper.get('[data-test="dropdown-quick-checkin-btn"]')
    await button.trigger('click')
    await flushPromises()
    if (reason === 'INVALID_CHALLENGE') {
      expect(rewardsMock.checkin).toHaveBeenCalledTimes(2)
      expect(rewardsMock.checkin).toHaveBeenLastCalledWith({ challenge_id: 'fresh' })
      expect(rewardsMock.createChallenge).toHaveBeenCalledTimes(2)
      expect(appState.showError).not.toHaveBeenCalled()
      expect(appState.showSuccess).toHaveBeenCalledOnce()
    } else {
      expect(rewardsMock.checkin).toHaveBeenCalledOnce()
      expect(rewardsMock.createChallenge).toHaveBeenCalledOnce()
      expect(appState.showError).toHaveBeenCalledWith('rejected')
      expect(button.attributes('disabled')).toBeUndefined()
    }
  })

  it('reserves the quick check-in slot with a spinner while cold-loading so the dropdown height never jumps', async () => {
    sessionStorage.clear()
    let resolveOverview!: (v: unknown) => void
    rewardsMock.getOverview.mockReturnValueOnce(new Promise((r) => { resolveOverview = r }))

    const wrapper = mountHeader('zh')
    await wrapper.get('button[aria-expanded]').trigger('click')

    // Immediately reserves the strip with an inline loading spinner before API resolves
    const row = wrapper.get('[data-test="dropdown-quick-checkin"]')
    expect(row.find('[data-test="dropdown-quick-checkin-loading"]').exists()).toBe(true)
    expect(row.text()).toContain('每日签到')

    resolveOverview({
      enabled: true,
      checkin_enabled: true,
      eligibility: { eligible: true, reason: '', current_recharged: 200, min_total_recharged: 50, current_level: 1, min_membership_level: 1, match_mode: 'or' },
      checkin: { today_date: '2026-12-03', checked_in_today: false, cycle_day: 2, cycle_days: 7, current_streak: 2, longest_streak: 2, total_checkins: 2, reward_mode: 'random_range', estimated_min_credit: 0.21, estimated_max_credit: 0.525, streak_bonus_credit: 0.4, streak_bonus_lottery_tickets: 1, daily_water_drops: 1, recent_records: [] },
      captcha: { required: false, provider_configured: false },
    })
    await flushPromises()

    expect(row.find('[data-test="dropdown-quick-checkin-loading"]').exists()).toBe(false)
    expect(row.find('[data-test="dropdown-quick-checkin-btn"]').exists()).toBe(true)
  })

  it('loads status on dropdown open and performs one-click check-in directly inside the user menu', async () => {
    rewardsMock.getOverview.mockClear()
    rewardsMock.getOverview.mockResolvedValue({
      enabled: true,
      checkin_enabled: true,
      lottery_enabled: true,
      farm_enabled: true,
      minigames_enabled: true,
      timezone: 'Asia/Shanghai',
      eligibility: {
        eligible: true,
        reason: '',
        current_recharged: 500,
        min_total_recharged: 50,
        current_level: 2,
        min_membership_level: 1,
        match_mode: 'or',
      },
      membership: {
        level: 2,
        display_name: '黄金',
        multiplier_bps: 13000,
        multiplier_percent: 130,
        unlocked_plots: 6,
        monthly_makeup_limit: 1,
        monthly_makeup_used: 0,
      },
      bonus_balance: {
        total_remaining: 1.45,
        max_active_limit: 15,
        expire_weeks_after_bucket: 1,
        current_bucket_key: '2026-W49',
        current_bucket_expires_at: '2026-12-13T23:59:59+08:00',
        active_buckets: [],
      },
      checkin: {
        today_date: '2026-12-03',
        checked_in_today: false,
        cycle_day: 3,
        cycle_days: 7,
        current_streak: 3,
        longest_streak: 7,
        total_checkins: 18,
        reward_mode: 'random_range',
        estimated_min_credit: 0.39,
        estimated_max_credit: 1.3,
        streak_bonus_credit: 1,
        streak_bonus_lottery_tickets: 1,
        daily_water_drops: 1,
        recent_records: [],
      },
      wallet: { lottery_tickets: 1, farm_coins: 120, water_drops: 2, rare_seeds: {} },
      captcha: { required: false, provider_configured: false },
      minigame_daily_claimed: false,
    })

    const wrapper = mountHeader('zh')
    // Must not call overview before dropdown opens.
    expect(rewardsMock.getOverview).not.toHaveBeenCalled()

    await wrapper.get('button[aria-expanded]').trigger('click')
    await flushPromises()

    expect(rewardsMock.getOverview).toHaveBeenCalledTimes(1)
    const row = wrapper.get('[data-test="dropdown-quick-checkin"]')
    expect(row.text()).toContain('每日签到')
    expect(row.text()).toContain('连签 3 天')

    const btn = row.get('[data-test="dropdown-quick-checkin-btn"]')
    expect(btn.text()).toContain('签到')

    await btn.trigger('click')
    await flushPromises()

    expect(rewardsMock.checkin).toHaveBeenCalledWith({ challenge_id: 'ch-1' })
    expect(row.text()).toContain('今日已签')
    expect(row.text()).toContain('+$0.65')
    expect(row.find('[data-test="dropdown-quick-checkin-btn"]').exists()).toBe(false)
    expect(row.find('[data-test="dropdown-quick-checkin-link"]').exists()).toBe(true)
    expect(appState.showSuccess).toHaveBeenCalledTimes(1)
  })

  it('hides the quick check-in strip when check-in is disabled or in simple mode', async () => {
    rewardsMock.getOverview.mockResolvedValue({
      enabled: true,
      checkin_enabled: false,
    })
    const wrapper = mountHeader('zh')
    await wrapper.get('button[aria-expanded]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-test="dropdown-quick-checkin"]').exists()).toBe(false)

    authState.isSimpleMode = true
    const simpleWrapper = mountHeader('zh')
    await simpleWrapper.get('button[aria-expanded]').trigger('click')
    await flushPromises()
    expect(simpleWrapper.find('[data-test="dropdown-quick-checkin"]').exists()).toBe(false)
  })

  it('renders a compact direct CLI button in the top-right studio header utility bar', async () => {
    window.localStorage.clear()
    __resetUserUiVersionForTest()
    try {
      routeState.path = '/dashboard'
      const wrapper = mountHeader('zh')
      const rightCluster = wrapper.get('[data-test="studio-header-right"]')
      const cliLink = rightCluster.getComponent(RouterLinkStub)
      expect(cliLink.attributes('data-test')).toBe('header-ai-cli')
      expect(cliLink.props('to')).toBe('/settings/cli')
      expect(cliLink.text().trim()).toBe('CLI')
      expect(cliLink.text()).not.toContain('接入')
      expect(cliLink.attributes('title')).toBe('CLI 一键配置')
      expect(cliLink.classes()).not.toContain('is-active')

      routeState.path = '/settings/cli'
      const activeWrapper = mountHeader('en')
      const activeCliLink = activeWrapper.get('[data-test="studio-header-right"] [data-test="header-ai-cli"]')
      expect(activeCliLink.text().trim()).toBe('CLI')
      expect(activeCliLink.text()).not.toContain('Connect')
      expect(activeCliLink.attributes('title')).toBe('AI CLI Setup')
      expect(activeCliLink.classes()).toContain('is-active')
    } finally {
      window.localStorage.clear()
      __resetUserUiVersionForTest()
      routeState.path = '/dashboard'
    }
  })

  it('groups workspace, studios and models while keeping Library a direct link', async () => {
    window.localStorage.clear()
    __resetUserUiVersionForTest()
    try {
      routeState.path = '/model-plaza'
      const wrapper = mountHeader('zh', {
        enablePlaza: true,
        publicSettings: {
          team_workspace_enabled: true, video_studio_enabled: true,
          creative_canvas_enabled: true, playground_enabled: true,
        },
      })
      expect(wrapper.get('header').classes()).toContain('z-40')
      const overview = wrapper.get('[data-test="top-nav-overview"]')
      await overview.trigger('mouseenter')
      expect(overview.findAllComponents(RouterLinkStub).map(link => link.props('to')))
        .toEqual(['/dashboard', '/dashboard', '/teams', '/assets'])
      expect(overview.text()).toContain('角色卡 · 声纹 · 三视图 · 数字人底片')

      const topNav = wrapper.get('.us-top-nav')
      const tabKeys = topNav.findAll('[data-test^="top-nav-"]').map((el) => el.attributes('data-test'))
      expect(tabKeys).toEqual([
        'top-nav-overview',
        'top-nav-studio',
        'top-nav-library',
        'top-nav-models',
        'top-nav-developer',
        'top-nav-usage',
        'top-nav-billing',
      ])

      const libraryTab = wrapper.get('[data-test="top-nav-library"]')
      expect(libraryTab.get('.us-top-nav-item').text()).toContain('灵感广场')
      expect(libraryTab.get('.us-top-nav-item').text()).toContain('NEW')
      expect(libraryTab.getComponent(RouterLinkStub).props('to')).toBe('/gallery')
      await libraryTab.trigger('mouseenter')
      expect(
        libraryTab.findAllComponents(RouterLinkStub).map((link) => link.props('to')),
      ).toEqual(['/gallery', '/gallery', '/library'])
      expect(libraryTab.text()).toContain('作品画廊')
      expect(libraryTab.text()).toContain('实测与 Skill 库')

      const modelsTab = wrapper.get('[data-test="top-nav-models"]')
      await modelsTab.trigger('focusin')
      const modelsMainLink = modelsTab.get('.us-top-nav-item')
      expect(modelsMainLink.text()).toContain('模型广场')
      expect(modelsMainLink.classes()).toContain('is-active')
      const modelsSubItems = modelsTab.findAll('.us-top-submenu-item').map((el) => el.text())
      expect(modelsSubItems.some((txt) => txt.includes('模型广场'))).toBe(true)
      expect(modelsSubItems.some((txt) => txt.includes('模型状态'))).toBe(true)
      expect(modelsSubItems.some((txt) => txt.includes('模型调试台') || txt.includes('AI 实验室'))).toBe(false)
      expect(modelsTab.findAllComponents(RouterLinkStub)[1].props('to')).toEqual({
        path: '/model-plaza', query: { embedded: '1' },
      })

      const studio = wrapper.get('[data-test="top-nav-studio"]')
      await studio.trigger('mouseenter')
      expect(studio.findAll('.us-top-submenu-group').map(group => group.get('h3').text()))
        .toEqual(['核心创作', '效率工具'])
      expect(studio.findAll('.us-top-submenu-item').map(link => link.get('.truncate').text()))
        .toEqual(['生图工作台', '视频工作台 / 数字人', '音频工坊', '无限创意画布', '媒体工具箱', '视频拆解复刻', 'AI 实验室'])
      const studioSubText = wrapper.get('[data-test="top-nav-studio"] .us-top-submenu').text()
      expect(studioSubText).toContain('媒体工具箱')
      expect(studioSubText).not.toContain('模型广场')
      expect(wrapper.get('[data-test="top-nav-studio"] .us-top-nav-item').classes()).not.toContain('is-active')

      expect(studio.find('.us-top-submenu-shortcut').exists()).toBe(false)
      const videoLink = studio.findAllComponents(RouterLinkStub).find(link => link.props('to') === '/video-studio')!
      await videoLink.trigger('click')
      expect(studio.find('.us-top-submenu').exists()).toBe(false)

      await wrapper.get('[data-test="top-nav-developer"]').trigger('mouseenter')
      const devSubText = wrapper.get('[data-test="top-nav-developer"] .us-top-submenu').text()
      expect(devSubText).not.toContain('模型健康状态')
      expect(devSubText).not.toContain('模型状态')

      // Visiting /monitor activates top-nav-models instead of top-nav-developer
      routeState.path = '/monitor'
      const monitorWrapper = mountHeader('zh', { enablePlaza: true })
      expect(monitorWrapper.get('[data-test="top-nav-models"] .us-top-nav-item').classes()).toContain('is-active')
      expect(monitorWrapper.get('[data-test="top-nav-developer"] .us-top-nav-item').classes()).not.toContain('is-active')

      // When only channel monitor is enabled, renders direct Model Status link without submenu
      const statusOnlyWrapper = mountHeader('zh', {
        publicSettings: { model_plaza_enabled: false, channel_monitor_enabled: true },
      })
      const statusOnlyTab = statusOnlyWrapper.get('[data-test="top-nav-models"]')
      expect(statusOnlyTab.get('.us-top-nav-item').text()).toContain('模型状态')
      await statusOnlyTab.trigger('mouseenter')
      expect(statusOnlyTab.find('.us-top-submenu').exists()).toBe(false)

      // When both are disabled, hides top-nav-models cleanly
      const hiddenWrapper = mountHeader('zh', {
        publicSettings: { model_plaza_enabled: false, channel_monitor_enabled: false },
      })
      expect(hiddenWrapper.find('[data-test="top-nav-models"]').exists()).toBe(false)
    } finally {
      window.localStorage.clear()
      __resetUserUiVersionForTest()
      routeState.path = '/dashboard'
    }
  })
})

describe('top navigation interactions', () => {
  beforeEach(() => {
    setUserUiVersion('next')
    vi.useFakeTimers()
    vi.mocked(prefetchRouteTarget).mockClear()
  })
  afterEach(() => {
    vi.useRealTimers()
    appState.cachedPublicSettings = null
    routeState.fullPath = '/dashboard'
    appState.docUrl = ''
    routeState.path = '/dashboard'
    localStorage.clear()
    __resetUserUiVersionForTest()
  })

  it('sanitizes both configured and fallback documentation links', () => {
    appState.docUrl = 'javascript:alert(1)'
    expect(mountHeader().find('[data-test="header-docs-link"]').exists()).toBe(false)
    appState.cachedPublicSettings = { doc_url: 'https://docs.example.test/start' }
    expect(mountHeader().get('[data-test="header-docs-link"]').attributes('href')).toBe('https://docs.example.test/start')
    appState.cachedPublicSettings = { doc_url: 'javascript:alert(1)' }
    expect(mountHeader().find('[data-test="header-docs-link"]').exists()).toBe(false)
  })

  it('closes on query-only navigation and cancels pending prefetch on unmount', async () => {
    const wrapper = mountHeader()
    const studio = wrapper.get('[data-test="top-nav-studio"]')
    await studio.trigger('mouseenter')
    expect(studio.find('.us-top-submenu').exists()).toBe(true)
    Object.assign(useRoute(), { fullPath: '/dashboard?tab=2' })
    await nextTick()
    expect(studio.find('.us-top-submenu').exists()).toBe(false)
    await studio.get('.us-top-nav-item').trigger('focus')
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(60)
    expect(prefetchRouteTarget).not.toHaveBeenCalled()
  })

  it('debounces intent, cancels stale hover and closes via Escape, click or delayed leave', async () => {
    routeState.path = '/video-breakdown'
    const wrapper = mountHeader('en')
    const studio = wrapper.get('[data-test="top-nav-studio"]')
    const trigger = studio.get('.us-top-nav-item')
    expect(trigger.classes()).toContain('is-active')
    await studio.trigger('mouseenter')
    await trigger.trigger('mouseenter')
    expect(studio.text()).toContain('Creator Tools')
    expect(studio.text()).not.toContain('Digital Human')
    await vi.advanceTimersByTimeAsync(59)
    expect(prefetchRouteTarget).not.toHaveBeenCalled()
    const tools = studio.findAll('.us-top-submenu-item')[1]
    await tools.trigger('focus')
    await vi.advanceTimersByTimeAsync(60)
    expect(prefetchRouteTarget).toHaveBeenCalledOnce()
    expect(prefetchRouteTarget).toHaveBeenCalledWith(expect.anything(), '/media-tools')
    await studio.trigger('mouseleave')
    await vi.advanceTimersByTimeAsync(119)
    expect(studio.find('.us-top-submenu').exists()).toBe(true)
    await vi.advanceTimersByTimeAsync(1)
    expect(studio.find('.us-top-submenu').exists()).toBe(false)
    await studio.trigger('focusin')
    await studio.trigger('keydown', { key: 'Escape' })
    expect(trigger.attributes('aria-expanded')).toBe('false')
    await studio.trigger('mouseenter')
    await studio.get('.us-top-submenu-item').trigger('click')
    expect(studio.find('.us-top-submenu').exists()).toBe(false)
    await studio.trigger('mouseenter')
    await trigger.trigger('click')
    expect(studio.find('.us-top-submenu').exists()).toBe(false)
  })

  it('places AI Lab under Studios creator tools and selects assets under Workspace', async () => {
    routeState.path = '/playground'
    const wrapper = mountHeader('zh', { publicSettings: { playground_enabled: true, channel_monitor_enabled: false } })
    expect(wrapper.find('[data-test="top-nav-models"]').exists()).toBe(false)
    const studio = wrapper.get('[data-test="top-nav-studio"]')
    expect(studio.get('.us-top-nav-item').classes()).toContain('is-active')
    await studio.trigger('mouseenter')
    const labLink = studio.findAllComponents(RouterLinkStub).find(link => link.props('to') === '/playground')
    expect(labLink).toBeDefined()
    expect(labLink!.text()).toContain('AI 实验室')
    routeState.path = '/assets'
    const assets = mountHeader('zh')
    expect(assets.get('[data-test="top-nav-overview"] .us-top-nav-item').classes()).toContain('is-active')
    setUserUiVersion('classic')
    expect(mountHeader().get('header').classes()).toContain('z-40')
  })
})
