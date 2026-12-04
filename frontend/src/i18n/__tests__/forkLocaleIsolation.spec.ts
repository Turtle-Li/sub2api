import { afterEach, describe, expect, it, vi } from 'vitest'

import en, { upstreamLocale as enUpstream } from '../locales/en'
import {
  forkAdditive as enForkAdditive,
  forkAllowedOverrides as enAllowedOverrides,
  forkRemovedKeys as enRemovedKeys
} from '../locales/en/fork'
import { findForkLocaleConflicts, mergeForkLocale } from '../locales/forkMerge'
import { forkRemovedKeyShapes } from '../locales/forkManifest'
import zh, { upstreamLocale as zhUpstream } from '../locales/zh'
import {
  forkAdditive as zhForkAdditive,
  forkAllowedOverrides as zhAllowedOverrides,
  forkRemovedKeys as zhRemovedKeys
} from '../locales/zh/fork'
import baseline from './fixtures/phase0LocaleBaseline.json'

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function flatten(obj: Record<string, unknown>, prefix = '', out: Record<string, unknown> = {}): Record<string, unknown> {
  for (const key of Object.keys(obj).sort()) {
    const val = obj[key]
    const full = prefix ? `${prefix}.${key}` : key
    if (isPlainObject(val)) {
      flatten(val, full, out)
    } else {
      out[full] = val
    }
  }
  return out
}

function resolvePath(root: Record<string, unknown>, dotPath: string): { exists: boolean; value: unknown } {
  let current: unknown = root
  for (const segment of dotPath.split('.')) {
    if (!isPlainObject(current) || !Object.prototype.hasOwnProperty.call(current, segment)) {
      return { exists: false, value: undefined }
    }
    current = current[segment]
  }
  return { exists: true, value: current }
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('fork locale isolation & baseline parity', () => {
  it('produces English and Chinese locales 100% identical to the frozen pre-refactor baseline', () => {
    expect(flatten(en)).toEqual(baseline.en)
    expect(flatten(zh)).toEqual(baseline.zh)
  })

  it('reports zero undeclared overrides or type conflicts for en and zh', () => {
    expect(findForkLocaleConflicts(enUpstream, enForkAdditive, enAllowedOverrides, enRemovedKeys)).toEqual([])
    expect(findForkLocaleConflicts(zhUpstream, zhForkAdditive, zhAllowedOverrides, zhRemovedKeys)).toEqual([])
  })

  it('keeps allowedOverrides and removedKeys free of stale paths', () => {
    for (const [locale, upstream, additive, allowed, removed] of [
      ['en', enUpstream, enForkAdditive, enAllowedOverrides, enRemovedKeys],
      ['zh', zhUpstream, zhForkAdditive, zhAllowedOverrides, zhRemovedKeys]
    ] as const) {
      for (const path of allowed) {
        const up = resolvePath(upstream, path)
        const fk = resolvePath(additive, path)
        expect(up.exists && !isPlainObject(up.value), `${locale} allowedOverride "${path}" missing leaf in upstream`).toBe(true)
        expect(fk.exists && !isPlainObject(fk.value), `${locale} allowedOverride "${path}" missing leaf in forkAdditive`).toBe(true)
      }
      for (const path of removed) {
        const up = resolvePath(upstream, path)
        const expectedShape = forkRemovedKeyShapes[path]
        expect(expectedShape, `${locale} removedKey "${path}" missing frozen shape`).toBeDefined()
        expect(up.exists, `${locale} removedKey "${path}" missing in upstream`).toBe(true)
        if (expectedShape.kind === 'object') {
          expect(isPlainObject(up.value), `${locale} removedKey "${path}" should be an object in upstream`).toBe(true)
          expect(Object.keys(flatten(up.value as Record<string, unknown>)).sort()).toEqual(
            [...(expectedShape.leafKeys ?? [])].sort()
          )
        } else {
          expect(isPlainObject(up.value), `${locale} removedKey "${path}" should be a leaf in upstream`).toBe(false)
        }
      }
    }
  })
})

describe('forkMerge runtime safety and conflict diagnostics', () => {
  it('never throws on undeclared leaf override: preserves base value and logs console.error', () => {
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
    const base = { nav: { home: 'Home', help: 'Help' } }
    const fork = { nav: { home: 'Fork Home', rewards: 'Rewards' } }

    const conflicts = findForkLocaleConflicts(base, fork)
    expect(conflicts).toHaveLength(1)
    expect(conflicts[0]).toMatchObject({ path: 'nav.home', kind: 'undeclared_override' })

    const merged = mergeForkLocale(base, fork)
    expect(merged).toEqual({ nav: { home: 'Home', help: 'Help', rewards: 'Rewards' } })
    expect(errorSpy).toHaveBeenCalledTimes(1)
    expect(errorSpy.mock.calls[0][0]).toContain('nav.home')
    // Must not mutate inputs.
    expect(base).toEqual({ nav: { home: 'Home', help: 'Help' } })
  })

  it('applies override only when explicitly listed in allowedOverrides', () => {
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
    const base = { nav: { home: 'Home', help: 'Help' } }
    const fork = { nav: { home: 'Fork Home', rewards: 'Rewards' } }

    expect(findForkLocaleConflicts(base, fork, ['nav.home'])).toEqual([])
    const merged = mergeForkLocale(base, fork, ['nav.home'])
    expect(merged).toEqual({ nav: { home: 'Fork Home', help: 'Help', rewards: 'Rewards' } })
    expect(errorSpy).not.toHaveBeenCalled()
  })

  it('never throws on object/leaf type conflicts even if listed in allowedOverrides, and detects them in findForkLocaleConflicts', () => {
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
    const base = {
      payment: {
        bonus: { label: 'Bonus' },
        title: 'Payment'
      }
    }
    const fork = {
      payment: {
        bonus: 'Flat Bonus',
        title: { nested: 'Nested Payment' },
        extra: 'Extra'
      }
    }

    const conflicts = findForkLocaleConflicts(base, fork, ['payment.bonus', 'payment.title'])
    expect(conflicts).toHaveLength(2)
    expect(conflicts.map((c) => ({ path: c.path, kind: c.kind }))).toEqual([
      { path: 'payment.bonus', kind: 'type_mismatch' },
      { path: 'payment.title', kind: 'type_mismatch' }
    ])

    const merged = mergeForkLocale(base, fork, ['payment.bonus', 'payment.title'])
    expect(merged).toEqual({
      payment: {
        bonus: { label: 'Bonus' },
        title: 'Payment',
        extra: 'Extra'
      }
    })
    expect(errorSpy).toHaveBeenCalledTimes(2)
  })

  it('allows replacing a retired upstream subtree when explicitly declared in removedKeys', () => {
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
    const base = { payment: { rechargeBonus: { oldLeaf: 'Old' }, title: 'Pay' } }
    const fork = { payment: { rechargeBonus: 'Tier bonus' } }

    expect(findForkLocaleConflicts(base, fork, [], ['payment.rechargeBonus'])).toEqual([])
    const merged = mergeForkLocale(base, fork, [], ['payment.rechargeBonus'])
    expect(merged).toEqual({ payment: { rechargeBonus: 'Tier bonus', title: 'Pay' } })
    expect(errorSpy).not.toHaveBeenCalled()

    // Forward compatibility: if upstream already deleted the retired key, still succeeds silently.
    const futureMerged = mergeForkLocale({ payment: { title: 'Pay' } }, fork, [], ['payment.rechargeBonus'])
    expect(futureMerged).toEqual({ payment: { rechargeBonus: 'Tier bonus', title: 'Pay' } })
  })
})
