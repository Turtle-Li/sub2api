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
      <section
        class="cli-auth-shell"
        aria-labelledby="cli-consent-title"
        :aria-busy="loading || submitting"
      >
        <!-- Loading State -->
        <div v-if="loading" role="status" class="cli-auth-state">
          <h1 id="cli-consent-title" class="cli-auth-title">{{ t('cli.consentTitle') }}</h1>
          <p class="cli-auth-subtitle">{{ t('cli.consentLoading') }}</p>
          <div class="cli-skeleton-stack" aria-hidden="true">
            <div class="cli-skeleton-line is-wide" />
            <div class="cli-skeleton-line is-mid" />
            <div class="cli-skeleton-btn" />
          </div>
        </div>

        <!-- Error State -->
        <div v-else-if="previewError" class="cli-auth-state">
          <div class="cli-status-emblem is-error" aria-hidden="true">
            <svg class="h-6 w-6" viewBox="0 0 24 24" fill="none">
              <path d="M12 8.5V12.75M12 16H12.01M21 12A9 9 0 113 12a9 9 0 0118 0z" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
          </div>
          <h1 id="cli-consent-title" class="cli-auth-title">{{ t('cli.errorHeading') }}</h1>
          <p role="alert" class="cli-error-callout">{{ previewError }}</p>
          <p class="cli-auth-subtitle">{{ t('cli.consentRetryHint') }}</p>
          <div class="cli-auth-actions mt-6 w-full">
            <RouterLink to="/settings/cli" class="cli-btn-secondary w-full">
              {{ t('cli.backToConnections') }}
            </RouterLink>
          </div>
        </div>

        <!-- Ready Consent State -->
        <form v-else-if="consent" class="cli-auth-form" @submit.prevent="decide(true)">
          <div class="cli-auth-header">
            <h1 id="cli-consent-title" class="cli-auth-title">
              <span>{{ t('cli.connectPrefix') }}</span>
              <span data-testid="client-name" class="cli-client-name">{{ displayClientName }}</span>
            </h1>

            <p class="cli-device-line">
              <span class="cli-device-chip" data-testid="device-name">{{ consent.device_name || t('cli.deviceUnknown') }}</span>
              <span class="cli-device-copy">{{ deviceRequestText }}</span>
            </p>
          </div>

          <div v-if="authStore.user?.email" class="cli-account-row">
            <span class="cli-account-label">{{ t('cli.currentAccount') }}</span>
            <span class="cli-account-email" :title="authStore.user.email">{{ authStore.user.email }}</span>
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
              <svg v-if="submitting" class="h-4 w-4 animate-spin" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="3.2" />
                <path class="opacity-85" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
              </svg>
              <span>{{ submitting ? t('cli.approving') : t('cli.approve') }}</span>
            </button>

            <button
              data-testid="deny"
              type="button"
              class="cli-btn-secondary"
              :disabled="submitting"
              @click="decide(false)"
            >
              {{ t('cli.deny') }}
            </button>
          </div>

          <div class="cli-trust-footer">
            <p class="cli-security-note">{{ t('cli.securitySummary') }}</p>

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
                  <dd>{{ consent.device_name || t('cli.deviceUnknown') }}</dd>
                </div>
                <div class="cli-details-row">
                  <dt>{{ t('cli.returnAddress') }}</dt>
                  <dd data-testid="redirect-uri" class="cli-mono">{{ consent.redirect_uri }}</dd>
                </div>
                <div class="cli-details-row is-stacked">
                  <dt>{{ t('cli.requestedScopesLabel') }}</dt>
                  <dd class="cli-scope-tags">
                    <span v-for="item in consent.requested_scopes" :key="item.id" class="cli-scope-tag">
                      {{ isZhLocale() ? item.label_zh : item.label_en }}
                    </span>
                  </dd>
                </div>
              </dl>
            </details>
          </div>
        </form>
      </section>
    </div>
  </main>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { cliAPI, type CLIAuthorization, type CLIConsentPreview, type CLIScopeMetadata } from '@/api/cli'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'

const CLI_CLIENT_ID = 'sub2_cli'
const CLI_RESOURCE = 'urn:sub2api:cli:v1'

interface CapabilityGroup {
  key: string
  title: string
  description: string
}

const { t, locale } = useI18n()
const route = useRoute()
const authStore = useAuthStore()
const appStore = useAppStore()

const loading = ref(true)
const submitting = ref(false)
const previewError = ref('')
const submitError = ref('')
const consent = ref<CLIConsentPreview | null>(null)

let authorization: CLIAuthorization | null = null
let generation = 0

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
  const raw = (consent.value?.client_name || '').trim()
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
  const scopes = consent.value?.requested_scopes ?? []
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

function errorMessage(error: unknown, fallback: string): string {
  const message = (error as { message?: unknown } | null)?.message
  return typeof message === 'string' && message ? message : fallback
}

function validateLoopbackRedirectURI(raw: string): URL {
  let parsed: URL
  try {
    parsed = new URL(raw)
  } catch {
    throw new Error(t('cli.invalidRequest'))
  }
  const host = parsed.hostname
  const isLoopback = host === '127.0.0.1' || host === '[::1]' || host === '::1'
  const port = Number(parsed.port)
  if (
    parsed.protocol !== 'http:' ||
    !isLoopback ||
    !parsed.port ||
    !Number.isInteger(port) ||
    port < 1 ||
    port > 65535 ||
    parsed.pathname !== '/callback' ||
    parsed.username ||
    parsed.password ||
    parsed.search ||
    parsed.hash
  ) {
    throw new Error(t('cli.invalidRequest'))
  }
  return parsed
}

function parseAuthorization(): CLIAuthorization {
  const required = ['response_type', 'client_id', 'redirect_uri', 'scope', 'state', 'code_challenge', 'code_challenge_method'] as const
  const allowed = [...required, 'device_name', 'resource']
  const values: Record<string, string> = {}
  for (const [key, value] of Object.entries(route.query)) {
    if (!allowed.includes(key) || typeof value !== 'string' || value.length > 2048) {
      throw new Error(t('cli.invalidRequest'))
    }
    values[key] = value
  }
  if (
    required.some(key => !values[key]) ||
    values.response_type !== 'code' ||
    values.client_id !== CLI_CLIENT_ID ||
    values.code_challenge_method !== 'S256' ||
    !/^[A-Za-z0-9_-]{43}$/.test(values.code_challenge) ||
    (values.resource && values.resource !== CLI_RESOURCE)
  ) {
    throw new Error(t('cli.invalidRequest'))
  }
  validateLoopbackRedirectURI(values.redirect_uri)
  return values as unknown as CLIAuthorization
}

function validatePreview(result: CLIConsentPreview, request: CLIAuthorization): void {
  if (
    result.client_id !== request.client_id ||
    result.redirect_uri !== request.redirect_uri ||
    result.resource !== CLI_RESOURCE ||
    typeof result.client_name !== 'string' ||
    !Array.isArray(result.requested_scopes) ||
    result.requested_scopes.length === 0
  ) {
    throw new Error(t('cli.invalidRequest'))
  }
  validateLoopbackRedirectURI(result.redirect_uri)
}

async function loadConsent(): Promise<void> {
  const current = ++generation
  loading.value = true
  submitting.value = false
  previewError.value = ''
  submitError.value = ''
  consent.value = null
  authorization = null
  try {
    const request = parseAuthorization()
    const result = await cliAPI.previewAuthorization({ ...request })
    if (current !== generation) return
    validatePreview(result, request)
    authorization = Object.freeze({ ...request })
    consent.value = result
  } catch (error) {
    if (current === generation) {
      previewError.value = errorMessage(error, t('cli.consentLoadFailed'))
    }
  } finally {
    if (current === generation) loading.value = false
  }
}

async function decide(approved: boolean): Promise<void> {
  if (loading.value || submitting.value || !consent.value || !authorization) return
  const approvedScopes = approved ? consent.value.requested_scopes.map(item => item.id) : []
  if (approved && approvedScopes.length === 0) return
  const current = generation
  const expectedRedirect = validateLoopbackRedirectURI(consent.value.redirect_uri)
  submitting.value = true
  submitError.value = ''
  try {
    const result = await cliAPI.authorize({
      authorization: { ...authorization },
      approved,
      scopes: approvedScopes
    })
    if (current !== generation) return
    let destination: URL
    try {
      destination = new URL(result.redirect_url)
    } catch {
      throw new Error(t('cli.invalidRedirect'))
    }
    if (
      destination.origin !== expectedRedirect.origin ||
      destination.pathname !== expectedRedirect.pathname ||
      destination.username ||
      destination.password ||
      destination.hash
    ) {
      throw new Error(t('cli.invalidRedirect'))
    }
    window.location.assign(result.redirect_url)
  } catch (error) {
    if (current !== generation) return
    submitError.value = errorMessage(error, t('cli.consentSubmitFailed'))
    submitting.value = false
  }
}

onMounted(() => {
  if (typeof appStore?.fetchPublicSettings === 'function') {
    void appStore.fetchPublicSettings()
  }
})

watch(() => route.fullPath, loadConsent, { immediate: true })
onBeforeUnmount(() => {
  generation++
  authorization = null
})
</script>

<style scoped>
.cli-auth-stage {
  --ca-bg: #f4f7fb;
  --ca-shell: rgba(255, 255, 255, 0.94);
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

:global(.dark) .cli-auth-stage {
  --ca-bg: #070b14;
  --ca-shell: rgba(15, 23, 40, 0.9);
  --ca-shell-border: rgba(148, 163, 184, 0.14);
  --ca-shell-shadow: 0 28px 72px -20px rgba(0, 0, 0, 0.72), inset 0 1px 0 rgba(255, 255, 255, 0.07);
  --ca-subtle-bg: rgba(255, 255, 255, 0.036);
  --ca-hairline: rgba(148, 163, 184, 0.13);
  --ca-ink: #f1f5f9;
  --ca-ink-2: #cbd5e1;
  --ca-muted: #94a3b8;
  --ca-accent: #2dd4bf;
  --ca-cta-bg: linear-gradient(135deg, #5eead4 0%, #2dd4bf 55%, #14b8a6 100%);
  --ca-cta-hover: linear-gradient(135deg, #99f6e4 0%, #5eead4 55%, #2dd4bf 100%);
  --ca-cta-ink: #042420;
  --ca-cta-shadow: 0 8px 24px -6px rgba(45, 212, 191, 0.4), inset 0 1px 0 rgba(255, 255, 255, 0.35);
  --ca-danger: #fca5a5;
  --ca-danger-soft: rgba(248, 113, 113, 0.12);
  --ca-danger-border: rgba(248, 113, 113, 0.28);
}

.cli-auth-ambient {
  pointer-events: none;
  position: absolute;
  inset: 0;
  background:
    radial-gradient(ellipse 68% 48% at 50% -6%, rgba(13, 148, 136, 0.13), transparent 68%),
    radial-gradient(ellipse 46% 36% at 82% 8%, rgba(56, 117, 246, 0.07), transparent 64%);
}

:global(.dark) .cli-auth-ambient {
  background:
    radial-gradient(ellipse 68% 48% at 50% -8%, rgba(45, 212, 191, 0.13), transparent 68%),
    radial-gradient(ellipse 46% 36% at 82% 10%, rgba(56, 117, 246, 0.1), transparent 66%);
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
  transition: color 0.15s ease, background-color 0.15s ease;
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
  padding: 16px 16px 40px;
}

.cli-auth-shell {
  width: 100%;
  max-width: 440px;
  border-radius: 20px;
  border: 1px solid var(--ca-shell-border);
  background: var(--ca-shell);
  backdrop-filter: blur(22px) saturate(160%);
  -webkit-backdrop-filter: blur(22px) saturate(160%);
  box-shadow: var(--ca-shell-shadow);
  padding: 32px 28px 26px;
}

.cli-auth-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  padding: 10px 4px;
}

.cli-auth-form {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.cli-auth-header {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.cli-auth-title {
  margin: 0;
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0 6px;
  font-size: 22px;
  font-weight: 680;
  line-height: 1.3;
  letter-spacing: -0.025em;
  color: var(--ca-ink);
  text-wrap: balance;
}

.cli-auth-state .cli-auth-title {
  justify-content: center;
}

.cli-client-name {
  word-break: break-word;
}

.cli-auth-subtitle {
  margin: 8px 0 0;
  max-width: 36ch;
  font-size: 13.5px;
  line-height: 1.55;
  color: var(--ca-muted);
}

.cli-device-line {
  margin: 0;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 7px;
  font-size: 13.5px;
  line-height: 1.5;
  color: var(--ca-muted);
}

.cli-device-chip {
  display: inline-block;
  max-width: 240px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  border-radius: 7px;
  border: 1px solid var(--ca-hairline);
  background: var(--ca-subtle-bg);
  padding: 1px 8px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  font-weight: 600;
  color: var(--ca-ink);
}

/* Signed-in Account Row */
.cli-account-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  border-radius: 11px;
  border: 1px solid var(--ca-hairline);
  background: var(--ca-subtle-bg);
  padding: 10px 13px;
}

.cli-account-label {
  flex-shrink: 0;
  font-size: 12px;
  font-weight: 500;
  color: var(--ca-muted);
}

.cli-account-email {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
  font-weight: 580;
  color: var(--ca-ink);
  text-align: right;
}

/* Capability Summary */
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

/* Actions */
.cli-auth-actions {
  display: flex;
  flex-direction: column;
  gap: 9px;
  padding-top: 2px;
}

.cli-btn-primary {
  display: inline-flex;
  height: 46px;
  width: 100%;
  align-items: center;
  justify-content: center;
  gap: 8px;
  border: 0;
  border-radius: 12px;
  background: var(--ca-cta-bg);
  color: var(--ca-cta-ink);
  font-size: 14.5px;
  font-weight: 650;
  letter-spacing: -0.01em;
  cursor: pointer;
  box-shadow: var(--ca-cta-shadow);
  transition: transform 0.14s cubic-bezier(0.16, 1, 0.3, 1), filter 0.15s ease, box-shadow 0.15s ease;
}

.cli-btn-primary:hover:not(:disabled) {
  background: var(--ca-cta-hover);
  transform: translateY(-1px);
}

.cli-btn-primary:active:not(:disabled) {
  transform: translateY(0);
}

.cli-btn-primary:disabled {
  cursor: not-allowed;
  opacity: 0.65;
  transform: none;
}

.cli-btn-secondary {
  display: inline-flex;
  height: 41px;
  width: 100%;
  align-items: center;
  justify-content: center;
  border-radius: 12px;
  border: 1px solid var(--ca-hairline);
  background: transparent;
  color: var(--ca-ink-2);
  font-size: 13.5px;
  font-weight: 550;
  cursor: pointer;
  text-decoration: none;
  transition: background-color 0.15s ease, color 0.15s ease, border-color 0.15s ease;
}

.cli-btn-secondary:hover:not(:disabled) {
  background: var(--ca-subtle-bg);
  color: var(--ca-ink);
}

.cli-btn-secondary:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}

.cli-btn-primary:focus-visible,
.cli-btn-secondary:focus-visible,
.cli-details-summary:focus-visible,
.cli-auth-top-link:focus-visible {
  outline: 2px solid var(--ca-accent);
  outline-offset: 2px;
}

/* Error & Status */
.cli-status-emblem {
  display: inline-flex;
  height: 48px;
  width: 48px;
  align-items: center;
  justify-content: center;
  border-radius: 14px;
  margin-bottom: 14px;
}

.cli-status-emblem.is-error {
  border: 1px solid var(--ca-danger-border);
  background: var(--ca-danger-soft);
  color: var(--ca-danger);
}

.cli-error-callout {
  margin: 12px 0 0;
  width: 100%;
  border-radius: 10px;
  border: 1px solid var(--ca-danger-border);
  background: var(--ca-danger-soft);
  padding: 10px 12px;
  font-size: 13px;
  line-height: 1.5;
  color: var(--ca-danger);
  text-align: left;
}

.cli-auth-form .cli-error-callout {
  margin: 0;
}

/* Trust Footer & Collapsible Technical Details */
.cli-trust-footer {
  display: flex;
  flex-direction: column;
  gap: 10px;
  border-top: 1px solid var(--ca-hairline);
  padding-top: 16px;
}

.cli-security-note {
  margin: 0;
  font-size: 11.5px;
  line-height: 1.55;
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

.cli-details-row.is-stacked {
  flex-direction: column;
  gap: 6px;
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

.cli-details-row.is-stacked dd {
  text-align: left;
}

.cli-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 11.5px;
  color: var(--ca-ink-2);
}

.cli-scope-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}

.cli-scope-tag {
  border-radius: 6px;
  border: 1px solid var(--ca-hairline);
  background: var(--ca-shell);
  padding: 1px 7px;
  font-size: 11px;
  color: var(--ca-muted);
}

/* Loading Skeleton */
.cli-skeleton-stack {
  margin-top: 22px;
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.cli-skeleton-line,
.cli-skeleton-btn {
  border-radius: 10px;
  background: var(--ca-subtle-bg);
  animation: cli-pulse 1.5s ease-in-out infinite;
}

.cli-skeleton-line {
  height: 14px;
}

.cli-skeleton-line.is-wide {
  width: 100%;
}

.cli-skeleton-line.is-mid {
  width: 74%;
  margin: 0 auto;
}

.cli-skeleton-btn {
  margin-top: 8px;
  height: 44px;
  width: 100%;
  border-radius: 12px;
}

@keyframes cli-pulse {
  0%, 100% {
    opacity: 0.5;
  }
  50% {
    opacity: 0.95;
  }
}

@media (max-width: 480px) {
  .cli-auth-topbar {
    padding: 16px 16px 6px;
  }

  .cli-auth-shell {
    padding: 26px 20px 22px;
    border-radius: 18px;
  }

  .cli-auth-title {
    font-size: 20px;
  }

  .cli-details-row {
    flex-direction: column;
    gap: 2px;
  }

  .cli-details-row dd {
    text-align: left;
  }
}

@media (prefers-reduced-motion: reduce) {
  .cli-skeleton-line,
  .cli-skeleton-btn {
    animation: none !important;
  }

  .cli-btn-primary,
  .cli-btn-secondary,
  .cli-details-chevron,
  .cli-auth-top-link {
    transition: none !important;
  }
}
</style>
