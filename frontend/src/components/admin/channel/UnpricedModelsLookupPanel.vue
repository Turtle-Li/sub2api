<template>
  <div
    v-if="models.length > 0"
    class="rounded-lg border border-indigo-200 bg-indigo-50/60 p-3 text-xs dark:border-indigo-800/70 dark:bg-indigo-950/25"
    data-testid="unpriced-models-lookup-panel"
  >
    <div class="flex flex-wrap items-start justify-between gap-2">
      <div class="min-w-0 flex-1">
        <p class="font-medium text-indigo-950 dark:text-indigo-100">
          {{ t('admin.pricingLookup.unpricedTitle', { count: models.length }) }}
        </p>
        <p class="mt-0.5 text-indigo-800/90 dark:text-indigo-200/80">
          {{ t('admin.pricingLookup.unpricedHint') }}
        </p>
        <div class="mt-2 flex flex-wrap gap-1">
          <span
            v-for="m in models"
            :key="m"
            class="inline-flex rounded bg-white/80 px-1.5 py-0.5 font-mono text-[11px] text-indigo-800 ring-1 ring-indigo-200 dark:bg-dark-800 dark:text-indigo-200 dark:ring-indigo-800"
          >
            {{ m }}
          </span>
        </div>
      </div>

      <div class="flex flex-shrink-0 flex-wrap items-center gap-2">
        <select
          v-model="targetCurrency"
          class="input h-8 w-20 px-2 py-1 text-xs"
          :disabled="disabled || lookingUp || applying"
          :aria-label="t('admin.pricingLookup.lookupCurrency')"
        >
          <option value="USD">USD</option>
          <option value="CNY">CNY</option>
        </select>
        <button
          type="button"
          class="btn btn-primary px-3 py-1.5 text-xs"
          data-testid="unpriced-models-lookup-btn"
          :disabled="disabled || lookingUp || applying"
          @click="runLookup"
        >
          {{ t(lookingUp ? 'admin.pricingLookup.lookingUpUnpriced' : 'admin.pricingLookup.lookupUnpricedBtn') }}
        </button>
      </div>
    </div>

    <p v-if="lookupError" role="alert" class="mt-2 text-red-700 dark:text-red-300">
      {{ lookupError }}
    </p>

    <!-- Review table -->
    <div v-if="rows.length > 0" class="mt-3 space-y-2.5 border-t border-indigo-200/80 pt-3 dark:border-indigo-800/70">
      <p class="font-medium text-gray-900 dark:text-white">{{ t('admin.pricingLookup.reviewTableTitle') }}</p>
      <div class="overflow-x-auto rounded-md border border-gray-200 bg-white dark:border-dark-600 dark:bg-dark-800">
        <table class="min-w-full divide-y divide-gray-200 text-xs dark:divide-dark-600">
          <thead class="bg-gray-50 dark:bg-dark-900/50">
            <tr>
              <th class="w-8 px-2 py-1.5 text-center"></th>
              <th class="px-2 py-1.5 text-left font-medium text-gray-600 dark:text-gray-300">{{ t('admin.pricingLookup.colModel') }}</th>
              <th class="px-2 py-1.5 text-left font-medium text-gray-600 dark:text-gray-300">{{ t('admin.pricingLookup.colSource') }}</th>
              <th class="px-2 py-1.5 text-left font-medium text-gray-600 dark:text-gray-300">{{ t('admin.pricingLookup.colCurrency') }}</th>
              <th class="px-2 py-1.5 text-left font-medium text-gray-600 dark:text-gray-300">{{ t('admin.pricingLookup.colInput') }}</th>
              <th class="px-2 py-1.5 text-left font-medium text-gray-600 dark:text-gray-300">{{ t('admin.pricingLookup.colOutput') }}</th>
              <th class="px-2 py-1.5 text-left font-medium text-gray-600 dark:text-gray-300">{{ t('admin.pricingLookup.colCacheWrite') }}</th>
              <th class="px-2 py-1.5 text-left font-medium text-gray-600 dark:text-gray-300">{{ t('admin.pricingLookup.colCacheRead') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-for="row in rows" :key="row.model">
              <td class="px-2 py-1.5 text-center">
                <input
                  v-model="row.selected"
                  type="checkbox"
                  class="rounded border-gray-300 text-primary-600"
                />
              </td>
              <td class="px-2 py-1.5">
                <div class="font-mono font-medium text-gray-900 dark:text-white">{{ row.model }}</div>
                <div v-if="row.notes || row.error" class="mt-0.5 max-w-[240px] truncate text-[11px]" :class="row.error ? 'text-red-600 dark:text-red-400' : 'text-gray-500 dark:text-gray-400'" :title="row.error || row.notes">
                  {{ row.error || row.notes }}
                </div>
              </td>
              <td class="px-2 py-1.5 whitespace-nowrap">
                <span
                  class="inline-flex rounded px-1.5 py-0.5 text-[11px]"
                  :class="row.found
                    ? 'bg-green-100 text-green-800 dark:bg-green-900/30 dark:text-green-300'
                    : 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-400'"
                >
                  {{ row.found ? sourceLabel(row.source) : t('admin.pricingLookup.testNotFound') }}
                </span>
                <a
                  v-if="row.source_url"
                  :href="row.source_url"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="ml-1.5 text-[11px] text-primary-600 hover:underline dark:text-primary-400"
                >
                  {{ t('admin.pricingLookup.sourceLink') }}
                </a>
              </td>
              <td class="px-2 py-1.5">
                <select v-model="row.currency" class="input h-7 w-16 px-1.5 py-0.5 text-xs">
                  <option value="USD">USD</option>
                  <option value="CNY">CNY</option>
                </select>
              </td>
              <td class="px-2 py-1.5">
                <input v-model="row.input_mtok" type="number" step="any" min="0" class="input h-7 w-20 px-1.5 py-0.5 text-xs" placeholder="-" />
              </td>
              <td class="px-2 py-1.5">
                <input v-model="row.output_mtok" type="number" step="any" min="0" class="input h-7 w-20 px-1.5 py-0.5 text-xs" placeholder="-" />
              </td>
              <td class="px-2 py-1.5">
                <input v-model="row.cache_write_mtok" type="number" step="any" min="0" class="input h-7 w-20 px-1.5 py-0.5 text-xs" placeholder="-" />
              </td>
              <td class="px-2 py-1.5">
                <input v-model="row.cache_read_mtok" type="number" step="any" min="0" class="input h-7 w-20 px-1.5 py-0.5 text-xs" placeholder="-" />
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-3">
        <label class="inline-flex items-center gap-2 text-xs text-gray-700 dark:text-gray-300">
          <input v-model="saveToGlobal" type="checkbox" class="rounded border-gray-300 text-primary-600" />
          {{ t('admin.pricingLookup.saveToGlobalDefault') }}
        </label>
        <button
          type="button"
          class="btn btn-primary px-3 py-1.5 text-xs"
          data-testid="unpriced-models-apply-btn"
          :disabled="disabled || applying || selectedValidRows.length === 0"
          @click="applySelected"
        >
          {{ t('admin.pricingLookup.applySelectedBtn', { count: selectedValidRows.length }) }}
        </button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import channelsAPI from '@/api/admin/channels'
import settingsAPI, { type CustomModelPricingEntry, type ModelPricingLookupResult } from '@/api/admin/settings'
import { useAppStore } from '@/stores'
import { extractApiErrorMessage } from '@/utils/apiError'
import {
  createDefaultTimePricingForm,
  perTokenToMTok,
  type PricingCurrency,
  type PricingFormEntry,
} from './types'

const CN_PLATFORMS = new Set(['kimi', 'deepseek', 'zhipu', 'minimax'])

interface EditableLookupRow {
  model: string
  selected: boolean
  found: boolean
  source: string
  source_url: string
  notes: string
  error: string
  currency: PricingCurrency
  input_mtok: string
  output_mtok: string
  cache_write_mtok: string
  cache_write_1h_mtok: string
  cache_read_mtok: string
}

const props = defineProps<{
  models: string[]
  platform: string
  disabled?: boolean
}>()

const emit = defineEmits<{
  apply: [payload: { entries: PricingFormEntry[]; savedToGlobal: boolean }]
}>()

const { t } = useI18n()
const app = useAppStore()

const targetCurrency = ref<PricingCurrency>(CN_PLATFORMS.has(props.platform) ? 'CNY' : 'USD')
const lookingUp = ref(false)
const applying = ref(false)
const lookupError = ref('')
const saveToGlobal = ref(true)
const rows = ref<EditableLookupRow[]>([])

watch(
  () => props.platform,
  (platform) => {
    targetCurrency.value = CN_PLATFORMS.has(platform) ? 'CNY' : 'USD'
    rows.value = []
    lookupError.value = ''
  }
)

watch(
  () => props.models.join(','),
  () => {
    rows.value = []
    lookupError.value = ''
  }
)

function toMTokStr(perToken?: number | null): string {
  const v = perTokenToMTok(perToken ?? null)
  return v == null ? '' : String(v)
}

function parseMTokNumber(raw: string): number | null {
  const trimmed = String(raw ?? '').trim()
  if (!trimmed) return null
  const num = Number(trimmed)
  if (!Number.isFinite(num) || num < 0) return null
  return num
}

function isRowValid(row: EditableLookupRow): boolean {
  const input = parseMTokNumber(row.input_mtok)
  const output = parseMTokNumber(row.output_mtok)
  return (input != null && input > 0) || (output != null && output > 0)
}

const selectedValidRows = computed(() => rows.value.filter(row => row.selected && isRowValid(row)))

async function runLookup() {
  if (lookingUp.value || props.models.length === 0) return
  lookingUp.value = true
  lookupError.value = ''
  try {
    const resp = await channelsAPI.lookupModelPricing({
      models: props.models.slice(0, 20),
      platform: props.platform,
      currency: targetCurrency.value,
      skip_local: false,
    })
    rows.value = (resp.results || []).map((item: ModelPricingLookupResult) => ({
      model: item.model,
      selected: !!item.found,
      found: !!item.found,
      source: item.source || '',
      source_url: item.source_url || '',
      notes: item.notes || '',
      error: item.error || '',
      currency: item.currency === 'CNY' ? 'CNY' : 'USD',
      input_mtok: toMTokStr(item.input_price),
      output_mtok: toMTokStr(item.output_price),
      cache_write_mtok: toMTokStr(item.cache_write_price),
      cache_write_1h_mtok: toMTokStr(item.cache_write_1h_price),
      cache_read_mtok: toMTokStr(item.cache_read_price),
    }))
  } catch (error) {
    lookupError.value = extractApiErrorMessage(error, t('admin.pricingLookup.lookupFailed'))
  } finally {
    lookingUp.value = false
  }
}

async function applySelected() {
  const chosen = selectedValidRows.value
  if (chosen.length === 0) {
    app.showError(t('admin.pricingLookup.noFoundToApply'))
    return
  }
  applying.value = true
  lookupError.value = ''
  try {
    if (saveToGlobal.value) {
      const globalItems: CustomModelPricingEntry[] = chosen.map(row => ({
        model: row.model,
        platform: props.platform,
        currency: row.currency,
        input_price: (parseMTokNumber(row.input_mtok) ?? 0) / 1e6,
        output_price: (parseMTokNumber(row.output_mtok) ?? 0) / 1e6,
        cache_write_price: (parseMTokNumber(row.cache_write_mtok) ?? 0) / 1e6,
        cache_write_1h_price: (parseMTokNumber(row.cache_write_1h_mtok) ?? 0) / 1e6,
        cache_read_price: (parseMTokNumber(row.cache_read_mtok) ?? 0) / 1e6,
        source: row.source || 'manual',
        source_url: row.source_url || '',
        notes: row.notes || '',
      }))
      await settingsAPI.upsertCustomModelPricingDefaults(globalItems)
    }

    const entries: PricingFormEntry[] = chosen.map(row => ({
      models: [row.model],
      billing_mode: 'token',
      currency: row.currency,
      input_price: parseMTokNumber(row.input_mtok),
      output_price: parseMTokNumber(row.output_mtok),
      cache_write_price: parseMTokNumber(row.cache_write_mtok),
      cache_write_1h_price: parseMTokNumber(row.cache_write_1h_mtok),
      cache_write_12h_price: null,
      cache_read_price: parseMTokNumber(row.cache_read_mtok),
      fast_multiplier: null,
      flex_multiplier: null,
      ultrafast_multiplier: null,
      reasoning_effort_multipliers: null,
      image_input_price: null,
      image_output_price: null,
      per_request_price: null,
      intervals: [],
      time_pricing: createDefaultTimePricingForm(),
    }))

    rows.value = []
    emit('apply', { entries, savedToGlobal: saveToGlobal.value })
  } catch (error) {
    lookupError.value = extractApiErrorMessage(error, t('admin.pricingLookup.saveFailed'))
  } finally {
    applying.value = false
  }
}

function sourceLabel(source?: string): string {
  if (!source) return '-'
  const key = `admin.pricingLookup.sourceLabels.${source}`
  const translated = t(key)
  return translated === key ? source : translated
}
</script>
