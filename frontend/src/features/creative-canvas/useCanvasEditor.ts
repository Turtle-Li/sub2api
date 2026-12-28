import { computed, getCurrentScope, onScopeDispose, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useManualRefHistory } from '@vueuse/core'
import {
  cleanCanvasTitle,
  creativeCanvasApi,
  getApiErrorMessage,
  getApiErrorStatus,
  isCanvasConflictError,
  type CanvasDirectorPatchAppliedSummary,
  type CanvasDirectorPatchRequest,
  type CanvasStoryboardApplyRequest,
  type CanvasStoryboardCreatedSummary,
} from './api'
import {
  cloneCanvasDocument,
  emptyCanvasDocument,
  isCanvasUuid,
  MAX_BOARD_TITLE_LENGTH,
  MAX_CANVAS_EDGES,
  MAX_CANVAS_NODES,
  sanitizeDocument,
} from './document'
import { clearCanvasDraftHandoff } from './handoff'
import type { CanvasDocument, CanvasSummary, CreativeCanvas } from './types'
import { isCanvasDirty, useCanvasDocOps } from './useCanvasDocOps'
import { useCanvasHandoff } from './useCanvasHandoff'
import { isAbortError, useCanvasSession } from './useCanvasSession'

export const CANVAS_AUTOSAVE_DEBOUNCE_MS = 1500
export const CANVAS_AUTOSAVE_MAX_WAIT_MS = 10_000
export type CanvasSaveErrorKind = 'offline' | 'conflict' | 'error' | null

function isLikelyOfflineSaveError(error: unknown): boolean {
  const status = getApiErrorStatus(error)
  if (status >= 400 && status < 500) return false
  if (typeof navigator !== 'undefined' && navigator.onLine === false) return true
  if (!error || typeof error !== 'object') return false
  const err = error as { status?: unknown; code?: unknown; message?: unknown; response?: { status?: unknown } }
  if (status === 0 || status === 502 || status === 503 || status === 504) {
    const code = typeof err.code === 'string' ? err.code : ''
    const msg = typeof err.message === 'string' ? err.message : ''
    if (status > 0) return true
    if (
      code === 'ERR_NETWORK' ||
      code === 'ECONNABORTED' ||
      code === 'ETIMEDOUT' ||
      /network|offline|fetch|timeout|reset|离线|断网/i.test(msg)
    ) {
      return true
    }
  }
  return false
}

function isAmbiguousSaveError(error: unknown): boolean {
  const status = getApiErrorStatus(error)
  return !Number.isFinite(status) || status === 0 || status === 408 || status >= 500
}

function toSummary(canvas: CreativeCanvas): CanvasSummary {
  const nodes = canvas.document?.nodes ?? []
  const edges = canvas.document?.edges ?? []
  const previewSlice = nodes.slice(0, 24)
  const indexById = new Map<string, number>()
  const previewNodes = previewSlice.map((node, idx) => {
    indexById.set(node.id, idx)
    return {
      kind: node.kind,
      x: node.x,
      y: node.y,
    }
  })
  const previewEdges: { source: number; target: number }[] = []
  for (const edge of edges) {
    if (previewEdges.length >= 48) break
    const srcIdx = indexById.get(edge.source)
    const dstIdx = indexById.get(edge.target)
    if (srcIdx !== undefined && dstIdx !== undefined) {
      previewEdges.push({ source: srcIdx, target: dstIdx })
    }
  }
  return {
    id: canvas.id,
    title: canvas.title,
    revision: canvas.revision,
    updated_at: canvas.updated_at,
    node_count: nodes.length,
    edge_count: edges.length,
    preview_nodes: previewNodes,
    ...(previewEdges.length ? { preview_edges: previewEdges } : {}),
  }
}

function contentPayloadJson(docValue: CanvasDocument): string {
  const sanitized = sanitizeDocument(docValue)
  return JSON.stringify({ nodes: sanitized.nodes, edges: sanitized.edges })
}

export function useCanvasEditor() {
  const router = useRouter()
  const boards = ref<CanvasSummary[]>([])
  const board = ref<CreativeCanvas | null>(null)
  const doc = ref<CanvasDocument>(emptyCanvasDocument())
  const title = ref('')
  const busy = ref(false)
  const saving = ref(false)
  const conflict = ref(false)
  const saveUnconfirmed = ref(false)
  const saveErrorKind = ref<CanvasSaveErrorKind>(null)
  const lastSavedAt = ref('')
  const hasSavedInSession = ref(false)
  const error = ref('')
  const boardSessionEpoch = ref(0)

  let debounceTimer: ReturnType<typeof setTimeout> | null = null
  let maxWaitTimer: ReturnType<typeof setTimeout> | null = null
  let followUpTimer: ReturnType<typeof setTimeout> | null = null
  let inFlightSave: Promise<boolean> | null = null
  let followUpAfterInFlight = false
  let syncingBaseline = false
  let boardLoadToken = 0
  let saveGeneration = 0

  const { commit, undo, redo, canUndo, canRedo, clear } = useManualRefHistory(doc, {
    clone: cloneCanvasDocument,
    capacity: 50,
  })

  const dirty = computed(() => isCanvasDirty(board.value, doc.value, title.value))
  const contentDirty = computed(() => {
    const current = board.value
    if (!current) return false
    if (title.value !== current.title) return true
    return contentPayloadJson(doc.value) !== JSON.stringify({
      nodes: current.document.nodes,
      edges: current.document.edges,
    })
  })
  const needsSync = computed(() => Boolean(board.value) && (dirty.value || saveUnconfirmed.value))
  const needsContentAutosave = computed(() =>
    Boolean(board.value) && (contentDirty.value || saveUnconfirmed.value),
  )
  const contentSignature = computed(() =>
    board.value ? `${title.value}\n${contentPayloadJson(doc.value)}` : '',
  )

  function clearAutosaveTimers(): void {
    if (debounceTimer !== null) {
      clearTimeout(debounceTimer)
      debounceTimer = null
    }
    if (maxWaitTimer !== null) {
      clearTimeout(maxWaitTimer)
      maxWaitTimer = null
    }
    if (followUpTimer !== null) {
      clearTimeout(followUpTimer)
      followUpTimer = null
    }
    followUpAfterInFlight = false
  }

  function resetHistoryBaseline(nextDoc: CanvasDocument): void {
    doc.value = nextDoc
    commit()
    clear()
  }

  function resetBoardState(): void {
    boardLoadToken += 1
    saveGeneration += 1
    clearAutosaveTimers()
    inFlightSave = null
    syncingBaseline = true
    board.value = null
    title.value = ''
    conflict.value = false
    saveUnconfirmed.value = false
    saveErrorKind.value = null
    lastSavedAt.value = ''
    hasSavedInSession.value = false
    resetHistoryBaseline(emptyCanvasDocument())
    boardSessionEpoch.value += 1
    syncingBaseline = false
  }

  function clearAllForOwnerLoss(): void {
    boards.value = []
    resetBoardState()
    busy.value = false
    saving.value = false
    error.value = ''
    clearCanvasDraftHandoff()
  }

  const session = useCanvasSession(clearAllForOwnerLoss)
  const ops = useCanvasDocOps(board, doc, commit)

  function upsertSummary(canvas: CreativeCanvas): void {
    const summary = toSummary(canvas)
    const index = boards.value.findIndex(item => item.id === summary.id)
    if (index >= 0) {
      const next = [...boards.value]
      next[index] = summary
      boards.value = next
      return
    }
    boards.value = [summary, ...boards.value]
  }

  function applyLoadedBoard(loaded: CreativeCanvas): void {
    boardLoadToken += 1
    saveGeneration += 1
    clearAutosaveTimers()
    inFlightSave = null
    syncingBaseline = true
    board.value = loaded
    title.value = loaded.title
    conflict.value = false
    saveUnconfirmed.value = false
    saveErrorKind.value = null
    lastSavedAt.value = loaded.updated_at || ''
    hasSavedInSession.value = false
    resetHistoryBaseline(cloneCanvasDocument(loaded.document))
    upsertSummary(loaded)
    boardSessionEpoch.value += 1
    syncingBaseline = false
  }

  async function open(id?: string): Promise<void> {
    boardLoadToken += 1
    clearAutosaveTimers()
    inFlightSave = null
    saving.value = false
    const run = session.startRun()
    if (!run) {
      clearAllForOwnerLoss()
      error.value = '请先登录创作画布。'
      return
    }
    busy.value = true
    error.value = ''
    try {
      if (!id) {
        const items = await creativeCanvasApi.list(run.signal)
        if (!session.isCurrent(run)) return
        boards.value = items
        resetBoardState()
        return
      }
      if (!isCanvasUuid(id)) {
        resetBoardState()
        error.value = '无效的画布编号。'
        return
      }
      const listPromise = boards.value.length
        ? Promise.resolve(boards.value)
        : creativeCanvasApi.list(run.signal).catch(() => boards.value)
      const [loaded, items] = await Promise.all([
        creativeCanvasApi.get(id, run.signal),
        listPromise,
      ])
      if (!session.isCurrent(run)) return
      boards.value = items
      applyLoadedBoard(loaded)
    } catch (err) {
      if (!session.isCurrent(run) || isAbortError(err)) return
      error.value = getApiErrorMessage(err, '加载画布失败，请稍后重试。')
    } finally {
      if (session.isCurrent(run)) busy.value = false
    }
  }

  async function create(boardTitle: string, initialDocument?: CanvasDocument): Promise<CreativeCanvas | null> {
    boardLoadToken += 1
    saveGeneration += 1
    clearAutosaveTimers()
    inFlightSave = null
    saving.value = false
    const run = session.startRun()
    if (!run) {
      clearAllForOwnerLoss()
      error.value = '请先登录创作画布。'
      return null
    }
    busy.value = true
    error.value = ''
    try {
      const created = await creativeCanvasApi.create(boardTitle, run.signal, initialDocument)
      if (!session.isCurrent(run)) return null
      applyLoadedBoard(created)
      return created
    } catch (err) {
      if (!session.isCurrent(run) || isAbortError(err)) return null
      error.value = getApiErrorMessage(err, '新建画布失败，请稍后重试。')
      return null
    } finally {
      if (session.isCurrent(run)) busy.value = false
    }
  }

  async function executeSingleSave(loadToken: number): Promise<boolean> {
    if (loadToken !== boardLoadToken) return false
    const current = board.value
    if (!current || conflict.value) return false
    if (!isCanvasDirty(current, doc.value, title.value) && !saveUnconfirmed.value) {
      saveErrorKind.value = null
      return true
    }
    const run = session.startRun()
    if (!run) {
      clearAllForOwnerLoss()
      error.value = '请先登录创作画布。'
      return false
    }
    const wasUnconfirmed = saveUnconfirmed.value
    saveGeneration += 1
    saving.value = true
    error.value = ''
    saveErrorKind.value = null
    const sentDoc = sanitizeDocument(doc.value)
    const sentDocJson = JSON.stringify(sentDoc)
    const sentTitle = title.value
    const normalizedSentTitle = cleanCanvasTitle(sentTitle) || '未命名画布'
    try {
      const saved = await creativeCanvasApi.save(
        current.id,
        { revision: current.revision, title: sentTitle, document: sentDoc },
        run.signal,
      )
      if (loadToken !== boardLoadToken || !session.isCurrent(run) || board.value?.id !== current.id) {
        return false
      }
      syncingBaseline = true
      board.value = saved
      conflict.value = false
      saveUnconfirmed.value = false
      saveErrorKind.value = null
      lastSavedAt.value = saved.updated_at || lastSavedAt.value
      hasSavedInSession.value = true
      if (title.value === sentTitle) title.value = saved.title
      if (
        JSON.stringify(sanitizeDocument(doc.value)) === sentDocJson &&
        JSON.stringify(saved.document) !== sentDocJson
      ) {
        doc.value = cloneCanvasDocument(saved.document)
      }
      upsertSummary(saved)
      syncingBaseline = false
      return true
    } catch (err) {
      if (loadToken !== boardLoadToken || !session.isCurrent(run) || isAbortError(err)) {
        return false
      }
      if (isCanvasConflictError(err)) {
        // When retrying after an earlier unconfirmed write, read-only GET verifies whether
        // the server's newer revision already matches our exact current content (never overwrites).
        if (wasUnconfirmed) {
          try {
            const remote = await creativeCanvasApi.get(current.id, run.signal)
            if (loadToken !== boardLoadToken || !session.isCurrent(run) || board.value?.id !== current.id) {
              return false
            }
            const remoteMatchesSent =
              remote.revision > current.revision &&
              remote.title === normalizedSentTitle &&
              JSON.stringify(sanitizeDocument(remote.document)) === sentDocJson
            const localUnchangedDuringFlight =
              title.value === sentTitle &&
              JSON.stringify(sanitizeDocument(doc.value)) === sentDocJson
            if (remoteMatchesSent && localUnchangedDuringFlight) {
              syncingBaseline = true
              board.value = remote
              conflict.value = false
              saveUnconfirmed.value = false
              saveErrorKind.value = null
              error.value = ''
              lastSavedAt.value = remote.updated_at || lastSavedAt.value
              hasSavedInSession.value = true
              title.value = remote.title
              if (JSON.stringify(remote.document) !== sentDocJson) {
                doc.value = cloneCanvasDocument(remote.document)
              }
              upsertSummary(remote)
              syncingBaseline = false
              return true
            }
          } catch (reconcileErr) {
            if (loadToken !== boardLoadToken || !session.isCurrent(run) || isAbortError(reconcileErr)) {
              return false
            }
            // Fall through to explicit conflict state: original revision is already known stale.
          }
        }
        conflict.value = true
        saveUnconfirmed.value = false
        saveErrorKind.value = 'conflict'
        clearAutosaveTimers()
        error.value = '此画布在另一处更新 · 本次修改已保留'
        return false
      }
      if (isAmbiguousSaveError(err)) {
        saveUnconfirmed.value = true
      }
      if (isLikelyOfflineSaveError(err)) {
        saveErrorKind.value = 'offline'
        clearAutosaveTimers()
        error.value = saveUnconfirmed.value
          ? '连接中断或离线 · 服务端是否已保存先前改动尚未确认，网络恢复后请重试核验。'
          : '离线 · 尚未同步到服务器，网络恢复后可重试保存。'
        return false
      }
      saveErrorKind.value = 'error'
      clearAutosaveTimers()
      error.value = saveUnconfirmed.value
        ? '保存结果未确认 · 服务端可能已写入先前改动，请重试核验或重新加载最新画布。'
        : getApiErrorMessage(err, '保存画布失败，请稍后重试。')
      return false
    } finally {
      syncingBaseline = false
    }
  }

  function reconcileAfterSave(loadToken: number, boardId: string, succeeded: boolean): void {
    if (loadToken !== boardLoadToken) return
    if (!succeeded || !board.value || board.value.id !== boardId) return
    if (conflict.value || saveErrorKind.value) return
    const hidden = typeof document !== 'undefined' && document.visibilityState === 'hidden'
    if (hidden) {
      clearAutosaveTimers()
      if (needsSync.value && !inFlightSave) void save()
      return
    }
    if (!needsContentAutosave.value) {
      clearAutosaveTimers()
      return
    }
    if (followUpAfterInFlight) {
      clearAutosaveTimers()
      followUpTimer = setTimeout(() => {
        followUpTimer = null
        if (
          loadToken === boardLoadToken &&
          board.value?.id === boardId &&
          needsContentAutosave.value &&
          !conflict.value &&
          !saveErrorKind.value &&
          !inFlightSave
        ) {
          void save()
        }
      }, 40)
      return
    }
    // Re-arm autosave whenever local content edits remain dirty against the updated server baseline,
    // even if an earlier edit reverted to the pre-flight baseline and cleared timers mid-flight.
    if (debounceTimer === null && maxWaitTimer === null && followUpTimer === null) {
      scheduleAutosave()
    }
  }

  async function save(): Promise<boolean> {
    clearAutosaveTimers()
    if (!board.value) {
      if (session.currentUserId() === null) {
        clearAllForOwnerLoss()
        error.value = '请先登录创作画布。'
      }
      return false
    }
    if (conflict.value) return false
    const startToken = boardLoadToken
    while (inFlightSave) {
      const prevOk = await inFlightSave
      if (startToken !== boardLoadToken || !board.value || conflict.value) return false
      if (!prevOk) return false
      if (!needsSync.value && !inFlightSave) return true
    }
    if (startToken !== boardLoadToken || !board.value || conflict.value) return false
    if (!needsSync.value) {
      saveErrorKind.value = null
      error.value = ''
      return true
    }
    clearAutosaveTimers()
    const loadToken = boardLoadToken
    const boardId = board.value.id
    let promise: Promise<boolean> | null = null
    promise = (async () => {
      let singleOk = false
      try {
        singleOk = await executeSingleSave(loadToken)
        return singleOk
      } finally {
        if (inFlightSave === promise) inFlightSave = null
        if (loadToken === boardLoadToken) saving.value = false
        reconcileAfterSave(loadToken, boardId, singleOk)
      }
    })()
    inFlightSave = promise
    return promise
  }

  function triggerAutosaveTick(): void {
    if (debounceTimer !== null) {
      clearTimeout(debounceTimer)
      debounceTimer = null
    }
    if (maxWaitTimer !== null) {
      clearTimeout(maxWaitTimer)
      maxWaitTimer = null
    }
    if (!board.value || !needsContentAutosave.value || conflict.value) return
    if (inFlightSave) {
      followUpAfterInFlight = true
      return
    }
    void save()
  }

  function scheduleAutosave(): void {
    if (!board.value || !needsContentAutosave.value || conflict.value) {
      clearAutosaveTimers()
      return
    }
    if (debounceTimer !== null) clearTimeout(debounceTimer)
    debounceTimer = setTimeout(triggerAutosaveTick, CANVAS_AUTOSAVE_DEBOUNCE_MS)
    if (maxWaitTimer === null) {
      maxWaitTimer = setTimeout(triggerAutosaveTick, CANVAS_AUTOSAVE_MAX_WAIT_MS)
    }
  }

  watch(contentSignature, () => {
    if (syncingBaseline || !board.value) return
    if (conflict.value) return
    if (!needsContentAutosave.value) {
      clearAutosaveTimers()
      if (!needsSync.value) {
        saveErrorKind.value = null
        error.value = ''
      }
      return
    }
    if (saveErrorKind.value) {
      if (typeof navigator !== 'undefined' && navigator.onLine === false && saveErrorKind.value === 'offline') {
        clearAutosaveTimers()
        return
      }
      saveErrorKind.value = null
      error.value = ''
    }
    scheduleAutosave()
  })

  function onVisibilityChange(): void {
    if (typeof document === 'undefined' || document.visibilityState !== 'hidden') return
    if (!board.value || conflict.value) return
    if (inFlightSave) {
      followUpAfterInFlight = true
      return
    }
    if (!needsSync.value || saveErrorKind.value) return
    void save()
  }

  function onBrowserOnline(): void {
    if (!board.value || !needsContentAutosave.value || conflict.value || inFlightSave) return
    if (saveErrorKind.value === 'offline' || saveUnconfirmed.value) {
      saveErrorKind.value = null
      error.value = ''
      scheduleAutosave()
    }
  }

  if (typeof window !== 'undefined' && typeof document !== 'undefined' && getCurrentScope()) {
    document.addEventListener('visibilitychange', onVisibilityChange)
    window.addEventListener('online', onBrowserOnline)
    onScopeDispose(() => {
      clearAutosaveTimers()
      document.removeEventListener('visibilitychange', onVisibilityChange)
      window.removeEventListener('online', onBrowserOnline)
    })
  } else if (getCurrentScope()) {
    onScopeDispose(() => {
      clearAutosaveTimers()
    })
  }

  async function removeBoard(): Promise<boolean> {
    boardLoadToken += 1
    clearAutosaveTimers()
    inFlightSave = null
    saving.value = false
    const current = board.value
    const run = session.startRun()
    if (!run || !current) {
      if (!run) {
        clearAllForOwnerLoss()
        error.value = '请先登录创作画布。'
      }
      return false
    }
    busy.value = true
    error.value = ''
    try {
      await creativeCanvasApi.remove(current.id, current.revision, run.signal)
      if (!session.isCurrent(run)) return false
      boards.value = boards.value.filter(item => item.id !== current.id)
      resetBoardState()
      return true
    } catch (err) {
      if (!session.isCurrent(run) || isAbortError(err)) return false
      if (isCanvasConflictError(err)) {
        conflict.value = true
        error.value = '画布版本已变化，请刷新后再删除。'
        return false
      }
      error.value = getApiErrorMessage(err, '删除画布失败，请稍后重试。')
      return false
    } finally {
      if (session.isCurrent(run)) busy.value = false
    }
  }

  async function duplicateBoard(sourceId: string, customTitle?: string): Promise<CreativeCanvas | null> {
    if (!isCanvasUuid(sourceId)) return null
    const run = session.startRun()
    if (!run) {
      clearAllForOwnerLoss()
      error.value = '请先登录创作画布。'
      return null
    }
    busy.value = true
    error.value = ''
    try {
      const duplicated = await creativeCanvasApi.duplicate(sourceId, customTitle, run.signal)
      if (!session.isCurrent(run)) return null
      upsertSummary(duplicated)
      return duplicated
    } catch (err) {
      if (!session.isCurrent(run) || isAbortError(err)) return null
      error.value = getApiErrorMessage(err, '复制画布失败，请稍后重试。')
      return null
    } finally {
      if (session.isCurrent(run)) busy.value = false
    }
  }

  let silentRefreshInFlight = false
  async function refreshBoardSilently(): Promise<void> {
    const current = board.value
    if (!current || busy.value || saving.value || conflict.value || silentRefreshInFlight) return
    const loadToken = boardLoadToken
    const startSaveGen = saveGeneration
    const expectedRevision = current.revision
    const ownerId = session.currentUserId()
    if (ownerId === null) return
    silentRefreshInFlight = true
    try {
      const fresh = await creativeCanvasApi.get(current.id)
      if (
        loadToken !== boardLoadToken ||
        startSaveGen !== saveGeneration ||
        saving.value ||
        conflict.value ||
        session.currentUserId() !== ownerId ||
        board.value?.id !== current.id ||
        board.value.revision !== expectedRevision ||
        fresh.revision !== expectedRevision
      ) {
        return
      }
      // Refresh live runtime status (assets, attempts, inputs) only for the exact matching revision snapshot.
      const { inputs: _droppedInputs, ...baseBoard } = board.value
      board.value = {
        ...baseBoard,
        assets: fresh.assets,
        attempts: fresh.attempts,
        ...(fresh.inputs ? { inputs: fresh.inputs } : {}),
      }
    } catch {
      // Silent background status poll ignores transient failures.
    } finally {
      silentRefreshInFlight = false
    }
  }

  function rename(nextTitle: string): void {
    if (!board.value) return
    title.value = nextTitle.slice(0, MAX_BOARD_TITLE_LENGTH)
  }

  /**
   * Applies an AI storyboard blueprint under the editor's single-flight save lock.
   * - Flushes pending local edits first so the storyboard appends cleanly on the latest revision.
   * - Guards against board switches, account changes, and concurrent reloads via boardLoadToken.
   * - Preserves any local edits (title or nodes) made while the POST is in flight.
   * - Routes 409 conflict and ambiguous network errors into the editor's recovery states.
   */
  async function applyStoryboard(
    buildPayload: (currentBoard: CreativeCanvas) => CanvasStoryboardApplyRequest | null,
  ): Promise<
    | { readonly ok: true; readonly created: CanvasStoryboardCreatedSummary }
    | { readonly ok: false; readonly error: string; readonly conflict?: boolean; readonly unconfirmed?: boolean }
  > {
    const ownerId = session.currentUserId()
    if (ownerId === null || !board.value) {
      return { ok: false, error: '请先打开一个画布。' }
    }
    if (conflict.value) {
      return { ok: false, error: '画布存在版本冲突，请先重新加载最新画布后再应用分镜。', conflict: true }
    }
    if (saveUnconfirmed.value) {
      return { ok: false, error: '上一次画布保存尚未确认，请先重试保存或重新加载后再应用分镜。', unconfirmed: true }
    }

    const startToken = boardLoadToken
    const startBoardId = board.value.id

    while (inFlightSave || needsSync.value) {
      const saved = await save()
      if (
        startToken !== boardLoadToken ||
        session.currentUserId() !== ownerId ||
        board.value?.id !== startBoardId
      ) {
        return { ok: false, error: '画布已切换，已取消本次分镜写入。' }
      }
      if (!saved || conflict.value || saveUnconfirmed.value) {
        return {
          ok: false,
          error: error.value || '请先保存当前画布修改后再应用分镜。',
          conflict: conflict.value,
          unconfirmed: saveUnconfirmed.value,
        }
      }
    }

    const baselineBoard = board.value
    if (
      !baselineBoard ||
      baselineBoard.id !== startBoardId ||
      startToken !== boardLoadToken ||
      session.currentUserId() !== ownerId
    ) {
      return { ok: false, error: '画布已切换，已取消本次分镜写入。' }
    }

    const payload = buildPayload(baselineBoard)
    if (!payload) {
      return { ok: false, error: '分镜蓝图无效，无法写入画布。' }
    }

    clearAutosaveTimers()
    const beforeSignature = contentSignature.value
    const beforeNodeIds = new Set(baselineBoard.document.nodes.map(n => n.id))
    const beforeEdgeKeys = new Set(
      baselineBoard.document.edges.map(e => `${e.source}->${e.target}`),
    )

    let result:
      | { readonly ok: true; readonly created: CanvasStoryboardCreatedSummary }
      | { readonly ok: false; readonly error: string; readonly conflict?: boolean; readonly unconfirmed?: boolean } = {
      ok: false,
      error: '写入画布失败，请稍后重试。',
    }

    let flightPromise: Promise<boolean> | null = null
    flightPromise = (async () => {
      saving.value = true
      saveGeneration += 1
      let singleOk = false
      try {
        const res = await creativeCanvasApi.applyStoryboard(baselineBoard.id, payload)
        if (
          startToken !== boardLoadToken ||
          session.currentUserId() !== ownerId ||
          board.value?.id !== startBoardId
        ) {
          result = { ok: false, error: '画布已切换，服务端分镜已写入原画布。' }
          return false
        }

        const expectedRevision = baselineBoard.revision + 1
        if (res.canvas.revision !== expectedRevision) {
          conflict.value = true
          saveUnconfirmed.value = false
          saveErrorKind.value = 'conflict'
          const msg = '画布在分镜写入期间已被另一标签页更新，请重新加载最新画布后再保存。'
          error.value = msg
          result = { ok: false, error: msg, conflict: true }
          return false
        }

        const editedInFlight = contentSignature.value !== beforeSignature
        if (editedInFlight) {
          const currentLocal = sanitizeDocument(doc.value)
          const currentLocalNodeIds = new Set(currentLocal.nodes.map(n => n.id))
          const addedNodes = res.canvas.document.nodes.filter(
            n => !beforeNodeIds.has(n.id) && !currentLocalNodeIds.has(n.id),
          )
          const currentLocalEdgeKeys = new Set(
            currentLocal.edges.map(e => `${e.source}->${e.target}`),
          )
          const addedEdges = res.canvas.document.edges.filter(e => {
            const key = `${e.source}->${e.target}`
            return !beforeEdgeKeys.has(key) && !currentLocalEdgeKeys.has(key)
          })
          if (
            currentLocal.nodes.length + addedNodes.length > MAX_CANVAS_NODES ||
            currentLocal.edges.length + addedEdges.length > MAX_CANVAS_EDGES
          ) {
            // Never silently truncate newly committed shots or auto-save a reduced board over the server.
            conflict.value = true
            saveUnconfirmed.value = false
            saveErrorKind.value = 'conflict'
            const msg = '服务端已写入新分镜，但与请求期间新增的本地内容合计超过画布上限（160 节点 / 320 连线），请重新加载画布核对后再操作。'
            error.value = msg
            result = { ok: false, error: msg, conflict: true }
            return false
          }

          const merged = sanitizeDocument({
            ...currentLocal,
            assembly: res.canvas.document.assembly ?? currentLocal.assembly,
            nodes: [...currentLocal.nodes, ...addedNodes],
            edges: [...currentLocal.edges, ...addedEdges],
          })
          const mergedNodeIds = new Set(merged.nodes.map(n => n.id))
          const mergedEdgeByKey = new Map(
            merged.edges.map(e => [`${e.source}->${e.target}`, e]),
          )
          const preservedAllAddedNodes = addedNodes.every(n => mergedNodeIds.has(n.id))
          const preservedAllAddedEdges = addedEdges.every(e => {
            const kept = mergedEdgeByKey.get(`${e.source}->${e.target}`)
            return Boolean(
              kept &&
                (kept.role ?? '') === (e.role ?? '') &&
                (kept.take_id ?? '') === (e.take_id ?? ''),
            )
          })
          if (!preservedAllAddedNodes || !preservedAllAddedEdges) {
            // Never silently drop committed storyboard edges (e.g. when a bound source node was deleted mid-flight).
            conflict.value = true
            saveUnconfirmed.value = false
            saveErrorKind.value = 'conflict'
            const msg = '服务端已写入新分镜及其素材连线，但与请求期间的本地删除/改线存在冲突，请重新加载画布核对后再保存。'
            error.value = msg
            result = { ok: false, error: msg, conflict: true }
            return false
          }

          syncingBaseline = true
          board.value = res.canvas
          conflict.value = false
          saveUnconfirmed.value = false
          saveErrorKind.value = null
          error.value = ''
          lastSavedAt.value = res.canvas.updated_at || ''
          hasSavedInSession.value = true
          doc.value = merged
          commit()
          followUpAfterInFlight = true
          upsertSummary(res.canvas)
          syncingBaseline = false
          singleOk = true
          result = { ok: true, created: res.created }
          return true
        }

        syncingBaseline = true
        board.value = res.canvas
        conflict.value = false
        saveUnconfirmed.value = false
        saveErrorKind.value = null
        error.value = ''
        lastSavedAt.value = res.canvas.updated_at || ''
        hasSavedInSession.value = true
        title.value = res.canvas.title
        doc.value = cloneCanvasDocument(res.canvas.document)
        commit()
        upsertSummary(res.canvas)
        syncingBaseline = false
        singleOk = true
        result = { ok: true, created: res.created }
        return true
      } catch (err) {
        if (
          startToken !== boardLoadToken ||
          session.currentUserId() !== ownerId ||
          board.value?.id !== startBoardId
        ) {
          result = { ok: false, error: '画布已切换，已取消本次分镜写入。' }
          return false
        }
        if (isCanvasConflictError(err)) {
          conflict.value = true
          saveUnconfirmed.value = false
          saveErrorKind.value = 'conflict'
          const msg = getApiErrorMessage(err, '画布已在其他标签页更新，请重新加载后再应用分镜。')
          error.value = msg
          result = { ok: false, error: msg, conflict: true }
          return false
        }
        const ambiguous = isAmbiguousSaveError(err)
        if (ambiguous) {
          saveUnconfirmed.value = true
          saveErrorKind.value = isLikelyOfflineSaveError(err) ? 'offline' : 'error'
          const msg = '分镜写入结果尚未确认，请先重新加载核对画布，避免重复追加。'
          error.value = msg
          result = { ok: false, error: msg, unconfirmed: true }
          return false
        }
        const msg = getApiErrorMessage(err, '写入画布失败，请稍后重试。')
        error.value = msg
        result = { ok: false, error: msg }
        return false
      } finally {
        if (inFlightSave === flightPromise) inFlightSave = null
        if (startToken === boardLoadToken) saving.value = false
        reconcileAfterSave(startToken, startBoardId, singleOk)
      }
    })()

    inFlightSave = flightPromise
    await flightPromise
    return result
  }

  /**
   * Applies a structured AI Director patch (node updates, new anchors, appended continuation shots)
   * under the same single-flight save lock and revision/conflict invariants as applyStoryboard.
   */
  async function applyDirectorPatch(
    buildPayload: (currentBoard: CreativeCanvas) => CanvasDirectorPatchRequest | null,
  ): Promise<
    | { readonly ok: true; readonly applied: CanvasDirectorPatchAppliedSummary }
    | { readonly ok: false; readonly error: string; readonly conflict?: boolean; readonly unconfirmed?: boolean }
  > {
    const ownerId = session.currentUserId()
    if (ownerId === null || !board.value) {
      return { ok: false, error: '请先打开一个画布。' }
    }
    if (conflict.value) {
      return { ok: false, error: '画布存在版本冲突，请先重新加载最新画布后再应用调整。', conflict: true }
    }
    if (saveUnconfirmed.value) {
      return { ok: false, error: '上一次画布保存尚未确认，请先重试保存或重新加载后再应用调整。', unconfirmed: true }
    }

    const startToken = boardLoadToken
    const startBoardId = board.value.id

    while (inFlightSave || needsSync.value) {
      const saved = await save()
      if (
        startToken !== boardLoadToken ||
        session.currentUserId() !== ownerId ||
        board.value?.id !== startBoardId
      ) {
        return { ok: false, error: '画布已切换，已取消本次调优写入。' }
      }
      if (!saved || conflict.value || saveUnconfirmed.value) {
        return {
          ok: false,
          error: error.value || '请先保存当前画布修改后再应用调整。',
          conflict: conflict.value,
          unconfirmed: saveUnconfirmed.value,
        }
      }
    }

    const baselineBoard = board.value
    if (
      !baselineBoard ||
      baselineBoard.id !== startBoardId ||
      startToken !== boardLoadToken ||
      session.currentUserId() !== ownerId
    ) {
      return { ok: false, error: '画布已切换，已取消本次调优写入。' }
    }

    const payload = buildPayload(baselineBoard)
    if (!payload) {
      return { ok: false, error: '未选中有效的调优或续写项。' }
    }

    clearAutosaveTimers()
    const beforeSignature = contentSignature.value

    let result:
      | { readonly ok: true; readonly applied: CanvasDirectorPatchAppliedSummary }
      | { readonly ok: false; readonly error: string; readonly conflict?: boolean; readonly unconfirmed?: boolean } = {
      ok: false,
      error: '应用画布调整失败，请稍后重试。',
    }

    let flightPromise: Promise<boolean> | null = null
    flightPromise = (async () => {
      saving.value = true
      saveGeneration += 1
      let singleOk = false
      try {
        const res = await creativeCanvasApi.applyDirectorPatch(baselineBoard.id, payload)
        if (
          startToken !== boardLoadToken ||
          session.currentUserId() !== ownerId ||
          board.value?.id !== startBoardId
        ) {
          result = { ok: false, error: '画布已切换，服务端调整已写入原画布。' }
          return false
        }

        const expectedRevision = baselineBoard.revision + 1
        if (res.canvas.revision !== expectedRevision) {
          conflict.value = true
          saveUnconfirmed.value = false
          saveErrorKind.value = 'conflict'
          const msg = '画布在调优写入期间已被另一标签页更新，请重新加载最新画布。'
          error.value = msg
          result = { ok: false, error: msg, conflict: true }
          return false
        }

        const editedInFlight = contentSignature.value !== beforeSignature
        if (editedInFlight) {
          // Patch mutates existing nodes and group geometry; fail closed into conflict rather than
          // risking silent overwrite of concurrent local edits.
          conflict.value = true
          saveUnconfirmed.value = false
          saveErrorKind.value = 'conflict'
          const msg = '服务端已应用 AI 调优，但写入期间画布有新的本地修改，请重新加载画布核对后再继续。'
          error.value = msg
          result = { ok: false, error: msg, conflict: true }
          return false
        }

        syncingBaseline = true
        board.value = res.canvas
        conflict.value = false
        saveUnconfirmed.value = false
        saveErrorKind.value = null
        error.value = ''
        lastSavedAt.value = res.canvas.updated_at || ''
        hasSavedInSession.value = true
        title.value = res.canvas.title
        doc.value = cloneCanvasDocument(res.canvas.document)
        commit()
        upsertSummary(res.canvas)
        syncingBaseline = false
        singleOk = true
        result = { ok: true, applied: res.applied }
        return true
      } catch (err) {
        if (
          startToken !== boardLoadToken ||
          session.currentUserId() !== ownerId ||
          board.value?.id !== startBoardId
        ) {
          result = { ok: false, error: '画布已切换，已取消本次调优写入。' }
          return false
        }
        if (isCanvasConflictError(err)) {
          conflict.value = true
          saveUnconfirmed.value = false
          saveErrorKind.value = 'conflict'
          const msg = getApiErrorMessage(err, '画布已在其他标签页更新，请重新加载后再应用调整。')
          error.value = msg
          result = { ok: false, error: msg, conflict: true }
          return false
        }
        const ambiguous = isAmbiguousSaveError(err)
        if (ambiguous) {
          saveUnconfirmed.value = true
          saveErrorKind.value = isLikelyOfflineSaveError(err) ? 'offline' : 'error'
          const msg = '调优写入结果尚未确认，请先重新加载核对画布，避免重复追加。'
          error.value = msg
          result = { ok: false, error: msg, unconfirmed: true }
          return false
        }
        const msg = getApiErrorMessage(err, '应用画布调整失败，请稍后重试。')
        error.value = msg
        result = { ok: false, error: msg }
        return false
      } finally {
        if (inFlightSave === flightPromise) inFlightSave = null
        if (startToken === boardLoadToken) saving.value = false
        reconcileAfterSave(startToken, startBoardId, singleOk)
      }
    })()

    inFlightSave = flightPromise
    await flightPromise
    return result
  }

  const { toStudio } = useCanvasHandoff({
    board,
    doc,
    dirty,
    saving,
    saveUnconfirmed,
    conflict,
    error,
    currentUserId: session.currentUserId,
    save,
    router,
  })

  return {
    boards,
    board,
    doc,
    title,
    dirty,
    contentDirty,
    busy,
    saving,
    conflict,
    saveUnconfirmed,
    saveErrorKind,
    lastSavedAt,
    hasSavedInSession,
    error,
    boardSessionEpoch,
    canUndo,
    canRedo,
    open,
    create,
    duplicateBoard,
    refreshBoardSilently,
    save,
    removeBoard,
    rename,
    applyStoryboard,
    applyDirectorPatch,
    commit,
    undo,
    redo,
    toStudio,
    ...ops,
  }
}
