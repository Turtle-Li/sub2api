import fs from 'node:fs'
import path from 'node:path'
import { describe, expect, it } from 'vitest'
import en from '../locales/en'
import zh from '../locales/zh'
import {
  ALL_LOCALE_CHUNKS,
  CORE_SHARED_PATHS,
  LAZY_LOCALE_CHUNKS,
  RETIRED_RUNTIME_PATHS,
  deepMergeLocaleMessages,
  resolveRouteLocaleChunks,
  splitLocaleMessages,
  type LocaleObject,
} from '../localeChunkPlan'
import { ensureLocaleChunks, i18n, loadLocaleChunk } from '../index'

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function flattenLeaves(
  obj: Record<string, unknown>,
  prefix = '',
  out: Record<string, unknown> = {}
): Record<string, unknown> {
  for (const key of Object.keys(obj).sort()) {
    const value = obj[key]
    const full = prefix ? `${prefix}.${key}` : key
    if (isPlainObject(value)) {
      flattenLeaves(value, full, out)
    } else {
      out[full] = value
    }
  }
  return out
}

function resolvePath(
  root: Record<string, unknown>,
  dotPath: string
): { exists: boolean; value: unknown } {
  let current: unknown = root
  for (const segment of dotPath.split('.')) {
    if (!isPlainObject(current) || !Object.prototype.hasOwnProperty.call(current, segment)) {
      return { exists: false, value: undefined }
    }
    current = current[segment]
  }
  return { exists: true, value: current }
}

function walkSourceFiles(dir: string): string[] {
  const out: string[] = []
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      if (entry.name === '__tests__' || entry.name === 'i18n') continue
      out.push(...walkSourceFiles(full))
    } else if (/\.(vue|ts|tsx|js)$/.test(entry.name) && !/\.spec\.ts$/.test(entry.name)) {
      out.push(full)
    }
  }
  return out
}

describe('i18n locale bundle split', () => {
  it('reconstructs the full locale losslessly (minus retired paths) with zero duplicate leaves across chunks', () => {
    for (const [localeName, fullLocale] of [
      ['en', en],
      ['zh', zh],
    ] as const) {
      const split = splitLocaleMessages(fullLocale as LocaleObject)

      // No leaf may appear in more than one chunk.
      const seenLeaves = new Map<string, string>()
      let recombined: LocaleObject = {}

      for (const chunkName of ALL_LOCALE_CHUNKS) {
        const chunkLeaves = flattenLeaves(split[chunkName])
        for (const leaf of Object.keys(chunkLeaves)) {
          expect(
            seenLeaves.has(leaf),
            `${localeName}: leaf "${leaf}" duplicated in "${seenLeaves.get(leaf)}" and "${chunkName}"`
          ).toBe(false)
          seenLeaves.set(leaf, chunkName)
        }
        recombined = deepMergeLocaleMessages(recombined, split[chunkName])
      }

      const expectedFull = { ...(fullLocale as LocaleObject) }
      for (const retired of RETIRED_RUNTIME_PATHS) {
        delete expectedFull[retired]
      }

      expect(flattenLeaves(recombined)).toEqual(flattenLeaves(expectedFull))

      // Every declared CORE_SHARED_PATH must still exist in the source locale (no stale entries).
      for (const sharedPath of CORE_SHARED_PATHS) {
        expect(
          resolvePath(fullLocale as LocaleObject, sharedPath).exists,
          `${localeName}: stale CORE_SHARED_PATHS entry "${sharedPath}"`
        ).toBe(true)
        expect(
          resolvePath(split.core, sharedPath).exists,
          `${localeName}: CORE_SHARED_PATHS entry "${sharedPath}" missing from core chunk`
        ).toBe(true)
      }

      // Sanity check: lazy chunks must actually be non-empty.
      for (const lazyChunk of LAZY_LOCALE_CHUNKS) {
        expect(
          Object.keys(flattenLeaves(split[lazyChunk])).length,
          `${localeName}: lazy chunk "${lazyChunk}" unexpectedly empty`
        ).toBeGreaterThan(20)
      }
    }
  })

  it('serves matching virtual chunks via i18nSplitPlugin and deep-merges overlapping admin namespaces safely', async () => {
    const [zhCoreMod, zhAdminMod] = await Promise.all([
      import('virtual:i18n-chunk/zh/core'),
      import('virtual:i18n-chunk/zh/admin'),
    ])

    const expectedZh = splitLocaleMessages(zh as LocaleObject)
    expect(zhCoreMod.default).toEqual(expectedZh.core)
    expect(zhAdminMod.default).toEqual(expectedZh.admin)

    await loadLocaleChunk('zh', 'core')
    i18n.global.locale.value = 'zh'

    // Shared admin role leaf is available immediately in core.
    expect(i18n.global.te('admin.users.roles.admin', 'zh')).toBe(true)
    // Heavy admin-only page copy is NOT in core before admin chunk loads.
    expect(i18n.global.te('admin.accounts.title', 'zh')).toBe(false)

    await ensureLocaleChunks(['admin'], 'zh')

    // After loading admin chunk, both shared core leaves and admin-only leaves coexist.
    expect(i18n.global.te('admin.users.roles.admin', 'zh')).toBe(true)
    expect(i18n.global.te('admin.accounts.title', 'zh')).toBe(true)
  })

  it('maps routes accurately to their minimal lazy locale chunks', () => {
    expect(resolveRouteLocaleChunks('/dashboard')).toEqual([])
    expect(resolveRouteLocaleChunks('/keys')).toEqual([])
    expect(resolveRouteLocaleChunks('/usage')).toEqual([])
    expect(resolveRouteLocaleChunks('/login')).toEqual([])
    expect(resolveRouteLocaleChunks('/purchase')).toEqual([])

    expect(resolveRouteLocaleChunks('/')).toEqual(['landing'])
    expect(resolveRouteLocaleChunks('/home')).toEqual(['landing'])
    expect(resolveRouteLocaleChunks('/key-usage')).toEqual(['landing'])
    expect(resolveRouteLocaleChunks('/setup')).toEqual(['landing'])

    expect(resolveRouteLocaleChunks('/teams')).toEqual(['team'])
    expect(resolveRouteLocaleChunks('/teams/join')).toEqual(['team'])

    expect(resolveRouteLocaleChunks('/rewards')).toEqual(['rewards'])
    expect(resolveRouteLocaleChunks('/games/2048')).toEqual(['rewards'])

    expect(resolveRouteLocaleChunks('/status')).toEqual(['monitor'])
    expect(resolveRouteLocaleChunks('/monitor')).toEqual(['monitor'])

    expect(resolveRouteLocaleChunks('/admin/accounts', { requiresAdmin: true })).toEqual(['admin'])
    expect(resolveRouteLocaleChunks('/admin/teams', { requiresAdmin: true })).toEqual([
      'admin',
      'team',
    ])
    expect(resolveRouteLocaleChunks('/admin/rewards', { requiresAdmin: true })).toEqual([
      'admin',
      'rewards',
    ])
    expect(resolveRouteLocaleChunks('/admin/channels/monitor', { requiresAdmin: true })).toEqual([
      'admin',
      'monitor',
    ])
    expect(resolveRouteLocaleChunks('/admin/settings', { requiresAdmin: true })).toEqual([
      'admin',
      'team',
      'monitor',
    ])
    expect(resolveRouteLocaleChunks('/tt-switch-console', { desktopConsole: true })).toEqual([
      'admin',
    ])
  })

  it('guarantees zero missing extracted keys across core-only routes and zero references to retired namespaces', () => {
    const srcRoot = path.resolve(__dirname, '../..')
    const allFiles = walkSourceFiles(srcRoot)
    const fileSet = new Set(allFiles)

    function resolveImport(fromFile: string, spec: string): string | null {
      let target: string | null = null
      if (spec.startsWith('@/')) {
        target = path.join(srcRoot, spec.slice(2))
      } else if (spec.startsWith('.')) {
        target = path.resolve(path.dirname(fromFile), spec)
      } else {
        return null
      }
      for (const candidate of [
        target,
        `${target}.ts`,
        `${target}.vue`,
        `${target}.js`,
        path.join(target, 'index.ts'),
        path.join(target, 'index.js'),
      ]) {
        if (fileSet.has(candidate)) return candidate
      }
      return null
    }

    // Async overlay boundaries that explicitly load their own lazy locale chunk before rendering.
    const asyncChunkBoundaries = new Set([
      path.join(srcRoot, 'components/rewards/CardAlbumBook.vue'),
      path.join(srcRoot, 'components/rewards/RewardCaptchaModal.vue'),
      path.join(srcRoot, 'components/Guide/steps.ts'),
      path.join(srcRoot, 'router/index.ts'),
    ])

    const graph = new Map<string, string[]>()
    for (const file of allFiles) {
      const text = fs.readFileSync(file, 'utf8')
      const deps = new Set<string>()
      for (const m of text.matchAll(/(?:from|import)\s*\(?[\s\n]*["'`]([^"'`]+)["'`]/g)) {
        const resolved = resolveImport(file, m[1])
        if (resolved) deps.add(resolved)
      }
      graph.set(file, Array.from(deps))
    }

    // 1. Assert retired namespaces truly have zero references anywhere in production src.
    for (const retired of RETIRED_RUNTIME_PATHS) {
      const retiredRe = new RegExp(`["'\`]${retired}\\.[a-zA-Z0-9_]+`, 'g')
      const offenders: string[] = []
      for (const file of allFiles) {
        const text = fs.readFileSync(file, 'utf8')
        if (retiredRe.test(text)) {
          offenders.push(path.relative(srcRoot, file))
        }
      }
      expect(offenders, `Retired namespace "${retired}" is now referenced in production code`).toEqual([])
    }

    // 2. Collect every core-only route (routes whose resolveRouteLocaleChunks() === []).
    const routerFile = path.join(srcRoot, 'router/index.ts')
    const routerTxt = fs.readFileSync(routerFile, 'utf8')
    const coreEntries = new Set<string>([
      path.join(srcRoot, 'main.ts'),
      path.join(srcRoot, 'App.vue'),
    ])

    const routeRegex =
      /path:\s*['"]([^'"]+)['"][\s\S]{0,260}?component:\s*\(\)\s*=>\s*import\(\s*['"](@\/[^'"]+)['"]\s*\)/g
    for (const match of routerTxt.matchAll(routeRegex)) {
      const routePath = match[1]
      const resolved = resolveImport(routerFile, match[2])
      if (!resolved) continue
      const snippet = routerTxt.slice(
        Math.max(0, match.index - 80),
        Math.min(routerTxt.length, match.index + 320)
      )
      const isAdminRoute = /requiresAdmin:\s*true/.test(snippet)
      if (resolveRouteLocaleChunks(routePath, { requiresAdmin: isAdminRoute }).length === 0) {
        coreEntries.add(resolved)
      }
    }

    const coreReachable = new Set<string>()
    const queue = Array.from(coreEntries)
    while (queue.length > 0) {
      const cur = queue.shift()!
      if (coreReachable.has(cur) || asyncChunkBoundaries.has(cur)) continue
      coreReachable.add(cur)
      for (const dep of graph.get(cur) ?? []) {
        if (!coreReachable.has(dep) && !asyncChunkBoundaries.has(dep)) {
          queue.push(dep)
        }
      }
    }

    const zhCore = splitLocaleMessages(zh as LocaleObject).core
    const enCore = splitLocaleMessages(en as LocaleObject).core
    const extractedPrefixes = [
      'admin',
      'adminAccessKeys',
      'payment.admin',
      'onboarding.admin',
      'home',
      'keyUsage',
      'setup',
      'team',
      'rewards',
      'channelMonitorV2',
      'channelMonitorV3',
    ]
    const prefixRe = new RegExp(
      `["'\`]((?:${extractedPrefixes.map((p) => p.replace(/\./g, '\\.')).join('|')})\\.[a-zA-Z0-9_.-]+)["'\`]`,
      'g'
    )

    const missingInCore: string[] = []
    for (const file of Array.from(coreReachable).sort()) {
      const text = fs.readFileSync(file, 'utf8')
      for (const match of text.matchAll(prefixRe)) {
        const key = match[1]
        if (key.endsWith('.')) continue // dynamic prefix concat like 'admin.users.roles.'
        if (!resolvePath(zh as LocaleObject, key).exists) continue // ignore non-i18n strings
        if (
          !resolvePath(zhCore, key).exists ||
          !resolvePath(enCore, key).exists
        ) {
          missingInCore.push(`${path.relative(srcRoot, file)} -> ${key}`)
        }
      }
    }

    expect(
      missingInCore,
      `Core-only reachable files reference extracted keys missing from core chunk:\n${missingInCore.join('\n')}`
    ).toEqual([])
  })
})
