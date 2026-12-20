import { resolve } from 'node:path'
import { loadConfigFromFile, type Plugin } from 'vite'
import {
  ALL_LOCALE_CHUNKS,
  splitLocaleMessages,
  type LocaleChunkName,
  type LocaleObject,
  type SupportedLocaleCode,
} from '../src/i18n/localeChunkPlan'

const VIRTUAL_PREFIX = 'virtual:i18n-chunk/'
const RESOLVED_PREFIX = '\0virtual:i18n-chunk/'
const SUPPORTED_LOCALE_LIST: readonly SupportedLocaleCode[] = ['en', 'zh']
const SUPPORTED_LOCALES = new Set<SupportedLocaleCode>(SUPPORTED_LOCALE_LIST)
const SUPPORTED_CHUNKS = new Set<LocaleChunkName>(ALL_LOCALE_CHUNKS)

function parseVirtualChunkId(id: string): {
  locale: SupportedLocaleCode
  chunk: LocaleChunkName
} | null {
  if (!id.startsWith(RESOLVED_PREFIX)) return null
  const rest = id.slice(RESOLVED_PREFIX.length)
  const [locale, chunk, extra] = rest.split('/')
  if (extra !== undefined) return null
  if (
    !SUPPORTED_LOCALES.has(locale as SupportedLocaleCode) ||
    !SUPPORTED_CHUNKS.has(chunk as LocaleChunkName)
  ) {
    return null
  }
  return {
    locale: locale as SupportedLocaleCode,
    chunk: chunk as LocaleChunkName,
  }
}

/**
 * Build-time & dev-time locale chunk splitter.
 *
 * Evaluates `src/i18n/locales/{en,zh}/index.ts` (including upstream/fork merge,
 * allowed overrides and removed keys) once per locale and emits independent
 * virtual modules (`virtual:i18n-chunk/<locale>/<chunk>`) serialized via
 * `JSON.parse(...)` for faster V8 parse time and strict Rollup chunk isolation.
 */
export function i18nSplitPlugin(frontendRootDir?: string): Plugin {
  let rootDir = frontendRootDir || process.cwd()
  let command: 'build' | 'serve' = 'build'
  let mode = 'production'

  const splitCache = new Map<SupportedLocaleCode, Promise<Record<LocaleChunkName, LocaleObject>>>()

  function getLocalesDir(): string {
    return resolve(rootDir, 'src/i18n/locales')
  }

  function loadSplitLocale(
    locale: SupportedLocaleCode
  ): Promise<Record<LocaleChunkName, LocaleObject>> {
    const cached = splitCache.get(locale)
    if (cached) return cached

    const entryPath = resolve(getLocalesDir(), locale, 'index.ts')
    const task = loadConfigFromFile({ command, mode }, entryPath)
      .then((loaded) => {
        if (!loaded || !loaded.config || typeof loaded.config !== 'object') {
          throw new Error(`[i18n-split] Failed to evaluate locale entry: ${entryPath}`)
        }
        return splitLocaleMessages(loaded.config as LocaleObject)
      })
      .catch((error) => {
        splitCache.delete(locale)
        throw error
      })

    splitCache.set(locale, task)
    return task
  }

  return {
    name: 'sub2api-i18n-split',

    configResolved(config) {
      rootDir = frontendRootDir || config.root
      command = config.command
      mode = config.mode
    },

    buildStart() {
      splitCache.clear()
    },

    resolveId(id) {
      if (!id.startsWith(VIRTUAL_PREFIX)) return null
      const candidate = `\0${id}`
      return parseVirtualChunkId(candidate) ? candidate : null
    },

    async load(id) {
      const parsed = parseVirtualChunkId(id)
      if (!parsed) return null

      const chunks = await loadSplitLocale(parsed.locale)
      const payload = chunks[parsed.chunk]
      // Double JSON.stringify emits a safely escaped JS string literal parsed by V8's fast JSON parser.
      return `export default JSON.parse(${JSON.stringify(JSON.stringify(payload))})\n`
    },

    handleHotUpdate(ctx) {
      const normalized = ctx.file.replace(/\\/g, '/')
      if (
        !normalized.includes('/src/i18n/locales/') &&
        !normalized.endsWith('/src/i18n/localeChunkPlan.ts')
      ) {
        return
      }

      splitCache.clear()
      const affected = []
      for (const locale of SUPPORTED_LOCALE_LIST) {
        for (const chunk of ALL_LOCALE_CHUNKS) {
          const mod = ctx.server.moduleGraph.getModuleById(`${RESOLVED_PREFIX}${locale}/${chunk}`)
          if (mod) {
            ctx.server.moduleGraph.invalidateModule(mod)
            affected.push(mod)
          }
        }
      }
      return affected.length > 0 ? affected : undefined
    },
  }
}
