<template>
  <div v-if="loading" class="flex items-center justify-center py-16">
    <LoadingSpinner size="lg" />
  </div>

  <div
    v-else-if="logs.length === 0"
    class="rounded-2xl border border-gray-200/80 bg-white py-14 text-center text-sm text-gray-500 dark:border-white/[0.08] dark:bg-white/[0.02] dark:text-zinc-400"
  >
    {{ t('dashboard.noUsageRecords') }}
  </div>

  <!-- Full-Width Activity Stream with Strictly Column-Aligned Expand Sub-rows -->
  <div
    v-else
    data-testid="usage-activity-feed"
    class="overflow-hidden rounded-2xl border border-gray-200/80 bg-white dark:border-white/[0.08] dark:bg-white/[0.02]"
  >
    <!-- Desktop Aligned Column Header (Sortable Model / Time + Batch IP Geo Action) -->
    <div
      :class="[
        'hidden items-center gap-4 border-b border-gray-100 bg-gray-50/70 px-4 py-2.5 text-[11px] font-medium text-gray-500 dark:border-white/[0.06] dark:bg-white/[0.02] dark:text-zinc-400 lg:grid',
        DESKTOP_GRID_TRACKS,
      ]"
    >
      <button
        type="button"
        data-testid="usage-feed-sort-model"
        class="inline-flex w-fit items-center gap-1 transition-colors hover:text-gray-900 dark:hover:text-white"
        @click="toggleSort('model')"
      >
        <span>{{ isEn ? 'Model' : '模型' }}</span>
        <span class="text-[10px]" :class="sortBy === 'model' ? 'text-violet-600 dark:text-violet-300' : 'opacity-40'">
          {{ sortBy === 'model' ? (sortOrder === 'asc' ? '↑' : '↓') : '↕' }}
        </span>
      </button>

      <div class="flex items-center justify-between gap-2">
        <button
          type="button"
          data-testid="usage-feed-sort-created_at"
          class="inline-flex items-center gap-1 transition-colors hover:text-gray-900 dark:hover:text-white"
          @click="toggleSort('created_at')"
        >
          <span>{{ isEn ? 'Time & API Key' : '时间与密钥' }}</span>
          <span class="text-[10px]" :class="sortBy === 'created_at' ? 'text-violet-600 dark:text-violet-300' : 'opacity-40'">
            {{ sortBy === 'created_at' ? (sortOrder === 'asc' ? '↑' : '↓') : '↕' }}
          </span>
        </button>
        <button
          v-if="pendingIpCount > 0"
          type="button"
          data-testid="usage-feed-batch-ip-geo"
          :disabled="batchIpGeoLoading"
          class="inline-flex items-center gap-1 rounded-full bg-violet-500/10 px-2 py-0.5 text-[10px] font-medium text-violet-700 transition-colors hover:bg-violet-500/20 disabled:opacity-50 dark:text-violet-300"
          :title="isEn ? 'Resolve IP regions on this page' : '批量解析本页 IP 归属地'"
          @click="handleBatchIpGeo"
        >
          <span>{{ batchIpGeoLoading ? (isEn ? 'Resolving...' : '解析中...') : (isEn ? `IP Geo (${pendingIpCount})` : `解析 IP (${pendingIpCount})`) }}</span>
        </button>
      </div>

      <span>{{ isEn ? 'Usage' : '用量' }}</span>
      <span>{{ isEn ? 'Latency' : '耗时' }}</span>
      <span class="text-right">{{ isEn ? 'Billed' : '实扣费用' }}</span>
      <span aria-hidden="true"></span>
    </div>

    <div class="divide-y divide-gray-100 dark:divide-white/[0.06]">
      <div v-for="log in logs" :key="log.id" :data-testid="`usage-feed-row-${log.id}`">
        <!-- Row Trigger: Everyday Essentials + At-a-Glance Feature Badges -->
        <button
          type="button"
          class="group block w-full px-4 py-3 text-left transition-colors duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-violet-500/50"
          :class="
            isExpanded(log.id)
              ? 'bg-violet-50/50 shadow-[inset_2px_0_0_0_rgba(139,92,246,0.65)] dark:bg-violet-500/[0.08]'
              : 'hover:bg-gray-50/80 dark:hover:bg-white/[0.03]'
          "
          :aria-expanded="isExpanded(log.id)"
          :aria-controls="`usage-log-detail-${log.id}`"
          @click="toggleExpand(log.id)"
        >
          <!-- Desktop 5+1 Aligned Row -->
          <div :class="['hidden items-center gap-4 lg:grid', DESKTOP_GRID_TRACKS]">
            <!-- Col 1: Model, Response Model, Group, Request Type & Feature Tags -->
            <div class="min-w-0">
              <div class="flex items-center gap-1.5">
                <p class="truncate font-mono text-[13px] font-semibold text-gray-900 dark:text-white" :title="log.model">
                  {{ log.model }}
                </p>
                <span
                  v-if="hasDistinctResponseModel(log)"
                  class="max-w-[120px] truncate font-mono text-[10.5px] text-gray-400 dark:text-zinc-500"
                  :title="`${isEn ? 'Response model' : '响应模型'}: ${log.response_model}`"
                >
                  ↳ {{ log.response_model }}
                </span>
              </div>
              <div class="mt-1 flex flex-wrap items-center gap-1">
                <span
                  v-if="log.group?.name"
                  class="rounded-md bg-violet-500/12 px-1.5 py-0.5 text-[10.5px] font-medium text-violet-700 dark:text-violet-300"
                >
                  {{ log.group.name }}
                </span>
                <span
                  class="rounded-md px-1.5 py-0.5 font-mono text-[10px] font-medium"
                  :class="requestTypeBadgeClass(log)"
                  :data-testid="`usage-request-type-${log.id}`"
                >
                  {{ formatRequestType(log) }}
                </span>
                <span
                  v-if="log.native_compaction_v2"
                  :data-testid="`usage-compaction-badge-${log.id}`"
                  class="rounded-md bg-cyan-500/12 px-1.5 py-0.5 text-[10px] font-medium text-cyan-700 ring-1 ring-inset ring-cyan-500/20 dark:bg-cyan-500/15 dark:text-cyan-300"
                >
                  {{ isEn ? 'Compaction' : '远程压缩' }}
                </span>
                <span
                  v-if="log.image_count > 0"
                  class="rounded-md bg-pink-500/12 px-1.5 py-0.5 font-mono text-[10px] font-medium text-pink-700 dark:text-pink-300"
                >
                  {{ isEn ? `Img ×${log.image_count}` : `生图 ×${log.image_count}` }}
                </span>
              </div>
            </div>

            <!-- Col 2: Time & API Key -->
            <div class="min-w-0">
              <p class="font-mono text-[12px] tabular-nums text-gray-800 dark:text-zinc-200">
                {{ formatShortTime(log.created_at) }}
              </p>
              <p
                class="mt-1 truncate text-[11px] text-gray-500 dark:text-zinc-400"
                :title="log.api_key?.name || undefined"
              >
                {{ log.api_key?.name || '—' }}
              </p>
            </div>

            <!-- Col 3: Token / Multimodal / Cache TTL Summary -->
            <div class="min-w-0 font-mono">
              <template v-if="isPureImageRow(log)">
                <p class="text-[12px] font-medium tabular-nums text-gray-800 dark:text-zinc-100">
                  {{ isEn ? `${log.image_count} image(s)` : `${log.image_count} 张图片` }}
                </p>
                <p class="mt-1 truncate text-[11px] text-gray-500 dark:text-zinc-400">
                  {{ log.image_output_size || log.image_size || '—' }}
                </p>
              </template>
              <template v-else>
                <div class="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-[12px] font-medium tabular-nums text-gray-800 dark:text-zinc-100">
                  <span>
                    {{ formatTokens(log.input_tokens || 0) }}
                    <span class="mx-0.5 text-gray-400 dark:text-zinc-500">→</span>
                    {{ formatTokens(log.output_tokens || 0) }}
                  </span>
                  <span
                    v-if="hasImageInputTokens(log)"
                    class="rounded bg-fuchsia-500/12 px-1 py-0.5 text-[10px] font-medium text-fuchsia-700 dark:text-fuchsia-300"
                    :title="isEn ? 'Image input tokens' : '图片输入 Token'"
                  >
                    {{ isEn ? 'ImgIn' : '图入' }} {{ formatTokens(log.image_input_tokens) }}
                  </span>
                  <span
                    v-if="hasImageOutputTokens(log)"
                    class="rounded bg-pink-500/12 px-1 py-0.5 text-[10px] font-medium text-pink-700 dark:text-pink-300"
                    :title="isEn ? 'Image output tokens' : '图片输出 Token'"
                  >
                    {{ isEn ? 'ImgOut' : '图出' }} {{ formatTokens(log.image_output_tokens) }}
                  </span>
                </div>
                <div class="mt-1 flex flex-wrap items-center gap-1 text-[10.5px] tabular-nums">
                  <span v-if="(log.cache_read_tokens || 0) > 0" class="text-sky-600 dark:text-sky-400">
                    {{ isEn ? 'Hit' : '缓读' }} {{ formatTokens(log.cache_read_tokens || 0) }}
                  </span>
                  <span v-if="(log.cache_creation_tokens || 0) > 0" class="text-amber-600 dark:text-amber-300">
                    {{ isEn ? 'Write' : '缓写' }} {{ formatTokens(log.cache_creation_tokens || 0) }}
                  </span>
                  <span
                    v-for="tier in cacheWriteTtlBadges(log)"
                    :key="tier"
                    :data-testid="`usage-cache-ttl-${log.id}-${tier}`"
                    class="rounded bg-amber-500/14 px-1 py-0.5 text-[9.5px] font-semibold text-amber-700 dark:bg-amber-500/20 dark:text-amber-300"
                  >
                    {{ tier }}
                  </span>
                  <span
                    v-if="(log.cache_read_tokens || 0) === 0 && (log.cache_creation_tokens || 0) === 0"
                    class="text-gray-500 dark:text-zinc-400"
                  >
                    {{ isEn ? 'Total' : '合计' }} {{ formatTokens(totalTokensOf(log)) }}
                  </span>
                </div>
              </template>
            </div>

            <!-- Col 4: Latency Health Gradient Bar + Severity-Colored Duration -->
            <div class="flex min-w-0 items-center gap-2 font-mono">
              <span
                v-if="log.duration_ms != null"
                class="h-7 w-1 shrink-0 rounded-full"
                :class="latencyBarClass(log)"
                :data-testid="`usage-latency-bar-${log.id}`"
                :title="latencyTooltip(log)"
                aria-hidden="true"
              />
              <p class="text-[12px] font-medium tabular-nums" :class="durationTextClass(log)">
                {{ formatDuration(log.duration_ms) }}
              </p>
            </div>

            <!-- Col 5: Billed Cost + Wallet Cost Tag + Fast Tier Bolt + Long Context Multiplier Badge -->
            <div class="min-w-0 text-right font-mono">
              <div class="flex items-center justify-end gap-1">
                <UsageServiceTierBadge :service-tier="log.service_tier" />
                <span
                  v-if="extraServiceTierTag(log)"
                  class="rounded bg-indigo-500/12 px-1 py-0.5 font-sans text-[10px] font-medium text-indigo-700 dark:text-indigo-300"
                >
                  {{ extraServiceTierTag(log) }}
                </span>
                <WalletScopeBadge
                  variant="cost-tag"
                  :scope="log.wallet_scope"
                  :team-id="log.team_id"
                  :team-name="log.team_name"
                />
                <p class="text-[13px] font-semibold tabular-nums text-gray-900 dark:text-white">
                  {{ usageCurrencySymbol(log) }}{{ formatCost(log.actual_cost) }}
                </p>
              </div>
              <div
                v-if="log.long_context_billing_applied || (hasCostDifference(log) && log.rate_multiplier)"
                class="mt-1 flex items-center justify-end gap-1"
              >
                <span
                  v-if="log.long_context_billing_applied"
                  :data-testid="`usage-long-context-${log.id}`"
                  class="rounded bg-amber-500/15 px-1.5 py-0.5 font-sans text-[10px] font-medium text-amber-700 ring-1 ring-inset ring-amber-500/25 dark:bg-amber-500/20 dark:text-amber-300"
                  :title="isEn ? 'Long-context tiered billing applied' : '已触发长上下文加倍计费'"
                >
                  {{ isEn ? 'Long ctx' : '长上下文' }}
                </span>
                <span
                  v-else-if="hasCostDifference(log) && log.rate_multiplier"
                  class="text-[10.5px] tabular-nums text-violet-600 dark:text-violet-300"
                >
                  {{ log.rate_multiplier }}x
                </span>
              </div>
            </div>

            <!-- Col 6: Expand Chevron -->
            <div class="flex items-center justify-end">
              <svg
                class="h-4 w-4 transition-transform duration-150"
                :class="
                  isExpanded(log.id)
                    ? 'rotate-180 text-violet-600 dark:text-violet-300'
                    : 'text-gray-400 group-hover:text-gray-600 dark:text-zinc-500 dark:group-hover:text-zinc-300'
                "
                viewBox="0 0 20 20"
                fill="none"
                stroke="currentColor"
                stroke-width="1.75"
                aria-hidden="true"
              >
                <path stroke-linecap="round" stroke-linejoin="round" d="M5.5 7.75 10 12.25l4.5-4.5" />
              </svg>
            </div>
          </div>

          <!-- Mobile / Tablet Compact 2-Row Summary (< lg) -->
          <div class="space-y-2 lg:hidden">
            <div class="flex items-start justify-between gap-3">
              <div class="min-w-0 flex-1">
                <p class="truncate font-mono text-[13px] font-semibold text-gray-900 dark:text-white">
                  {{ log.model }}
                </p>
                <div class="mt-1 flex flex-wrap items-center gap-1">
                  <span
                    v-if="log.group?.name"
                    class="rounded-md bg-violet-500/12 px-1.5 py-0.5 text-[10.5px] font-medium text-violet-700 dark:text-violet-300"
                  >
                    {{ log.group.name }}
                  </span>
                  <span class="rounded-md px-1.5 py-0.5 font-mono text-[10px] font-medium" :class="requestTypeBadgeClass(log)">
                    {{ formatRequestType(log) }}
                  </span>
                  <span
                    v-if="log.native_compaction_v2"
                    class="rounded-md bg-cyan-500/12 px-1.5 py-0.5 text-[10px] font-medium text-cyan-700 dark:text-cyan-300"
                  >
                    {{ isEn ? 'Compaction' : '远程压缩' }}
                  </span>
                </div>
              </div>

              <div class="flex shrink-0 items-center gap-2">
                <div class="text-right font-mono">
                  <div class="flex items-center justify-end gap-1">
                    <UsageServiceTierBadge :service-tier="log.service_tier" />
                    <WalletScopeBadge
                      variant="cost-tag"
                      :scope="log.wallet_scope"
                      :team-id="log.team_id"
                      :team-name="log.team_name"
                    />
                    <p class="text-[13px] font-semibold tabular-nums text-gray-900 dark:text-white">
                      {{ usageCurrencySymbol(log) }}{{ formatCost(log.actual_cost) }}
                    </p>
                  </div>
                  <div class="mt-0.5 flex items-center justify-end gap-1">
                    <span
                      v-if="log.long_context_billing_applied"
                      class="rounded bg-amber-500/15 px-1 py-0.5 font-sans text-[9.5px] font-medium text-amber-700 dark:text-amber-300"
                    >
                      {{ isEn ? 'Long' : '长上下文' }}
                    </span>
                    <p class="text-[11px] tabular-nums" :class="durationTextClass(log)">
                      {{ formatDuration(log.duration_ms) }}
                    </p>
                  </div>
                </div>
                <svg
                  class="h-4 w-4 shrink-0 transition-transform duration-150"
                  :class="
                    isExpanded(log.id)
                      ? 'rotate-180 text-violet-600 dark:text-violet-300'
                      : 'text-gray-400 dark:text-zinc-500'
                  "
                  viewBox="0 0 20 20"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.75"
                  aria-hidden="true"
                >
                  <path stroke-linecap="round" stroke-linejoin="round" d="M5.5 7.75 10 12.25l4.5-4.5" />
                </svg>
              </div>
            </div>

            <div class="flex flex-wrap items-center gap-x-2.5 gap-y-1 font-mono text-[11px] text-gray-500 dark:text-zinc-400">
              <span class="tabular-nums">{{ formatShortTime(log.created_at) }}</span>
              <span v-if="log.api_key?.name" class="truncate text-gray-600 dark:text-zinc-300">{{ log.api_key.name }}</span>
              <span v-if="!isPureImageRow(log)" class="tabular-nums">
                {{ formatTokens(log.input_tokens || 0) }} → {{ formatTokens(log.output_tokens || 0) }}
              </span>
              <span v-else class="tabular-nums">
                {{ isEn ? `${log.image_count} img` : `${log.image_count} 张图` }}
              </span>
              <span
                v-for="tier in cacheWriteTtlBadges(log)"
                :key="tier"
                class="rounded bg-amber-500/14 px-1 py-0.5 text-[9.5px] font-semibold text-amber-700 dark:text-amber-300"
              >
                {{ tier }}
              </span>
            </div>
          </div>
        </button>

        <!-- Column-Aligned Detail Sub-Row: Exact Same Grid Tracks as Parent Row (Zero Repetition) -->
        <div
          v-if="isExpanded(log.id)"
          :id="`usage-log-detail-${log.id}`"
          :data-testid="`usage-feed-detail-${log.id}`"
          class="border-t border-dashed border-gray-200/80 bg-gray-50/75 px-4 py-3 shadow-[inset_2px_0_0_0_rgba(139,92,246,0.65)] dark:border-white/[0.08] dark:bg-white/[0.025]"
        >
          <!-- Desktop: 1:1 Vertically Aligned Directly Under Each Parent Column -->
          <div :class="['hidden items-start gap-4 text-[11.5px] lg:grid', DESKTOP_GRID_TRACKS]">
            <!-- Under Col 1 (Model): Endpoint, Reasoning Effort & Client User-Agent -->
            <div class="min-w-0 space-y-1">
              <p class="truncate font-mono text-gray-800 dark:text-zinc-200" :title="log.inbound_endpoint || undefined">
                {{ log.inbound_endpoint || (isEn ? 'Default endpoint' : '默认接入端点') }}
              </p>
              <p v-if="log.reasoning_effort" class="text-[11px] text-gray-500 dark:text-zinc-400">
                {{ isEn ? 'Reasoning' : '推理档位' }} · {{ formatReasoningEffort(log.reasoning_effort) }}
              </p>
              <p
                v-if="log.user_agent"
                class="truncate text-[11px] text-gray-500 dark:text-zinc-400"
                :title="log.user_agent"
              >
                {{ isEn ? 'Client' : '客户端' }} · {{ formatUserAgentShort(log.user_agent) }}
              </p>
            </div>

            <!-- Under Col 2 (Time & Key): Full Timestamp, Client IP & Geo Lookup -->
            <div class="min-w-0 space-y-1 font-mono tabular-nums" @click.stop>
              <p class="text-gray-800 dark:text-zinc-200">
                {{ formatDateTime(log.created_at) }}
              </p>
              <div v-if="log.ip_address" class="text-[11px] text-gray-500 dark:text-zinc-400">
                <p>IP {{ log.ip_address }}</p>
                <IpGeoCell :ip="log.ip_address" />
              </div>
              <p v-else class="font-sans text-[11px] text-gray-400 dark:text-zinc-500">
                {{ isEn ? 'No source IP recorded' : '未记录来源 IP' }}
              </p>
            </div>

            <!-- Under Col 3 (Usage): Structured Per-Item Pricing & Cost Breakdown (Matches Legacy Hover Details) -->
            <div class="min-w-0 font-mono tabular-nums" :data-testid="`usage-pricing-breakdown-${log.id}`">
              <template v-if="isPureImageRow(log)">
                <div class="space-y-1">
                  <div class="flex items-center justify-between gap-3">
                    <span class="text-gray-500 dark:text-zinc-400">{{ isEn ? 'Billed size' : '计费规格' }}</span>
                    <span class="text-gray-800 dark:text-zinc-200">{{ formatImageBillingSize(log, t) }} · {{ formatImageSizeSource(log, t) }}</span>
                  </div>
                  <div v-if="formatImageSizeBreakdown(log)" class="flex items-center justify-between gap-3 text-[11px]">
                    <span class="text-gray-500 dark:text-zinc-400">{{ isEn ? 'Breakdown' : '尺寸分布' }}</span>
                    <span class="text-pink-600 dark:text-pink-300">{{ formatImageSizeBreakdown(log) }}</span>
                  </div>
                  <div class="flex items-center justify-between gap-3 text-[11px]">
                    <span class="text-gray-500 dark:text-zinc-400">{{ isEn ? 'Unit price' : '单张单价' }}</span>
                    <span class="text-sky-600 dark:text-sky-300">
                      {{ usageCurrencySymbol(log) }}{{ formatLineCost(imageUnitPrice(log)) }} / {{ isEn ? 'img' : '张' }}
                    </span>
                  </div>
                </div>
              </template>
              <template v-else-if="pricingBreakdownRows(log).length > 0">
                <div class="space-y-1 text-[11px]">
                  <div
                    v-for="row in pricingBreakdownRows(log)"
                    :key="row.key"
                    class="grid grid-cols-[minmax(0,1fr)_auto_auto] items-baseline gap-x-3"
                  >
                    <span class="truncate" :class="row.labelClass">
                      {{ row.label }}
                      <span class="ml-1 text-gray-800 dark:text-zinc-200">{{ row.amountText }}</span>
                    </span>
                    <span class="text-right text-[10.5px] text-gray-400 dark:text-zinc-500">
                      {{ row.unitPrice || '—' }}
                    </span>
                    <span class="min-w-[60px] text-right font-medium text-gray-800 dark:text-zinc-100">
                      {{ row.costText }}
                    </span>
                  </div>
                </div>
              </template>
              <template v-else>
                <p class="text-[11px] text-gray-500 dark:text-zinc-400">
                  {{ isEn ? 'Per-request pricing' : '按次固定计费' }} · {{ usageCurrencySymbol(log) }}{{ formatLineCost(log.total_cost) }}
                </p>
              </template>
            </div>

            <!-- Under Col 4 (Latency): Severity-Colored TTFT + Output Token Rate -->
            <div class="min-w-0 space-y-1 font-mono tabular-nums">
              <p :class="ttftTextClass(log)">
                {{ log.first_token_ms != null ? `${isEn ? 'TTFT' : '首字'} ${formatDuration(log.first_token_ms)}` : (isEn ? 'TTFT —' : '首字 —') }}
              </p>
              <p class="text-[11px] text-gray-500 dark:text-zinc-400" :data-testid="`usage-output-rate-${log.id}`">
                {{ formatUsageOutputRate(log) }}
              </p>
            </div>

            <!-- Under Col 5 (Billed): Standard Subtotal, Rate Multiplier, Savings, Billing Mode & Service Tier -->
            <div class="min-w-0 space-y-1 text-right font-mono tabular-nums">
              <div class="flex flex-wrap items-center justify-end gap-1.5">
                <span class="text-gray-700 dark:text-zinc-200">
                  {{ isEn ? 'Std' : '原价' }} {{ usageCurrencySymbol(log) }}{{ formatCost(log.total_cost) }}
                </span>
                <span
                  v-if="log.rate_multiplier && log.rate_multiplier !== 1"
                  class="text-violet-600 dark:text-violet-300"
                >
                  ×{{ log.rate_multiplier }}
                </span>
                <span
                  class="rounded px-1.5 py-0.5 font-sans text-[10px] font-medium"
                  :class="getBillingModeBadgeClass(getDisplayBillingMode(log))"
                >
                  {{ getBillingModeText(log) }}
                </span>
              </div>
              <p
                v-if="savedAmount(log) > 0"
                class="text-[11px] text-emerald-600 dark:text-emerald-400"
                :data-testid="`usage-saved-amount-${log.id}`"
              >
                {{ isEn ? 'Saved' : '折扣已省' }} {{ usageCurrencySymbol(log) }}{{ formatCost(savedAmount(log)) }}
              </p>
              <p class="font-sans text-[11px] text-gray-500 dark:text-zinc-400">
                {{ isEn ? 'Tier' : '服务等级' }} · {{ getUsageServiceTierLabel(log.service_tier, t) }}
              </p>
              <p class="font-sans text-[11px] text-gray-500 dark:text-zinc-400">
                {{
                  log.wallet_scope === 'team' || (log.team_id != null && log.team_id > 0)
                    ? (isEn
                        ? `Wallet · Team${log.team_name ? ` (${log.team_name})` : ''}`
                        : `扣费 · 团队${log.team_name ? `（${log.team_name}）` : ''}`)
                    : (isEn ? 'Wallet · Personal' : '扣费 · 个人')
                }}
              </p>
            </div>

            <!-- Under Col 6 (Chevron): Empty Spacer to Preserve Pixel Alignment -->
            <div aria-hidden="true"></div>
          </div>

          <!-- Mobile / Tablet Stacked Secondary Details (< lg) -->
          <dl class="grid grid-cols-2 gap-x-4 gap-y-2.5 text-xs lg:hidden" @click.stop>
            <div class="min-w-0">
              <dt class="text-[11px] text-gray-500 dark:text-zinc-400">{{ isEn ? 'Endpoint & Client' : '端点与客户端' }}</dt>
              <dd class="mt-0.5 truncate font-mono text-gray-900 dark:text-zinc-100">
                {{ log.inbound_endpoint || '—' }}
              </dd>
              <dd v-if="log.user_agent" class="mt-0.5 truncate text-[11px] text-gray-500 dark:text-zinc-400">
                {{ formatUserAgentShort(log.user_agent) }}
              </dd>
            </div>
            <div class="min-w-0">
              <dt class="text-[11px] text-gray-500 dark:text-zinc-400">{{ isEn ? 'Timestamp & IP' : '完整时间与 IP' }}</dt>
              <dd class="mt-0.5 font-mono tabular-nums text-gray-900 dark:text-zinc-100">
                {{ formatDateTime(log.created_at) }}
              </dd>
              <dd v-if="log.ip_address" class="mt-0.5 font-mono text-[11px] text-gray-500 dark:text-zinc-400">
                {{ log.ip_address }}
                <IpGeoCell :ip="log.ip_address" />
              </dd>
            </div>
            <div class="col-span-2 min-w-0">
              <dt class="text-[11px] text-gray-500 dark:text-zinc-400">{{ isEn ? 'Model Pricing Breakdown' : '分项计价明细' }}</dt>
              <dd v-if="!isPureImageRow(log) && pricingBreakdownRows(log).length > 0" class="mt-1 space-y-1 font-mono text-[11px] tabular-nums">
                <div
                  v-for="row in pricingBreakdownRows(log)"
                  :key="row.key"
                  class="grid grid-cols-[minmax(0,1fr)_auto_auto] items-baseline gap-x-2"
                >
                  <span class="truncate" :class="row.labelClass">
                    {{ row.label }}
                    <span class="ml-1 text-gray-900 dark:text-zinc-100">{{ row.amountText }}</span>
                  </span>
                  <span class="text-right text-[10.5px] text-gray-400 dark:text-zinc-500">{{ row.unitPrice || '—' }}</span>
                  <span class="text-right font-medium text-gray-900 dark:text-zinc-100">{{ row.costText }}</span>
                </div>
              </dd>
              <dd v-else-if="isPureImageRow(log)" class="mt-0.5 font-mono text-gray-900 dark:text-zinc-100">
                {{ formatImageBillingSize(log, t) }} · {{ usageCurrencySymbol(log) }}{{ formatLineCost(imageUnitPrice(log)) }}/{{ isEn ? 'img' : '张' }}
                <span v-if="formatImageSizeBreakdown(log)"> · {{ formatImageSizeBreakdown(log) }}</span>
              </dd>
              <dd v-else class="mt-0.5 font-mono text-gray-900 dark:text-zinc-100">
                {{ usageCurrencySymbol(log) }}{{ formatLineCost(log.total_cost) }}
              </dd>
            </div>
            <div class="min-w-0">
              <dt class="text-[11px] text-gray-500 dark:text-zinc-400">{{ isEn ? 'TTFT & Speed' : '首字与速率' }}</dt>
              <dd class="mt-0.5 font-mono tabular-nums" :class="ttftTextClass(log)">
                {{ log.first_token_ms != null ? formatDuration(log.first_token_ms) : '—' }}
                <span class="ml-1 text-gray-500 dark:text-zinc-400">· {{ formatUsageOutputRate(log) }}</span>
              </dd>
            </div>
            <div class="min-w-0">
              <dt class="text-[11px] text-gray-500 dark:text-zinc-400">{{ isEn ? 'Settlement' : '账单核算' }}</dt>
              <dd class="mt-0.5 font-mono tabular-nums text-gray-900 dark:text-zinc-100">
                {{ isEn ? 'Std' : '原价' }} {{ usageCurrencySymbol(log) }}{{ formatCost(log.total_cost) }}
                <span v-if="log.rate_multiplier && log.rate_multiplier !== 1" class="text-violet-600 dark:text-violet-300">×{{ log.rate_multiplier }}</span>
              </dd>
              <dd class="mt-0.5 text-[10.5px] text-gray-500 dark:text-zinc-400">
                {{ getBillingModeText(log) }} · {{ getUsageServiceTierLabel(log.service_tier, t) }}
              </dd>
            </div>
          </dl>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import WalletScopeBadge from '@/components/common/WalletScopeBadge.vue'
import IpGeoCell from '@/components/common/IpGeoCell.vue'
import UsageServiceTierBadge from '@/components/admin/usage/UsageServiceTierBadge.vue'
import { formatDateTime, formatReasoningEffort, formatTokensK as formatTokens } from '@/utils/format'
import {
  getBillingModeBadgeClass,
  getBillingModeLabel,
  getDisplayBillingMode,
  imageUnitPrice,
  isImageUsage,
} from '@/utils/billingMode'
import {
  formatImageBillingSize,
  formatImageSizeBreakdown,
  formatImageSizeSource,
  hasImageInputTokens,
  hasImageOutputTokens,
  textInputTokens,
  textOutputTokens,
} from '@/utils/imageUsage'
import {
  LATENCY_BAR_CLASSES,
  LATENCY_BAR_FROM_CLASSES,
  LATENCY_BAR_TO_CLASSES,
  LATENCY_TEXT_CLASSES,
  durationSeverity,
  firstTokenSeverity,
  formatUsageOutputRate,
} from '@/utils/latencyHealth'
import { formatTokenPricePerMillion, usageCurrencySymbol } from '@/utils/usagePricing'
import { resolveUsageRequestType } from '@/utils/usageRequestType'
import { getUsageServiceTierLabel, normalizeUsageServiceTier } from '@/utils/usageServiceTier'
import { fetchBatch, getEntry } from '@/utils/ipGeoLookup'
import type { UsageLog } from '@/types'

// Shared grid track template used verbatim by header, summary row, and expanded detail sub-row
// so every secondary detail aligns pixel-for-pixel directly beneath its parent column.
const DESKTOP_GRID_TRACKS =
  'lg:grid-cols-[minmax(205px,1.95fr)_minmax(215px,1.75fr)_minmax(270px,2.3fr)_minmax(100px,0.85fr)_minmax(145px,1.15fr)_28px]'

const props = withDefaults(
  defineProps<{
    logs: UsageLog[]
    loading: boolean
    sortBy?: string
    sortOrder?: 'asc' | 'desc'
  }>(),
  {
    sortBy: 'created_at',
    sortOrder: 'desc',
  }
)

const emit = defineEmits<{
  (e: 'sort', key: string, order: 'asc' | 'desc'): void
  (e: 'ipGeoBatchFailed'): void
}>()

const { t, locale } = useI18n()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const expandedId = ref<number | null>(null)
const batchIpGeoLoading = ref(false)

watch(
  () => props.logs,
  (list) => {
    if (expandedId.value != null && !list.some((item) => item.id === expandedId.value)) {
      expandedId.value = null
    }
  }
)

function toggleSort(key: string): void {
  const nextOrder: 'asc' | 'desc' =
    props.sortBy === key ? (props.sortOrder === 'desc' ? 'asc' : 'desc') : 'desc'
  emit('sort', key, nextOrder)
}

const pendingIps = computed(() => {
  const set = new Set<string>()
  for (const log of props.logs) {
    const ip = log.ip_address?.trim()
    if (!ip) continue
    const entry = getEntry(ip)
    if (entry.status === 'idle' || entry.status === 'error') {
      set.add(ip)
    }
  }
  return Array.from(set)
})

const pendingIpCount = computed(() => pendingIps.value.length)

async function handleBatchIpGeo(): Promise<void> {
  if (batchIpGeoLoading.value || pendingIps.value.length === 0) return
  batchIpGeoLoading.value = true
  try {
    await fetchBatch(pendingIps.value)
  } catch {
    emit('ipGeoBatchFailed')
  } finally {
    batchIpGeoLoading.value = false
  }
}

function isExpanded(id: number): boolean {
  return expandedId.value === id
}

function toggleExpand(id: number): void {
  expandedId.value = expandedId.value === id ? null : id
}

function hasDistinctResponseModel(log: UsageLog): boolean {
  const resp = log.response_model?.trim()
  return Boolean(resp && resp !== log.model)
}

function isPureImageRow(log: UsageLog): boolean {
  return isImageUsage(log) && (log.input_tokens || 0) === 0 && (log.output_tokens || 0) === 0
}

function totalTokensOf(log: UsageLog): number {
  return (log.input_tokens || 0) + (log.output_tokens || 0) + (log.cache_read_tokens || 0) + (log.cache_creation_tokens || 0)
}

function cacheWriteTtlBadges(log: UsageLog): string[] {
  const tiers: string[] = []
  if ((log.cache_creation_5m_tokens || 0) > 0) tiers.push('5m')
  if ((log.cache_creation_30m_tokens || 0) > 0) tiers.push('30m')
  if ((log.cache_creation_1h_tokens || 0) > 0) tiers.push('1h')
  if ((log.cache_creation_12h_tokens || 0) > 0) tiers.push('12h')
  return tiers
}

function latencyBarClass(log: UsageLog): string {
  const dur = log.duration_ms ?? 0
  const durSev = durationSeverity(dur)
  if (log.first_token_ms != null && log.first_token_ms > 0) {
    const ttftSev = firstTokenSeverity(log.first_token_ms)
    return `bg-gradient-to-b ${LATENCY_BAR_FROM_CLASSES[ttftSev]} ${LATENCY_BAR_TO_CLASSES[durSev]}`
  }
  return LATENCY_BAR_CLASSES[durSev]
}

function durationTextClass(log: UsageLog): string {
  if (log.duration_ms == null) return 'text-gray-400 dark:text-zinc-500'
  return LATENCY_TEXT_CLASSES[durationSeverity(log.duration_ms)]
}

function ttftTextClass(log: UsageLog): string {
  if (log.first_token_ms == null) return 'text-gray-400 dark:text-zinc-500'
  return LATENCY_TEXT_CLASSES[firstTokenSeverity(log.first_token_ms)]
}

function latencyTooltip(log: UsageLog): string {
  const total = formatDuration(log.duration_ms)
  if (log.first_token_ms != null) {
    const ttft = formatDuration(log.first_token_ms)
    return isEn.value ? `TTFT ${ttft} → Total ${total}` : `首字 ${ttft} → 总耗时 ${total}`
  }
  return isEn.value ? `Total ${total}` : `总耗时 ${total}`
}

function extraServiceTierTag(log: UsageLog): string {
  const tier = normalizeUsageServiceTier(log.service_tier)
  if (tier === 'ultrafast') return isEn.value ? 'Ultrafast' : '超极速'
  if (tier === 'flex') return isEn.value ? 'Flex' : '弹性'
  return ''
}

function hasCostDifference(log: UsageLog): boolean {
  const actual = Number(log.actual_cost || 0)
  const standard = Number(log.total_cost || 0)
  return Math.abs(standard - actual) > 0.00005
}

function getBillingModeText(log: UsageLog): string {
  return getBillingModeLabel(getDisplayBillingMode(log), t)
}

interface PricingBreakdownRow {
  key: string
  label: string
  labelClass: string
  amountText: string
  unitPrice: string
  costText: string
}

function formatLineCost(val?: number | null): string {
  const num = Number(val || 0)
  if (num > 0 && num < 0.0001) return num.toFixed(6)
  return num.toFixed(4)
}

function formatPerMillion(cost: number | null | undefined, tokens: number | null | undefined): string {
  const raw = formatTokenPricePerMillion(cost, tokens, { fractionDigits: 2, emptyValue: '' })
  return raw ? `${raw}/1M` : ''
}

function pricingBreakdownRows(log: UsageLog): PricingBreakdownRow[] {
  const sym = usageCurrencySymbol(log)
  const rows: PricingBreakdownRow[] = []

  const txtIn = textInputTokens(log)
  const imgIn = hasImageInputTokens(log) ? log.image_input_tokens : 0
  if (txtIn > 0 || (log.input_cost || 0) > 0) {
    const tokens = txtIn > 0 ? txtIn : (log.input_tokens || 0)
    rows.push({
      key: 'input',
      label: isEn.value ? 'Input' : '输入',
      labelClass: 'text-gray-500 dark:text-zinc-400',
      amountText: tokens.toLocaleString(),
      unitPrice: formatPerMillion(log.input_cost, tokens),
      costText: `${sym}${formatLineCost(log.input_cost)}`,
    })
  }
  if (imgIn > 0) {
    rows.push({
      key: 'img_in',
      label: isEn.value ? 'Img In' : '图片入',
      labelClass: 'text-fuchsia-600 dark:text-fuchsia-300',
      amountText: imgIn.toLocaleString(),
      unitPrice: formatPerMillion(log.image_input_cost, imgIn),
      costText: `${sym}${formatLineCost(log.image_input_cost)}`,
    })
  }

  const txtOut = textOutputTokens(log)
  const imgOut = hasImageOutputTokens(log) ? log.image_output_tokens : 0
  if (txtOut > 0 || (log.output_cost || 0) > 0) {
    const tokens = txtOut > 0 ? txtOut : (log.output_tokens || 0)
    rows.push({
      key: 'output',
      label: isEn.value ? 'Output' : '输出',
      labelClass: 'text-gray-500 dark:text-zinc-400',
      amountText: tokens.toLocaleString(),
      unitPrice: formatPerMillion(log.output_cost, tokens),
      costText: `${sym}${formatLineCost(log.output_cost)}`,
    })
  }
  if (imgOut > 0) {
    rows.push({
      key: 'img_out',
      label: isEn.value ? 'Img Out' : '图片出',
      labelClass: 'text-pink-600 dark:text-pink-300',
      amountText: imgOut.toLocaleString(),
      unitPrice: formatPerMillion(log.image_output_cost, imgOut),
      costText: `${sym}${formatLineCost(log.image_output_cost)}`,
    })
  }

  if ((log.cache_read_tokens || 0) > 0) {
    rows.push({
      key: 'cache_read',
      label: isEn.value ? 'Cache Hit' : '缓读',
      labelClass: 'text-sky-600 dark:text-sky-400',
      amountText: (log.cache_read_tokens || 0).toLocaleString(),
      unitPrice: formatPerMillion(log.cache_read_cost, log.cache_read_tokens),
      costText: `${sym}${formatLineCost(log.cache_read_cost)}`,
    })
  }

  if ((log.cache_creation_tokens || 0) > 0) {
    rows.push({
      key: 'cache_write',
      label: isEn.value ? 'Cache Write' : '缓写',
      labelClass: 'text-amber-600 dark:text-amber-300',
      amountText: (log.cache_creation_tokens || 0).toLocaleString(),
      unitPrice: formatPerMillion(log.cache_creation_cost, log.cache_creation_tokens),
      costText: `${sym}${formatLineCost(log.cache_creation_cost)}`,
    })
  }

  return rows
}

function savedAmount(log: UsageLog): number {
  const diff = Number(log.total_cost || 0) - Number(log.actual_cost || 0)
  return diff > 0.00005 ? diff : 0
}

function formatRequestType(log: UsageLog): string {
  const kind = resolveUsageRequestType(log)
  if (kind === 'ws_v2') return 'WS'
  if (kind === 'live') return 'Live'
  if (kind === 'cyber') return 'Cyber'
  if (kind === 'stream') return isEn.value ? 'Stream' : '流式'
  if (kind === 'sync') return isEn.value ? 'Sync' : '同步'
  return kind.toUpperCase()
}

function requestTypeBadgeClass(log: UsageLog): string {
  const kind = resolveUsageRequestType(log)
  if (kind === 'cyber') return 'bg-red-500/12 text-red-700 dark:bg-red-500/18 dark:text-red-300'
  if (kind === 'live') return 'bg-emerald-500/12 text-emerald-700 dark:bg-emerald-500/18 dark:text-emerald-300'
  if (kind === 'ws_v2') return 'bg-purple-500/12 text-purple-700 dark:bg-purple-500/18 dark:text-purple-300'
  if (kind === 'stream') return 'bg-sky-500/12 text-sky-700 dark:bg-sky-500/18 dark:text-sky-300'
  return 'bg-gray-100 text-gray-600 dark:bg-white/[0.08] dark:text-zinc-300'
}

function formatUserAgentShort(ua: string): string {
  const trimmed = ua.trim()
  if (!trimmed) return ''
  const firstToken = trimmed.split(/\s+/)[0] || trimmed
  return firstToken.length > 32 ? `${firstToken.slice(0, 32)}…` : firstToken
}

function formatCost(val?: number | null): string {
  return Number(val || 0).toFixed(4)
}

function formatDuration(ms?: number | null): string {
  if (ms == null || ms <= 0) return '—'
  if (ms < 1000) return `${ms}ms`
  return `${(ms / 1000).toFixed(2)}s`
}

function formatShortTime(val: string): string {
  const d = new Date(val)
  if (Number.isNaN(d.getTime())) return val
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}
</script>
