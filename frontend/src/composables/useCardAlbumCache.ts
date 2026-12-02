import { readonly, ref } from 'vue'
import { getActivePinia } from 'pinia'
import { rewardsAPI } from '@/api/rewards'
import { useAuthStore } from '@/stores/auth'
import type { CardCatalogItem, CardsOverview } from '@/types/rewards'

const CATALOG_CACHE_KEY = 'sub2_card_catalog_v2'
const OVERVIEW_CACHE_PREFIX = 'sub2_card_overview_v2_'
const MEMORY_FRESH_MS = 20_000
const STORAGE_FRESH_MS = 120_000

export interface DefaultCardSeriesSkeleton {
  series_key: string
  name: string
  code_prefix: string
  total: number
}

/**
 * Static chapter metadata matching backend defaults so cold-start opens never flash
 * an empty grey slab or lose the top chapter ribbon before the API responds.
 */
export const DEFAULT_CARD_SERIES_SKELETON: DefaultCardSeriesSkeleton[] = [
  { series_key: 'protocol_chronicles', name: '协议与状态码', code_prefix: 'P', total: 15 },
  { series_key: 'neural_pantheon', name: '算力圣殿', code_prefix: 'N', total: 15 },
  { series_key: 'midnight_coder', name: '深夜码农物语', code_prefix: 'D', total: 15 },
  { series_key: 'compute_meadow', name: '算力农庄秘境', code_prefix: 'F', total: 15 },
  { series_key: 'arcade_relics', name: '摸鱼街机与龟壳圣物', code_prefix: 'A', total: 15 },
]

const cachedOverview = ref<CardsOverview | null>(null)
const cachedCatalog = ref<CardCatalogItem[]>([])
const cachedCatalogRevision = ref<number | null>(null)
const loadingAlbum = ref(false)
const lastFetchedAt = ref(0)
let cachedOwnerId: number | null = null
let inFlightPromise: Promise<CardsOverview | null> | null = null
let chunkPreloadPromise: Promise<unknown> | null = null

function resolveCurrentUserId(): number | null {
  try {
    if (!getActivePinia()) return null
    const authStore = useAuthStore()
    return typeof authStore.user?.id === 'number' ? authStore.user.id : null
  } catch {
    return null
  }
}

function readCachedCatalog(): { revision: number; items: CardCatalogItem[] } | null {
  if (typeof window === 'undefined') return null
  try {
    const raw = window.sessionStorage.getItem(CATALOG_CACHE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw)
    if (typeof parsed?.revision === 'number' && Array.isArray(parsed?.items) && parsed.items.length > 0) {
      return parsed
    }
  } catch {
    // ignore storage errors
  }
  return null
}

function writeCachedCatalog(revision: number, items: CardCatalogItem[]) {
  if (typeof window === 'undefined') return
  try {
    window.sessionStorage.setItem(CATALOG_CACHE_KEY, JSON.stringify({ revision, items }))
  } catch {
    // ignore quota errors
  }
}

function readCachedOverview(userId: number | null): { fetchedAt: number; data: CardsOverview } | null {
  if (typeof window === 'undefined' || userId === null) return null
  try {
    const raw = window.sessionStorage.getItem(`${OVERVIEW_CACHE_PREFIX}${userId}`)
    if (!raw) return null
    const parsed = JSON.parse(raw)
    if (
      typeof parsed?.fetchedAt === 'number' &&
      Date.now() - parsed.fetchedAt <= STORAGE_FRESH_MS &&
      parsed?.data &&
      typeof parsed.data === 'object'
    ) {
      return parsed
    }
  } catch {
    // ignore storage errors
  }
  return null
}

function writeCachedOverview(userId: number | null, data: CardsOverview) {
  if (typeof window === 'undefined' || userId === null) return
  try {
    const { catalog: _omitCatalog, ...compactOverview } = data
    window.sessionStorage.setItem(
      `${OVERVIEW_CACHE_PREFIX}${userId}`,
      JSON.stringify({ fetchedAt: Date.now(), data: compactOverview }),
    )
  } catch {
    // ignore quota errors
  }
}

function syncOwnerBoundary(userId: number | null) {
  if (cachedOwnerId !== null && userId !== null && cachedOwnerId !== userId) {
    cachedOverview.value = null
    lastFetchedAt.value = 0
    inFlightPromise = null
  }
  if (userId !== null) {
    cachedOwnerId = userId
  }
}

export function hydrateCardAlbumFromStorage() {
  const userId = resolveCurrentUserId()
  syncOwnerBoundary(userId)

  if (cachedCatalog.value.length === 0) {
    const storedCatalog = readCachedCatalog()
    if (storedCatalog) {
      cachedCatalog.value = storedCatalog.items
      cachedCatalogRevision.value = storedCatalog.revision
    }
  }

  if (!cachedOverview.value && userId !== null) {
    const storedOverview = readCachedOverview(userId)
    if (storedOverview) {
      cachedOverview.value = storedOverview.data
      lastFetchedAt.value = storedOverview.fetchedAt
    }
  }
}

export function preloadCardAlbumChunk() {
  if (!chunkPreloadPromise) {
    chunkPreloadPromise = import('@/components/rewards/CardAlbumBook.vue').catch(() => {
      chunkPreloadPromise = null
    })
  }
  return chunkPreloadPromise
}

export async function ensureCardAlbumData(options?: {
  force?: boolean
  allowCachedCatalog?: boolean
  silent?: boolean
}): Promise<CardsOverview | null> {
  const force = options?.force ?? false
  const allowCachedCatalog = options?.allowCachedCatalog ?? true
  const userId = resolveCurrentUserId()

  hydrateCardAlbumFromStorage()

  const isFresh =
    !force &&
    allowCachedCatalog &&
    cachedOverview.value !== null &&
    cachedCatalog.value.length > 0 &&
    Date.now() - lastFetchedAt.value < MEMORY_FRESH_MS

  if (isFresh) {
    return cachedOverview.value
  }

  if (inFlightPromise && !force) {
    return inFlightPromise
  }

  const run = async (): Promise<CardsOverview | null> => {
    loadingAlbum.value = true
    try {
      const hasCatalog = allowCachedCatalog && cachedCatalog.value.length > 0 && cachedCatalogRevision.value !== null
      const needCatalog = !hasCatalog

      let res = await rewardsAPI.getCards(needCatalog)
      if (!needCatalog && cachedCatalogRevision.value !== null && res.catalog_revision !== cachedCatalogRevision.value) {
        res = await rewardsAPI.getCards(true)
      }

      if (res.catalog && res.catalog.length > 0) {
        cachedCatalog.value = res.catalog
        cachedCatalogRevision.value = res.catalog_revision
        writeCachedCatalog(res.catalog_revision, res.catalog)
      }

      cachedOverview.value = res
      lastFetchedAt.value = Date.now()
      writeCachedOverview(userId, res)
      return res
    } catch (err) {
      if (!options?.silent) {
        throw err
      }
      return cachedOverview.value
    } finally {
      loadingAlbum.value = false
    }
  }

  const task = run().finally(() => {
    if (inFlightPromise === task) {
      inFlightPromise = null
    }
  })
  inFlightPromise = task
  return task
}

export function updateCachedCardOverview(updater: (current: CardsOverview) => void) {
  if (!cachedOverview.value) return
  updater(cachedOverview.value)
  lastFetchedAt.value = Date.now()
  writeCachedOverview(resolveCurrentUserId(), cachedOverview.value)
}

export function prefetchCardAlbum() {
  void preloadCardAlbumChunk()
  void ensureCardAlbumData({ force: false, allowCachedCatalog: true, silent: true })
}

export function resetCardAlbumCache() {
  cachedOverview.value = null
  cachedCatalog.value = []
  cachedCatalogRevision.value = null
  loadingAlbum.value = false
  lastFetchedAt.value = 0
  cachedOwnerId = null
  inFlightPromise = null
}

export function useCardAlbumCache() {
  hydrateCardAlbumFromStorage()
  return {
    overview: cachedOverview,
    catalog: cachedCatalog,
    loading: readonly(loadingAlbum),
    ensureCardAlbumData,
    updateCachedCardOverview,
    prefetchCardAlbum,
    preloadCardAlbumChunk,
  }
}
