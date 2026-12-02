import { ref } from 'vue'

export type CardAlbumBookTab = 'gallery' | 'showcase' | 'drops' | 'progress'

const albumOpen = ref(false)
const albumTab = ref<CardAlbumBookTab>('gallery')

export function useCardAlbumModal() {
  function openCardAlbum(tab: CardAlbumBookTab = 'gallery') {
    albumTab.value = tab
    albumOpen.value = true
  }

  function closeCardAlbum() {
    albumOpen.value = false
  }

  return {
    albumOpen,
    albumTab,
    openCardAlbum,
    closeCardAlbum,
  }
}
