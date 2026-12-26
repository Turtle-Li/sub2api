<template>
  <div class="as-rail-body">
    <div v-if="!catalog?.bgm_enabled || bgmModels.length === 0" class="as-alert is-warn">
      当前账号暂未开启 AI 写歌 / 配乐渠道（Suno）。请联系管理员启用后即可使用。
    </div>

    <template v-else>
      <!-- Sub-mode toggle: Instrumental BGM vs Full Vocal Song -->
      <div class="as-sub-switch" role="tablist" aria-label="音乐创作模式">
        <button
          type="button"
          role="tab"
          class="as-sub-btn"
          :class="{ 'is-active': mode === 'bgm' }"
          :aria-selected="mode === 'bgm'"
          @click="switchMode('bgm')"
        >
          纯音乐 BGM
        </button>
        <button
          type="button"
          role="tab"
          class="as-sub-btn"
          :class="{ 'is-active': mode === 'song' }"
          :aria-selected="mode === 'song'"
          @click="switchMode('song')"
        >
          AI 完整写歌（人声）
        </button>
      </div>

      <!-- Model & Dual Take -->
      <div class="as-row-2">
        <label class="as-field">
          <span class="as-field-head"><span>作曲模型</span></span>
          <select v-model="selectedModelId" class="as-select" :disabled="submitting">
            <option v-for="m in bgmModels" :key="m.id" :value="m.id">{{ m.name }}</option>
          </select>
        </label>

        <label class="as-field">
          <span class="as-field-head"><span>交付版本</span></span>
          <select v-model="takeMode" class="as-select" :disabled="submitting">
            <option value="single">单曲独享（1 首）</option>
            <option value="dual">双版挑稿（2 首对比）</option>
          </select>
        </label>
      </div>

      <!-- Instrumental BGM Controls -->
      <template v-if="mode === 'bgm'">
        <div class="as-field">
          <div class="as-field-head">
            <span>场景声学标签</span>
            <span class="as-field-meta">已选：{{ selectedTagLabel || '自由描述' }}</span>
          </div>
          <div class="as-chip-row" role="tablist" aria-label="配乐分类">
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

          <div class="as-preset-grid">
            <button
              v-for="tag in filteredTags"
              :key="tag.id"
              type="button"
              class="as-preset-card"
              :class="{ 'is-selected': selectedPresetTag === tag.id }"
              @click="togglePresetTag(tag.id)"
            >
              <div class="as-preset-top">
                <strong>{{ tag.label }}</strong>
                <span v-if="tag.anti_japanese_guard" class="as-badge is-accent">国风防串</span>
              </div>
              <p class="as-preset-desc">{{ tag.description }}</p>
            </button>
          </div>
        </div>

        <label class="as-field">
          <span class="as-field-head">
            <span>曲风与情绪补充（可选）</span>
            <span class="as-field-meta">{{ prompt.trim().length }} / 600</span>
          </span>
          <textarea
            v-model="prompt"
            class="as-textarea"
            rows="3"
            maxlength="600"
            :disabled="submitting"
            placeholder="例如：东方山水纪录片，古筝与竹笛轻缓开篇，中段弦乐与大鼓推向宽广高潮"
          />
        </label>
      </template>

      <!-- Full Vocal Song Controls -->
      <template v-else>
        <div class="as-row-2">
          <label class="as-field">
            <span class="as-field-head"><span>歌曲名称</span></span>
            <input
              v-model="title"
              type="text"
              maxlength="80"
              class="as-input"
              :disabled="submitting"
              placeholder="例如：夏夜星海"
            />
          </label>

          <div class="as-field">
            <span class="as-field-head"><span>演唱人声</span></span>
            <div class="as-sub-switch is-3" role="radiogroup" aria-label="演唱人声偏好">
              <button
                type="button"
                class="as-sub-btn"
                :class="{ 'is-active': vocalGender === '' }"
                @click="vocalGender = ''"
              >
                自动
              </button>
              <button
                type="button"
                class="as-sub-btn"
                :class="{ 'is-active': vocalGender === 'f' }"
                @click="vocalGender = 'f'"
              >
                女声
              </button>
              <button
                type="button"
                class="as-sub-btn"
                :class="{ 'is-active': vocalGender === 'm' }"
                @click="vocalGender = 'm'"
              >
                男声
              </button>
            </div>
          </div>
        </div>

        <div class="as-field">
          <div class="as-field-head">
            <span>曲风与编曲提示</span>
            <span class="as-field-meta">{{ prompt.trim().length }} / 400</span>
          </div>
          <input
            v-model="prompt"
            type="text"
            maxlength="400"
            class="as-input"
            :disabled="submitting"
            placeholder="例如：华语抒情流行，温暖女声，钢琴与弦乐，副歌情绪递进，92 BPM"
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

        <div class="as-field">
          <div class="as-field-head">
            <span>歌词编排</span>
            <span class="as-field-meta">{{ lyricsRunes }} / 5000 字</span>
          </div>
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
              填入示例歌词
            </button>
          </div>
          <textarea
            ref="lyricsInput"
            v-model="lyrics"
            class="as-textarea is-lyrics"
            rows="7"
            maxlength="5000"
            :disabled="submitting"
            placeholder="[Verse]&#10;路灯把雨夜拉得很长&#10;风吹过街角未熄的橱窗&#10;&#10;[Chorus]&#10;我们在星光落幕之前启航…"
          />
        </div>
      </template>

      <label v-if="mode === 'bgm'" class="as-field">
        <span class="as-field-head"><span>作品标题（选填）</span></span>
        <input
          v-model="title"
          type="text"
          maxlength="80"
          class="as-input"
          :disabled="submitting"
          placeholder="留空自动使用标签或风格标题"
        />
      </label>

      <div v-if="errorMessage" class="as-alert is-error" role="alert">{{ errorMessage }}</div>
    </template>
  </div>

  <div v-if="catalog?.bgm_enabled && bgmModels.length > 0" class="as-rail-foot">
    <div class="as-quote-summary">
      <span v-if="quoting">正在实时核算报价…</span>
      <span v-else-if="quote">
        {{ takeMode === 'dual' ? '双版挑稿' : mode === 'song' ? '完整人声歌曲' : '独享纯音乐' }}
        <strong>{{ formatAudioCost(quote.estimated_cost, quote.currency) }}</strong>
        <span v-if="quote.spare_pool_hit && mode === 'bgm'" class="as-badge is-live" style="margin-left: 6px">极速交付</span>
      </span>
      <span v-else-if="activeModel">
        参考价 <strong>{{ formatAudioCost(activeModel.price_per_request, activeModel.currency) }}</strong> / 次
      </span>
      <span class="as-field-meta">仅永久余额</span>
    </div>
    <div v-if="quote?.can_fund === false" class="as-alert is-warn">
      当前永久余额不足（AI 写歌与配乐不支持赠金），请先充值后再提交。
    </div>
    <button
      type="button"
      class="as-btn is-primary"
      :disabled="!canSubmit || submitting || quote?.can_fund === false"
      @click="submit"
    >
      {{ submitting ? '正在提交作曲任务…' : mode === 'song' ? '生成完整 AI 歌曲' : '生成专属纯音乐 BGM' }}
    </button>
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

const mode = ref<'bgm' | 'song'>(props.initialSubMode === 'song' ? 'song' : 'bgm')
const selectedModelId = ref('')
const takeMode = ref<'single' | 'dual'>('single')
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

const songStylePresets = [
  { label: '华语流行抒情', value: 'Mandopop ballad, emotional vocal, warm piano, sweeping strings, 86 BPM' },
  { label: '国风戏腔流行', value: 'Chinese guofeng pop, guzheng, bamboo flute, crisp percussion, lyrical vocal' },
  { label: '轻快城市民谣', value: 'Indie acoustic folk pop, fingerpicked guitar, airy vocal, warm sunset vibe' },
  { label: '燃向二次元摇滚', value: 'Anime pop rock, energetic electric guitar, driving live drums, soaring chorus' },
  { label: '赛博电子流行', value: 'Synthpop, shimmering neon arpeggios, punchy bass, modern vocal production' },
  { label: 'R&B 律动', value: 'Chill Chinese R&B, smooth electric piano, laid-back groove, silky vocal' },
] as const

const lyricMarkers = ['[Verse]', '[Pre-Chorus]', '[Chorus]', '[Bridge]', '[Outro]'] as const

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
  const baseMode = takeMode.value === 'dual' ? 'custom_dual' : 'auto'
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
  [mode, selectedModelId, takeMode, selectedPresetTag, prompt, lyrics, vocalGender, () => props.catalog?.bgm_enabled],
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
