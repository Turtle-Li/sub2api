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
        class="cc-modal-card cc-reel-card"
        role="dialog"
        aria-modal="true"
        tabindex="-1"
        aria-label="分镜串片连播"
        @keydown.esc.stop.prevent="emit('close')"
        @keydown.tab="trapTab"
      >
        <div class="cc-modal-head">
          <div class="cc-reel-head-copy">
            <h3>串片连播</h3>
            <span class="cc-pill is-vid">共 {{ shots.length }} 镜</span>
            <span v-if="currentShot" class="cc-meta">
              当前：镜 {{ currentShot.shotNumber }} · {{ currentShot.nodeTitle }}（{{ currentShot.takeLabel }}）
            </span>
          </div>
          <div class="cc-switcher-head-actions">
            <label class="cc-reel-toggle">
              <input v-model="autoAdvance" type="checkbox" />
              <span>播完自动连下一镜</span>
            </label>
            <button
              v-if="currentShot"
              type="button"
              class="cc-btn is-sm"
              @click="emit('locateNode', currentShot.nodeId); emit('close')"
            >
              定位到节点
            </button>
            <button
              ref="closeBtnRef"
              type="button"
              class="cc-btn is-sm"
              aria-label="关闭串片连播"
              @click="emit('close')"
            >
              关闭
            </button>
          </div>
        </div>

        <div v-if="currentShot" class="cc-reel-stage">
          <video
            v-if="videoUrl"
            ref="videoEl"
            :key="currentShot.job.id"
            class="cc-reel-video"
            :src="videoUrl"
            :poster="posterUrl || undefined"
            controls
            autoplay
            playsinline
            @ended="onShotEnded"
          />
          <div v-else class="cc-reel-placeholder" role="status">
            <template v-if="loading">
              <strong>正在读取镜 {{ currentShot.shotNumber }} 成片…</strong>
              <span>{{ currentShot.nodeTitle }}</span>
            </template>
            <template v-else>
              <strong>{{ errorText || '当前成片暂时无法播放' }}</strong>
              <button type="button" class="cc-btn is-sm is-primary" @click="loadCurrentShot">
                重试加载
              </button>
            </template>
          </div>
        </div>

        <div v-else class="cc-reel-empty" role="status">
          <strong>当前画布暂无已完成的成片</strong>
          <p>生成或导入至少 1 个已完成视频节点后，即可在此按分镜链路连续播放。</p>
        </div>

        <div v-if="currentShot?.prompt" class="cc-reel-prompt">
          <b>本镜运镜描述：</b>{{ currentShot.prompt }}
        </div>

        <div v-if="shots.length > 0" class="cc-reel-controls">
          <button
            type="button"
            class="cc-btn is-sm"
            :disabled="activeIndex <= 0"
            @click="goToShot(activeIndex - 1)"
          >
            ← 上一镜
          </button>

          <div class="cc-reel-strip" role="tablist" aria-label="分镜播放队列">
            <button
              v-for="(shot, idx) in shots"
              :key="`${shot.nodeId}-${shot.job.id}`"
              type="button"
              role="tab"
              class="cc-reel-pill"
              :class="{ 'is-active': idx === activeIndex }"
              :aria-selected="idx === activeIndex"
              @click="goToShot(idx)"
            >
              <span class="cc-reel-pill-num">镜 {{ shot.shotNumber }}</span>
              <span class="cc-reel-pill-title">{{ shot.nodeTitle }}</span>
            </button>
          </div>

          <button
            type="button"
            class="cc-btn is-sm is-primary"
            :disabled="activeIndex >= shots.length - 1"
            @click="goToShot(activeIndex + 1)"
          >
            下一镜 →
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { videoStudio } from '@/features/video-studio/api'
import type { VideoPosterCache } from '@/features/video-studio/posterCache'
import type { StoryboardShot } from './screenModel'

const props = defineProps<{
  open: boolean
  shots: readonly StoryboardShot[]
  posterCache: VideoPosterCache
  initialNodeId?: string | null
}>()

const emit = defineEmits<{
  close: []
  locateNode: [nodeId: string]
}>()

const dialogRef = ref<HTMLElement>()
const closeBtnRef = ref<HTMLButtonElement>()
const videoEl = ref<HTMLVideoElement>()
const activeIndex = ref(0)
const autoAdvance = ref(true)
const videoUrl = ref('')
const loading = ref(false)
const errorText = ref('')
let controller: AbortController | null = null
let previousFocus: HTMLElement | null = null

function trapTab(event: KeyboardEvent) {
  const root = dialogRef.value
  if (!root) return
  const focusables = Array.from(
    root.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), video, [tabindex]:not([tabindex="-1"])'),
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

const currentShot = computed(() => props.shots[activeIndex.value] ?? null)
const posterUrl = computed(() => (currentShot.value ? props.posterCache.url(currentShot.value.job.id) : ''))

function releaseMedia() {
  controller?.abort()
  controller = null
  if (videoEl.value) {
    videoEl.value.pause()
    videoEl.value.removeAttribute('src')
  }
  if (videoUrl.value) {
    URL.revokeObjectURL(videoUrl.value)
    videoUrl.value = ''
  }
  loading.value = false
  errorText.value = ''
}

async function loadCurrentShot() {
  releaseMedia()
  const shot = currentShot.value
  if (!props.open || !shot) return
  const ctrl = new AbortController()
  controller = ctrl
  loading.value = true
  try {
    const blob = await videoStudio.content(shot.job.id, ctrl.signal)
    if (ctrl.signal.aborted) return
    videoUrl.value = URL.createObjectURL(blob)
  } catch (err) {
    if (ctrl.signal.aborted) return
    errorText.value = err instanceof Error ? err.message : '读取视频成片失败，请稍后重试。'
  } finally {
    if (controller === ctrl) loading.value = false
  }
}

function goToShot(nextIdx: number) {
  if (nextIdx < 0 || nextIdx >= props.shots.length) return
  activeIndex.value = nextIdx
}

function onShotEnded() {
  if (!autoAdvance.value) return
  if (activeIndex.value < props.shots.length - 1) {
    activeIndex.value += 1
  }
}

watch(
  () => props.open,
  async isOpen => {
    if (!isOpen) {
      if (previousFocus?.isConnected) {
        previousFocus.focus({ preventScroll: true })
      }
      previousFocus = null
      return
    }
    previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    const targetIdx = props.initialNodeId
      ? props.shots.findIndex(s => s.nodeId === props.initialNodeId)
      : 0
    activeIndex.value = targetIdx >= 0 ? targetIdx : 0
    await nextTick()
    ;(closeBtnRef.value ?? dialogRef.value)?.focus({ preventScroll: true })
  },
  { immediate: true },
)

watch(
  () => props.open ? currentShot.value?.job.id : undefined,
  id => {
    if (id) void loadCurrentShot()
    else releaseMedia()
  },
  { immediate: true },
)

onBeforeUnmount(releaseMedia)
</script>
