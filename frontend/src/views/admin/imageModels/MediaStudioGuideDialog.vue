<template>
  <BaseDialog
    :show="show"
    title="编辑 AI 接入指南（即时生效）"
    width="extra-wide"
    :close-on-click-outside="!dirty && !saving"
    :close-on-escape="!saving"
    @close="requestClose"
  >
    <div class="space-y-4 text-gray-900 dark:text-gray-100">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex flex-wrap items-center gap-2" role="group" aria-label="指南类型">
          <button
            type="button"
            :class="activeKind === 'image' ? 'btn btn-primary btn-sm' : 'btn btn-secondary btn-sm'"
            :aria-pressed="activeKind === 'image'"
            :disabled="saving"
            @click="switchKind('image')"
          >
            生图指南
          </button>
          <button
            type="button"
            :class="activeKind === 'video' ? 'btn btn-primary btn-sm' : 'btn btn-secondary btn-sm'"
            :aria-pressed="activeKind === 'video'"
            :disabled="saving"
            @click="switchKind('video')"
          >
            生视频指南
          </button>
        </div>
        <div class="flex flex-wrap items-center gap-2 text-xs">
          <span
            v-if="snapshot"
            class="inline-flex items-center rounded-full px-2.5 py-0.5 font-medium"
            :class="
              snapshot.customized
                ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/40 dark:text-emerald-300'
                : 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-300'
            "
          >
            {{ snapshot.customized ? '已自定义覆盖（即时生效）' : '当前使用内置默认模板' }}
          </span>
          <button
            type="button"
            class="btn btn-secondary btn-sm"
            :disabled="loading || saving"
            @click="reloadCurrent"
          >
            重新加载
          </button>
        </div>
      </div>

      <p class="rounded-lg bg-gray-50 px-3.5 py-2.5 text-xs leading-relaxed text-gray-600 dark:bg-dark-800/80 dark:text-gray-300">
        保存后无需重新发版，用户在工作台「接入 AI」复制或下载 <code>.md</code> 时立即拿到最新内容。
        可用 <code>&#123;&#123;GATEWAY_V1&#125;&#125;</code> 作为主接口地址占位符（下发时自动替换为当前站点 <code>/v1</code> 地址）。
      </p>

      <div
        v-if="conflict"
        role="alert"
        class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-300 bg-amber-50 px-3.5 py-2.5 text-xs text-amber-900 dark:border-amber-700/60 dark:bg-amber-900/20 dark:text-amber-200"
      >
        <span>其他管理员刚刚更新了此指南，请先重新加载最新内容确认后再保存。</span>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="loadGuide(activeKind)">
          重新加载服务端版本
        </button>
      </div>

      <p
        v-if="error"
        role="alert"
        class="rounded-lg border border-red-200 bg-red-50 px-3.5 py-2.5 text-xs text-red-700 dark:border-red-800/60 dark:bg-red-900/20 dark:text-red-300"
      >
        {{ error }}
      </p>

      <div v-if="loading && !snapshot" class="py-12 text-center text-sm text-gray-500">
        正在加载{{ kindLabel }}指南…
      </div>

      <div v-else class="space-y-2">
        <label class="block space-y-1.5">
          <span class="sr-only">{{ kindLabel }} AI 接入指南 Markdown 原文</span>
          <textarea
            v-model="draft"
            rows="18"
            :disabled="loading || saving"
            spellcheck="false"
            class="input w-full resize-y font-mono text-xs leading-relaxed"
            :placeholder="`输入${kindLabel} AI 接入指南 Markdown 内容…`"
          />
        </label>
        <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-gray-500 dark:text-gray-400">
          <span role="status" :class="feedbackTone">
            {{ statusText }}
          </span>
          <span :class="tooLarge ? 'font-semibold text-red-600 dark:text-red-400' : ''">
            {{ draftBytes.toLocaleString() }} / {{ MAX_GUIDE_BYTES.toLocaleString() }} 字节
          </span>
        </div>
      </div>
    </div>

    <template #footer>
      <div class="flex flex-wrap items-center justify-between gap-3">
        <button
          type="button"
          class="btn btn-secondary btn-sm"
          :disabled="loading || saving || !snapshot?.customized"
          @click="resetToDefault"
        >
          恢复内置默认
        </button>
        <div class="flex flex-wrap items-center gap-2">
          <button type="button" class="btn btn-secondary btn-sm" :disabled="saving" @click="requestClose">
            关闭
          </button>
          <button
            type="button"
            class="btn btn-primary btn-sm"
            :disabled="loading || saving || !snapshot || !dirty || tooLarge"
            @click="saveGuide"
          >
            {{ saving ? '保存中…' : '保存并立即生效' }}
          </button>
        </div>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import {
  getMediaStudioAgentGuide,
  updateMediaStudioAgentGuide,
  type MediaStudioAgentGuideSnapshot,
  type MediaStudioModelKind,
} from '@/api/admin/mediaStudio'
import { defaultStudioGuideTemplate } from '@/features/studio-ui/guides'
import { extractApiErrorCode, extractApiErrorMessage } from '@/utils/apiError'

const MAX_GUIDE_BYTES = 128 * 1024
const textEncoder = new TextEncoder()

const props = defineProps<{
  show: boolean
  initialKind: MediaStudioModelKind
}>()

const emit = defineEmits<{
  close: []
}>()

const activeKind = ref<MediaStudioModelKind>(props.initialKind)
const snapshot = ref<MediaStudioAgentGuideSnapshot | null>(null)
const baseText = ref('')
const draft = ref('')
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const feedback = ref('')
const conflict = ref(false)

let abortController: AbortController | null = null
let loadSeq = 0

const kindLabel = computed(() => (activeKind.value === 'image' ? '生图' : '生视频'))
const normalizedDraft = computed(() => draft.value.replace(/\r\n/g, '\n'))
const normalizedBase = computed(() => baseText.value.replace(/\r\n/g, '\n'))
const dirty = computed(() => snapshot.value !== null && normalizedDraft.value !== normalizedBase.value)
const draftBytes = computed(() => textEncoder.encode(normalizedDraft.value).length)
const tooLarge = computed(() => draftBytes.value > MAX_GUIDE_BYTES)

const statusText = computed(() => {
  if (tooLarge.value) return '内容超过 128 KiB 上限，请精简后再保存。'
  if (dirty.value) return '有未保存修改。'
  if (feedback.value) return feedback.value
  return snapshot.value?.customized ? '当前生效的是后台自定义版本。' : '当前生效的是版本内置默认模板，编辑保存后即可热更新。'
})

const feedbackTone = computed(() => {
  if (tooLarge.value) return 'text-red-600 dark:text-red-400'
  if (dirty.value) return 'text-amber-700 dark:text-amber-300'
  if (feedback.value) return 'text-emerald-700 dark:text-emerald-400'
  return ''
})

function cancelInFlight() {
  abortController?.abort()
  abortController = null
}

function applySnapshot(next: MediaStudioAgentGuideSnapshot) {
  snapshot.value = next
  const content = next.customized ? next.markdown : defaultStudioGuideTemplate(next.kind)
  baseText.value = content
  draft.value = content
}

async function loadGuide(kind: MediaStudioModelKind) {
  cancelInFlight()
  const seq = ++loadSeq
  const controller = new AbortController()
  abortController = controller
  loading.value = true
  error.value = ''
  conflict.value = false
  try {
    const data = await getMediaStudioAgentGuide(kind, controller.signal)
    if (seq !== loadSeq) return
    applySnapshot(data)
  } catch (cause: unknown) {
    if (seq !== loadSeq || controller.signal.aborted) return
    error.value = extractApiErrorMessage(cause, '加载指南配置失败，请重试。')
  } finally {
    if (seq === loadSeq) {
      loading.value = false
      if (abortController === controller) {
        abortController = null
      }
    }
  }
}

function confirmDiscardIfDirty(): boolean {
  if (!dirty.value) return true
  return window.confirm('当前指南有未保存修改，确定放弃吗？')
}

function switchKind(next: MediaStudioModelKind) {
  if (next === activeKind.value || saving.value) return
  if (!confirmDiscardIfDirty()) return
  activeKind.value = next
  feedback.value = ''
  snapshot.value = null
  void loadGuide(next)
}

function reloadCurrent() {
  if (loading.value || saving.value) return
  if (!confirmDiscardIfDirty()) return
  feedback.value = ''
  void loadGuide(activeKind.value)
}

async function saveGuide() {
  if (!snapshot.value || saving.value || loading.value || tooLarge.value) return
  saving.value = true
  error.value = ''
  feedback.value = ''
  conflict.value = false
  try {
    const saved = await updateMediaStudioAgentGuide({
      kind: activeKind.value,
      markdown: normalizedDraft.value,
      expected_revision: snapshot.value.revision,
    })
    applySnapshot(saved)
    feedback.value = saved.customized
      ? `已保存${kindLabel.value}指南，用户端已立即生效。`
      : `已恢复${kindLabel.value}内置默认模板，用户端已立即生效。`
  } catch (cause: unknown) {
    if (
      extractApiErrorCode(cause) === 'STUDIO_AGENT_GUIDE_CHANGED' ||
      (typeof cause === 'object' && cause !== null && 'status' in cause && (cause as { status?: unknown }).status === 409)
    ) {
      conflict.value = true
    } else {
      error.value = extractApiErrorMessage(cause, '保存指南失败，请重试。')
    }
  } finally {
    saving.value = false
  }
}

async function resetToDefault() {
  if (!snapshot.value?.customized || saving.value || loading.value) return
  if (!window.confirm(`确定清空${kindLabel.value}自定义指南并恢复内置默认模板吗？`)) return
  saving.value = true
  error.value = ''
  feedback.value = ''
  conflict.value = false
  try {
    const saved = await updateMediaStudioAgentGuide({
      kind: activeKind.value,
      markdown: '',
      expected_revision: snapshot.value.revision,
    })
    applySnapshot(saved)
    feedback.value = `已恢复${kindLabel.value}内置默认模板，用户端已立即生效。`
  } catch (cause: unknown) {
    if (
      extractApiErrorCode(cause) === 'STUDIO_AGENT_GUIDE_CHANGED' ||
      (typeof cause === 'object' && cause !== null && 'status' in cause && (cause as { status?: unknown }).status === 409)
    ) {
      conflict.value = true
    } else {
      error.value = extractApiErrorMessage(cause, '恢复默认模板失败，请重试。')
    }
  } finally {
    saving.value = false
  }
}

function requestClose() {
  if (saving.value) return
  if (!confirmDiscardIfDirty()) return
  emit('close')
}

function hasDraft(): boolean {
  return props.show && dirty.value
}

watch(
  () => props.show,
  isOpen => {
    if (isOpen) {
      activeKind.value = props.initialKind
      feedback.value = ''
      error.value = ''
      conflict.value = false
      snapshot.value = null
      void loadGuide(props.initialKind)
    } else {
      cancelInFlight()
      loadSeq++
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => cancelInFlight())

defineExpose({ hasDraft })
</script>
