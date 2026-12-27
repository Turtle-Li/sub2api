import { computed, getCurrentScope, onScopeDispose, ref, shallowRef } from 'vue'
import { digitalAssetAPI } from '@/api/digitalAsset'
import type { CharacterResolveResponse } from '@/types/digitalAsset'
import { studioAPI, readImage as blobToDataURL } from '@/features/image-studio/api'
import {
  acceptsVideoImage,
  validateVideoImage,
  videoDurationMode,
  videoFrameRequestMiB,
  videoStudio,
  VIDEO_IMAGE_MAX_BYTES,
  type VideoJob,
  type VideoModel,
  type VideoSubmission,
} from '@/features/video-studio/api'
import { videoQuoteAmount, videoQuoteId } from '@/features/video-studio/quote'
import { TAIL_FRAME_DECODE_TIMEOUT_MS, TAIL_FRAME_MAX_PIXELS } from '@/features/video-studio/source'
import { creativeCanvasApi, getApiErrorMessage, getApiErrorStatus } from './api'
import {
  createCanvasUuid,
  findIncomingMediaEdges,
  findParentMediaEdge,
  isCanvasUuid,
  resolveDraftLineage,
  sanitizeImageLocator,
} from './document'
import type { CanvasDocument, CanvasImageLocator, CreativeCanvas } from './types'
import { extractBoundedVideoFrame, resolveDraftTakes } from './upstreamAdapter'

export type BatchShotInputMode =
  | 'text'
  | 'image'
  | 'existing-video-tail'
  | 'pending-upstream-tail'

export interface BatchTopologyEntry {
  readonly nodeId: string
  readonly title: string
  readonly prompt: string
  readonly inputMode: BatchShotInputMode
  readonly requiresMedia: boolean
  /** Upstream video-draft node ID when this shot continues from an upstream shot in the same batch. */
  readonly upstreamDraftId?: string
  /** Upstream video-draft title for display. */
  readonly upstreamTitle?: string
  /** Upstream video-draft node ID whose existing completed take can be auto-pinned on submit. */
  readonly autoPinTakeSourceId?: string
  readonly autoPinTakeId?: string
  /** Direct or inherited image locator when inputMode === 'image'. */
  readonly imageLocator?: CanvasImageLocator
  /** Existing completed video ID when inputMode === 'existing-video-tail'. */
  readonly videoId?: string
  readonly blockedReason?: string
}

export interface BatchQuoteConfig {
  readonly model: VideoModel
  readonly size: string
  readonly seconds: number
  readonly audio?: boolean
}

export interface BatchQuoteSummary {
  readonly valid: boolean
  readonly currency: 'CNY' | 'USD'
  readonly unitAmount: number | null
  readonly totalAmount: number | null
  readonly eligibleCount: number
  readonly error: string
  readonly modelBlockedReasons: Readonly<Record<string, string>>
}

export type BatchRenderItemStatus =
  | 'queued'
  | 'waiting_upstream'
  | 'preparing'
  | 'binding'
  | 'submitting'
  | 'running'
  | 'completed'
  | 'failed'
  | 'uncertain'
  | 'skipped'

export interface BatchRenderItemState {
  readonly nodeId: string
  readonly title: string
  readonly inputMode: BatchShotInputMode
  readonly upstreamDraftId?: string
  readonly upstreamTitle?: string
  status: BatchRenderItemStatus
  requestId?: string
  jobId?: string
  error?: string
  retryable: boolean
}

export interface BatchRenderStartInput {
  readonly shotIds: readonly string[]
  readonly modelId: string
  readonly size: string
  readonly seconds: number
  readonly audio?: boolean
  readonly expectedUnitAmount: number
  readonly expectedCurrency: 'CNY' | 'USD'
}

export type BatchRenderStartResult =
  | { readonly ok: true; readonly startedCount: number }
  | { readonly ok: false; readonly message: string; readonly quoteChanged?: boolean }

export interface UseCanvasBatchRenderDeps {
  readonly getBoard: () => CreativeCanvas | null
  readonly getDoc: () => CanvasDocument
  readonly getUserId: () => number | null
  readonly hasConflict: () => boolean
  readonly hasPendingSave: () => boolean
  readonly saveBoard: () => Promise<boolean>
  readonly refreshBoardSilently: () => Promise<void>
  readonly pinEdgeTakeId: (sourceId: string, targetId: string, takeId: string) => boolean
  readonly onNotice?: (message: string) => void
  readonly maxConcurrency?: number
  readonly pollIntervalMs?: number
  readonly maxPollMs?: number
  readonly fetchModels?: (signal?: AbortSignal) => Promise<{ enabled: boolean; items: VideoModel[] }>
  readonly readOriginalImage?: (
    userId: number,
    locator: CanvasImageLocator,
    signal: AbortSignal,
  ) => Promise<string>
  readonly extractTailFrame?: (videoId: string, signal: AbortSignal) => Promise<string>
  readonly bindAttempt?: (
    canvasId: string,
    nodeId: string,
    requestId: string,
    revision: number,
    signal?: AbortSignal,
  ) => Promise<void>
  readonly submitVideo?: (body: VideoSubmission, signal?: AbortSignal) => Promise<VideoJob>
  readonly pollVideoJob?: (id: string, signal?: AbortSignal) => Promise<VideoJob>
}

const DEFAULT_MAX_CONCURRENCY = 2
const DEFAULT_POLL_INTERVAL_MS = 4_000
const DEFAULT_MAX_POLL_MS = 15 * 60_000
const DEFAULT_CC_MAX_POLL_MS = 30 * 60_000
const QUOTE_REFRESH_TTL_MS = 2 * 60_000

function isAbortLike(err: unknown): boolean {
  if (err instanceof DOMException && err.name === 'AbortError') return true
  if (err && typeof err === 'object' && 'name' in err && (err as { name?: string }).name === 'AbortError') {
    return true
  }
  return false
}

function modelSupportsImageInput(model: VideoModel): boolean {
  if (model.supports_frames) return true
  if (model.max_references > 0) {
    return !model.reference_kinds?.length || model.reference_kinds.includes('image')
  }
  return false
}

function modelRequiresImageInput(model: VideoModel): boolean {
  return model.id === 'wan/wan2.7-i2v' || model.id === 'wan/wan2.7-r2v'
}

export function formatBatchCurrency(amount: number, currency: 'CNY' | 'USD'): string {
  const symbol = currency === 'CNY' ? '¥' : '$'
  const fixed = amount < 0.01 ? amount.toFixed(4) : amount.toFixed(2)
  return `${symbol}${fixed.replace(/\.?0+$/, m => (m.startsWith('.') ? '' : m))}`
}

/**
 * Inspects selected video-draft nodes, resolves each shot's input lineage and
 * detects same-batch continuation chains (`A -> B`) so independent shots can run
 * concurrently while continuation shots wait for their upstream shot's tail frame.
 */
export function buildBatchTopologyPlan(
  doc: CanvasDocument,
  board: CreativeCanvas | null,
  selectedIds: readonly string[],
): BatchTopologyEntry[] {
  const byId = new Map(doc.nodes.map(n => [n.id, n]))
  const selectedSet = new Set(selectedIds)
  const rawEntries = new Map<string, BatchTopologyEntry>()

  for (const id of selectedIds) {
    const node = byId.get(id)
    if (!node || node.kind !== 'video-draft') continue

    const title = node.title?.trim() || '视频分镜'
    const prompt = node.prompt?.trim() || ''
    const incoming = findIncomingMediaEdges(doc, node.id)
    const serverInput = board?.inputs?.[node.id]

    if (
      incoming.some(item => item.role === 'reference') ||
      Boolean(serverInput?.references?.length)
    ) {
      rawEntries.set(id, {
        nodeId: id,
        title,
        prompt,
        inputMode: 'image',
        requiresMedia: true,
        blockedReason: '含参考图多输入连线，暂不支持一键批量带入，请断开参考图或在视频工作台手动上传',
      })
      continue
    }
    if (
      incoming.some(item => item.role === 'last_frame') ||
      Boolean(serverInput?.last_frame)
    ) {
      rawEntries.set(id, {
        nodeId: id,
        title,
        prompt,
        inputMode: 'image',
        requiresMedia: true,
        blockedReason: '含尾帧多输入连线，暂不支持一键批量带入，请断开尾帧或在视频工作台手动上传',
      })
      continue
    }
    if (serverInput && serverInput.available === false) {
      rawEntries.set(id, {
        nodeId: id,
        title,
        prompt,
        inputMode: 'image',
        requiresMedia: true,
        blockedReason: '上游关联素材已失效或失去访问权限',
      })
      continue
    }

    const parent = findParentMediaEdge(doc, node.id)
    const lineage = resolveDraftLineage(doc, node.id)

    // Case 1: unpinned continuation edge from another video-draft (`shotA -> shotB` without take_id)
    if (parent && parent.sourceNode.kind === 'video-draft' && !parent.edge.take_id) {
      const parentId = parent.sourceNode.id
      const parentTitle = parent.sourceNode.title?.trim() || '上一镜'
      const targetAlreadyBound = Boolean(board?.attempts.some(a => a.node_id === node.id))

      if (selectedSet.has(parentId) && !targetAlreadyBound) {
        // Upstream shot will be generated in this same batch -> chain via its tail frame automatically.
        rawEntries.set(id, {
          nodeId: id,
          title,
          prompt,
          inputMode: 'pending-upstream-tail',
          requiresMedia: true,
          upstreamDraftId: parentId,
          upstreamTitle: parentTitle,
        })
        continue
      }

      if (!targetAlreadyBound && board) {
        const parentTakes = resolveDraftTakes(parent.sourceNode, board.attempts)
        if (parentTakes.activeTake?.job?.status === 'completed' && !parentTakes.activeTake.unavailable) {
          rawEntries.set(id, {
            nodeId: id,
            title,
            prompt,
            inputMode: 'existing-video-tail',
            requiresMedia: true,
            autoPinTakeSourceId: parentId,
            autoPinTakeId: parentTakes.activeTake.requestId,
            videoId: parentTakes.activeTake.requestId,
            upstreamTitle: parentTitle,
          })
          continue
        }
      }
    }

    // Case 2: direct or inherited image
    if ((lineage.mode === 'direct-image' || lineage.mode === 'inherit-input') && lineage.image) {
      const locator = sanitizeImageLocator(lineage.image)
      const originId = lineage.originNode?.id
      if (!locator) {
        rawEntries.set(id, {
          nodeId: id,
          title,
          prompt,
          inputMode: 'image',
          requiresMedia: true,
          blockedReason: '关联原图定位无效',
        })
        continue
      }
      if (originId && board && board.assets[originId]?.available !== true) {
        rawEntries.set(id, {
          nodeId: id,
          title,
          prompt,
          inputMode: 'image',
          requiresMedia: true,
          blockedReason: '关联原图已过期或失去访问权限',
        })
        continue
      }
      rawEntries.set(id, {
        nodeId: id,
        title,
        prompt,
        inputMode: 'image',
        requiresMedia: true,
        imageLocator: locator,
      })
      continue
    }

    // Case 3: pinned take tail or imported video tail
    if ((lineage.mode === 'take-tail' || lineage.mode === 'imported-video-tail') && lineage.videoId) {
      if (!isCanvasUuid(lineage.videoId)) {
        rawEntries.set(id, {
          nodeId: id,
          title,
          prompt,
          inputMode: 'existing-video-tail',
          requiresMedia: true,
          blockedReason: '关联视频编号无效',
        })
        continue
      }
      if (lineage.mode === 'imported-video-tail' && lineage.originNode && board) {
        const asset = board.assets[lineage.originNode.id]
        if (asset?.available !== true || asset.job?.status !== 'completed') {
          rawEntries.set(id, {
            nodeId: id,
            title,
            prompt,
            inputMode: 'existing-video-tail',
            requiresMedia: true,
            blockedReason: '关联视频作品不可用或尚未完成',
          })
          continue
        }
      } else if (lineage.mode === 'take-tail' && board) {
        const att = board.attempts.find(a => a.request_id === lineage.videoId)
        if (!att || att.unavailable || att.job?.status !== 'completed') {
          rawEntries.set(id, {
            nodeId: id,
            title,
            prompt,
            inputMode: 'existing-video-tail',
            requiresMedia: true,
            blockedReason: '固定的上游成片版本不可用或尚未完成',
          })
          continue
        }
      }
      rawEntries.set(id, {
        nodeId: id,
        title,
        prompt,
        inputMode: 'existing-video-tail',
        requiresMedia: true,
        videoId: lineage.videoId,
      })
      continue
    }

    // Case 4: plain text-to-video shot
    if (!prompt) {
      rawEntries.set(id, {
        nodeId: id,
        title,
        prompt,
        inputMode: 'text',
        requiresMedia: false,
        blockedReason: '画面提示词为空，请先补充描述后再生成',
      })
      continue
    }

    rawEntries.set(id, {
      nodeId: id,
      title,
      prompt,
      inputMode: 'text',
      requiresMedia: false,
    })
  }

  // Topological sort preserving user order whenever independent.
  const ordered: BatchTopologyEntry[] = []
  const visited = new Set<string>()
  const visiting = new Set<string>()

  const visit = (id: string) => {
    if (visited.has(id) || visiting.has(id)) return
    const entry = rawEntries.get(id)
    if (!entry) return
    visiting.add(id)
    if (entry.upstreamDraftId && rawEntries.has(entry.upstreamDraftId)) {
      visit(entry.upstreamDraftId)
    }
    visiting.delete(id)
    visited.add(id)
    ordered.push(entry)
  }

  for (const id of selectedIds) {
    visit(id)
  }

  // Propagate upstream block reasons to downstream chained shots.
  const blockedMap = new Map<string, string>()
  return ordered.map(entry => {
    if (entry.blockedReason) {
      blockedMap.set(entry.nodeId, entry.blockedReason)
      return entry
    }
    if (entry.upstreamDraftId && blockedMap.has(entry.upstreamDraftId)) {
      const reason = `上游「${entry.upstreamTitle || '上一镜'}」不可提交，当前续镜将无法自动接力`
      blockedMap.set(entry.nodeId, reason)
      return { ...entry, blockedReason: reason }
    }
    if (!entry.prompt) {
      const reason = '画面提示词为空，请先补充描述后再生成'
      blockedMap.set(entry.nodeId, reason)
      return { ...entry, blockedReason: reason }
    }
    return entry
  })
}

export function computeBatchQuoteSummary(
  entries: readonly BatchTopologyEntry[],
  config: BatchQuoteConfig | null,
): BatchQuoteSummary {
  if (!config?.model) {
    return {
      valid: false,
      currency: 'CNY',
      unitAmount: null,
      totalAmount: null,
      eligibleCount: 0,
      error: '请先选择可用的视频模型。',
      modelBlockedReasons: {},
    }
  }

  const { model, size, seconds } = config
  const isAuto = videoDurationMode(model) === 'automatic'
  const quoteSeconds = isAuto ? model.default_seconds : seconds
  const unitAmount = videoQuoteAmount(model, size, quoteSeconds, false)
  const modelBlockedReasons: Record<string, string> = {}

  const allowsImage = modelSupportsImageInput(model)
  const needsImage = modelRequiresImageInput(model)
  const h3TextComboBlocked =
    model.id === 'minimax/h3' &&
    !isAuto &&
    seconds === 4 &&
    size.trim().toLowerCase() === '1344x768'

  let eligibleCount = 0
  for (const entry of entries) {
    if (entry.blockedReason) continue
    if (entry.requiresMedia && !allowsImage) {
      modelBlockedReasons[entry.nodeId] = `当前模型「${model.label || model.id}」仅支持纯文生视频，不支持带图/续镜尾帧`
      continue
    }
    if (!entry.requiresMedia && needsImage) {
      modelBlockedReasons[entry.nodeId] = `当前模型「${model.label || model.id}」必须提供首帧图或参考素材，不支持纯文生分镜`
      continue
    }
    if (!entry.requiresMedia && h3TextComboBlocked) {
      modelBlockedReasons[entry.nodeId] = '标准 H3 不支持「4 秒 + 1344×768 + 纯文生」组合，请调整时长、尺寸或更换模型'
      continue
    }
    eligibleCount += 1
  }

  if (unitAmount === null) {
    return {
      valid: false,
      currency: model.currency,
      unitAmount: null,
      totalAmount: null,
      eligibleCount,
      error: '当前所选模型、尺寸或时长暂无有效实时报价，请切换参数或刷新目录。',
      modelBlockedReasons,
    }
  }

  const totalAmount = Number((unitAmount * eligibleCount).toFixed(6))
  const hasIncompatible = Object.keys(modelBlockedReasons).length > 0

  return {
    valid: eligibleCount > 0 && !hasIncompatible,
    currency: model.currency,
    unitAmount,
    totalAmount,
    eligibleCount,
    error:
      eligibleCount === 0
        ? hasIncompatible
          ? '所选分镜与当前视频模型的输入模式不兼容，请更换支持图文/首帧的模型。'
          : '暂无可提交的合法分镜。'
        : hasIncompatible
          ? `有 ${Object.keys(modelBlockedReasons).length} 个分镜与当前模型输入模式不兼容，请更换模型或取消勾选对应分镜。`
          : '',
    modelBlockedReasons,
  }
}

async function defaultReadOriginalImage(
  userId: number,
  locator: CanvasImageLocator,
  signal: AbortSignal,
): Promise<string> {
  const blob = await studioAPI(locator.route, signal).image(
    { job: { id: locator.batchId }, item: { custom_id: locator.itemId } },
    locator.index,
    { maxBytes: VIDEO_IMAGE_MAX_BYTES, userId },
  )
  signal.throwIfAborted()
  if (!acceptsVideoImage(blob)) {
    throw new TypeError('原图须为 PNG、JPEG 或 WebP，且不超过 8 MiB。')
  }
  const dataUrl = await blobToDataURL(blob, signal)
  signal.throwIfAborted()
  validateVideoImage(dataUrl)
  return dataUrl
}

async function defaultExtractTailFrame(videoId: string, signal: AbortSignal): Promise<string> {
  const blob = await videoStudio.content(videoId, signal)
  signal.throwIfAborted()
  const objectUrl = URL.createObjectURL(blob)
  const extractAbort = new AbortController()
  const timer = setTimeout(() => {
    extractAbort.abort(new RangeError('提取上一镜成片尾帧超时，未提交视频。'))
  }, TAIL_FRAME_DECODE_TIMEOUT_MS)
  const onAbort = () => {
    clearTimeout(timer)
    extractAbort.abort(signal.reason ?? new DOMException('已取消尾帧提取。', 'AbortError'))
  }
  if (signal.aborted) onAbort()
  else signal.addEventListener('abort', onAbort, { once: true })

  try {
    const extracted = await extractBoundedVideoFrame({
      url: objectUrl,
      position: 'last',
      filename: `tail-frame-${videoId}.png`,
      maxPixels: TAIL_FRAME_MAX_PIXELS,
      signal: extractAbort.signal,
    })
    signal.throwIfAborted()
    if (
      extracted.width <= 0 ||
      extracted.height <= 0 ||
      extracted.width * extracted.height > TAIL_FRAME_MAX_PIXELS
    ) {
      throw new RangeError('上一镜成片画面像素超出安全上限，无法提取尾帧。')
    }
    if (extracted.file.type !== 'image/png' || extracted.file.size <= 0 || !acceptsVideoImage(extracted.file)) {
      throw new RangeError('提取的真实尾帧 PNG 无效或超过 8 MiB 上限，未提交视频。')
    }
    const dataUrl = await blobToDataURL(extracted.file, signal)
    signal.throwIfAborted()
    validateVideoImage(dataUrl)
    return dataUrl
  } finally {
    clearTimeout(timer)
    signal.removeEventListener('abort', onAbort)
    URL.revokeObjectURL(objectUrl)
  }
}

export function useCanvasBatchRender(deps: UseCanvasBatchRenderDeps) {
  const maxConcurrency = Math.max(1, deps.maxConcurrency ?? DEFAULT_MAX_CONCURRENCY)
  const pollIntervalMs = Math.max(200, deps.pollIntervalMs ?? DEFAULT_POLL_INTERVAL_MS)
  const maxPollMs = Math.max(1_000, deps.maxPollMs ?? DEFAULT_MAX_POLL_MS)

  const fetchModelsFn = deps.fetchModels ?? ((sig?: AbortSignal) => videoStudio.models(sig))
  const readImageFn = deps.readOriginalImage ?? defaultReadOriginalImage
  const extractTailFn = deps.extractTailFrame ?? defaultExtractTailFrame
  const bindAttemptFn = deps.bindAttempt ?? ((c, n, r, rev, sig) => creativeCanvasApi.bindAttempt(c, n, r, rev, sig))
  const submitVideoFn = deps.submitVideo ?? ((b, sig) => videoStudio.create(b, sig))
  const pollVideoJobFn = deps.pollVideoJob ?? ((id, sig) => videoStudio.get(id, sig))

  const items = ref<BatchRenderItemState[]>([])
  const running = ref(false)
  const paused = ref(false)
  const modelLabel = ref('')
  const runError = ref('')
  const expanded = ref(false)
  const activeConfig = shallowRef<{
    boardId: string
    userId: number
    model: VideoModel
    size: string
    seconds: number
    audio?: boolean
    confirmedUnitAmount: number
    confirmedCurrency: 'CNY' | 'USD'
    quoteCheckedAt: number
  } | null>(null)

  const planByNodeId = new Map<string, BatchTopologyEntry>()
  const completedVideoByNodeId = new Map<string, string>()
  const resolvedCharacterCache = new Map<string, CharacterResolveResponse>()

  let runController: AbortController | null = null
  let activeRunToken = 0
  let inFlightCount = 0
  let disposed = false
  let saveChain: Promise<void> = Promise.resolve()

  const summary = computed(() => {
    const list = items.value
    let completed = 0
    let inProgress = 0
    let waiting = 0
    let failed = 0
    let uncertain = 0
    let skipped = 0
    for (const item of list) {
      switch (item.status) {
        case 'completed':
          completed += 1
          break
        case 'preparing':
        case 'binding':
        case 'submitting':
        case 'running':
          inProgress += 1
          break
        case 'queued':
        case 'waiting_upstream':
          waiting += 1
          break
        case 'failed':
          failed += 1
          break
        case 'uncertain':
          uncertain += 1
          break
        case 'skipped':
          skipped += 1
          break
      }
    }
    return {
      total: list.length,
      completed,
      inProgress,
      waiting,
      failed,
      uncertain,
      skipped,
      done: list.length > 0 && inProgress === 0 && waiting === 0,
    }
  })

  const active = computed(() => items.value.length > 0)

  function runSerializedSave<T>(fn: () => Promise<T>): Promise<T> {
    const next = saveChain.then(fn, fn)
    saveChain = next.then(
      () => undefined,
      () => undefined,
    )
    return next
  }

  function isSessionValid(token: number): boolean {
    if (disposed || token !== activeRunToken) return false
    const cfg = activeConfig.value
    if (!cfg) return false
    if (deps.getUserId() !== cfg.userId) return false
    if (deps.getBoard()?.id !== cfg.boardId) return false
    return true
  }

  function findItem(nodeId: string): BatchRenderItemState | undefined {
    return items.value.find(i => i.nodeId === nodeId)
  }

  function propagateUpstreamFailure(failedNodeId: string, reason: string): void {
    for (const item of items.value) {
      if (item.upstreamDraftId === failedNodeId && (item.status === 'waiting_upstream' || item.status === 'queued')) {
        item.status = 'skipped'
        item.error = reason
        item.retryable = true
        propagateUpstreamFailure(item.nodeId, `上游「${item.title}」未完成，已跳过`)
      }
    }
  }

  async function ensureFreshModelQuote(token: number, signal: AbortSignal): Promise<VideoModel> {
    const cfg = activeConfig.value
    if (!cfg) throw new Error('批量生成上下文已失效。')
    if (Date.now() - cfg.quoteCheckedAt < QUOTE_REFRESH_TTL_MS && videoQuoteId(cfg.model, false)) {
      return cfg.model
    }
    const catalog = await fetchModelsFn(signal)
    if (!isSessionValid(token)) throw new DOMException('已切换画布或账号', 'AbortError')
    const latest = catalog.items.find(m => m.id === cfg.model.id)
    if (!latest || !catalog.enabled) {
      throw new Error('所选视频模型当前已下线或不可用，未提交。')
    }
    const quoteSec = videoDurationMode(latest) === 'automatic' ? latest.default_seconds : cfg.seconds
    const latestAmount = videoQuoteAmount(latest, cfg.size, quoteSec, false)
    if (latestAmount === null || latest.currency !== cfg.confirmedCurrency) {
      throw new Error('视频模型实时报价已变化，未提交。请重新核对报价。')
    }
    if (latestAmount > cfg.confirmedUnitAmount + 1e-6) {
      throw new Error(
        `单镜报价已由 ${formatBatchCurrency(cfg.confirmedUnitAmount, cfg.confirmedCurrency)} 上涨至 ${formatBatchCurrency(latestAmount, latest.currency)}，已自动停止，未扣费。`,
      )
    }
    cfg.model = latest
    cfg.quoteCheckedAt = Date.now()
    return latest
  }

  async function waitWithAbort(ms: number, signal: AbortSignal): Promise<void> {
    if (signal.aborted) throw signal.reason ?? new DOMException('Aborted', 'AbortError')
    await new Promise<void>((resolve, reject) => {
      const onAbort = () => {
        clearTimeout(timer)
        reject(signal.reason ?? new DOMException('Aborted', 'AbortError'))
      }
      const timer = setTimeout(() => {
        signal.removeEventListener('abort', onAbort)
        resolve()
      }, ms)
      signal.addEventListener('abort', onAbort, { once: true })
    })
  }

  async function pollUntilTerminal(
    jobId: string,
    token: number,
    signal: AbortSignal,
  ): Promise<VideoJob> {
    const effectiveMaxPollMs =
      deps.maxPollMs !== undefined
        ? maxPollMs
        : activeConfig.value?.model.provider === 'cc'
          ? DEFAULT_CC_MAX_POLL_MS
          : maxPollMs
    const deadline = Date.now() + effectiveMaxPollMs
    let lastJob: VideoJob | null = null
    while (Date.now() < deadline) {
      await waitWithAbort(pollIntervalMs, signal)
      if (!isSessionValid(token)) throw new DOMException('已切换画布或账号', 'AbortError')
      try {
        const job = await pollVideoJobFn(jobId, signal)
        lastJob = job
        if (
          job.status === 'completed' ||
          job.status === 'failed' ||
          job.status === 'uncertain' ||
          job.status === 'expired'
        ) {
          return job
        }
      } catch (err) {
        if (isAbortLike(err)) throw err
        // Transient network error while polling an already-submitted job: keep polling until deadline.
      }
    }
    if (lastJob) return lastJob
    return {
      id: jobId,
      model: activeConfig.value?.model.id || '',
      status: 'uncertain',
      seconds: activeConfig.value?.seconds || 0,
      size: activeConfig.value?.size || '',
      created_at: new Date().toISOString(),
      detail: '轮询等待超时，请刷新画布核对最终状态（不会重复扣费）。',
    }
  }

  async function executeItem(item: BatchRenderItemState, token: number, signal: AbortSignal): Promise<void> {
    const cfg = activeConfig.value
    const plan = planByNodeId.get(item.nodeId)
    if (!cfg || !plan) return

    let submittedToBackend = false

    try {
      item.status = 'preparing'
      item.error = undefined
      item.retryable = false

      const model = await ensureFreshModelQuote(token, signal)
      if (!isSessionValid(token)) return

      // Resolve primary media (direct image, existing video tail, or newly generated upstream tail)
      let primaryImageDataUrl: string | undefined

      if (plan.inputMode === 'image' && plan.imageLocator) {
        primaryImageDataUrl = await readImageFn(cfg.userId, plan.imageLocator, signal)
      } else if (plan.inputMode === 'existing-video-tail') {
        const videoId = plan.videoId || plan.autoPinTakeId
        if (!videoId) throw new Error('续镜关联的视频来源缺失。')
        if (plan.autoPinTakeSourceId && plan.autoPinTakeId) {
          await runSerializedSave(async () => {
            if (!isSessionValid(token)) throw new DOMException('Aborted', 'AbortError')
            deps.pinEdgeTakeId(plan.autoPinTakeSourceId!, item.nodeId, plan.autoPinTakeId!)
            const ok = await deps.saveBoard()
            if (!ok || deps.hasConflict()) {
              throw new Error('保存续镜血缘时画布发生冲突，请刷新画布后重试。')
            }
          })
        }
        primaryImageDataUrl = await extractTailFn(videoId, signal)
      } else if (plan.inputMode === 'pending-upstream-tail') {
        const upId = plan.upstreamDraftId
        const upVideoId = upId ? completedVideoByNodeId.get(upId) : undefined
        if (!upId || !upVideoId) {
          throw new Error(`上游「${plan.upstreamTitle || '上一镜'}」尚未产出可用成片，无法提取尾帧。`)
        }
        // Pin edge take_id & save board serially before binding this continuation draft
        await runSerializedSave(async () => {
          if (!isSessionValid(token)) throw new DOMException('Aborted', 'AbortError')
          await deps.refreshBoardSilently()
          if (!isSessionValid(token)) throw new DOMException('Aborted', 'AbortError')
          const pinned = deps.pinEdgeTakeId(upId, item.nodeId, upVideoId)
          if (!pinned) {
            throw new Error(`未能将续镜血缘固定到上游成片，已中止提交。`)
          }
          const ok = await deps.saveBoard()
          if (!ok || deps.hasConflict()) {
            throw new Error('保存续镜尾帧血缘失败，请刷新画布后重试。')
          }
        })
        primaryImageDataUrl = await extractTailFn(upVideoId, signal)
      }

      if (!isSessionValid(token)) return

      // Validate media compatibility & build submission body
      const liveNode = deps.getDoc().nodes.find(n => n.id === item.nodeId && n.kind === 'video-draft')
      let promptText = liveNode?.prompt?.trim() || plan.prompt
      if (!promptText) {
        throw new Error('画面提示词为空，未提交。')
      }

      // Resolve shot-bound IP character cards (without disrupting continuation tail-frame chains)
      let characterRefUris: string[] = []
      const nodeCharacters = liveNode?.characters?.filter(c => Boolean(c.character_id)) ?? []
      if (nodeCharacters.length > 0) {
        const charIds = nodeCharacters.map(c => c.character_id)
        const cacheKey = `${model.id}::${charIds.join(',')}`
        let resolvedPlan = resolvedCharacterCache.get(cacheKey) ?? null
        if (!resolvedPlan) {
          try {
            resolvedPlan = await digitalAssetAPI.resolveCharacters({
              characters: charIds,
              target: 'video',
              model: model.id,
            })
            resolvedCharacterCache.set(cacheKey, resolvedPlan)
          } catch {
            resolvedPlan = null
          }
        }
        if (resolvedPlan?.merged) {
          const prefix = resolvedPlan.merged.prompt_prefix?.trim()
          if (prefix && !promptText.includes(prefix)) {
            promptText = `${prefix}\n${promptText}`
          }
          const supportsImageRefs =
            model.max_references > 0 &&
            (!model.reference_kinds?.length || model.reference_kinds.includes('image'))
          const canAttachWithPrimary = !primaryImageDataUrl || Boolean(model.supports_combined_frames_and_references)
          if (supportsImageRefs && canAttachWithPrimary && resolvedPlan.merged.references?.length) {
            const cap = Math.min(model.max_references, nodeCharacters.length === 1 ? 3 : 4)
            characterRefUris = resolvedPlan.merged.references
              .filter(r => r.media_kind !== 'video')
              .map(r => r.uri)
              .filter(Boolean)
              .slice(0, cap)
          }
        }
      }

      const mediaFields: Partial<VideoSubmission> = primaryImageDataUrl
        ? model.supports_frames
          ? {
              first_frame: primaryImageDataUrl,
              ...(characterRefUris.length && model.supports_combined_frames_and_references
                ? { references: characterRefUris }
                : {}),
            }
          : model.max_references > 0
            ? { references: [primaryImageDataUrl, ...characterRefUris].slice(0, model.max_references) }
            : (() => {
                throw new Error(`当前模型「${model.label || model.id}」不支持首帧图/参考图输入，未提交。`)
              })()
        : characterRefUris.length
          ? { references: characterRefUris }
          : {}

      const requestId = createCanvasUuid()
      const isAuto = videoDurationMode(model) === 'automatic'
      const quoteId = videoQuoteId(model, false)
      const submission: VideoSubmission = {
        request_id: requestId,
        model: model.id,
        quote_id: quoteId,
        prompt: promptText,
        ...(isAuto ? {} : { seconds: cfg.seconds }),
        ...(cfg.size ? { size: cfg.size } : {}),
        ...(model.supports_audio === true && cfg.audio !== undefined ? { audio: cfg.audio } : {}),
        ...mediaFields,
      }

      const maxMiB = videoFrameRequestMiB(model) ?? 24
      const wireSize = new Blob([JSON.stringify(submission)]).size
      if (wireSize > maxMiB * 1024 * 1024) {
        throw new RangeError(`编码后的请求超过 ${maxMiB} MiB 上限，未提交。`)
      }

      // Bind attempt strictly BEFORE calling videoStudio.create (serialized with any board save)
      item.status = 'binding'
      await runSerializedSave(async () => {
        if (!isSessionValid(token)) throw new DOMException('Aborted', 'AbortError')
        while (deps.hasPendingSave()) {
          const ok = await deps.saveBoard()
          if (!ok || deps.hasConflict()) {
            throw new Error('画布保存未完成或存在版本冲突，已中止提交。')
          }
        }
        const latestBoard = deps.getBoard()
        if (!latestBoard || latestBoard.id !== cfg.boardId) {
          throw new DOMException('已切换画布', 'AbortError')
        }
        await bindAttemptFn(cfg.boardId, item.nodeId, requestId, latestBoard.revision, signal)
      })
      if (!isSessionValid(token)) return
      item.requestId = requestId

      // Submit paid video generation (non-replayable)
      item.status = 'submitting'
      submittedToBackend = true
      const createdJob = await submitVideoFn(submission, signal)
      item.jobId = createdJob.id
      if (!isSessionValid(token)) return

      void deps.refreshBoardSilently()

      let finalJob = createdJob
      if (
        finalJob.status !== 'completed' &&
        finalJob.status !== 'failed' &&
        finalJob.status !== 'uncertain' &&
        finalJob.status !== 'expired'
      ) {
        item.status = 'running'
        finalJob = await pollUntilTerminal(createdJob.id, token, signal)
      }

      if (!isSessionValid(token)) return

      if (finalJob.status === 'completed') {
        item.status = 'completed'
        item.retryable = false
        completedVideoByNodeId.set(item.nodeId, finalJob.id || requestId)
        await deps.refreshBoardSilently()
        // Unlock waiting downstream continuation shots
        for (const child of items.value) {
          if (child.upstreamDraftId === item.nodeId && child.status === 'waiting_upstream') {
            child.status = 'queued'
          }
        }
      } else if (finalJob.status === 'uncertain') {
        item.status = 'uncertain'
        item.retryable = false
        item.error = finalJob.detail || '提交结果暂不明确，请刷新画布核对（不会自动重试）'
        propagateUpstreamFailure(item.nodeId, `上游「${item.title}」结果待核对，已暂停下游续镜`)
        await deps.refreshBoardSilently()
      } else {
        item.status = 'failed'
        item.retryable = true
        item.error = finalJob.detail || '视频生成失败，可点击单镜重试'
        propagateUpstreamFailure(item.nodeId, `上游「${item.title}」生成失败，已跳过下游续镜`)
        await deps.refreshBoardSilently()
      }
    } catch (err) {
      if (isAbortLike(err) || !isSessionValid(token)) {
        if (submittedToBackend && item.status === 'submitting') {
          item.status = 'uncertain'
          item.retryable = false
          item.error = '已发出生成请求，请刷新画布确认最终状态'
        } else if (item.status === 'preparing' || item.status === 'binding') {
          item.status = 'skipped'
          item.retryable = true
          item.error = '已停止'
        }
        return
      }
      const status = getApiErrorStatus(err)
      // Once videoStudio.create has been dispatched, any network/5xx/timeout error is uncertain (never replay!)
      if (submittedToBackend && (!status || status >= 500 || status === 408)) {
        item.status = 'uncertain'
        item.retryable = false
        item.error = getApiErrorMessage(err, '请求已发出但响应中断，请刷新画布核对最终状态（防重复扣费）')
        propagateUpstreamFailure(item.nodeId, `上游「${item.title}」状态待核对，已暂停下游续镜`)
      } else {
        item.status = 'failed'
        item.retryable = true
        item.error = getApiErrorMessage(err, '本镜提交失败，可点击重试')
        propagateUpstreamFailure(item.nodeId, `上游「${item.title}」提交失败，已跳过下游续镜`)
      }
    }
  }

  function pump(token: number): void {
    if (!isSessionValid(token) || paused.value) return
    const controller = runController
    if (!controller || controller.signal.aborted) return

    while (inFlightCount < maxConcurrency) {
      const next = items.value.find(i => i.status === 'queued')
      if (!next) break
      inFlightCount += 1
      void executeItem(next, token, controller.signal).finally(() => {
        inFlightCount = Math.max(0, inFlightCount - 1)
        if (isSessionValid(token)) {
          pump(token)
          const s = summary.value
          if (inFlightCount === 0 && s.waiting === 0) {
            running.value = false
            if (s.failed === 0 && s.uncertain === 0 && s.skipped === 0 && s.completed > 0) {
              deps.onNotice?.(`批量生成完成：共 ${s.completed} 镜已全部成片。`)
            }
          }
        }
      })
    }

    const s = summary.value
    if (inFlightCount === 0 && s.waiting === 0) {
      running.value = false
    }
  }

  async function start(input: BatchRenderStartInput): Promise<BatchRenderStartResult> {
    if (running.value) {
      return { ok: false, message: '已有批量生成队列正在运行，请等待完成或先停止当前队列。' }
    }
    const userId = deps.getUserId()
    const board = deps.getBoard()
    if (!userId || !board) {
      return { ok: false, message: '请先登录并打开画布后再批量生成。' }
    }
    if (deps.hasConflict()) {
      return { ok: false, message: '当前画布存在版本冲突，请先重新加载画布后再批量生成。' }
    }

    runError.value = ''
    const controller = new AbortController()

    // 1. Fresh quote & model re-verification BEFORE touching any paid submission
    let catalog: { enabled: boolean; items: VideoModel[] }
    try {
      catalog = await fetchModelsFn(controller.signal)
    } catch (err) {
      return { ok: false, message: getApiErrorMessage(err, '核对视频模型最新报价失败，未发起生成。') }
    }
    if (!catalog.enabled) {
      return { ok: false, message: '当前站点未开启视频工作台生成服务。' }
    }
    const model = catalog.items.find(m => m.id === input.modelId)
    if (!model) {
      return { ok: false, message: '所选视频模型当前不可用，请刷新后重新选择。', quoteChanged: true }
    }

    // 2. Ensure board changes are saved cleanly before capturing topology & revision
    while (deps.hasPendingSave()) {
      const ok = await deps.saveBoard()
      if (!ok || deps.hasConflict()) {
        return { ok: false, message: '保存画布失败或发生冲突，未发起生成。' }
      }
    }
    const savedBoard = deps.getBoard()
    if (!savedBoard || savedBoard.id !== board.id || deps.getUserId() !== userId) {
      return { ok: false, message: '画布或登录状态已变更，已取消本次批量生成。' }
    }

    const plan = buildBatchTopologyPlan(deps.getDoc(), savedBoard, input.shotIds)
    const quote = computeBatchQuoteSummary(plan, {
      model,
      size: input.size,
      seconds: input.seconds,
      audio: input.audio,
    })
    if (!quote.valid || quote.unitAmount === null) {
      return { ok: false, message: quote.error || '当前参数或分镜组合不可用，未发起生成。' }
    }
    if (
      quote.currency !== input.expectedCurrency ||
      Math.abs(quote.unitAmount - input.expectedUnitAmount) > 1e-6
    ) {
      return {
        ok: false,
        quoteChanged: true,
        message: `实时单价已更新为 ${formatBatchCurrency(quote.unitAmount, quote.currency)}，请重新核对总价后再确认生成。`,
      }
    }

    const runnable = plan.filter(e => !e.blockedReason && !quote.modelBlockedReasons[e.nodeId])
    if (!runnable.length) {
      return { ok: false, message: '暂无可提交的合法分镜。' }
    }

    runController?.abort()
    runController = controller
    const token = ++activeRunToken
    inFlightCount = 0
    paused.value = false
    running.value = true
    expanded.value = false
    modelLabel.value = model.label || model.id

    planByNodeId.clear()
    completedVideoByNodeId.clear()
    for (const entry of runnable) {
      planByNodeId.set(entry.nodeId, entry)
    }

    activeConfig.value = {
      boardId: savedBoard.id,
      userId,
      model,
      size: input.size,
      seconds: input.seconds,
      audio: input.audio,
      confirmedUnitAmount: quote.unitAmount,
      confirmedCurrency: quote.currency,
      quoteCheckedAt: Date.now(),
    }

    items.value = runnable.map(entry => ({
      nodeId: entry.nodeId,
      title: entry.title,
      inputMode: entry.inputMode,
      upstreamDraftId: entry.upstreamDraftId,
      upstreamTitle: entry.upstreamTitle,
      status: entry.upstreamDraftId ? 'waiting_upstream' : 'queued',
      retryable: false,
    }))

    pump(token)
    return { ok: true, startedCount: runnable.length }
  }

  function pause(): void {
    if (!running.value) return
    paused.value = true
  }

  function resume(): void {
    if (!paused.value || !activeConfig.value) return
    paused.value = false
    running.value = true
    pump(activeRunToken)
  }

  /** Stops pending / waiting shots without affecting jobs already submitted to backend. */
  function stopPending(): void {
    paused.value = false
    for (const item of items.value) {
      if (item.status === 'queued' || item.status === 'waiting_upstream') {
        item.status = 'skipped'
        item.error = '已手动停止未提交镜头'
        item.retryable = true
      }
    }
    if (inFlightCount === 0) {
      running.value = false
    }
  }

  function retryItem(nodeId: string): boolean {
    const cfg = activeConfig.value
    const item = findItem(nodeId)
    if (!cfg || !item || !item.retryable || item.status === 'uncertain') return false
    if (item.upstreamDraftId && !completedVideoByNodeId.has(item.upstreamDraftId)) {
      const up = findItem(item.upstreamDraftId)
      if (up && up.status !== 'completed') {
        runError.value = `请先重试上游分镜「${up.title}」成片后再继续此续镜。`
        return false
      }
    }
    if (!runController || runController.signal.aborted) {
      runController = new AbortController()
    }
    item.status = 'queued'
    item.error = undefined
    item.retryable = false
    // Re-arm direct downstream skipped shots back to waiting_upstream
    for (const child of items.value) {
      if (child.upstreamDraftId === nodeId && child.status === 'skipped') {
        child.status = 'waiting_upstream'
        child.error = undefined
        child.retryable = false
      }
    }
    paused.value = false
    running.value = true
    runError.value = ''
    pump(activeRunToken)
    return true
  }

  function dismiss(): void {
    if (running.value) {
      stopPending()
      return
    }
    runController?.abort()
    runController = null
    activeRunToken += 1
    inFlightCount = 0
    items.value = []
    activeConfig.value = null
    runError.value = ''
    expanded.value = false
    planByNodeId.clear()
    completedVideoByNodeId.clear()
  }

  function resetForBoardOrOwnerChange(): void {
    runController?.abort()
    runController = null
    activeRunToken += 1
    inFlightCount = 0
    running.value = false
    paused.value = false
    items.value = []
    activeConfig.value = null
    runError.value = ''
    expanded.value = false
    planByNodeId.clear()
    completedVideoByNodeId.clear()
  }

  if (getCurrentScope()) {
    onScopeDispose(() => {
      disposed = true
      resetForBoardOrOwnerChange()
    })
  }

  return {
    items,
    active,
    running,
    paused,
    expanded,
    modelLabel,
    runError,
    summary,
    start,
    pause,
    resume,
    stopPending,
    retryItem,
    dismiss,
    resetForBoardOrOwnerChange,
  }
}
