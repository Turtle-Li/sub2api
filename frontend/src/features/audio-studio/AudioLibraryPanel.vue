<template>
  <section class="as-stage" aria-label="音频作品与声纹列表">
    <!-- Voice Library View when on Voice Clone tab -->
    <template v-if="activeTab === 'voice'">
      <div class="as-stage-toolbar">
        <div class="as-filter-tabs">
          <button
            v-if="railCollapsed"
            type="button"
            class="as-expand-rail-btn"
            @click="emit('expandRail')"
          >
            展开克隆栏
          </button>
          <strong style="font-size: 14.5px">我的声纹库（{{ voices.length }}）</strong>
          <span class="as-field-meta">点击任意声纹可直接跳回配音工作台选用</span>
        </div>
        <button type="button" class="as-btn is-sm" :disabled="voicesLoading" @click="emit('refreshVoices')">
          {{ voicesLoading ? '刷新中…' : '刷新列表' }}
        </button>
      </div>

      <div v-if="voicesLoading && voices.length === 0" class="as-empty">
        <strong>正在读取声纹档案…</strong>
      </div>
      <div v-else-if="voices.length === 0" class="as-empty">
        <strong>还没有自定义声纹</strong>
        <p>在左侧上传 10–30 秒清晰人声样本（或直接用麦克风录制），几秒即可建档专属音色并复用于 TTS 配音与数字人口播。</p>
      </div>
      <div v-else class="as-voice-grid">
        <article v-for="voice in voices" :key="resolveCustomVoiceId(voice)" class="as-voice-card">
          <div class="as-voice-card-top">
            <div style="min-width: 0; flex: 1">
              <template v-if="editingVoiceId === resolveCustomVoiceId(voice)">
                <input
                  v-model.trim="editingName"
                  type="text"
                  maxlength="64"
                  class="as-input"
                  style="height: 30px; margin-bottom: 6px"
                  @keyup.enter="saveRename(voice)"
                />
                <div class="as-chip-row">
                  <button type="button" class="as-btn is-sm" :disabled="renaming || !editingName" @click="saveRename(voice)">
                    {{ renaming ? '保存中…' : '保存' }}
                  </button>
                  <button type="button" class="as-btn is-sm" @click="cancelRename">取消</button>
                </div>
              </template>
              <template v-else>
                <h3 class="as-voice-name">{{ resolveCustomVoiceName(voice) }}</h3>
                <div class="as-chip-row" style="margin-top: 5px">
                  <span class="as-badge is-accent">{{ scopeLabel(voice.owner_scope) }}</span>
                  <span v-if="voice.language" class="as-badge">{{ voice.language.toUpperCase() }}</span>
                  <span v-if="voice.target_model" class="as-badge">{{ voice.target_model }}</span>
                </div>
              </template>
            </div>
          </div>

          <p v-if="voice.description" class="as-voice-desc">{{ voice.description }}</p>
          <p v-else class="as-voice-desc">ID: <code>{{ resolveCustomVoiceId(voice) }}</code></p>

          <div class="as-voice-actions">
            <button type="button" class="as-btn is-sm" @click="emit('useVoice', resolveCustomVoiceId(voice))">
              去配音使用
            </button>
            <button
              v-if="canEditVoice(voice) && editingVoiceId !== resolveCustomVoiceId(voice)"
              type="button"
              class="as-btn is-sm"
              @click="startRename(voice)"
            >
              重命名
            </button>
            <button
              v-if="canDeleteVoice(voice)"
              type="button"
              class="as-btn is-sm is-danger"
              :disabled="deletingVoiceId === resolveCustomVoiceId(voice)"
              @click="confirmDeleteVoice(voice)"
            >
              {{ deletingVoiceId === resolveCustomVoiceId(voice) ? '删除中…' : '删除' }}
            </button>
          </div>
        </article>
      </div>
    </template>

    <!-- Audio Asset Library View when on TTS / Music tab -->
    <template v-else>
      <div class="as-stage-toolbar">
        <div class="as-filter-tabs" role="tablist" aria-label="音频筛选">
          <button
            v-if="railCollapsed"
            type="button"
            class="as-expand-rail-btn"
            @click="emit('expandRail')"
          >
            展开创作栏
          </button>
          <button
            v-for="tab in filterTabs"
            :key="tab.id"
            type="button"
            role="tab"
            class="as-chip"
            :class="{ 'is-active': filter === tab.id }"
            :aria-selected="filter === tab.id"
            @click="filter = tab.id"
          >
            {{ tab.label }}（{{ tab.count }}）
          </button>
        </div>

        <div class="as-search-wrap">
          <input
            v-model.trim="query"
            type="search"
            class="as-search-input"
            placeholder="搜索标题、模型、歌词…"
            aria-label="搜索音频作品"
          />
          <label class="as-btn is-sm" style="cursor: pointer">
            <input
              type="file"
              accept="audio/*,.mp3,.wav,.m4a,.ogg,.flac"
              style="display: none"
              :disabled="uploading"
              @change="onUploadLocalAudio"
            />
            {{ uploading ? '上传中…' : '上传音频' }}
          </label>
          <button type="button" class="as-btn is-sm" :disabled="assetsLoading" @click="emit('refreshAssets')">
            {{ assetsLoading ? '刷新中…' : '刷新' }}
          </button>
        </div>
      </div>

      <div v-if="uploadError" class="as-alert is-error" role="alert">{{ uploadError }}</div>

      <div v-if="assetsLoading && groupedEntries.length === 0" class="as-empty">
        <strong>正在加载音频作品库…</strong>
      </div>

      <div v-else-if="filteredEntries.length === 0" class="as-empty">
        <strong>{{ query ? '没有匹配的音频作品' : '音频库还是空的' }}</strong>
        <p>
          {{
            query
              ? '换个关键词试试，或切回「全部」查看历史记录。'
              : '在左侧输入文案合成配音、用场景标签生成专属 BGM，或切到「AI 完整写歌」创作带人声演唱的完整歌曲。'
          }}
        </p>
      </div>

      <div v-else class="as-track-list">
        <article
          v-for="entry in filteredEntries"
          :key="entry.key"
          class="as-track-card"
          :class="{ 'is-playing': playingAssetId === activeAsset(entry).id }"
        >
          <div class="as-track-main">
            <button
              type="button"
              class="as-play-circle"
              :class="{ 'is-playing': playingAssetId === activeAsset(entry).id && isPlaying }"
              :disabled="activeAsset(entry).status !== 'completed'"
              :aria-label="playingAssetId === activeAsset(entry).id && isPlaying ? '暂停播放' : '试听音频'"
              @click="emit('togglePlay', activeAsset(entry))"
            >
              <svg v-if="playingAssetId === activeAsset(entry).id && isPlaying" width="16" height="16" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
                <rect x="6" y="5" width="4" height="14" rx="1" /><rect x="14" y="5" width="4" height="14" rx="1" />
              </svg>
              <svg v-else width="16" height="16" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
                <path d="M8 5.5v13l11-6.5-11-6.5z" />
              </svg>
            </button>

            <div class="as-track-info">
              <div class="as-track-title-row">
                <h3 class="as-track-title">{{ activeAsset(entry).title || '未命名音频' }}</h3>
                <span class="as-badge" :class="trackBadgeClass(activeAsset(entry))">
                  {{ trackBadgeLabel(activeAsset(entry)) }}
                </span>
                <span v-if="activeAsset(entry).metadata?.vocal_gender" class="as-badge">
                  {{ activeAsset(entry).metadata?.vocal_gender === 'f' ? '女声' : '男声' }}
                </span>
                <span
                  v-if="activeAsset(entry).metadata?.preset_tag && BGM_PRESET_TAG_LABELS[activeAsset(entry).metadata!.preset_tag!]"
                  class="as-badge"
                >
                  {{ BGM_PRESET_TAG_LABELS[activeAsset(entry).metadata!.preset_tag!] }}
                </span>
                <span v-if="activeAsset(entry).status === 'processing' || activeAsset(entry).status === 'pending'" class="as-badge is-live">
                  生成中…
                </span>
                <span v-else-if="activeAsset(entry).status === 'failed'" class="as-badge" style="color: #dc2626">
                  生成失败
                </span>
              </div>

              <div class="as-track-meta">
                <span v-if="activeAsset(entry).duration_ms">{{ formatAudioDuration(activeAsset(entry).duration_ms) }}</span>
                <span v-if="activeAsset(entry).model">{{ activeAsset(entry).model }}</span>
                <span v-if="activeAsset(entry).metadata?.voice_name">音色：{{ activeAsset(entry).metadata?.voice_name }}</span>
                <span v-if="activeAsset(entry).byte_size">{{ formatBytes(activeAsset(entry).byte_size) }}</span>
                <span>{{ formatTime(activeAsset(entry).created_at) }}</span>
              </div>
            </div>

            <div class="as-track-actions">
              <div v-if="entry.isDualTake && entry.takeB" class="as-ab-switch" role="group" aria-label="双版切换">
                <button
                  type="button"
                  class="as-ab-btn"
                  :class="{ 'is-active': activeAsset(entry).id === entry.takeA.id }"
                  @click="selectTake(entry.key, 'A')"
                >
                  A 版
                </button>
                <button
                  type="button"
                  class="as-ab-btn"
                  :class="{ 'is-active': activeAsset(entry).id === entry.takeB.id }"
                  @click="selectTake(entry.key, 'B')"
                >
                  B 版
                </button>
              </div>

              <button
                v-if="hasLyricsOrText(activeAsset(entry))"
                type="button"
                class="as-btn is-sm"
                @click="toggleExpandText(activeAsset(entry).id)"
              >
                {{ expandedTextIds.has(activeAsset(entry).id) ? '收起文本' : activeAsset(entry).metadata?.lyrics ? '歌词' : '文案' }}
              </button>

              <button
                v-if="activeAsset(entry).status === 'completed'"
                type="button"
                class="as-btn is-sm"
                @click="emit('downloadAsset', activeAsset(entry))"
              >
                下载
              </button>

              <button
                v-if="activeAsset(entry).status === 'completed'"
                type="button"
                class="as-btn is-sm"
                @click="emit('savePersistent', activeAsset(entry))"
              >
                存长期资产
              </button>

              <button
                v-if="activeAsset(entry).status !== 'processing' && activeAsset(entry).status !== 'pending'"
                type="button"
                class="as-btn is-sm is-danger"
                @click="emit('deleteAsset', activeAsset(entry))"
              >
                删除
              </button>
            </div>
          </div>

          <!-- Real energy waveform bar when available -->
          <div v-if="waveformBars(activeAsset(entry)).length > 0" class="as-waveform" aria-hidden="true">
            <span
              v-for="(bar, idx) in waveformBars(activeAsset(entry))"
              :key="idx"
              class="as-wave-bar"
              :class="{
                'is-hot': bar.hot,
                'is-elapsed': playingAssetId === activeAsset(entry).id && idx / waveformBars(activeAsset(entry)).length <= playProgress,
              }"
              :style="{ height: `${bar.pct}%` }"
            />
          </div>

          <div v-if="activeAsset(entry).status === 'failed' && activeAsset(entry).error_message" class="as-alert is-error">
            {{ activeAsset(entry).error_message }}
          </div>

          <div v-if="expandedTextIds.has(activeAsset(entry).id) && hasLyricsOrText(activeAsset(entry))" class="as-lyrics-box">
            {{ activeAsset(entry).metadata?.lyrics || activeAsset(entry).metadata?.text }}
          </div>
        </article>
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import {
  audioStudioApi,
  BGM_PRESET_TAG_LABELS,
  formatAudioDuration,
  groupBgmAssetsByBatch,
  type CanvasAudioAsset,
  type GroupedBgmAssetEntry,
} from '@/features/creative-canvas/audioApi'
import { getApiErrorMessage } from '@/features/creative-canvas/api'
import {
  customVoiceStudioApi,
  resolveCustomVoiceId,
  resolveCustomVoiceName,
  type CustomVoiceRecord,
} from './voiceApi'

const props = defineProps<{
  activeTab: 'tts' | 'music' | 'voice'
  assets: readonly CanvasAudioAsset[]
  assetsLoading: boolean
  voices: readonly CustomVoiceRecord[]
  voicesLoading: boolean
  playingAssetId: string | null
  isPlaying: boolean
  playProgress: number
  railCollapsed: boolean
}>()

const emit = defineEmits<{
  togglePlay: [asset: CanvasAudioAsset]
  downloadAsset: [asset: CanvasAudioAsset]
  savePersistent: [asset: CanvasAudioAsset]
  deleteAsset: [asset: CanvasAudioAsset]
  uploadedAsset: [asset: CanvasAudioAsset]
  refreshAssets: []
  refreshVoices: []
  useVoice: [voiceId: string]
  expandRail: []
}>()

type FilterKind = 'all' | 'tts' | 'song' | 'bgm' | 'upload'
const filter = ref<FilterKind>('all')
const query = ref('')
const uploading = ref(false)
const uploadError = ref('')
const selectedTakes = reactive<Record<string, 'A' | 'B'>>({})
const expandedTextIds = reactive(new Set<string>())

// Voice edit/delete state
const editingVoiceId = ref('')
const editingName = ref('')
const renaming = ref(false)
const deletingVoiceId = ref('')

const groupedEntries = computed(() => groupBgmAssetsByBatch(props.assets))

function isVocalSong(a: CanvasAudioAsset): boolean {
  return a.source === 'ai_bgm_generated' && a.metadata?.instrumental === false
}

function activeAsset(entry: GroupedBgmAssetEntry): CanvasAudioAsset {
  if (entry.isDualTake && entry.takeB && selectedTakes[entry.key] === 'B') {
    return entry.takeB
  }
  return entry.takeA
}

function selectTake(key: string, label: 'A' | 'B') {
  selectedTakes[key] = label
}

const filterTabs = computed(() => {
  const list = groupedEntries.value
  return [
    { id: 'all' as const, label: '全部', count: list.length },
    { id: 'tts' as const, label: '配音 TTS', count: list.filter(e => e.primary.kind === 'tts').length },
    { id: 'song' as const, label: 'AI 歌曲', count: list.filter(e => isVocalSong(e.primary)).length },
    { id: 'bgm' as const, label: '纯音乐 BGM', count: list.filter(e => e.primary.kind === 'bgm' && !isVocalSong(e.primary)).length },
    { id: 'upload' as const, label: '上传素材', count: list.filter(e => e.primary.source === 'user_upload').length },
  ]
})

const filteredEntries = computed(() => {
  const q = query.value.toLowerCase()
  return groupedEntries.value.filter((entry) => {
    const a = activeAsset(entry)
    if (filter.value === 'tts' && a.kind !== 'tts') return false
    if (filter.value === 'song' && !isVocalSong(a)) return false
    if (filter.value === 'bgm' && !(a.kind === 'bgm' && !isVocalSong(a))) return false
    if (filter.value === 'upload' && a.source !== 'user_upload') return false
    if (!q) return true
    const hay = [
      a.title,
      a.model,
      a.metadata?.voice_name,
      a.metadata?.prompt,
      a.metadata?.lyrics,
      a.metadata?.text,
    ]
      .filter(Boolean)
      .join(' ')
      .toLowerCase()
    return hay.includes(q)
  })
})

function trackBadgeLabel(a: CanvasAudioAsset): string {
  if (a.kind === 'tts') return 'TTS 配音'
  if (isVocalSong(a)) return 'AI 人声歌曲'
  if (a.source === 'ai_bgm_generated') return 'AI 纯音乐'
  if (a.source === 'user_upload') return '本地上传'
  return '音频'
}

function trackBadgeClass(a: CanvasAudioAsset): string {
  if (isVocalSong(a)) return 'is-song'
  if (a.kind === 'tts' || a.source === 'ai_bgm_generated') return 'is-accent'
  return ''
}

function hasLyricsOrText(a: CanvasAudioAsset): boolean {
  return Boolean(a.metadata?.lyrics?.trim() || a.metadata?.text?.trim())
}

function toggleExpandText(id: string) {
  if (expandedTextIds.has(id)) expandedTextIds.delete(id)
  else expandedTextIds.add(id)
}

function waveformBars(a: CanvasAudioAsset): Array<{ pct: number; hot: boolean }> {
  const curve = a.metadata?.energy_curve
  if (!Array.isArray(curve) || curve.length === 0) return []
  const target = 40
  const step = Math.max(1, curve.length / target)
  const bars: Array<{ pct: number; hot: boolean }> = []
  for (let i = 0; i < target; i++) {
    const raw = curve[Math.min(curve.length - 1, Math.floor(i * step))] ?? 0.2
    const norm = Math.max(0.14, Math.min(1, Number.isFinite(raw) ? raw : 0.2))
    bars.push({ pct: Math.round(norm * 100), hot: norm >= 0.78 })
  }
  return bars
}

function formatBytes(bytes: number): string {
  if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
  return `${Math.max(1, Math.round(bytes / 1024))} KB`
}

function formatTime(iso: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const mm = String(d.getMonth() + 1).padStart(2, '0')
  const dd = String(d.getDate()).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  const mi = String(d.getMinutes()).padStart(2, '0')
  return `${mm}-${dd} ${hh}:${mi}`
}

async function onUploadLocalAudio(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  uploading.value = true
  uploadError.value = ''
  try {
    const asset = await audioStudioApi.uploadAudio(file, {
      kind: 'upload',
      title: file.name.replace(/\.[^.]+$/, ''),
    })
    emit('uploadedAsset', asset)
  } catch (err) {
    uploadError.value = getApiErrorMessage(err, '音频上传失败，请检查文件格式与大小上限')
  } finally {
    uploading.value = false
  }
}

function scopeLabel(scope?: string): string {
  if (scope === 'team') return '团队自有'
  if (scope === 'team_shared') return '成员共享'
  return '个人声纹'
}

function canEditVoice(voice: CustomVoiceRecord): boolean {
  return voice.owner_scope !== 'team_shared'
}

function canDeleteVoice(voice: CustomVoiceRecord): boolean {
  return !voice.owner_scope || voice.owner_scope === 'personal'
}

function startRename(voice: CustomVoiceRecord) {
  editingVoiceId.value = resolveCustomVoiceId(voice)
  editingName.value = resolveCustomVoiceName(voice)
}

function cancelRename() {
  editingVoiceId.value = ''
  editingName.value = ''
}

async function saveRename(voice: CustomVoiceRecord) {
  const id = resolveCustomVoiceId(voice)
  if (!id || !editingName.value.trim() || renaming.value) return
  renaming.value = true
  try {
    await customVoiceStudioApi.update(id, { name: editingName.value.trim() })
    cancelRename()
    emit('refreshVoices')
  } finally {
    renaming.value = false
  }
}

async function confirmDeleteVoice(voice: CustomVoiceRecord) {
  const id = resolveCustomVoiceId(voice)
  if (!id || deletingVoiceId.value) return
  if (!window.confirm(`确认永久删除个人声纹「${resolveCustomVoiceName(voice)}」？删除后将释放 1 个个人声纹配额。`)) {
    return
  }
  deletingVoiceId.value = id
  try {
    await customVoiceStudioApi.remove(id)
    emit('refreshVoices')
  } finally {
    deletingVoiceId.value = ''
  }
}
</script>
