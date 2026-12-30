import type { LibraryDetail, LibraryItem, LibraryTab } from '@/api/library'

export const LIBRARY_HANDOFF_STORAGE_KEY = 'ttapi:library-handoff:v1'

export interface LibraryWorkbenchHandoff {
  ref_id: string
  title: string
  tab: LibraryTab
  source?: 'gallery' | 'library'
  prompt: string
  reference_image_urls: string[]
  created_at: string
}

const MAX_PROMPT_LENGTH = 16_000
const MAX_REFERENCE_IMAGES = 8

function safeSessionStorage(): Storage | null {
  try {
    return typeof sessionStorage === 'undefined' ? null : sessionStorage
  } catch {
    return null
  }
}

function textValue(item: LibraryItem, ...keys: string[]): string {
  for (const key of keys) {
    const value = item[key]
    if (typeof value === 'string' && value.trim()) return value.trim()
  }
  return ''
}

export function buildLibraryWorkbenchHandoff(detail: LibraryDetail): LibraryWorkbenchHandoff {
  const { item, handoff } = detail
  const media = item.media_urls ?? {}
  const referenceImageUrls = [
    media.on_img,
    media.off_img,
    media.cover,
    media.thumb,
    ...(media.slides ?? []),
    ...(media.thumbs ?? []),
    ...(media.shots ?? []),
    ...(media.preview_images ?? []),
  ].filter((value): value is string => typeof value === 'string' && value.trim().length > 0)

  return {
    ref_id: handoff.ref_id || String(item.id),
    title: textValue(item, 'title', 'name', 'app') || String(item.id),
    tab: detail.tab,
    prompt: (handoff.ai_prompt || handoff.zero_install_prompt || '').slice(0, MAX_PROMPT_LENGTH),
    reference_image_urls: Array.from(new Set(referenceImageUrls)).slice(0, MAX_REFERENCE_IMAGES),
    created_at: new Date().toISOString(),
  }
}

export function stageLibraryWorkbenchHandoff(detail: LibraryDetail): LibraryWorkbenchHandoff {
  const handoff = buildLibraryWorkbenchHandoff(detail)
  safeSessionStorage()?.setItem(LIBRARY_HANDOFF_STORAGE_KEY, JSON.stringify(handoff))
  return handoff
}

export function readLibraryWorkbenchHandoff(): LibraryWorkbenchHandoff | null {
  const storage = safeSessionStorage()
  if (!storage) return null
  try {
    const raw = storage.getItem(LIBRARY_HANDOFF_STORAGE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<LibraryWorkbenchHandoff>
    if (
      typeof parsed.ref_id !== 'string' ||
      typeof parsed.title !== 'string' ||
      !['skills', 'ads', 'aso', 'playbooks', 'directions'].includes(String(parsed.tab)) ||
      typeof parsed.prompt !== 'string' ||
      !Array.isArray(parsed.reference_image_urls)
    ) {
      return null
    }
    return {
      ref_id: parsed.ref_id,
      title: parsed.title,
      tab: parsed.tab as LibraryTab,
      source: parsed.source === 'gallery' ? 'gallery' : 'library',
      prompt: parsed.prompt,
      reference_image_urls: parsed.reference_image_urls.filter((url): url is string => typeof url === 'string'),
      created_at: typeof parsed.created_at === 'string' ? parsed.created_at : new Date().toISOString(),
    }
  } catch {
    return null
  }
}

export function consumeLibraryWorkbenchHandoff(): LibraryWorkbenchHandoff | null {
  const handoff = readLibraryWorkbenchHandoff()
  safeSessionStorage()?.removeItem(LIBRARY_HANDOFF_STORAGE_KEY)
  return handoff
}

export function clearLibraryWorkbenchHandoff(): void {
  safeSessionStorage()?.removeItem(LIBRARY_HANDOFF_STORAGE_KEY)
}
