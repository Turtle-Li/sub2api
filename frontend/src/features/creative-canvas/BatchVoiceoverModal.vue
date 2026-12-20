<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="cc-modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="批量生成分镜 TTS 配音"
      @click.self="closeModal"
    >
      <div class="cc-modal cc-vo-modal">
        <div class="cc-modal-head">
          <div>
            <h3>批量生成分镜配音（TTS）</h3>
            <p class="cc-vo-modal-sub">
              统一选定语音模型、音色与语速，确认总字数和预估费用后自动为每镜生成旁白并绑定回画布。
            </p>
          </div>
          <button type="button" class="cc-btn is-sm" :disabled="running" @click="closeModal">
            关闭
          </button>
        </div>

        <div class="cc-modal-body cc-vo-modal-body">
          <div v-if="loadingCatalog" class="cc-hint-box">正在加载可用 TTS 模型与音色…</div>
          <div v-else-if="catalogError" class="cc-hint-box is-warn" role="alert">
            <span>{{ catalogError }}</span>
            <button type="button" class="cc-btn is-sm" style="margin-left: 8px" @click="loadCatalog(true)">
              重试
            </button>
          </div>
          <template v-else>
            <div v-if="!catalog || catalog.models.length === 0" class="cc-hint-box is-warn" role="alert">
              当前账号暂无可用的按量 TTS 模型分组，暂无法发起批量配音。你仍可在下方预先编辑各分镜旁白文案。
            </div>

            <div v-else class="cc-vo-config-grid">
              <label class="cc-vo-field">
                <span>语音模型</span>
                <select v-model="selectedModelKey" class="cc-vo-select" :disabled="running">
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
                <select v-model="selectedVoiceId" class="cc-vo-select" :disabled="running">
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

              <label class="cc-vo-field">
                <span>语速</span>
                <select v-model.number="speed" class="cc-vo-select" :disabled="running || activeModel?.supports_speed === false">
                  <option :value="0.8">0.80x（舒缓）</option>
                  <option :value="0.9">0.90x（略慢）</option>
                  <option :value="1.0">1.00x（标准）</option>
                  <option :value="1.15">1.15x（明快）</option>
                  <option :value="1.3">1.30x（紧凑）</option>
                </select>
              </label>
            </div>

            <div class="cc-vo-list-head">
              <span>共 {{ items.length }} 个分镜 · 已选 <b>{{ selectedRunnableItems.length }}</b> 镜</span>
              <div class="cc-vo-list-actions">
                <button type="button" class="cc-btn is-sm" :disabled="running" @click="selectAllUnvoiced">
                  勾选未配音
                </button>
                <button type="button" class="cc-btn is-sm" :disabled="running" @click="selectAllWithText">
                  全选有旁白
                </button>
              </div>
            </div>

            <div v-if="items.length === 0" class="cc-hint-box">
              当前画布还没有视频分镜节点，请先通过 AI 导演或新建分镜草稿后再生成配音。
            </div>

            <ul v-else class="cc-vo-shot-list">
              <li
                v-for="(item, idx) in items"
                :key="item.node.id"
                class="cc-vo-shot-row"
                :class="{ 'is-done': item.status === 'completed', 'is-err': item.status === 'failed' }"
              >
                <div class="cc-vo-shot-top">
                  <label class="cc-vo-shot-check">
                    <input
                      type="checkbox"
                      :checked="checkedIds.has(item.node.id)"
                      :disabled="running || !item.text.trim()"
                      @change="toggleCheck(item.node.id)"
                    />
                    <strong>{{ idx + 1 }}. {{ item.node.title || '视频分镜' }}</strong>
                  </label>
                  <div class="cc-vo-shot-badges">
                    <span v-if="item.status === 'running'" class="cc-pill is-live-pulse">合成中…</span>
                    <span v-else-if="item.status === 'completed' || item.node.voiceover_audio_id" class="cc-pill is-ready">
                      已配音{{ item.durationLabel ? ` ${item.durationLabel}` : '' }}
                    </span>
                    <span v-else-if="item.status === 'failed'" class="cc-pill is-warn">失败</span>
                    <span class="cc-vo-meta">{{ item.chars }} 字符 · {{ item.costLabel }}</span>
                    <button
                      v-if="item.audioId"
                      type="button"
                      class="cc-btn is-sm"
                      @click="togglePreview(item.audioId)"
                    >
                      {{ playingAudioId === item.audioId ? '停止试听' : '试听' }}
                    </button>
                  </div>
                </div>

                <textarea
                  class="cc-textarea cc-vo-row-input"
                  rows="2"
                  maxlength="600"
                  placeholder="填写该镜旁白文案后即可勾选配音…"
                  :disabled="running"
                  :value="item.text"
                  @input="onEditText(item.node.id, ($event.target as HTMLTextAreaElement).value)"
                />
                <p v-if="item.error" class="cc-vo-err" role="alert">{{ item.error }}</p>
              </li>
            </ul>

            <audio ref="previewAudioRef" class="sr-only" @ended="playingAudioId = ''" />

            <div class="cc-vo-summary-bar">
              <div>
                <span>本次待合成 <b>{{ selectedRunnableItems.length }}</b> 镜 · 共 <b>{{ totalChars }}</b> 计费字符</span>
                <span class="cc-vo-summary-cost">预估费用：<b>{{ totalCostLabel }}</b></span>
                <span v-if="catalog" class="cc-vo-meta">（当前余额 {{ formatAudioCost(catalog.user_balance, activeModel?.currency) }}）</span>
              </div>
              <div class="cc-vo-footer-btns">
                <button
                  v-if="running"
                  type="button"
                  class="cc-btn is-danger is-sm"
                  @click="stopBatch"
                >
                  停止剩余
                </button>
                <button
                  type="button"
                  class="cc-btn is-primary"
                  :disabled="running || !activeModel || selectedRunnableItems.length === 0"
                  @click="runBatch"
                >
                  {{ running ? `正在合成 ${completedCount}/${runTotal}…` : `确认并批量生成配音（${selectedRunnableItems.length} 镜）` }}
                </button>
              </div>
            </div>
          </template>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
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
import type { CanvasNodeDoc } from './types'

const props = defineProps<{
  open: boolean
  boardId: string
  nodes: readonly CanvasNodeDoc[]
  focusIds?: readonly string[]
}>()

const emit = defineEmits<{
  close: []
  updateNarration: [nodeId: string, narration: string]
  generated: [nodeId: string, asset: CanvasAudioAsset]
  commitEdit: []
}>()

interface RowState {
  status: 'idle' | 'running' | 'completed' | 'failed'
  error: string
  audioId: string
  durationMs: number
}

const catalog = ref<AudioStudioCatalog | null>(null)
const loadingCatalog = ref(false)
const catalogError = ref('')
const selectedModelKey = ref('')
const selectedVoiceId = ref('Cherry')
const speed = ref(1.0)

const checkedIds = ref<Set<string>>(new Set())
const rowStates = reactive<Record<string, RowState>>({})
const running = ref(false)
const runTotal = ref(0)
const completedCount = ref(0)
let stopRequested = false

const previewAudioRef = ref<HTMLAudioElement | null>(null)
const playingAudioId = ref('')
const blobCache = new Map<string, string>()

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

const shotNodes = computed(() => {
  const list = props.nodes.filter(n => n.kind === 'video-draft' || n.kind === 'video')
  if (props.focusIds && props.focusIds.length > 0) {
    const focusSet = new Set(props.focusIds)
    const focused = list.filter(n => focusSet.has(n.id))
    if (focused.length > 0) return focused
  }
  return list
})

const items = computed(() =>
  shotNodes.value.map(node => {
    const text = node.narration || ''
    const est = estimateTTSCost(activeModel.value, text)
    const st = rowStates[node.id]
    const audioId = st?.audioId || node.voiceover_audio_id || ''
    return {
      node,
      text,
      chars: est.chars,
      cost: est.cost,
      currency: est.currency,
      costLabel: formatAudioCost(est.cost, est.currency),
      status: st?.status ?? 'idle',
      error: st?.error ?? '',
      audioId,
      durationLabel: st?.durationMs ? formatAudioDuration(st.durationMs) : '',
    }
  }),
)

const selectedRunnableItems = computed(() =>
  items.value.filter(item => checkedIds.value.has(item.node.id) && item.text.trim().length > 0),
)

const totalChars = computed(() =>
  selectedRunnableItems.value.reduce((acc, item) => acc + item.chars, 0),
)

const totalCostLabel = computed(() => {
  if (!selectedRunnableItems.value.length) return formatAudioCost(0, activeModel.value?.currency)
  let sum = 0
  let known = false
  for (const item of selectedRunnableItems.value) {
    if (item.cost != null) {
      sum += item.cost
      known = true
    }
  }
  return formatAudioCost(known ? sum : null, activeModel.value?.currency)
})

async function loadCatalog(force = false): Promise<void> {
  if (loadingCatalog.value || (catalog.value && !force)) return
  loadingCatalog.value = true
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
    loadingCatalog.value = false
  }
}

function selectAllUnvoiced(): void {
  const next = new Set<string>()
  for (const item of items.value) {
    if (item.text.trim() && !item.audioId) {
      next.add(item.node.id)
    }
  }
  checkedIds.value = next
}

function selectAllWithText(): void {
  const next = new Set<string>()
  for (const item of items.value) {
    if (item.text.trim()) {
      next.add(item.node.id)
    }
  }
  checkedIds.value = next
}

function toggleCheck(nodeId: string): void {
  const next = new Set(checkedIds.value)
  if (next.has(nodeId)) next.delete(nodeId)
  else next.add(nodeId)
  checkedIds.value = next
}

function onEditText(nodeId: string, value: string): void {
  emit('updateNarration', nodeId, value)
  if (value.trim() && !checkedIds.value.has(nodeId)) {
    const next = new Set(checkedIds.value)
    next.add(nodeId)
    checkedIds.value = next
  }
}

async function togglePreview(audioId: string): Promise<void> {
  const el = previewAudioRef.value
  if (!el) return
  if (playingAudioId.value === audioId) {
    el.pause()
    playingAudioId.value = ''
    return
  }
  try {
    let url = blobCache.get(audioId)
    if (!url) {
      url = await audioStudioApi.fetchAssetBlobUrl(audioId)
      blobCache.set(audioId, url)
    }
    el.src = url
    playingAudioId.value = audioId
    await el.play()
  } catch {
    playingAudioId.value = ''
  }
}

function stopBatch(): void {
  stopRequested = true
}

async function runBatch(): Promise<void> {
  const model = activeModel.value
  const queue = selectedRunnableItems.value.map(item => ({
    nodeId: item.node.id,
    title: item.node.title || '分镜',
    text: item.text.trim(),
  }))
  if (!model || queue.length === 0 || running.value) return

  emit('commitEdit')
  running.value = true
  stopRequested = false
  runTotal.value = queue.length
  completedCount.value = 0

  try {
    for (const task of queue) {
      if (stopRequested) break
      rowStates[task.nodeId] = {
        status: 'running',
        error: '',
        audioId: rowStates[task.nodeId]?.audioId || '',
        durationMs: rowStates[task.nodeId]?.durationMs || 0,
      }
      try {
        const asset = await audioStudioApi.generateTTS({
          model: model.id,
          group_id: model.group_id,
          text: task.text,
          voice: selectedVoiceId.value || undefined,
          speed: model.supports_speed ? speed.value : undefined,
          board_id: props.boardId,
          node_id: task.nodeId,
          title: `${task.title} · 旁白`,
          request_id: createCanvasUuid(),
        })
        rowStates[task.nodeId] = {
          status: 'completed',
          error: '',
          audioId: asset.id,
          durationMs: asset.duration_ms,
        }
        completedCount.value += 1
        emit('generated', task.nodeId, asset)
      } catch (err) {
        rowStates[task.nodeId] = {
          status: 'failed',
          error: getApiErrorMessage(err, '该镜配音生成失败'),
          audioId: rowStates[task.nodeId]?.audioId || '',
          durationMs: rowStates[task.nodeId]?.durationMs || 0,
        }
      }
    }
  } finally {
    running.value = false
  }
}

function closeModal(): void {
  if (running.value) return
  previewAudioRef.value?.pause()
  playingAudioId.value = ''
  emit('commitEdit')
  emit('close')
}

watch(
  () => props.open,
  isOpen => {
    if (isOpen) {
      void loadCatalog()
      selectAllUnvoiced()
      if (checkedIds.value.size === 0) {
        selectAllWithText()
      }
    } else {
      previewAudioRef.value?.pause()
      playingAudioId.value = ''
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  previewAudioRef.value?.pause()
  for (const url of blobCache.values()) {
    URL.revokeObjectURL(url)
  }
  blobCache.clear()
})
</script>
