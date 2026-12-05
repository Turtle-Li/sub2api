import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from '@/stores/auth'
import type { CreativeCanvas } from '../types'

const mocks = vi.hoisted(() => ({
  list: vi.fn(),
  get: vi.fn(),
  create: vi.fn(),
  duplicate: vi.fn(),
  save: vi.fn(),
  remove: vi.fn(),
  applyStoryboard: vi.fn(),
  applyDirectorPatch: vi.fn(),
  push: vi.fn(),
}))

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: mocks.push }),
}))

vi.mock('../api', async importOriginal => {
  const actual = await importOriginal<typeof import('../api')>()
  return {
    ...actual,
    creativeCanvasApi: {
      list: mocks.list,
      get: mocks.get,
      create: mocks.create,
      duplicate: mocks.duplicate,
      save: mocks.save,
      remove: mocks.remove,
      applyStoryboard: mocks.applyStoryboard,
      applyDirectorPatch: mocks.applyDirectorPatch,
    },
  }
})

import { useCanvasEditor } from '../useCanvasEditor'
import {
  acknowledgeCanvasBatchQueueEntry,
  readCanvasBatchQueue,
  writeCanvasBatchQueue,
} from '../handoff'
import { createCanvasUuid } from '../document'

const BOARD_A = '11111111-1111-4111-8111-111111111111'
const BOARD_B = '22222222-2222-4222-8222-222222222222'
const GROUP_ID = '33333333-3333-4333-8333-333333333333'
const SHOT_ID = '44444444-4444-4444-8444-444444444444'

function makeBoard(id: string, title: string, rev = 1): CreativeCanvas {
  return {
    id,
    title,
    revision: rev,
    updated_at: '2026-12-04T09:00:00Z',
    document: { viewport: { x: 0, y: 0, zoom: 1 }, nodes: [], edges: [] },
    assets: {},
    attempts: [],
  }
}

describe('useCanvasEditor.applyStoryboard race & edit preservation', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    const auth = useAuthStore()
    auth.user = { id: 42 } as unknown as typeof auth.user
    auth.token = 'jwt-token'
    localStorage.setItem('auth_token', 'jwt-token')
    localStorage.setItem('auth_user', JSON.stringify({ id: 42 }))
    mocks.list.mockResolvedValue([])
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('ignores stale storyboard response from board A after switching to board B', async () => {
    const boardA = makeBoard(BOARD_A, '画布 A', 1)
    const boardB = makeBoard(BOARD_B, '画布 B', 5)
    mocks.get.mockResolvedValueOnce(boardA).mockResolvedValueOnce(boardB)

    let resolvePost!: (val: unknown) => void
    mocks.applyStoryboard.mockImplementationOnce(
      () =>
        new Promise(resolve => {
          resolvePost = resolve
        }),
    )

    const editor = useCanvasEditor()
    await editor.open(BOARD_A)
    expect(editor.board.value?.id).toBe(BOARD_A)

    const applyPromise = editor.applyStoryboard(b => ({
      revision: b.revision,
      graph_version: 3,
      title: '分镜组',
      shots: [{ title: '镜 1', prompt: '推镜头', continuity: 'root' }],
    }))

    // Switch to board B while A's POST is still in flight
    await editor.open(BOARD_B)
    expect(editor.board.value?.id).toBe(BOARD_B)

    resolvePost({
      canvas: {
        ...boardA,
        revision: 2,
        document: {
          viewport: { x: 0, y: 0, zoom: 1 },
          nodes: [{ id: SHOT_ID, kind: 'video-draft', x: 80, y: 80, title: '镜 1', prompt: '推镜头' }],
          edges: [],
        },
      },
      created: { group_id: GROUP_ID, anchor_node_ids: [], shot_node_ids: [SHOT_ID], edge_count: 0 },
    })

    const outcome = await applyPromise
    expect(outcome.ok).toBe(false)
    expect(editor.board.value?.id).toBe(BOARD_B)
    expect(editor.title.value).toBe('画布 B')
    expect(editor.doc.value.nodes).toHaveLength(0)
  })

  it('preserves title edits made while POST /storyboard is in flight and merges newly created nodes', async () => {
    const boardA = makeBoard(BOARD_A, '原标题 A', 1)
    mocks.get.mockResolvedValueOnce(boardA)

    let resolvePost!: (val: unknown) => void
    mocks.applyStoryboard.mockImplementationOnce(
      () =>
        new Promise(resolve => {
          resolvePost = resolve
        }),
    )
    // Follow-up autosave after merge
    mocks.save.mockResolvedValue({
      ...boardA,
      revision: 3,
      title: '请求期间修改的新标题',
    })

    const editor = useCanvasEditor()
    await editor.open(BOARD_A)

    const applyPromise = editor.applyStoryboard(b => ({
      revision: b.revision,
      graph_version: 3,
      title: '新分镜组',
      shots: [{ title: '镜 1', prompt: '推镜头', continuity: 'root' }],
    }))

    // User edits board title while storyboard POST is still in flight
    editor.rename('请求期间修改的新标题')

    resolvePost({
      canvas: {
        ...boardA,
        revision: 2,
        document: {
          viewport: { x: 0, y: 0, zoom: 1 },
          nodes: [
            { id: GROUP_ID, kind: 'group', x: 44, y: 24, width: 400, height: 500, title: '新分镜组', color: 'teal' },
            { id: SHOT_ID, kind: 'video-draft', x: 80, y: 80, title: '镜 1', prompt: '推镜头' },
          ],
          edges: [],
        },
      },
      created: { group_id: GROUP_ID, anchor_node_ids: [], shot_node_ids: [SHOT_ID], edge_count: 0 },
    })

    const outcome = await applyPromise
    expect(outcome.ok).toBe(true)
    expect(editor.title.value).toBe('请求期间修改的新标题')
    expect(editor.doc.value.nodes.map(n => n.id)).toEqual([GROUP_ID, SHOT_ID])
    expect(editor.board.value?.revision).toBe(2)
  })

  it('routes 409 conflict and 500 unconfirmed responses into editor recovery states', async () => {
    const boardA = makeBoard(BOARD_A, '画布 A', 1)
    mocks.get.mockResolvedValue(boardA)

    const editor = useCanvasEditor()
    await editor.open(BOARD_A)

    mocks.applyStoryboard.mockRejectedValueOnce({ status: 409, message: '画布已变化' })
    const res409 = await editor.applyStoryboard(b => ({
      revision: b.revision,
      graph_version: 3,
      title: '冲突测试',
      shots: [{ title: '镜 1', prompt: '推镜头', continuity: 'root' }],
    }))
    expect(res409.ok).toBe(false)
    expect(editor.conflict.value).toBe(true)

    await editor.open(BOARD_A)
    mocks.applyStoryboard.mockRejectedValueOnce({ status: 503, message: 'Service Unavailable' })
    const res503 = await editor.applyStoryboard(b => ({
      revision: b.revision,
      graph_version: 3,
      title: '超时测试',
      shots: [{ title: '镜 1', prompt: '推镜头', continuity: 'root' }],
    }))
    expect(res503.ok).toBe(false)
    expect(editor.saveUnconfirmed.value).toBe(true)
  })

  it('rejects jumped server revision (r+2) instead of overwriting another tab with follow-up PUT', async () => {
    const boardA = makeBoard(BOARD_A, '画布 A', 1)
    mocks.get.mockResolvedValueOnce(boardA)

    let resolvePost!: (val: unknown) => void
    mocks.applyStoryboard.mockImplementationOnce(
      () => new Promise(resolve => { resolvePost = resolve }),
    )

    const editor = useCanvasEditor()
    await editor.open(BOARD_A)

    const applyPromise = editor.applyStoryboard(b => ({
      revision: b.revision,
      graph_version: 3,
      title: '分镜组',
      shots: [{ title: '镜 1', prompt: '推镜头', continuity: 'root' }],
    }))

    editor.rename('本地新标题')
    // Simulate a concurrent tab advancing server to revision 3 (r+2)
    resolvePost({
      canvas: { ...boardA, revision: 3 },
      created: { group_id: GROUP_ID, anchor_node_ids: [], shot_node_ids: [SHOT_ID], edge_count: 0 },
    })

    const outcome = await applyPromise
    expect(outcome.ok).toBe(false)
    expect(editor.conflict.value).toBe(true)
    expect(mocks.save).not.toHaveBeenCalled()
  })

  it('flags conflict instead of silently truncating committed shots when in-flight edits push total nodes over 160', async () => {
    const existingNodes = Array.from({ length: 158 }, (_, i) => ({
      id: createCanvasUuid(),
      kind: 'note' as const,
      x: i * 10,
      y: 0,
      title: `便签 ${i}`,
    }))
    const board158: CreativeCanvas = {
      ...makeBoard(BOARD_A, '高密度画布', 1),
      document: { viewport: { x: 0, y: 0, zoom: 1 }, nodes: existingNodes, edges: [] },
    }
    mocks.get.mockResolvedValueOnce(board158)

    let resolvePost!: (val: unknown) => void
    mocks.applyStoryboard.mockImplementationOnce(
      () => new Promise(resolve => { resolvePost = resolve }),
    )

    const editor = useCanvasEditor()
    await editor.open(BOARD_A)

    const applyPromise = editor.applyStoryboard(b => ({
      revision: b.revision,
      graph_version: 3,
      title: '最后一组',
      shots: [{ title: '镜 1', prompt: '推镜头', continuity: 'root' }],
    }))

    // Add 1 local note while server adds 1 group + 1 shot => merged 161 > 160
    editor.addNote({ x: 500, y: 500 })

    resolvePost({
      canvas: {
        ...board158,
        revision: 2,
        document: {
          viewport: { x: 0, y: 0, zoom: 1 },
          nodes: [
            ...existingNodes,
            { id: GROUP_ID, kind: 'group', x: 0, y: 0, width: 400, height: 500, title: '最后一组', color: 'teal' },
            { id: SHOT_ID, kind: 'video-draft', x: 40, y: 60, title: '镜 1', prompt: '推镜头' },
          ],
          edges: [],
        },
      },
      created: { group_id: GROUP_ID, anchor_node_ids: [], shot_node_ids: [SHOT_ID], edge_count: 0 },
    })

    const outcome = await applyPromise
    expect(outcome.ok).toBe(false)
    expect(editor.conflict.value).toBe(true)
    expect(mocks.save).not.toHaveBeenCalled()
  })

  it('dequeues batch head shot ONLY when Video Studio acknowledges ready', () => {
    const shot2 = createCanvasUuid()
    writeCanvasBatchQueue(42, BOARD_A, [SHOT_ID, shot2])
    expect(readCanvasBatchQueue(42, BOARD_A)).toEqual([SHOT_ID, shot2])
    // Non-head shot does not dequeue head
    expect(acknowledgeCanvasBatchQueueEntry(42, BOARD_A, shot2)).toBe(false)
    expect(readCanvasBatchQueue(42, BOARD_A)).toEqual([SHOT_ID, shot2])
    // Ready acknowledgement for head dequeues cleanly
    expect(acknowledgeCanvasBatchQueueEntry(42, BOARD_A, SHOT_ID)).toBe(true)
    expect(readCanvasBatchQueue(42, BOARD_A)).toEqual([shot2])
    writeCanvasBatchQueue(42, BOARD_A, [])
  })

  it('flags conflict instead of silently dropping committed source edges when bound source node is deleted mid-flight', async () => {
    const imgId = createCanvasUuid()
    const imgNode = {
      id: imgId,
      kind: 'image' as const,
      x: 40,
      y: 40,
      title: '定妆图',
      image: { route: 1, batchId: 'b1', itemId: 'i1', index: 0 },
    }
    const boardWithImg: CreativeCanvas = {
      ...makeBoard(BOARD_A, '带图画布', 1),
      document: { viewport: { x: 0, y: 0, zoom: 1 }, nodes: [imgNode], edges: [] },
      assets: { [imgId]: { available: true } },
    }
    mocks.get.mockResolvedValueOnce(boardWithImg)

    let resolvePost!: (val: unknown) => void
    mocks.applyStoryboard.mockImplementationOnce(
      () => new Promise(resolve => { resolvePost = resolve }),
    )

    const editor = useCanvasEditor()
    await editor.open(BOARD_A)

    const applyPromise = editor.applyStoryboard(b => ({
      revision: b.revision,
      graph_version: 3,
      title: '带首帧分镜',
      source_node_id: imgId,
      source_edge_role: 'first_frame',
      shots: [{ title: '镜 1', prompt: '推镜头', continuity: 'root' }],
    }))

    // User deletes the bound source image locally while POST is still in flight
    editor.removeNodes([imgId])
    expect(editor.doc.value.nodes).toHaveLength(0)

    resolvePost({
      canvas: {
        ...boardWithImg,
        revision: 2,
        document: {
          viewport: { x: 0, y: 0, zoom: 1 },
          nodes: [
            imgNode,
            { id: GROUP_ID, kind: 'group', x: 0, y: 400, width: 400, height: 500, title: '带首帧分镜', color: 'teal' },
            { id: SHOT_ID, kind: 'video-draft', x: 40, y: 460, title: '镜 1', prompt: '推镜头' },
          ],
          edges: [{ source: imgId, target: SHOT_ID, role: 'first_frame' }],
        },
      },
      created: { group_id: GROUP_ID, anchor_node_ids: [], shot_node_ids: [SHOT_ID], edge_count: 1 },
    })

    const outcome = await applyPromise
    expect(outcome.ok).toBe(false)
    expect(editor.conflict.value).toBe(true)
    expect(mocks.save).not.toHaveBeenCalled()
  })

  it('applies director patch atomically with undo support, and flags conflict on in-flight edits or revision jump', async () => {
    const existingShot = { id: SHOT_ID, kind: 'video-draft' as const, x: 80, y: 120, title: '镜 1', prompt: '旧提示词' }
    const boardA: CreativeCanvas = {
      ...makeBoard(BOARD_A, '画布 A', 2),
      document: { viewport: { x: 0, y: 0, zoom: 1 }, nodes: [existingShot], edges: [] },
    }
    mocks.get.mockResolvedValue(boardA)

    const editor = useCanvasEditor()
    await editor.open(BOARD_A)

    // 1. Clean patch apply succeeds & pushes pre-patch snapshot onto undo stack
    const appendedId = createCanvasUuid()
    mocks.applyDirectorPatch.mockResolvedValueOnce({
      canvas: {
        ...boardA,
        revision: 3,
        document: {
          viewport: { x: 0, y: 0, zoom: 1 },
          nodes: [
            { ...existingShot, prompt: '新电影提示词' },
            { id: appendedId, kind: 'video-draft', x: 480, y: 120, title: '镜 2', prompt: '续写镜头' },
          ],
          edges: [{ source: SHOT_ID, target: appendedId, role: 'first_frame' }],
        },
      },
      applied: {
        updated_node_ids: [SHOT_ID],
        created_anchor_ids: [],
        created_shot_ids: [appendedId],
        edge_count: 1,
      },
    })

    const resOk = await editor.applyDirectorPatch(b => ({
      revision: b.revision,
      graph_version: 3,
      updates: [{ node_id: SHOT_ID, prompt: '新电影提示词' }],
      append_shots: [{ after_node_id: SHOT_ID, title: '镜 2', prompt: '续写镜头', continuity: 'continue_prev' }],
    }))
    expect(resOk.ok).toBe(true)
    expect(editor.board.value?.revision).toBe(3)
    expect(editor.doc.value.nodes).toHaveLength(2)
    expect(editor.canUndo.value).toBe(true)

    editor.undo()
    expect(editor.doc.value.nodes).toHaveLength(1)
    expect(editor.doc.value.nodes[0]!.prompt).toBe('旧提示词')

    // 2. Local edit while POST /director/patch is in flight must fail closed to conflict
    await editor.open(BOARD_A)
    let resolveInFlight!: (val: unknown) => void
    mocks.applyDirectorPatch.mockImplementationOnce(
      () => new Promise(resolve => { resolveInFlight = resolve }),
    )
    const patchPromise = editor.applyDirectorPatch(b => ({
      revision: b.revision,
      graph_version: 3,
      updates: [{ node_id: SHOT_ID, prompt: '调优中' }],
    }))
    editor.changeNode(SHOT_ID, { prompt: '用户在飞行期改的文本' })
    resolveInFlight({
      canvas: { ...boardA, revision: 3 },
      applied: { updated_node_ids: [SHOT_ID], created_anchor_ids: [], created_shot_ids: [], edge_count: 0 },
    })
    const resConflict = await patchPromise
    expect(resConflict.ok).toBe(false)
    expect(editor.conflict.value).toBe(true)

    // 3. Revision jump (r+2) is rejected as conflict
    await editor.open(BOARD_A)
    mocks.applyDirectorPatch.mockResolvedValueOnce({
      canvas: { ...boardA, revision: 4 },
      applied: { updated_node_ids: [SHOT_ID], created_anchor_ids: [], created_shot_ids: [], edge_count: 0 },
    })
    const resJump = await editor.applyDirectorPatch(b => ({
      revision: b.revision,
      graph_version: 3,
      updates: [{ node_id: SHOT_ID, prompt: '跳修订测试' }],
    }))
    expect(resJump.ok).toBe(false)
    expect(editor.conflict.value).toBe(true)

    // 4. Reloading the same board increments boardSessionEpoch so director can invalidate stale plans
    const epochBefore = editor.boardSessionEpoch.value
    await editor.open(BOARD_A)
    expect(editor.boardSessionEpoch.value).toBeGreaterThan(epochBefore)
  })
})
