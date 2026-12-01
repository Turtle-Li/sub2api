<script setup lang="ts">
import { useId } from 'vue'

export type MediaModelPolicyUnit = 'image' | 'second' | 'video'

export type MediaModelPolicyFieldName =
  | 'amount'
  | 'currency'
  | 'source_name'
  | 'source_url'
  | 'verified_on'

export interface MediaModelPolicyFieldValues {
  amount: string
  currency: string
  source_name: string
  source_url: string
  verified_on: string
}

export interface MediaModelPolicyRow {
  tier: string
  unit: MediaModelPolicyUnit
  included: boolean
  fields: MediaModelPolicyFieldValues
  error: string
}

const CURRENCY_OPTIONS = [
  { value: 'CNY', label: 'CNY（人民币）' },
  { value: 'USD', label: 'USD（美元）' },
] as const

withDefaults(
  defineProps<{
    rows: readonly MediaModelPolicyRow[]
    disabled?: boolean
  }>(),
  {
    disabled: false,
  },
)

const emit = defineEmits<{
  include: [tier: string, included: boolean]
  edit: [tier: string, field: MediaModelPolicyFieldName, value: string]
}>()

const idPrefix = useId()

function sanitizeIdPart(value: string): string {
  return value.replace(/[^a-zA-Z0-9_-]/g, '_')
}

function fieldId(tier: string, field: MediaModelPolicyFieldName): string {
  return `${idPrefix}-${sanitizeIdPart(tier)}-${field}`
}

function errorId(tier: string): string {
  return `${idPrefix}-${sanitizeIdPart(tier)}-error`
}

function tierLabel(tier: string): string {
  const normalized = tier.trim()
  if (normalized === '' || normalized === 'default') {
    return '整条'
  }
  return normalized
}

function unitLabel(unit: MediaModelPolicyUnit): string {
  switch (unit) {
    case 'image':
      return '每张'
    case 'second':
      return '每秒'
    case 'video':
      return '每条'
  }
}

function isKnownCurrency(currency: string): boolean {
  return currency === 'CNY' || currency === 'USD'
}

function onIncludeChange(tier: string, event: Event) {
  const target = event.target as HTMLInputElement | null
  if (!target) return
  emit('include', tier, target.checked)
}

function onFieldChange(tier: string, field: MediaModelPolicyFieldName, event: Event) {
  const target = event.target as HTMLInputElement | HTMLSelectElement | null
  if (!target) return
  emit('edit', tier, field, target.value)
}
</script>

<template>
  <div class="min-w-0 space-y-3">
    <p
      v-if="rows.length === 0"
      class="rounded-xl border border-dashed border-gray-200 px-3.5 py-4 text-center text-xs text-gray-500 dark:border-dark-600 dark:text-gray-400"
    >
      暂无可配置的官方原价档位。
    </p>

    <fieldset
      v-for="row in rows"
      :key="row.tier"
      :disabled="disabled"
      class="min-w-0 space-y-3 rounded-xl border bg-white p-3.5 text-gray-900 transition-colors dark:bg-dark-800/70 dark:text-gray-100"
      :class="
        row.error
          ? 'border-red-300 dark:border-red-800/60'
          : 'border-gray-200 dark:border-dark-600'
      "
    >
      <legend class="px-1 text-sm font-semibold text-gray-900 dark:text-gray-100">
        <span>{{ tierLabel(row.tier) }}</span>
        <span class="ml-1.5 text-xs font-normal text-gray-500 dark:text-gray-400">
          {{ unitLabel(row.unit) }}
        </span>
      </legend>

      <div class="flex flex-wrap items-center justify-between gap-2">
        <label
          class="inline-flex items-center gap-2 text-sm font-medium text-gray-800 select-none dark:text-gray-200"
          :class="disabled ? 'cursor-not-allowed opacity-60' : 'cursor-pointer'"
        >
          <input
            type="checkbox"
            :checked="row.included"
            :disabled="disabled"
            :data-tier="row.tier"
            data-field="included"
            class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500 dark:bg-dark-900"
            @change="onIncludeChange(row.tier, $event)"
          />
          <span>设置 / 保留官方原价</span>
        </label>

        <span class="text-xs text-gray-500 dark:text-gray-400">
          {{ row.included ? '取消勾选将清除该档原价' : '未勾选，保存时不保留该档原价' }}
        </span>
      </div>

      <div v-if="row.included" class="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <div class="min-w-0 space-y-1">
          <label
            :for="fieldId(row.tier, 'amount')"
            class="block text-xs font-medium text-gray-700 dark:text-gray-300"
          >
            官方原价金额（{{ unitLabel(row.unit) }}）
          </label>
          <input
            :id="fieldId(row.tier, 'amount')"
            type="number"
            step="any"
            min="0"
            inputmode="decimal"
            autocomplete="off"
            :data-tier="row.tier"
            data-field="amount"
            :value="row.fields.amount"
            :disabled="disabled"
            :aria-invalid="Boolean(row.error)"
            :aria-describedby="row.error ? errorId(row.tier) : undefined"
            placeholder="例如 0.04"
            class="input"
            :class="{ 'input-error': Boolean(row.error) }"
            @input="onFieldChange(row.tier, 'amount', $event)"
          />
        </div>

        <div class="min-w-0 space-y-1">
          <label
            :for="fieldId(row.tier, 'currency')"
            class="block text-xs font-medium text-gray-700 dark:text-gray-300"
          >
            币种
          </label>
          <select
            :id="fieldId(row.tier, 'currency')"
            :data-tier="row.tier"
            data-field="currency"
            :value="row.fields.currency"
            :disabled="disabled"
            :aria-invalid="Boolean(row.error)"
            :aria-describedby="row.error ? errorId(row.tier) : undefined"
            class="input"
            :class="{ 'input-error': Boolean(row.error) }"
            @change="onFieldChange(row.tier, 'currency', $event)"
          >
            <option v-if="!row.fields.currency" value="" disabled>请选择币种</option>
            <option
              v-for="option in CURRENCY_OPTIONS"
              :key="option.value"
              :value="option.value"
            >
              {{ option.label }}
            </option>
            <option
              v-if="row.fields.currency && !isKnownCurrency(row.fields.currency)"
              :value="row.fields.currency"
            >
              {{ row.fields.currency }}
            </option>
          </select>
        </div>

        <div class="min-w-0 space-y-1">
          <label
            :for="fieldId(row.tier, 'source_name')"
            class="block text-xs font-medium text-gray-700 dark:text-gray-300"
          >
            来源名称
          </label>
          <input
            :id="fieldId(row.tier, 'source_name')"
            type="text"
            autocomplete="off"
            :data-tier="row.tier"
            data-field="source_name"
            :value="row.fields.source_name"
            :disabled="disabled"
            :aria-invalid="Boolean(row.error)"
            :aria-describedby="row.error ? errorId(row.tier) : undefined"
            placeholder="例如 官方定价页"
            class="input"
            :class="{ 'input-error': Boolean(row.error) }"
            @input="onFieldChange(row.tier, 'source_name', $event)"
          />
        </div>

        <div class="min-w-0 space-y-1">
          <label
            :for="fieldId(row.tier, 'verified_on')"
            class="block text-xs font-medium text-gray-700 dark:text-gray-300"
          >
            核验日期
          </label>
          <input
            :id="fieldId(row.tier, 'verified_on')"
            type="date"
            autocomplete="off"
            :data-tier="row.tier"
            data-field="verified_on"
            :value="row.fields.verified_on"
            :disabled="disabled"
            :aria-invalid="Boolean(row.error)"
            :aria-describedby="row.error ? errorId(row.tier) : undefined"
            class="input"
            :class="{ 'input-error': Boolean(row.error) }"
            @input="onFieldChange(row.tier, 'verified_on', $event)"
          />
        </div>

        <div class="min-w-0 space-y-1 sm:col-span-2">
          <label
            :for="fieldId(row.tier, 'source_url')"
            class="block text-xs font-medium text-gray-700 dark:text-gray-300"
          >
            HTTPS 来源链接
          </label>
          <input
            :id="fieldId(row.tier, 'source_url')"
            type="url"
            inputmode="url"
            autocomplete="off"
            :data-tier="row.tier"
            data-field="source_url"
            :value="row.fields.source_url"
            :disabled="disabled"
            :aria-invalid="Boolean(row.error)"
            :aria-describedby="row.error ? errorId(row.tier) : undefined"
            placeholder="https://example.com/pricing"
            class="input"
            :class="{ 'input-error': Boolean(row.error) }"
            @input="onFieldChange(row.tier, 'source_url', $event)"
          />
        </div>
      </div>

      <p
        v-if="row.error"
        :id="errorId(row.tier)"
        role="alert"
        class="input-error-text mt-0"
      >
        {{ row.error }}
      </p>
    </fieldset>
  </div>
</template>
