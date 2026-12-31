<template>
  <div
    ref="tileRoot"
    class="tt-media-tile"
    :class="{
      'is-armed': hoverArmed && !previewPlaying,
      'is-previewing': previewPlaying,
    }"
    @mouseenter="onPointerEnter"
    @mouseleave="onPointerLeave"
  >
    <!-- Per-card Shimmer Skeleton until poster image resolves -->
    <div
      v-if="!posterLoaded && !posterFailed"
      class="tt-media-tile-skel"
      aria-hidden="true"
    />

    <!-- Crisp Poster Image (Progressive per-card reveal, instant if cached) -->
    <img
      v-if="effectivePosterSrc && !posterFailed"
      ref="posterImgRef"
      :src="effectivePosterSrc"
      :alt="alt"
      :loading="eager ? 'eager' : 'lazy'"
      :fetchpriority="resolvedFetchPriority"
      decoding="async"
      class="tt-media-tile-poster"
      :class="{
        'is-loaded': posterLoaded,
        'is-instant': posterInstant,
      }"
      @load="onPosterLoad"
      @error="onPosterError"
    />

    <!-- On-Demand Hover Preview Video (Mounted strictly after hover dwell delay, max 1 active globally) -->
    <video
      v-if="previewMounted && videoSrc && !previewFailed"
      ref="videoRef"
      data-test="gallery-hover-preview-video"
      :src="videoSrc"
      muted
      loop
      playsinline
      autoplay
      preload="auto"
      disablepictureinpicture
      disableremoteplayback
      aria-hidden="true"
      class="tt-media-tile-video"
      :class="{ 'is-visible': previewPlaying }"
      @loadeddata="onVideoReady"
      @canplay="onVideoReady"
      @playing="onVideoPlaying"
      @error="onVideoError"
    />

    <!-- Subtle Dwell-Arming Micro Progress Bar (Visual hint during 1.2s hover dwell) -->
    <span
      v-if="hoverArmed && !previewPlaying && canHoverPreview"
      class="tt-media-tile-dwell-bar"
      :style="{ animationDuration: `${hoverDelayMs}ms` }"
      aria-hidden="true"
    />

    <!-- Subtle Preview-Active Indicator (Muted live dot) -->
    <span
      v-if="previewPlaying"
      data-test="gallery-hover-preview-badge"
      class="tt-media-tile-live-pill"
      aria-hidden="true"
    >
      <span class="tt-media-tile-live-dot" />
      <span>{{ previewLabel }}</span>
    </span>
  </div>
</template>

<script lang="ts">
/**
 * Global single-concurrency preview lock across ALL GalleryMediaTile instances
 * (both Homepage featured showcase and standalone /gallery page).
 * Guarantees at most ONE hover preview <video> stream is ever mounted or downloading at a time.
 */
type PreviewStopHandle = {
  id: number
  videoSrc: string
  getCurrentTime: () => number
  stop: () => void
}

let nextTileId = 1
let activePreviewHandle: PreviewStopHandle | null = null
let visibilityBound = false

function bindVisibilityStop() {
  if (visibilityBound || typeof document === 'undefined') return
  visibilityBound = true
  document.addEventListener('visibilitychange', () => {
    if (document.hidden && activePreviewHandle) {
      activePreviewHandle.stop()
      activePreviewHandle = null
    }
  })
}

export function captureGalleryHoverPreviewTime(videoSrc?: string): number {
  if (!videoSrc || !activePreviewHandle || activePreviewHandle.videoSrc !== videoSrc) {
    return 0
  }
  const t = activePreviewHandle.getCurrentTime()
  return Number.isFinite(t) && t > 0.25 ? t : 0
}

export function stopAllGalleryHoverPreviews(): void {
  if (activePreviewHandle) {
    const current = activePreviewHandle
    activePreviewHandle = null
    current.stop()
  }
}

function claimGlobalPreviewSlot(handle: PreviewStopHandle): void {
  if (activePreviewHandle && activePreviewHandle.id !== handle.id) {
    const prev = activePreviewHandle
    activePreviewHandle = null
    prev.stop()
  }
  activePreviewHandle = handle
}

function releaseGlobalPreviewSlot(id: number): void {
  if (activePreviewHandle?.id === id) {
    activePreviewHandle = null
  }
}
</script>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'

const props = withDefaults(defineProps<{
  posterSrc: string
  videoSrc?: string
  alt: string
  eager?: boolean
  priority?: 'high' | 'auto'
  hovered?: boolean | null
  enableHoverPreview?: boolean
  hoverDelayMs?: number
  disabled?: boolean
  previewLabel?: string
}>(), {
  videoSrc: '',
  eager: false,
  priority: undefined,
  hovered: null,
  enableHoverPreview: true,
  hoverDelayMs: 1200,
  disabled: false,
  previewLabel: '预览中',
})

const emit = defineEmits<{
  previewState: [playing: boolean]
}>()

const tileId = nextTileId++
const tileRoot = ref<HTMLElement | null>(null)
const posterImgRef = ref<HTMLImageElement | null>(null)
const videoRef = ref<HTMLVideoElement | null>(null)

const posterLoaded = ref(false)
const posterInstant = ref(false)
const posterFailed = ref(false)
const posterRetryCount = ref(0)

const hoverArmed = ref(false)
const previewMounted = ref(false)
const previewPlaying = ref(false)
const previewFailed = ref(false)

let dwellTimer: ReturnType<typeof setTimeout> | undefined
let posterRetryTimer: ReturnType<typeof setTimeout> | undefined
let viewportObserver: IntersectionObserver | null = null

const resolvedFetchPriority = computed<'high' | 'auto'>(() => {
  if (props.priority) return props.priority
  return props.eager ? 'high' : 'auto'
})

const effectivePosterSrc = computed(() => {
  const base = (props.posterSrc || '').trim()
  if (!base) return ''
  if (posterRetryCount.value <= 0) return base
  const sep = base.includes('?') ? '&' : '?'
  return `${base}${sep}_r=${posterRetryCount.value}`
})

function supportsHoverPreviewEnvironment(): boolean {
  if (typeof window === 'undefined') return false
  if (typeof window.matchMedia === 'function') {
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      return false
    }
    // Disable hover video preloading on touch-only devices; allow environments where matchMedia returns false only when explicitly coarse
    const coarseOnly =
      window.matchMedia('(hover: none)').matches && window.matchMedia('(pointer: coarse)').matches
    if (coarseOnly) {
      return false
    }
  }
  if (typeof navigator !== 'undefined') {
    const conn = (navigator as Navigator & { connection?: { saveData?: boolean; effectiveType?: string } }).connection
    if (conn?.saveData || /^(slow-)?2g$/i.test(conn?.effectiveType || '')) {
      return false
    }
  }
  return true
}

const canHoverPreview = computed(
  () =>
    props.enableHoverPreview &&
    !props.disabled &&
    Boolean(props.videoSrc) &&
    !previewFailed.value &&
    supportsHoverPreviewEnvironment(),
)

function clearDwellTimer() {
  if (dwellTimer !== undefined) {
    clearTimeout(dwellTimer)
    dwellTimer = undefined
  }
}

function teardownVideoElement() {
  const el = videoRef.value
  if (el) {
    try {
      el.pause()
      el.removeAttribute('src')
      el.load()
    } catch {
      // Ignore media teardown errors in headless/jsdom environments
    }
  }
}

function stopPreview() {
  clearDwellTimer()
  hoverArmed.value = false
  if (previewMounted.value || previewPlaying.value) {
    teardownVideoElement()
    previewMounted.value = false
    if (previewPlaying.value) {
      previewPlaying.value = false
      emit('previewState', false)
    }
  }
  releaseGlobalPreviewSlot(tileId)
}

function startHoverArming() {
  if (!canHoverPreview.value) return
  if (previewMounted.value || hoverArmed.value) return
  clearDwellTimer()
  hoverArmed.value = true
  dwellTimer = setTimeout(() => {
    dwellTimer = undefined
    if (!hoverArmed.value || !canHoverPreview.value) return
    claimGlobalPreviewSlot({
      id: tileId,
      videoSrc: props.videoSrc,
      getCurrentTime: () => {
        if (!previewPlaying.value || !videoRef.value) return 0
        const current = videoRef.value.currentTime
        const duration = videoRef.value.duration
        if (!Number.isFinite(current) || current <= 0.25) return 0
        if (Number.isFinite(duration) && duration > 0 && current >= duration - 0.5) return 0
        return current
      },
      stop: stopPreview,
    })
    previewMounted.value = true
  }, Math.max(0, props.hoverDelayMs))
}

function onPointerEnter() {
  if (props.hovered !== null) return
  startHoverArming()
}

function onPointerLeave() {
  if (props.hovered !== null) return
  stopPreview()
}

watch(
  () => props.hovered,
  (isHovered) => {
    if (isHovered === null) return
    if (isHovered) {
      startHoverArming()
    } else {
      stopPreview()
    }
  },
)

function onVideoReady() {
  const el = videoRef.value
  if (!el || !previewMounted.value) return
  const playPromise = el.play?.()
  if (playPromise && typeof playPromise.catch === 'function') {
    playPromise.catch(() => {
      // Autoplay blocked or aborted; stay gracefully on crisp poster
    })
  }
}

function onVideoPlaying() {
  if (!previewMounted.value) return
  if (!previewPlaying.value) {
    previewPlaying.value = true
    emit('previewState', true)
  }
}

function onVideoError() {
  previewFailed.value = true
  stopPreview()
}

function syncCachedPoster() {
  const img = posterImgRef.value
  if (img && img.complete && img.naturalWidth > 0) {
    posterInstant.value = true
    posterLoaded.value = true
    posterFailed.value = false
  }
}

function clearPosterRetryTimer() {
  if (posterRetryTimer !== undefined) {
    clearTimeout(posterRetryTimer)
    posterRetryTimer = undefined
  }
}

function onPosterLoad() {
  clearPosterRetryTimer()
  posterLoaded.value = true
  posterFailed.value = false
}

function onPosterError() {
  clearPosterRetryTimer()
  if (posterRetryCount.value < 1 && props.posterSrc) {
    posterRetryTimer = setTimeout(() => {
      posterRetryTimer = undefined
      posterRetryCount.value += 1
    }, 1200)
    return
  }
  posterFailed.value = true
  posterLoaded.value = false
}

watch(
  () => props.posterSrc,
  () => {
    clearPosterRetryTimer()
    posterLoaded.value = false
    posterInstant.value = false
    posterFailed.value = false
    posterRetryCount.value = 0
    void nextTick(() => syncCachedPoster())
  },
)

watch(
  () => props.videoSrc,
  () => {
    previewFailed.value = false
    stopPreview()
  },
)

watch(
  () => props.disabled,
  (isDisabled) => {
    if (isDisabled) stopPreview()
  },
)

onMounted(() => {
  bindVisibilityStop()
  syncCachedPoster()
  if (typeof IntersectionObserver !== 'undefined' && tileRoot.value) {
    viewportObserver = new IntersectionObserver(
      (entries) => {
        const entry = entries[0]
        if (entry && !entry.isIntersecting && (previewMounted.value || hoverArmed.value)) {
          stopPreview()
        }
      },
      { threshold: 0 },
    )
    viewportObserver.observe(tileRoot.value)
  }
})

onBeforeUnmount(() => {
  clearPosterRetryTimer()
  viewportObserver?.disconnect()
  viewportObserver = null
  stopPreview()
})

defineExpose({
  stopPreview,
})
</script>

<style scoped>
.tt-media-tile {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  overflow: hidden;
  background: var(--gal-card-bg, #0c0f16);
}

.tt-media-tile-skel {
  position: absolute;
  inset: 0;
  z-index: 0;
  background: linear-gradient(
    105deg,
    rgba(255, 255, 255, 0.03) 25%,
    rgba(255, 255, 255, 0.09) 48%,
    rgba(255, 255, 255, 0.03) 72%
  );
  background-size: 220% 100%;
  animation: tt-media-shimmer 1.45s linear infinite;
}

.tt-media-tile-poster,
.tt-media-tile-video {
  position: absolute;
  inset: 0;
  display: block;
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center;
}

.tt-media-tile-poster {
  z-index: 1;
  opacity: 0;
  transform: scale(1.015);
  transition: opacity 280ms cubic-bezier(0.22, 1, 0.36, 1),
    transform 450ms cubic-bezier(0.22, 1, 0.36, 1);
}

.tt-media-tile-poster.is-loaded {
  opacity: 1;
  transform: scale(1);
}

.tt-media-tile-poster.is-instant {
  opacity: 1;
  transform: scale(1);
  transition: transform 450ms cubic-bezier(0.22, 1, 0.36, 1);
}

.tt-media-tile-video {
  z-index: 2;
  opacity: 0;
  pointer-events: none;
  transition: opacity 260ms ease;
}

.tt-media-tile-video.is-visible {
  opacity: 1;
}

/* Subtle 2px dwell progress bar along the bottom edge during the 1.2s hover dwell */
.tt-media-tile-dwell-bar {
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0;
  z-index: 6;
  height: 2px;
  transform-origin: left center;
  background: linear-gradient(90deg, rgba(45, 212, 191, 0.45), rgba(45, 212, 191, 0.95));
  pointer-events: none;
  animation-name: tt-media-dwell-fill;
  animation-timing-function: linear;
  animation-fill-mode: forwards;
}

/* Discrete live preview indicator (Positioned cleanly below top-right badge, zero overlap with long model names) */
.tt-media-tile-live-pill {
  position: absolute;
  right: 10px;
  top: 38px;
  z-index: 5;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: 999px;
  border: 1px solid rgba(45, 212, 191, 0.38);
  background: rgba(6, 12, 20, 0.72);
  backdrop-filter: blur(8px);
  color: rgba(240, 253, 250, 0.96);
  font-size: 10.5px;
  font-weight: 500;
  letter-spacing: 0.02em;
  pointer-events: none;
}

.tt-media-tile-live-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #2dd4bf;
  animation: tt-media-live-pulse 1.4s ease-in-out infinite;
}

@keyframes tt-media-shimmer {
  0% {
    background-position: 120% 0;
  }
  100% {
    background-position: -120% 0;
  }
}

@keyframes tt-media-dwell-fill {
  from {
    transform: scaleX(0);
    opacity: 0.6;
  }
  to {
    transform: scaleX(1);
    opacity: 1;
  }
}

@keyframes tt-media-live-pulse {
  0%,
  100% {
    opacity: 1;
    transform: scale(1);
  }
  50% {
    opacity: 0.45;
    transform: scale(0.8);
  }
}

@media (prefers-reduced-motion: reduce) {
  .tt-media-tile-skel,
  .tt-media-tile-dwell-bar,
  .tt-media-tile-live-dot {
    animation: none;
  }
  .tt-media-tile-poster,
  .tt-media-tile-video {
    transition: none;
  }
}
</style>
