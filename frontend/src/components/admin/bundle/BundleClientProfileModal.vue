<template>
  <BaseDialog
    :show="show"
    :title="isEdit ? t('admin.bundles.profiles.modalEditTitle') : t('admin.bundles.profiles.modalCreateTitle')"
    width="extra-wide"
    @close="emit('close')"
  >
    <div class="space-y-5">
      <!-- Basic info -->
      <section class="grid grid-cols-1 gap-4 rounded-xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-700 dark:bg-dark-800/60 md:grid-cols-3">
        <div>
          <label class="input-label">{{ t('admin.bundles.profiles.codeLabel') }}</label>
          <input
            v-model.trim="form.code"
            type="text"
            :disabled="isEdit && Boolean(profile?.is_builtin)"
            class="input mt-1 w-full font-mono text-sm disabled:opacity-60"
            :placeholder="t('admin.bundles.profiles.codePlaceholder')"
          />
        </div>
        <div>
          <label class="input-label">{{ t('admin.bundles.profiles.nameLabel') }}</label>
          <input v-model.trim="form.name" type="text" class="input mt-1 w-full" maxlength="120" />
        </div>
        <div>
          <label class="input-label">{{ t('admin.bundles.profiles.priorityLabel') }}</label>
          <input v-model.number="form.priority" type="number" min="0" max="100000" class="input mt-1 w-full" />
        </div>
        <div class="md:col-span-2">
          <label class="input-label">{{ t('admin.bundles.profiles.descLabel') }}</label>
          <input v-model.trim="form.description" type="text" class="input mt-1 w-full" maxlength="280" />
        </div>
        <div class="flex items-end pb-1.5">
          <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
            <input v-model="form.enabled" type="checkbox" class="rounded border-gray-300 text-primary-600" />
            <span>{{ t('admin.bundles.profiles.enabledLabel') }}</span>
          </label>
        </div>
      </section>

      <!-- Match rules -->
      <section class="space-y-3 rounded-xl border border-gray-200 bg-white p-4 dark:border-dark-700 dark:bg-dark-800">
        <div>
          <h4 class="text-sm font-semibold text-gray-900 dark:text-white">
            {{ t('admin.bundles.profiles.matchSection') }}
          </h4>
          <p class="mt-0.5 text-xs text-amber-700 dark:text-amber-300">
            {{ t('admin.bundles.profiles.matchGuardHint') }}
          </p>
        </div>

        <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
          <div>
            <label class="input-label">{{ t('admin.bundles.profiles.uaPrefixesLabel') }}</label>
            <textarea
              v-model="uaPrefixesText"
              rows="3"
              class="input mt-1 w-full font-mono text-xs"
              placeholder="claude-cli/&#10;Cursor/"
            />
          </div>
          <div>
            <label class="input-label">{{ t('admin.bundles.profiles.originatorsLabel') }}</label>
            <textarea
              v-model="originatorsText"
              rows="3"
              class="input mt-1 w-full font-mono text-xs"
              placeholder="codex_cli_rs&#10;codex_vscode"
            />
          </div>
        </div>

        <label class="flex items-center gap-2 text-xs text-gray-700 dark:text-gray-300">
          <input v-model="matchCodexDedicatedPath" type="checkbox" class="rounded border-gray-300 text-primary-600" />
          <span>{{ t('admin.bundles.profiles.pathsLabel') }}</span>
        </label>

        <!-- Query & Header pairs -->
        <div class="grid grid-cols-1 gap-4 pt-1 md:grid-cols-2">
          <div class="space-y-2">
            <div class="flex items-center justify-between">
              <label class="text-xs font-medium text-gray-700 dark:text-gray-300">
                {{ t('admin.bundles.profiles.queryParamsLabel') }}
              </label>
              <button type="button" class="text-xs font-medium text-primary-600 hover:underline dark:text-primary-400" @click="queryPairs.push({ key: '', value: '' })">
                + {{ t('admin.bundles.profiles.addPair') }}
              </button>
            </div>
            <div v-for="(pair, idx) in queryPairs" :key="idx" class="flex items-center gap-2">
              <input v-model.trim="pair.key" type="text" class="input w-1/2 font-mono text-xs" placeholder="key" />
              <input v-model.trim="pair.value" type="text" class="input w-1/2 font-mono text-xs" placeholder="value" />
              <button type="button" class="text-xs text-gray-400 hover:text-red-500" @click="queryPairs.splice(idx, 1)">✕</button>
            </div>
          </div>

          <div class="space-y-2">
            <div class="flex items-center justify-between">
              <label class="text-xs font-medium text-gray-700 dark:text-gray-300">
                {{ t('admin.bundles.profiles.headersLabel') }}
              </label>
              <button type="button" class="text-xs font-medium text-primary-600 hover:underline dark:text-primary-400" @click="headerPairs.push({ key: '', value: '' })">
                + {{ t('admin.bundles.profiles.addPair') }}
              </button>
            </div>
            <div v-for="(pair, idx) in headerPairs" :key="idx" class="flex items-center gap-2">
              <input v-model.trim="pair.key" type="text" class="input w-1/2 font-mono text-xs" placeholder="X-Client-App" />
              <input v-model.trim="pair.value" type="text" class="input w-1/2 font-mono text-xs" placeholder="opencode" />
              <button type="button" class="text-xs text-gray-400 hover:text-red-500" @click="headerPairs.splice(idx, 1)">✕</button>
            </div>
          </div>
        </div>
      </section>

      <!-- Filter policy -->
      <section class="space-y-4 rounded-xl border border-gray-200 bg-white p-4 dark:border-dark-700 dark:bg-dark-800">
        <h4 class="text-sm font-semibold text-gray-900 dark:text-white">
          {{ t('admin.bundles.profiles.filterSection') }}
        </h4>

        <div>
          <label class="input-label mb-1.5 block">{{ t('admin.bundles.profiles.allowedCapsLabel') }}</label>
          <div class="flex flex-wrap gap-2">
            <label
              v-for="cap in BUNDLE_CAPABILITY_ORDER"
              :key="cap"
              :class="[
                'inline-flex cursor-pointer items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors',
                allowedCapabilities.includes(cap)
                  ? 'border-primary-500 bg-primary-50 text-primary-700 dark:border-primary-400 dark:bg-primary-900/20 dark:text-primary-300'
                  : 'border-gray-200 bg-gray-50 text-gray-600 dark:border-dark-700 dark:bg-dark-900 dark:text-gray-400'
              ]"
            >
              <input
                type="checkbox"
                :checked="allowedCapabilities.includes(cap)"
                class="rounded border-gray-300 text-primary-600"
                @change="toggleCapability(cap)"
              />
              <span>{{ t(`admin.bundles.capabilities.${cap}`) }}</span>
            </label>
          </div>
        </div>

        <div>
          <label class="input-label mb-1.5 block">{{ t('admin.bundles.profiles.allowedProtocolsLabel') }}</label>
          <div class="flex flex-wrap gap-2">
            <label
              v-for="proto in BUNDLE_ALL_PROTOCOLS"
              :key="proto"
              class="inline-flex cursor-pointer items-center gap-1.5 rounded-lg border border-gray-200 bg-gray-50 px-2.5 py-1 text-xs font-mono text-gray-700 dark:border-dark-700 dark:bg-dark-900 dark:text-gray-300"
            >
              <input
                type="checkbox"
                :checked="allowedProtocols.includes(proto)"
                class="rounded border-gray-300 text-primary-600"
                @change="toggleProtocol(proto)"
              />
              <span>{{ proto }}</span>
            </label>
          </div>
        </div>

        <div class="grid grid-cols-1 gap-4 md:grid-cols-3">
          <div>
            <label class="input-label">{{ t('admin.bundles.profiles.responseFormatLabel') }}</label>
            <select v-model="responseFormat" class="input mt-1 w-full text-sm">
              <option value="openai_list">{{ t('admin.bundles.profiles.formatOpenAI') }}</option>
              <option value="codex_manifest">{{ t('admin.bundles.profiles.formatCodex') }}</option>
            </select>
          </div>
          <div>
            <label class="input-label">{{ t('admin.bundles.profiles.includePatternsLabel') }}</label>
            <textarea v-model="includePatternsText" rows="2" class="input mt-1 w-full font-mono text-xs" placeholder="claude-*" />
          </div>
          <div>
            <label class="input-label">{{ t('admin.bundles.profiles.excludePatternsLabel') }}</label>
            <textarea v-model="excludePatternsText" rows="2" class="input mt-1 w-full font-mono text-xs" placeholder="*-preview" />
          </div>
        </div>
      </section>

      <div
        v-if="errorMessage"
        class="rounded-lg border border-red-200 bg-red-50 px-3.5 py-2.5 text-sm text-red-700 dark:border-red-900/50 dark:bg-red-950/40 dark:text-red-300"
      >
        {{ errorMessage }}
      </div>
    </div>

    <template #footer>
      <div class="flex items-center justify-end gap-2.5">
        <button type="button" class="btn btn-secondary" :disabled="submitting" @click="emit('close')">
          {{ t('admin.bundles.actions.cancel') }}
        </button>
        <button type="button" class="btn btn-primary" :disabled="submitting || !form.code || !form.name" @click="submit">
          {{ t('admin.bundles.actions.saveDraft') }}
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
import {
  BUNDLE_ALL_PROTOCOLS,
  BUNDLE_CAPABILITY_ORDER,
  type BundleCapabilityDomain,
  type BundleClientProfile,
  type BundleProfileMatchPair,
  type BundleResponseFormat,
} from '@/types/virtualBundle'

interface Props {
  show: boolean
  profile: BundleClientProfile | null
}

const props = defineProps<Props>()
const emit = defineEmits<{
  (e: 'close'): void
  (e: 'saved', profile: BundleClientProfile): void
}>()

const { t } = useI18n()

const submitting = ref(false)
const errorMessage = ref('')
const form = reactive({
  code: '',
  name: '',
  description: '',
  enabled: true,
  priority: 50,
})
const uaPrefixesText = ref('')
const originatorsText = ref('')
const matchCodexDedicatedPath = ref(false)
const queryPairs = ref<BundleProfileMatchPair[]>([])
const headerPairs = ref<BundleProfileMatchPair[]>([])
const allowedCapabilities = ref<BundleCapabilityDomain[]>(['chat'])
const allowedProtocols = ref<string[]>([])
const includePatternsText = ref('')
const excludePatternsText = ref('')
const responseFormat = ref<BundleResponseFormat>('openai_list')

const isEdit = computed(() => props.profile !== null)

function parseLines(text: string): string[] {
  return text
    .split('\n')
    .map((line) => line.trim())
    .filter((line) => line.length > 0)
}

function toggleCapability(cap: BundleCapabilityDomain) {
  if (allowedCapabilities.value.includes(cap)) {
    allowedCapabilities.value = allowedCapabilities.value.filter((c) => c !== cap)
  } else {
    allowedCapabilities.value = [...allowedCapabilities.value, cap]
  }
}

function toggleProtocol(proto: string) {
  if (allowedProtocols.value.includes(proto)) {
    allowedProtocols.value = allowedProtocols.value.filter((p) => p !== proto)
  } else {
    allowedProtocols.value = [...allowedProtocols.value, proto]
  }
}

watch(
  () => [props.show, props.profile] as const,
  ([visible, profile]) => {
    if (!visible) return
    errorMessage.value = ''
    if (profile) {
      form.code = profile.code
      form.name = profile.name
      form.description = profile.description
      form.enabled = profile.enabled
      form.priority = profile.priority
      uaPrefixesText.value = (profile.match_rules.user_agent_prefixes || []).join('\n')
      originatorsText.value = (profile.match_rules.originator_values || []).join('\n')
      matchCodexDedicatedPath.value = (profile.match_rules.paths || []).includes('/backend-api/codex/models')
      queryPairs.value = (profile.match_rules.query_params || []).map((p) => ({ ...p }))
      headerPairs.value = (profile.match_rules.header_equals || []).map((p) => ({ ...p }))
      allowedCapabilities.value = [...(profile.filter_policy.allowed_capabilities || [])]
      allowedProtocols.value = [...(profile.filter_policy.allowed_protocols || [])]
      includePatternsText.value = (profile.filter_policy.model_include_patterns || []).join('\n')
      excludePatternsText.value = (profile.filter_policy.model_exclude_patterns || []).join('\n')
      responseFormat.value = profile.filter_policy.response_format || 'openai_list'
    } else {
      form.code = ''
      form.name = ''
      form.description = ''
      form.enabled = true
      form.priority = 50
      uaPrefixesText.value = ''
      originatorsText.value = ''
      matchCodexDedicatedPath.value = false
      queryPairs.value = []
      headerPairs.value = []
      allowedCapabilities.value = ['chat']
      allowedProtocols.value = ['chat_completions', 'responses', 'messages']
      includePatternsText.value = ''
      excludePatternsText.value = ''
      responseFormat.value = 'openai_list'
    }
  },
  { immediate: true }
)

const RESERVED_QUERY_KEYS = new Set(['format', 'scope', 'capability', 'client_profile'])
const FORBIDDEN_HEADER_KEYS = new Set([
  'anthropic-version',
  'anthropic-beta',
  'accept',
  'content-type',
  'authorization',
  'proxy-authorization',
  'x-api-key',
  'api-key',
  'cookie',
  'user-agent',
])
const BROAD_UA_PREFIXES = new Set([
  'mozilla',
  'mozilla/',
  'curl',
  'curl/',
  'python',
  'python/',
  'anthropic',
  'anthropic/',
  'openai',
  'openai/',
])

async function submit() {
  errorMessage.value = ''
  const uaPrefixes = parseLines(uaPrefixesText.value)
  const originators = parseLines(originatorsText.value)
  const paths = matchCodexDedicatedPath.value ? ['/backend-api/codex/models'] : []

  for (const prefix of uaPrefixes) {
    if (prefix.length < 3 || prefix.includes('*') || BROAD_UA_PREFIXES.has(prefix.toLowerCase())) {
      errorMessage.value = `User-Agent 前缀「${prefix}」过于宽泛或格式无效，请使用更精确的客户端前缀（至少 3 个字符，不含 *）。`
      return
    }
  }
  const cleanQuery: BundleProfileMatchPair[] = []
  for (const p of queryPairs.value) {
    const k = p.key.trim()
    const v = p.value.trim()
    if (!k && !v) continue
    if (!k || !v) {
      errorMessage.value = 'Query 参数匹配必须同时填写键和值，请补全或删除半填行。'
      return
    }
    if (RESERVED_QUERY_KEYS.has(k.toLowerCase())) {
      errorMessage.value = `Query 键「${k}」为系统保留参数，不能用于客户端规则匹配。`
      return
    }
    cleanQuery.push({ key: k, value: v })
  }
  const cleanHeaders: BundleProfileMatchPair[] = []
  for (const p of headerPairs.value) {
    const k = p.key.trim()
    const v = p.value.trim()
    if (!k && !v) continue
    if (!k || !v) {
      errorMessage.value = '自定义 Header 匹配必须同时填写键和值，请补全或删除半填行。'
      return
    }
    if (FORBIDDEN_HEADER_KEYS.has(k.toLowerCase())) {
      errorMessage.value = `Header「${k}」为通用 SDK/鉴权请求头，禁止用于客户端过滤规则。`
      return
    }
    cleanHeaders.push({ key: k, value: v })
  }
  if (paths.length + uaPrefixes.length + originators.length + cleanQuery.length + cleanHeaders.length === 0) {
    errorMessage.value = '请至少配置 1 项有效的客户端识别条件（UA 前缀、Originator、专用路径、Query 或自定义 Header）。'
    return
  }

  submitting.value = true
  const payload = {
    code: form.code.trim(),
    name: form.name.trim(),
    description: form.description.trim(),
    enabled: form.enabled,
    priority: Number(form.priority) || 0,
    ...(props.profile ? { revision: props.profile.revision } : {}),
    match_rules: {
      paths,
      query_params: cleanQuery,
      user_agent_prefixes: uaPrefixes,
      originator_values: originators,
      header_equals: cleanHeaders,
    },
    filter_policy: {
      allowed_capabilities: allowedCapabilities.value,
      allowed_protocols: allowedProtocols.value,
      model_include_patterns: parseLines(includePatternsText.value),
      model_exclude_patterns: parseLines(excludePatternsText.value),
      response_format: responseFormat.value,
    },
  }
  try {
    const saved = props.profile
      ? await virtualBundlesAPI.updateClientProfile(props.profile.id, payload)
      : await virtualBundlesAPI.createClientProfile(payload)
    emit('saved', saved)
  } catch (err: any) {
    const reason = err?.response?.data?.reason || err?.reason
    if (reason === 'BUNDLE_CONCURRENT_MODIFICATION') {
      errorMessage.value = t('admin.bundles.editor.conflictError')
    } else {
      errorMessage.value = err?.response?.data?.message || err?.message || 'Failed to save client rule'
    }
  } finally {
    submitting.value = false
  }
}
</script>
