<template>
  <main class="min-h-screen bg-gray-50 px-4 py-8 dark:bg-dark-950 sm:py-12">
    <section
      class="card mx-auto max-w-2xl p-5 sm:p-8"
      aria-labelledby="cli-consent-title"
      :aria-busy="loading || submitting"
    >
      <div class="mb-6 flex items-start gap-3">
        <div class="rounded-xl bg-primary-50 p-3 text-primary-600 dark:bg-primary-900/20 dark:text-primary-400">
          <Icon name="terminal" size="lg" />
        </div>
        <div>
          <h1 id="cli-consent-title" class="text-xl font-semibold text-gray-900 dark:text-white">
            {{ t('cli.consentTitle') }}
          </h1>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
            {{ t('cli.consentDescription') }}
          </p>
        </div>
      </div>

      <p v-if="loading" role="status" class="py-8 text-center text-sm text-gray-500 dark:text-gray-400">
        {{ t('cli.consentLoading') }}
      </p>

      <div v-else-if="previewError" class="space-y-4">
        <p role="alert" class="text-sm text-red-600 dark:text-red-400">{{ previewError }}</p>
        <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('cli.consentRetryHint') }}</p>
        <RouterLink to="/settings/cli" class="btn btn-secondary">
          {{ t('cli.backToConnections') }}
        </RouterLink>
      </div>

      <form v-else-if="consent" class="space-y-6" @submit.prevent="decide(true)">
        <div class="rounded-xl border border-gray-200 bg-gray-50 p-4 dark:border-dark-700 dark:bg-dark-900">
          <dl class="space-y-4 text-sm">
            <div>
              <dt class="text-gray-500 dark:text-gray-400">{{ t('cli.applicationName') }}</dt>
              <dd data-testid="client-name" class="mt-1 break-all text-lg font-semibold text-gray-900 dark:text-white">
                {{ consent.client_name }}
              </dd>
            </div>
            <div>
              <dt class="text-gray-500 dark:text-gray-400">{{ t('cli.deviceName') }}</dt>
              <dd data-testid="device-name" class="mt-1 break-all font-medium text-gray-900 dark:text-white">
                {{ consent.device_name || t('cli.deviceUnknown') }}
              </dd>
            </div>
            <div class="grid gap-4 sm:grid-cols-2">
              <div>
                <dt class="text-gray-500 dark:text-gray-400">{{ t('cli.clientId') }}</dt>
                <dd class="mt-1 truncate font-mono text-xs text-gray-700 dark:text-gray-200" :title="consent.client_id">
                  {{ consent.client_id }}
                </dd>
              </div>
              <div>
                <dt class="text-gray-500 dark:text-gray-400">{{ t('cli.resource') }}</dt>
                <dd class="mt-1 truncate font-mono text-xs text-gray-700 dark:text-gray-200" :title="consent.resource">
                  {{ consent.resource }}
                </dd>
              </div>
            </div>
            <div>
              <dt class="text-gray-500 dark:text-gray-400">{{ t('cli.returnAddress') }}</dt>
              <dd data-testid="redirect-uri" class="mt-1 break-all font-mono text-xs text-gray-700 dark:text-gray-200">
                {{ consent.redirect_uri }}
              </dd>
            </div>
          </dl>
          <p class="mt-4 border-t border-gray-200 pt-4 text-xs text-gray-600 dark:border-dark-700 dark:text-gray-300">
            {{ t('cli.loopbackHint') }}
          </p>
        </div>

        <p v-if="authStore.user?.email" class="break-all text-sm text-gray-600 dark:text-gray-300">
          {{ t('cli.signedInAs', { email: authStore.user.email }) }}
        </p>

        <fieldset class="space-y-3" :disabled="submitting">
          <legend class="text-sm font-medium text-gray-900 dark:text-white">
            {{ t('cli.permissionsTitle') }}
          </legend>
          <p class="text-xs text-gray-500 dark:text-gray-400">
            {{ t('cli.permissionsHint') }}
          </p>
          <div class="space-y-2">
            <label
              v-for="item in consent.requested_scopes"
              :key="item.id"
              :data-testid="`scope-option-${item.id}`"
              class="flex cursor-pointer items-start gap-3 rounded-xl border border-gray-200 p-3.5 transition-colors hover:border-primary-300 dark:border-dark-700 dark:hover:border-primary-700"
              :class="selectedScopes.includes(item.id) ? 'bg-white dark:bg-dark-800' : 'bg-gray-50/70 opacity-75 dark:bg-dark-900/50'"
            >
              <input
                type="checkbox"
                class="mt-0.5 h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-600 dark:bg-dark-800"
                :value="item.id"
                :checked="selectedScopes.includes(item.id)"
                @change="toggleScope(item.id)"
              />
              <div class="min-w-0 flex-1">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="text-sm font-medium text-gray-900 dark:text-white">{{ scopeLabel(item) }}</span>
                  <span class="font-mono text-xs text-gray-500 dark:text-gray-400">{{ item.id }}</span>
                  <span
                    class="rounded-md px-1.5 py-0.5 text-[11px] font-medium"
                    :class="item.read_only
                      ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300'
                      : 'bg-amber-50 text-amber-800 dark:bg-amber-950/40 dark:text-amber-300'"
                  >
                    {{ item.read_only ? t('cli.readOnlyBadge') : t('cli.writeBadge') }}
                  </span>
                </div>
                <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ scopeDescription(item) }}</p>
              </div>
            </label>
          </div>
          <p v-if="selectedScopes.length === 0" role="alert" class="text-xs text-amber-700 dark:text-amber-400">
            {{ t('cli.selectAtLeastOne') }}
          </p>
        </fieldset>

        <p v-if="submitError" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ submitError }}</p>

        <div class="flex justify-end gap-3 border-t border-gray-100 pt-5 dark:border-dark-700">
          <button
            data-testid="deny"
            type="button"
            class="btn btn-secondary"
            :disabled="submitting"
            @click="decide(false)"
          >
            {{ t('cli.deny') }}
          </button>
          <button
            data-testid="approve"
            type="submit"
            class="btn btn-primary"
            :disabled="submitting || selectedScopes.length === 0"
          >
            {{ submitting ? t('common.processing') : t('cli.approve') }}
          </button>
        </div>
      </form>
    </section>
  </main>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { cliAPI, type CLIAuthorization, type CLIConsentPreview, type CLIScopeMetadata } from '@/api/cli'
import { Icon } from '@/components/icons'
import { useAuthStore } from '@/stores/auth'

const CLI_CLIENT_ID = 'sub2_cli'
const CLI_RESOURCE = 'urn:sub2api:cli:v1'

const { t, locale } = useI18n()
const route = useRoute()
const authStore = useAuthStore()

const loading = ref(true)
const submitting = ref(false)
const previewError = ref('')
const submitError = ref('')
const consent = ref<CLIConsentPreview | null>(null)
const selectedScopes = ref<string[]>([])

let authorization: CLIAuthorization | null = null
let generation = 0

function errorMessage(error: unknown, fallback: string): string {
  const message = (error as { message?: unknown } | null)?.message
  return typeof message === 'string' && message ? message : fallback
}

function isZhLocale(): boolean {
  return String(locale.value || '').toLowerCase().startsWith('zh')
}

function scopeLabel(item: CLIScopeMetadata): string {
  return isZhLocale() ? item.label_zh : item.label_en
}

function scopeDescription(item: CLIScopeMetadata): string {
  return isZhLocale() ? item.description_zh : item.description_en
}

function toggleScope(id: string): void {
  if (selectedScopes.value.includes(id)) {
    selectedScopes.value = selectedScopes.value.filter(item => item !== id)
    return
  }
  const ordered = consent.value?.requested_scopes.map(s => s.id) ?? []
  const next = new Set([...selectedScopes.value, id])
  selectedScopes.value = ordered.filter(scopeId => next.has(scopeId))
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
  selectedScopes.value = []
  authorization = null
  try {
    const request = parseAuthorization()
    const result = await cliAPI.previewAuthorization({ ...request })
    if (current !== generation) return
    validatePreview(result, request)
    authorization = Object.freeze({ ...request })
    consent.value = result
    selectedScopes.value = result.requested_scopes.map(item => item.id)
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
  if (approved && selectedScopes.value.length === 0) return
  const current = generation
  const expectedRedirect = validateLoopbackRedirectURI(consent.value.redirect_uri)
  submitting.value = true
  submitError.value = ''
  try {
    const result = await cliAPI.authorize({
      authorization: { ...authorization },
      approved,
      scopes: approved ? [...selectedScopes.value] : []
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

watch(() => route.fullPath, loadConsent, { immediate: true })
onBeforeUnmount(() => {
  generation++
  authorization = null
})
</script>
