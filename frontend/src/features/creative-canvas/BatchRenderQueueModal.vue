<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="cc-modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="一键批量生成分镜"
      @click.self="emit('close')"
      @keydown.esc.stop.prevent="emit('close')"
    >
      <div class="cc-modal-card cc-batch-modal">
        <header class="cc-modal-head">
          <div>
            <h3>一键批量生成分镜</h3>
            <p class="cc-batch-guard-note">
              批前核对实时总报价；确认后自动执行（独立分镜并发，连贯续镜自动等上镜出片抽尾帧接力）
            </p>
          </div>
          <button
            type="button"
            class="cc-btn is-sm"
            aria-label="关闭批量队列"
            @click="emit('close')"
          >
            关闭
          </button>
        </header>

        <!-- 统配视频模型与参数区 -->
        <section class="cc-batch-config" aria-label="批量生成模型与参数">
          <div v-if="loadingModels" class="cc-batch-config-status" role="status">
            正在加载可用视频模型与实时报价…
          </div>
          <div v-else-if="modelsError" class="cc-dir-alert is-warn" role="alert">
            <span>{{ modelsError }}</span>
            <button type="button" class="cc-btn is-sm" @click="loadModels()">重试</button>
          </div>
          <div v-else-if="!models.length" class="cc-dir-alert is-warn" role="status">
            <span>当前站点暂无可用视频模型，可先复制提示词去生图或前往视频工作台检查权限。</span>
          </div>
          <div v-else class="cc-batch-config-grid">
            <label class="cc-batch-field">
              <span>视频模型</span>
              <select
                v-model="selectedModelId"
                class="cc-batch-select"
                aria-label="选择批量视频模型"
                :disabled="starting"
              >
                <option v-for="m in models" :key="m.id" :value="m.id">
                  {{ videoModelDisplayName(m) }}
                </option>
              </select>
            </label>

            <label v-if="availableSizes.length" class="cc-batch-field">
              <span>画面尺寸</span>
              <select
                v-model="selectedSize"
                class="cc-batch-select"
                aria-label="选择批量视频尺寸"
                :disabled="starting"
              >
                <option v-for="sz in availableSizes" :key="sz" :value="sz">
                  {{ sz }}
                </option>
              </select>
            </label>

            <label class="cc-batch-field">
              <span>单镜时长</span>
              <span v-if="isAutomaticDuration" class="cc-batch-static-val">自动时长</span>
              <select
                v-else
                v-model.number="selectedSeconds"
                class="cc-batch-select"
                aria-label="选择批量视频时长"
                :disabled="starting || !availableSeconds.length"
              >
                <option v-for="sec in availableSeconds" :key="sec" :value="sec">
                  {{ sec }} 秒
                </option>
              </select>
            </label>

            <label v-if="selectedModel?.supports_audio" class="cc-batch-field">
              <span>视频原声</span>
              <select
                v-model="audioChoice"
                class="cc-batch-select"
                aria-label="视频原声选项"
                :disabled="starting"
              >
                <option value="false">关闭（推荐 · 防自带 BGM 冲突）</option>
                <option value="true">开启（保留环境音 / 对白）</option>
                <option value="">按渠道默认</option>
              </select>
            </label>

            <div class="cc-batch-config-refresh">
              <button
                type="button"
                class="cc-btn is-sm"
                :disabled="loadingModels || starting"
                @click="loadModels()"
              >
                刷新报价
              </button>
            </div>
          </div>
        </section>

        <div class="cc-batch-toolbar">
          <label class="cc-batch-check-all">
            <input
              type="checkbox"
              :checked="allSelected"
              :indeterminate.prop="someSelected && !allSelected"
              :disabled="starting"
              @change="toggleAll"
            />
            <span>全选（已选 {{ selectedIds.length }} / {{ shots.length }} 镜）</span>
          </label>
          <button
            type="button"
            class="cc-btn is-sm"
            :disabled="!selectedShots.length"
            @click="copySelectedPrompts"
          >
            {{ copied ? '已复制提示词' : '复制提示词去生图' }}
          </button>
        </div>

        <ul class="cc-batch-list">
          <li
            v-for="(shot, idx) in shots"
            :key="shot.id"
            class="cc-batch-item"
            :class="{
              'is-selected': selectedSet.has(shot.id),
              'is-blocked': Boolean(effectiveBlockedReason(shot.id)),
            }"
          >
            <label class="cc-batch-row">
              <input
                type="checkbox"
                :checked="selectedSet.has(shot.id)"
                :disabled="starting"
                @change="toggleShot(shot.id)"
              />
              <span class="cc-batch-index">{{ idx + 1 }}</span>
              <span class="cc-batch-copy">
                <strong>{{ shot.title || `分镜 ${idx + 1}` }}</strong>
                <small v-if="effectiveBlockedReason(shot.id)" class="cc-batch-blocked-reason">
                  {{ effectiveBlockedReason(shot.id) }}
                </small>
                <small v-else>{{ shot.prompt || '（暂无画面描述）' }}</small>
              </span>
              <span class="cc-batch-item-meta">
                <span
                  v-if="selectedSet.has(shot.id) && planMap.get(shot.id) && !effectiveBlockedReason(shot.id)"
                  class="cc-batch-mode-tag"
                >
                  {{ shotModeLabel(planMap.get(shot.id)!) }}
                </span>
                <span
                  v-if="selectedSet.has(shot.id) && !effectiveBlockedReason(shot.id) && quoteSummary.unitAmount !== null"
                  class="cc-batch-shot-price"
                >
                  {{ formatBatchCurrency(quoteSummary.unitAmount, quoteSummary.currency) }}
                </span>
                <span
                  class="cc-pill"
                  :class="effectiveBlockedReason(shot.id) ? 'is-warn' : completedMap[shot.id] ? 'is-ok' : 'is-draft'"
                >
                  {{ effectiveBlockedReason(shot.id) ? '暂不可跑' : completedMap[shot.id] ? '已有成片' : '待生成' }}
                </span>
              </span>
            </label>
          </li>
        </ul>

        <!-- 汇总总报价与提示区 -->
        <div v-if="quoteSummary.unitAmount !== null && quoteSummary.eligibleCount > 0" class="cc-batch-summary-bar" role="status">
          <div class="cc-batch-summary-left">
            <span>
              可一键生成 <strong>{{ quoteSummary.eligibleCount }}</strong> 镜
              <template v-if="chainedCount > 0">
                （含 {{ chainedCount }} 镜自动尾帧续镜）
              </template>
            </span>
            <small>
              单镜 {{ formatBatchCurrency(quoteSummary.unitAmount, quoteSummary.currency) }} · {{ selectedModel?.billing_strategy === 'base_plus_second' ? '按起步价加续秒计费，' : selectedModel?.billing_strategy === 'per_second' ? '按所选尺寸与时长计费，' : selectedModel?.billing_strategy === 'auto_optimal' ? '按所选尺寸与时长自动择优计费，' : '' }}实际按完成结果结算，单镜失败可重试
            </small>
          </div>
          <div class="cc-batch-summary-total">
            <span>预估总计</span>
            <strong>{{ formatBatchCurrency(quoteSummary.totalAmount ?? 0, quoteSummary.currency) }}</strong>
          </div>
        </div>

        <div v-if="startError" class="cc-dir-alert is-error" role="alert">
          {{ startError }}
        </div>
        <div v-else-if="quoteSummary.error && models.length > 0 && selectedIds.length > 0" class="cc-dir-alert is-warn" role="status">
          {{ quoteSummary.error }}
        </div>
        <div v-else-if="selectedBlockedCount > 0" class="cc-dir-alert is-warn" role="status">
          已标注 {{ selectedBlockedCount }} 个不可一键提交的分镜（可取消勾选、断开多输入连线，或复制提示词去手动提交）。
        </div>

        <footer class="cc-modal-foot cc-batch-foot">
          <button
            type="button"
            class="cc-btn is-sm"
            :disabled="!eligibleForManualQueue.length || starting"
            title="沿用原有流程，逐镜跳转视频工作台手动核对参数提交"
            @click="startManualQueue"
          >
            改为逐镜去工作台（{{ eligibleForManualQueue.length }}）
          </button>

          <div class="cc-batch-foot-right">
            <button type="button" class="cc-btn" :disabled="starting" @click="emit('close')">
              取消
            </button>
            <button
              type="button"
              class="cc-btn is-primary"
              :disabled="!canStartBatchRender"
              @click="confirmBatchRender"
            >
              <template v-if="starting">正在核对报价并启动…</template>
              <template v-else-if="batchRunning">已有批量队列运行中</template>
              <template v-else-if="quoteSummary.valid && quoteSummary.totalAmount !== null">
                确认并一键全部生成（{{ quoteSummary.eligibleCount }} 镜 · {{ formatBatchCurrency(quoteSummary.totalAmount, quoteSummary.currency) }}）
              </template>
              <template v-else>
                确认并一键全部生成
              </template>
            </button>
          </div>
        </footer>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import {
  isDigitalHumanVideoModel,
  videoDurationMode,
  videoModelDisplayName,
  videoStudio,
  type VideoModel,
} from '@/features/video-studio/api'
import { getApiErrorMessage } from './api'
import { formatStoryboardPromptsForCopy } from './directorProtocol'
import type { CanvasDocument, CanvasNodeDoc, CreativeCanvas } from './types'
import {
  buildBatchTopologyPlan,
  computeBatchQuoteSummary,
  formatBatchCurrency,
  type BatchRenderStartInput,
  type BatchTopologyEntry,
} from './useCanvasBatchRender'

const props = withDefaults(defineProps<{
  open: boolean
  doc?: CanvasDocument
  board?: CreativeCanvas | null
  shots: readonly CanvasNodeDoc[]
  completedMap: Readonly<Record<string, boolean>>
  blockedReasons?: Readonly<Record<string, string>>
  starting?: boolean
  startError?: string
  batchRunning?: boolean
  fetchModels?: (signal?: AbortSignal) => Promise<{ enabled: boolean; items: VideoModel[] }>
}>(), {
  doc: () => ({ viewport: { x: 0, y: 0, zoom: 1 }, nodes: [], edges: [] }),
  board: null,
  blockedReasons: () => ({}),
  starting: false,
  startError: '',
  batchRunning: false,
})

const emit = defineEmits<{
  close: []
  startQueue: [orderedShotIds: string[]]
  startBatchRender: [payload: BatchRenderStartInput]
}>()

const selectedIds = ref<string[]>([])
const copied = ref(false)

const models = shallowRef<VideoModel[]>([])
const loadingModels = ref(false)
const modelsError = ref('')
const selectedModelId = ref('')
const selectedSize = ref('')
const selectedSeconds = ref(5)
const audioChoice = ref<'' | 'true' | 'false'>('')

let modelsController: AbortController | null = null

const selectedSet = computed(() => new Set(selectedIds.value))

const selectedShots = computed(() =>
  props.shots.filter(s => selectedSet.value.has(s.id)),
)

const selectedModel = computed<VideoModel | null>(
  () => models.value.find(m => m.id === selectedModelId.value) ?? models.value[0] ?? null,
)

const isAutomaticDuration = computed(() =>
  Boolean(selectedModel.value && videoDurationMode(selectedModel.value) === 'automatic'),
)

const availableSizes = computed<string[]>(() => selectedModel.value?.sizes ?? [])

const availableSeconds = computed<number[]>(() => {
  const m = selectedModel.value
  if (!m || isAutomaticDuration.value) return []
  const quoteTable =
    selectedSize.value && m.size_quotes !== undefined
      ? m.size_quotes[selectedSize.value]
      : m.quotes
  const keys = quoteTable
    ? Object.keys(quoteTable)
        .map(Number)
        .filter(n => Number.isSafeInteger(n) && n > 0 && Number.isFinite(quoteTable[n]) && quoteTable[n] > 0)
        .sort((a, b) => a - b)
    : []
  if (keys.length) return keys
  const fallback: number[] = []
  for (let s = m.min_seconds; s <= m.max_seconds; s++) {
    if (s > 0) fallback.push(s)
  }
  return fallback.length ? fallback : [m.default_seconds || 5]
})

function syncModelDefaults(model: VideoModel | null): void {
  if (!model) return
  if (!model.sizes.includes(selectedSize.value)) {
    selectedSize.value =
      model.provider === 'cc' && model.sizes.includes('1280x720')
        ? '1280x720'
        : (model.sizes[0] ?? '')
  }
  if (!model.supports_audio) {
    audioChoice.value = ''
  } else if (audioChoice.value === '') {
    audioChoice.value = 'false'
  }
  if (videoDurationMode(model) === 'automatic') {
    selectedSeconds.value = model.default_seconds || 5
    return
  }
  const secs = availableSeconds.value
  if (secs.length && !secs.includes(selectedSeconds.value)) {
    selectedSeconds.value = secs.includes(model.default_seconds) ? model.default_seconds : secs[0]
  }
}

watch(selectedModel, model => syncModelDefaults(model))
watch(selectedSize, () => syncModelDefaults(selectedModel.value))

const topologyPlan = computed<BatchTopologyEntry[]>(() =>
  buildBatchTopologyPlan(props.doc, props.board, selectedIds.value),
)

const planMap = computed(() => new Map(topologyPlan.value.map(entry => [entry.nodeId, entry])))

const quoteSummary = computed(() =>
  computeBatchQuoteSummary(
    topologyPlan.value,
    selectedModel.value
      ? {
          model: selectedModel.value,
          size: selectedSize.value,
          seconds: selectedSeconds.value,
          audio: audioChoice.value === '' ? undefined : audioChoice.value === 'true',
        }
      : null,
  ),
)

function effectiveBlockedReason(shotId: string): string {
  const fromProp = props.blockedReasons[shotId]
  if (fromProp) return fromProp
  const fromPlan = planMap.value.get(shotId)?.blockedReason
  if (fromPlan) return fromPlan
  return quoteSummary.value.modelBlockedReasons[shotId] || ''
}

const eligibleForManualQueue = computed(() =>
  selectedShots.value.filter(s => !props.blockedReasons[s.id]),
)

const selectedBlockedCount = computed(() =>
  selectedShots.value.filter(s => Boolean(effectiveBlockedReason(s.id))).length,
)

const chainedCount = computed(() =>
  topologyPlan.value.filter(
    e =>
      e.inputMode === 'pending-upstream-tail' &&
      !e.blockedReason &&
      !quoteSummary.value.modelBlockedReasons[e.nodeId],
  ).length,
)

const allSelected = computed(
  () => props.shots.length > 0 && selectedIds.value.length === props.shots.length,
)

const someSelected = computed(() => selectedIds.value.length > 0)

const canStartBatchRender = computed(
  () =>
    !props.starting &&
    !props.batchRunning &&
    !loadingModels.value &&
    Boolean(selectedModel.value) &&
    quoteSummary.value.valid &&
    quoteSummary.value.unitAmount !== null &&
    quoteSummary.value.eligibleCount > 0,
)

function shotModeLabel(entry: BatchTopologyEntry): string {
  switch (entry.inputMode) {
    case 'text':
      return '文生视频'
    case 'image':
      return '首帧图生'
    case 'existing-video-tail':
      return '续镜尾帧'
    case 'pending-upstream-tail':
      return `续接「${entry.upstreamTitle || '上镜'}」`
  }
}

async function loadModels(): Promise<void> {
  modelsController?.abort()
  const controller = new AbortController()
  modelsController = controller
  loadingModels.value = true
  modelsError.value = ''
  try {
    const fetcher = props.fetchModels ?? ((sig?: AbortSignal) => videoStudio.models(sig))
    const res = await fetcher(controller.signal)
    if (controller.signal.aborted) return
    if (!res.enabled) {
      models.value = []
      modelsError.value = '当前站点尚未开启视频工作台生成服务。'
      return
    }
    models.value = (res.items ?? []).filter(m => !isDigitalHumanVideoModel(m))
    if (!models.value.length) {
      selectedModelId.value = ''
      return
    }
    if (!models.value.some(m => m.id === selectedModelId.value)) {
      // Prefer a model that supports both text and first-frame images so chained storyboards work out of the box.
      const preferred =
        models.value.find(m => m.supports_frames && m.id !== 'wan/wan2.7-i2v') ??
        models.value[0]
      selectedModelId.value = preferred.id
    }
    syncModelDefaults(selectedModel.value)
  } catch (err) {
    if (controller.signal.aborted) return
    modelsError.value = getApiErrorMessage(err, '加载视频模型与实时报价失败，请重试。')
  } finally {
    if (modelsController === controller) {
      modelsController = null
    }
    loadingModels.value = false
  }
}

watch(
  () => [props.open, props.shots] as const,
  ([isOpen, shots]) => {
    if (!isOpen) {
      modelsController?.abort()
      return
    }
    copied.value = false
    const eligiblePending = shots
      .filter(s => !props.completedMap[s.id] && !props.blockedReasons[s.id])
      .map(s => s.id)
    if (eligiblePending.length) {
      selectedIds.value = eligiblePending
    } else {
      const eligibleAll = shots.filter(s => !props.blockedReasons[s.id]).map(s => s.id)
      selectedIds.value = eligibleAll.length ? eligibleAll : shots.map(s => s.id)
    }
    void loadModels()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  modelsController?.abort()
})

function toggleAll(): void {
  if (allSelected.value) {
    selectedIds.value = []
  } else {
    selectedIds.value = props.shots.map(s => s.id)
  }
}

function toggleShot(id: string): void {
  if (selectedSet.value.has(id)) {
    selectedIds.value = selectedIds.value.filter(item => item !== id)
  } else {
    selectedIds.value = [...selectedIds.value, id]
  }
}

async function copySelectedPrompts(): Promise<void> {
  if (!selectedShots.value.length) return
  try {
    await navigator.clipboard.writeText(formatStoryboardPromptsForCopy(selectedShots.value))
    copied.value = true
    setTimeout(() => {
      copied.value = false
    }, 1800)
  } catch {
    // Ignore clipboard unavailability
  }
}

function startManualQueue(): void {
  const ordered = eligibleForManualQueue.value.map(s => s.id)
  if (!ordered.length) return
  emit('startQueue', ordered)
}

function confirmBatchRender(): void {
  const model = selectedModel.value
  if (!model || !canStartBatchRender.value || quoteSummary.value.unitAmount === null) return
  const runnableIds = topologyPlan.value
    .filter(e => !e.blockedReason && !quoteSummary.value.modelBlockedReasons[e.nodeId])
    .map(e => e.nodeId)
  if (!runnableIds.length) return
  emit('startBatchRender', {
    shotIds: runnableIds,
    modelId: model.id,
    size: selectedSize.value,
    seconds: isAutomaticDuration.value ? model.default_seconds : selectedSeconds.value,
    ...(model.supports_audio && audioChoice.value !== '' ? { audio: audioChoice.value === 'true' } : {}),
    expectedUnitAmount: quoteSummary.value.unitAmount,
    expectedCurrency: quoteSummary.value.currency,
  })
}
</script>
