<template>
  <div v-if="!caps || caps.enabled" class="sp-wrap">
    <div class="sp-bar">
      <button
        type="button"
        class="sp-btn"
        :class="{ 'is-active': panelOpen }"
        :disabled="disabled || busy !== null"
        title="使用内部轻量模型润色画面与运镜描述（消耗极微永久余额）"
        @click="togglePanel"
      >
        <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="M12 3l1.9 5.3L19.2 10.2l-5.3 1.9L12 17.4l-1.9-5.3-5.3-1.9 5.3-1.9L12 3z" />
        </svg>
        <span>{{ busy === 'optimize' ? '润色中…' : 'AI 润色' }}</span>
      </button>

      <button
        type="button"
        class="sp-btn"
        :disabled="disabled || busy !== null"
        title="上传参考图自动反推可复刻的视频提示词（消耗极微永久余额）"
        aria-label="上传图片反推视频提示词"
        @click="openDescribePicker"
      >
        <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <rect x="3" y="4" width="18" height="16" rx="2.5" />
          <circle cx="9" cy="10" r="1.5" />
          <path d="m21 15-4.5-4.5L7 20" />
        </svg>
        <span>{{ busy === 'describe' ? '识图中…' : '识图反推' }}</span>
      </button>

      <button
        v-if="hasCurrentImage"
        type="button"
        class="sp-btn"
        :disabled="disabled || busy !== null"
        @click="describeProvided"
      >
        反推当前首帧
      </button>
    </div>

    <div v-if="panelOpen" class="sp-panel" role="region" aria-label="AI 视频提示词润色设置">
      <div class="sp-panel-head">
        <strong>润色方向</strong>
        <span class="sp-meta">仅永久余额 · 轻量模型</span>
      </div>
      <div class="sp-chip-row">
        <button
          v-for="m in modes"
          :key="m.id"
          type="button"
          class="sp-chip"
          :class="{ 'is-selected': mode === m.id }"
          :disabled="busy !== null"
          @click="mode = m.id"
        >
          {{ m.label }}
        </button>
      </div>
      <div class="sp-chip-row">
        <button
          v-for="hint in styleHints"
          :key="hint"
          type="button"
          class="sp-chip"
          :class="{ 'is-selected': styleHint === hint }"
          :disabled="busy !== null"
          @click="styleHint = styleHint === hint ? '' : hint"
        >
          {{ hint }}
        </button>
      </div>
      <div class="sp-panel-foot">
        <span class="sp-meta">{{ prompt.trim() ? '自动补全运镜、光影与镜头节奏，支持撤销' : '请先输入简短画面想法' }}</span>
        <button
          type="button"
          class="sp-run-btn"
          :disabled="!prompt.trim() || busy !== null"
          @click="runOptimize"
        >
          {{ busy === 'optimize' ? '润色中…' : '立即润色' }}
        </button>
      </div>
    </div>

    <div v-if="errorText" class="sp-feedback is-error" role="alert">{{ errorText }}</div>

    <div v-else-if="statusText" class="sp-feedback" role="status">
      <span>{{ statusText }}</span>
      <button v-if="undoPrompt !== null" type="button" class="sp-undo-btn" @click="restoreUndo">撤销还原</button>
      <div v-if="tags.length > 0" class="sp-tags">
        <span v-for="tag in tags" :key="tag" class="sp-tag">{{ tag }}</span>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import {
  describeImageToPrompt,
  extractStudioPromptError,
  formatPromptCost,
  getStudioPromptCapabilities,
  optimizeStudioPrompt,
  VIDEO_STYLE_HINTS,
  type StudioPromptCapabilities,
  type StudioPromptOptimizeMode,
  type StudioPromptTarget,
} from '@/api/studioPrompt'
import './promptAssistant.css'

const props = withDefaults(defineProps<{
  prompt: string
  target?: StudioPromptTarget
  disabled?: boolean
  hasCurrentImage?: boolean
  resolveCurrentImage?: () => Promise<File | null>
}>(), {
  target: 'video',
  disabled: false,
  hasCurrentImage: false,
})

const emit = defineEmits<{
  applyPrompt: [next: string]
}>()

const modes: readonly { id: StudioPromptOptimizeMode; label: string }[] = [
  { id: 'enhance', label: '镜头扩写' },
  { id: 'camera', label: '运镜强化' },
  { id: 'style', label: '影视质感' },
  { id: 'translate_en', label: '转专业英文' },
  { id: 'concise', label: '精简提炼' },
]

const styleHints = VIDEO_STYLE_HINTS
const caps = ref<StudioPromptCapabilities | null>(null)
const panelOpen = ref(false)
const mode = ref<StudioPromptOptimizeMode>('enhance')
const styleHint = ref('')
const busy = ref<'optimize' | 'describe' | null>(null)
const undoPrompt = ref<string | null>(null)
const statusText = ref('')
const tags = ref<readonly string[]>([])
const errorText = ref('')
let abortCtrl: AbortController | null = null

function togglePanel() {
  panelOpen.value = !panelOpen.value
  errorText.value = ''
}

async function runOptimize() {
  const clean = props.prompt.trim()
  if (!clean || busy.value || props.disabled) return
  abortCtrl?.abort()
  const ctrl = new AbortController()
  abortCtrl = ctrl
  busy.value = 'optimize'
  errorText.value = ''
  tags.value = []
  try {
    const res = await optimizeStudioPrompt(
      {
        target: props.target,
        mode: mode.value,
        prompt: clean,
        style_hint: styleHint.value || undefined,
        language: mode.value === 'translate_en' ? 'en' : 'zh',
      },
      ctrl.signal,
    )
    if (ctrl.signal.aborted) return
    undoPrompt.value = props.prompt
    emit('applyPrompt', res.prompt)
    const costLabel = formatPromptCost(res.cost, res.currency)
    statusText.value = `已由 ${res.model} 润色${costLabel ? ` · 消耗 ${costLabel}` : ''}`
    panelOpen.value = false
  } catch (err) {
    if (!ctrl.signal.aborted) {
      errorText.value = extractStudioPromptError(err, '提示词润色失败，请稍后重试')
    }
  } finally {
    if (!ctrl.signal.aborted) busy.value = null
  }
}

async function runDescribeFile(file: File) {
  if (busy.value || props.disabled) return
  const maxBytes = caps.value?.max_image_bytes ?? 8 * 1024 * 1024
  if (file.size > maxBytes) {
    errorText.value = `图片超过 ${(maxBytes / (1024 * 1024)).toFixed(0)} MB 限制，请压缩后再试。`
    return
  }
  abortCtrl?.abort()
  const ctrl = new AbortController()
  abortCtrl = ctrl
  busy.value = 'describe'
  errorText.value = ''
  tags.value = []
  try {
    const res = await describeImageToPrompt(file, { target: props.target, detail: 'detailed', language: 'zh' }, ctrl.signal)
    if (ctrl.signal.aborted) return
    undoPrompt.value = props.prompt
    emit('applyPrompt', res.prompt)
    tags.value = res.tags ?? []
    const costLabel = formatPromptCost(res.cost, res.currency)
    statusText.value = `识图反推完成（${res.model}）${costLabel ? ` · 消耗 ${costLabel}` : ''}`
    panelOpen.value = false
  } catch (err) {
    if (!ctrl.signal.aborted) {
      errorText.value = extractStudioPromptError(err, '识图反推失败，请更换图片或稍后重试')
    }
  } finally {
    if (!ctrl.signal.aborted) busy.value = null
  }
}

function openDescribePicker() {
  if (props.disabled || busy.value !== null || typeof document === 'undefined') return
  const input = document.createElement('input')
  input.type = 'file'
  input.accept = 'image/png,image/jpeg,image/webp'
  input.onchange = () => {
    const f = input.files?.[0]
    if (f) void runDescribeFile(f)
  }
  input.click()
}

async function describeProvided() {
  if (!props.resolveCurrentImage || busy.value || props.disabled) return
  try {
    const file = await props.resolveCurrentImage()
    if (!file) {
      errorText.value = '当前还没有可用的首帧图片，请先添加或上传本地图片。'
      return
    }
    await runDescribeFile(file)
  } catch {
    errorText.value = '读取当前首帧图片失败，请直接上传本地图片反推。'
  }
}

function restoreUndo() {
  if (undoPrompt.value === null) return
  emit('applyPrompt', undoPrompt.value)
  undoPrompt.value = null
  statusText.value = ''
  tags.value = []
}

onMounted(() => {
  const ctrl = new AbortController()
  abortCtrl = ctrl
  void getStudioPromptCapabilities(false, ctrl.signal)
    .then(data => { if (!ctrl.signal.aborted) caps.value = data })
    .catch(() => {})
})

onBeforeUnmount(() => {
  abortCtrl?.abort()
})
</script>
