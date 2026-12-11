// Dual-mode card artwork resolver (Claude contract §12):
// - When admin configures `card_assets_base_url` (CDN / COS / R2):
//     {base}/v{image_version}/{image_key}-384.webp
//     {base}/v{image_version}/{image_key}-768.webp
//     {base}/v{image_version}/{image_key}-fg-768.webp
// - When empty (local zero-config embedded assets):
//     Uses Vite content-hashed imports under /src/assets/cards/*.webp,
//     automatically hitting backend static_cache.go's 1-year immutable Cache-Control.
// This module is only imported by lazy-loaded card collection views, so the main app bundle pays 0 KB.

const bundledCardAssets = import.meta.glob<string>('/src/assets/cards/*.webp', {
  eager: true,
  import: 'default',
})

const bundledByFilename: Record<string, string> = {}
for (const [fullPath, resolvedUrl] of Object.entries(bundledCardAssets)) {
  const filename = fullPath.split('/').pop()
  if (filename) {
    bundledByFilename[filename] = resolvedUrl
  }
}

export type CardAssetVariant = '384' | '768' | 'fg-768'

// Registry of Mythic cards that have a dedicated cinematic reveal cutscene
// (`{image_key}-intro.{webm,mov,mp4,mp3}`).
// Keeping an explicit allowlist prevents spurious 404 requests for cards without video assets yet.
export const CARD_INTRO_VIDEO_KEYS = new Set<string>([
  'proto_genesis_router',
  'neural_singularity_deity',
  'dev_architect_cosmos',
  'farm_world_tree_lotus',
  'arcade_astral_turtle',
])

export function hasCardIntroVideo(imageKey?: string | null): boolean {
  return Boolean(imageKey && CARD_INTRO_VIDEO_KEYS.has(imageKey))
}

export interface CardIntroVideoSources {
  webm: string
  mov: string
  mp4: string
  audio: string
}

export type CardIntroVideoFormat = 'mov' | 'webm' | 'mp4'

export interface CardIntroVideoCandidate {
  format: CardIntroVideoFormat
  src: string
  type: string
}

let cachedPreferredVideoFormat: CardIntroVideoFormat | null = null

export function resetCardIntroVideoSupportCacheForTest(): void {
  cachedPreferredVideoFormat = null
  prefetchedIntroVideoUrls.clear()
  if (typeof URL !== 'undefined' && typeof URL.revokeObjectURL === 'function') {
    for (const blobUrl of cachedIntroVideoBlobUrls.values()) {
      URL.revokeObjectURL(blobUrl)
    }
  }
  cachedIntroVideoBlobUrls.clear()
  idlePrefetchQueue.length = 0
  idlePrefetchRunning = false
}

export function detectPreferredCardIntroVideoFormat(): CardIntroVideoFormat {
  if (cachedPreferredVideoFormat) return cachedPreferredVideoFormat
  if (typeof document === 'undefined') return 'webm'

  const probe = document.createElement('video')
  if (typeof probe.canPlayType !== 'function') {
    cachedPreferredVideoFormat = 'webm'
    return cachedPreferredVideoFormat
  }

  const canMovAlpha = Boolean(probe.canPlayType('video/quicktime; codecs="hvc1"'))
  const canWebmVp9 = Boolean(
    probe.canPlayType('video/webm; codecs="vp9"') || probe.canPlayType('video/webm'),
  )
  const ua = typeof navigator !== 'undefined' ? navigator.userAgent || '' : ''
  const isAppleWebKitSafari =
    /Safari/i.test(ua) && !/Chrome|Chromium|CriOS|Edg|OPR|Firefox|FxiOS/i.test(ua)

  // Safari natively decodes HEVC-with-Alpha (.mov) and does not decode VP9 alpha;
  // Chromium / Firefox natively decode VP9-with-Alpha (.webm) and must NOT prefer .mov
  // even when hardware HEVC is present without alpha support.
  if (canMovAlpha && isAppleWebKitSafari) {
    cachedPreferredVideoFormat = 'mov'
  } else if (canWebmVp9) {
    cachedPreferredVideoFormat = 'webm'
  } else if (canMovAlpha) {
    cachedPreferredVideoFormat = 'mov'
  } else {
    cachedPreferredVideoFormat = 'mp4'
  }
  return cachedPreferredVideoFormat
}

export function resolveCardIntroVideoSources(
  imageKey: string,
  options?: {
    baseUrl?: string
    imageVersion?: number
  },
): CardIntroVideoSources | null {
  if (!CARD_INTRO_VIDEO_KEYS.has(imageKey)) return null
  const cleanBase = (options?.baseUrl || '').trim().replace(/\/+$/, '')
  const prefix = cleanBase
    ? `${cleanBase}/v${options?.imageVersion && options.imageVersion > 0 ? options.imageVersion : 1}/${imageKey}-intro`
    : `/assets/cards/${imageKey}-intro`
  return {
    webm: `${prefix}.webm`,
    mov: `${prefix}.mov`,
    mp4: `${prefix}.mp4`,
    audio: `${prefix}.mp3`,
  }
}

export function resolveOrderedCardIntroVideoCandidates(
  imageKey: string,
  options?: {
    baseUrl?: string
    imageVersion?: number
    preferredFormat?: CardIntroVideoFormat
  },
): CardIntroVideoCandidate[] {
  const sources = resolveCardIntroVideoSources(imageKey, options)
  if (!sources) return []

  const byFormat: Record<CardIntroVideoFormat, CardIntroVideoCandidate> = {
    mov: { format: 'mov', src: sources.mov, type: 'video/quicktime; codecs="hvc1"' },
    webm: { format: 'webm', src: sources.webm, type: 'video/webm' },
    mp4: { format: 'mp4', src: sources.mp4, type: 'video/mp4' },
  }
  const preferred = options?.preferredFormat ?? detectPreferredCardIntroVideoFormat()
  const order: CardIntroVideoFormat[] =
    preferred === 'mov'
      ? ['mov', 'webm', 'mp4']
      : preferred === 'mp4'
        ? ['mp4', 'webm', 'mov']
        : ['webm', 'mov', 'mp4']
  const ordered = order.map((fmt) => byFormat[fmt])
  const cachedBlobUrl = cachedIntroVideoBlobUrls.get(ordered[0].src)
  if (cachedBlobUrl) {
    return [
      { format: ordered[0].format, src: cachedBlobUrl, type: ordered[0].type },
      ...ordered,
    ]
  }
  return ordered
}

export function resolveCardIntroVideoUrl(
  imageKey: string,
  options?: {
    baseUrl?: string
    imageVersion?: number
  },
): string | null {
  return resolveOrderedCardIntroVideoCandidates(imageKey, options)[0]?.src || null
}

const MAX_CACHED_INTRO_VIDEO_BLOBS = 5
const INTRO_VIDEO_MIME_BY_FORMAT: Record<CardIntroVideoFormat, string> = {
  webm: 'video/webm',
  mov: 'video/quicktime',
  mp4: 'video/mp4',
}

const prefetchedIntroVideoUrls = new Set<string>()
const cachedIntroVideoBlobUrls = new Map<string, string>()
const idlePrefetchQueue: Array<{ url: string; format: CardIntroVideoFormat }> = []
let idlePrefetchRunning = false

function storeCachedIntroVideoBlob(url: string, blobUrl: string): void {
  const existing = cachedIntroVideoBlobUrls.get(url)
  if (existing && existing !== blobUrl) {
    if (typeof URL !== 'undefined' && typeof URL.revokeObjectURL === 'function') {
      URL.revokeObjectURL(existing)
    }
    cachedIntroVideoBlobUrls.delete(url)
  }
  cachedIntroVideoBlobUrls.set(url, blobUrl)
  while (cachedIntroVideoBlobUrls.size > MAX_CACHED_INTRO_VIDEO_BLOBS) {
    const oldest = cachedIntroVideoBlobUrls.entries().next().value
    if (!oldest) break
    const [oldestUrl, oldestBlobUrl] = oldest
    cachedIntroVideoBlobUrls.delete(oldestUrl)
    prefetchedIntroVideoUrls.delete(oldestUrl)
    if (typeof URL !== 'undefined' && typeof URL.revokeObjectURL === 'function') {
      URL.revokeObjectURL(oldestBlobUrl)
    }
  }
}

function isSaveDataEnabled(): boolean {
  if (typeof navigator === 'undefined') return false
  const conn = (navigator as Navigator & { connection?: { saveData?: boolean } }).connection
  return Boolean(conn?.saveData)
}

async function warmVideoUrlIntoCache(url: string, format: CardIntroVideoFormat): Promise<void> {
  if (typeof window === 'undefined' || typeof window.fetch !== 'function') return
  try {
    const res = await window.fetch(url, {
      mode: 'cors',
      credentials: 'omit',
      referrerPolicy: 'no-referrer',
      cache: 'force-cache',
    })
    if (!res.ok) {
      prefetchedIntroVideoUrls.delete(url)
      return
    }
    if (
      typeof URL !== 'undefined' &&
      typeof URL.createObjectURL === 'function' &&
      typeof res.blob === 'function'
    ) {
      const rawBlob = await res.blob()
      if (rawBlob.size <= 0) {
        prefetchedIntroVideoUrls.delete(url)
        return
      }
      const typedBlob =
        rawBlob.type && rawBlob.type !== 'application/octet-stream'
          ? rawBlob
          : new Blob([rawBlob], { type: INTRO_VIDEO_MIME_BY_FORMAT[format] })
      storeCachedIntroVideoBlob(url, URL.createObjectURL(typedBlob))
      return
    }
    // Fallback for environments without URL.createObjectURL: consume the body stream
    // so the browser commits the complete media resource into HTTP cache.
    if (res.body && typeof res.body.getReader === 'function') {
      const reader = res.body.getReader()
      while (true) {
        const { done } = await reader.read()
        if (done) break
      }
    } else if (typeof res.arrayBuffer === 'function') {
      await res.arrayBuffer()
    }
  } catch {
    // Allow future hover/open attempts to retry if an opportunistic prefetch failed.
    prefetchedIntroVideoUrls.delete(url)
  }
}

function drainIdlePrefetchQueue(): void {
  if (idlePrefetchRunning) return
  const nextItem = idlePrefetchQueue.shift()
  if (!nextItem) return
  idlePrefetchRunning = true
  void warmVideoUrlIntoCache(nextItem.url, nextItem.format).finally(() => {
    idlePrefetchRunning = false
    drainIdlePrefetchQueue()
  })
}

/**
 * Opportunistically warms ONLY the single preferred cutscene video format for the
 * current browser (WebM on Chromium/Firefox, MOV on Safari) into an in-memory Blob URL
 * (bounded to 5 entries) and the browser HTTP cache for instant playback.
 */
export function prefetchCardIntroVideo(
  imageKey?: string | null,
  options?: {
    baseUrl?: string
    imageVersion?: number
    priority?: 'high' | 'idle'
  },
): void {
  if (!imageKey || !CARD_INTRO_VIDEO_KEYS.has(imageKey)) return
  if (typeof window === 'undefined' || typeof window.fetch !== 'function') return
  if (isSaveDataEnabled()) return

  const preferred = resolveOrderedCardIntroVideoCandidates(imageKey, options)[0]
  if (!preferred?.src || preferred.src.startsWith('blob:') || prefetchedIntroVideoUrls.has(preferred.src)) {
    return
  }

  prefetchedIntroVideoUrls.add(preferred.src)
  if (options?.priority === 'high') {
    void warmVideoUrlIntoCache(preferred.src, preferred.format)
    return
  }
  idlePrefetchQueue.push({ url: preferred.src, format: preferred.format })
  drainIdlePrefetchQueue()
}

export function resolveLocalCardAssetUrl(imageKey: string, variant: CardAssetVariant): string {
  const filename = `${imageKey}-${variant}.webp`
  return bundledByFilename[filename] || `/assets/cards/${filename}`
}

export function resolveCardAssetUrl(
  imageKey: string,
  variant: CardAssetVariant,
  options?: {
    baseUrl?: string
    imageVersion?: number
  },
): string {
  const filename = `${imageKey}-${variant}.webp`
  const cleanBase = (options?.baseUrl || '').trim().replace(/\/+$/, '')
  if (cleanBase) {
    const ver = options?.imageVersion && options.imageVersion > 0 ? options.imageVersion : 1
    return `${cleanBase}/v${ver}/${filename}`
  }
  return resolveLocalCardAssetUrl(imageKey, variant)
}
