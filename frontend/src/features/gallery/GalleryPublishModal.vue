<template>
  <Teleport to="body">
    <div
      v-if="open && source"
      class="tt-gallery-modal-root tt-gal-backdrop"
      :data-user-theme="userTheme"
      :class="{ dark: userTheme === 'dark' }"
      data-test="gallery-publish-modal"
      role="dialog"
      aria-modal="true"
      :aria-label="t('gallery.publish.modalTitle')"
      @click.self="handleClose"
    >
      <div class="tt-gal-publish-dialog">
        <!-- Header -->
        <div
          class="flex items-center justify-between px-5 py-4"
          style="border-bottom: 1px solid var(--gal-border)"
        >
          <h2 class="text-[16px] font-bold tracking-tight" style="color: var(--gal-ink)">
            {{ t('gallery.publish.modalTitle') }}
          </h2>
          <button
            type="button"
            class="tt-gal-close-btn !static !h-8 !w-8"
            :aria-label="t('gallery.publish.close')"
            :disabled="submitting"
            @click="handleClose"
          >
            <Icon name="x" size="xs" aria-hidden="true" />
          </button>
        </div>

        <!-- Published Success Screen -->
        <div
          v-if="publishedItem"
          data-test="gallery-publish-success"
          class="flex flex-col items-center gap-3 px-6 py-10 text-center"
        >
          <div
            class="flex h-12 w-12 items-center justify-center rounded-2xl"
            style="background: var(--gal-accent-soft); color: var(--gal-accent); border: 1px solid var(--gal-accent-border)"
          >
            <Icon name="check" size="md" aria-hidden="true" />
          </div>
          <h3 class="text-[16px] font-bold" style="color: var(--gal-ink)">
            {{ t('gallery.publish.successTitle') }}
          </h3>
          <p class="max-w-sm text-[13px] leading-relaxed" style="color: var(--gal-ink-muted)">
            {{ publishedItem.status === 'processing' ? t('gallery.publish.successQueuedDesc') : t('gallery.publish.successDesc') }}
          </p>
          <div class="mt-3 flex items-center gap-2.5">
            <button
              type="button"
              class="tt-gal-btn"
              @click="handleClose"
            >
              {{ t('gallery.publish.done') }}
            </button>
            <button
              type="button"
              data-test="gallery-publish-view-btn"
              class="tt-gal-btn is-primary"
              @click="openInGallery"
            >
              <span>{{ publishedItem.status === 'processing' ? t('gallery.publish.viewInMine') : t('gallery.publish.viewInGallery') }}</span>
              <Icon name="arrowRight" size="xs" aria-hidden="true" />
            </button>
          </div>
        </div>

        <!-- Publish Form -->
        <form v-else class="tt-gal-publish-body" @submit.prevent="handleSubmit">
          <!-- Source Compact Preview Strip -->
          <div
            class="flex items-center gap-3.5 rounded-2xl p-3"
            style="background: var(--gal-surface-subtle); border: 1px solid var(--gal-border)"
          >
            <div
              class="relative flex h-16 w-20 shrink-0 items-center justify-center overflow-hidden rounded-xl bg-black/80"
            >
              <img
                v-if="source.previewUrl"
                :src="source.previewUrl"
                :alt="title || source.defaultTitle || ''"
                class="h-full w-full object-cover"
              />
              <span v-else class="text-[11px] font-medium text-slate-400">
                {{ source.mediaType === 'video' ? t('gallery.card.video') : t('gallery.card.image') }}
              </span>
              <span
                v-if="source.mediaType === 'video'"
                class="pointer-events-none absolute inset-0 flex items-center justify-center bg-black/20 text-white"
              >
                <Icon name="play" size="xs" aria-hidden="true" />
              </span>
            </div>

            <div class="min-w-0 flex-1">
              <div class="truncate text-[13.5px] font-semibold" style="color: var(--gal-ink)">
                {{ title.trim() || source.defaultTitle || t('gallery.publish.modalTitle') }}
              </div>
              <div class="mt-1 flex flex-wrap items-center gap-1.5 text-[11.5px]" style="color: var(--gal-ink-muted)">
                <span v-if="source.model">{{ source.model }}</span>
                <span v-if="source.ratio">· {{ source.ratio }}</span>
                <span v-if="durationLabel" class="font-mono tabular-nums">· {{ durationLabel }}</span>
              </div>
            </div>
          </div>

          <!-- Banned Notice -->
          <div
            v-if="meStatus?.banned"
            data-test="gallery-publish-banned"
            role="alert"
            class="rounded-xl px-3.5 py-2.5 text-[12.5px] font-medium"
            style="background: rgba(239, 68, 68, 0.12); color: #ef4444; border: 1px solid rgba(239, 68, 68, 0.3)"
          >
            {{ t('gallery.publish.bannedNotice') }}
          </div>

          <!-- Title -->
          <div>
            <label class="tt-gal-field-label" for="tt-gal-pub-title">
              <span>{{ t('gallery.publish.titleLabel') }}</span>
              <span class="font-mono text-[11px] font-normal tabular-nums" style="color: var(--gal-ink-muted)">
                {{ title.length }}/160
              </span>
            </label>
            <input
              id="tt-gal-pub-title"
              v-model="title"
              data-test="gallery-publish-title"
              type="text"
              maxlength="160"
              required
              class="tt-gal-input"
              :placeholder="t('gallery.publish.titlePlaceholder')"
            />
          </div>

          <!-- Subtitle -->
          <div>
            <label class="tt-gal-field-label" for="tt-gal-pub-subtitle">
              <span>{{ t('gallery.publish.subtitleLabel') }}</span>
            </label>
            <input
              id="tt-gal-pub-subtitle"
              v-model="subtitle"
              type="text"
              maxlength="240"
              class="tt-gal-input"
              :placeholder="t('gallery.publish.subtitlePlaceholder')"
            />
          </div>

          <!-- Level 1 Channel (Scoped by source type to prevent cross-channel mismatch) -->
          <div>
            <div class="tt-gal-field-label">
              <span>{{ t('gallery.publish.channelLabel') }}</span>
            </div>
            <div class="flex flex-wrap gap-1.5">
              <button
                v-for="ch in availableChannels"
                :key="ch.id"
                type="button"
                :data-test="`gallery-publish-channel-${ch.id}`"
                class="tt-gal-tag-chip !h-8 !px-3.5 !text-[12.5px]"
                :class="{ 'is-active': channel === ch.id }"
                :disabled="availableChannels.length === 1"
                @click="channel = ch.id"
              >
                {{ t(ch.labelKey) }}
              </button>
            </div>
          </div>

          <!-- Level 2 Topic Tags (Automatically classified on server to prevent random tagging) -->
          <div
            data-test="gallery-auto-tags-notice"
            class="flex items-start gap-2.5 rounded-xl px-3.5 py-2.5"
            style="background: var(--gal-surface-subtle); border: 1px solid var(--gal-border)"
          >
            <svg
              class="mt-0.5 h-4 w-4 shrink-0"
              style="color: var(--gal-accent)"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="2"
              stroke-linecap="round"
              stroke-linejoin="round"
              aria-hidden="true"
            >
              <path d="M12 3l1.9 5.3L19.2 10.2l-5.3 1.9L12 17.4l-1.9-5.3-5.3-1.9 5.3-1.9L12 3z" />
            </svg>
            <div class="min-w-0">
              <div class="text-[12.5px] font-semibold" style="color: var(--gal-ink)">
                {{ t('gallery.publish.autoTagsTitle') }}
              </div>
              <div class="mt-0.5 text-[11.5px] leading-relaxed" style="color: var(--gal-ink-muted)">
                {{ t('gallery.publish.autoTagsDesc') }}
              </div>
            </div>
          </div>

          <!-- Public Prompt Switch -->
          <label
            class="flex cursor-pointer items-center justify-between gap-3 rounded-xl px-3.5 py-2.5"
            style="background: var(--gal-surface-subtle); border: 1px solid var(--gal-border)"
          >
            <div class="min-w-0">
              <div class="text-[13px] font-semibold" style="color: var(--gal-ink)">
                {{ t('gallery.publish.promptPublicLabel') }}
              </div>
              <div class="mt-0.5 text-[11.5px]" style="color: var(--gal-ink-muted)">
                {{ source.promptPreview?.trim() ? t('gallery.publish.promptPublicHint') : t('gallery.publish.promptPreviewEmpty') }}
              </div>
            </div>
            <input
              v-model="promptPublic"
              data-test="gallery-publish-prompt-toggle"
              type="checkbox"
              class="h-4 w-4 shrink-0 rounded accent-teal-500"
            />
          </label>

          <!-- Collapsible Guidelines (Mandatory checkbox ONLY on first publish) -->
          <div
            data-test="gallery-guidelines-box"
            class="rounded-xl px-3.5 py-2.5"
            style="background: var(--gal-surface-subtle); border: 1px solid var(--gal-border)"
          >
            <div class="flex items-center justify-between gap-2">
              <div
                v-if="needsGuidelineConsent"
                class="flex items-center gap-2 text-[12.5px]"
                style="color: var(--gal-ink)"
              >
                <input
                  id="tt-gal-guidelines-agree"
                  v-model="acceptedInForm"
                  data-test="gallery-guidelines-checkbox"
                  type="checkbox"
                  class="h-4 w-4 shrink-0 cursor-pointer rounded accent-teal-500"
                />
                <label for="tt-gal-guidelines-agree" class="cursor-pointer select-none">
                  {{ t('gallery.publish.guidelinesCheckbox') }}
                  <strong class="font-semibold">{{ t('gallery.publish.guidelinesLink') }}</strong>
                </label>
              </div>

              <div
                v-else
                data-test="gallery-guidelines-already-accepted"
                class="flex items-center gap-1.5 text-[12px]"
                style="color: var(--gal-ink-muted)"
              >
                <Icon name="check" size="xs" aria-hidden="true" />
                <span>{{ t('gallery.publish.guidelinesAcceptedHint') }} {{ t('gallery.publish.guidelinesLink') }}</span>
              </div>

              <button
                type="button"
                data-test="gallery-guidelines-toggle"
                class="shrink-0 text-[12px] font-medium transition-colors hover:underline"
                style="color: var(--gal-accent)"
                @click="guidelinesExpanded = !guidelinesExpanded"
              >
                {{ guidelinesExpanded ? t('gallery.publish.guidelinesCollapse') : t('gallery.publish.guidelinesExpand') }}
              </button>
            </div>

            <ol
              v-if="guidelinesExpanded"
              data-test="gallery-guidelines-rules"
              class="mt-2.5 list-decimal space-y-1.5 pl-4 text-[12px] leading-relaxed"
              style="color: var(--gal-ink-secondary)"
            >
              <li v-for="(rule, idx) in guidelineRules" :key="idx">{{ rule }}</li>
            </ol>
          </div>

          <!-- Error Banner -->
          <p
            v-if="errorMsg"
            data-test="gallery-publish-error"
            role="alert"
            class="rounded-xl px-3.5 py-2.5 text-[12.5px] font-medium"
            style="background: rgba(239, 68, 68, 0.12); color: #ef4444; border: 1px solid rgba(239, 68, 68, 0.28)"
          >
            {{ errorMsg }}
          </p>

          <!-- Footer Actions -->
          <div class="flex items-center justify-end gap-2.5 pt-1">
            <button
              type="button"
              class="tt-gal-btn"
              :disabled="submitting"
              @click="handleClose"
            >
              {{ t('gallery.publish.cancel') }}
            </button>
            <button
              type="submit"
              data-test="gallery-publish-submit"
              class="tt-gal-btn is-primary"
              :disabled="!canSubmit"
            >
              {{ submitting ? t('gallery.publish.submitting') : t('gallery.publish.submit') }}
            </button>
          </div>
        </form>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import './gallery.css'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import Icon from '@/components/icons/Icon.vue'
import { useUserShellTheme } from '@/composables/useUserShellTheme'
import {
  extractGalleryErrorCode,
  formatGalleryDuration,
  GALLERY_CHANNELS,
  galleryAPI,
  type GalleryChannel,
  type GalleryItem,
  type GalleryMeStatus,
  type GalleryPublishSource,
} from '@/api/gallery'

const props = defineProps<{
  open: boolean
  source: GalleryPublishSource | null
}>()

const emit = defineEmits<{
  close: []
  published: [item: GalleryItem]
}>()

const { t } = useI18n()
const router = useRouter()
const { userTheme } = useUserShellTheme()

const title = ref('')
const subtitle = ref('')
const channel = ref<GalleryChannel>('video')
const promptPublic = ref(false)
const meStatus = ref<GalleryMeStatus | null>(null)
const statusLoading = ref(false)
const acceptedInForm = ref(false)
const guidelinesExpanded = ref(false)
const submitting = ref(false)
const errorMsg = ref('')
const publishedItem = ref<GalleryItem | null>(null)

let statusAbort: AbortController | null = null

const durationLabel = computed(() => formatGalleryDuration(props.source?.durationMs))

const availableChannels = computed(() => {
  const src = props.source
  if (!src) return GALLERY_CHANNELS
  if (src.mediaType === 'image') {
    return GALLERY_CHANNELS.filter(c => c.id === 'image')
  }
  if (src.defaultChannel === 'digital_human') {
    return GALLERY_CHANNELS.filter(c => c.id === 'digital_human')
  }
  if (src.sourceType === 'canvas_export') {
    return GALLERY_CHANNELS.filter(c => c.id === 'canvas' || c.id === 'drama' || c.id === 'video')
  }
  return GALLERY_CHANNELS.filter(c => c.id === 'video' || c.id === 'drama')
})

const guidelineRules = computed<string[]>(() => [
  t('gallery.publish.guidelinesRules.r1'),
  t('gallery.publish.guidelinesRules.r2'),
  t('gallery.publish.guidelinesRules.r3'),
  t('gallery.publish.guidelinesRules.r4'),
])

const needsGuidelineConsent = computed(() => {
  if (!meStatus.value) return true
  return !meStatus.value.guideline_accepted
})

const canSubmit = computed(() => {
  if (!props.source || submitting.value || statusLoading.value) return false
  if (meStatus.value?.banned) return false
  if (!title.value.trim()) return false
  if (needsGuidelineConsent.value && !acceptedInForm.value) return false
  return true
})

function resetFormForSource(src: GalleryPublishSource | null) {
  publishedItem.value = null
  errorMsg.value = ''
  guidelinesExpanded.value = false
  acceptedInForm.value = false
  title.value = (src?.defaultTitle || '').trim().slice(0, 160)
  subtitle.value = (src?.defaultSubtitle || '').trim().slice(0, 240)
  const preferred = src?.defaultChannel || (src?.mediaType === 'image' ? 'image' : 'video')
  const allowed = availableChannels.value.map(c => c.id)
  channel.value = allowed.includes(preferred) ? preferred : (allowed[0] || 'video')
  promptPublic.value = Boolean(src?.promptPreview?.trim())
}

async function fetchStatus() {
  statusAbort?.abort()
  statusAbort = new AbortController()
  statusLoading.value = true
  try {
    meStatus.value = await galleryAPI.getMyStatus(statusAbort.signal)
  } catch (err) {
    if ((err as { name?: string })?.name === 'CanceledError') return
    meStatus.value = null
  } finally {
    statusLoading.value = false
  }
}

watch(
  [() => props.open, () => props.source] as const,
  ([isOpen, src]) => {
    if (isOpen && src) {
      resetFormForSource(src)
      void fetchStatus()
    } else {
      statusAbort?.abort()
    }
  },
  { immediate: true }
)

function mapPublishError(error: unknown): string {
  const code = extractGalleryErrorCode(error)
  switch (code) {
    case 'GALLERY_GUIDELINES_REQUIRED':
      return t('gallery.publish.errors.guidelinesRequired')
    case 'GALLERY_ALREADY_PUBLISHED':
      return t('gallery.publish.errors.duplicate')
    case 'GALLERY_BANNED':
      return t('gallery.publish.errors.banned')
    case 'GALLERY_INVALID_SOURCE':
      return t('gallery.publish.errors.invalidSource')
    case 'GALLERY_UNAVAILABLE':
      return t('gallery.publish.errors.unavailable')
    default:
      return t('gallery.publish.errors.generic')
  }
}

async function handleSubmit() {
  if (!props.source || submitting.value) return
  if (!title.value.trim()) {
    errorMsg.value = t('gallery.publish.errors.titleRequired')
    return
  }
  if (needsGuidelineConsent.value && !acceptedInForm.value) {
    errorMsg.value = t('gallery.publish.errors.guidelinesRequired')
    return
  }

  submitting.value = true
  errorMsg.value = ''
  try {
    const item = await galleryAPI.publish({
      source_type: props.source.sourceType,
      source_id: props.source.sourceId,
      title: title.value.trim(),
      subtitle: subtitle.value.trim() || undefined,
      channel: channel.value,
      tags: [],
      prompt_public: promptPublic.value,
      accept_guidelines: needsGuidelineConsent.value ? acceptedInForm.value : false,
    })
    publishedItem.value = item
    if (meStatus.value) {
      meStatus.value = {
        ...meStatus.value,
        guideline_accepted: true,
        published_count:
          item.status === 'published'
            ? meStatus.value.published_count + 1
            : meStatus.value.published_count,
      }
    }
    emit('published', item)
  } catch (err) {
    errorMsg.value = mapPublishError(err)
  } finally {
    submitting.value = false
  }
}

function handleClose() {
  if (submitting.value) return
  emit('close')
}

async function openInGallery() {
  const item = publishedItem.value
  emit('close')
  if (item?.status === 'processing') {
    await router.push({ path: '/gallery', query: { channel: 'mine' } })
    return
  }
  const id = item?.public_id
  await router.push(id ? { path: '/gallery', query: { item: id } } : { path: '/gallery' })
}

function handleKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && props.open && !submitting.value) {
    emit('close')
  }
}

onMounted(() => {
  window.addEventListener('keydown', handleKeydown)
})

onBeforeUnmount(() => {
  statusAbort?.abort()
  window.removeEventListener('keydown', handleKeydown)
})
</script>
