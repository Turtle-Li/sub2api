import { describe, expect, it } from 'vitest'
import {
  buildCanvasPatchSystemPrompt,
  parseCanvasPatchPlan,
  serializeCanvasGraphContext,
  toDirectorPatchRequest,
  validateAndBuildDirectorPatchRequest,
} from '../canvasGraphContext'
import { sanitizeCanvasTextForLlm } from '../directorProtocol'
import { createCanvasUuid } from '../document'
import type { CanvasDocument, CanvasNodeDoc, CreativeCanvas } from '../types'

const BOARD_ID = '11111111-1111-4111-8111-111111111111'
const GROUP_ID = '22222222-2222-4222-8222-222222222222'
const NOTE_ID = '33333333-3333-4333-8333-333333333333'
const IMG_ID = '44444444-4444-4444-8444-444444444444'
const SHOT1_ID = '55555555-5555-4555-8555-555555555555'
const SHOT2_ID = '66666666-6666-4666-8666-666666666666'

function makeSampleBoard(): { board: CreativeCanvas; doc: CanvasDocument } {
  const doc: CanvasDocument = {
    viewport: { x: 0, y: 0, zoom: 1 },
    nodes: [
      { id: GROUP_ID, kind: 'group', x: 40, y: 40, width: 1200, height: 420, title: '雨夜悬疑', color: 'teal' },
      { id: NOTE_ID, kind: 'note', x: 76, y: 120, title: '主角设定', prompt: '黑风衣侦探，左颊细疤', color: 'amber' },
      {
        id: IMG_ID,
        kind: 'image',
        x: 76,
        y: 340,
        title: '角色定妆照',
        prompt: 'secret-raw-image-prompt',
        image: { route: 9, batchId: 'secret-batch-999', itemId: 'secret-item-888', index: 0 },
      },
      { id: SHOT1_ID, kind: 'video-draft', x: 420, y: 120, title: '镜 1 · 霓虹雨巷', prompt: '雨夜空镜' },
      { id: SHOT2_ID, kind: 'video-draft', x: 820, y: 120, title: '镜 2 · 怀表微光', prompt: '侦探低头看表' },
    ],
    edges: [
      { source: NOTE_ID, target: SHOT1_ID, role: 'note' },
      { source: SHOT1_ID, target: SHOT2_ID, role: 'first_frame' },
    ],
  }
  const board: CreativeCanvas = {
    id: BOARD_ID,
    title: '暴雨悬疑短片',
    revision: 4,
    updated_at: '2026-12-04T12:00:00Z',
    document: doc,
    assets: {},
    attempts: [],
  }
  return { board, doc }
}

describe('canvasGraphContext serialization & structured patch protocol', () => {
  it('forwards video fields in context, updates and continuations and detects stale edits', () => {
    const { board, doc } = makeSampleBoard()
    const fields = { shot_size: '特写', camera_move: '缓推', keyframe_prompt: '雨巷', speaker: '@Lin' }
    const live = { ...doc, nodes: doc.nodes.map(n => n.id === SHOT2_ID ? { ...n, ...fields } : n) }
    const ctx = serializeCanvasGraphContext(board, live)
    const ref = ctx.nodeIdToRef.get(SHOT2_ID)!
    expect(buildCanvasPatchSystemPrompt(ctx)).toContain('@Lin')
    const plan = parseCanvasPatchPlan(JSON.stringify({
      updates: [{ ref, speaker: '@Wu' }, { ref: ctx.nodeIdToRef.get(NOTE_ID), ...fields }],
      append_shots: [{ after_ref: ref, title: '尾声', prompt: '雨停', ...fields }],
    }), ctx)!
    expect(plan.updates).toHaveLength(1)
    const selected = new Set([plan.updates[0]!.itemId, plan.appendShots[0]!.itemId])
    const result = validateAndBuildDirectorPatchRequest(plan, selected, board, live, ctx)
    expect(result).toMatchObject({ ok: true, request: { updates: [{ speaker: '@Wu' }], append_shots: [fields] } })
    expect(validateAndBuildDirectorPatchRequest(plan, selected, board, doc, ctx).ok).toBe(false)
  })

  it('serializes canvas graph into privacy-safe short refs and detects tail shots', () => {
    const { board, doc } = makeSampleBoard()
    const ctx = serializeCanvasGraphContext(board, doc)

    expect(ctx.scope).toBe('full_board')
    expect(ctx.nodes).toHaveLength(5)
    expect(ctx.tailRefs).toHaveLength(1)
    const tailRef = ctx.tailRefs[0]!
    expect(ctx.refToNode.get(tailRef)?.id).toBe(SHOT2_ID)

    const prompt = buildCanvasPatchSystemPrompt(ctx)
    expect(prompt).not.toContain('secret-batch-999')
    expect(prompt).not.toContain('secret-item-888')
    expect(prompt).toContain(tailRef)
    expect(prompt).toContain('镜 2 · 怀表微光')
  })

  it('scopes serialization to selected nodes plus 1-hop neighbors when selection is provided', () => {
    const { board, doc } = makeSampleBoard()
    const ctx = serializeCanvasGraphContext(board, doc, [SHOT2_ID])

    expect(ctx.scope).toBe('selection')
    const includedIds = new Set(ctx.nodes.map(n => n.id))
    expect(includedIds.has(SHOT2_ID)).toBe(true)
    expect(includedIds.has(SHOT1_ID)).toBe(true) // 1-hop upstream
    expect(includedIds.has(GROUP_ID)).toBe(true) // containing group
    expect(includedIds.has(IMG_ID)).toBe(false) // unrelated image excluded
  })

  it('parses full and partial streaming patch JSON, guards read-only nodes, and respects checkbox selection', () => {
    const { board, doc } = makeSampleBoard()
    const ctx = serializeCanvasGraphContext(board, doc)
    const shot1Ref = ctx.nodeIdToRef.get(SHOT1_ID)!
    const shot2Ref = ctx.nodeIdToRef.get(SHOT2_ID)!
    const imgRef = ctx.nodeIdToRef.get(IMG_ID)!

    const longPrefix = 'k'.repeat(70)
    const rawJson = JSON.stringify({
      summary: '前两镜节奏偏平，建议细化镜 1 运镜并在镜 2 右侧续写第 3 镜。',
      updates: [
        { ref: shot1Ref, prompt: '低机位慢推穿行暴雨霓虹巷口，雨滴打湿镜头边缘', reason: '补充机位与天气氛围' },
        { ref: imgRef, prompt: '不允许篡改图片只读提示词', reason: '应被过滤' },
        { ref: 'N999', prompt: '不存在的节点', reason: '应被过滤' },
      ],
      add_anchors: [
        {
          key: `${longPrefix}_A`,
          title: '雨夜色调锚点',
          content: '青蓝冷调为主，暖琥珀霓虹点缀',
          color: 'blue',
          attach_to_refs: [shot1Ref],
        },
        {
          key: `${longPrefix}_B`,
          title: '备用设定',
          content: '不会被勾选的设定',
          color: 'rose',
          attach_to_refs: [shot2Ref],
        },
      ],
      append_shots: [
        {
          after_ref: shot2Ref,
          title: '镜 3 · 巷口黑影',
          prompt: '衔接上一镜抬起镜头，雾气深处浮现模糊人影',
          continuity: 'continue_prev',
          anchor_keys: [`${longPrefix}_A`, `${longPrefix}_B`],
        },
      ],
    })

    const plan = parseCanvasPatchPlan(rawJson, ctx)
    expect(plan).not.toBeNull()
    expect(plan!.complete).toBe(true)
    expect(plan!.updates).toHaveLength(1)
    expect(plan!.updates[0]!.nodeId).toBe(SHOT1_ID)
    expect(plan!.addAnchors).toHaveLength(2)
    expect(plan!.addAnchors[0]!.key).not.toBe(plan!.addAnchors[1]!.key)
    expect(plan!.appendShots).toHaveLength(1)
    expect(plan!.appendShots[0]!.afterNodeId).toBe(SHOT2_ID)

    // User unchecks the second anchor -> its key must also be pruned from append_shots.anchor_keys
    const selected = new Set([
      plan!.updates[0]!.itemId,
      plan!.addAnchors[0]!.itemId,
      plan!.appendShots[0]!.itemId,
    ])
    const validIds = new Set(doc.nodes.map(n => n.id))
    const req = toDirectorPatchRequest(plan!, selected, board.revision, validIds)
    expect(req).not.toBeNull()
    expect(req!.revision).toBe(4)
    expect(req!.graph_version).toBe(3)
    expect(req!.updates).toHaveLength(1)
    expect(req!.add_anchors).toHaveLength(1)
    expect(req!.append_shots).toHaveLength(1)
    expect(req!.append_shots![0]!.after_node_id).toBe(SHOT2_ID)
    expect(req!.append_shots![0]!.anchor_keys).toEqual([plan!.addAnchors[0]!.key])

    // Partial truncated streaming JSON should still surface completed items with complete=false
    const partialText = `{"summary":"正在分析","updates":[{"ref":"${shot1Ref}","prompt":"新提示词","reason":"增强动作"}],"append_shots":[{"after_ref":"${shot2Ref}","title":"半截`
    const partial = parseCanvasPatchPlan(partialText, ctx)
    expect(partial).not.toBeNull()
    expect(partial!.complete).toBe(false)
    expect(partial!.updates).toHaveLength(1)
    expect(partial!.appendShots).toHaveLength(0)
  })

  it('P0: excludes unlinked unselected notes in selection scope and redacts URLs, credentials, and private media IDs from all LLM text', () => {
    const { board, doc } = makeSampleBoard()
    const secretNoteId = createCanvasUuid()
    const signedUrl = 'https://storage.example.com/private/video.mp4?X-Amz-Signature=abcdef123456&token=topsecret999'
    const secretNote: CanvasNodeDoc = {
      id: secretNoteId,
      kind: 'note',
      x: 50,
      y: 600,
      title: '私人备忘',
      prompt: `别发给模型：${signedUrl}`,
    }
    const shot2WithSecrets: CanvasNodeDoc = {
      ...doc.nodes.find(n => n.id === SHOT2_ID)!,
      title: '镜 2 https://cdn.example.com/ref.png?sig=xyz123',
      prompt: '参考 sk-proj-1234567890abcdef 和 Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3OCJ9.abcdefgh1234 以及 secret-batch-999',
    }
    const mutatedDoc: CanvasDocument = {
      ...doc,
      nodes: [...doc.nodes.filter(n => n.id !== SHOT2_ID), shot2WithSecrets, secretNote],
    }

    const ctx = serializeCanvasGraphContext(board, mutatedDoc, [SHOT2_ID])
    expect(ctx.nodes.some(n => n.id === secretNoteId)).toBe(false)

    const prompt = buildCanvasPatchSystemPrompt(ctx)
    expect(prompt).not.toContain('storage.example.com')
    expect(prompt).not.toContain('cdn.example.com')
    expect(prompt).not.toContain('X-Amz-Signature')
    expect(prompt).not.toContain('topsecret999')
    expect(prompt).not.toContain('sk-proj-1234567890abcdef')
    expect(prompt).not.toContain('eyJhbGciOiJIUzI1NiJ9')
    expect(prompt).not.toContain('secret-batch-999')
    expect(sanitizeCanvasTextForLlm('api_key=my_secret_value_123', 100)).not.toContain('my_secret_value_123')
  })

  it('P1: ignores null/empty prompt updates, blocks overwriting post-analysis manual edits, and refuses silent rewiring on unchecked/deleted parent', () => {
    const { board, doc } = makeSampleBoard()
    const ctx = serializeCanvasGraphContext(board, doc)
    const shot1Ref = ctx.nodeIdToRef.get(SHOT1_ID)!
    const shot2Ref = ctx.nodeIdToRef.get(SHOT2_ID)!

    // 1. prompt: null must NOT wipe existing prompt; prompt: "" must NOT wipe existing prompt
    const nullPlan = parseCanvasPatchPlan(
      JSON.stringify({
        summary: '仅改标题测试',
        updates: [
          { ref: shot1Ref, title: '镜 1 · 改后标题', prompt: null, reason: '模型误输出 null' },
          { ref: shot2Ref, prompt: '', reason: '空字符串不能清空原稿' },
        ],
        append_shots: [
          { title: '支线 A', prompt: '独立起镜 A', continuity: 'root' },
          { title: '支线 B', prompt: '独立起镜 B', continuity: 'root' },
          { title: '支线 B-2', prompt: '承接 B', continuity: 'continue_prev' },
        ],
      }),
      ctx,
    )
    expect(nullPlan).not.toBeNull()
    expect(nullPlan!.updates).toHaveLength(1)
    expect(nullPlan!.updates[0]!.nextTitle).toBe('镜 1 · 改后标题')
    expect(nullPlan!.updates[0]!.nextPrompt).toBeUndefined()

    // 2. Unchecking B while keeping A and B-2 must fail validation instead of rewiring B-2 onto A
    const shotA = nullPlan!.appendShots[0]!
    const shotB = nullPlan!.appendShots[1]!
    const shotB2 = nullPlan!.appendShots[2]!
    expect(shotB2.parentItemId).toBe(shotB.itemId)

    const rewireCheck = validateAndBuildDirectorPatchRequest(
      nullPlan!,
      new Set([shotA.itemId, shotB2.itemId]),
      board,
      doc,
      ctx,
    )
    expect(rewireCheck.ok).toBe(false)
    if (!rewireCheck.ok) {
      expect(rewireCheck.error).toContain('支线 B')
    }

    // 3. Post-analysis manual edit to shot1 blocks applying stale update
    const manuallyEditedDoc: CanvasDocument = {
      ...doc,
      nodes: doc.nodes.map(n => (n.id === SHOT1_ID ? { ...n, prompt: '用户分析后手动改写的新提示词' } : n)),
    }
    const staleCheck = validateAndBuildDirectorPatchRequest(
      nullPlan!,
      new Set([nullPlan!.updates[0]!.itemId]),
      board,
      manuallyEditedDoc,
      ctx,
    )
    expect(staleCheck.ok).toBe(false)
    if (!staleCheck.ok) {
      expect(staleCheck.error).toContain('手动修改')
    }

    // 4. Deleting afterNodeId blocks appendShot instead of silently degrading to root
    const afterPlan = parseCanvasPatchPlan(
      JSON.stringify({
        summary: '接在镜 2 后续写',
        append_shots: [{ after_ref: shot2Ref, title: '镜 3', prompt: '接镜 2', continuity: 'continue_prev' }],
      }),
      ctx,
    )
    const deletedDoc: CanvasDocument = {
      ...doc,
      nodes: doc.nodes.filter(n => n.id !== SHOT2_ID),
      edges: doc.edges.filter(e => e.source !== SHOT2_ID && e.target !== SHOT2_ID),
    }
    const deletedCheck = validateAndBuildDirectorPatchRequest(
      afterPlan!,
      new Set([afterPlan!.appendShots[0]!.itemId]),
      board,
      deletedDoc,
      ctx,
    )
    expect(deletedCheck.ok).toBe(false)
  })

  it('P2: computes edge-order-independent 1-hop neighbors and guarantees directly selected nodes survive 42-node budget cap', () => {
    const idA = createCanvasUuid()
    const idB = createCanvasUuid()
    const idC = createCanvasUuid()
    const idD = createCanvasUuid()
    const chainNodes: CanvasNodeDoc[] = [
      { id: idA, kind: 'video-draft', x: 0, y: 0, title: 'A' },
      { id: idB, kind: 'video-draft', x: 400, y: 0, title: 'B' },
      { id: idC, kind: 'video-draft', x: 800, y: 0, title: 'C' },
      { id: idD, kind: 'video-draft', x: 1200, y: 0, title: 'D' },
    ]
    const forwardDoc: CanvasDocument = {
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: chainNodes,
      edges: [
        { source: idA, target: idB },
        { source: idB, target: idC },
        { source: idC, target: idD },
      ],
    }
    const reverseDoc: CanvasDocument = {
      ...forwardDoc,
      edges: [...forwardDoc.edges].reverse(),
    }
    const baseBoard: CreativeCanvas = {
      id: BOARD_ID,
      title: '邻域顺序测试',
      revision: 1,
      updated_at: '2026-12-05T00:00:00Z',
      document: forwardDoc,
      assets: {},
      attempts: [],
    }
    const fwdCtx = serializeCanvasGraphContext(baseBoard, forwardDoc, [idA])
    const revCtx = serializeCanvasGraphContext(baseBoard, reverseDoc, [idA])
    expect(fwdCtx.nodes.map(n => n.id)).toEqual(revCtx.nodes.map(n => n.id))
    expect(new Set(fwdCtx.nodes.map(n => n.id))).toEqual(new Set([idA, idB]))

    // 45 overlapping groups containing idA must NOT push directly selected idA out of 42-node cap
    const manyGroups: CanvasNodeDoc[] = Array.from({ length: 45 }, (_, i) => ({
      id: createCanvasUuid(),
      kind: 'group' as const,
      x: -100,
      y: -100,
      width: 600,
      height: 600,
      title: `分组 ${i + 1}`,
      color: 'teal',
    }))
    const crowdedDoc: CanvasDocument = {
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [...manyGroups, chainNodes[0]!],
      edges: [],
    }
    const crowdedCtx = serializeCanvasGraphContext(baseBoard, crowdedDoc, [idA])
    expect(crowdedCtx.nodes).toHaveLength(42)
    expect(crowdedCtx.nodes.some(n => n.id === idA)).toBe(true)
  })

  it('P0/P1/P2 regressions: redacts real media IDs & quoted JSON secrets, scopes group-only boards, blocks deleted indirect ancestors, breaks invalid after_ref chains, and sorts strictly transitively', () => {
    const vidId = createCanvasUuid()
    const draftId = createCanvasUuid()
    const videoToken = 'vid_secret_987654321'
    const pinnedToken = 'pin_secret_123456789'
    const takeToken = 'take_secret_555666777'
    const attemptReqId = 'req_secret_444333222'

    const lineageDoc: CanvasDocument = {
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [
        {
          id: vidId,
          kind: 'video',
          x: 0,
          y: 0,
          title: `原视频 ${videoToken}`,
          prompt: `{"password": "quoted-secret-pw"} ${takeToken}`,
          video_id: videoToken,
        },
        {
          id: draftId,
          kind: 'video-draft',
          x: 400,
          y: 0,
          title: `未提交镜 B ${pinnedToken}`,
          prompt: `延续 ${attemptReqId}`,
          pinned_id: pinnedToken,
        },
      ],
      edges: [{ source: vidId, target: draftId, role: 'first_frame', take_id: takeToken }],
    }
    const lineageBoard: CreativeCanvas = {
      id: BOARD_ID,
      title: '完整脱敏与祖先测试',
      revision: 2,
      updated_at: '2026-12-05T01:00:00Z',
      document: lineageDoc,
      assets: {},
      attempts: [{ node_id: draftId, request_id: attemptReqId, created_at: '2026-12-05T01:00:00Z' }],
    }

    const ctx = serializeCanvasGraphContext(lineageBoard, lineageDoc)
    const prompt = buildCanvasPatchSystemPrompt(ctx)
    expect(prompt).not.toContain(videoToken)
    expect(prompt).not.toContain(pinnedToken)
    expect(prompt).not.toContain(takeToken)
    expect(prompt).not.toContain(attemptReqId)
    expect(prompt).not.toContain('quoted-secret-pw')

    // Deleting indirect ancestor A while keeping B must block appending onto B
    const draftRef = ctx.nodeIdToRef.get(draftId)!
    const appendBPlan = parseCanvasPatchPlan(
      JSON.stringify({
        summary: '接在镜 B 后继续',
        append_shots: [{ after_ref: draftRef, title: '镜 C', prompt: '续镜 C', continuity: 'continue_prev' }],
      }),
      ctx,
    )
    const docAfterDeletingA: CanvasDocument = {
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [lineageDoc.nodes[1]!],
      edges: [],
    }
    const indirectCheck = validateAndBuildDirectorPatchRequest(
      appendBPlan!,
      new Set([appendBPlan!.appendShots[0]!.itemId]),
      lineageBoard,
      docAfterDeletingA,
      ctx,
    )
    expect(indirectCheck.ok).toBe(false)

    // Invalid middle after_ref must break chain so subsequent continue_prev never rewires to earlier shot
    const brokenPlan = parseCanvasPatchPlan(
      JSON.stringify({
        summary: '断链测试',
        append_shots: [
          { title: '支线 A', prompt: '起镜 A', continuity: 'root' },
          { after_ref: 'N999', title: '非法中镜', prompt: '指向不存在节点', continuity: 'continue_prev' },
          { title: '后续镜 C', prompt: '原本接在非法中镜后', continuity: 'continue_prev' },
        ],
      }),
      ctx,
    )
    expect(brokenPlan).not.toBeNull()
    expect(brokenPlan!.complete).toBe(false)
    expect(brokenPlan!.appendShots.map(s => s.title)).toEqual(['支线 A'])

    // Group-only canvas with single selected group must NOT fall back to full board
    const g1 = createCanvasUuid()
    const g2 = createCanvasUuid()
    const groupOnlyDoc: CanvasDocument = {
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [
        { id: g1, kind: 'group', x: 0, y: 0, width: 400, height: 300, title: '公开组 G1', color: 'teal' },
        { id: g2, kind: 'group', x: 500, y: 0, width: 400, height: 300, title: '未选中私密组 G2', color: 'amber' },
      ],
      edges: [],
    }
    const groupOnlyCtx = serializeCanvasGraphContext(lineageBoard, groupOnlyDoc, [g1])
    expect(groupOnlyCtx.scope).toBe('selection')
    expect(groupOnlyCtx.nodes.map(n => n.id)).toEqual([g1])
    expect(buildCanvasPatchSystemPrompt(groupOnlyCtx)).not.toContain('未选中私密组 G2')

    // Strict total order: 41 directly selected nodes + 3 neighbors crossing the 90px boundary must pick identical 42nd node regardless of edge order
    const selected41: CanvasNodeDoc[] = Array.from({ length: 41 }, (_, i) => ({
      id: createCanvasUuid(),
      kind: 'video-draft' as const,
      x: i * 10,
      y: 0,
      title: `S${i}`,
    }))
    const nLowY: CanvasNodeDoc = { id: createCanvasUuid(), kind: 'video-draft', x: 500, y: 100, title: 'N-lowY' }
    const nMidY: CanvasNodeDoc = { id: createCanvasUuid(), kind: 'video-draft', x: 300, y: 160, title: 'N-midY' }
    const nHighY: CanvasNodeDoc = { id: createCanvasUuid(), kind: 'video-draft', x: 100, y: 220, title: 'N-highY' }
    const anchorId = selected41[0]!.id
    const edgesA = [
      { source: anchorId, target: nLowY.id },
      { source: anchorId, target: nMidY.id },
      { source: anchorId, target: nHighY.id },
    ]
    const edgesB = [edgesA[2]!, edgesA[0]!, edgesA[1]!]
    const docOrderA: CanvasDocument = {
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [...selected41, nLowY, nMidY, nHighY],
      edges: edgesA,
    }
    const docOrderB: CanvasDocument = { ...docOrderA, edges: edgesB }
    const selIds = selected41.map(n => n.id)
    const ctxOrderA = serializeCanvasGraphContext(lineageBoard, docOrderA, selIds)
    const ctxOrderB = serializeCanvasGraphContext(lineageBoard, docOrderB, selIds)
    expect(ctxOrderA.nodes.map(n => n.id)).toEqual(ctxOrderB.nodes.map(n => n.id))
    expect(ctxOrderA.edges).toEqual(ctxOrderB.edges)

    // Short (< 6 char) private image IDs and Unicode-escaped JSON password keys/values (including \u0022) must be redacted without corrupting normal/accented words
    const shortImgDoc: CanvasDocument = {
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [
        {
          id: createCanvasUuid(),
          kind: 'image',
          x: 0,
          y: 0,
          title: '‼️b1完成，b1\u0301完成，϶b1完成，レビューb1完了，‼️clair。以及 NFC éclair、NFD e\u0301clair、eclipse 正常词',
          prompt: '{"\\u0070assword": "foo\\u0022tailSecret999"}',
          image: { route: 1, batchId: 'b1', itemId: 'clair', index: 0 },
        },
      ],
      edges: [],
    }
    const shortPrompt = buildCanvasPatchSystemPrompt(serializeCanvasGraphContext(lineageBoard, shortImgDoc))
    expect(shortPrompt).not.toContain('b1')
    expect(shortPrompt).not.toContain('tailSecret999')
    expect(shortPrompt).toContain('éclair')
    expect(shortPrompt).toContain('e\u0301clair')
    expect(shortPrompt).toContain('eclipse')
    expect(shortPrompt).not.toContain('‼️clair')

    // Numeric, explicit null, and conflicting after_ref + after_node_id must all break the chain cleanly
    const numericAfterPlan = parseCanvasPatchPlan(
      JSON.stringify({
        summary: '数值引用测试',
        append_shots: [
          { title: '支线 A', prompt: '起镜 A', continuity: 'root' },
          { after_ref: 123, title: '数值错镜', prompt: '错误数值', continuity: 'continue_prev' },
          { title: '后续镜 C', prompt: '承接数值错镜', continuity: 'continue_prev' },
        ],
      }),
      ctx,
    )
    expect(numericAfterPlan).not.toBeNull()
    expect(numericAfterPlan!.complete).toBe(false)
    expect(numericAfterPlan!.appendShots.map(s => s.title)).toEqual(['支线 A'])

    const nullAndConflictPlan = parseCanvasPatchPlan(
      JSON.stringify({
        summary: 'null 与双字段冲突测试',
        append_shots: [
          { title: '支线 A', prompt: '起镜 A', continuity: 'root' },
          { after_ref: null, title: '显式空错镜', prompt: '显式 null', continuity: 'continue_prev' },
          { after_ref: 'N999', after_node_id: draftId, title: '双字段冲突镜', prompt: '非法 after_ref 不得被掩盖', continuity: 'continue_prev' },
        ],
      }),
      ctx,
    )
    expect(nullAndConflictPlan).not.toBeNull()
    expect(nullAndConflictPlan!.complete).toBe(false)
    expect(nullAndConflictPlan!.appendShots.map(s => s.title)).toEqual(['支线 A'])
  })
})
