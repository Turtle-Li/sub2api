<template>
  <div class="space-y-6">
    <!-- Projects & Cost Centers Directory -->
    <div class="rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-100 px-5 py-4 dark:border-dark-700">
        <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('team.reports.projectsTitle') }}</h3>
        <div class="flex items-center gap-2">
          <button type="button" class="btn btn-secondary btn-sm" @click="emit('refresh-projects')">
            {{ t('team.common.refresh') }}
          </button>
          <button
            v-if="isManager && writesEnabled && team.status === 'active'"
            type="button"
            class="btn btn-primary btn-sm"
            @click="openProjectModal(null)"
          >
            {{ t('team.reports.createProjectBtn') }}
          </button>
        </div>
      </div>

      <div class="overflow-x-auto">
        <table class="min-w-full divide-y divide-gray-100 text-sm dark:divide-dark-700">
          <thead class="bg-gray-50/70 text-left text-xs font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
            <tr>
              <th class="px-5 py-3">{{ t('team.reports.projectName') }}</th>
              <th class="px-4 py-3">{{ t('team.reports.projectCode') }}</th>
              <th class="px-4 py-3">{{ t('team.reports.costCenter') }}</th>
              <th v-if="isManager" class="px-4 py-3 min-w-[210px]">{{ t('team.members.budgetCol') }}</th>
              <th class="px-4 py-3">{{ t('team.common.status') }}</th>
              <th v-if="isManager" class="px-5 py-3 text-right">{{ t('team.common.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-if="projects.length === 0">
              <td :colspan="isManager ? 6 : 4" class="px-5 py-6 text-center text-xs text-gray-400">
                {{ t('team.common.noData') }}
              </td>
            </tr>
            <tr v-for="p in projects" :key="p.id">
              <td class="px-5 py-3.5">
                <p class="font-medium text-gray-900 dark:text-white">{{ p.name }}</p>
                <p v-if="p.description" class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">{{ p.description }}</p>
              </td>
              <td class="px-4 py-3.5 font-mono text-xs text-gray-700 dark:text-gray-300">{{ p.code }}</td>
              <td class="px-4 py-3.5 text-xs text-gray-600 dark:text-gray-300">{{ p.cost_center || '—' }}</td>
              <td v-if="isManager" class="px-4 py-3.5 space-y-2">
                <BudgetProgressBar
                  :label="t('team.common.daily')"
                  :spent="p.daily_spent"
                  :cap="p.daily_budget_cap"
                  :alert-threshold-pct="p.alert_threshold_pct"
                />
                <BudgetProgressBar
                  :label="t('team.common.monthly')"
                  :spent="p.monthly_spent"
                  :cap="p.monthly_budget_cap"
                  :alert-threshold-pct="p.alert_threshold_pct"
                />
              </td>
              <td class="px-4 py-3.5">
                <span
                  class="inline-flex rounded-full px-2 py-0.5 text-xs font-medium"
                  :class="p.status === 'active'
                    ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300'
                    : 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-gray-400'"
                >
                  {{ t(`team.status.${p.status}`) }}
                </span>
              </td>
              <td v-if="isManager" class="px-5 py-3.5 text-right">
                <div v-if="p.status === 'active'" class="inline-flex gap-1.5">
                  <button
                    type="button"
                    class="btn btn-secondary btn-xs"
                    :disabled="!writesEnabled"
                    @click="openProjectModal(p)"
                  >
                    {{ t('team.keys.edit') }}
                  </button>
                  <button
                    type="button"
                    class="btn btn-xs border border-red-300 bg-red-50 text-red-700 hover:bg-red-100 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300"
                    :disabled="!writesEnabled"
                    @click="archivingProject = p"
                  >
                    {{ t('team.reports.archiveProject') }}
                  </button>
                </div>
                <span v-else class="text-xs text-gray-400">—</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Multi-Dimensional Cost Reports & CSV Export -->
    <div class="rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-100 px-5 py-4 dark:border-dark-700">
        <div>
          <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('team.reports.reportsTitle') }}</h3>
          <p v-if="overview" class="mt-0.5 text-xs text-gray-500 tabular-nums dark:text-gray-400">
            {{ overview.request_count.toLocaleString() }} req · {{ formatCredit(overview.debited_amount) }} · Cache {{ formatCacheHitRate(overview.cache_hit_rate) }}
          </p>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <div class="inline-flex rounded-lg border border-gray-200 p-0.5 text-xs dark:border-dark-600">
            <button
              v-for="opt in rangePresets"
              :key="opt.key"
              type="button"
              class="rounded-md px-2.5 py-1 transition"
              :class="rangePreset === opt.key ? 'bg-gray-900 text-white dark:bg-white dark:text-gray-900' : 'text-gray-600 dark:text-gray-300'"
              @click="selectRangePreset(opt.key)"
            >
              {{ opt.label }}
            </button>
          </div>
          <div v-if="rangePreset === 'custom'" class="flex items-center gap-1.5 text-xs">
            <input v-model="customStart" type="date" class="input !py-1 !text-xs" @change="loadReports" />
            <span class="text-gray-400">→</span>
            <input v-model="customEnd" type="date" class="input !py-1 !text-xs" @change="loadReports" />
          </div>
          <button
            type="button"
            class="btn btn-primary btn-sm"
            :disabled="exporting"
            @click="handleExportCsv"
          >
            {{ exporting ? t('team.reports.exporting') : t('team.reports.exportCsv') }}
          </button>
        </div>
      </div>

      <!-- Dimension Selector -->
      <div class="flex flex-wrap items-center gap-1.5 border-b border-gray-100 px-5 py-3 dark:border-dark-700">
        <button
          v-for="dim in dimensions"
          :key="dim.value"
          type="button"
          class="rounded-lg px-3 py-1.5 text-xs font-medium transition"
          :class="activeDimension === dim.value
            ? 'bg-primary-50 text-primary-700 dark:bg-primary-950/40 dark:text-primary-300'
            : 'text-gray-600 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-dark-700'"
          @click="selectDimension(dim.value)"
        >
          {{ dim.label }}
        </button>
      </div>

      <div class="overflow-x-auto">
        <table class="min-w-full divide-y divide-gray-100 text-sm dark:divide-dark-700">
          <thead class="bg-gray-50/70 text-left text-xs font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
            <tr>
              <th class="px-5 py-3">{{ t('team.reports.colDimension') }}</th>
              <th class="px-4 py-3 text-right">{{ t('team.reports.colRequests') }}</th>
              <th class="px-4 py-3 text-right">{{ t('team.reports.colTokens') }}</th>
              <th class="px-4 py-3 text-right">{{ t('team.reports.colCacheTokens') }}</th>
              <th class="px-4 py-3 min-w-[150px]">{{ t('team.reports.colCacheHit') }}</th>
              <th class="px-5 py-3 text-right">{{ t('team.reports.colDebited') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-if="loadingReports">
              <td colspan="6" class="px-5 py-8 text-center text-xs text-gray-400">{{ t('common.loading') }}</td>
            </tr>
            <tr v-else-if="breakdown.length === 0">
              <td colspan="6" class="px-5 py-8 text-center text-xs text-gray-400">{{ t('team.common.noData') }}</td>
            </tr>
            <tr v-for="row in breakdown" :key="String(row.key ?? '__null__')" class="hover:bg-gray-50/60 dark:hover:bg-dark-700/30">
              <td class="px-5 py-3.5 font-medium text-gray-900 dark:text-white">
                {{ formatDimensionKey(row.key) }}
              </td>
              <td class="px-4 py-3.5 text-right tabular-nums text-gray-700 dark:text-gray-300">
                {{ row.request_count.toLocaleString() }}
              </td>
              <td class="px-4 py-3.5 text-right text-xs tabular-nums text-gray-600 dark:text-gray-300">
                {{ formatTokens(row.input_tokens) }} / {{ formatTokens(row.output_tokens) }}
              </td>
              <td class="px-4 py-3.5 text-right text-xs tabular-nums text-gray-600 dark:text-gray-300">
                {{ formatTokens(row.cache_read_tokens) }} / {{ formatTokens(row.cache_creation_tokens) }}
              </td>
              <td class="px-4 py-3.5">
                <div class="flex items-center gap-2">
                  <div class="h-1.5 flex-1 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700">
                    <div
                      v-if="row.cache_hit_rate !== null"
                      class="h-full rounded-full bg-emerald-500"
                      :style="{ width: `${Math.min(100, Math.max(0, row.cache_hit_rate * 100))}%` }"
                    />
                  </div>
                  <span class="w-12 text-right text-xs font-medium tabular-nums text-gray-700 dark:text-gray-200">
                    {{ formatCacheHitRate(row.cache_hit_rate) }}
                  </span>
                </div>
              </td>
              <td class="px-5 py-3.5 text-right font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ formatCredit(row.debited_amount) }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Create / Edit Project Modal -->
    <BaseDialog
      :show="showProjectModal"
      :title="editingProject ? t('team.reports.editProjectTitle') : t('team.reports.createProjectBtn')"
      width="normal"
      @close="showProjectModal = false"
    >
      <form id="team-project-form" class="space-y-4" @submit.prevent="submitProject">
        <div class="grid gap-4 sm:grid-cols-2">
          <div>
            <label class="input-label">{{ t('team.reports.projectCode') }}</label>
            <input v-model.trim="projectForm.code" required maxlength="64" class="input mt-1 w-full font-mono text-xs" placeholder="proj-search" />
            <p class="mt-1 text-[11px] text-gray-400">{{ t('team.reports.projectCodeHint') }}</p>
          </div>
          <div>
            <label class="input-label">{{ t('team.reports.projectName') }}</label>
            <input v-model.trim="projectForm.name" required maxlength="120" class="input mt-1 w-full" />
          </div>
        </div>
        <div>
          <label class="input-label">{{ t('team.reports.costCenter') }}</label>
          <input v-model.trim="projectForm.cost_center" maxlength="64" class="input mt-1 w-full" :placeholder="t('team.reports.costCenterPlaceholder')" />
        </div>
        <div>
          <label class="input-label">{{ t('team.createModal.description') }}</label>
          <textarea v-model.trim="projectForm.description" rows="2" class="input mt-1 w-full" />
        </div>
        <div class="grid gap-4 sm:grid-cols-3">
          <div>
            <label class="input-label">{{ t('team.common.dailyCap') }}</label>
            <input v-model.number="projectForm.daily_budget_cap" type="number" step="0.01" min="0" class="input mt-1 w-full" />
          </div>
          <div>
            <label class="input-label">{{ t('team.common.monthlyCap') }}</label>
            <input v-model.number="projectForm.monthly_budget_cap" type="number" step="0.01" min="0" class="input mt-1 w-full" />
          </div>
          <div>
            <label class="input-label">{{ t('team.members.alertThreshold') }}</label>
            <input v-model.number="projectForm.alert_threshold_pct" type="number" min="0" max="100" class="input mt-1 w-full" />
          </div>
        </div>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="showProjectModal = false">{{ t('team.common.cancel') }}</button>
          <button type="submit" form="team-project-form" class="btn btn-primary" :disabled="submittingProject">
            {{ submittingProject ? t('team.common.saving') : t('team.common.save') }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- Confirm Archive Project Modal -->
    <BaseDialog :show="!!archivingProject" :title="t('team.reports.archiveProject')" width="normal" @close="archivingProject = null">
      <p v-if="archivingProject" class="text-sm text-gray-700 dark:text-gray-200">
        {{ t('team.reports.archiveProjectConfirm', { name: archivingProject.name }) }}
      </p>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="archivingProject = null">{{ t('team.common.cancel') }}</button>
          <button type="button" class="btn bg-red-600 text-white hover:bg-red-700" :disabled="submittingProject" @click="confirmArchiveProject">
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
import type { Group } from '@/types'
import type {
  Team,
  TeamMember,
  TeamProject,
  TeamReportBreakdownItem,
  TeamReportDimension,
  TeamReportMetrics,
} from '@/types/team'
import BudgetProgressBar from './BudgetProgressBar.vue'
import {
  buildReportRange,
  dateInputToRange,
  extractTeamErrorMessage,
  formatCacheHitRate,
  formatCredit,
  formatTokens,
  isTeamManagerRole,
  triggerBlobDownload,
} from '../utils'

const props = defineProps<{
  team: Team
  members: TeamMember[]
  projects: TeamProject[]
  availableGroups: Group[]
  writesEnabled: boolean
}>()

const emit = defineEmits<{ (event: 'refresh-projects'): void }>()

const { t } = useI18n()
const appStore = useAppStore()
const isManager = computed(() => isTeamManagerRole(props.team.role))

const rangePreset = ref<'7d' | '30d' | 'month' | 'custom'>('30d')
const todayStr = new Date().toISOString().slice(0, 10)
const weekAgoStr = new Date(Date.now() - 7 * 86400_000).toISOString().slice(0, 10)
const customStart = ref(weekAgoStr)
const customEnd = ref(todayStr)

const activeDimension = ref<TeamReportDimension>('member')
const loadingReports = ref(false)
const exporting = ref(false)
const overview = ref<TeamReportMetrics | null>(null)
const breakdown = ref<TeamReportBreakdownItem[]>([])

const showProjectModal = ref(false)
const editingProject = ref<TeamProject | null>(null)
const submittingProject = ref(false)
const archivingProject = ref<TeamProject | null>(null)

const projectForm = reactive({
  code: '',
  name: '',
  cost_center: '',
  description: '',
  daily_budget_cap: 0,
  monthly_budget_cap: 0,
  alert_threshold_pct: 80,
})

const rangePresets = computed(() => [
  { key: '7d' as const, label: t('team.reports.range7d') },
  { key: '30d' as const, label: t('team.reports.range30d') },
  { key: 'month' as const, label: t('team.reports.rangeMonth') },
  { key: 'custom' as const, label: t('team.reports.customRange') },
])

const dimensions = computed(() => [
  { value: 'member' as TeamReportDimension, label: t('team.reports.dimMember') },
  { value: 'api_key' as TeamReportDimension, label: t('team.reports.dimApiKey') },
  { value: 'project' as TeamReportDimension, label: t('team.reports.dimProject') },
  { value: 'cost_center' as TeamReportDimension, label: t('team.reports.dimCostCenter') },
  { value: 'model' as TeamReportDimension, label: t('team.reports.dimModel') },
  { value: 'group' as TeamReportDimension, label: t('team.reports.dimGroup') },
])

function currentRange() {
  if (rangePreset.value === 'custom') {
    return dateInputToRange(customStart.value, customEnd.value)
  }
  return buildReportRange(rangePreset.value)
}

function formatDimensionKey(raw: string | null): string {
  if (!raw) return t('team.reports.unattributed')
  if (activeDimension.value === 'member') {
    const m = props.members.find((item) => String(item.user_id) === raw)
    return m ? (m.username ? `${m.username} (${m.email})` : m.email || `#${raw}`) : `成员 #${raw}`
  }
  if (activeDimension.value === 'group') {
    const g = props.availableGroups.find((item) => String(item.id) === raw)
    return g ? `${g.name} (#${raw})` : `分组 #${raw}`
  }
  if (activeDimension.value === 'api_key') {
    return `Key #${raw}`
  }
  return raw
}

async function loadReports() {
  loadingReports.value = true
  try {
    const range = currentRange()
    const [ov, rows] = await Promise.all([
      teamAPI.getReportOverview(props.team.id, range),
      teamAPI.getReportBreakdown(props.team.id, { ...range, dimension: activeDimension.value }),
    ])
    overview.value = ov
    breakdown.value = rows
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    loadingReports.value = false
  }
}

function selectRangePreset(preset: '7d' | '30d' | 'month' | 'custom') {
  rangePreset.value = preset
  void loadReports()
}

function selectDimension(dim: TeamReportDimension) {
  activeDimension.value = dim
  void loadReports()
}

async function handleExportCsv() {
  exporting.value = true
  try {
    const { blob, filename } = await teamAPI.exportReportCsv(props.team.id, currentRange())
    triggerBlobDownload(blob, filename)
    appStore.showSuccess(t('team.reports.exportSuccess'))
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    exporting.value = false
  }
}

function openProjectModal(project: TeamProject | null) {
  editingProject.value = project
  projectForm.code = project?.code || ''
  projectForm.name = project?.name || ''
  projectForm.cost_center = project?.cost_center || ''
  projectForm.description = project?.description || ''
  projectForm.daily_budget_cap = project?.daily_budget_cap ?? 0
  projectForm.monthly_budget_cap = project?.monthly_budget_cap ?? 0
  projectForm.alert_threshold_pct = project?.alert_threshold_pct ?? 80
  showProjectModal.value = true
}

async function submitProject() {
  submittingProject.value = true
  try {
    if (editingProject.value) {
      await teamAPI.updateProject(props.team.id, editingProject.value.id, {
        code: projectForm.code,
        name: projectForm.name,
        cost_center: projectForm.cost_center,
        description: projectForm.description,
        daily_budget_cap: Number(projectForm.daily_budget_cap) || 0,
        monthly_budget_cap: Number(projectForm.monthly_budget_cap) || 0,
        alert_threshold_pct: Number(projectForm.alert_threshold_pct) || 0,
      })
    } else {
      await teamAPI.createProject(props.team.id, {
        code: projectForm.code,
        name: projectForm.name,
        cost_center: projectForm.cost_center,
        description: projectForm.description,
        daily_budget_cap: Number(projectForm.daily_budget_cap) || 0,
        monthly_budget_cap: Number(projectForm.monthly_budget_cap) || 0,
        alert_threshold_pct: Number(projectForm.alert_threshold_pct) || 0,
      })
    }
    appStore.showSuccess(t('team.common.save'))
    showProjectModal.value = false
    emit('refresh-projects')
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    submittingProject.value = false
  }
}

async function confirmArchiveProject() {
  if (!archivingProject.value) return
  submittingProject.value = true
  try {
    await teamAPI.archiveProject(props.team.id, archivingProject.value.id)
    appStore.showSuccess(t('team.status.archived'))
    archivingProject.value = null
    emit('refresh-projects')
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    submittingProject.value = false
  }
}

watch(
  () => props.team.id,
  () => {
    void loadReports()
  },
  { immediate: true }
)
</script>
