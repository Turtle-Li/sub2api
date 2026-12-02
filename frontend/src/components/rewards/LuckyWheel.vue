<template>
  <div class="lw-root select-none">
    <!-- Outer Stage -->
    <div class="lw-stage" :class="{ 'is-spinning': spinning }">
      <!-- Subtle ambient shadow/halo -->
      <div class="lw-halo" aria-hidden="true" />

      <!-- Sculpted Gilded Ruby-Set Top Pointer -->
      <div class="lw-pointer" :class="{ 'is-ticking': spinning }" aria-hidden="true">
        <svg viewBox="0 0 36 44" class="h-10 w-8 drop-shadow">
          <defs>
            <linearGradient :id="`lwPointerGrad-${uid}`" x1="0" y1="0" x2="1" y2="1">
              <stop offset="0%" stop-color="#fde68a" />
              <stop offset="48%" stop-color="#d97706" />
              <stop offset="100%" stop-color="#92400e" />
            </linearGradient>
            <radialGradient :id="`lwGemGrad-${uid}`" cx="35%" cy="30%" r="70%">
              <stop offset="0%" stop-color="#fecdd3" />
              <stop offset="45%" stop-color="#e11d48" />
              <stop offset="100%" stop-color="#881337" />
            </radialGradient>
          </defs>
          <path
            d="M18 42 L6 15 A12.5 12.5 0 1 1 30 15 Z"
            :fill="`url(#lwPointerGrad-${uid})`"
            stroke="#fffbeb"
            stroke-width="1.8"
            stroke-linejoin="round"
          />
          <circle cx="18" cy="14.5" r="5" :fill="`url(#lwGemGrad-${uid})`" stroke="#fef3c7" stroke-width="1.1" />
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

    const toneClass = `is-tone-${idx % 6}`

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
  /* Warm Champagne-Gold & Jewel Pastel Palette (Refined, Festive, High-Craft) */
  --lw-slice-0: #fef3d4;
  --lw-slice-1: #dff7f0;
  --lw-slice-2: #e5efff;
  --lw-slice-3: #ffecef;
  --lw-slice-4: #f1e9ff;
  --lw-slice-5: #e7f6e6;
  --lw-text-0: #854d0e;
  --lw-text-1: #0f5f54;
  --lw-text-2: #1e4b8f;
  --lw-text-3: #9b2c46;
  --lw-text-4: #5a3494;
  --lw-text-5: #1f5f35;
  --lw-divider: rgba(180, 138, 66, 0.34);
  --lw-winner-fill: rgba(245, 158, 11, 0.2);
  --lw-winner-stroke: #d97706;
  --lw-rim-line: rgba(180, 138, 66, 0.45);
}

:global(.dark) .lw-root {
  --lw-slice-0: #332717;
  --lw-slice-1: #16302c;
  --lw-slice-2: #182740;
  --lw-slice-3: #361c26;
  --lw-slice-4: #271e3a;
  --lw-slice-5: #1a2e22;
  --lw-text-0: #fde68a;
  --lw-text-1: #99f6e4;
  --lw-text-2: #bfdbfe;
  --lw-text-3: #fecdd3;
  --lw-text-4: #ddd6fe;
  --lw-text-5: #bbf7d0;
  --lw-divider: rgba(212, 175, 90, 0.26);
  --lw-winner-fill: rgba(251, 191, 36, 0.2);
  --lw-winner-stroke: #fbbf24;
  --lw-rim-line: rgba(212, 175, 90, 0.35);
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
  inset: -12px;
  border-radius: 9999px;
  background: radial-gradient(circle, rgba(245, 158, 11, 0.16) 0%, rgba(16, 185, 129, 0.06) 46%, transparent 72%);
  pointer-events: none;
  transition: opacity 0.3s ease;
}

.lw-stage.is-spinning .lw-halo {
  background: radial-gradient(circle, rgba(245, 158, 11, 0.28) 0%, rgba(236, 72, 153, 0.08) 52%, transparent 74%);
}

.lw-pointer {
  position: absolute;
  top: -13px;
  left: 50%;
  z-index: 20;
  transform: translateX(-50%);
  transform-origin: 50% 10px;
}

.lw-pointer.is-ticking {
  animation: lw-tick 0.2s ease-in-out infinite alternate;
}

/* Warm Brushed Champagne-Gold Metallic Bezel */
.lw-bezel {
  position: relative;
  width: 282px;
  height: 282px;
  border-radius: 9999px;
  padding: 13px;
  background: conic-gradient(
    from 135deg,
    #f9e8bc 0deg,
    #d7a64d 68deg,
    #b67d27 142deg,
    #fcefc7 218deg,
    #c99136 294deg,
    #f9e8bc 360deg
  );
  box-shadow:
    0 16px 32px -18px rgba(120, 74, 16, 0.45),
    0 3px 8px -2px rgba(120, 74, 16, 0.18),
    inset 0 2px 3px rgba(255, 251, 235, 0.9),
    inset 0 -3px 6px rgba(120, 68, 12, 0.35);
  display: grid;
  place-items: center;
}

:global(.dark) .lw-bezel {
  background: conic-gradient(
    from 135deg,
    #c9a24e 0deg,
    #6b4f1e 72deg,
    #3f2e12 145deg,
    #dfbd6d 220deg,
    #70521f 298deg,
    #c9a24e 360deg
  );
  box-shadow:
    0 18px 38px -16px rgba(0, 0, 0, 0.78),
    inset 0 1.5px 2px rgba(254, 243, 199, 0.34),
    inset 0 -3px 6px rgba(0, 0, 0, 0.65);
}

/* Luminous Pearl & Amber Rim Bulbs */
.lw-bulb {
  position: absolute;
  top: 50%;
  left: 50%;
  width: 5.5px;
  height: 5.5px;
  margin: -2.75px 0 0 -2.75px;
  border-radius: 9999px;
  background: #fffbeb;
  box-shadow:
    0 0 4px rgba(255, 251, 235, 0.95),
    0 1px 1px rgba(120, 74, 16, 0.45);
  opacity: 0.9;
  pointer-events: none;
  z-index: 5;
}

.lw-bulb.is-alt {
  background: #fde047;
  box-shadow:
    0 0 6px rgba(253, 224, 71, 0.85),
    0 1px 1px rgba(120, 74, 16, 0.45);
  opacity: 0.95;
}

:global(.dark) .lw-bulb {
  background: #fef3c7;
  box-shadow: 0 0 5px rgba(254, 243, 199, 0.75);
  opacity: 0.82;
}

:global(.dark) .lw-bulb.is-alt {
  background: #fbbf24;
  box-shadow: 0 0 6px rgba(251, 191, 36, 0.85);
  opacity: 0.9;
}

.lw-stage.is-spinning .lw-bulb {
  animation: lw-bulb-pulse 0.42s ease-in-out infinite alternate;
}

.lw-stage.is-spinning .lw-bulb.is-alt {
  animation-delay: 0.21s;
}

.lw-disc {
  width: 100%;
  height: 100%;
  border-radius: 9999px;
  overflow: hidden;
  box-shadow:
    inset 0 0 0 1.5px rgba(255, 251, 235, 0.72),
    0 0 0 2px rgba(146, 94, 24, 0.28);
  will-change: transform;
}

:global(.dark) .lw-disc {
  box-shadow:
    inset 0 0 0 1.5px rgba(254, 243, 199, 0.14),
    0 0 0 2px rgba(15, 23, 42, 0.78);
}

/* Sector Fills & Ink Colors */
.lw-slice-path {
  stroke: var(--lw-divider);
}
.lw-slice-path.is-tone-0 { fill: var(--lw-slice-0); }
.lw-slice-path.is-tone-1 { fill: var(--lw-slice-1); }
.lw-slice-path.is-tone-2 { fill: var(--lw-slice-2); }
.lw-slice-path.is-tone-3 { fill: var(--lw-slice-3); }
.lw-slice-path.is-tone-4 { fill: var(--lw-slice-4); }
.lw-slice-path.is-tone-5 { fill: var(--lw-slice-5); }

.lw-slice-label.is-tone-0 { color: var(--lw-text-0); }
.lw-slice-label.is-tone-1 { color: var(--lw-text-1); }
.lw-slice-label.is-tone-2 { color: var(--lw-text-2); }
.lw-slice-label.is-tone-3 { color: var(--lw-text-3); }
.lw-slice-label.is-tone-4 { color: var(--lw-text-4); }
.lw-slice-label.is-tone-5 { color: var(--lw-text-5); }

.lw-slice-winner {
  fill: var(--lw-winner-fill);
  stroke: var(--lw-winner-stroke);
}

.lw-inner-rim {
  stroke: var(--lw-rim-line);
}

/* Gilded Gemstone Center Trigger Hub */
.lw-hub {
  position: absolute;
  z-index: 15;
  width: 64px;
  height: 64px;
  border-radius: 9999px;
  padding: 4px;
  background: conic-gradient(from 120deg, #fffbeb 0deg, #e5b24c 70deg, #9a6019 150deg, #fde68a 230deg, #c28426 305deg, #fffbeb 360deg);
  box-shadow:
    0 8px 18px -4px rgba(120, 68, 12, 0.42),
    0 0 0 3px rgba(255, 251, 235, 0.85);
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1), filter 0.18s ease, box-shadow 0.18s ease;
}

:global(.dark) .lw-hub {
  background: conic-gradient(from 120deg, #fef08a 0deg, #ca8a24 75deg, #654312 155deg, #facc15 235deg, #925c16 305deg, #fef08a 360deg);
  box-shadow:
    0 8px 20px rgba(0, 0, 0, 0.65),
    0 0 0 3px rgba(15, 23, 42, 0.78);
}

.lw-hub:not(:disabled):hover {
  transform: scale(1.06);
  box-shadow:
    0 10px 24px -4px rgba(217, 119, 6, 0.48),
    0 0 0 3px rgba(255, 251, 235, 0.95);
}

.lw-hub:not(:disabled):active {
  transform: scale(0.95);
}

.lw-hub:disabled {
  cursor: not-allowed;
  filter: saturate(0.45) opacity(0.76);
}

.lw-hub-inner {
  display: flex;
  width: 100%;
  height: 100%;
  align-items: center;
  justify-content: center;
  border-radius: 9999px;
  background: radial-gradient(circle at 30% 25%, #10b981 0%, #0f766e 56%, #0c4a46 100%);
  color: #fffbeb;
  text-shadow: 0 1px 2px rgba(6, 46, 42, 0.5);
  box-shadow:
    inset 0 2px 3px rgba(255, 255, 255, 0.36),
    inset 0 -2px 4px rgba(6, 46, 42, 0.45);
}

:global(.dark) .lw-hub-inner {
  background: radial-gradient(circle at 30% 25%, #14b8a6 0%, #0f766e 58%, #0d3a3a 100%);
  color: #fef3c7;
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
