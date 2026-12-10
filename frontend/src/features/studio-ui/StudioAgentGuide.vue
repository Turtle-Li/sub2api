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
      <!-- 模式切换：默认 AI CLI（推荐），兼容 API Key -->
      <div class="studio-guide-tabs" role="tablist" aria-label="AI 接入方式">
        <button
          type="button"
          role="tab"
          data-testid="studio-guide-tab-cli"
          class="studio-guide-tab"
          :class="{ 'is-active': activeTab === 'cli' }"
          :aria-selected="activeTab === 'cli'"
          @click="selectTab('cli')"
        >
          <span>AI CLI</span>
          <span class="studio-guide-tab-badge">推荐</span>
        </button>
        <button
          type="button"
          role="tab"
          data-testid="studio-guide-tab-apikey"
          class="studio-guide-tab"
          :class="{ 'is-active': activeTab === 'apikey' }"
          :aria-selected="activeTab === 'apikey'"
          @click="selectTab('apikey')"
        >
          <span>API Key</span>
        </button>
      </div>

      <!-- Tab 1：极简 AI CLI（一句话交给 AI） -->
      <div v-if="activeTab === 'cli'" class="studio-guide-panel" role="tabpanel">
        <p class="studio-guide-lead">
          复制下面这句话发给 Claude Code、Codex、OpenClaw 或 Cursor，AI 会自己阅读说明并引导你完成浏览器授权，一次打通画布、生图、生视频、AI 配音、AI 配乐（BGM）与声纹克隆，无需手动安装或复制密钥。
        </p>

        <div class="studio-guide-prompt-box">
          <p data-testid="studio-guide-cli-prompt" class="studio-guide-prompt-text">
            {{ cliPrompt }}
          </p>
        </div>

        <div class="studio-guide-actions">
          <button
            type="button"
            data-testid="studio-guide-copy-cli"
            class="studio-guide-cta"
            @click="copyCliPrompt"
          >
            <Icon :name="copiedCli ? 'check' : 'clipboard'" size="sm" aria-hidden="true" />
            <span>{{ copiedCli ? '已复制，去发给 AI 吧' : '复制给 AI' }}</span>
          </button>
          <a
            data-testid="studio-guide-preview-cli-skill"
            :href="cliSkillUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="studio-guide-download studio-guide-doc-link"
          >
            <span>查看文档</span>
            <Icon name="externalLink" size="xs" aria-hidden="true" />
          </a>
        </div>

        <p v-if="cliCopyFallback" role="status" class="studio-guide-warn">
          当前环境无法自动写入剪贴板，请直接选中上方指令手动复制。
        </p>

        <p class="studio-guide-footnote">
          通过 CLI 生成的画布与媒体会直接同步到当前账号工作区，可随时前往<router-link to="/settings/cli" class="studio-guide-inline-link" @click="closeDialog">AI CLI</router-link>管理或撤销已授权设备。
        </p>
      </div>

      <!-- Tab 2：API Key 接入（兼容网页 AI / 工作流平台） -->
      <div v-else class="studio-guide-panel" role="tabpanel">
        <p class="studio-guide-lead">
          适用于网页版 ChatGPT、Coze、Dify 等无本地终端场景。把 Skill 指南发给你的 AI，再按提示提供下方 API Key 即可完成{{ label }}调用。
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

          <div v-if="loadingSettings" class="studio-guide-skeleton" aria-busy="true" aria-label="正在检查 API Key 状态" />

          <div v-else-if="loadError" class="studio-guide-body">
            <p role="alert" class="studio-guide-error">{{ loadError }}</p>
            <button type="button" class="studio-guide-retry" @click="loadSettings">
              重新加载
            </button>
          </div>

          <div v-else-if="targetChannel" class="studio-guide-body">
            <!-- 已有可用 Key（或刚刚自动创建）：直接展示并提供单一「复制 Key」按钮 -->
            <div v-if="activeKey" class="studio-guide-keycard">
              <div class="studio-guide-keycard-meta">
                <div class="studio-guide-keycard-id">
                  <span
                    class="studio-guide-status"
                    :class="justCreated ? 'is-new' : 'is-existing'"
                  >
                    {{ justCreated ? '已自动创建' : '已就绪' }}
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
                  @click="handleKeyAction"
                >
                  <Icon :name="copiedKey ? 'check' : 'clipboard'" size="xs" aria-hidden="true" />
                  <span>{{ copiedKey ? '已复制' : '复制 Key' }}</span>
                </button>
              </div>

              <p v-if="keyCopyFallback" role="status" class="studio-guide-warn">
                {{ justCreated ? 'Key 已自动创建，请点击「复制 Key」复制（或点眼睛图标展开后手动复制）。' : '无法自动写入剪贴板，请点右上角眼睛图标展开后手动复制。' }}
              </p>
            </div>

            <!-- 尚未创建 Key：单一「创建并复制 Key」按钮，点击自动创建绑定专属分组并复制 -->
            <template v-else>
              <p class="studio-guide-desc">
                尚未创建{{ label }} API Key，点击下方按钮将自动创建并复制（一把 Key 即可调用全部{{ label }}模型）。
              </p>
              <button
                type="button"
                class="studio-guide-key-cta"
                :disabled="ensuringKey"
                @click="handleKeyAction"
              >
                <Icon
                  :name="ensuringKey ? 'refresh' : 'key'"
                  size="sm"
                  :class="{ 'studio-guide-spin': ensuringKey }"
                  aria-hidden="true"
                />
                <span>{{ ensuringKey ? '创建并复制中…' : '创建并复制 Key' }}</span>
              </button>
            </template>

            <p v-if="actionError" role="alert" class="studio-guide-error">
              {{ actionError }}
            </p>
          </div>

          <p v-else class="studio-guide-fallback">
            当前账号暂未开通「<strong>{{ label }}</strong>」分组权限，请前往<router-link to="/keys" class="studio-guide-inline-link" @click="closeDialog">API 密钥</router-link>页面查看或联系管理员。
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
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { apiClient } from '@/api/client'
import { useClipboard } from '@/composables/useClipboard'
import { useAppStore } from '@/stores/app'
import type { ApiKey } from '@/types'
import { buildCLIAgentPrompt, getCLISkillUrl } from '@/utils/cliBootstrap'
import { studioGuide, type StudioGuideKind } from './guides'

type GuideTab = 'cli' | 'apikey'

interface StudioAgentChannel {
  id: number
  name: string
  recommended?: boolean
}

interface StudioAgentSettingsResponse {
  channels?: StudioAgentChannel[]
  target_channel?: StudioAgentChannel | null
  plain_key?: ApiKey | null
  guide_markdown?: string
}

interface StudioAgentEnsurePlainKeyResponse {
  channel?: StudioAgentChannel | null
  key?: ApiKey | null
  created?: boolean
}

const props = withDefaults(defineProps<{ kind: StudioGuideKind; hideTrigger?: boolean }>(), {
  hideTrigger: false,
})
const app = useAppStore()
const { copyToClipboard: copyCliToClipboard, copied: copiedCli } = useClipboard()
const { copyToClipboard: copyGuideToClipboard, copied } = useClipboard()
const { copyToClipboard: copyKeyToClipboard } = useClipboard()
const open = ref(false)
const activeTab = ref<GuideTab>('cli')
const manual = ref(false)
const cliCopyFallback = ref(false)

const loadingSettings = ref(false)
const settingsLoaded = ref(false)
const loadError = ref('')
const targetChannel = ref<StudioAgentChannel | null>(null)
const activeKey = ref<ApiKey | null>(null)
const ensuringKey = ref(false)
const actionError = ref('')
const justCreated = ref(false)
const revealKey = ref(false)
const copiedKey = ref(false)
const keyCopyFallback = ref(false)
const customGuideTemplate = ref('')

let copiedKeyTimer: number | undefined
let loadSeq = 0

const label = computed(() => (props.kind === 'image' ? '生图' : '生视频'))
const cliSkillUrl = computed(() => getCLISkillUrl())
const cliPrompt = computed(() => buildCLIAgentPrompt(cliSkillUrl.value, { focus: props.kind }))
const markdown = computed(() =>
  studioGuide(props.kind, app.apiBaseUrl || '', window.location.origin, customGuideTemplate.value),
)

function maskKey(key: string): string {
  if (!key) return ''
  if (key.length <= 12) return `${key.slice(0, 4)}...`
  return `${key.slice(0, 8)}...${key.slice(-4)}`
}

function extractErrorMessage(err: unknown, fallback: string): string {
  if (typeof err === 'object' && err !== null && 'message' in err) {
    const msg = (err as { message?: unknown }).message
    if (typeof msg === 'string' && msg.trim()) {
      return msg.trim()
    }
  }
  return fallback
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

async function loadSettings() {
  const seq = ++loadSeq
  loadingSettings.value = true
  loadError.value = ''
  actionError.value = ''
  keyCopyFallback.value = false
  try {
    const { data } = await apiClient.get<StudioAgentSettingsResponse>(`/studio-agent/${props.kind}/settings`)
    if (seq !== loadSeq) return
    const fallbackRecommended = Array.isArray(data?.channels)
      ? data.channels.find(ch => ch.recommended) ?? null
      : null
    const resolvedTarget = data?.target_channel ?? fallbackRecommended
    targetChannel.value = resolvedTarget
    const existing = data?.plain_key && data.plain_key.key?.trim() ? data.plain_key : null
    activeKey.value = resolvedTarget ? existing : null
    customGuideTemplate.value = typeof data?.guide_markdown === 'string' ? data.guide_markdown : ''
    settingsLoaded.value = true
  } catch (err: unknown) {
    if (seq !== loadSeq) return
    targetChannel.value = null
    activeKey.value = null
    customGuideTemplate.value = ''
    settingsLoaded.value = false
    loadError.value = extractErrorMessage(err, '加载失败，请稍后重试')
  } finally {
    if (seq === loadSeq) {
      loadingSettings.value = false
    }
  }
}

async function handleKeyAction() {
  if (ensuringKey.value) return
  actionError.value = ''
  keyCopyFallback.value = false

  // Already have a usable key: copy synchronously within the click gesture.
  if (activeKey.value?.key) {
    const ok = await copyKeyToClipboard(activeKey.value.key, '已复制 API Key')
    keyCopyFallback.value = !ok
    if (ok) setCopiedKeyFeedback()
    return
  }

  if (!targetChannel.value) return
  ensuringKey.value = true
  try {
    const { data } = await apiClient.post<StudioAgentEnsurePlainKeyResponse>(`/studio-agent/${props.kind}/plain-key`, {})
    const ensured = data?.key && data.key.key?.trim() ? data.key : null
    if (!ensured) {
      actionError.value = '未能获取 API Key，请前往「API 密钥」页面查看'
      return
    }
    activeKey.value = ensured
    justCreated.value = Boolean(data?.created)
    revealKey.value = false
    const toastMsg = justCreated.value ? '已自动创建并复制 API Key' : '已复制 API Key'
    const ok = await copyKeyToClipboard(ensured.key, toastMsg)
    keyCopyFallback.value = !ok
    if (ok) setCopiedKeyFeedback()
  } catch (err: unknown) {
    actionError.value = extractErrorMessage(err, '创建失败，请前往「API 密钥」页面查看')
  } finally {
    ensuringKey.value = false
  }
}

function selectTab(tab: GuideTab) {
  activeTab.value = tab
  if (tab === 'apikey' && open.value && !settingsLoaded.value && !loadingSettings.value) {
    void loadSettings()
  }
}

function openDialog() {
  open.value = true
}

function closeDialog() {
  open.value = false
}

watch(open, isOpen => {
  manual.value = false
  cliCopyFallback.value = false
  actionError.value = ''
  loadError.value = ''
  keyCopyFallback.value = false
  if (isOpen) {
    activeTab.value = 'cli'
    settingsLoaded.value = false
    justCreated.value = false
  } else {
    revealKey.value = false
    copiedKey.value = false
    justCreated.value = false
  }
})

async function copyCliPrompt() {
  cliCopyFallback.value = !(await copyCliToClipboard(cliPrompt.value, '已复制，直接发给你的 AI 即可'))
}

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
  gap: 16px;
}

.studio-guide-tabs {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 6px;
  padding: 4px;
  border-radius: 12px;
  border: 1px solid var(--lg-border);
  background: var(--lg-field);
}

.studio-guide-tab {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  height: 36px;
  padding: 0 12px;
  border: 0;
  border-radius: 9px;
  background: transparent;
  color: var(--lg-muted);
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease, box-shadow 0.15s ease;
}

.studio-guide-tab:hover:not(.is-active) {
  color: var(--lg-ink);
}

.studio-guide-tab.is-active {
  background: var(--lg-surface-strong);
  color: var(--lg-ink);
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.06);
}

.studio-guide-tab:focus-visible {
  outline: 2px solid var(--lg-accent);
  outline-offset: 2px;
}

.studio-guide-tab-badge {
  display: inline-flex;
  align-items: center;
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--lg-accent-soft);
  color: var(--lg-accent);
  font-size: 10.5px;
  font-weight: 650;
}

.studio-guide-panel {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.studio-guide-prompt-box {
  padding: 14px 16px;
  border-radius: 12px;
  border: 1px solid var(--lg-border);
  background: var(--lg-field);
}

.studio-guide-prompt-text {
  margin: 0;
  font-size: 13px;
  line-height: 1.65;
  color: var(--lg-ink);
  word-break: break-word;
  user-select: all;
}

.studio-guide-doc-link {
  text-decoration: none;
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

.studio-guide-key-cta {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  width: 100%;
  height: 40px;
  padding: 0 16px;
  border: 1px solid var(--lg-accent-border);
  border-radius: 11px;
  background: var(--lg-accent-soft);
  color: var(--lg-accent);
  font-size: 13.5px;
  font-weight: 650;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease, color 0.15s ease, opacity 0.15s ease;
}

.studio-guide-key-cta:hover:not(:disabled) {
  border-color: transparent;
  background: var(--lg-accent);
  color: var(--lg-on-accent);
}

.studio-guide-key-cta:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.studio-guide-retry {
  align-self: flex-start;
  height: 32px;
  padding: 0 12px;
  border: 1px solid var(--lg-border-strong);
  border-radius: 8px;
  background: var(--lg-surface-strong);
  color: var(--lg-ink-2);
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  transition: border-color 0.15s ease, color 0.15s ease, background-color 0.15s ease;
}

.studio-guide-retry:hover {
  border-color: var(--lg-accent-border);
  color: var(--lg-accent);
  background: var(--lg-accent-soft);
}

.studio-guide-skeleton {
  height: 54px;
  border-radius: 12px;
  background: var(--lg-hover);
  animation: studio-guide-pulse 1.4s ease-in-out infinite;
}

@keyframes studio-guide-pulse {
  0%, 100% { opacity: 0.55; }
  50% { opacity: 0.95; }
}

@keyframes studio-guide-spin {
  to { transform: rotate(360deg); }
}

.studio-guide-spin {
  animation: studio-guide-spin 0.9s linear infinite;
}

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
.studio-guide-key-cta:focus-visible,
.studio-guide-retry:focus-visible,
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
  .studio-guide-actions {
    flex-direction: column;
    align-items: stretch;
  }
}

@media (prefers-reduced-motion: reduce) {
  .studio-guide-skeleton,
  .studio-guide-spin,
  .studio-guide-cta,
  .studio-guide-download,
  .studio-guide-key-cta,
  .studio-guide-retry,
  .studio-guide-copy-key {
    animation: none !important;
    transition: none !important;
  }
}
</style>
