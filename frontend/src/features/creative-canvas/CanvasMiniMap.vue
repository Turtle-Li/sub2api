<template>
  <aside
    v-if="nodes.length > 0"
    class="cc-minimap-shell"
    aria-label="画布小地图导航"
  >
    <div class="cc-minimap-head">
      <span>小地图</span>
      <button
        type="button"
        class="cc-minimap-close"
        aria-label="收起小地图"
        title="收起小地图"
        @click="emit('close')"
      >
        ×
      </button>
    </div>

    <svg
      ref="svgRef"
      class="cc-minimap-svg"
      :viewBox="`0 0 ${VIEW_W} ${VIEW_H}`"
      role="application"
      aria-label="点击或拖拽以平移画布视口"
      @pointerdown.prevent="onPointerDown"
    >
      <g class="cc-minimap-edges">
        <line
          v-for="(edge, idx) in projectedEdges"
          :key="idx"
          :x1="edge.x1"
          :y1="edge.y1"
          :x2="edge.x2"
          :y2="edge.y2"
          class="cc-minimap-edge"
        />
      </g>
      <g class="cc-minimap-nodes">
        <rect
          v-for="item in projectedNodes"
          :key="item.id"
          :x="item.x"
          :y="item.y"
          :width="item.w"
          :height="item.h"
          :rx="item.kind === 'group' ? 3 : 2"
          class="cc-minimap-node"
          :class="[`is-${item.kind}`, { 'is-selected': item.selected }]"
        />
      </g>
      <rect
        v-if="viewportRect"
        :x="viewportRect.x"
        :y="viewportRect.y"
        :width="viewportRect.w"
        :height="viewportRect.h"
        rx="3"
        class="cc-minimap-viewport"
      />
    </svg>
  </aside>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { getNodeDimensions } from './document'
import type { CanvasEdgeDoc, CanvasNodeDoc, CanvasViewport } from './types'

const VIEW_W = 196
const VIEW_H = 118
const PAD = 10

const props = defineProps<{
  nodes: readonly CanvasNodeDoc[]
  edges: readonly CanvasEdgeDoc[]
  viewport: CanvasViewport
  stageWidth: number
  stageHeight: number
  selectedNodeId: string | null
}>()

const emit = defineEmits<{
  panTo: [flowPoint: { x: number; y: number }, animate: boolean]
  close: []
}>()

const svgRef = ref<SVGSVGElement>()
const frozenBounds = ref<ReturnType<typeof computeBounds> | null>(null)

function computeBounds() {
  const z = Math.max(0.2, props.viewport.zoom || 1)
  const vpMinX = -props.viewport.x / z
  const vpMinY = -props.viewport.y / z
  const vpMaxX = vpMinX + Math.max(320, props.stageWidth || 960) / z
  const vpMaxY = vpMinY + Math.max(240, props.stageHeight || 600) / z

  let minX = vpMinX
  let minY = vpMinY
  let maxX = vpMaxX
  let maxY = vpMaxY

  for (const node of props.nodes) {
    const dim = getNodeDimensions(node)
    minX = Math.min(minX, node.x - 60)
    minY = Math.min(minY, node.y - 60)
    maxX = Math.max(maxX, node.x + dim.width + 60)
    maxY = Math.max(maxY, node.y + dim.height + 60)
  }

  const spanX = Math.max(1, maxX - minX)
  const spanY = Math.max(1, maxY - minY)
  const scale = Math.min((VIEW_W - PAD * 2) / spanX, (VIEW_H - PAD * 2) / spanY)
  const offsetX = (VIEW_W - spanX * scale) / 2
  const offsetY = (VIEW_H - spanY * scale) / 2
  return { minX, minY, scale, offsetX, offsetY, vpMinX, vpMinY, vpMaxX, vpMaxY }
}

const bounds = computed(() => {
  const live = computeBounds()
  const frozen = frozenBounds.value
  if (!frozen) return live
  return {
    ...frozen,
    vpMinX: live.vpMinX,
    vpMinY: live.vpMinY,
    vpMaxX: live.vpMaxX,
    vpMaxY: live.vpMaxY,
  }
})

const projectedNodes = computed(() => {
  const b = bounds.value
  // Render groups first so regular cards draw above them
  const ordered = [
    ...props.nodes.filter(n => n.kind === 'group'),
    ...props.nodes.filter(n => n.kind !== 'group'),
  ]
  return ordered.map(node => {
    const dim = getNodeDimensions(node)
    return {
      id: node.id,
      kind: node.kind,
      selected: node.id === props.selectedNodeId,
      x: b.offsetX + (node.x - b.minX) * b.scale,
      y: b.offsetY + (node.y - b.minY) * b.scale,
      w: Math.max(5, dim.width * b.scale),
      h: Math.max(4, dim.height * b.scale),
    }
  })
})

const projectedEdges = computed(() => {
  const map = new Map(projectedNodes.value.map(n => [n.id, n] as const))
  const list: { x1: number; y1: number; x2: number; y2: number }[] = []
  for (const edge of props.edges) {
    const src = map.get(edge.source)
    const dst = map.get(edge.target)
    if (!src || !dst) continue
    list.push({
      x1: src.x + src.w,
      y1: src.y + src.h / 2,
      x2: dst.x,
      y2: dst.y + dst.h / 2,
    })
  }
  return list
})

const viewportRect = computed(() => {
  const b = bounds.value
  return {
    x: b.offsetX + (b.vpMinX - b.minX) * b.scale,
    y: b.offsetY + (b.vpMinY - b.minY) * b.scale,
    w: Math.max(12, (b.vpMaxX - b.vpMinX) * b.scale),
    h: Math.max(8, (b.vpMaxY - b.vpMinY) * b.scale),
  }
})

function emitPanFromClient(clientX: number, clientY: number, animate: boolean) {
  const svg = svgRef.value
  if (!svg) return
  const rect = svg.getBoundingClientRect()
  if (rect.width <= 0 || rect.height <= 0) return
  const vx = ((clientX - rect.left) / rect.width) * VIEW_W
  const vy = ((clientY - rect.top) / rect.height) * VIEW_H
  const b = frozenBounds.value ?? bounds.value
  const flowX = b.minX + (vx - b.offsetX) / b.scale
  const flowY = b.minY + (vy - b.offsetY) / b.scale
  emit('panTo', { x: flowX, y: flowY }, animate)
}

let stopDrag: (() => void) | null = null

function onPointerDown(event: PointerEvent) {
  stopDrag?.()
  frozenBounds.value = computeBounds()
  emitPanFromClient(event.clientX, event.clientY, false)
  const onMove = (e: PointerEvent) => emitPanFromClient(e.clientX, e.clientY, false)
  const onUp = () => {
    stopDrag?.()
    stopDrag = null
    frozenBounds.value = null
  }
  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onUp, { once: true })
  window.addEventListener('pointercancel', onUp, { once: true })
  stopDrag = () => {
    window.removeEventListener('pointermove', onMove)
    window.removeEventListener('pointerup', onUp)
    window.removeEventListener('pointercancel', onUp)
  }
}

onBeforeUnmount(() => {
  stopDrag?.()
  stopDrag = null
  frozenBounds.value = null
})
</script>
