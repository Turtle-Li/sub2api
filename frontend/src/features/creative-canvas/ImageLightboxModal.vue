<template>
  <Teleport to="body">
    <div
      v-if="open && node"
      class="cc-modal-backdrop cc-glass-backdrop"
      role="presentation"
      @click.self="emit('close')"
    >
      <div
        ref="dialogRef"
        class="cc-modal-card cc-lightbox-card"
        role="dialog"
        aria-modal="true"
        tabindex="-1"
        :aria-label="node.title || '查看图片原图'"
        @keydown.esc.stop.prevent="emit('close')"
        @keydown.tab="trapTab"
      >
        <div class="cc-modal-head">
          <div class="cc-lightbox-title-wrap">
            <h3>{{ node.title || '图片原图' }}</h3>
            <span v-if="node.image" class="cc-pill is-img">第 {{ node.image.index + 1 }} 张</span>
          </div>
          <div class="cc-switcher-head-actions">
            <button
              v-if="canBranch"
              type="button"
              class="cc-btn is-sm is-primary"
              @click="emit('createDraft', node.id); emit('close')"
            >
              + 派生视频草稿
            </button>
            <button
              ref="closeBtnRef"
              type="button"
              class="cc-btn is-sm"
              aria-label="关闭大图预览"
              @click="emit('close')"
            >
              关闭
            </button>
          </div>
        </div>

        <div class="cc-lightbox-stage">
          <img
            v-if="displayUrl"
            :src="displayUrl"
            :alt="node.title || '高清原图预览'"
            class="cc-lightbox-img"
          />
          <div v-else-if="loading" class="cc-lightbox-status" role="status">
            正在读取授权原图…
          </div>
          <div v-else class="cc-lightbox-status is-error" role="alert">
            {{ errorText || '原图暂时无法读取或授权已失效。' }}
          </div>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { studioAPI } from '@/features/image-studio/api'
import { VIDEO_IMAGE_MAX_BYTES } from '@/features/video-studio/api'
import type { CanvasImageThumbCache } from './imageThumbCache'
import type { CanvasNodeDoc } from './types'

const props = defineProps<{
  open: boolean
  node: CanvasNodeDoc | null
  available: boolean
  userId?: number
  thumbCache: CanvasImageThumbCache
}>()

const emit = defineEmits<{
  close: []
  createDraft: [sourceNodeId: string]
}>()

const dialogRef = ref<HTMLElement>()
const closeBtnRef = ref<HTMLButtonElement>()
const fullUrl = ref('')
const loading = ref(false)
const errorText = ref('')
let controller: AbortController | null = null
let previousFocus: HTMLElement | null = null

function trapTab(event: KeyboardEvent) {
  const root = dialogRef.value
  if (!root) return
  const focusables = Array.from(
    root.querySelectorAll<HTMLElement>('button:not(:disabled), [tabindex]:not([tabindex="-1"])'),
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

const canBranch = computed(() => props.available && Boolean(props.node?.image))
const thumbFallback = computed(() => props.thumbCache.get(props.node?.image).url)
const displayUrl = computed(() => fullUrl.value || thumbFallback.value)

function cleanupFull() {
  controller?.abort()
  controller = null
  if (fullUrl.value) {
    URL.revokeObjectURL(fullUrl.value)
    fullUrl.value = ''
  }
  loading.value = false
  errorText.value = ''
}

async function loadHighRes() {
  cleanupFull()
  if (!props.open || !props.node?.image || !props.available) return
  const locator = props.node.image
  const ctrl = new AbortController()
  controller = ctrl
  loading.value = true
  try {
    const blob = await studioAPI(locator.route, ctrl.signal).image(
      {
        job: { id: locator.batchId },
        item: { custom_id: locator.itemId },
      },
      locator.index,
      typeof props.userId === 'number' && props.userId > 0
        ? { maxBytes: VIDEO_IMAGE_MAX_BYTES, userId: props.userId }
        : undefined,
    )
    if (ctrl.signal.aborted) return
    if (blob && blob.size > 0) {
      fullUrl.value = URL.createObjectURL(blob)
    }
  } catch (err) {
    if (ctrl.signal.aborted) return
    if (!thumbFallback.value) {
      errorText.value = err instanceof Error ? err.message : '无法加载高清原图。'
    }
  } finally {
    if (controller === ctrl) loading.value = false
  }
}

watch(() => [props.open, props.node?.id, props.available] as const, async ([isOpen], prev) => {
  if (isOpen) {
    if (!prev || !prev[0]) {
      previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    }
    void loadHighRes()
    await nextTick()
    ;(closeBtnRef.value ?? dialogRef.value)?.focus({ preventScroll: true })
  } else {
    cleanupFull()
    if (previousFocus?.isConnected) {
      previousFocus.focus({ preventScroll: true })
    }
    previousFocus = null
  }
})

onBeforeUnmount(cleanupFull)
</script>
