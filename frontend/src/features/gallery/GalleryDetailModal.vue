<template>
  <Teleport to="body">
    <div
      v-if="item"
      class="tt-gallery-modal-root tt-gal-backdrop"
      :data-user-theme="userTheme"
      :class="{ dark: userTheme === 'dark' }"
      data-test="gallery-detail-modal"
      role="dialog"
      aria-modal="true"
      :aria-label="item.title"
      @click.self="emit('close')"
    >
      <div class="tt-gal-detail-dialog">
        <button
          type="button"
          class="tt-gal-close-btn"
          data-test="gallery-detail-close"
          :aria-label="t('gallery.detail.close')"
          @click="emit('close')"
        >
          <Icon name="x" size="sm" aria-hidden="true" />
        </button>

        <!-- Left Cinema Stage (Media loads strictly inside modal) -->
        <div class="tt-gal-detail-stage">
          <img
            v-if="item.poster_url"
            :src="item.poster_url"
            alt=""
            aria-hidden="true"
            class="tt-gal-detail-ambient"
          />

          <div class="tt-gal-detail-media-box">
            <template v-if="item.media_type === 'video'">
              <video
                v-if="!videoFailed"
                :key="`${item.public_id}-${retryTick}`"
                data-test="gallery-detail-video"
                :src="item.media_url"
                :poster="item.poster_url || undefined"
                controls
                autoplay
                playsinline
                preload="metadata"
                @error="videoFailed = true"
              ></video>
              <div
                v-else
                data-test="gallery-detail-video-fallback"
                class="flex max-w-sm flex-col items-center gap-3 px-6 py-10 text-center text-white"
              >
                <p class="text-sm font-semibold">{{ t('gallery.detail.videoErrorTitle') }}</p>
                <p class="text-xs leading-relaxed text-slate-300">
                  {{ t('gallery.detail.videoErrorDesc') }}
                </p>
                <button
                  type="button"
                  class="tt-gal-btn is-primary"
                  @click="retryVideo"
                >
                  {{ t('gallery.detail.videoRetry') }}
                </button>
              </div>
            </template>

            <img
              v-else
              data-test="gallery-detail-image"
              :src="item.media_url || item.poster_url"
              :alt="item.title"
            />
          </div>
        </div>

        <!-- Right Editorial Inspector -->
        <aside class="tt-gal-detail-panel">
          <!-- Header & Channel -->
          <div class="pr-8">
            <div class="flex flex-wrap items-center gap-1.5">
              <span
                class="inline-flex items-center rounded-full px-2.5 py-0.5 text-[11px] font-semibold"
                style="background: var(--gal-accent-soft); color: var(--gal-accent); border: 1px solid var(--gal-accent-border)"
              >
                {{ channelLabel(item.channel) }}
              </span>
              <span
                v-if="item.source_type === 'official'"
                class="inline-flex items-center rounded-full px-2.5 py-0.5 text-[11px] font-medium"
                style="background: var(--gal-surface-subtle); color: var(--gal-ink-secondary); border: 1px solid var(--gal-border)"
              >
                {{ t('gallery.card.official') }}
              </span>
              <span
                v-if="item.status !== 'published'"
                class="inline-flex items-center rounded-full px-2.5 py-0.5 text-[11px] font-medium"
                style="background: rgba(239, 68, 68, 0.12); color: #ef4444; border: 1px solid rgba(239, 68, 68, 0.3)"
              >
                {{ statusLabel(item.status) }}
              </span>
            </div>

            <h2 class="mt-2.5 text-[17px] font-bold leading-snug tracking-tight" style="color: var(--gal-ink)">
              {{ item.title }}
            </h2>
            <p
              v-if="item.subtitle"
              class="mt-1.5 text-[13px] leading-relaxed"
              style="color: var(--gal-ink-muted)"
            >
              {{ item.subtitle }}
            </p>
          </div>

          <!-- Topic Tags -->
          <div v-if="item.tags?.length" class="flex flex-wrap gap-1.5">
            <span
              v-for="tag in item.tags"
              :key="tag"
              class="rounded-full px-2.5 py-0.5 text-[11.5px] font-medium"
              style="background: var(--gal-surface-subtle); color: var(--gal-ink-secondary); border: 1px solid var(--gal-border)"
            >
              # {{ tag }}
            </span>
          </div>

          <!-- Compact Spec Strip -->
          <div
            class="grid grid-cols-2 gap-2.5 rounded-xl p-3"
            style="background: var(--gal-surface-subtle); border: 1px solid var(--gal-border)"
          >
            <div v-if="item.model">
              <div class="text-[11px]" style="color: var(--gal-ink-muted)">{{ t('gallery.detail.model') }}</div>
              <div class="mt-0.5 truncate text-[12.5px] font-semibold" style="color: var(--gal-ink)">{{ item.model }}</div>
            </div>
            <div>
              <div class="text-[11px]" style="color: var(--gal-ink-muted)">{{ t('gallery.detail.author') }}</div>
              <div class="mt-0.5 truncate text-[12.5px] font-semibold" style="color: var(--gal-ink)">{{ item.author_name }}</div>
            </div>
            <div v-if="item.ratio">
              <div class="text-[11px]" style="color: var(--gal-ink-muted)">{{ t('gallery.detail.ratio') }}</div>
              <div class="mt-0.5 font-mono text-[12.5px] font-semibold tabular-nums" style="color: var(--gal-ink)">{{ item.ratio }}</div>
            </div>
            <div v-if="durationText">
              <div class="text-[11px]" style="color: var(--gal-ink-muted)">{{ t('gallery.detail.duration') }}</div>
              <div class="mt-0.5 font-mono text-[12.5px] font-semibold tabular-nums" style="color: var(--gal-ink)">{{ durationText }}</div>
            </div>
          </div>

          <!-- Prompt Block -->
          <div class="flex flex-1 flex-col">
            <div class="mb-1.5 flex items-center justify-between gap-2">
              <span class="text-[12px] font-semibold" style="color: var(--gal-ink-secondary)">
                {{ t('gallery.detail.promptTitle') }}
              </span>
              <button
                v-if="item.prompt_public && item.prompt"
                type="button"
                data-test="gallery-copy-prompt"
                class="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-[11.5px] font-medium transition-colors"
                style="background: var(--gal-surface-subtle); color: var(--gal-ink-secondary); border: 1px solid var(--gal-border)"
                @click="copyPrompt"
              >
                <Icon :name="copied ? 'check' : 'copy'" size="xs" aria-hidden="true" />
                <span>{{ copied ? t('gallery.detail.copied') : t('gallery.detail.copyPrompt') }}</span>
              </button>
            </div>

            <div
              v-if="item.prompt_public && item.prompt"
              class="max-h-40 overflow-y-auto rounded-xl p-3 text-[12.5px] leading-relaxed"
              style="background: var(--gal-surface-subtle); color: var(--gal-ink-secondary); border: 1px solid var(--gal-border)"
            >
              {{ item.prompt }}
            </div>
            <div
              v-else
              class="rounded-xl p-3 text-[12px]"
              style="background: var(--gal-surface-subtle); color: var(--gal-ink-muted); border: 1px dashed var(--gal-border)"
            >
              {{ t('gallery.detail.promptHidden') }}
            </div>
          </div>

          <!-- Action Feedback Banner -->
          <p
            v-if="feedbackMsg"
            role="status"
            class="rounded-xl px-3 py-2 text-[12px] font-medium"
            :style="feedbackTone === 'error'
              ? 'background: rgba(239, 68, 68, 0.12); color: #ef4444; border: 1px solid rgba(239, 68, 68, 0.28)'
              : 'background: var(--gal-accent-soft); color: var(--gal-accent); border: 1px solid var(--gal-accent-border)'"
          >
            {{ feedbackMsg }}
          </p>

          <!-- Primary CTA & Secondary Actions -->
          <div class="flex flex-col gap-2.5 pt-1">
            <button
              type="button"
              data-test="gallery-remix-btn"
              class="tt-gal-btn is-primary w-full"
              :disabled="remixing"
              @click="handleRemix"
            >
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M12 3l1.9 5.3L19.2 10.2l-5.3 1.9L12 17.4l-1.9-5.3-5.3-1.9 5.3-1.9L12 3z" />
              </svg>
              <span>{{ t('gallery.detail.remix') }}</span>
            </button>

            <div class="grid grid-cols-2 gap-2">
              <button
                type="button"
                data-test="gallery-like-btn"
                class="tt-gal-btn"
                :disabled="liking || item.status !== 'published'"
                :aria-pressed="item.liked"
                @click="handleLike"
              >
                <svg
                  width="15"
                  height="15"
                  viewBox="0 0 24 24"
                  :fill="item.liked ? '#f43f5e' : 'none'"
                  :stroke="item.liked ? '#f43f5e' : 'currentColor'"
                  stroke-width="2"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  aria-hidden="true"
                >
                  <path d="M20.84 4.61a5.5 5.5 0 0 0-7.78 0L12 5.67l-1.06-1.06a5.5 5.5 0 0 0-7.78 7.78l1.06 1.06L12 21.23l7.78-7.78 1.06-1.06a5.5 5.5 0 0 0 0-7.78z" />
                </svg>
                <span>{{ item.liked ? t('gallery.detail.liked') : t('gallery.detail.like') }}</span>
                <span class="font-mono text-[11.5px] opacity-75 tabular-nums">{{ item.like_count }}</span>
              </button>

              <a
                :href="item.media_url"
                :download="downloadFilename"
                target="_blank"
                rel="noopener noreferrer"
                data-test="gallery-download-btn"
                class="tt-gal-btn no-underline"
              >
                <Icon name="download" size="xs" aria-hidden="true" />
                <span>{{ t('gallery.detail.download') }}</span>
              </a>
            </div>

            <!-- Owner Withdraw (Two-step inline confirm) -->
            <div
              v-if="canWithdraw"
              class="pt-1"
            >
              <div
                v-if="confirmingWithdraw"
                class="flex flex-col gap-2 rounded-xl p-3"
                style="background: rgba(239, 68, 68, 0.08); border: 1px solid rgba(239, 68, 68, 0.25)"
              >
                <p class="text-[12px] leading-relaxed" style="color: var(--gal-ink-secondary)">
                  {{ t('gallery.detail.withdrawConfirm') }}
                </p>
                <div class="flex justify-end gap-2">
                  <button
                    type="button"
                    class="tt-gal-btn !h-8 !px-3 !text-xs"
                    :disabled="withdrawing"
                    @click="confirmingWithdraw = false"
                  >
                    {{ t('gallery.report.cancel') }}
                  </button>
                  <button
                    type="button"
                    data-test="gallery-withdraw-confirm-btn"
                    class="tt-gal-btn is-danger !h-8 !px-3 !text-xs"
                    :disabled="withdrawing"
                    @click="handleWithdraw"
                  >
                    {{ t('gallery.detail.withdraw') }}
                  </button>
                </div>
              </div>
              <button
                v-else
                type="button"
                data-test="gallery-withdraw-btn"
                class="tt-gal-btn is-danger w-full !h-9 !text-[12.5px]"
                @click="confirmingWithdraw = true"
              >
                {{ t('gallery.detail.withdraw') }}
              </button>
            </div>

            <!-- Subtle Inline Report Panel (Non-owner authenticated users) -->
            <div v-if="canReport" class="pt-1">
              <div
                v-if="reportOpen"
                data-test="gallery-report-panel"
                class="flex flex-col gap-2.5 rounded-xl p-3"
                style="background: var(--gal-surface-subtle); border: 1px solid var(--gal-border)"
              >
                <div class="text-[12px] font-semibold" style="color: var(--gal-ink)">
                  {{ t('gallery.report.title') }}
                </div>
                <div class="flex flex-wrap gap-1.5">
                  <button
                    v-for="r in GALLERY_REPORT_REASONS"
                    :key="r.id"
                    type="button"
                    class="tt-gal-tag-chip !h-7 !text-[11.5px]"
                    :class="{ 'is-active': reportReason === r.id }"
                    @click="reportReason = r.id"
                  >
                    {{ t(r.labelKey) }}
                  </button>
                </div>
                <textarea
                  v-model="reportDetail"
                  rows="2"
                  maxlength="500"
                  class="tt-gal-textarea !text-[12px]"
                  :placeholder="t('gallery.report.placeholder')"
                ></textarea>
                <div class="flex justify-end gap-2">
                  <button
                    type="button"
                    class="tt-gal-btn !h-8 !px-3 !text-xs"
                    :disabled="reporting"
                    @click="reportOpen = false"
                  >
                    {{ t('gallery.report.cancel') }}
                  </button>
                  <button
                    type="button"
                    data-test="gallery-report-submit"
                    class="tt-gal-btn is-danger !h-8 !px-3 !text-xs"
                    :disabled="reporting || !reportReason"
                    @click="handleReport"
                  >
                    {{ t('gallery.report.submit') }}
                  </button>
                </div>
              </div>

              <div v-else class="flex items-center justify-between gap-2 pt-1">
                <p class="text-[11px] leading-snug" style="color: var(--gal-ink-muted)">
                  {{ t('gallery.detail.watermarkNote') }}
                </p>
                <button
                  type="button"
                  data-test="gallery-report-trigger"
                  class="shrink-0 text-[11.5px] font-medium underline-offset-2 hover:underline"
                  style="color: var(--gal-ink-muted)"
                  @click="reportOpen = true"
                >
                  {{ t('gallery.detail.report') }}
                </button>
              </div>
            </div>

            <p
              v-else
              class="pt-1 text-[11px] leading-snug"
              style="color: var(--gal-ink-muted)"
            >
              {{ t('gallery.detail.watermarkNote') }}
            </p>
          </div>
        </aside>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import Icon from '@/components/icons/Icon.vue'
import { useAuthStore } from '@/stores/auth'
import { useUserShellTheme } from '@/composables/useUserShellTheme'
import { LIBRARY_HANDOFF_STORAGE_KEY } from '@/features/library/handoff'
import {
  formatGalleryDuration,
  GALLERY_REPORT_REASONS,
  galleryAPI,
  type GalleryChannel,
  type GalleryItem,
  type GalleryItemStatus,
} from '@/api/gallery'

const props = defineProps<{
  item: GalleryItem | null
}>()

const emit = defineEmits<{
  close: []
  updated: [item: GalleryItem]
  withdrawn: [publicId: string]
  hidden: [publicId: string]
}>()

const { t } = useI18n()
const router = useRouter()
const authStore = useAuthStore()
const { userTheme } = useUserShellTheme()

const videoFailed = ref(false)
const retryTick = ref(0)
const copied = ref(false)
const liking = ref(false)
const remixing = ref(false)
const confirmingWithdraw = ref(false)
const withdrawing = ref(false)
const reportOpen = ref(false)
const reportReason = ref(GALLERY_REPORT_REASONS[0].id)
const reportDetail = ref('')
const reporting = ref(false)
const feedbackMsg = ref('')
const feedbackTone = ref<'info' | 'error'>('info')

let copyTimer: ReturnType<typeof setTimeout> | undefined

watch(
  () => props.item?.public_id,
  () => {
    videoFailed.value = false
    retryTick.value = 0
    copied.value = false
    confirmingWithdraw.value = false
    reportOpen.value = false
    reportDetail.value = ''
    reportReason.value = GALLERY_REPORT_REASONS[0].id
    feedbackMsg.value = ''
  }
)

const durationText = computed(() => formatGalleryDuration(props.item?.duration_ms))

const downloadFilename = computed(() => {
  const item = props.item
  if (!item) return 'ttapi-gallery'
  const base = (item.title || item.public_id).replace(/[^\w\u4e00-\u9fa5-]+/g, '_').slice(0, 48)
  const ext = item.media_type === 'image' ? 'webp' : 'mp4'
  return `${base || 'ttapi-gallery'}.${ext}`
})

const canWithdraw = computed(() => {
  const item = props.item
  return Boolean(
    item &&
      authStore.isAuthenticated &&
      item.is_owner &&
      item.source_type !== 'official' &&
      item.status !== 'withdrawn' &&
      item.status !== 'removed'
  )
})

const canReport = computed(() => {
  const item = props.item
  return Boolean(
    item &&
      authStore.isAuthenticated &&
      !item.is_owner &&
      item.status === 'published'
  )
})

function channelLabel(ch: GalleryChannel): string {
  return t(`gallery.channels.${ch}`)
}

function statusLabel(status: GalleryItemStatus): string {
  return t(`gallery.status.${status}`)
}

function retryVideo() {
  videoFailed.value = false
  retryTick.value += 1
}

async function copyPrompt() {
  const text = props.item?.prompt?.trim()
  if (!text) return
  try {
    await navigator.clipboard?.writeText(text)
    copied.value = true
    if (copyTimer) clearTimeout(copyTimer)
    copyTimer = setTimeout(() => {
      copied.value = false
    }, 1800)
  } catch {
    copied.value = false
  }
}

function resolveStudioTarget(item: GalleryItem): { path: string; query?: Record<string, string> } {
  if (item.channel === 'image' || item.media_type === 'image') {
    return { path: '/image-studio' }
  }
  if (item.channel === 'digital_human') {
    return { path: '/video-studio', query: { mode: 'digital_human' } }
  }
  if (item.channel === 'canvas') {
    return { path: '/creative-canvas' }
  }
  return { path: '/video-studio' }
}

async function handleRemix() {
  const item = props.item
  if (!item || remixing.value) return
  remixing.value = true
  try {
    const res = await galleryAPI.remixItem(item.public_id).catch(() => null)
    if (res) {
      emit('updated', { ...item, remix_count: res.remix_count })
    }
    if (item.prompt_public && item.prompt?.trim()) {
      try {
        sessionStorage.setItem(
          LIBRARY_HANDOFF_STORAGE_KEY,
          JSON.stringify({
            ref_id: item.public_id,
            title: item.title,
            tab: 'skills',
            prompt: item.prompt.trim().slice(0, 16_000),
            reference_image_urls: [],
            created_at: new Date().toISOString(),
          })
        )
      } catch {
        // Ignore storage errors in restricted browsing modes
      }
    }
    const target = resolveStudioTarget(item)
    const fullTarget = target.query
      ? `${target.path}?${new URLSearchParams(target.query).toString()}`
      : target.path
    emit('close')
    if (!authStore.isAuthenticated) {
      await router.push({ path: '/login', query: { redirect: fullTarget } })
      return
    }
    await router.push(target)
  } finally {
    remixing.value = false
  }
}

async function handleLike() {
  const item = props.item
  if (!item || liking.value) return
  if (!authStore.isAuthenticated) {
    emit('close')
    await router.push({ path: '/login', query: { redirect: `/gallery?item=${encodeURIComponent(item.public_id)}` } })
    return
  }
  liking.value = true
  try {
    const res = await galleryAPI.toggleLike(item.public_id)
    emit('updated', { ...item, liked: res.liked, like_count: res.like_count })
  } catch {
    feedbackTone.value = 'error'
    feedbackMsg.value = t('gallery.loadError')
  } finally {
    liking.value = false
  }
}

async function handleWithdraw() {
  const item = props.item
  if (!item || withdrawing.value) return
  withdrawing.value = true
  feedbackMsg.value = ''
  try {
    await galleryAPI.withdrawItem(item.public_id)
    confirmingWithdraw.value = false
    emit('withdrawn', item.public_id)
  } catch {
    feedbackTone.value = 'error'
    feedbackMsg.value = t('gallery.detail.withdrawFailed')
  } finally {
    withdrawing.value = false
  }
}

async function handleReport() {
  const item = props.item
  if (!item || reporting.value || !reportReason.value) return
  reporting.value = true
  feedbackMsg.value = ''
  try {
    const res = await galleryAPI.reportItem(item.public_id, {
      reason: reportReason.value,
      detail: reportDetail.value.trim() || undefined,
    })
    reportOpen.value = false
    reportDetail.value = ''
    feedbackTone.value = 'info'
    if (res.hidden) {
      feedbackMsg.value = t('gallery.report.submittedHidden')
      emit('hidden', item.public_id)
    } else {
      feedbackMsg.value = t('gallery.report.submitted')
    }
  } catch {
    feedbackTone.value = 'error'
    feedbackMsg.value = t('gallery.report.failed')
  } finally {
    reporting.value = false
  }
}

function handleKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && props.item) {
    emit('close')
  }
}

onMounted(() => {
  window.addEventListener('keydown', handleKeydown)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', handleKeydown)
  if (copyTimer) clearTimeout(copyTimer)
})
</script>
