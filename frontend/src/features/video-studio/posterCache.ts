import { shallowRef } from 'vue'

interface PosterEntry {
  readonly id: string
  readonly url: string
  expiresAt?: number
  users: number
  revoked: boolean
  timer?: ReturnType<typeof setTimeout>
}

export function createVideoPosterCache() {
  const version = shallowRef(0)
  const current = new Map<string, PosterEntry>()
  const entries = new Set<PosterEntry>()

  function revoke(entry: PosterEntry) {
    if (!entry.revoked || entry.users || !entry.url) return
    URL.revokeObjectURL(entry.url)
    entries.delete(entry)
  }
  function detach(entry: PosterEntry) {
    if (current.get(entry.id) === entry) current.delete(entry.id)
    entry.revoked = true
    clearTimeout(entry.timer)
    version.value += 1
    revoke(entry)
  }
  function invalidate(id: string) {
    const entry = current.get(id)
    if (entry) detach(entry)
  }
  function url(id: string) {
    version.value
    const entry = current.get(id)
    if (!entry) return ''
    if (entry.expiresAt !== undefined && entry.expiresAt <= Date.now()) {
      detach(entry)
      return ''
    }
    return entry.url
  }
  function retain(id: string) {
    const entry = current.get(id)
    if (!entry || (entry.expiresAt !== undefined && entry.expiresAt <= Date.now())) {
      if (entry) detach(entry)
      return () => {}
    }
    entry.users += 1
    let retained = true
    return () => {
      if (!retained) return
      retained = false
      entry.users -= 1
      revoke(entry)
    }
  }
  function scheduleExpiry(entry: PosterEntry, expiresAt?: number) {
    clearTimeout(entry.timer)
    entry.expiresAt = expiresAt
    if (expiresAt === undefined) return
    const remaining = expiresAt - Date.now()
    // Browsers clamp overflowing delays to a few milliseconds.
    entry.timer = setTimeout(() => {
      if (expiresAt > Date.now()) scheduleExpiry(entry, expiresAt)
      else detach(entry)
    }, Math.min(remaining, 2_147_483_647))
  }
  function updateExpiry(id: string, expiresAtISO?: string) {
    const entry = current.get(id)
    if (!entry) return false
    const expiresAt = expiresAtISO === undefined ? entry.expiresAt : Date.parse(expiresAtISO)
    if (expiresAt !== undefined && !(expiresAt > Date.now())) {
      detach(entry)
      return false
    }
    scheduleExpiry(entry, expiresAt)
    return true
  }
  function put(id: string, objectUrl: string, expiresAtISO?: string) {
    const expiresAt = expiresAtISO === undefined ? undefined : Date.parse(expiresAtISO)
    if (expiresAt !== undefined && (Number.isNaN(expiresAt) || expiresAt <= Date.now())) {
      invalidate(id)
      URL.revokeObjectURL(objectUrl)
      return false
    }
    const previous = current.get(id)
    const entry: PosterEntry = { id, url: objectUrl, expiresAt, users: 0, revoked: false }
    current.set(id, entry)
    entries.add(entry)
    if (previous) detach(previous)
    scheduleExpiry(entry, expiresAt)
    version.value += 1
    return true
  }
  function dispose() {
    current.clear()
    for (const entry of entries) {
      entry.revoked = true
      clearTimeout(entry.timer)
    }
    version.value += 1
    for (const entry of [...entries]) revoke(entry)
  }

  return { url, retain, put, updateExpiry, invalidate, dispose }
}

export type VideoPosterCache = ReturnType<typeof createVideoPosterCache>
