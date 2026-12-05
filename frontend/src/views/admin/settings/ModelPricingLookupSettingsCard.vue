<template>
  <section class="card p-6" aria-labelledby="pricing-lookup-heading">
    <h3 id="pricing-lookup-heading" class="text-base font-semibold text-gray-900 dark:text-white">
      {{ t('admin.pricingLookup.title') }}
    </h3>
    <p class="mt-1 max-w-3xl text-sm text-gray-600 dark:text-gray-400">
      {{ t('admin.pricingLookup.description') }}
    </p>

    <p v-if="loading" role="status" class="mt-4 text-sm text-gray-500">{{ t('common.loading') }}</p>
    <div v-if="loadError" role="alert" class="mt-4 text-sm text-red-700 dark:text-red-300">
      <p>{{ loadError }}</p>
      <button type="button" class="btn btn-secondary mt-2" :disabled="busy" @click="loadAll">
        {{ t('admin.paidFallback.retry') }}
      </button>
    </div>

    <fieldset v-if="loaded" :disabled="busy" class="mt-5 space-y-5">
      <!-- Master toggle -->
      <div class="flex items-center gap-3">
        <Toggle
          v-model="form.enabled"
          :disabled="busy"
          :aria-label="t('admin.pricingLookup.enabled')"
          data-testid="pricing-lookup-enabled"
        />
        <span class="text-sm font-medium text-gray-900 dark:text-white">
          {{ t('admin.pricingLookup.enabled') }}
        </span>
      </div>

      <!-- L1 public catalog -->
      <div class="flex items-center gap-3">
        <Toggle
          v-model="form.enable_public_catalog"
          :disabled="busy || !form.enabled"
          :aria-label="t('admin.pricingLookup.enablePublicCatalog')"
          data-testid="pricing-lookup-public-catalog"
        />
        <span class="text-sm text-gray-700 dark:text-gray-300">
          {{ t('admin.pricingLookup.enablePublicCatalog') }}
        </span>
      </div>

      <!-- L2 AI mode -->
      <div class="grid max-w-2xl gap-4 sm:grid-cols-2">
        <div>
          <label for="pricing-lookup-ai-mode" class="mb-1.5 block text-sm font-medium text-gray-700 dark:text-gray-300">
            {{ t('admin.pricingLookup.aiMode') }}
          </label>
          <select
            id="pricing-lookup-ai-mode"
            v-model="form.ai_mode"
            :disabled="busy || !form.enabled"
            class="input"
            data-testid="pricing-lookup-ai-mode"
          >
            <option value="disabled">{{ t('admin.pricingLookup.aiModeDisabled') }}</option>
            <option value="internal">{{ t('admin.pricingLookup.aiModeInternal') }}</option>
            <option value="custom_api">{{ t('admin.pricingLookup.aiModeCustomAPI') }}</option>
          </select>
        </div>
        <div>
          <label for="pricing-lookup-timeout" class="mb-1.5 block text-sm font-medium text-gray-700 dark:text-gray-300">
            {{ t('admin.pricingLookup.timeoutSeconds') }}
          </label>
          <input
            id="pricing-lookup-timeout"
            v-model.number="form.timeout_seconds"
            type="number"
            min="10"
            max="120"
            :disabled="busy || !form.enabled"
            class="input"
          />
        </div>
      </div>

      <!-- Internal AI mode config -->
      <div
        v-if="form.enabled && form.ai_mode === 'internal'"
        class="max-w-2xl space-y-4 rounded-lg border border-gray-200 bg-gray-50 p-4 dark:border-dark-600 dark:bg-dark-800/60"
      >
        <div class="grid gap-4 sm:grid-cols-2">
          <div>
            <label for="pricing-lookup-internal-account" class="mb-1.5 block text-xs font-medium text-gray-700 dark:text-gray-300">
              {{ t('admin.pricingLookup.internalAccount') }}
            </label>
            <select
              id="pricing-lookup-internal-account"
              v-model.number="form.internal_account_id"
              class="input text-sm"
            >
              <option :value="0">{{ t('admin.pricingLookup.internalAccountAuto') }}</option>
              <option v-for="acc in internalAccounts" :key="acc.id" :value="acc.id">
                #{{ acc.id }} · {{ acc.name }} ({{ acc.platform }} / {{ acc.type }})
              </option>
            </select>
          </div>
          <div>
            <label for="pricing-lookup-internal-model" class="mb-1.5 block text-xs font-medium text-gray-700 dark:text-gray-300">
              {{ t('admin.pricingLookup.internalModel') }}
            </label>
            <input
              id="pricing-lookup-internal-model"
              v-model="form.internal_model"
              type="text"
              class="input text-sm"
              :placeholder="t('admin.pricingLookup.internalModelPlaceholder')"
            />
          </div>
        </div>
        <div class="space-y-1.5">
          <div class="flex items-center gap-2.5">
            <Toggle
              v-model="form.use_web_search"
              :disabled="busy"
              :aria-label="t('admin.pricingLookup.useWebSearch')"
            />
            <span class="text-xs text-gray-700 dark:text-gray-300">
              {{ t('admin.pricingLookup.useWebSearch') }}
            </span>
          </div>
          <p
            class="text-xs"
            :class="webSearchEnabled ? 'text-green-700 dark:text-green-400' : 'text-amber-700 dark:text-amber-300'"
          >
            {{ t(webSearchEnabled ? 'admin.pricingLookup.webSearchReady' : 'admin.pricingLookup.webSearchOff') }}
          </p>
        </div>
      </div>

      <!-- Custom OpenAI-compatible API config -->
      <div
        v-if="form.enabled && form.ai_mode === 'custom_api'"
        class="max-w-2xl space-y-4 rounded-lg border border-gray-200 bg-gray-50 p-4 dark:border-dark-600 dark:bg-dark-800/60"
      >
        <div>
          <label for="pricing-lookup-custom-url" class="mb-1.5 block text-xs font-medium text-gray-700 dark:text-gray-300">
            {{ t('admin.pricingLookup.customBaseURL') }}
          </label>
          <input
            id="pricing-lookup-custom-url"
            v-model="form.custom_base_url"
            type="url"
            class="input text-sm"
            :placeholder="t('admin.pricingLookup.customBaseURLPlaceholder')"
          />
        </div>
        <div class="grid gap-4 sm:grid-cols-2">
          <div>
            <label for="pricing-lookup-custom-key" class="mb-1.5 flex items-center justify-between text-xs font-medium text-gray-700 dark:text-gray-300">
              <span>{{ t('admin.pricingLookup.customAPIKey') }}</span>
              <span v-if="form.custom_api_key_configured" class="rounded bg-green-100 px-1.5 py-0.5 text-[11px] text-green-700 dark:bg-green-900/30 dark:text-green-300">
                {{ t('admin.pricingLookup.customAPIKeySaved') }}
              </span>
            </label>
            <input
              id="pricing-lookup-custom-key"
              v-model="form.custom_api_key"
              type="password"
              autocomplete="off"
              class="input text-sm"
              :placeholder="t('admin.pricingLookup.customAPIKeyPlaceholder')"
            />
          </div>
          <div>
            <label for="pricing-lookup-custom-model" class="mb-1.5 block text-xs font-medium text-gray-700 dark:text-gray-300">
              {{ t('admin.pricingLookup.customModel') }}
            </label>
            <input
              id="pricing-lookup-custom-model"
              v-model="form.custom_model"
              type="text"
              class="input text-sm"
              :placeholder="t('admin.pricingLookup.customModelPlaceholder')"
            />
          </div>
        </div>
        <div class="flex items-center gap-2.5">
          <Toggle
            v-model="form.use_web_search"
            :disabled="busy"
            :aria-label="t('admin.pricingLookup.useWebSearch')"
          />
          <span class="text-xs text-gray-700 dark:text-gray-300">
            {{ t('admin.pricingLookup.useWebSearch') }}
          </span>
        </div>
      </div>

      <div class="flex items-center justify-end">
        <button
          type="button"
          class="btn btn-primary"
          data-testid="pricing-lookup-save"
          :disabled="busy"
          @click="saveSettings"
        >
          {{ saving ? t('common.saving') : t('common.save') }}
        </button>
      </div>
    </fieldset>

    <!-- Live test section -->
    <div v-if="loaded" class="mt-6 border-t border-gray-200 pt-5 dark:border-dark-700">
      <h4 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.pricingLookup.testTitle') }}</h4>
      <div class="mt-3 flex flex-wrap items-center gap-2">
        <input
          v-model="testModel"
          type="text"
          class="input min-w-[220px] flex-1 text-sm"
          :placeholder="t('admin.pricingLookup.testModelPlaceholder')"
          @keyup.enter="runTest"
        />
        <select v-model="testCurrency" class="input w-24 text-sm">
          <option value="USD">USD</option>
          <option value="CNY">CNY</option>
        </select>
        <button
          type="button"
          class="btn btn-secondary text-sm"
          :disabled="testing || !testModel.trim()"
          @click="runTest"
        >
          {{ testing ? t('admin.pricingLookup.testing') : t('admin.pricingLookup.testButton') }}
        </button>
      </div>
      <label class="mt-2 inline-flex items-center gap-2 text-xs text-gray-600 dark:text-gray-400">
        <input v-model="testSkipLocal" type="checkbox" class="rounded border-gray-300 text-primary-600" />
        {{ t('admin.pricingLookup.skipLocal') }}
      </label>

      <div
        v-if="testResult"
        class="mt-3 rounded-lg border p-3 text-xs"
        :class="testResult.found
          ? 'border-green-200 bg-green-50/70 text-green-900 dark:border-green-800 dark:bg-green-900/20 dark:text-green-200'
          : 'border-amber-200 bg-amber-50/70 text-amber-900 dark:border-amber-800 dark:bg-amber-900/20 dark:text-amber-200'"
      >
        <div class="flex flex-wrap items-center justify-between gap-2 font-medium">
          <span>
            {{ testResult.found ? t('admin.pricingLookup.testFound') : t('admin.pricingLookup.testNotFound') }}
            · {{ testResult.model }}
            <span v-if="testResult.source" class="ml-1 rounded bg-white/70 px-1.5 py-0.5 text-[11px] dark:bg-dark-800">
              {{ sourceLabel(testResult.source) }}
            </span>
          </span>
          <span v-if="testResult.latency_ms != null" class="text-[11px] opacity-75">{{ testResult.latency_ms }} ms</span>
        </div>
        <div v-if="testResult.found" class="mt-2 flex flex-wrap gap-x-4 gap-y-1">
          <span>{{ t('admin.pricingLookup.colInput') }}: <strong>{{ formatPerMTok(testResult.input_price) }} {{ testResult.currency }}</strong></span>
          <span>{{ t('admin.pricingLookup.colOutput') }}: <strong>{{ formatPerMTok(testResult.output_price) }} {{ testResult.currency }}</strong></span>
          <span v-if="testResult.cache_write_price">{{ t('admin.pricingLookup.colCacheWrite') }}: <strong>{{ formatPerMTok(testResult.cache_write_price) }}</strong></span>
          <span v-if="testResult.cache_read_price">{{ t('admin.pricingLookup.colCacheRead') }}: <strong>{{ formatPerMTok(testResult.cache_read_price) }}</strong></span>
        </div>
        <p v-if="testResult.notes" class="mt-1.5 opacity-90">{{ testResult.notes }}</p>
        <p v-if="testResult.error" class="mt-1.5 text-red-700 dark:text-red-300">{{ testResult.error }}</p>
        <a
          v-if="testResult.source_url"
          :href="testResult.source_url"
          target="_blank"
          rel="noopener noreferrer"
          class="mt-1.5 inline-block text-primary-600 hover:underline dark:text-primary-400"
        >
          {{ t('admin.pricingLookup.sourceLink') }}: {{ testResult.source_title || testResult.source_url }}
        </a>
      </div>
    </div>

    <!-- Saved Global Custom Defaults -->
    <div v-if="loaded" class="mt-6 border-t border-gray-200 pt-5 dark:border-dark-700">
      <h4 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.pricingLookup.customDefaultsTitle') }}</h4>
      <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.pricingLookup.customDefaultsHint') }}</p>
      <p v-if="customDefaults.length === 0" class="mt-3 text-xs italic text-gray-500 dark:text-gray-400">
        {{ t('admin.pricingLookup.customDefaultsEmpty') }}
      </p>
      <div v-else class="mt-3 overflow-x-auto rounded-lg border border-gray-200 dark:border-dark-600">
        <table class="min-w-full divide-y divide-gray-200 text-xs dark:divide-dark-600">
          <thead class="bg-gray-50 dark:bg-dark-800">
            <tr>
              <th class="px-3 py-2 text-left font-medium text-gray-600 dark:text-gray-300">{{ t('admin.pricingLookup.colModel') }}</th>
              <th class="px-3 py-2 text-left font-medium text-gray-600 dark:text-gray-300">{{ t('admin.pricingLookup.colCurrency') }}</th>
              <th class="px-3 py-2 text-right font-medium text-gray-600 dark:text-gray-300">{{ t('admin.pricingLookup.colInput') }}</th>
              <th class="px-3 py-2 text-right font-medium text-gray-600 dark:text-gray-300">{{ t('admin.pricingLookup.colOutput') }}</th>
              <th class="px-3 py-2 text-left font-medium text-gray-600 dark:text-gray-300">{{ t('admin.pricingLookup.colSource') }}</th>
              <th class="px-3 py-2 text-right font-medium text-gray-600 dark:text-gray-300"></th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-for="item in customDefaults" :key="item.model">
              <td class="px-3 py-2 font-mono text-gray-900 dark:text-white">{{ item.model }}</td>
              <td class="px-3 py-2 text-gray-600 dark:text-gray-300">{{ item.currency }}</td>
              <td class="px-3 py-2 text-right font-mono text-gray-800 dark:text-gray-200">{{ formatPerMTok(item.input_price) }}</td>
              <td class="px-3 py-2 text-right font-mono text-gray-800 dark:text-gray-200">{{ formatPerMTok(item.output_price) }}</td>
              <td class="px-3 py-2 text-gray-600 dark:text-gray-300">
                <a
                  v-if="item.source_url"
                  :href="item.source_url"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="text-primary-600 hover:underline dark:text-primary-400"
                >
                  {{ sourceLabel(item.source) }}
                </a>
                <span v-else>{{ sourceLabel(item.source) }}</span>
              </td>
              <td class="px-3 py-2 text-right">
                <button
                  type="button"
                  class="text-red-600 hover:underline disabled:opacity-50 dark:text-red-400"
                  :disabled="deletingModel === item.model"
                  @click="removeCustomDefault(item.model)"
                >
                  {{ t('admin.pricingLookup.deleteDefault') }}
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import type {
  CustomModelPricingEntry,
  ModelPricingLookupAccountOption,
  ModelPricingLookupResult,
  ModelPricingLookupSettings,
} from '@/api/admin/settings'
import Toggle from '@/components/common/Toggle.vue'
import { useAppStore } from '@/stores'
import { extractApiErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
const app = useAppStore()

const form = reactive<ModelPricingLookupSettings>({
  enabled: true,
  enable_public_catalog: true,
  ai_mode: 'disabled',
  internal_account_id: 0,
  internal_model: '',
  use_web_search: true,
  custom_base_url: '',
  custom_api_key: '',
  custom_api_key_configured: false,
  custom_model: '',
  timeout_seconds: 45,
})

const internalAccounts = ref<ModelPricingLookupAccountOption[]>([])
const webSearchEnabled = ref(false)
const customDefaults = ref<CustomModelPricingEntry[]>([])
const loading = ref(false)
const loaded = ref(false)
const saving = ref(false)
const loadError = ref('')
const deletingModel = ref('')

const testModel = ref('')
const testCurrency = ref<'USD' | 'CNY'>('USD')
const testSkipLocal = ref(true)
const testing = ref(false)
const testResult = ref<ModelPricingLookupResult | null>(null)

const busy = computed(() => loading.value || saving.value)

function applySettings(s: ModelPricingLookupSettings) {
  form.enabled = s.enabled
  form.enable_public_catalog = s.enable_public_catalog
  form.ai_mode = s.ai_mode || 'disabled'
  form.internal_account_id = s.internal_account_id || 0
  form.internal_model = s.internal_model || ''
  form.use_web_search = s.use_web_search ?? true
  form.custom_base_url = s.custom_base_url || ''
  form.custom_api_key = ''
  form.custom_api_key_configured = !!s.custom_api_key_configured
  form.custom_model = s.custom_model || ''
  form.timeout_seconds = s.timeout_seconds || 45
}

async function loadAll() {
  loading.value = true
  loadError.value = ''
  try {
    const [cfgResp, defaultsResp] = await Promise.all([
      adminAPI.settings.getModelPricingLookupSettings(),
      adminAPI.settings.listCustomModelPricingDefaults(),
    ])
    applySettings(cfgResp.settings)
    internalAccounts.value = cfgResp.internal_accounts || []
    webSearchEnabled.value = !!cfgResp.web_search_enabled
    customDefaults.value = defaultsResp.items || []
    loaded.value = true
  } catch (error) {
    loadError.value = extractApiErrorMessage(error, t('admin.pricingLookup.loadFailed'))
  } finally {
    loading.value = false
  }
}

async function saveSettings() {
  if (busy.value) return
  saving.value = true
  try {
    const updated = await adminAPI.settings.updateModelPricingLookupSettings({
      enabled: form.enabled,
      enable_public_catalog: form.enable_public_catalog,
      ai_mode: form.ai_mode,
      internal_account_id: form.internal_account_id || 0,
      internal_model: form.internal_model?.trim() || '',
      use_web_search: form.use_web_search,
      custom_base_url: form.custom_base_url?.trim() || '',
      custom_api_key: form.custom_api_key?.trim() || '',
      custom_model: form.custom_model?.trim() || '',
      timeout_seconds: Number(form.timeout_seconds) || 45,
    })
    applySettings(updated)
    app.showSuccess(t('admin.pricingLookup.saved'))
  } catch (error) {
    app.showError(extractApiErrorMessage(error, t('admin.pricingLookup.saveFailed')))
  } finally {
    saving.value = false
  }
}

async function runTest() {
  const model = testModel.value.trim()
  if (!model || testing.value) return
  testing.value = true
  testResult.value = null
  try {
    testResult.value = await adminAPI.settings.testModelPricingLookup({
      model,
      currency: testCurrency.value,
      skip_local: testSkipLocal.value,
    })
  } catch (error) {
    app.showError(extractApiErrorMessage(error, t('admin.pricingLookup.lookupFailed')))
  } finally {
    testing.value = false
  }
}

async function removeCustomDefault(model: string) {
  if (deletingModel.value) return
  deletingModel.value = model
  try {
    const resp = await adminAPI.settings.deleteCustomModelPricingDefault(model)
    customDefaults.value = resp.items || []
    app.showSuccess(t('admin.pricingLookup.deletedDefault'))
  } catch (error) {
    app.showError(extractApiErrorMessage(error, t('admin.pricingLookup.deleteFailed')))
  } finally {
    deletingModel.value = ''
  }
}

function formatPerMTok(perToken?: number | null): string {
  if (perToken == null || !Number.isFinite(perToken) || perToken <= 0) return '-'
  return Number((perToken * 1e6).toPrecision(6)).toString()
}

function sourceLabel(source?: string): string {
  if (!source) return '-'
  const key = `admin.pricingLookup.sourceLabels.${source}`
  const translated = t(key)
  return translated === key ? source : translated
}

onMounted(() => {
  void loadAll()
})
</script>
