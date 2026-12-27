<template>
  <section class="cc-dh-section" aria-label="数字人口播生成" data-testid="canvas-digital-human-section">
    <div class="cc-kv-label-row">
      <b>数字人口播生成</b>
      <button
        type="button"
        class="cc-btn is-sm"
        :aria-expanded="panelOpen"
        data-testid="canvas-dh-toggle"
        @click="togglePanel"
      >
        {{ panelOpen ? '收起' : '配置口播生成' }}
      </button>
    </div>
    <p v-if="!panelOpen" class="cc-dh-hint">
      将上游角色图 / 视频底片节点与本镜配音（或长期资产）直出数字人口播成片，结果自动沉淀到当前节点并支持画布剪辑导出。
    </p>

    <div v-if="panelOpen" class="cc-dh-panel">
      <div v-if="loadingModels" class="cc-dh-hint" role="status">正在读取数字人档位与实时报价…</div>
      <div v-else-if="modelsError" class="cc-dh-err" role="alert">
        <span>{{ modelsError }}</span>
        <button type="button" class="cc-btn is-sm" @click="loadModels()">重试</button>
      </div>
      <div v-else-if="!dhModels.length" class="cc-dh-hint" role="status">
        当前账号暂无可用的数字人口播模型分组，请联系管理员开通后再试。
      </div>
      <template v-else>
        <!-- Tier Selection -->
        <label class="cc-dh-field">
          <span>数字人档位</span>
          <select
            v-model="selectedModelId"
            class="cc-vo-select"
            :disabled="submitting"
            data-testid="canvas-dh-model-select"
          >
            <option
              v-for="m in dhModels"
              :key="m.id"
              :value="m.id"
              :disabled="!isCompatible(m)"
            >
              {{ tierLabelWithPrice(m) }}
            </option>
          </select>
        </label>

        <!-- Framing Selection -->
        <label v-if="framingOptions.length" class="cc-dh-field">
          <span>清晰度与输出画幅</span>
          <select
            v-model="selectedSize"
            class="cc-vo-select"
            :disabled="submitting"
            data-testid="canvas-dh-size-select"
          >
            <option v-for="opt in framingOptions" :key="opt.size" :value="opt.size">
              {{ opt.label }}
            </option>
          </select>
        </label>

        <label v-if="isSquareSelected" class="cc-dh-crop-check" data-testid="canvas-dh-avatar-crop">
          <input v-model="preferAvatarCrop" type="checkbox" :disabled="submitting" />
          <span>人像居中裁切（适配圆形画中画）</span>
        </label>

        <!-- Subject Source (Upstream Canvas Node or Persistent Asset) -->
        <div class="cc-dh-source-box">
          <div class="cc-dh-source-head">
            <span>人物底片 / 人像</span>
            <button
              type="button"
              class="cc-vo-clear-btn"
              :disabled="submitting || loadingSubjectAssets"
              data-testid="canvas-dh-pick-subject-asset"
              @click="toggleSubjectAssets"
            >
              {{ loadingSubjectAssets ? '加载中…' : subjectAssetOpen ? '收起资产' : '改选长期资产' }}
            </button>
          </div>
          <div class="cc-dh-source-val" data-testid="canvas-dh-subject-summary">
            <template v-if="pickedSubjectAsset">
              <span class="cc-pill is-img">长期资产</span>
              <span>{{ pickedSubjectAsset.name }}（{{ pickedSubjectAsset.assetType === 'digital_human_plate' ? '底片 V2V' : '人像 I2V' }}）</span>
              <button type="button" class="cc-vo-clear-btn" @click="pickedSubjectAsset = null">恢复连线</button>
            </template>
            <template v-else-if="upstreamVideoId">
              <span class="cc-pill is-img">上游底片 V2V</span>
              <span>{{ sourceNode?.title || '上游视频节点' }}</span>
            </template>
            <template v-else-if="upstreamImageLocator">
              <span class="cc-pill is-img">上游人像 I2V</span>
              <span>{{ sourceNode?.title || '上游图片节点' }}</span>
            </template>
            <span v-else class="cc-dh-muted">未连入上游图片/视频节点，可连线或点击右上角选取长期资产。</span>
          </div>
          <div v-if="subjectAssetOpen" class="cc-dh-asset-list">
            <p v-if="!subjectAssets.length && !loadingSubjectAssets" class="cc-dh-muted">
              暂无可用的 IP 角色卡、底片（digital_human_plate）或角色人像（character_turnaround）长期资产。
            </p>
            <button
              v-for="asset in subjectAssets"
              :key="`${asset.assetId}:${asset.slot}`"
              type="button"
              class="cc-dh-asset-item"
              @click="selectSubjectAsset(asset)"
            >
              <span>{{ asset.name }}</span>
              <small>{{ asset.slot === 'plate_video' || asset.assetType === 'digital_human_plate' ? '底片 V2V' : '人像 I2V' }}</small>
            </button>
          </div>
        </div>

        <!-- Audio Source (Node Voiceover TTS or Persistent Audio Asset) -->
        <div class="cc-dh-source-box">
          <div class="cc-dh-source-head">
            <span>驱动口播音频</span>
            <button
              type="button"
              class="cc-vo-clear-btn"
              :disabled="submitting || loadingAudioAssets"
              data-testid="canvas-dh-pick-audio-asset"
              @click="toggleAudioAssets"
            >
              {{ loadingAudioAssets ? '加载中…' : audioAssetOpen ? '收起资产' : '改选音频资产' }}
            </button>
          </div>
          <div class="cc-dh-source-val" data-testid="canvas-dh-audio-summary">
            <template v-if="pickedAudioAsset">
              <span class="cc-pill is-ready">音频资产</span>
              <span>
                {{ pickedAudioAsset.name }}
                <template v-if="pickedAudioAsset.durationMs"> · {{ (pickedAudioAsset.durationMs / 1000).toFixed(1) }}s</template>
              </span>
              <button type="button" class="cc-vo-clear-btn" @click="pickedAudioAsset = null">恢复配音</button>
            </template>
            <template v-else-if="voiceoverAudioId">
              <span class="cc-pill is-ready">节点配音</span>
              <span>
                {{ voiceoverMeta?.title || '当前镜头 TTS 配音' }}
                <template v-if="voiceoverMeta?.duration_ms"> · {{ (voiceoverMeta.duration_ms / 1000).toFixed(1) }}s</template>
              </span>
            </template>
            <span v-else class="cc-dh-muted">请先在上方生成本镜 TTS 配音，或点击右上角选取长期音频资产。</span>
          </div>
          <div v-if="audioAssetOpen" class="cc-dh-asset-list">
            <p v-if="!audioAssets.length && !loadingAudioAssets" class="cc-dh-muted">
              暂无可用的长期音频资产（audio_asset）。
            </p>
            <button
              v-for="asset in audioAssets"
              :key="`${asset.assetId}:${asset.slot}`"
              type="button"
              class="cc-dh-asset-item"
              @click="selectAudioAsset(asset)"
            >
              <span>{{ asset.name }}</span>
              <small v-if="asset.durationMs">{{ (asset.durationMs / 1000).toFixed(1) }}s</small>
            </button>
          </div>
        </div>

        <p v-if="selectedModel && isNativeLongClipModel(selectedModel.id)" class="cc-dh-hint">
          <template v-if="isStylizedVideoOnlyModel(selectedModel.id)">
            支持单张正面人像（真人/虚拟）或动画/虚拟角色视频（≥2s，不支持真人视频）· 5–180s 单段直出，按秒线性计费，超过 60 秒不加价。
          </template>
          <template v-else>
            仅单张人像 · 5–180s 单段直出，按秒线性计费，超过 60 秒不加价。
          </template>
        </p>
        <!-- Quote & Validation -->
        <div class="cc-vo-quote-line" data-testid="canvas-dh-quote">
          <span>
            计费 {{ billedInfo.seconds }} 秒
            <template v-if="billedInfo.clampedMin">（最低 5 秒起）</template>
            ·
            <b>{{ estimatedCostText }}</b>
          </span>
        </div>

        <div v-if="validationError" class="cc-dh-err" role="alert">{{ validationError }}</div>
        <div v-else-if="submitError" class="cc-dh-err" role="alert">{{ submitError }}</div>
        <div v-else-if="submitSuccess" class="cc-dh-ok" role="status">{{ submitSuccess }}</div>

        <button
          type="button"
          class="cc-btn is-primary is-sm"
          :disabled="!canSubmit"
          data-testid="canvas-dh-submit"
          @click="submitDigitalHuman"
        >
          {{ submitPhase || '确认扣费并生成数字人' }}
        </button>
      </template>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useAuthStore } from '@/stores/auth'
import digitalAssetAPI from '@/api/digitalAsset'
import { studioAPI, readImage as blobToDataURL } from '@/features/image-studio/api'
import {
  isDigitalHumanVideoModel,
  videoStudio,
  VIDEO_IMAGE_MAX_BYTES,
  type VideoJob,
  type VideoMediaInput,
  type VideoModel,
  type VideoSubmission,
} from '@/features/video-studio/api'
import { canonicalDigitalHumanId, acceptsDigitalHumanSubject, isNativeLongClipModel, isStylizedVideoOnlyModel } from '@/features/video-studio/digitalHumanPolicy'
import { videoQuoteAmount, videoQuoteId, videoQuoteUnitRate } from '@/features/video-studio/quote'
import {
  digitalHumanDefaultSize,
  digitalHumanFramingChoices,
  extractDigitalHumanAssetOption,
  getDigitalHumanTierDisplay,
  isDigitalHumanSquareSize,
  resolveDigitalHumanBilledSeconds,
  resolveDigitalHumanCropMode,
  sortDigitalHumanModels,
  type DigitalHumanAssetOption,
} from '@/features/video-studio/digitalHumanAudio'
import { creativeCanvasApi, getApiErrorMessage } from './api'
import { audioStudioApi, type CanvasAudioAsset } from './audioApi'
import { createCanvasUuid, sanitizeImageLocator } from './document'
import type { CanvasImageLocator, CanvasNodeDoc, CanvasResolvedInput } from './types'

export type PrepareDigitalHumanBindFn = () => Promise<{ readonly boardId: string; readonly revision: number } | null>

const props = defineProps<{
  boardId: string
  node: CanvasNodeDoc
  resolvedInput?: CanvasResolvedInput
  sourceNode: CanvasNodeDoc | null
  prepareBind?: PrepareDigitalHumanBindFn
}>()

const emit = defineEmits<{
  submitted: [job: VideoJob]
}>()

const auth = useAuthStore()
const panelOpen = ref(false)
const loadingModels = ref(false)
const modelsError = ref('')
const dhModels = shallowRef<VideoModel[]>([])
const selectedModelId = ref('')
const selectedSize = ref('')
const preferAvatarCrop = ref(true)
const isSquareSelected = computed(() => isDigitalHumanSquareSize(selectedSize.value))

const pickedSubjectAsset = shallowRef<DigitalHumanAssetOption | null>(null)
const subjectAssetOpen = ref(false)
const loadingSubjectAssets = ref(false)
const subjectAssets = shallowRef<DigitalHumanAssetOption[]>([])

const pickedAudioAsset = shallowRef<DigitalHumanAssetOption | null>(null)
const audioAssetOpen = ref(false)
const loadingAudioAssets = ref(false)
const audioAssets = shallowRef<DigitalHumanAssetOption[]>([])

const voiceoverMeta = shallowRef<CanvasAudioAsset | null>(null)
const submitting = ref(false)
const submitPhase = ref('')
const submitError = ref('')
const submitSuccess = ref('')

let lifetime = new AbortController()

const voiceoverAudioId = computed(() => props.node.voiceover_audio_id?.trim() || '')

const upstreamVideoId = computed(() => {
  if (props.resolvedInput?.available === false) return ''
  if (props.resolvedInput?.video_id) return props.resolvedInput.video_id
  if (props.sourceNode?.kind === 'video' && props.sourceNode.video_id) return props.sourceNode.video_id
  return ''
})

const upstreamImageLocator = computed<CanvasImageLocator | null>(() => {
  if (props.resolvedInput?.available === false) return null
  const raw = props.resolvedInput?.image || (props.sourceNode?.kind === 'image' ? props.sourceNode.image : undefined)
  return raw ? (sanitizeImageLocator(raw) ?? null) : null
})

const subjectInputKind = computed<'video' | 'image' | null>(() => {
  if (pickedSubjectAsset.value) {
    if (pickedSubjectAsset.value.slot === 'plate_video' || pickedSubjectAsset.value.assetType === 'digital_human_plate') {
      return 'video'
    }
    return 'image'
  }
  if (upstreamVideoId.value) return 'video'
  if (upstreamImageLocator.value) return 'image'
  return null
})

function canvasDefaultSize(model: VideoModel): string {
  return isNativeLongClipModel(model.id) ? digitalHumanDefaultSize(model) : model.sizes?.[0] || getDigitalHumanTierDisplay(model).defaultSize
}

function isCompatible(model: VideoModel): boolean {
  return !subjectInputKind.value || acceptsDigitalHumanSubject(model, subjectInputKind.value)
}

const selectedModel = computed(() => dhModels.value.find(m => m.id === selectedModelId.value) ?? dhModels.value[0] ?? null)
const framingOptions = computed(() => (selectedModel.value ? digitalHumanFramingChoices(selectedModel.value) : []))

const activeAudioDurationMs = computed<number | null>(() => {
  if (pickedAudioAsset.value) return pickedAudioAsset.value.durationMs
  if (voiceoverAudioId.value && voiceoverMeta.value?.duration_ms) return voiceoverMeta.value.duration_ms
  return null
})

const billedInfo = computed(() =>
  resolveDigitalHumanBilledSeconds(
    activeAudioDurationMs.value,
    selectedModel.value?.min_seconds || 5,
    selectedModel.value?.max_seconds || 180,
  ),
)

const estimatedAmount = computed(() => {
  if (!selectedModel.value) return null
  const size = selectedSize.value || canvasDefaultSize(selectedModel.value)
  return videoQuoteAmount(selectedModel.value, size, billedInfo.value.seconds, false)
})

const estimatedCostText = computed(() => {
  if (estimatedAmount.value === null || !selectedModel.value) return '报价待确认'
  const sym = selectedModel.value.currency === 'USD' ? '$' : '¥'
  return `${sym}${Number(estimatedAmount.value.toFixed(4))}`
})

function tierLabelWithPrice(m: VideoModel): string {
  const display = getDigitalHumanTierDisplay(m)
  const size = canvasDefaultSize(m)
  const rate = videoQuoteUnitRate(m, size, Math.max(m.min_seconds || 5, m.default_seconds || 10))
  const sym = m.currency === 'USD' ? '$' : '¥'
  const priceTag = rate !== null ? ` (${sym}${Number(rate.toFixed(4))}/s)` : ''
  return `${display.shortTitle}${priceTag}`
}

const validationError = computed(() => {
  if (!selectedModel.value) return ''
  if (!subjectInputKind.value) return '请先连入上游图片/视频节点，或选择一项长期资产作为人物底片/人像。'
  if (!isCompatible(selectedModel.value)) {
    return subjectInputKind.value === 'image' ? '当前模型仅支持视频底片，请切换模型或更换素材。' : '当前模型仅支持单张人像，请切换模型或更换素材。'
  }
  if (!pickedAudioAsset.value && !voiceoverAudioId.value) {
    return '请先在上方为本镜生成 TTS 配音，或选择一项长期音频资产作为口播音频。'
  }
  if (billedInfo.value.exceedsMax) {
    return `驱动音频时长 ${billedInfo.value.actualSeconds?.toFixed(1)} 秒超出 ${selectedModel.value.max_seconds || 180} 秒上限，请精简文案后重新配音。`
  }
  if (estimatedAmount.value === null) return '当前所选档位与画幅暂无有效报价，请刷新重试。'
  return ''
})

const canSubmit = computed(() => Boolean(
  panelOpen.value &&
  !submitting.value &&
  !loadingModels.value &&
  selectedModel.value &&
  !validationError.value &&
  estimatedAmount.value !== null,
))

watch(selectedModel, next => {
  if (!next) return
  if (!next.sizes?.includes(selectedSize.value)) {
    selectedSize.value = canvasDefaultSize(next)
  }
})

watch([subjectInputKind, selectedModel], ([, model]) => {
  if (!model || isCompatible(model)) return
  const fallback = dhModels.value.find(m => isCompatible(m) && isPreferred(m)) || dhModels.value.find(isCompatible)
  if (fallback) selectedModelId.value = fallback.id
})

watch(() => props.node.id, () => {
  pickedSubjectAsset.value = null
  pickedAudioAsset.value = null
  subjectAssetOpen.value = false
  audioAssetOpen.value = false
  submitError.value = ''
  submitSuccess.value = ''
})

watch(
  [panelOpen, voiceoverAudioId],
  async ([open, audioId]) => {
    if (!open || !audioId) {
      voiceoverMeta.value = null
      return
    }
    try {
      voiceoverMeta.value = await audioStudioApi.getAsset(audioId, lifetime.signal)
    } catch {
      voiceoverMeta.value = null
    }
  },
  { immediate: true },
)

function isPreferred(item: VideoModel) {
  return item.recommended || canonicalDigitalHumanId(item.id) === 'pulse'
}

async function loadModels() {
  loadingModels.value = true
  modelsError.value = ''
  try {
    const res = await videoStudio.models(lifetime.signal)
    const filtered = sortDigitalHumanModels((res.items || []).filter(isDigitalHumanVideoModel))
    dhModels.value = filtered
    if (filtered.length) {
      const current = filtered.find(m => m.id === selectedModelId.value)
      const preferred =
        current ||
        filtered.find(isPreferred) ||
        filtered[0]
      selectedModelId.value = preferred.id
      selectedSize.value = canvasDefaultSize(preferred)
    }
  } catch (err) {
    modelsError.value = getApiErrorMessage(err, '无法读取数字人模型与实时报价。')
  } finally {
    loadingModels.value = false
  }
}

function togglePanel() {
  panelOpen.value = !panelOpen.value
  if (panelOpen.value && !dhModels.value.length && !loadingModels.value) {
    void loadModels()
  }
}

async function toggleSubjectAssets() {
  subjectAssetOpen.value = !subjectAssetOpen.value
  if (!subjectAssetOpen.value) return
  loadingSubjectAssets.value = true
  try {
    const loadCharacters =
      typeof digitalAssetAPI.listCharacters === 'function'
        ? Promise.resolve(digitalAssetAPI.listCharacters({ limit: 20 })).catch(() => [])
        : Promise.resolve([])
    const [characterCards, plates, chars] = await Promise.all([
      loadCharacters,
      digitalAssetAPI.listUsable({ type: 'digital_human_plate', limit: 20 }),
      digitalAssetAPI.listUsable({ type: 'character_turnaround', limit: 20 }),
    ])
    const out: DigitalHumanAssetOption[] = []
    for (const card of characterCards) {
      const label = `${card.asset.name} (${card.mention_token || `@${card.handle}`})`
      if (card.plate_video?.asset_uri) {
        out.push({
          assetId: card.asset.id,
          name: `${label} · 角色底片`,
          assetType: 'character_card',
          slot: 'plate_video',
          uri: `asset://${card.asset.id}#plate_video`,
          mimeType: card.plate_video.mime_type || 'video/mp4',
          byteSize: card.plate_video.byte_size ?? 0,
          durationMs: card.plate_video.duration_ms ?? null,
        })
      }
      const portrait = card.cover_media || card.reference_images?.[0]
      if (portrait?.asset_uri) {
        out.push({
          assetId: card.asset.id,
          name: `${label} · 角色定妆`,
          assetType: 'character_card',
          slot: portrait.slot || 'portrait',
          uri: portrait.asset_uri,
          mimeType: portrait.mime_type || 'image/png',
          byteSize: portrait.byte_size ?? 0,
          durationMs: null,
        })
      }
    }
    for (const item of plates) {
      const parsed = extractDigitalHumanAssetOption(item, 'video')
      if (parsed) out.push(parsed)
    }
    for (const item of chars) {
      const parsed = extractDigitalHumanAssetOption(item, 'image')
      if (parsed) out.push(parsed)
    }
    subjectAssets.value = out
  } catch {
    subjectAssets.value = []
  } finally {
    loadingSubjectAssets.value = false
  }
}

function selectSubjectAsset(opt: DigitalHumanAssetOption) {
  pickedSubjectAsset.value = opt
  subjectAssetOpen.value = false
  submitError.value = ''
}

async function toggleAudioAssets() {
  audioAssetOpen.value = !audioAssetOpen.value
  if (!audioAssetOpen.value) return
  loadingAudioAssets.value = true
  try {
    const list = await digitalAssetAPI.listUsable({ type: 'audio_asset', limit: 20 })
    audioAssets.value = list
      .map(item => extractDigitalHumanAssetOption(item, 'audio'))
      .filter((item): item is DigitalHumanAssetOption => Boolean(item))
  } catch {
    audioAssets.value = []
  } finally {
    loadingAudioAssets.value = false
  }
}

function selectAudioAsset(opt: DigitalHumanAssetOption) {
  pickedAudioAsset.value = opt
  audioAssetOpen.value = false
  submitError.value = ''
}

async function blobToDataUrl(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => {
      if (typeof reader.result === 'string' && reader.result.startsWith('data:')) resolve(reader.result)
      else reject(new Error('媒体编码失败'))
    }
    reader.onerror = () => reject(new Error('读取媒体数据失败'))
    reader.readAsDataURL(blob)
  })
}

async function submitDigitalHuman() {
  if (!canSubmit.value || !selectedModel.value) return
  const userId = auth.user?.id
  if (!userId) {
    submitError.value = '登录状态已失效，请重新登录。'
    return
  }

  submitting.value = true
  submitError.value = ''
  submitSuccess.value = ''
  submitPhase.value = '正在核对最新报价…'

  try {
    // 1. Fresh quote verification before touching any paid action
    const catalog = await videoStudio.models(lifetime.signal)
    if (!catalog.enabled) {
      throw new Error('视频工作台生成服务当前已暂停。')
    }
    const freshModel = (catalog.items || []).find(m => m.id === selectedModel.value?.id)
    if (!freshModel || !isCompatible(freshModel)) {
      throw new Error('所选数字人档位当前不可用，请刷新后重试。')
    }
    const effectiveSize = selectedSize.value || canvasDefaultSize(freshModel)
    const cropMode = resolveDigitalHumanCropMode(freshModel, effectiveSize, preferAvatarCrop.value)
    const quoteId = videoQuoteId(freshModel, false)
    if (!quoteId || videoQuoteAmount(freshModel, effectiveSize, billedInfo.value.seconds, false) === null) {
      throw new Error('所选数字人档位或画幅暂无有效报价，请刷新后重试。')
    }

    // 2. Resolve subject media & driving audio
    submitPhase.value = '正在准备底片与音频…'
    const media: VideoMediaInput[] = []
    if (pickedSubjectAsset.value) {
      media.push({
        type: pickedSubjectAsset.value.assetType === 'digital_human_plate' ? 'reference_video' : 'reference_image',
        url: pickedSubjectAsset.value.uri,
      })
    } else if (upstreamVideoId.value) {
      const videoBlob = await videoStudio.content(upstreamVideoId.value, lifetime.signal)
      media.push({ type: 'reference_video', url: await blobToDataUrl(videoBlob) })
    } else if (upstreamImageLocator.value) {
      const imgBlob = await studioAPI(upstreamImageLocator.value.route, lifetime.signal).image(
        { job: { id: upstreamImageLocator.value.batchId }, item: { custom_id: upstreamImageLocator.value.itemId } },
        upstreamImageLocator.value.index,
        { maxBytes: VIDEO_IMAGE_MAX_BYTES, userId },
      )
      media.push({ type: 'reference_image', url: await blobToDataURL(imgBlob) })
    } else {
      throw new Error('缺少人物底片或正面人像图。')
    }

    if (pickedAudioAsset.value) {
      media.push({ type: 'reference_audio', url: pickedAudioAsset.value.uri })
    } else if (voiceoverAudioId.value) {
      const audioBlob = await audioStudioApi.fetchAssetBlob(voiceoverAudioId.value, lifetime.signal)
      media.push({ type: 'reference_audio', url: await blobToDataUrl(audioBlob) })
    } else {
      throw new Error('缺少驱动口播音频。')
    }

    // 3. Ensure board is saved and obtain latest revision
    submitPhase.value = '正在绑定画布节点…'
    const bindMeta = props.prepareBind ? await props.prepareBind() : null
    if (!bindMeta) {
      throw new Error('画布尚未保存或存在版本冲突，未发起数字人生成。')
    }

    const requestId = createCanvasUuid()
    const submission: VideoSubmission = {
      request_id: requestId,
      model: freshModel.id,
      quote_id: quoteId,
      prompt: props.node.prompt?.trim() || '',
      seconds: billedInfo.value.seconds,
      size: effectiveSize,
      crop_mode: cropMode,
      media,
    }
    const wireSize = new Blob([JSON.stringify(submission)]).size
    if (wireSize > 24 * 1024 * 1024) {
      throw new RangeError('编码后的数字人素材超过 24 MiB 上限，建议改用长期数字资产引用。')
    }

    await creativeCanvasApi.bindAttempt(bindMeta.boardId, props.node.id, requestId, bindMeta.revision, lifetime.signal)

    // 4. Submit paid generation (single-ledger, never auto-replayed)
    submitPhase.value = '正在提交数字人任务…'
    const job = await videoStudio.create(submission, lifetime.signal)
    submitSuccess.value = `已提交数字人口播任务（${job.id.slice(0, 8)}…），正在后台生成并自动回流到当前画布节点。`
    emit('submitted', job)
  } catch (err) {
    submitError.value = getApiErrorMessage(err, '数字人生成提交失败，请检查素材与余额。')
  } finally {
    submitting.value = false
    submitPhase.value = ''
  }
}

onBeforeUnmount(() => {
  lifetime.abort()
})
</script>

<style scoped>
.cc-dh-section {
  display: grid;
  gap: 8px;
  padding: 10px 11px;
  border: 1px solid var(--cc-line, rgba(148, 163, 184, 0.28));
  border-radius: 10px;
  background: color-mix(in srgb, var(--cc-surface, #ffffff) 70%, transparent);
}

.cc-dh-hint {
  margin: 0;
  font-size: 0.72rem;
  line-height: 1.45;
  color: var(--cc-muted, #64748b);
}

.cc-dh-panel {
  display: grid;
  gap: 8px;
}

.cc-dh-field {
  display: grid;
  gap: 4px;
  font-size: 0.74rem;
}

.cc-dh-field > span {
  font-weight: 600;
  color: var(--cc-ink, #0f172a);
}

.cc-dh-source-box {
  display: grid;
  gap: 5px;
  padding: 8px 9px;
  border: 1px solid var(--cc-line, rgba(148, 163, 184, 0.25));
  border-radius: 8px;
  background: var(--cc-bg-soft, rgba(148, 163, 184, 0.08));
}

.cc-dh-source-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  font-size: 0.72rem;
  font-weight: 600;
}

.cc-dh-source-val {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 5px;
  font-size: 0.72rem;
}

.cc-dh-muted {
  margin: 0;
  font-size: 0.7rem;
  color: var(--cc-muted, #64748b);
}

.cc-dh-asset-list {
  display: grid;
  gap: 4px;
  max-height: 120px;
  overflow-y: auto;
  padding-top: 4px;
}

.cc-dh-asset-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  padding: 5px 7px;
  border: 1px solid var(--cc-line, rgba(148, 163, 184, 0.25));
  border-radius: 6px;
  background: var(--cc-surface, #ffffff);
  color: var(--cc-ink, #0f172a);
  font-size: 0.72rem;
  text-align: left;
  cursor: pointer;
}

.cc-dh-asset-item:hover {
  border-color: var(--cc-accent, #0f766e);
}

.cc-dh-err {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  padding: 6px 8px;
  border-radius: 7px;
  background: rgba(239, 68, 68, 0.1);
  color: #b91c1c;
  font-size: 0.72rem;
}

.cc-dh-ok {
  padding: 6px 8px;
  border-radius: 7px;
  background: rgba(16, 185, 129, 0.12);
  color: #047857;
  font-size: 0.72rem;
}

.cc-dh-crop-check {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 0.72rem;
  color: var(--cc-ink, #0f172a);
  cursor: pointer;
}
</style>
