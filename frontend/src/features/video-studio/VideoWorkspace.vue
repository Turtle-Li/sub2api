<template>
  <div ref="workspaceRoot" class="video-studio vs-workspace wb-root" :class="{ 'is-rail-collapsed': !mobile && railCollapsed, 'is-dh-theme': activeComposerMode === 'digital_human' }" :style="pocketOffsetStyle">
    <!-- Frameless Studio V2 Topbar (Aligned with Audio Studio & Video Breakdown) -->
    <header class="wb-studio-header">
      <div class="wb-studio-brand">
        <span class="wb-brand-mark" :class="{ 'is-dh': activeComposerMode === 'digital_human' }" aria-hidden="true">
          <svg v-if="activeComposerMode === 'digital_human'" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <circle cx="9.5" cy="7.5" r="3.5" />
            <path d="M3.5 19c.7-3.3 3-5 6-5s5.3 1.7 6 5" />
            <path d="M17 8a4 4 0 0 1 0 6M19.8 5.5a7.5 7.5 0 0 1 0 11" />
          </svg>
          <svg v-else width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <rect x="2" y="5" width="14" height="14" rx="2.5" />
            <path d="m16 10 6-3v10l-6-3z" />
          </svg>
        </span>
        <div class="wb-studio-title-block">
          <h1 class="wb-studio-title">{{ activeComposerMode === 'digital_human' ? '数字人演播室' : '视频工坊' }}</h1>
          <p class="wb-studio-sub">
            {{ activeComposerMode === 'digital_human'
              ? 'IP 角色卡一键出镜 · 多档画质驱动 · 专属声纹两步口播闭环'
              : '文生视频 · 图生首尾帧 · 多参考角色一致 · 可视化运镜' }}
          </p>
        </div>
      </div>

      <div class="wb-studio-actions">
        <StudioCloudBadge :user-id="userId" :refresh-key="cloudRefreshKey" />
        <button
          class="wb-header-pill"
          type="button"
          data-test="video-open-library-btn"
          title="打开爆款广告原片库寻找分镜与运镜灵感"
          @click="emit('openLibrary')"
        >
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M12 3l1.9 5.3L19.2 10.2l-5.3 1.9L12 17.4l-1.9-5.3-5.3-1.9 5.3-1.9L12 3z" />
          </svg>
          找灵感
        </button>
        <button type="button" class="wb-header-pill" :class="{ 'is-accent': activeComposerMode === 'digital_human' }" @click="navigateTo('/assets?tab=characters')">角色卡</button>
        <button v-if="activeComposerMode === 'digital_human'" type="button" class="wb-header-pill" @click="navigateTo('/audio-studio')">音频工坊</button>
        <button v-else type="button" class="wb-header-pill" @click="navigateTo('/assets')">资产库</button>
        <button
          v-if="showAiGuide"
          class="wb-header-pill vs-ai-guide-btn"
          type="button"
          aria-haspopup="dialog"
          title="查看 API 接入指南，让你的 AI 直接调用生视频"
          @click="emit('openAiGuide')"
        >
          <Icon name="book" size="xs" aria-hidden="true" />
          接入 AI
        </button>
      </div>
    </header>

    <Transition v-if="digitalHumanModelCount === 0" name="vs-modes">
      <div v-if="reserveModeTabs" class="wb-mode-tabs wb-mode-tabs-skel" aria-hidden="true">
        <div v-for="n in 2" :key="n" class="wb-mode-tab-skel">
          <span class="wb-skel wb-mode-tab-skel-icon" />
          <div class="wb-mode-tab-skel-copy">
            <span class="wb-skel wb-mode-tab-skel-title" />
            <span class="wb-skel wb-mode-tab-skel-sub" />
          </div>
        </div>
      </div>
    </Transition>
    <nav
      v-if="digitalHumanModelCount > 0"
      class="wb-mode-tabs"
      role="tablist"
      aria-label="创作模式切换"
      data-testid="vs-composer-mode-tabs"
    >
      <button
        type="button"
        role="tab"
        class="wb-mode-tab"
        :aria-selected="activeComposerMode !== 'digital_human'"
        :disabled="standardModelCount === 0"
        data-testid="vs-mode-tab-standard"
        @click="selectWorkspaceMode('standard')"
      >
        <span class="wb-mode-tab-icon is-teal" aria-hidden="true">
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <rect x="2" y="5" width="14" height="14" rx="2.5" />
            <path d="m16 10 6-3v10l-6-3z" />
          </svg>
        </span>
        <span class="wb-mode-tab-text">
          <strong>常规生视频</strong>
          <span>即梦 Seedance · 可灵 · 万相多参考与首尾帧镜头</span>
        </span>
      </button>

      <button
        type="button"
        role="tab"
        class="wb-mode-tab is-dh"
        :aria-selected="activeComposerMode === 'digital_human'"
        data-testid="vs-mode-tab-digital-human"
        @click="selectWorkspaceMode('digital_human')"
      >
        <span class="wb-mode-tab-icon is-violet" aria-hidden="true">
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <circle cx="9.5" cy="7.5" r="3.5" />
            <path d="M3.5 19c.7-3.3 3-5 6-5s5.3 1.7 6 5" />
            <path d="M17 8a4 4 0 0 1 0 6M19.8 5.5a7.5 7.5 0 0 1 0 11" />
          </svg>
        </span>
        <span class="wb-mode-tab-text">
          <strong>
            数字人演播室
            <span class="wb-mode-badge">{{ digitalHumanModelCount }} 档</span>
          </strong>
          <span>视频底片与单图直出 · 专属声纹两步口播</span>
        </span>
      </button>
    </nav>

    <div v-if="!mobile" class="wb-rail-pocket-anchor">
      <button
        type="button"
        class="wb-rail-pocket"
        :class="{ 'is-visible': railCollapsed }"
        aria-label="展开创作栏"
        :aria-expanded="!railCollapsed"
        :aria-hidden="!railCollapsed"
        :tabindex="railCollapsed ? 0 : -1"
        title="展开创作栏"
        @click="setRailCollapsed(false)"
      >
        <svg class="wb-rail-pocket-icon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="m9 6 6 6-6 6" />
        </svg>
        <span class="wb-rail-pocket-label">展开创作</span>
      </button>
    </div>
    <nav v-if="canReturnCanvas" class="vs-canvas-return-bar" aria-label="画布上下文导航">
      <div class="vs-canvas-return-copy">
        <span class="vs-canvas-return-dot" :data-state="canvasDraft.status" aria-hidden="true"></span>
        <strong>{{ canvasBarHeading }}</strong>
        <span v-if="canvasBarSubtext" class="vs-canvas-return-sub">{{ canvasBarSubtext }}</span>
      </div>
      <div class="vs-canvas-return-actions">
        <button
          v-if="mobile"
          type="button"
          class="vs-text"
          @click="composer?.open(launcher)"
        >
          {{ heldId ? '查看提交状态' : '打开草稿设置' }}
        </button>
        <button
          type="button"
          class="vs-button vs-return-canvas-btn"
          aria-label="返回画布"
          @click="returnToCanvas"
        >
          <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M10 3.5 5.5 8 10 12.5" /></svg>
          返回画布
        </button>
      </div>
    </nav>
    <VideoComposer ref="composer" :source="source" :user-id="userId" :mobile="mobile" :collapsed="!mobile && railCollapsed" :transition-state="railTransition" :held-id="heldId"
      :held-status="heldStatus" :submitting="Boolean(heldId && inFlightIds.includes(heldId))" :failed="heldStatus === 'failed'" :unconfirmed="Boolean(heldId && unconfirmedOutstanding.includes(heldId))" :example="example" :reserve="reserve"
      :canvas-draft="canvasDraft" :can-return-canvas="canReturnCanvas" :requested-mode="requestedMode" :external-mode-tabs="true"
      @accepted="accept" @rejected="release" @unconfirmed="markUnconfirmed" @new-draft="newDraft" @next-canvas-take="nextCanvasTake" @lookup="lookup"
      @clear-canvas-draft="clearCanvasDraft" @retry-canvas-draft="syncCanvasDraft" @return-canvas="returnToCanvas" @canvas-conflict="handleCanvasConflict" @models-loaded="syncModelLabels" @catalog-failed="reserveModeTabs = false" @mode-change="onComposerModeChange" @collapse="setRailCollapsed(true)" />
    <VideoGallery ref="gallery" :user-id="userId" :example="example" :mobile="mobile" :outstanding="unconfirmedOutstanding" :in-flight-ids="inFlightIds" :held-ids="heldIds" :canvas-enabled="canvasEnabled" :save-asset-enabled="true" :publish-gallery-enabled="true" :model-labels="modelLabels" :show-ai-guide="showAiGuide" :digital-human-mode="activeComposerMode === 'digital_human'" :external-top-actions="true"
      @resolved="settle" @example="useExample" @reuse="reuseJob" @extend-frame="extendFromFrame" @canvas="openAddToCanvas" @save-asset="openSaveVideoAsset" @publish-gallery="openPublishVideoGallery" @open-ai-guide="emit('openAiGuide')" @open-library="emit('openLibrary')" @cloud-refresh="cloudRefreshKey += 1" />
    <div v-if="mobile" class="vs-mobile-create">
      <span>{{ heldId ? '原任务已保留，系统正在自动同步状态' : '描述画面主体、运镜和节奏…' }}</span>
      <button ref="launcher" type="button" class="vs-primary" aria-haspopup="dialog" aria-controls="vs-composer"
        @click="composer?.open(launcher)">{{ heldId ? '查看提交' : '展开 ↑' }}</button>
    </div>
    <AddToCanvasDialog
      v-if="canvasEnabled && canvasDialogOpen"
      :open="canvasDialogOpen"
      :payload="canvasPayload"
      @close="closeCanvasDialog"
    />
    <SaveAsPersistentAssetModal
      :source="saveAssetSource"
      @close="saveAssetSource = null"
    />
    <GalleryPublishModal
      v-if="galleryPublishSource"
      :open="true"
      :source="galleryPublishSource"
      @close="galleryPublishSource = null"
    />
  </div>
</template>

<script setup lang="ts">
import { videoModeTabs } from '@/features/studio-ui/sessionCache'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useMediaQuery } from '@vueuse/core'
import Icon from '@/components/icons/Icon.vue'
import StudioCloudBadge from '@/features/studio-ui/StudioCloudBadge.vue'
import AddToCanvasDialog from '@/features/creative-canvas/AddToCanvasDialog.vue'
import SaveAsPersistentAssetModal, { type QuickSavePersistentSource } from '@/components/digital-assets/SaveAsPersistentAssetModal.vue'
import GalleryPublishModal from '@/features/gallery/GalleryPublishModal.vue'
import type { GalleryPublishSource } from '@/api/gallery'
import { isCanvasUuid } from '@/features/creative-canvas/document'
import {
  acknowledgeCanvasBatchQueueEntry,
  clearCanvasDraftHandoff,
  readStagedCanvasDraftHandoff,
} from '@/features/creative-canvas/handoff'
import type { AddToCanvasPayload } from '@/features/creative-canvas/types'
import { clearImage, pendingImage } from '@/features/video-studio/source'
import { isDigitalHumanVideoId, isDigitalHumanVideoModel, videoModelDisplayName, type VideoJob, type VideoModel } from '@/features/video-studio/api'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'
import { parseCanvasDraftQuery, stripCanvasDraftQuery, verifyCanvasDraft, type CanvasDraftState, type CanvasRouteRef } from './canvasDraft'
import { isConfirmedVideoJobStatus, selectMonotonicStatus } from './jobState'
import VideoComposer from './VideoComposer.vue'
import VideoGallery from './VideoGallery.vue'
import type { CharacterWorkbenchHandoff } from '@/features/character-cards/handoff'
import './studio.css'
import '@/styles/studio-workbench.css'

const props = withDefaults(defineProps<{ userId: number; showAiGuide?: boolean }>(), { showAiGuide: false })
const emit = defineEmits<{ openAiGuide: []; openLibrary: [] }>()
const route = useRoute()
const router = useRouter()
const desktop = useMediaQuery('(min-width: 821px)')
const mobile = computed(() => !desktop.value)
const saveAssetSource = shallowRef<QuickSavePersistentSource | null>(null)
const galleryPublishSource = shallowRef<GalleryPublishSource | null>(null)
function resolveVideoJobTitle(job: VideoJob): string {
  const shortTitle = typeof job.parameters?.title === 'string' ? job.parameters.title.trim() : ''
  if (shortTitle) return shortTitle
  return `${videoModelDisplayName(job.model, modelLabels.value)} 视频作品`
}
function formatVideoRatioHint(size?: string): string | undefined {
  if (!size) return undefined
  const m = /^(\d+)x(\d+)$/i.exec(size.trim())
  if (!m) return size.trim() || undefined
  const w = Number(m[1])
  const h = Number(m[2])
  if (!w || !h) return undefined
  const gcd = (a: number, b: number): number => (b ? gcd(b, a % b) : a)
  const d = gcd(w, h)
  return `${w / d}:${h / d}`
}
function openSaveVideoAsset(job: VideoJob) {
  if (job.status !== 'completed') return
  saveAssetSource.value = {
    source_kind: 'video_studio',
    source_id: job.id,
    title: resolveVideoJobTitle(job),
  }
}
function openPublishVideoGallery(job: VideoJob) {
  if (job.status !== 'completed') return
  const modelLabel = videoModelDisplayName(job.model, modelLabels.value)
  const isDigitalHuman = isDigitalHumanVideoId(job.model)
  const rawParams = job.parameters as Record<string, unknown> | undefined
  const rawPrompt = typeof rawParams?.prompt === 'string' ? rawParams.prompt : ''
  galleryPublishSource.value = {
    sourceType: 'video_job',
    sourceId: job.id,
    mediaType: 'video',
    defaultTitle: resolveVideoJobTitle(job),
    defaultChannel: isDigitalHuman ? 'digital_human' : 'video',
    model: modelLabel,
    ratio: formatVideoRatioHint(job.size),
    durationMs: job.actual_duration_ms || (job.seconds ? job.seconds * 1000 : undefined),
    promptPreview: rawPrompt || (typeof job.parameters?.title === 'string' && job.parameters.title.trim() ? job.parameters.title.trim() : undefined),
  }
}
const workspaceRoot = ref<HTMLElement | null>(null)
const railPocketTop = ref(0)
const pocketOffsetStyle = computed(() => ({
  '--wb-pocket-top': `${railPocketTop.value}px`,
}))
let pocketResizeObserver: ResizeObserver | null = null
function syncRailPocketTop() {
  const root = workspaceRoot.value
  if (!root || mobile.value) return
  const stageEl = root.querySelector<HTMLElement>('.vs-gallery')
  if (stageEl) {
    railPocketTop.value = Math.max(0, stageEl.offsetTop)
  }
}
const railStorageKey = 'sub2:video-studio:rail-collapsed'
const railCollapsed = ref(false)
const railTransition = ref<'idle' | 'collapsing' | 'expanding'>('idle')
let railAnimTimer: ReturnType<typeof setTimeout> | undefined
try {
  railCollapsed.value = localStorage.getItem(railStorageKey) === '1'
} catch { /* Private browsing or restricted storage. */ }
function setRailCollapsed(next: boolean) {
  if (next === railCollapsed.value) return
  if (!mobile.value) {
    syncRailPocketTop()
    gallery.value?.captureFlipRects()
    if (railAnimTimer !== undefined) clearTimeout(railAnimTimer)
    railTransition.value = next ? 'collapsing' : 'expanding'
    railAnimTimer = setTimeout(() => {
      railAnimTimer = undefined
      railTransition.value = 'idle'
    }, next ? 260 : 360)
  }
  railCollapsed.value = next
  try {
    if (next) localStorage.setItem(railStorageKey, '1')
    else localStorage.removeItem(railStorageKey)
  } catch { /* ignore storage errors */ }
  if (!mobile.value) {
    void nextTick(() => gallery.value?.playFlipLayout())
  }
}
const canvasEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.creativeCanvas))
const composer = ref<InstanceType<typeof VideoComposer> | null>(null)
const gallery = ref<InstanceType<typeof VideoGallery> | null>(null)
const launcher = ref<HTMLButtonElement>()
const canvasRoute = computed(() => parseCanvasDraftQuery(route?.query as Record<string, unknown> | undefined))
const requestedMode = computed<'standard' | 'digital_human' | null>(() => {
  const raw = Array.isArray(route?.query?.mode) ? route.query.mode[0] : route?.query?.mode
  const normalized = String(raw || '').toLowerCase().trim()
  if (normalized === 'digital_human' || normalized === 'digital-human') return 'digital_human'
  if (normalized === 'standard' || normalized === 'video') return 'standard'
  return null
})
const incoming = canvasRoute.value.present ? null : pendingImage(props.userId)
const source = shallowRef(incoming?.userId === props.userId ? incoming : null)
const example = '镜头缓慢推近，杯口的蒸汽向窗边飘，杯身的图案保持不变。'

const canvasDraft = shallowRef<CanvasDraftState>({ status: 'none' })
const lastValidCanvas = shallowRef<{ readonly canvasId: string; readonly nodeId: string } | null>(null)
const returnTarget = computed(() => {
  if (!canvasEnabled.value) return null
  if (canvasRoute.value.valid) {
    return { canvasId: canvasRoute.value.canvasId, nodeId: canvasRoute.value.nodeId }
  }
  if (heldId.value && lastValidCanvas.value) {
    return lastValidCanvas.value
  }
  return null
})
const canReturnCanvas = computed(() => Boolean(returnTarget.value))
const canvasBarHeading = computed(() => {
  const state = canvasDraft.value
  if (state.status === 'ready') {
    return `画布「${state.canvasTitle}」· ${state.draftTitle}`
  }
  if (state.status === 'verifying') return '正在核验画布分镜草稿…'
  if (state.status === 'conflict') return '画布版本已变更 · 未提交'
  if (state.status === 'source-unavailable') return '画布来源素材不可用 · 未提交'
  if (state.status === 'error' || state.status === 'invalid') return '画布草稿暂不可提交'
  if (heldId.value) return '画布分镜任务已锁定原编号'
  return '来自创作画布'
})
const canvasBarSubtext = computed(() => {
  const state = canvasDraft.value
  if (heldId.value) return '返回或刷新不会重复提交'
  if (state.status === 'ready') return state.sourceSummary || `修订号 v${state.revision}`
  if (state.status === 'verifying') return '可随时返回原画布与原节点'
  if (state.status !== 'none') return '可返回原画布查看或调整分镜'
  return ''
})
const canvasDialogOpen = ref(false)
const canvasPayload = shallowRef<AddToCanvasPayload | null>(null)
let verifyController: AbortController | undefined

// A reload between POST and its receipt must offer GET by the same ID, not a fresh paid intent.
// Scope receipts per (canvasId, nodeId) vs standalone so completing branch A never locks branch B,
// while preserving all unresolved `pending` IDs across the tab until explicitly settled.
const key = `sub2:video-studio:intents:${props.userId}`
const scopeKeyFor = (refInfo: CanvasRouteRef) =>
  refInfo.valid ? `canvas:${refInfo.canvasId}:${refInfo.nodeId}` : 'standalone'
const currentScopeKey = computed(() => scopeKeyFor(canvasRoute.value))
const heldByScope = ref<Record<string, string>>({})
const statusById = ref<Record<string, VideoJob['status']>>({})
const outstanding = ref<string[]>([])
const inFlightIds = ref<string[]>([])
const unconfirmedOutstanding = computed(() => outstanding.value.filter(id => !inFlightIds.value.includes(id)))
const isId = (value: unknown): value is string => typeof value === 'string' && /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(value)
try {
  const state = JSON.parse(sessionStorage.getItem(key) || '{}')
  if (Array.isArray(state.pending)) outstanding.value = state.pending.filter(isId)
  if (state.heldByScope && typeof state.heldByScope === 'object' && !Array.isArray(state.heldByScope)) {
    const restored: Record<string, string> = {}
    for (const [scope, val] of Object.entries(state.heldByScope as Record<string, unknown>)) {
      if (typeof scope === 'string' && isId(val)) restored[scope] = val
    }
    heldByScope.value = restored
  } else if (isId(state.held)) {
    heldByScope.value = { [currentScopeKey.value]: state.held }
  }
} catch { /* Private browsing can make session storage unavailable. */ }
const heldId = computed(() => heldByScope.value[currentScopeKey.value] || '')
const heldIds = computed(() => [...new Set(Object.values(heldByScope.value).filter(Boolean))])
const heldStatus = computed(() => (heldId.value ? statusById.value[heldId.value] : undefined))
function setScopedHeld(scope: string, id: string) {
  const next = { ...heldByScope.value }
  if (id) next[scope] = id
  else delete next[scope]
  heldByScope.value = next
}
function remember() {
  try {
    sessionStorage.setItem(key, JSON.stringify({
      held: heldId.value,
      heldByScope: heldByScope.value,
      pending: outstanding.value,
    }))
    return true
  } catch { return false }
}
// The Image Studio action starts a separate, unpaid standalone draft; any unresolved original stays queryable in `outstanding`.
if (!canvasRoute.value.present && source.value && heldByScope.value.standalone) {
  setScopedHeld('standalone', '')
  remember()
}

const cloudRefreshKey = ref(0)
const activeComposerMode = ref<'standard' | 'digital_human'>(requestedMode.value === 'digital_human' ? 'digital_human' : 'standard')
const digitalHumanModelCount = ref(0)
const reserveModeTabs = ref(videoModeTabs.read(props.userId) !== false)
const standardModelCount = ref(0)
const modelLabels = shallowRef<Record<string, string>>({})
function syncModelLabels(items: readonly VideoModel[], verified = false) {
  const next: Record<string, string> = {}
  let dh = 0
  let std = 0
  for (const item of items) {
    const label = videoModelDisplayName(item)
    if (label) next[item.id] = label
    if (isDigitalHumanVideoModel(item)) dh += 1
    else std += 1
  }
  modelLabels.value = next
  reserveModeTabs.value = false
  if (verified) videoModeTabs.write(props.userId, dh > 0)
  digitalHumanModelCount.value = dh
  standardModelCount.value = std
}
function onComposerModeChange(mode: 'standard' | 'digital_human') {
  activeComposerMode.value = mode
}
function selectWorkspaceMode(mode: 'standard' | 'digital_human') {
  composer.value?.setComposerMode?.(mode)
  activeComposerMode.value = mode
}
function navigateTo(target: string) {
  void router?.push?.(target)
}

function closeCanvasDialog() {
  canvasDialogOpen.value = false
  canvasPayload.value = null
}

function openAddToCanvas(job: VideoJob) {
  if (!canvasEnabled.value || job.status !== 'completed' || !isCanvasUuid(job.id)) return
  canvasPayload.value = {
    kind: 'video',
    videoId: job.id,
    title: resolveVideoJobTitle(job),
  }
  canvasDialogOpen.value = true
}

async function syncCanvasDraft() {
  verifyController?.abort()
  verifyController = undefined

  const refInfo = canvasRoute.value
  if (!refInfo.present) {
    if (canvasDraft.value.status !== 'none') {
      canvasDraft.value = { status: 'none' }
      if (!heldId.value) lastValidCanvas.value = null
    }
    return
  }

  if (!refInfo.valid) {
    clearImage()
    source.value = null
    canvasDraft.value = {
      status: 'invalid',
      canvasId: refInfo.canvasId,
      nodeId: refInfo.nodeId,
      message: '画布草稿链接参数无效或不完整，未载入画布草稿。',
      retryable: false,
    }
    if (!heldId.value) lastValidCanvas.value = null
    return
  }

  const scope = scopeKeyFor(refInfo)
  const existingScopedHeld = heldByScope.value[scope] || ''
  // If user freshly entered this node from Creative Canvas (`staged` present) and the previous attempt
  // on this node already settled (not in `outstanding`), unlock the form so a new take (v2+) can be created.
  // An unresolved (`outstanding`) attempt ALWAYS stays locked & query-only across reloads and re-entries.
  if (
    existingScopedHeld &&
    !outstanding.value.includes(existingScopedHeld) &&
    readStagedCanvasDraftHandoff(props.userId, refInfo.canvasId, refInfo.nodeId)
  ) {
    setScopedHeld(scope, '')
    remember()
  }

  canvasDraft.value = { status: 'verifying', canvasId: refInfo.canvasId, nodeId: refInfo.nodeId }
  source.value = null
  const controller = new AbortController()
  verifyController = controller

  try {
    const result = await verifyCanvasDraft({
      userId: props.userId,
      canvasId: refInfo.canvasId,
      nodeId: refInfo.nodeId,
      canvasEnabled: canvasEnabled.value,
      signal: controller.signal,
      heldId: heldByScope.value[scope] || undefined,
    })
    if (controller.signal.aborted) return
    canvasDraft.value = result.state
    source.value = result.source
    if (result.state.status === 'ready') {
      lastValidCanvas.value = { canvasId: result.state.canvasId, nodeId: result.state.nodeId }
      acknowledgeCanvasBatchQueueEntry(props.userId, result.state.canvasId, result.state.nodeId)
      if (mobile.value && !heldId.value) composer.value?.open(launcher.value)
      else if (railCollapsed.value) setRailCollapsed(false)
    } else if (!heldId.value) {
      lastValidCanvas.value = null
    }
  } catch {
    if (controller.signal.aborted) return
    canvasDraft.value = {
      status: 'error',
      canvasId: refInfo.canvasId,
      nodeId: refInfo.nodeId,
      message: '无法验证画布草稿，请重试；未允许以空白草稿提交。',
      retryable: true,
    }
  } finally {
    if (verifyController === controller) verifyController = undefined
  }
}

function clearCanvasDraft() {
  verifyController?.abort()
  verifyController = undefined
  clearCanvasDraftHandoff(props.userId)
  clearImage()
  source.value = null
  canvasDraft.value = { status: 'none' }
  if (!heldId.value) lastValidCanvas.value = null
  if (route && router && canvasRoute.value.present) {
    void router.replace({
      name: 'VideoStudio',
      query: stripCanvasDraftQuery(route.query as Record<string, unknown>) as Record<string, string>,
    })
  }
}

function handleCanvasConflict(message: string) {
  if (canvasDraft.value.status === 'ready') {
    canvasDraft.value = {
      status: 'conflict',
      canvasId: canvasDraft.value.canvasId,
      nodeId: canvasDraft.value.nodeId,
      message,
      retryable: false,
    }
  }
}

function returnToCanvas() {
  if (!canvasEnabled.value || !router) return
  const target = returnTarget.value
  if (!target) return
  clearCanvasDraftHandoff(props.userId)
  clearImage()
  void router.push({ name: 'CreativeCanvas', query: { board: target.canvasId, node: target.nodeId } })
}

function reserve(id: string, pendingJob?: VideoJob) {
  const scope = currentScopeKey.value
  const previousHeld = { ...heldByScope.value }
  const previousOutstanding = outstanding.value
  const nextStatus = { ...statusById.value }
  delete nextStatus[id]
  statusById.value = nextStatus
  setScopedHeld(scope, id)
  outstanding.value = [id, ...previousOutstanding.filter(item => item !== id)]
  if (!remember()) {
    heldByScope.value = previousHeld
    outstanding.value = previousOutstanding
    throw new Error('无法保存原任务号。请允许此站点使用标签页存储后再试；未提交视频。')
  }
  inFlightIds.value = [id, ...inFlightIds.value.filter(item => item !== id)]
  if (pendingJob) gallery.value?.stageLocal(pendingJob)
}
function clearInFlight(id: string) {
  if (inFlightIds.value.includes(id)) {
    inFlightIds.value = inFlightIds.value.filter(item => item !== id)
  }
}
function resolve(id: string) {
  outstanding.value = outstanding.value.filter(item => item !== id)
  remember()
}
function release(id: string) {
  clearInFlight(id)
  gallery.value?.discardLocal(id)
  const next = { ...heldByScope.value }
  for (const [scope, val] of Object.entries(next)) {
    if (val === id) delete next[scope]
  }
  heldByScope.value = next
  resolve(id)
}
function markUnconfirmed(id: string) {
  clearInFlight(id)
  if (outstanding.value.includes(id)) {
    gallery.value?.markLocalUncertain(id)
  }
}
function settle(job: VideoJob) {
  const nextStatus = selectMonotonicStatus(statusById.value[job.id], job.status)
  statusById.value = { ...statusById.value, [job.id]: nextStatus }
  if (isConfirmedVideoJobStatus(nextStatus)) resolve(job.id)
}
function accept(job: VideoJob) {
  clearInFlight(job.id)
  if (canvasDraft.value.status === 'ready') {
    lastValidCanvas.value = { canvasId: canvasDraft.value.canvasId, nodeId: canvasDraft.value.canvasId ? canvasDraft.value.nodeId : '' }
    clearCanvasDraftHandoff(props.userId)
  }
  const effective = gallery.value?.adopt(job) ?? job
  settle(effective)
  composer.value?.close()
}
function newDraft() {
  setScopedHeld(currentScopeKey.value, '')
  lastValidCanvas.value = null
  remember()
}
function nextCanvasTake() {
  if (heldId.value && outstanding.value.includes(heldId.value)) return
  setScopedHeld(currentScopeKey.value, '')
  remember()
  void syncCanvasDraft()
}
function lookup(id: string) {
  composer.value?.close()
  gallery.value?.lookup(id)
}
function useExample(opener: HTMLElement) {
  if (!mobile.value && railCollapsed.value) setRailCollapsed(false)
  composer.value?.useExample(opener)
}
function reuseJob(job: VideoJob, opener?: HTMLElement) {
  if (!mobile.value && railCollapsed.value) setRailCollapsed(false)
  composer.value?.reuse(job, opener)
}
function extendFromFrame(job: VideoJob, file: File, label: string, opener?: HTMLElement) {
  if (!mobile.value && railCollapsed.value) setRailCollapsed(false)
  void composer.value?.continueFromFrame(job, file, label, opener)
}
function applyLibraryPrompt(text: string, force = false): boolean {
  if (!mobile.value && railCollapsed.value) setRailCollapsed(false)
  return Boolean(composer.value?.applyLibraryPrompt(text, force))
}

async function applyCharacterHandoff(handoff: CharacterWorkbenchHandoff) {
  if (!mobile.value && railCollapsed.value) setRailCollapsed(false)
  await composer.value?.applyCharacterHandoff(handoff)
}

defineExpose({ applyLibraryPrompt, applyCharacterHandoff })

watch(
  [() => canvasRoute.value.present, () => canvasRoute.value.canvasId, () => canvasRoute.value.nodeId, canvasEnabled],
  ([, , , enabled]) => {
    if (!enabled) closeCanvasDialog()
    void syncCanvasDraft()
  },
  { immediate: true },
)
watch(
  [digitalHumanModelCount, reserveModeTabs, canReturnCanvas, mobile],
  () => {
    void nextTick(syncRailPocketTop)
  },
)
onMounted(() => {
  void nextTick(syncRailPocketTop)
  if (typeof ResizeObserver !== 'undefined' && workspaceRoot.value) {
    pocketResizeObserver = new ResizeObserver(() => {
      syncRailPocketTop()
    })
    pocketResizeObserver.observe(workspaceRoot.value)
  }
  if (mobile.value && source.value && !heldId.value) composer.value?.open(launcher.value)
  else if (!mobile.value && source.value && railCollapsed.value) setRailCollapsed(false)
})
onBeforeUnmount(() => {
  pocketResizeObserver?.disconnect()
  pocketResizeObserver = null
  if (railAnimTimer !== undefined) clearTimeout(railAnimTimer)
  verifyController?.abort()
  verifyController = undefined
  closeCanvasDialog()
})
</script>
