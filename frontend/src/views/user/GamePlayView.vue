<template>
  <AppLayout>
    <div class="mx-auto max-w-4xl space-y-5 pb-8">
      <!-- Header -->
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div class="flex items-center gap-2.5">
          <router-link
            to="/games"
            class="inline-flex items-center gap-1 rounded-lg border border-gray-200 bg-white px-2.5 py-1.5 text-xs font-medium text-gray-600 transition-colors hover:bg-gray-50 dark:border-dark-700 dark:bg-dark-800 dark:text-dark-300 dark:hover:bg-dark-700"
          >
            ← {{ t('rewards.common.backToHub') }}
          </router-link>
          <h1 class="text-lg font-semibold text-gray-900 dark:text-white">{{ gameTitle }}</h1>
          <span
            v-if="isNewRecord"
            class="rounded-full bg-amber-100 px-2.5 py-0.5 text-xs font-semibold text-amber-800 dark:bg-amber-900/40 dark:text-amber-200"
          >
            {{ t('rewards.games.play.newRecordBadge') }}
          </span>
        </div>

        <div class="flex flex-wrap items-center gap-2 text-xs">
          <div class="rounded-xl border border-gray-200 bg-white px-3 py-1.5 dark:border-dark-700 dark:bg-dark-800">
            <span class="text-gray-500 dark:text-dark-400">{{ t('rewards.games.play.currentScore') }}: </span>
            <span class="font-mono font-bold text-gray-900 dark:text-white">{{ currentScore }}</span>
          </div>
          <div class="rounded-xl border border-gray-200 bg-white px-3 py-1.5 dark:border-dark-700 dark:bg-dark-800">
            <span class="text-gray-500 dark:text-dark-400">{{ t('rewards.games.personalBest') }}: </span>
            <span class="font-mono font-bold text-primary-600 dark:text-primary-400">{{ personalBest }}</span>
          </div>
        </div>
      </div>

      <!-- Daily Bonus Claim Strip -->
      <div
        v-if="minigames?.daily_claim_enabled"
        class="flex flex-col gap-3 rounded-2xl border border-gray-200/80 bg-white p-4 shadow-sm sm:flex-row sm:items-center sm:justify-between dark:border-dark-700 dark:bg-dark-800/90"
      >
        <div class="space-y-0.5">
          <div class="text-xs font-semibold text-gray-900 dark:text-white">
            {{ t('rewards.games.dailyCheckinCardTitle') }}
          </div>
          <div class="text-xs text-gray-500 dark:text-dark-400">
            {{ t('rewards.games.play.targetScore', { target: targetThreshold }) }}
          </div>
        </div>

        <div>
          <span
            v-if="minigames.daily_claimed_today"
            class="inline-flex rounded-xl bg-emerald-50 px-3.5 py-2 text-xs font-semibold text-emerald-700 dark:bg-emerald-950/30 dark:text-emerald-300"
          >
            ✓ {{ t('rewards.games.play.dailyClaimedTag') }}
          </span>
          <button
            v-else
            type="button"
            class="rounded-xl bg-emerald-600 px-4 py-2 text-xs font-semibold text-white shadow-sm transition-colors hover:bg-emerald-700 disabled:cursor-not-allowed disabled:opacity-45"
            :disabled="!canClaimDaily || claiming"
            @click="captchaOpen = true"
          >
            {{ t('rewards.games.play.claimDailyButton') }}
          </button>
        </div>
      </div>

      <!-- Game Canvas / Board Surface -->
      <div class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
        <TurtleRunGame
          v-if="gameKey === 'turtle_run'"
          @score-update="handleScoreUpdate"
          @game-over="handleGameOver"
        />
        <Game2048
          v-else-if="gameKey === '2048'"
          @score-update="handleScoreUpdate"
          @game-over="handleGameOver"
        />
        <MinesweeperGame
          v-else
          @score-update="handleScoreUpdate"
          @game-over="handleGameOver"
        />
      </div>

      <RewardCaptchaModal
        :open="captchaOpen"
        action="minigame_claim"
        :captcha-required="captchaRequired"
        @close="captchaOpen = false"
        @confirmed="handleClaimDaily"
      />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import TurtleRunGame from '@/components/games/TurtleRunGame.vue'
import Game2048 from '@/components/games/Game2048.vue'
import MinesweeperGame from '@/components/games/MinesweeperGame.vue'
import RewardCaptchaModal from '@/components/rewards/RewardCaptchaModal.vue'
import { useGamesHubCache } from '@/composables/useGamesHubCache'
import { useAppStore } from '@/stores'
import { rewardsAPI } from '@/api/rewards'
import type { CaptchaSubmission, MinigameKey, MinigamesOverview } from '@/types/rewards'

const route = useRoute()
const { t } = useI18n()
const appStore = useAppStore()
const {
  minigames: cachedMinigames,
  captchaRequired: cachedCaptchaRequired,
  ensureMinigamesData,
  ensureRewardsCaptchaRequired,
  setCachedMinigamesData,
} = useGamesHubCache()

const minigames = ref<MinigamesOverview | null>(cachedMinigames.value)
const captchaRequired = ref(cachedCaptchaRequired.value ?? true)
const currentScore = ref(0)
const maxSessionScore = ref(0)
const isNewRecord = ref(false)
const captchaOpen = ref(false)
const claiming = ref(false)

const gameKey = computed<MinigameKey>(() => {
  const slug = String(route.params.game || route.meta.gameKey || 'turtle_run')
  if (slug === '2048') return '2048'
  if (slug === 'minesweeper') return 'minesweeper'
  return 'turtle_run'
})

const gameTitle = computed(() => t(`rewards.games.cards.${gameKey.value}.title`))

const personalBest = computed(() => {
  const saved = minigames.value?.records.find((r) => r.game_key === gameKey.value)?.best_score ?? 0
  return Math.max(saved, maxSessionScore.value)
})

const targetThreshold = computed(() => {
  const defaults: Record<MinigameKey, number> = { turtle_run: 300, '2048': 256, minesweeper: 1 }
  return minigames.value?.thresholds?.[gameKey.value] ?? defaults[gameKey.value]
})

const canClaimDaily = computed(() => {
  if (!minigames.value?.daily_claim_enabled || minigames.value.daily_claimed_today) return false
  return maxSessionScore.value >= targetThreshold.value
})

async function loadState() {
  const mg = await ensureMinigamesData({ force: !minigames.value, silent: true })
  if (mg) minigames.value = mg
  void ensureRewardsCaptchaRequired().then((req) => {
    if (req !== null) captchaRequired.value = req
  })
}

function handleScoreUpdate(score: number) {
  currentScore.value = score
  if (score > maxSessionScore.value) {
    maxSessionScore.value = score
  }
}

async function handleGameOver(score: number, meta?: Record<string, unknown>) {
  currentScore.value = score
  if (score > maxSessionScore.value) maxSessionScore.value = score
  if (score <= 0) return
  try {
    const res = await rewardsAPI.submitMinigameScore(gameKey.value, score, meta)
    isNewRecord.value = res.is_new_record
    if (minigames.value) {
      const existing = minigames.value.records.find((r) => r.game_key === gameKey.value)
      if (existing) {
        existing.best_score = res.best_score
        existing.play_count = res.play_count
      } else {
        minigames.value.records.push({
          game_key: gameKey.value,
          best_score: res.best_score,
          best_meta: meta || {},
          play_count: res.play_count,
          last_played_at: new Date().toISOString(),
        })
      }
      setCachedMinigamesData(minigames.value)
    }
  } catch {
    // Non-blocking personal best sync
  }
}

async function handleClaimDaily(proof: CaptchaSubmission) {
  captchaOpen.value = false
  claiming.value = true
  try {
    const res = await rewardsAPI.claimMinigameDaily(gameKey.value, maxSessionScore.value, proof)
    if (minigames.value) {
      minigames.value.daily_claimed_today = res.daily_claimed_today
      setCachedMinigamesData(minigames.value)
    }
    if (res.card_drops && res.card_drops.length > 0) {
      appStore.showSuccess(t('rewards.cards.droppedHint', { count: res.card_drops.length }))
    } else {
      appStore.showSuccess(t('rewards.games.play.claimSuccess'))
    }
  } catch (err: any) {
    appStore.showError(err?.message || t('common.unknownError'))
  } finally {
    claiming.value = false
  }
}

watch(gameKey, () => {
  currentScore.value = 0
  maxSessionScore.value = 0
  isNewRecord.value = false
})

onMounted(() => {
  void loadState()
})
</script>
