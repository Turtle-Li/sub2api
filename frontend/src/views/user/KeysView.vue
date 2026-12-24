<template>
  <AppLayout>
    <div class="space-y-5">
      <!-- Style A Header + Actions (03-keys.png) -->
      <div class="flex flex-wrap items-end justify-between gap-4">
        <div class="min-w-0">
          <h1 class="text-2xl font-bold tracking-tight text-gray-900 dark:text-white">{{ t('keys.title') }}</h1>
          <p class="mt-1 text-sm text-gray-500 dark:text-zinc-400">{{ t('keys.description') }}</p>
        </div>
        <div class="flex shrink-0 flex-wrap items-center gap-2.5">
          <router-link
            to="/settings/cli"
            class="inline-flex items-center gap-1.5 rounded-full border border-gray-200 bg-white px-4 py-2 text-xs font-medium text-gray-700 transition-colors hover:border-gray-300 hover:text-gray-900 dark:border-white/12 dark:bg-white/[0.04] dark:text-zinc-200 dark:hover:border-white/25 dark:hover:text-white"
          >
            {{ t('cli.headerNavLabel') }}
          </router-link>
          <button @click="showCreateModal = true" class="btn btn-primary rounded-full px-4 py-2 text-xs" data-tour="keys-create-btn">
            <Icon name="plus" size="sm" class="mr-1.5" />
            {{ t('keys.createKey') }}
          </button>
        </div>
      </div>

      <!-- Unified Endpoint Strip (03-keys.png) -->
      <div class="relative overflow-hidden rounded-2xl border border-violet-400/20 bg-gradient-to-r from-violet-50/90 via-white to-sky-50/60 px-5 py-3.5 dark:border-violet-400/25 dark:from-[#24203c] dark:via-[#1b202e] dark:to-[#182436]">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="flex min-w-0 flex-wrap items-center gap-3">
            <span class="shrink-0 rounded-md border border-violet-400/30 bg-violet-500/15 px-2.5 py-1 text-[11px] font-semibold text-violet-700 dark:text-violet-300">
              Base URL
            </span>
            <code class="truncate font-mono text-xs font-medium text-gray-900 dark:text-zinc-100">
              {{ primaryEndpointUrl }}
            </code>
            <span class="hidden text-xs text-gray-500 dark:text-zinc-400 xl:inline">
              OpenAI Chat / Responses · Anthropic Messages · Gemini
            </span>
          </div>
          <div class="flex shrink-0 items-center gap-2">
            <button
              type="button"
              class="rounded-full border border-gray-200 bg-white px-3 py-1.5 text-xs font-medium text-gray-700 transition-colors hover:border-gray-300 hover:text-gray-900 dark:border-white/12 dark:bg-white/[0.05] dark:text-zinc-200 dark:hover:border-white/25 dark:hover:text-white"
              @click="copyPrimaryEndpoint"
            >
              {{ copiedPrimaryEndpoint ? t('keys.copied') : t('keys.copyToClipboard') }}
            </button>
            <router-link
              to="/settings/cli"
              class="rounded-full bg-violet-600 px-3.5 py-1.5 text-xs font-semibold text-white transition-colors hover:bg-violet-500"
            >
              CLI →
            </router-link>
          </div>
        </div>
        <div v-if="(publicSettings?.custom_endpoints?.length ?? 0) > 0" class="mt-2.5 border-t border-gray-200/70 pt-2.5 dark:border-white/[0.08]">
          <EndpointPopover
            :api-base-url="publicSettings?.api_base_url || ''"
            :custom-endpoints="publicSettings?.custom_endpoints || []"
          />
        </div>
      </div>

      <!-- 4-Card Summary KPI Row (03-keys.png) -->
      <div class="grid grid-cols-2 gap-4 lg:grid-cols-4">
        <div class="us-stat-tile p-4 sm:p-5">
          <p class="text-xs font-medium text-gray-500 dark:text-zinc-400">{{ t('keys.title') }}</p>
          <p class="mt-2.5 font-mono text-2xl font-bold tabular-nums text-gray-900 dark:text-white">
            {{ keysSummary.total }}
          </p>
          <p class="mt-1.5 text-xs text-gray-500 dark:text-zinc-400">
            {{ keysSummary.active }} {{ t('common.active') }} · {{ keysSummary.inactive }} {{ t('common.disabled') }}
            <span v-if="keysSummary.teamCount > 0" class="ml-1 text-violet-600 dark:text-violet-300">
              · {{ isEn ? `Team ${keysSummary.teamCount}` : `团队 ${keysSummary.teamCount}` }}
            </span>
          </p>
        </div>

        <div class="us-stat-tile p-4 sm:p-5">
          <p class="text-xs font-medium text-gray-500 dark:text-zinc-400">{{ t('keys.today') }}</p>
          <p class="mt-2.5 font-mono text-2xl font-bold tabular-nums text-gray-900 dark:text-white">
            ${{ keysSummary.todayCost.toFixed(2) }}
          </p>
          <p class="mt-1.5 text-xs text-gray-500 dark:text-zinc-400">
            {{ t('keys.total') }} ${{ keysSummary.totalCost.toFixed(2) }}
          </p>
        </div>

        <div class="us-stat-tile p-4 sm:p-5">
          <p class="text-xs font-medium text-gray-500 dark:text-zinc-400">{{ t('keys.group') }}</p>
          <p class="mt-2.5 font-mono text-2xl font-bold tabular-nums text-gray-900 dark:text-white">
            {{ keysSummary.groupCount }}
          </p>
          <p class="mt-1.5 truncate text-xs text-gray-500 dark:text-zinc-400">
            {{ keysSummary.groupPreview || '—' }}
          </p>
        </div>

        <div class="us-stat-tile p-4 sm:p-5">
          <div class="flex items-center justify-between gap-2">
            <p class="text-xs font-medium text-gray-500 dark:text-zinc-400">{{ t('keys.quota') }}</p>
            <span class="rounded-full border border-emerald-500/25 bg-emerald-500/12 px-2 py-0.5 text-[10px] font-medium text-emerald-600 dark:text-emerald-300">
              {{ keysSummary.quotaProtectedCount > 0 ? 'Active' : 'Ready' }}
            </span>
          </div>
          <p class="mt-2.5 text-lg font-bold text-gray-900 dark:text-white">
            {{ keysSummary.quotaProtectedCount }} / {{ keysSummary.total }}
          </p>
          <p class="mt-1.5 truncate text-xs text-gray-500 dark:text-zinc-400">
            {{ t('keys.ipRestrictionEnabled') }}: {{ keysSummary.ipProtectedCount }}
          </p>
        </div>
      </div>

      <TablePageLayout>
      <template #filters>
        <div class="us-stat-tile flex flex-col gap-3 p-3.5 sm:px-4">
          <div class="flex flex-wrap items-center justify-between gap-3">
            <div class="flex flex-wrap items-center gap-2.5">
              <SearchInput
                v-model="filterSearch"
                :placeholder="t('keys.searchPlaceholder')"
                class="w-full sm:w-64"
                @search="onFilterChange"
              />
              <Select
                :model-value="filterGroupId"
                class="w-40"
                :options="groupFilterOptions"
                @update:model-value="onGroupFilterChange"
              />
              <Select
                :model-value="filterStatus"
                class="w-36"
                :options="statusFilterOptions"
                @update:model-value="onStatusFilterChange"
              />
              <div
                class="inline-flex items-center rounded-full border border-gray-200 bg-white p-0.5 text-xs dark:border-white/10 dark:bg-white/[0.04]"
                role="group"
                :aria-label="isEn ? 'Wallet scope filter' : '钱包归属筛选'"
              >
                <button
                  v-for="opt in walletScopeFilterOptions"
                  :key="opt.value"
                  type="button"
                  :data-testid="`keys-wallet-filter-${opt.value}`"
                  class="rounded-full px-2.5 py-1 font-medium transition-colors"
                  :class="
                    filterWalletScope === opt.value
                      ? 'bg-gray-900 text-white dark:bg-white dark:text-zinc-950'
                      : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'
                  "
                  @click="filterWalletScope = opt.value"
                >
                  {{ opt.label }}
                </button>
              </div>
            </div>

            <div class="flex items-center gap-2">
              <span class="hidden font-mono text-xs text-gray-400 dark:text-zinc-500 sm:inline">
                {{ pagination.total }} keys
              </span>
              <button
                @click="loadApiKeys"
                :disabled="loading"
                class="btn btn-secondary btn-sm rounded-full"
                :title="t('common.refresh')"
              >
                <Icon name="refresh" size="sm" :class="loading ? 'animate-spin' : ''" />
              </button>
              <div class="relative" ref="columnDropdownRef">
                <button
                  @click="showColumnDropdown = !showColumnDropdown"
                  class="btn btn-secondary btn-sm rounded-full px-3"
                  :title="t('keys.columnSettings')"
                >
                  <svg class="h-3.5 w-3.5 md:mr-1.5" fill="none" stroke="currentColor" viewBox="0 0 24 24" stroke-width="1.5">
                    <path stroke-linecap="round" stroke-linejoin="round" d="M9 4.5v15m6-15v15m-10.875 0h15.75c.621 0 1.125-.504 1.125-1.125V5.625c0-.621-.504-1.125-1.125-1.125H4.125C3.504 4.5 3 5.004 3 5.625v12.75c0 .621.504 1.125 1.125 1.125z" />
                  </svg>
                  <span class="hidden md:inline">{{ t('keys.columnSettings') }}</span>
                </button>
                <div
                  v-if="showColumnDropdown"
                  class="dropdown right-0 top-full z-50 mt-1 max-h-80 w-48 overflow-y-auto py-1"
                >
                  <button
                    v-for="col in toggleableColumns"
                    :key="col.key"
                    @click="toggleColumn(col.key)"
                    class="dropdown-item w-full justify-between text-left"
                  >
                    <span>{{ col.label }}</span>
                    <Icon
                      v-if="isColumnVisible(col.key)"
                      name="check"
                      size="sm"
                      class="text-violet-400"
                      :stroke-width="2"
                    />
                  </button>
                </div>
              </div>
            </div>
          </div>

          <div v-if="selectedIds.length" class="flex flex-wrap items-center gap-3 border-t border-gray-100 pt-2.5 text-sm dark:border-white/[0.07]">
            <span class="text-gray-600 dark:text-gray-300">
              {{ t('keys.bulkEdit.selectedCount', { count: selectedIds.length }) }}
            </span>
            <button
              class="btn btn-primary btn-sm"
              :disabled="loading"
              data-test="bulk-edit-keys"
              @click="showBulkEditModal = true"
            >
              {{ t('keys.bulkEdit.title') }}
            </button>
            <button class="btn btn-secondary btn-sm" @click="selectedIds = []">
              {{ t('keys.bulkEdit.clearSelection') }}
            </button>
          </div>
        </div>
      </template>

      <template #table>
        <DataTable
          :columns="columns"
          :data="displayedApiKeys"
          :loading="loading"
          selectable
          row-key="id"
          :selected-keys="selectedIds"
          :selection-label="(key: ApiKey) => t('keys.bulkEdit.selectKey', { name: key.name })"
          @update:selected-keys="handleSelectionChange"
          :server-side-sort="true"
          default-sort-key="created_at"
          default-sort-order="desc"
          @sort="handleSort"
        >
          <template #cell-id="{ value }">
            <span class="font-mono text-xs text-gray-500 dark:text-gray-400">#{{ value }}</span>
          </template>

          <template #cell-key="{ value, row }">
            <div class="flex items-center gap-2">
              <code class="code text-xs">
                {{ maskApiKey(value) }}
              </code>
              <button
                @click="copyToClipboard(value, row.id)"
                class="rounded-lg p-1 transition-colors hover:bg-gray-100 dark:hover:bg-dark-700"
                :class="
                  copiedKeyId === row.id
                    ? 'text-green-500'
                    : 'text-gray-400 hover:text-gray-600 dark:hover:text-gray-300'
                "
                :title="copiedKeyId === row.id ? t('keys.copied') : t('keys.copyToClipboard')"
              >
                <Icon
                  v-if="copiedKeyId === row.id"
                  name="check"
                  size="sm"
                  :stroke-width="2"
                />
                <Icon v-else name="clipboard" size="sm" />
              </button>
            </div>
          </template>

          <template #cell-name="{ value, row }">
            <div
              class="grid w-full min-w-[280px] max-w-[420px] grid-cols-[minmax(0,1fr)_auto] items-center gap-2.5"
              :class="highlightedKeyId === row.id ? 'rounded-md bg-violet-500/15 px-2 py-0.5 ring-1 ring-violet-400/40' : ''"
            >
              <div class="flex min-w-0 items-center gap-1.5">
                <span class="truncate font-medium text-gray-900 dark:text-white" :title="value">{{ value }}</span>
                <span
                  v-if="highlightedKeyId === row.id"
                  class="shrink-0 rounded bg-violet-500 px-1.5 py-0.5 text-[10px] font-semibold text-white"
                >
                  Playground
                </span>
                <Icon
                  v-if="row.ip_whitelist?.length > 0 || row.ip_blacklist?.length > 0"
                  name="shield"
                  size="sm"
                  class="shrink-0 text-blue-500"
                  :title="t('keys.ipRestrictionEnabled')"
                />
              </div>
              <div class="wallet-switch-cell flex shrink-0 items-center">
                <template v-if="canSwitchTeamWallet">
                  <div
                    role="group"
                    :aria-label="isEn ? 'Billing wallet' : '计费钱包'"
                    :data-testid="`key-wallet-switch-btn-${row.id}`"
                    class="inline-flex items-center rounded-lg border border-gray-200/90 bg-gray-100/80 p-0.5 text-[11px] font-medium dark:border-white/10 dark:bg-white/[0.04]"
                    :class="isSwitchingWalletKey(row.id) ? 'opacity-60' : ''"
                  >
                    <button
                      type="button"
                      :data-testid="`key-wallet-personal-btn-${row.id}`"
                      :aria-pressed="!isTeamWalletMode(resolveKeyWalletMode(row))"
                      :disabled="isSwitchingWalletKey(row.id)"
                      :title="isEn ? 'Personal wallet (personal concurrency only)' : '个人钱包（仅扣个人余额与个人并发）'"
                      class="rounded-md px-2 py-0.5 leading-4 transition-all disabled:cursor-not-allowed"
                      :class="
                        !isTeamWalletMode(resolveKeyWalletMode(row))
                          ? 'bg-white text-gray-900 shadow-xs dark:bg-dark-700 dark:text-white'
                          : 'text-gray-500 hover:text-gray-800 dark:text-zinc-400 dark:hover:text-zinc-200'
                      "
                      @click.stop="handleRowPersonalClick(row)"
                    >
                      {{ isEn ? 'Personal' : '个人' }}
                    </button>
                    <button
                      type="button"
                      :data-testid="`key-wallet-team-btn-${row.id}`"
                      :aria-pressed="isTeamWalletMode(resolveKeyWalletMode(row))"
                      :aria-expanded="walletPopoverKeyId === row.id ? 'true' : 'false'"
                      :aria-haspopup="isTeamWalletMode(resolveKeyWalletMode(row)) ? 'dialog' : undefined"
                      :disabled="isSwitchingWalletKey(row.id) || (!isTeamWalletMode(resolveKeyWalletMode(row)) && !canUseTeamWalletForKeys)"
                      :title="getTeamWalletButtonTitle(row)"
                      class="relative rounded-md px-2 py-0.5 leading-4 transition-all disabled:cursor-not-allowed disabled:opacity-45"
                      :class="
                        isTeamWalletMode(resolveKeyWalletMode(row))
                          ? (getTeamGroupIneligibleReason(row)
                              ? 'bg-amber-500 text-white shadow-xs hover:bg-amber-600 dark:bg-amber-500 dark:hover:bg-amber-400'
                              : 'bg-violet-600 text-white shadow-xs dark:bg-violet-500')
                          : (getTeamGroupIneligibleReason(row)
                              ? 'text-gray-400 hover:text-amber-600 dark:text-zinc-500 dark:hover:text-amber-400'
                              : 'text-gray-500 hover:text-gray-800 dark:text-zinc-400 dark:hover:text-zinc-200')
                      "
                      @click.stop="handleRowTeamClick(row, $event)"
                    >
                      <span>{{ isEn ? 'Team' : '团队' }}</span>
                      <span
                        v-if="isTeamWalletMode(resolveKeyWalletMode(row)) && getTeamGroupIneligibleReason(row)"
                        :data-testid="`key-wallet-ineligible-indicator-${row.id}`"
                        class="pointer-events-none absolute right-0.5 top-0.5 h-1.5 w-1.5 rounded-full bg-red-600 ring-1 ring-white dark:bg-red-500 dark:ring-amber-950"
                        aria-hidden="true"
                      />
                      <span
                        v-else-if="resolveKeyWalletMode(row) === 'team_then_personal'"
                        :data-testid="`key-wallet-fallback-indicator-${row.id}`"
                        class="pointer-events-none absolute right-0.5 top-0.5 h-1.5 w-1.5 rounded-full bg-indigo-200/95 ring-1 ring-violet-600/80 dark:bg-violet-200/95 dark:ring-violet-500/80"
                        aria-hidden="true"
                      />
                    </button>
                  </div>
                </template>
                <WalletScopeBadge
                  v-else
                  :scope="row.wallet_scope"
                  :billing-mode="row.wallet_billing_mode"
                  :team-id="row.team_id"
                  :team-name="row.team_name"
                  size="xs"
                />
              </div>
            </div>
          </template>

          <template #cell-group="{ row }">
            <div class="group/dropdown relative">
              <button
                :ref="(el) => setGroupButtonRef(row.id, el)"
                @click="openGroupSelector(row)"
                class="-mx-2 -my-1 flex cursor-pointer items-center gap-2 rounded-lg px-2 py-1 transition-all duration-200 hover:bg-gray-100 dark:hover:bg-dark-700"
                :title="t('keys.clickToChangeGroup')"
              >
                <GroupBadge
                  v-if="row.group"
                  :name="row.group.name"
                  :platform="row.group.platform"
                  :is-bundle="Boolean(row.group.is_bundle)"
                  :bundle-capabilities="row.group.bundle_capabilities"
                  :subscription-type="row.group.subscription_type"
                  :rate-multiplier="row.group.rate_multiplier"
                  :user-rate-multiplier="userGroupRates[row.group.id]"
                  :peak-rate-enabled="row.group.peak_rate_enabled"
                  :peak-start="row.group.peak_start"
                  :peak-end="row.group.peak_end"
                  :peak-rate-multiplier="row.group.peak_rate_multiplier"
                />
                <span v-else class="text-sm text-gray-400 dark:text-dark-500">{{
                  t('keys.noGroup')
                }}</span>
                <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('keys.selectGroup') }}</span>
                <svg
                  class="h-3.5 w-3.5 text-gray-400 opacity-60 transition-opacity group-hover/dropdown:opacity-100"
                  fill="none"
                  stroke="currentColor"
                  viewBox="0 0 24 24"
                  stroke-width="2"
                >
                  <path
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    d="M8.25 15L12 18.75 15.75 15m-7.5-6L12 5.25 15.75 9"
                  />
                </svg>
              </button>
            </div>
          </template>

          <template #cell-current_concurrency="{ value }">
            <span
              :class="[
                'inline-flex min-w-8 items-center justify-center rounded px-2 py-1 text-sm font-semibold tabular-nums',
                (value ?? 0) > 0
                  ? 'bg-emerald-50 text-emerald-700 ring-1 ring-emerald-200 dark:bg-emerald-900/25 dark:text-emerald-300 dark:ring-emerald-800'
                  : 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-dark-400'
              ]"
            >
              {{ value ?? 0 }}
            </span>
          </template>

          <template #cell-usage="{ row }">
            <div class="text-sm">
              <template v-if="canShowUsageAggregate(row)">
                <div class="flex items-center gap-1.5">
                  <span class="text-gray-500 dark:text-gray-400">{{ t('keys.today') }}:</span>
                  <span
                    v-if="usageLoading"
                    data-test="usage-pending"
                    class="inline-block h-3 w-14 animate-pulse rounded bg-gray-200 dark:bg-dark-600"
                  />
                  <span v-else-if="usageStats[row.id]" class="font-medium text-gray-900 dark:text-white">
                    ${{ usageStats[row.id].today_actual_cost.toFixed(4) }}
                  </span>
                  <span v-else :title="t('usage.statsUnavailable')">—</span>
                </div>
                <div class="mt-0.5 flex items-center gap-1.5">
                  <span class="text-gray-500 dark:text-gray-400">{{ t('keys.total') }}:</span>
                  <span
                    v-if="usageLoading"
                    class="inline-block h-3 w-14 animate-pulse rounded bg-gray-200 dark:bg-dark-600"
                  />
                  <span v-else-if="usageStats[row.id]" class="font-medium text-gray-900 dark:text-white">
                    ${{ usageStats[row.id].total_actual_cost.toFixed(4) }}
                  </span>
                  <span v-else :title="t('usage.statsUnavailable')">—</span>
                </div>
              </template>
              <p v-else class="text-xs text-gray-500 dark:text-gray-400">
                {{ t('keys.mixedCurrencyUsage') }}
              </p>
              <!-- Quota progress (if quota is set) -->
              <div v-if="row.quota > 0" class="mt-1.5">
                <div class="flex items-center gap-1.5">
                  <span class="text-gray-500 dark:text-gray-400">{{ t('keys.quota') }}:</span>
                  <span :class="[
                    'font-medium',
                    row.quota_used >= row.quota ? 'text-red-500' :
                    row.quota_used >= row.quota * 0.8 ? 'text-yellow-500' :
                    'text-gray-900 dark:text-white'
                  ]">
                    {{ formatKeySettlementAmount(row, row.quota_used, 2) }} / {{ formatKeySettlementAmount(row, row.quota, 2) }}
                  </span>
                </div>
                <div class="mt-1 h-1.5 w-full overflow-hidden rounded-full bg-gray-200 dark:bg-dark-600">
                  <div
                    :class="[
                      'h-full rounded-full transition-all',
                      row.quota_used >= row.quota ? 'bg-red-500' :
                      row.quota_used >= row.quota * 0.8 ? 'bg-yellow-500' :
                      'bg-violet-500'
                    ]"
                    :style="{ width: Math.min((row.quota_used / row.quota) * 100, 100) + '%' }"
                  />
                </div>
              </div>
            </div>
          </template>

          <template #cell-rate_limit="{ row }">
            <div v-if="row.rate_limit_5h > 0 || row.rate_limit_1d > 0 || row.rate_limit_7d > 0" class="space-y-1.5 min-w-[140px]">
              <!-- 5h window -->
              <div v-if="row.rate_limit_5h > 0">
                <div class="flex items-center justify-between text-xs">
                  <span class="text-gray-500 dark:text-gray-400">5h</span>
                  <span :class="[
                    'font-medium tabular-nums',
                    row.usage_5h >= row.rate_limit_5h ? 'text-red-500' :
                    row.usage_5h >= row.rate_limit_5h * 0.8 ? 'text-yellow-500' :
                    'text-gray-700 dark:text-gray-300'
                  ]">
                    {{ formatKeySettlementAmount(row, row.usage_5h, 2) }}/{{ formatKeySettlementAmount(row, row.rate_limit_5h, 2) }}
                  </span>
                </div>
                <div class="h-1 w-full overflow-hidden rounded-full bg-gray-200 dark:bg-dark-600">
                  <div
                    :class="[
                      'h-full rounded-full transition-all',
                      row.usage_5h >= row.rate_limit_5h ? 'bg-red-500' :
                      row.usage_5h >= row.rate_limit_5h * 0.8 ? 'bg-yellow-500' :
                      'bg-emerald-500'
                    ]"
                    :style="{ width: Math.min((row.usage_5h / row.rate_limit_5h) * 100, 100) + '%' }"
                  />
                </div>
                <div v-if="row.reset_5h_at && formatResetTime(row.reset_5h_at)" class="text-[10px] text-gray-400 dark:text-gray-500 tabular-nums">
                  ⟳ {{ formatResetTime(row.reset_5h_at) }}
                </div>
              </div>
              <!-- 1d window -->
              <div v-if="row.rate_limit_1d > 0">
                <div class="flex items-center justify-between text-xs">
                  <span class="text-gray-500 dark:text-gray-400">1d</span>
                  <span :class="[
                    'font-medium tabular-nums',
                    row.usage_1d >= row.rate_limit_1d ? 'text-red-500' :
                    row.usage_1d >= row.rate_limit_1d * 0.8 ? 'text-yellow-500' :
                    'text-gray-700 dark:text-gray-300'
                  ]">
                    {{ formatKeySettlementAmount(row, row.usage_1d, 2) }}/{{ formatKeySettlementAmount(row, row.rate_limit_1d, 2) }}
                  </span>
                </div>
                <div class="h-1 w-full overflow-hidden rounded-full bg-gray-200 dark:bg-dark-600">
                  <div
                    :class="[
                      'h-full rounded-full transition-all',
                      row.usage_1d >= row.rate_limit_1d ? 'bg-red-500' :
                      row.usage_1d >= row.rate_limit_1d * 0.8 ? 'bg-yellow-500' :
                      'bg-emerald-500'
                    ]"
                    :style="{ width: Math.min((row.usage_1d / row.rate_limit_1d) * 100, 100) + '%' }"
                  />
                </div>
                <div v-if="row.reset_1d_at && formatResetTime(row.reset_1d_at)" class="text-[10px] text-gray-400 dark:text-gray-500 tabular-nums">
                  ⟳ {{ formatResetTime(row.reset_1d_at) }}
                </div>
              </div>
              <!-- 7d window -->
              <div v-if="row.rate_limit_7d > 0">
                <div class="flex items-center justify-between text-xs">
                  <span class="text-gray-500 dark:text-gray-400">7d</span>
                  <span :class="[
                    'font-medium tabular-nums',
                    row.usage_7d >= row.rate_limit_7d ? 'text-red-500' :
                    row.usage_7d >= row.rate_limit_7d * 0.8 ? 'text-yellow-500' :
                    'text-gray-700 dark:text-gray-300'
                  ]">
                    {{ formatKeySettlementAmount(row, row.usage_7d, 2) }}/{{ formatKeySettlementAmount(row, row.rate_limit_7d, 2) }}
                  </span>
                </div>
                <div class="h-1 w-full overflow-hidden rounded-full bg-gray-200 dark:bg-dark-600">
                  <div
                    :class="[
                      'h-full rounded-full transition-all',
                      row.usage_7d >= row.rate_limit_7d ? 'bg-red-500' :
                      row.usage_7d >= row.rate_limit_7d * 0.8 ? 'bg-yellow-500' :
                      'bg-emerald-500'
                    ]"
                    :style="{ width: Math.min((row.usage_7d / row.rate_limit_7d) * 100, 100) + '%' }"
                  />
                </div>
                <div v-if="row.reset_7d_at && formatResetTime(row.reset_7d_at)" class="text-[10px] text-gray-400 dark:text-gray-500 tabular-nums">
                  ⟳ {{ formatResetTime(row.reset_7d_at) }}
                </div>
              </div>
              <!-- Reset button -->
              <button
                v-if="row.usage_5h > 0 || row.usage_1d > 0 || row.usage_7d > 0"
                @click.stop="confirmResetRateLimitFromTable(row)"
                class="mt-0.5 inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-xs text-gray-500 transition-colors hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-700 dark:hover:text-primary-400"
                :title="t('keys.resetRateLimitUsage')"
              >
                <Icon name="refresh" size="xs" />
                {{ t('keys.resetUsage') }}
              </button>
            </div>
            <span v-else class="text-sm text-gray-400 dark:text-dark-500">-</span>
          </template>

          <template #cell-expires_at="{ value }">
            <span v-if="value" :class="[
              'text-sm',
              new Date(value) < new Date() ? 'text-red-500 dark:text-red-400' : 'text-gray-500 dark:text-dark-400'
            ]">
              {{ formatDateTime(value) }}
            </span>
            <span v-else class="text-sm text-gray-400 dark:text-dark-500">{{ t('keys.noExpiration') }}</span>
          </template>

          <template #cell-status="{ value }">
            <span :class="[
              'badge',
              value === 'active' ? 'badge-success' :
              value === 'quota_exhausted' ? 'badge-warning' :
              value === 'expired' ? 'badge-danger' :
              'badge-gray'
            ]">
              {{ t('keys.status.' + value) }}
            </span>
          </template>

          <template #cell-last_used_at="{ value }">
            <span v-if="value" class="text-sm text-gray-500 dark:text-dark-400">
              {{ formatDateTime(value) }}
            </span>
            <span v-else class="text-sm text-gray-400 dark:text-dark-500">-</span>
          </template>

          <template #cell-last_used_ip="{ value }">
            <span v-if="value" class="text-sm text-gray-500 dark:text-dark-400">
              {{ value }}
            </span>
            <span v-else class="text-sm text-gray-400 dark:text-dark-500">-</span>
          </template>

          <template #cell-created_at="{ value }">
            <span class="text-sm text-gray-500 dark:text-dark-400">{{ formatDateTime(value) }}</span>
          </template>

          <template #cell-actions="{ row }">
            <div class="flex items-center gap-1">
              <!-- Use Key Button -->
              <button
                @click="openUseKeyModal(row)"
                class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-green-50 hover:text-green-600 dark:hover:bg-green-900/20 dark:hover:text-green-400"
              >
                <Icon name="terminal" size="sm" />
                <span class="text-xs">{{ t('keys.useKey') }}</span>
              </button>
              <!-- Import to CC Switch Button -->
              <button
                v-if="!publicSettings?.hide_ccs_import_button"
                @click="importToCcswitch(row)"
                class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-blue-50 hover:text-blue-600 dark:hover:bg-blue-900/20 dark:hover:text-blue-400"
              >
                <Icon name="upload" size="sm" />
                <span class="text-xs">{{ t('keys.importToCcSwitch') }}</span>
              </button>
              <!-- Toggle Status Button -->
              <button
                @click="toggleKeyStatus(row)"
                :class="[
                  'flex flex-col items-center gap-0.5 rounded-lg p-1.5 transition-colors',
                  row.status === 'active'
                    ? 'text-gray-500 hover:bg-yellow-50 hover:text-yellow-600 dark:hover:bg-yellow-900/20 dark:hover:text-yellow-400'
                    : 'text-gray-500 hover:bg-green-50 hover:text-green-600 dark:hover:bg-green-900/20 dark:hover:text-green-400'
                ]"
              >
                <Icon v-if="row.status === 'active'" name="ban" size="sm" />
                <Icon v-else name="checkCircle" size="sm" />
                <span class="text-xs">{{ row.status === 'active' ? t('keys.disable') : t('keys.enable') }}</span>
              </button>
              <!-- Edit Button -->
              <button
                @click="editKey(row)"
                class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-700 dark:hover:text-primary-400"
              >
                <Icon name="edit" size="sm" />
                <span class="text-xs">{{ t('common.edit') }}</span>
              </button>
              <!-- Delete Button -->
              <button
                @click="confirmDelete(row)"
                class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20 dark:hover:text-red-400"
              >
                <Icon name="trash" size="sm" />
                <span class="text-xs">{{ t('common.delete') }}</span>
              </button>
            </div>
          </template>

          <template #empty>
            <EmptyState
              :title="t('keys.noKeysYet')"
              :description="t('keys.createFirstKey')"
              :action-text="t('keys.createKey')"
              @action="showCreateModal = true"
            />
          </template>
        </DataTable>
      </template>

      <template #pagination>
        <Pagination
          v-if="pagination.total > 0"
          :page="pagination.page"
          :total="pagination.total"
          :page-size="pagination.page_size"
          @update:page="handlePageChange"
          @update:pageSize="handlePageSizeChange"
        />
      </template>
    </TablePageLayout>
    </div>

    <!-- Create/Edit Modal -->
    <BaseDialog
      :show="showCreateModal || showEditModal"
      :title="showEditModal ? t('keys.editKey') : t('keys.createKey')"
      width="normal"
      @close="closeModals"
    >
      <form id="key-form" @submit.prevent="handleSubmit" class="space-y-5">
        <div>
          <label class="input-label">{{ t('keys.nameLabel') }}</label>
          <input
            v-model="formData.name"
            type="text"
            required
            class="input"
            :placeholder="t('keys.namePlaceholder')"
            data-tour="key-form-name"
          />
        </div>

        <fieldset v-if="!showEditModal" data-tour="key-form-provider">
          <legend class="input-label">{{ t('keys.providerLabel') }}</legend>
          <div
            class="grid grid-cols-2 gap-2"
            :class="createProviderOptions.length > 4 ? 'sm:grid-cols-5' : 'sm:grid-cols-4'"
          >
            <label
              v-for="provider in createProviderOptions"
              :key="provider.value"
              class="relative min-w-0"
              :class="provider.count === 0 ? 'cursor-not-allowed' : 'cursor-pointer'"
            >
              <input
                type="radio"
                name="key-provider"
                :value="provider.value"
                :checked="createProvider === provider.value"
                :disabled="provider.count === 0"
                class="peer sr-only"
                @change="selectCreateProvider(provider.value)"
              />
              <span
                class="flex h-full flex-col items-center gap-2 rounded-xl border border-gray-200 bg-white px-2 py-3 text-center transition-colors peer-checked:border-violet-500 peer-checked:bg-violet-50/70 peer-checked:ring-1 peer-checked:ring-violet-500 peer-focus-visible:outline peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-violet-500 peer-disabled:opacity-40 dark:border-white/10 dark:bg-white/[0.03] dark:peer-checked:border-violet-400/80 dark:peer-checked:bg-violet-500/15 dark:peer-checked:ring-violet-400/50"
                :class="provider.count > 0 && 'hover:border-violet-300 dark:hover:border-white/25'"
              >
                <span class="flex h-8 items-center justify-center gap-1.5" aria-hidden="true">
                  <span
                    v-if="provider.value === 'bundle'"
                    class="flex h-8 w-8 items-center justify-center rounded-lg bg-violet-100 text-violet-600 dark:bg-violet-500/20 dark:text-violet-300"
                  >
                    <svg class="h-5 w-5" fill="none" stroke="currentColor" viewBox="0 0 24 24" stroke-width="1.8">
                      <path stroke-linecap="round" stroke-linejoin="round" d="M12 3L3 7.5 12 12l9-4.5L12 3z" />
                      <path stroke-linecap="round" stroke-linejoin="round" d="M3 12l9 4.5 9-4.5" />
                      <path stroke-linecap="round" stroke-linejoin="round" d="M3 16.5L12 21l9-4.5" />
                    </svg>
                  </span>
                  <template v-else>
                    <span
                      v-for="platform in KEY_GROUP_PROVIDER_ICONS[provider.value]"
                      :key="platform"
                      class="flex h-8 w-8 items-center justify-center rounded-lg"
                      :class="platformBadgeLightClass(platform)"
                    >
                      <PlatformIcon :platform="platform" size="lg" />
                    </span>
                  </template>
                </span>
                <span class="text-sm font-semibold text-gray-800 dark:text-gray-100">{{ provider.label }}</span>
              </span>
              <span
                v-if="createProvider === provider.value"
                class="absolute right-1.5 top-1.5 flex h-4 w-4 items-center justify-center rounded-full bg-gray-900 text-white dark:bg-white dark:text-black"
                aria-hidden="true"
              >
                <Icon name="check" size="xs" :stroke-width="3" />
              </span>
            </label>
          </div>
          <p class="mt-2 text-xs leading-5 text-gray-500 dark:text-gray-400" aria-live="polite">
            {{
              groups.length === 0
                ? t('common.noGroupsAvailable')
                : createProvider === 'bundle'
                  ? t('admin.bundles.userKey.providerHint')
                  : t(`keys.providerHints.${createProvider}`)
            }}
          </p>
        </fieldset>

        <div>
          <label class="input-label" for="key-form-group">{{ t('keys.groupLabel') }}</label>
          <Select
            :key="showEditModal ? 'edit' : createProvider"
            id="key-form-group"
            :aria-label="t('keys.groupLabel')"
            v-model="formData.group_id"
            :options="formGroupOptions"
            :placeholder="t('keys.selectGroup')"
            :empty-text="t('common.noGroupsAvailable')"
            :searchable="true"
            :search-placeholder="t('keys.searchGroup')"
            data-tour="key-form-group"
          >
            <template #selected="{ option }">
              <GroupBadge
                v-if="option"
                :name="(option as unknown as GroupOption).label"
                :platform="(option as unknown as GroupOption).platform"
                :is-bundle="(option as unknown as GroupOption).isBundle"
                :bundle-capabilities="(option as unknown as GroupOption).bundleCapabilities"
                :show-capabilities="true"
                :subscription-type="(option as unknown as GroupOption).subscriptionType"
                :rate-multiplier="(option as unknown as GroupOption).rate"
                :user-rate-multiplier="(option as unknown as GroupOption).userRate"
                :peak-rate-enabled="(option as unknown as GroupOption).peakRateEnabled"
                :peak-start="(option as unknown as GroupOption).peakStart"
                :peak-end="(option as unknown as GroupOption).peakEnd"
                :peak-rate-multiplier="(option as unknown as GroupOption).peakRateMultiplier"
              />
              <span v-else class="text-gray-400">{{ t('keys.selectGroup') }}</span>
            </template>
            <template #option="{ option, selected }">
              <GroupOptionItem
                :name="(option as unknown as GroupOption).label"
                :platform="(option as unknown as GroupOption).platform"
                :is-bundle="(option as unknown as GroupOption).isBundle"
                :bundle-capabilities="(option as unknown as GroupOption).bundleCapabilities"
                :subscription-type="(option as unknown as GroupOption).subscriptionType"
                :rate-multiplier="(option as unknown as GroupOption).rate"
                :user-rate-multiplier="(option as unknown as GroupOption).userRate"
                :peak-rate-enabled="(option as unknown as GroupOption).peakRateEnabled"
                :peak-start="(option as unknown as GroupOption).peakStart"
                :peak-end="(option as unknown as GroupOption).peakEnd"
                :peak-rate-multiplier="(option as unknown as GroupOption).peakRateMultiplier"
                :description="(option as unknown as GroupOption).description"
                :selected="selected"
              />
            </template>
          </Select>
        </div>

        <!-- Compact Billing Wallet Switch (shown when user belongs to an active team or key currently uses team policy) -->
        <div
          v-if="showWalletPolicySection"
          data-testid="key-form-wallet-policy"
          class="space-y-2.5 rounded-xl border border-gray-200/80 bg-gray-50/50 px-3.5 py-3 dark:border-white/[0.08] dark:bg-white/[0.02]"
        >
          <!-- Row 1: Primary Wallet Switch (Personal <-> Team) -->
          <div class="flex items-center justify-between gap-3">
            <div class="min-w-0">
              <div class="flex items-center gap-1.5">
                <label class="text-sm font-medium text-gray-800 dark:text-gray-100">
                  {{ isEn ? 'Team Wallet' : '团队钱包计费' }}
                </label>
                <span
                  v-if="activeTeam"
                  class="truncate rounded-md bg-violet-500/10 px-1.5 py-0.5 text-[11px] font-medium text-violet-700 dark:bg-violet-500/15 dark:text-violet-300"
                >
                  {{ activeTeam.name }}
                </span>
              </div>
              <p class="mt-0.5 text-[11px] text-gray-500 dark:text-zinc-400">
                {{
                  activeTeam
                    ? (!myTeamWalletEnabled
                        ? (isEn
                            ? 'Team admin has disabled your team wallet access. Switch off to use personal wallet.'
                            : '团队管理员暂未开放你的团队钱包使用权限，关闭后可切回个人钱包。')
                        : (isFormTeamWallet
                            ? (isEn
                                ? 'Uses team balance & concurrency pool; reverts to personal if you leave.'
                                : '使用团队余额与团队并发池；退团或移出后自动切回个人钱包。')
                            : (isEn
                                ? 'Uses personal balance & personal concurrency only.'
                                : '当前走个人余额与个人并发，开启后可共享团队钱包。')))
                    : (isEn
                        ? 'No active team found. Switch off to use personal wallet.'
                        : '当前暂无活跃团队，关闭后将切回个人钱包。')
                }}
              </p>
            </div>
            <button
              type="button"
              role="switch"
              data-testid="key-form-team-wallet-switch"
              :aria-checked="isFormTeamWallet"
              :disabled="!isFormTeamWallet && !canUseTeamWalletForKeys"
              :class="[
                'relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus-visible:ring-2 focus-visible:ring-violet-500/40 disabled:cursor-not-allowed disabled:opacity-45',
                isFormTeamWallet ? 'bg-violet-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
              @click="toggleFormTeamWallet"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  isFormTeamWallet ? 'translate-x-4' : 'translate-x-0'
                ]"
              />
            </button>
          </div>

          <!-- Row 2: Secondary Personal Fallback Toggle -->
          <div
            v-if="isFormTeamWallet"
            class="flex items-center justify-between gap-3 border-t border-gray-200/70 pt-2.5 dark:border-white/[0.07]"
          >
            <div class="min-w-0">
              <label class="text-xs font-medium text-gray-700 dark:text-gray-200">
                {{ isEn ? 'Team First · Auto-fallback to Personal' : '优先团队 · 不足时自动扣个人兜底' }}
              </label>
              <p class="mt-0.5 text-[11px] text-gray-500 dark:text-zinc-400">
                {{
                  isFormPersonalFallback
                    ? (isEn
                        ? 'Automatically charges personal wallet if team balance or budget runs out.'
                        : '团队余额或预算不足时自动切个人钱包继续调用。')
                    : (isEn
                        ? 'Strict team only: returns an error when team funds or budget run out.'
                        : '严格仅扣团队钱包，余额或预算不足时直接报错不扣个人。')
                }}
              </p>
            </div>
            <button
              type="button"
              role="switch"
              data-testid="key-form-personal-fallback-switch"
              :aria-checked="isFormPersonalFallback"
              :disabled="!canUseTeamWalletForKeys"
              :class="[
                'relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500/40 disabled:cursor-not-allowed disabled:opacity-45',
                isFormPersonalFallback ? 'bg-indigo-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
              @click="toggleFormPersonalFallback"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  isFormPersonalFallback ? 'translate-x-4' : 'translate-x-0'
                ]"
              />
            </button>
          </div>

          <div
            v-if="formTeamGroupIneligibleReason"
            data-testid="key-form-team-ineligible-reason"
            class="rounded-lg border border-amber-200 bg-amber-50/80 px-3 py-1.5 text-[11px] leading-relaxed text-amber-800 dark:border-amber-500/30 dark:bg-amber-950/30 dark:text-amber-200"
          >
            {{
              isFormTeamWallet
                ? (isEn
                    ? `Team wallet is inactive on this group (requests bill personal): ${formTeamGroupIneligibleReason}`
                    : `当前分组无法走团队钱包（现有配置实际走个人钱包）：${formTeamGroupIneligibleReason}`)
                : formTeamGroupIneligibleReason
            }}
          </div>

          <div
            v-if="!canUseTeamWalletForKeys && activeTeam"
            class="rounded-lg border border-amber-200 bg-amber-50/80 px-3 py-1.5 text-[11px] text-amber-800 dark:border-amber-500/30 dark:bg-amber-950/30 dark:text-amber-200"
          >
            {{
              isEn
                ? 'Your team currently restricts regular members from enabling team billing on keys. Ask a team admin to allow member keys.'
                : '当前团队未向普通成员开放团队密钥权限，请联系团队管理员在「设置」中开启成员密钥权限。'
            }}
          </div>

          <div
            v-if="isFormTeamWallet && activeTeamProjects.length > 0"
            class="flex items-center justify-between gap-3 border-t border-gray-200/70 pt-2.5 dark:border-white/[0.07]"
          >
            <label class="shrink-0 text-xs font-medium text-gray-700 dark:text-gray-200">
              {{ isEn ? 'Default Project' : '默认归因项目' }}
            </label>
            <select
              v-model.number="formData.team_default_project_id"
              class="input !py-1 !text-xs w-48 max-w-full"
            >
              <option :value="0">{{ isEn ? 'No default project' : '不指定默认项目' }}</option>
              <option v-for="proj in activeTeamProjects" :key="proj.id" :value="proj.id">
                {{ proj.name }} ({{ proj.code }})
              </option>
            </select>
          </div>
        </div>

        <!-- Custom Key Section (only for create) -->
        <div v-if="!showEditModal" class="space-y-3">
          <div class="flex items-center justify-between">
            <label class="input-label mb-0">{{ t('keys.customKeyLabel') }}</label>
            <button
              type="button"
              @click="formData.use_custom_key = !formData.use_custom_key"
              :class="[
                'relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none',
                formData.use_custom_key ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  formData.use_custom_key ? 'translate-x-4' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          <div v-if="formData.use_custom_key">
            <input
              v-model="formData.custom_key"
              type="text"
              class="input font-mono"
              :placeholder="t('keys.customKeyPlaceholder')"
              :class="{ 'border-red-500 dark:border-red-500': customKeyError }"
            />
            <p v-if="customKeyError" class="mt-1 text-sm text-red-500">{{ customKeyError }}</p>
            <p v-else class="input-hint">{{ t('keys.customKeyHint') }}</p>
          </div>
        </div>

        <div v-if="showEditModal">
          <label class="input-label">{{ t('keys.statusLabel') }}</label>
          <Select
            v-model="formData.status"
            :options="statusOptions"
            :placeholder="t('keys.selectStatus')"
          />
        </div>

        <!-- IP Restriction Section -->
        <div class="space-y-3">
          <div class="flex items-center justify-between">
            <label class="input-label mb-0">{{ t('keys.ipRestriction') }}</label>
            <button
              type="button"
              @click="formData.enable_ip_restriction = !formData.enable_ip_restriction"
              :class="[
                'relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none',
                formData.enable_ip_restriction ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  formData.enable_ip_restriction ? 'translate-x-4' : 'translate-x-0'
                ]"
              />
            </button>
          </div>

          <div v-if="formData.enable_ip_restriction" class="space-y-4 pt-2">
            <div>
              <label class="input-label">{{ t('keys.ipWhitelist') }}</label>
              <textarea
                v-model="formData.ip_whitelist"
                rows="3"
                class="input font-mono text-sm"
                :placeholder="t('keys.ipWhitelistPlaceholder')"
              />
              <p class="input-hint">{{ t('keys.ipWhitelistHint') }}</p>
            </div>

            <div>
              <label class="input-label">{{ t('keys.ipBlacklist') }}</label>
              <textarea
                v-model="formData.ip_blacklist"
                rows="3"
                class="input font-mono text-sm"
                :placeholder="t('keys.ipBlacklistPlaceholder')"
              />
              <p class="input-hint">{{ t('keys.ipBlacklistHint') }}</p>
            </div>
          </div>
        </div>

        <!-- Quota Limit Section -->
        <div class="space-y-3">
          <label class="input-label">{{ t('keys.quotaLimit') }}</label>
          <!-- Switch commented out - always show input, 0 = unlimited
          <div class="flex items-center justify-between">
            <label class="input-label mb-0">{{ t('keys.quotaLimit') }}</label>
            <button
              type="button"
              @click="formData.enable_quota = !formData.enable_quota"
              :class="[
                'relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none',
                formData.enable_quota ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  formData.enable_quota ? 'translate-x-4' : 'translate-x-0'
                ]"
              />
            </button>
          </div>
          -->

          <div class="space-y-4">
            <div>
              <div class="relative">
                <span class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-500">{{ formSettlementSymbol }}</span>
                <input
                  v-model.number="formData.quota"
                  type="number"
                  step="0.01"
                  min="0"
                  class="input pl-7"
                  :placeholder="t('keys.quotaAmountPlaceholder')"
                />
              </div>
              <p class="input-hint">{{ t('keys.quotaAmountHint') }}</p>
            </div>

            <!-- Quota used display (only in edit mode) -->
            <div v-if="showEditModal && selectedKey && selectedKey.quota > 0">
              <label class="input-label">{{ t('keys.quotaUsed') }}</label>
              <div class="flex items-center gap-2">
                <div class="flex-1 rounded-lg bg-gray-100 px-3 py-2 dark:bg-dark-700">
                  <span class="font-medium text-gray-900 dark:text-white">
                    {{ formatKeySettlementAmount(selectedKey, selectedKey.quota_used, 4) }}
                  </span>
                  <span class="mx-2 text-gray-400">/</span>
                  <span class="text-gray-500 dark:text-gray-400">
                    {{ formatKeySettlementAmount(selectedKey, selectedKey.quota, 2) }}
                  </span>
                </div>
                <button
                  type="button"
                  @click="confirmResetQuota"
                  class="btn btn-secondary text-sm"
                  :title="t('keys.resetQuotaUsed')"
                >
                  {{ t('keys.reset') }}
                </button>
              </div>
            </div>
          </div>
        </div>

        <!-- Rate Limit Section -->
        <div class="space-y-3">
          <div class="flex items-center justify-between">
            <label class="input-label mb-0">{{ t('keys.rateLimitSection') }}</label>
            <button
              type="button"
              @click="formData.enable_rate_limit = !formData.enable_rate_limit"
              :class="[
                'relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none',
                formData.enable_rate_limit ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  formData.enable_rate_limit ? 'translate-x-4' : 'translate-x-0'
                ]"
              />
            </button>
          </div>

          <div v-if="formData.enable_rate_limit" class="space-y-4 pt-2">
            <p class="input-hint -mt-2">{{ t('keys.rateLimitHint') }}</p>
            <!-- 5-Hour Limit -->
            <div>
              <label class="input-label">{{ t('keys.rateLimit5h') }}</label>
              <div class="relative">
                <span class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-500">{{ formSettlementSymbol }}</span>
                <input
                  v-model.number="formData.rate_limit_5h"
                  type="number"
                  step="0.01"
                  min="0"
                  class="input pl-7"
                  :placeholder="'0'"
                />
              </div>
              <!-- Usage info (edit mode only) -->
              <div v-if="showEditModal && selectedKey && selectedKey.rate_limit_5h > 0" class="mt-2">
                <div class="flex items-center gap-2">
                  <div class="flex-1 rounded-lg bg-gray-100 px-3 py-2 dark:bg-dark-700 text-sm">
                    <span :class="[
                      'font-medium',
                      selectedKey.usage_5h >= selectedKey.rate_limit_5h ? 'text-red-500' :
                      selectedKey.usage_5h >= selectedKey.rate_limit_5h * 0.8 ? 'text-yellow-500' :
                      'text-gray-900 dark:text-white'
                    ]">
                      {{ formatKeySettlementAmount(selectedKey, selectedKey.usage_5h, 4) }}
                    </span>
                    <span class="mx-2 text-gray-400">/</span>
                    <span class="text-gray-500 dark:text-gray-400">
                      {{ formatKeySettlementAmount(selectedKey, selectedKey.rate_limit_5h, 2) }}
                    </span>
                  </div>
                </div>
                <div class="mt-1 h-1.5 w-full overflow-hidden rounded-full bg-gray-200 dark:bg-dark-600">
                  <div
                    :class="[
                      'h-full rounded-full transition-all',
                      selectedKey.usage_5h >= selectedKey.rate_limit_5h ? 'bg-red-500' :
                      selectedKey.usage_5h >= selectedKey.rate_limit_5h * 0.8 ? 'bg-yellow-500' :
                      'bg-green-500'
                    ]"
                    :style="{ width: Math.min((selectedKey.usage_5h / selectedKey.rate_limit_5h) * 100, 100) + '%' }"
                  />
                </div>
              </div>
            </div>

            <!-- Daily Limit -->
            <div>
              <label class="input-label">{{ t('keys.rateLimit1d') }}</label>
              <div class="relative">
                <span class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-500">{{ formSettlementSymbol }}</span>
                <input
                  v-model.number="formData.rate_limit_1d"
                  type="number"
                  step="0.01"
                  min="0"
                  class="input pl-7"
                  :placeholder="'0'"
                />
              </div>
              <!-- Usage info (edit mode only) -->
              <div v-if="showEditModal && selectedKey && selectedKey.rate_limit_1d > 0" class="mt-2">
                <div class="flex items-center gap-2">
                  <div class="flex-1 rounded-lg bg-gray-100 px-3 py-2 dark:bg-dark-700 text-sm">
                    <span :class="[
                      'font-medium',
                      selectedKey.usage_1d >= selectedKey.rate_limit_1d ? 'text-red-500' :
                      selectedKey.usage_1d >= selectedKey.rate_limit_1d * 0.8 ? 'text-yellow-500' :
                      'text-gray-900 dark:text-white'
                    ]">
                      {{ formatKeySettlementAmount(selectedKey, selectedKey.usage_1d, 4) }}
                    </span>
                    <span class="mx-2 text-gray-400">/</span>
                    <span class="text-gray-500 dark:text-gray-400">
                      {{ formatKeySettlementAmount(selectedKey, selectedKey.rate_limit_1d, 2) }}
                    </span>
                  </div>
                </div>
                <div class="mt-1 h-1.5 w-full overflow-hidden rounded-full bg-gray-200 dark:bg-dark-600">
                  <div
                    :class="[
                      'h-full rounded-full transition-all',
                      selectedKey.usage_1d >= selectedKey.rate_limit_1d ? 'bg-red-500' :
                      selectedKey.usage_1d >= selectedKey.rate_limit_1d * 0.8 ? 'bg-yellow-500' :
                      'bg-green-500'
                    ]"
                    :style="{ width: Math.min((selectedKey.usage_1d / selectedKey.rate_limit_1d) * 100, 100) + '%' }"
                  />
                </div>
              </div>
            </div>

            <!-- 7-Day Limit -->
            <div>
              <label class="input-label">{{ t('keys.rateLimit7d') }}</label>
              <div class="relative">
                <span class="absolute left-3 top-1/2 -translate-y-1/2 text-gray-500">{{ formSettlementSymbol }}</span>
                <input
                  v-model.number="formData.rate_limit_7d"
                  type="number"
                  step="0.01"
                  min="0"
                  class="input pl-7"
                  :placeholder="'0'"
                />
              </div>
              <!-- Usage info (edit mode only) -->
              <div v-if="showEditModal && selectedKey && selectedKey.rate_limit_7d > 0" class="mt-2">
                <div class="flex items-center gap-2">
                  <div class="flex-1 rounded-lg bg-gray-100 px-3 py-2 dark:bg-dark-700 text-sm">
                    <span :class="[
                      'font-medium',
                      selectedKey.usage_7d >= selectedKey.rate_limit_7d ? 'text-red-500' :
                      selectedKey.usage_7d >= selectedKey.rate_limit_7d * 0.8 ? 'text-yellow-500' :
                      'text-gray-900 dark:text-white'
                    ]">
                      {{ formatKeySettlementAmount(selectedKey, selectedKey.usage_7d, 4) }}
                    </span>
                    <span class="mx-2 text-gray-400">/</span>
                    <span class="text-gray-500 dark:text-gray-400">
                      {{ formatKeySettlementAmount(selectedKey, selectedKey.rate_limit_7d, 2) }}
                    </span>
                  </div>
                </div>
                <div class="mt-1 h-1.5 w-full overflow-hidden rounded-full bg-gray-200 dark:bg-dark-600">
                  <div
                    :class="[
                      'h-full rounded-full transition-all',
                      selectedKey.usage_7d >= selectedKey.rate_limit_7d ? 'bg-red-500' :
                      selectedKey.usage_7d >= selectedKey.rate_limit_7d * 0.8 ? 'bg-yellow-500' :
                      'bg-green-500'
                    ]"
                    :style="{ width: Math.min((selectedKey.usage_7d / selectedKey.rate_limit_7d) * 100, 100) + '%' }"
                  />
                </div>
              </div>
            </div>

            <!-- Reset Rate Limit button (edit mode only) -->
            <div v-if="showEditModal && selectedKey && (selectedKey.rate_limit_5h > 0 || selectedKey.rate_limit_1d > 0 || selectedKey.rate_limit_7d > 0)">
              <button
                type="button"
                @click="confirmResetRateLimit"
                class="btn btn-secondary text-sm"
              >
                {{ t('keys.resetRateLimitUsage') }}
              </button>
            </div>
          </div>
        </div>

        <!-- Expiration Section -->
        <div class="space-y-3">
          <div class="flex items-center justify-between">
            <label class="input-label mb-0">{{ t('keys.expiration') }}</label>
            <button
              type="button"
              @click="formData.enable_expiration = !formData.enable_expiration"
              :class="[
                'relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none',
                formData.enable_expiration ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600'
              ]"
            >
              <span
                :class="[
                  'pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out',
                  formData.enable_expiration ? 'translate-x-4' : 'translate-x-0'
                ]"
              />
            </button>
          </div>

          <div v-if="formData.enable_expiration" class="space-y-4 pt-2">
            <!-- Quick select buttons (for both create and edit mode) -->
            <div class="flex flex-wrap gap-2">
              <button
                v-for="days in ['7', '30', '90']"
                :key="days"
                type="button"
                @click="setExpirationDays(parseInt(days))"
                :class="[
                  'rounded-lg px-3 py-1.5 text-sm transition-colors',
                  formData.expiration_preset === days
                    ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                    : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-700 dark:text-gray-400 dark:hover:bg-dark-600'
                ]"
              >
                {{ showEditModal ? t('keys.extendDays', { days }) : t('keys.expiresInDays', { days }) }}
              </button>
              <button
                type="button"
                @click="formData.expiration_preset = 'custom'"
                :class="[
                  'rounded-lg px-3 py-1.5 text-sm transition-colors',
                  formData.expiration_preset === 'custom'
                    ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400'
                    : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-700 dark:text-gray-400 dark:hover:bg-dark-600'
                ]"
              >
                {{ t('keys.customDate') }}
              </button>
            </div>

            <!-- Date picker (always show for precise adjustment) -->
            <div>
              <label class="input-label">{{ t('keys.expirationDate') }}</label>
              <input
                v-model="formData.expiration_date"
                type="datetime-local"
                class="input"
              />
              <p class="input-hint">{{ t('keys.expirationDateHint') }}</p>
            </div>

            <!-- Current expiration display (only in edit mode) -->
            <div v-if="showEditModal && selectedKey?.expires_at" class="text-sm">
              <span class="text-gray-500 dark:text-gray-400">{{ t('keys.currentExpiration') }}: </span>
              <span class="font-medium text-gray-900 dark:text-white">
                {{ formatDateTime(selectedKey.expires_at) }}
              </span>
            </div>
          </div>
        </div>
      </form>
      <template #footer>
        <div class="flex justify-end gap-3">
          <button @click="closeModals" type="button" class="btn btn-secondary">
            {{ t('common.cancel') }}
          </button>
          <button
            form="key-form"
            type="submit"
            :disabled="submitting"
            class="btn btn-primary"
            data-tour="key-form-submit"
          >
            <svg
              v-if="submitting"
              class="-ml-1 mr-2 h-4 w-4 animate-spin"
              fill="none"
              viewBox="0 0 24 24"
            >
              <circle
                class="opacity-25"
                cx="12"
                cy="12"
                r="10"
                stroke="currentColor"
                stroke-width="4"
              ></circle>
              <path
                class="opacity-75"
                fill="currentColor"
                d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"
              ></path>
            </svg>
            {{
              submitting
                ? t('keys.saving')
                : showEditModal
                  ? t('common.update')
                  : t('common.create')
            }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <BulkEditKeysModal
      :show="showBulkEditModal"
      :selected-keys="selectedApiKeys"
      :groups="groups"
      @close="showBulkEditModal = false"
      @updated="handleBulkUpdated"
    />

    <!-- Delete Confirmation Dialog -->
    <ConfirmDialog
      :show="showDeleteDialog"
      :title="t('keys.deleteKey')"
      :message="t('keys.deleteConfirmMessage', { name: selectedKey?.name })"
      :confirm-text="t('common.delete')"
      :cancel-text="t('common.cancel')"
      :danger="true"
      @confirm="handleDelete"
      @cancel="showDeleteDialog = false"
    />

    <!-- Reset Quota Confirmation Dialog -->
    <ConfirmDialog
      :show="showResetQuotaDialog"
      :title="t('keys.resetQuotaTitle')"
      :message="t('keys.resetQuotaConfirmMessage', { name: selectedKey?.name, used: formatKeySettlementAmount(selectedKey, selectedKey?.quota_used, 4) })"
      :confirm-text="t('keys.reset')"
      :cancel-text="t('common.cancel')"
      :danger="true"
      @confirm="resetQuotaUsed"
      @cancel="showResetQuotaDialog = false"
    />

    <!-- Reset Rate Limit Confirmation Dialog -->
    <ConfirmDialog
      :show="showResetRateLimitDialog"
      :title="t('keys.resetRateLimitTitle')"
      :message="t('keys.resetRateLimitConfirmMessage', { name: selectedKey?.name })"
      :confirm-text="t('keys.reset')"
      :cancel-text="t('common.cancel')"
      :danger="true"
      @confirm="resetRateLimitUsage"
      @cancel="showResetRateLimitDialog = false"
    />

    <!-- Use Key Modal -->
    <UseKeyModal
      :show="showUseKeyModal"
      :api-key="selectedKey?.key || ''"
      :base-url="publicSettings?.api_base_url || ''"
      :platform="selectedKey?.group?.platform || null"
      :claude-code-only="selectedKey?.group?.claude_code_only || false"
      :allow-messages-dispatch="selectedKey?.group?.allow_messages_dispatch || false"
      @close="closeUseKeyModal"
    />

    <!-- CC Switch import options -->
    <BaseDialog
      :show="pendingCcsRow !== null"
      :title="t(selectingCodexTransport ? 'keys.ccsClientSelect.transportTitle' : 'keys.ccsClientSelect.title')"
      width="narrow"
      @close="closeCcsClientSelect"
    >
      <div class="space-y-4">
        <p v-if="!selectingCodexTransport" class="text-sm text-gray-600 dark:text-gray-400">
          {{ t('keys.ccsClientSelect.description') }}
        </p>
        <div class="grid grid-cols-2 gap-3">
          <button
            v-for="option in ccsClientOptions"
            :key="option.clientType"
            type="button"
            @click="handleCcsClientSelect(option.clientType)"
            class="flex flex-col items-center gap-2 p-4 rounded-xl border-2 border-gray-200 dark:border-dark-600 hover:border-primary-500 dark:hover:border-primary-500 hover:bg-primary-50 dark:hover:bg-primary-900/20 transition-all"
          >
            <Icon :name="option.icon" size="xl" class="text-gray-600 dark:text-gray-400" />
            <span class="font-medium text-gray-900 dark:text-white">{{
              t(`keys.ccsClientSelect.${option.label}`)
            }}</span>
            <span class="text-xs text-gray-500 dark:text-gray-400">{{
              t(`keys.ccsClientSelect.${option.label}Desc`)
            }}</span>
          </button>
        </div>
      </div>
      <template #footer>
        <div class="flex justify-end">
          <button @click="closeCcsClientSelect" class="btn btn-secondary">
            {{ t('common.cancel') }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- Group Selector Dropdown (Teleported to body to avoid overflow clipping) -->
    <Teleport to="body">
      <div
        v-if="groupSelectorKeyId !== null && dropdownPosition"
        ref="dropdownRef"
        class="animate-in fade-in slide-in-from-top-2 fixed z-[100000020] w-max max-w-[calc(100vw-16px)] overflow-hidden rounded-xl bg-white shadow-lg ring-1 ring-black/5 duration-200 sm:min-w-[380px] dark:bg-dark-800 dark:ring-white/10"
        style="pointer-events: auto !important;"
        :style="{
          top: dropdownPosition.top !== undefined ? dropdownPosition.top + 'px' : undefined,
          bottom: dropdownPosition.bottom !== undefined ? dropdownPosition.bottom + 'px' : undefined,
          left: dropdownPosition.left + 'px'
        }"
      >
        <!-- Search box -->
        <div class="border-b border-gray-100 p-2 dark:border-dark-700">
          <div class="relative">
            <svg class="absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" fill="none" stroke="currentColor" viewBox="0 0 24 24" stroke-width="2">
              <path stroke-linecap="round" stroke-linejoin="round" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
            </svg>
            <input
              v-model="groupSearchQuery"
              type="text"
              class="w-full rounded-lg border border-gray-200 bg-gray-50 py-1.5 pl-8 pr-3 text-sm text-gray-900 placeholder-gray-400 outline-none focus:border-primary-300 focus:ring-1 focus:ring-primary-300 dark:border-dark-600 dark:bg-dark-700 dark:text-white dark:placeholder-gray-500 dark:focus:border-primary-600 dark:focus:ring-primary-600"
              :placeholder="t('keys.searchGroup')"
              @click.stop
            />
          </div>
        </div>
        <!-- Group list -->
        <div class="max-h-80 overflow-y-auto p-1.5">
          <button
            v-for="option in filteredGroupOptions"
            :key="option.value ?? 'null'"
            @click="changeGroup(selectedKeyForGroup!, option.value)"
            :class="[
              'flex w-full items-center justify-between rounded-lg px-3 py-2.5 text-sm transition-colors',
              'border-b border-gray-100 last:border-0 dark:border-dark-700',
              selectedKeyForGroup?.group_id === option.value ||
              (!selectedKeyForGroup?.group_id && option.value === null)
                ? 'bg-primary-50 dark:bg-primary-900/20'
                : 'hover:bg-gray-100 dark:hover:bg-dark-700'
            ]"
            :title="option.description || undefined"
          >
            <GroupOptionItem
              :name="option.label"
              :platform="option.platform"
              :is-bundle="option.isBundle"
              :bundle-capabilities="option.bundleCapabilities"
              :subscription-type="option.subscriptionType"
              :rate-multiplier="option.rate"
              :user-rate-multiplier="option.userRate"
              :peak-rate-enabled="option.peakRateEnabled"
              :peak-start="option.peakStart"
              :peak-end="option.peakEnd"
              :peak-rate-multiplier="option.peakRateMultiplier"
              :description="option.description"
              :selected="
                selectedKeyForGroup?.group_id === option.value ||
                (!selectedKeyForGroup?.group_id && option.value === null)
              "
            />
          </button>
          <!-- Empty state when search has no results -->
          <div v-if="filteredGroupOptions.length === 0" class="py-4 text-center text-sm text-gray-400 dark:text-gray-500">
            {{ t('keys.noGroupFound') }}
          </div>
        </div>
      </div>
    </Teleport>

    <!-- Lightweight Team Personal-Fallback Popover (Teleported so row alignment never shifts) -->
    <Teleport to="body">
      <div
        v-if="selectedKeyForWalletPopover && walletPopoverPosition"
        ref="walletPopoverRef"
        data-testid="key-wallet-fallback-popover"
        class="fixed z-[100000025] w-[248px] max-w-[calc(100vw-16px)] rounded-xl border border-gray-200/90 bg-white p-3 shadow-xl ring-1 ring-black/5 dark:border-white/10 dark:bg-dark-800 dark:ring-white/10"
        style="pointer-events: auto !important;"
        :style="{
          top: walletPopoverPosition.top !== undefined ? walletPopoverPosition.top + 'px' : undefined,
          bottom: walletPopoverPosition.bottom !== undefined ? walletPopoverPosition.bottom + 'px' : undefined,
          left: walletPopoverPosition.left + 'px'
        }"
        @click.stop
      >
        <div class="flex items-center justify-between gap-3">
          <div class="min-w-0">
            <div class="text-xs font-semibold text-gray-900 dark:text-white">
              {{ isEn ? 'Personal Fallback' : '个人余额兜底' }}
            </div>
            <div v-if="activeTeam?.name" class="mt-0.5 truncate text-[10.5px] text-gray-400 dark:text-zinc-500">
              {{ activeTeam.name }}
            </div>
          </div>
          <button
            type="button"
            role="switch"
            :data-testid="`key-wallet-fallback-btn-${selectedKeyForWalletPopover.id}`"
            :aria-checked="resolveKeyWalletMode(selectedKeyForWalletPopover) === 'team_then_personal'"
            :disabled="
              isSwitchingWalletKey(selectedKeyForWalletPopover.id) ||
              Boolean(getTeamGroupIneligibleReason(selectedKeyForWalletPopover))
            "
            :class="[
              'relative inline-flex h-5 w-9 shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus-visible:ring-2 focus-visible:ring-violet-500/40 disabled:cursor-not-allowed disabled:opacity-45',
              resolveKeyWalletMode(selectedKeyForWalletPopover) === 'team_then_personal'
                ? 'bg-violet-600 dark:bg-violet-500'
                : 'bg-gray-200 dark:bg-dark-600'
            ]"
            @click="toggleRowPersonalFallback(selectedKeyForWalletPopover)"
          >
            <span
              :class="[
                'pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow-xs transition duration-200 ease-in-out',
                resolveKeyWalletMode(selectedKeyForWalletPopover) === 'team_then_personal'
                  ? 'translate-x-4'
                  : 'translate-x-0'
              ]"
            />
          </button>
        </div>
        <p class="mt-2 text-[11px] leading-relaxed text-gray-500 dark:text-zinc-400">
          {{
            resolveKeyWalletMode(selectedKeyForWalletPopover) === 'team_then_personal'
              ? (isEn
                  ? 'Team wallet is charged first; automatically falls back to personal balance when team funds or budget run out.'
                  : '优先扣团队余额；团队余额或预算不足时，自动切个人余额无感续用。')
              : (isEn
                  ? 'Strict team wallet only; requests are rejected if team balance or budget is exhausted.'
                  : '严格仅扣团队钱包，团队余额或预算不足时直接报错。')
          }}
        </p>
        <div
          v-if="getTeamGroupIneligibleReason(selectedKeyForWalletPopover)"
          data-testid="key-wallet-fallback-lock-reason"
          class="mt-2 space-y-2 rounded-lg bg-amber-50/90 px-2.5 py-2 text-[10.5px] leading-relaxed text-amber-800 dark:bg-amber-500/12 dark:text-amber-200"
        >
          <p class="font-medium">
            {{
              isEn
                ? 'Team wallet is not taking effect (all requests currently bill personal).'
                : '当前分组无团队权限，所有请求实际均走个人钱包！'
            }}
          </p>
          <p>{{ getTeamGroupIneligibleReason(selectedKeyForWalletPopover) }}</p>
          <button
            type="button"
            :data-testid="`key-wallet-revert-personal-btn-${selectedKeyForWalletPopover.id}`"
            class="inline-flex items-center rounded-md bg-amber-600 px-2 py-1 text-[10.5px] font-medium text-white transition-colors hover:bg-amber-700 dark:bg-amber-500 dark:text-amber-950 dark:hover:bg-amber-400"
            @click="handleRowPersonalClick(selectedKeyForWalletPopover)"
          >
            {{ isEn ? 'Switch Back to Personal Wallet' : '立即切回个人钱包' }}
          </button>
        </div>
      </div>
    </Teleport>
  </AppLayout>
</template>

<script setup lang="ts">
	import { ref, reactive, computed, inject, watch, onMounted, onUnmounted, type ComponentPublicInstance } from 'vue'
	import { routeLocationKey } from 'vue-router'
	import { useI18n } from 'vue-i18n'
	import { useAppStore } from '@/stores/app'
	import { useOnboardingStore } from '@/stores/onboarding'
	import { useClipboard } from '@/composables/useClipboard'
import { getPersistedPageSize } from '@/composables/usePersistedPageSize'
import { useLocaleChange } from '@/composables/useLocaleChange'

const { t, locale } = useI18n()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const currentRoute = inject(routeLocationKey, null)
const highlightedKeyId = computed<number | null>(() => {
  const raw = Number(currentRoute?.query?.highlight)
  return Number.isFinite(raw) && raw > 0 ? raw : null
})
import { keysAPI, authAPI, usageAPI, userGroupsAPI } from '@/api'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import BulkEditKeysModal from '@/components/keys/BulkEditKeysModal.vue'
	import DataTable from '@/components/common/DataTable.vue'
	import Pagination from '@/components/common/Pagination.vue'
	import BaseDialog from '@/components/common/BaseDialog.vue'
	import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
	import EmptyState from '@/components/common/EmptyState.vue'
	import Select from '@/components/common/Select.vue'
	import SearchInput from '@/components/common/SearchInput.vue'
	import Icon from '@/components/icons/Icon.vue'
	import UseKeyModal from '@/components/keys/UseKeyModal.vue'
	import EndpointPopover from '@/components/keys/EndpointPopover.vue'
	import GroupBadge from '@/components/common/GroupBadge.vue'
	import GroupOptionItem from '@/components/common/GroupOptionItem.vue'
	import WalletScopeBadge from '@/components/common/WalletScopeBadge.vue'
	import { teamAPI } from '@/api/team'
	import type { ApiKey, Group, PublicSettings, SubscriptionType, GroupPlatform, UpdateApiKeyRequest, WalletBillingMode } from '@/types'
	import type { Team, TeamProject } from '@/types/team'
import type { Column } from '@/components/common/types'
import type { BatchApiKeyUsageStats } from '@/api/usage'
import { formatDateTime } from '@/utils/format'
import { maskApiKey } from '@/utils/maskApiKey'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import { platformBadgeLightClass } from '@/utils/platformColors'
import {
  KEY_GROUP_PROVIDERS,
  KEY_GROUP_PROVIDER_ICONS,
  getKeyGroupCategory,
  type KeyGroupCategory
} from '@/utils/keyGroupProviders'
import {
  formatSettlementAmount,
  pricingCurrencyFromPublicSettings,
  settlementCurrencySymbol,
  type SettlementCurrency,
} from '@/utils/settlementCurrency'
import {
  buildCcSwitchImportDeeplink,
  buildCcSwitchUsageScript,
  resolveCcSwitchProviderName,
  type CcSwitchClientType
} from '@/utils/ccswitchImport'

// Helper to format date for datetime-local input
const formatDateTimeLocal = (isoDate: string): string => {
  const date = new Date(isoDate)
  const pad = (n: number) => n.toString().padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`
}

interface GroupOption {
  value: number
  label: string
  description: string | null
  rate: number
  userRate: number | null
  peakRateEnabled: boolean
  peakStart: string
  peakEnd: string
  peakRateMultiplier: number
  subscriptionType: SubscriptionType
  platform: GroupPlatform
  isBundle: boolean
  bundleCapabilities: string[]
}

const appStore = useAppStore()
const onboardingStore = useOnboardingStore()
const { copyToClipboard: clipboardCopy } = useClipboard()

const allColumns = computed<Column[]>(() => [
  { key: 'name', label: t('common.name'), sortable: true },
  { key: 'id', label: t('keys.id'), sortable: true },
  { key: 'key', label: t('keys.apiKey'), sortable: false },
  { key: 'group', label: t('keys.group'), sortable: true },
  { key: 'current_concurrency', label: t('keys.currentConcurrency'), sortable: true },
  { key: 'usage', label: t('keys.usage'), sortable: false },
  { key: 'rate_limit', label: t('keys.rateLimitColumn'), sortable: false },
  { key: 'expires_at', label: t('keys.expiresAt'), sortable: true },
  { key: 'status', label: t('common.status'), sortable: true },
  { key: 'last_used_at', label: t('keys.lastUsedAt'), sortable: true },
  { key: 'last_used_ip', label: t('keys.lastUsedIP'), sortable: false },
  { key: 'created_at', label: t('keys.created'), sortable: true },
  { key: 'actions', label: t('common.actions'), sortable: false }
])

const ALWAYS_VISIBLE_COLUMNS = new Set(['name', 'actions'])
const DEFAULT_HIDDEN_COLUMNS = ['id', 'rate_limit', 'last_used_at', 'last_used_ip']
const HIDDEN_COLUMNS_KEY = 'api-key-hidden-columns'
const COLUMN_SETTINGS_VERSION_KEY = 'api-key-column-settings-version'
const COLUMN_SETTINGS_VERSION = 3
const VERSION_NEW_HIDDEN_COLUMNS: Record<number, string[]> = {
  2: ['last_used_ip'],
  3: ['id']
}

const toggleableColumns = computed(() =>
  allColumns.value.filter((col) => !ALWAYS_VISIBLE_COLUMNS.has(col.key))
)

const hiddenColumns = reactive<Set<string>>(new Set())

const saveColumnsToStorage = () => {
  try {
    localStorage.setItem(HIDDEN_COLUMNS_KEY, JSON.stringify([...hiddenColumns]))
    localStorage.setItem(COLUMN_SETTINGS_VERSION_KEY, String(COLUMN_SETTINGS_VERSION))
  } catch (error) {
    console.error('Failed to save API key table columns:', error)
  }
}

const loadSavedColumns = () => {
  hiddenColumns.clear()
  try {
    const saved = localStorage.getItem(HIDDEN_COLUMNS_KEY)
    if (saved) {
      const parsed = JSON.parse(saved) as string[]
      const validColumnKeys = new Set(allColumns.value.map((col) => col.key))
      parsed
        .filter((key) =>
          typeof key === 'string' &&
          validColumnKeys.has(key) &&
          !ALWAYS_VISIBLE_COLUMNS.has(key)
        )
        .forEach((key) => hiddenColumns.add(key))
      const storedVersion = Number(localStorage.getItem(COLUMN_SETTINGS_VERSION_KEY) ?? '1')
      if (storedVersion < COLUMN_SETTINGS_VERSION) {
        for (let v = storedVersion + 1; v <= COLUMN_SETTINGS_VERSION; v++) {
          for (const key of VERSION_NEW_HIDDEN_COLUMNS[v] ?? []) {
            if (validColumnKeys.has(key) && !ALWAYS_VISIBLE_COLUMNS.has(key)) {
              hiddenColumns.add(key)
            }
          }
        }
        saveColumnsToStorage()
      } else {
        localStorage.setItem(COLUMN_SETTINGS_VERSION_KEY, String(COLUMN_SETTINGS_VERSION))
      }
    } else {
      DEFAULT_HIDDEN_COLUMNS.forEach((key) => hiddenColumns.add(key))
      localStorage.setItem(COLUMN_SETTINGS_VERSION_KEY, String(COLUMN_SETTINGS_VERSION))
    }
  } catch (error) {
    console.error('Failed to load API key table columns:', error)
    DEFAULT_HIDDEN_COLUMNS.forEach((key) => hiddenColumns.add(key))
  }
}

const toggleColumn = (key: string) => {
  if (ALWAYS_VISIBLE_COLUMNS.has(key)) return
  if (hiddenColumns.has(key)) {
    hiddenColumns.delete(key)
  } else {
    hiddenColumns.add(key)
  }
  saveColumnsToStorage()
}

const isColumnVisible = (key: string) => !hiddenColumns.has(key)

const columns = computed<Column[]>(() =>
  allColumns.value.filter((col) => ALWAYS_VISIBLE_COLUMNS.has(col.key) || !hiddenColumns.has(col.key))
)

const apiKeys = ref<ApiKey[]>([])
const selectedIds = ref<number[]>([])
const showBulkEditModal = ref(false)
const selectedApiKeys = computed(() => apiKeys.value.filter((key) => selectedIds.value.includes(key.id)))

const handleSelectionChange = (ids: Array<string | number>) => {
  const visibleIds = new Set(apiKeys.value.map((key) => key.id))
  selectedIds.value = [...new Set(ids.map(Number))].filter((id) => visibleIds.has(id))
}

const handleBulkUpdated = (succeededIds: number[]) => {
  const succeeded = new Set(succeededIds)
  selectedIds.value = selectedIds.value.filter((id) => !succeeded.has(id))
  loadApiKeys()
}

const groups = ref<Group[]>([])
const loading = ref(false)
const submitting = ref(false)
const now = ref(new Date())
let resetTimer: ReturnType<typeof setInterval> | null = null
const usageStats = ref<Record<string, BatchApiKeyUsageStats>>({})
const usageLoading = ref(false)
const userGroupRates = ref<Record<number, number>>({})

const pagination = ref({
  page: 1,
  page_size: getPersistedPageSize(),
  total: 0,
  pages: 0
})
const sortState = ref({
  sort_by: 'created_at',
  sort_order: 'desc' as 'asc' | 'desc'
})

// Filter state
const filterSearch = ref('')
const filterStatus = ref('')
const filterGroupId = ref<string | number>('')
const filterWalletScope = ref<'all' | 'personal' | 'team'>('all')

const walletScopeFilterOptions = computed(() => [
  { value: 'all' as const, label: isEn.value ? 'All Wallets' : '全部钱包' },
  { value: 'personal' as const, label: isEn.value ? 'Personal' : '个人钱包' },
  { value: 'team' as const, label: isEn.value ? 'Team' : '团队钱包' },
])

const isTeamBilledKey = (k: ApiKey) =>
  k.wallet_billing_mode === 'team' ||
  k.wallet_billing_mode === 'team_then_personal' ||
  k.wallet_scope === 'team' ||
  (k.team_id != null && k.team_id > 0)

const displayedApiKeys = computed(() => {
  const list = apiKeys.value || []
  if (filterWalletScope.value === 'all') return list
  return list.filter((k) => {
    const isTeam = isTeamBilledKey(k)
    return filterWalletScope.value === 'team' ? isTeam : !isTeam
  })
})

const showCreateModal = ref(false)
const showEditModal = ref(false)
const showDeleteDialog = ref(false)
const showResetQuotaDialog = ref(false)
const showResetRateLimitDialog = ref(false)
const showUseKeyModal = ref(false)
const showColumnDropdown = ref(false)
const pendingCcsRow = ref<ApiKey | null>(null)
const selectingCodexTransport = computed(() => pendingCcsRow.value?.group?.platform === 'openai')
const ccsClientOptions = computed(() => {
  if (selectingCodexTransport.value) {
    return [
      { clientType: 'codex-http', icon: 'terminal', label: 'codexHttp' },
      { clientType: 'codex-websocket', icon: 'terminal', label: 'codexWebSocket' }
    ] as const
  }
  if (pendingCcsRow.value?.group?.platform === 'composite') {
    // Composite Responses WebSocket only reaches OpenAI/Grok targets, so Codex
    // is imported over HTTP (same as the composite Codex config in UseKeyModal).
    return [
      { clientType: 'claude', icon: 'terminal', label: 'claudeCode' },
      { clientType: 'codex-http', icon: 'terminal', label: 'codexHttp' },
      { clientType: 'gemini', icon: 'sparkles', label: 'geminiCli' }
    ] as const
  }
  return [
    { clientType: 'claude', icon: 'terminal', label: 'claudeCode' },
    { clientType: 'gemini', icon: 'sparkles', label: 'geminiCli' }
  ] as const
})
const selectedKey = ref<ApiKey | null>(null)
const copiedKeyId = ref<number | null>(null)
const copiedPrimaryEndpoint = ref(false)
const groupSelectorKeyId = ref<number | null>(null)

const primaryEndpointUrl = computed(() => {
  const configured = publicSettings.value?.api_base_url?.trim()
  if (configured) {
    return configured.endsWith('/v1') ? configured : `${configured.replace(/\/+$/, '')}/v1`
  }
  if (typeof window !== 'undefined' && window.location?.origin) {
    return `${window.location.origin}/v1`
  }
  return '/v1'
})

const copyPrimaryEndpoint = async () => {
  const ok = await clipboardCopy(primaryEndpointUrl.value)
  if (ok) {
    copiedPrimaryEndpoint.value = true
    window.setTimeout(() => {
      copiedPrimaryEndpoint.value = false
    }, 1800)
  }
}

const keysSummary = computed(() => {
  const list = apiKeys.value || []
  const total = pagination.value.total || list.length
  const active = list.filter((k) => k.status === 'active').length
  const inactive = Math.max(0, list.length - active)
  let todayCost = 0
  let totalCost = 0
  for (const key of list) {
    const stat = usageStats.value?.[key.id]
    if (stat) {
      todayCost += Number(stat.today_actual_cost || 0)
      totalCost += Number(stat.total_actual_cost || 0)
    }
  }
  const groupNames = [...new Set(list.map((k) => k.group?.name).filter((n): n is string => Boolean(n)))]
  const quotaProtectedCount = list.filter((k) => Number(k.quota || 0) > 0).length
  const ipProtectedCount = list.filter((k) => (k.ip_whitelist?.length || 0) > 0 || (k.ip_blacklist?.length || 0) > 0).length
  const teamCount = list.filter((k) => isTeamBilledKey(k)).length
  return {
    total,
    active,
    inactive,
    todayCost,
    totalCost,
    groupCount: groupNames.length,
    groupPreview: groupNames.slice(0, 3).join(' · '),
    quotaProtectedCount,
    ipProtectedCount,
    teamCount,
  }
})
const publicSettings = ref<PublicSettings | null>(null)
const dropdownRef = ref<HTMLElement | null>(null)
const columnDropdownRef = ref<HTMLElement | null>(null)
const dropdownPosition = ref<{ top?: number; bottom?: number; left: number } | null>(null)
const groupButtonRefs = ref<Map<number, HTMLElement>>(new Map())
let abortController: AbortController | null = null

const pricingCurrency = computed(() =>
  pricingCurrencyFromPublicSettings(publicSettings.value ?? appStore.cachedPublicSettings)
)

function pricingCurrencyForGroup(group: Pick<Group, 'subscription_type'> | null | undefined): SettlementCurrency {
  return group?.subscription_type === 'subscription'
    ? 'USD'
    : pricingCurrency.value.settlementCurrency
}

function groupForKey(key: ApiKey | null | undefined): Group | undefined {
  if (!key) return undefined
  return key.group ?? groups.value.find((group) => group.id === key.group_id)
}

function pricingCurrencyForKey(key: ApiKey | null | undefined): SettlementCurrency {
  return pricingCurrencyForGroup(groupForKey(key))
}

function formatKeySettlementAmount(
  key: ApiKey | null | undefined,
  value: number | null | undefined,
  fractionDigits = 2,
): string {
  return formatSettlementAmount(value, pricingCurrencyForKey(key), fractionDigits)
}

function canShowUsageAggregate(key: ApiKey): boolean {
  // CNY wallet keys can span the USD→CNY migration. Subscription-key usage
  // remains USD, so its aggregates remain coherent.
  return pricingCurrencyForKey(key) === 'USD'
}

// Get the currently selected key for group change
const selectedKeyForGroup = computed(() => {
  if (groupSelectorKeyId.value === null) return null
  return apiKeys.value.find((k) => k.id === groupSelectorKeyId.value) || null
})

const setGroupButtonRef = (keyId: number, el: Element | ComponentPublicInstance | null) => {
  if (el instanceof HTMLElement) {
    groupButtonRefs.value.set(keyId, el)
  } else {
    groupButtonRefs.value.delete(keyId)
  }
}

const formData = ref({
  name: '',
  group_id: null as number | null,
  status: 'active' as 'active' | 'inactive',
  wallet_billing_mode: 'personal' as WalletBillingMode,
  team_default_project_id: 0,
  use_custom_key: false,
  custom_key: '',
  enable_ip_restriction: false,
  ip_whitelist: '',
  ip_blacklist: '',
  // Quota settings (empty = unlimited)
  enable_quota: false,
  quota: null as number | null,
  // Rate limit settings
  enable_rate_limit: false,
  rate_limit_5h: null as number | null,
  rate_limit_1d: null as number | null,
  rate_limit_7d: null as number | null,
  enable_expiration: false,
  expiration_preset: '30' as '7' | '30' | '90' | 'custom',
  expiration_date: ''
})

const formGroup = computed(() => {
  const selectedGroup = groups.value.find((group) => group.id === formData.value.group_id)
  if (selectedGroup) return selectedGroup

  return selectedKey.value?.group_id === formData.value.group_id
    ? selectedKey.value.group
    : undefined
})
const formSettlementSymbol = computed(() =>
  settlementCurrencySymbol(pricingCurrencyForGroup(formGroup.value))
)

// 自定义Key验证
const customKeyError = computed(() => {
  if (!formData.value.use_custom_key || !formData.value.custom_key) {
    return ''
  }
  const key = formData.value.custom_key
  if (key.length < 16) {
    return t('keys.customKeyTooShort')
  }
  // 检查字符：只允许字母、数字、下划线、连字符
  if (!/^[a-zA-Z0-9_-]+$/.test(key)) {
    return t('keys.customKeyInvalidChars')
  }
  return ''
})

const statusOptions = computed(() => [
  { value: 'active', label: t('common.active') },
  { value: 'inactive', label: t('common.inactive') }
])

const shouldSubmitEditStatus = (key: ApiKey, status: 'active' | 'inactive') => {
  if (key.status === 'quota_exhausted' || key.status === 'expired') {
    return status === 'active'
  }
  return true
}

// Filter dropdown options
const groupFilterOptions = computed(() => [
  { value: '', label: t('keys.allGroups') },
  { value: 0, label: t('keys.noGroup') },
  ...groups.value.map((g) => ({ value: g.id, label: g.name }))
])

const statusFilterOptions = computed(() => [
  { value: '', label: t('keys.allStatus') },
  { value: 'active', label: t('keys.status.active') },
  { value: 'inactive', label: t('keys.status.inactive') },
  { value: 'quota_exhausted', label: t('keys.status.quota_exhausted') },
  { value: 'expired', label: t('keys.status.expired') }
])

const onFilterChange = () => {
  selectedIds.value = []
  pagination.value.page = 1
  loadApiKeys()
}

const onGroupFilterChange = (value: string | number | boolean | null) => {
  filterGroupId.value = value as string | number
  onFilterChange()
}

const onStatusFilterChange = (value: string | number | boolean | null) => {
  filterStatus.value = value as string
  onFilterChange()
}

// Convert groups to Select options format with rate multiplier and subscription type
const groupOptions = computed(() =>
  groups.value.map((group) => ({
    value: group.id,
    label: group.name,
    description: group.description,
    rate: group.rate_multiplier,
    userRate: userGroupRates.value[group.id] ?? null,
    peakRateEnabled: group.peak_rate_enabled,
    peakStart: group.peak_start,
    peakEnd: group.peak_end,
    peakRateMultiplier: group.peak_rate_multiplier,
    subscriptionType: group.subscription_type,
    platform: group.platform,
    isBundle: Boolean(group.is_bundle),
    bundleCapabilities: group.bundle_capabilities ?? []
  }))
)

const createProvider = ref<KeyGroupCategory>('anthropic')
const createProviderOptions = computed<Array<{ value: KeyGroupCategory; label: string; count: number }>>(() => {
  const base: Array<{ value: KeyGroupCategory; label: string; count: number }> = KEY_GROUP_PROVIDERS.map((value) => ({
    value,
    label: t(`keys.providers.${value}`),
    count: groups.value.filter((group) => getKeyGroupCategory(group.platform, group.is_bundle) === value).length
  }))
  const bundleCount = groups.value.filter((group) => Boolean(group.is_bundle)).length
  if (bundleCount > 0) {
    base.push({
      value: 'bundle',
      label: t('admin.bundles.userKey.providerLabel'),
      count: bundleCount
    })
  }
  return base
})

const formGroupOptions = computed(() => {
  if (showEditModal.value) return groupOptions.value
  return groupOptions.value.filter(
    (group) => getKeyGroupCategory(group.platform, group.isBundle) === createProvider.value
  )
})

const selectCreateProvider = (provider: KeyGroupCategory) => {
  if (createProvider.value === provider) return
  createProvider.value = provider
  formData.value.group_id = null
}

// Also handles groups arriving after the create dialog has already opened.
watch([showCreateModal, createProviderOptions], ([isOpen, providers], [wasOpen]) => {
  if (!isOpen) return
  if (!wasOpen || !providers.some((provider) => provider.value === createProvider.value && provider.count > 0)) {
    selectCreateProvider(providers.find((provider) => provider.count > 0)?.value ?? 'anthropic')
  }
  if (!formGroupOptions.value.some((group) => group.value === formData.value.group_id)) {
    formData.value.group_id = null
  }
})

// Group dropdown search
const groupSearchQuery = ref('')
const filteredGroupOptions = computed(() => {
  const query = groupSearchQuery.value.trim().toLowerCase()
  if (!query) return groupOptions.value
  return groupOptions.value.filter((opt) => {
    return opt.label.toLowerCase().includes(query) ||
      (opt.description && opt.description.toLowerCase().includes(query))
  })
})

const copyToClipboard = async (text: string, keyId: number) => {
  const success = await clipboardCopy(text, t('keys.copied'))
  if (success) {
    copiedKeyId.value = keyId
    setTimeout(() => {
      copiedKeyId.value = null
    }, 800)
  }
}

const isAbortError = (error: unknown) => {
  if (!error || typeof error !== 'object') return false
  const { name, code } = error as { name?: string; code?: string }
  return name === 'AbortError' || code === 'ERR_CANCELED'
}

const loadApiKeys = async (silent: unknown = false) => {
  const isSilent = silent === true
  abortController?.abort()
  const controller = new AbortController()
  abortController = controller
  const { signal } = controller
  if (!isSilent) {
    loading.value = true
    usageStats.value = {}
    usageLoading.value = false
  }
  try {
    // Build filters
    const filters: {
      search?: string
      status?: string
      group_id?: number | string
      sort_by?: string
      sort_order?: 'asc' | 'desc'
    } = {}
    if (filterSearch.value) filters.search = filterSearch.value
    if (filterStatus.value) filters.status = filterStatus.value
    if (filterGroupId.value !== '') filters.group_id = filterGroupId.value
    filters.sort_by = sortState.value.sort_by
    filters.sort_order = sortState.value.sort_order

    const response = await keysAPI.list(pagination.value.page, pagination.value.page_size, filters, {
      signal
    })
    if (signal.aborted) return
    apiKeys.value = response.items
    handleSelectionChange(selectedIds.value)
    pagination.value.total = response.total
    pagination.value.pages = response.pages

    // 用量统计要聚合 30 天的 usage_logs，可能比列表慢很多：不阻塞表格渲染，单独加载
    if (!isSilent) {
      usageLoading.value = response.items.length > 0
      if (response.items.length > 0) {
        void loadUsageStats(response.items.map((k) => k.id), signal)
      }
    }
  } catch (error) {
    if (isAbortError(error)) {
      return
    }
    if (!isSilent) {
      appStore.showError(t('keys.failedToLoad'))
    }
  } finally {
    if (abortController === controller && !isSilent) {
      loading.value = false
    }
  }
}

const loadUsageStats = async (keyIds: number[], signal: AbortSignal) => {
  try {
    const usageResponse = await usageAPI.getDashboardApiKeysUsage(keyIds, { signal })
    if (signal.aborted) return
    usageStats.value = usageResponse.stats
  } catch (e) {
    if (!isAbortError(e)) {
      console.error('Failed to load usage stats:', e)
    }
  } finally {
    if (!signal.aborted) {
      usageLoading.value = false
    }
  }
}

const loadGroups = async () => {
  try {
    groups.value = await userGroupsAPI.getAvailable()
  } catch (error) {
    console.error('Failed to load groups:', error)
  }
}

const loadUserGroupRates = async () => {
  try {
    userGroupRates.value = await userGroupsAPI.getUserGroupRates()
  } catch (error) {
    console.error('Failed to load user group rates:', error)
  }
}

const loadPublicSettings = async () => {
  try {
    publicSettings.value = await authAPI.getPublicSettings()
  } catch (error) {
    console.error('Failed to load public settings:', error)
  }
}

const openUseKeyModal = (key: ApiKey) => {
  selectedKey.value = key
  showUseKeyModal.value = true
}

const closeUseKeyModal = () => {
  showUseKeyModal.value = false
  selectedKey.value = null
}

const handlePageChange = (page: number) => {
  selectedIds.value = []
  pagination.value.page = page
  loadApiKeys()
}

const handlePageSizeChange = (pageSize: number) => {
  selectedIds.value = []
  pagination.value.page_size = pageSize
  pagination.value.page = 1
  loadApiKeys()
}

const handleSort = (key: string, order: 'asc' | 'desc') => {
  selectedIds.value = []
  sortState.value.sort_by = key
  sortState.value.sort_order = order
  pagination.value.page = 1
  loadApiKeys()
}

const activeTeam = ref<Team | null>(null)
const teamProjects = ref<TeamProject[]>([])
const switchingWalletKeyIds = ref<Set<number>>(new Set())
const walletPopoverKeyId = ref<number | null>(null)
const walletPopoverPosition = ref<{ top?: number; bottom?: number; left: number } | null>(null)
const walletPopoverRef = ref<HTMLElement | null>(null)

const isSwitchingWalletKey = (keyId: number): boolean => switchingWalletKeyIds.value.has(keyId)

const selectedKeyForWalletPopover = computed(() => {
  if (walletPopoverKeyId.value === null) return null
  const found = apiKeys.value.find((k) => k.id === walletPopoverKeyId.value) || null
  if (!found || !isTeamWalletMode(resolveKeyWalletMode(found))) return null
  return found
})

const teamWorkspaceWritesEnabled = computed(() =>
  Boolean((publicSettings.value ?? appStore.cachedPublicSettings)?.team_workspace_enabled)
)

const activeTeamProjects = computed(() =>
  teamProjects.value.filter((p) => p.status === 'active')
)

const myTeamWalletEnabled = computed(() => {
  const team = activeTeam.value
  if (!team || team.status !== 'active') return false
  return team.my_wallet_enabled !== false
})

const canUseTeamWalletForKeys = computed(() => {
  const team = activeTeam.value
  if (!team || team.status !== 'active') return false
  if (!teamWorkspaceWritesEnabled.value) return false
  if (!myTeamWalletEnabled.value) return false
  if (team.role === 'owner' || team.role === 'admin' || team.role === 'site_admin') return true
  return Boolean(team.allow_member_create_key)
})

const canSwitchTeamWallet = computed(() =>
  Boolean(activeTeam.value && activeTeam.value.status === 'active' && teamWorkspaceWritesEnabled.value && myTeamWalletEnabled.value)
)

const showWalletPolicySection = computed(() => {
  if (activeTeam.value && activeTeam.value.status === 'active' && teamWorkspaceWritesEnabled.value && myTeamWalletEnabled.value) {
    return true
  }
  return showEditModal.value && (formData.value.wallet_billing_mode !== 'personal' || Boolean(selectedKey.value?.team_id))
})

const isTeamWalletMode = (mode: WalletBillingMode): boolean =>
  mode === 'team' || mode === 'team_then_personal'

const resolveKeyWalletMode = (key: ApiKey): WalletBillingMode => {
  if (
    key.wallet_billing_mode === 'personal' ||
    key.wallet_billing_mode === 'team' ||
    key.wallet_billing_mode === 'team_then_personal'
  ) {
    return key.wallet_billing_mode
  }
  return key.wallet_scope === 'team' || (key.team_id != null && key.team_id > 0) ? 'team' : 'personal'
}

const isFormTeamWallet = computed(() => isTeamWalletMode(formData.value.wallet_billing_mode))
const isFormPersonalFallback = computed(() => formData.value.wallet_billing_mode === 'team_then_personal')

const toggleFormTeamWallet = () => {
  if (isFormTeamWallet.value) {
    formData.value.wallet_billing_mode = 'personal'
    return
  }
  if (!canUseTeamWalletForKeys.value) return
  if (formTeamGroupIneligibleReason.value) {
    appStore.showError(formTeamGroupIneligibleReason.value)
    return
  }
  formData.value.wallet_billing_mode = 'team_then_personal'
}

const toggleFormPersonalFallback = () => {
  if (!isFormTeamWallet.value || !canUseTeamWalletForKeys.value) return
  if (isFormPersonalFallback.value && formTeamGroupIneligibleReason.value) {
    appStore.showError(formTeamGroupIneligibleReason.value)
    return
  }
  formData.value.wallet_billing_mode = isFormPersonalFallback.value ? 'team' : 'team_then_personal'
}

const loadActiveTeamContext = async () => {
  if (typeof teamAPI?.listTeams !== 'function') return
  try {
    const list = await teamAPI.listTeams({ limit: 10 })
    const found = (list || []).find((item) => item.status === 'active') || null
    activeTeam.value = found
    if (found) {
      teamProjects.value = await teamAPI.listProjects(found.id, { limit: 100 }).catch(() => [])
    } else {
      teamProjects.value = []
    }
  } catch {
    activeTeam.value = null
    teamProjects.value = []
  }
}

const closeWalletPopover = () => {
  walletPopoverKeyId.value = null
  walletPopoverPosition.value = null
}

const getTeamGroupIneligibleReasonForGroup = (group: Group | null | undefined): string | null => {
  if (!group) return null
  if (group.subscription_type && group.subscription_type !== 'standard') {
    return isEn.value
      ? 'Subscription groups do not support team wallet billing. Use personal wallet or switch to a standard group.'
      : '当前密钥绑定的是订阅制分组，不支持团队钱包计费（请使用个人钱包或更换为标准分组）。'
  }
  const team = activeTeam.value
  if (team && team.status === 'active') {
    if (group.is_exclusive && Array.isArray(team.exclusive_group_ids) && !team.exclusive_group_ids.includes(group.id)) {
      return isEn.value
        ? 'This exclusive group is not authorized for your team yet. Authorize it in Team Admin before enabling team wallet.'
        : '当前专属分组尚未授权给该团队，无法使用团队钱包（请在管理后台 → 团队管理为团队授权该专属分组）。'
    }
    if (Array.isArray(team.allowed_group_ids) && team.allowed_group_ids.length > 0 && !team.allowed_group_ids.includes(group.id)) {
      return isEn.value
        ? 'This group is outside the team allowed-group list and cannot use team wallet.'
        : '当前分组不在团队允许使用范围内，无法使用团队钱包。'
    }
    if (Array.isArray(team.my_allowed_group_ids) && team.my_allowed_group_ids.length > 0 && !team.my_allowed_group_ids.includes(group.id)) {
      return isEn.value
        ? 'This group is outside your member allowed-group list and cannot use team wallet.'
        : '当前分组不在你的团队成员允许分组范围内，无法使用团队钱包。'
    }
  }
  return null
}

const getTeamGroupIneligibleReason = (key: ApiKey): string | null => {
  const group = key.group || groups.value.find((g) => g.id === key.group_id)
  return getTeamGroupIneligibleReasonForGroup(group)
}

const formTeamGroupIneligibleReason = computed<string | null>(() => {
  const gid = formData.value.group_id
  if (gid === null || gid === undefined) return null
  const group =
    groups.value.find((g) => g.id === gid) ||
    (selectedKey.value?.group?.id === gid ? selectedKey.value.group : null)
  return getTeamGroupIneligibleReasonForGroup(group)
})

const getTeamWalletButtonTitle = (key: ApiKey): string => {
  const mode = resolveKeyWalletMode(key)
  const ineligibleReason = getTeamGroupIneligibleReason(key)
  if (!isTeamWalletMode(mode)) {
    if (!canUseTeamWalletForKeys.value) {
      return isEn.value ? 'Team restricts regular members from enabling team keys' : '当前团队未向普通成员开放团队密钥权限'
    }
    if (ineligibleReason) {
      return ineligibleReason
    }
    return activeTeam.value?.name
      ? (isEn.value ? `Switch to team wallet (${activeTeam.value.name}) with auto personal fallback` : `切至团队钱包（${activeTeam.value.name}，默认开启个人兜底）`)
      : (isEn.value ? 'Switch to team wallet (with personal fallback)' : '切至团队钱包（默认开启个人兜底）')
  }
  if (ineligibleReason) {
    return isEn.value
      ? `Team wallet inactive (bills personal): ${ineligibleReason}`
      : `团队钱包未生效（实际走个人）：${ineligibleReason}`
  }
  if (mode === 'team_then_personal') {
    return isEn.value
      ? 'Team wallet (personal fallback ON) · Click again to adjust fallback'
      : '团队钱包（已开启个人兜底）· 再次点击调整兜底'
  }
  return isEn.value
    ? 'Strict team wallet (personal fallback OFF) · Click again to enable fallback'
    : '仅团队钱包（未开启个人兜底）· 再次点击开启兜底'
}

const handleRowPersonalClick = (key: ApiKey) => {
  closeWalletPopover()
  void switchKeyWalletMode(key, 'personal')
}

const openWalletPopover = (key: ApiKey, triggerEl: HTMLElement | null) => {
  if (walletPopoverKeyId.value === key.id) {
    closeWalletPopover()
    return
  }
  const popoverWidth = 248
  const popoverEstHeight = 148
  if (triggerEl && typeof window !== 'undefined') {
    const rect = triggerEl.getBoundingClientRect()
    const spaceBelow = window.innerHeight - rect.bottom
    const spaceAbove = rect.top
    const idealLeft = rect.right - popoverWidth
    const left = Math.max(8, Math.min(idealLeft, window.innerWidth - popoverWidth - 8))
    if (spaceBelow < popoverEstHeight && spaceAbove > spaceBelow) {
      walletPopoverPosition.value = { bottom: window.innerHeight - rect.top + 6, left }
    } else {
      walletPopoverPosition.value = { top: rect.bottom + 6, left }
    }
  } else {
    walletPopoverPosition.value = { top: 80, left: 16 }
  }
  walletPopoverKeyId.value = key.id
}

const handleRowTeamClick = (key: ApiKey, event?: MouseEvent) => {
  const currentMode = resolveKeyWalletMode(key)
  if (!isTeamWalletMode(currentMode)) {
    if (!canUseTeamWalletForKeys.value) return
    const ineligibleReason = getTeamGroupIneligibleReason(key)
    if (ineligibleReason) {
      closeWalletPopover()
      appStore.showError(ineligibleReason)
      return
    }
    closeWalletPopover()
    void switchKeyWalletMode(key, 'team_then_personal')
    return
  }
  const triggerEl = (event?.currentTarget as HTMLElement | null) ?? null
  openWalletPopover(key, triggerEl)
}

const toggleRowPersonalFallback = (key: ApiKey) => {
  const currentMode = resolveKeyWalletMode(key)
  if (!isTeamWalletMode(currentMode)) return
  const nextMode: WalletBillingMode = currentMode === 'team_then_personal' ? 'team' : 'team_then_personal'
  if (getTeamGroupIneligibleReason(key)) {
    return
  }
  void switchKeyWalletMode(key, nextMode)
}

const patchApiKeyInList = (keyId: number, patch: Partial<ApiKey>) => {
  const idx = apiKeys.value.findIndex((item) => item.id === keyId)
  if (idx === -1) return
  apiKeys.value[idx] = {
    ...apiKeys.value[idx],
    ...patch
  }
}

const switchKeyWalletMode = async (key: ApiKey, mode: WalletBillingMode) => {
  const currentMode = resolveKeyWalletMode(key)
  if (currentMode === mode) return
  const existingIdx = apiKeys.value.findIndex((item) => item.id === key.id)
  const previousSnapshot = existingIdx >= 0 ? { ...apiKeys.value[existingIdx] } : null
  const nextBusy = new Set(switchingWalletKeyIds.value)
  nextBusy.add(key.id)
  switchingWalletKeyIds.value = nextBusy

  // In-place optimistic update so toggling personal/team/fallback never reloads the whole table
  const optimisticPatch: Partial<ApiKey> =
    mode === 'personal'
      ? {
          wallet_billing_mode: 'personal',
          wallet_scope: 'personal',
          team_id: null,
          team_name: '',
          team_default_project_id: null,
          team_binding_status: undefined
        }
      : {
          wallet_billing_mode: mode,
          wallet_scope: 'team',
          team_id: activeTeam.value?.id ?? key.team_id ?? null,
          team_name: activeTeam.value?.name ?? key.team_name ?? ''
        }
  patchApiKeyInList(key.id, optimisticPatch)

  try {
    const updated = await keysAPI.update(key.id, { wallet_billing_mode: mode })
    if (updated && typeof updated === 'object' && ('wallet_billing_mode' in updated || 'wallet_scope' in updated)) {
      patchApiKeyInList(key.id, {
        wallet_billing_mode: updated.wallet_billing_mode ?? mode,
        wallet_scope: updated.wallet_scope ?? (mode === 'personal' ? 'personal' : 'team'),
        team_id: updated.team_id !== undefined ? updated.team_id : optimisticPatch.team_id,
        team_name: updated.team_name !== undefined ? updated.team_name : optimisticPatch.team_name,
        team_default_project_id:
          updated.team_default_project_id !== undefined
            ? updated.team_default_project_id
            : optimisticPatch.team_default_project_id,
        team_binding_status:
          updated.team_binding_status !== undefined
            ? updated.team_binding_status
            : optimisticPatch.team_binding_status,
        updated_at: updated.updated_at ?? key.updated_at
      })
    }
    appStore.showSuccess(
      isEn.value ? 'Billing wallet updated' : '扣费钱包策略已切换，立即生效'
    )
  } catch (error: any) {
    if (previousSnapshot) {
      patchApiKeyInList(key.id, previousSnapshot)
    }
    const msg = error?.response?.data?.message || error?.message || t('keys.failedToSave')
    appStore.showError(msg)
  } finally {
    const afterBusy = new Set(switchingWalletKeyIds.value)
    afterBusy.delete(key.id)
    switchingWalletKeyIds.value = afterBusy
  }
}

const editKey = (key: ApiKey) => {
  selectedKey.value = key
  const hasIPRestriction = (key.ip_whitelist?.length > 0) || (key.ip_blacklist?.length > 0)
  const hasExpiration = !!key.expires_at
  const resolvedMode: WalletBillingMode =
    key.wallet_billing_mode || (key.wallet_scope === 'team' || (key.team_id != null && key.team_id > 0) ? 'team' : 'personal')
  formData.value = {
    name: key.name,
    group_id: key.group_id,
    status: key.status === 'quota_exhausted' || key.status === 'expired' ? 'inactive' : key.status,
    wallet_billing_mode: resolvedMode,
    team_default_project_id: key.team_default_project_id ?? 0,
    use_custom_key: false,
    custom_key: '',
    enable_ip_restriction: hasIPRestriction,
    ip_whitelist: (key.ip_whitelist || []).join('\n'),
    ip_blacklist: (key.ip_blacklist || []).join('\n'),
    enable_quota: key.quota > 0,
    quota: key.quota > 0 ? key.quota : null,
    enable_rate_limit: (key.rate_limit_5h > 0) || (key.rate_limit_1d > 0) || (key.rate_limit_7d > 0),
    rate_limit_5h: key.rate_limit_5h || null,
    rate_limit_1d: key.rate_limit_1d || null,
    rate_limit_7d: key.rate_limit_7d || null,
    enable_expiration: hasExpiration,
    expiration_preset: 'custom',
    expiration_date: key.expires_at ? formatDateTimeLocal(key.expires_at) : ''
  }
  showEditModal.value = true
}

const toggleKeyStatus = async (key: ApiKey) => {
  const newStatus = key.status === 'active' ? 'inactive' : 'active'
  try {
    await keysAPI.toggleStatus(key.id, newStatus)
    appStore.showSuccess(
      newStatus === 'active' ? t('keys.keyEnabledSuccess') : t('keys.keyDisabledSuccess')
    )
    loadApiKeys()
  } catch (error) {
    appStore.showError(t('keys.failedToUpdateStatus'))
  }
}

const openGroupSelector = (key: ApiKey) => {
  if (groupSelectorKeyId.value === key.id) {
    groupSelectorKeyId.value = null
    dropdownPosition.value = null
  } else {
    const buttonEl = groupButtonRefs.value.get(key.id)
    if (buttonEl) {
      const rect = buttonEl.getBoundingClientRect()
      const dropdownEstHeight = 400 // estimated max dropdown height
      const dropdownEstWidth = Math.min(380, window.innerWidth - 16)
      const spaceBelow = window.innerHeight - rect.bottom
      const spaceAbove = rect.top
      // 夹取 left，避免窄屏下浮层超出视口右缘
      const left = Math.max(8, Math.min(rect.left, window.innerWidth - dropdownEstWidth - 8))

      if (spaceBelow < dropdownEstHeight && spaceAbove > spaceBelow) {
        // Not enough space below, pop upward
        dropdownPosition.value = {
          bottom: window.innerHeight - rect.top + 4,
          left
        }
      } else {
        // Default: pop downward
        dropdownPosition.value = {
          top: rect.bottom + 4,
          left
        }
      }
    }
    groupSelectorKeyId.value = key.id
    groupSearchQuery.value = ''
  }
}

const changeGroup = async (key: ApiKey, newGroupId: number | null) => {
  groupSelectorKeyId.value = null
  dropdownPosition.value = null
  if (key.group_id === newGroupId) return

  if (isTeamWalletMode(resolveKeyWalletMode(key)) && newGroupId !== null) {
    const targetGroup = groups.value.find((g) => g.id === newGroupId)
    const ineligibleReason = getTeamGroupIneligibleReasonForGroup(targetGroup)
    if (ineligibleReason) {
      appStore.showError(ineligibleReason)
      return
    }
  }

  try {
    await keysAPI.update(key.id, { group_id: newGroupId })
    appStore.showSuccess(t('keys.groupChangedSuccess'))
    loadApiKeys()
  } catch (error: any) {
    const msg = error?.response?.data?.message || error?.message || t('keys.failedToChangeGroup')
    appStore.showError(msg)
  }
}

const closeGroupSelector = (event: MouseEvent) => {
  const target = event.target as HTMLElement
  // Check if click is inside the dropdown or the trigger button
  if (!target.closest('.group\\/dropdown') && !dropdownRef.value?.contains(target)) {
    groupSelectorKeyId.value = null
    dropdownPosition.value = null
  }
  if (!target.closest('.wallet-switch-cell') && !walletPopoverRef.value?.contains(target)) {
    closeWalletPopover()
  }
  if (columnDropdownRef.value && !columnDropdownRef.value.contains(target)) {
    showColumnDropdown.value = false
  }
}

const handleGlobalKeydown = (event: KeyboardEvent) => {
  if (event.key === 'Escape' && walletPopoverKeyId.value !== null) {
    closeWalletPopover()
  }
}

const confirmDelete = (key: ApiKey) => {
  selectedKey.value = key
  showDeleteDialog.value = true
}

const handleSubmit = async () => {
  // Validate group_id is required
  if (formData.value.group_id === null) {
    appStore.showError(t('keys.groupRequired'))
    return
  }

  if (showWalletPolicySection.value && isFormTeamWallet.value && formTeamGroupIneligibleReason.value) {
    appStore.showError(formTeamGroupIneligibleReason.value)
    return
  }

  // Validate custom key if enabled
  if (!showEditModal.value && formData.value.use_custom_key) {
    if (!formData.value.custom_key) {
      appStore.showError(t('keys.customKeyRequired'))
      return
    }
    if (customKeyError.value) {
      appStore.showError(customKeyError.value)
      return
    }
  }

  // Parse IP lists only if IP restriction is enabled
  const parseIPList = (text: string): string[] =>
    text.split('\n').map(ip => ip.trim()).filter(ip => ip.length > 0)
  const ipWhitelist = formData.value.enable_ip_restriction ? parseIPList(formData.value.ip_whitelist) : []
  const ipBlacklist = formData.value.enable_ip_restriction ? parseIPList(formData.value.ip_blacklist) : []

  // Calculate quota value (null/empty/0 = unlimited, stored as 0)
  const quota = formData.value.quota && formData.value.quota > 0 ? formData.value.quota : 0

  // Calculate expiration
  let expiresInDays: number | undefined
  let expiresAt: string | null | undefined
  if (formData.value.enable_expiration && formData.value.expiration_date) {
    if (!showEditModal.value) {
      // Create mode: calculate days from date
      const expDate = new Date(formData.value.expiration_date)
      const now = new Date()
      const diffDays = Math.ceil((expDate.getTime() - now.getTime()) / (1000 * 60 * 60 * 24))
      expiresInDays = diffDays > 0 ? diffDays : 1
    } else {
      // Edit mode: use custom date directly
      expiresAt = new Date(formData.value.expiration_date).toISOString()
    }
  } else if (showEditModal.value) {
    // Edit mode: if expiration disabled or date cleared, send empty string to clear
    expiresAt = ''
  }

  // Calculate rate limit values (send 0 when toggle is off)
  const rateLimitData = formData.value.enable_rate_limit ? {
    rate_limit_5h: formData.value.rate_limit_5h && formData.value.rate_limit_5h > 0 ? formData.value.rate_limit_5h : 0,
    rate_limit_1d: formData.value.rate_limit_1d && formData.value.rate_limit_1d > 0 ? formData.value.rate_limit_1d : 0,
    rate_limit_7d: formData.value.rate_limit_7d && formData.value.rate_limit_7d > 0 ? formData.value.rate_limit_7d : 0,
  } : { rate_limit_5h: 0, rate_limit_1d: 0, rate_limit_7d: 0 }

  submitting.value = true
  try {
    if (showEditModal.value && selectedKey.value) {
      const updates: UpdateApiKeyRequest = {
        name: formData.value.name,
        group_id: formData.value.group_id,
        ip_whitelist: ipWhitelist,
        ip_blacklist: ipBlacklist,
        quota: quota,
        expires_at: expiresAt,
        rate_limit_5h: rateLimitData.rate_limit_5h,
        rate_limit_1d: rateLimitData.rate_limit_1d,
        rate_limit_7d: rateLimitData.rate_limit_7d,
      }
      if (showWalletPolicySection.value) {
        updates.wallet_billing_mode = formData.value.wallet_billing_mode
        if (formData.value.wallet_billing_mode !== 'personal') {
          updates.team_default_project_id = formData.value.team_default_project_id || 0
        }
      }
      if (shouldSubmitEditStatus(selectedKey.value, formData.value.status)) {
        updates.status = formData.value.status
      }
      await keysAPI.update(selectedKey.value.id, updates)
      appStore.showSuccess(t('keys.keyUpdatedSuccess'))
    } else {
      const customKey = formData.value.use_custom_key ? formData.value.custom_key : undefined
      const walletOptions =
        showWalletPolicySection.value && formData.value.wallet_billing_mode !== 'personal'
          ? {
              wallet_billing_mode: formData.value.wallet_billing_mode,
              team_default_project_id: formData.value.team_default_project_id || null,
            }
          : undefined
      await keysAPI.create(
        formData.value.name,
        formData.value.group_id,
        customKey,
        ipWhitelist,
        ipBlacklist,
        quota,
        expiresInDays,
        rateLimitData,
        undefined,
        walletOptions
      )
      appStore.showSuccess(t('keys.keyCreatedSuccess'))
      // Only advance tour if active, on submit step, and creation succeeded
      if (onboardingStore.isCurrentStep('[data-tour="key-form-submit"]')) {
        onboardingStore.nextStep(500)
      }
    }
    closeModals()
    loadApiKeys()
  } catch (error: any) {
    const errorMsg = error.response?.data?.detail || error.response?.data?.message || t('keys.failedToSave')
    appStore.showError(errorMsg)
    // Don't advance tour on error
  } finally {
    submitting.value = false
  }
}

/**
 * 处理删除 API Key 的操作
 * 优化：错误处理改进，优先显示后端返回的具体错误消息（如权限不足等），
 * 若后端未返回消息则显示默认的国际化文本
 */
const handleDelete = async () => {
  if (!selectedKey.value) return

  try {
    await keysAPI.delete(selectedKey.value.id)
    appStore.showSuccess(t('keys.keyDeletedSuccess'))
    showDeleteDialog.value = false
    loadApiKeys()
  } catch (error: any) {
    // 优先使用后端返回的错误消息，提供更具体的错误信息给用户
    const errorMsg = error?.message || t('keys.failedToDelete')
    appStore.showError(errorMsg)
  }
}

const closeModals = () => {
  showCreateModal.value = false
  showEditModal.value = false
  selectedKey.value = null
  formData.value = {
    name: '',
    group_id: null,
    status: 'active',
    wallet_billing_mode: 'personal',
    team_default_project_id: 0,
    use_custom_key: false,
    custom_key: '',
    enable_ip_restriction: false,
    ip_whitelist: '',
    ip_blacklist: '',
    enable_quota: false,
    quota: null,
    enable_rate_limit: false,
    rate_limit_5h: null,
    rate_limit_1d: null,
    rate_limit_7d: null,
    enable_expiration: false,
    expiration_preset: '30',
    expiration_date: ''
  }
}

// Show reset quota confirmation dialog
const confirmResetQuota = () => {
  showResetQuotaDialog.value = true
}

// Set expiration date based on quick select days
const setExpirationDays = (days: number) => {
  formData.value.expiration_preset = days.toString() as '7' | '30' | '90'
  const expDate = new Date()
  expDate.setDate(expDate.getDate() + days)
  formData.value.expiration_date = formatDateTimeLocal(expDate.toISOString())
}

// Reset quota used for an API key
const resetQuotaUsed = async () => {
  const key = selectedKey.value
  if (!key) return
  showResetQuotaDialog.value = false
  try {
    const updatedKey = await keysAPI.update(key.id, { reset_quota: true })
    appStore.showSuccess(t('keys.quotaResetSuccess'))
    key.quota_used = updatedKey.quota_used
    if (key.status !== updatedKey.status) {
      key.status = updatedKey.status
      if (selectedKey.value?.id === key.id) {
        formData.value.status = updatedKey.status === 'active' ? 'active' : 'inactive'
      }
    }
  } catch (error: any) {
    const errorMsg = error.response?.data?.detail || t('keys.failedToResetQuota')
    appStore.showError(errorMsg)
  }
}

// Show reset rate limit confirmation dialog (from edit modal)
const confirmResetRateLimit = () => {
  showResetRateLimitDialog.value = true
}

// Show reset rate limit confirmation dialog (from table row)
const confirmResetRateLimitFromTable = (row: ApiKey) => {
  selectedKey.value = row
  showResetRateLimitDialog.value = true
}

// Reset rate limit usage for an API key
const resetRateLimitUsage = async () => {
  if (!selectedKey.value) return
  showResetRateLimitDialog.value = false
  try {
    await keysAPI.update(selectedKey.value.id, { reset_rate_limit_usage: true })
    appStore.showSuccess(t('keys.rateLimitResetSuccess'))
    // Refresh key data
    await loadApiKeys()
    // Update the editing key with fresh data
    const refreshedKey = apiKeys.value.find(k => k.id === selectedKey.value!.id)
    if (refreshedKey) {
      selectedKey.value = refreshedKey
    }
  } catch (error: any) {
    const errorMsg = error.response?.data?.detail || t('keys.failedToResetRateLimit')
    appStore.showError(errorMsg)
  }
}

const importToCcswitch = (row: ApiKey) => {
  const platform = row.group?.platform || 'anthropic'

  if (platform === 'antigravity' || platform === 'openai' || platform === 'composite') {
    pendingCcsRow.value = row
    return
  }

  executeCcsImport(row, platform === 'gemini' ? 'gemini' : 'claude')
}

const executeCcsImport = (row: ApiKey, clientType: CcSwitchClientType) => {
  const baseUrl = publicSettings.value?.api_base_url || window.location.origin
  const platform = row.group?.platform || 'anthropic'
  const usageScript = buildCcSwitchUsageScript(pricingCurrencyForKey(row))
  const providerName = resolveCcSwitchProviderName(
    publicSettings.value?.site_name ?? appStore.cachedPublicSettings?.site_name
  )
  const deeplink = buildCcSwitchImportDeeplink({
    baseUrl,
    platform,
    clientType,
    providerName,
    apiKey: row.key,
    usageScript,
    codexModel: (publicSettings.value ?? appStore.cachedPublicSettings)?.ccswitch_codex_model
  })

  try {
    window.open(deeplink, '_self')

    // Check if the protocol handler worked by detecting if we're still focused
    setTimeout(() => {
      if (document.hasFocus()) {
        // Still focused means the protocol handler likely failed
        appStore.showError(t('keys.ccSwitchNotInstalled'))
      }
    }, 100)
  } catch (error) {
    appStore.showError(t('keys.ccSwitchNotInstalled'))
  }
}

const handleCcsClientSelect = (clientType: CcSwitchClientType) => {
  const row = pendingCcsRow.value
  closeCcsClientSelect()
  if (row) executeCcsImport(row, clientType)
}

const closeCcsClientSelect = () => {
  pendingCcsRow.value = null
}

function formatResetTime(resetAt: string | null): string {
  if (!resetAt) return ''
  const diff = new Date(resetAt).getTime() - now.value.getTime()
  if (diff <= 0) return t('keys.resetNow')
  const days = Math.floor(diff / 86400000)
  const hours = Math.floor((diff % 86400000) / 3600000)
  const mins = Math.floor((diff % 3600000) / 60000)
  if (days > 0) return `${days}d ${hours}h`
  if (hours > 0) return `${hours}h ${mins}m`
  return `${mins}m`
}

onMounted(() => {
  loadSavedColumns()
  loadApiKeys()
  loadGroups()
  loadUserGroupRates()
  loadPublicSettings()
  void loadActiveTeamContext().then(() => {
    if (typeof window === 'undefined') return
    const params = new URLSearchParams(window.location.search)
    const qCreate = params.get('create')
    const qWallet = params.get('wallet') || ''
    if (qCreate === '1' || qCreate === 'true') {
      if ((qWallet === 'team' || qWallet === 'team_then_personal') && canUseTeamWalletForKeys.value) {
        formData.value.wallet_billing_mode = qWallet
      }
      showCreateModal.value = true
    }
  })
  document.addEventListener('click', closeGroupSelector)
  document.addEventListener('keydown', handleGlobalKeydown)
  resetTimer = setInterval(() => { now.value = new Date() }, 60000)
})

onUnmounted(() => {
  document.removeEventListener('click', closeGroupSelector)
  document.removeEventListener('keydown', handleGlobalKeydown)
  if (resetTimer) clearInterval(resetTimer)
})

useLocaleChange(() => {
  void loadApiKeys(true)
  void loadGroups()
})
</script>
