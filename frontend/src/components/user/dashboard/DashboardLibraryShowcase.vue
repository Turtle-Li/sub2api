<template>
  <section
    v-if="visible"
    class="space-y-4"
    data-test="dashboard-library-showcase"
    aria-label="灵感与实测库精选"
  >
    <div class="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
      <div class="space-y-1">
        <div class="flex flex-wrap items-center gap-2">
          <h2 class="text-[16px] font-semibold tracking-[-0.015em] text-white">
            {{ isEn ? 'Inspiration & Tested Skill Library' : '灵感与实测库' }}
          </h2>
          <span
            class="inline-flex items-center gap-1 rounded-full border border-emerald-400/25 bg-emerald-500/12 px-2 py-0.5 font-mono text-[10.5px] font-semibold text-emerald-300"
          >
            <span class="h-1.5 w-1.5 rounded-full bg-emerald-400"></span>
            <span>{{ totalCountLabel }}</span>
          </span>
        </div>
        <p class="text-[12.5px] text-[#858fa6]">
          {{
            isEn
              ? 'Real 60fps design skills, viral video ads & ASO screens — click any card to compare or send straight into your studio.'
              : '真实 60fps 动效实测、爆款广告原片与商店页拆解 · 点开即可一键直灌生图/视频工坊或发给 AI'
          }}
        </p>
      </div>

      <div class="flex flex-wrap items-center gap-2.5">
        <div
          class="inline-flex items-center gap-1 rounded-full border border-white/[0.09] bg-white/[0.04] p-1"
          role="tablist"
          :aria-label="isEn ? 'Library showcase channel' : '切换精选频道'"
        >
          <button
            v-for="tab in showcaseTabs"
            :key="tab.id"
            type="button"
            role="tab"
            :aria-selected="activeTab === tab.id"
            :data-test="`dashboard-library-tab-${tab.id}`"
            class="dash-lib-tab inline-flex items-center gap-1.5 rounded-full px-3 py-1 text-[12px] font-medium transition-all"
            :class="{ 'is-active': activeTab === tab.id }"
            @click="switchShowcaseTab(tab.id)"
          >
            <span>{{ tab.label }}</span>
            <span
              v-if="tab.count > 0"
              class="dash-lib-tab-count font-mono text-[10.5px]"
            >
              {{ tab.count }}
            </span>
          </button>
        </div>

        <router-link
          :to="`/library/${activeTab}`"
          data-test="dashboard-library-view-all"
          class="inline-flex items-center gap-1 rounded-full border border-white/[0.14] bg-white/[0.06] px-3.5 py-1.5 text-[12px] font-medium text-white transition-colors hover:border-white/[0.28] hover:bg-white/[0.12]"
        >
          <span>{{ isEn ? 'Explore All' : '逛全部案例' }}</span>
          <svg class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
            <path stroke-linecap="round" stroke-linejoin="round" d="M8.25 4.5l7.5 7.5-7.5 7.5" />
          </svg>
        </router-link>
      </div>
    </div>

    <!-- Loading Skeleton -->
    <div v-if="loading && cards.length === 0" aria-hidden="true" class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
      <div
        v-for="n in 4"
        :key="n"
        class="overflow-hidden rounded-2xl border border-white/[0.08] bg-[#141824] p-2.5"
      >
        <div class="aspect-[16/10] w-full animate-pulse rounded-xl bg-white/[0.06]"></div>
        <div class="mt-3 h-4 w-2/3 animate-pulse rounded bg-white/[0.08]"></div>
        <div class="mt-2 h-3 w-full animate-pulse rounded bg-white/[0.05]"></div>
      </div>
    </div>

    <!-- Live Interactive 4-Card Strip -->
    <div
      v-else-if="cards.length > 0"
      class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4"
    >
      <router-link
        v-for="(item, idx) in cards"
        :key="`${activeTab}-${item.id}`"
        :to="{ path: `/library/${activeTab}`, query: { item: item.id } }"
        :data-test="`dashboard-library-card-${item.id}`"
        class="group flex flex-col overflow-hidden rounded-2xl border border-white/[0.09] bg-[#141824]/95 transition-all duration-300 hover:-translate-y-0.5 hover:border-white/[0.22] hover:bg-[#181d2c] hover:shadow-[0_18px_38px_rgba(0,0,0,0.44)]"
      >
        <div class="relative aspect-[16/10] w-full overflow-hidden bg-[#0c0f18]">
          <LibraryLiveTile
            :poster="cardPreviewImage(item, activeTab)"
            :video-src="cardVideo(item)"
            :alt="cardHeading(item, activeTab)"
            :mode="activeTab === 'skills' ? 'viewport' : 'hover'"
            :position="activeTab === 'skills' ? 'top center' : 'center'"
            :eager="idx < 4"
            fallback-label=""
          />
          <div
            class="pointer-events-none absolute inset-x-0 bottom-0 h-14 bg-gradient-to-t from-black/70 via-black/20 to-transparent opacity-80 transition-opacity group-hover:opacity-95"
          ></div>
          <span
            v-if="cardVideo(item)"
            class="pointer-events-none absolute left-2.5 top-2.5 inline-flex items-center gap-1 rounded-full border border-white/15 bg-black/55 px-2 py-0.5 font-mono text-[10px] font-medium text-white/90 backdrop-blur-md"
          >
            <span class="h-1.5 w-1.5 rounded-full bg-emerald-400"></span>
            <span>{{ activeTab === 'skills' ? 'LIVE' : 'VIDEO' }}</span>
          </span>
          <span
            class="pointer-events-none absolute right-2.5 top-2.5 inline-flex items-center gap-1 rounded-full border border-white/15 bg-black/60 px-2.5 py-0.5 text-[11px] font-medium text-white/90 opacity-0 backdrop-blur-md transition-all duration-200 group-hover:opacity-100"
          >
            <span>{{ activeTab === 'skills' ? (isEn ? 'Compare' : '看对比') : (isEn ? 'Inspect' : '看拆解') }}</span>
            <svg class="h-3 w-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.2">
              <path stroke-linecap="round" stroke-linejoin="round" d="M4.5 19.5l15-15m0 0H8.25m11.25 0v11.25" />
            </svg>
          </span>
        </div>

        <div class="flex flex-1 flex-col gap-1.5 px-3.5 py-3">
          <div class="flex items-center justify-between gap-2">
            <div class="flex min-w-0 items-center gap-1.5">
              <span class="h-1.5 w-1.5 shrink-0 rounded-full bg-emerald-400"></span>
              <h3 class="truncate text-[13.5px] font-semibold tracking-[-0.01em] text-white">
                {{ cardHeading(item, activeTab) }}
              </h3>
            </div>
            <span
              v-if="formatItemStat(item, activeTab)"
              class="shrink-0 font-mono text-[11px] font-medium text-[#9aa4bb] tabular-nums"
            >
              {{ formatItemStat(item, activeTab) }}
            </span>
          </div>
          <p class="line-clamp-2 text-[12px] leading-relaxed text-[#8d96ab]">
            {{ cardSubtitle(item) }}
          </p>
        </div>
      </router-link>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  getLibraryMeta,
  listLibraryItems,
  type LibraryItem,
  type LibraryMeta,
} from '@/api/library'
import LibraryLiveTile from '@/features/library/LibraryLiveTile.vue'
import {
  adPreviewVideo,
  cardHeading,
  cardPreviewImage,
  formatItemStat,
  itemCategory,
  itemSummary,
  platformLabel,
  skillCategoryLabel,
  skillLoopVideo,
} from '@/features/library/formatters'

type ShowcaseTab = 'skills' | 'ads' | 'aso'

const { locale } = useI18n()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))

const meta = ref<LibraryMeta | null>(null)
const activeTab = ref<ShowcaseTab>('skills')
const loading = ref(true)
const tabCache = ref<Partial<Record<ShowcaseTab, LibraryItem[]>>>({})
let activeController: AbortController | null = null
let requestSeq = 0

const visible = computed(() => {
  if (meta.value?.enabled === false) return false
  return loading.value || cards.value.length > 0
})

const cards = computed<LibraryItem[]>(() => tabCache.value[activeTab.value] || [])

const totalCountLabel = computed(() => {
  const counts = meta.value?.counts
  if (!counts) return isEn.value ? 'NEW' : '免费解锁'
  const total =
    Number(counts.skills || 0) +
    Number(counts.ads || 0) +
    Number(counts.aso || 0) +
    Number(counts.playbooks || 0) +
    Number(counts.directions || 0)
  if (total <= 0) return 'NEW'
  return isEn.value ? `${total.toLocaleString()} cases` : `${total.toLocaleString()} 实测案例`
})

const showcaseTabs = computed<Array<{ id: ShowcaseTab; label: string; count: number }>>(() => [
  {
    id: 'skills',
    label: isEn.value ? 'Skills' : '设计 Skill',
    count: Number(meta.value?.counts?.skills || 0),
  },
  {
    id: 'ads',
    label: isEn.value ? 'Viral Ads' : '爆款广告',
    count: Number(meta.value?.counts?.ads || 0),
  },
  {
    id: 'aso',
    label: isEn.value ? 'App Screens' : '商店页',
    count: Number(meta.value?.counts?.aso || 0),
  },
])

function cardVideo(item: LibraryItem): string {
  if (activeTab.value === 'skills') return skillLoopVideo(item)
  if (activeTab.value === 'ads') return adPreviewVideo(item)
  return ''
}

function cardSubtitle(item: LibraryItem): string {
  const summary = itemSummary(item)
  if (summary) return summary
  if (activeTab.value === 'skills') return skillCategoryLabel(itemCategory(item))
  if (activeTab.value === 'ads') {
    const plat = typeof item.platform === 'string' ? platformLabel(item.platform) : ''
    const brand = typeof item.brand === 'string' ? item.brand : typeof item.creator === 'string' ? item.creator : ''
    return [plat, brand].filter(Boolean).join(' · ')
  }
  return itemCategory(item)
}

async function fetchTabPreview(tab: ShowcaseTab) {
  if (tabCache.value[tab]?.length) return
  if (activeController) activeController.abort()
  const controller = new AbortController()
  activeController = controller
  const seq = ++requestSeq
  loading.value = true
  try {
    const res = await listLibraryItems(
      {
        tab,
        page: 1,
        page_size: 4,
        sort: tab === 'skills' ? 'video_first' : tab === 'ads' ? 'plays' : 'rev',
        has_video: tab === 'ads' ? true : undefined,
      },
      controller.signal,
    )
    if (seq !== requestSeq || controller.signal.aborted) return
    tabCache.value = {
      ...tabCache.value,
      [tab]: res.items.slice(0, 4),
    }
  } catch {
    // Gracefully stay silent on dashboard showcase errors.
  } finally {
    if (seq === requestSeq) {
      loading.value = false
    }
  }
}

function switchShowcaseTab(tab: ShowcaseTab) {
  if (!meta.value?.enabled || activeTab.value === tab) return
  activeTab.value = tab
  void fetchTabPreview(tab)
}

onMounted(async () => {
  try {
    const loaded = await getLibraryMeta()
    meta.value = loaded
    if (!loaded?.enabled) {
      loading.value = false
      return
    }
    await fetchTabPreview(activeTab.value)
  } catch {
    loading.value = false
  }
})

onBeforeUnmount(() => {
  if (activeController) activeController.abort()
})
</script>

<style scoped>
.dash-lib-tab {
  color: #aeb6c8;
  background: transparent;
}

.dash-lib-tab:hover {
  color: #ffffff;
}

.dash-lib-tab .dash-lib-tab-count {
  color: #7c869c;
}

.dash-lib-tab.is-active {
  background: #ffffff;
  color: #0e1118;
  box-shadow: 0 2px 10px rgba(0, 0, 0, 0.25);
}

.dash-lib-tab.is-active .dash-lib-tab-count {
  color: rgba(14, 17, 24, 0.62);
}
</style>
