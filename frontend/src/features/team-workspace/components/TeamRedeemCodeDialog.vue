<template>
  <BaseDialog
    :show="show"
    :title="mode === 'create-team' ? t('team.subscription.redeemCreateTitle') : t('team.subscription.redeemTeamTitle')"
    width="normal"
    @close="handleClose"
  >
    <div class="space-y-4">
      <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">
        {{ mode === 'create-team' ? t('team.subscription.redeemCreateDesc') : t('team.subscription.redeemTeamDesc') }}
      </p>

      <!-- Step 1: Code Input + Verify -->
      <div>
        <label class="input-label">{{ t('team.subscription.codeLabel') }}</label>
        <div class="mt-1 flex gap-2">
          <input
            v-model.trim="codeInput"
            type="text"
            class="input flex-1 font-mono text-xs uppercase"
            :placeholder="t('team.subscription.codePlaceholder')"
            data-test="team-redeem-code-input"
            @input="onCodeInputChanged"
            @keyup.enter="handlePreview"
          />
          <button
            type="button"
            class="btn btn-secondary btn-sm shrink-0"
            :disabled="previewing || !codeInput"
            data-test="team-redeem-preview-btn"
            @click="handlePreview"
          >
            {{ previewing ? t('team.subscription.previewing') : t('team.subscription.previewBtn') }}
          </button>
        </div>
      </div>

      <!-- Preview Card -->
      <div
        v-if="preview"
        data-test="team-redeem-preview-card"
        class="rounded-xl border p-4 text-xs"
        :class="preview.can_redeem
          ? 'border-emerald-200 bg-emerald-50/70 dark:border-emerald-900/50 dark:bg-emerald-950/30'
          : 'border-amber-200 bg-amber-50/70 dark:border-amber-900/50 dark:bg-amber-950/30'"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="font-semibold text-gray-900 dark:text-white">
            {{ t(`team.subscription.actions.${preview.code_action}`) }}
          </span>
          <span
            class="inline-flex rounded-full px-2 py-0.5 text-[11px] font-medium"
            :class="preview.can_redeem
              ? 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/60 dark:text-emerald-300'
              : 'bg-amber-100 text-amber-800 dark:bg-amber-900/60 dark:text-amber-300'"
          >
            {{ preview.can_redeem ? '可核销' : (previewReasonText || '当前不可核销') }}
          </span>
        </div>

        <dl class="mt-3 grid grid-cols-2 gap-x-4 gap-y-2 text-gray-600 dark:text-gray-300">
          <div v-if="preview.seat_count != null">
            <dt class="text-[11px] text-gray-500 dark:text-gray-400">席位数</dt>
            <dd class="font-semibold tabular-nums text-gray-900 dark:text-white">{{ preview.seat_count }} 席</dd>
          </div>
          <div v-if="preview.per_seat_quota != null">
            <dt class="text-[11px] text-gray-500 dark:text-gray-400">每席位每期额度</dt>
            <dd class="font-semibold tabular-nums text-gray-900 dark:text-white">
              {{ formatDecimalCredit(preview.per_seat_quota, preview.currency) }}
            </dd>
          </div>
          <div v-if="preview.cycle_days != null">
            <dt class="text-[11px] text-gray-500 dark:text-gray-400">单期有效时长</dt>
            <dd class="font-semibold tabular-nums text-gray-900 dark:text-white">
              {{ preview.cycle_days }} 天（激活起算，到期清零）
            </dd>
          </div>
          <div v-if="preview.cycle_count != null">
            <dt class="text-[11px] text-gray-500 dark:text-gray-400">分期数</dt>
            <dd class="font-semibold tabular-nums text-gray-900 dark:text-white">
              {{ preview.cycle_count }} 期（按期顺延）
            </dd>
          </div>
          <div v-if="preview.pool_quota != null && Number(preview.pool_quota) > 0">
            <dt class="text-[11px] text-gray-500 dark:text-gray-400">当期通用加油池</dt>
            <dd class="font-semibold tabular-nums text-gray-900 dark:text-white">
              {{ formatDecimalCredit(preview.pool_quota, preview.currency) }}
            </dd>
          </div>
          <div v-if="preview.expires_at">
            <dt class="text-[11px] text-gray-500 dark:text-gray-400">兑换码截止时间</dt>
            <dd class="tabular-nums text-gray-800 dark:text-gray-200">{{ formatDateTime(preview.expires_at) }}</dd>
          </div>
        </dl>

        <p v-if="!preview.can_redeem && previewReasonText" class="mt-2.5 font-medium text-amber-800 dark:text-amber-200">
          {{ previewReasonText }}
        </p>
      </div>

      <!-- Step 2 (create-team mode only): Required Team Details -->
      <form
        v-if="mode === 'create-team' && preview?.can_redeem"
        id="team-redeem-create-form"
        class="space-y-3 border-t border-gray-100 pt-4 dark:border-dark-700"
        @submit.prevent="handleSubmit"
      >
        <div>
          <label class="input-label">{{ t('team.createModal.name') }} <span class="text-red-500">*</span></label>
          <input
            v-model.trim="createForm.name"
            required
            maxlength="120"
            class="input mt-1 w-full"
            :placeholder="t('team.createModal.namePlaceholder')"
            data-test="redeem-create-name"
          />
        </div>
        <div>
          <label class="input-label">{{ t('team.createModal.slug') }} <span class="text-red-500">*</span></label>
          <input
            v-model.trim="createForm.slug"
            required
            maxlength="64"
            class="input mt-1 w-full font-mono text-xs"
            :placeholder="t('team.createModal.slugPlaceholder')"
            data-test="redeem-create-slug"
          />
        </div>
        <div>
          <label class="input-label">{{ t('team.subscription.redeemTeamDescriptionRequired') }} <span class="text-red-500">*</span></label>
          <textarea
            v-model.trim="createForm.description"
            required
            rows="2"
            maxlength="4000"
            class="input mt-1 w-full"
            :placeholder="t('team.createModal.descriptionPlaceholder')"
            data-test="redeem-create-desc"
          />
        </div>
        <div>
          <label class="input-label">{{ t('team.overview.billingTimezone') }} <span class="text-red-500">*</span></label>
          <select
            v-model="createForm.billing_timezone"
            required
            class="input mt-1 w-full text-sm"
            data-test="redeem-create-timezone"
          >
            <option v-for="tz in COMMON_BILLING_TIMEZONES" :key="tz" :value="tz">{{ tz }}</option>
          </select>
        </div>
      </form>
    </div>

    <template #footer>
      <div class="flex justify-end gap-2">
        <button type="button" class="btn btn-secondary" @click="handleClose">
          {{ t('team.common.cancel') }}
        </button>
        <button
          v-if="mode === 'create-team'"
          type="submit"
          form="team-redeem-create-form"
          class="btn btn-primary"
          :disabled="submitting || !canSubmitCreateTeam"
          data-test="team-redeem-submit-btn"
        >
          {{ submitting ? t('team.common.saving') : t('team.subscription.confirmCreateBtn') }}
        </button>
        <button
          v-else
          type="button"
          class="btn btn-primary"
          :disabled="submitting || !preview?.can_redeem"
          data-test="team-redeem-submit-btn"
          @click="handleSubmit"
        >
          {{ submitting ? t('team.common.saving') : t('team.subscription.confirmRedeemBtn') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { teamAPI } from '@/api/team'
import { useAppStore } from '@/stores/app'
import type {
  TeamRedeemCodePreview,
  TeamRedeemCreateTeamResponse,
  TeamSubscriptionRedeemResponse,
} from '@/types/team'
import {
  COMMON_BILLING_TIMEZONES,
  extractTeamErrorMessage,
  formatDateTime,
  formatDecimalCredit,
} from '@/features/team-workspace/utils'

const props = defineProps<{
  show: boolean
  mode: 'create-team' | 'team'
  teamId?: number
  initialCode?: string
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'created', result: TeamRedeemCreateTeamResponse): void
  (e: 'redeemed', result: TeamSubscriptionRedeemResponse): void
}>()

const { t } = useI18n()
const appStore = useAppStore()

const codeInput = ref('')
const previewing = ref(false)
const submitting = ref(false)
const preview = ref<TeamRedeemCodePreview | null>(null)

const createForm = reactive({
  name: '',
  slug: '',
  description: '',
  billing_timezone: 'Asia/Shanghai',
})

const previewReasonText = computed(() => {
  const reason = preview.value?.reason
  if (!reason) return ''
  return extractTeamErrorMessage({ reason }, reason)
})

const canSubmitCreateTeam = computed(() => {
  if (!preview.value?.can_redeem) return false
  return Boolean(
    codeInput.value.trim() &&
      createForm.name.trim() &&
      createForm.slug.trim() &&
      createForm.description.trim() &&
      createForm.billing_timezone.trim()
  )
})

function resetState() {
  codeInput.value = (props.initialCode || '').trim()
  preview.value = null
  createForm.name = ''
  createForm.slug = ''
  createForm.description = ''
  createForm.billing_timezone = 'Asia/Shanghai'
}

function onCodeInputChanged() {
  if (preview.value) {
    preview.value = null
  }
}

function handleClose() {
  if (submitting.value) return
  emit('close')
}

async function handlePreview() {
  const code = codeInput.value.trim()
  if (!code) return
  previewing.value = true
  try {
    const targetTeamId = props.mode === 'team' ? props.teamId : undefined
    preview.value = await teamAPI.previewRedeemCode(code, targetTeamId)
  } catch (err) {
    preview.value = null
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    previewing.value = false
  }
}

async function handleSubmit() {
  if (!preview.value?.can_redeem) return
  const code = codeInput.value.trim()
  if (!code) return
  submitting.value = true
  try {
    if (props.mode === 'create-team') {
      const res = await teamAPI.redeemCreateTeam({
        code,
        name: createForm.name.trim(),
        slug: createForm.slug.trim(),
        description: createForm.description.trim(),
        billing_timezone: createForm.billing_timezone.trim(),
      })
      appStore.showSuccess(t('team.subscription.createSuccess'))
      emit('created', res)
      emit('close')
    } else if (props.teamId) {
      const needsCycle = preview.value.code_action === 'add_seats' || preview.value.code_action === 'topup_pool'
      const res = await teamAPI.redeemTeamCode(props.teamId, {
        code,
        ...(needsCycle && preview.value.expected_cycle_id != null
          ? { expected_cycle_id: preview.value.expected_cycle_id }
          : {}),
      })
      appStore.showSuccess(t('team.subscription.redeemSuccess'))
      emit('redeemed', res)
      emit('close')
    }
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
    // On cycle change conflict, force a fresh preview so user sees the updated cycle
    const reason = (err as { reason?: string; response?: { data?: { reason?: string } } })?.reason ||
      (err as { response?: { data?: { reason?: string } } })?.response?.data?.reason
    if (reason === 'TEAM_SUBSCRIPTION_CYCLE_CHANGED') {
      preview.value = null
    }
  } finally {
    submitting.value = false
  }
}

watch(
  () => props.show,
  (visible) => {
    if (visible) {
      resetState()
      if (codeInput.value) {
        void handlePreview()
      }
    }
  }
)
</script>
