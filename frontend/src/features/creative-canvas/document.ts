import { isSafeStudioOriginal } from '@/features/image-studio/workspaceAPI'
import type {
  CanvasAssemblyBGM,
  CanvasAssemblyOutroCard,
  CanvasAssemblySpec,
  CanvasAssemblySubtitles,
  CanvasAspectRatio,
  CanvasExportResolution,
  CanvasFitMode,
  CanvasSubtitleStyle,
} from './exportApi'
import type {
  CanvasAttempt,
  CanvasCharacterRef,
  CanvasDocument,
  CanvasDraftContinuationMode,
  CanvasEdgeDoc,
  CanvasEdgeRole,
  CanvasImageLocator,
  CanvasNodeColor,
  CanvasNodeDoc,
  CanvasNodeKind,
  CanvasViewport,
  CanvasShotFields,
} from './types'

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
const ZERO_UUID = '00000000-0000-0000-0000-000000000000'
const VALID_KINDS = new Set<CanvasNodeKind>(['image', 'video', 'video-draft', 'note', 'group'])
const VALID_COLORS = new Set<CanvasNodeColor>(['slate', 'teal', 'blue', 'violet', 'amber', 'rose'])
const VALID_EDGE_ROLES = new Set<CanvasEdgeRole>(['first_frame', 'last_frame', 'reference'])
const CHARACTER_CARD_ID_RE = /^da_cc_[A-Za-z0-9_-]{4,64}$/
const CHARACTER_SLOT_RE = /^[a-z0-9_]{1,32}$/

export function isCanvasCharacterId(value: unknown): value is string {
  return typeof value === 'string' && CHARACTER_CARD_ID_RE.test(value.trim())
}

export function sanitizeCanvasCharacterRefs(raw: unknown): CanvasCharacterRef[] | undefined {
  if (!Array.isArray(raw) || raw.length === 0) return undefined
  const out: CanvasCharacterRef[] = []
  const seen = new Set<string>()
  for (const item of raw) {
    if (!item || typeof item !== 'object') continue
    const rec = item as Partial<CanvasCharacterRef>
    const id = typeof rec.character_id === 'string' ? rec.character_id.trim() : ''
    if (!isCanvasCharacterId(id) || seen.has(id)) continue
    seen.add(id)
    const entry: {
      character_id: string
      handle?: string
      name?: string
      slots?: string[]
      voice_id?: string
      revision?: string
    } = { character_id: id }
    const handle = sanitizeOptionalText(rec.handle, 64)
    if (handle) entry.handle = handle
    const name = sanitizeOptionalText(rec.name, 80)
    if (name) entry.name = name
    if (Array.isArray(rec.slots)) {
      const cleanSlots = rec.slots
        .filter((s): s is string => typeof s === 'string')
        .map(s => s.trim().toLowerCase())
        .filter(s => CHARACTER_SLOT_RE.test(s))
        .slice(0, 6)
      if (cleanSlots.length) entry.slots = cleanSlots
    }
    const voiceId = sanitizeOptionalText(rec.voice_id, 128)
    if (voiceId) entry.voice_id = voiceId
    const rev = sanitizeOptionalText(rec.revision, 64)
    if (rev) entry.revision = rev
    out.push(entry)
    if (out.length >= 4) break
  }
  return out.length ? out : undefined
}

export function documentUsesCanvasCharacters(doc: Pick<CanvasDocument, 'nodes'> | null | undefined): boolean {
  if (!doc || !Array.isArray(doc.nodes)) return false
  return doc.nodes.some(node => Boolean(node.character_ref) || Boolean(node.characters && node.characters.length > 0))
}

export const MAX_BOARD_TITLE_LENGTH = 100
export const MAX_NODE_TITLE_LENGTH = 120
export const MAX_PROMPT_LENGTH = 4000
export const MAX_NARRATION_LENGTH = 600
export const MAX_CANVAS_NODES = 160
export const MAX_CANVAS_EDGES = 320
export const MAX_REFERENCE_EDGES = 10
export const MIN_NODE_WIDTH = 160
export const MAX_NODE_WIDTH = 4000
export const MIN_NODE_HEIGHT = 120
export const MAX_NODE_HEIGHT = 4000

export const DEFAULT_VIEWPORT: CanvasViewport = Object.freeze({ x: 0, y: 0, zoom: 1 })
export const DEFAULT_NODE_WIDTH = 296
export const DEFAULT_GROUP_WIDTH = 520
export const DEFAULT_NODE_HEIGHT: Readonly<Record<CanvasNodeKind, number>> = Object.freeze({
  image: 344,
  video: 364,
  'video-draft': 412,
  note: 232,
  group: 360,
})

export function isCanvasUuid(value: unknown): value is string {
  return typeof value === 'string' && UUID_RE.test(value) && value !== ZERO_UUID
}

export function isCanvasNodeColor(value: unknown): value is CanvasNodeColor {
  return typeof value === 'string' && VALID_COLORS.has(value as CanvasNodeColor)
}

export function isCanvasEdgeRole(value: unknown): value is CanvasEdgeRole {
  return typeof value === 'string' && VALID_EDGE_ROLES.has(value as CanvasEdgeRole)
}

export function getNodeDimensions(node: Pick<CanvasNodeDoc, 'kind' | 'width' | 'height'>): { width: number; height: number } {
  const defaultWidth = node.kind === 'group' ? DEFAULT_GROUP_WIDTH : DEFAULT_NODE_WIDTH
  const defaultHeight = DEFAULT_NODE_HEIGHT[node.kind]
  const canResize = node.kind === 'group' || node.kind === 'note'
  const width = canResize && typeof node.width === 'number' && Number.isFinite(node.width)
    ? Math.max(MIN_NODE_WIDTH, Math.min(MAX_NODE_WIDTH, node.width))
    : defaultWidth
  const height = canResize && typeof node.height === 'number' && Number.isFinite(node.height)
    ? Math.max(MIN_NODE_HEIGHT, Math.min(MAX_NODE_HEIGHT, node.height))
    : defaultHeight
  return { width, height }
}

export function createCanvasUuid(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  const bytes = new Uint8Array(16)
  crypto.getRandomValues(bytes)
  bytes[6] = (bytes[6] & 0x0f) | 0x40
  bytes[8] = (bytes[8] & 0x3f) | 0x80
  const hex = Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('')
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
}

export function finiteNumber(value: unknown, fallback: number): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : fallback
}

export function clampZoom(zoom: unknown): number {
  const n = finiteNumber(zoom, 1)
  return Math.max(0.2, Math.min(2.2, Math.round(n * 1000) / 1000))
}

export function sanitizeViewport(raw: Partial<CanvasViewport> | null | undefined): CanvasViewport {
  return {
    x: Math.round(finiteNumber(raw?.x, 0) * 100) / 100,
    y: Math.round(finiteNumber(raw?.y, 0) * 100) / 100,
    zoom: clampZoom(raw?.zoom),
  }
}

export function sanitizeImageLocator(raw: unknown): CanvasImageLocator | undefined {
  if (!raw || typeof raw !== 'object') return undefined
  const candidate = raw as Partial<CanvasImageLocator>
  if (
    typeof candidate.route !== 'number' ||
    typeof candidate.batchId !== 'string' ||
    typeof candidate.itemId !== 'string' ||
    typeof candidate.index !== 'number'
  ) {
    return undefined
  }
  const clean: CanvasImageLocator = {
    route: candidate.route,
    batchId: candidate.batchId,
    itemId: candidate.itemId,
    index: candidate.index,
  }
  return isSafeStudioOriginal(clean) ? clean : undefined
}

/** Mirrors backend service.CanvasBodyLimit: the server rejects larger board request bodies. */
export const CANVAS_BODY_LIMIT_BYTES = 512 * 1024

// Go unicode.IsControl (Unicode Cc: U+0000-U+001F, U+007F-U+009F incl. U+0085) except \t \n \r,
// which the server's canvasText rejects in board titles, node titles and prompts.
// eslint-disable-next-line no-control-regex
const SERVER_REJECTED_CONTROL_RE = /[\u0000-\u0008\u000B\u000C\u000E-\u001F\u007F-\u009F]/g

export function stripCanvasControlChars(value: string): string {
  return value.replace(SERVER_REJECTED_CONTROL_RE, '')
}

export function sliceUnicodeCodePoints(value: string, maxLength: number): string {
  if (value.length <= maxLength) return value
  const chars = Array.from(value)
  return chars.length <= maxLength ? value : chars.slice(0, maxLength).join('')
}

export const SHOT_FIELD_LIMITS = { shot_size: 32, camera_move: 64, keyframe_prompt: 4000, speaker: 64 } as const
export const SHOT_FIELD_KEYS = Object.keys(SHOT_FIELD_LIMITS) as (keyof CanvasShotFields)[]

export function sanitizeShotFields(input: Partial<Record<keyof CanvasShotFields, unknown>>): CanvasShotFields {
  const result: Partial<Record<keyof CanvasShotFields, string>> = {}
  for (const key of SHOT_FIELD_KEYS) {
    const raw = input[key]
    if (typeof raw !== 'string') continue
    const text = sliceUnicodeCodePoints(stripCanvasControlChars(raw).replace(/\r/g, '').trim(), SHOT_FIELD_LIMITS[key]).trimEnd()
    if (text) result[key] = text
  }
  return result
}

function sanitizeOptionalText(value: unknown, maxLength: number): string | undefined {
  if (typeof value !== 'string') return undefined
  const trimmed = sliceUnicodeCodePoints(stripCanvasControlChars(value), maxLength)
  return trimmed.length > 0 ? trimmed : undefined
}

export function isMediaEdgeKinds(sourceKind: CanvasNodeKind, targetKind: CanvasNodeKind): boolean {
  return (
    targetKind === 'video-draft' &&
    (sourceKind === 'image' || sourceKind === 'video' || sourceKind === 'video-draft')
  )
}

export function isAllowedEdgeKinds(sourceKind: CanvasNodeKind, targetKind: CanvasNodeKind): boolean {
  if (isMediaEdgeKinds(sourceKind, targetKind)) return true
  if (sourceKind === 'note' && (targetKind === 'image' || targetKind === 'video-draft')) return true
  return false
}

/**
 * Strictly whitelists persisted canvas document fields.
 * Never persists Vue Flow internal fields, URLs, data:/blob: strings, expiresAt, or credentials.
 * Preserves legal 0 coordinates (x === 0, y === 0).
 */
export function sanitizeNode(raw: unknown): CanvasNodeDoc | null {
  if (!raw || typeof raw !== 'object') return null
  const input = raw as Partial<CanvasNodeDoc>
  if (!isCanvasUuid(input.id)) return null
  if (typeof input.kind !== 'string' || !VALID_KINDS.has(input.kind as CanvasNodeKind)) return null

  const kind = input.kind as CanvasNodeKind
  const node: {
    id: string
    kind: CanvasNodeKind
    x: number
    y: number
    title?: string
    prompt?: string
    image?: CanvasImageLocator
    video_id?: string
    pinned_id?: string
    width?: number
    height?: number
    color?: CanvasNodeColor
    narration?: string
    voiceover_audio_id?: string
    character_ref?: string
    characters?: CanvasCharacterRef[]
  } = {
    id: input.id,
    kind,
    x: Math.round(finiteNumber(input.x, 0) * 100) / 100,
    y: Math.round(finiteNumber(input.y, 0) * 100) / 100,
  }

  const title = sanitizeOptionalText(input.title, MAX_NODE_TITLE_LENGTH)
  if (title !== undefined) node.title = title

  if (kind !== 'group') {
    const prompt = sanitizeOptionalText(input.prompt, MAX_PROMPT_LENGTH)
    if (prompt !== undefined) node.prompt = prompt
  }

  if (kind === 'image') {
    const image = sanitizeImageLocator(input.image)
    if (image) node.image = image
  }

  if (kind === 'video' && isCanvasUuid(input.video_id)) {
    node.video_id = input.video_id
  }

  if (kind === 'video-draft' && isCanvasUuid(input.pinned_id)) {
    node.pinned_id = input.pinned_id
  }

  if (kind === 'video-draft' || kind === 'video') {
    Object.assign(node, sanitizeShotFields(input))
    const narration = sanitizeOptionalText(input.narration, MAX_NARRATION_LENGTH)
    if (narration !== undefined) node.narration = narration
    if (isCanvasUuid(input.voiceover_audio_id)) {
      node.voiceover_audio_id = input.voiceover_audio_id
    }
  }

  if (kind === 'group' || kind === 'note') {
    if (typeof input.width === 'number' && Number.isFinite(input.width) && input.width > 0) {
      node.width = Math.round(Math.max(MIN_NODE_WIDTH, Math.min(MAX_NODE_WIDTH, input.width)) * 100) / 100
    }
    if (typeof input.height === 'number' && Number.isFinite(input.height) && input.height > 0) {
      node.height = Math.round(Math.max(MIN_NODE_HEIGHT, Math.min(MAX_NODE_HEIGHT, input.height)) * 100) / 100
    }
    if (isCanvasNodeColor(input.color)) {
      node.color = input.color
    }
  }

  if (kind === 'note' && isCanvasCharacterId(input.character_ref)) {
    node.character_ref = input.character_ref.trim()
  }

  if (kind !== 'group') {
    const characters = sanitizeCanvasCharacterRefs(input.characters)
    if (characters) {
      node.characters = characters
    }
  }

  return node
}

export function wouldCreateCycle(
  edges: readonly CanvasEdgeDoc[],
  source: string,
  target: string,
): boolean {
  if (source === target) return true
  const adjacency = new Map<string, string[]>()
  for (const edge of edges) {
    const list = adjacency.get(edge.source)
    if (list) list.push(edge.target)
    else adjacency.set(edge.source, [edge.target])
  }
  const visited = new Set<string>()
  const stack = [target]
  while (stack.length) {
    const current = stack.pop()!
    if (current === source) return true
    if (visited.has(current)) continue
    visited.add(current)
    const next = adjacency.get(current)
    if (next) stack.push(...next)
  }
  return false
}

export function sanitizeDocument(raw: Partial<CanvasDocument> | null | undefined): CanvasDocument {
  const viewport = sanitizeViewport(raw?.viewport)
  const nodes: CanvasNodeDoc[] = []
  const nodeById = new Map<string, CanvasNodeDoc>()

  if (Array.isArray(raw?.nodes)) {
    for (const item of raw.nodes) {
      if (nodes.length >= MAX_CANVAS_NODES) break
      const clean = sanitizeNode(item)
      if (!clean || nodeById.has(clean.id)) continue
      nodeById.set(clean.id, clean)
      nodes.push(clean)
    }
  }

  const edges: CanvasEdgeDoc[] = []
  const edgeKeys = new Set<string>()
  const primaryParents = new Set<string>()
  const lastFrameParents = new Set<string>()
  const referenceCounts = new Map<string, number>()

  if (Array.isArray(raw?.edges)) {
    for (const item of raw.edges) {
      if (edges.length >= MAX_CANVAS_EDGES) break
      if (!item || typeof item !== 'object') continue
      const candidate = item as Partial<CanvasEdgeDoc>
      const source = candidate.source
      const target = candidate.target
      if (!isCanvasUuid(source) || !isCanvasUuid(target)) continue
      if (source === target) continue
      const sourceNode = nodeById.get(source)
      const targetNode = nodeById.get(target)
      if (!sourceNode || !targetNode) continue
      if (!isAllowedEdgeKinds(sourceNode.kind, targetNode.kind)) continue
      const key = `${source}->${target}`
      if (edgeKeys.has(key)) continue
      const isMedia = isMediaEdgeKinds(sourceNode.kind, targetNode.kind)
      let role: CanvasEdgeRole | undefined
      if (isMedia) {
        if (candidate.role !== undefined && candidate.role !== ('' as unknown)) {
          if (!isCanvasEdgeRole(candidate.role)) continue
          role = candidate.role
        }
        const refCount = referenceCounts.get(target) ?? 0
        const hasFrame = primaryParents.has(target) || lastFrameParents.has(target)
        if (role === 'reference') {
          if (hasFrame || refCount >= MAX_REFERENCE_EDGES) continue
        } else if (role === 'last_frame') {
          if (refCount > 0 || lastFrameParents.has(target)) continue
        } else {
          if (refCount > 0 || primaryParents.has(target)) continue
        }
      }
      if (wouldCreateCycle(edges, source, target)) continue
      edgeKeys.add(key)
      if (isMedia) {
        if (role === 'reference') {
          referenceCounts.set(target, (referenceCounts.get(target) ?? 0) + 1)
        } else if (role === 'last_frame') {
          lastFrameParents.add(target)
        } else {
          primaryParents.add(target)
        }
      }
      const takeId =
        sourceNode.kind === 'video-draft' && isCanvasUuid(candidate.take_id)
          ? candidate.take_id
          : undefined
      const cleanEdge: {
        source: string
        target: string
        take_id?: string
        role?: CanvasEdgeRole
      } = { source, target }
      if (takeId) cleanEdge.take_id = takeId
      if (isMedia && role) cleanEdge.role = role
      edges.push(cleanEdge)
    }
  }

  const assembly = sanitizeAssemblySpec(raw?.assembly ?? raw?.extensions?.assembly)
  return assembly ? { viewport, nodes, edges, assembly } : { viewport, nodes, edges }
}

const VALID_ASPECT_RATIOS = new Set<CanvasAspectRatio>(['16:9', '9:16', '1:1'])
const VALID_RESOLUTIONS = new Set<CanvasExportResolution>(['720p', '1080p'])
const VALID_FIT_MODES = new Set<CanvasFitMode>(['cover', 'contain'])
const VALID_SUBTITLE_STYLES = new Set<CanvasSubtitleStyle>(['cinematic', 'outline', 'pill', 'bold_short'])
const PRESET_SEGMENT_RE = /^[A-Za-z0-9._-]{1,128}$/
const HEX_COLOR_RE = /^#[0-9a-fA-F]{6}$/

function sanitizeAssemblySpec(raw: unknown): CanvasAssemblySpec | undefined {
  if (!raw || typeof raw !== 'object') return undefined
  const src = raw as Partial<CanvasAssemblySpec>
  const out: CanvasAssemblySpec = {}
  if (typeof src.aspect_ratio === 'string' && VALID_ASPECT_RATIOS.has(src.aspect_ratio as CanvasAspectRatio)) {
    out.aspect_ratio = src.aspect_ratio as CanvasAspectRatio
  }
  if (typeof src.resolution === 'string' && VALID_RESOLUTIONS.has(src.resolution as CanvasExportResolution)) {
    out.resolution = src.resolution as CanvasExportResolution
  }
  if (typeof src.fit_mode === 'string' && VALID_FIT_MODES.has(src.fit_mode as CanvasFitMode)) {
    out.fit_mode = src.fit_mode as CanvasFitMode
  }
  if (typeof src.align_climax === 'boolean') out.align_climax = src.align_climax
  if (Number.isInteger(src.climax_shot_index) && src.climax_shot_index! >= 0 && src.climax_shot_index! < 16) {
    out.climax_shot_index = src.climax_shot_index
  }
  if (Array.isArray(src.clips) && src.clips.length) {
    const volume = (value: number) => Number.isFinite(value) ? Math.max(0, Math.min(2, value)) : 1
    const time = (value?: number) => value && Number.isSafeInteger(value) && value > 0 ? value : 0
    out.clips = src.clips.slice(0, 16).filter(c => c && (isCanvasUuid(c.node_id) || isCanvasUuid(c.video_id) || isCanvasUuid(c.take_id))).map(c => ({
      node_id: isCanvasUuid(c.node_id) ? c.node_id : '',
      ...(isCanvasUuid(c.video_id) ? { video_id: c.video_id } : {}),
      ...(isCanvasUuid(c.take_id) ? { take_id: c.take_id } : {}),
      enabled: c.enabled !== false,
      trim_start_ms: time(c.trim_start_ms),
      trim_end_ms: time(c.trim_end_ms),
      video_volume: volume(c.video_volume),
      transition: c.transition === 'fade' ? 'fade' : 'none',
      transition_ms: Math.min(2000, time(c.transition_ms)),
      ...(isCanvasUuid(c.voiceover_audio_id) ? { voiceover_audio_id: c.voiceover_audio_id } : {}),
      ...(c.voiceover_volume != null ? { voiceover_volume: volume(c.voiceover_volume) } : {}),
    }))
  }
  if (src.bgm && typeof src.bgm === 'object') {
    const b = src.bgm as Partial<CanvasAssemblyBGM>
    const bgm: CanvasAssemblyBGM = {
      volume: typeof b.volume === 'number' && Number.isFinite(b.volume) ? Math.max(0, Math.min(1.5, b.volume)) : 0.25,
      loop: b.loop !== false,
      ducking: b.ducking !== false,
    }
    if (Number.isInteger(b.start_offset_ms) && b.start_offset_ms! >= 0 && b.start_offset_ms! <= 600000) bgm.start_offset_ms = b.start_offset_ms
    if (typeof b.preset_tag === 'string' && PRESET_SEGMENT_RE.test(b.preset_tag)) bgm.preset_tag = b.preset_tag
    if (isCanvasUuid(b.audio_id)) bgm.audio_id = b.audio_id
    if (typeof b.preset_id === 'string' && PRESET_SEGMENT_RE.test(b.preset_id)) bgm.preset_id = b.preset_id
    const prompt = sanitizeOptionalText(b.prompt, 500)
    if (prompt) bgm.prompt = prompt
    if (typeof b.fade_in_ms === 'number' && Number.isFinite(b.fade_in_ms) && b.fade_in_ms >= 0 && b.fade_in_ms <= 10000) {
      bgm.fade_in_ms = Math.round(b.fade_in_ms)
    }
    if (typeof b.fade_out_ms === 'number' && Number.isFinite(b.fade_out_ms) && b.fade_out_ms >= 0 && b.fade_out_ms <= 10000) {
      bgm.fade_out_ms = Math.round(b.fade_out_ms)
    }
    if (bgm.audio_id || bgm.preset_id || bgm.prompt || bgm.preset_tag) {
      out.bgm = bgm
    }
  }
  if (src.subtitles && typeof src.subtitles === 'object') {
    const s = src.subtitles as Partial<CanvasAssemblySubtitles>
    const subs: CanvasAssemblySubtitles = {
      enabled: Boolean(s.enabled),
    }
    if (typeof s.style === 'string' && VALID_SUBTITLE_STYLES.has(s.style as CanvasSubtitleStyle)) {
      subs.style = s.style as CanvasSubtitleStyle
    }
    if (Array.isArray(s.cues) && s.cues.length) {
      const cues = s.cues
        .slice(0, 120)
        .filter(
          c =>
            c &&
            typeof c.start_ms === 'number' &&
            typeof c.end_ms === 'number' &&
            c.start_ms >= 0 &&
            c.end_ms > c.start_ms &&
            typeof c.text === 'string',
        )
        .map(c => ({
          start_ms: Math.round(c.start_ms),
          end_ms: Math.round(c.end_ms),
          text: sliceUnicodeCodePoints(stripCanvasControlChars(c.text), 240),
        }))
        .filter(c => c.text.length > 0)
      if (cues.length) subs.cues = cues
    }
    out.subtitles = subs
  }
  if (src.outro_card && typeof src.outro_card === 'object') {
    const o = src.outro_card as Partial<CanvasAssemblyOutroCard>
    const card: CanvasAssemblyOutroCard = { enabled: Boolean(o.enabled) }
    const title = sanitizeOptionalText(o.title, 80)
    const subtitle = sanitizeOptionalText(o.subtitle, 140)
    if (title) card.title = title
    if (subtitle) card.subtitle = subtitle
    if (isCanvasUuid(o.overlay_id)) card.overlay_id = o.overlay_id
    if (typeof o.duration_ms === 'number' && Number.isFinite(o.duration_ms) && o.duration_ms >= 0 && o.duration_ms <= 5000) {
      card.duration_ms = Math.round(o.duration_ms)
    }
    if (typeof o.bg_color === 'string' && HEX_COLOR_RE.test(o.bg_color.trim())) {
      card.bg_color = o.bg_color.trim()
    }
    if (card.enabled || card.title || card.subtitle || card.overlay_id) {
      out.outro_card = card
    }
  }
  return Object.keys(out).length > 0 ? out : undefined
}

export function emptyCanvasDocument(): CanvasDocument {
  return {
    viewport: { ...DEFAULT_VIEWPORT },
    nodes: [],
    edges: [],
  }
}

export function cloneCanvasDocument(doc: CanvasDocument): CanvasDocument {
  return sanitizeDocument(doc)
}

export interface IncomingMediaEdge {
  readonly edge: CanvasEdgeDoc
  readonly sourceNode: CanvasNodeDoc
  readonly role: CanvasEdgeRole
}

export function normalizeEdgeRole(role?: CanvasEdgeRole): CanvasEdgeRole {
  if (role === 'last_frame' || role === 'reference') return role
  return 'first_frame'
}

export function findIncomingMediaEdges(
  doc: CanvasDocument,
  draftNodeId: string,
): IncomingMediaEdge[] {
  const result: IncomingMediaEdge[] = []
  for (const edge of doc.edges) {
    if (edge.target !== draftNodeId) continue
    const sourceNode = doc.nodes.find(node => node.id === edge.source)
    if (sourceNode && isMediaEdgeKinds(sourceNode.kind, 'video-draft')) {
      result.push({ edge, sourceNode, role: normalizeEdgeRole(edge.role) })
    }
  }
  return result
}

export function findParentMediaEdge(
  doc: CanvasDocument,
  draftNodeId: string,
): { readonly edge: CanvasEdgeDoc; readonly sourceNode: CanvasNodeDoc } | null {
  for (const edge of doc.edges) {
    if (edge.target !== draftNodeId) continue
    if (edge.role === 'last_frame' || edge.role === 'reference') continue
    const sourceNode = doc.nodes.find(node => node.id === edge.source)
    if (sourceNode && isMediaEdgeKinds(sourceNode.kind, 'video-draft')) {
      return { edge, sourceNode }
    }
  }
  return null
}

export function findSourceImageNode(
  doc: CanvasDocument,
  draftNodeId: string,
): CanvasNodeDoc | null {
  const parent = findParentMediaEdge(doc, draftNodeId)
  return parent?.sourceNode.kind === 'image' ? parent.sourceNode : null
}

export function findDerivedDraftNodes(
  doc: CanvasDocument,
  sourceNodeId: string,
): CanvasNodeDoc[] {
  const sourceNode = doc.nodes.find(node => node.id === sourceNodeId)
  if (!sourceNode || sourceNode.kind === 'note' || sourceNode.kind === 'group') return []
  const targetIds = new Set(
    doc.edges.filter(edge => edge.source === sourceNodeId).map(edge => edge.target),
  )
  return doc.nodes.filter(node => node.kind === 'video-draft' && targetIds.has(node.id))
}

export function findUpstreamChain(doc: CanvasDocument, nodeId: string): CanvasNodeDoc[] {
  const chain: CanvasNodeDoc[] = []
  const visited = new Set<string>([nodeId])
  let cursor = nodeId
  while (true) {
    const parent = findParentMediaEdge(doc, cursor)
    if (!parent || visited.has(parent.sourceNode.id)) break
    visited.add(parent.sourceNode.id)
    chain.unshift(parent.sourceNode)
    cursor = parent.sourceNode.id
  }
  return chain
}

export interface DraftLineageInfo {
  readonly mode: CanvasDraftContinuationMode
  readonly continuation: boolean
  readonly parentNode: CanvasNodeDoc | null
  readonly parentEdge: CanvasEdgeDoc | null
  readonly originNode: CanvasNodeDoc | null
  readonly image?: CanvasImageLocator
  readonly videoId?: string
  readonly takeId?: string
}

export function resolveDraftLineage(
  doc: CanvasDocument,
  draftNodeId: string,
  visited: Set<string> = new Set(),
): DraftLineageInfo {
  if (visited.has(draftNodeId)) {
    return { mode: 'none', continuation: false, parentNode: null, parentEdge: null, originNode: null }
  }
  visited.add(draftNodeId)
  const parent = findParentMediaEdge(doc, draftNodeId)
  if (!parent) {
    return { mode: 'none', continuation: false, parentNode: null, parentEdge: null, originNode: null }
  }
  const { edge, sourceNode } = parent
  if (sourceNode.kind === 'image') {
    return {
      mode: 'direct-image',
      continuation: false,
      parentNode: sourceNode,
      parentEdge: edge,
      originNode: sourceNode,
      ...(sourceNode.image ? { image: sourceNode.image } : {}),
    }
  }
  if (sourceNode.kind === 'video') {
    return {
      mode: 'imported-video-tail',
      continuation: true,
      parentNode: sourceNode,
      parentEdge: edge,
      originNode: sourceNode,
      ...(sourceNode.video_id ? { videoId: sourceNode.video_id } : {}),
    }
  }
  if (edge.take_id) {
    return {
      mode: 'take-tail',
      continuation: true,
      parentNode: sourceNode,
      parentEdge: edge,
      originNode: sourceNode,
      videoId: edge.take_id,
      takeId: edge.take_id,
    }
  }
  const inherited = resolveDraftLineage(doc, sourceNode.id, visited)
  return {
    mode: 'inherit-input',
    continuation: true,
    parentNode: sourceNode,
    parentEdge: edge,
    originNode: inherited.originNode ?? sourceNode,
    ...(inherited.image ? { image: inherited.image } : {}),
    ...(inherited.videoId ? { videoId: inherited.videoId } : {}),
    ...(inherited.takeId ? { takeId: inherited.takeId } : {}),
  }
}

export function isValidCanvasConnection(
  doc: CanvasDocument,
  sourceId: string,
  targetId: string,
  attempts?: readonly Pick<CanvasAttempt, 'node_id'>[],
  role?: CanvasEdgeRole,
): boolean {
  if (!isCanvasUuid(sourceId) || !isCanvasUuid(targetId) || sourceId === targetId) return false
  if (doc.edges.length >= MAX_CANVAS_EDGES) return false
  const source = doc.nodes.find(n => n.id === sourceId)
  const target = doc.nodes.find(n => n.id === targetId)
  if (!source || !target) return false
  if (!isAllowedEdgeKinds(source.kind, target.kind)) return false
  if (doc.edges.some(edge => edge.source === sourceId && edge.target === targetId)) return false
  if (isMediaEdgeKinds(source.kind, target.kind)) {
    if (attempts?.some(attempt => attempt.node_id === targetId)) return false
    const incoming = findIncomingMediaEdges(doc, targetId)
    const hasPrimary = incoming.some(item => item.role === 'first_frame')
    const hasLast = incoming.some(item => item.role === 'last_frame')
    const refCount = incoming.filter(item => item.role === 'reference').length
    const effectiveRole = role ?? 'first_frame'
    if (effectiveRole === 'reference') {
      if (hasPrimary || hasLast || refCount >= MAX_REFERENCE_EDGES) return false
    } else if (effectiveRole === 'last_frame') {
      if (refCount > 0 || hasLast) return false
    } else {
      if (refCount > 0 || hasPrimary) return false
    }
  } else if (role !== undefined) {
    return false
  }
  return !wouldCreateCycle(doc.edges, sourceId, targetId)
}

export function resolveNextMediaRole(
  doc: CanvasDocument,
  sourceId: string,
  targetId: string,
  attempts?: readonly Pick<CanvasAttempt, 'node_id'>[],
): { readonly valid: true; readonly role?: CanvasEdgeRole } | { readonly valid: false } {
  const source = doc.nodes.find(n => n.id === sourceId)
  const target = doc.nodes.find(n => n.id === targetId)
  if (!source || !target) return { valid: false }
  if (!isMediaEdgeKinds(source.kind, target.kind)) {
    return isValidCanvasConnection(doc, sourceId, targetId, attempts)
      ? { valid: true }
      : { valid: false }
  }
  if (isValidCanvasConnection(doc, sourceId, targetId, attempts)) {
    return { valid: true }
  }
  if (isValidCanvasConnection(doc, sourceId, targetId, attempts, 'last_frame')) {
    return { valid: true, role: 'last_frame' }
  }
  if (isValidCanvasConnection(doc, sourceId, targetId, attempts, 'reference')) {
    return { valid: true, role: 'reference' }
  }
  return { valid: false }
}

export function canRemoveEdge(
  doc: CanvasDocument,
  sourceId: string,
  targetId: string,
  attempts?: readonly Pick<CanvasAttempt, 'node_id'>[],
): { readonly ok: boolean; readonly reason?: string } {
  const edge = doc.edges.find(item => item.source === sourceId && item.target === targetId)
  if (!edge) return { ok: false, reason: '找不到该连线。' }
  const src = doc.nodes.find(n => n.id === sourceId)
  const dst = doc.nodes.find(n => n.id === targetId)
  if (src && dst && isMediaEdgeKinds(src.kind, dst.kind)) {
    if (attempts?.some(attempt => attempt.node_id === targetId)) {
      return {
        ok: false,
        reason: '该分镜已有提交记录，为保证计费与溯源一致，不可断开其输入连线。',
      }
    }
    const simulated: CanvasDocument = {
      viewport: doc.viewport,
      nodes: doc.nodes,
      edges: doc.edges.filter(item => !(item.source === sourceId && item.target === targetId)),
    }
    const lock = checkBoundDraftInputsUnchanged(doc, simulated, attempts)
    if (!lock.ok) return lock
  }
  return { ok: true }
}

function boundMediaSignature(doc: CanvasDocument, draftId: string): string {
  const incoming = findIncomingMediaEdges(doc, draftId)
    .map(item => ({
      source: item.edge.source,
      target: item.edge.target,
      take_id: item.edge.take_id || '',
      role: item.edge.role || '',
    }))
    .sort((a, b) => `${a.role}:${a.source}:${a.take_id}`.localeCompare(`${b.role}:${b.source}:${b.take_id}`))
  const lineage = resolveDraftLineage(doc, draftId)
  return JSON.stringify({
    incoming,
    image: lineage.image ?? null,
    videoId: lineage.videoId ?? '',
    takeId: lineage.takeId ?? '',
  })
}

// An unrendered ancestor still carries a bound shot's provenance even when its resolved input is text.
function retainsBoundSources(doc: CanvasDocument, draftId: string, retained: ReadonlySet<string>): boolean {
  return findIncomingMediaEdges(doc, draftId).every(input => {
    let edge: CanvasEdgeDoc | undefined = input.edge
    const visited = new Set<string>()
    while (edge) {
      if (!retained.has(edge.source) || visited.has(edge.source)) return false
      if (edge.take_id) break
      visited.add(edge.source)
      edge = findParentMediaEdge(doc, edge.source)?.edge
    }
    return true
  })
}

function checkBoundDraftInputsUnchanged(
  beforeDoc: CanvasDocument,
  afterDoc: CanvasDocument,
  attempts?: readonly Pick<CanvasAttempt, 'node_id'>[],
): { readonly ok: boolean; readonly reason?: string; readonly blockedDraftTitles?: readonly string[] } {
  if (!attempts?.length) return { ok: true }
  const boundDraftIds = new Set(attempts.map(item => item.node_id))
  const remainingBoundDrafts = afterDoc.nodes.filter(
    node => node.kind === 'video-draft' && boundDraftIds.has(node.id),
  )
  if (!remainingBoundDrafts.length) return { ok: true }

  const blockedTitles: string[] = []
  const retained = afterDoc.nodes.length < beforeDoc.nodes.length ? new Set(afterDoc.nodes.map(n => n.id)) : null
  for (const draft of remainingBoundDrafts) {
    if ((retained && !retainsBoundSources(beforeDoc, draft.id, retained)) ||
        boundMediaSignature(beforeDoc, draft.id) !== boundMediaSignature(afterDoc, draft.id)) {
      blockedTitles.push(draft.title?.trim() || '已提交分镜')
    }
  }
  if (!blockedTitles.length) return { ok: true }
  const label = blockedTitles.slice(0, 2).map(t => `「${t}」`).join('、')
  const suffix = blockedTitles.length > 2 ? `等 ${blockedTitles.length} 个分镜` : ''
  return {
    ok: false,
    blockedDraftTitles: blockedTitles,
    reason: `${label}${suffix}已有提交记录并依赖该上游素材，为保护计费与溯源一致，不可单独删除此节点；如需移除，请一并移除相关分镜。`,
  }
}

export function canRemoveNodes(
  doc: CanvasDocument,
  ids: readonly string[],
  attempts?: readonly Pick<CanvasAttempt, 'node_id'>[],
): { readonly ok: boolean; readonly reason?: string; readonly blockedDraftTitles?: readonly string[] } {
  if (!ids.length || !attempts?.length) return { ok: true }
  const idSet = new Set(ids)
  const simulated: CanvasDocument = {
    viewport: doc.viewport,
    nodes: doc.nodes.filter(n => !idSet.has(n.id)),
    edges: doc.edges.filter(e => !idSet.has(e.source) && !idSet.has(e.target)),
  }
  return checkBoundDraftInputsUnchanged(doc, simulated, attempts)
}

export function computeAutoLayout(doc: CanvasDocument): CanvasDocument {
  const groups = doc.nodes.filter(n => n.kind === 'group')
  const regular = doc.nodes.filter(n => n.kind !== 'group')
  if (!regular.length) return doc

  // Track which regular nodes lived inside each group before layout so groups wrap them cleanly after.
  const groupMembers = new Map<string, string[]>()
  for (const grp of groups) {
    const gDim = getNodeDimensions(grp)
    const members: string[] = []
    for (const node of regular) {
      const nDim = getNodeDimensions(node)
      const cx = node.x + nDim.width / 2
      const cy = node.y + nDim.height / 2
      if (cx >= grp.x && cx <= grp.x + gDim.width && cy >= grp.y && cy <= grp.y + gDim.height) {
        members.push(node.id)
      }
    }
    groupMembers.set(grp.id, members)
  }

  const regularIds = new Set(regular.map(n => n.id))
  const inEdges = new Map<string, string[]>()
  const outEdges = new Map<string, string[]>()
  const undirected = new Map<string, Set<string>>()
  for (const node of regular) {
    inEdges.set(node.id, [])
    outEdges.set(node.id, [])
    undirected.set(node.id, new Set())
  }
  for (const edge of doc.edges) {
    if (!regularIds.has(edge.source) || !regularIds.has(edge.target)) continue
    outEdges.get(edge.source)!.push(edge.target)
    inEdges.get(edge.target)!.push(edge.source)
    undirected.get(edge.source)!.add(edge.target)
    undirected.get(edge.target)!.add(edge.source)
  }

  // Split into connected components ordered by their original top-left anchor.
  const visited = new Set<string>()
  const components: CanvasNodeDoc[][] = []
  const sortedRegular = [...regular].sort((a, b) => (a.y - b.y) || (a.x - b.x))
  for (const start of sortedRegular) {
    if (visited.has(start.id)) continue
    const comp: CanvasNodeDoc[] = []
    const queue = [start.id]
    visited.add(start.id)
    while (queue.length) {
      const currId = queue.shift()!
      const currNode = regular.find(n => n.id === currId)
      if (currNode) comp.push(currNode)
      for (const nextId of undirected.get(currId) ?? []) {
        if (!visited.has(nextId)) {
          visited.add(nextId)
          queue.push(nextId)
        }
      }
    }
    components.push(comp)
  }

  const colGap = 110
  const rowGap = 56
  const compGap = 96
  const startX = 80
  let cursorY = 80

  const nextCoords = new Map<string, { x: number; y: number }>()

  for (const comp of components) {
    const compIds = new Set(comp.map(n => n.id))
    const depth = new Map<string, number>()
    const indeg = new Map<string, number>()
    for (const node of comp) {
      const parents = (inEdges.get(node.id) ?? []).filter(id => compIds.has(id))
      indeg.set(node.id, parents.length)
      depth.set(node.id, 0)
    }
    const topoQueue = comp
      .filter(n => (indeg.get(n.id) ?? 0) === 0)
      .sort((a, b) => (a.y - b.y) || (a.x - b.x))
      .map(n => n.id)
    while (topoQueue.length) {
      const curr = topoQueue.shift()!
      const currDepth = depth.get(curr) ?? 0
      for (const child of outEdges.get(curr) ?? []) {
        if (!compIds.has(child)) continue
        depth.set(child, Math.max(depth.get(child) ?? 0, currDepth + 1))
        const rem = (indeg.get(child) ?? 1) - 1
        indeg.set(child, rem)
        if (rem === 0) topoQueue.push(child)
      }
    }

    const columns = new Map<number, CanvasNodeDoc[]>()
    for (const node of comp) {
      const col = depth.get(node.id) ?? 0
      const list = columns.get(col)
      if (list) list.push(node)
      else columns.set(col, [node])
    }

    const sortedCols = Array.from(columns.keys()).sort((a, b) => a - b)
    let xCursor = startX
    let compBottom = cursorY
    for (const col of sortedCols) {
      const items = columns.get(col)!.sort((a, b) => (a.y - b.y) || (a.x - b.x))
      let maxColW = DEFAULT_NODE_WIDTH
      let yCursor = cursorY
      for (const item of items) {
        const dim = getNodeDimensions(item)
        maxColW = Math.max(maxColW, dim.width)
        nextCoords.set(item.id, { x: Math.round(xCursor), y: Math.round(yCursor) })
        yCursor += dim.height + rowGap
      }
      compBottom = Math.max(compBottom, yCursor - rowGap)
      xCursor += maxColW + colGap
    }
    cursorY = compBottom + compGap
  }

  const nextNodes = doc.nodes.map(node => {
    if (node.kind !== 'group') {
      const pt = nextCoords.get(node.id)
      return pt ? { ...node, x: pt.x, y: pt.y } : node
    }
    const members = groupMembers.get(node.id) ?? []
    if (!members.length) {
      const gDim = getNodeDimensions(node)
      const y = Math.round(cursorY)
      cursorY += gDim.height + compGap
      return { ...node, x: startX, y }
    }
    let minX = Infinity
    let minY = Infinity
    let maxX = -Infinity
    let maxY = -Infinity
    for (const mId of members) {
      const mNode = regular.find(n => n.id === mId)
      const pt = nextCoords.get(mId)
      if (!mNode || !pt) continue
      const dim = getNodeDimensions(mNode)
      minX = Math.min(minX, pt.x)
      minY = Math.min(minY, pt.y)
      maxX = Math.max(maxX, pt.x + dim.width)
      maxY = Math.max(maxY, pt.y + dim.height)
    }
    if (!Number.isFinite(minX)) return node
    const padLeft = 28
    const padRight = 64
    const padTop = 52
    const padBottom = 36
    return {
      ...node,
      x: Math.round(minX - padLeft),
      y: Math.round(minY - padTop),
      width: Math.max(MIN_NODE_WIDTH, Math.round(maxX - minX + padLeft + padRight)),
      height: Math.max(MIN_NODE_HEIGHT, Math.round(maxY - minY + padTop + padBottom)),
    }
  })

  return sanitizeDocument({
    ...doc,
    nodes: nextNodes,
  })
}

export function branchLetter(index: number): string {
  const safe = Math.max(0, Math.floor(index))
  if (safe < 26) return String.fromCharCode(65 + safe)
  return `#${safe + 1}`
}
