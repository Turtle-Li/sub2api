<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="lib-modal-backdrop"
      role="dialog"
      aria-modal="true"
      :aria-label="modalTitle"
      @click.self="$emit('close')"
    >
      <div class="lib-modal-sheet" :class="{ 'is-reading-layout': isReadingOnly }">
        <button
          type="button"
          class="lib-modal-close"
          aria-label="关闭详情弹窗"
          @click="$emit('close')"
        >
          <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.8">
            <path stroke-linecap="round" d="M5.5 5.5l9 9M14.5 5.5l-9 9" />
          </svg>
        </button>

        <div v-if="loading" class="lib-modal-state">
          <div class="lib-modal-spinner" aria-hidden="true" />
          <p>正在加载高清素材与实测详情…</p>
        </div>

        <div v-else-if="error" class="lib-modal-state">
          <p class="lib-modal-error">{{ error }}</p>
          <button type="button" class="lib-btn is-primary" @click="$emit('retry')">重新加载</button>
        </div>

        <template v-else-if="detail">
          <!-- Left Visual Showcase Stage (60%) -->
          <section class="lib-stage-col" aria-label="视觉预览舞台">
            <!-- SKILLS: ON vs OFF Curtain / Side-by-Side / 60fps Video Compare -->
            <template v-if="detail.tab === 'skills'">
              <div class="lib-stage-toolbar">
                <div class="lib-stage-seg" role="group" aria-label="对比模式">
                  <button
                    v-if="hasImgCompare"
                    type="button"
                    class="lib-seg-btn"
                    :class="{ 'is-active': skillMediaMode === 'image' && compareLayout === 'split' }"
                    @click="skillMediaMode = 'image'; compareLayout = 'split'"
                  >
                    卷帘对比
                  </button>
                  <button
                    v-if="hasImgCompare"
                    type="button"
                    class="lib-seg-btn"
                    :class="{ 'is-active': skillMediaMode === 'image' && compareLayout === 'side' }"
                    @click="skillMediaMode = 'image'; compareLayout = 'side'"
                  >
                    并排对比
                  </button>
                  <button
                    v-if="hasVideoCompare"
                    type="button"
                    class="lib-seg-btn"
                    :class="{ 'is-active': skillMediaMode === 'video' }"
                    @click="skillMediaMode = 'video'"
                  >
                    60fps 对比录屏
                  </button>
                </div>

                <div class="lib-stage-tools-right">
                  <button
                    v-if="skillMediaMode === 'video' && hasVideoCompare"
                    type="button"
                    class="lib-stage-chip"
                    @click="syncPlayVideos"
                  >
                    同步重播
                  </button>
                  <button
                    v-if="lightboxImages.length"
                    type="button"
                    class="lib-stage-chip"
                    @click="openLightbox(0)"
                  >
                    全屏看大图
                  </button>
                </div>
              </div>

              <!-- 60fps Video Compare -->
              <div v-if="skillMediaMode === 'video' && hasVideoCompare" class="lib-video-compare">
                <figure class="lib-compare-pane">
                  <span class="lib-pane-tag is-on">ON · 加载 Skill</span>
                  <div class="lib-pane-box">
                    <LibraryMedia
                      ref="onVideoRef"
                      kind="video"
                      :src="detail.item.media_urls?.on_clip"
                      :poster="detail.item.media_urls?.on_img || detail.item.media_urls?.thumb"
                      :alt="`${modalTitle} ON 录屏`"
                      fit="contain"
                      position="center"
                      loop
                    />
                  </div>
                </figure>
                <figure class="lib-compare-pane">
                  <span class="lib-pane-tag is-off">OFF · 裸模基线</span>
                  <div class="lib-pane-box">
                    <LibraryMedia
                      ref="offVideoRef"
                      kind="video"
                      :src="detail.item.media_urls?.off_clip"
                      :poster="detail.item.media_urls?.off_img"
                      :alt="`${modalTitle} OFF 录屏`"
                      fit="contain"
                      position="center"
                      loop
                    />
                  </div>
                </figure>
              </div>

              <!-- Image Curtain Split (True clip-path, zero distortion) -->
              <div
                v-else-if="hasImgCompare && compareLayout === 'split'"
                ref="curtainRef"
                class="lib-curtain-stage"
                @pointerdown="startCurtainDrag"
                @pointermove="moveCurtainDrag"
                @pointerup="stopCurtainDrag"
                @pointercancel="stopCurtainDrag"
              >
                <div class="lib-curtain-layer is-base">
                  <LibraryMedia
                    :src="detail.item.media_urls?.off_img"
                    :alt="`${modalTitle} OFF 裸模效果`"
                    fit="cover"
                    position="top center"
                    eager
                  />
                </div>
                <div
                  class="lib-curtain-layer is-overlay"
                  :style="{ clipPath: `inset(0 ${100 - compareSplit}% 0 0)` }"
                >
                  <LibraryMedia
                    :src="detail.item.media_urls?.on_img"
                    :alt="`${modalTitle} ON 实测效果`"
                    fit="cover"
                    position="top center"
                    eager
                  />
                </div>

                <span class="lib-curtain-label is-left">ON · 实测</span>
                <span class="lib-curtain-label is-right">OFF · 裸模</span>

                <div class="lib-curtain-divider" :style="{ left: `${compareSplit}%` }" aria-hidden="true">
                  <div class="lib-curtain-handle">
                    <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.8">
                      <path stroke-linecap="round" stroke-linejoin="round" d="M7 6l-4 4 4 4M13 6l4 4-4 4" />
                    </svg>
                  </div>
                </div>

                <input
                  v-model.number="compareSplit"
                  type="range"
                  min="4"
                  max="96"
                  step="1"
                  class="lib-curtain-range"
                  aria-label="左右拖动对比 ON 实测与 OFF 裸模效果"
                >
              </div>

              <!-- Side-by-Side Image Compare (Mutually exclusive with split) -->
              <div v-else-if="hasImgCompare && compareLayout === 'side'" class="lib-side-compare">
                <figure class="lib-compare-pane">
                  <span class="lib-pane-tag is-on">ON · 加载 Skill</span>
                  <div class="lib-pane-box is-clickable" @click="openLightbox(0)">
                    <LibraryMedia
                      :src="detail.item.media_urls?.on_img"
                      :alt="`${modalTitle} ON 实测`"
                      fit="cover"
                      position="top center"
                      eager
                    />
                  </div>
                </figure>
                <figure class="lib-compare-pane">
                  <span class="lib-pane-tag is-off">OFF · 裸模基线</span>
                  <div class="lib-pane-box is-clickable" @click="openLightbox(1)">
                    <LibraryMedia
                      :src="detail.item.media_urls?.off_img"
                      :alt="`${modalTitle} OFF 裸模`"
                      fit="cover"
                      position="top center"
                      eager
                    />
                  </div>
                </figure>
              </div>

              <!-- Single Loop Video Preview (when Skill has animated loop but no split compare) -->
              <div v-else-if="detail.item.media_urls?.loop" class="lib-single-stage">
                <LibraryMedia
                  kind="video"
                  :src="detail.item.media_urls.loop"
                  :poster="primarySingleImage"
                  :alt="modalTitle"
                  fit="contain"
                  position="center"
                  autoplay
                  muted
                  loop
                />
              </div>

              <!-- Single Preview Fallback -->
              <div v-else class="lib-single-stage is-clickable" @click="lightboxImages.length && openLightbox(0)">
                <LibraryMedia
                  :src="primarySingleImage"
                  :alt="modalTitle"
                  fit="cover"
                  position="top center"
                  eager
                />
              </div>

              <!-- Extra Preview Strip if Skill has multiple preview_images -->
              <div v-if="extraSkillPreviews.length > 1" class="lib-thumb-strip">
                <button
                  v-for="(img, idx) in extraSkillPreviews"
                  :key="img"
                  type="button"
                  class="lib-strip-item"
                  @click="openLightbox(idx)"
                >
                  <LibraryMedia :src="img" :alt="`预览图 ${idx + 1}`" position="top center" />
                </button>
              </div>
            </template>

            <!-- ADS: Full 9:16 Video Player OR Multi-Slide Photo Carousel -->
            <template v-else-if="detail.tab === 'ads'">
              <div v-if="detail.item.media_urls?.video" class="lib-ad-theater">
                <div class="lib-ad-video-shell">
                  <LibraryMedia
                    kind="video"
                    :src="detail.item.media_urls.video"
                    :poster="detail.item.media_urls.thumb"
                    :alt="modalTitle"
                    fit="contain"
                    position="center"
                    preload="auto"
                  />
                </div>
              </div>

              <div v-else class="lib-carousel-stage">
                <div class="lib-stage-toolbar">
                  <span class="lib-stage-counter">
                    第 {{ activeSlideIndex + 1 }} / {{ Math.max(adSlides.length, 1) }} 张图文
                  </span>
                  <div class="lib-stage-tools-right">
                    <button
                      v-if="adSlides.length > 1"
                      type="button"
                      class="lib-stage-chip"
                      @click="stepSlide(-1)"
                    >
                      上一张
                    </button>
                    <button
                      v-if="adSlides.length > 1"
                      type="button"
                      class="lib-stage-chip"
                      @click="stepSlide(1)"
                    >
                      下一张
                    </button>
                    <button
                      v-if="adSlides.length"
                      type="button"
                      class="lib-stage-chip"
                      @click="openLightbox(activeSlideIndex)"
                    >
                      放大看原图
                    </button>
                  </div>
                </div>

                <div class="lib-carousel-main is-clickable" @click="openLightbox(activeSlideIndex)">
                  <LibraryMedia
                    :src="adSlides[activeSlideIndex] || detail.item.media_urls?.thumb"
                    :alt="`${modalTitle} 第 ${activeSlideIndex + 1} 张`"
                    fit="contain"
                    position="center"
                    eager
                  />
                </div>

                <div v-if="adSlides.length > 1" class="lib-thumb-strip">
                  <button
                    v-for="(slide, idx) in adSlides"
                    :key="slide"
                    type="button"
                    class="lib-strip-item is-portrait"
                    :class="{ 'is-active': idx === activeSlideIndex }"
                    @click="activeSlideIndex = idx"
                  >
                    <LibraryMedia :src="slide" :alt="`轮播图 ${idx + 1}`" position="center" />
                  </button>
                </div>
              </div>
            </template>

            <!-- ASO: High-Res Phone Showcase + 1290x2796 Full-Res Lightbox Trigger -->
            <template v-else-if="detail.tab === 'aso'">
              <div class="lib-aso-stage">
                <div class="lib-stage-toolbar">
                  <div class="lib-aso-app-head">
                    <div v-if="detail.item.media_urls?.icon" class="lib-aso-icon">
                      <LibraryMedia :src="detail.item.media_urls.icon" :alt="modalTitle" position="center" />
                    </div>
                    <div class="lib-aso-app-meta">
                      <strong>{{ modalTitle }}</strong>
                      <span>第 {{ activeShotIndex + 1 }} / {{ Math.max(asoFullShots.length, 1) }} 屏 · 1290×2796 无损原图</span>
                    </div>
                  </div>
                  <button
                    v-if="asoFullShots.length"
                    type="button"
                    class="lib-stage-chip is-highlight"
                    @click="openLightbox(activeShotIndex)"
                  >
                    无损原图灯箱
                  </button>
                </div>

                <div class="lib-aso-main-screen is-clickable" @click="openLightbox(activeShotIndex)">
                  <div class="lib-aso-phone-frame">
                    <LibraryMedia
                      :src="asoFullShots[activeShotIndex]"
                      :alt="`${modalTitle} 商店页第 ${activeShotIndex + 1} 屏`"
                      fit="contain"
                      position="center"
                      eager
                    />
                  </div>
                </div>

                <div v-if="asoThumbStrip.length > 1" class="lib-thumb-strip">
                  <button
                    v-for="(thumb, idx) in asoThumbStrip"
                    :key="thumb"
                    type="button"
                    class="lib-strip-item is-phone"
                    :class="{ 'is-active': idx === activeShotIndex }"
                    @click="activeShotIndex = idx"
                  >
                    <LibraryMedia :src="thumb" :alt="`商店页缩略图 ${idx + 1}`" position="top center" />
                  </button>
                </div>
              </div>
            </template>

            <!-- PLAYBOOKS & DIRECTIONS: Editorial Cover + Quick Facts -->
            <template v-else>
              <div class="lib-editorial-stage">
                <div
                  v-if="primarySingleImage"
                  class="lib-editorial-cover is-clickable"
                  @click="openLightbox(0)"
                >
                  <LibraryMedia :src="primarySingleImage" :alt="modalTitle" fit="cover" position="center" eager />
                </div>
                <div v-else class="lib-editorial-poster">
                  <span class="lib-editorial-grade">{{ badgeLabel || '方向参考' }}</span>
                  <h3>{{ modalTitle }}</h3>
                  <p v-if="modalSummary">{{ modalSummary }}</p>
                </div>
                <div v-if="extraPlaybookImages.length" class="lib-thumb-strip">
                  <button
                    v-for="(img, idx) in extraPlaybookImages"
                    :key="img"
                    type="button"
                    class="lib-strip-item"
                    @click="openLightbox(idx)"
                  >
                    <LibraryMedia :src="img" :alt="`配图 ${idx + 1}`" position="center" />
                  </button>
                </div>
              </div>
            </template>
          </section>

          <!-- Right Inspector + Markdown Reader + Sticky Handoff Dock (40%) -->
          <aside class="lib-info-col">
            <div class="lib-info-scroll">
              <header class="lib-info-header">
                <div class="lib-info-badges">
                  <button
                    type="button"
                    class="lib-ref-pill"
                    title="点击复制规范 ID"
                    @click="copyText(detail.handoff.ref_id, '已复制规范 ID')"
                  >
                    <code>{{ detail.handoff.ref_id }}</code>
                    <span>复制</span>
                  </button>
                  <span v-if="badgeLabel" class="lib-status-pill" :class="{ 'is-worth': isRecommended }">
                    {{ badgeLabel }}
                  </span>
                  <span v-if="categoryLabel" class="lib-cat-pill">{{ categoryLabel }}</span>
                  <span v-if="detail.item.card_tier" class="lib-status-pill is-worth">官方 {{ detail.item.card_tier }} 级</span>
                  <span v-for="stack in toStringList(detail.item.stack)" :key="stack" class="lib-cat-pill">{{ stack }}</span>
                  <span v-if="detail.item.license" class="lib-cat-pill">{{ detail.item.license }}</span>
                  <span v-for="flag in toStringList(detail.item.flags)" :key="flag" class="lib-risk">{{ flag }}</span>
                  <button
                    type="button"
                    class="lib-fav-pill"
                    :aria-pressed="!!inCompare"
                    :disabled="compareFull && !inCompare"
                    data-test="modal-compare-btn"
                    @click="emit('toggle-compare')"
                  >{{ inCompare ? '移出对比' : compareFull ? '对比已满（6 项）' : '加入对比' }}</button>
                  <span v-if="statLabel" class="lib-stat-pill">{{ statLabel }}</span>
                  <button
                    type="button"
                    class="lib-fav-pill"
                    :class="{ 'is-active': favorited }"
                    :aria-pressed="favorited"
                    data-test="modal-favorite-btn"
                    @click="$emit('toggle-favorite', detail.item.id)"
                  >
                    <span aria-hidden="true">{{ favorited ? '★' : '☆' }}</span>
                    <span>{{ favorited ? '已收藏' : '收藏' }}</span>
                  </button>
                </div>

                <h2 class="lib-info-title">{{ modalTitle }}</h2>
                <p v-if="modalSummary" class="lib-info-summary">{{ modalSummary }}</p>

                <div v-if="domainTags.length" class="lib-tag-row">
                  <span v-for="tag in domainTags" :key="tag" class="lib-domain-tag">{{ tag }}</span>
                </div>
              </header>

              <!-- Skills Structured Verdict Cards -->
              <section v-if="detail.tab === 'skills' && hasSkillDecisionNotes" class="lib-notes-grid">
                <div v-if="visualVibeText" class="lib-note-card">
                  <span class="lib-note-label">视觉风格</span>
                  <p>{{ visualVibeText }}</p>
                </div>
                <div v-if="bestForList.length" class="lib-note-card is-positive">
                  <span class="lib-note-label">最适合场景</span>
                  <p v-for="(line, idx) in bestForList" :key="`bf-${idx}`">· {{ line }}</p>
                </div>
                <div v-if="avoidWhenList.length" class="lib-note-card is-caution">
                  <span class="lib-note-label">避坑提醒</span>
                  <p v-for="(line, idx) in avoidWhenList" :key="`aw-${idx}`">· {{ line }}</p>
                </div>
              </section>

              <!-- Safe Structured Markdown Reader (No raw v-html) -->
              <section v-if="markdownBlocks.length" class="lib-markdown-section">
                <div class="lib-section-head">
                  <h3>深度中文拆解</h3>
                  <button
                    type="button"
                    class="lib-text-btn"
                    @click="copyText(detail.content_markdown || '', '已复制完整拆解正文')"
                  >
                    复制全文
                  </button>
                </div>

                <article class="lib-markdown-body">
                  <template v-for="(block, idx) in markdownBlocks" :key="idx">
                    <h4 v-if="block.type === 'h2'" class="lib-md-h2">{{ block.text }}</h4>
                    <h5 v-else-if="block.type === 'h3'" class="lib-md-h3">{{ block.text }}</h5>
                    <blockquote v-else-if="block.type === 'quote'" class="lib-md-quote">{{ block.text }}</blockquote>
                    <pre v-else-if="block.type === 'code'" class="lib-md-code"><code>{{ block.text }}</code></pre>
                    <ul v-else-if="block.type === 'list'" class="lib-md-list">
                      <li v-for="(li, liIdx) in block.items" :key="liIdx">{{ li }}</li>
                    </ul>
                    <p v-else class="lib-md-p">{{ block.text }}</p>
                  </template>
                </article>
              </section>

              <!-- Skills upstream install reference when markdown isn't provided -->
              <section v-else-if="detail.tab === 'skills'" class="lib-skill-extra">
                <div v-if="detail.handoff.upstream_install" class="lib-cmd-box">
                  <div class="lib-section-head">
                    <h3>开源安装指令</h3>
                    <button
                      type="button"
                      class="lib-text-btn"
                      @click="copyText(detail.handoff.upstream_install, '已复制开源安装指令')"
                    >
                      复制
                    </button>
                  </div>
                  <pre class="lib-md-code"><code>{{ detail.handoff.upstream_install }}</code></pre>
                </div>
              </section>
            </div>

            <!-- Sticky Action Dock -->
            <footer class="lib-action-dock">
              <div class="lib-dock-tabs" role="tablist" aria-label="交接方式">
                <button
                  type="button"
                  role="tab"
                  :aria-selected="handoffTab === 'ai'"
                  class="lib-dock-tab"
                  :class="{ 'is-active': handoffTab === 'ai' }"
                  @click="handoffTab = 'ai'"
                >
                  发给 AI
                </button>
                <button
                  type="button"
                  role="tab"
                  :aria-selected="handoffTab === 'cli'"
                  class="lib-dock-tab"
                  :class="{ 'is-active': handoffTab === 'cli' }"
                  @click="handoffTab = 'cli'"
                >
                  ttapi CLI
                </button>
                <button
                  v-if="detail.handoff.zero_install_prompt"
                  type="button"
                  role="tab"
                  :aria-selected="handoffTab === 'zero'"
                  class="lib-dock-tab"
                  :class="{ 'is-active': handoffTab === 'zero' }"
                  @click="handoffTab = 'zero'"
                >
                  零安装 Prompt
                </button>
              </div>

              <div class="lib-dock-preview">
                <pre class="lib-dock-code">{{ activeDockSnippet }}</pre>
              </div>

              <div class="lib-dock-primary-row">
                <button type="button" class="lib-btn is-primary is-wide" @click="copyActiveDock">
                  {{ activeDockButtonLabel }}
                </button>
              </div>

              <div v-if="workbenchButtons.length" class="lib-workbench-row">
                <span class="lib-workbench-label">送入工作台</span>
                <div class="lib-workbench-btns">
                  <button
                    v-for="target in workbenchButtons"
                    :key="target.key"
                    type="button"
                    class="lib-btn is-ghost"
                    :class="{ 'is-playground': target.highlight }"
                    :data-test="`handoff-${target.key}`"
                    @click="$emit('handoff-workbench', target.route)"
                  >
                    {{ target.label }}
                  </button>
                </div>
              </div>
            </footer>
          </aside>
        </template>
      </div>
    </div>

    <!-- Full-Res Lightbox Overlay (Strictly closed by default: lightboxIndex === -1) -->
    <div
      v-if="open && lightboxIndex >= 0 && currentLightboxImage"
      class="lib-lightbox-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="高清原图灯箱"
      @click.self="closeLightbox"
    >
      <div class="lib-lightbox-topbar">
        <span class="lib-lightbox-counter">
          {{ modalTitle }} · {{ lightboxIndex + 1 }} / {{ lightboxImages.length }}
        </span>
        <div class="lib-lightbox-controls">
          <button
            type="button"
            class="lib-stage-chip"
            @click="lightboxZoomed = !lightboxZoomed"
          >
            {{ lightboxZoomed ? '适配窗口' : '100% 原尺寸' }}
          </button>
          <button type="button" class="lib-stage-chip" @click="closeLightbox">
            关闭 (Esc)
          </button>
        </div>
      </div>

      <div class="lib-lightbox-stage" :class="{ 'is-zoomed': lightboxZoomed }">
        <button
          v-if="lightboxImages.length > 1"
          type="button"
          class="lib-lightbox-nav is-prev"
          aria-label="上一张原图"
          @click="stepLightbox(-1)"
        >
          ‹
        </button>

        <div class="lib-lightbox-frame" :class="{ 'is-zoomed': lightboxZoomed }">
          <LibraryMedia
            :src="currentLightboxImage"
            :alt="`${modalTitle} 原图 ${lightboxIndex + 1}`"
            fit="contain"
            position="center"
            eager
          />
        </div>

        <button
          v-if="lightboxImages.length > 1"
          type="button"
          class="lib-lightbox-nav is-next"
          aria-label="下一张原图"
          @click="stepLightbox(1)"
        >
          ›
        </button>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { getActivePinia } from 'pinia'
import type { LibraryDetail } from '@/api/library'
import { useClipboard } from '@/composables/useClipboard'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'
import LibraryMedia from './LibraryMedia.vue'
import {
  badgeDisplayLabel,
  cardPreviewImage,
  formatItemStat,
  hasSkillCompareImages,
  hasSkillCompareVideos,
  isRecommendedBadge,
  itemCategory,
  itemSummary,
  itemTitle,
} from './formatters'

interface MarkdownBlock {
  type: 'h2' | 'h3' | 'quote' | 'code' | 'list' | 'p'
  text?: string
  items?: string[]
}

const props = defineProps<{
  open: boolean
  loading: boolean
  error: string
  detail: LibraryDetail | null
  favorited?: boolean
  inCompare?: boolean
  compareFull?: boolean
}>()

const emit = defineEmits<{
  (event: 'close'): void
  (event: 'retry'): void
  (event: 'handoff-workbench', route: string): void
  (event: 'toggle-favorite', id: string): void
  (event: 'toggle-compare'): void
}>()

const { copyToClipboard } = useClipboard()

const compareLayout = ref<'split' | 'side'>('split')
const skillMediaMode = ref<'image' | 'video'>('image')
const compareSplit = ref(52)
const activeSlideIndex = ref(0)
const activeShotIndex = ref(0)
const handoffTab = ref<'ai' | 'cli' | 'zero'>('ai')

// Strictly closed by default so opening a detail never auto-launches the lightbox.
const lightboxIndex = ref(-1)
const lightboxZoomed = ref(false)

const curtainRef = ref<HTMLElement | null>(null)
const draggingCurtain = ref(false)
const onVideoRef = ref<InstanceType<typeof LibraryMedia> | null>(null)
const offVideoRef = ref<InstanceType<typeof LibraryMedia> | null>(null)

const modalTitle = computed(() => (props.detail ? itemTitle(props.detail.item) : '素材详情'))
const modalSummary = computed(() => (props.detail ? props.detail.item.card_summary || itemSummary(props.detail.item) : ''))
const badgeLabel = computed(() => (props.detail ? badgeDisplayLabel(props.detail.item, props.detail.tab) : ''))
const isRecommended = computed(() => (props.detail ? isRecommendedBadge(props.detail.item) : false))
const categoryLabel = computed(() => (props.detail ? itemCategory(props.detail.item) : ''))
const statLabel = computed(() => (props.detail ? formatItemStat(props.detail.item, props.detail.tab) : ''))
const domainTags = computed(() => (props.detail?.item.domain_tags ?? []).filter(Boolean).slice(0, 6))

const isReadingOnly = computed(() => {
  const tab = props.detail?.tab
  return tab === 'playbooks' || tab === 'directions'
})

const hasImgCompare = computed(() => (props.detail ? hasSkillCompareImages(props.detail.item) : false))
const hasVideoCompare = computed(() => (props.detail ? hasSkillCompareVideos(props.detail.item) : false))

function toStringList(value: unknown): string[] {
  if (Array.isArray(value)) {
    return value.filter((v): v is string => typeof v === 'string' && v.trim().length > 0).map((v) => v.trim())
  }
  if (typeof value === 'string' && value.trim()) return [value.trim()]
  return []
}

const visualVibeText = computed(() => toStringList(props.detail?.item.visual_vibe).join(' · '))
function decisionList(official: unknown, legacy: unknown) {
  const values = toStringList(official)
  return values.length ? values : toStringList(legacy)
}
const bestForList = computed(() => decisionList(props.detail?.item.card_best_for, props.detail?.item.best_for))
const avoidWhenList = computed(() => decisionList(props.detail?.item.card_avoid, props.detail?.item.avoid_when))

const hasSkillDecisionNotes = computed(() => {
  return Boolean(visualVibeText.value || bestForList.value.length || avoidWhenList.value.length)
})

const primarySingleImage = computed(() => {
  if (!props.detail) return ''
  return cardPreviewImage(props.detail.item, props.detail.tab, 'on')
})

const extraSkillPreviews = computed(() => {
  const media = props.detail?.item.media_urls
  if (!media) return []
  return Array.from(
    new Set([media.on_img, media.off_img, ...(media.preview_images ?? [])].filter((v): v is string => Boolean(v)))
  )
})

const adSlides = computed(() => {
  const media = props.detail?.item.media_urls
  if (!media) return []
  if (media.slides?.length) return media.slides.filter(Boolean)
  return media.thumb ? [media.thumb] : []
})

const asoFullShots = computed(() => {
  const media = props.detail?.item.media_urls
  if (!media) return []
  if (media.shots?.length) return media.shots.filter(Boolean)
  if (media.thumbs?.length) return media.thumbs.filter(Boolean)
  return []
})

const asoThumbStrip = computed(() => {
  const media = props.detail?.item.media_urls
  if (!media) return []
  if (media.thumbs?.length) return media.thumbs.filter(Boolean)
  return asoFullShots.value
})

const extraPlaybookImages = computed(() => {
  const media = props.detail?.item.media_urls
  if (!media) return []
  return Array.from(
    new Set([media.cover, ...(media.images ?? [])].filter((v): v is string => Boolean(v)))
  )
})

const lightboxImages = computed(() => {
  if (!props.detail) return []
  if (props.detail.tab === 'aso') return asoFullShots.value
  if (props.detail.tab === 'ads') return adSlides.value
  if (props.detail.tab === 'skills') {
    if (extraSkillPreviews.value.length) return extraSkillPreviews.value
    return primarySingleImage.value ? [primarySingleImage.value] : []
  }
  if (extraPlaybookImages.value.length) return extraPlaybookImages.value
  return primarySingleImage.value ? [primarySingleImage.value] : []
})

const currentLightboxImage = computed(() => {
  if (lightboxIndex.value < 0 || lightboxIndex.value >= lightboxImages.value.length) return ''
  return lightboxImages.value[lightboxIndex.value] || ''
})

const activeDockSnippet = computed(() => {
  const handoff = props.detail?.handoff
  if (!handoff) return ''
  if (handoffTab.value === 'zero' && handoff.zero_install_prompt) {
    return handoff.zero_install_prompt
  }
  if (handoffTab.value === 'cli') {
    return [handoff.cli_show, handoff.cli_install, handoff.cli_fetch].filter(Boolean).join('\n')
  }
  return handoff.ai_prompt || handoff.cli_show
})

const activeDockButtonLabel = computed(() => {
  if (handoffTab.value === 'cli') return '复制 ttapi CLI 命令'
  if (handoffTab.value === 'zero') return '复制零安装 Prompt'
  return '我想用这个 · 复制给 AI'
})

const workbenchButtons = computed(() => {
  const targets = props.detail?.handoff.workbench_targets ?? []
  const map: Record<string, { route: string; label: string; highlight?: boolean }> = {
    'image-studio': { route: '/image-studio', label: '生图工作台' },
    'video-studio': { route: '/video-studio', label: '视频工作台' },
    'creative-canvas': { route: '/creative-canvas', label: '无限创意画布' },
  }
  const list: Array<{ key: string; route: string; label: string; highlight?: boolean }> = []
  if (getActivePinia() && isFeatureFlagEnabled(FeatureFlags.playground)) {
    list.push({
      key: 'playground',
      route: '/playground',
      label: '✦ 网页工坊试跑',
      highlight: true,
    })
  }
  for (const key of targets) {
    if (map[key]) {
      list.push({ key, ...map[key] })
    }
  }
  return list
})

function stripInlineMarkdown(text: string): string {
  return text
    .replace(/\*\*(.+?)\*\*/g, '$1')
    .replace(/`([^`]+)`/g, '$1')
    .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .trim()
}

const markdownBlocks = computed<MarkdownBlock[]>(() => {
  const raw = props.detail?.content_markdown?.trim()
  if (!raw) return []
  const lines = raw.replace(/\r\n/g, '\n').split('\n')
  const blocks: MarkdownBlock[] = []
  let inCode = false
  let codeLines: string[] = []
  let listItems: string[] = []

  const flushList = () => {
    if (listItems.length) {
      blocks.push({ type: 'list', items: listItems })
      listItems = []
    }
  }

  for (const line of lines) {
    if (line.trim().startsWith('```')) {
      flushList()
      if (inCode) {
        blocks.push({ type: 'code', text: codeLines.join('\n') })
        codeLines = []
        inCode = false
      } else {
        inCode = true
      }
      continue
    }
    if (inCode) {
      codeLines.push(line)
      continue
    }

    const trimmed = line.trim()
    if (!trimmed) {
      flushList()
      continue
    }

    if (trimmed.startsWith('### ')) {
      flushList()
      blocks.push({ type: 'h3', text: stripInlineMarkdown(trimmed.slice(4)) })
      continue
    }
    if (trimmed.startsWith('## ') || trimmed.startsWith('# ')) {
      flushList()
      blocks.push({ type: 'h2', text: stripInlineMarkdown(trimmed.replace(/^#+\s+/, '')) })
      continue
    }
    if (trimmed.startsWith('> ')) {
      flushList()
      blocks.push({ type: 'quote', text: stripInlineMarkdown(trimmed.slice(2)) })
      continue
    }
    if (/^([-*+]|\d+\.)\s+/.test(trimmed)) {
      listItems.push(stripInlineMarkdown(trimmed.replace(/^([-*+]|\d+\.)\s+/, '')))
      continue
    }

    flushList()
    blocks.push({ type: 'p', text: stripInlineMarkdown(trimmed) })
  }

  flushList()
  if (codeLines.length) {
    blocks.push({ type: 'code', text: codeLines.join('\n') })
  }
  return blocks
})

function updateCurtainFromClientX(clientX: number) {
  const el = curtainRef.value
  if (!el) return
  const rect = el.getBoundingClientRect()
  if (rect.width <= 0) return
  const pct = ((clientX - rect.left) / rect.width) * 100
  compareSplit.value = Math.min(96, Math.max(4, Math.round(pct)))
}

function startCurtainDrag(event: PointerEvent) {
  if ((event.target as HTMLElement)?.tagName === 'INPUT') return
  draggingCurtain.value = true
  updateCurtainFromClientX(event.clientX)
}

function moveCurtainDrag(event: PointerEvent) {
  if (!draggingCurtain.value) return
  updateCurtainFromClientX(event.clientX)
}

function stopCurtainDrag() {
  draggingCurtain.value = false
}

function syncPlayVideos() {
  onVideoRef.value?.seek(0)
  offVideoRef.value?.seek(0)
  void onVideoRef.value?.play()
  void offVideoRef.value?.play()
}

function stepSlide(delta: number) {
  const total = adSlides.value.length
  if (total <= 1) return
  activeSlideIndex.value = (activeSlideIndex.value + delta + total) % total
}

function openLightbox(index: number) {
  if (!lightboxImages.value.length) return
  lightboxIndex.value = Math.min(Math.max(0, index), lightboxImages.value.length - 1)
  lightboxZoomed.value = false
}

function closeLightbox() {
  lightboxIndex.value = -1
  lightboxZoomed.value = false
}

function stepLightbox(delta: number) {
  const total = lightboxImages.value.length
  if (total <= 1 || lightboxIndex.value < 0) return
  lightboxIndex.value = (lightboxIndex.value + delta + total) % total
}

function copyText(text: string, message: string) {
  if (!text) return
  void copyToClipboard(text, message)
}

function copyActiveDock() {
  const msg =
    handoffTab.value === 'cli'
      ? '已复制 ttapi CLI 命令'
      : handoffTab.value === 'zero'
        ? '已复制零安装 Prompt'
        : '已复制给 AI 的完整交接提示词'
  copyText(activeDockSnippet.value, msg)
}

function onKeydown(event: KeyboardEvent) {
  if (!props.open) return
  if (event.key === 'Escape') {
    event.preventDefault()
    if (lightboxIndex.value >= 0) {
      closeLightbox()
    } else {
      emit('close')
    }
    return
  }
  if (lightboxIndex.value >= 0) {
    if (event.key === 'ArrowLeft') {
      event.preventDefault()
      stepLightbox(-1)
    } else if (event.key === 'ArrowRight') {
      event.preventDefault()
      stepLightbox(1)
    }
  }
}

watch(
  () => props.detail?.item.id,
  () => {
    compareSplit.value = 52
    compareLayout.value = 'split'
    skillMediaMode.value = hasImgCompare.value ? 'image' : hasVideoCompare.value ? 'video' : 'image'
    activeSlideIndex.value = 0
    activeShotIndex.value = 0
    handoffTab.value = 'ai'
    lightboxIndex.value = -1
    lightboxZoomed.value = false
  },
  { immediate: true }
)

watch(
  () => props.open,
  (isOpen) => {
    if (!isOpen) {
      lightboxIndex.value = -1
      lightboxZoomed.value = false
    }
  }
)

onMounted(() => window.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => window.removeEventListener('keydown', onKeydown))
</script>

<style scoped>
.lib-risk {
  font-size: 12px;
  padding: 3px 8px;
  border-radius: 6px;
  background: rgb(245 158 11 / 14%);
  color: var(--us-text-primary, #f4f6fb);
}
.lib-fav-pill:disabled { opacity: .65; cursor: not-allowed; }
.lib-modal-backdrop {
  position: fixed;
  inset: 0;
  z-index: 80;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
  background: rgba(6, 9, 16, 0.78);
  backdrop-filter: blur(12px);
  -webkit-backdrop-filter: blur(12px);
}

.lib-modal-sheet {
  position: relative;
  display: grid;
  grid-template-columns: minmax(0, 1.45fr) minmax(350px, 1fr);
  width: min(1240px, 100%);
  height: min(86vh, 840px);
  border-radius: 20px;
  overflow: hidden;
  background: var(--us-bg-elevated, #181c2a);
  color: var(--us-text-primary, #f4f6fb);
  border: 1px solid var(--us-border-strong, rgba(255, 255, 255, 0.14));
  box-shadow: 0 32px 96px rgba(0, 0, 0, 0.55);
}

.lib-modal-sheet.is-reading-layout {
  grid-template-columns: minmax(320px, 0.9fr) minmax(0, 1.35fr);
}

.lib-modal-close {
  position: absolute;
  top: 14px;
  right: 14px;
  z-index: 12;
  display: grid;
  place-items: center;
  width: 34px;
  height: 34px;
  border-radius: 999px;
  border: 1px solid var(--us-border-strong, rgba(255, 255, 255, 0.16));
  background: rgba(15, 18, 26, 0.72);
  color: #ffffff;
  backdrop-filter: blur(8px);
  cursor: pointer;
  transition: transform 0.15s ease, background 0.15s ease;
}

.lib-modal-close:hover {
  background: rgba(15, 18, 26, 0.92);
  transform: scale(1.05);
}

.lib-modal-close svg {
  width: 16px;
  height: 16px;
}

.lib-modal-state {
  grid-column: 1 / -1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 14px;
  color: var(--us-text-secondary, #aeb6c8);
}

.lib-modal-spinner {
  width: 30px;
  height: 30px;
  border-radius: 999px;
  border: 2.5px solid var(--us-border-subtle, rgba(255, 255, 255, 0.12));
  border-top-color: var(--us-text-primary, #f4f6fb);
  animation: lib-spin 0.8s linear infinite;
}

.lib-modal-error {
  margin: 0;
  font-size: 14px;
  color: #f87171;
}

/* Left Visual Stage */
.lib-stage-col {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 16px;
  min-width: 0;
  min-height: 0;
  background: rgba(8, 11, 18, 0.52);
  border-right: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.085));
}

:global([data-user-theme='light']) .lib-stage-col {
  background: #f1f3f8;
}

.lib-stage-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}

.lib-stage-seg {
  display: inline-flex;
  padding: 3px;
  border-radius: 10px;
  background: var(--us-bg-input, rgba(255, 255, 255, 0.06));
  border: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.1));
}

.lib-seg-btn {
  padding: 6px 12px;
  border-radius: 7px;
  border: 0;
  background: transparent;
  color: var(--us-text-secondary, #aeb6c8);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  transition: background 0.15s ease, color 0.15s ease;
}

.lib-seg-btn.is-active {
  background: var(--us-btn-primary-bg, #ffffff);
  color: var(--us-btn-primary-fg, #0e1118);
}

.lib-stage-tools-right {
  display: flex;
  align-items: center;
  gap: 8px;
}

.lib-stage-chip {
  padding: 6px 12px;
  border-radius: 9px;
  border: 1px solid var(--us-border-strong, rgba(255, 255, 255, 0.16));
  background: var(--us-bg-surface, rgba(22, 26, 38, 0.9));
  color: var(--us-text-primary, #f4f6fb);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  white-space: nowrap;
}

.lib-stage-chip.is-highlight {
  background: var(--us-btn-primary-bg, #ffffff);
  color: var(--us-btn-primary-fg, #0e1118);
  border-color: transparent;
}

.lib-stage-counter {
  font-size: 12px;
  font-weight: 600;
  color: var(--us-text-secondary, #aeb6c8);
}

/* Curtain Split Compare */
.lib-curtain-stage {
  position: relative;
  flex: 1;
  min-height: 360px;
  border-radius: 14px;
  overflow: hidden;
  border: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.1));
  background: #0b0e14;
  user-select: none;
  touch-action: none;
  cursor: ew-resize;
}

.lib-curtain-layer {
  position: absolute;
  inset: 0;
}

.lib-curtain-label {
  position: absolute;
  top: 12px;
  z-index: 3;
  padding: 4px 10px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 700;
  color: #ffffff;
  background: rgba(12, 14, 20, 0.78);
  border: 1px solid rgba(255, 255, 255, 0.2);
  backdrop-filter: blur(8px);
  pointer-events: none;
}

.lib-curtain-label.is-left {
  left: 12px;
  background: rgba(16, 128, 88, 0.88);
  border-color: rgba(167, 243, 208, 0.35);
}

.lib-curtain-label.is-right {
  right: 12px;
}

.lib-curtain-divider {
  position: absolute;
  top: 0;
  bottom: 0;
  z-index: 4;
  width: 2px;
  margin-left: -1px;
  background: rgba(255, 255, 255, 0.92);
  box-shadow: 0 0 14px rgba(0, 0, 0, 0.65);
  pointer-events: none;
}

.lib-curtain-handle {
  position: absolute;
  top: 50%;
  left: 50%;
  transform: translate(-50%, -50%);
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  border-radius: 999px;
  background: #ffffff;
  color: #0e1118;
  box-shadow: 0 6px 20px rgba(0, 0, 0, 0.45);
}

.lib-curtain-handle svg {
  width: 18px;
  height: 18px;
}

.lib-curtain-range {
  position: absolute;
  left: 14px;
  right: 14px;
  bottom: 12px;
  z-index: 5;
  accent-color: #ffffff;
  cursor: ew-resize;
}

/* Side-by-Side & Video Compare */
.lib-side-compare,
.lib-video-compare {
  flex: 1;
  min-height: 0;
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.lib-compare-pane {
  position: relative;
  margin: 0;
  display: flex;
  flex-direction: column;
  min-height: 0;
  border-radius: 14px;
  overflow: hidden;
  border: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.1));
  background: #0b0e14;
}

.lib-pane-tag {
  position: absolute;
  top: 10px;
  left: 10px;
  z-index: 3;
  padding: 4px 10px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 700;
  color: #ffffff;
  background: rgba(12, 14, 20, 0.8);
  border: 1px solid rgba(255, 255, 255, 0.18);
}

.lib-pane-tag.is-on {
  background: rgba(16, 128, 88, 0.9);
}

.lib-pane-box {
  flex: 1;
  min-height: 0;
}

.lib-single-stage {
  flex: 1;
  min-height: 360px;
  border-radius: 14px;
  overflow: hidden;
  border: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.1));
}

/* Ads Theater & Carousel */
.lib-ad-theater {
  flex: 1;
  min-height: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  border-radius: 16px;
  background: #07090f;
  overflow: hidden;
  padding: 12px;
}

.lib-ad-video-shell {
  width: min(100%, 420px);
  height: 100%;
  border-radius: 14px;
  overflow: hidden;
  background: #000000;
}

.lib-carousel-stage,
.lib-aso-stage,
.lib-editorial-stage {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.lib-carousel-main,
.lib-aso-main-screen {
  flex: 1;
  min-height: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  border-radius: 14px;
  overflow: hidden;
  background: #0a0d14;
  border: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.08));
  padding: 12px;
}

.lib-aso-app-head {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.lib-aso-icon {
  width: 38px;
  height: 38px;
  flex-shrink: 0;
  border-radius: 10px;
  overflow: hidden;
  border: 1px solid var(--us-border-strong, rgba(255, 255, 255, 0.15));
}

.lib-aso-app-meta {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.lib-aso-app-meta strong {
  font-size: 13.5px;
  font-weight: 600;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.lib-aso-app-meta span {
  font-size: 11.5px;
  color: var(--us-text-secondary, #aeb6c8);
}

.lib-aso-phone-frame {
  height: 100%;
  aspect-ratio: 9 / 19.5;
  max-width: 100%;
  border-radius: 22px;
  overflow: hidden;
  border: 2px solid rgba(255, 255, 255, 0.14);
  box-shadow: 0 24px 60px rgba(0, 0, 0, 0.5);
  background: #000000;
}

.lib-editorial-cover {
  flex: 1;
  min-height: 260px;
  border-radius: 14px;
  overflow: hidden;
  border: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.1));
}

.lib-editorial-poster {
  flex: 1;
  display: flex;
  flex-direction: column;
  justify-content: flex-end;
  gap: 10px;
  padding: 28px;
  border-radius: 16px;
  background:
    radial-gradient(80% 60% at 15% 15%, rgba(167, 139, 250, 0.22), transparent 65%),
    linear-gradient(160deg, rgba(26, 32, 48, 0.96), rgba(14, 17, 26, 0.98));
  border: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.1));
}

.lib-editorial-grade {
  align-self: flex-start;
  padding: 4px 10px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 700;
  background: rgba(167, 139, 250, 0.2);
  color: #ddd6fe;
}

.lib-editorial-poster h3 {
  margin: 0;
  font-size: 22px;
  line-height: 1.3;
  color: #ffffff;
}

.lib-editorial-poster p {
  margin: 0;
  font-size: 13.5px;
  line-height: 1.6;
  color: #c7d0e2;
}

.lib-thumb-strip {
  display: flex;
  gap: 8px;
  overflow-x: auto;
  padding-bottom: 2px;
}

.lib-strip-item {
  width: 84px;
  height: 54px;
  flex: 0 0 auto;
  padding: 0;
  border-radius: 9px;
  overflow: hidden;
  border: 2px solid transparent;
  background: #0c1018;
  cursor: pointer;
  opacity: 0.72;
  transition: opacity 0.15s ease, border-color 0.15s ease;
}

.lib-strip-item.is-portrait {
  width: 54px;
  height: 80px;
}

.lib-strip-item.is-phone {
  width: 48px;
  height: 92px;
}

.lib-strip-item:hover,
.lib-strip-item.is-active {
  opacity: 1;
  border-color: var(--us-btn-primary-bg, #ffffff);
}

.is-clickable {
  cursor: zoom-in;
}

/* Right Info Column + Sticky Dock */
.lib-info-col {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  background: var(--us-bg-elevated, #1b2030);
}

.lib-info-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 20px 22px;
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.lib-info-header {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding-right: 34px;
}

.lib-info-badges {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.lib-ref-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 3px 9px;
  border-radius: 999px;
  border: 1px solid var(--us-border-strong, rgba(255, 255, 255, 0.15));
  background: var(--us-bg-input, rgba(255, 255, 255, 0.06));
  color: var(--us-text-primary, #f4f6fb);
  font-size: 11.5px;
  cursor: pointer;
}

.lib-ref-pill code {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}

.lib-ref-pill span {
  font-size: 11px;
  color: var(--us-text-muted, #8b95a9);
}

.lib-status-pill,
.lib-cat-pill,
.lib-stat-pill {
  padding: 3px 9px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 600;
  background: var(--us-bg-input, rgba(255, 255, 255, 0.06));
  color: var(--us-text-secondary, #aeb6c8);
}

.lib-status-pill.is-worth {
  background: rgba(16, 185, 129, 0.16);
  color: #34d399;
}

:global([data-user-theme='light']) .lib-status-pill.is-worth {
  color: #047857;
}

.lib-info-title {
  margin: 0;
  font-size: 20px;
  line-height: 1.3;
  font-weight: 700;
  letter-spacing: -0.015em;
}

.lib-info-summary {
  margin: 0;
  font-size: 13.5px;
  line-height: 1.6;
  color: var(--us-text-secondary, #aeb6c8);
}

.lib-tag-row {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.lib-domain-tag {
  padding: 3px 9px;
  border-radius: 7px;
  font-size: 11.5px;
  color: var(--us-text-secondary, #aeb6c8);
  background: var(--us-bg-input, rgba(255, 255, 255, 0.05));
  border: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.08));
}

.lib-notes-grid {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.lib-note-card {
  padding: 11px 13px;
  border-radius: 12px;
  background: var(--us-bg-input, rgba(255, 255, 255, 0.04));
  border: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.08));
}

.lib-note-card.is-positive {
  border-color: rgba(52, 211, 153, 0.25);
}

.lib-note-card.is-caution {
  border-color: rgba(251, 191, 36, 0.28);
}

.lib-note-label {
  display: block;
  margin-bottom: 4px;
  font-size: 11.5px;
  font-weight: 700;
  color: var(--us-text-muted, #8b95a9);
}

.lib-note-card p {
  margin: 0;
  font-size: 13px;
  line-height: 1.55;
  color: var(--us-text-primary, #f4f6fb);
}

/* Markdown Reader */
.lib-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 8px;
}

.lib-section-head h3 {
  margin: 0;
  font-size: 13px;
  font-weight: 700;
  color: var(--us-text-secondary, #aeb6c8);
}

.lib-text-btn {
  border: 0;
  background: transparent;
  color: var(--us-accent, #a78bfa);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}

.lib-markdown-body {
  display: flex;
  flex-direction: column;
  gap: 10px;
  font-size: 13.5px;
  line-height: 1.68;
  color: var(--us-text-primary, #f4f6fb);
}

.lib-md-h2 {
  margin: 8px 0 0;
  font-size: 15px;
  font-weight: 700;
}

.lib-md-h3 {
  margin: 6px 0 0;
  font-size: 14px;
  font-weight: 600;
}

.lib-md-p {
  margin: 0;
  color: var(--us-text-secondary, #c2cadb);
}

.lib-md-quote {
  margin: 0;
  padding: 8px 12px;
  border-left: 3px solid var(--us-accent, #a78bfa);
  background: var(--us-bg-input, rgba(255, 255, 255, 0.04));
  border-radius: 0 8px 8px 0;
  color: var(--us-text-secondary, #c2cadb);
}

.lib-md-list {
  margin: 0;
  padding-left: 18px;
  display: flex;
  flex-direction: column;
  gap: 4px;
  color: var(--us-text-secondary, #c2cadb);
}

.lib-md-code {
  margin: 0;
  padding: 10px 12px;
  border-radius: 10px;
  background: rgba(8, 11, 18, 0.65);
  border: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.08));
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 12px;
  line-height: 1.5;
  color: #e2e8f0;
  overflow-x: auto;
  white-space: pre-wrap;
  word-break: break-word;
}

:global([data-user-theme='light']) .lib-md-code {
  background: #f1f5f9;
  color: #1e293b;
}

/* Sticky Action Dock */
.lib-action-dock {
  flex-shrink: 0;
  padding: 14px 20px 16px;
  border-top: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.1));
  background: var(--us-bg-surface, rgba(16, 20, 30, 0.96));
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.lib-dock-tabs {
  display: inline-flex;
  align-self: flex-start;
  padding: 3px;
  border-radius: 9px;
  background: var(--us-bg-input, rgba(255, 255, 255, 0.06));
  border: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.08));
}

.lib-dock-tab {
  padding: 5px 11px;
  border-radius: 7px;
  border: 0;
  background: transparent;
  color: var(--us-text-secondary, #aeb6c8);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}

.lib-dock-tab.is-active {
  background: var(--us-btn-primary-bg, #ffffff);
  color: var(--us-btn-primary-fg, #0e1118);
}

.lib-dock-preview {
  max-height: 76px;
  overflow-y: auto;
  padding: 8px 10px;
  border-radius: 10px;
  background: var(--us-bg-input, rgba(255, 255, 255, 0.05));
  border: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.08));
}

.lib-dock-code {
  margin: 0;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 11.5px;
  line-height: 1.48;
  color: var(--us-text-secondary, #c2cadb);
  white-space: pre-wrap;
  word-break: break-word;
}

.lib-dock-primary-row {
  display: flex;
  gap: 8px;
}

.lib-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 9px 14px;
  border-radius: 10px;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  border: 1px solid var(--us-border-strong, rgba(255, 255, 255, 0.16));
  background: var(--us-bg-input, rgba(255, 255, 255, 0.06));
  color: var(--us-text-primary, #f4f6fb);
  transition: opacity 0.15s ease, border-color 0.15s ease;
}

.lib-btn.is-primary {
  background: var(--us-btn-primary-bg, #ffffff);
  color: var(--us-btn-primary-fg, #0e1118);
  border-color: transparent;
}

.lib-btn.is-primary:hover {
  opacity: 0.92;
}

.lib-btn.is-wide {
  width: 100%;
}

.lib-btn.is-ghost {
  padding: 6px 11px;
  font-size: 12px;
  border-radius: 8px;
}

.lib-btn.is-ghost:hover {
  border-color: var(--us-accent, #a78bfa);
}

.lib-btn.is-ghost.is-playground {
  border-color: rgba(45, 212, 191, 0.42);
  background: rgba(45, 212, 191, 0.1);
  color: #2dd4bf;
  font-weight: 600;
}

.lib-btn.is-ghost.is-playground:hover {
  border-color: rgba(45, 212, 191, 0.72);
  background: rgba(45, 212, 191, 0.18);
}

:global([data-user-theme='light']) .lib-btn.is-ghost.is-playground {
  border-color: rgba(13, 148, 136, 0.38);
  background: rgba(13, 148, 136, 0.08);
  color: #0f766e;
}

.lib-workbench-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}

.lib-workbench-label {
  font-size: 11.5px;
  color: var(--us-text-muted, #8b95a9);
}

.lib-workbench-btns {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

/* Lightbox Overlay */
.lib-lightbox-backdrop {
  position: fixed;
  inset: 0;
  z-index: 95;
  display: flex;
  flex-direction: column;
  background: rgba(4, 6, 11, 0.94);
  backdrop-filter: blur(10px);
  color: #ffffff;
}

.lib-lightbox-topbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 20px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.1);
}

.lib-lightbox-counter {
  font-size: 13px;
  font-weight: 600;
}

.lib-lightbox-controls {
  display: flex;
  align-items: center;
  gap: 8px;
}

.lib-lightbox-stage {
  position: relative;
  flex: 1;
  min-height: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px 64px;
  overflow: hidden;
}

.lib-lightbox-stage.is-zoomed {
  overflow: auto;
  align-items: flex-start;
}

.lib-lightbox-frame {
  width: 100%;
  height: 100%;
  max-width: 1120px;
}

.lib-lightbox-frame.is-zoomed {
  width: min(1290px, 92vw);
  height: auto;
  min-height: 120vh;
}

.lib-lightbox-nav {
  position: fixed;
  top: 50%;
  transform: translateY(-50%);
  z-index: 3;
  width: 44px;
  height: 44px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.22);
  background: rgba(15, 18, 26, 0.75);
  color: #ffffff;
  font-size: 26px;
  line-height: 1;
  cursor: pointer;
}

.lib-lightbox-nav.is-prev {
  left: 16px;
}

.lib-lightbox-nav.is-next {
  right: 16px;
}

@keyframes lib-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 980px) {
  .lib-modal-backdrop {
    padding: 0;
  }

  .lib-modal-sheet,
  .lib-modal-sheet.is-reading-layout {
    grid-template-columns: 1fr;
    grid-template-rows: minmax(280px, 44vh) minmax(0, 1fr);
    width: 100%;
    height: 100vh;
    border-radius: 0;
  }

  .lib-stage-col {
    border-right: 0;
    border-bottom: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.1));
  }

  .lib-side-compare,
  .lib-video-compare {
    grid-template-columns: 1fr;
  }
}

.lib-fav-pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 24px;
  padding: 0 9px;
  border-radius: 999px;
  border: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.14));
  background: transparent;
  color: var(--us-text-secondary, #aeb6c8);
  font-size: 11.5px;
  font-weight: 500;
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease, color 0.15s ease;
}

.lib-fav-pill:hover {
  border-color: rgba(251, 191, 36, 0.45);
  color: #fbbf24;
}

.lib-fav-pill.is-active {
  border-color: rgba(251, 191, 36, 0.5);
  background: rgba(251, 191, 36, 0.14);
  color: #fbbf24;
}
</style>
