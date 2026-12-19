<template>
  <Teleport to="body">
    <Transition name="popup-fade">
      <div
        v-if="displayedAnnouncement"
        data-test="announcement-popup-overlay"
        class="fixed inset-0 z-[120] flex items-start justify-center overflow-y-auto bg-black/68 p-4 pt-[7vh] backdrop-blur-sm"
        @click="handleDismiss"
      >
        <div
          role="dialog"
          aria-modal="true"
          :aria-label="displayedAnnouncement.title"
          data-test="announcement-popup-card"
          class="relative w-full max-w-[640px] overflow-hidden rounded-2xl border border-gray-200/90 bg-white text-gray-900 shadow-[0_24px_64px_rgba(15,23,42,0.16)] dark:border-white/[0.12] dark:bg-[#121621] dark:text-[#eef2ff] dark:shadow-[0_32px_90px_rgba(0,0,0,0.75),inset_0_1px_0_rgba(255,255,255,0.08)]"
          @click.stop
        >
          <!-- Subtle Top Accent Hairline -->
          <div
            class="pointer-events-none absolute inset-x-0 top-0 h-px bg-gradient-to-r from-transparent via-violet-500/50 to-transparent dark:via-violet-400/65"
            aria-hidden="true"
          />

          <!-- Top Ambient Radial Wash (Seamless single-canvas card, no harsh 3-band boxes) -->
          <div
            class="pointer-events-none absolute inset-x-0 top-0 h-44 bg-[radial-gradient(68%_110%_at_14%_0%,rgba(124,58,237,0.07),transparent_72%)] dark:bg-[radial-gradient(68%_110%_at_14%_0%,rgba(139,92,246,0.17),transparent_74%)]"
            aria-hidden="true"
          />

          <!-- Seamless Header + Title -->
          <div class="relative px-6 pb-4 pt-6 sm:px-8 sm:pt-7">
            <div class="flex items-start justify-between gap-4">
              <div class="min-w-0 flex-1">
                <div class="mb-3 flex flex-wrap items-center gap-2">
                  <span
                    class="inline-flex items-center gap-1.5 rounded-full border border-violet-200/90 bg-violet-50/90 px-2.5 py-0.5 text-[11px] font-semibold tracking-[0.01em] text-violet-700 dark:border-violet-400/30 dark:bg-violet-500/[0.14] dark:text-violet-200"
                  >
                    <svg
                      class="h-3 w-3 shrink-0 text-violet-500 dark:text-violet-300"
                      viewBox="0 0 24 24"
                      fill="currentColor"
                      aria-hidden="true"
                    >
                      <path d="M12 2L14.6 9.4L22 12L14.6 14.6L12 22L9.4 14.6L2 12L9.4 9.4L12 2Z" />
                    </svg>
                    <span>{{ t('announcements.releaseBadge') }}</span>
                  </span>

                  <span
                    v-if="preview"
                    class="inline-flex items-center rounded-full border border-sky-200 bg-sky-50 px-2.5 py-0.5 text-[11px] font-medium text-sky-700 dark:border-sky-400/30 dark:bg-sky-500/[0.12] dark:text-sky-200"
                  >
                    {{ t('announcements.previewBadge') }}
                  </span>

                  <time class="text-[11.5px] text-gray-500 dark:text-[#8d96ab]">
                    {{ formatRelativeWithDateTime(displayedAnnouncement.created_at) }}
                  </time>
                </div>

                <h2 class="text-[21px] font-semibold leading-snug tracking-[-0.025em] text-gray-950 dark:text-white sm:text-[23px]">
                  {{ displayedAnnouncement.title }}
                </h2>
              </div>

              <!-- Lightweight Close Control -->
              <button
                type="button"
                :aria-label="t('common.close')"
                data-testid="announcement-popup-dismiss"
                @click="handleDismiss"
                class="inline-flex shrink-0 items-center justify-center gap-1.5 rounded-full border border-gray-200/90 bg-white/85 text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:border-white/[0.12] dark:bg-white/[0.05] dark:text-[#9aa4ba] dark:hover:border-white/[0.24] dark:hover:bg-white/[0.1] dark:hover:text-white"
                :class="preview ? 'h-8 px-3 text-xs font-medium' : 'h-8 w-8'"
              >
                <svg class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.1" aria-hidden="true">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" />
                </svg>
                <span v-if="preview">{{ t('common.close') }}</span>
              </button>
            </div>
          </div>

          <!-- Editorial Markdown Body -->
          <div
            class="popup-scroll relative max-h-[60vh] overflow-y-auto px-6 sm:px-8"
            :class="primaryAction ? 'pb-4 pt-1' : 'pb-7 pt-1'"
            @click="handleContentClick"
          >
            <div
              class="markdown-body prose prose-sm max-w-none dark:prose-invert"
              v-html="renderedContent"
            />
          </div>

          <!-- Direct Action Strip (Only shown when announcement links to a destination page; zero legacy 'Mark as Read' chrome) -->
          <div
            v-if="primaryAction"
            class="relative flex items-center justify-end px-6 pb-6 pt-2 sm:px-8 sm:pb-7"
          >
            <button
              type="button"
              data-testid="announcement-popup-action"
              @click="handlePrimaryAction"
              class="inline-flex items-center gap-1.5 rounded-full bg-gray-900 px-5 py-2 text-[13px] font-semibold text-white transition-all hover:bg-gray-800 active:scale-[0.98] dark:bg-white dark:text-[#0e1118] dark:hover:bg-[#eaeef6]"
            >
              <span>{{ primaryAction.label }}</span>
              <svg class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.2" aria-hidden="true">
                <path stroke-linecap="round" stroke-linejoin="round" d="M13.5 4.5 21 12m0 0-7.5 7.5M21 12H3" />
              </svg>
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, getCurrentInstance, inject, onBeforeUnmount, onMounted, watch } from 'vue'
import { routerKey, type Router } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import { useAnnouncementStore } from '@/stores/announcements'
import { formatRelativeWithDateTime } from '@/utils/format'
import {
  extractPrimaryInternalAction,
  isSafeInternalAnnouncementPath,
} from '@/utils/announcementContent'
import type { Announcement, UserAnnouncement } from '@/types'
import '@/styles/announcement-markdown.css'

type PreviewAnnouncement = Pick<Announcement | UserAnnouncement, 'title' | 'content' | 'created_at'> & {
  id?: number
  read_at?: string | null
}

const props = withDefaults(defineProps<{
  announcement?: PreviewAnnouncement | null
  preview?: boolean
}>(), {
  announcement: null,
  preview: false,
})

const emit = defineEmits<{
  close: []
}>()

const { t } = useI18n()
const announcementStore = useAnnouncementStore()
const currentInstance = getCurrentInstance()
const injectedRouter = inject(routerKey, null)
const autoMarkedIds = new Set<number>()

const displayedAnnouncement = computed<PreviewAnnouncement | null>(() => (
  props.preview ? props.announcement : announcementStore.currentPopup
))

marked.setOptions({
  breaks: true,
  gfm: true,
})

const renderedContent = computed(() => {
  const content = displayedAnnouncement.value?.content
  if (!content) return ''
  const html = marked.parse(content) as string
  return DOMPurify.sanitize(html)
})

const primaryAction = computed(() => extractPrimaryInternalAction(displayedAnnouncement.value?.content))

function resolveRouter(): Router | undefined {
  return (
    injectedRouter ??
    ((currentInstance?.proxy as { $router?: Router } | null)?.$router) ??
    (currentInstance?.appContext.config.globalProperties.$router as Router | undefined)
  )
}

function handleDismiss() {
  if (props.preview) {
    emit('close')
    return
  }
  void announcementStore.dismissPopup()
}

function navigateAndDismiss(to: string) {
  const targetRouter = resolveRouter()
  handleDismiss()
  if (targetRouter && !props.preview) {
    void targetRouter.push(to)
  }
}

function handlePrimaryAction() {
  if (!primaryAction.value) return
  navigateAndDismiss(primaryAction.value.to)
}

function handleContentClick(event: MouseEvent) {
  const anchor = (event.target as HTMLElement | null)?.closest?.('a')
  if (!anchor) return
  const href = anchor.getAttribute('href')
  if (isSafeInternalAnnouncementPath(href)) {
    event.preventDefault()
    navigateAndDismiss(href)
  }
}

function handleEscape(event: KeyboardEvent) {
  if (event.key === 'Escape' && displayedAnnouncement.value) {
    handleDismiss()
  }
}

onMounted(() => {
  document.addEventListener('keydown', handleEscape)
})

// Open-as-read: automatically mark non-preview popups read on display so they never nag repeatedly.
// Body overflow: only set, never unset in non-preview mode (bell component coordinates restore).
watch(
  displayedAnnouncement,
  (popup) => {
    if (popup) {
      document.body.style.overflow = 'hidden'
      if (!props.preview && typeof popup.id === 'number' && !popup.read_at && !autoMarkedIds.has(popup.id)) {
        autoMarkedIds.add(popup.id)
        void announcementStore.markAsRead(popup.id)
      }
    } else if (props.preview) {
      document.body.style.overflow = ''
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  document.removeEventListener('keydown', handleEscape)
  if (props.preview) {
    document.body.style.overflow = ''
  }
})
</script>

<style scoped>
.popup-fade-enter-active {
  transition: opacity 0.22s cubic-bezier(0.16, 1, 0.3, 1);
}

.popup-fade-leave-active {
  transition: opacity 0.16s ease;
}

.popup-fade-enter-from,
.popup-fade-leave-to {
  opacity: 0;
}

.popup-fade-enter-active > div {
  transition: transform 0.22s cubic-bezier(0.16, 1, 0.3, 1), opacity 0.22s ease;
}

.popup-fade-leave-active > div {
  transition: transform 0.16s ease, opacity 0.16s ease;
}

.popup-fade-enter-from > div {
  transform: scale(0.96) translateY(-10px);
  opacity: 0;
}

.popup-fade-leave-to > div {
  transform: scale(0.98) translateY(-4px);
  opacity: 0;
}

.popup-scroll::-webkit-scrollbar {
  width: 6px;
}

.popup-scroll::-webkit-scrollbar-track {
  background: transparent;
}

.popup-scroll::-webkit-scrollbar-thumb {
  background: rgba(148, 163, 184, 0.32);
  border-radius: 999px;
}

.popup-scroll::-webkit-scrollbar-thumb:hover {
  background: rgba(148, 163, 184, 0.52);
}
</style>
