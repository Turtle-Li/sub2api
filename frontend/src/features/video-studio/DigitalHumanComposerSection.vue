<template>
  <div class="dh-composer" data-testid="digital-human-composer">
    <!-- 3-Tier Effect Selector (no underlying model names exposed) -->
    <div class="vs-field wb-field">
      <span class="vs-label-row wb-label-row">
        <span class="wb-label">生成效果档位</span>
        <small class="wb-label-meta">按驱动音频向上取整秒数计费（最低 5 秒起）</small>
      </span>
      <div class="dh-tier-list" role="radiogroup" aria-label="选择数字人效果档位">
        <button
          v-for="item in sortedModels"
          :key="item.id"
          type="button"
          role="radio"
          class="dh-tier-card"
          :class="{ 'is-selected': selectedModel?.id === item.id, 'is-recommended': isRecommendedTier(item) }"
          :aria-checked="selectedModel?.id === item.id"
          :data-testid="`dh-tier-${item.id}`"
          :disabled="disabled"
          @click="emit('selectModel', item)"
        >
          <span class="dh-tier-top">
            <span class="dh-tier-title-wrap">
              <strong>{{ tierDisplay(item).shortTitle }}</strong>
              <span class="dh-tier-badge" :class="{ 'is-rec': isRecommendedTier(item) }">{{ tierDisplay(item).badge }}</span>
            </span>
            <span class="dh-tier-price">
              <strong>{{ tierRateText(item) }}</strong>
              <small v-if="tierMinRate(item) !== null">{{ tierHasMultipleRates(item) ? '点/秒起' : '点/秒' }}</small>
            </span>
          </span>
          <span class="dh-tier-sub">{{ tierDisplay(item).effectSummary }}</span>
          <span class="dh-tier-tags">
            <span class="dh-chip is-accent">视频底片</span>
            <span v-if="item.supports_portrait_image !== false" class="dh-chip">单张人像直出</span>
            <span v-else class="dh-chip is-muted">仅视频底片</span>
            <span v-if="hasMultiFraming(item)" class="dh-chip">标清 / 高清多画幅</span>
            <span v-else class="dh-chip">原片清晰度</span>
          </span>
        </button>
      </div>
    </div>

    <!-- Resolution & Aspect Ratio Selector -->
    <div v-if="framingOptions.length" class="vs-field wb-field" data-testid="dh-framing-section">
      <span class="vs-label-row wb-label-row">
        <span class="wb-label">清晰度与输出画幅</span>
        <small class="wb-label-meta">
          {{ hasQualitySwitch ? '自由选择画质与构图比例' : '保持原视频分辨率与画幅' }}
        </small>
      </span>

      <template v-if="isOriginalOnly">
        <div class="dh-original-card">
          <strong>沿用原片画幅与清晰度</strong>
          <small>不做裁剪或压缩，输入 1080p 视频底片即输出 1080p 原画质成片。</small>
        </div>
      </template>

      <template v-else>
        <!-- Quality Toggle: SD vs HD -->
        <div v-if="hasQualitySwitch" class="dh-seg" role="group" aria-label="选择清晰度" data-testid="dh-quality-switch">
          <button
            type="button"
            class="dh-seg-btn"
            :aria-pressed="activeQuality === 'sd'"
            data-testid="dh-quality-sd"
            :disabled="disabled"
            @click="selectQuality('sd')"
          >
            标清流畅（高性价比）
          </button>
          <button
            type="button"
            class="dh-seg-btn"
            :aria-pressed="activeQuality === 'hd'"
            data-testid="dh-quality-hd"
            :disabled="disabled"
            @click="selectQuality('hd')"
          >
            高清精锐（720p 正片）
          </button>
        </div>

        <!-- Aspect Ratio Cards (9:16 / 16:9 / 1:1) -->
        <div class="dh-ratio-grid" role="group" aria-label="选择输出画幅比例">
          <button
            v-for="opt in visibleRatioOptions"
            :key="opt.size"
            type="button"
            class="dh-ratio-btn"
            :aria-pressed="size === opt.size"
            :disabled="disabled"
            :data-testid="`dh-size-${opt.size}`"
            @click="pickFraming(opt)"
          >
            <span class="dh-ratio-title">{{ opt.ratioLabel }}</span>
            <span class="dh-ratio-px">{{ opt.pixelLabel }}</span>
            <span v-if="framingUnitRate(opt.size) !== null" class="dh-ratio-rate">
              {{ formatRate(framingUnitRate(opt.size)!) }} 点/秒
            </span>
          </button>
        </div>

        <p v-if="activeFramingChoice" class="vs-hint dh-inline-note">
          {{ activeFramingChoice.hint }}
        </p>

        <!-- Optional Avatar Circle Crop Toggle (only for 1:1 square sizes) -->
        <label v-if="activeIsSquare" class="dh-crop-toggle" data-testid="dh-avatar-crop-toggle">
          <input
            type="checkbox"
            :checked="cropMode === 'avatar_square'"
            :disabled="disabled"
            @change="onAvatarCropToggle"
          />
          <span class="dh-crop-copy">
            <strong>人像居中裁切（适配圆形画中画）</strong>
            <small>开启后自动聚焦人脸居中；关闭则保留 1:1 完整原构图。</small>
          </span>
        </label>
      </template>
    </div>

    <!-- Subject Input: Plate Video (V2V, recommended) vs Single Portrait Image (I2V) -->
    <div class="vs-field wb-field">
      <span class="vs-label-row wb-label-row">
        <span class="wb-label">人物底片 / 人像</span>
        <small class="wb-label-meta">{{ inputKind === 'video' ? '推荐：10–30s 微动底片，真人度最高' : '零门槛单图直出' }}</small>
      </span>
      <div class="dh-seg" role="group" aria-label="选择人物输入方式">
        <button
          type="button"
          class="dh-seg-btn"
          :aria-pressed="inputKind === 'video'"
          data-testid="dh-input-mode-video"
          :disabled="disabled"
          @click="switchInputKind('video')"
        >
          万能视频底片（推荐）
        </button>
        <button
          type="button"
          class="dh-seg-btn"
          :aria-pressed="inputKind === 'image'"
          :disabled="disabled || !supportsPortraitImage"
          :title="supportsPortraitImage ? '上传单张正面清晰人像图直接开口说话' : '当前极速口型档仅支持视频底片，请切换灵动口播档或旗舰精修档'"
          data-testid="dh-input-mode-image"
          @click="switchInputKind('image')"
        >
          单张正面人像图
        </button>
      </div>
      <p v-if="!supportsPortraitImage" class="vs-hint dh-inline-note">
        当前「极速口型档」仅支持视频底片；如需单张人像图直出，请切换「灵动口播档」或「旗舰精修档」。
      </p>

      <!-- Selected Subject Card or Upload/Asset Picker -->
      <div v-if="subjectSelection" class="dh-picked-card" data-testid="dh-subject-picked">
        <div class="dh-picked-copy">
          <span class="dh-picked-kind">{{ subjectSelection.source === 'asset' ? '长期资产' : '本地文件' }}</span>
          <strong :title="subjectSelection.label">{{ subjectSelection.label }}</strong>
          <small>{{ subjectSelection.meta }}</small>
        </div>
        <button type="button" class="vs-text dh-clear-btn" :disabled="disabled" @click="clearSubject">更换</button>
      </div>
      <div v-else class="dh-source-actions">
        <label class="dh-upload-btn" :class="{ 'is-disabled': disabled }">
          <input
            ref="subjectFileInput"
            type="file"
            class="dh-sr-file"
            :accept="inputKind === 'video' ? 'video/mp4,video/webm,video/quicktime' : 'image/png,image/jpeg,image/webp'"
            :disabled="disabled"
            data-testid="dh-subject-file-input"
            @change="onSubjectFileChange"
          />
          <span>{{ inputKind === 'video' ? '上传本地视频底片' : '上传正面人像图' }}</span>
        </label>
        <button
          type="button"
          class="vs-button dh-asset-btn"
          :disabled="disabled || loadingSubjectAssets"
          data-testid="dh-subject-asset-toggle"
          @click="toggleSubjectAssets"
        >
          {{ loadingSubjectAssets ? '加载资产…' : subjectPickerOpen ? '收起资产库' : inputKind === 'video' ? '从底片资产选取' : '从角色人像选取' }}
        </button>
      </div>

      <div v-if="subjectPickerOpen && !subjectSelection" class="dh-asset-drawer" data-testid="dh-subject-asset-drawer">
        <p v-if="subjectAssetError" class="vs-error">{{ subjectAssetError }}</p>
        <p v-else-if="loadingSubjectAssets" class="vs-hint">正在读取可用长期资产…</p>
        <p v-else-if="!subjectAssets.length" class="vs-hint">
          暂无可用的{{ inputKind === 'video' ? '数字人底片' : '角色人像' }}资产，可直接上传本地文件或前往数字资产库创建。
        </p>
        <ul v-else class="dh-asset-list">
          <li v-for="asset in subjectAssets" :key="`${asset.assetId}:${asset.slot}`">
            <button
              type="button"
              class="dh-asset-option"
              :disabled="disabled"
              @click="pickSubjectAsset(asset)"
            >
              <strong>{{ asset.name }}</strong>
              <small>{{ asset.slot }}<template v-if="asset.durationMs"> · {{ (asset.durationMs / 1000).toFixed(1) }}s</template></small>
            </button>
          </li>
        </ul>
      </div>
      <p v-if="subjectError" class="vs-error" role="alert">{{ subjectError }}</p>
    </div>

    <!-- Driving Audio Input (Required) -->
    <div class="vs-field wb-field">
      <span class="vs-label-row wb-label-row">
        <span class="wb-label">驱动口播音频</span>
        <small class="wb-label-meta">WAV / MP3 / M4A，最长 60 秒</small>
      </span>
      <div v-if="audioSelection" class="dh-picked-card is-audio" data-testid="dh-audio-picked">
        <div class="dh-picked-copy">
          <span class="dh-picked-kind">{{ audioSelection.source === 'asset' ? '音频资产' : '本地音频' }}</span>
          <strong :title="audioSelection.label">{{ audioSelection.label }}</strong>
          <small>
            <template v-if="probingAudio">正在检测音频时长…</template>
            <template v-else-if="billingInfo.actualSeconds !== null">
              实测 {{ billingInfo.actualSeconds.toFixed(1) }} 秒 → 计费 {{ billingInfo.seconds }} 秒
              <template v-if="billingInfo.clampedMin">（最低 5 秒起计）</template>
            </template>
            <template v-else>{{ audioSelection.meta }} · 预估 {{ seconds }} 秒</template>
          </small>
        </div>
        <button type="button" class="vs-text dh-clear-btn" :disabled="disabled" @click="clearAudio">更换</button>
      </div>
      <div v-else class="dh-source-actions">
        <label class="dh-upload-btn" :class="{ 'is-disabled': disabled }">
          <input
            ref="audioFileInput"
            type="file"
            class="dh-sr-file"
            accept="audio/wav,audio/mpeg,audio/mp3,audio/mp4,audio/x-m4a,audio/ogg,audio/flac"
            :disabled="disabled"
            data-testid="dh-audio-file-input"
            @change="onAudioFileChange"
          />
          <span>上传本地配音 / 音频</span>
        </label>
        <button
          type="button"
          class="vs-button dh-asset-btn"
          :disabled="disabled || loadingAudioAssets"
          data-testid="dh-audio-asset-toggle"
          @click="toggleAudioAssets"
        >
          {{ loadingAudioAssets ? '加载音频…' : audioPickerOpen ? '收起音频库' : '从音频资产选取' }}
        </button>
      </div>

      <div v-if="audioPickerOpen && !audioSelection" class="dh-asset-drawer" data-testid="dh-audio-asset-drawer">
        <p v-if="audioAssetError" class="vs-error">{{ audioAssetError }}</p>
        <p v-else-if="loadingAudioAssets" class="vs-hint">正在读取可用音频资产…</p>
        <p v-else-if="!audioAssets.length" class="vs-hint">
          暂无可用的长期音频资产，请直接上传本地音频或在资产库转存配音。
        </p>
        <ul v-else class="dh-asset-list">
          <li v-for="asset in audioAssets" :key="`${asset.assetId}:${asset.slot}`">
            <button
              type="button"
              class="dh-asset-option"
              :disabled="disabled"
              @click="pickAudioAsset(asset)"
            >
              <strong>{{ asset.name }}</strong>
              <small>
                {{ asset.slot }}
                <template v-if="asset.durationMs"> · {{ (asset.durationMs / 1000).toFixed(1) }}s</template>
              </small>
            </button>
          </li>
        </ul>
      </div>

      <!-- Fallback/preview seconds slider when audio duration is not yet probed -->
      <div v-if="billingInfo.actualSeconds === null" class="dh-est-row">
        <span class="dh-est-label">试算计费秒数（选择音频后自动锁定实际时长）</span>
        <div class="dh-est-controls">
          <input
            type="range"
            :min="minSeconds"
            :max="maxSeconds"
            step="1"
            :value="seconds"
            :disabled="disabled"
            aria-label="预估口播时长"
            @input="onEstimateSecondsInput"
          />
          <output class="dh-est-val">{{ seconds }}s</output>
        </div>
      </div>

      <p v-if="billingInfo.exceedsMax" class="vs-error" role="alert" data-testid="dh-audio-too-long">
        音频时长 {{ billingInfo.actualSeconds?.toFixed(1) }} 秒超过单次上限 {{ maxSeconds }} 秒，请裁剪或分段后重试。
      </p>
      <p v-else-if="audioError" class="vs-error" role="alert">{{ audioError }}</p>
    </div>

    <!-- Optional Expression / Style Prompt -->
    <label class="vs-field wb-field">
      <span class="vs-label-row wb-label-row">
        <span class="wb-label">神态与语气补充（选填）</span>
        <small class="wb-label-meta">可留空，默认自然口播</small>
      </span>
      <textarea
        :value="prompt"
        rows="2"
        maxlength="500"
        :disabled="disabled"
        aria-label="数字人神态与语气补充"
        placeholder="选填：如「自然微笑、温和讲述、轻微点头」，留空即可直接对口型"
        @input="emit('updatePrompt', ($event.target as HTMLTextAreaElement).value)"
      />
    </label>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import digitalAssetAPI, { formatStorageBytes } from '@/api/digitalAsset'
import { type DigitalHumanCropMode, type VideoMediaInput, type VideoModel } from './api'
import { videoQuoteUnitRate } from './quote'
import {
  digitalHumanFramingChoices,
  extractDigitalHumanAssetOption,
  fileToDataURL,
  getDigitalHumanTierDisplay,
  isDigitalHumanSquareSize,
  probeAudioFileDurationMs,
  resolveDigitalHumanBilledSeconds,
  resolveDigitalHumanCropMode,
  sortDigitalHumanModels,
  type DigitalHumanAssetOption,
  type DigitalHumanFramingChoice,
  type DigitalHumanQuality,
} from './digitalHumanAudio'

const MAX_LOCAL_VIDEO_BYTES = 16 * 1024 * 1024
const MAX_LOCAL_IMAGE_BYTES = 8 * 1024 * 1024
const MAX_LOCAL_AUDIO_BYTES = 12 * 1024 * 1024

interface SubjectSelection {
  readonly kind: 'video' | 'image'
  readonly source: 'file' | 'asset'
  readonly label: string
  readonly meta: string
  readonly file?: File
  readonly assetUri?: string
}

interface AudioSelection {
  readonly source: 'file' | 'asset'
  readonly label: string
  readonly meta: string
  readonly file?: File
  readonly assetUri?: string
  readonly durationMs: number | null
}

const props = defineProps<{
  models: readonly VideoModel[]
  selectedModel: VideoModel | null
  size: string
  cropMode: DigitalHumanCropMode
  seconds: number
  prompt: string
  disabled: boolean
  quotesPending: boolean
  catalogVerified: boolean
}>()

const emit = defineEmits<{
  selectModel: [model: VideoModel]
  updateFraming: [payload: { size: string; cropMode: DigitalHumanCropMode }]
  updateSeconds: [seconds: number]
  updatePrompt: [prompt: string]
}>()

const sortedModels = computed(() => sortDigitalHumanModels(props.models))
const supportsPortraitImage = computed(() => props.selectedModel?.supports_portrait_image !== false)
const minSeconds = computed(() => Math.max(1, props.selectedModel?.min_seconds || 5))
const maxSeconds = computed(() => Math.max(minSeconds.value, props.selectedModel?.max_seconds || 60))

const preferAvatarCrop = ref(true)
const inputKind = ref<'video' | 'image'>('video')
const subjectSelection = shallowRef<SubjectSelection | null>(null)
const subjectError = ref('')
const subjectPickerOpen = ref(false)
const loadingSubjectAssets = ref(false)
const subjectAssetError = ref('')
const subjectAssets = shallowRef<DigitalHumanAssetOption[]>([])
const subjectFileInput = ref<HTMLInputElement>()

const audioSelection = shallowRef<AudioSelection | null>(null)
const audioError = ref('')
const probingAudio = ref(false)
const audioPickerOpen = ref(false)
const loadingAudioAssets = ref(false)
const audioAssetError = ref('')
const audioAssets = shallowRef<DigitalHumanAssetOption[]>([])
const audioFileInput = ref<HTMLInputElement>()

const rateFormatter = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 4 })
const formatRate = (value: number) => rateFormatter.format(value)

const tierDisplay = (item: VideoModel) => getDigitalHumanTierDisplay(item)
const isRecommendedTier = (item: VideoModel) => Boolean(item.recommended || item.id === 'dh-infinitetalk-fast')
const hasMultiFraming = (item: VideoModel) => (item.sizes?.length ?? 0) > 1

function tierRates(item: VideoModel): number[] {
  if (!props.catalogVerified) return []
  const sizes = item.sizes?.length ? item.sizes : [tierDisplay(item).defaultSize]
  const refSec = Math.max(item.min_seconds || 5, item.default_seconds || 10)
  const rates: number[] = []
  for (const sz of sizes) {
    const r = videoQuoteUnitRate(item, sz, refSec)
    if (r !== null && Number.isFinite(r) && r > 0) rates.push(r)
  }
  return rates
}

function tierMinRate(item: VideoModel): number | null {
  const rates = tierRates(item)
  if (!rates.length) return null
  return Math.min(...rates)
}

function tierHasMultipleRates(item: VideoModel): boolean {
  const rates = tierRates(item)
  if (rates.length < 2) return false
  return Math.max(...rates) - Math.min(...rates) > 1e-6
}

function tierRateText(item: VideoModel): string {
  if (props.quotesPending) return '…'
  const rate = tierMinRate(item)
  return rate === null ? '—' : formatRate(rate)
}

const framingOptions = computed(() => (props.selectedModel ? digitalHumanFramingChoices(props.selectedModel) : []))
const isOriginalOnly = computed(() =>
  framingOptions.value.length > 0 && framingOptions.value.every(opt => opt.quality === 'original'),
)
const hasSDOptions = computed(() => framingOptions.value.some(opt => opt.quality === 'sd'))
const hasHDOptions = computed(() => framingOptions.value.some(opt => opt.quality === 'hd'))
const hasQualitySwitch = computed(() => hasSDOptions.value && hasHDOptions.value)

const activeFramingChoice = computed(() =>
  framingOptions.value.find(opt => opt.size === props.size) ?? framingOptions.value[0] ?? null,
)
const activeQuality = computed<DigitalHumanQuality>(() => activeFramingChoice.value?.quality ?? 'sd')
const activeIsSquare = computed(() => isDigitalHumanSquareSize(props.size))

const visibleRatioOptions = computed(() => {
  if (!hasQualitySwitch.value) return framingOptions.value
  return framingOptions.value.filter(opt => opt.quality === activeQuality.value)
})

function framingUnitRate(targetSize: string): number | null {
  if (!props.selectedModel || !props.catalogVerified) return null
  return videoQuoteUnitRate(props.selectedModel, targetSize, props.seconds || props.selectedModel.default_seconds || 10)
}

function selectQuality(nextQuality: 'sd' | 'hd') {
  if (nextQuality === activeQuality.value) return
  const curRatio = activeFramingChoice.value?.ratio
  const inTarget = framingOptions.value.filter(opt => opt.quality === nextQuality)
  const matched = (curRatio && inTarget.find(opt => opt.ratio === curRatio)) || inTarget[0]
  if (matched) pickFraming(matched)
}

function pickFraming(opt: DigitalHumanFramingChoice) {
  const nextCrop = resolveDigitalHumanCropMode(props.selectedModel, opt.size, preferAvatarCrop.value)
  emit('updateFraming', { size: opt.size, cropMode: nextCrop })
}

function onAvatarCropToggle(event: Event) {
  const checked = (event.target as HTMLInputElement).checked
  preferAvatarCrop.value = checked
  emit('updateFraming', {
    size: props.size,
    cropMode: resolveDigitalHumanCropMode(props.selectedModel, props.size, checked),
  })
}

const billingInfo = computed(() =>
  resolveDigitalHumanBilledSeconds(audioSelection.value?.durationMs ?? null, minSeconds.value, maxSeconds.value),
)

watch(supportsPortraitImage, allowed => {
  if (!allowed && inputKind.value === 'image') {
    inputKind.value = 'video'
    if (subjectSelection.value?.kind === 'image') {
      subjectSelection.value = null
      subjectError.value = ''
    }
  }
})

watch(
  () => [audioSelection.value?.durationMs, minSeconds.value, maxSeconds.value] as const,
  ([durMs]) => {
    if (durMs !== null && durMs !== undefined) {
      const resolved = resolveDigitalHumanBilledSeconds(durMs, minSeconds.value, maxSeconds.value)
      if (resolved.seconds !== props.seconds) {
        emit('updateSeconds', resolved.seconds)
      }
    }
  },
)

function switchInputKind(next: 'video' | 'image') {
  if (next === 'image' && !supportsPortraitImage.value) return
  if (inputKind.value === next) return
  inputKind.value = next
  subjectSelection.value = null
  subjectError.value = ''
  subjectPickerOpen.value = false
  subjectAssets.value = []
}

function clearSubject() {
  subjectSelection.value = null
  subjectError.value = ''
  if (subjectFileInput.value) subjectFileInput.value.value = ''
}

function clearAudio() {
  audioSelection.value = null
  audioError.value = ''
  probingAudio.value = false
  if (audioFileInput.value) audioFileInput.value.value = ''
}

function onSubjectFileChange(event: Event) {
  const file = (event.target as HTMLInputElement).files?.[0]
  if (!file) return
  subjectError.value = ''
  if (inputKind.value === 'video') {
    if (file.size <= 0 || file.size > MAX_LOCAL_VIDEO_BYTES) {
      subjectError.value = '本地视频底片不能超过 16 MiB（更长底片建议先存入数字资产库后引用）。'
      return
    }
    subjectSelection.value = {
      kind: 'video',
      source: 'file',
      label: file.name,
      meta: `${formatStorageBytes(file.size)} · 视频底片`,
      file,
    }
  } else {
    if (file.size <= 0 || file.size > MAX_LOCAL_IMAGE_BYTES) {
      subjectError.value = '单张人像图不能超过 8 MiB。'
      return
    }
    subjectSelection.value = {
      kind: 'image',
      source: 'file',
      label: file.name,
      meta: `${formatStorageBytes(file.size)} · 单张正面人像`,
      file,
    }
  }
  subjectPickerOpen.value = false
}

async function toggleSubjectAssets() {
  subjectPickerOpen.value = !subjectPickerOpen.value
  if (!subjectPickerOpen.value) return
  loadingSubjectAssets.value = true
  subjectAssetError.value = ''
  try {
    const assetType = inputKind.value === 'video' ? 'digital_human_plate' : 'character_turnaround'
    const items = await digitalAssetAPI.listUsable({ type: assetType, limit: 30 })
    subjectAssets.value = items
      .map(asset => extractDigitalHumanAssetOption(asset, inputKind.value))
      .filter((item): item is DigitalHumanAssetOption => Boolean(item))
  } catch (err) {
    subjectAssetError.value = err instanceof Error ? err.message : '读取长期资产失败，请稍后重试。'
  } finally {
    loadingSubjectAssets.value = false
  }
}

function pickSubjectAsset(option: DigitalHumanAssetOption) {
  subjectError.value = ''
  subjectSelection.value = {
    kind: inputKind.value,
    source: 'asset',
    label: option.name,
    meta: `${option.uri}${option.durationMs ? ` · ${(option.durationMs / 1000).toFixed(1)}s` : ''}`,
    assetUri: option.uri,
  }
  subjectPickerOpen.value = false
}

async function onAudioFileChange(event: Event) {
  const file = (event.target as HTMLInputElement).files?.[0]
  if (!file) return
  audioError.value = ''
  if (file.size <= 0 || file.size > MAX_LOCAL_AUDIO_BYTES) {
    audioError.value = '本地音频文件不能超过 12 MiB。'
    return
  }
  audioPickerOpen.value = false
  probingAudio.value = true
  audioSelection.value = {
    source: 'file',
    label: file.name,
    meta: formatStorageBytes(file.size),
    file,
    durationMs: null,
  }
  const durationMs = await probeAudioFileDurationMs(file)
  probingAudio.value = false
  if (audioSelection.value?.file !== file) return
  audioSelection.value = {
    source: 'file',
    label: file.name,
    meta: formatStorageBytes(file.size),
    file,
    durationMs,
  }
  if (durationMs !== null) {
    const resolved = resolveDigitalHumanBilledSeconds(durationMs, minSeconds.value, maxSeconds.value)
    emit('updateSeconds', resolved.seconds)
  }
}

async function toggleAudioAssets() {
  audioPickerOpen.value = !audioPickerOpen.value
  if (!audioPickerOpen.value) return
  loadingAudioAssets.value = true
  audioAssetError.value = ''
  try {
    const items = await digitalAssetAPI.listUsable({ type: 'audio_asset', limit: 30 })
    audioAssets.value = items
      .map(asset => extractDigitalHumanAssetOption(asset, 'audio'))
      .filter((item): item is DigitalHumanAssetOption => Boolean(item))
  } catch (err) {
    audioAssetError.value = err instanceof Error ? err.message : '读取音频资产失败，请稍后重试。'
  } finally {
    loadingAudioAssets.value = false
  }
}

function pickAudioAsset(option: DigitalHumanAssetOption) {
  audioError.value = ''
  audioSelection.value = {
    source: 'asset',
    label: option.name,
    meta: option.uri,
    assetUri: option.uri,
    durationMs: option.durationMs,
  }
  audioPickerOpen.value = false
  if (option.durationMs !== null) {
    const resolved = resolveDigitalHumanBilledSeconds(option.durationMs, minSeconds.value, maxSeconds.value)
    emit('updateSeconds', resolved.seconds)
  }
}

function onEstimateSecondsInput(event: Event) {
  const val = Number((event.target as HTMLInputElement).value)
  if (Number.isSafeInteger(val) && val >= minSeconds.value && val <= maxSeconds.value) {
    emit('updateSeconds', val)
  }
}

const ready = computed(() => {
  if (!props.selectedModel) return false
  if (!subjectSelection.value || !audioSelection.value) return false
  if (probingAudio.value) return false
  if (billingInfo.value.exceedsMax) return false
  if (subjectSelection.value.kind === 'image' && !supportsPortraitImage.value) return false
  return true
})

const validationMessage = computed(() => {
  if (!props.selectedModel) return '请先选择数字人效果档位。'
  if (!subjectSelection.value) {
    return inputKind.value === 'video' ? '请先上传或选取一段视频底片。' : '请先上传或选取一张正面人像图。'
  }
  if (!audioSelection.value) return '请先上传或选取驱动口播音频。'
  if (probingAudio.value) return '正在测算音频时长…'
  if (billingInfo.value.exceedsMax) return `驱动音频超过 ${maxSeconds.value} 秒上限，请分段后提交。`
  return ''
})

async function prepare(): Promise<{
  media: VideoMediaInput[]
  inputKind: 'video' | 'image'
  cropMode: DigitalHumanCropMode
  size: string
  seconds: number
}> {
  if (!props.selectedModel || !subjectSelection.value || !audioSelection.value) {
    throw new Error(validationMessage.value || '请先完善视频底片/人像图与驱动音频。')
  }
  if (billingInfo.value.exceedsMax) {
    throw new Error(`驱动音频超过 ${maxSeconds.value} 秒上限，请裁剪后提交。`)
  }
  const subjectUrl = subjectSelection.value.source === 'asset'
    ? subjectSelection.value.assetUri!
    : await fileToDataURL(subjectSelection.value.file!)
  const audioUrl = audioSelection.value.source === 'asset'
    ? audioSelection.value.assetUri!
    : await fileToDataURL(audioSelection.value.file!)

  const effectiveSize = props.size || props.selectedModel.sizes?.[0] || tierDisplay(props.selectedModel).defaultSize
  const effectiveCropMode = isDigitalHumanSquareSize(effectiveSize)
    ? props.cropMode
    : 'none'
  const billedSeconds = billingInfo.value.actualSeconds !== null
    ? billingInfo.value.seconds
    : Math.max(minSeconds.value, Math.min(maxSeconds.value, props.seconds || props.selectedModel.default_seconds || 10))

  return {
    media: [
      {
        type: subjectSelection.value.kind === 'video' ? 'reference_video' : 'reference_image',
        url: subjectUrl,
      },
      {
        type: 'reference_audio',
        url: audioUrl,
      },
    ],
    inputKind: subjectSelection.value.kind,
    cropMode: effectiveCropMode,
    size: effectiveSize,
    seconds: billedSeconds,
  }
}

function reset() {
  clearSubject()
  clearAudio()
  subjectPickerOpen.value = false
  audioPickerOpen.value = false
}

defineExpose({ ready, validationMessage, prepare, reset })
</script>

<style scoped>
.dh-composer {
  display: grid;
  gap: 14px;
}

.dh-tier-list {
  display: grid;
  gap: 8px;
}

.dh-tier-card {
  display: grid;
  gap: 5px;
  width: 100%;
  padding: 10px 12px;
  border: 1px solid var(--vs-line);
  border-radius: 12px;
  background: color-mix(in srgb, var(--vs-field) 86%, transparent);
  color: var(--vs-ink);
  text-align: left;
  cursor: pointer;
  transition: border-color 0.16s ease, background-color 0.16s ease, box-shadow 0.16s ease;
}

.dh-tier-card:hover:not(:disabled) {
  border-color: var(--vs-line-strong);
  background: var(--vs-hover);
}

.dh-tier-card.is-selected {
  border-color: var(--vs-accent);
  background: var(--vs-soft);
  box-shadow: 0 0 0 1px var(--vs-soft-line);
}

.dh-tier-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.dh-tier-title-wrap {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
}

.dh-tier-title-wrap strong {
  font-size: 0.84rem;
  font-weight: 700;
  color: var(--vs-ink);
}

.dh-tier-badge {
  display: inline-flex;
  align-items: center;
  padding: 1px 6px;
  border-radius: 999px;
  border: 1px solid var(--vs-line);
  background: var(--vs-surface);
  color: var(--vs-muted);
  font-size: 0.65rem;
  font-weight: 700;
}

.dh-tier-badge.is-rec {
  border-color: var(--vs-soft-line);
  background: var(--vs-accent);
  color: var(--vs-on-accent);
}

.dh-tier-price {
  display: inline-flex;
  align-items: baseline;
  gap: 2px;
  flex-shrink: 0;
  font-variant-numeric: tabular-nums;
  color: var(--vs-accent);
}

.dh-tier-price strong {
  font-size: 0.9rem;
  font-weight: 750;
}

.dh-tier-price small {
  font-size: 0.68rem;
  color: var(--vs-muted);
}

.dh-tier-sub {
  font-size: 0.72rem;
  color: var(--vs-muted);
  line-height: 1.45;
}

.dh-tier-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  margin-top: 2px;
}

.dh-chip {
  display: inline-flex;
  align-items: center;
  padding: 1px 7px;
  border-radius: 999px;
  background: color-mix(in srgb, var(--vs-surface) 80%, transparent);
  border: 1px solid var(--vs-line);
  font-size: 0.66rem;
  font-weight: 600;
  color: var(--vs-ink);
}

.dh-chip.is-accent {
  border-color: var(--vs-soft-line);
  color: var(--vs-accent);
}

.dh-chip.is-muted {
  color: var(--vs-muted);
}

.dh-original-card {
  display: grid;
  gap: 3px;
  padding: 9px 11px;
  border: 1px solid var(--vs-soft-line);
  border-radius: 10px;
  background: var(--vs-soft);
}

.dh-original-card strong {
  font-size: 0.78rem;
  font-weight: 650;
  color: var(--vs-ink);
}

.dh-original-card small {
  font-size: 0.7rem;
  color: var(--vs-muted);
  line-height: 1.4;
}

.dh-seg {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 4px;
  padding: 3px;
  border: 1px solid var(--vs-line);
  border-radius: 10px;
  background: var(--vs-field);
}

.dh-seg-btn {
  min-height: 32px;
  padding: 5px 8px;
  border: 1px solid transparent;
  border-radius: 7px;
  background: transparent;
  color: var(--vs-muted);
  font-size: 0.75rem;
  font-weight: 650;
  cursor: pointer;
  transition: all 0.14s ease;
}

.dh-seg-btn[aria-pressed='true'] {
  border-color: var(--vs-soft-line);
  background: var(--vs-surface);
  color: var(--vs-accent);
  box-shadow: 0 1px 3px rgba(15, 23, 42, 0.08);
}

.dh-seg-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.dh-ratio-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 6px;
}

.dh-ratio-btn {
  display: grid;
  justify-items: center;
  gap: 2px;
  padding: 8px 6px;
  border: 1px solid var(--vs-line);
  border-radius: 10px;
  background: var(--vs-field);
  color: var(--vs-ink);
  text-align: center;
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease, box-shadow 0.15s ease;
}

.dh-ratio-btn:hover:not(:disabled) {
  border-color: var(--vs-line-strong);
  background: var(--vs-hover);
}

.dh-ratio-btn[aria-pressed='true'] {
  border-color: var(--vs-accent);
  background: var(--vs-soft);
  box-shadow: 0 0 0 1px var(--vs-soft-line);
}

.dh-ratio-title {
  font-size: 0.76rem;
  font-weight: 700;
  color: var(--vs-ink);
}

.dh-ratio-px {
  font-size: 0.68rem;
  color: var(--vs-muted);
  font-variant-numeric: tabular-nums;
}

.dh-ratio-rate {
  font-size: 0.68rem;
  font-weight: 700;
  color: var(--vs-accent);
  font-variant-numeric: tabular-nums;
}

.dh-crop-toggle {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 8px 10px;
  border: 1px solid var(--vs-line);
  border-radius: 9px;
  background: var(--vs-field);
  cursor: pointer;
}

.dh-crop-toggle input[type='checkbox'] {
  margin-top: 2px;
  accent-color: var(--vs-accent);
  flex-shrink: 0;
}

.dh-crop-copy {
  display: grid;
  gap: 1px;
}

.dh-crop-copy strong {
  font-size: 0.74rem;
  font-weight: 650;
  color: var(--vs-ink);
}

.dh-crop-copy small {
  font-size: 0.68rem;
  color: var(--vs-muted);
  line-height: 1.4;
}

.dh-inline-note {
  margin: 0;
}

.dh-source-actions {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 7px;
}

.dh-upload-btn {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: 36px;
  padding: 7px 10px;
  border: 1px dashed var(--vs-line-strong);
  border-radius: 9px;
  background: var(--vs-field);
  color: var(--vs-ink);
  font-size: 0.75rem;
  font-weight: 650;
  text-align: center;
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease;
}

.dh-upload-btn:hover:not(.is-disabled) {
  border-color: var(--vs-accent);
  background: var(--vs-soft);
  color: var(--vs-accent);
}

.dh-upload-btn.is-disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.dh-sr-file {
  position: absolute;
  inset: 0;
  opacity: 0;
  width: 100%;
  height: 100%;
  cursor: pointer;
}

.dh-asset-btn {
  min-height: 36px;
  font-size: 0.75rem;
}

.dh-picked-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 9px 11px;
  border: 1px solid var(--vs-soft-line);
  border-radius: 10px;
  background: var(--vs-soft);
}

.dh-picked-copy {
  display: grid;
  gap: 2px;
  min-width: 0;
}

.dh-picked-kind {
  font-size: 0.65rem;
  font-weight: 700;
  color: var(--vs-accent);
}

.dh-picked-copy strong {
  font-size: 0.8rem;
  font-weight: 650;
  color: var(--vs-ink);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.dh-picked-copy small {
  font-size: 0.7rem;
  color: var(--vs-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.dh-clear-btn {
  flex-shrink: 0;
}

.dh-asset-drawer {
  display: grid;
  gap: 6px;
  padding: 9px 10px;
  border: 1px solid var(--vs-line);
  border-radius: 10px;
  background: var(--vs-surface);
  max-height: 170px;
  overflow-y: auto;
}

.dh-asset-list {
  display: grid;
  gap: 4px;
  list-style: none;
  margin: 0;
  padding: 0;
}

.dh-asset-option {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  padding: 6px 8px;
  border: 1px solid transparent;
  border-radius: 7px;
  background: var(--vs-field);
  color: var(--vs-ink);
  font-size: 0.75rem;
  text-align: left;
  cursor: pointer;
}

.dh-asset-option:hover:not(:disabled) {
  border-color: var(--vs-soft-line);
  background: var(--vs-soft);
}

.dh-asset-option small {
  color: var(--vs-muted);
  font-size: 0.68rem;
  flex-shrink: 0;
}

.dh-est-row {
  display: grid;
  gap: 4px;
  padding: 8px 10px;
  border: 1px solid var(--vs-line);
  border-radius: 9px;
  background: var(--vs-field);
}

.dh-est-label {
  font-size: 0.7rem;
  color: var(--vs-muted);
}

.dh-est-controls {
  display: flex;
  align-items: center;
  gap: 8px;
}

.dh-est-controls input[type='range'] {
  flex: 1 1 auto;
  accent-color: var(--vs-accent);
}

.dh-est-val {
  min-width: 34px;
  text-align: right;
  font-size: 0.78rem;
  font-weight: 700;
  color: var(--vs-accent);
  font-variant-numeric: tabular-nums;
}
</style>
