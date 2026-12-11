<template>
  <Teleport to="body">
    <div
      v-if="open && card && videoSources"
      class="mco-root fixed inset-0 z-[90] overflow-hidden"
      :class="[
        phase === 'awakening' && 'is-awakening',
        phase === 'mapping' && 'is-mapping',
        phase === 'dissolving' && 'is-dissolving',
      ]"
      role="dialog"
      aria-modal="false"
      data-test="mythic-cutscene-overlay"
    >
      <!-- Subtle Localized Starlight Aura Behind The Floating Character (Softly Blooms First!) -->
      <div
        class="mco-center-spotlight pointer-events-none"
        :style="stageCenterStyle"
        aria-hidden="true"
      >
        <div class="mco-center-aura" />
        <svg class="mco-sigil-ring" viewBox="0 0 460 460" fill="none">
          <circle cx="230" cy="230" r="204" stroke="url(#mcoAwakenGrad)" stroke-width="1" stroke-dasharray="4 8" opacity="0.5" />
          <circle cx="230" cy="230" r="174" stroke="url(#mcoAwakenGrad)" stroke-width="1.2" opacity="0.32" />
          <polygon
            points="230,22 268,192 438,230 268,268 230,438 192,268 22,230 192,192"
            stroke="url(#mcoAwakenGrad)"
            stroke-width="0.9"
            opacity="0.24"
          />
          <defs>
            <linearGradient id="mcoAwakenGrad" x1="0" y1="0" x2="460" y2="460">
              <stop offset="0%" stop-color="#fde68a" />
              <stop offset="50%" stop-color="#f0abfc" />
              <stop offset="100%" stop-color="#67e8f9" />
            </linearGradient>
          </defs>
        </svg>
      </div>

      <!-- True Alpha-Transparent Floating Character Projection
           Outer layer owns ONLY transform/dissolve; inner layer owns ONLY slow awakening -> zero animation reset glitch! -->
      <div
        ref="figureRef"
        class="mco-figure-projection pointer-events-none"
        :class="[
          phase === 'mapping' && 'is-morphing',
          phase === 'dissolving' && 'is-dissolving',
          isSkipping && 'is-skipping',
        ]"
        :style="projectionStyle"
      >
        <div
          class="mco-figure-clip h-full w-full"
          :class="[
            (phase === 'mapping' || phase === 'dissolving') && 'is-clipping-to-art',
            isSkipping && 'is-skipping',
          ]"
          :style="clipStyle"
        >
          <div
            class="mco-figure-awaken h-full w-full"
            :class="videoReady && 'is-ready'"
          >
            <video
              ref="videoRef"
              :key="`${card.card_id}-${runKey}`"
              muted
              playsinline
              webkit-playsinline="true"
              preload="auto"
              referrerpolicy="no-referrer"
              class="mco-alpha-video h-full w-full object-contain"
              @loadedmetadata="handleLoadedMetadata"
              @progress="handleProgress"
              @loadeddata="handleLoadedData"
              @canplay="handleCanPlay"
              @playing="handlePlaying"
              @timeupdate="handleTimeUpdate"
              @ended="handleEnded"
              @error="handleVideoError('video-element-error')"
            >
              <source
                v-for="(candidate, idx) in videoCandidates"
                :key="`${candidate.format}-${idx}`"
                :src="candidate.src"
                :type="candidate.type"
                @error="idx === videoCandidates.length - 1 ? handleVideoError('sources-exhausted') : undefined"
              />
            </video>
          </div>
        </div>
      </div>

      <!-- Subtle Summoning Loading Pill (only fades in if first frame takes > 350ms; never flashes when cached) -->
      <div
        v-if="showLoadingHint && !videoReady && phase === 'awakening'"
        class="mco-loading-pill pointer-events-none fixed z-20 -translate-x-1/2 -translate-y-1/2"
        :style="stageCenterStyle"
        data-test="mythic-cutscene-loading"
        aria-live="polite"
      >
        <span class="mco-loading-dot" aria-hidden="true" />
        <span>{{ t('rewards.cards.cutsceneLoading') }}</span>
      </div>

      <!-- Celestial Fusion Veil positioned strictly over `.cc-art-wrap`:
           Soft star-core bloom + diagonal iridescent prism sweep washes over the card right as the figure
           dissolves into the static artwork, erasing any abrupt video-to-image cut! -->
      <div
        v-if="fusionActive && targetArtBox"
        class="mco-fusion-veil pointer-events-none fixed z-[22] overflow-hidden rounded-[12px]"
        :class="isSkipping && 'is-skipping'"
        :style="fusionVeilStyle"
        aria-hidden="true"
      >
        <div class="mco-fusion-bloom" />
        <div class="mco-fusion-sweep" />
        <div class="mco-fusion-rim" />
      </div>

      <!-- Centered Quick-Skip Pill + Compact BGM/Sound Toggle right beneath the awakening figure
           (sound defaults to OFF; gently plays at soft volume when toggled ON) -->
      <div
        class="mco-skip-wrap pointer-events-none fixed z-30 flex -translate-x-1/2 items-center gap-2"
        :style="skipButtonStyle"
      >
        <button
          type="button"
          data-test="mythic-cutscene-mute-btn"
          class="mco-skip-btn pointer-events-auto inline-flex items-center gap-1 rounded-full border px-3 py-1.5 text-xs font-medium tracking-wide shadow-[0_8px_24px_rgba(15,23,42,0.28)] backdrop-blur-md transition-colors active:scale-95"
          :class="
            sfxMuted
              ? 'border-white/20 bg-slate-900/65 text-slate-300 hover:border-amber-200/50 hover:bg-slate-900/85 hover:text-amber-100'
              : 'border-amber-300/45 bg-slate-900/80 text-amber-100 hover:border-amber-200/70 hover:bg-slate-900/95'
          "
          :aria-label="sfxMuted ? t('rewards.cards.cutsceneBgmOff') : t('rewards.cards.cutsceneBgmOn')"
          :title="sfxMuted ? t('rewards.cards.cutsceneBgmOff') : t('rewards.cards.cutsceneBgmOn')"
          @click.stop="toggleSfxMute"
        >
          <span aria-hidden="true">{{ sfxMuted ? '🔇' : '🔊' }}</span>
          <span>{{ sfxMuted ? t('rewards.cards.cutsceneBgmOff') : t('rewards.cards.cutsceneBgmOn') }}</span>
        </button>

        <button
          type="button"
          data-test="mythic-cutscene-skip-btn"
          class="mco-skip-btn pointer-events-auto inline-flex items-center gap-1.5 rounded-full border border-white/25 bg-slate-900/70 px-4 py-1.5 text-xs font-semibold tracking-wide text-white/95 shadow-[0_8px_24px_rgba(15,23,42,0.28)] backdrop-blur-md transition-colors hover:border-amber-200/60 hover:bg-slate-900/90 hover:text-amber-100 active:scale-95"
          @click.stop="triggerSkip"
        >
          <span>{{ t('rewards.cards.skipCutscene') }}</span>
          <span aria-hidden="true">›</span>
        </button>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  resolveCardIntroVideoSources,
  resolveOrderedCardIntroVideoCandidates,
} from '@/utils/cardAssets'
import type { CardCatalogItem } from '@/types/rewards'

const props = withDefaults(
  defineProps<{
    open: boolean
    card: CardCatalogItem | null
    assetsBaseUrl?: string
    runKey?: number
    /** Returns the live viewport DOMRect of the destination `.cc-art-wrap` (actual artwork frame). */
    getTargetRect?: () => DOMRect | null
    /** Optional viewport DOMRect of the centered display region where the figure awakens. */
    getStageRect?: () => DOMRect | null
  }>(),
  {
    assetsBaseUrl: '',
    runKey: 0,
    getTargetRect: undefined,
    getStageRect: undefined,
  },
)

const emit = defineEmits<{
  'mapping-start': []
  'unfold-start': []
  'fusion-start': []
  done: [skipped: boolean]
  error: []
}>()

const { t } = useI18n()

// Cutscene sound defaults strictly to OFF (muted) so opening a card never startles users.
// Only turns on if the user explicitly clicks the sound toggle beside Skip, at a gentle soft volume.
const CUTSCENE_AUDIO_ENABLED_KEY = 'sub2api:mythic-cutscene-audio-enabled'
const CUTSCENE_AUDIO_VOLUME = 0.36

function readSavedSfxMuted(): boolean {
  try {
    return typeof window === 'undefined' || window.localStorage?.getItem(CUTSCENE_AUDIO_ENABLED_KEY) !== '1'
  } catch {
    return true
  }
}

const videoRef = ref<HTMLVideoElement | null>(null)
const figureRef = ref<HTMLElement | null>(null)
const videoReady = ref(false)
const showLoadingHint = ref(false)
const phase = ref<'awakening' | 'mapping' | 'dissolving'>('awakening')
const isSkipping = ref(false)
const fusionActive = ref(false)
const sfxMuted = ref<boolean>(readSavedSfxMuted())
const targetArtBox = ref<{ left: number; top: number; width: number; height: number } | null>(null)

const STALL_TIMEOUT_MS = 8000
const MAX_LOAD_WAIT_MS = 20000
const LOADING_HINT_DELAY_MS = 350

const layoutBox = ref({
  cx: 720,
  cy: 430,
  size: 480,
})
const morphDelta = ref({
  tx: 0,
  ty: 0,
  scale: 1,
  clipInsetX: 0,
  clipInsetY: 0,
})

let mappingStarted = false
let finished = false
let startedAtMs = 0
let lastBufferedEnd = -1
let sfxStartedForRun = false
let rafId: number | null = null
let unfoldTimer: number | null = null
let fusionTimer: number | null = null
let dissolveTimer: number | null = null
let doneTimer: number | null = null
let stallTimer: number | null = null
let maxWaitTimer: number | null = null
let loadingHintTimer: number | null = null
let sfxAudio: HTMLAudioElement | null = null
let sfxFadeRaf: number | null = null

const videoSources = computed(() => {
  if (!props.card) return null
  return resolveCardIntroVideoSources(props.card.image_key, {
    baseUrl: props.assetsBaseUrl,
    imageVersion: props.card.image_version,
  })
})

const videoCandidates = computed(() => {
  if (!props.open || !props.card) return []
  void props.runKey
  return resolveOrderedCardIntroVideoCandidates(props.card.image_key, {
    baseUrl: props.assetsBaseUrl,
    imageVersion: props.card.image_version,
  })
})

const stageCenterStyle = computed(() => ({
  left: `${layoutBox.value.cx.toFixed(1)}px`,
  top: `${layoutBox.value.cy.toFixed(1)}px`,
}))

const skipButtonStyle = computed(() => {
  const vh = typeof window !== 'undefined' ? window.innerHeight : 900
  const { cx, cy, size } = layoutBox.value
  // Position neatly just below the floating character (close to screen center, always inside viewport)
  const top = Math.min(vh - 52, cy + size * 0.49 + 16)
  return {
    left: `${cx.toFixed(1)}px`,
    top: `${top.toFixed(1)}px`,
  }
})

const fusionVeilStyle = computed(() => {
  const box = targetArtBox.value
  if (!box) return {}
  return {
    left: `${box.left.toFixed(1)}px`,
    top: `${box.top.toFixed(1)}px`,
    width: `${box.width.toFixed(1)}px`,
    height: `${box.height.toFixed(1)}px`,
  }
})

const projectionStyle = computed(() => {
  const { cx, cy, size } = layoutBox.value
  const { tx, ty, scale } = morphDelta.value
  const isMorph = phase.value === 'mapping' || phase.value === 'dissolving'
  return {
    left: `${cx.toFixed(1)}px`,
    top: `${cy.toFixed(1)}px`,
    width: `${size.toFixed(1)}px`,
    height: `${size.toFixed(1)}px`,
    transform: isMorph
      ? `translate3d(calc(-50% + ${tx.toFixed(1)}px), calc(-50% + ${ty.toFixed(1)}px), 0) scale(${scale.toFixed(4)})`
      : 'translate3d(-50%, -50%, 0) scale(1)',
  }
})

const clipStyle = computed(() => {
  const isMorph = phase.value === 'mapping' || phase.value === 'dissolving'
  if (!isMorph) {
    return { clipPath: 'inset(0% 0% 0% 0% round 0px)' }
  }
  const ix = morphDelta.value.clipInsetX.toFixed(2)
  const iy = morphDelta.value.clipInsetY.toFixed(2)
  return {
    clipPath: `inset(${iy}% ${ix}% ${iy}% ${ix}% round 12px)`,
  }
})

function measureInitialStageBox() {
  const vw = typeof window !== 'undefined' ? window.innerWidth : 1440
  const vh = typeof window !== 'undefined' ? window.innerHeight : 900
  const stageRect = props.getStageRect?.()
  const artRect = props.getTargetRect?.()

  const cx = stageRect && stageRect.width > 100
    ? stageRect.left + stageRect.width * 0.5
    : vw * 0.5
  const cy = stageRect && stageRect.height > 100
    ? stageRect.top + stageRect.height * 0.46
    : vh * 0.47

  // Size the awakened projection gracefully relative to the actual `object-cover` rendered card square
  const coverSquare = artRect && artRect.width > 40 ? Math.max(artRect.width, artRect.height) : 320
  const baseSize = Math.min(Math.max(coverSquare * 1.48, 430), Math.min(vh * 0.64, 520))

  layoutBox.value = { cx, cy, size: baseSize }
  morphDelta.value = { tx: 0, ty: 0, scale: 1, clipInsetX: 0, clipInsetY: 0 }
}

function computeMorphIntoCard() {
  const artRect = props.getTargetRect?.()
  if (!artRect || artRect.width < 20 || artRect.height < 20) {
    targetArtBox.value = null
    return { tx: 0, ty: 0, scale: 0.65, clipInsetX: 0, clipInsetY: 0 }
  }
  targetArtBox.value = {
    left: artRect.left,
    top: artRect.top,
    width: artRect.width,
    height: artRect.height,
  }
  // Exact 1:1 `object-fit: cover` math:
  // CollectibleCard renders a 1:1 image inside `.cc-art-wrap` (W x H) by scaling the square to max(W, H) centered!
  const renderedSquare = Math.max(artRect.width, artRect.height)
  const scale = renderedSquare / layoutBox.value.size
  const artCenterX = artRect.left + artRect.width / 2
  const artCenterY = artRect.top + artRect.height / 2

  // Compute exact percentage clip inset so the square projection settles neatly inside `.cc-art-wrap` bounds
  const clipInsetX = renderedSquare > artRect.width
    ? Math.max(0, ((renderedSquare - artRect.width) / 2 / renderedSquare) * 100)
    : 0
  const clipInsetY = renderedSquare > artRect.height
    ? Math.max(0, ((renderedSquare - artRect.height) / 2 / renderedSquare) * 100)
    : 0

  return {
    tx: artCenterX - layoutBox.value.cx,
    ty: artCenterY - layoutBox.value.cy,
    scale,
    clipInsetX,
    clipInsetY,
  }
}

function stopProgressLoop() {
  if (rafId !== null) {
    window.cancelAnimationFrame(rafId)
    rafId = null
  }
}

function clearLoadWatchdogs() {
  if (stallTimer !== null) {
    window.clearTimeout(stallTimer)
    stallTimer = null
  }
  if (maxWaitTimer !== null) {
    window.clearTimeout(maxWaitTimer)
    maxWaitTimer = null
  }
  if (loadingHintTimer !== null) {
    window.clearTimeout(loadingHintTimer)
    loadingHintTimer = null
  }
  showLoadingHint.value = false
}

function clearTimers() {
  stopProgressLoop()
  clearLoadWatchdogs()
  if (unfoldTimer !== null) {
    window.clearTimeout(unfoldTimer)
    unfoldTimer = null
  }
  if (fusionTimer !== null) {
    window.clearTimeout(fusionTimer)
    fusionTimer = null
  }
  if (dissolveTimer !== null) {
    window.clearTimeout(dissolveTimer)
    dissolveTimer = null
  }
  if (doneTimer !== null) {
    window.clearTimeout(doneTimer)
    doneTimer = null
  }
}

function armStallWatchdog() {
  if (stallTimer !== null) {
    window.clearTimeout(stallTimer)
    stallTimer = null
  }
  if (videoReady.value || finished) return
  stallTimer = window.setTimeout(() => {
    if (!videoReady.value && !finished) {
      handleVideoError('load-stalled-timeout')
    }
  }, STALL_TIMEOUT_MS)
}

function armLoadWatchdogs() {
  clearLoadWatchdogs()
  armStallWatchdog()
  maxWaitTimer = window.setTimeout(() => {
    if (!videoReady.value && !finished) {
      handleVideoError('load-max-wait-timeout')
    }
  }, MAX_LOAD_WAIT_MS)
  loadingHintTimer = window.setTimeout(() => {
    if (!videoReady.value && !finished && phase.value === 'awakening') {
      showLoadingHint.value = true
    }
  }, LOADING_HINT_DELAY_MS)
}

function markVideoReady() {
  if (!videoReady.value) {
    videoReady.value = true
  }
  clearLoadWatchdogs()
}

function startProgressLoop() {
  stopProgressLoop()
  const tick = () => {
    if (mappingStarted || finished) {
      rafId = null
      return
    }
    const el = videoRef.value
    if (el && Number.isFinite(el.duration) && el.duration > 0) {
      // Launch the 1.22s glide EARLY enough (1.36s before video end, clamped to 28% for shorter clips)
      // so the character glides WHILE finishing her final settling pose and lands at the EXACT moment the motion concludes!
      const leadSeconds = Math.min(1.36, Math.max(0.95, el.duration * 0.28))
      if (el.duration - el.currentTime <= leadSeconds) {
        beginSmoothMapToCard(false)
        return
      }
    }
    rafId = window.requestAnimationFrame(tick)
  }
  rafId = window.requestAnimationFrame(tick)
}

function stopSfxFade() {
  if (sfxFadeRaf !== null) {
    window.cancelAnimationFrame(sfxFadeRaf)
    sfxFadeRaf = null
  }
}

function stopSfxImmediate() {
  stopSfxFade()
  if (sfxAudio) {
    try {
      sfxAudio.pause()
      sfxAudio.currentTime = 0
    } catch {
      // ignore
    }
    sfxAudio = null
  }
}

function fadeOutSfx(durationMs = 240) {
  stopSfxFade()
  const audio = sfxAudio
  if (!audio || audio.paused) {
    stopSfxImmediate()
    return
  }
  const startVol = audio.volume
  const startAt = performance.now()
  const step = (now: number) => {
    const progress = Math.min(1, (now - startAt) / Math.max(1, durationMs))
    audio.volume = Math.max(0, startVol * (1 - progress))
    if (progress < 1 && !audio.paused) {
      sfxFadeRaf = window.requestAnimationFrame(step)
    } else {
      sfxFadeRaf = null
      try {
        audio.pause()
      } catch {
        // ignore
      }
      if (sfxAudio === audio) {
        sfxAudio = null
      }
    }
  }
  sfxFadeRaf = window.requestAnimationFrame(step)
}

function startSyncedSfx(videoCurrentTime = 0, gentleFadeIn = false) {
  const url = videoSources.value?.audio
  if (!url || sfxMuted.value || typeof window === 'undefined' || typeof window.Audio !== 'function') return
  stopSfxImmediate()
  try {
    const audio = new window.Audio(url)
    audio.preload = 'auto'
    audio.muted = false
    audio.volume = gentleFadeIn ? 0.02 : CUTSCENE_AUDIO_VOLUME
    if (videoCurrentTime > 0.05) {
      audio.currentTime = videoCurrentTime
    }
    sfxAudio = audio
    void audio.play().then(() => {
      if (!gentleFadeIn) return
      const startAt = performance.now()
      const fadeInStep = (now: number) => {
        if (sfxAudio !== audio || audio.paused || sfxMuted.value) {
          sfxFadeRaf = null
          return
        }
        const p = Math.min(1, (now - startAt) / 220)
        audio.volume = CUTSCENE_AUDIO_VOLUME * p
        if (p < 1) {
          sfxFadeRaf = window.requestAnimationFrame(fadeInStep)
        } else {
          sfxFadeRaf = null
        }
      }
      sfxFadeRaf = window.requestAnimationFrame(fadeInStep)
    }).catch(() => {
      // Gracefully ignore browser autoplay block or missing optional SFX asset
    })
  } catch {
    // ignore
  }
}

function toggleSfxMute() {
  sfxMuted.value = !sfxMuted.value
  try {
    window.localStorage?.setItem(CUTSCENE_AUDIO_ENABLED_KEY, sfxMuted.value ? '0' : '1')
  } catch {
    // ignore
  }
  if (sfxMuted.value) {
    fadeOutSfx(140)
  } else {
    const cur = videoRef.value?.currentTime || 0
    startSyncedSfx(cur, true)
  }
}

function ensurePlaybackLoopsRunning(el: HTMLVideoElement) {
  if (!sfxStartedForRun) {
    sfxStartedForRun = true
    startSyncedSfx(el.currentTime || 0)
  }
  if (rafId === null && !mappingStarted && !finished) {
    startProgressLoop()
  }
}

async function startPlayback() {
  const el = videoRef.value
  if (!el || finished) return
  if (el.readyState >= 2) {
    markVideoReady()
  }
  el.defaultMuted = true
  el.muted = true
  try {
    if (el.currentTime > 0.05) {
      el.currentTime = 0
    }
    await el.play()
    markVideoReady()
    ensurePlaybackLoopsRunning(el)
  } catch (err: any) {
    if (finished) return
    const name = err?.name || ''
    // Switching between <source> candidates can transiently abort an early play() call
    // or throw NotSupportedError while the browser is still probing the next <source>.
    if (name === 'AbortError') {
      return
    }
    const networkLoadingState =
      typeof HTMLMediaElement !== 'undefined' ? HTMLMediaElement.NETWORK_LOADING : 2
    if (name === 'NotSupportedError' && el.networkState === networkLoadingState) {
      return
    }
    handleVideoError(`play-rejected:${name || 'unknown'}`)
  }
}

function handleLoadedMetadata() {
  if (!videoReady.value && !finished) {
    armStallWatchdog()
  }
}

function handleProgress() {
  if (videoReady.value || finished) return
  const el = videoRef.value
  if (!el) return
  try {
    const end = el.buffered && el.buffered.length > 0 ? el.buffered.end(el.buffered.length - 1) : -1
    if (end > lastBufferedEnd || el.readyState >= 1) {
      lastBufferedEnd = Math.max(lastBufferedEnd, end)
      armStallWatchdog()
    }
  } catch {
    // ignore buffered TimeRanges errors
  }
}

function handleLoadedData() {
  markVideoReady()
}

function handlePlaying() {
  markVideoReady()
  const el = videoRef.value
  if (el && !finished) {
    ensurePlaybackLoopsRunning(el)
  }
}

function handleTimeUpdate() {
  const el = videoRef.value
  if (el && el.currentTime > 0 && !videoReady.value && !finished) {
    markVideoReady()
    ensurePlaybackLoopsRunning(el)
  }
}

function handleCanPlay() {
  markVideoReady()
  const el = videoRef.value
  if (el && el.paused && !finished) {
    void startPlayback()
  } else if (el && !finished) {
    ensurePlaybackLoopsRunning(el)
  }
}

function beginSmoothMapToCard(skipped: boolean) {
  if (mappingStarted || finished) return
  mappingStarted = true
  isSkipping.value = skipped
  clearTimers()
  emit('mapping-start')

  if (skipped) {
    if (videoRef.value) {
      videoRef.value.pause()
    }
    fadeOutSfx(240)
  }

  morphDelta.value = computeMorphIntoCard()
  phase.value = 'mapping'

  // Precision Synchronized Landing + Celestial Fusion Wash Choreography:
  // - Normal play starts at remaining = 1.36s while the character is still performing her final upward settle:
  //   +0ms:    Figure begins 1.22s silk-smooth glide + clip-path convergence into exact `.cc-art-wrap` 1:1 cover coordinates
  //   +320ms:  MID-FLIGHT (~26% across), dark dossier panel begins 0.92s unfold -> finishes right on touchdown
  //   +960ms:  Just as figure touches card surface (~92%), star-core bloom & iridescent prism sweep wash across the card
  //   +1060ms: Beneath the luminous wash, figure dissolves softly (500ms) with subtle brightness lift into the static art
  //   +1780ms: Luminous sweep fades to zero -> silent seamless handoff to interactive 3D card
  const unfoldAt = skipped ? 60 : 320
  const fusionAt = skipped ? 190 : 960
  const dissolveAt = skipped ? 230 : 1060
  const doneAt = skipped ? 490 : 1780

  unfoldTimer = window.setTimeout(() => {
    emit('unfold-start')
  }, unfoldAt)

  fusionTimer = window.setTimeout(() => {
    fusionActive.value = true
    emit('fusion-start')
  }, fusionAt)

  dissolveTimer = window.setTimeout(() => {
    phase.value = 'dissolving'
  }, dissolveAt)

  doneTimer = window.setTimeout(() => {
    // Gently pause the decoder once fully invisible before unmounting the Teleport subtree
    if (videoRef.value && !videoRef.value.paused) {
      videoRef.value.pause()
    }
    finished = true
    emit('done', skipped)
  }, doneAt)
}

function handleEnded() {
  beginSmoothMapToCard(false)
}

function triggerSkip() {
  beginSmoothMapToCard(true)
}

function handleVideoError(reason = 'unknown') {
  if (finished) return
  finished = true
  const el = videoRef.value
  const elapsedMs = startedAtMs > 0 ? Math.round(performance.now() - startedAtMs) : 0
  if (typeof console !== 'undefined' && typeof console.warn === 'function') {
    console.warn('[MythicCutscene] falling back to CSS intro', {
      cardId: props.card?.card_id || '',
      reason,
      elapsedMs,
      currentSrc: el?.currentSrc || '',
      readyState: el?.readyState ?? null,
      networkState: el?.networkState ?? null,
      mediaErrorCode: el?.error?.code ?? null,
    })
  }
  clearTimers()
  fadeOutSfx(180)
  emit('error')
}

function onKeyDown(e: KeyboardEvent) {
  if (e.key === 'Escape' && props.open && !mappingStarted && !finished) {
    triggerSkip()
  }
}

watch(
  () => [props.open, props.card?.card_id, props.runKey, videoCandidates.value[0]?.src] as const,
  ([isOpen, , , src]) => {
    clearTimers()
    if (isOpen && src) {
      stopSfxImmediate()
      sfxMuted.value = readSavedSfxMuted()
      mappingStarted = false
      finished = false
      startedAtMs = typeof performance !== 'undefined' ? performance.now() : 0
      lastBufferedEnd = -1
      sfxStartedForRun = false
      isSkipping.value = false
      fusionActive.value = false
      targetArtBox.value = null
      phase.value = 'awakening'
      videoReady.value = false
      window.addEventListener('keydown', onKeyDown)
      armLoadWatchdogs()
      void nextTick(() => {
        measureInitialStageBox()
        void startPlayback()
      })
    } else {
      window.removeEventListener('keydown', onKeyDown)
      if (!finished) {
        fadeOutSfx(220)
      }
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  clearTimers()
  window.removeEventListener('keydown', onKeyDown)
  if (!finished) {
    stopSfxImmediate()
  }
})
</script>

<style scoped>
.mco-root {
  pointer-events: none;
}

.mco-center-spotlight {
  position: fixed;
  z-index: 6;
  width: 560px;
  height: 560px;
  transform: translate(-50%, -50%);
  display: flex;
  align-items: center;
  justify-content: center;
  animation: mco-spotlight-awaken 1.15s cubic-bezier(0.37, 0, 0.2, 1) both;
  transition: opacity 0.72s ease, transform 0.8s cubic-bezier(0.25, 0.1, 0.25, 1);
}
.mco-root.is-mapping .mco-center-spotlight,
.mco-root.is-dissolving .mco-center-spotlight {
  opacity: 0;
  transform: translate(-50%, -50%) scale(0.7);
}

.mco-center-aura {
  position: absolute;
  inset: 12%;
  border-radius: 9999px;
  background: radial-gradient(
    circle,
    rgba(244, 114, 182, 0.26) 0%,
    rgba(139, 92, 246, 0.17) 38%,
    rgba(56, 189, 248, 0.08) 62%,
    transparent 76%
  );
  filter: blur(34px);
}

.mco-sigil-ring {
  width: 92%;
  height: 92%;
  opacity: 0.7;
  animation: mco-sigil-spin 26s linear infinite;
}

/* ==================== SLOW ETHEREAL MATERIALIZATION -> SYNCHRONIZED 1:1 LANDING ==================== */
/* Outer projection owns ONLY transform & final luminous dissolve (never resets inner awakening animation!) */
.mco-figure-projection {
  position: fixed;
  z-index: 16;
  opacity: 1;
  filter: brightness(1) blur(0px);
  will-change: transform, opacity, filter;
  transition:
    transform 1.22s cubic-bezier(0.37, 0, 0.2, 1),
    opacity 0.5s cubic-bezier(0.4, 0, 0.2, 1),
    filter 0.5s cubic-bezier(0.4, 0, 0.2, 1);
}

.mco-figure-projection.is-skipping {
  transition:
    transform 0.28s cubic-bezier(0.22, 1, 0.36, 1),
    opacity 0.24s ease-out,
    filter 0.24s ease-out;
}

.mco-figure-projection.is-dissolving {
  opacity: 0;
  filter: brightness(1.16) blur(0.8px);
}

/* ==================== CELESTIAL FUSION WASH OVER `.cc-art-wrap` ==================== */
.mco-fusion-veil {
  mix-blend-mode: screen;
}

.mco-fusion-bloom {
  position: absolute;
  inset: -20%;
  background: radial-gradient(
    circle at 56% 52%,
    rgba(255, 250, 232, 0.72) 0%,
    rgba(253, 224, 152, 0.44) 24%,
    rgba(232, 121, 249, 0.24) 50%,
    transparent 74%
  );
  animation: mco-fusion-bloom-wave 0.78s cubic-bezier(0.22, 1, 0.36, 1) forwards;
}

.mco-fusion-sweep {
  position: absolute;
  inset: -40%;
  background: linear-gradient(
    118deg,
    transparent 26%,
    rgba(254, 240, 199, 0.14) 38%,
    rgba(255, 252, 240, 0.62) 48%,
    rgba(240, 171, 252, 0.42) 55%,
    rgba(103, 232, 249, 0.2) 63%,
    transparent 74%
  );
  animation: mco-fusion-prism-sweep 0.82s cubic-bezier(0.25, 0.1, 0.2, 1) forwards;
}

.mco-fusion-rim {
  position: absolute;
  inset: 0;
  border-radius: inherit;
  box-shadow:
    inset 0 0 24px rgba(253, 224, 152, 0.52),
    inset 0 0 8px rgba(255, 255, 255, 0.55);
  animation: mco-fusion-rim-glow 0.78s ease-out forwards;
}

.mco-fusion-veil.is-skipping .mco-fusion-bloom,
.mco-fusion-veil.is-skipping .mco-fusion-sweep,
.mco-fusion-veil.is-skipping .mco-fusion-rim {
  animation-duration: 0.3s;
}

@keyframes mco-fusion-bloom-wave {
  0% {
    opacity: 0;
    transform: scale(0.32);
  }
  28% {
    opacity: 0.92;
    transform: scale(0.95);
  }
  100% {
    opacity: 0;
    transform: scale(1.65);
  }
}

@keyframes mco-fusion-prism-sweep {
  0% {
    opacity: 0;
    transform: translate3d(-62%, -38%, 0);
  }
  22% {
    opacity: 1;
  }
  72% {
    opacity: 0.75;
  }
  100% {
    opacity: 0;
    transform: translate3d(68%, 42%, 0);
  }
}

@keyframes mco-fusion-rim-glow {
  0% { opacity: 0; }
  30% { opacity: 1; }
  100% { opacity: 0; }
}

.mco-figure-clip {
  transition: clip-path 1.22s cubic-bezier(0.37, 0, 0.2, 1);
}
.mco-figure-clip.is-skipping {
  transition: clip-path 0.28s cubic-bezier(0.22, 1, 0.36, 1);
}

/* Inner awakening wrapper owns ONLY the initial slow starlight-mist emergence */
.mco-figure-awaken {
  opacity: 0;
  will-change: opacity, filter;
}

.mco-figure-awaken.is-ready {
  animation: mco-figure-slow-awaken 1.28s cubic-bezier(0.42, 0, 0.2, 1) 0.12s forwards;
}

/* Deep velvet feather on all four sides (especially bottom dress & side galaxy strands) so zero hard square border
   ever appears on light or dark backgrounds; physical card artwork underneath takes over cleanly during dissolve. */
.mco-alpha-video {
  -webkit-mask-image:
    linear-gradient(
      to bottom,
      transparent 0%,
      #000000 4%,
      #000000 64%,
      rgba(0, 0, 0, 0.64) 78%,
      rgba(0, 0, 0, 0.18) 90%,
      transparent 100%
    ),
    linear-gradient(
      to right,
      transparent 0%,
      rgba(0, 0, 0, 0.28) 6%,
      #000000 15%,
      #000000 85%,
      rgba(0, 0, 0, 0.28) 94%,
      transparent 100%
    );
  -webkit-mask-composite: source-in;
  mask-image:
    linear-gradient(
      to bottom,
      transparent 0%,
      #000000 4%,
      #000000 64%,
      rgba(0, 0, 0, 0.64) 78%,
      rgba(0, 0, 0, 0.18) 90%,
      transparent 100%
    ),
    linear-gradient(
      to right,
      transparent 0%,
      rgba(0, 0, 0, 0.28) 6%,
      #000000 15%,
      #000000 85%,
      rgba(0, 0, 0, 0.28) 94%,
      transparent 100%
    );
  mask-composite: intersect;
}

.mco-skip-wrap {
  opacity: 1;
  transition: opacity 0.26s ease-out;
}
.mco-root.is-mapping .mco-skip-wrap,
.mco-root.is-dissolving .mco-skip-wrap {
  opacity: 0;
  pointer-events: none;
}
.mco-root.is-mapping .mco-skip-btn,
.mco-root.is-dissolving .mco-skip-btn {
  pointer-events: none;
}

.mco-skip-btn {
  animation: mco-skip-in 0.45s cubic-bezier(0.22, 1, 0.36, 1) 0.22s both;
}

.mco-loading-pill {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  border-radius: 9999px;
  border: 1px solid rgba(253, 230, 138, 0.28);
  background: rgba(15, 23, 42, 0.72);
  padding: 6px 14px;
  font-size: 12px;
  font-weight: 500;
  letter-spacing: 0.04em;
  color: rgba(254, 243, 199, 0.92);
  backdrop-filter: blur(10px);
  box-shadow: 0 8px 24px rgba(15, 23, 42, 0.35);
  animation: mco-skip-in 0.32s cubic-bezier(0.22, 1, 0.36, 1) both;
}

.mco-loading-dot {
  width: 7px;
  height: 7px;
  border-radius: 9999px;
  background: radial-gradient(circle, #fef08a 0%, #f0abfc 70%, #38bdf8 100%);
  box-shadow: 0 0 10px rgba(240, 171, 252, 0.8);
  animation: mco-loading-pulse 1.1s ease-in-out infinite;
}

@keyframes mco-loading-pulse {
  0%, 100% {
    opacity: 0.45;
    transform: scale(0.85);
  }
  50% {
    opacity: 1;
    transform: scale(1.2);
  }
}

@keyframes mco-spotlight-awaken {
  0% { opacity: 0; transform: translate(-50%, -50%) scale(0.58); }
  45% { opacity: 0.55; }
  100% { opacity: 1; transform: translate(-50%, -50%) scale(1); }
}

/* Keep filter clean without large dark drop-shadows that get sliced into a grey square by clip-path! */
@keyframes mco-figure-slow-awaken {
  0% {
    opacity: 0;
    filter: blur(14px) brightness(1.45);
  }
  38% {
    opacity: 0.36;
    filter: blur(5px) brightness(1.18);
  }
  75% {
    opacity: 0.88;
    filter: blur(1px) brightness(1.04);
  }
  100% {
    opacity: 1;
    filter: blur(0) brightness(1);
  }
}

@keyframes mco-sigil-spin {
  to { transform: rotate(360deg); }
}

@keyframes mco-skip-in {
  from { opacity: 0; transform: translateY(8px); }
  to { opacity: 1; transform: translateY(0); }
}
</style>
