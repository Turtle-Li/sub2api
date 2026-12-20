<template>
  <div
    ref="rootEl"
    data-test="digital-asset-thumbnail"
    class="group relative overflow-hidden border border-gray-200/80 bg-gray-100/80 dark:border-white/[0.08] dark:bg-dark-900/70"
    :class="compact ? 'h-12 w-16 shrink-0 rounded-lg' : 'aspect-video w-full rounded-xl'"
  >
    <!-- Loaded Image Thumbnail -->
    <img
      v-if="blobUrl && previewKind === 'image'"
      :src="blobUrl"
      :alt="altText"
      class="h-full w-full object-cover transition duration-300 group-hover:scale-[1.03]"
    />

    <!-- Loaded Video First-Frame Thumbnail -->
    <video
      v-else-if="blobUrl && previewKind === 'video'"
      :src="blobUrl"
      muted
      playsinline
      preload="metadata"
      class="h-full w-full object-cover transition duration-300 group-hover:scale-[1.03]"
    />

    <!-- Loading Shimmer -->
    <div
      v-else-if="loading"
      class="flex h-full w-full animate-pulse items-center justify-center bg-gray-200/70 text-[10px] text-gray-400 dark:bg-white/[0.06]"
    >
      <span v-if="!compact">加载预览…</span>
    </div>

    <!-- Audio / Voice Waveform Placeholder -->
    <div
      v-else-if="isAudioVisual"
      class="flex h-full w-full flex-col items-center justify-center gap-1.5 bg-gradient-to-br from-sky-500/12 via-indigo-500/8 to-emerald-500/12 text-sky-700 dark:text-sky-300"
    >
      <div class="flex items-end gap-0.5" :class="compact ? 'h-4' : 'h-7'">
        <span class="w-1 rounded-full bg-current opacity-60" :class="compact ? 'h-2' : 'h-3'" />
        <span class="w-1 rounded-full bg-current opacity-90" :class="compact ? 'h-4' : 'h-6'" />
        <span class="w-1 rounded-full bg-current opacity-75" :class="compact ? 'h-2.5' : 'h-4'" />
        <span class="w-1 rounded-full bg-current" :class="compact ? 'h-3.5' : 'h-7'" />
        <span class="w-1 rounded-full bg-current opacity-70" :class="compact ? 'h-2' : 'h-4'" />
        <span class="w-1 rounded-full bg-current opacity-85" :class="compact ? 'h-3' : 'h-5'" />
      </div>
      <span v-if="!compact" class="text-[11px] font-medium">
        {{ asset?.asset_type === 'voice' ? '声纹人声资产' : '音频资产 (TTS / BGM)' }}
      </span>
    </div>

    <!-- Large Video Deferred Placeholder (avoids downloading >25MB video on initial grid render) -->
    <div
      v-else-if="deferredVideoItem"
      class="flex h-full w-full flex-col items-center justify-center gap-1 bg-gradient-to-br from-zinc-900 to-zinc-800 text-zinc-200"
    >
      <span class="inline-flex items-center justify-center rounded-full bg-white/15" :class="compact ? 'h-6 w-6 text-[10px]' : 'h-9 w-9 text-xs'">
        ▶
      </span>
      <span v-if="!compact" class="text-[11px] font-medium">视频底片（点击播放预览）</span>
    </div>

    <!-- Empty / Draft / Fallback Placeholder -->
    <div
      v-else
      class="flex h-full w-full flex-col items-center justify-center gap-1 text-gray-400 dark:text-gray-500"
    >
      <span :class="compact ? 'text-xs' : 'text-lg'">{{ fallbackIcon }}</span>
      <span v-if="!compact" class="text-[11px]">{{ fallbackText }}</span>
    </div>

    <!-- Video / Multi-item Overlay Badges -->
    <div
      v-if="!compact && (previewKind === 'video' || (asset?.items?.length ?? 0) > 1)"
      class="pointer-events-none absolute bottom-2 left-2 right-2 flex items-center justify-between gap-1"
    >
      <span
        v-if="previewKind === 'video' || hasVideoItem"
        class="inline-flex items-center gap-1 rounded-md bg-black/65 px-1.5 py-0.5 text-[10px] font-medium text-white backdrop-blur-xs"
      >
        ▶ 视频{{ formattedDuration ? ` · ${formattedDuration}` : '' }}
      </span>
      <span
        v-if="(asset?.items?.length ?? 0) > 1"
        class="ml-auto rounded-md bg-black/65 px-1.5 py-0.5 font-mono text-[10px] text-white backdrop-blur-xs"
      >
        {{ asset?.items?.length }} 个槽位
      </span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { digitalAssetAPI } from '@/api/digitalAsset'
import type { DigitalAsset, DigitalAssetItem } from '@/types/digitalAsset'

const MAX_AUTO_VIDEO_THUMB_BYTES = 25 * 1024 * 1024

const props = withDefaults(
  defineProps<{
    asset?: DigitalAsset | null
    previewPath?: string
    kind?: string
    alt?: string
    compact?: boolean
  }>(),
  {
    asset: null,
    previewPath: '',
    kind: '',
    alt: '',
    compact: false,
  }
)

const rootEl = ref<HTMLElement | null>(null)
const isVisible = ref(false)
const loading = ref(false)
const blobUrl = ref('')
const previewKind = ref<'image' | 'video' | ''>('')
let observer: IntersectionObserver | null = null
let loadSeq = 0

const preferredItem = computed<DigitalAssetItem | null>(() => {
  const items = props.asset?.items || []
  if (items.length === 0) return null
  const imageSlotOrder = ['cover_frame', 'front', 'portrait_image', 'reference_image', 'sheet', 'side', 'back']
  for (const s of imageSlotOrder) {
    const found = items.find((it) => it.slot === s && it.mime_type?.startsWith('image/'))
    if (found) return found
  }
  const anyImage = items.find((it) => it.mime_type?.startsWith('image/'))
  if (anyImage) return anyImage
  const videoSlotOrder = ['plate_video', 'reference_video']
  for (const s of videoSlotOrder) {
    const found = items.find((it) => it.slot === s && it.mime_type?.startsWith('video/'))
    if (found) return found
  }
  return items.find((it) => it.mime_type?.startsWith('video/')) ?? null
})

const hasVideoItem = computed(() =>
  Boolean(props.asset?.items?.some((it) => it.mime_type?.startsWith('video/'))) || props.kind === 'video'
)

const deferredVideoItem = computed(() => {
  const item = preferredItem.value
  if (!item || !item.mime_type?.startsWith('video/')) return false
  return Number(item.byte_size || 0) > MAX_AUTO_VIDEO_THUMB_BYTES
})

const isAudioVisual = computed(() => {
  if (props.asset) {
    return props.asset.asset_type === 'voice' || props.asset.asset_type === 'audio_asset'
  }
  return props.kind === 'tts' || props.kind === 'bgm' || props.kind === 'audio_upload'
})

const formattedDuration = computed(() => {
  const ms = preferredItem.value?.duration_ms
  if (!ms || ms <= 0) return ''
  return `${(ms / 1000).toFixed(1)}s`
})

const altText = computed(() => props.alt || props.asset?.name || '资产预览缩略图')

const fallbackIcon = computed(() => {
  if (props.kind === 'video' || props.asset?.asset_type === 'digital_human_plate') return '🎬'
  if (props.kind === 'image' || props.asset?.asset_type === 'character_turnaround') return '🖼️'
  return '📁'
})

const fallbackText = computed(() => {
  if (props.asset && (!props.asset.items || props.asset.items.length === 0)) {
    return '待上传素材（点击管理上传）'
  }
  if (props.kind === 'video') return '视频预览'
  return '暂无缩略图'
})

function revokeCurrent() {
  if (blobUrl.value) {
    try {
      URL.revokeObjectURL(blobUrl.value)
    } catch {
      // ignore in non-browser test environments
    }
    blobUrl.value = ''
  }
  previewKind.value = ''
}

async function loadThumbnail() {
  const seq = ++loadSeq
  revokeCurrent()
  if (!isVisible.value || isAudioVisual.value || deferredVideoItem.value) return

  // Mode 1: Ephemeral authenticated preview endpoint (small thumbnail / video poster)
  if (props.previewPath && typeof digitalAssetAPI.fetchAuthorizedBlobUrl === 'function') {
    loading.value = true
    try {
      const url = await digitalAssetAPI.fetchAuthorizedBlobUrl(props.previewPath)
      if (seq !== loadSeq) {
        if (url) URL.revokeObjectURL(url)
        return
      }
      if (url) {
        blobUrl.value = url
        previewKind.value = 'image'
      }
    } catch {
      // keep graceful placeholder when poster/thumbnail is absent
    } finally {
      if (seq === loadSeq) loading.value = false
    }
    return
  }

  // Mode 2: Persistent digital asset item content via authenticated blob endpoint
  const asset = props.asset
  const item = preferredItem.value
  if (!asset || !item || typeof digitalAssetAPI.fetchItemBlobUrl !== 'function') return
  const kind: 'image' | 'video' | '' = item.mime_type?.startsWith('image/')
    ? 'image'
    : item.mime_type?.startsWith('video/')
      ? 'video'
      : ''
  if (!kind) return

  loading.value = true
  try {
    const url = await digitalAssetAPI.fetchItemBlobUrl(asset.id, item.id)
    if (seq !== loadSeq) {
      if (url) URL.revokeObjectURL(url)
      return
    }
    if (url) {
      blobUrl.value = url
      previewKind.value = kind
    }
  } catch {
    // keep graceful placeholder on network/auth failure
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

const watchKey = computed(() =>
  `${props.previewPath}|${props.asset?.id || ''}|${preferredItem.value?.id || ''}|${preferredItem.value?.updated_at || ''}`
)

watch([watchKey, isVisible], () => {
  void loadThumbnail()
})

onMounted(() => {
  if (typeof IntersectionObserver !== 'undefined' && rootEl.value) {
    observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) {
          isVisible.value = true
          observer?.disconnect()
          observer = null
        }
      },
      { rootMargin: '160px' }
    )
    observer.observe(rootEl.value)
  } else if (typeof window !== 'undefined' && typeof URL !== 'undefined' && typeof URL.createObjectURL === 'function') {
    isVisible.value = true
  }
})

onBeforeUnmount(() => {
  loadSeq++
  observer?.disconnect()
  observer = null
  revokeCurrent()
})
</script>
