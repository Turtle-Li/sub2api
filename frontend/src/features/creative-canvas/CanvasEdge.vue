<template>
  <BaseEdge :id="id" :path="edgePath[0]" :style="style" :interaction-width="22" />
  <EdgeLabelRenderer>
    <div
      class="cc-edge-label-wrap nodrag nopan"
      :class="{
        'is-selected': selected,
        'is-locked': locked,
        'has-label': Boolean(displayLabel),
        'is-role-last': role === 'last_frame',
        'is-role-ref': role === 'reference',
      }"
      :style="{
        transform: `translate(-50%, -50%) translate(${labelPos.x}px, ${labelPos.y}px)`,
      }"
      @click.stop="emit('selectEdge', id)"
    >
      <span v-if="displayLabel" class="cc-edge-pill">{{ displayLabel }}</span>
      <button
        v-if="!locked"
        type="button"
        class="cc-edge-del-btn"
        :aria-label="`断开连线 ${displayLabel || ''}`.trim()"
        title="断开此连线 (Delete)"
        @pointerdown.stop
        @click.stop="emit('removeEdge', sourceId, targetId)"
      >
        <svg viewBox="0 0 12 12" width="10" height="10" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
          <path d="M2.5 2.5 9.5 9.5M9.5 2.5 2.5 9.5" />
        </svg>
      </button>
      <span
        v-else-if="selected"
        class="cc-edge-lock-badge"
        title="该分镜已有提交记录，为保护计费与溯源一致，不可断开"
        aria-label="已锁定输入连线"
      >
        <svg viewBox="0 0 16 16" width="10" height="10" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true">
          <rect x="3.5" y="7" width="9" height="6.5" rx="1.5" />
          <path d="M5.5 7V5a2.5 2.5 0 0 1 5 0v2" />
        </svg>
      </span>
    </div>
  </EdgeLabelRenderer>
</template>

<script setup lang="ts">
import { computed, type CSSProperties } from 'vue'
import { BaseEdge, EdgeLabelRenderer, getBezierPath, type Position } from '@xyflow/vue'
import type { FlowEdgeData } from './screenModel'

const props = defineProps<{
  id: string
  source: string
  target: string
  sourceX: number
  sourceY: number
  targetX: number
  targetY: number
  sourcePosition: Position
  targetPosition: Position
  selected?: boolean
  label?: unknown
  data?: FlowEdgeData
  style?: CSSProperties
}>()

const emit = defineEmits<{
  removeEdge: [sourceId: string, targetId: string]
  selectEdge: [edgeId: string]
}>()

const edgePath = computed(() =>
  getBezierPath({
    sourceX: props.sourceX,
    sourceY: props.sourceY,
    sourcePosition: props.sourcePosition,
    targetX: props.targetX,
    targetY: props.targetY,
    targetPosition: props.targetPosition,
  }),
)

const labelPos = computed(() => {
  const dx = props.targetX - props.sourceX
  const dy = props.targetY - props.sourceY
  const dist = Math.hypot(dx, dy)
  // Lift edge pill slightly above tight horizontal connections so it clears ports and the '+' quick-branch button
  const liftY = dist < 180 ? -18 : -10
  return {
    x: edgePath.value[1],
    y: edgePath.value[2] + liftY,
  }
})

const sourceId = computed(() => props.data?.source ?? props.source)
const targetId = computed(() => props.data?.target ?? props.target)
const role = computed(() => props.data?.role)
const locked = computed(() => Boolean(props.data?.locked))
const displayLabel = computed(() => props.data?.label || (typeof props.label === 'string' ? props.label : ''))
</script>
