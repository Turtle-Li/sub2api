<template>
  <div class="space-y-6" data-testid="model-catalog-root">
    <!-- Page Header -->
    <div class="flex flex-wrap items-end justify-between gap-4">
      <div>
        <h1 class="text-2xl font-bold tracking-tight text-gray-950 dark:text-white sm:text-3xl">
          {{ t('modelCatalog.title') }}
        </h1>
        <p class="mt-1.5 text-sm text-gray-500 dark:text-zinc-400">
          {{ t('modelCatalog.subtitle') }}
        </p>
      </div>
      <span
        v-if="totalModelCount > 0"
        class="rounded-full border border-gray-200/90 bg-white px-3 py-1 font-mono text-xs font-medium tabular-nums text-gray-600 dark:border-white/10 dark:bg-white/[0.04] dark:text-zinc-300"
      >
        {{ t('modelCatalog.totalModels', { count: totalModelCount }) }}
      </span>
    </div>

    <!-- Optional Admin Pricing Note (Markdown) -->
    <div
      v-if="descriptionHtml"
      class="catalog-markdown rounded-2xl border border-gray-200/80 bg-white/90 px-5 py-4 text-sm dark:border-white/[0.08] dark:bg-white/[0.03]"
      v-html="descriptionHtml"
    ></div>

    <!-- Skeleton Loading State -->
    <div v-if="loading" class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
      <div
        v-for="n in 6"
        :key="n"
        class="h-52 animate-pulse rounded-2xl border border-gray-200/70 bg-gray-100/70 dark:border-white/[0.06] dark:bg-white/[0.03]"
      ></div>
    </div>

    <!-- Error State -->
    <div
      v-else-if="loadFailed"
      class="flex flex-col items-center justify-center gap-3 rounded-2xl border border-red-200 bg-red-50/70 px-6 py-12 text-center dark:border-red-500/25 dark:bg-red-500/10"
    >
      <p class="text-sm text-red-700 dark:text-red-300">{{ t('modelCatalog.loadFailed') }}</p>
      <button
        type="button"
        class="rounded-full bg-gray-900 px-4 py-1.5 text-xs font-semibold text-white hover:bg-gray-800 dark:bg-white dark:text-zinc-950"
        @click="$emit('retry')"
      >
        {{ t('modelCatalog.retry') }}
      </button>
    </div>

    <!-- Main Interactive Catalog -->
    <template v-else-if="catalog">
      <CatalogToolbar
        :tabs="tabOptions"
        :active-tab="activeTab"
        :vendors="vendorOptions"
        :vendor="selectedVendor"
        :search="searchQuery"
        :feature-options="featureOptions"
        :feature-filter="featureFilter"
        :sort-by="sortBy"
        :show-sort-toggle="activeTab === 'chat' || activeTab === 'image' || activeTab === 'video' || activeTab === 'digital_human'"
        :chat-view-mode="chatViewMode"
        @update:active-tab="setActiveTab"
        @update:vendor="selectedVendor = $event"
        @update:search="searchQuery = $event"
        @update:feature-filter="featureFilter = $event"
        @update:sort-by="sortBy = $event"
        @update:chat-view-mode="chatViewMode = $event"
      />

      <!-- Quick Series Detail Jump Rail -->
      <div
        v-if="activeTabSeries.length > 0"
        class="flex flex-wrap items-center gap-2"
        data-testid="catalog-series-rail"
      >
        <span class="text-[11.5px] font-medium text-gray-400 dark:text-zinc-500">
          {{ isEn ? 'Series Pages:' : '按系列看详情与分辨率定价：' }}
        </span>
        <router-link
          v-for="item in activeTabSeries"
          :key="item.slug"
          :to="`/model-plaza/series/${item.slug}`"
          class="inline-flex items-center gap-1.5 rounded-full border border-gray-200/90 bg-white px-3 py-1 text-[11.5px] font-medium text-gray-700 transition-colors hover:border-gray-900 hover:text-gray-950 dark:border-white/10 dark:bg-white/[0.04] dark:text-zinc-200 dark:hover:border-emerald-400/50 dark:hover:text-white"
        >
          <span class="h-1.5 w-1.5 rounded-full" :style="{ backgroundColor: item.accent }"></span>
          <span>{{ item.title }}</span>
          <span class="font-mono text-[10.5px] opacity-65">{{ item.startingPriceText }}</span>
        </router-link>
      </div>

      <CatalogChatSection
        v-if="activeTab === 'chat' && filteredChatModels.length > 0"
        :models="filteredChatModels"
        :view-mode="chatViewMode"
        :usd-to-cny-rate="catalog.usd_to_cny_rate"
      />
      <CatalogImageSection
        v-else-if="activeTab === 'image' && filteredImageModels.length > 0"
        :models="filteredImageModels"
      />
      <CatalogVideoSection
        v-else-if="activeTab === 'video' && filteredVideoModels.length > 0"
        :models="filteredVideoModels"
      />
      <div
        v-else-if="activeTab === 'digital_human' && filteredDigitalHumanModels.length > 0"
        class="space-y-4"
        data-testid="catalog-digital-human-section"
      >
        <div
          class="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-teal-500/20 bg-teal-500/[0.06] px-5 py-4 dark:border-teal-400/20 dark:bg-teal-500/[0.08]"
        >
          <div class="min-w-0 flex-1">
            <h2 class="text-sm font-semibold text-gray-950 dark:text-white">
              {{ t('modelCatalog.digitalHuman.bannerTitle') }}
            </h2>
            <p class="mt-1 text-xs leading-relaxed text-gray-600 dark:text-zinc-300">
              {{ t('modelCatalog.digitalHuman.bannerDesc') }}
            </p>
          </div>
          <router-link
            :to="{ path: '/video-studio', query: { mode: 'digital_human' } }"
            data-testid="catalog-open-digital-human-studio"
            class="inline-flex shrink-0 items-center gap-1.5 rounded-full bg-gray-900 px-4 py-2 text-xs font-semibold text-white transition-colors hover:bg-gray-800 dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200"
          >
            <span>{{ t('modelCatalog.digitalHuman.openStudio') }}</span>
            <span aria-hidden="true">→</span>
          </router-link>
        </div>
        <CatalogVideoSection :models="filteredDigitalHumanModels" />
      </div>
      <CatalogTTSSection
        v-else-if="activeTab === 'tts' && (filteredTTSModels.length > 0 || showVoiceClone)"
        :models="filteredTTSModels"
        :voice-clone="showVoiceClone ? catalog.tts.voice_clone : null"
      />
      <CatalogBGMSection
        v-else-if="activeTab === 'bgm' && (filteredBGMModels.length > 0 || (!hasActiveFilter && catalog.bgm.preset_count > 0))"
        :models="filteredBGMModels"
        :preset-count="catalog.bgm.preset_count"
      />

      <!-- Empty State with Cross-Tab Hits -->
      <div
        v-else
        class="flex flex-col items-center justify-center gap-3 rounded-2xl border border-dashed border-gray-300/90 px-6 py-14 text-center dark:border-white/15"
        data-testid="catalog-empty-state"
      >
        <p class="text-sm text-gray-500 dark:text-zinc-400">
          {{ hasActiveFilter ? t('modelCatalog.emptySearch') : t('modelCatalog.emptyCategory') }}
        </p>

        <div v-if="crossTabSearchHits.length > 0" class="flex flex-wrap items-center justify-center gap-2 pt-1">
          <span class="text-xs text-gray-400 dark:text-zinc-500">{{ t('modelCatalog.otherTabHitsHint') }}</span>
          <button
            v-for="hit in crossTabSearchHits"
            :key="hit.key"
            type="button"
            :data-testid="`cross-tab-hit-${hit.key}`"
            class="inline-flex items-center gap-1.5 rounded-full border border-gray-200 bg-white px-3 py-1 text-xs font-medium text-gray-800 transition-colors hover:border-gray-900 dark:border-white/15 dark:bg-white/[0.06] dark:text-white dark:hover:border-white/40"
            @click="jumpToTabWithSearch(hit.key)"
          >
            <span>{{ hit.label }}</span>
            <span class="font-mono text-[11px] opacity-70">({{ hit.count }})</span>
          </button>
        </div>

        <button
          v-if="hasActiveFilter"
          type="button"
          class="mt-1 rounded-full border border-gray-300 bg-white px-4 py-1.5 text-xs font-medium text-gray-700 transition-colors hover:bg-gray-50 dark:border-white/15 dark:bg-white/[0.05] dark:text-zinc-200 dark:hover:bg-white/[0.1]"
          @click="resetFilters"
        >
          {{ t('modelCatalog.resetFilters') }}
        </button>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import type {
  CatalogTabKey,
  PublicBGMModel,
  PublicChatModel,
  PublicImageModel,
  PublicModelCatalog,
  PublicTTSModel,
  PublicVideoModel,
} from './api'
import { acceptsDigitalHumanSubject, digitalHumanOrderIndex, publicDigitalHumanModel } from '@/features/video-studio/digitalHumanPolicy'
import { estimateVideoTierCost, getVendorMeta, isDigitalHumanCatalogModel, vendorLabel } from './vendors'
import { buildModelSeriesList, type ModelSeriesKind } from './series'
import CatalogToolbar, {
  type CatalogFeatureOption,
  type CatalogTabOption,
  type CatalogVendorOption,
} from './components/CatalogToolbar.vue'
import CatalogChatSection from './components/CatalogChatSection.vue'
import CatalogImageSection from './components/CatalogImageSection.vue'
import CatalogVideoSection from './components/CatalogVideoSection.vue'
import CatalogTTSSection from './components/CatalogTTSSection.vue'
import CatalogBGMSection from './components/CatalogBGMSection.vue'

const VALID_TABS: readonly CatalogTabKey[] = ['chat', 'image', 'video', 'digital_human', 'tts', 'bgm']

const props = defineProps<{
  catalog: PublicModelCatalog | null
  loading: boolean
  loadFailed: boolean
}>()

defineEmits<{
  retry: []
}>()

const route = useRoute()
const router = useRouter()
const { t, locale } = useI18n()

const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))

const activeTabSeries = computed(() => {
  const targetKind: ModelSeriesKind =
    activeTab.value === 'tts' || activeTab.value === 'bgm' ? 'audio' : activeTab.value
  return buildModelSeriesList(props.catalog, isEn.value).filter((s) => s.kind === targetKind)
})

function parseTabParam(raw: unknown): CatalogTabKey | null {
  const val = String(raw || '').toLowerCase().trim()
  return (VALID_TABS as readonly string[]).includes(val) ? (val as CatalogTabKey) : null
}

const activeTab = ref<CatalogTabKey>(parseTabParam(route.query.tab) ?? 'chat')
const selectedVendor = ref<string>('all')
const searchQuery = ref('')
const featureFilter = ref<string>('all')
const sortBy = ref<'default' | 'price_asc'>('default')
const chatViewMode = ref<'cards' | 'table'>('cards')

function setActiveTab(tab: CatalogTabKey) {
  if (activeTab.value === tab) return
  activeTab.value = tab
  selectedVendor.value = 'all'
  featureFilter.value = 'all'
  sortBy.value = 'default'
  void router.replace({ query: { ...route.query, tab } })
}

function jumpToTabWithSearch(tab: CatalogTabKey) {
  activeTab.value = tab
  selectedVendor.value = 'all'
  featureFilter.value = 'all'
  void router.replace({ query: { ...route.query, tab } })
}

function resetFilters() {
  selectedVendor.value = 'all'
  featureFilter.value = 'all'
  searchQuery.value = ''
  sortBy.value = 'default'
}

watch(
  () => route.query.tab,
  (next) => {
    const parsed = parseTabParam(next)
    if (parsed && parsed !== activeTab.value) {
      activeTab.value = parsed
      selectedVendor.value = 'all'
      featureFilter.value = 'all'
    }
  }
)

const descriptionHtml = computed(() => {
  const md = props.catalog?.description?.trim()
  if (!md) return ''
  return DOMPurify.sanitize(marked.parse(md) as string)
})

const allStandardVideoModels = computed<PublicVideoModel[]>(() =>
  (props.catalog?.video?.models ?? []).filter((m) => !isDigitalHumanCatalogModel(m))
)

const allDigitalHumanModels = computed<PublicVideoModel[]>(() =>
  (props.catalog?.video?.models ?? []).filter(isDigitalHumanCatalogModel)
    .map(publicDigitalHumanModel)
)

const totalModelCount = computed(() => {
  const c = props.catalog
  if (!c) return 0
  return (
    (c.chat?.models?.length ?? 0) +
    (c.image?.models?.length ?? 0) +
    allStandardVideoModels.value.length +
    allDigitalHumanModels.value.length +
    (c.tts?.models?.length ?? 0) +
    (c.bgm?.models?.length ?? 0)
  )
})

const tabOptions = computed<CatalogTabOption[]>(() => {
  const c = props.catalog
  const tabs: CatalogTabOption[] = [
    { key: 'chat', label: t('modelCatalog.tabs.chat'), count: c?.chat?.models?.length ?? 0, accent: '#34d399' },
    { key: 'image', label: t('modelCatalog.tabs.image'), count: c?.image?.models?.length ?? 0, accent: '#38bdf8' },
    { key: 'video', label: t('modelCatalog.tabs.video'), count: allStandardVideoModels.value.length, accent: '#a78bfa' },
    { key: 'digital_human', label: t('modelCatalog.tabs.digital_human'), count: allDigitalHumanModels.value.length, accent: '#14b8a6' },
    { key: 'tts', label: t('modelCatalog.tabs.tts'), count: c?.tts?.models?.length ?? 0, accent: '#f59e0b' },
    { key: 'bgm', label: t('modelCatalog.tabs.bgm'), count: c?.bgm?.models?.length ?? 0, accent: '#fb7185' },
  ]
  return tabs
})

watch(
  () => props.catalog,
  (next) => {
    if (!next || parseTabParam(route.query.tab)) return
    const currentCount = tabOptions.value.find((tab) => tab.key === activeTab.value)?.count ?? 0
    if (currentCount === 0) {
      const firstPopulated = tabOptions.value.find((tab) => tab.count > 0)
      if (firstPopulated) activeTab.value = firstPopulated.key
    }
  },
  { immediate: true }
)

const activeRawVendors = computed<string[]>(() => {
  const c = props.catalog
  if (!c) return []
  switch (activeTab.value) {
    case 'chat':
      return (c.chat?.models ?? []).map((m) => m.vendor)
    case 'image':
      return (c.image?.models ?? []).map((m) => m.vendor)
    case 'video':
      return allStandardVideoModels.value.map((m) => m.vendor)
    case 'digital_human':
      return allDigitalHumanModels.value.map((m) => m.vendor)
    case 'tts':
      return (c.tts?.models ?? []).map((m) => m.vendor)
    case 'bgm':
      return (c.bgm?.models ?? []).map((m) => m.vendor)
    default:
      return []
  }
})

const vendorOptions = computed<CatalogVendorOption[]>(() => {
  const counts = new Map<string, number>()
  for (const v of activeRawVendors.value) {
    const key = v || 'other'
    counts.set(key, (counts.get(key) ?? 0) + 1)
  }
  return [...counts.entries()].map(([id, count]) => ({
    id,
    label: vendorLabel(id, isEn.value),
    dotColor: getVendorMeta(id).dotColor,
    count,
  }))
})

const featureOptions = computed<CatalogFeatureOption[]>(() => {
  switch (activeTab.value) {
    case 'chat':
      return [
        { key: 'all', label: t('modelCatalog.filters.billingAll') },
        { key: 'payg', label: t('modelCatalog.filters.billingPayg') },
        { key: 'subscription', label: t('modelCatalog.filters.billingSubscription') },
      ]
    case 'image':
      return [
        { key: 'all', label: t('modelCatalog.filters.featureAll') },
        { key: 'recommended', label: t('modelCatalog.filters.featureRecommended') },
        { key: 'ref', label: t('modelCatalog.filters.featureRefImage') },
        { key: '4k', label: t('modelCatalog.filters.feature4K') },
      ]
    case 'video':
      return [
        { key: 'all', label: t('modelCatalog.filters.featureAll') },
        { key: 'recommended', label: t('modelCatalog.filters.featureRecommended') },
        { key: 'audio', label: t('modelCatalog.filters.featureAudio') },
        { key: 'frames', label: t('modelCatalog.filters.featureFrames') },
        { key: 'ref', label: t('modelCatalog.filters.featureMultiRef') },
      ]
    case 'digital_human':
      return [
        { key: 'all', label: t('modelCatalog.filters.featureAll') },
        { key: 'recommended', label: t('modelCatalog.filters.featureRecommended') },
        { key: 'portrait_image', label: t('modelCatalog.filters.featurePortraitImage') },
        { key: 'plate_video', label: t('modelCatalog.filters.featurePlateVideo') },
      ]
    default:
      return []
  }
})

const hasActiveFilter = computed(
  () => selectedVendor.value !== 'all' || featureFilter.value !== 'all' || searchQuery.value.trim() !== ''
)

function matchesQuery(q: string, fields: Array<string | string[] | undefined>): boolean {
  if (!q) return true
  for (const f of fields) {
    if (!f) continue
    if (Array.isArray(f)) {
      if (f.some((item) => item.toLowerCase().includes(q))) return true
    } else if (f.toLowerCase().includes(q)) {
      return true
    }
  }
  return false
}

const normalizedQuery = computed(() => searchQuery.value.trim().toLowerCase())

const filteredChatModels = computed<PublicChatModel[]>(() => {
  let list = props.catalog?.chat?.models ?? []
  if (selectedVendor.value !== 'all') {
    list = list.filter((m) => m.vendor === selectedVendor.value)
  }
  if (featureFilter.value === 'payg') {
    list = list.filter((m) => m.has_payg)
  } else if (featureFilter.value === 'subscription') {
    list = list.filter((m) => m.has_subscription)
  }
  if (normalizedQuery.value) {
    list = list.filter((m) =>
      matchesQuery(normalizedQuery.value, [m.id, m.label, vendorLabel(m.vendor, isEn.value)])
    )
  }
  if (sortBy.value === 'price_asc') {
    return [...list].sort((a, b) => {
      const pa = a.best_output_per_million ?? a.best_input_per_million ?? Number.POSITIVE_INFINITY
      const pb = b.best_output_per_million ?? b.best_input_per_million ?? Number.POSITIVE_INFINITY
      return pa - pb || a.id.localeCompare(b.id)
    })
  }
  return list
})

const filteredImageModels = computed<PublicImageModel[]>(() => {
  let list = props.catalog?.image?.models ?? []
  if (selectedVendor.value !== 'all') {
    list = list.filter((m) => m.vendor === selectedVendor.value)
  }
  if (featureFilter.value === 'recommended') {
    list = list.filter((m) => m.recommended)
  } else if (featureFilter.value === 'ref') {
    list = list.filter((m) => (m.max_reference_images ?? 0) > 0)
  } else if (featureFilter.value === '4k') {
    list = list.filter(
      (m) =>
        m.tiers.some((tier) => tier.label.toUpperCase() === '4K') ||
        (m.sizes ?? []).some((sz) => sz.toUpperCase() === '4K')
    )
  }
  if (normalizedQuery.value) {
    list = list.filter((m) =>
      matchesQuery(normalizedQuery.value, [m.id, m.label, m.best_for, m.tags, vendorLabel(m.vendor, isEn.value)])
    )
  }
  if (sortBy.value === 'price_asc') {
    return [...list].sort((a, b) => {
      const pa = a.min_price ?? Number.POSITIVE_INFINITY
      const pb = b.min_price ?? Number.POSITIVE_INFINITY
      return pa - pb || a.id.localeCompare(b.id)
    })
  }
  return list
})

const filteredVideoModels = computed<PublicVideoModel[]>(() => {
  let list = allStandardVideoModels.value
  if (selectedVendor.value !== 'all') {
    list = list.filter((m) => m.vendor === selectedVendor.value)
  }
  if (featureFilter.value === 'recommended') {
    list = list.filter((m) => m.recommended)
  } else if (featureFilter.value === 'audio') {
    list = list.filter((m) => m.supports_audio)
  } else if (featureFilter.value === 'frames') {
    list = list.filter((m) => m.supports_frames)
  } else if (featureFilter.value === 'ref') {
    list = list.filter((m) => (m.max_reference_images ?? 0) > 0)
  }
  if (normalizedQuery.value) {
    list = list.filter((m) =>
      matchesQuery(normalizedQuery.value, [m.id, m.label, m.best_for, m.tags, vendorLabel(m.vendor, isEn.value)])
    )
  }
  if (sortBy.value === 'price_asc') {
    const score = (m: PublicVideoModel) => {
      if (m.example?.amount != null) return m.example.amount
      const first = m.tiers[0]
      return first
        ? (estimateVideoTierCost(m.pricing_mode, first, m.default_seconds || m.min_seconds || 5) ??
            Number.POSITIVE_INFINITY)
        : Number.POSITIVE_INFINITY
    }
    return [...list].sort((a, b) => score(a) - score(b) || a.id.localeCompare(b.id))
  }
  return list
})

const filteredDigitalHumanModels = computed<PublicVideoModel[]>(() => {
  let list = allDigitalHumanModels.value
  if (selectedVendor.value !== 'all') {
    list = list.filter((m) => m.vendor === selectedVendor.value)
  }
  if (featureFilter.value === 'recommended') {
    list = list.filter((m) => m.recommended)
  } else if (featureFilter.value === 'portrait_image') {
    list = list.filter((m) => acceptsDigitalHumanSubject(m, 'image'))
  } else if (featureFilter.value === 'plate_video') {
    list = list.filter((m) => acceptsDigitalHumanSubject(m, 'video'))
  }
  if (normalizedQuery.value) {
    list = list.filter((m) =>
      matchesQuery(normalizedQuery.value, [
        m.id,
        m.label,
        m.best_for,
        m.tags,
        '数字人',
        '口播',
        '对口型',
        'digital human',
        'lip sync',
        vendorLabel(m.vendor, isEn.value),
      ])
    )
  }
  if (sortBy.value === 'price_asc') {
    const unitPrice = (m: PublicVideoModel) => Math.min(...m.tiers.map(tier => tier.price_per_second ?? Infinity))
    return [...list].sort((a, b) => unitPrice(a) - unitPrice(b) || digitalHumanOrderIndex(a.id) - digitalHumanOrderIndex(b.id))
  }
  return [...list].sort((a, b) => digitalHumanOrderIndex(a.id) - digitalHumanOrderIndex(b.id))
})

const filteredTTSModels = computed<PublicTTSModel[]>(() => {
  let list = props.catalog?.tts?.models ?? []
  if (selectedVendor.value !== 'all') {
    list = list.filter((m) => m.vendor === selectedVendor.value)
  }
  if (normalizedQuery.value) {
    list = list.filter((m) =>
      matchesQuery(normalizedQuery.value, [m.id, m.label, m.best_for, m.tags, vendorLabel(m.vendor, isEn.value)])
    )
  }
  return list
})

const showVoiceClone = computed(() => {
  const vc = props.catalog?.tts?.voice_clone
  if (!vc?.enabled) return false
  if (selectedVendor.value !== 'all') return false
  if (!normalizedQuery.value) return true
  return matchesQuery(normalizedQuery.value, ['voice', 'clone', '声纹', '克隆', '音色', vc.supported_models])
})

const filteredBGMModels = computed<PublicBGMModel[]>(() => {
  let list = props.catalog?.bgm?.models ?? []
  if (selectedVendor.value !== 'all') {
    list = list.filter((m) => m.vendor === selectedVendor.value)
  }
  if (normalizedQuery.value) {
    list = list.filter((m) =>
      matchesQuery(normalizedQuery.value, [m.id, m.label, m.best_for, m.tags, vendorLabel(m.vendor, isEn.value)])
    )
  }
  return list
})

const crossTabSearchHits = computed(() => {
  const q = normalizedQuery.value
  const c = props.catalog
  if (!q || !c) return []
  const hits: Array<{ key: CatalogTabKey; label: string; count: number }> = []
  const check = (key: CatalogTabKey, count: number) => {
    if (key !== activeTab.value && count > 0) {
      hits.push({ key, label: t(`modelCatalog.tabs.${key}`), count })
    }
  }
  check('chat', (c.chat?.models ?? []).filter((m) => matchesQuery(q, [m.id, m.label, vendorLabel(m.vendor, isEn.value)])).length)
  check('image', (c.image?.models ?? []).filter((m) => matchesQuery(q, [m.id, m.label, m.best_for, m.tags, vendorLabel(m.vendor, isEn.value)])).length)
  check('video', allStandardVideoModels.value.filter((m) => matchesQuery(q, [m.id, m.label, m.best_for, m.tags, vendorLabel(m.vendor, isEn.value)])).length)
  check(
    'digital_human',
    allDigitalHumanModels.value.filter((m) =>
      matchesQuery(q, [m.id, m.label, m.best_for, m.tags, '数字人', '口播', '对口型', 'digital human', 'lip sync', vendorLabel(m.vendor, isEn.value)])
    ).length
  )
  check('tts', (c.tts?.models ?? []).filter((m) => matchesQuery(q, [m.id, m.label, m.best_for, m.tags, vendorLabel(m.vendor, isEn.value)])).length)
  check('bgm', (c.bgm?.models ?? []).filter((m) => matchesQuery(q, [m.id, m.label, m.best_for, m.tags, vendorLabel(m.vendor, isEn.value)])).length)
  return hits
})
</script>

<style scoped>
.catalog-markdown {
  line-height: 1.7;
  overflow-wrap: anywhere;
}

.catalog-markdown :deep(p) {
  @apply mb-2 text-gray-700 last:mb-0 dark:text-zinc-300;
}

.catalog-markdown :deep(a) {
  @apply text-primary-600 underline underline-offset-4 hover:text-primary-700 dark:text-sky-300;
}

.catalog-markdown :deep(ul),
.catalog-markdown :deep(ol) {
  @apply mb-2 list-disc pl-5 text-gray-700 dark:text-zinc-300;
}

.catalog-markdown :deep(code) {
  @apply rounded bg-gray-100 px-1.5 py-0.5 font-mono text-xs dark:bg-white/10;
}
</style>
