<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { videoBreakdownAPI as api, type BreakdownCapabilities, type BreakdownQuote, type Detector, type VideoBreakdownJob } from '@/api/videoBreakdown'
import { usePreview } from '@/features/media-tools/media'
import { createIdempotencyKey } from '@/utils/idempotency'
import Icon from '@/components/icons/Icon.vue'
import ModelSelector from './ModelSelector.vue'

const props = defineProps<{ caps: BreakdownCapabilities }>()
const emit = defineEmits<{ created: [job: VideoBreakdownJob]; remaining: [count: number] }>()
const { t } = useI18n()
const model = ref(props.caps.models.some(m => m.available && m.id === props.caps.default_model) ? props.caps.default_model : 'auto')
const detector = ref<Detector>('histogram')
const transcribe = ref(props.caps.use_media_tools_asr)
const file = shallowRef<File>()
const preview = usePreview(() => file.value)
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
async function submit() {
  if (blocked.value || !file.value) return
  submitting.value = true
  issue.value = ''
  // Reuse the key if the user retries the same upload after an uncertain response.
  key ||= createIdempotencyKey('breakdown')
  try {
    const job = await api.createJob({ file: file.value, model: model.value, detector: detector.value,
      transcribe: transcribe.value, idempotency_key: key }, lifetime.signal)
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
  <form class="vb-panel" @submit.prevent="submit">
    <fieldset class="vb-stack" :disabled="submitting">
      <label class="vb-drop" @dragover.prevent @drop.prevent="pick($event.dataTransfer?.files[0])">
        <input type="file" accept="video/*" :aria-label="t('videoBreakdown.pick')" @change="change" />
        <video v-if="preview" :key="preview" :src="preview" muted playsinline preload="metadata" @loadedmetadata="read" @error="read" />
        <Icon v-else name="upload" size="lg" />
        <strong>{{ file?.name || t('videoBreakdown.pick') }}</strong>
        <small v-if="meta">{{ meta.width }} × {{ meta.height }} · {{ meta.duration.toFixed(3) }} s</small>
        <small v-else-if="file">{{ t('videoBreakdown.reading') }}</small>
        <small>{{ t('videoBreakdown.limit', { size: sizeLimit, s: maxDuration }) }}</small>
      </label>
      <ModelSelector v-model="model" :models="caps.models" />
      <div class="vb-row vb-between">
        <label>{{ t('videoBreakdown.detector') }}
          <select v-model="detector">
            <option value="histogram">{{ t('videoBreakdown.histogram') }}</option>
            <option value="content">{{ t('videoBreakdown.content') }}</option>
          </select>
        </label>
        <label v-if="caps.use_media_tools_asr"><input v-model="transcribe" type="checkbox" /> {{ t('videoBreakdown.transcribe') }}</label>
      </div>
      <div v-if="quote" class="vb-estimate" role="status">
        <strong>{{ t('videoBreakdown.estimate', { min: quote.estimated_credits_min, max: quote.estimated_credits_max, s: quote.estimated_seconds_hint }) }}</strong>
        <small>{{ quote.resolved_label }} · {{ t('videoBreakdown.freeQuote') }}</small>
      </div>
      <span v-else-if="quoting" role="status">{{ t('videoBreakdown.quoting') }}</span>
      <div v-if="issue || tooLong || exhausted" role="alert">
        {{ t(`videoBreakdown.${issue || (tooLong ? 'tooLong' : 'exhausted')}`) }}
        <button v-if="issue === 'quoteError'" type="button" @click="retry++">{{ t('videoBreakdown.retry') }}</button>
      </div>
      <button class="vb-primary" type="submit" :disabled="blocked">{{ t(submitting ? 'videoBreakdown.uploading' : 'videoBreakdown.start') }}</button>
    </fieldset>
  </form>
</template>
