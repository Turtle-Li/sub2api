<template>
  <AppLayout>
    <div class="cli-page mx-auto max-w-4xl space-y-6 pb-8">
      <!-- Primary Handoff Workspace Panel -->
      <section class="cli-surface cli-hero" aria-labelledby="cli-handoff-title">
        <div class="cli-hero-head">
          <div class="cli-hero-copy">
            <h1 id="cli-handoff-title" class="cli-hero-title">
              {{ t('cli.handoffTitle') }}
            </h1>
            <p class="cli-hero-desc">
              {{ t('cli.handoffDescription') }}
            </p>
          </div>
          <a
            data-testid="preview-cli-skill"
            :href="skillUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="cli-doc-link"
          >
            <span>{{ t('cli.previewSkill') }}</span>
            <Icon name="externalLink" size="xs" aria-hidden="true" />
          </a>
        </div>

        <!-- Prompt Console Box -->
        <div class="cli-console">
          <div class="cli-console-bar">
            <div class="cli-console-meta">
              <span class="cli-console-icon" aria-hidden="true">
                <Icon name="terminal" size="xs" />
              </span>
              <span class="cli-console-label">{{ t('cli.promptBarLabel') }}</span>
              <span class="cli-console-divider" aria-hidden="true" />
              <span class="cli-console-agents">{{ t('cli.supportedAgents') }}</span>
            </div>
            <button
              data-testid="copy-cli-handoff"
              type="button"
              class="cli-copy-btn"
              :class="{ 'is-copied': copied }"
              @click="handleCopyPrompt"
            >
              <Icon :name="copied ? 'check' : 'clipboard'" size="xs" aria-hidden="true" />
              <span>{{ copied ? t('cli.copiedForAI') : t('cli.copyForAI') }}</span>
            </button>
          </div>

          <div class="cli-console-body">
            <p data-testid="cli-handoff-prompt" class="cli-prompt-text select-all">
              {{ handoffPrompt }}
            </p>
          </div>
        </div>

        <p v-if="copyFallback" role="status" class="cli-copy-fallback">
          {{ t('cli.copyFallback') }}
        </p>

        <!-- Capability Strip & Security Note -->
        <div class="cli-hero-footer">
          <ul class="cli-cap-strip" aria-label="Capabilities">
            <li v-for="cap in capabilities" :key="cap.key" class="cli-cap-item">
              <svg class="cli-cap-svg" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <path
                  :d="cap.path"
                  stroke="currentColor"
                  stroke-width="1.5"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                />
              </svg>
              <span>{{ t(cap.labelKey) }}</span>
            </li>
          </ul>
          <p class="cli-security-note">
            <svg class="h-3.5 w-3.5 shrink-0" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <path
                d="M8 1.75L13.25 3.75V7.6C13.25 10.95 11.02 13.5 8 14.5C4.98 13.5 2.75 10.95 2.75 7.6V3.75L8 1.75Z"
                stroke="currentColor"
                stroke-width="1.4"
                stroke-linejoin="round"
              />
              <path
                d="M5.75 8.1L7.3 9.65L10.4 6.55"
                stroke="currentColor"
                stroke-width="1.4"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
            <span>{{ t('cli.noKeyNote') }}</span>
          </p>
        </div>
      </section>

      <!-- Authorized Devices Section -->
      <section class="cli-surface cli-devices" aria-labelledby="cli-grants-title">
        <div class="cli-devices-head">
          <div class="min-w-0">
            <div class="cli-devices-title-row">
              <h2 id="cli-grants-title" class="cli-section-title">
                {{ t('cli.grantsTitle') }}
              </h2>
              <span v-if="!loading && activeGrants.length > 0" class="cli-count-pill">
                <span class="cli-status-dot is-active" aria-hidden="true" />
                <span>{{ t('cli.activeDeviceCount', { count: activeGrants.length }) }}</span>
              </span>
            </div>
            <p class="cli-section-desc">
              {{ t('cli.grantsDescription') }}
            </p>
          </div>
          <button
            data-testid="refresh-cli-grants"
            type="button"
            class="cli-refresh-btn"
            :disabled="loading || revoking"
            @click="loadGrants"
          >
            <svg
              class="h-3.5 w-3.5"
              :class="{ 'animate-spin': loading }"
              viewBox="0 0 16 16"
              fill="none"
              aria-hidden="true"
            >
              <path
                d="M13.25 8A5.25 5.25 0 1 1 11.71 4.29M13.25 2.75v2.75H10.5"
                stroke="currentColor"
                stroke-width="1.5"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
            <span>{{ t('common.refresh') }}</span>
          </button>
        </div>

        <div class="cli-devices-body" :aria-busy="loading">
          <div v-if="loadError" role="alert" class="cli-error-banner">
            <svg class="h-4 w-4 shrink-0" viewBox="0 0 20 20" fill="none" aria-hidden="true">
              <path
                d="M10 6.5V10.5M10 13.5H10.01M18 10A8 8 0 1 1 2 10a8 8 0 0 1 16 0Z"
                stroke="currentColor"
                stroke-width="1.6"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
            <span>{{ loadError }}</span>
          </div>

          <!-- Skeleton Loading State -->
          <div v-else-if="loading" role="status" class="cli-skeleton-list" :aria-label="t('cli.loading')">
            <div v-for="idx in 2" :key="idx" class="cli-skeleton-row">
              <div class="cli-skeleton-avatar" />
              <div class="min-w-0 flex-1 space-y-2">
                <div class="cli-skeleton-bar w-40" />
                <div class="cli-skeleton-bar w-64 opacity-70" />
              </div>
              <div class="cli-skeleton-action" />
            </div>
          </div>

          <!-- Empty State -->
          <div v-else-if="grants.length === 0" class="cli-empty-state">
            <div class="cli-empty-icon" aria-hidden="true">
              <Icon name="terminal" size="md" />
            </div>
            <p class="cli-empty-title">{{ t('cli.empty') }}</p>
            <p class="cli-empty-hint">{{ t('cli.emptyHint') }}</p>
          </div>

          <!-- Device Lists -->
          <template v-else>
            <ul v-if="primaryGrants.length > 0" class="cli-grant-list">
              <li
                v-for="grant in primaryGrants"
                :key="grant.id"
                class="cli-grant-row"
                :class="{ 'is-inactive': !isActive(grant) }"
                :data-grant-id="grant.id"
              >
                <div class="cli-grant-main">
                  <div class="cli-device-avatar" :class="{ 'is-active': isActive(grant) }" aria-hidden="true">
                    <svg class="h-4 w-4" viewBox="0 0 20 20" fill="none">
                      <rect x="2.75" y="4" width="14.5" height="10" rx="2" stroke="currentColor" stroke-width="1.5" />
                      <path d="M6.5 16.5H13.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                    </svg>
                  </div>
                  <div class="min-w-0 flex-1">
                    <div class="cli-grant-headline">
                      <span class="cli-grant-name">
                        {{ grant.device_name || grant.client_name }}
                      </span>
                      <span class="cli-status-badge" :class="statusClass(grant)">
                        <span class="cli-status-dot" :class="statusClass(grant)" aria-hidden="true" />
                        <span>{{ grantStatus(grant) }}</span>
                      </span>
                    </div>
                    <div class="cli-grant-meta">
                      <span>
                        {{ grant.last_used_at ? t('cli.lastUsedAt', { date: formatDate(grant.last_used_at) }) : t('cli.neverUsed') }}
                      </span>
                      <span class="cli-meta-sep" aria-hidden="true">·</span>
                      <span>{{ t('cli.createdAt', { date: formatDate(grant.created_at) }) }}</span>
                      <span class="cli-meta-sep" aria-hidden="true">·</span>
                      <span>{{ t('cli.expiresAt', { date: formatDate(grant.expires_at) }) }}</span>
                    </div>
                  </div>
                </div>

                <button
                  v-if="!grant.revoked_at"
                  type="button"
                  class="cli-revoke-btn"
                  :aria-label="`${t('cli.revoke')} ${grant.device_name || grant.client_name}`"
                  @click="revokeTarget = grant"
                >
                  {{ t('cli.revoke') }}
                </button>
              </li>
            </ul>

            <details v-if="collapsedHistoryGrants.length > 0" class="cli-history-details" data-testid="cli-history-grants">
              <summary class="cli-history-summary">
                <span>{{ t('cli.historyDevicesSummary', { count: collapsedHistoryGrants.length }) }}</span>
                <svg class="cli-history-chevron h-3.5 w-3.5" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                  <path
                    d="M4.5 6.25L8 9.75L11.5 6.25"
                    stroke="currentColor"
                    stroke-width="1.5"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                  />
                </svg>
              </summary>
              <ul class="cli-grant-list is-history">
                <li
                  v-for="grant in collapsedHistoryGrants"
                  :key="grant.id"
                  class="cli-grant-row is-inactive"
                  :data-grant-id="grant.id"
                >
                  <div class="cli-grant-main">
                    <div class="cli-device-avatar" aria-hidden="true">
                      <svg class="h-4 w-4" viewBox="0 0 20 20" fill="none">
                        <rect x="2.75" y="4" width="14.5" height="10" rx="2" stroke="currentColor" stroke-width="1.5" />
                        <path d="M6.5 16.5H13.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                      </svg>
                    </div>
                    <div class="min-w-0 flex-1">
                      <div class="cli-grant-headline">
                        <span class="cli-grant-name">
                          {{ grant.device_name || grant.client_name }}
                        </span>
                        <span class="cli-status-badge" :class="statusClass(grant)">
                          <span class="cli-status-dot" :class="statusClass(grant)" aria-hidden="true" />
                          <span>{{ grantStatus(grant) }}</span>
                        </span>
                      </div>
                      <div class="cli-grant-meta">
                        <span>
                          {{ grant.last_used_at ? t('cli.lastUsedAt', { date: formatDate(grant.last_used_at) }) : t('cli.neverUsed') }}
                        </span>
                        <span class="cli-meta-sep" aria-hidden="true">·</span>
                        <span>{{ t('cli.createdAt', { date: formatDate(grant.created_at) }) }}</span>
                        <span class="cli-meta-sep" aria-hidden="true">·</span>
                        <span>{{ t('cli.expiresAt', { date: formatDate(grant.expires_at) }) }}</span>
                      </div>
                    </div>
                  </div>
                </li>
              </ul>
            </details>
          </template>
        </div>
      </section>
    </div>

    <BaseDialog
      :show="!!revokeTarget"
      :title="t('cli.revokeTitle')"
      width="narrow"
      :close-on-escape="!revoking"
      :show-close-button="!revoking"
      @close="closeRevoke"
    >
      <p class="text-sm leading-relaxed text-gray-600 dark:text-gray-300">
        {{ t('cli.revokeConfirm', { name: revokeTarget?.device_name || revokeTarget?.client_name || '' }) }}
      </p>
      <p v-if="revokeError" role="alert" class="mt-3 text-sm text-red-600 dark:text-red-400">{{ revokeError }}</p>
      <template #footer>
        <div class="flex justify-end gap-3">
          <button type="button" class="btn btn-secondary" :disabled="revoking" @click="closeRevoke">
            {{ t('common.cancel') }}
          </button>
          <button
            data-testid="confirm-revoke"
            type="button"
            class="btn btn-danger"
            :disabled="revoking || loading"
            @click="revokeGrant"
          >
            {{ revoking ? t('common.processing') : t('cli.revoke') }}
          </button>
        </div>
      </template>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { cliAPI, type CLIGrant } from '@/api/cli'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { Icon } from '@/components/icons'
import AppLayout from '@/components/layout/AppLayout.vue'
import { useClipboard } from '@/composables/useClipboard'
import { useAppStore } from '@/stores/app'
import { buildCLIAgentPrompt, getCLISkillUrl } from '@/utils/cliBootstrap'
import { formatDate } from '@/utils/format'

const { t, locale } = useI18n()
const appStore = useAppStore()
const { copyToClipboard, copied } = useClipboard()

const grants = ref<CLIGrant[]>([])
const loading = ref(false)
const loadError = ref('')
const revokeTarget = ref<CLIGrant | null>(null)
const revoking = ref(false)
const revokeError = ref('')
const copyFallback = ref(false)
let unmounted = false

const capabilities = [
  { key: 'canvas', labelKey: 'cli.capTagCanvas', path: 'M2.5 3.5h4.5v4.5H2.5zM9 3.5h4.5v4.5H9zM2.5 10h4.5v2.5H2.5zM9 10h4.5v2.5H9z' },
  { key: 'image', labelKey: 'cli.capTagImage', path: 'M2.5 3.75A1.25 1.25 0 0 1 3.75 2.5h8.5A1.25 1.25 0 0 1 13.5 3.75v8.5a1.25 1.25 0 0 1-1.25 1.25h-8.5A1.25 1.25 0 0 1 2.5 12.25v-8.5ZM3 11.5l3-3 2 2 2.5-2.5 2.5 2.5' },
  { key: 'video', labelKey: 'cli.capTagVideo', path: 'M2.5 4.25A1.25 1.25 0 0 1 3.75 3h6.5a1.25 1.25 0 0 1 1.25 1.25v7.5A1.25 1.25 0 0 1 10.25 13h-6.5A1.25 1.25 0 0 1 2.5 11.75v-7.5ZM11.5 6.75l2.5-1.5v5.5l-2.5-1.5' },
  { key: 'tts', labelKey: 'cli.capTagTts', path: 'M8 2.5a2.25 2.25 0 0 1 2.25 2.25v3a2.25 2.25 0 1 1-4.5 0v-3A2.25 2.25 0 0 1 8 2.5ZM4 7.75a4 4 0 0 0 8 0M8 11.75V14' },
  { key: 'bgm', labelKey: 'cli.capTagBgm', path: 'M6.5 12V4.5l6.5-1.5v7.5M6.5 12a1.75 1.75 0 1 1-3.5 0 1.75 1.75 0 0 1 3.5 0ZM13 10.5a1.75 1.75 0 1 1-3.5 0 1.75 1.75 0 0 1 3.5 0Z' },
  { key: 'voice', labelKey: 'cli.capTagVoice', path: 'M2.5 8h1.5M5.5 5v6M8 3.25v9.5M10.5 5v6M12 8h1.5' }
] as const

const skillUrl = computed(() => getCLISkillUrl())
const handoffPrompt = computed(() =>
  buildCLIAgentPrompt(skillUrl.value, { locale: locale.value, focus: 'all' })
)

const activeGrants = computed(() => grants.value.filter(grant => isActive(grant)))
const inactiveGrants = computed(() => grants.value.filter(grant => !isActive(grant)))

// Show active devices prominently; collapse inactive history when active devices exist.
const primaryGrants = computed(() =>
  activeGrants.value.length > 0 ? activeGrants.value : inactiveGrants.value
)
const collapsedHistoryGrants = computed(() =>
  activeGrants.value.length > 0 ? inactiveGrants.value : []
)

async function handleCopyPrompt(): Promise<void> {
  const ok = await copyToClipboard(handoffPrompt.value, t('cli.copiedForAI'))
  copyFallback.value = !ok
}

function errorMessage(error: unknown, fallback: string): string {
  const message = (error as { message?: unknown } | null)?.message
  return typeof message === 'string' && message ? message : fallback
}

function isActive(grant: CLIGrant): boolean {
  return !grant.revoked_at && !grant.invalidated && new Date(grant.expires_at).getTime() > Date.now()
}

function grantStatus(grant: CLIGrant): string {
  if (grant.revoked_at) return t('cli.revoked')
  if (grant.invalidated) return t('cli.invalidated')
  return isActive(grant) ? t('cli.active') : t('cli.expired')
}

function statusClass(grant: CLIGrant): string {
  if (isActive(grant)) return 'is-active'
  if (grant.invalidated) return 'is-warning'
  return 'is-muted'
}

async function loadGrants(): Promise<void> {
  if (loading.value || revoking.value) return
  loading.value = true
  loadError.value = ''
  try {
    const result = await cliAPI.listGrants()
    if (!unmounted) grants.value = result
  } catch (error) {
    if (!unmounted) loadError.value = errorMessage(error, t('cli.loadFailed'))
  } finally {
    if (!unmounted) loading.value = false
  }
}

function closeRevoke(): void {
  if (revoking.value) return
  revokeTarget.value = null
  revokeError.value = ''
}

async function revokeGrant(): Promise<void> {
  if (!revokeTarget.value || revoking.value || loading.value) return
  revoking.value = true
  revokeError.value = ''
  const id = revokeTarget.value.id
  try {
    await cliAPI.revokeGrant(id)
    if (unmounted) return
    revokeTarget.value = null
    appStore.showSuccess(t('cli.revokeSuccess'))
  } catch (error) {
    if (!unmounted) revokeError.value = errorMessage(error, t('cli.revokeFailed'))
  } finally {
    revoking.value = false
  }
  if (!unmounted && !revokeTarget.value) {
    await loadGrants()
  }
}

onMounted(() => {
  void loadGrants()
})

onBeforeUnmount(() => {
  unmounted = true
})
</script>

<style scoped>
.cli-page {
  --cli-surface: #ffffff;
  --cli-border: rgba(15, 23, 42, 0.08);
  --cli-hairline: rgba(15, 23, 42, 0.06);
  --cli-ink: #0f172a;
  --cli-muted: #526071;
  --cli-subtle: #64748b;
  --cli-console-bg: #f6f8fa;
  --cli-console-bar: #eef2f6;
  --cli-console-border: rgba(15, 23, 42, 0.09);
  --cli-chip-bg: rgba(15, 23, 42, 0.035);
  --cli-row-hover: rgba(15, 23, 42, 0.02);
  --cli-shadow: 0 1px 2px rgba(15, 23, 42, 0.04), 0 8px 24px -16px rgba(15, 23, 42, 0.08);
}

:global(.dark) .cli-page {
  --cli-surface: #141923;
  --cli-border: rgba(255, 255, 255, 0.08);
  --cli-hairline: rgba(255, 255, 255, 0.06);
  --cli-ink: #f1f5f9;
  --cli-muted: #94a3b8;
  --cli-subtle: #7c8ca3;
  --cli-console-bg: #0c1017;
  --cli-console-bar: #111621;
  --cli-console-border: rgba(255, 255, 255, 0.09);
  --cli-chip-bg: rgba(255, 255, 255, 0.045);
  --cli-row-hover: rgba(255, 255, 255, 0.025);
  --cli-shadow: 0 1px 2px rgba(0, 0, 0, 0.3), 0 14px 32px -20px rgba(0, 0, 0, 0.55);
}

.cli-surface {
  border-radius: 16px;
  border: 1px solid var(--cli-border);
  background: var(--cli-surface);
  box-shadow: var(--cli-shadow);
}

/* Hero Handoff Section */
.cli-hero {
  padding: 24px 24px 20px;
}

@media (min-width: 640px) {
  .cli-hero {
    padding: 28px 28px 22px;
  }
}

.cli-hero-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px 20px;
}

.cli-hero-copy {
  min-width: 0;
  flex: 1 1 320px;
}

.cli-hero-title {
  margin: 0;
  font-size: 20px;
  font-weight: 650;
  line-height: 1.3;
  letter-spacing: -0.02em;
  color: var(--cli-ink);
}

.cli-hero-desc {
  margin: 6px 0 0;
  max-width: 64ch;
  font-size: 14px;
  line-height: 1.6;
  color: var(--cli-muted);
}

.cli-doc-link {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 34px;
  padding: 0 12px;
  border-radius: 9px;
  border: 1px solid var(--cli-border);
  background: transparent;
  font-size: 13px;
  font-weight: 500;
  color: var(--cli-muted);
  text-decoration: none;
  white-space: nowrap;
  transition: color 0.15s ease, background-color 0.15s ease, border-color 0.15s ease;
}

.cli-doc-link:hover {
  background: var(--cli-chip-bg);
  color: var(--cli-ink);
}

.cli-doc-link:focus-visible,
.cli-copy-btn:focus-visible,
.cli-refresh-btn:focus-visible,
.cli-revoke-btn:focus-visible,
.cli-history-summary:focus-visible {
  outline: 2px solid rgb(var(--color-primary-500, 59 130 246) / 0.55);
  outline-offset: 2px;
}

/* Prompt Console Surface */
.cli-console {
  margin-top: 20px;
  overflow: hidden;
  border-radius: 12px;
  border: 1px solid var(--cli-console-border);
  background: var(--cli-console-bg);
}

.cli-console-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px 12px;
  padding: 10px 12px 10px 14px;
  border-bottom: 1px solid var(--cli-hairline);
  background: var(--cli-console-bar);
}

.cli-console-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.cli-console-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: 6px;
  background: var(--cli-chip-bg);
  color: var(--cli-ink);
}

.cli-console-label {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--cli-ink);
}

.cli-console-divider {
  width: 1px;
  height: 12px;
  background: var(--cli-border);
}

.cli-console-agents {
  font-size: 12px;
  color: var(--cli-subtle);
}

.cli-copy-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  height: 32px;
  padding: 0 13px;
  border: none;
  border-radius: 8px;
  background: #0f172a;
  color: #ffffff;
  font-size: 12.5px;
  font-weight: 550;
  cursor: pointer;
  white-space: nowrap;
  transition: background-color 0.16s ease, transform 0.12s ease;
}

:global(.dark) .cli-copy-btn {
  background: #f1f5f9;
  color: #0f172a;
}

.cli-copy-btn:hover {
  background: #1e293b;
}

:global(.dark) .cli-copy-btn:hover {
  background: #ffffff;
}

.cli-copy-btn:active {
  transform: scale(0.98);
}

.cli-copy-btn.is-copied {
  background: #059669;
  color: #ffffff;
}

:global(.dark) .cli-copy-btn.is-copied {
  background: #10b981;
  color: #052e16;
}

.cli-console-body {
  padding: 16px 18px;
}

.cli-prompt-text {
  margin: 0;
  font-size: 14px;
  line-height: 1.7;
  color: var(--cli-ink);
  word-break: break-word;
}

.cli-copy-fallback {
  margin: 10px 0 0;
  font-size: 12.5px;
  color: #b45309;
}

:global(.dark) .cli-copy-fallback {
  color: #fbbf24;
}

/* Capability Strip & Security Footer */
.cli-hero-footer {
  margin-top: 18px;
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.cli-cap-strip {
  margin: 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.cli-cap-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 5px 10px;
  border-radius: 8px;
  background: var(--cli-chip-bg);
  font-size: 12.5px;
  font-weight: 500;
  color: var(--cli-muted);
}

.cli-cap-svg {
  width: 14px;
  height: 14px;
  color: var(--cli-subtle);
  flex-shrink: 0;
}

.cli-security-note {
  margin: 0;
  padding-top: 14px;
  border-top: 1px solid var(--cli-hairline);
  display: flex;
  align-items: center;
  gap: 7px;
  font-size: 12.5px;
  line-height: 1.5;
  color: var(--cli-subtle);
}

/* Authorized Devices Section */
.cli-devices-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px 16px;
  padding: 20px 24px;
  border-bottom: 1px solid var(--cli-hairline);
}

@media (min-width: 640px) {
  .cli-devices-head {
    padding: 22px 28px;
  }
}

.cli-devices-title-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
}

.cli-section-title {
  margin: 0;
  font-size: 16px;
  font-weight: 650;
  letter-spacing: -0.015em;
  color: var(--cli-ink);
}

.cli-count-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 2px 9px;
  border-radius: 999px;
  background: rgba(16, 185, 129, 0.1);
  font-size: 12px;
  font-weight: 550;
  font-variant-numeric: tabular-nums;
  color: #047857;
}

:global(.dark) .cli-count-pill {
  background: rgba(16, 185, 129, 0.14);
  color: #34d399;
}

.cli-section-desc {
  margin: 4px 0 0;
  font-size: 13.5px;
  line-height: 1.5;
  color: var(--cli-muted);
}

.cli-refresh-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 34px;
  padding: 0 12px;
  border-radius: 9px;
  border: 1px solid var(--cli-border);
  background: transparent;
  font-size: 13px;
  font-weight: 500;
  color: var(--cli-muted);
  cursor: pointer;
  transition: color 0.15s ease, background-color 0.15s ease;
}

.cli-refresh-btn:hover:not(:disabled) {
  background: var(--cli-chip-bg);
  color: var(--cli-ink);
}

.cli-refresh-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.cli-devices-body {
  padding: 8px 12px 12px;
}

@media (min-width: 640px) {
  .cli-devices-body {
    padding: 8px 16px 16px;
  }
}

.cli-error-banner {
  margin: 12px;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 12px 14px;
  border-radius: 10px;
  background: rgba(239, 68, 68, 0.08);
  font-size: 13.5px;
  color: #dc2626;
}

:global(.dark) .cli-error-banner {
  background: rgba(239, 68, 68, 0.14);
  color: #fca5a5;
}

/* Skeleton Loader */
.cli-skeleton-list {
  padding: 8px 12px;
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.cli-skeleton-row {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 8px 0;
}

.cli-skeleton-avatar {
  width: 38px;
  height: 38px;
  border-radius: 10px;
  background: var(--cli-chip-bg);
  animation: cli-pulse 1.5s ease-in-out infinite;
}

.cli-skeleton-bar {
  height: 12px;
  border-radius: 6px;
  background: var(--cli-chip-bg);
  animation: cli-pulse 1.5s ease-in-out infinite;
}

.cli-skeleton-action {
  width: 72px;
  height: 30px;
  border-radius: 8px;
  background: var(--cli-chip-bg);
  animation: cli-pulse 1.5s ease-in-out infinite;
}

@keyframes cli-pulse {
  0%, 100% {
    opacity: 0.55;
  }
  50% {
    opacity: 1;
  }
}

/* Empty State */
.cli-empty-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  padding: 40px 20px;
}

.cli-empty-icon {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 44px;
  height: 44px;
  border-radius: 12px;
  background: var(--cli-chip-bg);
  color: var(--cli-subtle);
}

.cli-empty-title {
  margin: 14px 0 0;
  font-size: 14.5px;
  font-weight: 600;
  color: var(--cli-ink);
}

.cli-empty-hint {
  margin: 6px 0 0;
  max-width: 44ch;
  font-size: 13px;
  line-height: 1.55;
  color: var(--cli-subtle);
}

/* Grant Rows */
.cli-grant-list {
  margin: 0;
  padding: 0;
  list-style: none;
}

.cli-grant-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px 16px;
  padding: 14px 12px;
  border-radius: 11px;
  transition: background-color 0.15s ease;
}

.cli-grant-row + .cli-grant-row {
  border-top: 1px solid var(--cli-hairline);
  border-top-left-radius: 0;
  border-top-right-radius: 0;
}

.cli-grant-row:hover {
  background: var(--cli-row-hover);
}

.cli-grant-row.is-inactive {
  opacity: 0.72;
}

.cli-grant-main {
  display: flex;
  align-items: center;
  gap: 14px;
  min-width: 0;
  flex: 1 1 260px;
}

.cli-device-avatar {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 38px;
  height: 38px;
  flex-shrink: 0;
  border-radius: 10px;
  border: 1px solid var(--cli-border);
  background: var(--cli-chip-bg);
  color: var(--cli-subtle);
}

.cli-device-avatar.is-active {
  border-color: rgba(16, 185, 129, 0.24);
  background: rgba(16, 185, 129, 0.08);
  color: #059669;
}

:global(.dark) .cli-device-avatar.is-active {
  border-color: rgba(52, 211, 153, 0.25);
  background: rgba(16, 185, 129, 0.12);
  color: #34d399;
}

.cli-grant-headline {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.cli-grant-name {
  font-size: 14.5px;
  font-weight: 600;
  color: var(--cli-ink);
  word-break: break-all;
}

.cli-status-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 550;
}

.cli-status-badge.is-active {
  background: rgba(16, 185, 129, 0.1);
  color: #047857;
}

:global(.dark) .cli-status-badge.is-active {
  background: rgba(16, 185, 129, 0.14);
  color: #34d399;
}

.cli-status-badge.is-warning {
  background: rgba(245, 158, 11, 0.12);
  color: #b45309;
}

:global(.dark) .cli-status-badge.is-warning {
  background: rgba(245, 158, 11, 0.16);
  color: #fbbf24;
}

.cli-status-badge.is-muted {
  background: var(--cli-chip-bg);
  color: var(--cli-subtle);
}

.cli-status-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: currentColor;
}

.cli-grant-meta {
  margin-top: 4px;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 8px;
  font-size: 12.5px;
  font-variant-numeric: tabular-nums;
  color: var(--cli-subtle);
}

.cli-meta-sep {
  opacity: 0.55;
}

.cli-revoke-btn {
  height: 32px;
  padding: 0 12px;
  border-radius: 8px;
  border: 1px solid transparent;
  background: transparent;
  font-size: 12.5px;
  font-weight: 550;
  color: #dc2626;
  cursor: pointer;
  white-space: nowrap;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}

:global(.dark) .cli-revoke-btn {
  color: #f87171;
}

.cli-revoke-btn:hover {
  border-color: rgba(220, 38, 38, 0.2);
  background: rgba(239, 68, 68, 0.08);
}

:global(.dark) .cli-revoke-btn:hover {
  border-color: rgba(248, 113, 113, 0.25);
  background: rgba(239, 68, 68, 0.14);
}

/* History Disclosure */
.cli-history-details {
  margin-top: 8px;
  border-top: 1px solid var(--cli-hairline);
  padding-top: 6px;
}

.cli-history-summary {
  list-style: none;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 10px 12px;
  border-radius: 9px;
  font-size: 12.5px;
  font-weight: 500;
  color: var(--cli-subtle);
  cursor: pointer;
  user-select: none;
  transition: color 0.15s ease, background-color 0.15s ease;
}

.cli-history-summary::-webkit-details-marker {
  display: none;
}

.cli-history-summary:hover {
  background: var(--cli-row-hover);
  color: var(--cli-ink);
}

.cli-history-chevron {
  transition: transform 0.18s ease;
}

.cli-history-details[open] .cli-history-chevron {
  transform: rotate(180deg);
}

.cli-grant-list.is-history {
  margin-top: 4px;
}

@media (max-width: 639px) {
  .cli-console-agents,
  .cli-console-divider {
    display: none;
  }
}
</style>
