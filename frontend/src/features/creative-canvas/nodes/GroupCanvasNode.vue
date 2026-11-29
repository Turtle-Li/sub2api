<template>
  <section
    class="cc-group-node"
    :class="[colorClass, { 'is-selected': selected }]"
    :style="{ width: `${widthPx}px`, height: `${heightPx}px` }"
    :aria-label="node.title || '区域标注'"
  >
    <header class="cc-group-head">
      <span class="cc-group-dot" aria-hidden="true" />
      <input
        class="cc-group-title-input nodrag nopan"
        type="text"
        maxlength="120"
        :value="node.title || ''"
        placeholder="输入区域标题…"
        aria-label="区域标题"
        @input="emit('updateTitle', node.id, ($event.target as HTMLInputElement).value)"
        @blur="emit('commitEdit')"
      />
    </header>

    <button
      type="button"
      class="cc-resize-handle nodrag nopan"
      aria-label="拖拽调整分组尺寸"
      title="拖拽调整尺寸"
      @pointerdown.stop.prevent="onResizeStart"
    >
      <svg viewBox="0 0 12 12" width="12" height="12" aria-hidden="true">
        <path d="M10.5 3.5 3.5 10.5M10.5 7.5 7.5 10.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
      </svg>
    </button>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount } from 'vue'
import { DEFAULT_GROUP_WIDTH, DEFAULT_NODE_HEIGHT, MAX_NODE_HEIGHT, MAX_NODE_WIDTH, MIN_NODE_HEIGHT, MIN_NODE_WIDTH } from '../document'
import type { CanvasNodeColor, CanvasNodeDoc } from '../types'

const props = defineProps<{
  node: CanvasNodeDoc
  selected: boolean
  zoom: number
}>()

const emit = defineEmits<{
  updateTitle: [nodeId: string, title: string]
  updateStyle: [nodeId: string, patch: { color?: CanvasNodeColor; width?: number; height?: number }, shouldCommit: boolean]
  commitEdit: []
}>()

const widthPx = computed(() => props.node.width ?? DEFAULT_GROUP_WIDTH)
const heightPx = computed(() => props.node.height ?? DEFAULT_NODE_HEIGHT.group)
const colorClass = computed(() => `cc-tint-${props.node.color || 'teal'}`)

let cleanupListeners: (() => void) | null = null

function onResizeStart(event: PointerEvent) {
  cleanupListeners?.()
  const startX = event.clientX
  const startY = event.clientY
  const startW = widthPx.value
  const startH = heightPx.value
  const scale = Math.max(0.2, props.zoom || 1)
  let latestW = startW
  let latestH = startH

  const onMove = (moveEvent: PointerEvent) => {
    latestW = Math.round(Math.max(MIN_NODE_WIDTH, Math.min(MAX_NODE_WIDTH, startW + (moveEvent.clientX - startX) / scale)))
    latestH = Math.round(Math.max(MIN_NODE_HEIGHT, Math.min(MAX_NODE_HEIGHT, startH + (moveEvent.clientY - startY) / scale)))
    emit('updateStyle', props.node.id, { width: latestW, height: latestH }, false)
  }

  const onUp = () => {
    cleanupListeners?.()
    cleanupListeners = null
    if (latestW !== startW || latestH !== startH) {
      emit('updateStyle', props.node.id, { width: latestW, height: latestH }, false)
      emit('commitEdit')
    }
  }

  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onUp, { once: true })
  window.addEventListener('pointercancel', onUp, { once: true })
  cleanupListeners = () => {
    window.removeEventListener('pointermove', onMove)
    window.removeEventListener('pointerup', onUp)
    window.removeEventListener('pointercancel', onUp)
  }
}

onBeforeUnmount(() => {
  cleanupListeners?.()
  cleanupListeners = null
})
</script>
