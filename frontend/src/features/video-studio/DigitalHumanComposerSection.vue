<template>
  <div class="dh-composer" data-testid="digital-human-composer">
    <!-- 1. Effect Tier Selector (compact, scannable radio cards) -->
    <section class="vs-field wb-field dh-section">
      <div class="vs-label-row wb-label-row">
        <span class="wb-label">效果档位</span>
        <small class="wb-label-meta">按音频时长计费 · {{ minSeconds }}–{{ maxSeconds }}s</small>
      </div>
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
          <span class="dh-tier-radio" aria-hidden="true" />
          <span class="dh-tier-body">
            <span class="dh-tier-top">
              <span class="dh-tier-title-wrap">
                <strong>{{ tierDisplay(item).shortTitle }}</strong>
                <span class="dh-tier-badge" :class="{ 'is-rec': isRecommendedTier(item) }">{{ tierDisplay(item).badge }}</span>
              </span>
              <span class="dh-tier-price">
                <strong>{{ tierRateText(item) }}</strong>
                <small v-if="tierMinRate(item) !== null">基础价 {{ tierHasMultipleRates(item) ? '点/秒起' : '点/秒' }}</small>
              </span>
            </span>
            <span class="dh-tier-sub">{{ tierDisplay(item).shortSummary }}</span>
          </span>
        </button>
      </div>
    </section>

    <!-- 2. Framing & Quality Selector -->
    <section v-if="framingOptions.length" class="vs-field wb-field dh-section" data-testid="dh-framing-section">
      <div class="vs-label-row wb-label-row dh-head-with-seg">
        <span class="wb-label">{{ resolutionOnly ? '输出分辨率' : '输出画幅' }}</span>
        <div
          v-if="!isOriginalOnly && hasQualitySwitch"
          class="dh-mini-seg"
          role="group"
          aria-label="选择清晰度"
          data-testid="dh-quality-switch"
        >
          <button
            type="button"
            class="dh-mini-seg-btn"
            :aria-pressed="activeQuality === 'sd'"
            data-testid="dh-quality-sd"
            :disabled="disabled"
            @click="selectQuality('sd')"
          >
            标清
          </button>
          <button
            type="button"
            class="dh-mini-seg-btn"
            :aria-pressed="activeQuality === 'hd'"
            data-testid="dh-quality-hd"
            :disabled="disabled"
            @click="selectQuality('hd')"
          >
            高清 720p
          </button>
        </div>
        <small v-else-if="isOriginalOnly" class="wb-label-meta">沿用原片分辨率</small>
        <small v-else-if="resolutionOnly" class="wb-label-meta">保留素材原始宽高比</small>
      </div>

      <template v-if="isOriginalOnly">
        <div class="dh-original-card">
          <strong>原片画幅与清晰度直出</strong>
          <small>不做裁剪或压缩，输入 1080p 底片即输出 1080p 成片。</small>
        </div>
      </template>

      <div v-else-if="resolutionOnly && framingOptions.length === 1" class="dh-original-card">
        <strong>{{ framingOptions[0].label }}</strong>
      </div>
      <template v-else>
        <div class="dh-ratio-grid" role="group" :aria-label="resolutionOnly ? '选择输出分辨率' : '选择输出画幅比例'">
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
            <span v-if="!resolutionOnly" class="dh-ratio-glyph" :class="`is-${opt.ratio.replace(':', '-')}`" aria-hidden="true" />
            <span class="dh-ratio-title">{{ resolutionOnly ? opt.pixelLabel : opt.ratioLabel }}</span>
            <span v-if="!resolutionOnly" class="dh-ratio-px">{{ opt.pixelLabel }}</span>
            <span v-if="framingUnitRate(opt.size) !== null" class="dh-ratio-rate">
              基础价 {{ formatRate(framingUnitRate(opt.size)!) }} 点/秒
            </span>
          </button>
        </div>

        <!-- Optional Avatar Circle Crop Switch (only for 1:1 square sizes) -->
        <label v-if="activeIsSquare" class="dh-crop-toggle" data-testid="dh-avatar-crop-toggle">
          <span class="dh-crop-copy">
            <strong>人像居中裁切</strong>
            <small>适配圆形画中画；关闭则保留 1:1 完整构图</small>
          </span>
          <span class="dh-switch">
            <input
              type="checkbox"
              class="dh-switch-input"
              :checked="cropMode === 'avatar_square'"
              :disabled="disabled"
              @change="onAvatarCropToggle"
            />
            <span class="dh-switch-track" aria-hidden="true">
              <span class="dh-switch-thumb" />
            </span>
          </span>
        </label>
      </template>
    </section>

    <!-- 3. Subject & Driving Audio Inputs -->
    <section class="vs-field wb-field dh-section">
      <div class="vs-label-row wb-label-row dh-head-with-seg">
        <span class="wb-label">人物素材</span>
        <div class="dh-mini-seg" role="group" aria-label="选择人物输入方式">
          <button
            type="button"
            class="dh-mini-seg-btn"
            :aria-pressed="inputKind === 'video'"
            data-testid="dh-input-mode-video"
            :disabled="disabled || !supportsPlateVideo"
            :title="supportsPlateVideo ? (isStylizedVideoOnly ? '上传动画或虚拟角色参考视频（≥2s，不支持真人视频）' : '上传视频底片') : portraitOnlyHint"
            @click="switchInputKind('video')"
          >
            视频底片
          </button>
          <button
            type="button"
            class="dh-mini-seg-btn"
            :aria-pressed="inputKind === 'image'"
            :disabled="disabled || !supportsPortraitImage"
            :title="supportsPortraitImage ? '上传单张正面清晰人像图直接开口说话' : 'Echo 仅支持视频底片，单图请切换 Pulse / Aura / Nova / Aria'"
            data-testid="dh-input-mode-image"
            @click="switchInputKind('image')"
          >
            单张人像
          </button>
        </div>
      </div>

      <p v-if="!supportsPlateVideo" class="vs-hint dh-inline-note">{{ portraitOnlyHint }}</p>
      <p v-else-if="!supportsPortraitImage" class="vs-hint dh-inline-note">
        Echo 仅支持视频底片；单图请切换 Pulse / Aura / Nova / Aria。
      </p>
      <p v-else-if="isStylizedVideoOnly" class="vs-hint dh-inline-note" data-testid="dh-aria-stylized-video-hint">
        {{ inputKind === 'video' ? ariaVideoHint : ariaImageHint }}
      </p>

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
          <svg class="dh-action-icon" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M8 10.5V3.5M5.25 6.25 8 3.5l2.75 2.75M3 12.5h10" />
          </svg>
          <span>{{ inputKind === 'video' ? '上传视频底片' : '上传正面人像' }}</span>
        </label>
        <button
          type="button"
          class="dh-asset-btn"
          :class="{ 'is-open': subjectPickerOpen }"
          :disabled="disabled || loadingSubjectAssets"
          data-testid="dh-subject-asset-toggle"
          @click="toggleSubjectAssets"
        >
          <svg class="dh-action-icon" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <rect x="2.25" y="3" width="11.5" height="10" rx="1.8" />
            <path d="M2.25 6.5h11.5" />
          </svg>
          <span>{{ loadingSubjectAssets ? '加载资产…' : subjectPickerOpen ? '收起资产库' : inputKind === 'video' ? '从底片库选取' : '从角色库选取' }}</span>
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
    </section>

    <section class="vs-field wb-field dh-section">
      <div class="vs-label-row wb-label-row">
        <span class="wb-label">驱动口播音频</span>
        <small class="wb-label-meta">WAV / MP3 / M4A · ≤ {{ maxSeconds }}s</small>
      </div>

      <div v-if="audioSelection" class="dh-picked-card is-audio" data-testid="dh-audio-picked">
        <div class="dh-picked-copy">
          <span class="dh-picked-kind">{{ audioSelection.source === 'asset' ? '音频资产' : '本地音频' }}</span>
          <strong :title="audioSelection.label">{{ audioSelection.label }}</strong>
          <small>
            <template v-if="probingAudio">正在检测音频时长…</template>
            <template v-else-if="billingInfo.actualSeconds !== null">
              实测 {{ billingInfo.actualSeconds.toFixed(1) }}s → 计费 {{ billingInfo.seconds }}s
              <template v-if="billingInfo.clampedMin">（最低 {{ minSeconds }}s 起）</template>
            </template>
            <template v-else>{{ audioSelection.meta }} · 预估 {{ seconds }}s</template>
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
          <svg class="dh-action-icon" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M8 10.5V3.5M5.25 6.25 8 3.5l2.75 2.75M3 12.5h10" />
          </svg>
          <span>上传本地音频</span>
        </label>
        <button
          type="button"
          class="dh-asset-btn"
          :class="{ 'is-open': audioPickerOpen }"
          :disabled="disabled || loadingAudioAssets"
          data-testid="dh-audio-asset-toggle"
          @click="toggleAudioAssets"
        >
          <svg class="dh-action-icon" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M3 9.5v-3M6.25 11.5v-7M9.75 10.5v-5M13 9v-2" />
          </svg>
          <span>{{ loadingAudioAssets ? '加载音频…' : audioPickerOpen ? '收起音频库' : '从音频库选取' }}</span>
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

      <!-- Compact estimate slider before audio is selected -->
      <div v-if="billingInfo.actualSeconds === null" class="dh-est-row">
        <span class="dh-est-label">试算秒数</span>
        <input
          type="range"
          class="dh-est-range"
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

      <p v-if="billingInfo.exceedsMax" class="vs-error" role="alert" data-testid="dh-audio-too-long">
        音频时长 {{ billingInfo.actualSeconds?.toFixed(1) }} 秒超过单次上限 {{ maxSeconds }} 秒，请裁剪或分段后重试。
      </p>
      <p v-else-if="audioError" class="vs-error" role="alert">{{ audioError }}</p>
      <p v-else-if="resolutionOnly && !pricing.hasSurcharge" class="vs-hint dh-long-clip-hint" data-testid="dh-native-clip-hint">
        {{ minSeconds }}–{{ maxSeconds }}s 单段直出，按秒线性计费，超过 60 秒不加价。
      </p>
      <p v-else-if="isLongClip" class="vs-hint dh-long-clip-hint" data-testid="dh-long-clip-hint">
        超过 {{ pricing.threshold }}s 自动分段拼接（超过 {{ pricing.threshold }}s 的部分按 ×{{ pricing.multiplier }} 计费，底部已实时换算总价）
      </p>
    </section>

    <!-- 4. Collapsible Optional Expression Prompt (matches Advanced Options pattern) -->
    <details class="vs-channel-params dh-prompt-details" :open="prompt.trim().length > 0 || undefined">
      <summary class="vs-label-row wb-label-row vs-channel-params-head">
        <span>神态与语气补充</span>
        <small class="wb-label-meta">{{ prompt.trim() ? '已填写' : '选填 · 默认自然口播' }}</small>
      </summary>
      <div class="dh-prompt-body">
        <textarea
          :value="prompt"
          rows="2"
          maxlength="500"
          :disabled="disabled"
          aria-label="数字人神态与语气补充"
          placeholder="如「自然微笑、温和讲述、轻微点头」，留空即可直接对口型"
          @input="emit('updatePrompt', ($event.target as HTMLTextAreaElement).value)"
        />
      </div>
    </details>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import digitalAssetAPI, { formatStorageBytes } from '@/api/digitalAsset'
import { canonicalDigitalHumanId, acceptsDigitalHumanSubject, digitalHumanPricing, isStylizedVideoOnlyModel } from './digitalHumanPolicy'
import { type DigitalHumanCropMode, type VideoMediaInput, type VideoModel } from './api'
import { videoQuoteUnitRate } from './quote'
import {
  digitalHumanDefaultSize,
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
const portraitOnlyHint = 'Nova 仅支持单张正面人像；如需使用视频底片请切换 Echo / Pulse / Aura（动画角色视频亦可选 Aria）。'
const ariaVideoHint = 'Aria 视频底片仅支持动画 / 二次元 / 风格化角色（建议 ≥2s、≤50 MB），不支持真人视频；真人视频底片请切换 Echo / Pulse / Aura，或改用「单张人像」。'
const ariaImageHint = 'Aria 支持单张正面人像（真人或虚拟均可，建议手部可见的半身照）；视频底片仅支持动画/虚拟角色，不支持真人视频。'
const isStylizedVideoOnly = computed(() => Boolean(props.selectedModel && isStylizedVideoOnlyModel(props.selectedModel.id)))
const supportsPlateVideo = computed(() => !props.selectedModel || acceptsDigitalHumanSubject(props.selectedModel, 'video'))
const supportsPortraitImage = computed(() => !props.selectedModel || acceptsDigitalHumanSubject(props.selectedModel, 'image'))
const minSeconds = computed(() => Math.max(1, props.selectedModel?.min_seconds || 5))
const maxSeconds = computed(() => Math.max(minSeconds.value, props.selectedModel?.max_seconds || 180))
const pricing = computed(() => digitalHumanPricing(props.selectedModel ?? { id: '' }))
const effectiveSeconds = computed(() => (billingInfo.value.actualSeconds !== null ? billingInfo.value.seconds : props.seconds))
const isLongClip = computed(() => pricing.value.hasSurcharge && effectiveSeconds.value > pricing.value.threshold)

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
const isRecommendedTier = (item: VideoModel) => Boolean(item.recommended || canonicalDigitalHumanId(item.id) === 'pulse')

function tierRates(item: VideoModel): number[] {
  if (!props.catalogVerified) return []
  const sizes = item.sizes?.length ? item.sizes : [tierDisplay(item).defaultSize]
  const refSec = Math.max(item.min_seconds || 5, Math.min(item.default_seconds || 10, item.long_clip_threshold_seconds || 60))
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
const resolutionOnly = computed(() => framingOptions.value.length > 0 && framingOptions.value.every(opt => opt.quality === 'native'))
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
  return videoQuoteUnitRate(props.selectedModel, targetSize, Math.min(props.selectedModel.default_seconds || minSeconds.value, pricing.value.threshold))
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

watch([supportsPlateVideo, supportsPortraitImage], ([video, image]) => {
  if (!video) switchInputKind('image')
  else if (!image) switchInputKind('video')
}, { immediate: true })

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
  if (next === 'video' && !supportsPlateVideo.value) return
  if (next === 'image' && !supportsPortraitImage.value) return
  if (inputKind.value === next) return
  inputKind.value = next
  clearSubject()
  subjectAssetError.value = ''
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
    const kind = inputKind.value
    const assetType = kind === 'video' ? 'digital_human_plate' : 'character_turnaround'
    const items = await digitalAssetAPI.listUsable({ type: assetType, limit: 30 })
    if (kind !== inputKind.value) return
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
  if (!acceptsDigitalHumanSubject(props.selectedModel, subjectSelection.value.kind)) return false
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

  const effectiveSize = props.size || digitalHumanDefaultSize(props.selectedModel)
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
  gap: 15px;
}

.dh-section {
  gap: 8px;
}

.dh-head-with-seg {
  align-items: center;
}

/* Compact inline segmented toggle inside section header */
.dh-mini-seg {
  display: inline-grid;
  grid-template-columns: repeat(2, minmax(0, auto));
  gap: 2px;
  padding: 2px;
  border: 1px solid var(--vs-line-strong);
  border-radius: 8px;
  background: var(--vs-field);
  flex-shrink: 0;
}

.dh-mini-seg-btn {
  min-height: 24px;
  padding: 2px 9px;
  border: 1px solid transparent;
  border-radius: 6px;
  background: transparent;
  color: var(--vs-muted);
  font-size: 0.71rem;
  font-weight: 600;
  line-height: 1.25;
  white-space: nowrap;
  cursor: pointer;
  transition: color 0.15s ease, background-color 0.15s ease, border-color 0.15s ease;
}

.dh-mini-seg-btn:hover:not(:disabled):not([aria-pressed='true']) {
  color: var(--vs-ink);
  background: var(--vs-hover);
}

.dh-mini-seg-btn[aria-pressed='true'] {
  border-color: var(--vs-soft-line);
  background: var(--vs-soft);
  color: var(--vs-accent);
  font-weight: 700;
}

.dh-mini-seg-btn:disabled {
  opacity: 0.42;
  cursor: not-allowed;
}

/* 1. Compact Radio Tier Cards */
.dh-tier-list {
  display: grid;
  gap: 7px;
}

.dh-tier-card {
  display: grid;
  grid-template-columns: 16px minmax(0, 1fr);
  align-items: start;
  gap: 9px;
  width: 100%;
  padding: 9px 11px;
  border: 1px solid var(--vs-line-strong);
  border-radius: 11px;
  background: color-mix(in srgb, var(--vs-field) 88%, var(--vs-surface));
  color: var(--vs-ink);
  text-align: left;
  cursor: pointer;
  transition: border-color 0.16s ease, background-color 0.16s ease, box-shadow 0.16s ease;
}

.dh-tier-card:hover:not(:disabled) {
  border-color: color-mix(in srgb, var(--vs-accent) 45%, var(--vs-line-strong));
  background: var(--vs-hover);
}

.dh-tier-card.is-selected {
  border-color: var(--vs-accent);
  background: color-mix(in srgb, var(--vs-soft) 86%, var(--vs-surface));
  box-shadow: 0 2px 10px -6px rgba(15, 23, 42, 0.25);
}

.dh-tier-radio {
  position: relative;
  display: inline-block;
  width: 15px;
  height: 15px;
  margin-top: 2px;
  border: 1.5px solid var(--vs-line-strong);
  border-radius: 50%;
  background: var(--vs-surface);
  transition: border-color 0.15s ease, background-color 0.15s ease;
}

.dh-tier-card.is-selected .dh-tier-radio {
  border-color: var(--vs-accent);
  background: var(--vs-accent);
}

.dh-tier-card.is-selected .dh-tier-radio::after {
  content: '';
  position: absolute;
  inset: 3.5px;
  border-radius: 50%;
  background: var(--vs-on-accent);
}

.dh-tier-body {
  display: grid;
  gap: 3px;
  min-width: 0;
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
  gap: 6px;
  min-width: 0;
}

.dh-tier-title-wrap strong {
  font-size: 0.82rem;
  font-weight: 700;
  color: var(--vs-ink);
  white-space: nowrap;
}

.dh-tier-badge {
  display: inline-flex;
  align-items: center;
  padding: 1px 6px;
  border-radius: 999px;
  border: 1px solid var(--vs-line-strong);
  background: var(--vs-surface);
  color: var(--vs-muted);
  font-size: 0.64rem;
  font-weight: 650;
  line-height: 1.3;
  white-space: nowrap;
}

.dh-tier-badge.is-rec {
  border-color: transparent;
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
  font-size: 0.88rem;
  font-weight: 750;
}

.dh-tier-price small {
  margin-left: 0;
  font-size: 0.68rem;
  color: var(--vs-muted);
}

.dh-tier-sub {
  font-size: 0.72rem;
  color: var(--vs-muted);
  line-height: 1.38;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

/* 2. Framing Cards & 1:1 Switch */
.dh-original-card {
  display: grid;
  gap: 2px;
  padding: 9px 11px;
  border: 1px solid var(--vs-soft-line);
  border-radius: 10px;
  background: color-mix(in srgb, var(--vs-soft) 82%, var(--vs-surface));
}

.dh-original-card strong {
  font-size: 0.78rem;
  font-weight: 650;
  color: var(--vs-ink);
}

.dh-original-card small {
  margin-left: 0;
  font-size: 0.7rem;
  color: var(--vs-muted);
  line-height: 1.4;
}

.dh-ratio-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 7px;
}

.dh-ratio-btn {
  display: grid;
  justify-items: center;
  align-content: center;
  gap: 3px;
  padding: 9px 6px 8px;
  border: 1px solid var(--vs-line-strong);
  border-radius: 10px;
  background: color-mix(in srgb, var(--vs-field) 88%, var(--vs-surface));
  color: var(--vs-ink);
  text-align: center;
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease, box-shadow 0.15s ease;
}

.dh-ratio-btn:hover:not(:disabled) {
  border-color: color-mix(in srgb, var(--vs-accent) 45%, var(--vs-line-strong));
  background: var(--vs-hover);
}

.dh-ratio-btn[aria-pressed='true'] {
  border-color: var(--vs-accent);
  background: color-mix(in srgb, var(--vs-soft) 88%, var(--vs-surface));
  box-shadow: 0 2px 10px -6px rgba(15, 23, 42, 0.25);
}

.dh-ratio-glyph {
  display: block;
  margin-bottom: 2px;
  border: 1.5px solid var(--vs-muted);
  border-radius: 2.5px;
  background: transparent;
  transition: border-color 0.15s ease, background-color 0.15s ease;
}

.dh-ratio-glyph.is-9-16 {
  width: 11px;
  height: 17px;
}

.dh-ratio-glyph.is-16-9 {
  width: 19px;
  height: 11px;
  margin-top: 3px;
  margin-bottom: 5px;
}

.dh-ratio-glyph.is-1-1 {
  width: 14px;
  height: 14px;
  margin-top: 1.5px;
  margin-bottom: 3.5px;
}

.dh-ratio-btn[aria-pressed='true'] .dh-ratio-glyph {
  border-color: var(--vs-accent);
  background: color-mix(in srgb, var(--vs-accent) 20%, transparent);
}

.dh-ratio-title {
  font-size: 0.75rem;
  font-weight: 700;
  color: var(--vs-ink);
  line-height: 1.25;
}

.dh-ratio-px {
  font-size: 0.67rem;
  color: var(--vs-muted);
  font-variant-numeric: tabular-nums;
  line-height: 1.2;
}

.dh-ratio-rate {
  font-size: 0.69rem;
  font-weight: 700;
  color: var(--vs-accent);
  font-variant-numeric: tabular-nums;
  line-height: 1.25;
}

/* 1:1 Avatar Crop Switch Card */
.dh-crop-toggle {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 9px 11px;
  border: 1px solid var(--vs-line-strong);
  border-radius: 10px;
  background: color-mix(in srgb, var(--vs-field) 90%, var(--vs-surface));
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease;
}

.dh-crop-toggle:hover {
  border-color: color-mix(in srgb, var(--vs-accent) 45%, var(--vs-line-strong));
}

.dh-crop-copy {
  display: grid;
  gap: 2px;
  min-width: 0;
  flex: 1 1 auto;
}

.dh-crop-copy strong {
  font-size: 0.77rem;
  font-weight: 650;
  color: var(--vs-ink);
  line-height: 1.3;
}

.dh-crop-copy small {
  margin-left: 0;
  font-size: 0.69rem;
  color: var(--vs-muted);
  line-height: 1.35;
}

.dh-switch {
  position: relative;
  display: inline-flex;
  align-items: center;
  flex: 0 0 auto;
  width: 38px;
  height: 22px;
}

.dh-switch-input {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  margin: 0;
  opacity: 0;
  cursor: pointer;
}

.dh-switch-track {
  position: relative;
  display: inline-flex;
  align-items: center;
  width: 38px;
  height: 22px;
  padding: 2px;
  border: 1px solid var(--vs-line-strong);
  border-radius: 999px;
  background: var(--vs-surface);
  transition: background-color 0.16s ease, border-color 0.16s ease;
}

.dh-switch-thumb {
  width: 16px;
  height: 16px;
  border-radius: 50%;
  background: var(--vs-muted);
  transition: transform 0.16s cubic-bezier(0.22, 1, 0.36, 1), background-color 0.16s ease;
}

.dh-switch-input:checked + .dh-switch-track {
  border-color: var(--vs-accent);
  background: var(--vs-accent);
}

.dh-switch-input:checked + .dh-switch-track .dh-switch-thumb {
  transform: translateX(16px);
  background: var(--vs-on-accent);
}

.dh-switch-input:focus-visible + .dh-switch-track {
  outline: 2px solid var(--vs-accent);
  outline-offset: 2px;
}

.dh-inline-note {
  margin: 0;
  font-size: 0.71rem;
}

/* 3. Subject & Audio Input Action Pairs */
.dh-source-actions {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}

.dh-action-icon {
  width: 14px;
  height: 14px;
  flex: 0 0 auto;
  color: var(--vs-muted);
  transition: color 0.15s ease;
}

.dh-upload-btn,
.dh-asset-btn {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  min-height: 38px;
  padding: 7px 10px;
  border-radius: 10px;
  font-size: 0.75rem;
  font-weight: 600;
  line-height: 1.25;
  white-space: nowrap;
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease, color 0.15s ease;
}

.dh-upload-btn {
  border: 1px dashed var(--vs-line-strong);
  background: color-mix(in srgb, var(--vs-field) 90%, var(--vs-surface));
  color: var(--vs-ink);
}

.dh-asset-btn {
  border: 1px solid var(--vs-line-strong);
  background: var(--vs-surface);
  color: var(--vs-ink);
}

.dh-upload-btn:hover:not(.is-disabled),
.dh-asset-btn:hover:not(:disabled),
.dh-asset-btn.is-open {
  border-color: var(--vs-accent);
  background: color-mix(in srgb, var(--vs-soft) 84%, var(--vs-surface));
  color: var(--vs-accent);
}

.dh-upload-btn:hover:not(.is-disabled) .dh-action-icon,
.dh-asset-btn:hover:not(:disabled) .dh-action-icon,
.dh-asset-btn.is-open .dh-action-icon {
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

.dh-picked-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 9px 11px;
  border: 1px solid var(--vs-soft-line);
  border-radius: 10px;
  background: color-mix(in srgb, var(--vs-soft) 86%, var(--vs-surface));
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
  font-size: 0.79rem;
  font-weight: 650;
  color: var(--vs-ink);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.dh-picked-copy small {
  margin-left: 0;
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
  padding: 8px 9px;
  border: 1px solid var(--vs-line-strong);
  border-radius: 10px;
  background: var(--vs-surface);
  max-height: 168px;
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
  padding: 7px 9px;
  border: 1px solid var(--vs-line);
  border-radius: 8px;
  background: var(--vs-field);
  color: var(--vs-ink);
  font-size: 0.75rem;
  text-align: left;
  cursor: pointer;
  transition: border-color 0.14s ease, background-color 0.14s ease;
}

.dh-asset-option:hover:not(:disabled) {
  border-color: var(--vs-soft-line);
  background: var(--vs-soft);
}

.dh-asset-option small {
  margin-left: 0;
  color: var(--vs-muted);
  font-size: 0.68rem;
  flex-shrink: 0;
}

/* Compact inline estimate slider */
.dh-est-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 7px 11px;
  border: 1px solid var(--vs-line);
  border-radius: 9px;
  background: color-mix(in srgb, var(--vs-field) 86%, var(--vs-surface));
}

.dh-est-label {
  font-size: 0.72rem;
  font-weight: 600;
  color: var(--vs-muted);
  white-space: nowrap;
  flex-shrink: 0;
}

.dh-est-range {
  flex: 1 1 auto;
  min-width: 0;
  height: 20px;
  margin: 0;
  padding: 0;
  border: 0;
  background: transparent;
  accent-color: var(--vs-accent);
  cursor: pointer;
}

.dh-est-val {
  min-width: 30px;
  text-align: right;
  font-size: 0.77rem;
  font-weight: 700;
  color: var(--vs-accent);
  font-variant-numeric: tabular-nums;
  flex-shrink: 0;
}

/* 4. Collapsible Optional Prompt */
.dh-prompt-details {
  border-color: var(--vs-line-strong);
}

.dh-prompt-body {
  padding: 10px 12px 12px;
}

.dh-prompt-body textarea {
  min-height: 68px;
}

@media (max-width: 820px) {
  .dh-mini-seg-btn {
    min-height: 30px;
    padding: 4px 10px;
  }
  .dh-upload-btn,
  .dh-asset-btn {
    min-height: 44px;
    font-size: 0.8rem;
  }
}
</style>
