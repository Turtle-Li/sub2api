<template>
  <AppLayout compact>
    <div class="lib-page">
      <!-- Floating Control Dock (Visual-first: thin, single-row, zero decorative kicker) -->
      <header class="lib-dock" aria-label="灵感与实测库导航与搜索">
        <nav class="lib-dock-tabs" role="tablist" aria-label="频道切换">
          <button
            v-for="tab in primaryTabs"
            :key="tab.key"
            type="button"
            role="tab"
            :aria-selected="isTabActive(tab.key)"
            class="lib-tab-btn"
            :class="{ 'is-active': isTabActive(tab.key) }"
            @click="switchTab(tab.key)"
          >
            <span>{{ tab.label }}</span>
            <span v-if="tabCount(tab.key) > 0" class="lib-tab-count">{{ tabCount(tab.key) }}</span>
          </button>
        </nav>

        <div class="lib-dock-tools">
          <label class="lib-search-box" aria-label="搜索案例">
            <svg class="lib-search-icon" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true">
              <circle cx="9" cy="9" r="5.5" />
              <path stroke-linecap="round" d="m13.5 13.5 3.2 3.2" />
            </svg>
            <input
              v-model="searchInput"
              type="search"
              class="lib-search-input"
              :placeholder="searchPlaceholder"
              @keydown.enter.prevent="commitSearchNow"
            >
            <button
              v-if="searchInput"
              type="button"
              class="lib-search-clear"
              aria-label="清空搜索"
              @click="clearSearch"
            >
              ×
            </button>
          </label>

          <button
            type="button"
            class="lib-cli-pill"
            :class="{ 'is-open': cliBarOpen }"
            title="查看或复制 ttapi library CLI 命令"
            @click="cliBarOpen = !cliBarOpen"
          >
            <span class="lib-cli-prompt">&gt;_</span>
            <span>ttapi library</span>
          </button>
        </div>
      </header>

      <!-- Collapsible CLI Quick Command Strip -->
      <section v-if="cliBarOpen" class="lib-cli-strip" aria-label="ttapi CLI 快捷命令">
        <div class="lib-cli-strip-copy">
          <strong>在终端 / Claude Code / Codex 中直接检索与拉取：</strong>
          <code>{{ currentCliSearchCmd }}</code>
        </div>
        <div class="lib-cli-strip-actions">
          <button type="button" class="lib-mini-pill is-solid" @click="copyCliSearch">
            复制当前检索命令
          </button>
          <button type="button" class="lib-mini-pill" @click="copyText('ttapi library meta --json', '已复制 meta 查询命令')">
            复制 meta 命令
          </button>
        </div>
      </section>

      <!-- Disabled / Unconfigured Graceful State -->
      <section v-if="!metaLoading && meta && !meta.enabled" class="lib-empty-panel">
        <h2>灵感与实测库尚未开启</h2>
        <p>
          当前环境未启用素材库服务。请在服务端配置 <code>LIBRARY_ENABLED=true</code> 及目录/媒体存储地址后刷新页面。
        </p>
      </section>

      <!-- Main Gallery Content -->
      <template v-else>
        <!-- Whisper-Quiet Single-Row Sub-Filter Bar -->
        <section class="lib-subbar" aria-label="频道筛选">
          <div class="lib-chip-row">
            <!-- SKILLS Filters -->
            <template v-if="activeTab === 'skills'">
              <button
                type="button"
                class="lib-chip"
                :class="{ 'is-on': !selectedCat && !selectedBadge && !abOnly }"
                @click="resetSubFilters"
              >
                全部精选
              </button>
              <button
                type="button"
                class="lib-chip"
                :class="{ 'is-on': selectedBadge === '值得装' }"
                @click="toggleBadge('值得装')"
              >
                值得装
              </button>
              <button
                type="button"
                class="lib-chip"
                :class="{ 'is-on': abOnly }"
                @click="toggleAbOnly"
              >
                有 ON/OFF 对比
              </button>
              <span v-if="categoryFacets.length" class="lib-chip-sep" aria-hidden="true" />
              <button
                v-for="cat in categoryFacets"
                :key="cat"
                type="button"
                class="lib-chip"
                :class="{ 'is-on': selectedCat === cat }"
                @click="toggleCategory(cat)"
              >
                {{ cat }}
              </button>
            </template>

            <!-- ADS Filters -->
            <template v-else-if="activeTab === 'ads'">
              <button
                type="button"
                class="lib-chip"
                :class="{ 'is-on': !selectedKind && !selectedCat }"
                @click="resetSubFilters"
              >
                全部爆款
              </button>
              <button
                type="button"
                class="lib-chip"
                :class="{ 'is-on': selectedKind === 'video' }"
                @click="toggleKind('video')"
              >
                视频原片
              </button>
              <button
                type="button"
                class="lib-chip"
                :class="{ 'is-on': selectedKind === 'photo' }"
                @click="toggleKind('photo')"
              >
                图文轮播
              </button>
              <span v-if="categoryFacets.length" class="lib-chip-sep" aria-hidden="true" />
              <button
                v-for="cat in categoryFacets"
                :key="cat"
                type="button"
                class="lib-chip"
                :class="{ 'is-on': selectedCat === cat }"
                @click="toggleCategory(cat)"
              >
                {{ cat }}
              </button>
            </template>

            <!-- ASO Filters -->
            <template v-else-if="activeTab === 'aso'">
              <button
                type="button"
                class="lib-chip"
                :class="{ 'is-on': !selectedCat }"
                @click="resetSubFilters"
              >
                全部应用
              </button>
              <button
                v-for="cat in categoryFacets"
                :key="cat"
                type="button"
                class="lib-chip"
                :class="{ 'is-on': selectedCat === cat }"
                @click="toggleCategory(cat)"
              >
                {{ cat }}
              </button>
            </template>

            <!-- PLAYBOOKS & DIRECTIONS Filters -->
            <template v-else>
              <button
                type="button"
                class="lib-chip"
                :class="{ 'is-on': activeTab === 'playbooks' && !selectedTag }"
                @click="selectEditorialMode('playbooks', '')"
              >
                实战指南 ({{ meta?.counts.playbooks ?? 0 }})
              </button>
              <button
                type="button"
                class="lib-chip"
                :class="{ 'is-on': activeTab === 'playbooks' && selectedTag === 'domestic_direct' }"
                @click="selectEditorialMode('playbooks', 'domestic_direct')"
              >
                国内直用
              </button>
              <button
                type="button"
                class="lib-chip"
                :class="{ 'is-on': activeTab === 'playbooks' && selectedTag === 'cross_channel_method' }"
                @click="selectEditorialMode('playbooks', 'cross_channel_method')"
              >
                方法论迁移
              </button>
              <span class="lib-chip-sep" aria-hidden="true" />
              <button
                type="button"
                class="lib-chip"
                :class="{ 'is-on': activeTab === 'directions' }"
                @click="selectEditorialMode('directions', '')"
              >
                方向参考 ({{ meta?.counts.directions ?? 0 }})
              </button>
            </template>
          </div>

          <div class="lib-subbar-meta">
            <span class="lib-live-dot" aria-hidden="true" />
            <span>{{ totalLabel }}</span>
          </div>
        </section>

        <!-- Error State -->
        <section v-if="listError && !items.length" class="lib-empty-panel">
          <h2>加载素材列表失败</h2>
          <p>{{ listError }}</p>
          <button type="button" class="lib-mini-pill is-solid" @click="fetchItems(1, false)">
            重试加载
          </button>
        </section>

        <!-- Loading Skeletons matching each channel geometry -->
        <section v-else-if="listLoading && !items.length" aria-label="正在加载素材" class="lib-skeleton-wrap">
          <div v-if="activeTab === 'ads'" class="lib-ads-grid">
            <div v-for="n in 10" :key="n" class="lib-skel-card is-portrait" />
          </div>
          <div v-else-if="activeTab === 'aso'" class="lib-aso-grid">
            <div v-for="n in 6" :key="n" class="lib-skel-card is-aso" />
          </div>
          <div v-else class="lib-skills-grid">
            <div v-for="n in 8" :key="n" class="lib-skel-card is-wide" />
          </div>
        </section>

        <!-- Empty Filtered Result -->
        <section v-else-if="!listLoading && !items.length" class="lib-empty-panel">
          <h2>没有匹配的素材</h2>
          <p>换一个关键词，或者清空当前筛选条件查看全部精选作品。</p>
          <button type="button" class="lib-mini-pill is-solid" @click="clearAllFilters">
            清空全部筛选
          </button>
        </section>

        <!-- CHANNEL 1: SKILLS — Featured Hero Pair + 4-Col Pure Image Gallery -->
        <template v-else-if="activeTab === 'skills'">
          <!-- Featured Hero Pair (2-col wide showcase with in-place ON/OFF toggle) -->
          <section v-if="featuredSkills.length" class="lib-hero-pair" aria-label="精选实测双星展台">
            <article v-for="item in featuredSkills" :key="item.id" class="lib-hero-card">
              <div class="lib-hero-stage" @click="openDetail(item.id)">
                <LibraryMedia
                  :src="skillPreviewImage(item, getHeroMode(item.id))"
                  :alt="itemTitle(item)"
                  fit="cover"
                  position="top center"
                  eager
                />

                <div class="lib-card-top-overlay">
                  <span
                    v-if="badgeDisplayLabel(item, 'skills')"
                    class="lib-glass-badge"
                    :class="{ 'is-worth': isRecommendedBadge(item) }"
                  >
                    {{ badgeDisplayLabel(item, 'skills') }}
                  </span>
                  <div
                    v-if="hasSkillCompareImages(item)"
                    class="lib-ab-switch"
                    role="group"
                    aria-label="原位切换 ON 与 OFF 效果"
                    @click.stop
                  >
                    <button
                      type="button"
                      :class="{ 'is-on': getHeroMode(item.id) === 'on' }"
                      @click="setHeroMode(item.id, 'on')"
                    >
                      ON 实测
                    </button>
                    <button
                      type="button"
                      :class="{ 'is-on': getHeroMode(item.id) === 'off' }"
                      @click="setHeroMode(item.id, 'off')"
                    >
                      OFF 裸模
                    </button>
                  </div>
                </div>
              </div>

              <div class="lib-hero-foot">
                <div class="lib-card-meta" @click="openDetail(item.id)">
                  <h3 class="lib-card-title">{{ itemTitle(item) }}</h3>
                  <p class="lib-card-sub">
                    {{ itemCategory(item) }}
                    <template v-if="formatItemStat(item, 'skills')"> · {{ formatItemStat(item, 'skills') }}</template>
                    <template v-if="itemSummary(item)"> · {{ itemSummary(item) }}</template>
                  </p>
                </div>
                <button
                  type="button"
                  class="lib-cta-pill"
                  @click.stop="quickCopyAI(item, 'skills')"
                >
                  复制给 AI
                </button>
              </div>
            </article>
          </section>

          <!-- Multi-Column Pure Image Skills Gallery (Deduplicated from Hero Pair) -->
          <section class="lib-skills-grid" aria-label="Skill 视觉实测画廊">
            <article v-for="item in gallerySkills" :key="item.id" class="lib-skill-card">
              <div class="lib-skill-media" @click="openDetail(item.id)">
                <LibraryMedia
                  :src="cardPreviewImage(item, 'skills')"
                  :alt="itemTitle(item)"
                  fit="cover"
                  position="top center"
                />

                <div v-if="isRecommendedBadge(item) || item.has_ab_video" class="lib-card-top-overlay">
                  <span v-if="isRecommendedBadge(item)" class="lib-glass-badge is-worth">值得装</span>
                  <span v-if="item.has_ab_video" class="lib-glass-badge">60fps</span>
                </div>

                <div class="lib-hover-actions" @click.stop>
                  <button type="button" class="lib-hover-btn" @click="openDetail(item.id)">
                    {{ hasSkillCompareMedia(item) ? '看 ON/OFF 对比' : '查看详情' }}
                  </button>
                  <button type="button" class="lib-hover-btn is-pri" @click="quickCopyAI(item, 'skills')">
                    复制给 AI
                  </button>
                </div>
              </div>

              <div class="lib-skill-cap">
                <div class="lib-card-meta" @click="openDetail(item.id)">
                  <h3 class="lib-card-title">{{ itemTitle(item) }}</h3>
                  <span class="lib-cap-meta">
                    {{ itemCategory(item) || 'Skill' }}
                    <template v-if="formatItemStat(item, 'skills')"> · {{ formatItemStat(item, 'skills') }}</template>
                  </span>
                </div>
                <button
                  type="button"
                  class="lib-use-btn"
                  @click.stop="quickCopyAI(item, 'skills')"
                >
                  用它
                </button>
              </div>
            </article>
          </section>
        </template>

        <!-- CHANNEL 2: ADS — 9:16 Vertical Visual Wall -->
        <section v-else-if="activeTab === 'ads'" class="lib-ads-grid" aria-label="爆款广告视觉墙">
          <article v-for="item in items" :key="item.id" class="lib-ad-card" @click="openDetail(item.id)">
            <div class="lib-ad-media">
              <LibraryMedia
                :src="cardPreviewImage(item, 'ads')"
                :alt="itemTitle(item)"
                fit="cover"
                position="center"
              />

              <div class="lib-card-top-overlay">
                <span class="lib-glass-badge">{{ badgeDisplayLabel(item, 'ads') }}</span>
                <span v-if="item.style_tier" class="lib-glass-badge">{{ styleTierLabel(item.style_tier) }}</span>
              </div>

              <div class="lib-ad-gradient">
                <span v-if="formatItemStat(item, 'ads')" class="lib-ad-stat">{{ formatItemStat(item, 'ads') }}</span>
                <h3 class="lib-ad-title">{{ itemTitle(item) }}</h3>
                <div class="lib-ad-hover-row" @click.stop>
                  <button type="button" class="lib-hover-btn" @click="openDetail(item.id)">看分镜拆解</button>
                  <button type="button" class="lib-hover-btn is-pri" @click="quickCopyAI(item, 'ads')">仿写脚本</button>
                </div>
              </div>
            </div>
          </article>
        </section>

        <!-- CHANNEL 3: ASO — 3-Phone Showcase Stage -->
        <section v-else-if="activeTab === 'aso'" class="lib-aso-grid" aria-label="畅销 App 商店页三连屏展台">
          <article v-for="item in items" :key="item.id" class="lib-aso-card">
            <div class="lib-aso-stage-deck" @click="openDetail(item.id)">
              <div v-if="asoShowcaseThumbs(item).length" class="lib-phone-trio">
                <div
                  v-for="(thumb, idx) in asoShowcaseThumbs(item)"
                  :key="thumb"
                  class="lib-phone-slot"
                  :class="`is-slot-${idx}`"
                >
                  <LibraryMedia :src="thumb" :alt="`${itemTitle(item)} 第 ${idx + 1} 屏`" fit="cover" position="top center" />
                </div>
              </div>
              <div v-else class="lib-phone-empty">暂无商店页截屏</div>

              <div class="lib-hover-actions" @click.stop>
                <button type="button" class="lib-hover-btn" @click="openDetail(item.id)">看无损原图</button>
                <button type="button" class="lib-hover-btn is-pri" @click="quickCopyAI(item, 'aso')">复制给 AI</button>
              </div>
            </div>

            <div class="lib-aso-foot">
              <div class="lib-aso-ident" @click="openDetail(item.id)">
                <div v-if="item.media_urls?.icon" class="lib-aso-app-icon">
                  <LibraryMedia :src="item.media_urls.icon" :alt="itemTitle(item)" fit="cover" position="center" />
                </div>
                <div class="lib-card-meta">
                  <h3 class="lib-card-title">{{ itemTitle(item) }}</h3>
                  <p class="lib-card-sub">
                    {{ itemCategory(item) }}
                    <template v-if="formatItemStat(item, 'aso')"> · {{ formatItemStat(item, 'aso') }}</template>
                  </p>
                </div>
              </div>
              <button type="button" class="lib-cta-pill" @click.stop="quickCopyAI(item, 'aso')">
                复制给 AI
              </button>
            </div>
          </article>
        </section>

        <!-- CHANNEL 4: PLAYBOOKS & DIRECTIONS — Magazine Cover Cards -->
        <section v-else class="lib-editorial-grid" aria-label="商业增长实战指南与方向参考">
          <article v-for="item in items" :key="item.id" class="lib-editorial-card">
            <div class="lib-editorial-media" @click="openDetail(item.id)">
              <LibraryMedia
                v-if="cardPreviewImage(item, activeTab)"
                :src="cardPreviewImage(item, activeTab)"
                :alt="itemTitle(item)"
                fit="cover"
                position="center"
              />
              <div v-else class="lib-direction-cover">
                <span class="lib-direction-grade">{{ badgeDisplayLabel(item, activeTab) || '精选方向' }}</span>
                <strong>{{ itemTitle(item) }}</strong>
              </div>

              <div v-if="cardPreviewImage(item, activeTab) && badgeDisplayLabel(item, activeTab)" class="lib-card-top-overlay">
                <span
                  class="lib-glass-badge"
                  :class="{ 'is-worth': item.fit_tag === 'domestic_direct' || item.grade === 'A' }"
                >
                  {{ badgeDisplayLabel(item, activeTab) }}
                </span>
              </div>
            </div>

            <div class="lib-editorial-body">
              <div class="lib-card-meta" @click="openDetail(item.id)">
                <h3 class="lib-card-title">{{ itemTitle(item) }}</h3>
                <p v-if="itemSummary(item)" class="lib-editorial-desc">{{ itemSummary(item) }}</p>
              </div>
              <div class="lib-editorial-foot">
                <span class="lib-cap-meta">{{ itemCategory(item) || formatItemStat(item, activeTab) }}</span>
                <div class="lib-editorial-btns">
                  <button type="button" class="lib-use-btn" @click="openDetail(item.id)">阅读全文</button>
                  <button type="button" class="lib-use-btn is-accent" @click="quickCopyAI(item, activeTab)">
                    发给 AI
                  </button>
                </div>
              </div>
            </div>
          </article>
        </section>

        <!-- Load More Pagination -->
        <footer v-if="hasMore" class="lib-loadmore-row">
          <button
            type="button"
            class="lib-loadmore-btn"
            :disabled="listLoading"
            @click="loadMore"
          >
            {{ listLoading ? '正在加载更多作品…' : `加载更多（已显示 ${items.length} / ${total}）` }}
          </button>
        </footer>
      </template>

      <!-- Split-Screen High-Res Detail Modal & Full-Res Lightbox -->
      <LibraryDetailModal
        :open="detailOpen"
        :loading="detailLoading"
        :error="detailError"
        :detail="activeDetail"
        @close="closeDetail"
        @retry="retryDetail"
        @handoff-workbench="handleWorkbenchHandoff"
      />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import {
  getLibraryItem,
  getLibraryMeta,
  listLibraryItems,
  type LibraryDetail,
  type LibraryItem,
  type LibraryMeta,
  type LibraryTab,
} from '@/api/library'
import { useClipboard } from '@/composables/useClipboard'
import LibraryMedia from '@/features/library/LibraryMedia.vue'
import LibraryDetailModal from '@/features/library/LibraryDetailModal.vue'
import { stageLibraryWorkbenchHandoff } from '@/features/library/handoff'
import {
  asoShowcaseThumbs,
  badgeDisplayLabel,
  buildQuickAIPrompt,
  cardPreviewImage,
  formatItemStat,
  hasSkillCompareImages,
  hasSkillCompareMedia,
  isRecommendedBadge,
  itemCategory,
  itemSummary,
  itemTitle,
  skillPreviewImage,
  styleTierLabel,
} from '@/features/library/formatters'

const VALID_TABS: LibraryTab[] = ['skills', 'ads', 'aso', 'playbooks', 'directions']

const primaryTabs: Array<{ key: LibraryTab; label: string }> = [
  { key: 'skills', label: 'AI 实测 Skill' },
  { key: 'ads', label: '爆款广告' },
  { key: 'aso', label: 'ASO 商店页' },
  { key: 'playbooks', label: '增长指南' },
]

const route = useRoute()
const router = useRouter()
const { copyToClipboard } = useClipboard()

function resolveTabFromRoute(raw: unknown): LibraryTab {
  const val = String(raw ?? '').trim().toLowerCase() as LibraryTab
  return VALID_TABS.includes(val) ? val : 'skills'
}

const activeTab = ref<LibraryTab>(resolveTabFromRoute(route.params.tab))
const searchInput = ref(typeof route.query.q === 'string' ? route.query.q : '')
const committedQuery = ref(searchInput.value.trim())
const selectedCat = ref(typeof route.query.cat === 'string' ? route.query.cat : '')
const selectedBadge = ref(typeof route.query.badge === 'string' ? route.query.badge : '')
const selectedKind = ref(typeof route.query.kind === 'string' ? route.query.kind : '')
const selectedTag = ref(typeof route.query.tag === 'string' ? route.query.tag : '')
const abOnly = ref(route.query.ab === '1')
const cliBarOpen = ref(false)

const meta = ref<LibraryMeta | null>(null)
const metaLoading = ref(true)

const items = ref<LibraryItem[]>([])
const total = ref(0)
const page = ref(1)
const hasMore = ref(false)
const listLoading = ref(false)
const listError = ref('')

// Per-hero card ON/OFF toggle state
const heroModes = reactive<Record<string, 'on' | 'off'>>({})

// Detail modal state
const detailOpen = ref(false)
const detailLoading = ref(false)
const detailError = ref('')
const activeDetailId = ref('')
const activeDetail = ref<LibraryDetail | null>(null)

let listAbort: AbortController | null = null
let detailAbort: AbortController | null = null
let searchTimer: ReturnType<typeof setTimeout> | null = null

const pageSize = computed(() => {
  if (activeTab.value === 'ads') return 25
  if (activeTab.value === 'aso') return 18
  return 24
})

const searchPlaceholder = computed(() => {
  if (activeTab.value === 'skills') return '搜索 Skill、UI 风格、海报、动效…'
  if (activeTab.value === 'ads') return '搜索爆款广告、品类、钩子…'
  if (activeTab.value === 'aso') return '搜索畅销 App、商店页风格…'
  return '搜索增长指南、方法论、方向…'
})

const categoryFacets = computed(() => {
  const cats = meta.value?.facets?.[activeTab.value]?.categories ?? []
  return cats.slice(0, activeTab.value === 'skills' ? 8 : 9)
})

const totalLabel = computed(() => {
  if (listLoading.value && !items.value.length) return '正在加载…'
  return `共 ${total.value} 条 · 登录可见`
})

const currentCliSearchCmd = computed(() => {
  const parts = ['ttapi library search']
  if (committedQuery.value) parts.push(JSON.stringify(committedQuery.value))
  parts.push(`--tab ${activeTab.value}`)
  if (selectedCat.value) parts.push(`--cat ${JSON.stringify(selectedCat.value)}`)
  if (selectedBadge.value === '值得装') parts.push('--worth')
  if (abOnly.value && activeTab.value === 'skills') parts.push('--ab')
  parts.push('--json')
  return parts.join(' ')
})

// Show 2-col Featured Hero Pair on unfiltered Skills landing view, and deduplicate from grid below
const showSkillsHeroPair = computed(() => {
  return (
    activeTab.value === 'skills' &&
    !committedQuery.value &&
    !selectedCat.value &&
    !selectedBadge.value &&
    !abOnly.value &&
    items.value.length >= 2
  )
})

const featuredSkills = computed(() => {
  if (!showSkillsHeroPair.value) return []
  const withCompare = items.value.filter(hasSkillCompareImages)
  const chosen = withCompare.length >= 2 ? withCompare.slice(0, 2) : items.value.slice(0, 2)
  return chosen
})

const gallerySkills = computed(() => {
  if (!featuredSkills.value.length) return items.value
  const featuredIds = new Set(featuredSkills.value.map((item) => item.id))
  return items.value.filter((item) => !featuredIds.has(item.id))
})

function isTabActive(key: LibraryTab): boolean {
  if (key === 'playbooks') {
    return activeTab.value === 'playbooks' || activeTab.value === 'directions'
  }
  return activeTab.value === key
}

function tabCount(key: LibraryTab): number {
  if (!meta.value?.counts) return 0
  if (key === 'playbooks') {
    return (meta.value.counts.playbooks ?? 0) + (meta.value.counts.directions ?? 0)
  }
  return meta.value.counts[key] ?? 0
}

function getHeroMode(id: string): 'on' | 'off' {
  return heroModes[id] ?? 'on'
}

function setHeroMode(id: string, mode: 'on' | 'off') {
  heroModes[id] = mode
}

function syncUrl(extraItemId?: string | null) {
  const nextQuery: Record<string, string> = {}
  if (committedQuery.value) nextQuery.q = committedQuery.value
  if (selectedCat.value) nextQuery.cat = selectedCat.value
  if (selectedBadge.value) nextQuery.badge = selectedBadge.value
  if (selectedKind.value) nextQuery.kind = selectedKind.value
  if (selectedTag.value) nextQuery.tag = selectedTag.value
  if (abOnly.value) nextQuery.ab = '1'

  const itemId = extraItemId === undefined ? (detailOpen.value ? activeDetailId.value : '') : (extraItemId ?? '')
  if (itemId) nextQuery.item = itemId

  void router.replace({
    name: 'Library',
    params: { tab: activeTab.value },
    query: nextQuery,
  })
}

async function fetchMeta() {
  metaLoading.value = true
  try {
    meta.value = await getLibraryMeta()
  } catch {
    meta.value = { enabled: true, counts: {} }
  } finally {
    metaLoading.value = false
  }
}

async function fetchItems(targetPage = 1, append = false) {
  if (meta.value && !meta.value.enabled) return
  listAbort?.abort()
  listAbort = new AbortController()
  listLoading.value = true
  listError.value = ''

  try {
    const res = await listLibraryItems(
      {
        tab: activeTab.value,
        q: committedQuery.value || undefined,
        cat: selectedCat.value || undefined,
        badge: selectedBadge.value || undefined,
        kind: selectedKind.value || undefined,
        tag: selectedTag.value || undefined,
        ab_only: activeTab.value === 'skills' ? abOnly.value : undefined,
        page: targetPage,
        page_size: pageSize.value,
      },
      listAbort.signal
    )

    if (!res.enabled) {
      meta.value = { ...(meta.value ?? { counts: {} }), enabled: false }
      items.value = []
      total.value = 0
      hasMore.value = false
      return
    }

    items.value = append ? [...items.value, ...res.items] : res.items
    total.value = res.total
    page.value = res.page
    hasMore.value = res.has_more
  } catch (err: unknown) {
    if ((err as { name?: string })?.name === 'CanceledError' || (err as { code?: string })?.code === 'ERR_CANCELED') {
      return
    }
    listError.value = err instanceof Error ? err.message : '请求素材列表失败，请稍后重试'
  } finally {
    listLoading.value = false
  }
}

function switchTab(nextTab: LibraryTab) {
  if (activeTab.value === nextTab) return
  activeTab.value = nextTab
  selectedCat.value = ''
  selectedBadge.value = ''
  selectedKind.value = ''
  selectedTag.value = ''
  abOnly.value = false
  syncUrl()
  void fetchItems(1, false)
}

function selectEditorialMode(nextTab: 'playbooks' | 'directions', tag: string) {
  activeTab.value = nextTab
  selectedCat.value = ''
  selectedBadge.value = ''
  selectedKind.value = ''
  abOnly.value = false
  selectedTag.value = tag
  syncUrl()
  void fetchItems(1, false)
}

function resetSubFilters() {
  selectedCat.value = ''
  selectedBadge.value = ''
  selectedKind.value = ''
  selectedTag.value = ''
  abOnly.value = false
  syncUrl()
  void fetchItems(1, false)
}

function clearAllFilters() {
  searchInput.value = ''
  committedQuery.value = ''
  resetSubFilters()
}

function toggleCategory(cat: string) {
  selectedCat.value = selectedCat.value === cat ? '' : cat
  syncUrl()
  void fetchItems(1, false)
}

function toggleBadge(badge: string) {
  selectedBadge.value = selectedBadge.value === badge ? '' : badge
  syncUrl()
  void fetchItems(1, false)
}

function toggleKind(kind: string) {
  selectedKind.value = selectedKind.value === kind ? '' : kind
  syncUrl()
  void fetchItems(1, false)
}

function toggleAbOnly() {
  abOnly.value = !abOnly.value
  syncUrl()
  void fetchItems(1, false)
}

function commitSearchNow() {
  if (searchTimer) {
    clearTimeout(searchTimer)
    searchTimer = null
  }
  const next = searchInput.value.trim()
  if (next === committedQuery.value) return
  committedQuery.value = next
  syncUrl()
  void fetchItems(1, false)
}

function clearSearch() {
  searchInput.value = ''
  commitSearchNow()
}

function loadMore() {
  if (listLoading.value || !hasMore.value) return
  void fetchItems(page.value + 1, true)
}

async function openDetail(id: string, updateRoute = true) {
  if (!id) return
  activeDetailId.value = id
  detailOpen.value = true
  detailLoading.value = true
  detailError.value = ''
  activeDetail.value = null
  if (updateRoute) syncUrl(id)

  detailAbort?.abort()
  detailAbort = new AbortController()

  try {
    activeDetail.value = await getLibraryItem(id, detailAbort.signal)
  } catch (err: unknown) {
    if ((err as { name?: string })?.name === 'CanceledError' || (err as { code?: string })?.code === 'ERR_CANCELED') {
      return
    }
    detailError.value = err instanceof Error ? err.message : '加载素材详情失败'
  } finally {
    detailLoading.value = false
  }
}

function closeDetail() {
  detailAbort?.abort()
  detailOpen.value = false
  activeDetailId.value = ''
  activeDetail.value = null
  detailError.value = ''
  syncUrl(null)
}

function retryDetail() {
  if (activeDetailId.value) {
    void openDetail(activeDetailId.value, false)
  }
}

function handleWorkbenchHandoff(targetRoute: string) {
  if (!activeDetail.value) return
  const staged = stageLibraryWorkbenchHandoff(activeDetail.value)
  closeDetail()
  void router.push({
    path: targetRoute,
    query: { from_library: staged.ref_id },
  })
}

function copyText(text: string, message: string) {
  void copyToClipboard(text, message)
}

function copyCliSearch() {
  void copyToClipboard(currentCliSearchCmd.value, '已复制 ttapi library 检索命令')
}

function quickCopyAI(item: LibraryItem, tab: LibraryTab) {
  const prompt = buildQuickAIPrompt(item, tab)
  void copyToClipboard(prompt, `已复制「${itemTitle(item)}」给 AI 的完整指令`)
}

watch(searchInput, (value) => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    const trimmed = value.trim()
    if (trimmed === committedQuery.value) return
    committedQuery.value = trimmed
    syncUrl()
    void fetchItems(1, false)
  }, 260)
})

watch(
  () => route.params.tab,
  (nextParam) => {
    const resolved = resolveTabFromRoute(nextParam)
    if (resolved !== activeTab.value) {
      activeTab.value = resolved
      void fetchItems(1, false)
    }
  }
)

watch(
  () => route.query.item,
  (nextItem) => {
    const id = typeof nextItem === 'string' ? nextItem.trim() : ''
    if (id && id !== activeDetailId.value) {
      void openDetail(id, false)
    } else if (!id && detailOpen.value) {
      detailOpen.value = false
      activeDetailId.value = ''
      activeDetail.value = null
    }
  }
)

onMounted(async () => {
  await fetchMeta()
  if (meta.value?.enabled !== false) {
    await fetchItems(1, false)
    const initialItem = typeof route.query.item === 'string' ? route.query.item.trim() : ''
    if (initialItem) {
      void openDetail(initialItem, false)
    }
  }
})

onBeforeUnmount(() => {
  if (searchTimer) clearTimeout(searchTimer)
  listAbort?.abort()
  detailAbort?.abort()
})
</script>

<style scoped>
.lib-page {
  --lib-surface: var(--us-bg-surface, #ffffff);
  --lib-surface-hover: var(--us-bg-surface-hover, #f4f6fb);
  --lib-stage-bg: rgba(12, 16, 26, 0.35);
  --lib-border: var(--us-border-subtle, rgba(15, 23, 42, 0.1));
  --lib-border-strong: var(--us-border-strong, rgba(15, 23, 42, 0.18));
  --lib-text: var(--us-text-primary, #11131a);
  --lib-text-secondary: var(--us-text-secondary, #52576a);
  --lib-text-muted: var(--us-text-muted, #7b8094);
  --lib-primary-bg: var(--us-btn-primary-bg, #11131a);
  --lib-primary-fg: var(--us-btn-primary-fg, #ffffff);
  --lib-input-bg: var(--us-bg-input, rgba(15, 23, 42, 0.05));

  display: flex;
  flex-direction: column;
  gap: 14px;
  max-width: 1480px;
  margin: 0 auto;
  padding-bottom: 36px;
  color: var(--lib-text);
}

:global([data-user-theme='light']) .lib-page {
  --lib-stage-bg: #eef1f7;
}

/* 1. Thin Floating Control Dock */
.lib-dock {
  position: sticky;
  top: 8px;
  z-index: 20;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  padding: 8px 10px;
  border-radius: 16px;
  border: 1px solid var(--lib-border-strong);
  background: var(--lib-surface);
  backdrop-filter: blur(14px);
  -webkit-backdrop-filter: blur(14px);
  box-shadow: 0 12px 30px -22px rgba(0, 0, 0, 0.55);
}

.lib-dock-tabs {
  display: flex;
  align-items: center;
  gap: 4px;
  flex-wrap: wrap;
}

.lib-tab-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 7px 13px;
  border-radius: 10px;
  border: 0;
  background: transparent;
  color: var(--lib-text-secondary);
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  white-space: nowrap;
  transition: background 0.15s ease, color 0.15s ease;
}

.lib-tab-btn:hover {
  color: var(--lib-text);
  background: var(--lib-input-bg);
}

.lib-tab-btn.is-active {
  background: var(--lib-primary-bg);
  color: var(--lib-primary-fg);
}

.lib-tab-count {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 11.5px;
  opacity: 0.72;
}

.lib-dock-tools {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-left: auto;
}

.lib-search-box {
  position: relative;
  display: flex;
  align-items: center;
  width: 240px;
}

.lib-search-icon {
  position: absolute;
  left: 10px;
  width: 15px;
  height: 15px;
  color: var(--lib-text-muted);
  pointer-events: none;
}

.lib-search-input {
  width: 100%;
  padding: 7px 28px 7px 32px;
  border-radius: 10px;
  border: 1px solid var(--lib-border);
  background: var(--lib-input-bg);
  color: var(--lib-text);
  font-size: 12.5px;
  outline: none;
  transition: border-color 0.15s ease;
}

.lib-search-input:focus {
  border-color: var(--us-accent, #818cf8);
}

.lib-search-clear {
  position: absolute;
  right: 7px;
  width: 18px;
  height: 18px;
  border-radius: 999px;
  border: 0;
  background: var(--lib-border);
  color: var(--lib-text);
  font-size: 13px;
  line-height: 1;
  cursor: pointer;
}

.lib-cli-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 7px 12px;
  border-radius: 10px;
  border: 1px solid var(--lib-border-strong);
  background: var(--lib-input-bg);
  color: var(--lib-text);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 12px;
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
  transition: border-color 0.15s ease, background 0.15s ease;
}

.lib-cli-pill:hover,
.lib-cli-pill.is-open {
  border-color: var(--us-accent, #818cf8);
}

.lib-cli-prompt {
  color: var(--us-accent, #a78bfa);
}

/* Collapsible CLI Strip */
.lib-cli-strip {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  padding: 10px 14px;
  border-radius: 12px;
  border: 1px solid var(--lib-border);
  background: var(--lib-surface);
}

.lib-cli-strip-copy {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  font-size: 12.5px;
  color: var(--lib-text-secondary);
}

.lib-cli-strip-copy code {
  padding: 4px 9px;
  border-radius: 8px;
  background: var(--lib-input-bg);
  color: var(--lib-text);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 12px;
}

.lib-cli-strip-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.lib-mini-pill {
  padding: 6px 12px;
  border-radius: 9px;
  border: 1px solid var(--lib-border-strong);
  background: var(--lib-input-bg);
  color: var(--lib-text);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}

.lib-mini-pill.is-solid {
  background: var(--lib-primary-bg);
  color: var(--lib-primary-fg);
  border-color: transparent;
}

/* 2. Sub-filter bar */
.lib-subbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  padding: 0 2px;
}

.lib-chip-row {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.lib-chip {
  padding: 5px 12px;
  border-radius: 999px;
  border: 1px solid var(--lib-border);
  background: var(--lib-surface);
  color: var(--lib-text-secondary);
  font-size: 12px;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  transition: border-color 0.15s ease, color 0.15s ease, background 0.15s ease;
}

.lib-chip:hover {
  color: var(--lib-text);
  border-color: var(--lib-border-strong);
}

.lib-chip.is-on {
  background: var(--lib-primary-bg);
  color: var(--lib-primary-fg);
  border-color: transparent;
  font-weight: 600;
}

.lib-chip-sep {
  width: 1px;
  height: 16px;
  margin: 0 2px;
  background: var(--lib-border-strong);
}

.lib-subbar-meta {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--lib-text-muted);
  white-space: nowrap;
}

.lib-live-dot {
  width: 7px;
  height: 7px;
  border-radius: 999px;
  background: #10b981;
}

/* 3. Featured Hero Pair (Skills) */
.lib-hero-pair {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px;
}

.lib-hero-card {
  display: flex;
  flex-direction: column;
  border-radius: 16px;
  overflow: hidden;
  border: 1px solid var(--lib-border);
  background: var(--lib-surface);
  transition: border-color 0.2s ease, transform 0.2s ease;
}

.lib-hero-card:hover {
  border-color: var(--lib-border-strong);
}

.lib-hero-stage {
  position: relative;
  aspect-ratio: 16 / 10;
  overflow: hidden;
  cursor: pointer;
  background: var(--lib-stage-bg);
}

.lib-hero-stage :deep(img) {
  transition: transform 0.35s cubic-bezier(0.2, 0.7, 0.2, 1);
}

.lib-hero-card:hover .lib-hero-stage :deep(img) {
  transform: scale(1.02);
}

.lib-hero-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 11px 14px;
}

/* Overlays on Artwork (Quiet at rest, high-contrast glass) */
.lib-card-top-overlay {
  position: absolute;
  top: 10px;
  left: 10px;
  right: 10px;
  z-index: 3;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  pointer-events: none;
}

.lib-glass-badge {
  pointer-events: auto;
  padding: 3px 9px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 700;
  color: #ffffff;
  background: rgba(12, 14, 20, 0.74);
  border: 1px solid rgba(255, 255, 255, 0.18);
  backdrop-filter: blur(8px);
  white-space: nowrap;
}

.lib-glass-badge.is-worth {
  background: rgba(13, 122, 83, 0.88);
  border-color: rgba(167, 243, 208, 0.35);
}

.lib-ab-switch {
  pointer-events: auto;
  display: inline-flex;
  align-items: center;
  padding: 2px;
  border-radius: 999px;
  background: rgba(12, 14, 20, 0.8);
  border: 1px solid rgba(255, 255, 255, 0.2);
  backdrop-filter: blur(8px);
  margin-left: auto;
}

.lib-ab-switch button {
  padding: 3px 9px;
  border-radius: 999px;
  border: 0;
  background: transparent;
  color: rgba(255, 255, 255, 0.74);
  font-size: 11px;
  font-weight: 700;
  cursor: pointer;
}

.lib-ab-switch button.is-on {
  background: #ffffff;
  color: #0e1118;
}

.lib-hover-actions {
  position: absolute;
  left: 10px;
  right: 10px;
  bottom: 10px;
  z-index: 3;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  opacity: 0;
  transform: translateY(5px);
  transition: opacity 0.18s ease, transform 0.18s ease;
}

.lib-skill-card:hover .lib-hover-actions,
.lib-aso-card:hover .lib-hover-actions,
.lib-skill-card:focus-within .lib-hover-actions,
.lib-aso-card:focus-within .lib-hover-actions {
  opacity: 1;
  transform: none;
}

.lib-hover-btn {
  padding: 5px 11px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.24);
  background: rgba(12, 14, 20, 0.86);
  color: #ffffff;
  font-size: 11.5px;
  font-weight: 600;
  backdrop-filter: blur(8px);
  white-space: nowrap;
  cursor: pointer;
}

.lib-hover-btn.is-pri {
  background: #ffffff;
  color: #0e1118;
  border-color: #ffffff;
}

/* Shared Card Typography & CTA */
.lib-card-meta {
  min-width: 0;
  flex: 1;
  cursor: pointer;
}

.lib-card-title {
  margin: 0;
  font-size: 13.5px;
  font-weight: 600;
  line-height: 1.35;
  color: var(--lib-text);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.lib-card-sub {
  margin: 2px 0 0;
  font-size: 12px;
  color: var(--lib-text-secondary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.lib-cap-meta {
  display: block;
  margin-top: 2px;
  font-size: 11.5px;
  color: var(--lib-text-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.lib-cta-pill {
  flex-shrink: 0;
  padding: 6px 13px;
  border-radius: 999px;
  border: 0;
  background: var(--lib-primary-bg);
  color: var(--lib-primary-fg);
  font-size: 12px;
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
  transition: opacity 0.15s ease;
}

.lib-cta-pill:hover {
  opacity: 0.88;
}

.lib-use-btn {
  flex-shrink: 0;
  padding: 5px 10px;
  border-radius: 8px;
  border: 1px solid var(--lib-border-strong);
  background: var(--lib-input-bg);
  color: var(--lib-text);
  font-size: 11.5px;
  font-weight: 600;
  cursor: pointer;
  white-space: nowrap;
}

.lib-use-btn:hover {
  border-color: var(--us-accent, #818cf8);
}

.lib-use-btn.is-accent {
  background: var(--lib-primary-bg);
  color: var(--lib-primary-fg);
  border-color: transparent;
}

/* 4. Skills Pure Image Gallery (4 cols desktop) */
.lib-skills-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 14px;
}

.lib-skill-card {
  display: flex;
  flex-direction: column;
  border-radius: 14px;
  overflow: hidden;
  border: 1px solid var(--lib-border);
  background: var(--lib-surface);
  transition: border-color 0.2s ease, transform 0.2s ease;
}

.lib-skill-card:hover {
  border-color: var(--lib-border-strong);
  transform: translateY(-2px);
}

.lib-skill-media {
  position: relative;
  aspect-ratio: 16 / 10;
  overflow: hidden;
  cursor: pointer;
  background: var(--lib-stage-bg);
}

.lib-skill-media :deep(img) {
  transition: transform 0.35s cubic-bezier(0.2, 0.7, 0.2, 1);
}

.lib-skill-card:hover .lib-skill-media :deep(img) {
  transform: scale(1.03);
}

.lib-skill-cap {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 9px 11px 10px;
}

/* 5. Ads 9:16 Vertical Wall (5 cols desktop) */
.lib-ads-grid {
  display: grid;
  grid-template-columns: repeat(5, minmax(0, 1fr));
  gap: 14px;
}

.lib-ad-card {
  border-radius: 15px;
  overflow: hidden;
  border: 1px solid var(--lib-border);
  background: #0a0d14;
  cursor: pointer;
  transition: border-color 0.2s ease, transform 0.2s ease;
}

.lib-ad-card:hover {
  border-color: var(--lib-border-strong);
  transform: translateY(-2px);
}

.lib-ad-media {
  position: relative;
  aspect-ratio: 9 / 15.5;
  overflow: hidden;
}

.lib-ad-media :deep(img) {
  transition: transform 0.35s cubic-bezier(0.2, 0.7, 0.2, 1);
}

.lib-ad-card:hover .lib-ad-media :deep(img) {
  transform: scale(1.03);
}

.lib-ad-gradient {
  position: absolute;
  inset: auto 0 0 0;
  z-index: 3;
  display: flex;
  flex-direction: column;
  gap: 5px;
  padding: 42px 11px 11px;
  background: linear-gradient(180deg, transparent 0%, rgba(8, 10, 16, 0.72) 52%, rgba(8, 10, 16, 0.94) 100%);
  color: #ffffff;
}

.lib-ad-stat {
  font-size: 11.5px;
  font-weight: 700;
  color: #a7f3d0;
}

.lib-ad-title {
  margin: 0;
  font-size: 13px;
  font-weight: 600;
  line-height: 1.35;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.lib-ad-hover-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  margin-top: 4px;
  opacity: 0;
  max-height: 0;
  overflow: hidden;
  transition: opacity 0.18s ease, max-height 0.18s ease;
}

.lib-ad-card:hover .lib-ad-hover-row,
.lib-ad-card:focus-within .lib-ad-hover-row {
  opacity: 1;
  max-height: 36px;
}

/* 6. ASO 3-Phone Showcase Stage (3 cols desktop) */
.lib-aso-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 16px;
}

.lib-aso-card {
  display: flex;
  flex-direction: column;
  border-radius: 16px;
  overflow: hidden;
  border: 1px solid var(--lib-border);
  background: var(--lib-surface);
  transition: border-color 0.2s ease, transform 0.2s ease;
}

.lib-aso-card:hover {
  border-color: var(--lib-border-strong);
  transform: translateY(-2px);
}

.lib-aso-stage-deck {
  position: relative;
  padding: 18px 14px 14px;
  background:
    radial-gradient(75% 65% at 50% 0%, rgba(167, 139, 250, 0.14), transparent 72%),
    var(--lib-stage-bg);
  cursor: pointer;
}

.lib-phone-trio {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 9px;
  align-items: end;
}

.lib-phone-slot {
  aspect-ratio: 9 / 19;
  border-radius: 13px;
  overflow: hidden;
  border: 1px solid rgba(255, 255, 255, 0.16);
  box-shadow: 0 12px 24px -10px rgba(0, 0, 0, 0.55);
  transition: transform 0.28s cubic-bezier(0.2, 0.7, 0.2, 1);
}

.lib-phone-slot.is-slot-1 {
  transform: translateY(-6px);
}

.lib-aso-card:hover .lib-phone-slot.is-slot-1 {
  transform: translateY(-11px);
}

.lib-phone-empty {
  height: 190px;
  display: grid;
  place-items: center;
  font-size: 12.5px;
  color: var(--lib-text-muted);
}

.lib-aso-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 11px 13px;
}

.lib-aso-ident {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  flex: 1;
  cursor: pointer;
}

.lib-aso-app-icon {
  width: 36px;
  height: 36px;
  flex-shrink: 0;
  border-radius: 9px;
  overflow: hidden;
  border: 1px solid var(--lib-border-strong);
}

/* 7. Playbooks & Directions Editorial Grid */
.lib-editorial-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 16px;
}

.lib-editorial-card {
  display: flex;
  flex-direction: column;
  border-radius: 15px;
  overflow: hidden;
  border: 1px solid var(--lib-border);
  background: var(--lib-surface);
  transition: border-color 0.2s ease, transform 0.2s ease;
}

.lib-editorial-card:hover {
  border-color: var(--lib-border-strong);
  transform: translateY(-2px);
}

.lib-editorial-media {
  position: relative;
  aspect-ratio: 16 / 9.5;
  overflow: hidden;
  cursor: pointer;
  background: var(--lib-stage-bg);
}

.lib-direction-cover {
  width: 100%;
  height: 100%;
  display: flex;
  flex-direction: column;
  justify-content: flex-end;
  gap: 8px;
  padding: 18px;
  background:
    radial-gradient(70% 60% at 15% 15%, rgba(167, 139, 250, 0.24), transparent 65%),
    linear-gradient(155deg, rgba(25, 31, 48, 0.96), rgba(14, 17, 26, 0.98));
  color: #ffffff;
}

.lib-direction-grade {
  align-self: flex-start;
  padding: 3px 9px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 700;
  background: rgba(167, 139, 250, 0.22);
  color: #ddd6fe;
}

.lib-direction-cover strong {
  font-size: 15.5px;
  line-height: 1.4;
}

.lib-editorial-body {
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  gap: 12px;
  flex: 1;
  padding: 13px 14px;
}

.lib-editorial-desc {
  margin: 6px 0 0;
  font-size: 12.5px;
  line-height: 1.55;
  color: var(--lib-text-secondary);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.lib-editorial-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.lib-editorial-btns {
  display: flex;
  align-items: center;
  gap: 6px;
}

/* Skeletons, Empty States & Load More */
.lib-skel-card {
  border-radius: 14px;
  background:
    linear-gradient(110deg, transparent 22%, rgba(255, 255, 255, 0.08) 44%, transparent 66%),
    var(--lib-surface);
  background-size: 220% 100%;
  border: 1px solid var(--lib-border);
  animation: lib-skel 1.3s linear infinite;
}

.lib-skel-card.is-wide {
  aspect-ratio: 16 / 12;
}

.lib-skel-card.is-portrait {
  aspect-ratio: 9 / 15.5;
}

.lib-skel-card.is-aso {
  height: 290px;
}

.lib-empty-panel {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  padding: 64px 20px;
  border-radius: 16px;
  border: 1px dashed var(--lib-border-strong);
  background: var(--lib-surface);
  text-align: center;
}

.lib-empty-panel h2 {
  margin: 0;
  font-size: 17px;
  font-weight: 700;
}

.lib-empty-panel p {
  margin: 0;
  max-width: 460px;
  font-size: 13px;
  line-height: 1.6;
  color: var(--lib-text-secondary);
}

.lib-loadmore-row {
  display: flex;
  justify-content: center;
  padding-top: 8px;
}

.lib-loadmore-btn {
  padding: 10px 24px;
  border-radius: 999px;
  border: 1px solid var(--lib-border-strong);
  background: var(--lib-surface);
  color: var(--lib-text);
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  transition: border-color 0.15s ease, background 0.15s ease;
}

.lib-loadmore-btn:hover:not(:disabled) {
  border-color: var(--us-accent, #818cf8);
  background: var(--lib-surface-hover);
}

.lib-loadmore-btn:disabled {
  opacity: 0.6;
  cursor: wait;
}

@keyframes lib-skel {
  to {
    background-position: -220% 0;
  }
}

/* Touch devices: keep primary card overlay controls reachable without hover */
@media (hover: none) {
  .lib-hover-actions {
    opacity: 1;
    transform: none;
  }

  .lib-ad-hover-row {
    opacity: 1;
    max-height: 36px;
  }
}

/* Responsive Breakpoints */
@media (max-width: 1260px) {
  .lib-skills-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }

  .lib-ads-grid {
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }

  .lib-aso-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 920px) {
  .lib-hero-pair {
    grid-template-columns: 1fr;
  }

  .lib-skills-grid,
  .lib-editorial-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .lib-ads-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }

  .lib-search-box {
    width: 190px;
  }
}

@media (max-width: 640px) {
  .lib-dock-tools {
    width: 100%;
    margin-left: 0;
  }

  .lib-search-box {
    flex: 1;
    width: auto;
  }

  .lib-skills-grid,
  .lib-aso-grid,
  .lib-editorial-grid {
    grid-template-columns: 1fr;
  }

  .lib-ads-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>
