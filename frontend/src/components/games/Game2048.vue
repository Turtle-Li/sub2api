<template>
  <div class="mx-auto max-w-md space-y-4">
    <div
      class="relative select-none rounded-2xl bg-[#bbada0] p-3 shadow-inner dark:bg-dark-700"
      @touchstart.passive="onTouchStart"
      @touchend.passive="onTouchEnd"
    >
      <div class="grid grid-cols-4 gap-2.5">
        <div
          v-for="(val, idx) in flatBoard"
          :key="idx"
          class="flex aspect-square items-center justify-center rounded-xl font-bold transition-all duration-100"
          :class="tileClass(val)"
        >
          <span :class="tileFontSize(val)">{{ val > 0 ? val : '' }}</span>
        </div>
      </div>

      <!-- Game Over Overlay -->
      <div
        v-if="gameOver"
        class="absolute inset-0 flex flex-col items-center justify-center rounded-2xl bg-slate-950/70 p-4 text-center text-white backdrop-blur-[1px]"
      >
        <p class="text-base font-bold">{{ t('rewards.games.play.g2048Over') }}</p>
        <p class="mt-1 font-mono text-2xl font-extrabold text-amber-300">{{ score }}</p>
        <button
          type="button"
          class="mt-4 rounded-xl bg-primary-600 px-5 py-2 text-xs font-semibold text-white hover:bg-primary-500"
          @click="restart"
        >
          {{ t('rewards.games.play.restart') }}
        </button>
      </div>
    </div>

    <div
      v-if="reached2048 && !gameOver"
      class="rounded-xl border border-amber-200 bg-amber-50 px-3.5 py-2 text-center text-xs font-medium text-amber-800 dark:border-amber-800/60 dark:bg-amber-950/30 dark:text-amber-200"
    >
      {{ t('rewards.games.play.g2048Win') }}
    </div>

    <!-- Mobile / Quick Arrow Buttons -->
    <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-gray-500 dark:text-dark-400">
      <span>{{ t('rewards.games.play.g2048Controls') }}</span>
      <button
        type="button"
        class="rounded-lg border border-gray-200 px-3 py-1.5 font-medium text-gray-700 hover:bg-gray-50 dark:border-dark-700 dark:text-dark-200 dark:hover:bg-dark-800"
        @click="restart"
      >
        {{ t('rewards.games.play.restart') }}
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

const emit = defineEmits<{
  scoreUpdate: [score: number]
  gameOver: [score: number]
}>()

const { t } = useI18n()

const SIZE = 4
const board = ref<number[][]>(createEmptyBoard())
const score = ref(0)
const gameOver = ref(false)
const reached2048 = ref(false)

let touchStartX = 0
let touchStartY = 0

const flatBoard = computed(() => board.value.flat())

function createEmptyBoard(): number[][] {
  return Array.from({ length: SIZE }, () => Array(SIZE).fill(0))
}

function addRandomTile(grid: number[][]): void {
  const empty: Array<[number, number]> = []
  for (let r = 0; r < SIZE; r++) {
    for (let c = 0; c < SIZE; c++) {
      if (grid[r][c] === 0) empty.push([r, c])
    }
  }
  if (empty.length === 0) return
  const [r, c] = empty[Math.floor(Math.random() * empty.length)]
  grid[r][c] = Math.random() < 0.9 ? 2 : 4
}

function slideLine(line: number[]): { next: number[]; gained: number; moved: boolean } {
  const nonZero = line.filter((v) => v !== 0)
  const merged: number[] = []
  let gained = 0

  for (let i = 0; i < nonZero.length; i++) {
    if (i + 1 < nonZero.length && nonZero[i] === nonZero[i + 1]) {
      const val = nonZero[i] * 2
      merged.push(val)
      gained += val
      if (val >= 2048) reached2048.value = true
      i++
    } else {
      merged.push(nonZero[i])
    }
  }
  while (merged.length < SIZE) merged.push(0)
  const moved = merged.some((v, idx) => v !== line[idx])
  return { next: merged, gained, moved }
}

function hasValidMove(grid: number[][]): boolean {
  for (let r = 0; r < SIZE; r++) {
    for (let c = 0; c < SIZE; c++) {
      if (grid[r][c] === 0) return true
      if (c + 1 < SIZE && grid[r][c] === grid[r][c + 1]) return true
      if (r + 1 < SIZE && grid[r][c] === grid[r + 1][c]) return true
    }
  }
  return false
}

function move(dir: 'left' | 'right' | 'up' | 'down') {
  if (gameOver.value) return
  const nextGrid = board.value.map((row) => [...row])
  let moved = false
  let gained = 0

  for (let i = 0; i < SIZE; i++) {
    let line: number[] = []
    if (dir === 'left') line = nextGrid[i]
    else if (dir === 'right') line = [...nextGrid[i]].reverse()
    else if (dir === 'up') line = nextGrid.map((row) => row[i])
    else line = nextGrid.map((row) => row[i]).reverse()

    const res = slideLine(line)
    if (res.moved) moved = true
    gained += res.gained
    const finalLine = dir === 'right' || dir === 'down' ? [...res.next].reverse() : res.next

    if (dir === 'left' || dir === 'right') {
      nextGrid[i] = finalLine
    } else {
      for (let r = 0; r < SIZE; r++) {
        nextGrid[r][i] = finalLine[r]
      }
    }
  }

  if (!moved) return
  addRandomTile(nextGrid)
  board.value = nextGrid
  score.value += gained
  emit('scoreUpdate', score.value)

  if (!hasValidMove(nextGrid)) {
    gameOver.value = true
    emit('gameOver', score.value)
  }
}

function restart() {
  const g = createEmptyBoard()
  addRandomTile(g)
  addRandomTile(g)
  board.value = g
  score.value = 0
  gameOver.value = false
  reached2048.value = false
  emit('scoreUpdate', 0)
}

function onKeydown(e: KeyboardEvent) {
  const map: Record<string, 'left' | 'right' | 'up' | 'down'> = {
    ArrowLeft: 'left',
    KeyA: 'left',
    ArrowRight: 'right',
    KeyD: 'right',
    ArrowUp: 'up',
    KeyW: 'up',
    ArrowDown: 'down',
    KeyS: 'down',
  }
  const dir = map[e.code]
  if (dir) {
    e.preventDefault()
    move(dir)
  }
}

function onTouchStart(e: TouchEvent) {
  if (!e.touches[0]) return
  touchStartX = e.touches[0].clientX
  touchStartY = e.touches[0].clientY
}

function onTouchEnd(e: TouchEvent) {
  if (!e.changedTouches[0]) return
  const dx = e.changedTouches[0].clientX - touchStartX
  const dy = e.changedTouches[0].clientY - touchStartY
  if (Math.max(Math.abs(dx), Math.abs(dy)) < 24) return
  if (Math.abs(dx) > Math.abs(dy)) move(dx > 0 ? 'right' : 'left')
  else move(dy > 0 ? 'down' : 'up')
}

function tileClass(val: number): string {
  switch (val) {
    case 0:
      return 'bg-[#cdc1b4]/70 text-transparent dark:bg-dark-800/80'
    case 2:
      return 'bg-[#eee4da] text-[#776e65]'
    case 4:
      return 'bg-[#ede0c8] text-[#776e65]'
    case 8:
      return 'bg-[#f2b179] text-white'
    case 16:
      return 'bg-[#f59563] text-white'
    case 32:
      return 'bg-[#f67c5f] text-white'
    case 64:
      return 'bg-[#f65e3b] text-white'
    case 128:
      return 'bg-[#edcf72] text-white shadow-sm'
    case 256:
      return 'bg-[#edcc61] text-white shadow-sm'
    case 512:
      return 'bg-[#edc850] text-white shadow-sm'
    case 1024:
      return 'bg-[#edc53f] text-white shadow'
    default:
      return 'bg-[#eab308] text-white shadow-md'
  }
}

function tileFontSize(val: number): string {
  if (val >= 1024) return 'text-lg sm:text-xl'
  if (val >= 128) return 'text-xl sm:text-2xl'
  return 'text-2xl sm:text-3xl'
}

onMounted(() => {
  restart()
  window.addEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
})
</script>
