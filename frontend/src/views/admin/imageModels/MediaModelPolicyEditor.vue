<script setup lang="ts">
import { computed, ref, shallowRef, useId, watch } from 'vue'
import {
  getMediaStudioModelPolicy,
  updateMediaStudioModelPolicy,
  type MediaStudioModelKind,
  type MediaStudioModelPolicySnapshot,
  type MediaStudioModelPolicyUpdateEntry,
  type MediaStudioOfficialPrice,
  type MediaStudioPlazaStatus,
} from '@/api/admin/mediaStudio'
import { extractApiErrorCode, extractApiErrorMessage } from '@/utils/apiError'
import MediaModelPolicyFields, { type MediaModelPolicyFieldValues } from './MediaModelPolicyFields.vue'

const props = defineProps<{
  kind: MediaStudioModelKind
  model: string
  label: string
  tiers: readonly string[]
  policy: MediaStudioModelPolicySnapshot
  replacementOptions?: readonly string[]
}>()

const emit = defineEmits<{
  saved: [snapshot: MediaStudioModelPolicySnapshot]
  reloaded: [snapshot: MediaStudioModelPolicySnapshot]
  cancel: []
}>()

type PriceFields = Readonly<MediaModelPolicyFieldValues>
type PriceInputs = Partial<MediaModelPolicyFieldValues>
type PriceEdit = { readonly included?: boolean; readonly fields: PriceInputs }

const priceFieldNames = ['amount', 'currency', 'source_name', 'source_url', 'verified_on'] as const
const emptyPriceFields: PriceFields = { amount: '', currency: 'CNY', source_name: '', source_url: '', verified_on: '' }
const replacementIdPattern = /^[a-zA-Z0-9][a-zA-Z0-9._/:-]{0,127}$/
const replacementDatalistId = `${useId()}-replacement-options`
const draftEdits = ref<Record<string, PriceEdit>>({})
const disabledEdit = ref<boolean>()
const plazaStatusEdit = ref<MediaStudioPlazaStatus>()
const replacementModelEdit = ref<string>()
const plazaNoticeUntilEdit = ref<string>()
const base = shallowRef(props.policy)
const saving = ref(false)
const reading = ref(false)
const conflict = ref(false)
const feedback = ref('')
const error = ref('')

const isVideo = computed(() => props.kind === 'video')
const model = computed(() => props.model.trim().toLowerCase())
const baseEntry = computed(() => base.value.models[props.kind][model.value])
const basePrices = computed(() => baseEntry.value?.official_prices ?? {})
const baseDisabled = computed(() => baseEntry.value?.disabled ?? false)
const disabled = computed(() => disabledEdit.value ?? baseDisabled.value)
const basePlazaStatus = computed<MediaStudioPlazaStatus>(() => {
  const raw = baseEntry.value?.plaza_status
  return raw === 'delisted' || raw === 'hidden' ? raw : 'auto'
})
const plazaStatus = computed<MediaStudioPlazaStatus>(() => plazaStatusEdit.value ?? basePlazaStatus.value)
const baseReplacementModel = computed(() => (baseEntry.value?.replacement_model ?? '').trim())
const replacementModel = computed(() => replacementModelEdit.value ?? baseReplacementModel.value)
const basePlazaNoticeUntil = computed(() => (baseEntry.value?.plaza_notice_until ?? '').trim())
const plazaNoticeUntil = computed(() => plazaNoticeUntilEdit.value ?? basePlazaNoticeUntil.value)
const replacementCandidates = computed(() =>
  (props.replacementOptions ?? []).filter((id) => id.trim().toLowerCase() !== model.value),
)
const busy = computed(() => saving.value || reading.value)

function isValidCalendarDate(value: string): boolean {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(value)) return false
  const date = new Date(`${value}T00:00:00.000Z`)
  return Number.isFinite(date.getTime()) && date.toISOString().slice(0, 10) === value
}

const plazaLifecycleError = computed(() => {
  if (!isVideo.value || plazaStatus.value === 'hidden') return ''
  const repl = replacementModel.value.trim()
  if (repl) {
    if (!replacementIdPattern.test(repl)) {
      return '推荐替代模型 ID 格式无效（仅允许字母、数字与 . _ / : -）。'
    }
    if (repl.toLowerCase() === model.value) {
      return '推荐替代模型不能与当前模型相同。'
    }
  }
  const until = plazaNoticeUntil.value.trim()
  if (until && !isValidCalendarDate(until)) {
    return '广场公示截止日期格式无效，请使用 YYYY-MM-DD。'
  }
  return ''
})

function priceFields(tier: string): PriceFields {
  const price = basePrices.value[tier]
  if (!price) return emptyPriceFields
  const { amount, currency, source_name, source_url, verified_on } = price
  return { amount: String(amount), currency, source_name, source_url, verified_on }
}

function isPublicSource(source: string): boolean {
  const authority = source.match(/^https:\/\/([^/?#\s\\]+)/)?.[1]
  if (!authority || authority.includes('@') || /[\s\\]/.test(source)) return false
  try {
    const url = new URL(source)
    return Boolean(url.hostname) && !url.search
  } catch (cause) {
    if (cause instanceof TypeError) return false
    throw cause
  }
}

function validatePrice(fields: PriceFields, unit: MediaStudioOfficialPrice['unit']):
  { readonly price: MediaStudioOfficialPrice; readonly error: '' } |
  { readonly price: null; readonly error: string } {
  const amount = Number(fields.amount)
  const { currency, verified_on, source_name, source_url } = fields
  const byteLength = (value: string) => new TextEncoder().encode(value).length
  if (!Number.isFinite(amount) || amount <= 0) return { price: null, error: '请填写大于 0 的官方原价。' }
  if (currency !== 'CNY' && currency !== 'USD') return { price: null, error: '请选择官方标价币种。' }
  if (!source_name.trim() || byteLength(source_name) > 160) return { price: null, error: '请填写简短的来源名称。' }
  if (byteLength(source_url) > 512 || !isPublicSource(source_url)) {
    return { price: null, error: '请输入不含账号或查询参数的公开 HTTPS 文档链接。' }
  }
  const date = new Date(`${verified_on}T00:00:00.000Z`)
  if (!/^\d{4}-\d{2}-\d{2}$/.test(verified_on) || !Number.isFinite(date.getTime()) || date.toISOString().slice(0, 10) !== verified_on) {
    return { price: null, error: '请填写有效的核验日期。' }
  }
  return { price: { amount, currency, unit, source_name, source_url, verified_on }, error: '' }
}

const rows = computed(() => [...new Set(props.tiers)].map(tier => {
  const unit: MediaStudioOfficialPrice['unit'] = props.kind === 'image' ? 'image' : tier === 'default' ? 'video' : 'second'
  const existing = basePrices.value[tier]
  const edit = draftEdits.value[tier]
  const original = priceFields(tier)
  const fields = { ...original, ...edit?.fields }
  const fieldsChanged = priceFieldNames.some(field => fields[field] !== original[field])
  const included = edit?.included ?? Boolean(existing || fieldsChanged)
  const changed = included !== Boolean(existing) || (included && fieldsChanged)
  const validation = included && changed ? validatePrice(fields, unit) : { price: null, error: '' }
  return { tier, unit, included, fields, changed, ...validation }
}))

const plazaDirty = computed(
  () =>
    isVideo.value &&
    (plazaStatus.value !== basePlazaStatus.value ||
      replacementModel.value.trim() !== baseReplacementModel.value ||
      plazaNoticeUntil.value.trim() !== basePlazaNoticeUntil.value),
)
const dirty = computed(() => disabled.value !== baseDisabled.value || plazaDirty.value || rows.value.some(row => row.changed))
const canSave = computed(() => !busy.value && !conflict.value && Boolean(base.value.revision) &&
  dirty.value && !plazaLifecycleError.value && rows.value.every(row => !row.error))

watch(() => props.policy, snapshot => {
  if (!dirty.value && !busy.value && !conflict.value) {
    base.value = snapshot
    draftEdits.value = {}
    disabledEdit.value = undefined
    plazaStatusEdit.value = undefined
    replacementModelEdit.value = undefined
    plazaNoticeUntilEdit.value = undefined
  }
})

function markEdited() {
  if (!conflict.value) feedback.value = ''
  error.value = ''
}

function setIncluded(tier: string, included: boolean) {
  const alreadyIncluded = Boolean(basePrices.value[tier])
  const fields = draftEdits.value[tier]?.fields ?? {}
  if (!included && !alreadyIncluded) delete draftEdits.value[tier]
  else draftEdits.value[tier] = { fields, included: included === alreadyIncluded ? undefined : included }
  markEdited()
}

function setField(tier: string, field: keyof PriceFields, value: string) {
  const edit = draftEdits.value[tier]
  const fields = { ...edit?.fields }
  if (value === priceFields(tier)[field]) delete fields[field]
  else fields[field] = value
  draftEdits.value[tier] = { ...edit, fields }
  markEdited()
}

function setEnabled(event: Event) {
  if (!(event.target instanceof HTMLInputElement)) return
  const next = !event.target.checked
  disabledEdit.value = next === baseDisabled.value ? undefined : next
  markEdited()
}

function setPlazaStatus(event: Event) {
  if (!(event.target instanceof HTMLSelectElement)) return
  const raw = event.target.value
  const next: MediaStudioPlazaStatus = raw === 'delisted' || raw === 'hidden' ? raw : 'auto'
  plazaStatusEdit.value = next === basePlazaStatus.value ? undefined : next
  markEdited()
}

function setReplacementModel(event: Event) {
  if (!(event.target instanceof HTMLInputElement)) return
  const next = event.target.value
  replacementModelEdit.value = next.trim() === baseReplacementModel.value ? undefined : next
  markEdited()
}

function setPlazaNoticeUntil(event: Event) {
  if (!(event.target instanceof HTMLInputElement)) return
  const next = event.target.value
  plazaNoticeUntilEdit.value = next.trim() === basePlazaNoticeUntil.value ? undefined : next
  markEdited()
}

async function save() {
  if (!canSave.value) return
  const officialPrices = { ...basePrices.value }
  for (const row of rows.value) {
    if (!row.changed) continue
    if (row.price) officialPrices[row.tier] = row.price
    else if (!row.included) delete officialPrices[row.tier]
  }
  const policyPayload: MediaStudioModelPolicyUpdateEntry = {
    disabled: disabled.value,
    official_prices: officialPrices,
  }
  if (isVideo.value) {
    if (plazaStatus.value !== 'auto') {
      policyPayload.plaza_status = plazaStatus.value
    }
    const repl = replacementModel.value.trim()
    if (repl) {
      policyPayload.replacement_model = repl
    }
    const until = plazaNoticeUntil.value.trim()
    if (until) {
      policyPayload.plaza_notice_until = until
    }
  }
  saving.value = true
  error.value = ''
  feedback.value = ''
  try {
    const snapshot = await updateMediaStudioModelPolicy({
      expected_revision: base.value.revision, kind: props.kind, model: model.value,
      policy: policyPayload,
    })
    base.value = snapshot
    draftEdits.value = {}
    disabledEdit.value = undefined
    plazaStatusEdit.value = undefined
    replacementModelEdit.value = undefined
    plazaNoticeUntilEdit.value = undefined
    feedback.value = '已保存启停与官方原价，未修改本站配置价。'
    emit('saved', snapshot)
  } catch (cause) {
    if (extractApiErrorCode(cause) === 'MEDIA_STUDIO_POLICY_CHANGED' ||
      (typeof cause === 'object' && cause !== null && 'status' in cause && cause.status === 409)) {
      conflict.value = true
    } else {
      error.value = extractApiErrorMessage(cause, '保存工作台配置失败，请重试。')
    }
  } finally {
    saving.value = false
  }
}

async function reread() {
  if (busy.value || !conflict.value) return
  reading.value = true
  error.value = ''
  try {
    const { policy } = await getMediaStudioModelPolicy()
    base.value = policy
    conflict.value = false
    feedback.value = '已重新读取最新配置，保留了你编辑的项。请核对后再保存。'
    emit('reloaded', policy)
  } catch (cause) {
    error.value = extractApiErrorMessage(cause, '读取最新配置失败，草稿仍保留。')
  } finally {
    reading.value = false
  }
}

function canClose() {
  return !busy.value && (!dirty.value || window.confirm('启停与官方原价有未保存修改，确定放弃吗？'))
}

function cancel() {
  if (canClose()) emit('cancel')
}

defineExpose({ canClose, hasDraft: () => dirty.value || busy.value })
</script>

<template>
  <form class="card space-y-4 p-5 sm:p-6" novalidate @submit.prevent="save">
    <header class="space-y-1">
      <h3 class="text-base font-semibold">{{ label }} · 启停与官方原价</h3>
      <p class="text-sm text-gray-600 dark:text-gray-400">只影响工作台新单和报价展示，不改本站价、公开 API 或历史任务。</p>
    </header>
    <label class="flex min-h-11 cursor-pointer items-center gap-2.5 rounded-xl border border-gray-200 bg-gray-50/70 px-3.5 py-2 text-sm font-medium text-gray-900 transition-colors hover:border-gray-300 dark:border-dark-600 dark:bg-dark-900/40 dark:text-gray-100 dark:hover:border-dark-500">
      <input type="checkbox" data-field="enabled" class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500 dark:bg-dark-900" :checked="!disabled" :disabled="busy" @change="setEnabled" />
      允许工作台新建任务
    </label>
    <section
      v-if="isVideo"
      class="space-y-3 rounded-xl border border-gray-200 bg-gray-50/60 p-4 dark:border-dark-600 dark:bg-dark-900/35"
      data-testid="video-plaza-lifecycle-section"
    >
      <div>
        <h4 class="text-sm font-semibold text-gray-900 dark:text-gray-100">模型广场展示与下架标</h4>
        <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">
          控制该视频模型在模型广场的展示形态；选择「已下架」时会自动暂停新单，历史任务不受影响。
        </p>
      </div>
      <div class="space-y-2.5">
        <label class="block space-y-1 text-xs font-medium text-gray-700 dark:text-gray-300">
          <span>广场状态</span>
          <select
            data-field="plaza_status"
            class="input w-full text-sm"
            :value="plazaStatus"
            :disabled="busy"
            @change="setPlazaStatus"
          >
            <option value="auto">自动跟随（正常 / 暂不可用 / 审批下架）</option>
            <option value="delisted">手动标记为「已下架」（置灰打标并暂停新单）</option>
            <option value="hidden">立即从模型广场隐藏</option>
          </select>
        </label>
        <div v-if="plazaStatus !== 'hidden'" class="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
          <label class="block space-y-1 text-xs font-medium text-gray-700 dark:text-gray-300">
            <span>推荐替代模型（选填）</span>
            <input
              type="text"
              data-field="replacement_model"
              class="input w-full font-mono text-xs"
              placeholder="如 seedance-2.6"
              :list="replacementCandidates.length ? replacementDatalistId : undefined"
              :value="replacementModel"
              :disabled="busy"
              @input="setReplacementModel"
            />
            <datalist v-if="replacementCandidates.length" :id="replacementDatalistId">
              <option v-for="candidate in replacementCandidates" :key="candidate" :value="candidate" />
            </datalist>
          </label>
          <label class="block space-y-1 text-xs font-medium text-gray-700 dark:text-gray-300">
            <span>广场公示截止日期（选填）</span>
            <input
              type="date"
              data-field="plaza_notice_until"
              class="input w-full font-mono text-xs"
              :value="plazaNoticeUntil"
              :disabled="busy"
              @input="setPlazaNoticeUntil"
            />
          </label>
        </div>
        <p v-if="plazaStatus === 'delisted'" class="text-[11px] text-amber-700 dark:text-amber-300">
          标记为「已下架」后，模型广场将置灰展示停用提示与推荐替代模型，超过截止日期后自动隐藏。
        </p>
        <p v-if="plazaLifecycleError" role="alert" class="text-xs text-red-600 dark:text-red-400">
          {{ plazaLifecycleError }}
        </p>
      </div>
    </section>
    <MediaModelPolicyFields :rows="rows" :disabled="busy" @include="setIncluded" @edit="setField" />
    <div v-if="conflict" role="alert" class="space-y-2 rounded-xl border border-amber-300 bg-amber-50 p-3.5 text-sm text-amber-900 dark:border-amber-700/60 dark:bg-amber-900/25 dark:text-amber-200">
      <p>策略已在别处更新（409），已保留草稿。请重新读取并确认后再保存。</p>
      <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="reread">{{ reading ? '正在读取…' : '重新读取' }}</button>
    </div>
    <p v-if="error" role="alert" class="rounded-xl border border-red-200 bg-red-50 px-3.5 py-2.5 text-sm text-red-700 dark:border-red-800/50 dark:bg-red-900/20 dark:text-red-300">{{ error }}</p>
    <p v-if="feedback" role="status" class="rounded-xl border border-emerald-200 bg-emerald-50 px-3.5 py-2.5 text-sm text-emerald-800 dark:border-emerald-800/50 dark:bg-emerald-900/20 dark:text-emerald-200">{{ feedback }}</p>
    <div class="flex flex-wrap justify-end gap-2 border-t border-gray-200 pt-4 dark:border-dark-600">
      <button type="button" class="btn btn-secondary" :disabled="busy" @click="cancel">取消</button>
      <button type="submit" class="btn btn-primary" :disabled="!canSave">{{ saving ? '正在保存…' : '保存启停与原价' }}</button>
    </div>
  </form>
</template>
