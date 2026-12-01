import { enableAutoUnmount, mount, RouterLinkStub } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import enMembership from '@/i18n/locales/en/membership'
import zhMembership from '@/i18n/locales/zh/membership'
import { tierPalette } from '@/components/membership/tierArt'
import { membershipLevels, type MembershipLevel } from '@/types/membership'
import { useAppStore as useRealAppStore } from '@/stores/app'
import AppHeader from '../AppHeader.vue'

const { authState, shellState, appState, routeState } = vi.hoisted(() => ({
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
  },
  shellState: {
    identity: null as null | { level: MembershipLevel; displayName: string },
  },
  appState: {
    contactInfo: '',
    docUrl: '',
    cachedPublicSettings: null,
    toggleMobileSidebar: vi.fn(),
  },
  routeState: {
    name: 'Dashboard',
    path: '/dashboard',
    params: {} as Record<string, string>,
    meta: { title: '仪表盘', description: '' } as Record<string, string>,
  },
}))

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
  return {
    ...actual,
    useRoute: () => routeState,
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
        membership: zhMembership,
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
        membership: enMembership,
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

function mountHeader(locale: 'zh' | 'en' = 'zh', options?: { attachTo?: HTMLElement; enablePlaza?: boolean }) {
  const pinia = createPinia()
  if (options?.enablePlaza) {
    const realAppStore = useRealAppStore(pinia)
    realAppStore.cachedPublicSettings = {
      ...(realAppStore.cachedPublicSettings ?? {}),
      model_plaza_enabled: true,
      channel_monitor_enabled: true,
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

describe('AppHeader avatar-edge membership emblem', () => {
  afterEach(() => {
    shellState.identity = null
    authState.user.avatar_url = ''
  })

  it.each(membershipLevels)('reuses MembershipBadge for Lv.%s at the avatar edge without text pill or outer frame, and applies inset edge only for Lv.1+', (level) => {
    const fullName = zhMembership.levels[level]
    shellState.identity = { level, displayName: fullName }
    const wrapper = mountHeader()

    expect(wrapper.find('.header-tier-line').exists()).toBe(false)
    expect(wrapper.find('.header-avatar-tier').exists()).toBe(false)
    expect(wrapper.find('[data-test="header-tier-pill"]').exists()).toBe(false)
    expect(wrapper.find('.tier-pill').exists()).toBe(false)

    const menuBtn = wrapper.find('button[aria-expanded]')
    const avatar = menuBtn.get('[data-test="header-avatar"]')
    expect(avatar.classes()).toContain('h-8')
    expect(avatar.classes()).toContain('w-8')
    expect(avatar.classes()).toContain('rounded-xl')
    expect(avatar.classes()).toContain('overflow-hidden')
    expect(avatar.classes()).toContain('shadow-sm')

    if (level >= 1) {
      expect(avatar.classes()).toContain('header-avatar-inset')
      expect(avatar.attributes('data-tier')).toBe(String(level))
      expect((avatar.element as HTMLElement).style.getPropertyValue('--tier-glow')).toBe(tierPalette[level].glow)
      expect((avatar.element as HTMLElement).style.getPropertyValue('--tier-core')).toBe(tierPalette[level].core)
    } else {
      expect(avatar.classes()).not.toContain('header-avatar-inset')
      expect(avatar.attributes('data-tier')).toBeUndefined()
      expect(avatar.attributes('style')).toBeUndefined()
    }

    const badge = menuBtn.get(`svg[data-test="header-avatar-badge"][data-badge="${level}"]`)
    expect(badge.attributes('aria-hidden')).toBe('true')
    expect(badge.classes()).toContain('pointer-events-none')

    // Transparent emblem with no solid backing disc, border/ring, or drop shadow.
    const badgeClasses = badge.classes()
    expect(badgeClasses.some((c) => /(?:^|:)bg-(?!transparent$)/.test(c))).toBe(false)
    expect(badgeClasses.some((c) => /(?:^|:)(?:rounded|ring|border|outline|shadow|drop-shadow|backdrop)-?/.test(c))).toBe(false)

    expect(badgeClasses).toContain('absolute')
    expect(badgeClasses).toContain('-bottom-[4.5px]')
    expect(badgeClasses).toContain('-right-0.5')

    const initials = menuBtn.find('[data-test="header-avatar-initials"]')
    expect(initials.exists()).toBe(true)
    expect(initials.text()).toBe('测试')
    expect(initials.classes()).toEqual([])
    expect(initials.element.parentElement).toBe(avatar.element)
    expect(badge.element.previousElementSibling).toBe(avatar.element)
    expect(badge.element.parentElement?.classList.contains('relative')).toBe(true)
    expect(badge.element.closest('.md\\:block')).toBeNull()

    // Visible trigger text stays strictly baseline username + role (no tier words).
    expect(menuBtn.text()).not.toContain(fullName)
    expect(menuBtn.text()).toContain('测试用户')
    expect(menuBtn.text()).toContain('用户')

    // Full tier name remains accessible for hover and screen readers.
    const expectedLabel = `当前会员等级：${fullName}（Lv.${level}）`
    expect(menuBtn.attributes('title')).toBe(expectedLabel)
    expect(menuBtn.attributes('aria-label')).toBe(`用户菜单 · ${expectedLabel}`)
  })

  it('does not steal menu clicks on the badge, omits tier text in dropdown header, and keeps plain /membership entry', async () => {
    shellState.identity = { level: 1, displayName: '白银会员' }
    const wrapper = mountHeader()

    const menuBtn = wrapper.find('button[aria-expanded]')
    const badgeWrap = wrapper.find('[data-test="header-avatar-badge"]')
    expect(badgeWrap.find('a, button').exists()).toBe(false)

    await badgeWrap.trigger('click')
    expect(menuBtn.attributes('aria-expanded')).toBe('true')
    expect(wrapper.find('[data-test="membership-shell-card"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="dropdown-tier-pill"]').exists()).toBe(false)

    const dropdown = wrapper.find('.dropdown')
    expect(dropdown.exists()).toBe(true)
    const userInfo = dropdown.find('.border-b')
    expect(userInfo.text()).toContain('测试用户')
    expect(userInfo.text()).toContain('member@example.test')
    expect(userInfo.text()).not.toContain('白银')

    const memberLink = wrapper.findAllComponents(RouterLinkStub).find((l) => l.props('to') === '/membership')
    expect(memberLink?.exists()).toBe(true)
    expect(memberLink?.text()).toContain('会员中心')
  })

  it('preserves full custom and localized tier titles in hover/screen-reader labels and supports image avatars', () => {
    authState.user.avatar_url = 'https://example.test/avatar.png'
    shellState.identity = { level: 4, displayName: '合伙人' }
    const zhWrapper = mountHeader('zh')
    const zhBtn = zhWrapper.find('button[aria-expanded]')
    const zhAvatar = zhBtn.get('[data-test="header-avatar"]')
    expect(zhWrapper.find('img[src="https://example.test/avatar.png"]').exists()).toBe(true)
    expect(zhWrapper.find('[data-test="header-avatar-initials"]').exists()).toBe(false)
    expect(zhAvatar.classes()).toContain('header-avatar-inset')
    expect((zhAvatar.element as HTMLElement).style.getPropertyValue('--tier-glow')).toBe(tierPalette[4].glow)
    expect(zhWrapper.find('[data-test="header-avatar-badge"]').exists()).toBe(true)
    expect(zhBtn.attributes('title')).toBe('当前会员等级：合伙人（Lv.4）')
    expect(zhBtn.attributes('aria-label')).toBe('用户菜单 · 当前会员等级：合伙人（Lv.4）')
    expect(zhBtn.text()).not.toContain('合伙人')

    shellState.identity = { level: 6, displayName: enMembership.levels[6] }
    const enWrapper = mountHeader('en')
    const enBtn = enWrapper.find('button[aria-expanded]')
    const enAvatar = enBtn.get('[data-test="header-avatar"]')
    expect(enAvatar.classes()).toContain('header-avatar-inset')
    expect((enAvatar.element as HTMLElement).style.getPropertyValue('--tier-glow')).toBe(tierPalette[6].glow)
    expect(enBtn.attributes('title')).toBe('Membership level: King (Lv.6)')
    expect(enBtn.attributes('aria-label')).toBe('User menu · Membership level: King (Lv.6)')
    expect(enBtn.find('svg[data-badge="6"]').exists()).toBe(true)

    // Normal tier photo avatar also stays free of the inset edge.
    shellState.identity = { level: 0, displayName: zhMembership.levels[0] }
    const l0PhotoWrapper = mountHeader('zh')
    const l0PhotoAvatar = l0PhotoWrapper.get('[data-test="header-avatar"]')
    expect(l0PhotoWrapper.find('img[src="https://example.test/avatar.png"]').exists()).toBe(true)
    expect(l0PhotoAvatar.classes()).not.toContain('header-avatar-inset')
    expect(l0PhotoAvatar.attributes('style')).toBeUndefined()
  })

  it('keeps a completely neutral header and dropdown when shell identity is absent (failure or admin routes)', async () => {
    const wrapper = mountHeader()
    const menuBtn = wrapper.find('button[aria-expanded]')
    const avatar = menuBtn.get('[data-test="header-avatar"]')

    expect(wrapper.find('[data-test="header-avatar-badge"]').exists()).toBe(false)
    expect(wrapper.find('[data-badge]').exists()).toBe(false)
    expect(avatar.classes()).not.toContain('header-avatar-inset')
    expect(avatar.attributes('data-tier')).toBeUndefined()
    expect(avatar.classes()).toContain('shadow-sm')
    expect(avatar.attributes('style')).toBeUndefined()
    const initials = menuBtn.find('[data-test="header-avatar-initials"]')
    expect(initials.exists()).toBe(true)
    expect(initials.classes()).toEqual([])
    expect(menuBtn.attributes('aria-label')).toBe('用户菜单')
    expect(menuBtn.attributes('title')).toBeUndefined()

    await menuBtn.trigger('click')
    expect(wrapper.find('[data-test="dropdown-tier-pill"]').exists()).toBe(false)
    expect(wrapper.findAllComponents(RouterLinkStub).some((l) => l.props('to') === '/membership')).toBe(false)
  })
})

describe('AppHeader responsive width constraints and keyboard accessibility', () => {
  afterEach(() => {
    shellState.identity = null
    authState.user.username = '测试用户'
    authState.user.role = 'user'
    authState.user.avatar_url = ''
    appState.docUrl = ''
    routeState.name = 'Dashboard'
    routeState.path = '/dashboard'
    routeState.meta = { title: '仪表盘', description: '' }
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
    const topDocs = wrapper.get('a[href="https://docs.example.test/guide"]')
    for (const el of [topStatus, topPlaza, topDocs]) {
      expect(el.classes()).toContain('hidden')
      expect(el.classes()).toContain('sm:flex')
      expect(el.classes()).toContain('whitespace-nowrap')
    }

    // Membership badge remains intact on the avatar trigger.
    const menuBtn = wrapper.get('button[aria-expanded]')
    expect(menuBtn.attributes('aria-haspopup')).toBe('menu')
    expect(menuBtn.find('[data-test="header-avatar-badge"]').exists()).toBe(true)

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
    const docsLink = mobileShortcuts.get('[data-test="dropdown-docs-link"]')

    expect(statusLink?.exists()).toBe(true)
    expect(statusLink?.classes()).toContain('min-h-[40px]')
    expect(plazaLink?.exists()).toBe(true)
    expect(plazaLink?.classes()).toContain('min-h-[40px]')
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
    const lines = nameBlock.findAll('div')
    expect(lines).toHaveLength(2)
    for (const line of lines) {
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
          transition: { template: '<slot />' },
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
