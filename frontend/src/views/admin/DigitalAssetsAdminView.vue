<template>
  <AppLayout>
    <div class="mx-auto max-w-7xl space-y-5">
      <!-- Page Header -->
      <div class="flex flex-wrap items-start justify-between gap-4">
        <div class="min-w-0">
          <div class="flex items-center gap-2.5">
            <h1 class="text-2xl font-bold tracking-tight text-gray-900 dark:text-white">
              云资产空间治理
            </h1>
            <span class="inline-flex items-center rounded-full bg-emerald-500/12 px-2.5 py-0.5 text-[11px] font-semibold text-emerald-700 dark:text-emerald-300">
              脱敏聚合视图
            </span>
          </div>
          <p class="mt-1 text-sm text-gray-500 dark:text-zinc-400">
            查看全站个人与团队云资产空间的使用规模，并对异常或超额空间设置长期资产上限、云盘配额或临时禁用。
          </p>
        </div>

        <div class="flex shrink-0 flex-wrap items-center gap-2.5">
          <div
            class="inline-flex items-center rounded-full border border-gray-200/90 bg-gray-100/80 p-1 dark:border-white/10 dark:bg-white/[0.05]"
            role="tablist"
          >
            <button
              type="button"
              role="tab"
              :aria-selected="activeTab === 'users'"
              data-test="admin-assets-tab-users"
              class="rounded-full px-4 py-1.5 text-xs font-medium transition-all"
              :class="activeTab === 'users'
                ? 'bg-white text-gray-900 shadow-sm dark:bg-white dark:text-zinc-950'
                : 'text-gray-500 hover:text-gray-800 dark:text-zinc-400 dark:hover:text-white'"
              @click="switchTab('users')"
            >
              用户空间治理
            </button>
            <button
              type="button"
              role="tab"
              :aria-selected="activeTab === 'teams'"
              data-test="admin-assets-tab-teams"
              class="rounded-full px-4 py-1.5 text-xs font-medium transition-all"
              :class="activeTab === 'teams'
                ? 'bg-white text-gray-900 shadow-sm dark:bg-white dark:text-zinc-950'
                : 'text-gray-500 hover:text-gray-800 dark:text-zinc-400 dark:hover:text-white'"
              @click="switchTab('teams')"
            >
              团队空间治理
            </button>
          </div>

          <button
            type="button"
            class="btn btn-secondary btn-sm"
            :disabled="loadingOverview || loadingList"
            @click="refreshAll"
          >
            刷新
          </button>
        </div>
      </div>

      <!-- Privacy Notice Banner -->
      <div
        data-test="admin-assets-privacy-banner"
        class="rounded-2xl border border-sky-200/80 bg-sky-50/50 px-4 py-3 text-xs text-sky-900 dark:border-sky-500/25 dark:bg-sky-500/[0.08] dark:text-sky-200"
      >
        <strong>隐私隔离声明：</strong>
        管理端仅展示脱敏后的件数统计、存储体积与限制策略，<strong>不提供也不展示</strong>任何用户或团队的私有资产标题、文件内容、对象存储路径或媒体预览。所有限制/禁用操作均受二次验证（Step-Up 2FA）保护。
      </div>

      <!-- Overview KPI Cards -->
      <div
        v-if="overview"
        data-test="admin-assets-overview"
        class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4"
      >
        <div class="rounded-2xl border border-gray-200/80 bg-white p-4 dark:border-white/[0.08] dark:bg-dark-800">
          <div class="text-xs font-medium text-gray-500 dark:text-gray-400">全站长期数字资产</div>
          <div class="mt-2 font-mono text-2xl font-bold tabular-nums text-gray-900 dark:text-white">
            {{ overview.total_persistent_assets }}
          </div>
          <div class="mt-1 text-[11px] text-gray-400">
            个人 {{ overview.personal_assets }} · 团队 {{ overview.team_assets }} · 活跃共享 {{ overview.active_shares }}
          </div>
        </div>

        <div class="rounded-2xl border border-gray-200/80 bg-white p-4 dark:border-white/[0.08] dark:bg-dark-800">
          <div class="text-xs font-medium text-gray-500 dark:text-gray-400">长期资产存储总占用</div>
          <div class="mt-2 font-mono text-2xl font-bold tabular-nums text-gray-900 dark:text-white">
            {{ formatStorageBytes(overview.persistent_bytes) }}
          </div>
          <div class="mt-1 text-[11px] text-gray-400">
            角色卡 {{ overview.by_type.character_card || 0 }} · 声纹 {{ overview.by_type.voice || 0 }} · 三视图 {{ overview.by_type.character_turnaround || 0 }} · 底片 {{ overview.by_type.digital_human_plate || 0 }}
          </div>
        </div>

        <div class="rounded-2xl border border-gray-200/80 bg-white p-4 dark:border-white/[0.08] dark:bg-dark-800">
          <div class="text-xs font-medium text-gray-500 dark:text-gray-400">临时创作云盘总占用</div>
          <div class="mt-2 font-mono text-2xl font-bold tabular-nums text-gray-900 dark:text-white">
            {{ formatStorageBytes(overview.ephemeral_bytes) }}
          </div>
          <div class="mt-1 text-[11px] text-gray-400">
            音频 {{ overview.by_type.audio_asset || 0 }} · 参考素材 {{ overview.by_type.reference_media || 0 }}（长期）
          </div>
        </div>

        <div class="rounded-2xl border border-gray-200/80 bg-white p-4 dark:border-white/[0.08] dark:bg-dark-800">
          <div class="text-xs font-medium text-gray-500 dark:text-gray-400">当前受限 / 禁用空间</div>
          <div class="mt-2 font-mono text-2xl font-bold tabular-nums text-rose-600 dark:text-rose-400">
            {{ overview.restricted_users + overview.restricted_teams }}
          </div>
          <div class="mt-1 text-[11px] text-gray-400">
            受限用户 {{ overview.restricted_users }} · 受限团队 {{ overview.restricted_teams }}
          </div>
        </div>
      </div>

      <!-- Filter Bar -->
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex flex-wrap items-center gap-2">
          <input
            v-model.trim="searchQuery"
            type="search"
            :placeholder="activeTab === 'users' ? '搜索用户名 / 邮箱 / 用户ID…' : '搜索团队名称 / 团队ID…'"
            class="input w-64 text-xs"
            @keyup.enter="loadList"
          />
          <label class="inline-flex cursor-pointer items-center gap-2 rounded-xl border border-gray-200/80 bg-white px-3 py-2 text-xs text-gray-700 dark:border-white/[0.08] dark:bg-dark-800 dark:text-gray-200">
            <input v-model="onlyRestricted" type="checkbox" class="rounded border-gray-300" @change="loadList" />
            <span>仅看已受限 / 自定义配额</span>
          </label>
          <button type="button" class="btn btn-secondary btn-sm" @click="loadList">查询</button>
        </div>
      </div>

      <!-- Users Governance Table -->
      <div
        v-if="activeTab === 'users'"
        data-test="admin-assets-users-table"
        class="overflow-hidden rounded-2xl border border-gray-200/80 bg-white dark:border-white/[0.08] dark:bg-dark-800"
      >
        <div v-if="loadingList && users.length === 0" class="p-10 text-center text-xs text-gray-400">
          正在加载用户云空间统计…
        </div>
        <div v-else-if="users.length === 0" class="p-10 text-center text-xs text-gray-400">
          暂无符合条件的用户空间记录。
        </div>
        <div v-else class="overflow-x-auto">
          <table class="min-w-full divide-y divide-gray-100 text-xs dark:divide-dark-700">
            <thead class="bg-gray-50/70 text-left text-[11px] font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
              <tr>
                <th class="px-5 py-3">用户 / 等级</th>
                <th class="px-4 py-3">长期资产统计（件）</th>
                <th class="px-4 py-3">云空间占用 / 上限</th>
                <th class="px-4 py-3">长期数量上限</th>
                <th class="px-4 py-3">状态</th>
                <th class="px-5 py-3 text-right">治理操作</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
              <tr
                v-for="u in users"
                :key="u.user_id"
                :data-test="`admin-user-row-${u.user_id}`"
                class="hover:bg-gray-50/60 dark:hover:bg-dark-700/30"
              >
                <td class="px-5 py-3">
                  <div class="font-semibold text-gray-900 dark:text-white">
                    {{ u.username || `用户 #${u.user_id}` }}
                    <span class="ml-1 rounded-full bg-sky-500/12 px-1.5 py-0.5 font-mono text-[10px] font-medium text-sky-700 dark:text-sky-300">
                      Lv.{{ u.membership_level }}
                    </span>
                  </div>
                  <div class="mt-0.5 font-mono text-[11px] text-gray-400">
                    #{{ u.user_id }} · {{ u.email || '—' }}
                  </div>
                </td>
                <td class="px-4 py-3">
                  <div class="font-mono font-semibold text-gray-900 dark:text-white">
                    共 {{ u.persistent_count }} 件
                  </div>
                  <div class="mt-0.5 text-[10.5px] text-gray-400">
                    角色卡 {{ u.character_card_count ?? 0 }} · 声纹 {{ u.voice_count }} · 三视图 {{ u.turnaround_count }} · 底片 {{ u.digital_human_count }} · 音频 {{ u.audio_asset_count }} · 参考 {{ u.reference_media_count }}
                  </div>
                </td>
                <td class="px-4 py-3 font-mono">
                  <div class="text-gray-900 dark:text-white">
                    {{ formatStorageBytes(u.persistent_bytes + u.ephemeral_bytes) }} / {{ formatStorageMB(u.effective_storage_quota_mb) }}
                  </div>
                  <div class="mt-0.5 text-[10.5px] text-gray-400">
                    长期 {{ formatStorageBytes(u.persistent_bytes) }} · 临时 {{ formatStorageBytes(u.ephemeral_bytes) }}
                    <span v-if="u.override_storage_quota_mb !== null && u.override_storage_quota_mb !== undefined" class="ml-1 text-amber-600 dark:text-amber-300">(覆盖)</span>
                  </div>
                </td>
                <td class="px-4 py-3 font-mono">
                  <span class="font-semibold text-gray-900 dark:text-white">{{ u.persistent_count }} / {{ u.effective_max_persistent_assets }}</span>
                  <span
                    v-if="u.override_max_persistent_assets !== null && u.override_max_persistent_assets !== undefined"
                    class="ml-1 rounded bg-amber-500/12 px-1.5 py-0.5 text-[10px] text-amber-700 dark:text-amber-300"
                  >
                    自定义
                  </span>
                </td>
                <td class="px-4 py-3">
                  <span
                    class="inline-flex rounded-full px-2 py-0.5 text-[10.5px] font-medium"
                    :class="u.disabled
                      ? 'bg-rose-500/12 text-rose-700 dark:text-rose-300'
                      : 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'"
                  >
                    {{ u.disabled ? '已禁用写入' : '正常' }}
                  </span>
                  <div v-if="u.disabled && u.disabled_reason" class="mt-0.5 max-w-[180px] truncate text-[10.5px] text-rose-500">
                    {{ u.disabled_reason }}
                  </div>
                </td>
                <td class="px-5 py-3 text-right">
                  <button
                    type="button"
                    class="btn btn-secondary btn-xs"
                    :data-test="`edit-user-policy-btn-${u.user_id}`"
                    @click="openUserPolicyModal(u)"
                  >
                    限制 / 配额
                  </button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- Teams Governance Table -->
      <div
        v-else
        data-test="admin-assets-teams-table"
        class="overflow-hidden rounded-2xl border border-gray-200/80 bg-white dark:border-white/[0.08] dark:bg-dark-800"
      >
        <div v-if="loadingList && teams.length === 0" class="p-10 text-center text-xs text-gray-400">
          正在加载团队云空间统计…
        </div>
        <div v-else-if="teams.length === 0" class="p-10 text-center text-xs text-gray-400">
          暂无符合条件的团队空间记录。
        </div>
        <div v-else class="overflow-x-auto">
          <table class="min-w-full divide-y divide-gray-100 text-xs dark:divide-dark-700">
            <thead class="bg-gray-50/70 text-left text-[11px] font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
              <tr>
                <th class="px-5 py-3">团队 / 充值等级</th>
                <th class="px-4 py-3">团队自有长期资产（件）</th>
                <th class="px-4 py-3">团队存储占用 / 上限</th>
                <th class="px-4 py-3">团队长期数量上限</th>
                <th class="px-4 py-3">状态</th>
                <th class="px-5 py-3 text-right">治理操作</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
              <tr
                v-for="tm in teams"
                :key="tm.team_id"
                :data-test="`admin-team-row-${tm.team_id}`"
                class="hover:bg-gray-50/60 dark:hover:bg-dark-700/30"
              >
                <td class="px-5 py-3">
                  <div class="font-semibold text-gray-900 dark:text-white">
                    {{ tm.team_name || `团队 #${tm.team_id}` }}
                    <span class="ml-1 rounded-full bg-violet-500/12 px-1.5 py-0.5 font-mono text-[10px] font-medium text-violet-700 dark:text-violet-300">
                      Lv.{{ tm.membership_level }}
                    </span>
                  </div>
                  <div class="mt-0.5 font-mono text-[11px] text-gray-400">
                    #{{ tm.team_id }} · {{ tm.team_status }} · 成员共享入 {{ tm.shared_in_count }} 件
                  </div>
                </td>
                <td class="px-4 py-3">
                  <div class="font-mono font-semibold text-gray-900 dark:text-white">
                    共 {{ tm.persistent_count }} 件
                  </div>
                  <div class="mt-0.5 text-[10.5px] text-gray-400">
                    角色卡 {{ tm.character_card_count ?? 0 }} · 声纹 {{ tm.voice_count }} · 三视图 {{ tm.turnaround_count }} · 底片 {{ tm.digital_human_count }} · 音频 {{ tm.audio_asset_count }} · 参考 {{ tm.reference_media_count }}
                  </div>
                </td>
                <td class="px-4 py-3 font-mono">
                  <div class="text-gray-900 dark:text-white">
                    {{ formatStorageBytes(tm.persistent_bytes) }} / {{ formatStorageMB(tm.effective_storage_quota_mb) }}
                  </div>
                  <div class="mt-0.5 text-[10.5px] text-gray-400">
                    基础配额 {{ formatStorageMB(tm.base_storage_quota_mb) }}
                  </div>
                </td>
                <td class="px-4 py-3 font-mono">
                  <div class="font-semibold text-gray-900 dark:text-white">
                    {{ tm.persistent_count }} / {{ tm.effective_max_persistent_assets }}
                  </div>
                  <div class="mt-0.5 text-[10.5px] text-gray-400">
                    基础上限 {{ tm.base_max_persistent_assets }}
                  </div>
                </td>
                <td class="px-4 py-3">
                  <span
                    class="inline-flex rounded-full px-2 py-0.5 text-[10.5px] font-medium"
                    :class="tm.assets_disabled
                      ? 'bg-rose-500/12 text-rose-700 dark:text-rose-300'
                      : 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'"
                  >
                    {{ tm.assets_disabled ? '已禁用写入' : '正常' }}
                  </span>
                  <div v-if="tm.assets_disabled && tm.assets_disabled_reason" class="mt-0.5 max-w-[180px] truncate text-[10.5px] text-rose-500">
                    {{ tm.assets_disabled_reason }}
                  </div>
                </td>
                <td class="px-5 py-3 text-right">
                  <button
                    type="button"
                    class="btn btn-secondary btn-xs"
                    :data-test="`edit-team-policy-btn-${tm.team_id}`"
                    @click="openTeamPolicyModal(tm)"
                  >
                    限制 / 配额
                  </button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- User Policy Edit Modal -->
      <BaseDialog :show="!!userPolicyTarget" title="用户资产空间限制与配额" width="normal" @close="userPolicyTarget = null">
        <form v-if="userPolicyTarget" id="admin-user-policy-form" class="space-y-4" @submit.prevent="submitUserPolicy">
          <div class="rounded-xl bg-gray-50 p-3 text-xs text-gray-600 dark:bg-dark-900/60 dark:text-gray-300">
            目标用户：<strong>{{ userPolicyTarget.username || `#${userPolicyTarget.user_id}` }}</strong>（Lv.{{ userPolicyTarget.membership_level }}）
          </div>
          <label class="flex items-center gap-2 text-xs font-medium text-gray-800 dark:text-gray-100">
            <input v-model="userPolicyForm.disabled" data-test="user-policy-disabled-checkbox" type="checkbox" class="rounded border-gray-300" />
            <span>禁用该用户的长期资产创建、转存与上传权限</span>
          </label>
          <div>
            <label class="input-label">禁用/限制原因（向用户展示，选填）</label>
            <input
              v-model.trim="userPolicyForm.disabled_reason"
              data-test="user-policy-reason-input"
              type="text"
              maxlength="500"
              class="input mt-1 w-full"
              placeholder="例如：检测到异常高频上传，已暂时限制资产写入"
            />
          </div>
          <div class="grid gap-3 sm:grid-cols-2">
            <div>
              <label class="input-label">覆盖长期资产件数上限（留空恢复默认）</label>
              <input
                v-model="userPolicyForm.max_persistent_text"
                data-test="user-policy-max-persistent-input"
                type="number"
                min="0"
                max="1000"
                class="input mt-1 w-full"
                :placeholder="`当前生效 ${userPolicyTarget.effective_max_persistent_assets}`"
              />
            </div>
            <div>
              <label class="input-label">覆盖云空间配额 MB（留空恢复默认）</label>
              <input
                v-model="userPolicyForm.storage_quota_mb_text"
                data-test="user-policy-storage-mb-input"
                type="number"
                min="0"
                max="1048576"
                class="input mt-1 w-full"
                :placeholder="`当前生效 ${userPolicyTarget.effective_storage_quota_mb} MB`"
              />
            </div>
          </div>
        </form>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="userPolicyTarget = null">取消</button>
            <button
              type="submit"
              form="admin-user-policy-form"
              class="btn btn-primary"
              data-test="submit-user-policy-btn"
              :disabled="submittingPolicy"
            >
              {{ submittingPolicy ? '保存中…' : '确认保存策略' }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <!-- Team Policy Edit Modal -->
      <BaseDialog :show="!!teamPolicyTarget" title="团队资产空间限制与配额" width="normal" @close="teamPolicyTarget = null">
        <form v-if="teamPolicyTarget" id="admin-team-policy-form" class="space-y-4" @submit.prevent="submitTeamPolicy">
          <div class="rounded-xl bg-gray-50 p-3 text-xs text-gray-600 dark:bg-dark-900/60 dark:text-gray-300">
            目标团队：<strong>{{ teamPolicyTarget.team_name || `#${teamPolicyTarget.team_id}` }}</strong>（Lv.{{ teamPolicyTarget.membership_level }}）
          </div>
          <label class="flex items-center gap-2 text-xs font-medium text-gray-800 dark:text-gray-100">
            <input v-model="teamPolicyForm.assets_disabled" data-test="team-policy-disabled-checkbox" type="checkbox" class="rounded border-gray-300" />
            <span>禁用该团队的长期资产创建与上传权限</span>
          </label>
          <div>
            <label class="input-label">禁用/限制原因（向团队展示，选填）</label>
            <input
              v-model.trim="teamPolicyForm.assets_disabled_reason"
              data-test="team-policy-reason-input"
              type="text"
              maxlength="500"
              class="input mt-1 w-full"
              placeholder="例如：团队云空间合规复核中，暂时冻结写入"
            />
          </div>
          <div class="grid gap-3 sm:grid-cols-2">
            <div>
              <label class="input-label">团队基础长期资产件数上限</label>
              <input
                v-model="teamPolicyForm.max_persistent_text"
                data-test="team-policy-max-persistent-input"
                type="number"
                min="0"
                max="1000"
                class="input mt-1 w-full"
              />
            </div>
            <div>
              <label class="input-label">团队基础云空间配额（MB）</label>
              <input
                v-model="teamPolicyForm.storage_quota_mb_text"
                data-test="team-policy-storage-mb-input"
                type="number"
                min="0"
                max="1048576"
                class="input mt-1 w-full"
              />
            </div>
          </div>
        </form>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="teamPolicyTarget = null">取消</button>
            <button
              type="submit"
              form="admin-team-policy-form"
              class="btn btn-primary"
              data-test="submit-team-policy-btn"
              :disabled="submittingPolicy"
            >
              {{ submittingPolicy ? '保存中…' : '确认保存策略' }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <TotpStepUpDialog :controller="stepUp" />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { isStepUpCancelled, useStepUp } from '@/composables/useStepUp'
import { adminDigitalAssetAPI, formatStorageBytes, formatStorageMB } from '@/api/digitalAsset'
import { useAppStore } from '@/stores/app'
import { extractTeamErrorMessage } from '@/features/team-workspace/utils'
import type {
  AdminDigitalAssetsOverview,
  AdminTeamDigitalAssetPolicyPayload,
  AdminTeamDigitalAssetUsage,
  AdminUserDigitalAssetPolicyPayload,
  AdminUserDigitalAssetUsage,
} from '@/types/digitalAsset'

const appStore = useAppStore()
const stepUp = useStepUp()

const activeTab = ref<'users' | 'teams'>('users')
const loadingOverview = ref(false)
const loadingList = ref(false)
const searchQuery = ref('')
const onlyRestricted = ref(false)

const overview = ref<AdminDigitalAssetsOverview | null>(null)
const users = ref<AdminUserDigitalAssetUsage[]>([])
const teams = ref<AdminTeamDigitalAssetUsage[]>([])

const submittingPolicy = ref(false)
const userPolicyTarget = ref<AdminUserDigitalAssetUsage | null>(null)
const userPolicyForm = reactive({
  disabled: false,
  disabled_reason: '',
  max_persistent_text: '',
  storage_quota_mb_text: '',
})

const teamPolicyTarget = ref<AdminTeamDigitalAssetUsage | null>(null)
const teamPolicyForm = reactive({
  assets_disabled: false,
  assets_disabled_reason: '',
  max_persistent_text: '',
  storage_quota_mb_text: '',
})

async function loadOverview() {
  loadingOverview.value = true
  try {
    overview.value = await adminDigitalAssetAPI.getOverview()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    loadingOverview.value = false
  }
}

async function loadList() {
  loadingList.value = true
  try {
    const params = {
      q: searchQuery.value || undefined,
      only_restricted: onlyRestricted.value || undefined,
      limit: 100,
    }
    if (activeTab.value === 'users') {
      users.value = await adminDigitalAssetAPI.listUsers(params)
    } else {
      teams.value = await adminDigitalAssetAPI.listTeams(params)
    }
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    loadingList.value = false
  }
}

async function refreshAll() {
  await Promise.all([loadOverview(), loadList()])
}

function switchTab(tab: 'users' | 'teams') {
  activeTab.value = tab
  void loadList()
}

function openUserPolicyModal(u: AdminUserDigitalAssetUsage) {
  userPolicyTarget.value = u
  userPolicyForm.disabled = u.disabled
  userPolicyForm.disabled_reason = u.disabled_reason || ''
  userPolicyForm.max_persistent_text =
    u.override_max_persistent_assets !== null && u.override_max_persistent_assets !== undefined
      ? String(u.override_max_persistent_assets)
      : ''
  userPolicyForm.storage_quota_mb_text =
    u.override_storage_quota_mb !== null && u.override_storage_quota_mb !== undefined
      ? String(u.override_storage_quota_mb)
      : ''
}

async function submitUserPolicy() {
  const target = userPolicyTarget.value
  if (!target) return
  const payload: AdminUserDigitalAssetPolicyPayload = {
    disabled: userPolicyForm.disabled,
    disabled_reason: userPolicyForm.disabled_reason,
  }
  const maxText = String(userPolicyForm.max_persistent_text ?? '').trim()
  if (maxText === '') {
    payload.clear_max_persistent_assets = true
  } else {
    const n = Number(maxText)
    if (!Number.isInteger(n) || n < 0 || n > 1000) {
      appStore.showError('长期资产上限需为 0 到 1000 之间的整数')
      return
    }
    payload.max_persistent_assets = n
  }
  const mbText = String(userPolicyForm.storage_quota_mb_text ?? '').trim()
  if (mbText === '') {
    payload.clear_storage_quota_mb = true
  } else {
    const mb = Number(mbText)
    if (!Number.isInteger(mb) || mb < 0 || mb > 1048576) {
      appStore.showError('存储配额需为 0 到 1048576 MB 之间的整数')
      return
    }
    payload.storage_quota_mb = mb
  }

  submittingPolicy.value = true
  try {
    await stepUp.run(() => adminDigitalAssetAPI.updateUserPolicy(target.user_id, payload))
    appStore.showSuccess('用户资产空间治理策略已保存')
    userPolicyTarget.value = null
    await refreshAll()
  } catch (err) {
    if (isStepUpCancelled(err)) return
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    submittingPolicy.value = false
  }
}

function openTeamPolicyModal(tm: AdminTeamDigitalAssetUsage) {
  teamPolicyTarget.value = tm
  teamPolicyForm.assets_disabled = tm.assets_disabled
  teamPolicyForm.assets_disabled_reason = tm.assets_disabled_reason || ''
  teamPolicyForm.max_persistent_text = String(tm.base_max_persistent_assets)
  teamPolicyForm.storage_quota_mb_text = String(tm.base_storage_quota_mb)
}

async function submitTeamPolicy() {
  const target = teamPolicyTarget.value
  if (!target) return
  const payload: AdminTeamDigitalAssetPolicyPayload = {
    assets_disabled: teamPolicyForm.assets_disabled,
    assets_disabled_reason: teamPolicyForm.assets_disabled_reason,
  }
  const maxText = String(teamPolicyForm.max_persistent_text ?? '').trim()
  if (maxText !== '') {
    const n = Number(maxText)
    if (!Number.isInteger(n) || n < 0 || n > 1000) {
      appStore.showError('团队长期资产上限需为 0 到 1000 之间的整数')
      return
    }
    payload.max_persistent_assets = n
  }
  const mbText = String(teamPolicyForm.storage_quota_mb_text ?? '').trim()
  if (mbText !== '') {
    const mb = Number(mbText)
    if (!Number.isInteger(mb) || mb < 0 || mb > 1048576) {
      appStore.showError('团队基础云空间配额需为 0 到 1048576 MB 之间的整数')
      return
    }
    payload.storage_quota_mb = mb
  }

  submittingPolicy.value = true
  try {
    await stepUp.run(() => adminDigitalAssetAPI.updateTeamPolicy(target.team_id, payload))
    appStore.showSuccess('团队资产空间治理策略已保存')
    teamPolicyTarget.value = null
    await refreshAll()
  } catch (err) {
    if (isStepUpCancelled(err)) return
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    submittingPolicy.value = false
  }
}

onMounted(() => {
  void refreshAll()
})
</script>
