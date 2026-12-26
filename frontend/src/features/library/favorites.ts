import { computed, ref, watch } from 'vue'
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

export function useLibraryFavorites() {
  const authStore = useAuthStore()
  const activeKey = computed(() => storageKeyFor(authStore.user?.id))
  const favoriteIds = ref<string[]>(readFavoriteIds(activeKey.value))

  watch(activeKey, (nextKey) => {
    favoriteIds.value = readFavoriteIds(nextKey)
  })

  const favoriteSet = computed(() => new Set(favoriteIds.value))
  const favoriteCount = computed(() => favoriteIds.value.length)

  function isFavorite(id: string | undefined | null): boolean {
    if (!id) return false
    return favoriteSet.value.has(id)
  }

  function toggleFavorite(id: string): boolean {
    const clean = id.trim()
    if (!clean) return false
    const current = favoriteIds.value
    let next: string[]
    let added: boolean
    if (favoriteSet.value.has(clean)) {
      next = current.filter((item) => item !== clean)
      added = false
    } else {
      next = [clean, ...current].slice(0, MAX_FAVORITES)
      added = true
    }
    favoriteIds.value = next
    writeFavoriteIds(activeKey.value, next)
    return added
  }

  function clearFavorites() {
    favoriteIds.value = []
    writeFavoriteIds(activeKey.value, [])
  }

  return {
    favoriteIds,
    favoriteSet,
    favoriteCount,
    isFavorite,
    toggleFavorite,
    clearFavorites,
  }
}
