<template>
  <div class="lib-media" :class="[`is-${kind}`, `fit-${fit}`, { 'is-loading': loading, 'has-error': failed }]">
    <div v-if="loading" class="lib-media-skeleton" aria-hidden="true" />
    <img
      v-if="kind === 'image' && srcToRender && !failed"
      :src="srcToRender"
      :alt="alt"
      :loading="eager ? 'eager' : 'lazy'"
      decoding="async"
      :style="mediaStyle"
      @error="failed = true"
    >
    <video
      v-else-if="kind === 'video' && srcToRender && !failed"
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
      @error="failed = true"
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
import { apiClient } from '@/api/client'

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

const videoRef = ref<HTMLVideoElement | null>(null)
const srcToRender = ref('')
const posterToRender = ref('')
const loading = ref(false)
const failed = ref(false)

let objectUrl: string | null = null
let posterObjectUrl: string | null = null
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

function revokePosterUrl() {
  if (!posterObjectUrl) return
  URL.revokeObjectURL(posterObjectUrl)
  posterObjectUrl = null
}

function isDirectUrl(value: string): boolean {
  return /^(https?:\/\/|data:|blob:)/i.test(value)
}

async function fetchAuthedBlob(url: string): Promise<string> {
  const response = await apiClient.get<Blob>(url, {
    baseURL: '',
    responseType: 'blob',
    timeout: 30_000,
  })
  return URL.createObjectURL(response.data)
}

async function loadSource(value: string) {
  const currentRequest = ++requestId
  revokeMainUrl()
  failed.value = false
  srcToRender.value = ''
  if (!value) return
  if (isDirectUrl(value)) {
    srcToRender.value = value
    return
  }

  loading.value = true
  try {
    // Keep local-mode media behind the same JWT interceptor as the JSON API.
    const nextUrl = await fetchAuthedBlob(value)
    if (currentRequest !== requestId) {
      URL.revokeObjectURL(nextUrl)
      return
    }
    objectUrl = nextUrl
    srcToRender.value = nextUrl
  } catch {
    if (currentRequest === requestId) failed.value = true
  } finally {
    if (currentRequest === requestId) loading.value = false
  }
}

async function loadPoster(value: string) {
  const currentRequest = ++posterRequestId
  revokePosterUrl()
  posterToRender.value = ''
  if (!value) return
  if (isDirectUrl(value)) {
    posterToRender.value = value
    return
  }
  try {
    const nextUrl = await fetchAuthedBlob(value)
    if (currentRequest !== posterRequestId) {
      URL.revokeObjectURL(nextUrl)
      return
    }
    posterObjectUrl = nextUrl
    posterToRender.value = nextUrl
  } catch {
    // Poster failure is non-fatal; video itself still loads.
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

watch(() => props.src, value => { void loadSource(value) }, { immediate: true })
watch(() => props.poster, value => { void loadPoster(value) }, { immediate: true })

onBeforeUnmount(() => {
  requestId += 1
  posterRequestId += 1
  revokeMainUrl()
  revokePosterUrl()
})
</script>

<style scoped>
.lib-media {
  position: relative;
  width: 100%;
  height: 100%;
  overflow: hidden;
  background: var(--lib-stage-bg, rgba(15, 23, 42, 0.24));
}

.lib-media img,
.lib-media video {
  display: block;
  width: 100%;
  height: 100%;
}

.lib-media-skeleton {
  position: absolute;
  inset: 0;
  background:
    linear-gradient(110deg, transparent 22%, rgba(255, 255, 255, 0.12) 44%, transparent 66%),
    var(--lib-stage-bg, rgba(15, 23, 42, 0.24));
  background-size: 220% 100%;
  animation: lib-media-shimmer 1.35s linear infinite;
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
  color: var(--lib-text-muted, #8b95a9);
  font-size: 12px;
  text-align: center;
  background:
    radial-gradient(60% 50% at 50% 25%, rgba(167, 139, 250, 0.1), transparent 72%),
    var(--lib-stage-bg, rgba(15, 23, 42, 0.24));
}

.lib-media-fallback-icon {
  width: 24px;
  height: 24px;
  opacity: 0.55;
}

@keyframes lib-media-shimmer {
  to {
    background-position: -220% 0;
  }
}
</style>
