import type { PlaygroundSession } from './types'

const DB_NAME = 'sub2api_playground_v1'
const DB_VERSION = 1
const STORE_SESSIONS = 'sessions'
const MAX_SESSIONS_PER_USER = 100
const CLEAR_ON_LOGOUT_KEY = 'sub2api_playground_clear_on_logout'
const BROADCAST_CHANNEL_NAME = 'sub2api_playground_sync'

export interface PlaygroundSyncEvent {
  type: 'sessions_updated' | 'session_deleted' | 'sessions_cleared'
  userId: number
  sessionId?: string
}

let dbPromise: Promise<IDBDatabase> | null = null
const memoryFallback = new Map<string, PlaygroundSession>()

function hasIndexedDB(): boolean {
  return typeof indexedDB !== 'undefined'
}

function openDB(): Promise<IDBDatabase> {
  if (!hasIndexedDB()) {
    return Promise.reject(new Error('IndexedDB unavailable'))
  }
  if (!dbPromise) {
    dbPromise = new Promise<IDBDatabase>((resolve, reject) => {
      const req = indexedDB.open(DB_NAME, DB_VERSION)
      req.onupgradeneeded = () => {
        const db = req.result
        if (!db.objectStoreNames.contains(STORE_SESSIONS)) {
          const store = db.createObjectStore(STORE_SESSIONS, { keyPath: 'id' })
          store.createIndex('userId', 'userId', { unique: false })
          store.createIndex('userId_updatedAt', ['userId', 'updatedAt'], { unique: false })
        }
      }
      req.onsuccess = () => resolve(req.result)
      req.onerror = () => {
        dbPromise = null
        reject(req.error || new Error('Failed to open IndexedDB'))
      }
    })
  }
  return dbPromise
}

function cloneForStorage<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T
}

export function getClearOnLogoutPreference(): boolean {
  try {
    return localStorage.getItem(CLEAR_ON_LOGOUT_KEY) === '1'
  } catch {
    return false
  }
}

export function setClearOnLogoutPreference(enabled: boolean): void {
  try {
    if (enabled) {
      localStorage.setItem(CLEAR_ON_LOGOUT_KEY, '1')
    } else {
      localStorage.removeItem(CLEAR_ON_LOGOUT_KEY)
    }
  } catch {
    // Ignore storage privacy restrictions
  }
}

export function broadcastPlaygroundSync(event: PlaygroundSyncEvent): void {
  if (typeof BroadcastChannel === 'undefined') return
  try {
    const channel = new BroadcastChannel(BROADCAST_CHANNEL_NAME)
    channel.postMessage(event)
    channel.close()
  } catch {
    // Ignore unsupported environments
  }
}

export function subscribePlaygroundSync(
  handler: (event: PlaygroundSyncEvent) => void
): () => void {
  if (typeof BroadcastChannel === 'undefined') return () => {}
  try {
    const channel = new BroadcastChannel(BROADCAST_CHANNEL_NAME)
    channel.onmessage = (e: MessageEvent<PlaygroundSyncEvent>) => {
      if (e.data && typeof e.data === 'object') {
        if (e.data.type === 'sessions_cleared') {
          for (const [id, session] of memoryFallback.entries()) {
            if (session.userId === e.data.userId) {
              memoryFallback.delete(id)
            }
          }
        } else if (e.data.type === 'session_deleted' && e.data.sessionId) {
          const cached = memoryFallback.get(e.data.sessionId)
          if (cached?.userId === e.data.userId) {
            memoryFallback.delete(e.data.sessionId)
          }
        }
        handler(e.data)
      }
    }
    return () => channel.close()
  } catch {
    return () => {}
  }
}

export async function listUserSessions(userId: number): Promise<PlaygroundSession[]> {
  if (!userId || userId <= 0) return []
  const merged = new Map<string, PlaygroundSession>()

  try {
    const db = await openDB()
    const items = await new Promise<PlaygroundSession[]>((resolve, reject) => {
      const tx = db.transaction(STORE_SESSIONS, 'readonly')
      const store = tx.objectStore(STORE_SESSIONS)
      const index = store.index('userId')
      const query = typeof IDBKeyRange !== 'undefined' ? IDBKeyRange.only(userId) : userId
      const req = index.getAll(query)
      req.onsuccess = () => resolve((req.result as PlaygroundSession[]) || [])
      req.onerror = () => reject(req.error)
    })
    for (const item of items) {
      if (item.userId === userId) {
        merged.set(item.id, item)
      }
    }
  } catch {
    // Fall through to memory fallback
  }

  // Merge fresher in-memory snapshots so QuotaExceededError on write never reverts reads to stale IDB state.
  for (const snapshot of memoryFallback.values()) {
    if (snapshot.userId !== userId) continue
    const existing = merged.get(snapshot.id)
    if (!existing || snapshot.updatedAt >= existing.updatedAt) {
      merged.set(snapshot.id, cloneForStorage(snapshot))
    }
  }

  return Array.from(merged.values())
    .sort((a, b) => b.updatedAt - a.updatedAt)
    .slice(0, MAX_SESSIONS_PER_USER)
}

function pruneMemoryFallbackForUser(userId: number): void {
  const userSnapshots: PlaygroundSession[] = []
  for (const snapshot of memoryFallback.values()) {
    if (snapshot.userId === userId) {
      userSnapshots.push(snapshot)
    }
  }
  if (userSnapshots.length <= MAX_SESSIONS_PER_USER) return
  userSnapshots.sort((a, b) => b.updatedAt - a.updatedAt)
  for (const stale of userSnapshots.slice(MAX_SESSIONS_PER_USER)) {
    memoryFallback.delete(stale.id)
  }
}

async function pruneExcessUserSessions(db: IDBDatabase, userId: number): Promise<void> {
  const dbItems = await new Promise<PlaygroundSession[]>((resolve, reject) => {
    const tx = db.transaction(STORE_SESSIONS, 'readonly')
    const store = tx.objectStore(STORE_SESSIONS)
    const index = store.index('userId')
    const query = typeof IDBKeyRange !== 'undefined' ? IDBKeyRange.only(userId) : userId
    const req = index.getAll(query)
    req.onsuccess = () => resolve((req.result as PlaygroundSession[]) || [])
    req.onerror = () => reject(req.error)
  })
  const owned = dbItems
    .filter((item) => item.userId === userId)
    .sort((a, b) => b.updatedAt - a.updatedAt)
  if (owned.length <= MAX_SESSIONS_PER_USER) return
  const toDelete = owned.slice(MAX_SESSIONS_PER_USER)
  for (const session of toDelete) {
    memoryFallback.delete(session.id)
  }
  await new Promise<void>((resolve, reject) => {
    const tx = db.transaction(STORE_SESSIONS, 'readwrite')
    const store = tx.objectStore(STORE_SESSIONS)
    for (const session of toDelete) {
      store.delete(session.id)
    }
    tx.oncomplete = () => resolve()
    tx.onerror = () => reject(tx.error)
  })
}

export async function saveUserSession(
  session: PlaygroundSession
): Promise<{ ok: boolean; quotaExceeded?: boolean }> {
  if (!session.userId || session.userId <= 0) return { ok: false }
  const snapshot = cloneForStorage(session)
  memoryFallback.set(snapshot.id, snapshot)

  try {
    const db = await openDB()
    await new Promise<void>((resolve, reject) => {
      const tx = db.transaction(STORE_SESSIONS, 'readwrite')
      tx.objectStore(STORE_SESSIONS).put(snapshot)
      tx.oncomplete = () => resolve()
      tx.onerror = () => reject(tx.error)
    })
    await pruneExcessUserSessions(db, snapshot.userId)
    // Once safely persisted in IndexedDB, drop the in-memory shadow copy so cross-tab
    // prunes/deletes can never resurrect an already-persisted session from another tab's memory.
    memoryFallback.delete(snapshot.id)
    pruneMemoryFallbackForUser(snapshot.userId)
    broadcastPlaygroundSync({
      type: 'sessions_updated',
      userId: snapshot.userId,
      sessionId: snapshot.id,
    })
    return { ok: true }
  } catch (err) {
    pruneMemoryFallbackForUser(snapshot.userId)
    const isQuota =
      err instanceof DOMException &&
      (err.name === 'QuotaExceededError' || err.code === 22 || err.code === 1014)
    return { ok: false, quotaExceeded: isQuota }
  }
}

export async function deleteUserSession(userId: number, sessionId: string): Promise<void> {
  const cached = memoryFallback.get(sessionId)
  if (cached?.userId === userId) {
    memoryFallback.delete(sessionId)
  }
  try {
    const db = await openDB()
    await new Promise<void>((resolve, reject) => {
      const tx = db.transaction(STORE_SESSIONS, 'readwrite')
      const store = tx.objectStore(STORE_SESSIONS)
      const getReq = store.get(sessionId)
      getReq.onsuccess = () => {
        const record = getReq.result as PlaygroundSession | undefined
        if (record && record.userId === userId) {
          store.delete(sessionId)
        }
      }
      tx.oncomplete = () => resolve()
      tx.onerror = () => reject(tx.error)
    })
    broadcastPlaygroundSync({ type: 'session_deleted', userId, sessionId })
  } catch {
    // Fallback already updated
  }
}

export async function clearUserSessions(userId: number): Promise<void> {
  for (const [id, session] of memoryFallback.entries()) {
    if (session.userId === userId) {
      memoryFallback.delete(id)
    }
  }
  try {
    const db = await openDB()
    const sessions = await listUserSessions(userId)
    await new Promise<void>((resolve, reject) => {
      const tx = db.transaction(STORE_SESSIONS, 'readwrite')
      const store = tx.objectStore(STORE_SESSIONS)
      for (const session of sessions) {
        store.delete(session.id)
      }
      tx.oncomplete = () => resolve()
      tx.onerror = () => reject(tx.error)
    })
    broadcastPlaygroundSync({ type: 'sessions_cleared', userId })
  } catch {
    // Fallback already cleared
  }
}
