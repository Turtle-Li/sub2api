<template>
  <div class="space-y-4">
    <!-- Unified API Key Entry Guidance Banner -->
    <div
      data-test="team-keys-unified-banner"
      class="flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-violet-200/80 bg-gradient-to-r from-violet-50/80 via-white to-white px-5 py-4 shadow-sm dark:border-violet-500/25 dark:from-violet-950/25 dark:via-dark-800 dark:to-dark-800"
    >
      <div class="min-w-0 flex-1 space-y-1">
        <div class="flex flex-wrap items-center gap-2">
          <span class="inline-flex rounded-full bg-violet-100 px-2.5 py-0.5 text-[11px] font-semibold text-violet-700 dark:bg-violet-500/20 dark:text-violet-300">
            {{ isEnLocale ? 'Unified API Keys' : '统一密钥入口' }}
          </span>
          <h4 class="text-sm font-semibold text-gray-900 dark:text-white">
            {{ isEnLocale ? 'Create & Switch Team / Personal Keys in One Place' : '成员密钥已统一在「我的 API 密钥」创建与随时切换钱包' }}
          </h4>
        </div>
        <p class="text-xs leading-5 text-gray-600 dark:text-gray-300">
          {{
            isEnLocale
              ? 'Members can create keys in /keys and choose Personal, Team First (personal fallback), or Team Only anytime without replacing the key string. If a member leaves the team, their unified keys smoothly revert to personal billing. This tab governs team-billed keys and shared CI/Bot service keys.'
              : '无需区分个人与团队入口：在「我的 API 密钥」中即可创建密钥并随时切换为「仅个人 / 优先团队·个人兜底 / 仅团队」；退出或被移出团队后，原密钥自动平滑切回个人钱包，无需逐处更换。本页用于团队侧治理（预算、项目归因、移出团队计费）及公用服务密钥管理。'
          }}
        </p>
      </div>
      <div class="flex shrink-0 flex-wrap items-center gap-2">
        <RouterLink
          to="/keys?create=1&wallet=team_then_personal"
          data-test="team-keys-goto-unified-create"
          class="btn btn-primary btn-sm !rounded-xl"
        >
          {{ isEnLocale ? 'Create / Switch in My Keys →' : '前往我的 API 密钥创建/切换 →' }}
        </RouterLink>
      </div>
    </div>

    <div
      v-if="selectableGroups.length === 0"
      class="rounded-2xl border border-amber-200 bg-amber-50/70 px-4 py-3 text-xs text-amber-800 dark:border-amber-900/50 dark:bg-amber-950/30 dark:text-amber-200"
    >
      {{ t('team.keys.noAuthorizedGroups') }}
    </div>

    <div class="overflow-hidden rounded-2xl border border-gray-200/80 bg-white shadow-sm dark:border-dark-700 dark:bg-dark-800">
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-100 px-5 py-4 dark:border-dark-700">
        <div class="flex flex-wrap items-center gap-2">
          <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('team.keys.title') }}</h3>
          <select v-if="isManager" v-model="filterMemberId" class="input !py-1 !text-xs w-40">
            <option value="">{{ t('team.keys.filterMember') }}: {{ t('team.common.all') }}</option>
            <option v-for="m in members" :key="m.user_id" :value="String(m.user_id)">
              {{ m.username || m.email || `#${m.user_id}` }}
            </option>
          </select>
          <select v-model="filterProjectId" class="input !py-1 !text-xs w-40">
            <option value="">{{ t('team.keys.filterProject') }}: {{ t('team.common.all') }}</option>
            <option v-for="p in projects" :key="p.id" :value="String(p.id)">
              {{ p.name }} ({{ p.code }})
            </option>
          </select>
          <select v-if="isManager" v-model="filterScope" class="input !py-1 !text-xs w-36">
            <option value="">{{ t('team.keys.filterScope') }}: {{ t('team.common.all') }}</option>
            <option value="member">{{ t('team.keys.scopeMember') }}</option>
            <option value="service">{{ t('team.keys.scopeService') }}</option>
          </select>
        </div>
        <div class="flex items-center gap-2">
          <button type="button" class="btn btn-secondary btn-sm !rounded-xl" @click="loadKeys">
            {{ t('team.common.refresh') }}
          </button>
          <button
            v-if="isManager && writesEnabled && team.status === 'active'"
            type="button"
            data-test="team-keys-create-service-btn"
            class="btn btn-secondary btn-sm !rounded-xl"
            :disabled="selectableGroups.length === 0"
            @click="openCreateModal('service')"
          >
            {{ isEnLocale ? 'Create Service Key' : '创建公用服务密钥' }}
          </button>
        </div>
      </div>

      <div class="overflow-x-auto">
        <table class="min-w-full divide-y divide-gray-100 text-sm dark:divide-dark-700">
          <thead class="bg-gray-50/70 text-left text-xs font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
            <tr>
              <th class="px-5 py-3">{{ t('team.keys.name') }}</th>
              <th class="px-4 py-3">归属 / 分组</th>
              <th class="px-4 py-3">{{ t('team.keys.project') }}</th>
              <th class="px-4 py-3 min-w-[210px]">{{ t('team.members.budgetCol') }}</th>
              <th class="px-4 py-3">{{ t('team.common.status') }}</th>
              <th class="px-5 py-3 text-right">{{ t('team.common.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-if="filteredKeys.length === 0">
              <td colspan="6" class="px-5 py-8 text-center text-xs text-gray-400">{{ t('team.common.noData') }}</td>
            </tr>
            <tr v-for="k in filteredKeys" :key="k.id" class="transition-colors hover:bg-gray-50/70 dark:hover:bg-dark-700/30">
              <td class="px-5 py-3.5">
                <div class="flex flex-wrap items-center gap-1.5">
                  <p class="font-medium text-gray-900 dark:text-white">{{ k.name }}</p>
                  <span
                    v-if="k.is_unified_key"
                    class="inline-flex rounded-full bg-violet-50 px-2 py-0.5 text-[10px] font-semibold text-violet-700 ring-1 ring-violet-500/20 dark:bg-violet-500/15 dark:text-violet-300"
                  >
                    {{ isEnLocale ? 'Unified' : '统一密钥' }}
                  </span>
                  <span
                    v-else-if="k.key_scope === 'service'"
                    class="inline-flex rounded-full bg-sky-50 px-2 py-0.5 text-[10px] font-semibold text-sky-700 ring-1 ring-sky-500/20 dark:bg-sky-500/15 dark:text-sky-300"
                  >
                    {{ isEnLocale ? 'Service' : '服务密钥' }}
                  </span>
                  <span
                    v-else
                    class="inline-flex rounded-full bg-gray-100 px-2 py-0.5 text-[10px] font-medium text-gray-600 dark:bg-dark-700 dark:text-gray-300"
                  >
                    {{ isEnLocale ? 'Legacy' : '历史团队密钥' }}
                  </span>
                  <span
                    v-if="k.is_unified_key && k.wallet_billing_mode === 'team_then_personal'"
                    class="inline-flex rounded-full bg-emerald-50 px-2 py-0.5 text-[10px] font-medium text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300"
                  >
                    {{ isEnLocale ? 'Team → Personal' : '优先团队·个人兜底' }}
                  </span>
                  <span
                    v-else-if="k.is_unified_key"
                    class="inline-flex rounded-full bg-amber-50 px-2 py-0.5 text-[10px] font-medium text-amber-700 dark:bg-amber-500/15 dark:text-amber-300"
                  >
                    {{ isEnLocale ? 'Team Only' : '仅团队钱包' }}
                  </span>
                </div>
                <p class="mt-0.5 font-mono text-xs text-gray-500 dark:text-gray-400">{{ k.credential_hint }}</p>
              </td>
              <td class="px-4 py-3.5 text-xs">
                <div class="font-medium text-gray-800 dark:text-gray-200">
                  {{ k.key_scope === 'service' ? t('team.keys.scopeService') : memberName(k.member_user_id) }}
                </div>
                <div class="mt-0.5 text-gray-500 dark:text-gray-400">{{ groupName(k.group_id) }}</div>
              </td>
              <td class="px-4 py-3.5 text-xs">
                <div class="text-gray-800 dark:text-gray-200">{{ projectName(k.default_project_id) }}</div>
                <span
                  v-if="k.allow_header_project_override"
                  class="mt-1 inline-flex rounded bg-indigo-50 px-1.5 py-0.5 text-[11px] text-indigo-700 dark:bg-indigo-950/40 dark:text-indigo-300"
                >
                  {{ t('team.keys.headerOverrideTag') }}
                </span>
              </td>
              <td class="px-4 py-3.5 space-y-2">
                <BudgetProgressBar
                  :label="t('team.common.daily')"
                  :spent="k.daily_spent"
                  :cap="k.daily_budget_cap"
                  :alert-threshold-pct="k.alert_threshold_pct"
                />
                <BudgetProgressBar
                  :label="t('team.common.monthly')"
                  :spent="k.monthly_spent"
                  :cap="k.monthly_budget_cap"
                  :alert-threshold-pct="k.alert_threshold_pct"
                />
              </td>
              <td class="px-4 py-3.5">
                <span
                  class="inline-flex rounded-full px-2 py-0.5 text-xs font-medium"
                  :class="k.status === 'active'
                    ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300'
                    : k.status === 'suspended'
                      ? 'bg-amber-50 text-amber-700 dark:bg-amber-950/40 dark:text-amber-300'
                      : 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-gray-400'"
                >
                  {{ t(`team.status.${k.status}`) }}
                </span>
                <p v-if="k.expires_at" class="mt-1 text-[11px] text-gray-400 tabular-nums">
                  {{ formatDateTime(k.expires_at) }}
                </p>
              </td>
              <td class="whitespace-nowrap px-5 py-3.5 text-right">
                <div v-if="k.status !== 'revoked'" class="inline-flex items-center justify-end gap-1.5">
                  <button
                    type="button"
                    class="btn btn-secondary btn-xs"
                    :disabled="!writesEnabled"
                    @click="openEditModal(k)"
                  >
                    {{ t('team.keys.edit') }}
                  </button>
                  <button
                    v-if="!k.is_unified_key"
                    type="button"
                    data-test="team-key-rotate-btn"
                    class="btn btn-secondary btn-xs"
                    :disabled="!writesEnabled"
                    @click="confirmKeyAction = { type: 'rotate', key: k }"
                  >
                    {{ t('team.keys.rotate') }}
                  </button>
                  <button
                    type="button"
                    :data-test="k.is_unified_key ? 'team-key-detach-btn' : 'team-key-revoke-btn'"
                    class="btn btn-xs border"
                    :class="k.is_unified_key
                      ? 'border-amber-300 bg-amber-50 text-amber-700 hover:bg-amber-100 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-300'
                      : 'border-red-300 bg-red-50 text-red-700 hover:bg-red-100 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300'"
                    :disabled="!writesEnabled"
                    @click="confirmKeyAction = { type: 'revoke', key: k }"
                  >
                    {{ k.is_unified_key ? (isEnLocale ? 'Detach to Personal' : '移出团队计费') : t('team.keys.revoke') }}
                  </button>
                </div>
                <span v-else class="text-xs text-gray-400">—</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Create / Edit Key Modal -->
    <BaseDialog
      :show="showKeyModal"
      :title="editingKey ? t('team.keys.edit') : t('team.keys.createBtn')"
      width="wide"
      @close="showKeyModal = false"
    >
      <form id="team-key-form" class="space-y-4" @submit.prevent="submitKeyForm">
        <div
          v-if="editingKey?.is_unified_key"
          class="rounded-xl border border-violet-200/80 bg-violet-50/70 px-3.5 py-2.5 text-xs text-violet-800 dark:border-violet-500/30 dark:bg-violet-500/10 dark:text-violet-200"
        >
          {{
            isEnLocale
              ? 'This is a unified user API key. Name and group are managed in the user’s My API Keys page; here you can configure team budget, project attribution, concurrency/RPM, and model restrictions.'
              : '该密钥为成员的统一 API 密钥，名称与分组由成员在「我的 API 密钥」页管理；本弹窗仅调整团队侧预算、默认项目、并发/RPM 与允许模型策略。'
          }}
        </div>
        <div class="grid gap-4 sm:grid-cols-2">
          <div>
            <label class="input-label">{{ t('team.keys.name') }}</label>
            <input
              v-model.trim="keyForm.name"
              :required="!editingKey?.is_unified_key"
              :disabled="Boolean(editingKey?.is_unified_key)"
              maxlength="100"
              class="input mt-1 w-full disabled:cursor-not-allowed disabled:opacity-60"
              placeholder="例如：研发部-CI-Bot"
            />
          </div>
          <div>
            <label class="input-label">{{ t('team.keys.group') }}</label>
            <select
              v-model.number="keyForm.group_id"
              :required="!editingKey?.is_unified_key"
              :disabled="Boolean(editingKey?.is_unified_key)"
              class="input mt-1 w-full disabled:cursor-not-allowed disabled:opacity-60"
            >
              <option :value="0" disabled>请选择分组</option>
              <template v-if="bundleSelectableGroups.length > 0">
                <optgroup :label="t('admin.bundles.userKey.standardGroupsOptgroup')">
                  <option v-for="g in standardSelectableGroups" :key="g.id" :value="g.id">
                    {{ g.name }} ({{ g.platform }} · {{ g.effective_rate_multiplier }}x)
                  </option>
                </optgroup>
                <optgroup :label="t('admin.bundles.userKey.bundleGroupsOptgroup')">
                  <option v-for="g in bundleSelectableGroups" :key="g.id" :value="g.id">
                    {{ g.name }} ({{ t('admin.bundles.userKey.suiteBadge') }})
                  </option>
                </optgroup>
              </template>
              <template v-else>
                <option v-for="g in selectableGroups" :key="g.id" :value="g.id">
                  {{ g.name }} ({{ g.platform }} · {{ g.effective_rate_multiplier }}x)
                </option>
              </template>
            </select>
          </div>
        </div>

        <div
          v-if="selectedTeamGroup?.is_bundle"
          class="flex flex-wrap items-center gap-1.5 text-xs text-gray-500 dark:text-gray-400"
        >
          <span
            v-for="cap in selectedTeamGroup.bundle_capabilities || []"
            :key="cap"
            :class="[
              'inline-flex items-center rounded px-1.5 py-0.5 text-[10px] font-medium ring-1 ring-inset',
              capabilityBadgeClass(cap)
            ]"
          >
            {{ t(`admin.bundles.capabilities.${cap}`) }}
          </span>
          <span class="text-[11px] text-amber-700 dark:text-amber-300">
            {{ t('admin.bundles.userKey.teamSyncHint') }}
          </span>
        </div>

        <div v-if="!editingKey && isManager" class="grid gap-4 sm:grid-cols-2">
          <div>
            <label class="input-label">密钥类型</label>
            <select v-model="keyForm.key_scope" class="input mt-1 w-full">
              <option value="member">{{ t('team.keys.scopeMember') }}</option>
              <option value="service">{{ t('team.keys.scopeService') }}</option>
            </select>
          </div>
          <div v-if="keyForm.key_scope === 'member'">
            <label class="input-label">归属成员</label>
            <select v-model.number="keyForm.member_user_id" class="input mt-1 w-full">
              <option v-for="m in activeMembers" :key="m.user_id" :value="m.user_id">
                {{ m.username || m.email || `#${m.user_id}` }}
              </option>
            </select>
          </div>
        </div>

        <div class="grid gap-4 sm:grid-cols-2">
          <div>
            <label class="input-label">{{ t('team.keys.project') }}</label>
            <select v-model.number="keyForm.default_project_id" class="input mt-1 w-full">
              <option :value="0">{{ t('team.keys.noProject') }}</option>
              <option v-for="p in activeProjects" :key="p.id" :value="p.id">
                {{ p.name }} ({{ p.code }})
              </option>
            </select>
          </div>
          <div>
            <label class="input-label">{{ t('team.keys.expiresAt') }}</label>
            <input v-model="keyForm.expires_at_local" type="datetime-local" class="input mt-1 w-full" />
          </div>
        </div>

        <div class="rounded-lg border border-gray-200 p-3 dark:border-dark-600">
          <label class="flex cursor-pointer items-center gap-2 text-xs font-medium text-gray-800 dark:text-gray-200">
            <input v-model="keyForm.allow_header_project_override" type="checkbox" />
            <span>{{ t('team.keys.headerOverride') }}</span>
          </label>
          <div v-if="keyForm.allow_header_project_override && activeProjects.length > 0" class="mt-2.5">
            <p class="mb-1.5 text-xs text-gray-500 dark:text-gray-400">{{ t('team.keys.allowedProjects') }}</p>
            <div class="flex flex-wrap gap-2">
              <label
                v-for="p in activeProjects"
                :key="p.id"
                class="inline-flex cursor-pointer items-center gap-1.5 rounded border border-gray-200 px-2 py-1 text-xs dark:border-dark-600"
              >
                <input v-model="keyForm.allowed_project_ids" type="checkbox" :value="p.id" />
                <span>{{ p.code }}</span>
              </label>
            </div>
          </div>
        </div>

        <div class="grid gap-4 sm:grid-cols-3">
          <div>
            <label class="input-label">{{ t('team.common.dailyCap') }}</label>
            <input v-model.number="keyForm.daily_budget_cap" type="number" step="0.01" min="0" class="input mt-1 w-full" />
          </div>
          <div>
            <label class="input-label">{{ t('team.common.monthlyCap') }}</label>
            <input v-model.number="keyForm.monthly_budget_cap" type="number" step="0.01" min="0" class="input mt-1 w-full" />
          </div>
          <div>
            <label class="input-label">{{ t('team.members.alertThreshold') }}</label>
            <input v-model.number="keyForm.alert_threshold_pct" type="number" min="0" max="100" class="input mt-1 w-full" />
          </div>
        </div>

        <div class="grid gap-4 sm:grid-cols-2">
          <div>
            <label class="input-label">Key 并发上限（0=不限）</label>
            <input v-model.number="keyForm.concurrency_limit" type="number" min="0" class="input mt-1 w-full" />
          </div>
          <div>
            <label class="input-label">Key RPM 上限（0=不限）</label>
            <input v-model.number="keyForm.rpm_limit" type="number" min="0" class="input mt-1 w-full" />
          </div>
        </div>

        <div>
          <label class="input-label">{{ t('team.members.allowedModelsHint') }}</label>
          <textarea v-model="keyForm.allowed_models_text" rows="2" class="input mt-1 w-full font-mono text-xs" placeholder="claude-sonnet-4-5, gpt-5" />
        </div>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="showKeyModal = false">{{ t('team.common.cancel') }}</button>
          <button type="submit" form="team-key-form" class="btn btn-primary" :disabled="submittingKey">
            {{ submittingKey ? t('team.common.saving') : editingKey ? t('team.common.save') : t('team.common.create') }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- One-time Plaintext Key Reveal Modal -->
    <BaseDialog :show="!!createdSecret" :title="t('team.keys.secretTitle')" width="wide" @close="createdSecret = null">
      <div v-if="createdSecret" class="space-y-4">
        <div class="rounded-lg border border-amber-200 bg-amber-50 p-3 text-xs text-amber-800 dark:border-amber-900/50 dark:bg-amber-950/30 dark:text-amber-200">
          {{ t('team.keys.secretWarning') }}
        </div>
        <div class="flex items-center gap-2 rounded-lg border border-gray-200 bg-gray-50 p-3 dark:border-dark-600 dark:bg-dark-900">
          <code class="min-w-0 flex-1 break-all font-mono text-xs text-gray-900 dark:text-white">{{ createdSecret.key }}</code>
          <button type="button" class="btn btn-primary btn-xs shrink-0" @click="copyText(createdSecret.key)">
            {{ t('team.common.copy') }}
          </button>
        </div>
        <div>
          <p class="mb-1.5 text-xs font-medium text-gray-700 dark:text-gray-300">{{ t('team.keys.usageExampleTitle') }}</p>
          <pre class="overflow-x-auto rounded-lg bg-gray-900 p-3 font-mono text-[11px] leading-5 text-gray-100">{{ curlSnippet }}</pre>
        </div>
      </div>
      <template #footer>
        <button type="button" class="btn btn-primary" @click="createdSecret = null">{{ t('team.common.close') }}</button>
      </template>
    </BaseDialog>

    <!-- Confirm Rotate / Revoke Modal -->
    <BaseDialog
      :show="!!confirmKeyAction"
      :title="
        confirmKeyAction?.type === 'rotate'
          ? t('team.keys.rotate')
          : confirmKeyAction?.key.is_unified_key
            ? (isEnLocale ? 'Detach from Team Billing' : '移出团队计费')
            : t('team.keys.revoke')
      "
      width="normal"
      @close="confirmKeyAction = null"
    >
      <p v-if="confirmKeyAction" class="text-sm text-gray-700 dark:text-gray-200">
        {{
          confirmKeyAction.type === 'rotate'
            ? t('team.keys.rotateConfirm', { name: confirmKeyAction.key.name })
            : confirmKeyAction.key.is_unified_key
              ? (isEnLocale
                  ? `Detach unified key "${confirmKeyAction.key.name}" from team billing? The key itself stays active and immediately reverts to the member’s personal wallet.`
                  : `确定将统一密钥「${confirmKeyAction.key.name}」移出团队计费吗？移出后该密钥不会被停用，将立即自动切回成员的个人钱包继续使用。`)
              : t('team.keys.revokeConfirm', { name: confirmKeyAction.key.name })
        }}
      </p>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="confirmKeyAction = null">{{ t('team.common.cancel') }}</button>
          <button
            type="button"
            class="btn"
            :class="
              confirmKeyAction?.type === 'revoke'
                ? confirmKeyAction.key.is_unified_key
                  ? 'bg-amber-600 text-white hover:bg-amber-700'
                  : 'bg-red-600 text-white hover:bg-red-700'
                : 'btn-primary'
            "
            :disabled="processingKeyAction"
            @click="executeKeyAction"
          >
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
import { capabilityBadgeClass } from '@/utils/bundleCapabilities'
import { teamAPI } from '@/api/team'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import type {
  Team,
  TeamAvailableGroup,
  TeamKey,
  TeamKeyCreateRequest,
  TeamKeyPatchRequest,
  TeamKeySecretResult,
  TeamMember,
  TeamProject,
} from '@/types/team'
import BudgetProgressBar from './BudgetProgressBar.vue'
import { extractTeamErrorMessage, formatDateTime, isTeamManagerRole, parseCsvTokens } from '../utils'

const props = defineProps<{
  team: Team
  members: TeamMember[]
  projects: TeamProject[]
  availableGroups: TeamAvailableGroup[]
  writesEnabled: boolean
}>()

const { t, locale } = useI18n()
const isEnLocale = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const appStore = useAppStore()
const authStore = useAuthStore()

const isManager = computed(() => isTeamManagerRole(props.team.role))
const activeMembers = computed(() => props.members.filter((m) => m.status === 'active'))
const activeProjects = computed(() => props.projects.filter((p) => p.status === 'active'))

const selectableGroups = computed(() =>
  props.availableGroups.filter((g) => g.subscription_type !== 'subscription' && g.status === 'active')
)
const standardSelectableGroups = computed(() => selectableGroups.value.filter((g) => !g.is_bundle))
const bundleSelectableGroups = computed(() => selectableGroups.value.filter((g) => Boolean(g.is_bundle)))
const selectableGroupIds = computed(() => selectableGroups.value.map((g) => g.id))

const keys = ref<TeamKey[]>([])
const filterMemberId = ref('')
const filterProjectId = ref('')
const filterScope = ref('')

const showKeyModal = ref(false)
const editingKey = ref<TeamKey | null>(null)
const submittingKey = ref(false)
const createdSecret = ref<TeamKeySecretResult | null>(null)
const confirmKeyAction = ref<{ type: 'rotate' | 'revoke'; key: TeamKey } | null>(null)
const processingKeyAction = ref(false)

const keyForm = reactive({
  name: '',
  group_id: 0,
  key_scope: 'member' as 'member' | 'service',
  member_user_id: 0,
  default_project_id: 0,
  allow_header_project_override: false,
  allowed_project_ids: [] as number[],
  daily_budget_cap: 0,
  monthly_budget_cap: 0,
  alert_threshold_pct: 80,
  concurrency_limit: 0,
  rpm_limit: 0,
  allowed_models_text: '',
  expires_at_local: '',
})

const selectedTeamGroup = computed(() =>
  selectableGroups.value.find((g) => g.id === keyForm.group_id) ?? null
)

const filteredKeys = computed(() =>
  keys.value.filter((k) => {
    if (filterMemberId.value && String(k.member_user_id ?? '') !== filterMemberId.value) return false
    if (filterProjectId.value && String(k.default_project_id ?? '') !== filterProjectId.value) return false
    if (filterScope.value && k.key_scope !== filterScope.value) return false
    return true
  })
)

const curlSnippet = computed(() => {
  const secret = createdSecret.value?.key || 'sk-...'
  const origin = typeof window !== 'undefined' ? window.location.origin : 'https://your-sub2api-host'
  const proj = activeProjects.value.find((p) => p.id === createdSecret.value?.api_key.default_project_id)
  const projCode = proj?.code || 'proj-demo'
  return `curl ${origin}/v1/chat/completions \\\n  -H "Authorization: Bearer ${secret}" \\\n  -H "X-Sub2-Project: ${projCode}" \\\n  -H "Content-Type: application/json" \\\n  -d '{"model":"gpt-5","messages":[{"role":"user","content":"Hello"}]}'`
})

function memberName(uid: number | null): string {
  if (!uid) return '—'
  const m = props.members.find((item) => item.user_id === uid)
  return m ? m.username || m.email || `#${uid}` : `#${uid}`
}

function groupName(gid: number | null): string {
  if (!gid) return '—'
  const g = props.availableGroups.find((item) => item.id === gid)
  return g ? g.name : `分组 #${gid}`
}

function projectName(pid: number | null): string {
  if (!pid) return t('team.keys.noProject')
  const p = props.projects.find((item) => item.id === pid)
  return p ? `${p.name} (${p.code})` : `项目 #${pid}`
}

async function loadKeys() {
  try {
    keys.value = await teamAPI.listKeys(props.team.id, { limit: 100 })
  } catch {
    keys.value = []
  }
}

function openCreateModal(defaultScope: 'member' | 'service' = 'service') {
  editingKey.value = null
  keyForm.name = ''
  keyForm.group_id = selectableGroupIds.value[0] || 0
  keyForm.key_scope = defaultScope
  keyForm.member_user_id = authStore.user?.id || activeMembers.value[0]?.user_id || 0
  keyForm.default_project_id = 0
  keyForm.allow_header_project_override = false
  keyForm.allowed_project_ids = []
  keyForm.daily_budget_cap = 0
  keyForm.monthly_budget_cap = 0
  keyForm.alert_threshold_pct = 80
  keyForm.concurrency_limit = 0
  keyForm.rpm_limit = 0
  keyForm.allowed_models_text = ''
  keyForm.expires_at_local = ''
  showKeyModal.value = true
}

function openEditModal(k: TeamKey) {
  editingKey.value = k
  keyForm.name = k.name
  keyForm.group_id = k.group_id || selectableGroupIds.value[0] || 0
  keyForm.key_scope = k.key_scope
  keyForm.member_user_id = k.member_user_id || 0
  keyForm.default_project_id = k.default_project_id || 0
  keyForm.allow_header_project_override = k.allow_header_project_override
  keyForm.allowed_project_ids = [...(k.allowed_project_ids || [])]
  keyForm.daily_budget_cap = k.daily_budget_cap
  keyForm.monthly_budget_cap = k.monthly_budget_cap
  keyForm.alert_threshold_pct = k.alert_threshold_pct
  keyForm.concurrency_limit = k.concurrency_limit
  keyForm.rpm_limit = k.rpm_limit
  keyForm.allowed_models_text = (k.allowed_models || []).join(', ')
  keyForm.expires_at_local = ''
  showKeyModal.value = true
}

async function submitKeyForm() {
  submittingKey.value = true
  try {
    const expiresIso = keyForm.expires_at_local ? new Date(keyForm.expires_at_local).toISOString() : undefined
    const common: TeamKeyPatchRequest = {
      name: keyForm.name,
      group_id: keyForm.group_id,
      default_project_id: keyForm.default_project_id,
      allow_header_project_override: keyForm.allow_header_project_override,
      allowed_project_ids: keyForm.allow_header_project_override ? [...keyForm.allowed_project_ids] : [],
      daily_budget_cap: Number(keyForm.daily_budget_cap) || 0,
      monthly_budget_cap: Number(keyForm.monthly_budget_cap) || 0,
      alert_threshold_pct: Number(keyForm.alert_threshold_pct) || 0,
      concurrency_limit: Number(keyForm.concurrency_limit) || 0,
      rpm_limit: Number(keyForm.rpm_limit) || 0,
      allowed_models: parseCsvTokens(keyForm.allowed_models_text),
      ...(expiresIso ? { expires_at: expiresIso } : {}),
    }

    if (editingKey.value) {
      const patch: TeamKeyPatchRequest = editingKey.value.is_unified_key
        ? {
            default_project_id: common.default_project_id,
            allow_header_project_override: common.allow_header_project_override,
            allowed_project_ids: common.allowed_project_ids,
            daily_budget_cap: common.daily_budget_cap,
            monthly_budget_cap: common.monthly_budget_cap,
            alert_threshold_pct: common.alert_threshold_pct,
            concurrency_limit: common.concurrency_limit,
            rpm_limit: common.rpm_limit,
            allowed_models: common.allowed_models,
            ...(expiresIso ? { expires_at: expiresIso } : {}),
          }
        : common
      await teamAPI.updateKey(props.team.id, editingKey.value.id, patch)
      appStore.showSuccess(t('team.common.save'))
      showKeyModal.value = false
    } else {
      const payload: TeamKeyCreateRequest = {
        ...common,
        name: keyForm.name,
        group_id: keyForm.group_id,
        key_scope: isManager.value ? keyForm.key_scope : 'member',
        ...(isManager.value && keyForm.key_scope === 'member' && keyForm.member_user_id
          ? { member_user_id: keyForm.member_user_id }
          : {}),
      }
      const res = await teamAPI.createKey(props.team.id, payload)
      showKeyModal.value = false
      createdSecret.value = res
    }
    await loadKeys()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    submittingKey.value = false
  }
}

async function executeKeyAction() {
  if (!confirmKeyAction.value) return
  processingKeyAction.value = true
  try {
    if (confirmKeyAction.value.type === 'rotate') {
      const res = await teamAPI.rotateKey(props.team.id, confirmKeyAction.value.key.id)
      confirmKeyAction.value = null
      createdSecret.value = res
    } else {
      const isUnified = Boolean(confirmKeyAction.value.key.is_unified_key)
      await teamAPI.revokeKey(props.team.id, confirmKeyAction.value.key.id)
      confirmKeyAction.value = null
      appStore.showSuccess(
        isUnified
          ? (isEnLocale.value ? 'Detached from team billing (reverted to personal wallet)' : '已移出团队计费并切回个人钱包')
          : t('team.status.revoked')
      )
    }
    await loadKeys()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    processingKeyAction.value = false
  }
}

async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    appStore.showSuccess(t('team.common.copied'))
  } catch {
    appStore.showError('复制失败，请手动复制')
  }
}

watch(
  () => props.team.id,
  () => {
    void loadKeys()
  },
  { immediate: true }
)
</script>
