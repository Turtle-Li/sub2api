import type { UserMediaCloudUsage } from '@/api/mediaCloud'
import type { BreakdownCapabilities, VideoBreakdownJobSummary } from '@/api/videoBreakdown'
import type { AudioStudioCatalog, CanvasAudioAsset } from '@/features/creative-canvas/audioApi'
import type { CustomVoiceRecord, CustomVoiceSummary } from '@/features/audio-studio/voiceApi'
import type { ItemContinuation, StudioTask } from '@/features/image-studio/api'
import type { VideoJob } from '@/features/video-studio/api'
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

export interface AudioVoiceSnapshot {
  summary: CustomVoiceSummary
  voices: CustomVoiceRecord[]
}

export interface VideoGallerySnapshot {
  scope: 'current' | 'expired'
  jobs: VideoJob[]
  cursor: string
}

export interface ImageGallerySnapshot {
  filterKey: string
  tasks: StudioTask[]
  continuations: ItemContinuation[]
  cursor: string | null
  pages: number
}

export const cloudUsage = sessionSlot<UserMediaCloudUsage>()
export const audioCatalog = sessionSlot<AudioStudioCatalog>()
export const audioAssets = sessionSlot<CanvasAudioAsset[]>(60_000)
export const audioVoices = sessionSlot<AudioVoiceSnapshot>(60_000)
export const assetQuota = sessionSlot<DigitalAssetStorageQuota>()
export const videoModeTabs = sessionSlot<boolean>(Infinity)
export const videoGallerySnapshot = sessionSlot<VideoGallerySnapshot>(60_000)
export const imageGallerySnapshot = sessionSlot<ImageGallerySnapshot>(60_000)
export const videoBreakdownCaps = sessionSlot<BreakdownCapabilities>(120_000)
export const videoBreakdownHistory = sessionSlot<VideoBreakdownJobSummary[]>(60_000)

export function clearStudioSession() {
  generation++
  cloudUsage.clear()
  audioCatalog.clear()
  audioAssets.clear()
  audioVoices.clear()
  assetQuota.clear()
  videoModeTabs.clear()
  videoGallerySnapshot.clear()
  imageGallerySnapshot.clear()
  videoBreakdownCaps.clear()
  videoBreakdownHistory.clear()
}
