<template>
  <section class="vs-gallery wb-gallery" aria-labelledby="vs-gallery-title">
    <div v-if="outstanding.length" class="vs-notice vs-outstanding" aria-live="polite">
      <strong>尚未确认的提交 · 请勿重发</strong><p>原任务号已保留。查询只读取状态，不会再次生成。</p>
      <div v-for="id in outstanding" :key="id" class="vs-lookup-row"><code>{{ id }}</code><button type="button" class="vs-button" :disabled="checking && tracked === id" @click="lookup(id)">查询原任务</button></div>
    </div>
    <div
      v-if="showFollowDock"
      ref="trackingPanel"
      class="vs-follow"
      :data-state="followState"
      tabindex="-1"
      aria-live="polite"
    >
      <span class="vs-follow-dot" aria-hidden="true" />
      <div class="vs-follow-body" role="status" @click="scrollToTrackedCard">
        <div class="vs-follow-head">
          <strong>{{ followHeading }}</strong>
          <span v-if="followSubtitle"> · {{ followSubtitle }}</span>
        </div>
        <p v-if="checkError" class="vs-error">{{ checkError }}</p>
        <p v-else-if="followFocusJob?.phase === 'delivery_delayed' && followFocusJob.message" class="vs-billing">{{ followFocusJob.message }}</p>
        <p v-else-if="followCaption" class="vs-follow-caption" :title="followFocusJob?.id || tracked">{{ followCaption }}</p>
      </div>
      <div class="vs-follow-actions">
        <button
          v-if="showFollowRetry"
          type="button"
          class="vs-text"
          :disabled="checking"
          @click="retryTrackingNow"
        >{{ checking ? '同步中…' : '立即重试' }}</button>
        <button type="button" class="vs-icon" aria-label="关闭任务跟踪" @click="dismissFollowDock"><Icon name="x" size="xs" aria-hidden="true" /></button>
      </div>
    </div>
    <VideoDelivery ref="delivery" :mobile="mobile" :cache="posterCache" :durations="measuredDurations" :jobs="visibleJobs" :model-labels="modelLabels" :canvas-enabled="canvasEnabled" :save-asset-enabled="saveAssetEnabled" :publish-gallery-enabled="publishGalleryEnabled" @expired="markExpired" @focus-card="focusCard" @reuse="(job, opener) => emit('reuse', job, opener)" @extend-frame="(job, file, label, opener) => emit('extendFrame', job, file, label, opener)" @canvas="job => emit('canvas', job)" @save-asset="job => emit('saveAsset', job)" @publish-gallery="job => emit('publishGallery', job)" />
    <div class="vs-gallery-head wb-gallery-head">
      <div class="vs-title-line wb-gallery-title">
        <h2 id="vs-gallery-title" ref="galleryHeading" tabindex="-1">{{ digitalHumanMode && onlyDigitalHuman ? '数字人作品' : '我的视频' }}</h2>
        <span v-if="visibleJobs.length" class="vs-count wb-gallery-count">已加载 {{ visibleJobs.length }} 条</span>
      </div>
      <div class="vs-gallery-scope-strip">
        <div v-if="digitalHumanMode" class="wb-filter-strip" role="group" aria-label="数字人作品范围">
          <button type="button" :aria-pressed="onlyDigitalHuman" @click="onlyDigitalHuman = true">仅看数字人</button>
          <button type="button" :aria-pressed="!onlyDigitalHuman" @click="onlyDigitalHuman = false">全部视频</button>
        </div>
        <div class="vs-filters wb-filter-strip" role="group" aria-label="筛选视频作品">
          <button v-for="option in filters" :key="option.value" type="button" :aria-pressed="filter === option.value" @click="selectFilter(option.value)">{{ option.label }}</button>
        </div>
      </div>
      <button class="vs-button vs-refresh wb-header-pill" type="button" title="仅读取本地索引，不拉取媒体" :disabled="listing" @click="refreshAll"><Icon name="refresh" size="xs" aria-hidden="true" />刷新索引</button>
      <template v-if="!externalTopActions">
        <StudioCloudBadge :user-id="userId" :refresh-key="cloudRefreshKey" />
        <button class="vs-button vs-ai-guide-btn" type="button" data-test="video-open-library-btn" title="打开爆款广告原片库寻找分镜与运镜灵感" @click="emit('openLibrary')">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M12 3l1.9 5.3L19.2 10.2l-5.3 1.9L12 17.4l-1.9-5.3-5.3-1.9 5.3-1.9L12 3z" />
          </svg>
          找灵感
        </button>
        <button v-if="showAiGuide" class="vs-button vs-ai-guide-btn" type="button" aria-haspopup="dialog" title="查看 API 接入指南，让你的 AI 直接调用生视频" @click="emit('openAiGuide')"><Icon name="book" size="sm" aria-hidden="true" />接入 AI</button>
      </template>
    </div>
    <div v-if="listError" class="vs-notice" role="alert">无法读取视频列表。已显示的记录不会被清空。
      <button class="vs-text" type="button" :disabled="listing" @click="load(retryMore)">重新读取</button></div>
    <div v-if="listing && !visibleJobs.length" role="status">
      <span class="sr-only">正在读取视频记录…</span>
      <div class="vs-cards wb-skel-grid" aria-hidden="true">
        <div v-for="n in 6" :key="n" class="wb-skel-card">
          <span class="wb-skel wb-skel-cover" />
          <span class="wb-skel wb-skel-line" /><span class="wb-skel wb-skel-line" />
        </div>
      </div>
    </div>
    <div v-else-if="filter === 'expired' && !visibleJobs.length && !listError" class="vs-filter-empty" role="status">
      <p>暂无已过期记录。成片超过保留期后会移入此处。</p>
      <button type="button" class="vs-text" @click="selectFilter('all')">返回可用视频</button>
    </div>
    <div v-else-if="filter === 'all' && !visibleJobs.length && !listError" class="vs-empty">
      <svg class="vs-film" width="96" height="64" viewBox="0 0 96 64" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true">
        <rect x="5" y="8" width="86" height="48" rx="7"/><path d="M6 19h84M6 45h84M23 19v26m50-26v26"/>
        <path stroke-linecap="round" stroke-width="2.8" d="M14 14h4m9 0h4m9 0h4m9 0h4m9 0h4m9 0h4M14 50h4m9 0h4m9 0h4m9 0h4m9 0h4m9 0h4"/>
        <path stroke-linejoin="round" d="m44 25 11 7-11 7z"/>
      </svg>
      <h3>还没有视频作品</h3><p>从一段镜头描述开始，也可以带入图片。</p>
      <div class="vs-example"><p>“{{ example }}”</p><button type="button" class="vs-text" @click="emit('example', $event.currentTarget as HTMLElement)">使用示例描述 <Icon name="arrowRight" size="xs" aria-hidden="true" /></button></div>
      <p class="vs-hint mt-2">已过期成片不占默认列表，可在<button type="button" class="vs-text" @click="selectFilter('expired')">已过期</button>中查看历史参数。</p>
    </div>
    <ul v-else-if="visibleJobs.length" ref="cards" class="vs-cards">
      <li v-for="job in visibleJobs" :key="job.id" :id="`vs-job-${job.id}`" tabindex="-1" :aria-label="`${modelLabel(job.model)}，${jobStatusLabel(job)}`" class="vs-card" :class="{ 'is-tracked': tracked === job.id, 'is-failed': job.status === 'failed' }">
        <button type="button" class="vs-card-stage" :class="stageClass(job.size)" :aria-label="job.status === 'completed' ? '加载播放' : `查看 ${modelLabel(job.model)} 作品详情`" @click="delivery?.open(job, job.status === 'completed' ? 'play' : 'details', $event.currentTarget as HTMLElement)">
          <VideoPoster :job="job" :cache="posterCache" :revision="posterRevision" />
          <span class="vs-stage-top"><span class="vs-status" :data-state="jobStatusState(job)"><i aria-hidden="true"></i>{{ jobStatusLabel(job) }}</span></span>
          <span v-if="job.status === 'completed'" class="vs-stage-play" aria-hidden="true"><Icon name="play" size="sm" /></span>
          <span class="vs-stage-bottom"><span v-if="durationBadge(job)">{{ durationBadge(job) }}</span><span>{{ aspectLabel(job.size) }}</span></span>
        </button>
        <div class="vs-card-body" @click="delivery?.open(job, 'details', ($event.currentTarget as HTMLElement).querySelector('.vs-details-button') as HTMLElement)">
          <div class="vs-card-head">
            <h3 :title="jobHeadingTitle(job)">
              <span class="vs-model-mark" aria-hidden="true">{{ modelLabel(job.model).slice(0, 1) }}</span>
              <span class="vs-card-title-text">{{ jobHeadingTitle(job) }}</span>
            </h3>
            <time :datetime="String(job.created_at)">{{ shortDate(job.created_at) }}</time>
            <div class="vs-card-actions">
              <button v-if="canvasEnabled && job.status === 'completed'" type="button" class="vs-icon vs-canvas-button" aria-label="加入画布" title="加入画布" @click.stop="emit('canvas', job)"><Icon name="grid" size="xs" aria-hidden="true" /></button>
              <button v-if="saveAssetEnabled && job.status === 'completed'" type="button" class="vs-icon vs-save-asset-button" aria-label="存为长期资产" title="存为长期资产" @click.stop="emit('saveAsset', job)"><Icon name="inbox" size="xs" aria-hidden="true" /></button>
              <button v-if="publishGalleryEnabled && job.status === 'completed'" type="button" class="vs-icon vs-publish-gallery-button" aria-label="发布到画廊" title="发布到画廊" @click.stop="emit('publishGallery', job)">
                <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8" />
                  <polyline points="16 6 12 2 8 6" />
                  <line x1="12" y1="2" x2="12" y2="15" />
                </svg>
              </button>
              <button v-if="job.status === 'completed'" type="button" class="vs-icon" aria-label="下载" title="下载" @click.stop="delivery?.open(job, 'download', $event.currentTarget as HTMLElement)"><Icon name="download" size="xs" aria-hidden="true" /></button>
              <button type="button" class="vs-icon vs-details-button" aria-label="详情" title="详情" @click.stop="delivery?.open(job, 'details', $event.currentTarget as HTMLElement)"><Icon name="infoCircle" size="xs" aria-hidden="true" /></button>
              <button v-if="(job.status === 'uncertain' || isDeliveryDelayedJob(job)) && !isLocalInFlight(job.id)" type="button" class="vs-text vs-query-button" :disabled="checking && tracked === job.id" @click.stop="lookup(job.id)">核对原任务</button>
              <span v-else-if="['submitting', 'queued', 'running'].includes(job.status) && !isLocalInFlight(job.id)" class="vs-sync-tag" title="系统正在后台自动同步进度，无需手动刷新"><i aria-hidden="true" />自动同步</span>
              <span v-else-if="isLocalInFlight(job.id)" class="vs-inflight-tag">等待确认</span>
            </div>
          </div>
          <p v-if="jobCardSummary(job)" class="vs-card-summary">{{ jobCardSummary(job) }}</p>
          <div v-if="job.parameters?.material_mode === 'references' || job.billing_review || isDeliveryDelayedJob(job)" class="vs-card-flags">
            <span v-if="job.parameters?.material_mode === 'references'">{{ referenceFlag(job) }}</span><span v-if="isDeliveryDelayedJob(job)" class="vs-billing-tag">费用冻结未扣</span><span v-if="job.billing_review" class="vs-billing-tag">账务待核对</span>
          </div>
        </div>
      </li>
    </ul>
    <p v-else-if="!listError" class="vs-filter-empty">已加载的记录中没有这种状态。<button type="button" class="vs-text" @click="selectFilter('all')">显示全部</button></p>
    <div v-if="cursor" class="vs-more"><button type="button" class="vs-button" :disabled="listing" @click="load(true)">{{ listing ? '正在读取…' : '加载更多记录' }}</button></div>
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import StudioCloudBadge from '@/features/studio-ui/StudioCloudBadge.vue'
import { studioSessionGeneration, videoGallerySnapshot } from '@/features/studio-ui/sessionCache'
import { isDigitalHumanVideoId, videoModelDisplayName, videoStudio, type VideoJob } from '@/features/video-studio/api'
import VideoDelivery from './VideoDelivery.vue'
import VideoPoster from './VideoPoster.vue'
import { useGalleryLayout } from './galleryLayout'
import { isConfirmedVideoJobStatus, mergeVideoJob } from './jobState'
import { createWorkspaceDurationStore, formatVideoDuration, measuredDurationMs } from './mediaDuration'
import { createVideoPosterCache } from './posterCache'

const props = withDefaults(defineProps<{
  userId?: number
  outstanding: string[]
  inFlightIds?: readonly string[]
  heldIds?: readonly string[]
  example: string
  mobile: boolean
  canvasEnabled?: boolean
  saveAssetEnabled?: boolean
  publishGalleryEnabled?: boolean
  modelLabels?: Readonly<Record<string, string>>
  showAiGuide?: boolean
  digitalHumanMode?: boolean
  externalTopActions?: boolean
}>(), {
  userId: undefined,
  inFlightIds: () => [],
  heldIds: () => [],
  canvasEnabled: false,
  saveAssetEnabled: false,
  publishGalleryEnabled: false,
  modelLabels: () => ({}),
  showAiGuide: false,
  digitalHumanMode: false,
  externalTopActions: false,
})
const cloudRefreshKey = ref(0)
const onlyDigitalHuman = ref(props.digitalHumanMode)
watch(() => props.digitalHumanMode, next => {
  onlyDigitalHuman.value = Boolean(next)
})
function refreshAll() {
  cloudRefreshKey.value += 1
  emit('cloudRefresh')
  void load()
}
const emit = defineEmits<{ resolved: [job: VideoJob]; example: [opener: HTMLElement]; reuse: [job: VideoJob, opener?: HTMLElement]; extendFrame: [job: VideoJob, file: File, label: string, opener?: HTMLElement]; canvas: [job: VideoJob]; saveAsset: [job: VideoJob]; publishGallery: [job: VideoJob]; openAiGuide: []; openLibrary: []; cloudRefresh: [] }>()
const states: Record<VideoJob['status'], string> = { submitting: '提交中', queued: '排队中', running: '生成中', completed: '已完成', failed: '生成失败', uncertain: '状态待核实', expired: '已过期' }
const isDeliveryDelayedJob = (job: VideoJob) => job.status !== 'completed' && job.status !== 'failed' && job.phase === 'delivery_delayed'
function jobStatusState(job: VideoJob): VideoJob['status'] {
  return isDeliveryDelayedJob(job) ? 'uncertain' : job.status
}
function jobStatusLabel(job: VideoJob): string {
  if (isDeliveryDelayedJob(job)) return '归档延迟'
  if (job.status === 'running' && (job.phase === 'archiving' || job.phase === 'archived')) return '正在归档'
  return states[job.status]
}
const modelLabel = (id: string) => videoModelDisplayName(id, props.modelLabels)
const measuredDurations = createWorkspaceDurationStore()
function durationBadge(job: VideoJob) {
  return formatVideoDuration(measuredDurationMs(job, measuredDurations.get(job.id)))
}
function referenceFlag(job: VideoJob) {
  const params = job.parameters
  if (!params || params.material_mode !== 'references') return ''
  const count = params.reference_count
  const kinds = params.reference_kinds
  if (Array.isArray(kinds) && kinds.length === count && count > 0 && kinds.every(k => k === 'image')) {
    return `${count} 张参考图`
  }
  return `${count} 个参考素材`
}
function shortDate(value: VideoJob['created_at']) {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '时间未知'
  const year = date.getFullYear() === new Date().getFullYear() ? '' : `${date.getFullYear()}-`
  const pad = (part: number) => String(part).padStart(2, '0')
  return `${year}${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}
function aspectRatio(size: string) {
  const dimensions = /^(\d+)x(\d+)$/i.exec(size)
  if (dimensions) return Number(dimensions[1]) / Number(dimensions[2])
  const ratio = /^(\d+(?:\.\d+)?):(\d+(?:\.\d+)?)$/.exec(size)
  return ratio ? Number(ratio[1]) / Number(ratio[2]) : 0
}
function aspectLabel(size: string) {
  if (!size) return '未指定'
  const dimensions = /^(\d+)x(\d+)$/i.exec(size)
  if (!dimensions) return size
  let [width, height] = [Number(dimensions[1]), Number(dimensions[2])]
  if (!width || !height) return size.replace('x', ' × ')
  const gcd = (a: number, b: number): number => b ? gcd(b, a % b) : a
  const divisor = gcd(width, height)
  width /= divisor; height /= divisor
  return `${width}:${height}`
}
function stageClass(size: string) {
  const ratio = aspectRatio(size)
  if (ratio && ratio < .85) return 'is-portrait'
  if (ratio && ratio < 1.2) return 'is-square'
  return 'is-landscape'
}
const initialSession = studioSessionGeneration()
const initialSnapshot = videoGallerySnapshot.read(props.userId)
const jobs = shallowRef<VideoJob[]>(initialSnapshot?.scope === 'current' ? [...initialSnapshot.jobs] : [])
const posterCache = createVideoPosterCache()
const posterRevision = ref(0)
const cursor = ref(initialSnapshot?.scope === 'current' ? initialSnapshot.cursor : '')
const listing = ref(false)
const listError = ref(false)
const retryMore = ref(false)
type Filter = 'all' | 'active' | 'completed' | 'issue' | 'expired'
const filters: { value: Filter; label: string }[] = [
  { value: 'all', label: '全部' },
  { value: 'active', label: '进行中' },
  { value: 'completed', label: '已完成' },
  { value: 'issue', label: '失败' },
  { value: 'expired', label: '已过期' },
]
const filter = ref<Filter>('all')
const listScope = computed<'current' | 'expired'>(() => (filter.value === 'expired' ? 'expired' : 'current'))
function jobShortTitle(job: VideoJob): string {
  return typeof job.parameters?.title === 'string' ? job.parameters.title.trim() : ''
}
function jobHeadingTitle(job: VideoJob): string {
  return jobShortTitle(job) || modelLabel(job.model)
}
function jobCardSummary(job: VideoJob): string {
  const parts: string[] = []
  if (jobShortTitle(job)) {
    parts.push(modelLabel(job.model))
  }
  if (isDigitalHumanVideoId(job.model)) {
    parts.push(job.parameters?.input_kind === 'image' ? '数字人单图口播' : '数字人底片口播')
  } else if (job.parameters?.material_mode === 'first_last_frame') {
    parts.push('首尾帧过渡')
  } else if (job.parameters?.material_mode === 'first_frame') {
    parts.push('首帧驱动')
  } else if (job.parameters?.material_mode === 'references') {
    parts.push('多参考一致')
  } else {
    parts.push('文生视频')
  }
  if (job.size) parts.push(aspectLabel(job.size))
  return parts.join(' · ')
}
const visibleJobs = computed(() => jobs.value.filter(job => {
  if (props.digitalHumanMode && onlyDigitalHuman.value && !isDigitalHumanVideoId(job.model)) return false
  if (filter.value === 'expired') return job.status === 'expired'
  if (filter.value === 'active') return ['submitting', 'queued', 'running'].includes(job.status)
  if (filter.value === 'completed') return job.status === 'completed'
  if (filter.value === 'issue') return ['failed', 'uncertain'].includes(job.status)
  return job.status !== 'expired'
}))
const cards = ref<HTMLElement>()
const { relayoutNow } = useGalleryLayout(cards, visibleJobs)
let flipCleanup: (() => void) | null = null
let pendingFlipSnapshot: Map<string, DOMRect> | null = null

function captureFlipRects() {
  const el = cards.value
  if (!el) { pendingFlipSnapshot = null; return }
  const snapshot = new Map<string, DOMRect>()
  el.querySelectorAll<HTMLElement>('.vs-card[id]').forEach(card => {
    snapshot.set(card.id, card.getBoundingClientRect())
  })
  pendingFlipSnapshot = snapshot.size ? snapshot : null
}

function playFlipLayout() {
  const el = cards.value
  const snapshot = pendingFlipSnapshot
  pendingFlipSnapshot = null
  if (!el) return
  relayoutNow()
  if (!snapshot || window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) return

  flipCleanup?.()
  const animated: HTMLElement[] = []
  el.querySelectorAll<HTMLElement>('.vs-card[id]').forEach(card => {
    const prev = snapshot.get(card.id)
    if (!prev || prev.width <= 0 || prev.height <= 0) return
    const next = card.getBoundingClientRect()
    if (next.width <= 0 || next.height <= 0) return
    const dx = prev.left - next.left
    const dy = prev.top - next.top
    const sx = prev.width / next.width
    const sy = prev.height / next.height
    if (Math.abs(dx) < 0.5 && Math.abs(dy) < 0.5 && Math.abs(sx - 1) < 0.005 && Math.abs(sy - 1) < 0.005) return
    card.style.transition = 'none'
    card.style.transformOrigin = 'top left'
    card.style.willChange = 'transform'
    card.style.transform = `translate3d(${dx}px, ${dy}px, 0) scale(${sx}, ${sy})`
    animated.push(card)
  })
  if (!animated.length) return
  void el.offsetHeight

  let timer: ReturnType<typeof setTimeout> | undefined
  const clearStyles = () => {
    if (timer !== undefined) { clearTimeout(timer); timer = undefined }
    for (const card of animated) {
      card.style.transition = ''
      card.style.transform = ''
      card.style.transformOrigin = ''
      card.style.willChange = ''
    }
    flipCleanup = null
  }
  const frame = requestAnimationFrame(() => {
    for (const card of animated) {
      card.style.transition = 'transform 380ms cubic-bezier(0.22, 1, 0.36, 1)'
      card.style.transform = ''
    }
    timer = setTimeout(clearStyles, 420)
  })
  flipCleanup = () => {
    cancelAnimationFrame(frame)
    clearStyles()
  }
}
const POLL_BASE_MS = 5000
const POLL_DELAYED_MS = 12000
const POLL_MAX_BACKOFF_MS = 30000
const POLL_BATCH_LIMIT = 6
const POLL_CONCURRENCY = 2
const FOLLOW_AUTOCLOSE_MS = 6000

const tracked = ref('')
const trackedJob = computed(() => jobs.value.find(j => j.id === tracked.value))
const followDismissed = ref(false)
const checking = ref(false)
const checkError = ref('')
const checkErrorIsFatal = ref(false)
const galleryHeading = ref<HTMLElement>()
const trackingPanel = ref<HTMLElement>()
const delivery = ref<InstanceType<typeof VideoDelivery>>()
const lifetime = new AbortController()
let scopeController = new AbortController()
let loadSeq = 0
let lookupController: AbortController | undefined
let timer: ReturnType<typeof setTimeout> | undefined
let autoCloseTimer: ReturnType<typeof setTimeout> | undefined
let consecutivePollErrors = 0
const localPendingIds = ref<string[]>([])
const hasLocalPending = (id: string) => localPendingIds.value.includes(id)
const addLocalPending = (id: string) => {
  if (!localPendingIds.value.includes(id)) localPendingIds.value = [id, ...localPendingIds.value]
}
const removeLocalPending = (id: string) => {
  if (localPendingIds.value.includes(id)) localPendingIds.value = localPendingIds.value.filter(item => item !== id)
}
const isLocalInFlight = (id: string) => props.inFlightIds.includes(id) && hasLocalPending(id)
const isRegularPending = (j: VideoJob) => ['submitting', 'queued', 'running'].includes(j.status) && !isDeliveryDelayedJob(j)
const shouldAutoPoll = (j: VideoJob) => !isLocalInFlight(j.id) && (isRegularPending(j) || isDeliveryDelayedJob(j))
const activeJobs = computed(() => jobs.value.filter(shouldAutoPoll))
const followFocusJob = computed(() => trackedJob.value || activeJobs.value[0])
const showFollowDock = computed(() => !followDismissed.value && (Boolean(tracked.value) || activeJobs.value.length > 0))
const followState = computed<VideoJob['status']>(() => {
  if (activeJobs.value.length > 1) return 'running'
  if (followFocusJob.value) return jobStatusState(followFocusJob.value)
  return tracked.value ? 'uncertain' : 'running'
})
const followHeading = computed(() => {
  if (activeJobs.value.length > 1) return `${activeJobs.value.length} 个视频生成中`
  if (followFocusJob.value) return jobStatusLabel(followFocusJob.value)
  return '原任务'
})
const followSubtitle = computed(() => {
  if (activeJobs.value.length > 1) return '自动同步中'
  const focus = followFocusJob.value
  if (!focus) return '核对提交结果'
  if (shouldAutoPoll(focus)) return '自动同步中'
  return modelLabel(focus.model)
})
const followCaption = computed(() => {
  const focus = followFocusJob.value
  if (!focus) return tracked.value
  if (activeJobs.value.length > 1) return `正在后台同步 ${modelLabel(focus.model)} 等任务，无需手动刷新`
  if (shouldAutoPoll(focus)) return `${modelLabel(focus.model)} · 完成后将自动展示`
  if (focus.status === 'completed') return '视频已生成，点击可定位至作品卡片'
  return focus.id
})
const showFollowRetry = computed(() => Boolean(checkError.value) || (Boolean(tracked.value) && (!trackedJob.value || trackedJob.value.status === 'uncertain')))
const changes = new Map<string, number>()
let revision = 0
function persistSnapshot() {
  if (listScope.value !== 'current' || initialSession !== studioSessionGeneration()) return
  const persisted = jobs.value.filter(j => !hasLocalPending(j.id))
  videoGallerySnapshot.write(props.userId, { scope: 'current', jobs: persisted, cursor: cursor.value })
}
function put(job: VideoJob) {
  if (job.status !== 'completed' || !job.has_poster) posterCache.invalidate(job.id)
  changes.set(job.id, ++revision)
  jobs.value = jobs.value.some(j => j.id === job.id) ? jobs.value.map(j => j.id === job.id ? job : j) : [job, ...jobs.value]
  persistSnapshot()
}
function selectFilter(next: Filter) {
  const prevScope = listScope.value
  filter.value = next
  const nextScope = listScope.value
  if (nextScope !== prevScope) {
    scopeController.abort()
    scopeController = new AbortController()
    loadSeq += 1
    listing.value = false
    listError.value = false
    cursor.value = ''
    jobs.value = nextScope === 'current' ? jobs.value.filter(j => hasLocalPending(j.id)) : []
    void load(false)
  }
}
function stageLocal(job: VideoJob) {
  if (jobs.value.some(j => j.id === job.id)) return
  addLocalPending(job.id)
  if (listScope.value !== 'current') {
    selectFilter('all')
  } else {
    filter.value = 'all'
  }
  put(job)
}
function markLocalUncertain(id: string) {
  if (!hasLocalPending(id)) return
  const current = jobs.value.find(j => j.id === id)
  if (current) put({ ...current, status: 'uncertain' })
}
function discardLocal(id: string) {
  if (!hasLocalPending(id)) return
  removeLocalPending(id)
  jobs.value = jobs.value.filter(j => j.id !== id)
}
function reconcilePoster(merged: VideoJob, incoming: VideoJob, existing?: VideoJob): VideoJob {
  if (merged.status !== 'completed') {
    // A filtered-out card has no watcher to revoke its shared frame.
    posterCache.invalidate(merged.id)
    return merged
  }
  if (incoming.status !== 'completed') return merged

  const now = Date.now()
  const invalid = [incoming.poster_expires_at, incoming.expires_at].find(value =>
    value !== undefined && !(Date.parse(value) > now))
  if (invalid !== undefined) {
    posterCache.invalidate(merged.id)
    return { ...merged, poster_expires_at: invalid }
  }

  // Missing Redis size information cannot extend the last verified deadline.
  const cached = Boolean(posterCache.url(merged.id))
  if (!cached && !merged.has_poster) return merged
  let expiry = incoming.poster_expires_at ?? existing?.poster_expires_at
  for (const bound of [incoming.expires_at, !incoming.has_poster && existing?.poster_expires_at]) {
    if (bound && (!expiry || Date.parse(bound) < Date.parse(expiry))) expiry = bound
  }
  if (cached && expiry !== existing?.poster_expires_at) posterCache.updateExpiry(merged.id, expiry)
  return { ...merged, has_poster: true, poster_expires_at: expiry }
}

async function load(more = false) {
  if (listing.value && more) return
  if (lifetime.signal.aborted) return
  const scope = listScope.value
  const controller = scopeController
  const seq = ++loadSeq
  const start = revision
  listing.value = true; listError.value = false
  try {
    const page = await videoStudio.list(more ? cursor.value : undefined, controller.signal, scope, 'wallet')
    if (controller.signal.aborted || lifetime.signal.aborted || seq !== loadSeq) return
    const existingById = new Map<string, VideoJob>()
    for (const existing of jobs.value) existingById.set(existing.id, existing)
    const pageItems = page.items || []
    const pageById = new Map<string, VideoJob>()
    const resolvedFromServer = new Set<string>()
    const trackedIds = new Set<string>([...props.outstanding, ...props.heldIds])
    for (const item of pageItems) {
      if (pageById.has(item.id)) continue
      const existing = existingById.get(item.id)
      const wasLocal = hasLocalPending(item.id)
      const job = mergeVideoJob(existing, item, { existingLocal: wasLocal, preferExistingOnTie: more && !wasLocal })
      const merged = reconcilePoster(job, item, existing)
      pageById.set(item.id, merged)
      if (wasLocal) {
        removeLocalPending(item.id)
        resolvedFromServer.add(item.id)
      }
      if ((wasLocal || trackedIds.has(item.id)) && isConfirmedVideoJobStatus(merged.status)) {
        emit('resolved', merged)
      }
    }
    if (more) {
      const merged: VideoJob[] = []
      const seen = new Set<string>()
      for (const existing of jobs.value) {
        const authoritative = pageById.get(existing.id)
        if (authoritative && (resolvedFromServer.has(existing.id) || authoritative !== existing)) {
          merged.push(authoritative)
        } else {
          merged.push(existing)
        }
        seen.add(existing.id)
      }
      for (const item of pageById.values()) {
        if (!seen.has(item.id)) {
          seen.add(item.id)
          merged.push(item)
        }
      }
      jobs.value = merged
    } else {
      const unique = new Map<string, VideoJob>()
      for (const j of jobs.value) {
        const isLocal = hasLocalPending(j.id)
        const isFreshServer = !isLocal && !resolvedFromServer.has(j.id) && (changes.get(j.id) || 0) > start
        if (isFreshServer) {
          const fromPage = pageById.get(j.id)
          unique.set(j.id, fromPage ? mergeVideoJob(j, fromPage, { preferExistingOnTie: true }) : j)
        } else if (isLocal && !pageById.has(j.id)) {
          unique.set(j.id, j)
        }
      }
      for (const item of pageById.values()) {
        if (!unique.has(item.id)) unique.set(item.id, item)
      }
      jobs.value = [...unique.values()]
    }
    cursor.value = page.next_cursor || ''
    persistSnapshot()
    if (!more) posterRevision.value += 1
  } catch { if (!controller.signal.aborted && !lifetime.signal.aborted && seq === loadSeq) { listError.value = true; retryMore.value = more } }
  finally {
    if (seq === loadSeq) listing.value = false
  }
}
function cancelRead() {
  clearTimeout(timer); timer = undefined
  lookupController?.abort(); lookupController = undefined
  checking.value = false
}
function clearAutoClose() {
  clearTimeout(autoCloseTimer); autoCloseTimer = undefined
}
function dismissFollowDock() {
  clearAutoClose()
  followDismissed.value = true
  // Closing the toast never halts background status synchronization for active jobs.
  if (!activeJobs.value.length) {
    tracked.value = ''
    checkError.value = ''
    checkErrorIsFatal.value = false
  }
}
function stopAllPolling() {
  clearAutoClose()
  cancelRead()
  tracked.value = ''
  checkError.value = ''
  checkErrorIsFatal.value = false
  consecutivePollErrors = 0
}
function collectPollIds(priorityId?: string): string[] {
  const ids: string[] = []
  const push = (id: string) => {
    if (!id || ids.includes(id)) return
    ids.push(id)
  }
  if (priorityId) push(priorityId)
  if (tracked.value && !checkErrorIsFatal.value) {
    const tj = trackedJob.value
    if (!tj || shouldAutoPoll(tj)) push(tracked.value)
  }
  for (const job of activeJobs.value) {
    push(job.id)
    if (ids.length >= POLL_BATCH_LIMIT) break
  }
  return ids
}
function nextPollDelay(): number {
  const hasRegular = activeJobs.value.some(isRegularPending)
  const base = hasRegular ? POLL_BASE_MS : POLL_DELAYED_MS
  if (consecutivePollErrors <= 0) return base
  return Math.min(base * 2 ** consecutivePollErrors, POLL_MAX_BACKOFF_MS)
}
function schedulePoll(delay?: number) {
  clearTimeout(timer); timer = undefined
  if (lifetime.signal.aborted || document.visibilityState !== 'visible') return
  const targets = collectPollIds()
  if (!targets.length) return
  timer = setTimeout(() => { void pollJobs() }, delay ?? nextPollDelay())
}
function scheduleFollowAutoCloseIfDone() {
  clearAutoClose()
  if (activeJobs.value.length > 0 || !tracked.value) return
  if (trackedJob.value?.status === 'completed') {
    autoCloseTimer = setTimeout(() => {
      if (activeJobs.value.length === 0 && trackedJob.value?.status === 'completed') {
        tracked.value = ''
      }
    }, FOLLOW_AUTOCLOSE_MS)
  }
}
async function pollJobs(priorityId?: string) {
  cancelRead()
  if (document.visibilityState !== 'visible' || lifetime.signal.aborted) return
  const targets = collectPollIds(priorityId)
  if (!targets.length) {
    scheduleFollowAutoCloseIfDone()
    return
  }
  const controller = new AbortController()
  lookupController = controller
  checking.value = true
  let anySuccess = false
  let lastError: unknown = null
  let nextIndex = 0
  const worker = async () => {
    while (nextIndex < targets.length) {
      if (controller.signal.aborted || lifetime.signal.aborted) return
      const id = targets[nextIndex++]
      try {
        const job = await videoStudio.get(id, controller.signal)
        if (controller.signal.aborted || lifetime.signal.aborted) return
        if (job.id !== id) throw new Error('原任务号不匹配')
        const existing = jobs.value.find(j => j.id === job.id)
        const wasCompleted = existing?.status === 'completed'
        const wasLocal = hasLocalPending(job.id)
        const merged = mergeVideoJob(existing, job, { existingLocal: wasLocal })
        removeLocalPending(job.id)
        put(merged)
        emit('resolved', merged)
        if (!wasCompleted && merged.status === 'completed') cloudRefreshKey.value += 1
        anySuccess = true
      } catch (e) {
        if (controller.signal.aborted || lifetime.signal.aborted) return
        lastError = e
      }
    }
  }
  try {
    const workerCount = Math.min(POLL_CONCURRENCY, targets.length)
    await Promise.all(Array.from({ length: workerCount }, () => worker()))
    if (controller.signal.aborted || lifetime.signal.aborted) return
    if (anySuccess) {
      consecutivePollErrors = 0
      checkError.value = ''
      checkErrorIsFatal.value = false
    } else if (lastError) {
      const error = lastError as { status?: number; response?: { status?: number } } | null
      const status = error?.status || error?.response?.status
      if (status === 404 && targets.length === 1 && targets[0] === tracked.value && !trackedJob.value) {
        checkError.value = '暂未找到原任务，请保留任务号稍后核对，不要重复生成。'
        checkErrorIsFatal.value = true
        consecutivePollErrors = 0
        return
      }
      consecutivePollErrors = Math.min(consecutivePollErrors + 1, 4)
      checkError.value = '状态同步暂时波动，系统将自动重试。不会重新提交。'
      checkErrorIsFatal.value = false
    }
  } finally {
    if (lookupController === controller) {
      checking.value = false
      lookupController = undefined
    }
  }
  scheduleFollowAutoCloseIfDone()
  schedulePoll()
}
function retryTrackingNow() {
  checkError.value = ''
  checkErrorIsFatal.value = false
  consecutivePollErrors = 0
  void pollJobs(tracked.value || undefined)
}
function lookup(id: string) {
  clearAutoClose()
  followDismissed.value = false
  tracked.value = id
  checkError.value = ''
  checkErrorIsFatal.value = false
  consecutivePollErrors = 0
  void pollJobs(id)
  void nextTick(() => trackingPanel.value?.focus())
}
function adopt(job: VideoJob): VideoJob {
  clearAutoClose()
  const existing = jobs.value.find(j => j.id === job.id)
  const wasLocal = hasLocalPending(job.id)
  const merged = mergeVideoJob(existing, job, { existingLocal: wasLocal, preferExistingOnTie: true })
  removeLocalPending(job.id)
  if (listScope.value !== 'current') {
    selectFilter('all')
  } else {
    filter.value = 'all'
  }
  put(merged)
  tracked.value = merged.id
  followDismissed.value = false
  checkError.value = ''
  checkErrorIsFatal.value = false
  consecutivePollErrors = 0
  if (shouldAutoPoll(merged) || activeJobs.value.length > 0) {
    if (!checking.value && timer === undefined) schedulePoll(POLL_BASE_MS)
  } else {
    scheduleFollowAutoCloseIfDone()
  }
  return merged
}
watch(
  () => activeJobs.value.map(j => `${j.id}:${j.status}:${j.phase || ''}`).join(','),
  (signature) => {
    if (!signature) {
      scheduleFollowAutoCloseIfDone()
      return
    }
    if (!checking.value && timer === undefined && document.visibilityState === 'visible') {
      schedulePoll(POLL_BASE_MS)
    }
  },
)
function focusCard(id: string) { (document.getElementById(`vs-job-${id}`) || galleryHeading.value)?.focus() }
function scrollToTrackedCard() {
  const targetId = followFocusJob.value?.id || tracked.value
  if (!targetId) return
  const el = document.getElementById(`vs-job-${targetId}`)
  if (!el) return
  el.scrollIntoView?.({ behavior: 'smooth', block: 'nearest' })
  el.focus({ preventScroll: true })
}
function markExpired(id: string) {
  const job = jobs.value.find(j => j.id === id)
  if (job) put({ ...job, status: 'expired' })
  if (tracked.value === id && activeJobs.value.length === 0) cancelRead()
}
function visibility() {
  if (document.visibilityState !== 'visible') {
    cancelRead()
  } else if (collectPollIds().length > 0) {
    consecutivePollErrors = 0
    void pollJobs()
  }
}
onMounted(() => { document.addEventListener('visibilitychange', visibility); void load() })
onBeforeUnmount(() => { flipCleanup?.(); scopeController.abort(); lifetime.abort(); stopAllPolling(); posterCache.dispose(); measuredDurations.clear(); document.removeEventListener('visibilitychange', visibility) })
defineExpose({ lookup, adopt, stageLocal, markLocalUncertain, discardLocal, captureFlipRects, playFlipLayout })
</script>
