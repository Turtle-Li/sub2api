<template>
  <AppLayout>
    <div class="space-y-5">
      <!-- Style A Header with Inline Date Range, Granularity & Export CSV -->
      <header class="flex flex-wrap items-end justify-between gap-4">
        <div class="min-w-0">
          <h1 class="text-2xl font-bold tracking-tight text-gray-900 dark:text-white">{{ t('usage.title') }}</h1>
          <p class="mt-1 text-sm text-gray-500 dark:text-zinc-400">{{ t('usage.description') }}</p>
        </div>
        <div v-if="activeTab !== 'media'" class="flex flex-wrap items-center gap-2.5">
          <DateRangePicker
            v-model:start-date="startDate"
            v-model:end-date="endDate"
            @change="onDateRangeChange"
          />
          <div v-if="activeTab === 'usage'" class="w-28">
            <Select v-model="granularity" :options="granularityOptions" @change="loadChartData()" />
          </div>
          <button
            v-if="activeTab === 'usage'"
            type="button"
            @click="exportToCSV"
            :disabled="exporting"
            class="btn btn-primary rounded-full px-4 py-2 text-xs"
          >
            {{ exporting ? t('usage.exporting') : t('usage.exportCsv') }}
          </button>
        </div>
      </header>

      <!-- Fixed Primary Tab Navigation (Zero Vertical Shift Across Tabs) -->
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex flex-wrap items-center gap-3">
          <div
            class="inline-flex items-center rounded-full border border-gray-200 bg-white p-0.5 text-xs dark:border-white/10 dark:bg-white/[0.04]"
          >
            <button
              type="button"
              class="rounded-full px-3.5 py-1 font-medium transition-colors"
              :class="activeTab === 'usage' ? 'bg-gray-900 text-white dark:bg-white dark:text-zinc-950' : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'"
              @click="activeTab = 'usage'"
            >
              {{ t('usage.tabs.usage') }}
            </button>
            <button
              type="button"
              data-testid="user-usage-tab-media"
              class="rounded-full px-3.5 py-1 font-medium transition-colors"
              :class="activeTab === 'media' ? 'bg-gray-900 text-white dark:bg-white dark:text-zinc-950' : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'"
              @click="switchToMedia"
            >
              {{ isEn ? 'CLI & Media' : '创作与 CLI 记录' }}
            </button>
            <button
              v-if="errorViewEnabled"
              type="button"
              class="rounded-full px-3.5 py-1 font-medium transition-colors"
              :class="activeTab === 'errors' ? 'bg-gray-900 text-white dark:bg-white dark:text-zinc-950' : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'"
              @click="switchToErrors"
            >
              {{ t('usage.tabs.errors') }}
            </button>
          </div>

          <span
            v-if="activeTab !== 'media'"
            class="rounded-full border border-gray-200 bg-white px-2.5 py-0.5 font-mono text-[11px] tabular-nums text-gray-500 dark:border-white/10 dark:bg-white/[0.04] dark:text-zinc-400"
          >
            {{ activeTab === 'errors' ? errorTotal : pagination.total }}
          </span>
        </div>

        <!-- Wallet Scope Quick Switch (Applies to KPI, Charts & Usage List) -->
        <div
          v-if="activeTab === 'usage'"
          class="inline-flex items-center rounded-full border border-gray-200 bg-white p-0.5 text-xs dark:border-white/10 dark:bg-white/[0.04]"
          role="group"
          :aria-label="isEn ? 'Wallet scope filter' : '钱包维度筛选'"
        >
          <button
            v-for="opt in walletScopeOptions"
            :key="opt.key"
            type="button"
            :data-testid="`usage-wallet-scope-${opt.key}`"
            class="inline-flex items-center gap-1 rounded-full px-3 py-1 font-medium transition-colors"
            :class="
              activeWalletScopeKey === opt.key
                ? 'bg-violet-600 text-white shadow-sm dark:bg-violet-500 dark:text-white'
                : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'
            "
            @click="setWalletScope(opt.value)"
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <!-- Regular API Overview (Masthead KPI + Proportional Distribution) -->
      <template v-if="activeTab === 'usage'">
        <UserUsageStatsCards v-if="usageStats" :stats="usageStats" :show-account-cost="false" :strike-standard-cost="true" />
        <p v-else class="us-stat-tile p-4 text-sm text-gray-500 dark:text-zinc-400" role="status">
          {{ endpointStatsLoading ? t('common.loading') : t('usage.statsUnavailable') }}
        </p>

        <UserUsageAnalyticsGrid
          v-model:model-metric="modelDistributionMetric"
          :models="requestedModelStats"
          :endpoints="inboundEndpointStats"
          :groups="groupStats"
          :trend-data="trendData"
          :model-loading="chartsLoading"
          :endpoint-loading="endpointStatsLoading"
          :charts-loading="chartsLoading"
          :start-date="startDate"
          :end-date="endDate"
          @select-model="quickFilterByModel"
          @select-group="quickFilterByGroup"
        />
      </template>

      <!-- Unified Activity Workspace -->
      <section class="space-y-3.5">
        <!-- Single-Row Filter + Quick Actions Bar (Usage / Errors only; Media has self-contained toolbar) -->
        <div v-if="activeTab !== 'media'" class="space-y-2.5">
          <div class="flex flex-col gap-2.5 lg:flex-row lg:items-center">
            <div v-if="activeTab === 'errors'" class="grid flex-1 grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-4">
              <Select v-model="errorFilter.api_key_id" :options="errorKeyOptions" :placeholder="t('usage.errors.keyName')" @change="applyErrorFilters" />
              <Select
                v-model="errorFilter.model"
                :options="errorModelOptions"
                searchable
                creatable
                clearable
                :placeholder="t('usage.errors.modelPlaceholder')"
                @change="applyErrorFilters"
              />
              <Select v-model="errorFilter.category" :options="errorCategoryOptions" :placeholder="t('usage.errors.category')" @change="applyErrorFilters" />
              <Select v-model="errorFilter.status_code" :options="errorStatusOptions" :placeholder="t('usage.errors.status')" @change="applyErrorFilters" />
            </div>

            <div v-else-if="activeTab === 'usage'" class="grid flex-1 grid-cols-1 gap-2.5 sm:grid-cols-3">
              <Select
                v-model="filters.api_key_id"
                :options="apiKeyOptions"
                :placeholder="t('usage.apiKeyFilter')"
                @change="applyFilters"
              />
              <Select
                v-model="filters.model"
                :options="modelOptions"
                searchable
                :placeholder="t('usage.model')"
                @change="applyFilters"
              />
              <Select
                v-model="filters.group_id"
                :options="groupOptions"
                searchable
                :placeholder="t('admin.usage.group')"
                @change="applyFilters"
              />
            </div>

            <div class="flex shrink-0 flex-wrap items-center justify-end gap-2">
              <button
                v-if="activeTab === 'usage'"
                type="button"
                class="btn btn-secondary btn-sm rounded-full px-3 text-xs"
                :class="showAdvancedFilters || activeAdvancedFilterCount > 0 ? 'border-violet-400/40 text-violet-600 dark:text-violet-300' : ''"
                @click="showAdvancedFilters = !showAdvancedFilters"
              >
                <span>{{ isEn ? 'Filters' : '高级筛选' }}</span>
                <span
                  v-if="activeAdvancedFilterCount > 0"
                  class="ml-1.5 inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-violet-500 px-1 font-mono text-[10px] text-white"
                >
                  {{ activeAdvancedFilterCount }}
                </span>
              </button>
              <button
                type="button"
                @click="refreshData"
                :disabled="activeTab === 'errors' ? errorLoading : loading"
                class="btn btn-secondary btn-sm rounded-full px-3 text-xs"
              >
                {{ t('common.refresh') }}
              </button>
              <button
                type="button"
                @click="resetFilters"
                class="btn btn-secondary btn-sm rounded-full px-3 text-xs"
              >
                {{ t('common.reset') }}
              </button>
              <div v-show="activeTab === 'errors' || logViewMode === 'table'" class="relative" ref="columnDropdownRef">
                <button
                  type="button"
                  data-testid="usage-column-settings"
                  @click="showColumnDropdown = !showColumnDropdown"
                  class="btn btn-secondary btn-sm rounded-full px-3 text-xs"
                  :title="t('admin.users.columnSettings')"
                >
                  <Icon name="grid" size="xs" />
                  <span class="ml-1 hidden md:inline">{{ t('admin.users.columnSettings') }}</span>
                </button>
                <div
                  v-if="showColumnDropdown"
                  class="dropdown right-0 top-full z-50 mt-1 max-h-80 w-48 overflow-y-auto py-1"
                >
                  <button
                    v-for="col in currentToggleableColumns"
                    :key="col.key"
                    type="button"
                    :data-testid="`usage-column-toggle-${col.key}`"
                    @click="toggleCurrentColumn(col.key)"
                    class="dropdown-item w-full justify-between text-left"
                  >
                    <span>{{ col.label }}</span>
                    <Icon v-if="isCurrentColumnVisible(col.key)" name="check" size="sm" class="text-violet-400" />
                  </button>
                </div>
              </div>
            </div>
          </div>

          <div
            v-if="activeTab === 'usage'"
            v-show="showAdvancedFilters"
            class="grid grid-cols-1 gap-2.5 rounded-2xl border border-gray-200/80 bg-white/70 p-3.5 dark:border-white/[0.07] dark:bg-white/[0.02] sm:grid-cols-2 lg:grid-cols-4"
          >
            <div>
              <label class="input-label text-[11px]">{{ t('usage.type') }}</label>
              <Select v-model="filters.request_type" :options="requestTypeOptions" @change="applyFilters" />
            </div>
            <div>
              <label class="input-label text-[11px]">{{ t('usage.compactionFilter') }}</label>
              <Select v-model="filters.native_compaction_v2" :options="compactionOptions" @change="applyFilters" />
            </div>
            <div v-if="subscriptionFeatureEnabled">
              <label class="input-label text-[11px]">{{ t('admin.usage.billingType') }}</label>
              <Select v-model="filters.billing_type" :options="billingTypeOptions" @change="applyFilters" />
            </div>
            <div>
              <label class="input-label text-[11px]">{{ t('admin.usage.billingMode') }}</label>
              <Select v-model="filters.billing_mode" :options="billingModeOptions" @change="applyFilters" />
            </div>
          </div>
        </div>

        <!-- Activity Feed (Default) + Optional Full Table -->
        <div>
          <template v-if="activeTab === 'usage'">
            <UserUsageActivityFeed
              v-if="logViewMode === 'feed'"
              :logs="usageLogs"
              :loading="loading"
              :sort-by="sortState.sort_by"
              :sort-order="sortState.sort_order"
              @sort="handleSort"
              @ip-geo-batch-failed="handleIpGeoBatchFailed"
            />
            <div v-show="logViewMode === 'table'">
              <UsageTable
                :data="usageLogs"
                :loading="loading"
                :columns="visibleColumns"
                :server-side-sort="true"
                :show-account-billing="false"
                :show-upstream-endpoint="false"
                default-sort-key="created_at"
                default-sort-order="desc"
                @sort="handleSort"
                @ipGeoBatchFailed="handleIpGeoBatchFailed"
              />
            </div>

            <div v-if="pagination.total > 0" class="mt-4">
              <Pagination
                :page="pagination.page"
                :total="pagination.total"
                :page-size="pagination.page_size"
                @update:page="handlePageChange"
                @update:pageSize="handlePageSizeChange"
              />
            </div>
          </template>

          <div v-if="mediaMounted" v-show="activeTab === 'media'">
            <MediaActivityPanel mode="user" />
          </div>

          <UserErrorRequestsTable
            v-if="activeTab === 'errors' && errorViewEnabled"
            :rows="errorRows"
            :total="errorTotal"
            :loading="errorLoading"
            :page="errorPage"
            :page-size="errorPageSize"
            :visible-column-keys="errVisibleColumnKeys"
            @sort="onErrorSort"
            @update:page="onErrorPage"
            @update:pageSize="onErrorPageSize"
            @ipGeoBatchFailed="handleIpGeoBatchFailed"
          />
        </div>
      </section>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useUserUiVersion } from '@/composables/useUserUiVersion'
import { useLocaleChange } from '@/composables/useLocaleChange'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { FeatureFlags, resolveFeatureFlag } from '@/utils/featureFlags'
import { keysAPI, usageAPI, userGroupsAPI } from '@/api'
import AppLayout from '@/components/layout/AppLayout.vue'
import Pagination from '@/components/common/Pagination.vue'
import Select, { type SelectOption } from '@/components/common/Select.vue'
import DateRangePicker from '@/components/common/DateRangePicker.vue'
import UserUsageStatsCards from '@/components/user/usage/UserUsageStatsCards.vue'
import UserUsageAnalyticsGrid from '@/components/user/usage/UserUsageAnalyticsGrid.vue'
import UserUsageActivityFeed from '@/components/user/usage/UserUsageActivityFeed.vue'
import UsageTable from '@/components/admin/usage/UsageTable.vue'
import Icon from '@/components/icons/Icon.vue'
import UserErrorRequestsTable from '@/components/user/UserErrorRequestsTable.vue'
import MediaActivityPanel from '@/components/usage/MediaActivityPanel.vue'
import { getPersistedPageSize } from '@/composables/usePersistedPageSize'
import { formatReasoningEffort } from '@/utils/format'
import { getBillingModeLabel, getDisplayBillingMode as resolveDisplayBillingMode } from '@/utils/billingMode'
import { resolveUsageRequestType, requestTypeToLegacyStream } from '@/utils/usageRequestType'
import type {
  ApiKey,
  EndpointStat,
  Group,
  GroupStat,
  ModelStat,
  TrendDataPoint,
  UsageLog,
  UsageQueryParams,
  UsageStatsResponse,
  UserErrorRequest,
} from '@/types'
import type { Column } from '@/components/common/types'
import { COMMON_ERROR_STATUS_CODES } from '@/utils/errorBadges'

const { t, locale } = useI18n()
const { isNextUi } = useUserUiVersion()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const appStore = useAppStore()
const showAdvancedFilters = ref(false)
const logViewMode = ref<'feed' | 'table'>(isNextUi.value ? 'feed' : 'table')
watch(isNextUi, (next) => {
  logViewMode.value = next ? 'feed' : 'table'
})

type DistributionMetric = 'tokens' | 'actual_cost'

const usageStats = ref<UsageStatsResponse | null>(null)
const usageLogs = ref<UsageLog[]>([])
const trendData = ref<TrendDataPoint[]>([])
const requestedModelStats = ref<ModelStat[]>([])
const groupStats = ref<GroupStat[]>([])
const inboundEndpointStats = ref<EndpointStat[]>([])

const loading = ref(false)
const chartsLoading = ref(false)
const endpointStatsLoading = ref(false)
const exporting = ref(false)
const errorRows = ref<UserErrorRequest[]>([])
const errorLoading = ref(false)
const errorPage = ref(1)
const errorPageSize = ref(20)
const errorSortBy = ref('created_at')
const errorSortOrder = ref<'asc' | 'desc'>('desc')
const errorTotal = ref(0)
const errorFilter = ref<{ model: string | null; category: string; api_key_id: number | null; status_code: number | null }>({
  model: '',
  category: '',
  api_key_id: null,
  status_code: null,
})

const errorKeyOptions = computed<SelectOption[]>(() => [
  { value: null, label: t('usage.errors.allKeys') },
  ...apiKeys.value.map((k) => ({ value: k.id, label: k.name })),
])

// 模型候选取自当前已加载错误中出现过的模型；creatable 允许输入任意片段做后端模糊。
const errorModelOptions = computed<SelectOption[]>(() => {
  const seen = new Set<string>()
  const opts: SelectOption[] = []
  for (const r of errorRows.value) {
    if (r.model && !seen.has(r.model)) {
      seen.add(r.model)
      opts.push({ value: r.model, label: r.model })
    }
  }
  return opts
})

const errorCategoryCodes = ['auth', 'rate_limit', 'quota', 'invalid_request', 'service_unavailable', 'upstream', 'internal', 'cyber']

const errorCategoryOptions = computed<SelectOption[]>(() => [
  { value: '', label: t('usage.errors.allCategories') },
  ...errorCategoryCodes.map((c) => ({ value: c, label: t('usage.errors.categories.' + c) })),
])

// 状态码候选用固定常用列表(与管理端 UsageFilters 共用常量),不受当前页数据限制:
// 后端 status_code 过滤对全量生效,若只列当前页出现过的码,用户就选不到仅在后续页的码。
const errorStatusOptions = computed<SelectOption[]>(() => [
  { value: null, label: t('usage.errors.allStatuses') },
  ...COMMON_ERROR_STATUS_CODES.map((c) => ({ value: c, label: String(c) })),
])

const applyErrorFilters = () => {
  errorPage.value = 1
  void loadErrors()
}

let filterRequest: AbortController | undefined
let logRequest: AbortController | undefined
let chartRequest: AbortController | undefined
let errorRequest: AbortController | undefined

function isCanceled(error: unknown) {
  const e = error as { name?: string; code?: string } | null
  return e?.name === 'AbortError' || e?.name === 'CanceledError' || e?.code === 'ERR_CANCELED'
}

function abortRequests() {
  for (const request of new Set([filterRequest, logRequest, chartRequest, errorRequest])) {
    request?.abort()
  }
}

const formatLocalDate = (date: Date): string =>
  `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`

const getLast24HoursRangeDates = () => {
  const end = new Date()
  const start = new Date(end.getTime() - 24 * 60 * 60 * 1000)
  return { start: formatLocalDate(start), end: formatLocalDate(end) }
}

const getGranularityForRange = (start: string, end: string): 'day' | 'hour' => {
  const startTime = new Date(`${start}T00:00:00`).getTime()
  const endTime = new Date(`${end}T00:00:00`).getTime()
  return Math.ceil((endTime - startTime) / (1000 * 60 * 60 * 24)) <= 1 ? 'hour' : 'day'
}

const defaultRange = getLast24HoursRangeDates()
const startDate = ref(defaultRange.start)
const endDate = ref(defaultRange.end)
const granularity = ref<'day' | 'hour'>(getGranularityForRange(startDate.value, endDate.value))

const modelDistributionMetric = ref<DistributionMetric>('actual_cost')

const activeAdvancedFilterCount = computed(() => {
  let count = 0
  if (filters.value.request_type) count++
  if (filters.value.native_compaction_v2 != null) count++
  if (filters.value.billing_type) count++
  if (filters.value.billing_mode) count++
  return count
})

const quickFilterByModel = (model: string) => {
  filters.value.model = filters.value.model === model ? undefined : model
  applyFilters()
}

const quickFilterByGroup = (groupId: number) => {
  filters.value.group_id = filters.value.group_id === groupId ? undefined : groupId
  applyFilters()
}
const activeTab = ref<'usage' | 'media' | 'errors'>('usage')
const mediaMounted = ref(false)
const switchToMedia = () => {
  activeTab.value = 'media'
  mediaMounted.value = true
}
const errorViewEnabled = computed(() => appStore.cachedPublicSettings?.allow_user_view_error_requests ?? false)

const filters = ref<UsageQueryParams>({
  start_date: startDate.value,
  end_date: endDate.value,
  request_type: undefined,
  native_compaction_v2: null,
  billing_type: null,
  billing_mode: null,
  wallet_scope: null,
})

const walletScopeOptions = computed(() => [
  { key: 'all', value: null as 'personal' | 'team' | null, label: isEn.value ? 'All Wallets' : '全部钱包' },
  { key: 'personal', value: 'personal' as const, label: isEn.value ? 'Personal' : '个人钱包' },
  { key: 'team', value: 'team' as const, label: isEn.value ? 'Team' : '团队钱包' },
])

const activeWalletScopeKey = computed(() => filters.value.wallet_scope || 'all')

const setWalletScope = (scope: 'personal' | 'team' | null) => {
  if ((filters.value.wallet_scope || null) === scope) return
  filters.value.wallet_scope = scope
  applyFilters()
}

const pagination = reactive({
  page: 1,
  page_size: getPersistedPageSize(),
  total: 0,
})
const sortState = reactive({
  sort_by: 'created_at',
  sort_order: 'desc' as 'asc' | 'desc',
})

const granularityOptions = computed<SelectOption[]>(() => [
  { value: 'day', label: t('admin.dashboard.day') },
  { value: 'hour', label: t('admin.dashboard.hour') },
])
const requestTypeOptions = computed<SelectOption[]>(() => [
  { value: null, label: t('admin.usage.allTypes') },
  { value: 'ws_v2', label: t('usage.ws') },
  { value: 'live', label: t('usage.live') },
  { value: 'stream', label: t('usage.stream') },
  { value: 'sync', label: t('usage.sync') },
])
const compactionOptions = computed<SelectOption[]>(() => [
  { value: null, label: t('usage.allCompactionTypes') },
  { value: true, label: t('usage.compactionOnly') },
])
// 订阅功能关闭后只剩余额计费，「计费类型」筛选（余额/订阅）失去意义，整块隐藏。
const subscriptionFeatureEnabled = computed(() => resolveFeatureFlag(appStore.cachedPublicSettings, FeatureFlags.subscription))
const billingTypeOptions = computed<SelectOption[]>(() => [
  { value: null, label: t('admin.usage.allBillingTypes') },
  { value: 0, label: t('admin.usage.billingTypeBalance') },
  { value: 1, label: t('admin.usage.billingTypeSubscription') },
])
const billingModeOptions = computed<SelectOption[]>(() => [
  { value: null, label: t('admin.usage.allBillingModes') },
  { value: 'token', label: t('admin.usage.billingModeToken') },
  { value: 'per_request', label: t('admin.usage.billingModePerRequest') },
  { value: 'image', label: t('admin.usage.billingModeImage') },
  { value: 'video', label: t('admin.usage.billingModeVideo') },
])

const apiKeys = ref<ApiKey[]>([])
const groups = ref<Group[]>([])
const modelOptionValues = ref<string[]>([])

const apiKeyOptions = computed<SelectOption[]>(() => [
  { value: null, label: t('usage.allApiKeys') },
  ...apiKeys.value.map((key) => ({ value: key.id, label: key.name })),
])
const groupOptions = computed<SelectOption[]>(() => [
  { value: null, label: t('admin.usage.allGroups') },
  ...groups.value.map((group) => ({ value: group.id, label: group.name })),
])
const modelOptions = computed<SelectOption[]>(() => [
  { value: null, label: t('admin.usage.allModels') },
  ...modelOptionValues.value.map((model) => ({ value: model, label: model })),
])

const normalizedFilters = computed<UsageQueryParams>(() => {
  const requestType = filters.value.request_type
  const legacyStream = requestType ? requestTypeToLegacyStream(requestType) : filters.value.stream
  const next: UsageQueryParams = {
    ...filters.value,
    start_date: startDate.value,
    end_date: endDate.value,
    stream: legacyStream === null ? undefined : legacyStream,
  }
  if (!next.wallet_scope) {
    delete next.wallet_scope
  }
  return next
})

const buildUsageListParams = (page: number, pageSize: number): UsageQueryParams => ({
  page,
  page_size: pageSize,
  ...normalizedFilters.value,
  sort_by: sortState.sort_by,
  sort_order: sortState.sort_order,
})

// Pagination and granularity changes can replace one read without canceling
// other panels that still belong to the same filter selection.
const loadLogs = async (controller = new AbortController(), silent = false) => {
  if (logRequest !== filterRequest) logRequest?.abort()
  logRequest = controller
  const { signal } = controller
  if (!silent) loading.value = true
  try {
    const res = await usageAPI.query(buildUsageListParams(pagination.page, pagination.page_size), { signal })
    if (signal.aborted || logRequest !== controller) return
    usageLogs.value = res.items
    pagination.total = res.total
  } catch (error) {
    if (!silent && !signal.aborted && logRequest === controller && !isCanceled(error)) {
      appStore.showError(t('usage.failedToLoad'))
    }
  } finally {
    if (logRequest === controller && !signal.aborted) loading.value = false
  }
}

const loadStats = async (signal: AbortSignal) => {
  usageStats.value = null
  endpointStatsLoading.value = true
  try {
    const stats = await usageAPI.getStats(normalizedFilters.value, undefined, { signal })
    if (signal.aborted) return
    usageStats.value = stats
    inboundEndpointStats.value = stats.endpoints || []
  } catch (error) {
    if (signal.aborted || isCanceled(error)) return
    console.error('Failed to load usage stats:', error)
    inboundEndpointStats.value = []
  } finally {
    if (!signal.aborted) endpointStatsLoading.value = false
  }
}

const loadChartData = async (controller = new AbortController()) => {
  if (chartRequest !== filterRequest) chartRequest?.abort()
  chartRequest = controller
  const { signal } = controller
  chartsLoading.value = true
  try {
    const snapshot = await usageAPI.getDashboardSnapshotV2({
      ...normalizedFilters.value,
      granularity: granularity.value,
      include_trend: true,
      include_model_stats: true,
      include_group_stats: true,
    }, { signal })
    if (signal.aborted || chartRequest !== controller) return
    trendData.value = snapshot.trend || []
    groupStats.value = snapshot.groups || []
    requestedModelStats.value = snapshot.models || []
    refreshModelOptions(requestedModelStats.value)
  } catch (error) {
    if (signal.aborted || chartRequest !== controller || isCanceled(error)) return
    console.error('Failed to load chart data:', error)
    trendData.value = []
    groupStats.value = []
    requestedModelStats.value = []
  } finally {
    if (chartRequest === controller && !signal.aborted) chartsLoading.value = false
  }
}

const refreshModelOptions = (models: ModelStat[]) => {
  const current = filters.value.model
  const set = new Set(modelOptionValues.value)
  models.forEach((item) => {
    if (item.model) set.add(item.model)
  })
  if (current) set.add(current)
  modelOptionValues.value = Array.from(set).sort()
}

const loadFilteredData = () => {
  abortRequests()
  filterRequest = new AbortController()
  void loadLogs(filterRequest)
  void loadStats(filterRequest.signal)
  void loadChartData(filterRequest)
}

const applyFilters = () => {
  pagination.page = 1
  loadFilteredData()
  resetErrorRows()
}

const refreshData = () => {
  loadFilteredData()
  if (activeTab.value === 'errors') void loadErrors(filterRequest)
}

const resetFilters = () => {
  const range = getLast24HoursRangeDates()
  startDate.value = range.start
  endDate.value = range.end
  filters.value = {
    start_date: range.start,
    end_date: range.end,
    request_type: undefined,
    native_compaction_v2: null,
    billing_type: null,
    billing_mode: null,
    wallet_scope: null,
  }
  granularity.value = getGranularityForRange(range.start, range.end)
  if (activeTab.value === 'errors') {
    errorFilter.value = { model: '', category: '', api_key_id: null, status_code: null }
  }
  applyFilters()
}

const onDateRangeChange = (range: { startDate: string; endDate: string; preset: string | null }) => {
  startDate.value = range.startDate
  endDate.value = range.endDate
  filters.value.start_date = range.startDate
  filters.value.end_date = range.endDate
  granularity.value = getGranularityForRange(range.startDate, range.endDate)
  applyFilters()
}

const handlePageChange = (page: number) => {
  pagination.page = page
  void loadLogs()
}

const handlePageSizeChange = (pageSize: number) => {
  pagination.page_size = pageSize
  pagination.page = 1
  void loadLogs()
}

const handleSort = (key: string, order: 'asc' | 'desc') => {
  sortState.sort_by = key
  sortState.sort_order = order
  pagination.page = 1
  void loadLogs()
}

const handleIpGeoBatchFailed = () => {
  appStore.showError(t('usage.ipGeo.batchFailed'))
}

const getRequestTypeExportText = (log: UsageLog): string => {
  const requestType = resolveUsageRequestType(log)
  if (requestType === 'cyber') return 'Cyber'
  if (requestType === 'live') return 'Live'
  if (requestType === 'ws_v2') return 'WS'
  if (requestType === 'stream') return 'Stream'
  if (requestType === 'sync') return 'Sync'
  return 'Unknown'
}

const getDisplayBillingMode = (
  row: Pick<UsageLog, 'billing_mode' | 'image_count'> | null | undefined
): string | null | undefined => resolveDisplayBillingMode(row)

const escapeCSVValue = (value: unknown): string => {
  if (value == null) return ''
  const str = String(value)
  const escaped = str.replace(/"/g, '""')
  if (str === '-') return str
  if (/^[=+\-@\t\r]/.test(str)) return `"\'${escaped}"`
  if (/[,"\n\r]/.test(str)) return `"${escaped}"`
  return str
}

const EXPORT_PAGE_SIZE = 1000
const EXPORT_RATE_LIMIT_MAX_RETRIES = 3
const EXPORT_RATE_LIMIT_MAX_WAIT_SECONDS = 60

// 导出逐页请求计入按用户的重查询限流；429 时按 Retry-After 等待后重试同一页。
const queryExportPage = async (params: UsageQueryParams) => {
  for (let attempt = 0; ; attempt++) {
    try {
      return await usageAPI.query(params)
    } catch (error: any) {
      if (error?.status !== 429 || attempt >= EXPORT_RATE_LIMIT_MAX_RETRIES) throw error
      const waitSeconds = Math.min(
        Math.max(error.retry_after_seconds ?? EXPORT_RATE_LIMIT_MAX_WAIT_SECONDS, 1),
        EXPORT_RATE_LIMIT_MAX_WAIT_SECONDS
      )
      appStore.showInfo(t('usage.exportRateLimited', { seconds: waitSeconds }))
      await new Promise((resolve) => setTimeout(resolve, waitSeconds * 1000))
    }
  }
}

const exportToCSV = async () => {
  if (pagination.total === 0) {
    appStore.showWarning(t('usage.noDataToExport'))
    return
  }
  exporting.value = true
  appStore.showInfo(t('usage.preparingExport'))
  try {
    const allLogs: UsageLog[] = []
    const exportParams = buildUsageListParams(1, EXPORT_PAGE_SIZE)
    const totalPages = Math.ceil(pagination.total / EXPORT_PAGE_SIZE)
    for (let page = 1; page <= totalPages; page++) {
      const response = await queryExportPage({ ...exportParams, page })
      allLogs.push(...response.items)
    }
    if (allLogs.length === 0) {
      appStore.showWarning(t('usage.noDataToExport'))
      return
    }
    const headers = [
      'Time',
      'Currency',
      'API Key Name',
      'Model',
      'Reasoning Effort',
      'Inbound Endpoint',
      'IP Address',
      'Type',
      'Billing Mode',
      'Input Tokens',
      'Output Tokens',
      'Cache Read Tokens',
      'Cache Creation Tokens',
      'Rate Multiplier',
      'Billed Cost',
      'Original Cost',
      'First Token (ms)',
      'Duration (ms)',
    ]
    const rows = allLogs.map((log) => [
      log.created_at,
      log.currency || 'USD',
      log.api_key?.name || '',
      log.model,
      formatReasoningEffort(log.reasoning_effort),
      log.inbound_endpoint || '',
      log.ip_address || '',
      getRequestTypeExportText(log),
      getBillingModeLabel(getDisplayBillingMode(log), t),
      log.input_tokens,
      log.output_tokens,
      log.cache_read_tokens,
      log.cache_creation_tokens,
      log.rate_multiplier,
      log.actual_cost.toFixed(8),
      log.total_cost.toFixed(8),
      log.first_token_ms ?? '',
      log.duration_ms ?? '',
    ].map(escapeCSVValue))
    const csvContent = [
      headers.map(escapeCSVValue).join(','),
      ...rows.map((row) => row.join(',')),
    ].join('\n')
    const blob = new Blob(['\uFEFF' + csvContent], { type: 'text/csv;charset=utf-8;' })
    const url = window.URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = `usage_${exportParams.start_date}_to_${exportParams.end_date}.csv`
    link.click()
    window.URL.revokeObjectURL(url)
    appStore.showSuccess(t('usage.exportSuccess'))
  } catch (error) {
    console.error('CSV Export failed:', error)
    appStore.showError(t('usage.exportFailed'))
  } finally {
    exporting.value = false
  }
}

const ALWAYS_VISIBLE = ['created_at']
const DEFAULT_HIDDEN_COLUMNS = ['user_agent']
const HIDDEN_COLUMNS_KEY = 'user-usage-hidden-columns'

const allColumns = computed<Column[]>(() => [
  { key: 'api_key', label: t('usage.apiKeyFilter'), sortable: false },
  { key: 'model', label: t('usage.model'), sortable: true },
  { key: 'reasoning_effort', label: t('usage.reasoningEffort'), sortable: false },
  { key: 'endpoint', label: t('usage.endpoint'), sortable: false },
  { key: 'ip_address', label: 'IP', sortable: false },
  { key: 'group', label: t('admin.usage.group'), sortable: false },
  { key: 'stream', label: t('usage.type'), sortable: false },
  { key: 'billing_mode', label: t('admin.usage.billingMode'), sortable: false },
  { key: 'tokens', label: t('usage.tokens'), sortable: false },
  { key: 'cost', label: t('usage.cost'), sortable: false },
  { key: 'latency', label: t('usage.latency'), sortable: false },
  { key: 'created_at', label: t('usage.time'), sortable: true },
  { key: 'user_agent', label: t('usage.userAgent'), sortable: false },
])

const hiddenColumns = reactive<Set<string>>(new Set())
const toggleableColumns = computed(() => allColumns.value.filter((col) => !ALWAYS_VISIBLE.includes(col.key)))
const visibleColumns = computed(() =>
  allColumns.value.filter((col) => ALWAYS_VISIBLE.includes(col.key) || !hiddenColumns.has(col.key))
)
const isColumnVisible = (key: string) => !hiddenColumns.has(key)
const toggleColumn = (key: string) => {
  if (hiddenColumns.has(key)) hiddenColumns.delete(key)
  else hiddenColumns.add(key)
  localStorage.setItem(HIDDEN_COLUMNS_KEY, JSON.stringify([...hiddenColumns]))
}
const loadSavedColumns = () => {
  try {
    const saved = localStorage.getItem(HIDDEN_COLUMNS_KEY)
    const values = saved ? JSON.parse(saved) as string[] : DEFAULT_HIDDEN_COLUMNS
    values.forEach((key) => hiddenColumns.add(key))
  } catch {
    DEFAULT_HIDDEN_COLUMNS.forEach((key) => hiddenColumns.add(key))
  }
}

// 错误请求 tab 独立列设置(机制同用量列设置,存储互不影响)
const ERR_ALWAYS_VISIBLE = ['status', 'created_at']
const ERR_DEFAULT_HIDDEN_COLUMNS = ['user_agent']
const ERR_HIDDEN_COLUMNS_KEY = 'user-usage-error-hidden-columns'

// key 须与 UserErrorRequestsTable 的 allColumns 一致
const errAllColumns = computed<Column[]>(() => [
  { key: 'key_name', label: t('usage.errors.keyName') },
  { key: 'model', label: t('usage.errors.model') },
  { key: 'endpoint', label: t('usage.errors.endpoint') },
  { key: 'client_ip', label: 'IP' },
  { key: 'group', label: t('admin.usage.group') },
  { key: 'type', label: t('usage.type') },
  { key: 'platform', label: t('usage.errors.platform') },
  { key: 'category', label: t('usage.errors.category') },
  { key: 'status', label: t('usage.errors.status') },
  { key: 'message', label: t('usage.errors.message') },
  { key: 'created_at', label: t('usage.errors.time') },
  { key: 'user_agent', label: t('usage.userAgent') },
])

const errHiddenColumns = reactive<Set<string>>(new Set())
const errToggleableColumns = computed(() =>
  errAllColumns.value.filter((col) => !ERR_ALWAYS_VISIBLE.includes(col.key))
)
const errVisibleColumnKeys = computed(() =>
  errAllColumns.value
    .filter((col) => ERR_ALWAYS_VISIBLE.includes(col.key) || !errHiddenColumns.has(col.key))
    .map((col) => col.key)
)
const isErrColumnVisible = (key: string) => !errHiddenColumns.has(key)
const toggleErrColumn = (key: string) => {
  if (errHiddenColumns.has(key)) errHiddenColumns.delete(key)
  else errHiddenColumns.add(key)
  localStorage.setItem(ERR_HIDDEN_COLUMNS_KEY, JSON.stringify([...errHiddenColumns]))
}
const loadSavedErrColumns = () => {
  try {
    const saved = localStorage.getItem(ERR_HIDDEN_COLUMNS_KEY)
    const values = saved ? (JSON.parse(saved) as string[]) : ERR_DEFAULT_HIDDEN_COLUMNS
    values.forEach((key) => errHiddenColumns.add(key))
  } catch {
    ERR_DEFAULT_HIDDEN_COLUMNS.forEach((key) => errHiddenColumns.add(key))
  }
}

// 列设置下拉按当前 tab 分发
const currentToggleableColumns = computed(() =>
  activeTab.value === 'errors' ? errToggleableColumns.value : toggleableColumns.value
)
const isCurrentColumnVisible = (key: string) =>
  activeTab.value === 'errors' ? isErrColumnVisible(key) : isColumnVisible(key)
const toggleCurrentColumn = (key: string) => {
  if (activeTab.value === 'errors') toggleErrColumn(key)
  else toggleColumn(key)
}

const showColumnDropdown = ref(false)
const columnDropdownRef = ref<HTMLElement | null>(null)
const handleColumnClickOutside = (event: MouseEvent) => {
  if (columnDropdownRef.value && !columnDropdownRef.value.contains(event.target as HTMLElement)) {
    showColumnDropdown.value = false
  }
}

const loadApiKeys = async () => {
  const firstPage = await keysAPI.list(1, 100)
  const keys = [...firstPage.items]
  for (let page = 2; page <= firstPage.pages && keys.length > 0; page++) {
    const response = await keysAPI.list(page, 100)
    if (response.items.length === 0) break
    keys.push(...response.items)
  }
  return keys
}

const loadFilterOptions = async () => {
  try {
    const [keys, availableGroups] = await Promise.all([
      loadApiKeys(),
      userGroupsAPI.getAvailable(),
    ])
    apiKeys.value = keys
    groups.value = availableGroups
  } catch (error) {
    console.error('Failed to load usage filter options:', error)
  }
}

const resetErrorRows = () => {
  errorPage.value = 1
  if (activeTab.value === 'errors') {
    void loadErrors(filterRequest)
  } else {
    errorRequest = undefined
    errorLoading.value = false
    errorRows.value = []
    errorTotal.value = 0
  }
}

const loadErrors = async (controller = new AbortController()) => {
  if (errorRequest !== filterRequest) errorRequest?.abort()
  errorRequest = controller
  const { signal } = controller
  errorLoading.value = true
  try {
    const resp = await usageAPI.listMyErrorRequests({
      page: errorPage.value,
      page_size: errorPageSize.value,
      start_date: startDate.value,
      end_date: endDate.value,
      model: (errorFilter.value.model ?? '').trim() || undefined,
      category: errorFilter.value.category || undefined,
      api_key_id: errorFilter.value.api_key_id ?? undefined,
      status_code: errorFilter.value.status_code ?? undefined,
      sort_by: errorSortBy.value,
      sort_order: errorSortOrder.value,
    }, { signal })
    if (signal.aborted || errorRequest !== controller) return
    errorRows.value = resp.items
    errorTotal.value = resp.total
  } catch (error) {
    if (signal.aborted || errorRequest !== controller || isCanceled(error)) return
    errorRows.value = []
    errorTotal.value = 0
    console.error('[UsageView] loadErrors failed:', error)
    appStore.showError(t('usage.errors.failedToLoad'))
  } finally {
    if (!signal.aborted && errorRequest === controller) errorLoading.value = false
  }
}

const onErrorSort = (sortBy: string, sortOrder: 'asc' | 'desc') => {
  errorSortBy.value = sortBy
  errorSortOrder.value = sortOrder
  errorPage.value = 1
  void loadErrors()
}

const onErrorPage = (page: number) => {
  errorPage.value = page
  void loadErrors()
}

const onErrorPageSize = (pageSize: number) => {
  errorPageSize.value = pageSize
  errorPage.value = 1
  void loadErrors()
}

const switchToErrors = () => {
  activeTab.value = 'errors'
  if (errorRows.value.length === 0) void loadErrors()
}

onMounted(() => {
  loadSavedColumns()
  loadSavedErrColumns()
  document.addEventListener('click', handleColumnClickOutside)
  void loadFilterOptions()
  refreshData()
})

onUnmounted(() => {
  abortRequests()
  document.removeEventListener('click', handleColumnClickOutside)
})

useLocaleChange(() => {
  void loadFilterOptions()
  void loadLogs(new AbortController(), true)
})
</script>
