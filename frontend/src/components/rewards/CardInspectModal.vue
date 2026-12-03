<template>
  <Teleport to="body">
    <div
      v-if="card"
      class="cim-backdrop fixed inset-0 z-[70] flex items-center justify-center bg-slate-950/82 p-4 backdrop-blur-md"
      :class="`cim-rarity-${card.rarity}`"
      role="dialog"
      aria-modal="true"
      data-test="card-inspect-modal"
      @click.self="emit('close')"
    >
      <div
        ref="shellRef"
        class="cim-shell relative w-full max-w-[780px] overflow-visible rounded-3xl text-white"
        :class="[
          isIntroActive && 'is-intro',
          hasCinematicIntro && 'has-cinematic',
          `is-stage-${cutsceneStage}`,
        ]"
        @click="handleStageTap"
      >
        <!-- Panel Chrome Surface (Hidden While Character Awakens In Open Air; Unfolds Like A Scroll Once Card Locks In!) -->
        <div
          class="cim-panel-surface pointer-events-none absolute inset-0 rounded-3xl border border-white/12 bg-gradient-to-br from-[#121728] via-[#0d1220] to-[#080b14] shadow-2xl"
          aria-hidden="true"
        >
          <!-- Ambient Radial Aura behind Card Stage -->
          <div class="cim-ambient-glow" aria-hidden="true" />
        </div>

        <!-- Top Controls Bar -->
        <div class="cim-topbar relative z-20 flex items-center justify-between gap-2 px-5 pt-4">
          <div class="flex items-center gap-2">
            <span class="cim-rarity-pill">
              {{ t(`rewards.cards.rarity.${card.rarity}`) }}
            </span>
            <span class="font-mono text-[11px] text-slate-400">
              {{ card.code }}
            </span>
            <span
              v-if="owned?.is_holo"
              class="rounded-full border border-amber-400/35 bg-amber-400/12 px-2 py-0.5 text-[10px] font-bold text-amber-200"
            >
              ✦ {{ t('rewards.cards.holoEdition') }}
            </span>
          </div>

          <div class="flex items-center gap-2">
            <button
              v-if="hasCinematicIntro && !isIntroActive && !videoCutsceneOpen"
              type="button"
              data-test="card-inspect-replay-btn"
              class="inline-flex items-center gap-1 rounded-full border border-white/15 bg-white/8 px-2.5 py-1 text-[11px] font-medium text-amber-200 transition-colors hover:bg-white/15"
              @click.stop="playIntro"
            >
              <svg class="h-3 w-3" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M13 8a5 5 0 1 1-1.46-3.54L13 6M13 2.5V6H9.5" />
              </svg>
              <span>{{ t('rewards.cards.replayEntrance') }}</span>
            </button>

            <span
              v-if="isIntroActive"
              class="rounded-full bg-white/10 px-2.5 py-1 text-[10.5px] text-slate-300"
            >
              {{ t('rewards.cards.skipEntrance') }}
            </span>

            <button
              type="button"
              data-test="card-inspect-close-btn"
              class="inline-flex h-7 w-7 items-center justify-center rounded-full bg-white/10 text-xs font-semibold text-slate-200 transition-colors hover:bg-white/20"
              :aria-label="t('rewards.cards.closeModal')"
              @click.stop="emit('close')"
            >
              ✕
            </button>
          </div>
        </div>

        <!-- Dedicated Borderless Floating -> Spatial Map-Into-Card Mythic Cutscene -->
        <MythicCutsceneOverlay
          :open="videoCutsceneOpen"
          :card="card"
          :assets-base-url="assetsBaseUrl"
          :run-key="introRunKey"
          :get-target-rect="getDestinationCardRect"
          :get-stage-rect="getInspectStageRect"
          @mapping-start="handleVideoMappingStart"
          @unfold-start="handleVideoUnfoldStart"
          @fusion-start="handleVideoFusionStart"
          @done="handleVideoCutsceneDone"
          @error="handleVideoCutsceneError"
        />

        <!-- Theater Stage Body -->
        <div class="relative z-10 grid items-center gap-6 px-6 pb-6 pt-5 md:grid-cols-12 md:gap-8 md:px-8 md:pb-8">
          <!-- Left: 3D Popout Card Showcase Stage + Mythic/Legendary EntranceFX -->
          <div class="cim-card-stage relative flex flex-col items-center justify-center py-4 md:col-span-6">
            <!-- Rotating Celestial Magic Sigil Ring (Mythic & Legendary) -->
            <svg
              v-if="hasCinematicIntro"
              class="cim-sigil-ring"
              :class="isIntroActive ? 'is-bursting' : 'is-orbiting'"
              viewBox="0 0 320 320"
              fill="none"
              aria-hidden="true"
            >
              <circle cx="160" cy="160" r="144" stroke="currentColor" stroke-width="1" stroke-dasharray="4 6" opacity="0.45" />
              <circle cx="160" cy="160" r="122" stroke="currentColor" stroke-width="1.2" opacity="0.35" />
              <polygon
                points="160,18 192,128 302,160 192,192 160,302 128,192 18,160 128,128"
                stroke="currentColor"
                stroke-width="0.9"
                opacity="0.28"
              />
              <polygon
                points="160,44 260,102 260,218 160,276 60,218 60,102"
                stroke="currentColor"
                stroke-width="0.8"
                stroke-dasharray="3 5"
                opacity="0.3"
              />
            </svg>

            <!-- Burst Star Particles (Animated during Mythic/Legendary Intro) -->
            <div v-if="hasCinematicIntro && isIntroActive" class="cim-particles" aria-hidden="true">
              <span
                v-for="idx in 12"
                :key="`${introRunKey}-p-${idx}`"
                class="cim-particle"
                :style="{ '--angle': `${idx * 30}deg`, '--delay': `${(idx % 4) * 35}ms` }"
              />
            </div>

            <!-- Prismatic Slash Flash Overlay -->
            <div
              v-if="hasCinematicIntro && isIntroActive"
              :key="`slash-${introRunKey}`"
              class="cim-prism-slash"
              aria-hidden="true"
            />

            <!-- 3D Interactive Card (Materializes To Catch The Descending Character, Then Panel Unfolds Mid-Flight!) -->
            <div
              ref="cardTargetRef"
              :key="`card-${card.card_id}`"
              class="cim-card-entry"
              :class="[
                isIntroActive ? `entry-${card.rarity}` : 'entry-settled',
                cutsceneStage === 'awakening' && 'is-awaiting-projection',
                (cutsceneStage === 'mapping' || cutsceneStage === 'unfolding') && 'is-receiving-projection',
                cardJustMapped && 'is-mapped-lock',
              ]"
            >
              <CollectibleCard
                :card="card"
                :owned="true"
                :is-holo="Boolean(owned?.is_holo)"
                :count="owned?.count || 1"
                :first-obtained-at="owned?.first_obtained_at"
                :first-source="owned?.first_source"
                :series-label="seriesLabel"
                :assets-base-url="assetsBaseUrl"
                :compact="false"
                :flippable="true"
              />
            </div>

            <p class="mt-3 text-center text-[11px] text-slate-400">
              {{ t('rewards.cards.tapToFlip') }}
            </p>
          </div>

          <!-- Right: Collector Dossier & Actions (Smoothly reveals after entrance flourish) -->
          <div class="cim-dossier flex flex-col justify-between gap-4 md:col-span-6">
            <div>
              <div class="text-xs font-medium text-amber-200/80">
                {{ seriesLabel }}
              </div>
              <h3 class="mt-1 text-2xl font-bold tracking-tight text-white">
                {{ card.name }}
              </h3>

              <!-- Lore Plaque -->
              <blockquote class="mt-4 rounded-2xl border border-white/10 bg-white/[0.04] px-4 py-3 text-xs leading-relaxed text-slate-200">
                「{{ card.lore }}」
              </blockquote>

              <!-- Collector Metadata Grid -->
              <dl class="mt-4 grid grid-cols-3 gap-2 text-center">
                <div class="rounded-xl border border-white/8 bg-white/[0.03] px-2.5 py-2">
                  <dt class="text-[10px] text-slate-400">{{ t('rewards.cards.back.ownedCount') }}</dt>
                  <dd class="mt-0.5 font-mono text-sm font-bold text-amber-300">×{{ owned?.count || 1 }}</dd>
                </div>
                <div class="rounded-xl border border-white/8 bg-white/[0.03] px-2.5 py-2">
                  <dt class="text-[10px] text-slate-400">{{ t('rewards.cards.back.source') }}</dt>
                  <dd class="mt-0.5 truncate text-xs font-semibold text-slate-100">{{ sourceLabel }}</dd>
                </div>
                <div class="rounded-xl border border-white/8 bg-white/[0.03] px-2.5 py-2">
                  <dt class="text-[10px] text-slate-400">{{ t('rewards.cards.back.firstObtained') }}</dt>
                  <dd class="mt-0.5 font-mono text-xs font-semibold text-slate-100">{{ formattedFirstObtained }}</dd>
                </div>
              </dl>
            </div>

            <!-- Action Controls -->
            <div class="flex flex-col gap-2.5 pt-2">
              <button
                v-if="owned && !owned.is_holo"
                type="button"
                data-test="cards-upgrade-holo-btn"
                class="w-full rounded-xl bg-gradient-to-r from-amber-500 via-orange-500 to-rose-500 px-4 py-2.5 text-xs font-bold text-white shadow-md transition-all hover:brightness-110 disabled:cursor-not-allowed disabled:opacity-45"
                :disabled="busy || walletShards < holoUpgradeCost"
                @click.stop="emit('upgrade-holo', card.card_id)"
              >
                ✦ {{ t('rewards.cards.upgradeHoloBtn', { shards: holoUpgradeCost }) }}
              </button>
              <div
                v-else
                class="flex w-full items-center justify-center rounded-xl border border-amber-400/35 bg-amber-500/12 px-4 py-2.5 text-xs font-bold text-amber-200"
              >
                ✦ {{ t('rewards.cards.alreadyHoloLabel') }}
              </div>

              <button
                type="button"
                class="w-full rounded-xl border border-white/15 bg-white/8 px-4 py-2.5 text-xs font-semibold text-white transition-colors hover:bg-white/16 disabled:opacity-45"
                :disabled="busy"
                @click.stop="emit('toggle-showcase', card.card_id)"
              >
                {{
                  inShowcase
                    ? t('rewards.cards.removeFromShowcase')
                    : t('rewards.cards.addToShowcase')
                }}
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
import CollectibleCard from './CollectibleCard.vue'
import MythicCutsceneOverlay from './MythicCutsceneOverlay.vue'
import { hasCardIntroVideo, resolveCardAssetUrl } from '@/utils/cardAssets'
import type { CardCatalogItem, OwnedCard } from '@/types/rewards'

const props = withDefaults(
  defineProps<{
    card: CardCatalogItem | null
    owned: OwnedCard | null
    seriesLabel?: string
    assetsBaseUrl?: string
    walletShards?: number
    holoUpgradeCost?: number
    inShowcase?: boolean
    busy?: boolean
  }>(),
  {
    seriesLabel: '',
    assetsBaseUrl: '',
    walletShards: 0,
    holoUpgradeCost: 0,
    inShowcase: false,
    busy: false,
  },
)

const emit = defineEmits<{
  close: []
  'upgrade-holo': [cardId: string]
  'toggle-showcase': [cardId: string]
}>()

const { t } = useI18n()

const shellRef = ref<HTMLElement | null>(null)
const cardTargetRef = ref<HTMLElement | null>(null)
const isIntroActive = ref(false)
const videoCutsceneOpen = ref(false)
// 3-Act Mythic Progression:
// 'awakening' -> panel completely invisible; transparent character materializes in open air above dimmed album
// 'mapping'   -> character glides into physical card slot while ONLY the card itself materializes to catch her
// 'unfolding' -> card locked in; detail panel & dossier unfold gracefully from behind the card like a scroll
// 'settled'   -> normal interactive 3D inspect state
const cutsceneStage = ref<'settled' | 'awakening' | 'mapping' | 'unfolding'>('settled')
const cardJustMapped = ref(false)
const introRunKey = ref(0)
let introTimer: number | null = null
let mappedFlashTimer: number | null = null

const hasVideoIntro = computed(() => hasCardIntroVideo(props.card?.image_key))

const hasCinematicIntro = computed(
  () => props.card?.rarity === 'mythic' || props.card?.rarity === 'legendary' || hasVideoIntro.value,
)

function getInspectStageRect(): DOMRect | null {
  return shellRef.value ? shellRef.value.getBoundingClientRect() : null
}

function getDestinationCardRect(): DOMRect | null {
  const el = cardTargetRef.value
  if (!el) return null
  // Measure the EXACT `.cc-art-wrap` box (excluding card metallic frame & bottom nameplate) for 1:1 cover alignment!
  const artWrap = (el.querySelector('.cc-art-wrap') as HTMLElement | null)
    || (el.querySelector('.cc-card') as HTMLElement | null)
    || el
  return artWrap.getBoundingClientRect()
}

const formattedFirstObtained = computed(() => {
  const iso = props.owned?.first_obtained_at
  if (!iso) return '--'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
})

const sourceLabel = computed(() => {
  const src = props.owned?.first_source
  if (!src) return '--'
  const key = `rewards.cards.sources.${src}`
  const translated = t(key)
  return translated === key ? src : translated
})

function clearIntroTimer() {
  if (introTimer !== null) {
    window.clearTimeout(introTimer)
    introTimer = null
  }
  if (mappedFlashTimer !== null) {
    window.clearTimeout(mappedFlashTimer)
    mappedFlashTimer = null
  }
}

function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return true
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

function playCssFallbackIntro() {
  clearIntroTimer()
  if (!props.card || !hasCinematicIntro.value || prefersReducedMotion()) {
    isIntroActive.value = false
    return
  }
  introRunKey.value += 1
  isIntroActive.value = true
  const duration = props.card.rarity === 'mythic' ? 1120 : 820
  introTimer = window.setTimeout(() => {
    isIntroActive.value = false
    introTimer = null
  }, duration)
}

/** Pre-decode 768px main & popout textures during the 4s cutscene so the first-ever fusion into static card has zero decode jank! */
function predecodeDetailCardArt() {
  if (typeof window === 'undefined' || !props.card) return
  const opts = { baseUrl: props.assetsBaseUrl, imageVersion: props.card.image_version }
  const urls = [resolveCardAssetUrl(props.card.image_key, '768', opts)]
  if (props.card.has_popout || props.card.rarity === 'mythic') {
    urls.push(resolveCardAssetUrl(props.card.image_key, 'fg-768', opts))
  }
  for (const url of urls) {
    const img = new window.Image()
    img.referrerPolicy = 'no-referrer'
    img.src = url
    if (typeof img.decode === 'function') {
      void img.decode().catch(() => {})
    }
  }
}

function playIntro() {
  clearIntroTimer()
  cardJustMapped.value = false
  predecodeDetailCardArt()
  if (!props.card || !hasCinematicIntro.value || prefersReducedMotion()) {
    isIntroActive.value = false
    videoCutsceneOpen.value = false
    cutsceneStage.value = 'settled'
    return
  }
  if (hasVideoIntro.value) {
    introRunKey.value += 1
    isIntroActive.value = false
    cutsceneStage.value = 'awakening'
    videoCutsceneOpen.value = true
    return
  }
  cutsceneStage.value = 'settled'
  playCssFallbackIntro()
}

function handleVideoMappingStart() {
  cutsceneStage.value = 'mapping'
}

function handleVideoUnfoldStart() {
  // Overlapping Action: begin unfolding the dossier panel while the character is STILL gliding smoothly into the card!
  if (cutsceneStage.value === 'mapping') {
    cutsceneStage.value = 'unfolding'
  }
}

function handleVideoFusionStart() {
  // Trigger the gentle luminous settle breathe on the card right as the star-core wash sweeps across it!
  cardJustMapped.value = true
  if (mappedFlashTimer !== null) {
    window.clearTimeout(mappedFlashTimer)
    mappedFlashTimer = null
  }
  mappedFlashTimer = window.setTimeout(() => {
    cardJustMapped.value = false
    mappedFlashTimer = null
  }, 820)
}

function handleVideoCutsceneDone() {
  videoCutsceneOpen.value = false
  isIntroActive.value = false
  cutsceneStage.value = 'settled'
}

function handleVideoCutsceneError() {
  videoCutsceneOpen.value = false
  cutsceneStage.value = 'settled'
  // Gracefully degrade to built-in sigil flourish if cutscene video cannot load
  playCssFallbackIntro()
}

function handleStageTap() {
  if (isIntroActive.value) {
    clearIntroTimer()
    isIntroActive.value = false
  }
}

watch(
  () => props.card?.card_id,
  (id) => {
    if (!id) {
      clearIntroTimer()
      isIntroActive.value = false
      videoCutsceneOpen.value = false
      cutsceneStage.value = 'settled'
      cardJustMapped.value = false
      return
    }
    playIntro()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  clearIntroTimer()
})
</script>

<style scoped>
/* Gentle backdrop fade-in so opening a Mythic card never snaps abruptly */
.cim-backdrop {
  animation: cim-backdrop-in 0.72s cubic-bezier(0.32, 0, 0.2, 1) both;
}
@keyframes cim-backdrop-in {
  from { opacity: 0; }
  to { opacity: 1; }
}

.cim-shell {
  --cim-accent: #94a3b8;
  --cim-glow: rgba(148, 163, 184, 0.16);
}

/* ==================== 3-ACT OVERLAPPING MYTHIC REVEAL PROGRESSION ==================== */
.cim-panel-surface {
  transition:
    opacity 0.86s cubic-bezier(0.25, 0.1, 0.25, 1),
    clip-path 0.92s cubic-bezier(0.25, 0.1, 0.25, 1);
  clip-path: inset(0 0 0 0 round 24px);
}
.cim-topbar,
.cim-dossier,
.cim-card-stage > p,
.cim-sigil-ring {
  transition: opacity 0.78s cubic-bezier(0.25, 0.1, 0.25, 1), transform 0.84s cubic-bezier(0.25, 0.1, 0.25, 1);
}

/* Act 1 (awakening) & start of Act 2 (mapping): ZERO dark modal box chrome! */
.cim-shell.is-stage-awakening .cim-panel-surface,
.cim-shell.is-stage-mapping .cim-panel-surface {
  opacity: 0;
  clip-path: inset(0 54% 0 0 round 24px);
}
.cim-shell.is-stage-awakening .cim-topbar,
.cim-shell.is-stage-mapping .cim-topbar,
.cim-shell.is-stage-awakening .cim-dossier,
.cim-shell.is-stage-mapping .cim-dossier,
.cim-shell.is-stage-awakening .cim-card-stage > p,
.cim-shell.is-stage-mapping .cim-card-stage > p,
.cim-shell.is-stage-awakening .cim-sigil-ring,
.cim-shell.is-stage-mapping .cim-sigil-ring {
  opacity: 0;
  pointer-events: none;
}
.cim-shell.is-stage-awakening .cim-dossier,
.cim-shell.is-stage-mapping .cim-dossier {
  transform: translateX(-16px);
}

/* Mid-flight overlapping unfold -> settled: dark panel & dossier glide open WHILE figure is still arriving! */
.cim-shell.is-stage-unfolding .cim-panel-surface,
.cim-shell.is-stage-settled .cim-panel-surface {
  opacity: 1;
  clip-path: inset(0 0 0 0 round 24px);
}
.cim-shell.is-stage-unfolding .cim-topbar,
.cim-shell.is-stage-unfolding .cim-dossier,
.cim-shell.is-stage-unfolding .cim-card-stage > p {
  opacity: 1;
  transform: translateX(0);
  transition-delay: 0.1s;
}

/* Keep awaiting card strictly at scale(1) so `.cc-art-wrap` measurement is 100% pixel-accurate!
   Use opacity: 0.001 (invisible on 8-bit displays) + translateZ(0) while awaiting so Chromium pre-uploads
   the 768px card & popout GPU textures during the cutscene instead of hitching on the very first reveal! */
.cim-card-entry {
  will-change: opacity, filter;
  transform: translateZ(0);
  transition: opacity 0.66s cubic-bezier(0.25, 0.1, 0.25, 1) 0.56s, filter 0.6s ease;
}
.cim-card-entry.is-awaiting-projection {
  opacity: 0.001;
  pointer-events: none;
  transition-delay: 0s;
}
.cim-card-entry.is-receiving-projection {
  opacity: 1;
}
.cim-card-entry.is-mapped-lock {
  animation: cim-mapped-lock-in 0.78s cubic-bezier(0.22, 1, 0.36, 1);
}
@keyframes cim-mapped-lock-in {
  0% {
    filter: brightness(1.06) saturate(1.04);
  }
  26% {
    filter: brightness(1.16) saturate(1.1) drop-shadow(0 0 22px rgba(251, 191, 36, 0.36));
  }
  100% {
    filter: brightness(1) saturate(1) drop-shadow(0 0 0 rgba(251, 191, 36, 0));
  }
}
.cim-rarity-rare .cim-shell {
  --cim-accent: #38bdf8;
  --cim-glow: rgba(56, 189, 248, 0.22);
}
.cim-rarity-epic .cim-shell {
  --cim-accent: #c084fc;
  --cim-glow: rgba(192, 132, 252, 0.24);
}
.cim-rarity-legendary .cim-shell {
  --cim-accent: #fbbf24;
  --cim-glow: rgba(245, 158, 11, 0.3);
}
.cim-rarity-mythic .cim-shell {
  --cim-accent: #f5d0fe;
  --cim-glow: rgba(192, 132, 252, 0.34);
}

.cim-ambient-glow {
  position: absolute;
  inset: 0;
  border-radius: inherit;
  background:
    radial-gradient(24rem 24rem at 28% 52%, var(--cim-glow), transparent 68%),
    radial-gradient(18rem 18rem at 82% 20%, rgba(245, 158, 11, 0.08), transparent 72%);
  pointer-events: none;
  z-index: 0;
}

.cim-rarity-pill {
  border-radius: 9999px;
  border: 1px solid color-mix(in srgb, var(--cim-accent) 45%, transparent);
  background: color-mix(in srgb, var(--cim-accent) 16%, transparent);
  padding: 2px 10px;
  font-size: 11px;
  font-weight: 700;
  color: color-mix(in srgb, var(--cim-accent) 85%, white);
}

.cim-card-stage {
  perspective: 1400px;
}

/* Celestial Rotating Magic Sigil */
.cim-sigil-ring {
  position: absolute;
  width: 340px;
  height: 340px;
  color: var(--cim-accent);
  pointer-events: none;
  z-index: 0;
}

.cim-sigil-ring.is-orbiting {
  opacity: 0.45;
  animation: cim-orbit 26s linear infinite;
}

.cim-sigil-ring.is-bursting {
  opacity: 0.95;
  animation: cim-sigil-burst 1.08s cubic-bezier(0.16, 1, 0.3, 1) forwards;
}

@keyframes cim-orbit {
  from { transform: rotate(0deg); }
  to { transform: rotate(360deg); }
}

@keyframes cim-sigil-burst {
  0% {
    opacity: 0;
    transform: scale(0.32) rotate(-90deg);
  }
  38% {
    opacity: 1;
    transform: scale(1.12) rotate(35deg);
  }
  100% {
    opacity: 0.48;
    transform: scale(1) rotate(110deg);
  }
}

/* Star Dust Burst Particles */
.cim-particles {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  pointer-events: none;
  z-index: 15;
}

.cim-particle {
  position: absolute;
  width: 6px;
  height: 6px;
  border-radius: 9999px;
  background: radial-gradient(circle, #ffffff 0%, var(--cim-accent) 70%, transparent 100%);
  box-shadow: 0 0 10px var(--cim-accent);
  animation: cim-particle-shoot 0.88s cubic-bezier(0.12, 0.82, 0.2, 1) var(--delay, 0ms) forwards;
}

@keyframes cim-particle-shoot {
  0% {
    opacity: 0;
    transform: rotate(var(--angle)) translateY(0) scale(0.4);
  }
  18% {
    opacity: 1;
    transform: rotate(var(--angle)) translateY(-48px) scale(1.25);
  }
  100% {
    opacity: 0;
    transform: rotate(var(--angle)) translateY(-168px) scale(0.2);
  }
}

/* Prismatic Light Slash */
.cim-prism-slash {
  position: absolute;
  inset: -12% -10%;
  pointer-events: none;
  z-index: 16;
  background: linear-gradient(
    115deg,
    transparent 38%,
    rgba(255, 255, 255, 0.82) 48%,
    rgba(34, 211, 238, 0.55) 51%,
    rgba(244, 114, 182, 0.45) 54%,
    transparent 64%
  );
  animation: cim-slash-sweep 0.86s cubic-bezier(0.2, 0.88, 0.22, 1) 0.14s both;
}

@keyframes cim-slash-sweep {
  0% {
    opacity: 0;
    transform: translateX(-85%) skewX(-12deg);
  }
  32% {
    opacity: 0.92;
  }
  100% {
    opacity: 0;
    transform: translateX(95%) skewX(-12deg);
  }
}

/* 3D Card Entrance Choreography */
.cim-card-entry {
  position: relative;
  z-index: 5;
  width: 100%;
  max-width: 268px;
  transform-style: preserve-3d;
}

.cim-card-entry.entry-mythic {
  animation: cim-mythic-summon 1.06s cubic-bezier(0.18, 0.92, 0.24, 1) both;
}

.cim-card-entry.entry-legendary {
  animation: cim-legendary-summon 0.78s cubic-bezier(0.2, 0.9, 0.24, 1) both;
}

@keyframes cim-mythic-summon {
  0% {
    opacity: 0;
    transform: translateY(36px) scale(0.58) rotateY(-340deg) rotateX(14deg);
    filter: brightness(1.85);
  }
  58% {
    opacity: 1;
    transform: translateY(-6px) scale(1.05) rotateY(-12deg) rotateX(-3deg);
    filter: brightness(1.22);
  }
  82% {
    transform: translateY(2px) scale(0.99) rotateY(4deg) rotateX(1deg);
    filter: brightness(1.04);
  }
  100% {
    opacity: 1;
    transform: translateY(0) scale(1) rotateY(0deg) rotateX(0deg);
    filter: brightness(1);
  }
}

@keyframes cim-legendary-summon {
  0% {
    opacity: 0;
    transform: translateY(24px) scale(0.72) rotateY(-175deg);
    filter: brightness(1.55);
  }
  65% {
    opacity: 1;
    transform: translateY(-4px) scale(1.03) rotateY(5deg);
    filter: brightness(1.1);
  }
  100% {
    opacity: 1;
    transform: translateY(0) scale(1) rotateY(0deg);
    filter: brightness(1);
  }
}

/* Dossier smooth fade-in slightly trailing the summon impact */
.cim-dossier {
  transition: opacity 0.34s ease, transform 0.38s cubic-bezier(0.22, 1, 0.36, 1);
}

.cim-shell.is-intro .cim-dossier {
  opacity: 0.25;
  transform: translateY(8px);
}

@media (prefers-reduced-motion: reduce) {
  .cim-sigil-ring,
  .cim-particle,
  .cim-prism-slash,
  .cim-card-entry {
    animation: none;
  }
  .cim-dossier {
    transition: none;
    opacity: 1;
    transform: none;
  }
}
</style>
