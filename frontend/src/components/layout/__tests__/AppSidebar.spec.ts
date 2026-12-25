import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

import { enableAutoUnmount, mount, RouterLinkStub } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'

import AppSidebar from '../AppSidebar.vue'

const { appStore, adminSettingsStore, access } = vi.hoisted(() => ({
  access: { admin: true, images: false },
  appStore: {
    sidebarCollapsed: false,
    mobileOpen: false,
    siteName: 'Sub2API',
    siteLogo: '',
    siteVersion: 'test',
    publicSettingsLoaded: true,
    sidebarScrollTop: 0,
    cachedPublicSettings: { payment_enabled: false } as { payment_enabled: boolean; video_studio_enabled?: boolean },
  },
  adminSettingsStore: {
    paymentEnabled: false,
    customMenuItems: [],
    fetch: vi.fn(),
  },
}))

vi.mock('@/stores', () => ({
  useAppStore: () => appStore,
  useAdminSettingsStore: () => adminSettingsStore,
  useAuthStore: () => ({ isAdmin: access.admin, isSimpleMode: false }),
  useOnboardingStore: () => ({}),
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => appStore,
}))

vi.mock('vue-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-router')>()
  return {
    ...actual,
    useRoute: () => ({ path: '/admin/products' }),
    useRouter: () => ({ push: vi.fn() }),
  }
})

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key }),
  }
})

vi.mock('@/composables/useBatchImageAccess', () => ({
  useBatchImageAccess: () => ({
    canUseBatchImage: { get value() { return access.images } },
    refreshBatchImageAccess: vi.fn(),
  }),
}))

enableAutoUnmount(afterEach)

const componentPath = resolve(dirname(fileURLToPath(import.meta.url)), '../AppSidebar.vue')
const componentSource = readFileSync(componentPath, 'utf8')
const stylePath = resolve(dirname(fileURLToPath(import.meta.url)), '../../../style.css')
const styleSource = readFileSync(stylePath, 'utf8')

describe('AppSidebar custom SVG styles', () => {
  it('does not override uploaded SVG fill or stroke colors', () => {
    expect(componentSource).toContain('.sidebar-svg-icon {')
    expect(componentSource).toContain('color: currentColor;')
    expect(componentSource).toContain('display: block;')
    expect(componentSource).not.toContain('stroke: currentColor;')
    expect(componentSource).not.toContain('fill: none;')
  })
})

describe('AppSidebar scroll position persistence', () => {
  it('binds a template ref to the sidebar nav element', () => {
    expect(componentSource).toContain('ref="sidebarNavRef"')
    expect(componentSource).toContain('sidebar-nav')
  })

  it('declares sidebarNavRef in script setup', () => {
    expect(componentSource).toContain("const sidebarNavRef = ref<HTMLElement | null>(null)")
  })

  it('saves scroll position on beforeUnmount', () => {
    expect(componentSource).toContain('onBeforeUnmount')
    expect(componentSource).toContain('appStore.sidebarScrollTop')
    expect(componentSource).toContain('sidebarNavRef.value.scrollTop')
  })

  it('restores scroll position on mount', () => {
    expect(componentSource).toContain('onMounted')
    expect(componentSource).toContain('appStore.sidebarScrollTop')
    expect(componentSource).toContain('nextTick')
  })
})

describe('AppSidebar collapsible groups', () => {
  it('lets the user collapse a group even while a child route is active', () => {
    // The expand state must come from the user's override first, falling back
    // to the active-route heuristic only when the user has not clicked yet.
    expect(componentSource).toContain('const groupExpandOverrides = ref<Map<string, boolean>>(new Map())')
    expect(componentSource).not.toContain('expandedGroups.value.has(item.path) || isGroupActive(item)')
  })
})

describe('retired admin tools', () => {
  it('removes both links without hiding account management', () => {
    const wrapper = mount(AppSidebar, { global: { stubs: { RouterLink: RouterLinkStub, VersionBadge: true } } })
    const links = wrapper.findAllComponents(RouterLinkStub).map(link => link.props('to'))
    expect(links).toContain('/admin/accounts')
    expect(links).not.toContain('/admin/codex-turn-state')
    expect(links).not.toContain('/admin/cline-upstreams')
  })
})

describe('AppSidebar admin order access', () => {
  it('keeps order management as a direct admin link when public purchasing is disabled', () => {
    expect(componentSource).toContain('...(adminSettingsStore.paymentEnabled')
    expect(componentSource).toMatch(/path: '\/admin\/orders',\s*label: t\('nav\.orderManagement'\),\s*icon: OrderIcon,\s*hideInSimpleMode: true,\s*expandOnly: true,\s*children:/)
    expect(componentSource).not.toContain('featureFlag: flagAdminPayment')
    expect(componentSource).toContain("{ path: '/admin/orders/coupons', label: t('nav.paymentCoupons'), icon: GiftIcon }")
  })

  it.each([false, true])(
    'keeps catalog and order links available with payment enabled = %s',
    (paymentEnabled) => {
      adminSettingsStore.paymentEnabled = paymentEnabled
      appStore.cachedPublicSettings = { payment_enabled: paymentEnabled }
      const wrapper = mount(AppSidebar, {
        global: { stubs: { RouterLink: RouterLinkStub, VersionBadge: true } },
      })
      const destinations = wrapper.findAllComponents(RouterLinkStub).map((link) => link.props('to'))

      expect(destinations).toEqual(expect.arrayContaining([
        '/admin/orders',
        '/admin/orders/coupons',
        '/admin/orders/invoices',
        '/admin/products',
      ]))
      expect(destinations.includes('/admin/orders/dashboard')).toBe(paymentEnabled)
      expect(destinations).not.toContain('/admin/orders/plans')
    }
  )
})

describe('AppSidebar purchase entry visibility', () => {
  it('gates the /purchase nav item on the entry-aware flag', () => {
    expect(componentSource).toContain('const flagPaymentEntry = () => isPaymentEntryVisible()')
    expect(componentSource).toContain("{ path: '/purchase', label: purchaseNavLabel.value, icon: RechargeSubscriptionIcon, hideInSimpleMode: true, featureFlag: flagPaymentEntry }")
    // The plain payment flag must not gate the purchase nav anymore.
    expect(componentSource).not.toContain("featureFlag: flagPayment,")
    expect(componentSource).not.toContain('featureFlag: flagPayment\n')
  })
})

describe('AppSidebar header styles', () => {
  it('does not clip the version badge dropdown', () => {
    const sidebarHeaderBlockMatch = styleSource.match(/\.sidebar-header\s*\{[\s\S]*?\n {2}\}/)
    const sidebarBrandBlockMatch = componentSource.match(/\.sidebar-brand\s*\{[\s\S]*?\n\}/)

    expect(sidebarHeaderBlockMatch).not.toBeNull()
    expect(sidebarBrandBlockMatch).not.toBeNull()
    expect(sidebarHeaderBlockMatch?.[0]).not.toContain('@apply overflow-hidden;')
    expect(sidebarBrandBlockMatch?.[0]).not.toContain('overflow: hidden;')
  })
})

describe('AppSidebar subscription feature flag', () => {
  it('gates the My Subscriptions entry behind the subscription public-settings flag', () => {
    expect(componentSource).toContain('const flagSubscription = makeSidebarFlag(FeatureFlags.subscription)')
    expect(componentSource).toMatch(/path: '\/subscriptions'[^\n]*featureFlag: flagSubscription/)
  })

  it('also hides the admin Subscription Management entry on recharge-only sites', () => {
    expect(componentSource).toMatch(/path: '\/admin\/subscriptions'[^\n]*featureFlag: flagSubscription/)
  })

  it('derives the purchase entry label from the site billing mode', () => {
    expect(componentSource).toContain("import { resolveSiteBillingMode } from '@/utils/siteBillingMode'")
    expect(componentSource).toMatch(/case 'recharge_only':\s*return t\('nav\.recharge'\)/)
    expect(componentSource).toMatch(/case 'subscription_only':\s*return t\('nav\.subscribe'\)/)
    expect(componentSource).toMatch(/path: '\/purchase'[^\n]*label: purchaseNavLabel\.value/)
  })
})

describe('AppSidebar MCP entry', () => {
  it('uses the MCP logo and shows the entry only when the deployment enables MCP', () => {
    expect(componentSource).toContain("render: () => h(Icon, { name: 'mcp' })")
    expect(componentSource).toContain('const flagMCP = makeSidebarFlag(FeatureFlags.mcp)')
    expect(componentSource).toMatch(/path: '\/settings\/mcp'[^\n]*icon: MCPIcon, featureFlag: flagMCP/)
    expect(componentSource).toMatch(/if \(flagMCP\(\)\) filtered\.push\(\{ path: '\/settings\/mcp'[^\n]*icon: MCPIcon/)
    expect(componentSource).not.toMatch(/path: '\/settings\/mcp'[^\n]*PluginIcon/)
  })
})


describe('personal studio navigation', () => {
  afterEach(() => { access.admin = true; access.images = false; appStore.cachedPublicSettings = { payment_enabled: false } })
  it.each([
    [false, undefined], [true, false], [false, true], [true, true],
  ] as const)('keeps image=%s independent from the video opt-in=%s', (images, video) => {
    access.admin = false; access.images = images
    appStore.cachedPublicSettings = { payment_enabled: false, video_studio_enabled: video }
    const wrapper = mount(AppSidebar, { global: { stubs: { RouterLink: RouterLinkStub, VersionBadge: true } } })
    const paths = wrapper.findAllComponents(RouterLinkStub).map(link => link.props('to'))
    expect(paths.includes('/image-studio')).toBe(images)
    expect(paths).toContain('/media-tools')
    if (paths.includes('/creative-canvas')) expect(paths.indexOf('/media-tools')).toBe(paths.indexOf('/creative-canvas') + 1)
    expect(paths.includes('/video-studio')).toBe(video === true)
    if (images && video) expect(paths.indexOf('/video-studio')).toBe(paths.indexOf('/image-studio') + 1)
  })
})

describe('member center navigation entry', () => {
  afterEach(() => { access.admin = true; appStore.sidebarCollapsed = false })
  const mountUser = () => { access.admin = false; return mount(AppSidebar, { global: { stubs: { RouterLink: RouterLinkStub, VersionBadge: true } } }) }
  const entry = (wrapper: ReturnType<typeof mountUser>) => wrapper.findAllComponents(RouterLinkStub).find(link => link.props('to') === '/membership')!

  it('keeps the 会员中心 entry in the same monochrome outline style as adjacent nav items', () => {
    const wrapper = mountUser()
    const link = entry(wrapper)
    expect(link.exists()).toBe(true)
    expect(link.text()).toBe('membership.center')
    expect(link.find('[data-badge]').exists()).toBe(false)
    expect(link.find('[data-test="sidebar-tier-tag"]').exists()).toBe(false)
    expect(link.find('svg').attributes('fill')).toBe('none')
    expect(link.find('svg').attributes('stroke')).toBe('currentColor')
  })

  it('uses the plain entry label in the collapsed tooltip', () => {
    appStore.sidebarCollapsed = true
    expect(entry(mountUser()).attributes('title')).toBe('membership.center')
  })
})
