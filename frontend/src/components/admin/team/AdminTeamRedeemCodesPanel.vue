<template>
  <div class="space-y-5">
    <!-- Filters & Actions Bar -->
    <div class="rounded-xl border border-gray-200 bg-white p-4 dark:border-dark-700 dark:bg-dark-800">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex flex-wrap items-center gap-2">
          <select
            v-model="filters.code_action"
            class="input w-40 text-xs"
            @change="loadCodes(1)"
          >
            <option value="">全部类型</option>
            <option value="seat_subscription">{{ t('team.subscription.actions.seat_subscription') }}</option>
            <option value="add_seats">{{ t('team.subscription.actions.add_seats') }}</option>
            <option value="topup_pool">{{ t('team.subscription.actions.topup_pool') }}</option>
          </select>

          <select
            v-model="filters.status"
            class="input w-32 text-xs"
            @change="loadCodes(1)"
          >
            <option value="">全部状态</option>
            <option value="unused">{{ t('team.subscription.codeStatuses.unused') }}</option>
            <option value="used">{{ t('team.subscription.codeStatuses.used') }}</option>
            <option value="disabled">{{ t('team.subscription.codeStatuses.disabled') }}</option>
            <option value="expired">{{ t('team.subscription.codeStatuses.expired') }}</option>
          </select>

          <input
            v-model.trim="filters.search"
            type="text"
            class="input w-52 text-xs"
            placeholder="搜索 ID 或码后缀..."
            @keyup.enter="loadCodes(1)"
          />
          <button type="button" class="btn btn-secondary btn-xs" @click="loadCodes(1)">
            查询
          </button>
        </div>

        <div class="flex items-center gap-2">
          <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="loadCodes(page)">
            {{ t('team.common.refresh') }}
          </button>
          <button
            type="button"
            class="btn btn-primary btn-sm"
            data-test="admin-generate-codes-btn"
            @click="openGenerateModal"
          >
            {{ t('team.subscription.adminCodes.generateBtn') }}
          </button>
        </div>
      </div>
    </div>

    <!-- Codes Table -->
    <div class="rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
      <div class="overflow-x-auto">
        <table class="min-w-full divide-y divide-gray-100 text-sm dark:divide-dark-700">
          <thead class="bg-gray-50/70 text-left text-xs font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
            <tr>
              <th class="px-5 py-3">ID / 脱敏码</th>
              <th class="px-4 py-3">类型与规格</th>
              <th class="px-4 py-3">状态</th>
              <th class="px-4 py-3">限定 / 核销信息</th>
              <th class="px-4 py-3">截止 / 创建时间</th>
              <th class="px-5 py-3 text-right">{{ t('team.common.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-if="loading">
              <td colspan="6" class="px-5 py-8 text-center text-xs text-gray-400">{{ t('common.loading') }}</td>
            </tr>
            <tr v-else-if="items.length === 0">
              <td colspan="6" class="px-5 py-8 text-center text-xs text-gray-400">{{ t('team.common.noData') }}</td>
            </tr>
            <tr v-for="item in items" :key="item.id" class="hover:bg-gray-50/60 dark:hover:bg-dark-700/30">
              <td class="px-5 py-3">
                <p class="whitespace-nowrap font-mono text-xs font-semibold text-gray-900 dark:text-white">{{ item.code_hint }}</p>
                <p class="mt-0.5 font-mono text-[11px] text-gray-400">#{{ item.id }}</p>
              </td>
              <td class="px-4 py-3 text-xs">
                <span class="inline-flex whitespace-nowrap rounded-md bg-indigo-50 px-2 py-0.5 font-medium text-indigo-700 dark:bg-indigo-950/40 dark:text-indigo-300">
                  {{ t(`team.subscription.actions.${item.code_action}`) }}
                </span>
                <div class="mt-1 text-gray-600 tabular-nums dark:text-gray-300">
                  <template v-if="item.code_action === 'seat_subscription'">
                    {{ item.seat_count }} 席 × {{ formatDecimalCredit(item.per_seat_quota, item.currency) }} · {{ item.cycle_days }}天 × {{ item.cycle_count }}期
                    <span v-if="item.pool_quota && Number(item.pool_quota) > 0">
                      · 池 {{ formatDecimalCredit(item.pool_quota, item.currency) }}
                    </span>
                  </template>
                  <template v-else-if="item.code_action === 'add_seats'">
                    +{{ item.seat_count }} 席 × {{ formatDecimalCredit(item.per_seat_quota, item.currency) }}
                  </template>
                  <template v-else>
                    +{{ formatDecimalCredit(item.pool_quota, item.currency) }}（当期池）
                  </template>
                </div>
                <div v-if="item.notes" class="mt-0.5 truncate max-w-[260px] text-[11px] text-gray-400" :title="item.notes">
                  {{ item.notes }}
                </div>
              </td>
              <td class="px-4 py-3">
                <span class="inline-flex whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-medium" :class="codeStatusClass(item.status)">
                  {{ t(`team.subscription.codeStatuses.${item.status}`) }}
                </span>
                <div v-if="item.allow_create_team" class="mt-1">
                  <span class="inline-flex whitespace-nowrap rounded bg-emerald-50 px-1.5 py-0.5 text-[10px] font-medium text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300">
                    可一键建队
                  </span>
                </div>
              </td>
              <td class="px-4 py-3 text-xs text-gray-600 dark:text-gray-300">
                <div v-if="item.bind_team_id">限定团队 #{{ item.bind_team_id }}</div>
                <div v-if="item.used_by_team_id" class="font-medium text-gray-900 dark:text-white">
                  已兑团队 #{{ item.used_by_team_id }}（UID #{{ item.used_by_user_id }}）
                </div>
                <div v-if="item.used_at" class="text-[11px] text-gray-400 tabular-nums">
                  {{ formatDateTime(item.used_at) }}
                </div>
                <span v-if="!item.bind_team_id && !item.used_by_team_id" class="text-gray-400">—</span>
              </td>
              <td class="px-4 py-3 text-xs text-gray-500 tabular-nums dark:text-gray-400">
                <div>截止：{{ item.expires_at ? formatDateTime(item.expires_at) : '不限' }}</div>
                <div class="mt-0.5 text-[11px] text-gray-400">创建：{{ formatDateTime(item.created_at) }}</div>
              </td>
              <td class="px-5 py-3 text-right">
                <div v-if="item.status !== 'used'" class="inline-flex flex-wrap justify-end gap-1.5">
                  <button type="button" class="btn btn-secondary btn-xs" @click="openEditModal(item)">
                    {{ t('team.subscription.adminCodes.editBtn') }}
                  </button>
                  <button
                    v-if="item.status === 'unused' || item.status === 'disabled'"
                    type="button"
                    class="btn btn-secondary btn-xs"
                    @click="toggleCodeStatus(item)"
                  >
                    {{ item.status === 'unused' ? t('team.subscription.adminCodes.disableBtn') : t('team.subscription.adminCodes.enableBtn') }}
                  </button>
                  <button
                    type="button"
                    class="btn btn-xs border border-red-300 bg-red-50 text-red-700 hover:bg-red-100 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300"
                    @click="deleteTarget = item"
                  >
                    {{ t('team.subscription.adminCodes.deleteBtn') }}
                  </button>
                </div>
                <span v-else class="text-xs text-gray-400">—</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- Pagination -->
      <div
        v-if="pages > 1"
        class="flex items-center justify-between border-t border-gray-100 px-5 py-3 text-xs text-gray-500 dark:border-dark-700 dark:text-gray-400"
      >
        <span>共 {{ total }} 条 · 第 {{ page }} / {{ pages }} 页</span>
        <div class="flex gap-2">
          <button
            type="button"
            class="btn btn-secondary btn-xs"
            :disabled="page <= 1 || loading"
            @click="loadCodes(page - 1)"
          >
            上一页
          </button>
          <button
            type="button"
            class="btn btn-secondary btn-xs"
            :disabled="page >= pages || loading"
            @click="loadCodes(page + 1)"
          >
            下一页
          </button>
        </div>
      </div>
    </div>

    <!-- Batch Generate Modal -->
    <BaseDialog
      :show="showGenerateModal"
      :title="t('team.subscription.adminCodes.generateTitle')"
      width="normal"
      @close="showGenerateModal = false"
    >
      <form id="admin-generate-team-codes-form" class="space-y-4" @submit.prevent="submitGenerate">
        <div class="grid gap-3 sm:grid-cols-2">
          <div>
            <label class="input-label">{{ t('team.subscription.adminCodes.actionLabel') }}</label>
            <select v-model="genForm.code_action" class="input mt-1 w-full text-sm" @change="regenerateIdemKey">
              <option value="seat_subscription">{{ t('team.subscription.actions.seat_subscription') }}</option>
              <option value="add_seats">{{ t('team.subscription.actions.add_seats') }}</option>
              <option value="topup_pool">{{ t('team.subscription.actions.topup_pool') }}</option>
            </select>
          </div>
          <div>
            <label class="input-label">{{ t('team.subscription.adminCodes.countLabel') }}</label>
            <input
              v-model.number="genForm.count"
              type="number"
              min="1"
              max="100"
              required
              class="input mt-1 w-full"
              @input="regenerateIdemKey"
            />
          </div>
        </div>

        <!-- Seat Fields (seat_subscription & add_seats) -->
        <div v-if="genForm.code_action !== 'topup_pool'" class="grid gap-3 sm:grid-cols-2">
          <div>
            <label class="input-label">{{ t('team.subscription.adminCodes.seatCountLabel') }}</label>
            <input
              v-model.number="genForm.seat_count"
              type="number"
              min="1"
              max="1000"
              required
              class="input mt-1 w-full"
              @input="regenerateIdemKey"
            />
          </div>
          <div>
            <label class="input-label">{{ t('team.subscription.adminCodes.perSeatQuotaLabel') }}</label>
            <input
              v-model.trim="genForm.per_seat_quota"
              type="text"
              inputmode="decimal"
              required
              placeholder="例如 200"
              class="input mt-1 w-full font-mono text-xs"
              @input="regenerateIdemKey"
            />
          </div>
        </div>

        <!-- Cycle Fields (seat_subscription only) -->
        <div v-if="genForm.code_action === 'seat_subscription'" class="grid gap-3 sm:grid-cols-2">
          <div>
            <label class="input-label">{{ t('team.subscription.adminCodes.cycleDaysLabel') }}</label>
            <input
              v-model.number="genForm.cycle_days"
              type="number"
              min="1"
              max="31"
              required
              class="input mt-1 w-full"
              @input="regenerateIdemKey"
            />
          </div>
          <div>
            <label class="input-label">{{ t('team.subscription.adminCodes.cycleCountLabel') }}</label>
            <input
              v-model.number="genForm.cycle_count"
              type="number"
              min="1"
              max="24"
              required
              class="input mt-1 w-full"
              @input="regenerateIdemKey"
            />
          </div>
        </div>

        <!-- Pool Quota (seat_subscription optional / topup_pool required) -->
        <div v-if="genForm.code_action === 'seat_subscription' || genForm.code_action === 'topup_pool'">
          <label class="input-label">{{ t('team.subscription.adminCodes.poolQuotaLabel') }}</label>
          <input
            v-model.trim="genForm.pool_quota"
            type="text"
            inputmode="decimal"
            :required="genForm.code_action === 'topup_pool'"
            :placeholder="genForm.code_action === 'topup_pool' ? '例如 500' : '0'"
            class="input mt-1 w-full font-mono text-xs"
            @input="regenerateIdemKey"
          />
          <p v-if="genForm.code_action === 'seat_subscription'" class="mt-1 text-[11px] text-gray-400">
            {{ t('team.subscription.adminCodes.poolQuotaOptionalHint') }}
          </p>
        </div>

        <!-- Create team flag (seat_subscription only, mutually exclusive with bind_team_id) -->
        <label
          v-if="genForm.code_action === 'seat_subscription'"
          class="flex cursor-pointer items-center gap-2 text-xs text-gray-700 dark:text-gray-200"
        >
          <input
            v-model="genForm.allow_create_team"
            type="checkbox"
            @change="onToggleAllowCreateTeam"
          />
          <span>{{ t('team.subscription.adminCodes.allowCreateTeamLabel') }}</span>
        </label>

        <div class="grid gap-3 sm:grid-cols-2">
          <div>
            <label class="input-label">{{ t('team.subscription.adminCodes.bindTeamLabel') }}</label>
            <input
              v-model.trim="genForm.bind_team_id"
              type="number"
              min="1"
              :disabled="genForm.code_action === 'seat_subscription' && genForm.allow_create_team"
              placeholder="留空不限定"
              class="input mt-1 w-full"
              @input="regenerateIdemKey"
            />
          </div>
          <div>
            <label class="input-label">{{ t('team.subscription.adminCodes.expiresAtLabel') }}</label>
            <input
              v-model="genForm.expires_at_local"
              type="datetime-local"
              class="input mt-1 w-full text-xs"
              @input="regenerateIdemKey"
            />
          </div>
        </div>

        <div>
          <label class="input-label">{{ t('team.subscription.adminCodes.notesLabel') }}</label>
          <input
            v-model.trim="genForm.notes"
            maxlength="500"
            class="input mt-1 w-full text-xs"
            placeholder="例如：XX科技 2027年1月 10席企业包"
            @input="regenerateIdemKey"
          />
        </div>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="showGenerateModal = false">
            {{ t('team.common.cancel') }}
          </button>
          <button
            type="submit"
            form="admin-generate-team-codes-form"
            class="btn btn-primary"
            :disabled="generating"
            data-test="admin-generate-codes-submit"
          >
            {{ generating ? t('team.common.saving') : t('team.common.create') }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- One-Time Plaintext Code Receipt Modal -->
    <BaseDialog
      :show="createdReceipt.length > 0"
      :title="t('team.subscription.adminCodes.receiptTitle')"
      width="wide"
      @close="createdReceipt = []"
    >
      <div class="space-y-4">
        <div class="rounded-xl border border-amber-200 bg-amber-50/80 p-3 text-xs text-amber-800 dark:border-amber-900/50 dark:bg-amber-950/30 dark:text-amber-200">
          {{ t('team.subscription.adminCodes.receiptWarning') }}
        </div>
        <div class="max-h-72 overflow-y-auto rounded-lg border border-gray-200 bg-gray-50 p-3 font-mono text-xs dark:border-dark-600 dark:bg-dark-900">
          <div
            v-for="item in createdReceipt"
            :key="item.id"
            class="flex items-center justify-between gap-2 border-b border-gray-200/70 py-1.5 last:border-b-0 dark:border-dark-700"
          >
            <span class="select-all text-gray-900 dark:text-gray-100">{{ item.code || item.code_hint }}</span>
            <span class="text-[11px] text-gray-400">#{{ item.id }}</span>
          </div>
        </div>
        <div class="flex flex-wrap gap-2">
          <button
            type="button"
            class="btn btn-primary btn-sm"
            data-test="admin-codes-copy-all-btn"
            @click="copyAllReceiptCodes"
          >
            {{ t('team.subscription.adminCodes.copyAllBtn') }}
          </button>
          <button type="button" class="btn btn-secondary btn-sm" @click="exportReceiptCsv">
            {{ t('team.subscription.adminCodes.exportCsvBtn') }}
          </button>
        </div>
      </div>
      <template #footer>
        <button type="button" class="btn btn-secondary" @click="createdReceipt = []">
          {{ t('team.common.close') }}
        </button>
      </template>
    </BaseDialog>

    <!-- Edit Unused Code Modal -->
    <BaseDialog
      :show="!!editTarget"
      :title="t('team.subscription.adminCodes.editTitle')"
      width="normal"
      @close="editTarget = null"
    >
      <form v-if="editTarget" id="admin-edit-team-code-form" class="space-y-4" @submit.prevent="submitEdit">
        <p class="font-mono text-xs text-gray-500">#{{ editTarget.id }} · {{ editTarget.code_hint }}</p>
        <div>
          <label class="input-label">状态</label>
          <select v-model="editForm.status" class="input mt-1 w-full text-sm">
            <option value="unused">{{ t('team.subscription.codeStatuses.unused') }}</option>
            <option value="disabled">{{ t('team.subscription.codeStatuses.disabled') }}</option>
          </select>
        </div>
        <div>
          <label class="input-label">{{ t('team.subscription.adminCodes.expiresAtLabel') }}</label>
          <div class="mt-1 flex gap-2">
            <input v-model="editForm.expires_at_local" type="datetime-local" class="input flex-1 text-xs" />
            <button
              type="button"
              class="btn btn-secondary btn-xs"
              @click="editForm.expires_at_local = ''; editForm.clear_expires_at = true"
            >
              清空期限
            </button>
          </div>
        </div>
        <div>
          <label class="input-label">{{ t('team.subscription.adminCodes.notesLabel') }}</label>
          <input v-model.trim="editForm.notes" maxlength="500" class="input mt-1 w-full text-xs" />
        </div>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="editTarget = null">{{ t('team.common.cancel') }}</button>
          <button type="submit" form="admin-edit-team-code-form" class="btn btn-primary" :disabled="savingEdit">
            {{ savingEdit ? t('team.common.saving') : t('team.common.save') }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- Delete Unused Code Confirm Modal -->
    <BaseDialog
      :show="!!deleteTarget"
      :title="t('team.subscription.adminCodes.deleteBtn')"
      width="normal"
      @close="deleteTarget = null"
    >
      <p v-if="deleteTarget" class="text-sm text-gray-700 dark:text-gray-200">
        {{ t('team.subscription.adminCodes.deleteConfirm', { hint: deleteTarget.code_hint }) }}
      </p>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="deleteTarget = null">{{ t('team.common.cancel') }}</button>
          <button
            type="button"
            class="btn border border-red-300 bg-red-600 text-white hover:bg-red-700"
            :disabled="deleting"
            @click="confirmDeleteCode"
          >
            {{ deleting ? t('team.common.saving') : t('team.common.confirm') }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <TotpStepUpDialog :controller="stepUp" />
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { adminTeamAPI } from '@/api/team'
import { useAppStore } from '@/stores/app'
import { useStepUp } from '@/composables/useStepUp'
import type {
  TeamRedeemCode,
  TeamRedeemCodeAction,
  TeamRedeemCodeCreateRequest,
  TeamRedeemCodePatchRequest,
  TeamRedeemCodeStatus,
} from '@/types/team'
import {
  extractTeamErrorMessage,
  formatDateTime,
  formatDecimalCredit,
  generateIdempotencyKey,
  triggerBlobDownload,
} from '@/features/team-workspace/utils'

const { t } = useI18n()
const appStore = useAppStore()
const stepUp = useStepUp()

const loading = ref(false)
const items = ref<TeamRedeemCode[]>([])
const page = ref(1)
const pageSize = 20
const total = ref(0)
const pages = ref(0)

const filters = reactive<{
  status: TeamRedeemCodeStatus | ''
  code_action: TeamRedeemCodeAction | ''
  search: string
}>({
  status: '',
  code_action: '',
  search: '',
})

const showGenerateModal = ref(false)
const generating = ref(false)
const createdReceipt = ref<TeamRedeemCode[]>([])
const genIdemKey = ref(generateIdempotencyKey('admin-team-codes'))
const genForm = reactive({
  count: 1,
  code_action: 'seat_subscription' as TeamRedeemCodeAction,
  seat_count: 5,
  per_seat_quota: '200',
  cycle_days: 30,
  cycle_count: 1,
  pool_quota: '',
  allow_create_team: true,
  bind_team_id: '',
  expires_at_local: '',
  notes: '',
})

const editTarget = ref<TeamRedeemCode | null>(null)
const savingEdit = ref(false)
const editForm = reactive({
  status: 'unused' as 'unused' | 'disabled',
  expires_at_local: '',
  clear_expires_at: false,
  notes: '',
})

const deleteTarget = ref<TeamRedeemCode | null>(null)
const deleting = ref(false)

function codeStatusClass(status: TeamRedeemCodeStatus): string {
  if (status === 'unused') return 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300'
  if (status === 'used') return 'bg-blue-50 text-blue-700 dark:bg-blue-950/40 dark:text-blue-300'
  if (status === 'disabled') return 'bg-amber-50 text-amber-700 dark:bg-amber-950/40 dark:text-amber-300'
  return 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-gray-400'
}

function regenerateIdemKey() {
  genIdemKey.value = generateIdempotencyKey('admin-team-codes')
}

function onToggleAllowCreateTeam() {
  if (genForm.allow_create_team) {
    genForm.bind_team_id = ''
  }
  regenerateIdemKey()
}

function toLocalDateTimeInput(iso?: string | null): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

async function loadCodes(targetPage = 1) {
  loading.value = true
  try {
    const res = await adminTeamAPI.listRedeemCodes({
      status: filters.status,
      code_action: filters.code_action,
      search: filters.search,
      page: targetPage,
      page_size: pageSize,
    })
    items.value = res.items
    total.value = res.total
    page.value = res.page
    pages.value = res.pages
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    loading.value = false
  }
}

function openGenerateModal() {
  genForm.count = 1
  genForm.code_action = 'seat_subscription'
  genForm.seat_count = 5
  genForm.per_seat_quota = '200'
  genForm.cycle_days = 30
  genForm.cycle_count = 1
  genForm.pool_quota = ''
  genForm.allow_create_team = true
  genForm.bind_team_id = ''
  genForm.expires_at_local = ''
  genForm.notes = ''
  regenerateIdemKey()
  showGenerateModal.value = true
}

async function submitGenerate() {
  generating.value = true
  try {
    const payload: TeamRedeemCodeCreateRequest = {
      count: Number(genForm.count),
      code_action: genForm.code_action,
      idempotency_key: genIdemKey.value,
    }
    if (genForm.code_action === 'seat_subscription') {
      payload.seat_count = Number(genForm.seat_count)
      payload.per_seat_quota = genForm.per_seat_quota.trim()
      payload.cycle_days = Number(genForm.cycle_days)
      payload.cycle_count = Number(genForm.cycle_count)
      if (genForm.pool_quota.trim() && Number(genForm.pool_quota.trim()) > 0) {
        payload.pool_quota = genForm.pool_quota.trim()
      }
      if (genForm.allow_create_team) {
        payload.allow_create_team = true
      }
    } else if (genForm.code_action === 'add_seats') {
      payload.seat_count = Number(genForm.seat_count)
      payload.per_seat_quota = genForm.per_seat_quota.trim()
    } else if (genForm.code_action === 'topup_pool') {
      payload.pool_quota = genForm.pool_quota.trim()
    }

    const bindTeamNum = Number(genForm.bind_team_id)
    if (Number.isInteger(bindTeamNum) && bindTeamNum > 0 && !payload.allow_create_team) {
      payload.bind_team_id = bindTeamNum
    }
    if (genForm.expires_at_local) {
      payload.expires_at = new Date(genForm.expires_at_local).toISOString()
    }
    if (genForm.notes.trim()) {
      payload.notes = genForm.notes.trim()
    }

    const created = await stepUp.run(() => adminTeamAPI.createRedeemCodes(payload))
    showGenerateModal.value = false
    createdReceipt.value = created
    appStore.showSuccess(t('team.subscription.adminCodes.generateSuccess', { count: created.length }))
    await loadCodes(1)
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    generating.value = false
  }
}

async function copyAllReceiptCodes() {
  const text = createdReceipt.value.map((item) => item.code || item.code_hint).join('\n')
  try {
    await navigator.clipboard.writeText(text)
    appStore.showSuccess(t('team.subscription.adminCodes.copiedAll'))
  } catch {
    appStore.showError('复制失败，请手动选中复制')
  }
}

function escapeCsvCell(raw: string): string {
  const safe = /^[=+\-@\t\r]/.test(raw) ? `'${raw}` : raw
  return `"${safe.replace(/"/g, '""')}"`
}

function exportReceiptCsv() {
  const header = ['id', 'code', 'action', 'seat_count', 'per_seat_quota', 'cycle_days', 'cycle_count', 'pool_quota', 'allow_create_team', 'expires_at', 'notes']
  const rows = createdReceipt.value.map((item) => [
    String(item.id),
    escapeCsvCell(item.code || item.code_hint),
    escapeCsvCell(item.code_action),
    item.seat_count != null ? String(item.seat_count) : '',
    item.per_seat_quota ?? '',
    item.cycle_days != null ? String(item.cycle_days) : '',
    item.cycle_count != null ? String(item.cycle_count) : '',
    item.pool_quota ?? '',
    item.allow_create_team ? 'true' : 'false',
    item.expires_at ?? '',
    escapeCsvCell(item.notes || ''),
  ])
  const csv = '\uFEFF' + [header.join(','), ...rows.map((r) => r.join(','))].join('\n')
  triggerBlobDownload(new Blob([csv], { type: 'text/csv;charset=utf-8' }), `team-redeem-codes-${Date.now()}.csv`)
}

function openEditModal(item: TeamRedeemCode) {
  editTarget.value = item
  editForm.status = item.status === 'disabled' ? 'disabled' : 'unused'
  editForm.expires_at_local = toLocalDateTimeInput(item.expires_at)
  editForm.clear_expires_at = false
  editForm.notes = item.notes || ''
}

async function submitEdit() {
  if (!editTarget.value) return
  savingEdit.value = true
  try {
    const payload: TeamRedeemCodePatchRequest = {
      status: editForm.status,
      notes: editForm.notes,
    }
    if (editForm.clear_expires_at) {
      payload.expires_at = null
    } else if (editForm.expires_at_local) {
      payload.expires_at = new Date(editForm.expires_at_local).toISOString()
    }
    await stepUp.run(() => adminTeamAPI.updateRedeemCode(editTarget.value!.id, payload))
    appStore.showSuccess(t('team.common.save'))
    editTarget.value = null
    await loadCodes(page.value)
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    savingEdit.value = false
  }
}

async function toggleCodeStatus(item: TeamRedeemCode) {
  try {
    const nextStatus = item.status === 'unused' ? 'disabled' : 'unused'
    await stepUp.run(() => adminTeamAPI.updateRedeemCode(item.id, { status: nextStatus }))
    await loadCodes(page.value)
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  }
}

async function confirmDeleteCode() {
  if (!deleteTarget.value) return
  deleting.value = true
  try {
    await stepUp.run(() => adminTeamAPI.deleteRedeemCode(deleteTarget.value!.id))
    deleteTarget.value = null
    await loadCodes(page.value)
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    deleting.value = false
  }
}

onMounted(() => {
  void loadCodes(1)
})
</script>
