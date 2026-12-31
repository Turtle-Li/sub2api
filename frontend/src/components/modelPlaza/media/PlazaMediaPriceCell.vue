<template>
  <div class="space-y-2.5" :data-pricing-mode="pricing.mode">
    <!-- 5 discriminated pricing modes (base pre-rate tariffs) -->
    <div class="space-y-1.5">
      <div
        v-if="pricing.mode === 'per_image'"
        class="flex flex-wrap gap-1.5"
      >
        <span
          v-for="tier in pricing.tiers"
          :key="tier.label"
          class="inline-flex items-center gap-1 rounded-lg border border-gray-200/80 bg-gray-50/90 px-2.5 py-1 font-mono text-xs tabular-nums text-gray-900 dark:border-white/[0.08] dark:bg-black/30 dark:text-zinc-100"
        >
          <span class="font-sans text-[11px] font-medium text-gray-500 dark:text-zinc-400">{{ tier.label }}</span>
          <span class="font-semibold">{{ formatRange(tier.min, tier.max, pricing.currency) }}{{ t('modelPlazaMedia.pricing.perImageUnit') }}</span>
        </span>
      </div>

      <div
        v-else-if="pricing.mode === 'per_second'"
        class="flex flex-wrap gap-1.5"
      >
        <span
          v-for="tier in pricing.tiers"
          :key="tier.label"
          class="inline-flex flex-wrap items-center gap-1 rounded-lg border border-gray-200/80 bg-gray-50/90 px-2.5 py-1 font-mono text-xs tabular-nums text-gray-900 dark:border-white/[0.08] dark:bg-black/30 dark:text-zinc-100"
        >
          <span class="font-sans text-[11px] font-medium text-gray-500 dark:text-zinc-400">{{ tier.label }}</span>
          <template v-if="tier.price_per_second != null && tier.base_price != null && tier.step_price != null">
            <span class="font-semibold">{{ formatMoney(tier.price_per_second, pricing.currency) }}{{ t('modelPlazaMedia.pricing.perSecondUnit') }}</span>
            <span class="font-sans text-[10.5px] text-emerald-700 dark:text-emerald-300">
              · {{
                tierSwitchSeconds(tier) !== null
                  ? t('modelPlazaMedia.pricing.hybridRampSwitchSuffix', {
                      seconds: tierSwitchSeconds(tier),
                      step: formatMoney(tier.step_price, pricing.currency),
                    })
                  : t('modelPlazaMedia.pricing.hybridRampSuffix', {
                      base: formatMoney(tier.base_price, pricing.currency),
                      step: formatMoney(tier.step_price, pricing.currency),
                    })
              }}
            </span>
          </template>
          <template v-else-if="tier.price_per_second != null">
            <span class="font-semibold">{{ formatMoney(tier.price_per_second, pricing.currency) }}{{ t('modelPlazaMedia.pricing.perSecondUnit') }}</span>
          </template>
          <template v-else-if="tier.base_price != null && tier.step_price != null">
            <span class="font-semibold">
              {{ t('modelPlazaMedia.pricing.basePlusPrefix', { seconds: tier.base_seconds ?? 4 }) }}
              {{ formatMoney(tier.base_price, pricing.currency) }} + {{ formatMoney(tier.step_price, pricing.currency) }}{{ t('modelPlazaMedia.pricing.perSecondUnit') }}
            </span>
          </template>
        </span>
        <small v-if="pricing.long_clip_threshold_seconds && (pricing.long_clip_surcharge_multiplier ?? 1) > 1" class="basis-full text-gray-500 dark:text-zinc-400">
          {{ t('modelPlazaMedia.pricing.longClip', { seconds: pricing.long_clip_threshold_seconds, multiplier: pricing.long_clip_surcharge_multiplier }) }}
        </small>
      </div>

      <div
        v-else-if="pricing.mode === 'base_plus_second'"
        class="space-y-1"
      >
        <div
          v-for="tier in pricing.tiers"
          :key="tier.label"
          class="inline-flex flex-wrap items-center gap-1.5 rounded-lg border border-gray-200/80 bg-gray-50/90 px-2.5 py-1 font-mono text-xs tabular-nums text-gray-900 dark:border-white/[0.08] dark:bg-black/30 dark:text-zinc-100"
        >
          <span class="font-sans text-[11px] font-medium text-gray-500 dark:text-zinc-400">{{ tier.label }}</span>
          <span v-if="tier.base_price != null && tier.step_price != null" class="font-semibold">
            {{ t('modelPlazaMedia.pricing.basePlusPrefix', { seconds: tier.base_seconds ?? 4 }) }}
            {{ formatMoney(tier.base_price, pricing.currency) }} + {{ formatMoney(tier.step_price, pricing.currency) }}{{ t('modelPlazaMedia.pricing.perSecondUnit') }}
          </span>
          <span v-else-if="tier.price_per_second != null" class="font-semibold">
            {{ formatMoney(tier.price_per_second, pricing.currency) }}{{ t('modelPlazaMedia.pricing.perSecondUnit') }}
          </span>
        </div>
      </div>

      <div
        v-else-if="pricing.mode === 'per_video'"
        class="flex flex-wrap gap-1.5"
      >
        <span
          v-for="tier in pricing.tiers"
          :key="tier.label"
          class="inline-flex items-center gap-1 rounded-lg border border-gray-200/80 bg-gray-50/90 px-2.5 py-1 font-mono text-xs font-semibold tabular-nums text-gray-900 dark:border-white/[0.08] dark:bg-black/30 dark:text-zinc-100"
        >
          {{ formatMoney(tier.price_per_video, pricing.currency) }}{{ t('modelPlazaMedia.pricing.perVideoUnit') }}
        </span>
      </div>

      <div
        v-else-if="pricing.mode === 'per_million_chars'"
        class="flex flex-wrap items-baseline gap-2"
      >
        <span class="inline-flex items-center rounded-lg border border-gray-200/80 bg-gray-50/90 px-2.5 py-1 font-mono text-xs font-semibold tabular-nums text-gray-900 dark:border-white/[0.08] dark:bg-black/30 dark:text-zinc-100">
          {{ formatMoney(pricing.display_per_10k_chars, pricing.currency) }}{{ t('modelPlazaMedia.pricing.per10KCharsUnit') }}
        </span>
        <span class="font-mono text-[11px] tabular-nums text-gray-500 dark:text-zinc-400">
          ({{ formatMoney(pricing.price_per_million_chars, pricing.currency) }}{{ t('modelPlazaMedia.pricing.perMillionCharsUnit') }})
        </span>
      </div>
    </div>

    <!-- Server-computed effective example charge -->
    <div
      v-if="example"
      class="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-emerald-50/70 px-2.5 py-1.5 text-xs dark:bg-emerald-500/10"
      data-testid="media-example-charge"
    >
      <span class="text-emerald-800 dark:text-emerald-300">
        {{ t('modelPlazaMedia.pricing.exampleLabel') }}
        <span v-if="exampleContext" class="ml-1 text-[11px] opacity-80">({{ exampleContext }})</span>
      </span>
      <span class="font-mono font-semibold tabular-nums text-emerald-900 dark:text-emerald-200">
        {{ formatExampleAmount(example) }}
      </span>
    </div>

    <!-- Official reference prices (display only) -->
    <div
      v-if="official && official.length > 0"
      class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-gray-500 dark:text-zinc-400"
      data-testid="media-official-prices"
    >
      <span class="font-medium">{{ t('modelPlazaMedia.pricing.officialLabel') }}:</span>
      <a
        v-for="ref in official"
        :key="`${ref.tier}-${ref.source_url}`"
        :href="safeHref(ref.source_url)"
        target="_blank"
        rel="noopener noreferrer"
        class="inline-flex items-center gap-1 underline decoration-dotted underline-offset-2 hover:text-gray-900 dark:hover:text-white"
        :title="`${ref.source_name} (${ref.verified_on})`"
      >
        <span>{{ ref.tier !== 'default' ? `${ref.tier} ` : '' }}{{ formatMoney(ref.amount, ref.currency) }}/{{ ref.unit }}</span>
      </a>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type {
  MediaPlazaExample,
  MediaPlazaOfficialPrice,
  MediaPlazaPricing,
  MediaPlazaPricingTier,
} from '@/api/modelPlazaMedia'
import { hybridRampSwitchSeconds } from '@/features/model-catalog/vendors'

const props = defineProps<{
  pricing: MediaPlazaPricing
  example?: MediaPlazaExample
  official?: MediaPlazaOfficialPrice[]
}>()

const { t } = useI18n()

function currencySymbol(currency: string): string {
  return currency?.toUpperCase() === 'USD' ? '$' : '¥'
}

function formatNum(value: number): string {
  if (!Number.isFinite(value)) return '0'
  return Number(value.toFixed(8)).toString()
}

function formatMoney(value: number, currency: string): string {
  return `${currencySymbol(currency)}${formatNum(value)}`
}

function tierSwitchSeconds(tier: MediaPlazaPricingTier): number | null {
  return hybridRampSwitchSeconds(tier)
}

function formatRange(minVal: number, maxVal: number, currency: string): string {
  const sym = currencySymbol(currency)
  if (Math.abs(maxVal - minVal) < 1e-8) {
    return `${sym}${formatNum(minVal)}`
  }
  return `${sym}${formatNum(minVal)}–${sym}${formatNum(maxVal)}`
}

function formatExampleAmount(ex: MediaPlazaExample): string {
  if (ex.amount_max !== undefined && Math.abs(ex.amount_max - ex.amount) >= 1e-8) {
    return formatRange(ex.amount, ex.amount_max, ex.currency)
  }
  return formatMoney(ex.amount, ex.currency)
}

const exampleContext = computed(() => {
  const ex = props.example
  if (!ex) return ''
  if (ex.seconds && ex.resolution) {
    return t('modelPlazaMedia.pricing.exampleVideo', {
      resolution: ex.resolution,
      seconds: ex.seconds,
    })
  }
  if (ex.size && ex.count) {
    return t('modelPlazaMedia.pricing.exampleImage', {
      size: ex.size,
      count: ex.count,
    })
  }
  if (ex.chars) {
    return t('modelPlazaMedia.pricing.exampleTts', { chars: ex.chars.toLocaleString() })
  }
  return ''
})

function safeHref(raw: string): string | undefined {
  try {
    const parsed = new URL(raw)
    return parsed.protocol === 'https:' ? parsed.toString() : undefined
  } catch {
    return undefined
  }
}
</script>
