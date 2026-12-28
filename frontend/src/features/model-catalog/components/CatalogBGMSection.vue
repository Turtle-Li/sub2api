<template>
  <div class="space-y-5" data-testid="catalog-bgm-section">
    <!-- BGM Models Grid -->
    <div
      v-if="models.length > 0"
      class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3"
      data-testid="catalog-bgm-grid"
    >
      <article
        v-for="model in models"
        :key="model.id"
        class="us-stat-tile flex flex-col justify-between rounded-2xl border border-gray-200/80 bg-white p-5 transition-all duration-150 hover:border-gray-300 dark:border-white/[0.08] dark:bg-[rgba(22,26,38,0.88)] dark:hover:border-white/[0.18]"
        data-testid="catalog-bgm-card"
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
                    class="shrink-0 rounded-full bg-rose-500/12 px-2 py-0.5 text-[10px] font-semibold text-rose-700 dark:bg-rose-400/15 dark:text-rose-300"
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
          </div>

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

          <!-- Track Price Box -->
          <div class="mt-4 space-y-2 rounded-xl border border-gray-200/80 bg-gray-50/80 p-3.5 dark:border-white/[0.07] dark:bg-black/30">
            <div class="flex items-baseline gap-1.5">
              <span class="font-mono text-2xl font-bold tabular-nums text-gray-950 dark:text-white">
                {{ formatCatalogMoney(model.price_per_track, model.currency) }}
              </span>
              <span class="text-xs text-gray-500 dark:text-zinc-400">
                {{ t('modelCatalog.bgm.perTrack') }}
              </span>
            </div>

            <div
              v-if="model.spare_pool_price != null && model.spare_pool_discount_ratio"
              class="flex items-center justify-between gap-2 rounded-lg bg-emerald-500/10 px-2.5 py-1.5 text-xs dark:bg-emerald-500/12"
            >
              <span class="font-medium text-emerald-800 dark:text-emerald-300">
                {{ t('modelCatalog.bgm.sparePoolLabel') }}
                <span class="ml-1 rounded bg-emerald-500/15 px-1.5 py-0.5 text-[10px] font-semibold">
                  {{ formatDiscountBadge(model.spare_pool_discount_ratio) }}
                </span>
              </span>
              <span class="font-mono font-semibold tabular-nums text-emerald-900 dark:text-emerald-200">
                {{ formatCatalogMoney(model.spare_pool_price, model.currency) }} {{ t('modelCatalog.bgm.perTrack') }}
              </span>
            </div>
          </div>
        </div>

        <!-- Subtle Vendor & Series Detail Link -->
        <div class="mt-3 flex items-center justify-between gap-2 border-t border-gray-100/80 pt-2.5 text-[11px] dark:border-white/[0.06]">
          <span class="text-gray-400 dark:text-zinc-500">{{ vendorLabel(model.vendor, isEn) }}</span>
          <router-link
            :to="{ path: `/model-plaza/series/${resolveSeriesSlugForAudio()}`, query: { model: model.id } }"
            data-testid="catalog-series-detail-link"
            class="inline-flex items-center gap-1 font-medium text-gray-700 transition-colors hover:text-emerald-600 dark:text-zinc-300 dark:hover:text-emerald-300"
          >
            <span>{{ isEn ? 'Audio Suite Details' : '声音系列详情' }}</span>
            <span aria-hidden="true">→</span>
          </router-link>
        </div>
      </article>
    </div>

    <!-- Built-in Free Preset BGM Banner (pure info, no CTA) -->
    <div
      v-if="presetCount > 0"
      class="rounded-2xl border border-gray-200/80 bg-white/90 px-5 py-4 dark:border-white/[0.08] dark:bg-white/[0.03]"
      data-testid="catalog-bgm-preset-banner"
    >
      <p class="text-sm font-semibold text-gray-950 dark:text-white">
        {{ t('modelCatalog.bgm.presetBannerTitle') }}
      </p>
      <p class="mt-1 text-xs text-gray-500 dark:text-zinc-400">
        {{ t('modelCatalog.bgm.presetBannerDesc', { count: presetCount }) }}
      </p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PublicBGMModel } from '../api'
import { resolveSeriesSlugForAudio } from '../series'
import { formatCatalogMoney, getVendorMeta, vendorLabel } from '../vendors'

defineProps<{
  models: PublicBGMModel[]
  presetCount: number
}>()

const { t, locale } = useI18n()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))

function formatDiscountBadge(ratio: number): string {
  if (isEn.value) {
    const off = Math.round((1 - ratio) * 100)
    return t('modelCatalog.bgm.sparePoolDiscount', { percent: off })
  }
  const zhe = Number((ratio * 10).toFixed(1))
  return t('modelCatalog.bgm.sparePoolDiscount', { percent: zhe })
}
</script>
