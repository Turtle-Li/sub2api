import { apiClient } from './client'
import { cloudUsage } from '@/features/studio-ui/sessionCache'

export const readCachedCloudUsage = cloudUsage.read
export const writeCachedCloudUsage = cloudUsage.write
export const clearCachedCloudUsage = cloudUsage.clear

export interface UserMediaCloudUsage {
  membership_level: number
  quota_mb: number
  quota_bytes: number
  retention_days: number
  used_bytes: number
  image_bytes: number
  video_bytes: number
  image_count: number
  video_count: number
  archive_enabled: boolean
}

export const mediaCloudAPI = {
  async usage(owner?: number): Promise<UserMediaCloudUsage> {
    const config = owner ? { sessionUserId: owner } : undefined
    return (await apiClient.get<UserMediaCloudUsage>('/user/media-cloud', config)).data
  },
}

const KB = 1024
const MB = 1024 * KB
const GB = 1024 * MB

export function formatStorageBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 MB'
  if (bytes >= GB) {
    const gb = bytes / GB
    return `${gb >= 10 ? gb.toFixed(0) : gb.toFixed(1).replace(/\.0$/, '')} GB`
  }
  if (bytes >= MB) {
    const mb = bytes / MB
    return `${mb >= 100 ? Math.round(mb) : mb.toFixed(1).replace(/\.0$/, '')} MB`
  }
  if (bytes >= KB) {
    return `${Math.max(1, Math.round(bytes / KB))} KB`
  }
  return `${Math.round(bytes)} B`
}

export function formatStorageQuotaMB(quotaMB: number): string {
  if (!Number.isFinite(quotaMB) || quotaMB <= 0) return '0 MB'
  if (quotaMB >= 1024) {
    const gb = quotaMB / 1024
    return `${Number.isInteger(gb) ? gb : gb.toFixed(1).replace(/\.0$/, '')} GB`
  }
  return `${Math.round(quotaMB)} MB`
}

export function mediaCloudUsagePercent(usage: Pick<UserMediaCloudUsage, 'used_bytes' | 'quota_bytes'>): number {
  if (!Number.isFinite(usage.quota_bytes) || usage.quota_bytes <= 0) return 0
  if (!Number.isFinite(usage.used_bytes) || usage.used_bytes <= 0) return 0
  return Math.min(100, Math.round((usage.used_bytes / usage.quota_bytes) * 100))
}
