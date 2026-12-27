import { digitalAssetAPI } from '@/api/digitalAsset'
import type { CharacterCardBundle, CharacterCardMediaRef } from '@/types/digitalAsset'

const STORAGE_KEY = 'ttapi:character-handoff:v1'
const HANDOFF_TTL_MS = 10 * 60 * 1000

export type CharacterHandoffTarget =
  | 'image'
  | 'image_turnaround'
  | 'video'
  | 'digital_human'
  | 'audio_tts'

export interface CharacterWorkbenchHandoff {
  target: CharacterHandoffTarget
  character_id: string
  name: string
  handle: string
  mention_token: string
  role_title?: string
  prompt: string
  negative_prompt?: string
  voice_id?: string
  voice_name?: string
  voice_style_instruction?: string
  reference_images: CharacterCardMediaRef[]
  plate_video?: CharacterCardMediaRef | null
  created_at: number
}

export function buildTurnaroundPrompt(bundle: CharacterCardBundle): string {
  const anchor = (bundle.appearance_prompt || bundle.prompt_snippet || '').trim()
  const style = bundle.style_tags?.length ? `，画面风格：${bundle.style_tags.join('、')}` : ''
  const title = bundle.role_title ? `（${bundle.role_title}）` : ''
  const subject = anchor || `${bundle.asset.name}${title}`
  return [
    `专业角色三视图设定板（Character Turnaround Sheet），同一人物「${bundle.asset.name}」的正面、正侧面、背面全身标准站姿并排展示，中灰纯净影棚背景，柔和均匀棚拍光，精准保持五官、发型、身材比例与服装纹理 100% 一致，高清细节设定图。`,
    `角色核心特征：${subject}${style}。`,
  ].join('\n')
}

export function buildCharacterPromptInjection(bundle: CharacterCardBundle): string {
  const parts: string[] = []
  const token = bundle.mention_token || (bundle.handle ? `@${bundle.handle}` : '')
  const core = (bundle.appearance_prompt || bundle.prompt_snippet || '').trim()
  if (core) {
    parts.push(token ? `[${token}] ${core}` : core)
  } else if (bundle.role_title) {
    parts.push(token ? `[${token}] ${bundle.role_title}` : bundle.role_title)
  } else if (token) {
    parts.push(`[${token}]`)
  }
  if (bundle.style_tags?.length) {
    const missingTags = bundle.style_tags.filter(tag => !core.includes(tag))
    if (missingTags.length > 0) {
      parts.push(`风格：${missingTags.join('、')}`)
    }
  }
  return parts.join('，')
}

export function buildCharacterShortAnchor(bundle: CharacterCardBundle, maxChars = 120): string {
  const raw = (bundle.appearance_prompt || bundle.prompt_snippet || bundle.role_title || '').trim()
  if (!raw) return ''
  const chars = Array.from(raw)
  return chars.length <= maxChars ? raw : `${chars.slice(0, Math.max(1, maxChars - 1)).join('')}…`
}

export function pickCharacterImageMediaRefs(bundle: CharacterCardBundle, maxCount = 3): CharacterCardMediaRef[] {
  const priority = ['portrait', 'front', 'side', 'sheet', 'back']
  const list = [...(bundle.reference_images || [])]
  if (bundle.cover_media && !list.some(item => item.asset_uri === bundle.cover_media?.asset_uri)) {
    list.unshift(bundle.cover_media)
  }
  const seen = new Set<string>()
  const sorted = list
    .filter(item => {
      if (!item?.asset_uri || seen.has(item.asset_uri)) return false
      if (item.mime_type && !item.mime_type.toLowerCase().startsWith('image/')) return false
      seen.add(item.asset_uri)
      return true
    })
    .sort((a, b) => {
      const ia = priority.indexOf(a.slot)
      const ib = priority.indexOf(b.slot)
      return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib)
    })
  return sorted.slice(0, Math.max(0, maxCount))
}

export function mergeCharacterPrompt(existingPrompt: string, bundle: CharacterCardBundle): string {
  const current = String(existingPrompt || '').trim()
  const injection = buildCharacterPromptInjection(bundle).trim()
  if (!injection) return current
  if (!current) return injection
  if (current.includes(injection)) return current
  const core = (bundle.appearance_prompt || '').trim()
  if (core && current.includes(core)) {
    const token = bundle.mention_token || ''
    return token && !current.includes(token) ? `${token} ${current}` : current
  }
  return `${injection}\n${current}`
}

export function saveCharacterWorkbenchHandoff(
  target: CharacterHandoffTarget,
  bundle: CharacterCardBundle,
  customPrompt?: string
): CharacterWorkbenchHandoff {
  const prompt =
    customPrompt !== undefined
      ? customPrompt
      : target === 'image_turnaround'
        ? buildTurnaroundPrompt(bundle)
        : buildCharacterPromptInjection(bundle)

  const payload: CharacterWorkbenchHandoff = {
    target,
    character_id: bundle.asset.id,
    name: bundle.asset.name,
    handle: bundle.handle,
    mention_token: bundle.mention_token || `@${bundle.handle || bundle.asset.name}`,
    role_title: bundle.role_title,
    prompt,
    negative_prompt: bundle.negative_prompt,
    voice_id: bundle.voice?.accessible ? bundle.voice.voice_id : undefined,
    voice_name: bundle.voice?.name,
    voice_style_instruction: bundle.voice?.style_instruction,
    reference_images: (bundle.reference_images || []).slice(0, 4),
    plate_video: bundle.plate_video ?? null,
    created_at: Date.now(),
  }

  try {
    sessionStorage.setItem(STORAGE_KEY, JSON.stringify(payload))
  } catch {
    // Ignore storage quota errors in restricted browsers.
  }
  return payload
}

export function consumeCharacterWorkbenchHandoff(
  acceptedTargets: readonly CharacterHandoffTarget[]
): CharacterWorkbenchHandoff | null {
  try {
    const raw = sessionStorage.getItem(STORAGE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as CharacterWorkbenchHandoff
    if (!parsed || typeof parsed !== 'object') {
      sessionStorage.removeItem(STORAGE_KEY)
      return null
    }
    if (!parsed.created_at || Date.now() - parsed.created_at > HANDOFF_TTL_MS) {
      sessionStorage.removeItem(STORAGE_KEY)
      return null
    }
    if (!acceptedTargets.includes(parsed.target)) {
      return null
    }
    sessionStorage.removeItem(STORAGE_KEY)
    return parsed
  } catch {
    return null
  }
}

export function blobToDataURL(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => {
      if (typeof reader.result === 'string') resolve(reader.result)
      else reject(new Error('无法读取角色参考图数据'))
    }
    reader.onerror = () => reject(new Error('读取角色参考图失败'))
    reader.readAsDataURL(blob)
  })
}

export async function fetchCharacterMediaAsDataURL(media: CharacterCardMediaRef): Promise<string> {
  const blob = await digitalAssetAPI.fetchContentBlob(media.content_path)
  return blobToDataURL(blob)
}

export async function fetchCharacterMediaAsFile(
  media: CharacterCardMediaRef,
  fallbackBase = 'character-ref'
): Promise<File> {
  const blob = await digitalAssetAPI.fetchContentBlob(media.content_path)
  const mime = blob.type || media.mime_type || 'image/png'
  const ext =
    mime.includes('jpeg') || mime.includes('jpg')
      ? 'jpg'
      : mime.includes('webp')
        ? 'webp'
        : mime.includes('mp4')
          ? 'mp4'
          : mime.includes('webm')
            ? 'webm'
            : 'png'
  const cleanName = (media.title || `${fallbackBase}-${media.slot}`).replace(/[^\w\u4e00-\u9fa5.-]+/g, '_')
  const fileName = cleanName.includes('.') ? cleanName : `${cleanName}.${ext}`
  return new File([blob], fileName, { type: mime })
}

const COVER_PALETTES = [
  'linear-gradient(155deg, #0f172a 0%, #134e4a 52%, #0ea5e9 100%)',
  'linear-gradient(155deg, #1e1b4b 0%, #312e81 48%, #0284c7 100%)',
  'linear-gradient(155deg, #18181b 0%, #3f3f46 46%, #0d9488 100%)',
  'linear-gradient(155deg, #0c192c 0%, #1d4ed8 52%, #2dd4bf 100%)',
  'linear-gradient(155deg, #1f1629 0%, #581c87 50%, #0ea5e9 100%)',
  'linear-gradient(155deg, #111827 0%, #0f766e 55%, #38bdf8 100%)',
] as const

export function characterCoverGradient(seed: string): string {
  let hash = 0
  for (let i = 0; i < seed.length; i += 1) {
    hash = (hash * 31 + seed.charCodeAt(i)) >>> 0
  }
  return COVER_PALETTES[hash % COVER_PALETTES.length]
}

export function characterGenderLabel(gender?: string): string {
  switch (gender) {
    case 'female':
      return '女性'
    case 'male':
      return '男性'
    case 'neutral':
      return '中性'
    case 'other':
      return '其他'
    default:
      return ''
  }
}

export const CHARACTER_SLOT_SPECS = [
  { slot: 'portrait', label: '主定妆照', hint: '选角封面 / 核心五官锚点', accept: 'image/png,image/jpeg,image/webp', kind: 'image' },
  { slot: 'front', label: '正面设定图', hint: '标准正面全身/半身', accept: 'image/png,image/jpeg,image/webp', kind: 'image' },
  { slot: 'side', label: '侧面设定图', hint: '侧脸轮廓与发型', accept: 'image/png,image/jpeg,image/webp', kind: 'image' },
  { slot: 'back', label: '背面设定图', hint: '背面服饰细节', accept: 'image/png,image/jpeg,image/webp', kind: 'image' },
  { slot: 'sheet', label: '三视图合集板', hint: '单张拼合角色设定板', accept: 'image/png,image/jpeg,image/webp', kind: 'image' },
  { slot: 'plate_video', label: '数字人底片', hint: '口播驱动底片视频', accept: 'video/mp4,video/webm,video/quicktime', kind: 'video' },
] as const
