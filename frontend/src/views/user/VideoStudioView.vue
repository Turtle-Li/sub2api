<template>
  <AppLayout compact>
    <LibraryHandoffBanner v-if="libraryHandoff" :handoff="libraryHandoff" @close="libraryHandoff = null" />
    <VideoWorkspace
      v-if="auth.isAuthenticated && auth.user && !sessionChanged"
      :key="auth.user.id"
      :user-id="auth.user.id"
      :show-ai-guide="true"
      @open-ai-guide="aiGuide?.openDialog()"
    />
    <p v-else class="text-sm text-gray-600 dark:text-gray-300" role="status">{{ sessionChanged ? '登录账号已变化，请刷新后继续。' : '请登录后查看你的视频工作台。' }}</p>
    <StudioAgentGuide
      v-if="auth.isAuthenticated && auth.user && !sessionChanged"
      ref="aiGuide"
      kind="video"
      hide-trigger
    />
  </AppLayout>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { getStoredUserID } from '@/api/tokenRefresh'
import AppLayout from '@/components/layout/AppLayout.vue'
import StudioAgentGuide from '@/features/studio-ui/StudioAgentGuide.vue'
import { clearCanvasDraftHandoff } from '@/features/creative-canvas/handoff'
import { clearCachedVideoModels } from '@/features/video-studio/catalogueCache'
import { clearImage } from '@/features/video-studio/source'
import VideoWorkspace from '@/features/video-studio/VideoWorkspace.vue'
import { useAuthStore } from '@/stores/auth'
import LibraryHandoffBanner from '@/features/library/LibraryHandoffBanner.vue'
import { consumeLibraryWorkbenchHandoff, type LibraryWorkbenchHandoff } from '@/features/library/handoff'

const auth = useAuthStore()
const sessionChanged = ref(false)
const aiGuide = ref<InstanceType<typeof StudioAgentGuide> | null>(null)
const libraryHandoff = ref<LibraryWorkbenchHandoff | null>(null)
watch(() => auth.user?.id, (nextId, prevId) => {
  if (prevId !== undefined && nextId !== prevId) {
    clearCachedVideoModels(prevId)
    clearCanvasDraftHandoff(prevId)
    clearImage()
  }
  if (nextId === undefined) clearCachedVideoModels()
  sessionChanged.value = false
}, { flush: 'sync' })
function onStorage(e: StorageEvent) {
  if (e.key === null || (e.key === 'auth_token' && !e.newValue) ||
    (e.key === 'auth_user' && getStoredUserID(e.newValue) !== auth.user?.id)) {
    clearCachedVideoModels()
    clearCanvasDraftHandoff(auth.user?.id)
    clearImage()
    sessionChanged.value = true
  }
}
onMounted(() => {
  libraryHandoff.value = consumeLibraryWorkbenchHandoff()
  window.addEventListener('storage', onStorage)
})
onBeforeUnmount(() => window.removeEventListener('storage', onStorage))
</script>
