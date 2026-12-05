<template>
  <AppLayout>
    <div class="mx-auto max-w-7xl space-y-6">
      <!-- Top Workspace Header & Team Switcher -->
      <div class="flex flex-wrap items-center justify-between gap-4">
        <div class="flex flex-wrap items-center gap-3">
          <h1 class="text-xl font-semibold text-gray-900 dark:text-white">{{ t('team.nav.workspace') }}</h1>
          <select
            v-if="teams.length > 0"
            v-model.number="selectedTeamId"
            class="input !py-1.5 text-sm min-w-[210px]"
            aria-label="选择团队"
          >
            <option v-for="item in teams" :key="item.id" :value="item.id">
              {{ item.name }} ({{ t(`team.roles.${item.role}`) }})
            </option>
          </select>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <RouterLink to="/teams/join" class="btn btn-secondary btn-sm">
            {{ t('team.empty.joinBtn') }}
          </RouterLink>
          <button
            type="button"
            class="btn btn-primary btn-sm"
            :disabled="!writesEnabled"
            @click="openCreateModal"
          >
            {{ t('team.empty.createBtn') }}
          </button>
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
        class="rounded-xl border border-gray-200 bg-white p-12 text-center text-sm text-gray-400 dark:border-dark-700 dark:bg-dark-800"
      >
        {{ t('common.loading') }}
      </div>

      <!-- Empty State -->
      <div
        v-else-if="teams.length === 0"
        class="rounded-2xl border border-dashed border-gray-300 bg-white p-12 text-center dark:border-dark-600 dark:bg-dark-800"
      >
        <h2 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('team.empty.title') }}</h2>
        <p class="mx-auto mt-2 max-w-xl text-sm text-gray-500 dark:text-gray-400">{{ t('team.empty.desc') }}</p>
        <div class="mt-6 flex flex-wrap justify-center gap-3">
          <button type="button" class="btn btn-primary" :disabled="!writesEnabled" @click="openCreateModal">
            {{ t('team.empty.createBtn') }}
          </button>
          <RouterLink to="/teams/join" class="btn btn-secondary">
            {{ t('team.empty.joinBtn') }}
          </RouterLink>
        </div>
      </div>

      <!-- Active Team Tabs -->
      <template v-else-if="activeTeam">
        <div class="border-b border-gray-200 dark:border-dark-700">
          <nav class="-mb-px flex flex-wrap gap-1" aria-label="Team Workspace Tabs">
            <button
              v-for="tab in visibleTabs"
              :key="tab.id"
              type="button"
              class="border-b-2 px-4 py-2.5 text-sm font-medium transition"
              :class="activeTab === tab.id
                ? 'border-primary-600 text-primary-600 dark:border-primary-400 dark:text-primary-400'
                : 'border-transparent text-gray-500 hover:border-gray-300 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200'"
              @click="activeTab = tab.id"
            >
              {{ tab.label }}
            </button>
          </nav>
        </div>

        <TeamOverviewTab
          v-if="activeTab === 'overview'"
          :team="activeTeam"
          :wallet="wallet"
          :members="members"
          :writes-enabled="writesEnabled"
          @navigate-billing="handleNavigateBilling"
        />

        <TeamMembersTab
          v-else-if="activeTab === 'members'"
          :team="activeTeam"
          :members="members"
          :available-groups="availableGroups"
          :writes-enabled="writesEnabled"
          @refresh="refreshActiveTeam"
        />

        <TeamKeysTab
          v-else-if="activeTab === 'keys'"
          :team="activeTeam"
          :members="members"
          :projects="projects"
          :available-groups="availableGroups"
          :writes-enabled="writesEnabled"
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
          :writes-enabled="writesEnabled"
          :initial-action="billingInitialAction"
          @refresh-wallet="refreshActiveTeam"
          @clear-initial-action="billingInitialAction = null"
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
              required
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
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { teamAPI } from '@/api/team'
import { userGroupsAPI } from '@/api/groups'
import { useAppStore } from '@/stores/app'
import type { Group } from '@/types'
import type { Team, TeamMember, TeamProject, TeamWallet } from '@/types/team'
import TeamOverviewTab from '@/features/team-workspace/components/TeamOverviewTab.vue'
import TeamMembersTab from '@/features/team-workspace/components/TeamMembersTab.vue'
import TeamKeysTab from '@/features/team-workspace/components/TeamKeysTab.vue'
import TeamProjectsReportsTab from '@/features/team-workspace/components/TeamProjectsReportsTab.vue'
import TeamBillingTab from '@/features/team-workspace/components/TeamBillingTab.vue'
import TeamSettingsTab from '@/features/team-workspace/components/TeamSettingsTab.vue'
import { extractTeamErrorMessage, isTeamManagerRole } from '@/features/team-workspace/utils'

type TabId = 'overview' | 'members' | 'keys' | 'reports' | 'billing' | 'settings'

const { t } = useI18n()
const appStore = useAppStore()

const writesEnabled = computed(() => appStore.cachedPublicSettings?.team_workspace_enabled === true)

const loadingTeams = ref(false)
const teams = ref<Team[]>([])
const selectedTeamId = ref<number>(0)
const activeTeam = ref<Team | null>(null)
const wallet = ref<TeamWallet | null>(null)
const members = ref<TeamMember[]>([])
const projects = ref<TeamProject[]>([])
const availableGroups = ref<Group[]>([])
const activeTab = ref<TabId>('overview')
const billingInitialAction = ref<'recharge' | 'transfer' | null>(null)

const showCreateModal = ref(false)
const creatingTeam = ref(false)
const createForm = reactive({
  name: '',
  slug: '',
  description: '',
})

const isManager = computed(() => isTeamManagerRole(activeTeam.value?.role))

const visibleTabs = computed(() => {
  const base: Array<{ id: TabId; label: string }> = [
    { id: 'overview', label: t('team.tabs.overview') },
    { id: 'members', label: t('team.tabs.members') },
    { id: 'keys', label: t('team.tabs.keys') },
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

function handleNavigateBilling(action: 'recharge' | 'transfer') {
  billingInitialAction.value = action
  activeTab.value = 'billing'
}

function openCreateModal() {
  createForm.name = ''
  createForm.slug = ''
  createForm.description = ''
  showCreateModal.value = true
}

async function submitCreateTeam() {
  creatingTeam.value = true
  try {
    const created = await teamAPI.createTeam({
      name: createForm.name,
      slug: createForm.slug,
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

async function loadProjects() {
  if (!selectedTeamId.value) return
  try {
    projects.value = await teamAPI.listProjects(selectedTeamId.value, { limit: 100 })
  } catch {
    projects.value = []
  }
}

async function refreshActiveTeam() {
  if (!selectedTeamId.value) {
    activeTeam.value = null
    wallet.value = null
    members.value = []
    projects.value = []
    return
  }
  try {
    const detail = await teamAPI.getTeam(selectedTeamId.value)
    activeTeam.value = detail
    const manager = isTeamManagerRole(detail.role)
    if (!manager && (activeTab.value === 'billing' || activeTab.value === 'settings')) {
      activeTab.value = 'overview'
    }
    const [mList, pList, wData] = await Promise.all([
      teamAPI.listMembers(detail.id, { limit: 100 }),
      teamAPI.listProjects(detail.id, { limit: 100 }),
      manager ? teamAPI.getWallet(detail.id).catch(() => null) : Promise.resolve(null),
    ])
    members.value = mList
    projects.value = pList
    wallet.value = wData
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  }
}

async function loadTeams(preferId?: number) {
  loadingTeams.value = true
  try {
    const list = await teamAPI.listTeams({ limit: 100 })
    teams.value = list
    if (list.length === 0) {
      selectedTeamId.value = 0
      activeTeam.value = null
      return
    }
    const target =
      (preferId && list.find((item) => item.id === preferId)?.id) ||
      (selectedTeamId.value && list.find((item) => item.id === selectedTeamId.value)?.id) ||
      list[0].id
    selectedTeamId.value = target
    await refreshActiveTeam()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    loadingTeams.value = false
  }
}

async function refreshAll() {
  await loadTeams(selectedTeamId.value || undefined)
}

watch(selectedTeamId, (next, prev) => {
  if (next && next !== prev) {
    void refreshActiveTeam()
  }
})

onMounted(async () => {
  if (!appStore.publicSettingsLoaded) {
    await appStore.fetchPublicSettings().catch(() => {})
  }
  userGroupsAPI
    .getAvailable()
    .then((groups) => {
      availableGroups.value = groups || []
    })
    .catch(() => {
      availableGroups.value = []
    })
  await loadTeams()
})
</script>
