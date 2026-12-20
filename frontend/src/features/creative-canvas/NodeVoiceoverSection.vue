<template>
  <section class="cc-vo-section" aria-label="旁白与 TTS 配音">
    <div class="cc-kv-label-row">
      <label :for="inputId"><b>旁白与字幕文案</b></label>
      <span class="cc-vo-char-count">{{ narrationLength }} / 600</span>
    </div>

    <textarea
      :id="inputId"
      class="cc-textarea"
      rows="3"
      maxlength="600"
      placeholder="输入该镜头的中文旁白或台词（可用于 TTS 配音与后续成片字幕）…"
      :value="narration || ''"
      @input="emit('updateNarration', nodeId, ($event.target as HTMLTextAreaElement).value)"
      @blur="emit('commitEdit')"
    />

    <div v-if="voiceoverAudioId" class="cc-vo-player-card">
      <div class="cc-vo-player-head">
        <span class="cc-pill is-ready">已配音</span>
        <span v-if="assetDurationLabel" class="cc-vo-meta">{{ assetDurationLabel }}</span>
        <span v-if="assetVoiceLabel" class="cc-vo-meta">{{ assetVoiceLabel }}</span>
        <button
          type="button"
          class="cc-vo-clear-btn"
          title="清除当前配音绑定"
          @click="emit('setVoiceoverAudio', nodeId, null)"
        >
          移除
        </button>
      </div>
      <div v-if="audioLoading" class="cc-vo-meta">正在加载试听音频…</div>
      <div v-else-if="audioError" class="cc-vo-err" role="alert">{{ audioError }}</div>
      <audio
        v-else-if="audioUrl"
        class="cc-vo-audio"
        controls
        preload="metadata"
        :src="audioUrl"
      />
    </div>

    <div class="cc-vo-actions">
      <button
        type="button"
        class="cc-btn is-sm"
        :class="{ 'is-primary': !voiceoverAudioId && hasNarration }"
        :disabled="!hasNarration || generating"
        @click="toggleComposer"
      >
        {{ composerOpen ? '收起配音选项' : voiceoverAudioId ? '重新生成配音' : '生成单镜配音' }}
      </button>
      <button
        type="button"
        class="cc-btn is-sm"
        @click="emit('openBatchVoiceover', [nodeId])"
      >
        批量配音
      </button>
    </div>

    <div v-if="composerOpen" class="cc-vo-composer">
      <div v-if="catalogLoading" class="cc-vo-meta">正在加载可用 TTS 模型与音色…</div>
      <div v-else-if="catalogError" class="cc-vo-err" role="alert">
        {{ catalogError }}
        <button type="button" class="cc-btn is-sm" @click="loadCatalog(true)">重试</button>
      </div>
      <template v-else-if="catalog && catalog.models.length > 0">
        <label class="cc-vo-field">
          <span>TTS 模型</span>
          <select v-model="selectedModelKey" class="cc-vo-select" :disabled="generating">
            <option
              v-for="m in catalog.models"
              :key="modelKey(m)"
              :value="modelKey(m)"
            >
              {{ m.name }}{{ m.group_name ? ` · ${m.group_name}` : '' }}
            </option>
          </select>
        </label>

        <label class="cc-vo-field">
          <span>配音音色</span>
          <select v-model="selectedVoiceId" class="cc-vo-select" :disabled="generating">
            <optgroup v-if="teamCustomVoices.length" label="团队自有声纹">
              <option
                v-for="v in teamCustomVoices"
                :key="`ct:${v.id}`"
                :value="v.id"
              >
                {{ v.name }}（团队）
              </option>
            </optgroup>
            <optgroup v-if="teamSharedCustomVoices.length" label="团队成员共享声纹">
              <option
                v-for="v in teamSharedCustomVoices"
                :key="`cs:${v.id}`"
                :value="v.id"
              >
                {{ v.name }}（成员共享）
              </option>
            </optgroup>
            <optgroup v-if="personalCustomVoices.length" label="我的个人声纹">
              <option
                v-for="v in personalCustomVoices"
                :key="`cp:${v.id}`"
                :value="v.id"
              >
                {{ v.name }}（个人）
              </option>
            </optgroup>
            <optgroup label="系统预设音色">
              <option
                v-for="v in catalog.system_voices"
                :key="`s:${v.id}`"
                :value="v.id"
              >
                {{ v.name }}
              </option>
            </optgroup>
          </select>
        </label>

        <label v-if="activeModel?.supports_speed !== false" class="cc-vo-field">
          <span>语速（{{ speed.toFixed(2) }}x）</span>
          <select v-model.number="speed" class="cc-vo-select" :disabled="generating">
            <option :value="0.8">0.80x（舒缓）</option>
            <option :value="0.9">0.90x（略慢）</option>
            <option :value="1.0">1.00x（标准）</option>
            <option :value="1.15">1.15x（明快）</option>
            <option :value="1.3">1.30x（紧凑）</option>
          </select>
        </label>

        <div class="cc-vo-quote-line">
          <span>预计 {{ estimate.chars }} 计费字符 · <b>{{ formattedEstimate }}</b></span>
        </div>

        <div v-if="genError" class="cc-vo-err" role="alert">{{ genError }}</div>

        <button
          type="button"
          class="cc-btn is-primary is-sm"
          :disabled="generating || !hasNarration || !activeModel"
          @click="generateSingle"
        >
          {{ generating ? '正在合成语音…' : '确认扣费并生成配音' }}
        </button>
      </template>
      <div v-else class="cc-vo-meta">
        当前账号暂无可用的按量 TTS 语音模型分组，请联系管理员开通 TTS 渠道后使用。
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import {
  audioStudioApi,
  estimateTTSCost,
  formatAudioCost,
  formatAudioDuration,
  type AudioStudioCatalog,
  type AudioStudioModel,
  type CanvasAudioAsset,
} from './audioApi'
import { createCanvasUuid } from './document'
import { getApiErrorMessage } from './api'

const props = defineProps<{
  boardId: string
  nodeId: string
  nodeTitle?: string
  narration?: string
  voiceoverAudioId?: string
}>()

const emit = defineEmits<{
  updateNarration: [nodeId: string, narration: string]
  setVoiceoverAudio: [nodeId: string, audioId: string | null]
  commitEdit: []
  openBatchVoiceover: [shotIds: string[]]
}>()

const inputId = computed(() => `cc-vo-input-${props.nodeId}`)
const narrationLength = computed(() => Array.from(props.narration || '').length)
const hasNarration = computed(() => (props.narration || '').trim().length > 0)

const audioUrl = ref('')
const audioLoading = ref(false)
const audioError = ref('')
const assetInfo = ref<CanvasAudioAsset | null>(null)
let audioAbort: AbortController | null = null

const composerOpen = ref(false)
const catalog = ref<AudioStudioCatalog | null>(null)
const catalogLoading = ref(false)
const catalogError = ref('')
const selectedModelKey = ref('')
const selectedVoiceId = ref('Cherry')
const speed = ref(1.0)
const generating = ref(false)
const genError = ref('')

function modelKey(m: AudioStudioModel): string {
  return `${m.group_id ?? 0}:${m.id}`
}

const activeModel = computed<AudioStudioModel | null>(() => {
  const list = catalog.value?.models ?? []
  return list.find(m => modelKey(m) === selectedModelKey.value) ?? list[0] ?? null
})

const teamCustomVoices = computed(() =>
  (catalog.value?.custom_voices ?? []).filter(v => v.owner_scope === 'team'),
)
const teamSharedCustomVoices = computed(() =>
  (catalog.value?.custom_voices ?? []).filter(v => v.owner_scope === 'team_shared'),
)
const personalCustomVoices = computed(() =>
  (catalog.value?.custom_voices ?? []).filter(v => v.owner_scope !== 'team' && v.owner_scope !== 'team_shared'),
)

const estimate = computed(() => estimateTTSCost(activeModel.value, props.narration || ''))
const formattedEstimate = computed(() => formatAudioCost(estimate.value.cost, estimate.value.currency))

const assetDurationLabel = computed(() => formatAudioDuration(assetInfo.value?.duration_ms))
const assetVoiceLabel = computed(() => assetInfo.value?.metadata?.voice_name || assetInfo.value?.voice_id || '')

function revokeAudioUrl(): void {
  if (audioUrl.value) {
    URL.revokeObjectURL(audioUrl.value)
    audioUrl.value = ''
  }
}

async function loadAudioPreview(id: string | undefined): Promise<void> {
  audioAbort?.abort()
  audioAbort = null
  revokeAudioUrl()
  assetInfo.value = null
  audioError.value = ''
  if (!id) {
    audioLoading.value = false
    return
  }
  const ac = new AbortController()
  audioAbort = ac
  audioLoading.value = true
  try {
    const [meta, blobUrl] = await Promise.all([
      audioStudioApi.getAsset(id, ac.signal).catch(() => null),
      audioStudioApi.fetchAssetBlobUrl(id, ac.signal),
    ])
    if (ac.signal.aborted) {
      URL.revokeObjectURL(blobUrl)
      return
    }
    assetInfo.value = meta
    audioUrl.value = blobUrl
  } catch (err) {
    if (ac.signal.aborted) return
    audioError.value = getApiErrorMessage(err, '配音已过期或暂时无法读取')
  } finally {
    if (audioAbort === ac) {
      audioLoading.value = false
    }
  }
}

watch(
  () => props.voiceoverAudioId,
  id => {
    void loadAudioPreview(id)
  },
  { immediate: true },
)

async function loadCatalog(force = false): Promise<void> {
  if (catalogLoading.value || (catalog.value && !force)) return
  catalogLoading.value = true
  catalogError.value = ''
  try {
    const data = await audioStudioApi.catalog()
    catalog.value = data
    if (data.models.length > 0 && !selectedModelKey.value) {
      selectedModelKey.value = modelKey(data.models[0]!)
    }
    if (data.custom_voices.length > 0 && !selectedVoiceId.value) {
      selectedVoiceId.value = data.custom_voices[0]!.id
    } else if (data.system_voices.length > 0 && !selectedVoiceId.value) {
      selectedVoiceId.value = data.system_voices[0]!.id
    }
  } catch (err) {
    catalogError.value = getApiErrorMessage(err, '加载语音目录失败')
  } finally {
    catalogLoading.value = false
  }
}

function toggleComposer(): void {
  composerOpen.value = !composerOpen.value
  genError.value = ''
  if (composerOpen.value) {
    void loadCatalog()
  }
}

async function generateSingle(): Promise<void> {
  const model = activeModel.value
  const text = (props.narration || '').trim()
  if (!model || !text || generating.value) return
  generating.value = true
  genError.value = ''
  try {
    const asset = await audioStudioApi.generateTTS({
      model: model.id,
      group_id: model.group_id,
      text,
      voice: selectedVoiceId.value || undefined,
      speed: model.supports_speed ? speed.value : undefined,
      board_id: props.boardId,
      node_id: props.nodeId,
      title: `${props.nodeTitle || '分镜'} · 旁白`,
      request_id: createCanvasUuid(),
    })
    assetInfo.value = asset
    emit('setVoiceoverAudio', props.nodeId, asset.id)
    composerOpen.value = false
  } catch (err) {
    genError.value = getApiErrorMessage(err, '生成单镜配音失败，请稍后重试')
  } finally {
    generating.value = false
  }
}

onBeforeUnmount(() => {
  audioAbort?.abort()
  revokeAudioUrl()
})
</script>
