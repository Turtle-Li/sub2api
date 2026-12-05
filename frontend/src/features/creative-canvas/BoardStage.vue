<template>
  <div
    ref="stageEl"
    class="cc-stage-wrap"
    :class="{
      'is-space-panning': spacePanning,
      'is-inspector-open': inspectorOpen,
      'has-inspector-trigger': Boolean(selectedNodeId) && !inspectorOpen,
    }"
    @dblclick="onStageDblClick"
  >
    <div class="cc-stage-grid" :style="gridStyle" aria-hidden="true" />

    <VueFlow
      v-model:nodes="flowNodes"
      v-model:edges="flowEdges"
      class="cc-flow"
      :pro-options="{ hideAttribution: true }"
      :default-viewport="doc.viewport"
      :min-zoom="0.2"
      :max-zoom="2.2"
      :zoom-on-double-click="false"
      :nodes-draggable="!spacePanning"
      :nodes-connectable="true"
      :elements-selectable="true"
      :selection-on-drag="boxSelectMode && !spacePanning"
      :pan-on-drag="spacePanning || !boxSelectMode"
      :snap-to-grid="snapGridEnabled"
      :snap-grid="[20, 20]"
      selection-key-code="Shift"
      multi-selection-key-code="Shift"
      :delete-key-code="null"
      :is-valid-connection="checkConnection"
      @node-click="onNodeClick"
      @edge-click="onEdgeClick"
      @pane-click="onPaneClick"
      @pane-context-menu="onPaneContextMenu"
      @node-context-menu="onNodeContextMenu"
      @node-drag-stop="onNodeDragStop"
      @connect="onConnect"
      @connect-end="onConnectEnd"
      @move-end="onMoveEnd"
    >
      <template #edge-canvas="slotProps">
        <CanvasEdge
          :id="slotProps.id"
          :source="slotProps.source"
          :target="slotProps.target"
          :source-x="slotProps.sourceX"
          :source-y="slotProps.sourceY"
          :target-x="slotProps.targetX"
          :target-y="slotProps.targetY"
          :source-position="slotProps.sourcePosition"
          :target-position="slotProps.targetPosition"
          :source-height="nodeHeightOf(slotProps.source)"
          :target-height="nodeHeightOf(slotProps.target)"
          :obstacles="edgeObstaclesOf(slotProps.source, slotProps.target)"
          :selected="slotProps.selected"
          :label="slotProps.label"
          :data="edgeDataOf(slotProps.data)"
          :style="edgeStyleOf(slotProps.style)"
          @remove-edge="(sourceId, targetId) => emit('removeEdge', sourceId, targetId)"
          @select-edge="edgeId => onSelectEdge(edgeId)"
        />
      </template>

      <template #node-image="slotProps">
        <ImageCanvasNode
          :node="nodeOf(slotProps.data)"
          :asset="assets[slotProps.id]"
          :selected="Boolean(slotProps.selected) || selectedNodeId === slotProps.id"
          :branch-count="branchCountOf(slotProps.id)"
          :thumb-cache="thumbCache"
          @preview-image="emit('previewImage', $event)"
          @create-draft="emit('createDraft', $event)"
          @compare="emit('compare', $event)"
        />
      </template>

      <template #node-video="slotProps">
        <VideoCanvasNode
          :node="nodeOf(slotProps.data)"
          :asset="assets[slotProps.id]"
          :selected="Boolean(slotProps.selected) || selectedNodeId === slotProps.id"
          :branch-count="branchCountOf(slotProps.id)"
          :poster-cache="posterCache"
          :poster-revision="posterRevision"
          :durations="durations"
          @preview-job="(job, trigger, nodeId) => emit('previewJob', job, trigger, nodeId)"
          @create-draft="emit('createDraft', $event)"
          @compare="emit('compare', $event)"
        />
      </template>

      <template #node-video-draft="slotProps">
        <VideoDraftCanvasNode
          :node="nodeOf(slotProps.data)"
          :source-node="sourceNodeOf(slotProps.id)"
          :source-asset="sourceAssetOf(slotProps.id)"
          :resolved-input="inputs[slotProps.id]"
          :provenance-badge="provenanceBadgeOf(slotProps.id)"
          :extra-input-badge="extraInputBadgeOf(slotProps.id)"
          :compare-parent-id="compareParentOf(slotProps.id)"
          :takes="takesOf(slotProps.id)"
          :active-take="activeTakeOf(slotProps.id)"
          :branch-label="branchLabels.get(slotProps.id) || '视频分镜'"
          :branch-index="branchIndices.get(slotProps.id)"
          :selected="Boolean(slotProps.selected) || selectedNodeId === slotProps.id"
          :poster-cache="posterCache"
          :poster-revision="posterRevision"
          :durations="durations"
          :thumb-cache="thumbCache"
          @open-in-video-studio="emit('openInVideoStudio', $event)"
          @compare="emit('compare', $event)"
          @pin-take="(draftId, reqId) => emit('pinTake', draftId, reqId)"
          @preview-job="(job, trigger, nodeId) => emit('previewJob', job, trigger, nodeId)"
          @inspect-draft="(draftId, trigger) => emit('inspectDraft', draftId, trigger)"
          @create-draft="emit('createDraft', $event)"
        />
      </template>

      <template #node-note="slotProps">
        <NoteCanvasNode
          :node="nodeOf(slotProps.data)"
          :selected="Boolean(slotProps.selected) || selectedNodeId === slotProps.id"
          :zoom="viewport.zoom || 1"
          @update-title="(id, title) => emit('updateTitle', id, title)"
          @update-prompt="(id, prompt) => emit('updatePrompt', id, prompt)"
          @update-style="(id, patch, commit) => emit('updateStyle', id, patch, commit)"
          @commit-edit="emit('commitEdit')"
        />
      </template>

      <template #node-group="slotProps">
        <GroupCanvasNode
          :node="nodeOf(slotProps.data)"
          :selected="Boolean(slotProps.selected) || selectedNodeId === slotProps.id"
          :zoom="viewport.zoom || 1"
          @update-title="(id, title) => emit('updateTitle', id, title)"
          @update-style="(id, patch, commit) => emit('updateStyle', id, patch, commit)"
          @commit-edit="emit('commitEdit')"
        />
      </template>
    </VueFlow>

    <div
      v-if="selectedNodeIds.length >= 2"
      class="cc-multi-bar"
      role="toolbar"
      aria-label="多选节点对齐与批量操作"
    >
      <span class="cc-multi-bar-count">已选 {{ selectedNodeIds.length }} 项</span>
      <span class="cc-multi-bar-sep" aria-hidden="true" />
      <button type="button" class="cc-btn is-sm" title="左对齐" @click="onAlign('left')">左对齐</button>
      <button type="button" class="cc-btn is-sm" title="水平居中" @click="onAlign('center-x')">水平居中</button>
      <button type="button" class="cc-btn is-sm" title="顶对齐" @click="onAlign('top')">顶对齐</button>
      <button type="button" class="cc-btn is-sm" title="垂直居中" @click="onAlign('center-y')">垂直居中</button>
      <template v-if="selectedNodeIds.length >= 3">
        <span class="cc-multi-bar-sep" aria-hidden="true" />
        <button type="button" class="cc-btn is-sm" title="横向等距分布" @click="onAlign('distribute-x')">横向等距</button>
        <button type="button" class="cc-btn is-sm" title="纵向等距分布" @click="onAlign('distribute-y')">纵向等距</button>
      </template>
      <span class="cc-multi-bar-sep" aria-hidden="true" />
      <button
        v-if="selectedDraftIds.length >= 2"
        type="button"
        class="cc-btn is-sm is-primary"
        title="按序送往视频工作台确认生成（不自动扣费）"
        @click="emit('openBatchQueue', [...selectedDraftIds])"
      >
        批量生成 ({{ selectedDraftIds.length }})
      </button>
      <button type="button" class="cc-btn is-sm" title="复制所选节点" @click="emit('duplicateNodes', [...selectedNodeIds])">复制</button>
      <button type="button" class="cc-btn is-sm is-danger" title="删除所选节点" @click="emit('removeNodes', [...selectedNodeIds])">删除</button>
    </div>

    <div class="cc-zoom-bar" role="toolbar" aria-label="画布视图与框选控制">
      <button type="button" class="cc-btn is-sm" aria-label="缩小" @click="onZoomOut">−</button>
      <span class="cc-zoom-label">{{ zoomPercent }}%</span>
      <button type="button" class="cc-btn is-sm" aria-label="放大" @click="onZoomIn">+</button>
      <button type="button" class="cc-btn is-sm" title="适配全部节点" @click="onFitView">全览</button>
      <button
        type="button"
        class="cc-btn is-sm cc-zoom-tool-ext"
        :class="{ 'is-active': boxSelectMode }"
        :aria-pressed="boxSelectMode"
        title="切换拖拽框选节点（也可按住 Shift 拖拽框选，按住 Space 临时抓手拖动）"
        @click="boxSelectMode = !boxSelectMode"
      >
        框选
      </button>
      <button
        type="button"
        class="cc-btn is-sm cc-zoom-tool-ext"
        :class="{ 'is-active': snapGridEnabled }"
        :aria-pressed="snapGridEnabled"
        title="切换 20px 网格吸附"
        @click="snapGridEnabled = !snapGridEnabled"
      >
        吸附
      </button>
      <button
        type="button"
        class="cc-btn is-sm cc-desktop-only"
        :class="{ 'is-active': showMiniMap }"
        :aria-pressed="showMiniMap"
        title="显示或隐藏小地图"
        @click="showMiniMap = !showMiniMap"
      >
        小地图
      </button>
      <button
        v-if="selectedNodeId"
        type="button"
        class="cc-btn is-sm cc-zoom-tool-ext"
        title="将视口定位到当前选中节点"
        @click="focusNode(selectedNodeId)"
      >
        定位当前
      </button>
    </div>

    <CanvasMiniMap
      v-if="showMiniMap && doc.nodes.length > 0"
      :nodes="doc.nodes"
      :edges="doc.edges"
      :viewport="currentViewport"
      :stage-width="stageSize.width"
      :stage-height="stageSize.height"
      :selected-node-id="selectedNodeId"
      @pan-to="onMiniMapPanTo"
      @close="showMiniMap = false"
    />

    <div
      v-if="contextMenu"
      ref="contextMenuEl"
      class="cc-context-menu"
      role="menu"
      :style="{ left: `${contextMenu.x}px`, top: `${contextMenu.y}px` }"
      @mousedown.stop
      @click.stop
    >
      <template v-if="contextMenu.kind === 'pane'">
        <div class="cc-context-menu-title">在此处新建</div>
        <button type="button" class="cc-context-menu-item" role="menuitem" @click="runMenuAction('addRootDraft')">
          新建视频分镜
        </button>
        <button type="button" class="cc-context-menu-item" role="menuitem" @click="runMenuAction('addNote')">
          新建文字便签
        </button>
        <button type="button" class="cc-context-menu-item" role="menuitem" @click="runMenuAction('addGroup')">
          新建区域标注
        </button>
        <div class="cc-context-menu-sep" role="separator" />
        <button type="button" class="cc-context-menu-item" role="menuitem" @click="runMenuAction('importImage')">
          导入图库图片…
        </button>
        <button type="button" class="cc-context-menu-item" role="menuitem" @click="runMenuAction('importVideo')">
          导入视频成片…
        </button>
      </template>
      <template v-else-if="contextMenuNode">
        <div class="cc-context-menu-title">{{ contextMenuNodeTitle }}</div>
        <button
          v-if="contextMenuNode.kind === 'image' || contextMenuNode.kind === 'video' || contextMenuNode.kind === 'video-draft'"
          type="button"
          class="cc-context-menu-item"
          role="menuitem"
          @click="runMenuAction('createDraft')"
        >
          新建下游分镜
        </button>
        <button
          v-if="contextMenuNode.kind === 'video-draft'"
          type="button"
          class="cc-context-menu-item"
          role="menuitem"
          @click="runMenuAction('openStudio')"
        >
          在视频工坊打开
        </button>
        <button
          v-if="contextMenuNode.kind === 'image'"
          type="button"
          class="cc-context-menu-item"
          role="menuitem"
          @click="runMenuAction('previewImage')"
        >
          查看大图
        </button>
        <button type="button" class="cc-context-menu-item" role="menuitem" @click="runMenuAction('focusNode')">
          定位到此节点
        </button>
        <button type="button" class="cc-context-menu-item" role="menuitem" @click="runMenuAction('duplicateNodes')">
          复制{{ contextMenuTargetIds.length > 1 ? `所选 ${contextMenuTargetIds.length} 项` : '节点' }}
        </button>
        <div class="cc-context-menu-sep" role="separator" />
        <button
          type="button"
          class="cc-context-menu-item is-danger"
          role="menuitem"
          @click="runMenuAction('removeNodes')"
        >
          删除{{ contextMenuTargetIds.length > 1 ? `所选 ${contextMenuTargetIds.length} 项` : '节点' }}
        </button>
      </template>
    </div>

    <slot name="overlay" />
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch, type CSSProperties } from 'vue'
import {
  VueFlow,
  setupVueFlow,
  type ConnectEndEvent,
  type Connection,
  type Edge,
  type EdgeMouseEvent,
  type Node,
  type NodeDragEvent,
  type NodeMouseEvent,
  type Viewport,
} from '@xyflow/vue'
import '@xyflow/vue/dist/style.css'
import type { VideoJob } from '@/features/video-studio/api'
import type { VideoPosterCache } from '@/features/video-studio/posterCache'
import type { WorkspaceDurationStore } from '@/features/video-studio/mediaDuration'
import {
  DEFAULT_NODE_HEIGHT,
  DEFAULT_NODE_WIDTH,
  findDerivedDraftNodes,
  findIncomingMediaEdges,
  findParentMediaEdge,
  findSourceImageNode,
  isValidCanvasConnection,
} from './document'
import type { CanvasImageThumbCache } from './imageThumbCache'
import type { CanvasEdgeObstacle } from './edgePath'
import CanvasEdge from './CanvasEdge.vue'
import CanvasMiniMap from './CanvasMiniMap.vue'
import GroupCanvasNode from './nodes/GroupCanvasNode.vue'
import ImageCanvasNode from './nodes/ImageCanvasNode.vue'
import NoteCanvasNode from './nodes/NoteCanvasNode.vue'
import VideoCanvasNode from './nodes/VideoCanvasNode.vue'
import VideoDraftCanvasNode from './nodes/VideoDraftCanvasNode.vue'
import {
  activeTakeFromList,
  buildBranchIndexMap,
  buildBranchLabelMap,
  buildTakesForDraft,
  describeDraftProvenance,
  isViewportEqual,
  reconcileFlowEdges,
  reconcileFlowNodes,
  type FlowEdgeData,
  type FlowNodeData,
} from './screenModel'
import type {
  CanvasAssetStatus,
  CanvasAttempt,
  CanvasDocument,
  CanvasNodeColor,
  CanvasNodeDoc,
  CanvasResolvedInput,
  CanvasTake,
  CanvasViewport,
} from './types'

interface ContextMenuState {
  kind: 'pane' | 'node'
  x: number
  y: number
  flowPos: { x: number; y: number }
  nodeId?: string
}

const props = withDefaults(defineProps<{
  boardId: string
  doc: CanvasDocument
  assets: Readonly<Record<string, CanvasAssetStatus>>
  inputs?: Readonly<Record<string, CanvasResolvedInput>>
  attempts: readonly CanvasAttempt[]
  selectedNodeId: string | null
  requestedSelection?: readonly string[]
  selectedEdgeId?: string | null
  inspectorOpen?: boolean
  hasOverlayOpen?: boolean
  posterCache: VideoPosterCache
  posterRevision: number
  durations: WorkspaceDurationStore
  thumbCache: CanvasImageThumbCache
}>(), {
  inputs: () => ({}),
  requestedSelection: () => [],
  selectedEdgeId: null,
  inspectorOpen: false,
  hasOverlayOpen: false,
})

const emit = defineEmits<{
  selectNode: [id: string | null]
  selectEdge: [edgeId: string | null]
  selectionChange: [nodeIds: string[]]
  moveNodes: [points: { id: string; x: number; y: number }[]]
  connect: [sourceId: string, targetId: string]
  removeEdge: [sourceId: string, targetId: string]
  newDraftAt: [sourceNodeId: string, at: { x: number; y: number }]
  addRootDraftAt: [at: { x: number; y: number }]
  addNoteAt: [at: { x: number; y: number }]
  addGroupAt: [at: { x: number; y: number }]
  openImportAt: [tab: 'image' | 'video']
  createDraft: [sourceNodeId: string]
  compare: [parentNodeId: string]
  openInVideoStudio: [draftNodeId: string]
  pinTake: [draftNodeId: string, requestId: string]
  previewJob: [job: VideoJob, trigger: HTMLElement, nodeId?: string]
  previewImage: [nodeId: string]
  inspectDraft: [draftNodeId: string, trigger: HTMLElement]
  updateTitle: [nodeId: string, title: string]
  updatePrompt: [nodeId: string, prompt: string]
  updateStyle: [nodeId: string, patch: { color?: CanvasNodeColor | ''; width?: number; height?: number }, shouldCommit: boolean]
  duplicateNodes: [ids: string[]]
  alignNodes: [ids: string[], mode: 'left' | 'center-x' | 'top' | 'center-y' | 'distribute-x' | 'distribute-y']
  removeNodes: [ids: string[]]
  openBatchQueue: [shotIds: string[]]
  commitEdit: []
  changeViewport: [viewport: CanvasViewport]
}>()

const stageEl = ref<HTMLElement>()
const contextMenuEl = ref<HTMLElement>()
const boxSelectMode = ref(false)
const snapGridEnabled = ref(false)
const showMiniMap = ref(false)
const spacePanning = ref(false)
const stageSize = ref({ width: 960, height: 600 })
const contextMenu = ref<ContextMenuState | null>(null)
const { viewport, setViewport, zoomIn, zoomOut, fitView, screenToFlowPosition } = setupVueFlow()
let syncingViewport = false
let suppressNextPaneClickUntil = 0

const branchLabels = computed(() => buildBranchLabelMap(props.doc, props.attempts))
const branchIndices = computed(() => buildBranchIndexMap(props.doc))
const flowNodes = shallowRef<Node<FlowNodeData>[]>([])
const flowEdges = shallowRef<Edge[]>([])
const zoomPercent = computed(() => Math.round((viewport.value.zoom || 1) * 100))
const currentViewport = computed<CanvasViewport>(() => ({
  x: viewport.value.x,
  y: viewport.value.y,
  zoom: viewport.value.zoom || 1,
}))
const gridStyle = computed(() => {
  const zoom = viewport.value.zoom || 1
  // Keep drawn grid step aligned to exact powers-of-two multiples of the 20px world snap grid
  let worldStep = 20
  while (worldStep * zoom < 12) {
    worldStep *= 2
  }
  const step = Math.round(worldStep * zoom * 100) / 100
  const ox = ((viewport.value.x % step) + step) % step
  const oy = ((viewport.value.y % step) + step) % step
  return {
    '--cc-grid-x': `${Math.round(ox * 100) / 100}px`,
    '--cc-grid-y': `${Math.round(oy * 100) / 100}px`,
    '--cc-grid-step': `${step}px`,
  }
})
const selectedNodeIds = computed(() => flowNodes.value.filter(n => n.selected).map(n => n.id))
const selectedDraftIds = computed(() => {
  const selected = new Set(selectedNodeIds.value)
  return props.doc.nodes
    .filter(node => node.kind === 'video-draft' && selected.has(node.id))
    .map(node => node.id)
})
const multiSelectedCount = computed(() => selectedNodeIds.value.length)

const contextMenuNode = computed<CanvasNodeDoc | null>(() => {
  const nodeId = contextMenu.value?.nodeId
  if (!nodeId) return null
  return props.doc.nodes.find(n => n.id === nodeId) ?? null
})
const contextMenuNodeTitle = computed(() => {
  const node = contextMenuNode.value
  if (!node) return ''
  if (node.title?.trim()) return node.title.trim()
  if (node.kind === 'image') return '图片素材'
  if (node.kind === 'video') return '视频素材'
  if (node.kind === 'video-draft') return '视频分镜'
  if (node.kind === 'group') return '区域标注'
  return '文字便签'
})
const contextMenuTargetIds = computed<string[]>(() => {
  const node = contextMenuNode.value
  if (!node) return []
  if (selectedNodeIds.value.length > 1 && selectedNodeIds.value.includes(node.id)) {
    return selectedNodeIds.value
  }
  return [node.id]
})

watch(
  [
    () => props.boardId,
    () => props.doc,
    () => props.selectedNodeId,
    () => props.requestedSelection,
    () => props.selectedEdgeId,
    () => props.attempts,
  ] as const,
  ([boardId, doc, selectedId, propSelectedIds, selectedEdgeId, attempts], previous) => {
    const boardChanged = Boolean(previous && previous[0] !== boardId)
    if (boardChanged) contextMenu.value = null
    const selectionChanged = Boolean(previous && previous[2] !== selectedId)
    const prevSelectedIds = previous?.[3]
    const propMultiChanged = Boolean(
      prevSelectedIds &&
        (prevSelectedIds.length !== propSelectedIds.length ||
          propSelectedIds.some((id, idx) => id !== prevSelectedIds[idx])),
    )
    let multiSet: ReadonlySet<string> | undefined
    if (!boardChanged && propSelectedIds.length > 1) {
      multiSet = new Set(propSelectedIds)
    } else if (!boardChanged && !selectionChanged && !propMultiChanged && multiSelectedCount.value > 1) {
      multiSet = new Set(selectedNodeIds.value)
    }
    const labels = branchLabels.value
    const indices = branchIndices.value
    flowNodes.value = reconcileFlowNodes(
      boardChanged ? [] : flowNodes.value,
      doc,
      selectedId,
      multiSet,
    )
    flowEdges.value = reconcileFlowEdges(
      boardChanged ? [] : flowEdges.value,
      doc,
      selectedId,
      labels,
      indices,
      attempts,
      selectedEdgeId,
    )
  },
  { immediate: true },
)

watch(
  () => props.hasOverlayOpen,
  open => {
    if (open) {
      closeContextMenu()
      spacePanning.value = false
    }
  },
)

function nodeOf(data: unknown): CanvasNodeDoc {
  return (data as FlowNodeData).node
}

function edgeDataOf(data: unknown): FlowEdgeData | undefined {
  return data as FlowEdgeData | undefined
}

function edgeStyleOf(style: unknown): CSSProperties | undefined {
  return style && typeof style === 'object' ? (style as CSSProperties) : undefined
}

const cardObstacleEntries = computed(() =>
  props.doc.nodes
    .filter(node => node.kind !== 'group')
    .map(node => {
      const w = node.width ?? DEFAULT_NODE_WIDTH
      const h = node.height ?? DEFAULT_NODE_HEIGHT[node.kind]
      return {
        id: node.id,
        height: h,
        rect: { left: node.x, top: node.y, right: node.x + w, bottom: node.y + h } as CanvasEdgeObstacle,
      }
    }),
)

const nodeHeightMap = computed(() => {
  const map = new Map<string, number>()
  for (const entry of cardObstacleEntries.value) {
    map.set(entry.id, entry.height)
  }
  return map
})

function nodeHeightOf(nodeId: string): number | undefined {
  return nodeHeightMap.value.get(nodeId)
}

function edgeObstaclesOf(sourceId: string, targetId: string): readonly CanvasEdgeObstacle[] {
  return cardObstacleEntries.value
    .filter(entry => entry.id !== sourceId && entry.id !== targetId)
    .map(entry => entry.rect)
}

function branchCountOf(sourceNodeId: string): number {
  return findDerivedDraftNodes(props.doc, sourceNodeId).length
}

function sourceNodeOf(draftNodeId: string): CanvasNodeDoc | null {
  return findSourceImageNode(props.doc, draftNodeId)
}

function sourceAssetOf(draftNodeId: string): CanvasAssetStatus | undefined {
  const src = sourceNodeOf(draftNodeId)
  return src ? props.assets[src.id] : undefined
}

function provenanceBadgeOf(draftNodeId: string): string {
  return describeDraftProvenance(props.doc, draftNodeId, props.attempts).badge
}

function extraInputBadgeOf(draftNodeId: string): string {
  const incoming = findIncomingMediaEdges(props.doc, draftNodeId)
  if (incoming.length <= 1) return ''
  const hasLastFrame = incoming.some(item => item.role === 'last_frame')
  const refCount = incoming.filter(item => item.role === 'reference').length
  const parts: string[] = []
  if (hasLastFrame) parts.push('+尾帧')
  if (refCount > 0) parts.push(`+${refCount}参考图`)
  return parts.join(' ')
}

function compareParentOf(draftNodeId: string): string | null {
  const parent = findParentMediaEdge(props.doc, draftNodeId)
  if (!parent) return null
  return findDerivedDraftNodes(props.doc, parent.sourceNode.id).length > 1 ? parent.sourceNode.id : null
}

function takesOf(draftNodeId: string): CanvasTake[] {
  const draft = props.doc.nodes.find(n => n.id === draftNodeId)
  return draft ? buildTakesForDraft(draft, props.attempts) : []
}

function activeTakeOf(draftNodeId: string): CanvasTake | null {
  return activeTakeFromList(takesOf(draftNodeId))
}

function checkConnection(connection: Edge | Connection): boolean {
  if ('id' in connection && typeof connection.id === 'string') {
    return (
      connection.id === `${connection.source}->${connection.target}` &&
      props.doc.edges.some(
        edge => edge.source === connection.source && edge.target === connection.target,
      )
    )
  }
  return isValidCanvasConnection(props.doc, connection.source, connection.target, props.attempts)
}

watch(selectedNodeIds, (ids, prev) => {
  if (prev && ids.length === prev.length && ids.every((id, idx) => id === prev[idx])) return
  emit('selectionChange', [...ids])
})

function closeContextMenu() {
  contextMenu.value = null
}

function openContextMenu(kind: 'pane' | 'node', clientX: number, clientY: number, nodeId?: string) {
  const rect = stageEl.value?.getBoundingClientRect()
  const rawX = rect ? clientX - rect.left : clientX
  const rawY = rect ? clientY - rect.top : clientY
  const maxX = rect ? Math.max(8, rect.width - 216) : rawX
  const maxY = rect ? Math.max(8, rect.height - 260) : rawY
  const projected = screenToFlowPosition({ x: clientX, y: clientY })
  const flowPos = projected
    ? { x: Math.round(projected.x), y: Math.round(projected.y) }
    : { x: 0, y: 0 }
  contextMenu.value = {
    kind,
    x: Math.max(8, Math.min(maxX, Math.round(rawX))),
    y: Math.max(8, Math.min(maxY, Math.round(rawY))),
    flowPos,
    nodeId,
  }
  void nextTick(() => {
    const menuEl = contextMenuEl.value
    const cur = contextMenu.value
    if (!menuEl || !cur || !rect) return
    const mRect = menuEl.getBoundingClientRect()
    const clampedX = Math.max(8, Math.min(Math.max(8, Math.round(rect.width - mRect.width - 8)), Math.round(rawX)))
    const clampedY = Math.max(8, Math.min(Math.max(8, Math.round(rect.height - mRect.height - 8)), Math.round(rawY)))
    if (clampedX !== cur.x || clampedY !== cur.y) {
      contextMenu.value = { ...cur, x: clampedX, y: clampedY }
    }
  })
}

function onSelectEdge(edgeId: string) {
  closeContextMenu()
  emit('selectNode', null)
  emit('selectEdge', edgeId)
}

function onEdgeClick(payload: EdgeMouseEvent) {
  onSelectEdge(payload.edge.id)
}

function onNodeClick(payload: NodeMouseEvent) {
  closeContextMenu()
  emit('selectEdge', null)
  const isAdditive = 'shiftKey' in payload.event && Boolean(payload.event.shiftKey)
  if (isAdditive) {
    // Allow Shift+click multi-selection to accumulate without resetting other selected nodes
    const currentSet = new Set(selectedNodeIds.value)
    if (currentSet.has(payload.node.id) && currentSet.size > 1) {
      currentSet.delete(payload.node.id)
    } else {
      currentSet.add(payload.node.id)
    }
    const nextIds = Array.from(currentSet)
    emit('selectionChange', nextIds)
    if (nextIds.length === 1) {
      emit('selectNode', nextIds[0]!)
    }
    return
  }
  emit('selectionChange', [payload.node.id])
  emit('selectNode', payload.node.id)
}

function onPaneClick() {
  closeContextMenu()
  if (Date.now() < suppressNextPaneClickUntil) {
    suppressNextPaneClickUntil = 0
    return
  }
  emit('selectNode', null)
  emit('selectEdge', null)
}

function onPaneContextMenu(event: MouseEvent) {
  event.preventDefault()
  openContextMenu('pane', event.clientX, event.clientY)
}

function onNodeContextMenu(payload: NodeMouseEvent) {
  payload.event.preventDefault()
  const client = pointerClientXY(payload.event)
  if (!client) return
  if (!selectedNodeIds.value.includes(payload.node.id)) {
    emit('selectEdge', null)
    emit('selectNode', payload.node.id)
  }
  openContextMenu('node', client.x, client.y, payload.node.id)
}

function onStageDblClick(event: MouseEvent) {
  const target = event.target as HTMLElement | null
  if (!target || !target.classList.contains('vue-flow__pane')) return
  openContextMenu('pane', event.clientX, event.clientY)
}

function onAlign(mode: 'left' | 'center-x' | 'top' | 'center-y' | 'distribute-x' | 'distribute-y') {
  if (selectedNodeIds.value.length < 2) return
  emit('alignNodes', [...selectedNodeIds.value], mode)
}

function runMenuAction(
  action:
    | 'addRootDraft'
    | 'addNote'
    | 'addGroup'
    | 'importImage'
    | 'importVideo'
    | 'createDraft'
    | 'openStudio'
    | 'previewImage'
    | 'focusNode'
    | 'duplicateNodes'
    | 'removeNodes',
) {
  const menu = contextMenu.value
  const node = contextMenuNode.value
  const targetIds = [...contextMenuTargetIds.value]
  closeContextMenu()
  if (!menu) return
  if (action === 'addRootDraft') emit('addRootDraftAt', menu.flowPos)
  else if (action === 'addNote') emit('addNoteAt', menu.flowPos)
  else if (action === 'addGroup') emit('addGroupAt', menu.flowPos)
  else if (action === 'importImage') emit('openImportAt', 'image')
  else if (action === 'importVideo') emit('openImportAt', 'video')
  else if (action === 'createDraft' && node) emit('createDraft', node.id)
  else if (action === 'openStudio' && node) emit('openInVideoStudio', node.id)
  else if (action === 'previewImage' && node) emit('previewImage', node.id)
  else if (action === 'focusNode' && node) void focusNode(node.id)
  else if (action === 'duplicateNodes' && targetIds.length) emit('duplicateNodes', targetIds)
  else if (action === 'removeNodes' && targetIds.length) emit('removeNodes', targetIds)
}

function onNodeDragStop(payload: NodeDragEvent) {
  const moved = payload.nodes.length ? payload.nodes : [payload.node]
  const points = moved.map(n => ({
    id: n.id,
    x: n.position.x,
    y: n.position.y,
  }))
  if (points.length) emit('moveNodes', points)
}

function onConnect(connection: Connection) {
  if (!isValidCanvasConnection(props.doc, connection.source, connection.target, props.attempts)) return
  emit('connect', connection.source, connection.target)
}

function pointerClientXY(event: MouseEvent | TouchEvent): { x: number; y: number } | null {
  if ('changedTouches' in event && event.changedTouches.length) {
    const touch = event.changedTouches[0]
    return { x: touch.clientX, y: touch.clientY }
  }
  if ('clientX' in event) {
    return { x: event.clientX, y: event.clientY }
  }
  return null
}

function onConnectEnd(payload: ConnectEndEvent) {
  const state = payload.connectionState
  if (state.isValid || state.toNode) return
  if (state.fromHandle?.type !== 'source' || !state.fromNode) return
  const sourceDoc = props.doc.nodes.find(n => n.id === state.fromNode?.id)
  if (
    !sourceDoc ||
    (sourceDoc.kind !== 'image' && sourceDoc.kind !== 'video' && sourceDoc.kind !== 'video-draft')
  ) {
    return
  }
  if (sourceDoc.kind === 'image' && props.assets[sourceDoc.id]?.available !== true) return
  if (
    sourceDoc.kind === 'video' &&
    (props.assets[sourceDoc.id]?.available !== true || props.assets[sourceDoc.id]?.job?.status !== 'completed')
  ) {
    return
  }
  const client = pointerClientXY(payload.event)
  if (!client) return
  const pos = screenToFlowPosition(client)
  suppressNextPaneClickUntil = Date.now() + 280
  emit('newDraftAt', sourceDoc.id, { x: Math.round(pos.x), y: Math.round(pos.y) })
}

function onMoveEnd(payload: { event: MouseEvent | TouchEvent | null; viewport: Viewport }) {
  if (syncingViewport || !payload.event) return
  const next: CanvasViewport = {
    x: payload.viewport.x,
    y: payload.viewport.y,
    zoom: payload.viewport.zoom,
  }
  if (isViewportEqual(next, props.doc.viewport)) return
  emit('changeViewport', next)
}

async function applySavedViewport(target: CanvasViewport) {
  if (isViewportEqual(viewport.value, target)) return
  syncingViewport = true
  try {
    await nextTick()
    await setViewport({ x: target.x, y: target.y, zoom: target.zoom })
  } finally {
    syncingViewport = false
  }
}

watch(
  () => [props.boardId, props.doc.viewport.x, props.doc.viewport.y, props.doc.viewport.zoom] as const,
  ([, x, y, zoom]) => {
    void applySavedViewport({ x, y, zoom })
  },
  { immediate: true },
)

async function commitViewportAfterControl(run: () => Promise<boolean>) {
  syncingViewport = true
  try {
    await run()
  } finally {
    syncingViewport = false
  }
  const next: CanvasViewport = {
    x: viewport.value.x,
    y: viewport.value.y,
    zoom: viewport.value.zoom,
  }
  if (!isViewportEqual(next, props.doc.viewport)) {
    emit('changeViewport', next)
  }
}

function onZoomIn() {
  void commitViewportAfterControl(() => zoomIn({ duration: 150 }))
}

function onZoomOut() {
  void commitViewportAfterControl(() => zoomOut({ duration: 150 }))
}

async function fitAll() {
  await commitViewportAfterControl(() => fitView({ padding: 0.14, maxZoom: 1.15, duration: 180 }))
}

function onFitView() {
  void fitAll()
}

function onMiniMapPanTo(flowPoint: { x: number; y: number }, animate = false) {
  const z = viewport.value.zoom || 1
  const nextX = Math.round((stageSize.value.width / 2 - flowPoint.x * z) * 100) / 100
  const nextY = Math.round((stageSize.value.height / 2 - flowPoint.y * z) * 100) / 100
  void commitViewportAfterControl(() =>
    setViewport({ x: nextX, y: nextY, zoom: z }, animate ? { duration: 140 } : { duration: 0 }),
  )
}

function isInteractiveOrEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false
  const tag = target.tagName
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || tag === 'BUTTON' || tag === 'A' || tag === 'SUMMARY') {
    return true
  }
  if (target.isContentEditable) return true
  if (target.closest('button, a, [role="button"], [role="menuitem"], [role="tab"], [role="radio"], [role="checkbox"], [role="dialog"], [role="menu"]')) {
    return true
  }
  return false
}

function onWindowKeyDown(event: KeyboardEvent) {
  if (event.key === 'Escape' && contextMenu.value) {
    event.preventDefault()
    closeContextMenu()
    return
  }
  if (
    (event.code === 'Space' || event.key === ' ') &&
    !event.defaultPrevented &&
    !event.isComposing &&
    !props.hasOverlayOpen &&
    !event.ctrlKey &&
    !event.metaKey &&
    !event.altKey &&
    !isInteractiveOrEditableTarget(event.target)
  ) {
    event.preventDefault()
    spacePanning.value = true
  }
}

function onWindowKeyUp(event: KeyboardEvent) {
  if (event.code === 'Space' || event.key === ' ') {
    spacePanning.value = false
  }
}

function onWindowBlur() {
  spacePanning.value = false
  closeContextMenu()
}

function onWindowPointerDown() {
  if (contextMenu.value) closeContextMenu()
}

function updateStageSize() {
  const rect = stageEl.value?.getBoundingClientRect()
  if (rect && rect.width > 0 && rect.height > 0) {
    stageSize.value = { width: Math.round(rect.width), height: Math.round(rect.height) }
  }
}

let stageResizeObserver: ResizeObserver | null = null

onMounted(() => {
  updateStageSize()
  if (typeof ResizeObserver !== 'undefined' && stageEl.value) {
    stageResizeObserver = new ResizeObserver(() => updateStageSize())
    stageResizeObserver.observe(stageEl.value)
  }
  window.addEventListener('keydown', onWindowKeyDown)
  window.addEventListener('keyup', onWindowKeyUp)
  window.addEventListener('blur', onWindowBlur)
  window.addEventListener('mousedown', onWindowPointerDown)
})

onBeforeUnmount(() => {
  stageResizeObserver?.disconnect()
  stageResizeObserver = null
  window.removeEventListener('keydown', onWindowKeyDown)
  window.removeEventListener('keyup', onWindowKeyUp)
  window.removeEventListener('blur', onWindowBlur)
  window.removeEventListener('mousedown', onWindowPointerDown)
})

async function focusNode(nodeId: string, avoidInspector = false) {
  const target = props.doc.nodes.find(n => n.id === nodeId)
  if (!target) return
  const rect = stageEl.value?.getBoundingClientRect()
  const width = rect && rect.width > 0 ? rect.width : 960
  const height = rect && rect.height > 0 ? rect.height : 600
  const safeWidth = width > 768 && avoidInspector ? Math.max(360, width - 316) : width
  const z = Math.max(0.75, Math.min(1.15, viewport.value.zoom || 0.9))
  const cx = target.x + (target.width ?? DEFAULT_NODE_WIDTH) / 2
  const cy = target.y + (target.height ?? DEFAULT_NODE_HEIGHT[target.kind]) / 2
  const nextX = Math.round((safeWidth / 2 - cx * z) * 100) / 100
  const nextY = Math.round(((height - 36) / 2 - cy * z) * 100) / 100
  await commitViewportAfterControl(() => setViewport({ x: nextX, y: nextY, zoom: z }, { duration: 220 }))
}

async function ensureNodeVisible(nodeId: string, options?: { avoidInspector?: boolean }) {
  await nextTick()
  const target = props.doc.nodes.find(n => n.id === nodeId)
  if (!target) return
  const rect = stageEl.value?.getBoundingClientRect()
  if (!rect || rect.width <= 0 || rect.height <= 0) return
  const z = viewport.value.zoom || 1
  const isCompact = rect.width <= 768
  const cardW = (isCompact ? 272 : DEFAULT_NODE_WIDTH) * z
  const cardH = DEFAULT_NODE_HEIGHT[target.kind] * z
  const portAllowance = target.kind === 'note' ? 12 : 42
  const left = target.x * z + viewport.value.x
  const right = left + cardW + portAllowance
  const top = target.y * z + viewport.value.y
  const bottom = top + cardH

  const minX = isCompact ? 12 : 24
  const maxX = rect.width - (!isCompact && options?.avoidInspector ? 320 : isCompact ? 12 : 24)
  const minY = isCompact ? 14 : 20
  const maxY = rect.height - 58

  let dx = 0
  if (right > maxX) {
    dx = maxX - right
    if (left + dx < minX) dx = minX - left
  } else if (left < minX) {
    dx = minX - left
  }

  let dy = 0
  if (bottom > maxY) {
    dy = maxY - bottom
    if (top + dy < minY) dy = minY - top
  } else if (top < minY) {
    dy = minY - top
  }

  if (Math.abs(dx) > 4 || Math.abs(dy) > 4) {
    await commitViewportAfterControl(() =>
      setViewport(
        {
          x: Math.round((viewport.value.x + dx) * 100) / 100,
          y: Math.round((viewport.value.y + dy) * 100) / 100,
          zoom: z,
        },
        { duration: 180 },
      ),
    )
  }
}

function getSuggestedPosition(avoidInspector = false): { x: number; y: number } {
  const z = viewport.value.zoom || 1
  const rect = stageEl.value?.getBoundingClientRect()
  if (!rect || rect.width <= 0 || rect.height <= 0) {
    return {
      x: Math.round((80 - viewport.value.x) / z),
      y: Math.round((72 - viewport.value.y) / z),
    }
  }
  const isCompact = rect.width <= 768
  const cardW = (isCompact ? 272 : DEFAULT_NODE_WIDTH) * z
  const safeWidth = !isCompact && avoidInspector ? Math.max(340, rect.width - 320) : rect.width
  const screenX = isCompact
    ? Math.max(12, Math.round((safeWidth - 16 - cardW) / 2))
    : Math.max(36, Math.min(160, Math.round((safeWidth - cardW) * 0.25)))
  const screenY = isCompact ? 24 : 52
  return {
    x: Math.round((screenX - viewport.value.x) / z),
    y: Math.round((screenY - viewport.value.y) / z),
  }
}

function getSelectedNodeIds(): string[] {
  return [...selectedNodeIds.value]
}

defineExpose({ getSuggestedPosition, focusNode, ensureNodeVisible, fitAll, getSelectedNodeIds, closeContextMenu })
</script>
