<template>
  <button
    v-if="!hideTrigger"
    type="button"
    class="btn btn-secondary btn-sm inline-flex items-center gap-1.5"
    aria-haspopup="dialog"
    :aria-expanded="open"
    @click="openDialog"
  >
    <Icon name="book" size="sm" aria-hidden="true" />接入 AI
  </button>

  <BaseDialog
    :show="open"
    :title="`${label} API 接入指南`"
    width="wide"
    mobile-sheet
    @close="closeDialog"
  >
    <!-- 第 1 步：快捷准备普通 API Key（独立复制，绝不写入下方 Markdown 文档） -->
    <div class="mb-3 rounded-lg border border-gray-200 bg-gray-50/80 p-3 dark:border-dark-600 dark:bg-dark-900/60">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-1.5 text-xs font-semibold text-gray-800 dark:text-dark-100">
          <Icon name="key" size="sm" class="text-primary-600 dark:text-primary-400" aria-hidden="true" />
          <span>第 1 步 · 准备普通 API Key（不写入下方指南）</span>
        </div>
        <router-link
          to="/keys"
          class="inline-flex items-center gap-1 text-xs font-medium text-primary-600 underline hover:text-primary-700 dark:text-primary-400"
          @click="closeDialog"
        >
          <span>前往 API 密钥管理</span>
          <Icon name="externalLink" size="xs" aria-hidden="true" />
        </router-link>
      </div>

      <!-- 加载中 -->
      <p v-if="loadingChannels" class="mt-2 text-xs text-gray-500 dark:text-dark-400">
        正在识别可用的{{ label }}聚合分组…
      </p>

      <!-- 已识别可用媒体分组：提供快捷一键创建普通 Key -->
      <div v-else-if="channels.length > 0" class="mt-2 space-y-2">
        <div class="flex flex-wrap items-center gap-2">
          <label :for="`guide-${kind}-group`" class="text-xs text-gray-600 dark:text-dark-300">
            绑定分组
          </label>
          <select
            :id="`guide-${kind}-group`"
            v-model.number="selectedGroupId"
            class="rounded-md border border-gray-300 bg-white px-2 py-1 text-xs text-gray-800 focus:border-primary-500 focus:outline-none dark:border-dark-600 dark:bg-dark-800 dark:text-dark-100"
          >
            <option v-for="ch in channels" :key="ch.id" :value="ch.id">
              {{ ch.name }}{{ ch.recommended ? `（推荐 · ${label}聚合分组）` : '' }}
            </option>
          </select>
          <button
            type="button"
            class="btn btn-primary btn-xs inline-flex items-center gap-1"
            :disabled="creatingKey || !selectedGroupId"
            @click="createQuickKey"
          >
            <Icon name="plus" size="xs" aria-hidden="true" />
            <span>{{ createButtonLabel }}</span>
          </button>
          <span
            v-if="selectedChannel?.recommended"
            class="rounded bg-primary-50 px-1.5 py-0.5 text-[11px] font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300"
          >
            一把 Key 覆盖全平台{{ label }}模型
          </span>
        </div>

        <p v-if="createError" role="alert" class="text-xs text-red-600 dark:text-red-400">
          {{ createError }}
        </p>

        <!-- 展示刚创建或当前分组已有的普通 API Key，提供独立复制按钮 -->
        <div
          v-if="activeKey"
          class="rounded-md border border-primary-200/80 bg-white p-2.5 dark:border-primary-800/50 dark:bg-dark-800"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex min-w-0 items-center gap-1.5 text-xs">
              <span
                class="shrink-0 rounded px-1.5 py-0.5 text-[11px] font-medium"
                :class="
                  justCreatedKeyId === activeKey.id
                    ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
                    : 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-dark-200'
                "
              >
                {{ justCreatedKeyId === activeKey.id ? '已新建' : '当前分组已有可用 Key' }}
              </span>
              <span class="truncate font-medium text-gray-800 dark:text-dark-100">{{ activeKey.name }}</span>
              <code class="truncate rounded bg-gray-100 px-1.5 py-0.5 font-mono text-[11px] text-gray-700 dark:bg-dark-900 dark:text-dark-200">
                {{ revealKey ? activeKey.key : maskKey(activeKey.key) }}
              </code>
              <button
                type="button"
                class="rounded p-0.5 text-gray-500 hover:bg-gray-100 hover:text-gray-700 dark:text-dark-400 dark:hover:bg-dark-700 dark:hover:text-dark-200"
                :title="revealKey ? '隐藏密钥' : '显示密钥'"
                :aria-label="revealKey ? '隐藏密钥' : '显示密钥'"
                @click="revealKey = !revealKey"
              >
                <Icon :name="revealKey ? 'eyeOff' : 'eye'" size="xs" aria-hidden="true" />
              </button>
            </div>
            <div class="flex flex-wrap items-center gap-1.5">
              <button
                type="button"
                class="btn btn-secondary btn-xs inline-flex items-center gap-1"
                @click="copyEnvLine"
              >
                <Icon :name="copiedKeyMode === 'env' ? 'check' : 'clipboard'" size="xs" aria-hidden="true" />
                <span>{{ copiedKeyMode === 'env' ? '已复制 .env 行' : '复制 .env 行' }}</span>
              </button>
              <button
                type="button"
                class="btn btn-secondary btn-xs inline-flex items-center gap-1"
                @click="copyRawKey"
              >
                <Icon :name="copiedKeyMode === 'raw' ? 'check' : 'clipboard'" size="xs" aria-hidden="true" />
                <span>{{ copiedKeyMode === 'raw' ? '已复制 Key' : '仅复制 Key' }}</span>
              </button>
            </div>
          </div>
          <p v-if="keyCopyFallback" class="mt-1.5 text-[11px] text-amber-700 dark:text-amber-300">
            无法访问系统剪贴板，请点击上方小眼睛展开后手动复制。
          </p>
        </div>

        <p v-else-if="loadingKeys" class="text-xs text-gray-500 dark:text-dark-400">
          正在检查当前分组是否已有可用 Key…
        </p>
      </div>

      <!-- 无可用媒体分组或加载降级时的文字引导 -->
      <p v-else class="mt-2 text-xs leading-relaxed text-gray-700 dark:text-dark-300">
        前往<router-link
          to="/keys"
          class="mx-1 font-medium text-primary-600 underline dark:text-primary-400"
          @click="closeDialog"
        >API 密钥</router-link>页面创建一把绑定「<strong>{{ label }}聚合分组</strong>」（一把 Key 即可覆盖全部{{ label }}模型，也可按需绑定单个专用分组）的普通 API Key。
      </p>

      <p class="mt-2 text-xs leading-relaxed text-gray-600 dark:text-dark-400">
        请将 Key 写入本地 <code class="rounded bg-gray-100 px-1 py-0.5 text-[11px] dark:bg-dark-800">.env</code>（如 <code class="rounded bg-gray-100 px-1 py-0.5 text-[11px] dark:bg-dark-800">{{ envKeyName }}=sk-...</code>）或系统环境变量，<strong>切勿直接粘贴到 AI 聊天框</strong>（很多 AI 检测到聊天中的明文密钥会拒绝使用并劝你换 Key）。<strong>通过 API 生成的作品独立交付，默认不进入网页工作台列表，也不占用个人云盘空间。</strong>
      </p>
    </div>

    <!-- 第 2 步：不含密钥的纯标准协议接入指南 -->
    <label
      :for="`guide-${kind}-text`"
      class="mb-1 block text-xs font-semibold text-gray-600 dark:text-dark-400"
    >第 2 步 · {{ label }}接入指南（不含密钥，可直接复制给 AI）</label>
    <textarea
      :id="`guide-${kind}-text`"
      ref="source"
      :value="markdown"
      readonly
      spellcheck="false"
      class="block h-52 w-full resize-y rounded-lg border border-gray-200 bg-gray-50 p-3 font-mono text-xs leading-relaxed text-gray-800 sm:h-64 dark:border-dark-600 dark:bg-dark-900 dark:text-dark-200"
    />
    <p v-if="manual" role="status" class="mt-2 text-sm">
      无法使用剪贴板，已选中全文。请使用系统复制，或下载 Markdown。
    </p>

    <template #footer>
      <div class="flex w-full flex-wrap items-center justify-end gap-2">
        <button type="button" class="btn btn-secondary btn-sm" @click="download">
          <Icon name="download" size="sm" aria-hidden="true" />下载 .md
        </button>
        <button type="button" class="btn btn-primary btn-sm" @click="copy">
          <Icon :name="copied ? 'check' : 'clipboard'" size="sm" aria-hidden="true" />{{ copied ? '已复制' : '复制给 AI' }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { apiClient } from '@/api/client'
import { keysAPI } from '@/api/keys'
import { useClipboard } from '@/composables/useClipboard'
import { useAppStore } from '@/stores/app'
import type { ApiKey } from '@/types'
import { studioGuide, type StudioGuideKind } from './guides'

interface StudioAgentChannel {
  id: number
  name: string
  recommended?: boolean
}

interface StudioAgentSettingsResponse {
  channels?: StudioAgentChannel[]
}

const props = withDefaults(defineProps<{ kind: StudioGuideKind; hideTrigger?: boolean }>(), {
  hideTrigger: false
})
const app = useAppStore()
const { copyToClipboard: copyGuideToClipboard, copied } = useClipboard()
const { copyToClipboard: copyKeyToClipboard } = useClipboard()
const open = ref(false)
const manual = ref(false)
const source = ref<HTMLTextAreaElement>()

const loadingChannels = ref(false)
const channels = ref<StudioAgentChannel[]>([])
const selectedGroupId = ref<number | null>(null)
const loadingKeys = ref(false)
const existingKeys = ref<ApiKey[]>([])
const creatingKey = ref(false)
const createError = ref('')
const justCreatedKeyId = ref<number | null>(null)
const revealKey = ref(false)
const copiedKeyMode = ref<'env' | 'raw' | null>(null)
const keyCopyFallback = ref(false)

let copiedKeyTimer: number | undefined
let loadSeq = 0
let keySeq = 0

const label = computed(() => (props.kind === 'image' ? '生图' : '生视频'))
const envKeyName = computed(() => (props.kind === 'image' ? 'SUB2_IMAGE_API_KEY' : 'SUB2_VIDEO_API_KEY'))
const markdown = computed(() => studioGuide(props.kind, app.apiBaseUrl || '', window.location.origin))
const selectedChannel = computed(() => channels.value.find(ch => ch.id === selectedGroupId.value) ?? null)
const activeKey = computed(() => {
  if (justCreatedKeyId.value !== null) {
    const found = existingKeys.value.find(k => k.id === justCreatedKeyId.value && Boolean(k.key))
    if (found) return found
  }
  return existingKeys.value.find(k => Boolean(k.key)) ?? null
})
const createButtonLabel = computed(() => {
  if (creatingKey.value) return '创建中…'
  if (activeKey.value) return '再建一把普通 Key'
  return selectedChannel.value?.recommended ? `一键创建${label.value}聚合 Key` : '一键创建该分组 Key'
})

function maskKey(key: string): string {
  if (!key) return ''
  if (key.length <= 12) return `${key.slice(0, 4)}...`
  return `${key.slice(0, 8)}...${key.slice(-4)}`
}

function buildQuickKeyName(): string {
  const base = selectedChannel.value?.recommended
    ? `${label.value}聚合-AI接入`
    : `${selectedChannel.value?.name || label.value}-AI接入`
  const trimmed = base.slice(0, 36)
  if (!existingKeys.value.some(k => k.name === trimmed)) {
    return trimmed
  }
  const now = new Date()
  const stamp = `${String(now.getMonth() + 1).padStart(2, '0')}${String(now.getDate()).padStart(2, '0')}-${String(now.getHours()).padStart(2, '0')}${String(now.getMinutes()).padStart(2, '0')}`
  return `${trimmed.slice(0, 26)}-${stamp}`
}

async function loadExistingKeys(groupId: number | null) {
  const seq = ++keySeq
  existingKeys.value = []
  if (!groupId) {
    loadingKeys.value = false
    return
  }
  loadingKeys.value = true
  try {
    const res = await keysAPI.list(1, 10, { group_id: groupId, status: 'active' })
    if (seq !== keySeq) return
    existingKeys.value = (res?.items ?? []).filter(item => Boolean(item.key && item.key.trim()))
  } catch {
    if (seq !== keySeq) return
    existingKeys.value = []
  } finally {
    if (seq === keySeq) {
      loadingKeys.value = false
    }
  }
}

async function loadChannels() {
  const seq = ++loadSeq
  loadingChannels.value = true
  createError.value = ''
  try {
    const { data } = await apiClient.get<StudioAgentSettingsResponse>(`/studio-agent/${props.kind}/settings`)
    if (seq !== loadSeq) return
    const list = Array.isArray(data?.channels) ? data.channels : []
    channels.value = list
    if (list.length > 0) {
      const keep = list.find(ch => ch.id === selectedGroupId.value)
      const recommended = list.find(ch => ch.recommended)
      const nextId = keep?.id ?? recommended?.id ?? list[0].id
      const changed = selectedGroupId.value !== nextId
      selectedGroupId.value = nextId
      if (!changed) {
        void loadExistingKeys(nextId)
      }
    } else {
      selectedGroupId.value = null
      existingKeys.value = []
    }
  } catch {
    if (seq !== loadSeq) return
    channels.value = []
    selectedGroupId.value = null
    existingKeys.value = []
  } finally {
    if (seq === loadSeq) {
      loadingChannels.value = false
    }
  }
}

async function createQuickKey() {
  if (!selectedGroupId.value || creatingKey.value) return
  creatingKey.value = true
  createError.value = ''
  keyCopyFallback.value = false
  try {
    const created = await keysAPI.create(buildQuickKeyName(), selectedGroupId.value)
    if (created && created.key) {
      existingKeys.value = [created, ...existingKeys.value.filter(k => k.id !== created.id)]
      justCreatedKeyId.value = created.id
      revealKey.value = false
    } else {
      await loadExistingKeys(selectedGroupId.value)
    }
  } catch (err: unknown) {
    const msg =
      typeof err === 'object' && err !== null && 'message' in err && typeof (err as { message?: unknown }).message === 'string'
        ? (err as { message: string }).message
        : '创建失败，请前往「API 密钥」页面手动创建'
    createError.value = msg
  } finally {
    creatingKey.value = false
  }
}

function setCopiedKeyFeedback(mode: 'env' | 'raw') {
  copiedKeyMode.value = mode
  if (copiedKeyTimer !== undefined) {
    window.clearTimeout(copiedKeyTimer)
  }
  copiedKeyTimer = window.setTimeout(() => {
    copiedKeyMode.value = null
  }, 2000)
}

async function copyEnvLine() {
  if (!activeKey.value?.key) return
  const line = `${envKeyName.value}=${activeKey.value.key}`
  const ok = await copyKeyToClipboard(line, `已复制 ${envKeyName.value} 配置行，请直接粘贴进本地 .env`)
  keyCopyFallback.value = !ok
  if (ok) setCopiedKeyFeedback('env')
}

async function copyRawKey() {
  if (!activeKey.value?.key) return
  const ok = await copyKeyToClipboard(activeKey.value.key, '已复制 API Key 到剪贴板（切勿粘贴到聊天框）')
  keyCopyFallback.value = !ok
  if (ok) setCopiedKeyFeedback('raw')
}

function openDialog() {
  open.value = true
}

function closeDialog() {
  open.value = false
}

watch(open, isOpen => {
  manual.value = false
  createError.value = ''
  keyCopyFallback.value = false
  if (isOpen) {
    void loadChannels()
  } else {
    revealKey.value = false
    copiedKeyMode.value = null
    justCreatedKeyId.value = null
  }
})

watch(selectedGroupId, nextId => {
  if (!open.value) return
  createError.value = ''
  justCreatedKeyId.value = null
  revealKey.value = false
  copiedKeyMode.value = null
  keyCopyFallback.value = false
  void loadExistingKeys(nextId)
})

async function copy() {
  manual.value = !(await copyGuideToClipboard(markdown.value, '已复制指南，可粘贴给你的 AI'))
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

onBeforeUnmount(() => {
  if (copiedKeyTimer !== undefined) {
    window.clearTimeout(copiedKeyTimer)
  }
})

defineExpose({ openDialog, closeDialog })
</script>
