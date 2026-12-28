<template>
  <div ref="root" class="vs-poster" :class="{ 'has-frame': url, 'is-generating': showWave }">
    <img v-if="url && failure !== 'decode'" :src="url" :class="{ 'studio-media-reveal': shouldRevealPoster }" alt="已生成视频的真实封面帧" @error="decodeFailed">
    <div v-else class="vs-poster-placeholder" :class="{ 'is-error': failure && failure !== 'empty', 'has-wave': showWave }" role="status">
      <GenerationWave v-if="showWave" :mode="waveMode" :density="density" :seed="job.id" />
      <Icon v-if="!showWave" :name="failure && failure !== 'empty' ? 'exclamationCircle' : 'play'" size="lg" aria-hidden="true" />
      <strong>{{ placeholderTitle }}</strong>
      <span>{{ placeholderDetail }}</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import GenerationWave from '@/features/studio-ui/GenerationWave.vue'
import type { GenerationWaveDensity, GenerationWaveMode } from '@/features/studio-ui/generationWaveEngine'
import { videoStudio, type VideoJob } from '@/features/video-studio/api'
import type { VideoPosterCache } from './posterCache'

type Failure = '' | 'decode' | 'unauthorized' | 'expired' | 'empty' | 'error'
const props = withDefaults(defineProps<{
  job: VideoJob
  cache: VideoPosterCache
  revision: number
  density?: GenerationWaveDensity
}>(), {
  density: 'normal',
})
const root = ref<HTMLElement>()
const failure = ref<Failure>('')
const loading = ref(false)
const sawGenerating = ref(['submitting', 'queued', 'running'].includes(props.job.status))
let observer: IntersectionObserver | undefined
let controller: AbortController | undefined
let entered = false
let release: () => void = () => {}

function expiryValid() {
  const expiry = props.job.poster_expires_at
  return expiry === undefined || Date.parse(expiry) > Date.now()
}
const available = computed(() => props.job.status === 'completed' && props.job.has_poster === true && expiryValid())
const url = computed(() => available.value ? props.cache.url(props.job.id) : '')
const isDeliveryDelayed = computed(() => props.job.status !== 'completed' && props.job.status !== 'failed' && props.job.phase === 'delivery_delayed')
const isArchiving = computed(() => props.job.status === 'running' && (props.job.phase === 'archiving' || props.job.phase === 'archived'))
const isGeneratingStatus = computed(() => ['submitting', 'queued', 'running'].includes(props.job.status) && !isDeliveryDelayed.value)
const showWave = computed(() => !url.value && !failure.value && (isGeneratingStatus.value || loading.value || available.value))
const waveMode = computed<GenerationWaveMode>(() => {
  if (props.job.status === 'queued') return 'queued'
  if (isGeneratingStatus.value) return 'running'
  return 'loading'
})
const shouldRevealPoster = computed(() => Boolean(url.value) && sawGenerating.value)
const placeholderTitle = computed(() => {
  if (failure.value === 'unauthorized') return '封面授权不可用'
  if (failure.value === 'expired') return '封面已过期'
  if (failure.value === 'decode') return '封面图片无法解码'
  if (failure.value === 'error') return '封面帧读取失败'
  if (failure.value === 'empty') return '暂无可用封面帧'
  if (url.value) return ''
  if (loading.value || available.value) return '正在读取封面帧…'
  if (props.job.status === 'completed') return '历史成片暂无封面'
  if (isDeliveryDelayed.value) return '成片归档延迟（未扣款）'
  if (isArchiving.value) return '视频已生成，正在归档'
  return ({ submitting: '正在提交，等待服务端确认', queued: '任务正在排队', running: '正在生成视频', failed: '本次未生成成片', uncertain: '提交结果待核实', expired: '成片已经过期' } as Partial<Record<VideoJob['status'], string>>)[props.job.status] || '暂无封面帧'
})
const placeholderDetail = computed(() => {
  if (failure.value === 'unauthorized') return '当前登录或原任务授权已失效'
  if (failure.value === 'expired') return '封面有效期已结束，可手动尝试播放'
  if (failure.value === 'decode' || failure.value === 'error') return '可手动刷新重试，不会自动重复请求'
  if (!failure.value && (loading.value || available.value)) return ''
  if (props.job.status === 'completed') return '仍可手动加载播放'
  if (isDeliveryDelayed.value) return '已生成待恢复，请稍后查询原任务，切勿重发'
  if (isArchiving.value) return '正在保存成片至云端，请稍候，切勿重发'
  if (props.job.status === 'submitting') return '请勿重发，正在等待服务端回执'
  if (['queued', 'running'].includes(props.job.status)) return '真实封面将在成片后提供'
  if (props.job.status === 'uncertain') return '未收到服务端回执，请核对原任务，不要重发'
  return '这里不会使用参考图或虚构封面'
})

function resetRead() {
  observer?.disconnect(); observer = undefined
  controller?.abort(); controller = undefined
  loading.value = false; failure.value = ''; entered = false
}
async function load(force = false) {
  if (!available.value || controller || (!force && url.value)) return
  if (!expiryValid()) {
    failure.value = 'expired'
    props.cache.invalidate(props.job.id)
    return
  }
  const job = props.job
  const read = new AbortController()
  controller = read; loading.value = true; failure.value = ''
  try {
    const blob = await videoStudio.poster(job.id, read.signal)
    if (read.signal.aborted) return
    const objectUrl = URL.createObjectURL(blob)
    if (!props.cache.put(job.id, objectUrl, props.job.poster_expires_at)) failure.value = 'expired'
  } catch (cause) {
    if (read.signal.aborted) return
    const error = cause as { status?: number; response?: { status?: number } } | null
    const status = error?.status || error?.response?.status
    if (status === 401 || status === 403) {
      failure.value = 'unauthorized'; props.cache.invalidate(job.id)
    } else if (status === 410) {
      failure.value = 'expired'; props.cache.invalidate(job.id)
    } else if (status === 404) {
      failure.value = 'empty'; props.cache.invalidate(job.id)
    } else failure.value = 'error'
  } finally {
    if (controller === read) { controller = undefined; loading.value = false }
  }
}
function observe() {
  if (!root.value) return
  if (props.job.status === 'completed' && props.job.has_poster === true && !expiryValid()) {
    failure.value = 'expired'; props.cache.invalidate(props.job.id); return
  }
  if (!available.value) return
  if (typeof IntersectionObserver === 'undefined') { entered = true; void load(); return }
  const pendingObserver = new IntersectionObserver(entries => {
    if (observer !== pendingObserver || !entries.some(entry => entry.isIntersecting)) return
    observer?.disconnect(); observer = undefined
    entered = true
    void load()
  }, { rootMargin: '240px 0px', threshold: 0.01 })
  observer = pendingObserver
  observer.observe(root.value)
}
function decodeFailed() {
  if (!url.value) return
  failure.value = 'decode'
  props.cache.invalidate(props.job.id)
}

watch(url, (current, previous) => {
  const releasePrevious = release
  release = current ? props.cache.retain(props.job.id) : () => {}
  releasePrevious()
  if (current) failure.value = ''
  else if (previous && props.job.poster_expires_at && Date.parse(props.job.poster_expires_at) <= Date.now()) failure.value = 'expired'
}, { flush: 'post', immediate: true })
watch(() => [props.job.id, props.job.status, props.job.has_poster, props.job.poster_expires_at] as const, (current, previous) => {
  if (previous && current.every((value, index) => value === previous[index])) return
  if (previous?.[0] === current[0] && previous[1] === 'completed' && previous[2] && available.value) {
    // Polling can return the same deadline with different sub-millisecond precision.
    if (url.value) props.cache.updateExpiry(current[0], current[3])
    if (failure.value !== 'expired' || controller || url.value) return
  }
  if (previous?.[0] && previous[0] !== current[0]) {
    props.cache.invalidate(previous[0])
    sawGenerating.value = ['submitting', 'queued', 'running'].includes(current[1])
  } else if (['submitting', 'queued', 'running'].includes(current[1])) {
    sawGenerating.value = true
  }
  if (previous?.[0] === current[0] && (previous[1] !== current[1] || !available.value)) {
    props.cache.invalidate(current[0])
  }
  resetRead()
  observe()
})
watch(() => props.revision, () => {
  if ((!entered && !url.value) || !available.value || controller) return
  void load(true)
})
onMounted(observe)
onBeforeUnmount(() => { resetRead(); release() })
</script>
