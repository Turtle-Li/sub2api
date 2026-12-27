<template>
  <section class="as-stage" aria-label="音频作品与声纹列表">
    <!-- Voice Library View -->
    <template v-if="activeTab === 'voice'">
      <div class="as-stage-toolbar">
        <div class="as-filter-pills">
          <button v-if="railCollapsed" type="button" class="as-icon-btn" @click="emit('expandRail')">
            展开采集舱
          </button>
          <strong style="font-size: 14px; letter-spacing: -0.015em">我的声纹库</strong>
          <span class="as-badge">{{ voices.length }}</span>
          <span class="as-meta-hint">选中即可一键用于配音与数字人</span>
        </div>
        <button type="button" class="as-icon-btn" :disabled="voicesLoading" @click="emit('refreshVoices')">
          {{ voicesLoading ? '刷新中…' : '刷新' }}
        </button>
      </div>

      <div v-if="voicesLoading && voices.length === 0" class="as-empty">
        <strong>正在读取声纹档案…</strong>
      </div>
      <div v-else-if="voices.length === 0" class="as-empty">
        <strong>还没有专属声纹</strong>
        <p>在左侧点击麦克风现场录制 10–30 秒清晰干声，或上传人声音频，几秒即可建档你的专属音色。</p>
      </div>
      <div v-else class="as-voice-grid">
        <article v-for="voice in voices" :key="resolveCustomVoiceId(voice)" class="as-voice-card">
          <div class="as-voice-head">
            <span class="as-voice-avatar" :style="{ background: voiceGradient(resolveCustomVoiceId(voice)) }" aria-hidden="true">
              {{ resolveCustomVoiceName(voice).slice(0, 1).toUpperCase() }}
            </span>
            <div style="min-width: 0; flex: 1">
              <template v-if="editingVoiceId === resolveCustomVoiceId(voice)">
                <input
                  v-model.trim="editingName"
                  type="text"
                  maxlength="64"
                  class="as-clean-input"
                  style="height: 30px; margin-bottom: 6px"
                  @keyup.enter="saveRename(voice)"
                />
                <div class="as-chip-row">
                  <button type="button" class="as-chip is-active" :disabled="renaming || !editingName" @click="saveRename(voice)">
                    {{ renaming ? '保存中…' : '保存' }}
                  </button>
                  <button type="button" class="as-chip" @click="cancelRename">取消</button>
                </div>
              </template>
              <template v-else>
                <h3 class="as-voice-name">{{ resolveCustomVoiceName(voice) }}</h3>
                <div class="as-chip-row" style="margin-top: 4px">
                  <span class="as-badge is-accent">{{ scopeLabel(voice.owner_scope) }}</span>
                  <span v-if="voice.language" class="as-badge">{{ voice.language.toUpperCase() }}</span>
                  <span v-if="voice.target_model" class="as-badge">{{ voice.target_model }}</span>
                </div>
              </template>
            </div>
          </div>

          <p v-if="voice.description" class="as-voice-desc">{{ voice.description }}</p>
          <p v-else class="as-voice-desc">ID: <code>{{ resolveCustomVoiceId(voice) }}</code></p>

          <div class="as-voice-foot">
            <button type="button" class="as-chip is-active" @click="emit('useVoice', resolveCustomVoiceId(voice))">
              立即去配音 →
            </button>
            <div class="as-chip-row">
              <button
                v-if="canEditVoice(voice) && editingVoiceId !== resolveCustomVoiceId(voice)"
                type="button"
                class="as-icon-btn is-ghost"
                title="重命名"
                aria-label="重命名声纹"
                @click="startRename(voice)"
              >
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <path d="M17 3a2.85 2.83 0 1 1 4 4L7.5 20.5 2 22l1.5-5.5Z" />
                </svg>
              </button>
              <button
                v-if="canDeleteVoice(voice)"
                type="button"
                class="as-icon-btn is-ghost is-danger"
                title="删除个人声纹"
                aria-label="删除声纹"
                :disabled="deletingVoiceId === resolveCustomVoiceId(voice)"
                @click="confirmDeleteVoice(voice)"
              >
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <path d="M3 6h18" /><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6" /><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2" />
                </svg>
              </button>
            </div>
          </div>
        </article>
      </div>
    </template>

    <!-- Studio Record-Label Track Feed -->
    <template v-else>
      <div class="as-stage-toolbar">
        <div class="as-filter-pills" role="tablist" aria-label="音频筛选">
          <button v-if="railCollapsed" type="button" class="as-icon-btn" @click="emit('expandRail')">
            展开创作舱
          </button>
          <button
            v-for="tab in filterTabs"
            :key="tab.id"
            type="button"
            role="tab"
            class="as-filter-pill"
            :class="{ 'is-active': filter === tab.id }"
            :aria-selected="filter === tab.id"
            @click="filter = tab.id"
          >
            <span>{{ tab.label }}</span>
            <span class="as-filter-count">{{ tab.count }}</span>
          </button>
        </div>

        <div class="as-toolbar-right">
          <input
            v-model.trim="query"
            type="search"
            class="as-search"
            placeholder="搜索曲名、模型、歌词…"
            aria-label="搜索音频作品"
          />
          <label class="as-icon-btn" style="cursor: pointer" title="上传本地音频">
            <input
              type="file"
              accept="audio/*,.mp3,.wav,.m4a,.ogg,.flac"
              style="display: none"
              :disabled="uploading"
              @change="onUploadLocalAudio"
            />
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" /><polyline points="17 8 12 3 7 8" /><line x1="12" x2="12" y1="3" y2="15" />
            </svg>
            <span>{{ uploading ? '上传中…' : '上传' }}</span>
          </label>
          <button type="button" class="as-icon-btn is-ghost" title="刷新作品库" aria-label="刷新作品库" :disabled="assetsLoading" @click="emit('refreshAssets')">
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M21 12a9 9 0 1 1-9-9c2.52 0 4.93 1 6.74 2.74L21 8" /><path d="M21 3v5h-5" />
            </svg>
          </button>
        </div>
      </div>

      <div v-if="uploadError" class="as-alert is-error" role="alert">{{ uploadError }}</div>

      <div v-if="assetsLoading && groupedEntries.length === 0" class="as-empty">
        <strong>正在加载音频作品库…</strong>
      </div>

      <div v-else-if="filteredEntries.length === 0" class="as-empty">
        <strong>{{ query ? '没有找到匹配的音频作品' : '开始你的第一首 AI 声音创作' }}</strong>
        <p>
          {{
            query
              ? '试试其他关键词，或切换至「全部」浏览历史记录。'
              : '在左侧写下几句歌词一键生成双版人声歌曲，选择声学场景秒出专属 BGM，或用自定义声纹合成自然配音。'
          }}
        </p>
      </div>

      <div v-else class="as-track-list">
        <article
          v-for="entry in filteredEntries"
          :key="entry.key"
          class="as-track-row"
          :class="{ 'is-playing': playingAssetId === activeAsset(entry).id }"
        >
          <div class="as-track-main">
            <!-- Generative Artwork Cover + Live Equalizer / Play -->
            <button
              type="button"
              class="as-cover"
              :style="{ background: coverGradient(activeAsset(entry)) }"
              :disabled="activeAsset(entry).status !== 'completed'"
              :aria-label="playingAssetId === activeAsset(entry).id && isPlaying ? '暂停播放' : '试听音频'"
              @click="emit('togglePlay', activeAsset(entry))"
            >
              <span class="as-cover-overlay">
                <span v-if="playingAssetId === activeAsset(entry).id && isPlaying" class="as-eq" aria-hidden="true">
                  <span /><span /><span />
                </span>
                <svg v-else width="13" height="13" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
                  <path d="M8 5.5v13l11-6.5-11-6.5z" />
                </svg>
              </span>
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
                  作曲中…
                </span>
                <span v-else-if="activeAsset(entry).status === 'failed'" class="as-badge is-error">
                  生成失败
                </span>
              </div>

              <div class="as-track-meta">
                <span v-if="activeAsset(entry).duration_ms">{{ formatAudioDuration(activeAsset(entry).duration_ms) }}</span>
                <span v-if="activeAsset(entry).model">{{ activeAsset(entry).model }}</span>
                <span v-if="activeAsset(entry).metadata?.voice_name">{{ activeAsset(entry).metadata?.voice_name }}</span>
                <span v-if="activeAsset(entry).byte_size">{{ formatBytes(activeAsset(entry).byte_size) }}</span>
                <span>{{ formatTime(activeAsset(entry).created_at) }}</span>
              </div>
            </div>

            <!-- Crisp A/B Dual-Take Capsule + Minimal Icon Actions -->
            <div class="as-track-actions">
              <div v-if="entry.isDualTake && entry.takeB" class="as-ab-switch" role="group" aria-label="A/B 双版切换">
                <button
                  type="button"
                  class="as-ab-btn"
                  :class="{ 'is-active': activeAsset(entry).id === entry.takeA.id }"
                  @click="selectTake(entry, 'A')"
                >
                  A
                </button>
                <button
                  type="button"
                  class="as-ab-btn"
                  :class="{ 'is-active': activeAsset(entry).id === entry.takeB.id }"
                  @click="selectTake(entry, 'B')"
                >
                  B
                </button>
              </div>

              <button
                v-if="hasLyricsOrText(activeAsset(entry))"
                type="button"
                class="as-icon-btn is-ghost"
                :title="expandedTextIds.has(activeAsset(entry).id) ? '收起文本' : activeAsset(entry).metadata?.lyrics ? '查看歌词' : '查看文案'"
                :aria-label="activeAsset(entry).metadata?.lyrics ? '查看歌词' : '查看文案'"
                @click="toggleExpandText(activeAsset(entry).id)"
              >
                <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" /><polyline points="14 2 14 8 20 8" /><line x1="16" x2="8" y1="13" y2="13" /><line x1="16" x2="8" y1="17" y2="17" />
                </svg>
              </button>

              <button
                v-if="activeAsset(entry).status === 'completed'"
                type="button"
                class="as-icon-btn is-ghost"
                title="转存为永久长期资产"
                aria-label="存长期资产"
                @click="emit('savePersistent', activeAsset(entry))"
              >
                <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <path d="m19 21-7-4-7 4V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v16z" />
                </svg>
              </button>

              <button
                v-if="activeAsset(entry).status === 'completed'"
                type="button"
                class="as-icon-btn is-ghost"
                title="下载音频"
                aria-label="下载音频"
                @click="emit('downloadAsset', activeAsset(entry))"
              >
                <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" /><polyline points="7 10 12 15 17 10" /><line x1="12" x2="12" y1="15" y2="3" />
                </svg>
              </button>

              <button
                v-if="activeAsset(entry).status !== 'processing' && activeAsset(entry).status !== 'pending'"
                type="button"
                class="as-icon-btn is-ghost is-danger"
                title="删除作品"
                aria-label="删除作品"
                @click="emit('deleteAsset', activeAsset(entry))"
              >
                <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <path d="M3 6h18" /><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6" /><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2" />
                </svg>
              </button>
            </div>
          </div>

          <!-- Interactive Symmetric Audio Waveform Scrubber -->
          <div v-if="waveformBars(activeAsset(entry)).length > 0" class="as-waveform-wrap">
            <span class="as-wave-time">
              {{
                playingAssetId === activeAsset(entry).id
                  ? formatClockSec(currentTime)
                  : '0:00'
              }}
            </span>
            <div
              class="as-waveform"
              :class="{
                'is-playable': activeAsset(entry).status === 'completed',
                'is-playing': playingAssetId === activeAsset(entry).id,
              }"
              role="slider"
              :tabindex="activeAsset(entry).status === 'completed' ? 0 : -1"
              :aria-label="`调整「${activeAsset(entry).title || '音频'}」播放进度`"
              aria-valuemin="0"
              aria-valuemax="100"
              :aria-valuenow="playingAssetId === activeAsset(entry).id ? Math.round(playProgress * 100) : 0"
              :title="activeAsset(entry).status === 'completed' ? '点击波形任意位置直接播放并跳转进度' : undefined"
              @mousemove="onWaveHover(activeAsset(entry), $event)"
              @mouseleave="clearWaveHover(activeAsset(entry).id)"
              @click="onWaveClick(activeAsset(entry), $event)"
              @keydown.left.prevent="onWaveKeyStep(activeAsset(entry), -0.05)"
              @keydown.right.prevent="onWaveKeyStep(activeAsset(entry), 0.05)"
            >
              <svg
                class="as-waveform-svg"
                viewBox="0 0 384 34"
                preserveAspectRatio="none"
                aria-hidden="true"
              >
                <line x1="0" y1="17" x2="384" y2="17" class="as-wave-axis" />
                <rect
                  v-for="(bar, idx) in waveformBars(activeAsset(entry))"
                  :key="idx"
                  :x="bar.x"
                  :y="bar.y"
                  width="2.1"
                  :height="bar.h"
                  rx="1.05"
                  class="as-wave-bar"
                  :class="{
                    'is-elapsed': playingAssetId === activeAsset(entry).id && (idx + 0.5) / 96 <= playProgress,
                    'is-hover-preview':
                      hoverWaveId === activeAsset(entry).id &&
                      (idx + 0.5) / 96 <= hoverWaveRatio &&
                      !(playingAssetId === activeAsset(entry).id && (idx + 0.5) / 96 <= playProgress),
                  }"
                />
              </svg>

              <span
                v-if="playingAssetId === activeAsset(entry).id && playProgress > 0"
                class="as-wave-playhead"
                :style="{ left: `${Math.min(100, Math.max(0, playProgress * 100))}%` }"
                aria-hidden="true"
              />

              <template v-if="hoverWaveId === activeAsset(entry).id && activeAsset(entry).status === 'completed'">
                <span
                  class="as-wave-cursor"
                  :style="{ left: `${hoverWaveRatio * 100}%` }"
                  aria-hidden="true"
                />
                <span
                  v-if="activeAsset(entry).duration_ms > 0"
                  class="as-wave-tip"
                  :style="{ left: `${Math.min(92, Math.max(8, hoverWaveRatio * 100))}%` }"
                >
                  {{ formatClockSec((activeAsset(entry).duration_ms / 1000) * hoverWaveRatio) }}
                </span>
              </template>
            </div>
            <span class="as-wave-time is-end">
              {{ formatClockSec((activeAsset(entry).duration_ms || 0) / 1000) }}
            </span>
          </div>

          <div v-if="activeAsset(entry).status === 'failed' && activeAsset(entry).error_message" class="as-alert is-error">
            {{ activeAsset(entry).error_message }}
          </div>

          <div v-if="expandedTextIds.has(activeAsset(entry).id) && hasLyricsOrText(activeAsset(entry))" class="as-lyrics-box">
            {{ displayLyricsOrText(activeAsset(entry)) }}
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
import { formatLyricsForDisplay } from './lyricsStructure'

const props = defineProps<{
  activeTab: 'tts' | 'music' | 'voice'
  assets: readonly CanvasAudioAsset[]
  assetsLoading: boolean
  voices: readonly CustomVoiceRecord[]
  voicesLoading: boolean
  playingAssetId: string | null
  isPlaying: boolean
  playProgress: number
  currentTime?: number
  railCollapsed: boolean
}>()

const emit = defineEmits<{
  togglePlay: [asset: CanvasAudioAsset]
  seekAsset: [asset: CanvasAudioAsset, ratio: number]
  downloadAsset: [asset: CanvasAudioAsset]
  savePersistent: [asset: CanvasAudioAsset]
  deleteAsset: [asset: CanvasAudioAsset]
  uploadedAsset: [asset: CanvasAudioAsset]
  refreshAssets: []
  refreshVoices: []
  useVoice: [voiceId: string]
  expandRail: []
}>()

const hoverWaveId = ref<string | null>(null)
const hoverWaveRatio = ref(0)

type FilterKind = 'all' | 'song' | 'bgm' | 'tts' | 'upload'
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

const COVER_PALETTES = [
  'linear-gradient(135deg, #0d9488 0%, #0284c7 100%)',
  'linear-gradient(135deg, #6366f1 0%, #ec4899 100%)',
  'linear-gradient(135deg, #0f766e 0%, #34d399 100%)',
  'linear-gradient(135deg, #4f46e5 0%, #06b6d4 100%)',
  'linear-gradient(135deg, #d97706 0%, #f43f5e 100%)',
  'linear-gradient(135deg, #334155 0%, #0ea5e9 100%)',
] as const

function hashGradient(seed: string): string {
  let hash = 0
  for (let i = 0; i < seed.length; i++) {
    hash = (hash * 31 + seed.charCodeAt(i)) >>> 0
  }
  return COVER_PALETTES[hash % COVER_PALETTES.length]!
}

function coverGradient(a: CanvasAudioAsset): string {
  return hashGradient(a.id || a.title || 'track')
}

function voiceGradient(id: string): string {
  return hashGradient(`voice:${id}`)
}

function isVocalSong(a: CanvasAudioAsset): boolean {
  return a.source === 'ai_bgm_generated' && a.metadata?.instrumental === false
}

function activeAsset(entry: GroupedBgmAssetEntry): CanvasAudioAsset {
  if (entry.isDualTake && entry.takeB && selectedTakes[entry.key] === 'B') {
    return entry.takeB
  }
  return entry.takeA
}

function selectTake(entry: GroupedBgmAssetEntry, label: 'A' | 'B') {
  const wasPlayingThisEntry =
    props.playingAssetId === entry.takeA.id || (entry.takeB && props.playingAssetId === entry.takeB.id)
  selectedTakes[entry.key] = label
  const next = label === 'B' && entry.takeB ? entry.takeB : entry.takeA
  if (wasPlayingThisEntry && props.playingAssetId !== next.id && next.status === 'completed') {
    emit('togglePlay', next)
  }
}

const filterTabs = computed(() => {
  const list = groupedEntries.value
  return [
    { id: 'all' as const, label: '全部', count: list.length },
    { id: 'song' as const, label: 'AI 歌曲', count: list.filter(e => isVocalSong(e.primary)).length },
    { id: 'bgm' as const, label: '纯音乐', count: list.filter(e => e.primary.kind === 'bgm' && !isVocalSong(e.primary)).length },
    { id: 'tts' as const, label: '配音', count: list.filter(e => e.primary.kind === 'tts').length },
    { id: 'upload' as const, label: '上传', count: list.filter(e => e.primary.source === 'user_upload').length },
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
  if (a.kind === 'tts') return '配音'
  if (isVocalSong(a)) return 'AI 歌曲'
  if (a.source === 'ai_bgm_generated') return '纯音乐'
  if (a.source === 'user_upload') return '上传'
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

function displayLyricsOrText(a: CanvasAudioAsset): string {
  if (a.metadata?.lyrics?.trim()) {
    return formatLyricsForDisplay(a.metadata.lyrics)
  }
  return a.metadata?.text || ''
}

function toggleExpandText(id: string) {
  if (expandedTextIds.has(id)) expandedTextIds.delete(id)
  else expandedTextIds.add(id)
}

interface WaveformBarRect {
  readonly x: number
  readonly y: number
  readonly h: number
}

const waveformCache = new Map<string, readonly WaveformBarRect[]>()

function waveformBars(a: CanvasAudioAsset): readonly WaveformBarRect[] {
  const curve = a.metadata?.energy_curve
  if (!Array.isArray(curve) || curve.length === 0) return []
  const cacheKey = `${a.id}:${curve.length}:${curve[0]}:${curve[curve.length - 1]}`
  const cached = waveformCache.get(cacheKey)
  if (cached) return cached

  const target = 96
  const bars: WaveformBarRect[] = []
  const len = curve.length
  for (let i = 0; i < target; i++) {
    const pos = len > 1 ? (i / (target - 1)) * (len - 1) : 0
    const lo = Math.floor(pos)
    const hi = Math.min(len - 1, lo + 1)
    const frac = pos - lo
    const vLo = Number.isFinite(curve[lo]) ? curve[lo]! : 0.25
    const vHi = Number.isFinite(curve[hi]) ? curve[hi]! : vLo
    const base = vLo + (vHi - vLo) * frac
    // Mild harmonic micro-contour keeps adjacent bars organically textured like a real audio wave
    const micro = 0.86 + 0.14 * Math.abs(Math.sin(i * 1.73 + lo * 0.9))
    const norm = Math.max(0.08, Math.min(1, base * micro))
    const h = Math.round((3.5 + norm * 28.5) * 10) / 10
    const y = Math.round(((34 - h) / 2) * 10) / 10
    bars.push({
      x: Math.round((i * 4 + 0.95) * 10) / 10,
      y,
      h,
    })
  }
  waveformCache.set(cacheKey, bars)
  return bars
}

function ratioFromPointer(event: MouseEvent): number {
  const el = event.currentTarget as HTMLElement | null
  if (!el) return 0
  const rect = el.getBoundingClientRect()
  if (rect.width <= 0) return 0
  return Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width))
}

function onWaveHover(asset: CanvasAudioAsset, event: MouseEvent) {
  if (asset.status !== 'completed') return
  hoverWaveId.value = asset.id
  hoverWaveRatio.value = ratioFromPointer(event)
}

function clearWaveHover(assetId: string) {
  if (hoverWaveId.value === assetId) {
    hoverWaveId.value = null
  }
}

function onWaveClick(asset: CanvasAudioAsset, event: MouseEvent) {
  if (asset.status !== 'completed') return
  emit('seekAsset', asset, ratioFromPointer(event))
}

function onWaveKeyStep(asset: CanvasAudioAsset, delta: number) {
  if (asset.status !== 'completed') return
  const base = props.playingAssetId === asset.id ? props.playProgress : 0
  emit('seekAsset', asset, Math.max(0, Math.min(1, base + delta)))
}

function formatClockSec(sec?: number): string {
  if (!sec || !Number.isFinite(sec) || sec <= 0) return '0:00'
  const m = Math.floor(sec / 60)
  const s = Math.floor(sec % 60)
  return `${m}:${String(s).padStart(2, '0')}`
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
