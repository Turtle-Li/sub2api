<template>
  <div class="lab-lib-panel" data-testid="playground-library-panel">
    <!-- Compact Channel Tabs -->
    <div class="lab-lib-tabs" role="tablist" :aria-label="t('playground.library.title')">
      <button
        v-for="tab in TABS"
        :key="tab.key"
        type="button"
        role="tab"
        class="lab-lib-tab"
        :class="{ 'is-active': activeTab === tab.key }"
        :aria-selected="activeTab === tab.key"
        @click="selectTab(tab.key)"
      >
        {{ t(tab.labelKey) }}
      </button>
    </div>

    <!-- Search Bar -->
    <div class="lab-lib-search">
      <svg class="lab-lib-search-icon" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
        <circle cx="11" cy="11" r="7" />
        <path stroke-linecap="round" d="m20 20-3.5-3.5" />
      </svg>
      <input
        v-model="searchQuery"
        type="search"
        class="lab-lib-search-input"
        :placeholder="t('playground.library.searchPlaceholder')"
        data-testid="playground-library-search"
        @keydown.enter.prevent="fetchItems(true)"
      />
      <button
        v-if="searchQuery"
        type="button"
        class="lab-lib-search-clear"
        :aria-label="t('playground.library.clearSearch')"
        @click="clearSearch"
      >
        ×
      </button>
    </div>

    <!-- Hint Strip -->
    <div class="lab-lib-hint">
      <span>{{ t(`playground.library.tabHint.${activeTab}`) }}</span>
      <router-link to="/library" class="lab-lib-full-link">
        {{ t('playground.library.openFull') }} ↗
      </router-link>
    </div>

    <!-- Scrollable Results -->
    <div class="lab-lib-list">
      <div v-if="loading && items.length === 0" class="lab-lib-skeletons">
        <div v-for="n in 4" :key="n" class="lab-lib-skeleton" />
      </div>

      <div v-else-if="errorMessage" class="lab-lib-state">
        <p class="text-xs text-red-500 dark:text-red-300">{{ errorMessage }}</p>
        <button type="button" class="lab-ghost-btn mt-2" @click="fetchItems(true)">
          {{ t('playground.chat.retry') }}
        </button>
      </div>

      <div v-else-if="disabled" class="lab-lib-state">
        <p class="text-xs opacity-75">{{ t('playground.library.disabledHint') }}</p>
      </div>

      <div v-else-if="items.length === 0" class="lab-lib-state">
        <p class="text-xs opacity-75">{{ t('playground.library.emptyHint') }}</p>
      </div>

      <template v-else>
        <article
          v-for="item in items"
          :key="`${activeTab}:${item.id}`"
          class="lab-lib-card"
          :class="{ 'is-attached': isAttached(item) }"
          data-testid="playground-library-card"
        >
          <div class="lab-lib-card-main">
            <div v-if="thumbOf(item)" class="lab-lib-thumb">
              <img :src="thumbOf(item)" :alt="titleOf(item)" loading="lazy" />
            </div>
            <div v-else class="lab-lib-thumb is-fallback" :class="`is-${activeTab}`" aria-hidden="true">
              <span>{{ activeTab.slice(0, 2).toUpperCase() }}</span>
            </div>

            <div class="lab-lib-card-body">
              <div class="lab-lib-card-top">
                <strong class="lab-lib-card-title">{{ titleOf(item) }}</strong>
                <span v-if="badgeOf(item)" class="lab-lib-badge">
                  {{ badgeOf(item) }}
                </span>
              </div>
              <p v-if="summaryOf(item)" class="lab-lib-card-desc">
                {{ summaryOf(item) }}
              </p>
              <div class="lab-lib-card-foot">
                <span v-if="categoryOf(item)" class="lab-lib-cat">{{ categoryOf(item) }}</span>
                <button
                  type="button"
                  class="lab-lib-use-btn"
                  :class="{ 'is-attached': isAttached(item) }"
                  :disabled="loadingDetailId === item.id || running"
                  data-testid="playground-library-use-btn"
                  @click="handleUseItem(item)"
                >
                  <span v-if="loadingDetailId === item.id">{{ t('playground.library.loadingItem') }}</span>
                  <span v-else-if="isAttached(item)">✓ {{ t('playground.library.loadedBadge') }}</span>
                  <span v-else>{{ t('playground.library.tryNow') }} →</span>
                </button>
              </div>
            </div>
          </div>
        </article>

        <button
          v-if="hasMore"
          type="button"
          class="lab-ghost-btn w-full justify-center"
          :disabled="loading"
          @click="loadMore"
        >
          {{ loading ? t('playground.library.loadingMore') : t('playground.library.loadMore') }}
        </button>
      </template>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  getLibraryItem,
  listLibraryItems,
  type LibraryItem,
  type LibraryTab,
} from '@/api/library'
import {
  badgeDisplayLabel,
  cardPreviewImage,
  itemCategory,
  itemSummary,
  itemTitle,
} from '@/features/library/formatters'
import {
  buildLibraryTryoutBlueprint,
  type LibraryTryoutBlueprint,
} from '../libraryBridge'
import type { PlaygroundAttachedLibraryItem } from '../types'

const props = defineProps<{
  attachedItem?: PlaygroundAttachedLibraryItem | null
  running?: boolean
}>()

const emit = defineEmits<{
  'select-blueprint': [blueprint: LibraryTryoutBlueprint]
}>()

const { t } = useI18n()

const TABS: ReadonlyArray<{ key: LibraryTab; labelKey: string }> = [
  { key: 'skills', labelKey: 'playground.library.tabs.skills' },
  { key: 'ads', labelKey: 'playground.library.tabs.ads' },
  { key: 'aso', labelKey: 'playground.library.tabs.aso' },
  { key: 'playbooks', labelKey: 'playground.library.tabs.playbooks' },
  { key: 'directions', labelKey: 'playground.library.tabs.directions' },
]

const activeTab = ref<LibraryTab>('skills')
const searchQuery = ref('')
const items = ref<LibraryItem[]>([])
const loading = ref(false)
const disabled = ref(false)
const errorMessage = ref('')
const page = ref(1)
const hasMore = ref(false)
const loadingDetailId = ref<string | null>(null)

let debounceTimer: ReturnType<typeof setTimeout> | null = null
let requestToken = 0

function titleOf(item: LibraryItem): string {
  return itemTitle(item)
}

function summaryOf(item: LibraryItem): string {
  return itemSummary(item)
}

function badgeOf(item: LibraryItem): string {
  return badgeDisplayLabel(item, activeTab.value)
}

function categoryOf(item: LibraryItem): string {
  return itemCategory(item)
}

function thumbOf(item: LibraryItem): string {
  return cardPreviewImage(item, activeTab.value, 'on')
}

function isAttached(item: LibraryItem): boolean {
  return (
    props.attachedItem?.tab === activeTab.value &&
    props.attachedItem?.id === String(item.id)
  )
}

async function fetchItems(reset: boolean) {
  const token = ++requestToken
  const nextPage = reset ? 1 : page.value + 1
  loading.value = true
  errorMessage.value = ''
  try {
    const res = await listLibraryItems({
      tab: activeTab.value,
      q: searchQuery.value.trim() || undefined,
      page: nextPage,
      page_size: 12,
    })
    if (token !== requestToken) return
    if (!res.enabled) {
      disabled.value = true
      items.value = []
      hasMore.value = false
      return
    }
    disabled.value = false
    page.value = res.page || nextPage
    hasMore.value = Boolean(res.has_more)
    items.value = reset ? (res.items ?? []) : [...items.value, ...(res.items ?? [])]
  } catch (err: unknown) {
    if (token !== requestToken) return
    const msg = (err as { message?: string })?.message
    errorMessage.value = msg || t('playground.library.loadError')
  } finally {
    if (token === requestToken) {
      loading.value = false
    }
  }
}

function selectTab(tab: LibraryTab) {
  if (activeTab.value === tab && items.value.length > 0) return
  activeTab.value = tab
  items.value = []
  page.value = 1
  hasMore.value = false
  void fetchItems(true)
}

function clearSearch() {
  searchQuery.value = ''
  void fetchItems(true)
}

function loadMore() {
  if (loading.value || !hasMore.value) return
  void fetchItems(false)
}

async function handleUseItem(item: LibraryItem) {
  if (props.running || loadingDetailId.value) return
  const itemId = String(item.id)
  loadingDetailId.value = itemId
  errorMessage.value = ''
  try {
    const detail = await getLibraryItem(itemId)
    const blueprint = buildLibraryTryoutBlueprint(detail)
    emit('select-blueprint', blueprint)
  } catch (err: unknown) {
    const msg = (err as { message?: string })?.message
    errorMessage.value = msg || t('playground.library.loadError')
  } finally {
    if (loadingDetailId.value === itemId) {
      loadingDetailId.value = null
    }
  }
}

watch(searchQuery, () => {
  if (debounceTimer) clearTimeout(debounceTimer)
  debounceTimer = setTimeout(() => {
    void fetchItems(true)
  }, 260)
})

onMounted(() => {
  void fetchItems(true)
})

onBeforeUnmount(() => {
  if (debounceTimer) clearTimeout(debounceTimer)
})
</script>
