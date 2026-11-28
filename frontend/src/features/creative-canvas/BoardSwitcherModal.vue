<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="cc-modal-backdrop cc-glass-backdrop"
      role="presentation"
      @click.self="emit('close')"
    >
      <div
        ref="dialogRef"
        class="cc-modal-card cc-switcher-card"
        role="dialog"
        aria-modal="true"
        aria-label="切换或新建创作画布"
        tabindex="-1"
        @keydown.esc.stop.prevent="emit('close')"
        @keydown.tab="trapTab"
      >
        <div class="cc-modal-head">
          <div class="cc-switcher-title-wrap">
            <h3>全部画布</h3>
            <span class="cc-pill">{{ boards.length }} 张</span>
          </div>
          <div class="cc-switcher-head-actions">
            <button
              type="button"
              class="cc-btn is-sm is-primary"
              :disabled="busy"
              @click="emit('createBoard')"
            >
              + 新建画布
            </button>
            <button
              type="button"
              class="cc-btn is-sm"
              aria-label="关闭画布切换弹窗"
              @click="emit('close')"
            >
              关闭
            </button>
          </div>
        </div>

        <div class="cc-switcher-search-bar">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" aria-hidden="true">
            <circle cx="11" cy="11" r="7" />
            <path d="m20 20-3.5-3.5" />
          </svg>
          <input
            ref="searchRef"
            v-model="query"
            type="search"
            class="cc-switcher-search-input"
            placeholder="搜索画布名称…"
            aria-label="搜索画布"
          />
        </div>

        <div v-if="filteredBoards.length" class="cc-switcher-grid" role="list" aria-label="画布列表">
          <div
            v-for="item in filteredBoards"
            :key="item.id"
            role="listitem"
            class="cc-preview-card-shell"
          >
            <button
              type="button"
              class="cc-preview-card"
              :class="{ 'is-current': item.id === currentBoardId }"
              :disabled="busy"
              :title="item.title || '未命名画布'"
              @click="chooseBoard(item.id)"
            >
              <div class="cc-mini-stage" aria-hidden="true">
                <template v-if="previewFor(item)?.status === 'ready'">
                  <svg
                    v-if="previewFor(item)!.nodes.length > 0"
                    class="cc-mini-svg"
                    viewBox="0 0 220 104"
                    preserveAspectRatio="xMidYMid meet"
                  >
                    <line
                      v-for="(edge, eIdx) in previewFor(item)!.edges"
                      :key="`e-${eIdx}`"
                      :x1="edge.x1"
                      :y1="edge.y1"
                      :x2="edge.x2"
                      :y2="edge.y2"
                      class="cc-mini-edge"
                    />
                    <g v-for="node in previewFor(item)!.nodes" :key="node.id">
                      <rect
                        :x="node.x"
                        :y="node.y"
                        :width="node.w"
                        :height="node.h"
                        rx="4"
                        class="cc-mini-node"
                        :class="`is-${node.kind}`"
                      />
                      <rect
                        v-if="node.kind !== 'group'"
                        :x="node.x + 4"
                        :y="node.y + 4"
                        :width="Math.max(8, node.w * 0.56)"
                        height="3"
                        rx="1.5"
                        class="cc-mini-node-bar"
                      />
                    </g>
                  </svg>
                  <div v-else class="cc-mini-empty">空白画布</div>
                </template>
                <div v-else-if="previewFor(item)?.status === 'loading'" class="cc-mini-loading" />
                <div v-else class="cc-mini-empty">预览待加载</div>

                <span v-if="item.id === currentBoardId" class="cc-mini-badge is-current">当前</span>
                <span v-else-if="previewFor(item)?.status === 'ready'" class="cc-mini-badge">
                  {{ previewFor(item)!.nodeCount }} 节点<template v-if="previewFor(item)!.edgeCount"> · {{ previewFor(item)!.edgeCount }} 连线</template>
                </span>
              </div>

              <div class="cc-preview-card-foot">
                <strong :title="item.title || '未命名画布'">{{ item.title || '未命名画布' }}</strong>
                <div class="cc-preview-card-meta">
                  <span :title="item.updated_at ? `更新于 ${formatBoardTime(item.updated_at)}` : undefined">
                    {{ item.updated_at ? formatBoardTime(item.updated_at) : '刚刚' }}
                  </span>
                  <span class="cc-pill">v{{ item.revision }}</span>
                </div>
              </div>
            </button>
            <button
              type="button"
              class="cc-preview-dup-btn"
              :disabled="busy"
              :aria-label="`复制画布「${item.title || '未命名画布'}」`"
              title="复制布局与连线为新副本（不复制历史成片）"
              @click.stop="emit('duplicateBoard', item.id)"
            >
              复制
            </button>
          </div>
        </div>

        <div v-else class="cc-switcher-empty" role="status">
          <strong>{{ boards.length ? '没有匹配的画布' : '还没有创作画布' }}</strong>
          <p>{{ boards.length ? '试试调整搜索关键词，或直接新建画布。' : '点击右上角“+ 新建画布”即可开始编排。' }}</p>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { creativeCanvasApi } from './api'
import { formatBoardTime } from './screenModel'
import type { CanvasDocument, CanvasNodeKind, CanvasSummary } from './types'

interface MiniNode {
  readonly id: string
  readonly kind: CanvasNodeKind
  readonly x: number
  readonly y: number
  readonly w: number
  readonly h: number
}

interface MiniEdge {
  readonly x1: number
  readonly y1: number
  readonly x2: number
  readonly y2: number
}

interface BoardMiniPreview {
  readonly status: 'loading' | 'ready' | 'error'
  readonly revision: number
  readonly nodeCount: number
  readonly edgeCount: number
  readonly nodes: readonly MiniNode[]
  readonly edges: readonly MiniEdge[]
}

const props = defineProps<{
  open: boolean
  boards: readonly CanvasSummary[]
  currentBoardId?: string
  currentDocument?: CanvasDocument | null
  busy: boolean
}>()

const emit = defineEmits<{
  close: []
  selectBoard: [id: string]
  createBoard: []
  duplicateBoard: [id: string]
}>()

const dialogRef = ref<HTMLElement>()
const searchRef = ref<HTMLInputElement>()
const query = ref('')
const previews = reactive<Record<string, BoardMiniPreview>>({})
let loadController: AbortController | null = null

const filteredBoards = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return props.boards
  return props.boards.filter(item => (item.title || '未命名画布').toLowerCase().includes(q))
})

function buildMiniFromPoints(
  points: readonly { readonly id: string; readonly kind: CanvasNodeKind; readonly x: number; readonly y: number }[],
  edgesInput: readonly { readonly source: string; readonly target: string }[],
  revision: number,
  nodeCount: number,
  edgeCount: number,
): BoardMiniPreview {
  if (!points.length) {
    return { status: 'ready', revision, nodeCount, edgeCount, nodes: [], edges: [] }
  }
  const nodeW = 220
  const nodeH = 120
  let minX = Infinity
  let minY = Infinity
  let maxX = -Infinity
  let maxY = -Infinity
  for (const n of points) {
    const w = n.kind === 'group' ? 380 : nodeW
    const h = n.kind === 'group' ? 220 : nodeH
    minX = Math.min(minX, n.x)
    minY = Math.min(minY, n.y)
    maxX = Math.max(maxX, n.x + w)
    maxY = Math.max(maxY, n.y + h)
  }
  const pad = 12
  const spanX = Math.max(1, maxX - minX)
  const spanY = Math.max(1, maxY - minY)
  const scale = Math.min((220 - pad * 2) / spanX, (104 - pad * 2) / spanY, 0.22)
  const offsetX = (220 - spanX * scale) / 2
  const offsetY = (104 - spanY * scale) / 2

  const byId = new Map<string, MiniNode>()
  const ordered = [
    ...points.filter(p => p.kind === 'group'),
    ...points.filter(p => p.kind !== 'group'),
  ]
  const miniNodes: MiniNode[] = ordered.map(n => {
    const baseW = n.kind === 'group' ? 380 : nodeW
    const baseH = n.kind === 'group' ? 220 : nodeH
    const w = Math.max(20, Math.min(n.kind === 'group' ? 92 : 54, baseW * scale))
    const h = Math.max(14, Math.min(n.kind === 'group' ? 56 : 32, baseH * scale))
    const x = offsetX + (n.x - minX) * scale
    const y = offsetY + (n.y - minY) * scale
    const item: MiniNode = { id: n.id, kind: n.kind, x, y, w, h }
    byId.set(n.id, item)
    return item
  })
  const miniEdges: MiniEdge[] = []
  for (const edge of edgesInput) {
    const src = byId.get(edge.source)
    const dst = byId.get(edge.target)
    if (!src || !dst) continue
    miniEdges.push({
      x1: src.x + src.w,
      y1: src.y + src.h / 2,
      x2: dst.x,
      y2: dst.y + dst.h / 2,
    })
  }
  return { status: 'ready', revision, nodeCount, edgeCount, nodes: miniNodes, edges: miniEdges }
}

function buildMiniTopology(doc: CanvasDocument, revision: number): BoardMiniPreview {
  const nodes = doc.nodes || []
  const edges = doc.edges || []
  return buildMiniFromPoints(nodes, edges, revision, nodes.length, edges.length)
}

function previewFor(item: CanvasSummary): BoardMiniPreview | undefined {
  if (item.id === props.currentBoardId && props.currentDocument) {
    return buildMiniTopology(props.currentDocument, -1)
  }
  if (Array.isArray(item.preview_nodes) || typeof item.node_count === 'number') {
    const pts = (item.preview_nodes ?? []).map((p, idx) => ({
      id: `${item.id}-${idx}`,
      kind: p.kind,
      x: p.x,
      y: p.y,
    }))
    const edges = (item.preview_edges ?? [])
      .filter(e => e.source >= 0 && e.source < pts.length && e.target >= 0 && e.target < pts.length)
      .map(e => ({
        source: `${item.id}-${e.source}`,
        target: `${item.id}-${e.target}`,
      }))
    return buildMiniFromPoints(
      pts,
      edges,
      item.revision,
      item.node_count ?? pts.length,
      item.edge_count ?? edges.length,
    )
  }
  return previews[item.id]
}

async function hydratePreviews() {
  loadController?.abort()
  const controller = new AbortController()
  loadController = controller
  const targets = props.boards.slice(0, 12).filter(item => {
    if (item.id === props.currentBoardId && props.currentDocument) return false
    if (Array.isArray(item.preview_nodes) || typeof item.node_count === 'number') return false
    const cached = previews[item.id]
    return !cached || (cached.status === 'ready' && cached.revision !== item.revision)
  })
  for (const item of targets) {
    previews[item.id] = { status: 'loading', revision: item.revision, nodeCount: 0, edgeCount: 0, nodes: [], edges: [] }
  }
  await Promise.all(targets.map(async item => {
    try {
      const full = await creativeCanvasApi.get(item.id, controller.signal)
      if (controller.signal.aborted) return
      previews[item.id] = buildMiniTopology(full.document, full.revision)
    } catch {
      if (controller.signal.aborted) return
      previews[item.id] = { status: 'error', revision: item.revision, nodeCount: 0, edgeCount: 0, nodes: [], edges: [] }
    }
  }))
}

function chooseBoard(id: string) {
  emit('selectBoard', id)
  emit('close')
}

let previousFocus: HTMLElement | null = null

function trapTab(event: KeyboardEvent) {
  const root = dialogRef.value
  if (!root) return
  const focusables = Array.from(
    root.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), [tabindex]:not([tabindex="-1"])'),
  )
  if (!focusables.length) return
  const first = focusables[0]!
  const last = focusables[focusables.length - 1]!
  if (event.shiftKey && document.activeElement === first) {
    event.preventDefault()
    last.focus()
  } else if (!event.shiftKey && document.activeElement === last) {
    event.preventDefault()
    first.focus()
  }
}

watch(() => props.open, async isOpen => {
  if (!isOpen) {
    loadController?.abort()
    if (previousFocus?.isConnected) {
      previousFocus.focus({ preventScroll: true })
    }
    previousFocus = null
    return
  }
  previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
  query.value = ''
  void hydratePreviews()
  await nextTick()
  searchRef.value?.focus()
})
</script>
