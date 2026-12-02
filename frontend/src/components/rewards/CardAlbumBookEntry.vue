<template>
  <!-- Chibi Pixel-Art Magic Book Entry (Compact, zero outside data clutter) -->
  <button
    type="button"
    :data-test="dataTest"
    :title="t('rewards.cards.title')"
    :aria-label="t('rewards.cards.title')"
    class="pxb-trigger group"
    @pointerenter="handlePrefetch"
    @focus="handlePrefetch"
    @click="emit('open')"
  >
    <span class="pxb-icon-wrap" aria-hidden="true">
      <!-- Hover Pixel Sparkles -->
      <svg class="pxb-sparkle pxb-sp-1" viewBox="0 0 7 7" shape-rendering="crispEdges">
        <rect x="3" y="0" width="1" height="7" fill="#fbbf24" />
        <rect x="0" y="3" width="7" height="1" fill="#fbbf24" />
        <rect x="3" y="3" width="1" height="1" fill="#fffbeb" />
      </svg>
      <svg class="pxb-sparkle pxb-sp-2" viewBox="0 0 5 5" shape-rendering="crispEdges">
        <rect x="2" y="0" width="1" height="5" fill="#fde047" />
        <rect x="0" y="2" width="5" height="1" fill="#fde047" />
      </svg>

      <!-- Crisp 20x20 Chibi Pixel-Art Hardcover Tome -->
      <svg
        class="pxb-book-svg"
        viewBox="0 0 20 20"
        fill="none"
        shape-rendering="crispEdges"
      >
        <!-- Soft drop shadow on desk -->
        <rect x="3" y="18" width="13" height="1" fill="#0f172a" fill-opacity="0.16" />

        <!-- Outer dark pixel outline -->
        <rect x="3" y="2" width="12" height="1" fill="#2c1810" />
        <rect x="2" y="3" width="1" height="13" fill="#2c1810" />
        <rect x="15" y="3" width="1" height="12" fill="#2c1810" />
        <rect x="3" y="16" width="13" height="1" fill="#2c1810" />
        <rect x="16" y="13" width="1" height="3" fill="#2c1810" />

        <!-- Right-edge peeking tiny index bookmarks -->
        <rect x="16" y="5" width="2" height="2" fill="#3b82f6" />
        <rect x="16" y="8" width="2" height="2" fill="#f59e0b" />
        <rect x="16" y="11" width="2" height="2" fill="#ec4899" />

        <!-- Leather hardcover body (warm mahogany + highlight) -->
        <rect x="3" y="3" width="12" height="10" fill="#6b3e26" />
        <rect x="4" y="3" width="10" height="1" fill="#8b5234" />
        <rect x="5" y="4" width="9" height="8" fill="#59321e" />

        <!-- Chibi Book Spine Strip (left) -->
        <rect x="3" y="3" width="2" height="12" fill="#422416" />
        <rect x="3" y="5" width="2" height="1" fill="#eab308" />
        <rect x="3" y="10" width="2" height="1" fill="#eab308" />

        <!-- Gold Pixel Corner Studs -->
        <rect x="6" y="4" width="1" height="1" fill="#facc15" />
        <rect x="13" y="4" width="1" height="1" fill="#facc15" />
        <rect x="6" y="11" width="1" height="1" fill="#facc15" />
        <rect x="13" y="11" width="1" height="1" fill="#facc15" />

        <!-- Center Golden Pixel Star Clasp -->
        <rect x="9" y="5" width="2" height="1" fill="#fde047" />
        <rect x="8" y="6" width="4" height="2" fill="#facc15" />
        <rect x="9" y="8" width="2" height="1" fill="#eab308" />
        <rect x="9" y="6" width="1" height="1" fill="#fffbeb" />

        <!-- Bottom Thick Cream Paper Stack (classic chibi tome thickness) -->
        <rect x="4" y="13" width="12" height="3" fill="#fef7e4" />
        <rect x="5" y="14" width="10" height="1" fill="#eadbc0" />
        <rect x="3" y="13" width="1" height="3" fill="#59321e" />

        <!-- Hanging Crimson Ribbon Bookmark -->
        <rect x="11" y="15" width="2" height="3" fill="#e11d48" />
        <rect x="11" y="17" width="1" height="1" fill="#9f1239" />
      </svg>

      <!-- Tiny Unread Indicator Dot -->
      <span
        v-if="unreadCount > 0"
        class="pxb-unread-dot"
        aria-hidden="true"
      />
    </span>

    <span class="pxb-label">{{ label || t('rewards.cards.albumShort') }}</span>
  </button>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useCardAlbumCache } from '@/composables/useCardAlbumCache'

withDefaults(
  defineProps<{
    label?: string
    dataTest?: string
  }>(),
  {
    label: '',
    dataTest: 'card-album-book-entry',
  },
)

const emit = defineEmits<{
  open: []
}>()

const { t } = useI18n()
const { overview, prefetchCardAlbum } = useCardAlbumCache()

const unreadCount = computed(() => overview.value?.unread_count || 0)

function handlePrefetch() {
  prefetchCardAlbum()
}
</script>

<style scoped>
.pxb-trigger {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
  border-radius: 12px;
  border: 1px solid rgba(186, 146, 86, 0.36);
  background: linear-gradient(135deg, #fffdf7 0%, #f7efe0 100%);
  padding: 4px 11px 4px 7px;
  font-size: 12px;
  font-weight: 600;
  color: #4a3118;
  box-shadow: 0 2px 6px -3px rgba(92, 56, 18, 0.2);
  transition:
    transform 0.2s cubic-bezier(0.22, 1, 0.36, 1),
    border-color 0.2s ease,
    box-shadow 0.2s ease;
}

.pxb-trigger:hover {
  transform: translateY(-1px);
  border-color: rgba(202, 138, 4, 0.65);
  box-shadow: 0 6px 14px -6px rgba(146, 88, 16, 0.32);
}

.pxb-trigger:active {
  transform: translateY(0) scale(0.98);
}

.dark .pxb-trigger {
  border-color: rgba(212, 175, 90, 0.32);
  background: linear-gradient(135deg, #241e18 0%, #191b27 100%);
  color: #f6e3b6;
  box-shadow: 0 2px 8px -3px rgba(0, 0, 0, 0.55);
}

.dark .pxb-trigger:hover {
  border-color: rgba(235, 193, 118, 0.58);
}

.pxb-icon-wrap {
  position: relative;
  display: inline-flex;
  width: 24px;
  height: 24px;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.pxb-book-svg {
  width: 24px;
  height: 24px;
  image-rendering: pixelated;
  transition: transform 0.26s cubic-bezier(0.34, 1.56, 0.64, 1);
}

.pxb-trigger:hover .pxb-book-svg {
  transform: translateY(-2px) rotate(-6deg) scale(1.08);
}

.pxb-sparkle {
  position: absolute;
  pointer-events: none;
  opacity: 0;
  transform: scale(0.4) translateY(3px);
  transition: opacity 0.22s ease, transform 0.28s cubic-bezier(0.22, 1, 0.36, 1);
}

.pxb-sp-1 {
  top: -5px;
  right: -3px;
  width: 8px;
  height: 8px;
}

.pxb-sp-2 {
  top: -2px;
  left: -4px;
  width: 6px;
  height: 6px;
  transition-delay: 0.06s;
}

.pxb-trigger:hover .pxb-sparkle {
  opacity: 1;
  transform: scale(1) translateY(0);
}

.pxb-unread-dot {
  position: absolute;
  top: -2px;
  right: -2px;
  width: 8px;
  height: 8px;
  border-radius: 9999px;
  background: #e11d48;
  box-shadow: 0 0 0 1.5px #fffdf7;
}

.dark .pxb-unread-dot {
  box-shadow: 0 0 0 1.5px #1e1c22;
}

.pxb-label {
  letter-spacing: 0.02em;
  line-height: 1.2;
}

@media (prefers-reduced-motion: reduce) {
  .pxb-trigger,
  .pxb-book-svg,
  .pxb-sparkle {
    transition: none;
    transform: none;
  }
}
</style>
