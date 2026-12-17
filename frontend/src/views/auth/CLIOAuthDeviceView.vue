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

        <!-- Step 2: Preview & One-Click Consent (matches local CLIOAuthAuthorizeView) -->
        <form v-else-if="preview" class="cli-auth-form" @submit.prevent="submitDecision(true)">
          <div class="cli-auth-header">
            <h1 id="cli-device-title" class="cli-auth-title">
              <span>{{ t('cli.connectPrefix') }}</span>
              <span data-testid="client-name" class="cli-client-name">{{ displayClientName }}</span>
            </h1>

            <p class="cli-device-line">
              <span class="cli-device-chip" data-testid="device-name">{{ preview.device_name || t('cli.deviceUnknown') }}</span>
              <span class="cli-device-copy">{{ deviceRequestText }}</span>
            </p>
          </div>

          <div class="cli-meta-strip">
            <div v-if="authStore.user?.email" class="cli-account-row">
              <span class="cli-account-label">{{ t('cli.currentAccount') }}</span>
              <span class="cli-account-email" :title="authStore.user.email">{{ authStore.user.email }}</span>
            </div>
            <div class="cli-account-row">
              <span class="cli-account-label">{{ t('cli.deviceCodeDisplay') }}</span>
              <span data-testid="verified-user-code" class="cli-code-badge">{{ preview.user_code }}</span>
            </div>
          </div>

          <div class="cli-cap-section">
            <p class="cli-cap-intro">{{ t('cli.capabilitiesIntro') }}</p>
            <ul class="cli-cap-list" data-testid="capability-summary">
              <li v-for="cap in capabilityGroups" :key="cap.key" class="cli-cap-item">
                <svg class="cli-cap-check h-4 w-4 shrink-0" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                  <path d="M3.5 8.25L6.5 11.25L12.5 4.75" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" />
                </svg>
                <div class="cli-cap-text">
                  <span class="cli-cap-title">{{ cap.title }}</span>
                  <span class="cli-cap-desc">{{ cap.description }}</span>
                </div>
              </li>
            </ul>
          </div>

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
              <svg v-if="submitting && pendingAction === 'approve'" class="h-4 w-4 animate-spin" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="3.2" />
                <path class="opacity-85" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
              </svg>
              <span>{{ submitting && pendingAction === 'approve' ? t('cli.approving') : t('cli.approve') }}</span>
            </button>

            <button
              data-testid="deny"
              type="button"
              class="cli-btn-secondary"
              :disabled="submitting"
              @click="submitDecision(false)"
            >
              <span>{{ submitting && pendingAction === 'deny' ? t('cli.deviceDenying') : t('cli.deny') }}</span>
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

            <details class="cli-details" data-testid="connection-details">
              <summary class="cli-details-summary">
                <span>{{ t('cli.connectionDetails') }}</span>
                <svg class="cli-details-chevron h-3.5 w-3.5" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                  <path d="M4.5 6.25L8 9.75L11.5 6.25" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
                </svg>
              </summary>
              <dl class="cli-details-grid">
                <div class="cli-details-row">
                  <dt>{{ t('cli.deviceName') }}</dt>
                  <dd>{{ preview.device_name || t('cli.deviceUnknown') }}</dd>
                </div>
                <div class="cli-details-row">
                  <dt>{{ t('cli.deviceCodeDisplay') }}</dt>
                  <dd class="cli-mono">{{ preview.user_code }}</dd>
                </div>
                <p class="cli-expiry-hint">{{ t('cli.deviceExpiresAt', { date: formatDate(preview.expires_at) }) }}</p>
              </dl>
            </details>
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
import { cliAPI, type CLIDevicePreview, type CLIScopeMetadata } from '@/api/cli'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { formatDate } from '@/utils/format'

const CODE_ALPHABET = /^[ABCDEFGHJKLMNPQRSTUVWXYZ23456789]{10}$/

interface CapabilityGroup {
  key: string
  title: string
  description: string
}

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

const deviceRequestText = computed(() =>
  customSiteName.value
    ? t('cli.deviceRequestSiteHint', { site: customSiteName.value })
    : t('cli.deviceRequestHint')
)

function isZhLocale(): boolean {
  return String(locale.value || '').toLowerCase().startsWith('zh')
}

const capabilityGroups = computed<CapabilityGroup[]>(() => {
  const scopes = preview.value?.requested_scopes ?? []
  const ids = new Set(scopes.map(item => item.id))
  const consumed = new Set<string>()
  const groups: CapabilityGroup[] = []

  if (ids.has('account:read')) {
    consumed.add('account:read')
    groups.push({
      key: 'account',
      title: t('cli.capAccountTitle'),
      description: t('cli.capAccountDesc')
    })
  }

  const canvasIds = ['canvas:read', 'canvas:write', 'canvas:delete'].filter(id => ids.has(id))
  if (canvasIds.length > 0) {
    canvasIds.forEach(id => consumed.add(id))
    const canWrite = ids.has('canvas:write') || ids.has('canvas:delete')
    groups.push({
      key: 'canvas',
      title: t('cli.capCanvasTitle'),
      description: canWrite ? t('cli.capCanvasFullDesc') : t('cli.capCanvasReadDesc')
    })
  }

  const mediaIds = ['media:image:read', 'media:image:create', 'media:video:read', 'media:video:create'].filter(id => ids.has(id))
  if (mediaIds.length > 0) {
    mediaIds.forEach(id => consumed.add(id))
    const canCreateImage = ids.has('media:image:create')
    const canCreateVideo = ids.has('media:video:create')
    let description = t('cli.capMediaReadDesc')
    if (canCreateImage && canCreateVideo) {
      description = t('cli.capMediaFullDesc')
    } else if (canCreateImage) {
      description = t('cli.capMediaImageFullDesc')
    } else if (canCreateVideo) {
      description = t('cli.capMediaVideoFullDesc')
    }
    groups.push({
      key: 'media',
      title: t('cli.capMediaTitle'),
      description
    })
  }

  const audioIds = ['media:audio:tts', 'media:audio:bgm', 'voice:read', 'voice:enroll', 'voice:delete'].filter(id => ids.has(id))
  if (audioIds.length > 0) {
    audioIds.forEach(id => consumed.add(id))
    const canMutateAudio = ids.has('media:audio:tts') || ids.has('media:audio:bgm') || ids.has('voice:enroll') || ids.has('voice:delete')
    groups.push({
      key: 'audio',
      title: t('cli.capAudioTitle'),
      description: canMutateAudio ? t('cli.capAudioFullDesc') : t('cli.capAudioReadDesc')
    })
  }

  const extras: CLIScopeMetadata[] = scopes.filter(item => !consumed.has(item.id))
  for (const extra of extras) {
    groups.push({
      key: `extra-${extra.id}`,
      title: isZhLocale() ? extra.label_zh : extra.label_en,
      description: isZhLocale() ? extra.description_zh : extra.description_en
    })
  }

  return groups
})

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
    preview.value = await cliAPI.previewDeviceAuthorization(normalized)
  } catch (error) {
    previewError.value = errorMessage(error, t('cli.deviceLoadFailed'))
  } finally {
    loading.value = false
  }
}

async function submitDecision(approved: boolean): Promise<void> {
  if (submitting.value || !preview.value) return
  submitError.value = ''
  const approvedScopes = approved ? preview.value.requested_scopes.map(scope => scope.id) : []
  if (approved && approvedScopes.length === 0) {
    submitError.value = t('cli.selectAtLeastOne')
    return
  }
  submitting.value = true
  pendingAction.value = approved ? 'approve' : 'deny'
  try {
    const result = await cliAPI.decideDeviceAuthorization({
      user_code: preview.value.user_code,
      preview_token: preview.value.preview_token,
      approved,
      scopes: approvedScopes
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
  border-top: 1px solid var(--ca-hairline);
  padding-top: 18px;
}

.cli-cap-intro {
  margin: 0 0 12px;
  font-size: 12.5px;
  font-weight: 550;
  color: var(--ca-muted);
}

.cli-cap-list {
  margin: 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 11px;
}

.cli-cap-item {
  display: flex;
  align-items: flex-start;
  gap: 10px;
}

.cli-cap-check {
  margin-top: 2px;
  color: var(--ca-accent);
}

.cli-cap-text {
  display: flex;
  min-width: 0;
  flex: 1;
  flex-direction: column;
  gap: 2px;
}

.cli-cap-title {
  font-size: 13.5px;
  font-weight: 600;
  line-height: 1.35;
  color: var(--ca-ink);
}

.cli-cap-desc {
  font-size: 12.5px;
  line-height: 1.45;
  color: var(--ca-muted);
}

.cli-device-copy {
  font-size: 13.5px;
  color: var(--ca-muted);
}

.cli-details {
  font-size: 12px;
}

.cli-details-summary {
  display: inline-flex;
  list-style: none;
  align-items: center;
  gap: 4px;
  border-radius: 6px;
  padding: 2px 4px;
  color: var(--ca-muted);
  font-weight: 500;
  cursor: pointer;
  user-select: none;
  transition: color 0.15s ease;
}

.cli-details-summary::-webkit-details-marker {
  display: none;
}

.cli-details-summary:hover {
  color: var(--ca-ink);
}

.cli-details-chevron {
  transition: transform 0.18s ease;
}

.cli-details[open] .cli-details-chevron {
  transform: rotate(180deg);
}

.cli-details-grid {
  margin: 10px 0 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
  border-radius: 10px;
  border: 1px solid var(--ca-hairline);
  background: var(--ca-subtle-bg);
  padding: 11px 12px;
}

.cli-details-row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
}

.cli-details-row dt {
  flex-shrink: 0;
  font-size: 11.5px;
  color: var(--ca-muted);
}

.cli-details-row dd {
  margin: 0;
  min-width: 0;
  text-align: right;
  word-break: break-all;
}

.cli-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11.5px;
  color: var(--ca-ink-2);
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
