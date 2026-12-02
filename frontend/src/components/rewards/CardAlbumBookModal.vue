<template>
  <Teleport to="body">
    <transition name="album-backdrop">
      <div
        v-if="albumOpen"
        class="book-modal-backdrop fixed inset-0 z-50 flex items-center justify-center bg-slate-950/72 p-3 backdrop-blur-sm sm:p-5"
        role="dialog"
        aria-modal="true"
        data-test="card-album-modal"
        @click.self="closeCardAlbum"
      >
        <div
          class="book-open-viewport"
          :class="[`is-${bookPhase}`]"
        >
          <!-- Real Open Book Interior (Mounted immediately so API hydration runs during cover flip!) -->
          <div class="book-interior-plane">
            <AsyncCardAlbumBook
              :is-modal="true"
              :initial-tab="albumTab"
              @close="closeCardAlbum"
            />
          </div>

          <!-- 3D Hardcover Hinged Front Cover Flap (Wrapper handles fade so preserve-3d never flattens!) -->
          <div
            v-if="showCoverFlap"
            class="book-cover-layer"
            :class="{ 'is-fading': flapFading }"
            aria-hidden="true"
          >
            <div
              class="book-cover-flap"
              :class="{ 'is-swinging': flapSwinging }"
            >
              <!-- Outer Leather Front Cover -->
              <div class="book-flap-face book-flap-front">
                <span class="flap-spine-line" />
                <span class="flap-corner flap-tl" />
                <span class="flap-corner flap-tr" />
                <span class="flap-corner flap-bl" />
                <span class="flap-corner flap-br" />
                <div class="flap-medallion">
                  <span class="flap-crest">✦</span>
                  <span class="flap-kicker">SUB2 ARCHIVE · COLLECTIBLE</span>
                  <span class="flap-title">{{ t('rewards.cards.title') }}</span>
                  <span class="flap-rule" />
                  <span class="flap-sub">75 · HOLO · MYTHIC</span>
                </div>
              </div>

              <!-- Inner Endpaper Lining (Cleanly revealed after passing 90deg) -->
              <div class="book-flap-face book-flap-back">
                <div class="flap-endpaper-frame">
                  <span class="flap-endpaper-mark">✦</span>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </transition>
  </Teleport>
</template>

<script setup lang="ts">
import { defineAsyncComponent, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useCardAlbumModal } from '@/composables/useCardAlbumModal'

const AsyncCardAlbumBook = defineAsyncComponent(() => import('./CardAlbumBook.vue'))

const { t } = useI18n()
const { albumOpen, albumTab, openSequence, closeCardAlbum } = useCardAlbumModal()

const bookPhase = ref<'closed' | 'opening' | 'open'>('closed')
const showCoverFlap = ref(false)
const flapSwinging = ref(false)
const flapFading = ref(false)

let rafId = 0
let rafId2 = 0
let fadeTimer: number | null = null
let settleTimer: number | null = null

function clearAnimationTimers() {
  if (rafId) {
    cancelAnimationFrame(rafId)
    rafId = 0
  }
  if (rafId2) {
    cancelAnimationFrame(rafId2)
    rafId2 = 0
  }
  if (fadeTimer !== null) {
    window.clearTimeout(fadeTimer)
    fadeTimer = null
  }
  if (settleTimer !== null) {
    window.clearTimeout(settleTimer)
    settleTimer = null
  }
}

function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return true
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

function isWideBookViewport(): boolean {
  if (typeof window === 'undefined') return false
  return window.innerWidth >= 1024
}

watch(
  [albumOpen, openSequence],
  async ([open]) => {
    clearAnimationTimers()
    if (!open) {
      showCoverFlap.value = false
      flapSwinging.value = false
      flapFading.value = false
      bookPhase.value = 'closed'
      return
    }

    if (prefersReducedMotion() || !isWideBookViewport()) {
      showCoverFlap.value = false
      flapSwinging.value = false
      flapFading.value = false
      bookPhase.value = 'open'
      return
    }

    // Start closed on the center axis, then swing the leather front cover open while data hydrates
    bookPhase.value = 'opening'
    showCoverFlap.value = true
    flapSwinging.value = false
    flapFading.value = false

    await nextTick()
    rafId = requestAnimationFrame(() => {
      rafId2 = requestAnimationFrame(() => {
        flapSwinging.value = true
        bookPhase.value = 'open'
      })
    })

    // Fade out only after the 3D cover flip finishes so preserve-3d + backface-visibility stay crisp
    fadeTimer = window.setTimeout(() => {
      flapFading.value = true
    }, 520)

    settleTimer = window.setTimeout(() => {
      showCoverFlap.value = false
      flapSwinging.value = false
      flapFading.value = false
    }, 760)
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  clearAnimationTimers()
})
</script>

<style scoped>
.book-modal-backdrop {
  perspective: 2400px;
}

.book-open-viewport {
  position: relative;
  width: min(1116px, calc(100vw - 24px));
  max-width: 1116px;
  transform-style: preserve-3d;
  transition: transform 0.56s cubic-bezier(0.22, 0.88, 0.28, 1);
}

/* During opening, start slightly shifted left so the closed cover sits optically centered */
.book-open-viewport.is-opening {
  transform: translateX(-16%) scale(0.95);
}

.book-open-viewport.is-open {
  transform: translateX(0) scale(1);
}

.book-interior-plane {
  position: relative;
  width: 100%;
  transition: opacity 0.32s ease, clip-path 0.52s cubic-bezier(0.22, 0.88, 0.28, 1);
}

.book-open-viewport.is-opening .book-interior-plane {
  opacity: 0.15;
  clip-path: inset(0 0 0 48%);
}

.book-open-viewport.is-open .book-interior-plane {
  opacity: 1;
  clip-path: inset(0 0 0 0);
}

/* Physical 3D Hinged Leather Front Cover Layer */
.book-cover-layer {
  position: absolute;
  inset: 0;
  z-index: 30;
  pointer-events: none;
  perspective: 2200px;
  opacity: 1;
  transition: opacity 0.22s ease;
}

.book-cover-layer.is-fading {
  opacity: 0;
}

.book-cover-flap {
  position: absolute;
  top: 0;
  bottom: 0;
  left: calc((100% - 46px) / 2);
  width: calc((100% - 46px) / 2);
  pointer-events: none;
  transform-style: preserve-3d;
  transform-origin: left center;
  transform: rotateY(0deg);
  transition: transform 0.6s cubic-bezier(0.24, 0.86, 0.26, 1);
}

.book-cover-flap.is-swinging {
  transform: rotateY(-176deg);
}

.book-flap-face {
  position: absolute;
  inset: 0;
  backface-visibility: hidden;
  -webkit-backface-visibility: hidden;
  border-radius: 6px 26px 26px 6px;
  overflow: hidden;
}

.book-flap-front {
  transform: rotateY(0deg) translateZ(1px);
  display: flex;
  align-items: center;
  justify-content: center;
  background:
    radial-gradient(circle at 30% 24%, rgba(246, 212, 138, 0.18), transparent 56%),
    linear-gradient(155deg, #432d1f 0%, #241812 52%, #352318 100%);
  border: 1.5px solid rgba(226, 184, 108, 0.5);
  box-shadow:
    inset 14px 0 24px rgba(0, 0, 0, 0.42),
    inset 0 1px 0 rgba(255, 232, 179, 0.32),
    18px 26px 52px rgba(8, 12, 24, 0.55);
}

.dark .book-flap-front {
  background:
    radial-gradient(circle at 30% 24%, rgba(235, 193, 118, 0.16), transparent 56%),
    linear-gradient(155deg, #212a44 0%, #101524 52%, #192138 100%);
  border-color: rgba(212, 175, 90, 0.42);
}

.flap-spine-line {
  position: absolute;
  top: 0;
  bottom: 0;
  left: 18px;
  width: 2px;
  background: linear-gradient(180deg, rgba(245, 206, 128, 0.34), rgba(0, 0, 0, 0.55), rgba(245, 206, 128, 0.3));
}

.flap-corner {
  position: absolute;
  width: 24px;
  height: 24px;
  border-color: rgba(235, 193, 118, 0.65);
}
.flap-tl { top: 18px; left: 32px; border-top: 2px solid; border-left: 2px solid; border-top-left-radius: 6px; }
.flap-tr { top: 18px; right: 18px; border-top: 2px solid; border-right: 2px solid; border-top-right-radius: 12px; }
.flap-bl { bottom: 18px; left: 32px; border-bottom: 2px solid; border-left: 2px solid; border-bottom-left-radius: 6px; }
.flap-br { bottom: 18px; right: 18px; border-bottom: 2px solid; border-right: 2px solid; border-bottom-right-radius: 12px; }

.flap-medallion {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 0.75rem;
  border-radius: 16px;
  border: 1px solid rgba(235, 193, 118, 0.34);
  background: rgba(16, 11, 8, 0.24);
  padding: 2.25rem 2.75rem;
  text-align: center;
}

.flap-crest {
  display: inline-flex;
  width: 52px;
  height: 52px;
  align-items: center;
  justify-content: center;
  border-radius: 9999px;
  border: 1.5px solid rgba(244, 210, 132, 0.6);
  background: rgba(244, 210, 132, 0.14);
  color: #f8de96;
  font-size: 22px;
  box-shadow: 0 4px 16px rgba(0, 0, 0, 0.35);
}

.flap-kicker {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 10px;
  font-weight: 700;
  letter-spacing: 0.22em;
  color: rgba(245, 213, 146, 0.76);
}

.flap-title {
  font-size: 1.35rem;
  font-weight: 700;
  letter-spacing: 0.08em;
  color: #fcf3db;
  text-shadow: 0 2px 6px rgba(0, 0, 0, 0.45);
}

.flap-rule {
  width: 72px;
  height: 1px;
  background: linear-gradient(90deg, transparent, rgba(244, 210, 132, 0.7), transparent);
}

.flap-sub {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 11px;
  letter-spacing: 0.2em;
  color: rgba(245, 213, 146, 0.72);
}

/* Inner Marble Endpaper (back of cover) */
.book-flap-back {
  transform: rotateY(180deg);
  border-radius: 26px 6px 6px 26px;
  background: linear-gradient(135deg, #f3ebda 0%, #e7dbc2 100%);
  border: 1px solid rgba(180, 146, 94, 0.42);
  box-shadow: inset -18px 0 28px rgba(68, 48, 22, 0.14);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
}

.dark .book-flap-back {
  background: linear-gradient(135deg, #1b2236 0%, #121726 100%);
  border-color: rgba(212, 175, 90, 0.26);
}

.flap-endpaper-frame {
  width: 100%;
  height: 100%;
  border-radius: 14px;
  border: 1px solid rgba(180, 146, 94, 0.34);
  display: flex;
  align-items: center;
  justify-content: center;
}

.flap-endpaper-mark {
  font-size: 28px;
  color: rgba(180, 140, 76, 0.38);
}

/* Backdrop & Exit Transition */
.album-backdrop-enter-active {
  transition: opacity 0.24s ease;
}
.album-backdrop-leave-active {
  transition: opacity 0.22s ease;
}
.album-backdrop-enter-from,
.album-backdrop-leave-to {
  opacity: 0;
}
.album-backdrop-leave-active .book-open-viewport {
  transition: transform 0.22s ease, opacity 0.22s ease;
}
.album-backdrop-leave-to .book-open-viewport {
  transform: scale(0.96);
  opacity: 0;
}

@media (prefers-reduced-motion: reduce) {
  .book-open-viewport,
  .book-interior-plane,
  .book-cover-flap {
    transition: none;
    animation: none;
  }
}
</style>
