import { apiClient } from '@/api/client'
import { getStoredUserID } from '@/api/tokenRefresh'

const loadedDirectImages = new Set<string>()
const authedBlobCache = new Map<string, string>()
const pending = new Map<string, Promise<string>>()

export function isDirectUrl(value: string) {
  return /^(https?:\/\/|data:|blob:|\/api\/v1\/library\/showcase-thumb\/)/i.test(value)
}

export function markImageLoaded(url: string) {
  if (!url) return
  loadedDirectImages.delete(url)
  loadedDirectImages.add(url)
  if (loadedDirectImages.size > 800) loadedDirectImages.delete(loadedDirectImages.values().next().value!)
}

export function wasImageLoaded(url: string) {
  if (!loadedDirectImages.has(url)) return false
  markImageLoaded(url)
  return true
}

export async function fetchAuthedBlob(url: string) {
  const response = await apiClient.get<Blob>(url, {
    baseURL: '',
    sessionUserId: getStoredUserID() ?? undefined,
    responseType: 'blob',
    timeout: 30_000,
  })
  return URL.createObjectURL(response.data)
}

// Only images use shared ownership. Video callers own and revoke their own URLs.
export function authedImage(url: string): string | Promise<string> {
  const userId = getStoredUserID()
  if (!userId) return Promise.reject(new Error('Missing library session'))
  const key = JSON.stringify([userId, url])
  const hit = authedBlobCache.get(key)
  if (hit) {
    authedBlobCache.delete(key)
    authedBlobCache.set(key, hit)
    return hit
  }
  const existing = pending.get(key)
  if (existing) return existing

  const request = fetchAuthedBlob(url).then(objectUrl => {
    if (pending.get(key) !== request || getStoredUserID() !== userId) {
      URL.revokeObjectURL(objectUrl)
      throw new Error('Library session changed')
    }
    authedBlobCache.set(key, objectUrl)
    if (authedBlobCache.size > 120) {
      const [oldest, expired] = authedBlobCache.entries().next().value!
      authedBlobCache.delete(oldest)
      URL.revokeObjectURL(expired)
    }
    return objectUrl
  }).finally(() => {
    if (pending.get(key) === request) pending.delete(key)
  })
  pending.set(key, request)
  return request
}

export function clearLibraryMediaCache() {
  pending.clear()
  loadedDirectImages.clear()
  for (const url of authedBlobCache.values()) URL.revokeObjectURL(url)
  authedBlobCache.clear()
}
