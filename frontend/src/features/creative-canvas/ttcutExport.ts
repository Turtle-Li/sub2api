import type { CanvasAssemblyClip, CanvasAspectRatio } from './exportApi'
import type { CanvasDocument, CreativeCanvas } from './types'

const TICKS = 240_000
const MS = TICKS / 1000
const MAX_MS = Math.floor(Number.MAX_SAFE_INTEGER / MS)
const sensitive = /[a-z][a-z0-9+.-]*:\/\/|bearer\s+|s2cli_(at|rt|dc|code)_|gh[pousr]_[a-z0-9]{16,}|AKIA[A-Z0-9]{16}|AIza[a-z0-9_-]{20,}|sk-[a-z0-9_-]{8,}|eyJ[\w-]+\.[\w-]+\.[\w-]+|(?:authorization|cookie|api[_ -]?key|password|secret|token|signature|credential|expires|sig)["']?\s*(?:[:=]|%3d)/i
function validId(id: unknown): id is string {
  return typeof id === 'string' && /^[a-zA-Z0-9_-]{1,128}$/.test(id) && !sensitive.test(id)
}

export interface TTCutExportOptions {
  boardId?: string
  title?: string
  revision?: number
  fps?: 24 | 25 | 30 | 60
  aspectRatio?: CanvasAspectRatio
  durationsMs?: Readonly<Record<string, number>>
  attempts?: CreativeCanvas['attempts']
  assets?: CreativeCanvas['assets']
}

// ttcut-core deserializes Placement by "mode" and rejects any extra item/placement keys.
type Placement =
  | { mode: 'spine' }
  | { mode: 'item_edge'; target_id: string; edge: 'start'; offset_ticks: number }
  | { mode: 'absolute'; start_ticks: number }

interface TimelineItem {
  id: string
  type: 'video' | 'audio' | 'caption'
  asset_id?: string
  track_id: string
  placement: Placement
  source_in_ticks: number
  duration_ticks: number
  rate: number
  muted: boolean
  audio_linked: boolean
  audio_gain_db: number
  fade_in_ticks: number
  fade_out_ticks: number
  fit_mode: 'cover' | 'contain'
  text?: string
  style_ref?: string
  label: string
}

function makeAsset(kind: 'video' | 'audio' | 'preset', resource: string) {
  const id = kind + '_' + resource
  // Never trust a URL or a fetch path from a job or board. Construct the CLI path from one validated segment.
  const base = kind === 'video' ? 'video/jobs' : kind === 'audio' ? 'canvases/audio/assets' : 'canvases/audio/presets'
  return {
    id, name: id, kind: kind === 'preset' ? 'audio' : kind,
    locations: [{ kind: 'cloud', fetch_path: '/api/v1/cli/v1/' + base + '/' + resource + '/content' }],
    media_probe: { measured: false, duration_source: 'estimated' }, excluded_ranges: [],
    origin: { provider: 'sub2api', resource_type: kind, resource_id: resource, take_id: resource },
  }
}

function inferredClips(doc: CanvasDocument, options: TTCutExportOptions): CanvasAssemblyClip[] {
  const ids = new Map<string, string>()
  for (const node of doc.nodes) {
    const asset = options.assets?.[node.id]
    if (node.kind === 'video' && node.video_id &&
        (!options.assets || (asset?.available && asset.job?.status === 'completed' && asset.job.id === node.video_id))) {
      ids.set(node.id, node.video_id)
    } else if (node.kind === 'video-draft') {
      const takes = (options.attempts ?? []).filter(a => a.node_id === node.id && !a.unavailable && a.job?.status === 'completed')
      takes.sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at) || b.job!.id.localeCompare(a.job!.id))
      const take = takes.find(a => a.request_id === node.pinned_id || a.job?.id === node.pinned_id) ?? takes[0]
      const id = take?.job?.id || (!options.attempts && node.video_id)
      if (id) ids.set(node.id, id)
    }
  }
  const remaining = doc.nodes.filter(n => ids.has(n.id)).sort((a, b) => a.x - b.x || a.y - b.y || a.id.localeCompare(b.id))
  const clips: CanvasAssemblyClip[] = []
  while (remaining.length) {
    const index = remaining.findIndex(n => !doc.edges.some(e => e.target === n.id && e.source !== n.id && ids.has(e.source)))
    const node = remaining.splice(Math.max(0, index), 1)[0]!
    clips.push({ node_id: node.id, video_id: ids.get(node.id), enabled: true, video_volume: 1 })
    ids.delete(node.id)
  }
  return clips
}

function ms(value: number | undefined) {
  const n = value ?? 0
  if (!Number.isSafeInteger(n) || n < 0 || n > MAX_MS) throw new Error('时间范围无效，请检查裁切或素材时长。')
  return n
}

function compileTimeline(doc: CanvasDocument, options: TTCutExportOptions) {
  const assembly = doc.extensions?.assembly ?? doc.assembly ?? {}
  const authored = Boolean(assembly.clips?.length)
  const clips = authored ? assembly.clips! : inferredClips(doc, options)
  const warnings = new Set<string>()
  const redacted = '已忽略外部链接或敏感信息，仅保留安全的素材引用。'
  const nodes = new Map(doc.nodes.map(n => [n.id, n]))
  const items: Record<string, TimelineItem> = {}
  const assets: Record<string, ReturnType<typeof makeAsset>> = {}
  const spine: string[] = []
  const transitions: { id: string; from: string; to: string; effect_id: string; version: number; timing_mode: string;
    duration_ticks: number; alignment: string; on_insufficient_handles: string }[] = []
  const shotOrigins: Record<string, { node_id: string; video_id: string; take_id: string }> = {}
  const cues: { start: number; end: number; text: string }[] = []
  const subtitles = assembly.subtitles?.enabled ? assembly.subtitles.cues : undefined
  const jobs = [...Object.values(options.assets ?? {}).filter(a => a.available), ...(options.attempts ?? []).filter(a => !a.unavailable)]
    .flatMap(a => a.job ? [a.job] : [])
  let total = 0
  let climax: string | undefined

  function item(id: string, type: TimelineItem['type'], track: string, placement: Placement, duration: number): TimelineItem {
    return items[id] = {
      id, type, track_id: track, placement, duration_ticks: duration, label: id,
      source_in_ticks: 0, rate: 1, muted: false, audio_linked: true, audio_gain_db: 0,
      fade_in_ticks: 0, fade_out_ticks: 0, fit_mode: 'cover',
    }
  }

  function media(target: TimelineItem, kind: 'video' | 'audio' | 'preset', resource: string, sourceIn: number, volume = 1) {
    const asset = makeAsset(kind, resource)
    assets[asset.id] = asset
    target.asset_id = asset.id
    target.label = asset.name
    target.source_in_ticks = sourceIn
    target.muted = !Number.isFinite(volume) || volume <= 0
    target.audio_gain_db = target.muted ? 0 : Math.min(12, Math.max(-60, 20 * Math.log10(volume)))
  }

  function caption(id: string, placement: Placement, start: number, duration: number, value: string) {
    if (!value.trim()) return
    const blocked = sensitive.test(value)
    if (blocked) warnings.add(redacted)
    const text = blocked ? '[已省略敏感字幕]' : value.trim().replace(/\r\n?/g, '\n').replace(/\n\s*\n/g, '\n')
    const target = item(id, 'caption', 's_main', placement, duration)
    target.text = text
    target.style_ref = 'style_bold_clean'
    cues.push({ start, end: start + duration, text })
  }

  for (const [i, clip] of clips.entries()) {
    if (clip.enabled === false) continue
    const node = nodes.get(clip.node_id)
    const video = clip.video_id || clip.take_id || node?.video_id
    if (!validId(video) || (clip.take_id && !validId(clip.take_id)) || (clip.node_id && !validId(clip.node_id))) {
      if ([video, clip.take_id, clip.node_id].some(v => typeof v === 'string' && sensitive.test(v))) warnings.add(redacted)
      warnings.add('已跳过缺少安全素材标识的分镜。')
      continue
    }
    const job = jobs.find(j => j.id === video)
    if (job && job.status !== 'completed') continue
    const known = ms(options.durationsMs?.[video] || job?.actual_duration_ms)
    const start = ms(clip.trim_start_ms)
    const end = ms(clip.trim_end_ms) || known || ms(job?.seconds && job.seconds * 1000) || 5000
    const duration = ((known ? Math.min(known, end) : end) - start) * MS
    if (duration <= 0) throw new Error('第 ' + (i + 1) + ' 镜的裁切区间无效。')
    const id = 'c' + String(i + 1).padStart(2, '0')
    const previous = spine[spine.length - 1]
    const voice = clip.voiceover_audio_id || node?.voiceover_audio_id
    const hasVoice = validId(voice)
    const shot = item(id, 'video', 'v_main', { mode: 'spine' }, duration)
    media(shot, 'video', video, start * MS, clip.video_volume)
    if (assembly.fit_mode === 'contain') shot.fit_mode = 'contain'
    shotOrigins[id] = { node_id: clip.node_id || '', take_id: clip.take_id || video, video_id: video }
    if (assembly.align_climax && i === assembly.climax_shot_index) climax = id
    if (previous && clip.transition === 'fade') {
      const prevDuration = items[previous]!.duration_ticks
      const overlap = Math.floor(Math.min((ms(clip.transition_ms) || 400) * MS, Math.min(duration, prevDuration) * 2 / 5))
      if (overlap > 50 * MS) {
        transitions.push({
          id: 'tr_' + id, from: previous, to: id, effect_id: 'tt.transition.cross_dissolve',
          version: 1, timing_mode: 'overlap', duration_ticks: overlap, alignment: 'center', on_insufficient_handles: 'shorten',
        })
        total -= overlap
        const limit = prevDuration - overlap
        const prevCap = items['cap_' + previous]
        if (prevCap && prevCap.duration_ticks > limit) {
          prevCap.duration_ticks = limit
          const lastCue = cues[cues.length - 1]
          if (lastCue && lastCue.end > total) lastCue.end = total
        }
        const prevVo = items['vo_' + previous]
        if (hasVoice && prevVo && prevVo.duration_ticks > limit) {
          prevVo.duration_ticks = limit
        }
      }
    }
    spine.push(id)
    const anchor: Placement = { mode: 'item_edge', target_id: id, edge: 'start', offset_ticks: 0 }
    if (hasVoice) {
      const length = Math.min(duration, ms(options.durationsMs?.[voice]) * MS || duration)
      media(item('vo_' + id, 'audio', 'a_voice', anchor, length), 'audio', voice, 0, clip.voiceover_volume)
    } else if (voice) {
      if (sensitive.test(voice)) warnings.add(redacted)
      warnings.add('已跳过无效的配音素材。')
    }
    if (!subtitles?.length && node?.narration) caption('cap_' + id, anchor, total, duration, node.narration)
    total += duration
    if (!Number.isSafeInteger(total)) throw new Error('时间轴过长。')
  }
  if (!spine.length) throw new Error('没有可导出的已完成视频分镜。')
  for (const [i, cue] of (subtitles ?? []).entries()) {
    const start = ms(cue.start_ms) * MS
    const end = ms(cue.end_ms) * MS
    if (end <= start) throw new Error('字幕结束时间必须晚于开始时间。')
    caption('sub_' + (i + 1), { mode: 'absolute', start_ticks: start }, start, end - start, cue.text)
  }

  const bgm = assembly.bgm
  const music = bgm?.audio_id || bgm?.preset_id
  if (bgm && validId(music)) {
    const length = ms(options.durationsMs?.[music]) * MS
    let sourceIn = ms(bgm.start_offset_ms) * MS
    if (bgm.loop && !length) warnings.add('配乐时长未知，未拆分循环片段，请在 TT Cut 中核对。')
    for (let start = 0, part = 1; start < total; part++) {
      if (part > 10_000) throw new Error('配乐循环片段过多，请选择更长的配乐。')
      const duration = length ? Math.min(total - start, length - sourceIn) : total - start
      if (duration <= 0) throw new Error('配乐起点超出素材范围。')
      const track = item(part === 1 ? 'music' : 'music_' + part, 'audio', 'a_bgm', { mode: 'absolute', start_ticks: start }, duration)
      media(track, bgm.audio_id ? 'audio' : 'preset', music, sourceIn, bgm.volume)
      if (part === 1) track.fade_in_ticks = ms(bgm.fade_in_ms) * MS
      start += duration
      if (!bgm.loop || start === total) {
        track.fade_out_ticks = ms(bgm.fade_out_ms) * MS
        break
      }
      sourceIn = 0
    }
  } else if (music) {
    if (sensitive.test(music)) warnings.add(redacted)
    warnings.add('已跳过无效的配乐素材。')
  }
  if (assembly.overlays?.length || assembly.outro_card?.enabled) warnings.add('TT Cut 工程未包含角标和片尾卡。')

  const aspect = options.aspectRatio || assembly.aspect_ratio
  const width = aspect === '16:9' ? 1920 : 1080
  const height = aspect === '16:9' || aspect === '1:1' ? 1080 : 1920
  const safeArea = aspect === '16:9'
    ? { top: 0.05, right: 0.05, bottom: 0.12, left: 0.05, preset: 'landscape_default' }
    : aspect === '1:1'
      ? { top: 0.06, right: 0.06, bottom: 0.12, left: 0.06, preset: 'square_default' }
      : { top: 0.1, right: 0.06, bottom: 0.18, left: 0.06, preset: 'vertical_short' }
  const tracks = [
    ['v_main', '主故事线', 'video', 'primary'], ['a_voice', '旁白', 'audio', 'dialogue'],
    ['s_main', '字幕', 'caption', 'subtitle'], ['a_bgm', '背景音乐', 'audio', 'music'],
  ].map(([id, name, kind, role], order) => ({ id, name, kind, role, order, muted: false, locked: false }))
  const seq = {
    id: 'seq_main', name: 'Main', width, height, fps: { num: options.fps ?? 30, den: 1 },
    ticks_per_second: TICKS, sample_rate: 48000, color_space: 'bt709', safe_area: safeArea,
    ...(climax ? { climax_item_id: climax } : {}), spine, tracks, items, transitions,
  }
  if (options.boardId && sensitive.test(options.boardId)) warnings.add(redacted)
  const boardId = validId(options.boardId) ? options.boardId : 'local_' + shotOrigins[spine[0]!]!.video_id
  const title = options.title?.trim()
  if (title && sensitive.test(title)) warnings.add(redacted)
  const project = {
    schema_version: '1.0', project_id: 'prj_' + boardId, name: title && !sensitive.test(title) ? title : 'Untitled Canvas',
    revision: 1, carry_mode: 'linked',
    origin: {
      type: 'sub2api_canvas', canvas_id: boardId, canvas_revision: options.revision ?? 0, shot_origins: shotOrigins,
      ordering: authored ? { source: 'authored', confidence: 'confirmed' } : { source: 'inferred', confidence: 'needs_review' },
      ...(bgm && validId(music) ? { bgm_options: { loop: Boolean(bgm.loop), ducking: Boolean(bgm.ducking) } } : {}),
      unselected_takes: (options.attempts ?? []).flatMap(a => !a.unavailable && a.job?.status === 'completed' &&
        validId(a.job.id) && !assets['video_' + a.job.id] ? [a.job.id] : []),
    },
    timing_policy: { master: 'dialogue', protect_dialogue: true, max_video_rate_delta: 0.05, max_freeze_ms: 500 },
    assets,
    styles: { style_bold_clean: { id: 'style_bold_clean', name: 'Clean', font_id: 'system_sans', font_family: 'sans-serif',
      font_size: Math.max(12, Math.round(height * 0.052)), line_height: 1.3, color: '#FFFFFF' } },
    sequences: { seq_main: seq }, active_sequence_id: 'seq_main', checkpoints: [], idempotency_log: {},
  }
  return { project, warnings: [...warnings], shotCount: spine.length, subtitleCount: cues.length, cues }
}

export function compileCanvasToTTCutProject(doc: CanvasDocument, options: TTCutExportOptions = {}) {
  const { project, warnings, shotCount, subtitleCount } = compileTimeline(doc, options)
  return { project, warnings, shotCount, subtitleCount }
}

function timestamp(ticks: number) {
  const time = Math.round(ticks / MS)
  const pad = (n: number) => String(n).padStart(2, '0')
  return pad(Math.floor(time / 3600000)) + ':' + pad(Math.floor(time / 60000) % 60) + ':' +
    pad(Math.floor(time / 1000) % 60) + ',' + String(time % 1000).padStart(3, '0')
}

export function compileSubtitlesToSrt(doc: CanvasDocument, options: TTCutExportOptions = {}): string {
  const { cues } = compileTimeline(doc, options)
  return cues.sort((a, b) => a.start - b.start)
    .map((cue, i) => [i + 1, timestamp(cue.start) + ' --> ' + timestamp(cue.end), cue.text, ''].join('\n'))
    .join('\n')
}
