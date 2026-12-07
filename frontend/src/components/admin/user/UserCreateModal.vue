<template>
  <BaseDialog
    :show="show"
    :title="t('admin.users.createUser')"
    width="normal"
    @close="$emit('close')"
  >
    <form id="create-user-form" @submit.prevent="submit" class="space-y-5">
      <div>
        <label class="input-label">{{ t('admin.users.email') }}</label>
        <input v-model="form.email" type="email" required class="input" :placeholder="t('admin.users.enterEmail')" />
      </div>
      <div>
        <label class="input-label">{{ t('admin.users.password') }}</label>
        <div class="flex gap-2">
          <div class="relative flex-1">
            <input v-model="form.password" type="text" required class="input pr-10" :placeholder="t('admin.users.enterPassword')" />
          </div>
          <button type="button" @click="generateRandomPassword" class="btn btn-secondary px-3">
            <Icon name="refresh" size="md" />
          </button>
        </div>
      </div>
      <div>
        <label class="input-label">{{ t('admin.users.username') }}</label>
        <input v-model="form.username" type="text" class="input" :placeholder="t('admin.users.enterUsername')" />
      </div>
      <div>
        <label class="input-label">{{ t('admin.users.form.roleLabel') }}</label>
        <select v-model="form.role" class="input">
          <option value="user">{{ t('admin.users.roles.user') }}</option>
          <option value="admin">{{ t('admin.users.roles.admin') }}</option>
        </select>
      </div>
      <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <div>
          <label class="input-label">{{ t('admin.users.columns.balance') }}</label>
          <input v-model="form.balance" type="number" step="any" class="input" />
        </div>
        <div>
          <label class="input-label">{{ t('admin.users.columns.concurrency') }}</label>
          <input v-model.number="form.concurrency" type="number" class="input" />
        </div>
      </div>
      <div>
        <label class="input-label">{{ t('admin.users.form.rpmLimit') }}</label>
        <input
          v-model.number="form.rpm_limit"
          type="number"
          min="0"
          step="1"
          class="input"
          :placeholder="t('admin.users.form.rpmLimitPlaceholder')"
        />
        <p class="input-hint">{{ t('admin.users.form.rpmLimitHint') }}</p>
      </div>
      <div class="space-y-3 rounded-xl border border-gray-200 bg-gray-50/70 p-3.5 dark:border-dark-600 dark:bg-dark-900/40">
        <label class="flex items-start gap-3" :class="form.role === 'admin' ? 'cursor-default' : 'cursor-pointer'">
          <input
            type="checkbox"
            :checked="form.role === 'admin' || form.can_create_team"
            :disabled="form.role === 'admin'"
            data-test="create-can-create-team-checkbox"
            class="mt-0.5 h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 disabled:cursor-not-allowed disabled:opacity-60 dark:border-dark-500"
            @change="form.can_create_team = ($event.target as HTMLInputElement).checked"
          />
          <span class="min-w-0 flex-1">
            <span class="block text-sm font-medium text-gray-900 dark:text-white">
              {{ t('team.admin.userCreateTeamLabel') }}
            </span>
            <span class="mt-0.5 block text-xs leading-5 text-gray-500 dark:text-gray-400">
              {{ form.role === 'admin' ? t('team.admin.userCreateTeamAdminHint') : t('team.admin.userCreateTeamHint') }}
            </span>
          </span>
        </label>

        <div
          v-if="showTeamBillingPlanSelector"
          class="border-t border-gray-200/80 pt-3 dark:border-dark-600"
        >
          <p class="text-xs font-medium text-gray-700 dark:text-gray-300">
            {{ t('team.admin.userCreateTeamPlanLabel') }}
          </p>
          <div class="mt-2 grid grid-cols-2 gap-2">
            <button
              type="button"
              data-test="create-team-plan-balance"
              class="rounded-lg border px-3 py-2 text-left text-xs font-medium transition"
              :class="form.team_creation_billing_mode === 'balance'
                ? 'border-primary-500 bg-primary-50 text-primary-700 dark:border-primary-500 dark:bg-primary-950/30 dark:text-primary-300'
                : 'border-gray-200 bg-white text-gray-600 hover:border-gray-300 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-300'"
              @click="form.team_creation_billing_mode = 'balance'"
            >
              {{ t('team.admin.userCreateTeamPlanBalance') }}
            </button>
            <button
              type="button"
              data-test="create-team-plan-seat"
              class="rounded-lg border px-3 py-2 text-left text-xs font-medium transition"
              :class="form.team_creation_billing_mode === 'seat_subscription'
                ? 'border-indigo-500 bg-indigo-50 text-indigo-700 dark:border-indigo-500 dark:bg-indigo-950/30 dark:text-indigo-300'
                : 'border-gray-200 bg-white text-gray-600 hover:border-gray-300 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-300'"
              @click="form.team_creation_billing_mode = 'seat_subscription'"
            >
              {{ t('team.admin.userCreateTeamPlanSeat') }}
            </button>
          </div>
          <p class="mt-1.5 text-[11px] leading-4 text-gray-500 dark:text-gray-400">
            {{
              form.team_creation_billing_mode === 'seat_subscription'
                ? t('team.admin.userCreateTeamPlanSeatHint')
                : t('team.admin.userCreateTeamPlanBalanceHint')
            }}
          </p>
        </div>
      </div>
    </form>
    <template #footer>
      <div class="flex justify-end gap-3">
        <button @click="$emit('close')" type="button" class="btn btn-secondary">{{ t('common.cancel') }}</button>
        <button type="submit" form="create-user-form" :disabled="loading" class="btn btn-primary">
          {{ loading ? t('admin.users.creating') : t('common.create') }}
        </button>
      </div>
    </template>
  </BaseDialog>

  <!-- 创建管理员账号时后端要求 step-up 2FA，弹出 TOTP 验证后自动重试 -->
  <TotpStepUpDialog :controller="stepUp" />
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'; import { adminAPI } from '@/api/admin'
import { useAppStore } from '@/stores/app'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { useStepUp, isStepUpBlocked, isStepUpCancelled, stepUpBlockReason } from '@/composables/useStepUp'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'

const props = defineProps<{ show: boolean }>()
const emit = defineEmits(['close', 'success']); const { t } = useI18n()
const appStore = useAppStore()

const form = reactive({
  email: '',
  password: '',
  username: '',
  notes: '',
  role: 'user' as 'user' | 'admin',
  balance: '',
  concurrency: 1,
  rpm_limit: 0,
  can_create_team: false,
  team_creation_billing_mode: 'balance' as 'balance' | 'seat_subscription',
})

const seatSubscriptionEnabled = computed(() => appStore.cachedPublicSettings?.team_seat_subscription_enabled === true)
const showTeamBillingPlanSelector = computed(
  () => seatSubscriptionEnabled.value && (form.role === 'admin' || form.can_create_team)
)

const stepUp = useStepUp()
const loading = ref(false)

const submit = async () => {
  if (loading.value) return
  loading.value = true
  try {
    const { balance: rawBalance, team_creation_billing_mode: billingMode, ...rest } = { ...form }
    const balance = String(rawBalance).trim()
    const payload: typeof rest & {
      balance?: number
      team_creation_billing_mode?: 'balance' | 'seat_subscription'
    } = { ...rest }
    if (balance !== '') {
      payload.balance = Number(balance)
    }
    if (seatSubscriptionEnabled.value && (form.role === 'admin' || form.can_create_team)) {
      payload.team_creation_billing_mode = billingMode
    }
    // 创建管理员属敏感操作：后端返回 STEP_UP_REQUIRED 时弹 TOTP 验证并重试
    await stepUp.run(() => adminAPI.users.create(payload))
    appStore.showSuccess(t('admin.users.userCreated'))
    emit('success'); emit('close')
  } catch (e: any) {
    if (isStepUpCancelled(e)) {
      // 用户主动取消二次验证：静默返回，表单保持打开。
    } else if (isStepUpBlocked(e)) {
      appStore.showError(
        stepUpBlockReason(e) === 'STEP_UP_ADMIN_API_KEY_FORBIDDEN'
          ? t('stepUp.adminApiKeyForbidden')
          : t('stepUp.notEnabled')
      )
    } else {
      appStore.showError(e?.message || t('admin.users.failedToCreate'))
    }
  } finally { loading.value = false }
}

watch(() => props.show, (v) => {
  if (v) {
    Object.assign(form, {
      email: '',
      password: '',
      username: '',
      notes: '',
      role: 'user',
      balance: '',
      concurrency: 1,
      rpm_limit: 0,
      can_create_team: false,
      team_creation_billing_mode: 'balance',
    })
  }
})

const generateRandomPassword = () => {
  const chars = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghjkmnpqrstuvwxyz23456789!@#$%^&*'
  let p = ''; for (let i = 0; i < 16; i++) p += chars.charAt(Math.floor(Math.random() * chars.length))
  form.password = p
}
</script>
