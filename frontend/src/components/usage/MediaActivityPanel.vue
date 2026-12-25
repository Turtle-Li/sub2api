<template>
  <div
    :class="mode === 'admin' ? 'space-y-4 p-4 sm:p-5' : 'space-y-5'"
    data-testid="media-activity-panel"
  >
    <!-- Frameless Masthead KPI (Aligned with UserUsageStatsCards.vue) -->
    <div
      class="flex flex-col justify-between gap-4 border-b border-gray-200/80 pb-5 dark:border-white/[0.08] lg:flex-row lg:items-end"
    >
      <div class="min-w-0">
        <div class="flex flex-wrap items-center gap-2.5">
          <span class="text-xs font-medium text-gray-500 dark:text-zinc-400">
            {{ isEn ? 'Total Charged' : '累计实扣' }}
          </span>
          <span
            v-if="!statsLoading && stats && !stats.degraded && stats.total_requests > 0"
            class="rounded-full border px-2 py-0.5 font-mono text-[10.5px] font-medium"
            :class="
              (stats.failed_count || 0) + (stats.review_count || 0) > 0
                ? 'border-rose-500/25 bg-rose-500/12 text-rose-600 dark:text-rose-300'
                : 'border-emerald-500/25 bg-emerald-500/12 text-emerald-600 dark:text-emerald-300'
            "
          >
            <template v-if="(stats.failed_count || 0) + (stats.review_count || 0) > 0">
              {{
                isEn
                  ? `${stats.failed_count} failed · ${stats.review_count} review`
                  : `${stats.failed_count} 失败 · ${stats.review_count} 待复核`
              }}
            </template>
            <template v-else>
              {{ isEn ? 'All healthy' : '全部正常' }} · {{ (stats.success_rate ?? 0).toFixed(1) }}%
            </template>
          </span>
        </div>

        <div class="mt-2 flex flex-wrap items-baseline gap-3">
          <p class="font-mono text-4xl font-bold leading-none tracking-tight tabular-nums text-gray-900 dark:text-white">
            {{ statsLoading ? '…' : stats?.degraded ? '—' : formatMoney(stats?.total_charged ?? 0, displayCurrency) }}
          </p>
          <span class="text-xs text-gray-400 dark:text-zinc-500">
            {{ activeWindowLabel }}
          </span>
        </div>
      </div>

      <!-- Inline Secondary Metrics separated by hairlines -->
      <div class="flex flex-wrap items-center gap-x-6 gap-y-2 text-xs">
        <div>
          <span class="text-gray-400 dark:text-zinc-500">{{ isEn ? 'Total Calls' : '总调用次数' }}</span>
          <p class="mt-0.5 font-mono text-sm font-semibold tabular-nums text-gray-900 dark:text-zinc-100">
            {{ statsLoading ? '…' : stats?.degraded ? '—' : (stats?.total_requests ?? 0).toLocaleString() }}
            <span
              v-if="!statsLoading && !stats?.degraded && (stats?.in_progress_count ?? 0) > 0"
              class="ml-1 text-[11px] font-normal text-amber-600 dark:text-amber-300"
            >
              · {{ stats?.in_progress_count }} {{ isEn ? 'active' : '进行中' }}
            </span>
          </p>
        </div>

        <div class="hidden h-7 w-px bg-gray-200 dark:bg-white/[0.08] sm:block"></div>

        <div>
          <span class="text-gray-400 dark:text-zinc-500">{{ isEn ? 'Success Rate' : '成功率' }}</span>
          <p class="mt-0.5 font-mono text-sm font-semibold tabular-nums text-emerald-600 dark:text-emerald-400">
            {{ statsLoading ? '…' : stats?.degraded ? '—' : `${(stats?.success_rate ?? 0).toFixed(1)}%` }}
          </p>
        </div>

        <div class="hidden h-7 w-px bg-gray-200 dark:bg-white/[0.08] sm:block"></div>

        <div>
          <span class="text-gray-400 dark:text-zinc-500">{{ isEn ? 'Failed / Review' : '失败 · 待复核' }}</span>
          <p
            class="mt-0.5 font-mono text-sm font-semibold tabular-nums"
            :class="
              !statsLoading && !stats?.degraded && ((stats?.failed_count ?? 0) > 0 || (stats?.review_count ?? 0) > 0)
                ? 'text-rose-600 dark:text-rose-400'
                : 'text-gray-900 dark:text-zinc-100'
            "
          >
            {{
              statsLoading
                ? '…'
                : stats?.degraded
                  ? '—'
                  : `${stats?.failed_count ?? 0} / ${stats?.review_count ?? 0}`
            }}
          </p>
        </div>

        <div class="hidden h-7 w-px bg-gray-200 dark:bg-white/[0.08] sm:block"></div>

        <div>
          <span class="text-gray-400 dark:text-zinc-500">{{ isEn ? 'Avg Latency' : '平均耗时' }}</span>
          <p class="mt-0.5 font-mono text-sm font-semibold tabular-nums text-emerald-600 dark:text-emerald-400">
            {{ statsLoading ? '…' : stats?.degraded ? '—' : formatDuration(stats?.avg_duration_ms ?? 0) }}
          </p>
        </div>
      </div>
    </div>

    <!-- Graceful Stats Degradation Notice -->
    <div
      v-if="stats?.degraded"
      class="rounded-xl border border-amber-300/60 bg-amber-50/80 px-3.5 py-2.5 text-xs text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-200"
    >
      {{
        isEn
          ? 'Aggregate stats are temporarily unavailable; the activity stream below remains fully operational.'
          : '汇总统计暂不可用（已自动降级），下方调用记录列表仍可正常查看与排查。'
      }}
    </div>

    <!-- Toolbar Row: Window Presets + Failures Quick Toggle + Actions -->
    <div class="space-y-2.5">
      <div class="flex flex-wrap items-center justify-between gap-2.5">
        <div class="flex flex-wrap items-center gap-2">
          <!-- Bounded time window presets (max 30d) -->
          <div
            class="inline-flex items-center rounded-full border border-gray-200 bg-white p-0.5 text-xs dark:border-white/10 dark:bg-white/[0.04]"
          >
            <button
              v-for="preset in windowPresets"
              :key="preset.key"
              type="button"
              class="rounded-full px-3 py-1 font-medium transition-colors"
              :class="
                windowKey === preset.key
                  ? 'bg-gray-900 text-white dark:bg-white dark:text-zinc-950'
                  : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'
              "
              @click="selectWindow(preset.key)"
            >
              {{ preset.label }}
            </button>
          </div>

          <!-- One-click failures & review quick pill -->
          <button
            type="button"
            class="rounded-full border px-3 py-1 text-xs font-medium transition-colors"
            :class="
              filters.status === 'failures'
                ? 'border-rose-500/40 bg-rose-500/12 text-rose-600 dark:text-rose-300'
                : 'border-gray-200 bg-white text-gray-600 hover:border-gray-300 hover:text-gray-900 dark:border-white/10 dark:bg-white/[0.04] dark:text-zinc-300 dark:hover:border-white/20 dark:hover:text-white'
            "
            @click="toggleFailuresOnly"
          >
            {{ isEn ? 'Failures & Review' : '仅看异常' }}
          </button>

          <!-- Wallet scope filter pill group -->
          <div
            class="inline-flex items-center rounded-full border border-gray-200 bg-white p-0.5 text-xs dark:border-white/10 dark:bg-white/[0.04]"
            role="group"
            :aria-label="isEn ? 'Wallet scope filter' : '钱包维度筛选'"
          >
            <button
              v-for="opt in walletScopeOptions"
              :key="opt.value || 'all'"
              type="button"
              :data-testid="`media-wallet-scope-${opt.value || 'all'}`"
              class="rounded-full px-2.5 py-1 font-medium transition-colors"
              :class="
                filters.walletScope === opt.value
                  ? 'bg-violet-600 text-white shadow-sm dark:bg-violet-500 dark:text-white'
                  : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'
              "
              @click="selectWalletScope(opt.value)"
            >
              {{ opt.label }}
            </button>
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <button
            v-if="hasActiveFilters"
            type="button"
            class="btn btn-secondary btn-sm rounded-full px-3 text-xs"
            @click="resetFilters"
          >
            {{ isEn ? 'Reset' : '重置筛选' }}
          </button>
          <button
            type="button"
            class="btn btn-secondary btn-sm rounded-full px-3 text-xs"
            :disabled="loading"
            @click="reloadAll"
          >
            {{ loading ? (isEn ? 'Refreshing…' : '刷新中…') : (isEn ? 'Refresh' : '刷新') }}
          </button>
        </div>
      </div>

      <!-- Structured Filter Controls (Consistent with UsageView Select inputs) -->
      <div
        class="grid grid-cols-1 gap-2.5"
        :class="mode === 'admin' ? 'sm:grid-cols-2 lg:grid-cols-5' : 'sm:grid-cols-3'"
      >
        <div data-testid="media-activity-op-filter">
          <Select
            v-model="filters.operation"
            :options="operationOptions"
            :placeholder="isEn ? 'All Capabilities' : '全部能力'"
            @change="reloadAll"
          />
        </div>

        <div data-testid="media-activity-status-filter">
          <Select
            v-model="filters.status"
            :options="statusOptions"
            :placeholder="isEn ? 'All Statuses' : '全部状态'"
            @change="reloadAll"
          />
        </div>

        <div>
          <Select
            v-model="filters.source"
            :options="sourceOptions"
            :placeholder="isEn ? 'All Sources' : '全部来源'"
            @change="reloadAll"
          />
        </div>

        <template v-if="mode === 'admin'">
          <input
            v-model.trim="filters.userId"
            type="number"
            min="1"
            class="input text-xs"
            :placeholder="isEn ? 'Filter by User ID…' : '按用户 ID 筛选…'"
            @keyup.enter="reloadAll"
          />
          <input
            v-model.trim="filters.errorCode"
            type="text"
            class="input text-xs"
            :placeholder="isEn ? 'Filter by Error Code…' : '按错误码筛选…'"
            @keyup.enter="reloadAll"
          />
        </template>
      </div>
    </div>

    <!-- Top Error Codes Quick Chips (Admin view) -->
    <div
      v-if="mode === 'admin' && stats && stats.top_error_codes?.length > 0"
      class="flex flex-wrap items-center gap-1.5 text-xs"
    >
      <span class="text-gray-500 dark:text-zinc-400">{{ isEn ? 'Top Errors:' : '高频错误：' }}</span>
      <button
        v-for="errItem in stats.top_error_codes"
        :key="errItem.error_code"
        type="button"
        class="inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 font-mono text-[11px] transition-colors"
        :class="
          filters.errorCode === errItem.error_code
            ? 'border-rose-500/50 bg-rose-500/15 text-rose-600 dark:text-rose-300'
            : 'border-gray-200 bg-white text-gray-600 hover:border-rose-300 dark:border-white/10 dark:bg-white/[0.04] dark:text-zinc-300'
        "
        @click="toggleErrorCodeFilter(errItem.error_code)"
      >
        <span>{{ errItem.error_code }}</span>
        <span class="opacity-70">×{{ errItem.count }}</span>
      </button>
    </div>

    <!-- Error Banner -->
    <div
      v-if="loadError"
      class="rounded-xl border border-rose-300/70 bg-rose-50/90 px-3.5 py-2.5 text-xs text-rose-700 dark:border-rose-500/30 dark:bg-rose-500/10 dark:text-rose-200"
    >
      {{ loadError }}
    </div>

    <!-- On-demand Audio Preview Strip (User view) -->
    <div
      v-if="audioPlayerUrl"
      class="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-emerald-500/25 bg-emerald-500/[0.08] px-4 py-3 text-xs"
    >
      <div class="flex items-center gap-2 font-medium text-emerald-700 dark:text-emerald-300">
        <span class="inline-block h-2 w-2 rounded-full bg-emerald-500"></span>
        <span>{{ isEn ? 'Audio Preview' : '音频试听' }}</span>
        <span v-if="mode === 'admin'" class="font-mono text-[11px] opacity-75">{{ playingId }}</span>
      </div>
      <div class="flex flex-wrap items-center gap-3">
        <audio :src="audioPlayerUrl" controls autoplay class="h-8 max-w-[320px]" />
        <button
          type="button"
          class="rounded-full border border-emerald-500/25 px-2.5 py-1 text-[11px] font-medium text-emerald-700 hover:bg-emerald-500/15 dark:text-emerald-300"
          @click="closeAudioPlayer"
        >
          {{ isEn ? 'Close' : '关闭' }}
        </button>
      </div>
    </div>

    <!-- Full-Width Structured Activity Stream + Inline Accordion Inspector (Zero Horizontal Scroll) -->
    <div class="overflow-hidden rounded-2xl border border-gray-200/80 bg-white dark:border-white/[0.08] dark:bg-white/[0.02]">
      <!-- Desktop Column Header -->
      <div
        class="hidden border-b border-gray-100 bg-gray-50/70 px-4 py-2.5 text-[11px] font-medium text-gray-500 dark:border-white/[0.06] dark:bg-white/[0.02] dark:text-zinc-400 lg:grid lg:items-center lg:gap-3"
        :class="
          mode === 'admin'
            ? 'lg:grid-cols-[minmax(0,2.3fr)_minmax(0,2.3fr)_minmax(0,1.5fr)_minmax(0,1.4fr)_minmax(0,2.4fr)_minmax(0,1.5fr)_minmax(0,1.3fr)_20px]'
            : 'lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)_minmax(0,3fr)_minmax(0,2fr)_minmax(0,2fr)_20px]'
        "
      >
        <template v-if="mode === 'admin'">
          <div>{{ isEn ? 'Capability / Model' : '能力 / 模型' }}</div>
          <div>{{ isEn ? 'Specs / Output' : '规格 / 产出' }}</div>
          <div>{{ isEn ? 'User / Wallet' : '用户 / 钱包' }}</div>
          <div>{{ isEn ? 'Source / Device' : '来源 / 设备' }}</div>
          <div>{{ isEn ? 'Status / Task Ref' : '状态 / 摘要与单号' }}</div>
          <div class="text-right">{{ isEn ? 'Billing / Latency' : '扣费 / 耗时' }}</div>
          <div class="text-right">{{ isEn ? 'Time' : '起止时间' }}</div>
          <div aria-hidden="true"></div>
        </template>
        <template v-else>
          <div>{{ isEn ? 'Capability / Model' : '能力 / 模型' }}</div>
          <div>{{ isEn ? 'Source' : '来源' }}</div>
          <div>{{ isEn ? 'Status / Summary' : '状态与摘要' }}</div>
          <div class="text-right">{{ isEn ? 'Billing / Latency' : '扣费 / 耗时' }}</div>
          <div class="text-right">{{ isEn ? 'Time / Actions' : '时间与操作' }}</div>
          <div aria-hidden="true"></div>
        </template>
      </div>

      <!-- Loading State -->
      <div v-if="loading && items.length === 0" class="px-4 py-14 text-center text-xs text-gray-400 dark:text-zinc-500">
        {{ isEn ? 'Loading activity logs…' : '正在加载调用记录…' }}
      </div>

      <!-- Empty State -->
      <div v-else-if="items.length === 0" class="px-4 py-14 text-center">
        <p class="text-sm font-medium text-gray-700 dark:text-zinc-300">
          {{ isEn ? 'No CLI or media activity found' : '当前范围内暂无创作或 CLI 调用记录' }}
        </p>
        <p class="mt-1 text-xs text-gray-400 dark:text-zinc-500">
          {{
            isEn
              ? 'Try expanding the time window or clearing active filters.'
              : '可尝试扩大时间范围或重置筛选条件；历史提交前拒绝仅自记录启用日起保留。'
          }}
        </p>
      </div>

      <!-- Activity Rows -->
      <div v-else class="divide-y divide-gray-100 dark:divide-white/[0.06]">
        <div v-for="item in items" :key="rowKey(item)">
          <!-- Main Scan Row -->
          <div
            role="button"
            tabindex="0"
            :aria-expanded="isExpanded(item)"
            class="group cursor-pointer px-4 py-3 text-xs transition-colors"
            :class="
              isExpanded(item)
                ? 'bg-violet-50/45 dark:bg-violet-500/[0.07]'
                : 'hover:bg-gray-50/80 dark:hover:bg-white/[0.03]'
            "
            @click="toggleExpand(item)"
            @keydown.enter.prevent="toggleExpand(item)"
            @keydown.space.prevent="toggleExpand(item)"
          >
            <!-- Desktop Balanced Grid (Shares exact column tracks with header & user expanded row) -->
            <div
              class="hidden lg:grid lg:items-center lg:gap-3"
              :class="
                mode === 'admin'
                  ? 'lg:grid-cols-[minmax(0,2.3fr)_minmax(0,2.3fr)_minmax(0,1.5fr)_minmax(0,1.4fr)_minmax(0,2.4fr)_minmax(0,1.5fr)_minmax(0,1.3fr)_20px]'
                  : 'lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)_minmax(0,3fr)_minmax(0,2fr)_minmax(0,2fr)_20px]'
              "
            >
              <!-- Capability & Model -->
              <div class="min-w-0">
                <div class="flex items-start gap-2.5">
                  <span
                    class="mt-0.5 inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-lg ring-1 ring-inset"
                    :class="opIconBoxClass(item.operation_label)"
                    :data-testid="`media-op-icon-${item.operation_label}`"
                    aria-hidden="true"
                  >
                    <!-- Image -->
                    <svg v-if="item.operation_label === 'image'" class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9">
                      <rect x="3" y="4" width="18" height="16" rx="2.5" />
                      <circle cx="8.5" cy="9.5" r="1.5" />
                      <path stroke-linecap="round" stroke-linejoin="round" d="m21 15-4.5-4.5a1.5 1.5 0 0 0-2.1 0L7 18" />
                    </svg>
                    <svg v-else-if="item.operation_label === 'digital_human'" class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round">
                      <circle cx="12" cy="9" r="4" />
                      <path d="M5 21a7 7 0 0 1 14 0M2 8V3h5m10 0h5v5" />
                    </svg>
                    <!-- Video -->
                    <svg v-else-if="item.operation_label === 'video'" class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9">
                      <rect x="3" y="6" width="13" height="12" rx="2" />
                      <path stroke-linecap="round" stroke-linejoin="round" d="m16 10 5-3v10l-5-3" />
                    </svg>
                    <!-- TTS -->
                    <svg v-else-if="item.operation_label === 'tts'" class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9">
                      <path stroke-linecap="round" stroke-linejoin="round" d="M12 4a3 3 0 0 0-3 3v5a3 3 0 1 0 6 0V7a3 3 0 0 0-3-3Z" />
                      <path stroke-linecap="round" stroke-linejoin="round" d="M6 11a6 6 0 0 0 12 0M12 17v3m-3 0h6" />
                    </svg>
                    <!-- BGM -->
                    <svg v-else-if="item.operation_label === 'bgm'" class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9">
                      <path stroke-linecap="round" stroke-linejoin="round" d="M9 18V6l11-2v12" />
                      <circle cx="6.5" cy="18" r="2.5" />
                      <circle cx="17.5" cy="16" r="2.5" />
                    </svg>
                    <!-- Voice Clone -->
                    <svg v-else-if="item.operation_label === 'voice_enroll'" class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9">
                      <path stroke-linecap="round" d="M4 12v0M8 8v8M12 5v14M16 9v6M20 12v0" />
                    </svg>
                    <!-- AI Director / Default -->
                    <svg v-else class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9">
                      <path stroke-linecap="round" stroke-linejoin="round" d="M4 9h16v9a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V9Zm0 0 2-5h12l2 5M9.5 4 8 9m6.5-5L13 9" />
                    </svg>
                  </span>
                  <div class="min-w-0 flex-1">
                    <div
                      v-if="mode === 'user'"
                      class="grid items-center gap-2"
                      :class="isEn ? 'grid-cols-[84px_minmax(0,1fr)]' : 'grid-cols-[64px_minmax(0,1fr)]'"
                    >
                      <span
                        class="truncate font-semibold text-gray-900 dark:text-white"
                        :title="opDisplay(item.operation_label)"
                      >
                        {{ opDisplay(item.operation_label) }}
                      </span>
                      <div class="min-w-0">
                        <WalletScopeBadge
                          :scope="item.wallet_scope"
                          :team-id="item.team_id"
                          :team-name="item.team_name"
                          :fallback="Boolean(item.meta?.personal_fallback)"
                          size="xs"
                        />
                      </div>
                    </div>
                    <div v-else class="flex items-center gap-1.5">
                      <span class="truncate font-semibold text-gray-900 dark:text-white">
                        {{ opDisplay(item.operation_label) }}
                      </span>
                    </div>
                    <div
                      v-if="mode === 'user' && primaryMetaChips(item).length > 0"
                      class="mt-0.5 grid grid-cols-[124px_minmax(0,1fr)] items-center gap-2"
                    >
                      <span
                        class="min-w-0 truncate font-mono text-[11px] text-gray-500 dark:text-zinc-400"
                        :title="item.model || undefined"
                      >
                        {{ item.model || '—' }}
                      </span>
                      <div class="flex min-w-0 flex-nowrap items-center gap-1 overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
                        <span
                          v-for="chip in primaryMetaChips(item)"
                          :key="chip.key"
                          :data-testid="`media-meta-chip-${item.id}-${chip.key}`"
                          class="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium"
                          :class="chip.tone"
                        >
                          {{ chip.label }}
                        </span>
                      </div>
                    </div>
                    <p
                      v-else
                      class="mt-0.5 truncate font-mono text-[11px] text-gray-600 dark:text-zinc-300"
                      :title="item.model || undefined"
                    >
                      {{ item.model || '—' }}
                    </p>
                  </div>
                </div>
              </div>

              <!-- Specs & Output Summary (Admin dedicated exposed column) -->
              <div v-if="mode === 'admin'" class="min-w-0" data-testid="media-admin-specs-col">
                <DigitalHumanDispatch v-if="resolvedItem(item).digital_human_dispatch" compact :data="resolvedItem(item).digital_human_dispatch!" :is-en="isEn" />
                <div
                  v-if="adminSpecChips(item).length > 0"
                  class="flex flex-wrap items-center gap-1"
                >
                  <span
                    v-for="chip in adminSpecChips(item)"
                    :key="chip.key"
                    :data-testid="`media-meta-chip-${item.id}-${chip.key}`"
                    class="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium"
                    :class="chip.tone"
                  >
                    {{ chip.label }}
                  </span>
                </div>
                <p
                  class="truncate text-[11px] text-gray-500 dark:text-zinc-400"
                  :class="adminSpecChips(item).length > 0 ? 'mt-0.5' : ''"
                  :title="adminSpecSecondary(item)"
                >
                  {{ adminSpecSecondary(item) }}
                </p>
              </div>

              <!-- User & Wallet (Admin only) -->
              <div v-if="mode === 'admin'" class="min-w-0">
                <button
                  type="button"
                  class="max-w-full truncate text-left font-medium text-gray-900 hover:text-violet-600 hover:underline dark:text-white dark:hover:text-violet-300"
                  @click.stop="filterByUser(item.user_id)"
                >
                  {{ item.username || item.user_email || `#${item.user_id}` }}
                </button>
                <div class="mt-0.5 flex flex-wrap items-center gap-1.5 font-mono text-[10.5px] text-gray-400 dark:text-zinc-500">
                  <span>ID {{ item.user_id }}</span>
                  <span
                    v-if="item.team_id"
                    class="rounded-md bg-violet-500/12 px-1.5 py-0.5 font-sans text-[10px] font-medium text-violet-700 dark:text-violet-300"
                  >
                    {{ isEn ? `Team #${item.team_id}` : `团队扣费 #${item.team_id}` }}
                  </span>
                  <span
                    v-else
                    class="rounded-md bg-gray-100 px-1.5 py-0.5 font-sans text-[10px] font-medium text-gray-500 dark:bg-white/[0.06] dark:text-zinc-400"
                  >
                    {{ isEn ? 'Personal' : '个人钱包' }}
                  </span>
                </div>
              </div>

              <!-- Source & Device -->
              <div class="min-w-0">
                <div class="flex items-center gap-1.5">
                  <span
                    class="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[10.5px] font-medium"
                    :class="sourcePillClass(item.source_label)"
                  >
                    <!-- CLI Terminal Icon -->
                    <svg v-if="item.source_label === 'cli'" class="h-3 w-3 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
                      <path stroke-linecap="round" stroke-linejoin="round" d="m5 8 4 4-4 4m6 0h8" />
                    </svg>
                    <!-- Canvas Icon -->
                    <svg v-else-if="item.source_label === 'canvas'" class="h-3 w-3 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" aria-hidden="true">
                      <rect x="3" y="4" width="7" height="7" rx="1.5" />
                      <rect x="14" y="13" width="7" height="7" rx="1.5" />
                      <path stroke-linecap="round" d="M10 7.5h3.5a2 2 0 0 1 2 2V13" />
                    </svg>
                    <!-- Web Studio Icon -->
                    <svg v-else class="h-3 w-3 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" aria-hidden="true">
                      <rect x="3" y="4" width="18" height="16" rx="2" />
                      <path stroke-linecap="round" d="M3 9h18" />
                    </svg>
                    <span>{{ sourceDisplay(item.source_label) }}</span>
                  </span>
                </div>
                <p
                  v-if="mode === 'admin'"
                  class="mt-0.5 truncate text-[11px] text-gray-400 dark:text-zinc-500"
                  :title="item.device_name || userOriginPrimary(item)"
                >
                  {{ item.device_name || userOriginPrimary(item) }}
                </p>
              </div>

              <!-- Status & Summary / Task Ref -->
              <div class="min-w-0">
                <div class="flex flex-wrap items-center gap-1.5">
                  <span
                    class="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[10.5px] font-medium"
                    :class="statusBadgeClass(item.status_label)"
                  >
                    <span
                      v-if="item.status_label === 'in_progress'"
                      class="h-1.5 w-1.5 animate-pulse rounded-full bg-current"
                      aria-hidden="true"
                    />
                    <svg v-else-if="item.status_label === 'succeeded'" class="h-3 w-3 shrink-0" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="2.2" aria-hidden="true">
                      <path stroke-linecap="round" stroke-linejoin="round" d="m4.5 10.5 3.5 3.5 7.5-8" />
                    </svg>
                    <svg v-else-if="item.status_label === 'failed'" class="h-3 w-3 shrink-0" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="2.2" aria-hidden="true">
                      <path stroke-linecap="round" stroke-linejoin="round" d="m6 6 8 8m0-8-8 8" />
                    </svg>
                    <svg v-else class="h-3 w-3 shrink-0" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
                      <circle cx="10" cy="10" r="6.5" />
                      <path stroke-linecap="round" d="M10 6.5V10l2.5 1.5" />
                    </svg>
                    <span>{{ statusDisplay(item.status_label) }}</span>
                  </span>
                  <span v-if="mode === 'admin' && item.http_status >= 400" class="font-mono text-[10.5px] text-rose-600 dark:text-rose-400">
                    HTTP {{ item.http_status }}
                  </span>
                  <span
                    v-if="item.repeat_count > 1"
                    class="rounded-md bg-amber-500/12 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-amber-700 dark:text-amber-300"
                  >
                    ×{{ item.repeat_count }}
                  </span>
                  <span
                    v-if="mode === 'admin' && item.refund_label === 'full'"
                    class="rounded-md bg-emerald-500/12 px-1.5 py-0.5 text-[10px] font-medium text-emerald-700 dark:text-emerald-300"
                  >
                    {{ isEn ? 'Refunded' : '已全退' }}
                  </span>
                  <span
                    v-else-if="mode === 'admin' && item.refund_label === 'partial'"
                    class="rounded-md bg-amber-500/12 px-1.5 py-0.5 text-[10px] font-medium text-amber-700 dark:text-amber-300"
                  >
                    {{ isEn ? 'Partial refund' : '部分退' }}
                  </span>
                </div>
                <p
                  v-if="mode === 'admin' ? (item.error_code || item.error_detail) : item.user_error_hint"
                  class="mt-0.5 truncate text-[11px] text-rose-600/90 dark:text-rose-300/90"
                  :title="mode === 'admin' ? item.error_detail || item.error_code : item.user_error_hint"
                >
                  <template v-if="mode === 'admin'">
                    <span class="font-mono">{{ item.error_code }}</span>
                    <span v-if="item.error_detail"> · {{ item.error_detail }}</span>
                  </template>
                  <template v-else>
                    {{ item.user_error_hint }}
                  </template>
                </p>
                <!-- Admin Healthy Row: Exposed Quick-Copy Resource / Task ID (zero dead space) -->
                <div
                  v-else-if="mode === 'admin'"
                  class="mt-0.5 flex min-w-0 items-center gap-1.5 text-[11px] text-gray-500 dark:text-zinc-400"
                >
                  <button
                    v-if="item.resource_id"
                    type="button"
                    data-testid="media-admin-inline-ref"
                    class="inline-flex min-w-0 max-w-full items-center gap-1 rounded px-1 py-0.5 -ml-1 font-mono text-[10.5px] text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-zinc-400 dark:hover:bg-white/[0.08] dark:hover:text-white"
                    :title="item.resource_id"
                    @click.stop="copyText(item.resource_id, `row-ref-${rowKey(item)}`)"
                  >
                    <span class="truncate">{{ compactId(item.resource_id) }}</span>
                    <span class="shrink-0 font-sans text-[10px] text-violet-600 dark:text-violet-300">
                      {{ copiedKey === `row-ref-${rowKey(item)}` ? (isEn ? 'Copied' : '已复制') : (isEn ? 'Copy' : '复制单号') }}
                    </span>
                  </button>
                  <span v-else class="truncate text-[11px] text-gray-400 dark:text-zinc-500">
                    {{ userOutputSummary(item) }}
                  </span>
                </div>
                <!-- User Healthy Row: Compact Output Summary -->
                <p
                  v-else
                  class="mt-0.5 truncate text-[11px] text-gray-500 dark:text-zinc-400"
                  :title="userRowStatusSummary(item)"
                >
                  {{ userRowStatusSummary(item) }}
                </p>
              </div>

              <!-- Billing & Latency -->
              <div class="text-right font-mono tabular-nums">
                <div v-if="item.charged_amount !== undefined && item.charged_amount !== null" class="font-semibold text-gray-900 dark:text-white">
                  {{ formatMoney(item.charged_amount, item.currency) }}
                </div>
                <div v-else-if="item.hold_amount !== undefined && item.hold_amount !== null" class="text-amber-600 dark:text-amber-300">
                  {{ isEn ? 'Hold' : '预扣' }} {{ formatMoney(item.hold_amount, item.currency) }}
                </div>
                <div v-else class="text-gray-400 dark:text-zinc-500">—</div>

                <div class="mt-0.5 flex items-center justify-end gap-1.5 text-[11px]">
                  <span v-if="mode === 'user' && item.refund_label === 'full'" class="inline-flex items-center gap-0.5 text-emerald-600 dark:text-emerald-400">
                    <svg class="h-3 w-3 shrink-0" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
                      <path stroke-linecap="round" stroke-linejoin="round" d="M9 14 4 9l5-5M4 9h9a4 4 0 0 1 0 8h-1" />
                    </svg>
                    {{ isEn ? 'Refunded' : '已全退' }}
                  </span>
                  <span v-else-if="mode === 'user' && item.refund_label === 'partial'" class="inline-flex items-center gap-0.5 text-amber-600 dark:text-amber-300">
                    <svg class="h-3 w-3 shrink-0" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
                      <path stroke-linecap="round" stroke-linejoin="round" d="M9 14 4 9l5-5M4 9h9a4 4 0 0 1 0 8h-1" />
                    </svg>
                    {{ isEn ? 'Partial refund' : '部分退' }}
                  </span>
                  <span
                    :class="mediaDurationClass(item)"
                    :title="item.duration_ms > 0 ? `${(item.duration_ms / 1000).toFixed(1)}s` : undefined"
                  >
                    {{ formatDuration(item.duration_ms) }}
                  </span>
                </div>
              </div>

              <!-- Time & Actions -->
              <template v-if="mode === 'admin'">
                <div class="min-w-0 text-right font-mono tabular-nums">
                  <div class="text-[11px] text-gray-700 dark:text-zinc-300">
                    {{ formatShortTime(item.created_at) }}
                  </div>
                  <div
                    v-if="item.finished_at"
                    class="mt-0.5 text-[10.5px] text-gray-400 dark:text-zinc-500"
                    :title="formatFullTime(item.finished_at)"
                  >
                    → {{ formatClockTime(item.finished_at) }}
                  </div>
                </div>
                <div class="flex items-center justify-end">
                  <Icon
                    name="chevronDown"
                    size="sm"
                    class="shrink-0 text-gray-400 transition-transform duration-150 dark:text-zinc-500"
                    :class="isExpanded(item) ? 'rotate-180 text-violet-500 dark:text-violet-300' : ''"
                  />
                </div>
              </template>
              <template v-else>
                <div class="min-w-0 text-right">
                  <div class="font-mono text-[11px] tabular-nums text-gray-500 dark:text-zinc-400">
                    {{ formatShortTime(item.created_at) }}
                  </div>
                  <div class="mt-1 flex items-center justify-end gap-1.5">
                    <button
                      v-if="isPlayableAudio(item)"
                      type="button"
                      class="inline-flex items-center gap-1 rounded-full border border-emerald-500/30 bg-emerald-500/12 px-2 py-0.5 text-[10.5px] font-medium text-emerald-700 hover:bg-emerald-500/20 dark:text-emerald-300"
                      :disabled="playingId === item.resource_id && audioLoading"
                      @click.stop="playAudioAsset(item.resource_id!)"
                    >
                      <svg class="h-2.5 w-2.5 shrink-0" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
                        <path d="M4.5 3.2a.75.75 0 0 1 1.13-.65l7.5 4.8a.75.75 0 0 1 0 1.3l-7.5 4.8A.75.75 0 0 1 4.5 12.8V3.2Z" />
                      </svg>
                      <span>{{
                        playingId === item.resource_id
                          ? audioLoading
                            ? (isEn ? 'Loading…' : '加载中…')
                            : (isEn ? 'Playing' : '试听中')
                          : (isEn ? 'Play' : '试听音频')
                      }}</span>
                    </button>
                    <router-link
                      v-else-if="item.operation_label === 'image'"
                      to="/image-studio"
                      class="inline-flex items-center gap-1 rounded-full border border-gray-200 px-2 py-0.5 text-[10.5px] text-gray-600 hover:bg-gray-100 dark:border-white/10 dark:text-zinc-300 dark:hover:bg-white/10"
                      @click.stop
                    >
                      <span>{{ isEn ? 'Studio' : '生图工坊' }}</span>
                      <span aria-hidden="true">↗</span>
                    </router-link>
                    <router-link
                      v-else-if="item.operation_label === 'video' || item.operation_label === 'digital_human'"
                      to="/video-studio"
                      class="inline-flex items-center gap-1 rounded-full border border-gray-200 px-2 py-0.5 text-[10.5px] text-gray-600 hover:bg-gray-100 dark:border-white/10 dark:text-zinc-300 dark:hover:bg-white/10"
                      @click.stop
                    >
                      <span>{{ isEn ? 'Studio' : '视频工坊' }}</span>
                      <span aria-hidden="true">↗</span>
                    </router-link>
                  </div>
                </div>
                <div class="flex items-center justify-end">
                  <Icon
                    name="chevronDown"
                    size="sm"
                    class="shrink-0 text-gray-400 transition-transform duration-150 dark:text-zinc-500"
                    :class="isExpanded(item) ? 'rotate-180 text-violet-500 dark:text-violet-300' : ''"
                  />
                </div>
              </template>
            </div>

            <!-- Mobile / Tablet Compact 2-Row Layout (< lg, Zero Horizontal Scroll) -->
            <div class="space-y-2 lg:hidden">
              <div class="flex items-start justify-between gap-3">
                <div class="min-w-0 flex-1">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <span class="font-semibold text-gray-900 dark:text-white">{{ opDisplay(item.operation_label) }}</span>
                    <span
                      class="inline-flex items-center rounded-full px-2 py-0.5 text-[10px] font-medium"
                      :class="statusBadgeClass(item.status_label)"
                    >
                      {{ statusDisplay(item.status_label) }}
                    </span>
                    <span
                      class="inline-flex rounded-md px-1.5 py-0.5 text-[10px] font-medium"
                      :class="sourcePillClass(item.source_label)"
                    >
                      {{ sourceDisplay(item.source_label) }}
                    </span>
                    <WalletScopeBadge
                      v-if="mode === 'user'"
                      :scope="item.wallet_scope"
                      :team-id="item.team_id"
                      :team-name="item.team_name"
                      :fallback="Boolean(item.meta?.personal_fallback)"
                      size="xs"
                    />
                    <span
                      v-else-if="item.team_id"
                      class="rounded-md bg-violet-500/12 px-1.5 py-0.5 text-[10px] font-medium text-violet-700 dark:text-violet-300"
                    >
                      {{ isEn ? 'Team' : '团队扣费' }}
                    </span>
                  </div>
                  <div class="mt-0.5 flex flex-wrap items-center gap-1">
                    <span class="truncate font-mono text-[11px] text-gray-500 dark:text-zinc-400">
                      {{ item.model || '—' }}
                      <span v-if="mode === 'admin'"> · {{ item.username || item.user_email || `#${item.user_id}` }}</span>
                    </span>
                    <DigitalHumanDispatch v-if="mode === 'admin' && resolvedItem(item).digital_human_dispatch" compact :data="resolvedItem(item).digital_human_dispatch!" :is-en="isEn" />
                    <span
                      v-for="chip in primaryMetaChips(item)"
                      :key="chip.key"
                      class="rounded px-1.5 py-0.5 text-[10px] font-medium"
                      :class="chip.tone"
                    >
                      {{ chip.label }}
                    </span>
                  </div>
                </div>

                <div class="shrink-0 text-right font-mono tabular-nums">
                  <div v-if="item.charged_amount !== undefined && item.charged_amount !== null" class="font-semibold text-gray-900 dark:text-white">
                    {{ formatMoney(item.charged_amount, item.currency) }}
                  </div>
                  <div v-else-if="item.hold_amount !== undefined && item.hold_amount !== null" class="text-amber-600 dark:text-amber-300">
                    {{ isEn ? 'Hold' : '预扣' }} {{ formatMoney(item.hold_amount, item.currency) }}
                  </div>
                  <div v-else class="text-gray-400 dark:text-zinc-500">—</div>
                  <div class="mt-0.5 text-[10.5px] text-gray-400 dark:text-zinc-500">
                    {{ formatDuration(item.duration_ms) }}
                  </div>
                </div>
              </div>

              <div class="flex items-center justify-between gap-2 text-[11px] text-gray-500 dark:text-zinc-400">
                <span class="font-mono tabular-nums">{{ formatShortTime(item.created_at) }}</span>
                <div class="flex items-center gap-2">
                  <button
                    v-if="mode === 'user' && isPlayableAudio(item)"
                    type="button"
                    class="rounded-full border border-emerald-500/30 bg-emerald-500/12 px-2 py-0.5 text-[10.5px] font-medium text-emerald-700 dark:text-emerald-300"
                    @click.stop="playAudioAsset(item.resource_id!)"
                  >
                    {{ isEn ? 'Play' : '试听音频' }}
                  </button>
                  <Icon
                    name="chevronDown"
                    size="sm"
                    class="text-gray-400 transition-transform duration-150 dark:text-zinc-500"
                    :class="isExpanded(item) ? 'rotate-180 text-violet-500 dark:text-violet-300' : ''"
                  />
                </div>
              </div>
            </div>
          </div>

          <!-- Inline Accordion Inspector Panel -->
          <div
            v-if="isExpanded(item)"
            :class="
              mode === 'user'
                ? 'border-t border-dashed border-gray-200/80 bg-gray-50/70 px-4 py-3 text-xs shadow-[inset_2px_0_0_0_rgba(139,92,246,0.65)] dark:border-white/[0.07] dark:bg-white/[0.025]'
                : 'border-t border-gray-100 bg-gray-50/70 px-4 py-3.5 text-xs dark:border-white/[0.06] dark:bg-white/[0.025]'
            "
            data-testid="media-activity-inline-detail"
          >
            <!-- User Mode: Column-Aligned Sub-Row (100% shared grid tracks with header & main row, zero repetition) -->
            <template v-if="mode === 'user'">
              <!-- Desktop Same-Track 6-Col Alignment -->
              <div class="hidden lg:grid lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)_minmax(0,3fr)_minmax(0,2fr)_minmax(0,2fr)_20px] lg:items-start lg:gap-3 text-[11px] leading-relaxed">
                <!-- Col 1 (under Capability / Model): Task Reference + Output Destination -->
                <div class="min-w-0">
                  <div class="flex items-center gap-1.5 min-w-0">
                    <span class="shrink-0 text-gray-400 dark:text-zinc-500">
                      {{
                        resolvedItem(item).resource_id
                          ? (isEn ? 'Task' : '任务单号')
                          : (isEn ? 'Record' : '记录编号')
                      }}
                    </span>
                    <span
                      class="truncate font-mono text-gray-700 dark:text-zinc-300"
                      :title="userRefDisplay(resolvedItem(item))"
                    >
                      {{ userRefDisplay(resolvedItem(item)) }}
                    </span>
                    <button
                      type="button"
                      class="shrink-0 rounded px-1 py-0.5 text-[10px] font-medium text-gray-400 transition-colors hover:bg-gray-200/70 hover:text-gray-700 dark:text-zinc-500 dark:hover:bg-white/10 dark:hover:text-zinc-200"
                      @click.stop="copyText(userRefCopyValue(resolvedItem(item)), `user-ref-${rowKey(item)}`)"
                    >
                      {{
                        copiedKey === `user-ref-${rowKey(item)}`
                          ? (isEn ? 'Copied' : '已复制')
                          : (isEn ? 'Copy' : '复制')
                      }}
                    </button>
                  </div>
                  <div class="mt-0.5 truncate text-gray-500 dark:text-zinc-400" :title="userOutputSummary(resolvedItem(item))">
                    {{ userOutputSummary(resolvedItem(item)) }}
                  </div>
                  <div
                    v-if="secondaryMetaSummary(resolvedItem(item))"
                    class="mt-0.5 truncate text-violet-600/90 dark:text-violet-300/90"
                    :title="secondaryMetaSummary(resolvedItem(item))"
                  >
                    {{ isEn ? 'Params · ' : '参数 · ' }}{{ secondaryMetaSummary(resolvedItem(item)) }}
                  </div>
                </div>

                <!-- Col 2 (under Source): Device / Origin Environment -->
                <div class="min-w-0">
                  <div
                    class="truncate text-gray-700 dark:text-zinc-300"
                    :title="userOriginPrimary(resolvedItem(item))"
                  >
                    <template v-if="resolvedItem(item).source_label === 'cli' && resolvedItem(item).device_name">
                      <span class="text-gray-400 dark:text-zinc-500">{{ isEn ? 'Device ' : '设备 ' }}</span>{{ resolvedItem(item).device_name }}
                    </template>
                    <template v-else>
                      {{ userOriginPrimary(resolvedItem(item)) }}
                    </template>
                  </div>
                  <div class="mt-0.5 truncate text-gray-400 dark:text-zinc-500">
                    {{ userOriginSecondary(resolvedItem(item)) }}
                  </div>
                </div>

                <!-- Col 3 (under Status): Full Result / Settlement / Error Hint -->
                <div class="min-w-0">
                  <p
                    class="break-words"
                    :class="userOutcomeClass(resolvedItem(item))"
                  >
                    {{ userOutcomeText(resolvedItem(item)) }}
                  </p>
                </div>

                <!-- Col 4 (under Billing / Latency — right aligned) -->
                <div class="min-w-0 text-right">
                  <div class="text-gray-700 dark:text-zinc-300">
                    <span>{{ userWalletDetailText(resolvedItem(item)) }}</span>
                    <template v-if="resolvedItem(item).hold_amount !== undefined && resolvedItem(item).hold_amount !== null">
                      <span class="mx-1 text-gray-300 dark:text-zinc-600">·</span>
                      <span class="font-mono tabular-nums">{{ isEn ? 'Hold' : '预扣' }} {{ formatMoney(resolvedItem(item).hold_amount!, resolvedItem(item).currency) }}</span>
                    </template>
                  </div>
                  <div
                    v-if="resolvedItem(item).meta?.personal_fallback"
                    class="mt-0.5 text-amber-600 dark:text-amber-300"
                  >
                    {{ isEn ? 'Auto fallback to personal wallet' : '团队预算不足，已自动回退个人余额' }}
                  </div>
                  <div
                    class="mt-0.5"
                    :class="
                      resolvedItem(item).refund_label === 'full'
                        ? 'text-emerald-600 dark:text-emerald-400'
                        : resolvedItem(item).refund_label === 'partial'
                          ? 'text-amber-600 dark:text-amber-300'
                          : 'text-gray-400 dark:text-zinc-500'
                    "
                  >
                    {{ refundDisplay(resolvedItem(item).refund_label) }}
                  </div>
                </div>

                <!-- Col 5 (under Time / Actions — right aligned) -->
                <div class="min-w-0 text-right font-mono tabular-nums text-gray-500 dark:text-zinc-400">
                  <div>{{ isEn ? 'Start ' : '起 ' }}{{ formatFullTime(resolvedItem(item).created_at) }}</div>
                  <div v-if="resolvedItem(item).finished_at" class="mt-0.5">
                    {{ isEn ? 'End ' : '止 ' }}{{ formatFullTime(resolvedItem(item).finished_at!) }}
                  </div>
                </div>

                <!-- Col 6 (under Chevron spacer) -->
                <div aria-hidden="true"></div>
              </div>

              <!-- Mobile / Tablet Compact Stack (< lg) -->
              <div class="space-y-1.5 text-[11px] leading-relaxed lg:hidden">
                <div class="flex items-center justify-between gap-2">
                  <div class="flex min-w-0 items-center gap-1.5">
                    <span class="shrink-0 text-gray-400 dark:text-zinc-500">
                      {{
                        resolvedItem(item).resource_id
                          ? (isEn ? 'Task' : '任务单号')
                          : (isEn ? 'Record' : '记录编号')
                      }}
                    </span>
                    <span class="truncate font-mono text-gray-700 dark:text-zinc-300">
                      {{ userRefDisplay(resolvedItem(item)) }}
                    </span>
                  </div>
                  <button
                    type="button"
                    class="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium text-gray-500 hover:bg-gray-200/70 dark:text-zinc-400 dark:hover:bg-white/10"
                    @click.stop="copyText(userRefCopyValue(resolvedItem(item)), `user-ref-m-${rowKey(item)}`)"
                  >
                    {{
                      copiedKey === `user-ref-m-${rowKey(item)}`
                        ? (isEn ? 'Copied' : '已复制')
                        : (isEn ? 'Copy' : '复制')
                    }}
                  </button>
                </div>
                <div class="text-gray-500 dark:text-zinc-400">
                  {{ userOutputSummary(resolvedItem(item)) }} · {{ userOriginPrimary(resolvedItem(item)) }}
                </div>
                <p class="break-words" :class="userOutcomeClass(resolvedItem(item))">
                  {{ userOutcomeText(resolvedItem(item)) }}
                </p>
                <div class="flex flex-wrap items-center justify-between gap-2 text-gray-600 dark:text-zinc-300">
                  <span>
                    {{ resolvedItem(item).team_id ? (isEn ? 'Team Wallet' : '团队钱包') : (isEn ? 'Personal Wallet' : '个人钱包') }}
                    <template v-if="resolvedItem(item).hold_amount !== undefined && resolvedItem(item).hold_amount !== null">
                      · {{ isEn ? 'Hold' : '预扣' }} {{ formatMoney(resolvedItem(item).hold_amount!, resolvedItem(item).currency) }}
                    </template>
                    · {{ refundDisplay(resolvedItem(item).refund_label) }}
                  </span>
                </div>
                <div class="font-mono tabular-nums text-gray-500 dark:text-zinc-400">
                  {{ isEn ? 'Start ' : '起 ' }}{{ formatFullTime(resolvedItem(item).created_at) }}<template v-if="resolvedItem(item).finished_at"> · {{ isEn ? 'End ' : '止 ' }}{{ formatFullTime(resolvedItem(item).finished_at!) }}</template>
                </div>
              </div>
            </template>

            <!-- Admin Mode: Full Diagnostic 3-Column Inspector -->
            <div v-else class="border-l-2 border-violet-500/60 pl-3.5">
              <DigitalHumanDispatch
                v-if="mode === 'admin' && resolvedItem(item).digital_human_dispatch"
                :data="resolvedItem(item).digital_human_dispatch!"
                :is-en="isEn"
                :loading="detailLoading.has(rowKey(item))"
                :refreshable="needsRefresh(resolvedItem(item))"
                :copied="copiedKey === `dh-${item.id}`"
                @copy="copyText($event, `dh-${item.id}`)"
                @refresh="loadDetail(item)"
              />
              <div v-else-if="mode === 'admin' && needsRefresh(resolvedItem(item))" class="mb-2 flex justify-end">
                <button type="button" class="btn btn-secondary btn-sm text-xs" :disabled="detailLoading.has(rowKey(item))" @click.stop="loadDetail(item)">
                  {{ isEn ? 'Refresh live status' : '刷新实时状态' }}
                </button>
              </div>
              <div class="grid grid-cols-1 gap-4 md:grid-cols-3">
                <!-- Column 1: Execution & Source Context -->
                <dl class="space-y-2">
                  <div class="flex items-center justify-between gap-2">
                    <dt class="text-gray-400 dark:text-zinc-500">{{ isEn ? 'Created' : '发起时间' }}</dt>
                    <dd class="font-mono text-[11px] tabular-nums text-gray-800 dark:text-zinc-200">
                      {{ formatTime(resolvedItem(item).created_at) }}
                    </dd>
                  </div>
                  <div v-if="resolvedItem(item).finished_at" class="flex items-center justify-between gap-2">
                    <dt class="text-gray-400 dark:text-zinc-500">{{ isEn ? 'Finished' : '结束时间' }}</dt>
                    <dd class="font-mono text-[11px] tabular-nums text-gray-800 dark:text-zinc-200">
                      {{ formatTime(resolvedItem(item).finished_at!) }}
                    </dd>
                  </div>
                  <div class="flex items-center justify-between gap-2">
                    <dt class="text-gray-400 dark:text-zinc-500">{{ isEn ? 'Billing Entity' : '扣费主体' }}</dt>
                    <dd class="font-medium text-gray-800 dark:text-zinc-200">
                      {{
                        resolvedItem(item).team_id
                          ? (isEn ? `Team #${resolvedItem(item).team_id}` : `团队钱包 #${resolvedItem(item).team_id}`)
                          : (isEn ? 'Personal Wallet' : '个人钱包')
                      }}
                    </dd>
                  </div>
                  <div v-if="resolvedItem(item).device_name || resolvedItem(item).grant_id" class="flex items-center justify-between gap-2">
                    <dt class="text-gray-400 dark:text-zinc-500">{{ isEn ? 'CLI Device' : 'CLI 设备' }}</dt>
                    <dd class="truncate font-mono text-[11px] text-gray-800 dark:text-zinc-200">
                      {{ resolvedItem(item).device_name || '—' }}
                      <span v-if="resolvedItem(item).grant_id" class="text-gray-400 dark:text-zinc-500">
                        (…{{ resolvedItem(item).grant_id!.slice(-4) }})
                      </span>
                    </dd>
                  </div>
                  <div class="flex items-center justify-between gap-2">
                    <dt class="text-gray-400 dark:text-zinc-500">{{ isEn ? 'User' : '调用用户' }}</dt>
                    <dd class="truncate font-medium text-gray-800 dark:text-zinc-200">
                      {{ resolvedItem(item).username || resolvedItem(item).user_email || `#${resolvedItem(item).user_id}` }}
                      <span class="font-mono text-[11px] text-gray-400 dark:text-zinc-500">(ID {{ resolvedItem(item).user_id }})</span>
                    </dd>
                  </div>
                </dl>

                <!-- Column 2: Billing & Status Diagnostics -->
                <dl class="space-y-2">
                  <div class="flex items-center justify-between gap-2">
                    <dt class="text-gray-400 dark:text-zinc-500">{{ isEn ? 'Hold / Charged' : '预扣 / 实扣' }}</dt>
                    <dd class="font-mono text-[11px] tabular-nums text-gray-800 dark:text-zinc-200">
                      {{
                        resolvedItem(item).hold_amount !== undefined && resolvedItem(item).hold_amount !== null
                          ? formatMoney(resolvedItem(item).hold_amount!, resolvedItem(item).currency)
                          : '—'
                      }}
                      /
                      {{
                        resolvedItem(item).charged_amount !== undefined && resolvedItem(item).charged_amount !== null
                          ? formatMoney(resolvedItem(item).charged_amount!, resolvedItem(item).currency)
                          : '—'
                      }}
                    </dd>
                  </div>
                  <div class="flex items-center justify-between gap-2">
                    <dt class="text-gray-400 dark:text-zinc-500">{{ isEn ? 'Refund State' : '退款状态' }}</dt>
                    <dd class="font-medium text-gray-800 dark:text-zinc-200">
                      {{ refundDisplay(resolvedItem(item).refund_label) }}
                    </dd>
                  </div>
                  <div class="flex items-center justify-between gap-2">
                    <dt class="text-gray-400 dark:text-zinc-500">{{ isEn ? 'HTTP / Latency' : 'HTTP / 耗时' }}</dt>
                    <dd class="font-mono text-[11px] tabular-nums text-gray-800 dark:text-zinc-200">
                      {{ resolvedItem(item).http_status || '—' }} · {{ formatDuration(resolvedItem(item).duration_ms) }}
                      <span v-if="resolvedItem(item).repeat_count > 1" class="text-amber-600 dark:text-amber-300">
                        (×{{ resolvedItem(item).repeat_count }})
                      </span>
                    </dd>
                  </div>
                  <div
                    v-if="resolvedItem(item).error_code || resolvedItem(item).error_detail || resolvedItem(item).user_error_hint"
                    class="rounded-xl border border-rose-500/20 bg-rose-500/[0.07] px-2.5 py-2"
                  >
                    <div class="flex items-center justify-between gap-2">
                      <span class="font-mono text-[11px] font-semibold text-rose-600 dark:text-rose-300">
                        {{ resolvedItem(item).error_code || 'ERROR' }}
                      </span>
                      <button
                        v-if="resolvedItem(item).error_code"
                        type="button"
                        class="text-[10.5px] font-medium text-rose-600 hover:underline dark:text-rose-300"
                        @click.stop="toggleErrorCodeFilter(resolvedItem(item).error_code!)"
                      >
                        {{ isEn ? 'Filter' : '筛同类' }}
                      </button>
                    </div>
                    <p class="mt-0.5 break-words text-[11px] text-rose-700/90 dark:text-rose-200/90">
                      {{ resolvedItem(item).error_detail || resolvedItem(item).user_error_hint || '—' }}
                    </p>
                  </div>
                </dl>

                <!-- Column 3: Identifiers & Admin Actions -->
                <div class="space-y-2">
                  <div v-if="resolvedItem(item).operation_id" class="flex items-center justify-between gap-2">
                    <span class="shrink-0 text-gray-400 dark:text-zinc-500">Operation ID</span>
                    <button
                      type="button"
                      class="inline-flex min-w-0 items-center gap-1 rounded-md px-1.5 py-0.5 font-mono text-[11px] text-gray-700 hover:bg-gray-200/70 dark:text-zinc-300 dark:hover:bg-white/10"
                      :title="resolvedItem(item).operation_id"
                      @click.stop="copyText(resolvedItem(item).operation_id!, `op-${item.id}`)"
                    >
                      <span class="truncate">{{ resolvedItem(item).operation_id }}</span>
                      <span class="shrink-0 text-[10px] text-violet-600 dark:text-violet-300">
                        {{ copiedKey === `op-${item.id}` ? (isEn ? 'Copied' : '已复制') : (isEn ? 'Copy' : '复制') }}
                      </span>
                    </button>
                  </div>

                  <div v-if="resolvedItem(item).resource_id" class="flex items-center justify-between gap-2">
                    <span class="shrink-0 text-gray-400 dark:text-zinc-500">Resource ID</span>
                    <button
                      type="button"
                      class="inline-flex min-w-0 items-center gap-1 rounded-md px-1.5 py-0.5 font-mono text-[11px] text-gray-700 hover:bg-gray-200/70 dark:text-zinc-300 dark:hover:bg-white/10"
                      :title="resolvedItem(item).resource_id"
                      @click.stop="copyText(resolvedItem(item).resource_id!, `res-${item.id}`)"
                    >
                      <span class="truncate">{{ resolvedItem(item).resource_id }}</span>
                      <span class="shrink-0 text-[10px] text-violet-600 dark:text-violet-300">
                        {{ copiedKey === `res-${item.id}` ? (isEn ? 'Copied' : '已复制') : (isEn ? 'Copy' : '复制') }}
                      </span>
                    </button>
                  </div>

                  <div v-if="!resolvedItem(item).operation_id && !resolvedItem(item).resource_id" class="text-[11px] text-gray-400 dark:text-zinc-500">
                    {{ isEn ? 'No external resource generated (rejected before dispatch).' : '未生成外部任务资源（提交前置拦截或同步流式调用）。' }}
                  </div>

                  <div v-if="detailLoading.has(rowKey(item))" class="pt-1 text-[11px] text-gray-400 dark:text-zinc-500">
                    {{ isEn ? 'Syncing detail…' : '正在同步最新详情…' }}
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- Keyset Cursor Pagination Footer -->
    <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-gray-500 dark:text-zinc-400">
      <span>
        {{
          isEn
            ? `Showing ${items.length} records · Ordered by latest`
            : `已显示 ${items.length} 条记录 · 按最新时间倒序`
        }}
      </span>
      <button
        v-if="hasMore"
        type="button"
        class="btn btn-secondary btn-sm rounded-full px-4 text-xs"
        :disabled="loadingMore"
        @click="loadMore"
      >
        {{ loadingMore ? (isEn ? 'Loading…' : '加载中…') : (isEn ? 'Load More' : '加载更多') }}
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import Select, { type SelectOption } from '@/components/common/Select.vue'
import WalletScopeBadge from '@/components/common/WalletScopeBadge.vue'
import { canonicalDigitalHumanId, digitalHumanOrderIndex } from '@/features/video-studio/digitalHumanPolicy'
import DigitalHumanDispatch from './DigitalHumanDispatch.vue'
import {
  mediaActivityAPI,
  type MediaActivityEntry,
  type MediaActivityQueryParams,
  type MediaActivityStats,
} from '@/api/mediaActivity'

const props = defineProps<{
  mode: 'admin' | 'user'
}>()

const { locale } = useI18n()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))

type WindowKey = '24h' | '7d' | '30d'
const windowKey = ref<WindowKey>(props.mode === 'admin' ? '24h' : '7d')

const windowPresets = computed(() => [
  { key: '24h' as const, label: isEn.value ? '24h' : '近 24 小时' },
  { key: '7d' as const, label: isEn.value ? '7d' : '近 7 天' },
  { key: '30d' as const, label: isEn.value ? '30d' : '近 30 天' },
])

const activeWindowLabel = computed(() => {
  const hit = windowPresets.value.find((p) => p.key === windowKey.value)
  return hit ? hit.label : ''
})

const operationOptions = computed<SelectOption[]>(() => [
  { value: '', label: isEn.value ? 'All Capabilities' : '全部能力' },
  { value: 'image', label: isEn.value ? 'Image' : '生图' },
  { value: 'video', label: isEn.value ? 'Video' : '视频' },
  { value: 'digital_human', label: isEn.value ? 'Digital Human' : '数字人' },
  { value: 'tts', label: isEn.value ? 'TTS' : 'TTS 配音' },
  { value: 'bgm', label: isEn.value ? 'BGM' : 'BGM 配乐' },
  { value: 'voice_enroll', label: isEn.value ? 'Voice Clone' : '声音克隆' },
  { value: 'director', label: isEn.value ? 'AI Director' : 'AI 导演' },
])

const statusOptions = computed<SelectOption[]>(() => [
  { value: '', label: isEn.value ? 'All Statuses' : '全部状态' },
  { value: 'failures', label: isEn.value ? 'Failures & Review' : '仅失败与待复核' },
  { value: 'succeeded', label: isEn.value ? 'Succeeded' : '成功' },
  { value: 'in_progress', label: isEn.value ? 'In Progress' : '进行中' },
  { value: 'failed', label: isEn.value ? 'Failed' : '失败' },
  { value: 'pending_reconcile', label: isEn.value ? 'Reconciling' : '对账中' },
  { value: 'review', label: isEn.value ? 'Needs Review' : '待复核' },
])

const sourceOptions = computed<SelectOption[]>(() => [
  { value: '', label: isEn.value ? 'All Sources' : '全部来源' },
  { value: 'cli', label: 'CLI' },
  { value: 'web_studio', label: isEn.value ? 'Web Studio' : '网页工坊' },
  { value: 'canvas', label: isEn.value ? 'Canvas' : '画布' },
])

const walletScopeOptions = computed(() => [
  { value: '' as const, label: isEn.value ? 'All Wallets' : '全部钱包' },
  { value: 'personal' as const, label: isEn.value ? 'Personal' : '个人钱包' },
  { value: 'team' as const, label: isEn.value ? 'Team' : '团队钱包' },
])

const filters = reactive({
  operation: '',
  status: '',
  source: '',
  walletScope: '' as '' | 'personal' | 'team',
  userId: '',
  errorCode: '',
})

const hasActiveFilters = computed(
  () =>
    Boolean(
      filters.operation ||
        filters.status ||
        filters.source ||
        filters.walletScope ||
        (props.mode === 'admin' && (filters.userId || filters.errorCode))
    )
)

const items = ref<MediaActivityEntry[]>([])
const nextCursor = ref('')
const hasMore = ref(false)
const loading = ref(false)
const loadingMore = ref(false)
const loadError = ref('')

const stats = ref<MediaActivityStats | null>(null)
const statsLoading = ref(false)

const expandedKey = ref<string | null>(null)
const detailCache = reactive<Record<string, MediaActivityEntry>>({})
const detailLoading = reactive(new Set<string>())
const copiedKey = ref('')
let copiedTimer: ReturnType<typeof setTimeout> | null = null

const playingId = ref('')
const audioLoading = ref(false)
const audioPlayerUrl = ref('')

let activeController: AbortController | null = null
let loadMoreController: AbortController | null = null
let requestGen = 0
let audioReqGen = 0
let unmounted = false
let lockedBounds: { start: string; end: string } | null = null

function rowKey(item: MediaActivityEntry): string {
  return `${item.created_at}-${item.id}`
}

function isExpanded(item: MediaActivityEntry): boolean {
  return expandedKey.value === rowKey(item)
}

function resolvedItem(item: MediaActivityEntry): MediaActivityEntry {
  return props.mode === 'admin' ? detailCache[rowKey(item)] || item : item
}

function normalizeActivity(item: MediaActivityEntry): MediaActivityEntry {
  const row = { ...item }
  if ((row.operation_label === 'video' || row.operation_label === 'digital_human') && row.model && digitalHumanOrderIndex(row.model) !== 999) {
    row.model = canonicalDigitalHumanId(row.model)
    row.operation_label = 'digital_human'
    row.operation = 7
  }
  if (props.mode === 'user') delete row.digital_human_dispatch
  return row
}

function needsRefresh(item: MediaActivityEntry) {
  const state = item.digital_human_dispatch?.state
  return state ? ['pending', 'submitting', 'review'].includes(state)
    : ['in_progress', 'pending_reconcile', 'review'].includes(item.status_label)
}

async function toggleExpand(item: MediaActivityEntry) {
  const key = rowKey(item)
  if (expandedKey.value === key) {
    expandedKey.value = null
    return
  }
  expandedKey.value = key

  if (!detailCache[key] || needsRefresh(resolvedItem(item))) await loadDetail(item)
}

async function loadDetail(item: MediaActivityEntry) {
  const key = rowKey(item)
  if (props.mode === 'admin' && !detailLoading.has(key)) {
    const gen = requestGen
    detailLoading.add(key)
    try {
      const detail = await mediaActivityAPI.getAdminDetail(item.id, item.created_at)
      if (gen !== requestGen || unmounted) return
      const current = normalizeActivity(detail)
      detailCache[key] = current
      const index = items.value.findIndex(row => rowKey(row) === key)
      if (index >= 0 && current.digital_human_dispatch) items.value[index] = current
    } catch {
      // Keep row snapshot if detail lookup fails.
    } finally {
      if (gen === requestGen) detailLoading.delete(key)
    }
  }
}

async function copyText(text: string, key: string) {
  try {
    await navigator.clipboard?.writeText(text)
    copiedKey.value = key
    if (copiedTimer) clearTimeout(copiedTimer)
    copiedTimer = setTimeout(() => {
      copiedKey.value = ''
    }, 1600)
  } catch {
    // Ignore clipboard failure in unsupported contexts.
  }
}

function computeWindowBounds(): { start: string; end: string } {
  const end = new Date()
  const spanHours = windowKey.value === '24h' ? 24 : windowKey.value === '7d' ? 24 * 7 : 24 * 30
  const start = new Date(end.getTime() - spanHours * 3600 * 1000)
  return { start: start.toISOString(), end: end.toISOString() }
}

function buildParams(bounds: { start: string; end: string }, cursor?: string): MediaActivityQueryParams {
  const p: MediaActivityQueryParams = {
    start: bounds.start,
    end: bounds.end,
    operation: filters.operation || undefined,
    source: filters.source || undefined,
    wallet_scope: filters.walletScope || undefined,
    limit: props.mode === 'admin' ? 40 : 30,
    cursor: cursor || undefined,
  }
  if (filters.status === 'failures') {
    p.failures_only = true
  } else if (filters.status) {
    p.status = filters.status
  }
  if (props.mode === 'admin') {
    if (filters.userId) {
      const uid = Number(filters.userId)
      if (Number.isFinite(uid) && uid > 0) p.user_id = uid
    }
    if (filters.errorCode) {
      p.error_code = filters.errorCode
    }
  }
  return p
}

async function reloadAll() {
  if (activeController) activeController.abort()
  if (loadMoreController) loadMoreController.abort()
  activeController = new AbortController()
  const signal = activeController.signal
  const gen = ++requestGen
  const bounds = computeWindowBounds()
  lockedBounds = bounds

  loading.value = true
  loadingMore.value = false
  statsLoading.value = true
  loadError.value = ''
  nextCursor.value = ''
  hasMore.value = false
  expandedKey.value = null
  detailLoading.clear()
  for (const key of Object.keys(detailCache)) {
    delete detailCache[key]
  }

  const params = buildParams(bounds)
  const listPromise =
    props.mode === 'admin'
      ? mediaActivityAPI.listAdmin(params, signal)
      : mediaActivityAPI.listUser(params, signal)
  const statsPromise =
    props.mode === 'admin'
      ? mediaActivityAPI.statsAdmin(params, signal)
      : mediaActivityAPI.statsUser(params, signal)

  const [listRes, statsRes] = await Promise.allSettled([listPromise, statsPromise])
  if (signal.aborted || gen !== requestGen || unmounted) return

  if (listRes.status === 'fulfilled') {
    items.value = (listRes.value.items || []).map(normalizeActivity)
    nextCursor.value = listRes.value.next_cursor || ''
    hasMore.value = Boolean(listRes.value.has_more && nextCursor.value)
  } else {
    loadError.value = isEn.value
      ? 'Failed to load activity records.'
      : '加载调用记录失败，请缩小时间范围或稍后重试。'
  }
  loading.value = false

  if (statsRes.status === 'fulfilled') {
    stats.value = statsRes.value
  } else {
    stats.value = {
      total_requests: 0,
      succeeded_count: 0,
      failed_count: 0,
      in_progress_count: 0,
      review_count: 0,
      success_rate: 0,
      total_charged: 0,
      avg_duration_ms: 0,
      by_operation: [],
      top_error_codes: [],
      degraded: true,
    }
  }
  statsLoading.value = false
}

async function loadMore() {
  if (!hasMore.value || !nextCursor.value || loadingMore.value || loading.value) return
  if (loadMoreController) loadMoreController.abort()
  loadMoreController = new AbortController()
  const signal = loadMoreController.signal
  const gen = requestGen
  const bounds = lockedBounds || computeWindowBounds()

  loadingMore.value = true
  try {
    const params = buildParams(bounds, nextCursor.value)
    const res =
      props.mode === 'admin'
        ? await mediaActivityAPI.listAdmin(params, signal)
        : await mediaActivityAPI.listUser(params, signal)
    if (signal.aborted || gen !== requestGen || unmounted) return
    items.value = [...items.value, ...(res.items || []).map(normalizeActivity)]
    nextCursor.value = res.next_cursor || ''
    hasMore.value = Boolean(res.has_more && nextCursor.value)
  } catch {
    if (signal.aborted || gen !== requestGen || unmounted) return
    loadError.value = isEn.value ? 'Failed to load more records.' : '加载更多失败，请重试。'
  } finally {
    if (gen === requestGen && !unmounted) {
      loadingMore.value = false
    }
  }
}

function selectWindow(key: WindowKey) {
  windowKey.value = key
  reloadAll()
}

function toggleFailuresOnly() {
  filters.status = filters.status === 'failures' ? '' : 'failures'
  reloadAll()
}

function selectWalletScope(scope: '' | 'personal' | 'team') {
  if (filters.walletScope === scope) return
  filters.walletScope = scope
  reloadAll()
}

function resetFilters() {
  filters.operation = ''
  filters.status = ''
  filters.source = ''
  filters.walletScope = ''
  filters.userId = ''
  filters.errorCode = ''
  reloadAll()
}

function toggleErrorCodeFilter(code: string) {
  filters.errorCode = filters.errorCode === code ? '' : code
  reloadAll()
}

function filterByUser(uid: number) {
  filters.userId = String(uid)
  reloadAll()
}

function isPlayableAudio(item: MediaActivityEntry): boolean {
  return (
    item.status_label === 'succeeded' &&
    Boolean(item.resource_id) &&
    (item.operation_label === 'bgm' || item.operation_label === 'tts')
  )
}

async function playAudioAsset(assetId: string) {
  closeAudioPlayer()
  const reqGen = ++audioReqGen
  playingId.value = assetId
  audioLoading.value = true
  try {
    const blob = await mediaActivityAPI.fetchUserAudioBlob(assetId)
    const objectUrl = URL.createObjectURL(blob)
    if (reqGen !== audioReqGen || unmounted) {
      URL.revokeObjectURL(objectUrl)
      return
    }
    audioPlayerUrl.value = objectUrl
  } catch {
    if (reqGen !== audioReqGen || unmounted) return
    loadError.value = isEn.value ? 'Unable to load audio preview.' : '音频加载失败或已过期。'
    playingId.value = ''
  } finally {
    if (reqGen === audioReqGen && !unmounted) {
      audioLoading.value = false
    }
  }
}

function closeAudioPlayer() {
  audioReqGen++
  if (audioPlayerUrl.value) {
    URL.revokeObjectURL(audioPlayerUrl.value)
    audioPlayerUrl.value = ''
  }
  playingId.value = ''
  audioLoading.value = false
}

function sourceDisplay(src: string): string {
  switch (src) {
    case 'cli':
      return 'CLI'
    case 'web_studio':
      return isEn.value ? 'Studio' : '网页工坊'
    case 'canvas':
      return isEn.value ? 'Canvas' : '画布'
    default:
      return src || '—'
  }
}

function sourcePillClass(src: string): string {
  if (src === 'cli') {
    return 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
  }
  if (src === 'web_studio' || src === 'canvas') {
    return 'bg-sky-500/12 text-sky-700 dark:text-sky-300'
  }
  return 'bg-gray-100 text-gray-600 dark:bg-white/[0.06] dark:text-zinc-300'
}

function opIconBoxClass(op: string): string {
  switch (op) {
    case 'digital_human':
      return 'bg-teal-500/10 text-teal-700 ring-teal-500/20 dark:text-teal-300'
    case 'image':
      return 'bg-pink-500/12 text-pink-600 ring-pink-500/20 dark:bg-pink-500/15 dark:text-pink-300 dark:ring-pink-400/25'
    case 'video':
      return 'bg-indigo-500/12 text-indigo-600 ring-indigo-500/20 dark:bg-indigo-500/15 dark:text-indigo-300 dark:ring-indigo-400/25'
    case 'tts':
      return 'bg-cyan-500/12 text-cyan-700 ring-cyan-500/20 dark:bg-cyan-500/15 dark:text-cyan-300 dark:ring-cyan-400/25'
    case 'bgm':
      return 'bg-amber-500/12 text-amber-700 ring-amber-500/20 dark:bg-amber-500/15 dark:text-amber-300 dark:ring-amber-400/25'
    case 'voice_enroll':
      return 'bg-violet-500/12 text-violet-700 ring-violet-500/20 dark:bg-violet-500/15 dark:text-violet-300 dark:ring-violet-400/25'
    case 'director':
      return 'bg-emerald-500/12 text-emerald-700 ring-emerald-500/20 dark:bg-emerald-500/15 dark:text-emerald-300 dark:ring-emerald-400/25'
    default:
      return 'bg-gray-100 text-gray-600 ring-gray-200/80 dark:bg-white/[0.06] dark:text-zinc-300 dark:ring-white/10'
  }
}

interface MetaChip {
  key: string
  label: string
  tone: string
}

function formatMetaModeLabel(mode: string): string {
  switch (mode) {
    case 'image_to_image':
      return isEn.value ? 'Img2Img' : '图生图'
    case 'text_to_image':
      return isEn.value ? 'Txt2Img' : '文生图'
    case 'image_to_video':
      return isEn.value ? 'Img2Vid' : '图生视频'
    case 'first_last_frame':
      return isEn.value ? 'Start-End' : '首尾帧'
    case 'extend':
      return isEn.value ? 'Extend' : '续写'
    case 'text_to_video':
      return isEn.value ? 'Txt2Vid' : '文生视频'
    default:
      return mode
  }
}

function primaryMetaChips(item: MediaActivityEntry): MetaChip[] {
  const m = item.meta
  if (!m) return []
  const chips: MetaChip[] = []
  const neutral = 'bg-gray-100 text-gray-600 dark:bg-white/[0.07] dark:text-zinc-300'
  const pink = 'bg-pink-500/12 text-pink-700 dark:text-pink-300'
  const indigo = 'bg-indigo-500/12 text-indigo-700 dark:text-indigo-300'
  const cyan = 'bg-cyan-500/12 text-cyan-700 dark:text-cyan-300'
  const amber = 'bg-amber-500/12 text-amber-700 dark:text-amber-300'

  switch (item.operation_label) {
    case 'image':
      if (m.resolution || m.aspect_ratio) {
        chips.push({ key: 'spec', label: m.resolution || m.aspect_ratio!, tone: pink })
      }
      if (m.image_count && m.image_count > 1) {
        chips.push({ key: 'cnt', label: isEn.value ? `×${m.image_count}` : `×${m.image_count}张`, tone: pink })
      } else if (m.has_reference_image) {
        chips.push({ key: 'ref', label: isEn.value ? 'Ref img' : '参考图', tone: neutral })
      }
      break
    case 'digital_human':
    case 'video':
      if (m.duration_sec || m.resolution) {
        const parts = [m.duration_sec ? `${m.duration_sec}s` : '', m.resolution || ''].filter(Boolean)
        chips.push({ key: 'spec', label: parts.join(' · '), tone: indigo })
      }
      if (m.mode && m.mode !== 'text_to_video') {
        chips.push({ key: 'mode', label: formatMetaModeLabel(m.mode), tone: neutral })
      }
      break
    case 'tts':
      if (m.billed_chars && m.billed_chars > 0) {
        chips.push({ key: 'chars', label: isEn.value ? `${m.billed_chars} chars` : `${m.billed_chars} 字`, tone: cyan })
      }
      if (m.custom_voice) {
        chips.push({ key: 'voice', label: isEn.value ? 'Cloned voice' : '克隆音色', tone: 'bg-violet-500/12 text-violet-700 dark:text-violet-300' })
      }
      break
    case 'bgm':
      if (m.instrumental !== undefined && m.instrumental !== null) {
        chips.push({
          key: 'inst',
          label: m.instrumental ? (isEn.value ? 'Instrumental' : '纯音乐') : (isEn.value ? 'Vocal' : '含人声'),
          tone: amber,
        })
      }
      if (m.duration_sec && m.duration_sec > 0) {
        chips.push({ key: 'dur', label: `${m.duration_sec}s`, tone: neutral })
      }
      break
    case 'voice_enroll':
      if (m.voice_name) {
        chips.push({ key: 'voice', label: m.voice_name, tone: 'bg-violet-500/12 text-violet-700 dark:text-violet-300' })
      }
      break
    case 'director':
      if (m.mode) {
        chips.push({ key: 'mode', label: m.mode, tone: 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300' })
      }
      break
  }
  return chips.slice(0, 2)
}

function adminSpecChips(item: MediaActivityEntry): MetaChip[] {
  const m = item.meta
  if (!m) return []
  const chips: MetaChip[] = []
  const neutral = 'bg-gray-100 text-gray-600 dark:bg-white/[0.07] dark:text-zinc-300'
  const pink = 'bg-pink-500/12 text-pink-700 dark:text-pink-300'
  const indigo = 'bg-indigo-500/12 text-indigo-700 dark:text-indigo-300'
  const cyan = 'bg-cyan-500/12 text-cyan-700 dark:text-cyan-300'
  const amber = 'bg-amber-500/12 text-amber-700 dark:text-amber-300'
  const violet = 'bg-violet-500/12 text-violet-700 dark:text-violet-300'

  switch (item.operation_label) {
    case 'image':
      if (m.resolution || m.aspect_ratio) {
        const spec = [m.resolution, m.aspect_ratio && m.aspect_ratio !== m.resolution ? m.aspect_ratio : ''].filter(Boolean).join(' · ')
        chips.push({ key: 'spec', label: spec, tone: pink })
      }
      if (m.image_count && m.image_count > 0) {
        chips.push({ key: 'cnt', label: isEn.value ? `×${m.image_count}` : `×${m.image_count}张`, tone: pink })
      }
      if (m.has_reference_image) {
        chips.push({ key: 'ref', label: isEn.value ? 'Ref img' : '参考图', tone: neutral })
      }
      break
    case 'digital_human':
    case 'video':
      if (m.duration_sec || m.resolution) {
        const parts = [m.duration_sec ? `${m.duration_sec}s` : '', m.resolution || ''].filter(Boolean)
        chips.push({ key: 'spec', label: parts.join(' · '), tone: indigo })
      }
      if (m.mode) {
        chips.push({ key: 'mode', label: formatMetaModeLabel(m.mode), tone: neutral })
      }
      if (m.aspect_ratio && m.aspect_ratio !== m.resolution) {
        chips.push({ key: 'ratio', label: m.aspect_ratio, tone: neutral })
      }
      break
    case 'tts':
      if (m.billed_chars && m.billed_chars > 0) {
        chips.push({ key: 'chars', label: isEn.value ? `${m.billed_chars} chars` : `${m.billed_chars} 字`, tone: cyan })
      }
      if (m.custom_voice) {
        chips.push({ key: 'voice', label: isEn.value ? 'Cloned voice' : '克隆音色', tone: violet })
      } else if (m.voice_name) {
        chips.push({ key: 'voice', label: m.voice_name, tone: neutral })
      }
      break
    case 'bgm':
      if (m.instrumental !== undefined && m.instrumental !== null) {
        chips.push({
          key: 'inst',
          label: m.instrumental ? (isEn.value ? 'Instrumental' : '纯音乐') : (isEn.value ? 'Vocal' : '含人声'),
          tone: amber,
        })
      }
      if (m.duration_sec && m.duration_sec > 0) {
        chips.push({ key: 'dur', label: `${m.duration_sec}s`, tone: neutral })
      }
      if (m.style) {
        chips.push({ key: 'style', label: m.style, tone: neutral })
      }
      break
    case 'voice_enroll':
      if (m.voice_name) {
        chips.push({ key: 'voice', label: m.voice_name, tone: violet })
      }
      break
    case 'director':
      if (m.mode) {
        chips.push({ key: 'mode', label: m.mode, tone: 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300' })
      }
      if (m.style) {
        chips.push({ key: 'style', label: m.style, tone: neutral })
      }
      break
  }
  return chips.slice(0, 3)
}

function adminSpecSecondary(item: MediaActivityEntry): string {
  const m = item.meta
  const parts: string[] = []
  if (m?.voice_name && item.operation_label === 'tts' && m.custom_voice) {
    parts.push(`${isEn.value ? 'Voice' : '音色'} ${m.voice_name}`)
  }
  if (item.hold_amount !== undefined && item.hold_amount !== null && item.charged_amount !== undefined && item.charged_amount !== null && Math.abs(item.hold_amount - item.charged_amount) > 1e-6) {
    parts.push(`${isEn.value ? 'Hold' : '预扣'} ${formatMoney(item.hold_amount, item.currency)}`)
  }
  if (parts.length > 0) {
    return parts.join(' · ')
  }
  return userOutputSummary(item)
}

function userRowStatusSummary(item: MediaActivityEntry): string {
  const extra = secondaryMetaSummary(item)
  if (extra) return extra
  return userOutputSummary(item)
}

function compactId(raw: string): string {
  const s = raw.trim()
  if (s.length <= 16) return s
  return `${s.slice(0, 8)}…${s.slice(-6)}`
}

// Only return additional metadata not already shown in primaryMetaChips (zero repetition).
function secondaryMetaSummary(item: MediaActivityEntry): string {
  const m = item.meta
  if (!m) return ''
  const shownKeys = new Set(primaryMetaChips(item).map((c) => c.key))
  const parts: string[] = []
  if (m.aspect_ratio && !(shownKeys.has('spec') && !m.resolution)) {
    parts.push(`${isEn.value ? 'Ratio' : '画幅'} ${m.aspect_ratio}`)
  }
  if (m.mode && !shownKeys.has('mode')) {
    parts.push(formatMetaModeLabel(m.mode))
  }
  if (m.has_reference_image && !shownKeys.has('ref') && item.operation_label === 'image') {
    parts.push(isEn.value ? 'With reference image' : '含参考图')
  }
  if (m.voice_name && !shownKeys.has('voice')) {
    parts.push(`${isEn.value ? 'Voice' : '音色'} ${m.voice_name}`)
  }
  if (m.style) {
    parts.push(`${isEn.value ? 'Style' : '风格'} ${m.style}`)
  }
  return parts.join(' · ')
}

function userWalletDetailText(item: MediaActivityEntry): string {
  const isTeam = item.wallet_scope === 'team' || (item.team_id != null && item.team_id > 0)
  if (isTeam) {
    const name = item.team_name?.trim()
    if (name) {
      return isEn.value ? `${name} · Team Wallet` : `${name} · 团队钱包`
    }
    return isEn.value ? 'Team Wallet' : '团队钱包'
  }
  return isEn.value ? 'Personal Wallet' : '个人钱包'
}

function mediaDurationClass(item: MediaActivityEntry): string {
  const ms = item.duration_ms || 0
  if (ms <= 0) return 'text-gray-400 dark:text-zinc-500'
  // Per-capability sensible latency bands (sync TTS/voice vs async image/BGM vs video/director).
  const isHeavy = ['video', 'digital_human', 'director'].includes(item.operation_label)
  const isMedium = item.operation_label === 'image' || item.operation_label === 'bgm'
  const warn = isHeavy ? 60_000 : isMedium ? 20_000 : 3_000
  const slow = isHeavy ? 180_000 : isMedium ? 60_000 : 10_000
  const critical = isHeavy ? 360_000 : isMedium ? 180_000 : 30_000
  if (ms >= critical) return 'text-red-600 dark:text-red-400'
  if (ms >= slow) return 'text-orange-600 dark:text-orange-400'
  if (ms >= warn) return 'text-amber-600 dark:text-amber-400'
  return 'text-emerald-600 dark:text-emerald-400'
}

function opDisplay(op: string): string {
  switch (op) {
    case 'digital_human':
      return isEn.value ? 'Digital Human' : '数字人'
    case 'image':
      return isEn.value ? 'Image' : '生图'
    case 'video':
      return isEn.value ? 'Video' : '视频'
    case 'tts':
      return isEn.value ? 'TTS' : 'TTS 配音'
    case 'bgm':
      return isEn.value ? 'BGM' : 'BGM 配乐'
    case 'voice_enroll':
      return isEn.value ? 'Voice Clone' : '声音克隆'
    case 'director':
      return isEn.value ? 'AI Director' : 'AI 导演'
    default:
      return op || '—'
  }
}

function statusDisplay(st: string): string {
  switch (st) {
    case 'succeeded':
      return isEn.value ? 'Succeeded' : '成功'
    case 'in_progress':
      return isEn.value ? 'In Progress' : '进行中'
    case 'failed':
      return isEn.value ? 'Failed' : '失败'
    case 'pending_reconcile':
      return isEn.value ? 'Reconciling' : '对账中'
    case 'review':
      return isEn.value ? 'Review' : '待复核'
    default:
      return st || '—'
  }
}

function refundDisplay(label?: string): string {
  if (label === 'full') return isEn.value ? 'Full refund' : '已全额退还'
  if (label === 'partial') return isEn.value ? 'Partial refund' : '部分退还'
  return isEn.value ? 'None' : '无退款'
}

function userRefDisplay(item: MediaActivityEntry): string {
  if (item.resource_id && item.resource_id.trim()) {
    return item.resource_id.trim()
  }
  return `#${item.id}`
}

function userRefCopyValue(item: MediaActivityEntry): string {
  if (item.resource_id && item.resource_id.trim()) {
    return item.resource_id.trim()
  }
  return String(item.id)
}

function userOutputSummary(item: MediaActivityEntry): string {
  let base = ''
  const isFailed = item.status_label === 'failed'
  switch (item.operation_label) {
    case 'image':
      base = isFailed
        ? (isEn.value ? 'No image output generated' : '未生成图像产物')
        : (isEn.value ? 'Output saved to Image Studio' : '产物存入生图工坊')
      break
    case 'digital_human':
    case 'video':
      base = isFailed
        ? (isEn.value ? 'No video output generated' : '未生成视频产物')
        : (isEn.value ? 'Output saved to Video Studio' : '产物存入视频工坊')
      break
    case 'bgm':
      base =
        item.resource_id && item.status_label === 'succeeded'
          ? (isEn.value ? 'Audio saved · playable inline' : '音频已保存，支持在线试听')
          : isFailed
            ? (isEn.value ? 'Audio generation not completed' : '配乐未生成音频')
            : (isEn.value ? 'BGM synthesis task' : '音频生成任务')
      break
    case 'tts':
      base = item.resource_id
        ? (isEn.value ? 'Audio saved · playable inline' : '音频已保存，支持在线试听')
        : (isEn.value ? 'Streamed audio · not saved to canvas' : '实时流式返回，未存画布')
      break
    case 'voice_enroll':
      base = isEn.value ? 'Custom voice profile' : '自定义音色'
      break
    case 'director':
      base = isEn.value ? 'Canvas orchestration task' : '画布编排任务'
      break
    default:
      base = isEn.value ? 'Media generation task' : '媒体创作任务'
  }
  if (item.repeat_count > 1) {
    const merged = isEn.value ? `Merged ×${item.repeat_count}` : `同错合并 ×${item.repeat_count}`
    return `${base} · ${merged}`
  }
  return base
}

function userOriginPrimary(item: MediaActivityEntry): string {
  if (item.source_label === 'cli') {
    if (item.device_name && item.device_name.trim()) {
      return isEn.value ? `Device ${item.device_name.trim()}` : `设备 ${item.device_name.trim()}`
    }
    return isEn.value ? 'Authorized CLI terminal' : 'CLI 授权终端'
  }
  if (item.source_label === 'web_studio') {
    return isEn.value ? 'Web Creative Studio' : '网页创作工坊'
  }
  if (item.source_label === 'canvas') {
    return isEn.value ? 'Infinite Canvas' : '无限画布'
  }
  return sourceDisplay(item.source_label)
}

function userOriginSecondary(item: MediaActivityEntry): string {
  if (item.source_label === 'cli') {
    return isEn.value ? 'CLI invocation' : '命令行授权调用'
  }
  if (item.source_label === 'web_studio') {
    return isEn.value ? 'Browser studio task' : '网页端直接发起'
  }
  if (item.source_label === 'canvas') {
    return isEn.value ? 'Canvas workflow node' : '画布节点发起'
  }
  return ''
}

function userOutcomeText(item: MediaActivityEntry): string {
  if (item.status_label === 'failed') {
    if (item.user_error_hint && item.user_error_hint.trim()) {
      return item.user_error_hint.trim()
    }
    return isEn.value
      ? 'Request did not complete; settled according to billing policy.'
      : '调用未完成，未产生实际扣费或已按规则退还'
  }
  if (item.status_label === 'review') {
    if (item.user_error_hint && item.user_error_hint.trim()) {
      return item.user_error_hint.trim()
    }
    return isEn.value
      ? 'Pending billing review; final amount will sync automatically.'
      : '账单待系统复核，确认后自动更新结算'
  }
  if (item.status_label === 'in_progress') {
    return isEn.value
      ? 'Task running; settlement updates automatically upon completion.'
      : '任务执行中，完成后自动更新结算'
  }
  if (item.status_label === 'pending_reconcile') {
    return isEn.value
      ? 'Settlement reconciling; final bill will appear shortly.'
      : '结算对账中，完成后自动同步最终账单'
  }
  if (item.refund_label === 'partial') {
    return isEn.value ? 'Completed · partially settled with refund' : '执行完成 · 已按实扣部分结算'
  }
  if (item.charged_amount === 0) {
    return isEn.value ? 'Completed · no charge' : '执行完成 · 未产生扣费'
  }
  return isEn.value ? 'Completed · settled normally' : '执行完成 · 已正常结算'
}

function userOutcomeClass(item: MediaActivityEntry): string {
  if (item.status_label === 'failed') {
    return 'text-rose-600 dark:text-rose-300'
  }
  if (item.status_label === 'in_progress' || item.status_label === 'pending_reconcile' || item.status_label === 'review') {
    return 'text-amber-600 dark:text-amber-300'
  }
  return 'text-gray-600 dark:text-zinc-300'
}

function statusBadgeClass(st: string): string {
  switch (st) {
    case 'succeeded':
      return 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
    case 'in_progress':
      return 'bg-amber-500/12 text-amber-700 dark:text-amber-300'
    case 'failed':
      return 'bg-rose-500/12 text-rose-600 dark:text-rose-400'
    case 'pending_reconcile':
    case 'review':
      return 'bg-amber-500/12 text-amber-700 dark:text-amber-300'
    default:
      return 'bg-gray-100 text-gray-600 dark:bg-white/[0.06] dark:text-zinc-300'
  }
}

const displayCurrency = computed(() => {
  const firstWithCurrency = items.value.find((item) => Boolean(item.currency && item.currency.trim()))
  return firstWithCurrency?.currency?.trim().toUpperCase() || 'USD'
})

function formatMoney(amount: number, currency?: string): string {
  const normalized = (currency || displayCurrency.value || 'USD').toUpperCase()
  const prefix = normalized === 'CNY' ? '¥' : '$'
  return `${prefix}${Number(amount || 0).toFixed(4)}`
}

function formatDuration(ms: number): string {
  if (!ms || ms <= 0) return '—'
  if (ms < 1000) return `${ms}ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`
  const totalSec = Math.round(ms / 1000)
  const mins = Math.floor(totalSec / 60)
  const secs = totalSec % 60
  return secs > 0 ? `${mins}m ${secs}s` : `${mins}m`
}

function formatClockTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleTimeString(isEn.value ? 'en-US' : 'zh-CN', {
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  })
}

function formatFullTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString(isEn.value ? 'en-US' : 'zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  })
}

function formatTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString(isEn.value ? 'en-US' : 'zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  })
}

function formatShortTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString(isEn.value ? 'en-US' : 'zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

onMounted(() => {
  reloadAll()
})

onBeforeUnmount(() => {
  unmounted = true
  if (activeController) activeController.abort()
  if (loadMoreController) loadMoreController.abort()
  if (copiedTimer) clearTimeout(copiedTimer)
  closeAudioPlayer()
})
</script>
