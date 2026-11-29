/**
 * Thin adapter over vendored BeatDesign upstream helpers.
 * Reuses BeatDesign's resolveCanvasPlacement, resolveNonOverlappingPlacement and
 * resolvePinnedGenerationOutputId without reimplementing them.
 */
import {
  resolveCanvasPlacement,
  resolveNonOverlappingPlacement,
  type CanvasOccupiedFrame,
} from './upstream/upload-layout'
import { resolvePinnedGenerationOutputId } from './upstream/generation-history'
import {
  resolveVideoFrameTimestamp,
  type ExtractedVideoFrame,
} from './upstream/video-frame'
import type { CanvasCardStatus, CanvasOutputCard } from './upstream/canvas-types'
import { DEFAULT_NODE_HEIGHT, DEFAULT_NODE_WIDTH, getNodeDimensions } from './document'
import type {
  CanvasAttempt,
  CanvasNodeDoc,
  CanvasNodeKind,
  CanvasTake,
} from './types'

export interface PlacementOptions {
  readonly existingNodes: readonly CanvasNodeDoc[]
  readonly measuredSizes?: ReadonlyMap<string, { readonly width: number; readonly height: number }>
  readonly anchorNode?: CanvasNodeDoc | null
  readonly explicitDropPosition?: { readonly x: number; readonly y: number } | null
  readonly kind: CanvasNodeKind
}

function frameForNode(
  node: CanvasNodeDoc,
  measuredSizes?: ReadonlyMap<string, { readonly width: number; readonly height: number }>,
): CanvasOccupiedFrame {
  const measured = measuredSizes?.get(node.id)
  const fallback = getNodeDimensions(node)
  return {
    x: node.x,
    y: node.y,
    w: measured && measured.width > 0 ? measured.width : fallback.width,
    h: measured && measured.height > 0 ? measured.height : fallback.height,
  }
}

export function placeNewCanvasNode(options: PlacementOptions): { x: number; y: number } {
  const fallback = getNodeDimensions({ kind: options.kind })
  const w = fallback.width || DEFAULT_NODE_WIDTH
  const h = fallback.height || DEFAULT_NODE_HEIGHT[options.kind]
  const occupied: CanvasOccupiedFrame[] = options.existingNodes
    .filter(node => node.kind !== 'group')
    .map(node => frameForNode(node, options.measuredSizes))

  if (options.explicitDropPosition != null) {
    const placed = resolveNonOverlappingPlacement({
      x: Math.round(options.explicitDropPosition.x),
      y: Math.round(options.explicitDropPosition.y),
      w,
      h,
      occupied,
    })
    return { x: Math.round(placed.x), y: Math.round(placed.y) }
  }

  const sourceFrames = options.anchorNode
    ? [frameForNode(options.anchorNode, options.measuredSizes)]
    : []

  const placed = resolveCanvasPlacement({
    sourceFrames,
    occupied,
    size: { w, h },
    origin: { x: 80, y: 80 },
    referenceGap: 164,
  })

  return {
    x: Math.round(placed.x),
    y: Math.round(placed.y),
  }
}

function mapAttemptStatus(attempt: CanvasAttempt): CanvasCardStatus {
  if (attempt.unavailable) return 'failed'
  const status = attempt.job?.status
  if (!status) return 'pending'
  if (status === 'completed') return 'succeeded'
  if (status === 'running') return 'processing'
  if (status === 'failed' || status === 'expired') return 'failed'
  return 'pending'
}

/** A take can be pinned or continued from only once it is a completed, still-authorized video. */
export function isUsableTake(take: Pick<CanvasTake, 'unavailable' | 'job'>): boolean {
  return !take.unavailable && take.job?.status === 'completed' && Boolean(take.job.id)
}

// Fixed-width ISO keys make the vendored string comparison chronological regardless of the
// server's fractional-second precision; unparseable times sort first.
function attemptTimeKey(attempt: CanvasAttempt): string {
  const ms = Date.parse(attempt.created_at || '')
  return Number.isFinite(ms) ? new Date(ms).toISOString() : ''
}

/**
 * The single "current take" resolver for a video-draft node, shared by the board, inspector,
 * top bar, branch labels, continuation (newDraft), pin and the video studio handoff.
 *
 * - Only attempts of this node are included (other branches are excluded).
 * - Takes are numbered v1..vN chronologically over every attempt, failed ones included, so a
 *   label never shifts when a sibling take fails or completes out of order.
 * - The current take is BeatDesign's resolvePinnedGenerationOutputId: the pinned take when it is
 *   a usable completed video, otherwise the newest usable completed take, otherwise the newest
 *   non-failed attempt (honest running status), otherwise the newest attempt.
 * Never attaches arbitrary URLs: url is always null and resultText carries only the authorized
 * internal job ID of a usable completed take.
 */
export function resolveDraftTakes(
  draftNode: Pick<CanvasNodeDoc, 'id' | 'pinned_id'>,
  allAttempts: readonly CanvasAttempt[],
): { takes: CanvasTake[]; activeTake: CanvasTake | null; pinnedRequestId: string | null } {
  const scoped = allAttempts
    .filter(attempt => attempt.node_id === draftNode.id)
    .map(attempt => ({ attempt, key: attemptTimeKey(attempt) }))
    .sort((a, b) => a.key.localeCompare(b.key) || a.attempt.request_id.localeCompare(b.attempt.request_id))
  if (!scoped.length) {
    return { takes: [], activeTake: null, pinnedRequestId: null }
  }

  const outputs: CanvasOutputCard[] = scoped.map(({ attempt, key }) => {
    const status = mapAttemptStatus(attempt)
    const usableCompleted = status === 'succeeded' && Boolean(attempt.job?.id)
    return {
      kind: 'output',
      id: attempt.request_id,
      sourceConfigCardId: attempt.node_id,
      type: 'video',
      url: null,
      status,
      resultText: usableCompleted ? attempt.job!.id : null,
      generationSnapshot: { capturedAt: key },
    }
  })
  const pinnedOutputId = draftNode.pinned_id ?? null
  const currentId =
    resolvePinnedGenerationOutputId({ outputs, pinnedOutputId }) ?? scoped[scoped.length - 1]!.attempt.request_id
  const effectivePin = pinnedOutputId === currentId ? pinnedOutputId : null

  const takes: CanvasTake[] = scoped.map(({ attempt }, index) => ({
    requestId: attempt.request_id,
    createdAt: attempt.created_at || '',
    unavailable: Boolean(attempt.unavailable),
    job: attempt.job,
    isPinned: attempt.request_id === effectivePin,
    isActive: attempt.request_id === currentId,
    takeNumber: index + 1,
  }))

  return {
    takes,
    activeTake: takes.find(take => take.isActive) ?? null,
    pinnedRequestId: effectivePin,
  }
}

/**
 * The take a continuation (tail-frame next shot) uses: the current take when it is a usable
 * completed video. Shared by the top-bar label, newDraft's take_id and the new draft's title.
 */
export function resolveContinuationTake(
  draftNode: Pick<CanvasNodeDoc, 'id' | 'pinned_id'>,
  allAttempts: readonly CanvasAttempt[],
): CanvasTake | null {
  const { activeTake } = resolveDraftTakes(draftNode, allAttempts)
  return activeTake && isUsableTake(activeTake) ? activeTake : null
}

function waitForAbortableVideoEvent(
  video: HTMLVideoElement,
  eventName: 'loadedmetadata' | 'seeked',
  signal: AbortSignal,
): Promise<void> {
  return new Promise<void>((resolve, reject) => {
    if (signal.aborted) {
      reject(signal.reason ?? new DOMException('已取消尾帧提取。', 'AbortError'))
      return
    }
    const cleanup = () => {
      video.removeEventListener(eventName, handleSuccess)
      video.removeEventListener('error', handleError)
      signal.removeEventListener('abort', handleAbort)
    }
    const handleSuccess = () => {
      cleanup()
      resolve()
    }
    const handleError = () => {
      cleanup()
      reject(new Error('无法解码上一镜成片视频画面，未提交视频。'))
    }
    const handleAbort = () => {
      cleanup()
      reject(signal.reason ?? new DOMException('已取消尾帧提取。', 'AbortError'))
    }
    video.addEventListener(eventName, handleSuccess, { once: true })
    video.addEventListener('error', handleError, { once: true })
    signal.addEventListener('abort', handleAbort, { once: true })
  })
}

/**
 * Host safety wrapper around BeatDesign's `resolveVideoFrameTimestamp`:
 * - Checks pixel bounds (`maxPixels`) BEFORE allocating `<canvas>` backing memory.
 * - Immediately detaches listeners and releases `<video>` media resources on error, timeout, or AbortSignal.
 */
export async function extractBoundedVideoFrame(options: {
  readonly url: string
  readonly position?: 'first' | 'last' | number
  readonly filename?: string
  readonly maxPixels: number
  readonly signal: AbortSignal
}): Promise<ExtractedVideoFrame> {
  const { url, position = 'last', filename = 'video-tail-frame.png', maxPixels, signal } = options
  if (typeof document === 'undefined') {
    throw new Error('Video frame extraction requires the local browser runtime')
  }
  signal.throwIfAborted()
  const video = document.createElement('video')
  video.preload = 'auto'
  video.muted = true
  video.playsInline = true
  let cleaned = false
  const cleanup = () => {
    if (cleaned) return
    cleaned = true
    video.pause()
    video.removeAttribute('src')
    video.load()
  }
  const onAbortCleanup = () => cleanup()
  signal.addEventListener('abort', onAbortCleanup, { once: true })

  try {
    const metadataReady = waitForAbortableVideoEvent(video, 'loadedmetadata', signal)
    video.src = url
    video.load()
    await metadataReady
    signal.throwIfAborted()
    if (video.videoWidth <= 0 || video.videoHeight <= 0) {
      throw new TypeError('未能读取上一镜成片的有效画面尺寸。')
    }
    if (video.videoWidth * video.videoHeight > maxPixels) {
      throw new RangeError('上一镜成片画面像素超出安全上限，无法提取尾帧。')
    }
    const timeSeconds = resolveVideoFrameTimestamp({
      durationSeconds: video.duration,
      position,
    })
    const seekReady = waitForAbortableVideoEvent(video, 'seeked', signal)
    video.currentTime = timeSeconds
    await seekReady
    signal.throwIfAborted()

    const canvas = document.createElement('canvas')
    canvas.width = video.videoWidth
    canvas.height = video.videoHeight
    const context = canvas.getContext('2d')
    if (!context) throw new Error('浏览器无法初始化尾帧绘制画布。')
    context.drawImage(video, 0, 0, canvas.width, canvas.height)
    const blob = await new Promise<Blob>((resolve, reject) => {
      canvas.toBlob(result => {
        if (result) resolve(result)
        else reject(new Error('未能编码 PNG 尾帧图像。'))
      }, 'image/png')
    })
    signal.throwIfAborted()
    return {
      file: new File([blob], filename, { type: 'image/png' }),
      width: canvas.width,
      height: canvas.height,
      timeSeconds,
      durationSeconds: video.duration,
    }
  } finally {
    signal.removeEventListener('abort', onAbortCleanup)
    cleanup()
  }
}
