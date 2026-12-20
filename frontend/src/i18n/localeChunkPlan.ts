export type LocaleObject = Record<string, unknown>

export type SupportedLocaleCode = 'en' | 'zh'

export const LAZY_LOCALE_CHUNKS = [
  'admin',
  'landing',
  'team',
  'rewards',
  'monitor',
] as const

export type LazyLocaleChunkName = (typeof LAZY_LOCALE_CHUNKS)[number]

export type LocaleChunkName = 'core' | LazyLocaleChunkName

export const ALL_LOCALE_CHUNKS: readonly LocaleChunkName[] = [
  'core',
  ...LAZY_LOCALE_CHUNKS,
]

/**
 * Top-level or nested subtrees extracted from the full merged locale into
 * dedicated route-scoped chunks. Any remaining keys stay in `core`.
 */
export const CHUNK_EXTRACTED_PATHS: Readonly<Record<LazyLocaleChunkName, readonly string[]>> = {
  admin: ['admin', 'adminAccessKeys', 'payment.admin', 'onboarding.admin'],
  landing: ['home', 'keyUsage', 'setup'],
  team: ['team'],
  rewards: ['rewards'],
  monitor: ['channelMonitorV2', 'channelMonitorV3'],
}

/**
 * Legacy namespaces that remain in the full locale export for upstream 0-diff
 * and baseline parity, but have zero references in production frontend code.
 */
export const RETIRED_RUNTIME_PATHS: readonly string[] = [
  'batchImage',
  'batchImageGuide',
]

/**
 * Small, explicitly audited subset of keys inside extracted namespaces that are
 * referenced by global shells (AppHeader / AppSidebar) or common user views
 * (KeysView / UsageView / PaymentView / UserOrdersView / RedeemView / ModelPlaza / Legal).
 *
 * Keeping these leaves in `core` avoids dragging ~180 KB of route-only chunks
 * onto initial page load while guaranteeing zero missing-key flicker.
 */
export const CORE_SHARED_PATHS: readonly string[] = [
  // Shared admin.* keys used by non-admin user components/views and sidebar
  'admin.accounts.usageWindow.estimatedTotalCost',
  'admin.accounts.usageWindow.estimatedTotalCostTooltip',
  'admin.availableChannels.pricing',
  'admin.bundles.capabilities',
  'admin.bundles.navTitle',
  'admin.bundles.userKey',
  'admin.dashboard.day',
  'admin.dashboard.groupDistribution',
  'admin.dashboard.hour',
  'admin.groups.rateLabel',
  'admin.imageModels.title',
  'admin.paidFallback.paid',
  'admin.usage.allBillingModes',
  'admin.usage.allBillingTypes',
  'admin.usage.allGroups',
  'admin.usage.allModels',
  'admin.usage.allTypes',
  'admin.usage.billingMode',
  'admin.usage.billingModeImage',
  'admin.usage.billingModePerRequest',
  'admin.usage.billingModeToken',
  'admin.usage.billingModeVideo',
  'admin.usage.billingType',
  'admin.usage.billingTypeBalance',
  'admin.usage.billingTypeSubscription',
  'admin.usage.cacheCreationCost',
  'admin.usage.cacheCreationTokens',
  'admin.usage.cacheReadCost',
  'admin.usage.cacheReadTokens',
  'admin.usage.clickToViewBalance',
  'admin.usage.group',
  'admin.usage.inputCost',
  'admin.usage.inputTokens',
  'admin.usage.longContext',
  'admin.usage.longContextPricingTooltip',
  'admin.usage.outputCost',
  'admin.usage.outputTokens',
  'admin.usage.requestIdCopied',
  'admin.usage.upstreamRequestIdCopied',
  'admin.usage.userDeletedBadge',
  'admin.users.columnSettings',
  'admin.users.daysRemaining',
  'admin.users.expired',
  'admin.users.roles',

  // Shared payment.admin.* keys used by user payment/order views
  'payment.admin.balanceOrder',
  'payment.admin.collectionOrder',
  'payment.admin.collection.noEntitlement',
  'payment.admin.colUser',
  'payment.admin.expiresAt',
  'payment.admin.orderType',
  'payment.admin.paidAt',
  'payment.admin.refundManualReviewCompact',
  'payment.admin.refundMerchantBalanceInsufficientCompact',
  'payment.admin.refundMerchantBalanceInsufficientShort',
  'payment.admin.refundOrder',
  'payment.admin.refundRetryQueuedCompact',
  'payment.admin.refundRetryQueuedShort',
  'payment.admin.subscriptionOrder',

  // Shared landing/home key used by /login titleKey & /legal/*
  'home.login',

  // Shared team keys used by AppSidebar & /redeem
  'team.nav',
  'team.subscription.personalRedeemRedirectTitle',
  'team.subscription.personalRedeemRedirectDesc',
  'team.subscription.personalRedeemRedirectBtn',

  // Shared rewards keys used by AppSidebar & AppHeader quick check-in popover
  'rewards.nav',
  'rewards.cards.droppedHint',
  'rewards.center.checkinSuccessTitle',
  'rewards.center.quickCheckinAction',
  'rewards.center.quickCheckinDone',
  'rewards.center.quickCheckinEarned',
  'rewards.center.quickCheckinIneligible',
  'rewards.center.quickCheckinLoading',
  'rewards.center.quickCheckinReadyHint',
  'rewards.center.quickCheckinStreak',
  'rewards.center.quickCheckinSubmitting',
  'rewards.center.quickCheckinTitle',
  'rewards.center.quickCheckinViewPage',

  // Shared monitor keys used by ModelPlaza status badges
  'channelMonitorV3.cards.cache',
  'channelMonitorV3.cards.insufficient',
  'channelMonitorV3.cards.ttft',
]

/**
 * Dynamic prefix rules retained in `core` for runtime metadata key translation
 * (e.g. `apiError.ts` looking up `admin.settings.payment.field_${key}`).
 */
export const CORE_SHARED_PREFIXES: readonly { parentPath: string; keyPrefix: string }[] = [
  { parentPath: 'admin.settings.payment', keyPrefix: 'field_' },
]

const FORBIDDEN_KEYS = new Set(['__proto__', 'constructor', 'prototype'])

function isPlainObject(value: unknown): value is LocaleObject {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function hasOwn(obj: LocaleObject, key: string): boolean {
  return Object.prototype.hasOwnProperty.call(obj, key)
}

function cloneValue(value: unknown): unknown {
  if (Array.isArray(value)) {
    return value.map(cloneValue)
  }
  if (isPlainObject(value)) {
    const copy: LocaleObject = {}
    for (const [key, child] of Object.entries(value)) {
      if (FORBIDDEN_KEYS.has(key)) continue
      copy[key] = cloneValue(child)
    }
    return copy
  }
  return value
}

function getPathValue(root: LocaleObject, dotPath: string): { exists: boolean; value: unknown } {
  const segments = dotPath.split('.').filter(Boolean)
  let current: unknown = root
  for (const segment of segments) {
    if (FORBIDDEN_KEYS.has(segment) || !isPlainObject(current) || !hasOwn(current, segment)) {
      return { exists: false, value: undefined }
    }
    current = current[segment]
  }
  return { exists: true, value: current }
}

function setPathValue(root: LocaleObject, dotPath: string, value: unknown): void {
  const segments = dotPath.split('.').filter(Boolean)
  if (segments.length === 0) return

  let current = root
  for (let i = 0; i < segments.length - 1; i += 1) {
    const segment = segments[i]
    if (FORBIDDEN_KEYS.has(segment)) return
    const next = current[segment]
    if (!isPlainObject(next)) {
      current[segment] = {}
    }
    current = current[segment] as LocaleObject
  }

  const leaf = segments[segments.length - 1]
  if (FORBIDDEN_KEYS.has(leaf)) return
  if (isPlainObject(current[leaf]) && isPlainObject(value)) {
    current[leaf] = deepMergeLocaleMessages(current[leaf] as LocaleObject, value)
  } else {
    current[leaf] = cloneValue(value)
  }
}

function deletePathAndPrune(root: LocaleObject, dotPath: string): void {
  const segments = dotPath.split('.').filter(Boolean)
  if (segments.length === 0) return

  const stack: { parent: LocaleObject; key: string }[] = []
  let current: LocaleObject = root

  for (let i = 0; i < segments.length - 1; i += 1) {
    const segment = segments[i]
    if (FORBIDDEN_KEYS.has(segment) || !hasOwn(current, segment)) return
    const next = current[segment]
    if (!isPlainObject(next)) return
    stack.push({ parent: current, key: segment })
    current = next
  }

  const leaf = segments[segments.length - 1]
  if (FORBIDDEN_KEYS.has(leaf) || !hasOwn(current, leaf)) return
  delete current[leaf]

  // Prune empty ancestor objects created by removing all extracted children.
  for (let i = stack.length - 1; i >= 0; i -= 1) {
    const { parent, key } = stack[i]
    const child = parent[key]
    if (isPlainObject(child) && Object.keys(child).length === 0) {
      delete parent[key]
    } else {
      break
    }
  }
}

/**
 * Recursively merges two locale message trees without mutating either input,
 * preserving sibling keys when overlapping parent namespaces are loaded across chunks.
 */
export function deepMergeLocaleMessages(
  base: LocaleObject,
  incoming: LocaleObject
): LocaleObject {
  const result = isPlainObject(base) ? (cloneValue(base) as LocaleObject) : {}
  if (!isPlainObject(incoming)) {
    return result
  }

  for (const [key, value] of Object.entries(incoming)) {
    if (FORBIDDEN_KEYS.has(key)) continue
    const existing = result[key]
    if (isPlainObject(existing) && isPlainObject(value)) {
      result[key] = deepMergeLocaleMessages(existing, value)
    } else {
      result[key] = cloneValue(value)
    }
  }

  return result
}

/**
 * Deterministically partitions a full merged locale into `core` plus route-scoped
 * lazy chunks, retaining only `CORE_SHARED_PATHS` / `CORE_SHARED_PREFIXES` in `core`
 * without duplicating leaves across chunks.
 */
export function splitLocaleMessages(
  fullLocale: LocaleObject
): Record<LocaleChunkName, LocaleObject> {
  const core = (isPlainObject(fullLocale) ? cloneValue(fullLocale) : {}) as LocaleObject
  const chunks: Record<LocaleChunkName, LocaleObject> = {
    core,
    admin: {},
    landing: {},
    team: {},
    rewards: {},
    monitor: {},
  }

  // 1. Remove retired legacy namespaces from runtime bundles.
  for (const retiredPath of RETIRED_RUNTIME_PATHS) {
    deletePathAndPrune(core, retiredPath)
  }

  // 2. Move route-scoped subtrees out of `core` into their dedicated chunk.
  for (const chunkName of LAZY_LOCALE_CHUNKS) {
    for (const extractedPath of CHUNK_EXTRACTED_PATHS[chunkName]) {
      const found = getPathValue(core, extractedPath)
      if (!found.exists) continue
      setPathValue(chunks[chunkName], extractedPath, found.value)
      deletePathAndPrune(core, extractedPath)
    }
  }

  // 3. Reclaim explicitly shared leaves back into `core` and strip them from lazy chunks
  // so no leaf is duplicated across chunks.
  for (const sharedPath of CORE_SHARED_PATHS) {
    const found = getPathValue(fullLocale, sharedPath)
    if (!found.exists) continue
    setPathValue(core, sharedPath, found.value)
    for (const chunkName of LAZY_LOCALE_CHUNKS) {
      deletePathAndPrune(chunks[chunkName], sharedPath)
    }
  }

  for (const { parentPath, keyPrefix } of CORE_SHARED_PREFIXES) {
    const parent = getPathValue(fullLocale, parentPath)
    if (!parent.exists || !isPlainObject(parent.value)) continue
    for (const key of Object.keys(parent.value)) {
      if (!key.startsWith(keyPrefix)) continue
      const fullPath = `${parentPath}.${key}`
      setPathValue(core, fullPath, parent.value[key])
      for (const chunkName of LAZY_LOCALE_CHUNKS) {
        deletePathAndPrune(chunks[chunkName], fullPath)
      }
    }
  }

  return chunks
}

function matchesPathPrefix(pathname: string, prefix: string): boolean {
  return pathname === prefix || pathname.startsWith(`${prefix}/`)
}

export interface RouteLocaleMetaLike {
  requiresAdmin?: unknown
  desktopConsole?: unknown
}

/**
 * Resolves the lazy locale chunks required to render a given route path and meta.
 * `core` is always assumed to be loaded separately.
 */
export function resolveRouteLocaleChunks(
  pathname: string,
  meta?: RouteLocaleMetaLike
): LazyLocaleChunkName[] {
  const normalizedPath = (pathname || '/').split(/[?#]/)[0] || '/'
  const required = new Set<LazyLocaleChunkName>()

  if (
    normalizedPath === '/' ||
    matchesPathPrefix(normalizedPath, '/home') ||
    matchesPathPrefix(normalizedPath, '/key-usage') ||
    matchesPathPrefix(normalizedPath, '/setup')
  ) {
    required.add('landing')
  }

  if (
    meta?.requiresAdmin === true ||
    meta?.desktopConsole === true ||
    matchesPathPrefix(normalizedPath, '/admin') ||
    matchesPathPrefix(normalizedPath, '/tt-switch-console') ||
    matchesPathPrefix(normalizedPath, '/__preview/tt-switch-storage')
  ) {
    required.add('admin')
  }

  if (
    matchesPathPrefix(normalizedPath, '/team') ||
    matchesPathPrefix(normalizedPath, '/teams') ||
    matchesPathPrefix(normalizedPath, '/admin/teams') ||
    matchesPathPrefix(normalizedPath, '/admin/users') ||
    matchesPathPrefix(normalizedPath, '/admin/settings') ||
    matchesPathPrefix(normalizedPath, '/admin/redeem')
  ) {
    required.add('team')
  }

  if (
    matchesPathPrefix(normalizedPath, '/rewards') ||
    matchesPathPrefix(normalizedPath, '/games') ||
    matchesPathPrefix(normalizedPath, '/admin/rewards')
  ) {
    required.add('rewards')
  }

  if (
    matchesPathPrefix(normalizedPath, '/status') ||
    matchesPathPrefix(normalizedPath, '/monitor') ||
    matchesPathPrefix(normalizedPath, '/admin/channels/monitor') ||
    matchesPathPrefix(normalizedPath, '/admin/settings')
  ) {
    required.add('monitor')
  }

  return Array.from(required)
}
