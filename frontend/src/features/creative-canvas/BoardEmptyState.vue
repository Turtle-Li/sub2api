<template>
  <section class="cc-empty-state" aria-label="画布列表与新建">
    <div class="cc-empty-card">
      <div class="cc-empty-head">
        <h2>{{ boards.length ? '创作画布' : '新建第一张创作画布' }}</h2>
        <div class="cc-empty-head-right">
          <button
            v-if="boards.length"
            type="button"
            class="cc-btn is-sm"
            :disabled="busy"
            @click="emit('openSwitcher')"
          >
            全部画布 ({{ boards.length }}) ▾
          </button>
        </div>
      </div>

      <form class="cc-create-form cc-create-bar is-top" @submit.prevent="submitCreate">
        <input
          v-model="draftTitle"
          type="text"
          class="cc-note-input"
          maxlength="100"
          placeholder="输入新画布名称（可选，留空默认命名）…"
          aria-label="新画布名称"
          :disabled="busy"
        />
        <div class="cc-empty-actions">
          <button type="submit" class="cc-btn is-primary" :disabled="busy">
            {{ busy ? '处理中…' : '+ 新建空白画布' }}
          </button>
          <button
            v-if="error"
            type="button"
            class="cc-btn"
            :disabled="busy"
            @click="emit('retry')"
          >
            重试加载
          </button>
        </div>
      </form>

      <div v-if="busy && !boards.length" class="cc-kv" role="status">
        正在读取画布列表…
      </div>

      <template v-if="boards.length">
        <div class="cc-empty-section-row">
          <span class="cc-empty-section-label">最近画布</span>
          <button
            v-if="boards.length > 4"
            type="button"
            class="cc-text-link"
            :disabled="busy"
            @click="emit('openSwitcher')"
          >
            查看全部 {{ boards.length }} 张 →
          </button>
        </div>

        <div class="cc-dialog-list cc-switcher-grid is-home" role="list" aria-label="已有画布">
          <button
            v-for="item in recentBoards"
            :key="item.id"
            type="button"
            class="cc-dialog-option cc-preview-card"
            :disabled="busy"
            :title="item.title || '未命名画布'"
            @click="emit('openBoard', item.id)"
          >
            <div class="cc-mini-stage" aria-hidden="true">
              <template v-if="previews[item.id]?.status === 'ready'">
                <svg
                  v-if="previews[item.id].nodes.length > 0"
                  class="cc-mini-svg"
                  viewBox="0 0 220 104"
                  preserveAspectRatio="xMidYMid meet"
                >
                  <line
                    v-for="(edge, eIdx) in previews[item.id].edges"
                    :key="`e-${eIdx}`"
                    :x1="edge.x1"
                    :y1="edge.y1"
                    :x2="edge.x2"
                    :y2="edge.y2"
                    class="cc-mini-edge"
                  />
                  <g v-for="node in previews[item.id].nodes" :key="node.id">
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
              <div v-else-if="previews[item.id]?.status === 'loading'" class="cc-mini-loading" />
              <div v-else class="cc-mini-empty">画布预览</div>

              <span v-if="previews[item.id]?.status === 'ready'" class="cc-mini-badge">
                {{ previews[item.id].nodeCount }} 节点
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
        </div>
      </template>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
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
interface BoardPreviewState {
  readonly status: 'loading' | 'ready' | 'error'
  readonly revision: number
  readonly nodeCount: number
  readonly nodes: readonly MiniNode[]
  readonly edges: readonly MiniEdge[]
}

const props = defineProps<{
  boards: readonly CanvasSummary[]
  busy: boolean
  error: string
}>()

const emit = defineEmits<{
  openBoard: [id: string]
  openSwitcher: []
  createBoard: [title: string]
  retry: []
}>()

const draftTitle = ref('')
const previews = reactive<Record<string, BoardPreviewState>>({})
const recentBoards = computed(() => props.boards.slice(0, 4))
let controller: AbortController | null = null

function buildMini(doc: CanvasDocument, revision: number): BoardPreviewState {
  const nodes = doc.nodes || []
  if (!nodes.length) return { status: 'ready', revision, nodeCount: 0, nodes: [], edges: [] }
  const nodeW = 220
  const nodeH = 120
  let minX = Infinity
  let minY = Infinity
  let maxX = -Infinity
  let maxY = -Infinity
  for (const n of nodes) {
    minX = Math.min(minX, n.x)
    minY = Math.min(minY, n.y)
    maxX = Math.max(maxX, n.x + nodeW)
    maxY = Math.max(maxY, n.y + nodeH)
  }
  const pad = 12
  const spanX = Math.max(1, maxX - minX)
  const spanY = Math.max(1, maxY - minY)
  const scale = Math.min((220 - pad * 2) / spanX, (104 - pad * 2) / spanY, 0.22)
  const offsetX = (220 - spanX * scale) / 2
  const offsetY = (104 - spanY * scale) / 2

  const byId = new Map<string, MiniNode>()
  const miniNodes: MiniNode[] = nodes.map(n => {
    const w = Math.max(24, Math.min(54, nodeW * scale))
    const h = Math.max(15, Math.min(32, nodeH * scale))
    const item: MiniNode = {
      id: n.id,
      kind: n.kind,
      x: offsetX + (n.x - minX) * scale,
      y: offsetY + (n.y - minY) * scale,
      w,
      h,
    }
    byId.set(n.id, item)
    return item
  })
  const miniEdges: MiniEdge[] = []
  for (const edge of doc.edges || []) {
    const src = byId.get(edge.source)
    const dst = byId.get(edge.target)
    if (src && dst) {
      miniEdges.push({ x1: src.x + src.w, y1: src.y + src.h / 2, x2: dst.x, y2: dst.y + dst.h / 2 })
    }
  }
  return { status: 'ready', revision, nodeCount: nodes.length, nodes: miniNodes, edges: miniEdges }
}

async function loadRecentPreviews(list: readonly CanvasSummary[]) {
  controller?.abort()
  const nextCtrl = new AbortController()
  controller = nextCtrl
  const targets = list.filter(item => {
    const cached = previews[item.id]
    return !cached || (cached.status === 'ready' && cached.revision !== item.revision)
  })
  if (!targets.length) return
  for (const item of targets) {
    previews[item.id] = { status: 'loading', revision: item.revision, nodeCount: 0, nodes: [], edges: [] }
  }
  await Promise.all(targets.map(async item => {
    try {
      const full = await creativeCanvasApi.get(item.id, nextCtrl.signal)
      if (nextCtrl.signal.aborted) return
      previews[item.id] = buildMini(full.document, full.revision)
    } catch {
      if (nextCtrl.signal.aborted) return
      previews[item.id] = { status: 'error', revision: item.revision, nodeCount: 0, nodes: [], edges: [] }
    }
  }))
}

watch(recentBoards, list => {
  void loadRecentPreviews(list)
}, { immediate: true })

onBeforeUnmount(() => controller?.abort())

function submitCreate() {
  if (props.busy) return
  const title = draftTitle.value.trim() || '未命名画布'
  draftTitle.value = ''
  emit('createBoard', title)
}
</script>
