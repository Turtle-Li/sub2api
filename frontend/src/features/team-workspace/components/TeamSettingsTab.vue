<template>
  <div class="space-y-6">
    <!-- Owner Governance Settings -->
    <div class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800">
      <div class="mb-4 flex items-center justify-between">
        <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('team.settings.generalTitle') }}</h3>
        <span v-if="!isOwner" class="text-xs text-gray-400">仅所有者可修改</span>
      </div>

      <form class="space-y-5" @submit.prevent="submitSettings">
        <div class="grid gap-4 sm:grid-cols-2">
          <div>
            <label class="input-label">{{ t('team.createModal.name') }}</label>
            <input v-model.trim="form.name" :disabled="!canEdit" required maxlength="120" class="input mt-1 w-full" />
          </div>
          <div>
            <label class="input-label">{{ t('team.overview.billingTimezone') }}</label>
            <select v-model="form.billing_timezone" :disabled="!canEdit" class="input mt-1 w-full">
              <option value="Asia/Shanghai">Asia/Shanghai (UTC+8)</option>
              <option value="UTC">UTC</option>
              <option value="America/Los_Angeles">America/Los_Angeles</option>
              <option value="America/New_York">America/New_York</option>
              <option value="Europe/London">Europe/London</option>
              <option value="Asia/Tokyo">Asia/Tokyo</option>
              <option value="Asia/Singapore">Asia/Singapore</option>
            </select>
            <p v-if="team.pending_billing_timezone" class="mt-1 text-xs text-amber-600 dark:text-amber-400">
              {{ t('team.settings.pendingTimezoneHint', { tz: team.pending_billing_timezone, at: formatDateTime(team.timezone_effective_at) }) }}
            </p>
          </div>
        </div>

        <div>
          <label class="input-label">{{ t('team.createModal.description') }}</label>
          <textarea v-model.trim="form.description" :disabled="!canEdit" rows="2" class="input mt-1 w-full" />
        </div>

        <div class="space-y-3">
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('team.settings.budgetOptionalHint') }}</p>
          <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
            <div>
              <label class="input-label">{{ t('team.common.dailyCap') }}</label>
              <input v-model.number="form.daily_budget_cap" :disabled="!canEdit" type="number" step="0.01" min="0" class="input mt-1 w-full" placeholder="0 = 不限" />
            </div>
            <div>
              <label class="input-label">{{ t('team.common.monthlyCap') }}</label>
              <input v-model.number="form.monthly_budget_cap" :disabled="!canEdit" type="number" step="0.01" min="0" class="input mt-1 w-full" placeholder="0 = 不限" />
            </div>
            <div>
              <label class="input-label">{{ t('team.members.alertThreshold') }}</label>
              <input v-model.number="form.alert_threshold_pct" :disabled="!canEdit" type="number" min="0" max="100" class="input mt-1 w-full" />
            </div>
            <div>
              <label class="input-label">低余额邮件提醒阈值</label>
              <input v-model.number="form.low_balance_alert_threshold" :disabled="!canEdit" type="number" step="0.01" min="0" class="input mt-1 w-full" placeholder="0 = 不提醒" />
            </div>
          </div>
        </div>

        <!-- Platform-Governed Team Quotas (Read-only for team owner; managed via membership tier or platform admin) -->
        <div class="rounded-2xl border border-gray-200/80 bg-gray-50/70 p-4 dark:border-dark-700 dark:bg-dark-900/40">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h4 class="text-xs font-semibold text-gray-800 dark:text-gray-200">平台核定配额（只读）</h4>
            <span class="text-[11px] text-gray-500 dark:text-gray-400">
              默认团队总池 50 并发、新成员默认 5 并发（取成员配额与个人并发较高值）；由团队等级 Lv.{{ team.membership_level ?? 0 }} 或平台管理员核定
            </span>
          </div>
          <div class="mt-3 grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
            <div class="rounded-xl border border-gray-100 bg-white px-3 py-2.5 dark:border-dark-700/70 dark:bg-dark-800">
              <div class="text-[11px] text-gray-500 dark:text-gray-400">团队并发总池</div>
              <div class="mt-0.5 font-mono text-sm font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ team.effective_concurrency ?? team.concurrency ?? 50 }}
              </div>
            </div>
            <div class="rounded-xl border border-gray-100 bg-white px-3 py-2.5 dark:border-dark-700/70 dark:bg-dark-800">
              <div class="text-[11px] text-gray-500 dark:text-gray-400">团队 RPM 上限</div>
              <div class="mt-0.5 font-mono text-sm font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ team.rpm_limit ? team.rpm_limit : t('team.common.unlimited') }}
              </div>
            </div>
            <div class="rounded-xl border border-gray-100 bg-white px-3 py-2.5 dark:border-dark-700/70 dark:bg-dark-800">
              <div class="text-[11px] text-gray-500 dark:text-gray-400">最大成员数</div>
              <div class="mt-0.5 font-mono text-sm font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ team.max_members ?? 50 }}
              </div>
            </div>
            <div class="rounded-xl border border-gray-100 bg-white px-3 py-2.5 dark:border-dark-700/70 dark:bg-dark-800">
              <div class="text-[11px] text-gray-500 dark:text-gray-400">团队最大 Key 数</div>
              <div class="mt-0.5 font-mono text-sm font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ team.max_api_keys ?? 200 }}
              </div>
            </div>
            <div class="rounded-xl border border-gray-100 bg-white px-3 py-2.5 dark:border-dark-700/70 dark:bg-dark-800">
              <div class="text-[11px] text-gray-500 dark:text-gray-400">团队声纹配额</div>
              <div class="mt-0.5 font-mono text-sm font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ team.effective_max_custom_voices ?? team.max_custom_voices ?? team.membership_max_custom_voices ?? 0 }} 个
              </div>
              <div class="mt-0.5 text-[10px] text-gray-400 dark:text-gray-500">
                <template v-if="(team.max_custom_voices ?? 3) === 0">管理员已禁用团队声纹</template>
                <template v-else>
                  基础 {{ team.max_custom_voices ?? 3 }} · 等级保底 {{ team.membership_max_custom_voices ?? 0 }}
                </template>
              </div>
            </div>
            <div class="rounded-xl border border-gray-100 bg-white px-3 py-2.5 dark:border-dark-700/70 dark:bg-dark-800">
              <div class="text-[11px] text-gray-500 dark:text-gray-400">团队云空间上限</div>
              <div class="mt-0.5 font-mono text-sm font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ formatQuotaMB(team.effective_storage_quota_mb ?? team.storage_quota_mb ?? 1024) }}
              </div>
              <div class="mt-0.5 text-[10px] text-gray-400 dark:text-gray-500">
                <template v-if="(team.storage_quota_mb ?? 1024) === 0">管理员已禁用团队云存储</template>
                <template v-else>
                  基础 {{ formatQuotaMB(team.storage_quota_mb ?? 1024) }} · 充值等级保底 {{ formatQuotaMB(team.membership_storage_quota_mb ?? 512) }}
                </template>
              </div>
            </div>
          </div>
        </div>

        <div>
          <label class="input-label">{{ t('team.members.allowedModelsHint') }}</label>
          <textarea v-model="form.allowed_models_text" :disabled="!canEdit" rows="2" class="input mt-1 w-full font-mono text-xs" />
        </div>

        <label class="flex cursor-pointer items-center gap-2 text-xs text-gray-700 dark:text-gray-200">
          <input v-model="form.allow_member_create_key" :disabled="!canEdit" type="checkbox" />
          <span>{{ t('team.settings.allowMemberCreateKey') }}</span>
        </label>

        <!-- Default Enterprise Invoice Profile -->
        <div class="border-t border-gray-100 pt-5 dark:border-dark-700">
          <h4 class="text-sm font-medium text-gray-900 dark:text-white">{{ t('team.settings.invoiceProfileTitle') }}</h4>
          <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">{{ t('team.settings.invoiceProfileHint') }}</p>
          <div class="mt-3 grid gap-4 sm:grid-cols-2">
            <div>
              <label class="input-label">企业抬头</label>
              <input v-model.trim="form.invoice_title" :disabled="!canEdit" maxlength="200" class="input mt-1 w-full" />
            </div>
            <div>
              <label class="input-label">纳税人识别号（税号）</label>
              <input v-model.trim="form.invoice_tax_id" :disabled="!canEdit" maxlength="64" class="input mt-1 w-full uppercase" />
            </div>
            <div>
              <label class="input-label">默认收票邮箱</label>
              <input v-model.trim="form.invoice_email" :disabled="!canEdit" type="email" maxlength="255" class="input mt-1 w-full" />
            </div>
            <div>
              <label class="input-label">联系电话（可选）</label>
              <input v-model.trim="form.invoice_phone" :disabled="!canEdit" maxlength="32" class="input mt-1 w-full" />
            </div>
          </div>
        </div>

        <div v-if="canEdit" class="flex justify-end">
          <button type="submit" class="btn btn-primary btn-sm" :disabled="saving">
            {{ saving ? t('team.common.saving') : t('team.common.save') }}
          </button>
        </div>
      </form>
    </div>

    <!-- Danger Zone (Owner Only) -->
    <div
      v-if="isOwner && team.status !== 'archived'"
      class="rounded-xl border border-red-200 bg-white p-5 dark:border-red-900/50 dark:bg-dark-800"
    >
      <h3 class="text-sm font-semibold text-red-700 dark:text-red-400">{{ t('team.settings.dangerTitle') }}</h3>
      <div class="mt-4 grid gap-4 lg:grid-cols-3">
        <div class="rounded-lg border border-gray-200 p-4 dark:border-dark-600">
          <p class="text-sm font-medium text-gray-900 dark:text-white">{{ t('team.settings.transferOwnerTitle') }}</p>
          <div class="mt-3 flex flex-wrap gap-2">
            <select v-model.number="transferTargetUserId" class="input !py-1.5 text-xs flex-1 min-w-[160px]">
              <option :value="0">选择活跃成员</option>
              <option v-for="m in transferableMembers" :key="m.user_id" :value="m.user_id">
                {{ m.username || m.email || `#${m.user_id}` }} ({{ t(`team.roles.${m.role}`) }})
              </option>
            </select>
            <button
              type="button"
              class="btn btn-secondary btn-sm"
              :disabled="!writesEnabled || transferTargetUserId <= 0"
              @click="showTransferOwnerConfirm = true"
            >
              {{ t('team.settings.transferOwnerBtn') }}
            </button>
          </div>
        </div>

        <div class="rounded-lg border border-amber-200 bg-amber-50/40 p-4 dark:border-amber-900/40 dark:bg-amber-950/20">
          <p class="text-sm font-medium text-amber-800 dark:text-amber-300">{{ t('team.settings.archiveTeamTitle') }}</p>
          <p class="mt-1 text-xs text-amber-700/90 dark:text-amber-300/80">{{ t('team.settings.archiveTeamDesc') }}</p>
          <button
            type="button"
            class="btn btn-sm mt-3 border border-amber-300 bg-amber-600 text-white hover:bg-amber-700 dark:border-amber-800"
            :disabled="!writesEnabled"
            @click="showArchiveConfirm = true"
          >
            {{ t('team.settings.archiveTeamBtn') }}
          </button>
        </div>

        <div class="rounded-lg border border-red-200 bg-red-50/40 p-4 dark:border-red-900/40 dark:bg-red-950/20">
          <p class="text-sm font-medium text-red-700 dark:text-red-300">{{ t('team.settings.deleteTeamTitle') }}</p>
          <p class="mt-1 text-xs text-red-600/90 dark:text-red-300/80">
            {{ team.can_delete ? t('team.settings.deleteTeamDesc') : t('team.settings.deleteTeamDisabledHint') }}
          </p>
          <button
            type="button"
            class="btn btn-sm mt-3 bg-red-600 text-white hover:bg-red-700 disabled:cursor-not-allowed disabled:opacity-50"
            :disabled="!writesEnabled || !team.can_delete"
            @click="showDeleteConfirm = true"
          >
            {{ t('team.settings.deleteTeamBtn') }}
          </button>
        </div>
      </div>
    </div>

    <!-- Audit Logs -->
    <div class="rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
      <div class="flex items-center justify-between border-b border-gray-100 px-5 py-4 dark:border-dark-700">
        <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('team.settings.auditTitle') }}</h3>
        <button type="button" class="btn btn-secondary btn-xs" @click="loadAuditLogs">
          {{ t('team.common.refresh') }}
        </button>
      </div>
      <div class="overflow-x-auto">
        <table class="min-w-full divide-y divide-gray-100 text-xs dark:divide-dark-700">
          <thead class="bg-gray-50/70 text-left font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
            <tr>
              <th class="px-5 py-3">时间</th>
              <th class="px-4 py-3">操作人</th>
              <th class="px-4 py-3">动作</th>
              <th class="px-4 py-3">目标</th>
              <th class="px-5 py-3">IP</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-if="auditLogs.length === 0">
              <td colspan="5" class="px-5 py-6 text-center text-gray-400">{{ t('team.common.noData') }}</td>
            </tr>
            <tr v-for="log in auditLogs" :key="log.id">
              <td class="px-5 py-2.5 text-gray-500 tabular-nums">{{ formatDateTime(log.created_at) }}</td>
              <td class="px-4 py-2.5 text-gray-800 dark:text-gray-200">{{ actorLabel(log.actor_user_id) }}</td>
              <td class="px-4 py-2.5 font-mono text-gray-700 dark:text-gray-300">{{ log.action }}</td>
              <td class="px-4 py-2.5 text-gray-500">{{ log.target_type ? `${log.target_type}:${log.target_id}` : '—' }}</td>
              <td class="px-5 py-2.5 font-mono text-gray-400">{{ log.ip_address || '—' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Confirm Transfer Owner Dialog -->
    <BaseDialog :show="showTransferOwnerConfirm" :title="t('team.settings.transferOwnerTitle')" width="normal" @close="showTransferOwnerConfirm = false">
      <p class="text-sm text-gray-700 dark:text-gray-200">
        {{ t('team.settings.transferOwnerConfirm', { name: actorLabel(transferTargetUserId) }) }}
      </p>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="showTransferOwnerConfirm = false">{{ t('team.common.cancel') }}</button>
          <button type="button" class="btn btn-primary" :disabled="processingDanger" @click="executeTransferOwner">
            {{ t('team.common.confirm') }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- Confirm Archive Team Dialog -->
    <BaseDialog :show="showArchiveConfirm" :title="t('team.settings.archiveTeamTitle')" width="normal" @close="showArchiveConfirm = false">
      <p class="text-sm text-gray-700 dark:text-gray-200">
        {{ t('team.settings.archiveTeamConfirm', { name: team.name }) }}
      </p>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="showArchiveConfirm = false">{{ t('team.common.cancel') }}</button>
          <button type="button" class="btn bg-amber-600 text-white hover:bg-amber-700" :disabled="processingDanger" @click="executeArchive">
            {{ t('team.common.confirm') }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- Confirm Delete Empty Team Dialog -->
    <BaseDialog :show="showDeleteConfirm" :title="t('team.settings.deleteTeamTitle')" width="normal" @close="showDeleteConfirm = false">
      <p class="text-sm text-gray-700 dark:text-gray-200">
        {{ t('team.settings.deleteTeamConfirm', { name: team.name }) }}
      </p>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="showDeleteConfirm = false">{{ t('team.common.cancel') }}</button>
          <button type="button" class="btn bg-red-600 text-white hover:bg-red-700" :disabled="processingDanger" @click="executeDelete">
            {{ t('team.common.confirm') }}
          </button>
        </div>
      </template>
    </BaseDialog>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { teamAPI } from '@/api/team'
import { useAppStore } from '@/stores/app'
import type { Team, TeamAuditEntry, TeamMember } from '@/types/team'
import { extractTeamErrorMessage, formatDateTime, isTeamOwnerRole, parseCsvTokens } from '../utils'
import { formatStorageMB as formatQuotaMB } from '@/api/digitalAsset'

const props = defineProps<{
  team: Team
  members: TeamMember[]
  writesEnabled: boolean
}>()

const emit = defineEmits<{ (event: 'updated'): void }>()

const { t } = useI18n()
const appStore = useAppStore()

const isOwner = computed(() => isTeamOwnerRole(props.team.role))
const canEdit = computed(() => isOwner.value && props.writesEnabled && props.team.status !== 'archived')
const transferableMembers = computed(() => props.members.filter((m) => m.status === 'active' && m.role !== 'owner'))

const saving = ref(false)
const auditLogs = ref<TeamAuditEntry[]>([])
const transferTargetUserId = ref(0)
const showTransferOwnerConfirm = ref(false)
const showArchiveConfirm = ref(false)
const showDeleteConfirm = ref(false)
const processingDanger = ref(false)

const form = reactive({
  name: '',
  description: '',
  billing_timezone: 'Asia/Shanghai',
  daily_budget_cap: 0,
  monthly_budget_cap: 0,
  alert_threshold_pct: 80,
  low_balance_alert_threshold: 0,
  concurrency: 20,
  rpm_limit: 0,
  max_members: 50,
  max_api_keys: 200,
  allow_member_create_key: false,
  allowed_models_text: '',
  invoice_title: '',
  invoice_tax_id: '',
  invoice_email: '',
  invoice_phone: '',
})

function syncFormFromTeam() {
  form.name = props.team.name
  form.description = props.team.description || ''
  form.billing_timezone = props.team.billing_timezone || 'Asia/Shanghai'
  form.daily_budget_cap = props.team.daily_budget_cap ?? 0
  form.monthly_budget_cap = props.team.monthly_budget_cap ?? 0
  form.alert_threshold_pct = props.team.alert_threshold_pct ?? 80
  form.low_balance_alert_threshold = props.team.low_balance_alert_threshold ?? 0
  form.concurrency = props.team.concurrency ?? 20
  form.rpm_limit = props.team.rpm_limit ?? 0
  form.max_members = props.team.max_members ?? 50
  form.max_api_keys = props.team.max_api_keys ?? 200
  form.allow_member_create_key = Boolean(props.team.allow_member_create_key)
  form.allowed_models_text = (props.team.allowed_models || []).join(', ')
  form.invoice_title = props.team.invoice_profile?.title || ''
  form.invoice_tax_id = props.team.invoice_profile?.tax_identifier || ''
  form.invoice_email = props.team.invoice_profile?.recipient_email || ''
  form.invoice_phone = props.team.invoice_profile?.recipient_phone || ''
}

function actorLabel(uid: number): string {
  if (!uid) return 'System'
  const m = props.members.find((item) => item.user_id === uid)
  return m ? m.username || m.email || `#${uid}` : `#${uid}`
}

async function submitSettings() {
  if (!canEdit.value) return
  saving.value = true
  try {
    const hasInvoiceProfile = Boolean(form.invoice_title || form.invoice_tax_id || form.invoice_email || form.invoice_phone)
    await teamAPI.updateTeam(props.team.id, {
      name: form.name,
      description: form.description,
      billing_timezone: form.billing_timezone,
      daily_budget_cap: Number(form.daily_budget_cap) || 0,
      monthly_budget_cap: Number(form.monthly_budget_cap) || 0,
      alert_threshold_pct: Number(form.alert_threshold_pct) || 0,
      low_balance_alert_threshold: Number(form.low_balance_alert_threshold) || 0,
      allow_member_create_key: form.allow_member_create_key,
      allowed_models: parseCsvTokens(form.allowed_models_text),
      invoice_profile: hasInvoiceProfile
        ? {
            title_type: 'enterprise',
            title: form.invoice_title,
            tax_identifier: form.invoice_tax_id,
            recipient_email: form.invoice_email,
            recipient_phone: form.invoice_phone,
          }
        : {},
    })
    appStore.showSuccess(t('team.common.save'))
    emit('updated')
    await loadAuditLogs()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    saving.value = false
  }
}

async function executeTransferOwner() {
  if (transferTargetUserId.value <= 0) return
  processingDanger.value = true
  try {
    await teamAPI.transferOwner(props.team.id, transferTargetUserId.value)
    appStore.showSuccess(t('team.common.save'))
    showTransferOwnerConfirm.value = false
    emit('updated')
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    processingDanger.value = false
  }
}

async function executeArchive() {
  processingDanger.value = true
  try {
    await teamAPI.archiveTeam(props.team.id)
    appStore.showSuccess(t('team.status.archived'))
    showArchiveConfirm.value = false
    emit('updated')
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    processingDanger.value = false
  }
}

async function executeDelete() {
  processingDanger.value = true
  try {
    await teamAPI.deleteTeam(props.team.id)
    appStore.showSuccess(t('team.settings.deletedSuccess'))
    showDeleteConfirm.value = false
    emit('updated')
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    processingDanger.value = false
  }
}

async function loadAuditLogs() {
  try {
    auditLogs.value = await teamAPI.listAuditLogs(props.team.id, { limit: 50 })
  } catch {
    auditLogs.value = []
  }
}

watch(
  () => props.team,
  () => {
    syncFormFromTeam()
    void loadAuditLogs()
  },
  { immediate: true, deep: true }
)
</script>
