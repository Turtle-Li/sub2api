<template>
  <section class="cc-ai-bgm" aria-label="AI 生成 BGM 音乐工作台">
    <!-- Disabled State -->
    <div v-if="!enabled" class="cc-hint-box">
      <b>AI 生成 BGM 插件槽位已就绪：</b>
      管理员在后台启用 <code>Kie.ai Suno BGM</code> 专属渠道后，即可在此使用 14 套中文场景标签秒出独享配乐或自由定制双版原创 BGM。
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

      <!-- Mode Switcher: Preset Pool (Mode A) vs Custom Dual (Mode B) -->
      <div class="cc-ai-bgm-mode-bar" role="tablist" aria-label="AI BGM 生成模式">
        <button
          type="button"
          role="tab"
          class="cc-ai-bgm-mode-btn"
          :class="{ 'is-active': composerMode === 'preset_pool' }"
          :aria-selected="composerMode === 'preset_pool'"
          @click="composerMode = 'preset_pool'"
        >
          <span class="cc-ai-bgm-mode-title">
            <span>场景精选标签</span>
            <span class="cc-bgm-badge is-amber">省 50% · 秒出独享</span>
          </span>
          <span class="cc-ai-bgm-mode-desc">14 套电商 / 政企 / 文旅国风专业声学配方，独享绝不撞曲</span>
        </button>

        <button
          type="button"
          role="tab"
          class="cc-ai-bgm-mode-btn"
          :class="{ 'is-active': composerMode === 'custom_dual' }"
          :aria-selected="composerMode === 'custom_dual'"
          @click="composerMode = 'custom_dual'"
        >
          <span class="cc-ai-bgm-mode-title">
            <span>自定义描述词</span>
            <span class="cc-bgm-badge is-accent">一单双版 A/B</span>
          </span>
          <span class="cc-ai-bgm-mode-desc">自由输入风格与器乐要求，一次交付版本 A / B 两首任选</span>
        </button>
      </div>

      <!-- Mode A: Curated Chinese Scene Tags -->
      <div v-if="composerMode === 'preset_pool'" class="cc-ai-bgm-preset-pane">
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
            @click="selectPresetTag(tag.id)"
          >
            <div class="cc-ai-bgm-tag-top">
              <strong>{{ tag.label }}</strong>
              <span class="cc-ai-bgm-tag-badges">
                <span
                  v-if="tag.spare_pool_available"
                  class="cc-bgm-badge is-amber"
                  title="未曝光独享池有现货，认领后立刻销毁，0.2 秒极速交付"
                >
                  ⚡ 秒出
                </span>
                <span
                  v-if="tag.anti_japanese_guard"
                  class="cc-bgm-badge is-accent"
                  title="中国五声音阶与民族器乐声学增强，自动排除日式器乐串风"
                >
                  纯正国风
                </span>
              </span>
            </div>
            <p class="cc-ai-bgm-tag-desc">{{ tag.description }}</p>
          </button>
        </div>
      </div>

      <!-- Mode B: Custom Prompt Dual-Take Composer -->
      <div v-else class="cc-ai-bgm-custom-pane">
        <label class="cc-vo-field">
          <span class="cc-ai-bgm-field-head">
            <span>配乐氛围与器乐描述（支持中 / 英文）</span>
            <span class="cc-vo-meta">{{ customPrompt.trim().length }} / 400</span>
          </span>
          <textarea
            v-model="customPrompt"
            rows="3"
            maxlength="400"
            class="cc-note-input cc-ai-bgm-textarea"
            placeholder="例如：古筝与竹笛婉转开篇，中段加入大提琴与堂鼓强力推向高潮，适合高端文旅风光大片，纯音乐无人声"
          />
        </label>

        <div class="cc-ai-bgm-idea-row">
          <span class="cc-vo-meta">快捷灵感：</span>
          <button
            v-for="sample in CUSTOM_PROMPT_SAMPLES"
            :key="sample.label"
            type="button"
            class="cc-ai-bgm-idea-chip"
            @click="applyCustomSample(sample)"
          >
            {{ sample.label }}
          </button>
        </div>

        <div class="cc-ai-bgm-custom-opts">
          <label class="cc-vo-field">
            <span>曲目标题（可选）</span>
            <input
              v-model="customTitle"
              type="text"
              maxlength="80"
              class="cc-note-input"
              placeholder="默认按描述自动命名"
            />
          </label>
          <label class="cc-vo-field">
            <span>基础声学增强标签（可选）</span>
            <select v-model="customEnhanceTag" class="cc-vo-select">
              <option value="">不叠加（按描述词直出）</option>
              <option v-for="tag in normalizedTags" :key="tag.id" :value="tag.id">
                {{ tag.label }}{{ tag.anti_japanese_guard ? '（含防串日风）' : '' }}
              </option>
            </select>
          </label>
        </div>
      </div>

      <!-- Model + Live Quote + Generate CTA -->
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
              预估 <b>{{ formatAudioCost(quote.estimated_cost, quote.currency) }}</b>
              <template v-if="quote.mode === 'preset_pool'">
                · {{ quote.spare_pool_hit ? '⚡ 命中独享池 0.2s 秒出' : '独享新曲（约 45s）' }}
              </template>
              <template v-else>
                · 一单交付 <b>{{ quote.takes_count || 2 }} 首</b>（版本 A / B）
              </template>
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
          <template v-else-if="composerMode === 'preset_pool' && isSelectedTagInstant">⚡ 秒领独享配乐</template>
          <template v-else-if="composerMode === 'preset_pool'">生成场景专属 BGM</template>
          <template v-else>生成双版定制 BGM（A / B）</template>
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
            Suno V6 正在编曲并自动分析高潮点波形，通常需 40–55 秒；完成后将自动选中并点亮高潮对齐器。
          </p>
        </div>
        <button type="button" class="cc-btn is-sm" @click="pollInFlightTasks">立即刷新</button>
      </div>

      <!-- Generated AI BGM Library with A/B Variant Switcher -->
      <div class="cc-ai-bgm-library">
        <div class="cc-export-card-top">
          <strong class="cc-ai-bgm-lib-title">我的 AI 原创配乐（{{ groupedAiBgms.length }}）</strong>
          <span v-if="groupedAiBgms.length > 0" class="cc-vo-meta">点击「选用」即可在下方波形区对齐高潮点</span>
        </div>

        <div v-if="groupedAiBgms.length === 0" class="cc-hint-box">
          暂无已生成的 AI 配乐。选一个场景标签或输入描述词，即可立刻获得专属商用纯音乐。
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
                <span v-if="activeTakeForGroup(group).metadata?.from_spare_pool" class="cc-bgm-badge is-amber">
                  ⚡ 秒出独享
                </span>
                <span v-else-if="group.isDualTake" class="cc-bgm-badge is-accent">
                  双版定制
                </span>
                <span
                  v-if="presetLabelForAsset(activeTakeForGroup(group))"
                  class="cc-bgm-badge"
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
              <!-- A / B Take Switcher for Custom Dual-Take -->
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
  type CanvasBGMMode,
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

const CUSTOM_PROMPT_SAMPLES = [
  {
    label: '东方山水国风',
    tag: 'guofeng-cultural',
    prompt: '东方山水画卷，古筝与竹笛婉转开篇，中段加入二胡与雄浑堂鼓推向高潮，纯音乐无人声',
  },
  {
    label: '高端新品科技发布',
    tag: 'tech-launch',
    prompt: '极简现代科技发布会配乐，精准电子脉冲开场，中段层层叠加氛围合成器与震撼低音落地',
  },
  {
    label: '电商爆款快剪节奏',
    tag: 'ecommerce-promo',
    prompt: '明亮轻快时尚电商宣传配乐，清晰鼓点卡点，活力吉他与轻电音推进，节奏抓耳',
  },
] as const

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

const composerMode = ref<CanvasBGMMode>('preset_pool')
const activeCategory = ref('all')
const selectedPresetTag = ref('guofeng-cultural')
const customPrompt = ref('')
const customTitle = ref('')
const customEnhanceTag = ref('')
const selectedModelId = ref('')
const submitting = ref(false)
const quoting = ref(false)
const quote = ref<AudioStudioBGMQuote | null>(null)
const errorMessage = ref('')

// Per-batch selected take ('A' | 'B')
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
  () => normalizedTags.value.find(t => t.id === selectedPresetTag.value) ?? normalizedTags.value[0] ?? null,
)

const isSelectedTagInstant = computed(() => Boolean(quote.value?.spare_pool_hit || selectedTagObj.value?.spare_pool_available))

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
  if (composerMode.value === 'preset_pool') return Boolean(selectedPresetTag.value)
  return customPrompt.value.trim().length > 0
})

const fallbackEstimatedText = computed(() => {
  const m = activeModel.value
  if (!m || !m.price_per_request) return ''
  const ratio = composerMode.value === 'preset_pool' ? (m.spare_pool_discount_ratio ?? 0.5) : 1
  const est = m.price_per_request * ratio
  return `参考价 ${formatAudioCost(est, m.currency || 'USD')}`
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
  // If user is currently using this batch as the selected BGM, seamlessly swap the waveform & selection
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

function selectPresetTag(tagId: string): void {
  selectedPresetTag.value = tagId
  scheduleQuote()
}

function applyCustomSample(sample: (typeof CUSTOM_PROMPT_SAMPLES)[number]): void {
  customPrompt.value = sample.prompt
  customEnhanceTag.value = sample.tag
  scheduleQuote()
}

function applyDirectorRecipe(): void {
  if (props.directorPresetTag && normalizedTags.value.some(t => t.id === props.directorPresetTag)) {
    selectedPresetTag.value = props.directorPresetTag
    activeCategory.value = 'all'
    if (props.directorPromptHint && !props.directorPresetTag) {
      composerMode.value = 'custom_dual'
      customPrompt.value = props.directorPromptHint
    } else {
      composerMode.value = 'preset_pool'
      if (props.directorPromptHint) {
        customPrompt.value = props.directorPromptHint
        customEnhanceTag.value = props.directorPresetTag
      }
    }
  } else if (props.directorPromptHint) {
    composerMode.value = 'custom_dual'
    customPrompt.value = props.directorPromptHint
  }
  scheduleQuote()
}

function buildPayload(): AudioStudioBGMPayload {
  const model = selectedModelId.value || activeModel.value?.id || undefined
  if (composerMode.value === 'preset_pool') {
    const tag = selectedTagObj.value
    return {
      ...(model ? { model } : {}),
      mode: 'preset_pool',
      preset_tag: selectedPresetTag.value,
      ...(tag?.mood ? { mood: tag.mood } : {}),
      instrumental: true,
      board_id: props.boardId,
      title: tag ? `${tag.label} · AI 原创配乐` : undefined,
    }
  }
  return {
    ...(model ? { model } : {}),
    mode: 'custom_dual',
    prompt: customPrompt.value.trim(),
    ...(customEnhanceTag.value ? { preset_tag: customEnhanceTag.value } : {}),
    instrumental: true,
    board_id: props.boardId,
    ...(customTitle.value.trim() ? { title: customTitle.value.trim() } : {}),
  }
}

async function fetchQuote(): Promise<void> {
  if (!props.enabled || !canSubmit.value) {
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
  () => [props.enabled, composerMode.value, selectedPresetTag.value, selectedModelId.value, customEnhanceTag.value],
  () => {
    if (props.enabled) void fetchQuote()
  },
  { immediate: true },
)

watch(
  () => customPrompt.value,
  () => {
    if (props.enabled && composerMode.value === 'custom_dual') {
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
