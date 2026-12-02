<template>
  <AppLayout>
    <div class="mx-auto max-w-6xl space-y-6 pb-12">
      <!-- Top Header -->
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <div class="flex flex-wrap items-center gap-2.5">
            <router-link
              to="/games"
              class="inline-flex items-center gap-1 rounded-lg border border-gray-200 bg-white px-2.5 py-1 text-xs font-medium text-gray-600 transition-colors hover:bg-gray-50 dark:border-dark-700 dark:bg-dark-800 dark:text-dark-300 dark:hover:bg-dark-700"
            >
              ← {{ t('rewards.common.backToHub') }}
            </router-link>
            <h1 class="text-xl font-semibold tracking-tight text-gray-900 dark:text-white">
              {{ t('rewards.cards.title') }}
            </h1>
          </div>
          <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">
            {{ t('rewards.cards.subtitle') }}
          </p>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <button
            v-if="overview?.enabled"
            type="button"
            class="inline-flex items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-xs font-semibold text-gray-700 shadow-sm transition-colors hover:bg-gray-50 dark:border-dark-700 dark:bg-dark-800 dark:text-dark-200 dark:hover:bg-dark-700"
            @click="oddsModalOpen = true"
          >
            <span>📊</span>
            <span>{{ t('rewards.cards.oddsBtn') }}</span>
          </button>
          <button
            type="button"
            class="inline-flex items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-xs font-medium text-gray-700 shadow-sm transition-colors hover:bg-gray-50 dark:border-dark-700 dark:bg-dark-800 dark:text-dark-200 dark:hover:bg-dark-700"
            :disabled="loading"
            @click="loadAlbum(false)"
          >
            {{ t('rewards.common.refresh') }}
          </button>
        </div>
      </div>

      <!-- Loading Skeleton -->
      <div v-if="loading && !overview" class="space-y-4">
        <div class="h-32 animate-pulse rounded-2xl border border-gray-200 bg-gray-100/70 dark:border-dark-700 dark:bg-dark-800/70" />
        <div class="grid grid-cols-2 gap-4 sm:grid-cols-3 md:grid-cols-5">
          <div v-for="n in 10" :key="n" class="aspect-[3/4.25] animate-pulse rounded-2xl border border-gray-200 bg-gray-100/70 dark:border-dark-700 dark:bg-dark-800/70" />
        </div>
      </div>

      <!-- Disabled State -->
      <div
        v-else-if="overview && !overview.enabled"
        class="rounded-2xl border border-gray-200 bg-white p-10 text-center dark:border-dark-700 dark:bg-dark-800"
      >
        <p class="text-base font-medium text-gray-900 dark:text-white">{{ t('rewards.common.disabledTitle') }}</p>
        <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">{{ t('rewards.common.disabledDesc') }}</p>
      </div>

      <template v-else-if="overview">
        <!-- 1. In-Album Recent Drops Notification Strip (Zero External Noise!) -->
        <section
          class="rounded-2xl border p-4 shadow-sm transition-all"
          :class="
            overview.unread_count > 0
              ? 'border-indigo-300/90 bg-gradient-to-r from-indigo-50/90 via-sky-50/70 to-amber-50/70 dark:border-indigo-700/70 dark:from-indigo-950/50 dark:via-slate-900/90 dark:to-amber-950/30'
              : 'border-gray-200/80 bg-white dark:border-dark-700 dark:bg-dark-800/90'
          "
          data-test="cards-recent-drops-strip"
        >
          <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <div class="flex items-center gap-2.5">
              <span
                class="flex h-8 w-8 shrink-0 items-center justify-center rounded-xl text-sm"
                :class="overview.unread_count > 0 ? 'bg-indigo-600 text-white shadow-sm' : 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-dark-300'"
              >
                {{ overview.unread_count > 0 ? '✨' : '🗂️' }}
              </span>
              <div>
                <h2 class="text-sm font-semibold text-gray-900 dark:text-white">
                  {{
                    overview.unread_count > 0
                      ? t('rewards.cards.recentBannerTitle', { count: overview.unread_count })
                      : t('rewards.cards.recentDropsTitle')
                  }}
                </h2>
                <p v-if="overview.recent_drops.length === 0" class="text-xs text-gray-500 dark:text-dark-400">
                  {{ t('rewards.cards.recentBannerEmpty') }}
                </p>
              </div>
            </div>

            <div v-if="overview.unread_count > 0" class="flex flex-wrap items-center gap-2">
              <button
                type="button"
                data-test="cards-replay-btn"
                class="rounded-xl bg-gradient-to-r from-indigo-600 to-violet-600 px-3.5 py-1.5 text-xs font-semibold text-white shadow-sm transition-all hover:brightness-110"
                @click="openUnreadReplay"
              >
                ▶ {{ t('rewards.cards.replayReveal') }} ({{ unreadDrops.length }})
              </button>
              <button
                type="button"
                data-test="cards-mark-seen-btn"
                class="rounded-xl border border-gray-300/80 bg-white/90 px-3 py-1.5 text-xs font-medium text-gray-700 hover:bg-gray-50 disabled:opacity-45 dark:border-dark-600 dark:bg-dark-800 dark:text-dark-200"
                :disabled="busy"
                @click="handleMarkSeen"
              >
                {{ t('rewards.cards.markAllSeen') }}
              </button>
            </div>
          </div>

          <!-- Horizontal Quick Recent Drops Chips (No Hunting Through 75 Cards!) -->
          <div v-if="overview.recent_drops.length > 0" class="mt-3 flex gap-2 overflow-x-auto pb-1">
            <button
              v-for="drop in overview.recent_drops.slice(0, 12)"
              :key="drop.event_id"
              type="button"
              class="flex shrink-0 items-center gap-2 rounded-xl border px-3 py-1.5 text-left text-xs transition-all hover:-translate-y-0.5"
              :class="
                drop.is_unread
                  ? 'border-indigo-300 bg-white shadow-sm dark:border-indigo-700 dark:bg-dark-800'
                  : 'border-gray-200/80 bg-gray-50/80 dark:border-dark-700 dark:bg-dark-900/60'
              "
              @click="locateAndInspect(drop.card_id)"
            >
              <span class="h-2.5 w-2.5 shrink-0 rounded-full" :class="rarityDotClass(catalogById[drop.card_id]?.rarity)" />
              <div class="min-w-0">
                <div class="flex items-center gap-1.5">
                  <span class="max-w-[130px] truncate font-semibold text-gray-900 dark:text-white">
                    {{ catalogById[drop.card_id]?.name || drop.card_id }}
                  </span>
                  <span v-if="drop.is_new" class="rounded bg-emerald-500/15 px-1 text-[9.5px] font-bold text-emerald-700 dark:text-emerald-300">NEW</span>
                  <span v-if="drop.is_holo" class="rounded bg-amber-500/15 px-1 text-[9.5px] font-bold text-amber-700 dark:text-amber-300">✦</span>
                </div>
                <div class="text-[10px] text-gray-500 dark:text-dark-400">
                  {{ formatSource(drop.source) }} · {{ formatShortTime(drop.created_at) }}
                </div>
              </div>
            </button>
          </div>
        </section>

        <!-- 2. Completion Progress + Shards + Personal Showcase -->
        <div class="grid gap-4 lg:grid-cols-12">
          <!-- Left 7 cols: Dual Progress + Rarity Breakdown -->
          <div class="flex flex-col justify-between rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm lg:col-span-7 dark:border-dark-700 dark:bg-dark-800/90">
            <div class="grid gap-4 sm:grid-cols-2">
              <div>
                <div class="flex items-baseline justify-between text-xs">
                  <span class="font-semibold text-gray-700 dark:text-dark-200">{{ t('rewards.cards.progressTotal') }}</span>
                  <span class="font-mono font-bold text-primary-600 dark:text-primary-400" data-test="cards-progress-percent">
                    {{ overview.progress.owned }} / {{ overview.progress.total }} · {{ overview.progress.percent.toFixed(1) }}%
                  </span>
                </div>
                <div class="mt-2 h-2.5 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700">
                  <div
                    class="h-full rounded-full bg-gradient-to-r from-primary-500 to-cyan-500 transition-all duration-500"
                    :style="{ width: `${Math.min(100, overview.progress.percent)}%` }"
                  />
                </div>
              </div>

              <div>
                <div class="flex items-baseline justify-between text-xs">
                  <span class="font-semibold text-gray-700 dark:text-dark-200">✦ {{ t('rewards.cards.progressHolo') }}</span>
                  <span class="font-mono font-bold text-amber-600 dark:text-amber-400">
                    {{ overview.progress.holo_owned }} / {{ overview.progress.total }} · {{ overview.progress.holo_percent.toFixed(1) }}%
                  </span>
                </div>
                <div class="mt-2 h-2.5 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700">
                  <div
                    class="h-full rounded-full bg-gradient-to-r from-amber-400 via-fuchsia-500 to-cyan-400 transition-all duration-500"
                    :style="{ width: `${Math.min(100, overview.progress.holo_percent)}%` }"
                  />
                </div>
              </div>
            </div>

            <!-- 5-Tier Counters + Shards Strip -->
            <div class="mt-4 flex flex-wrap items-center justify-between gap-2 border-t border-gray-100 pt-3.5 dark:border-dark-700">
              <div class="flex flex-wrap items-center gap-1.5 text-[11px]">
                <span
                  v-for="r in RARITY_ORDER"
                  :key="r"
                  class="inline-flex items-center gap-1 rounded-full bg-gray-100 px-2.5 py-0.5 font-mono font-medium text-gray-700 dark:bg-dark-900 dark:text-dark-200"
                >
                  <span class="h-2 w-2 rounded-full" :class="rarityDotClass(r)" />
                  <span>{{ overview.progress.by_rarity[r]?.owned ?? 0 }}/{{ overview.progress.by_rarity[r]?.total ?? 0 }}</span>
                </span>
              </div>

              <div class="flex items-center gap-3 text-xs">
                <span class="font-semibold text-amber-600 dark:text-amber-400" data-test="cards-wallet-shards">
                  💎 {{ overview.wallet.shards }} {{ t('rewards.cards.shardsLabel') }}
                </span>
                <span v-if="overview.wallet.unopened_packs > 0" class="font-semibold text-fuchsia-600 dark:text-fuchsia-400">
                  🎁 {{ overview.wallet.unopened_packs }} {{ t('rewards.cards.unopenedGifts') }}
                </span>
              </div>
            </div>
          </div>

          <!-- Right 5 cols: Personal Showcase (up to 3) -->
          <div class="rounded-2xl border border-gray-200/80 bg-white p-4 shadow-sm lg:col-span-5 dark:border-dark-700 dark:bg-dark-800/90">
            <div class="flex items-center justify-between">
              <h2 class="text-xs font-semibold text-gray-800 dark:text-dark-100">
                🏆 {{ t('rewards.cards.showcaseTitle') }}
              </h2>
              <span class="font-mono text-[11px] text-gray-400">{{ overview.showcase_card_ids.length }} / 3</span>
            </div>

            <div v-if="showcaseItems.length > 0" class="mt-3 grid grid-cols-3 gap-2.5">
              <div v-for="item in showcaseItems" :key="item.card.card_id">
                <CollectibleCard
                  :card="item.card"
                  :owned="true"
                  :is-holo="item.owned.is_holo"
                  :count="item.owned.count"
                  :assets-base-url="overview.card_assets_base_url"
                  :compact="true"
                  @select="inspectCardId = item.card.card_id"
                />
              </div>
            </div>
            <div
              v-else
              class="mt-3 flex h-32 items-center justify-center rounded-xl border border-dashed border-gray-200 px-4 text-center text-xs text-gray-400 dark:border-dark-700 dark:text-dark-500"
            >
              {{ t('rewards.cards.showcaseEmpty') }}
            </div>
          </div>
        </div>

        <!-- 3. Shard Workshop & Auto-Salvage Bar -->
        <section class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
          <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <div>
              <h2 class="text-sm font-semibold text-gray-900 dark:text-white">
                ✨ {{ t('rewards.cards.workshopTitle') }}
              </h2>
              <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">
                {{ t('rewards.cards.workshopSubtitle') }}
              </p>
            </div>

            <!-- One-Click Salvage Duplicates -->
            <button
              type="button"
              data-test="cards-salvage-btn"
              class="inline-flex shrink-0 items-center justify-center gap-1.5 rounded-xl border px-3.5 py-2 text-xs font-semibold transition-all disabled:cursor-not-allowed disabled:opacity-45"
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

          <!-- Pack Quantity Toggle + 3 Permanent Packs (+ Gift Pack if owned) -->
          <div class="mt-4 flex flex-wrap items-center gap-2 text-xs">
            <span class="text-gray-500 dark:text-dark-400">×</span>
            <button
              v-for="q in quantityChoices"
              :key="q"
              type="button"
              class="rounded-lg border px-2.5 py-1 font-mono font-semibold transition-colors"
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

          <div class="mt-3 grid gap-3.5 md:grid-cols-3">
            <!-- Full Pool Pack -->
            <div class="flex flex-col justify-between rounded-2xl border border-gray-200/90 bg-gray-50/70 p-4 dark:border-dark-700 dark:bg-dark-900/50">
              <div>
                <div class="flex items-center justify-between">
                  <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.cards.packAllTitle') }}</h3>
                  <span class="rounded-full bg-sky-100 px-2 py-0.5 font-mono text-[11px] font-bold text-sky-700 dark:bg-sky-900/40 dark:text-sky-300">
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
                <div class="flex items-center justify-between">
                  <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('rewards.cards.packSeriesTitle') }}</h3>
                  <span class="rounded-full bg-indigo-100 px-2 py-0.5 font-mono text-[11px] font-bold text-indigo-700 dark:bg-indigo-900/40 dark:text-indigo-300">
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
                <div class="flex items-center justify-between">
                  <h3 class="text-sm font-semibold text-gray-900 dark:text-white">✦ {{ t('rewards.cards.packPremiumTitle') }}</h3>
                  <span class="rounded-full bg-amber-100 px-2 py-0.5 font-mono text-[11px] font-bold text-amber-800 dark:bg-amber-900/50 dark:text-amber-200">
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

          <!-- Complimentary Gift Packs Banner (Only when > 0) -->
          <div
            v-if="overview.wallet.unopened_packs > 0"
            class="mt-3.5 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-fuchsia-300/80 bg-fuchsia-50/70 px-4 py-3 dark:border-fuchsia-700/60 dark:bg-fuchsia-950/30"
          >
            <div>
              <div class="text-xs font-semibold text-fuchsia-900 dark:text-fuchsia-200">
                🎁 {{ t('rewards.cards.packGiftTitle') }} × {{ overview.wallet.unopened_packs }}
              </div>
              <div class="text-[11px] text-fuchsia-700 dark:text-fuchsia-300">{{ t('rewards.cards.packGiftDesc') }}</div>
            </div>
            <button
              type="button"
              class="rounded-xl bg-fuchsia-600 px-4 py-1.5 text-xs font-semibold text-white hover:bg-fuchsia-700 disabled:opacity-45"
              :disabled="busy"
              @click="handleOpenPack('gift')"
            >
              {{ t('rewards.cards.openGiftBtn') }}
            </button>
          </div>
        </section>

        <!-- 4. Lightweight Loose-Leaf Binder Album (5 Series Bookmarks + Zero-Traffic Unowned Slots) -->
        <section class="rounded-3xl border border-gray-200/90 bg-white p-4 shadow-sm sm:p-5 dark:border-dark-700 dark:bg-dark-800/90">
          <!-- Series Bookmark Tabs -->
          <div class="flex flex-wrap items-center gap-2 border-b border-gray-100 pb-3.5 dark:border-dark-700">
            <button
              v-for="s in overview.series"
              :key="s.series_key"
              type="button"
              class="inline-flex items-center gap-2 rounded-xl border px-3 py-2 text-xs font-semibold transition-all"
              :class="
                activeSeriesKey === s.series_key
                  ? 'border-primary-500 bg-primary-600 text-white shadow-sm'
                  : 'border-gray-200 bg-gray-50 text-gray-700 hover:border-gray-300 dark:border-dark-700 dark:bg-dark-900 dark:text-dark-200'
              "
              @click="activeSeriesKey = s.series_key"
            >
              <span>{{ s.name }}</span>
              <span
                class="rounded-full px-1.5 py-0.5 font-mono text-[10px]"
                :class="activeSeriesKey === s.series_key ? 'bg-white/20 text-white' : 'bg-gray-200/80 text-gray-600 dark:bg-dark-700 dark:text-dark-300'"
              >
                {{ s.owned }}/{{ s.total }}
              </span>
            </button>
          </div>

          <!-- Filter Row -->
          <div class="mt-3.5 flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-1.5">
              <button
                v-for="f in ownedFilters"
                :key="f.key"
                type="button"
                class="rounded-full px-3 py-1 text-xs font-medium transition-colors"
                :class="
                  ownedFilter === f.key
                    ? 'bg-gray-900 text-white dark:bg-white dark:text-gray-900'
                    : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-900 dark:text-dark-300'
                "
                @click="ownedFilter = f.key"
              >
                {{ f.label }}
              </button>
            </div>

            <div class="flex flex-wrap items-center gap-1.5">
              <button
                type="button"
                class="rounded-full px-2.5 py-1 text-[11px] font-medium"
                :class="!rarityFilter ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/40 dark:text-primary-300' : 'text-gray-500 hover:bg-gray-100 dark:text-dark-400 dark:hover:bg-dark-700'"
                @click="rarityFilter = ''"
              >
                {{ t('rewards.cards.filterAll') }}
              </button>
              <button
                v-for="r in RARITY_ORDER"
                :key="r"
                type="button"
                class="inline-flex items-center gap-1 rounded-full px-2.5 py-1 text-[11px] font-medium"
                :class="rarityFilter === r ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/40 dark:text-primary-300' : 'text-gray-500 hover:bg-gray-100 dark:text-dark-400 dark:hover:bg-dark-700'"
                @click="rarityFilter = rarityFilter === r ? '' : r"
              >
                <span class="h-2 w-2 rounded-full" :class="rarityDotClass(r)" />
                <span>{{ r === 'common' ? 'N' : r === 'rare' ? 'R' : r === 'epic' ? 'SR' : r === 'legendary' ? 'SSR' : 'MYTHIC' }}</span>
              </button>
            </div>
          </div>

          <!-- 15-Slot Loose-Leaf Binder Grid -->
          <transition name="binder-fade" mode="out-in">
            <div
              :key="`${activeSeriesKey}-${ownedFilter}-${rarityFilter}`"
              class="mt-4 grid grid-cols-2 gap-3.5 sm:grid-cols-3 md:grid-cols-5"
              data-test="cards-binder-grid"
            >
              <div
                v-for="card in filteredSeriesCards"
                :key="card.card_id"
                class="rounded-2xl bg-gray-100/70 p-1.5 ring-1 ring-gray-200/70 transition-transform duration-150 hover:-translate-y-0.5 dark:bg-dark-900/60 dark:ring-dark-700/70"
              >
                <CollectibleCard
                  :card="card"
                  :owned="Boolean(overview.owned[card.card_id])"
                  :is-holo="Boolean(overview.owned[card.card_id]?.is_holo)"
                  :count="overview.owned[card.card_id]?.count || 0"
                  :is-new="unreadCardIdSet.has(card.card_id)"
                  :series-label="seriesNameByKey[card.series_key]"
                  :source-hint="formatSourcesHint(card.sources)"
                  :assets-base-url="overview.card_assets_base_url"
                  :compact="true"
                  :highlight="highlightedCardId === card.card_id"
                  @select="onSelectBinderCard(card)"
                />
              </div>
            </div>
          </transition>
        </section>
      </template>

      <!-- Detail 3D Inspection Modal (Supports MYTHIC 1:1 Frame-Break & 3D Flip + Holo Upgrade) -->
      <Teleport to="body">
        <div
          v-if="inspectedCard && overview"
          class="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/80 p-4 backdrop-blur-md"
          @click.self="inspectCardId = null"
        >
          <div class="relative flex w-full max-w-md flex-col items-center rounded-3xl border border-white/15 bg-gradient-to-b from-slate-900 via-slate-900 to-slate-950 px-6 pb-6 pt-10 text-white shadow-2xl">
            <button
              type="button"
              class="absolute right-4 top-4 rounded-full bg-white/10 px-2.5 py-1 text-xs font-semibold text-slate-200 hover:bg-white/20"
              @click="inspectCardId = null"
            >
              ✕
            </button>

            <CollectibleCard
              :card="inspectedCard"
              :owned="true"
              :is-holo="Boolean(inspectedOwned?.is_holo)"
              :count="inspectedOwned?.count || 1"
              :first-obtained-at="inspectedOwned?.first_obtained_at"
              :first-source="inspectedOwned?.first_source"
              :series-label="seriesNameByKey[inspectedCard.series_key]"
              :assets-base-url="overview.card_assets_base_url"
              :compact="false"
              :flippable="true"
            />

            <p class="mt-4 text-center text-[11px] text-slate-400">
              {{ t('rewards.cards.tapToFlip') }}
            </p>
            <p class="mt-1.5 text-center text-xs leading-relaxed text-slate-300">
              「{{ inspectedCard.lore }}」
            </p>

            <!-- Action Buttons: Holo Upgrade & Showcase Pin -->
            <div class="mt-5 flex w-full flex-col gap-2 sm:flex-row">
              <button
                v-if="inspectedOwned && !inspectedOwned.is_holo"
                type="button"
                data-test="cards-upgrade-holo-btn"
                class="flex-1 rounded-xl bg-gradient-to-r from-amber-500 via-fuchsia-500 to-cyan-500 px-3.5 py-2.5 text-xs font-bold text-white shadow-md transition-all hover:brightness-110 disabled:cursor-not-allowed disabled:opacity-45"
                :disabled="busy || overview.wallet.shards < (overview.pricing.holo_upgrade_shards[inspectedCard.rarity] || 0)"
                @click="handleUpgradeHolo(inspectedCard.card_id)"
              >
                ✦ {{ t('rewards.cards.upgradeHoloBtn', { shards: overview.pricing.holo_upgrade_shards[inspectedCard.rarity] || 0 }) }}
              </button>
              <div
                v-else
                class="flex flex-1 items-center justify-center rounded-xl border border-amber-400/40 bg-amber-500/15 px-3 py-2.5 text-xs font-bold text-amber-200"
              >
                ✦ {{ t('rewards.cards.alreadyHoloLabel') }}
              </div>

              <button
                type="button"
                class="rounded-xl border border-white/20 bg-white/10 px-4 py-2.5 text-xs font-semibold text-white transition-colors hover:bg-white/20 disabled:opacity-45"
                :disabled="busy"
                @click="toggleShowcase(inspectedCard.card_id)"
              >
                {{
                  overview.showcase_card_ids.includes(inspectedCard.card_id)
                    ? t('rewards.cards.removeFromShowcase')
                    : t('rewards.cards.addToShowcase')
                }}
              </button>
            </div>
          </div>
        </div>
      </Teleport>

      <!-- Pack Open / Recent Unread Replay Reveal Stage -->
      <Teleport to="body">
        <div
          v-if="revealOpen && overview"
          class="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/85 p-4 backdrop-blur-md"
          @click.self="closeReveal"
        >
          <div class="max-h-[90vh] w-full max-w-4xl overflow-y-auto rounded-3xl border border-white/15 bg-gradient-to-b from-slate-900 to-slate-950 p-6 text-white shadow-2xl">
            <div class="flex items-center justify-between">
              <h3 class="text-base font-bold">
                ✨ {{ revealMode === 'replay' ? t('rewards.cards.revealReplayTitle') : t('rewards.cards.revealTitle') }}
              </h3>
              <button
                type="button"
                class="rounded-xl bg-white/10 px-3 py-1.5 text-xs font-semibold text-white hover:bg-white/20"
                @click="closeReveal"
              >
                {{ t('rewards.cards.closeModal') }}
              </button>
            </div>

            <div class="mt-6 grid grid-cols-2 gap-4 sm:grid-cols-3 md:grid-cols-5">
              <div
                v-for="(drop, idx) in revealItems"
                :key="`${drop.event_id}-${idx}`"
                class="flex flex-col items-center gap-1.5"
              >
                <CollectibleCard
                  v-if="catalogById[drop.card_id]"
                  :card="catalogById[drop.card_id]"
                  :owned="true"
                  :is-holo="drop.is_holo"
                  :is-new="drop.is_new"
                  :count="1"
                  :assets-base-url="overview.card_assets_base_url"
                  :compact="true"
                  @select="inspectFromReveal(drop.card_id)"
                />
                <div class="text-center text-[10.5px] text-slate-300">
                  <span v-if="drop.is_new" class="font-bold text-emerald-400">NEW · </span>
                  <span v-if="drop.is_new_holo" class="font-bold text-amber-300">✦ HOLO · </span>
                  <span v-if="drop.shards_awarded > 0" class="text-amber-300">+{{ drop.shards_awarded }} 💎</span>
                </div>
              </div>
            </div>
          </div>
        </div>
      </Teleport>

      <!-- Probability Disclosure Modal -->
      <Teleport to="body">
        <div
          v-if="oddsModalOpen && overview"
          class="fixed inset-0 z-50 flex items-center justify-center bg-black/55 p-4 backdrop-blur-sm"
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
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import CollectibleCard from '@/components/rewards/CollectibleCard.vue'
import { useAppStore } from '@/stores'
import { rewardsAPI } from '@/api/rewards'
import type {
  CardCatalogItem,
  CardDropResult,
  CardPackType,
  CardRarity,
  CardSource,
  CardsOverview,
  RecentCardDrop,
} from '@/types/rewards'

const CATALOG_CACHE_KEY = 'sub2_card_catalog_v1'
const RARITY_ORDER: CardRarity[] = ['common', 'rare', 'epic', 'legendary', 'mythic']

const { t } = useI18n()
const appStore = useAppStore()

const loading = ref(false)
const busy = ref(false)
const overview = ref<CardsOverview | null>(null)
const catalog = ref<CardCatalogItem[]>([])

const activeSeriesKey = ref('')
const ownedFilter = ref<'all' | 'owned' | 'unowned' | 'holo'>('all')
const rarityFilter = ref<CardRarity | ''>('')
const highlightedCardId = ref('')
const inspectCardId = ref<string | null>(null)

const selectedPackSeries = ref('')
const openQty = ref(1)
const oddsModalOpen = ref(false)

const revealOpen = ref(false)
const revealMode = ref<'pack' | 'replay'>('pack')
const revealItems = ref<Array<Pick<CardDropResult, 'event_id' | 'card_id' | 'is_new' | 'is_holo' | 'is_new_holo' | 'shards_awarded'>>>([])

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

const ownedFilters = computed(() => [
  { key: 'all' as const, label: t('rewards.cards.filterAll') },
  { key: 'owned' as const, label: t('rewards.cards.filterOwned') },
  { key: 'unowned' as const, label: t('rewards.cards.filterUnowned') },
  { key: 'holo' as const, label: t('rewards.cards.filterHolo') },
])

const filteredSeriesCards = computed(() => {
  if (!overview.value) return []
  return catalog.value
    .filter((c) => c.series_key === activeSeriesKey.value)
    .filter((c) => c.enabled || Boolean(overview.value?.owned[c.card_id]))
    .filter((c) => {
      const own = overview.value?.owned[c.card_id]
      if (ownedFilter.value === 'owned') return Boolean(own)
      if (ownedFilter.value === 'unowned') return !own
      if (ownedFilter.value === 'holo') return Boolean(own?.is_holo)
      return true
    })
    .filter((c) => (!rarityFilter.value ? true : c.rarity === rarityFilter.value))
    .sort((a, b) => a.sort_order - b.sort_order)
})

const inspectedCard = computed(() => (inspectCardId.value ? catalogById.value[inspectCardId.value] || null : null))
const inspectedOwned = computed(() => (inspectCardId.value ? overview.value?.owned[inspectCardId.value] || null : null))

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

function formatSourcesHint(sources?: CardSource[]): string {
  if (!sources || sources.length === 0) return ''
  return sources.slice(0, 2).map((s) => formatSource(s)).join(' / ')
}

function formatShortTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  return `${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

function readCachedCatalog(): { revision: number; items: CardCatalogItem[] } | null {
  try {
    const raw = window.sessionStorage.getItem(CATALOG_CACHE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw)
    if (typeof parsed?.revision === 'number' && Array.isArray(parsed?.items) && parsed.items.length > 0) {
      return parsed
    }
  } catch {
    // ignore storage errors
  }
  return null
}

function writeCachedCatalog(revision: number, items: CardCatalogItem[]) {
  try {
    window.sessionStorage.setItem(CATALOG_CACHE_KEY, JSON.stringify({ revision, items }))
  } catch {
    // ignore storage quota errors
  }
}

async function loadAlbum(allowCachedCatalog = true) {
  loading.value = true
  try {
    const cached = allowCachedCatalog ? readCachedCatalog() : null
    const needCatalog = !cached || catalog.value.length === 0
    let res = await rewardsAPI.getCards(needCatalog)
    if (!needCatalog && cached && res.catalog_revision !== cached.revision) {
      res = await rewardsAPI.getCards(true)
    }
    overview.value = res
    if (res.catalog && res.catalog.length > 0) {
      catalog.value = res.catalog
      writeCachedCatalog(res.catalog_revision, res.catalog)
    } else if (cached) {
      catalog.value = cached.items
    }
    if (!activeSeriesKey.value && res.series?.length > 0) {
      activeSeriesKey.value = res.series[0].series_key
    }
    if (!selectedPackSeries.value && res.series?.length > 0) {
      const firstEnabled = res.series.find((s) => s.enabled) || res.series[0]
      selectedPackSeries.value = firstEnabled.series_key
    }
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  } finally {
    loading.value = false
  }
}

function onSelectBinderCard(card: CardCatalogItem) {
  if (overview.value?.owned[card.card_id]) {
    inspectCardId.value = card.card_id
  } else {
    const hint = formatSourcesHint(card.sources)
    appStore.showSuccess(hint ? `${card.code} · ${hint}` : t('rewards.cards.unownedLabel'))
  }
}

function locateAndInspect(cardId: string) {
  const card = catalogById.value[cardId]
  if (!card) return
  activeSeriesKey.value = card.series_key
  ownedFilter.value = 'all'
  rarityFilter.value = ''
  highlightedCardId.value = cardId
  if (overview.value?.owned[cardId]) {
    inspectCardId.value = cardId
  }
  window.setTimeout(() => {
    if (highlightedCardId.value === cardId) highlightedCardId.value = ''
  }, 3000)
}

function openUnreadReplay() {
  if (unreadDrops.value.length === 0) return
  revealMode.value = 'replay'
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
  busy.value = true
  try {
    const maxId = overview.value.recent_drops[0]?.event_id
    const res = await rewardsAPI.markCardsSeen(maxId)
    overview.value.last_seen_drop_id = res.last_seen_drop_id
    overview.value.unread_count = res.unread_count
    overview.value.recent_drops = overview.value.recent_drops.map((d) => ({ ...d, is_unread: false }))
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  } finally {
    busy.value = false
  }
}

async function handleOpenPack(packType: CardPackType) {
  if (!overview.value) return
  busy.value = true
  try {
    const qty = packType === 'gift' ? 1 : openQty.value
    const res = await rewardsAPI.openCardPack({
      pack_type: packType,
      series_key: packType === 'series' ? selectedPackSeries.value : undefined,
      quantity: qty,
    })
    revealMode.value = 'pack'
    revealItems.value = res.results
    revealOpen.value = true
    await loadAlbum(true)
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  } finally {
    busy.value = false
  }
}

async function handleSalvageAll() {
  if (!overview.value) return
  busy.value = true
  try {
    const res = await rewardsAPI.salvageCards()
    appStore.showSuccess(
      t('rewards.cards.salvageSuccess', {
        copies: res.salvaged_copies,
        shards: res.shards_gained,
      }),
    )
    await loadAlbum(true)
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  } finally {
    busy.value = false
  }
}

async function handleUpgradeHolo(cardId: string) {
  if (!overview.value) return
  busy.value = true
  try {
    await rewardsAPI.upgradeCardHolo(cardId)
    appStore.showSuccess(t('rewards.cards.upgradeHoloSuccess'))
    await loadAlbum(true)
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  } finally {
    busy.value = false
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
    overview.value.showcase_card_ids = res.showcase_card_ids
    appStore.showSuccess(t('rewards.cards.showcaseSaved'))
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  } finally {
    busy.value = false
  }
}

onMounted(() => {
  void loadAlbum(true)
})
</script>

<style scoped>
.binder-fade-enter-active,
.binder-fade-leave-active {
  transition: opacity 0.18s ease, transform 0.18s ease;
}
.binder-fade-enter-from {
  opacity: 0;
  transform: translateY(4px);
}
.binder-fade-leave-to {
  opacity: 0;
  transform: translateY(-4px);
}
</style>
