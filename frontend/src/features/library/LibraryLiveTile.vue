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
      ref="posterImgRef"
      :src="posterToRender"
      :alt="alt"
      :loading="effectivePosterEager ? 'eager' : 'lazy'"
      :fetchpriority="effectivePosterEager ? 'high' : 'auto'"
      decoding="async"
      class="live-tile-poster"
      :class="{ 'is-ready': posterReady }"
      :style="mediaStyle"
      @load="posterReady = true"
      @error="onPosterError"
    >

    <!-- Live looping MP4 layer (progressive scroll-instant playback with smooth crossfade) -->
    <video
      v-if="videoAttached && resolvedVideoSrc && !videoFailed"
      :key="resolvedVideoSrc"
      ref="videoRef"
      class="live-tile-video"
      :class="{ 'is-visible': videoVisible }"
      :src="resolvedVideoSrc"
      muted
      loop
      playsinline
      disablepictureinpicture
      disableremoteplayback
      :preload="videoPreload"
      :style="mediaStyle"
      aria-hidden="true"
      @loadeddata="onVideoLoadedData"
      @canplay="onVideoCanPlay"
      @playing="onVideoPlaying"
      @waiting="onVideoWaiting"
      @pause="onVideoPause"
      @error="onVideoError"
    />

    <!-- Fallback only when both poster AND video are unavailable -->
    <div
      v-if="(!posterToRender || posterFailed) && (!resolvedVideoSrc || videoFailed)"
      class="live-tile-fallback"
      role="img"
      :aria-label="alt || fallbackLabel"
    >
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
        <rect x="3.5" y="4.5" width="17" height="15" rx="2.5" />
        <path d="M3.5 15.5l4.4-4.2a1.2 1.2 0 0 1 1.65 0l3.2 3.1 2.2-2.1a1.2 1.2 0 0 1 1.65 0l3.9 3.7" />
        <circle cx="9" cy="9.2" r="1.4" />
      </svg>
      <span>{{ fallbackLabel }}</span>
    </div>
  </div>
</template>

<script lang="ts">
/**
 * Module-level Scroll-Instant Live Video Scheduler v2 (shared singleton across ALL LibraryLiveTile instances).
 *
 * CRITICAL: Lives in a normal <script> block (NOT <script setup>) so `controllers` and concurrency
 * budgets are truly shared across every mounted card on the page rather than duplicated per instance.
 *
 * Strategy:
 *   1. Visual-order priority: hovered > on-screen top-to-bottom/left-to-right > near-edge > lookahead.
 *   2. Cold-start download concurrency budget (4 desktop / 2 mobile or slow net):
 *      Row 1 gets full bandwidth and starts moving in ~0.3–0.8s; as soon as any tile hits `canplay`,
 *      its cold-start download slot immediately hands off to the next queued tile.
 *   3. Lookahead pre-warming ring (+1350px below fold): once on-screen cards are ready,
 *      up to 3 upcoming cards pre-buffer their opening frames, then drop back to `preload="metadata"`
 *      so scrolling down reveals already-warmed motion with near-zero delay.
 *   4. Scroll-away bandwidth protection & brisk-scroll throttle: scrolled-past videos that are still
 *      pulling whole files (`preload="auto"` & incomplete) abort immediately when on-screen tiles
 *      need bandwidth; rapid flick-scrolling defers new off-screen cold starts until scroll settles.
 */
type TileMetrics = {
  inViewport: boolean
  gap: number
  orderKey: number
  aheadInScrollDir: boolean
}

type TileController = {
  id: number
  isHovered: () => boolean
  isInPlayZone: () => boolean
  isInWarmZone: () => boolean
  isInRetainZone: () => boolean
  isViewportAuto: () => boolean
  hasVideo: () => boolean
  isAttached: () => boolean
  isReadyToPlay: () => boolean
  isColdStarting: () => boolean
  isWarming: () => boolean
  isFullyBuffered: () => boolean
  measure: () => TileMetrics
  play: () => void
  warm: () => void
  pause: (abortIncomplete: boolean) => void
  detach: () => void
}

const controllers = new Map<number, TileController>()
let nextControllerId = 1
let scheduleRaf = 0
let listenersBound = false

let lastScrollY = 0
let lastScrollTime = 0
let scrollDir = 1
let briskUntil = 0
let tightUntil = 0
let settleTimer: ReturnType<typeof setTimeout> | null = null
let detectedSlowNet = false

function nowMs(): number {
  return typeof performance !== 'undefined' ? performance.now() : Date.now()
}

function isMobileViewport(): boolean {
  return typeof window !== 'undefined' && window.innerWidth <= 768
}

function isEffectiveSlowConnection(): boolean {
  if (detectedSlowNet) return true
  if (typeof navigator === 'undefined') return false
  const conn = (navigator as Navigator & { connection?: { effectiveType?: string; saveData?: boolean } }).connection
  if (!conn) return false
  if (conn.saveData) return true
  return /2g|3g/i.test(conn.effectiveType || '')
}

function maxConcurrentPlaying(): number {
  if (typeof window === 'undefined') return 12
  if (window.innerWidth <= 768) return 5
  if (window.innerWidth >= 1560) return 16
  return 12
}

function maxColdStarts(): number {
  if (isMobileViewport() || isEffectiveSlowConnection()) return 2
  return 4
}

function maxWarmSlots(): number {
  if (isMobileViewport() || isEffectiveSlowConnection()) return 2
  if (nowMs() < tightUntil) return 1
  return 3
}

function maxAttachedSources(): number {
  if (typeof window === 'undefined') return 24
  if (window.innerWidth <= 768) return 10
  if (window.innerWidth >= 1560) return 30
  return 24
}

function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

function bindGlobalListeners() {
  if (listenersBound || typeof window === 'undefined') return
  listenersBound = true
  lastScrollY = window.scrollY || 0
  lastScrollTime = nowMs()

  if (typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', () => {
      requestSchedule()
    })
  }

  window.addEventListener(
    'scroll',
    () => {
      const y = window.scrollY || 0
      const t = nowMs()
      const dy = y - lastScrollY
      const dt = Math.max(1, t - lastScrollTime)
      if (dy !== 0) {
        scrollDir = dy > 0 ? 1 : -1
      }
      const speed = Math.abs(dy) / dt
      lastScrollY = y
      lastScrollTime = t

      if (speed > 2.4) {
        briskUntil = t + 140
      }

      if (settleTimer) clearTimeout(settleTimer)
      settleTimer = setTimeout(() => {
        settleTimer = null
        requestSchedule()
      }, 110)

      requestSchedule()
    },
    { passive: true }
  )
}

function flushPlaybackSchedule() {
  scheduleRaf = 0
  if (typeof document !== 'undefined' && document.hidden) {
    controllers.forEach((ctrl) => ctrl.pause(false))
    return
  }

  const now = nowMs()
  const brisk = now < briskUntil
  const tight = now < tightUntil
  const playLimit = maxConcurrentPlaying()
  const coldLimit = maxColdStarts()
  const warmLimit = maxWarmSlots()
  const sourceLimit = maxAttachedSources()

  const metricsMap = new Map<number, TileMetrics>()
  const hoveredList: TileController[] = []
  const onScreenAuto: TileController[] = []
  const nearPlayAuto: TileController[] = []
  const warmCandidates: TileController[] = []
  const outOfPlay: TileController[] = []

  controllers.forEach((ctrl) => {
    if (!ctrl.hasVideo()) {
      ctrl.pause(false)
      return
    }
    const m = ctrl.measure()
    metricsMap.set(ctrl.id, m)

    if (ctrl.isHovered()) {
      hoveredList.push(ctrl)
      return
    }

    if (ctrl.isViewportAuto()) {
      if (m.inViewport) {
        onScreenAuto.push(ctrl)
      } else if (ctrl.isInPlayZone()) {
        nearPlayAuto.push(ctrl)
      } else {
        outOfPlay.push(ctrl)
        if (ctrl.isInWarmZone() && !ctrl.isReadyToPlay()) {
          warmCandidates.push(ctrl)
        }
      }
    } else {
      outOfPlay.push(ctrl)
    }
  })

  // Sort on-screen cards strictly top-to-bottom, left-to-right so Row 1 comes alive first.
  onScreenAuto.sort((a, b) => (metricsMap.get(a.id)?.orderKey ?? 0) - (metricsMap.get(b.id)?.orderKey ?? 0))

  // Sort off-screen edge & lookahead cards prioritizing scroll direction and proximity to viewport.
  const sortByScrollProximity = (a: TileController, b: TileController) => {
    const ma = metricsMap.get(a.id)
    const mb = metricsMap.get(b.id)
    const dirA = ma?.aheadInScrollDir ? 0 : 1
    const dirB = mb?.aheadInScrollDir ? 0 : 1
    if (dirA !== dirB) return dirA - dirB
    return (ma?.gap ?? 0) - (mb?.gap ?? 0)
  }
  nearPlayAuto.sort(sortByScrollProximity)
  warmCandidates.sort(sortByScrollProximity)

  // Check whether any on-screen or hovered tile still needs initial buffering.
  const onScreenNeedDownload =
    hoveredList.some((c) => !c.isReadyToPlay()) ||
    onScreenAuto.some((c) => !c.isReadyToPlay())

  // 1. Pause out-of-play tiles; if on-screen tiles still need bandwidth, abort incomplete off-screen downloads.
  for (const ctrl of outOfPlay) {
    if (!ctrl.isInRetainZone()) {
      ctrl.detach()
    } else {
      const shouldAbort = (onScreenNeedDownload || tight) && !ctrl.isFullyBuffered() && !ctrl.isWarming()
      ctrl.pause(shouldAbort)
    }
  }

  let playingCount = 0
  let coldStartingCount = 0
  const activePlaySet = new Set<number>()

  // 2. P0: Hovered tiles always get immediate priority.
  for (const ctrl of hoveredList) {
    activePlaySet.add(ctrl.id)
    if (!ctrl.isReadyToPlay()) coldStartingCount += 1
    ctrl.play()
    playingCount += 1
  }

  // 3. P1 (On-screen) then P2 (Near edge):
  // Ready tiles resume immediately without consuming cold-start slots; unready tiles
  // share a bounded cold-start download budget so Row 1 starts moving in <1s.
  const orderedPlayList: Array<{ ctrl: TileController; isOnScreen: boolean }> = [
    ...onScreenAuto.map((ctrl) => ({ ctrl, isOnScreen: true })),
    ...nearPlayAuto.map((ctrl) => ({ ctrl, isOnScreen: false })),
  ]

  const deferredCold: Array<{ ctrl: TileController; isOnScreen: boolean }> = []
  for (const entry of orderedPlayList) {
    const { ctrl, isOnScreen } = entry
    if (playingCount >= playLimit) {
      ctrl.pause(false)
      continue
    }
    if (ctrl.isReadyToPlay()) {
      activePlaySet.add(ctrl.id)
      ctrl.play()
      playingCount += 1
    } else if (ctrl.isColdStarting() && isOnScreen) {
      activePlaySet.add(ctrl.id)
      ctrl.play()
      playingCount += 1
      coldStartingCount += 1
    } else {
      deferredCold.push(entry)
    }
  }

  for (const { ctrl, isOnScreen } of deferredCold) {
    if (playingCount >= playLimit) {
      ctrl.pause(false)
      continue
    }
    if (brisk && !isOnScreen) {
      ctrl.pause(false)
      continue
    }
    if (!isOnScreen && (onScreenNeedDownload || tight)) {
      ctrl.pause(false)
      continue
    }
    if (coldStartingCount < coldLimit) {
      activePlaySet.add(ctrl.id)
      ctrl.play()
      playingCount += 1
      coldStartingCount += 1
    } else {
      ctrl.pause(false)
    }
  }

  // 4. P3: Lookahead pre-warming ring — ONLY when every on-screen card is already ready.
  const anyOnScreenPending = onScreenAuto.some((c) => !c.isReadyToPlay()) || hoveredList.some((c) => !c.isReadyToPlay())
  if (!anyOnScreenPending && !brisk) {
    let activeWarm = 0
    controllers.forEach((ctrl) => {
      if (ctrl.isWarming()) activeWarm += 1
    })

    for (const ctrl of warmCandidates) {
      if (activeWarm >= warmLimit) break
      if (activePlaySet.has(ctrl.id) || ctrl.isReadyToPlay() || ctrl.isWarming()) continue
      ctrl.warm()
      activeWarm += 1
    }
  }

  // 5. Evict farthest inactive attached sources if total mounted <video> exceeds hardware decoder cap.
  const attached: TileController[] = []
  controllers.forEach((ctrl) => {
    if (ctrl.isAttached()) attached.push(ctrl)
  })
  if (attached.length > sourceLimit) {
    const evictable = attached
      .filter((ctrl) => !activePlaySet.has(ctrl.id) && !ctrl.isHovered() && !metricsMap.get(ctrl.id)?.inViewport)
      .sort((a, b) => (metricsMap.get(b.id)?.gap ?? 0) - (metricsMap.get(a.id)?.gap ?? 0))
    let excess = attached.length - sourceLimit
    for (const victim of evictable) {
      if (excess <= 0) break
      victim.detach()
      excess -= 1
    }
  }
}

function requestSchedule() {
  if (typeof window === 'undefined') return
  if (scheduleRaf) return
  scheduleRaf = window.requestAnimationFrame(flushPlaybackSchedule)
}

export function __resetLiveTileSchedulerForTest() {
  controllers.clear()
  scheduleRaf = 0
  scrollDir = 1
  briskUntil = 0
  tightUntil = 0
  detectedSlowNet = false
  if (settleTimer) {
    clearTimeout(settleTimer)
    settleTimer = null
  }
}
</script>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { apiClient } from '@/api/client'

const props = withDefaults(defineProps<{
  poster?: string
  fallbackPoster?: string
  videoSrc?: string
  alt?: string
  mode?: 'viewport' | 'hover'
  fit?: 'cover' | 'contain'
  position?: string
  eager?: boolean
  posterEager?: boolean
  fallbackLabel?: string
}>(), {
  poster: '',
  fallbackPoster: '',
  videoSrc: '',
  alt: '',
  mode: 'viewport',
  fit: 'cover',
  position: 'top center',
  eager: false,
  posterEager: undefined,
  fallbackLabel: '暂无预览图',
})

const rootRef = ref<HTMLElement | null>(null)
const posterImgRef = ref<HTMLImageElement | null>(null)
const videoRef = ref<HTMLVideoElement | null>(null)

const posterToRender = ref('')
const posterReady = ref(false)
const posterFailed = ref(false)
const usedPosterFallback = ref(false)

const effectivePosterEager = computed(() => (props.posterEager !== undefined ? props.posterEager : props.eager))

const resolvedVideoSrc = ref('')
const videoAttached = ref(false)
const hasFirstFrame = ref(false)
const hasCanPlay = ref(false)
const videoPlaying = ref(false)
const videoFailed = ref(false)
const videoPreload = ref<'none' | 'metadata' | 'auto'>('auto')

const inPlayZone = ref(false)
const inWarmZone = ref(false)
const inRetainZone = ref(true)
const hovered = ref(false)
const wantPlay = ref(false)
const warming = ref(false)

let posterBlobUrl: string | null = null
let videoBlobUrl: string | null = null
let posterReqSeq = 0
let videoReqSeq = 0
let attachStartedAt = 0
let coldStartTimer: ReturnType<typeof setTimeout> | null = null
let warmTimer: ReturnType<typeof setTimeout> | null = null
let playObserver: IntersectionObserver | null = null
let warmObserver: IntersectionObserver | null = null
let retainObserver: IntersectionObserver | null = null
const controllerId = nextControllerId++

const mediaStyle = computed(() => ({
  objectFit: props.fit,
  objectPosition: props.position,
}))

// Show video layer as soon as first decoded frame is ready while actively playing (or if no poster exists)
const videoVisible = computed(() => {
  if (!hasFirstFrame.value) return false
  if (props.mode === 'hover' && !hovered.value) return false
  return videoPlaying.value || wantPlay.value || !posterToRender.value || posterFailed.value
})

function isDirectUrl(value: string): boolean {
  return /^(https?:\/\/|data:|blob:|\/api\/v1\/library\/showcase-thumb\/)/i.test(value)
}

function syncLoadedPosterState() {
  const img = posterImgRef.value
  if (img && img.complete && img.naturalWidth > 0) {
    posterReady.value = true
  }
}

function clearTimers() {
  if (coldStartTimer) {
    clearTimeout(coldStartTimer)
    coldStartTimer = null
  }
  if (warmTimer) {
    clearTimeout(warmTimer)
    warmTimer = null
  }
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

async function syncPoster(value: string, isFallback = false) {
  const seq = ++posterReqSeq
  revokePosterBlob()
  posterReady.value = false
  posterFailed.value = false
  posterToRender.value = ''
  if (!isFallback) {
    usedPosterFallback.value = false
  }

  const normalized = (value || '').trim()
  if (!normalized) return
  if (isDirectUrl(normalized)) {
    posterToRender.value = normalized
    void nextTick(syncLoadedPosterState)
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
    void nextTick(syncLoadedPosterState)
  } catch {
    if (seq === posterReqSeq) {
      onPosterError()
    }
  }
}

function onPosterError() {
  const fallback = (props.fallbackPoster || '').trim()
  if (!usedPosterFallback.value && fallback && fallback !== (props.poster || '').trim()) {
    usedPosterFallback.value = true
    void syncPoster(fallback, true)
    return
  }
  posterFailed.value = true
}

function resolveVideoSourceSyncOrAsync(): Promise<boolean> {
  const raw = (props.videoSrc || '').trim()
  if (!raw || videoFailed.value) return Promise.resolve(false)

  if (resolvedVideoSrc.value && videoAttached.value) {
    return Promise.resolve(true)
  }

  if (isDirectUrl(raw)) {
    attachStartedAt = nowMs()
    resolvedVideoSrc.value = raw
    videoAttached.value = true
    return Promise.resolve(true)
  }

  const seq = ++videoReqSeq
  attachStartedAt = nowMs()
  return fetchAuthedBlob(raw)
    .then((blobUrl) => {
      if (seq !== videoReqSeq) {
        URL.revokeObjectURL(blobUrl)
        return false
      }
      revokeVideoBlob()
      videoBlobUrl = blobUrl
      resolvedVideoSrc.value = blobUrl
      videoAttached.value = true
      return true
    })
    .catch(() => {
      if (seq === videoReqSeq) {
        videoFailed.value = true
        requestSchedule()
      }
      return false
    })
}

function isFullyBuffered(): boolean {
  const v = videoRef.value
  if (!v) return false
  const dur = v.duration
  if (!dur || !Number.isFinite(dur) || v.buffered.length === 0) return false
  try {
    return v.buffered.end(v.buffered.length - 1) >= dur - 0.35
  } catch {
    return false
  }
}

function isReadyToPlay(): boolean {
  if (!videoAttached.value || !resolvedVideoSrc.value || videoFailed.value) return false
  if (hasCanPlay.value || videoPlaying.value) return true
  const v = videoRef.value
  return Boolean(v && v.readyState >= 3)
}

function isColdStarting(): boolean {
  if (!videoAttached.value || videoFailed.value || warming.value) return false
  return !isReadyToPlay() && wantPlay.value
}

function detachVideo() {
  videoReqSeq += 1
  clearTimers()
  warming.value = false
  wantPlay.value = false
  if (videoRef.value) {
    try {
      videoRef.value.pause()
      videoRef.value.removeAttribute('src')
      videoRef.value.load()
    } catch {
      // Ignore teardown errors on unmounted media elements
    }
  }
  videoPlaying.value = false
  hasFirstFrame.value = false
  hasCanPlay.value = false
  videoAttached.value = false
  resolvedVideoSrc.value = ''
  revokeVideoBlob()
}

function finishWarming() {
  if (!warming.value) return
  warming.value = false
  if (warmTimer) {
    clearTimeout(warmTimer)
    warmTimer = null
  }
  if (!wantPlay.value) {
    videoPreload.value = 'metadata'
  }
  requestSchedule()
}

function attemptPlay() {
  const v = videoRef.value
  if (!v || !wantPlay.value) return
  v.muted = true
  const p = v.play()
  if (p) {
    p.catch(() => undefined)
  }
}

function onVideoLoadedData() {
  hasFirstFrame.value = true
  if (wantPlay.value) {
    attemptPlay()
  }
}

function onVideoCanPlay() {
  hasFirstFrame.value = true
  hasCanPlay.value = true
  if (coldStartTimer) {
    clearTimeout(coldStartTimer)
    coldStartTimer = null
  }
  if (attachStartedAt > 0) {
    const elapsed = nowMs() - attachStartedAt
    if (elapsed < 900) {
      detectedSlowNet = false
    } else if (elapsed > 3800) {
      detectedSlowNet = true
    }
    attachStartedAt = 0
  }
  if (warming.value) {
    finishWarming()
  }
  if (wantPlay.value) {
    attemptPlay()
  }
  requestSchedule()
}

function onVideoPlaying() {
  hasFirstFrame.value = true
  hasCanPlay.value = true
  videoPlaying.value = true
  warming.value = false
  if (coldStartTimer) {
    clearTimeout(coldStartTimer)
    coldStartTimer = null
  }
  requestSchedule()
}

function onVideoWaiting() {
  if (wantPlay.value && inPlayZone.value) {
    tightUntil = nowMs() + 2500
    requestSchedule()
  }
}

function onVideoPause() {
  videoPlaying.value = false
}

function onVideoError() {
  clearTimers()
  warming.value = false
  videoFailed.value = true
  hasFirstFrame.value = false
  hasCanPlay.value = false
  videoPlaying.value = false
  requestSchedule()
}

function startPlay() {
  warming.value = false
  if (warmTimer) {
    clearTimeout(warmTimer)
    warmTimer = null
  }
  wantPlay.value = true
  videoPreload.value = 'auto'

  const alreadyAttached = videoAttached.value && Boolean(resolvedVideoSrc.value)
  if (alreadyAttached) {
    if (videoRef.value) {
      if (videoRef.value.paused) attemptPlay()
    } else {
      void nextTick(attemptPlay)
    }
    return
  }

  if (!coldStartTimer) {
    coldStartTimer = setTimeout(() => {
      coldStartTimer = null
      if (!hasCanPlay.value) {
        detectedSlowNet = true
        requestSchedule()
      }
    }, 4500)
  }

  const raw = (props.videoSrc || '').trim()
  if (isDirectUrl(raw)) {
    void resolveVideoSourceSyncOrAsync()
    void nextTick(attemptPlay)
    return
  }

  void resolveVideoSourceSyncOrAsync().then((ok) => {
    if (!ok || !wantPlay.value) return
    void nextTick(attemptPlay)
  })
}

function startWarm() {
  if (wantPlay.value || hasCanPlay.value || videoFailed.value || warming.value) return
  const raw = (props.videoSrc || '').trim()
  if (!raw || !isDirectUrl(raw)) return

  warming.value = true
  videoPreload.value = 'auto'
  void resolveVideoSourceSyncOrAsync()

  if (warmTimer) clearTimeout(warmTimer)
  warmTimer = setTimeout(() => {
    finishWarming()
  }, 4500)
}

function pausePlayback(abortIncomplete: boolean) {
  wantPlay.value = false
  if (coldStartTimer) {
    clearTimeout(coldStartTimer)
    coldStartTimer = null
  }

  // Only abort tiles still actively pulling whole files (preload="auto") that haven't finished;
  // keep already-warmed metadata tiles intact so scrolling down starts them with 0ms delay.
  if (abortIncomplete && videoAttached.value && videoPreload.value === 'auto' && !isFullyBuffered()) {
    detachVideo()
    return
  }

  if (videoRef.value && !videoRef.value.paused) {
    try {
      videoRef.value.pause()
    } catch {
      // Ignore
    }
  }
  videoPlaying.value = false
  if (!warming.value) {
    videoPreload.value = 'metadata'
  }
}

function measureMetrics(): TileMetrics {
  const el = rootRef.value
  if (!el || typeof window === 'undefined') {
    return {
      inViewport: Boolean(props.eager),
      gap: props.eager ? 0 : 9999,
      orderKey: controllerId,
      aheadInScrollDir: true,
    }
  }
  const rect = el.getBoundingClientRect()
  const vw = window.innerWidth || 1280
  const vh = window.innerHeight || 800
  if (rect.width === 0 && rect.height === 0 && rect.top === 0 && rect.bottom === 0) {
    const visible = inPlayZone.value || Boolean(props.eager)
    return {
      inViewport: visible,
      gap: visible ? 0 : 9999,
      orderKey: controllerId,
      aheadInScrollDir: true,
    }
  }
  const inViewport = rect.bottom > 0 && rect.top < vh && rect.right > 0 && rect.left < vw
  const gap = rect.top >= vh ? rect.top - vh : rect.bottom <= 0 ? -rect.bottom : 0
  const aheadInScrollDir = scrollDir >= 0 ? rect.top >= 0 : rect.bottom <= vh
  const rowBucket = Math.round(rect.top / 48)
  const orderKey = rowBucket * 10000 + Math.round(rect.left)
  return { inViewport, gap, orderKey, aheadInScrollDir }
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
    videoPlaying.value = false
  }
  requestSchedule()
}

const isViewportAutoMode = computed(() => {
  if (!props.videoSrc || videoFailed.value) return false
  if (props.mode === 'hover') return false
  if (prefersReducedMotion()) return false
  return true
})

watch(
  () => props.poster,
  (val) => {
    void syncPoster(val)
  },
  { immediate: true }
)

watch(
  () => props.videoSrc,
  () => {
    videoFailed.value = false
    detachVideo()
    if (hovered.value || inPlayZone.value || inWarmZone.value) {
      requestSchedule()
    }
  }
)

onMounted(() => {
  bindGlobalListeners()
  syncLoadedPosterState()

  controllers.set(controllerId, {
    id: controllerId,
    isHovered: () => hovered.value && Boolean(props.videoSrc) && !videoFailed.value,
    isInPlayZone: () => inPlayZone.value,
    isInWarmZone: () => inWarmZone.value,
    isInRetainZone: () => inRetainZone.value,
    isViewportAuto: () => isViewportAutoMode.value,
    hasVideo: () => Boolean(props.videoSrc) && !videoFailed.value,
    isAttached: () => videoAttached.value && Boolean(resolvedVideoSrc.value),
    isReadyToPlay,
    isColdStarting,
    isWarming: () => warming.value,
    isFullyBuffered,
    measure: measureMetrics,
    play: startPlay,
    warm: startWarm,
    pause: pausePlayback,
    detach: detachVideo,
  })

  if (props.mode === 'viewport' && props.eager && props.videoSrc) {
    inPlayZone.value = true
    inWarmZone.value = true
    inRetainZone.value = true
    requestSchedule()
  }

  if (typeof IntersectionObserver !== 'undefined' && rootRef.value) {
    playObserver = new IntersectionObserver(
      (entries) => {
        const entry = entries[0]
        if (!entry) return
        inPlayZone.value = entry.isIntersecting && entry.intersectionRatio >= 0.05
        requestSchedule()
      },
      { rootMargin: '240px 0px 360px 0px', threshold: [0, 0.05] }
    )
    playObserver.observe(rootRef.value)

    if (props.mode === 'viewport') {
      warmObserver = new IntersectionObserver(
        (entries) => {
          const entry = entries[0]
          if (!entry) return
          inWarmZone.value = entry.isIntersecting
          requestSchedule()
        },
        { rootMargin: '420px 0px 1350px 0px', threshold: 0 }
      )
      warmObserver.observe(rootRef.value)
    }

    retainObserver = new IntersectionObserver(
      (entries) => {
        const entry = entries[0]
        if (!entry) return
        inRetainZone.value = entry.isIntersecting
        if (!entry.isIntersecting && !hovered.value) {
          detachVideo()
        }
      },
      { rootMargin: '2400px 0px 2400px 0px', threshold: 0 }
    )
    retainObserver.observe(rootRef.value)
  }
})

onBeforeUnmount(() => {
  controllers.delete(controllerId)
  playObserver?.disconnect()
  warmObserver?.disconnect()
  retainObserver?.disconnect()
  playObserver = null
  warmObserver = null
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
  transition: opacity 0.22s ease;
}

.live-tile-poster.is-ready {
  opacity: 1;
}

.live-tile-video {
  opacity: 0;
  pointer-events: none;
  transition: opacity 0.2s ease;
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
