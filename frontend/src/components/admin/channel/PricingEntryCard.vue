<template>
  <div class="rounded-lg border border-gray-200 bg-gray-50 p-3 dark:border-dark-600 dark:bg-dark-800">
    <!-- Collapsed summary header (clickable) -->
    <div
      class="flex cursor-pointer select-none items-center gap-2"
      @click="collapsed = !collapsed"
    >
      <Icon
        :name="collapsed ? 'chevronRight' : 'chevronDown'"
        size="sm"
        :stroke-width="2"
        class="flex-shrink-0 text-gray-400 transition-transform duration-200"
      />

      <!-- Summary: model tags + billing badge -->
      <div v-if="collapsed" class="flex min-w-0 flex-1 items-center gap-2 overflow-hidden">
        <!-- Compact model tags (show first 3) -->
        <div class="flex min-w-0 flex-1 flex-wrap items-center gap-1">
          <span
            v-for="(m, i) in entry.models.slice(0, 3)"
            :key="i"
            class="inline-flex shrink-0 rounded px-1.5 py-0.5 text-xs"
            :class="getPlatformTagClass(props.platform || '')"
          >
            {{ m }}
          </span>
          <span
            v-if="entry.models.length > 3"
            class="whitespace-nowrap text-xs text-gray-400"
          >
            +{{ entry.models.length - 3 }}
          </span>
          <span
            v-if="entry.models.length === 0"
            class="text-xs italic text-gray-400"
          >
            {{ t('admin.channels.form.noModels') }}
          </span>
        </div>

        <!-- Billing mode and authored-unit badges -->
        <span
          class="flex-shrink-0 rounded-full bg-primary-100 px-2 py-0.5 text-xs font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300"
        >
          {{ billingModeLabel }}
        </span>
        <span
          class="flex-shrink-0 rounded-full bg-gray-200 px-2 py-0.5 text-xs font-medium text-gray-700 dark:bg-dark-700 dark:text-dark-200"
        >
          {{ pricingCurrency }}
        </span>
      </div>

      <!-- Expanded: show the label "Pricing Entry" or similar -->
      <div v-else class="flex-1 text-xs font-medium text-gray-500 dark:text-gray-400">
        {{ t('admin.channels.form.pricingEntry') }}
      </div>

      <!-- Remove button (always visible, stop propagation) -->
      <button
        type="button"
        @click.stop="emit('remove')"
        class="flex-shrink-0 rounded p-1 text-gray-400 hover:text-red-500"
      >
        <Icon name="trash" size="sm" />
      </button>
    </div>

    <!-- Expandable content with transition -->
    <div
      class="collapsible-content"
      :class="{ 'collapsible-content--collapsed': collapsed }"
    >
      <div class="collapsible-inner">
        <!-- Header: Models + billing mode + authored pricing unit -->
        <div class="mt-3 flex items-start gap-2">
          <div class="flex-1">
            <label class="text-xs font-medium text-gray-500 dark:text-gray-400">
              {{ t('admin.channels.form.models') }} <span class="text-red-500">*</span>
            </label>
            <ModelTagInput
              :models="entry.models"
              :platform="props.platform"
              @update:models="onModelsUpdate($event)"
              :placeholder="t('admin.channels.form.modelsPlaceholder')"
              class="mt-1"
            />
            <div v-if="entry.billing_mode === 'token' && entry.models.length === 1" class="mt-2 space-y-2 text-xs">
              <div class="flex flex-wrap items-center gap-2">
                <button type="button" class="text-primary-600 hover:underline disabled:opacity-50 dark:text-primary-400"
                  :disabled="defaultPricingState === 'admin.channels.form.defaultPricingLoading'" @click="fillDefaultPrices()">
                  {{ t('admin.channels.form.fillDefaultPricing') }}
                </button>
                <span class="text-gray-300 dark:text-dark-600">|</span>
                <button
                  type="button"
                  data-testid="pricing-entry-lookup-online"
                  class="text-indigo-600 hover:underline disabled:opacity-50 dark:text-indigo-400"
                  :disabled="onlineLoading"
                  @click="lookupOnlinePrices()"
                >
                  {{ t(onlineLoading ? 'admin.pricingLookup.lookingUpOnline' : 'admin.pricingLookup.lookupOnline') }}
                </button>
                <span v-if="defaultPricingState" role="status" class="text-gray-500 dark:text-gray-400" :title="defaultPricingFailure">
                  {{ t(defaultPricingState) }}
                </span>
              </div>

              <div
                v-if="onlineResult || onlineError"
                class="rounded-md border p-2.5"
                :class="onlineResult?.found
                  ? 'border-indigo-200 bg-indigo-50/70 dark:border-indigo-800/70 dark:bg-indigo-950/30'
                  : 'border-amber-200 bg-amber-50/70 dark:border-amber-800/70 dark:bg-amber-950/30'"
              >
                <div v-if="onlineResult?.found" class="space-y-1.5">
                  <div class="flex flex-wrap items-center justify-between gap-2 font-medium text-gray-900 dark:text-white">
                    <span>
                      {{ t('admin.pricingLookup.onlinePreviewTitle') }}
                      <span v-if="onlineResult.source" class="ml-1 rounded bg-white/80 px-1.5 py-0.5 text-[11px] text-indigo-700 dark:bg-dark-800 dark:text-indigo-300">
                        {{ onlineSourceLabel(onlineResult.source) }}
                      </span>
                    </span>
                    <a
                      v-if="onlineResult.source_url"
                      :href="onlineResult.source_url"
                      target="_blank"
                      rel="noopener noreferrer"
                      class="text-[11px] font-normal text-primary-600 hover:underline dark:text-primary-400"
                    >
                      {{ t('admin.pricingLookup.sourceLink') }}
                    </a>
                  </div>
                  <div class="flex flex-wrap gap-x-3 gap-y-1 text-gray-700 dark:text-gray-200">
                    <span>{{ t('admin.pricingLookup.colInput') }}: <strong>{{ formatPerTokenMTok(onlineResult.input_price) }} {{ onlineResult.currency || pricingCurrency }}</strong></span>
                    <span>{{ t('admin.pricingLookup.colOutput') }}: <strong>{{ formatPerTokenMTok(onlineResult.output_price) }} {{ onlineResult.currency || pricingCurrency }}</strong></span>
                    <span v-if="onlineResult.cache_write_price">{{ t('admin.pricingLookup.colCacheWrite') }}: <strong>{{ formatPerTokenMTok(onlineResult.cache_write_price) }}</strong></span>
                    <span v-if="onlineResult.cache_read_price">{{ t('admin.pricingLookup.colCacheRead') }}: <strong>{{ formatPerTokenMTok(onlineResult.cache_read_price) }}</strong></span>
                  </div>
                  <p v-if="onlineResult.notes" class="text-[11px] text-gray-600 dark:text-gray-400">{{ onlineResult.notes }}</p>
                  <label class="inline-flex items-center gap-1.5 text-[11px] text-gray-700 dark:text-gray-300">
                    <input v-model="saveOnlineToGlobal" type="checkbox" class="rounded border-gray-300 text-primary-600" />
                    {{ t('admin.pricingLookup.saveToGlobalDefault') }}
                  </label>
                  <div class="flex items-center gap-2 pt-1">
                    <button
                      type="button"
                      class="btn btn-primary px-2.5 py-1 text-xs"
                      :disabled="applyingOnline"
                      @click="applyOnlineResult()"
                    >
                      {{ t('admin.pricingLookup.applyOnlinePrice') }}
                    </button>
                    <button
                      type="button"
                      class="btn btn-secondary px-2.5 py-1 text-xs"
                      :disabled="applyingOnline"
                      @click="clearOnlineResult()"
                    >
                      {{ t('admin.pricingLookup.cancel') }}
                    </button>
                  </div>
                </div>
                <div v-else class="flex items-center justify-between gap-2 text-amber-800 dark:text-amber-200">
                  <span>{{ onlineError || onlineResult?.notes || t('admin.pricingLookup.testNotFound') }}</span>
                  <button type="button" class="underline" @click="clearOnlineResult()">{{ t('admin.pricingLookup.cancel') }}</button>
                </div>
              </div>
            </div>
          </div>
          <div class="w-40">
            <label class="text-xs font-medium text-gray-500 dark:text-gray-400">
              {{ t('admin.channels.form.billingMode') }}
            </label>
            <Select
              :modelValue="entry.billing_mode"
              @update:modelValue="emit('update', {
                ...entry,
                billing_mode: $event as BillingMode,
                intervals: [],
                time_pricing: { ...entry.time_pricing, periods: [] },
              })"
              :options="billingModeOptions"
              class="mt-1"
            />
          </div>
          <div class="w-28">
            <label class="text-xs font-medium text-gray-500 dark:text-gray-400">
              {{ t('admin.channels.form.currency') }}
            </label>
            <Select
              data-testid="pricing-entry-currency"
              :modelValue="pricingCurrency"
              @update:modelValue="emit('update', { ...entry, currency: normalizePricingCurrency($event) })"
              :options="currencyOptions"
              class="mt-1"
            />
          </div>
        </div>
        <p class="mt-2 text-xs text-amber-700 dark:text-amber-300">
          {{ t('admin.channels.form.currencyUnitHint') }}
        </p>

        <!-- Token mode -->
        <div v-if="entry.billing_mode === 'token'">
          <!-- Default prices (fallback when no interval matches) -->
          <label class="mt-3 block text-xs font-medium text-gray-500 dark:text-gray-400">
            {{ t('admin.channels.form.defaultPrices') }}
            <span class="ml-1 font-normal text-gray-400">{{ pricingCurrency }}/MTok</span>
          </label>
          <div class="pricing-default-grid mt-1 grid gap-2">
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.inputPrice') }}</label>
              <input :value="entry.input_price" @input="emitField('input_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.outputPrice') }}</label>
              <input :value="entry.output_price" @input="emitField('output_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t(props.platform === 'openai' ? 'admin.channels.form.cacheWrite30mPrice' : 'admin.channels.form.cacheWrite5mPrice') }}</label>
              <input :value="entry.cache_write_price" @input="emitField('cache_write_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
            </div>
            <div v-if="props.platform !== 'openai'">
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.cacheWrite1hPrice') }}</label>
              <input :value="entry.cache_write_1h_price" @input="emitField('cache_write_1h_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
            </div>
            <div v-if="props.platform === 'openai'">
              <label class="text-xs text-gray-400" :title="t('admin.channels.form.cacheWrite12hHint')">{{ t('admin.channels.form.cacheWrite12hPrice') }}</label>
              <input :value="entry.cache_write_12h_price" @input="emitField('cache_write_12h_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.cacheReadPrice') }}</label>
              <input :value="entry.cache_read_price" @input="emitField('cache_read_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.imageInputPrice') }}</label>
              <input :value="entry.image_input_price" @input="emitField('image_input_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.imageTokenPrice') }}</label>
              <input :value="entry.image_output_price" @input="emitField('image_output_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
            </div>
          </div>

          <div v-if="enableTierMultipliers" class="mt-3 grid max-w-3xl grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.fastMultiplier') }}</label>
              <input :value="entry.fast_multiplier" @input="emitField('fast_multiplier', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0.000001" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.multiplierPlaceholder')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.flexMultiplier') }}</label>
              <input :value="entry.flex_multiplier" @input="emitField('flex_multiplier', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0.000001" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.multiplierPlaceholder')" />
            </div>
            <div v-if="props.platform === 'openai'">
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.ultrafastMultiplier') }}</label>
              <input :value="entry.ultrafast_multiplier" @input="emitField('ultrafast_multiplier', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0.000001" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.multiplierPlaceholder')" />
            </div>
          </div>

          <GroupPricingPreview v-if="linkedGroups" :entry="entry" :groups="linkedGroups" />

          <!-- Channel token intervals; the group long-context toggle controls whether tiers apply. -->
          <div v-if="!hideTokenIntervals" class="mt-3">
            <div class="flex items-center justify-between">
              <label class="text-xs font-medium text-gray-500 dark:text-gray-400">
                {{ t('admin.channels.form.intervals') }}
                <span class="ml-1 font-normal text-gray-400">(min, max]</span>
              </label>
              <button type="button" @click="addInterval" class="text-xs text-primary-600 hover:text-primary-700">
                + {{ t('admin.channels.form.addInterval') }}
              </button>
            </div>
            <div v-if="entry.intervals && entry.intervals.length > 0" class="mt-2 space-y-2">
              <IntervalRow
                v-for="(iv, idx) in entry.intervals"
                :key="idx"
                :interval="iv"
                :platform="props.platform"
                :mode="entry.billing_mode"
                :currency="pricingCurrency"
                :enable-multipliers="enableTierMultipliers"
                @update="updateInterval(idx, $event)"
                @remove="removeInterval(idx)"
              />
            </div>
          </div>

          <TimePricingSection
            v-if="enableTimePricing"
            :model-value="entry.time_pricing"
            @update:model-value="emit('update', { ...entry, time_pricing: $event })"
          />
        </div>

        <!-- Per-request mode -->
        <div v-else-if="entry.billing_mode === 'per_request'">
          <!-- Default per-request price -->
          <label class="mt-3 block text-xs font-medium text-gray-500 dark:text-gray-400">
            {{ t('admin.channels.form.defaultPerRequestPrice') }}
            <span class="ml-1 font-normal text-gray-400">{{ pricingCurrency }}</span>
          </label>
          <div class="mt-1 w-48">
            <input :value="entry.per_request_price" @input="emitField('per_request_price', ($event.target as HTMLInputElement).value)"
              type="number" step="any" min="0" class="input text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
          </div>

          <!-- Tiers -->
          <div class="mt-3 flex items-center justify-between">
            <label class="text-xs font-medium text-gray-500 dark:text-gray-400">
              {{ t('admin.channels.form.requestTiers') }}
            </label>
            <button type="button" @click="addInterval" class="text-xs text-primary-600 hover:text-primary-700">
              + {{ t('admin.channels.form.addTier') }}
            </button>
          </div>
          <div v-if="entry.intervals && entry.intervals.length > 0" class="mt-2 space-y-2">
            <IntervalRow
              v-for="(iv, idx) in entry.intervals"
              :key="idx"
                :interval="iv"
                :mode="entry.billing_mode"
                :currency="pricingCurrency"
              @update="updateInterval(idx, $event)"
              @remove="removeInterval(idx)"
            />
          </div>
          <div v-else class="mt-2 rounded border border-dashed border-gray-300 p-3 text-center text-xs text-gray-400 dark:border-dark-500">
            {{ t('admin.channels.form.noTiersYet') }}
          </div>
        </div>

        <!-- Image/video mode -->
        <div v-else-if="entry.billing_mode === 'image' || entry.billing_mode === 'video'">
          <!-- Default image price (per-request, same as per_request mode) -->
          <label class="mt-3 block text-xs font-medium text-gray-500 dark:text-gray-400">
            {{ entry.billing_mode === 'video' ? t('admin.channels.form.defaultVideoPrice') : t('admin.channels.form.defaultImagePrice') }}
            <span class="ml-1 font-normal text-gray-400">{{ pricingCurrency }}</span>
          </label>
          <div class="mt-1 w-48">
            <input :value="entry.per_request_price" @input="emitField('per_request_price', ($event.target as HTMLInputElement).value)"
              type="number" step="any" min="0" class="input text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
          </div>

          <!-- Image tiers -->
          <div class="mt-3 flex items-center justify-between">
            <label class="text-xs font-medium text-gray-500 dark:text-gray-400">
              {{ entry.billing_mode === 'video' ? t('admin.channels.form.videoTiers') : t('admin.channels.form.imageTiers') }}
            </label>
            <button type="button" @click="addMediaTier" class="text-xs text-primary-600 hover:text-primary-700">
              + {{ t('admin.channels.form.addTier') }}
            </button>
          </div>
          <div v-if="entry.intervals && entry.intervals.length > 0" class="mt-2 space-y-2">
            <IntervalRow
              v-for="(iv, idx) in entry.intervals"
              :key="idx"
                :interval="iv"
                :mode="entry.billing_mode"
                :currency="pricingCurrency"
              @update="updateInterval(idx, $event)"
              @remove="removeInterval(idx)"
            />
          </div>
        </div>

        <div class="mt-3 border-t border-gray-200 pt-3 dark:border-dark-600" data-testid="reasoning-effort-multipliers">
          <div class="flex items-center justify-between gap-2">
            <label class="text-xs font-medium text-gray-500 dark:text-gray-400">
              {{ t('admin.channels.form.reasoningEffortMultipliers') }}
            </label>
            <button
              v-if="Object.keys(entry.reasoning_effort_multipliers || {}).length"
              type="button"
              class="text-xs text-gray-500 hover:text-red-500"
              @click="emit('update', { ...entry, reasoning_effort_multipliers: null })"
            >
              {{ t('admin.channels.form.clearReasoningEffortMultipliers') }}
            </button>
          </div>
          <p class="mt-1 text-xs text-gray-400">{{ t('admin.channels.form.reasoningEffortMultipliersHint') }}</p>
          <div class="mt-2 grid grid-cols-2 gap-2 sm:grid-cols-4 lg:grid-cols-7">
            <label v-for="effort in REASONING_EFFORT_LEVELS" :key="effort" class="text-xs text-gray-500 dark:text-gray-400">
              {{ effort }}
              <input
                :value="entry.reasoning_effort_multipliers?.[effort]"
                :aria-label="t('admin.channels.form.reasoningEffortMultiplierLabel', { effort })"
                :aria-invalid="!isValidPositiveMultiplier(entry.reasoning_effort_multipliers?.[effort])"
                :data-reasoning-effort="effort"
                @input="updateReasoningEffortMultiplier(effort, ($event.target as HTMLInputElement).value)"
                type="number"
                step="any"
                min="0"
                class="input mt-0.5 text-sm"
                :placeholder="t('admin.channels.form.reasoningEffortMultiplierDefault')"
              />
            </label>
          </div>
          <p v-if="reasoningEffortMultiplierError" role="alert" class="mt-1 text-xs text-red-500">
            {{ reasoningEffortMultiplierError }}
          </p>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import IntervalRow from './IntervalRow.vue'
import ModelTagInput from './ModelTagInput.vue'
import TimePricingSection from './TimePricingSection.vue'
import type { PricingFormEntry, IntervalFormEntry } from './types'
import { normalizePricingCurrency, getPlatformTagClass, isValidPositiveMultiplier, validateReasoningEffortMultipliers } from './types'
import GroupPricingPreview from './GroupPricingPreview.vue'
import { useModelDefaultPricing } from './useModelDefaultPricing'
import type { AdminGroup } from '@/types'
import { REASONING_EFFORT_LEVELS, type ReasoningEffortLevel } from '@/constants/channel'
import type { BillingMode } from '@/api/admin/channels'

const { t } = useI18n()

const props = withDefaults(defineProps<{
  entry: PricingFormEntry
  platform?: string
  hideTokenIntervals?: boolean
  enableTimePricing?: boolean
  enableTierMultipliers?: boolean
  linkedGroups?: Pick<AdminGroup, 'id' | 'name' | 'platform' | 'subscription_type' | 'rate_multiplier' | 'model_pricing'>[]
}>(), {
  hideTokenIntervals: false,
  enableTimePricing: false,
  enableTierMultipliers: false,
})

const emit = defineEmits<{
  update: [entry: PricingFormEntry]
  remove: []
}>()

// Collapse state: entries with existing models default to collapsed
const collapsed = ref(props.entry.models.length > 0)

const billingModeOptions = computed(() => [
  { value: 'token', label: t('admin.channels.billingMode.token') },
  { value: 'per_request', label: t('admin.channels.billingMode.perRequest') },
  { value: 'image', label: t('admin.channels.billingMode.image') },
  { value: 'video', label: t('admin.channels.billingMode.video') }
])

const currencyOptions = [
  { value: 'USD', label: 'USD ($)' },
  { value: 'CNY', label: 'CNY (¥)' },
]

const pricingCurrency = computed(() => normalizePricingCurrency(props.entry.currency))

const billingModeLabel = computed(() => {
  const opt = billingModeOptions.value.find(o => o.value === props.entry.billing_mode)
  return opt ? opt.label : props.entry.billing_mode
})

const reasoningEffortMultiplierError = computed(() =>
  validateReasoningEffortMultipliers(props.entry.reasoning_effort_multipliers, t)
)

function updateReasoningEffortMultiplier(effort: ReasoningEffortLevel, value: string) {
  const multipliers = { ...props.entry.reasoning_effort_multipliers }
  if (value === '') delete multipliers[effort]
  else multipliers[effort] = value
  emit('update', {
    ...props.entry,
    reasoning_effort_multipliers: Object.keys(multipliers).length ? multipliers : null,
  })
}

function emitField(field: keyof PricingFormEntry, value: string) {
  emit('update', { ...props.entry, [field]: value === '' ? null : value })
}

function addInterval() {
  const intervals = [...(props.entry.intervals || [])]
  intervals.push({
    min_tokens: 0, max_tokens: null, tier_label: '',
    input_price: null, output_price: null, cache_write_price: null,
    cache_write_1h_price: null,
    cache_write_12h_price: null,
    cache_read_price: null, per_request_price: null,
    input_multiplier: null, output_multiplier: null,
    cache_write_multiplier: null, cache_read_multiplier: null,
    sort_order: intervals.length
  })
  emit('update', { ...props.entry, intervals })
}

function addMediaTier() {
  const intervals = [...(props.entry.intervals || [])]
  const labels = props.entry.billing_mode === 'video'
    ? ['480p', '720p', '1080p']
    : ['1K', '2K', '4K', '8K', 'HD']
  intervals.push({
    min_tokens: 0, max_tokens: null, tier_label: labels[intervals.length] || '',
    input_price: null, output_price: null, cache_write_price: null,
    cache_write_1h_price: null,
    cache_write_12h_price: null,
    cache_read_price: null, per_request_price: null,
    input_multiplier: null, output_multiplier: null,
    cache_write_multiplier: null, cache_read_multiplier: null,
    sort_order: intervals.length
  })
  emit('update', { ...props.entry, intervals })
}

function updateInterval(idx: number, updated: IntervalFormEntry) {
  const intervals = [...(props.entry.intervals || [])]
  intervals[idx] = updated
  emit('update', { ...props.entry, intervals })
}

function removeInterval(idx: number) {
  const intervals = [...(props.entry.intervals || [])]
  intervals.splice(idx, 1)
  emit('update', { ...props.entry, intervals })
}

const {
  state: defaultPricingState,
  failure: defaultPricingFailure,
  fillDefaultPrices,
  onModelsUpdate,
  onlineLoading,
  onlineError,
  onlineResult,
  saveOnlineToGlobal,
  applyingOnline,
  lookupOnlinePrices,
  applyOnlineResult,
  clearOnlineResult,
} = useModelDefaultPricing(() => props.entry, entry => emit('update', entry), () => props.platform)

function formatPerTokenMTok(value?: number | null): string {
  if (value == null || !Number.isFinite(value) || value <= 0) return '-'
  return Number((value * 1e6).toPrecision(6)).toString()
}

function onlineSourceLabel(source?: string): string {
  if (!source) return ''
  const key = `admin.pricingLookup.sourceLabels.${source}`
  const translated = t(key)
  return translated === key ? source : translated
}
</script>

<style scoped>
.pricing-default-grid {
  grid-template-columns: repeat(auto-fit, minmax(8rem, 1fr));
}

.collapsible-content {
  display: grid;
  grid-template-rows: 1fr;
  transition: grid-template-rows 0.25s ease;
}

.collapsible-content--collapsed {
  grid-template-rows: 0fr;
}

.collapsible-inner {
  overflow: hidden;
}
</style>
