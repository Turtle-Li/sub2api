<template>
  <main class="cli-auth-stage">
    <div class="cli-auth-ambient" aria-hidden="true" />

    <header class="cli-auth-topbar">
      <span data-testid="site-brand-name" class="cli-auth-brand-name">{{ brandName }}</span>
      <RouterLink to="/settings/cli" class="cli-auth-top-link">
        <span>{{ t('cli.manageDevices') }}</span>
        <svg class="h-3.5 w-3.5" viewBox="0 0 16 16" fill="none" aria-hidden="true">
          <path d="M6 3.5L10.5 8L6 12.5" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
      </RouterLink>
    </header>

    <div class="cli-auth-center">
      <section class="cli-auth-shell" aria-labelledby="cli-device-title" :aria-busy="loading || submitting">
        <!-- Step 3: Done (Approved or Denied) -->
        <div v-if="completedState" class="cli-auth-state" data-testid="device-completed-state">
          <div
            class="cli-status-emblem"
            :class="completedState === 'approved' ? 'is-success' : 'is-neutral'"
            aria-hidden="true"
          >
            <svg v-if="completedState === 'approved'" class="h-6 w-6" viewBox="0 0 24 24" fill="none">
              <path d="M5 13l4 4L19 7" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
            <svg v-else class="h-6 w-6" viewBox="0 0 24 24" fill="none">
              <path d="M6 6l12 12M18 6L6 18" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
            </svg>
          </div>
          <h1 id="cli-device-title" class="cli-auth-title">
            {{ completedState === 'approved' ? t('cli.deviceApprovedTitle') : t('cli.deviceDeniedTitle') }}
          </h1>
          <p class="cli-auth-subtitle">
            {{ completedState === 'approved' ? t('cli.deviceApprovedDesc') : t('cli.deviceDeniedDesc') }}
          </p>
          <div class="cli-auth-actions mt-6 w-full">
            <RouterLink to="/settings/cli" class="cli-btn-primary w-full">
              {{ t('cli.backToConnections') }}
            </RouterLink>
          </div>
        </div>

        <!-- Step 2: Preview & Consent -->
        <form v-else-if="preview" class="cli-auth-form" @submit.prevent="submitDecision(true)">
          <div class="cli-auth-header">
            <h1 id="cli-device-title" class="cli-auth-title">
              <span>{{ t('cli.connectPrefix') }}</span>
              <span data-testid="client-name" class="cli-client-name">{{ displayClientName }}</span>
            </h1>

            <p class="cli-device-line">
              <span class="cli-device-chip" data-testid="device-name">{{ preview.device_name || t('cli.deviceUnknown') }}</span>
              <span class="cli-unverified-tag">{{ t('cli.deviceSelfReportedTag') }}</span>
            </p>
          </div>

          <div class="cli-meta-strip">
            <div class="cli-account-row">
              <span class="cli-account-label">{{ t('cli.deviceCodeDisplay') }}</span>
              <span data-testid="verified-user-code" class="cli-code-badge">{{ preview.user_code }}</span>
            </div>
            <div v-if="authStore.user?.email" class="cli-account-row">
              <span class="cli-account-label">{{ t('cli.currentAccount') }}</span>
              <span class="cli-account-email" :title="authStore.user.email">{{ authStore.user.email }}</span>
            </div>
            <p class="cli-expiry-hint">{{ t('cli.deviceExpiresAt', { date: formatDate(preview.expires_at) }) }}</p>
          </div>

          <div class="cli-cap-section">
            <p class="cli-cap-intro">{{ t('cli.permissionsTitle') }}</p>
            <p class="cli-cap-hint">{{ t('cli.permissionsHint') }}</p>
            <ul class="cli-scope-list" data-testid="device-scope-list">
              <li v-for="scope in preview.requested_scopes" :key="scope.id" class="cli-scope-item">
                <label class="cli-scope-label">
                  <input
                    v-model="selectedScopes"
                    type="checkbox"
                    :value="scope.id"
                    :data-testid="`scope-checkbox-${scope.id}`"
                    class="cli-checkbox"
                    :disabled="submitting"
                  />
                  <span class="cli-scope-body">
                    <span class="cli-scope-head">
                      <span class="cli-cap-title">{{ isZhLocale() ? scope.label_zh : scope.label_en }}</span>
                      <span
                        class="cli-scope-badge"
                        :class="scope.destructive ? 'is-danger' : scope.read_only ? 'is-read' : 'is-write'"
                      >
                        {{
                          scope.destructive
                            ? t('cli.deviceDestructiveBadge')
                            : scope.read_only
                              ? t('cli.readOnlyBadge')
                              : t('cli.writeBadge')
                        }}
                      </span>
                    </span>
                    <span class="cli-cap-desc">{{ isZhLocale() ? scope.description_zh : scope.description_en }}</span>
                  </span>
                </label>
              </li>
            </ul>
          </div>

          <label class="cli-confirm-box">
            <input
              v-model="confirmedSelf"
              data-testid="confirm-self-checkbox"
              type="checkbox"
              class="cli-checkbox"
              :disabled="submitting"
            />
            <span>{{ t('cli.deviceConfirmSelf') }}</span>
          </label>

          <p v-if="submitError" role="alert" class="cli-error-callout">
            {{ submitError }}
          </p>

          <div class="cli-auth-actions">
            <button
              data-testid="approve"
              type="submit"
              class="cli-btn-primary"
              :disabled="submitting"
            >
              <span>{{ submitting && pendingAction === 'approve' ? t('cli.deviceApproving') : t('cli.deviceApprove') }}</span>
            </button>

            <button
              data-testid="deny"
              type="button"
              class="cli-btn-secondary"
              :disabled="submitting"
              @click="submitDecision(false)"
            >
              <span>{{ submitting && pendingAction === 'deny' ? t('cli.deviceDenying') : t('cli.deviceDeny') }}</span>
            </button>

            <button
              data-testid="change-code"
              type="button"
              class="cli-link-btn"
              :disabled="submitting"
              @click="resetToCodeEntry"
            >
              {{ t('cli.deviceChangeCode') }}
            </button>
          </div>

          <div class="cli-trust-footer">
            <p class="cli-security-note">{{ t('cli.deviceSecuritySummary') }}</p>
          </div>
        </form>

        <!-- Step 1: Manual Device Code Entry (Never auto-populated from URL query) -->
        <form v-else class="cli-auth-form" @submit.prevent="lookupCode">
          <div class="cli-auth-header">
            <h1 id="cli-device-title" class="cli-auth-title">{{ t('cli.deviceTitle') }}</h1>
            <p class="cli-auth-subtitle">{{ t('cli.deviceSubtitle') }}</p>
          </div>

          <div v-if="authStore.user?.email" class="cli-account-row">
            <span class="cli-account-label">{{ t('cli.currentAccount') }}</span>
            <span class="cli-account-email" :title="authStore.user.email">{{ authStore.user.email }}</span>
          </div>

          <div class="cli-code-field">
            <label for="cli-device-user-code" class="cli-code-label">{{ t('cli.deviceCodeLabel') }}</label>
            <input
              id="cli-device-user-code"
              v-model="rawCode"
              data-testid="device-code-input"
              type="text"
              inputmode="text"
              autocomplete="off"
              autocapitalize="characters"
              spellcheck="false"
              maxlength="13"
              :placeholder="t('cli.deviceCodePlaceholder')"
              class="cli-code-input"
              :disabled="loading"
              @input="formatCodeInput"
            />
            <p class="cli-code-hint">{{ t('cli.deviceCodeHint') }}</p>
          </div>

          <p v-if="previewError" role="alert" class="cli-error-callout">
            {{ previewError }}
          </p>

          <div class="cli-auth-actions">
            <button
              data-testid="lookup-device-code"
              type="submit"
              class="cli-btn-primary"
              :disabled="loading"
            >
              <span>{{ loading ? t('cli.deviceChecking') : t('cli.deviceContinue') }}</span>
            </button>
          </div>

          <div class="cli-trust-footer">
            <p class="cli-security-note">{{ t('cli.deviceSecuritySummary') }}</p>
          </div>
        </form>
      </section>
    </div>
  </main>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { cliAPI, type CLIDevicePreview } from '@/api/cli'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { formatDate } from '@/utils/format'

const CODE_ALPHABET = /^[ABCDEFGHJKLMNPQRSTUVWXYZ23456789]{10}$/

const { t, locale } = useI18n()
const authStore = useAuthStore()
const appStore = useAppStore()

const rawCode = ref('')
const loading = ref(false)
const submitting = ref(false)
const pendingAction = ref<'approve' | 'deny' | null>(null)
const previewError = ref('')
const submitError = ref('')
const preview = ref<CLIDevicePreview | null>(null)
const selectedScopes = ref<string[]>([])
const confirmedSelf = ref(false)
const completedState = ref<'approved' | 'denied' | null>(null)

function containsUpstreamBrand(raw: string): boolean {
  return /sub2/i.test(raw)
}

const customSiteName = computed(() => {
  const candidate = (appStore?.cachedPublicSettings?.site_name || appStore?.siteName || '').trim()
  if (!candidate || containsUpstreamBrand(candidate)) return ''
  return candidate
})

const brandName = computed(() => customSiteName.value || t('cli.defaultSiteName'))

const displayClientName = computed(() => {
  const raw = (preview.value?.client_name || '').trim()
  if (raw && !containsUpstreamBrand(raw)) {
    return raw
  }
  return customSiteName.value ? `${customSiteName.value} CLI` : t('cli.defaultClientName')
})

function isZhLocale(): boolean {
  return String(locale.value || '').toLowerCase().startsWith('zh')
}

function normalizeManualCode(input: string): string | null {
  if (/[^\x20-\x7E]/.test(input)) return null
  const compact = input.toUpperCase().replace(/[\s-]+/g, '')
  if (!CODE_ALPHABET.test(compact)) return null
  return `${compact.slice(0, 5)}-${compact.slice(5)}`
}

function formatCodeInput(): void {
  previewError.value = ''
  const asciiOnly = rawCode.value.replace(/[^A-Za-z0-9]/g, '').toUpperCase().slice(0, 10)
  rawCode.value = asciiOnly.length > 5 ? `${asciiOnly.slice(0, 5)}-${asciiOnly.slice(5)}` : asciiOnly
}

function errorMessage(error: unknown, fallback: string): string {
  const message = (error as { message?: unknown } | null)?.message
  return typeof message === 'string' && message ? message : fallback
}

async function lookupCode(): Promise<void> {
  if (loading.value) return
  const normalized = normalizeManualCode(rawCode.value)
  if (!normalized) {
    previewError.value = t('cli.deviceCodeInvalid')
    return
  }
  rawCode.value = normalized
  loading.value = true
  previewError.value = ''
  submitError.value = ''
  try {
    const res = await cliAPI.previewDeviceAuthorization(normalized)
    preview.value = res
    // Balanced Scheme B: check non-destructive scopes by default; destructive scopes
    // always start unchecked (even when a request asks only for destructive scopes).
    selectedScopes.value = res.requested_scopes
      .filter(sc => !sc.destructive)
      .map(sc => sc.id)
    confirmedSelf.value = false
  } catch (error) {
    previewError.value = errorMessage(error, t('cli.deviceLoadFailed'))
  } finally {
    loading.value = false
  }
}

async function submitDecision(approved: boolean): Promise<void> {
  if (submitting.value || !preview.value) return
  submitError.value = ''
  if (approved) {
    if (selectedScopes.value.length === 0) {
      submitError.value = t('cli.selectAtLeastOne')
      return
    }
    if (!confirmedSelf.value) {
      submitError.value = t('cli.deviceConfirmRequired')
      return
    }
  }
  submitting.value = true
  pendingAction.value = approved ? 'approve' : 'deny'
  try {
    const result = await cliAPI.decideDeviceAuthorization({
      user_code: preview.value.user_code,
      preview_token: preview.value.preview_token,
      approved,
      scopes: approved ? [...selectedScopes.value] : []
    })
    completedState.value = result.approved ? 'approved' : 'denied'
    preview.value = null
  } catch (error) {
    submitError.value = errorMessage(error, t('cli.deviceDecideFailed'))
  } finally {
    submitting.value = false
    pendingAction.value = null
  }
}

function resetToCodeEntry(): void {
  preview.value = null
  previewError.value = ''
  submitError.value = ''
  selectedScopes.value = []
  confirmedSelf.value = false
}

onMounted(() => {
  if (typeof appStore?.fetchPublicSettings === 'function') {
    void appStore.fetchPublicSettings()
  }
})
</script>

<style scoped>
.cli-auth-stage {
  --ca-bg: #f6f7fb;
  --ca-shell: #ffffff;
  --ca-shell-border: rgba(15, 23, 42, 0.08);
  --ca-shell-shadow: 0 24px 60px -24px rgba(15, 23, 42, 0.14), 0 4px 16px -4px rgba(15, 23, 42, 0.05);
  --ca-subtle-bg: rgba(15, 23, 42, 0.032);
  --ca-hairline: rgba(15, 23, 42, 0.08);
  --ca-ink: #0f172a;
  --ca-ink-2: #334155;
  --ca-muted: #64748b;
  --ca-accent: #0d9488;
  --ca-cta-bg: linear-gradient(135deg, #0d9488 0%, #0f766e 60%, #115e59 100%);
  --ca-cta-hover: linear-gradient(135deg, #0f766e 0%, #115e59 60%, #134e4a 100%);
  --ca-cta-ink: #ffffff;
  --ca-cta-shadow: 0 8px 20px -6px rgba(13, 148, 136, 0.42), inset 0 1px 0 rgba(255, 255, 255, 0.22);
  --ca-danger: #dc2626;
  --ca-danger-soft: rgba(220, 38, 38, 0.08);
  --ca-danger-border: rgba(220, 38, 38, 0.22);

  position: relative;
  display: flex;
  min-height: 100vh;
  flex-direction: column;
  overflow-x: hidden;
  background-color: var(--ca-bg);
  color: var(--ca-ink);
}

.dark .cli-auth-stage {
  --ca-bg: #131620;
  --ca-shell: rgba(27, 32, 46, 0.9);
  --ca-shell-border: rgba(255, 255, 255, 0.1);
  --ca-shell-shadow: 0 28px 72px -20px rgba(0, 0, 0, 0.62), inset 0 1px 0 rgba(255, 255, 255, 0.075);
  --ca-subtle-bg: rgba(255, 255, 255, 0.045);
  --ca-hairline: rgba(255, 255, 255, 0.09);
  --ca-ink: #f4f6fb;
  --ca-ink-2: #d5dce8;
  --ca-muted: #98a1b5;
  --ca-accent: #a78bfa;
  --ca-cta-bg: #ffffff;
  --ca-cta-hover: #edeff5;
  --ca-cta-ink: #11141d;
  --ca-cta-shadow: 0 10px 24px -10px rgba(255, 255, 255, 0.28);
  --ca-danger: #fca5a5;
  --ca-danger-soft: rgba(248, 113, 113, 0.12);
  --ca-danger-border: rgba(248, 113, 113, 0.28);
}

.cli-auth-ambient {
  pointer-events: none;
  position: absolute;
  inset: 0;
  background:
    radial-gradient(ellipse 68% 48% at 50% -6%, rgba(124, 58, 237, 0.12), transparent 68%),
    radial-gradient(ellipse 46% 36% at 82% 8%, rgba(56, 189, 248, 0.09), transparent 64%);
}

.dark .cli-auth-ambient {
  background:
    radial-gradient(ellipse 68% 48% at 44% -8%, rgba(139, 92, 246, 0.22), transparent 68%),
    radial-gradient(ellipse 48% 38% at 84% 12%, rgba(56, 189, 248, 0.15), transparent 66%);
}

.cli-auth-topbar {
  position: relative;
  z-index: 1;
  display: flex;
  width: 100%;
  max-width: 960px;
  margin: 0 auto;
  align-items: center;
  justify-content: space-between;
  padding: 22px 24px 8px;
}

.cli-auth-brand-name {
  font-size: 15px;
  font-weight: 680;
  letter-spacing: -0.02em;
  color: var(--ca-ink);
}

.cli-auth-top-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  border-radius: 999px;
  padding: 6px 12px;
  font-size: 13px;
  font-weight: 500;
  color: var(--ca-muted);
  text-decoration: none;
}

.cli-auth-top-link:hover {
  background: var(--ca-subtle-bg);
  color: var(--ca-ink);
}

.cli-auth-center {
  position: relative;
  z-index: 1;
  display: flex;
  flex: 1;
  align-items: center;
  justify-content: center;
  padding: 20px 16px 40px;
}

.cli-auth-shell {
  width: 100%;
  max-width: 480px;
  border-radius: 22px;
  border: 1px solid var(--ca-shell-border);
  background: var(--ca-shell);
  box-shadow: var(--ca-shell-shadow);
  padding: 28px 24px;
}

.cli-auth-form,
.cli-auth-state {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.cli-auth-state {
  align-items: center;
  text-align: center;
  padding: 12px 4px;
}

.cli-status-emblem {
  display: flex;
  height: 48px;
  width: 48px;
  align-items: center;
  justify-content: center;
  border-radius: 999px;
}

.cli-status-emblem.is-success {
  background: rgba(16, 185, 129, 0.14);
  color: #10b981;
}

.cli-status-emblem.is-neutral {
  background: var(--ca-subtle-bg);
  color: var(--ca-muted);
}

.cli-auth-title {
  margin: 0;
  font-size: 21px;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: var(--ca-ink);
}

.cli-client-name {
  margin-left: 6px;
  color: var(--ca-accent);
}

.cli-auth-subtitle {
  margin: 4px 0 0;
  font-size: 13.5px;
  line-height: 1.55;
  color: var(--ca-muted);
}

.cli-device-line {
  margin: 8px 0 0;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.cli-device-chip {
  display: inline-flex;
  align-items: center;
  border-radius: 8px;
  background: var(--ca-subtle-bg);
  padding: 4px 10px;
  font-size: 13px;
  font-weight: 600;
  color: var(--ca-ink);
}

.cli-unverified-tag {
  font-size: 12px;
  color: var(--ca-muted);
}

.cli-meta-strip {
  display: flex;
  flex-direction: column;
  gap: 8px;
  border-radius: 14px;
  border: 1px solid var(--ca-hairline);
  background: var(--ca-subtle-bg);
  padding: 12px 14px;
}

.cli-account-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  font-size: 13px;
}

.cli-account-label {
  color: var(--ca-muted);
}

.cli-account-email {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 500;
  color: var(--ca-ink);
}

.cli-code-badge {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 14px;
  font-weight: 700;
  letter-spacing: 0.08em;
  color: var(--ca-accent);
}

.cli-expiry-hint {
  margin: 0;
  font-size: 12px;
  color: var(--ca-muted);
}

.cli-code-field {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.cli-code-label {
  font-size: 13px;
  font-weight: 600;
  color: var(--ca-ink-2);
}

.cli-code-input {
  width: 100%;
  border-radius: 14px;
  border: 1.5px solid var(--ca-hairline);
  background: var(--ca-subtle-bg);
  padding: 14px 16px;
  text-align: center;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 22px;
  font-weight: 700;
  letter-spacing: 0.14em;
  color: var(--ca-ink);
  outline: none;
}

.cli-code-input:focus {
  border-color: var(--ca-accent);
}

.cli-code-hint {
  margin: 0;
  font-size: 12px;
  line-height: 1.5;
  color: var(--ca-muted);
}

.cli-cap-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.cli-cap-intro {
  margin: 0;
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ca-ink);
}

.cli-cap-hint {
  margin: 0;
  font-size: 12px;
  line-height: 1.45;
  color: var(--ca-muted);
}

.cli-scope-list {
  margin: 4px 0 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-height: 260px;
  overflow-y: auto;
}

.cli-scope-item {
  border-radius: 12px;
  border: 1px solid var(--ca-hairline);
  background: var(--ca-subtle-bg);
  padding: 10px 12px;
}

.cli-scope-label {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  cursor: pointer;
}

.cli-checkbox {
  margin-top: 2px;
  height: 16px;
  width: 16px;
  accent-color: var(--ca-accent);
  flex-shrink: 0;
}

.cli-scope-body {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.cli-scope-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.cli-cap-title {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ca-ink);
}

.cli-cap-desc {
  font-size: 12px;
  color: var(--ca-muted);
}

.cli-scope-badge {
  border-radius: 999px;
  padding: 2px 8px;
  font-size: 11px;
  font-weight: 600;
  white-space: nowrap;
}

.cli-scope-badge.is-read {
  background: rgba(16, 185, 129, 0.14);
  color: #10b981;
}

.cli-scope-badge.is-write {
  background: rgba(245, 158, 11, 0.16);
  color: #d97706;
}

.cli-scope-badge.is-danger {
  background: var(--ca-danger-soft);
  color: var(--ca-danger);
}

.cli-confirm-box {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  border-radius: 12px;
  border: 1px solid var(--ca-hairline);
  padding: 10px 12px;
  font-size: 12.5px;
  line-height: 1.45;
  color: var(--ca-ink-2);
  cursor: pointer;
}

.cli-error-callout {
  margin: 0;
  border-radius: 12px;
  border: 1px solid var(--ca-danger-border);
  background: var(--ca-danger-soft);
  padding: 10px 12px;
  font-size: 13px;
  color: var(--ca-danger);
}

.cli-auth-actions {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.cli-btn-primary,
.cli-btn-secondary {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  border-radius: 12px;
  padding: 11px 16px;
  font-size: 14px;
  font-weight: 600;
  text-decoration: none;
  cursor: pointer;
  transition: opacity 0.15s ease, transform 0.1s ease;
}

.cli-btn-primary {
  border: none;
  background: var(--ca-cta-bg);
  color: var(--ca-cta-ink);
  box-shadow: var(--ca-cta-shadow);
}

.cli-btn-primary:hover:not(:disabled) {
  background: var(--ca-cta-hover);
}

.cli-btn-secondary {
  border: 1px solid var(--ca-hairline);
  background: transparent;
  color: var(--ca-ink);
}

.cli-btn-primary:disabled,
.cli-btn-secondary:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.cli-link-btn {
  border: none;
  background: transparent;
  padding: 4px;
  font-size: 12.5px;
  color: var(--ca-muted);
  cursor: pointer;
}

.cli-link-btn:hover {
  color: var(--ca-ink);
}

.cli-trust-footer {
  border-top: 1px solid var(--ca-hairline);
  padding-top: 12px;
}

.cli-security-note {
  margin: 0;
  text-align: center;
  font-size: 12px;
  line-height: 1.5;
  color: var(--ca-muted);
}
</style>
