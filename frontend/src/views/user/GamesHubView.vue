<template>
  <AppLayout>
    <div class="mx-auto max-w-6xl space-y-6 pb-8">
      <!-- Page Header -->
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h1 class="text-xl font-semibold tracking-tight text-gray-900 dark:text-white">
            {{ t('rewards.games.hubTitle') }}
          </h1>
          <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">
            {{ t('rewards.games.hubSubtitle') }}
          </p>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <router-link
            to="/rewards"
            class="inline-flex items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-sm font-medium text-gray-700 shadow-sm transition-colors hover:bg-gray-50 dark:border-dark-700 dark:bg-dark-800 dark:text-dark-100 dark:hover:bg-dark-700"
          >
            {{ t('rewards.common.goToRewards') }}
          </router-link>
        </div>
      </div>

      <!-- Loading -->
      <div v-if="loading && !overview" class="grid gap-5 md:grid-cols-2">
        <div v-for="n in 4" :key="n" class="h-72 animate-pulse rounded-2xl border border-gray-200 bg-gray-100/70 dark:border-dark-700 dark:bg-dark-800/70" />
      </div>

      <!-- Disabled -->
      <div
        v-else-if="overview && !overview.enabled"
        class="rounded-2xl border border-gray-200 bg-white p-10 text-center dark:border-dark-700 dark:bg-dark-800"
      >
        <p class="text-base font-medium text-gray-900 dark:text-white">{{ t('rewards.common.disabledTitle') }}</p>
        <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">{{ t('rewards.common.disabledDesc') }}</p>
      </div>

      <template v-else>
        <!-- Top Status Strip: Wallet + Daily Arcade Bonus Status -->
        <div class="grid gap-4 lg:grid-cols-12">
          <div class="flex flex-col justify-between rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm lg:col-span-7 dark:border-dark-700 dark:bg-dark-800/90">
            <div class="flex items-start justify-between gap-3">
              <div>
                <h2 class="text-sm font-semibold text-gray-900 dark:text-white">
                  {{ t('rewards.games.dailyCheckinCardTitle') }}
                </h2>
                <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">
                  {{
                    minigames?.daily_claimed_today
                      ? t('rewards.games.dailyCheckinClaimed')
                      : t('rewards.games.dailyCheckinReady')
                  }}
                </p>
              </div>
              <span
                class="shrink-0 rounded-full px-2.5 py-1 text-xs font-semibold"
                :class="
                  minigames?.daily_claimed_today
                    ? 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300'
                    : 'bg-primary-50 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
                "
              >
                {{ minigames?.daily_claimed_today ? t('rewards.games.dailyCheckinClaimed') : '0 / 1' }}
              </span>
            </div>
            <p v-if="minigames" class="mt-3 text-xs font-medium text-gray-700 dark:text-dark-200">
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

          <div class="grid grid-cols-3 gap-2.5 rounded-2xl border border-gray-200/80 bg-white p-4 shadow-sm lg:col-span-5 dark:border-dark-700 dark:bg-dark-800/90">
            <div class="flex flex-col justify-center rounded-xl bg-gray-50 p-3 text-center dark:bg-dark-900/60">
              <span class="text-lg font-bold text-amber-600 dark:text-amber-400">{{ overview?.wallet.farm_coins ?? 0 }}</span>
              <span class="mt-0.5 text-[11px] text-gray-500 dark:text-dark-400">{{ t('rewards.common.coinsUnit') }}</span>
            </div>
            <div class="flex flex-col justify-center rounded-xl bg-gray-50 p-3 text-center dark:bg-dark-900/60">
              <span class="text-lg font-bold text-sky-600 dark:text-sky-400">{{ overview?.wallet.water_drops ?? 0 }}</span>
              <span class="mt-0.5 text-[11px] text-gray-500 dark:text-dark-400">{{ t('rewards.common.dropsUnit') }}</span>
            </div>
            <div class="flex flex-col justify-center rounded-xl bg-gray-50 p-3 text-center dark:bg-dark-900/60">
              <span class="text-lg font-bold text-emerald-600 dark:text-emerald-400">{{ overview?.wallet.lottery_tickets ?? 0 }}</span>
              <span class="mt-0.5 text-[11px] text-gray-500 dark:text-dark-400">{{ t('rewards.common.ticketsUnit') }}</span>
            </div>
          </div>
        </div>

        <!-- Zero-Noise Card Album Entry Banner (Opens Hardcover Book Modal directly) -->
        <button
          type="button"
          data-test="game-card-collection"
          class="group flex w-full flex-col justify-between gap-4 overflow-hidden rounded-2xl border border-indigo-200/80 bg-gradient-to-r from-slate-900 via-indigo-950 to-slate-900 p-5 text-left text-white shadow-sm transition-all duration-200 hover:-translate-y-0.5 hover:border-indigo-400 hover:shadow-lg sm:flex-row sm:items-center dark:border-indigo-800/70"
          @click="openCardAlbum('gallery')"
        >
          <div class="flex items-center gap-4">
            <div class="flex h-12 w-12 shrink-0 items-center justify-center rounded-2xl bg-gradient-to-br from-cyan-400 via-fuchsia-500 to-amber-400 text-xl shadow-md">
              📖
            </div>
            <div>
              <div class="flex flex-wrap items-center gap-2">
                <h2 class="text-base font-bold tracking-tight text-white">{{ t('rewards.cards.title') }}</h2>
                <span class="rounded-full bg-white/15 px-2.5 py-0.5 text-[10.5px] font-semibold text-cyan-200">
                  75 TCG · HOLO · MYTHIC
                </span>
              </div>
              <p class="mt-1 text-xs text-slate-300">
                {{ t('rewards.cards.hubCardDesc') }}
              </p>
            </div>
          </div>
          <span class="inline-flex shrink-0 items-center gap-1.5 self-start rounded-xl bg-white/15 px-4 py-2 text-xs font-semibold text-white transition-colors group-hover:bg-white/25 sm:self-center">
            {{ t('rewards.cards.enterAlbum') }} →
          </span>
        </button>

        <!-- Game Cards Grid -->
        <div class="grid gap-5 md:grid-cols-2" data-test="games-hub-grid">
          <article
            v-for="card in gameCards"
            :key="card.id"
            class="group flex flex-col overflow-hidden rounded-2xl border border-gray-200/90 bg-white shadow-sm transition-all duration-200 hover:-translate-y-0.5 hover:border-primary-300 hover:shadow-lg dark:border-dark-700 dark:bg-dark-800/90 dark:hover:border-primary-700"
            :data-test="`game-card-${card.id}`"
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
                    <span class="rounded-full bg-gray-100 px-2.5 py-0.5 text-[11px] font-medium text-gray-600 dark:bg-dark-700 dark:text-dark-300">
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

              <p class="mt-2.5 flex-1 text-xs leading-relaxed text-gray-600 dark:text-dark-300">
                {{ card.description }}
              </p>

              <!-- Perk Strip -->
              <div class="mt-4 flex items-center gap-2 rounded-xl bg-gray-50 px-3 py-2 text-[11px] font-medium text-gray-700 dark:bg-dark-900/60 dark:text-dark-200">
                <svg class="h-3.5 w-3.5 shrink-0 text-emerald-600 dark:text-emerald-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M9.813 15.904L9 18.75l-.813-2.846a4.5 4.5 0 00-3.09-3.09L2.25 12l2.846-.813a4.5 4.5 0 003.09-3.09L9 5.25l.813 2.846a4.5 4.5 0 003.09 3.09L15.75 12l-2.846.813a4.5 4.5 0 00-3.09 3.09z" />
                </svg>
                <span>{{ card.perk }}</span>
              </div>

              <!-- Footer: Personal Stats + CTA -->
              <div class="mt-4 flex items-center justify-between gap-3 border-t border-gray-100 pt-3.5 dark:border-dark-700">
                <div class="text-xs text-gray-500 dark:text-dark-400">
                  {{ card.statsText }}
                </div>
                <router-link
                  :to="card.route"
                  class="inline-flex items-center gap-1.5 rounded-xl bg-primary-600 px-4 py-2 text-xs font-semibold text-white shadow-sm transition-colors hover:bg-primary-700"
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
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import GameCardArtwork from '@/components/games/GameCardArtwork.vue'
import { useCardAlbumModal } from '@/composables/useCardAlbumModal'
import { rewardsAPI } from '@/api/rewards'
import type { FarmOverview, MinigameKey, MinigamesOverview, RewardsOverview } from '@/types/rewards'

const { t } = useI18n()
const { openCardAlbum } = useCardAlbumModal()

const loading = ref(false)
const overview = ref<RewardsOverview | null>(null)
const farm = ref<FarmOverview | null>(null)
const minigames = ref<MinigamesOverview | null>(null)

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

  if (!overview.value || overview.value.farm_enabled) {
    const unlocked = farm.value?.unlocked_plots ?? overview.value?.membership.unlocked_plots ?? 4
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

  if (!overview.value || overview.value.minigames_enabled) {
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

async function loadHub() {
  loading.value = true
  try {
    const [ov, fm, mg] = await Promise.allSettled([
      rewardsAPI.getOverview(),
      rewardsAPI.getFarm(),
      rewardsAPI.getMinigames(),
    ])
    if (ov.status === 'fulfilled') overview.value = ov.value
    if (fm.status === 'fulfilled') farm.value = fm.value
    if (mg.status === 'fulfilled') minigames.value = mg.value
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  void loadHub()
})
</script>
