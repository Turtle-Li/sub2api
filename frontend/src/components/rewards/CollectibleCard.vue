<template>
  <!-- Unowned Slot: Pure CSS, ZERO image network requests -->
  <div
    v-if="!owned"
    class="group relative flex flex-col justify-between overflow-hidden rounded-2xl border-2 border-dashed p-3 text-center transition-all select-none"
    :class="[
      compact ? 'aspect-[3/4.25]' : 'aspect-[3/4.25] w-full max-w-[276px]',
      unownedBorderClass,
      clickable ? 'cursor-pointer hover:-translate-y-0.5' : 'cursor-default',
    ]"
    @click="emit('select')"
  >
    <div class="flex items-center justify-between text-[10px]">
      <span class="font-mono font-semibold opacity-75">{{ card.code }}</span>
      <span class="rounded-full px-1.5 py-0.5 text-[9px] font-bold uppercase tracking-wider" :class="rarityPillMutedClass">
        {{ rarityShort }}
      </span>
    </div>

    <div class="my-auto flex flex-col items-center justify-center gap-2 py-2">
      <div
        class="flex items-center justify-center rounded-full border border-current/25 bg-black/15 font-extrabold opacity-75 dark:bg-white/5"
        :class="compact ? 'h-10 w-10 text-base' : 'h-14 w-14 text-2xl'"
      >
        ?
      </div>
      <div class="px-1">
        <div class="truncate font-semibold text-gray-700 dark:text-slate-200" :class="compact ? 'text-[11px]' : 'text-xs'">
          {{ hideNameWhenUnowned ? t('rewards.cards.unownedMystery') : card.name }}
        </div>
      </div>
    </div>

    <div class="text-[9.5px] font-medium text-gray-400 dark:text-slate-500">
      {{ t('rewards.cards.unownedLabel') }}
    </div>
  </div>

  <!-- Owned Card: Standard / Holo / MYTHIC 1:1 Pixel-Aligned Frame-Break -->
  <div
    v-else
    ref="sceneRef"
    class="cc-scene relative select-none"
    :class="[
      compact ? 'cc-compact aspect-[3/4.25] w-full' : 'cc-full aspect-[3/4.25] w-full max-w-[276px]',
      isFlipped ? 'is-flipped' : '',
      highlight ? 'ring-2 ring-primary-500 ring-offset-2 ring-offset-white dark:ring-offset-dark-900 rounded-2xl' : '',
      clickable ? 'cursor-pointer' : '',
    ]"
    :data-mode="enablePopout ? popoutMode : 'none'"
    :style="tiltStyle"
    @pointermove="onPointerMove"
    @pointerleave="onPointerLeave"
    @click="onCardClick"
  >
    <div class="cc-rotator">
      <div class="cc-tilt">
        <!-- MYTHIC outer cosmic aura (detail view) -->
        <div v-if="enablePopout" class="cc-mythic-aura" />

        <!-- FRONT FACE -->
        <div class="cc-face cc-front">
          <div
            class="cc-card"
            :class="{ 'is-holo': isHolo || card.rarity === 'mythic' }"
            :data-rarity="card.rarity"
            :data-foil="foilType"
            :style="holoPointerStyle"
          >
            <div class="cc-shell">
              <div class="cc-inner">
                <div class="cc-art-wrap">
                  <div v-if="!artLoaded" class="cc-art-skeleton" aria-hidden="true" />
                  <img
                    class="cc-art-img"
                    :class="{ 'is-loaded': artLoaded }"
                    :src="artSrc"
                    :alt="card.name"
                    :loading="eager || !compact ? 'eager' : 'lazy'"
                    :fetchpriority="eager || !compact ? 'high' : 'auto'"
                    referrerpolicy="no-referrer"
                    decoding="async"
                    @load="artLoaded = true"
                    @error="onArtError"
                  />
                  <!-- Optical Holo Layers (Zero Extra Image Generation!) -->
                  <div v-if="isHolo || card.rarity === 'mythic'" class="cc-holo cc-holo-spec" />
                  <div v-if="isHolo || card.rarity === 'mythic'" class="cc-holo cc-holo-tex" />
                  <div v-if="isHolo || card.rarity === 'mythic'" class="cc-holo cc-holo-glare" />
                  <div class="cc-inner-corners" />

                  <!-- Top Badges (strictly aligned for non-popout; popout uses Z-lifted aligned badge) -->
                  <div v-if="!enablePopout" class="cc-top-badges">
                    <span class="cc-rarity-tag">{{ compact ? rarityShort : rarityFull }}</span>
                    <div class="flex items-center gap-1">
                      <span v-if="isNew" class="cc-new-tag">NEW</span>
                      <span v-if="isHolo" class="cc-holo-stamp">{{ compact ? '✦' : '✦ HOLO' }}</span>
                    </div>
                  </div>

                  <!-- Duplicate Count Pill -->
                  <span v-if="count > 1" class="cc-count-pill">×{{ count }}</span>
                </div>

                <!-- Nameplate -->
                <div class="cc-nameplate" :class="{ 'cc-nameplate-compact': compact }">
                  <div class="flex items-baseline justify-between gap-1.5">
                    <div class="cc-name">{{ card.name }}</div>
                    <span v-if="!compact" class="cc-code">{{ card.code }}{{ isHolo ? ' ✦' : '' }}</span>
                  </div>
                  <div v-if="!compact" class="mt-0.5 flex items-center justify-between text-[10px] text-slate-300/85">
                    <span class="truncate">{{ seriesLabel || card.series_key }}</span>
                    <span v-if="card.rarity === 'mythic'" class="font-bold text-cyan-300">✦ {{ t('rewards.cards.mythicFrameBreak') }}</span>
                    <span v-else-if="isHolo" class="font-bold text-amber-300">{{ t('rewards.cards.holoEdition') }}</span>
                    <span v-else>{{ t('rewards.cards.standardEdition') }}</span>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>

        <!-- MYTHIC 1:1 Pixel-Aligned Frame-Break Foreground (Detail View Only, Zero Clip Artifacts) -->
        <template v-if="enablePopout">
          <div class="cc-popout-layer">
            <img
              :src="popoutSrc"
              :alt="card.name"
              loading="eager"
              fetchpriority="high"
              referrerpolicy="no-referrer"
              decoding="async"
              @error="onPopoutError"
            />
          </div>
          <div class="cc-popout-badge">
            <span class="cc-rarity-tag cc-rarity-mythic">✦ {{ rarityFull }}</span>
            <span v-if="isNew" class="cc-new-tag ml-1">NEW</span>
          </div>
        </template>

        <!-- BACK FACE (Commemorative Archive Plaque, Detail View Flippable) -->
        <div v-if="!compact" class="cc-face cc-back">
          <div
            class="cc-card"
            :class="{ 'is-holo': isHolo || card.rarity === 'mythic' }"
            :data-rarity="card.rarity"
            :data-foil="foilType"
          >
            <div class="cc-shell">
              <div class="cc-back-inner">
                <div>
                  <div class="cc-back-emblem">{{ rarityEmblem }}</div>
                  <div class="text-center text-sm font-extrabold text-white">
                    {{ card.name }}{{ isHolo ? ' ✦' : '' }}
                  </div>
                  <div class="mt-0.5 text-center font-mono text-[10px] tracking-widest text-slate-400">
                    {{ card.code }} · {{ card.rarity.toUpperCase() }}
                  </div>

                  <div class="mt-3 space-y-1.5 rounded-xl border border-white/10 bg-white/5 p-2.5 text-[11px]">
                    <div class="flex justify-between gap-2">
                      <span class="text-slate-400">{{ t('rewards.cards.back.firstObtained') }}</span>
                      <span class="font-mono font-semibold text-slate-100">{{ formattedFirstObtained }}</span>
                    </div>
                    <div class="flex justify-between gap-2">
                      <span class="text-slate-400">{{ t('rewards.cards.back.source') }}</span>
                      <span class="font-semibold text-slate-100">{{ sourceLabel }}</span>
                    </div>
                    <div class="flex justify-between gap-2">
                      <span class="text-slate-400">{{ t('rewards.cards.back.ownedCount') }}</span>
                      <span class="font-semibold text-amber-300">×{{ count }}</span>
                    </div>
                  </div>
                </div>

                <div class="rounded-r-lg border-l-2 border-cyan-400/70 bg-white/[0.04] px-2.5 py-2 text-[11px] italic leading-relaxed text-slate-200">
                  「{{ card.lore }}」
                </div>

                <div class="text-center font-mono text-[9.5px] tracking-[0.14em] text-slate-400">
                  {{ isHolo ? '✦ SUB2 ARCHIVE · HOLOGRAPHIC ✦' : 'SUB2 ARCHIVE · COLLECTIBLE' }}
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { resolveCardAssetUrl, resolveLocalCardAssetUrl } from '@/utils/cardAssets'

export interface CardDisplayMeta {
  card_id: string
  series_key: string
  code: string
  name: string
  rarity: 'common' | 'rare' | 'epic' | 'legendary' | 'mythic' | string
  lore: string
  image_key: string
  image_version?: number
  has_popout?: boolean
  popout_mode?: 'none' | 'top' | 'right' | string
}

const props = withDefaults(
  defineProps<{
    card: CardDisplayMeta
    owned: boolean
    isHolo?: boolean
    count?: number
    isNew?: boolean
    firstObtainedAt?: string | null
    firstSource?: string | null
    seriesLabel?: string
    sourceHint?: string
    assetsBaseUrl?: string
    compact?: boolean
    eager?: boolean
    flippable?: boolean
    clickable?: boolean
    highlight?: boolean
  }>(),
  {
    isHolo: false,
    count: 0,
    isNew: false,
    firstObtainedAt: null,
    firstSource: null,
    seriesLabel: '',
    sourceHint: '',
    assetsBaseUrl: '',
    compact: false,
    eager: false,
    flippable: false,
    clickable: true,
    highlight: false,
  },
)

const emit = defineEmits<{
  (e: 'select'): void
}>()

const { t } = useI18n()

const sceneRef = ref<HTMLElement | null>(null)
const isFlipped = ref(false)
const artLoaded = ref(false)
const fallbackLocalArt = ref(false)
const fallbackLocalPopout = ref(false)
const rx = ref(0)
const ry = ref(0)
const px = ref(46)
const py = ref(36)
const shx = ref(-5)
const shy = ref(8)

const artSrc = computed(() => {
  const variant = props.compact ? '384' : '768'
  if (fallbackLocalArt.value) {
    return resolveLocalCardAssetUrl(props.card.image_key, variant)
  }
  return resolveCardAssetUrl(props.card.image_key, variant, {
    baseUrl: props.assetsBaseUrl,
    imageVersion: props.card.image_version,
  })
})

const popoutSrc = computed(() => {
  if (fallbackLocalPopout.value) {
    return resolveLocalCardAssetUrl(props.card.image_key, 'fg-768')
  }
  return resolveCardAssetUrl(props.card.image_key, 'fg-768', {
    baseUrl: props.assetsBaseUrl,
    imageVersion: props.card.image_version,
  })
})

watch([() => props.card.image_key, () => props.assetsBaseUrl, () => props.compact], () => {
  fallbackLocalArt.value = false
  fallbackLocalPopout.value = false
  artLoaded.value = false
})

function onArtError() {
  if (!fallbackLocalArt.value && props.assetsBaseUrl?.trim()) {
    fallbackLocalArt.value = true
    return
  }
  artLoaded.value = true
}

function onPopoutError() {
  if (!fallbackLocalPopout.value && props.assetsBaseUrl?.trim()) {
    fallbackLocalPopout.value = true
  }
}

const popoutMode = computed<'top' | 'right'>(() =>
  props.card.popout_mode === 'right' ? 'right' : 'top',
)

const enablePopout = computed(
  () => !props.compact && props.card.rarity === 'mythic' && Boolean(props.card.has_popout) && !isFlipped.value,
)

const foilType = computed(() => {
  switch (props.card.rarity) {
    case 'common':
      return 'silver'
    case 'rare':
      return 'silver'
    case 'epic':
      return 'cracked'
    case 'legendary':
      return 'gold'
    case 'mythic':
      return 'rainbow'
    default:
      return 'silver'
  }
})

const rarityShort = computed(() => {
  const map: Record<string, string> = {
    common: 'N',
    rare: 'R',
    epic: 'SR',
    legendary: 'SSR',
    mythic: 'MYTHIC',
  }
  return map[props.card.rarity] || props.card.rarity.toUpperCase()
})

const rarityFull = computed(() => {
  const key = `rewards.cards.rarity.${props.card.rarity}`
  return t(key)
})

const rarityEmblem = computed(() => {
  const map: Record<string, string> = {
    common: '◇',
    rare: '◈',
    epic: '✦',
    legendary: '♛',
    mythic: '✵',
  }
  return map[props.card.rarity] || '✦'
})

const hideNameWhenUnowned = computed(
  () => props.card.rarity === 'legendary' || props.card.rarity === 'mythic',
)

const unownedBorderClass = computed(() => {
  switch (props.card.rarity) {
    case 'mythic':
      return 'border-fuchsia-400/45 bg-gradient-to-b from-slate-900/90 to-indigo-950/90 text-fuchsia-200'
    case 'legendary':
      return 'border-amber-400/45 bg-gradient-to-b from-amber-50/70 to-amber-100/50 text-amber-800 dark:from-slate-900/85 dark:to-amber-950/40 dark:text-amber-200'
    case 'epic':
      return 'border-purple-300/60 bg-gray-100/80 text-purple-700 dark:border-purple-700/50 dark:bg-dark-900/75 dark:text-purple-300'
    case 'rare':
      return 'border-sky-300/60 bg-gray-100/80 text-sky-700 dark:border-sky-700/50 dark:bg-dark-900/75 dark:text-sky-300'
    default:
      return 'border-gray-300/80 bg-gray-100/70 text-gray-500 dark:border-dark-700 dark:bg-dark-900/60 dark:text-dark-400'
  }
})

const rarityPillMutedClass = computed(() => {
  switch (props.card.rarity) {
    case 'mythic':
      return 'bg-fuchsia-500/20 text-fuchsia-200'
    case 'legendary':
      return 'bg-amber-500/20 text-amber-700 dark:text-amber-300'
    case 'epic':
      return 'bg-purple-500/15 text-purple-700 dark:text-purple-300'
    case 'rare':
      return 'bg-sky-500/15 text-sky-700 dark:text-sky-300'
    default:
      return 'bg-gray-200/80 text-gray-600 dark:bg-dark-700 dark:text-dark-300'
  }
})

const formattedFirstObtained = computed(() => {
  if (!props.firstObtainedAt) return '--'
  const d = new Date(props.firstObtainedAt)
  if (Number.isNaN(d.getTime())) return props.firstObtainedAt
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
})

const sourceLabel = computed(() => {
  if (!props.firstSource) return '--'
  const key = `rewards.cards.sources.${props.firstSource}`
  const translated = t(key)
  return translated === key ? props.firstSource : translated
})

const tiltStyle = computed(() => ({
  '--rx': `${rx.value.toFixed(2)}deg`,
  '--ry': `${ry.value.toFixed(2)}deg`,
  '--shx': `${shx.value.toFixed(1)}px`,
  '--shy': `${shy.value.toFixed(1)}px`,
}))

const holoPointerStyle = computed(() => ({
  '--px': `${px.value.toFixed(1)}%`,
  '--py': `${py.value.toFixed(1)}%`,
}))

function onPointerMove(e: PointerEvent) {
  if (props.compact || !sceneRef.value) return
  const r = sceneRef.value.getBoundingClientRect()
  if (r.width <= 0 || r.height <= 0) return
  const nx = Math.max(-1, Math.min(1, ((e.clientX - r.left) / r.width) * 2 - 1))
  const ny = Math.max(-1, Math.min(1, ((e.clientY - r.top) / r.height) * 2 - 1))
  rx.value = -ny * 11
  ry.value = nx * 13
  px.value = 50 + nx * 38
  py.value = 50 + ny * 38
  shx.value = -nx * 9 - 3
  shy.value = 9 - ny * 7
}

function onPointerLeave() {
  rx.value = 0
  ry.value = 0
  px.value = 46
  py.value = 36
  shx.value = -5
  shy.value = 8
}

function onCardClick() {
  if (props.flippable && !props.compact) {
    isFlipped.value = !isFlipped.value
  }
  emit('select')
}
</script>

<style scoped>
.cc-scene {
  perspective: 1200px;
  overflow: visible;
}
.cc-rotator {
  width: 100%;
  height: 100%;
  position: relative;
  transform-style: preserve-3d;
  transition: transform 0.6s cubic-bezier(0.22, 1, 0.36, 1);
}
.cc-scene.is-flipped .cc-rotator {
  transform: rotateY(180deg);
}
.cc-tilt {
  width: 100%;
  height: 100%;
  position: relative;
  transform-style: preserve-3d;
  transform: rotateX(var(--rx, 0deg)) rotateY(var(--ry, 0deg));
  transition: transform 0.14s ease-out;
}
.cc-face {
  position: absolute;
  inset: 0;
  border-radius: 15px;
  backface-visibility: hidden;
  -webkit-backface-visibility: hidden;
  overflow: hidden;
}
.cc-compact .cc-face {
  border-radius: 12px;
}
.cc-back {
  transform: rotateY(180deg);
}

/* Rarity Palettes */
.cc-card {
  --frame-a: #cbd5e1;
  --frame-b: #64748b;
  --frame-c: #f1f5f9;
  --glow: rgba(148, 163, 184, 0.32);
  --badge-bg: linear-gradient(135deg, #64748b, #475569);
  width: 100%;
  height: 100%;
}
.cc-card[data-rarity='rare'] {
  --frame-a: #38bdf8;
  --frame-b: #1d4ed8;
  --frame-c: #bae6fd;
  --glow: rgba(56, 189, 248, 0.44);
  --badge-bg: linear-gradient(135deg, #0284c7, #2563eb);
}
.cc-card[data-rarity='epic'] {
  --frame-a: #d8b4fe;
  --frame-b: #7e22ce;
  --frame-c: #f0abfc;
  --glow: rgba(192, 132, 252, 0.52);
  --badge-bg: linear-gradient(135deg, #9333ea, #6d28d9);
}
.cc-card[data-rarity='legendary'] {
  --frame-a: #fde68a;
  --frame-b: #d97706;
  --frame-c: #fffbeb;
  --glow: rgba(245, 158, 11, 0.56);
  --badge-bg: linear-gradient(135deg, #f59e0b, #b45309);
}
.cc-card[data-rarity='mythic'] {
  --frame-a: #22d3ee;
  --frame-b: #c084fc;
  --frame-c: #fbbf24;
  --glow: rgba(168, 85, 247, 0.65);
  --badge-bg: linear-gradient(135deg, #06b6d4, #9333ea 52%, #f59e0b);
}

.cc-shell {
  position: relative;
  width: 100%;
  height: 100%;
  padding: 6px;
  border-radius: inherit;
  background: linear-gradient(145deg, var(--frame-a), var(--frame-b) 55%, var(--frame-c));
  box-shadow: 0 10px 24px rgba(0, 0, 0, 0.28), inset 0 1px 1px rgba(255, 255, 255, 0.45);
  overflow: hidden;
}
.cc-compact .cc-shell {
  padding: 4px;
}

/* Animated Spinning Metallic Border for Holo & Mythic */
.cc-card.is-holo .cc-shell {
  box-shadow: 0 12px 28px rgba(0, 0, 0, 0.36), 0 0 20px var(--glow), inset 0 1px 2px rgba(255, 255, 255, 0.85);
}
.cc-card.is-holo .cc-shell::before {
  content: '';
  position: absolute;
  inset: -55%;
  z-index: 0;
  background: conic-gradient(from 0deg, var(--frame-a), #fff, var(--frame-b), #22d3ee, #f472b6, #fde047, var(--frame-c), var(--frame-a));
  animation: ccBorderSpin 5.2s linear infinite;
}
.cc-card.is-holo[data-foil='silver'] .cc-shell::before {
  background: conic-gradient(from 0deg, #94a3b8, #fff, #cbd5e1, #e0f2fe, #64748b, #f8fafc, #94a3b8);
}
.cc-card.is-holo[data-foil='gold'] .cc-shell::before {
  background: conic-gradient(from 0deg, #b45309, #fef08a, #f59e0b, #fff, #d97706, #fde68a, #b45309);
}
@keyframes ccBorderSpin {
  to {
    transform: rotate(360deg);
  }
}

.cc-inner {
  position: relative;
  z-index: 1;
  width: 100%;
  height: 100%;
  border-radius: 10px;
  background: #090d1a;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  box-shadow: inset 0 0 0 1px rgba(255, 255, 255, 0.25);
}
.cc-compact .cc-inner {
  border-radius: 8px;
}

.cc-art-wrap {
  position: relative;
  flex: 1 1 auto;
  min-height: 0;
  overflow: hidden;
  background: #070b15;
}
.cc-art-skeleton {
  position: absolute;
  inset: 0;
  z-index: 1;
  background: linear-gradient(
    110deg,
    rgba(30, 41, 59, 0.72) 25%,
    rgba(71, 85, 105, 0.55) 45%,
    rgba(30, 41, 59, 0.72) 65%
  );
  background-size: 220% 100%;
  animation: cc-shimmer 1.3s ease-in-out infinite;
}
.cc-art-img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
  opacity: 0;
  transition: opacity 0.2s ease-out;
}
.cc-art-img.is-loaded {
  opacity: 1;
}
@keyframes cc-shimmer {
  0% {
    background-position: 200% 0;
  }
  100% {
    background-position: -200% 0;
  }
}

/* Optical Holo Layers inside .cc-art-wrap (never blurs bottom nameplate!) */
.cc-holo {
  position: absolute;
  inset: 0;
  pointer-events: none;
}
.cc-holo-spec {
  z-index: 2;
  mix-blend-mode: color-dodge;
  opacity: 0.42;
  background: linear-gradient(
    118deg,
    transparent 16%,
    rgba(34, 211, 238, 0.55) 28%,
    rgba(168, 85, 247, 0.52) 38%,
    rgba(244, 114, 182, 0.5) 46%,
    rgba(251, 191, 36, 0.54) 56%,
    transparent 76%
  );
  background-size: 260% 260%;
  background-position: var(--px, 46%) var(--py, 36%);
}
.cc-card[data-foil='silver'] .cc-holo-spec {
  opacity: 0.3;
  background: linear-gradient(122deg, transparent 22%, rgba(186, 230, 253, 0.45) 38%, rgba(255, 255, 255, 0.6) 48%, transparent 72%);
}
.cc-card[data-foil='gold'] .cc-holo-spec {
  mix-blend-mode: hard-light;
  opacity: 0.38;
  background: linear-gradient(116deg, transparent 18%, rgba(245, 158, 11, 0.48) 35%, rgba(254, 240, 138, 0.6) 48%, rgba(217, 119, 6, 0.42) 60%, transparent 76%);
}
.cc-holo-tex {
  z-index: 3;
  mix-blend-mode: overlay;
  opacity: 0.54;
  background-image:
    repeating-linear-gradient(-45deg, rgba(255, 255, 255, 0.2) 0 1px, rgba(0, 0, 0, 0.06) 1px 2px, transparent 2px 5px),
    url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='110' height='110' viewBox='0 0 110 110'%3E%3Cg fill='%23ffffff'%3E%3Cpath d='M18 12l1.4 4.2L23.6 17.6l-4.2 1.4L18 23.2l-1.4-4.2-4.2-1.4 4.2-1.4z' opacity='.95'/%3E%3Cpath d='M86 24l1.2 3.4 3.4 1.2-3.4 1.2L86 33.2l-1.2-3.4-3.4-1.2 3.4-1.2z' opacity='.85'/%3E%3Cpath d='M26 78l1.6 4.8 4.8 1.6-4.8 1.6-1.6 4.8-1.6-4.8-4.8-1.6 4.8-1.6z' opacity='.92'/%3E%3C/g%3E%3C/svg%3E");
  background-size: auto, 110px 110px;
}
.cc-card[data-foil='cracked'] .cc-holo-tex {
  opacity: 0.72;
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='120' height='120' viewBox='0 0 120 120'%3E%3Cg stroke='%23ffffff' stroke-width='0.9' stroke-opacity='0.65'%3E%3Cpolygon points='0,0 44,12 22,52 0,38' fill='%23ffffff' fill-opacity='0.18'/%3E%3Cpolygon points='44,12 88,0 96,42 54,48 22,52' fill='%2338bdf8' fill-opacity='0.22'/%3E%3Cpolygon points='88,0 120,24 120,66 96,42' fill='%23f472b6' fill-opacity='0.24'/%3E%3Cpolygon points='0,38 22,52 38,94 0,88' fill='%23fde047' fill-opacity='0.2'/%3E%3Cpolygon points='22,52 54,48 76,84 38,94' fill='%23ffffff' fill-opacity='0.16'/%3E%3Cpolygon points='54,48 96,42 120,66 102,108 76,84' fill='%23a855f7' fill-opacity='0.26'/%3E%3C/g%3E%3C/svg%3E");
  background-size: 112px 112px;
}
.cc-holo-glare {
  z-index: 4;
  mix-blend-mode: soft-light;
  opacity: 0.84;
  background: linear-gradient(118deg, transparent 36%, rgba(255, 255, 255, 0.2) 45%, rgba(255, 255, 255, 0.78) 50%, rgba(255, 255, 255, 0.2) 55%, transparent 64%);
  background-size: 260% 260%;
  background-position: var(--px, 46%) var(--py, 36%);
}
.cc-compact .cc-holo-spec {
  opacity: 0.3;
}
.cc-compact .cc-holo-tex {
  opacity: 0.4;
}

.cc-inner-corners {
  position: absolute;
  inset: 6px;
  z-index: 5;
  border-radius: 6px;
  border: 1px solid rgba(255, 255, 255, 0.22);
  pointer-events: none;
}
.cc-compact .cc-inner-corners {
  inset: 3px;
}

.cc-top-badges {
  position: absolute;
  top: 8px;
  left: 8px;
  right: 8px;
  z-index: 6;
  display: flex;
  align-items: center;
  justify-content: space-between;
  pointer-events: none;
}
.cc-compact .cc-top-badges {
  top: 5px;
  left: 5px;
  right: 5px;
}
.cc-rarity-tag {
  padding: 2.5px 7.5px;
  border-radius: 999px;
  font-size: 9.5px;
  font-weight: 800;
  letter-spacing: 0.06em;
  color: #fff;
  background: var(--badge-bg);
  border: 1px solid rgba(255, 255, 255, 0.35);
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.45);
}
.cc-compact .cc-rarity-tag {
  padding: 1.5px 5.5px;
  font-size: 8.5px;
}
.cc-rarity-mythic {
  background: linear-gradient(120deg, #06b6d4, #9333ea 52%, #f59e0b);
}
.cc-holo-stamp {
  padding: 2px 6px;
  border-radius: 999px;
  font-size: 8.5px;
  font-weight: 800;
  color: #fff;
  background: rgba(15, 23, 42, 0.78);
  border: 1px solid rgba(255, 255, 255, 0.55);
}
.cc-new-tag {
  padding: 2px 5.5px;
  border-radius: 999px;
  font-size: 8.5px;
  font-weight: 900;
  color: #052e16;
  background: #4ade80;
  box-shadow: 0 0 10px rgba(74, 222, 128, 0.75);
}
.cc-count-pill {
  position: absolute;
  right: 7px;
  bottom: 7px;
  z-index: 6;
  border-radius: 999px;
  background: rgba(15, 23, 42, 0.82);
  border: 1px solid rgba(255, 255, 255, 0.28);
  padding: 1.5px 6px;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 10px;
  font-weight: 700;
  color: #fde68a;
}

.cc-nameplate {
  position: relative;
  z-index: 6;
  height: 54px;
  padding: 8px 10px;
  background: linear-gradient(180deg, rgba(10, 15, 32, 0.9), rgba(6, 9, 22, 0.99));
  border-top: 1px solid rgba(255, 255, 255, 0.16);
  color: #f8fafc;
}
.cc-nameplate-compact {
  height: auto;
  padding: 5px 7px 6px;
}
.cc-name {
  font-size: 12.5px;
  font-weight: 800;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.cc-compact .cc-name {
  font-size: 10.5px;
}
.cc-card.is-holo[data-rarity='legendary'] .cc-name {
  background: linear-gradient(90deg, #fffbeb, #fde047, #f59e0b);
  -webkit-background-clip: text;
  background-clip: text;
  color: transparent;
}
.cc-card[data-rarity='mythic'] .cc-name {
  background: linear-gradient(90deg, #e0f2fe, #f0abfc, #fde68a, #67e8f9);
  -webkit-background-clip: text;
  background-clip: text;
  color: transparent;
}
.cc-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 9.5px;
  color: #94a3b8;
  flex-shrink: 0;
}

/* ================== MYTHIC 1:1 Pixel-Aligned Frame-Break ================== */
.cc-mythic-aura {
  position: absolute;
  inset: -12px;
  border-radius: 24px;
  background: conic-gradient(from 0deg, rgba(34, 211, 238, 0.5), rgba(168, 85, 247, 0.6), rgba(244, 114, 182, 0.5), rgba(251, 191, 36, 0.56), rgba(34, 211, 238, 0.5));
  filter: blur(20px);
  opacity: 0.58;
  transform: translateZ(-16px);
  pointer-events: none;
}
.cc-popout-layer {
  position: absolute;
  z-index: 20;
  pointer-events: none;
  transform-style: preserve-3d;
}
.cc-popout-layer img {
  display: block;
  filter: drop-shadow(var(--shx, -5px) var(--shy, 8px) 10px rgba(2, 6, 23, 0.85))
    drop-shadow(0 0 12px rgba(168, 85, 247, 0.34));
}
.cc-popout-badge {
  position: absolute;
  top: 14px;
  left: 14px;
  z-index: 32;
  transform: translateZ(18px);
  pointer-events: none;
}

/* Mode A: Right Frame-Break (e.g. Astral Turtle) */
.cc-scene[data-mode='right'] .cc-art-img {
  object-position: left center;
}
.cc-scene[data-mode='right'] .cc-popout-layer {
  top: 6px;
  left: 6px;
  height: calc(100% - 66px);
  aspect-ratio: 1 / 1;
  width: auto;
  transform-origin: 42% 52%;
  transform: translateZ(16px);
}
.cc-scene[data-mode='right'] .cc-popout-layer img {
  width: 100%;
  height: 100%;
  object-fit: contain;
  -webkit-mask-image: linear-gradient(to right, transparent 0%, transparent 32%, #000 54%, #000 100%);
  mask-image: linear-gradient(to right, transparent 0%, transparent 32%, #000 54%, #000 100%);
}

/* Mode B: Top Frame-Break (e.g. Deities / World Tree) */
.cc-scene[data-mode='top'] .cc-art-img {
  width: 100%;
  height: calc(100% + 26px);
  margin-top: -26px;
  object-fit: cover;
  object-position: center top;
}
.cc-scene[data-mode='top'] .cc-popout-layer {
  top: -20px;
  left: 6px;
  right: 6px;
  height: calc(100% - 40px);
  transform-origin: 50% 60%;
  transform: translateZ(16px);
}
.cc-scene[data-mode='top'] .cc-popout-layer img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center top;
  -webkit-mask-image: linear-gradient(to bottom, #000 0%, #000 46%, rgba(0, 0, 0, 0.4) 64%, transparent 78%);
  mask-image: linear-gradient(to bottom, #000 0%, #000 46%, rgba(0, 0, 0, 0.4) 64%, transparent 78%);
}

/* Back Face */
.cc-back-inner {
  position: relative;
  z-index: 1;
  width: 100%;
  height: 100%;
  border-radius: 10px;
  padding: 16px 14px;
  background: radial-gradient(circle at 50% 25%, rgba(56, 189, 248, 0.2), transparent 55%),
    linear-gradient(160deg, #0f172a 0%, #111827 55%, #070b15 100%);
  display: flex;
  flex-direction: column;
  justify-content: space-between;
}
.cc-back-emblem {
  width: 50px;
  height: 50px;
  margin: 4px auto 8px;
  border-radius: 50%;
  border: 1.5px solid rgba(255, 255, 255, 0.35);
  display: grid;
  place-items: center;
  font-size: 20px;
  color: #fde68a;
  background: radial-gradient(circle, rgba(255, 255, 255, 0.14), rgba(255, 255, 255, 0.02));
  box-shadow: 0 0 18px var(--glow);
}

@media (prefers-reduced-motion: reduce) {
  .cc-card.is-holo .cc-shell::before {
    animation: none;
  }
}
</style>
