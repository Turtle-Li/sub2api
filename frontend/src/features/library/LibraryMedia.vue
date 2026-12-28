<template>
  <div class="lib-media" :class="[`is-${kind}`, `fit-${fit}`, { 'is-loading': loading || (kind === 'image' && Boolean(srcToRender) && !imageReady && !failed), 'has-error': failed }]">
    <div v-if="loading || (kind === 'image' && Boolean(srcToRender) && !imageReady && !failed)" class="lib-media-skeleton" aria-hidden="true" />
    <img
      v-if="kind === 'image' && srcToRender && !failed"
      :key="srcToRender"
      ref="imgRef"
      :src="srcToRender"
      :alt="alt"
      :loading="eager ? 'eager' : 'lazy'"
      decoding="async"
      :style="mediaStyle"
      :class="{ 'is-ready': imageReady, 'is-instant': imageInstant }"
      @load="handleImageLoad"
      @error="handleMediaError"
    >
    <video
      v-else-if="kind === 'video' && srcToRender && !failed"
      :key="srcToRender"
      ref="videoRef"
      :src="srcToRender"
      :poster="posterToRender || undefined"
      :aria-label="alt"
      :controls="controls"
      :muted="muted"
      :loop="loop"
      :autoplay="autoplay"
      playsinline
      :preload="preload"
      :style="mediaStyle"
      @error="handleMediaError"
    />
    <div v-if="failed || (!loading && !srcToRender)" class="lib-media-fallback" role="img" :aria-label="alt || fallbackLabel">
      <svg class="lib-media-fallback-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
        <rect x="3.5" y="4.5" width="17" height="15" rx="2.5" />
        <path d="M3.5 15.5l4.4-4.2a1.2 1.2 0 0 1 1.65 0l3.2 3.1 2.2-2.1a1.2 1.2 0 0 1 1.65 0l3.9 3.7" />
        <circle cx="9" cy="9.2" r="1.4" />
      </svg>
      <span>{{ fallbackLabel }}</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { authedImage, fetchAuthedBlob, isDirectUrl, markImageLoaded, wasImageLoaded } from './mediaCache'

type MediaKind = 'image' | 'video'
type MediaFit = 'cover' | 'contain'

const props = withDefaults(defineProps<{
  src?: string
  poster?: string
  alt?: string
  kind?: MediaKind
  fit?: MediaFit
  position?: string
  fallbackLabel?: string
  controls?: boolean
  muted?: boolean
  loop?: boolean
  autoplay?: boolean
  eager?: boolean
  preload?: 'none' | 'metadata' | 'auto'
}>(), {
  src: '',
  poster: '',
  alt: '',
  kind: 'image',
  fit: 'cover',
  position: 'top center',
  fallbackLabel: '暂无预览图',
  controls: true,
  muted: false,
  loop: false,
  autoplay: false,
  eager: false,
  preload: 'metadata',
})

const imgRef = ref<HTMLImageElement | null>(null)
const imageInstant = ref(false)
const videoRef = ref<HTMLVideoElement | null>(null)
const srcToRender = ref('')
const posterToRender = ref('')
const loading = ref(false)
const imageReady = ref(false)
const failed = ref(false)

let objectUrl: string | null = null
let requestId = 0
let posterRequestId = 0

const mediaStyle = computed(() => ({
  objectFit: props.fit,
  objectPosition: props.position,
}))

function revokeMainUrl() {
  if (!objectUrl) return
  URL.revokeObjectURL(objectUrl)
  objectUrl = null
}

function handleImageLoad() {
  if (isDirectUrl(props.src.trim())) markImageLoaded(props.src.trim())
  imageReady.value = true
  failed.value = false
}

function handleMediaError() {
  imageReady.value = false
  failed.value = true
}

async function loadSource(value: string) {
  const currentRequest = ++requestId
  revokeMainUrl()
  failed.value = false
  imageReady.value = false
  imageInstant.value = false
  loading.value = false
  srcToRender.value = ''

  const normalized = (value || '').trim()
  if (!normalized) return
  try {
    const image = props.kind === 'image'
    const direct = isDirectUrl(normalized)
    const source = direct ? normalized : image ? authedImage(normalized) : fetchAuthedBlob(normalized)
    if (typeof source === 'string') {
      srcToRender.value = source
      imageInstant.value = imageReady.value = image && (!direct || wasImageLoaded(source))
      return
    }
    loading.value = true
    const nextUrl = await source
    if (currentRequest !== requestId) {
      if (!image) URL.revokeObjectURL(nextUrl)
      return
    }
    if (!image) objectUrl = nextUrl
    srcToRender.value = nextUrl
  } catch {
    if (currentRequest === requestId) failed.value = true
  } finally {
    if (currentRequest === requestId) loading.value = false
  }
}

async function loadPoster(value: string) {
  const currentRequest = ++posterRequestId
  posterToRender.value = ''
  const normalized = (value || '').trim()
  if (!normalized) return
  try {
    const source = isDirectUrl(normalized) ? normalized : authedImage(normalized)
    const nextUrl = typeof source === 'string' ? source : await source
    if (currentRequest === posterRequestId) posterToRender.value = nextUrl
  } catch {
    // Poster failure is non-fatal. The video itself still loads.
  }
}

function play(): Promise<void> {
  if (!videoRef.value) return Promise.resolve()
  const p = videoRef.value.play()
  return p ? p.catch(() => undefined) : Promise.resolve()
}

function pause(): void {
  videoRef.value?.pause()
}

function seek(time: number): void {
  if (videoRef.value && Number.isFinite(time)) {
    videoRef.value.currentTime = Math.max(0, time)
  }
}

defineExpose({ videoRef, play, pause, seek })

watch(imgRef, img => {
  if (img && img.complete && img.naturalWidth > 0) {
    imageInstant.value = true
    handleImageLoad()
  }
}, { flush: 'post' })

watch(() => [props.src, props.kind] as const, ([value]) => {
  void loadSource(value)
}, { immediate: true })

watch(() => props.poster, value => {
  void loadPoster(value)
}, { immediate: true })

onBeforeUnmount(() => {
  requestId += 1
  posterRequestId += 1
  revokeMainUrl()
})
</script>

<style scoped>
.lib-media {
  position: relative;
  width: 100%;
  height: 100%;
  overflow: hidden;
  background: var(--lib-stage, rgba(23, 23, 28, 0.45));
}

.lib-media img,
.lib-media video {
  display: block;
  width: 100%;
  height: 100%;
}

.lib-media img {
  opacity: 0;
  transition: opacity 0.24s ease;
}

.lib-media img.is-ready {
  opacity: 1;
}

.lib-media img.is-instant {
  transition: none;
  opacity: 1;
}

.lib-media-skeleton {
  position: absolute;
  inset: 0;
  background: var(--lib-skel, linear-gradient(100deg, rgba(255, 255, 255, 0.04) 30%, rgba(255, 255, 255, 0.1) 50%, rgba(255, 255, 255, 0.04) 70%));
  background-size: 200% 100%;
  animation: lib-media-shimmer 1.5s linear infinite;
}

.lib-media-fallback {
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
  background: var(--lib-stage, rgba(23, 23, 28, 0.45));
}

.lib-media-fallback-icon {
  width: 22px;
  height: 22px;
  opacity: 0.45;
}

@keyframes lib-media-shimmer {
  to {
    background-position: -200% 0;
  }
}
</style>
