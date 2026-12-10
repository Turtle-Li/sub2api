<template>
  <section class="cc-bgm-aligner" aria-label="BGM 能量波形与高潮点入点对齐">
    <header class="cc-bgm-aligner-head">
      <div class="cc-bgm-aligner-title-wrap">
        <span class="cc-bgm-aligner-kicker">入点波形与高潮卡点</span>
        <div class="cc-bgm-aligner-meta-line">
          <strong class="cc-bgm-aligner-track-name" :title="trackTitle">{{ trackTitle || '当前配乐' }}</strong>
          <span v-if="sourceBadge" class="cc-bgm-badge" :class="sourceBadgeClass">{{ sourceBadge }}</span>
          <span class="cc-vo-meta">全长 {{ formatTimelineMs(effectiveBgmDurationMs) }}</span>
        </div>
      </div>

      <div class="cc-bgm-aligner-actions">
        <button
          type="button"
          class="cc-btn is-sm"
          :class="{ 'is-primary': isPlayingPreview }"
          :disabled="!canPreview"
          @click="emit('togglePreview', startOffsetMs, windowEndMs)"
        >
          {{ isPlayingPreview ? '停止试听' : `从 ${formatTimelineMs(startOffsetMs)} 试听` }}
        </button>
      </div>
    </header>

    <!-- Smart Climax Alignment Bar -->
    <div class="cc-bgm-climax-bar">
      <div class="cc-bgm-climax-left">
        <span v-if="hasClimaxData" class="cc-bgm-climax-pill">
          <span aria-hidden="true">🔥</span>
          <span>音乐高潮点 {{ formatTimelineMs(climaxMs) }}</span>
        </span>
        <span v-else class="cc-vo-meta">当前曲目暂无高潮能量曲线，可自由拖动窗口设定切入点</span>

        <label v-if="shotOptions.length > 0" class="cc-bgm-shot-picker">
          <span>目标高潮镜</span>
          <select
            :value="selectedClimaxShotIndex"
            class="cc-vo-select cc-bgm-shot-select"
            aria-label="选择视频高潮镜头"
            @change="onClimaxShotChange"
          >
            <option v-for="shot in shotOptions" :key="shot.index" :value="shot.index">
              第 {{ shot.index + 1 }} 镜 · {{ shot.title }} ({{ formatTimelineMs(shot.startMs) }})
            </option>
          </select>
        </label>
      </div>

      <button
        type="button"
        class="cc-btn is-sm cc-bgm-align-btn"
        :disabled="!canAutoAlign"
        :title="
          !hasClimaxData
            ? '当前音频尚未包含高潮点分析数据'
            : shotOptions.length === 0
              ? '请先在镜头串片中至少启用 1 个视频镜头'
              : '自动将音乐最强高潮点对齐到所选高潮镜头'
        "
        @click="alignToClimaxShot"
      >
        <span aria-hidden="true">✨</span>
        <span>一键对齐高潮镜</span>
      </button>
    </div>

    <!-- Interactive Waveform + Draggable Selection Window -->
    <div
      ref="trackRef"
      class="cc-bgm-wave-stage"
      :class="{ 'is-dragging': dragging, 'is-looped': isVideoLongerThanBgm }"
      role="slider"
      tabindex="0"
      aria-label="拖动调整 BGM 切入入点"
      :aria-valuemin="0"
      :aria-valuemax="maxStartOffsetMs"
      :aria-valuenow="startOffsetMs"
      :aria-valuetext="`入点 ${formatTimelineMs(startOffsetMs)}，结束 ${formatTimelineMs(windowEndMs)}`"
      @pointerdown="onTrackPointerDown"
      @keydown="onKeydown"
    >
      <!-- Energy Bars -->
      <div class="cc-bgm-wave-bars" aria-hidden="true">
        <span
          v-for="(bar, idx) in displayBars"
          :key="idx"
          class="cc-bgm-wave-bar"
          :class="{
            'is-in-window': bar.inWindow,
            'is-hot': bar.isHot,
          }"
          :style="{ height: `${bar.heightPct}%` }"
        />
      </div>

      <!-- Left & Right Dimmed Masks outside Selection Window -->
      <div v-if="windowLeftPct > 0.2" class="cc-bgm-wave-mask is-left" :style="{ width: `${windowLeftPct}%` }" />
      <div
        v-if="windowLeftPct + windowWidthPct < 99.8"
        class="cc-bgm-wave-mask is-right"
        :style="{ left: `${windowLeftPct + windowWidthPct}%`, width: `${Math.max(0, 100 - windowLeftPct - windowWidthPct)}%` }"
      />

      <!-- Draggable Highlight Window (= Video Total Duration) -->
      <div
        class="cc-bgm-window"
        :style="{ left: `${windowLeftPct}%`, width: `${windowWidthPct}%` }"
        @pointerdown.stop="onWindowPointerDown"
      >
        <div class="cc-bgm-window-handle is-left" aria-hidden="true" />
        <div class="cc-bgm-window-label">
          <span>{{ formatTimelineMs(startOffsetMs) }}</span>
          <span class="cc-bgm-window-sep">→</span>
          <span>{{ formatTimelineMs(windowEndMs) }}</span>
        </div>
        <div class="cc-bgm-window-handle is-right" aria-hidden="true" />
      </div>

      <!-- Acoustic Landmarks: Intro / Build / Climax -->
      <div
        v-if="introPct !== null"
        class="cc-bgm-marker is-intro"
        :style="{ left: `${introPct}%` }"
        :title="`铺垫进入：${formatTimelineMs(introMs)}`"
      >
        <span class="cc-bgm-marker-dot" />
      </div>
      <div
        v-if="buildPct !== null"
        class="cc-bgm-marker is-build"
        :style="{ left: `${buildPct}%` }"
        :title="`情绪起势：${formatTimelineMs(buildMs)}`"
      >
        <span class="cc-bgm-marker-dot" />
      </div>
      <button
        v-if="climaxPct !== null"
        type="button"
        class="cc-bgm-marker is-climax"
        :style="{ left: `${climaxPct}%` }"
        :title="`高潮爆发点：${formatTimelineMs(climaxMs)}（点击居中对齐）`"
        @pointerdown.stop
        @click.stop="alignToClimaxShot"
      >
        <span class="cc-bgm-climax-flag">🔥 高潮</span>
      </button>

      <!-- Live Playhead Cursor -->
      <div
        v-if="playheadPct !== null"
        class="cc-bgm-playhead"
        :style="{ left: `${playheadPct}%` }"
        aria-hidden="true"
      />
    </div>

    <!-- Footer Readout + Precision Offset Controls -->
    <footer class="cc-bgm-aligner-foot">
      <div class="cc-bgm-readout-group">
        <span class="cc-bgm-readout-chip">
          切入 <b>{{ formatTimelineMs(startOffsetMs) }}</b>
        </span>
        <span class="cc-bgm-readout-chip">
          成片窗长 <b>{{ formatTimelineMs(effectiveVideoTotalMs) }}</b>
        </span>
        <span v-if="climaxInsideWindowOffsetMs !== null" class="cc-bgm-readout-chip is-climax-hit">
          🔥 高潮将在成片 <b>{{ formatTimelineMs(climaxInsideWindowOffsetMs) }}</b> 处爆发
        </span>
        <span v-else-if="isVideoLongerThanBgm" class="cc-bgm-readout-chip">
          成片长于配乐，末尾自动平滑循环
        </span>
      </div>

      <div class="cc-bgm-offset-tools">
        <label class="cc-bgm-offset-input-wrap">
          <span>入点 (秒)</span>
          <input
            type="number"
            min="0"
            :max="Number((maxStartOffsetMs / 1000).toFixed(1))"
            step="0.5"
            class="cc-vo-select cc-bgm-offset-num"
            :value="Number((startOffsetMs / 1000).toFixed(1))"
            @change="onManualSecInput"
          />
        </label>
        <button
          v-if="startOffsetMs > 0"
          type="button"
          class="cc-vo-clear-btn"
          @click="updateOffset(0)"
        >
          归零
        </button>
      </div>
    </footer>

    <p v-if="alignFeedback" class="cc-bgm-align-feedback" role="status">
      {{ alignFeedback }}
    </p>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { computeBgmClimaxStartOffsetMs } from './audioApi'
import { formatTimelineMs } from './exportApi'

export interface AlignerShotOption {
  readonly index: number
  readonly title: string
  readonly startMs: number
  readonly endMs: number
  readonly climaxOffsetMs: number
}

const props = withDefaults(
  defineProps<{
    trackTitle: string
    sourceBadge?: string
    sourceBadgeTone?: 'accent' | 'amber' | 'neutral'
    bgmDurationMs: number
    energyCurve?: readonly number[]
    introMs?: number
    buildMs?: number
    climaxMs?: number
    videoTotalMs: number
    startOffsetMs: number
    climaxShotIndex?: number
    shotOptions: readonly AlignerShotOption[]
    canPreview?: boolean
    isPlayingPreview?: boolean
    previewCurrentMs?: number | null
  }>(),
  {
    sourceBadge: '',
    sourceBadgeTone: 'neutral',
    energyCurve: () => [],
    introMs: 0,
    buildMs: 0,
    climaxMs: 0,
    climaxShotIndex: undefined,
    canPreview: true,
    isPlayingPreview: false,
    previewCurrentMs: null,
  },
)

const emit = defineEmits<{
  'update:startOffsetMs': [ms: number]
  'update:climaxShotIndex': [index: number]
  togglePreview: [startMs: number, endMs: number]
  seekPreview: [ms: number]
}>()

const trackRef = ref<HTMLElement | null>(null)
const dragging = ref(false)
const alignFeedback = ref('')
let dragStartClientX = 0
let dragOriginOffsetMs = 0
let dragMode: 'window' | 'track' = 'window'
let feedbackTimer: ReturnType<typeof setTimeout> | null = null

const effectiveBgmDurationMs = computed(() => Math.max(1000, Math.round(props.bgmDurationMs || 180_000)))
const effectiveVideoTotalMs = computed(() => Math.max(1000, Math.round(props.videoTotalMs || 15_000)))
const isVideoLongerThanBgm = computed(() => effectiveVideoTotalMs.value >= effectiveBgmDurationMs.value)
const maxStartOffsetMs = computed(() => Math.max(0, effectiveBgmDurationMs.value - effectiveVideoTotalMs.value))

const clampedStartOffsetMs = computed(() =>
  Math.max(0, Math.min(maxStartOffsetMs.value, Math.round(props.startOffsetMs || 0))),
)
const windowEndMs = computed(() =>
  Math.min(effectiveBgmDurationMs.value, clampedStartOffsetMs.value + effectiveVideoTotalMs.value),
)

const windowLeftPct = computed(() => (clampedStartOffsetMs.value / effectiveBgmDurationMs.value) * 100)
const windowWidthPct = computed(() => {
  const ratio = Math.min(1, effectiveVideoTotalMs.value / effectiveBgmDurationMs.value)
  return Math.max(6, ratio * 100)
})

const hasClimaxData = computed(() => (props.climaxMs ?? 0) > 0 && (props.climaxMs ?? 0) <= effectiveBgmDurationMs.value)

const selectedClimaxShotIndex = computed(() => {
  if (
    typeof props.climaxShotIndex === 'number' &&
    props.shotOptions.some(s => s.index === props.climaxShotIndex)
  ) {
    return props.climaxShotIndex
  }
  if (props.shotOptions.length === 0) return 0
  // Default to the penultimate shot (typical narrative peak) or the last shot for short 1-2 clip edits
  const fallbackPos = props.shotOptions.length >= 3 ? props.shotOptions.length - 2 : props.shotOptions.length - 1
  return props.shotOptions[fallbackPos]!.index
})

const canAutoAlign = computed(() => hasClimaxData.value && props.shotOptions.length > 0 && !isVideoLongerThanBgm.value)

const sourceBadgeClass = computed(() => {
  if (props.sourceBadgeTone === 'amber') return 'is-amber'
  if (props.sourceBadgeTone === 'accent') return 'is-accent'
  return ''
})

function buildFallbackCurve(count = 72): number[] {
  const out: number[] = []
  for (let i = 0; i < count; i++) {
    const t = i / Math.max(1, count - 1)
    const arch = 0.24 + 0.56 * Math.sin(t * Math.PI)
    const ripple = 0.14 * Math.sin(i * 1.35) + 0.08 * Math.cos(i * 2.7)
    out.push(Math.max(0.12, Math.min(0.95, arch + ripple)))
  }
  return out
}

const normalizedCurve = computed(() => {
  const src = props.energyCurve && props.energyCurve.length >= 8 ? props.energyCurve : buildFallbackCurve(72)
  const targetCount = Math.min(96, Math.max(48, src.length))
  if (src.length === targetCount) {
    return src.map(v => Math.max(0.06, Math.min(1, Number.isFinite(v) ? v : 0.2)))
  }
  const resampled: number[] = []
  for (let i = 0; i < targetCount; i++) {
    const pos = (i / (targetCount - 1)) * (src.length - 1)
    const lo = Math.floor(pos)
    const hi = Math.min(src.length - 1, Math.ceil(pos))
    const frac = pos - lo
    const v = (src[lo] ?? 0.2) * (1 - frac) + (src[hi] ?? 0.2) * frac
    resampled.push(Math.max(0.06, Math.min(1, Number.isFinite(v) ? v : 0.2)))
  }
  return resampled
})

const climaxPct = computed(() => {
  if (!hasClimaxData.value) return null
  return Math.max(1.5, Math.min(98.5, ((props.climaxMs ?? 0) / effectiveBgmDurationMs.value) * 100))
})

const introPct = computed(() => {
  const ms = props.introMs ?? 0
  if (ms <= 0 || ms >= effectiveBgmDurationMs.value) return null
  return Math.max(1, Math.min(99, (ms / effectiveBgmDurationMs.value) * 100))
})

const buildPct = computed(() => {
  const ms = props.buildMs ?? 0
  if (ms <= 0 || ms >= effectiveBgmDurationMs.value) return null
  return Math.max(1, Math.min(99, (ms / effectiveBgmDurationMs.value) * 100))
})

const displayBars = computed(() => {
  const curve = normalizedCurve.value
  const total = curve.length
  const winStart = windowLeftPct.value
  const winEnd = windowLeftPct.value + windowWidthPct.value
  const cPct = climaxPct.value

  return curve.map((val, idx) => {
    const pct = ((idx + 0.5) / total) * 100
    const inWindow = pct >= winStart && pct <= winEnd
    const nearClimax = cPct !== null && Math.abs(pct - cPct) <= 4.5
    const isHot = (hasClimaxData.value && (nearClimax || val >= 0.86)) && inWindow
    return {
      heightPct: Math.max(12, Math.round(val * 100)),
      inWindow,
      isHot,
    }
  })
})

const playheadPct = computed(() => {
  if (!props.isPlayingPreview || props.previewCurrentMs == null || !Number.isFinite(props.previewCurrentMs)) {
    return null
  }
  const pct = (props.previewCurrentMs / effectiveBgmDurationMs.value) * 100
  return Math.max(0, Math.min(100, pct))
})

const climaxInsideWindowOffsetMs = computed(() => {
  if (!hasClimaxData.value) return null
  const c = props.climaxMs ?? 0
  if (c >= clampedStartOffsetMs.value && c <= windowEndMs.value) {
    return c - clampedStartOffsetMs.value
  }
  return null
})

function updateOffset(nextMs: number, triggerSeek = false): void {
  const clamped = Math.max(0, Math.min(maxStartOffsetMs.value, Math.round(nextMs)))
  emit('update:startOffsetMs', clamped)
  if (triggerSeek && props.isPlayingPreview) {
    emit('seekPreview', clamped)
  }
}

function showFeedback(text: string): void {
  alignFeedback.value = text
  if (feedbackTimer) clearTimeout(feedbackTimer)
  feedbackTimer = setTimeout(() => {
    alignFeedback.value = ''
  }, 4200)
}

function onClimaxShotChange(ev: Event): void {
  const val = Number((ev.target as HTMLSelectElement).value)
  if (Number.isFinite(val) && val >= 0) {
    emit('update:climaxShotIndex', Math.round(val))
  }
}

function alignToClimaxShot(): void {
  if (!hasClimaxData.value || props.shotOptions.length === 0) return
  const targetShot =
    props.shotOptions.find(s => s.index === selectedClimaxShotIndex.value) ?? props.shotOptions[props.shotOptions.length - 1]
  if (!targetShot) return
  emit('update:climaxShotIndex', targetShot.index)
  const nextOffset = computeBgmClimaxStartOffsetMs(
    effectiveBgmDurationMs.value,
    props.climaxMs ?? 0,
    effectiveVideoTotalMs.value,
    targetShot.climaxOffsetMs,
  )
  updateOffset(nextOffset, true)
  showFeedback(
    `已对齐第 ${targetShot.index + 1} 镜「${targetShot.title}」：切入点已设为 ${formatTimelineMs(nextOffset)}`,
  )
}

function onManualSecInput(ev: Event): void {
  const raw = Number((ev.target as HTMLInputElement).value)
  if (!Number.isFinite(raw)) return
  updateOffset(raw * 1000, true)
}

function onWindowPointerDown(ev: PointerEvent): void {
  if (maxStartOffsetMs.value <= 0) return
  dragging.value = true
  dragMode = 'window'
  dragStartClientX = ev.clientX
  dragOriginOffsetMs = clampedStartOffsetMs.value
  window.addEventListener('pointermove', onPointerMove)
  window.addEventListener('pointerup', onPointerUp)
  window.addEventListener('pointercancel', onPointerUp)
}

function onTrackPointerDown(ev: PointerEvent): void {
  if (maxStartOffsetMs.value <= 0 || !trackRef.value) return
  const rect = trackRef.value.getBoundingClientRect()
  if (rect.width <= 0) return
  const ratio = Math.max(0, Math.min(1, (ev.clientX - rect.left) / rect.width))
  const clickedMs = ratio * effectiveBgmDurationMs.value
  const centeredStart = clickedMs - effectiveVideoTotalMs.value / 2
  updateOffset(centeredStart, false)

  dragging.value = true
  dragMode = 'track'
  dragStartClientX = ev.clientX
  dragOriginOffsetMs = Math.max(0, Math.min(maxStartOffsetMs.value, Math.round(centeredStart)))
  window.addEventListener('pointermove', onPointerMove)
  window.addEventListener('pointerup', onPointerUp)
  window.addEventListener('pointercancel', onPointerUp)
}

function onPointerMove(ev: PointerEvent): void {
  if (!dragging.value || !trackRef.value) return
  const rect = trackRef.value.getBoundingClientRect()
  if (rect.width <= 0) return
  const deltaPx = ev.clientX - dragStartClientX
  const deltaMs = (deltaPx / rect.width) * effectiveBgmDurationMs.value
  updateOffset(dragOriginOffsetMs + deltaMs, false)
  if (dragMode === 'window') {
    alignFeedback.value = ''
  }
}

function onPointerUp(): void {
  if (!dragging.value) return
  dragging.value = false
  window.removeEventListener('pointermove', onPointerMove)
  window.removeEventListener('pointerup', onPointerUp)
  window.removeEventListener('pointercancel', onPointerUp)
  if (props.isPlayingPreview) {
    emit('seekPreview', clampedStartOffsetMs.value)
  }
}

function onKeydown(ev: KeyboardEvent): void {
  if (maxStartOffsetMs.value <= 0) return
  const step = ev.shiftKey ? 2000 : 500
  if (ev.key === 'ArrowLeft') {
    ev.preventDefault()
    updateOffset(clampedStartOffsetMs.value - step, true)
  } else if (ev.key === 'ArrowRight') {
    ev.preventDefault()
    updateOffset(clampedStartOffsetMs.value + step, true)
  } else if (ev.key === 'Home') {
    ev.preventDefault()
    updateOffset(0, true)
  } else if (ev.key === 'End') {
    ev.preventDefault()
    updateOffset(maxStartOffsetMs.value, true)
  }
}

onBeforeUnmount(() => {
  if (feedbackTimer) clearTimeout(feedbackTimer)
  window.removeEventListener('pointermove', onPointerMove)
  window.removeEventListener('pointerup', onPointerUp)
  window.removeEventListener('pointercancel', onPointerUp)
})
</script>
