<template>
  <aside class="lib-handoff-banner" role="status" aria-live="polite">
    <div v-if="previewImages.length" class="lib-handoff-thumbs" aria-hidden="true">
      <div v-for="img in previewImages" :key="img" class="lib-handoff-thumb">
        <LibraryMedia :src="img" :alt="handoff.title" position="center" fallback-label="" />
      </div>
    </div>
    <div v-else class="lib-handoff-mark" aria-hidden="true">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
        <path stroke-linecap="round" stroke-linejoin="round" d="M7 17L17 7M9 7h8v8" />
      </svg>
    </div>

    <div class="lib-handoff-copy">
      <div class="lib-handoff-headline">
        <strong>已带入灵感参考：{{ handoff.title }}</strong>
        <code class="lib-handoff-ref">{{ handoff.ref_id }}</code>
      </div>
      <p>
        <template v-if="autoFilled">
          已自动填入左侧提示词输入框，可直接编辑并生成（不会自动扣费）
        </template>
        <template v-else>
          点击右侧按钮即可填入或复制完整风格/脚本提示词
        </template>
        <template v-if="handoff.reference_image_urls.length">
          ，同时已附带 {{ handoff.reference_image_urls.length }} 张参考图链接
        </template>
      </p>
    </div>

    <div class="lib-handoff-actions">
      <button
        v-if="canApply"
        type="button"
        class="lib-handoff-btn is-primary"
        @click="$emit('apply-prompt', handoff.prompt)"
      >
        {{ autoFilled ? '重新填入输入框' : applyLabel }}
      </button>
      <button type="button" class="lib-handoff-btn" :class="{ 'is-primary': !canApply }" @click="copyPrompt">
        复制提示词
      </button>
      <button
        v-if="handoff.reference_image_urls.length"
        type="button"
        class="lib-handoff-btn"
        @click="copyImages"
      >
        复制参考图链接
      </button>
      <button
        type="button"
        class="lib-handoff-close"
        aria-label="关闭灵感引用"
        @click="$emit('close')"
      >
        <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.8">
          <path stroke-linecap="round" d="M5.5 5.5l9 9M14.5 5.5l-9 9" />
        </svg>
      </button>
    </div>
  </aside>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useClipboard } from '@/composables/useClipboard'
import LibraryMedia from './LibraryMedia.vue'
import type { LibraryWorkbenchHandoff } from './handoff'

const props = withDefaults(
  defineProps<{
    handoff: LibraryWorkbenchHandoff
    autoFilled?: boolean
    canApply?: boolean
    applyLabel?: string
  }>(),
  {
    autoFilled: false,
    canApply: false,
    applyLabel: '填入输入框',
  },
)
defineEmits<{
  (event: 'close'): void
  (event: 'apply-prompt', prompt: string): void
}>()

const { copyToClipboard } = useClipboard()
const previewImages = computed(() => props.handoff.reference_image_urls.slice(0, 3))

function copyPrompt() {
  void copyToClipboard(props.handoff.prompt, '已复制灵感提示词，可直接粘贴到创作输入框')
}

function copyImages() {
  const joined = props.handoff.reference_image_urls.join('\n')
  void copyToClipboard(joined, `已复制 ${props.handoff.reference_image_urls.length} 条参考图链接`)
}
</script>

<style scoped>
.lib-handoff-banner {
  display: flex;
  align-items: center;
  gap: 12px;
  margin: 0 0 12px;
  padding: 10px 14px;
  border-radius: 14px;
  border: 1px solid var(--us-border-strong, rgba(15, 23, 42, 0.14));
  background: var(--us-bg-surface, #ffffff);
  color: var(--us-text-primary, #11131a);
  box-shadow: 0 12px 32px -22px rgba(0, 0, 0, 0.45);
}

.lib-handoff-thumbs {
  display: flex;
  align-items: center;
  flex-shrink: 0;
}

.lib-handoff-thumb {
  width: 34px;
  height: 34px;
  border-radius: 9px;
  overflow: hidden;
  border: 1.5px solid var(--us-bg-elevated, #ffffff);
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.18);
}

.lib-handoff-thumb + .lib-handoff-thumb {
  margin-left: -10px;
}

.lib-handoff-mark {
  display: grid;
  place-items: center;
  width: 34px;
  height: 34px;
  flex: 0 0 34px;
  border-radius: 10px;
  background: var(--us-accent-soft, rgba(99, 102, 241, 0.12));
  color: var(--us-accent, #6366f1);
}

.lib-handoff-mark svg {
  width: 17px;
  height: 17px;
}

.lib-handoff-copy {
  display: flex;
  min-width: 0;
  flex: 1;
  flex-direction: column;
  gap: 2px;
}

.lib-handoff-headline {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.lib-handoff-headline strong {
  font-size: 13px;
  font-weight: 600;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.lib-handoff-ref {
  flex-shrink: 0;
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  color: var(--us-text-secondary, #52576a);
  background: var(--us-bg-input, rgba(15, 23, 42, 0.06));
  border: 1px solid var(--us-border-subtle, rgba(15, 23, 42, 0.08));
}

.lib-handoff-copy p {
  margin: 0;
  font-size: 12px;
  color: var(--us-text-secondary, #52576a);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.lib-handoff-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.lib-handoff-btn {
  padding: 6px 12px;
  border-radius: 9px;
  font-size: 12px;
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
  border: 1px solid var(--us-border-strong, rgba(15, 23, 42, 0.14));
  background: var(--us-bg-input, rgba(15, 23, 42, 0.05));
  color: var(--us-text-primary, #11131a);
  transition: opacity 0.15s ease, border-color 0.15s ease;
}

.lib-handoff-btn:hover {
  border-color: var(--us-accent, #6366f1);
}

.lib-handoff-btn.is-primary {
  background: var(--us-btn-primary-bg, #11131a);
  color: var(--us-btn-primary-fg, #ffffff);
  border-color: transparent;
}

.lib-handoff-btn.is-primary:hover {
  opacity: 0.9;
}

.lib-handoff-close {
  display: grid;
  place-items: center;
  width: 30px;
  height: 30px;
  border-radius: 9px;
  border: 1px solid var(--us-border-subtle, rgba(15, 23, 42, 0.08));
  background: transparent;
  color: var(--us-text-secondary, #52576a);
  cursor: pointer;
}

.lib-handoff-close:hover {
  color: var(--us-text-primary, #11131a);
  background: var(--us-bg-input, rgba(15, 23, 42, 0.06));
}

.lib-handoff-close svg {
  width: 15px;
  height: 15px;
}

@media (max-width: 720px) {
  .lib-handoff-banner {
    flex-wrap: wrap;
    align-items: flex-start;
  }

  .lib-handoff-copy {
    flex-basis: calc(100% - 56px);
  }

  .lib-handoff-actions {
    width: 100%;
    justify-content: flex-end;
  }
}
</style>
