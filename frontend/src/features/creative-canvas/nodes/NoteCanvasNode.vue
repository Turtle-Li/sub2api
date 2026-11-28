<template>
  <article
    class="cc-node is-note"
    :class="[colorClass, { 'is-selected': selected }]"
    :style="nodeStyle"
    :aria-label="node.title || '灵感便签'"
  >
    <div class="cc-node-head">
      <span class="cc-pill">灵感便签</span>
      <span v-if="node.color" class="cc-note-color-dot" :class="`is-${node.color}`" aria-hidden="true" />
    </div>

    <div class="cc-node-body nodrag nopan">
      <input
        class="cc-note-input"
        type="text"
        :value="node.title || ''"
        maxlength="120"
        placeholder="便签标题"
        aria-label="便签标题"
        @input="emit('updateTitle', node.id, ($event.target as HTMLInputElement).value)"
        @blur="emit('commitEdit')"
      />
      <textarea
        class="cc-textarea cc-note-textarea"
        rows="4"
        :value="node.prompt || ''"
        maxlength="4000"
        placeholder="记录镜头构想、节奏或分支对比笔记…"
        aria-label="灵感文字"
        @input="emit('updatePrompt', node.id, ($event.target as HTMLTextAreaElement).value)"
        @blur="emit('commitEdit')"
      />
    </div>
    <Handle type="source" :position="Position.Right" />
    <button
      type="button"
      class="cc-resize-handle nodrag nopan"
      aria-label="拖拽调整便签尺寸"
      title="拖拽调整尺寸"
      @pointerdown.stop.prevent="onResizeStart"
    >
      <svg viewBox="0 0 12 12" width="11" height="11" aria-hidden="true">
        <path d="M10.5 3.5 3.5 10.5M10.5 7.5 7.5 10.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
      </svg>
    </button>
  </article>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount } from 'vue'
import { Handle, Position } from '@xyflow/vue'
import { DEFAULT_NODE_HEIGHT, DEFAULT_NODE_WIDTH, MAX_NODE_HEIGHT, MAX_NODE_WIDTH, MIN_NODE_HEIGHT, MIN_NODE_WIDTH } from '../document'
import type { CanvasNodeColor, CanvasNodeDoc } from '../types'

const props = withDefaults(defineProps<{
  node: CanvasNodeDoc
  selected: boolean
  zoom?: number
}>(), {
  zoom: 1,
})

const emit = defineEmits<{
  updateTitle: [nodeId: string, title: string]
  updatePrompt: [nodeId: string, prompt: string]
  updateStyle: [nodeId: string, patch: { color?: CanvasNodeColor | ''; width?: number; height?: number }, shouldCommit: boolean]
  commitEdit: []
}>()

const colorClass = computed(() => (props.node.color ? `cc-tint-${props.node.color}` : ''))
const nodeStyle = computed(() => {
  const style: Record<string, string> = {}
  if (props.node.width) style.width = `${props.node.width}px`
  if (props.node.height) style.minHeight = `${props.node.height}px`
  return style
})

let cleanupListeners: (() => void) | null = null

function onResizeStart(event: PointerEvent) {
  cleanupListeners?.()
  const startX = event.clientX
  const startY = event.clientY
  const startW = props.node.width ?? DEFAULT_NODE_WIDTH
  const startH = props.node.height ?? DEFAULT_NODE_HEIGHT.note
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
