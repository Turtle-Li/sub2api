<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import {
  getMediaStudioModelPolicy,
  updateMediaStudioModelPolicy,
  type MediaStudioModelKind,
  type MediaStudioModelPolicySnapshot,
  type MediaStudioOfficialPrice,
} from '@/api/admin/mediaStudio'
import { extractApiErrorCode, extractApiErrorMessage } from '@/utils/apiError'
import MediaModelPolicyFields, { type MediaModelPolicyFieldValues } from './MediaModelPolicyFields.vue'

const props = defineProps<{
  kind: MediaStudioModelKind
  model: string
  label: string
  tiers: readonly string[]
  policy: MediaStudioModelPolicySnapshot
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
const draftEdits = ref<Record<string, PriceEdit>>({})
const disabledEdit = ref<boolean>()
const base = shallowRef(props.policy)
const saving = ref(false)
const reading = ref(false)
const conflict = ref(false)
const feedback = ref('')
const error = ref('')

const model = computed(() => props.model.trim().toLowerCase())
const baseEntry = computed(() => base.value.models[props.kind][model.value])
const basePrices = computed(() => baseEntry.value?.official_prices ?? {})
const baseDisabled = computed(() => baseEntry.value?.disabled ?? false)
const disabled = computed(() => disabledEdit.value ?? baseDisabled.value)
const busy = computed(() => saving.value || reading.value)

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

const dirty = computed(() => disabled.value !== baseDisabled.value || rows.value.some(row => row.changed))
const canSave = computed(() => !busy.value && !conflict.value && Boolean(base.value.revision) &&
  dirty.value && rows.value.every(row => !row.error))

watch(() => props.policy, snapshot => {
  if (!dirty.value && !busy.value && !conflict.value) {
    base.value = snapshot
    draftEdits.value = {}
    disabledEdit.value = undefined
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

async function save() {
  if (!canSave.value) return
  const officialPrices = { ...basePrices.value }
  for (const row of rows.value) {
    if (!row.changed) continue
    if (row.price) officialPrices[row.tier] = row.price
    else if (!row.included) delete officialPrices[row.tier]
  }
  saving.value = true
  error.value = ''
  feedback.value = ''
  try {
    const snapshot = await updateMediaStudioModelPolicy({
      expected_revision: base.value.revision, kind: props.kind, model: model.value,
      policy: { disabled: disabled.value, official_prices: officialPrices },
    })
    base.value = snapshot
    draftEdits.value = {}
    disabledEdit.value = undefined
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
