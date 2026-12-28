<template>
  <div class="space-y-5" data-testid="catalog-tts-section">
    <!-- Voice Clone Highlight Banner -->
    <div
      v-if="voiceClone?.enabled"
      class="flex flex-col items-start justify-between gap-4 rounded-2xl border border-amber-500/25 bg-gradient-to-r from-amber-500/[0.08] via-orange-500/[0.04] to-transparent px-5 py-4 sm:flex-row sm:items-center dark:border-amber-400/20 dark:from-amber-500/[0.12] dark:via-orange-500/[0.05]"
      data-testid="catalog-voice-clone-banner"
    >
      <div class="space-y-1">
        <div class="flex flex-wrap items-center gap-2">
          <span class="inline-flex h-2 w-2 rounded-full bg-amber-500"></span>
          <h3 class="text-sm font-semibold text-gray-950 dark:text-white">
            {{ t('modelCatalog.tts.voiceCloneTitle') }}
          </h3>
          <span
            v-if="voiceClone.max_voices_per_user"
            class="rounded-full border border-amber-500/25 bg-amber-500/10 px-2 py-0.5 text-[11px] font-medium text-amber-800 dark:text-amber-300"
          >
            {{ t('modelCatalog.tts.voiceCloneQuota', { n: voiceClone.max_voices_per_user }) }}
          </span>
        </div>
        <p class="text-xs text-gray-600 dark:text-zinc-300">
          {{ t('modelCatalog.tts.voiceCloneDesc') }}
        </p>
        <p
          v-if="voiceClone.supported_models?.length"
          class="text-[11px] text-gray-500 dark:text-zinc-400"
        >
          {{ t('modelCatalog.tts.voiceCloneSupported', { models: voiceClone.supported_models.join(' · ') }) }}
        </p>
      </div>

      <div class="shrink-0 text-left sm:text-right">
        <p class="font-mono text-2xl font-bold leading-none tabular-nums text-gray-950 dark:text-white">
          {{ formatCatalogMoney(voiceClone.price_per_voice, voiceClone.currency) }}
        </p>
        <p class="mt-1 text-[11px] text-gray-500 dark:text-zinc-400">
          {{ t('modelCatalog.tts.voiceCloneUnit') }}
        </p>
        <p
          v-if="(voiceClone.price_per_voice ?? 0) > 0"
          class="mt-1 text-[10.5px] text-amber-700/90 dark:text-amber-300/90"
        >
          {{ t('modelCatalog.tts.voiceCloneBillingHint') }}
        </p>
      </div>
    </div>

    <!-- TTS Models Grid -->
    <div
      v-if="models.length > 0"
      class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3"
      data-testid="catalog-tts-grid"
    >
      <article
        v-for="model in models"
        :key="model.id"
        class="us-stat-tile flex flex-col justify-between rounded-2xl border border-gray-200/80 bg-white p-5 transition-all duration-150 hover:border-gray-300 dark:border-white/[0.08] dark:bg-[rgba(22,26,38,0.88)] dark:hover:border-white/[0.18]"
        data-testid="catalog-tts-card"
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
                    class="shrink-0 rounded-full bg-amber-500/12 px-2 py-0.5 text-[10px] font-semibold text-amber-700 dark:bg-amber-400/15 dark:text-amber-300"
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

          <!-- Effective Price Box -->
          <div class="mt-4 rounded-xl border border-gray-200/80 bg-gray-50/80 p-3.5 dark:border-white/[0.07] dark:bg-black/30">
            <div class="flex items-baseline justify-between gap-2">
              <div class="flex items-baseline gap-1">
                <span class="font-mono text-xl font-bold tabular-nums text-gray-950 dark:text-white">
                  {{ formatCatalogMoney(model.price_per_10k_chars, model.currency) }}
                </span>
                <span class="text-xs text-gray-500 dark:text-zinc-400">
                  {{ t('modelCatalog.tts.per10KChars') }}
                </span>
              </div>
              <span class="font-mono text-[11px] tabular-nums text-gray-400 dark:text-zinc-500">
                {{ formatCatalogMoney(model.price_per_million_chars, model.currency) }} {{ t('modelCatalog.tts.perMillionChars') }}
              </span>
            </div>

            <p
              v-if="model.char_counting_rule"
              class="mt-2 text-[11px] text-gray-500 dark:text-zinc-400"
            >
              {{
                model.char_counting_rule === 'qwen_han2_no_ssml'
                  ? t('modelCatalog.tts.qwenHanRule')
                  : t('modelCatalog.tts.unicodeRule')
              }}
            </p>

            <div
              v-if="model.official?.length"
              class="mt-2 flex flex-wrap items-center gap-x-2 gap-y-1 border-t border-gray-200/70 pt-2 text-[11px] text-gray-400 dark:border-white/[0.06] dark:text-zinc-500"
            >
              <span>{{ t('modelCatalog.officialRef') }}:</span>
              <template v-for="refItem in model.official.slice(0, 2)" :key="`${refItem.tier}-${refItem.source_url}`">
                <a
                  v-if="safeOfficialHref(refItem.source_url)"
                  :href="safeOfficialHref(refItem.source_url)"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="font-mono underline decoration-dotted underline-offset-2 hover:text-gray-700 dark:hover:text-zinc-200"
                >
                  {{ formatCatalogMoney(refItem.amount, refItem.currency) }}/{{ refItem.unit }}
                </a>
                <span v-else class="font-mono">
                  {{ formatCatalogMoney(refItem.amount, refItem.currency) }}/{{ refItem.unit }}
                </span>
              </template>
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
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PublicCatalogVoiceClone, PublicTTSModel } from '../api'
import { resolveSeriesSlugForAudio } from '../series'
import { formatCatalogMoney, getVendorMeta, safeOfficialHref, vendorLabel } from '../vendors'

defineProps<{
  models: PublicTTSModel[]
  voiceClone?: PublicCatalogVoiceClone | null
}>()

const { t, locale } = useI18n()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
</script>
