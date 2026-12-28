import { afterEach, describe, expect, it, vi } from 'vitest'
import type { LibraryListParams, LibraryPage } from '@/api/library'
import {
  cacheLibraryList, cacheLibraryMeta, clearLibraryListCache, libraryListKey,
  readLibraryList, readLibraryMeta,
} from '../listCache'

const page: LibraryPage = { tab: 'skills', enabled: true, items: [], page: 1, page_size: 24, has_more: false, total: 0 }

describe('library session cache', () => {
  afterEach(() => {
    clearLibraryListCache()
    vi.useRealTimers()
  })

  it('按用户及全部筛选项分区，忽略属性顺序和追加页码', () => {
    const params: LibraryListParams = {
      tab: 'skills', q: 'a|b', cat: 'a', badge: 'b', kind: 'c', tag: 'd', platform: 'e',
      track: 'f', tone: 'g', sort: 'stars', ab_only: false, has_video: true, page_size: 24,
    }
    const key = libraryListKey(1, params)
    expect(libraryListKey(2, params)).not.toBe(key)
    expect(libraryListKey(1, { page: 3, ...params })).toBe(key)
    expect(libraryListKey(1, Object.fromEntries(Object.entries(params).reverse()) as LibraryListParams)).toBe(key)
    for (const field of Object.keys(params)) {
      expect(libraryListKey(1, { ...params, [field]: undefined })).not.toBe(key)
    }
  })

  it('45 秒需要重验，3 分钟硬过期，读取不续期', () => {
    vi.useFakeTimers()
    cacheLibraryList('a', page)
    cacheLibraryMeta(1, { enabled: true, counts: {} })
    expect(readLibraryMeta(2)).toBeUndefined()
    vi.advanceTimersByTime(44_999)
    expect(readLibraryList('a')?.stale).toBe(false)
    vi.advanceTimersByTime(1)
    expect(readLibraryList('a')?.stale).toBe(true)
    expect(readLibraryMeta(1)?.enabled).toBe(true)
    vi.advanceTimersByTime(135_000)
    expect(readLibraryMeta(1)).toBeUndefined()
    expect(readLibraryList('a')).toBeUndefined()
  })

  it('40 条 LRU 保留刚读取的旧条目和多页列表', () => {
    const merged = { ...page, page: 2 }
    cacheLibraryList('0', merged, page)
    for (let i = 1; i < 40; i++) cacheLibraryList(String(i), page)
    expect(readLibraryList('0')?.firstPage).toBe(page)
    cacheLibraryList('40', page)
    expect(readLibraryList('1')).toBeUndefined()
    expect(readLibraryList('0')?.page).toBe(merged)
  })
})
