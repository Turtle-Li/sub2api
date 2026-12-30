import type { Ref } from 'vue'
import {
  branchLetter,
  canRemoveEdge,
  canRemoveNodes,
  computeAutoLayout,
  createCanvasUuid,
  DEFAULT_GROUP_WIDTH,
  DEFAULT_NODE_HEIGHT,
  findDerivedDraftNodes,
  finiteNumber,
  getNodeDimensions,
  isCanvasEdgeRole,
  isCanvasNodeColor,
  isCanvasUuid,
  isMediaEdgeKinds,
  isValidCanvasConnection,
  MAX_CANVAS_EDGES,
  MAX_CANVAS_NODES,
  MAX_NODE_HEIGHT,
  MAX_NARRATION_LENGTH,
  MAX_NODE_TITLE_LENGTH,
  MAX_NODE_WIDTH,
  MAX_PROMPT_LENGTH,
  MIN_NODE_HEIGHT,
  MIN_NODE_WIDTH,
  resolveDraftLineage,
  resolveNextMediaRole,
  sanitizeDocument,
  SHOT_FIELD_KEYS,
  sanitizeImageLocator,
  sanitizeViewport,
  sliceUnicodeCodePoints,
} from './document'
import type {
  CanvasCharacterRef,
  CanvasDocument,
  CanvasEdgeDoc,
  CanvasEdgeRole,
  CanvasNodeColor,
  CanvasNodeDoc,
  CanvasViewport,
  CanvasShotFields,
  CreativeCanvas,
} from './types'
import type { CharacterCardBundle } from '@/types/digitalAsset'
import { formatStoryboardPrompt, parseStoryboardLines } from '@/features/gallery/promptFormat'
import { isUsableTake, placeNewCanvasNode, resolveContinuationTake, resolveDraftTakes } from './upstreamAdapter'

export function buildStoryboardDocumentFromPrompt(
  input: {
    readonly title?: string
    readonly prompt: string
  },
  existingNodes: readonly CanvasNodeDoc[] = [],
  existingEdges: readonly CanvasEdgeDoc[] = [],
): {
  readonly nodes: CanvasNodeDoc[]
  readonly edges: CanvasEdgeDoc[]
  readonly groupId?: string
  readonly nodeIds: string[]
  readonly shotCount: number
} | null {
  const formatted = formatStoryboardPrompt(input.prompt).trim()
  if (!formatted) return null

  const lines = parseStoryboardLines(formatted)
  const timedShots = lines.filter((l): l is { readonly timecode: string; readonly text: string } => Boolean(l.timecode))
  const prefixLines = lines.filter(l => !l.timecode).map(l => l.text).filter(Boolean)
  const prefixText = prefixLines.join('\n').trim()

  let anchorX = 96
  let anchorY = 112
  if (existingNodes.length > 0) {
    let maxBottom = -Infinity
    let minLeft = Infinity
    for (const node of existingNodes) {
      const dims = getNodeDimensions(node)
      if (node.y + dims.height > maxBottom) maxBottom = node.y + dims.height
      if (node.x < minLeft) minLeft = node.x
    }
    anchorX = Number.isFinite(minLeft) ? Math.max(48, Math.round(minLeft)) : 96
    anchorY = Number.isFinite(maxBottom) ? Math.round(maxBottom + 96) : 112
  }

  const baseTitle = (input.title || '同款分镜草稿').trim().slice(0, MAX_NODE_TITLE_LENGTH) || '同款分镜草稿'

  if (timedShots.length >= 2) {
    const maxShotNodes = Math.max(0, MAX_CANVAS_NODES - existingNodes.length - 2)
    const shotsToCreate = timedShots.slice(0, Math.min(timedShots.length, Math.max(2, maxShotNodes)))
    if (existingNodes.length + shotsToCreate.length > MAX_CANVAS_NODES) return null

    const addedNodes: CanvasNodeDoc[] = []
    const addedEdges: CanvasEdgeDoc[] = []
    const shotNodeIds: string[] = []
    const colStep = 360
    const innerPadX = 28
    const innerPadTop = 64
    const innerPadBottom = 36

    const includePrefixNote = Boolean(prefixText) && existingNodes.length + shotsToCreate.length + 2 <= MAX_CANVAS_NODES
    const totalCols = shotsToCreate.length + (includePrefixNote ? 1 : 0)
    const groupId = existingNodes.length + shotsToCreate.length + (includePrefixNote ? 2 : 1) <= MAX_CANVAS_NODES
      ? createCanvasUuid()
      : undefined

    if (groupId) {
      const groupWidth = Math.max(DEFAULT_GROUP_WIDTH, innerPadX * 2 + totalCols * colStep - 44)
      const groupHeight = Math.max(DEFAULT_NODE_HEIGHT.group, innerPadTop + DEFAULT_NODE_HEIGHT['video-draft'] + innerPadBottom)
      addedNodes.push({
        id: groupId,
        kind: 'group',
        x: anchorX,
        y: anchorY,
        title: `${baseTitle} · 分镜拆解`.slice(0, MAX_NODE_TITLE_LENGTH),
        width: groupWidth,
        height: groupHeight,
        color: 'teal',
      })
    }

    let cursorX = anchorX + (groupId ? innerPadX : 0)
    const nodeY = anchorY + (groupId ? innerPadTop : 0)

    if (includePrefixNote) {
      addedNodes.push({
        id: createCanvasUuid(),
        kind: 'note',
        x: cursorX,
        y: nodeY,
        title: '全局画风与基调',
        prompt: sliceUnicodeCodePoints(prefixText, MAX_PROMPT_LENGTH),
        color: 'blue',
      })
      cursorX += colStep
    }

    let prevShotId = ''
    for (let i = 0; i < shotsToCreate.length; i += 1) {
      const shot = shotsToCreate[i]
      const shotId = createCanvasUuid()
      const cleanMarker = shot.timecode.replace(/[:：]\s*$/, '').trim()
      const sep = /[\u4e00-\u9fa5]/.test(cleanMarker) ? '：' : ': '
      const shotTitle = `镜 ${i + 1}${cleanMarker ? ` · ${cleanMarker}` : ''}`.slice(0, MAX_NODE_TITLE_LENGTH)
      const shotPrompt = prefixText
        ? `${prefixText}\n${cleanMarker}${sep}${shot.text}`
        : `${cleanMarker}${sep}${shot.text}`
      addedNodes.push({
        id: shotId,
        kind: 'video-draft',
        x: cursorX,
        y: nodeY,
        title: shotTitle,
        prompt: sliceUnicodeCodePoints(shotPrompt.trim(), MAX_PROMPT_LENGTH),
      })
      shotNodeIds.push(shotId)
      if (prevShotId && existingEdges.length + addedEdges.length < MAX_CANVAS_EDGES) {
        addedEdges.push({ source: prevShotId, target: shotId })
      }
      prevShotId = shotId
      cursorX += colStep
    }

    return { nodes: addedNodes, edges: addedEdges, groupId, nodeIds: shotNodeIds, shotCount: shotNodeIds.length }
  }

  if (existingNodes.length >= MAX_CANVAS_NODES) return null
  const id = createCanvasUuid()
  const draftNode: CanvasNodeDoc = {
    id,
    kind: 'video-draft',
    x: anchorX,
    y: anchorY,
    title: baseTitle,
    prompt: sliceUnicodeCodePoints(formatted, MAX_PROMPT_LENGTH),
  }
  return { nodes: [draftNode], edges: [], nodeIds: [id], shotCount: 1 }
}

export function isCanvasDirty(
  board: CreativeCanvas | null,
  doc: CanvasDocument,
  title: string,
): boolean {
  if (!board) return false
  if (title !== board.title) return true
  return JSON.stringify(sanitizeDocument(doc)) !== JSON.stringify(board.document)
}

export function useCanvasDocOps(
  board: Ref<CreativeCanvas | null>,
  doc: Ref<CanvasDocument>,
  commit: () => void,
) {
  function canSourceNodeBranch(currentBoard: CreativeCanvas, currentDoc: CanvasDocument, sourceNode: CanvasNodeDoc): {
    readonly ok: boolean
    readonly takeId?: string
    readonly takeNumber?: number
  } {
    if (sourceNode.kind === 'image') {
      if (!sanitizeImageLocator(sourceNode.image)) return { ok: false }
      if (currentBoard.assets[sourceNode.id]?.available !== true) return { ok: false }
      return { ok: true }
    }
    if (sourceNode.kind === 'video') {
      if (!isCanvasUuid(sourceNode.video_id)) return { ok: false }
      const asset = currentBoard.assets[sourceNode.id]
      if (asset?.available !== true || asset.job?.status !== 'completed') return { ok: false }
      return { ok: true }
    }
    if (sourceNode.kind === 'video-draft') {
      const take = resolveContinuationTake(sourceNode, currentBoard.attempts)
      if (take && isCanvasUuid(take.requestId)) {
        return { ok: true, takeId: take.requestId, takeNumber: take.takeNumber }
      }
      // Unrendered draft: inherits sourceNode's input, unless that upstream input is known unavailable.
      const lineage = resolveDraftLineage(currentDoc, sourceNode.id)
      if (lineage.mode === 'direct-image' && lineage.parentNode) {
        if (currentBoard.assets[lineage.parentNode.id]?.available !== true) return { ok: false }
      } else if (lineage.continuation) {
        if (currentBoard.inputs && currentBoard.inputs[sourceNode.id]?.available === false) {
          return { ok: false }
        }
      }
      return { ok: true }
    }
    return { ok: false }
  }

  function newDraft(sourceNodeId: string, at?: { x: number; y: number }): string | null {
    if (!board.value) return null
    const current = doc.value
    if (current.nodes.length >= MAX_CANVAS_NODES || current.edges.length >= MAX_CANVAS_EDGES) {
      return null
    }
    const sourceNode = current.nodes.find(
      n => n.id === sourceNodeId && (n.kind === 'image' || n.kind === 'video' || n.kind === 'video-draft'),
    )
    if (!sourceNode) return null
    const check = canSourceNodeBranch(board.value, current, sourceNode)
    if (!check.ok) return null

    const pos = placeNewCanvasNode({
      existingNodes: current.nodes,
      anchorNode: sourceNode,
      explicitDropPosition: at ?? null,
      kind: 'video-draft',
    })
    const count = findDerivedDraftNodes(current, sourceNodeId).length
    const letter = branchLetter(count)
    const title =
      sourceNode.kind === 'image'
        ? `视频分支 ${letter}`
        : sourceNode.kind === 'video'
          ? `续镜 ${letter} · 成片尾帧`
          : check.takeId
            ? `续镜 ${letter} · v${check.takeNumber ?? 1} 尾帧`
            : `续镜 ${letter} · 沿用素材`

    const id = createCanvasUuid()
    const draftNode: CanvasNodeDoc = {
      id,
      kind: 'video-draft',
      x: pos.x,
      y: pos.y,
      title,
    }
    const edge: CanvasEdgeDoc = check.takeId
      ? { source: sourceNodeId, target: id, take_id: check.takeId }
      : { source: sourceNodeId, target: id }

    doc.value = sanitizeDocument({
      ...current,
      nodes: [...current.nodes, draftNode],
      edges: [...current.edges, edge],
    })
    commit()
    return id
  }

  function addRootDraft(at?: { x: number; y: number }): string | null {
    if (!board.value) return null
    const current = doc.value
    if (current.nodes.length >= MAX_CANVAS_NODES) return null
    const pos = placeNewCanvasNode({
      existingNodes: current.nodes,
      explicitDropPosition: at ?? null,
      kind: 'video-draft',
    })
    const id = createCanvasUuid()
    const draftNode: CanvasNodeDoc = {
      id,
      kind: 'video-draft',
      x: pos.x,
      y: pos.y,
      title: '纯文字分镜草稿',
    }
    doc.value = sanitizeDocument({
      ...current,
      nodes: [...current.nodes, draftNode],
      edges: current.edges,
    })
    commit()
    return id
  }

  function addNote(at?: { x: number; y: number }, content?: Pick<CanvasNodeDoc, 'title' | 'prompt' | 'color'>): string | null {
    if (!board.value) return null
    const current = doc.value
    if (current.nodes.length >= MAX_CANVAS_NODES) return null
    const pos = placeNewCanvasNode({
      existingNodes: current.nodes,
      explicitDropPosition: at ?? null,
      kind: 'note',
    })
    const id = createCanvasUuid()
    const noteNode: CanvasNodeDoc = { id, kind: 'note', x: pos.x, y: pos.y, title: '便签', ...content }
    doc.value = sanitizeDocument({
      ...current,
      nodes: [...current.nodes, noteNode],
      edges: current.edges,
    })
    commit()
    return id
  }

  function addCharacterAnchorNote(bundle: CharacterCardBundle, at?: { x: number; y: number }): string | null {
    if (!board.value || !bundle?.asset?.id) return null
    const current = doc.value
    if (current.nodes.length >= MAX_CANVAS_NODES) return null
    const pos = placeNewCanvasNode({
      existingNodes: current.nodes,
      explicitDropPosition: at ?? null,
      kind: 'note',
    })
    const id = createCanvasUuid()
    const token = bundle.mention_token || (bundle.handle ? `@${bundle.handle}` : '')
    const title = `角色 · ${bundle.asset.name}${token ? ` (${token})` : ''}`.slice(0, MAX_NODE_TITLE_LENGTH)
    const prompt = (bundle.appearance_prompt || bundle.prompt_snippet || bundle.role_title || bundle.asset.name).trim()
    const noteNode: CanvasNodeDoc = {
      id,
      kind: 'note',
      x: pos.x,
      y: pos.y,
      title,
      prompt,
      color: 'violet',
      character_ref: bundle.asset.id,
      characters: [
        {
          character_id: bundle.asset.id,
          ...(bundle.handle ? { handle: bundle.handle } : {}),
          ...(bundle.asset.name ? { name: bundle.asset.name } : {}),
          ...(bundle.voice?.accessible && bundle.voice?.voice_id ? { voice_id: bundle.voice.voice_id } : {}),
        },
      ],
    }
    doc.value = sanitizeDocument({
      ...current,
      nodes: [...current.nodes, noteNode],
      edges: current.edges,
    })
    commit()
    return id
  }

  function updateNodeCharacters(id: string, characters: readonly CanvasCharacterRef[]): boolean {
    if (!board.value) return false
    const current = doc.value
    const target = current.nodes.find(n => n.id === id && n.kind !== 'group')
    if (!target) return false
    const nextChars = characters.slice(0, 4)
    const nodes = current.nodes.map(n =>
      n.id === id ? { ...n, characters: nextChars.length ? nextChars : undefined } : n,
    )
    doc.value = sanitizeDocument({ ...current, nodes })
    commit()
    return true
  }

  function addImageNode(
    image: { readonly route: number; readonly batchId: string; readonly itemId: string; readonly index: number },
    title?: string,
    at?: { x: number; y: number },
  ): string | null {
    if (!board.value) return null
    const cleanImage = sanitizeImageLocator(image)
    if (!cleanImage) return null
    const current = doc.value
    if (current.nodes.length >= MAX_CANVAS_NODES) return null
    const pos = placeNewCanvasNode({
      existingNodes: current.nodes,
      explicitDropPosition: at ?? null,
      kind: 'image',
    })
    const id = createCanvasUuid()
    const imageNode: CanvasNodeDoc = {
      id,
      kind: 'image',
      x: pos.x,
      y: pos.y,
      title: (title || '生图原图').trim().slice(0, MAX_NODE_TITLE_LENGTH) || '生图原图',
      image: cleanImage,
    }
    doc.value = sanitizeDocument({
      ...current,
      nodes: [...current.nodes, imageNode],
      edges: current.edges,
    })
    commit()
    return id
  }

  function addVideoNode(videoId: string, title?: string, at?: { x: number; y: number }): string | null {
    if (!board.value || !isCanvasUuid(videoId)) return null
    const current = doc.value
    if (current.nodes.length >= MAX_CANVAS_NODES) return null
    const pos = placeNewCanvasNode({
      existingNodes: current.nodes,
      explicitDropPosition: at ?? null,
      kind: 'video',
    })
    const id = createCanvasUuid()
    const videoNode: CanvasNodeDoc = {
      id,
      kind: 'video',
      x: pos.x,
      y: pos.y,
      title: (title || '视频成片').trim().slice(0, MAX_NODE_TITLE_LENGTH) || '视频成片',
      video_id: videoId,
    }
    doc.value = sanitizeDocument({
      ...current,
      nodes: [...current.nodes, videoNode],
      edges: current.edges,
    })
    commit()
    return id
  }

  function addGroup(at?: { x: number; y: number }, color: CanvasNodeColor = 'teal'): string | null {
    if (!board.value) return null
    const current = doc.value
    if (current.nodes.length >= MAX_CANVAS_NODES) return null
    const pos = at
      ? { x: Math.round(finiteNumber(at.x, 80)), y: Math.round(finiteNumber(at.y, 80)) }
      : placeNewCanvasNode({
          existingNodes: current.nodes,
          explicitDropPosition: null,
          kind: 'group',
        })
    const id = createCanvasUuid()
    const groupNode: CanvasNodeDoc = {
      id,
      kind: 'group',
      x: pos.x,
      y: pos.y,
      title: '区域标注',
      width: DEFAULT_GROUP_WIDTH,
      height: DEFAULT_NODE_HEIGHT.group,
      color,
    }
    doc.value = sanitizeDocument({
      ...current,
      nodes: [...current.nodes, groupNode],
      edges: current.edges,
    })
    commit()
    return id
  }

  function updateNodeStyle(
    id: string,
    patch: { color?: CanvasNodeColor | ''; width?: number; height?: number },
    shouldCommit = true,
  ): void {
    if (!board.value) return
    const current = doc.value
    let changed = false
    const nodes = current.nodes.map(node => {
      if (node.id !== id || (node.kind !== 'group' && node.kind !== 'note')) return node
      const next: {
        id: string
        kind: CanvasNodeDoc['kind']
        x: number
        y: number
        title?: string
        prompt?: string
        width?: number
        height?: number
        color?: CanvasNodeColor
      } = { ...node }
      if (patch.color !== undefined) {
        const nextColor = patch.color === '' ? undefined : isCanvasNodeColor(patch.color) ? patch.color : node.color
        if (nextColor !== node.color) {
          if (nextColor) next.color = nextColor
          else delete next.color
          changed = true
        }
      }
      if (patch.width !== undefined && Number.isFinite(patch.width)) {
        const w = Math.round(Math.max(MIN_NODE_WIDTH, Math.min(MAX_NODE_WIDTH, patch.width)))
        if (w !== node.width) {
          next.width = w
          changed = true
        }
      }
      if (patch.height !== undefined && Number.isFinite(patch.height)) {
        const h = Math.round(Math.max(MIN_NODE_HEIGHT, Math.min(MAX_NODE_HEIGHT, patch.height)))
        if (h !== node.height) {
          next.height = h
          changed = true
        }
      }
      return next
    })
    if (!changed) return
    doc.value = sanitizeDocument({ ...current, nodes })
    if (shouldCommit) commit()
  }

  function connect(sourceId: string, targetId: string, requestedRole?: CanvasEdgeRole | 'auto'): void {
    if (!board.value) return
    const current = doc.value
    const sourceNode = current.nodes.find(n => n.id === sourceId)
    const targetNode = current.nodes.find(n => n.id === targetId)
    if (!sourceNode || !targetNode) return

    let finalRole: CanvasEdgeRole | undefined
    if (requestedRole === 'auto') {
      const resolved = resolveNextMediaRole(current, sourceId, targetId, board.value.attempts)
      if (!resolved.valid) return
      finalRole = resolved.role
    } else {
      if (!isValidCanvasConnection(current, sourceId, targetId, board.value.attempts, requestedRole)) return
      finalRole = requestedRole
    }

    let edge: CanvasEdgeDoc = finalRole
      ? { source: sourceId, target: targetId, role: finalRole }
      : { source: sourceId, target: targetId }

    if (sourceNode.kind !== 'note') {
      const check = canSourceNodeBranch(board.value, current, sourceNode)
      if (!check.ok) return
      if (check.takeId) {
        edge = finalRole
          ? { source: sourceId, target: targetId, take_id: check.takeId, role: finalRole }
          : { source: sourceId, target: targetId, take_id: check.takeId }
      }
    }
    doc.value = sanitizeDocument({
      ...current,
      nodes: current.nodes,
      edges: [...current.edges, edge],
    })
    commit()
  }

  function setEdgeRole(sourceId: string, targetId: string, nextRole: CanvasEdgeRole | ''): boolean {
    if (!board.value) return false
    const current = doc.value
    const idx = current.edges.findIndex(e => e.source === sourceId && e.target === targetId)
    if (idx < 0) return false
    const existing = current.edges[idx]!
    const src = current.nodes.find(n => n.id === sourceId)
    const dst = current.nodes.find(n => n.id === targetId)
    if (!src || !dst || !isMediaEdgeKinds(src.kind, dst.kind)) return false
    if (board.value.attempts.some(attempt => attempt.node_id === targetId)) return false
    const cleanRole = nextRole && isCanvasEdgeRole(nextRole) ? nextRole : undefined
    const withoutTarget = current.edges.filter((_, i) => i !== idx)
    const tempDoc: CanvasDocument = { ...current, edges: withoutTarget }
    if (!isValidCanvasConnection(tempDoc, sourceId, targetId, board.value.attempts, cleanRole)) {
      return false
    }
    const updatedEdge: CanvasEdgeDoc = {
      source: existing.source,
      target: existing.target,
      ...(existing.take_id ? { take_id: existing.take_id } : {}),
      ...(cleanRole ? { role: cleanRole } : {}),
    }
    const nextEdges = current.edges.map((e, i) => (i === idx ? updatedEdge : e))
    doc.value = sanitizeDocument({
      ...current,
      nodes: current.nodes,
      edges: nextEdges,
    })
    commit()
    return true
  }

  function pinEdgeTakeId(sourceId: string, targetId: string, takeId: string): boolean {
    if (!board.value || !isCanvasUuid(takeId)) return false
    const current = doc.value
    const idx = current.edges.findIndex(e => e.source === sourceId && e.target === targetId)
    if (idx < 0) return false
    const existing = current.edges[idx]!
    if (existing.take_id === takeId) return true
    if (existing.take_id) return false
    const src = current.nodes.find(n => n.id === sourceId && n.kind === 'video-draft')
    const dst = current.nodes.find(n => n.id === targetId && n.kind === 'video-draft')
    if (!src || !dst) return false
    if (board.value.attempts.some(attempt => attempt.node_id === targetId)) return false
    const updatedEdge: CanvasEdgeDoc = {
      source: existing.source,
      target: existing.target,
      take_id: takeId,
      ...(existing.role ? { role: existing.role } : {}),
    }
    const nextEdges = current.edges.map((e, i) => (i === idx ? updatedEdge : e))
    doc.value = sanitizeDocument({
      ...current,
      nodes: current.nodes,
      edges: nextEdges,
    })
    commit()
    return true
  }

  function removeEdge(sourceId: string, targetId: string): { readonly ok: boolean; readonly reason?: string } {
    if (!board.value) return { ok: false, reason: '请先打开一个画布。' }
    const current = doc.value
    const check = canRemoveEdge(current, sourceId, targetId, board.value.attempts)
    if (!check.ok) return check
    doc.value = sanitizeDocument({
      ...current,
      nodes: current.nodes,
      edges: current.edges.filter(e => !(e.source === sourceId && e.target === targetId)),
    })
    commit()
    return { ok: true }
  }

  function removeNode(id: string): { readonly ok: boolean; readonly reason?: string } {
    if (!board.value) return { ok: false, reason: '请先打开一个画布。' }
    const current = doc.value
    if (!current.nodes.some(n => n.id === id)) return { ok: false }
    const check = canRemoveNodes(current, [id], board.value.attempts)
    if (!check.ok) return check
    doc.value = sanitizeDocument({
      ...current,
      nodes: current.nodes.filter(n => n.id !== id),
      edges: current.edges.filter(e => e.source !== id && e.target !== id),
    })
    commit()
    return { ok: true }
  }

  function removeNodes(ids: readonly string[]): { readonly ok: boolean; readonly reason?: string } {
    if (!board.value || !ids.length) return { ok: false }
    const idSet = new Set(ids)
    const current = doc.value
    const remainingNodes = current.nodes.filter(n => !idSet.has(n.id))
    if (remainingNodes.length === current.nodes.length) return { ok: false }
    const check = canRemoveNodes(current, ids, board.value.attempts)
    if (!check.ok) return check
    doc.value = sanitizeDocument({
      ...current,
      nodes: remainingNodes,
      edges: current.edges.filter(e => !idSet.has(e.source) && !idSet.has(e.target)),
    })
    commit()
    return { ok: true }
  }

  function duplicateNodes(ids: readonly string[]): string[] {
    if (!board.value || !ids.length) return []
    const current = doc.value
    const idSet = new Set(ids)
    const selected = current.nodes.filter(n => idSet.has(n.id))
    if (!selected.length) return []
    const room = MAX_CANVAS_NODES - current.nodes.length
    if (room <= 0) return []
    const toCopy = selected.slice(0, room)
    const idMap = new Map<string, string>()
    const copiedNodes: CanvasNodeDoc[] = toCopy.map(node => {
      const nextId = createCanvasUuid()
      idMap.set(node.id, nextId)
      const baseTitle = node.title ? `${node.title} 副本`.slice(0, MAX_NODE_TITLE_LENGTH) : undefined
      const copy: CanvasNodeDoc = {
        ...node,
        id: nextId,
        x: Math.round((node.x + 48) * 100) / 100,
        y: Math.round((node.y + 48) * 100) / 100,
        ...(baseTitle ? { title: baseTitle } : {}),
      }
      // Never copy pinned_id onto fresh unbound drafts
      if (copy.kind === 'video-draft' && 'pinned_id' in copy) {
        const { pinned_id: _dropped, ...rest } = copy
        return rest
      }
      return copy
    })
    const copiedEdges: CanvasEdgeDoc[] = []
    for (const edge of current.edges) {
      if (current.edges.length + copiedEdges.length >= MAX_CANVAS_EDGES) break
      const nextSource = idMap.get(edge.source)
      const nextTarget = idMap.get(edge.target)
      if (!nextSource || !nextTarget) continue
      // Strip take_id on duplicated edges so copied drafts inherit cleanly without stale take bindings
      copiedEdges.push(
        edge.role
          ? { source: nextSource, target: nextTarget, role: edge.role }
          : { source: nextSource, target: nextTarget },
      )
    }
    doc.value = sanitizeDocument({
      ...current,
      nodes: [...current.nodes, ...copiedNodes],
      edges: [...current.edges, ...copiedEdges],
    })
    commit()
    return copiedNodes.map(n => n.id)
  }

  function alignNodes(
    ids: readonly string[],
    mode: 'left' | 'top' | 'distribute-h' | 'distribute-v',
  ): void {
    if (!board.value || ids.length < 2) return
    const current = doc.value
    const idSet = new Set(ids)
    const targets = current.nodes.filter(n => idSet.has(n.id))
    if (targets.length < 2) return
    const nextPos = new Map<string, { x: number; y: number }>()
    if (mode === 'left') {
      const minX = Math.min(...targets.map(n => n.x))
      for (const n of targets) nextPos.set(n.id, { x: minX, y: n.y })
    } else if (mode === 'top') {
      const minY = Math.min(...targets.map(n => n.y))
      for (const n of targets) nextPos.set(n.id, { x: n.x, y: minY })
    } else if (mode === 'distribute-h') {
      const ordered = [...targets].sort((a, b) => a.x - b.x)
      let cursor = ordered[0]!.x
      for (const n of ordered) {
        nextPos.set(n.id, { x: Math.round(cursor), y: n.y })
        cursor += getNodeDimensions(n).width + 64
      }
    } else if (mode === 'distribute-v') {
      const ordered = [...targets].sort((a, b) => a.y - b.y)
      let cursor = ordered[0]!.y
      for (const n of ordered) {
        nextPos.set(n.id, { x: n.x, y: Math.round(cursor) })
        cursor += getNodeDimensions(n).height + 48
      }
    }
    let changed = false
    const nodes = current.nodes.map(node => {
      const pt = nextPos.get(node.id)
      if (!pt || (pt.x === node.x && pt.y === node.y)) return node
      changed = true
      return { ...node, x: pt.x, y: pt.y }
    })
    if (!changed) return
    doc.value = sanitizeDocument({ ...current, nodes })
    commit()
  }

  function autoLayout(): boolean {
    if (!board.value || doc.value.nodes.length === 0) return false
    const before = JSON.stringify(doc.value.nodes)
    const laidOut = computeAutoLayout(doc.value)
    if (JSON.stringify(laidOut.nodes) === before) return false
    doc.value = laidOut
    commit()
    return true
  }

  function changeNode(
    id: string,
    patch: CanvasShotFields & { title?: string; prompt?: string; narration?: string; voiceover_audio_id?: string | null },
  ): void {
    if (!board.value) return
    const current = doc.value
    let changed = false
    const nodes = current.nodes.map(node => {
      if (node.id !== id) return node
      const nextTitle = patch.title !== undefined ? sliceUnicodeCodePoints(patch.title, MAX_NODE_TITLE_LENGTH) : node.title
      const nextPrompt = patch.prompt !== undefined ? sliceUnicodeCodePoints(patch.prompt, MAX_PROMPT_LENGTH) : node.prompt
      const nextNarration =
        patch.narration !== undefined && (node.kind === 'video-draft' || node.kind === 'video')
          ? sliceUnicodeCodePoints(patch.narration, MAX_NARRATION_LENGTH)
          : node.narration
      const nextVoiceoverId =
        patch.voiceover_audio_id !== undefined && (node.kind === 'video-draft' || node.kind === 'video')
          ? patch.voiceover_audio_id && isCanvasUuid(patch.voiceover_audio_id)
            ? patch.voiceover_audio_id
            : undefined
          : node.voiceover_audio_id
      if (
        !SHOT_FIELD_KEYS.some(key => patch[key] !== undefined && patch[key] !== node[key]) &&
        nextTitle === node.title &&
        nextPrompt === node.prompt &&
        nextNarration === node.narration &&
        nextVoiceoverId === node.voiceover_audio_id
      ) {
        return node
      }
      changed = true
      return {
        ...node,
        ...patch,
        title: nextTitle,
        prompt: nextPrompt,
        narration: nextNarration,
        voiceover_audio_id: nextVoiceoverId,
      }
    })
    if (!changed) return
    doc.value = sanitizeDocument({ ...current, nodes })
  }

  function setVoiceoverAudio(id: string, audioId: string | null): boolean {
    if (!board.value) return false
    const current = doc.value
    const target = current.nodes.find(n => n.id === id && (n.kind === 'video-draft' || n.kind === 'video'))
    if (!target) return false
    const nextAudioId = audioId && isCanvasUuid(audioId) ? audioId : undefined
    if (target.voiceover_audio_id === nextAudioId) return false
    const nodes = current.nodes.map(n =>
      n.id === id ? { ...n, voiceover_audio_id: nextAudioId } : n,
    )
    doc.value = sanitizeDocument({ ...current, nodes })
    commit()
    return true
  }

  function moveNodes(points: { id: string; x: number; y: number }[]): void {
    if (!board.value || !points.length) return
    const map = new Map(points.map(p => [p.id, p]))
    const current = doc.value
    let changed = false
    const nodes = current.nodes.map(node => {
      const pt = map.get(node.id)
      if (!pt) return node
      const x = Math.round(finiteNumber(pt.x, node.x) * 100) / 100
      const y = Math.round(finiteNumber(pt.y, node.y) * 100) / 100
      if (x === node.x && y === node.y) return node
      changed = true
      return { ...node, x, y }
    })
    if (!changed) return
    doc.value = sanitizeDocument({ ...current, nodes })
    commit()
  }

  function changeViewport(v: CanvasViewport): void {
    if (!board.value) return
    const next = sanitizeViewport(v)
    const cur = doc.value.viewport
    if (next.x === cur.x && next.y === cur.y && next.zoom === cur.zoom) return
    doc.value = { ...doc.value, viewport: next }
  }

  function pin(draftId: string, requestId: string): void {
    if (!board.value || !isCanvasUuid(requestId)) return
    const current = doc.value
    const target = current.nodes.find(n => n.id === draftId && n.kind === 'video-draft')
    if (!target || target.pinned_id === requestId) return
    const { takes } = resolveDraftTakes(target, board.value.attempts)
    // Only a completed, still-authorized take may become the displayed/continued version.
    if (!takes.some(t => t.requestId === requestId && isUsableTake(t))) return
    const nodes = current.nodes.map(n => (n.id === draftId ? { ...n, pinned_id: requestId } : n))
    doc.value = sanitizeDocument({ ...current, nodes })
    commit()
  }

  function addStoryboardFromPrompt(input: {
    readonly title?: string
    readonly prompt: string
  }): { readonly groupId?: string; readonly nodeIds: string[]; readonly shotCount: number } | null {
    if (!board.value) return null
    const current = doc.value
    const built = buildStoryboardDocumentFromPrompt(input, current.nodes, current.edges)
    if (!built) return null
    doc.value = sanitizeDocument({
      ...current,
      nodes: [...current.nodes, ...built.nodes],
      edges: [...current.edges, ...built.edges],
    })
    commit()
    return { groupId: built.groupId, nodeIds: built.nodeIds, shotCount: built.shotCount }
  }

  return {
    newDraft,
    branchFromNode: newDraft,
    addRootDraft,
    addStoryboardFromPrompt,
    addNote,
    addCharacterAnchorNote,
    updateNodeCharacters,
    addGroup,
    addImageNode,
    addVideoNode,
    connect,
    setEdgeRole,
    pinEdgeTakeId,
    removeEdge,
    removeNode,
    removeNodes,
    duplicateNodes,
    alignNodes,
    autoLayout,
    changeNode,
    setVoiceoverAudio,
    updateNodeStyle,
    moveNodes,
    changeViewport,
    pin,
  }
}
