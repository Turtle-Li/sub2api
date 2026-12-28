<template>
  <fieldset class="vs-materials" :disabled="disabled">
    <legend v-if="combinedMode">全参素材（首尾帧 + 多模态参考） <small>选填 · 可同传</small></legend>
    <legend v-else>{{ mode === 'frames' ? '首尾帧素材' : refNoun() }} <small>选填</small></legend>

    <template v-if="combinedMode">
      <div class="vs-combined-section" data-testid="vs-combined-frames">
        <div class="vs-combined-head">
          <strong>首尾帧（图片）</strong>
          <span class="vs-combined-counts">已选 {{ frameAssets.length }} / 2</span>
        </div>
        <p class="vs-hint">用首帧确定开场；想指定结尾时，再加尾帧。可与下方参考图、音频、视频同时使用。</p>
        <div class="vs-slots">
          <div v-for="(_, index) in 2" :key="`frame-${index}`" class="vs-slot">
            <label class="vs-drop" :class="{ 'is-filled': slots[index], 'is-disabled': !canPickFrame(index) }">
              <input
                type="file"
                class="vs-sr"
                :accept="videoReferenceTypes.image.join(',')"
                :aria-label="`${slots[index] ? '替换' : '上传'}${index === 0 ? '首帧' : '尾帧'}`"
                :disabled="!canPickFrame(index)"
                @change="pickFrame(index, $event)"
              />
              <img v-if="slots[index]?.preview" :src="slots[index]?.preview" alt="" />
              <Icon v-else :name="slots[index] ? 'link' : 'plus'" size="sm" aria-hidden="true" />
              <strong>{{ index === 0 ? '首帧' : '尾帧' }}</strong>
              <span :title="slots[index]?.label">{{ slots[index]?.label || (index && !slots[0] ? '先添加首帧' : '选择图片') }}</span>
              <small v-if="slots[index]">{{ typeLabel(slots[index]!) }}</small>
            </label>
            <button
              v-if="slots[index]"
              type="button"
              class="vs-remove"
              :disabled="!!change || inspecting"
              :aria-label="`移除${index === 0 ? '首帧' : '尾帧'}`"
              @click="removeFrame(index)"
            >
              <Icon name="x" size="xs" aria-hidden="true" />
            </button>
          </div>
        </div>
      </div>

      <div class="vs-combined-section" data-testid="vs-combined-refs">
        <div class="vs-combined-head">
          <strong>多模态参考素材</strong>
          <span class="vs-combined-counts">{{ referenceCountsLabel }}</span>
        </div>
        <div v-if="showRefVideoBar" class="vs-ref-video-bar" :class="{ 'is-active': hasReferenceVideo }">
          <div class="vs-ref-video-head">
            <label
              class="vs-button vs-ref-video-trigger"
              :class="{ 'is-disabled': !canPickReferenceVideo }"
            >
              <input
                type="file"
                class="vs-sr"
                :accept="videoReferenceTypes.video.join(',')"
                aria-label="上传参考视频"
                :disabled="!canPickReferenceVideo"
                @change="pickReferenceVideo($event)"
              />
              <Icon name="plus" size="xs" aria-hidden="true" />上传参考视频
            </label>
            <span class="vs-ref-video-badge">{{ hasReferenceVideo ? '已含参考视频' : 'MP4 / WebM' }}</span>
          </div>
          <p class="vs-hint vs-ref-video-note">
            {{ refVideoBarNote }}
          </p>
        </div>
        <div class="vs-slots">
          <div v-for="(_, index) in combinedRefSlotCount" :key="`ref-${index}`" class="vs-slot">
            <label class="vs-drop" :class="{ 'is-filled': extraRefs[index], 'is-disabled': !canPickCombinedRef(index) }">
              <input
                type="file"
                class="vs-sr"
                :accept="allowedTypes.join(',')"
                :aria-label="`${extraRefs[index] ? '替换' : '上传'}参考素材 ${index + 1}`"
                :disabled="!canPickCombinedRef(index)"
                @change="pickCombinedRef(index, $event)"
              />
              <img v-if="extraRefs[index]?.preview" :src="extraRefs[index]?.preview" alt="" />
              <Icon v-else :name="extraRefs[index] ? 'link' : 'plus'" size="sm" aria-hidden="true" />
              <strong>参考素材 {{ index + 1 }}</strong>
              <span :title="extraRefs[index]?.label">{{ extraRefs[index]?.label || (index && !extraRefs[index - 1] ? `先添加参考素材 ${index}` : '图片 / 音频 / 视频') }}</span>
              <small v-if="extraRefs[index]">{{ typeLabel(extraRefs[index]!) }}</small>
            </label>
            <button
              v-if="extraRefs[index]"
              type="button"
              class="vs-remove"
              :disabled="!!change || inspecting"
              :aria-label="`移除参考素材 ${index + 1}`"
              @click="removeCombinedRef(index)"
            >
              <Icon name="x" size="xs" aria-hidden="true" />
            </button>
            <div v-if="extraRefs[index] && extraRefs.length > 1" class="vs-reference-order">
              <button
                type="button"
                class="vs-order-btn"
                :disabled="index === 0 || !!change || inspecting"
                :aria-label="`前移参考素材 ${index + 1}`"
                @click="moveCombinedRef(index, -1)"
              >↑</button>
              <button
                type="button"
                class="vs-order-btn"
                :disabled="index === extraRefs.length - 1 || !!change || inspecting"
                :aria-label="`后移参考素材 ${index + 1}`"
                @click="moveCombinedRef(index, 1)"
              >↓</button>
            </div>
          </div>
        </div>
        <button v-if="extraRefs.length === 2" type="button" class="vs-text" :disabled="!!change || inspecting" @click="swapCombinedRefs">
          <Icon name="swap" size="xs" aria-hidden="true" /> 交换参考素材顺序
        </button>
        <p class="vs-hint">
          支持 {{ formatHint }}；提示词中可用「图1 / 音频1 / 视频1」指代。网页上传单个不超过 8 MiB、整次请求编码后限 24 MiB（更大文件或更多素材可通过 API Key / CLI 传公网链接）。
        </p>
      </div>
    </template>

    <template v-else>
      <div v-if="canFrame(model) && refLimit(model) > 0" class="vs-segment" role="group" aria-label="素材用途">
        <button v-for="choice in modes" :key="choice.value" type="button" :aria-pressed="mode === choice.value"
          :disabled="!!change || inspecting" @click="requestChange(model, choice.value)">{{ choice.label }}</button>
      </div>
      <p v-if="model.supports_frames && refLimit(model) > 0 && !combinedMode && (model.frame_ref_exclusive || isCCSeedance(model))" class="vs-hint">
        {{ isCCSeedance(model) ? '即梦 / Seedance 官方限制' : model.label }}：首尾帧与参考素材互斥，不可同次混用。锁定首尾画面选「首尾帧」，需要参考其他素材时选「{{ refNoun() }}」。
        <template v-if="mode === 'refs'">提示词可用「图1作为开场画面」引导，不保证锁帧。</template>
      </p>
      <p v-else-if="model.id === 'muse-video'" class="vs-hint">
        Muse Video 2 支持图片 / 视频 / 音频 / PDF 混合参考（单图或首图作起始帧引导，不支持独立硬锁尾帧）；提示词可用「@Image1 / @Video1 / @Audio1」指代素材，上传参考视频（单个不超过 40 MiB）后可在下方选择「编辑」或「续拍」模式。
      </p>
      <p v-else class="vs-hint">{{ mode === 'frames' ? '用首帧确定开场；想指定结尾时，再加尾帧。' : '按当前顺序参考素材内容，不锁定首帧或尾帧。' }}</p>
      <div v-if="showRefVideoBar" class="vs-ref-video-bar" :class="{ 'is-active': hasReferenceVideo }">
        <div class="vs-ref-video-head">
          <button
            v-if="needsFrameSwitchForVideo"
            type="button"
            class="vs-button vs-ref-video-trigger"
            :disabled="disabled || !!change || inspecting"
            @click="requestChange(model, 'refs')"
          >
            <Icon name="plus" size="xs" aria-hidden="true" />上传参考视频
          </button>
          <label
            v-else
            class="vs-button vs-ref-video-trigger"
            :class="{ 'is-disabled': !canPickReferenceVideo }"
          >
            <input
              type="file"
              class="vs-sr"
              :accept="videoReferenceTypes.video.join(',')"
              aria-label="上传参考视频"
              :disabled="!canPickReferenceVideo"
              @change="pickReferenceVideo($event)"
            />
            <Icon name="plus" size="xs" aria-hidden="true" />上传参考视频
          </label>
          <span class="vs-ref-video-badge">{{ hasReferenceVideo ? '已含参考视频' : 'MP4 / WebM' }}</span>
        </div>
        <p class="vs-hint vs-ref-video-note">
          {{ refVideoBarNote }}
        </p>
      </div>
      <div v-if="change" class="vs-notice" role="group" aria-label="确认更改素材用途">
        <strong>更改素材用途？</strong>
        <p>{{ conversionText }}。素材不会被静默丢弃。</p>
        <div class="vs-actions">
          <button ref="confirmButton" type="button" class="vs-button" @click="apply(change.model, change.mode)">确认改作{{ change.mode === 'frames' ? '首尾帧' : refNoun(change.model) }}</button>
          <button v-if="change.keepReferences" type="button" class="vs-text" @click="apply(change.model, 'refs')">沿用{{ refNoun(change.model) }}</button>
          <button type="button" class="vs-text" @click="closeChange">取消切换</button>
        </div>
      </div>
      <div class="vs-slots" :class="{ 'vs-single-slot': slotCount === 1 }">
        <div v-for="(_, index) in slotCount" :key="index" class="vs-slot">
          <label class="vs-drop" :class="{ 'is-filled': slots[index], 'is-disabled': !canPick(index) }">
            <input type="file" class="vs-sr" :accept="accept" :aria-label="`${slots[index] ? '替换' : '上传'}${role(index)}`"
              :disabled="!canPick(index)" @change="pick(index, $event)" />
            <img v-if="slots[index]?.preview" :src="slots[index]?.preview" alt="" />
            <Icon v-else :name="slots[index] ? 'link' : 'plus'" size="sm" aria-hidden="true" />
            <strong>{{ role(index) }}</strong>
            <span :title="slots[index]?.label">{{ slots[index]?.label || (index && !slots[0] ? `先添加${role(0)}` : mode === 'frames' ? '选择图片' : '选择本地文件') }}</span>
            <small v-if="slots[index]">{{ typeLabel(slots[index]!) }}</small>
          </label>
          <button v-if="slots[index]" type="button" class="vs-remove" :disabled="!!change || inspecting" :aria-label="`移除${role(index)}`"
            @click="remove(index)"><Icon name="x" size="xs" aria-hidden="true" /></button>
          <div v-if="mode === 'refs' && slots[index] && assets.length > 1" class="vs-reference-order">
            <button type="button" class="vs-order-btn" :disabled="index === 0 || !!change || inspecting" :aria-label="`前移${role(index)}`" @click="move(index, -1)">↑</button>
            <button type="button" class="vs-order-btn" :disabled="index === assets.length - 1 || !!change || inspecting" :aria-label="`后移${role(index)}`" @click="move(index, 1)">↓</button>
          </div>
        </div>
      </div>
      <button v-if="mode === 'refs' && assets.length === 2" type="button" class="vs-text" :disabled="!!change || inspecting" @click="swap">
        <Icon name="swap" size="xs" aria-hidden="true" /> 交换{{ refNoun() }}顺序
      </button>
      <p v-if="hasVideoReferenceLimits(model) && mode === 'refs'" class="vs-hint">
        {{ referenceCountsLabel }}
      </p>
      <p class="vs-hint">{{ formatHint }}，最多 {{ mode === 'frames' ? 2 : refLimit(model) }} 个。<template v-if="model.id === 'muse-video'">参考视频单个不超过 40 MiB，其他素材不超过 8 MiB；编码后的整份请求限 {{ requestMiB }} MiB。</template><template v-else-if="requestMiB">编码后的整份请求限 {{ requestMiB }} MiB。</template><template v-else>每个不超过 8 MiB。</template></p>
    </template>

    <p v-if="inspecting" role="status" class="vs-hint">正在检查素材…</p>
    <div v-if="canvasSourceBrokenReason" role="alert" class="vs-notice vs-canvas-source-alert">
      <strong>画布分支约定来源已变动 · 已暂停按原分支提交</strong>
      <p>{{ canvasSourceBrokenReason }}</p>
      <div class="vs-actions">
        <button v-if="canRestoreCanvasSource" type="button" class="vs-button" @click="restoreCanvasSource">恢复约定素材</button>
        <button type="button" class="vs-text" @click="emit('detachCanvasDraft')">脱离画布另建任务</button>
      </div>
    </div>
    <p v-if="invalidRoles" role="alert" class="vs-error">{{ invalidRoles }}</p>
    <div v-if="fileError" role="alert" class="vs-error">{{ fileError }} <button type="button" class="vs-text" @click="fileError = ''">撤销这次选择</button></div>
  </fieldset>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { clearImage, readImage, pendingImage } from '@/features/video-studio/source'
import {
  isCCSeedance,
  hasVideoReferenceLimits,
  videoReferenceLimit as refLimit,
  videoReferenceKinds as modelRefKinds,
  supportsCombinedVideoMaterials,
  validateVideoImage,
  validateVideoReference,
  videoFrameRequestMiB,
  videoReferenceMaxBytes,
  videoReferenceTypes,
  VIDEO_STUDIO_REQUEST_MAX_MIB,
  type VideoModel,
  type VideoReferenceKind,
  type VideoSubmission,
} from '@/features/video-studio/api'
import digitalAssetAPI from '@/api/digitalAsset'
import type { VideoMaterialMode } from './quote'

type Source = NonNullable<ReturnType<typeof pendingImage>>
type Asset =
  | { label: string; file: File; preview: string; kind: VideoReferenceKind }
  | { label: string; source: Source; preview?: never; kind: 'image' }
  | { label: string; assetUri: string; mimeType: string; preview?: string; kind: VideoReferenceKind; slot?: string }

export interface CharacterAssetReferenceInput {
  readonly uri: string
  readonly label: string
  readonly mimeType?: string
  readonly contentPath?: string
  readonly slot?: string
}

export interface CharacterAssetApplyResult {
  readonly attached: number
  readonly mode: 'refs' | 'frames' | 'combined' | 'none'
  readonly dropped: number
}
type Mode = 'frames' | 'refs'
type Change = { model: VideoModel; mode: Mode; keepReferences: boolean }
const props = withDefaults(defineProps<{ model: VideoModel; userId: number; source: Source | null; disabled: boolean; tailFrame?: boolean; canvasSourceRequired?: boolean }>(), {
  tailFrame: false,
  canvasSourceRequired: false,
})
const emit = defineEmits<{ choose: [model: VideoModel]; detachCanvasDraft: [] }>()
const canFrame = (m: VideoModel) => m.supports_frames
const requestMiB = computed(() => videoFrameRequestMiB(props.model))
const kindLimit = (kind: VideoReferenceKind, m: VideoModel = props.model) => refLimit(m, kind)
const isCombinedModel = (m: VideoModel) => supportsCombinedVideoMaterials(m) && canFrame(m) && refLimit(m) > 0
const combinedMode = computed(() => isCombinedModel(props.model))
const refNoun = (m: VideoModel = props.model) => {
  const kinds = modelRefKinds(m)
  return kinds.length === 1 && kinds[0] === 'image' ? '参考图' : '参考素材'
}
const referenceKinds = computed(() => modelRefKinds(props.model))
const isStandardH3VideoRef = computed(() =>
  props.model.id === 'minimax/h3' && refLimit(props.model) > 0 && referenceKinds.value.includes('video'),
)
const isCCVideoRef = computed(() =>
  props.model.provider === 'cc' && refLimit(props.model) > 0 && referenceKinds.value.includes('video'),
)
const showRefVideoBar = computed(() => isStandardH3VideoRef.value || isCCVideoRef.value)
const refVideoBarNote = computed(() => {
  if (isCCVideoRef.value) {
    return hasReferenceVideo.value
      ? '已添加参考视频，可继续添加参考图或音频。请核对当前分辨率和报价。'
      : '可上传本地 MP4/WebM 作为动作或节奏参考，上传后将使用参考素材模式。'
  }
  return hasReferenceVideo.value
    ? '已添加参考视频：本次将走支持视频参考的渠道，按槽位顺序本地提交。'
    : '带参考视频时将走支持视频参考的渠道；不含参考视频且参数兼容的请求优先走默认路由。'
})
const allowedTypes = computed(() => referenceKinds.value.flatMap(kind => videoReferenceTypes[kind]))
const accept = computed(() => mode.value === 'frames' ? videoReferenceTypes.image.join(',') : allowedTypes.value.join(','))
const formatHint = computed(() => (mode.value === 'frames' && !combinedMode.value) ? 'PNG、JPEG、WebP' : referenceKinds.value.map(kind => ({ image: 'PNG/JPEG/WebP', video: 'MP4/WebM/MOV', audio: 'MP3/WAV', file: 'PDF' } as const)[kind]).join('、'))
const modes = computed(() => [{ value: 'frames', label: '首尾帧' }, { value: 'refs', label: refNoun() }] as const)
const mode = ref<Mode>(canFrame(props.model) ? 'frames' : 'refs')
const role = (i: number, m: Mode = mode.value, target: VideoModel = props.model) => m === 'frames' ? (i === 0 ? '首帧' : '尾帧') : `${refNoun(target)} ${i + 1}`
const slots = shallowRef<(Asset | null)[]>(props.source?.userId === props.userId ? [{ source: props.source, label: props.source.label, kind: 'image' }] : [])
const extraRefs = shallowRef<Asset[]>([])
const assets = computed(() => slots.value.filter((x): x is Asset => x !== null))
const frameAssets = computed(() => slots.value.slice(0, 2).filter((x): x is Asset => x !== null))
const refCounts = computed(() => {
  const counts = { image: 0, audio: 0, video: 0, file: 0 }
  const refs = combinedMode.value ? extraRefs.value : mode.value === 'refs' ? assets.value : []
  for (const item of refs) counts[item.kind] += 1
  return counts
})
const referenceCountsLabel = computed(() => {
  const labels = { image: '图', audio: '音频', video: '视频', file: 'PDF' }
  return referenceKinds.value.map(kind => `${labels[kind]} ${refCounts.value[kind]}/${kindLimit(kind)}`).join(' · ')
})
const slotCount = computed(() => mode.value === 'frames' ? 2 : Math.max(Math.min(2, refLimit(props.model)), Math.min(refLimit(props.model), assets.value.length + 1)))
const combinedRefSlotCount = computed(() =>
  Math.max(Math.min(2, refLimit(props.model)), Math.min(refLimit(props.model), extraRefs.value.length + 1)),
)
const change = shallowRef<Change | null>(null)
const confirmButton = ref<HTMLButtonElement>()
let conversionOpener: HTMLElement | null = null
const fileError = ref('')
const spentSource = ref(false)
const inspecting = ref(false)
const lifetime = new AbortController()
const hasReferenceVideo = computed(() =>
  combinedMode.value
    ? extraRefs.value.some(asset => asset.kind === 'video')
    : mode.value === 'refs' && assets.value.some(asset => asset.kind === 'video'),
)
const needsFrameSwitchForVideo = computed(() =>
  !combinedMode.value && mode.value === 'frames' && assets.value.length > 0,
)
const canPickReferenceVideo = computed(() => {
  if (props.disabled || change.value || inspecting.value) return false
  const refs = combinedMode.value ? extraRefs.value : assets.value
  return refs.length < refLimit(props.model) && refCounts.value.video < kindLimit('video')
})

const invalidRoles = computed(() => {
  const allAssets = combinedMode.value ? [...frameAssets.value, ...extraRefs.value] : assets.value
  const spentAsset = allAssets.find(a => 'source' in a)
  if (spentSource.value && spentAsset && 'source' in spentAsset) {
    return props.tailFrame
      ? '固定成片的尾帧授权已结束或提取未成功。请返回画布重新确认或替换图片，本次不会无图生成。'
      : '原图授权已结束。请替换或移除这张图，或回到生图工作台重新带入。'
  }
  if (combinedMode.value || mode.value === 'refs') {
    if (refCounts.value.image > kindLimit('image')) return `参考图片最多 ${kindLimit('image')} 张，请先移除多余图片。`
    if (refCounts.value.audio > kindLimit('audio')) return `参考音频最多 ${kindLimit('audio')} 个，请先移除多余音频。`
    if (refCounts.value.video > kindLimit('video')) return `参考视频最多 ${kindLimit('video')} 个，请先移除多余视频。`
  }
  if (combinedMode.value) {
    if (slots.value[1] && !slots.value[0]) return '尾帧需要搭配首帧，请补上首帧或移除尾帧。'
    if (frameAssets.value.some(a => a.kind !== 'image')) return '首尾帧仅支持图片，请移除非图片素材。'
    if (extraRefs.value.length > refLimit(props.model)) return '参考素材超过当前模型上限，请先移除多余素材。'
    if (extraRefs.value.some(asset => !referenceKinds.value.includes(asset.kind))) return '当前模型不支持其中一种素材类型，请移除后再提交。'
    return ''
  }
  if (mode.value === 'frames' && !canFrame(props.model)) return '此模型已不支持首尾帧，请切换素材用途。'
  if (mode.value === 'frames' && slots.value[1] && !slots.value[0]) return '尾帧需要搭配首帧，请补上首帧或移除尾帧。'
  if (mode.value === 'frames' && (assets.value.length > 2 || assets.value.some(a => a.kind !== 'image'))) return '首尾帧仅支持最多 2 张图片，请先移除非图片或多余素材。'
  if (mode.value === 'refs' && assets.value.length > refLimit(props.model)) return '参考素材超过当前模型上限，请先移除多余素材。'
  if (mode.value === 'refs' && assets.value.some(asset => !referenceKinds.value.includes(asset.kind))) return '当前模型不支持其中一种素材类型，请移除后再提交。'
  return ''
})
const materialMode = computed<VideoMaterialMode>(() => {
  if (combinedMode.value) {
    if (slots.value[1]) return 'first_last_frame'
    if (slots.value[0]) return 'first_frame'
    if (extraRefs.value.length) return 'references'
    return 'text'
  }
  if (mode.value === 'refs') return 'references'
  if (slots.value[1]) return 'first_last_frame'
  if (slots.value[0]) return 'first_frame'
  return 'text'
})
const primarySlotAsset = computed(() => (combinedMode.value || mode.value === 'frames' ? slots.value[0] : assets.value[0]) ?? null)
const canvasSourceIntact = computed(() => {
  if (!props.canvasSourceRequired) return true
  if (!props.source || props.source.userId !== props.userId || spentSource.value) return false
  if (!canFrame(props.model) && refLimit(props.model) < 1) return false
  const first = primarySlotAsset.value
  return Boolean(first && 'source' in first && first.source === props.source)
})
const canRestoreCanvasSource = computed(() =>
  Boolean(
    props.canvasSourceRequired &&
      !canvasSourceIntact.value &&
      props.source &&
      props.source.userId === props.userId &&
      !spentSource.value &&
      pendingImage(props.userId) === props.source &&
      (canFrame(props.model) || refLimit(props.model) >= 1),
  ),
)
const canvasSourceBrokenReason = computed(() => {
  if (!props.canvasSourceRequired || canvasSourceIntact.value) return ''
  const noun = props.tailFrame ? '上一镜真实尾帧 PNG' : '画布关联原图'
  if (!canFrame(props.model) && refLimit(props.model) < 1) {
    return `当前模型不支持携带图片素材，无法按该分支约定的「${noun}」提交。请切换支持图片的模型，或脱离画布另建任务。`
  }
  const allAssets = combinedMode.value ? [...frameAssets.value, ...extraRefs.value] : assets.value
  const stillSomewhere = allAssets.some((a, idx) => idx > 0 && 'source' in a && a.source === props.source)
  if (stillSomewhere) {
    return `该分支约定「${noun}」必须位于第 1 个素材槽位。调换顺序后不能按原续镜身份绑定，请恢复首位或脱离画布另建任务。`
  }
  return `你已移除或替换了该分支约定的「${noun}」。为避免付费生成无图/错源结果却记入原分支，请恢复约定素材、返回画布改源，或脱离画布另建独立任务。`
})
const ready = computed(() => !change.value && !invalidRoles.value && !fileError.value && !inspecting.value && canvasSourceIntact.value)
const isUsableAsset = (asset: Asset | null | undefined) =>
  Boolean(asset && ('file' in asset || 'assetUri' in asset || (!spentSource.value && asset.source.userId === props.userId)))
const hasUsableMaterial = computed(() => {
  if (combinedMode.value) {
    return (
      isUsableAsset(slots.value[0]) ||
      extraRefs.value.some(asset => isUsableAsset(asset) && referenceKinds.value.includes(asset.kind))
    )
  }
  if (mode.value === 'frames') {
    return canFrame(props.model) && isUsableAsset(slots.value[0])
  }
  return refLimit(props.model) > 0 && assets.value.some(asset => isUsableAsset(asset) && referenceKinds.value.includes(asset.kind))
})
const conversionText = computed(() => {
  if (!change.value) return ''
  let position = 0
  return slots.value.flatMap((a, i) => a ? [`${role(i)}「${a.label}」→ ${role(position++, change.value!.mode, change.value!.model)}`] : []).join('；')
})
function typeLabel(asset: Asset) {
  if ('source' in asset && props.tailFrame) {
    return '尾帧 PNG · 确认时提取'
  }
  if ('assetUri' in asset) {
    return asset.kind === 'video' ? '角色资产视频 · 零上传' : '角色资产图 · 零上传'
  }
  return ({ image: '图片', video: '视频', audio: '音频', file: 'PDF 文档' } as const)[asset.kind]
}
function closeChange() {
  change.value = null
  const trigger = conversionOpener; conversionOpener = null
  if (trigger) void nextTick(() => { if (trigger.isConnected) trigger.focus() })
}
function apply(model: VideoModel, next: Mode) {
  if (mode.value !== next) slots.value = [...assets.value]
  mode.value = next
  fileError.value = ''
  closeChange()
  emit('choose', model)
}
function fitsAssetSizes(list: readonly Asset[], target: VideoModel) {
  return list.every(asset => !('file' in asset) || asset.file.size <= videoReferenceMaxBytes(target, asset.kind))
}
function fitsRefs(target: VideoModel) {
  const kinds = modelRefKinds(target)
  return assets.value.length <= refLimit(target) && assets.value.every(asset => kinds.includes(asset.kind)) && fitsAssetSizes(assets.value, target)
}
function fitsFrames(target: VideoModel) {
  return canFrame(target) && assets.value.length <= 2 && assets.value.every(asset => asset.kind === 'image')
}
function openConfirm(target: VideoModel, next: Mode, keepReferences: boolean) {
  if (!change.value) conversionOpener = document.activeElement instanceof HTMLElement ? document.activeElement : null
  change.value = { model: target, mode: next, keepReferences }
  void nextTick(() => confirmButton.value?.focus())
}
function requestChange(target: VideoModel, next: Mode) {
  if (inspecting.value || props.disabled) return
  if (next === 'frames') {
    if (!canFrame(target)) { fileError.value = '目标模型不支持首尾帧，未切换。'; return }
    if (assets.value.some(asset => asset.kind !== 'image')) { fileError.value = '首尾帧仅支持图片，包含非图片素材，请先移除非图片素材。'; return }
    if (assets.value.length > 2) { fileError.value = '首尾帧最多支持 2 张图片，请先移除多余素材。'; return }
  }
  if (next === 'refs') {
    const kinds = modelRefKinds(target)
    if (assets.value.some(asset => !kinds.includes(asset.kind))) { fileError.value = '目标模型不支持当前部分素材类型，未切换。请先移除不兼容素材。'; return }
    if (assets.value.length > refLimit(target)) { fileError.value = '目标模型容纳不了全部参考素材，未切换。请先移除多余素材。'; return }
    if (!fitsAssetSizes(assets.value, target)) { fileError.value = '当前参考视频超过目标模型的网页单文件上限，未切换。请先移除或压缩后再切换。'; return }
  }
  if (next === mode.value || !assets.value.length) { apply(target, next); return }
  openConfirm(target, next, target.id !== props.model.id && mode.value === 'refs' && canFrame(target) && fitsRefs(target))
}
function chooseModel(target: VideoModel) {
  if (inspecting.value || props.disabled) return
  const targetCombined = isCombinedModel(target)
  if (combinedMode.value && targetCombined) {
    if (!fitsAssetSizes(extraRefs.value, target)) {
      fileError.value = '当前参考视频超过目标模型的网页单文件上限，未切换模型。请先移除或压缩后再切换。'
      return
    }
    fileError.value = ''
    closeChange()
    emit('choose', target)
    return
  }
  if (combinedMode.value && !targetCombined) {
    const hasFrames = frameAssets.value.length > 0
    const hasRefs = extraRefs.value.length > 0
    if (hasFrames && hasRefs) {
      fileError.value = '目标模型不支持同时使用首尾帧与参考素材，未切换模型。请先移除其中一类素材。'
      return
    }
    if (hasRefs) {
      const kinds = modelRefKinds(target)
      if (extraRefs.value.length > refLimit(target) || extraRefs.value.some(a => !kinds.includes(a.kind))) {
        fileError.value = '目标模型容纳不了当前全部参考素材，未切换模型。请先移除多余或不兼容素材。'
        return
      }
      if (!fitsAssetSizes(extraRefs.value, target)) {
        fileError.value = '当前参考视频超过目标模型的网页单文件上限，未切换模型。请先移除或压缩后再切换。'
        return
      }
      slots.value = [...extraRefs.value]
      extraRefs.value = []
      mode.value = 'refs'
      fileError.value = ''
      closeChange()
      emit('choose', target)
      return
    }
    // Only frames or empty -> fall through to standard checks
  }
  if (!combinedMode.value && targetCombined) {
    if (mode.value === 'refs' && assets.value.length > 0) {
      const kinds = modelRefKinds(target)
      if (assets.value.some(a => !kinds.includes(a.kind))) {
        fileError.value = '目标模型不支持当前部分素材类型，未切换模型。请先移除不兼容素材。'
        return
      }
      if (!fitsAssetSizes(assets.value, target)) {
        fileError.value = '当前参考视频超过目标模型的网页单文件上限，未切换模型。请先移除或压缩后再切换。'
        return
      }
      extraRefs.value = [...assets.value]
      slots.value = []
      mode.value = 'frames'
    } else {
      extraRefs.value = []
      mode.value = 'frames'
    }
    fileError.value = ''
    closeChange()
    emit('choose', target)
    return
  }
  if (canFrame(target) && refLimit(target) === 0) {
    requestChange(target, 'frames')
    return
  }
  if (!assets.value.length) {
    const next: Mode = canFrame(target) ? (canFrame(props.model) ? mode.value : 'frames') : 'refs'
    apply(target, next)
    return
  }
  if (canFrame(target)) {
    if (canFrame(props.model)) {
      requestChange(target, mode.value)
    } else if (fitsFrames(target)) {
      openConfirm(target, 'frames', fitsRefs(target))
    } else if (fitsRefs(target)) {
      apply(target, 'refs')
    } else if (!fitsAssetSizes(assets.value, target)) {
      fileError.value = '当前参考视频超过目标模型的网页单文件上限，未切换模型。请先移除或压缩后再切换。'
    } else {
      fileError.value = '目标模型不支持当前全部素材（超出首尾帧 2 张图片限制，或包含不兼容的参考类型），未切换模型。请先移除不兼容素材。'
    }
    return
  }
  requestChange(target, 'refs')
}
function canPick(i: number) { return !change.value && !inspecting.value && (!i || !!slots.value[0]) && (mode.value === 'frames' || i < refLimit(props.model)) }
function canPickFrame(i: number) { return !props.disabled && !change.value && !inspecting.value && (i === 0 || !!slots.value[0]) }
function canPickCombinedRef(i: number) { return !props.disabled && !change.value && !inspecting.value && i < refLimit(props.model) && (i === 0 || !!extraRefs.value[i - 1]) }
function dispose(asset: Asset | null | undefined, forget: boolean) {
  if (asset?.preview) URL.revokeObjectURL(asset.preview)
  // While bound to a canvas media draft, keep `props.source` in memory until explicit detach/unmount
  // so accidental slot removal or swap can be restored in one click without silent degradation.
  if (forget && !props.canvasSourceRequired && asset && 'source' in asset && pendingImage(props.userId) === asset.source) {
    clearImage()
  }
}
function restoreCanvasSource() {
  if (!props.source || props.source.userId !== props.userId || pendingImage(props.userId) !== props.source) return
  const keptLocal = assets.value.filter((a): a is Extract<Asset, { file: File }> => 'file' in a)
  const bound: Asset = { source: props.source, label: props.source.label, kind: 'image' }
  if (combinedMode.value || mode.value === 'frames') {
    const secondImg = keptLocal.find(a => a.kind === 'image') ?? null
    keptLocal.filter(a => a !== secondImg).forEach(a => dispose(a, false))
    slots.value = secondImg ? [bound, secondImg] : [bound]
  } else {
    const maxExtra = Math.max(0, refLimit(props.model) - 1)
    keptLocal.slice(maxExtra).forEach(a => dispose(a, false))
    slots.value = [bound, ...keptLocal.slice(0, maxExtra)]
  }
  fileError.value = ''
}
function remove(i: number) {
  dispose(slots.value[i], true)
  const next = [...slots.value]; next[i] = null
  slots.value = mode.value === 'frames' ? next : next.filter(a => a !== null)
  fileError.value = ''
}
function removeFrame(i: number) {
  dispose(slots.value[i], true)
  const next = [...slots.value]; next[i] = null
  slots.value = next
  fileError.value = ''
}
function removeCombinedRef(i: number) {
  dispose(extraRefs.value[i], true)
  extraRefs.value = extraRefs.value.filter((_, idx) => idx !== i)
  fileError.value = ''
}
function move(i: number, offset: number) {
  const target = i + offset
  if (mode.value !== 'refs' || target < 0 || target >= assets.value.length) return
  const next = [...assets.value]; [next[i], next[target]] = [next[target], next[i]]
  slots.value = next
}
function moveCombinedRef(i: number, offset: number) {
  const target = i + offset
  if (target < 0 || target >= extraRefs.value.length) return
  const next = [...extraRefs.value]; [next[i], next[target]] = [next[target], next[i]]
  extraRefs.value = next
}
function swap() { if (assets.value.length === 2) slots.value = [assets.value[1], assets.value[0]] }
function swapCombinedRefs() { if (extraRefs.value.length === 2) extraRefs.value = [extraRefs.value[1], extraRefs.value[0]] }
function reset() {
  slots.value.forEach(a => dispose(a, true)); slots.value = []
  extraRefs.value.forEach(a => dispose(a, true)); extraRefs.value = []
  fileError.value = ''; change.value = null
  mode.value = canFrame(props.model) ? 'frames' : 'refs'
}

function fileData(blob: Blob, signal: AbortSignal): Promise<string> {
  return new Promise((resolve, reject) => {
    signal.throwIfAborted()
    const reader = new FileReader()
    const abort = () => reader.abort()
    signal.addEventListener('abort', abort, { once: true })
    reader.onloadend = () => {
      signal.removeEventListener('abort', abort)
      if (signal.aborted || reader.error || typeof reader.result !== 'string') reject(reader.error || new Error('素材读取中断，请重新选择。'))
      else resolve(reader.result)
    }
    reader.readAsDataURL(blob)
  })
}
async function inspectAndAssign(
  i: number,
  file: File,
  options: { onlyVideo?: boolean; switchToRefs?: boolean; targetBucket?: 'frames' | 'combined-refs' } = {},
) {
  inspecting.value = true
  try {
    const bucket = options.targetBucket
    const effectiveMode: Mode =
      bucket === 'frames'
        ? 'frames'
        : bucket === 'combined-refs' || options.switchToRefs
          ? 'refs'
          : mode.value
    const allowed = options.onlyVideo
      ? videoReferenceTypes.video
      : effectiveMode === 'frames'
        ? videoReferenceTypes.image
        : allowedTypes.value
    if (!allowed.includes(file.type) || !file.size) {
      throw new Error(
        options.onlyVideo
          ? '请选择非空的 MP4、WebM 或 MOV 参考视频。'
          : effectiveMode === 'frames'
            ? '请选择非空的 PNG、JPEG 或 WebP 图片。'
            : `请选择非空的 ${formatHint.value} 素材。`,
      )
    }
    const kind = options.onlyVideo
      ? 'video'
      : effectiveMode === 'frames'
        ? 'image'
        : referenceKinds.value.find(item => videoReferenceTypes[item].includes(file.type))
    if (!kind) throw new Error('当前模型不支持这种素材类型。')
    const maxBytes = videoReferenceMaxBytes(props.model, kind)
    const maxMiBLabel = Math.round(maxBytes / (1024 * 1024))
    if (file.size > maxBytes) {
      throw new Error(
        kind === 'video'
          ? `单个参考视频超过 ${maxMiBLabel} MiB，请压缩后再选择（更大视频可通过 API Key / CLI 传公网链接）。`
          : effectiveMode === 'frames'
            ? `单张图片超过 ${maxMiBLabel} MiB，请压缩后再选择。`
            : `单个素材超过 ${maxMiBLabel} MiB，请压缩后再选择（更大素材可通过 API Key / CLI 传公网链接）。`,
      )
    }
    const maxReqMiB = requestMiB.value ?? (props.model.provider === 'cc' || combinedMode.value ? VIDEO_STUDIO_REQUEST_MAX_MIB : null)
    const encodedSize = (a: Asset | null | undefined) => (a && 'file' in a ? 4 * Math.ceil(a.file.size / 3) : 0)
    const existingSlotsBytes = slots.value.reduce(
      (n, a, index) => n + ((bucket === 'combined-refs' || index !== i) ? encodedSize(a) : 0),
      0,
    )
    const existingExtraBytes = combinedMode.value
      ? extraRefs.value.reduce((n, a, index) => n + ((bucket !== 'combined-refs' || index !== i) ? encodedSize(a) : 0), 0)
      : 0
    const estimate = existingSlotsBytes + existingExtraBytes + 4 * Math.ceil(file.size / 3)
    if (maxReqMiB && estimate >= maxReqMiB * 1024 * 1024) {
      throw new Error(
        combinedMode.value
          ? `素材编码后已超过网页单次请求 ${maxReqMiB} MiB 上限，请缩小文件或通过 API Key / CLI 传公网链接。`
          : `素材编码后已超过整份请求的 ${maxReqMiB} MiB 上限，请缩小文件。`,
      )
    }
    // Preserve MIME type on the sliced header Blob so DataURL prefix matches the declared file type.
    const head = await fileData(file.slice(0, 32, file.type), lifetime.signal)
    if (videoReferenceTypes.image.includes(file.type)) validateVideoImage(head)
    else validateVideoReference(head, undefined, maxBytes)
    lifetime.signal.throwIfAborted()
    if (effectiveMode === 'refs') {
      const replacing = bucket === 'combined-refs' ? extraRefs.value[i] : slots.value[i]
      const currentKindCount = refCounts.value[kind] - (replacing?.kind === kind ? 1 : 0)
      const limit = kindLimit(kind)
      if (currentKindCount + 1 > limit) {
        const label = ({ image: '参考图片', audio: '参考音频', video: '参考视频', file: '参考文档' } as const)[kind]
        throw new Error(`${label}最多支持 ${limit} 个。`)
      }
    }
    if (bucket === 'combined-refs') {
      const next = [...extraRefs.value]
      const asset: Asset = { label: file.name, file, preview: kind === 'image' ? URL.createObjectURL(file) : '', kind }
      dispose(next[i], true)
      next[i] = asset
      extraRefs.value = next
      fileError.value = ''
      return
    }
    const next = options.switchToRefs ? [...assets.value] : [...slots.value]
    const asset: Asset = { label: file.name, file, preview: kind === 'image' ? URL.createObjectURL(file) : '', kind }
    dispose(next[i], true)
    next[i] = asset
    if (options.switchToRefs) mode.value = 'refs'
    slots.value = next
    fileError.value = ''
  } catch (error) { if (!lifetime.signal.aborted) fileError.value = error instanceof Error ? error.message : '无法读取这个素材，请重新选择。' }
  finally { inspecting.value = false }
}
async function pick(i: number, event: Event) {
  const input = event.currentTarget as HTMLInputElement
  const file = input.files?.[0]; input.value = ''
  if (!file || props.disabled || !canPick(i)) return
  await inspectAndAssign(i, file)
}
async function pickFrame(i: number, event: Event) {
  const input = event.currentTarget as HTMLInputElement
  const file = input.files?.[0]; input.value = ''
  if (!file || !canPickFrame(i)) return
  await inspectAndAssign(i, file, { targetBucket: 'frames' })
}
async function pickCombinedRef(i: number, event: Event) {
  const input = event.currentTarget as HTMLInputElement
  const file = input.files?.[0]; input.value = ''
  if (!file || !canPickCombinedRef(i)) return
  await inspectAndAssign(i, file, { targetBucket: 'combined-refs' })
}
async function pickReferenceVideo(event: Event) {
  const input = event.currentTarget as HTMLInputElement
  const file = input.files?.[0]; input.value = ''
  if (!file || props.disabled || !showRefVideoBar.value || !canPickReferenceVideo.value || needsFrameSwitchForVideo.value) return
  if (combinedMode.value) {
    await inspectAndAssign(extraRefs.value.length, file, { onlyVideo: true, targetBucket: 'combined-refs' })
    return
  }
  const targetIndex = mode.value === 'frames' ? 0 : assets.value.length
  await inspectAndAssign(targetIndex, file, { onlyVideo: true, switchToRefs: mode.value === 'frames' })
}
async function encodeAsset(asset: Asset, signal: AbortSignal): Promise<string> {
  if ('assetUri' in asset) {
    validateVideoReference(asset.assetUri, asset.mimeType)
    return asset.assetUri
  }
  if ('source' in asset && asset.source.userId !== props.userId) throw new Error('无权读取这张原图，请移除或替换。')
  let url: string
  if ('source' in asset) {
    const tailMode = props.tailFrame
    try { url = await readImage(asset.source, signal) }
    catch (e) {
      if (tailMode) {
        const detail = e instanceof Error && e.message ? e.message : ''
        throw new Error(detail || '无法从已固定成片提取真实尾帧 PNG（可能已过期、撤权、超时或超出 8 MiB），未降级无图，未提交视频。')
      }
      if (e instanceof RangeError || (e instanceof TypeError && /MiB|图片格式|原图数据/.test(e.message))) throw new Error('带入的原图须为 PNG、JPEG 或 WebP，且不超过 8 MiB。请替换图片；未提交视频。')
      throw new Error('无法读取带入的原图，可能已过期或权限已变更。请移除或替换；未提交视频。')
    }
    finally { if (!signal.aborted) spentSource.value = pendingImage(props.userId) !== asset.source }
  } else {
    url = await fileData(asset.file, signal)
  }
  signal.throwIfAborted()
  validateVideoReference(url, undefined, videoReferenceMaxBytes(props.model, asset.kind))
  return url
}
async function prepare(signal: AbortSignal): Promise<Pick<VideoSubmission, 'first_frame' | 'last_frame' | 'references'>> {
  if (!ready.value) throw new Error(invalidRoles.value || fileError.value || '请先确认素材用途。')
  if (combinedMode.value) {
    const out: { first_frame?: string; last_frame?: string; references?: string[] } = {}
    if (slots.value[0]) out.first_frame = await encodeAsset(slots.value[0], signal)
    if (slots.value[1]) out.last_frame = await encodeAsset(slots.value[1], signal)
    if (extraRefs.value.length) {
      const refs: string[] = []
      for (const asset of extraRefs.value) refs.push(await encodeAsset(asset, signal))
      out.references = refs
    }
    return out
  }
  const values: string[] = []
  for (const asset of assets.value) {
    values.push(await encodeAsset(asset, signal))
  }
  if (!values.length) return {}
  return mode.value === 'refs' ? { references: values } : { first_frame: values[0], ...(values[1] ? { last_frame: values[1] } : {}) }
}
onBeforeUnmount(() => {
  lifetime.abort()
  slots.value.forEach(a => dispose(a, false))
  extraRefs.value.forEach(a => dispose(a, false))
})
watch(() => props.model, (next) => {
  if (isCombinedModel(next) || assets.value.length > 0) return
  if (mode.value === 'frames' && !canFrame(next) && refLimit(next) > 0) {
    mode.value = 'refs'
  } else if (mode.value === 'refs' && refLimit(next) === 0 && canFrame(next)) {
    mode.value = 'frames'
  }
})
watch(() => props.source, (nextSource, prevSource) => {
  if (nextSource === prevSource) return
  if (nextSource && nextSource.userId === props.userId) {
    slots.value.forEach(a => dispose(a, false))
    spentSource.value = false
    fileError.value = ''
    change.value = null
    slots.value = [{ source: nextSource, label: nextSource.label, kind: 'image' }]
    return
  }
  const filtered = slots.value.map(asset => {
    if (asset && 'source' in asset) {
      dispose(asset, false)
      return null
    }
    return asset
  })
  slots.value = mode.value === 'frames' ? filtered : filtered.filter(a => a !== null)
  spentSource.value = false
})
async function setFirstFrameFile(file: File): Promise<boolean> {
  if (props.disabled) return false
  if (canFrame(props.model)) {
    mode.value = 'frames'
  } else if (refLimit(props.model, 'image') > 0) {
    mode.value = 'refs'
  } else {
    fileError.value = '当前所选模型不支持携带首帧或参考图，请先切换支持图生视频的模型。'
    return false
  }
  await inspectAndAssign(0, file)
  return !fileError.value && Boolean(slots.value[0])
}

async function setCharacterAssetReferences(
  items: readonly CharacterAssetReferenceInput[],
  options?: { preferFirstFrame?: boolean },
): Promise<CharacterAssetApplyResult> {
  if (props.disabled || !items.length) {
    return { attached: 0, mode: 'none', dropped: items.length }
  }
  const imageCap = Math.min(3, kindLimit('image'))
  const supportsRefImages = imageCap > 0 && referenceKinds.value.includes('image')
  const buildAsset = async (item: CharacterAssetReferenceInput): Promise<Asset> => {
    let preview = ''
    if (item.contentPath) {
      try {
        preview = await digitalAssetAPI.fetchAuthorizedBlobUrl(item.contentPath)
      } catch {
        preview = ''
      }
    }
    return {
      label: item.label,
      assetUri: item.uri,
      mimeType: item.mimeType || 'image/png',
      preview,
      kind: 'image',
      slot: item.slot,
    }
  }

  if (combinedMode.value && supportsRefImages) {
    const allowed = Math.min(imageCap, refLimit(props.model))
    const picked = items.slice(0, allowed)
    const built = await Promise.all(picked.map(buildAsset))
    extraRefs.value.forEach(a => dispose(a, false))
    extraRefs.value = built
    fileError.value = ''
    change.value = null
    return { attached: built.length, mode: 'combined', dropped: Math.max(0, items.length - built.length) }
  }

  if (supportsRefImages && !options?.preferFirstFrame) {
    const allowed = Math.min(imageCap, refLimit(props.model))
    const picked = items.slice(0, allowed)
    const built = await Promise.all(picked.map(buildAsset))
    slots.value.forEach(a => dispose(a, false))
    mode.value = 'refs'
    slots.value = built
    fileError.value = ''
    change.value = null
    return { attached: built.length, mode: 'refs', dropped: Math.max(0, items.length - built.length) }
  }

  if (options?.preferFirstFrame && canFrame(props.model)) {
    const first = items[0]
    if (!first) return { attached: 0, mode: 'none', dropped: 0 }
    const built = await buildAsset(first)
    dispose(slots.value[0], true)
    mode.value = 'frames'
    const next = [...slots.value]
    next[0] = built
    slots.value = next
    fileError.value = ''
    change.value = null
    return { attached: 1, mode: 'frames', dropped: Math.max(0, items.length - 1) }
  }

  return { attached: 0, mode: 'none', dropped: items.length }
}

async function primaryImageFile(): Promise<File | null> {
  const first = slots.value.find(item => item && item.kind === 'image') ?? extraRefs.value.find(item => item.kind === 'image') ?? null
  if (!first) return null
  if ('file' in first) return first.file
  if ('assetUri' in first) {
    if (!first.preview) return null
    try {
      const res = await fetch(first.preview)
      const blob = await res.blob()
      return new File([blob], `${first.label || 'character-ref'}.png`, { type: blob.type || first.mimeType || 'image/png' })
    } catch {
      return null
    }
  }
  const ctrl = new AbortController()
  const dataUrl = await readImage(first.source, ctrl.signal)
  const res = await fetch(dataUrl)
  const blob = await res.blob()
  return new File([blob], 'first-frame.png', { type: blob.type || 'image/png' })
}

defineExpose({ chooseModel, prepare, reset, setFirstFrameFile, setCharacterAssetReferences, primaryImageFile, ready, materialMode, hasUsableMaterial, hasReferenceVideo, canvasSourceIntact, restoreCanvasSource })
</script>
