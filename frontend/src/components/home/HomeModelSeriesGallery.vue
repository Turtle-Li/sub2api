<template>
  <section id="models" class="tt-section scroll-mt-20" data-test="home-model-series-gallery">
    <div class="tt-container">
      <!-- Editorial Header + Modality Filter -->
      <div class="flex flex-col justify-between gap-5 lg:flex-row lg:items-end">
        <div class="max-w-xl">
          <p class="tt-eyebrow">{{ t('home.ttai.seriesGallery.eyebrow') }}</p>
          <h2 class="tt-h2 mt-2.5">{{ t('home.ttai.seriesGallery.title') }}</h2>
          <p class="mt-2 text-[14px] leading-relaxed text-[var(--tt-ink-muted)]">
            {{ t('home.ttai.seriesGallery.desc') }}
          </p>
        </div>

        <div class="flex flex-wrap items-center gap-2.5">
          <div
            class="inline-flex flex-wrap items-center gap-1 rounded-full border border-white/[0.1] bg-[#0e1119] p-1"
            role="tablist"
            :aria-label="t('home.ttai.seriesGallery.filterAria')"
          >
            <button
              v-for="tab in filterTabs"
              :key="tab.id"
              type="button"
              role="tab"
              :aria-selected="activeFilter === tab.id"
              :data-test="`series-filter-${tab.id}`"
              class="rounded-full px-3.5 py-1.5 text-[12px] font-semibold transition-colors"
              :class="
                activeFilter === tab.id
                  ? 'bg-white text-[#080a0f]'
                  : 'text-white/65 hover:text-white'
              "
              @click="activeFilter = tab.id"
            >
              {{ t(tab.labelKey) }}
            </button>
          </div>

          <router-link
            v-if="showModelPlazaEntry"
            to="/model-plaza"
            class="inline-flex h-9 items-center gap-1.5 rounded-full border border-white/15 bg-white/[0.04] px-4 text-[12.5px] font-semibold text-white transition-colors hover:border-white/35 hover:bg-white/[0.09]"
          >
            <span>{{ t('home.ttai.models.plazaBtn') }}</span>
            <Icon name="arrowRight" size="xs" />
          </router-link>
        </div>
      </div>

      <!-- Full-Bleed Visual Series Gallery Cards (Click -> /model-plaza/series/:slug) -->
      <div class="mt-7 grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
        <router-link
          v-for="item in visibleSeries"
          :key="item.slug"
          :to="`/model-plaza/series/${item.slug}`"
          :data-test="`home-series-card-${item.slug}`"
          class="tt-series-card group relative block overflow-hidden rounded-[22px] border border-white/[0.09] bg-[#0e1119]"
          @mouseenter="hoveredSlug = item.slug"
          @mouseleave="hoveredSlug = ''"
        >
          <div class="relative aspect-[16/10] w-full overflow-hidden bg-black">
            <img
              :src="item.poster"
              :alt="item.title"
              loading="lazy"
              decoding="async"
              class="h-full w-full object-cover object-center transition-transform duration-700 ease-out group-hover:scale-[1.05]"
            />
            <video
              v-if="item.video && allowVideoPlayback && hoveredSlug === item.slug"
              :src="item.video"
              :poster="item.poster"
              autoplay
              muted
              loop
              playsinline
              preload="none"
              class="absolute inset-0 h-full w-full object-cover object-center"
            />

            <!-- Clean bottom cinema scrim so visual shines bright at top -->
            <div
              class="pointer-events-none absolute inset-0"
              style="background: linear-gradient(180deg, rgba(8,10,15,0.16) 0%, rgba(8,10,15,0.06) 38%, rgba(8,10,15,0.88) 84%, rgba(8,10,15,0.97) 100%);"
            ></div>

            <!-- Top Bar: Badge + Live Starting Price -->
            <div class="absolute inset-x-3.5 top-3.5 flex items-center justify-between gap-2">
              <span class="inline-flex items-center gap-1.5 rounded-full border border-white/18 bg-black/55 px-2.5 py-1 font-mono text-[10.5px] font-semibold text-white backdrop-blur-md">
                <span class="h-1.5 w-1.5 rounded-full" :style="{ backgroundColor: item.accent }"></span>
                <span>{{ item.badge }}</span>
              </span>

              <span class="rounded-full border border-emerald-400/35 bg-black/65 px-2.5 py-1 font-mono text-[11px] font-semibold text-emerald-300 backdrop-blur-md">
                {{ item.startingPriceText }}
              </span>
            </div>

            <!-- Bottom Overlay: Title + Resolution Pills + Arrow -->
            <div class="absolute inset-x-4 bottom-4">
              <div class="flex items-end justify-between gap-3">
                <div class="min-w-0">
                  <h3 class="truncate text-[17px] font-bold tracking-[-0.02em] text-white">
                    {{ item.title }}
                  </h3>
                  <p class="mt-0.5 truncate text-[12px] text-white/75">
                    {{ item.tagline }}
                  </p>
                </div>
                <span class="flex h-8 w-8 shrink-0 items-center justify-center rounded-full border border-white/20 bg-white/10 text-white backdrop-blur-md transition-all group-hover:bg-white group-hover:text-[#080a0f]">
                  <Icon name="arrowRight" size="xs" />
                </span>
              </div>

              <div class="mt-2.5 flex flex-wrap items-center gap-1.5">
                <span
                  v-for="chip in item.resolutionChips.slice(0, 4)"
                  :key="`${item.slug}-${chip}`"
                  class="rounded-md border border-white/12 bg-white/[0.08] px-2 py-0.5 font-mono text-[10.5px] text-white/85 backdrop-blur-sm"
                >
                  {{ chip }}
                </span>
                <span
                  v-if="item.durationText"
                  class="rounded-md border border-white/10 bg-black/45 px-2 py-0.5 font-mono text-[10.5px] text-white/70"
                >
                  {{ item.durationText }}
                </span>
              </div>
            </div>
          </div>
        </router-link>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { getPublicModelCatalog, type PublicModelCatalog } from '@/features/model-catalog/api'
import { applyPublicCatalogToFlagships } from '@/features/model-catalog/flagships'
import { buildModelSeriesList, type ModelSeriesKind } from '@/features/model-catalog/series'

type GalleryFilter = 'featured' | ModelSeriesKind

const props = defineProps<{
  showModelPlazaEntry: boolean
  allowVideoPlayback: boolean
}>()

const { t, locale } = useI18n()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))

const activeFilter = ref<GalleryFilter>('featured')
const hoveredSlug = ref('')
const catalog = ref<PublicModelCatalog | null>(null)
let controller: AbortController | null = null
let fetched = false

const filterTabs: Array<{ id: GalleryFilter; labelKey: string }> = [
  { id: 'featured', labelKey: 'home.ttai.seriesGallery.tabs.featured' },
  { id: 'video', labelKey: 'home.ttai.seriesGallery.tabs.video' },
  { id: 'digital_human', labelKey: 'home.ttai.seriesGallery.tabs.digitalHuman' },
  { id: 'image', labelKey: 'home.ttai.seriesGallery.tabs.image' },
  { id: 'chat', labelKey: 'home.ttai.seriesGallery.tabs.chat' },
  { id: 'audio', labelKey: 'home.ttai.seriesGallery.tabs.audio' },
]

const allSeries = computed(() => buildModelSeriesList(catalog.value, isEn.value))

const visibleSeries = computed(() => {
  if (activeFilter.value === 'featured') {
    return allSeries.value.filter((item) => item.featuredOnHome).slice(0, 9)
  }
  return allSeries.value.filter((item) => item.kind === activeFilter.value)
})

async function hydrateCatalog() {
  if (fetched || !props.showModelPlazaEntry) return
  fetched = true
  controller = new AbortController()
  try {
    catalog.value = await getPublicModelCatalog({ signal: controller.signal, silent: true })
    applyPublicCatalogToFlagships(catalog.value)
  } catch {
    fetched = false
  }
}

watch(
  () => props.showModelPlazaEntry,
  (visible) => {
    if (visible) void hydrateCatalog()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  controller?.abort()
})
</script>

<style scoped>
.tt-series-card {
  transition: transform 0.28s cubic-bezier(0.22, 1, 0.36, 1), border-color 0.25s ease, box-shadow 0.28s ease;
}

.tt-series-card:hover {
  transform: translateY(-3px);
  border-color: rgba(255, 255, 255, 0.26);
  box-shadow: 0 28px 64px -30px rgba(0, 0, 0, 0.85);
}
</style>
