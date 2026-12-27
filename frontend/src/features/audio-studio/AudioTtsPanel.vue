<template>
  <div class="as-rail-body">
    <div v-if="isInitialLoading" class="as-panel-skeleton" role="status" aria-label="正在加载语音配音配置">
      <div class="as-skel-bar is-input" />
      <div class="as-skel-bar is-canvas" />
      <div class="as-skel-bar is-model" />
    </div>

    <div v-else-if="!catalog && catalogError" class="as-alert">
      模型目录暂未就绪，请点击上方「重试」重新读取。
    </div>

    <div v-else-if="catalog && (!catalog.tts_enabled || models.length === 0)" class="as-alert is-warn">
      当前账号暂无可用的按量 TTS 语音合成模型，请联系管理员配置后再试。
    </div>

    <template v-else-if="catalog">
      <!-- Voice Selector Strip -->
      <div style="display: flex; flex-direction: column; gap: 7px">
        <div class="as-section-head">
          <span>配音音色</span>
          <button type="button" class="as-delivery-toggle" @click="emit('goVoiceClone')">
            + 克隆我的声音
          </button>
        </div>

        <CharacterMentionPicker
          mode="audio"
          :disabled="submitting"
          :active-character="activeCharacter"
          @select="applyCharacterVoice"
          @clear="activeCharacter = null"
        />

        <select v-model="selectedVoiceId" class="as-select-chip" style="height: 38px; width: 100%" :disabled="submitting" aria-label="选择配音音色">
          <optgroup v-if="teamVoices.length > 0" label="团队自有声纹">
            <option v-for="v in teamVoices" :key="`t:${v.id}`" :value="v.id">
              {{ v.name }}（团队）
            </option>
          </optgroup>
          <optgroup v-if="teamSharedVoices.length > 0" label="团队成员共享">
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
          <span v-if="activeVoice?.description" class="as-meta-hint">{{ activeVoice.description }}</span>
        </div>
      </div>

      <!-- Unified Script Composer Canvas -->
      <div class="as-canvas-box">
        <div class="as-canvas-head">
          <input
            v-model="title"
            type="text"
            maxlength="80"
            class="as-inline-title"
            :disabled="submitting"
            placeholder="旁白标题（选填，留空自动按文案截取）"
          />
          <span v-if="activeModel?.supports_speed !== false" class="as-badge">{{ speed.toFixed(2) }}×</span>
        </div>

        <textarea
          v-model="text"
          class="as-canvas-textarea"
          :maxlength="maxRunes"
          :disabled="submitting"
          placeholder="输入要合成的旁白、口播脚本或商品讲解文案…"
        />

        <div class="as-canvas-toolbar">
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
          <span class="as-counter">{{ runeCount }} / {{ maxRunes }}</span>
        </div>
      </div>

      <!-- Progressive Disclosure: Speed / Format / Style Instructions -->
      <details class="as-disclosure">
        <summary>
          <span>精细控制（语速 · 格式 · 语气指令）</span>
          <span class="as-meta-hint">{{ format.toUpperCase() }}</span>
        </summary>
        <div class="as-disclosure-body">
          <div class="as-row-2">
            <label v-if="activeModel?.supports_speed !== false" style="display: flex; flex-direction: column; gap: 4px">
              <span class="as-meta-hint">语速</span>
              <select v-model.number="speed" class="as-select-chip" :disabled="submitting">
                <option :value="0.75">0.75× 舒缓</option>
                <option :value="0.9">0.90× 稳重</option>
                <option :value="1.0">1.00× 标准</option>
                <option :value="1.15">1.15× 明快</option>
                <option :value="1.3">1.30× 紧凑</option>
                <option :value="1.5">1.50× 高速</option>
              </select>
            </label>

            <label style="display: flex; flex-direction: column; gap: 4px">
              <span class="as-meta-hint">音频格式</span>
              <select v-model="format" class="as-select-chip" :disabled="submitting">
                <option value="wav">WAV 无损</option>
                <option value="mp3">MP3 通用</option>
                <option value="flac">FLAC 无损</option>
                <option value="opus">Opus 轻量</option>
              </select>
            </label>
          </div>

          <input
            v-model="instructions"
            type="text"
            maxlength="200"
            class="as-clean-input"
            :disabled="submitting"
            placeholder="语气指令（选填，例如：温柔笃定，像纪录片旁白一样略带呼吸停顿）"
          />
        </div>
      </details>

      <div v-if="errorMessage" class="as-alert is-error" role="alert">{{ errorMessage }}</div>
    </template>
  </div>

  <div v-if="!isInitialLoading && catalog?.tts_enabled && models.length > 0" class="as-rail-foot">
    <div class="as-model-field">
      <div class="as-section-head">
        <span>语音合成模型</span>
        <span v-if="models.length > 1" class="as-meta-hint">点击切换模型</span>
      </div>
      <AudioModelPicker
        v-model="selectedModelKey"
        :options="modelPickerOptions"
        aria-label="选择语音合成模型"
        :disabled="submitting"
      />
    </div>

    <button
      type="button"
      class="as-cta-btn"
      :disabled="!canSubmit || submitting"
      @click="submit"
    >
      <span>{{ submitting ? '正在合成…' : '生成语音配音' }}</span>
      <span v-if="estimate.chars > 0" class="as-cta-price">{{ formattedEstimate }}</span>
    </button>

    <div class="as-foot-meta">
      <span>预计 {{ estimate.chars }} 计费字符</span>
      <span>{{ activeModel?.char_weight_mode === 'qwen_han2' ? '汉字按 2 字符计费' : '按字符数计费' }}</span>
    </div>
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
import CharacterMentionPicker from '@/features/character-cards/CharacterMentionPicker.vue'
import type { CharacterCardBundle } from '@/types/digitalAsset'
import AudioModelPicker, { type AudioModelOption } from './AudioModelPicker.vue'

const props = defineProps<{
  catalog: AudioStudioCatalog | null
  catalogLoading?: boolean
  catalogError?: string
  preferredVoiceId?: string
  preferredInstructions?: string
}>()

const isInitialLoading = computed(() => Boolean(props.catalogLoading && !props.catalog))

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
const activeCharacter = ref<CharacterCardBundle | null>(null)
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
    label: '知识口播',
    title: '知识口播开场',
    text: '很多人做短视频总觉得画面不够高级，其实真正的分水岭，往往藏在前三秒的声画节奏里。今天用三十秒，带你拆解一条可直接复用的制作配方。',
  },
  {
    label: '电商卖点',
    title: '新品亮点口播',
    text: '轻至一百八十克，单手也能稳稳拿住。这次我们把旗舰级降噪塞进掌心大小，通勤地铁里一键安静下来，现在点击下方即可体验首发价。',
  },
  {
    label: '纪录片旁白',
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

const modelPickerOptions = computed<AudioModelOption[]>(() =>
  models.value.map(m => {
    let priceMain: string | undefined
    let priceUnit: string | undefined
    if (typeof m.price_per_request === 'number' && m.price_per_request > 0) {
      priceMain = formatAudioCost(m.price_per_request, m.currency)
      priceUnit = '/次'
    } else if (typeof m.price_per_1m_chars === 'number' && m.price_per_1m_chars > 0) {
      priceMain = formatAudioCost(m.price_per_1m_chars / 100, m.currency)
      priceUnit = '/万字'
    }
    return {
      key: modelKey(m),
      id: m.id,
      name: m.label || m.name,
      provider: m.provider,
      badge: m.recommended ? '推荐' : m.tags?.[0],
      subtitle: m.best_for || (m.supports_custom_voice ? '支持专属克隆声纹与系统音色' : '高自然度语音配音合成'),
      tags: m.tags,
      priceMain,
      priceUnit,
      recommended: m.recommended,
    }
  }),
)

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
    const matched = customVoices.value.find(v => v.id === voiceId)
    if (matched?.target_model) {
      const m = models.value.find(item => item.id.toLowerCase() === matched.target_model!.toLowerCase())
      if (m) selectedModelKey.value = modelKey(m)
    }
  },
  { immediate: true },
)

watch(
  () => props.preferredInstructions,
  (inst) => {
    if (!inst) return
    if (!instructions.value.trim()) {
      instructions.value = inst
    }
  },
  { immediate: true },
)

function applyCharacterVoice(bundle: CharacterCardBundle) {
  activeCharacter.value = bundle
  errorMessage.value = ''
  if (bundle.voice?.accessible && bundle.voice.voice_id) {
    selectedVoiceId.value = bundle.voice.voice_id
    const matched = customVoices.value.find(v => v.id === bundle.voice?.voice_id)
    if (matched?.target_model) {
      const m = models.value.find(item => item.id.toLowerCase() === matched.target_model!.toLowerCase())
      if (m) selectedModelKey.value = modelKey(m)
    }
  } else {
    errorMessage.value = `角色「${bundle.asset.name}」暂未绑定可用声纹，可在角色档案中绑定专属声纹，当前保留已选音色。`
  }
  if (bundle.voice?.style_instruction) {
    instructions.value = bundle.voice.style_instruction
  }
  if (!title.value.trim()) {
    title.value = `${bundle.asset.name} · 角色配音`
  }
}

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
