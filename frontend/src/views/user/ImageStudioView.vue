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
    <div ref="host" />
    <Teleport v-if="toolTarget" :to="toolTarget.element">
      <MediaToolsMenu image studio @select="openMediaTool" />
    </Teleport>
    <MediaToolsQuickModal v-if="quick" :initial-tool="quick.tool" :source="quick.source" :on-save-to-asset="saveResult" @close="quick = null" />
    <StudioAgentGuide v-if="auth.isAuthenticated && auth.user" ref="aiGuide" kind="image" hide-trigger />
    <AddToCanvasDialog
      v-if="canvasEnabled && canvasDialogOpen"
      :open="canvasDialogOpen"
      :payload="canvasPayload"
      @close="closeCanvasDialog"
    />
    <SaveAsPersistentAssetModal
      :source="saveAssetSource"
      @close="saveAssetSource = null"
    />
    <GalleryPublishModal
      v-if="galleryPublishSource"
      :open="true"
      :source="galleryPublishSource"
      @close="galleryPublishSource = null"
    />
  </AppLayout>
</template>
<script setup lang="ts">
import { computed, nextTick, onMounted, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useRouter } from 'vue-router'
import { createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import AppLayout from '@/components/layout/AppLayout.vue'
import StudioAgentGuide from '@/features/studio-ui/StudioAgentGuide.vue'
import { useAuthStore } from '@/stores/auth'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'
import { generatePromptShortTitle } from '@/utils/promptTitle'
import { Studio } from '@/features/image-studio/Studio'
import MediaToolsMenu from '@/features/media-tools/MediaToolsMenu.vue'
import MediaToolsQuickModal from '@/features/media-tools/MediaToolsQuickModal.vue'
import { originalSource, personalAssetSaver, type QuickTool } from '@/features/media-tools/media'
import type { MediaTool } from '@/api/mediaTools'
import { isSafeStudioOriginal, type StudioOriginal } from '@/features/image-studio/workspaceAPI'
import AddToCanvasDialog from '@/features/creative-canvas/AddToCanvasDialog.vue'
import type { AddToCanvasPayload } from '@/features/creative-canvas/types'
import SaveAsPersistentAssetModal, { type QuickSavePersistentSource } from '@/components/digital-assets/SaveAsPersistentAssetModal.vue'
import GalleryPublishModal from '@/features/gallery/GalleryPublishModal.vue'
import type { GalleryPublishSource } from '@/api/gallery'
import { clearImage, pendingImage, prepareImage } from '@/features/video-studio/source'
import LibraryHandoffBanner from '@/features/library/LibraryHandoffBanner.vue'
import { consumeLibraryWorkbenchHandoff, type LibraryWorkbenchHandoff } from '@/features/library/handoff'
import { consumeCharacterWorkbenchHandoff, type CharacterWorkbenchHandoff } from '@/features/character-cards/handoff'

const host = ref<HTMLElement>()
const toolTarget = shallowRef<{ element: HTMLSpanElement; original: StudioOriginal; owner: number } | null>(null)
const quick = shallowRef<QuickTool | null>(null)
const saveResult = computed(() => auth.user?.id ? personalAssetSaver() : undefined)
function openMediaTool(tool: MediaTool) {
  const target = toolTarget.value
  if (!target || target.owner !== auth.user?.id || tool === 'transcribe') return
  quick.value = { tool, source: originalSource(target.original, target.owner) }
}
const aiGuide = ref<InstanceType<typeof StudioAgentGuide> | null>(null)
const auth = useAuthStore()
const router = useRouter()
const videoEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.videoStudio))
const canvasEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.creativeCanvas))
const canvasDialogOpen = ref(false)
const canvasPayload = shallowRef<AddToCanvasPayload | null>(null)
const saveAssetSource = shallowRef<QuickSavePersistentSource | null>(null)
const galleryPublishSource = shallowRef<GalleryPublishSource | null>(null)
const libraryHandoff = ref<LibraryWorkbenchHandoff | null>(null)
const characterHandoff = shallowRef<CharacterWorkbenchHandoff | null>(null)
const libraryPromptSeed = shallowRef<{ text: string; key: number; force: boolean } | null>(null)
const libraryAutoFilled = ref(false)
let librarySeedCounter = 0
let root: Root | undefined

function applyLibraryPrompt(text: string) {
  const clean = text.trim()
  if (!clean) return
  librarySeedCounter += 1
  libraryPromptSeed.value = { text: clean, key: librarySeedCounter, force: true }
  libraryAutoFilled.value = true
  render()
}

function closeCanvasDialog() {
  canvasDialogOpen.value = false
  canvasPayload.value = null
}

async function openVideo(userId: number, original: StudioOriginal) {
  if (!videoEnabled.value || auth.user?.id !== userId) throw new Error('当前不能带入原图。')
  const source = prepareImage(userId, original)
  try {
    await router.push({ name: 'VideoStudio' })
    if (router.currentRoute.value.name !== 'VideoStudio') throw new Error('未能打开视频工作台。')
  } catch (error) {
    if (pendingImage(userId) === source) clearImage()
    throw error
  }
}

async function openCanvas(userId: number, original: StudioOriginal) {
  if (!canvasEnabled.value || auth.user?.id !== userId) throw new Error('当前不能将原图加入创作画布。')
  if (!isSafeStudioOriginal(original)) throw new Error('原图定位无效或已过期，无法加入画布。')
  canvasPayload.value = {
    kind: 'image',
    original: {
      route: original.route,
      batchId: original.batchId,
      itemId: original.itemId,
      index: original.index,
      ...(original.expiresAt !== undefined ? { expiresAt: original.expiresAt } : {}),
    },
    title: `生图作品 · 第 ${original.index + 1} 张`,
  }
  canvasDialogOpen.value = true
  await nextTick()
}

async function openSaveAsset(userId: number, original: StudioOriginal) {
  if (auth.user?.id !== userId) throw new Error('当前不能将原图存为长期资产。')
  if (!isSafeStudioOriginal(original)) throw new Error('原图定位无效或已过期，无法存为长期资产。')
  saveAssetSource.value = {
    source_kind: 'batch_image',
    source_id: original.batchId,
    item_id: original.itemId,
    image_index: original.index,
    title: `生图作品 · 第 ${original.index + 1} 张`,
  }
  await nextTick()
}

async function openPublishGallery(
  userId: number,
  original: StudioOriginal,
  meta?: { readonly prompt?: string; readonly model?: string },
) {
  if (auth.user?.id !== userId) throw new Error('当前不能发布该作品到画廊。')
  if (!isSafeStudioOriginal(original)) throw new Error('原图定位无效或已过期，无法发布到画廊。')
  const autoTitle = generatePromptShortTitle(meta?.prompt)
  galleryPublishSource.value = {
    sourceType: 'image_job',
    sourceId: `${original.batchId}:${original.itemId}:${original.index}`,
    mediaType: 'image',
    defaultTitle: autoTitle || `生图作品 · 第 ${original.index + 1} 张`,
    defaultChannel: 'image',
    model: meta?.model,
    promptPreview: meta?.prompt,
  }
  await nextTick()
}

function render() {
  const userId = auth.user?.id
  root?.render(userId ? createElement(Studio, {
    key: userId,
    userId,
    initialPrompt: libraryPromptSeed.value ?? undefined,
    characterHandoff: characterHandoff.value,
    onOpenLibrary: () => { void router.push('/library/skills') },
    onManageCharacters: () => { void router.push({ path: '/assets', query: { tab: 'characters' } }) },
    onAiGuide: () => aiGuide.value?.openDialog(),
    onToolsTarget: (element, original) => {
      toolTarget.value = element && original && auth.user?.id === userId ? { element, original, owner: userId } : null
    },
    onOpenMembership: () => { void router.push('/membership') },
    onVideo: videoEnabled.value ? (original: StudioOriginal) => openVideo(userId, original) : undefined,
    onCanvas: canvasEnabled.value ? (original: StudioOriginal) => openCanvas(userId, original) : undefined,
    onSaveAsset: (original: StudioOriginal) => openSaveAsset(userId, original),
    onPublishGallery: (original: StudioOriginal, meta?: { readonly prompt?: string; readonly model?: string }) => openPublishGallery(userId, original, meta),
  }) : null)
}
onMounted(() => {
  const consumed = consumeLibraryWorkbenchHandoff()
  libraryHandoff.value = consumed
  if (consumed?.prompt?.trim()) {
    librarySeedCounter += 1
    libraryPromptSeed.value = { text: consumed.prompt.trim(), key: librarySeedCounter, force: false }
    libraryAutoFilled.value = true
  }
  characterHandoff.value = consumeCharacterWorkbenchHandoff(['image', 'image_turnaround'])
  if (host.value) { root = createRoot(host.value); render() }
})
watch([() => auth.user?.id, videoEnabled, canvasEnabled], ([nextUser, , nextCanvas], [prevUser]) => {
  if (!nextCanvas || !nextUser || nextUser !== prevUser) closeCanvasDialog()
  if (nextUser !== prevUser) { quick.value = null; toolTarget.value = null }
  render()
}, { flush: 'sync' })
onBeforeUnmount(() => { closeCanvasDialog(); root?.unmount() })
</script>
