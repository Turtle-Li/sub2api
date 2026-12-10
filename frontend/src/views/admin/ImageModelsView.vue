<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import ImageGroupSettings from './imageModels/ImageGroupSettings.vue'
import ImageGroupModels from './imageModels/ImageGroupModels.vue'
import ImageGroupAccounts from './imageModels/ImageGroupAccounts.vue'
import ImageModelDirectory from './imageModels/ImageModelDirectory.vue'
import ImageStudioWalletGroup from './imageModels/ImageStudioWalletGroup.vue'
import MediaModelDirectory from './imageModels/MediaModelDirectory.vue'
import DirectorModelDirectory from './imageModels/DirectorModelDirectory.vue'
import AudioVoiceSlotPanel from './imageModels/AudioVoiceSlotPanel.vue'
import MediaStudioGuideDialog from './imageModels/MediaStudioGuideDialog.vue'
import { useImageGroup } from './imageModels/useImageGroup'
const { t } = useI18n()
const { groups, imageGroups, group, draft, catalogue, selectedId, loading, saving, error, saved, dirty,
  select, save, loadGroups, refreshCatalogue } = useImageGroup({ autoSelect: false })
const activeTab = ref<'image' | 'video' | 'director' | 'audio'>('image')
const videoVisited = ref(false)
const directorVisited = ref(false)
const audioVisited = ref(false)
const guideDialogOpen = ref(false)
const guideDialogKind = ref<'image' | 'video'>('image')
const guideDialogRef = ref<InstanceType<typeof MediaStudioGuideDialog> | null>(null)
const selectedModel = ref('')
const revision = ref(0)
const imageRefreshToken = ref(0)
const advancedOpen = ref(false)
const advancedVisited = ref(false)
const configuration = ref<HTMLElement | null>(null)
const imageDirectoryRef = ref<InstanceType<typeof MediaModelDirectory> | null>(null)
const videoDirectoryRef = ref<InstanceType<typeof MediaModelDirectory> | null>(null)
const directorDirectoryRef = ref<InstanceType<typeof DirectorModelDirectory> | null>(null)
const audioSlotPanelRef = ref<InstanceType<typeof AudioVoiceSlotPanel> | null>(null)
function selectTab(tab: 'image' | 'video' | 'director' | 'audio') {
  activeTab.value = tab
  if (tab === 'video') videoVisited.value = true
  if (tab === 'director') directorVisited.value = true
  if (tab === 'audio') audioVisited.value = true
}
function openGuideDialog(kind: 'image' | 'video') {
  guideDialogKind.value = kind
  guideDialogOpen.value = true
}
function toggleAdvanced(event: Event) {
  if (event.target === event.currentTarget && event.currentTarget instanceof HTMLDetailsElement) {
    advancedOpen.value = event.currentTarget.open
    if (advancedOpen.value) advancedVisited.value = true
  }
}
function walletGroupChanged() {
  imageRefreshToken.value++
}
async function configure(id: number, model: string) {
  if (!canLeave()) return
  advancedOpen.value = true
  selectedModel.value = model
  await select(id)
  await nextTick()
  configuration.value?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}
async function saveConfiguration() {
  await save()
  if (saved.value) {
    revision.value++
    imageRefreshToken.value++
  }
}
async function accountChanged() {
  await refreshCatalogue()
  revision.value++
  imageRefreshToken.value++
}
function canLeave() {
  return !saving.value && (!dirty.value || window.confirm(t('admin.imageModels.discard')))
}
function canLeaveDirectory(directory: { canLeave?: () => boolean } | null): boolean {
  return directory?.canLeave?.() ?? true
}
function changeGroup(event: Event) {
  if (!(event.target instanceof HTMLSelectElement)) return
  const id = Number(event.target.value)
  if (canLeave()) void select(id)
  else event.target.value = String(selectedId.value)
}
function reload() {
  if (!canLeave() || imageDirectoryRef.value?.reload() === false) return
  revision.value++
  if (selectedId.value !== null) void select(selectedId.value)
  else void loadGroups()
}
onBeforeRouteLeave(
  () =>
    canLeave() &&
    canLeaveDirectory(imageDirectoryRef.value) &&
    canLeaveDirectory(videoDirectoryRef.value) &&
    canLeaveDirectory(directorDirectoryRef.value) &&
    (!guideDialogRef.value?.hasDraft() || window.confirm(t('admin.imageModels.discard'))),
)
function protectMediaDraft(event: BeforeUnloadEvent) {
  if (
    imageDirectoryRef.value?.hasDraft() ||
    videoDirectoryRef.value?.hasDraft() ||
    directorDirectoryRef.value?.hasDraft() ||
    guideDialogRef.value?.hasDraft()
  ) {
    event.preventDefault()
    event.returnValue = ''
  }
}
onMounted(() => window.addEventListener('beforeunload', protectMediaDraft))
onBeforeUnmount(() => window.removeEventListener('beforeunload', protectMediaDraft))
</script>

<template>
  <AppLayout>
    <div class="mx-auto max-w-6xl space-y-6 text-gray-900 dark:text-gray-100">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="space-y-2">
          <p class="text-sm text-gray-500 dark:text-gray-400">统一管理各平台的生图、视频、AI 导演与语音声纹槽位。</p>
          <div class="flex flex-wrap gap-2" role="group" aria-label="媒体模型类型">
            <button
              type="button"
              :class="activeTab === 'image' ? 'btn btn-primary' : 'btn btn-secondary'"
              :aria-pressed="activeTab === 'image'"
              @click="selectTab('image')"
            >
              生图
            </button>
            <button
              type="button"
              :class="activeTab === 'video' ? 'btn btn-primary' : 'btn btn-secondary'"
              :aria-pressed="activeTab === 'video'"
              @click="selectTab('video')"
            >
              视频
            </button>
            <button
              type="button"
              :class="activeTab === 'director' ? 'btn btn-primary' : 'btn btn-secondary'"
              :aria-pressed="activeTab === 'director'"
              @click="selectTab('director')"
            >
              AI 导演
            </button>
            <button
              type="button"
              data-testid="tab-audio-voice"
              :class="activeTab === 'audio' ? 'btn btn-primary' : 'btn btn-secondary'"
              :aria-pressed="activeTab === 'audio'"
              @click="selectTab('audio')"
            >
              语音 / 声纹
            </button>
          </div>
        </div>
        <div v-show="activeTab === 'image'" :hidden="activeTab !== 'image'" class="flex w-full flex-wrap gap-3 sm:w-auto">
          <button type="button" class="btn btn-secondary" :disabled="loading || saving" @click="reload">{{ t('common.refresh') }}</button>
          <button type="button" class="btn btn-secondary" @click="openGuideDialog('image')">编辑 AI 指南</button>
          <RouterLink to="/admin/groups" class="btn btn-secondary">{{ t('admin.imageModels.manageGroups') }}</RouterLink>
          <RouterLink to="/image-studio" class="btn btn-secondary">{{ t('admin.imageModels.openStudio') }}</RouterLink>
        </div>
        <div v-show="activeTab === 'video'" :hidden="activeTab !== 'video'" class="flex w-full flex-wrap gap-3 sm:w-auto">
          <button type="button" class="btn btn-secondary" @click="openGuideDialog('video')">编辑 AI 指南</button>
          <RouterLink to="/admin/groups" class="btn btn-secondary">{{ t('admin.imageModels.manageGroups') }}</RouterLink>
          <RouterLink to="/video-studio" class="btn btn-secondary">打开视频工作台</RouterLink>
        </div>
        <div v-show="activeTab === 'director'" :hidden="activeTab !== 'director'" class="flex w-full flex-wrap gap-3 sm:w-auto">
          <RouterLink to="/admin/groups" class="btn btn-secondary">{{ t('admin.imageModels.manageGroups') }}</RouterLink>
          <RouterLink to="/creative-canvas" class="btn btn-secondary">打开创作画布</RouterLink>
        </div>
        <div v-show="activeTab === 'audio'" :hidden="activeTab !== 'audio'" class="flex w-full flex-wrap gap-3 sm:w-auto">
          <button type="button" class="btn btn-secondary" @click="audioSlotPanelRef?.reload()">{{ t('common.refresh') }}</button>
          <RouterLink to="/admin/membership" class="btn btn-secondary">会员声纹上限</RouterLink>
          <RouterLink to="/admin/accounts" class="btn btn-secondary">管理上游账号</RouterLink>
        </div>
      </div>
      <div v-show="activeTab === 'image'" :hidden="activeTab !== 'image'" class="space-y-6">
        <MediaModelDirectory
          ref="imageDirectoryRef"
          kind="image"
          :refresh-token="imageRefreshToken"
          @policy-snapshot="videoDirectoryRef?.applyPolicySnapshot($event)"
        />
        <details
          class="rounded-xl border border-gray-200 bg-gray-50/50 p-4 dark:border-dark-600 dark:bg-dark-900/40 sm:p-5"
          :open="advancedOpen"
          @toggle="toggleAdvanced"
        >
          <summary class="cursor-pointer select-none text-sm font-semibold text-gray-900 dark:text-gray-100">
            高级配置：钱包绑定、分组目录与账号
          </summary>
          <div class="mt-4 space-y-6">
            <template v-if="advancedVisited">
              <ImageStudioWalletGroup :groups="groups" @changed="walletGroupChanged" />
              <ImageModelDirectory :groups="groups" :revision="revision" @configure="configure" />
            </template>
            <p v-if="error" role="alert" class="rounded-lg bg-red-50 p-4 text-sm text-red-700 dark:bg-red-900/20 dark:text-red-300">{{ error }}</p>
            <p v-if="loading" role="status" class="py-12 text-center text-sm text-gray-500">{{ t('common.loading') }}</p>
            <p v-else-if="!imageGroups.length && !error" class="card p-8 text-center text-sm text-gray-500">{{ t('admin.imageModels.noGroups') }}</p>
            <template v-else-if="group && draft && catalogue">
              <section ref="configuration" class="scroll-mt-24 space-y-4">
                <div class="flex flex-wrap items-start justify-between gap-3"><div><h2 class="text-lg font-semibold">{{ selectedModel || t('admin.imageModels.models') }}</h2><p class="mt-1 text-sm text-gray-500 dark:text-gray-400">当前配置来源：{{ group.name }}。价格与权限沿用此通道现有计费。</p></div><button type="button" class="btn btn-secondary" :disabled="saving" @click="() => { if (canLeave()) { selectedId = null; group = null; draft = null; catalogue = null } }">收起配置</button></div>
                <form class="card p-5 sm:p-6" @submit.prevent="saveConfiguration">
                  <fieldset :disabled="saving" class="min-w-0 space-y-6">
                    <p class="rounded-lg bg-amber-50 p-3 text-sm text-amber-900 dark:bg-amber-900/20 dark:text-amber-200">此处是通道的默认分辨率价格。工作台的余额计费只使用对应分组里逐模型配置的图片价格。</p>
                    <ImageGroupSettings v-model="draft" :platform="group.platform" :rate="group.rate_multiplier" />
                    <details class="rounded-lg border border-gray-200 p-4 dark:border-dark-600"><summary class="cursor-pointer text-sm font-medium">高级：内部分组路由与模型规则</summary><label class="mt-4 block max-w-sm space-y-2 text-sm"><span>{{ t('admin.imageModels.selectGroup') }}</span><select :value="selectedId" class="input" :disabled="saving || !imageGroups.length" @change="changeGroup"><option v-for="item in imageGroups.filter(item => item.allow_image_generation || item.allow_batch_image_generation || item.id === selectedId)" :key="item.id" :value="item.id">{{ item.name }} · {{ item.platform }}{{ item.status === 'inactive' ? ` · ${t('admin.imageModels.inactive')}` : '' }}</option></select></label><ImageGroupModels v-model="draft" :catalogue="catalogue" :dirty="dirty" /></details>
                    <div class="flex flex-wrap items-center justify-between gap-3 border-t border-gray-200 pt-5 dark:border-dark-600">
                      <p role="status" class="text-sm" :class="dirty ? 'text-amber-700 dark:text-amber-300' : 'text-gray-500 dark:text-gray-400'">
                        {{ t(dirty ? 'admin.imageModels.unsaved' : saved ? 'admin.imageModels.saved' : 'admin.imageModels.currentSettings') }}
                      </p>
                      <button type="submit" class="btn btn-primary" :disabled="saving || !dirty">{{ t(saving ? 'common.saving' : 'admin.imageModels.save') }}</button>
                    </div>
                  </fieldset>
                </form>
                <div class="card p-5 sm:p-6">
                  <ImageGroupAccounts :key="group.id" :group-id="group.id" :groups="groups" :candidates="catalogue.candidates" @changed="accountChanged" />
                </div>
              </section>
            </template>
          </div>
        </details>
      </div>
      <MediaModelDirectory
        v-if="videoVisited"
        v-show="activeTab === 'video'"
        ref="videoDirectoryRef"
        kind="video"
        :hidden="activeTab !== 'video'"
        @policy-snapshot="imageDirectoryRef?.applyPolicySnapshot($event)"
      />
      <DirectorModelDirectory
        v-if="directorVisited"
        v-show="activeTab === 'director'"
        ref="directorDirectoryRef"
        :hidden="activeTab !== 'director'"
      />
      <AudioVoiceSlotPanel
        v-if="audioVisited"
        v-show="activeTab === 'audio'"
        ref="audioSlotPanelRef"
        :hidden="activeTab !== 'audio'"
      />
      <MediaStudioGuideDialog
        v-if="guideDialogOpen"
        ref="guideDialogRef"
        :show="guideDialogOpen"
        :initial-kind="guideDialogKind"
        @close="guideDialogOpen = false"
      />
    </div>
  </AppLayout>
</template>
