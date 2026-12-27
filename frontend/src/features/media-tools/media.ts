import { onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { getMediaToolsQuota, type MediaTool, type MediaToolsQuota } from '@/api/mediaTools'
import { digitalAssetAPI } from '@/api/digitalAsset'
import { assertSessionOwner } from '@/api/client'
import { getStoredUserID } from '@/api/tokenRefresh'
import { studioAPI } from '@/features/image-studio/api'
import { isSafeStudioOriginal, type StudioOriginal } from '@/features/image-studio/workspaceAPI'

export type Source = Blob | ((quota: MediaToolsQuota, signal: AbortSignal) => Promise<Blob>)
export type SaveAction = (blob: Blob) => Promise<void> | void
export interface QuickTool { tool: MediaTool; source: Source }

export function originalSource(original: StudioOriginal, userId: number): Source {
  return (quota, signal) => {
    if (!isSafeStudioOriginal(original)) throw new Error('Invalid original')
    const maxBytes = Math.max(quota.image?.max_bytes || 0, quota.upscale?.max_bytes || 0) || 16 * 1024 * 1024
    return studioAPI(original.route, signal).image(
      { job: { id: original.batchId }, item: { custom_id: original.itemId } }, original.index,
      { maxBytes, userId },
    )
  }
}

// Keep a partially created personal asset on retry; never delete or replace an existing file.
export function personalAssetSaver() {
  const owner = getStoredUserID()
  const ids = new WeakMap<Blob, string>()
  return async (blob: Blob) => {
    if (!owner) throw new Error('Missing owner')
    assertSessionOwner({ sessionUserId: owner })
    const name = `media-${new Date().toISOString().replace(/[:.]/g, '-')}`
    let id = ids.get(blob)
    if (!id) {
      id = (await digitalAssetAPI.createPersonal({ asset_type: 'reference_media', name })).id
      ids.set(blob, id)
    }
    assertSessionOwner({ sessionUserId: owner })
    await digitalAssetAPI.uploadItem(id, new File([blob], `${name}.png`, { type: 'image/png' }), 'reference_image')
  }
}

export function useQuota() {
  const quota = shallowRef<MediaToolsQuota>()
  const loading = ref(false)
  const status = ref('')
  let controller: AbortController | undefined
  async function refresh() {
    controller?.abort()
    controller = new AbortController()
    const { signal } = controller
    loading.value = true
    try {
      const data = await getMediaToolsQuota(signal)
      if (signal.aborted) return
      quota.value = data
      const anyEnabled = data.enabled || Boolean(data.upscale?.enabled)
      const anyAvailable = data.available || Boolean(data.upscale?.available)
      status.value = !anyEnabled ? 'disabled' : !anyAvailable ? 'unavailable' : ''
    } catch {
      if (!signal.aborted) status.value = 'unavailable'
    } finally {
      if (!signal.aborted) loading.value = false
    }
  }
  function stop() { controller?.abort() }
  onBeforeUnmount(stop)
  return { quota, loading, status, refresh, stop }
}

export function usePreview(getBlob: () => Blob | undefined) {
  const url = ref('')
  watch(getBlob, (blob, _, cleanup) => {
    const next = blob ? URL.createObjectURL(blob) : ''
    url.value = next
    if (next) cleanup(() => URL.revokeObjectURL(next))
  }, { immediate: true })
  return url
}

export function download(blob: Blob, fileName: string) {
  const link = document.createElement('a')
  link.href = URL.createObjectURL(blob)
  link.download = fileName
  link.click()
  window.setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}

export function errorKey(error: unknown) {
  const { reason, status } = (error ?? {}) as { reason?: string; status?: number }
  switch (reason) {
    case 'media_tools_disabled': return 'disabled'
    case 'media_tools_quota_exceeded': return 'exhausted'
    case 'media_tools_rate_limited': return 'rate'
    case 'media_tools_busy': return 'busy'
    case 'media_tools_invalid_input': return 'invalid'
    case 'media_tools_image_too_large_for_upscale': return 'upscaleTooLarge'
    case 'media_tools_file_too_large': return 'tooLarge'
    default: return status === 429 ? 'busy' : status === 413 ? 'tooLarge' : status === 400 ? 'invalid' : 'unavailable'
  }
}
