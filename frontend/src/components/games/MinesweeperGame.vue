<template>
  <div class="space-y-4">
    <!-- Toolbar: Difficulty + HUD -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div class="inline-flex rounded-xl bg-gray-100 p-1 text-xs dark:bg-dark-900">
        <button
          v-for="diff in difficulties"
          :key="diff.key"
          type="button"
          class="rounded-lg px-3 py-1.5 font-medium transition-colors"
          :class="
            difficulty === diff.key
              ? 'bg-white text-gray-900 shadow-sm dark:bg-dark-700 dark:text-white'
              : 'text-gray-500 hover:text-gray-700 dark:text-dark-400'
          "
          @click="selectDifficulty(diff.key)"
        >
          {{ diff.label }}
        </button>
      </div>

      <div class="flex items-center gap-2 text-xs">
        <span class="rounded-lg bg-gray-100 px-2.5 py-1.5 font-mono font-semibold text-gray-800 dark:bg-dark-900 dark:text-dark-100">
          {{ t('rewards.games.play.mineRemaining') }}: {{ remainingMines }}
        </span>
        <span class="rounded-lg bg-gray-100 px-2.5 py-1.5 font-mono font-semibold text-gray-800 dark:bg-dark-900 dark:text-dark-100">
          {{ t('rewards.games.play.mineTimer') }}: {{ elapsedSeconds }}s
        </span>
        <button
          type="button"
          class="rounded-lg border px-3 py-1.5 font-medium transition-colors"
          :class="
            flagMode
              ? 'border-rose-400 bg-rose-50 text-rose-700 dark:border-rose-500 dark:bg-rose-950/30 dark:text-rose-200'
              : 'border-gray-200 bg-white text-gray-700 dark:border-dark-700 dark:bg-dark-800 dark:text-dark-200'
          "
          @click="flagMode = !flagMode"
        >
          {{ flagMode ? t('rewards.games.play.mineFlagMode') : t('rewards.games.play.mineDigMode') }}
        </button>
        <button
          type="button"
          class="rounded-lg bg-primary-600 px-3 py-1.5 font-semibold text-white hover:bg-primary-700"
          @click="resetBoard"
        >
          {{ t('rewards.games.play.restart') }}
        </button>
      </div>
    </div>

    <!-- Status Banner -->
    <div
      v-if="gameState === 'won'"
      class="rounded-xl border border-emerald-200 bg-emerald-50 px-4 py-2.5 text-center text-xs font-semibold text-emerald-800 dark:border-emerald-800/60 dark:bg-emerald-950/30 dark:text-emerald-200"
    >
      {{ t('rewards.games.play.mineWon') }} ({{ elapsedSeconds }}s)
    </div>
    <div
      v-else-if="gameState === 'lost'"
      class="rounded-xl border border-rose-200 bg-rose-50 px-4 py-2.5 text-center text-xs font-semibold text-rose-800 dark:border-rose-800/60 dark:bg-rose-950/30 dark:text-rose-200"
    >
      {{ t('rewards.games.play.mineLost') }}
    </div>

    <!-- Board Grid -->
    <div class="overflow-x-auto pb-1">
      <div
        class="mx-auto grid w-fit gap-1 rounded-2xl border border-gray-200 bg-gray-200/80 p-2.5 dark:border-dark-700 dark:bg-dark-900"
        :style="{ gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))` }"
      >
        <button
          v-for="cell in flatCells"
          :key="`${cell.r}-${cell.c}`"
          type="button"
          class="flex h-7 w-7 items-center justify-center rounded-md font-mono text-xs font-bold transition-colors sm:h-8 sm:w-8 sm:text-sm"
          :class="cellClass(cell)"
          @click="handleCellClick(cell)"
          @contextmenu.prevent="toggleFlag(cell)"
        >
          <template v-if="cell.revealed">
            <span v-if="cell.mine">✹</span>
            <span v-else-if="cell.adjacent > 0" :class="numberColor(cell.adjacent)">{{ cell.adjacent }}</span>
          </template>
          <template v-else-if="cell.flagged">
            <span class="text-rose-500">⚑</span>
          </template>
        </button>
      </div>
    </div>

    <p class="text-xs text-gray-500 dark:text-dark-400">
      {{ t('rewards.games.play.controlsHint') }}: {{ t('rewards.games.play.mineControls') }}
    </p>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

const emit = defineEmits<{
  scoreUpdate: [score: number]
  gameOver: [score: number, meta?: Record<string, unknown>]
}>()

const { t } = useI18n()

type DifficultyKey = 'easy' | 'medium' | 'hard'

interface Cell {
  r: number
  c: number
  mine: boolean
  revealed: boolean
  flagged: boolean
  adjacent: number
}

const PRESETS: Record<DifficultyKey, { rows: number; cols: number; mines: number }> = {
  easy: { rows: 9, cols: 9, mines: 10 },
  medium: { rows: 12, cols: 12, mines: 22 },
  hard: { rows: 12, cols: 16, mines: 34 },
}

const difficulty = ref<DifficultyKey>('easy')
const grid = ref<Cell[][]>([])
const gameState = ref<'ready' | 'playing' | 'won' | 'lost'>('ready')
const flagMode = ref(false)
const elapsedSeconds = ref(0)
const sessionWins = ref(0)
let timerHandle: number | null = null

const difficulties = computed(() => [
  { key: 'easy' as const, label: t('rewards.games.play.mineDifficultyEasy') },
  { key: 'medium' as const, label: t('rewards.games.play.mineDifficultyMedium') },
  { key: 'hard' as const, label: t('rewards.games.play.mineDifficultyHard') },
])

const preset = computed(() => PRESETS[difficulty.value])
const cols = computed(() => preset.value.cols)
const flatCells = computed(() => grid.value.flat())

const remainingMines = computed(() => {
  const flags = flatCells.value.filter((c) => c.flagged).length
  return Math.max(0, preset.value.mines - flags)
})

function stopTimer() {
  if (timerHandle !== null) {
    window.clearInterval(timerHandle)
    timerHandle = null
  }
}

function startTimer() {
  stopTimer()
  timerHandle = window.setInterval(() => {
    elapsedSeconds.value += 1
  }, 1000)
}

function resetBoard() {
  stopTimer()
  elapsedSeconds.value = 0
  gameState.value = 'ready'
  const { rows, cols: cCount } = preset.value
  grid.value = Array.from({ length: rows }, (_, r) =>
    Array.from({ length: cCount }, (_, c) => ({
      r,
      c,
      mine: false,
      revealed: false,
      flagged: false,
      adjacent: 0,
    })),
  )
}

function selectDifficulty(key: DifficultyKey) {
  difficulty.value = key
  resetBoard()
}

function neighbors(r: number, c: number): Cell[] {
  const out: Cell[] = []
  const { rows, cols: cCount } = preset.value
  for (let dr = -1; dr <= 1; dr++) {
    for (let dc = -1; dc <= 1; dc++) {
      if (dr === 0 && dc === 0) continue
      const nr = r + dr
      const nc = c + dc
      if (nr >= 0 && nr < rows && nc >= 0 && nc < cCount) {
        out.push(grid.value[nr][nc])
      }
    }
  }
  return out
}

function plantMines(safeR: number, safeC: number) {
  const candidates: Cell[] = []
  for (const cell of flatCells.value) {
    if (Math.abs(cell.r - safeR) <= 1 && Math.abs(cell.c - safeC) <= 1) continue
    candidates.push(cell)
  }
  for (let i = candidates.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1))
    ;[candidates[i], candidates[j]] = [candidates[j], candidates[i]]
  }
  const count = Math.min(preset.value.mines, candidates.length)
  for (let i = 0; i < count; i++) {
    candidates[i].mine = true
  }
  for (const cell of flatCells.value) {
    cell.adjacent = neighbors(cell.r, cell.c).filter((n) => n.mine).length
  }
}

function revealFlood(start: Cell) {
  const queue: Cell[] = [start]
  while (queue.length > 0) {
    const current = queue.shift()!
    if (current.revealed || current.flagged) continue
    current.revealed = true
    if (current.adjacent === 0 && !current.mine) {
      for (const n of neighbors(current.r, current.c)) {
        if (!n.revealed && !n.flagged && !n.mine) {
          queue.push(n)
        }
      }
    }
  }
}

function checkWin() {
  const allSafeRevealed = flatCells.value.every((c) => c.mine || c.revealed)
  if (allSafeRevealed) {
    gameState.value = 'won'
    stopTimer()
    sessionWins.value += 1
    emit('scoreUpdate', sessionWins.value)
    emit('gameOver', sessionWins.value, {
      difficulty: difficulty.value,
      seconds: elapsedSeconds.value,
    })
  }
}

function handleCellClick(cell: Cell) {
  if (gameState.value === 'won' || gameState.value === 'lost') return
  if (flagMode.value) {
    toggleFlag(cell)
    return
  }
  if (cell.flagged || cell.revealed) return

  if (gameState.value === 'ready') {
    plantMines(cell.r, cell.c)
    gameState.value = 'playing'
    startTimer()
  }

  if (cell.mine) {
    cell.revealed = true
    gameState.value = 'lost'
    stopTimer()
    for (const c of flatCells.value) {
      if (c.mine) c.revealed = true
    }
    return
  }

  revealFlood(cell)
  checkWin()
}

function toggleFlag(cell: Cell) {
  if (gameState.value === 'won' || gameState.value === 'lost' || cell.revealed) return
  cell.flagged = !cell.flagged
}

function cellClass(cell: Cell): string {
  if (!cell.revealed) {
    return 'bg-white text-gray-700 shadow-sm hover:bg-primary-50 dark:bg-dark-700 dark:text-dark-100 dark:hover:bg-dark-600'
  }
  if (cell.mine) {
    return 'bg-rose-500 text-white'
  }
  return 'bg-gray-100 dark:bg-dark-800/90'
}

function numberColor(n: number): string {
  const colors: Record<number, string> = {
    1: 'text-sky-600 dark:text-sky-400',
    2: 'text-emerald-600 dark:text-emerald-400',
    3: 'text-rose-600 dark:text-rose-400',
    4: 'text-indigo-600 dark:text-indigo-400',
    5: 'text-amber-700 dark:text-amber-400',
    6: 'text-teal-600 dark:text-teal-400',
    7: 'text-gray-800 dark:text-gray-200',
    8: 'text-gray-500 dark:text-gray-400',
  }
  return colors[n] || 'text-gray-700'
}

onMounted(() => {
  resetBoard()
})

onBeforeUnmount(() => {
  stopTimer()
})
</script>
