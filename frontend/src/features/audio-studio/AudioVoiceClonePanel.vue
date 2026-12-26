<template>
  <div class="as-rail-body">
    <div v-if="summaryLoading" class="as-alert">正在读取声纹配额与可用模型…</div>
    <div v-else-if="summaryError" class="as-alert is-error" role="alert">
      {{ summaryError }}
      <button type="button" class="as-btn is-sm" style="margin-left: 8px" @click="emit('refreshSummary')">重试</button>
    </div>

    <template v-else>
      <!-- Quota Meters -->
      <div class="as-quota-meter">
        <div class="as-quota-row">
          <span>个人声纹配额</span>
          <strong>{{ personalQuota.used }} / {{ personalQuota.max }}（剩余 {{ personalQuota.remaining }}）</strong>
        </div>
        <div class="as-quota-track">
          <div class="as-quota-fill" :style="{ transform: `scaleX(${personalPct / 100})` }" />
        </div>
        <template v-if="teamQuota">
          <div class="as-quota-row" style="margin-top: 6px">
            <span>团队「{{ teamQuota.team_name }}」共享池</span>
            <strong>{{ teamQuota.team_used }} / {{ teamQuota.team_max }}（可用 {{ teamQuota.team_available }}）</strong>
          </div>
          <div class="as-quota-track">
            <div class="as-quota-fill" :style="{ transform: `scaleX(${teamPct / 100})` }" />
          </div>
        </template>
      </div>

      <!-- Scope -->
      <div class="as-field">
        <span class="as-field-head">
          <span>声纹归属池</span>
          <span class="as-field-meta">团队声纹全员可复用</span>
        </span>
        <div class="as-sub-switch is-3" role="radiogroup" aria-label="声纹归属池">
          <button type="button" class="as-sub-btn" :class="{ 'is-active': scope === 'auto' }" @click="scope = 'auto'">
            自动优选
          </button>
          <button type="button" class="as-sub-btn" :class="{ 'is-active': scope === 'personal' }" @click="scope = 'personal'">
            个人私密
          </button>
          <button
            type="button"
            class="as-sub-btn"
            :class="{ 'is-active': scope === 'team' }"
            :disabled="!teamQuota"
            @click="scope = 'team'"
          >
            团队共享
          </button>
        </div>
      </div>

      <!-- Target model & Language -->
      <div class="as-row-2">
        <label class="as-field">
          <span class="as-field-head"><span>目标克隆模型</span></span>
          <select v-model="targetModel" class="as-select" :disabled="submitting || models.length === 0">
            <option v-for="m in models" :key="m.id" :value="m.id">{{ m.name || m.id }}</option>
          </select>
        </label>

        <label class="as-field">
          <span class="as-field-head"><span>样本语种</span></span>
          <select v-model="language" class="as-select" :disabled="submitting">
            <option value="zh">中文</option>
            <option value="en">英文</option>
            <option value="ja">日语</option>
            <option value="ko">韩语</option>
            <option value="yue">粤语</option>
          </select>
        </label>
      </div>

      <!-- Name & Description -->
      <label class="as-field">
        <span class="as-field-head">
          <span>音色名称</span>
          <span class="as-field-meta">必填</span>
        </span>
        <input
          v-model.trim="preferredName"
          type="text"
          maxlength="64"
          class="as-input"
          :disabled="submitting"
          placeholder="例如：品牌主讲人-沉稳男声"
        />
      </label>

      <label class="as-field">
        <span class="as-field-head"><span>音色备注（选填）</span></span>
        <input
          v-model.trim="description"
          type="text"
          maxlength="160"
          class="as-input"
          :disabled="submitting"
          placeholder="记录使用场景或说话风格，方便后续筛选"
        />
      </label>

      <!-- Sample audio upload + Browser microphone recorder -->
      <div class="as-field">
        <span class="as-field-head">
          <span>人声样本（推荐 10–30 秒安静无背景乐干声）</span>
          <span class="as-field-meta">WAV / MP3 / M4A ≤ 10MB</span>
        </span>

        <label class="as-dropzone" @dragover.prevent @drop.prevent="onDropFile">
          <input type="file" accept="audio/*,.wav,.mp3,.m4a,.flac,.ogg" :disabled="submitting || recording" @change="onPickFile" />
          <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M12 3v12m0-12-4 4m4-4 4 4" /><path d="M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2" />
          </svg>
          <strong>{{ sampleFile ? sampleFile.name : '点击选择或拖放本地音频文件' }}</strong>
          <small>{{ sampleFile ? `${(sampleFile.size / 1024).toFixed(0)} KB · 已就绪` : '建议清晰单人朗读，避免混响与 BGM' }}</small>
        </label>

        <div class="as-mic-row">
          <div style="display: flex; align-items: center; gap: 7px; font-size: 12px; color: var(--lg-ink-2)">
            <span v-if="recording" class="as-rec-dot" aria-hidden="true" />
            <span v-if="recording">正在录制麦克风样本 · {{ recordSeconds }}s</span>
            <span v-else>也可以直接使用本机麦克风现场录制</span>
          </div>
          <button
            type="button"
            class="as-btn is-sm"
            :class="{ 'is-danger': recording }"
            :disabled="submitting"
            @click="toggleRecording"
          >
            {{ recording ? '停止并转 WAV' : '开始录音' }}
          </button>
        </div>

        <audio v-if="samplePreviewUrl" :src="samplePreviewUrl" controls preload="metadata" style="width: 100%; height: 34px" />
      </div>

      <!-- Consent -->
      <label class="as-consent-label">
        <input v-model="consentConfirmed" type="checkbox" :disabled="submitting" />
        <span>我已确认该声音样本为本人录制或已获得声音权利人的明确合法授权，同意仅用于合规配音创作。</span>
      </label>

      <div v-if="errorMessage" class="as-alert is-error" role="alert">{{ errorMessage }}</div>
      <div v-if="successMessage" class="as-alert is-ok" role="status">{{ successMessage }}</div>
    </template>
  </div>

  <div class="as-rail-foot">
    <div class="as-quote-summary">
      <span v-if="quoting">正在核算声纹克隆报价…</span>
      <span v-else-if="quote">
        单次创建
        <strong>{{ quote.estimated_cost <= 0 ? '免费' : formatAudioCost(quote.estimated_cost, quote.currency) }}</strong>
        · {{ quote.owner_scope === 'team' ? '团队公账' : '个人永久余额' }}
      </span>
      <span v-else class="as-field-meta">请先选择可用克隆模型</span>
    </div>
    <div v-if="quote?.billing && quote.billing.sufficient === false" class="as-alert is-warn">
      {{ quote.billing.message || '当前配额或永久余额不足，请调整归属池或充值后再试。' }}
    </div>
    <button
      type="button"
      class="as-btn is-primary"
      :disabled="!canSubmit || submitting"
      @click="submit"
    >
      {{ submitting ? '正在克隆并建档声纹…' : '确认创建专属声纹' }}
    </button>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { formatAudioCost } from '@/features/creative-canvas/audioApi'
import { createCanvasUuid } from '@/features/creative-canvas/document'
import { getApiErrorMessage } from '@/features/creative-canvas/api'
import {
  customVoiceStudioApi,
  normalizeSummaryModels,
  transcodeBlobToWavFile,
  type CustomVoiceEnrollQuote,
  type CustomVoiceRecord,
  type CustomVoiceSummary,
  type VoiceEnrollScope,
} from './voiceApi'

const props = defineProps<{
  summary: CustomVoiceSummary | null
  summaryLoading: boolean
  summaryError: string
}>()

const emit = defineEmits<{
  enrolled: [voice: CustomVoiceRecord]
  refreshSummary: []
}>()

const models = computed(() => normalizeSummaryModels(props.summary))
const personalQuota = computed(() => {
  const q = props.summary?.personal_quota ?? props.summary?.personal
  if (q) return q
  const max = props.summary?.max_voices ?? 0
  const used = props.summary?.used_voices ?? 0
  const remaining = props.summary?.remaining_voices ?? Math.max(0, max - used)
  return { max, used, remaining }
})
const teamQuota = computed(() => props.summary?.team_quota ?? props.summary?.team ?? null)
const personalPct = computed(() => (personalQuota.value.max > 0 ? Math.min(100, Math.round((personalQuota.value.used / personalQuota.value.max) * 100)) : 0))
const teamPct = computed(() => (teamQuota.value && teamQuota.value.team_max > 0 ? Math.min(100, Math.round((teamQuota.value.team_used / teamQuota.value.team_max) * 100)) : 0))

const scope = ref<VoiceEnrollScope>('auto')
const targetModel = ref('')
const language = ref('zh')
const preferredName = ref('')
const description = ref('')
const sampleFile = ref<File | null>(null)
const samplePreviewUrl = ref('')
const consentConfirmed = ref(false)

const quoting = ref(false)
const quote = ref<CustomVoiceEnrollQuote | null>(null)
const submitting = ref(false)
const errorMessage = ref('')
const successMessage = ref('')

// Microphone recorder state
const recording = ref(false)
const recordSeconds = ref(0)
let mediaRecorder: MediaRecorder | null = null
let mediaStream: MediaStream | null = null
let recordChunks: Blob[] = []
let recordTimer: ReturnType<typeof setInterval> | null = null
let quoteAbort: AbortController | null = null

watch(
  models,
  (list) => {
    if (!targetModel.value && list.length > 0) {
      targetModel.value = props.summary?.default_model || list[0]!.id
    }
  },
  { immediate: true },
)

async function refreshQuote() {
  if (!targetModel.value) {
    quote.value = null
    return
  }
  quoteAbort?.abort()
  quoteAbort = new AbortController()
  quoting.value = true
  try {
    quote.value = await customVoiceStudioApi.quoteEnroll(
      { target_model: targetModel.value, scope: scope.value },
      quoteAbort.signal,
    )
  } catch {
    if (!quoteAbort.signal.aborted) quote.value = null
  } finally {
    quoting.value = false
  }
}

watch([targetModel, scope, () => props.summary], () => {
  void refreshQuote()
}, { immediate: true })

function setSample(file: File | null) {
  if (samplePreviewUrl.value) {
    URL.revokeObjectURL(samplePreviewUrl.value)
    samplePreviewUrl.value = ''
  }
  sampleFile.value = file
  if (file) {
    samplePreviewUrl.value = URL.createObjectURL(file)
  }
}

function onPickFile(event: Event) {
  const input = event.target as HTMLInputElement
  const f = input.files?.[0]
  input.value = ''
  if (!f) return
  if (f.size > 15 * 1024 * 1024) {
    errorMessage.value = '音频样本不能超过 15 MB，请裁剪后重试。'
    return
  }
  errorMessage.value = ''
  setSample(f)
}

function onDropFile(event: DragEvent) {
  const f = event.dataTransfer?.files?.[0]
  if (!f) return
  if (f.size > 15 * 1024 * 1024) {
    errorMessage.value = '音频样本不能超过 15 MB，请裁剪后重试。'
    return
  }
  errorMessage.value = ''
  setSample(f)
}

function stopMediaTracks() {
  if (recordTimer) {
    clearInterval(recordTimer)
    recordTimer = null
  }
  mediaStream?.getTracks().forEach(t => t.stop())
  mediaStream = null
  mediaRecorder = null
  recording.value = false
}

async function toggleRecording() {
  if (recording.value) {
    mediaRecorder?.stop()
    return
  }
  if (!navigator.mediaDevices?.getUserMedia || typeof MediaRecorder === 'undefined') {
    errorMessage.value = '当前浏览器不支持麦克风录制，请改为上传本地音频文件。'
    return
  }
  errorMessage.value = ''
  try {
    mediaStream = await navigator.mediaDevices.getUserMedia({ audio: true })
    recordChunks = []
    recordSeconds.value = 0
    const recorder = new MediaRecorder(mediaStream)
    mediaRecorder = recorder
    recorder.ondataavailable = (e) => {
      if (e.data && e.data.size > 0) recordChunks.push(e.data)
    }
    recorder.onstop = async () => {
      const blob = new Blob(recordChunks, { type: recorder.mimeType || 'audio/webm' })
      stopMediaTracks()
      try {
        const wavFile = await transcodeBlobToWavFile(blob, `voice-sample-${Date.now()}.wav`)
        setSample(wavFile)
      } catch {
        setSample(new File([blob], `voice-sample-${Date.now()}.webm`, { type: blob.type || 'audio/webm' }))
      }
    }
    recorder.start()
    recording.value = true
    recordTimer = setInterval(() => {
      recordSeconds.value += 1
      if (recordSeconds.value >= 30 && mediaRecorder?.state === 'recording') {
        mediaRecorder.stop()
      }
    }, 1000)
  } catch {
    stopMediaTracks()
    errorMessage.value = '未能获取麦克风权限，请在浏览器地址栏允许麦克风访问或上传本地音频。'
  }
}

const canSubmit = computed(() => {
  if (!targetModel.value || !preferredName.value.trim() || !sampleFile.value || !consentConfirmed.value) return false
  if (quote.value?.billing?.sufficient === false) return false
  return true
})

async function submit() {
  if (!canSubmit.value || !sampleFile.value || submitting.value) return
  submitting.value = true
  errorMessage.value = ''
  successMessage.value = ''
  try {
    const voice = await customVoiceStudioApi.enroll({
      file: sampleFile.value,
      target_model: targetModel.value,
      preferred_name: preferredName.value.trim(),
      language: language.value,
      description: description.value.trim() || undefined,
      scope: scope.value,
      consent_confirmed: true,
      idempotency_key: `web-voice-${createCanvasUuid()}`,
    })
    successMessage.value = `声纹「${voice.preferred_name || voice.name || preferredName.value}」创建成功，现在即可用于配音！`
    preferredName.value = ''
    description.value = ''
    setSample(null)
    emit('enrolled', voice)
  } catch (err) {
    errorMessage.value = getApiErrorMessage(err, '声纹克隆失败，请检查音频样本清晰度与配额余额后重试')
  } finally {
    submitting.value = false
  }
}

onBeforeUnmount(() => {
  quoteAbort?.abort()
  stopMediaTracks()
  if (samplePreviewUrl.value) URL.revokeObjectURL(samplePreviewUrl.value)
})
</script>
