<template>
  <Teleport to="body">
    <aside
      class="lib-handoff-toast"
      :data-user-theme="userTheme"
      :class="{ dark: userTheme === 'dark' }"
      data-test="library-handoff-toast"
      role="status"
      aria-live="polite"
      @mouseenter="pauseAutoDismiss"
      @mouseleave="resumeAutoDismiss"
      @focusin="pauseAutoDismiss"
      @focusout="resumeAutoDismiss"
    >
      <div class="lib-handoff-row">
        <div v-if="previewImages.length" class="lib-handoff-thumbs" aria-hidden="true">
          <div v-for="img in previewImages" :key="img" class="lib-handoff-thumb">
            <LibraryMedia :src="img" :alt="handoff.title" position="center" fallback-label="" />
          </div>
        </div>
        <div v-else class="lib-handoff-mark" aria-hidden="true">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 3l1.9 5.3L19.2 10.2l-5.3 1.9L12 17.4l-1.9-5.3-5.3-1.9 5.3-1.9L12 3z" />
          </svg>
        </div>

        <div class="lib-handoff-copy">
          <div class="lib-handoff-headline">
            <span class="lib-handoff-tag">{{ isGallerySource ? '已带入同款' : '已带入灵感' }}</span>
            <strong :title="handoff.title">{{ handoff.title }}</strong>
          </div>
          <p>
            <template v-if="summary">
              {{ summary }}
            </template>
            <template v-else-if="autoFilled">
              已填入左侧提示词框，可直接编辑生成
            </template>
            <template v-else>
              点击下方按钮即可填入或复制提示词
            </template>
            <template v-if="handoff.reference_image_urls.length">
              · 含 {{ handoff.reference_image_urls.length }} 张参考图
            </template>
          </p>
        </div>

        <button
          type="button"
          class="lib-handoff-close"
          aria-label="关闭提示"
          @click="$emit('close')"
        >
          <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.8">
            <path stroke-linecap="round" d="M5.5 5.5l9 9M14.5 5.5l-9 9" />
          </svg>
        </button>
      </div>

      <div class="lib-handoff-actions">
        <button
          v-if="canApply"
          type="button"
          class="lib-handoff-btn is-primary"
          @click="$emit('apply-prompt', handoff.prompt)"
        >
          {{ autoFilled ? '重新填入' : applyLabel }}
        </button>
        <button
          type="button"
          class="lib-handoff-btn"
          :class="{ 'is-primary': !canApply }"
          @click="copyPrompt"
        >
          复制提示词
        </button>
        <button
          v-if="handoff.reference_image_urls.length"
          type="button"
          class="lib-handoff-btn"
          @click="copyImages"
        >
          复制参考图
        </button>
      </div>
    </aside>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted } from 'vue'
import { useClipboard } from '@/composables/useClipboard'
import { useUserShellTheme } from '@/composables/useUserShellTheme'
import LibraryMedia from './LibraryMedia.vue'
import type { LibraryWorkbenchHandoff } from './handoff'

const AUTO_DISMISS_MS = 14_000

const props = withDefaults(
  defineProps<{
    handoff: LibraryWorkbenchHandoff
    autoFilled?: boolean
    canApply?: boolean
    applyLabel?: string
    summary?: string
  }>(),
  {
    autoFilled: false,
    canApply: false,
    applyLabel: '填入输入框',
    summary: '',
  },
)

const emit = defineEmits<{
  (event: 'close'): void
  (event: 'apply-prompt', prompt: string): void
}>()

const { copyToClipboard } = useClipboard()
const { userTheme } = useUserShellTheme()
const previewImages = computed(() => props.handoff.reference_image_urls.slice(0, 2))
const isGallerySource = computed(() => props.handoff.source === 'gallery')

let dismissTimer: ReturnType<typeof setTimeout> | undefined

function scheduleAutoDismiss() {
  if (dismissTimer) clearTimeout(dismissTimer)
  dismissTimer = setTimeout(() => {
    dismissTimer = undefined
    emit('close')
  }, AUTO_DISMISS_MS)
}

function pauseAutoDismiss() {
  if (dismissTimer) {
    clearTimeout(dismissTimer)
    dismissTimer = undefined
  }
}

function resumeAutoDismiss() {
  scheduleAutoDismiss()
}

function copyPrompt() {
  void copyToClipboard(props.handoff.prompt, '已复制提示词，可直接粘贴到创作输入框')
}

function copyImages() {
  const joined = props.handoff.reference_image_urls.join('\n')
  void copyToClipboard(joined, `已复制 ${props.handoff.reference_image_urls.length} 条参考图链接`)
}

onMounted(() => {
  scheduleAutoDismiss()
})

onBeforeUnmount(() => {
  pauseAutoDismiss()
})
</script>

<style scoped>
/* Detached Floating Liquid Glass Toast — Strictly 0px Page Layout Push (DESIGN.md §2.2) */
.lib-handoff-toast {
  --lh-surface: rgba(255, 255, 255, 0.94);
  --lh-border: rgba(15, 23, 42, 0.12);
  --lh-ink: #0f172a;
  --lh-muted: #64748b;
  --lh-accent: #0d9488;
  --lh-accent-soft: rgba(13, 148, 136, 0.11);
  --lh-accent-border: rgba(13, 148, 136, 0.3);
  --lh-btn-bg: rgba(15, 23, 42, 0.05);
  --lh-btn-hover: rgba(15, 23, 42, 0.09);
  --lh-primary-bg: #0f172a;
  --lh-primary-ink: #ffffff;
  --lh-shadow: 0 22px 54px -18px rgba(15, 23, 42, 0.28), 0 4px 14px rgba(15, 23, 42, 0.08);

  position: fixed;
  right: 20px;
  bottom: 20px;
  z-index: 75;
  display: flex;
  flex-direction: column;
  gap: 10px;
  width: min(392px, calc(100vw - 24px));
  padding: 12px 13px;
  border-radius: 16px;
  border: 1px solid var(--lh-border);
  background: var(--lh-surface);
  backdrop-filter: blur(22px) saturate(180%);
  -webkit-backdrop-filter: blur(22px) saturate(180%);
  color: var(--lh-ink);
  box-shadow: var(--lh-shadow);
  animation: lib-handoff-in 240ms cubic-bezier(0.22, 1, 0.36, 1) both;
}

.lib-handoff-toast.dark,
.lib-handoff-toast[data-user-theme='dark'] {
  --lh-surface: rgba(16, 23, 36, 0.92);
  --lh-border: rgba(255, 255, 255, 0.14);
  --lh-ink: #f8fafc;
  --lh-muted: #94a3b8;
  --lh-accent: #2dd4bf;
  --lh-accent-soft: rgba(45, 212, 191, 0.14);
  --lh-accent-border: rgba(45, 212, 191, 0.36);
  --lh-btn-bg: rgba(255, 255, 255, 0.06);
  --lh-btn-hover: rgba(255, 255, 255, 0.11);
  --lh-primary-bg: #f8fafc;
  --lh-primary-ink: #0b0f17;
  --lh-shadow: 0 26px 64px -16px rgba(0, 0, 0, 0.72), inset 0 1px 0 rgba(255, 255, 255, 0.12);
}

.lib-handoff-row {
  display: flex;
  align-items: flex-start;
  gap: 10px;
}

.lib-handoff-thumbs {
  display: flex;
  align-items: center;
  flex-shrink: 0;
  padding-top: 2px;
}

.lib-handoff-thumb {
  width: 30px;
  height: 30px;
  border-radius: 8px;
  overflow: hidden;
  border: 1.5px solid var(--lh-surface);
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.18);
}

.lib-handoff-thumb + .lib-handoff-thumb {
  margin-left: -8px;
}

.lib-handoff-mark {
  display: grid;
  place-items: center;
  width: 30px;
  height: 30px;
  flex: 0 0 30px;
  margin-top: 1px;
  border-radius: 10px;
  border: 1px solid var(--lh-accent-border);
  background: var(--lh-accent-soft);
  color: var(--lh-accent);
}

.lib-handoff-mark svg {
  width: 15px;
  height: 15px;
}

.lib-handoff-copy {
  display: flex;
  min-width: 0;
  flex: 1;
  flex-direction: column;
  gap: 3px;
}

.lib-handoff-headline {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.lib-handoff-tag {
  flex-shrink: 0;
  padding: 1px 7px;
  border-radius: 999px;
  border: 1px solid var(--lh-accent-border);
  background: var(--lh-accent-soft);
  color: var(--lh-accent);
  font-size: 10.5px;
  font-weight: 600;
  line-height: 1.45;
}

.lib-handoff-headline strong {
  font-size: 12.5px;
  font-weight: 600;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.lib-handoff-copy p {
  margin: 0;
  font-size: 11.5px;
  line-height: 1.4;
  color: var(--lh-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.lib-handoff-close {
  display: grid;
  place-items: center;
  width: 26px;
  height: 26px;
  flex: 0 0 26px;
  border-radius: 8px;
  border: 0;
  background: transparent;
  color: var(--lh-muted);
  cursor: pointer;
  transition: background-color 140ms ease, color 140ms ease;
}

.lib-handoff-close:hover {
  color: var(--lh-ink);
  background: var(--lh-btn-bg);
}

.lib-handoff-close svg {
  width: 14px;
  height: 14px;
}

.lib-handoff-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 7px;
}

.lib-handoff-btn {
  height: 28px;
  padding: 0 11px;
  border-radius: 8px;
  font-size: 11.5px;
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
  border: 1px solid var(--lh-border);
  background: var(--lh-btn-bg);
  color: var(--lh-ink);
  transition: background-color 140ms ease, border-color 140ms ease, opacity 140ms ease;
}

.lib-handoff-btn:hover {
  background: var(--lh-btn-hover);
  border-color: var(--lh-accent-border);
}

.lib-handoff-btn.is-primary {
  background: var(--lh-primary-bg);
  color: var(--lh-primary-ink);
  border-color: transparent;
}

.lib-handoff-btn.is-primary:hover {
  opacity: 0.9;
}

@keyframes lib-handoff-in {
  from {
    opacity: 0;
    transform: translate3d(0, 12px, 0) scale(0.98);
  }
  to {
    opacity: 1;
    transform: translate3d(0, 0, 0) scale(1);
  }
}

@media (max-width: 820px) {
  .lib-handoff-toast {
    right: 12px;
    bottom: 78px;
  }
}

@media (prefers-reduced-motion: reduce) {
  .lib-handoff-toast {
    animation: none;
  }
}
</style>
