<template>
  <div ref="rootEl" class="cc-mention-wrap" data-testid="character-mention-picker">
    <button
      type="button"
      class="cc-mention-trigger"
      :disabled="disabled"
      :aria-expanded="open"
      @click="toggleOpen"
    >
      <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
        <circle cx="12" cy="8" r="4" />
        <path d="M5 20a7 7 0 0 1 14 0" stroke-linecap="round" />
      </svg>
      <span>{{ buttonLabel }}</span>
    </button>

    <span v-if="activeCharacter" class="cc-mention-active-chip">
      <span>{{ activeCharacter.mention_token || `@${activeCharacter.handle || activeCharacter.asset.name}` }}</span>
      <span v-if="activeCharacter.voice?.name && mode === 'audio'" class="opacity-75">· {{ activeCharacter.voice.name }}</span>
      <button
        type="button"
        aria-label="清除已选角色"
        @click="clearActive"
      >×</button>
    </span>

    <span v-if="applying" class="text-[11px] text-teal-600 dark:text-teal-300">
      正在载入角色素材…
    </span>

    <div
      v-if="open"
      class="cc-mention-popover"
      role="dialog"
      aria-label="选择 IP 角色卡"
    >
      <div class="flex items-center justify-between gap-2">
        <input
          ref="searchInput"
          v-model.trim="query"
          type="search"
          class="cc-input"
          style="height: 32px; padding: 4px 10px; font-size: 12px"
          placeholder="搜索角色名 / @短名…"
          aria-label="搜索角色卡"
        />
        <button
          type="button"
          class="cc-slot-action"
          style="height: 30px; flex-shrink: 0"
          :disabled="loading"
          @click="loadCharacters(true)"
        >
          刷新
        </button>
      </div>

      <div v-if="loading && list.length === 0" class="py-6 text-center text-xs text-slate-400">
        正在读取角色卡…
      </div>

      <div v-else-if="error" class="rounded-xl bg-rose-50 px-3 py-2 text-xs text-rose-600 dark:bg-rose-500/10 dark:text-rose-300">
        {{ error }}
      </div>

      <div v-else-if="filtered.length === 0" class="py-5 text-center">
        <p class="text-xs font-medium text-slate-600 dark:text-slate-300">
          {{ list.length === 0 ? '暂无可用 IP 角色卡' : '未找到匹配的角色卡' }}
        </p>
        <p class="mt-1 text-[11px] text-slate-400">
          前往「个人数字资产」创建角色卡，即可在此一键 @召唤。
        </p>
        <RouterLink
          to="/assets?tab=characters"
          class="mt-2 inline-flex items-center rounded-full bg-teal-600 px-3 py-1 text-[11px] font-semibold text-white hover:bg-teal-500"
          @click="open = false"
        >
          管理角色卡 →
        </RouterLink>
      </div>

      <div v-else class="cc-mention-list" role="listbox" aria-label="可用角色卡">
        <button
          v-for="item in filtered"
          :key="item.asset.id"
          type="button"
          role="option"
          class="cc-mention-item"
          @click="pick(item)"
        >
          <span
            class="cc-mention-avatar"
            :style="!thumbs[item.asset.id] ? { background: characterCoverGradient(item.asset.id + item.asset.name) } : undefined"
          >
            <img v-if="thumbs[item.asset.id]" :src="thumbs[item.asset.id]" :alt="item.asset.name" />
            <span v-else>{{ Array.from(item.asset.name || 'IP').slice(0, 2).join('') }}</span>
          </span>
          <span class="cc-mention-meta">
            <span class="cc-mention-name">
              <span class="truncate">{{ item.asset.name }}</span>
              <span class="cc-mention-handle">{{ item.mention_token || `@${item.handle}` }}</span>
            </span>
            <span class="cc-mention-sub">
              {{ summarizeCapabilities(item) }}
            </span>
          </span>
        </button>
      </div>

      <div class="flex items-center justify-between border-t border-slate-200/70 pt-2 text-[11px] text-slate-400 dark:border-white/10">
        <span>点击即注入角色外观词{{ mode === 'audio' ? '与绑定声纹' : '与参考图' }}</span>
        <RouterLink
          to="/assets?tab=characters"
          class="font-semibold text-teal-600 hover:underline dark:text-teal-300"
          @click="open = false"
        >
          角色库 →
        </RouterLink>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { digitalAssetAPI } from '@/api/digitalAsset'
import type { CharacterCardBundle } from '@/types/digitalAsset'
import { characterCoverGradient } from './handoff'
import './characterStudio.css'

const props = withDefaults(
  defineProps<{
    mode?: 'video' | 'audio' | 'canvas' | 'digital_human' | 'breakdown'
    label?: string
    disabled?: boolean
    applying?: boolean
    activeCharacter?: CharacterCardBundle | null
  }>(),
  {
    mode: 'video',
    label: '',
    disabled: false,
    applying: false,
    activeCharacter: null,
  }
)

const emit = defineEmits<{
  (e: 'select', bundle: CharacterCardBundle): void
  (e: 'clear'): void
}>()

const rootEl = ref<HTMLElement | null>(null)
const searchInput = ref<HTMLInputElement | null>(null)
const open = ref(false)
const loading = ref(false)
const loadedOnce = ref(false)
const error = ref('')
const query = ref('')
const list = ref<CharacterCardBundle[]>([])
const thumbs = reactive<Record<string, string>>({})

const buttonLabel = computed(() => {
  if (props.label?.trim()) return props.label.trim()
  if (props.mode === 'audio') return '@ 按角色配音'
  if (props.mode === 'canvas') return '@ 注入角色'
  if (props.mode === 'digital_human') return '@ 选择角色出镜'
  if (props.mode === 'breakdown') return '@ 替换为 IP 角色'
  return '@ 召唤角色'
})

const filtered = computed(() => {
  const q = query.value.toLowerCase().replace(/^@+/, '')
  let items = list.value
  if (props.mode === 'audio') {
    items = [...items].sort((a, b) => Number(Boolean(b.voice?.accessible)) - Number(Boolean(a.voice?.accessible)))
  }
  if (!q) return items
  return items.filter(item =>
    [item.asset.name, item.handle, item.role_title || '', ...(item.style_tags || [])]
      .join(' ')
      .toLowerCase()
      .includes(q)
  )
})

function summarizeCapabilities(item: CharacterCardBundle): string {
  const badges: string[] = []
  if (item.reference_images?.length) badges.push(`${item.reference_images.length} 张参考图`)
  if (item.voice?.accessible && item.voice.name) badges.push(`声纹 ${item.voice.name}`)
  if (item.plate_video) badges.push('含底片视频')
  if (badges.length > 0) return badges.join(' · ')
  return item.role_title || item.appearance_prompt || '暂未绑定参考图或声纹'
}

async function hydrateThumbs(items: CharacterCardBundle[]) {
  for (const item of items.slice(0, 12)) {
    const media = item.cover_media || item.reference_images?.[0]
    if (!media || thumbs[item.asset.id]) continue
    try {
      const url = await digitalAssetAPI.fetchAuthorizedBlobUrl(media.content_path)
      if (url) thumbs[item.asset.id] = url
    } catch {
      // ignore preview error
    }
  }
}

async function loadCharacters(force = false) {
  if (loading.value || (loadedOnce.value && !force)) return
  loading.value = true
  error.value = ''
  try {
    const items = await digitalAssetAPI.listCharacters({ limit: 60 })
    list.value = items
    loadedOnce.value = true
    void hydrateThumbs(items)
  } catch (err: unknown) {
    error.value = err instanceof Error ? err.message : '加载角色卡失败'
  } finally {
    loading.value = false
  }
}

async function toggleOpen() {
  if (props.disabled) return
  open.value = !open.value
  if (open.value) {
    void loadCharacters(false)
    await nextTick()
    searchInput.value?.focus()
  }
}

function pick(item: CharacterCardBundle) {
  open.value = false
  emit('select', item)
}

function clearActive() {
  emit('clear')
}

function handleDocumentClick(e: MouseEvent) {
  if (!open.value) return
  if (rootEl.value && !rootEl.value.contains(e.target as Node)) {
    open.value = false
  }
}

function handleKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && open.value) open.value = false
}

onMounted(() => {
  document.addEventListener('mousedown', handleDocumentClick)
  window.addEventListener('keydown', handleKeydown)
})

onBeforeUnmount(() => {
  document.removeEventListener('mousedown', handleDocumentClick)
  window.removeEventListener('keydown', handleKeydown)
  for (const url of Object.values(thumbs)) {
    URL.revokeObjectURL(url)
  }
})
</script>
