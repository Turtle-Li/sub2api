<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="cc-modal-backdrop cc-glass-backdrop"
      role="presentation"
      @click.self="emit('close')"
    >
      <div
        class="cc-modal-card cc-import-modal"
        role="dialog"
        aria-modal="true"
        aria-label="导入素材到当前画布"
        tabindex="-1"
        @keydown.esc.stop.prevent="emit('close')"
      >
        <div class="cc-modal-head">
          <div class="cc-import-tabs" role="tablist" aria-label="素材类型">
            <button
              type="button"
              role="tab"
              class="cc-import-tab"
              :aria-selected="activeTab === 'image'"
              @click="switchTab('image')"
            >
              生图原图
              <span v-if="imageItems.length" class="cc-import-tab-count">{{ imageItems.length }}</span>
            </button>
            <button
              type="button"
              role="tab"
              class="cc-import-tab"
              :aria-selected="activeTab === 'video'"
              @click="switchTab('video')"
            >
              视频成片
              <span v-if="videoItems.length" class="cc-import-tab-count">{{ videoItems.length }}</span>
            </button>
            <button
              type="button"
              role="tab"
              class="cc-import-tab"
              :aria-selected="activeTab === 'character'"
              data-testid="canvas-import-tab-character"
              @click="switchTab('character')"
            >
              IP 角色卡
              <span v-if="characterItems.length" class="cc-import-tab-count">{{ characterItems.length }}</span>
            </button>
          </div>
          <div class="cc-switcher-head-actions">
            <button
              type="button"
              class="cc-btn is-sm"
              :disabled="loading"
              @click="reloadCurrentTab"
            >
              刷新
            </button>
            <button
              type="button"
              class="cc-btn is-sm"
              aria-label="关闭导入弹窗"
              @click="emit('close')"
            >
              关闭
            </button>
          </div>
        </div>

        <div class="cc-switcher-search-bar">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" aria-hidden="true">
            <circle cx="11" cy="11" r="7" />
            <path d="m20 20-3.5-3.5" />
          </svg>
          <input
            ref="searchRef"
            v-model="query"
            type="search"
            class="cc-switcher-search-input"
            :placeholder="activeTab === 'image' ? '搜索原图提示词或模型…' : activeTab === 'video' ? '搜索视频模型或尺寸…' : '搜索角色名、@短名或定位…'"
            aria-label="搜索素材"
          />
        </div>

        <div v-if="loading" class="cc-import-status" role="status">
          正在读取{{ activeTab === 'image' ? '生图原图' : activeTab === 'video' ? '视频成片' : 'IP 角色卡' }}列表…
        </div>

        <div v-else-if="loadError" class="cc-import-status is-error" role="alert">
          <span>{{ loadError }}</span>
          <button type="button" class="cc-btn is-sm" @click="reloadCurrentTab">重试</button>
        </div>

        <!-- Image Gallery Grid -->
        <div v-else-if="activeTab === 'image'" class="cc-import-body">
          <div v-if="filteredImages.length" class="cc-import-grid" role="list" aria-label="可导入的生图原图">
            <button
              v-for="item in filteredImages"
              :key="item.key"
              type="button"
              class="cc-import-card"
              :disabled="busy"
              :title="item.title"
              @click="pickImage(item)"
            >
              <div class="cc-import-thumb">
                <img v-if="item.thumbUrl" :src="item.thumbUrl" :alt="item.title" loading="lazy" />
                <div v-else class="cc-import-thumb-fallback" aria-hidden="true">
                  <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6">
                    <rect x="3" y="3" width="18" height="18" rx="3" />
                    <circle cx="9" cy="9" r="1.8" />
                    <path d="m21 15-4.5-4.5a2 2 0 0 0-2.8 0L6 18" />
                  </svg>
                </div>
                <span class="cc-import-hover-cta">+ 加入画布</span>
              </div>
              <div class="cc-import-card-copy">
                <strong :title="item.title">{{ item.title }}</strong>
                <small :title="item.model">{{ item.model }}</small>
              </div>
            </button>
          </div>
          <div v-else class="cc-switcher-empty" role="status">
            <strong>{{ imageItems.length ? '没有匹配的原图' : '暂无可导入的生图原图' }}</strong>
            <p>{{ imageItems.length ? '试试更换关键词。' : '先去生图工作台生成图片，之后可直接在这里一键加入画布。' }}</p>
            <button type="button" class="cc-btn is-sm is-primary" @click="goToStudio('/image-studio')">
              前往生图工作台
            </button>
          </div>
        </div>

        <!-- Video Gallery Grid -->
        <div v-else-if="activeTab === 'video'" class="cc-import-body">
          <div v-if="filteredVideos.length" class="cc-import-grid is-video" role="list" aria-label="可导入的视频成片">
            <button
              v-for="job in filteredVideos"
              :key="job.id"
              type="button"
              class="cc-import-card is-video"
              :disabled="busy"
              :title="videoTitle(job)"
              @click="pickVideo(job)"
            >
              <div class="cc-import-thumb is-video">
                <div class="cc-import-video-badge" aria-hidden="true">
                  <svg width="22" height="22" viewBox="0 0 24 24" fill="currentColor">
                    <path d="M8 5.14v13.72a1 1 0 0 0 1.52.85l11.02-6.86a1 1 0 0 0 0-1.7L9.52 4.29A1 1 0 0 0 8 5.14Z" />
                  </svg>
                </div>
                <span v-if="job.seconds > 0" class="cc-mini-badge">{{ job.seconds }}s</span>
                <span class="cc-import-hover-cta">+ 加入画布</span>
              </div>
              <div class="cc-import-card-copy">
                <strong :title="videoTitle(job)">{{ videoTitle(job) }}</strong>
                <small :title="videoMeta(job)">{{ videoMeta(job) }}</small>
              </div>
            </button>
          </div>
          <div v-else class="cc-switcher-empty" role="status">
            <strong>{{ videoItems.length ? '没有匹配的视频成片' : '暂无可导入的已完成视频' }}</strong>
            <p>{{ videoItems.length ? '试试更换关键词。' : '在视频工作台完成生成后，可直接在此一键导入画布做尾帧续镜。' }}</p>
            <button type="button" class="cc-btn is-sm is-primary" @click="goToStudio('/video-studio')">
              前往视频工作台
            </button>
          </div>
        </div>

        <!-- Character Card Gallery Grid -->
        <div v-else class="cc-import-body" data-testid="canvas-import-characters-grid">
          <div v-if="filteredCharacters.length" class="cc-import-grid" role="list" aria-label="可导入的 IP 角色卡">
            <button
              v-for="item in filteredCharacters"
              :key="item.bundle.asset.id"
              type="button"
              class="cc-import-card"
              :disabled="busy"
              :title="item.bundle.appearance_prompt || item.bundle.asset.name"
              @click="pickCharacter(item.bundle)"
            >
              <div
                class="cc-import-thumb"
                :style="!item.thumbUrl ? { background: characterCoverGradient(item.bundle.asset.id + item.bundle.asset.name) } : undefined"
              >
                <img v-if="item.thumbUrl" :src="item.thumbUrl" :alt="item.bundle.asset.name" loading="lazy" />
                <div v-else class="cc-import-thumb-fallback" style="color: #fff; font-weight: 700; font-size: 1.1rem" aria-hidden="true">
                  {{ Array.from(item.bundle.asset.name || 'IP').slice(0, 2).join('') }}
                </div>
                <span class="cc-mini-badge">{{ item.bundle.completeness.score }}%</span>
                <span class="cc-import-hover-cta">+ 角色锚点</span>
              </div>
              <div class="cc-import-card-copy">
                <strong :title="item.bundle.asset.name">{{ item.bundle.asset.name }}</strong>
                <small>{{ item.bundle.mention_token || `@${item.bundle.handle}` }}<template v-if="item.bundle.role_title"> · {{ item.bundle.role_title }}</template></small>
              </div>
            </button>
          </div>
          <div v-else class="cc-switcher-empty" role="status">
            <strong>{{ characterItems.length ? '没有匹配的 IP 角色卡' : '暂无可用 IP 角色卡' }}</strong>
            <p>{{ characterItems.length ? '试试更换关键词。' : '先去数字资产中心创建或组装 IP 角色卡，即可在此一键加入画布作为角色锚点。' }}</p>
            <button type="button" class="cc-btn is-sm is-primary" @click="goToStudio('/assets?tab=characters')">
              前往 IP 角色卡中心
            </button>
          </div>
        </div>

        <footer class="cc-import-foot">
          <span class="cc-meta">{{ activeTab === 'character' ? '点击角色卡即作为「IP 角色锚点便签」加入当前画布' : '点击任意卡片即可直接加入当前画布' }}</span>
          <button
            type="button"
            class="cc-text-link"
            @click="goToStudio(activeTab === 'image' ? '/image-studio' : activeTab === 'video' ? '/video-studio' : '/assets?tab=characters')"
          >
            {{ activeTab === 'image' ? '去生图工作台新创作 →' : activeTab === 'video' ? '去视频工作台新创作 →' : '管理 IP 角色卡 →' }}
          </button>
        </footer>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { listKeys, studioWalletRoute, taskDisplay, type StudioWalletMode } from '@/features/image-studio/api'
import { workspaceAPI, type StudioOriginal } from '@/features/image-studio/workspaceAPI'
import { videoModelDisplayName, videoStudio, type VideoJob } from '@/features/video-studio/api'
import { digitalAssetAPI } from '@/api/digitalAsset'
import { characterCoverGradient } from '@/features/character-cards/handoff'
import type { CharacterCardBundle } from '@/types/digitalAsset'
import { formatBoardTime } from './screenModel'

interface ImportableImageItem {
  readonly key: string
  readonly title: string
  readonly model: string
  readonly original: StudioOriginal
  thumbUrl: string
}

interface ImportableCharacterItem {
  readonly bundle: CharacterCardBundle
  thumbUrl: string
}

const props = defineProps<{
  open: boolean
  initialTab: 'image' | 'video' | 'character'
  userId?: number
  busy?: boolean
}>()

const emit = defineEmits<{
  close: []
  importImage: [payload: { original: StudioOriginal; title: string }]
  importVideo: [payload: { videoId: string; title: string }]
  importCharacter: [bundle: CharacterCardBundle]
}>()

const router = useRouter()
const searchRef = ref<HTMLInputElement>()
const activeTab = ref<'image' | 'video' | 'character'>('image')
const query = ref('')
const loading = ref(false)
const loadError = ref('')
const imageItems = ref<ImportableImageItem[]>([])
const videoItems = ref<VideoJob[]>([])
const characterItems = ref<ImportableCharacterItem[]>([])
let activeController: AbortController | null = null
const createdBlobUrls = new Set<string>()

function clearBlobUrls() {
  for (const url of createdBlobUrls) {
    URL.revokeObjectURL(url)
  }
  createdBlobUrls.clear()
}

const filteredImages = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return imageItems.value
  return imageItems.value.filter(item => `${item.title} ${item.model}`.toLowerCase().includes(q))
})

const filteredVideos = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return videoItems.value
  return videoItems.value.filter(job =>
    `${videoTitle(job)} ${videoMeta(job)} ${job.id}`.toLowerCase().includes(q),
  )
})

const filteredCharacters = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return characterItems.value
  return characterItems.value.filter(({ bundle }) =>
    `${bundle.asset.name} ${bundle.handle} ${bundle.mention_token} ${bundle.role_title || ''} ${(bundle.style_tags || []).join(' ')}`
      .toLowerCase()
      .includes(q),
  )
})

function videoTitle(job: VideoJob): string {
  const name = videoModelDisplayName(job.model)
  const size = job.size ? ` · ${job.size.replace(/x/i, '×')}` : ''
  return `${name}${size}`
}

function videoMeta(job: VideoJob): string {
  const parts: string[] = []
  if (job.seconds > 0) parts.push(`${job.seconds}秒`)
  if (job.created_at) parts.push(formatBoardTime(job.created_at))
  return parts.join(' · ') || '已完成'
}

async function loadImages(signal: AbortSignal) {
  let walletMode: StudioWalletMode = 'legacy'
  const keys = await listKeys(signal, mode => { walletMode = mode })
  signal.throwIfAborted()
  const eligible = keys.filter(k => k.status === 'active' && !k.expired && k.has_history !== false)
  const walletRoutes = walletMode === 'legacy' ? [] : [studioWalletRoute]
  const routes = [...walletRoutes, ...eligible.map(k => k.id)]
  if (!routes.length) {
    imageItems.value = []
    return
  }
  const client = workspaceAPI(routes, signal, {
    modelKeys: routes,
    historyKeys: routes,
    userId: props.userId,
  })
  const page = await client.tasks('', { status: 'completed', search: '', root: '' })
  signal.throwIfAborted()
  const list: ImportableImageItem[] = []
  const taskMap = new Map<string, (typeof page.tasks)[number]>()
  for (const task of page.tasks) {
    if (!taskDisplay(task).canViewOutput) continue
    const locator = client.originalLocator(task, 0)
    if (!locator) continue
    const key = `${locator.route}:${locator.batchId}:${locator.itemId}:${locator.index}`
    const title = (task.item.prompt_preview || task.job.task_name || task.job.model || '生图原图').trim()
    const item = reactive<ImportableImageItem>({
      key,
      title,
      model: task.job.model,
      original: locator,
      thumbUrl: '',
    })
    list.push(item)
    taskMap.set(key, task)
  }
  imageItems.value = list
  // Load real thumbnails lazily without blocking list render
  for (const item of list.slice(0, 24)) {
    const task = taskMap.get(item.key)
    if (!task) continue
    void client.image(task, 0).then(blob => {
      if (signal.aborted) return
      const url = URL.createObjectURL(blob)
      createdBlobUrls.add(url)
      item.thumbUrl = url
    }).catch(() => {
      // Keep graceful fallback placeholder
    })
  }
}

async function loadVideos(signal: AbortSignal) {
  const page = await videoStudio.list(undefined, signal)
  signal.throwIfAborted()
  videoItems.value = (page.items || []).filter(job => job.status === 'completed')
}

async function loadCharacters(signal: AbortSignal) {
  const bundles = await digitalAssetAPI.listCharacters({ limit: 50 })
  signal.throwIfAborted()
  const rows = bundles.map(bundle => reactive<ImportableCharacterItem>({ bundle, thumbUrl: '' }))
  characterItems.value = rows
  for (const row of rows.slice(0, 24)) {
    const coverPath = row.bundle.cover_media?.content_path || row.bundle.reference_images?.[0]?.content_path
    if (!coverPath) continue
    void digitalAssetAPI
      .fetchAuthorizedBlobUrl(coverPath)
      .then(url => {
        if (signal.aborted) {
          URL.revokeObjectURL(url)
          return
        }
        createdBlobUrls.add(url)
        row.thumbUrl = url
      })
      .catch(() => {})
  }
}

async function reloadCurrentTab() {
  activeController?.abort()
  const controller = new AbortController()
  activeController = controller
  loading.value = true
  loadError.value = ''
  try {
    if (activeTab.value === 'image') {
      clearBlobUrls()
      await loadImages(controller.signal)
    } else if (activeTab.value === 'video') {
      await loadVideos(controller.signal)
    } else {
      clearBlobUrls()
      await loadCharacters(controller.signal)
    }
  } catch (err) {
    if (controller.signal.aborted) return
    loadError.value = err instanceof Error && err.message ? err.message : '读取素材列表失败，请重试。'
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}

function switchTab(tab: 'image' | 'video' | 'character') {
  if (activeTab.value === tab) return
  activeTab.value = tab
  query.value = ''
  void reloadCurrentTab()
}

function pickImage(item: ImportableImageItem) {
  emit('importImage', { original: item.original, title: item.title.slice(0, 60) })
  emit('close')
}

function pickVideo(job: VideoJob) {
  emit('importVideo', { videoId: job.id, title: videoTitle(job).slice(0, 60) })
  emit('close')
}

function pickCharacter(bundle: CharacterCardBundle) {
  emit('importCharacter', bundle)
  emit('close')
}

function goToStudio(path: string) {
  emit('close')
  void router.push(path)
}

watch(() => props.open, async isOpen => {
  if (!isOpen) {
    activeController?.abort()
    clearBlobUrls()
    return
  }
  activeTab.value = props.initialTab
  query.value = ''
  void reloadCurrentTab()
  await nextTick()
  searchRef.value?.focus()
})

onBeforeUnmount(() => {
  activeController?.abort()
  clearBlobUrls()
})
</script>
