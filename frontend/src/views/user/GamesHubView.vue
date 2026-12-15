<template>
  <AppLayout>
    <div class="mx-auto max-w-6xl space-y-6 pb-8">
      <!-- Page Header -->
      <div class="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <div>
          <h1 class="text-2xl font-semibold tracking-tight text-gray-900 dark:text-white sm:text-[26px]">
            {{ t('rewards.games.hubTitle') }}
          </h1>
          <p class="mt-1.5 text-sm text-gray-500 dark:text-[#98a1b5]">
            {{ t('rewards.games.hubSubtitle') }}
          </p>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <CardAlbumBookEntry
            data-test="game-card-collection"
            @open="openCardAlbum('gallery')"
          />
        </div>
      </div>

      <!-- Disabled -->
      <div
        v-if="allModulesDisabled"
        class="rounded-3xl border border-gray-200/80 bg-white/95 p-10 text-center dark:border-white/[0.095] dark:bg-[#1b202e]/90"
      >
        <p class="text-base font-medium text-gray-900 dark:text-white">{{ t('rewards.common.disabledTitle') }}</p>
        <p class="mt-1 text-sm text-gray-500 dark:text-[#98a1b5]">{{ t('rewards.common.disabledDesc') }}</p>
      </div>

      <template v-else>
        <!-- Top Status Strip: Wallet + Daily Arcade Bonus Status -->
        <div class="grid gap-4 lg:grid-cols-12">
          <div class="flex flex-col justify-between rounded-3xl border border-gray-200/80 bg-white/95 p-5 shadow-sm lg:col-span-7 dark:border-white/[0.095] dark:bg-[#1b202e]/90 dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.06)]">
            <div class="flex items-start justify-between gap-3">
              <div>
                <h2 class="text-sm font-semibold text-gray-900 dark:text-white">
                  {{ t('rewards.games.dailyCheckinCardTitle') }}
                </h2>
                <p class="mt-1 text-xs text-gray-500 dark:text-[#98a1b5]">
                  {{
                    minigames?.daily_claimed_today
                      ? t('rewards.games.dailyCheckinClaimed')
                      : t('rewards.games.dailyCheckinReady')
                  }}
                </p>
              </div>
              <span
                class="shrink-0 rounded-full px-3 py-1 text-xs font-semibold"
                :class="
                  minigames?.daily_claimed_today
                    ? 'bg-emerald-100 text-emerald-700 dark:border dark:border-emerald-400/25 dark:bg-emerald-500/15 dark:text-emerald-200'
                    : 'bg-violet-50 text-violet-700 dark:border dark:border-violet-400/25 dark:bg-violet-500/15 dark:text-violet-200'
                "
              >
                {{ minigames?.daily_claimed_today ? t('rewards.games.dailyCheckinClaimed') : '0 / 1' }}
              </span>
            </div>
            <p v-if="minigames" class="mt-3 text-xs font-medium text-gray-700 dark:text-[#d5dce8]">
              {{
                minigames.daily_reward_bonus_credit > 0
                  ? t('rewards.games.dailyCheckinRewardWithCredit', {
                      coins: minigames.daily_reward_coins,
                      drops: minigames.daily_reward_water_drops,
                      credit: `$${minigames.daily_reward_bonus_credit.toFixed(2)}`,
                    })
                  : t('rewards.games.dailyCheckinRewardSummary', {
                      coins: minigames.daily_reward_coins,
                      drops: minigames.daily_reward_water_drops,
                    })
              }}
            </p>
          </div>

          <div class="grid grid-cols-3 gap-2.5 rounded-3xl border border-gray-200/80 bg-white/95 p-4 shadow-sm lg:col-span-5 dark:border-white/[0.095] dark:bg-[#1b202e]/90 dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.06)]">
            <div class="flex flex-col justify-center rounded-2xl border border-gray-100 bg-gray-50/90 p-3 text-center dark:border-white/[0.07] dark:bg-[#131723]/75">
              <span class="text-lg font-bold tabular-nums text-amber-600 dark:text-amber-300">{{ farm?.wallet.farm_coins ?? 0 }}</span>
              <span class="mt-0.5 text-[11px] text-gray-500 dark:text-[#98a1b5]">{{ t('rewards.common.coinsUnit') }}</span>
            </div>
            <div class="flex flex-col justify-center rounded-2xl border border-gray-100 bg-gray-50/90 p-3 text-center dark:border-white/[0.07] dark:bg-[#131723]/75">
              <span class="text-lg font-bold tabular-nums text-sky-600 dark:text-sky-300">{{ farm?.wallet.water_drops ?? 0 }}</span>
              <span class="mt-0.5 text-[11px] text-gray-500 dark:text-[#98a1b5]">{{ t('rewards.common.dropsUnit') }}</span>
            </div>
            <div class="flex flex-col justify-center rounded-2xl border border-gray-100 bg-gray-50/90 p-3 text-center dark:border-white/[0.07] dark:bg-[#131723]/75">
              <span class="text-lg font-bold tabular-nums text-emerald-600 dark:text-emerald-300">{{ farm?.wallet.lottery_tickets ?? 0 }}</span>
              <span class="mt-0.5 text-[11px] text-gray-500 dark:text-[#98a1b5]">{{ t('rewards.common.ticketsUnit') }}</span>
            </div>
          </div>
        </div>

        <!-- Game Cards Grid -->
        <div class="grid gap-5 md:grid-cols-2" data-test="games-hub-grid">
          <article
            v-for="card in gameCards"
            :key="card.id"
            class="group flex flex-col overflow-hidden rounded-3xl border border-gray-200/85 bg-white/95 shadow-sm transition-all duration-200 hover:-translate-y-0.5 hover:border-violet-300/80 hover:shadow-xl dark:border-white/[0.095] dark:bg-[#1b202e]/90 dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.06)] dark:hover:border-violet-400/35"
            :data-test="`game-card-${card.id}`"
            @pointerenter="handlePrefetchGame(card.id)"
            @focusin="handlePrefetchGame(card.id)"
          >
            <!-- Preview Artwork -->
            <router-link :to="card.route" class="block">
              <GameCardArtwork :game="card.artwork" />
            </router-link>

            <!-- Card Body -->
            <div class="flex flex-1 flex-col p-5">
              <div class="flex items-start justify-between gap-3">
                <div>
                  <div class="flex items-center gap-2">
                    <h2 class="text-base font-semibold text-gray-900 dark:text-white">{{ card.title }}</h2>
                    <span class="rounded-full bg-gray-100 px-2.5 py-0.5 text-[11px] font-medium text-gray-600 dark:bg-white/[0.08] dark:text-[#c7cedd]">
                      {{ card.tag }}
                    </span>
                  </div>
                </div>
                <span
                  v-if="card.badge"
                  class="shrink-0 rounded-full px-2.5 py-0.5 text-xs font-semibold"
                  :class="card.badgeClass"
                >
                  {{ card.badge }}
                </span>
              </div>

              <p class="mt-2.5 flex-1 text-xs leading-relaxed text-gray-600 dark:text-[#b2b9c9]">
                {{ card.description }}
              </p>

              <!-- Perk Strip -->
              <div class="mt-4 flex items-center gap-2 rounded-2xl border border-gray-100 bg-gray-50/90 px-3.5 py-2.5 text-[11px] font-medium text-gray-700 dark:border-white/[0.07] dark:bg-[#131723]/70 dark:text-[#d5dce8]">
                <svg class="h-3.5 w-3.5 shrink-0 text-emerald-600 dark:text-emerald-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M9.813 15.904L9 18.75l-.813-2.846a4.5 4.5 0 00-3.09-3.09L2.25 12l2.846-.813a4.5 4.5 0 003.09-3.09L9 5.25l.813 2.846a4.5 4.5 0 003.09 3.09L15.75 12l-2.846.813a4.5 4.5 0 00-3.09 3.09z" />
                </svg>
                <span>{{ card.perk }}</span>
              </div>

              <!-- Footer: Personal Stats + CTA -->
              <div class="mt-4 flex items-center justify-between gap-3 border-t border-gray-100 pt-3.5 dark:border-white/[0.08]">
                <div class="text-xs text-gray-500 dark:text-[#98a1b5]">
                  {{ card.statsText }}
                </div>
                <router-link
                  :to="card.route"
                  class="inline-flex items-center gap-1.5 rounded-full bg-gray-900 px-4 py-2 text-xs font-semibold text-white shadow-sm transition-colors hover:bg-gray-800 dark:bg-white dark:text-[#11141d] dark:hover:bg-[#edeff5]"
                >
                  {{ card.ctaLabel }}
                  <span aria-hidden="true">→</span>
                </router-link>
              </div>
            </div>
          </article>
        </div>
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import GameCardArtwork from '@/components/games/GameCardArtwork.vue'
import CardAlbumBookEntry from '@/components/rewards/CardAlbumBookEntry.vue'
import { useCardAlbumModal } from '@/composables/useCardAlbumModal'
import { useGamesHubCache } from '@/composables/useGamesHubCache'
import { onRewardsChanged } from '@/api/rewards'
import type { MinigameKey } from '@/types/rewards'

const { t } = useI18n()
const { openCardAlbum, prefetchCardAlbum } = useCardAlbumModal()
const { farm, minigames, ensureFarmData, ensureMinigamesData, preloadGameChunk } = useGamesHubCache()
let albumPrefetchTimer: number | null = null
let gamesPrefetchTimer: number | null = null
let stopRewardsListener: (() => void) | null = null

const allModulesDisabled = computed(
  () => farm.value !== null && minigames.value !== null && !farm.value.enabled && !minigames.value.enabled,
)

function handlePrefetchGame(cardId: string) {
  void preloadGameChunk(cardId === 'farm' ? 'farm' : 'play')
}

function getRecord(key: MinigameKey) {
  return minigames.value?.records.find((r) => r.game_key === key)
}

const farmReadyCount = computed(() => (farm.value?.plots || []).filter((p) => p.ready).length)
const farmGrowingCount = computed(() => (farm.value?.plots || []).filter((p) => p.crop_key && !p.ready).length)

const gameCards = computed(() => {
  const thresholds = minigames.value?.thresholds || { turtle_run: 300, '2048': 256, minesweeper: 1 }
  const cards: Array<{
    id: string
    artwork: 'farm' | 'turtle_run' | '2048' | 'minesweeper'
    route: string
    title: string
    tag: string
    description: string
    perk: string
    statsText: string
    badge: string
    badgeClass: string
    ctaLabel: string
  }> = []

  if (!farm.value || farm.value.enabled) {
    const unlocked = farm.value?.unlocked_plots ?? 4
    const ready = farmReadyCount.value
    const growing = farmGrowingCount.value
    cards.push({
      id: 'farm',
      artwork: 'farm',
      route: '/games/farm',
      title: t('rewards.games.cards.farm.title'),
      tag: t('rewards.games.cards.farm.tag'),
      description: t('rewards.games.cards.farm.desc'),
      perk: t('rewards.games.cards.farm.perk'),
      statsText:
        ready > 0
          ? `${t('rewards.games.farmStatusUnlocked', { count: unlocked })} · ${t('rewards.games.farmStatusReady', { count: ready })}`
          : `${t('rewards.games.farmStatusUnlocked', { count: unlocked })} · ${t('rewards.games.farmStatusGrowing', { count: growing })}`,
      badge: ready > 0 ? t('rewards.games.farmStatusReady', { count: ready }) : '',
      badgeClass: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300',
      ctaLabel: t('rewards.games.enterFarm'),
    })
  }

  if (!minigames.value || minigames.value.enabled) {
    const turtleRec = getRecord('turtle_run')
    cards.push({
      id: 'turtle_run',
      artwork: 'turtle_run',
      route: '/games/turtle-run',
      title: t('rewards.games.cards.turtle_run.title'),
      tag: t('rewards.games.cards.turtle_run.tag'),
      description: t('rewards.games.cards.turtle_run.desc'),
      perk: t('rewards.games.cards.turtle_run.perk', { threshold: thresholds.turtle_run }),
      statsText: turtleRec
        ? `${t('rewards.games.personalBest')}: ${turtleRec.best_score} · ${t('rewards.games.playCount', { count: turtleRec.play_count })}`
        : t('rewards.games.noRecordYet'),
      badge: turtleRec ? `Best ${turtleRec.best_score}` : '',
      badgeClass: 'bg-teal-100 text-teal-800 dark:bg-teal-900/40 dark:text-teal-200',
      ctaLabel: t('rewards.games.startPlaying'),
    })

    const rec2048 = getRecord('2048')
    cards.push({
      id: '2048',
      artwork: '2048',
      route: '/games/2048',
      title: t('rewards.games.cards.2048.title'),
      tag: t('rewards.games.cards.2048.tag'),
      description: t('rewards.games.cards.2048.desc'),
      perk: t('rewards.games.cards.2048.perk', { threshold: thresholds['2048'] }),
      statsText: rec2048
        ? `${t('rewards.games.personalBest')}: ${rec2048.best_score} · ${t('rewards.games.playCount', { count: rec2048.play_count })}`
        : t('rewards.games.noRecordYet'),
      badge: rec2048 ? `Best ${rec2048.best_score}` : '',
      badgeClass: 'bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-200',
      ctaLabel: t('rewards.games.startPlaying'),
    })

    const recMine = getRecord('minesweeper')
    cards.push({
      id: 'minesweeper',
      artwork: 'minesweeper',
      route: '/games/minesweeper',
      title: t('rewards.games.cards.minesweeper.title'),
      tag: t('rewards.games.cards.minesweeper.tag'),
      description: t('rewards.games.cards.minesweeper.desc'),
      perk: t('rewards.games.cards.minesweeper.perk'),
      statsText: recMine
        ? `${t('rewards.games.personalBest')}: ${recMine.best_score} · ${t('rewards.games.playCount', { count: recMine.play_count })}`
        : t('rewards.games.noRecordYet'),
      badge: recMine ? `${recMine.best_score} Win` : '',
      badgeClass: 'bg-indigo-100 text-indigo-800 dark:bg-indigo-900/40 dark:text-indigo-200',
      ctaLabel: t('rewards.games.startPlaying'),
    })
  }

  return cards
})

async function loadHub(force = false) {
  await Promise.allSettled([
    ensureFarmData({ force, silent: true }),
    ensureMinigamesData({ force, silent: true }),
  ])
}

onMounted(() => {
  void loadHub(false)
  const listener = onRewardsChanged(() => {
    void loadHub(true)
  })
  stopRewardsListener = listener.off
  gamesPrefetchTimer = window.setTimeout(() => {
    void preloadGameChunk('farm')
    void preloadGameChunk('play')
  }, 260)
  albumPrefetchTimer = window.setTimeout(() => {
    prefetchCardAlbum()
  }, 450)
})

onBeforeUnmount(() => {
  if (stopRewardsListener) {
    stopRewardsListener()
    stopRewardsListener = null
  }
  if (gamesPrefetchTimer !== null) {
    window.clearTimeout(gamesPrefetchTimer)
    gamesPrefetchTimer = null
  }
  if (albumPrefetchTimer !== null) {
    window.clearTimeout(albumPrefetchTimer)
    albumPrefetchTimer = null
  }
})
</script>
