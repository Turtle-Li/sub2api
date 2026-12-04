export type LocaleObject = Record<string, unknown>

export type ForkLocaleConflictKind = 'undeclared_override' | 'type_mismatch'

export interface ForkLocaleConflict {
  path: string
  kind: ForkLocaleConflictKind
  baseType: string
  forkType: string
  message: string
}

const FORBIDDEN_KEYS = new Set(['__proto__', 'constructor', 'prototype'])

function isPlainObject(value: unknown): value is LocaleObject {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function describeValueType(value: unknown): string {
  if (value === null) return 'null'
  if (Array.isArray(value)) return 'array'
  if (isPlainObject(value)) return 'object'
  return typeof value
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

function deletePath(target: LocaleObject, dotPath: string): void {
  const segments = dotPath.split('.').filter(Boolean)
  if (segments.length === 0) return

  let current: LocaleObject = target
  for (let i = 0; i < segments.length - 1; i += 1) {
    const segment = segments[i]
    if (FORBIDDEN_KEYS.has(segment) || !hasOwn(current, segment)) {
      return
    }
    const next = current[segment]
    if (!isPlainObject(next)) {
      return
    }
    current = next
  }

  const leaf = segments[segments.length - 1]
  if (FORBIDDEN_KEYS.has(leaf) || !hasOwn(current, leaf)) {
    return
  }
  delete current[leaf]
}

function applyRemovedKeys(base: LocaleObject, removedKeys?: readonly string[]): LocaleObject {
  const cloned = isPlainObject(base) ? (cloneValue(base) as LocaleObject) : {}
  if (removedKeys) {
    for (const dotPath of removedKeys) {
      if (typeof dotPath === 'string' && dotPath.length > 0) {
        deletePath(cloned, dotPath)
      }
    }
  }
  return cloned
}

function collectConflicts(
  base: LocaleObject,
  forkAdditive: LocaleObject,
  allowed: ReadonlySet<string>,
  prefix: string,
  out: ForkLocaleConflict[]
): void {
  for (const [key, forkVal] of Object.entries(forkAdditive)) {
    if (FORBIDDEN_KEYS.has(key)) continue
    const path = prefix ? `${prefix}.${key}` : key
    if (!hasOwn(base, key)) {
      continue
    }

    const baseVal = base[key]
    const baseIsObj = isPlainObject(baseVal)
    const forkIsObj = isPlainObject(forkVal)

    if (baseIsObj && forkIsObj) {
      collectConflicts(baseVal, forkVal, allowed, path, out)
      continue
    }

    if (baseIsObj !== forkIsObj) {
      const baseType = describeValueType(baseVal)
      const forkType = describeValueType(forkVal)
      out.push({
        path,
        kind: 'type_mismatch',
        baseType,
        forkType,
        message: `[i18n/forkMerge] Type conflict at "${path}": base is ${baseType}, fork is ${forkType}`
      })
      continue
    }

    if (!allowed.has(path)) {
      const baseType = describeValueType(baseVal)
      const forkType = describeValueType(forkVal)
      out.push({
        path,
        kind: 'undeclared_override',
        baseType,
        forkType,
        message: `[i18n/forkMerge] Undeclared override at "${path}": key already exists in base locale`
      })
    }
  }
}

function mergeInto(
  target: LocaleObject,
  forkAdditive: LocaleObject,
  allowed: ReadonlySet<string>,
  prefix: string
): void {
  for (const [key, forkVal] of Object.entries(forkAdditive)) {
    if (FORBIDDEN_KEYS.has(key)) continue
    const path = prefix ? `${prefix}.${key}` : key

    if (!hasOwn(target, key)) {
      target[key] = cloneValue(forkVal)
      continue
    }

    const baseVal = target[key]
    const baseIsObj = isPlainObject(baseVal)
    const forkIsObj = isPlainObject(forkVal)

    if (baseIsObj && forkIsObj) {
      mergeInto(baseVal, forkVal, allowed, path)
      continue
    }

    if (baseIsObj !== forkIsObj) {
      console.error(
        `[i18n/forkMerge] Keeping base value at "${path}" due to type conflict (base=${describeValueType(baseVal)}, fork=${describeValueType(forkVal)})`
      )
      continue
    }

    if (allowed.has(path)) {
      target[key] = cloneValue(forkVal)
      continue
    }

    console.error(
      `[i18n/forkMerge] Keeping base value at "${path}" because override is not declared in allowedOverrides`
    )
  }
}

/**
 * Pure diagnostic helper for tests: reports every undeclared leaf override and
 * object/leaf type mismatch between base (after optional removedKeys) and forkAdditive.
 */
export function findForkLocaleConflicts(
  base: LocaleObject,
  forkAdditive: LocaleObject,
  allowedOverrides?: readonly string[],
  removedKeys?: readonly string[]
): ForkLocaleConflict[] {
  const conflicts: ForkLocaleConflict[] = []
  if (!isPlainObject(base) || !isPlainObject(forkAdditive)) {
    return conflicts
  }
  const effectiveBase = removedKeys ? applyRemovedKeys(base, removedKeys) : base
  const allowed = new Set(allowedOverrides ?? [])
  collectConflicts(effectiveBase, forkAdditive, allowed, '', conflicts)
  return conflicts.sort((a, b) => a.path.localeCompare(b.path))
}

/**
 * Runtime-safe locale merger that NEVER throws in production.
 *
 * - Recursively merges forkAdditive into a deep clone of base.
 * - Undeclared leaf overrides and object/leaf type conflicts deterministically
 *   preserve the base value and log a console.error warning instead of throwing.
 * - Optional removedKeys strips explicitly retired upstream paths before merging.
 */
export function mergeForkLocale(
  base: LocaleObject,
  forkAdditive: LocaleObject,
  allowedOverrides?: readonly string[],
  removedKeys?: readonly string[]
): Record<string, any> {
  const result = applyRemovedKeys(base, removedKeys)

  if (isPlainObject(forkAdditive)) {
    const allowed = new Set(allowedOverrides ?? [])
    mergeInto(result, forkAdditive, allowed, '')
  }

  return result
}
