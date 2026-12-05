import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import type { PlaygroundSession } from '../types'

const httpMocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
}))

vi.mock('@/api/client', () => {
  const client = {
    get: httpMocks.get,
    post: httpMocks.post,
  }
  return {
    default: client,
    apiClient: client,
    buildApiUrl: (path: string) => `/api/v1${path}`,
  }
})

import { getPlaygroundUsage } from '@/api/playground'
import { useAuthStore } from '@/stores/auth'
import {
  clearUserSessions,
  listUserSessions,
  saveUserSession,
  setClearOnLogoutPreference,
} from '../storage'
import { createDefaultParams } from '../usePlaygroundStore'

function buildSession(userId: number, id: string, title: string, updatedAt: number): PlaygroundSession {
  const slot = {
    groupId: 1,
    modelName: 'claude-sonnet-4-6',
    protocol: 'anthropic_messages' as const,
    apiKeyId: 10,
    params: createDefaultParams(),
  }
  return {
    id,
    userId,
    title,
    mode: 'single',
    createdAt: 1000,
    updatedAt,
    slotA: { ...slot, params: { ...slot.params } },
    slotB: { ...slot, params: { ...slot.params } },
    messagesA: [],
    messagesB: [],
  }
}

describe('Playground API, storage fallback & real logout regressions', () => {
  const originalIndexedDB = globalThis.indexedDB

  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    localStorage.clear()
    httpMocks.post.mockResolvedValue({ data: { message: 'ok' } })
  })

  afterEach(() => {
    Object.defineProperty(globalThis, 'indexedDB', {
      value: originalIndexedDB,
      configurable: true,
      writable: true,
    })
    localStorage.clear()
  })

  it('P2-2: getPlaygroundUsage strips invalid response_id and forwards valid resp_* ids', async () => {
    httpMocks.get.mockResolvedValue({ data: { request_id: 'client:1' } })

    await getPlaygroundUsage('550e8400-e29b-41d4-a716-446655440000', 'not_a_valid_id')
    expect(httpMocks.get).toHaveBeenLastCalledWith(
      '/playground/usage/550e8400-e29b-41d4-a716-446655440000',
      expect.objectContaining({ params: {} })
    )

    await getPlaygroundUsage('550e8400-e29b-41d4-a716-446655440000', 'resp_valid_12345')
    expect(httpMocks.get).toHaveBeenLastCalledWith(
      '/playground/usage/550e8400-e29b-41d4-a716-446655440000',
      expect.objectContaining({ params: { response_id: 'resp_valid_12345' } })
    )
  })

  it('P1-6: real authAPI.logout() clears Playground sessions even when Pinia user is null and API removes auth_user first', async () => {
    await clearUserSessions(55)
    await saveUserSession(buildSession(55, 'sess_logout', 'Temp', 2000))
    expect((await listUserSessions(55)).map((s) => s.id)).toEqual(['sess_logout'])

    setClearOnLogoutPreference(true)
    const authStore = useAuthStore()
    // Pinia user is intentionally null; user ID only exists in localStorage[auth_user],
    // which real authAPI.logout() removes before authStore.clearAuth() runs.
    localStorage.setItem('auth_token', 'tok')
    localStorage.setItem('refresh_token', 'rtok')
    localStorage.setItem('auth_user', JSON.stringify({ id: 55, email: 'u55@test.local', role: 'user' }))
    expect(authStore.user).toBeNull()

    await authStore.logout()
    await Promise.resolve()
    await Promise.resolve()

    expect(localStorage.getItem('auth_user')).toBeNull()
    expect(await listUserSessions(55)).toEqual([])
  })

  it('P2-4: prunes both IndexedDB and memoryFallback to 100 sessions when saving 101 sessions', async () => {
    const backing = new Map<string, PlaygroundSession>()
    const fakeDB = {
      objectStoreNames: { contains: () => true },
      transaction: (_storeName: string, mode: string) => {
        if (mode === 'readonly') {
          return {
            objectStore: () => ({
              index: () => ({
                getAll: () => {
                  const req: Record<string, unknown> = {}
                  queueMicrotask(() => {
                    req.result = Array.from(backing.values())
                    if (typeof req.onsuccess === 'function') (req.onsuccess as () => void)()
                  })
                  return req
                },
              }),
            }),
          }
        }
        const tx: Record<string, unknown> = {
          objectStore: () => ({
            put: (val: PlaygroundSession) => {
              backing.set(val.id, val)
              queueMicrotask(() => {
                if (typeof tx.oncomplete === 'function') (tx.oncomplete as () => void)()
              })
            },
            delete: (id: string) => {
              backing.delete(id)
              queueMicrotask(() => {
                if (typeof tx.oncomplete === 'function') (tx.oncomplete as () => void)()
              })
            },
          }),
        }
        return tx
      },
    }

    Object.defineProperty(globalThis, 'indexedDB', {
      value: {
        open: () => {
          const req: Record<string, unknown> = {}
          queueMicrotask(() => {
            req.result = fakeDB
            if (typeof req.onsuccess === 'function') (req.onsuccess as () => void)()
          })
          return req
        },
      },
      configurable: true,
      writable: true,
    })

    vi.resetModules()
    const freshStorage = await import('../storage')
    for (let i = 1; i <= 101; i++) {
      await freshStorage.saveUserSession(buildSession(77, `s_${i}`, `Session ${i}`, i * 1000))
    }

    expect(backing.size).toBe(100)
    const listed = await freshStorage.listUserSessions(77)
    expect(listed).toHaveLength(100)
    expect(listed.some((s) => s.id === 's_1')).toBe(false)
    expect(listed[0].id).toBe('s_101')

    // Simulate Tab B pruning s_2 directly in the shared IndexedDB and adding s_102:
    // Tab A's listUserSessions must return exactly 100 sessions (never resurrect s_2 from memoryFallback).
    backing.delete('s_2')
    backing.set('s_102', buildSession(77, 's_102', 'Session 102', 102 * 1000))
    const tabAList = await freshStorage.listUserSessions(77)
    expect(tabAList).toHaveLength(100)
    expect(tabAList.some((s) => s.id === 's_2')).toBe(false)
    expect(tabAList[0].id).toBe('s_102')
  })

  it('P2-4: caps merged list at 100 when IndexedDB holds 100 sessions and the 101st hits QuotaExceededError', async () => {
    const backing = new Map<string, PlaygroundSession>()
    for (let i = 1; i <= 100; i++) {
      backing.set(`idb_${i}`, buildSession(99, `idb_${i}`, `Saved ${i}`, i * 1000))
    }

    const fakeDB = {
      objectStoreNames: { contains: () => true },
      transaction: (_storeName: string, mode: string) => {
        if (mode === 'readonly') {
          return {
            objectStore: () => ({
              index: () => ({
                getAll: () => {
                  const req: Record<string, unknown> = {}
                  queueMicrotask(() => {
                    req.result = Array.from(backing.values())
                    if (typeof req.onsuccess === 'function') (req.onsuccess as () => void)()
                  })
                  return req
                },
              }),
            }),
          }
        }
        const tx: Record<string, unknown> = {
          objectStore: () => ({
            put: () => {
              queueMicrotask(() => {
                tx.error = new DOMException('Quota exceeded', 'QuotaExceededError')
                if (typeof tx.onerror === 'function') (tx.onerror as () => void)()
              })
            },
          }),
        }
        return tx
      },
    }

    Object.defineProperty(globalThis, 'indexedDB', {
      value: {
        open: () => {
          const req: Record<string, unknown> = {}
          queueMicrotask(() => {
            req.result = fakeDB
            if (typeof req.onsuccess === 'function') (req.onsuccess as () => void)()
          })
          return req
        },
      },
      configurable: true,
      writable: true,
    })

    vi.resetModules()
    const freshStorage = await import('../storage')
    const saveRes = await freshStorage.saveUserSession(
      buildSession(99, 'mem_101', 'Quota Fallback 101', 101 * 1000)
    )
    expect(saveRes.ok).toBe(false)
    expect(saveRes.quotaExceeded).toBe(true)

    const merged = await freshStorage.listUserSessions(99)
    expect(merged).toHaveLength(100)
    expect(merged[0].id).toBe('mem_101')
    expect(merged.some((s) => s.id === 'idb_1')).toBe(false)
  })

  it('P2-4: listUserSessions merges fresher memoryFallback snapshot when IndexedDB write fails with QuotaExceededError', async () => {
    const staleRecord = buildSession(88, 'sess_quota', 'Old Title', 1000)

    const fakeDB = {
      objectStoreNames: { contains: () => true },
      transaction: (_storeName: string, mode: string) => {
        if (mode === 'readonly') {
          return {
            objectStore: () => ({
              index: () => ({
                getAll: () => {
                  const req: Record<string, unknown> = {}
                  queueMicrotask(() => {
                    req.result = [staleRecord]
                    if (typeof req.onsuccess === 'function') (req.onsuccess as () => void)()
                  })
                  return req
                },
              }),
            }),
          }
        }
        const tx: Record<string, unknown> = {
          objectStore: () => ({
            put: () => {
              queueMicrotask(() => {
                tx.error = new DOMException('Quota exceeded', 'QuotaExceededError')
                if (typeof tx.onerror === 'function') (tx.onerror as () => void)()
              })
            },
          }),
        }
        return tx
      },
    }

    Object.defineProperty(globalThis, 'indexedDB', {
      value: {
        open: () => {
          const req: Record<string, unknown> = {}
          queueMicrotask(() => {
            req.result = fakeDB
            if (typeof req.onsuccess === 'function') (req.onsuccess as () => void)()
          })
          return req
        },
      },
      configurable: true,
      writable: true,
    })

    vi.resetModules()
    const freshStorage = await import('../storage')
    const newerRecord = buildSession(88, 'sess_quota', 'Fresh Unpersisted Title', 5000)

    const saveRes = await freshStorage.saveUserSession(newerRecord)
    expect(saveRes.ok).toBe(false)
    expect(saveRes.quotaExceeded).toBe(true)

    const sessions = await freshStorage.listUserSessions(88)
    expect(sessions).toHaveLength(1)
    expect(sessions[0].title).toBe('Fresh Unpersisted Title')
    expect(sessions[0].updatedAt).toBe(5000)
  })
})
