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
    :title="`${label} AI 接入`"
    width="normal"
    mobile-sheet
    @close="closeDialog"
  >
    <div class="studio-guide">
      <p class="studio-guide-lead">
        把 Skill 指南发给你的 AI（Claude、ChatGPT、Cursor 等），AI 阅读后会自动引导你提供 API Key 并完成{{ label }}调用。
      </p>

      <!-- 第 1 步：准备 API Key -->
      <section class="studio-guide-section">
        <div class="studio-guide-head">
          <div class="studio-guide-head-title">
            <span class="studio-guide-step" aria-hidden="true">1</span>
            <h4>准备 API Key</h4>
          </div>
          <router-link to="/keys" class="studio-guide-link" @click="closeDialog">
            <span>密钥管理</span>
            <Icon name="externalLink" size="xs" aria-hidden="true" />
          </router-link>
        </div>

        <div v-if="loadingChannels" class="studio-guide-skeleton" aria-busy="true" aria-label="正在加载可用分组" />

        <div v-else-if="channels.length > 0" class="studio-guide-body">
          <div class="studio-guide-controls">
            <LiquidSelect
              v-model="selectedGroupValue"
              :options="channelOptions"
              :ariaLabel="`选择${label}分组`"
              prefix="分组"
              :min-menu-width="240"
              wrapper-class="studio-guide-select"
            />
            <button
              type="button"
              class="studio-guide-create-btn"
              :class="activeKey ? 'is-subtle' : 'is-accent'"
              :disabled="creatingKey || !selectedGroupId"
              @click="createQuickKey"
            >
              <Icon name="plus" size="xs" aria-hidden="true" />
              <span>{{ createButtonLabel }}</span>
            </button>
          </div>

          <p v-if="selectedChannel?.recommended" class="studio-guide-hint">
            已选全平台聚合分组，一把 Key 即可调用全部{{ label }}模型。
          </p>

          <p v-if="createError" role="alert" class="studio-guide-error">
            {{ createError }}
          </p>

          <!-- 刚创建或当前分组已有可用 Key -->
          <div v-if="activeKey" class="studio-guide-keycard">
            <div class="studio-guide-keycard-meta">
              <div class="studio-guide-keycard-id">
                <span
                  class="studio-guide-status"
                  :class="justCreatedKeyId === activeKey.id ? 'is-new' : 'is-existing'"
                >
                  {{ justCreatedKeyId === activeKey.id ? '已创建' : '当前分组已有 Key' }}
                </span>
                <span class="studio-guide-keycard-name">{{ activeKey.name }}</span>
              </div>
              <button
                type="button"
                class="studio-guide-icon-btn"
                :title="revealKey ? '隐藏密钥' : '显示密钥'"
                :aria-label="revealKey ? '隐藏密钥' : '显示密钥'"
                @click="revealKey = !revealKey"
              >
                <Icon :name="revealKey ? 'eyeOff' : 'eye'" size="xs" aria-hidden="true" />
              </button>
            </div>

            <div class="studio-guide-keycard-row">
              <code class="studio-guide-keyvalue">{{ revealKey ? activeKey.key : maskKey(activeKey.key) }}</code>
              <button
                type="button"
                class="studio-guide-copy-key"
                :class="{ 'is-copied': copiedKey }"
                @click="copyRawKey"
              >
                <Icon :name="copiedKey ? 'check' : 'clipboard'" size="xs" aria-hidden="true" />
                <span>{{ copiedKey ? '已复制' : '复制 Key' }}</span>
              </button>
            </div>

            <p v-if="keyCopyFallback" class="studio-guide-warn">
              无法自动写入剪贴板，请点右上角眼睛图标展开后手动复制。
            </p>
          </div>

          <p v-else-if="loadingKeys" class="studio-guide-hint">
            正在检查当前分组是否已有可用 Key…
          </p>
        </div>

        <p v-else class="studio-guide-fallback">
          前往<router-link to="/keys" class="studio-guide-inline-link" @click="closeDialog">API 密钥</router-link>页面创建一把绑定「<strong>{{ label }}</strong>」分组的 API Key，按 AI 提示提供即可。
        </p>
      </section>

      <!-- 第 2 步：发送 Skill 给 AI -->
      <section class="studio-guide-section">
        <div class="studio-guide-head">
          <div class="studio-guide-head-title">
            <span class="studio-guide-step" aria-hidden="true">2</span>
            <h4>发送 Skill 给 AI</h4>
          </div>
        </div>

        <p class="studio-guide-desc">
          内含完整接口说明与全部可用模型（不含你的密钥）。复制后直接发给 AI，再按提示提供上方 Key 即可开始使用。
        </p>

        <div class="studio-guide-actions">
          <button type="button" class="studio-guide-cta" @click="copySkill">
            <Icon :name="copied ? 'check' : 'clipboard'" size="sm" aria-hidden="true" />
            <span>{{ copied ? '已复制 Skill，去发给 AI 吧' : '复制 Skill 指南' }}</span>
          </button>
          <button type="button" class="studio-guide-download" @click="downloadSkill">
            <Icon name="download" size="sm" aria-hidden="true" />
            <span>下载 .md</span>
          </button>
        </div>

        <p v-if="manual" role="status" class="studio-guide-warn">
          当前环境无法自动写入剪贴板，请点击右侧「下载 .md」发给你的 AI。
        </p>
      </section>

      <p class="studio-guide-footnote">
        通过 API 生成的作品独立交付，默认不进入网页工作台列表，也不占用个人云盘空间。
      </p>
    </div>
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
import LiquidSelect, { type LiquidSelectOption } from './LiquidSelect.vue'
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
  hideTrigger: false,
})
const app = useAppStore()
const { copyToClipboard: copyGuideToClipboard, copied } = useClipboard()
const { copyToClipboard: copyKeyToClipboard } = useClipboard()
const open = ref(false)
const manual = ref(false)

const loadingChannels = ref(false)
const channels = ref<StudioAgentChannel[]>([])
const selectedGroupId = ref<number | null>(null)
const loadingKeys = ref(false)
const existingKeys = ref<ApiKey[]>([])
const creatingKey = ref(false)
const createError = ref('')
const justCreatedKeyId = ref<number | null>(null)
const revealKey = ref(false)
const copiedKey = ref(false)
const keyCopyFallback = ref(false)

let copiedKeyTimer: number | undefined
let loadSeq = 0
let keySeq = 0

const label = computed(() => (props.kind === 'image' ? '生图' : '生视频'))
const markdown = computed(() => studioGuide(props.kind, app.apiBaseUrl || '', window.location.origin))
const selectedChannel = computed(() => channels.value.find(ch => ch.id === selectedGroupId.value) ?? null)
const channelOptions = computed<LiquidSelectOption[]>(() =>
  channels.value.map(ch => ({
    value: String(ch.id),
    label: ch.name,
    meta: ch.recommended ? '推荐 · 全平台' : undefined,
  })),
)
const selectedGroupValue = computed({
  get: () => (selectedGroupId.value !== null ? String(selectedGroupId.value) : ''),
  set: (value: string) => {
    const parsed = Number(value)
    if (Number.isFinite(parsed) && parsed > 0) {
      selectedGroupId.value = parsed
    }
  },
})
const activeKey = computed(() => {
  if (justCreatedKeyId.value !== null) {
    const found = existingKeys.value.find(k => k.id === justCreatedKeyId.value && Boolean(k.key))
    if (found) return found
  }
  return existingKeys.value.find(k => Boolean(k.key)) ?? null
})
const createButtonLabel = computed(() => {
  if (creatingKey.value) return '创建中…'
  if (activeKey.value) return '再建一把'
  return '一键创建 Key'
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

function setCopiedKeyFeedback() {
  copiedKey.value = true
  if (copiedKeyTimer !== undefined) {
    window.clearTimeout(copiedKeyTimer)
  }
  copiedKeyTimer = window.setTimeout(() => {
    copiedKey.value = false
  }, 2000)
}

async function copyRawKey() {
  if (!activeKey.value?.key) return
  const ok = await copyKeyToClipboard(activeKey.value.key, '已复制 API Key')
  keyCopyFallback.value = !ok
  if (ok) setCopiedKeyFeedback()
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
    copiedKey.value = false
    justCreatedKeyId.value = null
  }
})

watch(selectedGroupId, nextId => {
  if (!open.value) return
  createError.value = ''
  justCreatedKeyId.value = null
  revealKey.value = false
  copiedKey.value = false
  keyCopyFallback.value = false
  void loadExistingKeys(nextId)
})

async function copySkill() {
  manual.value = !(await copyGuideToClipboard(markdown.value, '已复制 Skill 指南，直接发给你的 AI 即可'))
}

function downloadSkill() {
  const url = URL.createObjectURL(new Blob([markdown.value], { type: 'text/markdown;charset=utf-8' }))
  const a = document.createElement('a')
  a.href = url
  a.download = `turtle-${props.kind}-skill.md`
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

<style scoped>
.studio-guide {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.studio-guide-lead {
  margin: 0;
  font-size: 13px;
  line-height: 1.6;
  color: var(--lg-ink-2);
}

.studio-guide-section {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding-top: 16px;
  border-top: 1px solid var(--lg-border);
}

.studio-guide-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.studio-guide-head-title {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.studio-guide-head-title h4 {
  margin: 0;
  font-size: 14px;
  font-weight: 650;
  letter-spacing: -0.01em;
  color: var(--lg-ink);
}

.studio-guide-step {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  border-radius: 999px;
  background: var(--lg-accent-soft);
  color: var(--lg-accent);
  font-size: 11px;
  font-weight: 700;
  flex-shrink: 0;
}

.studio-guide-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  font-weight: 500;
  color: var(--lg-muted);
  text-decoration: none;
  transition: color 0.15s ease;
}

.studio-guide-link:hover {
  color: var(--lg-accent);
}

.studio-guide-body {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.studio-guide-controls {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 8px;
  align-items: center;
}

.studio-guide-select {
  min-width: 0;
}

.studio-guide-create-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  height: 38px;
  padding: 0 14px;
  border-radius: 10px;
  font-size: 13px;
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease, color 0.15s ease, opacity 0.15s ease;
}

.studio-guide-create-btn.is-accent {
  border: 1px solid transparent;
  background: var(--lg-accent);
  color: var(--lg-on-accent);
}

.studio-guide-create-btn.is-accent:hover:not(:disabled) {
  background: var(--lg-accent-hover);
}

.studio-guide-create-btn.is-subtle {
  border: 1px solid var(--lg-border-strong);
  background: var(--lg-surface-strong);
  color: var(--lg-ink-2);
}

.studio-guide-create-btn.is-subtle:hover:not(:disabled) {
  border-color: var(--lg-accent-border);
  color: var(--lg-accent);
  background: var(--lg-accent-soft);
}

.studio-guide-create-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.studio-guide-skeleton {
  height: 38px;
  border-radius: 10px;
  background: var(--lg-hover);
  animation: studio-guide-pulse 1.4s ease-in-out infinite;
}

@keyframes studio-guide-pulse {
  0%, 100% { opacity: 0.55; }
  50% { opacity: 0.95; }
}

.studio-guide-hint,
.studio-guide-desc,
.studio-guide-fallback {
  margin: 0;
  font-size: 12.5px;
  line-height: 1.55;
  color: var(--lg-muted);
}

.studio-guide-inline-link {
  margin: 0 2px;
  font-weight: 600;
  color: var(--lg-accent);
  text-decoration: underline;
  text-underline-offset: 2px;
}

.studio-guide-error {
  margin: 0;
  padding: 8px 12px;
  border-radius: 10px;
  border: 1px solid var(--lg-danger-border);
  background: var(--lg-danger-soft);
  color: var(--lg-danger);
  font-size: 12.5px;
  line-height: 1.45;
}

.studio-guide-warn {
  margin: 0;
  font-size: 12px;
  line-height: 1.45;
  color: var(--lg-warn);
}

.studio-guide-keycard {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px 14px;
  border-radius: 12px;
  border: 1px solid var(--lg-border);
  background: var(--lg-field);
}

.studio-guide-keycard-meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.studio-guide-keycard-id {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.studio-guide-status {
  display: inline-flex;
  align-items: center;
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  flex-shrink: 0;
}

.studio-guide-status.is-new {
  background: var(--lg-accent-soft);
  color: var(--lg-accent);
}

.studio-guide-status.is-existing {
  background: var(--lg-hover);
  color: var(--lg-ink-2);
}

.studio-guide-keycard-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--lg-ink);
}

.studio-guide-icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  border: 0;
  border-radius: 7px;
  background: transparent;
  color: var(--lg-muted);
  cursor: pointer;
  flex-shrink: 0;
  transition: background-color 0.14s ease, color 0.14s ease;
}

.studio-guide-icon-btn:hover {
  background: var(--lg-hover);
  color: var(--lg-ink);
}

.studio-guide-keycard-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.studio-guide-keyvalue {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12.5px;
  color: var(--lg-ink-2);
  user-select: all;
}

.studio-guide-copy-key {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 30px;
  padding: 0 11px;
  border: 1px solid var(--lg-border-strong);
  border-radius: 8px;
  background: var(--lg-surface-strong);
  color: var(--lg-ink);
  font-size: 12px;
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
  flex-shrink: 0;
  transition: border-color 0.14s ease, background-color 0.14s ease, color 0.14s ease;
}

.studio-guide-copy-key:hover {
  border-color: var(--lg-accent-border);
  color: var(--lg-accent);
  background: var(--lg-accent-soft);
}

.studio-guide-copy-key.is-copied {
  border-color: var(--lg-accent-border);
  background: var(--lg-accent-soft);
  color: var(--lg-accent);
}

.studio-guide-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 2px;
}

.studio-guide-cta {
  flex: 1 1 auto;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  height: 42px;
  padding: 0 18px;
  border: 0;
  border-radius: 12px;
  background: var(--lg-cta-bg);
  color: var(--lg-on-accent);
  font-size: 14px;
  font-weight: 650;
  letter-spacing: -0.01em;
  cursor: pointer;
  box-shadow: var(--lg-cta-shadow);
  transition: background 0.16s ease, transform 0.12s var(--lg-ease), box-shadow 0.16s ease;
}

.studio-guide-cta:hover {
  background: var(--lg-cta-hover);
  transform: translateY(-1px);
}

.studio-guide-cta:active {
  transform: translateY(0);
}

.studio-guide-download {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  height: 42px;
  padding: 0 14px;
  border: 1px solid var(--lg-border-strong);
  border-radius: 12px;
  background: var(--lg-surface-strong);
  color: var(--lg-ink-2);
  font-size: 13px;
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
  flex-shrink: 0;
  transition: border-color 0.15s ease, background-color 0.15s ease, color 0.15s ease;
}

.studio-guide-download:hover {
  border-color: var(--lg-accent-border);
  background: var(--lg-accent-soft);
  color: var(--lg-accent);
}

.studio-guide-cta:focus-visible,
.studio-guide-download:focus-visible,
.studio-guide-create-btn:focus-visible,
.studio-guide-copy-key:focus-visible,
.studio-guide-icon-btn:focus-visible {
  outline: 2px solid var(--lg-accent);
  outline-offset: 2px;
}

.studio-guide-footnote {
  margin: 0;
  padding-top: 12px;
  border-top: 1px solid var(--lg-border);
  font-size: 11.5px;
  line-height: 1.5;
  color: var(--lg-muted);
}

@media (max-width: 520px) {
  .studio-guide-controls {
    grid-template-columns: minmax(0, 1fr);
  }

  .studio-guide-actions {
    flex-direction: column;
    align-items: stretch;
  }
}

@media (prefers-reduced-motion: reduce) {
  .studio-guide-skeleton,
  .studio-guide-cta,
  .studio-guide-download,
  .studio-guide-create-btn,
  .studio-guide-copy-key {
    animation: none !important;
    transition: none !important;
  }
}
</style>
