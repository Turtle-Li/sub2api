<template>
  <AppLayout compact>
    <LibraryHandoffBanner
      v-if="libraryHandoff"
      :handoff="libraryHandoff"
      :auto-filled="libraryAutoFilled"
      can-apply
      @apply-prompt="applyLibraryPrompt"
      @close="libraryHandoff = null"
    />
    <VideoWorkspace
      v-if="auth.isAuthenticated && auth.user && !sessionChanged"
      ref="workspace"
      :key="auth.user.id"
      :user-id="auth.user.id"
      :show-ai-guide="true"
      @open-ai-guide="aiGuide?.openDialog()"
      @open-library="openLibrary"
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
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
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
import { consumeCharacterWorkbenchHandoff } from '@/features/character-cards/handoff'

const auth = useAuthStore()
const router = useRouter()
const sessionChanged = ref(false)
const workspace = ref<InstanceType<typeof VideoWorkspace> | null>(null)
const aiGuide = ref<InstanceType<typeof StudioAgentGuide> | null>(null)
const libraryHandoff = ref<LibraryWorkbenchHandoff | null>(null)
const libraryAutoFilled = ref(false)

function openLibrary() {
  void router.push({ path: '/library/ads', query: { has_video: '1' } })
}

function applyLibraryPrompt(text: string) {
  const applied = workspace.value?.applyLibraryPrompt(text, true)
  if (applied) libraryAutoFilled.value = true
}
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
  const consumed = consumeLibraryWorkbenchHandoff()
  libraryHandoff.value = consumed
  if (consumed?.prompt?.trim()) {
    void nextTick(() => {
      const applied = workspace.value?.applyLibraryPrompt(consumed.prompt, false)
      libraryAutoFilled.value = Boolean(applied)
    })
  }
  const charHandoff = consumeCharacterWorkbenchHandoff(['video', 'digital_human'])
  if (charHandoff) {
    void nextTick(() => {
      void workspace.value?.applyCharacterHandoff(charHandoff)
    })
  }
  window.addEventListener('storage', onStorage)
})
onBeforeUnmount(() => window.removeEventListener('storage', onStorage))
</script>
