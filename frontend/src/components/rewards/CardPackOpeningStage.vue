<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="cpos-backdrop fixed inset-0 z-[75] flex items-center justify-center bg-slate-950/90 p-4 backdrop-blur-md"
      data-test="card-pack-opening-stage"
      @click.self="handleBackdropClose"
    >
      <div
        class="cpos-shell relative flex max-h-[92vh] w-full max-w-4xl flex-col overflow-hidden rounded-3xl border border-amber-200/15 bg-gradient-to-b from-slate-900 via-[#0d1323] to-slate-950 text-white shadow-2xl"
        :class="[
          stageShake && `is-shaking-${stageShake}`,
          stageFlash && `is-flashing-${stageFlash}`,
        ]"
      >
        <!-- Ambient Rarity Glow Aura -->
        <div class="cpos-aura pointer-events-none" :class="`aura-${activeAmbientRarity}`" aria-hidden="true" />

        <!-- Full-Stage Legendary / Mythic Flash Veil -->
        <div
          v-if="stageFlash"
          class="cpos-stage-flash pointer-events-none"
          :class="`flash-${stageFlash}`"
          aria-hidden="true"
        />

        <!-- Top Stage Bar -->
        <header class="relative z-20 flex flex-wrap items-center justify-between gap-3 border-b border-white/10 px-6 py-4">
          <div class="flex items-center gap-2.5">
            <span class="flex h-8 w-8 items-center justify-center rounded-xl border border-amber-400/35 bg-amber-500/15 text-sm">
              {{ stage === 'reveal' ? '✨' : '🎴' }}
            </span>
            <div>
              <h3 class="text-sm font-bold tracking-wide text-amber-50 sm:text-base">
                {{ headerTitle }}
              </h3>
              <p class="text-[11px] text-slate-400">
                {{ headerSubtitle }}
              </p>
            </div>
          </div>

          <div class="flex items-center gap-2">
            <button
              v-if="stage === 'reveal' && !allRevealed"
              type="button"
              data-test="pack-reveal-all-btn"
              class="rounded-xl bg-gradient-to-r from-amber-500 to-orange-500 px-3.5 py-1.5 text-xs font-bold text-slate-950 shadow-sm transition-all hover:brightness-110"
              @click="revealAllCards"
            >
              ✨ {{ t('rewards.cards.packRevealAllBtn') }}
            </button>
            <button
              type="button"
              data-test="pack-stage-close-btn"
              class="rounded-xl border border-white/15 bg-white/10 px-3 py-1.5 text-xs font-semibold text-slate-100 transition-colors hover:bg-white/20"
              @click="emit('close')"
            >
              {{ t('rewards.cards.closeModal') }}
            </button>
          </div>
        </header>

        <!-- ==================== STAGE 1: INTERACTIVE FOIL BOOSTER PACK TEAR ==================== -->
        <div
          v-if="stage === 'sealed' || stage === 'tearing'"
          class="relative z-10 flex min-h-[490px] flex-1 flex-col items-center justify-center overflow-hidden px-6 py-8"
          data-test="pack-stage-sealed"
        >
          <!-- Rotating God-Rays Behind Pack (Intensifies During Tear / Drag) -->
          <div
            class="cpos-pack-sunburst pointer-events-none"
            :class="[
              `rays-${highestRarity}`,
              (stage === 'tearing' || tearProgress > 0.08) && 'is-active',
            ]"
            :style="{ opacity: stage === 'tearing' ? 1 : Math.max(0.18, tearProgress * 0.95) }"
            aria-hidden="true"
          />

          <!-- Tear Seam Energy Burst + Particle Sparks -->
          <div
            v-if="stage === 'tearing'"
            class="cpos-tear-burst pointer-events-none"
            :class="`burst-${highestRarity}`"
            aria-hidden="true"
          >
            <span
              v-for="p in tearParticles"
              :key="p.id"
              class="cpos-spark"
              :style="{
                '--angle': `${p.angle}deg`,
                '--dist': `${p.dist}px`,
                '--size': `${p.size}px`,
                '--delay': `${p.delay}ms`,
              }"
            />
          </div>

          <!-- Interactive 3D Foil Booster Pack (Supports Both Drag-to-Tear & 1-Click) -->
          <div
            class="cpos-pack-perspective"
            @pointermove="onPackPointerMove"
            @pointerleave="onPackPointerLeave"
          >
            <button
              type="button"
              class="cpos-pack-btn group"
              :class="[
                `pack-skin-${packType}`,
                `peek-${highestRarity}`,
                stage === 'tearing' && 'is-tearing',
                isDraggingSeal && 'is-dragging',
              ]"
              :style="packTiltStyle"
              :disabled="stage === 'tearing'"
              data-test="pack-foil-trigger"
              @click="handlePackClick"
            >
              <!-- Light Beam Leaking Out of the Tear Seam as You Drag/Open -->
              <div
                class="cpos-seam-glow pointer-events-none"
                :class="`seam-${highestRarity}`"
                :style="{
                  opacity: stage === 'tearing' ? 1 : Math.min(1, tearProgress * 1.45),
                  transform: `scaleX(${stage === 'tearing' ? 1.2 : Math.max(0.15, tearProgress)})`,
                }"
                aria-hidden="true"
              />

              <!-- Top Foil Tear Strip (Draggable Right to Tear Open!) -->
              <div
                class="cpos-pack-cap"
                :style="capDragStyle"
                @pointerdown.stop="onSealPointerDown"
                @pointermove.stop="onSealPointerMove"
                @pointerup.stop="onSealPointerUp"
                @pointercancel.stop="onSealPointerUp"
              >
                <div class="cpos-crimp-top" aria-hidden="true" />
                <div class="cpos-tear-guide">
                  <span class="cpos-tear-line" />
                  <span class="cpos-tear-chip">✂ {{ t('rewards.cards.packTearStripHint') }}</span>
                  <span class="cpos-tear-line" />
                </div>
              </div>

              <!-- Main Booster Body -->
              <div class="cpos-pack-body">
                <div class="cpos-foil-sheen" aria-hidden="true" />
                <div class="cpos-foil-pattern" aria-hidden="true" />
                <div class="cpos-foil-glare" :style="glareStyle" aria-hidden="true" />

                <div class="relative z-[2] flex h-full flex-col items-center justify-between px-5 py-6 text-center">
                  <div class="flex w-full items-center justify-between text-[10px] font-bold tracking-[0.18em] opacity-85">
                    <span>SUB2 ARCHIVE</span>
                    <span class="rounded-full border border-current/35 px-2 py-0.5 font-mono">
                      ×{{ Math.max(quantity, items.length) }}
                    </span>
                  </div>

                  <!-- Center Emblem Medallion -->
                  <div class="my-3 flex flex-col items-center">
                    <div class="cpos-pack-emblem">
                      <span class="text-3xl">{{ packSkinMeta.icon }}</span>
                    </div>
                    <div class="mt-4 max-w-[196px] text-base font-extrabold leading-snug tracking-tight text-white drop-shadow">
                      {{ packSkinMeta.title }}
                    </div>
                    <div
                      v-if="packType === 'series' && seriesLabel"
                      class="mt-1 rounded-full border border-white/25 bg-black/25 px-3 py-0.5 text-[11px] font-semibold text-indigo-100"
                    >
                      {{ seriesLabel }}
                    </div>
                    <div class="mt-2 max-w-[190px] text-[11px] leading-snug text-white/80">
                      {{ packSkinMeta.tagline }}
                    </div>
                  </div>

                  <!-- Bottom Foil Seal -->
                  <div class="w-full border-t border-white/20 pt-3">
                    <div class="flex items-center justify-between font-mono text-[10px] uppercase tracking-[0.16em] text-white/75">
                      <span>{{ packSkinMeta.edition }}</span>
                      <span>3% ✦ HOLO</span>
                    </div>
                  </div>
                </div>

                <div class="cpos-crimp-bottom" aria-hidden="true" />
              </div>
            </button>
          </div>

          <!-- Action Hint Button -->
          <div class="mt-7 flex flex-col items-center gap-2">
            <button
              type="button"
              data-test="pack-tear-action-btn"
              class="inline-flex items-center gap-2 rounded-2xl bg-gradient-to-r from-amber-400 via-amber-500 to-orange-500 px-7 py-2.5 text-sm font-extrabold text-slate-950 shadow-lg shadow-amber-500/25 transition-all hover:scale-[1.03] hover:brightness-105 disabled:opacity-60"
              :disabled="stage === 'tearing'"
              @click="triggerTear"
            >
              <span>{{ stage === 'tearing' ? t('rewards.cards.packTearingLabel') : t('rewards.cards.packTearBtn') }}</span>
              <span aria-hidden="true">→</span>
            </button>
            <p class="text-xs text-slate-400">
              {{ t('rewards.cards.packTearSubHint', { count: items.length }) }}
            </p>
          </div>
        </div>

        <!-- ==================== STAGE 2: HEARTHSTONE-STYLE VELVET MAT 3D FLIP REVEAL ==================== -->
        <div
          v-else
          class="relative z-10 flex-1 overflow-y-auto px-5 py-6 sm:px-6"
          data-test="pack-stage-reveal"
        >
          <div
            class="mx-auto grid gap-4"
            :class="revealGridClass"
          >
            <div
              v-for="(drop, idx) in items"
              :key="`${drop.event_id}-${idx}`"
              class="cpos-card-slot relative flex flex-col items-center gap-2"
              :class="[
                justBurstIndices.includes(idx) && `is-burst-${rarityOf(drop.card_id)}`,
              ]"
              :style="{ '--deal-delay': `${Math.min(idx, 9) * 65}ms` }"
            >
              <!-- Per-Card Rarity Reveal Burst FX (Sunburst Rays + Shockwave + Particles on Flip!) -->
              <div
                v-if="justBurstIndices.includes(idx)"
                class="cpos-card-fx pointer-events-none"
                :class="`fx-${rarityOf(drop.card_id)}`"
                aria-hidden="true"
              >
                <span class="cpos-fx-ring" />
                <span v-if="isHighRarity(rarityOf(drop.card_id))" class="cpos-fx-rays" />
                <span
                  v-for="sp in cardBurstParticles(rarityOf(drop.card_id))"
                  :key="sp.id"
                  class="cpos-fx-particle"
                  :style="{
                    '--a': `${sp.angle}deg`,
                    '--d': `${sp.dist}px`,
                    '--s': `${sp.size}px`,
                  }"
                />
              </div>

              <!-- Hearthstone-Style Rarity Callout Ribbon (Floats Briefly on SR/SSR/MYTHIC Flip) -->
              <div
                v-if="justBurstIndices.includes(idx) && rarityBannerText(rarityOf(drop.card_id))"
                class="cpos-rarity-callout pointer-events-none"
                :class="`callout-${rarityOf(drop.card_id)}`"
              >
                {{ rarityBannerText(rarityOf(drop.card_id)) }}
              </div>

              <!-- 3D Flip Wrapper -->
              <div
                class="cpos-flip-scene"
                :class="[
                  isCardRevealed(idx) && 'is-flipped',
                  `rarity-aura-${rarityOf(drop.card_id)}`,
                  drop.is_holo && isCardRevealed(idx) && 'is-holo-revealed',
                ]"
                :data-test="`pack-reveal-card-${idx}`"
                @click="handleCardSlotClick(idx, drop.card_id)"
              >
                <div class="cpos-flip-inner">
                  <!-- Face-Down Ornate Collector Card Back (Hover Ignites Rarity Aura!) -->
                  <div class="cpos-face cpos-face-back">
                    <div class="cpos-back-rim-glow" :class="`rim-${rarityOf(drop.card_id)}`" aria-hidden="true" />
                    <div class="cpos-back-frame">
                      <div class="cpos-back-orb" :class="`orb-${rarityOf(drop.card_id)}`">
                        <span class="text-xl">{{ raritySymbol(rarityOf(drop.card_id)) }}</span>
                      </div>
                      <span class="mt-3 font-mono text-[10px] font-bold uppercase tracking-[0.22em] text-amber-200/80">
                        SUB2 ARCHIVE
                      </span>
                      <span class="mt-1.5 rounded-full border border-white/15 bg-white/10 px-2.5 py-0.5 text-[10px] font-semibold text-white/85">
                        {{ t('rewards.cards.packTapToFlip') }}
                      </span>
                    </div>
                  </div>

                  <!-- Face-Up Revealed Collectible Card -->
                  <div class="cpos-face cpos-face-front">
                    <CollectibleCard
                      v-if="catalogById[drop.card_id]"
                      :card="catalogById[drop.card_id]"
                      :owned="true"
                      :is-holo="drop.is_holo"
                      :is-new="drop.is_new"
                      :count="1"
                      :assets-base-url="assetsBaseUrl"
                      :compact="true"
                      :eager="true"
                    />
                    <span
                      v-if="drop.is_holo && justBurstIndices.includes(idx)"
                      class="cpos-holo-flash-sweep pointer-events-none"
                      aria-hidden="true"
                    />
                  </div>
                </div>
              </div>

              <!-- Post-Flip Badges -->
              <div class="min-h-[20px] text-center text-[11px]">
                <template v-if="isCardRevealed(idx)">
                  <span
                    v-if="drop.is_new"
                    class="mr-1 inline-flex rounded bg-emerald-500/20 px-1.5 py-0.5 text-[10px] font-bold text-emerald-300"
                  >
                    NEW
                  </span>
                  <span
                    v-if="drop.is_new_holo || drop.is_holo"
                    class="mr-1 inline-flex rounded bg-amber-500/20 px-1.5 py-0.5 text-[10px] font-bold text-amber-200"
                  >
                    ✦ HOLO
                  </span>
                  <span
                    v-if="drop.shards_awarded > 0"
                    class="font-mono font-semibold text-amber-300"
                  >
                    +{{ drop.shards_awarded }} 💎
                  </span>
                </template>
                <span v-else class="text-[10.5px]" :class="rarityHintColorClass(rarityOf(drop.card_id))">
                  {{ rarityHintLabel(rarityOf(drop.card_id)) }}
                </span>
              </div>
            </div>
          </div>

          <!-- Summary Footer Bar -->
          <div class="mt-6 flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-white/10 bg-white/[0.04] px-4 py-3 text-xs">
            <div class="flex flex-wrap items-center gap-3 text-slate-300">
              <span class="font-semibold text-white">
                {{ t('rewards.cards.packSummaryTotal', { count: items.length }) }}
              </span>
              <span v-if="summaryNewCount > 0" class="text-emerald-300">
                +{{ summaryNewCount }} NEW
              </span>
              <span v-if="summaryHoloCount > 0" class="text-amber-300">
                ✦ {{ summaryHoloCount }} HOLO
              </span>
              <span v-if="summaryShards > 0" class="font-mono text-amber-200">
                +{{ summaryShards }} 💎
              </span>
            </div>

            <div class="flex items-center gap-2">
              <button
                v-if="mode === 'pack'"
                type="button"
                data-test="pack-open-another-btn"
                class="rounded-xl border border-amber-400/35 bg-amber-500/15 px-3.5 py-1.5 font-semibold text-amber-200 transition-colors hover:bg-amber-500/25"
                @click="emit('open-shop')"
              >
                🎴 {{ t('rewards.cards.packOpenMoreBtn') }}
              </button>
              <button
                type="button"
                class="rounded-xl bg-white px-4 py-1.5 font-bold text-slate-900 transition-colors hover:bg-slate-100"
                @click="emit('close')"
              >
                {{ t('rewards.cards.packBackToAlbumBtn') }}
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import CollectibleCard from '@/components/rewards/CollectibleCard.vue'
import type { CardCatalogItem, CardDropResult, CardPackType, CardRarity } from '@/types/rewards'

export type PackRevealItem = Pick<
  CardDropResult,
  'event_id' | 'card_id' | 'is_new' | 'is_holo' | 'is_new_holo' | 'shards_awarded'
>

const RARITY_RANK: Record<CardRarity, number> = {
  common: 0,
  rare: 1,
  epic: 2,
  legendary: 3,
  mythic: 4,
}

const props = withDefaults(
  defineProps<{
    open: boolean
    mode?: 'pack' | 'replay'
    packType?: CardPackType
    seriesLabel?: string
    quantity?: number
    items: PackRevealItem[]
    catalogById: Record<string, CardCatalogItem>
    assetsBaseUrl?: string
    initialStage?: 'sealed' | 'reveal'
    initialAllRevealed?: boolean
  }>(),
  {
    mode: 'pack',
    packType: 'all',
    seriesLabel: '',
    quantity: 1,
    assetsBaseUrl: '',
    initialStage: undefined,
    initialAllRevealed: false,
  },
)

const emit = defineEmits<{
  close: []
  inspect: [cardId: string]
  'open-shop': []
}>()

const { t } = useI18n()

const stage = ref<'sealed' | 'tearing' | 'reveal'>('sealed')
const revealedIndices = ref<number[]>([])
const justBurstIndices = ref<number[]>([])
const stageShake = ref<'legendary' | 'mythic' | ''>('')
const stageFlash = ref<'epic' | 'legendary' | 'mythic' | ''>('')

// Interactive 3D Tilt & Drag-to-Tear State
const tiltX = ref(0)
const tiltY = ref(0)
const glareX = ref(50)
const glareY = ref(50)
const isDraggingSeal = ref(false)
const tearProgress = ref(0)
let dragStartX = 0
let suppressNextPackClick = false

let tearTimer: number | null = null
const activeTimers: number[] = []

const tearParticles = Array.from({ length: 16 }, (_, idx) => ({
  id: idx,
  angle: idx * 22.5 + (idx % 2 === 0 ? 5 : -5),
  dist: 120 + (idx % 3) * 42,
  size: 5 + (idx % 4) * 2.5,
  delay: (idx % 4) * 35,
}))

function trackTimer(id: number) {
  activeTimers.push(id)
}

function clearAllTimers() {
  if (tearTimer !== null) {
    window.clearTimeout(tearTimer)
    tearTimer = null
  }
  while (activeTimers.length > 0) {
    const id = activeTimers.pop()
    if (id !== undefined) window.clearTimeout(id)
  }
}

function resetForOpen() {
  clearAllTimers()
  tiltX.value = 0
  tiltY.value = 0
  tearProgress.value = 0
  isDraggingSeal.value = false
  justBurstIndices.value = []
  stageShake.value = ''
  stageFlash.value = ''
  if (props.initialStage) {
    stage.value = props.initialStage
  } else {
    stage.value = props.mode === 'pack' ? 'sealed' : 'reveal'
  }
  if (props.initialAllRevealed || props.mode === 'replay') {
    revealedIndices.value = props.items.map((_, i) => i)
  } else {
    revealedIndices.value = []
  }
}

watch(
  () => [props.open, props.items, props.mode, props.initialStage, props.initialAllRevealed] as const,
  ([isOpen]) => {
    if (isOpen) {
      resetForOpen()
    } else {
      clearAllTimers()
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  clearAllTimers()
})

function rarityOf(cardId: string): CardRarity {
  return props.catalogById[cardId]?.rarity || 'common'
}

function isHighRarity(r: CardRarity): boolean {
  return r === 'epic' || r === 'legendary' || r === 'mythic'
}

function cardBurstParticles(r: CardRarity) {
  const count = r === 'mythic' ? 16 : r === 'legendary' ? 12 : r === 'epic' ? 8 : 6
  const step = 360 / count
  return Array.from({ length: count }, (_, i) => ({
    id: i,
    angle: Math.round(i * step),
    dist: (r === 'mythic' ? 104 : r === 'legendary' ? 92 : 68) + (i % 2) * 18,
    size: r === 'mythic' ? 7 : r === 'legendary' ? 6 : 4.5,
  }))
}

const highestRarity = computed<CardRarity>(() => {
  let best: CardRarity = 'common'
  for (const item of props.items) {
    const r = rarityOf(item.card_id)
    if (RARITY_RANK[r] > RARITY_RANK[best]) best = r
  }
  return best
})

const highestRevealedRarity = computed<CardRarity>(() => {
  let best: CardRarity = 'common'
  for (const idx of revealedIndices.value) {
    const item = props.items[idx]
    if (!item) continue
    const r = rarityOf(item.card_id)
    if (RARITY_RANK[r] > RARITY_RANK[best]) best = r
  }
  return best
})

const activeAmbientRarity = computed<CardRarity>(() =>
  stage.value === 'reveal' ? highestRevealedRarity.value : highestRarity.value,
)

const packTiltStyle = computed(() => {
  if (stage.value === 'tearing') return undefined
  return {
    transform: `rotateX(${tiltX.value.toFixed(1)}deg) rotateY(${tiltY.value.toFixed(1)}deg)`,
  }
})

const glareStyle = computed(() => ({
  background: `radial-gradient(circle at ${glareX.value}% ${glareY.value}%, rgba(255,255,255,0.28) 0%, transparent 56%)`,
}))

const capDragStyle = computed(() => {
  if (stage.value === 'tearing' || tearProgress.value <= 0) return undefined
  const px = tearProgress.value * 58
  const py = -tearProgress.value * 16
  const rot = tearProgress.value * 14
  return {
    transform: `translate(${px.toFixed(1)}px, ${py.toFixed(1)}px) rotate(${rot.toFixed(1)}deg)`,
    transition: isDraggingSeal.value ? 'none' : 'transform 0.28s cubic-bezier(0.22, 1, 0.36, 1)',
  }
})

function onPackPointerMove(e: PointerEvent) {
  if (stage.value !== 'sealed' || prefersReducedMotion()) return
  const el = e.currentTarget as HTMLElement | null
  if (!el) return
  const rect = el.getBoundingClientRect()
  const nx = Math.max(-1, Math.min(1, ((e.clientX - rect.left) / rect.width) * 2 - 1))
  const ny = Math.max(-1, Math.min(1, ((e.clientY - rect.top) / rect.height) * 2 - 1))
  tiltY.value = nx * 9
  tiltX.value = -ny * 7
  glareX.value = Math.round(((nx + 1) / 2) * 100)
  glareY.value = Math.round(((ny + 1) / 2) * 100)
}

function onPackPointerLeave() {
  tiltX.value = 0
  tiltY.value = 0
  glareX.value = 50
  glareY.value = 50
}

function onSealPointerDown(e: PointerEvent) {
  if (stage.value !== 'sealed') return
  isDraggingSeal.value = true
  dragStartX = e.clientX
  ;(e.currentTarget as HTMLElement | null)?.setPointerCapture?.(e.pointerId)
}

function onSealPointerMove(e: PointerEvent) {
  if (!isDraggingSeal.value || stage.value !== 'sealed') return
  const delta = Math.max(0, e.clientX - dragStartX)
  tearProgress.value = Math.min(1, delta / 145)
  if (tearProgress.value >= 0.58) {
    isDraggingSeal.value = false
    suppressNextPackClick = true
    triggerTear()
  }
}

function onSealPointerUp() {
  if (!isDraggingSeal.value) return
  isDraggingSeal.value = false
  if (tearProgress.value >= 0.45) {
    suppressNextPackClick = true
    triggerTear()
  } else {
    if (tearProgress.value > 0.08) {
      suppressNextPackClick = true
    }
    tearProgress.value = 0
  }
}

function handlePackClick() {
  if (suppressNextPackClick) {
    suppressNextPackClick = false
    return
  }
  triggerTear()
}

const packSkinMeta = computed(() => {
  switch (props.packType) {
    case 'series':
      return {
        icon: '🧭',
        title: t('rewards.cards.packSeriesTitle'),
        tagline: t('rewards.cards.packSeriesDesc'),
        edition: 'SERIES EDITION',
      }
    case 'premium':
      return {
        icon: '👑',
        title: t('rewards.cards.packPremiumTitle'),
        tagline: t('rewards.cards.packPremiumDesc'),
        edition: 'SR+ GUARANTEED',
      }
    case 'gift':
      return {
        icon: '🎁',
        title: t('rewards.cards.packGiftTitle'),
        tagline: t('rewards.cards.packGiftDesc'),
        edition: 'GIFT EDITION',
      }
    default:
      return {
        icon: '✦',
        title: t('rewards.cards.packAllTitle'),
        tagline: t('rewards.cards.packAllDesc'),
        edition: 'STANDARD EDITION',
      }
  }
})

const headerTitle = computed(() => {
  if (props.mode === 'replay') return t('rewards.cards.revealReplayTitle')
  if (stage.value === 'sealed' || stage.value === 'tearing') {
    return `${packSkinMeta.value.title}${props.packType === 'series' && props.seriesLabel ? ` · ${props.seriesLabel}` : ''}`
  }
  return t('rewards.cards.revealTitle')
})

const headerSubtitle = computed(() => {
  if (stage.value === 'sealed' || stage.value === 'tearing') {
    return t('rewards.cards.packStageSealedSubtitle')
  }
  if (!allRevealed.value) {
    return t('rewards.cards.packStageFlipSubtitle', {
      revealed: revealedIndices.value.length,
      total: props.items.length,
    })
  }
  return t('rewards.cards.packStageDoneSubtitle')
})

const revealGridClass = computed(() => {
  const n = props.items.length
  if (n <= 1) return 'max-w-[240px] grid-cols-1'
  if (n === 2) return 'max-w-[490px] grid-cols-2'
  if (n === 3) return 'max-w-[720px] grid-cols-2 sm:grid-cols-3'
  if (n === 4) return 'max-w-[820px] grid-cols-2 sm:grid-cols-4'
  return 'grid-cols-2 sm:grid-cols-3 md:grid-cols-5'
})

const allRevealed = computed(() => props.items.length > 0 && revealedIndices.value.length >= props.items.length)
const summaryNewCount = computed(() => props.items.filter((x) => x.is_new).length)
const summaryHoloCount = computed(() => props.items.filter((x) => x.is_holo || x.is_new_holo).length)
const summaryShards = computed(() => props.items.reduce((acc, x) => acc + (x.shards_awarded || 0), 0))

function isCardRevealed(idx: number): boolean {
  return revealedIndices.value.includes(idx)
}

function raritySymbol(r: CardRarity): string {
  switch (r) {
    case 'mythic':
      return '✦'
    case 'legendary':
      return '★'
    case 'epic':
      return '◆'
    case 'rare':
      return '◈'
    default:
      return '◇'
  }
}

function rarityHintLabel(r: CardRarity): string {
  switch (r) {
    case 'mythic':
      return t('rewards.cards.packAuraMythic')
    case 'legendary':
      return t('rewards.cards.packAuraLegendary')
    case 'epic':
      return t('rewards.cards.packAuraEpic')
    default:
      return t('rewards.cards.packTapToFlip')
  }
}

function rarityHintColorClass(r: CardRarity): string {
  switch (r) {
    case 'mythic':
      return 'font-bold text-fuchsia-300'
    case 'legendary':
      return 'font-bold text-amber-300'
    case 'epic':
      return 'font-semibold text-purple-300'
    case 'rare':
      return 'text-sky-300/90'
    default:
      return 'text-slate-400'
  }
}

function rarityBannerText(r: CardRarity): string {
  switch (r) {
    case 'mythic':
      return t('rewards.cards.packBannerMythic')
    case 'legendary':
      return t('rewards.cards.packBannerLegendary')
    case 'epic':
      return t('rewards.cards.packBannerEpic')
    default:
      return ''
  }
}

function prefersReducedMotion(): boolean {
  return typeof window !== 'undefined' && window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
}

function triggerStageImpact(r: CardRarity) {
  if (prefersReducedMotion()) return
  if (r === 'mythic' || r === 'legendary') {
    stageShake.value = r
    stageFlash.value = r
    trackTimer(window.setTimeout(() => {
      if (stageShake.value === r) stageShake.value = ''
    }, r === 'mythic' ? 560 : 420))
    trackTimer(window.setTimeout(() => {
      if (stageFlash.value === r) stageFlash.value = ''
    }, 680))
  } else if (r === 'epic') {
    stageFlash.value = 'epic'
    trackTimer(window.setTimeout(() => {
      if (stageFlash.value === 'epic') stageFlash.value = ''
    }, 450))
  }
}

function triggerTear() {
  if (stage.value !== 'sealed') return
  if (prefersReducedMotion()) {
    stage.value = 'reveal'
    return
  }
  stage.value = 'tearing'
  tearProgress.value = 1
  if (highestRarity.value === 'legendary' || highestRarity.value === 'mythic') {
    triggerStageImpact(highestRarity.value)
  }
  tearTimer = window.setTimeout(() => {
    stage.value = 'reveal'
    if (props.items.length === 1) {
      const tId = window.setTimeout(() => {
        revealSingleCard(0)
      }, 220)
      trackTimer(tId)
    }
  }, 660)
}

function revealSingleCard(idx: number) {
  if (revealedIndices.value.includes(idx)) return
  revealedIndices.value = [...revealedIndices.value, idx]
  const item = props.items[idx]
  if (item && !prefersReducedMotion()) {
    const r = rarityOf(item.card_id)
    justBurstIndices.value = [...justBurstIndices.value.filter((x) => x !== idx), idx]
    triggerStageImpact(r)
    trackTimer(window.setTimeout(() => {
      justBurstIndices.value = justBurstIndices.value.filter((x) => x !== idx)
    }, r === 'mythic' ? 1450 : r === 'legendary' ? 1250 : 900))
  }
}

function revealAllCards() {
  clearAllTimers()
  const unflipped: number[] = []
  props.items.forEach((_, idx) => {
    if (!revealedIndices.value.includes(idx)) unflipped.push(idx)
  })
  if (prefersReducedMotion() || unflipped.length <= 1) {
    revealedIndices.value = props.items.map((_, i) => i)
    return
  }
  // Flip lower rarities first and save the highest-rarity climax for last (Hearthstone drama!)
  const ordered = [...unflipped].sort((a, b) => {
    const ra = RARITY_RANK[rarityOf(props.items[a].card_id)]
    const rb = RARITY_RANK[rarityOf(props.items[b].card_id)]
    return ra - rb
  })
  ordered.forEach((cardIdx, order) => {
    const id = window.setTimeout(() => {
      revealSingleCard(cardIdx)
    }, order * 145)
    trackTimer(id)
  })
}

function handleCardSlotClick(idx: number, cardId: string) {
  if (!isCardRevealed(idx)) {
    revealSingleCard(idx)
  } else {
    emit('inspect', cardId)
  }
}

function handleBackdropClose() {
  if (stage.value === 'tearing') return
  emit('close')
}
</script>

<style scoped>
.cpos-shell.is-shaking-legendary {
  animation: cpos-shake-sm 0.42s cubic-bezier(0.36, 0.07, 0.19, 0.97);
}
.cpos-shell.is-shaking-mythic {
  animation: cpos-shake-lg 0.56s cubic-bezier(0.36, 0.07, 0.19, 0.97);
}

.cpos-aura {
  position: absolute;
  inset: -20%;
  opacity: 0.46;
  background: radial-gradient(circle at 50% 35%, rgba(56, 189, 248, 0.18), transparent 62%);
  transition: background 0.5s ease;
}
.cpos-aura.aura-rare {
  background: radial-gradient(circle at 50% 35%, rgba(56, 189, 248, 0.26), transparent 64%);
}
.cpos-aura.aura-epic {
  background: radial-gradient(circle at 50% 35%, rgba(168, 85, 247, 0.34), transparent 64%);
}
.cpos-aura.aura-legendary {
  background: radial-gradient(circle at 50% 35%, rgba(245, 158, 11, 0.38), rgba(251, 146, 60, 0.14) 40%, transparent 66%);
}
.cpos-aura.aura-mythic {
  background: radial-gradient(circle at 50% 35%, rgba(232, 121, 249, 0.36), rgba(56, 189, 248, 0.24) 36%, rgba(251, 191, 36, 0.14) 55%, transparent 70%);
}

.cpos-stage-flash {
  position: absolute;
  inset: 0;
  z-index: 30;
  animation: cpos-veil-flash 0.65s ease-out forwards;
}
.cpos-stage-flash.flash-epic {
  background: radial-gradient(circle at 50% 45%, rgba(192, 132, 252, 0.24), transparent 72%);
}
.cpos-stage-flash.flash-legendary {
  background: radial-gradient(circle at 50% 45%, rgba(253, 224, 71, 0.36), rgba(245, 158, 11, 0.14) 48%, transparent 76%);
}
.cpos-stage-flash.flash-mythic {
  background: radial-gradient(circle at 50% 45%, rgba(255, 255, 255, 0.45), rgba(232, 121, 249, 0.26) 35%, rgba(56, 189, 248, 0.2) 56%, transparent 78%);
}

/* ==================== STAGE 1: FOIL BOOSTER PACK & TEAR FX ==================== */
.cpos-pack-perspective {
  perspective: 1000px;
}

.cpos-pack-sunburst {
  position: absolute;
  width: 520px;
  height: 520px;
  border-radius: 9999px;
  background: repeating-conic-gradient(
    from 0deg,
    var(--ray-color, rgba(125, 211, 252, 0.22)) 0deg 8deg,
    transparent 8deg 22deg
  );
  -webkit-mask-image: radial-gradient(circle, #000 18%, transparent 70%);
  mask-image: radial-gradient(circle, #000 18%, transparent 70%);
  animation: cpos-spin-slow 24s linear infinite;
  transition: opacity 0.25s ease, transform 0.5s ease;
}
.cpos-pack-sunburst.is-active {
  animation-duration: 9s;
  transform: scale(1.12);
}
.cpos-pack-sunburst.rays-rare { --ray-color: rgba(56, 189, 248, 0.3); }
.cpos-pack-sunburst.rays-epic { --ray-color: rgba(192, 132, 252, 0.38); }
.cpos-pack-sunburst.rays-legendary { --ray-color: rgba(251, 191, 36, 0.46); }
.cpos-pack-sunburst.rays-mythic { --ray-color: rgba(244, 114, 182, 0.48); }

.cpos-pack-btn {
  position: relative;
  width: 240px;
  display: flex;
  flex-direction: column;
  align-items: stretch;
  border: none;
  background: transparent;
  padding: 0;
  cursor: pointer;
  transform-style: preserve-3d;
  animation: cpos-float 3.4s ease-in-out infinite;
  transition: transform 0.16s ease-out;
}

.cpos-pack-btn.is-dragging {
  animation: none;
}

.cpos-pack-btn:hover:not(:disabled):not(.is-dragging) {
  filter: brightness(1.05);
}

.cpos-seam-glow {
  position: absolute;
  top: 41px;
  left: -18px;
  right: -18px;
  height: 10px;
  z-index: 12;
  border-radius: 9999px;
  background: linear-gradient(90deg, transparent, #ffffff 35%, var(--seam-color, #7dd3fc) 50%, #ffffff 65%, transparent);
  filter: blur(4px);
  transform-origin: left center;
  transition: opacity 0.15s ease;
}
.cpos-seam-glow.seam-epic { --seam-color: #c084fc; }
.cpos-seam-glow.seam-legendary { --seam-color: #fbbf24; height: 14px; }
.cpos-seam-glow.seam-mythic { --seam-color: #f472b6; height: 16px; }

.cpos-pack-cap {
  position: relative;
  z-index: 6;
  height: 45px;
  border-top-left-radius: 10px;
  border-top-right-radius: 10px;
  background: var(--pack-bg);
  border: 1.5px solid var(--pack-border);
  border-bottom: 1.5px dashed rgba(255, 255, 255, 0.62);
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  overflow: hidden;
  cursor: grab;
  touch-action: none;
  box-shadow: 0 -2px 12px rgba(0, 0, 0, 0.25), inset 0 1px 0 rgba(255, 255, 255, 0.35);
  transition: transform 0.56s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.5s ease;
}
.cpos-pack-cap:active {
  cursor: grabbing;
}

.cpos-pack-btn.is-tearing {
  animation: cpos-pack-shake 0.36s ease-in-out;
}

.cpos-pack-btn.is-tearing .cpos-pack-cap {
  transform: translate(92px, -62px) rotate(26deg) !important;
  opacity: 0;
}

.cpos-pack-body {
  position: relative;
  height: 296px;
  border-bottom-left-radius: 12px;
  border-bottom-right-radius: 12px;
  background: var(--pack-bg);
  border: 1.5px solid var(--pack-border);
  border-top: none;
  overflow: hidden;
  box-shadow:
    0 28px 56px -20px rgba(0, 0, 0, 0.78),
    0 0 42px -12px var(--pack-glow),
    inset 0 0 0 1px rgba(255, 255, 255, 0.14);
  transition: transform 0.52s ease, filter 0.45s ease;
}

.cpos-pack-btn.is-tearing .cpos-pack-body {
  transform: scale(1.08);
  filter: brightness(1.42);
}

.cpos-crimp-top,
.cpos-crimp-bottom {
  height: 10px;
  width: 100%;
  background: repeating-linear-gradient(
    90deg,
    rgba(255, 255, 255, 0.24) 0px,
    rgba(255, 255, 255, 0.24) 3px,
    rgba(0, 0, 0, 0.22) 3px,
    rgba(0, 0, 0, 0.22) 6px
  );
  opacity: 0.74;
}

.cpos-crimp-bottom {
  position: absolute;
  bottom: 0;
  left: 0;
}

.cpos-tear-guide {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 0 10px 6px;
}

.cpos-tear-line {
  flex: 1;
  height: 1px;
  background: rgba(255, 255, 255, 0.48);
}

.cpos-tear-chip {
  font-size: 9.5px;
  font-weight: 700;
  letter-spacing: 0.06em;
  color: rgba(255, 255, 255, 0.94);
  white-space: nowrap;
}

.cpos-foil-pattern {
  position: absolute;
  inset: 0;
  background-image:
    repeating-linear-gradient(135deg, rgba(255, 255, 255, 0.05) 0 12px, transparent 12px 24px),
    radial-gradient(circle at 50% 42%, rgba(255, 255, 255, 0.16), transparent 62%);
  pointer-events: none;
}

.cpos-foil-glare {
  position: absolute;
  inset: 0;
  pointer-events: none;
  mix-blend-mode: screen;
}

.cpos-foil-sheen {
  position: absolute;
  inset: -40%;
  background: linear-gradient(112deg, transparent 36%, rgba(255, 255, 255, 0.34) 50%, transparent 64%);
  transform: translateX(-120%) rotate(12deg);
  animation: cpos-sheen 4.2s ease-in-out infinite;
  pointer-events: none;
}

.cpos-pack-emblem {
  width: 72px;
  height: 72px;
  border-radius: 22px;
  display: flex;
  align-items: center;
  justify-content: center;
  background: radial-gradient(circle at 30% 25%, rgba(255, 255, 255, 0.3), rgba(15, 23, 42, 0.38));
  border: 1.5px solid rgba(255, 255, 255, 0.42);
  box-shadow: 0 10px 24px rgba(0, 0, 0, 0.35), inset 0 1px 0 rgba(255, 255, 255, 0.5);
}

/* Pack Type Foil Skins */
.pack-skin-all {
  --pack-bg: linear-gradient(155deg, #1b3b5a 0%, #0f243b 48%, #1e4e68 100%);
  --pack-border: rgba(125, 211, 252, 0.55);
  --pack-glow: rgba(56, 189, 248, 0.55);
}
.pack-skin-series {
  --pack-bg: linear-gradient(155deg, #312e81 0%, #1e1b4b 50%, #4c1d95 100%);
  --pack-border: rgba(165, 180, 252, 0.58);
  --pack-glow: rgba(129, 140, 248, 0.58);
}
.pack-skin-premium {
  --pack-bg: linear-gradient(155deg, #423319 0%, #1c160d 48%, #5e4418 100%);
  --pack-border: rgba(246, 211, 117, 0.78);
  --pack-glow: rgba(245, 158, 11, 0.65);
}
.pack-skin-gift {
  --pack-bg: linear-gradient(155deg, #6d1b4a 0%, #3b102d 50%, #831843 100%);
  --pack-border: rgba(249, 168, 212, 0.65);
  --pack-glow: rgba(236, 72, 153, 0.58);
}

/* Tear Energy Burst + Flying Sparks */
.cpos-tear-burst {
  position: absolute;
  width: 360px;
  height: 360px;
  border-radius: 9999px;
  display: flex;
  align-items: center;
  justify-content: center;
  background: radial-gradient(circle, rgba(255, 255, 255, 0.94) 0%, rgba(125, 211, 252, 0.6) 36%, transparent 72%);
  animation: cpos-burst 0.66s ease-out forwards;
  z-index: 20;
  --spark-color: #bae6fd;
}
.cpos-tear-burst.burst-epic {
  background: radial-gradient(circle, rgba(255, 255, 255, 0.96) 0%, rgba(192, 132, 252, 0.72) 40%, transparent 74%);
  --spark-color: #d8b4fe;
}
.cpos-tear-burst.burst-legendary {
  background: radial-gradient(circle, #fffef0 0%, rgba(251, 191, 36, 0.82) 42%, rgba(249, 115, 22, 0.25) 60%, transparent 78%);
  --spark-color: #fde047;
}
.cpos-tear-burst.burst-mythic {
  background: radial-gradient(circle, #ffffff 0%, rgba(244, 114, 182, 0.8) 30%, rgba(56, 189, 248, 0.65) 52%, transparent 78%);
  --spark-color: #f0abfc;
}

.cpos-spark {
  position: absolute;
  width: var(--size);
  height: var(--size);
  border-radius: 9999px;
  background: var(--spark-color);
  box-shadow: 0 0 12px var(--spark-color);
  animation: cpos-spark-fly 0.62s cubic-bezier(0.16, 1, 0.3, 1) var(--delay) forwards;
}

/* ==================== STAGE 2: HEARTHSTONE 3D FLIP & PER-RARITY FX ==================== */
.cpos-card-slot {
  min-width: 0;
  animation: cpos-deal-in 0.38s cubic-bezier(0.22, 1, 0.36, 1) var(--deal-delay, 0ms) backwards;
}

/* Per-Card Flip Burst FX */
.cpos-card-fx {
  position: absolute;
  inset: -16px;
  z-index: 25;
  display: flex;
  align-items: center;
  justify-content: center;
  --fx-color: rgba(148, 163, 184, 0.75);
}
.cpos-card-fx.fx-rare { --fx-color: #38bdf8; }
.cpos-card-fx.fx-epic { --fx-color: #c084fc; }
.cpos-card-fx.fx-legendary { --fx-color: #fbbf24; }
.cpos-card-fx.fx-mythic { --fx-color: #f472b6; }

.cpos-fx-ring {
  position: absolute;
  width: 78%;
  aspect-ratio: 1;
  border-radius: 9999px;
  border: 3px solid var(--fx-color);
  box-shadow: 0 0 24px var(--fx-color), inset 0 0 18px var(--fx-color);
  animation: cpos-ring-expand 0.72s cubic-bezier(0.16, 1, 0.3, 1) forwards;
}

.cpos-fx-rays {
  position: absolute;
  width: 240px;
  height: 240px;
  border-radius: 9999px;
  background: repeating-conic-gradient(
    from 0deg,
    var(--fx-color) 0deg 10deg,
    transparent 10deg 28deg
  );
  -webkit-mask-image: radial-gradient(circle, #000 10%, transparent 68%);
  mask-image: radial-gradient(circle, #000 10%, transparent 68%);
  animation: cpos-card-rays 1.15s ease-out forwards;
}

.cpos-fx-particle {
  position: absolute;
  width: var(--s);
  height: var(--s);
  border-radius: 9999px;
  background: var(--fx-color);
  box-shadow: 0 0 10px var(--fx-color);
  animation: cpos-particle-pop 0.85s cubic-bezier(0.12, 0.85, 0.22, 1) forwards;
}
.cpos-card-fx.fx-mythic .cpos-fx-particle:nth-child(odd) {
  background: #38bdf8;
  box-shadow: 0 0 12px #38bdf8;
}
.cpos-card-fx.fx-mythic .cpos-fx-particle:nth-child(3n) {
  background: #fde047;
  box-shadow: 0 0 12px #fde047;
}

/* Rarity Callout Banner (Floats Above Flipped SR / SSR / MYTHIC Card) */
.cpos-rarity-callout {
  position: absolute;
  top: -14px;
  left: 50%;
  z-index: 30;
  transform: translateX(-50%);
  white-space: nowrap;
  border-radius: 9999px;
  padding: 2px 10px;
  font-size: 10.5px;
  font-weight: 800;
  letter-spacing: 0.06em;
  box-shadow: 0 6px 18px rgba(0, 0, 0, 0.55);
  animation: cpos-callout-rise 1.2s cubic-bezier(0.22, 1, 0.36, 1) forwards;
}
.cpos-rarity-callout.callout-epic {
  background: linear-gradient(90deg, #7e22ce, #a855f7);
  color: #faf5ff;
  border: 1px solid rgba(233, 213, 255, 0.6);
}
.cpos-rarity-callout.callout-legendary {
  background: linear-gradient(90deg, #d97706, #fbbf24, #f59e0b);
  color: #1c1406;
  border: 1px solid #fef08a;
  box-shadow: 0 0 22px rgba(251, 191, 36, 0.78);
}
.cpos-rarity-callout.callout-mythic {
  background: linear-gradient(90deg, #ec4899, #8b5cf6, #06b6d4);
  color: #ffffff;
  border: 1px solid rgba(255, 255, 255, 0.85);
  box-shadow: 0 0 26px rgba(236, 72, 153, 0.82);
}

.cpos-flip-scene {
  position: relative;
  width: 100%;
  aspect-ratio: 3 / 4.25;
  perspective: 1100px;
  cursor: pointer;
  border-radius: 16px;
  transition: box-shadow 0.28s ease, transform 0.24s ease;
}

/* Base Unflipped Rarity Edge Auras (Hearthstone Hover Ignition!) */
.cpos-flip-scene.rarity-aura-rare:not(.is-flipped):hover {
  box-shadow: 0 0 24px -2px rgba(56, 189, 248, 0.72);
}
.cpos-flip-scene.rarity-aura-epic:not(.is-flipped) {
  box-shadow: 0 0 22px -4px rgba(168, 85, 247, 0.65);
}
.cpos-flip-scene.rarity-aura-epic:not(.is-flipped):hover {
  box-shadow: 0 0 32px 0 rgba(192, 132, 252, 0.9);
}
.cpos-flip-scene.rarity-aura-legendary:not(.is-flipped) {
  box-shadow: 0 0 28px -2px rgba(245, 158, 11, 0.82);
  animation: cpos-legendary-breathe 2.2s ease-in-out infinite;
}
.cpos-flip-scene.rarity-aura-legendary:not(.is-flipped):hover {
  box-shadow: 0 0 40px 2px rgba(251, 191, 36, 0.96);
}
.cpos-flip-scene.rarity-aura-mythic:not(.is-flipped) {
  box-shadow: 0 0 30px -1px rgba(232, 121, 249, 0.85), 0 0 20px -2px rgba(56, 189, 248, 0.75);
  animation: cpos-mythic-breathe 2s ease-in-out infinite;
}
.cpos-flip-scene.rarity-aura-mythic:not(.is-flipped):hover {
  box-shadow: 0 0 44px 3px rgba(244, 114, 182, 0.95), 0 0 28px 2px rgba(56, 189, 248, 0.9);
}

/* Post-Flip Persistent Prestige Glow on SSR & MYTHIC */
.cpos-flip-scene.is-flipped.rarity-aura-legendary {
  box-shadow: 0 0 26px -4px rgba(245, 158, 11, 0.62);
}
.cpos-flip-scene.is-flipped.rarity-aura-mythic {
  box-shadow: 0 0 30px -4px rgba(232, 121, 249, 0.68), 0 0 18px -4px rgba(56, 189, 248, 0.55);
}

.cpos-flip-inner {
  position: relative;
  width: 100%;
  height: 100%;
  transform-style: preserve-3d;
  transition: transform 0.64s cubic-bezier(0.22, 1, 0.36, 1);
}

.cpos-flip-scene.is-flipped .cpos-flip-inner {
  transform: rotateY(180deg);
}

.cpos-face {
  position: absolute;
  inset: 0;
  backface-visibility: hidden;
  -webkit-backface-visibility: hidden;
  border-radius: 16px;
}

.cpos-face-back {
  z-index: 2;
  transform: rotateY(0deg);
  padding: 6px;
  background: linear-gradient(145deg, #2b2419 0%, #14192b 52%, #1d2640 100%);
  border: 1.5px solid rgba(235, 195, 112, 0.55);
  box-shadow: 0 14px 26px -14px rgba(0, 0, 0, 0.75);
  opacity: 1;
  overflow: hidden;
  transition: transform 0.22s ease, border-color 0.22s ease, opacity 0.16s ease 0.22s;
}

.cpos-back-rim-glow {
  position: absolute;
  inset: -2px;
  border-radius: 16px;
  opacity: 0;
  transition: opacity 0.24s ease;
  pointer-events: none;
}
.cpos-flip-scene:hover:not(.is-flipped) .cpos-back-rim-glow {
  opacity: 1;
}
.cpos-back-rim-glow.rim-rare {
  box-shadow: inset 0 0 18px rgba(56, 189, 248, 0.55);
}
.cpos-back-rim-glow.rim-epic {
  box-shadow: inset 0 0 22px rgba(192, 132, 252, 0.72);
}
.cpos-back-rim-glow.rim-legendary {
  opacity: 0.65;
  box-shadow: inset 0 0 26px rgba(251, 191, 36, 0.85);
}
.cpos-back-rim-glow.rim-mythic {
  opacity: 0.78;
  box-shadow: inset 0 0 28px rgba(244, 114, 182, 0.88), inset 0 0 14px rgba(56, 189, 248, 0.72);
}

.cpos-flip-scene.is-flipped .cpos-face-back {
  opacity: 0;
  pointer-events: none;
}

.cpos-flip-scene:hover:not(.is-flipped) .cpos-face-back {
  transform: translateY(-4px) scale(1.015);
  border-color: rgba(251, 220, 146, 0.92);
}

.cpos-back-frame {
  position: relative;
  z-index: 1;
  width: 100%;
  height: 100%;
  border-radius: 11px;
  border: 1px solid rgba(235, 195, 112, 0.3);
  background:
    radial-gradient(circle at 50% 42%, rgba(235, 195, 112, 0.14), transparent 64%),
    repeating-linear-gradient(45deg, rgba(255, 255, 255, 0.02) 0 8px, transparent 8px 16px);
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  padding: 10px;
  text-align: center;
}

.cpos-back-orb {
  width: 48px;
  height: 48px;
  border-radius: 9999px;
  display: flex;
  align-items: center;
  justify-content: center;
  border: 1.5px solid rgba(226, 232, 240, 0.45);
  background: rgba(30, 41, 59, 0.8);
  color: #e2e8f0;
}
.cpos-back-orb.orb-rare {
  border-color: rgba(56, 189, 248, 0.75);
  color: #7dd3fc;
  box-shadow: 0 0 12px rgba(56, 189, 248, 0.38);
}
.cpos-back-orb.orb-epic {
  border-color: rgba(192, 132, 252, 0.85);
  color: #e9d5ff;
  box-shadow: 0 0 18px rgba(168, 85, 247, 0.55);
}
.cpos-back-orb.orb-legendary {
  border-color: rgba(251, 191, 36, 0.95);
  color: #fef08a;
  box-shadow: 0 0 22px rgba(245, 158, 11, 0.75);
}
.cpos-back-orb.orb-mythic {
  border-color: rgba(244, 114, 182, 0.95);
  color: #ffffff;
  background: linear-gradient(135deg, rgba(217, 70, 239, 0.62), rgba(56, 189, 248, 0.62));
  box-shadow: 0 0 26px rgba(232, 121, 249, 0.82);
}

.cpos-face-front {
  z-index: 3;
  transform: rotateY(180deg);
  opacity: 0;
  pointer-events: none;
  overflow: hidden;
  transition: opacity 0.16s ease 0.22s;
}

.cpos-flip-scene.is-flipped .cpos-face-front {
  opacity: 1;
  pointer-events: auto;
}

.cpos-holo-flash-sweep {
  position: absolute;
  inset: -40%;
  z-index: 10;
  background: linear-gradient(
    115deg,
    transparent 30%,
    rgba(255, 255, 255, 0.68) 46%,
    rgba(244, 114, 182, 0.45) 52%,
    rgba(56, 189, 248, 0.45) 58%,
    transparent 70%
  );
  animation: cpos-holo-sweep 0.95s ease-out 0.25s forwards;
}

@keyframes cpos-float {
  0%, 100% { transform: translateY(0); }
  50% { transform: translateY(-6px); }
}

@keyframes cpos-spin-slow {
  to { transform: rotate(360deg); }
}

@keyframes cpos-sheen {
  0%, 58% { transform: translateX(-130%) rotate(12deg); }
  85%, 100% { transform: translateX(130%) rotate(12deg); }
}

@keyframes cpos-pack-shake {
  0%, 100% { transform: rotate(0deg) scale(1); }
  20% { transform: rotate(-3deg) scale(1.04); }
  45% { transform: rotate(3deg) scale(1.06); }
  70% { transform: rotate(-2deg) scale(1.05); }
}

@keyframes cpos-burst {
  0% { transform: scale(0.2); opacity: 0.96; }
  65% { transform: scale(1.55); opacity: 0.72; }
  100% { transform: scale(2.25); opacity: 0; }
}

@keyframes cpos-spark-fly {
  0% {
    transform: rotate(var(--angle)) translateX(0) scale(1);
    opacity: 1;
  }
  100% {
    transform: rotate(var(--angle)) translateX(var(--dist)) scale(0.15);
    opacity: 0;
  }
}

@keyframes cpos-deal-in {
  from {
    opacity: 0;
    transform: translateY(22px) scale(0.9);
  }
  to {
    opacity: 1;
    transform: translateY(0) scale(1);
  }
}

@keyframes cpos-ring-expand {
  0% { transform: scale(0.35); opacity: 1; }
  100% { transform: scale(1.75); opacity: 0; }
}

@keyframes cpos-card-rays {
  0% { transform: rotate(0deg) scale(0.35); opacity: 0.92; }
  45% { opacity: 0.78; }
  100% { transform: rotate(75deg) scale(1.35); opacity: 0; }
}

@keyframes cpos-particle-pop {
  0% {
    transform: rotate(var(--a)) translateX(10px) scale(1.1);
    opacity: 1;
  }
  100% {
    transform: rotate(var(--a)) translateX(var(--d)) scale(0.1);
    opacity: 0;
  }
}

@keyframes cpos-callout-rise {
  0% { opacity: 0; transform: translate(-50%, 12px) scale(0.8); }
  20% { opacity: 1; transform: translate(-50%, -2px) scale(1.06); }
  72% { opacity: 1; transform: translate(-50%, -6px) scale(1); }
  100% { opacity: 0; transform: translate(-50%, -18px) scale(0.95); }
}

@keyframes cpos-legendary-breathe {
  0%, 100% { box-shadow: 0 0 24px -2px rgba(245, 158, 11, 0.72); }
  50% { box-shadow: 0 0 36px 2px rgba(251, 191, 36, 0.95); }
}

@keyframes cpos-mythic-breathe {
  0%, 100% { box-shadow: 0 0 26px -1px rgba(232, 121, 249, 0.78), 0 0 18px -2px rgba(56, 189, 248, 0.68); }
  50% { box-shadow: 0 0 40px 2px rgba(244, 114, 182, 0.96), 0 0 26px 1px rgba(56, 189, 248, 0.92); }
}

@keyframes cpos-holo-sweep {
  from { transform: translateX(-120%) rotate(15deg); opacity: 0.9; }
  to { transform: translateX(130%) rotate(15deg); opacity: 0; }
}

@keyframes cpos-shake-sm {
  0%, 100% { transform: translate3d(0, 0, 0); }
  20% { transform: translate3d(-4px, 2px, 0); }
  45% { transform: translate3d(4px, -2px, 0); }
  70% { transform: translate3d(-2px, 1px, 0); }
}

@keyframes cpos-shake-lg {
  0%, 100% { transform: translate3d(0, 0, 0); }
  15% { transform: translate3d(-6px, 3px, 0); }
  35% { transform: translate3d(6px, -3px, 0); }
  55% { transform: translate3d(-4px, -2px, 0); }
  75% { transform: translate3d(3px, 2px, 0); }
}

@keyframes cpos-veil-flash {
  0% { opacity: 0.92; }
  100% { opacity: 0; }
}

@media (prefers-reduced-motion: reduce) {
  .cpos-pack-btn,
  .cpos-pack-sunburst,
  .cpos-foil-sheen,
  .cpos-card-slot,
  .cpos-flip-scene,
  .cpos-shell {
    animation: none !important;
  }
}
</style>
