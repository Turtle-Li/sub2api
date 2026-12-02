<template>
  <div class="lw-root select-none">
    <!-- Outer Stage -->
    <div class="lw-stage" :class="{ 'is-spinning': spinning }">
      <!-- Subtle ambient shadow/halo -->
      <div class="lw-halo" aria-hidden="true" />

      <!-- Minimal Architectural Top Pointer -->
      <div class="lw-pointer" :class="{ 'is-ticking': spinning }" aria-hidden="true">
        <svg viewBox="0 0 36 42" class="h-9 w-8 drop-shadow-sm">
          <defs>
            <linearGradient :id="`lwPointerGrad-${uid}`" x1="0" y1="0" x2="1" y2="1">
              <stop offset="0%" stop-color="#14796e" />
              <stop offset="55%" stop-color="#0f5c54" />
              <stop offset="100%" stop-color="#1e293b" />
            </linearGradient>
          </defs>
          <path
            d="M18 40 L6.5 14.5 A12.5 12.5 0 1 1 29.5 14.5 Z"
            :fill="`url(#lwPointerGrad-${uid})`"
            stroke="rgba(255,255,255,0.88)"
            stroke-width="1.8"
            stroke-linejoin="round"
          />
          <circle cx="18" cy="14.5" r="4" fill="#f1f5f9" opacity="0.92" />
        </svg>
      </div>

      <!-- Matte Metallic Compass Bezel + Subtle Index Dots -->
      <div class="lw-bezel">
        <span
          v-for="n in 16"
          :key="n"
          class="lw-bulb"
          :class="{ 'is-alt': n % 2 === 0 }"
          :style="bulbStyle(n - 1)"
          aria-hidden="true"
        />

        <!-- Rotating Wheel Disc -->
        <div
          class="lw-disc"
          :style="discStyle"
          data-test="lucky-wheel-disc"
        >
          <svg viewBox="-150 -150 300 300" class="h-full w-full">
            <defs>
              <radialGradient :id="`lwSheen-${uid}`" cx="32%" cy="28%" r="72%">
                <stop offset="0%" stop-color="#ffffff" stop-opacity="0.18" />
                <stop offset="68%" stop-color="#ffffff" stop-opacity="0.01" />
                <stop offset="100%" stop-color="#0f172a" stop-opacity="0.1" />
              </radialGradient>
            </defs>

            <g v-for="(slice, idx) in slices" :key="slice.prize.id">
              <path
                :d="slice.path"
                :class="['lw-slice-path', slice.toneClass]"
                stroke-width="1"
              />
              <!-- Subtle highlight overlay for landed winner -->
              <path
                v-if="winnerIndex === idx && !spinning"
                :d="slice.path"
                class="lw-slice-winner"
                stroke-width="1.8"
              />

              <!-- Label & Monochrome Line Icon rotated along sector bisector -->
              <g :transform="`rotate(${slice.midDeg}) translate(0, -90)`" :class="['lw-slice-label', slice.toneClass]">
                <!-- Monochrome geometric glyph per prize type -->
                <g transform="translate(0, -10)" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" opacity="0.82">
                  <path v-if="slice.iconKind === 'credit'" d="M0 -6.5 L1.8 -1.8 L6.5 0 L1.8 1.8 L0 6.5 L-1.8 1.8 L-6.5 0 L-1.8 -1.8 Z" />
                  <g v-else-if="slice.iconKind === 'coins'">
                    <circle cx="0" cy="0" r="5.5" />
                    <path d="M0 -2.6 V2.6 M-2.2 0 H2.2" />
                  </g>
                  <path v-else-if="slice.iconKind === 'drops'" d="M0 -6 C3.6 -1.5 5 1 5 3.1 A5 5 0 0 1 -5 3.1 C-5 1 -3.6 -1.5 0 -6 Z" />
                  <g v-else>
                    <rect x="-5.5" y="-2.5" width="11" height="7.5" rx="1.2" />
                    <path d="M-6.5 -2.5 H6.5 M0 -2.5 V5 M0 -2.5 C-1.5 -5.5 -4.2 -5 -3.6 -2.5 M0 -2.5 C1.5 -5.5 4.2 -5 3.6 -2.5" />
                  </g>
                </g>

                <text
                  x="0"
                  y="10"
                  text-anchor="middle"
                  dominant-baseline="central"
                  fill="currentColor"
                  font-size="10.2"
                  font-weight="600"
                  letter-spacing="0.02em"
                >
                  {{ slice.shortName }}
                </text>
              </g>
            </g>

            <!-- Inner gloss ring & subtle hairlines -->
            <circle cx="0" cy="0" r="144" :fill="`url(#lwSheen-${uid})`" pointer-events="none" />
            <circle
              cx="0"
              cy="0"
              r="143"
              fill="none"
              class="lw-inner-rim"
              stroke-width="1.4"
              pointer-events="none"
            />
            <circle
              cx="0"
              cy="0"
              r="42"
              fill="none"
              class="lw-inner-rim"
              stroke-width="1"
              stroke-dasharray="2 3"
              opacity="0.65"
              pointer-events="none"
            />
          </svg>
        </div>

        <!-- Center Trigger Hub -->
        <button
          type="button"
          class="lw-hub"
          :disabled="disabled || spinning"
          :aria-label="spinLabel"
          data-test="lucky-wheel-hub-btn"
          @click="emit('spin')"
        >
          <span class="lw-hub-inner">
            <span class="text-[11px] font-semibold tracking-wider">
              {{ spinning ? spinningLabel : hubText }}
            </span>
          </span>
        </button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, useId } from 'vue'
import type { LotteryPrizePublic, RewardPrizeType } from '@/types/rewards'

const uid = useId()

const props = withDefaults(
  defineProps<{
    prizes: LotteryPrizePublic[]
    disabled?: boolean
    hubText?: string
    spinLabel?: string
    spinningLabel?: string
  }>(),
  {
    disabled: false,
    hubText: 'GO',
    spinLabel: 'Spin',
    spinningLabel: '...',
  },
)

const emit = defineEmits<{
  spin: []
}>()

const rotation = ref(0)
const transitionStyle = ref('none')
const spinning = ref(false)
const winnerIndex = ref<number | null>(null)

let idleTimer: number | null = null
let settleTimer: number | null = null

function iconKindForPrize(type: RewardPrizeType): 'credit' | 'coins' | 'drops' | 'gift' {
  switch (type) {
    case 'bonus_credit':
      return 'credit'
    case 'farm_coins':
      return 'coins'
    case 'water_drops':
      return 'drops'
    default:
      return 'gift'
  }
}

function truncateLabel(name: string): string {
  const clean = name.trim()
  if (clean.length <= 6) return clean
  return `${clean.slice(0, 5)}…`
}

const slices = computed(() => {
  const list = props.prizes
  const count = Math.max(list.length, 1)
  const step = 360 / count
  const radius = 144

  // Highlight at most one special mystery/credit sector gently in muted champagne parchment;
  // all remaining sectors alternate calmly across low-saturation slate/sage tones.
  const firstCreditIdx = list.findIndex((p) => p.type === 'bonus_credit')

  return list.map((prize, idx) => {
    const startDeg = idx * step
    const endDeg = (idx + 1) * step
    const midDeg = startDeg + step / 2
    const startRad = ((startDeg - 90) * Math.PI) / 180
    const endRad = ((endDeg - 90) * Math.PI) / 180
    const x1 = radius * Math.cos(startRad)
    const y1 = radius * Math.sin(startRad)
    const x2 = radius * Math.cos(endRad)
    const y2 = radius * Math.sin(endRad)
    const largeArc = step > 180 ? 1 : 0
    const path =
      count === 1
        ? `M 0 0 m -${radius}, 0 a ${radius},${radius} 0 1,0 ${radius * 2},0 a ${radius},${radius} 0 1,0 -${radius * 2},0`
        : `M 0 0 L ${x1.toFixed(2)} ${y1.toFixed(2)} A ${radius} ${radius} 0 ${largeArc} 1 ${x2.toFixed(2)} ${y2.toFixed(2)} Z`

    let toneClass = 'is-tone-0'
    if (idx === firstCreditIdx) {
      toneClass = 'is-tone-accent'
    } else if (idx % 3 === 1) {
      toneClass = 'is-tone-1'
    } else if (idx % 3 === 2) {
      toneClass = 'is-tone-2'
    }

    return {
      prize,
      path,
      midDeg,
      toneClass,
      iconKind: iconKindForPrize(prize.type),
      shortName: truncateLabel(prize.name),
    }
  })
})

const discStyle = computed(() => ({
  transform: `rotate(${rotation.value}deg)`,
  transition: transitionStyle.value,
}))

function bulbStyle(index: number) {
  const angle = (index / 16) * 360
  return {
    transform: `rotate(${angle}deg) translateY(-135.5px)`,
  }
}

function prefersReducedMotion(): boolean {
  return typeof window !== 'undefined' && window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
}

function clearTimers() {
  if (idleTimer !== null) {
    window.clearInterval(idleTimer)
    idleTimer = null
  }
  if (settleTimer !== null) {
    window.clearTimeout(settleTimer)
    settleTimer = null
  }
}

function startIdleSpin() {
  clearTimers()
  spinning.value = true
  winnerIndex.value = null
  if (prefersReducedMotion()) return

  transitionStyle.value = 'transform 0.35s linear'
  rotation.value += 180
  idleTimer = window.setInterval(() => {
    rotation.value += 180
  }, 340)
}

function landOn(prizeId: string): Promise<void> {
  clearTimers()
  const idx = props.prizes.findIndex((p) => p.id === prizeId)
  const count = Math.max(props.prizes.length, 1)
  const step = 360 / count
  const targetIdx = idx >= 0 ? idx : 0

  // Pointer sits at 0deg (12 o'clock). To land slice center at 0deg, disc angle mod 360 = (360 - midDeg) % 360.
  const midDeg = targetIdx * step + step / 2
  const jitter = (Math.random() - 0.5) * Math.min(step * 0.36, 14)
  const desiredMod = (360 - ((midDeg + jitter + 360) % 360)) % 360

  if (prefersReducedMotion()) {
    transitionStyle.value = 'transform 0.3s ease-out'
    rotation.value = desiredMod
    winnerIndex.value = targetIdx
    return new Promise((resolve) => {
      settleTimer = window.setTimeout(() => {
        spinning.value = false
        resolve()
      }, 350)
    })
  }

  const currentMod = ((rotation.value % 360) + 360) % 360
  const delta = (desiredMod - currentMod + 360) % 360
  const extraSpins = 4 * 360
  const durationMs = 3600

  transitionStyle.value = `transform ${durationMs}ms cubic-bezier(0.12, 0.82, 0.16, 1)`
  rotation.value += extraSpins + delta

  return new Promise((resolve) => {
    settleTimer = window.setTimeout(() => {
      winnerIndex.value = targetIdx
      spinning.value = false
      resolve()
    }, durationMs + 80)
  })
}

function resetSpin() {
  clearTimers()
  spinning.value = false
  transitionStyle.value = 'transform 0.4s ease-out'
}

onBeforeUnmount(() => {
  clearTimers()
})

defineExpose({
  startIdleSpin,
  landOn,
  resetSpin,
})
</script>

<style scoped>
.lw-root {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  /* Muted, low-saturation Sub2API slate-sage palette (Light Mode) */
  --lw-slice-0: #f7faf9;
  --lw-slice-1: #ebf3f1;
  --lw-slice-2: #e3eceb;
  --lw-slice-accent: #f2ece0;
  --lw-text-0: #334155;
  --lw-text-1: #1f443e;
  --lw-text-2: #2b3e47;
  --lw-text-accent: #685334;
  --lw-divider: rgba(148, 163, 184, 0.42);
  --lw-winner-fill: rgba(20, 148, 134, 0.15);
  --lw-winner-stroke: #0f766e;
  --lw-rim-line: rgba(148, 163, 184, 0.4);
}

:global(.dark) .lw-root {
  --lw-slice-0: #1b2530;
  --lw-slice-1: #1f2f31;
  --lw-slice-2: #16202a;
  --lw-slice-accent: #28251e;
  --lw-text-0: #cbd5e1;
  --lw-text-1: #b9e2d8;
  --lw-text-2: #9fb2c4;
  --lw-text-accent: #dfd0ac;
  --lw-divider: rgba(148, 163, 184, 0.18);
  --lw-winner-fill: rgba(45, 212, 191, 0.18);
  --lw-winner-stroke: #5eead4;
  --lw-rim-line: rgba(148, 163, 184, 0.2);
}

.lw-stage {
  position: relative;
  width: 286px;
  height: 286px;
  display: grid;
  place-items: center;
}

.lw-halo {
  position: absolute;
  inset: -10px;
  border-radius: 9999px;
  background: radial-gradient(circle, rgba(20, 148, 134, 0.1) 0%, rgba(100, 116, 139, 0.05) 48%, transparent 72%);
  pointer-events: none;
  transition: opacity 0.3s ease;
}

.lw-stage.is-spinning .lw-halo {
  background: radial-gradient(circle, rgba(20, 148, 134, 0.18) 0%, rgba(100, 116, 139, 0.08) 52%, transparent 74%);
}

.lw-pointer {
  position: absolute;
  top: -11px;
  left: 50%;
  z-index: 20;
  transform: translateX(-50%);
  transform-origin: 50% 10px;
}

.lw-pointer.is-ticking {
  animation: lw-tick 0.22s ease-in-out infinite alternate;
}

/* Matte Brushed Slate-Silver Compass Bezel */
.lw-bezel {
  position: relative;
  width: 282px;
  height: 282px;
  border-radius: 9999px;
  padding: 13px;
  background: linear-gradient(145deg, #e5ebf0 0%, #cfd8e0 38%, #b3c0cc 74%, #dbe3ea 100%);
  box-shadow:
    0 14px 30px -20px rgba(15, 23, 42, 0.35),
    0 2px 6px -2px rgba(15, 23, 42, 0.12),
    inset 0 1.5px 2px rgba(255, 255, 255, 0.85),
    inset 0 -2px 4px rgba(71, 85, 105, 0.22);
  display: grid;
  place-items: center;
}

:global(.dark) .lw-bezel {
  background: linear-gradient(145deg, #354354 0%, #24303e 42%, #18222e 78%, #2e3b4b 100%);
  box-shadow:
    0 18px 34px -18px rgba(0, 0, 0, 0.72),
    inset 0 1.5px 2px rgba(226, 232, 240, 0.14),
    inset 0 -2px 5px rgba(0, 0, 0, 0.55);
}

/* Restrained Precision Index Rivets (instead of bright yellow carnival bulbs) */
.lw-bulb {
  position: absolute;
  top: 50%;
  left: 50%;
  width: 4.5px;
  height: 4.5px;
  margin: -2.25px 0 0 -2.25px;
  border-radius: 9999px;
  background: #64748b;
  box-shadow: 0 1px 0 rgba(255, 255, 255, 0.75);
  opacity: 0.52;
  pointer-events: none;
  z-index: 5;
}

.lw-bulb.is-alt {
  background: #0f766e;
  opacity: 0.65;
}

:global(.dark) .lw-bulb {
  background: #64748b;
  box-shadow: 0 0 3px rgba(148, 163, 184, 0.28);
  opacity: 0.55;
}

:global(.dark) .lw-bulb.is-alt {
  background: #5eead4;
  opacity: 0.55;
}

.lw-stage.is-spinning .lw-bulb {
  animation: lw-bulb-pulse 0.5s ease-in-out infinite alternate;
}

.lw-stage.is-spinning .lw-bulb.is-alt {
  animation-delay: 0.25s;
}

.lw-disc {
  width: 100%;
  height: 100%;
  border-radius: 9999px;
  overflow: hidden;
  box-shadow:
    inset 0 0 0 1.5px rgba(255, 255, 255, 0.55),
    0 0 0 1.5px rgba(100, 116, 139, 0.28);
  will-change: transform;
}

:global(.dark) .lw-disc {
  box-shadow:
    inset 0 0 0 1.5px rgba(255, 255, 255, 0.08),
    0 0 0 1.5px rgba(15, 23, 42, 0.7);
}

/* Sector Fills & Ink Colors */
.lw-slice-path {
  stroke: var(--lw-divider);
}
.lw-slice-path.is-tone-0 { fill: var(--lw-slice-0); }
.lw-slice-path.is-tone-1 { fill: var(--lw-slice-1); }
.lw-slice-path.is-tone-2 { fill: var(--lw-slice-2); }
.lw-slice-path.is-tone-accent { fill: var(--lw-slice-accent); }

.lw-slice-label.is-tone-0 { color: var(--lw-text-0); }
.lw-slice-label.is-tone-1 { color: var(--lw-text-1); }
.lw-slice-label.is-tone-2 { color: var(--lw-text-2); }
.lw-slice-label.is-tone-accent { color: var(--lw-text-accent); }

.lw-slice-winner {
  fill: var(--lw-winner-fill);
  stroke: var(--lw-winner-stroke);
}

.lw-inner-rim {
  stroke: var(--lw-rim-line);
}

/* Refined Matte Center Hub */
.lw-hub {
  position: absolute;
  z-index: 15;
  width: 62px;
  height: 62px;
  border-radius: 9999px;
  padding: 3.5px;
  background: linear-gradient(145deg, #f1f5f9 0%, #cbd5e1 55%, #94a3b8 100%);
  box-shadow:
    0 6px 16px -4px rgba(15, 23, 42, 0.28),
    0 0 0 3px rgba(255, 255, 255, 0.65);
  transition: transform 0.16s ease, filter 0.16s ease, box-shadow 0.16s ease;
}

:global(.dark) .lw-hub {
  background: linear-gradient(145deg, #475569 0%, #334155 58%, #1e293b 100%);
  box-shadow:
    0 8px 18px rgba(0, 0, 0, 0.55),
    0 0 0 3px rgba(15, 23, 42, 0.72);
}

.lw-hub:not(:disabled):hover {
  transform: scale(1.05);
  box-shadow:
    0 8px 20px -4px rgba(15, 118, 110, 0.34),
    0 0 0 3px rgba(255, 255, 255, 0.8);
}

.lw-hub:not(:disabled):active {
  transform: scale(0.96);
}

.lw-hub:disabled {
  cursor: not-allowed;
  filter: saturate(0.5) opacity(0.76);
}

.lw-hub-inner {
  display: flex;
  width: 100%;
  height: 100%;
  align-items: center;
  justify-content: center;
  border-radius: 9999px;
  background: radial-gradient(circle at 32% 28%, #1f5f58 0%, #153438 85%);
  color: #f0fdfa;
  box-shadow: inset 0 1px 2px rgba(255, 255, 255, 0.22);
}

:global(.dark) .lw-hub-inner {
  background: radial-gradient(circle at 32% 28%, #155e59 0%, #0f172a 88%);
  color: #ccfbf1;
}

@keyframes lw-tick {
  0% {
    transform: translateX(-50%) rotate(-4deg);
  }
  100% {
    transform: translateX(-50%) rotate(4deg);
  }
}

@keyframes lw-bulb-pulse {
  from {
    opacity: 0.3;
    transform: scale(0.85);
  }
  to {
    opacity: 0.95;
    transform: scale(1.15);
  }
}

@media (prefers-reduced-motion: reduce) {
  .lw-pointer.is-ticking,
  .lw-stage.is-spinning .lw-bulb {
    animation: none;
  }
}
</style>
