<template>
  <div>
    <!-- Cards View (default): deduplicated by model, clean price-focused layout -->
    <div
      v-if="viewMode === 'cards'"
      class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3"
      data-testid="catalog-chat-cards"
    >
      <article
        v-for="model in models"
        :key="model.id"
        class="us-stat-tile flex flex-col justify-between rounded-2xl border border-gray-200/80 bg-white p-5 transition-all duration-150 hover:border-gray-300 dark:border-white/[0.08] dark:bg-[rgba(22,26,38,0.88)] dark:hover:border-white/[0.18]"
        data-testid="catalog-chat-card"
      >
        <div>
          <!-- Header: Vendor Monogram + Model Label + Rate Pill -->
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
                <h3
                  class="truncate text-[15px] font-semibold tracking-tight text-gray-950 dark:text-white"
                  :title="model.label"
                >
                  {{ model.label }}
                </h3>
                <p
                  class="mt-0.5 truncate font-mono text-[11px] text-gray-400 dark:text-zinc-500"
                  :title="model.id"
                >
                  {{ model.id }}
                </p>
              </div>
            </div>

            <span
              class="shrink-0 rounded-full border border-emerald-500/25 bg-emerald-500/10 px-2.5 py-0.5 font-mono text-[11px] font-medium tabular-nums text-emerald-700 dark:border-emerald-400/25 dark:bg-emerald-500/12 dark:text-emerald-300"
            >
              {{ formatRateMultiplier(activeChannel(model).rate_multiplier) }}x
            </span>
          </div>

          <!-- Inline Channel Switcher (only shown when > 1 public channel exists for this model) -->
          <div
            v-if="model.channels.length > 1"
            class="mt-3 flex flex-wrap items-center gap-1.5"
          >
            <button
              v-for="ch in model.channels"
              :key="ch.group_id"
              type="button"
              class="inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[11px] font-medium transition-colors"
              :class="
                activeChannel(model).group_id === ch.group_id
                  ? 'border-gray-900 bg-gray-900 text-white dark:border-white/80 dark:bg-white dark:text-zinc-950'
                  : 'border-gray-200 bg-gray-50/80 text-gray-600 hover:border-gray-300 dark:border-white/10 dark:bg-white/[0.04] dark:text-zinc-400 dark:hover:text-white'
              "
              @click="selectChannel(model.id, ch.group_id)"
            >
              <span>{{ ch.subscription_type === 'subscription' ? t('modelCatalog.chat.subscriptionTag') : t('modelCatalog.chat.paygTag') }}</span>
              <span class="font-mono opacity-80">{{ formatRateMultiplier(ch.rate_multiplier) }}x</span>
            </button>
          </div>

          <!-- Primary Pricing Box -->
          <div class="mt-4 grid grid-cols-2 gap-3 rounded-xl border border-gray-200/80 bg-gray-50/80 px-3.5 py-3 dark:border-white/[0.07] dark:bg-black/30">
            <div class="min-w-0">
              <p class="text-[10.5px] font-medium text-gray-400 dark:text-zinc-500">
                {{ t('modelCatalog.chat.inputOutput') }}
              </p>
              <p class="mt-1 truncate font-mono text-[13px] font-semibold tabular-nums text-gray-950 dark:text-white">
                {{ formatChannelIO(activeChannel(model)) }}
              </p>
            </div>
            <div class="min-w-0">
              <p class="text-[10.5px] font-medium text-gray-400 dark:text-zinc-500">
                {{ t('modelCatalog.chat.cacheRead') }}
              </p>
              <p class="mt-1 truncate font-mono text-[13px] font-medium tabular-nums text-gray-700 dark:text-zinc-300">
                {{ formatChannelCacheRead(activeChannel(model)) }}
              </p>
            </div>
          </div>
        </div>

        <!-- Subtle Meta Footer: Official Ref, Special Pricing Badges, Vendor -->
        <div class="mt-3.5 flex flex-wrap items-center justify-between gap-2 text-[11px]">
          <div class="flex flex-wrap items-center gap-1.5">
            <span
              v-if="formatOfficialSummary(model)"
              class="rounded-md bg-gray-100/90 px-2 py-0.5 font-mono tabular-nums text-gray-500 dark:bg-white/[0.05] dark:text-zinc-400"
            >
              {{ t('modelCatalog.officialRef') }} {{ formatOfficialSummary(model) }}
            </span>
            <span
              v-if="(activeChannel(model).pricing?.intervals?.length ?? 0) > 1"
              class="rounded-md bg-sky-500/10 px-2 py-0.5 text-sky-700 dark:text-sky-300"
              :title="activeChannel(model).long_context_basis === 'marginal' ? t('modelCatalog.chat.marginalHint') : t('modelCatalog.chat.wholeRequestHint')"
            >
              {{ t('modelCatalog.chat.longContext') }}
            </span>
            <span
              v-if="(activeChannel(model).time_pricing?.periods?.length ?? 0) > 0"
              class="rounded-md bg-amber-500/10 px-2 py-0.5 font-mono text-amber-700 dark:text-amber-300"
            >
              {{ t('modelCatalog.chat.timeDiscount') }} {{ formatTimePeriodSummary(activeChannel(model)) }}
            </span>
            <span
              v-if="activeChannel(model).subscription_type === 'subscription'"
              class="rounded-md bg-violet-500/12 px-2 py-0.5 text-violet-700 dark:text-violet-300"
            >
              {{ t('modelCatalog.chat.subscriptionPool') }}
            </span>
          </div>
          <div class="flex shrink-0 items-center gap-2.5">
            <span class="text-gray-400 dark:text-zinc-500">
              {{ vendorLabel(model.vendor, isEn) }}
            </span>
            <router-link
              :to="{ path: `/model-plaza/series/${resolveSeriesSlugForChatModel(model)}`, query: { model: model.id } }"
              data-testid="catalog-series-detail-link"
              class="inline-flex items-center gap-1 font-medium text-gray-700 transition-colors hover:text-emerald-600 dark:text-zinc-300 dark:hover:text-emerald-300"
            >
              <span>{{ isEn ? 'Series Details' : '系列详情' }}</span>
              <span aria-hidden="true">→</span>
            </router-link>
            <router-link
              v-if="canTryInLab(model)"
              :to="labDeepLink(model)"
              data-testid="catalog-chat-try-btn"
              class="inline-flex items-center gap-1 rounded-full border border-teal-500/30 bg-teal-500/10 px-2 py-0.5 font-medium text-teal-700 transition-colors hover:border-teal-500/60 hover:bg-teal-500/20 dark:border-teal-400/30 dark:bg-teal-500/12 dark:text-teal-300 dark:hover:bg-teal-500/22"
              :title="isEn ? `Test ${model.id} in AI Lab` : `前往 AI 实验室实测 ${model.id}`"
            >
              <span>{{ isEn ? 'Test' : '实测' }}</span>
              <span aria-hidden="true">↗</span>
            </router-link>
          </div>
        </div>
      </article>
    </div>

    <!-- Clean Comparison Pricing Table View -->
    <div
      v-else
      class="overflow-hidden rounded-2xl border border-gray-200/80 bg-white shadow-sm dark:border-white/[0.08] dark:bg-[rgba(22,26,38,0.88)]"
      data-testid="catalog-chat-table"
    >
      <div class="overflow-x-auto">
        <table class="w-full min-w-[740px] border-collapse text-left text-sm tabular-nums">
          <thead>
            <tr class="border-b border-gray-200/80 bg-gray-50/70 text-xs font-semibold text-gray-500 dark:border-white/[0.08] dark:bg-white/[0.02] dark:text-zinc-400">
              <th class="px-5 py-3">{{ t('modelCatalog.chat.tableModel') }}</th>
              <th class="px-4 py-3 text-right">{{ t('modelCatalog.chat.tablePaidInput') }}</th>
              <th class="px-4 py-3 text-right">{{ t('modelCatalog.chat.tablePaidOutput') }}</th>
              <th class="px-4 py-3 text-right">{{ t('modelCatalog.chat.tableCache') }}</th>
              <th class="px-4 py-3 text-right">{{ t('modelCatalog.chat.tableOfficial') }}</th>
              <th class="px-5 py-3 text-right">{{ t('modelCatalog.chat.tableRate') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-white/[0.06]">
            <tr
              v-for="model in models"
              :key="model.id"
              class="transition-colors hover:bg-gray-50/70 dark:hover:bg-white/[0.025]"
            >
              <td class="px-5 py-3.5 align-middle">
                <div class="flex items-center gap-2.5">
                  <span
                    class="h-2 w-2 shrink-0 rounded-full"
                    :style="{ backgroundColor: getVendorMeta(model.vendor).dotColor }"
                  ></span>
                  <div class="min-w-0">
                    <router-link
                      :to="{ path: `/model-plaza/series/${resolveSeriesSlugForChatModel(model)}`, query: { model: model.id } }"
                      class="font-semibold text-gray-950 transition-colors hover:text-emerald-600 dark:text-white dark:hover:text-emerald-300"
                    >
                      {{ model.label }}
                    </router-link>
                    <p class="font-mono text-[11px] text-gray-400 dark:text-zinc-500">{{ model.id }}</p>
                  </div>
                </div>
              </td>
              <td class="px-4 py-3.5 text-right align-middle font-mono text-xs font-semibold text-gray-950 dark:text-white">
                {{ formatCatalogMoney(activeChannel(model).effective_input_per_million, activeChannel(model).display_currency) }}
              </td>
              <td class="px-4 py-3.5 text-right align-middle font-mono text-xs font-semibold text-gray-950 dark:text-white">
                {{ formatCatalogMoney(activeChannel(model).effective_output_per_million, activeChannel(model).display_currency) }}
              </td>
              <td class="px-4 py-3.5 text-right align-middle font-mono text-xs text-gray-600 dark:text-zinc-300">
                <span v-if="hasChannelCache(activeChannel(model))">
                  {{ t('modelCatalog.chat.cacheWriteShort') }} {{ formatChannelCacheWrite(activeChannel(model)) }} /
                  {{ t('modelCatalog.chat.cacheReadShort') }} {{ formatChannelCacheRead(activeChannel(model)) }}
                </span>
                <span v-else class="text-gray-400 dark:text-zinc-600">—</span>
              </td>
              <td class="px-4 py-3.5 text-right align-middle font-mono text-xs text-gray-500 dark:text-zinc-400">
                {{ formatOfficialSummary(model) || '—' }}
              </td>
              <td class="px-5 py-3.5 text-right align-middle">
                <div class="inline-flex flex-wrap items-center justify-end gap-1.5">
                  <button
                    v-for="ch in model.channels"
                    :key="ch.group_id"
                    type="button"
                    class="rounded-md border px-2 py-0.5 font-mono text-[11px] font-medium transition-colors"
                    :class="
                      activeChannel(model).group_id === ch.group_id
                        ? 'border-gray-900 bg-gray-900 text-white dark:border-white/80 dark:bg-white dark:text-zinc-950'
                        : 'border-gray-200 text-gray-500 hover:border-gray-300 dark:border-white/10 dark:text-zinc-400'
                    "
                    @click="selectChannel(model.id, ch.group_id)"
                  >
                    {{ formatRateMultiplier(ch.rate_multiplier) }}x
                  </button>
                  <router-link
                    v-if="canTryInLab(model)"
                    :to="labDeepLink(model)"
                    data-testid="catalog-chat-table-try-btn"
                    class="inline-flex items-center gap-0.5 rounded-md border border-teal-500/30 bg-teal-500/10 px-2 py-0.5 text-[11px] font-medium text-teal-700 transition-colors hover:bg-teal-500/20 dark:border-teal-400/30 dark:text-teal-300"
                    :title="isEn ? `Test ${model.id} in AI Lab` : `前往 AI 实验室实测 ${model.id}`"
                  >
                    <span>{{ isEn ? 'Test' : '实测' }}</span>
                    <span aria-hidden="true">↗</span>
                  </router-link>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { FeatureFlags, resolveFeatureFlag } from '@/utils/featureFlags'
import type { PublicChatChannel, PublicChatModel } from '../api'
import { resolveSeriesSlugForChatModel } from '../series'
import {
  formatCatalogMoney,
  formatPerMillionFromToken,
  formatRateMultiplier,
  getVendorMeta,
  vendorLabel,
} from '../vendors'

const props = defineProps<{
  models: PublicChatModel[]
  viewMode: 'cards' | 'table'
  usdToCnyRate: number
}>()

const { t, locale } = useI18n()
const appStore = useAppStore()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const playgroundEnabled = computed(() =>
  resolveFeatureFlag(appStore.cachedPublicSettings, FeatureFlags.playground)
)

const selectedChannelByModel = reactive<Record<string, number>>({})

function selectChannel(modelId: string, groupId: number) {
  selectedChannelByModel[modelId] = groupId
}

function activeChannel(model: PublicChatModel): PublicChatChannel {
  const chosenId = selectedChannelByModel[model.id]
  if (chosenId != null) {
    const found = model.channels.find((ch) => ch.group_id === chosenId)
    if (found) return found
  }
  return model.channels[0]
}

function canTryInLab(model: PublicChatModel): boolean {
  return Boolean(playgroundEnabled.value && activeChannel(model)?.group_id)
}

function labDeepLink(model: PublicChatModel) {
  const ch = activeChannel(model)
  return {
    path: '/playground',
    query: {
      groupId: String(ch.group_id),
      model: model.id,
    },
  }
}

function formatChannelIO(ch: PublicChatChannel): string {
  if (ch.effective_input_per_million == null && ch.effective_output_per_million == null) {
    return t('modelCatalog.chat.dynamicPricing')
  }
  const inp = formatCatalogMoney(ch.effective_input_per_million, ch.display_currency)
  const out = formatCatalogMoney(ch.effective_output_per_million, ch.display_currency)
  return `${inp} / ${out}`
}

function hasChannelCache(ch: PublicChatChannel): boolean {
  return ch.pricing?.cache_read_price != null || ch.pricing?.cache_write_price != null
}

function formatChannelCacheRead(ch: PublicChatChannel): string {
  if (ch.pricing?.cache_read_price == null) return '—'
  return formatPerMillionFromToken(
    ch.pricing.cache_read_price,
    ch.rate_multiplier,
    ch.display_currency,
    ch.display_usd_rate
  )
}

function formatChannelCacheWrite(ch: PublicChatChannel): string {
  if (ch.pricing?.cache_write_price == null) return '—'
  return formatPerMillionFromToken(
    ch.pricing.cache_write_price,
    ch.rate_multiplier,
    ch.display_currency,
    ch.display_usd_rate
  )
}

function formatOfficialSummary(model: PublicChatModel): string {
  const o = model.official_pricing
  if (!o || (o.input_price == null && o.output_price == null)) return ''
  const cur = model.official_currency || 'USD'
  const usdRate = cur === 'CNY' ? (props.usdToCnyRate || 7.2) : 1
  const inp = formatPerMillionFromToken(o.input_price, 1, cur, usdRate)
  const out = formatPerMillionFromToken(o.output_price, 1, cur, usdRate)
  return `${inp} / ${out}`
}

function formatTimePeriodSummary(ch: PublicChatChannel): string {
  const p = ch.time_pricing?.periods?.[0]
  if (!p) return ''
  const clean = (v: string) => v.replace(/^(\d{2}:\d{2}):00$/, '$1')
  return `${clean(p.start_time)}–${clean(p.end_time)} ${formatRateMultiplier(p.multiplier)}x`
}
</script>
