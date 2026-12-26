import { canonicalDigitalHumanId } from './digitalHumanPolicy'
import type { DigitalAsset, DigitalAssetItem } from '@/types/digitalAsset'
import { buildAssetReferenceURI } from '@/api/digitalAsset'
import type { DigitalHumanCropMode, VideoModel } from './api'

export interface DigitalHumanTierDisplay {
  readonly id: string
  readonly order: number
  readonly shortTitle: string
  readonly badge: string
  readonly shortSummary: string
  readonly effectSummary: string
  readonly inputHint: string
  readonly defaultCropMode: DigitalHumanCropMode
  readonly defaultSize: string
}

const TIER_DISPLAY_MAP: Readonly<Record<string, DigitalHumanTierDisplay>> = {
  echo: {
    id: 'echo',
    order: 1,
    shortTitle: 'Echo',
    badge: '原画质',
    shortSummary: '保留原视频清晰度 · 仅支持视频底片',
    effectSummary: '仅精准重绘嘴部区域，完整保留原视频清晰度与构图，出片最快、单价最低；仅支持视频底片。',
    inputHint: '仅支持视频底片（不支持单张人像图）',
    defaultCropMode: 'none',
    defaultSize: 'original',
  },
  pulse: {
    id: 'pulse',
    order: 2,
    shortTitle: 'Pulse',
    badge: '默认推荐',
    shortSummary: '自然表情微动 · 支持视频底片 / 单图直出',
    effectSummary: '面部表情与头部自然微动，音画同步流畅；支持竖屏/横屏/方形与高清画质，兼顾质感与性价比。',
    inputHint: '支持视频底片（推荐）或单张人像图',
    defaultCropMode: 'none',
    defaultSize: '448x832',
  },
  aura: {
    id: 'aura',
    order: 3,
    shortTitle: 'Aura',
    badge: '细腻稳态',
    shortSummary: '细腻唇齿与光影 · 支持视频底片 / 单图直出',
    effectSummary: '注重唇齿纹理与光影细节，适合课程讲解和长段口播。',
    inputHint: '支持视频底片（推荐）或单张人像图',
    defaultCropMode: 'none',
    defaultSize: '720x1280',
  },
  nova: {
    id: 'nova',
    order: 4,
    shortTitle: 'Nova',
    badge: '1080p 动作',
    shortSummary: '用提示词控制表情和动作 · 仅单张人像',
    effectSummary: '适合真人或虚拟角色出镜，按人像原画幅单段输出。',
    inputHint: '仅支持单张正面人像，建议保留动作空间',
    defaultCropMode: 'none',
    defaultSize: '1080p',
  },
  aria: {
    id: 'aria',
    order: 5,
    shortTitle: 'Aria',
    badge: '1080p 手势',
    shortSummary: '固定机位，自然手势讲解 · 人像 / 动画参考视频',
    effectSummary: '适合半身讲师和演示口播，按素材原画幅单段输出；视频底片仅支持动画或虚拟角色（不支持真人视频）。',
    inputHint: '支持单张正面人像（真人/虚拟），或动画/虚拟角色参考视频（≥2s，不支持真人视频）',
    defaultCropMode: 'none',
    defaultSize: '1080p',
  },
}

export function getDigitalHumanTierDisplay(model: Pick<VideoModel, 'id' | 'label' | 'default_crop_mode' | 'sizes'>): DigitalHumanTierDisplay {
  const known = TIER_DISPLAY_MAP[canonicalDigitalHumanId(model.id)]
  if (known) return known
  const defaultCrop: DigitalHumanCropMode = model.default_crop_mode === 'avatar_square' ? 'avatar_square' : 'none'
  return {
    id: model.id,
    order: 99,
    shortTitle: model.label || '数字人口播',
    badge: '数字人',
    shortSummary: '音频驱动自然对口型 · 支持多画幅',
    effectSummary: '音频驱动自然口播对口型，支持多画幅输出。',
    inputHint: '支持视频底片与音频驱动',
    defaultCropMode: defaultCrop,
    defaultSize: model.sizes?.[0] || '448x832',
  }
}

export function sortDigitalHumanModels(models: readonly VideoModel[]): VideoModel[] {
  return [...models].sort((a, b) => getDigitalHumanTierDisplay(a).order - getDigitalHumanTierDisplay(b).order)
}

export type DigitalHumanQuality = 'sd' | 'hd' | 'original' | 'native'
export type DigitalHumanAspectRatio = '9:16' | '16:9' | '1:1' | 'original'

export interface DigitalHumanFramingChoice {
  readonly size: string
  readonly quality: DigitalHumanQuality
  readonly ratio: DigitalHumanAspectRatio
  readonly cropMode: DigitalHumanCropMode
  readonly isSquare: boolean
  readonly ratioLabel: string
  readonly pixelLabel: string
  readonly label: string
  readonly hint: string
}

export function digitalHumanDefaultSize(model: VideoModel): string {
  const preferred = getDigitalHumanTierDisplay(model).defaultSize
  return model.sizes?.includes(preferred) ? preferred : model.sizes?.[0] || preferred
}

function nativeFraming(resolution: string): Omit<DigitalHumanFramingChoice, 'size'> {
  return {
    quality: 'native', ratio: 'original', cropMode: 'none', isSquare: false,
    ratioLabel: '原生画幅', pixelLabel: resolution,
    label: resolution + ' 原生画幅直出', hint: '保留输入素材原始宽高比，不裁剪',
  }
}

const FRAMING_CATALOG: Readonly<Record<string, Omit<DigitalHumanFramingChoice, 'size'>>> = {
  '540p': nativeFraming('540p'),
  '720p': nativeFraming('720p'),
  '1080p': nativeFraming('1080p'),
  '448x832': {
    quality: 'sd',
    ratio: '9:16',
    cropMode: 'none',
    isSquare: false,
    ratioLabel: '9:16 竖屏',
    pixelLabel: '448×832',
    label: '标清竖屏 9:16（448×832）',
    hint: '适合抖音 / 视频号 / 小红书快速口播',
  },
  '832x480': {
    quality: 'sd',
    ratio: '16:9',
    cropMode: 'none',
    isSquare: false,
    ratioLabel: '16:9 横屏',
    pixelLabel: '832×480',
    label: '标清横屏 16:9（832×480）',
    hint: '适合课程、解说与宽屏演示',
  },
  '480x480': {
    quality: 'sd',
    ratio: '1:1',
    cropMode: 'avatar_square',
    isSquare: true,
    ratioLabel: '1:1 方形',
    pixelLabel: '480×480',
    label: '标清方形 1:1（480×480）',
    hint: '适合圆形画中画、屏角头像播报，单价最低',
  },
  '720x1280': {
    quality: 'hd',
    ratio: '9:16',
    cropMode: 'none',
    isSquare: false,
    ratioLabel: '9:16 竖屏',
    pixelLabel: '720×1280',
    label: '高清竖屏 9:16（720×1280）',
    hint: '720p 高清竖屏全画幅，适合商业正片发布',
  },
  '1280x720': {
    quality: 'hd',
    ratio: '16:9',
    cropMode: 'none',
    isSquare: false,
    ratioLabel: '16:9 横屏',
    pixelLabel: '1280×720',
    label: '高清横屏 16:9（1280×720）',
    hint: '720p 高清宽屏全画幅，适合 B 站与大屏展示',
  },
  '720x720': {
    quality: 'hd',
    ratio: '1:1',
    cropMode: 'avatar_square',
    isSquare: true,
    ratioLabel: '1:1 方形',
    pixelLabel: '720×720',
    label: '高清方形 1:1（720×720）',
    hint: '720p 高清方形 / 圆形画中画，放大更清晰',
  },
  original: {
    quality: 'original',
    ratio: 'original',
    cropMode: 'none',
    isSquare: false,
    ratioLabel: '原片画幅',
    pixelLabel: '与底片一致',
    label: '沿用原片画幅与清晰度',
    hint: '严格保持输入视频底片分辨率（原片 1080p 即输出 1080p）',
  },
}

const RATIO_ORDER: Readonly<Record<DigitalHumanAspectRatio, number>> = {
  '9:16': 1,
  '16:9': 2,
  '1:1': 3,
  original: 4,
}

export function isDigitalHumanSquareSize(size: string): boolean {
  const lower = size.trim().toLowerCase()
  return lower === '480x480' || lower === '720x720'
}

export function parseDigitalHumanSize(raw: string): DigitalHumanFramingChoice {
  const lower = raw.trim().toLowerCase()
  const known = FRAMING_CATALOG[lower]
  if (known) return { size: lower, ...known }
  return {
    size: raw,
    quality: 'sd',
    ratio: 'original',
    cropMode: 'none',
    isSquare: false,
    ratioLabel: raw.replace(/x/i, '×'),
    pixelLabel: raw.replace(/x/i, '×'),
    label: raw.replace(/x/i, ' × '),
    hint: '按指定尺寸输出',
  }
}

export function digitalHumanFramingChoices(model: VideoModel): DigitalHumanFramingChoice[] {
  const sizes = model.sizes?.length ? model.sizes : [getDigitalHumanTierDisplay(model).defaultSize]
  const parsed = sizes.map(parseDigitalHumanSize)
  return parsed.sort((a, b) => {
    const qOrder = (q: DigitalHumanQuality) => (q === 'sd' ? 1 : q === 'hd' ? 2 : 3)
    if (qOrder(a.quality) !== qOrder(b.quality)) return qOrder(a.quality) - qOrder(b.quality)
    return RATIO_ORDER[a.ratio] - RATIO_ORDER[b.ratio]
  })
}

export function resolveDigitalHumanCropMode(
  model: VideoModel | null,
  size: string,
  preferAvatarCrop = true,
): DigitalHumanCropMode {
  if (!isDigitalHumanSquareSize(size)) return 'none'
  if (model?.crop_modes?.length && !model.crop_modes.includes('avatar_square')) return 'none'
  return preferAvatarCrop ? 'avatar_square' : 'none'
}

export interface DigitalHumanBilledSeconds {
  readonly seconds: number
  readonly actualSeconds: number | null
  readonly clampedMin: boolean
  readonly exceedsMax: boolean
}

export function resolveDigitalHumanBilledSeconds(
  durationMs: number | null,
  minSeconds = 5,
  maxSeconds = 180,
): DigitalHumanBilledSeconds {
  const safeMin = Math.max(1, minSeconds || 5)
  const safeMax = Math.max(safeMin, maxSeconds || 180)
  if (durationMs === null || !Number.isFinite(durationMs) || durationMs <= 0) {
    return { seconds: Math.min(safeMax, Math.max(safeMin, 10)), actualSeconds: null, clampedMin: false, exceedsMax: false }
  }
  const actualSeconds = durationMs / 1000
  const ceiled = Math.ceil(actualSeconds)
  if (durationMs > safeMax * 1000 + 250) {
    return { seconds: safeMax, actualSeconds, clampedMin: false, exceedsMax: true }
  }
  if (ceiled < safeMin) {
    return { seconds: safeMin, actualSeconds, clampedMin: true, exceedsMax: false }
  }
  return { seconds: Math.min(ceiled, safeMax), actualSeconds, clampedMin: false, exceedsMax: false }
}

/** Parses PCM/IEEE-float WAV header chunks without needing AudioContext. */
export function parseWavDurationMs(buffer: ArrayBuffer): number | null {
  if (buffer.byteLength < 44) return null
  const view = new DataView(buffer)
  const ascii = (offset: number, len: number) => {
    let out = ''
    for (let i = 0; i < len; i += 1) out += String.fromCharCode(view.getUint8(offset + i))
    return out
  }
  if (ascii(0, 4) !== 'RIFF' || ascii(8, 4) !== 'WAVE') return null
  let offset = 12
  let byteRate = 0
  let dataSize = 0
  while (offset + 8 <= buffer.byteLength) {
    const chunkId = ascii(offset, 4)
    const chunkSize = view.getUint32(offset + 4, true)
    const bodyStart = offset + 8
    if (chunkId === 'fmt ' && bodyStart + 12 <= buffer.byteLength) {
      byteRate = view.getUint32(bodyStart + 8, true)
    } else if (chunkId === 'data') {
      dataSize = chunkSize
    }
    const next = bodyStart + chunkSize + (chunkSize % 2)
    if (next <= offset) break
    offset = next
  }
  if (byteRate <= 0 || dataSize <= 0) return null
  return Math.round((dataSize / byteRate) * 1000)
}

export async function probeAudioFileDurationMs(file: File): Promise<number | null> {
  try {
    const headBuf = await file.slice(0, Math.min(file.size, 65536)).arrayBuffer()
    const wavMs = parseWavDurationMs(headBuf)
    if (wavMs !== null && wavMs > 0) return wavMs
  } catch {
    /* Fall through to browser media probe. */
  }

  if (typeof document !== 'undefined' && typeof URL !== 'undefined' && typeof URL.createObjectURL === 'function') {
    const probed = await new Promise<number | null>(resolve => {
      const audio = document.createElement('audio')
      const objUrl = URL.createObjectURL(file)
      let settled = false
      const finish = (val: number | null) => {
        if (settled) return
        settled = true
        clearTimeout(timer)
        audio.removeAttribute('src')
        try { audio.load() } catch { /* ignore */ }
        URL.revokeObjectURL(objUrl)
        resolve(val)
      }
      const timer = setTimeout(() => finish(null), 4000)
      audio.preload = 'metadata'
      audio.onloadedmetadata = () => {
        const dur = audio.duration
        if (typeof dur === 'number' && Number.isFinite(dur) && dur > 0) {
          finish(Math.round(dur * 1000))
        } else {
          finish(null)
        }
      }
      audio.onerror = () => finish(null)
      audio.src = objUrl
    })
    if (probed !== null && probed > 0) return probed
  }

  const AudioCtx = typeof window !== 'undefined'
    ? (window.AudioContext || (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext)
    : undefined
  if (AudioCtx) {
    let ctx: AudioContext | null = null
    try {
      ctx = new AudioCtx()
      const decoded = await ctx.decodeAudioData(await file.arrayBuffer())
      if (Number.isFinite(decoded.duration) && decoded.duration > 0) {
        return Math.round(decoded.duration * 1000)
      }
    } catch {
      /* Unable to decode in current runtime. */
    } finally {
      void ctx?.close().catch(() => {})
    }
  }
  return null
}

export interface DigitalHumanAssetOption {
  readonly assetId: string
  readonly name: string
  readonly slot: string
  readonly uri: string
  readonly mimeType: string
  readonly durationMs: number | null
  readonly byteSize: number
  readonly assetType: DigitalAsset['asset_type']
}

function matchItem(items: readonly DigitalAssetItem[], candidates: readonly string[], mimePrefix: string): DigitalAssetItem | undefined {
  for (const slot of candidates) {
    const exact = items.find(item => item.slot === slot)
    if (exact) return exact
  }
  return items.find(item => (item.mime_type || '').toLowerCase().startsWith(mimePrefix))
}

export function extractDigitalHumanAssetOption(
  asset: DigitalAsset,
  targetKind: 'video' | 'image' | 'audio',
): DigitalHumanAssetOption | null {
  const items = asset.items || []
  let picked: DigitalAssetItem | undefined
  let fallbackSlot = ''
  if (targetKind === 'video') {
    picked = matchItem(items, ['plate_video', 'reference_video', 'video', 'primary'], 'video/')
    fallbackSlot = 'plate_video'
  } else if (targetKind === 'image') {
    picked = matchItem(items, ['front', 'portrait_image', 'cover', 'primary'], 'image/')
    fallbackSlot = asset.asset_type === 'character_turnaround' ? 'front' : 'portrait_image'
  } else {
    picked = matchItem(items, ['audio_file', 'sample_audio', 'reference_audio', 'primary'], 'audio/')
    fallbackSlot = 'audio_file'
  }
  if (!picked && items.length > 0) {
    return null
  }
  const slot = picked?.slot || fallbackSlot
  const uri = buildAssetReferenceURI(asset.id, slot)
  if (!uri) return null
  return {
    assetId: asset.id,
    name: asset.name || asset.id,
    slot,
    uri,
    mimeType: picked?.mime_type || '',
    durationMs: typeof picked?.duration_ms === 'number' && picked.duration_ms > 0 ? picked.duration_ms : null,
    byteSize: picked?.byte_size || 0,
    assetType: asset.asset_type,
  }
}

export function fileToDataURL(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => {
      if (typeof reader.result === 'string' && reader.result.startsWith('data:')) {
        resolve(reader.result)
      } else {
        reject(new Error(`无法读取文件：${file.name}`))
      }
    }
    reader.onerror = () => reject(new Error(`读取文件失败：${file.name}`))
    reader.readAsDataURL(file)
  })
}
