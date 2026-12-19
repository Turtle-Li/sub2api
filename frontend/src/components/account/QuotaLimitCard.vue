<script setup lang="ts">
import { ref, watch, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { getActivePinia } from 'pinia'
import QuotaDimensionRow from './QuotaDimensionRow.vue'
import { useAppStore } from '@/stores/app'
import { pricingCurrencyFromPublicSettings } from '@/utils/settlementCurrency'
import {
  QUOTA_CURRENCY_CNY,
  QUOTA_CURRENCY_USD,
  getQuotaCurrencySymbol,
  normalizeQuotaCurrency,
  type QuotaCurrency,
  type QuotaThresholdType,
  type QuotaResetMode,
} from '@/constants/account'

const { t } = useI18n()
const appStore = getActivePinia() ? useAppStore() : null

const props = withDefaults(defineProps<{
  quotaCurrency?: QuotaCurrency | null
  totalLimit: number | null
  dailyLimit: number | null
  dailyRequestLimit?: number | null
  weeklyLimit: number | null
  monthlyLimit?: number | null
  dailyResetMode: QuotaResetMode | null
  dailyResetHour: number | null
  weeklyResetMode: QuotaResetMode | null
  weeklyResetDay: number | null
  weeklyResetHour: number | null
  monthlyResetMode?: QuotaResetMode | null
  monthlyResetDay?: number | null
  monthlyResetHour?: number | null
  resetTimezone: string | null
  quotaNotifyGlobalEnabled?: boolean
  quotaNotifyDailyEnabled?: boolean | null
  quotaNotifyDailyThreshold?: number | null
  quotaNotifyDailyThresholdType?: QuotaThresholdType | null
  quotaNotifyWeeklyEnabled?: boolean | null
  quotaNotifyWeeklyThreshold?: number | null
  quotaNotifyWeeklyThresholdType?: QuotaThresholdType | null
  quotaNotifyMonthlyEnabled?: boolean | null
  quotaNotifyMonthlyThreshold?: number | null
  quotaNotifyMonthlyThresholdType?: QuotaThresholdType | null
  quotaNotifyTotalEnabled?: boolean | null
  quotaNotifyTotalThreshold?: number | null
  quotaNotifyTotalThresholdType?: QuotaThresholdType | null
}>(), {
  quotaCurrency: null,
  quotaNotifyGlobalEnabled: false,
  dailyRequestLimit: null,
  monthlyLimit: null,
  monthlyResetMode: null,
  monthlyResetDay: null,
  monthlyResetHour: null,
  quotaNotifyDailyEnabled: null,
  quotaNotifyDailyThreshold: null,
  quotaNotifyDailyThresholdType: null,
  quotaNotifyWeeklyEnabled: null,
  quotaNotifyWeeklyThreshold: null,
  quotaNotifyWeeklyThresholdType: null,
  quotaNotifyMonthlyEnabled: null,
  quotaNotifyMonthlyThreshold: null,
  quotaNotifyMonthlyThresholdType: null,
  quotaNotifyTotalEnabled: null,
  quotaNotifyTotalThreshold: null,
  quotaNotifyTotalThresholdType: null,
})

const emit = defineEmits<{
  'update:quotaCurrency': [value: QuotaCurrency | null]
  'update:totalLimit': [value: number | null]
  'update:dailyLimit': [value: number | null]
  'update:dailyRequestLimit': [value: number | null]
  'update:weeklyLimit': [value: number | null]
  'update:monthlyLimit': [value: number | null]
  'update:dailyResetMode': [value: QuotaResetMode | null]
  'update:dailyResetHour': [value: number | null]
  'update:weeklyResetMode': [value: QuotaResetMode | null]
  'update:weeklyResetDay': [value: number | null]
  'update:weeklyResetHour': [value: number | null]
  'update:monthlyResetMode': [value: QuotaResetMode | null]
  'update:monthlyResetDay': [value: number | null]
  'update:monthlyResetHour': [value: number | null]
  'update:resetTimezone': [value: string | null]
  'update:quotaNotifyDailyEnabled': [value: boolean | null]
  'update:quotaNotifyDailyThreshold': [value: number | null]
  'update:quotaNotifyDailyThresholdType': [value: QuotaThresholdType | null]
  'update:quotaNotifyWeeklyEnabled': [value: boolean | null]
  'update:quotaNotifyWeeklyThreshold': [value: number | null]
  'update:quotaNotifyWeeklyThresholdType': [value: QuotaThresholdType | null]
  'update:quotaNotifyMonthlyEnabled': [value: boolean | null]
  'update:quotaNotifyMonthlyThreshold': [value: number | null]
  'update:quotaNotifyMonthlyThresholdType': [value: QuotaThresholdType | null]
  'update:quotaNotifyTotalEnabled': [value: boolean | null]
  'update:quotaNotifyTotalThreshold': [value: number | null]
  'update:quotaNotifyTotalThresholdType': [value: QuotaThresholdType | null]
}>()

const sitePricing = computed(() => pricingCurrencyFromPublicSettings(appStore?.cachedPublicSettings))

const enabled = computed(() =>
  (props.totalLimit != null && props.totalLimit > 0) ||
  (props.dailyLimit != null && props.dailyLimit > 0) ||
  (props.dailyRequestLimit != null && props.dailyRequestLimit > 0) ||
  (props.weeklyLimit != null && props.weeklyLimit > 0) ||
  (props.monthlyLimit != null && props.monthlyLimit > 0)
)

const effectiveCurrency = computed<QuotaCurrency>(() => {
  if (props.quotaCurrency) {
    return normalizeQuotaCurrency(props.quotaCurrency)
  }
  return QUOTA_CURRENCY_USD
})

const currencySymbol = computed(() => getQuotaCurrencySymbol(effectiveCurrency.value))

const cnyExampleFor100USD = computed(() => {
  const val = 100 * sitePricing.value.usdToCNYRate
  return Number.isInteger(val) ? String(val) : val.toFixed(0)
})

const localEnabled = ref(enabled.value)
const collapsed = ref(false)

// Sync when props change externally
watch(enabled, (val) => {
  localEnabled.value = val
})

// When toggle is turned on without explicit currency, default to site settlement currency;
// when turned off, clear all values and expand.
watch(localEnabled, (val) => {
  if (val) {
    if (!props.quotaCurrency) {
      emit('update:quotaCurrency', sitePricing.value.settlementCurrency === QUOTA_CURRENCY_CNY ? QUOTA_CURRENCY_CNY : QUOTA_CURRENCY_USD)
    }
    return
  }
  collapsed.value = false
  emit('update:quotaCurrency', null)
  emit('update:totalLimit', null)
  emit('update:dailyLimit', null)
  emit('update:dailyRequestLimit', null)
  emit('update:weeklyLimit', null)
  emit('update:monthlyLimit', null)
  emit('update:dailyResetMode', null)
  emit('update:dailyResetHour', null)
  emit('update:weeklyResetMode', null)
  emit('update:weeklyResetDay', null)
  emit('update:weeklyResetHour', null)
  emit('update:monthlyResetMode', null)
  emit('update:monthlyResetDay', null)
  emit('update:monthlyResetHour', null)
  emit('update:resetTimezone', null)
})

// Common timezone options
const timezoneOptions = [
  'UTC', 'Asia/Shanghai', 'Asia/Tokyo', 'Asia/Seoul', 'Asia/Singapore', 'Asia/Kolkata',
  'Asia/Dubai', 'Europe/London', 'Europe/Paris', 'Europe/Berlin', 'Europe/Moscow',
  'America/New_York', 'America/Chicago', 'America/Denver', 'America/Los_Angeles',
  'America/Sao_Paulo', 'Australia/Sydney', 'Pacific/Auckland',
]

// Hours for dropdown (0-23)
const hourOptions = Array.from({ length: 24 }, (_, i) => i)

// Day of week options
const dayOptions = [
  { value: 1, key: 'monday' },
  { value: 2, key: 'tuesday' },
  { value: 3, key: 'wednesday' },
  { value: 4, key: 'thursday' },
  { value: 5, key: 'friday' },
  { value: 6, key: 'saturday' },
  { value: 0, key: 'sunday' },
]

// Day of month options (1-31)
const monthDayOptions = Array.from({ length: 31 }, (_, i) => i + 1)

// Precomputed hint strings for the weekly fixed mode
const weeklyFixedHint = computed(() => {
  const dayKey = dayOptions.find(d => d.value === (props.weeklyResetDay ?? 1))?.key || 'monday'
  return t('admin.accounts.quotaWeeklyLimitHintFixed', {
    day: t('admin.accounts.dayOfWeek.' + dayKey),
    hour: String(props.weeklyResetHour ?? 0).padStart(2, '0'),
    timezone: props.resetTimezone || 'UTC',
  })
})

const monthlyFixedHint = computed(() =>
  t('admin.accounts.quotaMonthlyLimitHintFixed', {
    day: props.monthlyResetDay ?? 1,
    hour: String(props.monthlyResetHour ?? 0).padStart(2, '0'),
    timezone: props.resetTimezone || 'UTC',
  })
)

const dailyFixedHint = computed(() =>
  t('admin.accounts.quotaDailyLimitHintFixed', {
    hour: String(props.dailyResetHour ?? 0).padStart(2, '0'),
    timezone: props.resetTimezone || 'UTC',
  })
)
</script>

<template>
  <div class="rounded-lg border border-gray-200 dark:border-dark-600">
      <!-- Header: toggle + collapse -->
      <div class="flex items-center justify-between p-4" :class="{ 'pb-0': localEnabled && !collapsed }">
        <div class="flex items-center gap-2 flex-1 cursor-pointer" @click="localEnabled && (collapsed = !collapsed)">
          <svg v-if="localEnabled" class="h-4 w-4 text-gray-400 transition-transform" :class="{ '-rotate-90': collapsed }" viewBox="0 0 20 20" fill="currentColor">
            <path fill-rule="evenodd" d="M5.23 7.21a.75.75 0 011.06.02L10 11.168l3.71-3.938a.75.75 0 111.08 1.04l-4.25 4.5a.75.75 0 01-1.08 0l-4.25-4.5a.75.75 0 01.02-1.06z" clip-rule="evenodd" />
          </svg>
          <div>
            <div class="flex items-center gap-2">
              <label class="input-label mb-0 cursor-pointer">{{ t('admin.accounts.quotaLimitToggle') }}</label>
              <span
                v-if="localEnabled"
                class="inline-flex items-center rounded bg-gray-100 px-1.5 py-0.5 text-[10px] font-medium text-gray-600 dark:bg-dark-700 dark:text-gray-300"
              >
                {{ currencySymbol }} {{ effectiveCurrency }}
              </span>
            </div>
            <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.accounts.quotaLimitToggleHint') }}
            </p>
          </div>
        </div>
        <button
          type="button"
          role="switch"
          :aria-checked="localEnabled"
          :aria-label="t('admin.accounts.quotaLimitToggle')"
          @click="localEnabled = !localEnabled"
          :class="[
            'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2',
            localEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
          ]"
        >
          <span
            :class="[
              'pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
              localEnabled ? 'translate-x-5' : 'translate-x-0'
            ]"
          />
        </button>
      </div>

      <!-- Collapsible content -->
      <div v-if="localEnabled && !collapsed" class="space-y-3 p-4 pt-3">
        <!-- Quota currency selector -->
        <div class="rounded-md bg-gray-50 p-2.5 dark:bg-dark-700/50">
          <div class="flex items-center justify-between gap-3 flex-wrap">
            <label class="text-xs font-medium text-gray-700 dark:text-gray-300">
              {{ t('admin.accounts.quotaCurrency') }}
            </label>
            <div class="inline-flex rounded-md border border-gray-200 bg-white p-0.5 dark:border-dark-600 dark:bg-dark-800">
              <button
                type="button"
                data-testid="quota-currency-cny"
                @click="emit('update:quotaCurrency', QUOTA_CURRENCY_CNY)"
                :class="[
                  'rounded px-2.5 py-1 text-xs font-medium transition-colors',
                  effectiveCurrency === QUOTA_CURRENCY_CNY
                    ? 'bg-primary-600 text-white'
                    : 'text-gray-600 hover:text-gray-900 dark:text-gray-300 dark:hover:text-white'
                ]"
              >
                {{ t('admin.accounts.quotaCurrencyCNY') }}
              </button>
              <button
                type="button"
                data-testid="quota-currency-usd"
                @click="emit('update:quotaCurrency', QUOTA_CURRENCY_USD)"
                :class="[
                  'rounded px-2.5 py-1 text-xs font-medium transition-colors',
                  effectiveCurrency === QUOTA_CURRENCY_USD
                    ? 'bg-primary-600 text-white'
                    : 'text-gray-600 hover:text-gray-900 dark:text-gray-300 dark:hover:text-white'
                ]"
              >
                {{ t('admin.accounts.quotaCurrencyUSD') }}
              </button>
            </div>
          </div>
          <p class="mt-1.5 text-[11px] leading-relaxed text-gray-500 dark:text-gray-400">
            <template v-if="effectiveCurrency === QUOTA_CURRENCY_CNY">
              {{ t('admin.accounts.quotaCurrencyHintCNY', { rate: sitePricing.usdToCNYRate, example: cnyExampleFor100USD }) }}
            </template>
            <template v-else>
              {{ t('admin.accounts.quotaCurrencyHintUSD') }}
            </template>
          </p>
        </div>

        <!-- Daily quota -->
        <QuotaDimensionRow
          dim="daily"
          :label="t('admin.accounts.quotaDailyLimit')"
          :limit="dailyLimit"
          :currency-symbol="currencySymbol"
          :quota-notify-global-enabled="quotaNotifyGlobalEnabled"
          :notify-enabled="props.quotaNotifyDailyEnabled"
          :notify-threshold="props.quotaNotifyDailyThreshold"
          :notify-threshold-type="props.quotaNotifyDailyThresholdType"
          :reset-mode="dailyResetMode"
          :reset-hour="dailyResetHour"
          :reset-day="null"
          :reset-timezone="resetTimezone"
          :hint-rolling="t('admin.accounts.quotaDailyLimitHint')"
          :hint-fixed="dailyFixedHint"
          :hour-options="hourOptions"
          :day-options="dayOptions"
          :timezone-options="timezoneOptions"
          @update:limit="emit('update:dailyLimit', $event)"
          @update:notify-enabled="emit('update:quotaNotifyDailyEnabled', $event)"
          @update:notify-threshold="emit('update:quotaNotifyDailyThreshold', $event)"
          @update:notify-threshold-type="emit('update:quotaNotifyDailyThresholdType', $event)"
          @update:reset-mode="emit('update:dailyResetMode', $event)"
          @update:reset-hour="emit('update:dailyResetHour', $event)"
          @update:reset-timezone="emit('update:resetTimezone', $event)"
        />

        <QuotaDimensionRow
          dim="daily"
          kind="requests"
          :reset-controls="false"
          :label="t('admin.accounts.quotaDailyRequestLimit')"
          :limit="dailyRequestLimit"
          :quota-notify-global-enabled="false"
          :notify-enabled="null"
          :notify-threshold="null"
          :notify-threshold-type="null"
          :reset-mode="dailyResetMode"
          :reset-hour="dailyResetHour"
          :reset-day="null"
          :reset-timezone="resetTimezone"
          :hint-rolling="t('admin.accounts.quotaDailyRequestLimitHint')"
          hint-fixed=""
          :hour-options="hourOptions"
          :day-options="dayOptions"
          @update:limit="emit('update:dailyRequestLimit', $event)"
        />

        <!-- Weekly quota -->
        <QuotaDimensionRow
          dim="weekly"
          :label="t('admin.accounts.quotaWeeklyLimit')"
          :limit="weeklyLimit"
          :currency-symbol="currencySymbol"
          :quota-notify-global-enabled="quotaNotifyGlobalEnabled"
          :notify-enabled="props.quotaNotifyWeeklyEnabled"
          :notify-threshold="props.quotaNotifyWeeklyThreshold"
          :notify-threshold-type="props.quotaNotifyWeeklyThresholdType"
          :reset-mode="weeklyResetMode"
          :reset-hour="weeklyResetHour"
          :reset-day="weeklyResetDay"
          :reset-timezone="resetTimezone"
          :hint-rolling="t('admin.accounts.quotaWeeklyLimitHint')"
          :hint-fixed="weeklyFixedHint"
          :hour-options="hourOptions"
          :day-options="dayOptions"
          :timezone-options="timezoneOptions"
          @update:limit="emit('update:weeklyLimit', $event)"
          @update:notify-enabled="emit('update:quotaNotifyWeeklyEnabled', $event)"
          @update:notify-threshold="emit('update:quotaNotifyWeeklyThreshold', $event)"
          @update:notify-threshold-type="emit('update:quotaNotifyWeeklyThresholdType', $event)"
          @update:reset-mode="emit('update:weeklyResetMode', $event)"
          @update:reset-hour="emit('update:weeklyResetHour', $event)"
          @update:reset-day="emit('update:weeklyResetDay', $event)"
          @update:reset-timezone="emit('update:resetTimezone', $event)"
        />

        <!-- Monthly quota -->
        <QuotaDimensionRow
          dim="monthly"
          :label="t('admin.accounts.quotaMonthlyLimit')"
          :limit="monthlyLimit"
          :currency-symbol="currencySymbol"
          :quota-notify-global-enabled="quotaNotifyGlobalEnabled"
          :notify-enabled="props.quotaNotifyMonthlyEnabled"
          :notify-threshold="props.quotaNotifyMonthlyThreshold"
          :notify-threshold-type="props.quotaNotifyMonthlyThresholdType"
          :reset-mode="monthlyResetMode"
          :reset-hour="monthlyResetHour"
          :reset-day="monthlyResetDay"
          :reset-timezone="resetTimezone"
          :hint-rolling="t('admin.accounts.quotaMonthlyLimitHint')"
          :hint-fixed="monthlyFixedHint"
          :hour-options="hourOptions"
          :day-options="dayOptions"
          :month-day-options="monthDayOptions"
          :timezone-options="timezoneOptions"
          @update:limit="emit('update:monthlyLimit', $event)"
          @update:notify-enabled="emit('update:quotaNotifyMonthlyEnabled', $event)"
          @update:notify-threshold="emit('update:quotaNotifyMonthlyThreshold', $event)"
          @update:notify-threshold-type="emit('update:quotaNotifyMonthlyThresholdType', $event)"
          @update:reset-mode="emit('update:monthlyResetMode', $event)"
          @update:reset-hour="emit('update:monthlyResetHour', $event)"
          @update:reset-day="emit('update:monthlyResetDay', $event)"
          @update:reset-timezone="emit('update:resetTimezone', $event)"
        />

        <!-- Total quota -->
        <QuotaDimensionRow
          dim="total"
          :label="t('admin.accounts.quotaTotalLimit')"
          :limit="totalLimit"
          :currency-symbol="currencySymbol"
          :quota-notify-global-enabled="quotaNotifyGlobalEnabled"
          :notify-enabled="props.quotaNotifyTotalEnabled"
          :notify-threshold="props.quotaNotifyTotalThreshold"
          :notify-threshold-type="props.quotaNotifyTotalThresholdType"
          :reset-mode="null"
          :reset-hour="null"
          :reset-day="null"
          :reset-timezone="null"
          :hint-rolling="t('admin.accounts.quotaTotalLimitHint')"
          hint-fixed=""
          :hour-options="hourOptions"
          :day-options="dayOptions"
          @update:limit="emit('update:totalLimit', $event)"
          @update:notify-enabled="emit('update:quotaNotifyTotalEnabled', $event)"
          @update:notify-threshold="emit('update:quotaNotifyTotalThreshold', $event)"
          @update:notify-threshold-type="emit('update:quotaNotifyTotalThresholdType', $event)"
        />
      </div>
  </div>
</template>
