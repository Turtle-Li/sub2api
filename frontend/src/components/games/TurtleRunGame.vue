<template>
  <div class="space-y-3">
    <div class="relative overflow-hidden rounded-2xl border border-gray-200 bg-slate-900 shadow-inner dark:border-dark-700">
      <canvas
        ref="canvasRef"
        :width="WIDTH"
        :height="HEIGHT"
        class="block h-auto w-full cursor-pointer touch-none"
        @pointerdown.prevent="handlePointerJump"
      />

      <!-- Idle / Start Overlay -->
      <div
        v-if="status === 'idle'"
        class="absolute inset-0 flex flex-col items-center justify-center bg-slate-950/55 p-4 text-center text-white backdrop-blur-[1px]"
        @click="startGame"
      >
        <p class="text-base font-semibold tracking-wide">{{ t('rewards.games.cards.turtle_run.title') }}</p>
        <p class="mt-1.5 text-xs text-slate-300">{{ t('rewards.games.play.turtleStartHint') }}</p>
        <button
          type="button"
          class="mt-4 rounded-xl bg-emerald-500 px-5 py-2 text-xs font-semibold text-slate-950 shadow-sm transition-colors hover:bg-emerald-400"
          @click.stop="startGame"
        >
          {{ t('rewards.games.startPlaying') }}
        </button>
      </div>

      <!-- Game Over Overlay -->
      <div
        v-else-if="status === 'over'"
        class="absolute inset-0 flex flex-col items-center justify-center bg-slate-950/70 p-4 text-center text-white backdrop-blur-[1px]"
      >
        <p class="text-base font-bold text-rose-300">{{ t('rewards.games.play.turtleGameOver') }}</p>
        <p class="mt-1 font-mono text-2xl font-extrabold text-emerald-300">{{ score }}</p>
        <button
          type="button"
          class="mt-4 rounded-xl bg-primary-600 px-5 py-2 text-xs font-semibold text-white shadow-sm transition-colors hover:bg-primary-500"
          @click="startGame"
        >
          {{ t('rewards.games.play.restart') }}
        </button>
      </div>
    </div>

    <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-gray-500 dark:text-dark-400">
      <span>{{ t('rewards.games.play.controlsHint') }}: {{ t('rewards.games.play.turtleControls') }}</span>
      <button
        type="button"
        class="rounded-lg border border-gray-200 px-3 py-1.5 font-medium text-gray-700 hover:bg-gray-50 dark:border-dark-700 dark:text-dark-200 dark:hover:bg-dark-800"
        @click="startGame"
      >
        {{ t('rewards.games.play.restart') }}
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

const emit = defineEmits<{
  scoreUpdate: [score: number]
  gameOver: [score: number]
}>()

const { t } = useI18n()

const WIDTH = 760
const HEIGHT = 260
const GROUND_Y = 212
const GRAVITY = 0.72
const JUMP_VELOCITY = -13.4

const canvasRef = ref<HTMLCanvasElement | null>(null)
const status = ref<'idle' | 'running' | 'over'>('idle')
const score = ref(0)

interface Obstacle {
  x: number
  w: number
  h: number
  label: string
  color: string
}

interface Orb {
  x: number
  y: number
  r: number
  collected: boolean
}

let rafId: number | null = null
let lastFrameTime = 0
let turtleY = GROUND_Y - 34
let turtleVy = 0
let speed = 5.4
let distance = 0
let bonusPoints = 0
let spawnCooldown = 55
let orbCooldown = 110
let obstacles: Obstacle[] = []
let orbs: Orb[] = []

function resetState() {
  turtleY = GROUND_Y - 34
  turtleVy = 0
  speed = 5.4
  distance = 0
  bonusPoints = 0
  spawnCooldown = 48
  orbCooldown = 90
  obstacles = []
  orbs = []
  score.value = 0
}

function jump() {
  if (status.value !== 'running') {
    startGame()
    return
  }
  if (turtleY >= GROUND_Y - 35) {
    turtleVy = JUMP_VELOCITY
  }
}

function fastDrop() {
  if (status.value === 'running' && turtleY < GROUND_Y - 34) {
    turtleVy = Math.max(turtleVy, 11)
  }
}

function handlePointerJump() {
  jump()
}

function handleKeydown(e: KeyboardEvent) {
  if (e.code === 'Space' || e.code === 'ArrowUp' || e.code === 'KeyW') {
    e.preventDefault()
    jump()
  } else if (e.code === 'ArrowDown' || e.code === 'KeyS') {
    e.preventDefault()
    fastDrop()
  }
}

function startGame() {
  resetState()
  status.value = 'running'
  emit('scoreUpdate', 0)
  lastFrameTime = performance.now()
  if (rafId !== null) cancelAnimationFrame(rafId)
  rafId = requestAnimationFrame(loop)
}

function step(dtScale: number) {
  distance += speed * dtScale
  speed = Math.min(12.2, 5.4 + distance / 3400)

  turtleVy += GRAVITY * dtScale
  turtleY += turtleVy * dtScale
  if (turtleY > GROUND_Y - 34) {
    turtleY = GROUND_Y - 34
    turtleVy = 0
  }

  spawnCooldown -= dtScale
  if (spawnCooldown <= 0) {
    const variants = [
      { label: '429', w: 46, h: 38, color: '#ef4444' },
      { label: '503', w: 48, h: 34, color: '#f97316' },
      { label: '504', w: 50, h: 42, color: '#e11d48' },
    ]
    const pick = variants[Math.floor(Math.random() * variants.length)]
    obstacles.push({
      x: WIDTH + 20,
      w: pick.w,
      h: pick.h,
      label: pick.label,
      color: pick.color,
    })
    spawnCooldown = Math.max(36, 76 - speed * 2.5 + Math.random() * 34)
  }

  orbCooldown -= dtScale
  if (orbCooldown <= 0) {
    orbs.push({
      x: WIDTH + 24,
      y: GROUND_Y - 82 - Math.random() * 44,
      r: 13,
      collected: false,
    })
    orbCooldown = 120 + Math.random() * 90
  }

  const turtleBox = { x: 88, y: turtleY + 4, w: 48, h: 28 }

  for (const ob of obstacles) {
    ob.x -= speed * dtScale
    const obTop = GROUND_Y - ob.h
    if (
      turtleBox.x < ob.x + ob.w - 4 &&
      turtleBox.x + turtleBox.w > ob.x + 4 &&
      turtleBox.y + turtleBox.h > obTop + 4
    ) {
      status.value = 'over'
      const finalScore = Math.floor(distance / 8) + bonusPoints
      score.value = finalScore
      emit('scoreUpdate', finalScore)
      emit('gameOver', finalScore)
      return
    }
  }
  obstacles = obstacles.filter((o) => o.x + o.w > -20)

  for (const orb of orbs) {
    orb.x -= speed * dtScale
    if (!orb.collected) {
      const dx = turtleBox.x + turtleBox.w / 2 - orb.x
      const dy = turtleBox.y + turtleBox.h / 2 - orb.y
      if (dx * dx + dy * dy <= (orb.r + 22) * (orb.r + 22)) {
        orb.collected = true
        bonusPoints += 35
      }
    }
  }
  orbs = orbs.filter((o) => !o.collected && o.x + o.r > -20)

  const currentScore = Math.floor(distance / 8) + bonusPoints
  if (currentScore !== score.value) {
    score.value = currentScore
    emit('scoreUpdate', currentScore)
  }
}

function render() {
  const canvas = canvasRef.value
  if (!canvas) return
  const ctx = canvas.getContext('2d')
  if (!ctx) return

  // Background gradient
  const grad = ctx.createLinearGradient(0, 0, 0, HEIGHT)
  grad.addColorStop(0, '#0f172a')
  grad.addColorStop(1, '#134e4a')
  ctx.fillStyle = grad
  ctx.fillRect(0, 0, WIDTH, HEIGHT)

  // Subtle horizontal parallax lines
  ctx.strokeStyle = 'rgba(94, 234, 212, 0.14)'
  ctx.lineWidth = 1
  const offset = (distance * 0.5) % 80
  for (let x = -offset; x < WIDTH; x += 80) {
    ctx.beginPath()
    ctx.moveTo(x, GROUND_Y)
    ctx.lineTo(x - 24, HEIGHT)
    ctx.stroke()
  }

  // Ground line
  ctx.strokeStyle = '#2dd4bf'
  ctx.lineWidth = 2.5
  ctx.beginPath()
  ctx.moveTo(0, GROUND_Y)
  ctx.lineTo(WIDTH, GROUND_Y)
  ctx.stroke()

  // Orbs (Cache Hit)
  for (const orb of orbs) {
    ctx.fillStyle = 'rgba(56, 189, 248, 0.25)'
    ctx.beginPath()
    ctx.arc(orb.x, orb.y, orb.r + 6, 0, Math.PI * 2)
    ctx.fill()

    ctx.fillStyle = '#38bdf8'
    ctx.beginPath()
    ctx.arc(orb.x, orb.y, orb.r, 0, Math.PI * 2)
    ctx.fill()

    ctx.fillStyle = '#0f172a'
    ctx.font = 'bold 9px ui-monospace, monospace'
    ctx.textAlign = 'center'
    ctx.fillText('HIT', orb.x, orb.y + 3)
  }

  // Obstacles
  for (const ob of obstacles) {
    const y = GROUND_Y - ob.h
    ctx.fillStyle = ob.color
    ctx.beginPath()
    ctx.roundRect(ob.x, y, ob.w, ob.h, 7)
    ctx.fill()
    ctx.strokeStyle = 'rgba(255,255,255,0.45)'
    ctx.lineWidth = 1.5
    ctx.stroke()

    ctx.fillStyle = '#ffffff'
    ctx.font = 'bold 14px ui-monospace, monospace'
    ctx.textAlign = 'center'
    ctx.fillText(ob.label, ob.x + ob.w / 2, y + ob.h / 2 + 5)
  }

  // Turtle Hero
  const tx = 84
  const ty = turtleY
  // Shell
  ctx.fillStyle = '#10b981'
  ctx.beginPath()
  ctx.arc(tx + 24, ty + 22, 18, Math.PI, 0)
  ctx.closePath()
  ctx.fill()
  ctx.strokeStyle = '#a7f3d0'
  ctx.lineWidth = 1.8
  ctx.stroke()
  // Belly & Head
  ctx.fillStyle = '#6ee7b7'
  ctx.beginPath()
  ctx.roundRect(tx + 4, ty + 21, 42, 8, 4)
  ctx.fill()
  ctx.beginPath()
  ctx.arc(tx + 50, ty + 20, 7.5, 0, Math.PI * 2)
  ctx.fill()
  // Eye
  ctx.fillStyle = '#0f172a'
  ctx.beginPath()
  ctx.arc(tx + 52.5, ty + 18.5, 2, 0, Math.PI * 2)
  ctx.fill()
  // Legs animation
  const legShift = status.value === 'running' && turtleY >= GROUND_Y - 35 ? Math.sin(distance / 14) * 3 : 0
  ctx.fillStyle = '#34d399'
  ctx.fillRect(tx + 12 + legShift, ty + 28, 7, 6)
  ctx.fillRect(tx + 32 - legShift, ty + 28, 7, 6)

  // Live Score HUD inside canvas
  ctx.fillStyle = '#e2e8f0'
  ctx.font = 'bold 15px ui-monospace, monospace'
  ctx.textAlign = 'right'
  ctx.fillText(`SCORE ${String(score.value).padStart(5, '0')}`, WIDTH - 18, 28)
}

function loop(now: number) {
  const dt = Math.min(40, Math.max(8, now - lastFrameTime))
  lastFrameTime = now
  if (status.value === 'running') {
    step(dt / 16.666)
  }
  render()
  if (status.value === 'running') {
    rafId = requestAnimationFrame(loop)
  }
}

onMounted(() => {
  window.addEventListener('keydown', handleKeydown)
  render()
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', handleKeydown)
  if (rafId !== null) cancelAnimationFrame(rafId)
})
</script>
