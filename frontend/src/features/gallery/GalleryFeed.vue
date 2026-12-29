<template>
  <div class="tt-gallery-page" data-test="gallery-page">
    <!-- Sticky Editorial Header & 2-Layer Jimeng-style Taxonomy -->
    <header class="tt-gal-header">
      <div class="tt-gal-header-top">
        <div>
          <div class="tt-gal-title-row">
            <h1 class="tt-gal-title">{{ t('gallery.title') }}</h1>
            <span
              v-if="(!loading || items.length) && (activeChannel === 'mine' || total >= 50)"
              class="tt-gal-count-pill"
            >
              {{ t('gallery.filters.totalCount', { count: total }) }}
            </span>
          </div>
          <p class="tt-gal-subtitle">{{ t('gallery.subtitle') }}</p>
        </div>

        <!-- Compact Search, Ratio & Sort Controls -->
        <div class="tt-gal-controls">
          <div class="tt-gal-search">
            <Icon name="search" size="xs" class="tt-gal-search-icon" aria-hidden="true" />
            <input
              v-model="searchDraft"
              data-test="gallery-search-input"
              type="search"
              class="tt-gal-search-input"
              :placeholder="t('gallery.filters.searchPlaceholder')"
              @keydown.enter.prevent="commitSearch"
            />
            <button
              v-if="searchDraft"
              type="button"
              class="tt-gal-search-clear"
              :aria-label="t('gallery.filters.clear')"
              @click="clearSearch"
            >
              <Icon name="x" size="xs" aria-hidden="true" />
            </button>
          </div>

          <select
            v-model="activeRatio"
            data-test="gallery-ratio-select"
            class="tt-gal-select"
            :aria-label="t('gallery.filters.ratioAll')"
          >
            <option value="">{{ t('gallery.filters.ratioAll') }}</option>
            <option v-for="r in GALLERY_RATIOS" :key="r" :value="r">{{ r }}</option>
          </select>

          <div
            v-if="activeChannel !== 'mine'"
            class="tt-gal-sort-group"
            role="group"
            :aria-label="t('gallery.filters.sortFeatured')"
          >
            <button
              v-for="opt in sortOptions"
              :key="opt.id"
              type="button"
              :data-test="`gallery-sort-${opt.id}`"
              class="tt-gal-sort-btn"
              :class="{ 'is-active': activeSort === opt.id }"
              :aria-pressed="activeSort === opt.id"
              @click="activeSort = opt.id"
            >
              {{ t(opt.labelKey) }}
            </button>
          </div>
        </div>
      </div>

      <!-- Level 1 Channel Tabs -->
      <nav class="tt-gal-channel-bar" role="tablist" :aria-label="t('gallery.title')">
        <button
          v-for="tab in publicChannelTabs"
          :key="tab.id"
          type="button"
          role="tab"
          :data-test="`gallery-channel-${tab.id}`"
          :aria-selected="activeChannel === tab.id"
          class="tt-gal-channel-tab"
          :class="{ 'is-active': activeChannel === tab.id }"
          @click="selectChannel(tab.id)"
        >
          {{ t(tab.labelKey) }}
        </button>

        <template v-if="authStore.isAuthenticated">
          <span class="tt-gal-channel-divider" aria-hidden="true"></span>
          <button
            type="button"
            role="tab"
            data-test="gallery-channel-mine"
            :aria-selected="activeChannel === 'mine'"
            class="tt-gal-channel-tab"
            :class="{ 'is-active': activeChannel === 'mine' }"
            @click="selectChannel('mine')"
          >
            {{ t('gallery.channels.mine') }}
          </button>
        </template>
      </nav>

      <!-- Level 2 Topic Tag Chips -->
      <div class="tt-gal-tag-strip" role="group" :aria-label="t('gallery.tags.all')">
        <button
          type="button"
          data-test="gallery-tag-all"
          class="tt-gal-tag-chip"
          :class="{ 'is-active': activeTag === '' }"
          :aria-pressed="activeTag === ''"
          @click="activeTag = ''"
        >
          {{ t('gallery.tags.all') }}
        </button>
        <button
          v-for="tag in GALLERY_PRESET_TAGS"
          :key="tag"
          type="button"
          :data-test="`gallery-tag-${tag}`"
          class="tt-gal-tag-chip"
          :class="{ 'is-active': activeTag === tag }"
          :aria-pressed="activeTag === tag"
          @click="activeTag = activeTag === tag ? '' : tag"
        >
          {{ tag }}
        </button>
      </div>
    </header>

    <!-- Initial / Filter-Switch Isomorphic Skeleton State (Exact column & mixed-ratio parity) -->
    <div
      v-if="loading && !items.length"
      class="tt-gal-masonry"
      data-test="gallery-skeleton"
      aria-busy="true"
      aria-label="Loading gallery"
    >
      <div
        v-for="(col, colIdx) in skeletonColumns"
        :key="`skel-col-${colIdx}`"
        class="tt-gal-masonry-col"
      >
        <div
          v-for="entry in col"
          :key="`skel-${entry.index}`"
          class="tt-gal-skeleton"
          data-test="gallery-skeleton-card"
        >
          <div class="tt-gal-stage" :class="ratioClass(entry.item)">
            <div class="tt-gal-skeleton-shimmer" aria-hidden="true" />
            <div class="tt-gal-skeleton-top" aria-hidden="true">
              <span class="tt-gal-skeleton-pill" style="width: 68px" />
              <span class="tt-gal-skeleton-pill" style="width: 34px" />
            </div>
            <div class="tt-gal-skeleton-bottom" aria-hidden="true">
              <span class="tt-gal-skeleton-line" style="width: 74%" />
              <span class="tt-gal-skeleton-line" style="width: 42%; height: 9px; opacity: 0.7" />
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- Error State -->
    <div v-else-if="loadError && !items.length" class="tt-gal-empty" role="alert">
      <h3>{{ t('gallery.loadError') }}</h3>
      <button type="button" class="tt-gal-btn is-primary" @click="loadItems(true)">
        {{ t('gallery.retry') }}
      </button>
    </div>

    <!-- Empty State -->
    <div v-else-if="!items.length" class="tt-gal-empty" data-test="gallery-empty">
      <h3>
        {{ activeChannel === 'mine' ? t('gallery.empty.mineTitle') : t('gallery.empty.title') }}
      </h3>
      <p>
        {{ activeChannel === 'mine' ? t('gallery.empty.mineDesc') : t('gallery.empty.desc') }}
      </p>
      <div class="mt-2 flex flex-wrap justify-center gap-2.5">
        <button
          v-if="hasActiveFilters"
          type="button"
          class="tt-gal-btn is-primary"
          @click="resetFilters"
        >
          {{ t('gallery.empty.resetBtn') }}
        </button>
        <router-link
          v-if="activeChannel === 'mine'"
          to="/video-studio"
          class="tt-gal-btn is-primary no-underline"
        >
          {{ t('gallery.empty.goStudioBtn') }}
        </router-link>
      </div>
    </div>

    <!-- Stable Multi-Column Progressive Masonry (Zero reshuffle on append, 1.2s hover muted preview) -->
    <section v-else class="tt-gal-masonry" data-test="gallery-grid" :aria-label="t('gallery.title')">
      <div
        v-for="(col, colIdx) in masonryColumns"
        :key="`col-${colIdx}`"
        class="tt-gal-masonry-col"
        :data-col="colIdx"
      >
        <button
          v-for="entry in col"
          :key="entry.item.public_id"
          type="button"
          :data-test="`gallery-card-${entry.item.public_id}`"
          :aria-label="t('gallery.card.openDetail', { title: entry.item.title })"
          class="tt-gal-card"
          :class="{ 'is-previewing': previewingId === entry.item.public_id }"
          @mouseenter="onCardHoverStart(entry.item.public_id)"
          @mouseleave="onCardHoverEnd(entry.item.public_id)"
          @click="openDetail(entry.item)"
        >
          <div class="tt-gal-stage" :class="ratioClass(entry.item.ratio)">
            <GalleryMediaTile
              :poster-src="entry.item.poster_url || entry.item.media_url"
              :video-src="entry.item.media_type === 'video' ? entry.item.media_url : ''"
              :alt="entry.item.title"
              :eager="entry.index < 6"
              :hovered="hoveredId === entry.item.public_id"
              :disabled="Boolean(activeItem)"
              :preview-label="t('gallery.card.previewing')"
              @preview-state="onTilePreviewState(entry.item.public_id, $event)"
            />
            <div class="tt-gal-scrim" aria-hidden="true"></div>

            <!-- Top Micro Pills -->
            <div class="tt-gal-card-top">
              <span
                v-if="activeChannel === 'mine'"
                class="tt-gal-badge"
                :class="`is-status-${entry.item.status}`"
              >
                {{ t(`gallery.status.${entry.item.status}`) }}
              </span>
              <span v-else-if="entry.item.model" class="tt-gal-badge">
                {{ entry.item.model }}
              </span>
              <span v-else class="tt-gal-badge">
                {{ t(`gallery.channels.${entry.item.channel}`) }}
              </span>

              <span
                v-if="entry.item.media_type === 'video' && formatGalleryDuration(entry.item.duration_ms)"
                class="tt-gal-badge is-duration"
              >
                {{ formatGalleryDuration(entry.item.duration_ms) }}
              </span>
            </div>

            <!-- Clean Centered Play Ring (Video Only, Fades Away During Hover Preview) -->
            <span
              v-if="entry.item.media_type === 'video'"
              class="tt-gal-play-ring"
              aria-hidden="true"
            >
              <Icon name="play" size="md" class="translate-x-[1px]" />
            </span>

            <!-- Bottom Editorial Caption -->
            <div class="tt-gal-card-bottom">
              <h2 class="tt-gal-card-title">{{ entry.item.title }}</h2>
              <div class="tt-gal-card-meta">
                <span class="tt-gal-card-author">{{ entry.item.author_name }}</span>
                <span class="tt-gal-card-likes">
                  <svg
                    width="12"
                    height="12"
                    viewBox="0 0 24 24"
                    :fill="entry.item.liked ? '#fb7185' : 'none'"
                    :stroke="entry.item.liked ? '#fb7185' : 'currentColor'"
                    stroke-width="2"
                    aria-hidden="true"
                  >
                    <path d="M20.84 4.61a5.5 5.5 0 0 0-7.78 0L12 5.67l-1.06-1.06a5.5 5.5 0 0 0-7.78 7.78l1.06 1.06L12 21.23l7.78-7.78 1.06-1.06a5.5 5.5 0 0 0 0-7.78z" />
                  </svg>
                  <span>{{ entry.item.like_count }}</span>
                </span>
              </div>
            </div>
          </div>
        </button>
      </div>
    </section>

    <!-- Infinite Scroll Auto-Load Sentinel + Append Skeletons / Fallback Button -->
    <div
      v-if="items.length && (hasMore || loadingMore || loadMoreError)"
      ref="sentinelRef"
      class="tt-gal-sentinel"
      data-test="gallery-sentinel"
      aria-live="polite"
    >
      <div v-if="loadingMore" class="tt-gal-loading-more">
        <span class="tt-gal-spinner" aria-hidden="true" />
        <span>{{ t('gallery.loadingMore') }}</span>
      </div>
      <button
        v-else-if="loadMoreError"
        type="button"
        data-test="gallery-load-more-retry"
        class="tt-gal-btn"
        @click="loadItems(false)"
      >
        {{ t('gallery.retry') }}
      </button>
      <button
        v-else-if="hasMore"
        type="button"
        data-test="gallery-load-more"
        class="tt-gal-btn"
        @click="loadItems(false)"
      >
        {{ t('gallery.loadMore') }}
      </button>
    </div>

    <!-- On-Demand Cinema Detail Modal -->
    <GalleryDetailModal
      :item="activeItem"
      @close="closeDetail"
      @updated="handleItemUpdated"
      @withdrawn="handleItemWithdrawn"
      @hidden="handleItemHidden"
    />
  </div>
</template>

<script setup lang="ts">
import './gallery.css'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import Icon from '@/components/icons/Icon.vue'
import { useAuthStore } from '@/stores/auth'
import GalleryDetailModal from './GalleryDetailModal.vue'
import GalleryMediaTile, { stopAllGalleryHoverPreviews } from './GalleryMediaTile.vue'
import {
  ensureGalleryMediaPreconnect,
  ratioHeightWeight,
  useStableMasonry,
} from './useStableMasonry'
import {
  formatGalleryDuration,
  GALLERY_CHANNELS,
  GALLERY_PRESET_TAGS,
  GALLERY_RATIOS,
  galleryAPI,
  type GalleryFilterChannel,
  type GalleryItem,
  type GallerySort,
} from '@/api/gallery'

const PAGE_SIZE = 16
const SKELETON_RATIOS = ref<readonly string[]>([
  '16:9',
  '9:16',
  '3:4',
  '16:9',
  '9:16',
  '16:9',
  '9:16',
  '3:4',
  '16:9',
  '9:16',
  '16:9',
  '3:4',
])

const publicChannelTabs: ReadonlyArray<{ id: Exclude<GalleryFilterChannel, 'mine' | 'all'>; labelKey: string }> = [
  { id: 'featured', labelKey: 'gallery.channels.featured' },
  ...GALLERY_CHANNELS,
]

const sortOptions: ReadonlyArray<{ id: GallerySort; labelKey: string }> = [
  { id: 'featured', labelKey: 'gallery.filters.sortFeatured' },
  { id: 'latest', labelKey: 'gallery.filters.sortLatest' },
  { id: 'popular', labelKey: 'gallery.filters.sortPopular' },
]

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()

const activeChannel = ref<GalleryFilterChannel>('featured')
const activeTag = ref('')
const activeRatio = ref('')
const activeSort = ref<GallerySort>('featured')
const searchDraft = ref('')
const searchQuery = ref('')

const items = ref<GalleryItem[]>([])
const total = ref(0)
const hasMore = ref(false)
const loading = ref(true)
const loadingMore = ref(false)
const loadError = ref(false)
const loadMoreError = ref(false)
const activeItem = ref<GalleryItem | null>(null)
const hoveredId = ref<string | null>(null)
const previewingId = ref<string | null>(null)
const sentinelRef = ref<HTMLElement | null>(null)

const { columns: masonryColumns } = useStableMasonry(items, {
  getWeight: (item) => ratioHeightWeight(item.ratio, false),
})

const { columns: skeletonColumns } = useStableMasonry(SKELETON_RATIOS, {
  getWeight: (ratio) => ratioHeightWeight(ratio, false),
})

let listAbort: AbortController | null = null
let deepLinkAbort: AbortController | null = null
let sentinelObserver: IntersectionObserver | null = null
let searchDebounce: ReturnType<typeof setTimeout> | undefined

function onCardHoverStart(publicId: string) {
  if (activeItem.value) return
  hoveredId.value = publicId
}

function onCardHoverEnd(publicId: string) {
  if (hoveredId.value === publicId) {
    hoveredId.value = null
  }
}

function onTilePreviewState(publicId: string, playing: boolean) {
  if (playing) {
    previewingId.value = publicId
  } else if (previewingId.value === publicId) {
    previewingId.value = null
  }
}

function bindSentinelObserver() {
  sentinelObserver?.disconnect()
  sentinelObserver = null
  if (typeof IntersectionObserver === 'undefined' || !sentinelRef.value) return
  sentinelObserver = new IntersectionObserver(
    (entries) => {
      if (
        entries.some((e) => e.isIntersecting) &&
        hasMore.value &&
        !loading.value &&
        !loadingMore.value &&
        !loadMoreError.value
      ) {
        void loadItems(false)
      }
    },
    { rootMargin: '320px 0px', threshold: 0.01 },
  )
  sentinelObserver.observe(sentinelRef.value)
}

watch(sentinelRef, () => {
  bindSentinelObserver()
})

const hasActiveFilters = computed(
  () =>
    activeChannel.value !== 'featured' ||
    activeTag.value !== '' ||
    activeRatio.value !== '' ||
    searchQuery.value !== ''
)

function ratioClass(ratio?: string): string {
  switch (ratio) {
    case '9:16':
      return 'ratio-9-16'
    case '16:9':
      return 'ratio-16-9'
    case '3:4':
      return 'ratio-3-4'
    case '4:3':
      return 'ratio-4-3'
    case '1:1':
      return 'ratio-1-1'
    default:
      return 'ratio-3-4'
  }
}

function selectChannel(ch: GalleryFilterChannel) {
  if (activeChannel.value === ch) return
  activeChannel.value = ch
}

function commitSearch() {
  if (searchDebounce) clearTimeout(searchDebounce)
  searchQuery.value = searchDraft.value.trim()
}

function clearSearch() {
  searchDraft.value = ''
  commitSearch()
}

function resetFilters() {
  activeChannel.value = 'featured'
  activeTag.value = ''
  activeRatio.value = ''
  activeSort.value = 'featured'
  searchDraft.value = ''
  searchQuery.value = ''
}

watch(searchDraft, val => {
  if (searchDebounce) clearTimeout(searchDebounce)
  searchDebounce = setTimeout(() => {
    searchQuery.value = val.trim()
  }, 260)
})

async function loadItems(reset: boolean) {
  if (!reset && loadingMore.value) return
  listAbort?.abort()
  listAbort = new AbortController()
  const offset = reset ? 0 : items.value.length

  if (reset) {
    stopAllGalleryHoverPreviews()
    hoveredId.value = null
    previewingId.value = null
    items.value = []
    hasMore.value = false
    loading.value = true
    loadError.value = false
    loadMoreError.value = false
  } else {
    loadingMore.value = true
    loadMoreError.value = false
  }

  try {
    const params = {
      tag: activeTag.value || undefined,
      ratio: activeRatio.value || undefined,
      q: searchQuery.value || undefined,
      sort: activeChannel.value === 'mine' ? 'latest' as GallerySort : activeSort.value,
      limit: PAGE_SIZE,
      offset,
    }
    const page =
      activeChannel.value === 'mine'
        ? await galleryAPI.listMyItems(params, listAbort.signal)
        : await galleryAPI.listItems(
            {
              ...params,
              channel: activeChannel.value,
            },
            listAbort.signal
          )

    const incomingRaw = page.items ?? []
    if (incomingRaw[0]) {
      ensureGalleryMediaPreconnect(incomingRaw[0].poster_url || incomingRaw[0].media_url)
    }

    if (reset) {
      items.value = incomingRaw
    } else {
      const seen = new Set(items.value.map(i => i.public_id))
      const incoming = incomingRaw.filter(i => !seen.has(i.public_id))
      items.value = [...items.value, ...incoming]
    }
    total.value = page.total ?? items.value.length
    hasMore.value = Boolean(page.has_more)
  } catch (err) {
    if ((err as { name?: string })?.name === 'CanceledError') return
    if (reset) {
      loadError.value = true
    } else {
      loadMoreError.value = true
    }
  } finally {
    loading.value = false
    loadingMore.value = false
  }
}

watch(
  [activeChannel, activeTag, activeRatio, activeSort, searchQuery],
  () => {
    void loadItems(true)
  }
)

watch(
  () => authStore.isAuthenticated,
  authed => {
    if (!authed && activeChannel.value === 'mine') {
      activeChannel.value = 'featured'
    }
  }
)

function openDetail(item: GalleryItem) {
  stopAllGalleryHoverPreviews()
  hoveredId.value = null
  previewingId.value = null
  activeItem.value = item
  if (route.query.item !== item.public_id) {
    void router.replace({ query: { ...route.query, item: item.public_id } })
  }
}

function closeDetail() {
  activeItem.value = null
  if (route.query.item) {
    const next = { ...route.query }
    delete next.item
    void router.replace({ query: next })
  }
}

function handleItemUpdated(updated: GalleryItem) {
  if (activeItem.value?.public_id === updated.public_id) {
    activeItem.value = updated
  }
  const idx = items.value.findIndex(i => i.public_id === updated.public_id)
  if (idx >= 0) {
    items.value.splice(idx, 1, updated)
  }
}

function handleItemWithdrawn(publicId: string) {
  if (activeChannel.value === 'mine') {
    const idx = items.value.findIndex(i => i.public_id === publicId)
    if (idx >= 0) {
      items.value.splice(idx, 1, { ...items.value[idx], status: 'withdrawn' })
    }
  } else {
    items.value = items.value.filter(i => i.public_id !== publicId)
    total.value = Math.max(0, total.value - 1)
  }
  closeDetail()
}

function handleItemHidden(publicId: string) {
  items.value = items.value.filter(i => i.public_id !== publicId)
  total.value = Math.max(0, total.value - 1)
  closeDetail()
}

async function openDeepLinkItem(publicId: string) {
  const id = publicId.trim()
  if (!id) return
  if (activeItem.value?.public_id === id) return
  const existing = items.value.find(i => i.public_id === id)
  if (existing) {
    activeItem.value = existing
    return
  }
  deepLinkAbort?.abort()
  deepLinkAbort = new AbortController()
  try {
    activeItem.value = await galleryAPI.getItem(id, deepLinkAbort.signal)
  } catch {
    // Ignore missing or withdrawn deep link target
  }
}

watch(
  () => route.query.item,
  val => {
    if (typeof val === 'string' && val.trim()) {
      void openDeepLinkItem(val)
    }
  }
)

onMounted(async () => {
  await loadItems(true)
  if (typeof route.query.item === 'string' && route.query.item.trim()) {
    await openDeepLinkItem(route.query.item)
  }
})

onBeforeUnmount(() => {
  listAbort?.abort()
  deepLinkAbort?.abort()
  sentinelObserver?.disconnect()
  sentinelObserver = null
  stopAllGalleryHoverPreviews()
  if (searchDebounce) clearTimeout(searchDebounce)
})
</script>
