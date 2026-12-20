<template>
  <Teleport to="body">
    <transition name="album-modal">
      <div
        v-if="albumOpen"
        class="album-modal-backdrop fixed inset-0 z-50 flex items-center justify-center bg-slate-950/72 p-3 backdrop-blur-sm overscroll-contain sm:p-5"
        role="dialog"
        aria-modal="true"
        data-test="card-album-modal"
        @click.self="closeCardAlbum"
      >
        <div
          class="album-panel-frame"
          :class="sheenActive && 'has-sheen'"
        >
          <AsyncCardAlbumBook
            :is-modal="true"
            :initial-tab="albumTab"
            @close="closeCardAlbum"
          />
        </div>
      </div>
    </transition>
  </Teleport>
</template>

<script setup lang="ts">
import { defineAsyncComponent, onBeforeUnmount, ref, watch } from 'vue'
import { useCardAlbumModal } from '@/composables/useCardAlbumModal'
import { ensureLocaleChunks } from '@/i18n'

const AsyncCardAlbumBook = defineAsyncComponent(async () => {
  const [, component] = await Promise.all([
    ensureLocaleChunks?.(['rewards'], undefined, { sticky: true }),
    import('./CardAlbumBook.vue')
  ])
  return component
})

const { albumOpen, albumTab, openSequence, closeCardAlbum } = useCardAlbumModal()

const sheenActive = ref(false)
let sheenTimer: number | null = null

let scrollLocked = false
let prevBodyOverflow = ''
let prevBodyPaddingRight = ''
let prevHtmlOverflow = ''

function lockBodyScroll() {
  if (typeof document === 'undefined' || scrollLocked) return
  prevBodyOverflow = document.body.style.overflow
  prevBodyPaddingRight = document.body.style.paddingRight
  prevHtmlOverflow = document.documentElement.style.overflow

  const scrollbarWidth = window.innerWidth - document.documentElement.clientWidth
  document.documentElement.style.overflow = 'hidden'
  document.body.style.overflow = 'hidden'
  if (scrollbarWidth > 0) {
    const computedPad = parseFloat(window.getComputedStyle(document.body).paddingRight || '0') || 0
    document.body.style.paddingRight = `${computedPad + scrollbarWidth}px`
  }
  scrollLocked = true
}

function unlockBodyScroll() {
  if (typeof document === 'undefined' || !scrollLocked) return
  document.body.style.overflow = prevBodyOverflow
  document.body.style.paddingRight = prevBodyPaddingRight
  document.documentElement.style.overflow = prevHtmlOverflow
  scrollLocked = false
}

function clearSheenTimer() {
  if (sheenTimer !== null) {
    window.clearTimeout(sheenTimer)
    sheenTimer = null
  }
}

watch(
  [albumOpen, openSequence],
  ([open]) => {
    clearSheenTimer()
    if (open) {
      lockBodyScroll()
      sheenActive.value = true
      sheenTimer = window.setTimeout(() => {
        sheenActive.value = false
      }, 650)
    } else {
      sheenActive.value = false
      unlockBodyScroll()
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  clearSheenTimer()
  unlockBodyScroll()
})
</script>

<style scoped>
.album-panel-frame {
  position: relative;
  width: min(1116px, calc(100vw - 24px));
  max-width: 1116px;
  will-change: transform, opacity;
}

.album-panel-frame.has-sheen::after {
  content: '';
  position: absolute;
  inset: 0 46px 0 0;
  border-radius: 26px;
  pointer-events: none;
  z-index: 20;
  background: linear-gradient(
    108deg,
    transparent 24%,
    rgba(251, 224, 152, 0.24) 48%,
    rgba(255, 255, 255, 0.22) 52%,
    transparent 74%
  );
  background-size: 220% 100%;
  animation: album-sheen-sweep 0.58s cubic-bezier(0.22, 1, 0.36, 1) forwards;
}

@media (max-width: 1023px) {
  .album-panel-frame.has-sheen::after {
    inset: 0;
  }
}

@keyframes album-sheen-sweep {
  0% {
    background-position: 140% 0;
    opacity: 0;
  }
  25% {
    opacity: 1;
  }
  100% {
    background-position: -80% 0;
    opacity: 0;
  }
}

/* Unified Archival Showcase Panel Reveal */
.album-modal-enter-active {
  transition: opacity 0.22s ease;
}
.album-modal-leave-active {
  transition: opacity 0.18s ease;
}
.album-modal-enter-from,
.album-modal-leave-to {
  opacity: 0;
}

.album-modal-enter-active .album-panel-frame {
  transition:
    transform 0.28s cubic-bezier(0.22, 1, 0.36, 1),
    opacity 0.24s ease;
}
.album-modal-leave-active .album-panel-frame {
  transition:
    transform 0.18s ease,
    opacity 0.18s ease;
}
.album-modal-enter-from .album-panel-frame {
  transform: translateY(14px) scale(0.96);
  opacity: 0;
}
.album-modal-leave-to .album-panel-frame {
  transform: translateY(8px) scale(0.975);
  opacity: 0;
}

@media (prefers-reduced-motion: reduce) {
  .album-modal-enter-active,
  .album-modal-leave-active,
  .album-modal-enter-active .album-panel-frame,
  .album-modal-leave-active .album-panel-frame {
    transition: none;
  }
  .album-panel-frame.has-sheen::after {
    display: none;
  }
}
</style>
