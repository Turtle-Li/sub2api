<template>
  <div class="as-rail-body">
    <div v-if="!catalog?.bgm_enabled || bgmModels.length === 0" class="as-alert is-warn">
      当前账号暂未开启 AI 音乐与写歌渠道（Suno），请联系管理员启用。
    </div>

    <template v-else>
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

      <!-- Full Vocal Song: Unified Songwriter Canvas -->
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

          <textarea
            ref="lyricsInput"
            v-model="lyrics"
            class="as-canvas-textarea is-lyrics"
            maxlength="5000"
            :disabled="submitting"
            placeholder="[Verse]&#10;写下你的主歌与故事画面…&#10;&#10;[Chorus]&#10;写下最想被唱出的副歌旋律…"
          />

          <div class="as-canvas-toolbar">
            <div class="as-chip-row">
              <button
                v-for="marker in lyricMarkers"
                :key="marker"
                type="button"
                class="as-chip"
                :disabled="submitting"
                @click="insertLyricMarker(marker)"
              >
                {{ marker }}
              </button>
              <button type="button" class="as-chip" :disabled="submitting" @click="fillSampleSong">
                示例歌词
              </button>
            </div>
            <span class="as-counter">{{ lyricsRunes }} / 5000</span>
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
            placeholder="补充乐器、节奏或情绪（选填；留空按场景极速交付，填写自定义描述则私密生成 A/B 双版）"
          />
        </div>
      </template>

      <div v-if="errorMessage" class="as-alert is-error" role="alert">{{ errorMessage }}</div>
    </template>
  </div>

  <div v-if="catalog?.bgm_enabled && bgmModels.length > 0" class="as-rail-foot">
    <!-- Smart Delivery Contract Strip -->
    <div class="as-delivery-strip">
      <span class="as-delivery-left">
        <span class="as-delivery-dot" aria-hidden="true" />
        <span v-if="effectiveDual">
          <strong>A/B 双版全交付</strong>（私密独享 · 2 首对比）
        </span>
        <span v-else>
          <strong>标准场景单曲</strong>
          <template v-if="quote?.spare_pool_hit"> · 命中极速库存</template>
          <template v-else> · 场景精配</template>
        </span>
      </span>
      <button
        v-if="canTogglePresetDual"
        type="button"
        class="as-delivery-toggle"
        @click="preferDualOnPreset = !preferDualOnPreset"
      >
        {{ preferDualOnPreset ? '切回极速单曲' : '改要双版对比' }}
      </button>
    </div>

    <div v-if="quote?.can_fund === false" class="as-alert is-warn">
      当前永久余额不足（不支持赠金），请先充值后再创作。
    </div>

    <div class="as-action-row">
      <select
        v-model="selectedModelId"
        class="as-select-chip"
        aria-label="作曲模型"
        :disabled="submitting"
      >
        <option v-for="m in bgmModels" :key="m.id" :value="m.id">{{ m.name }}</option>
      </select>

      <button
        type="button"
        class="as-cta-btn"
        :disabled="!canSubmit || submitting || quote?.can_fund === false"
        @click="submit"
      >
        <span>{{ submitting ? '正在提交创作…' : mode === 'song' ? '创作 AI 歌曲' : '生成纯音乐' }}</span>
        <span v-if="displayPrice" class="as-cta-price">{{ displayPrice }}</span>
      </button>
    </div>

    <div class="as-foot-meta">
      <span>{{ quoting ? '实时核算费用…' : '仅永久余额计费 · 失败自动退额' }}</span>
      <span>{{ effectiveDual ? '一次生成 2 首' : '一次交付 1 首' }}</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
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

const props = defineProps<{
  catalog: AudioStudioCatalog | null
  initialSubMode?: 'bgm' | 'song'
}>()

const emit = defineEmits<{
  created: [asset: CanvasAudioAsset]
}>()

const mode = ref<'bgm' | 'song'>(props.initialSubMode === 'bgm' ? 'bgm' : 'song')
const selectedModelId = ref('')
const preferDualOnPreset = ref(false)
const activeCategory = ref('all')
const selectedPresetTag = ref('ecommerce-promo')
const prompt = ref('')
const title = ref('')
const lyrics = ref('')
const vocalGender = ref<'' | 'f' | 'm'>('')
const lyricsInput = ref<HTMLTextAreaElement | null>(null)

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
const lyricsRunes = computed(() => Array.from(lyrics.value).length)

// Only pure official scene preset (BGM + tag selected + no custom prompt) qualifies for single-take spare pool.
const isPurePresetBgm = computed(() => {
  return mode.value === 'bgm' && Boolean(selectedPresetTag.value) && prompt.value.trim().length === 0
})

const canTogglePresetDual = computed(() => isPurePresetBgm.value)

const effectiveDual = computed(() => {
  if (mode.value === 'song') return true
  if (!isPurePresetBgm.value) return true
  return preferDualOnPreset.value
})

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

const lyricMarkers = ['[Verse]', '[Chorus]', '[Bridge]', '[Outro]'] as const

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
  errorMessage.value = ''
}

function togglePresetTag(tagId: string) {
  selectedPresetTag.value = selectedPresetTag.value === tagId ? '' : tagId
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

function insertLyricMarker(marker: string) {
  const el = lyricsInput.value
  const snippet = (lyrics.value && !lyrics.value.endsWith('\n') ? '\n\n' : '') + `${marker}\n`
  if (!el) {
    lyrics.value += snippet
    return
  }
  const start = el.selectionStart ?? lyrics.value.length
  const end = el.selectionEnd ?? lyrics.value.length
  const prefix = lyrics.value.slice(0, start)
  const suffix = lyrics.value.slice(end)
  const leading = prefix && !prefix.endsWith('\n') ? '\n' : ''
  const inserted = `${leading}${marker}\n`
  lyrics.value = `${prefix}${inserted}${suffix}`
  void nextTick(() => {
    el.focus()
    const cursor = start + inserted.length
    el.setSelectionRange(cursor, cursor)
  })
}

function fillSampleSong() {
  if (!title.value.trim()) title.value = '晚风里的光'
  if (!prompt.value.trim()) {
    prompt.value = '华语治愈流行，清澈温暖人声，原声木吉他与轻钢琴，副歌温柔推进，94 BPM'
  }
  lyrics.value = `[Verse]
晚风轻轻拂过城市的霓虹
地铁驶过灯火闪烁的夜空
把白天的喧嚣折进衣袋里
抬头看见一颗微亮的星

[Chorus]
就让晚风带着我们往前走
在所有未完的梦里停留
就算世界偶尔会下雨会沉默
你眼里的光总能照亮我

[Outro]
慢慢走，夜色很温柔`
}

const canSubmit = computed(() => {
  if (!activeModel.value) return false
  if (mode.value === 'song') {
    return lyrics.value.trim().length > 0 && lyricsRunes.value <= 5000
  }
  return Boolean(selectedPresetTag.value || prompt.value.trim().length > 0)
})

function buildPayload(withRequestId: boolean): AudioStudioBGMPayload {
  const isSong = mode.value === 'song'
  const baseMode = effectiveDual.value ? 'custom_dual' : 'auto'
  return {
    model: activeModel.value?.id || 'suno-v6',
    mode: baseMode,
    instrumental: !isSong,
    ...(isSong
      ? {
          prompt: prompt.value.trim() || undefined,
          lyrics: lyrics.value.trim(),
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
  [mode, selectedModelId, preferDualOnPreset, selectedPresetTag, prompt, lyrics, vocalGender, () => props.catalog?.bgm_enabled],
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
