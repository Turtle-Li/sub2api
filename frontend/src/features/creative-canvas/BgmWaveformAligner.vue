<template>
  <section class="cc-bgm-aligner" aria-label="BGM 手动波形精调工具">
    <header class="cc-bgm-aligner-head">
      <div class="cc-bgm-aligner-title-wrap">
        <span class="cc-bgm-aligner-kicker">手动波形精调 · 默认不硬切开头</span>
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
          @click="emit('togglePreview', clampedStartOffsetMs, windowEndMs)"
        >
          {{ isPlayingPreview ? '停止试听' : `从 ${formatTimelineMs(clampedStartOffsetMs)} 试听` }}
        </button>
      </div>
    </header>

    <!-- Playback Strategy Status + Optional Manual Jump Bar -->
    <div class="cc-bgm-climax-bar">
      <div class="cc-bgm-climax-left">
        <span class="cc-bgm-badge" :class="clampedStartOffsetMs === 0 ? 'is-accent' : 'is-amber'">
          <template v-if="clampedStartOffsetMs === 0">
            默认：0:00 原生起播 + 结尾 {{ (fadeOutMs / 1000).toFixed(1) }}s 平滑渐弱
          </template>
          <template v-else>
            手动精调：{{ formatTimelineMs(clampedStartOffsetMs) }} 切入 + 结尾 {{ (fadeOutMs / 1000).toFixed(1) }}s 渐弱
          </template>
        </span>

        <label v-if="shotOptions.length > 0 && hasClimaxData" class="cc-bgm-shot-picker">
          <span>参考高潮镜</span>
          <select
            :value="selectedClimaxShotIndex"
            class="cc-vo-select cc-bgm-shot-select"
            aria-label="选择参考高潮镜头"
            @change="onClimaxShotChange"
          >
            <option v-for="shot in shotOptions" :key="shot.index" :value="shot.index">
              第 {{ shot.index + 1 }} 镜 · {{ shot.title }} ({{ formatTimelineMs(shot.startMs) }})
            </option>
          </select>
        </label>
      </div>

      <div class="cc-export-card-actions">
        <button
          v-if="clampedStartOffsetMs > 0"
          type="button"
          class="cc-btn is-sm"
          title="恢复从 0:00 原生前奏起播"
          @click="resetToOrigin"
        >
          归零 0:00
        </button>
        <button
          v-if="hasClimaxData"
          type="button"
          class="cc-btn is-sm cc-bgm-align-btn"
          :disabled="!canJumpToBreathDip"
          title="手动跳至高潮前最近的乐句换气低谷，避开拦腰硬切"
          @click="jumpToBreathDip"
        >
          <span aria-hidden="true">✨</span>
          <span>跳至高潮前换气点</span>
        </button>
      </div>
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
      :aria-valuenow="clampedStartOffsetMs"
      :aria-valuetext="`入点 ${formatTimelineMs(clampedStartOffsetMs)}，结束 ${formatTimelineMs(windowEndMs)}`"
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
            'is-fadeout': bar.inFadeOut,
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
        <div
          v-if="fadeOutWidthInWindowPct > 1"
          class="cc-bgm-window-fadeout"
          :style="{ width: `${fadeOutWidthInWindowPct}%` }"
          aria-hidden="true"
        />
        <div class="cc-bgm-window-handle is-right" aria-hidden="true" />
      </div>

      <!-- Edge-clamped Window Time Range Chip (never clips at 0% or 100%) -->
      <div class="cc-bgm-window-label" :style="windowChipStyle">
        <span>{{ formatTimelineMs(clampedStartOffsetMs) }}</span>
        <span class="cc-bgm-window-sep">→</span>
        <span>{{ formatTimelineMs(windowEndMs) }}</span>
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
        :title="`音乐高潮参考点：${formatTimelineMs(climaxMs)}（点击跳至高潮前换气点）`"
        @pointerdown.stop
        @click.stop="jumpToBreathDip"
      >
        <span class="cc-bgm-climax-flag">🔥 高潮 {{ formatTimelineMs(climaxMs) }}</span>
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
          切入 <b>{{ formatTimelineMs(clampedStartOffsetMs) }}</b>
        </span>
        <span class="cc-bgm-readout-chip">
          成片窗长 <b>{{ formatTimelineMs(effectiveVideoTotalMs) }}</b>
        </span>
        <span v-if="climaxInsideWindowOffsetMs !== null" class="cc-bgm-readout-chip is-climax-hit">
          🔥 高潮落入成片 <b>{{ formatTimelineMs(climaxInsideWindowOffsetMs) }}</b> 处
        </span>
        <span v-else-if="isVideoLongerThanBgm" class="cc-bgm-readout-chip">
          成片长于配乐，末尾自动平滑循环
        </span>
      </div>

      <div class="cc-bgm-offset-tools">
        <label class="cc-bgm-offset-input-wrap">
          <span>手动入点 (秒)</span>
          <input
            type="number"
            min="0"
            :max="Number((maxStartOffsetMs / 1000).toFixed(1))"
            step="0.5"
            class="cc-vo-select cc-bgm-offset-num"
            :value="Number((clampedStartOffsetMs / 1000).toFixed(1))"
            @change="onManualSecInput"
          />
        </label>
      </div>
    </footer>

    <p v-if="alignFeedback" class="cc-bgm-align-feedback" role="status">
      {{ alignFeedback }}
    </p>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { computeBgmClimaxStartOffsetMs, snapBgmStartToBreathDipMs } from './audioApi'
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
    fadeOutMs?: number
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
    fadeOutMs: 2000,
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

const fadeOutWidthInWindowPct = computed(() => {
  const fade = Math.max(0, props.fadeOutMs || 0)
  if (fade <= 0 || effectiveVideoTotalMs.value <= 0) return 0
  return Math.min(45, (fade / effectiveVideoTotalMs.value) * 100)
})

// Edge-clamped label positioning so the chip never overflows or clips on the left/right edges
const windowChipStyle = computed(() => {
  const centerPct = windowLeftPct.value + windowWidthPct.value / 2
  if (centerPct < 13) {
    return { left: '8px', right: 'auto', transform: 'none' }
  }
  if (centerPct > 87) {
    return { left: 'auto', right: '8px', transform: 'none' }
  }
  return { left: `${centerPct}%`, right: 'auto', transform: 'translateX(-50%)' }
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
  const fallbackPos = props.shotOptions.length >= 3 ? props.shotOptions.length - 2 : props.shotOptions.length - 1
  return props.shotOptions[fallbackPos]!.index
})

const canJumpToBreathDip = computed(() => hasClimaxData.value && !isVideoLongerThanBgm.value)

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
  return Math.max(4, Math.min(92, ((props.climaxMs ?? 0) / effectiveBgmDurationMs.value) * 100))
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
  const fadeStart = winEnd - (fadeOutWidthInWindowPct.value / 100) * windowWidthPct.value
  const cPct = climaxPct.value

  return curve.map((val, idx) => {
    const pct = ((idx + 0.5) / total) * 100
    const inWindow = pct >= winStart && pct <= winEnd
    const inFadeOut = inWindow && fadeOutWidthInWindowPct.value > 1 && pct >= fadeStart
    const nearClimax = cPct !== null && Math.abs(pct - cPct) <= 4.5
    const isHot = hasClimaxData.value && (nearClimax || val >= 0.86) && inWindow
    return {
      heightPct: Math.max(12, Math.round(val * 100)),
      inWindow,
      inFadeOut,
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

function resetToOrigin(): void {
  updateOffset(0, true)
  showFeedback('已恢复默认 0:00 原生起播（保留开场自然节奏，结尾平滑渐弱）')
}

function jumpToBreathDip(): void {
  if (!hasClimaxData.value) return
  const targetShot =
    props.shotOptions.find(s => s.index === selectedClimaxShotIndex.value) ??
    props.shotOptions[props.shotOptions.length - 1]
  const videoClimaxOffset = targetShot ? targetShot.climaxOffsetMs : Math.round(effectiveVideoTotalMs.value * 0.55)
  if (targetShot) {
    emit('update:climaxShotIndex', targetShot.index)
  }
  const rawTarget = computeBgmClimaxStartOffsetMs(
    effectiveBgmDurationMs.value,
    props.climaxMs ?? 0,
    effectiveVideoTotalMs.value,
    videoClimaxOffset,
  )
  const snapped = snapBgmStartToBreathDipMs(
    props.energyCurve,
    effectiveBgmDurationMs.value,
    rawTarget,
    maxStartOffsetMs.value,
    5000,
    5000,
  )
  updateOffset(snapped, true)
  showFeedback(`已吸附至高潮前乐句换气低谷 ${formatTimelineMs(snapped)}（自动启用柔和淡入防硬切）`)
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
