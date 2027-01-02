<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { observeVideoOwner } from '@/features/video-studio/api'
import { videoBreakdownAPI as api, type BreakdownCapabilities, type VideoBreakdownJob, type VideoBreakdownJobSummary } from '@/api/videoBreakdown'
import { studioSessionGeneration, videoBreakdownCaps, videoBreakdownHistory } from '@/features/studio-ui/sessionCache'
import Icon from '@/components/icons/Icon.vue'
import BreakdownUpload from './BreakdownUpload.vue'
import BreakdownResults from './BreakdownResults.vue'
import '@/styles/liquid-glass.css'
import '@/styles/studio-workbench.css'
import './workbench.css'

defineProps<{ boardId?: string }>()
const { t, locale } = useI18n()
const auth = useAuthStore()
const owner = auth.user?.id
const session = studioSessionGeneration()
const caps = ref<BreakdownCapabilities | undefined>(videoBreakdownCaps.read(owner) ?? undefined)
const enabled = computed(() => caps.value?.enabled && caps.value.models?.length)
const history = shallowRef<VideoBreakdownJobSummary[]>(videoBreakdownHistory.read(owner) ?? [])
const job = shallowRef<VideoBreakdownJob>()
const selected = ref('')
const historyOpen = ref(false)
const composerOpen = ref(false)
const stages = ['queued', 'preprocessing', 'transcribing', 'analyzing', 'completed'] as const
const activeStageIndex = computed(() => {
  if (!job.value) return -1
  return stages.indexOf(job.value.status as typeof stages[number])
})
const hasCompletedResult = computed(() => job.value?.status === 'completed' && !!job.value.breakdown)
const showRail = computed(() => !hasCompletedResult.value || composerOpen.value)
const loadError = ref(false)
const historyError = ref(false)
const pollError = ref(false)
const lifetime = new AbortController()
let timer: ReturnType<typeof setTimeout> | undefined
let active: AbortController | undefined
let historyRequest: AbortController | undefined

function stopTracking() {
  clearTimeout(timer)
  active?.abort()
  pollError.value = false
}
function close() {
  stopTracking()
  lifetime.abort()
  historyRequest?.abort()
  caps.value = undefined
  history.value = []
  job.value = undefined
  loadError.value = true
}
function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape' && historyOpen.value) historyOpen.value = false
}

const stopOwner = owner ? observeVideoOwner(owner, () => {
  videoBreakdownCaps.clear()
  videoBreakdownHistory.clear()
  close()
}) : undefined
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
  stopOwner?.()
  close()
})
onMounted(() => {
  window.addEventListener('keydown', onKeydown)
  void load()
})

async function load() {
  if (lifetime.signal.aborted) return
  loadError.value = false
  try {
    const result = await api.capabilities(lifetime.signal)
    if (lifetime.signal.aborted || session !== studioSessionGeneration()) return
    caps.value = result
    videoBreakdownCaps.write(owner, result)
    if (enabled.value) void refreshHistory()
  } catch {
    if (!caps.value) loadError.value = true
  }
}

async function refreshHistory() {
  historyRequest?.abort()
  const request = historyRequest = new AbortController()
  historyError.value = false
  try {
    const { items } = await api.listJobs(request.signal)
    if (!request.signal.aborted && session === studioSessionGeneration()) {
      const next = items ?? []
      history.value = next
      videoBreakdownHistory.write(owner, next)
    }
  } catch {
    if (!request.signal.aborted) historyError.value = true
  }
}

function track(next: VideoBreakdownJob) {
  selected.value = next.job_id
  job.value = next
  const nextTitle = next.title || next.breakdown?.global_profile?.title || next.breakdown?.global_profile?.category
  history.value = history.value.map(item => item.job_id === next.job_id
    ? {
        ...item,
        status: next.status,
        ...(nextTitle && { title: nextTitle }),
        ...(next.thumbnail_b64 && { thumbnail_b64: next.thumbnail_b64 }),
        ...(next.shot_count && { shot_count: next.shot_count }),
      }
    : item)
  if (session === studioSessionGeneration()) videoBreakdownHistory.write(owner, history.value)
  if (next.status === 'completed') composerOpen.value = false
  if (next.status !== 'completed' && next.status !== 'failed') {
    timer = setTimeout(() => open(next.job_id), 1500)
  }
}

async function open(id: string) {
  stopTracking()
  historyOpen.value = false
  if (id !== selected.value) job.value = undefined
  selected.value = id
  const request = active = new AbortController()
  try {
    const result = await api.getJob(id, request.signal)
    if (!request.signal.aborted) track(result)
  } catch {
    if (!request.signal.aborted) pollError.value = true
  }
}

function created(next: VideoBreakdownJob) {
  stopTracking()
  composerOpen.value = false
  track(next)
  void refreshHistory()
  if (caps.value && caps.value.daily_limit > 0) caps.value.remaining_today = Math.max(0, caps.value.remaining_today - 1)
}

function toggleComposer() {
  historyOpen.value = false
  composerOpen.value = !composerOpen.value
}

function toggleHistory() {
  historyOpen.value = !historyOpen.value
  if (historyOpen.value) void refreshHistory()
}

function thumbSrc(raw?: string) {
  if (!raw) return ''
  if (/^data:image\/(jpeg|webp|png);base64,/.test(raw)) return raw
  return `data:image/${raw.startsWith('iVBOR') ? 'png' : raw.startsWith('UklGR') ? 'webp' : 'jpeg'};base64,${raw}`
}

function itemTitle(item: VideoBreakdownJobSummary) {
  const title = item.title?.trim()
  if (title) return title
  return item.resolved_provider_id || item.requested_model
}

function itemDuration(item: VideoBreakdownJobSummary) {
  const ms = Number(item.source_meta?.duration_ms)
  if (!Number.isFinite(ms) || ms <= 0) return ''
  return `${(ms / 1000).toFixed(1)}s`
}

function formatDate(raw: string) {
  try {
    return new Date(raw).toLocaleString(locale.value, { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
  } catch {
    return raw
  }
}

const retentionPeriod = computed(() => {
  const mins = Number(caps.value?.job_ttl_minutes)
  if (!Number.isFinite(mins) || mins <= 0) return ''
  if (mins >= 1440) return t('videoBreakdown.retentionDays', { n: Math.max(1, Math.round(mins / 1440)) })
  if (mins >= 60) return t('videoBreakdown.retentionHours', { n: Math.max(1, Math.round(mins / 60)) })
  return t('videoBreakdown.retentionMinutes', { n: Math.max(1, Math.round(mins)) })
})

const retentionNotice = computed(() =>
  retentionPeriod.value ? t('videoBreakdown.retentionNotice', { period: retentionPeriod.value }) : '',
)

function itemExpiry(item: VideoBreakdownJobSummary): { label: string; soon: boolean } | null {
  const mins = Number(caps.value?.job_ttl_minutes)
  const createdMs = Date.parse(item.created_at)
  if (!Number.isFinite(mins) || mins <= 0 || !Number.isFinite(createdMs)) return null
  const leftMs = createdMs + mins * 60_000 - Date.now()
  if (leftMs <= 3_600_000) return { label: t('videoBreakdown.expiresSoon'), soon: true }
  if (leftMs < 86_400_000) {
    return { label: t('videoBreakdown.expiresInHours', { n: Math.ceil(leftMs / 3_600_000) }), soon: true }
  }
  const days = Math.ceil(leftMs / 86_400_000)
  return { label: t('videoBreakdown.expiresInDays', { n: days }), soon: days <= 3 }
}
</script>

<template>
  <section class="vb-workbench">
    <header class="vb-topbar">
      <div class="vb-brand">
        <span class="vb-brand-mark" aria-hidden="true">
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <rect x="2.5" y="4" width="19" height="16" rx="3" />
            <path d="M7 4v16M17 4v16M2.5 9h4.5M2.5 15h4.5M17 9h4.5M17 15h4.5" />
            <path d="m10.8 9.6 3.8 2.4-3.8 2.4z" fill="currentColor" stroke="none" />
          </svg>
        </span>
        <h1>{{ t('videoBreakdown.title') }}</h1>
      </div>

      <div v-if="enabled && caps" class="vb-topbar-actions">
        <button
          v-if="hasCompletedResult"
          type="button"
          class="vb-top-btn"
          :aria-pressed="composerOpen"
          @click="toggleComposer"
        >
          <Icon :name="composerOpen ? 'x' : 'plus'" size="xs" />
          <span>{{ t(composerOpen ? 'common.collapse' : 'common.create') }}</span>
        </button>

        <button
          type="button"
          class="vb-top-btn"
          :aria-expanded="historyOpen"
          @click="toggleHistory"
        >
          <Icon name="clock" size="xs" />
          <span>{{ t('videoBreakdown.history') }}</span>
          <span v-if="history.length" class="vb-count-dot">{{ history.length }}</span>
        </button>

        <span v-if="caps.daily_limit > 0" class="vb-quota-pill">
          <span class="vb-status-dot is-live" aria-hidden="true" />
          <small>{{ t('videoBreakdown.quota', { n: caps.remaining_today, total: caps.daily_limit }) }}</small>
        </span>
      </div>
      <div v-else-if="!caps && !loadError" class="vb-topbar-actions" aria-hidden="true">
        <span class="wb-skel" />
      </div>
    </header>

    <div v-if="loadError" class="vb-banner vb-banner-danger" role="alert">
      <span>{{ t('videoBreakdown.loadError') }}</span>
      <button v-if="!lifetime.signal.aborted" class="vb-btn-ghost" @click="load">{{ t('videoBreakdown.retry') }}</button>
    </div>

    <div v-else-if="!caps" class="vb-workspace" role="status">
      <span class="sr-only">{{ t('videoBreakdown.loading') }}</span>
      <div class="vb-rail vb-panel" aria-hidden="true">
        <span class="wb-skel wb-skel-line" /><span class="wb-skel vb-drop-skel" />
        <span class="wb-skel wb-skel-line" /><span class="wb-skel" /><span class="wb-skel" />
      </div>
      <div class="vb-stage" aria-hidden="true">
        <div class="vb-empty vb-empty-hero vb-panel"><span class="wb-skel vb-art-skel" /><span class="wb-skel wb-skel-line" /></div>
        <div class="vb-recent-grid"><span v-for="n in 3" :key="n" class="wb-skel" /></div>
      </div>
    </div>

    <div v-else-if="!enabled" class="vb-empty vb-panel">
      <svg width="44" height="44" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
        <rect x="3" y="5" width="18" height="14" rx="3" />
        <path d="M9 9.5 15 12l-6 2.5z" />
      </svg>
      <p>{{ t('videoBreakdown.disabled') }}</p>
    </div>

    <div v-else class="vb-workspace" :class="{ 'is-full-stage': !showRail }">
      <aside v-show="showRail" class="vb-rail">
        <BreakdownUpload :caps="caps" @created="created" @remaining="caps.remaining_today = $event" />
      </aside>

      <div class="vb-stage">
        <div v-if="pollError" class="vb-banner vb-banner-danger" role="alert">
          <span>{{ t('videoBreakdown.pollError') }}</span>
          <button class="vb-btn-ghost" @click="open(selected)">{{ t('videoBreakdown.retry') }}</button>
        </div>

        <div v-else-if="!job" class="vb-empty-wrap">
          <div class="vb-empty vb-empty-hero vb-panel">
            <template v-if="!selected">
              <div class="vb-empty-stage-art" aria-hidden="true">
                <svg width="72" height="48" viewBox="0 0 76 52" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">
                  <rect x="3" y="5" width="70" height="42" rx="8" />
                  <path d="M3 14h70M3 38h70M22 14v24M54 14v24" opacity="0.45" />
                  <path d="m34.5 21 9 5-9 5z" fill="currentColor" stroke="none" />
                </svg>
              </div>
              <h2>{{ t('videoBreakdown.empty') }}</h2>
              <p class="vb-empty-copy">{{ t('videoBreakdown.emptyHint') }}</p>
              <div class="vb-empty-flow" aria-hidden="true">
                <span class="vb-flow-step"><span class="vb-flow-idx">01</span><span>{{ t('videoBreakdown.preprocessing') }}</span></span>
                <span class="vb-flow-sep" />
                <span class="vb-flow-step"><span class="vb-flow-idx">02</span><span>{{ t('videoBreakdown.analyzing') }}</span></span>
                <span class="vb-flow-sep" />
                <span class="vb-flow-step"><span class="vb-flow-idx">03</span><span>{{ t('videoBreakdown.clone') }}</span></span>
              </div>
            </template>
            <template v-else>
              <span class="vb-spinner" aria-hidden="true" />
              <p role="status">{{ t('videoBreakdown.loading') }}</p>
            </template>
          </div>

          <section v-if="!selected && (history.length || historyError)" class="vb-panel vb-recent-panel">
            <div class="vb-section-head">
              <h2>{{ t('videoBreakdown.history') }}</h2>
              <button type="button" class="vb-quiet" @click="refreshHistory">{{ t('videoBreakdown.refresh') }}</button>
            </div>
            <p v-if="retentionNotice" class="vb-retention-banner" role="note">
              <Icon name="clock" size="xs" aria-hidden="true" />
              <span>{{ retentionNotice }}</span>
            </p>
            <small v-if="historyError" class="vb-inline-error" role="alert">{{ t('videoBreakdown.loadError') }}</small>
            <div v-else class="vb-history vb-recent-grid">
              <button
                v-for="item in history"
                :key="item.job_id"
                type="button"
                class="vb-recent-card"
                :aria-pressed="selected === item.job_id"
                @click="open(item.job_id)"
              >
                <span class="vb-recent-cover">
                  <img v-if="item.thumbnail_b64" :src="thumbSrc(item.thumbnail_b64)" :alt="itemTitle(item)" />
                  <span v-else class="vb-cover-fallback" aria-hidden="true">
                    <svg width="26" height="26" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5">
                      <rect x="3" y="5" width="18" height="14" rx="2.5" />
                      <path d="m10 9.5 5 2.5-5 2.5z" fill="currentColor" stroke="none" />
                    </svg>
                  </span>
                  <span v-if="itemDuration(item)" class="vb-cover-dur">{{ itemDuration(item) }}</span>
                  <span class="vb-cover-status" :class="`is-${item.status}`">{{ t(`videoBreakdown.${item.status}`) }}</span>
                </span>
                <span class="vb-recent-body">
                  <strong class="vb-recent-title">{{ itemTitle(item) }}</strong>
                  <span class="vb-recent-meta">
                    <span>{{ item.resolved_provider_id || item.requested_model }}</span>
                    <span v-if="item.shot_count">· {{ t('videoBreakdown.count', { n: item.shot_count }) }}</span>
                    <span>· {{ formatDate(item.created_at) }}</span>
                    <span
                      v-if="itemExpiry(item)"
                      class="vb-expiry-tag"
                      :class="{ 'is-soon': itemExpiry(item)?.soon }"
                    >{{ itemExpiry(item)?.label }}</span>
                  </span>
                </span>
              </button>
            </div>
          </section>
        </div>

        <div v-else-if="job.status === 'failed'" class="vb-banner vb-banner-danger" role="alert">
          {{ job.error_message || job.error_code || t('videoBreakdown.failed') }}
        </div>

        <template v-else-if="job.status === 'completed'">
          <div v-if="job.failover_trace?.length" class="vb-failover-strip" role="status">
            <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
              <path stroke-linecap="round" stroke-linejoin="round" d="M7.5 21 3 16.5m0 0L7.5 12M3 16.5h13.5m0-13.5L21 7.5m0 0L16.5 12M21 7.5H7.5" />
            </svg>
            <span>{{ t('videoBreakdown.failover') }} · {{ job.resolved_provider_id }}</span>
          </div>
          <BreakdownResults v-if="job.breakdown" :key="job.job_id" :job="job" :result="job.breakdown" :board-id="boardId" />
          <div v-else class="vb-banner vb-banner-danger" role="alert">{{ t('videoBreakdown.noResult') }}</div>
        </template>

        <div v-else class="vb-panel vb-progress-stage" role="status">
          <div class="vb-progress-head">
            <div class="vb-progress-title">
              <span class="vb-status-dot is-analyzing" aria-hidden="true" />
              <h2>{{ t(`videoBreakdown.${job.status}`) }} · {{ job.progress_pct }}%</h2>
            </div>
            <span class="vb-progress-pct">{{ job.progress_pct }}%</span>
          </div>
          <progress class="vb-progress-bar" :aria-label="t(`videoBreakdown.${job.status}`)" max="100" :value="job.progress_pct" />
          <ol class="vb-stepper">
            <li
              v-for="(stage, idx) in stages"
              :key="stage"
              class="vb-step"
              :class="{ 'is-done': idx < activeStageIndex, 'is-active': stage === job.status }"
              :aria-current="stage === job.status ? 'step' : undefined"
            >
              <span class="vb-step-node" aria-hidden="true">{{ idx + 1 }}</span>
              <span>{{ t(`videoBreakdown.${stage}`) }}</span>
            </li>
          </ol>
        </div>
      </div>
    </div>

    <div v-if="historyOpen" class="vb-drawer-backdrop" @click.self="historyOpen = false">
      <aside class="vb-history-drawer" role="dialog" aria-modal="true" :aria-label="t('videoBreakdown.history')">
        <header class="vb-drawer-head">
          <div class="vb-drawer-title">
            <h2>{{ t('videoBreakdown.history') }}</h2>
            <span v-if="history.length" class="vb-count-dot">{{ history.length }}</span>
          </div>
          <div class="vb-popover-tools">
            <button type="button" class="vb-quiet" @click="refreshHistory">{{ t('videoBreakdown.refresh') }}</button>
            <button type="button" class="vb-icon-close" :aria-label="t('common.close')" @click="historyOpen = false">
              <Icon name="x" size="sm" />
            </button>
          </div>
        </header>

        <p v-if="retentionNotice" class="vb-retention-banner is-drawer" role="note">
          <Icon name="clock" size="xs" aria-hidden="true" />
          <span>{{ retentionNotice }}</span>
        </p>

        <div class="vb-drawer-body">
          <small v-if="historyError" class="vb-inline-error" role="alert">{{ t('videoBreakdown.loadError') }}</small>
          <p v-else-if="!history.length" class="vb-muted-text">{{ t('videoBreakdown.noHistory') }}</p>
          <div v-else class="vb-drawer-list">
            <button
              v-for="item in history"
              :key="item.job_id"
              type="button"
              class="vb-history-card"
              :aria-pressed="selected === item.job_id"
              @click="open(item.job_id)"
            >
              <span class="vb-hcard-thumb">
                <img v-if="item.thumbnail_b64" :src="thumbSrc(item.thumbnail_b64)" :alt="itemTitle(item)" />
                <span v-else class="vb-cover-fallback" aria-hidden="true">
                  <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5">
                    <rect x="3" y="5" width="18" height="14" rx="2.5" />
                    <path d="m10 9.5 5 2.5-5 2.5z" fill="currentColor" stroke="none" />
                  </svg>
                </span>
                <span v-if="itemDuration(item)" class="vb-cover-dur">{{ itemDuration(item) }}</span>
              </span>

              <span class="vb-hcard-info">
                <strong class="vb-hcard-title">{{ itemTitle(item) }}</strong>
                <span class="vb-hcard-meta">
                  <span class="vb-status-dot" :class="`is-${item.status}`" aria-hidden="true" />
                  <span>{{ t(`videoBreakdown.${item.status}`) }}</span>
                  <span v-if="item.shot_count">· {{ t('videoBreakdown.count', { n: item.shot_count }) }}</span>
                </span>
                <span class="vb-hcard-sub">
                  <span>{{ item.resolved_provider_id || item.requested_model }}</span>
                  <span class="vb-hcard-dates">
                    <span>{{ formatDate(item.created_at) }}</span>
                    <span
                      v-if="itemExpiry(item)"
                      class="vb-expiry-tag"
                      :class="{ 'is-soon': itemExpiry(item)?.soon }"
                    >{{ itemExpiry(item)?.label }}</span>
                  </span>
                </span>
              </span>
            </button>
          </div>
        </div>
      </aside>
    </div>
  </section>
</template>
