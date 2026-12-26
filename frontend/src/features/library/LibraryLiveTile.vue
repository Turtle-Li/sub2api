<template>
  <div
    ref="rootRef"
    class="live-tile"
    :class="{ 'is-playing': videoPlaying, 'is-hovered': hovered }"
    @mouseenter="onMouseEnter"
    @mouseleave="onMouseLeave"
  >
    <!-- Shimmer skeleton until poster resolves -->
    <div v-if="!posterReady && !posterFailed && posterToRender" class="live-tile-skel" aria-hidden="true" />

    <!-- Crisp static poster underneath: always visible immediately & serves as lossless fallback if video fails -->
    <img
      v-if="posterToRender && !posterFailed"
      :key="posterToRender"
      :src="posterToRender"
      :alt="alt"
      :loading="eager ? 'eager' : 'lazy'"
      decoding="async"
      class="live-tile-poster"
      :class="{ 'is-ready': posterReady }"
      :style="mediaStyle"
      @load="posterReady = true"
      @error="posterFailed = true"
    >

    <!-- Live looping MP4 layer (matches upstream clips-gpu smooth fade-in) -->
    <video
      v-if="videoAttached && resolvedVideoSrc && !videoFailed"
      :key="resolvedVideoSrc"
      ref="videoRef"
      class="live-tile-video"
      :class="{ 'is-visible': videoReady }"
      :src="resolvedVideoSrc"
      muted
      loop
      playsinline
      disablepictureinpicture
      disableremoteplayback
      :preload="wantPlay ? 'auto' : 'metadata'"
      :style="mediaStyle"
      aria-hidden="true"
      @loadeddata="onVideoReady"
      @playing="onVideoPlaying"
      @pause="videoPlaying = false"
      @error="onVideoError"
    />

    <!-- Fallback only when both poster AND video are unavailable -->
    <div v-if="(!posterToRender || posterFailed) && (!resolvedVideoSrc || videoFailed)" class="live-tile-fallback" role="img" :aria-label="alt || fallbackLabel">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
        <rect x="3.5" y="4.5" width="17" height="15" rx="2.5" />
        <path d="M3.5 15.5l4.4-4.2a1.2 1.2 0 0 1 1.65 0l3.2 3.1 2.2-2.1a1.2 1.2 0 0 1 1.65 0l3.9 3.7" />
        <circle cx="9" cy="9.2" r="1.4" />
      </svg>
      <span>{{ fallbackLabel }}</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { apiClient } from '@/api/client'

/**
 * Shared lightweight scheduler across all mounted LibraryLiveTile cards
 * (inspired by upstream scroll-instant playback manager):
 * - Keeps active simultaneous playing videos bounded so scrolling stays silky 60fps
 * - Always grants priority to the currently hovered tile
 * - Automatically pauses videos that scroll out of view and releases far-off sources
 */
type TileController = {
  id: number
  isInView: () => boolean
  isHovered: () => boolean
  hasVideo: () => boolean
  applyPlayback: (allowPlay: boolean) => void
}

const controllers = new Map<number, TileController>()
let nextControllerId = 1
let scheduleRaf = 0

function maxConcurrentVideos(): number {
  if (typeof window === 'undefined') return 12
  if (window.innerWidth <= 768) return 4
  if (window.innerWidth >= 1560) return 16
  return 12
}

function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

function flushPlaybackSchedule() {
  scheduleRaf = 0
  if (typeof document !== 'undefined' && document.hidden) {
    controllers.forEach((ctrl) => ctrl.applyPlayback(false))
    return
  }

  const limit = maxConcurrentVideos()
  const hoveredList: TileController[] = []
  const visibleList: TileController[] = []
  const hiddenList: TileController[] = []

  controllers.forEach((ctrl) => {
    if (!ctrl.hasVideo()) {
      ctrl.applyPlayback(false)
      return
    }
    if (ctrl.isHovered()) {
      hoveredList.push(ctrl)
    } else if (ctrl.isInView()) {
      visibleList.push(ctrl)
    } else {
      hiddenList.push(ctrl)
    }
  })

  hiddenList.forEach((ctrl) => ctrl.applyPlayback(false))

  let used = 0
  for (const ctrl of hoveredList) {
    ctrl.applyPlayback(true)
    used += 1
  }
  for (const ctrl of visibleList) {
    if (used < limit) {
      ctrl.applyPlayback(true)
      used += 1
    } else {
      ctrl.applyPlayback(false)
    }
  }
}

function requestSchedule() {
  if (typeof window === 'undefined') return
  if (scheduleRaf) return
  scheduleRaf = window.requestAnimationFrame(flushPlaybackSchedule)
}

if (typeof document !== 'undefined') {
  document.addEventListener('visibilitychange', () => {
    requestSchedule()
  })
}

const props = withDefaults(defineProps<{
  poster?: string
  videoSrc?: string
  alt?: string
  mode?: 'viewport' | 'hover'
  fit?: 'cover' | 'contain'
  position?: string
  eager?: boolean
  fallbackLabel?: string
}>(), {
  poster: '',
  videoSrc: '',
  alt: '',
  mode: 'viewport',
  fit: 'cover',
  position: 'top center',
  eager: false,
  fallbackLabel: '暂无预览图',
})

const rootRef = ref<HTMLElement | null>(null)
const videoRef = ref<HTMLVideoElement | null>(null)

const posterToRender = ref('')
const posterReady = ref(false)
const posterFailed = ref(false)

const resolvedVideoSrc = ref('')
const videoAttached = ref(false)
const videoReady = ref(false)
const videoPlaying = ref(false)
const videoFailed = ref(false)

const inPlayZone = ref(false)
const inRetainZone = ref(false)
const hovered = ref(false)
const wantPlay = ref(false)

let posterBlobUrl: string | null = null
let videoBlobUrl: string | null = null
let posterReqSeq = 0
let videoReqSeq = 0
let playObserver: IntersectionObserver | null = null
let retainObserver: IntersectionObserver | null = null
const controllerId = nextControllerId++

const mediaStyle = computed(() => ({
  objectFit: props.fit,
  objectPosition: props.position,
}))

function isDirectUrl(value: string): boolean {
  return /^(https?:\/\/|data:|blob:)/i.test(value)
}

function revokePosterBlob() {
  if (posterBlobUrl) {
    URL.revokeObjectURL(posterBlobUrl)
    posterBlobUrl = null
  }
}

function revokeVideoBlob() {
  if (videoBlobUrl) {
    URL.revokeObjectURL(videoBlobUrl)
    videoBlobUrl = null
  }
}

async function fetchAuthedBlob(url: string): Promise<string> {
  const response = await apiClient.get<Blob>(url, {
    baseURL: '',
    responseType: 'blob',
    timeout: 30_000,
  })
  return URL.createObjectURL(response.data)
}

async function syncPoster(value: string) {
  const seq = ++posterReqSeq
  revokePosterBlob()
  posterReady.value = false
  posterFailed.value = false
  posterToRender.value = ''

  const normalized = (value || '').trim()
  if (!normalized) return
  if (isDirectUrl(normalized)) {
    posterToRender.value = normalized
    return
  }
  try {
    const blobUrl = await fetchAuthedBlob(normalized)
    if (seq !== posterReqSeq) {
      URL.revokeObjectURL(blobUrl)
      return
    }
    posterBlobUrl = blobUrl
    posterToRender.value = blobUrl
  } catch {
    if (seq === posterReqSeq) posterFailed.value = true
  }
}

async function ensureVideoResolved() {
  const raw = (props.videoSrc || '').trim()
  if (!raw || videoFailed.value) return
  if (resolvedVideoSrc.value) {
    videoAttached.value = true
    return
  }
  const seq = ++videoReqSeq
  if (isDirectUrl(raw)) {
    resolvedVideoSrc.value = raw
    videoAttached.value = true
    return
  }
  try {
    const blobUrl = await fetchAuthedBlob(raw)
    if (seq !== videoReqSeq) {
      URL.revokeObjectURL(blobUrl)
      return
    }
    revokeVideoBlob()
    videoBlobUrl = blobUrl
    resolvedVideoSrc.value = blobUrl
    videoAttached.value = true
  } catch {
    if (seq === videoReqSeq) videoFailed.value = true
  }
}

function detachVideo() {
  videoReqSeq += 1
  if (videoRef.value) {
    try {
      videoRef.value.pause()
    } catch {
      // Ignore pause errors during teardown
    }
  }
  videoPlaying.value = false
  videoReady.value = false
  videoAttached.value = false
  resolvedVideoSrc.value = ''
  revokeVideoBlob()
}

function onVideoReady() {
  videoReady.value = true
  if (wantPlay.value && videoRef.value) {
    const p = videoRef.value.play()
    if (p) p.catch(() => undefined)
  }
}

function onVideoPlaying() {
  videoReady.value = true
  videoPlaying.value = true
}

function onVideoError() {
  videoFailed.value = true
  videoReady.value = false
  videoPlaying.value = false
}

function applyPlayback(allowPlay: boolean) {
  wantPlay.value = allowPlay
  if (!allowPlay) {
    if (videoRef.value && !videoRef.value.paused) {
      try {
        videoRef.value.pause()
      } catch {
        // Ignore
      }
    }
    videoPlaying.value = false
    return
  }

  void ensureVideoResolved().then(() => {
    if (!wantPlay.value) return
    void nextTick(() => {
      if (!wantPlay.value || !videoRef.value) return
      const p = videoRef.value.play()
      if (p) p.catch(() => undefined)
    })
  })
}

function onMouseEnter() {
  hovered.value = true
  requestSchedule()
}

function onMouseLeave() {
  hovered.value = false
  if (props.mode === 'hover' && videoRef.value) {
    try {
      videoRef.value.pause()
      videoRef.value.currentTime = 0
    } catch {
      // Ignore
    }
    videoReady.value = false
    videoPlaying.value = false
  }
  requestSchedule()
}

const shouldAutoPlayInView = computed(() => {
  if (!props.videoSrc || videoFailed.value) return false
  if (props.mode === 'hover') return false
  if (prefersReducedMotion()) return false
  return inPlayZone.value
})

watch(() => props.poster, (val) => {
  void syncPoster(val)
}, { immediate: true })

watch(() => props.videoSrc, () => {
  videoFailed.value = false
  detachVideo()
  if (hovered.value || shouldAutoPlayInView.value) {
    requestSchedule()
  }
})

onMounted(() => {
  controllers.set(controllerId, {
    id: controllerId,
    isInView: () => shouldAutoPlayInView.value,
    isHovered: () => hovered.value && Boolean(props.videoSrc) && !videoFailed.value,
    hasVideo: () => Boolean(props.videoSrc) && !videoFailed.value,
    applyPlayback,
  })

  if (typeof IntersectionObserver !== 'undefined' && rootRef.value) {
    playObserver = new IntersectionObserver(
      (entries) => {
        const entry = entries[0]
        if (!entry) return
        inPlayZone.value = entry.isIntersecting && entry.intersectionRatio >= 0.08
        requestSchedule()
      },
      { rootMargin: '260px 0px 260px 0px', threshold: [0, 0.08] }
    )
    playObserver.observe(rootRef.value)

    retainObserver = new IntersectionObserver(
      (entries) => {
        const entry = entries[0]
        if (!entry) return
        inRetainZone.value = entry.isIntersecting
        if (!entry.isIntersecting && !hovered.value) {
          detachVideo()
        }
      },
      { rootMargin: '1600px 0px 1600px 0px', threshold: 0 }
    )
    retainObserver.observe(rootRef.value)
  } else if (props.mode === 'viewport' && props.eager) {
    inPlayZone.value = true
    requestSchedule()
  }
})

onBeforeUnmount(() => {
  controllers.delete(controllerId)
  playObserver?.disconnect()
  retainObserver?.disconnect()
  playObserver = null
  retainObserver = null
  posterReqSeq += 1
  detachVideo()
  revokePosterBlob()
  requestSchedule()
})
</script>

<style scoped>
.live-tile {
  position: relative;
  width: 100%;
  height: 100%;
  overflow: hidden;
  background: var(--lib-stage, #17171c);
}

.live-tile-skel {
  position: absolute;
  inset: 0;
  background: var(--lib-skel, linear-gradient(100deg, rgba(255, 255, 255, 0.04) 30%, rgba(255, 255, 255, 0.1) 50%, rgba(255, 255, 255, 0.04) 70%));
  background-size: 200% 100%;
  animation: live-tile-shimmer 1.5s linear infinite;
}

.live-tile-poster,
.live-tile-video {
  position: absolute;
  inset: 0;
  display: block;
  width: 100%;
  height: 100%;
  max-width: none;
}

.live-tile-poster {
  opacity: 0;
  transition: opacity 0.28s ease;
}

.live-tile-poster.is-ready {
  opacity: 1;
}

.live-tile-video {
  opacity: 0;
  pointer-events: none;
  transition: opacity 0.3s ease;
}

.live-tile-video.is-visible {
  opacity: 1;
}

.live-tile-fallback {
  position: absolute;
  inset: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 16px;
  color: var(--lib-ink3, #7b8094);
  font-size: 12px;
  text-align: center;
  background: var(--lib-stage, #17171c);
}

.live-tile-fallback svg {
  width: 22px;
  height: 22px;
  opacity: 0.45;
}

@keyframes live-tile-shimmer {
  to {
    background-position: -200% 0;
  }
}
</style>
