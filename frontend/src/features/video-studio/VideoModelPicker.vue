<template>
  <Teleport :to="overlayTarget ?? 'body'">
    <template v-if="isOpen">
      <div class="mp-backdrop" @click="close" />
      <div
        ref="menuEl"
        role="dialog"
        aria-label="选择视频模型"
        class="vs-model-dialog mp-dropdown"
        :style="{ top: `${menuPos.top}px`, left: `${menuPos.left}px`, maxHeight: `${menuPos.maxHeight}px` }"
        @click="onMenuClick"
        @keydown="onKeydown"
      >
        <div class="mp-search-bar">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" aria-hidden="true">
            <circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" />
          </svg>
          <input
            ref="searchInput"
            v-model="query"
            class="mp-search-input"
            type="search"
            aria-label="搜索视频模型"
            placeholder="搜索模型名称、品牌或能力…"
          />
        </div>

        <div class="mp-menu-body">
          <nav class="mp-families" aria-label="模型品牌">
            <button
              v-for="group in brandGroups"
              :key="group.name"
              type="button"
              class="mp-family-btn"
              :data-model-theme="group.theme"
              :aria-pressed="activeBrandName === group.name"
              @mouseenter="onBrandHover(group.name)"
              @click="selectBrand(group.name)"
            >
              <span class="mp-family-mark" aria-hidden="true">
                <svg :viewBox="group.meta.viewBox" fill="currentColor" focusable="false">
                  <path v-for="(d, pIdx) in group.meta.paths" :key="pIdx" :d="d" />
                </svg>
              </span>
              <span class="mp-family-name">{{ group.name }}</span>
              <span class="mp-family-count">{{ group.models.length }}</span>
            </button>
          </nav>

          <div v-if="visibleModels.length" class="mp-cards vs-picker-list" role="listbox" aria-label="视频模型列表">
            <div
              v-for="(item, index) in visibleModels"
              :key="item.id"
              class="mp-card-row"
              role="presentation"
              :data-model-theme="modelTheme(item)"
            >
              <div
                role="option"
                tabindex="0"
                class="mp-card vs-model-option"
                :aria-selected="effectiveActiveModelId === item.id"
                :aria-label="optionAccessibleLabel(item)"
                :data-model-index="index"
                :data-model-theme="modelTheme(item)"
                :title="displayLabel(item)"
                @click="pickModel(item)"
                @keydown.enter.self.prevent="pickModel(item)"
                @keydown.space.self.prevent="pickModel(item)"
              >
                <span class="mp-radio" aria-hidden="true" />
                <span class="mp-card-copy">
                  <span class="mp-card-title-row">
                    <span class="mp-card-mark" aria-hidden="true">
                      <svg :viewBox="themeMeta(item).viewBox" fill="currentColor" focusable="false">
                        <path v-for="(d, pIdx) in themeMeta(item).paths" :key="pIdx" :d="d" />
                      </svg>
                    </span>
                    <strong class="mp-card-name" :title="displayLabel(item)">{{ displayLabel(item) }}</strong>
                    <span
                      class="mp-info-wrap"
                      @pointerenter="onInfoEnter(item, $event)"
                      @pointerleave="onInfoPointerLeave(item.id, $event)"
                    >
                      <button
                        :ref="el => setInfoBtnRef(item.id, el)"
                        type="button"
                        class="mp-info-btn"
                        :data-model-id="item.id"
                        :aria-label="`查看 ${displayLabel(item)} 详情`"
                        :aria-expanded="infoModel?.id === item.id"
                        :aria-controls="infoModel?.id === item.id ? popoverId : undefined"
                        :title="`查看 ${displayLabel(item)} 详情`"
                        @click.stop="toggleInfoPin(item, $event.currentTarget as HTMLElement | null)"
                      >
                        <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                          <circle cx="8" cy="8" r="6.2" />
                          <path d="M6.4 6.2a1.7 1.7 0 0 1 3.3.55c0 1.1-1.7 1.35-1.7 2.35" />
                          <circle cx="8" cy="11.5" r="0.6" fill="currentColor" stroke="none" />
                        </svg>
                      </button>
                    </span>
                  </span>
                  <span class="mp-card-sub" :title="optionCapabilitySummary(item)">{{ optionCapabilitySummary(item) }}</span>
                </span>
                <span class="mp-card-right">
                  <span class="mp-card-price" :data-price-state="optionUnitRate(item) === null ? 'unavailable' : 'ready'">
                    <span class="mp-card-price-top">
                      <strong>{{ optionPriceValue(item) }}</strong>
                      <small v-if="optionUnitRate(item) !== null">{{ optionUnitLabel(item) }}</small>
                    </span>
                    <span
                      v-if="optionPriceTierLine(item)"
                      class="mp-card-price-tier"
                      :class="{ 'is-ramp': optionQuoteCurve(item)?.kind === 'hybrid_ramp' }"
                      data-test="vs-option-price-tier"
                    >
                      {{ optionPriceTierLine(item) }}
                    </span>
                    <span v-if="optionComparison(item)" class="mp-card-price-sub">
                      <span :class="optionDiscount(item) ? 'mp-card-strike' : ''">{{ optionOfficialPriceText(item) }}</span>
                      <span v-if="optionDiscount(item)" class="mp-discount-pill">{{ optionDiscount(item) }}</span>
                    </span>
                  </span>
                </span>
              </div>
            </div>
          </div>

          <div v-else class="mp-empty vs-picker-empty" role="status">
            <strong>{{ models.length ? '没有匹配的视频模型' : '当前暂无可用视频模型' }}</strong>
            <p>{{ models.length ? '尝试切换品牌或清空搜索关键词。' : '请联系管理员确认视频工作台权限与报价配置。' }}</p>
          </div>
        </div>
      </div>
    </template>

      <div
        v-if="infoModel"
        :id="popoverId"
        ref="popoverEl"
        role="region"
        :aria-label="`${displayLabel(infoModel)} 模型详情`"
        class="mp-detail-popover vs-picker-detail"
        :data-model-theme="modelTheme(infoModel)"
        :style="{ top: `${popoverPos.top}px`, left: `${popoverPos.left}px` }"
        @pointerenter="onPopoverEnter(infoModel, $event)"
        @pointerleave="onInfoPointerLeave(infoModel.id, $event)"
      >
        <div class="mp-detail-head">
          <div>
            <h3>{{ displayLabel(infoModel) }}</h3>
            <p class="mp-detail-sub">{{ detailSubtitle(infoModel) }}</p>
          </div>
          <button type="button" class="mp-detail-close" aria-label="收起模型详情" @click="closeInfo(true)">
            <Icon name="x" size="xs" aria-hidden="true" />
          </button>
        </div>
        <dl class="mp-spec-list">
          <div v-if="modelDescription(infoModel)" class="mp-spec-row">
            <dt>适用说明</dt>
            <dd>{{ modelDescription(infoModel) }}</dd>
          </div>
          <div class="mp-spec-row">
            <dt>{{ isAutomatic(infoModel) ? '时长模式' : '时长范围' }}</dt>
            <dd>{{ durationCapability(infoModel) }}</dd>
          </div>
          <div class="mp-spec-row">
            <dt>{{ isAspectSizes(infoModel) ? '画幅比例' : '清晰度/尺寸' }}</dt>
            <dd>{{ sizeCapability(infoModel) }}</dd>
          </div>
          <div class="mp-spec-row">
            <dt>素材能力</dt>
            <dd>{{ materialCapability(infoModel) }}</dd>
          </div>
          <div class="mp-spec-row">
            <dt>可选参数</dt>
            <dd>{{ optionCapability(infoModel) }}</dd>
          </div>
          <div class="mp-spec-row">
            <dt>本站报价</dt>
            <dd>{{ priceCapability(infoModel) }}</dd>
          </div>
          <div v-if="infoMilestones.length" class="mp-spec-row">
            <dt>档位速览</dt>
            <dd class="mp-tier-milestones" data-test="vs-detail-milestones">
              <span
                v-for="m in infoMilestones"
                :key="m.seconds"
                class="mp-tier-chip"
                :class="{ 'is-switch': m.isSwitch }"
              >
                <span>{{ m.seconds }}s</span>
                <strong>{{ pointsFormat.format(m.amount) }}点</strong>
                <em v-if="m.isSwitch">省</em>
              </span>
            </dd>
          </div>
          <div v-if="infoComparison" class="mp-spec-row">
            <dt>官网参考</dt>
            <dd class="mp-spec-compare">
              <span class="mp-spec-compare-row">
                <span :class="{ 'mp-official-strike': !!infoComparison.discount }">
                  ¥{{ officialAmountFormat.format(infoComparison.reference.amount) }}{{ infoComparison.reference.unit === 'video' ? '/条' : '/秒' }}
                </span>
                <span v-if="infoComparison.discount" class="mp-discount-pill">{{ infoComparison.discount }}</span>
              </span>
              <span class="mp-spec-source">
                来源：<a :href="infoComparison.reference.source_url" target="_blank" rel="noopener noreferrer">{{ infoComparison.reference.source_name.trim() }}</a>（{{ infoComparison.reference.verified_on }}）· {{ mediaPriceBasis }}
              </span>
            </dd>
          </div>
        </dl>
      </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import '@/styles/model-picker.css'
import { getModelThemeMeta, resolveVideoModelTheme, type ModelThemeKey } from '@/features/studio-ui/modelThemes'
import { mediaPriceBasis } from '@/utils/mediaPrice'
import {
  hasVideoReferenceLimits,
  videoReferenceLimit,
  videoReferenceKinds,
  supportsCombinedVideoMaterials,
  videoDurationMode,
  videoModelDisplayName,
  type VideoModel,
  type VideoReferenceKind,
} from './api'
import {
  analyzeVideoQuoteCurve,
  firstPricedSizeForModel,
  isAutoOptimalVideoModel,
  isBasePlusSecondVideoModel,
  isCCVideoModel,
  isPerRequestVideoModel,
  isWanVideoModel,
  videoQuoteBaseAndStep,
  videoQuoteComparison,
  videoQuoteSampleMilestones,
  videoQuoteUnitRate,
  type VideoQuoteCurve,
} from './quote'

const props = defineProps<{
  models: VideoModel[]
  mobile?: boolean
  overlayTarget?: HTMLDialogElement
  quotesPending?: boolean
  quoteState?: 'verified' | 'pending' | 'unavailable'
  selectedModelId?: string
  selectedSize?: string
  selectedSeconds?: number
  hasReferenceVideo?: boolean
}>()
const resolvedQuoteState = computed<'verified' | 'pending' | 'unavailable'>(() =>
  props.quoteState ?? (props.quotesPending ? 'pending' : 'verified'),
)
const emit = defineEmits<{ choose: [model: VideoModel] }>()
const menuEl = ref<HTMLElement>()
const searchInput = ref<HTMLInputElement>()
const popoverEl = ref<HTMLElement>()
const isOpen = ref(false)
const menuPos = ref({ top: 72, left: 16, maxHeight: 500 })
const infoId = ref<string | null>(null)
const infoPinned = ref(false)
const popoverPos = ref({ top: 72, left: 16 })
const infoBtns = new Map<string, HTMLElement>()
let externalAnchor: HTMLElement | null = null
let infoLeaveTimer: ReturnType<typeof setTimeout> | null = null
const popoverId = `vs-model-detail-${Math.random().toString(36).slice(2, 8)}`
const activeModelId = ref('')
const effectiveActiveModelId = computed(() => activeModelId.value || props.selectedModelId || '')
const query = ref('')
const selectedBrand = ref('')
let opener: HTMLElement | undefined

function videoModelBrand(model: Pick<VideoModel, 'id' | 'provider' | 'family'>): string {
  if (model.family?.trim()) {
    const family = model.family.trim()
    const lower = family.toLowerCase()
    return lower === 'seedance' ? '即梦 Seedance' : lower === 'kling' ? '可灵 Kling' : lower === 'happywan' ? '通义万相' : family
  }
  const p = model.provider.trim().toLowerCase()
  const m = model.id.trim().toLowerCase()
  if (m.includes('kling') || p === 'kling') return '可灵 Kling'
  if (m.includes('seedance') || m.includes('seedream') || p === 'cc') return '即梦 Seedance'
  if (m.includes('wan') || p === 'wan') return '通义万相'
  if (m.includes('muse') || p === 'muse') return 'Muse'
  if (m.includes('minimax') || m.includes('h3') || p === 'h3' || p === 'goodput') return 'MiniMax'
  if (m.includes('gemini') || m.includes('veo')) return 'Gemini'
  if (m.includes('openai') || m.includes('sora')) return 'OpenAI'
  if (/(^|:)(hunyuan|hy-video)/.test(m)) return '腾讯混元'
  return p || '其他'
}

function videoBrandTheme(brand: string, entries: readonly VideoModel[]): ModelThemeKey {
  if (brand.includes('Seedance')) return 'seedream'
  if (brand.includes('可灵')) return 'kling'
  if (brand.includes('万相')) return 'wan'
  if (brand === 'MiniMax') return 'minimax'
  if (brand === 'Muse') return 'muse'
  if (brand === 'Gemini') return 'gemini'
  if (brand === 'OpenAI') return 'openai'
  if (brand.includes('混元')) return 'hunyuan'
  return entries[0] ? modelTheme(entries[0]) : 'neutral'
}

function clearInfoLeaveTimer() {
  if (infoLeaveTimer !== null) {
    clearTimeout(infoLeaveTimer)
    infoLeaveTimer = null
  }
}

const isAutomatic = (model: VideoModel) => videoDurationMode(model) === 'automatic'
const isAspectSizes = (model: VideoModel) =>
  model.sizes?.length ? model.sizes.every(v => v.includes(':')) : isAutomatic(model)
const displayLabel = (model: VideoModel) => videoModelDisplayName(model)
const modelTheme = (model: VideoModel) => resolveVideoModelTheme(model.provider, model.id)
const themeMeta = (model: VideoModel) => getModelThemeMeta(modelTheme(model))
const pointsFormat = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 4 })
const officialAmountFormat = new Intl.NumberFormat('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 4 })

const infoModel = computed(() => {
  if (!infoId.value) return null
  const pool = isOpen.value ? visibleModels.value : props.models
  return pool.find(i => i.id === infoId.value) ?? null
})
const infoComparison = computed(() => (infoModel.value ? optionComparison(infoModel.value) : null))
const infoMilestones = computed(() => {
  const m = infoModel.value
  if (!m) return []
  const curve = optionQuoteCurve(m)
  if (!curve || (curve.kind !== 'base_plus_second' && curve.kind !== 'hybrid_ramp')) return []
  return videoQuoteSampleMilestones(m, optionEffectiveSize(m), optionHasRefVideo(m), curve)
})

function setInfoBtnRef(id: string, el: unknown) {
  if (el instanceof HTMLElement) infoBtns.set(id, el)
  else infoBtns.delete(id)
}

function computeMenuPos(anchor?: HTMLElement) {
  if (!anchor || typeof window === 'undefined') return { top: 72, left: 16, maxHeight: 500 }
  const rect = anchor.getBoundingClientRect()
  const margin = 12
  const gap = 8
  const menuW = Math.min(600, window.innerWidth - margin * 2)
  const left = Math.max(margin, Math.min(rect.left, window.innerWidth - menuW - margin))
  const spaceBelow = window.innerHeight - rect.bottom - gap - margin
  const spaceAbove = rect.top - gap - margin
  if (spaceBelow >= 260 || spaceBelow >= spaceAbove) {
    const top = Math.max(margin, rect.bottom + gap)
    const maxHeight = Math.max(220, Math.min(500, window.innerHeight - top - margin))
    return { top, left, maxHeight }
  }
  const maxHeight = Math.max(220, Math.min(500, spaceAbove))
  const top = Math.max(margin, rect.top - gap - maxHeight)
  return { top, left, maxHeight }
}

function computePopoverPos(anchor: HTMLElement | null) {
  if (!anchor || typeof window === 'undefined') return { top: 72, left: 16 }
  const rect = anchor.getBoundingClientRect()
  const margin = 12
  const popW = Math.min(328, window.innerWidth - margin * 2)
  const popH = 300
  const left = rect.right + 12 + popW <= window.innerWidth - margin
    ? rect.right + 12
    : Math.max(margin, Math.min(rect.left - popW - 12, window.innerWidth - popW - margin))
  const top = Math.max(margin, Math.min(rect.top - 10, window.innerHeight - popH - margin))
  return { top, left }
}

function detachExternalInfoListeners() {
  document.removeEventListener('mousedown', onExternalPointerDown)
  window.removeEventListener('keydown', onExternalKeydown)
}

function attachExternalInfoListeners() {
  document.addEventListener('mousedown', onExternalPointerDown)
  window.addEventListener('keydown', onExternalKeydown)
}

function onExternalPointerDown(event: MouseEvent) {
  if (isOpen.value || !infoId.value) return
  const target = event.target instanceof Node ? event.target : null
  if (target && (popoverEl.value?.contains(target) || externalAnchor?.contains(target))) return
  closeInfo()
}

function onExternalKeydown(event: KeyboardEvent) {
  if (isOpen.value || !infoId.value || event.key !== 'Escape') return
  event.preventDefault()
  closeInfo(true)
}

function closeInfo(restore = false) {
  clearInfoLeaveTimer()
  const prev = infoId.value
  const prevExternal = externalAnchor
  infoId.value = null
  infoPinned.value = false
  externalAnchor = null
  detachExternalInfoListeners()
  if (restore) {
    if (isOpen.value && prev) infoBtns.get(prev)?.focus()
    else if (prevExternal?.isConnected) prevExternal.focus()
  }
}

function onInfoEnter(model: VideoModel, event: PointerEvent) {
  if (event.pointerType !== 'mouse') return
  if (infoPinned.value && infoId.value !== model.id) return
  clearInfoLeaveTimer()
  popoverPos.value = computePopoverPos(infoBtns.get(model.id) ?? null)
  infoId.value = model.id
}

function onPopoverEnter(model: VideoModel, event: PointerEvent) {
  if (event.pointerType !== 'mouse') return
  clearInfoLeaveTimer()
  if (!infoPinned.value) infoId.value = model.id
}

function onInfoPointerLeave(id: string, event: PointerEvent) {
  if (event.pointerType !== 'mouse' || infoPinned.value) return
  const next = event.relatedTarget instanceof Node ? event.relatedTarget : null
  if (next && (popoverEl.value?.contains(next) || infoBtns.get(id)?.contains(next) || externalAnchor?.contains(next))) return
  clearInfoLeaveTimer()
  infoLeaveTimer = setTimeout(() => {
    infoLeaveTimer = null
    if (infoId.value === id) {
      infoId.value = null
      externalAnchor = null
      detachExternalInfoListeners()
    }
  }, 140)
}

function toggleInfoPin(model: VideoModel, anchor: HTMLElement | null) {
  clearInfoLeaveTimer()
  if (infoPinned.value && infoId.value === model.id) { closeInfo(); return }
  popoverPos.value = computePopoverPos(anchor)
  infoId.value = model.id
  infoPinned.value = true
}

function hoverInfo(model: VideoModel, anchor: HTMLElement | null) {
  if (isOpen.value) return
  if (infoPinned.value && infoId.value !== model.id) return
  clearInfoLeaveTimer()
  externalAnchor = anchor
  popoverPos.value = computePopoverPos(anchor)
  infoId.value = model.id
  attachExternalInfoListeners()
}

function leaveInfo(id: string, related: EventTarget | null) {
  if (isOpen.value || infoPinned.value) return
  const next = related instanceof Node ? related : null
  if (next && (popoverEl.value?.contains(next) || externalAnchor?.contains(next))) return
  clearInfoLeaveTimer()
  infoLeaveTimer = setTimeout(() => {
    infoLeaveTimer = null
    if (infoId.value === id) {
      infoId.value = null
      externalAnchor = null
      detachExternalInfoListeners()
    }
  }, 140)
}

function toggleInfo(model: VideoModel, anchor: HTMLElement | null) {
  clearInfoLeaveTimer()
  if (!isOpen.value && infoPinned.value && infoId.value === model.id) { closeInfo(); return }
  if (isOpen.value) close()
  externalAnchor = anchor
  popoverPos.value = computePopoverPos(anchor)
  infoId.value = model.id
  infoPinned.value = true
  attachExternalInfoListeners()
}

function durationBounds(model: VideoModel): { min: number; max: number } | null {
  if (isAutomatic(model)) return null
  let min = model.min_seconds
  let max = model.max_seconds
  if (model.id === 'minimax/h3-fast') { min = Math.max(5, min); max = Math.min(14, max) }
  else if (model.id === 'minimax/h3') { min = Math.max(4, min); max = Math.min(15, max) }
  return max >= min ? { min, max } : null
}

function durationBadge(model: VideoModel) {
  if (isAutomatic(model)) return '时长自动'
  const b = durationBounds(model)
  return b ? `${b.min}–${b.max} 秒` : '时长不可用'
}

function sizeTierLabel(rawSize: string): string {
  const m = rawSize.match(/^(\d+)\s*[x×*]\s*(\d+)$/i)
  if (!m) return ''
  const shortSide = Math.min(Number(m[1]), Number(m[2]))
  if (shortSide >= 2000) return '4K'
  return shortSide >= 1000 ? '1080P' : shortSide >= 670 ? '720P' : '480P'
}

function hasMultipleResolutionTiers(model: VideoModel): boolean {
  const tiers = new Set((model.sizes || []).map(sizeTierLabel).filter(Boolean))
  return tiers.size > 1
}

function optionDefaultSize(model: VideoModel): string {
  const sizes = model.sizes || []
  if (!sizes.length) return ''
  if (isCCVideoModel(model)) {
    const priced = firstPricedSizeForModel(model, optionHasRefVideo(model))
    if (priced) return priced
    return sizes.includes('1280x720') ? '1280x720' : sizes[0] || ''
  }
  if (isWanVideoModel(model)) return sizes[0] || ''
  const official = model.official_prices
  if (official) {
    const withOfficial = sizes.find(s => Boolean(official[s]))
    if (withOfficial) return withOfficial
  }
  return sizes[0] || ''
}

function optionEffectiveSize(model: VideoModel): string {
  if (effectiveActiveModelId.value === model.id && props.selectedSize !== undefined) {
    if (props.selectedSize === '') return isCCVideoModel(model) ? optionDefaultSize(model) : ''
    if (model.sizes?.includes(props.selectedSize)) return props.selectedSize
  }
  return optionDefaultSize(model)
}

function optionTierLabel(model: VideoModel): string {
  if (!hasMultipleResolutionTiers(model)) return ''
  const size = optionEffectiveSize(model)
  return size ? sizeTierLabel(size) : ''
}

function optionHasRefVideo(model: VideoModel): boolean {
  return Boolean(effectiveActiveModelId.value === model.id && props.hasReferenceVideo)
}

function optionQuoteCurve(model: VideoModel): VideoQuoteCurve | null {
  if (resolvedQuoteState.value !== 'verified') return null
  return analyzeVideoQuoteCurve(model, optionEffectiveSize(model), optionHasRefVideo(model))
}
function optionBaseAndStep(model: VideoModel) {
  if (resolvedQuoteState.value !== 'verified' || !isBasePlusSecondVideoModel(model)) return null
  return videoQuoteBaseAndStep(model, optionEffectiveSize(model), optionHasRefVideo(model))
}
function optionUnitRate(model: VideoModel): number | null {
  if (resolvedQuoteState.value !== 'verified') return null
  const curve = optionQuoteCurve(model)
  if (curve?.kind === 'base_plus_second') return curve.baseAmount
  if (curve?.kind === 'hybrid_ramp') return curve.shortPerSecond
  if (curve?.kind === 'per_request') return curve.amount
  const pair = optionBaseAndStep(model)
  if (pair) return pair.baseAmount
  const size = optionEffectiveSize(model)
  const preferredSeconds = effectiveActiveModelId.value === model.id ? props.selectedSeconds : undefined
  return videoQuoteUnitRate(model, size, preferredSeconds, optionHasRefVideo(model))
}
function optionUnitLabel(model: VideoModel) {
  if (isAutomatic(model) || isPerRequestVideoModel(model)) return '点/次'
  const curve = optionQuoteCurve(model)
  if (curve?.kind === 'base_plus_second' || optionBaseAndStep(model)) return '点起'
  return '点/秒'
}
function optionPriceTierLine(model: VideoModel): string {
  const curve = optionQuoteCurve(model)
  if (!curve) return ''
  const tier = optionTierLabel(model)
  const prefix = tier ? `${tier} · ` : ''
  if (curve.kind === 'base_plus_second') {
    return curve.stepAmount !== null
      ? `${prefix}含${curve.minSeconds}s · +${pointsFormat.format(curve.stepAmount)}/s`
      : `${prefix}含${curve.minSeconds}s起步`
  }
  if (curve.kind === 'hybrid_ramp') {
    return `${prefix}≥${curve.switchAtSeconds}s起 +${pointsFormat.format(curve.longStepAmount)}/s`
  }
  return ''
}
function optionComparison(model: VideoModel) {
  if (resolvedQuoteState.value !== 'verified' || isWanVideoModel(model)) return null
  const preferredSeconds = effectiveActiveModelId.value === model.id && props.selectedSeconds
    ? props.selectedSeconds
    : model.default_seconds
  return videoQuoteComparison(
    model,
    optionEffectiveSize(model),
    preferredSeconds,
    model.supports_frames ? 'text' : 'references',
    optionHasRefVideo(model),
  )
}
function optionDiscount(model: VideoModel) {
  return optionComparison(model)?.discount ?? ''
}
function optionOfficialPriceText(model: VideoModel) {
  const comp = optionComparison(model)
  if (!comp) return ''
  return `¥${officialAmountFormat.format(comp.reference.amount)}${comp.reference.unit === 'video' ? '/次' : '/秒'}`
}
function optionPriceValue(model: VideoModel) {
  const v = optionUnitRate(model)
  if (v === null) {
    if (resolvedQuoteState.value === 'pending') return '核对报价中'
    if (resolvedQuoteState.value === 'unavailable') return '报价暂不可用'
    return '价格待配置'
  }
  return pointsFormat.format(v)
}
function optionPriceMeta(model: VideoModel) {
  if (isAutomatic(model)) return '按次计费'
  if (isPerRequestVideoModel(model)) return '按次计费（4–30s 同价）'
  const curve = optionQuoteCurve(model)
  if (curve?.kind === 'base_plus_second') {
    return curve.stepAmount !== null
      ? `含${curve.minSeconds}秒 · 续秒+${pointsFormat.format(curve.stepAmount)}点`
      : `含${curve.minSeconds}秒起步`
  }
  if (curve?.kind === 'hybrid_ramp') {
    return `前段${pointsFormat.format(curve.shortPerSecond)}点/秒 · ≥${curve.switchAtSeconds}秒起续秒+${pointsFormat.format(curve.longStepAmount)}点/秒`
  }
  if (isAutoOptimalVideoModel(model)) return '自动择优'
  return '按秒计费'
}

function optionCapabilitySummary(model: VideoModel) {
  if (model.tags?.length || model.best_for || model.family || model.frame_ref_exclusive != null) {
    const parts = [durationBadge(model), ...(model.tags ?? []), model.best_for]
    if (videoReferenceLimit(model) > 0) parts.push(`最多 ${videoReferenceLimit(model)} 个参考素材`)
    else parts.push(model.supports_frames ? '首尾帧' : '纯文字')
    return parts.filter(Boolean).join(' · ')
  }
  switch (model.id) {
    case 'seedance-2.6':
      return `${durationBadge(model)} · 长片阶梯旗舰 · 越长越省`
    case 'seedance-2.6-jm':
      return `${durationBadge(model)} · 标准按秒 · 短片灵活`
    case 'seedance-2.6-flash':
      return `${durationBadge(model)} · 2.6 极速版 · 长片自动阶梯优惠`
    case 'seedance-2.5':
      return `${durationBadge(model)} · 旗舰满血 · 最高 1080P`
    case 'seedance-2.5-portrait':
      return `${durationBadge(model)} · 真人照片/人脸免审`
    case 'seedance-2.5-flash':
      return `${durationBadge(model)} · 极速高性价比 · 真人不卡脸`
    case 'seedance-2.5-flash-nv':
      return `${durationBadge(model)} · 轻量高速 · 不含参考视频`
    case 'seedance-2.0':
      return `${durationBadge(model)} · 经典 2.0 满血 · 真人不卡脸`
    case 'seedance-2.0-fast':
      return `${durationBadge(model)} · 2.0 快速出片 · 真人不卡脸`
    case 'seedance-2.0-mini':
      return `${durationBadge(model)} · 轻量低价 · 真人不卡脸`
    case 'kling-4.5':
      return `${durationBadge(model)} · 文生/首尾帧 · 最高 1080P`
    case 'kling-4.5-ref':
      return `${durationBadge(model)} · 最多 6 图参考 · 最高 1080P`
    case 'muse-video':
      return `${durationBadge(model)} · 音画同步 · 视频编辑/续拍`
  }
  const parts = [durationBadge(model)]
  if (model.supports_frames && model.max_references > 0) parts.push('首尾帧 · 全参多模态')
  else if (model.supports_frames) parts.push('首尾帧')
  else if (model.max_references > 0) parts.push(`最多 ${model.max_references} 个多模态素材`)
  else parts.push('纯文字')
  return parts.join(' · ')
}

function modelDescription(model: VideoModel): string {
  if (model.best_for || model.tags?.length || model.family) return model.best_for || model.tags?.join(' · ') || ''
  switch (model.id) {
    case 'seedance-2.5':
      return '旗舰满血版，画质与运镜表现最佳，最高支持 1080P 与 5–30 秒长视频；注意普通通道上传真人人脸照片可能触发审核拦截，若需上传真人照片请选用「真人人脸免审」或「2.5 Flash」。'
    case 'seedance-2.5-portrait':
      return '专为上传真人照片与人脸参考优化，原生真人不卡脸、不易触发审核拦截；适合口播、实拍人像、换装与多镜头人物一致性（支持 480P / 720P，5–30 秒，其中 720P 支持参考视频）。'
    case 'seedance-2.5-flash':
      return '2.5 极速高性价比版，出片更快、单价更低，同样支持原生真人人脸不卡脸；适合高频短视频创作、批量分镜与日常出片（支持 480P / 720P，5–30 秒，其中 480P 支持参考视频）。'
    case 'seedance-2.0':
      return '经典 2.0 满血版，叙事连贯、画面稳定，支持原生真人人脸不卡脸与图片/音频/视频多模态参考（720P，4–15 秒）。'
    case 'seedance-2.0-fast':
      return '2.0 快速版，生成速度更快、成本更低，支持原生真人人脸不卡脸；适合 4–15 秒短视频快速出片与多轮试稿（720P）。'
    case 'seedance-2.0-mini':
      return '2.0 轻量入门版，单价最低，支持原生真人人脸参考（支持图片与音频参考，不含参考视频）；适合 4–15 秒低预算草稿预览与大批量测试（480P / 720P）。'
    case 'minimax/h3':
      return 'MiniMax 海螺 H3，性价比高、动态自然流畅，适合日常短视频镜头与快速批量出片。'
    case 'kling-video-v3':
      return '可灵 3.0，擅长写实物理运动与首尾帧过渡控制，适合影视镜头与商业短片。'
    case 'kling-4.5':
      return '可灵 4.5 新一代旗舰模型，支持 4–45 秒超长镜头、480P / 1080P 六种画幅与文生 / 首尾帧（最多 2 张图），物理写实与运镜连贯性大幅提升。'
    case 'kling-4.5-ref':
      return '可灵 4.5 多图参考专版，支持 4–45 秒长镜头与最多 6 张有序参考图锁定角色、场景与服装一致性（480P / 1080P，起步价含 4 秒、越长单秒越划算）。'
    case 'muse-video':
      return 'Muse Video 2（720P / 24fps 原生音画同步），支持 4–30 秒单段长镜头、6 种画幅、多图/视频/音频/PDF 混合参考（@Image1 / @Video1 / @Audio1），并支持参考视频编辑与接尾帧续拍。'
    case 'wan/wan3.0-video':
    case 'wan/wan3.0-video-prime':
      return '通义万相 3.0，中文提示词理解准确、动态稳定，支持原生配音与长达 30 秒镜头生成。'
    case 'wan/wan2.7-t2v':
    case 'wan/wan2.7-i2v':
    case 'wan/wan2.7-r2v':
      return '通义万相 2.7 专项版，针对文生/图生/参考生视频优化，适合中文场景与产品镜头展示。'
    default:
      return ''
  }
}

function detailSubtitle(model: VideoModel) {
  const parts = [videoModelBrand(model), durationBadge(model)]
  if (supportsCombinedVideoMaterials(model)) {
    parts.push('首尾帧 + 参考素材可同传')
  } else {
    if (model.supports_frames) parts.push('支持首尾帧')
    if (model.max_references > 0) parts.push(`最多 ${model.max_references} 个参考素材`)
  }
  if (model.supports_seed) parts.push('支持 Seed')
  return parts.join(' · ')
}

function optionAccessibleLabel(model: VideoModel) {
  const cur = effectiveActiveModelId.value === model.id ? '当前模型，' : ''
  if (resolvedQuoteState.value !== 'verified' || optionUnitRate(model) === null) {
    return `${displayLabel(model)}，${cur}${optionCapabilitySummary(model)}，${optionPriceValue(model)}`
  }
  const tierPrefix = optionTierLabel(model) ? `${optionTierLabel(model)} ` : ''
  const disc = optionDiscount(model) ? `，${optionDiscount(model)}` : ''
  return `${displayLabel(model)}，${cur}${optionCapabilitySummary(model)}，${tierPrefix}${optionPriceValue(model)} ${optionUnitLabel(model)}（${optionPriceMeta(model)}）${disc}`
}

function durationCapability(model: VideoModel) {
  if (isAutomatic(model)) return '自动（最终长度以成片为准）'
  const b = durationBounds(model)
  return b ? `${b.min}–${b.max} 秒（可调）` : '未提供有效时长范围'
}

function sizeCapability(model: VideoModel) {
  if (model.resolutions?.length) {
    const ratios = model.ratios?.length ? `（${model.ratios.join(' · ')}）` : ''
    return model.resolutions.join(' · ').toUpperCase() + ratios
  }
  if (!model.sizes?.length) return '自动'
  if (model.id === 'seedance-2.5') return '480P · 720P · 1080P（6 种画幅）'
  if (model.id === 'seedance-2.5-portrait' || model.id === 'seedance-2.5-flash' || model.id === 'seedance-2.0-mini') {
    return '480P · 720P（6 种画幅）'
  }
  if (model.id === 'seedance-2.0' || model.id === 'seedance-2.0-fast') return '720P（6 种画幅）'
  if (model.id === 'kling-4.5' || model.id === 'kling-4.5-ref') return '480P · 1080P（6 种画幅）'
  if (model.id === 'wan/wan3.0-video') return '480P · 720P · 1080P（多画幅）'
  if (model.id === 'kling-video-v3') return '720P（16:9 · 9:16 · 1:1）'
  if (model.id === 'muse-video') return `720P（${model.sizes.join(' · ')}）`
  if (model.id === 'minimax/h3' || model.id === 'minimax/h3-fast') return '720P（16:9 · 9:16 · 1:1 · 4:3 · 21:9）'
  return model.sizes.map(s => s.replace(/x/i, ' × ')).join(' · ')
}

function materialCapability(model: VideoModel) {
  if (hasVideoReferenceLimits(model) && videoReferenceLimit(model) > 0) {
    const names = { image: '图', video: '视频', audio: '音频', file: 'PDF' }
    const limits = videoReferenceKinds(model).map(kind => `${videoReferenceLimit(model, kind)} ${names[kind]}`)
    const modes = !model.supports_frames ? '参考素材' : supportsCombinedVideoMaterials(model) ? '支持首尾帧与参考素材同传' : '首尾帧与参考素材二选一'
    return `${modes}（最多 ${limits.join(' / ')}）`
  }
  const caps: string[] = []
  if (model.supports_frames) caps.push('首帧 / 尾帧（图片）')
  if (model.max_references > 0) {
    const kinds: readonly VideoReferenceKind[] = model.reference_kinds?.length ? model.reference_kinds : ['image']
    const names: Record<VideoReferenceKind, string> = { image: '图片', video: '视频', audio: '音频', file: 'PDF' }
    caps.push(`有序参考（${kinds.map(k => names[k]).join('/')}，最多 ${model.max_references} 个）`)
  }
  return caps.join('；') || '纯文字生成'
}

function optionCapability(model: VideoModel) {
  const opts: string[] = []
  if (model.supports_seed) opts.push('随机种子 Seed')
  if (model.supports_audio === true) opts.push('原生配音')
  if (model.supports_watermark === true) opts.push('水印开关')
  if (model.supports_prompt_extend === true) opts.push('提示词扩展')
  if (model.muse_options) {
    if (model.muse_options.video_modes?.length) opts.push('参考视频编辑/续拍')
    opts.push('原生画布', '画质意图', '等待上限', '补充描述')
  }
  return opts.join('、') || '标准生成参数'
}

function priceCapability(model: VideoModel) {
  const v = optionUnitRate(model)
  if (v === null) {
    if (resolvedQuoteState.value === 'pending') return '正在核对最新报价…'
    if (resolvedQuoteState.value === 'unavailable') return '暂时无法核对报价，请刷新后确认'
    return '未下发有效报价'
  }
  const curve = optionQuoteCurve(model)
  const tier = optionTierLabel(model)
  const scope = tier ? `${tier}，` : ''
  if (curve?.kind === 'base_plus_second') {
    const stepText = curve.stepAmount !== null ? `，超出每秒 +${pointsFormat.format(curve.stepAmount)} 点` : ''
    return `起步 ${pointsFormat.format(curve.baseAmount)} 点（含 ${curve.minSeconds} 秒）${stepText}（${scope}越长单秒越划算，按确认总价结算）`
  }
  if (curve?.kind === 'hybrid_ramp') {
    return `${scope}≤${curve.switchAtSeconds - 1} 秒按 ${pointsFormat.format(curve.shortPerSecond)} 点/秒，≥${curve.switchAtSeconds} 秒起享长片阶梯（${curve.switchAtSeconds} 秒 ${pointsFormat.format(curve.switchAmount)} 点，后续每秒仅 +${pointsFormat.format(curve.longStepAmount)} 点）`
  }
  const pts = `${pointsFormat.format(v)} ${optionUnitLabel(model)}`
  if (isAutomatic(model)) return `${pts}（按次计费，以成片为准）`
  if (isPerRequestVideoModel(model)) return `${pts}（按次计费，4–30 秒同价，完成后按确认单次价结算）`
  if (isCCVideoModel(model)) {
    return tier ? `${pts}（${tier}，按所选秒数计费，成功后按确认总价结算）` : `${pts}（按所选秒数计费，成功后按确认总价结算）`
  }
  if (isAutoOptimalVideoModel(model)) {
    return tier ? `折合 ${pts}（${tier}，按时长自动择优，按确认总价结算）` : `折合 ${pts}（按时长自动择优，按确认总价结算）`
  }
  return tier ? `${pts}（${tier}，按核实秒数结算）` : `${pts}（按核实秒数结算）`
}

const filteredModels = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return props.models
  return props.models.filter(item =>
    [videoModelBrand(item), displayLabel(item), item.id, ...(item.tags ?? []), durationBadge(item), modelDescription(item), materialCapability(item), optionCapability(item)]
      .join(' ').toLowerCase().includes(q),
  )
})

const brandGroups = computed(() => {
  const map = new Map<string, VideoModel[]>()
  for (const item of filteredModels.value) {
    const brand = videoModelBrand(item)
    const list = map.get(brand)
    if (list) list.push(item)
    else map.set(brand, [item])
  }
  return Array.from(map.entries()).map(([name, models]) => {
    const theme = videoBrandTheme(name, models)
    return { name, theme, meta: getModelThemeMeta(theme), models }
  })
})

const activeBrandName = computed(() => {
  if (brandGroups.value.some(g => g.name === selectedBrand.value)) return selectedBrand.value
  return brandGroups.value[0]?.name || ''
})

const visibleModels = computed(() =>
  brandGroups.value.find(g => g.name === activeBrandName.value)?.models ?? [],
)

function onBrandHover(name: string) {
  if (!infoPinned.value) selectedBrand.value = name
}

function selectBrand(name: string) {
  closeInfo()
  selectedBrand.value = name
}

watch(visibleModels, list => {
  if (isOpen.value && infoId.value && !list.some(i => i.id === infoId.value)) closeInfo()
})

function onWindowResize() {
  if (isOpen.value && opener) menuPos.value = computeMenuPos(opener)
}
function onWindowKeydown(e: KeyboardEvent) {
  if (!isOpen.value || e.key !== 'Escape') return
  e.preventDefault()
  if (infoId.value) { closeInfo(true); return }
  close()
}

function onMenuClick(event: MouseEvent) {
  const target = event.target instanceof Node ? event.target : null
  if (infoId.value && target && !popoverEl.value?.contains(target) && !(target instanceof Element && target.closest('.mp-info-wrap'))) {
    closeInfo()
  }
}

function pickModel(model: VideoModel) {
  close()
  emit('choose', model)
}

function close() {
  if (!isOpen.value) return
  closeInfo()
  isOpen.value = false
  window.removeEventListener('resize', onWindowResize)
  window.removeEventListener('keydown', onWindowKeydown)
  const trigger = opener
  opener = undefined
  if (trigger?.isConnected) trigger.focus()
}

async function open(model: VideoModel | null, trigger: HTMLElement) {
  if (isOpen.value && opener === trigger) { close(); return }
  opener = trigger
  query.value = ''
  closeInfo()
  const targetModel = model ?? props.models.find(m => m.id === props.selectedModelId) ?? null
  activeModelId.value = targetModel?.id || ''
  selectedBrand.value = targetModel ? videoModelBrand(targetModel) : ''
  menuPos.value = computeMenuPos(trigger)
  isOpen.value = true
  window.addEventListener('resize', onWindowResize)
  window.addEventListener('keydown', onWindowKeydown)
  await nextTick()
  searchInput.value?.focus()
}

function onKeydown(event: KeyboardEvent) {
  if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key) || !visibleModels.value.length) return
  const items = Array.from(menuEl.value?.querySelectorAll<HTMLButtonElement>('[role="option"]') ?? [])
  if (!items.length) return
  const idx = items.findIndex(el => el === document.activeElement)
  event.preventDefault()
  const next = event.key === 'Home' ? 0
    : event.key === 'End' ? items.length - 1
      : idx < 0 ? (event.key === 'ArrowDown' ? 0 : items.length - 1)
        : (idx + (event.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length
  items[next]?.focus()
}

onBeforeUnmount(() => {
  clearInfoLeaveTimer()
  detachExternalInfoListeners()
  window.removeEventListener('resize', onWindowResize)
  window.removeEventListener('keydown', onWindowKeydown)
})

defineExpose({ open, close, isOpen, infoId, hoverInfo, leaveInfo, toggleInfo, closeInfo })
</script>
