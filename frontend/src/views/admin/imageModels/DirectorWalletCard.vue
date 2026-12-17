<template>
  <section class="card overflow-hidden" aria-label="AI 导演内部钱包通道">
    <div
      class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-200 px-5 py-4 dark:border-dark-600"
    >
      <div class="space-y-0.5">
        <div class="flex flex-wrap items-center gap-2">
          <h2 class="text-base font-semibold text-gray-900 dark:text-gray-100">
            AI 导演内部钱包直连通道（Web + CLI 共用）
          </h2>
          <span
            v-if="!loading && preview?.ready"
            class="inline-flex items-center rounded-md bg-emerald-50 px-2 py-0.5 text-xs font-medium text-emerald-700 dark:bg-emerald-900/25 dark:text-emerald-300"
          >
            已启用 · 默认 {{ preview.default_model }} · {{ formatRate(preview.rate_multiplier ?? 1) }}
          </span>
          <span
            v-else-if="!loading && savedConfig?.enabled"
            class="inline-flex items-center rounded-md bg-amber-50 px-2 py-0.5 text-xs font-medium text-amber-700 dark:bg-amber-900/25 dark:text-amber-300"
          >
            已开启但通道暂不可用
          </span>
          <span
            v-else-if="!loading"
            class="inline-flex items-center rounded-md bg-gray-100 px-2 py-0.5 text-xs font-medium text-gray-600 dark:bg-dark-700 dark:text-gray-300"
          >
            未启用（Web 仍沿用下方分组策略）
          </span>
        </div>
        <p class="text-xs text-gray-500 dark:text-gray-400">
          免新建公用分组、免用户配置 API Key；实时同步参考分组倍率，强制仅扣<strong>永久余额</strong>，可选用未绑定任何公开分组的 OpenAI API-Key 赠金账号。
        </p>
      </div>
      <button
        type="button"
        class="btn btn-secondary btn-sm"
        :disabled="loading || saving"
        @click="load()"
      >
        刷新
      </button>
    </div>

    <div
      v-if="saveMessage"
      role="status"
      class="flex flex-wrap items-center justify-between gap-2 border-b border-emerald-200 bg-emerald-50 px-5 py-2.5 text-xs text-emerald-800 dark:border-emerald-800/50 dark:bg-emerald-900/20 dark:text-emerald-200"
    >
      <span>{{ saveMessage }}</span>
      <button type="button" class="underline" @click="saveMessage = ''">知道了</button>
    </div>

    <div
      v-if="saveError"
      role="alert"
      class="flex flex-wrap items-center justify-between gap-2 border-b border-red-200 bg-red-50 px-5 py-2.5 text-xs text-red-700 dark:border-red-800/50 dark:bg-red-900/20 dark:text-red-300"
    >
      <span>{{ saveError }}</span>
      <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="load()">
        重新加载
      </button>
    </div>

    <p v-if="loading" role="status" class="p-6 text-center text-sm text-gray-500 dark:text-gray-400">
      正在加载 AI 导演内部钱包配置...
    </p>

    <div
      v-else-if="loadError"
      role="alert"
      class="m-4 rounded-lg border border-amber-200 bg-amber-50 px-4 py-3 text-xs text-amber-800 dark:border-amber-800/50 dark:bg-amber-900/20 dark:text-amber-200"
    >
      {{ loadError }}
    </div>

    <div v-else class="space-y-4 p-5">
      <!-- 开关与参考分组 -->
      <div class="grid gap-4 md:grid-cols-3">
        <label
          class="flex cursor-pointer items-center justify-between rounded-xl border border-gray-200 px-4 py-3 dark:border-dark-600"
        >
          <div>
            <div class="text-sm font-medium text-gray-900 dark:text-gray-100">启用内部钱包通道</div>
            <div class="text-xs text-gray-500 dark:text-gray-400">
              开启后 Web 与 CLI AI 导演统一切入直连通道
            </div>
          </div>
          <input
            v-model="draftEnabled"
            type="checkbox"
            class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500"
            :disabled="saving"
          />
        </label>

        <div class="space-y-1">
          <label class="block text-xs font-medium text-gray-700 dark:text-gray-300">
            定价参考分组（自动同步倍率）
          </label>
          <select
            v-model.number="draftPricingGroupId"
            class="input w-full text-sm"
            :disabled="saving"
          >
            <option :value="0">请选择按量（standard）参考分组</option>
            <option v-for="g in pricingGroups" :key="g.id" :value="g.id">
              #{{ g.id }} · {{ g.name }}（{{ formatRate(g.rate_multiplier) }}）
            </option>
          </select>
        </div>

        <div class="space-y-1">
          <label class="block text-xs font-medium text-gray-700 dark:text-gray-300">
            默认模型（推荐留空自动用最新旗舰）
          </label>
          <select v-model="draftDefaultModel" class="input w-full text-sm" :disabled="saving">
            <option value="">自动选用最新旗舰模型（推荐）</option>
            <option v-for="m in selectableModels" :key="m" :value="m">
              {{ m }}
            </option>
          </select>
        </div>
      </div>

      <!-- 内部 OpenAI API-Key 账号选择 -->
      <div class="space-y-2">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="text-xs font-medium text-gray-700 dark:text-gray-300">
            内部执行账号池（仅 OpenAI API Key 账号，支持完全未绑定任何公开分组的专用账号）
          </span>
          <span class="text-xs text-gray-500 dark:text-gray-400">
            已选 {{ draftAccountIds.length }} 个账号
          </span>
        </div>
        <div
          v-if="!candidateAccounts.length"
          class="rounded-lg border border-dashed border-gray-300 px-4 py-3 text-xs text-gray-500 dark:border-dark-600 dark:text-gray-400"
        >
          当前暂无可用的 OpenAI API Key 账号，请先在「账号管理」创建 OpenAI API Key 账号（可不绑定任何分组）。
        </div>
        <div v-else class="grid gap-2 sm:grid-cols-2">
          <label
            v-for="acct in candidateAccounts"
            :key="acct.id"
            class="flex cursor-pointer items-start gap-2.5 rounded-xl border px-3 py-2.5 text-xs transition-colors"
            :class="
              draftAccountIds.includes(acct.id)
                ? 'border-primary-300 bg-primary-50/50 dark:border-primary-700/70 dark:bg-primary-900/20'
                : 'border-gray-200 hover:border-gray-300 dark:border-dark-600'
            "
          >
            <input
              type="checkbox"
              class="mt-0.5 h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500"
              :checked="draftAccountIds.includes(acct.id)"
              :disabled="saving"
              @change="toggleAccount(acct.id)"
            />
            <div class="min-w-0 flex-1 space-y-1">
              <div class="flex flex-wrap items-center gap-1.5">
                <span class="font-medium text-gray-900 dark:text-gray-100">
                  #{{ acct.id }} {{ acct.name }}
                </span>
                <span
                  v-if="acct.ungrouped"
                  class="rounded bg-teal-50 px-1.5 py-0.5 text-[10px] font-medium text-teal-700 dark:bg-teal-900/30 dark:text-teal-300"
                >
                  未绑公开分组（隔离）
                </span>
                <span
                  v-else
                  class="rounded bg-gray-100 px-1.5 py-0.5 text-[10px] text-gray-600 dark:bg-dark-700 dark:text-gray-300"
                >
                  已绑 {{ acct.group_ids.length }} 个分组
                </span>
                <span class="text-[10px] text-gray-400">P{{ acct.priority }}</span>
              </div>
              <div class="truncate text-[11px] text-gray-500 dark:text-gray-400">
                可用文本模型（{{ acct.supported_models.length }}）：
                {{ acct.supported_models.slice(0, 6).join(', ') || '按账号默认' }}
              </div>
            </div>
          </label>
        </div>
      </div>

      <!-- 实时预览 + 保存条 -->
      <div
        class="flex flex-wrap items-center justify-between gap-3 rounded-xl bg-gray-50 px-4 py-3 text-xs dark:bg-dark-900/40"
      >
        <div class="space-y-0.5 text-gray-600 dark:text-gray-300">
          <template v-if="preview?.ready">
            <div>
              当前生效：默认 <strong>{{ preview.default_model }}</strong>，共开放
              <strong>{{ preview.models.length }}</strong> 个模型，同步参考分组「{{
                preview.pricing_group_name
              }}」<strong>{{ formatRate(preview.rate_multiplier ?? 1) }}</strong>，仅扣永久余额。
            </div>
          </template>
          <template v-else-if="preview?.error">
            <div class="text-amber-700 dark:text-amber-300">预览状态：{{ preview.error }}</div>
          </template>
          <template v-else>
            <div>
              留空模型白名单时，自动向用户开放所选账号支持的全部通用文本模型（自动过滤 Codex/生图/TTS）。
            </div>
          </template>
        </div>

        <div class="flex items-center gap-2">
          <button
            v-if="dirty"
            type="button"
            class="btn btn-secondary btn-sm"
            :disabled="saving"
            @click="resetDraft"
          >
            还原
          </button>
          <button
            type="button"
            class="btn btn-primary btn-sm"
            :disabled="saving || !dirty"
            @click="save"
          >
            {{ saving ? '保存中...' : '保存内部钱包配置' }}
          </button>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  getAdminDirectorWallet,
  updateAdminDirectorWallet,
  type AdminDirectorWalletAccountOption,
  type AdminDirectorWalletConfig,
  type AdminDirectorWalletPreview,
  type AdminDirectorWalletPricingGroup,
} from '@/api/admin/directorModels'
import { extractApiErrorMessage } from '@/utils/apiError'

const loading = ref(true)
const saving = ref(false)
const loadError = ref('')
const saveError = ref('')
const saveMessage = ref('')

const savedConfig = ref<AdminDirectorWalletConfig | null>(null)
const pricingGroups = ref<AdminDirectorWalletPricingGroup[]>([])
const candidateAccounts = ref<AdminDirectorWalletAccountOption[]>([])
const preview = ref<AdminDirectorWalletPreview | null>(null)

const draftEnabled = ref(false)
const draftPricingGroupId = ref(0)
const draftAccountIds = ref<number[]>([])
const draftDefaultModel = ref('')
const draftModels = ref<string[]>([])

const selectableModels = computed(() => {
  const set = new Set<string>()
  for (const acct of candidateAccounts.value) {
    if (draftAccountIds.value.length > 0 && !draftAccountIds.value.includes(acct.id)) continue
    for (const m of acct.supported_models) {
      set.add(m)
    }
  }
  if (draftDefaultModel.value) set.add(draftDefaultModel.value)
  return Array.from(set).sort()
})

function buildDraftConfig(): AdminDirectorWalletConfig {
  return {
    enabled: draftEnabled.value,
    pricing_group_id: draftPricingGroupId.value || 0,
    account_ids: [...draftAccountIds.value].sort((a, b) => a - b),
    default_model: draftDefaultModel.value.trim(),
    models: [...draftModels.value],
  }
}

const dirty = computed(() => {
  if (!savedConfig.value) return false
  const cur = buildDraftConfig()
  const base: AdminDirectorWalletConfig = {
    enabled: savedConfig.value.enabled,
    pricing_group_id: savedConfig.value.pricing_group_id || 0,
    account_ids: [...(savedConfig.value.account_ids ?? [])].sort((a, b) => a - b),
    default_model: (savedConfig.value.default_model ?? '').trim(),
    models: [...(savedConfig.value.models ?? [])],
  }
  return JSON.stringify(cur) !== JSON.stringify(base)
})

function applyResponse(res: {
  config: AdminDirectorWalletConfig
  pricing_groups: AdminDirectorWalletPricingGroup[]
  candidate_accounts: AdminDirectorWalletAccountOption[]
  resolved_preview: AdminDirectorWalletPreview
}) {
  savedConfig.value = res.config
  pricingGroups.value = res.pricing_groups ?? []
  candidateAccounts.value = res.candidate_accounts ?? []
  preview.value = res.resolved_preview ?? null
  resetDraft()
}

function resetDraft() {
  if (!savedConfig.value) return
  draftEnabled.value = Boolean(savedConfig.value.enabled)
  draftPricingGroupId.value = savedConfig.value.pricing_group_id || 0
  draftAccountIds.value = [...(savedConfig.value.account_ids ?? [])]
  draftDefaultModel.value = savedConfig.value.default_model ?? ''
  draftModels.value = [...(savedConfig.value.models ?? [])]
}

function toggleAccount(id: number) {
  if (draftAccountIds.value.includes(id)) {
    draftAccountIds.value = draftAccountIds.value.filter(x => x !== id)
  } else {
    draftAccountIds.value = [...draftAccountIds.value, id].sort((a, b) => a - b)
  }
}

function formatRate(rate: number): string {
  const n = Number(rate)
  if (!Number.isFinite(n) || n <= 0) return '1x'
  return `${Number(n.toFixed(4))}x`
}

async function load() {
  loading.value = true
  loadError.value = ''
  saveError.value = ''
  try {
    if (typeof getAdminDirectorWallet !== 'function') {
      loading.value = false
      return
    }
    const res = await getAdminDirectorWallet()
    applyResponse(res)
  } catch (err) {
    loadError.value = extractApiErrorMessage(err, '加载 AI 导演内部钱包配置失败。')
  } finally {
    loading.value = false
  }
}

async function save() {
  if (!savedConfig.value || saving.value) return
  saving.value = true
  saveError.value = ''
  saveMessage.value = ''
  try {
    const next = buildDraftConfig()
    if (next.enabled && (!next.pricing_group_id || next.account_ids.length === 0)) {
      saveError.value = '启用内部钱包通道时，请先选择定价参考分组并至少勾选 1 个内部执行账号。'
      return
    }
    const res = await updateAdminDirectorWallet({
      expected: savedConfig.value,
      config: next,
    })
    applyResponse(res)
    saveMessage.value = res.config.enabled
      ? `已保存并启用 AI 导演内部钱包通道（默认模型：${res.resolved_preview.default_model || '自动最新'}）。`
      : '已保存 AI 导演内部钱包配置（当前已停用）。'
  } catch (err) {
    saveError.value = extractApiErrorMessage(err, '保存 AI 导演内部钱包配置失败，请重试。')
  } finally {
    saving.value = false
  }
}

onMounted(() => {
  void load()
})
</script>
