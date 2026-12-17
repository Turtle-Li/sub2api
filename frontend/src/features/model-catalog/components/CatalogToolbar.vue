<template>
  <div class="space-y-4">
    <!-- Level 1: Capability Mode Segmented Bar -->
    <div
      class="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-gray-200/80 bg-white/90 p-1.5 shadow-sm backdrop-blur-md dark:border-white/[0.08] dark:bg-white/[0.03]"
      role="tablist"
      :aria-label="t('modelCatalog.title')"
    >
      <div class="flex flex-wrap items-center gap-1">
        <button
          v-for="tab in tabs"
          :key="tab.key"
          type="button"
          role="tab"
          :aria-selected="activeTab === tab.key"
          :data-testid="`catalog-tab-${tab.key}`"
          class="group inline-flex items-center gap-2 rounded-xl px-3.5 py-2 text-sm font-medium transition-all duration-150"
          :class="
            activeTab === tab.key
              ? 'bg-gray-900 text-white shadow-sm dark:bg-white dark:text-zinc-950'
              : 'text-gray-600 hover:bg-gray-100/90 hover:text-gray-950 dark:text-zinc-400 dark:hover:bg-white/[0.06] dark:hover:text-white'
          "
          @click="$emit('update:activeTab', tab.key)"
        >
          <span
            class="h-1.5 w-1.5 rounded-full transition-opacity"
            :style="{ backgroundColor: tab.accent }"
            :class="activeTab === tab.key ? 'opacity-100' : 'opacity-65 group-hover:opacity-100'"
          ></span>
          <span>{{ tab.label }}</span>
          <span
            class="rounded-full px-1.5 py-0.5 font-mono text-[11px] tabular-nums leading-none transition-colors"
            :class="
              activeTab === tab.key
                ? 'bg-white/15 text-white/90 dark:bg-zinc-950/12 dark:text-zinc-900'
                : 'bg-gray-100 text-gray-500 dark:bg-white/[0.07] dark:text-zinc-400'
            "
          >
            {{ tab.count }}
          </span>
        </button>
      </div>

      <!-- Search input docked cleanly on the right -->
      <div class="relative w-full sm:w-64 lg:w-72">
        <Icon
          name="search"
          size="sm"
          class="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-gray-400 dark:text-zinc-500"
        />
        <input
          :value="search"
          type="text"
          data-testid="catalog-search-input"
          :placeholder="t('modelCatalog.filters.searchPlaceholder')"
          class="w-full rounded-xl border border-gray-200/90 bg-gray-50/80 py-2 pl-9 pr-8 text-sm text-gray-900 placeholder:text-gray-400 transition-colors focus:border-gray-400 focus:bg-white focus:outline-none dark:border-white/10 dark:bg-black/25 dark:text-white dark:placeholder:text-zinc-500 dark:focus:border-white/25 dark:focus:bg-black/40"
          @input="$emit('update:search', ($event.target as HTMLInputElement).value)"
        />
        <button
          v-if="search"
          type="button"
          class="absolute right-2.5 top-1/2 -translate-y-1/2 rounded p-0.5 text-gray-400 transition-colors hover:text-gray-700 dark:text-zinc-500 dark:hover:text-zinc-200"
          @click="$emit('update:search', '')"
        >
          <Icon name="x" size="xs" class="h-3.5 w-3.5" />
        </button>
      </div>
    </div>

    <!-- Level 2: Restrained Neutral Filter Strip (Vendors + Contextual Controls) -->
    <div
      class="flex flex-wrap items-center justify-between gap-3 px-0.5"
      data-testid="catalog-filter-strip"
    >
      <!-- Vendor Pills (minimal neutral monochrome style with subtle brand dot) -->
      <div class="flex flex-wrap items-center gap-1.5">
        <button
          type="button"
          data-testid="catalog-vendor-all"
          class="inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-all"
          :class="
            vendor === 'all'
              ? 'border-gray-900 bg-gray-900 text-white dark:border-white/85 dark:bg-white dark:text-zinc-950'
              : 'border-gray-200/90 bg-white text-gray-600 hover:border-gray-300 hover:text-gray-950 dark:border-white/[0.09] dark:bg-white/[0.03] dark:text-zinc-300 dark:hover:border-white/20 dark:hover:text-white'
          "
          @click="$emit('update:vendor', 'all')"
        >
          {{ t('modelCatalog.filters.vendorAll') }}
        </button>
        <button
          v-for="v in vendors"
          :key="v.id"
          type="button"
          :data-testid="`catalog-vendor-${v.id}`"
          class="inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-all"
          :class="
            vendor === v.id
              ? 'border-gray-900 bg-gray-900 text-white dark:border-white/85 dark:bg-white dark:text-zinc-950'
              : 'border-gray-200/90 bg-white text-gray-600 hover:border-gray-300 hover:text-gray-950 dark:border-white/[0.09] dark:bg-white/[0.03] dark:text-zinc-300 dark:hover:border-white/20 dark:hover:text-white'
          "
          @click="$emit('update:vendor', v.id)"
        >
          <span
            class="h-1.5 w-1.5 shrink-0 rounded-full"
            :style="{ backgroundColor: v.dotColor }"
          ></span>
          <span>{{ v.label }}</span>
          <span
            class="font-mono text-[10.5px] opacity-65 tabular-nums"
          >
            {{ v.count }}
          </span>
        </button>
      </div>

      <!-- Right Contextual Controls -->
      <div class="flex flex-wrap items-center gap-2">
        <!-- Contextual feature filter chips -->
        <div
          v-if="featureOptions.length > 0"
          class="inline-flex items-center rounded-lg border border-gray-200/80 bg-white p-0.5 dark:border-white/[0.09] dark:bg-white/[0.03]"
        >
          <button
            v-for="opt in featureOptions"
            :key="opt.key"
            type="button"
            :data-testid="`catalog-feature-${opt.key}`"
            class="rounded-md px-2.5 py-1 text-xs font-medium transition-colors"
            :class="
              featureFilter === opt.key
                ? 'bg-gray-900 text-white dark:bg-white/15 dark:text-white'
                : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-zinc-200'
            "
            @click="$emit('update:featureFilter', opt.key)"
          >
            {{ opt.label }}
          </button>
        </div>

        <!-- Price sort toggle (for chat / image / video) -->
        <button
          v-if="showSortToggle"
          type="button"
          data-testid="catalog-sort-toggle"
          class="inline-flex items-center gap-1.5 rounded-lg border border-gray-200/90 bg-white px-2.5 py-1.5 text-xs font-medium text-gray-600 transition-colors hover:border-gray-300 hover:text-gray-950 dark:border-white/[0.09] dark:bg-white/[0.03] dark:text-zinc-300 dark:hover:border-white/20 dark:hover:text-white"
          @click="$emit('update:sortBy', sortBy === 'default' ? 'price_asc' : 'default')"
        >
          <Icon name="arrowsUpDown" size="xs" class="h-3.5 w-3.5 opacity-75" />
          <span>
            {{ sortBy === 'price_asc' ? t('modelCatalog.filters.sortPriceAsc') : t('modelCatalog.filters.sortDefault') }}
          </span>
        </button>

        <!-- Chat view toggle (Cards / Table) -->
        <div
          v-if="activeTab === 'chat'"
          class="inline-flex items-center rounded-lg border border-gray-200/80 bg-white p-0.5 text-xs dark:border-white/[0.09] dark:bg-white/[0.03]"
        >
          <button
            type="button"
            data-testid="catalog-view-cards"
            class="rounded-md px-2.5 py-1 font-medium transition-colors"
            :class="
              chatViewMode === 'cards'
                ? 'bg-gray-900 text-white dark:bg-white dark:text-zinc-950'
                : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'
            "
            @click="$emit('update:chatViewMode', 'cards')"
          >
            {{ t('modelCatalog.filters.viewCards') }}
          </button>
          <button
            type="button"
            data-testid="catalog-view-table"
            class="rounded-md px-2.5 py-1 font-medium transition-colors"
            :class="
              chatViewMode === 'table'
                ? 'bg-gray-900 text-white dark:bg-white dark:text-zinc-950'
                : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'
            "
            @click="$emit('update:chatViewMode', 'table')"
          >
            {{ t('modelCatalog.filters.viewTable') }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { CatalogTabKey } from '../api'

export interface CatalogTabOption {
  key: CatalogTabKey
  label: string
  count: number
  accent: string
}

export interface CatalogVendorOption {
  id: string
  label: string
  dotColor: string
  count: number
}

export interface CatalogFeatureOption {
  key: string
  label: string
}

defineProps<{
  tabs: CatalogTabOption[]
  activeTab: CatalogTabKey
  vendors: CatalogVendorOption[]
  vendor: string
  search: string
  featureOptions: CatalogFeatureOption[]
  featureFilter: string
  sortBy: 'default' | 'price_asc'
  showSortToggle: boolean
  chatViewMode: 'cards' | 'table'
}>()

defineEmits<{
  'update:activeTab': [value: CatalogTabKey]
  'update:vendor': [value: string]
  'update:search': [value: string]
  'update:featureFilter': [value: string]
  'update:sortBy': [value: 'default' | 'price_asc']
  'update:chatViewMode': [value: 'cards' | 'table']
}>()

const { t } = useI18n()
</script>
