<template>
  <div class="space-y-6">
    <!-- Quota Overview -->
    <div class="rounded-2xl border border-gray-200/80 bg-white p-5 dark:border-white/[0.08] dark:bg-dark-800">
      <div class="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h3 class="text-base font-semibold text-gray-900 dark:text-white">团队共享声纹资产</h3>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            团队声纹归团队所有，全员可在 CLI / Web TTS 与团队 API Key 中共享调用；删除时同步清理上游供应商槽位。
          </p>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <button
            type="button"
            class="btn btn-secondary btn-sm"
            :disabled="loading"
            @click="loadVoices"
          >
            刷新
          </button>
          <button
            v-if="writesEnabled && team.status === 'active'"
            type="button"
            class="btn btn-primary btn-sm"
            data-test="open-voice-quota-request-btn"
            @click="openRequestModal"
          >
            申请团队声纹配额
          </button>
        </div>
      </div>

      <div class="mt-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
        <div class="rounded-xl bg-gray-50/90 px-3.5 py-3 dark:bg-dark-900/60">
          <div class="text-[11px] text-gray-500 dark:text-gray-400">
            团队总配额（Lv.{{ summary?.membership_level ?? team.membership_level ?? 0 }}）
          </div>
          <div class="mt-1 font-mono text-xl font-bold tabular-nums text-gray-900 dark:text-white">
            {{ summary?.max_voices ?? team.membership_max_custom_voices ?? 0 }}
          </div>
        </div>
        <div class="rounded-xl bg-gray-50/90 px-3.5 py-3 dark:bg-dark-900/60">
          <div class="text-[11px] text-gray-500 dark:text-gray-400">已创建声纹</div>
          <div class="mt-1 font-mono text-xl font-bold tabular-nums text-gray-900 dark:text-white">
            {{ summary?.used_voices ?? 0 }}
          </div>
        </div>
        <div class="rounded-xl bg-gray-50/90 px-3.5 py-3 dark:bg-dark-900/60">
          <div class="text-[11px] text-gray-500 dark:text-gray-400">已批待用许可</div>
          <div class="mt-1 font-mono text-xl font-bold tabular-nums text-amber-600 dark:text-amber-300">
            {{ summary?.reserved_grants ?? 0 }}
          </div>
        </div>
        <div class="rounded-xl bg-gray-50/90 px-3.5 py-3 dark:bg-dark-900/60">
          <div class="text-[11px] text-gray-500 dark:text-gray-400">剩余可审批</div>
          <div class="mt-1 font-mono text-xl font-bold tabular-nums text-emerald-600 dark:text-emerald-400">
            {{ summary?.available_voices ?? 0 }}
          </div>
        </div>
        <div class="rounded-xl bg-violet-50/70 px-3.5 py-3 dark:bg-violet-500/10">
          <div class="text-[11px] text-violet-700 dark:text-violet-300">我当前可用团队许可</div>
          <div class="mt-1 font-mono text-xl font-bold tabular-nums text-violet-800 dark:text-violet-200">
            {{ summary?.my_available_grants ?? 0 }}
            <span v-if="summary?.can_manage" class="ml-1 font-sans text-[11px] font-normal text-violet-600 dark:text-violet-300">
              （管理员可在余量内直接克隆）
            </span>
          </div>
        </div>
      </div>

      <div
        v-if="(summary?.pending_upstream_deletes ?? 0) > 0"
        class="mt-3 rounded-xl border border-amber-200 bg-amber-50/80 px-3.5 py-2.5 text-xs text-amber-800 dark:border-amber-900/60 dark:bg-amber-950/30 dark:text-amber-200"
      >
        当前有 {{ summary?.pending_upstream_deletes }} 条已停用声纹正在等待上游清理槽位（后台每 3 分钟自动重试，管理员也可在下方点击「重试上游清理」立即释放）。
      </div>
    </div>

    <!-- Shared Team Voices List -->
    <div class="overflow-hidden rounded-2xl border border-gray-200/80 bg-white dark:border-white/[0.08] dark:bg-dark-800">
      <div class="flex items-center justify-between border-b border-gray-100 px-5 py-3.5 dark:border-dark-700">
        <h4 class="text-sm font-semibold text-gray-900 dark:text-white">团队共享声纹（{{ voices.length }}）</h4>
        <span class="text-xs text-gray-400 dark:text-gray-500">使用 CLI 或 TTS 时直接传入下方声纹 ID 即可</span>
      </div>

      <div v-if="loading && voices.length === 0" class="px-5 py-10 text-center text-xs text-gray-400">
        正在加载团队声纹…
      </div>
      <div v-else-if="voices.length === 0" class="px-5 py-10 text-center text-xs text-gray-400">
        暂无团队共享声纹。获批配额后通过 CLI 执行声音克隆即可自动存入团队共享池。
      </div>
      <div v-else class="overflow-x-auto">
        <table class="min-w-full divide-y divide-gray-100 text-xs dark:divide-dark-700">
          <thead class="bg-gray-50/70 text-left text-[11px] font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
            <tr>
              <th class="px-5 py-2.5">声纹名称 / ID</th>
              <th class="px-4 py-2.5">模型与平台</th>
              <th class="px-4 py-2.5">创建人</th>
              <th class="px-4 py-2.5">状态</th>
              <th class="px-4 py-2.5">创建时间</th>
              <th v-if="summary?.can_manage" class="px-5 py-2.5 text-right">操作</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-for="v in voices" :key="v.id" class="hover:bg-gray-50/60 dark:hover:bg-dark-700/30">
              <td class="px-5 py-3">
                <div class="font-medium text-gray-900 dark:text-white">{{ v.name || '未命名声纹' }}</div>
                <div class="mt-0.5 flex items-center gap-1.5">
                  <code class="font-mono text-[11px] text-gray-500 dark:text-gray-400">{{ v.voice_id }}</code>
                  <button
                    type="button"
                    class="rounded px-1 py-0.5 text-[10px] font-medium text-gray-400 hover:bg-gray-100 hover:text-gray-700 dark:hover:bg-white/10 dark:hover:text-gray-200"
                    @click="copyVoiceId(v.voice_id)"
                  >
                    {{ copiedVoiceId === v.voice_id ? '已复制' : '复制' }}
                  </button>
                </div>
              </td>
              <td class="px-4 py-3 font-mono text-[11px] text-gray-600 dark:text-gray-300">
                <div>{{ v.target_model || '—' }}</div>
                <div class="text-[10.5px] text-gray-400">{{ v.provider }}</div>
              </td>
              <td class="px-4 py-3 text-gray-600 dark:text-gray-300">
                {{ v.created_by_name || (v.created_by_user_id ? `#${v.created_by_user_id}` : '团队 API Key') }}
              </td>
              <td class="px-4 py-3">
                <span
                  class="inline-flex rounded-full px-2 py-0.5 text-[10.5px] font-medium"
                  :class="voiceStatusClass(v.status)"
                >
                  {{ voiceStatusLabel(v.status) }}
                </span>
              </td>
              <td class="px-4 py-3 font-mono text-[11px] tabular-nums text-gray-500 dark:text-gray-400">
                {{ formatDateTime(v.created_at) }}
              </td>
              <td v-if="summary?.can_manage" class="px-5 py-3 text-right">
                <button
                  v-if="v.status === 'disabled_locally'"
                  type="button"
                  class="btn btn-secondary btn-xs"
                  :disabled="busyVoiceId === v.id"
                  @click="retryUpstreamDelete(v)"
                >
                  {{ busyVoiceId === v.id ? '清理中…' : '重试上游清理' }}
                </button>
                <button
                  v-else-if="v.status === 'ready'"
                  type="button"
                  class="btn btn-xs border border-red-200 bg-red-50 text-red-700 hover:bg-red-100 dark:border-red-900/60 dark:bg-red-950/30 dark:text-red-300"
                  :disabled="busyVoiceId === v.id"
                  @click="deleteVoiceTarget = v"
                >
                  删除并清理上游
                </button>
                <span v-else class="text-gray-400">—</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Quota Requests & Approval Table -->
    <div class="overflow-hidden rounded-2xl border border-gray-200/80 bg-white dark:border-white/[0.08] dark:bg-dark-800">
      <div class="flex items-center justify-between border-b border-gray-100 px-5 py-3.5 dark:border-dark-700">
        <h4 class="text-sm font-semibold text-gray-900 dark:text-white">
          {{ summary?.can_manage ? '配额申请与审批记录' : '我的团队声纹配额申请' }}（{{ requests.length }}）
        </h4>
        <span v-if="summary?.can_manage && (summary?.pending_requests ?? 0) > 0" class="rounded-full bg-amber-500/15 px-2.5 py-0.5 text-[11px] font-medium text-amber-700 dark:text-amber-300">
          {{ summary?.pending_requests }} 条待审批
        </span>
      </div>

      <div v-if="requests.length === 0" class="px-5 py-10 text-center text-xs text-gray-400">
        暂无配额申请记录。
      </div>
      <div v-else class="overflow-x-auto">
        <table class="min-w-full divide-y divide-gray-100 text-xs dark:divide-dark-700">
          <thead class="bg-gray-50/70 text-left text-[11px] font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
            <tr>
              <th class="px-5 py-2.5">申请人</th>
              <th class="px-4 py-2.5">申请/批复进度</th>
              <th class="px-4 py-2.5">用途说明</th>
              <th class="px-4 py-2.5">状态</th>
              <th class="px-4 py-2.5">提交时间</th>
              <th v-if="summary?.can_manage" class="px-5 py-2.5 text-right">审批操作</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-for="req in requests" :key="req.id" class="hover:bg-gray-50/60 dark:hover:bg-dark-700/30">
              <td class="px-5 py-3">
                <div class="font-medium text-gray-900 dark:text-white">
                  {{ req.requester_name || `#${req.requester_user_id}` }}
                </div>
                <div v-if="req.requester_email" class="text-[11px] text-gray-400">{{ req.requester_email }}</div>
              </td>
              <td class="px-4 py-3 font-mono tabular-nums text-gray-700 dark:text-gray-200">
                <div>申请 {{ req.requested_count }} 个</div>
                <div v-if="req.approved_count > 0" class="text-[11px] text-gray-400">
                  已批 {{ req.approved_count }} · 已用 {{ req.consumed_count }} · 余 {{ req.remaining_count }}
                </div>
              </td>
              <td class="max-w-xs px-4 py-3 text-gray-600 dark:text-gray-300">
                <div class="break-words">{{ req.purpose }}</div>
                <div v-if="req.review_note" class="mt-0.5 text-[11px] text-gray-400">
                  审批备注：{{ req.review_note }}
                </div>
              </td>
              <td class="px-4 py-3">
                <span
                  class="inline-flex rounded-full px-2 py-0.5 text-[10.5px] font-medium"
                  :class="requestStatusClass(req.status)"
                >
                  {{ requestStatusLabel(req.status) }}
                </span>
              </td>
              <td class="px-4 py-3 font-mono text-[11px] tabular-nums text-gray-500 dark:text-gray-400">
                {{ formatDateTime(req.created_at) }}
              </td>
              <td v-if="summary?.can_manage" class="px-5 py-3 text-right">
                <div v-if="req.status === 'pending'" class="inline-flex items-center gap-1.5">
                  <button
                    type="button"
                    class="btn btn-primary btn-xs"
                    :data-test="`approve-voice-req-${req.id}`"
                    @click="openReviewModal(req, 'approve')"
                  >
                    批准
                  </button>
                  <button
                    type="button"
                    class="btn btn-secondary btn-xs"
                    :data-test="`reject-voice-req-${req.id}`"
                    @click="openReviewModal(req, 'reject')"
                  >
                    驳回
                  </button>
                </div>
                <button
                  v-else-if="canRevokeRequest(req)"
                  type="button"
                  class="btn btn-secondary btn-xs"
                  :data-test="`revoke-voice-req-${req.id}`"
                  :disabled="busyRequestId === req.id"
                  @click="revokeRequest(req)"
                >
                  {{
                    busyRequestId === req.id
                      ? '处理中…'
                      : req.status === 'consumed'
                        ? '禁止退款复用'
                        : '撤销未用许可'
                  }}
                </button>
                <span v-else class="text-gray-400">—</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Request Voice Quota Modal -->
    <BaseDialog :show="showRequestModal" title="申请团队声纹配额" width="normal" @close="showRequestModal = false">
      <form id="team-voice-request-form" class="space-y-4" @submit.prevent="submitRequest">
        <div class="rounded-lg bg-gray-50 p-3 text-xs text-gray-600 dark:bg-dark-900/60 dark:text-gray-300">
          获批后，您在 CLI 执行声音克隆将优先使用该团队许可、扣团队钱包，生成的声纹归团队全员共享。
        </div>
        <div>
          <label class="input-label">申请数量（个）</label>
          <input
            v-model.number="requestForm.requested_count"
            type="number"
            min="1"
            max="20"
            required
            class="input mt-1 w-full"
          />
        </div>
        <div>
          <label class="input-label">申请用途说明</label>
          <textarea
            v-model.trim="requestForm.purpose"
            rows="3"
            maxlength="500"
            required
            class="input mt-1 w-full"
            placeholder="例如：为品牌官方宣传片克隆标准女声旁白"
          />
        </div>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="showRequestModal = false">取消</button>
          <button type="submit" form="team-voice-request-form" class="btn btn-primary" :disabled="submittingRequest">
            {{ submittingRequest ? '提交中…' : '提交申请' }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- Review Request Modal -->
    <BaseDialog
      :show="!!reviewTarget"
      :title="reviewAction === 'approve' ? '批准声纹配额申请' : '驳回声纹配额申请'"
      width="normal"
      @close="reviewTarget = null"
    >
      <form v-if="reviewTarget" id="team-voice-review-form" class="space-y-4" @submit.prevent="submitReview">
        <div class="rounded-lg bg-gray-50 p-3 text-xs text-gray-600 dark:bg-dark-900/60 dark:text-gray-300">
          <div>申请人：<strong>{{ reviewTarget.requester_name || `#${reviewTarget.requester_user_id}` }}</strong></div>
          <div class="mt-1">申请数量：{{ reviewTarget.requested_count }} 个 · 团队当前剩余可审批：{{ summary?.available_voices ?? 0 }} 个</div>
          <div class="mt-1">用途：{{ reviewTarget.purpose }}</div>
        </div>
        <div v-if="reviewAction === 'approve'">
          <label class="input-label">本次批复数量（1–{{ reviewTarget.requested_count }}）</label>
          <input
            v-model.number="reviewForm.approved_count"
            type="number"
            min="1"
            :max="reviewTarget.requested_count"
            required
            class="input mt-1 w-full"
          />
        </div>
        <div>
          <label class="input-label">审批备注（选填）</label>
          <input
            v-model.trim="reviewForm.review_note"
            type="text"
            maxlength="500"
            class="input mt-1 w-full"
            :placeholder="reviewAction === 'approve' ? '例如：已核准，克隆后全员可复用' : '请填写驳回原因'"
          />
        </div>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="reviewTarget = null">取消</button>
          <button
            type="submit"
            form="team-voice-review-form"
            class="btn"
            :class="reviewAction === 'approve' ? 'btn-primary' : 'bg-red-600 text-white hover:bg-red-700'"
            :disabled="submittingReview"
          >
            {{ submittingReview ? '处理中…' : reviewAction === 'approve' ? '确认批准' : '确认驳回' }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- Confirm Delete Team Voice Modal -->
    <BaseDialog
      :show="!!deleteVoiceTarget"
      title="删除团队共享声纹"
      width="normal"
      @close="deleteVoiceTarget = null"
    >
      <div v-if="deleteVoiceTarget" class="space-y-2 text-sm text-gray-700 dark:text-gray-200">
        <p>确认删除团队共享声纹 <strong>{{ deleteVoiceTarget.name || deleteVoiceTarget.voice_id }}</strong>？</p>
        <p class="text-xs text-gray-500 dark:text-gray-400">
          删除后系统将同步向上游供应商发起删除请求，彻底释放上游固定声纹槽位与团队声纹配额；正在使用该声纹 ID 的 TTS 请求将无法继续调用。
        </p>
      </div>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="deleteVoiceTarget = null">取消</button>
          <button
            type="button"
            class="btn bg-red-600 text-white hover:bg-red-700"
            :disabled="busyVoiceId === deleteVoiceTarget?.id"
            @click="confirmDeleteVoice"
          >
            {{ busyVoiceId === deleteVoiceTarget?.id ? '删除中…' : '确认删除并清理上游' }}
          </button>
        </div>
      </template>
    </BaseDialog>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref, watch } from 'vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { teamAPI } from '@/api/team'
import { useAppStore } from '@/stores/app'
import { tryUseReminderStore } from '@/stores/reminders'
import type {
  Team,
  TeamVoiceAsset,
  TeamVoiceQuotaRequest,
  TeamVoiceQuotaSummary,
} from '@/types/team'
import { extractTeamErrorMessage, formatDateTime } from '@/features/team-workspace/utils'

const props = defineProps<{
  team: Team
  writesEnabled: boolean
}>()

const emit = defineEmits<{
  (event: 'reminders-changed', pendingCount: number): void
}>()

const appStore = useAppStore()
const reminderStore = tryUseReminderStore()

const loading = ref(false)
const summary = ref<TeamVoiceQuotaSummary | null>(null)
const voices = ref<TeamVoiceAsset[]>([])
const requests = ref<TeamVoiceQuotaRequest[]>([])
const copiedVoiceId = ref('')
let loadGen = 0
let teamSwitchGen = 0

const showRequestModal = ref(false)
const submittingRequest = ref(false)
const requestForm = reactive({
  requested_count: 1,
  purpose: '',
})

const reviewTarget = ref<TeamVoiceQuotaRequest | null>(null)
const reviewAction = ref<'approve' | 'reject'>('approve')
const submittingReview = ref(false)
const reviewForm = reactive({
  approved_count: 1,
  review_note: '',
})

const deleteVoiceTarget = ref<TeamVoiceAsset | null>(null)
const busyVoiceId = ref('')
const busyRequestId = ref(0)

async function loadVoices() {
  const teamId = props.team?.id
  if (!teamId) return
  const gen = ++loadGen
  loading.value = true
  try {
    const view = await teamAPI.getTeamVoices(teamId)
    if (gen !== loadGen) return
    summary.value = view.summary
    voices.value = view.voices
    requests.value = view.requests
  } catch (err) {
    if (gen !== loadGen) return
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    if (gen === loadGen) loading.value = false
  }
}

function openRequestModal() {
  requestForm.requested_count = 1
  requestForm.purpose = ''
  showRequestModal.value = true
}

function isSameTeamContext(teamId: number, switchGen: number): boolean {
  return props.team?.id === teamId && switchGen === teamSwitchGen
}

function canRevokeRequest(req: TeamVoiceQuotaRequest): boolean {
  if (typeof req.can_revoke === 'boolean') return req.can_revoke
  if (req.revoked_at) return false
  return (req.status === 'approved' && req.remaining_count > 0) || req.status === 'consumed'
}

async function submitRequest() {
  const teamId = props.team?.id
  if (!teamId) return
  const switchGen = teamSwitchGen
  submittingRequest.value = true
  try {
    await teamAPI.createVoiceQuotaRequest(teamId, {
      requested_count: Number(requestForm.requested_count) || 1,
      purpose: requestForm.purpose,
    })
    if (!isSameTeamContext(teamId, switchGen)) return
    appStore.showSuccess('已提交声纹配额申请，请等待团队管理员审批')
    showRequestModal.value = false
    await loadVoices()
    emit('reminders-changed', summary.value?.pending_requests ?? 0)
    void reminderStore?.fetchSummary(true)
  } catch (err) {
    if (!isSameTeamContext(teamId, switchGen)) return
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    if (isSameTeamContext(teamId, switchGen)) {
      submittingRequest.value = false
    }
  }
}

function openReviewModal(req: TeamVoiceQuotaRequest, action: 'approve' | 'reject') {
  reviewTarget.value = req
  reviewAction.value = action
  reviewForm.approved_count = req.requested_count
  reviewForm.review_note = ''
}

async function submitReview() {
  const teamId = props.team?.id
  const target = reviewTarget.value
  if (!teamId || !target) return
  const switchGen = teamSwitchGen
  const action = reviewAction.value
  submittingReview.value = true
  try {
    await teamAPI.reviewVoiceQuotaRequest(teamId, target.id, {
      action,
      ...(action === 'approve' ? { approved_count: Number(reviewForm.approved_count) || 1 } : {}),
      review_note: reviewForm.review_note,
    })
    if (!isSameTeamContext(teamId, switchGen)) return
    appStore.showSuccess(action === 'approve' ? '已批准该成员的团队声纹配额' : '已驳回该申请')
    reviewTarget.value = null
    await loadVoices()
    emit('reminders-changed', summary.value?.pending_requests ?? 0)
    void reminderStore?.fetchSummary(true)
  } catch (err) {
    if (!isSameTeamContext(teamId, switchGen)) return
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    if (isSameTeamContext(teamId, switchGen)) {
      submittingReview.value = false
    }
  }
}

async function revokeRequest(req: TeamVoiceQuotaRequest) {
  const teamId = props.team?.id
  if (!teamId) return
  const switchGen = teamSwitchGen
  busyRequestId.value = req.id
  try {
    const note =
      req.status === 'consumed'
        ? '管理员撤销已占用许可（禁止失败退款复用）'
        : '管理员手动撤销未使用许可'
    await teamAPI.revokeVoiceQuotaRequest(teamId, req.id, note)
    if (!isSameTeamContext(teamId, switchGen)) return
    appStore.showSuccess(
      req.status === 'consumed'
        ? '已标记该许可不可逆撤销，若在途注册失败将不再退回可用名额'
        : '已撤销未使用的声纹许可，名额已退回团队总池'
    )
    await loadVoices()
    emit('reminders-changed', summary.value?.pending_requests ?? 0)
    void reminderStore?.fetchSummary(true)
  } catch (err) {
    if (!isSameTeamContext(teamId, switchGen)) return
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    if (isSameTeamContext(teamId, switchGen)) {
      busyRequestId.value = 0
    }
  }
}

async function confirmDeleteVoice() {
  const teamId = props.team?.id
  const target = deleteVoiceTarget.value
  if (!teamId || !target) return
  const switchGen = teamSwitchGen
  busyVoiceId.value = target.id
  try {
    const res = await teamAPI.deleteTeamVoice(teamId, target.id)
    if (!isSameTeamContext(teamId, switchGen)) return
    if (res.upstream_erased) {
      appStore.showSuccess('已删除声纹并同步释放上游供应商槽位')
    } else {
      appStore.showSuccess('已停用本地调用；上游账号暂不可用，后台将自动重试释放上游槽位')
    }
    deleteVoiceTarget.value = null
    await loadVoices()
  } catch (err) {
    if (!isSameTeamContext(teamId, switchGen)) return
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    if (isSameTeamContext(teamId, switchGen)) {
      busyVoiceId.value = ''
    }
  }
}

async function retryUpstreamDelete(v: TeamVoiceAsset) {
  const teamId = props.team?.id
  if (!teamId) return
  const switchGen = teamSwitchGen
  busyVoiceId.value = v.id
  try {
    await teamAPI.retryTeamVoiceUpstreamDelete(teamId, v.id)
    if (!isSameTeamContext(teamId, switchGen)) return
    appStore.showSuccess('上游声纹槽位已成功清理释放')
    await loadVoices()
  } catch (err) {
    if (!isSameTeamContext(teamId, switchGen)) return
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    if (isSameTeamContext(teamId, switchGen)) {
      busyVoiceId.value = ''
    }
  }
}

async function copyVoiceId(id: string) {
  try {
    await navigator.clipboard?.writeText(id)
    copiedVoiceId.value = id
    setTimeout(() => {
      if (copiedVoiceId.value === id) copiedVoiceId.value = ''
    }, 1500)
  } catch {
    // ignore clipboard failures
  }
}

function voiceStatusLabel(status: string): string {
  switch (status) {
    case 'ready':
      return '可用'
    case 'pending':
      return '克隆中'
    case 'pending_reconcile':
      return '对账中'
    case 'disabled_locally':
      return '待上游清理'
    default:
      return status
  }
}

function voiceStatusClass(status: string): string {
  if (status === 'ready') return 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
  if (status === 'disabled_locally') return 'bg-amber-500/15 text-amber-700 dark:text-amber-300'
  return 'bg-sky-500/12 text-sky-700 dark:text-sky-300'
}

function requestStatusLabel(status: string): string {
  switch (status) {
    case 'pending':
      return '待审批'
    case 'approved':
      return '已批准'
    case 'consumed':
      return '已用完'
    case 'rejected':
      return '已驳回'
    case 'revoked':
      return '已撤销'
    default:
      return status
  }
}

function requestStatusClass(status: string): string {
  switch (status) {
    case 'pending':
      return 'bg-amber-500/15 text-amber-700 dark:text-amber-300'
    case 'approved':
      return 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
    case 'consumed':
      return 'bg-sky-500/12 text-sky-700 dark:text-sky-300'
    case 'rejected':
      return 'bg-rose-500/12 text-rose-600 dark:text-rose-400'
    default:
      return 'bg-gray-100 text-gray-600 dark:bg-white/[0.06] dark:text-gray-300'
  }
}

watch(
  () => props.team?.id,
  () => {
    teamSwitchGen++
    summary.value = null
    voices.value = []
    requests.value = []
    showRequestModal.value = false
    submittingRequest.value = false
    reviewTarget.value = null
    submittingReview.value = false
    deleteVoiceTarget.value = null
    busyVoiceId.value = ''
    busyRequestId.value = 0
    void loadVoices()
  }
)

onMounted(() => {
  void loadVoices()
})
</script>
