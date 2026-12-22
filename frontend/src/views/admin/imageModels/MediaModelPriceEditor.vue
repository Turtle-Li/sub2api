<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { getById, update } from '@/api/admin/groups'
import type { AdminGroup } from '@/types'
import { extractApiErrorCode, extractApiErrorMessage } from '@/utils/apiError'
import {
  isCCVideoTarget as isCCPriceTarget,
  priceTargetTiers,
  isMuseVideoModelId,
  readMediaGroupPrice,
  type MediaGroupPrice,
  type MediaPriceTarget,
  type MuseVideoBillingMode,
} from './mediaGroupPrice'

const props = defineProps<{
  target: MediaPriceTarget
  label: string
}>()

const emit = defineEmits<{
  saved: [group: AdminGroup]
  cancel: []
}>()

const DISCARD_DRAFT_CONFIRM = '当前本站配置价有未保存修改，确定放弃并离开吗？'

const fieldIdPrefix = useId()
const loadedGroup = ref<AdminGroup | null>(null)
const draftInputs = ref<Record<string, string>>({})
const editedTiers = ref<Set<string>>(new Set())
const museBillingMode = ref<MuseVideoBillingMode>('per_second')
const museBillingModeEdited = ref(false)
const draftTargetKey = ref<string | null>(null)
const loading = ref(false)
const saving = ref(false)
const conflict = ref(false)
const error = ref('')
const reloadNotice = ref('')
const savedMessage = ref('')

let loadSeq = 0
let unmounted = false

const targetKey = computed(() =>
  [
    props.target.groupId,
    props.target.kind,
    props.target.id,
    props.target.storage,
    priceTargetTiers(props.target).join('\0'),
  ].join('\u001f'),
)

const hasValidGroup = computed(
  () => Number.isSafeInteger(props.target.groupId) && props.target.groupId > 0,
)

const priceConfig = computed<MediaGroupPrice | null>(() =>
  loadedGroup.value ? readMediaGroupPrice(loadedGroup.value, props.target) : null,
)

const editableConfig = computed(() => (priceConfig.value?.editable ? priceConfig.value : null))

const tiers = computed<readonly string[]>(() =>
  editableConfig.value ? Object.keys(editableConfig.value.values) : [],
)

const isCCVideoTarget = computed(
  () => isCCPriceTarget(props.target),
)

const isMuseVideoTarget = computed(
  () => props.target.kind === 'video' && isMuseVideoModelId(props.target.id),
)

const effectiveCurrency = computed(() => {
  const config = editableConfig.value
  if (!config) return 'USD'
  if (!isMuseVideoTarget.value) return config.currency
  if (museBillingMode.value === 'per_request') return 'CNY'
  return config.billingMode === 'per_second' ? config.currency : 'USD'
})

interface CCUpstreamCostTier {
  readonly perSecondCost?: number
  readonly perRequestCost?: number
  readonly refVideoRequestCost?: number
  readonly maxRequestCost?: number
  readonly activeSkuCount?: number
}

const isCCBasePlusStepTarget = computed(
  () => isCCVideoTarget.value && tiers.value.some((tier) => tier.endsWith(':base') || tier.endsWith(':step')),
)

function tierDisplayLabel(tier: string): string {
  if (isMuseVideoTarget.value) {
    return museBillingMode.value === 'per_request' ? 'Muse · 按次售价（4–30s 同价）' : 'Muse · 720P 按秒售价（4–30s）'
  }
  if (!isCCVideoTarget.value) return tier
  const [resolution, kind] = tier.split(':')
  const min = props.target.upstreamRouting?.min_seconds || props.target.min_seconds
  const label = resolution.toUpperCase()
  if (kind === 'base') return `${label} · 起步价（${min ? `含最短 ${min} 秒` : '含最短时长'}）`
  if (kind === 'step') return `${label} · 续秒加价（${min ? `第 ${min + 1} 秒起每秒` : '超出最短时长后每秒'}）`
  return kind ? tier : `${label} · 按秒售价`
}

function tierUnitLabel(tier: string): string {
  if (props.target.kind === 'image') return '每张'
  if (isMuseVideoTarget.value) {
    return museBillingMode.value === 'per_request' ? '每次' : '每计费秒'
  }
  if (tier.endsWith(':base')) return '起（含最短时长）'
  if (tier.endsWith(':step')) return '每续秒'
  if (tier.endsWith(':request')) return '每次'
  return '每计费秒'
}

const unitLabel = computed(() => {
  if (props.target.kind === 'image') return '每张'
  if (isMuseVideoTarget.value) {
    return museBillingMode.value === 'per_request' ? '每次（4–30 秒固定价）' : '每计费秒（4–30 秒）'
  }
  if (isCCBasePlusStepTarget.value) return '起步价 + 续秒加价'
  return '每计费秒'
})

const musePricePreview = computed(() => {
  if (!isMuseVideoTarget.value) return ''
  const primaryTier = tiers.value[0]
  if (!primaryTier) return ''
  const val = parsePositivePrice(draftInputs.value[primaryTier] ?? '')
  if (val === null) return ''
  if (museBillingMode.value === 'per_request') {
    return `1× 实付预览：4s / 6s / 15s / 30s 均固定 ${formatPreviewPrice(val)} 点/次`
  }
  return `1× 实付预览：4s = ${formatPreviewPrice(val * 4)} 点 · 6s = ${formatPreviewPrice(val * 6)} 点 · 15s = ${formatPreviewPrice(val * 15)} 点 · 30s = ${formatPreviewPrice(val * 30)} 点`
})

function formatPreviewPrice(amount: number): string {
  return amount < 0.01 ? amount.toFixed(4).replace(/0+$/, '') : amount.toFixed(2)
}

interface CCProfitPreviewRow {
  readonly key: string
  readonly label: string
  readonly routing: string
  readonly suggestedPrice?: string
  readonly summary: string
  readonly warning?: string
}

const ccEffectiveRouting = computed(() => {
  if (!isCCVideoTarget.value) return null
  const live = props.target.upstreamRouting
  if (live?.live && live.tiers && Number.isSafeInteger(live.min_seconds) && Number.isSafeInteger(live.max_seconds) &&
      live.min_seconds > 0 && live.max_seconds >= live.min_seconds && live.max_seconds <= 600) {
    const tiersMap: Record<string, CCUpstreamCostTier> = {}
    for (const [tierKey, info] of Object.entries(live.tiers)) {
      if (!info || !(info.active_sku_count >= 0)) continue
      const costs = [info.per_second_cost, info.per_request_cost, info.ref_video_request_cost, info.max_request_cost]
      if (costs.some(cost => cost !== undefined && (!Number.isFinite(cost) || cost <= 0))) continue
      tiersMap[tierKey] = {
        perSecondCost: info.per_second_cost,
        perRequestCost: info.per_request_cost,
        refVideoRequestCost: info.ref_video_request_cost,
        maxRequestCost: info.max_request_cost,
        activeSkuCount: info.active_sku_count,
      }
    }
    return {
      removedSkus: live.removed_skus ?? [],
      minSeconds: live.min_seconds,
      maxSeconds: live.max_seconds,
      tiers: tiersMap,
    }
  }
  return null
})

function roundUpCent(value: number): number {
  return Math.ceil(value * 100 - 1e-9) / 100
}

function roundUpTenth(value: number): number {
  return Math.ceil(value * 10 - 1e-9) / 10
}

const CC_MIN_MARKUP_FLOOR = 0.3

function recommendedBaseAndStep(
  up: CCUpstreamCostTier,
  minSeconds: number,
  maxSeconds: number,
): { base: number; step: number } {
  const req = up.perRequestCost ?? 0
  const ref = up.refVideoRequestCost ?? req
  const worst = Math.max(req, ref, up.maxRequestCost ?? req)
  const base = roundUpTenth(Math.max(req * 1.8, worst * (1 + CC_MIN_MARKUP_FLOOR)))
  const span = Math.max(1, maxSeconds - minSeconds)
  const step = Math.max(0.05, roundUpCent((0.7 * req) / span))
  return { base, step }
}

const ccSuggestedDrafts = computed<Record<string, number>>(() => {
  if (!isCCVideoTarget.value || !ccEffectiveRouting.value) return {}
  const spec = ccEffectiveRouting.value
  const out: Record<string, number> = {}
  const resolutions = Array.from(new Set(tiers.value.map((tier) => tier.split(':')[0])))
  for (const res of resolutions) {
    const up = spec.tiers[res]
    if (!up || up.activeSkuCount === 0) continue
    const hasPerSecField = tiers.value.includes(res)
    const hasRampFields = tiers.value.includes(`${res}:base`) && tiers.value.includes(`${res}:step`)
    if (hasPerSecField && hasRampFields && up.perSecondCost !== undefined && up.perRequestCost !== undefined) {
      const perSec = roundUpCent(up.perSecondCost * 1.8)
      const rec = recommendedBaseAndStep(up, spec.minSeconds, spec.maxSeconds)
      out[res] = perSec
      out[`${res}:base`] = rec.base
      out[`${res}:step`] = Math.min(rec.step, Math.max(0.01, Number((perSec - 0.01).toFixed(2))))
    } else if (hasRampFields && up.perRequestCost !== undefined) {
      const rec = recommendedBaseAndStep(up, spec.minSeconds, spec.maxSeconds)
      out[`${res}:base`] = rec.base
      out[`${res}:step`] = rec.step
    } else if (hasPerSecField && up.perSecondCost !== undefined) {
      out[res] = roundUpCent(up.perSecondCost * 1.8)
    }
  }
  return out
})

const hasCCSuggestedDrafts = computed(() => Object.keys(ccSuggestedDrafts.value).length > 0)

function applyCCSuggestedPrices() {
  for (const [tier, value] of Object.entries(ccSuggestedDrafts.value)) {
    onTierInput(tier, value.toFixed(2))
  }
}

const ccProfitPreviews = computed<CCProfitPreviewRow[]>(() => {
  if (!isCCVideoTarget.value || !editableConfig.value || !ccEffectiveRouting.value) return []
  const spec = ccEffectiveRouting.value
  const symbol = editableConfig.value.currency === 'CNY' ? '¥' : '$'
  const resolutions = Array.from(new Set(tiers.value.map((tier) => tier.split(':')[0])))
  return resolutions
    .map((res) => {
      const up = spec.tiers[res]
      const usesPerSec = tiers.value.includes(res)
      const usesPair = tiers.value.includes(`${res}:base`) && tiers.value.includes(`${res}:step`)
      if (!up || (up.activeSkuCount !== 0 && up.perRequestCost === undefined && (usesPair || up.perSecondCost === undefined))) {
        return { key: res, label: res.toUpperCase(), routing: '暂无实时成本', summary: '无法估算该档位的毛利。' }
      }
      if (up.activeSkuCount === 0) {
        return {
          key: res,
          label: res.toUpperCase(),
          routing: '内部调度：当前无在架上游通道',
          summary: '上游通道已全部下架，系统已自动暂停该清晰度报价',
          warning: '该清晰度暂无可用上游通道，请联系渠道确认上架状态。',
        }
      }
      if (usesPerSec && usesPair && up.perSecondCost !== undefined && up.perRequestCost !== undefined) {
        const recPerSec = roundUpCent(up.perSecondCost * 1.8)
        const recRamp = recommendedBaseAndStep(up, spec.minSeconds, spec.maxSeconds)
        const recStep = Math.min(recRamp.step, Math.max(0.01, Number((recPerSec - 0.01).toFixed(2))))
        const routing = `内部调度：混合缓坡（按秒 ${symbol}${formatPreviewPrice(up.perSecondCost)}/s + 按次 ${symbol}${formatPreviewPrice(up.perRequestCost)}/次）`
        const suggestedPrice = `推荐混合缓坡：${symbol}${formatPreviewPrice(recPerSec)}/s，长片 ${symbol}${formatPreviewPrice(recRamp.base)} + ${symbol}${formatPreviewPrice(recStep)}/s`
        const perSecInput = parsePositivePrice(draftInputs.value[res] ?? '')
        const baseInput = parsePositivePrice(draftInputs.value[`${res}:base`] ?? '')
        const stepInput = parsePositivePrice(draftInputs.value[`${res}:step`] ?? '')
        if (perSecInput === null || baseInput === null || stepInput === null) {
          return { key: res, label: res.toUpperCase(), routing, suggestedPrice, summary: '混合缓坡须同时填写按秒单价、起步价与续秒加价。' }
        }
        const priceAt = (sec: number) => Math.min(perSecInput * sec, baseInput + Math.max(0, sec - spec.minSeconds) * stepInput)
        const costAt = (sec: number) => Math.min(up.perSecondCost! * sec, up.perRequestCost!)
        const midSec = Math.min(spec.maxSeconds, Math.max(spec.minSeconds, 20))
        const minRev = priceAt(spec.minSeconds)
        const midRev = priceAt(midSec)
        const maxRev = priceAt(spec.maxSeconds)
        const minCost = costAt(spec.minSeconds)
        const maxCost = costAt(spec.maxSeconds)
        let warning: string | undefined
        if (stepInput >= perSecInput) {
          warning = `续秒加价 ${symbol}${formatPreviewPrice(stepInput)} 必须严格低于按秒单价 ${symbol}${formatPreviewPrice(perSecInput)}。`
        } else {
          for (let s = spec.minSeconds; s <= spec.maxSeconds; s++) {
            const rev = priceAt(s)
            const c = costAt(s)
            if (rev < c) {
              warning = `${s}s 售价 ${symbol}${formatPreviewPrice(rev)} 低于上游成本 ${symbol}${formatPreviewPrice(c)}，存在倒挂亏损。`
              break
            }
            if (rev < c * (1 + CC_MIN_MARKUP_FLOOR)) {
              warning = `${s}s 售价 ${symbol}${formatPreviewPrice(rev)} 低于 30% 防倒挂硬地板（成本 ${symbol}${formatPreviewPrice(c)}）。`
              break
            }
          }
        }
        return {
          key: res,
          label: res.toUpperCase(),
          routing: `${routing}（1× 基础倍率参考）`,
          suggestedPrice,
          summary: `混合缓坡实付 ${spec.minSeconds}s ${symbol}${formatPreviewPrice(minRev)} · ${midSec}s ${symbol}${formatPreviewPrice(midRev)} · ${spec.maxSeconds}s ${symbol}${formatPreviewPrice(maxRev)} · 毛利 ${symbol}${formatPreviewPrice(minRev - minCost)} → ${symbol}${formatPreviewPrice(maxRev - maxCost)}`,
          warning,
        }
      }
      if (usesPair && up.perRequestCost !== undefined) {
        const reqCost = up.perRequestCost
        const worstCost = Math.max(reqCost, up.refVideoRequestCost ?? reqCost, up.maxRequestCost ?? reqCost)
        const rec = recommendedBaseAndStep(up, spec.minSeconds, spec.maxSeconds)
        const routing = worstCost > reqCost
          ? `内部调度：${spec.minSeconds}–${spec.maxSeconds}s 按次（常规 ${symbol}${formatPreviewPrice(reqCost)}，含参考视频/全画幅最高 ${symbol}${formatPreviewPrice(worstCost)}）`
          : `内部调度：${spec.minSeconds}–${spec.maxSeconds}s 统一按次（${symbol}${formatPreviewPrice(reqCost)}/次）`
        const extraMax = spec.maxSeconds - spec.minSeconds
        const recMaxTotal = rec.base + extraMax * rec.step
        const suggestedPrice = `推荐起步 ${symbol}${formatPreviewPrice(rec.base)}（含 ${spec.minSeconds}s）+ 续秒 ${symbol}${formatPreviewPrice(rec.step)}/s → ${spec.maxSeconds}s 合计 ${symbol}${formatPreviewPrice(recMaxTotal)}`
        const baseInput = parsePositivePrice(draftInputs.value[`${res}:base`] ?? '')
        const stepInput = parsePositivePrice(draftInputs.value[`${res}:step`] ?? '')
        if (baseInput === null || stepInput === null) {
          return {
            key: res,
            label: res.toUpperCase(),
            routing,
            suggestedPrice,
            summary: baseInput === null && stepInput === null
              ? '未配置起步价与续秒加价（该清晰度不可报价）'
              : '起步价与续秒加价须成对填写后才生效',
            warning: baseInput !== null || stepInput !== null
              ? '请同时补全起步价和续秒加价，否则该清晰度不会对用户报价。'
              : undefined,
          }
        }
        const midSec = Math.min(spec.maxSeconds, Math.max(spec.minSeconds, 10))
        const midRev = baseInput + (midSec - spec.minSeconds) * stepInput
        const maxRev = baseInput + extraMax * stepInput
        const minProfit = baseInput - reqCost
        const maxProfit = maxRev - reqCost
        let warning: string | undefined
        if (baseInput < reqCost) {
          warning = `${spec.minSeconds}s 起步价 ${symbol}${formatPreviewPrice(baseInput)} 低于上游按次成本 ${symbol}${formatPreviewPrice(reqCost)}，短时长会亏损（建议 ≥ ${symbol}${formatPreviewPrice(rec.base)}）`
        } else if (baseInput < worstCost) {
          warning = `含参考视频/非核心画幅最高成本为 ${symbol}${formatPreviewPrice(worstCost)}，当前 ${spec.minSeconds}s 起步价 ${symbol}${formatPreviewPrice(baseInput)} 在该场景会微亏（建议 ≥ ${symbol}${formatPreviewPrice(worstCost)}）`
        } else if (baseInput < worstCost * (1 + CC_MIN_MARKUP_FLOOR)) {
          warning = `${spec.minSeconds}s 起步价 ${symbol}${formatPreviewPrice(baseInput)} 低于 30% 防倒挂硬地板（最坏成本 ${symbol}${formatPreviewPrice(worstCost)}，建议 ≥ ${symbol}${formatPreviewPrice(roundUpTenth(worstCost * (1 + CC_MIN_MARKUP_FLOOR)))}）`
        }
        return {
          key: res,
          label: res.toUpperCase(),
          routing,
          suggestedPrice,
          summary: `用户实付 ${spec.minSeconds}s ${symbol}${formatPreviewPrice(baseInput)} · ${midSec}s ${symbol}${formatPreviewPrice(midRev)} · ${spec.maxSeconds}s ${symbol}${formatPreviewPrice(maxRev)} · 常规毛利 ${symbol}${formatPreviewPrice(minProfit)} → ${symbol}${formatPreviewPrice(maxProfit)}`,
          warning,
        }
      }
      const userPerSec = parsePositivePrice(draftInputs.value[res] ?? '')
      let firstReqSec: number | null = null
      if (up.perSecondCost !== undefined && up.perRequestCost !== undefined) {
        for (let s = spec.minSeconds; s <= spec.maxSeconds; s++) {
          if (up.perRequestCost < Number((up.perSecondCost * s).toFixed(8))) {
            firstReqSec = s
            break
          }
        }
      }
      const upstreamCostAt = (sec: number): number => {
        const secCost = up.perSecondCost !== undefined ? up.perSecondCost * sec : Infinity
        const reqCost = up.perRequestCost !== undefined ? up.perRequestCost : Infinity
        return Math.min(secCost, reqCost)
      }
      const routing = up.perSecondCost !== undefined && up.perRequestCost !== undefined
        ? (firstReqSec !== null && firstReqSec > spec.minSeconds
          ? `内部调度：${spec.minSeconds}–${firstReqSec - 1}s 按秒(${symbol}${formatPreviewPrice(up.perSecondCost)}/s)，${firstReqSec}–${spec.maxSeconds}s 切按次(${symbol}${formatPreviewPrice(up.perRequestCost)})`
          : `内部调度：${spec.minSeconds}–${spec.maxSeconds}s 按秒(${symbol}${formatPreviewPrice(up.perSecondCost)}/s)`)
        : up.perSecondCost !== undefined
          ? `内部调度：${spec.minSeconds}–${spec.maxSeconds}s 走按秒(${symbol}${formatPreviewPrice(up.perSecondCost)}/s)`
          : `内部调度：${spec.minSeconds}–${spec.maxSeconds}s 走按次(${symbol}${formatPreviewPrice(up.perRequestCost ?? 0)}/次${up.refVideoRequestCost && up.refVideoRequestCost !== up.perRequestCost ? `，含参考视频 ${symbol}${formatPreviewPrice(up.refVideoRequestCost)}` : ''})`
      const minCost = upstreamCostAt(spec.minSeconds)
      const maxCost = upstreamCostAt(spec.maxSeconds)
      const breakeven = minCost / spec.minSeconds
      const suggested = up.perSecondCost !== undefined
        ? roundUpCent(up.perSecondCost * 1.8)
        : roundUpCent(breakeven * 1.3)
      const suggestedPrice = up.perSecondCost !== undefined
        ? `约 80% 加价参考：${symbol}${formatPreviewPrice(suggested)}/s`
        : `${spec.minSeconds}s 保本 ≥ ${symbol}${formatPreviewPrice(roundUpCent(breakeven))}/s（参考 ${symbol}${formatPreviewPrice(suggested)}/s）`
      if (userPerSec === null) {
        return {
          key: res,
          label: res.toUpperCase(),
          routing,
          suggestedPrice,
          summary: '未配置每秒售价（该档位不可报价）',
        }
      }
      const minRev = userPerSec * spec.minSeconds
      const maxRev = userPerSec * spec.maxSeconds
      const minProfit = minRev - minCost
      const maxProfit = maxRev - maxCost
      const warning = minProfit < 0
        ? `${spec.minSeconds}s 售价 ${symbol}${formatPreviewPrice(minRev)} 低于上游成本 ${symbol}${formatPreviewPrice(minCost)}（建议 ≥ ${symbol}${formatPreviewPrice(roundUpCent(breakeven * (1 + CC_MIN_MARKUP_FLOOR)))}/s）`
        : minRev < minCost * (1 + CC_MIN_MARKUP_FLOOR)
          ? `${spec.minSeconds}s 售价 ${symbol}${formatPreviewPrice(minRev)} 低于 30% 防倒挂硬地板（上游成本 ${symbol}${formatPreviewPrice(minCost)}，建议 ≥ ${symbol}${formatPreviewPrice(roundUpCent(breakeven * (1 + CC_MIN_MARKUP_FLOOR)))}/s）`
          : undefined
      return {
        key: res,
        label: res.toUpperCase(),
        routing,
        suggestedPrice,
        summary: `用户实付 ${spec.minSeconds}s ${symbol}${formatPreviewPrice(minRev)} → ${spec.maxSeconds}s ${symbol}${formatPreviewPrice(maxRev)} · 毛利 ${symbol}${formatPreviewPrice(minProfit)} → ${symbol}${formatPreviewPrice(maxProfit)}`,
        warning,
      }
    })
})

const storageLabel = computed(() =>
  props.target.storage === 'video_model_prices' ? '分组视频模型价表' : '分组精确价卡',
)

function parsePositivePrice(raw: string): number | null {
  const trimmed = raw.trim()
  if (!trimmed) return null
  if (!/^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/.test(trimmed)) return null
  const parsed = Number(trimmed)
  return Number.isFinite(parsed) && parsed > 0 ? parsed : null
}

function isSameAsServerValue(raw: string, serverVal: number | null): boolean {
  const trimmed = raw.trim()
  if (serverVal === null) return trimmed === ''
  const parsed = parsePositivePrice(trimmed)
  return parsed !== null && parsed === serverVal
}

function isGroupChangedConflict(cause: unknown): boolean {
  if (!cause || typeof cause !== 'object') return false
  const err = cause as {
    status?: unknown
    reason?: unknown
    error?: unknown
    response?: { status?: unknown; data?: { reason?: unknown; error?: unknown } }
  }
  const status = err.status ?? err.response?.status
  const code = extractApiErrorCode(cause)
  const reason = err.reason ?? err.response?.data?.reason
  const errorText = err.error ?? err.response?.data?.error
  return (
    status === 409 ||
    code === 'GROUP_CHANGED' ||
    reason === 'GROUP_CHANGED' ||
    errorText === 'GROUP_CHANGED'
  )
}

function inputId(tier: string): string {
  return `${fieldIdPrefix}-${tier.replace(/[^a-zA-Z0-9_-]/g, '_')}`
}

const tierValidationErrors = computed<Record<string, string>>(() => {
  const config = editableConfig.value
  if (!config) return {}
  const errors: Record<string, string> = {}
  for (const tier of tiers.value) {
    const raw = draftInputs.value[tier] ?? ''
    const trimmed = raw.trim()
    const serverVal = config.values[tier] ?? null
    if (trimmed === '') {
      if (serverVal !== null) {
        errors[tier] = '已配置档位不能为空，请输入大于 0 的有限数字。'
      }
      continue
    }
    if (parsePositivePrice(trimmed) === null) {
      errors[tier] = '请输入大于 0 的有限数字。'
    }
  }
  if (isCCBasePlusStepTarget.value) {
    const resolutions = Array.from(new Set(tiers.value.map((tier) => tier.split(':')[0])))
    for (const res of resolutions) {
      const baseKey = `${res}:base`
      const stepKey = `${res}:step`
      if (!tiers.value.includes(baseKey) || !tiers.value.includes(stepKey)) continue
      const baseFilled = (draftInputs.value[baseKey] ?? '').trim() !== ''
      const stepFilled = (draftInputs.value[stepKey] ?? '').trim() !== ''
      if (baseFilled && !stepFilled && !errors[stepKey]) {
        errors[stepKey] = '起步价与续秒加价须成对配置。'
      } else if (!baseFilled && stepFilled && !errors[baseKey]) {
        errors[baseKey] = '起步价与续秒加价须成对配置。'
      } else if (baseFilled && stepFilled && tiers.value.includes(res)) {
        const perSecVal = parsePositivePrice(draftInputs.value[res] ?? '')
        const stepVal = parsePositivePrice(draftInputs.value[stepKey] ?? '')
        if (perSecVal !== null && stepVal !== null && stepVal >= perSecVal && !errors[stepKey]) {
          errors[stepKey] = '混合缓坡模式下，续秒加价必须严格低于按秒单价。'
        }
      }
    }
  }
  return errors
})

const validEdits = computed<Record<string, number> | null>(() => {
  const config = editableConfig.value
  if (!config || Object.keys(tierValidationErrors.value).length > 0) return null
  const edits: Record<string, number> = {}
  for (const tier of tiers.value) {
    if (!editedTiers.value.has(tier)) continue
    const parsed = parsePositivePrice(draftInputs.value[tier] ?? '')
    if (parsed === null) return null
    edits[tier] = parsed
  }
  return edits
})

const updatePayload = computed(() => {
  const config = editableConfig.value
  if (!config || !validEdits.value) return null
  return config.buildUpdate(
    validEdits.value,
    isMuseVideoTarget.value ? { billingMode: museBillingMode.value } : undefined,
  )
})

const hasPendingEdits = computed(
  () => draftTargetKey.value === targetKey.value && (editedTiers.value.size > 0 || museBillingModeEdited.value),
)

const preservedDraftEntries = computed(() => {
  if (!hasPendingEdits.value) return []
  return priceTargetTiers(props.target)
    .filter(
      (tier) =>
        editedTiers.value.has(tier) &&
        Object.prototype.hasOwnProperty.call(draftInputs.value, tier),
    )
    .map((tier) => ({
      tier,
      value: draftInputs.value[tier] ?? '',
    }))
})

const canSave = computed(
  () =>
    hasValidGroup.value &&
    !loading.value &&
    !saving.value &&
    !conflict.value &&
    editableConfig.value !== null &&
    updatePayload.value !== null,
)

function applyLoadedGroup(group: AdminGroup, preserveEdited: boolean): MediaGroupPrice {
  loadedGroup.value = group
  const nextConfig = readMediaGroupPrice(group, props.target)
  const canPreserve = preserveEdited && hasPendingEdits.value
  if (!nextConfig.editable) {
    if (canPreserve) {
      const preservedDrafts: Record<string, string> = {}
      const preservedEdited = new Set<string>()
      for (const tier of priceTargetTiers(props.target)) {
        if (
          editedTiers.value.has(tier) &&
          Object.prototype.hasOwnProperty.call(draftInputs.value, tier)
        ) {
          preservedDrafts[tier] = draftInputs.value[tier] ?? ''
          preservedEdited.add(tier)
        }
      }
      draftInputs.value = preservedDrafts
      editedTiers.value = preservedEdited
      draftTargetKey.value = preservedEdited.size > 0 ? targetKey.value : null
    } else {
      draftInputs.value = {}
      editedTiers.value = new Set()
      draftTargetKey.value = null
    }
    return nextConfig
  }
  const nextDrafts: Record<string, string> = {}
  const nextEdited = new Set<string>()
  for (const tier of Object.keys(nextConfig.values)) {
    const serverVal = nextConfig.values[tier] ?? null
    if (
      canPreserve &&
      editedTiers.value.has(tier) &&
      Object.prototype.hasOwnProperty.call(draftInputs.value, tier)
    ) {
      const localRaw = draftInputs.value[tier] ?? ''
      nextDrafts[tier] = localRaw
      if (!isSameAsServerValue(localRaw, serverVal)) {
        nextEdited.add(tier)
      }
    } else {
      nextDrafts[tier] = serverVal === null ? '' : String(serverVal)
    }
  }
  const serverMode: MuseVideoBillingMode = nextConfig.billingMode ?? 'per_second'
  if (isMuseVideoTarget.value) {
    if (canPreserve && museBillingModeEdited.value) {
      museBillingModeEdited.value = museBillingMode.value !== serverMode
    } else {
      museBillingMode.value = serverMode
      museBillingModeEdited.value = false
    }
  } else {
    museBillingMode.value = 'per_second'
    museBillingModeEdited.value = false
  }
  draftInputs.value = nextDrafts
  editedTiers.value = nextEdited
  draftTargetKey.value = nextEdited.size > 0 || museBillingModeEdited.value ? targetKey.value : null
  return nextConfig
}

function onSelectMuseBillingMode(mode: MuseVideoBillingMode) {
  if (!isMuseVideoTarget.value || museBillingMode.value === mode) return
  museBillingMode.value = mode
  savedMessage.value = ''
  reloadNotice.value = ''
  const serverMode = editableConfig.value?.billingMode ?? 'per_second'
  museBillingModeEdited.value = mode !== serverMode
  draftTargetKey.value = editedTiers.value.size > 0 || museBillingModeEdited.value ? targetKey.value : null
}

function onTierInput(tier: string, value: string) {
  draftInputs.value = { ...draftInputs.value, [tier]: value }
  savedMessage.value = ''
  reloadNotice.value = ''
  const serverVal = editableConfig.value?.values[tier] ?? null
  const nextEdited = new Set(editedTiers.value)
  if (isSameAsServerValue(value, serverVal)) {
    nextEdited.delete(tier)
  } else {
    nextEdited.add(tier)
  }
  editedTiers.value = nextEdited
  draftTargetKey.value = nextEdited.size > 0 || museBillingModeEdited.value ? targetKey.value : null
}

async function loadGroup(preserveEdited = false) {
  if (!hasValidGroup.value || saving.value) return
  const seq = ++loadSeq
  const wasConflict = conflict.value
  const wasNonEditable = priceConfig.value !== null && !priceConfig.value.editable
  const hadPreservedDraft = hasPendingEdits.value
  loading.value = true
  error.value = ''
  savedMessage.value = ''
  if (!preserveEdited) reloadNotice.value = ''
  try {
    const group = await getById(props.target.groupId)
    if (unmounted || seq !== loadSeq) return
    const nextConfig = applyLoadedGroup(group, preserveEdited)
    conflict.value = false
    if (!nextConfig.editable) {
      reloadNotice.value = ''
    } else if (preserveEdited) {
      if (wasNonEditable && hadPreservedDraft) {
        reloadNotice.value =
          editedTiers.value.size > 0
            ? '价卡已恢复可安全编辑：已仅合入你编辑过的档位并同步其余最新配置，请核对后手动点击保存。'
            : '价卡已恢复可安全编辑：最新配置已与本地草稿一致，无需重复保存。'
      } else {
        reloadNotice.value = wasConflict
          ? '已重新读取最新分组配置：已保留你编辑的档位并同步未编辑档位，请核对后再次点击保存。'
          : '已重新读取最新分组配置，未编辑档位已同步为最新值。'
      }
    }
  } catch (cause) {
    if (unmounted || seq !== loadSeq) return
    error.value = extractApiErrorMessage(cause, '读取分组配置失败。')
  } finally {
    if (!unmounted && seq === loadSeq) {
      loading.value = false
    }
  }
}

function canClose(): boolean {
  return !saving.value && (!hasPendingEdits.value || window.confirm(DISCARD_DRAFT_CONFIRM))
}

function requestCancel() {
  if (!canClose()) return
  emit('cancel')
}

defineExpose({ canClose, hasDraft: () => hasPendingEdits.value || saving.value })

async function save() {
  if (!hasValidGroup.value || !canSave.value || !updatePayload.value) return
  saving.value = true
  error.value = ''
  reloadNotice.value = ''
  savedMessage.value = ''
  try {
    const updated = await update(props.target.groupId, updatePayload.value)
    if (unmounted) return
    applyLoadedGroup(updated, false)
    conflict.value = false
    savedMessage.value = '已保存本站配置价。'
    emit('saved', updated)
  } catch (cause) {
    if (unmounted) return
    if (isGroupChangedConflict(cause)) {
      conflict.value = true
      error.value = extractApiErrorMessage(
        cause,
        '分组配置已在别处变更（409 GROUP_CHANGED），已保留本地草稿。请先重新读取最新配置并再次确认保存。',
      )
    } else {
      error.value = extractApiErrorMessage(cause, '保存本站配置价失败。')
    }
  } finally {
    if (!unmounted) {
      saving.value = false
    }
  }
}

watch(targetKey, () => {
  loadSeq++
  loadedGroup.value = null
  draftInputs.value = {}
  editedTiers.value = new Set()
  museBillingMode.value = 'per_second'
  museBillingModeEdited.value = false
  draftTargetKey.value = null
  loading.value = false
  conflict.value = false
  error.value = ''
  reloadNotice.value = ''
  savedMessage.value = ''
  if (hasValidGroup.value) {
    void loadGroup(false)
  }
})

onMounted(() => {
  if (hasValidGroup.value) {
    void loadGroup(false)
  }
})

onBeforeUnmount(() => {
  unmounted = true
})
</script>

<template>
  <section
    class="card min-w-0 space-y-4 p-4 text-gray-900 dark:text-gray-100 sm:p-5"
    :aria-label="`本站配置价：${label}`"
  >
    <div class="flex flex-wrap items-start justify-between gap-3 border-b border-gray-200 pb-3 dark:border-dark-600">
      <div class="min-w-0 space-y-1">
        <div class="flex flex-wrap items-center gap-2">
          <h3 class="text-base font-semibold">{{ label }}</h3>
          <span
            class="inline-flex items-center rounded-md bg-gray-100 px-2 py-0.5 text-xs font-medium text-gray-700 dark:bg-dark-700 dark:text-gray-200"
          >
            本站配置价
          </span>
        </div>
        <p class="break-all text-xs text-gray-500 dark:text-gray-400">
          模型：{{ target.id }}
          <template v-if="hasValidGroup">
            · 分组：{{ loadedGroup ? `${loadedGroup.name} (#${loadedGroup.id})` : `#${target.groupId}` }}
            · {{ storageLabel }}
          </template>
        </p>
        <p class="text-xs text-gray-600 dark:text-gray-400">
          本区仅保存本站配置价（原分组计费字段），不保存模型启停或官方原价。
        </p>
      </div>
      <button
        v-if="!editableConfig"
        type="button"
        class="btn btn-ghost btn-sm shrink-0"
        :disabled="saving"
        @click="requestCancel"
      >
        取消
      </button>
    </div>

    <div
      v-if="!hasValidGroup"
      role="alert"
      class="rounded-xl border border-amber-200 bg-amber-50 p-3.5 text-sm text-amber-900 dark:border-amber-700/50 dark:bg-amber-900/20 dark:text-amber-200"
    >
      当前模型未绑定固定分组，无法在此读取或保存本站配置价。
    </div>

    <p
      v-else-if="loading && !loadedGroup"
      role="status"
      class="py-6 text-center text-sm text-gray-500 dark:text-gray-400"
    >
      正在读取分组配置价…
    </p>

    <div
      v-else-if="error && !loadedGroup"
      role="alert"
      class="space-y-3 rounded-xl border border-red-200 bg-red-50 p-3.5 text-sm text-red-700 dark:border-red-800/50 dark:bg-red-900/20 dark:text-red-300"
    >
      <p>{{ error }}</p>
      <button
        type="button"
        class="btn btn-secondary btn-sm"
        :disabled="loading || saving"
        @click="loadGroup(false)"
      >
        重新读取
      </button>
    </div>

    <div
      v-else-if="priceConfig && !priceConfig.editable"
      role="alert"
      class="space-y-3 rounded-xl border border-amber-200 bg-amber-50 p-3.5 text-sm text-amber-900 dark:border-amber-700/50 dark:bg-amber-900/20 dark:text-amber-200"
    >
      <p>{{ priceConfig.reason }}</p>
      <p
        v-if="error"
        class="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700 dark:border-red-800/50 dark:bg-red-900/20 dark:text-red-300"
      >
        {{ error }}
      </p>
      <div
        v-if="preservedDraftEntries.length > 0"
        class="space-y-2 rounded-lg border border-amber-300/80 bg-white/80 p-3 text-xs text-amber-950 dark:border-amber-700/60 dark:bg-dark-900/50 dark:text-amber-100"
      >
        <p class="font-medium">
          已保留当前目标的本地草稿（当前价卡只读，已阻止保存）
        </p>
        <p class="leading-relaxed opacity-90">
          因上述原因暂不能安全写入。待原分组价卡恢复可安全编辑后，点击「重新读取」将仅合入以下你编辑过的档位并同步其余最新配置，不会自动保存。
        </p>
        <dl class="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
          <div
            v-for="entry in preservedDraftEntries"
            :key="entry.tier"
            class="flex items-center justify-between gap-2 rounded-md border border-amber-200/80 bg-amber-50/70 px-2.5 py-1.5 dark:border-amber-800/50 dark:bg-amber-950/30"
          >
            <dt class="font-medium">{{ entry.tier }}</dt>
            <dd class="font-mono">
              {{ entry.value.trim() ? entry.value : '（已清空）' }}
            </dd>
          </div>
        </dl>
      </div>
      <div class="flex flex-wrap items-center gap-3">
        <a
          href="/admin/groups"
          class="font-medium underline underline-offset-2 hover:opacity-80"
        >
          前往原分组高级配置核对
        </a>
        <button
          type="button"
          class="btn btn-secondary btn-sm"
          :disabled="loading || saving"
          @click="loadGroup(hasPendingEdits)"
        >
          {{ loading ? '读取中…' : '重新读取' }}
        </button>
      </div>
    </div>

    <form v-else-if="editableConfig" class="space-y-4" novalidate @submit.prevent="save">
      <div
        class="rounded-xl border border-gray-200 bg-gray-50 p-3 text-xs leading-relaxed text-gray-700 dark:border-dark-600 dark:bg-dark-900/50 dark:text-gray-300"
      >
        <p>
          价卡单位：<strong class="font-semibold">{{ effectiveCurrency }}</strong>（{{ unitLabel }}）。
          <span v-if="editableConfig.managedBy">管理方式：{{ editableConfig.managedBy === 'dispatch' ? '调度中心' : '手动' }}（{{ editableConfig.managedBy }}）。</span>
          此处币种仅表示分组价卡单位；分组倍率、用户折扣、回退价与结算规则会影响最终报价，不承诺用户实付金额。
        </p>
        <p class="mt-1 text-gray-600 dark:text-gray-400">
          空白表示当前未配置，留空档位不会发送，也不使用默认猜测值；调价仅影响新报价，不影响已冻结或已入账订单。
        </p>
        <p v-if="isMuseVideoTarget" class="mt-1 text-gray-600 dark:text-gray-400">
          Muse Video 2 支持 4–30 秒生成：选择「按次计费」时无论用户选 4–30 秒均收固定单次价；选择「按秒计费」时按请求秒数线性计价（工作台、模型广场与公开 API 同源生效）。
        </p>
        <p v-if="isCCBasePlusStepTarget" class="mt-1 text-gray-600 dark:text-gray-400">
          用户侧按「起步价（含最短时长）+ 超出秒数 × 续秒加价」线性递增计费，既保证短时长不亏本，又鼓励用户选择更长时长；系统内部自动调度当前最省钱的上游通道。
        </p>
        <p v-else-if="isCCVideoTarget" class="mt-1 text-gray-600 dark:text-gray-400">
          用户侧统一按「每秒售价 × 秒数」计费（时长越长越贵，不对用户做按次封顶）；系统内部调度会自动按上游成本在按秒/按次通道间择优路由。
        </p>
      </div>

      <div
        v-if="isMuseVideoTarget"
        data-testid="muse-billing-mode-picker"
        class="space-y-2 rounded-xl border border-indigo-200/80 bg-indigo-50/60 p-3 text-xs text-indigo-950 dark:border-indigo-800/50 dark:bg-indigo-950/25 dark:text-indigo-100"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="font-semibold">Muse 计费方式</span>
          <div class="inline-flex rounded-lg border border-indigo-200 bg-white p-0.5 dark:border-indigo-700/60 dark:bg-dark-800" role="group" aria-label="Muse 计费方式">
            <button
              type="button"
              data-testid="muse-mode-per-request"
              class="rounded-md px-2.5 py-1 text-xs font-medium transition"
              :class="museBillingMode === 'per_request' ? 'bg-indigo-600 text-white shadow-sm' : 'text-gray-600 hover:text-gray-900 dark:text-gray-300 dark:hover:text-white'"
              :aria-pressed="museBillingMode === 'per_request'"
              :disabled="loading || saving"
              @click="onSelectMuseBillingMode('per_request')"
            >
              按次计费（4–30s 同价）
            </button>
            <button
              type="button"
              data-testid="muse-mode-per-second"
              class="rounded-md px-2.5 py-1 text-xs font-medium transition"
              :class="museBillingMode === 'per_second' ? 'bg-indigo-600 text-white shadow-sm' : 'text-gray-600 hover:text-gray-900 dark:text-gray-300 dark:hover:text-white'"
              :aria-pressed="museBillingMode === 'per_second'"
              :disabled="loading || saving"
              @click="onSelectMuseBillingMode('per_second')"
            >
              按秒计费（4–30s 线性）
            </button>
          </div>
        </div>
        <p v-if="musePricePreview" data-testid="muse-price-preview" class="font-mono text-[11px] opacity-95">
          {{ musePricePreview }}
        </p>
      </div>

      <p v-if="isCCVideoTarget && !ccProfitPreviews.length" class="text-xs text-gray-500">暂无实时成本</p>
      <div
        v-if="ccProfitPreviews.length > 0"
        data-testid="cc-profit-preview"
        class="space-y-2 rounded-xl border border-emerald-200/80 bg-emerald-50/70 p-3 text-xs text-emerald-950 dark:border-emerald-800/50 dark:bg-emerald-950/25 dark:text-emerald-100"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <p class="font-semibold">内部调度与预估毛利预览（1× 基准，实时随当前输入更新）</p>
          <div class="flex flex-wrap items-center gap-1.5">
            <button
              v-if="hasCCSuggestedDrafts"
              type="button"
              data-testid="apply-cc-suggested-prices"
              class="rounded border border-emerald-400/80 bg-white/90 px-2 py-0.5 text-[11px] font-medium text-emerald-900 transition hover:bg-emerald-100 dark:border-emerald-700 dark:bg-emerald-900/60 dark:text-emerald-100 dark:hover:bg-emerald-900"
              :disabled="loading || saving"
              @click="applyCCSuggestedPrices"
            >
              一键填入推荐价
            </button>
            <span class="rounded bg-emerald-100/90 px-1.5 py-0.5 text-[11px] font-medium text-emerald-900 dark:bg-emerald-900/50 dark:text-emerald-200">
              上游实时巡检已同步
            </span>
          </div>
        </div>
        <p
          v-if="ccEffectiveRouting && ccEffectiveRouting.removedSkus.length > 0"
          class="rounded-lg border border-amber-300/80 bg-amber-50/90 px-2.5 py-1.5 text-[11px] font-medium text-amber-900 dark:border-amber-700/60 dark:bg-amber-950/40 dark:text-amber-200"
        >
          已自动剔除上游下架通道：{{ ccEffectiveRouting.removedSkus.join('、') }}（系统已自动改走仍在架的备选通道）
        </p>
        <dl class="space-y-2">
          <div
            v-for="row in ccProfitPreviews"
            :key="row.key"
            class="space-y-0.5 border-t border-emerald-200/60 pt-1.5 first:border-t-0 first:pt-0 dark:border-emerald-800/40"
          >
            <div class="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5">
              <dt class="font-semibold">{{ row.label }}</dt>
              <dd class="font-mono text-[11px] opacity-90">{{ row.routing }}</dd>
            </div>
            <dd v-if="row.suggestedPrice" class="font-mono text-[11px] text-emerald-800 dark:text-emerald-200">
              {{ row.suggestedPrice }}
            </dd>
            <dd class="font-mono text-[11px] opacity-95">{{ row.summary }}</dd>
            <dd
              v-if="row.warning"
              class="font-medium text-amber-800 dark:text-amber-300"
            >
              ⚠️ {{ row.warning }}
            </dd>
          </div>
        </dl>
      </div>

      <div
        v-if="conflict"
        role="alert"
        class="space-y-2.5 rounded-xl border border-amber-300 bg-amber-50 p-3.5 text-sm text-amber-900 dark:border-amber-700/60 dark:bg-amber-900/25 dark:text-amber-200"
      >
        <p class="font-medium">分组配置已在别处更新（409 GROUP_CHANGED），已保留本地草稿并暂停保存。</p>
        <p class="text-xs leading-relaxed opacity-90">
          {{ error }}
        </p>
        <p class="text-xs leading-relaxed opacity-90">
          点击「重新读取」将拉取最新分组配置，保留你已编辑的档位并更新未编辑档位，核对后再手动保存。
        </p>
        <div>
          <button
            type="button"
            class="btn btn-warning btn-sm"
            :disabled="loading || saving"
            @click="loadGroup(true)"
          >
            {{ loading ? '读取中…' : '重新读取' }}
          </button>
        </div>
      </div>

      <p
        v-else-if="error"
        role="alert"
        class="rounded-xl border border-red-200 bg-red-50 p-3 text-sm text-red-700 dark:border-red-800/50 dark:bg-red-900/20 dark:text-red-300"
      >
        {{ error }}
      </p>

      <p
        v-if="reloadNotice"
        role="status"
        class="rounded-xl border border-blue-200 bg-blue-50 p-3 text-xs text-blue-900 dark:border-blue-800/50 dark:bg-blue-900/20 dark:text-blue-200"
      >
        {{ reloadNotice }}
      </p>

      <fieldset :disabled="loading || saving" class="min-w-0">
        <legend class="sr-only">分档本站配置价</legend>
        <div
          class="grid grid-cols-1 gap-3 sm:grid-cols-2"
          :class="isCCVideoTarget ? '' : 'lg:grid-cols-3'"
        >
          <div
            v-for="tier in tiers"
            :key="tier"
            class="min-w-0 rounded-xl border border-gray-200 bg-white p-3 dark:border-dark-600 dark:bg-dark-800/70"
          >
            <div class="mb-1.5 flex items-start justify-between gap-2">
              <label :for="inputId(tier)" class="text-sm font-medium text-gray-800 dark:text-gray-200">
                <span>{{ tierDisplayLabel(tier) }}</span>
                <span
                  v-if="isCCVideoTarget && tierDisplayLabel(tier) !== tier"
                  class="block font-mono text-[11px] font-normal text-gray-400 dark:text-gray-500"
                >
                  {{ tier }}
                </span>
              </label>
              <span class="shrink-0 text-xs text-gray-500 dark:text-gray-400">
                {{ effectiveCurrency }} / {{ tierUnitLabel(tier) }}
              </span>
            </div>
            <input
              :id="inputId(tier)"
              :data-tier="tier"
              type="text"
              inputmode="decimal"
              autocomplete="off"
              class="input"
              :class="{ 'input-error': Boolean(tierValidationErrors[tier]) }"
              :value="draftInputs[tier] ?? ''"
              :placeholder="editableConfig.values[tier] === null ? '未配置（留空不发送）' : String(editableConfig.values[tier])"
              :aria-invalid="Boolean(tierValidationErrors[tier])"
              @input="onTierInput(tier, ($event.target as HTMLInputElement).value)"
            />
            <div class="mt-1.5 flex flex-wrap items-center justify-between gap-1 text-xs">
              <span class="text-gray-500 dark:text-gray-400">
                {{ editableConfig.values[tier] === null ? '当前未配置' : `当前配置：${editableConfig.values[tier]}` }}
              </span>
              <span
                v-if="editedTiers.has(tier)"
                class="rounded bg-amber-100 px-1.5 py-0.5 font-medium text-amber-800 dark:bg-amber-900/40 dark:text-amber-200"
              >
                本地草稿
              </span>
            </div>
            <p v-if="tierValidationErrors[tier]" role="alert" class="input-error-text">
              {{ tierValidationErrors[tier] }}
            </p>
          </div>
        </div>
      </fieldset>

      <div
        class="flex flex-wrap items-center justify-between gap-3 border-t border-gray-200 pt-3 dark:border-dark-600"
      >
        <div class="min-w-0 text-xs">
          <span
            v-if="savedMessage"
            role="status"
            class="font-medium text-emerald-700 dark:text-emerald-300"
          >
            {{ savedMessage }}
          </span>
          <span
            v-else-if="conflict"
            class="font-medium text-amber-700 dark:text-amber-300"
          >
            请先重新读取最新配置后再保存
          </span>
          <span
            v-else-if="hasPendingEdits"
            class="text-amber-700 dark:text-amber-300"
          >
            有未保存的本地草稿
          </span>
          <span v-else class="text-gray-500 dark:text-gray-400">
            未修改任何档位
          </span>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <button
            v-if="!conflict"
            type="button"
            class="btn btn-secondary btn-sm"
            :disabled="loading || saving"
            @click="loadGroup(true)"
          >
            {{ loading ? '读取中…' : '重新读取' }}
          </button>
          <button
            type="button"
            class="btn btn-secondary btn-sm"
            :disabled="saving"
            @click="requestCancel"
          >
            取消
          </button>
          <button
            type="submit"
            class="btn btn-primary btn-sm"
            :disabled="!canSave"
          >
            {{ saving ? '保存中…' : '保存本站配置价' }}
          </button>
        </div>
      </div>
    </form>
  </section>
</template>
