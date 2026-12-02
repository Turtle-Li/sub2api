<template>
  <Teleport to="body">
    <transition name="album-modal-fade">
      <div
        v-if="albumOpen"
        class="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/70 p-3 backdrop-blur-sm sm:p-5"
        role="dialog"
        aria-modal="true"
        data-test="card-album-modal"
        @click.self="closeCardAlbum"
      >
        <div class="w-full max-w-[1160px]">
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
import { defineAsyncComponent } from 'vue'
import { useCardAlbumModal } from '@/composables/useCardAlbumModal'

const AsyncCardAlbumBook = defineAsyncComponent(() => import('./CardAlbumBook.vue'))

const { albumOpen, albumTab, closeCardAlbum } = useCardAlbumModal()
</script>

<style scoped>
.album-modal-fade-enter-active,
.album-modal-fade-leave-active {
  transition: opacity 0.22s ease, transform 0.22s ease;
}

.album-modal-fade-enter-from,
.album-modal-fade-leave-to {
  opacity: 0;
  transform: scale(0.97) translateY(8px);
}
</style>
