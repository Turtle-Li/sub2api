<template>
  <BaseDialog
    :show="!!team"
    :title="team ? `${team.name} · ${t('team.subscription.title')}` : ''"
    width="wide"
    @close="emit('close')"
  >
    <div v-if="team" class="space-y-5">
      <div v-if="loading" class="py-8 text-center text-xs text-gray-400">{{ t('common.loading') }}</div>

      <template v-else-if="view">
        <!-- Current Subscription Summary -->
        <div class="rounded-xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-600 dark:bg-dark-900/50">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-2 text-xs">
              <span
                class="inline-flex whitespace-nowrap rounded-full px-2.5 py-0.5 font-medium"
                :class="view.billing_mode === 'seat_subscription'
                  ? 'bg-indigo-100 text-indigo-700 dark:bg-indigo-900/60 dark:text-indigo-300'
                  : 'bg-gray-200 text-gray-700 dark:bg-dark-700 dark:text-gray-200'"
              >
                {{ view.billing_mode === 'seat_subscription' ? t('team.subscription.badgeSeatMode') : t('team.subscription.badgeBalanceMode') }}
              </span>
              <span v-if="view.overage_policy" class="inline-flex rounded-full bg-gray-200/80 px-2.5 py-0.5 text-gray-700 dark:bg-dark-700 dark:text-gray-200">
                {{ t('team.subscription.policyTitle') }}：{{ t(`team.subscription.policies.${view.overage_policy}`) }}
              </span>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <button
                v-if="team.status !== 'archived'"
                type="button"
                data-test="admin-switch-billing-mode-btn"
                class="btn btn-secondary btn-xs whitespace-nowrap"
                :disabled="switchModeDisabled"
                :title="switchModeDisabled ? t('team.admin.switchToBalanceBlockedHint') : ''"
                @click="openSwitchModeModal"
              >
                {{
                  view.billing_mode === 'seat_subscription'
                    ? t('team.admin.switchToBalanceBtn')
                    : t('team.admin.switchToSeatBtn')
                }}
              </button>
              <button type="button" class="btn btn-secondary btn-xs" @click="loadSubscription">
                {{ t('team.common.refresh') }}
              </button>
            </div>
          </div>

          <p
            v-if="view.billing_mode === 'seat_subscription' && hasBlockingCycles"
            class="mt-2 text-[11px] text-amber-700 dark:text-amber-300"
          >
            {{ t('team.admin.switchToBalanceBlockedHint') }}
          </p>

          <div v-if="view.active_cycle" class="mt-3 flex flex-wrap items-center justify-between gap-3 text-xs">
            <div class="space-y-1">
              <p class="font-semibold text-gray-900 dark:text-white">
                {{ t('team.subscription.activeCycleTitle', { no: view.active_cycle.cycle_no }) }} ·
                {{ view.active_cycle.assigned_seat_count ?? 0 }}/{{ view.active_cycle.seat_count ?? 0 }} 席 ·
                每席 {{ formatDecimalCredit(view.active_cycle.default_seat_quota, view.currency) }} ·
                加油池剩余 {{ formatDecimalCredit(view.active_cycle.pool?.remaining ?? '0', view.currency) }}/{{ formatDecimalCredit(view.active_cycle.pool?.quota ?? '0', view.currency) }}
              </p>
              <p class="text-gray-500 tabular-nums dark:text-gray-400">
                {{ formatDateTime(view.active_cycle.starts_at) }} → {{ formatDateTime(view.active_cycle.expires_at) }}
                （{{ t('team.subscription.remainingPrefix') }} {{ formatRemainingCountdown(view.active_cycle.expires_at, locale) }}）
              </p>
            </div>
            <button
              v-if="team.status !== 'archived'"
              type="button"
              class="btn btn-xs border border-red-300 bg-red-50 text-red-700 hover:bg-red-100 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300"
              @click="openRevokeModal(view.active_cycle)"
            >
              {{ t('team.subscription.adminCodes.revokeBtn') }}
            </button>
          </div>
          <p v-else class="mt-3 text-xs text-gray-500 dark:text-gray-400">
            {{ t('team.subscription.noActiveCycleTitle') }}
          </p>
        </div>

        <!-- Upcoming Scheduled Cycles -->
        <div v-if="view.scheduled_cycles.length > 0" class="rounded-xl border border-gray-200 dark:border-dark-700">
          <div class="border-b border-gray-100 px-4 py-2.5 text-xs font-semibold text-gray-700 dark:border-dark-700 dark:text-gray-200">
            {{ t('team.subscription.scheduledTitle') }}
          </div>
          <div class="divide-y divide-gray-100 text-xs dark:divide-dark-700">
            <div v-for="c in view.scheduled_cycles" :key="c.id" class="flex items-center justify-between gap-2 px-4 py-2.5">
              <div>
                <span class="font-medium text-gray-900 dark:text-white">
                  #{{ c.cycle_no }} · {{ c.seat_count }} 席 × {{ formatDecimalCredit(c.default_seat_quota, view.currency) }}
                </span>
                <span class="ml-2 text-gray-500 tabular-nums dark:text-gray-400">
                  {{ formatDateTime(c.starts_at) }} → {{ formatDateTime(c.expires_at) }}
                </span>
              </div>
              <button
                v-if="team.status !== 'archived'"
                type="button"
                class="btn btn-xs border border-red-300 bg-red-50 text-red-700 hover:bg-red-100 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300"
                @click="openRevokeModal(c)"
              >
                {{ t('team.subscription.adminCodes.revokeBtn') }}
              </button>
            </div>
          </div>
        </div>

        <!-- Direct Admin Grant Form (Active Teams only) -->
        <form
          v-if="team.status === 'active'"
          id="admin-team-grant-form"
          class="space-y-3 rounded-xl border border-gray-200 p-4 dark:border-dark-700"
          @submit.prevent="submitGrant"
        >
          <h4 class="text-xs font-semibold text-gray-900 dark:text-white">
            {{ t('team.subscription.adminCodes.grantTitle') }}
          </h4>
          <div class="grid gap-3 sm:grid-cols-2">
            <div>
              <label class="input-label">{{ t('team.subscription.adminCodes.actionLabel') }}</label>
              <select v-model="grantForm.action" class="input mt-1 w-full text-sm" @change="regenerateGrantIdem">
                <option value="seat_subscription">{{ t('team.subscription.actions.seat_subscription') }}</option>
                <option value="add_seats" :disabled="!view.active_cycle">{{ t('team.subscription.actions.add_seats') }}</option>
                <option value="topup_pool" :disabled="!view.active_cycle">{{ t('team.subscription.actions.topup_pool') }}</option>
              </select>
            </div>
            <div v-if="grantForm.action !== 'topup_pool'">
              <label class="input-label">{{ t('team.subscription.adminCodes.seatCountLabel') }}</label>
              <input
                v-model.number="grantForm.seat_count"
                type="number"
                min="1"
                max="1000"
                required
                class="input mt-1 w-full"
                @input="regenerateGrantIdem"
              />
            </div>
          </div>

          <div v-if="grantForm.action !== 'topup_pool'" class="grid gap-3 sm:grid-cols-3">
            <div>
              <label class="input-label">{{ t('team.subscription.adminCodes.perSeatQuotaLabel') }}</label>
              <input
                v-model.trim="grantForm.per_seat_quota"
                type="text"
                inputmode="decimal"
                required
                class="input mt-1 w-full font-mono text-xs"
                @input="regenerateGrantIdem"
              />
            </div>
            <template v-if="grantForm.action === 'seat_subscription'">
              <div>
                <label class="input-label">{{ t('team.subscription.adminCodes.cycleDaysLabel') }}</label>
                <input
                  v-model.number="grantForm.cycle_days"
                  type="number"
                  min="1"
                  max="31"
                  required
                  class="input mt-1 w-full"
                  @input="regenerateGrantIdem"
                />
              </div>
              <div>
                <label class="input-label">{{ t('team.subscription.adminCodes.cycleCountLabel') }}</label>
                <input
                  v-model.number="grantForm.cycle_count"
                  type="number"
                  min="1"
                  max="24"
                  required
                  class="input mt-1 w-full"
                  @input="regenerateGrantIdem"
                />
              </div>
            </template>
          </div>

          <div v-if="grantForm.action === 'seat_subscription' || grantForm.action === 'topup_pool'">
            <label class="input-label">{{ t('team.subscription.adminCodes.poolQuotaLabel') }}</label>
            <input
              v-model.trim="grantForm.pool_quota"
              type="text"
              inputmode="decimal"
              :required="grantForm.action === 'topup_pool'"
              placeholder="0"
              class="input mt-1 w-full font-mono text-xs"
              @input="regenerateGrantIdem"
            />
          </div>

          <div>
            <label class="input-label">{{ t('team.subscription.adminCodes.grantReasonLabel') }}</label>
            <input
              v-model.trim="grantForm.reason"
              required
              maxlength="500"
              class="input mt-1 w-full text-xs"
              placeholder="例如：线下对公合同 #2026-1207 开通 10 席月订阅"
              @input="regenerateGrantIdem"
            />
          </div>

          <div class="flex justify-end">
            <button
              type="submit"
              class="btn btn-primary btn-sm"
              :disabled="granting"
              data-test="admin-team-grant-submit"
            >
              {{ granting ? t('team.common.saving') : t('team.subscription.adminCodes.grantBtn') }}
            </button>
          </div>
        </form>
      </template>
    </div>

    <template #footer>
      <button type="button" class="btn btn-secondary" @click="emit('close')">
        {{ t('team.common.close') }}
      </button>
    </template>
  </BaseDialog>

  <!-- Revoke Cycle Confirm Modal -->
  <BaseDialog
    :show="!!revokeTarget"
    :title="revokeTarget ? t('team.subscription.adminCodes.revokeTitle', { no: revokeTarget.cycle_no }) : ''"
    width="normal"
    @close="revokeTarget = null"
  >
    <div v-if="revokeTarget" class="space-y-4">
      <div class="rounded-xl border border-red-200 bg-red-50/80 p-3 text-xs text-red-700 dark:border-red-900/50 dark:bg-red-950/30 dark:text-red-300">
        {{ t('team.subscription.adminCodes.revokeWarning') }}
      </div>
      <div>
        <label class="input-label">{{ t('team.subscription.adminCodes.revokeReasonLabel') }}</label>
        <input v-model.trim="revokeReason" required maxlength="500" class="input mt-1 w-full text-xs" />
      </div>
    </div>
    <template #footer>
      <div class="flex justify-end gap-2">
        <button type="button" class="btn btn-secondary" @click="revokeTarget = null">{{ t('team.common.cancel') }}</button>
        <button
          type="button"
          class="btn border border-red-300 bg-red-600 text-white hover:bg-red-700"
          :disabled="revoking || !revokeReason"
          @click="submitRevoke"
        >
          {{ revoking ? t('team.common.saving') : t('team.common.confirm') }}
        </button>
      </div>
    </template>
  </BaseDialog>

  <!-- Switch Billing Mode Confirm Modal -->
  <BaseDialog
    :show="showSwitchModeModal"
    :title="t('team.admin.switchBillingModeTitle')"
    width="normal"
    @close="showSwitchModeModal = false"
  >
    <div v-if="team && view" class="space-y-4">
      <div
        class="rounded-xl border p-3 text-xs leading-5"
        :class="nextBillingMode === 'balance'
          ? 'border-amber-200 bg-amber-50/80 text-amber-800 dark:border-amber-900/50 dark:bg-amber-950/30 dark:text-amber-200'
          : 'border-indigo-200 bg-indigo-50/80 text-indigo-800 dark:border-indigo-900/50 dark:bg-indigo-950/30 dark:text-indigo-200'"
      >
        {{
          nextBillingMode === 'balance'
            ? t('team.admin.switchToBalanceDesc', { name: team.name })
            : t('team.admin.switchToSeatDesc', { name: team.name })
        }}
      </div>
      <div>
        <input
          v-model.trim="switchModeReason"
          maxlength="500"
          class="input w-full text-xs"
          :placeholder="t('team.admin.switchBillingModeReasonPlaceholder')"
        />
      </div>
    </div>
    <template #footer>
      <div class="flex justify-end gap-2">
        <button type="button" class="btn btn-secondary" @click="showSwitchModeModal = false">
          {{ t('team.common.cancel') }}
        </button>
        <button
          type="button"
          data-test="admin-switch-billing-mode-confirm"
          class="btn btn-primary"
          :disabled="switchingMode"
          @click="submitSwitchBillingMode"
        >
          {{ switchingMode ? t('team.common.saving') : t('team.common.confirm') }}
        </button>
      </div>
    </template>
  </BaseDialog>

  <TotpStepUpDialog :controller="stepUp" />
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { adminTeamAPI } from '@/api/team'
import { useAppStore } from '@/stores/app'
import { useStepUp } from '@/composables/useStepUp'
import type {
  Team,
  TeamAdminSubscriptionGrantRequest,
  TeamRedeemCodeAction,
  TeamSubscriptionCycle,
  TeamSubscriptionView,
} from '@/types/team'
import {
  extractTeamErrorMessage,
  formatDateTime,
  formatDecimalCredit,
  formatRemainingCountdown,
  generateIdempotencyKey,
} from '@/features/team-workspace/utils'

const props = defineProps<{
  team: Team | null
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'updated'): void
}>()

const { t, locale } = useI18n()
const appStore = useAppStore()
const stepUp = useStepUp()

const loading = ref(false)
const view = ref<TeamSubscriptionView | null>(null)

const showSwitchModeModal = ref(false)
const switchModeReason = ref('')
const switchingMode = ref(false)

const hasBlockingCycles = computed(
  () => Boolean(view.value?.active_cycle) || (view.value?.scheduled_cycles?.length ?? 0) > 0
)
const nextBillingMode = computed<'balance' | 'seat_subscription'>(() =>
  view.value?.billing_mode === 'seat_subscription' ? 'balance' : 'seat_subscription'
)
const switchModeDisabled = computed(() => {
  if (!view.value) return true
  if (view.value.billing_mode === 'seat_subscription') {
    return hasBlockingCycles.value
  }
  return appStore.cachedPublicSettings?.team_seat_subscription_enabled !== true
})

function openSwitchModeModal() {
  if (switchModeDisabled.value) return
  switchModeReason.value = ''
  showSwitchModeModal.value = true
}

async function submitSwitchBillingMode() {
  if (!props.team || !view.value) return
  switchingMode.value = true
  try {
    await stepUp.run(() =>
      adminTeamAPI.updateBillingMode(props.team!.id, {
        billing_mode: nextBillingMode.value,
        ...(switchModeReason.value.trim() ? { reason: switchModeReason.value.trim() } : {}),
      })
    )
    showSwitchModeModal.value = false
    appStore.showSuccess(t('team.admin.switchBillingModeSuccess'))
    await loadSubscription()
    emit('updated')
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    switchingMode.value = false
  }
}

const granting = ref(false)
const grantIdemKey = ref(generateIdempotencyKey('admin-team-grant'))
const grantForm = reactive({
  action: 'seat_subscription' as TeamRedeemCodeAction,
  seat_count: 5,
  per_seat_quota: '200',
  cycle_days: 30,
  cycle_count: 1,
  pool_quota: '',
  reason: '',
})

const revokeTarget = ref<TeamSubscriptionCycle | null>(null)
const revokeReason = ref('')
const revokeIdemKey = ref(generateIdempotencyKey('admin-team-revoke'))
const revoking = ref(false)

function regenerateGrantIdem() {
  grantIdemKey.value = generateIdempotencyKey('admin-team-grant')
}

async function loadSubscription() {
  if (!props.team) return
  loading.value = true
  try {
    view.value = await adminTeamAPI.getTeamSubscription(props.team.id)
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    loading.value = false
  }
}

async function submitGrant() {
  if (!props.team || !grantForm.reason.trim()) return
  granting.value = true
  try {
    const payload: TeamAdminSubscriptionGrantRequest = {
      action: grantForm.action,
      reason: grantForm.reason.trim(),
      idempotency_key: grantIdemKey.value,
    }
    if (grantForm.action === 'seat_subscription') {
      payload.seat_count = Number(grantForm.seat_count)
      payload.per_seat_quota = grantForm.per_seat_quota.trim()
      payload.cycle_days = Number(grantForm.cycle_days)
      payload.cycle_count = Number(grantForm.cycle_count)
      if (grantForm.pool_quota.trim() && Number(grantForm.pool_quota.trim()) > 0) {
        payload.pool_quota = grantForm.pool_quota.trim()
      }
    } else if (grantForm.action === 'add_seats') {
      payload.seat_count = Number(grantForm.seat_count)
      payload.per_seat_quota = grantForm.per_seat_quota.trim()
      if (view.value?.active_cycle?.id) {
        payload.expected_cycle_id = view.value.active_cycle.id
      }
    } else if (grantForm.action === 'topup_pool') {
      payload.pool_quota = grantForm.pool_quota.trim()
      if (view.value?.active_cycle?.id) {
        payload.expected_cycle_id = view.value.active_cycle.id
      }
    }

    const res = await stepUp.run(() => adminTeamAPI.grantTeamSubscription(props.team!.id, payload))
    view.value = res.subscription
    grantForm.reason = ''
    regenerateGrantIdem()
    appStore.showSuccess(t('team.subscription.adminCodes.grantSuccess'))
    emit('updated')
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    granting.value = false
  }
}

function openRevokeModal(cycle: TeamSubscriptionCycle) {
  revokeTarget.value = cycle
  revokeReason.value = ''
  revokeIdemKey.value = generateIdempotencyKey('admin-team-revoke')
}

async function submitRevoke() {
  if (!props.team || !revokeTarget.value || !revokeReason.value.trim()) return
  revoking.value = true
  try {
    const res = await stepUp.run(() =>
      adminTeamAPI.revokeTeamSubscriptionCycle(props.team!.id, revokeTarget.value!.id, {
        reason: revokeReason.value.trim(),
        idempotency_key: revokeIdemKey.value,
      })
    )
    view.value = res.subscription
    revokeTarget.value = null
    appStore.showSuccess(t('team.subscription.adminCodes.revokeSuccess'))
    emit('updated')
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    revoking.value = false
  }
}

watch(
  () => props.team?.id,
  (id) => {
    if (id) {
      grantForm.action = 'seat_subscription'
      grantForm.reason = ''
      regenerateGrantIdem()
      void loadSubscription()
    } else {
      view.value = null
    }
  },
  { immediate: true }
)
</script>
