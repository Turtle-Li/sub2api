<template>
  <section class="cc-cast-shell" aria-label="IP 角色卡工作室">
    <!-- Filter & Search Glass Bar -->
    <div class="cc-toolbar">
      <div class="cc-toolbar-left" role="tablist" aria-label="角色卡空间筛选">
        <button
          v-for="opt in spaceOptions"
          :key="opt.value"
          type="button"
          role="tab"
          class="cc-filter-pill"
          :class="{ 'is-active': spaceFilter === opt.value }"
          :aria-selected="spaceFilter === opt.value"
          @click="spaceFilter = opt.value"
        >
          <span>{{ opt.label }}</span>
          <span class="font-mono text-[10.5px] opacity-75">{{ opt.count }}</span>
        </button>
      </div>

      <div class="cc-toolbar-right">
        <div class="cc-search-wrap">
          <svg class="cc-search-icon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
            <circle cx="11" cy="11" r="7" />
            <path d="m20 20-3.5-3.5" stroke-linecap="round" />
          </svg>
          <input
            v-model.trim="searchQuery"
            type="search"
            class="cc-search-input"
            placeholder="搜索角色名 / @短名 / 风格…"
            aria-label="搜索 IP 角色卡"
          />
        </div>
        <button
          type="button"
          class="cc-ghost-btn"
          data-test="open-create-character-card-btn"
          style="height: 32px; font-size: 12px"
          :disabled="disabled"
          @click="emit('create')"
        >
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" aria-hidden="true">
            <path d="M12 5v14M5 12h14" stroke-linecap="round" />
          </svg>
          <span>从已有资产组装</span>
        </button>
      </div>
    </div>

    <!-- Loading Skeleton -->
    <div v-if="loading && characters.length === 0" class="cc-cast-grid">
      <div
        v-for="idx in 4"
        :key="idx"
        class="cc-card animate-pulse"
        style="pointer-events: none; min-height: 360px"
      >
        <div class="cc-poster-stage" style="background: var(--cc-surface-2)" />
        <div class="cc-card-foot">
          <div class="h-4 w-24 rounded bg-gray-200/80 dark:bg-white/10" />
          <div class="h-7 w-full rounded-xl bg-gray-200/70 dark:bg-white/10" />
        </div>
      </div>
    </div>

    <!-- Cast Poster Grid -->
    <div v-else class="cc-cast-grid">
      <!-- New Character Tile -->
      <button
        type="button"
        class="cc-create-tile"
        data-test="character-cast-create-tile"
        :disabled="disabled"
        @click="emit('create')"
      >
        <span class="cc-create-plus" aria-hidden="true">
          <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
            <path d="M12 5v14M5 12h14" />
          </svg>
        </span>
        <div>
          <p class="text-sm font-bold text-[var(--cc-ink)]">创建 / 组装 IP 角色卡</p>
          <p class="mt-1 max-w-[210px] text-xs leading-5 text-[var(--cc-muted)]">
            一站绑定定妆照、三视图、数字人底片与专属声纹，全站工作台支持 <code class="font-mono text-[var(--cc-accent)]">@角色</code> 一键召唤
          </p>
        </div>
        <span class="cc-pill-badge">支持复用已有数字资产</span>
      </button>

      <!-- Character Poster Cards -->
      <article
        v-for="bundle in filteredCharacters"
        :key="bundle.asset.id"
        class="cc-card"
        :data-test="`character-card-${bundle.asset.id}`"
        @click="emit('select', bundle)"
      >
        <div class="cc-poster-stage">
          <img
            v-if="coverUrls[bundle.asset.id]"
            :src="coverUrls[bundle.asset.id]"
            :alt="bundle.asset.name"
            class="cc-poster-img"
            loading="lazy"
          />
          <div
            v-else
            class="cc-poster-fallback"
            :style="{ background: characterCoverGradient(bundle.asset.id + bundle.asset.name) }"
          >
            <div class="cc-poster-monogram">
              {{ characterInitials(bundle.asset.name) }}
            </div>
            <span class="text-[11px] font-medium opacity-80">点击上传主定妆照</span>
          </div>

          <div class="cc-poster-scrim" />

          <!-- Top Glass Badges -->
          <div class="cc-poster-top">
            <span class="cc-handle-chip" :title="bundle.mention_token">
              {{ bundle.mention_token || `@${bundle.handle || bundle.asset.name}` }}
            </span>
            <span class="cc-space-chip" :class="spaceBadgeClass(bundle.asset.access_scope)">
              {{ spaceBadgeLabel(bundle.asset.access_scope, bundle.asset.owner_team_name || bundle.asset.shared_team_name) }}
            </span>
          </div>

          <!-- Bottom Editorial Title + 4-Modality Lamps -->
          <div class="cc-poster-bottom">
            <div class="cc-card-name-row">
              <h3 class="cc-card-name" :title="bundle.asset.name">{{ bundle.asset.name }}</h3>
              <span class="cc-score-badge" title="角色档案完整度">
                {{ bundle.completeness?.score ?? 0 }}%
              </span>
            </div>
            <p class="cc-card-role">
              {{ roleSummaryLine(bundle) }}
            </p>
            <div class="cc-lamp-row" aria-label="角色跨模态绑定状态">
              <span class="cc-lamp" :class="{ 'is-lit': bundle.completeness?.has_portrait }">
                <span class="cc-lamp-dot" />定妆
              </span>
              <span class="cc-lamp" :class="{ 'is-lit': bundle.completeness?.has_turnaround }">
                <span class="cc-lamp-dot" />三视图
              </span>
              <span class="cc-lamp" :class="{ 'is-lit': bundle.completeness?.has_voice }">
                <span class="cc-lamp-dot" />声纹
              </span>
              <span class="cc-lamp" :class="{ 'is-lit': bundle.completeness?.has_plate_video }">
                <span class="cc-lamp-dot" />底片
              </span>
            </div>
          </div>
        </div>

        <!-- Card Footer: Style Tags + Cross-Workbench Launch Row -->
        <div class="cc-card-foot" @click.stop>
          <div class="cc-card-tags">
            <span
              v-for="tag in displayTags(bundle)"
              :key="tag"
              class="cc-mini-tag"
            >
              {{ tag }}
            </span>
            <span
              v-if="bundle.voice?.name"
              class="cc-mini-tag"
              style="background: var(--cc-accent-soft); color: var(--cc-accent)"
              :title="`绑定声纹：${bundle.voice.name}`"
            >
              ♪ {{ bundle.voice.name }}
            </span>
            <span v-if="displayTags(bundle).length === 0 && !bundle.voice?.name" class="text-[11px] text-[var(--cc-subtle)]">
              点击卡片完善风格标签与外观词
            </span>
          </div>

          <div class="cc-launch-row">
            <button
              type="button"
              class="cc-launch-btn"
              title="携带角色外观词与参考图前往生图工作台"
              @click="emit('launch', 'image', bundle)"
            >
              <span>生图</span>
            </button>
            <button
              type="button"
              class="cc-launch-btn"
              title="携带角色参考图与外观词前往视频工作台"
              @click="emit('launch', 'video', bundle)"
            >
              <span>拍视频</span>
            </button>
            <button
              type="button"
              class="cc-launch-btn"
              :title="bundle.voice?.accessible ? '使用角色专属声纹配音' : '前往音频工坊绑定或配音'"
              @click="emit('launch', 'audio_tts', bundle)"
            >
              <span>配音</span>
            </button>
          </div>
        </div>
      </article>
    </div>

    <!-- Filtered Empty Notice -->
    <div
      v-if="!loading && characters.length > 0 && filteredCharacters.length === 0"
      class="rounded-2xl border border-dashed border-[var(--cc-border-strong)] bg-[var(--cc-surface)] p-8 text-center"
    >
      <p class="text-sm font-semibold text-[var(--cc-ink)]">没有匹配当前筛选条件的角色卡</p>
      <p class="mt-1 text-xs text-[var(--cc-muted)]">可以清空搜索词或切换回「全部角色」查看。</p>
      <button
        type="button"
        class="cc-ghost-btn mt-3"
        @click="searchQuery = ''; spaceFilter = 'all'"
      >
        重置筛选
      </button>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { digitalAssetAPI } from '@/api/digitalAsset'
import type { CharacterCardBundle, DigitalAssetAccessScope } from '@/types/digitalAsset'
import {
  characterCoverGradient,
  characterGenderLabel,
  type CharacterHandoffTarget,
} from './handoff'

const props = defineProps<{
  characters: CharacterCardBundle[]
  loading?: boolean
  disabled?: boolean
}>()

const emit = defineEmits<{
  (e: 'create'): void
  (e: 'select', bundle: CharacterCardBundle): void
  (e: 'launch', target: CharacterHandoffTarget, bundle: CharacterCardBundle): void
}>()

const spaceFilter = ref<'all' | 'personal' | 'team' | 'team_shared'>('all')
const searchQuery = ref('')

const coverUrls = reactive<Record<string, string>>({})
const coverSourceKey = reactive<Record<string, string>>({})
const inFlightCovers = new Set<string>()

const spaceOptions = computed(() => {
  const list = props.characters || []
  return [
    { value: 'all' as const, label: '全部角色', count: list.length },
    { value: 'personal' as const, label: '我的角色', count: list.filter(c => c.asset.access_scope === 'personal').length },
    { value: 'team' as const, label: '团队自有', count: list.filter(c => c.asset.access_scope === 'team').length },
    { value: 'team_shared' as const, label: '成员共享', count: list.filter(c => c.asset.access_scope === 'team_shared').length },
  ]
})

const filteredCharacters = computed(() => {
  const q = searchQuery.value.toLowerCase().replace(/^@+/, '')
  return (props.characters || []).filter(bundle => {
    if (spaceFilter.value !== 'all' && bundle.asset.access_scope !== spaceFilter.value) {
      return false
    }
    if (!q) return true
    const haystack = [
      bundle.asset.name,
      bundle.handle,
      bundle.role_title || '',
      bundle.appearance_prompt || '',
      ...(bundle.style_tags || []),
      ...(bundle.asset.tags || []),
    ]
      .join(' ')
      .toLowerCase()
    return haystack.includes(q)
  })
})

function characterInitials(name: string): string {
  const clean = String(name || '').trim()
  if (!clean) return 'IP'
  return Array.from(clean).slice(0, 2).join('').toUpperCase()
}

function spaceBadgeClass(scope: DigitalAssetAccessScope): string {
  if (scope === 'team') return 'is-team'
  if (scope === 'team_shared') return 'is-shared'
  return 'is-personal'
}

function spaceBadgeLabel(scope: DigitalAssetAccessScope, teamName?: string): string {
  if (scope === 'team') return teamName ? `团队 · ${teamName}` : '团队角色'
  if (scope === 'team_shared') return teamName ? `共享 · ${teamName}` : '团队共享'
  return '个人角色'
}

function roleSummaryLine(bundle: CharacterCardBundle): string {
  const parts: string[] = []
  if (bundle.role_title) parts.push(bundle.role_title)
  const g = characterGenderLabel(bundle.gender)
  if (g) parts.push(g)
  if (bundle.age_range) parts.push(bundle.age_range)
  if (parts.length > 0) return parts.join(' · ')
  if (bundle.appearance_prompt) return bundle.appearance_prompt
  return '暂未填写角色定位与外观锚点'
}

function displayTags(bundle: CharacterCardBundle): string[] {
  const combined = [...(bundle.style_tags || []), ...(bundle.asset.tags || [])]
  return Array.from(new Set(combined.filter(Boolean))).slice(0, 3)
}

async function syncCoverPreviews(list: CharacterCardBundle[]) {
  const aliveIds = new Set(list.map(c => c.asset.id))
  for (const id of Object.keys(coverUrls)) {
    if (!aliveIds.has(id)) {
      URL.revokeObjectURL(coverUrls[id])
      delete coverUrls[id]
      delete coverSourceKey[id]
    }
  }
  for (const bundle of list) {
    const id = bundle.asset.id
    const media = bundle.cover_media || bundle.reference_images?.[0]
    const key = media ? `${media.source_asset_id}:${media.item_id}` : ''
    if (!key) {
      if (coverUrls[id]) {
        URL.revokeObjectURL(coverUrls[id])
        delete coverUrls[id]
        delete coverSourceKey[id]
      }
      continue
    }
    if (coverSourceKey[id] === key || inFlightCovers.has(id)) continue
    inFlightCovers.add(id)
    try {
      const url = await digitalAssetAPI.fetchAuthorizedBlobUrl(media!.content_path)
      if (!url) continue
      if (coverUrls[id]) URL.revokeObjectURL(coverUrls[id])
      coverUrls[id] = url
      coverSourceKey[id] = key
    } catch {
      // Fallback monogram gradient displays cleanly.
    } finally {
      inFlightCovers.delete(id)
    }
  }
}

watch(
  () => props.characters,
  next => {
    void syncCoverPreviews(next || [])
  },
  { immediate: true, deep: false }
)

onBeforeUnmount(() => {
  for (const url of Object.values(coverUrls)) {
    URL.revokeObjectURL(url)
  }
})
</script>
