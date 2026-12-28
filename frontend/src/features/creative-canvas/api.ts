import apiClient from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import {
  CANVAS_BODY_LIMIT_BYTES,
  documentUsesCanvasCharacters,
  isCanvasUuid,
  MAX_BOARD_TITLE_LENGTH,
  sanitizeDocument,
  stripCanvasControlChars,
} from './document'
import type { CanvasAssemblySpec } from './exportApi'
import type {
  CanvasCharacterRef,
  CanvasDocument,
  CanvasEdgeRole,
  CanvasNodeColor,
  CanvasSummary,
  CanvasShotFields,
  CreativeCanvas,
} from './types'

export interface CanvasDirectorPreset {
  readonly id: string
  readonly label: string
  readonly default_shots: number
  readonly hint?: string
}

export interface CanvasDirectorCapabilities {
  readonly enabled: boolean
  readonly playground_enabled: boolean
  readonly wallet_enabled?: boolean
  readonly funding_source?: string
  readonly bonus_balance_allowed?: boolean
  readonly default_model?: string
  readonly rate_multiplier?: number
  readonly currency?: string
  readonly max_shots: number
  readonly min_shots: number
  readonly max_anchors: number
  readonly max_nodes_per_board: number
  readonly max_edges_per_board: number
  readonly presets: readonly CanvasDirectorPreset[]
}

export interface CanvasDirectorWalletModel {
  readonly id: string
  readonly label?: string
  readonly provider?: string
  readonly recommended?: boolean
  readonly tags?: readonly string[]
  readonly best_for?: string
  readonly input_price_per_1m?: number
  readonly cached_input_price_per_1m?: number
  readonly output_price_per_1m?: number
  readonly currency?: string
  readonly supports_thinking?: boolean
}

export interface CanvasDirectorCatalogResponse {
  readonly mode: 'wallet' | 'playground' | 'disabled'
  readonly enabled: boolean
  readonly playground_enabled: boolean
  readonly default_model?: string
  readonly rate_multiplier?: number
  readonly currency?: string
  readonly funding_source?: string
  readonly bonus_balance_allowed?: boolean
  readonly models: readonly CanvasDirectorWalletModel[]
}

export interface CanvasStoryboardAnchorInput {
  readonly key?: string
  readonly title: string
  readonly content: string
  readonly color?: CanvasNodeColor
  readonly character_id?: string
}

export type CanvasStoryboardContinuity = 'root' | 'continue_prev'

export interface CanvasStoryboardShotInput extends CanvasShotFields {
  readonly title: string
  readonly prompt: string
  readonly narration?: string
  readonly continuity?: CanvasStoryboardContinuity
  readonly anchor_keys?: readonly string[]
  readonly characters?: readonly CanvasCharacterRef[]
}

export interface CanvasStoryboardApplyRequest {
  readonly revision: number
  readonly graph_version?: number
  readonly title: string
  readonly group_color?: CanvasNodeColor
  readonly source_node_id?: string
  readonly source_edge_role?: Extract<CanvasEdgeRole, 'first_frame' | 'reference'>
  readonly anchors?: readonly CanvasStoryboardAnchorInput[]
  readonly shots: readonly CanvasStoryboardShotInput[]
  readonly characters?: readonly CanvasCharacterRef[]
  readonly assembly?: CanvasAssemblySpec
}

export interface CanvasStoryboardCreatedSummary {
  readonly group_id: string
  readonly anchor_node_ids: readonly string[]
  readonly shot_node_ids: readonly string[]
  readonly edge_count: number
}

export interface CanvasStoryboardApplyResponse {
  readonly canvas: CreativeCanvas
  readonly created: CanvasStoryboardCreatedSummary
}

export interface CanvasDirectorNodeUpdateInput extends CanvasShotFields {
  readonly node_id: string
  readonly title?: string
  readonly prompt?: string
  readonly narration?: string
  readonly color?: CanvasNodeColor
}

export interface CanvasDirectorAddAnchorInput {
  readonly key?: string
  readonly title: string
  readonly content: string
  readonly color?: CanvasNodeColor
  readonly attach_to_node_ids?: readonly string[]
}

export interface CanvasDirectorAppendShotInput extends CanvasShotFields {
  readonly after_node_id?: string
  readonly edge_role?: Extract<CanvasEdgeRole, 'first_frame' | 'reference'>
  readonly title: string
  readonly prompt: string
  readonly narration?: string
  readonly continuity?: CanvasStoryboardContinuity
  readonly anchor_keys?: readonly string[]
  readonly characters?: readonly CanvasCharacterRef[]
}

export interface CanvasDirectorPatchRequest {
  readonly revision: number
  readonly graph_version?: number
  readonly updates?: readonly CanvasDirectorNodeUpdateInput[]
  readonly add_anchors?: readonly CanvasDirectorAddAnchorInput[]
  readonly append_shots?: readonly CanvasDirectorAppendShotInput[]
}

export interface CanvasDirectorPatchAppliedSummary {
  readonly updated_node_ids: readonly string[]
  readonly created_anchor_ids: readonly string[]
  readonly created_shot_ids: readonly string[]
  readonly edge_count: number
}

export interface CanvasDirectorPatchResponse {
  readonly canvas: CreativeCanvas
  readonly applied: CanvasDirectorPatchAppliedSummary
}

const base = '/creative-canvases'

function sessionConfig(signal?: AbortSignal) {
  signal?.throwIfAborted()
  const auth = useAuthStore()
  if (!auth.isAuthenticated || !auth.user) {
    throw new DOMException('请先登录创作画布。', 'AbortError')
  }
  return { signal, sessionUserId: auth.user.id }
}

function canvasPath(id: string): string {
  if (!isCanvasUuid(id)) {
    throw new TypeError('无效的画布编号。')
  }
  return `${base}/${encodeURIComponent(id)}`
}

export const CANVAS_GRAPH_VERSION = 4
export const CANVAS_CHARACTER_GRAPH_VERSION = 5

export function requiredCanvasGraphVersion(doc?: CanvasDocument | null): number {
  return documentUsesCanvasCharacters(doc) ? CANVAS_CHARACTER_GRAPH_VERSION : CANVAS_GRAPH_VERSION
}

/** Board titles follow the server rule: no rejected control characters, trimmed, at most 100. */
export function cleanCanvasTitle(title: string): string {
  return stripCanvasControlChars(title).trim().slice(0, MAX_BOARD_TITLE_LENGTH)
}

/** Raised locally, before any request, when a board body would exceed the server limit. */
export class CanvasTooLargeError extends Error {
  readonly status = 413
  constructor(readonly bytes: number) {
    super(
      `画布内容过大（约 ${Math.ceil(bytes / 1024)} KiB，上限 ${CANVAS_BODY_LIMIT_BYTES / 1024} KiB），本次未保存。请删除部分节点或缩短提示词后重试。`,
    )
    this.name = 'CanvasTooLargeError'
  }
}

function assertCanvasBodyFits(body: unknown): void {
  const bytes = new TextEncoder().encode(JSON.stringify(body)).length
  if (bytes > CANVAS_BODY_LIMIT_BYTES) throw new CanvasTooLargeError(bytes)
}

function normalizeCanvas(raw: CreativeCanvas): CreativeCanvas {
  return {
    id: raw.id,
    title: raw.title || '未命名画布',
    revision: Number.isFinite(raw.revision) ? raw.revision : 0,
    updated_at: raw.updated_at || '',
    document: sanitizeDocument(raw.document),
    assets: raw.assets && typeof raw.assets === 'object' ? raw.assets : {},
    attempts: Array.isArray(raw.attempts) ? raw.attempts : [],
    ...(raw.inputs && typeof raw.inputs === 'object' ? { inputs: raw.inputs } : {}),
  }
}

export interface ApiErrorShape {
  readonly status?: number
  readonly code?: string | number
  readonly reason?: string
  readonly message?: string
  readonly response?: {
    readonly status?: number
    readonly data?: { readonly message?: string; readonly code?: string | number }
  }
}

export function getApiErrorStatus(error: unknown): number {
  if (!error || typeof error !== 'object') return 0
  const err = error as ApiErrorShape
  return err.status || err.response?.status || 0
}

export function getApiErrorMessage(error: unknown, fallback = '请求失败，请稍后重试。'): string {
  if (error instanceof Error && error.message) return error.message
  if (error && typeof error === 'object') {
    const err = error as ApiErrorShape
    const msg = err.response?.data?.message || err.message
    if (typeof msg === 'string' && msg.trim()) return msg.trim()
  }
  return fallback
}

export function isCanvasConflictError(error: unknown): boolean {
  return getApiErrorStatus(error) === 409
}

export const creativeCanvasApi = {
  async list(signal?: AbortSignal): Promise<CanvasSummary[]> {
    const { data } = await apiClient.get<{ items: CanvasSummary[] }>(base, sessionConfig(signal))
    return Array.isArray(data?.items) ? data.items : []
  },

  async create(title: string, signal?: AbortSignal, initialDocument?: CanvasDocument): Promise<CreativeCanvas> {
    const cleanTitle = cleanCanvasTitle(title) || '未命名画布'
    const sanitized = initialDocument ? sanitizeDocument(initialDocument) : undefined
    const payload = sanitized
      ? {
          title: cleanTitle,
          graph_version: requiredCanvasGraphVersion(sanitized),
          document: sanitized,
        }
      : { title: cleanTitle }
    assertCanvasBodyFits(payload)
    const { data } = await apiClient.post<CreativeCanvas>(
      base,
      payload,
      sessionConfig(signal),
    )
    return normalizeCanvas(data)
  },

  async duplicate(id: string, title?: string, signal?: AbortSignal): Promise<CreativeCanvas> {
    const cleanTitle = title ? cleanCanvasTitle(title) : ''
    const { data } = await apiClient.post<CreativeCanvas>(
      `${canvasPath(id)}/duplicate`,
      cleanTitle ? { title: cleanTitle } : {},
      sessionConfig(signal),
    )
    return normalizeCanvas(data)
  },

  async get(id: string, signal?: AbortSignal): Promise<CreativeCanvas> {
    const { data } = await apiClient.get<CreativeCanvas>(canvasPath(id), sessionConfig(signal))
    return normalizeCanvas(data)
  },

  async save(
    id: string,
    payload: { readonly revision: number; readonly title: string; readonly document: CanvasDocument },
    signal?: AbortSignal,
  ): Promise<CreativeCanvas> {
    const cleanTitle = cleanCanvasTitle(payload.title) || '未命名画布'
    const cleanDoc = sanitizeDocument(payload.document)
    const body = {
      graph_version: requiredCanvasGraphVersion(cleanDoc),
      revision: payload.revision,
      title: cleanTitle,
      document: cleanDoc,
    }
    const path = canvasPath(id)
    // Checked before sending so autosave reports a readable error instead of repeating a 413.
    assertCanvasBodyFits(body)
    const { data } = await apiClient.put<CreativeCanvas>(path, body, sessionConfig(signal))
    return normalizeCanvas(data)
  },

  async remove(id: string, revision?: number, signal?: AbortSignal): Promise<void> {
    const config = sessionConfig(signal)
    await apiClient.delete(canvasPath(id), {
      ...config,
      params: revision !== undefined ? { revision } : undefined,
    })
  },

  /**
   * Idempotent binding of a Video Studio request_id to a specific video-draft node at an exact board revision.
   * Called strictly BEFORE videoStudio.create; non-replayable and never bills.
   * Rejects with 409 if the board changed in another tab.
   */
  async bindAttempt(
    canvasId: string,
    nodeId: string,
    requestId: string,
    revision: number,
    signal?: AbortSignal,
  ): Promise<void> {
    if (
      !isCanvasUuid(canvasId) ||
      !isCanvasUuid(nodeId) ||
      !isCanvasUuid(requestId) ||
      !Number.isInteger(revision) ||
      revision < 0
    ) {
      throw new TypeError('无效的画布分支、版本或提交编号。')
    }
    const config = sessionConfig(signal)
    await apiClient.post(
      `${canvasPath(canvasId)}/nodes/${encodeURIComponent(nodeId)}/attempts`,
      { request_id: requestId, revision, graph_version: CANVAS_CHARACTER_GRAPH_VERSION },
      {
        ...config,
        skipAuthReplay: true,
      },
    )
  },

  async getDirectorCapabilities(signal?: AbortSignal): Promise<CanvasDirectorCapabilities> {
    const { data } = await apiClient.get<CanvasDirectorCapabilities>(
      `${base}/director/capabilities`,
      sessionConfig(signal),
    )
    return data
  },

  async getDirectorCatalog(signal?: AbortSignal): Promise<CanvasDirectorCatalogResponse> {
    const { data } = await apiClient.get<CanvasDirectorCatalogResponse>(
      '/creative-canvases/director/catalog',
      sessionConfig(signal),
    )
    return data
  },

  async getDirectorUsage(
    clientRequestId: string,
    responseId?: string,
    signal?: AbortSignal,
  ): Promise<{
    input_tokens: number
    output_tokens: number
    actual_cost: number
    currency?: string
    duration_ms?: number | null
  } | null> {
    try {
      const { data } = await apiClient.get<{
        input_tokens: number
        output_tokens: number
        actual_cost: number
        currency?: string
        duration_ms?: number | null
      }>(
        `/creative-canvases/director/usage/${encodeURIComponent(clientRequestId)}`,
        {
          ...sessionConfig(signal),
          params: responseId ? { response_id: responseId } : undefined,
        },
      )
      return data
    } catch (err) {
      if (getApiErrorStatus(err) === 404) return null
      throw err
    }
  },

  async applyStoryboard(
    id: string,
    payload: CanvasStoryboardApplyRequest,
    signal?: AbortSignal,
  ): Promise<CanvasStoryboardApplyResponse> {
    const usesCharacters =
      Boolean(payload.characters?.length) ||
      Boolean(payload.anchors?.some(a => Boolean(a.character_id))) ||
      payload.shots.some(s => Boolean(s.characters?.length))
    const body: CanvasStoryboardApplyRequest = {
      ...payload,
      graph_version: payload.graph_version ?? (usesCharacters ? CANVAS_CHARACTER_GRAPH_VERSION : CANVAS_GRAPH_VERSION),
    }
    const path = `${canvasPath(id)}/storyboard`
    assertCanvasBodyFits(body)
    const { data } = await apiClient.post<CanvasStoryboardApplyResponse>(
      path,
      body,
      {
        ...sessionConfig(signal),
        skipAuthReplay: true,
      },
    )
    return {
      canvas: normalizeCanvas(data.canvas),
      created: {
        group_id: data.created?.group_id || '',
        anchor_node_ids: Array.isArray(data.created?.anchor_node_ids) ? data.created.anchor_node_ids : [],
        shot_node_ids: Array.isArray(data.created?.shot_node_ids) ? data.created.shot_node_ids : [],
        edge_count: Number.isFinite(data.created?.edge_count) ? data.created.edge_count : 0,
      },
    }
  },

  async applyDirectorPatch(
    id: string,
    payload: CanvasDirectorPatchRequest,
    signal?: AbortSignal,
  ): Promise<CanvasDirectorPatchResponse> {
    const usesCharacters = Boolean(payload.append_shots?.some(s => Boolean(s.characters?.length)))
    const body: CanvasDirectorPatchRequest = {
      ...payload,
      graph_version: payload.graph_version ?? (usesCharacters ? CANVAS_CHARACTER_GRAPH_VERSION : CANVAS_GRAPH_VERSION),
    }
    const path = `${canvasPath(id)}/director/patch`
    assertCanvasBodyFits(body)
    const { data } = await apiClient.post<CanvasDirectorPatchResponse>(
      path,
      body,
      {
        ...sessionConfig(signal),
        skipAuthReplay: true,
      },
    )
    return {
      canvas: normalizeCanvas(data.canvas),
      applied: {
        updated_node_ids: Array.isArray(data.applied?.updated_node_ids) ? data.applied.updated_node_ids : [],
        created_anchor_ids: Array.isArray(data.applied?.created_anchor_ids) ? data.applied.created_anchor_ids : [],
        created_shot_ids: Array.isArray(data.applied?.created_shot_ids) ? data.applied.created_shot_ids : [],
        edge_count: Number.isFinite(data.applied?.edge_count) ? data.applied.edge_count : 0,
      },
    }
  },
}
