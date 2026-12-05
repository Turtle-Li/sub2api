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

export function resolveCardIntroVideoUrl(
  imageKey: string,
  options?: {
    baseUrl?: string
    imageVersion?: number
  },
): string | null {
  return resolveCardIntroVideoSources(imageKey, options)?.webm || null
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
