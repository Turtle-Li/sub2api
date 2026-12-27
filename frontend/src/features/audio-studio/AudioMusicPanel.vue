<template>
  <div class="as-rail-body">
    <!-- Loading skeleton prevents flashing "channel disabled" before catalog arrives -->
    <div v-if="isInitialLoading" class="as-panel-skeleton" role="status" aria-label="正在加载音频工坊配置">
      <div class="as-skel-bar is-seg" />
      <div class="as-skel-bar is-canvas" />
      <div class="as-skel-bar is-input" />
      <div class="as-skel-bar is-model" />
    </div>

    <div v-else-if="!catalog && catalogError" class="as-alert">
      模型目录暂未就绪，请点击上方「重试」重新读取。
    </div>

    <div v-else-if="catalog && (!catalog.bgm_enabled || bgmModels.length === 0)" class="as-alert is-warn">
      当前账号暂未开启 AI 音乐与写歌渠道（Suno），请联系管理员启用。
    </div>

    <template v-else-if="catalog">
      <!-- Mode Switch: Song vs Instrumental BGM -->
      <div class="as-seg" role="tablist" aria-label="音乐创作模式">
        <button
          type="button"
          role="tab"
          class="as-seg-btn"
          :class="{ 'is-active': mode === 'song' }"
          :aria-selected="mode === 'song'"
          @click="switchMode('song')"
        >
          AI 写歌（人声）
        </button>
        <button
          type="button"
          role="tab"
          class="as-seg-btn"
          :class="{ 'is-active': mode === 'bgm' }"
          :aria-selected="mode === 'bgm'"
          @click="switchMode('bgm')"
        >
          纯音乐 BGM
        </button>
      </div>

      <!-- Full Vocal Song: Chinese Structured Section Composer + Full Text Mode -->
      <template v-if="mode === 'song'">
        <div class="as-canvas-box">
          <div class="as-canvas-head">
            <input
              v-model="title"
              type="text"
              maxlength="80"
              class="as-inline-title"
              :disabled="submitting"
              placeholder="输入歌名（选填，留空自动提取）"
            />
            <div class="as-pill-group" role="radiogroup" aria-label="人声偏好">
              <button type="button" class="as-pill-opt" :class="{ 'is-active': vocalGender === '' }" @click="vocalGender = ''">自动</button>
              <button type="button" class="as-pill-opt" :class="{ 'is-active': vocalGender === 'f' }" @click="vocalGender = 'f'">女声</button>
              <button type="button" class="as-pill-opt" :class="{ 'is-active': vocalGender === 'm' }" @click="vocalGender = 'm'">男声</button>
            </div>
          </div>

          <div class="as-lyrics-modebar">
            <div class="as-pill-group" role="tablist" aria-label="歌词编辑方式">
              <button
                type="button"
                role="tab"
                class="as-pill-opt"
                :class="{ 'is-active': lyricsEditorMode === 'blocks' }"
                :aria-selected="lyricsEditorMode === 'blocks'"
                @click="switchLyricsEditorMode('blocks')"
              >
                分段写词
              </button>
              <button
                type="button"
                role="tab"
                class="as-pill-opt"
                :class="{ 'is-active': lyricsEditorMode === 'text' }"
                :aria-selected="lyricsEditorMode === 'text'"
                @click="switchLyricsEditorMode('text')"
              >
                全文粘贴
              </button>
            </div>

            <div class="as-lyrics-modebar-right">
              <button type="button" class="as-chip" :disabled="submitting" @click="fillSampleSong">
                填入示例
              </button>
              <span class="as-counter">{{ lyricsRunes }} / 5000</span>
            </div>
          </div>

          <!-- Visual Chinese Section Blocks -->
          <div v-if="lyricsEditorMode === 'blocks'" class="as-section-list">
            <div v-for="(block, idx) in lyricBlocks" :key="block.id" class="as-lyric-block">
              <div class="as-lyric-block-head">
                <span class="as-section-dot" :class="`is-${block.type}`" aria-hidden="true" />
                <select
                  v-model="block.type"
                  class="as-section-select"
                  :disabled="submitting"
                  :aria-label="`第 ${idx + 1} 段类型`"
                >
                  <option v-for="sec in LYRIC_SECTION_LIST" :key="sec.type" :value="sec.type">
                    {{ sec.label }}
                  </option>
                </select>
                <span class="as-section-hint">{{ LYRIC_SECTION_META[block.type].hint }}</span>

                <div class="as-block-actions">
                  <button
                    type="button"
                    class="as-block-btn"
                    title="上移一段"
                    aria-label="上移一段"
                    :disabled="submitting || idx === 0"
                    @click="moveLyricBlock(idx, -1)"
                  >
                    <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
                      <path d="m18 15-6-6-6 6" />
                    </svg>
                  </button>
                  <button
                    type="button"
                    class="as-block-btn"
                    title="下移一段"
                    aria-label="下移一段"
                    :disabled="submitting || idx === lyricBlocks.length - 1"
                    @click="moveLyricBlock(idx, 1)"
                  >
                    <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
                      <path d="m6 9 6 6 6-6" />
                    </svg>
                  </button>
                  <button
                    v-if="lyricBlocks.length > 1"
                    type="button"
                    class="as-block-btn is-danger"
                    title="删除段落"
                    aria-label="删除段落"
                    :disabled="submitting"
                    @click="removeLyricBlock(idx)"
                  >
                    <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
                      <line x1="18" x2="6" y1="6" y2="18" /><line x1="6" x2="18" y1="6" y2="18" />
                    </svg>
                  </button>
                </div>
              </div>

              <textarea
                :ref="el => setBlockTextareaRef(block.id, el)"
                v-model="block.content"
                class="as-lyric-block-input"
                rows="2"
                :disabled="submitting"
                :placeholder="LYRIC_SECTION_META[block.type].placeholder"
              />
            </div>
          </div>

          <!-- Full-Text Paste Editor with Chinese Markers -->
          <textarea
            v-else
            ref="lyricsInput"
            v-model="fullTextLyrics"
            class="as-canvas-textarea is-lyrics"
            maxlength="5000"
            :disabled="submitting"
            placeholder="[主歌]&#10;写下你的主歌与故事画面…&#10;&#10;[副歌]&#10;写下最想被唱出的高潮旋律…"
          />

          <div class="as-canvas-toolbar as-lyrics-addbar">
            <div class="as-chip-row">
              <button
                v-for="sec in LYRIC_SECTION_LIST"
                :key="sec.type"
                type="button"
                class="as-chip"
                :title="`添加${sec.label}（${sec.hint}）`"
                :disabled="submitting"
                @click="onQuickAddSection(sec.type)"
              >
                + {{ sec.label }}
              </button>
            </div>
          </div>
        </div>

        <div style="display: flex; flex-direction: column; gap: 7px">
          <div class="as-section-head">
            <span>曲风与编曲方向（选填）</span>
            <span class="as-meta-hint">留空默认现代流行编曲</span>
          </div>
          <input
            v-model="prompt"
            type="text"
            maxlength="400"
            class="as-clean-input"
            :disabled="submitting"
            placeholder="例如：华语抒情流行，清澈钢琴与暖弦乐，92 BPM"
          />
          <div class="as-chip-row">
            <button
              v-for="style in songStylePresets"
              :key="style.label"
              type="button"
              class="as-chip"
              :disabled="submitting"
              @click="appendSongStyle(style.value)"
            >
              + {{ style.label }}
            </button>
          </div>
        </div>
      </template>

      <!-- Instrumental BGM: Mood Atmosphere Grid + Optional Custom Prompt -->
      <template v-else>
        <div style="display: flex; flex-direction: column; gap: 8px">
          <div class="as-section-head">
            <span>声学场景预设</span>
            <span class="as-meta-hint">{{ selectedTagLabel ? `已选 · ${selectedTagLabel}` : '自由描述' }}</span>
          </div>

          <div class="as-chip-row" role="tablist" aria-label="场景分类">
            <button
              v-for="cat in categories"
              :key="cat.id"
              type="button"
              class="as-chip"
              :class="{ 'is-active': activeCategory === cat.id }"
              @click="activeCategory = cat.id"
            >
              {{ cat.label }}
            </button>
          </div>

          <div class="as-mood-grid">
            <button
              v-for="tag in filteredTags"
              :key="tag.id"
              type="button"
              class="as-mood-tile"
              :class="{ 'is-selected': selectedPresetTag === tag.id }"
              @click="togglePresetTag(tag.id)"
            >
              <div class="as-mood-head">
                <span class="as-mood-orb" :style="{ background: moodOrbColor(tag.category) }" aria-hidden="true" />
                <span class="as-mood-name">{{ tag.label }}</span>
                <span v-if="tag.anti_japanese_guard" class="as-tag-mini">国风</span>
                <span v-else-if="tag.spare_pool_available" class="as-tag-mini">秒出</span>
              </div>
              <p class="as-mood-desc">{{ tag.description }}</p>
            </button>
          </div>
        </div>

        <div class="as-canvas-box">
          <div class="as-canvas-head">
            <input
              v-model="title"
              type="text"
              maxlength="80"
              class="as-inline-title"
              :disabled="submitting"
              placeholder="作品标题（选填）"
            />
          </div>
          <textarea
            v-model="prompt"
            class="as-canvas-textarea"
            style="min-height: 76px"
            maxlength="600"
            :disabled="submitting"
            placeholder="自由描述乐器、节奏或情绪（选填；留空则直接按所选场景风格生成）"
          />
        </div>
      </template>

      <div v-if="errorMessage" class="as-alert is-error" role="alert">{{ errorMessage }}</div>
    </template>
  </div>

  <div v-if="!isInitialLoading && catalog?.bgm_enabled && bgmModels.length > 0" class="as-rail-foot">
    <div class="as-model-field">
      <div class="as-section-head">
        <span>作曲模型</span>
        <span v-if="bgmModels.length > 1" class="as-meta-hint">点击切换版本</span>
      </div>
      <AudioModelPicker
        v-model="selectedModelId"
        :options="modelPickerOptions"
        aria-label="选择作曲模型"
        :disabled="submitting"
      />
    </div>

    <div v-if="quote?.can_fund === false" class="as-alert is-warn">
      当前永久余额不足（不支持赠金），请先充值后再创作。
    </div>

    <button
      type="button"
      class="as-cta-btn"
      :disabled="!canSubmit || submitting || quote?.can_fund === false"
      @click="submit"
    >
      <span>{{ submitting ? '正在提交创作…' : mode === 'song' ? '创作 AI 歌曲' : '生成纯音乐' }}</span>
      <span v-if="displayPrice" class="as-cta-price">{{ displayPrice }}</span>
    </button>

    <div class="as-foot-meta">
      <span>{{ quoting ? '实时核算费用…' : '仅永久余额计费 · 失败自动退额' }}</span>
      <span v-if="mode === 'bgm' && quote?.spare_pool_hit" class="as-meta-accent">极速秒出</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch, type ComponentPublicInstance } from 'vue'
import {
  audioStudioApi,
  BGM_CATEGORY_LABELS,
  formatAudioCost,
  type AudioStudioBGMPayload,
  type AudioStudioBGMPresetTag,
  type AudioStudioBGMQuote,
  type AudioStudioCatalog,
  type CanvasAudioAsset,
} from '@/features/creative-canvas/audioApi'
import { createCanvasUuid } from '@/features/creative-canvas/document'
import { getApiErrorMessage } from '@/features/creative-canvas/api'
import AudioModelPicker, { type AudioModelOption } from './AudioModelPicker.vue'
import {
  createDefaultLyricBlocks,
  createLyricBlock,
  LYRIC_SECTION_LIST,
  LYRIC_SECTION_META,
  normalizeLyricsForSuno,
  parseTextToLyricBlocks,
  SAMPLE_SONG_BLOCKS,
  serializeBlocksToChineseText,
  type LyricSectionBlock,
  type LyricSectionType,
} from './lyricsStructure'

const props = defineProps<{
  catalog: AudioStudioCatalog | null
  catalogLoading?: boolean
  catalogError?: string
  initialSubMode?: 'bgm' | 'song'
}>()

const emit = defineEmits<{
  created: [asset: CanvasAudioAsset]
}>()

const isInitialLoading = computed(() => Boolean(props.catalogLoading && !props.catalog))

const mode = ref<'bgm' | 'song'>(props.initialSubMode === 'bgm' ? 'bgm' : 'song')
const selectedModelId = ref('')
const activeCategory = ref('all')
const selectedPresetTag = ref('ecommerce-promo')
const prompt = ref('')
const title = ref('')
const vocalGender = ref<'' | 'f' | 'm'>('')

const lyricsEditorMode = ref<'blocks' | 'text'>('blocks')
const lyricBlocks = ref<LyricSectionBlock[]>(createDefaultLyricBlocks())
const fullTextLyrics = ref('')
const lyricsInput = ref<HTMLTextAreaElement | null>(null)
const blockTextareaRefs = new Map<string, HTMLTextAreaElement>()

const quoting = ref(false)
const quote = ref<AudioStudioBGMQuote | null>(null)
const submitting = ref(false)
const errorMessage = ref('')
let quoteTimer: ReturnType<typeof setTimeout> | null = null
let quoteController: AbortController | null = null

const bgmModels = computed(() => props.catalog?.bgm_models ?? [])
const presetTags = computed<readonly AudioStudioBGMPresetTag[]>(() => props.catalog?.bgm_preset_tags ?? [])

const categories = computed(() => [
  { id: 'all', label: BGM_CATEGORY_LABELS.all },
  { id: 'commercial', label: BGM_CATEGORY_LABELS.commercial },
  { id: 'cultural', label: BGM_CATEGORY_LABELS.cultural },
  { id: 'tech', label: BGM_CATEGORY_LABELS.tech },
  { id: 'lifestyle', label: BGM_CATEGORY_LABELS.lifestyle },
  { id: 'narrative', label: BGM_CATEGORY_LABELS.narrative },
  { id: 'corporate', label: BGM_CATEGORY_LABELS.corporate },
])

const filteredTags = computed(() => {
  if (activeCategory.value === 'all') return presetTags.value
  return presetTags.value.filter(t => t.category === activeCategory.value)
})

const selectedTagLabel = computed(() => presetTags.value.find(t => t.id === selectedPresetTag.value)?.label || '')
const activeModel = computed(() => bgmModels.value.find(m => m.id === selectedModelId.value) ?? bgmModels.value[0] ?? null)

const modelPickerOptions = computed<AudioModelOption[]>(() =>
  bgmModels.value.map(m => {
    const idLower = m.id.toLowerCase()
    const isLatest = idLower === 'suno-v6.1' || idLower === 'suno-v6-1'
    const badge = isLatest
      ? '最新旗舰'
      : m.recommended
        ? '推荐'
        : m.tags?.[0] || ''
    return {
      key: m.id,
      id: m.id,
      name: m.label || m.name,
      provider: m.provider,
      badge: badge || undefined,
      subtitle: m.best_for || 'AI 完整写歌与纯音乐配乐',
      tags: m.tags,
      priceMain: m.price_per_request != null ? formatAudioCost(m.price_per_request, m.currency) : undefined,
      priceUnit: m.price_per_request != null ? '/次' : undefined,
      recommended: m.recommended,
    }
  }),
)

const rawChineseLyrics = computed(() => {
  if (lyricsEditorMode.value === 'blocks') {
    return serializeBlocksToChineseText(lyricBlocks.value)
  }
  return fullTextLyrics.value
})

const sunoLyrics = computed(() => normalizeLyricsForSuno(rawChineseLyrics.value))
const lyricsRunes = computed(() => Array.from(sunoLyrics.value).length)

const displayPrice = computed(() => {
  if (quote.value) return formatAudioCost(quote.value.estimated_cost, quote.value.currency)
  if (activeModel.value) return formatAudioCost(activeModel.value.price_per_request, activeModel.value.currency)
  return ''
})

const songStylePresets = [
  { label: '华语流行抒情', value: 'Mandopop ballad, emotional vocal, warm piano, sweeping strings, 86 BPM' },
  { label: '国风流行', value: 'Chinese guofeng pop, guzheng, bamboo flute, crisp percussion, lyrical vocal' },
  { label: '城市民谣', value: 'Indie acoustic folk pop, fingerpicked guitar, airy vocal, warm sunset vibe' },
  { label: '燃向摇滚', value: 'Anime pop rock, energetic electric guitar, driving live drums, soaring chorus' },
  { label: '赛博电子', value: 'Synthpop, shimmering neon arpeggios, punchy bass, modern vocal production' },
  { label: 'R&B 律动', value: 'Chill Chinese R&B, smooth electric piano, laid-back groove, silky vocal' },
] as const

function setBlockTextareaRef(id: string, el: Element | ComponentPublicInstance | null) {
  if (el instanceof HTMLTextAreaElement) {
    blockTextareaRefs.set(id, el)
  } else {
    blockTextareaRefs.delete(id)
  }
}

function switchLyricsEditorMode(next: 'blocks' | 'text') {
  if (lyricsEditorMode.value === next) return
  if (next === 'text') {
    fullTextLyrics.value = serializeBlocksToChineseText(lyricBlocks.value)
  } else {
    lyricBlocks.value = parseTextToLyricBlocks(fullTextLyrics.value)
  }
  lyricsEditorMode.value = next
}

function addLyricBlock(type: LyricSectionType) {
  const created = createLyricBlock(type, '')
  lyricBlocks.value = [...lyricBlocks.value, created]
  void nextTick(() => {
    const el = blockTextareaRefs.get(created.id)
    el?.focus()
    el?.scrollIntoView({ block: 'nearest' })
  })
}

function moveLyricBlock(index: number, delta: -1 | 1) {
  const target = index + delta
  if (target < 0 || target >= lyricBlocks.value.length) return
  const next = [...lyricBlocks.value]
  const [item] = next.splice(index, 1)
  next.splice(target, 0, item!)
  lyricBlocks.value = next
}

function removeLyricBlock(index: number) {
  if (lyricBlocks.value.length <= 1) return
  const next = [...lyricBlocks.value]
  next.splice(index, 1)
  lyricBlocks.value = next
}

function insertChineseMarkerInText(type: LyricSectionType) {
  const marker = `[${LYRIC_SECTION_META[type].label}]`
  const el = lyricsInput.value
  const snippet = (fullTextLyrics.value && !fullTextLyrics.value.endsWith('\n') ? '\n\n' : '') + `${marker}\n`
  if (!el) {
    fullTextLyrics.value += snippet
    return
  }
  const start = el.selectionStart ?? fullTextLyrics.value.length
  const end = el.selectionEnd ?? fullTextLyrics.value.length
  const prefix = fullTextLyrics.value.slice(0, start)
  const suffix = fullTextLyrics.value.slice(end)
  const leading = prefix && !prefix.endsWith('\n') ? '\n' : ''
  const inserted = `${leading}${marker}\n`
  fullTextLyrics.value = `${prefix}${inserted}${suffix}`
  void nextTick(() => {
    el.focus()
    const cursor = start + inserted.length
    el.setSelectionRange(cursor, cursor)
  })
}

function onQuickAddSection(type: LyricSectionType) {
  if (lyricsEditorMode.value === 'blocks') {
    addLyricBlock(type)
  } else {
    insertChineseMarkerInText(type)
  }
}

function moodOrbColor(category: string): string {
  switch (category) {
    case 'cultural': return 'linear-gradient(135deg, #10b981, #06b6d4)'
    case 'tech': return 'linear-gradient(135deg, #6366f1, #38bdf8)'
    case 'lifestyle': return 'linear-gradient(135deg, #f59e0b, #fb7185)'
    case 'narrative': return 'linear-gradient(135deg, #f43f5e, #7c3aed)'
    case 'corporate': return 'linear-gradient(135deg, #3b82f6, #14b8a6)'
    default: return 'linear-gradient(135deg, #0d9488, #34d399)'
  }
}

watch(
  () => props.initialSubMode,
  (next) => {
    if (next === 'bgm' || next === 'song') mode.value = next
  },
)

watch(
  () => props.catalog,
  (cat) => {
    if (!cat) return
    if (!selectedModelId.value && cat.bgm_models.length > 0) {
      selectedModelId.value = cat.bgm_models[0]!.id
    }
    if (cat.bgm_preset_tags?.length && !cat.bgm_preset_tags.some(t => t.id === selectedPresetTag.value)) {
      selectedPresetTag.value = cat.bgm_preset_tags[0]!.id
    }
  },
  { immediate: true },
)

function switchMode(next: 'bgm' | 'song') {
  if (mode.value === next) return
  mode.value = next
  quote.value = null
  errorMessage.value = ''
}

function togglePresetTag(tagId: string) {
  selectedPresetTag.value = selectedPresetTag.value === tagId ? '' : tagId
  quote.value = null
}

function appendSongStyle(styleText: string) {
  const clean = prompt.value.trim()
  if (!clean) {
    prompt.value = styleText
    return
  }
  if (!clean.includes(styleText)) {
    prompt.value = `${clean}, ${styleText}`.slice(0, 400)
  }
}

function fillSampleSong() {
  if (!title.value.trim()) title.value = '晚风里的光'
  if (!prompt.value.trim()) {
    prompt.value = '华语治愈流行，清澈温暖人声，原声木吉他与轻钢琴，副歌温柔推进，94 BPM'
  }
  const sampleBlocks = SAMPLE_SONG_BLOCKS.map(item => createLyricBlock(item.type, item.content))
  lyricBlocks.value = sampleBlocks
  fullTextLyrics.value = serializeBlocksToChineseText(sampleBlocks)
}

const canSubmit = computed(() => {
  if (!activeModel.value) return false
  if (mode.value === 'song') {
    return sunoLyrics.value.length > 0 && lyricsRunes.value <= 5000
  }
  return Boolean(selectedPresetTag.value || prompt.value.trim().length > 0)
})

function buildPayload(withRequestId: boolean): AudioStudioBGMPayload {
  const isSong = mode.value === 'song'
  const baseMode = isSong ? 'custom_dual' : 'auto'
  return {
    model: activeModel.value?.id || 'suno-v6',
    mode: baseMode,
    instrumental: !isSong,
    ...(isSong
      ? {
          prompt: prompt.value.trim() || undefined,
          lyrics: sunoLyrics.value,
          vocal_gender: vocalGender.value || undefined,
        }
      : {
          preset_tag: selectedPresetTag.value || undefined,
          prompt: prompt.value.trim() || undefined,
        }),
    title: title.value.trim() || undefined,
    ...(withRequestId ? { request_id: createCanvasUuid() } : {}),
  }
}

async function refreshQuote() {
  if (!props.catalog?.bgm_enabled || !canSubmit.value) {
    quote.value = null
    return
  }
  quoteController?.abort()
  quoteController = new AbortController()
  quoting.value = true
  try {
    quote.value = await audioStudioApi.quoteBGM(buildPayload(false), quoteController.signal)
  } catch {
    if (!quoteController.signal.aborted) quote.value = null
  } finally {
    quoting.value = false
  }
}

watch(
  [mode, selectedModelId, selectedPresetTag, prompt, sunoLyrics, vocalGender, () => props.catalog?.bgm_enabled],
  () => {
    if (quoteTimer) clearTimeout(quoteTimer)
    quoteTimer = setTimeout(() => {
      void refreshQuote()
    }, 320)
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  if (quoteTimer) clearTimeout(quoteTimer)
  quoteController?.abort()
})

async function submit() {
  if (!canSubmit.value || submitting.value) return
  submitting.value = true
  errorMessage.value = ''
  try {
    const asset = await audioStudioApi.submitBGM(buildPayload(true))
    emit('created', asset)
  } catch (err) {
    errorMessage.value = getApiErrorMessage(err, '作曲任务提交失败，请检查余额或稍后重试')
  } finally {
    submitting.value = false
  }
}
</script>
