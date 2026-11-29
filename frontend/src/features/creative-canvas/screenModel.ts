import type { Edge, Node } from '@xyflow/vue'
import type { VideoJob } from '@/features/video-studio/api'
import {
  branchLetter,
  findDerivedDraftNodes,
  findIncomingMediaEdges,
  findParentMediaEdge,
  isMediaEdgeKinds,
  resolveDraftLineage,
} from './document'
import type { CompareBranchEntry } from './BranchCompareModal.vue'
import type {
  CanvasAssetStatus,
  CanvasAttempt,
  CanvasDocument,
  CanvasEdgeRole,
  CanvasNodeDoc,
  CanvasTake,
  CanvasViewport,
  CreativeCanvas,
} from './types'

export interface FlowNodeData extends Record<string, unknown> {
  readonly node: CanvasNodeDoc
}

export interface FlowEdgeData extends Record<string, unknown> {
  readonly source: string
  readonly target: string
  readonly role?: CanvasEdgeRole
  readonly label?: string
  readonly locked: boolean
  readonly isMedia: boolean
}

export interface StoryboardShot {
  readonly shotNumber: number
  readonly nodeId: string
  readonly nodeTitle: string
  readonly prompt: string
  readonly takeLabel: string
  readonly job: VideoJob
}

export function edgeRoleLabel(role?: CanvasEdgeRole): string {
  if (role === 'last_frame') return '尾帧'
  if (role === 'reference') return '参考'
  if (role === 'first_frame') return '首帧'
  return ''
}

export function buildTakesForDraft(
  draft: CanvasNodeDoc,
  attempts: readonly CanvasAttempt[],
): CanvasTake[] {
  const mine = attempts
    .filter(item => item.node_id === draft.id)
    .slice()
    .sort((a, b) => Date.parse(a.created_at) - Date.parse(b.created_at))

  if (!mine.length) return []

  const pinnedExists = Boolean(
    draft.pinned_id && mine.some(item => item.request_id === draft.pinned_id),
  )
  const activeRequestId = pinnedExists
    ? draft.pinned_id!
    : mine[mine.length - 1].request_id

  return mine.map((item, index) => ({
    requestId: item.request_id,
    createdAt: item.created_at,
    unavailable: Boolean(item.unavailable),
    job: item.job,
    isPinned: item.request_id === draft.pinned_id,
    isActive: item.request_id === activeRequestId,
    takeNumber: index + 1,
  }))
}

export function activeTakeFromList(takes: readonly CanvasTake[]): CanvasTake | null {
  if (!takes.length) return null
  return takes.find(item => item.isActive) ?? takes[takes.length - 1] ?? null
}

export function buildBranchLabelMap(
  doc: CanvasDocument,
  attempts: readonly CanvasAttempt[] = [],
): Map<string, string> {
  const labels = new Map<string, string>()
  for (const node of doc.nodes) {
    if (node.kind === 'note' || node.kind === 'group') continue
    const derived = findDerivedDraftNodes(doc, node.id)
    if (!derived.length) continue
    const parentTakes = node.kind === 'video-draft' ? buildTakesForDraft(node, attempts) : []
    derived.forEach((draft, idx) => {
      const letter = branchLetter(idx)
      if (node.kind === 'image') {
        labels.set(draft.id, `分支 ${letter}`)
        return
      }
      if (node.kind === 'video') {
        labels.set(draft.id, derived.length > 1 ? `成片尾帧 · ${letter}` : '成片尾帧续镜')
        return
      }
      const edge = doc.edges.find(item => item.source === node.id && item.target === draft.id)
      if (edge?.take_id) {
        const matched = parentTakes.find(take => take.requestId === edge.take_id)
        const vTag = matched ? `v${matched.takeNumber}` : '成片'
        labels.set(draft.id, derived.length > 1 ? `${vTag} 尾帧 · ${letter}` : `${vTag} 尾帧续镜`)
      } else {
        labels.set(draft.id, derived.length > 1 ? `沿用素材 · ${letter}` : '沿用此镜素材')
      }
    })
  }
  return labels
}

export function buildBranchIndexMap(doc: CanvasDocument): Map<string, number> {
  const indices = new Map<string, number>()
  for (const node of doc.nodes) {
    if (node.kind === 'note' || node.kind === 'group') continue
    const derived = findDerivedDraftNodes(doc, node.id)
    derived.forEach((draft, idx) => {
      indices.set(draft.id, idx)
    })
  }
  return indices
}

export function buildCompareEntries(
  doc: CanvasDocument,
  parentNodeId: string,
  attempts: readonly CanvasAttempt[],
): CompareBranchEntry[] {
  const drafts = findDerivedDraftNodes(doc, parentNodeId)
  return drafts.map(node => {
    const takes = buildTakesForDraft(node, attempts)
    return {
      node,
      takes,
      activeTake: activeTakeFromList(takes),
    }
  })
}

export function describeDraftProvenance(
  doc: CanvasDocument,
  draftId: string,
  attempts: readonly CanvasAttempt[],
): {
  readonly badge: string
  readonly detail: string
  readonly mode: ReturnType<typeof resolveDraftLineage>['mode']
} {
  const lineage = resolveDraftLineage(doc, draftId)
  if (lineage.mode === 'direct-image' && lineage.parentNode) {
    const idx = (lineage.parentNode.image?.index ?? 0) + 1
    return {
      mode: lineage.mode,
      badge: `原图第 ${idx} 张`,
      detail: `基于「${lineage.parentNode.title || '图片原图'}」（第 ${idx} 张），原图保持不动`,
    }
  }
  if (lineage.mode === 'take-tail' && lineage.parentNode) {
    const takes = buildTakesForDraft(lineage.parentNode, attempts)
    const matched = takes.find(item => item.requestId === lineage.takeId)
    const vTag = matched ? `v${matched.takeNumber}` : '已固定版本'
    return {
      mode: lineage.mode,
      badge: `用 ${vTag} 成片尾帧续镜`,
      detail: `已固定「${lineage.parentNode.title || '上一镜'}」的 ${vTag} 成片尾帧，父节点后续切换版本不会改变本镜输入`,
    }
  }
  if (lineage.mode === 'imported-video-tail' && lineage.parentNode) {
    return {
      mode: lineage.mode,
      badge: '用视频成片尾帧续镜',
      detail: `基于「${lineage.parentNode.title || '视频作品'}」尾帧续接下一镜，确认生成时本机提取 PNG`,
    }
  }
  if (lineage.mode === 'inherit-input' && lineage.parentNode) {
    const sub = lineage.image
      ? `（沿用「${lineage.originNode?.title || '上游原图'}」第 ${lineage.image.index + 1} 张）`
      : lineage.videoId
        ? `（沿用上游已固定成片尾帧）`
        : '（沿用纯文字构思）'
    return {
      mode: lineage.mode,
      badge: '沿用此镜素材',
      detail: `沿用「${lineage.parentNode.title || '上一镜'}」的输入素材${sub}，父节点后续出片不会改变本镜`,
    }
  }
  return {
    mode: 'none',
    badge: '纯文字草稿',
    detail: '无关联图片或视频输入，直接由文字描述生成镜头',
  }
}

export function toFlowNodes(
  doc: CanvasDocument,
  selectedId: string | null,
): Node<FlowNodeData>[] {
  return doc.nodes.map(node => ({
    id: node.id,
    type: node.kind,
    position: { x: node.x, y: node.y },
    selected: node.id === selectedId,
    ...(node.kind === 'group' ? { zIndex: -1, class: 'cc-flow-node-group' } : {}),
    data: { node },
  }))
}

export function reconcileFlowNodes(
  current: readonly Node<FlowNodeData>[],
  doc: CanvasDocument,
  selectedId: string | null,
  multiSelectedIds?: ReadonlySet<string>,
): Node<FlowNodeData>[] {
  const existingById = new Map<string, Node<FlowNodeData>>()
  for (const item of current) {
    existingById.set(item.id, item)
  }
  return doc.nodes.map(docNode => {
    const prev = existingById.get(docNode.id)
    const selected = multiSelectedIds?.size
      ? multiSelectedIds.has(docNode.id)
      : docNode.id === selectedId
    const groupExtras = docNode.kind === 'group'
      ? { zIndex: -1, class: 'cc-flow-node-group' }
      : { zIndex: undefined, class: undefined }
    if (!prev) {
      return {
        id: docNode.id,
        type: docNode.kind,
        position: { x: docNode.x, y: docNode.y },
        selected,
        ...(docNode.kind === 'group' ? { zIndex: -1, class: 'cc-flow-node-group' } : {}),
        data: { node: docNode },
      }
    }
    const keepPosition =
      Boolean(prev.dragging) ||
      (prev.position.x === docNode.x && prev.position.y === docNode.y)
    return {
      ...prev,
      ...groupExtras,
      type: docNode.kind,
      position: keepPosition ? prev.position : { x: docNode.x, y: docNode.y },
      selected,
      data: { node: docNode },
    }
  })
}

export function toFlowEdges(
  doc: CanvasDocument,
  selectedId: string | null,
  branchLabels: ReadonlyMap<string, string>,
  branchIndices?: ReadonlyMap<string, number>,
  attempts?: readonly CanvasAttempt[],
  selectedEdgeId?: string | null,
): Edge<FlowEdgeData>[] {
  const indices = branchIndices ?? buildBranchIndexMap(doc)
  const nodeKindById = new Map(doc.nodes.map(n => [n.id, n.kind] as const))
  const boundDraftIds = new Set((attempts ?? []).map(a => a.node_id))
  return doc.edges.map(edge => {
    const id = `${edge.source}->${edge.target}`
    const active = selectedId === edge.source || selectedId === edge.target || selectedEdgeId === id
    const srcKind = nodeKindById.get(edge.source)
    const dstKind = nodeKindById.get(edge.target)
    const isBranchEdge = Boolean(srcKind && dstKind && isMediaEdgeKinds(srcKind, dstKind))
    const isContinuationEdge = isBranchEdge && srcKind !== 'image'
    const branchIdx = indices.get(edge.target)
    const incomingMediaCount = isBranchEdge ? findIncomingMediaEdges(doc, edge.target).length : 0
    const explicitRoleTag = edge.role === 'last_frame'
      ? '尾帧'
      : edge.role === 'reference'
        ? '参考图'
        : incomingMediaCount > 1 && (!edge.role || edge.role === 'first_frame')
          ? '首帧'
          : ''
    const baseLabel = edge.role === 'last_frame' || edge.role === 'reference'
      ? explicitRoleTag
      : [explicitRoleTag, branchLabels.get(edge.target)].filter(Boolean).join(' · ')
    const classes = ['cc-edge', isBranchEdge ? 'cc-edge-branch' : 'cc-edge-note']
    if (isContinuationEdge) {
      classes.push(edge.take_id ? 'cc-edge-tail' : 'cc-edge-inherit')
    }
    if (edge.role === 'last_frame') {
      classes.push('cc-edge-role-last')
    } else if (edge.role === 'reference') {
      classes.push('cc-edge-role-ref')
    }
    if (isBranchEdge && branchIdx !== undefined) {
      classes.push(`cc-branch-${branchIdx % 4}`)
    }
    if (active) classes.push('is-active')
    const locked = isBranchEdge && boundDraftIds.has(edge.target)
    return {
      id,
      type: 'canvas',
      source: edge.source,
      target: edge.target,
      label: baseLabel || undefined,
      selected: selectedEdgeId === id,
      class: classes.join(' '),
      selectable: true,
      data: {
        source: edge.source,
        target: edge.target,
        role: edge.role,
        label: baseLabel || undefined,
        locked,
        isMedia: isBranchEdge,
      },
    }
  })
}

export function reconcileFlowEdges(
  current: readonly Edge[],
  doc: CanvasDocument,
  selectedId: string | null,
  branchLabels: ReadonlyMap<string, string>,
  branchIndices?: ReadonlyMap<string, number>,
  attempts?: readonly CanvasAttempt[],
  selectedEdgeId?: string | null,
): Edge<FlowEdgeData>[] {
  const existingById = new Map<string, Edge>()
  for (const item of current) {
    existingById.set(item.id, item)
  }
  return toFlowEdges(doc, selectedId, branchLabels, branchIndices, attempts, selectedEdgeId).map(
    (next): Edge<FlowEdgeData> => {
      const prev = existingById.get(next.id)
      if (!prev) return next
      return {
        ...prev,
        ...next,
        data: next.data,
      } as Edge<FlowEdgeData>
    },
  )
}

export function hasInFlightBoardVideoJobs(board: CreativeCanvas | null): boolean {
  if (!board) return false
  const isPending = (status?: VideoJob['status']) =>
    status === 'submitting' || status === 'queued' || status === 'running'
  for (const status of Object.values(board.assets)) {
    if (status?.available !== false && isPending(status?.job?.status)) return true
  }
  for (const attempt of board.attempts) {
    if (!attempt.unavailable && isPending(attempt.job?.status)) return true
  }
  return false
}

export function buildStoryboardChain(
  doc: CanvasDocument,
  attempts: readonly CanvasAttempt[],
  assets: Readonly<Record<string, CanvasAssetStatus>>,
  preferredNodeId?: string | null,
): StoryboardShot[] {
  const playableNodes = doc.nodes.filter(n => n.kind === 'video' || n.kind === 'video-draft')
  if (playableNodes.length < 2) return []

  const nodeById = new Map(doc.nodes.map(n => [n.id, n] as const))
  const completedShotByNode = new Map<string, Omit<StoryboardShot, 'shotNumber'>>()
  for (const node of playableNodes) {
    if (node.kind === 'video') {
      const asset = assets[node.id]
      if (asset?.available === true && asset.job?.status === 'completed') {
        completedShotByNode.set(node.id, {
          nodeId: node.id,
          nodeTitle: node.title || '视频作品',
          prompt: node.prompt || '',
          takeLabel: '导入成片',
          job: asset.job,
        })
      }
    } else {
      const takes = buildTakesForDraft(node, attempts)
      const active = activeTakeFromList(takes)
      if (active && !active.unavailable && active.job?.status === 'completed') {
        completedShotByNode.set(node.id, {
          nodeId: node.id,
          nodeTitle: node.title || '视频分镜',
          prompt: node.prompt || '',
          takeLabel: `v${active.takeNumber}${active.isPinned ? ' · 已固定' : ''}`,
          job: active.job,
        })
      }
    }
  }
  if (completedShotByNode.size < 2) return []

  // Only genuine sequential continuation edges (video/video-draft -> video-draft, excluding reference/last_frame roles)
  // belong to a linear storyboard reel. Parallel A/B branches off the same image are alternatives for Branch Compare.
  const contOut = new Map<string, string[]>()
  const contIn = new Map<string, number>()
  const contUndirected = new Map<string, Set<string>>()
  let continuationEdgeCount = 0
  for (const n of playableNodes) {
    contOut.set(n.id, [])
    contIn.set(n.id, 0)
    contUndirected.set(n.id, new Set())
  }
  for (const edge of doc.edges) {
    if (edge.role === 'last_frame' || edge.role === 'reference') continue
    const src = nodeById.get(edge.source)
    const dst = nodeById.get(edge.target)
    if (!src || !dst) continue
    if ((src.kind !== 'video' && src.kind !== 'video-draft') || dst.kind !== 'video-draft') continue
    contOut.get(src.id)!.push(dst.id)
    contIn.set(dst.id, (contIn.get(dst.id) ?? 0) + 1)
    contUndirected.get(src.id)!.add(dst.id)
    contUndirected.get(dst.id)!.add(src.id)
    continuationEdgeCount += 1
  }
  if (continuationEdgeCount === 0) return []

  const comparePos = (aId: string, bId: string) => {
    const a = nodeById.get(aId)!
    const b = nodeById.get(bId)!
    return (a.y - b.y) || (a.x - b.x)
  }

  // Partition playable nodes that participate in at least one continuation edge into connected components.
  const visitedComp = new Set<string>()
  const components: string[][] = []
  const sortedPlayableIds = [...playableNodes]
    .filter(n => (contUndirected.get(n.id)?.size ?? 0) > 0)
    .sort((a, b) => (a.y - b.y) || (a.x - b.x))
    .map(n => n.id)

  for (const startId of sortedPlayableIds) {
    if (visitedComp.has(startId)) continue
    const comp: string[] = []
    const queue = [startId]
    visitedComp.add(startId)
    while (queue.length) {
      const curr = queue.shift()!
      comp.push(curr)
      for (const nb of contUndirected.get(curr) ?? []) {
        if (!visitedComp.has(nb)) {
          visitedComp.add(nb)
          queue.push(nb)
        }
      }
    }
    components.push(comp)
  }

  // If the user selected a node inside one continuation component, prioritize that component.
  if (preferredNodeId) {
    const matchIdx = components.findIndex(c => c.includes(preferredNodeId))
    if (matchIdx > 0) {
      const [picked] = components.splice(matchIdx, 1)
      components.unshift(picked!)
    }
  }

  // Within a component, if a node branches into parallel continuation alternatives, pick one coherent linear branch
  // (preferring the branch containing preferredNodeId, otherwise the deepest completed branch).
  const subtreeHasPreferred = (rootId: string, seen = new Set<string>()): boolean => {
    if (!preferredNodeId) return false
    if (rootId === preferredNodeId) return true
    if (seen.has(rootId)) return false
    seen.add(rootId)
    return (contOut.get(rootId) ?? []).some(child => subtreeHasPreferred(child, seen))
  }
  const bestCompletedDepth = (rootId: string, seen = new Set<string>()): number => {
    if (seen.has(rootId)) return 0
    seen.add(rootId)
    const selfScore = completedShotByNode.has(rootId) ? 1 : 0
    let maxChild = 0
    for (const child of contOut.get(rootId) ?? []) {
      maxChild = Math.max(maxChild, bestCompletedDepth(child, new Set(seen)))
    }
    return selfScore + maxChild
  }

  const orderedIds: string[] = []
  for (const comp of components) {
    const compSet = new Set(comp)
    const indeg = new Map<string, number>()
    for (const id of comp) indeg.set(id, 0)
    // Select primary linear edges per parent (when a node fans out into parallel continuations, pick one active line)
    const activeOut = new Map<string, string[]>()
    for (const id of comp) {
      const rawChildren = (contOut.get(id) ?? []).filter(cid => compSet.has(cid))
      let chosen = rawChildren
      if (rawChildren.length > 1) {
        const sortedChildren = [...rawChildren].sort((a, b) => {
          const prefDiff = Number(subtreeHasPreferred(b)) - Number(subtreeHasPreferred(a))
          if (prefDiff !== 0) return prefDiff
          const depthDiff = bestCompletedDepth(b) - bestCompletedDepth(a)
          if (depthDiff !== 0) return depthDiff
          return comparePos(a, b)
        })
        chosen = [sortedChildren[0]!]
      }
      activeOut.set(id, chosen)
      for (const cid of chosen) {
        indeg.set(cid, (indeg.get(cid) ?? 0) + 1)
      }
    }

    // Reachable from component roots (nodes with original in-degree 0 in comp) via chosen linear edges
    const roots = comp.filter(id => (contIn.get(id) ?? 0) === 0).sort(comparePos)
    const reachable = new Set<string>()
    const stack = [...roots]
    while (stack.length) {
      const cur = stack.pop()!
      if (reachable.has(cur)) continue
      reachable.add(cur)
      for (const nxt of activeOut.get(cur) ?? []) stack.push(nxt)
    }

    // Kahn topological sort over reachable nodes
    const kahnIn = new Map<string, number>()
    for (const id of reachable) kahnIn.set(id, 0)
    for (const id of reachable) {
      for (const nxt of activeOut.get(id) ?? []) {
        if (reachable.has(nxt)) kahnIn.set(nxt, (kahnIn.get(nxt) ?? 0) + 1)
      }
    }
    const ready = Array.from(reachable)
      .filter(id => (kahnIn.get(id) ?? 0) === 0)
      .sort(comparePos)
    while (ready.length) {
      const cur = ready.shift()!
      orderedIds.push(cur)
      for (const nxt of activeOut.get(cur) ?? []) {
        if (!reachable.has(nxt)) continue
        const rem = (kahnIn.get(nxt) ?? 1) - 1
        kahnIn.set(nxt, rem)
        if (rem === 0) {
          ready.push(nxt)
          ready.sort(comparePos)
        }
      }
    }
  }

  const shots: StoryboardShot[] = []
  for (const id of orderedIds) {
    const shot = completedShotByNode.get(id)
    if (!shot) continue
    shots.push({
      shotNumber: shots.length + 1,
      ...shot,
    })
  }
  return shots.length >= 2 ? shots : []
}

export function collectBoardVideoJobs(board: CreativeCanvas | null): VideoJob[] {
  if (!board) return []
  const byId = new Map<string, VideoJob>()
  for (const status of Object.values(board.assets)) {
    if (status?.available !== false && status?.job) {
      byId.set(status.job.id, status.job)
    }
  }
  for (const attempt of board.attempts) {
    if (!attempt.unavailable && attempt.job) {
      byId.set(attempt.job.id, attempt.job)
    }
  }
  return Array.from(byId.values())
}

export function isViewportEqual(a: CanvasViewport, b: CanvasViewport): boolean {
  return (
    Math.abs(a.x - b.x) < 0.5 &&
    Math.abs(a.y - b.y) < 0.5 &&
    Math.abs(a.zoom - b.zoom) < 0.002
  )
}

export function resolveCompareImageId(
  doc: CanvasDocument,
  selectedNodeId: string | null,
): string | null {
  if (selectedNodeId) {
    const selected = doc.nodes.find(n => n.id === selectedNodeId)
    if (selected && selected.kind !== 'note' && findDerivedDraftNodes(doc, selected.id).length > 0) {
      return selected.id
    }
    if (selected?.kind === 'video-draft') {
      const parent = findParentMediaEdge(doc, selected.id)
      if (parent) return parent.sourceNode.id
    }
    if (selected?.kind === 'image') return selected.id
  }
  const parentWithChildren = doc.nodes.find(
    n => n.kind !== 'note' && findDerivedDraftNodes(doc, n.id).length > 0,
  )
  if (parentWithChildren) return parentWithChildren.id
  const firstImage = doc.nodes.find(n => n.kind === 'image')
  return firstImage?.id ?? null
}

const kindSearchNames: Readonly<Record<CanvasNodeDoc['kind'], string>> = {
  image: '图片原图 生图作品',
  video: '视频作品 导入视频',
  'video-draft': '视频草稿 分镜 续镜',
  note: '灵感便签 笔记',
  group: '分组框 章节 区域',
}

export function searchCanvasNodes(
  doc: CanvasDocument,
  query: string,
  branchLabels?: ReadonlyMap<string, string>,
): CanvasNodeDoc[] {
  const q = query.trim().toLowerCase()
  if (!q) return [...doc.nodes]
  return doc.nodes.filter(node => {
    const title = (node.title || '').toLowerCase()
    const prompt = (node.prompt || '').toLowerCase()
    const branch = (branchLabels?.get(node.id) || '').toLowerCase()
    const kindName = kindSearchNames[node.kind].toLowerCase()
    return title.includes(q) || prompt.includes(q) || branch.includes(q) || kindName.includes(q)
  })
}

const boardTimeFormat = new Intl.DateTimeFormat('zh-CN', {
  month: 'short',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
})

export function formatBoardTime(iso: string): string {
  const date = new Date(iso)
  return Number.isNaN(date.getTime()) ? iso : boardTimeFormat.format(date)
}
