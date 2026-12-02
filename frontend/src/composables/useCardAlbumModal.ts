import { ref } from 'vue'
import { ensureCardAlbumData, prefetchCardAlbum, preloadCardAlbumChunk } from './useCardAlbumCache'

export type CardAlbumBookTab = 'gallery' | 'showcase' | 'drops' | 'progress'

const albumOpen = ref(false)
const albumTab = ref<CardAlbumBookTab>('gallery')
const openSequence = ref(0)

export function useCardAlbumModal() {
  function openCardAlbum(tab: CardAlbumBookTab = 'gallery') {
    albumTab.value = tab
    openSequence.value += 1
    // Fire chunk preload + SWR API refresh on the exact same tick as the 3D cover-open animation
    // so data finishes hydrating while the hardcover opens smoothly.
    void preloadCardAlbumChunk()
    void ensureCardAlbumData({ force: false, allowCachedCatalog: true, silent: true })
    albumOpen.value = true
  }

  function closeCardAlbum() {
    albumOpen.value = false
  }

  return {
    albumOpen,
    albumTab,
    openSequence,
    openCardAlbum,
    closeCardAlbum,
    prefetchCardAlbum,
  }
}
