<template>
  <div
    class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3"
    data-testid="catalog-video-grid"
  >
    <article
      v-for="model in models"
      :key="model.id"
      class="us-stat-tile flex flex-col rounded-2xl border border-gray-200/80 bg-white p-5 transition-all duration-150 hover:border-gray-300 dark:border-white/[0.08] dark:bg-[rgba(22,26,38,0.88)] dark:hover:border-white/[0.18]"
      data-testid="catalog-video-card"
    >
      <div class="flex flex-1 flex-col">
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
                  class="shrink-0 rounded-full bg-violet-500/12 px-2 py-0.5 text-[10px] font-semibold text-violet-700 dark:bg-violet-400/15 dark:text-violet-300"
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

          <!-- Duration Pill -->
          <span
            v-if="model.min_seconds && model.max_seconds"
            class="shrink-0 rounded-full border border-gray-200/90 bg-gray-50 px-2.5 py-0.5 font-mono text-[11px] font-medium tabular-nums text-gray-600 dark:border-white/10 dark:bg-white/[0.05] dark:text-zinc-300"
          >
            {{
              model.min_seconds === model.max_seconds
                ? `${model.min_seconds}s`
                : t('modelCatalog.video.durationRange', { min: model.min_seconds, max: model.max_seconds })
            }}
          </span>
        </div>

        <!-- Best-For & Capability Pills -->
        <p
          v-if="model.best_for"
          :title="model.best_for"
          class="mt-3 break-words text-xs leading-relaxed text-gray-500 dark:text-zinc-400"
        >
          {{ model.best_for }}
        </p>

        <div class="mt-auto flex flex-wrap gap-1.5 pt-3 text-[11px]">
          <span
            v-if="isDigitalHumanCatalogModel(model)"
            class="rounded-md bg-teal-500/10 px-2 py-0.5 font-medium text-teal-700 dark:bg-teal-400/15 dark:text-teal-300"
          >
            {{ inputModeLabel(model) }}
          </span>
          <template v-else>
            <span
              v-if="model.supports_audio"
              class="rounded-md bg-emerald-500/10 px-2 py-0.5 font-medium text-emerald-700 dark:text-emerald-300"
            >
              {{ t('modelCatalog.video.supportsAudio') }}
            </span>
            <span
              v-if="model.supports_frames"
              class="rounded-md bg-sky-500/10 px-2 py-0.5 font-medium text-sky-700 dark:text-sky-300"
            >
              {{ t('modelCatalog.video.supportsFrames') }}
            </span>
            <span
              v-if="model.max_reference_images"
              class="rounded-md bg-gray-100/90 px-2 py-0.5 text-gray-600 dark:bg-white/[0.06] dark:text-zinc-300"
            >
              {{ t('modelCatalog.video.maxRefImages', { n: model.max_reference_images }) }}
            </span>
          </template>
          <span
            v-for="tag in featureTags(model)"
            :key="tag"
            class="rounded-md bg-gray-100/90 px-2 py-0.5 text-gray-600 dark:bg-white/[0.06] dark:text-zinc-300"
          >
            {{ tag }}
          </span>
        </div>
      </div>

      <!-- Standard Unit Tariff & Estimator Box -->
      <div class="mt-4 flex flex-col rounded-xl border border-gray-200/80 bg-gray-50/80 p-3 dark:border-white/[0.07] dark:bg-black/30">
        <p class="mb-2 text-[10.5px] font-medium text-gray-400 dark:text-zinc-500">
          {{ t('modelCatalog.video.unitRateLabel') }}
        </p>

        <div
          class="space-y-1.5"
          :class="{ 'md:min-h-[108px]': maxTierCount >= 3, 'md:min-h-[70px]': maxTierCount === 2 }"
        >
          <div
            v-for="tier in model.tiers"
            :key="tier.label"
            class="flex items-center justify-between gap-2 rounded-lg bg-white px-2.5 py-1.5 text-xs dark:bg-white/[0.04]"
          >
            <span class="font-mono text-[11px] font-semibold uppercase text-gray-600 dark:text-zinc-300">
              <span v-if="usesTierKeys(model)" class="mr-1 text-teal-700 dark:text-teal-300">{{ tierKey(model, tier) }} ·</span>
              {{ tier.label === 'default' ? 'Standard' : tier.label }}
            </span>
            <span class="font-mono font-semibold tabular-nums text-gray-950 dark:text-white">
              <template v-if="tier.price_per_second != null && tier.base_price != null && tier.step_price != null">
                {{ formatCatalogMoney(tier.price_per_second, model.currency)
                }}<span class="font-sans text-[11px] font-normal text-gray-400 dark:text-zinc-500">{{ t('modelCatalog.video.perSecond') }}</span>
                <span class="ml-1.5 font-sans text-[10.5px] font-normal text-emerald-700 dark:text-emerald-300">
                  ({{
                    tierSwitchSeconds(model, tier) !== null
                      ? t('modelCatalog.video.hybridRampSwitchHint', {
                          seconds: tierSwitchSeconds(model, tier),
                          step: formatCatalogMoney(tier.step_price, model.currency),
                        })
                      : t('modelCatalog.video.hybridRampHint', {
                          base: formatCatalogMoney(tier.base_price, model.currency),
                          step: formatCatalogMoney(tier.step_price, model.currency),
                        })
                  }})
                </span>
              </template>
              <template v-else-if="tier.price_per_second != null">
                {{ formatCatalogMoney(tier.price_per_second, model.currency)
                }}<span class="font-sans text-[11px] font-normal text-gray-400 dark:text-zinc-500">{{ t('modelCatalog.video.perSecond') }}</span>
              </template>
              <template v-else-if="tier.base_price != null && tier.step_price != null">
                {{
                  t('modelCatalog.video.basePlusFormula', {
                    seconds: tier.base_seconds ?? model.min_seconds ?? 4,
                    base: formatCatalogMoney(tier.base_price, model.currency),
                    step: formatCatalogMoney(tier.step_price, model.currency),
                  })
                }}
              </template>
              <template v-else-if="tier.price_per_video != null">
                {{ formatCatalogMoney(tier.price_per_video, model.currency)
                }}<span class="font-sans text-[11px] font-normal text-gray-400 dark:text-zinc-500">{{ t('modelCatalog.video.perVideo') }}</span>
              </template>
            </span>
          </div>
        </div>

        <!-- Interactive Cost Estimator (Resolution x Duration) -->
        <div
          class="mt-3 border-t border-gray-200/70 pt-2.5 dark:border-white/[0.06]"
          :class="{ 'human-estimator': isDigitalHumanCatalogModel(model) }"
          :data-testid="`video-estimator-${model.id}`"
        >
          <div class="estimator-controls flex flex-wrap items-center justify-between gap-2">
            <div v-if="model.tiers.length > 1" class="flex items-center gap-1">
              <button
                v-for="tier in model.tiers"
                :key="tier.label"
                type="button"
                class="min-w-6 rounded-md px-2 py-0.5 font-mono text-[11px] font-medium uppercase transition-colors"
                :class="
                  selectedTier(model).label === tier.label
                    ? 'bg-gray-900 text-white dark:bg-white dark:text-zinc-950'
                    : 'bg-gray-200/70 text-gray-600 hover:bg-gray-200 dark:bg-white/[0.06] dark:text-zinc-400 dark:hover:text-white'
                "
                :title="tier.label"
                :aria-label="tier.label"
                :aria-pressed="selectedTier(model).label === tier.label"
                @click="selectTier(model.id, tier.label)"
              >
                {{ usesTierKeys(model) ? tierKey(model, tier) : tier.label }}
              </button>
            </div>

            <span
              v-else-if="model.tiers.length === 1 && durationChoices(model).length > 1"
              class="rounded-md bg-gray-200/70 px-2 py-0.5 font-mono text-[11px] font-medium uppercase text-gray-600 dark:bg-white/[0.06] dark:text-zinc-400"
            >
              {{ selectedTier(model).label === 'default' ? 'Standard' : selectedTier(model).label }}
            </span>

            <div v-if="model.pricing_mode !== 'per_video' && durationChoices(model).length > 1" class="flex items-center gap-1">
              <button
                v-for="sec in durationChoices(model)"
                :key="sec"
                type="button"
                class="rounded-md px-2 py-0.5 font-mono text-[11px] font-medium tabular-nums transition-colors"
                :class="
                  selectedSeconds(model) === sec
                    ? 'bg-gray-900 text-white dark:bg-white dark:text-zinc-950'
                    : 'bg-gray-200/70 text-gray-600 hover:bg-gray-200 dark:bg-white/[0.06] dark:text-zinc-400 dark:hover:text-white'
                "
                @click="selectDuration(model.id, sec)"
              >
                {{ sec }}s
              </button>
            </div>
          </div>

          <div class="estimator-cost mt-2.5 flex items-baseline justify-between gap-2 rounded-lg bg-emerald-500/10 px-3 py-2 dark:bg-emerald-500/12">
            <span class="text-[11px] font-medium text-emerald-800 dark:text-emerald-300">
              {{ t('modelCatalog.video.estimatedCost') }}
              <span v-if="!isDigitalHumanCatalogModel(model) || !isLongClipSurchargeApplied(model)" class="ml-1 font-mono opacity-80" :title="selectedTier(model).label">
                ({{ estimatorContext(model) }})
              </span>
              <span
                v-if="isLongClipSurchargeApplied(model)"
                class="ml-1.5 rounded bg-amber-500/15 px-1.5 py-0.5 text-[10px] font-medium text-amber-800 dark:text-amber-300"
              >
                {{ t('modelCatalog.video.longClipAppliedTag', { multiplier: longClipMultiplier(model) }) }}
              </span>
            </span>
            <span
              class="font-mono text-sm font-bold tabular-nums text-emerald-900 dark:text-emerald-200"
              :data-testid="`video-estimated-cost-${model.id}`"
            >
              {{ formatEstimatedCost(model) }}
            </span>
          </div>
          <p
            v-if="isDigitalHumanCatalogModel(model) || hasSurcharge(model)"
            class="mt-1.5 text-[10.5px] leading-4 text-gray-400 dark:text-zinc-500"
          >
            {{ hasSurcharge(model)
              ? t('modelCatalog.video.longClipSurchargeHint', { seconds: longClipThreshold(model), multiplier: longClipMultiplier(model) })
              : t('modelCatalog.video.nativeSingleTakeHint') }}
          </p>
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
              {{ refItem.tier !== 'default' ? `${refItem.tier} ` : '' }}{{ formatCatalogMoney(refItem.amount, refItem.currency) }}/{{ refItem.unit }}
            </a>
            <span v-else class="font-mono">
              {{ refItem.tier !== 'default' ? `${refItem.tier} ` : '' }}{{ formatCatalogMoney(refItem.amount, refItem.currency) }}/{{ refItem.unit }}
            </span>
          </template>
        </div>
      </div>

      <!-- Subtle Vendor & Series Detail Link -->
      <div class="mt-3 flex items-center justify-between gap-2 border-t border-gray-100/80 pt-2.5 text-[11px] dark:border-white/[0.06]">
        <span class="text-gray-400 dark:text-zinc-500">{{ vendorLabel(model.vendor, isEn) }}</span>
        <router-link
          :to="{ path: `/model-plaza/series/${resolveSeriesSlugForVideoModel(model)}`, query: { model: model.id } }"
          data-testid="catalog-series-detail-link"
          class="inline-flex items-center gap-1 font-medium text-gray-700 transition-colors hover:text-emerald-600 dark:text-zinc-300 dark:hover:text-emerald-300"
        >
          <span>{{ isEn ? 'Series Details' : '系列详情与分辨率定价' }}</span>
          <span aria-hidden="true">→</span>
        </router-link>
      </div>
    </article>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import { acceptsDigitalHumanSubject, digitalHumanPricing, isStylizedVideoOnlyModel } from '@/features/video-studio/digitalHumanPolicy'
import type { PublicVideoModel, PublicVideoPriceTier } from '../api'
import { resolveSeriesSlugForVideoModel } from '../series'
import {
  estimateVideoTierCost,
  formatCatalogMoney,
  getVendorMeta,
  hybridRampSwitchSeconds,
  isDigitalHumanCatalogModel,
  safeOfficialHref,
  vendorLabel,
  videoDurationPresets,
} from '../vendors'

const props = defineProps<{
  models: PublicVideoModel[]
}>()

const { t, locale } = useI18n()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))

const maxTierCount = computed(() => Math.max(0, ...props.models.map(model => model.tiers.length)))
const redundantTags = new Set(['数字人', '仅视频底片', '底片/单图', '仅单张人像', '人像/动画底片', '默认推荐'])

function inputModeLabel(model: PublicVideoModel): string {
  if (!acceptsDigitalHumanSubject(model, 'video')) return t('modelCatalog.video.inputPortraitOnly')
  if (isStylizedVideoOnlyModel(model.id)) return t('modelCatalog.video.inputPortraitOrAnimatedVideo')
  return acceptsDigitalHumanSubject(model, 'image')
    ? t('modelCatalog.video.inputPlateOrPortrait')
    : t('modelCatalog.video.inputPlateOnly')
}

function featureTags(model: PublicVideoModel): string[] {
  const tags = model.tags ?? []
  if (!isDigitalHumanCatalogModel(model)) return tags.slice(0, 2)
  const features = tags.map(tag => tag.trim()).filter(tag => tag && !redundantTags.has(tag.replace(/\s+/g, '')))
  return [...new Set(features)].slice(0, 2)
}

const chosenTierByModel = reactive<Record<string, string>>({})
const chosenSecByModel = reactive<Record<string, number>>({})

function selectTier(modelId: string, label: string) {
  chosenTierByModel[modelId] = label
}

function tierSwitchSeconds(model: PublicVideoModel, tier: PublicVideoPriceTier): number | null {
  return hybridRampSwitchSeconds(tier, model.min_seconds, model.max_seconds)
}

function selectDuration(modelId: string, seconds: number) {
  chosenSecByModel[modelId] = seconds
}

function selectedTier(model: PublicVideoModel): PublicVideoPriceTier {
  const chosen = chosenTierByModel[model.id]
  if (chosen) {
    const found = model.tiers.find((tier) => tier.label === chosen)
    if (found) return found
  }
  const exRes = model.example?.resolution
  if (exRes) {
    const found = model.tiers.find((tier) => tier.label === exRes)
    if (found) return found
  }
  return model.tiers[0]
}

function durationChoices(model: PublicVideoModel): number[] {
  return videoDurationPresets(model)
}

function selectedSeconds(model: PublicVideoModel): number {
  if (chosenSecByModel[model.id] != null) return chosenSecByModel[model.id]
  if (model.example?.seconds) return model.example.seconds
  if (model.default_seconds) return model.default_seconds
  return model.min_seconds || 5
}

// Descriptive frame/quality combinations are much wider than resolution codes.
// Match compact controls to the full labels above without truncating either.
function usesTierKeys(model: PublicVideoModel): boolean {
  return isDigitalHumanCatalogModel(model) && model.tiers.length > 1 && model.tiers.some(tier => tier.label.length > 6)
}

function tierKey(model: PublicVideoModel, tier: PublicVideoPriceTier): string {
  return String.fromCharCode(65 + model.tiers.indexOf(tier))
}

function estimatorContext(model: PublicVideoModel): string {
  const tier = selectedTier(model)
  const res = usesTierKeys(model) ? tierKey(model, tier) : tier.label === 'default' ? '' : tier.label
  const sec = `${selectedSeconds(model)}s`
  return res ? `${res} · ${sec}` : sec
}

function longClipThreshold(model: PublicVideoModel): number {
  if (model.long_clip_threshold_seconds && model.long_clip_threshold_seconds > 0) {
    return model.long_clip_threshold_seconds
  }
  return isDigitalHumanCatalogModel(model) ? digitalHumanPricing(model).threshold : 0
}

function longClipMultiplier(model: PublicVideoModel): number {
  if (typeof model.long_clip_surcharge_multiplier === 'number' && Number.isFinite(model.long_clip_surcharge_multiplier) && model.long_clip_surcharge_multiplier >= 1) {
    return model.long_clip_surcharge_multiplier
  }
  return isDigitalHumanCatalogModel(model) ? digitalHumanPricing(model).multiplier : 1
}

function hasSurcharge(model: PublicVideoModel): boolean {
  if (isDigitalHumanCatalogModel(model)) return digitalHumanPricing(model).hasSurcharge
  const threshold = longClipThreshold(model)
  return threshold > 0 && threshold < (model.max_seconds || 180) && longClipMultiplier(model) > 1
}

function isLongClipSurchargeApplied(model: PublicVideoModel): boolean {
  const threshold = longClipThreshold(model)
  return threshold > 0 && longClipMultiplier(model) > 1 && selectedSeconds(model) > threshold
}

function formatEstimatedCost(model: PublicVideoModel): string {
  const tier = selectedTier(model)
  const sec = selectedSeconds(model)
  const cost = estimateVideoTierCost(model.pricing_mode, tier, sec, {
    longClipThresholdSeconds: longClipThreshold(model),
    longClipSurchargeMultiplier: longClipMultiplier(model),
  })
  if (cost != null) {
    return formatCatalogMoney(cost, model.currency)
  }
  if (model.example) {
    return formatCatalogMoney(model.example.amount, model.example.currency)
  }
  return '—'
}
</script>

<style scoped>
.human-estimator {
  container-type: inline-size;
}

.human-estimator .estimator-cost {
  min-height: 2.5rem;
  align-items: center;
}

/* Keep all resolution and duration groups on the same baseline across a row. */
@container (max-width: 360px) {
  .human-estimator:lang(en) .estimator-cost {
    min-height: 3.5rem;
  }

  .human-estimator button {
    padding-inline: 0.25rem;
  }
}

@container (max-width: 282px) {
  .human-estimator .estimator-controls {
    flex-direction: column;
    align-items: flex-start;
  }

  .human-estimator .estimator-cost {
    min-height: 3.5rem;
  }
}
</style>
