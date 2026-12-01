<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { getById, update } from '@/api/admin/groups'
import type { AdminGroup } from '@/types'
import { extractApiErrorCode, extractApiErrorMessage } from '@/utils/apiError'
import { readMediaGroupPrice, type MediaGroupPrice, type MediaPriceTarget } from './mediaGroupPrice'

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
    props.target.tiers.join('\0'),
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

const unitLabel = computed(() => (props.target.kind === 'image' ? '每张' : '每计费秒'))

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
  return config.buildUpdate(validEdits.value)
})

const hasPendingEdits = computed(
  () => draftTargetKey.value === targetKey.value && editedTiers.value.size > 0,
)

const preservedDraftEntries = computed(() => {
  if (!hasPendingEdits.value) return []
  return props.target.tiers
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
      for (const tier of props.target.tiers) {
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
  draftInputs.value = nextDrafts
  editedTiers.value = nextEdited
  draftTargetKey.value = nextEdited.size > 0 ? targetKey.value : null
  return nextConfig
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
  draftTargetKey.value = nextEdited.size > 0 ? targetKey.value : null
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
          价卡单位：<strong class="font-semibold">{{ editableConfig.currency }}</strong>（{{ unitLabel }}）。
          此处币种仅表示分组价卡单位；分组倍率、用户折扣、回退价与结算规则会影响最终报价，不承诺用户实付金额。
        </p>
        <p class="mt-1 text-gray-600 dark:text-gray-400">
          空白表示当前未配置，留空档位不会发送，也不使用默认猜测值；调价仅影响新报价，不影响已冻结或已入账订单。
        </p>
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
        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <div
            v-for="tier in tiers"
            :key="tier"
            class="min-w-0 rounded-xl border border-gray-200 bg-white p-3 dark:border-dark-600 dark:bg-dark-800/70"
          >
            <div class="mb-1.5 flex items-center justify-between gap-2">
              <label :for="inputId(tier)" class="text-sm font-medium text-gray-800 dark:text-gray-200">
                {{ tier }}
              </label>
              <span class="text-xs text-gray-500 dark:text-gray-400">
                {{ editableConfig.currency }} / {{ unitLabel }}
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
