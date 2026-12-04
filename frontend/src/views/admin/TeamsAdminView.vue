<template>
  <AppLayout>
    <div class="mx-auto max-w-7xl space-y-6">
      <div class="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 class="text-xl font-semibold text-gray-900 dark:text-white">{{ t('team.admin.title') }}</h1>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('team.admin.subtitle') }}</p>
        </div>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="loadTeams">
          {{ t('team.common.refresh') }}
        </button>
      </div>

      <!-- Teams Table -->
      <div class="rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
        <div class="overflow-x-auto">
          <table class="min-w-full divide-y divide-gray-100 text-sm dark:divide-dark-700">
            <thead class="bg-gray-50/70 text-left text-xs font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
              <tr>
                <th class="px-5 py-3">团队</th>
                <th class="px-4 py-3">Owner UID</th>
                <th class="px-4 py-3">{{ t('team.common.status') }}</th>
                <th class="px-4 py-3 min-w-[210px]">{{ t('team.members.budgetCol') }}</th>
                <th class="px-4 py-3">分组 / 并发 / RPM</th>
                <th class="px-5 py-3 text-right">{{ t('team.common.actions') }}</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
              <tr v-if="loading">
                <td colspan="6" class="px-5 py-8 text-center text-xs text-gray-400">{{ t('common.loading') }}</td>
              </tr>
              <tr v-else-if="teams.length === 0">
                <td colspan="6" class="px-5 py-8 text-center text-xs text-gray-400">{{ t('team.admin.teamListEmpty') }}</td>
              </tr>
              <tr v-for="team in teams" :key="team.id" class="hover:bg-gray-50/60 dark:hover:bg-dark-700/30">
                <td class="px-5 py-3.5">
                  <p class="font-medium text-gray-900 dark:text-white">{{ team.name }}</p>
                  <p class="text-xs font-mono text-gray-500 dark:text-gray-400">#{{ team.id }} · {{ team.slug }}</p>
                </td>
                <td class="px-4 py-3.5 font-mono text-xs text-gray-600 dark:text-gray-300">#{{ team.owner_user_id }}</td>
                <td class="px-4 py-3.5">
                  <span
                    class="inline-flex rounded-full px-2 py-0.5 text-xs font-medium"
                    :class="team.status === 'active'
                      ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300'
                      : team.status === 'suspended'
                        ? 'bg-amber-50 text-amber-700 dark:bg-amber-950/40 dark:text-amber-300'
                        : 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-gray-400'"
                  >
                    {{ t(`team.status.${team.status}`) }}
                  </span>
                </td>
                <td class="px-4 py-3.5 space-y-2">
                  <BudgetProgressBar
                    :label="t('team.common.daily')"
                    :spent="team.daily_spent"
                    :cap="team.daily_budget_cap"
                    :alert-threshold-pct="team.alert_threshold_pct"
                  />
                  <BudgetProgressBar
                    :label="t('team.common.monthly')"
                    :spent="team.monthly_spent"
                    :cap="team.monthly_budget_cap"
                    :alert-threshold-pct="team.alert_threshold_pct"
                  />
                </td>
                <td class="px-4 py-3.5 text-xs text-gray-600 tabular-nums dark:text-gray-300">
                  <div>分组: {{ team.allowed_group_ids?.length ?? 0 }}</div>
                  <div class="mt-0.5 text-gray-400">
                    {{ team.concurrency || '—' }} / {{ team.rpm_limit || t('team.common.unlimited') }}
                  </div>
                </td>
                <td class="px-5 py-3.5 text-right">
                  <div class="inline-flex flex-wrap justify-end gap-1.5">
                    <button type="button" class="btn btn-primary btn-xs" @click="openAdjustModal(team)">
                      {{ t('team.admin.adjustWalletBtn') }}
                    </button>
                    <button type="button" class="btn btn-secondary btn-xs" @click="openGroupsModal(team)">
                      {{ t('team.admin.allowedGroupsBtn') }}
                    </button>
                    <button type="button" class="btn btn-secondary btn-xs" @click="openWalletDrawer(team)">
                      流水
                    </button>
                    <button
                      v-if="team.status !== 'archived'"
                      type="button"
                      class="btn btn-secondary btn-xs"
                      @click="openStatusModal(team)"
                    >
                      {{ t('team.admin.statusBtn') }}
                    </button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- Fast Wallet Top-Up / Adjust Modal (Tailored for Offline Direct Transfers) -->
      <BaseDialog :show="!!adjustTeam" :title="t('team.admin.adjustTitle')" width="normal" @close="adjustTeam = null">
        <form v-if="adjustTeam" id="admin-team-adjust-form" class="space-y-4" @submit.prevent="submitAdjust">
          <div class="rounded-lg bg-gray-50 p-3 text-xs dark:bg-dark-900/60">
            <p class="font-medium text-gray-900 dark:text-white">{{ adjustTeam.name }} (#{{ adjustTeam.id }})</p>
            <p v-if="adjustWalletSnapshot" class="mt-1 tabular-nums text-gray-500 dark:text-gray-400">
              当前余额: {{ formatCredit(adjustWalletSnapshot.balance) }} · 冻结: {{ formatCredit(adjustWalletSnapshot.frozen_balance) }}
            </p>
          </div>

          <!-- Quick Presets -->
          <div class="flex flex-wrap gap-1.5">
            <button
              v-for="preset in [500, 1000, 2000, 5000]"
              :key="preset"
              type="button"
              class="rounded-lg border border-gray-200 px-2.5 py-1 text-xs font-medium tabular-nums hover:border-primary-500 hover:text-primary-600 dark:border-dark-600"
              @click="applyAdjustPreset(preset)"
            >
              +{{ preset }}
            </button>
          </div>

          <div>
            <label class="input-label">{{ t('team.admin.adjustAmount') }}</label>
            <input
              v-model.number="adjustForm.amount"
              type="number"
              step="0.01"
              required
              class="input mt-1 w-full"
              @input="regenerateAdjustIdem"
            />
          </div>

          <div class="grid gap-4 sm:grid-cols-2">
            <div>
              <label class="input-label">{{ t('team.admin.adjustPaidNote') }}</label>
              <input v-model.number="adjustForm.paid_amount" type="number" step="0.01" min="0" class="input mt-1 w-full" />
            </div>
            <div>
              <label class="input-label">{{ t('team.admin.adjustBonusNote') }}</label>
              <input v-model.number="adjustForm.bonus_amount" type="number" step="0.01" min="0" class="input mt-1 w-full" />
            </div>
          </div>

          <div>
            <label class="input-label">{{ t('team.admin.adjustReason') }}</label>
            <input
              v-model.trim="adjustForm.reason"
              required
              maxlength="240"
              class="input mt-1 w-full"
              :placeholder="t('team.admin.adjustReasonPlaceholder')"
            />
          </div>

          <div>
            <label class="input-label">{{ t('team.admin.adjustIdempotency') }}</label>
            <input v-model.trim="adjustForm.idempotency_key" required class="input mt-1 w-full font-mono text-xs" />
          </div>
        </form>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="adjustTeam = null">{{ t('team.common.cancel') }}</button>
            <button
              type="submit"
              form="admin-team-adjust-form"
              class="btn btn-primary"
              :disabled="submittingAdjust || adjustForm.amount === 0 || !adjustForm.reason"
            >
              {{ submittingAdjust ? t('team.common.saving') : t('team.common.confirm') }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <!-- Allowed Standard Groups & Team Multiplier Modal -->
      <BaseDialog :show="!!groupsTeam" :title="t('team.admin.allowedGroupsTitle')" width="wide" @close="groupsTeam = null">
        <div v-if="groupsTeam" class="space-y-4">
          <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('team.admin.allowedGroupsHint') }}</p>
          <div class="max-h-96 space-y-2 overflow-y-auto pr-1">
            <div
              v-for="g in standardAdminGroups"
              :key="g.id"
              class="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-gray-200 px-3 py-2.5 dark:border-dark-600"
            >
              <label class="flex cursor-pointer items-center gap-2 text-sm">
                <input
                  type="checkbox"
                  :checked="selectedGroupRates[g.id] !== undefined"
                  @change="toggleGroupSelection(g.id)"
                />
                <span class="font-medium text-gray-900 dark:text-white">{{ g.name }}</span>
                <span class="text-xs text-gray-400">(#{{ g.id }} · {{ g.platform }} · 默认 {{ g.rate_multiplier }}x)</span>
              </label>
              <div v-if="selectedGroupRates[g.id] !== undefined" class="flex items-center gap-1.5 text-xs">
                <span class="text-gray-500">专属倍率:</span>
                <input
                  v-model="selectedGroupRates[g.id]"
                  type="number"
                  step="0.01"
                  min="0.01"
                  class="input !py-1 !text-xs w-24"
                  placeholder="默认"
                />
              </div>
            </div>
          </div>
        </div>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="groupsTeam = null">{{ t('team.common.cancel') }}</button>
            <button type="button" class="btn btn-primary" :disabled="submittingGroups" @click="submitAllowedGroups">
              {{ submittingGroups ? t('team.common.saving') : t('team.common.save') }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <!-- Status Update Modal -->
      <BaseDialog :show="!!statusTeam" :title="t('team.admin.statusTitle')" width="normal" @close="statusTeam = null">
        <div v-if="statusTeam" class="space-y-4">
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ statusTeam.name }} (#{{ statusTeam.id }})</p>
          <select v-model="nextStatus" class="input w-full">
            <option value="active">{{ t('team.status.active') }}</option>
            <option value="suspended">{{ t('team.status.suspended') }}</option>
            <option value="archived">{{ t('team.status.archived') }}（不可恢复）</option>
          </select>
        </div>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="statusTeam = null">{{ t('team.common.cancel') }}</button>
            <button type="button" class="btn btn-primary" :disabled="submittingStatus" @click="submitStatus">
              {{ submittingStatus ? t('team.common.saving') : t('team.common.confirm') }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <!-- Wallet & Ledger Inspection Modal -->
      <BaseDialog :show="!!ledgerTeam" :title="ledgerTeam ? `${ledgerTeam.name} · 钱包与流水` : ''" width="wide" @close="ledgerTeam = null">
        <div v-if="ledgerTeam" class="space-y-4">
          <div v-if="ledgerWallet" class="grid gap-3 rounded-lg bg-gray-50 p-3 text-xs sm:grid-cols-3 dark:bg-dark-900/60">
            <div>余额: <strong class="tabular-nums">{{ formatCredit(ledgerWallet.balance) }}</strong></div>
            <div>冻结: <strong class="tabular-nums">{{ formatCredit(ledgerWallet.frozen_balance) }}</strong></div>
            <div>可退实付: <strong class="tabular-nums">{{ formatCredit(ledgerWallet.wallet_available_paid) }}</strong></div>
          </div>
          <div class="max-h-96 overflow-y-auto">
            <table class="min-w-full divide-y divide-gray-100 text-xs dark:divide-dark-700">
              <thead>
                <tr class="text-left text-gray-500">
                  <th class="py-2 pr-3">时间</th>
                  <th class="py-2 pr-3">类型</th>
                  <th class="py-2 pr-3 text-right">变动额</th>
                  <th class="py-2 pr-3 text-right">余额</th>
                  <th class="py-2">备注</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
                <tr v-if="ledgerEntries.length === 0">
                  <td colspan="5" class="py-6 text-center text-gray-400">{{ t('team.common.noData') }}</td>
                </tr>
                <tr v-for="entry in ledgerEntries" :key="`${entry.source}:${entry.id}`">
                  <td class="py-2 pr-3 text-gray-500 tabular-nums">{{ formatDateTime(entry.created_at) }}</td>
                  <td class="py-2 pr-3">{{ entry.entry_type }}</td>
                  <td class="py-2 pr-3 text-right font-semibold tabular-nums" :class="entry.amount >= 0 ? 'text-emerald-600' : 'text-red-600'">
                    {{ entry.amount >= 0 ? '+' : '' }}{{ formatCredit(entry.amount) }}
                  </td>
                  <td class="py-2 pr-3 text-right tabular-nums">{{ formatCredit(entry.balance_after) }}</td>
                  <td class="py-2 text-gray-500">{{ entry.metadata?.reason || entry.ref_id || '—' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
        <template #footer>
          <button type="button" class="btn btn-secondary" @click="ledgerTeam = null">{{ t('team.common.close') }}</button>
        </template>
      </BaseDialog>

      <TotpStepUpDialog :controller="stepUp" />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { adminTeamAPI } from '@/api/team'
import { getAll as getAllAdminGroups } from '@/api/admin/groups'
import { useAppStore } from '@/stores/app'
import { useStepUp } from '@/composables/useStepUp'
import type { AdminGroup } from '@/types'
import type { Team, TeamAdminAllowedGroupInput, TeamLedgerEntry, TeamStatus, TeamWallet } from '@/types/team'
import BudgetProgressBar from '@/features/team-workspace/components/BudgetProgressBar.vue'
import { extractTeamErrorMessage, formatCredit, formatDateTime, generateIdempotencyKey } from '@/features/team-workspace/utils'

const { t } = useI18n()
const appStore = useAppStore()
const stepUp = useStepUp()

const loading = ref(false)
const teams = ref<Team[]>([])
const adminGroups = ref<AdminGroup[]>([])

const adjustTeam = ref<Team | null>(null)
const adjustWalletSnapshot = ref<TeamWallet | null>(null)
const submittingAdjust = ref(false)
const adjustForm = reactive({
  amount: 0,
  paid_amount: undefined as number | undefined,
  bonus_amount: undefined as number | undefined,
  reason: '',
  idempotency_key: generateIdempotencyKey('admin-adjust'),
})

const groupsTeam = ref<Team | null>(null)
const selectedGroupRates = reactive<Record<number, string>>({})
const submittingGroups = ref(false)

const statusTeam = ref<Team | null>(null)
const nextStatus = ref<TeamStatus>('active')
const submittingStatus = ref(false)

const ledgerTeam = ref<Team | null>(null)
const ledgerWallet = ref<TeamWallet | null>(null)
const ledgerEntries = ref<TeamLedgerEntry[]>([])

const standardAdminGroups = computed(() =>
  adminGroups.value.filter((g) => g.subscription_type !== 'subscription' && g.status === 'active')
)

async function loadTeams() {
  loading.value = true
  try {
    teams.value = await adminTeamAPI.listTeams({ limit: 100 })
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    loading.value = false
  }
}

function regenerateAdjustIdem() {
  adjustForm.idempotency_key = generateIdempotencyKey('admin-adjust')
}

function applyAdjustPreset(val: number) {
  adjustForm.amount = val
  regenerateAdjustIdem()
}

async function openAdjustModal(team: Team) {
  adjustTeam.value = team
  adjustForm.amount = 0
  adjustForm.paid_amount = undefined
  adjustForm.bonus_amount = undefined
  adjustForm.reason = ''
  regenerateAdjustIdem()
  adjustWalletSnapshot.value = await adminTeamAPI.getWallet(team.id).catch(() => null)
}

async function submitAdjust() {
  if (!adjustTeam.value || adjustForm.amount === 0) return
  submittingAdjust.value = true
  try {
    await stepUp.run(() =>
      adminTeamAPI.adjustWallet(adjustTeam.value!.id, {
        amount: Number(adjustForm.amount),
        reason: adjustForm.reason,
        idempotency_key: adjustForm.idempotency_key,
        ...(adjustForm.paid_amount !== undefined && adjustForm.paid_amount !== null && String(adjustForm.paid_amount) !== ''
          ? { paid_amount: Number(adjustForm.paid_amount) }
          : {}),
        ...(adjustForm.bonus_amount !== undefined && adjustForm.bonus_amount !== null && String(adjustForm.bonus_amount) !== ''
          ? { bonus_amount: Number(adjustForm.bonus_amount) }
          : {}),
      })
    )
    appStore.showSuccess(t('team.admin.adjustSuccess'))
    adjustTeam.value = null
    await loadTeams()
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    submittingAdjust.value = false
  }
}

async function openGroupsModal(team: Team) {
  groupsTeam.value = team
  for (const k of Object.keys(selectedGroupRates)) {
    delete selectedGroupRates[Number(k)]
  }
  for (const gid of team.allowed_group_ids || []) {
    selectedGroupRates[gid] = ''
  }
  if (adminGroups.value.length === 0) {
    adminGroups.value = await getAllAdminGroups().catch(() => [])
  }
}

function toggleGroupSelection(groupId: number) {
  if (selectedGroupRates[groupId] !== undefined) {
    delete selectedGroupRates[groupId]
  } else {
    selectedGroupRates[groupId] = ''
  }
}

async function submitAllowedGroups() {
  if (!groupsTeam.value) return
  submittingGroups.value = true
  try {
    const groups: TeamAdminAllowedGroupInput[] = Object.entries(selectedGroupRates).map(([gid, rawMult]) => {
      const parsed = rawMult.trim() ? Number(rawMult) : undefined
      return {
        group_id: Number(gid),
        ...(parsed && Number.isFinite(parsed) && parsed > 0 ? { rate_multiplier: parsed } : {}),
      }
    })
    await stepUp.run(() => adminTeamAPI.updateAllowedGroups(groupsTeam.value!.id, groups))
    appStore.showSuccess(t('team.admin.allowedGroupsSaved'))
    groupsTeam.value = null
    await loadTeams()
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    submittingGroups.value = false
  }
}

function openStatusModal(team: Team) {
  statusTeam.value = team
  nextStatus.value = team.status
}

async function submitStatus() {
  if (!statusTeam.value) return
  submittingStatus.value = true
  try {
    await stepUp.run(() => adminTeamAPI.updateStatus(statusTeam.value!.id, nextStatus.value))
    appStore.showSuccess(t('team.admin.statusUpdated'))
    statusTeam.value = null
    await loadTeams()
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    submittingStatus.value = false
  }
}

async function openWalletDrawer(team: Team) {
  ledgerTeam.value = team
  ledgerWallet.value = null
  ledgerEntries.value = []
  try {
    const [w, rows] = await Promise.all([
      adminTeamAPI.getWallet(team.id),
      adminTeamAPI.listWalletLedger(team.id, { offset: 0, limit: 50 }),
    ])
    ledgerWallet.value = w
    ledgerEntries.value = rows
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  }
}

onMounted(() => {
  void loadTeams()
})
</script>
