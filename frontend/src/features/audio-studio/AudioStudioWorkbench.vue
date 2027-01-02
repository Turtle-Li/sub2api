<template>
  <div class="audio-studio">
    <!-- Frameless Studio Topbar -->
    <header class="as-header">
      <div class="as-brand">
        <span class="as-brand-mark" aria-hidden="true">
          <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round">
            <path d="M9 18V5l12-2v13" />
            <circle cx="6" cy="18" r="3" />
            <circle cx="18" cy="16" r="3" />
          </svg>
        </span>
        <div class="as-title-block">
          <h1 class="as-title">音频工坊</h1>
          <p class="as-sub">AI 完整写歌 · 纯音乐配乐 · 语音合成 · 声纹克隆</p>
        </div>
      </div>

      <div class="as-header-actions">
        <span v-if="catalog" class="as-balance-pill">
          <span>余额</span>
          <strong>¥{{ Number(catalog.user_balance || 0).toFixed(2) }}</strong>
        </span>
        <span v-else-if="catalogLoading" class="as-balance-pill wb-skel" aria-hidden="true" />
        <RouterLink to="/video-studio?mode=digital_human" class="as-ghost-link">数字人</RouterLink>
        <RouterLink to="/assets?tab=characters" class="as-ghost-link">角色卡</RouterLink>
        <RouterLink to="/assets" class="as-ghost-link">资产库</RouterLink>
      </div>
    </header>

    <!-- Prominent Primary Studio Mode Switcher -->
    <nav class="as-mode-tabs" role="tablist" aria-label="音频工坊模式">
      <button
        type="button"
        role="tab"
        class="as-mode-tab"
        :class="{ 'is-active': activeTab === 'music' }"
        :aria-selected="activeTab === 'music'"
        @click="setTab('music')"
      >
        <span class="as-mode-tab-icon is-music" aria-hidden="true">
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M9 18V5l12-2v13" /><circle cx="6" cy="18" r="3" /><circle cx="18" cy="16" r="3" />
          </svg>
        </span>
        <span class="as-mode-tab-text">
          <strong>音乐与写歌</strong>
          <span>AI 完整写歌 · 纯音乐配乐</span>
        </span>
      </button>

      <button
        type="button"
        role="tab"
        class="as-mode-tab"
        :class="{ 'is-active': activeTab === 'tts' }"
        :aria-selected="activeTab === 'tts'"
        @click="setTab('tts')"
      >
        <span class="as-mode-tab-icon is-tts" aria-hidden="true">
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 2a3 3 0 0 0-3 3v7a3 3 0 0 0 6 0V5a3 3 0 0 0-3-3Z" />
            <path d="M19 10v2a7 7 0 0 1-14 0v-2" /><line x1="12" x2="12" y1="19" y2="22" />
          </svg>
        </span>
        <span class="as-mode-tab-text">
          <strong>语音配音</strong>
          <span>多音色旁白 · 角色台本合成</span>
        </span>
      </button>

      <button
        type="button"
        role="tab"
        class="as-mode-tab"
        :class="{ 'is-active': activeTab === 'voice' }"
        :aria-selected="activeTab === 'voice'"
        @click="setTab('voice')"
      >
        <span class="as-mode-tab-icon is-voice" aria-hidden="true">
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M2 12h3m3-6v12m4-9v6m4-11v16m4-10v4" />
          </svg>
        </span>
        <span class="as-mode-tab-text">
          <strong>声纹克隆</strong>
          <span>10 秒复刻你的专属音色</span>
        </span>
      </button>
    </nav>

    <div v-if="catalogError" class="as-alert is-error" role="alert">
      {{ catalogError }}
      <button type="button" class="as-icon-btn" style="margin-left: 8px" @click="loadCatalog">重试</button>
    </div>

    <!-- Main 2-column studio -->
    <div class="as-workspace" :class="{ 'is-rail-collapsed': railCollapsed }">
      <aside class="as-rail" aria-label="音频创作面板">
        <div class="as-rail-top">
          <span class="as-rail-eyebrow">
            <span class="as-live-dot" aria-hidden="true" />
            <span>{{ railTitle }}</span>
          </span>
          <button type="button" class="as-icon-btn is-ghost" title="收起创作栏" aria-label="收起创作栏" @click="railCollapsed = true">
            <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="m15 18-6-6 6-6" />
            </svg>
          </button>
        </div>

        <AudioMusicPanel
          v-if="activeTab === 'music'"
          :catalog="catalog"
          :catalog-loading="catalogLoading"
          :catalog-error="catalogError"
          :initial-sub-mode="initialMusicSubMode"
          @created="onAudioCreated"
        />

        <AudioTtsPanel
          v-else-if="activeTab === 'tts'"
          :catalog="catalog"
          :catalog-loading="catalogLoading"
          :catalog-error="catalogError"
          :preferred-voice-id="preferredVoiceId"
          :preferred-instructions="preferredInstructions"
          @created="onAudioCreated"
          @go-voice-clone="setTab('voice')"
        />

        <AudioVoiceClonePanel
          v-else
          :summary="voiceSummary"
          :summary-loading="voiceSummaryLoading"
          :summary-error="voiceSummaryError"
          @enrolled="onVoiceEnrolled"
          @refresh-summary="loadVoiceData"
        />
      </aside>

      <AudioLibraryPanel
        :active-tab="activeTab"
        :assets="assets"
        :assets-loading="assetsLoading"
        :voices="voices"
        :voices-loading="voicesLoading"
        :playing-asset-id="playingAsset?.id ?? null"
        :is-playing="isPlaying"
        :play-progress="playProgress"
        :current-time="currentTime"
        :rail-collapsed="railCollapsed"
        @toggle-play="togglePlay"
        @seek-asset="seekAssetToRatio"
        @download-asset="downloadAsset"
        @save-persistent="openSavePersistent"
        @delete-asset="deleteAsset"
        @uploaded-asset="onAudioCreated"
        @refresh-assets="loadAssets"
        @refresh-voices="loadVoiceData"
        @use-voice="useVoiceInTts"
        @expand-rail="railCollapsed = false"
      />
    </div>

    <!-- Floating Glass Studio Player Dock -->
    <div v-if="playingAsset" class="as-player-dock" role="region" aria-label="音频播放器">
      <button
        type="button"
        class="as-dock-cover"
        :style="{ background: coverGradient(playingAsset) }"
        :aria-label="isPlaying ? '暂停' : '播放'"
        @click="toggleDockPlay"
      >
        <svg v-if="isPlaying" width="15" height="15" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
          <rect x="6" y="5" width="4" height="14" rx="1" /><rect x="14" y="5" width="4" height="14" rx="1" />
        </svg>
        <svg v-else width="15" height="15" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
          <path d="M8 5.5v13l11-6.5-11-6.5z" />
        </svg>
      </button>

      <div class="as-dock-meta">
        <span class="as-dock-title">{{ playingAsset.title || '未命名音频' }}</span>
        <span class="as-dock-sub">{{ playingLoading ? '正在缓冲音频…' : playingError || (playingAsset.model || '音频作品') }}</span>
      </div>

      <div class="as-dock-scrubber">
        <span class="as-dock-time">{{ formatClock(currentTime) }}</span>
        <input
          type="range"
          class="as-range"
          min="0"
          :max="Math.max(1, duration || 1)"
          step="0.1"
          :value="currentTime"
          aria-label="播放进度"
          @input="seekTo(($event.target as HTMLInputElement).valueAsNumber)"
        />
        <span class="as-dock-time">{{ formatClock(duration) }}</span>
      </div>

      <button type="button" class="as-icon-btn is-ghost" title="下载音频" aria-label="下载音频" @click="downloadAsset(playingAsset)">
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" /><polyline points="7 10 12 15 17 10" /><line x1="12" x2="12" y1="15" y2="3" />
        </svg>
      </button>
      <button type="button" class="as-icon-btn is-ghost" title="关闭播放器" aria-label="关闭播放器" @click="stopPlayer">
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <line x1="18" x2="6" y1="6" y2="18" /><line x1="6" x2="18" y1="6" y2="18" />
        </svg>
      </button>
    </div>

    <SaveAsPersistentAssetModal
      :source="saveAssetSource"
      @close="saveAssetSource = null"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import SaveAsPersistentAssetModal, { type QuickSavePersistentSource } from '@/components/digital-assets/SaveAsPersistentAssetModal.vue'
import {
  audioStudioApi,
  type AudioStudioCatalog,
  type CanvasAudioAsset,
} from '@/features/creative-canvas/audioApi'
import { getApiErrorMessage } from '@/features/creative-canvas/api'
import {
  customVoiceStudioApi,
  resolveCustomVoiceId,
  type CustomVoiceRecord,
  type CustomVoiceSummary,
} from './voiceApi'
import AudioTtsPanel from './AudioTtsPanel.vue'
import AudioMusicPanel from './AudioMusicPanel.vue'
import AudioVoiceClonePanel from './AudioVoiceClonePanel.vue'
import AudioLibraryPanel from './AudioLibraryPanel.vue'
import '@/styles/liquid-glass.css'
import { consumeCharacterWorkbenchHandoff } from '@/features/character-cards/handoff'
import '@/styles/studio-workbench.css'
import { useAuthStore } from '@/stores/auth'
import { audioAssets, audioCatalog, audioVoices, studioSessionGeneration } from '@/features/studio-ui/sessionCache'
import './audioStudio.css'

const route = useRoute()
const router = useRouter()

type StudioTab = 'music' | 'tts' | 'voice'
const activeTab = ref<StudioTab>('music')
const initialMusicSubMode = ref<'bgm' | 'song'>('song')
const railCollapsed = ref(false)
const preferredVoiceId = ref('')
const preferredInstructions = ref('')

const auth = useAuthStore()
const catalog = ref<AudioStudioCatalog | null>(audioCatalog.read(auth.user?.id))
let catalogRequest = 0
const catalogLoading = ref(!catalog.value)
const catalogError = ref('')
const cachedAssets = audioAssets.read(auth.user?.id)
const assets = ref<CanvasAudioAsset[]>(cachedAssets ? [...cachedAssets] : [])
const assetsLoading = ref(false)

const cachedVoices = audioVoices.read(auth.user?.id)
const voiceSummary = ref<CustomVoiceSummary | null>(cachedVoices?.summary ?? null)
const voiceSummaryLoading = ref(false)
const voiceSummaryError = ref('')
const voices = ref<CustomVoiceRecord[]>(cachedVoices ? [...cachedVoices.voices] : [])
const voicesLoading = ref(false)

const saveAssetSource = shallowRef<QuickSavePersistentSource | null>(null)

// Single shared audio playback controller
const playingAsset = ref<CanvasAudioAsset | null>(null)
const playingLoading = ref(false)
const playingError = ref('')
const isPlaying = ref(false)
const currentTime = ref(0)
const duration = ref(0)
const playProgress = computed(() => (duration.value > 0 ? Math.min(1, currentTime.value / duration.value) : 0))

const audioEl = typeof Audio !== 'undefined' ? new Audio() : null
const blobUrlCache = new Map<string, string>()
const maxCachedAudioUrls = 16
const pollInterval = 6000
const maxPollDelay = 60000
const lifetime = new AbortController()
let pollTimer: ReturnType<typeof setTimeout> | undefined
let pollDelay = pollInterval
let assetRequest: AbortController | undefined
let playbackRequest: AbortController | undefined
let needsAssetRefresh = true
let isUnmounted = false
let pendingSeekRatio: number | null = null

const railTitle = computed(() => {
  if (activeTab.value === 'music') return 'AI 音乐创作舱'
  if (activeTab.value === 'voice') return '声学声纹采集舱'
  return '语音配音台本舱'
})

const COVER_PALETTES = [
  'linear-gradient(135deg, #0d9488 0%, #0284c7 100%)',
  'linear-gradient(135deg, #6366f1 0%, #ec4899 100%)',
  'linear-gradient(135deg, #0f766e 0%, #34d399 100%)',
  'linear-gradient(135deg, #4f46e5 0%, #06b6d4 100%)',
  'linear-gradient(135deg, #d97706 0%, #f43f5e 100%)',
  'linear-gradient(135deg, #334155 0%, #0ea5e9 100%)',
] as const

function coverGradient(asset: CanvasAudioAsset): string {
  const seed = asset.id || asset.title || 'audio'
  let hash = 0
  for (let i = 0; i < seed.length; i++) {
    hash = (hash * 31 + seed.charCodeAt(i)) >>> 0
  }
  return COVER_PALETTES[hash % COVER_PALETTES.length]!
}

function syncTabFromRoute() {
  const raw = String(Array.isArray(route.query.tab) ? route.query.tab[0] : route.query.tab || '').toLowerCase()
  if (raw === 'song') {
    activeTab.value = 'music'
    initialMusicSubMode.value = 'song'
  } else if (raw === 'bgm') {
    activeTab.value = 'music'
    initialMusicSubMode.value = 'bgm'
  } else if (raw === 'music') {
    activeTab.value = 'music'
  } else if (raw === 'voice' || raw === 'clone') {
    activeTab.value = 'voice'
  } else if (raw === 'tts') {
    activeTab.value = 'tts'
  }
}

function setTab(tab: StudioTab) {
  activeTab.value = tab
  void router.replace({ query: { ...route.query, tab } })
  if (tab === 'voice' && !voiceSummary.value && !voiceSummaryLoading.value) {
    void loadVoiceData()
  }
}

async function loadCatalog() {
  const request = ++catalogRequest
  const owner = auth.user?.id
  const session = studioSessionGeneration()
  const current = () => !isUnmounted && request === catalogRequest && owner === auth.user?.id && session === studioSessionGeneration()
  catalogLoading.value = true
  catalogError.value = ''
  try {
    const data = await audioStudioApi.catalog(lifetime.signal)
    if (!current()) return
    audioCatalog.write(owner, data)
    catalog.value = data
  } catch (err) {
    if (!current()) return
    audioCatalog.write(owner, null)
    catalog.value = null
    catalogError.value = getApiErrorMessage(err, '未能加载音频工坊模型目录，请稍后重试')
  } finally {
    if (current()) catalogLoading.value = false
  }
}

watch(() => auth.user?.id, owner => {
  catalog.value = audioCatalog.read(owner)
  const nextAssets = audioAssets.read(owner)
  assets.value = nextAssets ? [...nextAssets] : []
  const nextVoices = audioVoices.read(owner)
  voiceSummary.value = nextVoices?.summary ?? null
  voices.value = nextVoices ? [...nextVoices.voices] : []
  if (owner) void loadCatalog()
}, { flush: 'sync' })

function hasPendingAssets() {
  return assets.value.some(a => a.status === 'pending' || a.status === 'processing')
}

function cancelAssetLoad() {
  clearTimeout(pollTimer)
  pollTimer = undefined
  assetRequest?.abort()
  assetRequest = undefined
  assetsLoading.value = false
}

async function loadAssets(background = false) {
  if (isUnmounted || assetRequest) return
  needsAssetRefresh = true
  if (document.visibilityState === 'hidden') return
  clearTimeout(pollTimer)
  pollTimer = undefined
  const owner = auth.user?.id
  const session = studioSessionGeneration()
  const controller = new AbortController()
  assetRequest = controller
  if (!background) assetsLoading.value = true
  try {
    const items = await audioStudioApi.listAssets({ limit: 80 }, controller.signal)
    if (controller.signal.aborted || isUnmounted || owner !== auth.user?.id || session !== studioSessionGeneration()) return
    const wasPending = hasPendingAssets()
    assets.value = [...items]
    audioAssets.write(owner, [...items])
    needsAssetRefresh = false
    pollDelay = pollInterval
    if (wasPending && !hasPendingAssets()) void loadCatalog()
  } catch (err) {
    if (controller.signal.aborted || isUnmounted) return
    pollDelay = Math.min(maxPollDelay, pollDelay * 2)
    if (!background) console.warn('Failed to load audio assets:', err)
  } finally {
    if (assetRequest === controller) {
      assetRequest = undefined
      assetsLoading.value = false
      scheduleInFlightPoll()
    }
  }
}

async function loadVoiceData(background = false) {
  const owner = auth.user?.id
  const session = studioSessionGeneration()
  if (!background) {
    voiceSummaryLoading.value = true
    voicesLoading.value = true
  }
  voiceSummaryError.value = ''
  try {
    const [sum, list] = await Promise.all([
      customVoiceStudioApi.summary(),
      customVoiceStudioApi.list(),
    ])
    if (isUnmounted || owner !== auth.user?.id || session !== studioSessionGeneration()) return
    voiceSummary.value = sum
    voices.value = [...list]
    audioVoices.write(owner, { summary: sum, voices: [...list] })
  } catch (err) {
    if (isUnmounted || owner !== auth.user?.id || session !== studioSessionGeneration()) return
    voiceSummaryError.value = getApiErrorMessage(err, '读取声纹配额与列表失败')
  } finally {
    if (!isUnmounted) {
      voiceSummaryLoading.value = false
      voicesLoading.value = false
    }
  }
}

function scheduleInFlightPoll() {
  if (isUnmounted || assetRequest || pollTimer !== undefined || document.visibilityState === 'hidden') return
  if (!needsAssetRefresh && !hasPendingAssets()) return
  pollTimer = setTimeout(() => {
    pollTimer = undefined
    void loadAssets(true)
  }, pollDelay)
}

function onVisibilityChange() {
  if (document.visibilityState === 'hidden') {
    cancelAssetLoad()
  } else if (needsAssetRefresh || hasPendingAssets()) {
    void loadAssets(true)
  }
}

function onAudioCreated(asset: CanvasAudioAsset) {
  if (isUnmounted) return
  cancelAssetLoad()
  const idx = assets.value.findIndex(a => a.id === asset.id)
  if (idx >= 0) assets.value.splice(idx, 1, asset)
  else assets.value.unshift(asset)
  audioAssets.write(auth.user?.id, [...assets.value])
  scheduleInFlightPoll()
  void loadCatalog()
  if (asset.status === 'completed') {
    void togglePlay(asset)
  }
}

function onVoiceEnrolled(voice: CustomVoiceRecord) {
  void loadVoiceData()
  void loadCatalog()
  const id = resolveCustomVoiceId(voice)
  if (id) preferredVoiceId.value = id
}

function useVoiceInTts(voiceId: string) {
  preferredVoiceId.value = voiceId
  setTab('tts')
}

function revokeAssetUrl(id: string) {
  const url = blobUrlCache.get(id)
  if (url) URL.revokeObjectURL(url)
  blobUrlCache.delete(id)
}

async function getAssetObjectUrl(id: string, signal: AbortSignal) {
  const cached = blobUrlCache.get(id)
  if (cached) {
    blobUrlCache.delete(id)
    blobUrlCache.set(id, cached)
    return cached
  }
  const url = await audioStudioApi.fetchAssetBlobUrl(id, signal)
  if (isUnmounted || signal.aborted) {
    URL.revokeObjectURL(url)
    return
  }
  blobUrlCache.set(id, url)
  if (blobUrlCache.size > maxCachedAudioUrls) {
    const oldest = blobUrlCache.keys().next().value
    if (oldest !== undefined) revokeAssetUrl(oldest)
  }
  return url
}

async function togglePlay(asset: CanvasAudioAsset) {
  if (isUnmounted || !audioEl || asset.status !== 'completed') return
  if (playingAsset.value?.id === asset.id) {
    if (audioEl.paused) {
      await audioEl.play().catch(() => {})
    } else {
      audioEl.pause()
    }
    return
  }
  playbackRequest?.abort()
  const controller = new AbortController()
  playbackRequest = controller
  playingAsset.value = asset
  playingLoading.value = true
  playingError.value = ''
  currentTime.value = 0
  duration.value = asset.duration_ms ? asset.duration_ms / 1000 : 0
  try {
    const url = await getAssetObjectUrl(asset.id, controller.signal)
    if (!url || controller.signal.aborted || playingAsset.value?.id !== asset.id) return
    audioEl.src = url
    await audioEl.play()
  } catch (err) {
    if (!controller.signal.aborted) playingError.value = getApiErrorMessage(err, '无法加载或播放音频')
  } finally {
    if (playbackRequest === controller) playingLoading.value = false
  }
}

function toggleDockPlay() {
  if (!audioEl || !playingAsset.value) return
  if (audioEl.paused) void audioEl.play().catch(() => {})
  else audioEl.pause()
}

function seekTo(sec: number) {
  if (!audioEl || !Number.isFinite(sec)) return
  audioEl.currentTime = Math.max(0, Math.min(duration.value || sec, sec))
  currentTime.value = audioEl.currentTime
}

async function seekAssetToRatio(asset: CanvasAudioAsset, ratio: number) {
  if (!audioEl || asset.status !== 'completed') return
  const clamped = Math.max(0, Math.min(1, Number.isFinite(ratio) ? ratio : 0))
  if (playingAsset.value?.id === asset.id) {
    const total = duration.value > 0 ? duration.value : (asset.duration_ms ? asset.duration_ms / 1000 : 0)
    if (total > 0) {
      seekTo(total * clamped)
    }
    if (audioEl.paused) {
      await audioEl.play().catch(() => {})
    }
    return
  }
  pendingSeekRatio = clamped
  await togglePlay(asset)
  if (pendingSeekRatio !== null && playingAsset.value?.id === asset.id && duration.value > 0) {
    seekTo(duration.value * pendingSeekRatio)
    pendingSeekRatio = null
  }
}

function stopPlayer() {
  playbackRequest?.abort()
  playbackRequest = undefined
  playingLoading.value = false
  if (audioEl) {
    audioEl.pause()
    audioEl.removeAttribute('src')
    audioEl.load()
  }
  playingAsset.value = null
  isPlaying.value = false
  currentTime.value = 0
  duration.value = 0
}

async function downloadAsset(asset: CanvasAudioAsset) {
  try {
    const blob = await audioStudioApi.fetchAssetBlob(asset.id, lifetime.signal)
    if (isUnmounted) return
    const ext = asset.mime_type.includes('wav') ? 'wav' : asset.mime_type.includes('flac') ? 'flac' : asset.mime_type.includes('ogg') ? 'ogg' : 'mp3'
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `${(asset.title || 'ttapi-audio').replace(/[\\/:*?"<>|]+/g, '_')}.${ext}`
    a.click()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  } catch {
    /* ignore transient abort */
  }
}

function openSavePersistent(asset: CanvasAudioAsset) {
  if (asset.status !== 'completed') return
  saveAssetSource.value = {
    source_kind: 'canvas_audio',
    source_id: asset.id,
    title: asset.title || '音频作品',
  }
}

async function deleteAsset(asset: CanvasAudioAsset) {
  if (!window.confirm(`确认删除音频「${asset.title || '未命名音频'}」？`)) return
  await audioStudioApi.deleteAsset(asset.id)
  if (isUnmounted) return
  cancelAssetLoad()
  if (playingAsset.value?.id === asset.id) stopPlayer()
  revokeAssetUrl(asset.id)
  assets.value = assets.value.filter(a => a.id !== asset.id)
  audioAssets.write(auth.user?.id, [...assets.value])
  scheduleInFlightPoll()
}

function formatClock(sec: number): string {
  if (!Number.isFinite(sec) || sec <= 0) return '0:00'
  const m = Math.floor(sec / 60)
  const s = Math.floor(sec % 60)
  return `${m}:${String(s).padStart(2, '0')}`
}

if (audioEl) {
  audioEl.addEventListener('play', () => { isPlaying.value = true })
  audioEl.addEventListener('pause', () => { isPlaying.value = false })
  audioEl.addEventListener('ended', () => { isPlaying.value = false })
  audioEl.addEventListener('timeupdate', () => { currentTime.value = audioEl.currentTime || 0 })
  audioEl.addEventListener('loadedmetadata', () => {
    if (Number.isFinite(audioEl.duration) && audioEl.duration > 0) {
      duration.value = audioEl.duration
      if (pendingSeekRatio !== null) {
        const target = audioEl.duration * pendingSeekRatio
        pendingSeekRatio = null
        audioEl.currentTime = Math.max(0, Math.min(audioEl.duration, target))
        currentTime.value = audioEl.currentTime
      }
    }
  })
}

watch(() => route.query.tab, syncTabFromRoute, { immediate: true })

onMounted(() => {
  document.addEventListener('visibilitychange', onVisibilityChange)
  const voiceParam = String(Array.isArray(route.query.voice) ? route.query.voice[0] : route.query.voice || '').trim()
  if (voiceParam) {
    preferredVoiceId.value = voiceParam
  }
  const charHandoff = consumeCharacterWorkbenchHandoff(['audio_tts'])
  if (charHandoff) {
    activeTab.value = 'tts'
    if (charHandoff.voice_id) preferredVoiceId.value = charHandoff.voice_id
    if (charHandoff.voice_style_instruction) preferredInstructions.value = charHandoff.voice_style_instruction
  }
  void loadCatalog()
  void loadAssets(assets.value.length > 0)
  if (activeTab.value === 'voice') {
    void loadVoiceData(Boolean(voiceSummary.value))
  }
})

onBeforeUnmount(() => {
  isUnmounted = true
  document.removeEventListener('visibilitychange', onVisibilityChange)
  lifetime.abort()
  cancelAssetLoad()
  stopPlayer()
  for (const url of blobUrlCache.values()) {
    URL.revokeObjectURL(url)
  }
  blobUrlCache.clear()
})
</script>
