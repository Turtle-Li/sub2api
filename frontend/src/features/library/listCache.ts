import type { LibraryListParams, LibraryMeta, LibraryPage } from '@/api/library'

const ttl = 180_000
const freshFor = 45_000
const capacity = 40

type ListEntry = {
  savedAt: number
  page: LibraryPage
  firstPage: LibraryPage
}

const lists = new Map<string, ListEntry>()
const metadata = new Map<number, { savedAt: number; value: LibraryMeta }>()
let generation = 0

export function libraryCacheGeneration() {
  return generation
}

export function libraryListKey(userId: number, p: LibraryListParams) {
  return JSON.stringify([
    userId, p.tab, p.q, p.cat, p.badge, p.kind, p.tag, p.platform, p.track, p.tone,
    p.sort, p.ab_only, p.has_video, p.page_size, p.tier,
  ])
}

export function readLibraryList(key: string) {
  const entry = lists.get(key)
  if (!entry) return
  const age = Date.now() - entry.savedAt
  lists.delete(key)
  if (age >= ttl) return
  lists.set(key, entry)
  return { ...entry, stale: age >= freshFor }
}

export function cacheLibraryList(key: string, page: LibraryPage, firstPage = page) {
  lists.delete(key)
  lists.set(key, { savedAt: Date.now(), page, firstPage })
  if (lists.size > capacity) lists.delete(lists.keys().next().value!)
}

export function readLibraryMeta(userId: number) {
  const entry = metadata.get(userId)
  if (!entry) return
  if (Date.now() - entry.savedAt < ttl) return entry.value
  metadata.delete(userId)
}

export function cacheLibraryMeta(userId: number, value: LibraryMeta) {
  metadata.set(userId, { value, savedAt: Date.now() })
}

export function clearLibraryListCache() {
  generation++
  lists.clear()
  metadata.clear()
}
