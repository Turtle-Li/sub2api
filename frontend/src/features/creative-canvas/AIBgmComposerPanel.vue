<template>
  <section class="cc-ai-bgm" aria-label="AI 生成 BGM 音乐工作台">
    <!-- Disabled State -->
    <div v-if="!enabled" class="cc-hint-box">
      <b>AI 生成 BGM 插件槽位已就绪：</b>
      管理员在后台启用 <code>Kie.ai Suno BGM</code> 专属渠道后，即可在此通过场景标签或一句话描述生成专属商用纯音乐配乐。
      <p v-if="directorPromptHint || directorPresetTag" class="cc-vo-meta" style="margin-top: 8px">
        <b>AI 导演推荐配方：</b>
        <span v-if="directorPresetTagLabel" class="cc-bgm-badge is-accent" style="margin-right: 6px">{{ directorPresetTagLabel }}</span>
        {{ directorPromptHint || '已就绪，开启渠道后可一键生成' }}
      </p>
    </div>

    <template v-else>
      <!-- AI Director Recipe Shortcut Banner -->
      <div v-if="directorPresetTag || directorPromptHint" class="cc-ai-bgm-director-bar">
        <div class="cc-ai-bgm-director-copy">
          <span class="cc-bgm-badge is-accent">AI 导演推荐配乐</span>
          <strong v-if="directorPresetTagLabel">{{ directorPresetTagLabel }}</strong>
          <span v-if="directorPromptHint" class="cc-ai-bgm-director-prompt" :title="directorPromptHint">{{ directorPromptHint }}</span>
        </div>
        <button type="button" class="cc-btn is-sm" @click="applyDirectorRecipe">
          一键套用
        </button>
      </div>

      <!-- Unified Scene Preset Selector + Optional Custom Description -->
      <div class="cc-ai-bgm-preset-pane">
        <div class="cc-ai-bgm-cat-row" role="tablist" aria-label="配乐场景分类">
          <button
            v-for="cat in categoryTabs"
            :key="cat.id"
            type="button"
            class="cc-ai-bgm-cat-pill"
            :class="{ 'is-active': activeCategory === cat.id }"
            @click="activeCategory = cat.id"
          >
            {{ cat.label }}
          </button>
        </div>

        <div class="cc-ai-bgm-tag-grid">
          <button
            v-for="tag in filteredTags"
            :key="tag.id"
            type="button"
            class="cc-ai-bgm-tag-card"
            :class="{ 'is-selected': selectedPresetTag === tag.id }"
            @click="togglePresetTag(tag.id)"
          >
            <div class="cc-ai-bgm-tag-top">
              <strong>{{ tag.label }}</strong>
              <span class="cc-ai-bgm-tag-badges">
                <span
                  v-if="tag.anti_japanese_guard"
                  class="cc-bgm-badge is-accent"
                  title="中国五声音阶与民族器乐声学增强，自动排除日式器乐串风"
                >
                  防串日风
                </span>
              </span>
            </div>
            <p class="cc-ai-bgm-tag-desc">{{ tag.description }}</p>
          </button>
        </div>
      </div>

      <!-- Optional Free-Text Description (auto-mapped to matching scene tag on backend) -->
      <div class="cc-ai-bgm-custom-pane">
        <label class="cc-vo-field">
          <span class="cc-ai-bgm-field-head">
            <span>补充风格描述（可选，直接输入一句话也会自动归类匹配最优声学标签）</span>
            <span class="cc-vo-meta">{{ customPrompt.trim().length }} / 400</span>
          </span>
          <input
            v-model="customPrompt"
            type="text"
            maxlength="400"
            class="cc-note-input"
            placeholder="例如：东方山水宣传片，古筝竹笛清脆开场，后半段弦乐大气推升（可留空直接按上方标签生成）"
          />
        </label>
      </div>

      <!-- Unified Price + Generate CTA -->
      <div class="cc-ai-bgm-action-bar">
        <div class="cc-ai-bgm-action-left">
          <label v-if="models.length > 1" class="cc-ai-bgm-model-select">
            <span>模型</span>
            <select v-model="selectedModelId" class="cc-vo-select">
              <option v-for="m in models" :key="m.id" :value="m.id">{{ m.name }}</option>
            </select>
          </label>
          <span v-else-if="activeModel" class="cc-bgm-badge">{{ activeModel.name }}</span>

          <span class="cc-ai-bgm-quote-text">
            <template v-if="quoting">核算报价中…</template>
            <template v-else-if="quote">
              单曲 <b>{{ formatAudioCost(quote.estimated_cost, quote.currency) }}</b> · 独享纯音乐（默认从头自然起播 + 结尾渐弱）
              <span v-if="quote.can_fund === false" class="cc-vo-err" style="margin-left: 6px">
                永久余额不足（不支持赠金）
              </span>
            </template>
            <template v-else-if="fallbackEstimatedText">
              {{ fallbackEstimatedText }}
            </template>
          </span>
        </div>

        <button
          type="button"
          class="cc-btn is-primary"
          :disabled="!canSubmit || submitting || hasInFlightTask"
          @click="submitGeneration"
        >
          <template v-if="submitting">提交中…</template>
          <template v-else-if="hasInFlightTask">正在作曲中…</template>
          <template v-else>生成专属 BGM</template>
        </button>
      </div>

      <div v-if="errorMessage" class="cc-hint-box is-warn" role="alert">{{ errorMessage }}</div>

      <!-- In-flight Async Generation Progress Card -->
      <div v-if="inFlightAssets.length > 0" class="cc-ai-bgm-progress-card" role="status" aria-live="polite">
        <div class="cc-ai-bgm-eq" aria-hidden="true">
          <span /><span /><span /><span />
        </div>
        <div class="cc-ai-bgm-progress-copy">
          <strong>正在为您原创作曲：{{ inFlightAssets[0]!.title }}</strong>
          <p class="cc-vo-meta">
            Suno V6 正在编曲并分析波形，通常需 40–55 秒；完成后将自动选用并默认从 0:00 原生起播。
          </p>
        </div>
        <button type="button" class="cc-btn is-sm" @click="pollInFlightTasks">立即刷新</button>
      </div>

      <!-- Generated AI BGM Library -->
      <div class="cc-ai-bgm-library">
        <div class="cc-export-card-top">
          <strong class="cc-ai-bgm-lib-title">我的 AI 原创配乐（{{ groupedAiBgms.length }}）</strong>
          <span v-if="groupedAiBgms.length > 0" class="cc-vo-meta">选中后默认 0:00 起播，可在下方波形区手动精调</span>
        </div>

        <div v-if="groupedAiBgms.length === 0" class="cc-hint-box">
          暂无已生成的 AI 配乐。选一个场景标签或输入一句话，即可获得专属商用纯音乐。
        </div>

        <div v-else class="cc-export-list">
          <article
            v-for="group in groupedAiBgms"
            :key="group.key"
            class="cc-ai-bgm-item"
            :class="{ 'is-selected': isGroupSelected(group) }"
          >
            <div class="cc-ai-bgm-item-main">
              <div class="cc-ai-bgm-item-head">
                <strong class="cc-ai-bgm-item-title">{{ activeTakeForGroup(group).title }}</strong>
                <span
                  v-if="presetLabelForAsset(activeTakeForGroup(group))"
                  class="cc-bgm-badge is-accent"
                >
                  {{ presetLabelForAsset(activeTakeForGroup(group)) }}
                </span>
              </div>

              <div class="cc-ai-bgm-item-meta">
                <span>{{ formatAudioDuration(activeTakeForGroup(group).duration_ms) || '生成中' }}</span>
                <span v-if="activeTakeForGroup(group).metadata?.climax_ms" class="cc-ai-bgm-climax-chip">
                  🔥 高潮 {{ formatTimelineMs(activeTakeForGroup(group).metadata!.climax_ms!) }}
                </span>
                <span v-if="activeTakeForGroup(group).status === 'failed'" class="cc-vo-err">
                  {{ activeTakeForGroup(group).error_message || '生成失败' }}
                </span>
              </div>

              <!-- Mini 24-bar sparkline preview -->
              <div
                v-if="miniBarsForAsset(activeTakeForGroup(group)).length > 0"
                class="cc-ai-bgm-sparkline"
                aria-hidden="true"
              >
                <span
                  v-for="(bar, idx) in miniBarsForAsset(activeTakeForGroup(group))"
                  :key="idx"
                  class="cc-ai-bgm-spark-bar"
                  :class="{ 'is-hot': bar.hot }"
                  :style="{ height: `${bar.pct}%` }"
                />
              </div>
            </div>

            <div class="cc-ai-bgm-item-controls">
              <!-- Keep backward-compatible A/B switcher only for historical dual-take batches -->
              <div
                v-if="group.isDualTake && group.takeB"
                class="cc-ai-bgm-ab-switch"
                role="group"
                aria-label="切换双版配乐"
              >
                <button
                  type="button"
                  class="cc-ai-bgm-ab-btn"
                  :class="{ 'is-active': activeTakeForGroup(group).id === group.takeA.id }"
                  @click="switchGroupTake(group, 'A')"
                >
                  版本 A
                </button>
                <button
                  type="button"
                  class="cc-ai-bgm-ab-btn"
                  :class="{ 'is-active': activeTakeForGroup(group).id === group.takeB.id }"
                  @click="switchGroupTake(group, 'B')"
                >
                  版本 B
                </button>
              </div>

              <div class="cc-export-card-actions">
                <button
                  v-if="activeTakeForGroup(group).status === 'completed'"
                  type="button"
                  class="cc-btn is-sm"
                  @click="emit('previewAsset', activeTakeForGroup(group).id)"
                >
                  {{ playingBgmKey === `asset:${activeTakeForGroup(group).id}` ? '停止' : '试听' }}
                </button>
                <button
                  v-if="activeTakeForGroup(group).status === 'completed'"
                  type="button"
                  class="cc-btn is-sm"
                  :class="{ 'is-primary': selectedAudioId === activeTakeForGroup(group).id }"
                  @click="emit('selectAsset', activeTakeForGroup(group))"
                >
                  {{ selectedAudioId === activeTakeForGroup(group).id ? '已选用' : '选用' }}
                </button>
                <span v-else-if="activeTakeForGroup(group).status === 'processing' || activeTakeForGroup(group).status === 'pending'" class="cc-pill is-live-pulse">
                  生成中…
                </span>
                <button
                  v-if="activeTakeForGroup(group).status !== 'processing' && activeTakeForGroup(group).status !== 'pending'"
                  type="button"
                  class="cc-vo-clear-btn"
                  title="删除该音频"
                  @click="emit('deleteAsset', activeTakeForGroup(group).id)"
                >
                  删
                </button>
              </div>
            </div>
          </article>
        </div>
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import {
  audioStudioApi,
  BGM_CATEGORY_LABELS,
  BGM_PRESET_TAG_LABELS,
  formatAudioCost,
  formatAudioDuration,
  groupBgmAssetsByBatch,
  type AudioStudioBGMPayload,
  type AudioStudioBGMPresetTag,
  type AudioStudioBGMQuote,
  type AudioStudioModel,
  type CanvasAudioAsset,
  type GroupedBgmAssetEntry,
} from './audioApi'
import { formatTimelineMs } from './exportApi'
import { getApiErrorMessage } from './api'

const DEFAULT_FALLBACK_TAGS: readonly AudioStudioBGMPresetTag[] = [
  { id: 'ecommerce-promo', label: '电商宣传', category: 'commercial', description: '轻快动感节拍，强节奏种草带货氛围', mood: 'bright-brand' },
  { id: 'ecommerce-luxury', label: '高定轻奢', category: 'commercial', description: '细腻弦乐与极简电子质感，凸显品牌格调', mood: 'bright-brand' },
  { id: 'gov-grand', label: '政企大气', category: 'corporate', description: '恢弘管弦交响与铜管齐鸣，展现宏大格局', mood: 'cinematic-horizon' },
  { id: 'gov-documentary', label: '人文纪实', category: 'corporate', description: '温暖弦乐与钢琴铺底，娓娓道来时代故事', mood: 'cinematic-horizon' },
  { id: 'guofeng-cultural', label: '文旅国风', category: 'cultural', description: '古筝、竹笛、二胡与堂鼓交织的东方山水气象', mood: 'oriental-mist', anti_japanese_guard: true },
  { id: 'guofeng-epic', label: '国潮史诗', category: 'cultural', description: '琵琶轮指配战鼓雷鸣，燃情国潮大片节奏', mood: 'oriental-mist', anti_japanese_guard: true },
  { id: 'tech-launch', label: '科技发布', category: 'tech', description: '精准脉冲合成器与未来感律动，适合新品发布', mood: 'neon-cyber' },
  { id: 'tech-cyber', label: '赛博霓虹', category: 'tech', description: 'Synthwave 暗夜霓虹与强烈低音推进', mood: 'neon-cyber' },
  { id: 'warm-healing', label: '温暖治愈', category: 'lifestyle', description: '清澈原声钢琴与柔和木吉他，疗愈情绪氛围', mood: 'warm-healing' },
  { id: 'vlog-sunny', label: '轻快日常', category: 'lifestyle', description: '阳光指弹吉他与轻打击乐，自然轻松节奏', mood: 'warm-healing' },
  { id: 'suspense-twist', label: '悬疑反转', category: 'narrative', description: '低频脉冲与紧绷弦乐，制造强悬念反转张力', mood: 'noir-tension' },
  { id: 'epic-trailer', label: '电影预告', category: 'narrative', description: '史诗定音鼓、低音铜管与宏大情绪爬坡', mood: 'cinematic-horizon' },
  { id: 'youth-energy', label: '燃情活力', category: 'commercial', description: '高能电子流行与鼓点卡点，适合快剪混剪', mood: 'bright-brand' },
  { id: 'ambient-zen', label: '禅意留白', category: 'cultural', description: '空灵古琴、萧声与自然留白，东方美学意境', mood: 'oriental-mist', anti_japanese_guard: true },
]

const props = defineProps<{
  enabled: boolean
  boardId: string
  models: readonly AudioStudioModel[]
  presetTags: readonly AudioStudioBGMPresetTag[]
  assets: readonly CanvasAudioAsset[]
  selectedAudioId: string
  playingBgmKey: string
  directorPresetTag?: string
  directorPromptHint?: string
}>()

const emit = defineEmits<{
  selectAsset: [asset: CanvasAudioAsset]
  previewAsset: [assetId: string]
  deleteAsset: [assetId: string]
  assetsChanged: []
  assetCompleted: [asset: CanvasAudioAsset]
}>()

const activeCategory = ref('all')
const selectedPresetTag = ref('guofeng-cultural')
const customPrompt = ref('')
const selectedModelId = ref('')
const submitting = ref(false)
const quoting = ref(false)
const quote = ref<AudioStudioBGMQuote | null>(null)
const errorMessage = ref('')

// Per-batch selected take ('A' | 'B') for historical dual-take items
const activeTakeByBatch = reactive<Record<string, 'A' | 'B'>>({})

let quoteTimer: ReturnType<typeof setTimeout> | null = null
let pollTimer: ReturnType<typeof setInterval> | null = null

const normalizedTags = computed(() =>
  props.presetTags && props.presetTags.length > 0 ? props.presetTags : DEFAULT_FALLBACK_TAGS,
)

const categoryTabs = computed(() => {
  const seen = new Set<string>(['all'])
  for (const tag of normalizedTags.value) {
    if (tag.category) seen.add(tag.category)
  }
  return Array.from(seen).map(id => ({
    id,
    label: BGM_CATEGORY_LABELS[id] ?? id,
  }))
})

const filteredTags = computed(() => {
  if (activeCategory.value === 'all') return normalizedTags.value
  return normalizedTags.value.filter(t => t.category === activeCategory.value)
})

const selectedTagObj = computed(
  () => normalizedTags.value.find(t => t.id === selectedPresetTag.value) ?? null,
)

const activeModel = computed(
  () => props.models.find(m => m.id === selectedModelId.value) ?? props.models[0] ?? null,
)

const directorPresetTagLabel = computed(() =>
  props.directorPresetTag ? BGM_PRESET_TAG_LABELS[props.directorPresetTag] ?? props.directorPresetTag : '',
)

const aiAssetsOnly = computed(() => props.assets.filter(a => a.source === 'ai_bgm_generated'))
const groupedAiBgms = computed(() => groupBgmAssetsByBatch(aiAssetsOnly.value))

const inFlightAssets = computed(() =>
  aiAssetsOnly.value.filter(a => a.status === 'pending' || a.status === 'processing'),
)
const hasInFlightTask = computed(() => inFlightAssets.value.length > 0)

const canSubmit = computed(() => {
  if (!props.enabled) return false
  if (quote.value && quote.value.can_fund === false) return false
  return Boolean(selectedPresetTag.value || customPrompt.value.trim())
})

const fallbackEstimatedText = computed(() => {
  const m = activeModel.value
  if (!m || !m.price_per_request) return ''
  return `统一单曲价 ${formatAudioCost(m.price_per_request, m.currency || 'USD')}`
})

function presetLabelForAsset(asset: CanvasAudioAsset): string {
  const tag = asset.metadata?.preset_tag
  if (!tag) return ''
  return BGM_PRESET_TAG_LABELS[tag] ?? tag
}

function activeTakeForGroup(group: GroupedBgmAssetEntry): CanvasAudioAsset {
  if (!group.isDualTake || !group.takeB) return group.takeA
  const choice = activeTakeByBatch[group.key]
  if (choice === 'B') return group.takeB
  if (choice === 'A') return group.takeA
  if (props.selectedAudioId === group.takeB.id) return group.takeB
  return group.takeA
}

function isGroupSelected(group: GroupedBgmAssetEntry): boolean {
  return props.selectedAudioId === group.takeA.id || (Boolean(group.takeB) && props.selectedAudioId === group.takeB!.id)
}

function switchGroupTake(group: GroupedBgmAssetEntry, label: 'A' | 'B'): void {
  activeTakeByBatch[group.key] = label
  const nextAsset = label === 'B' && group.takeB ? group.takeB : group.takeA
  if (isGroupSelected(group) && nextAsset.status === 'completed') {
    emit('selectAsset', nextAsset)
  }
}

function miniBarsForAsset(asset: CanvasAudioAsset): Array<{ pct: number; hot: boolean }> {
  const curve = asset.metadata?.energy_curve
  if (!curve || curve.length < 4) return []
  const count = 24
  const climaxRatio =
    asset.duration_ms > 0 && asset.metadata?.climax_ms ? asset.metadata.climax_ms / asset.duration_ms : -1
  const out: Array<{ pct: number; hot: boolean }> = []
  for (let i = 0; i < count; i++) {
    const idx = Math.min(curve.length - 1, Math.floor((i / count) * curve.length))
    const val = Math.max(0.1, Math.min(1, curve[idx] ?? 0.2))
    const ratio = (i + 0.5) / count
    const hot = (climaxRatio >= 0 && Math.abs(ratio - climaxRatio) <= 0.07) || val >= 0.9
    out.push({ pct: Math.max(16, Math.round(val * 100)), hot })
  }
  return out
}

function togglePresetTag(tagId: string): void {
  selectedPresetTag.value = selectedPresetTag.value === tagId && customPrompt.value.trim() ? '' : tagId
  void fetchQuote()
}

function applyDirectorRecipe(): void {
  if (props.directorPresetTag && normalizedTags.value.some(t => t.id === props.directorPresetTag)) {
    selectedPresetTag.value = props.directorPresetTag
    activeCategory.value = 'all'
  }
  if (props.directorPromptHint) {
    customPrompt.value = props.directorPromptHint
  }
  void fetchQuote()
}

function buildPayload(): AudioStudioBGMPayload {
  const model = selectedModelId.value || activeModel.value?.id || undefined
  const tag = selectedTagObj.value
  const trimmedPrompt = customPrompt.value.trim()
  return {
    ...(model ? { model } : {}),
    mode: 'auto',
    ...(selectedPresetTag.value ? { preset_tag: selectedPresetTag.value } : {}),
    ...(trimmedPrompt ? { prompt: trimmedPrompt } : {}),
    ...(tag?.mood ? { mood: tag.mood } : {}),
    instrumental: true,
    board_id: props.boardId,
    ...(tag && !trimmedPrompt ? { title: `${tag.label} · AI 原创配乐` } : {}),
  }
}

async function fetchQuote(): Promise<void> {
  if (!props.enabled || (!selectedPresetTag.value && !customPrompt.value.trim())) {
    quote.value = null
    return
  }
  quoting.value = true
  try {
    quote.value = await audioStudioApi.quoteBGM(buildPayload())
  } catch {
    quote.value = null
  } finally {
    quoting.value = false
  }
}

function scheduleQuote(): void {
  if (quoteTimer) clearTimeout(quoteTimer)
  quoteTimer = setTimeout(() => {
    void fetchQuote()
  }, 180)
}

async function submitGeneration(): Promise<void> {
  if (!canSubmit.value || submitting.value) return
  submitting.value = true
  errorMessage.value = ''
  try {
    const requestId =
      typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
        ? `bgm-${crypto.randomUUID()}`
        : `bgm-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`
    const asset = await audioStudioApi.submitBGM({
      ...buildPayload(),
      request_id: requestId,
    })
    emit('assetsChanged')
    if (asset.status === 'completed') {
      emit('assetCompleted', asset)
    } else {
      ensurePolling()
    }
  } catch (err) {
    errorMessage.value = getApiErrorMessage(err, 'AI BGM 生成请求失败，请检查余额或稍后重试')
  } finally {
    submitting.value = false
  }
}

async function pollInFlightTasks(): Promise<void> {
  const pending = inFlightAssets.value
  if (pending.length === 0) {
    stopPolling()
    return
  }
  let anyChanged = false
  let completedAsset: CanvasAudioAsset | null = null
  for (const item of pending) {
    try {
      const updated = await audioStudioApi.getAsset(item.id)
      if (updated.status !== item.status) {
        anyChanged = true
        if (updated.status === 'completed' && !completedAsset) {
          completedAsset = updated
        }
      }
    } catch {
      // ignore transient polling error
    }
  }
  if (anyChanged) {
    emit('assetsChanged')
    if (completedAsset) {
      emit('assetCompleted', completedAsset)
    }
  }
}

function ensurePolling(): void {
  if (pollTimer) return
  pollTimer = setInterval(() => {
    void pollInFlightTasks()
  }, 4000)
}

function stopPolling(): void {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

watch(
  () => props.models,
  list => {
    if (list.length > 0 && !list.some(m => m.id === selectedModelId.value)) {
      selectedModelId.value = list[0]!.id
    }
  },
  { immediate: true },
)

watch(
  () => props.directorPresetTag,
  tag => {
    if (tag && normalizedTags.value.some(t => t.id === tag)) {
      selectedPresetTag.value = tag
    }
  },
  { immediate: true },
)

watch(
  () => [props.enabled, selectedPresetTag.value, selectedModelId.value],
  () => {
    if (props.enabled) void fetchQuote()
  },
  { immediate: true },
)

watch(
  () => customPrompt.value,
  () => {
    if (props.enabled) {
      scheduleQuote()
    }
  },
)

watch(
  hasInFlightTask,
  active => {
    if (active) ensurePolling()
    else stopPolling()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  if (quoteTimer) clearTimeout(quoteTimer)
  stopPolling()
})
</script>
