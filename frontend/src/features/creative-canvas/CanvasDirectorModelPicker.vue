<template>
  <div class="cc-dir-model-picker">
    <button
      ref="triggerRef"
      type="button"
      class="cc-dir-model-trigger"
      :class="{ 'is-open': open }"
      aria-haspopup="listbox"
      :aria-expanded="open"
      aria-label="选择文本模型"
      :title="triggerTooltip"
      :disabled="disabled || !groups.length"
      @click="toggleOpen"
    >
      <span class="cc-dir-model-trigger-name">{{ selected?.modelName || '选择模型' }}</span>
      <span v-if="selected" class="cc-dir-model-trigger-group">{{ selected.groupName }}</span>
      <svg
        class="cc-dir-model-chevron"
        viewBox="0 0 16 16"
        width="12"
        height="12"
        fill="none"
        stroke="currentColor"
        stroke-width="1.8"
        stroke-linecap="round"
        stroke-linejoin="round"
        aria-hidden="true"
      >
        <path d="M4.5 6.5 8 10l3.5-3.5" />
      </svg>
    </button>

    <Teleport to="body">
      <div
        v-if="open"
        ref="menuRef"
        class="cc-dir-model-popover"
        :style="popoverStyle"
        role="listbox"
        aria-label="AI 导演可用模型列表"
        @keydown.esc.stop.prevent="closeAndFocusTrigger"
      >
        <div class="cc-dir-model-popover-head">
          <span>选择模型（按量）</span>
          <span class="cc-dir-model-popover-count">{{ totalModels }} 个可用</span>
        </div>

        <div class="cc-dir-model-tree">
          <div
            v-for="group in groups"
            :key="group.groupId"
            class="cc-dir-model-group"
          >
            <button
              type="button"
              class="cc-dir-model-group-head"
              :aria-expanded="!collapsedIds.has(group.groupId)"
              @click="toggleGroupCollapse(group.groupId)"
            >
              <span class="cc-dir-model-group-left">
                <svg
                  class="cc-dir-model-group-arrow"
                  :class="{ 'is-collapsed': collapsedIds.has(group.groupId) }"
                  viewBox="0 0 16 16"
                  width="11"
                  height="11"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.8"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  aria-hidden="true"
                >
                  <path d="M4.5 6.5 8 10l3.5-3.5" />
                </svg>
                <strong class="cc-dir-model-group-name">{{ group.groupName }}</strong>
                <span class="cc-dir-model-group-meta">{{ platformLabel(group.platform) }}</span>
              </span>
              <span class="cc-dir-model-group-right">
                <span class="cc-dir-model-group-rate">{{ formatRate(group.rateMultiplier) }}</span>
                <span class="cc-dir-model-group-num">{{ group.options.length }}</span>
              </span>
            </button>

            <div
              v-if="!collapsedIds.has(group.groupId)"
              class="cc-dir-model-group-list"
            >
              <button
                v-for="opt in group.options"
                :key="opt.id"
                type="button"
                role="option"
                class="cc-dir-model-option"
                :class="{ 'is-selected': selected?.id === opt.id }"
                :aria-selected="selected?.id === opt.id"
                @click="choose(opt.id)"
              >
                <span class="cc-dir-model-option-name">{{ opt.modelName }}</span>
                <span class="cc-dir-model-option-right">
                  <span
                    v-if="opt.model.capabilities?.supports_thinking"
                    class="cc-dir-model-badge"
                  >
                    推理
                  </span>
                  <svg
                    v-if="selected?.id === opt.id"
                    class="cc-dir-model-check"
                    viewBox="0 0 16 16"
                    width="13"
                    height="13"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    aria-hidden="true"
                  >
                    <path d="M3.5 8.5 6.5 11.5 12.5 4.5" />
                  </svg>
                </span>
              </button>
            </div>
          </div>
        </div>
      </div>
    </Teleport>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch, type CSSProperties } from 'vue'
import type { DirectorModelGroupOption, DirectorModelOption } from './useCanvasDirector'

const PLATFORM_SHORT_LABELS: Record<string, string> = {
  openai: 'OpenAI',
  anthropic: 'Claude',
  gemini: 'Gemini',
  antigravity: 'Antigravity',
  deepseek: 'DeepSeek',
  zhipu: 'GLM',
  kimi: 'Kimi',
  minimax: 'MiniMax',
  grok: 'Grok',
  composite: '组合',
}

const props = withDefaults(defineProps<{
  groups: readonly DirectorModelGroupOption[]
  selected: DirectorModelOption | null
  disabled?: boolean
}>(), {
  disabled: false,
})

const emit = defineEmits<{
  select: [modelId: string]
}>()

const open = ref(false)
const triggerRef = ref<HTMLButtonElement | null>(null)
const menuRef = ref<HTMLElement | null>(null)
const collapsedIds = ref<Set<number>>(new Set())
const popoverStyle = ref<CSSProperties>({})

const totalModels = computed(() =>
  props.groups.reduce((sum, g) => sum + g.options.length, 0),
)

const triggerTooltip = computed(() => {
  if (!props.selected) return '选择 AI 导演文本模型'
  const rate = formatRate(props.selected.group.user_rate_multiplier ?? props.selected.group.rate_multiplier)
  return `${props.selected.modelName} · ${props.selected.groupName}（按量 ${rate}）`
})

function platformLabel(platform: string): string {
  return PLATFORM_SHORT_LABELS[platform] || platform
}

function formatRate(rate: number): string {
  if (!Number.isFinite(rate) || rate <= 0) return '按量'
  return `${Number(rate.toFixed(4))}x`
}

function updatePosition(): void {
  const trigger = triggerRef.value
  if (!trigger || typeof window === 'undefined') return
  const rect = trigger.getBoundingClientRect()
  const menuWidth = Math.min(320, Math.max(240, window.innerWidth - 24))
  const preferredMaxH = 340
  const gap = 8
  const spaceAbove = rect.top - 16
  const spaceBelow = window.innerHeight - rect.bottom - 16
  const openUpward = spaceAbove >= Math.min(preferredMaxH, 220) || spaceAbove >= spaceBelow

  let left = rect.right - menuWidth
  if (left < 12) left = 12
  if (left + menuWidth > window.innerWidth - 12) {
    left = Math.max(12, window.innerWidth - 12 - menuWidth)
  }

  if (openUpward) {
    const maxHeight = Math.max(140, Math.min(preferredMaxH, spaceAbove - gap))
    popoverStyle.value = {
      position: 'fixed',
      left: `${Math.round(left)}px`,
      bottom: `${Math.round(window.innerHeight - rect.top + gap)}px`,
      width: `${Math.round(menuWidth)}px`,
      maxHeight: `${Math.round(maxHeight)}px`,
    }
  } else {
    const maxHeight = Math.max(140, Math.min(preferredMaxH, spaceBelow - gap))
    popoverStyle.value = {
      position: 'fixed',
      left: `${Math.round(left)}px`,
      top: `${Math.round(rect.bottom + gap)}px`,
      width: `${Math.round(menuWidth)}px`,
      maxHeight: `${Math.round(maxHeight)}px`,
    }
  }
}

function close(): void {
  open.value = false
}

function closeAndFocusTrigger(): void {
  open.value = false
  void nextTick(() => triggerRef.value?.focus())
}

function toggleOpen(): void {
  if (props.disabled || !props.groups.length) return
  if (open.value) {
    close()
    return
  }
  open.value = true
  // Ensure the group containing the currently selected model is expanded
  if (props.selected && collapsedIds.value.has(props.selected.groupId)) {
    const next = new Set(collapsedIds.value)
    next.delete(props.selected.groupId)
    collapsedIds.value = next
  }
  updatePosition()
  void nextTick(() => updatePosition())
}

function toggleGroupCollapse(groupId: number): void {
  const next = new Set(collapsedIds.value)
  if (next.has(groupId)) next.delete(groupId)
  else next.add(groupId)
  collapsedIds.value = next
}

function choose(modelId: string): void {
  emit('select', modelId)
  close()
}

function onDocumentPointerDown(event: PointerEvent): void {
  if (!open.value) return
  const target = event.target as Node | null
  if (!target) return
  if (triggerRef.value?.contains(target) || menuRef.value?.contains(target)) return
  close()
}

function onDocumentKeydown(event: KeyboardEvent): void {
  if (!open.value) return
  if (event.key === 'Escape') {
    event.preventDefault()
    event.stopPropagation()
    closeAndFocusTrigger()
  }
}

function onWindowViewportChange(): void {
  if (!open.value) return
  updatePosition()
}

watch(open, isOpen => {
  if (typeof window === 'undefined') return
  if (isOpen) {
    window.addEventListener('pointerdown', onDocumentPointerDown, true)
    window.addEventListener('keydown', onDocumentKeydown, true)
    window.addEventListener('resize', onWindowViewportChange)
  } else {
    window.removeEventListener('pointerdown', onDocumentPointerDown, true)
    window.removeEventListener('keydown', onDocumentKeydown, true)
    window.removeEventListener('resize', onWindowViewportChange)
  }
})

watch(() => props.disabled, isDisabled => {
  if (isDisabled && open.value) close()
})

onBeforeUnmount(() => {
  if (typeof window === 'undefined') return
  window.removeEventListener('pointerdown', onDocumentPointerDown, true)
  window.removeEventListener('keydown', onDocumentKeydown, true)
  window.removeEventListener('resize', onWindowViewportChange)
})
</script>
