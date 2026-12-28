import type { UserMediaCloudUsage } from '@/api/mediaCloud'
import type { AudioStudioCatalog } from '@/features/creative-canvas/audioApi'
import type { DigitalAssetStorageQuota } from '@/types/digitalAsset'

// One entry per resource. A session change also invalidates pending refreshes.
let generation = 0
export function studioSessionGeneration() {
  return generation
}

function sessionSlot<T>(ttl = 120_000) {
  let entry: { owner: number; value: T; expires: number } | undefined
  return {
    read(owner?: number) {
      if (!entry || entry.owner !== owner || Date.now() >= entry.expires) return null
      return entry.value
    },
    write(owner: number | undefined, value: T | null) {
      if (!owner || owner <= 0) return
      entry = value == null ? undefined : { owner, value, expires: Date.now() + ttl }
    },
    clear() {
      entry = undefined
    },
  }
}

export const cloudUsage = sessionSlot<UserMediaCloudUsage>()
export const audioCatalog = sessionSlot<AudioStudioCatalog>()
export const assetQuota = sessionSlot<DigitalAssetStorageQuota>()
export const videoModeTabs = sessionSlot<boolean>(Infinity)

export function clearStudioSession() {
  generation++
  cloudUsage.clear()
  audioCatalog.clear()
  assetQuota.clear()
  videoModeTabs.clear()
}
