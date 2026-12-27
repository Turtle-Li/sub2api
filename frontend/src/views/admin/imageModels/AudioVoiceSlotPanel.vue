<template>
  <section class="space-y-6" aria-labelledby="audio-voice-slots-title" :aria-busy="loading">
    <div class="card p-5 sm:p-6">
      <div class="flex flex-wrap items-start justify-between gap-4">
        <div class="max-w-2xl">
          <h2 id="audio-voice-slots-title" class="text-lg font-semibold text-gray-900 dark:text-white">
            语音与 Qwen 声纹 1000 槽位监控
          </h2>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
            每个阿里云百炼主账号自定义音色上限为 1000 个（含待核对与已就绪占位）。单用户声纹上限按会员等级控制，可在
            <RouterLink to="/admin/membership" class="font-medium text-primary-600 hover:underline dark:text-primary-400">
              会员管理
            </RouterLink>
            调整各等级额度。
          </p>
        </div>
        <button
          data-testid="refresh-audio-slots"
          type="button"
          class="btn btn-secondary shrink-0"
          :disabled="loading"
          @click="load"
        >
          {{ loading ? '刷新中...' : '刷新水位' }}
        </button>
      </div>

      <p
        v-if="error"
        role="alert"
        class="mt-4 rounded-lg bg-red-50 p-3.5 text-sm text-red-700 dark:bg-red-900/20 dark:text-red-300"
      >
        {{ error }}
      </p>

      <div v-if="snapshot" class="mt-5 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-700 dark:bg-dark-900/50">
          <p class="text-xs text-gray-500 dark:text-gray-400">监控中的 DashScope 账号</p>
          <p data-testid="summary-accounts" class="mt-1.5 text-2xl font-semibold tabular-nums text-gray-900 dark:text-white">
            {{ summary.total_accounts }}
          </p>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            钱包分组：{{ snapshot.config.group_id > 0 ? `#${snapshot.config.group_id}` : '未绑定专用钱包分组' }}
          </p>
        </div>

        <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-700 dark:bg-dark-900/50">
          <p class="text-xs text-gray-500 dark:text-gray-400">总声纹槽位占用</p>
          <p data-testid="summary-usage" class="mt-1.5 text-2xl font-semibold tabular-nums text-gray-900 dark:text-white">
            {{ summary.total_used_slots }}
            <span class="text-sm font-normal text-gray-500 dark:text-gray-400">/ {{ summary.total_hard_limit }}</span>
          </p>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            总剩余 {{ Math.max(0, summary.total_hard_limit - summary.total_used_slots) }} 个可用槽位
          </p>
        </div>

        <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-700 dark:bg-dark-900/50">
          <p class="text-xs text-gray-500 dark:text-gray-400">预警 / 已满账号</p>
          <p data-testid="summary-alerts" class="mt-1.5 text-2xl font-semibold tabular-nums">
            <span :class="summary.warning_accounts > 0 ? 'text-amber-600 dark:text-amber-400' : 'text-gray-900 dark:text-white'">
              {{ summary.warning_accounts }}
            </span>
            <span class="mx-1 text-sm font-normal text-gray-400">/</span>
            <span :class="summary.full_accounts > 0 ? 'text-red-600 dark:text-red-400' : 'text-gray-900 dark:text-white'">
              {{ summary.full_accounts }}
            </span>
          </p>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            软水位预警线：{{ summary.soft_limit }} / 1000
          </p>
        </div>

        <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-700 dark:bg-dark-900/50">
          <div class="flex items-center justify-between gap-2">
            <p class="text-xs text-gray-500 dark:text-gray-400">当前声纹录入单价</p>
            <button
              data-testid="edit-voice-pricing-btn"
              type="button"
              class="rounded-md border border-gray-200 bg-white px-2 py-0.5 text-[11px] font-medium text-gray-700 transition hover:border-primary-400 hover:text-primary-600 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-200 dark:hover:border-primary-400"
              @click="openConfigModal"
            >
              调整配置
            </button>
          </div>
          <p data-testid="summary-price" class="mt-1.5 text-2xl font-semibold tabular-nums text-gray-900 dark:text-white">
            {{ formatPrice(snapshot.config.voice_enrollment_price, snapshot.config.voice_enrollment_currency) }}
          </p>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            强制永久余额扣费（禁用赠金）
          </p>
        </div>
      </div>

      <div
        v-if="snapshot"
        class="mt-4 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-gray-200/80 bg-gray-50/60 px-4 py-3 dark:border-dark-700 dark:bg-dark-900/40"
      >
        <div class="flex flex-wrap items-center gap-2 text-xs">
          <span class="font-medium text-gray-700 dark:text-gray-200">AI 音乐（Suno）模型白名单：</span>
          <template v-if="activeBgmAllowlist.length > 0">
            <span
              v-for="modelId in activeBgmAllowlist"
              :key="modelId"
              class="rounded-md bg-amber-50 px-2 py-0.5 font-mono font-medium text-amber-800 dark:bg-amber-900/25 dark:text-amber-300"
            >
              {{ modelId }}
            </span>
          </template>
          <span v-else class="text-gray-500 dark:text-gray-400">
            系统精选默认（仅 suno-v6.1，自动屏蔽旧版与无差价变体）
          </span>
        </div>
        <button
          type="button"
          class="text-xs font-medium text-primary-600 hover:underline dark:text-primary-400"
          @click="openConfigModal"
        >
          管理音乐白名单
        </button>
      </div>
    </div>

    <div
      v-if="showConfigModal"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4"
      role="dialog"
      aria-modal="true"
      aria-labelledby="audio-wallet-config-title"
      @click.self="showConfigModal = false"
    >
      <div class="w-full max-w-md rounded-2xl border border-gray-200 bg-white p-6 shadow-xl dark:border-dark-700 dark:bg-dark-800">
        <div class="flex items-start justify-between gap-3">
          <div>
            <h3 id="audio-wallet-config-title" class="text-base font-semibold text-gray-900 dark:text-white">
              调整声纹录入收费与水位配置
            </h3>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              修改后实时生效于 CLI、API Key 声纹创建与公开模型广场展示（仅支持永久余额扣费）。
            </p>
          </div>
          <button
            type="button"
            class="rounded-lg p-1 text-gray-400 hover:bg-gray-100 hover:text-gray-600 dark:hover:bg-dark-700"
            @click="showConfigModal = false"
          >
            ✕
          </button>
        </div>

        <form class="mt-4 space-y-4" @submit.prevent="saveConfig">
          <div class="grid gap-3 sm:grid-cols-2">
            <div>
              <label class="mb-1 block text-xs font-medium text-gray-700 dark:text-gray-300">
                声纹录入单价（/ 次）
              </label>
              <input
                v-model.number="configForm.voice_enrollment_price"
                data-testid="input-voice-enrollment-price"
                type="number"
                min="0"
                step="0.01"
                required
                class="input w-full font-mono tabular-nums"
                placeholder="0.50"
              />
            </div>
            <div>
              <label class="mb-1 block text-xs font-medium text-gray-700 dark:text-gray-300">
                计价币种
              </label>
              <select
                v-model="configForm.voice_enrollment_currency"
                data-testid="select-voice-enrollment-currency"
                class="input w-full"
              >
                <option value="CNY">CNY (¥)</option>
                <option value="USD">USD ($)</option>
              </select>
            </div>
          </div>

          <div>
            <label class="mb-1 block text-xs font-medium text-gray-700 dark:text-gray-300">
              单账号软水位预警线（1–1000）
            </label>
            <input
              v-model.number="configForm.account_voice_soft_limit"
              data-testid="input-voice-soft-limit"
              type="number"
              min="1"
              max="1000"
              required
              class="input w-full font-mono tabular-nums"
            />
            <p class="mt-1 text-[11px] text-gray-400 dark:text-gray-500">
              达到软水位线后不再往该账号调度新声纹，上限为阿里云百炼单账号 1000 槽位。
            </p>
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-medium text-gray-700 dark:text-gray-300">
              AI 音乐（Suno）模型白名单（选填，留空默认仅开放 suno-v6.1）
            </label>
            <div class="mb-2 flex flex-wrap gap-1.5">
              <button
                v-for="preset in bgmWhitelistPresets"
                :key="preset.id"
                type="button"
                class="rounded-md border px-2 py-1 text-[11px] font-medium transition"
                :class="
                  parsedBgmAllowlist.includes(preset.id)
                    ? 'border-amber-400 bg-amber-50 text-amber-800 dark:border-amber-500/60 dark:bg-amber-900/30 dark:text-amber-300'
                    : 'border-gray-200 bg-white text-gray-600 hover:border-gray-300 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-300'
                "
                @click="toggleBgmPreset(preset.id)"
              >
                {{ preset.label }}
              </button>
            </div>
            <input
              v-model="configForm.bgm_allowed_models_text"
              data-testid="input-bgm-allowed-models"
              type="text"
              class="input w-full font-mono text-xs"
              placeholder="逗号分隔，例如：suno-v6.1（留空默认仅开放 Suno V6.1）"
            />
            <p class="mt-1 text-[11px] text-gray-400 dark:text-gray-500">
              上游 Kie 账号开启「所有模型允许」时，此处白名单会实时控制音频工坊、模型广场与 CLI 的可选模型列表。
            </p>
          </div>

          <p
            v-if="saveError"
            role="alert"
            class="rounded-lg bg-red-50 px-3 py-2 text-xs text-red-700 dark:bg-red-900/25 dark:text-red-300"
          >
            {{ saveError }}
          </p>

          <div class="flex justify-end gap-2 pt-2">
            <button
              type="button"
              class="btn btn-secondary btn-sm"
              :disabled="savingConfig"
              @click="showConfigModal = false"
            >
              取消
            </button>
            <button
              data-testid="save-voice-pricing-btn"
              type="submit"
              class="btn btn-primary btn-sm"
              :disabled="savingConfig"
            >
              {{ savingConfig ? '保存中...' : '保存配置' }}
            </button>
          </div>
        </form>
      </div>
    </div>

    <div class="card overflow-hidden">
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-100 px-5 py-4 dark:border-dark-700 sm:px-6">
        <div>
          <h3 class="text-base font-semibold text-gray-900 dark:text-white">各上游账号声纹槽位水位</h3>
          <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">
            新录入将优先调度至低水位账号；若不同凭据共用同一阿里云主账号，请留意总和上限 1000。
          </p>
        </div>
        <span class="text-xs text-gray-500 dark:text-gray-400">按账号 ID 排序</span>
      </div>

      <div class="p-5 sm:p-6">
        <p v-if="loading && !snapshot" role="status" class="py-10 text-center text-sm text-gray-500 dark:text-gray-400">
          正在加载声纹槽位水位...
        </p>
        <p
          v-else-if="slots.length === 0"
          class="rounded-xl border border-dashed border-gray-200 px-4 py-10 text-center text-sm text-gray-500 dark:border-dark-700 dark:text-gray-400"
        >
          当前未检测到已配置的 DashScope / 语音上游账号。
        </p>
        <ul v-else class="divide-y divide-gray-100 dark:divide-dark-700">
          <li
            v-for="item in slots"
            :key="item.account_id"
            :data-account-slot-id="item.account_id"
            class="space-y-3 py-4 first:pt-0 last:pb-0"
          >
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex flex-wrap items-center gap-2">
                <span class="font-medium text-gray-900 dark:text-white">
                  {{ item.account_name || `Account #${item.account_id}` }}
                </span>
                <span class="font-mono text-xs text-gray-500 dark:text-gray-400">#{{ item.account_id }}</span>
                <span
                  v-if="item.in_wallet_pool"
                  class="rounded-md bg-primary-50 px-2 py-0.5 text-xs font-medium text-primary-700 dark:bg-primary-900/20 dark:text-primary-300"
                >
                  钱包路由池
                </span>
                <span
                  v-if="item.status !== 'active' || !item.schedulable"
                  class="rounded-md bg-gray-100 px-2 py-0.5 text-xs text-gray-600 dark:bg-dark-700 dark:text-gray-300"
                >
                  {{ item.status !== 'active' ? `状态：${item.status}` : '暂停调度' }}
                </span>
                <span class="rounded-md px-2 py-0.5 text-xs font-medium" :class="badgeClass(item.status_level)">
                  {{ statusText(item.status_level) }}
                </span>
              </div>
              <div class="text-right text-sm tabular-nums">
                <span class="font-semibold text-gray-900 dark:text-white">{{ item.used_slots }}</span>
                <span class="text-gray-500 dark:text-gray-400"> / {{ item.hard_limit }}</span>
                <span class="ml-2 text-xs text-gray-500 dark:text-gray-400">
                  ({{ percent(item.used_slots, item.hard_limit) }}%)
                </span>
              </div>
            </div>

            <div class="h-2.5 w-full overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700">
              <div
                class="h-full rounded-full transition-all"
                :class="barClass(item.status_level)"
                :style="{ width: `${Math.min(100, (item.used_slots / Math.max(1, item.hard_limit)) * 100)}%` }"
              />
            </div>

            <div class="flex flex-wrap justify-between gap-2 text-xs text-gray-500 dark:text-gray-400">
              <span>平台：{{ item.platform }}</span>
              <span>
                软水位线：{{ item.soft_limit }} · 剩余可用：{{ Math.max(0, item.hard_limit - item.used_slots) }}
              </span>
            </div>
          </li>
        </ul>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import {
  audioStudioAdminAPI,
  type AudioAccountVoiceSlot,
  type AudioSlotStatusLevel,
  type AudioStudioWalletConfig,
  type AudioStudioWalletSnapshot,
  type AudioVoiceSlotsSummary
} from '@/api/admin/audioStudio'

const loading = ref(false)
const error = ref('')
const snapshot = ref<AudioStudioWalletSnapshot | null>(null)
const showConfigModal = ref(false)
const savingConfig = ref(false)
const saveError = ref('')
const configForm = reactive<{
  voice_enrollment_price: number
  voice_enrollment_currency: 'USD' | 'CNY'
  account_voice_soft_limit: number
  bgm_allowed_models_text: string
}>({
  voice_enrollment_price: 0.5,
  voice_enrollment_currency: 'CNY',
  account_voice_soft_limit: 800,
  bgm_allowed_models_text: ''
})

const bgmWhitelistPresets = [
  { id: 'suno-v6.1', label: 'Suno V6.1（旗舰）' },
  { id: 'suno-v6.1-wild', label: 'Suno V6.1 Wild（创意）' },
  { id: 'suno-v6', label: 'Suno V6（旧版）' }
] as const

const activeBgmAllowlist = computed<string[]>(() => snapshot.value?.config.bgm_allowed_models ?? [])

const parsedBgmAllowlist = computed<string[]>(() => parseBgmAllowlistText(configForm.bgm_allowed_models_text))

function parseBgmAllowlistText(raw: string): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const token of raw.split(/[\s,，;；]+/)) {
    const id = token.trim().toLowerCase()
    if (!id || seen.has(id)) continue
    seen.add(id)
    out.push(id)
  }
  return out
}

function toggleBgmPreset(id: string): void {
  const cur = parsedBgmAllowlist.value
  const next = cur.includes(id) ? cur.filter(item => item !== id) : [...cur, id]
  configForm.bgm_allowed_models_text = next.join(', ')
}

const slots = computed<AudioAccountVoiceSlot[]>(() => {
  if (!snapshot.value) return []
  if (Array.isArray(snapshot.value.account_slots) && snapshot.value.account_slots.length > 0) {
    return snapshot.value.account_slots
  }
  const softLimit = snapshot.value.config.account_voice_soft_limit || 800
  return Object.entries(snapshot.value.account_voice_counts ?? {})
    .map(([id, used]) => {
      const accountId = Number(id)
      const level: AudioSlotStatusLevel =
        used >= 1000 ? 'full' : used >= 950 ? 'critical' : used >= softLimit ? 'warning' : 'normal'
      return {
        account_id: accountId,
        account_name: `Account #${accountId}`,
        platform: 'openai',
        status: 'active',
        schedulable: true,
        in_wallet_pool: true,
        used_slots: used,
        soft_limit: softLimit,
        hard_limit: 1000,
        status_level: level
      }
    })
    .sort((a, b) => a.account_id - b.account_id)
})

const summary = computed<AudioVoiceSlotsSummary>(() => {
  if (snapshot.value?.summary) return snapshot.value.summary
  const softLimit = snapshot.value?.config.account_voice_soft_limit || 800
  const list = slots.value
  return {
    total_accounts: list.length,
    total_used_slots: list.reduce((sum, item) => sum + item.used_slots, 0),
    total_hard_limit: list.reduce((sum, item) => sum + item.hard_limit, 0),
    soft_limit: softLimit,
    warning_accounts: list.filter(item => item.status_level === 'warning' || item.status_level === 'critical').length,
    full_accounts: list.filter(item => item.status_level === 'full').length
  }
})

function formatPrice(price: number, currency: string): string {
  const symbol = currency === 'CNY' ? '¥' : '$'
  return `${symbol}${Number(price || 0).toFixed(price > 0 && price < 0.01 ? 4 : 2)} / 次`
}

function percent(used: number, hard: number): string {
  if (hard <= 0) return '0.0'
  return ((used / hard) * 100).toFixed(1)
}

function statusText(level: AudioSlotStatusLevel): string {
  switch (level) {
    case 'full':
      return '已满 (1000)'
    case 'critical':
      return '临近上限'
    case 'warning':
      return '水位预警'
    default:
      return '健康'
  }
}

function badgeClass(level: AudioSlotStatusLevel): string {
  switch (level) {
    case 'full':
      return 'bg-red-100 text-red-700 dark:bg-red-950/50 dark:text-red-300'
    case 'critical':
      return 'bg-orange-100 text-orange-800 dark:bg-orange-950/50 dark:text-orange-300'
    case 'warning':
      return 'bg-amber-100 text-amber-800 dark:bg-amber-950/50 dark:text-amber-300'
    default:
      return 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300'
  }
}

function barClass(level: AudioSlotStatusLevel): string {
  switch (level) {
    case 'full':
      return 'bg-red-500'
    case 'critical':
      return 'bg-orange-500'
    case 'warning':
      return 'bg-amber-500'
    default:
      return 'bg-emerald-500'
  }
}

function openConfigModal(): void {
  if (!snapshot.value) return
  saveError.value = ''
  configForm.voice_enrollment_price = Number(snapshot.value.config.voice_enrollment_price ?? 0)
  configForm.voice_enrollment_currency = snapshot.value.config.voice_enrollment_currency === 'USD' ? 'USD' : 'CNY'
  configForm.account_voice_soft_limit = Number(snapshot.value.config.account_voice_soft_limit || 800)
  configForm.bgm_allowed_models_text = (snapshot.value.config.bgm_allowed_models ?? []).join(', ')
  showConfigModal.value = true
}

async function saveConfig(): Promise<void> {
  if (!snapshot.value || savingConfig.value) return
  saveError.value = ''
  const price = Number(configForm.voice_enrollment_price)
  const softLimit = Math.round(Number(configForm.account_voice_soft_limit))
  if (!Number.isFinite(price) || price < 0) {
    saveError.value = '声纹录入单价须为大于等于 0 的有效数字'
    return
  }
  if (!Number.isFinite(softLimit) || softLimit < 1 || softLimit > 1000) {
    saveError.value = '单账号软水位线须为 1 至 1000 的整数'
    return
  }
  const bgmAllowlist = parseBgmAllowlistText(configForm.bgm_allowed_models_text)
  savingConfig.value = true
  try {
    const expected: AudioStudioWalletConfig = {
      ...snapshot.value.config,
      account_ids: [...(snapshot.value.config.account_ids ?? [])]
    }
    if (snapshot.value.config.bgm_allowed_models?.length) {
      expected.bgm_allowed_models = [...snapshot.value.config.bgm_allowed_models]
    }
    const next: AudioStudioWalletConfig = {
      ...expected,
      voice_enrollment_price: Math.round(price * 1e6) / 1e6,
      voice_enrollment_currency: configForm.voice_enrollment_currency,
      account_voice_soft_limit: softLimit
    }
    if (bgmAllowlist.length > 0) {
      next.bgm_allowed_models = bgmAllowlist
    } else {
      delete next.bgm_allowed_models
    }
    snapshot.value = await audioStudioAdminAPI.updateWallet(expected, next)
    showConfigModal.value = false
  } catch (err) {
    const msg = (err as { message?: unknown } | null)?.message
    saveError.value = typeof msg === 'string' && msg ? msg : '保存声纹配置失败，请刷新后重试'
  } finally {
    savingConfig.value = false
  }
}

async function load(): Promise<void> {
  if (loading.value) return
  loading.value = true
  error.value = ''
  try {
    snapshot.value = await audioStudioAdminAPI.getWallet()
  } catch (err) {
    const msg = (err as { message?: unknown } | null)?.message
    error.value = typeof msg === 'string' && msg ? msg : '未能加载语音声纹槽位数据'
  } finally {
    loading.value = false
  }
}

defineExpose({ reload: load })

onMounted(() => {
  void load()
})
</script>
