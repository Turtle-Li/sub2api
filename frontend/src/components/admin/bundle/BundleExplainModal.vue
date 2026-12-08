<template>
  <BaseDialog
    :show="show"
    :title="bundle ? `${t('admin.bundles.explain.title')} · ${bundle.name}` : t('admin.bundles.explain.title')"
    width="extra-wide"
    @close="emit('close')"
  >
    <div class="space-y-5">
      <p class="text-xs text-gray-500 dark:text-gray-400">
        {{ t('admin.bundles.explain.subtitle') }}
      </p>

      <!-- Query form -->
      <section class="space-y-3 rounded-xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-700 dark:bg-dark-800/60">
        <div class="grid grid-cols-1 gap-3 md:grid-cols-12">
          <div class="md:col-span-2">
            <label class="input-label">{{ t('admin.bundles.explain.httpMethod') }}</label>
            <select v-model="form.http_method" class="input mt-1 w-full text-sm">
              <option value="POST">POST</option>
              <option value="GET">GET</option>
            </select>
          </div>
          <div class="md:col-span-5">
            <label class="input-label">{{ t('admin.bundles.explain.endpointPath') }}</label>
            <input v-model.trim="form.endpoint_path" type="text" class="input mt-1 w-full font-mono text-sm" list="bundle-explain-paths" />
            <datalist id="bundle-explain-paths">
              <option value="/v1/responses" />
              <option value="/v1/messages" />
              <option value="/v1/chat/completions" />
              <option value="/v1/images/generations" />
              <option value="/v1/images/batches" />
              <option value="/v1/videos" />
              <option value="/v1/audio/speech" />
              <option value="/v1/stt" />
            </datalist>
          </div>
          <div class="md:col-span-5">
            <label class="input-label">{{ t('admin.bundles.explain.model') }}</label>
            <input v-model.trim="form.model" type="text" class="input mt-1 w-full font-mono text-sm" placeholder="gpt-5.4 / wan/wan3.0-video / claude-sonnet-4-6" />
          </div>
        </div>

        <div class="flex flex-wrap items-center justify-between gap-3 pt-1">
          <div class="flex flex-wrap items-center gap-4">
            <label class="flex items-center gap-2 text-xs text-gray-700 dark:text-gray-300">
              <input v-model="form.use_draft" type="checkbox" class="rounded border-gray-300 text-primary-600" />
              <span>{{ t('admin.bundles.explain.useDraft') }}</span>
            </label>
            <label class="flex items-center gap-2 text-xs text-gray-700 dark:text-gray-300">
              <input v-model="includeClientSim" type="checkbox" class="rounded border-gray-300 text-primary-600" />
              <span>{{ t('admin.bundles.explain.simulateClient') }}</span>
            </label>
          </div>
          <button type="button" class="btn btn-primary btn-sm" :disabled="running || !bundle" @click="runExplain">
            {{ t('admin.bundles.actions.runExplain') }}
          </button>
        </div>

        <div v-if="includeClientSim" class="space-y-3 border-t border-gray-200 pt-3 dark:border-dark-700">
          <div class="flex flex-wrap items-center gap-2">
            <button
              v-for="preset in clientPresets"
              :key="preset.key"
              type="button"
              class="rounded-lg border border-gray-200 bg-white px-2.5 py-1 text-xs font-medium text-gray-700 hover:border-primary-400 hover:text-primary-600 dark:border-dark-600 dark:bg-dark-900 dark:text-gray-300"
              @click="applyClientPreset(preset)"
            >
              {{ preset.label }}
            </button>
          </div>
          <div class="grid grid-cols-1 gap-3 md:grid-cols-4">
            <div>
              <label class="mb-1 block text-[11px] font-medium text-gray-500">{{ t('admin.bundles.profiles.simPath') }}</label>
              <input v-model.trim="clientSim.path" type="text" class="input w-full font-mono text-xs" />
            </div>
            <div>
              <label class="mb-1 block text-[11px] font-medium text-gray-500">{{ t('admin.bundles.profiles.simUserAgent') }}</label>
              <input v-model.trim="clientSim.user_agent" type="text" class="input w-full font-mono text-xs" />
            </div>
            <div>
              <label class="mb-1 block text-[11px] font-medium text-gray-500">{{ t('admin.bundles.profiles.simOriginator') }}</label>
              <input v-model.trim="clientSim.originator" type="text" class="input w-full font-mono text-xs" />
            </div>
            <div>
              <label class="mb-1 block text-[11px] font-medium text-gray-500">{{ t('admin.bundles.profiles.simScope') }}</label>
              <input v-model.trim="clientSim.query_scope" type="text" class="input w-full font-mono text-xs" placeholder="all" />
            </div>
            <div class="md:col-span-2">
              <label class="mb-1 block text-[11px] font-medium text-gray-500">Query (k=v)</label>
              <input v-model.trim="clientSim.extra_query" type="text" class="input w-full font-mono text-xs" placeholder="client=opencode" />
            </div>
            <div class="md:col-span-2">
              <label class="mb-1 block text-[11px] font-medium text-gray-500">Header (K=V)</label>
              <input v-model.trim="clientSim.extra_headers" type="text" class="input w-full font-mono text-xs" placeholder="X-Client-App=cursor" />
            </div>
          </div>
        </div>
      </section>

      <div
        v-if="errorMessage"
        class="rounded-lg border border-red-200 bg-red-50 px-3.5 py-2.5 text-sm text-red-700 dark:border-red-900/50 dark:bg-red-950/40 dark:text-red-300"
      >
        {{ errorMessage }}
      </div>

      <!-- Result -->
      <section v-if="result" class="space-y-4">
        <div
          :class="[
            'rounded-xl border p-4',
            result.matched
              ? 'border-emerald-200 bg-emerald-50/70 dark:border-emerald-900/50 dark:bg-emerald-950/30'
              : 'border-amber-200 bg-amber-50/70 dark:border-amber-900/50 dark:bg-amber-950/30'
          ]"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex items-center gap-2">
              <span
                :class="[
                  'rounded-full px-2.5 py-0.5 text-xs font-semibold',
                  result.matched
                    ? 'bg-emerald-600 text-white'
                    : 'bg-amber-600 text-white'
                ]"
              >
                {{ result.matched ? t('admin.bundles.explain.resultMatched') : t('admin.bundles.explain.resultRejected') }}
              </span>
              <span v-if="result.capability_domain" class="font-mono text-xs text-gray-700 dark:text-gray-300">
                {{ result.capability_domain }} / {{ result.endpoint_scope }}
              </span>
            </div>
            <span v-if="result.reject_reason" class="font-mono text-xs font-semibold text-amber-800 dark:text-amber-200">
              {{ result.reject_reason }}
            </span>
          </div>

          <div v-if="result.matched" class="mt-3 grid grid-cols-1 gap-3 text-sm md:grid-cols-2">
            <div>
              <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.bundles.explain.leafTarget') }}: </span>
              <span class="font-semibold text-gray-900 dark:text-white">
                #{{ result.leaf_group_id }} {{ result.leaf_group_name }}
              </span>
            </div>
            <div>
              <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.bundles.explain.resolvedPlatform') }}: </span>
              <span class="font-mono font-semibold text-gray-900 dark:text-white">
                {{ result.resolved_platform || '-' }}
              </span>
            </div>
          </div>

          <!-- Route Chain -->
          <div v-if="result.route_chain?.length" class="mt-3">
            <p class="mb-1.5 text-xs font-medium text-gray-600 dark:text-gray-400">
              {{ t('admin.bundles.explain.routeChain') }}
            </p>
            <div class="flex flex-wrap items-center gap-2">
              <template v-for="(step, idx) in result.route_chain" :key="`${step.group_id}-${idx}`">
                <span class="inline-flex items-center gap-1 rounded-lg border border-gray-200 bg-white px-2.5 py-1 text-xs font-medium text-gray-800 dark:border-dark-700 dark:bg-dark-900 dark:text-gray-200">
                  <span>#{{ step.group_id }} {{ step.name }}</span>
                  <span v-if="step.matched_route_id" class="rounded bg-primary-50 px-1 py-0.5 font-mono text-[10px] text-primary-700 dark:bg-primary-900/30 dark:text-primary-300">
                    route #{{ step.matched_route_id }}
                  </span>
                  <span class="text-[10px] text-gray-400">{{ step.is_bundle ? 'Bundle' : step.platform }}</span>
                </span>
                <span v-if="idx < result.route_chain.length - 1" class="text-gray-400">→</span>
              </template>
            </div>
          </div>
        </div>

        <!-- Client directory simulation -->
        <div
          v-if="result.client_profile_simulation"
          class="space-y-3 rounded-xl border border-gray-200 bg-white p-4 dark:border-dark-700 dark:bg-dark-800"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h4 class="text-sm font-semibold text-gray-900 dark:text-white">
              {{ t('admin.bundles.explain.clientPreviewTitle') }}
            </h4>
            <div class="flex flex-wrap items-center gap-2 text-xs">
              <span class="rounded-md bg-primary-50 px-2 py-0.5 font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300">
                {{ result.client_profile_simulation.matched_profile_name || t('admin.bundles.profiles.simNoMatch') }}
              </span>
              <span class="rounded-md bg-gray-100 px-2 py-0.5 font-mono text-gray-700 dark:bg-dark-700 dark:text-gray-300">
                {{ result.client_profile_simulation.response_format }}
              </span>
            </div>
          </div>

          <div class="flex flex-wrap gap-4 text-xs">
            <span class="font-medium text-emerald-700 dark:text-emerald-300">
              {{ t('admin.bundles.explain.visibleCount', { count: result.client_profile_simulation.visible_model_count }) }}
            </span>
            <span class="font-medium text-gray-500 dark:text-gray-400">
              {{ t('admin.bundles.explain.hiddenCount', { count: result.client_profile_simulation.hidden_model_count }) }}
            </span>
          </div>

          <div class="grid grid-cols-1 gap-3 md:grid-cols-2">
            <div>
              <p class="mb-1 text-[11px] font-medium text-gray-500">{{ t('admin.bundles.explain.sampleVisible') }}</p>
              <div class="flex flex-wrap gap-1">
                <span
                  v-for="m in result.client_profile_simulation.sample_visible_models"
                  :key="m"
                  class="rounded bg-emerald-50 px-1.5 py-0.5 font-mono text-[11px] text-emerald-800 dark:bg-emerald-900/30 dark:text-emerald-300"
                >
                  {{ m }}
                </span>
                <span v-if="result.client_profile_simulation.sample_visible_models.length === 0" class="text-xs text-gray-400">-</span>
              </div>
            </div>
            <div>
              <p class="mb-1 text-[11px] font-medium text-gray-500">{{ t('admin.bundles.explain.sampleHidden') }}</p>
              <div class="flex flex-wrap gap-1">
                <span
                  v-for="m in result.client_profile_simulation.sample_hidden_models"
                  :key="m"
                  class="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-[11px] text-gray-600 line-through dark:bg-dark-700 dark:text-gray-400"
                >
                  {{ m }}
                </span>
                <span v-if="result.client_profile_simulation.sample_hidden_models.length === 0" class="text-xs text-gray-400">-</span>
              </div>
            </div>
          </div>
        </div>

        <!-- Eliminated candidates -->
        <div
          v-if="result.eliminated_candidates?.length"
          class="space-y-2 rounded-xl border border-gray-200 bg-white p-4 dark:border-dark-700 dark:bg-dark-800"
        >
          <h4 class="text-xs font-semibold uppercase tracking-wide text-gray-500 dark:text-gray-400">
            {{ t('admin.bundles.explain.eliminatedTitle') }}
          </h4>
          <div class="max-h-36 overflow-y-auto text-xs">
            <div
              v-for="(item, idx) in result.eliminated_candidates"
              :key="`${item.route_id}-${idx}`"
              class="flex items-center justify-between border-b border-gray-100 py-1.5 last:border-0 dark:border-dark-700"
            >
              <span class="font-mono text-gray-700 dark:text-gray-300">
                route #{{ item.route_id }} → group #{{ item.target_group_id }}
              </span>
              <span class="font-mono text-gray-500 dark:text-gray-400">{{ item.reason }}</span>
            </div>
          </div>
        </div>
      </section>
    </div>

    <template #footer>
      <div class="flex justify-end">
        <button type="button" class="btn btn-secondary" @click="emit('close')">
          {{ t('admin.bundles.actions.cancel') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import virtualBundlesAPI from '@/api/admin/virtualBundles'
import type { BundleExplainResponse, VirtualBundle } from '@/types/virtualBundle'

interface Props {
  show: boolean
  bundle: VirtualBundle | null
}

const props = defineProps<Props>()
const emit = defineEmits<{ (e: 'close'): void }>()
const { t } = useI18n()

const running = ref(false)
const errorMessage = ref('')
const result = ref<BundleExplainResponse | null>(null)
const includeClientSim = ref(true)

const form = reactive({
  use_draft: true,
  endpoint_path: '/v1/videos',
  http_method: 'POST',
  model: '',
})

const clientSim = reactive({
  path: '/v1/models',
  user_agent: 'codex_cli_rs/0.146.0',
  originator: 'codex_cli_rs',
  query_scope: '',
  query_format: '',
  extra_query: '',
  extra_headers: '',
})

function parseKeyValuePairs(raw: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const part of raw.split(/[;\n,]/)) {
    const trimmed = part.trim()
    const idx = trimmed.indexOf('=')
    if (idx <= 0) continue
    const k = trimmed.slice(0, idx).trim()
    const v = trimmed.slice(idx + 1).trim()
    if (k && v) out[k] = v
  }
  return out
}

const clientPresets = computed(() => [
  {
    key: 'codex',
    label: t('admin.bundles.profiles.simPresets.codex'),
    path: '/backend-api/codex/models',
    user_agent: 'codex_cli_rs/0.146.0',
    originator: 'codex_cli_rs',
    query_scope: '',
  },
  {
    key: 'claude',
    label: t('admin.bundles.profiles.simPresets.claudeCode'),
    path: '/v1/models',
    user_agent: 'claude-cli/1.0.42',
    originator: '',
    query_scope: '',
  },
  {
    key: 'skill',
    label: t('admin.bundles.profiles.simPresets.skillApi'),
    path: '/v1/models',
    user_agent: 'python-httpx/0.27.0',
    originator: '',
    query_scope: '',
  },
  {
    key: 'scopeAll',
    label: t('admin.bundles.profiles.simPresets.scopeAll'),
    path: '/v1/models',
    user_agent: 'codex_cli_rs/0.146.0',
    originator: 'codex_cli_rs',
    query_scope: 'all',
  },
])

function applyClientPreset(preset: {
  path: string
  user_agent: string
  originator: string
  query_scope: string
}) {
  clientSim.path = preset.path
  clientSim.user_agent = preset.user_agent
  clientSim.originator = preset.originator
  clientSim.query_scope = preset.query_scope
}

watch(
  () => props.show,
  (visible) => {
    if (visible) {
      result.value = null
      errorMessage.value = ''
    }
  }
)

async function runExplain() {
  if (!props.bundle) return
  running.value = true
  errorMessage.value = ''
  try {
    result.value = await virtualBundlesAPI.explainBundle(props.bundle.group_id, {
      use_draft: form.use_draft,
      endpoint_path: form.endpoint_path,
      http_method: form.http_method,
      model: form.model,
      simulate_client: includeClientSim.value
        ? (() => {
            const query = parseKeyValuePairs(clientSim.extra_query)
            const headers = parseKeyValuePairs(clientSim.extra_headers)
            return {
              path: clientSim.path || '/v1/models',
              user_agent: clientSim.user_agent,
              originator: clientSim.originator,
              query_scope: clientSim.query_scope,
              query_format: clientSim.query_format,
              ...(Object.keys(query).length > 0 ? { query } : {}),
              ...(Object.keys(headers).length > 0 ? { headers } : {}),
            }
          })()
        : undefined,
    })
  } catch (err: any) {
    errorMessage.value = err?.response?.data?.message || err?.message || 'Explain failed'
  } finally {
    running.value = false
  }
}
</script>
