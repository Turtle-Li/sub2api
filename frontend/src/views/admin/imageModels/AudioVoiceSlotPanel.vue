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
          <p class="text-xs text-gray-500 dark:text-gray-400">当前声纹录入单价</p>
          <p data-testid="summary-price" class="mt-1.5 text-2xl font-semibold tabular-nums text-gray-900 dark:text-white">
            {{ formatPrice(snapshot.config.voice_enrollment_price, snapshot.config.voice_enrollment_currency) }}
          </p>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            强制永久余额扣费（禁用赠金）
          </p>
        </div>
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
import { computed, onMounted, ref } from 'vue'
import {
  audioStudioAdminAPI,
  type AudioAccountVoiceSlot,
  type AudioSlotStatusLevel,
  type AudioStudioWalletSnapshot,
  type AudioVoiceSlotsSummary
} from '@/api/admin/audioStudio'

const loading = ref(false)
const error = ref('')
const snapshot = ref<AudioStudioWalletSnapshot | null>(null)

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
