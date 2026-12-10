import apiClient from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import { isCanvasUuid } from './document'
import type { AudioStudioPresetTrack } from './audioApi'

export type CanvasAspectRatio = '16:9' | '9:16' | '1:1'
export type CanvasExportResolution = '720p' | '1080p'
export type CanvasFitMode = 'cover' | 'contain'
export type CanvasSubtitleStyle = 'cinematic' | 'outline' | 'pill' | 'bold_short'
export type CanvasOverlayPosition = 'top-left' | 'top-right' | 'bottom-left' | 'bottom-right' | 'center'
export type CanvasOverlayTiming = 'all' | 'intro' | 'outro' | 'custom'
export type CanvasExportStatus = 'queued' | 'running' | 'completed' | 'failed' | 'canceled'

export interface CanvasAssemblyClip {
  node_id: string
  take_id?: string
  video_id?: string
  enabled: boolean
  trim_start_ms?: number
  trim_end_ms?: number
  video_volume: number
  transition?: 'none' | 'fade'
  transition_ms?: number
  voiceover_audio_id?: string
  voiceover_volume?: number
}

export interface CanvasAssemblyBGM {
  audio_id?: string
  preset_id?: string
  preset_tag?: string
  prompt?: string
  start_offset_ms?: number
  volume: number
  fade_in_ms?: number
  fade_out_ms?: number
  loop: boolean
  ducking: boolean
}

export const BUILTIN_BGM_PRESET_LABELS: Readonly<Record<string, string>> = Object.freeze({
  'cinematic-horizon': '史诗叙事',
  'neon-cyber': '赛博霓虹',
  'bright-brand': '轻快商业',
  'warm-healing': '治愈日常',
  'noir-tension': '悬疑紧迫',
  'oriental-mist': '古风空灵',
})

export interface CanvasSubtitleCue {
  start_ms: number
  end_ms: number
  text: string
}

export interface CanvasAssemblySubtitles {
  enabled: boolean
  style?: CanvasSubtitleStyle
  cues?: CanvasSubtitleCue[]
}

export interface CanvasAssemblyOverlay {
  overlay_id: string
  position: CanvasOverlayPosition
  margin_pct?: number
  scale_pct: number
  opacity: number
  timing: CanvasOverlayTiming
  start_ms?: number
  end_ms?: number
  duration_ms?: number
}

export interface CanvasAssemblyOutroCard {
  enabled: boolean
  title?: string
  subtitle?: string
  overlay_id?: string
  duration_ms?: number
  bg_color?: string
}

export interface CanvasAssemblySpec {
  aspect_ratio?: CanvasAspectRatio
  resolution?: CanvasExportResolution
  fit_mode?: CanvasFitMode
  align_climax?: boolean
  climax_shot_index?: number
  clips?: CanvasAssemblyClip[]
  bgm?: CanvasAssemblyBGM
  subtitles?: CanvasAssemblySubtitles
  overlays?: CanvasAssemblyOverlay[]
  outro_card?: CanvasAssemblyOutroCard
}

export interface CanvasOverlayAsset {
  readonly id: string
  readonly title: string
  readonly mime_type: string
  readonly width: number
  readonly height: number
  readonly byte_size: number
  readonly created_at: string
}

export interface CanvasExportJob {
  readonly id: string
  readonly board_id: string
  readonly status: CanvasExportStatus
  readonly progress_pct: number
  readonly title: string
  readonly aspect_ratio: string
  readonly resolution: string
  readonly renderer_mode: string
  readonly duration_ms: number
  readonly byte_size: number
  readonly error_message?: string
  readonly created_at: string
  readonly updated_at: string
  readonly completed_at?: string
  readonly expires_at?: string
}

export interface CanvasExportCapabilities {
  readonly enabled: boolean
  readonly renderer_mode: string
  readonly max_clips: number
  readonly max_overlays: number
  readonly max_duration_sec: number
  readonly default_resolution: CanvasExportResolution
  readonly preset_bgm_tracks: readonly AudioStudioPresetTrack[]
}

export interface AutoSubtitleSourceClip {
  readonly enabled: boolean
  readonly durationMs: number
  readonly trimStartMs?: number
  readonly trimEndMs?: number
  readonly transition?: 'none' | 'fade'
  readonly transitionMs?: number
  readonly narration?: string
}

export const SUBTITLE_STYLE_PRESETS: readonly {
  readonly id: CanvasSubtitleStyle
  readonly label: string
  readonly desc: string
}[] = [
  { id: 'outline', label: '高可读描边', desc: '白字深色描边，横竖屏通用最稳妥' },
  { id: 'cinematic', label: '电影感', desc: '纤细柔白字体配轻微阴影与宽字距' },
  { id: 'pill', label: '商业底条', desc: '深色半透明胶囊底衬，适合产品宣传' },
  { id: 'bold_short', label: '短视频大字', desc: '醒目亮黄加粗大号字幕，适合 9:16 竖屏' },
]

function sessionConfig(signal?: AbortSignal) {
  signal?.throwIfAborted()
  const auth = useAuthStore()
  if (!auth.isAuthenticated || !auth.user) {
    throw new DOMException('请先登录创作画布。', 'AbortError')
  }
  return { signal, sessionUserId: auth.user.id }
}

const SENTENCE_SPLIT_RE = /(?<=[。！？!?；;，,])/

function splitNarrationIntoLines(text: string, maxChars: number): string[] {
  const cleaned = text.replace(/\s+/g, ' ').trim()
  if (!cleaned) return []
  const rough = cleaned
    .split(SENTENCE_SPLIT_RE)
    .map(s => s.trim())
    .filter(Boolean)

  const lines: string[] = []
  let current = ''
  for (const part of rough) {
    const partLen = Array.from(part).length
    if (partLen > maxChars) {
      if (current) {
        lines.push(current)
        current = ''
      }
      const chars = Array.from(part)
      for (let i = 0; i < chars.length; i += maxChars) {
        lines.push(chars.slice(i, i + maxChars).join(''))
      }
      continue
    }
    const curLen = Array.from(current).length
    if (current && curLen + partLen > maxChars) {
      lines.push(current)
      current = part
    } else {
      current = current ? `${current}${part}` : part
    }
  }
  if (current) lines.push(current)
  return lines
}

export interface ClipTimelineRange {
  readonly index: number
  readonly enabledIndex: number
  readonly startMs: number
  readonly endMs: number
  readonly durationMs: number
  readonly centerMs: number
}

/**
 * Computes each enabled clip's exact timeline start/end range (accounting for trim and fade overlap)
 * along with the total video duration (including optional outro card).
 */
export function computeClipTimelineRanges(
  clips: readonly AutoSubtitleSourceClip[],
  outroDurationMs = 0,
): { readonly ranges: readonly ClipTimelineRange[]; readonly totalMs: number } {
  const ranges: ClipTimelineRange[] = []
  let cursorMs = 0
  let prevDurMs = 0
  let enabledIndex = 0

  clips.forEach((clip, idx) => {
    if (!clip.enabled) return
    const rawDur = Math.max(1000, Math.round(clip.durationMs || 5000))
    const trimStart = Math.max(0, clip.trimStartMs ?? 0)
    const trimEnd = clip.trimEndMs && clip.trimEndMs > trimStart ? Math.min(clip.trimEndMs, rawDur) : rawDur
    const effDur = Math.max(500, trimEnd - trimStart)

    let overlapMs = 0
    if (prevDurMs > 0 && clip.transition === 'fade') {
      const req = clip.transitionMs && clip.transitionMs > 0 ? clip.transitionMs : 400
      overlapMs = Math.min(req, Math.floor(Math.min(effDur, prevDurMs) * 0.4))
    }
    const startMs = Math.max(0, cursorMs - overlapMs)
    const endMs = startMs + effDur
    ranges.push({
      index: idx,
      enabledIndex,
      startMs,
      endMs,
      durationMs: effDur,
      centerMs: Math.round(startMs + effDur * 0.35),
    })
    cursorMs = endMs
    prevDurMs = effDur
    enabledIndex += 1
  })

  const totalMs = ranges.length > 0 ? cursorMs + Math.max(0, Math.round(outroDurationMs || 0)) : 0
  return { ranges, totalMs }
}

/**
 * Generates zero-cost timed subtitle cues aligned to each enabled clip's narration and duration.
 */
export function buildAutoSubtitleCues(
  clips: readonly AutoSubtitleSourceClip[],
  maxCharsPerCue = 18,
): CanvasSubtitleCue[] {
  const cues: CanvasSubtitleCue[] = []
  let cursorMs = 0
  let prevDurMs = 0

  for (const clip of clips) {
    if (!clip.enabled) continue
    const rawDur = Math.max(1000, Math.round(clip.durationMs || 5000))
    const trimStart = Math.max(0, clip.trimStartMs ?? 0)
    const trimEnd = clip.trimEndMs && clip.trimEndMs > trimStart ? Math.min(clip.trimEndMs, rawDur) : rawDur
    const effDur = Math.max(500, trimEnd - trimStart)

    let overlapMs = 0
    if (prevDurMs > 0 && clip.transition === 'fade') {
      const req = clip.transitionMs && clip.transitionMs > 0 ? clip.transitionMs : 400
      overlapMs = Math.min(req, Math.floor(Math.min(effDur, prevDurMs) * 0.4))
    }
    const clipStart = Math.max(0, cursorMs - overlapMs)
    const clipEnd = clipStart + effDur

    const narration = (clip.narration || '').trim()
    if (narration) {
      const lines = splitNarrationIntoLines(narration, maxCharsPerCue)
      const weights = lines.map(line => Math.max(1, Array.from(line).length))
      const totalWeight = weights.reduce((a, b) => a + b, 0)
      let segStart = clipStart + 80
      const usableMs = Math.max(300, effDur - 160)
      lines.forEach((line, idx) => {
        const share = Math.round((usableMs * weights[idx]!) / totalWeight)
        const segEnd = idx === lines.length - 1 ? Math.max(segStart + 200, clipEnd - 80) : Math.min(clipEnd - 80, segStart + Math.max(400, share))
        if (segEnd > segStart) {
          cues.push({ start_ms: segStart, end_ms: segEnd, text: line })
        }
        segStart = segEnd
      })
    }

    cursorMs = clipEnd
    prevDurMs = effDur
  }

  return cues
}

export function formatTimelineMs(ms: number): string {
  const safe = Math.max(0, Math.round(ms || 0))
  const totalSec = safe / 1000
  const mins = Math.floor(totalSec / 60)
  const secs = (totalSec % 60).toFixed(1).padStart(4, '0')
  return `${mins}:${secs}`
}

export function formatByteSize(bytes: number | undefined): string {
  if (!bytes || !Number.isFinite(bytes) || bytes <= 0) return ''
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

export const canvasExportApi = {
  async capabilities(signal?: AbortSignal): Promise<CanvasExportCapabilities> {
    const { data } = await apiClient.get<CanvasExportCapabilities>(
      '/creative-canvases/export-capabilities',
      sessionConfig(signal),
    )
    return data
  },

  async listOverlays(signal?: AbortSignal): Promise<readonly CanvasOverlayAsset[]> {
    const { data } = await apiClient.get<{ readonly items?: readonly CanvasOverlayAsset[] }>(
      '/creative-canvases/overlays',
      sessionConfig(signal),
    )
    return Array.isArray(data?.items) ? data.items : []
  },

  async uploadOverlay(file: File, title?: string, signal?: AbortSignal): Promise<CanvasOverlayAsset> {
    const form = new FormData()
    form.append('file', file)
    if (title) form.append('title', title)
    const { data } = await apiClient.post<CanvasOverlayAsset>('/creative-canvases/overlays', form, {
      ...sessionConfig(signal),
      headers: { 'Content-Type': 'multipart/form-data' },
      timeout: 60_000,
    })
    return data
  },

  async fetchOverlayBlobUrl(overlayId: string, signal?: AbortSignal): Promise<string> {
    if (!isCanvasUuid(overlayId)) throw new TypeError('无效的贴片 ID')
    const { data: blob } = await apiClient.get<Blob>(
      `/creative-canvases/overlays/${encodeURIComponent(overlayId)}/content`,
      { ...sessionConfig(signal), responseType: 'blob' },
    )
    return URL.createObjectURL(blob)
  },

  async deleteOverlay(overlayId: string, signal?: AbortSignal): Promise<void> {
    if (!isCanvasUuid(overlayId)) throw new TypeError('无效的贴片 ID')
    await apiClient.delete(`/creative-canvases/overlays/${encodeURIComponent(overlayId)}`, sessionConfig(signal))
  },

  async fetchPresetBGMBobUrl(presetId: string, signal?: AbortSignal): Promise<string> {
    const { data: blob } = await apiClient.get<Blob>(
      `/audio-studio/presets/${encodeURIComponent(presetId)}/content`,
      { ...sessionConfig(signal), responseType: 'blob' },
    )
    return URL.createObjectURL(blob)
  },

  async listExports(
    boardId: string,
    signal?: AbortSignal,
  ): Promise<{ readonly items: readonly CanvasExportJob[]; readonly enabled: boolean; readonly renderer_mode: string }> {
    if (!isCanvasUuid(boardId)) throw new TypeError('无效的画布 ID')
    const { data } = await apiClient.get<{
      readonly items?: readonly CanvasExportJob[]
      readonly enabled?: boolean
      readonly renderer_mode?: string
    }>(`/creative-canvases/${encodeURIComponent(boardId)}/exports`, sessionConfig(signal))
    return {
      items: Array.isArray(data?.items) ? data.items : [],
      enabled: Boolean(data?.enabled),
      renderer_mode: data?.renderer_mode || 'local',
    }
  },

  async createExport(
    boardId: string,
    payload: { readonly title?: string; readonly assembly: CanvasAssemblySpec },
    signal?: AbortSignal,
  ): Promise<CanvasExportJob> {
    if (!isCanvasUuid(boardId)) throw new TypeError('无效的画布 ID')
    const { data } = await apiClient.post<CanvasExportJob>(
      `/creative-canvases/${encodeURIComponent(boardId)}/exports`,
      payload,
      { ...sessionConfig(signal), timeout: 60_000 },
    )
    return data
  },

  async getExport(boardId: string, exportId: string, signal?: AbortSignal): Promise<CanvasExportJob> {
    if (!isCanvasUuid(boardId) || !isCanvasUuid(exportId)) throw new TypeError('无效的导出 ID')
    const { data } = await apiClient.get<CanvasExportJob>(
      `/creative-canvases/${encodeURIComponent(boardId)}/exports/${encodeURIComponent(exportId)}`,
      sessionConfig(signal),
    )
    return data
  },

  async fetchExportVideoBlobUrl(boardId: string, exportId: string, signal?: AbortSignal): Promise<string> {
    if (!isCanvasUuid(boardId) || !isCanvasUuid(exportId)) throw new TypeError('无效的导出 ID')
    const { data: blob } = await apiClient.get<Blob>(
      `/creative-canvases/${encodeURIComponent(boardId)}/exports/${encodeURIComponent(exportId)}/content`,
      { ...sessionConfig(signal), responseType: 'blob', timeout: 180_000 },
    )
    return URL.createObjectURL(blob)
  },
}
