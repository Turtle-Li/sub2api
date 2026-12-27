<template>
  <div class="as-rail-body">
    <div v-if="summaryLoading" class="as-alert">正在读取声纹配额与可用模型…</div>
    <div v-else-if="summaryError" class="as-alert is-error" role="alert">
      {{ summaryError }}
      <button type="button" class="as-icon-btn" style="margin-left: 8px" @click="emit('refreshSummary')">重试</button>
    </div>

    <template v-else>
      <!-- Compact Quota Capsule Strip -->
      <div class="as-quota-strip">
        <div class="as-quota-chip">
          <span>个人配额</span>
          <strong>{{ personalQuota.used }} / {{ personalQuota.max }}</strong>
        </div>
        <div v-if="teamQuota" class="as-quota-chip">
          <span>{{ teamQuota.team_name }}</span>
          <strong>{{ teamQuota.team_used }} / {{ teamQuota.team_max }}</strong>
        </div>
      </div>

      <!-- Scope Switch -->
      <div class="as-seg is-3" role="radiogroup" aria-label="声纹归属池">
        <button type="button" class="as-seg-btn" :class="{ 'is-active': scope === 'auto' }" @click="scope = 'auto'">
          自动优选
        </button>
        <button type="button" class="as-seg-btn" :class="{ 'is-active': scope === 'personal' }" @click="scope = 'personal'">
          个人私密
        </button>
        <button
          type="button"
          class="as-seg-btn"
          :class="{ 'is-active': scope === 'team' }"
          :disabled="!teamQuota"
          @click="scope = 'team'"
        >
          团队共享
        </button>
      </div>

      <!-- Acoustic Capture Deck (Mic Record + Drag/Drop Audio Unified) -->
      <div
        class="as-capture-deck"
        :class="{ 'is-recording': recording }"
        @dragover.prevent
        @drop.prevent="onDropFile"
      >
        <button
          type="button"
          class="as-mic-orb"
          :class="{ 'is-recording': recording }"
          :disabled="submitting"
          :aria-label="recording ? '停止录音' : '开始现场录音'"
          @click="toggleRecording"
        >
          <svg v-if="recording" width="22" height="22" viewBox="0 0 24 24" fill="currentColor">
            <rect x="6" y="6" width="12" height="12" rx="2.5" />
          </svg>
          <svg v-else width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 2a3 3 0 0 0-3 3v7a3 3 0 0 0 6 0V5a3 3 0 0 0-3-3Z" />
            <path d="M19 10v2a7 7 0 0 1-14 0v-2" /><line x1="12" x2="12" y1="19" y2="22" />
          </svg>
        </button>

        <div class="as-capture-title">
          <template v-if="recording">正在采集人声 · {{ String(recordSeconds).padStart(2, '0') }}s / 30s</template>
          <template v-else-if="sampleFile">{{ sampleFile.name }}</template>
          <template v-else>点击麦克风直录，或拖放音频样本</template>
        </div>

        <div class="as-capture-sub">
          <template v-if="recording">再次点击停止并自动无损转为 16-bit WAV</template>
          <template v-else-if="sampleFile">{{ (sampleFile.size / 1024).toFixed(0) }} KB · 已就绪</template>
          <template v-else>推荐 10–30 秒安静无背景乐干声 · WAV / MP3 / M4A ≤ 10MB</template>
        </div>

        <div class="as-chip-row" style="justify-content: center">
          <label class="as-upload-trigger">
            <input type="file" accept="audio/*,.wav,.mp3,.m4a,.flac,.ogg" :disabled="submitting || recording" @change="onPickFile" />
            <span>{{ sampleFile ? '更换样本文件' : '选择本地音频' }}</span>
          </label>
          <button v-if="sampleFile && !recording" type="button" class="as-chip" @click="setSample(null)">
            清除
          </button>
        </div>

        <audio v-if="samplePreviewUrl" :src="samplePreviewUrl" controls preload="metadata" style="width: 100%; height: 34px; margin-top: 2px" />
      </div>

      <!-- Compact Metadata Inputs -->
      <input
        v-model.trim="preferredName"
        type="text"
        maxlength="64"
        class="as-clean-input"
        :disabled="submitting"
        placeholder="音色名称（必填，例如：品牌主讲人-沉稳男声）"
      />

      <div class="as-model-field">
        <div class="as-section-head">
          <span>目标克隆模型</span>
          <span v-if="models.length > 1" class="as-meta-hint">点击切换模型</span>
        </div>
        <AudioModelPicker
          v-model="targetModel"
          :options="modelPickerOptions"
          aria-label="选择目标克隆模型"
          placeholder="暂无可用克隆模型"
          :disabled="submitting || models.length === 0"
        />
      </div>

      <label class="as-inline-field">
        <span class="as-section-head"><span>样本语种</span></span>
        <select v-model="language" class="as-select-chip" style="width: 100%; height: 36px" aria-label="样本语种" :disabled="submitting">
          <option value="zh">中文（普通话）</option>
          <option value="en">英文</option>
          <option value="yue">粤语</option>
          <option value="ja">日语</option>
          <option value="ko">韩语</option>
        </select>
      </label>

      <input
        v-model.trim="description"
        type="text"
        maxlength="160"
        class="as-clean-input"
        :disabled="submitting"
        placeholder="备注适用场景或风格（选填）"
      />

      <label class="as-consent-row">
        <input v-model="consentConfirmed" type="checkbox" :disabled="submitting" />
        <span>确认该声音样本为本人录制或已获权利人合法授权，仅用于合规配音创作。</span>
      </label>

      <div v-if="errorMessage" class="as-alert is-error" role="alert">{{ errorMessage }}</div>
      <div v-if="successMessage" class="as-alert is-ok" role="status">{{ successMessage }}</div>

      <!-- One-Click Bind Newly Cloned Voice to IP Character Card -->
      <div v-if="lastEnrolledVoice" class="as-bind-char-card" data-testid="voice-clone-bind-character">
        <div class="as-bind-char-head">
          <strong>将声纹「{{ lastEnrolledVoice.preferred_name || lastEnrolledVoice.name }}」绑定到 IP 角色卡</strong>
          <small>绑定后可在配音、数字人与 AI 导演中一键召唤此声纹</small>
        </div>
        <CharacterMentionPicker
          mode="audio"
          label="+ 选择目标角色卡"
          :disabled="bindingCharacter"
          :applying="bindingCharacter"
          @select="bindVoiceToCharacter"
        />
        <p v-if="bindMessage" class="as-bind-char-msg" :class="{ 'is-error': bindError }" role="status">{{ bindMessage }}</p>
      </div>
    </template>
  </div>

  <div class="as-rail-foot">
    <div v-if="quote?.billing && quote.billing.sufficient === false" class="as-alert is-warn">
      {{ quote.billing.message || '当前配额或永久余额不足，请调整归属池或充值后再试。' }}
    </div>

    <button
      type="button"
      class="as-cta-btn"
      :disabled="!canSubmit || submitting"
      @click="submit"
    >
      <span>{{ submitting ? '正在克隆并建档…' : '创建专属克隆声纹' }}</span>
      <span v-if="quote" class="as-cta-price">
        {{ quote.estimated_cost <= 0 ? '免费' : formatAudioCost(quote.estimated_cost, quote.currency) }}
      </span>
    </button>

    <div class="as-foot-meta">
      <span>{{ quoting ? '实时核算声纹报价…' : quote ? (quote.owner_scope === 'team' ? '团队公账结算 · 全员可复用' : '个人永久余额 · 仅本人可见') : '请先选择克隆模型' }}</span>
      <span>幂等防重扣</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { formatAudioCost } from '@/features/creative-canvas/audioApi'
import { createCanvasUuid } from '@/features/creative-canvas/document'
import { getApiErrorMessage } from '@/features/creative-canvas/api'
import { digitalAssetAPI } from '@/api/digitalAsset'
import CharacterMentionPicker from '@/features/character-cards/CharacterMentionPicker.vue'
import type { CharacterCardBundle } from '@/types/digitalAsset'
import {
  customVoiceStudioApi,
  normalizeSummaryModels,
  transcodeBlobToWavFile,
  type CustomVoiceEnrollQuote,
  type CustomVoiceRecord,
  type CustomVoiceSummary,
  type VoiceEnrollScope,
} from './voiceApi'
import AudioModelPicker, { type AudioModelOption } from './AudioModelPicker.vue'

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
const modelPickerOptions = computed<AudioModelOption[]>(() =>
  models.value.map(m => ({
    key: m.id,
    id: m.id,
    name: m.name || m.id,
    provider: m.provider || 'qwen',
    badge: m.id === props.summary?.default_model ? '推荐' : undefined,
    subtitle: '高保真声纹提取与跨文本音色复刻',
    priceMain:
      typeof m.enrollment_price === 'number'
        ? m.enrollment_price <= 0
          ? '免费'
          : formatAudioCost(m.enrollment_price, m.currency)
        : undefined,
    priceUnit: typeof m.enrollment_price === 'number' && m.enrollment_price > 0 ? '/次' : undefined,
  })),
)
const personalQuota = computed(() => {
  const q = props.summary?.personal_quota ?? props.summary?.personal
  if (q) return q
  const max = props.summary?.max_voices ?? 0
  const used = props.summary?.used_voices ?? 0
  const remaining = props.summary?.remaining_voices ?? Math.max(0, max - used)
  return { max, used, remaining }
})
const teamQuota = computed(() => props.summary?.team_quota ?? props.summary?.team ?? null)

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

const lastEnrolledVoice = ref<CustomVoiceRecord | null>(null)
const bindingCharacter = ref(false)
const bindMessage = ref('')
const bindError = ref(false)

async function bindVoiceToCharacter(bundle: CharacterCardBundle) {
  const voice = lastEnrolledVoice.value
  if (!voice?.voice_id || bindingCharacter.value) return
  bindingCharacter.value = true
  bindMessage.value = ''
  bindError.value = false
  try {
    // Ensure corresponding voice asset record is discovered if synced so Verify passes cleanly
    const voiceAssets = await digitalAssetAPI.listUsable({ type: 'voice', limit: 60 }).catch(() => [])
    const matchedAsset = voiceAssets.find(item => item.source_ref_id === voice.voice_id)
    const nextSpec: Record<string, unknown> = {
      ...(bundle.asset.spec || {}),
      bound_voice_id: voice.voice_id,
      bound_voice_name: voice.preferred_name || voice.name || voice.voice_id,
      ...(matchedAsset ? { bound_voice_asset_id: matchedAsset.id } : {}),
    }
    await digitalAssetAPI.updateAsset(bundle.asset.id, { spec: nextSpec })
    const token = bundle.mention_token || `@${bundle.handle || bundle.asset.name}`
    bindMessage.value = `已成功将声纹绑定至角色 ${token}！`
  } catch (err) {
    bindError.value = true
    bindMessage.value = getApiErrorMessage(err, '绑定角色卡失败，请前往角色卡抽屉手动绑定。')
  } finally {
    bindingCharacter.value = false
  }
}

async function submit() {
  if (!canSubmit.value || !sampleFile.value || submitting.value) return
  submitting.value = true
  errorMessage.value = ''
  successMessage.value = ''
  bindMessage.value = ''
  bindError.value = false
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
    lastEnrolledVoice.value = voice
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

<style scoped>
.as-bind-char-card {
  display: grid;
  gap: 8px;
  padding: 10px 12px;
  border-radius: 12px;
  border: 1px solid rgba(20, 184, 166, 0.28);
  background: rgba(20, 184, 166, 0.08);
}
.as-bind-char-head {
  display: grid;
  gap: 2px;
}
.as-bind-char-head strong {
  font-size: 0.78rem;
}
.as-bind-char-head small {
  font-size: 0.7rem;
  opacity: 0.75;
}
.as-bind-char-msg {
  margin: 0;
  font-size: 0.74rem;
  color: #14b8a6;
}
.as-bind-char-msg.is-error {
  color: #f43f5e;
}
</style>
