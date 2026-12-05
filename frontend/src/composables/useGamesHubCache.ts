import { ref } from 'vue'
import { getActivePinia } from 'pinia'
import { rewardsAPI } from '@/api/rewards'
import { useAuthStore } from '@/stores/auth'
import type { FarmOverview, MinigamesOverview } from '@/types/rewards'

const CACHE_PREFIX = 'sub2_games_hub_v1_'
const MEMORY_FRESH_MS = 15_000
const STORAGE_FRESH_MS = 120_000

interface StoredGamesHubPayload {
  fetchedAt: number
  farm: FarmOverview | null
  minigames: MinigamesOverview | null
  captchaRequired: boolean | null
}

const cachedFarm = ref<FarmOverview | null>(null)
const cachedMinigames = ref<MinigamesOverview | null>(null)
const cachedCaptchaRequired = ref<boolean | null>(null)
const farmFetchedAt = ref(0)
const minigamesFetchedAt = ref(0)
const captchaFetchedAt = ref(0)

let cachedOwnerId: number | null = null
let farmInFlight: Promise<FarmOverview | null> | null = null
let minigamesInFlight: Promise<MinigamesOverview | null> | null = null
let captchaInFlight: Promise<boolean | null> | null = null
let farmChunkPromise: Promise<unknown> | null = null
let gamePlayChunkPromise: Promise<unknown> | null = null

function resolveCurrentUserId(): number | null {
  try {
    if (!getActivePinia()) return null
    const authStore = useAuthStore()
    return typeof authStore.user?.id === 'number' ? authStore.user.id : null
  } catch {
    return null
  }
}

function syncOwnerBoundary(userId: number | null) {
  if (cachedOwnerId !== null && userId !== null && cachedOwnerId !== userId) {
    cachedFarm.value = null
    cachedMinigames.value = null
    cachedCaptchaRequired.value = null
    farmFetchedAt.value = 0
    minigamesFetchedAt.value = 0
    captchaFetchedAt.value = 0
    farmInFlight = null
    minigamesInFlight = null
    captchaInFlight = null
  }
  if (userId !== null) {
    cachedOwnerId = userId
  }
}

function readStoredPayload(userId: number | null): StoredGamesHubPayload | null {
  if (typeof window === 'undefined' || userId === null) return null
  try {
    const raw = window.sessionStorage.getItem(`${CACHE_PREFIX}${userId}`)
    if (!raw) return null
    const parsed = JSON.parse(raw)
    if (
      typeof parsed?.fetchedAt === 'number' &&
      Date.now() - parsed.fetchedAt <= STORAGE_FRESH_MS &&
      typeof parsed === 'object'
    ) {
      return {
        fetchedAt: parsed.fetchedAt,
        farm: parsed.farm ?? null,
        minigames: parsed.minigames ?? null,
        captchaRequired: typeof parsed.captchaRequired === 'boolean' ? parsed.captchaRequired : null,
      }
    }
  } catch {
    // ignore storage errors
  }
  return null
}

function writeStoredPayload(userId: number | null) {
  if (typeof window === 'undefined' || userId === null) return
  try {
    const payload: StoredGamesHubPayload = {
      fetchedAt: Date.now(),
      farm: cachedFarm.value,
      minigames: cachedMinigames.value,
      captchaRequired: cachedCaptchaRequired.value,
    }
    window.sessionStorage.setItem(`${CACHE_PREFIX}${userId}`, JSON.stringify(payload))
  } catch {
    // ignore quota errors
  }
}

export function hydrateGamesHubCache() {
  const userId = resolveCurrentUserId()
  syncOwnerBoundary(userId)
  if (cachedFarm.value && cachedMinigames.value && cachedCaptchaRequired.value !== null) {
    return
  }
  const stored = readStoredPayload(userId)
  if (!stored) return
  if (!cachedFarm.value && stored.farm) {
    cachedFarm.value = stored.farm
    farmFetchedAt.value = stored.fetchedAt
  }
  if (!cachedMinigames.value && stored.minigames) {
    cachedMinigames.value = stored.minigames
    minigamesFetchedAt.value = stored.fetchedAt
  }
  if (cachedCaptchaRequired.value === null && stored.captchaRequired !== null) {
    cachedCaptchaRequired.value = stored.captchaRequired
    captchaFetchedAt.value = stored.fetchedAt
  }
}

export async function ensureFarmData(options?: { force?: boolean; silent?: boolean }): Promise<FarmOverview | null> {
  const force = options?.force ?? false
  const userId = resolveCurrentUserId()
  hydrateGamesHubCache()

  if (!force && cachedFarm.value && Date.now() - farmFetchedAt.value < MEMORY_FRESH_MS) {
    return cachedFarm.value
  }
  if (farmInFlight && !force) {
    return farmInFlight
  }

  const task = rewardsAPI
    .getFarm()
    .then((res) => {
      cachedFarm.value = res
      farmFetchedAt.value = Date.now()
      writeStoredPayload(userId)
      return res
    })
    .catch((err) => {
      if (!options?.silent) {
        throw err
      }
      return cachedFarm.value
    })
    .finally(() => {
      if (farmInFlight === task) {
        farmInFlight = null
      }
    })

  farmInFlight = task
  return task
}

export async function ensureMinigamesData(options?: {
  force?: boolean
  silent?: boolean
}): Promise<MinigamesOverview | null> {
  const force = options?.force ?? false
  const userId = resolveCurrentUserId()
  hydrateGamesHubCache()

  if (!force && cachedMinigames.value && Date.now() - minigamesFetchedAt.value < MEMORY_FRESH_MS) {
    return cachedMinigames.value
  }
  if (minigamesInFlight && !force) {
    return minigamesInFlight
  }

  const task = rewardsAPI
    .getMinigames()
    .then((res) => {
      cachedMinigames.value = res
      minigamesFetchedAt.value = Date.now()
      writeStoredPayload(userId)
      return res
    })
    .catch((err) => {
      if (!options?.silent) {
        throw err
      }
      return cachedMinigames.value
    })
    .finally(() => {
      if (minigamesInFlight === task) {
        minigamesInFlight = null
      }
    })

  minigamesInFlight = task
  return task
}

export async function ensureRewardsCaptchaRequired(options?: { force?: boolean }): Promise<boolean | null> {
  const force = options?.force ?? false
  const userId = resolveCurrentUserId()
  hydrateGamesHubCache()

  if (!force && cachedCaptchaRequired.value !== null && Date.now() - captchaFetchedAt.value < STORAGE_FRESH_MS) {
    return cachedCaptchaRequired.value
  }
  if (captchaInFlight && !force) {
    return captchaInFlight
  }

  const task = rewardsAPI
    .getOverview()
    .then((ov) => {
      const required = Boolean(ov?.captcha?.required)
      cachedCaptchaRequired.value = required
      captchaFetchedAt.value = Date.now()
      writeStoredPayload(userId)
      return required
    })
    .catch(() => cachedCaptchaRequired.value)
    .finally(() => {
      if (captchaInFlight === task) {
        captchaInFlight = null
      }
    })

  captchaInFlight = task
  return task
}

export function setCachedFarmData(next: FarmOverview) {
  const userId = resolveCurrentUserId()
  syncOwnerBoundary(userId)
  cachedFarm.value = next
  farmFetchedAt.value = Date.now()
  writeStoredPayload(userId)
}

export function setCachedMinigamesData(next: MinigamesOverview) {
  const userId = resolveCurrentUserId()
  syncOwnerBoundary(userId)
  cachedMinigames.value = next
  minigamesFetchedAt.value = Date.now()
  writeStoredPayload(userId)
}

export function preloadGameChunk(target: 'farm' | 'play') {
  if (target === 'farm') {
    if (!farmChunkPromise) {
      farmChunkPromise = import('@/components/games/ComputeFarmGame.vue').catch(() => {
        farmChunkPromise = null
      })
    }
    return farmChunkPromise
  }
  if (!gamePlayChunkPromise) {
    gamePlayChunkPromise = import('@/views/user/GamePlayView.vue').catch(() => {
      gamePlayChunkPromise = null
    })
  }
  return gamePlayChunkPromise
}

export function resetGamesHubCache() {
  cachedFarm.value = null
  cachedMinigames.value = null
  cachedCaptchaRequired.value = null
  farmFetchedAt.value = 0
  minigamesFetchedAt.value = 0
  captchaFetchedAt.value = 0
  cachedOwnerId = null
  farmInFlight = null
  minigamesInFlight = null
  captchaInFlight = null
  farmChunkPromise = null
  gamePlayChunkPromise = null
}

export function useGamesHubCache() {
  hydrateGamesHubCache()
  return {
    farm: cachedFarm,
    minigames: cachedMinigames,
    captchaRequired: cachedCaptchaRequired,
    ensureFarmData,
    ensureMinigamesData,
    ensureRewardsCaptchaRequired,
    setCachedFarmData,
    setCachedMinigamesData,
    preloadGameChunk,
  }
}
