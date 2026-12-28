import {
  getNodeDimensions,
  isCanvasNodeColor,
  MAX_NODE_TITLE_LENGTH,
  MAX_PROMPT_LENGTH,
  sliceUnicodeCodePoints,
  stripCanvasControlChars,
  sanitizeShotFields,
  SHOT_FIELD_KEYS,
} from './document'
import {
  collectCanvasSecretTokens,
  sanitizeCanvasTextForLlm,
} from './directorProtocol'
import type {
  CanvasDirectorAddAnchorInput,
  CanvasDirectorAppendShotInput,
  CanvasDirectorNodeUpdateInput,
  CanvasDirectorPatchRequest,
  CanvasStoryboardContinuity,
} from './api'
import type {
  CanvasDocument,
  CanvasNodeColor,
  CanvasNodeDoc,
  CanvasNodeKind,
  CanvasShotFields,
  CreativeCanvas,
} from './types'

export interface SerializedGraphNode extends CanvasShotFields {
  readonly ref: string
  readonly id: string
  readonly kind: CanvasNodeKind
  readonly title: string
  readonly prompt: string
  readonly color?: CanvasNodeColor
  readonly groupRef?: string
  readonly hasCompletedVideo: boolean
  readonly hasBoundAttempts: boolean
}

export interface SerializedGraphEdge {
  readonly from: string
  readonly to: string
  readonly role: string
}

export interface AnalyzedNodeBaseline extends CanvasShotFields {
  readonly id: string
  readonly kind: CanvasNodeKind
  readonly title: string
  readonly prompt: string
  readonly color?: CanvasNodeColor
  readonly outgoingEdgeTargets: readonly string[]
  readonly upstreamSignature: string
}

export interface CanvasGraphContext {
  readonly boardId: string
  readonly boardRevision: number
  readonly boardTitle: string
  readonly scope: 'full_board' | 'selection'
  readonly totalNodeCount: number
  readonly nodes: readonly SerializedGraphNode[]
  readonly edges: readonly SerializedGraphEdge[]
  readonly tailRefs: readonly string[]
  readonly refToNode: ReadonlyMap<string, CanvasNodeDoc>
  readonly nodeIdToRef: ReadonlyMap<string, string>
  readonly nodeBaselines: ReadonlyMap<string, AnalyzedNodeBaseline>
}

export interface CanvasPatchUpdateItem {
  readonly itemId: string
  readonly nodeId: string
  readonly ref: string
  readonly kind: CanvasNodeKind
  readonly originalFields?: CanvasShotFields
  readonly nextFields?: CanvasShotFields
  readonly originalTitle: string
  readonly originalPrompt: string
  readonly originalColor?: CanvasNodeColor
  readonly nextTitle?: string
  readonly nextPrompt?: string
  readonly nextColor?: CanvasNodeColor
  readonly reason: string
}

export interface CanvasPatchAnchorItem {
  readonly itemId: string
  readonly key: string
  readonly title: string
  readonly content: string
  readonly color: CanvasNodeColor
  readonly attachToNodeIds: readonly string[]
  readonly attachToLabels: readonly string[]
}

export interface CanvasPatchShotItem extends CanvasShotFields {
  readonly itemId: string
  readonly afterNodeId?: string
  readonly afterLabel?: string
  readonly parentItemId?: string
  readonly parentLabel?: string
  readonly title: string
  readonly prompt: string
  readonly continuity: CanvasStoryboardContinuity
  readonly anchorKeys: readonly string[]
}

export interface CanvasPatchPlan {
  readonly summary: string
  readonly updates: readonly CanvasPatchUpdateItem[]
  readonly addAnchors: readonly CanvasPatchAnchorItem[]
  readonly appendShots: readonly CanvasPatchShotItem[]
  readonly complete: boolean
}

export type DirectorPatchValidationResult =
  | { readonly ok: true; readonly request: CanvasDirectorPatchRequest }
  | { readonly ok: false; readonly error: string }

export const CANVAS_ANALYZE_QUICK_ACTIONS: readonly {
  readonly id: 'diagnose_and_polish' | 'unify_style' | 'continue_shots'
  readonly label: string
  readonly instruction: string
}[] = [
  {
    id: 'diagnose_and_polish',
    label: '诊断并优化节奏',
    instruction:
      '分析当前画布已有分镜的叙事节奏、景别变化与运镜连贯性，只针对薄弱或描述单薄的镜头给出精确优化补丁。',
  },
  {
    id: 'unify_style',
    label: '统一全片画风',
    instruction:
      '结合画布已有设定与分镜，统一各镜头的角色外貌细节、色调、光影和电影质感；如缺少视觉设定锚点请补充 1 条简洁设定便签。',
  },
  {
    id: 'continue_shots',
    label: '续写下 2 镜',
    instruction:
      '根据当前画布已有故事走向与末端分镜，在最合适的末端分镜之后无缝续写 2 个推进剧情的新镜头（使用 append_shots + after_ref），不要重写已经写好的前面镜头。',
  },
]

const MAX_CONTEXT_NODES = 42
const MAX_CONTEXT_PROMPT_CHARS = 360

function cleanText(value: unknown, maxLen: number): string {
  if (typeof value !== 'string') return ''
  return sliceUnicodeCodePoints(stripCanvasControlChars(value).trim(), maxLen)
}

function normalizeRawKey(value: unknown): string {
  if (typeof value !== 'string') return ''
  return stripCanvasControlChars(value)
    .replace(/[\t\r\n]+/g, '_')
    .trim()
}

export function nodeInsideGroup(node: CanvasNodeDoc, group: CanvasNodeDoc): boolean {
  const nDim = getNodeDimensions(node)
  const gDim = getNodeDimensions(group)
  const cx = node.x + nDim.width / 2
  const cy = node.y + nDim.height / 2
  return cx >= group.x && cx <= group.x + gDim.width && cy >= group.y && cy <= group.y + gDim.height
}

export function compareReadingOrder(a: CanvasNodeDoc, b: CanvasNodeDoc): number {
  const rank = (k: CanvasNodeKind) => (k === 'group' ? 0 : k === 'note' ? 1 : 2)
  const dr = rank(a.kind) - rank(b.kind)
  if (dr !== 0) return dr
  const rowA = Math.floor(a.y / 90)
  const rowB = Math.floor(b.y / 90)
  if (rowA !== rowB) return rowA - rowB
  if (a.x !== b.x) return a.x - b.x
  if (a.y !== b.y) return a.y - b.y
  return a.id.localeCompare(b.id)
}

function buildOutgoingEdgeMap(doc: CanvasDocument): Map<string, string[]> {
  const map = new Map<string, string[]>()
  for (const edge of doc.edges) {
    const list = map.get(edge.source)
    const entry = `${edge.target}:${edge.role || ''}`
    if (list) list.push(entry)
    else map.set(edge.source, [entry])
  }
  for (const list of map.values()) {
    list.sort()
  }
  return map
}

function computeUpstreamLineageSignature(doc: CanvasDocument, startNodeId: string): string {
  const nodeById = new Map(doc.nodes.map(n => [n.id, n]))
  const incomingByTarget = new Map<string, typeof doc.edges[number][]>()
  for (const edge of doc.edges) {
    const src = nodeById.get(edge.source)
    if (!src || src.kind === 'note' || src.kind === 'group') continue
    const list = incomingByTarget.get(edge.target)
    if (list) list.push(edge)
    else incomingByTarget.set(edge.target, [edge])
  }

  const visited = new Set<string>()
  const queue: string[] = [startNodeId]
  const nodeTokens: string[] = []
  const edgeTokens: string[] = []

  while (queue.length > 0) {
    const curId = queue.shift()!
    if (visited.has(curId)) continue
    visited.add(curId)
    const cur = nodeById.get(curId)
    if (!cur) continue
    nodeTokens.push(
      [
        cur.id,
        cur.kind,
        cur.video_id || '',
        cur.pinned_id || '',
        cur.image ? `${cur.image.route}:${cur.image.batchId}:${cur.image.itemId}:${cur.image.index}` : '',
      ].join('|'),
    )
    const incoming = incomingByTarget.get(curId) ?? []
    for (const edge of incoming) {
      edgeTokens.push(`${edge.source}->${edge.target}:${edge.role || 'first_frame'}:${edge.take_id || ''}`)
      if (!visited.has(edge.source)) {
        queue.push(edge.source)
      }
    }
  }

  nodeTokens.sort()
  edgeTokens.sort()
  return `${nodeTokens.join(';')}##${edgeTokens.join(';')}`
}

function sameStringList(a: readonly string[], b: readonly string[]): boolean {
  if (a.length !== b.length) return false
  for (let i = 0; i < a.length; i++) {
    if (a[i] !== b[i]) return false
  }
  return true
}

/**
 * Serializes the current canvas (or a focused selection) into a clean, privacy-safe
 * structured graph summary with short stable refs (N1, N2...) for LLM reasoning.
 *
 * Security & determinism guarantees:
 * - Never includes private media route/batchId/itemId/jobId, URLs, or credentials.
 * - Sanitizes all free-form text (board title, node titles, prompts) before sending to LLM.
 * - In selection mode, never pulls unrelated unlinked notes into the prompt; uses an immutable
 *   seed set for order-independent 1-hop neighbors and guarantees selected nodes fit within the
 *   42-node context budget first.
 */
export function serializeCanvasGraphContext(
  board: CreativeCanvas,
  doc: CanvasDocument,
  selectedIds: readonly string[] = [],
): CanvasGraphContext {
  const allNodes = doc.nodes
  const nodeById = new Map(allNodes.map(n => [n.id, n]))
  const groups = allNodes.filter(n => n.kind === 'group')
  const regular = allNodes.filter(n => n.kind !== 'group')

  const directSelectedIds = Array.from(new Set(selectedIds.filter(id => nodeById.has(id))))
  const useSelection = directSelectedIds.length > 0

  let chosenNodes: CanvasNodeDoc[]
  if (useSelection) {
    // Layer 1: Directly selected nodes (highest priority in 42-node budget)
    const directSet = new Set(directSelectedIds)
    // Layer 2: Immutable seed set (directly selected + members of selected groups)
    const seedIds = new Set<string>(directSelectedIds)
    for (const id of directSelectedIds) {
      const node = nodeById.get(id)
      if (!node || node.kind !== 'group') continue
      for (const r of regular) {
        if (nodeInsideGroup(r, node)) seedIds.add(r.id)
      }
    }

    // Layer 3: Deterministic 1-hop neighbors from immutable seedIds (independent of edge order)
    const neighborIds = new Set<string>()
    for (const edge of doc.edges) {
      const srcInSeed = seedIds.has(edge.source)
      const dstInSeed = seedIds.has(edge.target)
      if (srcInSeed && !seedIds.has(edge.target) && nodeById.has(edge.target)) {
        neighborIds.add(edge.target)
      }
      if (dstInSeed && !seedIds.has(edge.source) && nodeById.has(edge.source)) {
        neighborIds.add(edge.source)
      }
    }

    // Layer 4: Groups containing any seed or 1-hop neighbor node (for scene titles)
    const containingGroupIds = new Set<string>()
    for (const r of regular) {
      if (!seedIds.has(r.id) && !neighborIds.has(r.id)) continue
      for (const g of groups) {
        if (!seedIds.has(g.id) && !neighborIds.has(g.id) && nodeInsideGroup(r, g)) {
          containingGroupIds.add(g.id)
        }
      }
    }

    const pickedIds = new Set<string>()
    const addLayer = (ids: Iterable<string>) => {
      const candidates = Array.from(ids)
        .filter(id => !pickedIds.has(id))
        .map(id => nodeById.get(id))
        .filter((n): n is CanvasNodeDoc => Boolean(n))
        .sort(compareReadingOrder)
      for (const node of candidates) {
        if (pickedIds.size >= MAX_CONTEXT_NODES) break
        pickedIds.add(node.id)
      }
    }

    addLayer(directSet)
    addLayer(seedIds)
    addLayer(neighborIds)
    addLayer(containingGroupIds)

    chosenNodes = Array.from(pickedIds)
      .map(id => nodeById.get(id)!)
      .sort(compareReadingOrder)
  } else {
    chosenNodes = [...allNodes].sort(compareReadingOrder).slice(0, MAX_CONTEXT_NODES)
  }

  const knownSecrets = collectCanvasSecretTokens(doc, doc.edges, board.attempts)
  const refToNode = new Map<string, CanvasNodeDoc>()
  const nodeIdToRef = new Map<string, string>()
  const nodeBaselines = new Map<string, AnalyzedNodeBaseline>()
  const outgoingByNode = buildOutgoingEdgeMap(doc)

  const groupRefs = new Map<string, string>()
  let gIndex = 0
  let nIndex = 0
  for (const node of chosenNodes) {
    const ref = node.kind === 'group' ? `G${++gIndex}` : `N${++nIndex}`
    refToNode.set(ref, node)
    nodeIdToRef.set(node.id, ref)
    if (node.kind === 'group') groupRefs.set(node.id, ref)
    nodeBaselines.set(node.id, {
      id: node.id,
      kind: node.kind,
      title: node.title || '',
      prompt: node.prompt || '',
      ...sanitizeShotFields(node),
      color: node.color,
      outgoingEdgeTargets: outgoingByNode.get(node.id) ?? [],
      upstreamSignature:
        node.kind === 'image' || node.kind === 'video' || node.kind === 'video-draft'
          ? computeUpstreamLineageSignature(doc, node.id)
          : '',
    })
  }

  const boundDraftIds = new Set(board.attempts.map(a => a.node_id))
  const completedDraftIds = new Set(
    board.attempts
      .filter(a => !a.unavailable && a.job?.status === 'completed')
      .map(a => a.node_id),
  )

  const serializedNodes: SerializedGraphNode[] = chosenNodes.map(node => {
    const ref = nodeIdToRef.get(node.id)!
    let groupRef: string | undefined
    if (node.kind !== 'group') {
      const parentGroup = groups.find(g => groupRefs.has(g.id) && nodeInsideGroup(node, g))
      if (parentGroup) groupRef = groupRefs.get(parentGroup.id)
    }
    const assetJobDone = node.kind === 'video' && board.assets[node.id]?.job?.status === 'completed'
    const safeTitle = sanitizeCanvasTextForLlm(node.title, MAX_NODE_TITLE_LENGTH, knownSecrets)
    const safePrompt = sanitizeCanvasTextForLlm(node.prompt, MAX_CONTEXT_PROMPT_CHARS, knownSecrets)
    return {
      ref,
      id: node.id,
      kind: node.kind,
      title: safeTitle || node.kind,
      prompt: safePrompt,
      ...sanitizeShotFields(Object.fromEntries(SHOT_FIELD_KEYS.map(key => [
        key, sanitizeCanvasTextForLlm(node[key], MAX_CONTEXT_PROMPT_CHARS, knownSecrets),
      ]))),
      ...(node.color ? { color: node.color } : {}),
      ...(groupRef ? { groupRef } : {}),
      hasCompletedVideo: assetJobDone || completedDraftIds.has(node.id),
      hasBoundAttempts: boundDraftIds.has(node.id),
    }
  })

  const outgoingMediaCount = new Map<string, number>()
  const serializedEdges: SerializedGraphEdge[] = []
  for (const edge of doc.edges) {
    const from = nodeIdToRef.get(edge.source)
    const to = nodeIdToRef.get(edge.target)
    if (!from || !to) continue
    const srcNode = refToNode.get(from)
    const role = srcNode?.kind === 'note' ? 'note' : edge.role || 'first_frame'
    serializedEdges.push({ from, to, role })
    if (srcNode && (srcNode.kind === 'image' || srcNode.kind === 'video' || srcNode.kind === 'video-draft')) {
      outgoingMediaCount.set(from, (outgoingMediaCount.get(from) ?? 0) + 1)
    }
  }

  serializedEdges.sort(
    (a, b) => a.from.localeCompare(b.from) || a.to.localeCompare(b.to) || a.role.localeCompare(b.role),
  )

  const videoTailRefs = serializedNodes
    .filter(
      n =>
        (n.kind === 'video-draft' || n.kind === 'video') &&
        (outgoingMediaCount.get(n.ref) ?? 0) === 0,
    )
    .map(n => n.ref)
  const tailRefs =
    videoTailRefs.length > 0
      ? videoTailRefs
      : serializedNodes
          .filter(n => n.kind === 'image' && (outgoingMediaCount.get(n.ref) ?? 0) === 0)
          .map(n => n.ref)

  const safeBoardTitle =
    sanitizeCanvasTextForLlm(board.title || '未命名画布', 120, knownSecrets) || '未命名画布'

  return {
    boardId: board.id,
    boardRevision: board.revision,
    boardTitle: safeBoardTitle,
    scope: useSelection ? 'selection' : 'full_board',
    totalNodeCount: allNodes.length,
    nodes: serializedNodes,
    edges: serializedEdges,
    tailRefs,
    refToNode,
    nodeIdToRef,
    nodeBaselines,
  }
}

export function buildCanvasPatchSystemPrompt(context: CanvasGraphContext): string {
  const graphJson = JSON.stringify(
    {
      board_title: context.boardTitle,
      scope: context.scope,
      nodes: context.nodes.map(n => ({
        ref: n.ref,
        kind: n.kind,
        title: n.title,
        ...sanitizeShotFields(n),
        ...(n.prompt ? { prompt: n.prompt } : {}),
        ...(n.groupRef ? { group: n.groupRef } : {}),
        ...(n.hasCompletedVideo ? { completed_video: true } : {}),
      })),
      edges: context.edges,
      tail_refs: context.tailRefs,
    },
    null,
    2,
  )

  return [
    '你是专业 AI 影视分镜导演，正在审阅并协助创作者优化、续写当前无限画布上的真实分镜结构。',
    '',
    '【当前画布结构化 JSON（短编号 N1/N2... 对应画布上的真实节点）】',
    graphJson,
    '',
    '【硬性输出格式】',
    '只输出一个合法 JSON 对象（不要输出多余解释；若用代码块也仅包含该 JSON），结构如下：',
    '{',
    '  "summary": "2~3 句简洁导演诊断：肯定已有优点、指出可改进点或续写思路",',
    '  "updates": [',
    '    {',
    '      "ref": "N3",',
    '      "title": "可选，仅当需要改标题时填写非空字符串",',
    '      "prompt": "可选，仅当需要改写提示词时填写完整改写后的非空字符串（不要填 null 或空字符串）",',
    '      "shot_size": "可选景别", "camera_move": "可选运镜", "keyframe_prompt": "可选首帧静图提示词", "speaker": "可选说话人 @handle",',
    '      "reason": "10~24字说明改动理由"',
    '    }',
    '  ],',
    '  "add_anchors": [',
    '    {',
    '      "key": "style_1",',
    '      "title": "设定标题（如：光影与色调规范）",',
    '      "content": "简明稳定的角色/画风约束",',
    '      "color": "amber | blue | violet | teal | rose | slate",',
    '      "attach_to_refs": ["N3"]',
    '    }',
    '  ],',
    '  "append_shots": [',
    '    {',
    '      "after_ref": "N6（从 tail_refs 选择要续接的已有节点；若是连续续写第 2 镜以后可留空并设 continuity 为 continue_prev）",',
    '      "title": "镜 5 · 简短镜名",',
    '      "prompt": "可直接用于 AI 视频生成的画面与运镜提示词（80~180字，自然承接前镜并保持角色画风一致）",',
    '      "shot_size": "景别", "camera_move": "运镜", "keyframe_prompt": "首帧静图提示词", "speaker": "说话人 @handle",',
    '      "continuity": "continue_prev 或 root",',
    '      "anchor_keys": ["style_1"]',
    '    }',
    '  ]',
    '}',
    '',
    '【协作准则】',
    '1. 尊重用户已写好的内容：只修改确实薄弱或用户要求调整的节点，不需要动的节点不要放进 updates；无需新增时将对应数组留空 []；不想改动的字段直接省略，绝不要输出 null。',
    '2. 绝不捏造不存在的 ref：updates.ref、add_anchors.attach_to_refs、append_shots.after_ref 必须严格来自上方 nodes 里的 ref。',
    '3. 当用户要求「续写 / 补后面几镜 / 延长结尾」时，优先把第一条续写镜的 after_ref 指向最合适的 tail_refs，其余续写镜设 continuity 为 "continue_prev"，画面将自动接在原分镜右侧并保持零交叉排版。',
    '仅视频或视频草稿允许 shot_size、camera_move、keyframe_prompt、speaker，分别限 32、64、4000、64 字。',
    '4. 语言默认与画布已有节点及用户指令保持一致，精炼有电影画面感。',
  ].join('\n')
}

function stripCodeFences(raw: string): string {
  const trimmed = raw.trim()
  const fenceMatch = trimmed.match(/```(?:json)?\s*([\s\S]*?)```/i)
  if (fenceMatch && fenceMatch[1]) {
    return fenceMatch[1].trim()
  }
  const openFence = trimmed.match(/```(?:json)?\s*([\s\S]*)$/i)
  if (openFence && openFence[1]) {
    return openFence[1].trim()
  }
  return trimmed
}

function extractBalancedJsonObject(text: string): string | null {
  const start = text.indexOf('{')
  if (start < 0) return null
  let depth = 0
  let inString = false
  let escaped = false
  for (let i = start; i < text.length; i++) {
    const ch = text[i]
    if (inString) {
      if (escaped) escaped = false
      else if (ch === '\\') escaped = true
      else if (ch === '"') inString = false
      continue
    }
    if (ch === '"') inString = true
    else if (ch === '{') depth += 1
    else if (ch === '}') {
      depth -= 1
      if (depth === 0) return text.slice(start, i + 1)
    }
  }
  return null
}

function extractTopString(text: string, field: string): string {
  const re = new RegExp(`"${field}"\\s*:\\s*"((?:[^"\\\\]|\\\\.)*)"`)
  const m = text.match(re)
  if (!m) return ''
  try {
    return JSON.parse(`"${m[1]}"`)
  } catch {
    return m[1]
  }
}

function extractCompletedArrayObjects(text: string, arrayKey: string): Record<string, unknown>[] {
  const keyPattern = new RegExp(`"${arrayKey}"\\s*:\\s*\\[`)
  const match = keyPattern.exec(text)
  if (!match) return []
  const items: Record<string, unknown>[] = []
  let i = match.index + match[0].length
  let inString = false
  let escaped = false
  let depth = 0
  let objStart = -1

  for (; i < text.length; i++) {
    const ch = text[i]
    if (inString) {
      if (escaped) escaped = false
      else if (ch === '\\') escaped = true
      else if (ch === '"') inString = false
      continue
    }
    if (ch === '"') {
      inString = true
      continue
    }
    if (ch === ']' && depth === 0) break
    if (ch === '{') {
      if (depth === 0) objStart = i
      depth += 1
    } else if (ch === '}') {
      depth -= 1
      if (depth === 0 && objStart >= 0) {
        try {
          const parsed = JSON.parse(text.slice(objStart, i + 1))
          if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
            items.push(parsed as Record<string, unknown>)
          }
        } catch {
          // Ignore partial streaming fragments
        }
        objStart = -1
      }
    }
  }
  return items
}

function resolveRefNode(
  rawRef: unknown,
  context: CanvasGraphContext,
): { readonly ref: string; readonly node: CanvasNodeDoc } | null {
  if (typeof rawRef !== 'string') return null
  const key = rawRef.trim()
  if (!key) return null
  const byRef = context.refToNode.get(key)
  if (byRef) return { ref: key, node: byRef }
  const refOfId = context.nodeIdToRef.get(key)
  if (refOfId) {
    const byId = context.refToNode.get(refOfId)
    if (byId) return { ref: refOfId, node: byId }
  }
  return null
}

function normalizePatchPlanObject(
  raw: Record<string, unknown>,
  context: CanvasGraphContext,
  complete: boolean,
): CanvasPatchPlan | null {
  const summary = cleanText(raw.summary, 600)

  const updates: CanvasPatchUpdateItem[] = []
  const seenUpdateNodes = new Set<string>()
  const rawUpdates = Array.isArray(raw.updates) ? raw.updates : []
  for (let idx = 0; idx < rawUpdates.length && updates.length < 32; idx++) {
    const item = rawUpdates[idx]
    if (!item || typeof item !== 'object') continue
    const rec = item as Record<string, unknown>
    const resolved = resolveRefNode(rec.ref ?? rec.node_id, context)
    if (!resolved || seenUpdateNodes.has(resolved.node.id)) continue
    const node = resolved.node

    // Only accept explicit non-empty strings so null/invalid fields can never wipe user text.
    const nextTitle = typeof rec.title === 'string' ? cleanText(rec.title, MAX_NODE_TITLE_LENGTH) : ''
    const hasTitleChange = Boolean(nextTitle && nextTitle !== (node.title || ''))
    const rawPrompt =
      (node.kind === 'video-draft' || node.kind === 'note') && typeof rec.prompt === 'string'
        ? cleanText(rec.prompt, MAX_PROMPT_LENGTH)
        : undefined
    const hasPromptChange =
      rawPrompt !== undefined && rawPrompt.length > 0 && rawPrompt !== (node.prompt || '')
    const rawColor =
      (node.kind === 'note' || node.kind === 'group') &&
      typeof rec.color === 'string' &&
      isCanvasNodeColor(rec.color)
        ? rec.color
        : undefined
    const hasColorChange = rawColor !== undefined && rawColor !== node.color

    const fields = sanitizeShotFields(rec)
    const nextFields = node.kind === 'video' || node.kind === 'video-draft'
      ? Object.fromEntries(Object.entries(fields).filter(([key, value]) => value !== node[key as keyof CanvasShotFields]))
      : {}
    const hasShotChange = Object.keys(nextFields).length > 0
    if (!hasTitleChange && !hasPromptChange && !hasColorChange && !hasShotChange) continue
    seenUpdateNodes.add(node.id)
    updates.push({
      itemId: `upd:${node.id}`,
      nodeId: node.id,
      ref: resolved.ref,
      kind: node.kind,
      originalTitle: node.title || '',
      originalPrompt: node.prompt || '',
      originalColor: node.color,
      ...(hasShotChange ? { originalFields: sanitizeShotFields(node), nextFields } : {}),
      ...(hasTitleChange ? { nextTitle } : {}),
      ...(hasPromptChange ? { nextPrompt: rawPrompt } : {}),
      ...(hasColorChange ? { nextColor: rawColor } : {}),
      reason: cleanText(rec.reason, 80) || '优化节点内容',
    })
  }

  const addAnchors: CanvasPatchAnchorItem[] = []
  const seenAnchorKeys = new Set<string>()
  const rawAnchorKeyToUnique = new Map<string, string>()

  function allocateAnchorKey(rawKey: string): string {
    const base = sliceUnicodeCodePoints(rawKey || 'anchor', 64)
    if (!seenAnchorKeys.has(base)) {
      seenAnchorKeys.add(base)
      return base
    }
    let suffix = 2
    let candidate = `${sliceUnicodeCodePoints(base, 56)}_${suffix}`
    while (seenAnchorKeys.has(candidate)) {
      suffix += 1
      candidate = `${sliceUnicodeCodePoints(base, 56)}_${suffix}`
    }
    seenAnchorKeys.add(candidate)
    return candidate
  }

  const rawAnchors = Array.isArray(raw.add_anchors) ? raw.add_anchors : []
  for (let idx = 0; idx < rawAnchors.length && addAnchors.length < 6; idx++) {
    const item = rawAnchors[idx]
    if (!item || typeof item !== 'object') continue
    const rec = item as Record<string, unknown>
    const title = cleanText(rec.title, MAX_NODE_TITLE_LENGTH)
    const content = cleanText(rec.content ?? rec.prompt, MAX_PROMPT_LENGTH)
    if (!title && !content) continue
    const fullRawKey = normalizeRawKey(rec.key)
    const uniqueKey = allocateAnchorKey(fullRawKey || `anchor_${idx + 1}`)
    if (fullRawKey && !rawAnchorKeyToUnique.has(fullRawKey)) {
      rawAnchorKeyToUnique.set(fullRawKey, uniqueKey)
    }

    const rawAttach = Array.isArray(rec.attach_to_refs)
      ? rec.attach_to_refs
      : Array.isArray(rec.attach_to_node_ids)
        ? rec.attach_to_node_ids
        : []
    const attachIds: string[] = []
    const attachLabels: string[] = []
    for (const r of rawAttach) {
      const target = resolveRefNode(r, context)
      if (
        target &&
        (target.node.kind === 'image' || target.node.kind === 'video-draft') &&
        !attachIds.includes(target.node.id)
      ) {
        attachIds.push(target.node.id)
        attachLabels.push(target.node.title || target.ref)
      }
    }

    addAnchors.push({
      itemId: `anc:${uniqueKey}`,
      key: uniqueKey,
      title: title || `新增设定 ${idx + 1}`,
      content,
      color: typeof rec.color === 'string' && isCanvasNodeColor(rec.color) ? rec.color : 'amber',
      attachToNodeIds: attachIds,
      attachToLabels: attachLabels,
    })
  }

  const appendShots: CanvasPatchShotItem[] = []
  const rawShots = Array.isArray(raw.append_shots) ? raw.append_shots : []
  let prevChainShot: CanvasPatchShotItem | null = null
  let droppedInvalidChainShot = false
  for (let idx = 0; idx < rawShots.length && appendShots.length < 8; idx++) {
    const item = rawShots[idx]
    if (!item || typeof item !== 'object') {
      prevChainShot = null
      droppedInvalidChainShot = true
      continue
    }
    const rec = item as Record<string, unknown>
    const title = cleanText(rec.title, MAX_NODE_TITLE_LENGTH)
    const prompt = cleanText(rec.prompt, MAX_PROMPT_LENGTH)
    if (!title && !prompt) {
      prevChainShot = null
      droppedInvalidChainShot = true
      continue
    }

    type ParsedAfterField =
      | { readonly state: 'absent' }
      | { readonly state: 'invalid' }
      | { readonly state: 'valid'; readonly resolved: { readonly ref: string; readonly node: CanvasNodeDoc } }

    const parseAfterField = (present: boolean, rawVal: unknown): ParsedAfterField => {
      if (!present || rawVal === undefined) return { state: 'absent' }
      if (typeof rawVal === 'string' && rawVal.trim() === '') return { state: 'absent' }
      if (typeof rawVal !== 'string') return { state: 'invalid' }
      const resolved = resolveRefNode(rawVal.trim(), context)
      if (
        !resolved ||
        (resolved.node.kind !== 'image' &&
          resolved.node.kind !== 'video' &&
          resolved.node.kind !== 'video-draft')
      ) {
        return { state: 'invalid' }
      }
      return { state: 'valid', resolved }
    }

    const afterRefRes = parseAfterField(
      Object.prototype.hasOwnProperty.call(rec, 'after_ref'),
      rec.after_ref,
    )
    const afterNodeIdRes = parseAfterField(
      Object.prototype.hasOwnProperty.call(rec, 'after_node_id'),
      rec.after_node_id,
    )

    if (
      afterRefRes.state === 'invalid' ||
      afterNodeIdRes.state === 'invalid' ||
      (afterRefRes.state === 'valid' &&
        afterNodeIdRes.state === 'valid' &&
        afterRefRes.resolved.node.id !== afterNodeIdRes.resolved.node.id)
    ) {
      // Explicit null, non-string, unknown, or conflicting after_ref / after_node_id breaks the chain cleanly.
      prevChainShot = null
      droppedInvalidChainShot = true
      continue
    }

    const validAfter =
      afterRefRes.state === 'valid'
        ? afterRefRes.resolved
        : afterNodeIdRes.state === 'valid'
          ? afterNodeIdRes.resolved
          : null

    if (!validAfter && rec.continuity === 'continue_prev' && !prevChainShot) {
      // Upstream shot in this batch was invalid/dropped; never silently rewire onto an earlier unrelated shot.
      droppedInvalidChainShot = true
      continue
    }

    const continuity: CanvasStoryboardContinuity = validAfter
      ? rec.continuity === 'root'
        ? 'root'
        : 'continue_prev'
      : rec.continuity === 'root' || !prevChainShot
        ? 'root'
        : 'continue_prev'

    const parentItem = !validAfter && continuity === 'continue_prev' ? prevChainShot : null

    const rawAnchorKeys = Array.isArray(rec.anchor_keys) ? rec.anchor_keys : []
    const anchorKeys: string[] = []
    for (const k of rawAnchorKeys) {
      const fullKey = normalizeRawKey(k)
      const resolvedKey = rawAnchorKeyToUnique.get(fullKey) ?? ''
      if (resolvedKey && !anchorKeys.includes(resolvedKey)) {
        anchorKeys.push(resolvedKey)
      }
    }

    const builtShot: CanvasPatchShotItem = {
      itemId: `shot:${idx}`,
      ...(validAfter
        ? {
            afterNodeId: validAfter.node.id,
            afterLabel: validAfter.node.title || validAfter.ref,
          }
        : {}),
      ...(parentItem
        ? {
            parentItemId: parentItem.itemId,
            parentLabel: parentItem.title,
          }
        : {}),
      ...sanitizeShotFields(rec),
      title: title || `续写分镜 ${idx + 1}`,
      prompt,
      continuity,
      anchorKeys,
    }
    appendShots.push(builtShot)
    prevChainShot = builtShot
  }

  if (!summary && !updates.length && !addAnchors.length && !appendShots.length) {
    return null
  }

  return {
    summary,
    updates,
    addAnchors,
    appendShots,
    complete:
      complete &&
      !droppedInvalidChainShot &&
      (updates.length > 0 || addAnchors.length > 0 || appendShots.length > 0 || Boolean(summary)),
  }
}

export function parseCanvasPatchPlan(
  rawText: string,
  context: CanvasGraphContext,
): CanvasPatchPlan | null {
  if (!rawText || !rawText.trim()) return null
  const stripped = stripCodeFences(rawText)
  const fullJson = extractBalancedJsonObject(stripped)
  if (fullJson) {
    try {
      const parsed = JSON.parse(fullJson)
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        return normalizePatchPlanObject(parsed as Record<string, unknown>, context, true)
      }
    } catch {
      // Fall back to streaming partial extraction
    }
  }

  const summary = extractTopString(stripped, 'summary')
  const updates = extractCompletedArrayObjects(stripped, 'updates')
  const addAnchors = extractCompletedArrayObjects(stripped, 'add_anchors')
  const appendShots = extractCompletedArrayObjects(stripped, 'append_shots')
  if (!summary && !updates.length && !addAnchors.length && !appendShots.length) {
    return null
  }
  return normalizePatchPlanObject(
    { summary, updates, add_anchors: addAnchors, append_shots: appendShots },
    context,
    false,
  )
}

/**
 * Validates selected patch items against the live canvas state & analyzed baselines.
 * Refuses to silently overwrite post-analysis manual edits, silently drop missing targets,
 * or silently rewire continuation shots when an upstream shot is unchecked or deleted.
 */
export function validateAndBuildDirectorPatchRequest(
  plan: CanvasPatchPlan,
  selectedItemIds: ReadonlySet<string>,
  board: Pick<CreativeCanvas, 'revision'>,
  doc: CanvasDocument,
  context?: CanvasGraphContext | null,
): DirectorPatchValidationResult {
  const liveNodeMap = new Map(doc.nodes.map(n => [n.id, n]))
  const liveOutgoing = context ? buildOutgoingEdgeMap(doc) : null

  const updates: CanvasDirectorNodeUpdateInput[] = []
  for (const u of plan.updates) {
    if (!selectedItemIds.has(u.itemId)) continue
    const live = liveNodeMap.get(u.nodeId)
    if (!live || live.kind !== u.kind) {
      return {
        ok: false,
        error: `节点「${u.originalTitle || u.ref}」已从画布移除或变更，无法应用旧方案，请重新分析。`,
      }
    }
    if (
      (live.title || '') !== u.originalTitle ||
      (live.prompt || '') !== u.originalPrompt ||
      live.color !== u.originalColor ||
      (u.originalFields && SHOT_FIELD_KEYS.some(key => live[key] !== u.originalFields?.[key]))
    ) {
      return {
        ok: false,
        error: `节点「${u.originalTitle || u.ref}」在分析后已被手动修改，为避免覆盖您的新编辑已阻止应用，请重新分析。`,
      }
    }
    updates.push({
      node_id: u.nodeId,
      ...u.nextFields,
      ...(u.nextTitle !== undefined ? { title: u.nextTitle } : {}),
      ...(u.nextPrompt !== undefined ? { prompt: u.nextPrompt } : {}),
      ...(u.nextColor !== undefined ? { color: u.nextColor } : {}),
    })
  }

  const selectedAnchors = plan.addAnchors.filter(a => selectedItemIds.has(a.itemId))
  const keptAnchorKeys = new Set(selectedAnchors.map(a => a.key))
  const addAnchors: CanvasDirectorAddAnchorInput[] = []
  for (const a of selectedAnchors) {
    for (let i = 0; i < a.attachToNodeIds.length; i++) {
      const targetId = a.attachToNodeIds[i]!
      const target = liveNodeMap.get(targetId)
      if (!target || (target.kind !== 'image' && target.kind !== 'video-draft')) {
        const label = a.attachToLabels[i] || '目标节点'
        return {
          ok: false,
          error: `新增设定「${a.title}」关联的「${label}」已从画布移除，请取消勾选该项或重新分析。`,
        }
      }
    }
    addAnchors.push({
      key: a.key,
      title: a.title,
      content: a.content,
      color: a.color,
      ...(a.attachToNodeIds.length ? { attach_to_node_ids: [...a.attachToNodeIds] } : {}),
    })
  }

  const appendShots: CanvasDirectorAppendShotInput[] = []
  const keptShotItemIds: string[] = []
  for (const s of plan.appendShots) {
    if (!selectedItemIds.has(s.itemId)) continue

    // Guard 1: continuation shot depending on an earlier shot in the same plan must never silently rewire.
    if (s.parentItemId) {
      const immediatePrevId = keptShotItemIds[keptShotItemIds.length - 1]
      if (!selectedItemIds.has(s.parentItemId) || immediatePrevId !== s.parentItemId) {
        return {
          ok: false,
          error: `「${s.title}」依赖前序续写「${s.parentLabel || '上一镜'}」，不能跳过前序直接改接；请同时勾选前序镜或取消勾选本项。`,
        }
      }
    }

    // Guard 2: shot attached to an existing canvas node must verify that source still exists & matches baseline.
    if (s.afterNodeId) {
      const source = liveNodeMap.get(s.afterNodeId)
      if (
        !source ||
        (source.kind !== 'image' && source.kind !== 'video' && source.kind !== 'video-draft')
      ) {
        return {
          ok: false,
          error: `「${s.title}」依赖的来源节点「${s.afterLabel || '原分镜'}」已从画布移除，为避免错连已阻止应用，请重新分析。`,
        }
      }
      const baseline = context?.nodeBaselines.get(s.afterNodeId)
      if (baseline) {
        const currentTargets = liveOutgoing?.get(s.afterNodeId) ?? []
        const currentUpstream = computeUpstreamLineageSignature(doc, s.afterNodeId)
        if (
          (source.title || '') !== baseline.title ||
          (source.prompt || '') !== baseline.prompt ||
          SHOT_FIELD_KEYS.some(key => source[key] !== baseline[key]) ||
          !sameStringList(currentTargets, baseline.outgoingEdgeTargets) ||
          currentUpstream !== baseline.upstreamSignature
        ) {
          return {
            ok: false,
            error: `「${s.title}」的来源节点「${s.afterLabel || source.title || '原分镜'}」或其上游素材链在分析后已发生变化，请重新分析后再续写。`,
          }
        }
      }
    }

    const anchorKeys = s.anchorKeys.filter(k => keptAnchorKeys.has(k))
    appendShots.push({
      ...(s.afterNodeId ? { after_node_id: s.afterNodeId } : {}),
      title: s.title,
      prompt: s.prompt,
      ...sanitizeShotFields(s),
      continuity: s.continuity,
      ...(anchorKeys.length ? { anchor_keys: anchorKeys } : {}),
    })
    keptShotItemIds.push(s.itemId)
  }

  if (!updates.length && !addAnchors.length && !appendShots.length) {
    return { ok: false, error: '请至少勾选 1 项调优或续写建议。' }
  }

  return {
    ok: true,
    request: {
      revision: board.revision,
      graph_version: 3,
      ...(updates.length ? { updates } : {}),
      ...(addAnchors.length ? { add_anchors: addAnchors } : {}),
      ...(appendShots.length ? { append_shots: appendShots } : {}),
    },
  }
}

export function toDirectorPatchRequest(
  plan: CanvasPatchPlan,
  selectedItemIds: ReadonlySet<string>,
  revision: number,
  validExistingNodeIds: ReadonlySet<string>,
): CanvasDirectorPatchRequest | null {
  const synthDoc: CanvasDocument = {
    viewport: { x: 0, y: 0, zoom: 1 },
    nodes: [
      ...plan.updates
        .filter(u => validExistingNodeIds.has(u.nodeId))
        .map(u => ({
          id: u.nodeId,
          kind: u.kind,
          x: 0,
          y: 0,
          title: u.originalTitle,
          prompt: u.originalPrompt,
          ...u.originalFields,
          color: u.originalColor,
        })),
      ...plan.addAnchors.flatMap(a =>
        a.attachToNodeIds
          .filter(id => validExistingNodeIds.has(id))
          .map(id => ({ id, kind: 'video-draft' as const, x: 0, y: 0 })),
      ),
      ...plan.appendShots
        .filter(s => Boolean(s.afterNodeId && validExistingNodeIds.has(s.afterNodeId)))
        .map(s => ({ id: s.afterNodeId!, kind: 'video-draft' as const, x: 0, y: 0 })),
    ].filter((node, idx, arr) => arr.findIndex(n => n.id === node.id) === idx),
    edges: [],
  }
  const result = validateAndBuildDirectorPatchRequest(
    plan,
    selectedItemIds,
    { revision },
    synthDoc,
    null,
  )
  return result.ok ? result.request : null
}
