<template>
  <component
    :is="embedded ? 'div' : 'section'"
    :id="embedded ? undefined : 'case-library'"
    :class="embedded ? 'mt-12 border-t border-white/[0.08] pt-10' : 'tt-section scroll-mt-20'"
    data-test="home-case-library"
  >
    <div :class="embedded ? '' : 'tt-container'">
      <!-- Header & Category Filter Strip -->
      <div class="flex flex-col gap-5 lg:flex-row lg:items-end lg:justify-between">
        <div class="max-w-2xl">
          <p class="tt-eyebrow">{{ t('home.ttai.caseLibrary.eyebrow') }}</p>
          <h3 v-if="embedded" class="mt-2 text-[22px] font-bold tracking-[-0.025em] text-[var(--tt-ink)] sm:text-[26px]">
            {{ t('home.ttai.caseLibrary.title') }}
          </h3>
          <h2 v-else class="tt-h2 mt-3">{{ t('home.ttai.caseLibrary.title') }}</h2>
          <p class="mt-2 text-[13.5px] leading-relaxed text-[var(--tt-ink-muted)] sm:text-[14px]">
            {{ t('home.ttai.caseLibrary.desc') }}
          </p>
        </div>

        <div
          class="inline-flex flex-wrap items-center gap-1.5 rounded-2xl border border-[var(--tt-glass-border)] bg-[var(--tt-surface-subtle)] p-1.5"
          role="tablist"
          :aria-label="t('home.ttai.caseLibrary.filterAria')"
        >
          <button
            v-for="cat in HOME_CASE_CATEGORIES"
            :key="cat.id"
            type="button"
            role="tab"
            :aria-selected="activeCategory === cat.id"
            :data-test="`case-library-tab-${cat.id}`"
            class="tt-case-tab inline-flex items-center rounded-xl px-3.5 py-1.5 text-[12.5px] font-medium transition-all"
            :class="{ 'is-active': activeCategory === cat.id }"
            @click="selectCategory(cat.id)"
          >
            <span>{{ t(cat.labelKey) }}</span>
          </button>
        </div>
      </div>

      <!-- Stable Multi-Column Progressive Masonry (Zero <video> on initial load; 1.2s hover muted preview) -->
      <div class="tt-case-masonry mt-7" data-test="case-library-grid">
        <div
          v-for="(col, colIdx) in masonryColumns"
          :key="`home-col-${colIdx}`"
          class="tt-case-masonry-col"
        >
          <button
            v-for="entry in col"
            :key="entry.item.id"
            type="button"
            :data-test="`case-library-card-${entry.item.id}`"
            :aria-label="`${localize(entry.item.titleZh, entry.item.titleEn)} (${entry.item.durationSec}s)`"
            class="tt-case-card group"
            :class="[
              entry.item.ratio === '9:16' ? 'is-portrait' : 'is-landscape',
              { 'is-previewing': previewingId === entry.item.id },
            ]"
            @mouseenter="onCardHoverStart(entry.item.id)"
            @mouseleave="onCardHoverEnd(entry.item.id)"
            @click="openCaseModal(entry.item)"
          >
            <GalleryMediaTile
              :poster-src="entry.item.poster"
              :video-src="entry.item.videoUrl"
              :alt="localize(entry.item.titleZh, entry.item.titleEn)"
              :eager="entry.index < 4"
              :hovered="hoveredId === entry.item.id"
              :disabled="Boolean(activeItem)"
              :preview-label="t('home.ttai.caseLibrary.previewing')"
              @preview-state="onTilePreviewState(entry.item.id, $event)"
            />
            <div class="tt-case-scrim" aria-hidden="true"></div>

            <!-- Top Badges -->
            <div class="absolute inset-x-3 top-3 z-10 flex items-center justify-between gap-2">
              <span class="tt-case-model-pill" :class="`is-${entry.item.modelTone}`">
                <span class="tt-case-model-dot" aria-hidden="true"></span>
                <span>{{ entry.item.modelLabel }}</span>
              </span>
              <span class="rounded-full border border-white/15 bg-black/55 px-2 py-0.5 font-mono text-[10.5px] text-white/90 backdrop-blur-md tabular-nums">
                {{ entry.item.durationSec }}s · {{ entry.item.ratio }}
              </span>
            </div>

            <!-- Center Play Indicator (Fades smoothly while hover preview plays) -->
            <span class="tt-case-play-ring" aria-hidden="true">
              <Icon name="play" size="md" class="translate-x-[1px] text-white" />
            </span>

            <!-- Bottom Editorial Caption -->
            <div class="absolute inset-x-0 bottom-0 z-10 p-3.5 text-left">
              <div class="font-mono text-[10px] uppercase tracking-[0.06em] text-white/70">
                {{ localize(entry.item.trackZh, entry.item.trackEn) }}
              </div>
              <div class="mt-0.5 line-clamp-1 text-[14px] font-semibold tracking-tight text-white">
                {{ localize(entry.item.titleZh, entry.item.titleEn) }}
              </div>
              <div class="mt-0.5 line-clamp-1 text-[11.5px] text-white/75">
                {{ localize(entry.item.subtitleZh, entry.item.subtitleEn) }}
              </div>
            </div>
          </button>
        </div>
      </div>

      <!-- Enter Full Gallery CTA -->
      <div class="mt-8 flex items-center justify-center">
        <router-link
          to="/gallery"
          data-test="case-library-open-gallery"
          class="inline-flex items-center gap-2 rounded-full bg-white/95 px-6 py-2.5 text-[13.5px] font-semibold text-[#080a0f] shadow-[0_12px_32px_-12px_rgba(255,255,255,0.45)] transition-all hover:-translate-y-0.5 hover:bg-white"
        >
          <span>{{ t('home.ttai.caseLibrary.enterGallery') }}</span>
          <Icon name="arrowRight" size="xs" />
        </router-link>
      </div>
    </div>

    <!-- On-Demand Cinema Lightbox Modal (Loads single MP4 strictly after user click) -->
    <Teleport to="body">
      <div
        v-if="activeItem"
        data-test="case-library-modal"
        role="dialog"
        aria-modal="true"
        :aria-label="localize(activeItem.titleZh, activeItem.titleEn)"
        class="fixed inset-0 z-[100] flex items-center justify-center bg-black/82 p-3 backdrop-blur-md sm:p-6"
        @click.self="closeModal"
      >
        <div
          class="relative flex max-h-[92vh] w-full max-w-5xl flex-col overflow-hidden rounded-2xl border border-white/15 bg-[#0f1420] text-white shadow-[0_32px_90px_rgba(0,0,0,0.75)] lg:flex-row"
        >
          <!-- Close Button -->
          <button
            type="button"
            data-test="case-library-modal-close"
            :aria-label="t('home.ttai.caseLibrary.closeModal')"
            class="absolute right-3 top-3 z-30 inline-flex h-9 w-9 items-center justify-center rounded-full border border-white/15 bg-black/60 text-white/85 backdrop-blur-md transition-colors hover:bg-white/15 hover:text-white"
            @click="closeModal"
          >
            <Icon name="x" size="sm" />
          </button>

          <!-- Video Stage (Respects true 9:16 portrait or 16:9 landscape aspect ratio) -->
          <div class="relative flex flex-1 items-center justify-center overflow-hidden bg-[#060910] p-3 sm:p-5">
            <!-- Ambient Blurred Poster Backdrop for Portrait Clips -->
            <img
              v-if="activeItem.ratio === '9:16'"
              :src="activeItem.poster"
              alt=""
              aria-hidden="true"
              class="pointer-events-none absolute inset-0 h-full w-full scale-110 object-cover opacity-20 blur-2xl"
            />

            <div
              class="relative z-10 flex w-full items-center justify-center overflow-hidden rounded-xl border border-white/10 bg-black shadow-2xl"
              :class="activeItem.ratio === '9:16' ? 'aspect-[9/16] max-h-[72vh] max-w-[380px]' : 'aspect-[16/9] max-h-[72vh]'"
            >
              <video
                v-if="!videoLoadFailed"
                ref="modalVideoRef"
                :key="`${activeItem.id}-${videoRetryTick}`"
                data-test="case-library-modal-video"
                :src="activeItem.videoUrl"
                controls
                playsinline
                preload="auto"
                class="h-full w-full object-contain transition-opacity duration-150"
                :class="modalVideoReady ? 'opacity-100' : 'opacity-0'"
                @loadedmetadata="onModalVideoMetadata"
                @loadeddata="onModalVideoReady"
                @seeked="onModalVideoReady"
                @playing="modalVideoReady = true"
                @error="videoLoadFailed = true"
              ></video>
              <div
                v-else
                data-test="case-library-video-fallback"
                class="relative flex h-full w-full flex-col items-center justify-center text-center"
              >
                <img
                  :src="activeItem.poster"
                  :alt="localize(activeItem.titleZh, activeItem.titleEn)"
                  class="absolute inset-0 h-full w-full object-cover opacity-40"
                />
                <div class="relative z-10 max-w-xs rounded-xl border border-white/15 bg-black/75 px-4 py-4 backdrop-blur-md">
                  <p class="text-[13px] font-semibold text-white">
                    {{ t('home.ttai.caseLibrary.videoUnavailableTitle') }}
                  </p>
                  <p class="mt-1.5 text-[11.5px] leading-relaxed text-white/75">
                    {{ t('home.ttai.caseLibrary.videoUnavailableDesc') }}
                  </p>
                  <button
                    type="button"
                    class="mt-3 inline-flex items-center gap-1.5 rounded-full bg-white/15 px-3.5 py-1.5 text-[12px] font-medium text-white transition-colors hover:bg-white/25"
                    @click="retryVideo"
                  >
                    <Icon name="refresh" size="xs" />
                    <span>{{ t('home.ttai.caseLibrary.retryVideo') }}</span>
                  </button>
                </div>
              </div>
            </div>
          </div>

          <!-- Editorial Metadata & Prompt Drawer -->
          <aside class="flex w-full shrink-0 flex-col justify-between gap-4 border-t border-white/10 bg-[#121826] p-5 lg:w-[340px] lg:border-l lg:border-t-0">
            <div class="space-y-4 overflow-y-auto pr-1">
              <div>
                <div class="flex flex-wrap items-center gap-2 pr-8">
                  <span class="tt-case-model-pill" :class="`is-${activeItem.modelTone}`">
                    <span class="tt-case-model-dot" aria-hidden="true"></span>
                    <span>{{ activeItem.modelLabel }}</span>
                  </span>
                  <span class="rounded-full border border-white/12 bg-white/5 px-2.5 py-0.5 font-mono text-[10.5px] text-white/80">
                    {{ activeItem.durationSec }}s · {{ activeItem.ratio }}
                  </span>
                </div>
                <h3 class="mt-3 text-[17px] font-semibold leading-snug tracking-tight text-white">
                  {{ localize(activeItem.titleZh, activeItem.titleEn) }}
                </h3>
                <p class="mt-1 text-[12.5px] leading-relaxed text-[#a8b2c7]">
                  {{ localize(activeItem.subtitleZh, activeItem.subtitleEn) }}
                </p>
              </div>

              <!-- Compact Spec Chips -->
              <div class="grid grid-cols-3 gap-2 rounded-xl border border-white/10 bg-white/[0.03] p-2.5 text-center font-mono text-[11px]">
                <div>
                  <div class="text-[10px] text-white/45">{{ t('home.ttai.caseLibrary.specResolution') }}</div>
                  <div class="mt-0.5 text-white/90">{{ activeItem.resolution }}</div>
                </div>
                <div class="border-x border-white/10">
                  <div class="text-[10px] text-white/45">{{ t('home.ttai.caseLibrary.specAudio') }}</div>
                  <div class="mt-0.5 text-emerald-300">{{ t('home.ttai.caseLibrary.specAudioYes') }}</div>
                </div>
                <div>
                  <div class="text-[10px] text-white/45">{{ t('home.ttai.caseLibrary.specSize') }}</div>
                  <div class="mt-0.5 text-white/90">{{ activeItem.sizeLabel }}</div>
                </div>
              </div>

              <!-- Storyboard Prompt Card -->
              <div class="rounded-xl border border-white/10 bg-black/30 p-3.5">
                <div class="flex items-center justify-between gap-2">
                  <span class="font-mono text-[10.5px] uppercase tracking-[0.08em] text-white/60">
                    {{ t('home.ttai.caseLibrary.promptLabel') }}
                  </span>
                  <button
                    type="button"
                    data-test="case-library-copy-prompt"
                    class="inline-flex items-center gap-1 rounded-full border border-white/15 bg-white/8 px-2.5 py-0.5 text-[11px] font-medium text-white/90 transition-colors hover:bg-white/15"
                    @click="copyPrompt(formattedActivePrompt)"
                  >
                    <Icon v-if="promptCopied" name="check" size="xs" class="text-emerald-300" />
                    <span>{{ promptCopied ? t('home.ttai.caseLibrary.copied') : t('home.ttai.caseLibrary.copyPrompt') }}</span>
                  </button>
                </div>
                <p class="mt-2 max-h-40 overflow-y-auto whitespace-pre-line text-[12px] leading-relaxed text-white/82">
                  {{ formattedActivePrompt }}
                </p>
              </div>
            </div>

            <!-- Action Footer -->
            <div class="space-y-2.5 border-t border-white/10 pt-3.5">
              <router-link
                :to="resolveEntryTarget(activeItem.targetRoute)"
                data-test="case-library-try-cta"
                class="inline-flex w-full items-center justify-center gap-2 rounded-full bg-white px-5 py-2.5 text-[13px] font-semibold text-[#0b0f17] transition-all hover:bg-white/90 active:scale-[0.98]"
                @click="closeModal"
              >
                <span>{{ t('home.ttai.caseLibrary.tryInStudio') }}</span>
                <Icon name="arrowRight" size="xs" />
              </router-link>

              <div class="flex items-center justify-between gap-2">
                <button
                  type="button"
                  data-test="case-library-prev"
                  class="inline-flex flex-1 items-center justify-center gap-1 rounded-full border border-white/12 bg-white/5 px-3 py-1.5 text-[12px] text-white/80 transition-colors hover:bg-white/12 hover:text-white"
                  @click="stepModal(-1)"
                >
                  <Icon name="chevronLeft" size="xs" />
                  <span>{{ t('home.ttai.caseLibrary.prevCase') }}</span>
                </button>
                <button
                  type="button"
                  data-test="case-library-next"
                  class="inline-flex flex-1 items-center justify-center gap-1 rounded-full border border-white/12 bg-white/5 px-3 py-1.5 text-[12px] text-white/80 transition-colors hover:bg-white/12 hover:text-white"
                  @click="stepModal(1)"
                >
                  <span>{{ t('home.ttai.caseLibrary.nextCase') }}</span>
                  <Icon name="chevronRight" size="xs" />
                </button>
              </div>
            </div>
          </aside>
        </div>
      </div>
    </Teleport>
  </component>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import GalleryMediaTile, {
  captureGalleryHoverPreviewTime,
  stopAllGalleryHoverPreviews,
} from '@/features/gallery/GalleryMediaTile.vue'
import { formatStoryboardPrompt } from '@/features/gallery/promptFormat'
import {
  ensureGalleryMediaPreconnect,
  ratioHeightWeight,
  useStableMasonry,
  type MasonryBreakpoint,
} from '@/features/gallery/useStableMasonry'
import {
  HOME_CASE_CATEGORIES,
  HOME_CASE_LIBRARY_ITEMS,
  type CaseFilterGroupId,
  type HomeCaseItem,
} from './homeCaseLibraryData'

const HOME_FEATURED_LIMIT = 8
const HOME_MASONRY_BREAKPOINTS: readonly MasonryBreakpoint[] = [
  { minWidth: 1024, columns: 4 },
  { minWidth: 640, columns: 2 },
  { minWidth: 0, columns: 1 },
]

const props = withDefaults(defineProps<{
  isAuthenticated: boolean
  embedded?: boolean
}>(), {
  embedded: false,
})

const { t, locale } = useI18n()

const activeCategory = ref<CaseFilterGroupId>('all')
const activeItem = ref<HomeCaseItem | null>(null)
const hoveredId = ref<string | null>(null)
const previewingId = ref<string | null>(null)
const modalVideoRef = ref<HTMLVideoElement | null>(null)
const modalVideoReady = ref(false)
const videoLoadFailed = ref(false)
const videoRetryTick = ref(0)
const promptCopied = ref(false)
let copyTimer: number | undefined
let pendingModalSeekTime = 0

const formattedActivePrompt = computed(() => formatStoryboardPrompt(activeItem.value?.prompt))

const isEnglish = computed(() => String(locale?.value || 'zh').toLowerCase().startsWith('en'))

function localize(zh: string, en: string): string {
  return isEnglish.value ? en : zh
}

const filteredItems = computed<HomeCaseItem[]>(() => {
  if (activeCategory.value === 'all') {
    return HOME_CASE_LIBRARY_ITEMS
  }
  const group = HOME_CASE_CATEGORIES.find((cat) => cat.id === activeCategory.value)
  if (!group?.categories?.length) {
    return HOME_CASE_LIBRARY_ITEMS
  }
  return HOME_CASE_LIBRARY_ITEMS.filter((item) => group.categories!.includes(item.category))
})

const visibleItems = computed<HomeCaseItem[]>(() => {
  if (activeCategory.value === 'all') {
    return filteredItems.value.slice(0, HOME_FEATURED_LIMIT)
  }
  return filteredItems.value
})

const { columns: masonryColumns } = useStableMasonry(visibleItems, {
  breakpoints: HOME_MASONRY_BREAKPOINTS,
  getWeight: (item) => ratioHeightWeight(item.ratio, true),
})

function onCardHoverStart(id: string) {
  if (activeItem.value) return
  hoveredId.value = id
}

function onCardHoverEnd(id: string) {
  if (hoveredId.value === id) {
    hoveredId.value = null
  }
}

function onTilePreviewState(id: string, playing: boolean) {
  if (playing) {
    previewingId.value = id
  } else if (previewingId.value === id) {
    previewingId.value = null
  }
}

function selectCategory(category: CaseFilterGroupId) {
  stopAllGalleryHoverPreviews()
  hoveredId.value = null
  previewingId.value = null
  activeCategory.value = category
}

function resolveEntryTarget(routePath: string) {
  if (props.isAuthenticated) {
    return routePath
  }
  return { path: '/login', query: { redirect: routePath } }
}

function onModalVideoMetadata() {
  const el = modalVideoRef.value
  if (!el) return
  if (pendingModalSeekTime > 0.25) {
    const duration = el.duration
    const canSeek = !Number.isFinite(duration) || duration <= 0 || pendingModalSeekTime < duration - 0.6
    if (canSeek) {
      const target = pendingModalSeekTime
      pendingModalSeekTime = 0
      try {
        el.currentTime = target
        return
      } catch {
        // Fall through to normal reveal & play
      }
    }
    pendingModalSeekTime = 0
  }
  if (el.readyState >= 2) {
    onModalVideoReady()
  }
}

function onModalVideoReady() {
  const el = modalVideoRef.value
  if (!el || pendingModalSeekTime > 0.25) return
  modalVideoReady.value = true
  const p = el.play?.()
  if (p && typeof p.catch === 'function') {
    p.catch(() => {})
  }
}

function openCaseModal(item: HomeCaseItem) {
  pendingModalSeekTime = captureGalleryHoverPreviewTime(item.videoUrl)
  stopAllGalleryHoverPreviews()
  hoveredId.value = null
  previewingId.value = null
  activeItem.value = item
  modalVideoReady.value = false
  videoLoadFailed.value = false
  videoRetryTick.value = 0
  promptCopied.value = false
}

function closeModal() {
  pendingModalSeekTime = 0
  modalVideoReady.value = false
  activeItem.value = null
  videoLoadFailed.value = false
}

function retryVideo() {
  videoLoadFailed.value = false
  videoRetryTick.value += 1
}

function stepModal(delta: -1 | 1) {
  if (!activeItem.value) return
  const list = filteredItems.value
  if (list.length <= 1) return
  const currentIdx = list.findIndex((item) => item.id === activeItem.value?.id)
  const nextIdx = (currentIdx + delta + list.length) % list.length
  openCaseModal(list[nextIdx])
}

async function copyPrompt(prompt: string) {
  try {
    await navigator.clipboard.writeText(prompt)
    promptCopied.value = true
    window.clearTimeout(copyTimer)
    copyTimer = window.setTimeout(() => {
      promptCopied.value = false
    }, 1800)
  } catch {
    promptCopied.value = false
  }
}

function handleKeydown(event: KeyboardEvent) {
  if (!activeItem.value) return
  if (event.key === 'Escape') {
    closeModal()
  } else if (event.key === 'ArrowLeft') {
    stepModal(-1)
  } else if (event.key === 'ArrowRight') {
    stepModal(1)
  }
}

onMounted(() => {
  window.addEventListener('keydown', handleKeydown)
  if (HOME_CASE_LIBRARY_ITEMS[0]?.videoUrl) {
    ensureGalleryMediaPreconnect(HOME_CASE_LIBRARY_ITEMS[0].videoUrl)
  }
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', handleKeydown)
  window.clearTimeout(copyTimer)
  stopAllGalleryHoverPreviews()
})
</script>

<style scoped>
.tt-case-tab {
  color: var(--tt-ink-muted);
  cursor: pointer;
}

.tt-case-tab:hover {
  color: var(--tt-ink);
  background: var(--tt-surface-hover);
}

.tt-case-tab.is-active {
  background: var(--tt-btn-bg);
  color: var(--tt-btn-fg);
  box-shadow: 0 6px 18px -6px rgba(0, 0, 0, 0.45);
}

/* Deterministic Multi-Column Flex Masonry: 1 col mobile, 2 cols tablet, 4 cols desktop */
.tt-case-masonry {
  display: flex;
  align-items: flex-start;
  gap: 16px;
}

.tt-case-masonry-col {
  flex: 1 1 0;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.tt-case-card {
  position: relative;
  display: block;
  width: 100%;
  margin: 0;
  overflow: hidden;
  border-radius: 20px;
  border: 1px solid rgba(255, 255, 255, 0.09);
  background: #0c0f16;
  cursor: pointer;
  padding: 0;
  transition: transform 0.25s ease, border-color 0.25s ease, box-shadow 0.25s ease;
}

.tt-case-card.is-landscape {
  aspect-ratio: 16 / 9;
}

/* Slightly compact portrait aspect in grid so vertical reels look refined on desktop; modal plays full 9:16 */
.tt-case-card.is-portrait {
  aspect-ratio: 3 / 4;
}

.tt-case-card:hover {
  transform: translateY(-3px);
  border-color: var(--tt-glass-border-hover);
  box-shadow: 0 22px 48px -20px rgba(0, 0, 0, 0.72);
}

.tt-case-card:hover :deep(.tt-media-tile-poster) {
  transform: scale(1.045);
}

.tt-case-scrim {
  position: absolute;
  inset: 0;
  z-index: 3;
  background:
    linear-gradient(180deg, rgba(6, 9, 16, 0.42) 0%, rgba(6, 9, 16, 0.08) 38%, rgba(6, 9, 16, 0.88) 100%);
  pointer-events: none;
}

.tt-case-play-ring {
  position: absolute;
  top: 50%;
  left: 50%;
  z-index: 10;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 46px;
  height: 46px;
  border-radius: 9999px;
  border: 1px solid rgba(255, 255, 255, 0.28);
  background: rgba(11, 15, 24, 0.56);
  backdrop-filter: blur(10px);
  transform: translate(-50%, -56%) scale(0.95);
  opacity: 0.88;
  transition: transform 0.25s ease, background-color 0.25s ease, opacity 0.25s ease;
}

.tt-case-card:hover .tt-case-play-ring {
  transform: translate(-50%, -56%) scale(1.08);
  background: rgba(16, 185, 129, 0.82);
  border-color: rgba(255, 255, 255, 0.45);
  opacity: 1;
}

.tt-case-card.is-previewing .tt-case-play-ring,
.tt-case-card.is-previewing:hover .tt-case-play-ring {
  opacity: 0;
  transform: translate(-50%, -56%) scale(0.82);
  pointer-events: none;
}

.tt-case-model-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  border-radius: 9999px;
  border: 1px solid rgba(255, 255, 255, 0.16);
  background: rgba(8, 12, 20, 0.62);
  padding: 2px 9px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 10.5px;
  font-weight: 500;
  color: rgba(255, 255, 255, 0.94);
  backdrop-filter: blur(8px);
}

.tt-case-model-dot {
  width: 6px;
  height: 6px;
  border-radius: 9999px;
}

.tt-case-model-pill.is-kling .tt-case-model-dot {
  background: #34d399;
}

.tt-case-model-pill.is-seedance .tt-case-model-dot {
  background: #38bdf8;
}

.tt-case-model-pill.is-flash .tt-case-model-dot {
  background: #f59e0b;
}
</style>
