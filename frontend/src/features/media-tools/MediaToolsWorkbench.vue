<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { useClipboard } from '@/composables/useClipboard'
import { useAuthStore } from '@/stores/auth'
import { observeVideoOwner } from '@/features/video-studio/api'
import { assertSessionOwner } from '@/api/client'
import { imageTools, runFaceRestore, runInpaint, runRemoveBg, runTranscribe, runUpscale,
  type Engine, type ImageResult, type MediaTool, type Transcript, type UpscaleScale } from '@/api/mediaTools'
import { download, errorKey, usePreview, useQuota, type Source, type SaveAction } from './media'
import MaskEditor from './MaskEditor.vue'
import MediaToolsGuide from './MediaToolsGuide.vue'
import '@/styles/studio-workbench.css'
import './workbench.css'

const props = defineProps<{
  initialTool?: MediaTool
  source?: Source
  onSaveToAsset?: SaveAction
  onAddToCanvas?: SaveAction
  canvasHint?: boolean
}>()
const { t } = useI18n()
const owner = useAuthStore().user?.id
const { copyToClipboard, copied } = useClipboard()
const modes = [...imageTools, 'transcribe'] as const
const models = { 'remove-bg': 'BiRefNet', inpaint: 'LaMa', 'face-restore': 'GFPGAN', upscale: 'Real-ESRGAN', transcribe: 'Whisper Turbo / SenseVoice' }
const engines = { whisper: 'Whisper Turbo', sensevoice: 'SenseVoice' }
const mode = ref<MediaTool>(props.initialTool ?? 'remove-bg')
const speech = computed(() => mode.value === 'transcribe')
const isUpscale = computed(() => mode.value === 'upscale')
const { quota, loading, status, refresh, stop } = useQuota()
const allowance = computed(() => {
  if (speech.value) return quota.value?.stt
  if (isUpscale.value) return quota.value?.upscale
  return quota.value?.image
})
const modeStatus = computed(() => {
  if (status.value) return status.value
  if (!quota.value) return ''
  if (isUpscale.value) {
    if (!quota.value.upscale?.enabled) return 'upscaleDisabled'
    if (!quota.value.upscale?.available) return 'unavailable'
    return ''
  }
  if (!quota.value.enabled) return 'disabled'
  if (!quota.value.available) return 'unavailable'
  return ''
})
const file = shallowRef<Blob>()
const filename = computed(() => file.value instanceof File ? file.value.name : '')
const image = shallowRef<ImageResult>()
const transcript = shallowRef<Transcript>()
const originalUrl = usePreview(() => speech.value ? undefined : file.value)
const outputUrl = usePreview(() => image.value?.blob)
const background = ref('checks')
const weight = ref(0.75)
const upscaleScale = ref<UpscaleScale>(2)
const compareMode = ref<'slider' | 'side'>('slider')
const compareSplit = ref(50)
const brush = ref(24)
const editor = ref<InstanceType<typeof MaskEditor>>()
const engine = ref<Engine>('whisper')
const language = ref('auto')
const words = ref(false)
const reading = ref(false)
const running = ref(false)
const saving = ref(false)
const saved = ref(false)
const busy = computed(() => reading.value || running.value || saving.value)
const message = ref('')
const exhausted = computed(() => allowance.value?.remaining === 0)
const issue = computed(() => modeStatus.value || message.value || (exhausted.value ? 'exhausted' : ''))
const blocked = computed(() => !file.value || !!modeStatus.value || loading.value || exhausted.value || busy.value ||
  (mode.value === 'inpaint' && !editor.value?.painted))
const sizeLabel = (bytes: number) => bytes >= 1048576 ? `${+(bytes / 1048576).toFixed(2)} MiB` : `${bytes.toLocaleString()} B`
const count = (q: { remaining: number; limit: number }) => `${q.remaining}/${q.limit}`
const lifetime = new AbortController()
let request: AbortController | undefined

function resetResult() {
  image.value = undefined
  transcript.value = undefined
  message.value = ''
  saved.value = false
}
function select(next: MediaTool) {
  if (busy.value || mode.value === next) return
  if (speech.value !== (next === 'transcribe')) file.value = undefined
  mode.value = next
  resetResult()
}
function setFile(blob?: Blob) {
  if (!blob || !allowance.value || running.value || saving.value) return
  resetResult()
  file.value = undefined
  if (blob.size > allowance.value.max_bytes) message.value = 'tooLarge'
  else if (!blob.size || (!speech.value && !['image/png', 'image/jpeg', 'image/webp'].includes(blob.type))) message.value = 'invalid'
  else file.value = blob
}
function pick(event: Event) {
  const input = event.target as HTMLInputElement
  setFile(input.files?.[0])
  input.value = ''
}
async function initialize() {
  if (lifetime.signal.aborted || loading.value) return
  message.value = ''
  await refresh()
  if (lifetime.signal.aborted || !quota.value || status.value || !props.source || file.value) return
  reading.value = true
  try {
    const blob = typeof props.source === 'function' ? await props.source(quota.value, lifetime.signal) : props.source
    if (!lifetime.signal.aborted) setFile(blob)
  } catch {
    message.value = 'sourceError'
  } finally { reading.value = false }
}
function clearSession() {
  lifetime.abort()
  request?.abort()
  stop()
  file.value = undefined
  resetResult()
  quota.value = undefined
  status.value = 'unavailable'
}
const stopOwner = owner ? observeVideoOwner(owner, clearSession) : undefined
onMounted(initialize)
onBeforeUnmount(() => { stopOwner?.(); lifetime.abort(); request?.abort() })

async function run() {
  const input = file.value
  if (blocked.value || !input || !allowance.value) return
  if (input.size > allowance.value.max_bytes) { message.value = 'tooLarge'; return }
  resetResult()
  request = new AbortController()
  const { signal } = request
  running.value = true
  try {
    assertSessionOwner({ sessionUserId: owner })
    if (speech.value) {
      const result = await runTranscribe(input, { engine: engine.value, language: language.value, word_timestamps: words.value }, signal)
      if (!signal.aborted) transcript.value = result
    } else {
      let result: ImageResult
      if (mode.value === 'inpaint') {
        const mask = await editor.value!.mask()
        signal.throwIfAborted()
        assertSessionOwner({ sessionUserId: owner })
        if (mask.size > allowance.value.max_bytes) { message.value = 'tooLarge'; return }
        result = await runInpaint(input, mask, signal)
      } else if (mode.value === 'face-restore') result = await runFaceRestore(input, weight.value, signal)
      else if (mode.value === 'upscale') result = await runUpscale(input, upscaleScale.value, signal)
      else result = await runRemoveBg(input, signal)
      if (!signal.aborted) image.value = result
    }
  } catch (error) {
    message.value = signal.aborted ? 'cancelled' : errorKey(error)
  } finally {
    running.value = false
    if (!lifetime.signal.aborted) void refresh()
  }
}
async function save(action: SaveAction) {
  if (!image.value || busy.value) return
  message.value = ''
  saving.value = true
  try {
    await action(image.value.blob)
    if (action === props.onSaveToAsset) saved.value = true
  } catch { message.value = 'saveError' } finally { saving.value = false }
}
function exportSrt() {
  if (transcript.value) download(new Blob([transcript.value.srt], { type: 'application/x-subrip;charset=utf-8' }), 'transcript.srt')
}
</script>

<template>
  <div class="media-tools wb-root" :class="{ 'is-quick': source }">
    <header v-if="!source" class="mt-head">
      <h1>{{ t('mediaTools.title') }}</h1><span class="mt-free">{{ t('mediaTools.free') }}</span>
      <RouterLink class="mt-summary" to="/video-breakdown">{{ t('videoBreakdown.entry') }} ↗</RouterLink>
      <span v-if="quota && !status" class="mt-summary">
        {{ quota.upscale?.enabled
          ? t('mediaTools.quotaWithUpscale', { image: count(quota.image), upscale: count(quota.upscale), stt: count(quota.stt) })
          : t('mediaTools.quota', { image: count(quota.image), stt: count(quota.stt) }) }}
      </span>
      <span v-else-if="!quota && loading" class="mt-summary-skel wb-skel" aria-hidden="true" />
      <MediaToolsGuide />
    </header>
    <div v-if="!source" class="mt-nav">
      <button v-for="tool in modes" :key="tool" :data-tool="tool" :disabled="busy" :aria-pressed="mode === tool" @click="select(tool)">
        {{ t(`mediaTools.${tool}`) }}<small>{{ models[tool] }}</small>
      </button>
      <small>{{ t('mediaTools.reset') }}</small>
    </div>
    <div v-if="issue" role="alert" class="mt-notice">
      {{ t(`mediaTools.${issue}`) }}
      <button v-if="!busy" :disabled="loading" @click="initialize">{{ t('mediaTools.retry') }}</button>
    </div>
    <div v-if="!quota && loading" class="mt-workspace" role="status">
      <span class="sr-only">{{ t('mediaTools.loading') }}</span>
      <div class="mt-panel mt-rail" aria-hidden="true">
        <span v-if="!source" class="wb-skel mt-drop-skel" />
        <span class="wb-skel wb-skel-line" /><span class="wb-skel" />
        <span class="wb-skel wb-skel-line" /><span class="wb-skel" />
      </div>
      <div class="mt-panel mt-stage" aria-hidden="true">
        <span class="wb-skel wb-skel-line" />
        <div class="mt-pair">
          <div v-for="n in 2" :key="n" class="mt-frame-skel">
            <span class="wb-skel wb-skel-line" /><span class="wb-skel" />
          </div>
        </div>
      </div>
    </div>
    <div v-if="quota && (!status || image || transcript)" class="mt-workspace">
      <aside class="mt-rail mt-panel">
        <label v-if="!source" class="mt-drop" @dragover.prevent @drop.prevent="setFile($event.dataTransfer?.files[0])">
          <input type="file" :disabled="busy" :accept="speech ? 'audio/*,video/*,.m4a,.mov,.3gp,.m4p' : 'image/png,image/jpeg,image/webp'" @change="pick" />
          <Icon name="upload" size="lg" />
          <strong>{{ filename || t(speech ? 'mediaTools.inputAudio' : 'mediaTools.inputImage') }}</strong>
          <span>{{ t('mediaTools.drop') }}</span>
          <small v-if="allowance">{{ speech ? t('mediaTools.formats') : 'PNG / JPEG / WebP' }} · {{ t('mediaTools.limit', { size: sizeLabel(allowance.max_bytes) }) }}</small>
        </label>
        <fieldset :disabled="busy" class="mt-controls">
          <template v-if="mode === 'remove-bg'">
            <legend>{{ t('mediaTools.preview') }}</legend>
            <div class="mt-swatches">
              <button v-for="color in ['checks', 'white', 'black', 'green']" :key="color" :aria-pressed="background === color" @click="background = color">
                <span :class="`mt-bg-${color}`" />{{ t(`mediaTools.${color}`) }}
              </button>
            </div>
          </template>
          <template v-else-if="mode === 'inpaint'">
            <label>{{ t('mediaTools.brush') }} · {{ brush }} px<input v-model.number="brush" type="range" min="2" max="100" /></label>
            <div class="mt-actions">
              <button :disabled="!editor?.painted" @click="editor?.undo()">{{ t('mediaTools.undo') }}</button>
              <button :disabled="!editor?.painted" @click="editor?.clear()">{{ t('mediaTools.clear') }}</button>
            </div>
            <small>{{ t('mediaTools.draw') }}</small>
          </template>
          <label v-else-if="mode === 'face-restore'">{{ t('mediaTools.strength') }} · {{ weight.toFixed(2) }}
            <input v-model.number="weight" type="range" min="0.1" max="1" step="0.05" />
          </label>
          <template v-else-if="mode === 'upscale'">
            <legend>{{ t('mediaTools.upscaleScale') }}</legend>
            <div class="mt-scales">
              <button
                v-for="s in (quota?.upscale?.scales?.length ? quota.upscale.scales : [2, 4] as UpscaleScale[])"
                :key="s"
                type="button"
                :aria-pressed="upscaleScale === s"
                @click="upscaleScale = s"
              >
                {{ s === 4 ? t('mediaTools.upscaleScale4') : t('mediaTools.upscaleScale2') }}
              </button>
            </div>
            <small>{{ t('mediaTools.upscaleLimitNote') }}</small>
          </template>
          <template v-else>
            <label>{{ t('mediaTools.engine') }}
              <select v-model="engine"><option v-for="(label, value) in engines" :key="value" :value="value">{{ label }}</option></select>
            </label>
            <label>{{ t('mediaTools.language') }}
              <select v-model="language"><option v-for="code in ['auto', 'zh', 'en', 'ja', 'ko', 'es']" :key="code" :value="code">{{ t(`mediaTools.${code}`) }}</option></select>
            </label>
            <label><input v-model="words" type="checkbox" /> {{ t('mediaTools.words') }}</label>
          </template>
        </fieldset>
        <button v-if="running" class="mt-run" @click="request?.abort()">{{ t('mediaTools.cancel') }}</button>
        <button v-else class="mt-run" :disabled="blocked" @click="run"><Icon name="sparkles" size="sm" />{{ t('mediaTools.run') }}</button>
        <div v-if="allowance" class="mt-progress">
          {{ t('mediaTools.allowance') }} <strong>{{ count(allowance) }}</strong>
          <progress :aria-label="t('mediaTools.allowance')" :value="allowance.remaining" :max="allowance.limit" />
        </div>
      </aside>
      <section class="mt-panel mt-stage" :aria-busy="reading || running">
        <div v-if="running || reading" class="mt-loading" role="status">{{ t(reading ? 'mediaTools.reading' : 'mediaTools.running') }}</div>
        <template v-if="!speech">
          <div v-if="mode === 'upscale' && originalUrl && outputUrl" class="mt-compare-bar">
            <button type="button" :aria-pressed="compareMode === 'slider'" @click="compareMode = 'slider'">滑块对比</button>
            <button type="button" :aria-pressed="compareMode === 'side'" @click="compareMode = 'side'">并排对比</button>
            <small v-if="compareMode === 'slider'">{{ t('mediaTools.compareSlider') }}</small>
          </div>
          <div v-if="mode === 'upscale' && originalUrl && outputUrl && compareMode === 'slider'" class="mt-compare-stage">
            <img :src="outputUrl" :alt="t('mediaTools.result')" class="mt-compare-base" />
            <div class="mt-compare-clip" :style="{ clipPath: `inset(0 ${100 - compareSplit}% 0 0)` }">
              <img :src="originalUrl" :alt="t('mediaTools.original')" />
            </div>
            <div class="mt-compare-divider" :style="{ left: `${compareSplit}%` }" aria-hidden="true">
              <span class="mt-compare-knob">↔</span>
            </div>
            <span class="mt-compare-tag is-left">{{ t('mediaTools.original') }}</span>
            <span class="mt-compare-tag is-right">{{ upscaleScale }}x {{ t('mediaTools.result') }}</span>
            <input
              v-model.number="compareSplit"
              type="range"
              min="0"
              max="100"
              class="mt-compare-range"
              :aria-label="t('mediaTools.compareSlider')"
            />
          </div>
          <div v-else class="mt-pair">
            <figure>
              <figcaption>{{ t('mediaTools.original') }}</figcaption>
              <div class="mt-frame">
                <MaskEditor v-if="originalUrl && mode === 'inpaint'" :key="originalUrl" ref="editor" :src="originalUrl" :brush="brush" :disabled="busy" />
                <img v-else-if="originalUrl" :src="originalUrl" :alt="t('mediaTools.original')" />
                <span v-else-if="!reading">{{ t('mediaTools.empty') }}</span>
              </div>
            </figure>
            <figure>
              <figcaption>{{ t('mediaTools.result') }}</figcaption>
              <div class="mt-frame" :class="mode === 'remove-bg' && outputUrl ? `mt-bg-${background}` : ''">
                <img v-if="outputUrl" :src="outputUrl" :alt="t('mediaTools.result')" />
                <span v-else-if="!running">{{ t('mediaTools.waiting') }}</span>
              </div>
            </figure>
          </div>
          <template v-if="image">
            <div class="mt-metrics">
              <span v-if="image.model">{{ t('mediaTools.model') }} · {{ image.model }}</span>
              <span v-if="image.infer_ms != null">{{ t('mediaTools.time') }} · {{ image.infer_ms }} ms</span>
              <span v-if="image.output_size">{{ t('mediaTools.size') }} · {{ image.output_size }}</span>
              <span v-if="image.faces != null">{{ t('mediaTools.faces') }} · {{ image.faces }}</span>
            </div>
            <div class="mt-actions">
              <button class="mt-primary" @click="download(image.blob, `${mode}.png`)"><Icon name="download" size="sm" />{{ t('mediaTools.download') }}</button>
              <button v-if="onSaveToAsset" :disabled="saving || saved" @click="save(onSaveToAsset)">{{ t(saved ? 'mediaTools.saved' : 'mediaTools.save') }}</button>
              <button v-if="onAddToCanvas" :disabled="saving" @click="save(onAddToCanvas)">{{ t('mediaTools.canvas') }}</button>
            </div>
            <small v-if="canvasHint && !onAddToCanvas">{{ t('mediaTools.canvasHint') }}</small>
          </template>
        </template>
        <template v-else-if="transcript">
          <div class="mt-metrics">
            <span>{{ t('mediaTools.model') }} · {{ transcript.model }}</span>
            <span>{{ t('mediaTools.duration') }} · {{ transcript.duration_s }} s</span>
            <span>{{ t('mediaTools.time') }} · {{ transcript.infer_ms }} ms</span>
            <span v-if="transcript.rtf > 0">{{ t('mediaTools.speed') }} · {{ (1 / transcript.rtf).toFixed(1) }}×</span>
          </div>
          <div class="mt-actions">
            <button :disabled="!transcript.text" @click="copyToClipboard(transcript.text)">{{ t(copied ? 'mediaTools.copied' : 'mediaTools.copyText') }}</button>
            <button :disabled="!transcript.srt" @click="exportSrt">{{ t('mediaTools.export') }}</button>
          </div>
          <div class="mt-pair">
            <label>{{ t('mediaTools.text') }}<textarea readonly :value="transcript.text || t('mediaTools.noSpeech')" /></label>
            <label>{{ t('mediaTools.srt') }}<textarea readonly :value="transcript.srt" /></label>
          </div>
          <h3>{{ t('mediaTools.segments') }}</h3>
          <ol class="mt-segments">
            <li v-for="(segment, i) in transcript.segments" :key="i">
              <time>{{ segment.start }}–{{ segment.end }} s</time> {{ segment.text }}
              <div><small v-for="(word, j) in segment.words" :key="j">{{ word.word }} · {{ word.start }}–{{ word.end }} s</small></div>
            </li>
          </ol>
        </template>
        <div v-else-if="!running && !reading" class="mt-frame">{{ t('mediaTools.waiting') }}</div>
      </section>
    </div>
  </div>
</template>
