<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { observeVideoOwner } from '@/features/video-studio/api'
import { videoBreakdownAPI as api, type BreakdownCapabilities, type VideoBreakdownJob, type VideoBreakdownJobSummary } from '@/api/videoBreakdown'
import BreakdownUpload from './BreakdownUpload.vue'
import BreakdownResults from './BreakdownResults.vue'
import '@/styles/liquid-glass.css'
import './workbench.css'

defineProps<{ boardId?: string }>()
const { t, locale } = useI18n()
const caps = ref<BreakdownCapabilities>()
const enabled = computed(() => caps.value?.enabled && caps.value.models?.length)
const history = shallowRef<VideoBreakdownJobSummary[]>([])
const job = shallowRef<VideoBreakdownJob>()
const selected = ref('')
const stages = ['queued', 'preprocessing', 'transcribing', 'analyzing', 'completed'] as const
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
const owner = useAuthStore().user?.id
const stopOwner = owner ? observeVideoOwner(owner, close) : undefined
onBeforeUnmount(() => { stopOwner?.(); close() })
onMounted(load)
async function load() {
  if (lifetime.signal.aborted) return
  loadError.value = false
  try {
    const result = await api.capabilities(lifetime.signal)
    if (lifetime.signal.aborted) return
    caps.value = result
    if (enabled.value) void refreshHistory()
  } catch { loadError.value = true }
}
async function refreshHistory() {
  historyRequest?.abort()
  const request = historyRequest = new AbortController()
  historyError.value = false
  try {
    const { items } = await api.listJobs(request.signal)
    if (!request.signal.aborted) history.value = items ?? []
  } catch {
    if (!request.signal.aborted) historyError.value = true
  }
}
function track(next: VideoBreakdownJob) {
  selected.value = next.job_id
  job.value = next
  history.value = history.value.map(item => item.job_id === next.job_id ? { ...item, status: next.status } : item)
  if (next.status !== 'completed' && next.status !== 'failed') {
    timer = setTimeout(() => open(next.job_id), 1500)
  }
}
async function open(id: string) {
  stopTracking()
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
  track(next)
  void refreshHistory()
  if (caps.value && caps.value.daily_limit > 0) caps.value.remaining_today = Math.max(0, caps.value.remaining_today - 1)
}
</script>

<template>
  <section class="vb-workbench">
    <header class="vb-row vb-between">
      <h1>{{ t('videoBreakdown.title') }}</h1>
      <small v-if="enabled && caps && caps.daily_limit > 0">{{ t('videoBreakdown.quota', { n: caps.remaining_today, total: caps.daily_limit }) }}</small>
    </header>
    <div v-if="loadError" role="alert">
      {{ t('videoBreakdown.loadError') }}
      <button v-if="!lifetime.signal.aborted" @click="load">{{ t('videoBreakdown.retry') }}</button>
    </div>
    <p v-else-if="!caps" role="status">{{ t('videoBreakdown.loading') }}</p>
    <p v-else-if="!enabled" class="vb-empty vb-panel">{{ t('videoBreakdown.disabled') }}</p>
    <div v-else class="vb-columns">
      <aside class="vb-stack">
        <BreakdownUpload :caps="caps" @created="created" @remaining="caps.remaining_today = $event" />
        <section class="vb-panel">
          <div class="vb-row vb-between">
            <h2>{{ t('videoBreakdown.history') }}</h2>
            <button class="vb-quiet" @click="refreshHistory">{{ t('videoBreakdown.refresh') }}</button>
          </div>
          <small v-if="historyError" role="alert">{{ t('videoBreakdown.loadError') }}</small>
          <small v-else-if="!history.length">{{ t('videoBreakdown.noHistory') }}</small>
          <div v-else class="vb-history">
            <button v-for="item in history" :key="item.job_id" :aria-pressed="selected === item.job_id" @click="open(item.job_id)">
              <span>{{ item.resolved_provider_id || item.requested_model }}<small>{{ new Date(item.created_at).toLocaleString(locale) }}</small></span>
              {{ t(`videoBreakdown.${item.status}`) }}
            </button>
          </div>
        </section>
      </aside>
      <div class="vb-stack">
        <div v-if="pollError" role="alert">
          {{ t('videoBreakdown.pollError') }} <button @click="open(selected)">{{ t('videoBreakdown.retry') }}</button>
        </div>
        <div v-else-if="!job" class="vb-empty vb-panel">
          <template v-if="!selected">
            <svg width="80" height="52" viewBox="0 0 80 52" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
              <rect x="2" y="4" width="76" height="44" rx="6" /><path d="M2 13h76M2 39h76M24 13v26m32-26v26M9 9h62M9 44h62" />
              <path d="m36 20 10 6-10 6z" fill="currentColor" />
            </svg>
            <h2>{{ t('videoBreakdown.empty') }}</h2>
            <p>{{ t('videoBreakdown.emptyHint') }}</p>
          </template>
          <p v-else role="status">{{ t('videoBreakdown.loading') }}</p>
        </div>
        <div v-else-if="job.status === 'failed'" role="alert">{{ job.error_message || job.error_code || t('videoBreakdown.failed') }}</div>
        <template v-else-if="job.status === 'completed'">
          <p v-if="job.failover_trace?.length" class="vb-estimate" role="status">{{ t('videoBreakdown.failover') }} · {{ job.resolved_provider_id }}</p>
          <BreakdownResults v-if="job.breakdown" :key="job.job_id" :job="job" :result="job.breakdown" :board-id="boardId" />
          <p v-else role="alert">{{ t('videoBreakdown.noResult') }}</p>
        </template>
        <div v-else class="vb-panel vb-stack" role="status">
          <h2>{{ t(`videoBreakdown.${job.status}`) }} · {{ job.progress_pct }}%</h2>
          <progress :aria-label="t(`videoBreakdown.${job.status}`)" max="100" :value="job.progress_pct" />
          <ol class="vb-row vb-between vb-meta">
            <li v-for="stage in stages" :key="stage" :aria-current="stage === job.status ? 'step' : undefined">{{ t(`videoBreakdown.${stage}`) }}</li>
          </ol>
        </div>
      </div>
    </div>
  </section>
</template>
