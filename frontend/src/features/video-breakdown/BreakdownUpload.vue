<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { videoBreakdownAPI as api, type BreakdownCapabilities, type BreakdownQuote, type Detector, type VideoBreakdownJob } from '@/api/videoBreakdown'
import { usePreview } from '@/features/media-tools/media'
import { createIdempotencyKey } from '@/utils/idempotency'
import ModelSelector from './ModelSelector.vue'

const props = defineProps<{ caps: BreakdownCapabilities }>()
const emit = defineEmits<{ created: [job: VideoBreakdownJob]; remaining: [count: number] }>()
const { t } = useI18n()
const numFormat = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 4 })
const model = ref(props.caps.models.some(m => m.available && m.id === props.caps.default_model) ? props.caps.default_model : 'auto')
const detector = ref<Detector>('histogram')
const transcribe = ref(props.caps.use_media_tools_asr)
const file = shallowRef<File>()
const preview = usePreview(() => file.value)
const dragging = ref(false)
const sizeLimit = computed(() => props.caps.max_video_bytes < 1048576
  ? `${props.caps.max_video_bytes.toLocaleString()} B`
  : `${+(props.caps.max_video_bytes / 1048576).toFixed(2)} MiB`)
const meta = ref<{ duration: number; width: number; height: number }>()
const maxDuration = computed(() => {
  const limit = props.caps.models.find(m => m.id === model.value)?.max_duration_seconds
  return limit && limit > 0 ? Math.min(limit, props.caps.max_duration_seconds) : props.caps.max_duration_seconds
})
const tooLong = computed(() => !!meta.value && meta.value.duration > maxDuration.value)
const issue = ref('')
const quote = shallowRef<BreakdownQuote>()
const quoting = ref(false)
const submitting = ref(false)
const lifetime = new AbortController()
const retry = ref(0)
let key = ''
onBeforeUnmount(() => lifetime.abort())

function pick(next?: File) {
  dragging.value = false
  if (submitting.value || !next) return
  issue.value = ''
  meta.value = undefined
  file.value = undefined
  if (!next.size || (next.type && !next.type.startsWith('video/'))) issue.value = 'invalid'
  else if (next.size > props.caps.max_video_bytes) issue.value = 'tooLarge'
  else file.value = next
}
function change(event: Event) {
  const input = event.target as HTMLInputElement
  pick(input.files?.[0])
  input.value = ''
}
function read(event: Event) {
  const video = event.target as HTMLVideoElement
  if (video.getAttribute('src') !== preview.value) return
  const { duration, videoWidth: width, videoHeight: height } = video
  if (event.type === 'error' || !Number.isFinite(duration) || duration <= 0 || !width || !height) {
    issue.value = 'invalid'
    file.value = undefined
    meta.value = undefined
  } else meta.value = { duration, width, height }
}

watch([file, model, detector, transcribe], () => {
  key = ''
  if (issue.value === 'submitError') issue.value = ''
})
watch([meta, model, retry], async ([info, selected], _, cleanup) => {
  quote.value = undefined
  quoting.value = false
  if (issue.value === 'quoteError') issue.value = ''
  if (!info || tooLong.value) return
  const request = new AbortController()
  cleanup(() => request.abort())
  quoting.value = true
  try {
    const result = await api.quote({ duration_seconds: Math.ceil(info.duration), model: selected }, request.signal)
    if (request.signal.aborted) return
    quote.value = result
    emit('remaining', result.remaining_today)
  } catch {
    if (!request.signal.aborted) issue.value = 'quoteError'
  } finally {
    if (!request.signal.aborted) quoting.value = false
  }
})

const exhausted = computed(() => props.caps.daily_limit > 0 && props.caps.remaining_today <= 0)
const blocked = computed(() => submitting.value || !quote.value || tooLong.value || exhausted.value)
const estimateText = computed(() => {
  if (!quote.value) return ''
  const min = quote.value.estimated_credits_min
  const max = quote.value.estimated_credits_max
  if (min === max) {
    return t('videoBreakdown.estimateSingle', {
      n: numFormat.format(min),
      s: quote.value.estimated_seconds_hint,
    })
  }
  return t('videoBreakdown.estimate', {
    min: numFormat.format(min),
    max: numFormat.format(max),
    s: quote.value.estimated_seconds_hint,
  })
})

async function submit() {
  if (blocked.value || !file.value) return
  submitting.value = true
  issue.value = ''
  key ||= createIdempotencyKey('breakdown')
  try {
    const job = await api.createJob({
      file: file.value,
      model: model.value,
      detector: detector.value,
      transcribe: transcribe.value,
      idempotency_key: key,
    }, lifetime.signal)
    if (lifetime.signal.aborted) return
    file.value = undefined
    meta.value = undefined
    emit('created', job)
  } catch {
    if (!lifetime.signal.aborted) issue.value = 'submitError'
  } finally { submitting.value = false }
}
</script>

<template>
  <form class="vb-panel vb-composer" @submit.prevent="submit">
    <fieldset class="vb-stack" :disabled="submitting">
      <label
        class="vb-drop"
        :class="{ 'is-dragging': dragging, 'has-preview': !!preview }"
        @dragenter.prevent="dragging = true"
        @dragover.prevent="dragging = true"
        @dragleave.self="dragging = false"
        @drop.prevent="pick($event.dataTransfer?.files[0])"
      >
        <input type="file" accept="video/*" :aria-label="t('videoBreakdown.pick')" @change="change" />
        <template v-if="preview">
          <div class="vb-video-frame">
            <video :key="preview" :src="preview" muted playsinline preload="metadata" @loadedmetadata="read" @error="read" />
            <span v-if="meta" class="vb-video-badge">{{ meta.width }} × {{ meta.height }} · {{ meta.duration.toFixed(3) }} s</span>
            <span v-else class="vb-video-badge">{{ t('videoBreakdown.reading') }}</span>
          </div>
          <div class="vb-drop-caption">
            <strong>{{ file?.name }}</strong>
            <small>{{ t('videoBreakdown.limit', { size: sizeLimit, s: maxDuration }) }}</small>
          </div>
        </template>
        <template v-else>
          <span class="vb-drop-icon" aria-hidden="true">
            <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">
              <path d="M12 15V4m0 0-3.5 3.5M12 4l3.5 3.5" />
              <path d="M4 15v2a3 3 0 0 0 3 3h10a3 3 0 0 0 3-3v-2" />
            </svg>
          </span>
          <strong>{{ t('videoBreakdown.pick') }}</strong>
          <small class="vb-drop-limit">{{ t('videoBreakdown.limit', { size: sizeLimit, s: maxDuration }) }}</small>
        </template>
      </label>

      <ModelSelector v-model="model" :models="caps.models" />

      <div class="vb-controls-bar">
        <div class="vb-control-row">
          <span class="vb-control-label">{{ t('videoBreakdown.detector') }}</span>
          <div class="vb-seg vb-seg-sm" role="group" :aria-label="t('videoBreakdown.detector')">
            <button type="button" :aria-pressed="detector === 'histogram'" @click="detector = 'histogram'">{{ t('videoBreakdown.histogram') }}</button>
            <button type="button" :aria-pressed="detector === 'content'" @click="detector = 'content'">{{ t('videoBreakdown.content') }}</button>
          </div>
        </div>

        <label v-if="caps.use_media_tools_asr" class="vb-switch-row">
          <span class="vb-control-label">{{ t('videoBreakdown.transcribe') }}</span>
          <span class="vb-switch" :class="{ 'is-on': transcribe }">
            <input v-model="transcribe" class="vb-sr-input" type="checkbox" />
            <span class="vb-switch-thumb" aria-hidden="true" />
          </span>
        </label>
      </div>

      <div v-if="quote" class="vb-estimate" role="status">
        <div class="vb-estimate-top">
          <strong>{{ estimateText }}</strong>
          <span class="vb-estimate-pill">{{ t('videoBreakdown.freeQuote') }}</span>
        </div>
        <small>{{ quote.resolved_label }} · {{ t('videoBreakdown.proratedHint') }}</small>
      </div>
      <div v-else-if="quoting" class="vb-quoting" role="status">
        <span class="vb-spinner vb-spinner-sm" aria-hidden="true" />
        <span>{{ t('videoBreakdown.quoting') }}</span>
      </div>

      <div v-if="issue || tooLong || exhausted" class="vb-banner vb-banner-danger" role="alert">
        <span>{{ t(`videoBreakdown.${issue || (tooLong ? 'tooLong' : 'exhausted')}`) }}</span>
        <button v-if="issue === 'quoteError'" type="button" class="vb-btn-ghost" @click="retry++">{{ t('videoBreakdown.retry') }}</button>
      </div>

      <button class="vb-primary vb-cta-full" type="submit" :disabled="blocked">
        <svg v-if="!submitting" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="M5 12h14m-6-6 6 6-6 6" />
        </svg>
        {{ t(submitting ? 'videoBreakdown.uploading' : 'videoBreakdown.start') }}
      </button>
    </fieldset>
  </form>
</template>
