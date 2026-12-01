<template>
  <div class="mb-3 flex flex-wrap items-center justify-end gap-2 text-sm">
    <span class="hidden text-gray-500 sm:inline dark:text-dark-400">想用自己的 AI {{ label }}？</span>
    <button
      type="button"
      class="btn btn-secondary btn-sm inline-flex items-center gap-1.5"
      aria-haspopup="dialog"
      :aria-expanded="open && mode === 'guide'"
      @click="openPanel('guide')"
    >
      <Icon name="book" size="sm" aria-hidden="true" />AI 调用指南
    </button>
    <button
      type="button"
      class="btn btn-secondary btn-sm inline-flex items-center gap-1.5"
      aria-haspopup="dialog"
      :aria-expanded="open && mode === 'keys'"
      @click="openPanel('keys')"
    >
      管理{{ label }} Key
    </button>
  </div>

  <BaseDialog
    :show="open"
    :title="mode === 'guide' ? `${label} API 调用指南` : `管理${label} Key`"
    width="wide"
    mobile-sheet
    @close="closeDialog"
  >
    <div
      role="tablist"
      aria-label="工作台指南与密钥管理"
      class="mb-3 flex flex-wrap items-center gap-2 border-b border-gray-200 pb-2.5 dark:border-dark-700"
    >
      <button
        type="button"
        role="tab"
        :aria-selected="mode === 'guide'"
        :class="[
          'rounded-md px-3 py-1.5 text-xs font-medium transition-colors',
          mode === 'guide'
            ? 'bg-primary-50 text-primary-700 dark:bg-primary-950/40 dark:text-primary-300'
            : 'text-gray-600 hover:bg-gray-100 dark:text-dark-300 dark:hover:bg-dark-800'
        ]"
        @click="mode = 'guide'"
      >
        AI 调用指南
      </button>
      <button
        type="button"
        role="tab"
        :aria-selected="mode === 'keys'"
        :class="[
          'rounded-md px-3 py-1.5 text-xs font-medium transition-colors',
          mode === 'keys'
            ? 'bg-primary-50 text-primary-700 dark:bg-primary-950/40 dark:text-primary-300'
            : 'text-gray-600 hover:bg-gray-100 dark:text-dark-300 dark:hover:bg-dark-800'
        ]"
        @click="mode = 'keys'"
      >
        管理{{ label }} Key
      </button>
    </div>

    <template v-if="mode === 'guide'">
      <p class="mb-3 text-sm text-gray-700 dark:text-dark-300">
        不用在网页里操作。先点击<button
          type="button"
          class="mx-1 font-medium text-primary-600 underline dark:text-primary-400"
          @click="mode = 'keys'"
        >管理{{ label }} Key</button>，勾选要用的渠道并创建专用 Key。把 Key 保存在你自己的 Agent 密钥配置中，再把下面的 Markdown 复制给 AI。指南不含密钥，请勿把真实 Key 发到聊天里。
      </p>
      <label
        :for="`guide-${kind}-text`"
        class="mb-1 block text-xs font-semibold text-gray-600 dark:text-dark-400"
      >{{ label }}指南 · Markdown 原文</label>
      <textarea
        :id="`guide-${kind}-text`"
        ref="source"
        :value="markdown"
        readonly
        spellcheck="false"
        class="block h-44 w-full resize-y rounded-lg border border-gray-200 bg-gray-50 p-3 font-mono text-xs leading-relaxed text-gray-800 sm:h-64 dark:border-dark-600 dark:bg-dark-900 dark:text-dark-200"
      />
      <p v-if="manual" role="status" class="mt-2 text-sm">
        无法使用剪贴板，已选中全文。请使用系统复制，或下载 Markdown。
      </p>
    </template>

    <StudioAgentKeys
      v-else-if="open && mode === 'keys'"
      :kind="kind"
      :active="open && mode === 'keys'"
    />

    <template #footer>
      <div v-if="mode === 'guide'" class="flex w-full flex-wrap items-center justify-end gap-2">
        <button type="button" class="btn btn-secondary btn-sm" @click="download">
          <Icon name="download" size="sm" aria-hidden="true" />下载 .md
        </button>
        <button type="button" class="btn btn-primary btn-sm" @click="copy">
          <Icon :name="copied ? 'check' : 'clipboard'" size="sm" aria-hidden="true" />{{ copied ? '已复制' : '复制给 AI' }}
        </button>
      </div>
      <div v-else class="flex w-full flex-wrap items-center justify-end gap-2">
        <button type="button" class="btn btn-secondary btn-sm" @click="mode = 'guide'">
          返回指南
        </button>
        <button type="button" class="btn btn-primary btn-sm" @click="closeDialog">
          关闭
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { useClipboard } from '@/composables/useClipboard'
import { useAppStore } from '@/stores/app'
import StudioAgentKeys from './StudioAgentKeys.vue'
import { studioGuide, type StudioGuideKind } from './guides'

type PanelMode = 'guide' | 'keys'

const props = defineProps<{ kind: StudioGuideKind }>()
const app = useAppStore()
const { copyToClipboard, copied } = useClipboard()
const open = ref(false)
const mode = ref<PanelMode>('guide')
const manual = ref(false)
const source = ref<HTMLTextAreaElement>()
const label = computed(() => (props.kind === 'image' ? '生图' : '生视频'))
const markdown = computed(() => studioGuide(props.kind, app.apiBaseUrl || '', window.location.origin))

function openPanel(targetMode: PanelMode) {
  mode.value = targetMode
  open.value = true
}

function closeDialog() {
  open.value = false
  mode.value = 'guide'
}

watch(open, (isOpen) => {
  manual.value = false
  if (!isOpen) {
    mode.value = 'guide'
  }
})

watch(mode, () => {
  manual.value = false
})

async function copy() {
  manual.value = !(await copyToClipboard(markdown.value, '已复制指南，可粘贴给你的 AI'))
  if (manual.value) {
    source.value?.focus()
    source.value?.select()
  }
}

function download() {
  const url = URL.createObjectURL(new Blob([markdown.value], { type: 'text/markdown;charset=utf-8' }))
  const a = document.createElement('a')
  a.href = url
  a.download = `${props.kind}-studio-guide.md`
  document.body.appendChild(a)
  a.click()
  a.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
}
</script>
