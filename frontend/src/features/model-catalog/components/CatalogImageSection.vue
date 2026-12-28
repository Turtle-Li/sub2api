<template>
  <div
    class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3"
    data-testid="catalog-image-grid"
  >
    <article
      v-for="model in models"
      :key="model.id"
      class="us-stat-tile flex flex-col justify-between rounded-2xl border border-gray-200/80 bg-white p-5 transition-all duration-150 hover:border-gray-300 dark:border-white/[0.08] dark:bg-[rgba(22,26,38,0.88)] dark:hover:border-white/[0.18]"
      data-testid="catalog-image-card"
    >
      <div>
        <!-- Header -->
        <div class="flex items-start justify-between gap-3">
          <div class="flex min-w-0 items-center gap-3">
            <div
              class="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border border-gray-200/90 bg-gray-50 font-mono text-xs font-bold tracking-tight text-gray-800 dark:border-white/10 dark:bg-white/[0.05] dark:text-zinc-100"
            >
              <span
                class="mr-1 inline-block h-1.5 w-1.5 rounded-full"
                :style="{ backgroundColor: getVendorMeta(model.vendor).dotColor }"
              ></span>
              {{ getVendorMeta(model.vendor).short }}
            </div>
            <div class="min-w-0">
              <div class="flex items-center gap-1.5">
                <h3
                  class="truncate text-[15px] font-semibold tracking-tight text-gray-950 dark:text-white"
                  :title="model.label"
                >
                  {{ model.label }}
                </h3>
                <span
                  v-if="model.recommended"
                  class="shrink-0 rounded-full bg-sky-500/12 px-2 py-0.5 text-[10px] font-semibold text-sky-700 dark:bg-sky-400/15 dark:text-sky-300"
                >
                  {{ t('modelCatalog.recommended') }}
                </span>
              </div>
              <p
                class="mt-0.5 truncate font-mono text-[11px] text-gray-400 dark:text-zinc-500"
                :title="model.id"
              >
                {{ model.id }}
              </p>
            </div>
          </div>

          <!-- Headline Starting Price -->
          <div v-if="model.min_price != null" class="shrink-0 text-right">
            <p class="font-mono text-base font-bold leading-none tabular-nums text-gray-950 dark:text-white">
              {{ formatCatalogMoney(model.min_price, model.currency) }}
            </p>
            <p class="mt-1 text-[10.5px] text-gray-400 dark:text-zinc-500">
              {{ t('modelCatalog.image.perImage') }}{{ hasMultipleDistinctPrices(model) ? ` ${t('modelCatalog.image.startingFrom')}` : '' }}
            </p>
          </div>
        </div>

        <!-- Best-For Description & Tags -->
        <p
          v-if="model.best_for"
          class="mt-3 line-clamp-2 text-xs leading-relaxed text-gray-500 dark:text-zinc-400"
        >
          {{ model.best_for }}
        </p>
        <div v-if="model.tags?.length" class="mt-2.5 flex flex-wrap gap-1.5">
          <span
            v-for="tag in model.tags.slice(0, 4)"
            :key="tag"
            class="rounded-md bg-gray-100/90 px-2 py-0.5 text-[11px] text-gray-600 dark:bg-white/[0.06] dark:text-zinc-300"
          >
            {{ tag }}
          </span>
        </div>

        <!-- Resolution Tier Pricing Matrix -->
        <div class="mt-4 rounded-xl border border-gray-200/80 bg-gray-50/80 p-3 dark:border-white/[0.07] dark:bg-black/30">
          <p class="mb-2 text-[10.5px] font-medium text-gray-400 dark:text-zinc-500">
            {{ t('modelCatalog.image.tierPricingLabel') }}
          </p>

          <!-- Unified tier display when all tiers share identical price -->
          <div
            v-if="unifiedTierDisplay(model)"
            class="flex items-center justify-between rounded-lg bg-white px-3 py-2 text-xs dark:bg-white/[0.04]"
          >
            <span class="font-medium text-gray-600 dark:text-zinc-300">
              {{ t('modelCatalog.image.unifiedTier', { tiers: unifiedTierDisplay(model)!.labels }) }}
            </span>
            <span class="font-mono font-semibold tabular-nums text-gray-950 dark:text-white">
              {{ formatMoneyRange(unifiedTierDisplay(model)!.min, unifiedTierDisplay(model)!.max, model.currency) }}
              <span class="font-sans text-[11px] font-normal text-gray-400 dark:text-zinc-500">{{ t('modelCatalog.image.perImage') }}</span>
            </span>
          </div>

          <!-- Per-tier breakdown (1K / 2K / 4K) -->
          <div
            v-else
            class="grid gap-1.5"
            :class="model.tiers.length >= 3 ? 'grid-cols-3' : model.tiers.length === 2 ? 'grid-cols-2' : 'grid-cols-1'"
          >
            <div
              v-for="tier in model.tiers"
              :key="tier.label"
              class="rounded-lg bg-white px-2.5 py-2 text-center dark:bg-white/[0.04]"
            >
              <p class="text-[11px] font-medium text-gray-500 dark:text-zinc-400">
                {{ tier.label }}
              </p>
              <p class="mt-0.5 font-mono text-xs font-semibold tabular-nums text-gray-950 dark:text-white">
                {{ formatMoneyRange(tier.min, tier.max, model.currency) }}
              </p>
            </div>
          </div>

          <!-- Official Reference Prices -->
          <div
            v-if="model.official?.length"
            class="mt-2.5 flex flex-wrap items-center gap-x-2.5 gap-y-1 border-t border-gray-200/70 pt-2 text-[11px] text-gray-400 dark:border-white/[0.06] dark:text-zinc-500"
          >
            <span>{{ t('modelCatalog.officialRef') }}:</span>
            <template v-for="refItem in model.official.slice(0, 3)" :key="`${refItem.tier}-${refItem.source_url}`">
              <a
                v-if="safeOfficialHref(refItem.source_url)"
                :href="safeOfficialHref(refItem.source_url)"
                target="_blank"
                rel="noopener noreferrer"
                class="font-mono underline decoration-dotted underline-offset-2 hover:text-gray-700 dark:hover:text-zinc-200"
                :title="`${refItem.source_name} (${refItem.verified_on})`"
              >
                {{ refItem.tier !== 'default' ? `${refItem.tier} ` : '' }}{{ formatCatalogMoney(refItem.amount, refItem.currency) }}
              </a>
              <span v-else class="font-mono">
                {{ refItem.tier !== 'default' ? `${refItem.tier} ` : '' }}{{ formatCatalogMoney(refItem.amount, refItem.currency) }}
              </span>
            </template>
          </div>
        </div>
      </div>

      <!-- Subtle Specs & Vendor Footer -->
      <div class="mt-3.5 flex flex-wrap items-center justify-between gap-2 text-[11px] text-gray-500 dark:text-zinc-400">
        <div class="flex flex-wrap items-center gap-1.5">
          <span
            v-if="model.max_reference_images"
            class="rounded-md border border-gray-200/80 px-2 py-0.5 dark:border-white/10"
          >
            {{ t('modelCatalog.image.maxRefImages', { n: model.max_reference_images }) }}
          </span>
          <span
            v-if="model.aspect_ratios?.length"
            class="truncate rounded-md border border-gray-200/80 px-2 py-0.5 font-mono dark:border-white/10"
          >
            {{ model.aspect_ratios.slice(0, 4).join(' · ') }}
          </span>
        </div>
        <div class="flex shrink-0 items-center gap-2.5">
          <span class="text-gray-400 dark:text-zinc-500">
            {{ vendorLabel(model.vendor, isEn) }}
          </span>
          <router-link
            :to="{ path: `/model-plaza/series/${resolveSeriesSlugForImageModel(model)}`, query: { model: model.id } }"
            data-testid="catalog-series-detail-link"
            class="inline-flex items-center gap-1 font-medium text-gray-700 transition-colors hover:text-emerald-600 dark:text-zinc-300 dark:hover:text-emerald-300"
          >
            <span>{{ isEn ? 'Series Details' : '系列详情' }}</span>
            <span aria-hidden="true">→</span>
          </router-link>
        </div>
      </div>
    </article>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PublicImageModel } from '../api'
import { resolveSeriesSlugForImageModel } from '../series'
import {
  formatCatalogMoney,
  formatMoneyRange,
  getVendorMeta,
  safeOfficialHref,
  vendorLabel,
} from '../vendors'

defineProps<{
  models: PublicImageModel[]
}>()

const { t, locale } = useI18n()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))

function hasMultipleDistinctPrices(model: PublicImageModel): boolean {
  if (model.tiers.length <= 1) return false
  const first = model.tiers[0]
  return model.tiers.some(
    (tier) => Math.abs(tier.min - first.min) > 1e-6 || Math.abs(tier.max - first.max) > 1e-6
  )
}

function unifiedTierDisplay(model: PublicImageModel): { labels: string; min: number; max: number } | null {
  if (model.tiers.length <= 1 || hasMultipleDistinctPrices(model)) return null
  const first = model.tiers[0]
  return {
    labels: model.tiers.map((tier) => tier.label).join(' / '),
    min: first.min,
    max: first.max,
  }
}
</script>
