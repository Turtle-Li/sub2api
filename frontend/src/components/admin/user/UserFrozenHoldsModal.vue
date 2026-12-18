<template>
  <BaseDialog
    :show="show"
    :title="dialogTitle"
    width="extra-wide"
    @close="$emit('close')"
  >
    <div v-if="user" class="space-y-4">
      <!-- Top Summary Metrics -->
      <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-3 dark:border-dark-700 dark:bg-dark-800/60">
          <div class="text-xs text-gray-500 dark:text-dark-400">可用余额</div>
          <div class="mt-1 font-mono text-lg font-semibold text-gray-900 dark:text-white tabular-nums">
            {{ formatMoney(report?.balance ?? user.balance ?? 0) }}
          </div>
        </div>
        <div class="rounded-xl border border-amber-200 bg-amber-50/70 p-3 dark:border-amber-800/60 dark:bg-amber-950/25">
          <div class="text-xs text-amber-700 dark:text-amber-300">当前冻结金额</div>
          <div class="mt-1 font-mono text-lg font-semibold text-amber-800 dark:text-amber-200 tabular-nums">
            {{ formatMoney(report?.frozen_balance ?? user.frozen_balance ?? 0) }}
          </div>
        </div>
        <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-3 dark:border-dark-700 dark:bg-dark-800/60">
          <div class="text-xs text-gray-500 dark:text-dark-400">已追踪任务占用</div>
          <div class="mt-1 font-mono text-lg font-semibold text-gray-900 dark:text-white tabular-nums">
            {{ formatMoney(report?.tracked_hold_total ?? 0) }}
          </div>
        </div>
        <div class="rounded-xl border border-violet-200 bg-violet-50/70 p-3 dark:border-violet-800/50 dark:bg-violet-950/25">
          <div class="text-xs text-violet-700 dark:text-violet-300">无主残留差额</div>
          <div class="mt-1 font-mono text-lg font-semibold text-violet-800 dark:text-violet-200 tabular-nums">
            {{ formatMoney(report?.orphan_frozen_balance ?? 0) }}
          </div>
        </div>
      </div>

      <!-- Reason Input -->
      <div class="rounded-xl border border-gray-200 bg-white p-3.5 dark:border-dark-700 dark:bg-dark-800/50">
        <label class="block text-xs font-medium text-gray-700 dark:text-gray-300">
          操作说明（写入审计日志，释放前必填）
        </label>
        <input
          v-model="reason"
          type="text"
          maxlength="300"
          placeholder="例如：上游确认未生成成片 / 历史超时冻结人工核查释放"
          class="input mt-1.5 w-full text-sm"
        />
      </div>

      <!-- Loading -->
      <div v-if="loading" class="flex items-center justify-center py-10 text-sm text-gray-500 dark:text-dark-400">
        正在核查全部视频、生图、BGM 与退款账本...
      </div>

      <!-- Error -->
      <div
        v-else-if="loadError"
        class="rounded-xl border border-red-200 bg-red-50 p-3.5 text-sm text-red-700 dark:border-red-900/50 dark:bg-red-950/30 dark:text-red-300"
      >
        {{ loadError }}
      </div>

      <template v-else-if="report">
        <!-- Orphan Residual Reconciliation Banner -->
        <div
          v-if="report.orphan_frozen_balance > 0"
          class="flex flex-col gap-3 rounded-xl border border-amber-300/80 bg-amber-50/80 p-4 dark:border-amber-700/60 dark:bg-amber-950/30 sm:flex-row sm:items-center sm:justify-between"
        >
          <div class="space-y-1">
            <div class="text-sm font-semibold text-amber-900 dark:text-amber-200">
              检测到历史无主冻结差额：{{ formatMoney(report.orphan_frozen_balance) }}
            </div>
            <p class="text-xs leading-relaxed text-amber-800/90 dark:text-amber-300/85">
              已扣除全部活跃/复核任务与退款保护资金（{{ formatMoney(report.wallet_frozen_paid) }}）后，仍多出上述冻结余额。可选择退回可用余额，或确认历史已消费直接核销冻结。
            </p>
          </div>
          <div class="flex shrink-0 flex-wrap gap-2">
            <button
              type="button"
              class="btn btn-primary btn-sm"
              :disabled="submittingKey !== null"
              @click="handleRelease('orphan_residual', '', 'release_to_balance', report.orphan_frozen_balance)"
            >
              {{ submittingKey === 'orphan_residual:release_to_balance' ? '释放中...' : '退回可用余额' }}
            </button>
            <button
              type="button"
              class="btn btn-secondary btn-sm"
              :disabled="submittingKey !== null"
              @click="handleRelease('orphan_residual', '', 'confirm_captured', report.orphan_frozen_balance)"
            >
              {{ submittingKey === 'orphan_residual:confirm_captured' ? '处理中...' : '仅核销冻结' }}
            </button>
          </div>
        </div>

        <!-- Tracked Ledger Items -->
        <div v-if="report.items.length === 0" class="rounded-xl border border-dashed border-gray-200 py-8 text-center text-sm text-gray-500 dark:border-dark-700 dark:text-dark-400">
          未发现未完结的视频、批量生图、BGM 或退款预占记录。
        </div>

        <div v-else class="overflow-x-auto rounded-xl border border-gray-200 dark:border-dark-700">
          <table class="min-w-full divide-y divide-gray-200 text-left text-xs dark:divide-dark-700">
            <thead class="bg-gray-50 text-gray-600 dark:bg-dark-800 dark:text-dark-300">
              <tr>
                <th class="px-3.5 py-2.5 font-medium">来源账本</th>
                <th class="px-3.5 py-2.5 font-medium">任务 / 模型</th>
                <th class="px-3.5 py-2.5 font-medium">状态</th>
                <th class="px-3.5 py-2.5 font-medium">冻结金额</th>
                <th class="px-3.5 py-2.5 font-medium">时间</th>
                <th class="px-3.5 py-2.5 text-right font-medium">处理</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 bg-white dark:divide-dark-700/70 dark:bg-dark-900/40">
              <tr v-for="item in report.items" :key="`${item.source}:${item.record_id}`">
                <td class="whitespace-nowrap px-3.5 py-3 font-medium text-gray-900 dark:text-white">
                  {{ formatSourceLabel(item.source) }}
                </td>
                <td class="px-3.5 py-3">
                  <div class="font-mono text-[11px] text-gray-700 dark:text-gray-200">
                    {{ item.public_id || item.record_id }}
                  </div>
                  <div class="mt-0.5 text-[11px] text-gray-500 dark:text-dark-400">
                    {{ item.model || '-' }}
                    <span v-if="item.review_reason" class="ml-1 text-amber-600 dark:text-amber-300">
                      · {{ item.review_reason }}
                    </span>
                  </div>
                  <div
                    v-if="item.delivery_phase || item.failure_code || (item.archive_attempts ?? 0) > 0 || item.upstream_succeeded_at"
                    class="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-gray-500 dark:text-dark-400"
                  >
                    <span
                      v-if="item.delivery_phase"
                      class="rounded bg-blue-50 px-1.5 py-0.5 font-medium text-blue-700 dark:bg-blue-950/40 dark:text-blue-300"
                    >
                      {{ formatDeliveryPhase(item.delivery_phase) }}
                    </span>
                    <span v-if="item.failure_code" class="font-mono text-rose-600 dark:text-rose-300">
                      {{ item.failure_code }}
                    </span>
                    <span v-if="(item.archive_attempts ?? 0) > 0">
                      归档尝试 {{ item.archive_attempts }} 次
                    </span>
                    <span
                      v-if="item.upstream_succeeded_at"
                      :class="isSourceExpiringSoon(item.upstream_succeeded_at) ? 'font-medium text-rose-600 dark:text-rose-300' : ''"
                    >
                      上游成功 {{ formatDateTime(item.upstream_succeeded_at) }}{{ isSourceExpiringSoon(item.upstream_succeeded_at) ? '（临近源片过期）' : '' }}
                    </span>
                  </div>
                </td>
                <td class="whitespace-nowrap px-3.5 py-3">
                  <span
                    class="inline-flex rounded-full px-2 py-0.5 text-[11px] font-medium"
                    :class="
                      item.state === 'review'
                        ? 'bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-200'
                        : 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-300'
                    "
                  >
                    {{ item.state }}
                  </span>
                </td>
                <td class="whitespace-nowrap px-3.5 py-3 font-mono font-semibold text-gray-900 dark:text-white tabular-nums">
                  {{ formatMoney(item.hold_amount) }}
                </td>
                <td class="whitespace-nowrap px-3.5 py-3 text-gray-500 dark:text-dark-400">
                  {{ formatDateTime(item.created_at) }}
                </td>
                <td class="whitespace-nowrap px-3.5 py-3 text-right">
                  <div v-if="item.allow_retry_archive || item.releasable" class="inline-flex flex-wrap items-center justify-end gap-1.5">
                    <button
                      v-if="item.allow_retry_archive"
                      type="button"
                      class="rounded-lg bg-blue-600 px-2.5 py-1 text-[11px] font-medium text-white transition-colors hover:bg-blue-700 disabled:opacity-50"
                      :disabled="submittingKey !== null"
                      @click="handleRetryArchive(item)"
                    >
                      {{ submittingKey === `${item.source}:${item.record_id}:retry_archive` ? '入队中...' : '重新归档' }}
                    </button>
                    <button
                      v-if="item.releasable"
                      type="button"
                      class="rounded-lg px-2.5 py-1 text-[11px] font-medium text-white transition-colors disabled:opacity-50"
                      :class="
                        requiresUnrecoverableConfirm(item)
                          ? 'bg-rose-600 hover:bg-rose-700'
                          : 'bg-emerald-600 hover:bg-emerald-700'
                      "
                      :disabled="submittingKey !== null"
                      @click="handleRelease(item.source, item.record_id, 'release_to_balance', item.hold_amount, item)"
                    >
                      {{
                        submittingKey === `${item.source}:${item.record_id}:release_to_balance`
                          ? '释放中...'
                          : requiresUnrecoverableConfirm(item)
                            ? '确认丢失并退款'
                            : '退回余额'
                      }}
                    </button>
                    <button
                      v-if="
                        item.releasable &&
                        (item.allow_confirm_captured ||
                          (item.source !== 'cli_team_sync' &&
                            (item.native_id || item.source === 'canvas_bgm_jobs')))
                      "
                      type="button"
                      class="rounded-lg border border-gray-300 px-2.5 py-1 text-[11px] font-medium text-gray-700 transition-colors hover:bg-gray-100 disabled:opacity-50 dark:border-dark-600 dark:text-gray-200 dark:hover:bg-dark-700"
                      :disabled="submittingKey !== null"
                      @click="handleRelease(item.source, item.record_id, 'confirm_captured', item.hold_amount, item)"
                    >
                      {{ submittingKey === `${item.source}:${item.record_id}:confirm_captured` ? '处理中...' : '确认已扣' }}
                    </button>
                  </div>
                  <span v-else class="text-[11px] text-gray-400 dark:text-dark-400" :title="item.block_reason">
                    {{ item.block_reason || '受保护不可直接释放' }}
                  </span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>
    </div>

    <template #footer>
      <div class="flex items-center justify-between gap-3">
        <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="loadReport">
          刷新诊断
        </button>
        <button type="button" class="btn btn-secondary btn-sm" @click="$emit('close')">
          关闭
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { adminAPI } from '@/api/admin'
import type { FrozenHoldItem, UserFrozenHoldsReport } from '@/api/admin/users'
import type { AdminUser } from '@/types'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { formatDateTime } from '@/utils/format'

const props = defineProps<{
  show: boolean
  user: AdminUser | null
}>()

const emit = defineEmits<{
  close: []
  updated: []
}>()

const appStore = useAppStore()
const authStore = useAuthStore()

const loading = ref(false)
const loadError = ref('')
const report = ref<UserFrozenHoldsReport | null>(null)
const reason = ref('历史异常任务人工核查释放冻结金额')
const submittingKey = ref<string | null>(null)

const dialogTitle = computed(() =>
  props.user ? `冻结金额诊断与释放 · ${props.user.email}` : '冻结金额诊断与释放'
)

function formatMoney(v: number): string {
  if (!Number.isFinite(v)) return '$0.00'
  return `$${v.toFixed(2)}`
}

function formatSourceLabel(source: string): string {
  const labels: Record<string, string> = {
    cc_video_jobs: '视频账本 (CC/Seedance)',
    goodput_video_jobs: '视频账本 (GoodPut)',
    workbuddy_video_jobs: '视频账本 (WorkBuddy)',
    hiapi_video_jobs: '视频账本 (HiAPI)',
    muse_studio_video_jobs: '视频账本 (Muse)',
    batch_image_jobs: '批量生图任务',
    canvas_bgm_jobs: '画布 BGM 任务',
    payment_wallet_fundings: '支付退款预占',
    orphan_residual: '无主残留差额',
  }
  return labels[source] || source
}

async function loadReport() {
  if (!props.user) return
  loading.value = true
  loadError.value = ''
  try {
    report.value = await adminAPI.users.getFrozenHolds(props.user.id)
  } catch (err: any) {
    loadError.value = err?.response?.data?.message || err?.message || '读取冻结余额明细失败'
  } finally {
    loading.value = false
  }
}

function formatDeliveryPhase(phase: string): string {
  const labels: Record<string, string> = {
    archiving: '归档中',
    archived: '已归档待结算',
    delivery_failed: '归档挂起',
  }
  return labels[phase] || phase
}

function isSourceExpiringSoon(succeededAt?: string): boolean {
  if (!succeededAt) return false
  const ts = Date.parse(succeededAt)
  return Number.isFinite(ts) && Date.now() - ts >= 18 * 60 * 60 * 1000
}

function requiresUnrecoverableConfirm(item?: FrozenHoldItem): boolean {
  return Boolean(item && item.source === 'cc_video_jobs' && item.upstream_succeeded_at)
}

async function handleRetryArchive(item: FrozenHoldItem) {
  if (!props.user) return
  if (
    !window.confirm(
      `确认将任务 ${item.public_id || item.record_id} 重新入队归档（不重新生成、不扣款）？`
    )
  ) {
    return
  }
  const key = `${item.source}:${item.record_id}:retry_archive`
  submittingKey.value = key
  try {
    await adminAPI.users.retryFrozenHoldArchive(props.user.id, {
      source: 'cc_video',
      record_id: item.record_id,
      reason: reason.value.trim() || undefined,
    })
    appStore.showSuccess('已重新入队归档（202），后台正在拉取或结算，请稍后刷新查看状态')
    await loadReport()
    emit('updated')
  } catch (err: any) {
    appStore.showError(err?.response?.data?.message || err?.message || '重新入队归档失败，请先刷新状态')
    await loadReport()
  } finally {
    submittingKey.value = null
  }
}

async function handleRelease(
  source: string,
  recordId: string,
  action: 'release_to_balance' | 'confirm_captured',
  amount: number,
  item?: FrozenHoldItem
) {
  if (!props.user) return
  const trimmedReason = reason.value.trim()
  if (trimmedReason.length < 2) {
    appStore.showError('请先填写至少 2 个字的操作说明')
    return
  }
  const confirmUnrecoverable = action === 'release_to_balance' && requiresUnrecoverableConfirm(item)
  const actionLabel = action === 'release_to_balance' ? '释放冻结并退回可用余额' : '确认已消费并核销冻结金额'
  const promptText = confirmUnrecoverable
    ? `【高风险：上游已生成成功，成本已发生】\n确认已人工核实任务 ${item?.public_id || recordId} 的成片永久丢失且无法通过「重新归档」恢复，需退回冻结金额 ${formatMoney(amount)} 至 ${props.user.email} 可用余额？\n此操作将携带不可恢复确认标记写入审计日志。`
    : `确认对 ${props.user.email} 执行「${actionLabel}」（${formatMoney(amount)}）？此操作将写入审计日志。`
  if (!window.confirm(promptText)) {
    return
  }

  const key = recordId ? `${source}:${recordId}:${action}` : `${source}:${action}`
  submittingKey.value = key
  try {
    const res = await adminAPI.users.releaseFrozenHold(props.user.id, {
      source,
      record_id: recordId || undefined,
      action,
      reason: trimmedReason,
      ...(confirmUnrecoverable ? { confirm_unrecoverable: true } : {}),
    })
    appStore.showSuccess(`已处理 ${formatMoney(res.amount)}，当前冻结余额 ${formatMoney(res.frozen_balance)}`)
    await loadReport()
    emit('updated')
    if (authStore.user?.id === props.user.id) {
      await authStore.refreshUser()
    }
  } catch (err: any) {
    appStore.showError(err?.response?.data?.message || err?.message || '释放冻结金额失败')
  } finally {
    submittingKey.value = null
  }
}

watch(
  () => [props.show, props.user?.id],
  ([show, userId]) => {
    if (show && userId) {
      void loadReport()
    } else if (!show) {
      report.value = null
      loadError.value = ''
    }
  },
  { immediate: true }
)
</script>
