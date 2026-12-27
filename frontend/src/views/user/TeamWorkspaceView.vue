<template>
  <AppLayout>
    <div class="mx-auto max-w-7xl space-y-6">
      <!-- Top Team Switcher & Actions -->
      <div
        v-if="teams.length > 0"
        class="flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-gray-200/80 bg-white/90 px-4 py-3 shadow-sm backdrop-blur-sm dark:border-white/[0.08] dark:bg-[#1b202e]/80"
      >
        <TeamSwitcherDropdown
          v-model="selectedTeamId"
          :teams="teams"
          :writes-enabled="writesEnabled"
          :can-create-team="canCreateTeam"
          :allow-create-or-join="false"
          @create="openCreateModal"
        />

        <div class="flex flex-wrap items-center gap-2">
          <RouterLink
            to="/keys"
            class="inline-flex items-center gap-1.5 rounded-xl border border-violet-200/80 bg-violet-50/70 px-3 py-1.5 text-xs font-medium text-violet-700 transition hover:bg-violet-100/80 dark:border-violet-500/30 dark:bg-violet-500/15 dark:text-violet-300 dark:hover:bg-violet-500/25"
          >
            <svg class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
              <path stroke-linecap="round" stroke-linejoin="round" d="M15 7a2 2 0 012 2m4 0a6 6 0 01-7.743 5.743L11 17H9v2H7v2H4a1 1 0 01-1-1v-2.586a1 1 0 01.293-.707l5.964-5.964A6 6 0 1121 9z" />
            </svg>
            {{ t('team.tabs.keys') }}
          </RouterLink>
        </div>
      </div>

      <!-- Feature Flag Disabled Banner -->
      <div
        v-if="!writesEnabled"
        class="rounded-xl border border-amber-200 bg-amber-50/80 px-4 py-3 text-sm text-amber-800 dark:border-amber-900/50 dark:bg-amber-950/30 dark:text-amber-200"
      >
        <p class="font-medium">{{ t('team.disabledBanner.title') }}</p>
        <p class="mt-0.5 text-xs opacity-90">{{ t('team.disabledBanner.desc') }}</p>
      </div>

      <!-- Loading State -->
      <div
        v-if="loadingTeams"
        class="rounded-3xl border border-gray-200/80 bg-white p-12 text-center text-sm text-gray-400 dark:border-white/[0.08] dark:bg-[#1b202e]/90 dark:text-slate-400"
      >
        {{ t('common.loading') }}
      </div>

      <!-- Friendly Onboarding Empty State -->
      <div
        v-else-if="teams.length === 0"
        class="relative overflow-hidden rounded-3xl border border-gray-200/90 bg-white p-8 shadow-sm sm:p-12 dark:border-white/[0.08] dark:bg-[#1b202e]/90"
      >
        <div class="pointer-events-none absolute -right-24 -top-24 h-72 w-72 rounded-full bg-violet-500/15 blur-3xl dark:bg-violet-500/20" />
        <div class="pointer-events-none absolute -bottom-24 -left-24 h-72 w-72 rounded-full bg-sky-500/10 blur-3xl dark:bg-sky-500/15" />

        <div class="relative mx-auto max-w-3xl text-center">
          <div class="mx-auto mb-5 flex h-16 w-16 items-center justify-center rounded-2xl bg-gradient-to-br from-violet-500 to-indigo-600 text-white shadow-lg shadow-violet-500/25">
            <svg class="h-8 w-8" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
              <path stroke-linecap="round" stroke-linejoin="round" d="M17 20h5v-2a3 3 0 00-5.356-1.857M17 20H7m10 0v-2c0-.656-.126-1.283-.356-1.857M7 20H2v-2a3 3 0 015.356-1.857M7 20v-2c0-.656.126-1.283.356-1.857m0 0a5.002 5.002 0 019.288 0M15 7a3 3 0 11-6 0 3 3 0 016 0zm6 3a2 2 0 11-4 0 2 2 0 014 0zM7 10a2 2 0 11-4 0 2 2 0 014 0z" />
            </svg>
          </div>

          <span class="inline-flex items-center rounded-full border border-violet-500/20 bg-violet-500/10 px-3 py-1 text-xs font-medium text-violet-700 dark:text-violet-300">
            {{ t('team.empty.badge') }}
          </span>
          <h2 class="mt-4 text-balance text-2xl font-semibold tracking-tight text-gray-900 dark:text-white sm:text-3xl">
            {{ t('team.empty.title') }}
          </h2>
          <p
            data-test="empty-workspace-desc"
            class="mx-auto mt-3 max-w-xl text-balance text-sm leading-6 text-gray-500 dark:text-slate-400"
          >
            {{ t('team.empty.desc') }}
          </p>

          <div class="mt-7 flex flex-wrap justify-center gap-3">
            <div
              class="group/create relative inline-flex"
              :class="{ 'cursor-not-allowed': createTeamDisabled }"
              :tabindex="showCreatePermissionTooltip ? 0 : undefined"
            >
              <button
                type="button"
                class="btn !rounded-2xl px-5 py-2.5"
                :class="createTeamButtonClass"
                :disabled="createTeamDisabled"
                data-test="empty-create-team-btn"
                @click="openCreateModal"
              >
                {{ t('team.empty.createBtn') }}
              </button>
              <div
                v-if="showCreatePermissionTooltip"
                role="tooltip"
                data-test="empty-create-team-tooltip"
                class="pointer-events-none absolute bottom-full left-1/2 z-50 mb-2 -translate-x-1/2 whitespace-nowrap rounded-lg bg-gray-900 px-2.5 py-1.5 text-xs font-medium text-white opacity-0 shadow-lg transition-opacity duration-150 group-hover/create:opacity-100 group-focus-within/create:opacity-100 dark:bg-[#1a1d28]"
              >
                {{ t('team.empty.createPermissionTooltip') }}
                <div class="absolute left-1/2 top-full -translate-x-1/2 border-4 border-transparent border-t-gray-900 dark:border-t-[#1a1d28]" />
              </div>
            </div>
            <button
              v-if="subscriptionWritesEnabled"
              type="button"
              class="inline-flex items-center justify-center rounded-2xl bg-gray-900 px-5 py-2.5 text-sm font-semibold text-white transition-colors hover:bg-gray-800 dark:bg-white dark:text-[#07080c] dark:hover:bg-slate-200"
              data-test="empty-redeem-create-team-btn"
              @click="openRedeemCreateModal()"
            >
              {{ t('team.subscription.redeemCreateBtn') }}
            </button>
            <RouterLink to="/teams/join" class="btn btn-secondary !rounded-2xl px-5 py-2.5">
              {{ t('team.empty.joinBtn') }}
            </RouterLink>
          </div>

          <div class="mt-10 grid gap-4 text-left sm:grid-cols-3">
            <div class="rounded-2xl border border-gray-100 bg-gray-50/70 p-4 dark:border-white/[0.07] dark:bg-white/[0.025]">
              <div class="flex h-9 w-9 items-center justify-center rounded-xl bg-emerald-100 text-emerald-600 dark:bg-emerald-500/15 dark:text-emerald-400">
                <svg class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M3 10h18M7 15h1m4 0h1m-7 4h12a3 3 0 003-3V8a3 3 0 00-3-3H6a3 3 0 00-3 3v8a3 3 0 003 3z" />
                </svg>
              </div>
              <h3 class="mt-3 text-sm font-semibold text-gray-900 dark:text-white">
                {{ t('team.empty.features.walletTitle') }}
              </h3>
              <p class="mt-1 text-xs leading-5 text-gray-500 dark:text-slate-400">
                {{ t('team.empty.features.walletDesc') }}
              </p>
            </div>

            <div class="rounded-2xl border border-gray-100 bg-gray-50/70 p-4 dark:border-white/[0.07] dark:bg-white/[0.025]">
              <div class="flex h-9 w-9 items-center justify-center rounded-xl bg-violet-100 text-violet-600 dark:bg-violet-500/15 dark:text-violet-300">
                <svg class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M13 10V3L4 14h7v7l9-11h-7z" />
                </svg>
              </div>
              <h3 class="mt-3 text-sm font-semibold text-gray-900 dark:text-white">
                {{ t('team.empty.features.groupsTitle') }}
              </h3>
              <p class="mt-1 text-xs leading-5 text-gray-500 dark:text-slate-400">
                {{ t('team.empty.features.groupsDesc') }}
              </p>
            </div>

            <div class="rounded-2xl border border-gray-100 bg-gray-50/70 p-4 dark:border-white/[0.07] dark:bg-white/[0.025]">
              <div class="flex h-9 w-9 items-center justify-center rounded-xl bg-sky-100 text-sky-600 dark:bg-sky-500/15 dark:text-sky-300">
                <svg class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M9 19v-6a2 2 0 00-2-2H5a2 2 0 00-2 2v6a2 2 0 002 2h2a2 2 0 002-2zm0 0V9a2 2 0 012-2h2a2 2 0 012 2v10m-6 0a2 2 0 002 2h2a2 2 0 002-2m0 0V5a2 2 0 012-2h2a2 2 0 012 2v14a2 2 0 01-2 2h-2a2 2 0 01-2-2z" />
                </svg>
              </div>
              <h3 class="mt-3 text-sm font-semibold text-gray-900 dark:text-white">
                {{ t('team.empty.features.reportsTitle') }}
              </h3>
              <p class="mt-1 text-xs leading-5 text-gray-500 dark:text-slate-400">
                {{ t('team.empty.features.reportsDesc') }}
              </p>
            </div>
          </div>

          <p class="mx-auto mt-6 max-w-xl text-balance text-xs text-gray-400 dark:text-slate-500">
            {{ t('team.empty.helperTip') }}
          </p>
        </div>
      </div>

      <!-- Active Team Tabs -->
      <template v-else-if="activeTeam">
        <div class="overflow-x-auto rounded-2xl border border-gray-200/80 bg-gray-50/80 p-1.5 dark:border-white/[0.08] dark:bg-[#141824]/90">
          <nav class="flex min-w-max items-center gap-1" aria-label="Team Workspace Tabs">
            <button
              v-for="tab in visibleTabs"
              :key="tab.id"
              type="button"
              :data-test="`team-tab-${tab.id}`"
              class="relative inline-flex items-center whitespace-nowrap rounded-xl px-4 py-2 text-sm font-medium transition-all"
              :class="activeTab === tab.id
                ? 'bg-white text-gray-900 shadow-sm ring-1 ring-gray-900/5 dark:bg-[#23293a] dark:text-white dark:ring-white/10'
                : 'text-gray-500 hover:bg-white/60 hover:text-gray-800 dark:text-slate-400 dark:hover:bg-white/[0.05] dark:hover:text-slate-200'"
              @click="activeTab = tab.id"
            >
              <span class="relative inline-flex items-center">
                <span>{{ tab.label }}</span>
                <ReminderBadge
                  v-if="tab.badgeCount && tab.badgeCount > 0"
                  :count="tab.badgeCount"
                  corner
                  class="absolute -right-3.5 -top-1"
                />
              </span>
            </button>
          </nav>
        </div>

        <TeamOverviewTab
          v-if="activeTab === 'overview'"
          :team="activeTeam"
          :wallet="wallet"
          :members="members"
          :current-user-id="authStore.user?.id"
          :pending-voice-requests="isManager ? activeTeamPendingVoiceCount : 0"
          :available-groups="availableGroups"
          :subscription="subscription"
          :writes-enabled="writesEnabled"
          :subscription-writes-enabled="subscriptionWritesEnabled"
          @navigate-billing="handleNavigateBilling"
          @navigate-invite="handleNavigateInvite"
          @navigate-voices="activeTab = 'voices'"
        />

        <TeamMembersTab
          v-else-if="activeTab === 'members'"
          :team="activeTeam"
          :members="members"
          :current-user-id="authStore.user?.id"
          :available-groups="availableGroups"
          :subscription="subscription"
          :writes-enabled="writesEnabled"
          :open-invite-nonce="openInviteNonce"
          @refresh="refreshActiveTeam"
          @manage-seats="activeTab = 'billing'"
        />

        <TeamKeysTab
          v-else-if="activeTab === 'keys'"
          :team="activeTeam"
          :members="members"
          :projects="projects"
          :available-groups="availableGroups"
          :writes-enabled="writesEnabled"
        />

        <TeamDigitalAssetsTab
          v-else-if="activeTab === 'voices'"
          :team="activeTeam"
          :writes-enabled="writesEnabled"
          @reminders-changed="handleVoiceRemindersChanged"
        />

        <TeamProjectsReportsTab
          v-else-if="activeTab === 'reports'"
          :team="activeTeam"
          :members="members"
          :projects="projects"
          :available-groups="availableGroups"
          :writes-enabled="writesEnabled"
          @refresh-projects="loadProjects"
        />

        <TeamBillingTab
          v-else-if="activeTab === 'billing' && isManager"
          :team="activeTeam"
          :wallet="wallet"
          :members="members"
          :subscription="subscription"
          :writes-enabled="writesEnabled"
          :subscription-writes-enabled="subscriptionWritesEnabled"
          :initial-action="billingInitialAction"
          :initial-redeem-code="pendingTeamRedeemCode"
          @refresh-wallet="refreshActiveTeam"
          @clear-initial-action="billingInitialAction = null"
          @clear-redeem-code="pendingTeamRedeemCode = ''"
        />

        <TeamSettingsTab
          v-else-if="activeTab === 'settings' && isManager"
          :team="activeTeam"
          :members="members"
          :writes-enabled="writesEnabled"
          @updated="refreshAll"
        />
      </template>

      <!-- Create Team Workspace Modal -->
      <BaseDialog :show="showCreateModal" :title="t('team.createModal.title')" width="normal" @close="showCreateModal = false">
        <form id="create-team-form" class="space-y-4" @submit.prevent="submitCreateTeam">
          <div
            v-if="assignedCreationBillingMode === 'seat_subscription'"
            data-test="assigned-seat-plan-banner"
            class="rounded-xl border border-indigo-200 bg-indigo-50/70 px-3.5 py-2.5 text-xs leading-5 text-indigo-800 dark:border-indigo-900/60 dark:bg-indigo-950/30 dark:text-indigo-200"
          >
            {{ t('team.createModal.assignedSeatPlanHint') }}
          </div>
          <div>
            <label class="input-label">{{ t('team.createModal.name') }}</label>
            <input
              v-model.trim="createForm.name"
              required
              maxlength="120"
              class="input mt-1 w-full"
              :placeholder="t('team.createModal.namePlaceholder')"
            />
          </div>
          <div>
            <label class="input-label">{{ t('team.createModal.slug') }}</label>
            <input
              v-model.trim="createForm.slug"
              maxlength="64"
              class="input mt-1 w-full font-mono text-xs"
              :placeholder="t('team.createModal.slugPlaceholder')"
            />
          </div>
          <div>
            <label class="input-label">{{ t('team.createModal.description') }}</label>
            <textarea
              v-model.trim="createForm.description"
              rows="2"
              class="input mt-1 w-full"
              :placeholder="t('team.createModal.descriptionPlaceholder')"
            />
          </div>
        </form>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="showCreateModal = false">{{ t('team.common.cancel') }}</button>
            <button type="submit" form="create-team-form" class="btn btn-primary" :disabled="creatingTeam">
              {{ creatingTeam ? t('team.common.saving') : t('team.common.create') }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <!-- Redeem Enterprise Code to Create & Activate Team -->
      <TeamRedeemCodeDialog
        :show="showRedeemCreateModal"
        mode="create-team"
        :initial-code="pendingCreateRedeemCode"
        @close="handleCloseRedeemCreateModal"
        @created="handleRedeemCreatedTeam"
      />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ReminderBadge from '@/components/common/ReminderBadge.vue'
import { teamAPI } from '@/api/team'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { tryUseReminderStore } from '@/stores/reminders'
import type {
  Team,
  TeamAvailableGroup,
  TeamMember,
  TeamProject,
  TeamRedeemCreateTeamResponse,
  TeamSubscriptionView,
  TeamWallet,
} from '@/types/team'
import TeamSwitcherDropdown from '@/features/team-workspace/components/TeamSwitcherDropdown.vue'
import TeamOverviewTab from '@/features/team-workspace/components/TeamOverviewTab.vue'
import TeamMembersTab from '@/features/team-workspace/components/TeamMembersTab.vue'
import TeamKeysTab from '@/features/team-workspace/components/TeamKeysTab.vue'
import TeamDigitalAssetsTab from '@/features/team-workspace/components/TeamDigitalAssetsTab.vue'
import TeamProjectsReportsTab from '@/features/team-workspace/components/TeamProjectsReportsTab.vue'
import TeamBillingTab from '@/features/team-workspace/components/TeamBillingTab.vue'
import TeamSettingsTab from '@/features/team-workspace/components/TeamSettingsTab.vue'
import TeamRedeemCodeDialog from '@/features/team-workspace/components/TeamRedeemCodeDialog.vue'
import { extractTeamErrorMessage, isTeamManagerRole } from '@/features/team-workspace/utils'

const PENDING_TEAM_REDEEM_STORAGE_KEY = 'sub2_pending_team_redeem_code'

type TabId = 'overview' | 'members' | 'keys' | 'voices' | 'reports' | 'billing' | 'settings'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const appStore = useAppStore()
const authStore = useAuthStore()
const reminderStore = tryUseReminderStore()
const voicePendingOverride = ref<number | null>(null)

const writesEnabled = computed(() => appStore.cachedPublicSettings?.team_workspace_enabled === true)
const subscriptionWritesEnabled = computed(
  () => writesEnabled.value && appStore.cachedPublicSettings?.team_seat_subscription_enabled === true
)
const assignedCreationBillingMode = computed<'balance' | 'seat_subscription'>(() =>
  authStore.user?.team_creation_billing_mode === 'seat_subscription' ? 'seat_subscription' : 'balance'
)
const canCreateTeam = computed(() => authStore.user?.role === 'admin' || authStore.user?.can_create_team === true)
const createTeamDisabled = computed(() => !writesEnabled.value || !canCreateTeam.value)
const showCreatePermissionTooltip = computed(() => writesEnabled.value && !canCreateTeam.value)
const createTeamButtonClass = computed(() =>
  createTeamDisabled.value
    ? 'pointer-events-none bg-gray-200 text-gray-500 shadow-none disabled:opacity-100 dark:bg-dark-700 dark:text-gray-400'
    : 'btn-primary'
)

const loadingTeams = ref(false)
const teams = ref<Team[]>([])
const selectedTeamId = ref<number>(0)
const activeTeam = ref<Team | null>(null)
const wallet = ref<TeamWallet | null>(null)
const subscription = ref<TeamSubscriptionView | null>(null)
const members = ref<TeamMember[]>([])
const projects = ref<TeamProject[]>([])
const availableGroups = ref<TeamAvailableGroup[]>([])
const activeTab = ref<TabId>('overview')
const billingInitialAction = ref<'recharge' | 'transfer' | 'redeem' | null>(null)
const openInviteNonce = ref(0)

const showCreateModal = ref(false)
const creatingTeam = ref(false)
const createForm = reactive({
  name: '',
  slug: '',
  description: '',
})

const showRedeemCreateModal = ref(false)
const pendingCreateRedeemCode = ref('')
const pendingTeamRedeemCode = ref('')

const isManager = computed(() => isTeamManagerRole(activeTeam.value?.role))
const activeTeamPendingVoiceCount = computed(() => {
  if (!isManager.value || !activeTeam.value) return 0
  if (voicePendingOverride.value !== null) {
    return voicePendingOverride.value
  }
  return reminderStore?.getTeamVoicePendingCount(activeTeam.value.id) ?? 0
})

const visibleTabs = computed(() => {
  const base: Array<{ id: TabId; label: string; badgeCount?: number }> = [
    { id: 'overview', label: t('team.tabs.overview') },
    { id: 'members', label: t('team.tabs.members') },
    { id: 'keys', label: t('team.tabs.keys') },
    { id: 'voices', label: '数字资产', badgeCount: activeTeamPendingVoiceCount.value },
    { id: 'reports', label: t('team.tabs.reports') },
  ]
  if (isManager.value) {
    base.push(
      { id: 'billing', label: t('team.tabs.billing') },
      { id: 'settings', label: t('team.tabs.settings') }
    )
  }
  return base
})

function handleVoiceRemindersChanged(pendingCount?: number) {
  if (typeof pendingCount === 'number') {
    voicePendingOverride.value = Math.max(0, pendingCount)
  }
  if (reminderStore) {
    void reminderStore.fetchSummary(true).then(() => {
      voicePendingOverride.value = null
    })
  }
}

function handleNavigateBilling(action: 'recharge' | 'transfer' | 'redeem') {
  billingInitialAction.value = action
  activeTab.value = 'billing'
}

function handleNavigateInvite() {
  openInviteNonce.value += 1
  activeTab.value = 'members'
}

function openCreateModal() {
  if (createTeamDisabled.value) return
  createForm.name = ''
  createForm.slug = ''
  createForm.description = ''
  showCreateModal.value = true
}

function openRedeemCreateModal(initialCode = '') {
  if (!subscriptionWritesEnabled.value) return
  pendingCreateRedeemCode.value = initialCode
  showRedeemCreateModal.value = true
}

function handleCloseRedeemCreateModal() {
  showRedeemCreateModal.value = false
  pendingCreateRedeemCode.value = ''
}

async function handleRedeemCreatedTeam(result: TeamRedeemCreateTeamResponse) {
  showRedeemCreateModal.value = false
  pendingCreateRedeemCode.value = ''
  await loadTeams(result.team.id)
  activeTab.value = 'billing'
}

async function submitCreateTeam() {
  creatingTeam.value = true
  try {
    const created = await teamAPI.createTeam({
      name: createForm.name,
      ...(createForm.slug ? { slug: createForm.slug } : {}),
      ...(createForm.description ? { description: createForm.description } : {}),
    })
    appStore.showSuccess(t('team.createModal.created'))
    showCreateModal.value = false
    await loadTeams(created.id)
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    creatingTeam.value = false
  }
}

let activeSeq = 0
let activeRequest: AbortController | undefined
let listRequest: AbortController | undefined
let projectRequest: AbortController | undefined
let selectionRefresh = Promise.resolve()
let disposed = false

async function loadProjects() {
  const id = selectedTeamId.value
  if (!id || disposed) return
  projectRequest?.abort()
  const controller = new AbortController()
  projectRequest = controller
  try {
    const list = await teamAPI.listProjects(id, { limit: 100 }, controller.signal)
    if (!controller.signal.aborted && id === selectedTeamId.value) projects.value = list
  } catch {
    if (!controller.signal.aborted && id === selectedTeamId.value) projects.value = []
  }
}

async function refreshActiveTeam() {
  if (disposed) return
  const seq = ++activeSeq
  activeRequest?.abort()
  projectRequest?.abort()
  const detailTeamId = selectedTeamId.value
  if (!detailTeamId || activeTeam.value?.id !== detailTeamId) {
    activeTeam.value = null
    wallet.value = null
    subscription.value = null
    members.value = []
    projects.value = []
    availableGroups.value = []
  }
  if (!detailTeamId) return
  activeRequest = new AbortController()
  const { signal } = activeRequest
  const stale = () => signal.aborted || seq !== activeSeq || detailTeamId !== selectedTeamId.value
  try {
    const detail = await teamAPI.getTeam(detailTeamId, signal)
    if (stale() || detail.id !== detailTeamId) return
    activeTeam.value = detail
    const manager = isTeamManagerRole(detail.role)
    if (!manager && (activeTab.value === 'billing' || activeTab.value === 'settings')) {
      activeTab.value = 'overview'
    }
    const initialProjects = projectRequest
    const [mList, pList, gList, wData, subData] = await Promise.all([
      teamAPI.listMembers(detail.id, { limit: 100 }, signal),
      teamAPI.listProjects(detail.id, { limit: 100 }, signal),
      teamAPI.listAvailableGroups(detail.id, signal).catch(() => []),
      manager ? teamAPI.getWallet(detail.id, signal).catch(() => null) : Promise.resolve(null),
      teamAPI.getSubscription(detail.id, signal).catch(() => null),
    ])
    if (stale()) return
    members.value = mList
    if (initialProjects === projectRequest) projects.value = pList
    availableGroups.value = gList
    wallet.value = wData
    subscription.value = subData
  } catch (err) {
    if (!stale()) appStore.showError(extractTeamErrorMessage(err))
  }
}

async function loadTeams(preferId?: number) {
  if (disposed) return
  listRequest?.abort()
  const controller = new AbortController()
  listRequest = controller
  loadingTeams.value = true
  try {
    const list = await teamAPI.listTeams({ limit: 100 }, controller.signal)
    if (controller.signal.aborted) return
    teams.value = list
    const target =
      (preferId && list.find((item) => item.id === preferId)?.id) ||
      (selectedTeamId.value && list.find((item) => item.id === selectedTeamId.value)?.id) ||
      list[0]?.id || 0
    if (target === selectedTeamId.value) {
      await refreshActiveTeam()
    } else {
      selectedTeamId.value = target
      // The synchronous watcher owns changes. Await it for the redeem handoff.
      await selectionRefresh
    }
  } catch (err) {
    if (!controller.signal.aborted) appStore.showError(extractTeamErrorMessage(err))
  } finally {
    if (!controller.signal.aborted) loadingTeams.value = false
  }
}

async function refreshAll() {
  await loadTeams(selectedTeamId.value || undefined)
}

watch(selectedTeamId, () => {
  voicePendingOverride.value = null
  selectionRefresh = refreshActiveTeam()
}, { flush: 'sync' })

onUnmounted(() => {
  disposed = true
  ++activeSeq
  activeRequest?.abort()
  listRequest?.abort()
  projectRequest?.abort()
})

onMounted(async () => {
  const rawTeamQuery = Number(route?.query?.team)
  const preferTeamId = Number.isInteger(rawTeamQuery) && rawTeamQuery > 0 ? rawTeamQuery : undefined
  const rawTabQuery = typeof route?.query?.tab === 'string' ? route.query.tab : ''
  const validTabs: TabId[] = ['overview', 'members', 'keys', 'voices', 'reports', 'billing', 'settings']
  if (validTabs.includes(rawTabQuery as TabId)) {
    activeTab.value = rawTabQuery as TabId
  }
  await Promise.all([
    !appStore.publicSettingsLoaded ? appStore.fetchPublicSettings().catch(() => {}) : Promise.resolve(),
    authStore.refreshUser().catch(() => {}),
    loadTeams(preferTeamId),
    reminderStore ? reminderStore.fetchSummary(true).catch(() => {}) : Promise.resolve(),
  ])
  if (disposed) return
  if (preferTeamId && route?.query?.team && router?.replace) {
    const nextQuery = { ...route.query }
    delete nextQuery.team
    await router.replace({ query: nextQuery }).catch(() => {})
  }
  if (typeof window !== 'undefined' && window.sessionStorage && subscriptionWritesEnabled.value) {
    try {
      const pending = (window.sessionStorage.getItem(PENDING_TEAM_REDEEM_STORAGE_KEY) || '').trim()
      if (pending) {
        window.sessionStorage.removeItem(PENDING_TEAM_REDEEM_STORAGE_KEY)
        if (activeTeam.value && isManager.value && activeTeam.value.status === 'active') {
          pendingTeamRedeemCode.value = pending
          activeTab.value = 'billing'
          billingInitialAction.value = 'redeem'
        } else {
          openRedeemCreateModal(pending)
        }
      }
    } catch {
      // Ignore storage access errors.
    }
  }
})
</script>
