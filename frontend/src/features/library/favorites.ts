import { computed, effectScope, getCurrentScope, onScopeDispose, ref, watch } from 'vue'
import { libraryCommunityApi as api, communityError } from '@/api/libraryCommunity'
import { useAuthStore } from '@/stores/auth'

const STORAGE_PREFIX = 'ttapi:library:favorites:v1:'
const MAX_FAVORITES = 300

function storageKeyFor(userId: number | string | undefined): string {
  const safe = userId ? String(userId).replace(/[^A-Za-z0-9_-]/g, '') : 'anon'
  return `${STORAGE_PREFIX}${safe || 'anon'}`
}

function readFavoriteIds(key: string): string[] {
  try {
    const raw = window.localStorage.getItem(key)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    const seen = new Set<string>()
    const out: string[] = []
    for (const item of parsed) {
      if (typeof item !== 'string') continue
      const trimmed = item.trim()
      if (!trimmed || seen.has(trimmed)) continue
      seen.add(trimmed)
      out.push(trimmed)
      if (out.length >= MAX_FAVORITES) break
    }
    return out
  } catch {
    return []
  }
}

function writeFavoriteIds(key: string, ids: readonly string[]) {
  try {
    if (ids.length === 0) {
      window.localStorage.removeItem(key)
      return
    }
    window.localStorage.setItem(key, JSON.stringify(ids.slice(0, MAX_FAVORITES)))
  } catch {
    // Ignore storage quota or private mode restrictions.
  }
}

const validId = /^(?:(?:skill|ad|aso|guide|dir):[A-Za-z0-9._-]{1,128}|cskill:(?:gh|orig)-[a-z0-9]{6,32})$/

function createFavorites(auth: ReturnType<typeof useAuthStore>) {
  const owner = computed(() => auth.user?.id)
  const confirmed = ref<string[]>([])
  const pending = ref<{ id: string; add: boolean }[]>([])
  const local = ref<string[]>([])
  const cloudSynced = ref(false)
  const syncError = ref('')
  const favoriteIds = computed(() => {
    let ids = confirmed.value
    for (const op of pending.value) {
      ids = ids.filter(id => id !== op.id)
      if (op.add) ids.unshift(op.id)
    }
    return ids
  })
  const favoriteSet = computed(() => new Set(favoriteIds.value))
  const favoriteCount = computed(() => favoriteIds.value.length)
  const unmigrated = computed(() => local.value.filter(id => !cloudSynced.value || !confirmed.value.includes(id)))
  const pendingLocalMigrationCount = computed(() => unmigrated.value.length)
  let generation = 0
  let queue = Promise.resolve()
  let loaded = false
  let hasSnapshot = false

  function legacyKeys(uid: number) {
    return [storageKeyFor(uid), storageKeyFor(undefined)]
  }

  function readLocal(uid: number) {
    return [...new Set(legacyKeys(uid).flatMap(readFavoriteIds).filter(id => validId.test(id)))]
  }

  // Keep optimistic mutations ordered; a late reply must never overwrite a different account.
  function enqueue(action: (uid: number, current: () => boolean) => Promise<void>, mutation = false) {
    const uid = owner.value
    if (!uid) return Promise.resolve(false)
    const session = generation
    const current = () => generation === session && owner.value === uid
    const run = queue.then(async () => {
      if (!current()) return false
      try {
        await action(uid, current)
        if (current()) {
          syncError.value = ''
          cloudSynced.value = loaded
        }
        return current()
      } catch (error) {
        if (current()) {
          syncError.value = communityError(error)
          cloudSynced.value = false
          loaded = false
        }
        return false
      } finally {
        if (mutation && current()) pending.value.shift()
      }
    })
    queue = run.then(() => undefined)
    return run
  }

  async function load(uid: number, current: () => boolean) {
    const { item_ids } = await api.favorites(uid)
    if (!current()) return
    confirmed.value = item_ids
    local.value = readLocal(uid)
    hasSnapshot = loaded = true
  }

  function refreshFavorites() {
    return enqueue(load)
  }

  watch(owner, uid => {
    generation++
    queue = Promise.resolve()
    pending.value = []
    syncError.value = ''
    hasSnapshot = loaded = cloudSynced.value = false
    confirmed.value = uid ? [] : readFavoriteIds(storageKeyFor(undefined))
    local.value = uid ? readLocal(uid) : []
    if (uid) void refreshFavorites()
  }, { immediate: true, flush: 'sync' })

  function migrateLocalFavorites() {
    return enqueue(async (uid, current) => {
      if (!loaded) await load(uid, current)
      if (!current()) return
      const ids = readLocal(uid)
      const missing = ids.filter(id => !confirmed.value.includes(id))
      if (missing.length) await api.importFavorites(missing, uid)
      if (!current()) return
      await load(uid, current)
      if (!current()) return
      for (const key of legacyKeys(uid)) {
        const remaining = readFavoriteIds(key).filter(id => !confirmed.value.includes(id))
        writeFavoriteIds(key, remaining)
      }
      local.value = readLocal(uid)
    })
  }

  function isFavorite(id: string | undefined | null) {
    return !!id && favoriteSet.value.has(id)
  }

  function toggleFavorite(raw: string) {
    const id = raw.trim()
    if (!validId.test(id)) return false
    const add = !isFavorite(id)
    if (!owner.value) {
      confirmed.value = add ? [id, ...confirmed.value].slice(0, MAX_FAVORITES)
        : confirmed.value.filter(v => v !== id)
      writeFavoriteIds(storageKeyFor(undefined), confirmed.value)
      return add
    }
    pending.value.push({ id, add })
    void enqueue(async (uid, current) => {
      if (!loaded) {
        try {
          await load(uid, current)
        } catch (error) {
          // Before the first cloud snapshot, keep new bookmarks available for a later import.
          if (current() && !hasSnapshot) {
            const key = storageKeyFor(uid)
            const saved = readFavoriteIds(key).filter(value => value !== id)
            if (add) saved.unshift(id)
            writeFavoriteIds(key, saved)
            confirmed.value = saved
            local.value = readLocal(uid)
          }
          throw error
        }
      }
      if (!current()) return
      await api.favorite(id, add, uid)
      if (!current()) return
      confirmed.value = confirmed.value.filter(v => v !== id)
      if (add) confirmed.value.unshift(id)
    }, true)
    return add
  }

  function clearFavorites() {
    if (!owner.value) {
      confirmed.value = []
      writeFavoriteIds(storageKeyFor(undefined), [])
      return
    }
    for (const id of [...favoriteIds.value]) toggleFavorite(id)
    return queue
  }

  return {
    favoriteIds, favoriteSet, favoriteCount, isFavorite, toggleFavorite, clearFavorites,
    pendingLocalMigrationCount, migrateLocalFavorites, cloudSynced, refreshFavorites, syncError,
  }
}

type FavoriteSession = {
  state: ReturnType<typeof createFavorites>
  scope: ReturnType<typeof effectScope>
  consumers: number
}
const sessions = new WeakMap<ReturnType<typeof useAuthStore>, FavoriteSession>()

export function useLibraryFavorites() {
  const auth = useAuthStore()
  let session = sessions.get(auth)
  if (!session) {
    const scope = effectScope(true)
    session = { state: scope.run(() => createFavorites(auth))!, scope, consumers: 0 }
    sessions.set(auth, session)
  }
  if (getCurrentScope()) {
    const active = session
    active.consumers++
    onScopeDispose(() => {
      if (--active.consumers === 0) {
        active.scope.stop()
        sessions.delete(auth)
      }
    })
  }
  return session.state
}
