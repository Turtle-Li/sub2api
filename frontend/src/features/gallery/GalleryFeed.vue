<template>
  <div class="tt-gallery-page" data-test="gallery-page">
    <!-- Compact 2-Track Unified Gallery Toolbar -->
    <header class="tt-gal-header" :aria-label="t('gallery.title')">
      <!-- Row 1: Compact Identity + Level 1 Channel Tabs | Global Search -->
      <div class="tt-gal-primary-row">
        <div class="tt-gal-brand-nav">
          <div class="tt-gal-title-row">
            <h1 class="tt-gal-title">{{ t('gallery.title') }}</h1>
            <span
              v-if="(!loading || items.length) && (activeChannel === 'mine' || total >= 50)"
              class="tt-gal-count-pill"
            >
              {{ t('gallery.filters.totalCount', { count: total }) }}
            </span>
          </div>

          <span class="tt-gal-brand-divider" aria-hidden="true"></span>

          <nav
            ref="channelBarRef"
            class="tt-gal-channel-bar"
            :class="channelFadeClass"
            role="tablist"
            :aria-label="t('gallery.title')"
            @scroll="syncHeaderStripFades"
          >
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
        </div>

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
      </div>

      <!-- Row 2: Level 2 Topic Tag Chips | Ratio Selector & Sort Controls -->
      <div class="tt-gal-secondary-row">
        <div
          ref="tagStripRef"
          class="tt-gal-tag-strip"
          :class="tagFadeClass"
          role="group"
          :aria-label="t('gallery.tags.all')"
          @scroll="syncHeaderStripFades"
        >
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

        <div
          v-if="activeChannel !== 'mine'"
          class="tt-gal-filter-tools"
        >
          <div
            class="tt-gal-sort-group"
            role="group"
            :aria-label="t('gallery.filters.sortLabel')"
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
    </header>

    <!-- Measured Masonry Stage Container (shared width across skeleton & live adaptive grid) -->
    <div ref="masonryHostRef" class="tt-gal-masonry-host">
      <!-- Initial / Filter-Switch Isomorphic Adaptive Skeleton State (Exact widescreen spans & zero CLS) -->
      <div
        v-if="loading && !items.length"
        class="tt-gal-masonry-adaptive"
        :style="{ height: `${skeletonLayout.totalHeight}px` }"
        data-test="gallery-skeleton"
        aria-busy="true"
        aria-label="Loading gallery"
      >
        <div
          v-for="slot in skeletonLayout.placements"
          :key="`skel-${slot.index}`"
          class="tt-gal-masonry-slot"
          :data-row="slot.row"
          :data-col="slot.col"
          :data-col-span="slot.colSpan"
          :data-justified="slot.rowJustified ? '1' : '0'"
          :style="slotStyle(slot)"
        >
          <div class="tt-gal-skeleton is-adaptive" data-test="gallery-skeleton-card">
            <div class="tt-gal-stage is-fill">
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

      <!-- Zero-Gap Justified Row Gallery (Edge-to-edge uniform-height rows, widescreen cinema plates, 0px pagination drift) -->
      <section
        v-else
        class="tt-gal-masonry-adaptive"
        :style="{ height: `${masonryLayout.totalHeight}px` }"
        data-test="gallery-grid"
        :aria-label="t('gallery.title')"
      >
        <div
          v-for="slot in masonryLayout.placements"
          :key="slot.item.public_id"
          class="tt-gal-masonry-slot"
          :data-row="slot.row"
          :data-col="slot.col"
          :data-col-span="slot.colSpan"
          :data-justified="slot.rowJustified ? '1' : '0'"
          :style="slotStyle(slot)"
        >
          <button
            type="button"
            :data-test="`gallery-card-${slot.item.public_id}`"
            :aria-label="t('gallery.card.openDetail', { title: slot.item.title })"
            class="tt-gal-card is-adaptive"
            :class="{
              'is-wide': slot.isWide,
              'is-hero': slot.isHero,
              'is-compact': slot.isCompact,
              'is-previewing': previewingId === slot.item.public_id,
            }"
            @mouseenter="onCardHoverStart(slot.item.public_id)"
            @mouseleave="onCardHoverEnd(slot.item.public_id)"
            @click="openDetail(slot.item)"
          >
            <div class="tt-gal-stage is-fill">
              <div
                v-if="!slot.item.poster_url && !slot.item.media_url && (slot.item.status === 'processing' || slot.item.status === 'failed')"
                class="tt-gal-stage-state"
                :class="`is-${slot.item.status}`"
                :data-test="`gallery-card-state-${slot.item.status}`"
              >
                <span v-if="slot.item.status === 'processing'" class="tt-gal-spinner" aria-hidden="true" />
                <Icon v-else name="exclamationCircle" size="md" aria-hidden="true" />
                <p class="tt-gal-stage-state-copy">
                  {{ slot.item.status === 'processing' ? t('gallery.card.processingHint') : (slot.item.publish_error || t('gallery.card.failedHint')) }}
                </p>
              </div>
              <GalleryMediaTile
                v-else
                :poster-src="slot.item.poster_url || slot.item.media_url"
                :video-src="slot.item.media_type === 'video' ? slot.item.media_url : ''"
                :alt="slot.item.title"
                :eager="slot.index < 16"
                :priority="slot.index < 8 ? 'high' : 'auto'"
                :hovered="hoveredId === slot.item.public_id"
                :disabled="Boolean(activeItem)"
                :preview-label="t('gallery.card.previewing')"
                @preview-state="onTilePreviewState(slot.item.public_id, $event)"
              />
              <div class="tt-gal-scrim" aria-hidden="true"></div>

              <!-- Top Micro Pills -->
              <div class="tt-gal-card-top">
                <span
                  v-if="activeChannel === 'mine'"
                  class="tt-gal-badge"
                  :class="`is-status-${slot.item.status}`"
                >
                  {{ t(`gallery.status.${slot.item.status}`) }}
                </span>
                <span v-else-if="slot.item.model" class="tt-gal-badge">
                  {{ slot.item.model }}
                </span>
                <span v-else class="tt-gal-badge">
                  {{ t(`gallery.channels.${slot.item.channel}`) }}
                </span>

                <span
                  v-if="slot.item.media_type === 'video' && formatGalleryDuration(slot.item.duration_ms)"
                  class="tt-gal-badge is-duration"
                >
                  {{ formatGalleryDuration(slot.item.duration_ms) }}
                </span>
              </div>

              <!-- Clean Centered Play Ring (Video Only, Fades Away During Hover Preview) -->
              <span
                v-if="slot.item.media_type === 'video' && Boolean(slot.item.media_url)"
                class="tt-gal-play-ring"
                aria-hidden="true"
              >
                <Icon name="play" size="md" class="translate-x-[1px]" />
              </span>

              <!-- Bottom Editorial Caption -->
              <div class="tt-gal-card-bottom">
                <h2 class="tt-gal-card-title">{{ slot.item.title }}</h2>
                <p v-if="slot.isWide && slot.item.subtitle" class="tt-gal-card-subtitle">
                  {{ slot.item.subtitle }}
                </p>
                <div class="tt-gal-card-meta">
                  <span class="tt-gal-card-author">{{ slot.item.author_name }}</span>
                  <span class="tt-gal-card-likes">
                    <svg
                      width="12"
                      height="12"
                      viewBox="0 0 24 24"
                      :fill="slot.item.liked ? '#fb7185' : 'none'"
                      :stroke="slot.item.liked ? '#fb7185' : 'currentColor'"
                      stroke-width="2"
                      aria-hidden="true"
                    >
                      <path d="M20.84 4.61a5.5 5.5 0 0 0-7.78 0L12 5.67l-1.06-1.06a5.5 5.5 0 0 0-7.78 7.78l1.06 1.06L12 21.23l7.78-7.78 1.06-1.06a5.5 5.5 0 0 0 0-7.78z" />
                    </svg>
                    <span>{{ slot.item.like_count }}</span>
                  </span>
                </div>
              </div>
            </div>
          </button>
        </div>
      </section>
    </div>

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
      :initial-time="activeInitialTime"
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
import GalleryMediaTile, {
  captureGalleryHoverPreviewTime,
  stopAllGalleryHoverPreviews,
} from './GalleryMediaTile.vue'
import {
  ensureGalleryMediaPreconnect,
  useJustifiedGallery,
  type AdaptiveMasonryPlacement,
} from './useStableMasonry'
import {
  formatGalleryDuration,
  GALLERY_CHANNELS,
  GALLERY_PRESET_TAGS,
  galleryAPI,
  type GalleryFilterChannel,
  type GalleryItem,
  type GallerySort,
} from '@/api/gallery'

const PAGE_SIZE = 16
const SKELETON_RATIOS = ref<readonly string[]>([
  '16:9',
  '9:16',
  '9:16',
  '16:9',
  '16:9',
  '9:16',
  '9:16',
  '16:9',
  '3:4',
  '16:9',
  '9:16',
  '3:4',
])

const publicChannelTabs: ReadonlyArray<{ id: Exclude<GalleryFilterChannel, 'mine' | 'featured'>; labelKey: string }> = [
  { id: 'all', labelKey: 'gallery.channels.all' },
  ...GALLERY_CHANNELS,
]

const sortOptions: ReadonlyArray<{ id: GallerySort; labelKey: string }> = [
  { id: 'recommended', labelKey: 'gallery.filters.sortRecommended' },
  { id: 'popular', labelKey: 'gallery.filters.sortPopular' },
  { id: 'latest', labelKey: 'gallery.filters.sortLatest' },
]

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()

function resolveInitialChannel(): GalleryFilterChannel {
  const raw = Array.isArray(route.query.channel) ? route.query.channel[0] : route.query.channel
  const value = typeof raw === 'string' ? raw.trim() : ''
  if (value === 'mine' && authStore.isAuthenticated) return 'mine'
  if (value === 'all' || value === 'featured') return 'all'
  if (GALLERY_CHANNELS.some(c => c.id === value)) {
    return value as GalleryFilterChannel
  }
  return 'all'
}

const activeChannel = ref<GalleryFilterChannel>(resolveInitialChannel())
const activeTag = ref('')
const activeSort = ref<GallerySort>('recommended')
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
const activeInitialTime = ref(0)
const hoveredId = ref<string | null>(null)
const previewingId = ref<string | null>(null)
const sentinelRef = ref<HTMLElement | null>(null)
const masonryHostRef = ref<HTMLElement | null>(null)
const channelBarRef = ref<HTMLElement | null>(null)
const tagStripRef = ref<HTMLElement | null>(null)

type StripFadeState = 'none' | 'left' | 'right' | 'both'
const channelFade = ref<StripFadeState>('none')
const tagFade = ref<StripFadeState>('none')

const channelFadeClass = computed(() =>
  channelFade.value === 'none' ? '' : `is-fade-${channelFade.value}`
)
const tagFadeClass = computed(() =>
  tagFade.value === 'none' ? '' : `is-fade-${tagFade.value}`
)

function computeStripFade(el: HTMLElement | null): StripFadeState {
  if (!el) return 'none'
  const maxScroll = el.scrollWidth - el.clientWidth
  if (maxScroll <= 2) return 'none'
  const hasLeft = el.scrollLeft > 2
  const hasRight = el.scrollLeft < maxScroll - 2
  if (hasLeft && hasRight) return 'both'
  if (hasRight) return 'right'
  if (hasLeft) return 'left'
  return 'none'
}

function syncHeaderStripFades() {
  channelFade.value = computeStripFade(channelBarRef.value)
  tagFade.value = computeStripFade(tagStripRef.value)
}

function isHeroGalleryItem(item: GalleryItem, index: number): boolean {
  if (index !== 0) return false
  return Boolean(
    item.is_featured ||
      item.source_type === 'official' ||
      item.like_count >= 5 ||
      (item.duration_ms && item.duration_ms >= 15_000),
  )
}

const { layout: masonryLayout } = useJustifiedGallery(items, masonryHostRef, {
  getRatio: (item) => item.ratio,
  isHeroCandidate: isHeroGalleryItem,
})

const { layout: skeletonLayout } = useJustifiedGallery(SKELETON_RATIOS, masonryHostRef, {
  getRatio: (ratio) => ratio,
  isHeroCandidate: (_ratio, index) => index === 0,
})

function slotStyle<T>(slot: AdaptiveMasonryPlacement<T>) {
  return {
    width: `${slot.width}px`,
    height: `${slot.height}px`,
    transform: `translate3d(${slot.x}px, ${slot.y}px, 0)`,
  }
}

let listAbort: AbortController | null = null
let pollAbort: AbortController | null = null
let deepLinkAbort: AbortController | null = null
let sentinelObserver: IntersectionObserver | null = null
let headerStripResizeObserver: ResizeObserver | null = null
let searchDebounce: ReturnType<typeof setTimeout> | undefined
let minePollTimer: ReturnType<typeof setTimeout> | undefined

const PROCESSING_POLL_MS = 4000

function stopMineProcessingPoll() {
  if (minePollTimer !== undefined) {
    clearTimeout(minePollTimer)
    minePollTimer = undefined
  }
  pollAbort?.abort()
  pollAbort = null
}

function scheduleMineProcessingPoll() {
  stopMineProcessingPoll()
  if (activeChannel.value !== 'mine' || !authStore.isAuthenticated) return
  const hasProcessing = items.value.some(item => item.status === 'processing')
  if (!hasProcessing) return
  minePollTimer = setTimeout(() => {
    minePollTimer = undefined
    void pollMineProcessingItems()
  }, PROCESSING_POLL_MS)
}

async function pollMineProcessingItems() {
  if (activeChannel.value !== 'mine' || !authStore.isAuthenticated) return
  pollAbort?.abort()
  pollAbort = new AbortController()
  try {
    const page = await galleryAPI.listMyItems(
      {
        tag: activeTag.value || undefined,
        q: searchQuery.value || undefined,
        sort: 'latest',
        limit: Math.max(PAGE_SIZE, items.value.length),
        offset: 0,
      },
      pollAbort.signal,
    )
    if (activeChannel.value !== 'mine') return
    const freshById = new Map<string, GalleryItem>()
    for (const item of page.items ?? []) {
      freshById.set(item.public_id, item)
    }
    items.value = items.value.map(existing => freshById.get(existing.public_id) ?? existing)
    if (activeItem.value) {
      const updatedActive = freshById.get(activeItem.value.public_id)
      if (updatedActive) {
        activeItem.value = updatedActive
      }
    }
  } catch {
    // Silent background poll; keep existing state untouched.
  } finally {
    scheduleMineProcessingPoll()
  }
}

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
    activeChannel.value !== 'all' ||
    activeTag.value !== '' ||
    searchQuery.value !== ''
)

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
  activeChannel.value = 'all'
  activeTag.value = ''
  activeSort.value = 'recommended'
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
    scheduleMineProcessingPoll()
  }
}

watch(
  [activeChannel, activeTag, activeSort, searchQuery],
  () => {
    void loadItems(true)
  }
)

watch(
  () => authStore.isAuthenticated,
  authed => {
    if (!authed && activeChannel.value === 'mine') {
      activeChannel.value = 'all'
    }
  }
)

const VIEW_RECORDED_STORAGE_KEY = 'ttapi:gallery:viewed-session:v1'
const viewedInMemory = new Set<string>()

function trackGalleryViewOnce(item: GalleryItem) {
  if (!item?.public_id || item.status !== 'published') return
  const id = item.public_id
  if (viewedInMemory.has(id)) return
  try {
    const raw = typeof sessionStorage !== 'undefined' ? sessionStorage.getItem(VIEW_RECORDED_STORAGE_KEY) : null
    const list: string[] = raw ? JSON.parse(raw) : []
    if (Array.isArray(list) && list.includes(id)) {
      viewedInMemory.add(id)
      return
    }
    viewedInMemory.add(id)
    if (typeof sessionStorage !== 'undefined') {
      const next = Array.isArray(list) ? [...list.slice(-199), id] : [id]
      sessionStorage.setItem(VIEW_RECORDED_STORAGE_KEY, JSON.stringify(next))
    }
  } catch {
    viewedInMemory.add(id)
  }
  void galleryAPI.recordView(id)
}

function openDetail(item: GalleryItem) {
  const resumedAt = item.media_type === 'video' ? captureGalleryHoverPreviewTime(item.media_url) : 0
  stopAllGalleryHoverPreviews()
  hoveredId.value = null
  previewingId.value = null
  activeInitialTime.value = resumedAt
  activeItem.value = item
  trackGalleryViewOnce(item)
  if (route.query.item !== item.public_id) {
    void router.replace({ query: { ...route.query, item: item.public_id } })
  }
}

function closeDetail() {
  activeItem.value = null
  activeInitialTime.value = 0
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
  activeInitialTime.value = 0
  const existing = items.value.find(i => i.public_id === id)
  if (existing) {
    activeItem.value = existing
    trackGalleryViewOnce(existing)
    return
  }
  deepLinkAbort?.abort()
  deepLinkAbort = new AbortController()
  try {
    const fetched = await galleryAPI.getItem(id, deepLinkAbort.signal)
    activeItem.value = fetched
    trackGalleryViewOnce(fetched)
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

watch(
  () => route.query.channel,
  val => {
    const next = typeof val === 'string' ? val.trim() : ''
    if (next === 'mine' && authStore.isAuthenticated && activeChannel.value !== 'mine') {
      activeChannel.value = 'mine'
    } else if (next === 'all' || next === 'featured') {
      if (activeChannel.value !== 'all') activeChannel.value = 'all'
    } else if (GALLERY_CHANNELS.some(c => c.id === next) && activeChannel.value !== next) {
      activeChannel.value = next as GalleryFilterChannel
    }
  },
)

onMounted(async () => {
  syncHeaderStripFades()
  if (typeof ResizeObserver !== 'undefined') {
    headerStripResizeObserver = new ResizeObserver(() => {
      syncHeaderStripFades()
    })
    if (channelBarRef.value) headerStripResizeObserver.observe(channelBarRef.value)
    if (tagStripRef.value) headerStripResizeObserver.observe(tagStripRef.value)
  }
  await loadItems(true)
  if (typeof route.query.item === 'string' && route.query.item.trim()) {
    await openDeepLinkItem(route.query.item)
  }
})

onBeforeUnmount(() => {
  stopMineProcessingPoll()
  listAbort?.abort()
  deepLinkAbort?.abort()
  sentinelObserver?.disconnect()
  sentinelObserver = null
  headerStripResizeObserver?.disconnect()
  headerStripResizeObserver = null
  stopAllGalleryHoverPreviews()
  if (searchDebounce) clearTimeout(searchDebounce)
})
</script>
