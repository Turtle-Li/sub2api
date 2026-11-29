import { ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { VideoJob } from '@/features/video-studio/api'
import { CanvasTooLargeError, cleanCanvasTitle, creativeCanvasApi } from '../api'
import { CANVAS_BODY_LIMIT_BYTES, sanitizeDocument } from '../document'
import { activeTakeFromList, buildTakesForDraft } from '../screenModel'
import type { CanvasAttempt, CanvasDocument, CanvasNodeDoc, CreativeCanvas } from '../types'
import { resolveContinuationTake, resolveDraftTakes } from '../upstreamAdapter'
import { useCanvasDocOps } from '../useCanvasDocOps'

const apiMocks = vi.hoisted(() => ({ put: vi.fn(), post: vi.fn() }))
vi.mock('@/api/client', () => ({ default: apiMocks }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ isAuthenticated: true, user: { id: 7 } }) }))

const uid = (n: number) => `20000000-0000-4000-8000-${String(n).padStart(12, '0')}`
const draft: CanvasNodeDoc = { id: uid(1), kind: 'video-draft', x: 0, y: 0, title: '第一镜' }

function attempt(n: number, second: number, status?: VideoJob['status'], unavailable = false): CanvasAttempt {
  const created_at = second === 1 ? '2026-07-01T10:00:01Z' : `2026-07-01T10:00:0${second}.5Z`
  return {
    node_id: draft.id,
    request_id: uid(n),
    created_at,
    ...(unavailable ? { unavailable: true } : {}),
    ...(status ? { job: { id: uid(n), model: 'muse-video', status, seconds: 5, size: '16:9', created_at } } : {}),
  }
}

function board(node: CanvasNodeDoc, attempts: CanvasAttempt[]): CreativeCanvas {
  return {
    id: uid(99),
    title: '画布',
    revision: 3,
    updated_at: '',
    document: { viewport: { x: 0, y: 0, zoom: 1 }, nodes: [node], edges: [] },
    assets: {},
    attempts,
  }
}

/** Every surface that names the current take must agree: display tag, top bar, new draft edge and title. */
function surfaces(node: CanvasNodeDoc, attempts: CanvasAttempt[]) {
  const shown = activeTakeFromList(buildTakesForDraft(node, attempts))
  const continued = resolveContinuationTake(node, attempts)
  const topbar = continued ? `+ v${continued.takeNumber} 尾帧续镜` : '+ 沿用素材续镜'
  const boardRef = ref<CreativeCanvas | null>(board(node, attempts))
  const docRef = ref<CanvasDocument>(boardRef.value!.document)
  const ops = useCanvasDocOps(boardRef, docRef, () => {})
  const created = ops.newDraft(node.id)
  const child = docRef.value.nodes.find(n => n.id === created)
  const edge = docRef.value.edges.find(e => e.target === created)
  return { shown, continued, topbar, child, edge, ops, docRef }
}

describe('one current-take resolver for display, continuation and pin', () => {
  it('completed v1 with a newer running v2: everything continues from v1', () => {
    const rows = [attempt(12, 2, 'running'), attempt(11, 1, 'completed')]
    const { shown, topbar, child, edge } = surfaces(draft, rows)
    expect(buildTakesForDraft(draft, rows).map(t => [t.requestId, t.takeNumber])).toEqual([[uid(11), 1], [uid(12), 2]])
    expect(shown?.requestId).toBe(uid(11))
    expect(shown?.takeNumber).toBe(1)
    expect(topbar).toBe('+ v1 尾帧续镜')
    expect(edge?.take_id).toBe(uid(11))
    expect(child?.title).toBe('续镜 A · v1 尾帧')
  })

  it('a pinned failed take is ignored; the newest completed take is current and not marked pinned', () => {
    const rows = [attempt(11, 1, 'completed'), attempt(12, 2, 'completed'), attempt(13, 3, 'failed')]
    const pinned = { ...draft, pinned_id: uid(13) }
    const { shown, topbar, child, edge } = surfaces(pinned, rows)
    expect(shown).toMatchObject({ requestId: uid(12), takeNumber: 2, isPinned: false })
    expect(resolveDraftTakes(pinned, rows).pinnedRequestId).toBeNull()
    expect(topbar).toBe('+ v2 尾帧续镜')
    expect(edge?.take_id).toBe(uid(12))
    expect(child?.title).toBe('续镜 A · v2 尾帧')
  })

  it('failed v1 then succeeded v2 keeps chronological numbers on every surface', () => {
    const rows = [attempt(12, 2, 'completed'), attempt(11, 1, 'failed')]
    const takes = buildTakesForDraft(draft, rows)
    expect(takes.map(t => [t.requestId, t.takeNumber])).toEqual([[uid(11), 1], [uid(12), 2]])
    const { shown, topbar, child, edge } = surfaces(draft, rows)
    expect(shown).toMatchObject({ requestId: uid(12), takeNumber: 2 })
    expect(topbar).toBe('+ v2 尾帧续镜')
    expect(edge?.take_id).toBe(uid(12))
    expect(child?.title).toBe('续镜 A · v2 尾帧')
  })

  it('pin accepts only completed, available takes', () => {
    const rows = [attempt(11, 1, 'completed'), attempt(12, 2, 'running'), attempt(13, 3, 'failed'), attempt(14, 4, 'completed', true)]
    const { ops, docRef } = surfaces(draft, rows)
    const pinnedId = () => docRef.value.nodes.find(n => n.id === draft.id)?.pinned_id
    for (const rejected of [uid(12), uid(13), uid(14)]) {
      ops.pin(draft.id, rejected)
      expect(pinnedId()).toBeUndefined()
    }
    ops.pin(draft.id, uid(11))
    expect(pinnedId()).toBe(uid(11))
  })
})

describe('documents the server would reject are fixed or refused locally', () => {
  afterEach(() => {
    apiMocks.put.mockReset()
    apiMocks.post.mockReset()
  })

  it('strips the control characters the server rejects but keeps tab, newline and carriage return', () => {
    const doc = sanitizeDocument({
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [{ ...draft, title: 'a\u0000b\u0085c\u007f', prompt: 'x\ty\nz\r\u001b[0m\u009f' }],
      edges: [],
    })
    expect(doc.nodes[0]).toMatchObject({ title: 'abc', prompt: 'x\ty\nz\r[0m' })
    expect(cleanCanvasTitle(' \u0007标题\u0085 ')).toBe('标题')
  })

  it('refuses an oversized save before sending it', async () => {
    const nodes: CanvasNodeDoc[] = Array.from({ length: 160 }, (_, i) => ({
      id: uid(1000 + i),
      kind: 'note',
      x: i,
      y: 0,
      prompt: '长'.repeat(4000),
    }))
    const doc: CanvasDocument = { viewport: { x: 0, y: 0, zoom: 1 }, nodes, edges: [] }
    const err = await creativeCanvasApi.save(uid(99), { revision: 1, title: '大画布', document: doc }).catch(e => e)
    expect(err).toBeInstanceOf(CanvasTooLargeError)
    expect(err.status).toBe(413)
    expect(err.bytes).toBeGreaterThan(CANVAS_BODY_LIMIT_BYTES)
    expect(err.message).toContain('画布内容过大')
    expect(apiMocks.put).not.toHaveBeenCalled()
  })
})
