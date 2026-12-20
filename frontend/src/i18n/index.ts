import { createI18n } from 'vue-i18n'
import {
  deepMergeLocaleMessages,
  resolveRouteLocaleChunks,
  type LazyLocaleChunkName,
  type LocaleChunkName,
  type LocaleObject,
  type RouteLocaleMetaLike,
  type SupportedLocaleCode,
} from './localeChunkPlan'

export type { LazyLocaleChunkName, LocaleChunkName, RouteLocaleMetaLike }

type LocaleCode = SupportedLocaleCode

type LocaleMessages = Record<string, any>

type ChunkLoader = () => Promise<{ default: LocaleMessages }>

const LOCALE_KEY = 'sub2api_locale'
const DEFAULT_LOCALE: LocaleCode = 'en'

/**
 * Each entry points to a build-time split virtual module emitted by
 * `vite/i18nSplitPlugin.ts`, producing isolated Rollup chunks with content hashes
 * (`i18n-{locale}-{chunk}-*.js`) that benefit from immutable static asset caching.
 */
const localeChunkLoaders: Record<LocaleCode, Record<LocaleChunkName, ChunkLoader>> = {
  en: {
    core: () => import('virtual:i18n-chunk/en/core'),
    admin: () => import('virtual:i18n-chunk/en/admin'),
    landing: () => import('virtual:i18n-chunk/en/landing'),
    team: () => import('virtual:i18n-chunk/en/team'),
    rewards: () => import('virtual:i18n-chunk/en/rewards'),
    monitor: () => import('virtual:i18n-chunk/en/monitor'),
  },
  zh: {
    core: () => import('virtual:i18n-chunk/zh/core'),
    admin: () => import('virtual:i18n-chunk/zh/admin'),
    landing: () => import('virtual:i18n-chunk/zh/landing'),
    team: () => import('virtual:i18n-chunk/zh/team'),
    rewards: () => import('virtual:i18n-chunk/zh/rewards'),
    monitor: () => import('virtual:i18n-chunk/zh/monitor'),
  },
}

function isLocaleCode(value: string): value is LocaleCode {
  return value === 'en' || value === 'zh'
}

function getDefaultLocale(): LocaleCode {
  const saved = localStorage.getItem(LOCALE_KEY)
  if (saved && isLocaleCode(saved)) {
    return saved
  }

  const browserLang = navigator.language.toLowerCase()
  if (browserLang.startsWith('zh')) {
    return 'zh'
  }

  return DEFAULT_LOCALE
}

export const i18n = createI18n({
  legacy: false,
  locale: getDefaultLocale(),
  fallbackLocale: DEFAULT_LOCALE,
  messages: {},
  // 禁用 HTML 消息警告 - 引导步骤使用富文本内容（driver.js 支持 HTML）
  // 这些内容是内部定义的，不存在 XSS 风险
  warnHtmlMessage: false,
})

const loadedChunksByLocale: Record<LocaleCode, Set<LocaleChunkName>> = {
  en: new Set<LocaleChunkName>(),
  zh: new Set<LocaleChunkName>(),
}

const loadingChunks = new Map<string, Promise<void>>()

/**
 * Chunks activated outside route navigation (e.g. async modals or onboarding tour)
 * so switching language while those overlays are active keeps their translations intact.
 */
const stickyChunks = new Set<LazyLocaleChunkName>()

export async function loadLocaleChunk(
  locale: LocaleCode,
  chunk: LocaleChunkName
): Promise<void> {
  if (loadedChunksByLocale[locale].has(chunk)) {
    return
  }

  const inflightKey = `${locale}:${chunk}`
  const inflight = loadingChunks.get(inflightKey)
  if (inflight) {
    return inflight
  }

  const task = localeChunkLoaders[locale][chunk]()
    .then((module) => {
      const incoming = (module.default ?? {}) as LocaleObject
      const existing = (i18n.global.getLocaleMessage(locale) ?? {}) as LocaleObject
      const merged =
        Object.keys(existing).length === 0
          ? incoming
          : deepMergeLocaleMessages(existing, incoming)
      i18n.global.setLocaleMessage(locale, merged)
      loadedChunksByLocale[locale].add(chunk)
    })
    .finally(() => {
      loadingChunks.delete(inflightKey)
    })

  loadingChunks.set(inflightKey, task)
  return task
}

export async function loadLocaleMessages(locale: LocaleCode): Promise<void> {
  await loadLocaleChunk(locale, 'core')
}

export async function ensureLocaleChunks(
  chunks: readonly LazyLocaleChunkName[],
  locale: LocaleCode = getLocale(),
  options?: { sticky?: boolean }
): Promise<void> {
  if (chunks.length === 0) return
  if (options?.sticky) {
    for (const chunk of chunks) {
      stickyChunks.add(chunk)
    }
  }
  await Promise.all(chunks.map((chunk) => loadLocaleChunk(locale, chunk)))
}

export async function ensureRouteLocaleChunks(
  pathname: string,
  meta?: RouteLocaleMetaLike,
  locale: LocaleCode = getLocale()
): Promise<void> {
  const required = resolveRouteLocaleChunks(pathname, meta)
  if (required.length === 0) return
  await ensureLocaleChunks(required, locale)
}

function getCurrentRequiredChunks(
  pathname?: string,
  meta?: RouteLocaleMetaLike
): LocaleChunkName[] {
  const currentPath =
    pathname ?? (typeof window !== 'undefined' ? window.location.pathname : '/')
  const chunks = new Set<LocaleChunkName>(['core'])
  for (const chunk of resolveRouteLocaleChunks(currentPath, meta)) {
    chunks.add(chunk)
  }
  for (const chunk of stickyChunks) {
    chunks.add(chunk)
  }
  return Array.from(chunks)
}

export function preloadLocale(locale: string): void {
  if (!isLocaleCode(locale)) {
    return
  }
  const chunks = getCurrentRequiredChunks()
  for (const chunk of chunks) {
    if (!loadedChunksByLocale[locale].has(chunk)) {
      void loadLocaleChunk(locale, chunk).catch(() => {})
    }
  }
}

export async function initI18n(): Promise<void> {
  const current = getLocale()
  const initialChunks = getCurrentRequiredChunks()
  await Promise.all(initialChunks.map((chunk) => loadLocaleChunk(current, chunk)))
  document.documentElement.setAttribute('lang', current)
}

export async function setLocale(locale: string): Promise<void> {
  if (!isLocaleCode(locale)) {
    return
  }

  const [
    { resolveRouteDocumentTitle },
    { default: router },
    { useAppStore },
    { useAuthStore },
    { useAdminSettingsStore },
  ] = await Promise.all([
    import('@/router/title'),
    import('@/router'),
    import('@/stores/app'),
    import('@/stores/auth'),
    import('@/stores/adminSettings'),
  ])

  const route = router.currentRoute.value
  const requiredChunks = getCurrentRequiredChunks(route?.path, route?.meta)
  await Promise.all(requiredChunks.map((chunk) => loadLocaleChunk(locale, chunk)))

  i18n.global.locale.value = locale
  localStorage.setItem(LOCALE_KEY, locale)
  document.documentElement.setAttribute('lang', locale)

  // 同步更新浏览器页签标题，使其跟随语言切换
  const appStore = useAppStore()
  const authStore = useAuthStore()
  const adminSettingsStore = useAdminSettingsStore()
  const customMenuItems = [
    ...(appStore.cachedPublicSettings?.custom_menu_items ?? []),
    ...(authStore.isAdmin ? adminSettingsStore.customMenuItems : []),
  ]
  document.title = resolveRouteDocumentTitle(route, appStore.siteName, customMenuItems)
}

export function getLocale(): LocaleCode {
  const current = i18n.global.locale.value
  return isLocaleCode(current) ? current : DEFAULT_LOCALE
}

export function getLoadedLocaleChunks(locale: LocaleCode = getLocale()): LocaleChunkName[] {
  return Array.from(loadedChunksByLocale[locale])
}

export const availableLocales = [
  { code: 'en', name: 'English', flag: '🇺🇸' },
  { code: 'zh', name: '中文', flag: '🇨🇳' },
] as const

export default i18n
