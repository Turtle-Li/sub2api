import { mount } from '@vue/test-utils'
import { computed, ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Router } from 'vue-router'
import { videoStudio, type VideoJob } from '@/features/video-studio/api'
import { createVideoPosterCache } from '@/features/video-studio/posterCache'
import BoardTopbar from '../BoardTopbar.vue'
import StoryboardReelModal from '../StoryboardReelModal.vue'
import GroupCanvasNode from '../nodes/GroupCanvasNode.vue'
import { CANVAS_GRAPH_VERSION } from '../api'
import { clearCanvasDraftHandoff } from '../handoff'

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({ isAuthenticated: true, user: { id: 42 } }),
}))
import {
  canRemoveEdge,
  canRemoveNodes,
  computeAutoLayout,
  DEFAULT_GROUP_WIDTH,
  DEFAULT_NODE_HEIGHT,
  DEFAULT_NODE_WIDTH,
  isValidCanvasConnection,
  MAX_NODE_HEIGHT,
  MAX_NODE_WIDTH,
  MAX_REFERENCE_EDGES,
  MIN_NODE_HEIGHT,
  MIN_NODE_WIDTH,
  resolveNextMediaRole,
  sanitizeDocument,
  sanitizeNode,
} from '../document'
import { buildStoryboardChain, hasInFlightBoardVideoJobs } from '../screenModel'
import type {
  CanvasAttempt,
  CanvasDocument,
  CanvasImageLocator,
  CanvasNodeColor,
  CanvasNodeDoc,
  CreativeCanvas,
} from '../types'
import { useCanvasDocOps } from '../useCanvasDocOps'
import { useCanvasHandoff } from '../useCanvasHandoff'

const uid = (n: number) => `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`
const imgLocator = (n: number): CanvasImageLocator => ({
  route: 0,
  batchId: `batch_${n}`,
  itemId: `item_${n}`,
  index: 0,
})
const makeJob = (id: string, status: VideoJob['status'] = 'completed'): VideoJob => ({
  id,
  model: 'kling-video-v3',
  status,
  seconds: 5,
  size: '1280x720',
  created_at: '2026-11-22T06:00:00Z',
})

function makeBoard(doc: CanvasDocument, overrides: Partial<CreativeCanvas> = {}): CreativeCanvas {
  return {
    id: uid(900),
    title: '测试画布',
    revision: 3,
    updated_at: '2026-11-22T06:32:00Z',
    document: doc,
    assets: {},
    attempts: [],
    ...overrides,
  }
}

it('requests each reel shot once on open or navigation and aborts the active read on close', async () => {
  const shots = [1, 2].map(n => ({ shotNumber: n, nodeId: uid(n), nodeTitle: `Shot ${n}`, prompt: '', takeLabel: 'A', job: makeJob(uid(10 + n)) }))
  const content = vi.spyOn(videoStudio, 'content').mockRejectedValue(new Error('offline fixture'))
  const wrapper = mount(StoryboardReelModal, {
    props: { open: false, shots, initialNodeId: shots[1].nodeId, posterCache: createVideoPosterCache() },
    global: { stubs: { teleport: true } },
  })
  try {
    expect(content).not.toHaveBeenCalled()
    await wrapper.setProps({ open: true })
    expect(content.mock.calls.map(([id]) => id)).toEqual([shots[1].job.id])
    await wrapper.get('[role="tab"]').trigger('click')
    expect(content.mock.calls.map(([id]) => id)).toEqual([shots[1].job.id, shots[0].job.id])
    expect(content.mock.calls[0][1]?.aborted).toBe(true)
    await wrapper.setProps({ open: false })
    expect(content.mock.calls[1][1]?.aborted).toBe(true)
    expect(content).toHaveBeenCalledTimes(2)
  } finally {
    wrapper.unmount()
    content.mockRestore()
  }
})

describe('creative-canvas extensions: multi-input edge roles & lock protection', () => {
  it('keeps the unpinned text ancestors of a submitted draft, but stops the lock at a pinned take', () => {
    const [root, middle, parent, child] = [1, 2, 3, 4].map(uid)
    const doc: CanvasDocument = {
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [root, middle, parent, child].map(id => ({ id, kind: 'video-draft', x: 0, y: 0 })),
      edges: [{ source: root, target: middle }, { source: middle, target: parent }, { source: parent, target: child }],
    }
    const bound = [{ node_id: child }]
    expect(canRemoveNodes(doc, [middle], bound).ok).toBe(false)
    expect(canRemoveNodes(doc, [middle, child], bound).ok).toBe(true)
    const pinned = { ...doc, edges: [...doc.edges.slice(0, 2), { source: parent, target: child, take_id: uid(8) }] }
    expect(canRemoveNodes(pinned, [middle], bound).ok).toBe(true)
    expect(canRemoveNodes(pinned, [parent], bound).ok).toBe(false)
  })

  it('supports first_frame + last_frame, enforces up to 10 references, and forbids mixing frames with references', () => {
    const draftId = uid(100)
    const imgIds = Array.from({ length: 12 }, (_, i) => uid(i + 1))
    const baseNodes: CanvasNodeDoc[] = [
      ...imgIds.map((id, i) => ({ id, kind: 'image' as const, x: i * 40, y: 0, image: imgLocator(i + 1) })),
      { id: draftId, kind: 'video-draft', x: 500, y: 0, title: '主分镜' },
    ]
    const emptyDoc: CanvasDocument = { viewport: { x: 0, y: 0, zoom: 1 }, nodes: baseNodes, edges: [] }

    // First auto role -> implicit first_frame, second -> last_frame, third -> rejected
    expect(resolveNextMediaRole(emptyDoc, imgIds[0]!, draftId)).toEqual({ valid: true })
    const docWithFirst: CanvasDocument = {
      ...emptyDoc,
      edges: [{ source: imgIds[0]!, target: draftId, role: 'first_frame' }],
    }
    expect(resolveNextMediaRole(docWithFirst, imgIds[1]!, draftId)).toEqual({ valid: true, role: 'last_frame' })
    expect(isValidCanvasConnection(docWithFirst, imgIds[1]!, draftId, undefined, 'first_frame')).toBe(false)
    expect(isValidCanvasConnection(docWithFirst, imgIds[1]!, draftId, undefined, 'reference')).toBe(false)

    const docWithFirstLast: CanvasDocument = {
      ...emptyDoc,
      edges: [
        { source: imgIds[0]!, target: draftId, role: 'first_frame' },
        { source: imgIds[1]!, target: draftId, role: 'last_frame' },
      ],
    }
    expect(resolveNextMediaRole(docWithFirstLast, imgIds[2]!, draftId)).toEqual({ valid: false })
    expect(isValidCanvasConnection(docWithFirstLast, imgIds[2]!, draftId, undefined, 'last_frame')).toBe(false)
    expect(isValidCanvasConnection(docWithFirstLast, imgIds[2]!, draftId, undefined, 'reference')).toBe(false)

    // Up to MAX_REFERENCE_EDGES (10) references allowed, 11th rejected, mixing with first/last frame rejected
    const tenRefEdges = imgIds.slice(0, MAX_REFERENCE_EDGES).map(source => ({
      source,
      target: draftId,
      role: 'reference' as const,
    }))
    const docWithNineRefs: CanvasDocument = { ...emptyDoc, edges: tenRefEdges.slice(0, 9) }
    expect(isValidCanvasConnection(docWithNineRefs, imgIds[9]!, draftId, undefined, 'reference')).toBe(true)
    expect(isValidCanvasConnection(docWithNineRefs, imgIds[9]!, draftId, undefined, 'first_frame')).toBe(false)
    expect(isValidCanvasConnection(docWithNineRefs, imgIds[9]!, draftId, undefined, 'last_frame')).toBe(false)
    expect(resolveNextMediaRole(docWithNineRefs, imgIds[9]!, draftId)).toEqual({ valid: true, role: 'reference' })

    const docWithTenRefs: CanvasDocument = { ...emptyDoc, edges: tenRefEdges }
    expect(isValidCanvasConnection(docWithTenRefs, imgIds[10]!, draftId, undefined, 'reference')).toBe(false)
    expect(resolveNextMediaRole(docWithTenRefs, imgIds[10]!, draftId)).toEqual({ valid: false })

    // sanitizeDocument drops 11th reference & mixed frame edges
    const sanitized = sanitizeDocument({
      viewport: emptyDoc.viewport,
      nodes: baseNodes,
      edges: [
        ...tenRefEdges,
        { source: imgIds[10]!, target: draftId, role: 'reference' },
        { source: imgIds[11]!, target: draftId, role: 'first_frame' },
      ],
    })
    expect(sanitized.edges).toHaveLength(MAX_REFERENCE_EDGES)
    expect(sanitized.edges.every(e => e.role === 'reference')).toBe(true)
  })

  it('protects bound draft media edges from removal while allowing unbound media and note edges', () => {
    const imgId = uid(1)
    const noteId = uid(2)
    const draftId = uid(3)
    const doc: CanvasDocument = {
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [
        { id: imgId, kind: 'image', x: 0, y: 0, image: imgLocator(1) },
        { id: noteId, kind: 'note', x: 0, y: 200, title: '便签' },
        { id: draftId, kind: 'video-draft', x: 400, y: 0, title: '镜头 1' },
      ],
      edges: [
        { source: imgId, target: draftId, role: 'first_frame' },
        { source: noteId, target: draftId },
      ],
    }
    const attempts: CanvasAttempt[] = [
      { node_id: draftId, request_id: uid(50), created_at: '2026-11-22T06:00:00Z', job: makeJob(uid(50)) },
    ]

    expect(canRemoveEdge(doc, imgId, draftId, [])).toEqual({ ok: true })
    const blocked = canRemoveEdge(doc, imgId, draftId, attempts)
    expect(blocked.ok).toBe(false)
    expect(blocked.reason).toContain('已有提交记录')
    // Note edge remains removable even when draft has attempts
    expect(canRemoveEdge(doc, noteId, draftId, attempts)).toEqual({ ok: true })
  })

  it('locks upstream direct and inherited source nodes when a remaining bound draft depends on them, while allowing co-deletion', () => {
    const imgId = uid(11)
    const midDraftId = uid(12)
    const boundDraftId = uid(13)
    const freeNoteId = uid(14)
    const doc: CanvasDocument = {
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [
        { id: imgId, kind: 'image', x: 0, y: 0, title: '主原图', image: imgLocator(1) },
        { id: midDraftId, kind: 'video-draft', x: 320, y: 0, title: '中间草稿' },
        { id: boundDraftId, kind: 'video-draft', x: 640, y: 0, title: '已提交镜头' },
        { id: freeNoteId, kind: 'note', x: 0, y: 240, title: '自由便签' },
      ],
      edges: [
        { source: imgId, target: midDraftId },
        { source: midDraftId, target: boundDraftId },
        { source: freeNoteId, target: boundDraftId },
      ],
    }
    const attempts: CanvasAttempt[] = [
      { node_id: boundDraftId, request_id: uid(60), created_at: '2026-11-22T06:00:00Z', job: makeJob(uid(60)) },
    ]

    // Deleting upstream image or intermediate draft while boundDraft remains is blocked
    expect(canRemoveNodes(doc, [imgId], attempts).ok).toBe(false)
    expect(canRemoveNodes(doc, [midDraftId], attempts).ok).toBe(false)
    // Deleting intermediate draft's incoming media edge is also blocked because boundDraft inherits imgId through it
    expect(canRemoveEdge(doc, imgId, midDraftId, attempts).ok).toBe(false)
    // Deleting a note connected to boundDraft is allowed
    expect(canRemoveNodes(doc, [freeNoteId], attempts)).toEqual({ ok: true })
    // Co-deleting upstream and boundDraft together is allowed
    expect(canRemoveNodes(doc, [imgId, midDraftId, boundDraftId], attempts)).toEqual({ ok: true })
    expect(canRemoveNodes(doc, [boundDraftId], attempts)).toEqual({ ok: true })

    // useCanvasDocOps.removeNode / removeNodes enforce canRemoveNodes before mutating doc
    const docRef = ref<CanvasDocument>(doc)
    const boardRef = ref<CreativeCanvas | null>(makeBoard(doc, { attempts }))
    const commit = vi.fn()
    const ops = useCanvasDocOps(boardRef, docRef, commit)
    const blockedRes = ops.removeNode(imgId)
    expect(blockedRes.ok).toBe(false)
    expect(docRef.value.nodes.some(n => n.id === imgId)).toBe(true)
    expect(commit).not.toHaveBeenCalled()
  })
})

describe('creative-canvas extensions: group node, style bounds, duplicateNodes, alignNodes, computeAutoLayout', () => {
  it('adds group node, clamps width/height bounds, whitelists color, and strips prompt on group', () => {
    const docRef = ref<CanvasDocument>({ viewport: { x: 0, y: 0, zoom: 1 }, nodes: [], edges: [] })
    const boardRef = ref<CreativeCanvas | null>(makeBoard(docRef.value))
    const commit = vi.fn()
    const ops = useCanvasDocOps(boardRef, docRef, commit)

    const groupId = ops.addGroup({ x: 100, y: 120 }, 'violet')
    expect(groupId).toBeTruthy()
    const created = docRef.value.nodes.find(n => n.id === groupId)!
    expect(created).toMatchObject({
      kind: 'group',
      x: 100,
      y: 120,
      width: DEFAULT_GROUP_WIDTH,
      height: DEFAULT_NODE_HEIGHT.group,
      color: 'violet',
    })
    expect(created.prompt).toBeUndefined()

    // Bounds clamping on updateNodeStyle
    ops.updateNodeStyle(groupId!, { width: 20, height: 99999, color: 'amber' })
    let updated = docRef.value.nodes.find(n => n.id === groupId)!
    expect(updated.width).toBe(MIN_NODE_WIDTH)
    expect(updated.height).toBe(MAX_NODE_HEIGHT)
    expect(updated.color).toBe('amber')

    ops.updateNodeStyle(groupId!, { width: 8888, height: 10, color: '' })
    updated = docRef.value.nodes.find(n => n.id === groupId)!
    expect(updated.width).toBe(MAX_NODE_WIDTH)
    expect(updated.height).toBe(MIN_NODE_HEIGHT)
    expect(updated.color).toBeUndefined()

    // Invalid color ignored; sanitizeNode strips prompt on group and ignores style on image
    ops.updateNodeStyle(groupId!, { color: 'neon-pink' as CanvasNodeColor })
    expect(docRef.value.nodes.find(n => n.id === groupId)!.color).toBeUndefined()
    const cleanGroup = sanitizeNode({ id: uid(77), kind: 'group', x: 0, y: 0, prompt: 'forbidden', width: 50, height: 5000 })
    expect(cleanGroup?.prompt).toBeUndefined()
    expect(cleanGroup?.width).toBe(MIN_NODE_WIDTH)
    expect(cleanGroup?.height).toBe(MAX_NODE_HEIGHT)
    const cleanImg = sanitizeNode({ id: uid(78), kind: 'image', x: 0, y: 0, width: 600, color: 'teal' })
    expect(cleanImg?.width).toBeUndefined()
    expect(cleanImg?.color).toBeUndefined()
  })

  it('duplicates selected nodes with internal edges while stripping pinned_id and take_id, aligns nodes, and computes auto layout with groups', () => {
    const gId = uid(10)
    const n1 = uid(11)
    const n2 = uid(12)
    const n3 = uid(13)
    const initialDoc: CanvasDocument = {
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [
        { id: gId, kind: 'group', x: 0, y: 0, width: 700, height: 500, title: '第一章', color: 'teal' },
        { id: n1, kind: 'image', x: 300, y: 200, title: '原图 A', image: imgLocator(1) },
        { id: n2, kind: 'video-draft', x: 50, y: 80, title: '分镜 1', pinned_id: uid(99) },
        { id: n3, kind: 'note', x: 450, y: 320, title: '备注' },
      ],
      edges: [{ source: n1, target: n2, role: 'first_frame' }],
    }
    const docRef = ref<CanvasDocument>(initialDoc)
    const boardRef = ref<CreativeCanvas | null>(makeBoard(initialDoc))
    const commit = vi.fn()
    const ops = useCanvasDocOps(boardRef, docRef, commit)

    // Duplicate n1 + n2: copies offset by +48, preserves internal edge, drops pinned_id
    const copiedIds = ops.duplicateNodes([n1, n2])
    expect(copiedIds).toHaveLength(2)
    const copyDraft = docRef.value.nodes.find(n => n.id === copiedIds[1])!
    expect(copyDraft.title).toBe('分镜 1 副本')
    expect(copyDraft.x).toBe(98)
    expect(copyDraft.y).toBe(128)
    expect(copyDraft.pinned_id).toBeUndefined()
    expect(docRef.value.edges.some(e => e.source === copiedIds[0] && e.target === copiedIds[1] && e.role === 'first_frame')).toBe(true)

    // Align nodes: left, top, distribute-h, distribute-v
    ops.alignNodes([n1, n2, n3], 'left')
    expect(docRef.value.nodes.find(n => n.id === n1)!.x).toBe(50)
    expect(docRef.value.nodes.find(n => n.id === n3)!.x).toBe(50)

    ops.alignNodes([n1, n2, n3], 'top')
    expect(docRef.value.nodes.find(n => n.id === n1)!.y).toBe(80)
    expect(docRef.value.nodes.find(n => n.id === n3)!.y).toBe(80)

    ops.alignNodes([n1, n2], 'distribute-h')
    const afterH1 = docRef.value.nodes.find(n => n.id === n1)!
    const afterH2 = docRef.value.nodes.find(n => n.id === n2)!
    expect(Math.abs(afterH2.x - afterH1.x)).toBe(DEFAULT_NODE_WIDTH + 64)

    // computeAutoLayout places dependency n1 (col 0) before n2 (col 1) and wraps group around its members
    const laidOut = computeAutoLayout(initialDoc)
    const ln1 = laidOut.nodes.find(n => n.id === n1)!
    const ln2 = laidOut.nodes.find(n => n.id === n2)!
    const lGrp = laidOut.nodes.find(n => n.id === gId)!
    expect(ln1.x).toBeLessThan(ln2.x)
    expect(lGrp.x).toBeLessThanOrEqual(ln1.x)
    expect(lGrp.x + (lGrp.width ?? 0)).toBeGreaterThanOrEqual(ln2.x + DEFAULT_NODE_WIDTH)
  })
})

describe('creative-canvas extensions: buildStoryboardChain & hasInFlightBoardVideoJobs', () => {
  it('orders playable completed shots topologically along media edges and skips pending/unavailable nodes', () => {
    const vidRoot = uid(201)
    const draft1 = uid(202)
    const draftPending = uid(203)
    const draft2 = uid(204)
    const req1a = uid(301)
    const req1b = uid(302)
    const reqPending = uid(303)
    const req2 = uid(304)

    const doc: CanvasDocument = {
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [
        // Deliberately out of topological order in array
        { id: draft2, kind: 'video-draft', x: 900, y: 0, title: '第三镜', prompt: '镜头三' },
        { id: draftPending, kind: 'video-draft', x: 600, y: 0, title: '渲染中镜头' },
        { id: draft1, kind: 'video-draft', x: 300, y: 0, title: '第二镜', pinned_id: req1a },
        { id: vidRoot, kind: 'video', x: 0, y: 0, title: '导入开场', video_id: uid(401) },
      ],
      edges: [
        { source: vidRoot, target: draft1 },
        { source: draft1, target: draftPending, take_id: req1a },
        { source: draftPending, target: draft2 },
      ],
    }

    const attempts: CanvasAttempt[] = [
      { node_id: draft1, request_id: req1a, created_at: '2026-11-22T06:00:00Z', job: makeJob(req1a, 'completed') },
      { node_id: draft1, request_id: req1b, created_at: '2026-11-22T06:05:00Z', job: makeJob(req1b, 'completed') },
      { node_id: draftPending, request_id: reqPending, created_at: '2026-11-22T06:10:00Z', job: makeJob(reqPending, 'running') },
      { node_id: draft2, request_id: req2, created_at: '2026-11-22T06:15:00Z', job: makeJob(req2, 'completed') },
    ]
    const assets = {
      [vidRoot]: { available: true, job: makeJob(uid(401), 'completed') },
    }

    const shots = buildStoryboardChain(doc, attempts, assets)
    expect(shots.map(s => s.nodeId)).toEqual([vidRoot, draft1, draft2])
    expect(shots.map(s => s.shotNumber)).toEqual([1, 2, 3])
    expect(shots[0]!.takeLabel).toBe('导入成片')
    expect(shots[1]!.job.id).toBe(req1a)
    expect(shots[1]!.takeLabel).toBe('v1 · 已固定')
    expect(shots[2]!.job.id).toBe(req2)
  })

  it('excludes parallel A/B branches off the same image from storyboard reel and requires at least 2 sequential shots', () => {
    const imgRoot = uid(250)
    const branchA = uid(251)
    const branchB = uid(252)
    const reqA = uid(351)
    const reqB = uid(352)

    const parallelDoc: CanvasDocument = {
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [
        { id: imgRoot, kind: 'image', x: 0, y: 0, title: '原图', image: imgLocator(1) },
        { id: branchA, kind: 'video-draft', x: 320, y: 0, title: '分支 A' },
        { id: branchB, kind: 'video-draft', x: 320, y: 240, title: '分支 B' },
      ],
      edges: [
        { source: imgRoot, target: branchA },
        { source: imgRoot, target: branchB },
      ],
    }
    const parallelAttempts: CanvasAttempt[] = [
      { node_id: branchA, request_id: reqA, created_at: '2026-11-22T06:00:00Z', job: makeJob(reqA, 'completed') },
      { node_id: branchB, request_id: reqB, created_at: '2026-11-22T06:05:00Z', job: makeJob(reqB, 'completed') },
    ]
    expect(buildStoryboardChain(parallelDoc, parallelAttempts, {})).toEqual([])
  })

  it('detects in-flight video jobs on available assets and attempts while ignoring unavailable or terminal ones', () => {
    const emptyDoc: CanvasDocument = { viewport: { x: 0, y: 0, zoom: 1 }, nodes: [], edges: [] }
    expect(hasInFlightBoardVideoJobs(null)).toBe(false)
    expect(
      hasInFlightBoardVideoJobs(
        makeBoard(emptyDoc, {
          assets: { [uid(1)]: { available: true, job: makeJob(uid(2), 'completed') } },
          attempts: [{ node_id: uid(3), request_id: uid(4), created_at: '2026-11-22T06:00:00Z', job: makeJob(uid(4), 'failed') }],
        }),
      ),
    ).toBe(false)
    expect(
      hasInFlightBoardVideoJobs(
        makeBoard(emptyDoc, {
          assets: { [uid(1)]: { available: false, job: makeJob(uid(2), 'running') } },
          attempts: [{ node_id: uid(3), request_id: uid(4), created_at: '2026-11-22T06:00:00Z', unavailable: true, job: makeJob(uid(4), 'queued') }],
        }),
      ),
    ).toBe(false)
    expect(
      hasInFlightBoardVideoJobs(
        makeBoard(emptyDoc, {
          assets: { [uid(1)]: { available: true, job: makeJob(uid(2), 'submitting') } },
        }),
      ),
    ).toBe(true)
    expect(
      hasInFlightBoardVideoJobs(
        makeBoard(emptyDoc, {
          attempts: [{ node_id: uid(3), request_id: uid(4), created_at: '2026-11-22T06:00:00Z', job: makeJob(uid(4), 'running') }],
        }),
      ),
    ).toBe(true)
  })
})

describe('creative-canvas extensions: useCanvasHandoff multi-input validation', () => {
  afterEach(() => {
    clearCanvasDraftHandoff(42)
    localStorage.clear()
    sessionStorage.clear()
  })

  it('fails closed on drafts with last_frame or reference edges even when server reports available, while allowing single-source drafts', async () => {
    localStorage.setItem('auth_user', JSON.stringify({ id: 42 }))
    localStorage.setItem('auth_token', 'test-session')
    const firstId = uid(501)
    const lastId = uid(502)
    const refId = uid(503)
    const draftFrameId = uid(504)
    const draftRefId = uid(505)
    const draftSingleId = uid(506)

    const doc: CanvasDocument = {
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [
        { id: firstId, kind: 'image', x: 0, y: 0, image: imgLocator(1) },
        { id: lastId, kind: 'image', x: 0, y: 120, image: imgLocator(2) },
        { id: refId, kind: 'image', x: 0, y: 240, image: imgLocator(3) },
        { id: draftFrameId, kind: 'video-draft', x: 320, y: 0, title: '首尾帧分镜' },
        { id: draftRefId, kind: 'video-draft', x: 320, y: 240, title: '参考图分镜' },
        { id: draftSingleId, kind: 'video-draft', x: 320, y: 480, title: '单来源分镜' },
      ],
      edges: [
        { source: firstId, target: draftFrameId, role: 'first_frame' },
        { source: lastId, target: draftFrameId, role: 'last_frame' },
        { source: refId, target: draftRefId, role: 'reference' },
        { source: firstId, target: draftSingleId, role: 'first_frame' },
      ],
    }

    const push = vi.fn().mockResolvedValue(undefined)
    const router = { push } as unknown as Router
    const errorRef = ref('')
    const boardRef = ref<CreativeCanvas | null>(
      makeBoard(doc, {
        assets: {
          [firstId]: { available: true },
          [lastId]: { available: true },
          [refId]: { available: true },
        },
        inputs: {
          [draftFrameId]: {
            image: imgLocator(1),
            available: true,
            last_frame: { image: imgLocator(2), available: true },
          },
          [draftRefId]: {
            available: true,
            references: [{ image: imgLocator(3), available: true }],
          },
          [draftSingleId]: {
            image: imgLocator(1),
            available: true,
          },
        },
      }),
    )
    const handoff = useCanvasHandoff({
      board: boardRef,
      doc: ref(doc),
      dirty: computed(() => false),
      conflict: ref(false),
      error: errorRef,
      currentUserId: () => 42,
      save: vi.fn().mockResolvedValue(true),
      router,
    })

    // Multi-role last_frame draft is blocked fail-closed (never silently downgraded)
    await handoff.toStudio(draftFrameId)
    expect(errorRef.value).toContain('尾帧')
    expect(push).not.toHaveBeenCalled()

    // Reference-only draft is blocked fail-closed (never silently downgraded to text-only)
    errorRef.value = ''
    await handoff.toStudio(draftRefId)
    expect(errorRef.value).toContain('参考图')
    expect(push).not.toHaveBeenCalled()

    // Single primary-source draft still succeeds cleanly
    errorRef.value = ''
    await handoff.toStudio(draftSingleId)
    expect(errorRef.value).toBe('')
    expect(push).toHaveBeenCalledWith({
      path: '/video-studio',
      query: { canvas: boardRef.value!.id, node: draftSingleId },
    })

    // Bound legacy multi-role draft guides user to duplicate node instead of hitting a dead end
    push.mockClear()
    errorRef.value = ''
    boardRef.value = makeBoard(doc, {
      assets: {
        [firstId]: { available: true },
        [lastId]: { available: true },
      },
      attempts: [
        { node_id: draftFrameId, request_id: uid(599), created_at: '2026-11-22T06:00:00Z', job: makeJob(uid(599)) },
      ],
      inputs: {
        [draftFrameId]: {
          image: imgLocator(1),
          available: true,
          last_frame: { image: imgLocator(2), available: true },
        },
      },
    })
    await handoff.toStudio(draftFrameId)
    expect(errorRef.value).toContain('复制节点')
    expect(push).not.toHaveBeenCalled()
  })
})

describe('creative-canvas extensions: v4 protocol & GroupCanvasNode resize commitEdit', () => {
  it('uses graph_version 4 and commits resize on pointerup for Undo history', async () => {
    expect(CANVAS_GRAPH_VERSION).toBe(4)
    const node: CanvasNodeDoc = { id: uid(701), kind: 'group', x: 0, y: 0, width: 420, height: 300, title: '区域标注' }
    const w = mount(GroupCanvasNode, {
      props: { node, selected: true, zoom: 1 },
      attachTo: document.body,
    })

    const handle = w.get('button.cc-resize-handle')
    await handle.trigger('pointerdown', { clientX: 100, clientY: 100 })
    window.dispatchEvent(new MouseEvent('pointermove', { clientX: 180, clientY: 160 }))
    window.dispatchEvent(new MouseEvent('pointerup', { clientX: 180, clientY: 160 }))

    const styleEvents = w.emitted('updateStyle') ?? []
    expect(styleEvents.length).toBeGreaterThanOrEqual(2)
    expect(styleEvents[styleEvents.length - 1]).toEqual([node.id, { width: 500, height: 360 }, false])
    expect(w.emitted('commitEdit')).toHaveLength(1)
    w.unmount()
  })
})

describe('creative-canvas extensions: BoardTopbar new actions & completedShotCount', () => {
  const sampleDoc: CanvasDocument = { viewport: { x: 0, y: 0, zoom: 1 }, nodes: [], edges: [] }
  const sampleBoard = makeBoard(sampleDoc)

  function mountTopbar(completedShotCount?: number) {
    return mount(BoardTopbar, {
      attachTo: document.body,
      props: {
        boards: [{ id: sampleBoard.id, title: sampleBoard.title, revision: sampleBoard.revision, updated_at: sampleBoard.updated_at }],
        board: sampleBoard,
        title: sampleBoard.title,
        dirty: false,
        busy: false,
        saving: false,
        conflict: false,
        saveErrorKind: null,
        lastSavedAt: sampleBoard.updated_at,
        hasSavedInSession: true,
        canUndo: false,
        canRedo: false,
        canCreateDraft: false,
        canCompare: false,
        completedShotCount,
      },
    })
  }

  it('hides export button when completedShotCount is 0, shows count badge when > 1, and emits openExportDrawer, addGroup, autoLayout, and openReel', async () => {
    const w0 = mountTopbar(0)
    expect(w0.find('button.cc-export-trigger').exists()).toBe(false)
    w0.unmount()

    const w1 = mountTopbar(1)
    const exp1 = w1.get('button.cc-export-trigger')
    expect(exp1.find('.cc-boards-count').exists()).toBe(false)
    w1.unmount()

    const w3 = mountTopbar(3)
    const exp3 = w3.get('button.cc-export-trigger')
    expect(exp3.get('.cc-boards-count').text()).toBe('3')
    await exp3.trigger('click')
    expect(w3.emitted('openExportDrawer')).toHaveLength(1)

    await w3.get('button[aria-label="更多画布操作"]').trigger('click')
    const menu = w3.get('[role="menu"][aria-label="更多画布操作菜单"]')
    const findItem = (text: string) => menu.findAll('button[role="menuitem"]').find(b => b.text().includes(text))

    await findItem('新建区域标注')!.trigger('click')
    expect(w3.emitted('addGroup')).toHaveLength(1)

    await w3.get('button[aria-label="更多画布操作"]').trigger('click')
    const menu2 = w3.get('[role="menu"][aria-label="更多画布操作菜单"]')
    await menu2.findAll('button[role="menuitem"]').find(b => b.text().includes('一键整理布局'))!.trigger('click')
    expect(w3.emitted('autoLayout')).toHaveLength(1)

    await w3.get('button[aria-label="更多画布操作"]').trigger('click')
    const menu3 = w3.get('[role="menu"][aria-label="更多画布操作菜单"]')
    await menu3.findAll('button[role="menuitem"]').find(b => b.text().includes('串片连播 (3 镜)'))!.trigger('click')
    expect(w3.emitted('openReel')).toHaveLength(1)

    w3.unmount()
  })
})
