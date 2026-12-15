<template>
  <div class="space-y-5">
    <!-- 3-Column Modern Model Card Grid (Style A 05-model-plaza.png) -->
    <div class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
      <article
        v-for="item in flatModels"
        :key="`${item.group.id}-${item.model.name}`"
        class="us-stat-tile group flex flex-col justify-between p-5 transition-all duration-200 hover:-translate-y-0.5 hover:border-white/20"
      >
        <div>
          <!-- Card Header: Platform Icon + Model Name + Rate/Unit Pill -->
          <div class="flex items-start justify-between gap-3">
            <div class="flex min-w-0 items-center gap-3">
              <div
                class="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl border border-white/10"
                :style="platformBadgeStyle(item.platform)"
              >
                <PlatformIcon v-if="item.platform !== 'muse'" :platform="item.platform as GroupPlatform" size="md" />
                <span v-else class="font-mono text-xs font-bold text-white">M</span>
              </div>
              <div class="min-w-0">
                <h3 class="truncate text-[15px] font-semibold tracking-tight text-gray-900 dark:text-white" :title="item.model.name">
                  {{ formatModelTitle(item.model.name) }}
                </h3>
                <p class="mt-0.5 truncate font-mono text-[11px] text-gray-400 dark:text-zinc-500">
                  {{ item.model.name }}
                </p>
              </div>
            </div>

            <span
              class="shrink-0 rounded-full border px-2.5 py-0.5 font-mono text-[11px] font-medium"
              :class="
                item.model.unit_pricing
                  ? 'border-violet-400/30 bg-violet-500/15 text-violet-300'
                  : 'border-emerald-400/25 bg-emerald-500/12 text-emerald-300'
              "
            >
              {{ item.model.unit_pricing ? (isEn ? 'Per unit' : '按次计费') : `${item.effectiveRate}x` }}
            </span>
          </div>

          <!-- Group Description -->
          <p class="mt-3 line-clamp-2 min-h-[2.4rem] text-xs leading-relaxed text-gray-500 dark:text-zinc-400">
            {{ item.group.description || item.group.name }}
          </p>

          <!-- Pricing Box -->
          <div class="mt-4 grid grid-cols-2 gap-3 rounded-xl border border-gray-200/80 bg-gray-50/80 px-3.5 py-2.5 dark:border-white/[0.07] dark:bg-black/30">
            <div class="min-w-0">
              <p class="text-[10.5px] text-gray-400 dark:text-zinc-500">
                {{ item.model.unit_pricing ? (isEn ? 'Unit Quote' : '参考单价') : (isEn ? 'Input / Output (1M)' : '输入 / 输出 (1M)') }}
              </p>
              <p class="mt-0.5 truncate font-mono text-xs font-semibold tabular-nums text-gray-900 dark:text-zinc-100">
                {{ formatPrimaryPrice(item) }}
              </p>
            </div>
            <div class="min-w-0">
              <p class="text-[10.5px] text-gray-400 dark:text-zinc-500">
                {{ item.model.unit_pricing ? (isEn ? 'Billing Unit' : '计费方式') : (isEn ? 'Cache Read (1M)' : '缓存读取 (1M)') }}
              </p>
              <p class="mt-0.5 truncate font-mono text-xs font-medium tabular-nums text-gray-700 dark:text-zinc-300">
                {{ formatSecondaryMetric(item) }}
              </p>
            </div>
          </div>
        </div>

        <!-- Card Footer: Group Tag + Copy ID + Try CTA -->
        <div class="mt-4 flex items-center justify-between gap-2 pt-1">
          <span
            class="max-w-[46%] truncate rounded-md px-2 py-1 text-[11px] font-medium"
            :style="groupChipStyle(item.platform)"
            :title="item.group.name"
          >
            {{ item.group.name }}
          </span>

          <div class="flex shrink-0 items-center gap-1.5">
            <button
              type="button"
              class="rounded-full border border-gray-200 bg-white px-2.5 py-1 text-[11px] font-medium text-gray-600 transition-colors hover:border-gray-300 hover:text-gray-900 dark:border-white/12 dark:bg-white/[0.04] dark:text-zinc-300 dark:hover:border-white/25 dark:hover:text-white"
              @click="copyModelId(item.model.name)"
            >
              {{ copiedId === item.model.name ? (isEn ? 'Copied' : '已复制') : (isEn ? 'Copy ID' : '复制 ID') }}
            </button>
            <button
              type="button"
              class="rounded-full px-3 py-1 text-[11px] font-semibold transition-all active:scale-[0.98]"
              :class="
                item.model.unit_pricing
                  ? 'bg-violet-500 text-white hover:bg-violet-400'
                  : 'bg-gray-900 text-white hover:bg-gray-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200'
              "
              @click="openTryTarget(item)"
            >
              {{ item.model.unit_pricing ? (isEn ? 'Create →' : '去创作 →') : (isEn ? 'Try Now' : '立即试用') }}
            </button>
          </div>
        </div>
      </article>
    </div>

    <!-- Bottom Playground Banner (Style A 05-model-plaza.png) -->
    <div
      class="us-stat-tile flex flex-col items-start justify-between gap-4 px-5 py-4 sm:flex-row sm:items-center"
    >
      <div class="flex flex-wrap items-center gap-3">
        <span class="rounded-md border border-emerald-500/25 bg-emerald-500/12 px-2.5 py-1 text-xs font-medium text-emerald-600 dark:text-emerald-300">
          {{ isEn ? 'Instant Playground' : 'Playground 即刻对话' }}
        </span>
        <p class="text-xs text-gray-500 dark:text-zinc-400">
          {{
            isEn
              ? 'Test system prompts, streaming output and multi-model responses directly in browser without local client setup.'
              : '无需配置本地客户端，直接在网页端测试系统提示词、流式输出与多模型效果对比。'
          }}
        </p>
      </div>
      <router-link
        to="/playground"
        class="inline-flex shrink-0 items-center gap-1.5 rounded-full bg-gray-900 px-4 py-2 text-xs font-semibold text-white transition-all hover:bg-gray-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200"
      >
        {{ isEn ? 'Launch Playground →' : '启动在线 Playground →' }}
      </router-link>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import { platformAccentColor } from '@/utils/platformColors'
import type { ModelPlazaGroup, PlazaModel } from '@/api/modelPlaza'
import type { GroupPlatform } from '@/types'

const props = defineProps<{
  groups: ModelPlazaGroup[]
}>()

const router = useRouter()
const { locale } = useI18n()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const copiedId = ref('')

interface FlatCardModel {
  group: ModelPlazaGroup
  model: PlazaModel
  platform: string
  effectiveRate: number
}

const flatModels = computed<FlatCardModel[]>(() => {
  const result: FlatCardModel[] = []
  for (const group of props.groups) {
    const effectiveRate = group.user_rate_multiplier ?? group.rate_multiplier ?? 1
    const platform = group.catalog_provider ?? group.platform
    for (const model of group.models ?? []) {
      result.push({
        group,
        model,
        platform: model.platform || platform,
        effectiveRate,
      })
    }
  }
  return result
})

function formatModelTitle(id: string): string {
  return id
    .split(/[-_/]+/)
    .map((part) => (part.length <= 3 && /[a-z]/i.test(part) && !/^\d/.test(part) ? part.toUpperCase() : part.charAt(0).toUpperCase() + part.slice(1)))
    .join(' ')
}

function formatMillionPrice(perToken: number | null | undefined, rate: number): string {
  if (perToken == null || !Number.isFinite(perToken)) return '—'
  const val = perToken * 1_000_000 * rate
  if (val >= 10) return `$${val.toFixed(2)}`
  if (val >= 1) return `$${val.toFixed(2)}`
  return `$${val.toFixed(3)}`
}

function formatPrimaryPrice(item: FlatCardModel): string {
  const unit = item.model.unit_pricing
  if (unit?.quotes?.length) {
    const first = unit.quotes[0]
    const suffix = unit.unit === 'second' ? '/s' : isEn.value ? '/img' : '/张'
    return `$${(first.price * item.effectiveRate).toFixed(2)} ${suffix}`
  }
  const p = item.model.pricing ?? item.model.official_pricing
  if (!p) return isEn.value ? 'Dynamic' : '实时计价'
  return `${formatMillionPrice(p.input_price, item.effectiveRate)} / ${formatMillionPrice(p.output_price, item.effectiveRate)}`
}

function formatSecondaryMetric(item: FlatCardModel): string {
  const unit = item.model.unit_pricing
  if (unit?.quotes?.length) {
    return unit.quotes.map((q) => q.label).slice(0, 2).join(' · ')
  }
  const p = item.model.pricing ?? item.model.official_pricing
  if (p?.cache_read_price != null) {
    return formatMillionPrice(p.cache_read_price, item.effectiveRate)
  }
  return item.group.subscription_type === 'subscription'
    ? (isEn.value ? 'Subscription' : '订阅配额池')
    : (isEn.value ? 'Pay-as-you-go' : '按量计费')
}

function platformBadgeStyle(platform: string) {
  const accent = platformAccentColor(platform)
  return {
    backgroundColor: `color-mix(in srgb, ${accent} 18%, transparent)`,
    borderColor: `color-mix(in srgb, ${accent} 32%, transparent)`,
    color: accent,
  }
}

function groupChipStyle(platform: string) {
  const accent = platformAccentColor(platform)
  return {
    backgroundColor: `color-mix(in srgb, ${accent} 14%, transparent)`,
    color: `color-mix(in srgb, ${accent} 76%, white)`,
  }
}

async function copyModelId(modelId: string) {
  try {
    await navigator.clipboard.writeText(modelId)
    copiedId.value = modelId
    window.setTimeout(() => {
      if (copiedId.value === modelId) copiedId.value = ''
    }, 1500)
  } catch {
    // ignore clipboard restrictions
  }
}

function openTryTarget(item: FlatCardModel) {
  if (item.model.unit_pricing?.unit === 'second') {
    void router.push('/video-studio')
    return
  }
  if (item.model.gpt_image || item.model.unit_pricing?.unit === 'image') {
    void router.push('/image-studio')
    return
  }
  void router.push({ path: '/playground', query: { model: item.model.name } })
}
</script>
