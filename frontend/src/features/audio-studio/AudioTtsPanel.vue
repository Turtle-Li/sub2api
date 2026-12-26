<template>
  <div class="as-rail-body">
    <div v-if="!catalog?.tts_enabled || models.length === 0" class="as-alert is-warn">
      当前账号暂无可用的按量 TTS 语音合成模型。请联系管理员配置 TTS 模型分组后再试。
    </div>

    <template v-else>
      <label class="as-field">
        <span class="as-field-head">
          <span>合成模型</span>
          <span v-if="activeModel" class="as-field-meta">
            {{ activeModel.char_weight_mode === 'qwen_han2' ? '汉字按 2 字符计费' : '按字符数计费' }}
          </span>
        </span>
        <select v-model="selectedModelKey" class="as-select" :disabled="submitting">
          <option v-for="m in models" :key="modelKey(m)" :value="modelKey(m)">
            {{ m.name }}{{ m.group_name ? ` · ${m.group_name}` : '' }}
          </option>
        </select>
      </label>

      <div class="as-field">
        <div class="as-field-head">
          <span>选择音色</span>
          <button type="button" class="as-chip" @click="emit('goVoiceClone')">
            克隆我的音色
          </button>
        </div>
        <select v-model="selectedVoiceId" class="as-select" :disabled="submitting">
          <optgroup v-if="teamVoices.length > 0" label="团队自有声纹">
            <option v-for="v in teamVoices" :key="`t:${v.id}`" :value="v.id">
              {{ v.name }}（团队）
            </option>
          </optgroup>
          <optgroup v-if="teamSharedVoices.length > 0" label="团队成员共享声纹">
            <option v-for="v in teamSharedVoices" :key="`ts:${v.id}`" :value="v.id">
              {{ v.name }}（共享）
            </option>
          </optgroup>
          <optgroup v-if="personalVoices.length > 0" label="我的个人声纹">
            <option v-for="v in personalVoices" :key="`p:${v.id}`" :value="v.id">
              {{ v.name }}（个人）
            </option>
          </optgroup>
          <optgroup label="系统精选音色">
            <option v-for="v in systemVoices" :key="`s:${v.id}`" :value="v.id">
              {{ v.name }}{{ v.description ? ` · ${v.description}` : '' }}
            </option>
          </optgroup>
        </select>
        <div v-if="activeVoice?.tags?.length || activeVoice?.description" class="as-chip-row">
          <span v-for="tag in activeVoice.tags || []" :key="tag" class="as-badge is-accent">{{ tag }}</span>
          <span v-if="activeVoice?.description" class="as-field-meta">{{ activeVoice.description }}</span>
        </div>
      </div>

      <div class="as-row-2">
        <label v-if="activeModel?.supports_speed !== false" class="as-field">
          <span class="as-field-head">
            <span>语速</span>
            <span class="as-field-meta">{{ speed.toFixed(2) }}x</span>
          </span>
          <select v-model.number="speed" class="as-select" :disabled="submitting">
            <option :value="0.75">0.75x 舒缓叙事</option>
            <option :value="0.9">0.90x 稳重讲解</option>
            <option :value="1.0">1.00x 标准语速</option>
            <option :value="1.15">1.15x 短视频明快</option>
            <option :value="1.3">1.30x 紧凑口播</option>
            <option :value="1.5">1.50x 高速播报</option>
          </select>
        </label>

        <label class="as-field">
          <span class="as-field-head"><span>输出格式</span></span>
          <select v-model="format" class="as-select" :disabled="submitting">
            <option value="wav">WAV（无损 / 数字人推荐）</option>
            <option value="mp3">MP3（轻量通用）</option>
            <option value="flac">FLAC（无损压缩）</option>
            <option value="opus">Opus（低体积流式）</option>
          </select>
        </label>
      </div>

      <label class="as-field">
        <span class="as-field-head">
          <span>配音文案</span>
          <span class="as-field-meta">{{ runeCount }} / {{ maxRunes }} 字</span>
        </span>
        <textarea
          v-model="text"
          class="as-textarea"
          rows="5"
          :maxlength="maxRunes"
          :disabled="submitting"
          placeholder="输入要合成的旁白、口播脚本或商品讲解文案…"
        />
        <div class="as-chip-row">
          <button
            v-for="sample in sampleScripts"
            :key="sample.label"
            type="button"
            class="as-chip"
            :disabled="submitting"
            @click="applySample(sample)"
          >
            {{ sample.label }}
          </button>
        </div>
      </label>

      <label class="as-field">
        <span class="as-field-head">
          <span>作品标题（选填）</span>
          <span class="as-field-meta">留空自动按文案截取</span>
        </span>
        <input
          v-model="title"
          type="text"
          maxlength="80"
          class="as-input"
          :disabled="submitting"
          placeholder="例如：新品发布开场旁白"
        />
      </label>

      <label class="as-field">
        <span class="as-field-head">
          <span>情感 / 语气指令（选填）</span>
          <span class="as-field-meta">部分模型支持</span>
        </span>
        <input
          v-model="instructions"
          type="text"
          maxlength="200"
          class="as-input"
          :disabled="submitting"
          placeholder="例如：温柔笃定，像纪录片旁白一样略带呼吸停顿"
        />
      </label>

      <div v-if="errorMessage" class="as-alert is-error" role="alert">{{ errorMessage }}</div>
    </template>
  </div>

  <div v-if="catalog?.tts_enabled && models.length > 0" class="as-rail-foot">
    <div class="as-quote-summary">
      <span>预计 {{ estimate.chars }} 计费字符 · <strong>{{ formattedEstimate }}</strong></span>
      <span class="as-field-meta">仅永久余额</span>
    </div>
    <button
      type="button"
      class="as-btn is-primary"
      :disabled="!canSubmit || submitting"
      @click="submit"
    >
      {{ submitting ? '正在合成语音…' : '生成语音配音' }}
    </button>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  audioStudioApi,
  estimateTTSCost,
  formatAudioCost,
  type AudioStudioCatalog,
  type AudioStudioModel,
  type AudioStudioVoiceOption,
  type CanvasAudioAsset,
} from '@/features/creative-canvas/audioApi'
import { createCanvasUuid } from '@/features/creative-canvas/document'
import { getApiErrorMessage } from '@/features/creative-canvas/api'

const props = defineProps<{
  catalog: AudioStudioCatalog | null
  preferredVoiceId?: string
}>()

const emit = defineEmits<{
  created: [asset: CanvasAudioAsset]
  goVoiceClone: []
}>()

const models = computed(() => props.catalog?.models ?? [])
const systemVoices = computed(() => props.catalog?.system_voices ?? [])
const customVoices = computed(() => props.catalog?.custom_voices ?? [])
const teamVoices = computed(() => customVoices.value.filter(v => v.owner_scope === 'team'))
const teamSharedVoices = computed(() => customVoices.value.filter(v => v.owner_scope === 'team_shared'))
const personalVoices = computed(() => customVoices.value.filter(v => !v.owner_scope || v.owner_scope === 'personal'))

const selectedModelKey = ref('')
const selectedVoiceId = ref('')
const speed = ref(1.0)
const format = ref<'wav' | 'mp3' | 'flac' | 'opus'>('wav')
const text = ref('')
const title = ref('')
const instructions = ref('')
const submitting = ref(false)
const errorMessage = ref('')

const maxRunes = computed(() => props.catalog?.max_text_runes || 2000)
const runeCount = computed(() => Array.from(text.value).length)

const sampleScripts = [
  {
    label: '知识口播示例',
    title: '知识口播开场',
    text: '很多人做短视频总觉得画面不够高级，其实真正的分水岭，往往藏在前三秒的声画节奏里。今天用三十秒，带你拆解一条可直接复用的制作配方。',
  },
  {
    label: '电商带货示例',
    title: '新品亮点口播',
    text: '轻至一百八十克，单手也能稳稳拿住。这次我们把旗舰级降噪塞进掌心大小，通勤地铁里一键安静下来，现在点击下方即可体验首发价。',
  },
  {
    label: '纪录片旁白示例',
    title: '人文纪录片旁白',
    text: '清晨五点半，山谷里的薄雾还未散去。老匠人推开木门，第一缕阳光刚好落在案头那块温润的青瓷之上。',
  },
] as const

function modelKey(m: AudioStudioModel): string {
  return `${m.group_id ?? 0}:${m.id}`
}

const activeModel = computed<AudioStudioModel | null>(() => {
  return models.value.find(m => modelKey(m) === selectedModelKey.value) ?? models.value[0] ?? null
})

const allVoices = computed<readonly AudioStudioVoiceOption[]>(() => [
  ...customVoices.value,
  ...systemVoices.value,
])

const activeVoice = computed(() => allVoices.value.find(v => v.id === selectedVoiceId.value) ?? null)

watch(
  () => props.catalog,
  (cat) => {
    if (!cat) return
    if (!selectedModelKey.value && cat.models.length > 0) {
      selectedModelKey.value = modelKey(cat.models[0]!)
    }
    if (!selectedVoiceId.value) {
      selectedVoiceId.value = cat.custom_voices[0]?.id || cat.system_voices[0]?.id || 'Cherry'
    }
  },
  { immediate: true },
)

watch(
  () => props.preferredVoiceId,
  (voiceId) => {
    if (!voiceId) return
    selectedVoiceId.value = voiceId
    // If this custom voice specifies a target_model, align model automatically.
    const matched = customVoices.value.find(v => v.id === voiceId)
    if (matched?.target_model) {
      const m = models.value.find(item => item.id.toLowerCase() === matched.target_model!.toLowerCase())
      if (m) selectedModelKey.value = modelKey(m)
    }
  },
  { immediate: true },
)

const estimate = computed(() => estimateTTSCost(activeModel.value, text.value))
const formattedEstimate = computed(() => formatAudioCost(estimate.value.cost, estimate.value.currency))

const canSubmit = computed(() => {
  return Boolean(activeModel.value && text.value.trim().length > 0 && runeCount.value <= maxRunes.value)
})

function applySample(sample: (typeof sampleScripts)[number]) {
  text.value = sample.text
  if (!title.value.trim()) title.value = sample.title
  errorMessage.value = ''
}

async function submit() {
  if (!canSubmit.value || !activeModel.value || submitting.value) return
  submitting.value = true
  errorMessage.value = ''
  try {
    const asset = await audioStudioApi.generateTTS({
      model: activeModel.value.id,
      group_id: activeModel.value.group_id,
      voice: selectedVoiceId.value || undefined,
      text: text.value.trim(),
      speed: activeModel.value.supports_speed !== false ? speed.value : undefined,
      format: format.value,
      title: title.value.trim() || undefined,
      instructions: instructions.value.trim() || undefined,
      request_id: createCanvasUuid(),
    })
    emit('created', asset)
  } catch (err) {
    errorMessage.value = getApiErrorMessage(err, '语音合成失败，请检查余额或稍后重试')
  } finally {
    submitting.value = false
  }
}
</script>
