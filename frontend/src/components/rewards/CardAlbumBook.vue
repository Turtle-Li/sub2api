<template>
  <div
    class="album-book-stage"
    :class="isModal ? 'is-modal' : 'is-inline'"
    data-test="card-album-book"
  >
    <div class="album-book-shell">
      <!-- Right-Edge Physical Archival Index Bookmarks (Desktop, Zero Layout Shift) -->
      <nav
        class="book-edge-tabs"
        :aria-label="t('rewards.cards.title')"
        data-test="album-book-tabs"
      >
        <button
          v-for="tab in bookTabs"
          :key="tab.key"
          type="button"
          class="book-edge-tab"
          :class="[`tab-${tab.tone}`, activeTab === tab.key && 'is-active']"
          :data-test="`album-tab-${tab.key}`"
          @click="switchTab(tab.key)"
        >
          <svg class="book-edge-icon" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path v-if="tab.key === 'gallery'" d="M3 4.5A1.5 1.5 0 014.5 3H9a2.5 2.5 0 012.5 2.5V16a1.5 1.5 0 00-1.5-1.5H4.5A1.5 1.5 0 013 13V4.5zM17 4.5A1.5 1.5 0 0015.5 3H11a2.5 2.5 0 00-2.5 2.5V16a1.5 1.5 0 011.5-1.5h5.5A1.5 1.5 0 0017 13V4.5z" />
            <path v-else-if="tab.key === 'showcase'" d="M6 3.5h8v3.2a4 4 0 01-8 0V3.5zM6 5H3.5v1.3A2.7 2.7 0 006.2 9M14 5h2.5v1.3A2.7 2.7 0 0113.8 9M10 10.8V14M7 16.5h6" />
            <path v-else-if="tab.key === 'drops'" d="M10 2.8l1.7 4.3 4.5 1.7-4.5 1.7-1.7 4.5-1.7-4.5-4.5-1.7 4.5-1.7L10 2.8z" />
            <path v-else d="M4 15.5h12M6 13V9.5M10 13V5.5M14 13V7.5" />
          </svg>
          <span class="book-edge-label">{{ tab.label }}</span>
          <span
            v-if="tab.badge && tab.badge > 0"
            class="book-edge-badge"
          >
            {{ tab.badge > 99 ? '99+' : tab.badge }}
          </span>
        </button>
      </nav>

      <!-- Hardcover Leather Frame -->
      <div class="album-hardcover">
        <!-- Gold Corner Ornaments -->
        <span class="corner-ornament corner-tl" aria-hidden="true" />
        <span class="corner-ornament corner-tr" aria-hidden="true" />
        <span class="corner-ornament corner-bl" aria-hidden="true" />
        <span class="corner-ornament corner-br" aria-hidden="true" />

        <!-- Open Book Paper Body (Strictly Fixed Book Dimensions) -->
        <div class="album-paper">
          <!-- Compact Book Header (Single Slim Row) -->
          <header class="album-masthead">
            <div class="flex min-w-0 items-center gap-2.5">
              <span class="album-emblem" aria-hidden="true">✦</span>
              <div class="min-w-0">
                <h2 class="truncate text-sm font-bold tracking-tight text-stone-900 dark:text-amber-50 sm:text-base">
                  {{ t('rewards.cards.title') }}
                </h2>
              </div>
              <span
                v-if="overview?.enabled"
                class="hidden rounded-full border border-amber-500/30 bg-amber-500/10 px-2 py-0.5 font-mono text-[11px] font-semibold text-amber-800 dark:text-amber-200 sm:inline-flex"
                data-test="cards-wallet-shards"
              >
                💎 {{ overview.wallet.shards }}
              </span>
            </div>

            <div class="flex shrink-0 items-center gap-1.5 sm:gap-2">
              <!-- Direct Shortcut to Open Unopened Gift Packs -->
              <button
                v-if="overview?.enabled && overview.wallet.unopened_packs > 0"
                type="button"
                data-test="cards-unopened-packs-btn"
                class="inline-flex items-center gap-1 rounded-xl border border-fuchsia-400/50 bg-fuchsia-500/15 px-2.5 py-1.5 text-xs font-bold text-fuchsia-800 transition-all hover:bg-fuchsia-500/25 dark:border-fuchsia-500/40 dark:bg-fuchsia-500/20 dark:text-fuchsia-200"
                @click="shopModalOpen = true"
              >
                <span aria-hidden="true">🎁</span>
                <span>{{ t('rewards.cards.unopenedPackPill', { count: overview.wallet.unopened_packs }) }}</span>
              </button>

              <!-- Independent Pack Shop / Opening Hub Window Trigger -->
              <button
                v-if="overview?.enabled"
                type="button"
                data-test="cards-open-shop-btn"
                class="relative inline-flex items-center gap-1.5 rounded-xl bg-gradient-to-r from-amber-600 via-amber-500 to-orange-500 px-3 py-1.5 text-xs font-bold text-white shadow-sm transition-all hover:brightness-105"
                @click="shopModalOpen = true"
              >
                <span aria-hidden="true">💎</span>
                <span>{{ t('rewards.cards.shopWindowBtn') }}</span>
                <span
                  v-if="overview.wallet.salvageable_copies > 0"
                  class="flex h-4 min-w-[16px] items-center justify-center rounded-full bg-rose-600 px-1 font-mono text-[10px] font-bold text-white shadow"
                >
                  ♻
                </span>
              </button>

              <button
                type="button"
                class="inline-flex items-center justify-center rounded-xl border border-stone-300/80 bg-white/80 px-2.5 py-1.5 text-xs font-medium text-stone-700 transition-colors hover:bg-white disabled:opacity-50 dark:border-slate-700 dark:bg-slate-800/80 dark:text-slate-200 dark:hover:bg-slate-800"
                :disabled="loading"
                @click="loadAlbum(false)"
              >
                {{ t('rewards.common.refresh') }}
              </button>

              <button
                v-if="isModal"
                type="button"
                data-test="album-close-btn"
                class="inline-flex h-8 w-8 items-center justify-center rounded-xl border border-stone-300/80 bg-white/80 text-sm font-bold text-stone-600 transition-colors hover:bg-stone-100 hover:text-stone-900 dark:border-slate-700 dark:bg-slate-800/80 dark:text-slate-300 dark:hover:bg-slate-700 dark:hover:text-white"
                :aria-label="t('rewards.cards.closeModal')"
                @click="emit('close')"
              >
                ✕
              </button>
            </div>
          </header>

          <!-- Mobile Horizontal Bookmark Bar -->
          <div class="flex shrink-0 items-center gap-1.5 overflow-x-auto border-b border-stone-200/80 px-3 py-2 lg:hidden dark:border-slate-800">
            <button
              v-for="tab in bookTabs"
              :key="tab.key"
              type="button"
              class="inline-flex shrink-0 items-center gap-1.5 rounded-lg px-2.5 py-1 text-xs font-semibold transition-colors"
              :class="
                activeTab === tab.key
                  ? 'bg-amber-600 text-white shadow-sm'
                  : 'bg-stone-200/70 text-stone-700 dark:bg-slate-800 dark:text-slate-300'
              "
              @click="switchTab(tab.key)"
            >
              <span>{{ tab.label }}</span>
              <span
                v-if="tab.badge && tab.badge > 0"
                class="rounded-full bg-rose-500 px-1.5 py-0.2 font-mono text-[10px] text-white"
              >
                {{ tab.badge }}
              </span>
            </button>
          </div>

          <!-- Disabled State -->
          <div
            v-if="overview && !overview.enabled"
            class="flex flex-1 flex-col items-center justify-center p-10 text-center"
          >
            <p class="text-base font-medium text-stone-900 dark:text-white">{{ t('rewards.common.disabledTitle') }}</p>
            <p class="mt-1 text-sm text-stone-500 dark:text-slate-400">{{ t('rewards.common.disabledDesc') }}</p>
          </div>

          <!-- Main Book Pages (Renders Full Book Frame Immediately — Zero Grey Flash!) -->
          <div v-else class="album-body">
            <!-- ==================== TAB 1: GALLERY (Fixed Two-Page Spread!) ==================== -->
            <div v-if="activeTab === 'gallery'" class="flex h-full min-h-0 flex-col">
              <!-- Compact Series Ribbon + Inline Filters (Immediate Static Fallback While Hydrating) -->
              <div class="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-stone-200/80 px-4 py-2 dark:border-slate-800/90">
                <div class="flex flex-wrap items-center gap-1.5">
                  <button
                    v-for="s in displaySeriesList"
                    :key="s.series_key"
                    type="button"
                    class="inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-semibold transition-all"
                    :class="
                      activeSeriesKey === s.series_key
                        ? 'border-amber-600 bg-stone-900 text-amber-100 shadow-sm dark:border-amber-400 dark:bg-amber-500/20 dark:text-amber-200'
                        : 'border-stone-300/70 bg-white/75 text-stone-700 hover:bg-white dark:border-slate-700 dark:bg-slate-800/70 dark:text-slate-300'
                    "
                    @click="selectSeries(s.series_key)"
                  >
                    <span>{{ s.name }}</span>
                    <span class="font-mono text-[10px] opacity-80">
                      {{ s.hydrated ? `${s.owned}/${s.total}` : `–/${s.total}` }}
                    </span>
                  </button>
                </div>

                <div class="flex flex-wrap items-center gap-1">
                  <button
                    v-for="f in ownedFilters"
                    :key="f.key"
                    type="button"
                    class="rounded-full px-2.5 py-0.5 text-[11px] font-medium transition-colors"
                    :class="
                      ownedFilter === f.key
                        ? 'bg-stone-900 text-amber-50 dark:bg-amber-400 dark:text-slate-950'
                        : 'bg-stone-200/70 text-stone-600 hover:bg-stone-300/70 dark:bg-slate-800 dark:text-slate-300'
                    "
                    @click="setOwnedFilter(f.key)"
                  >
                    {{ f.label }}
                  </button>
                  <span class="mx-0.5 h-3 w-px bg-stone-300 dark:bg-slate-700" aria-hidden="true" />
                  <button
                    type="button"
                    class="rounded-full px-2 py-0.5 text-[11px] font-medium"
                    :class="!rarityFilter ? 'bg-amber-500/20 text-amber-800 dark:text-amber-200' : 'text-stone-500 hover:bg-stone-200/70 dark:text-slate-400 dark:hover:bg-slate-800'"
                    @click="setRarityFilter('')"
                  >
                    {{ t('rewards.cards.filterAll') }}
                  </button>
                  <button
                    v-for="r in RARITY_ORDER"
                    :key="r"
                    type="button"
                    class="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium"
                    :class="rarityFilter === r ? 'bg-amber-500/20 text-amber-800 dark:text-amber-200' : 'text-stone-500 hover:bg-stone-200/70 dark:text-slate-400 dark:hover:bg-slate-800'"
                    @click="setRarityFilter(rarityFilter === r ? '' : r)"
                  >
                    <span class="h-1.5 w-1.5 rounded-full" :class="rarityDotClass(r)" />
                    <span>{{ rarityTagShort(r) }}</span>
                  </button>
                </div>
              </div>

              <!-- Smooth-Scrolling Unified Card Gallery (Inside Fixed Album Frame) -->
              <div
                ref="galleryScrollRef"
                class="album-gallery-scroll relative flex-1 min-h-0 overflow-y-auto overscroll-contain px-4 py-4 sm:px-5"
              >
                <!-- Initial Cold Hydration Placeholder: Archival '?' Mystery Card Slots (Zero Grey Box Flash) -->
                <div
                  v-if="isColdLoading"
                  class="album-card-grid"
                  data-test="cards-loading-spread"
                >
                  <div
                    v-for="slot in 8"
                    :key="`sk-${slot}`"
                    class="album-card-slot"
                  >
                    <div class="album-mystery-slot">
                      <span class="album-mystery-code">{{ activeSeriesPrefix }}-0{{ slot }}</span>
                      <span class="album-mystery-q">?</span>
                      <span class="album-mystery-foot">{{ t('rewards.cards.unownedLabel') }}</span>
                    </div>
                  </div>
                </div>

                <!-- Hydrated Scrollable Card Grid (Owned First -> Rarity High to Low) -->
                <div
                  v-else-if="filteredSeriesCards.length > 0"
                  class="album-card-grid"
                  data-test="cards-binder-grid"
                >
                  <div
                    v-for="card in filteredSeriesCards"
                    :key="card.card_id"
                    :data-card-id="card.card_id"
                    class="album-card-slot"
                  >
                    <div
                      class="album-card-holder"
                      @pointerenter="warmOwnedCardIntro(card, 'high')"
                      @focusin="warmOwnedCardIntro(card, 'high')"
                    >
                      <CollectibleCard
                        :card="card"
                        :owned="Boolean(overview?.owned[card.card_id])"
                        :is-holo="Boolean(overview?.owned[card.card_id]?.is_holo)"
                        :count="overview?.owned[card.card_id]?.count || 0"
                        :is-new="unreadCardIdSet.has(card.card_id)"
                        :series-label="seriesNameByKey[card.series_key]"
                        :assets-base-url="overview?.card_assets_base_url || ''"
                        :compact="true"
                        :eager="true"
                        :highlight="highlightedCardId === card.card_id"
                        @select="onSelectBinderCard(card)"
                      />
                    </div>
                  </div>
                </div>

                <div
                  v-else
                  class="flex h-full min-h-[320px] items-center justify-center text-sm text-stone-400 dark:text-slate-500"
                >
                  {{ t('rewards.cards.bookEmptyPage') }}
                </div>
              </div>

              <!-- Slim Gallery Summary Bar (No Mechanical Pagination) -->
              <footer class="flex shrink-0 items-center justify-between border-t border-stone-200/80 px-4 py-2 text-xs text-stone-600 dark:border-slate-800 dark:text-slate-400">
                <div class="flex items-center gap-2">
                  <span class="font-mono text-[11px]">
                    {{ activeSeriesObj?.name || activeSeriesFallbackName }} · {{ filteredOwnedCount }} / {{ filteredSeriesCards.length }}
                  </span>
                  <button
                    v-if="(overview?.unread_count || 0) > 0"
                    type="button"
                    class="inline-flex items-center gap-1 rounded-full bg-indigo-500/15 px-2 py-0.5 text-[11px] font-semibold text-indigo-700 hover:bg-indigo-500/25 dark:text-indigo-300"
                    @click="switchTab('drops')"
                  >
                    ✨ {{ overview?.unread_count }}
                  </button>
                </div>

                <span v-if="overview?.enabled" class="font-mono text-[11px] text-stone-400 dark:text-slate-500">
                  {{ overview.progress.owned }} / {{ overview.progress.total }} · {{ overview.progress.percent.toFixed(0) }}%
                </span>
              </footer>
            </div>

            <!-- ==================== TAB 2: FRONTISPIECE SHOWCASE ==================== -->
            <div v-else-if="activeTab === 'showcase' && overview" class="album-gallery-scroll relative flex-1 min-h-0 overflow-y-auto overscroll-contain px-4 py-4 sm:px-6" data-test="cards-showcase-spread">
              <div class="relative z-[1] grid gap-5 lg:grid-cols-2 lg:gap-10">
                <!-- Left Page: Collector Honor Plaque + Interactive Quick-Pin Shelf -->
                <div class="flex flex-col gap-4">
                  <!-- Top: Collector Honor Plaque -->
                  <div class="rounded-2xl border border-amber-500/30 bg-gradient-to-br from-[#2a2118] via-[#1c1a22] to-[#131826] p-5 text-amber-50 shadow-md">
                    <div class="flex items-center justify-between gap-2">
                      <span class="inline-flex items-center gap-1.5 rounded-full border border-amber-400/35 bg-amber-400/12 px-2.5 py-0.5 font-mono text-[10px] font-bold tracking-[0.16em] text-amber-200">
                        ✦ ARCHIVE FRONTISPIECE
                      </span>
                      <span class="rounded-full bg-amber-400/20 px-2.5 py-0.5 text-[11px] font-bold text-amber-200">
                        {{ collectorRankTitle }}
                      </span>
                    </div>

                    <h3 class="mt-3 text-lg font-bold tracking-tight text-white">
                      {{ t('rewards.cards.bookCoverTitle') }}
                    </h3>
                    <p class="mt-1 text-xs leading-relaxed text-slate-300/90">
                      {{ t('rewards.cards.bookCoverSubtitle') }}
                    </p>

                    <!-- Dual Progress Bars -->
                    <div class="mt-4 grid grid-cols-2 gap-2.5">
                      <div class="rounded-xl border border-white/10 bg-white/[0.06] p-2.5">
                        <div class="flex items-center justify-between text-[10.5px] text-slate-300">
                          <span>{{ t('rewards.cards.progressTotal') }}</span>
                          <span class="font-mono text-amber-200">{{ overview.progress.percent.toFixed(0) }}%</span>
                        </div>
                        <div class="mt-1 font-mono text-base font-bold text-white">
                          {{ overview.progress.owned }}<span class="text-xs text-slate-400"> / {{ overview.progress.total }}</span>
                        </div>
                        <div class="mt-1.5 h-1.5 overflow-hidden rounded-full bg-white/10">
                          <div
                            class="h-full rounded-full bg-gradient-to-r from-amber-400 to-orange-400"
                            :style="{ width: `${Math.min(100, overview.progress.percent)}%` }"
                          />
                        </div>
                      </div>
                      <div class="rounded-xl border border-white/10 bg-white/[0.06] p-2.5">
                        <div class="flex items-center justify-between text-[10.5px] text-slate-300">
                          <span>✦ {{ t('rewards.cards.progressHolo') }}</span>
                          <span class="font-mono text-cyan-200">{{ overview.progress.holo_percent.toFixed(0) }}%</span>
                        </div>
                        <div class="mt-1 font-mono text-base font-bold text-cyan-100">
                          {{ overview.progress.holo_owned }}<span class="text-xs text-slate-400"> / {{ overview.progress.total }}</span>
                        </div>
                        <div class="mt-1.5 h-1.5 overflow-hidden rounded-full bg-white/10">
                          <div
                            class="h-full rounded-full bg-gradient-to-r from-cyan-400 via-fuchsia-400 to-amber-300"
                            :style="{ width: `${Math.min(100, overview.progress.holo_percent)}%` }"
                          />
                        </div>
                      </div>
                    </div>

                    <!-- Series Mastery Stamp Ribbon -->
                    <div class="mt-3.5 flex flex-wrap gap-1.5 border-t border-white/10 pt-3">
                      <button
                        v-for="s in overview.series"
                        :key="s.series_key"
                        type="button"
                        class="inline-flex items-center gap-1 rounded-lg border border-white/12 bg-white/[0.05] px-2 py-1 text-[10.5px] text-slate-200 transition-colors hover:border-amber-400/45 hover:bg-amber-400/15"
                        @click="jumpToSeries(s.series_key)"
                      >
                        <span class="truncate max-w-[78px]">{{ s.name }}</span>
                        <span class="font-mono text-[10px] text-amber-300">{{ s.owned }}/{{ s.total }}</span>
                      </button>
                    </div>
                  </div>

                  <!-- Bottom: Interactive Quick-Pin Shelf (Eliminates Lower Dead Space) -->
                  <div class="flex flex-1 flex-col rounded-2xl border border-stone-200/90 bg-white/80 p-4 shadow-sm dark:border-slate-800 dark:bg-slate-900/65">
                    <div class="flex items-center justify-between gap-2">
                      <div>
                        <h4 class="text-xs font-bold text-stone-900 dark:text-amber-50">
                          📌 {{ t('rewards.cards.showcaseQuickPinTitle') }}
                        </h4>
                        <p class="mt-0.5 text-[10.5px] text-stone-500 dark:text-slate-400">
                          {{ t('rewards.cards.showcaseQuickPinHint') }}
                        </p>
                      </div>
                      <button
                        type="button"
                        class="shrink-0 rounded-lg border border-stone-300/80 bg-white px-2 py-1 text-[10.5px] font-semibold text-stone-700 hover:bg-stone-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                        @click="activeTab = 'gallery'"
                      >
                        {{ t('rewards.cards.bookTabGallery') }} →
                      </button>
                    </div>

                    <div v-if="quickPinCandidates.length > 0" class="mt-3 grid grid-cols-2 gap-2">
                      <button
                        v-for="cand in quickPinCandidates"
                        :key="cand.card.card_id"
                        type="button"
                        class="group flex items-center gap-2 rounded-xl border p-1.5 text-left transition-all"
                        :class="
                          cand.isPinned
                            ? 'border-amber-400/80 bg-amber-50/90 dark:border-amber-500/60 dark:bg-amber-950/35'
                            : 'border-stone-200/80 bg-stone-50/70 hover:border-amber-300 hover:bg-white dark:border-slate-700/80 dark:bg-slate-800/60 dark:hover:border-amber-500/40'
                        "
                        :disabled="busy"
                        @click="toggleShowcase(cand.card.card_id)"
                      >
                        <img
                          :src="resolveCardAssetUrl(cand.card.image_key, '384', { baseUrl: overview.card_assets_base_url, imageVersion: cand.card.image_version })"
                          :alt="cand.card.name"
                          referrerpolicy="no-referrer"
                          class="h-11 w-8 shrink-0 rounded-lg object-cover ring-1 ring-black/10"
                        />
                        <div class="min-w-0 flex-1">
                          <div class="flex items-center gap-1">
                            <span class="h-1.5 w-1.5 shrink-0 rounded-full" :class="rarityDotClass(cand.card.rarity)" />
                            <span class="truncate text-[11px] font-semibold text-stone-900 dark:text-white">{{ cand.card.name }}</span>
                          </div>
                          <div class="mt-0.5 flex items-center justify-between gap-1">
                            <span class="truncate font-mono text-[9.5px] text-stone-500 dark:text-slate-400">
                              {{ rarityTagShort(cand.card.rarity) }}<template v-if="cand.owned.is_holo"> ✦</template>
                            </span>
                            <span
                              class="shrink-0 whitespace-nowrap rounded px-1.5 py-0.5 text-[9.5px] font-bold"
                              :class="
                                cand.isPinned
                                  ? 'bg-amber-500/20 text-amber-800 dark:text-amber-200'
                                  : 'bg-stone-200/80 text-stone-700 group-hover:bg-amber-500 group-hover:text-white dark:bg-slate-700 dark:text-slate-200'
                              "
                            >
                              {{ cand.isPinned ? t('rewards.cards.showcasePinnedTag') : `+ ${t('rewards.cards.showcasePinAction')}` }}
                            </span>
                          </div>
                        </div>
                      </button>
                    </div>

                    <div
                      v-else
                      class="mt-3 flex flex-1 items-center justify-center rounded-xl border border-dashed border-stone-300/80 p-4 text-center text-xs text-stone-500 dark:border-slate-700 dark:text-slate-400"
                    >
                      {{ t('rewards.cards.showcaseQuickPinEmpty') }}
                    </div>
                  </div>
                </div>

                <!-- Right Page: 3 Museum Pedestals + Active Exhibit Spotlight Dossier -->
                <div class="flex flex-col gap-4">
                  <!-- Top: 3 Illuminated Pedestal Slots (Always Renders All 3 Numbered Pedestals) -->
                  <div class="rounded-2xl border border-amber-500/25 bg-gradient-to-b from-[#f8f2e4]/90 to-[#f2ead8]/65 p-4 shadow-inner dark:border-slate-800 dark:from-slate-900/80 dark:to-slate-950/80">
                    <div class="flex items-center justify-between">
                      <h4 class="text-sm font-bold text-stone-900 dark:text-amber-50">
                        🏆 {{ t('rewards.cards.showcaseTitle') }}
                      </h4>
                      <span class="rounded-full border border-amber-500/30 bg-amber-500/10 px-2.5 py-0.5 font-mono text-[11px] font-bold text-amber-800 dark:text-amber-200">
                        {{ showcaseItems.length }} / 3
                      </span>
                    </div>

                    <div class="mt-3.5 grid grid-cols-1 gap-3.5 sm:grid-cols-3">
                      <div
                        v-for="slot in showcaseSlots"
                        :key="slot.index"
                        class="showcase-pedestal flex flex-col items-center rounded-2xl p-2 transition-all"
                        :class="[
                          slot.item
                            ? activeShowcaseItem?.card.card_id === slot.item.card.card_id
                              ? 'is-selected ring-2 ring-amber-500/85 bg-amber-50/75 shadow-md dark:bg-amber-950/25'
                              : 'bg-white/75 ring-1 ring-stone-300/75 hover:ring-amber-400/70 dark:bg-slate-900/70 dark:ring-slate-700/80'
                            : 'border border-dashed border-stone-300/90 bg-stone-100/50 dark:border-slate-700 dark:bg-slate-900/40',
                        ]"
                      >
                        <template v-if="slot.item">
                          <div
                            class="w-full"
                            @pointerenter="warmOwnedCardIntro(slot.item.card, 'high')"
                            @focusin="warmOwnedCardIntro(slot.item.card, 'high')"
                          >
                            <CollectibleCard
                              :card="slot.item.card"
                              :owned="true"
                              :is-holo="slot.item.owned.is_holo"
                              :count="slot.item.owned.count"
                              :series-label="seriesNameByKey[slot.item.card.series_key]"
                              :assets-base-url="overview.card_assets_base_url"
                              :compact="true"
                              :eager="true"
                              @select="selectShowcaseSpotlight(slot.item.card.card_id)"
                            />
                          </div>
                          <!-- Brass Pedestal Nameplate -->
                          <button
                            type="button"
                            class="mt-2 flex w-full items-center justify-between rounded-lg border border-amber-500/30 bg-gradient-to-r from-amber-100/80 via-amber-50 to-amber-100/80 px-2 py-1 text-[10px] font-bold text-amber-950 dark:border-amber-500/25 dark:from-amber-950/60 dark:via-slate-900 dark:to-amber-950/60 dark:text-amber-200"
                            @click="selectShowcaseSpotlight(slot.item.card.card_id)"
                          >
                            <span class="font-mono">NO.0{{ slot.index + 1 }}</span>
                            <span class="truncate pl-1.5">{{ slot.item.card.code }}</span>
                          </button>
                        </template>

                        <!-- Empty Numbered Pedestal -->
                        <button
                          v-else
                          type="button"
                          class="flex aspect-[3/4.25] w-full flex-col items-center justify-center rounded-xl px-3 text-center text-stone-400 transition-colors hover:text-amber-700 dark:text-slate-500 dark:hover:text-amber-300"
                          @click="activeTab = 'gallery'"
                        >
                          <span class="flex h-10 w-10 items-center justify-center rounded-full border border-dashed border-current text-lg font-semibold">+</span>
                          <span class="mt-2 font-mono text-[10.5px] font-bold">NO.0{{ slot.index + 1 }}</span>
                          <span class="mt-1 text-[10.5px] font-medium">{{ t('rewards.cards.showcaseEmptySlotTitle') }}</span>
                          <span class="mt-0.5 text-[10px] opacity-75">{{ t('rewards.cards.showcaseEmptySlotHint') }}</span>
                        </button>
                      </div>
                    </div>
                  </div>

                  <!-- Bottom: Active Exhibit Spotlight Dossier (Fills Lower Right Page Purposefully) -->
                  <div
                    v-if="activeShowcaseItem"
                    class="flex flex-1 flex-col justify-between rounded-2xl border border-stone-200/90 bg-white/85 p-4 shadow-sm dark:border-slate-800 dark:bg-slate-900/70"
                    data-test="showcase-spotlight-panel"
                  >
                    <div class="flex flex-wrap items-start justify-between gap-2 border-b border-stone-200/70 pb-3 dark:border-slate-800">
                      <div class="min-w-0">
                        <div class="flex flex-wrap items-center gap-1.5">
                          <span class="font-mono text-[10px] font-bold uppercase tracking-wider text-amber-700 dark:text-amber-300">
                            {{ t('rewards.cards.showcaseSpotlightTitle') }}
                          </span>
                          <span class="rounded bg-stone-100 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-stone-600 dark:bg-slate-800 dark:text-slate-300">
                            {{ activeShowcaseItem.card.code }}
                          </span>
                          <span
                            v-if="activeShowcaseItem.owned.is_holo"
                            class="rounded bg-amber-500/15 px-1.5 py-0.5 text-[10px] font-bold text-amber-700 dark:text-amber-300"
                          >
                            ✦ {{ t('rewards.cards.holoEdition') }}
                          </span>
                        </div>
                        <h5 class="mt-1 text-base font-bold text-stone-900 dark:text-white">
                          {{ activeShowcaseItem.card.name }}
                          <span class="ml-1.5 text-xs font-normal text-stone-500 dark:text-slate-400">
                            · {{ seriesNameByKey[activeShowcaseItem.card.series_key] }}
                          </span>
                        </h5>
                      </div>

                      <span class="inline-flex items-center gap-1.5 rounded-full border border-stone-200/90 bg-stone-50 px-2.5 py-1 text-[11px] font-bold text-stone-700 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200">
                        <span class="h-2 w-2 rounded-full" :class="rarityDotClass(activeShowcaseItem.card.rarity)" />
                        {{ t(`rewards.cards.rarity.${activeShowcaseItem.card.rarity}`) }}
                      </span>
                    </div>

                    <!-- Lore Quote -->
                    <blockquote class="my-3 rounded-xl border border-amber-500/20 bg-stone-50/90 px-3.5 py-2.5 text-xs italic leading-relaxed text-stone-700 dark:border-amber-500/15 dark:bg-slate-800/60 dark:text-slate-200">
                      「{{ activeShowcaseItem.card.lore }}」
                    </blockquote>

                    <!-- Metadata Strip + Direct Actions -->
                    <div class="flex flex-wrap items-center justify-between gap-3">
                      <div class="flex flex-wrap items-center gap-3 text-[11px] text-stone-500 dark:text-slate-400">
                        <span>
                          {{ t('rewards.cards.back.ownedCount') }}:
                          <strong class="font-mono text-stone-800 dark:text-white">×{{ activeShowcaseItem.owned.count }}</strong>
                        </span>
                        <span v-if="activeShowcaseItem.owned.first_source">
                          {{ t('rewards.cards.back.source') }}:
                          <strong class="text-stone-800 dark:text-white">{{ formatSource(activeShowcaseItem.owned.first_source) }}</strong>
                        </span>
                        <span v-if="activeShowcaseItem.owned.first_obtained_at">
                          {{ t('rewards.cards.back.firstObtained') }}:
                          <strong class="font-mono text-stone-800 dark:text-white">{{ formatShortTime(activeShowcaseItem.owned.first_obtained_at) }}</strong>
                        </span>
                      </div>

                      <div class="flex flex-wrap items-center gap-1.5">
                        <button
                          type="button"
                          class="rounded-xl bg-stone-900 px-3 py-1.5 text-xs font-semibold text-white transition-colors hover:bg-stone-800 dark:bg-amber-500 dark:text-slate-950 dark:hover:bg-amber-400"
                          @click="openCardInspect(activeShowcaseItem.card.card_id)"
                        >
                          ✦ {{ t('rewards.cards.showcaseInspect3dBtn') }}
                        </button>
                        <button
                          v-if="!activeShowcaseItem.owned.is_holo"
                          type="button"
                          class="rounded-xl border border-amber-400/70 bg-amber-50 px-3 py-1.5 text-xs font-semibold text-amber-800 transition-colors hover:bg-amber-100 disabled:opacity-45 dark:border-amber-600/60 dark:bg-amber-950/40 dark:text-amber-200"
                          :disabled="busy || overview.wallet.shards < (overview.pricing.holo_upgrade_shards[activeShowcaseItem.card.rarity] || 0)"
                          @click="handleUpgradeHolo(activeShowcaseItem.card.card_id)"
                        >
                          {{ t('rewards.cards.upgradeHoloBtn', { shards: overview.pricing.holo_upgrade_shards[activeShowcaseItem.card.rarity] || 0 }) }}
                        </button>
                        <button
                          type="button"
                          class="rounded-xl border border-stone-300/80 bg-white px-2.5 py-1.5 text-xs font-medium text-stone-600 transition-colors hover:bg-stone-100 disabled:opacity-45 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300"
                          :disabled="busy"
                          @click="toggleShowcase(activeShowcaseItem.card.card_id)"
                        >
                          {{ t('rewards.cards.removeFromShowcase') }}
                        </button>
                      </div>
                    </div>
                  </div>

                  <!-- Empty Showcase Guide Card -->
                  <div
                    v-else
                    class="flex flex-1 flex-col items-center justify-center rounded-2xl border border-stone-200/90 bg-white/80 p-5 text-center dark:border-slate-800 dark:bg-slate-900/65"
                  >
                    <h5 class="text-sm font-bold text-stone-900 dark:text-white">{{ t('rewards.cards.showcaseEmptyGuideTitle') }}</h5>
                    <p class="mt-1.5 max-w-md text-xs leading-relaxed text-stone-500 dark:text-slate-400">
                      {{ t('rewards.cards.showcaseEmptyGuideDesc') }}
                    </p>
                    <div class="mt-4 flex flex-wrap items-center justify-center gap-2">
                      <button
                        type="button"
                        class="rounded-xl bg-stone-900 px-3.5 py-1.5 text-xs font-semibold text-white hover:bg-stone-800 dark:bg-amber-500 dark:text-slate-950"
                        @click="activeTab = 'gallery'"
                      >
                        📖 {{ t('rewards.cards.bookTabGallery') }}
                      </button>
                      <button
                        type="button"
                        class="rounded-xl border border-amber-400/70 bg-amber-50 px-3.5 py-1.5 text-xs font-semibold text-amber-800 hover:bg-amber-100 dark:border-amber-600/50 dark:bg-amber-950/35 dark:text-amber-200"
                        @click="shopModalOpen = true"
                      >
                        💎 {{ t('rewards.cards.shopWindowBtn') }}
                      </button>
                    </div>
                  </div>
                </div>
              </div>
            </div>

            <!-- ==================== TAB 3: RECENT DROPS ==================== -->
            <div v-else-if="activeTab === 'drops' && overview" class="album-gallery-scroll relative flex-1 min-h-0 overflow-y-auto overscroll-contain p-5 sm:p-6" data-test="cards-recent-drops-strip">
              <div class="flex flex-wrap items-center justify-between gap-3 border-b border-stone-200/80 pb-4 dark:border-slate-800">
                <div>
                  <h3 class="text-base font-bold text-stone-900 dark:text-amber-50">
                    {{
                      overview.unread_count > 0
                        ? t('rewards.cards.recentBannerTitle', { count: overview.unread_count })
                        : t('rewards.cards.recentDropsTitle')
                    }}
                  </h3>
                  <p v-if="overview.recent_drops.length === 0" class="mt-1 text-xs text-stone-500 dark:text-slate-400">
                    {{ t('rewards.cards.recentBannerEmpty') }}
                  </p>
                </div>

                <div v-if="overview.unread_count > 0" class="flex flex-wrap items-center gap-2">
                  <button
                    type="button"
                    data-test="cards-replay-btn"
                    class="rounded-xl bg-amber-600 px-3.5 py-1.5 text-xs font-semibold text-white shadow-sm transition-colors hover:bg-amber-700"
                    @click="openUnreadReplay"
                  >
                    ▶ {{ t('rewards.cards.replayReveal') }} ({{ unreadDrops.length }})
                  </button>
                  <button
                    type="button"
                    data-test="cards-mark-seen-btn"
                    class="rounded-xl border border-stone-300 bg-white px-3 py-1.5 text-xs font-medium text-stone-700 hover:bg-stone-50 disabled:opacity-45 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                    :disabled="busy"
                    @click="handleMarkSeen"
                  >
                    {{ t('rewards.cards.markAllSeen') }}
                  </button>
                </div>
              </div>

              <div v-if="overview.recent_drops.length > 0" class="mt-4 grid gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
                <button
                  v-for="drop in overview.recent_drops"
                  :key="drop.event_id"
                  type="button"
                  data-test="cards-drop-item"
                  :data-event-id="drop.event_id"
                  class="flex items-center justify-between gap-3 rounded-xl border p-3 text-left text-xs transition-all hover:-translate-y-0.5"
                  :class="
                    drop.is_unread
                      ? 'border-indigo-400/70 bg-indigo-50/70 shadow-sm dark:border-indigo-700 dark:bg-indigo-950/35'
                      : 'border-stone-200/80 bg-white/80 dark:border-slate-800 dark:bg-slate-900/60'
                  "
                  @click="inspectDrop(drop)"
                >
                  <div class="flex min-w-0 items-center gap-2.5">
                    <span class="h-2.5 w-2.5 shrink-0 rounded-full" :class="rarityDotClass(catalogById[drop.card_id]?.rarity)" />
                    <div class="min-w-0">
                      <div class="flex items-center gap-1.5">
                        <span class="truncate font-semibold text-stone-900 dark:text-white">
                          {{ catalogById[drop.card_id]?.name || drop.card_id }}
                        </span>
                        <span v-if="drop.is_new && drop.is_unread" data-test="cards-drop-new-badge" class="rounded bg-emerald-500/15 px-1 text-[9.5px] font-bold text-emerald-700 dark:text-emerald-300">NEW</span>
                        <span v-if="drop.is_holo" class="rounded bg-amber-500/15 px-1 text-[9.5px] font-bold text-amber-700 dark:text-amber-300">✦</span>
                      </div>
                      <div class="mt-0.5 text-[10.5px] text-stone-500 dark:text-slate-400">
                        {{ formatSource(drop.source) }} · {{ formatShortTime(drop.created_at) }}
                      </div>
                    </div>
                  </div>
                  <span v-if="drop.shards_awarded > 0" class="shrink-0 font-mono text-[11px] font-semibold text-amber-600 dark:text-amber-300">
                    +{{ drop.shards_awarded }} 💎
                  </span>
                </button>
              </div>
            </div>

            <!-- ==================== TAB 4: COLLECTION PROGRESS ==================== -->
            <div v-else-if="activeTab === 'progress' && overview" class="album-gallery-scroll relative flex-1 min-h-0 overflow-y-auto overscroll-contain p-5 sm:p-6">
              <div class="grid gap-5 lg:grid-cols-2">
                <!-- Overall + Holo Bars -->
                <div class="space-y-4 rounded-2xl border border-stone-200/80 bg-white/80 p-5 dark:border-slate-800 dark:bg-slate-900/60">
                  <div>
                    <div class="flex items-baseline justify-between text-xs">
                      <span class="font-semibold text-stone-800 dark:text-slate-100">{{ t('rewards.cards.progressTotal') }}</span>
                      <span class="font-mono font-bold text-primary-600 dark:text-primary-400" data-test="cards-progress-percent">
                        {{ overview.progress.owned }} / {{ overview.progress.total }} · {{ overview.progress.percent.toFixed(1) }}%
                      </span>
                    </div>
                    <div class="mt-2 h-2.5 overflow-hidden rounded-full bg-stone-200/80 dark:bg-slate-800">
                      <div
                        class="h-full rounded-full bg-gradient-to-r from-primary-500 to-cyan-500 transition-all duration-500"
                        :style="{ width: `${Math.min(100, overview.progress.percent)}%` }"
                      />
                    </div>
                  </div>

                  <div>
                    <div class="flex items-baseline justify-between text-xs">
                      <span class="font-semibold text-stone-800 dark:text-slate-100">✦ {{ t('rewards.cards.progressHolo') }}</span>
                      <span class="font-mono font-bold text-amber-600 dark:text-amber-400">
                        {{ overview.progress.holo_owned }} / {{ overview.progress.total }} · {{ overview.progress.holo_percent.toFixed(1) }}%
                      </span>
                    </div>
                    <div class="mt-2 h-2.5 overflow-hidden rounded-full bg-stone-200/80 dark:bg-slate-800">
                      <div
                        class="h-full rounded-full bg-gradient-to-r from-amber-400 via-fuchsia-500 to-cyan-400 transition-all duration-500"
                        :style="{ width: `${Math.min(100, overview.progress.holo_percent)}%` }"
                      />
                    </div>
                  </div>

                  <div class="space-y-2 border-t border-stone-200/70 pt-3.5 dark:border-slate-800">
                    <div
                      v-for="r in RARITY_ORDER"
                      :key="r"
                      class="flex items-center justify-between text-xs"
                    >
                      <span class="inline-flex items-center gap-2 text-stone-700 dark:text-slate-200">
                        <span class="h-2.5 w-2.5 rounded-full" :class="rarityDotClass(r)" />
                        <span>{{ t(`rewards.cards.rarity.${r}`) }}</span>
                      </span>
                      <span class="font-mono font-semibold text-stone-900 dark:text-white">
                        {{ overview.progress.by_rarity[r]?.owned ?? 0 }} / {{ overview.progress.by_rarity[r]?.total ?? 0 }}
                      </span>
                    </div>
                  </div>
                </div>

                <!-- Per-Series Progress + Odds Link -->
                <div class="flex flex-col justify-between space-y-4 rounded-2xl border border-stone-200/80 bg-white/80 p-5 dark:border-slate-800 dark:bg-slate-900/60">
                  <div class="space-y-3">
                    <div v-for="s in overview.series" :key="s.series_key" class="space-y-1">
                      <div class="flex items-center justify-between text-xs">
                        <button
                          type="button"
                          class="font-semibold text-stone-800 hover:text-amber-700 dark:text-slate-100 dark:hover:text-amber-300"
                          @click="jumpToSeries(s.series_key)"
                        >
                          {{ s.name }}
                        </button>
                        <span class="font-mono text-[11px] text-stone-500 dark:text-slate-400">
                          {{ s.owned }} / {{ s.total }} ({{ s.percent.toFixed(0) }}%)
                        </span>
                      </div>
                      <div class="h-2 overflow-hidden rounded-full bg-stone-200/80 dark:bg-slate-800">
                        <div
                          class="h-full rounded-full bg-gradient-to-r from-amber-500 to-orange-500"
                          :style="{ width: `${Math.min(100, s.percent)}%` }"
                        />
                      </div>
                    </div>
                  </div>

                  <div class="flex items-center justify-between border-t border-stone-200/70 pt-3 dark:border-slate-800">
                    <span class="text-xs text-stone-500 dark:text-slate-400">
                      💎 {{ overview.wallet.shards }} {{ t('rewards.cards.shardsLabel') }}
                    </span>
                    <button
                      type="button"
                      class="inline-flex items-center gap-1 rounded-lg border border-stone-300/80 bg-white px-3 py-1 text-xs font-medium text-stone-700 hover:bg-stone-50 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-200"
                      @click="oddsModalOpen = true"
                    >
                      📊 {{ t('rewards.cards.oddsBtn') }}
                    </button>
                  </div>
                </div>
              </div>
            </div>

            <!-- Fallback Loading State for non-gallery tabs during cold hydration (Zero Dimension Shift) -->
            <div v-else class="flex flex-1 items-center justify-center p-8 text-xs text-stone-400 dark:text-slate-500">
              {{ t('rewards.common.loading') }}
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- ==================== INDEPENDENT WINDOW: SHARD WORKSHOP & PACK SHOP ==================== -->
    <Teleport to="body">
      <div
        v-if="shopModalOpen && overview"
        class="fixed inset-0 z-[60] flex items-center justify-center bg-slate-950/70 p-4 backdrop-blur-sm"
        data-test="cards-shop-window"
        @click.self="shopModalOpen = false"
      >
        <div class="max-h-[90vh] w-full max-w-3xl overflow-y-auto rounded-3xl border border-amber-500/25 bg-white p-6 shadow-2xl dark:border-slate-700 dark:bg-dark-900">
          <div class="flex flex-wrap items-start justify-between gap-3 border-b border-gray-100 pb-4 dark:border-dark-700">
            <div>
              <h3 class="text-base font-bold text-gray-900 dark:text-white">
                💎 {{ t('rewards.cards.shopWindowTitle') }}
              </h3>
              <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">
                {{ t('rewards.cards.workshopSubtitle') }}
              </p>
            </div>
            <div class="flex items-center gap-2">
              <span class="rounded-full bg-amber-50 px-3 py-1 font-mono text-xs font-bold text-amber-700 dark:bg-amber-950/40 dark:text-amber-300">
                💎 {{ overview.wallet.shards }} {{ t('rewards.cards.shardsLabel') }}
              </span>
              <button
                type="button"
                class="rounded-full bg-gray-100 px-2.5 py-1 text-xs font-semibold text-gray-600 hover:bg-gray-200 dark:bg-dark-800 dark:text-dark-200"
                @click="shopModalOpen = false"
              >
                ✕
              </button>
            </div>
          </div>

          <!-- SECTION 1: MY UNOPENED PACKS INVENTORY (Always Visible So Users Know Exactly Where to Open Packs) -->
          <div class="mt-4 rounded-2xl border border-fuchsia-200/90 bg-gradient-to-r from-fuchsia-50/80 via-rose-50/45 to-amber-50/45 p-4 dark:border-fuchsia-800/50 dark:from-fuchsia-950/35 dark:via-slate-900/70 dark:to-amber-950/20">
            <div class="flex flex-wrap items-center justify-between gap-3">
              <div class="flex items-center gap-3">
                <div class="flex h-11 w-9 shrink-0 flex-col items-center justify-center rounded-lg border border-fuchsia-400/50 bg-gradient-to-b from-fuchsia-700 to-rose-900 text-base text-white shadow-sm">
                  🎁
                </div>
                <div>
                  <div class="flex items-center gap-2">
                    <h4 class="text-xs font-bold text-gray-900 dark:text-white">
                      {{ t('rewards.cards.myPacksSectionTitle') }}
                    </h4>
                    <span class="rounded-full bg-fuchsia-600/15 px-2 py-0.5 font-mono text-[11px] font-bold text-fuchsia-700 dark:bg-fuchsia-500/25 dark:text-fuchsia-200">
                      ×{{ overview.wallet.unopened_packs }}
                    </span>
                  </div>
                  <p class="mt-0.5 text-[11px] text-gray-600 dark:text-dark-300">
                    {{ overview.wallet.unopened_packs > 0 ? t('rewards.cards.packGiftDesc') : t('rewards.cards.myPacksEmptyDesc') }}
                  </p>
                </div>
              </div>

              <div v-if="overview.wallet.unopened_packs > 0" class="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  data-test="open-pack-gift-btn"
                  class="shrink-0 rounded-xl bg-gradient-to-r from-fuchsia-600 to-rose-600 px-4 py-2 text-xs font-bold text-white shadow-sm transition-all hover:brightness-110 disabled:opacity-45"
                  :disabled="busy"
                  @click="handleOpenPack('gift')"
                >
                  ✂ {{ t('rewards.cards.openGiftBtn') }}
                </button>
                <button
                  v-if="overview.wallet.unopened_packs >= 2"
                  type="button"
                  data-test="open-all-gifts-shop-btn"
                  class="shrink-0 rounded-xl border border-fuchsia-400/60 bg-fuchsia-500/15 px-3.5 py-2 text-xs font-bold text-fuchsia-800 transition-all hover:bg-fuchsia-500/25 disabled:opacity-45 dark:text-fuchsia-200"
                  :disabled="busy"
                  @click="handleOpenAllGiftPacks"
                >
                  🔥 {{
                    t('rewards.cards.packOpenAllGiftsBtn', {
                      count: Math.min(overview.wallet.unopened_packs, overview.pricing.max_open_quantity || 10),
                    })
                  }}
                </button>
              </div>
            </div>
          </div>

          <!-- SECTION 2: SALVAGE + SHARD PACK SHOP -->
          <div class="mt-5 flex flex-wrap items-center justify-between gap-3">
            <div class="flex flex-wrap items-center gap-2.5">
              <h4 class="text-xs font-bold text-gray-900 dark:text-white">
                💎 {{ t('rewards.cards.buyPacksSectionTitle') }}
              </h4>
              <div class="flex items-center gap-1.5 text-xs">
                <span class="text-gray-400 dark:text-dark-400">×</span>
                <button
                  v-for="q in quantityChoices"
                  :key="q"
                  type="button"
                  class="rounded-lg border px-2.5 py-0.5 font-mono text-[11px] font-semibold transition-colors"
                  :class="
                    openQty === q
                      ? 'border-primary-500 bg-primary-50 text-primary-700 dark:bg-primary-950/40 dark:text-primary-300'
                      : 'border-gray-200 bg-white text-gray-600 dark:border-dark-700 dark:bg-dark-900 dark:text-dark-300'
                  "
                  @click="openQty = q"
                >
                  ×{{ q }}
                </button>
              </div>
            </div>

            <button
              type="button"
              data-test="cards-salvage-btn"
              class="inline-flex items-center justify-center gap-1.5 rounded-xl border px-3.5 py-2 text-xs font-semibold transition-all disabled:cursor-not-allowed disabled:opacity-45"
              :class="
                overview.wallet.salvageable_copies > 0
                  ? 'border-amber-300 bg-amber-50 text-amber-800 hover:bg-amber-100 dark:border-amber-700/70 dark:bg-amber-950/40 dark:text-amber-200'
                  : 'border-gray-200 bg-gray-50 text-gray-500 dark:border-dark-700 dark:bg-dark-900 dark:text-dark-400'
              "
              :disabled="busy || overview.wallet.salvageable_copies <= 0"
              @click="handleSalvageAll"
            >
              <span>♻️</span>
              <span>
                {{
                  overview.wallet.salvageable_copies > 0
                    ? t('rewards.cards.salvageBtn', {
                        copies: overview.wallet.salvageable_copies,
                        shards: overview.wallet.salvage_value,
                      })
                    : t('rewards.cards.salvageEmpty')
                }}
              </span>
            </button>
          </div>

          <!-- 3 Permanent Packs (with Mini Foil Pack Artwork Header) -->
          <div class="mt-3.5 grid gap-3.5 md:grid-cols-3">
            <!-- Full Pool Pack -->
            <div class="flex flex-col justify-between rounded-2xl border border-gray-200/90 bg-gray-50/70 p-4 dark:border-dark-700 dark:bg-dark-800/60">
              <div>
                <div class="mb-3 flex h-12 items-center justify-between rounded-xl border border-sky-400/35 bg-gradient-to-r from-[#1b3b5a] via-[#132d48] to-[#1f516c] px-3 text-white shadow-inner">
                  <span class="text-lg">✦</span>
                  <span class="font-mono text-[10px] tracking-[0.14em] text-sky-200/90">FULL POOL · 75</span>
                </div>
                <div class="flex items-center justify-between gap-2">
                  <h4 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.cards.packAllTitle') }}</h4>
                  <span class="shrink-0 whitespace-nowrap rounded-full bg-sky-100 px-2 py-0.5 font-mono text-[11px] font-bold text-sky-700 dark:bg-sky-900/40 dark:text-sky-300">
                    {{ overview.pricing.packs.all.cost_shards }} 💎
                  </span>
                </div>
                <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">{{ t('rewards.cards.packAllDesc') }}</p>
              </div>
              <button
                type="button"
                data-test="open-pack-all-btn"
                class="mt-4 w-full rounded-xl bg-gray-900 px-3 py-2 text-xs font-semibold text-white transition-colors hover:bg-gray-800 disabled:cursor-not-allowed disabled:opacity-45 dark:bg-primary-600 dark:hover:bg-primary-700"
                :disabled="busy || !overview.pricing.packs.all.enabled || overview.wallet.shards < overview.pricing.packs.all.cost_shards * openQty"
                @click="handleOpenPack('all')"
              >
                {{ t('rewards.cards.openPackBtn', { qty: openQty, cost: overview.pricing.packs.all.cost_shards * openQty }) }}
              </button>
            </div>

            <!-- Series Pack -->
            <div class="flex flex-col justify-between rounded-2xl border border-indigo-200/80 bg-indigo-50/40 p-4 dark:border-indigo-900/50 dark:bg-indigo-950/20">
              <div>
                <div class="mb-3 flex h-12 items-center justify-between rounded-xl border border-indigo-400/40 bg-gradient-to-r from-[#312e81] via-[#1e1b4b] to-[#4c1d95] px-3 text-white shadow-inner">
                  <span class="text-lg">🧭</span>
                  <span class="font-mono text-[10px] tracking-[0.14em] text-indigo-200/90">SERIES TARGET</span>
                </div>
                <div class="flex items-center justify-between gap-2">
                  <h4 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.cards.packSeriesTitle') }}</h4>
                  <span class="shrink-0 whitespace-nowrap rounded-full bg-indigo-100 px-2 py-0.5 font-mono text-[11px] font-bold text-indigo-700 dark:bg-indigo-900/40 dark:text-indigo-300">
                    {{ overview.pricing.packs.series.cost_shards }} 💎
                  </span>
                </div>
                <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">{{ t('rewards.cards.packSeriesDesc') }}</p>
                <select v-model="selectedPackSeries" class="input mt-2.5 w-full py-1.5 text-xs">
                  <option v-for="s in enabledSeries" :key="s.series_key" :value="s.series_key">
                    {{ s.name }} ({{ s.owned }}/{{ s.total }})
                  </option>
                </select>
              </div>
              <button
                type="button"
                data-test="open-pack-series-btn"
                class="mt-3 w-full rounded-xl bg-indigo-600 px-3 py-2 text-xs font-semibold text-white transition-colors hover:bg-indigo-700 disabled:cursor-not-allowed disabled:opacity-45"
                :disabled="busy || !overview.pricing.packs.series.enabled || !selectedPackSeries || overview.wallet.shards < overview.pricing.packs.series.cost_shards * openQty"
                @click="handleOpenPack('series')"
              >
                {{ t('rewards.cards.openPackBtn', { qty: openQty, cost: overview.pricing.packs.series.cost_shards * openQty }) }}
              </button>
            </div>

            <!-- Premium SR+ Pack -->
            <div class="flex flex-col justify-between rounded-2xl border border-amber-300/80 bg-gradient-to-br from-amber-50/80 via-orange-50/40 to-fuchsia-50/40 p-4 dark:border-amber-700/60 dark:from-amber-950/30 dark:via-dark-900 dark:to-fuchsia-950/30">
              <div>
                <div class="mb-3 flex h-12 items-center justify-between rounded-xl border border-amber-400/55 bg-gradient-to-r from-[#423319] via-[#211a10] to-[#65491b] px-3 text-amber-100 shadow-inner">
                  <span class="text-lg">👑</span>
                  <span class="font-mono text-[10px] font-bold tracking-[0.14em] text-amber-200">SR+ GUARANTEED</span>
                </div>
                <div class="flex items-center justify-between gap-2">
                  <h4 class="text-sm font-semibold text-gray-900 dark:text-white">✦ {{ t('rewards.cards.packPremiumTitle') }}</h4>
                  <span class="shrink-0 whitespace-nowrap rounded-full bg-amber-100 px-2 py-0.5 font-mono text-[11px] font-bold text-amber-800 dark:bg-amber-900/50 dark:text-amber-200">
                    {{ overview.pricing.packs.premium.cost_shards }} 💎
                  </span>
                </div>
                <p class="mt-1 text-xs text-gray-600 dark:text-dark-300">{{ t('rewards.cards.packPremiumDesc') }}</p>
              </div>
              <button
                type="button"
                data-test="open-pack-premium-btn"
                class="mt-4 w-full rounded-xl bg-gradient-to-r from-amber-500 via-orange-500 to-fuchsia-600 px-3 py-2 text-xs font-semibold text-white shadow-sm transition-all hover:brightness-110 disabled:cursor-not-allowed disabled:opacity-45"
                :disabled="busy || !overview.pricing.packs.premium.enabled || overview.wallet.shards < overview.pricing.packs.premium.cost_shards * openQty"
                @click="handleOpenPack('premium')"
              >
                {{ t('rewards.cards.openPackBtn', { qty: openQty, cost: overview.pricing.packs.premium.cost_shards * openQty }) }}
              </button>
            </div>
          </div>
        </div>
      </div>
    </Teleport>

    <!-- ==================== DETAIL 3D INSPECTION MODAL (With Mythic/Legendary EntranceFX) ==================== -->
    <CardInspectModal
      v-if="inspectedCard && overview"
      :card="inspectedCard"
      :owned="inspectedOwned"
      :series-label="seriesNameByKey[inspectedCard.series_key]"
      :assets-base-url="overview.card_assets_base_url"
      :wallet-shards="overview.wallet.shards"
      :holo-upgrade-cost="overview.pricing.holo_upgrade_shards[inspectedCard.rarity] || 0"
      :in-showcase="overview.showcase_card_ids.includes(inspectedCard.card_id)"
      :busy="busy"
      @close="inspectCardId = null"
      @upgrade-holo="handleUpgradeHolo"
      @toggle-showcase="toggleShowcase"
    />

    <!-- ==================== PACK TEAR & 3D FLIP REVEAL STAGE ==================== -->
    <CardPackOpeningStage
      v-if="overview"
      :open="revealOpen"
      :mode="revealMode"
      :pack-type="revealPackType"
      :series-label="revealSeriesLabel"
      :quantity="revealQuantity"
      :items="revealItems"
      :catalog-by-id="catalogById"
      :assets-base-url="overview.card_assets_base_url"
      :pack-sequence="revealSequence"
      :fast-open="revealFastOpen"
      :can-open-next="canOpenNextPack"
      :next-pack-cost-label="nextPackCostLabel"
      :opening-next="busy"
      :remaining-gift-packs="overview.wallet.unopened_packs || 0"
      :max-open-quantity="overview.pricing.max_open_quantity || 10"
      @close="closeReveal"
      @inspect="inspectFromReveal"
      @open-shop="reopenShopFromStage"
      @open-next="handleOpenNextFromStage(false)"
      @open-next-fast="handleOpenNextFromStage(true)"
      @open-all-gifts="handleOpenAllGiftPacks"
    />

    <!-- ==================== ODDS MODAL ==================== -->
    <Teleport to="body">
      <div
        v-if="oddsModalOpen && overview"
        class="fixed inset-0 z-[70] flex items-center justify-center bg-black/55 p-4 backdrop-blur-sm"
        @click.self="oddsModalOpen = false"
      >
        <div class="w-full max-w-lg rounded-2xl border border-gray-200 bg-white p-6 shadow-2xl dark:border-dark-700 dark:bg-dark-900">
          <div class="flex items-center justify-between">
            <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('rewards.cards.oddsTitle') }}</h3>
            <button type="button" class="text-sm text-gray-400 hover:text-gray-600" @click="oddsModalOpen = false">✕</button>
          </div>
          <p class="mt-2 rounded-xl bg-amber-50 px-3.5 py-2 text-xs font-medium text-amber-800 dark:bg-amber-950/40 dark:text-amber-200">
            ✦ {{ t('rewards.cards.oddsHoloNote', { percent: (overview.odds.holo_chance * 100).toFixed(1) }) }}
          </p>

          <div class="mt-4 space-y-2 text-xs">
            <div
              v-for="r in RARITY_ORDER"
              :key="r"
              class="flex items-center justify-between rounded-lg bg-gray-50 px-3 py-2 dark:bg-dark-800"
            >
              <span class="inline-flex items-center gap-2 font-medium text-gray-800 dark:text-dark-100">
                <span class="h-2.5 w-2.5 rounded-full" :class="rarityDotClass(r)" />
                {{ t(`rewards.cards.rarity.${r}`) }}
              </span>
              <span class="font-mono font-semibold text-gray-900 dark:text-white">
                {{ ((overview.odds.rarity[r] || 0) * 100).toFixed(2) }}%
              </span>
            </div>
          </div>

          <div v-if="overview.odds.sources.length > 0" class="mt-4 space-y-1.5 border-t border-gray-100 pt-3 text-xs text-gray-600 dark:border-dark-700 dark:text-dark-300">
            <div v-for="s in overview.odds.sources" :key="s.source" class="flex items-start gap-2">
              <span class="font-semibold text-gray-800 dark:text-dark-100">{{ formatSource(s.source) }}:</span>
              <span>{{ s.description }}</span>
            </div>
          </div>
        </div>
      </div>
    </Teleport>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import CollectibleCard from '@/components/rewards/CollectibleCard.vue'
import CardInspectModal from '@/components/rewards/CardInspectModal.vue'
import CardPackOpeningStage from '@/components/rewards/CardPackOpeningStage.vue'
import { useAppStore } from '@/stores'
import { generateRequestId, rewardsAPI } from '@/api/rewards'
import { hasCardIntroVideo, prefetchCardIntroVideo, resolveCardAssetUrl } from '@/utils/cardAssets'
import {
  DEFAULT_CARD_SERIES_SKELETON,
  useCardAlbumCache,
} from '@/composables/useCardAlbumCache'
import type { CardAlbumBookTab } from '@/composables/useCardAlbumModal'
import type {
  CardCatalogItem,
  CardDropResult,
  CardPackType,
  CardRarity,
  CardSource,
  CardsOverview,
  RecentCardDrop,
} from '@/types/rewards'

const RARITY_PRIORITY: Record<CardRarity, number> = {
  common: 0,
  rare: 1,
  epic: 2,
  legendary: 3,
  mythic: 4,
}

const props = withDefaults(
  defineProps<{
    isModal?: boolean
    initialTab?: CardAlbumBookTab
  }>(),
  {
    isModal: false,
    initialTab: 'gallery',
  },
)

const emit = defineEmits<{
  close: []
}>()

const RARITY_ORDER: CardRarity[] = ['mythic', 'legendary', 'epic', 'rare', 'common']

const { t } = useI18n()
const appStore = useAppStore()
const {
  overview,
  catalog,
  loading,
  ensureCardAlbumData,
  updateCachedCardOverview,
} = useCardAlbumCache()

const busy = ref(false)
const galleryScrollRef = ref<HTMLElement | null>(null)

const activeTab = ref<CardAlbumBookTab>(props.initialTab)
const activeSeriesKey = ref(
  overview.value?.series?.[0]?.series_key || DEFAULT_CARD_SERIES_SKELETON[0].series_key,
)
const ownedFilter = ref<'all' | 'owned' | 'unowned' | 'holo'>('all')
const rarityFilter = ref<CardRarity | ''>('')
const highlightedCardId = ref('')
const inspectCardId = ref<string | null>(null)

const shopModalOpen = ref(false)
const selectedPackSeries = ref(
  (overview.value?.series || []).find((s) => s.enabled)?.series_key ||
    overview.value?.series?.[0]?.series_key ||
    DEFAULT_CARD_SERIES_SKELETON[0].series_key,
)
const openQty = ref(1)
const oddsModalOpen = ref(false)

const revealOpen = ref(false)
const revealMode = ref<'pack' | 'replay'>('pack')
const revealPackType = ref<CardPackType>('all')
const revealSeriesKey = ref<string | undefined>(undefined)
const revealSeriesLabel = ref('')
const revealQuantity = ref(1)
const revealSequence = ref(0)
const revealFastOpen = ref(false)
const revealItems = ref<Array<Pick<CardDropResult, 'event_id' | 'card_id' | 'is_new' | 'is_holo' | 'is_new_holo' | 'shards_awarded'>>>([])

const canOpenNextPack = computed(() => {
  if (!overview.value || revealMode.value !== 'pack') return false
  const pt = revealPackType.value
  if (pt === 'gift') {
    return (overview.value.wallet.unopened_packs || 0) >= 1
  }
  const packCfg = overview.value.pricing.packs[pt]
  if (!packCfg?.enabled) return false
  if (pt === 'series' && !(revealSeriesKey.value || selectedPackSeries.value)) return false
  return overview.value.wallet.shards >= packCfg.cost_shards * revealQuantity.value
})

const nextPackCostLabel = computed(() => {
  if (!overview.value || revealMode.value !== 'pack') return ''
  const pt = revealPackType.value
  if (pt === 'gift') {
    return `×${overview.value.wallet.unopened_packs || 0}`
  }
  const packCfg = overview.value.pricing.packs[pt]
  if (!packCfg) return ''
  const totalCost = packCfg.cost_shards * revealQuantity.value
  return revealQuantity.value > 1 ? `×${revealQuantity.value} · ${totalCost} 💎` : `${totalCost} 💎`
})

const selectedShowcaseCardId = ref<string | null>(null)
let economyActionInFlight = false

const prefetchedUrls = new Set<string>()

watch(
  () => props.initialTab,
  (val) => {
    activeTab.value = val
  },
)

const isColdLoading = computed(() => !overview.value)

const displaySeriesList = computed(() => {
  if (overview.value?.series && overview.value.series.length > 0) {
    return overview.value.series.map((s) => ({
      series_key: s.series_key,
      name: s.name,
      owned: s.owned,
      total: s.total,
      hydrated: true,
    }))
  }
  return DEFAULT_CARD_SERIES_SKELETON.map((s) => ({
    series_key: s.series_key,
    name: s.name,
    owned: 0,
    total: s.total,
    hydrated: false,
  }))
})

const activeSeriesFallbackName = computed(
  () =>
    DEFAULT_CARD_SERIES_SKELETON.find((s) => s.series_key === activeSeriesKey.value)?.name ||
    DEFAULT_CARD_SERIES_SKELETON[0].name,
)

const activeSeriesPrefix = computed(
  () =>
    DEFAULT_CARD_SERIES_SKELETON.find((s) => s.series_key === activeSeriesKey.value)?.code_prefix ||
    'C',
)

const bookTabs = computed(() => [
  { key: 'gallery' as const, label: t('rewards.cards.bookTabGallery'), tone: 'indigo', badge: 0 },
  { key: 'showcase' as const, label: t('rewards.cards.bookTabShowcase'), tone: 'amber', badge: 0 },
  { key: 'drops' as const, label: t('rewards.cards.bookTabDrops'), tone: 'rose', badge: overview.value?.unread_count || 0 },
  { key: 'progress' as const, label: t('rewards.cards.bookTabProgress'), tone: 'emerald', badge: 0 },
])

const catalogById = computed<Record<string, CardCatalogItem>>(() => {
  const map: Record<string, CardCatalogItem> = {}
  for (const item of catalog.value) {
    map[item.card_id] = item
  }
  return map
})

const seriesNameByKey = computed<Record<string, string>>(() => {
  const map: Record<string, string> = {}
  for (const s of overview.value?.series || []) {
    map[s.series_key] = s.name
  }
  return map
})

const activeSeriesObj = computed(() =>
  (overview.value?.series || []).find((s) => s.series_key === activeSeriesKey.value) || null,
)

const enabledSeries = computed(() => (overview.value?.series || []).filter((s) => s.enabled))

const quantityChoices = computed(() => {
  const max = overview.value?.pricing.max_open_quantity || 10
  return [1, 5, 10].filter((q) => q <= max)
})

const unreadDrops = computed<RecentCardDrop[]>(() =>
  (overview.value?.recent_drops || []).filter((d) => d.is_unread),
)

const unreadCardIdSet = computed(() => new Set(unreadDrops.value.map((d) => d.card_id)))

const showcaseItems = computed(() => {
  if (!overview.value) return []
  return overview.value.showcase_card_ids
    .map((id) => {
      const card = catalogById.value[id]
      const owned = overview.value?.owned[id]
      return card && owned ? { card, owned } : null
    })
    .filter((x): x is { card: CardCatalogItem; owned: NonNullable<CardsOverview['owned'][string]> } => x !== null)
})

const showcaseSlots = computed(() =>
  [0, 1, 2].map((index) => ({
    index,
    item: showcaseItems.value[index] || null,
  })),
)

const activeShowcaseItem = computed(() => {
  if (showcaseItems.value.length === 0) return null
  if (selectedShowcaseCardId.value) {
    const matched = showcaseItems.value.find((x) => x.card.card_id === selectedShowcaseCardId.value)
    if (matched) return matched
  }
  return showcaseItems.value[0]
})

const collectorRankTitle = computed(() => {
  const pct = overview.value?.progress.percent ?? 0
  if (pct >= 80) return t('rewards.cards.showcaseRankMaster')
  if (pct >= 50) return t('rewards.cards.showcaseRankCurator')
  if (pct >= 20) return t('rewards.cards.showcaseRankHunter')
  return t('rewards.cards.showcaseRankApprentice')
})

const quickPinCandidates = computed(() => {
  if (!overview.value) return []
  const pinnedSet = new Set(overview.value.showcase_card_ids)
  return catalog.value
    .map((card) => {
      const owned = overview.value?.owned[card.card_id]
      if (!owned) return null
      return {
        card,
        owned,
        isPinned: pinnedSet.has(card.card_id),
      }
    })
    .filter((x): x is { card: CardCatalogItem; owned: NonNullable<CardsOverview['owned'][string]>; isPinned: boolean } => x !== null)
    .sort((a, b) => {
      if (a.isPinned !== b.isPinned) return a.isPinned ? -1 : 1
      const rarityDiff = (RARITY_PRIORITY[b.card.rarity] || 0) - (RARITY_PRIORITY[a.card.rarity] || 0)
      if (rarityDiff !== 0) return rarityDiff
      if (a.owned.is_holo !== b.owned.is_holo) return a.owned.is_holo ? -1 : 1
      return a.card.sort_order - b.card.sort_order
    })
    .slice(0, 6)
})

function warmOwnedCardIntro(
  card: CardCatalogItem | null | undefined,
  priority: 'high' | 'idle' = 'high',
) {
  if (!overview.value || !card) return
  if (!overview.value.owned[card.card_id] || !hasCardIntroVideo(card.image_key)) return
  prefetchCardIntroVideo(card.image_key, {
    baseUrl: overview.value.card_assets_base_url,
    imageVersion: card.image_version,
    priority,
  })
}

function selectShowcaseSpotlight(cardId: string) {
  if (activeShowcaseItem.value?.card.card_id === cardId) {
    openCardInspect(cardId)
    return
  }
  selectedShowcaseCardId.value = cardId
  warmOwnedCardIntro(catalogById.value[cardId], 'high')
}

const ownedFilters = computed(() => [
  { key: 'all' as const, label: t('rewards.cards.filterAll') },
  { key: 'owned' as const, label: t('rewards.cards.filterOwned') },
  { key: 'unowned' as const, label: t('rewards.cards.filterUnowned') },
  { key: 'holo' as const, label: t('rewards.cards.filterHolo') },
])

const filteredSeriesCards = computed(() => {
  if (!overview.value) return []
  const ownedMap = overview.value.owned
  return catalog.value
    .filter((c) => c.series_key === activeSeriesKey.value)
    .filter((c) => c.enabled || Boolean(ownedMap[c.card_id]))
    .filter((c) => {
      const own = ownedMap[c.card_id]
      if (ownedFilter.value === 'owned') return Boolean(own)
      if (ownedFilter.value === 'unowned') return !own
      if (ownedFilter.value === 'holo') return Boolean(own?.is_holo)
      return true
    })
    .filter((c) => (!rarityFilter.value ? true : c.rarity === rarityFilter.value))
    .sort((a, b) => {
      const ownA = ownedMap[a.card_id]
      const ownB = ownedMap[b.card_id]
      // 1. Owned cards always come first
      if (Boolean(ownA) !== Boolean(ownB)) return ownA ? -1 : 1
      // 2. Higher rarity first (MYTHIC > LEGENDARY > EPIC > RARE > COMMON)
      const rarityDiff = (RARITY_PRIORITY[b.rarity] || 0) - (RARITY_PRIORITY[a.rarity] || 0)
      if (rarityDiff !== 0) return rarityDiff
      // 3. Holo cards first within the same owned rarity tier
      if (ownA && ownB && ownA.is_holo !== ownB.is_holo) return ownA.is_holo ? -1 : 1
      // 4. Stable catalog sort order
      return a.sort_order - b.sort_order
    })
})

const filteredOwnedCount = computed(() => {
  const ownedMap = overview.value?.owned
  if (!ownedMap) return 0
  return filteredSeriesCards.value.filter((c) => Boolean(ownedMap[c.card_id])).length
})

const inspectedCard = computed(() => (inspectCardId.value ? catalogById.value[inspectCardId.value] || null : null))
const inspectedOwned = computed(() => (inspectCardId.value ? overview.value?.owned[inspectCardId.value] || null : null))

function resetGalleryScroll() {
  if (galleryScrollRef.value) {
    galleryScrollRef.value.scrollTop = 0
  }
}

function switchTab(tab: CardAlbumBookTab) {
  activeTab.value = tab
}

function selectSeries(key: string) {
  activeSeriesKey.value = key
  resetGalleryScroll()
}

function setOwnedFilter(filter: 'all' | 'owned' | 'unowned' | 'holo') {
  ownedFilter.value = filter
  resetGalleryScroll()
}

function setRarityFilter(rarity: CardRarity | '') {
  rarityFilter.value = rarity
  resetGalleryScroll()
}

function jumpToSeries(key: string) {
  activeSeriesKey.value = key
  activeTab.value = 'gallery'
  void nextTick(resetGalleryScroll)
}

function rarityTagShort(r: CardRarity): string {
  return r === 'common' ? 'N' : r === 'rare' ? 'R' : r === 'epic' ? 'SR' : r === 'legendary' ? 'SSR' : 'MYTHIC'
}

function rarityDotClass(rarity?: string): string {
  switch (rarity) {
    case 'rare':
      return 'bg-sky-400'
    case 'epic':
      return 'bg-purple-400'
    case 'legendary':
      return 'bg-amber-400'
    case 'mythic':
      return 'bg-gradient-to-r from-cyan-400 via-fuchsia-500 to-amber-400'
    default:
      return 'bg-slate-400'
  }
}

function formatSource(source: CardSource | string): string {
  const key = `rewards.cards.sources.${source}`
  const label = t(key)
  return label === key ? source : label
}

function formatShortTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  return `${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

function scheduleWarmSeriesAssets() {
  if (typeof window === 'undefined' || !overview.value) return
  const baseUrl = overview.value.card_assets_base_url
  const ownedMap = overview.value.owned
  const candidates = filteredSeriesCards.value.filter((c) => Boolean(ownedMap[c.card_id]))
  const allOwnedMythicCards = [
    ...candidates,
    ...catalog.value.filter((c) => Boolean(ownedMap[c.card_id]) && c.series_key !== activeSeriesKey.value),
  ].filter((c) => hasCardIntroVideo(c.image_key))
  const warm = () => {
    for (const card of candidates) {
      const url = resolveCardAssetUrl(card.image_key, '384', {
        baseUrl,
        imageVersion: card.image_version,
      })
      if (prefetchedUrls.has(url)) continue
      prefetchedUrls.add(url)
      const img = new Image()
      img.referrerPolicy = 'no-referrer'
      img.decoding = 'async'
      img.src = url
    }
    for (const card of allOwnedMythicCards) {
      prefetchCardIntroVideo(card.image_key, {
        baseUrl,
        imageVersion: card.image_version,
        priority: 'idle',
      })
    }
  }
  const win = window as Window & { requestIdleCallback?: (cb: () => void) => number }
  if (typeof win.requestIdleCallback === 'function') {
    win.requestIdleCallback(warm)
  } else {
    window.setTimeout(warm, 250)
  }
}

function syncSeriesSelection(res: CardsOverview | null) {
  if (!res?.series?.length) return
  if (!res.series.some((s) => s.series_key === activeSeriesKey.value)) {
    activeSeriesKey.value = res.series[0].series_key
  }
  if (!res.series.some((s) => s.series_key === selectedPackSeries.value && s.enabled)) {
    const firstEnabled = res.series.find((s) => s.enabled) || res.series[0]
    selectedPackSeries.value = firstEnabled.series_key
  }
}

watch(
  overview,
  (val) => {
    syncSeriesSelection(val)
    scheduleWarmSeriesAssets()
  },
  { immediate: true },
)

watch(activeSeriesKey, () => {
  scheduleWarmSeriesAssets()
})

async function loadAlbum(allowCachedCatalog = true, force = !allowCachedCatalog) {
  try {
    const res = await ensureCardAlbumData({
      force,
      allowCachedCatalog,
      silent: false,
    })
    syncSeriesSelection(res)
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  }
}

let markSeenSeq = 0

async function markDropEventsSeen(opts: { eventIds?: number[]; cardId?: string }) {
  if (!overview.value) return
  const eventIdSet = opts.eventIds && opts.eventIds.length > 0 ? new Set(opts.eventIds) : null
  const cardId = opts.cardId || ''
  if (!eventIdSet && !cardId) return

  let changed = 0
  updateCachedCardOverview((cur) => {
    cur.recent_drops = cur.recent_drops.map((d) => {
      if (!d.is_unread) return d
      const matchEvent = eventIdSet ? eventIdSet.has(d.event_id) : false
      const matchCard = cardId ? d.card_id === cardId : false
      if (matchEvent || matchCard) {
        changed += 1
        return { ...d, is_unread: false }
      }
      return d
    })
    if (changed > 0) {
      cur.unread_count = Math.max(0, cur.unread_count - changed)
    }
  })

  if (changed === 0) return

  const seq = ++markSeenSeq
  try {
    const res = await rewardsAPI.markCardsSeen(opts)
    if (seq !== markSeenSeq) return
    updateCachedCardOverview((cur) => {
      cur.last_seen_drop_id = res.last_seen_drop_id
      cur.unread_count = res.unread_count
      if (res.unread_count <= 0) {
        cur.recent_drops = cur.recent_drops.map((d) => ({ ...d, is_unread: false }))
      } else if (res.last_seen_drop_id > 0) {
        cur.recent_drops = cur.recent_drops.map((d) =>
          d.event_id <= res.last_seen_drop_id ? { ...d, is_unread: false } : d,
        )
      }
    })
  } catch {
    // Non-blocking sync; next album refresh will reconcile server state
  }
}

function openCardInspect(cardId: string) {
  if (!overview.value?.owned[cardId]) return
  inspectCardId.value = cardId
  if (unreadCardIdSet.value.has(cardId)) {
    void markDropEventsSeen({ cardId })
  }
}

function inspectDrop(drop: RecentCardDrop) {
  if (drop.is_unread) {
    void markDropEventsSeen({ eventIds: [drop.event_id] })
  }
  if (overview.value?.owned[drop.card_id]) {
    inspectCardId.value = drop.card_id
  }
}

function onSelectBinderCard(card: CardCatalogItem) {
  if (overview.value?.owned[card.card_id]) {
    openCardInspect(card.card_id)
  } else {
    appStore.showSuccess(`${card.code} · ${t('rewards.cards.unownedLabel')}`)
  }
}

function locateAndInspect(cardId: string) {
  const card = catalogById.value[cardId]
  if (!card) return
  activeTab.value = 'gallery'
  activeSeriesKey.value = card.series_key
  ownedFilter.value = 'all'
  rarityFilter.value = ''
  highlightedCardId.value = cardId
  void nextTick(() => {
    const el = galleryScrollRef.value?.querySelector(`[data-card-id="${cardId}"]`)
    if (el && typeof el.scrollIntoView === 'function') {
      el.scrollIntoView({ behavior: 'smooth', block: 'center' })
    }
  })
  openCardInspect(cardId)
  window.setTimeout(() => {
    if (highlightedCardId.value === cardId) highlightedCardId.value = ''
  }, 3000)
}

function openUnreadReplay() {
  if (unreadDrops.value.length === 0) return
  revealMode.value = 'replay'
  revealFastOpen.value = false
  revealItems.value = [...unreadDrops.value].reverse()
  revealOpen.value = true
}

function closeReveal() {
  const wasReplay = revealMode.value === 'replay'
  revealOpen.value = false
  if (wasReplay && (overview.value?.unread_count || 0) > 0) {
    void handleMarkSeen()
  }
}

function inspectFromReveal(cardId: string) {
  closeReveal()
  locateAndInspect(cardId)
}

async function handleMarkSeen() {
  if (!overview.value || overview.value.unread_count <= 0) return
  const seq = ++markSeenSeq
  busy.value = true
  try {
    const maxId = overview.value.recent_drops[0]?.event_id
    const res = await rewardsAPI.markCardsSeen(maxId)
    if (seq !== markSeenSeq) return
    updateCachedCardOverview((cur) => {
      cur.last_seen_drop_id = res.last_seen_drop_id
      cur.unread_count = res.unread_count
      cur.recent_drops = cur.recent_drops.map((d) => ({ ...d, is_unread: false }))
    })
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  } finally {
    busy.value = false
  }
}

function reopenShopFromStage() {
  closeReveal()
  shopModalOpen.value = true
}

let pendingPackRequest: { signature: string; requestId: string } | null = null

function extractCardEconomyErrorCode(err: any): { code: string; status: number } {
  const status = Number(err?.status || err?.response?.status || 0)
  const code = String(err?.code || err?.reason || err?.response?.data?.reason || err?.response?.data?.code || '')
  return { code, status }
}

function handleCardEconomyError(err: any) {
  const { code, status } = extractCardEconomyErrorCode(err)
  if (code === 'CARD_ECONOMY_BUSY' || status === 429) {
    appStore.showError(t('rewards.cards.economyBusyError'))
    return
  }
  if (code === 'REVISION_CONFLICT') {
    appStore.showError(t('rewards.cards.revisionConflictError'))
    void loadAlbum(false)
    return
  }
  if (code === 'WALLET_CAPACITY') {
    appStore.showError(t('rewards.cards.walletCapacityError'))
    return
  }
  appStore.showError(err?.message || t('common.unknownError'))
}

async function handleOpenPack(
  packType: CardPackType,
  opts?: { fastOpen?: boolean; quantity?: number; seriesKey?: string },
) {
  if (!overview.value || economyActionInFlight) return
  economyActionInFlight = true
  busy.value = true
  const qty = opts?.quantity ?? (packType === 'gift' ? 1 : openQty.value)
  const seriesKey = packType === 'series' ? (opts?.seriesKey ?? selectedPackSeries.value) : undefined
  const signature = `${packType}:${seriesKey || ''}:${qty}`
  const requestId =
    pendingPackRequest && pendingPackRequest.signature === signature
      ? pendingPackRequest.requestId
      : generateRequestId()
  pendingPackRequest = { signature, requestId }

  try {
    const res = await rewardsAPI.openCardPack({
      pack_type: packType,
      series_key: seriesKey,
      quantity: qty,
      request_id: requestId,
    })
    pendingPackRequest = null
    shopModalOpen.value = false
    if (res.wallet && overview.value) {
      overview.value.wallet = res.wallet
    }
    revealMode.value = 'pack'
    revealPackType.value = packType
    revealSeriesKey.value = seriesKey
    revealSeriesLabel.value = seriesKey ? seriesNameByKey.value[seriesKey] || seriesKey : ''
    revealQuantity.value = qty
    revealFastOpen.value = Boolean(opts?.fastOpen)
    revealItems.value = res.results
    revealSequence.value += 1
    revealOpen.value = true
    await loadAlbum(true, true)
  } catch (err: any) {
    const { status } = extractCardEconomyErrorCode(err)
    // Preserve the same request_id on uncertain network/5xx/429 outcomes so retrying safely replays instead of double-charging.
    if (status >= 400 && status < 500 && status !== 429) {
      pendingPackRequest = null
    }
    handleCardEconomyError(err)
  } finally {
    busy.value = false
    economyActionInFlight = false
  }
}

function handleOpenNextFromStage(fastOpen: boolean) {
  if (!canOpenNextPack.value) return
  const nextQty =
    revealPackType.value === 'gift'
      ? 1
      : revealQuantity.value
  void handleOpenPack(revealPackType.value, {
    fastOpen,
    quantity: nextQty,
    seriesKey: revealSeriesKey.value,
  })
}

function handleOpenAllGiftPacks() {
  if (!overview.value) return
  const remaining = overview.value.wallet.unopened_packs || 0
  if (remaining <= 0) return
  const maxBatch = overview.value.pricing.max_open_quantity || 10
  const batchQty = Math.max(1, Math.min(remaining, maxBatch))
  void handleOpenPack('gift', {
    fastOpen: true,
    quantity: batchQty,
  })
}

async function handleSalvageAll() {
  if (!overview.value || economyActionInFlight) return
  economyActionInFlight = true
  busy.value = true
  try {
    const res = await rewardsAPI.salvageCards()
    appStore.showSuccess(
      t('rewards.cards.salvageSuccess', {
        copies: res.salvaged_copies,
        shards: res.shards_gained,
      }),
    )
    await loadAlbum(true, true)
  } catch (err: any) {
    handleCardEconomyError(err)
  } finally {
    busy.value = false
    economyActionInFlight = false
  }
}

async function handleUpgradeHolo(cardId: string) {
  if (!overview.value || economyActionInFlight) return
  economyActionInFlight = true
  busy.value = true
  try {
    await rewardsAPI.upgradeCardHolo(cardId)
    appStore.showSuccess(t('rewards.cards.upgradeHoloSuccess'))
    await loadAlbum(true, true)
  } catch (err: any) {
    handleCardEconomyError(err)
  } finally {
    busy.value = false
    economyActionInFlight = false
  }
}

async function toggleShowcase(cardId: string) {
  if (!overview.value) return
  const current = [...overview.value.showcase_card_ids]
  const idx = current.indexOf(cardId)
  if (idx >= 0) {
    current.splice(idx, 1)
  } else {
    if (current.length >= 3) {
      appStore.showError(t('rewards.cards.showcaseFull'))
      return
    }
    current.push(cardId)
  }
  busy.value = true
  try {
    const res = await rewardsAPI.updateCardShowcase(current)
    updateCachedCardOverview((cur) => {
      cur.showcase_card_ids = res.showcase_card_ids
    })
    appStore.showSuccess(t('rewards.cards.showcaseSaved'))
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  } finally {
    busy.value = false
  }
}

function handleBookKeydown(event: KeyboardEvent) {
  if (inspectCardId.value || shopModalOpen.value || revealOpen.value || oddsModalOpen.value) {
    if (event.key === 'Escape') {
      inspectCardId.value = null
      shopModalOpen.value = false
      oddsModalOpen.value = false
      if (revealOpen.value) closeReveal()
    }
    return
  }
  if (event.key === 'Escape' && props.isModal) {
    emit('close')
  }
}

onMounted(() => {
  void loadAlbum(true, false)
  window.addEventListener('keydown', handleBookKeydown)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', handleBookKeydown)
})
</script>

<style scoped>
/* ==================== FIXED-DIMENSION HARDCOVER BOOK SHELL ==================== */
.album-book-stage {
  position: relative;
  width: 100%;
  max-width: 1116px;
  margin: 0 auto;
}

.album-book-shell {
  position: relative;
  width: 100%;
}

/* Hardcover Leather & Gold-Inlaid Frame */
.album-hardcover {
  position: relative;
  z-index: 2;
  width: 100%;
  border-radius: 26px;
  padding: 10px 10px 14px;
  background: linear-gradient(155deg, #3c2a1e 0%, #241913 48%, #342318 100%);
  box-shadow:
    0 26px 60px -22px rgba(15, 23, 42, 0.55),
    0 4px 0 0 #1b120d,
    inset 0 1px 0 rgba(251, 211, 141, 0.35),
    inset 0 0 0 1.5px rgba(217, 169, 89, 0.35);
}

.dark .album-hardcover {
  background: linear-gradient(155deg, #1b2236 0%, #0e1320 50%, #192034 100%);
  box-shadow:
    0 28px 65px -20px rgba(0, 0, 0, 0.78),
    0 4px 0 0 #070a12,
    inset 0 1px 0 rgba(245, 196, 105, 0.32),
    inset 0 0 0 1.5px rgba(212, 175, 90, 0.28);
}

.corner-ornament {
  position: absolute;
  width: 16px;
  height: 16px;
  border-color: rgba(235, 193, 118, 0.65);
  pointer-events: none;
  z-index: 3;
}
.corner-tl { top: 6px; left: 6px; border-top: 2px solid; border-left: 2px solid; border-top-left-radius: 10px; }
.corner-tr { top: 6px; right: 6px; border-top: 2px solid; border-right: 2px solid; border-top-right-radius: 10px; }
.corner-bl { bottom: 10px; left: 6px; border-bottom: 2px solid; border-left: 2px solid; border-bottom-left-radius: 10px; }
.corner-br { bottom: 10px; right: 6px; border-bottom: 2px solid; border-right: 2px solid; border-bottom-right-radius: 10px; }

/* Strictly Fixed-Height Open Paper Interior (Never Shrinks or Grows Across Tabs/Card Counts!) */
.album-paper {
  position: relative;
  display: flex;
  flex-direction: column;
  width: 100%;
  height: min(740px, calc(100dvh - 3rem));
  overflow: hidden;
  border-radius: 18px;
  background: linear-gradient(180deg, #fcf9f2 0%, #f6f0e4 100%);
  box-shadow:
    inset 0 0 0 1px rgba(180, 146, 94, 0.25),
    0 3px 0 0 #e7decb,
    0 6px 0 0 #d9ceb7;
}

@media (min-width: 1024px) {
  .album-paper {
    height: min(696px, calc(100vh - 4.5rem));
  }
}

.dark .album-paper {
  background: linear-gradient(180deg, #131929 0%, #0e1321 100%);
  box-shadow:
    inset 0 0 0 1px rgba(212, 175, 90, 0.16),
    0 3px 0 0 #1e263b,
    0 6px 0 0 #151b2b;
}

.album-masthead {
  display: flex;
  flex-shrink: 0;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  border-bottom: 1px solid rgba(180, 146, 94, 0.22);
  padding: 0.6rem 1rem;
  background: linear-gradient(90deg, rgba(245, 236, 217, 0.72), rgba(252, 249, 242, 0.85));
}

.dark .album-masthead {
  border-bottom-color: rgba(212, 175, 90, 0.14);
  background: linear-gradient(90deg, rgba(25, 32, 52, 0.85), rgba(15, 20, 34, 0.9));
}

.album-emblem {
  display: inline-flex;
  height: 28px;
  width: 28px;
  flex-shrink: 0;
  align-items: center;
  justify-content: center;
  border-radius: 9px;
  background: linear-gradient(135deg, #d97706, #92400e);
  color: #fffbeb;
  font-size: 13px;
  box-shadow: 0 2px 6px rgba(180, 83, 9, 0.35);
}

.album-body {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  flex-direction: column;
  overflow: hidden;
}

.album-gallery-scroll {
  scrollbar-width: thin;
  scrollbar-color: rgba(168, 134, 84, 0.36) transparent;
}

.album-gallery-scroll::-webkit-scrollbar {
  width: 6px;
}

.album-gallery-scroll::-webkit-scrollbar-track {
  background: transparent;
}

.album-gallery-scroll::-webkit-scrollbar-thumb {
  border-radius: 9999px;
  background: rgba(168, 134, 84, 0.32);
}

.album-gallery-scroll::-webkit-scrollbar-thumb:hover {
  background: rgba(168, 134, 84, 0.52);
}

.dark .album-gallery-scroll {
  scrollbar-color: rgba(148, 163, 184, 0.28) transparent;
}

.dark .album-gallery-scroll::-webkit-scrollbar-thumb {
  background: rgba(148, 163, 184, 0.24);
}

.dark .album-gallery-scroll::-webkit-scrollbar-thumb:hover {
  background: rgba(148, 163, 184, 0.42);
}

/* ==================== UNIFIED SMOOTH-SCROLLING CARD GRID ==================== */
.album-card-grid {
  position: relative;
  z-index: 1;
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px;
  align-content: start;
}

@media (min-width: 640px) {
  .album-card-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 16px;
  }
}

@media (min-width: 1024px) {
  .album-card-grid {
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 16px 18px;
  }
}

.album-card-slot {
  display: flex;
  align-items: stretch;
  justify-content: center;
  min-width: 0;
}

.album-card-holder {
  width: 100%;
  aspect-ratio: 3 / 4.25;
  display: flex;
  align-items: stretch;
  justify-content: center;
  border-radius: 16px;
  background: rgba(28, 25, 23, 0.035);
  padding: 5px;
  box-shadow: inset 0 0 0 1px rgba(120, 96, 62, 0.14);
  transition: transform 0.16s ease;
}

.album-card-holder > * {
  width: 100%;
  height: 100%;
}

.album-card-holder:hover {
  transform: translateY(-2px);
}

.dark .album-card-holder {
  background: rgba(255, 255, 255, 0.025);
  box-shadow: inset 0 0 0 1px rgba(255, 255, 255, 0.08);
}

/* Archival Mystery '?' Card Slot during cold hydration (Replaces grey pulse boxes) */
.album-mystery-slot {
  width: 100%;
  aspect-ratio: 3 / 4.25;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: space-between;
  border-radius: 16px;
  border: 1.5px dashed rgba(168, 142, 102, 0.36);
  background: linear-gradient(160deg, rgba(255, 252, 245, 0.72), rgba(242, 234, 217, 0.5));
  padding: 10px 12px;
  color: rgba(120, 98, 68, 0.72);
  user-select: none;
}

.dark .album-mystery-slot {
  border-color: rgba(148, 163, 184, 0.24);
  background: linear-gradient(160deg, rgba(30, 41, 59, 0.55), rgba(15, 23, 42, 0.48));
  color: rgba(148, 163, 184, 0.72);
}

.album-mystery-code {
  align-self: flex-start;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 10px;
  font-weight: 600;
  opacity: 0.75;
}

.album-mystery-q {
  display: flex;
  width: 38px;
  height: 38px;
  align-items: center;
  justify-content: center;
  border-radius: 9999px;
  border: 1px solid currentColor;
  background: rgba(120, 98, 68, 0.06);
  font-size: 16px;
  font-weight: 800;
  opacity: 0.7;
}

.album-mystery-foot {
  font-size: 9.5px;
  font-weight: 500;
  opacity: 0.6;
}

/* ==================== REFINED ARCHIVAL BOOKMARK TABS (ZERO LAYOUT SHIFT) ==================== */
.book-edge-tabs {
  display: none;
}

@media (min-width: 1024px) {
  .album-book-shell {
    padding-right: 46px;
  }

  .book-edge-tabs {
    position: absolute;
    top: 72px;
    right: 2px;
    z-index: 1;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .book-edge-tab {
    position: relative;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 5px;
    width: 48px;
    padding: 11px 6px 11px 8px;
    border-top-right-radius: 11px;
    border-bottom-right-radius: 11px;
    border: 1px solid rgba(120, 92, 54, 0.24);
    border-left: none;
    font-size: 11px;
    font-weight: 600;
    letter-spacing: 0.06em;
    box-shadow:
      3px 4px 10px -4px rgba(15, 23, 42, 0.24),
      inset 4px 0 6px -4px rgba(15, 23, 42, 0.16);
    transform: translateX(-5px);
    transition: transform 0.2s cubic-bezier(0.22, 1, 0.36, 1), background-color 0.2s ease, border-color 0.2s ease, color 0.2s ease;
  }

  .book-edge-tab:hover {
    transform: translateX(0);
  }

  .book-edge-tab.is-active {
    z-index: 4;
    transform: translateX(3px);
    border-color: rgba(217, 169, 89, 0.65);
    box-shadow:
      5px 6px 14px -4px rgba(15, 23, 42, 0.32),
      inset 0 1px 0 rgba(255, 245, 214, 0.35);
  }

  .book-edge-icon {
    width: 14px;
    height: 14px;
    flex-shrink: 0;
  }

  .book-edge-label {
    writing-mode: vertical-rl;
    text-orientation: upright;
    line-height: 1.1;
  }

  .book-edge-badge {
    position: absolute;
    top: -6px;
    right: -6px;
    min-width: 18px;
    height: 18px;
    padding: 0 4px;
    border-radius: 9999px;
    background: #be123c;
    color: #fff;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-size: 10px;
    font-weight: 700;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    box-shadow: 0 2px 6px rgba(190, 18, 60, 0.4);
  }

  /* Muted archival cloth / parchment bookmark tones */
  .tab-indigo { background: #edeae4; color: #3f4a6b; }
  .tab-indigo.is-active { background: linear-gradient(180deg, #3b466e, #2b3454); color: #f8f4ea; }

  .tab-amber { background: #f3ece0; color: #785224; }
  .tab-amber.is-active { background: linear-gradient(180deg, #a66c24, #7c4e17); color: #fffaf0; }

  .tab-rose { background: #f2e8e8; color: #7d3645; }
  .tab-rose.is-active { background: linear-gradient(180deg, #9d3a4f, #7a293b); color: #fff5f6; }

  .tab-emerald { background: #e8efe9; color: #2b5c4d; }
  .tab-emerald.is-active { background: linear-gradient(180deg, #2b6b58, #1e5042); color: #f0fdf8; }

  .dark .tab-indigo:not(.is-active) { background: #1d2336; color: #b8c2df; border-color: rgba(148, 163, 184, 0.2); }
  .dark .tab-amber:not(.is-active) { background: #262119; color: #e6cb99; border-color: rgba(212, 175, 90, 0.22); }
  .dark .tab-rose:not(.is-active) { background: #291c22; color: #e2b5bf; border-color: rgba(244, 114, 140, 0.2); }
  .dark .tab-emerald:not(.is-active) { background: #182723; color: #a7d5c6; border-color: rgba(110, 200, 168, 0.2); }
}

@media (prefers-reduced-motion: reduce) {
  .book-edge-tab,
  .album-card-holder {
    transition: none;
    transform: none;
  }
}
</style>
