<template>
  <AppLayout>
    <div class="mx-auto max-w-7xl space-y-5">
      <!-- Page Header & Segmented Sub-Navigation -->
      <div class="flex flex-wrap items-center justify-between gap-4">
        <div class="min-w-0">
          <div class="flex items-center gap-2.5">
            <h1 class="text-2xl font-bold tracking-tight text-gray-900 dark:text-white">
              {{ t('team.admin.title') }}
            </h1>
            <span
              v-if="adminTab === 'teams' && !loading"
              class="inline-flex items-center rounded-full bg-gray-100 px-2.5 py-0.5 text-xs font-medium tabular-nums text-gray-600 dark:bg-white/[0.08] dark:text-zinc-300"
            >
              {{ teams.length }}
            </span>
          </div>
          <p class="mt-1 text-sm text-gray-500 dark:text-zinc-400">
            {{ t('team.admin.subtitle') }}
          </p>
        </div>

        <div class="flex shrink-0 flex-wrap items-center gap-2.5">
          <!-- Segmented Tab Switcher -->
          <div
            class="inline-flex items-center rounded-full border border-gray-200/90 bg-gray-100/80 p-1 dark:border-white/10 dark:bg-white/[0.05]"
            role="tablist"
            aria-label="Team Admin Tabs"
          >
            <button
              type="button"
              role="tab"
              :aria-selected="adminTab === 'teams'"
              data-test="admin-tab-teams"
              class="rounded-full px-4 py-1.5 text-xs font-medium transition-all"
              :class="adminTab === 'teams'
                ? 'bg-white text-gray-900 shadow-sm dark:bg-white dark:text-zinc-950'
                : 'text-gray-500 hover:text-gray-800 dark:text-zinc-400 dark:hover:text-white'"
              @click="adminTab = 'teams'"
            >
              {{ t('team.admin.tabTeams') }}
            </button>
            <button
              type="button"
              role="tab"
              :aria-selected="adminTab === 'voice_capacity'"
              data-test="admin-tab-voice-capacity"
              class="inline-flex items-center gap-1.5 rounded-full px-4 py-1.5 text-xs font-medium transition-all"
              :class="adminTab === 'voice_capacity'
                ? 'bg-white text-gray-900 shadow-sm dark:bg-white dark:text-zinc-950'
                : 'text-gray-500 hover:text-gray-800 dark:text-zinc-400 dark:hover:text-white'"
              @click="switchAdminTab('voice_capacity')"
            >
              <span>声纹扩容申请</span>
              <span
                v-if="pendingVoiceCapacityCount > 0"
                data-test="admin-voice-capacity-pending-badge"
                class="inline-flex min-w-[18px] items-center justify-center rounded-full bg-amber-500 px-1.5 py-0.5 font-mono text-[10px] font-bold leading-none text-white"
              >
                {{ pendingVoiceCapacityCount }}
              </span>
            </button>
            <button
              type="button"
              role="tab"
              :aria-selected="adminTab === 'redeem_codes'"
              data-test="admin-tab-redeem-codes"
              class="rounded-full px-4 py-1.5 text-xs font-medium transition-all"
              :class="adminTab === 'redeem_codes'
                ? 'bg-white text-gray-900 shadow-sm dark:bg-white dark:text-zinc-950'
                : 'text-gray-500 hover:text-gray-800 dark:text-zinc-400 dark:hover:text-white'"
              @click="switchAdminTab('redeem_codes')"
            >
              {{ t('team.admin.tabRedeemCodes') }}
            </button>
          </div>

          <button
            v-if="adminTab === 'teams' || adminTab === 'voice_capacity'"
            type="button"
            class="inline-flex items-center gap-1.5 rounded-full border border-gray-200 bg-white px-3.5 py-2 text-xs font-medium text-gray-700 transition hover:border-gray-300 hover:bg-gray-50 disabled:opacity-50 dark:border-white/12 dark:bg-white/[0.04] dark:text-zinc-200 dark:hover:border-white/25 dark:hover:bg-white/[0.08]"
            :disabled="loading || loadingCapacityRequests"
            @click="adminTab === 'voice_capacity' ? loadVoiceCapacityRequests() : refreshTeamsAndCapacity()"
          >
            <svg
              class="h-3.5 w-3.5"
              :class="loading || loadingCapacityRequests ? 'animate-spin' : ''"
              fill="none"
              viewBox="0 0 24 24"
              stroke="currentColor"
              stroke-width="2"
            >
              <path stroke-linecap="round" stroke-linejoin="round" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15" />
            </svg>
            <span>{{ t('team.common.refresh') }}</span>
          </button>
        </div>
      </div>

      <!-- Enterprise Redeem Codes Panel -->
      <AdminTeamRedeemCodesPanel v-if="adminTab === 'redeem_codes'" />

      <!-- Team Voice Capacity Expansion Requests Panel -->
      <div
        v-else-if="adminTab === 'voice_capacity'"
        data-test="admin-voice-capacity-panel"
        class="space-y-4"
      >
        <div class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-white/[0.08] dark:bg-dark-800">
          <div class="flex flex-wrap items-center justify-between gap-3">
            <div>
              <h2 class="text-base font-semibold text-gray-900 dark:text-white">团队声纹上限扩容申请</h2>
              <p class="mt-0.5 text-xs text-gray-500 dark:text-zinc-400">
                每个团队默认享有 3 个共享声纹基础上限（若团队会员等级更高则取较高值）。审批通过后立即提升该团队基础声纹上限。
              </p>
            </div>
            <div class="inline-flex items-center rounded-full border border-gray-200 bg-gray-50 p-0.5 text-xs dark:border-white/10 dark:bg-dark-900/60">
              <button
                v-for="opt in capacityStatusFilterOptions"
                :key="opt.value"
                type="button"
                class="rounded-full px-3 py-1 font-medium transition"
                :class="capacityStatusFilter === opt.value
                  ? 'bg-white text-gray-900 shadow-xs dark:bg-white dark:text-zinc-950'
                  : 'text-gray-500 hover:text-gray-800 dark:text-zinc-400 dark:hover:text-white'"
                @click="setCapacityStatusFilter(opt.value)"
              >
                {{ opt.label }}
              </button>
            </div>
          </div>

          <div class="mt-4 overflow-x-auto">
            <table class="min-w-full divide-y divide-gray-100 text-xs dark:divide-dark-700">
              <thead>
                <tr class="text-left text-[11px] font-medium text-gray-500 dark:text-zinc-400">
                  <th class="py-2.5 pr-4">申请团队</th>
                  <th class="py-2.5 pr-4">申请人</th>
                  <th class="py-2.5 pr-4">上限变更</th>
                  <th class="py-2.5 pr-4">申请原因</th>
                  <th class="py-2.5 pr-4">状态</th>
                  <th class="py-2.5 pr-4">提交时间</th>
                  <th class="py-2.5 text-right">操作</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
                <tr v-if="loadingCapacityRequests">
                  <td colspan="7" class="py-8 text-center text-gray-400">加载中…</td>
                </tr>
                <tr v-else-if="voiceCapacityRequests.length === 0">
                  <td colspan="7" class="py-8 text-center text-gray-400">暂无符合条件的扩容申请</td>
                </tr>
                <tr v-for="req in voiceCapacityRequests" :key="req.id" class="hover:bg-gray-50/60 dark:hover:bg-white/[0.02]">
                  <td class="whitespace-nowrap py-3 pr-4">
                    <div class="font-medium text-gray-900 dark:text-white">{{ req.team_name || `团队 #${req.team_id}` }}</div>
                    <div class="font-mono text-[11px] text-gray-400">#{{ req.team_id }}</div>
                  </td>
                  <td class="whitespace-nowrap py-3 pr-4">
                    <div class="font-medium text-gray-800 dark:text-zinc-200">{{ req.requester_name || `#${req.requester_user_id}` }}</div>
                    <div v-if="req.requester_email" class="text-[11px] text-gray-400">{{ req.requester_email }}</div>
                  </td>
                  <td class="whitespace-nowrap py-3 pr-4 font-mono tabular-nums">
                    <span class="text-gray-500 dark:text-zinc-400">{{ req.current_limit }}</span>
                    <span class="mx-1 text-gray-300 dark:text-zinc-600">→</span>
                    <span class="font-semibold text-primary-600 dark:text-primary-400">{{ req.requested_limit }}</span>
                    <span
                      v-if="req.status === 'approved' && (req.approved_limit ?? 0) > 0"
                      class="ml-1.5 rounded bg-emerald-50 px-1.5 py-0.5 text-[10px] font-semibold text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300"
                    >
                      批复 {{ req.approved_limit }}
                    </span>
                  </td>
                  <td class="max-w-xs py-3 pr-4 text-gray-600 dark:text-zinc-300">
                    <div>{{ req.reason || '—' }}</div>
                    <div v-if="req.review_note" class="mt-0.5 text-[11px] text-gray-400">
                      审批备注：{{ req.review_note }}
                    </div>
                  </td>
                  <td class="whitespace-nowrap py-3 pr-4">
                    <span class="inline-flex rounded-full px-2 py-0.5 text-[11px] font-medium" :class="capacityStatusClass(req.status)">
                      {{ capacityStatusLabel(req.status) }}
                    </span>
                  </td>
                  <td class="whitespace-nowrap py-3 pr-4 text-gray-500 tabular-nums dark:text-zinc-400">
                    {{ formatDateTime(req.created_at) }}
                  </td>
                  <td class="whitespace-nowrap py-3 text-right">
                    <div v-if="req.status === 'pending'" class="inline-flex items-center gap-1.5">
                      <button
                        type="button"
                        :data-test="`admin-approve-capacity-${req.id}`"
                        class="rounded-lg bg-emerald-600 px-2.5 py-1 text-xs font-medium text-white transition hover:bg-emerald-700"
                        @click="openCapacityReviewModal(req, 'approve')"
                      >
                        批准扩容
                      </button>
                      <button
                        type="button"
                        :data-test="`admin-reject-capacity-${req.id}`"
                        class="rounded-lg border border-rose-200 px-2.5 py-1 text-xs font-medium text-rose-600 transition hover:bg-rose-50 dark:border-rose-500/30 dark:text-rose-300 dark:hover:bg-rose-500/10"
                        @click="openCapacityReviewModal(req, 'reject')"
                      >
                        驳回
                      </button>
                    </div>
                    <span v-else class="text-[11px] text-gray-400">
                      {{ req.reviewed_at ? formatDateTime(req.reviewed_at) : '—' }}
                    </span>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>

      <!-- Teams Overview & Table -->
      <template v-else>
        <!-- Pending Voice Capacity Requests Alert Banner -->
        <div
          v-if="pendingVoiceCapacityCount > 0"
          class="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-amber-200/80 bg-amber-50/80 px-4 py-3 text-xs text-amber-900 dark:border-amber-500/25 dark:bg-amber-500/10 dark:text-amber-200"
        >
          <div class="flex items-center gap-2">
            <span class="inline-flex h-2 w-2 rounded-full bg-amber-500" />
            <span>
              当前有 <strong class="font-mono font-semibold">{{ pendingVoiceCapacityCount }}</strong> 条团队声纹上限扩容申请待审批，审批通过后将立即生效。
            </span>
          </div>
          <button
            type="button"
            class="rounded-lg bg-amber-600 px-3 py-1.5 text-xs font-medium text-white transition hover:bg-amber-700"
            @click="switchAdminTab('voice_capacity')"
          >
            立即处理
          </button>
        </div>

        <!-- 4-Card Summary KPI Strip -->
        <div class="grid grid-cols-2 gap-3.5 lg:grid-cols-4">
          <div class="rounded-2xl border border-gray-200/80 bg-white p-4 shadow-sm shadow-gray-900/[0.02] dark:border-white/[0.08] dark:bg-dark-800">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-medium text-gray-500 dark:text-zinc-400">团队总数</span>
              <span class="flex h-7 w-7 items-center justify-center rounded-lg bg-emerald-50 text-emerald-600 dark:bg-emerald-500/15 dark:text-emerald-400">
                <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M17 20h5v-2a3 3 0 00-5.356-1.857M17 20H7m10 0v-2c0-.656-.126-1.283-.356-1.857M7 20H2v-2a3 3 0 015.356-1.857M7 20v-2c0-.656.126-1.283.356-1.857m0 0a5.002 5.002 0 019.288 0M15 7a3 3 0 11-6 0 3 3 0 016 0z" />
                </svg>
              </span>
            </div>
            <p class="mt-2.5 font-mono text-2xl font-bold tabular-nums text-gray-900 dark:text-white">
              {{ teamStats.total }}
            </p>
            <p class="mt-1.5 flex flex-wrap items-center gap-2 text-[11px] text-gray-500 dark:text-zinc-400">
              <span class="inline-flex items-center gap-1 text-emerald-600 dark:text-emerald-400">
                <span class="h-1.5 w-1.5 rounded-full bg-emerald-500" />
                正常 {{ teamStats.active }}
              </span>
              <span v-if="teamStats.suspended > 0" class="inline-flex items-center gap-1 text-amber-600 dark:text-amber-400">
                <span class="h-1.5 w-1.5 rounded-full bg-amber-500" />
                冻结 {{ teamStats.suspended }}
              </span>
              <span v-if="teamStats.archived > 0" class="text-gray-400 dark:text-zinc-500">
                归档 {{ teamStats.archived }}
              </span>
            </p>
          </div>

          <div class="rounded-2xl border border-gray-200/80 bg-white p-4 shadow-sm shadow-gray-900/[0.02] dark:border-white/[0.08] dark:bg-dark-800">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-medium text-gray-500 dark:text-zinc-400">团队钱包总余额</span>
              <span class="flex h-7 w-7 items-center justify-center rounded-lg bg-sky-50 text-sky-600 dark:bg-sky-500/15 dark:text-sky-400">
                <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M3 10h18M7 15h1m4 0h1m-7 4h12a3 3 0 003-3V8a3 3 0 00-3-3H6a3 3 0 00-3 3v8a3 3 0 003 3z" />
                </svg>
              </span>
            </div>
            <p class="mt-2.5 font-mono text-2xl font-bold tabular-nums text-gray-900 dark:text-white">
              ${{ formatCredit(teamStats.totalBalance) }}
            </p>
            <p class="mt-1.5 text-[11px] tabular-nums text-gray-500 dark:text-zinc-400">
              <template v-if="teamStats.totalFrozen > 0">
                冻结中 ${{ formatCredit(teamStats.totalFrozen) }}
              </template>
              <template v-else>
                无异常冻结资金
              </template>
            </p>
          </div>

          <div class="rounded-2xl border border-gray-200/80 bg-white p-4 shadow-sm shadow-gray-900/[0.02] dark:border-white/[0.08] dark:bg-dark-800">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-medium text-gray-500 dark:text-zinc-400">团队实时并发负载</span>
              <span class="flex h-7 w-7 items-center justify-center rounded-lg bg-violet-50 text-violet-600 dark:bg-violet-500/15 dark:text-violet-300">
                <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M13 10V3L4 14h7v7l9-11h-7z" />
                </svg>
              </span>
            </div>
            <p class="mt-2.5 font-mono text-2xl font-bold tabular-nums" :class="teamStatsConcurrencyClass">
              {{ teamStats.currentConcurrency }}
              <span class="text-sm font-medium text-gray-400 dark:text-zinc-500">
                / {{ teamStats.totalConcurrencyCap }}
              </span>
            </p>
            <p class="mt-1.5 text-[11px] text-gray-500 dark:text-zinc-400">
              新建团队默认总并发池 50 · 成员默认 5（与个人取高）
            </p>
          </div>

          <div class="rounded-2xl border border-gray-200/80 bg-white p-4 shadow-sm shadow-gray-900/[0.02] dark:border-white/[0.08] dark:bg-dark-800">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-medium text-gray-500 dark:text-zinc-400">成员与订阅概况</span>
              <span class="flex h-7 w-7 items-center justify-center rounded-lg bg-indigo-50 text-indigo-600 dark:bg-indigo-500/15 dark:text-indigo-300">
                <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z" />
                </svg>
              </span>
            </div>
            <p class="mt-2.5 font-mono text-2xl font-bold tabular-nums text-gray-900 dark:text-white">
              {{ teamStats.totalMembers }}
              <span class="text-xs font-normal text-gray-400 dark:text-zinc-500">位活跃成员</span>
            </p>
            <p class="mt-1.5 text-[11px] text-gray-500 dark:text-zinc-400">
              席位订阅团队 {{ teamStats.seatModeCount }} 个 · 余额模式 {{ teamStats.balanceModeCount }} 个
            </p>
          </div>
        </div>

        <!-- Filter & Search Bar + Teams Table Card -->
        <div class="overflow-hidden rounded-2xl border border-gray-200/90 bg-white shadow-sm shadow-gray-900/[0.02] dark:border-white/[0.08] dark:bg-dark-800">
          <div class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-100 px-5 py-3.5 dark:border-white/[0.07]">
            <div class="flex flex-wrap items-center gap-2.5">
              <div class="relative w-full sm:w-64">
                <svg
                  class="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400"
                  fill="none"
                  viewBox="0 0 24 24"
                  stroke="currentColor"
                  stroke-width="2"
                >
                  <path stroke-linecap="round" stroke-linejoin="round" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
                </svg>
                <input
                  v-model.trim="searchQuery"
                  type="text"
                  placeholder="搜索团队名、#ID、Slug 或 Owner..."
                  class="input !rounded-full !py-1.5 !pl-9 !pr-3 !text-xs w-full"
                />
              </div>

              <!-- Status Filter Pills -->
              <div class="inline-flex items-center rounded-full border border-gray-200 bg-gray-50/80 p-0.5 text-xs dark:border-white/10 dark:bg-white/[0.04]">
                <button
                  v-for="opt in statusFilterOptions"
                  :key="opt.value"
                  type="button"
                  class="rounded-full px-2.5 py-1 font-medium transition-colors"
                  :class="statusFilter === opt.value
                    ? 'bg-gray-900 text-white shadow-xs dark:bg-white dark:text-zinc-950'
                    : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-white'"
                  @click="statusFilter = opt.value"
                >
                  {{ opt.label }}
                </button>
              </div>

              <!-- Billing Mode Filter -->
              <select
                v-model="billingModeFilter"
                class="input !w-auto !rounded-full !py-1.5 !pl-3 !pr-7 !text-xs"
              >
                <option value="all">全部计费模式</option>
                <option value="balance">余额模式</option>
                <option value="seat_subscription">席位订阅制</option>
              </select>
            </div>

            <span class="font-mono text-xs tabular-nums text-gray-400 dark:text-zinc-500">
              显示 {{ filteredTeams.length }} / {{ teams.length }} 个团队
            </span>
          </div>

          <div class="overflow-x-auto">
            <table class="min-w-full divide-y divide-gray-100 text-sm dark:divide-white/[0.06]">
              <thead class="bg-gray-50/80 text-left text-[11px] font-semibold uppercase tracking-wider text-gray-500 dark:bg-dark-900/50 dark:text-zinc-400">
                <tr>
                  <th class="whitespace-nowrap px-5 py-3">团队与所有者</th>
                  <th class="whitespace-nowrap px-4 py-3">状态 / 模式</th>
                  <th class="whitespace-nowrap px-4 py-3 text-right">钱包余额</th>
                  <th class="whitespace-nowrap px-4 py-3">并发与配额</th>
                  <th class="whitespace-nowrap px-4 py-3">分组与倍率</th>
                  <th class="whitespace-nowrap px-5 py-3 text-right">{{ t('team.common.actions') }}</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-gray-100 dark:divide-white/[0.06]">
                <tr v-if="loading">
                  <td colspan="6" class="px-5 py-12 text-center text-xs text-gray-400">
                    {{ t('common.loading') }}
                  </td>
                </tr>
                <tr v-else-if="filteredTeams.length === 0">
                  <td colspan="6" class="px-5 py-12 text-center text-xs text-gray-400">
                    {{ teams.length === 0 ? t('team.admin.teamListEmpty') : '没有符合当前筛选条件的团队' }}
                  </td>
                </tr>
                <tr
                  v-for="team in filteredTeams"
                  :key="team.id"
                  class="group transition-colors hover:bg-gray-50/70 dark:hover:bg-white/[0.025]"
                >
                  <!-- Column 1: Team Identity & Owner -->
                  <td class="px-5 py-4">
                    <div class="flex items-center gap-3">
                      <div
                        class="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl text-sm font-bold shadow-xs"
                        :class="teamAvatarClass(team)"
                      >
                        {{ Array.from(team.name)[0]?.toUpperCase() || 'T' }}
                      </div>
                      <div class="min-w-0">
                        <div class="flex items-center gap-2">
                          <span class="whitespace-nowrap font-semibold text-gray-900 dark:text-white">
                            {{ team.name }}
                          </span>
                          <span class="shrink-0 rounded bg-gray-100 px-1.5 py-0.5 font-mono text-[10px] font-medium text-gray-500 dark:bg-white/[0.07] dark:text-zinc-400">
                            #{{ team.id }}
                          </span>
                        </div>
                        <div class="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-gray-500 dark:text-zinc-400">
                          <span class="whitespace-nowrap">
                            Owner:
                            <span class="font-medium text-gray-700 dark:text-zinc-300">
                              {{ team.owner_username || team.owner_email || `#${team.owner_user_id}` }}
                            </span>
                            <span v-if="team.owner_username || team.owner_email" class="ml-1 font-mono text-[11px] text-gray-400">
                              #{{ team.owner_user_id }}
                            </span>
                          </span>
                          <span v-if="team.slug" class="font-mono text-[11px] text-gray-400">
                            · {{ team.slug }}
                          </span>
                        </div>
                      </div>
                    </div>
                  </td>

                  <!-- Column 2: Status & Billing Mode -->
                  <td class="whitespace-nowrap px-4 py-4">
                    <div class="flex items-center gap-1.5">
                      <span
                        class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-xs font-medium"
                        :class="team.status === 'active'
                          ? 'bg-emerald-50 text-emerald-700 ring-1 ring-inset ring-emerald-500/20 dark:bg-emerald-500/15 dark:text-emerald-300'
                          : team.status === 'suspended'
                            ? 'bg-amber-50 text-amber-700 ring-1 ring-inset ring-amber-500/20 dark:bg-amber-500/15 dark:text-amber-300'
                            : 'bg-gray-100 text-gray-500 ring-1 ring-inset ring-gray-300/60 dark:bg-white/[0.06] dark:text-zinc-400'"
                      >
                        <span
                          class="h-1.5 w-1.5 rounded-full"
                          :class="team.status === 'active' ? 'bg-emerald-500' : team.status === 'suspended' ? 'bg-amber-500' : 'bg-gray-400'"
                        />
                        {{ t(`team.status.${team.status}`) }}
                      </span>

                      <span
                        class="inline-flex items-center rounded-md px-2 py-0.5 text-[11px] font-medium"
                        :class="team.billing_mode === 'seat_subscription'
                          ? 'bg-indigo-50 text-indigo-700 ring-1 ring-inset ring-indigo-500/20 dark:bg-indigo-500/15 dark:text-indigo-300'
                          : 'bg-slate-100 text-slate-600 dark:bg-white/[0.06] dark:text-zinc-300'"
                      >
                        {{ team.billing_mode === 'seat_subscription' ? t('team.subscription.badgeSeatMode') : t('team.subscription.badgeBalanceMode') }}
                      </span>
                    </div>
                    <div
                      v-if="team.subscription_summary?.active_cycle_id"
                      class="mt-1.5 text-[11px] tabular-nums text-gray-500 dark:text-zinc-400"
                    >
                      {{ team.subscription_summary.assigned_seat_count }}/{{ team.subscription_summary.seat_count }} 席 ·
                      {{ t('team.subscription.expiresPrefix') }} {{ formatDateTime(team.subscription_summary.expires_at) }}
                    </div>
                    <div
                      v-else-if="team.billing_mode === 'seat_subscription'"
                      class="mt-1.5 text-[11px] text-amber-600 dark:text-amber-400"
                    >
                      {{ t('team.subscription.pendingActivationTitle') }}
                    </div>
                  </td>

                  <!-- Column 3: Wallet Balance -->
                  <td class="whitespace-nowrap px-4 py-4 text-right tabular-nums">
                    <div class="font-mono text-sm font-semibold text-gray-900 dark:text-white">
                      ${{ formatCredit(team.balance) }}
                    </div>
                    <div v-if="(team.frozen_balance ?? 0) > 0" class="mt-0.5 text-[11px] text-amber-600 dark:text-amber-400">
                      冻结 ${{ formatCredit(team.frozen_balance) }}
                    </div>
                  </td>

                  <!-- Column 4: Live Concurrency & Quotas -->
                  <td class="whitespace-nowrap px-4 py-4">
                    <div class="flex items-center gap-1.5">
                      <span
                        class="inline-flex items-center gap-1 rounded-md px-2 py-0.5 font-mono text-xs font-semibold tabular-nums ring-1 ring-inset"
                        :class="teamConcurrencyBadgeClass(team)"
                        :title="`团队实时在途 ${team.current_concurrency ?? 0} / 有效总并发池 ${team.effective_concurrency ?? team.concurrency ?? 50}（基础 ${team.concurrency ?? 50}）`"
                      >
                        <svg class="h-3 w-3 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
                          <path stroke-linecap="round" stroke-linejoin="round" d="M13 10V3L4 14h7v7l9-11h-7z" />
                        </svg>
                        <span>{{ team.current_concurrency ?? 0 }}</span>
                        <span class="opacity-45">/</span>
                        <span>{{ team.effective_concurrency ?? team.concurrency ?? 50 }}</span>
                      </span>
                      <span
                        v-if="team.membership_level"
                        class="rounded bg-amber-50 px-1.5 py-0.5 text-[10px] font-semibold text-amber-700 ring-1 ring-inset ring-amber-500/20 dark:bg-amber-500/15 dark:text-amber-300"
                      >
                        Lv.{{ team.membership_level }}
                      </span>
                    </div>
                    <div class="mt-1.5 flex flex-wrap items-center gap-2 text-[11px] tabular-nums text-gray-500 dark:text-zinc-400">
                      <span>成员 {{ team.member_count ?? 1 }}/{{ team.max_members ?? 50 }}</span>
                      <span class="text-gray-300 dark:text-zinc-600">·</span>
                      <span>RPM {{ team.rpm_limit || t('team.common.unlimited') }}</span>
                      <span class="text-gray-300 dark:text-zinc-600">·</span>
                      <span
                        :title="`团队已用声纹 ${team.used_custom_voices ?? 0} / 有效上限 ${team.effective_max_custom_voices ?? team.max_custom_voices ?? 3}（基础 ${team.max_custom_voices ?? 3} · 等级保底 ${team.membership_max_custom_voices ?? 0}）`"
                      >
                        声纹 {{ team.used_custom_voices ?? 0 }}/{{ team.effective_max_custom_voices ?? team.max_custom_voices ?? team.membership_max_custom_voices ?? 0 }}
                      </span>
                      <span class="text-gray-300 dark:text-zinc-600">·</span>
                      <span
                        :title="`团队云空间已用 ${formatStorageBytes(team.used_storage_bytes)} / 有效上限 ${formatStorageMB(team.effective_storage_quota_mb ?? team.storage_quota_mb ?? 1024)}（基础 ${formatStorageMB(team.storage_quota_mb ?? 1024)} · 充值等级保底 ${formatStorageMB(team.membership_storage_quota_mb ?? 512)}）`"
                      >
                        云盘 {{ formatStorageMB(team.effective_storage_quota_mb ?? team.storage_quota_mb ?? 1024) }}
                      </span>
                      <button
                        v-if="(team.pending_voice_capacity_requests ?? 0) > 0"
                        type="button"
                        class="rounded bg-amber-100 px-1.5 py-0.5 text-[10px] font-semibold text-amber-800 transition hover:bg-amber-200 dark:bg-amber-500/20 dark:text-amber-300"
                        @click="switchAdminTab('voice_capacity')"
                      >
                        扩容待审 ({{ team.pending_voice_capacity_requests }})
                      </button>
                    </div>
                  </td>

                  <!-- Column 5: Groups & Rate Multipliers -->
                  <td class="px-4 py-4">
                    <div class="flex flex-wrap items-center gap-1.5 text-[11px]">
                      <span class="inline-flex whitespace-nowrap rounded-md bg-emerald-50 px-2 py-0.5 font-medium text-emerald-700 ring-1 ring-inset ring-emerald-500/20 dark:bg-emerald-500/15 dark:text-emerald-300">
                        {{ t('team.admin.publicGroupsOpenTag') }}
                      </span>
                      <span
                        v-if="team.group_rate_factor != null"
                        :data-test="`team-global-factor-badge-${team.id}`"
                        class="inline-flex whitespace-nowrap rounded-md bg-indigo-50 px-2 py-0.5 font-medium text-indigo-700 ring-1 ring-inset ring-indigo-500/20 dark:bg-indigo-500/15 dark:text-indigo-300"
                      >
                        {{ t('team.admin.globalFactorBadge', { factor: team.group_rate_factor }) }}
                      </span>
                      <span
                        v-if="customRateCount(team) > 0"
                        class="inline-flex whitespace-nowrap rounded-md bg-primary-50 px-2 py-0.5 font-medium text-primary-700 ring-1 ring-inset ring-primary-500/20 dark:bg-primary-500/15 dark:text-primary-300"
                      >
                        {{ t('team.admin.customRateCount', { count: customRateCount(team) }) }}
                      </span>
                      <span
                        v-if="(team.exclusive_group_ids?.length ?? 0) > 0"
                        class="inline-flex whitespace-nowrap rounded-md bg-purple-50 px-2 py-0.5 font-medium text-purple-700 ring-1 ring-inset ring-purple-500/20 dark:bg-purple-500/15 dark:text-purple-300"
                      >
                        {{ t('team.admin.exclusiveGroupCount', { count: team.exclusive_group_ids?.length ?? 0 }) }}
                      </span>
                    </div>
                  </td>

                  <!-- Column 6: Clean Primary Actions + Overflow Menu -->
                  <td class="whitespace-nowrap px-5 py-4 text-right">
                    <div class="inline-flex items-center justify-end gap-1.5">
                      <button
                        v-if="team.status !== 'archived'"
                        type="button"
                        class="inline-flex items-center rounded-lg bg-emerald-600 px-2.5 py-1.5 text-xs font-medium text-white shadow-xs transition hover:bg-emerald-700 dark:bg-emerald-500 dark:hover:bg-emerald-400"
                        @click="openAdjustModal(team)"
                      >
                        {{ t('team.admin.adjustWalletBtn') }}
                      </button>
                      <button
                        v-if="team.status !== 'archived'"
                        type="button"
                        :data-test="`admin-team-quotas-btn-${team.id}`"
                        class="inline-flex items-center rounded-lg border border-gray-200 bg-white px-2.5 py-1.5 text-xs font-medium text-gray-700 transition hover:border-gray-300 hover:bg-gray-50 dark:border-white/12 dark:bg-white/[0.04] dark:text-zinc-200 dark:hover:bg-white/[0.08]"
                        @click="openQuotasModal(team)"
                      >
                        配额
                      </button>
                      <button
                        type="button"
                        :data-test="`admin-team-more-btn-${team.id}`"
                        class="inline-flex h-7 w-7 items-center justify-center rounded-lg border border-gray-200 bg-white text-gray-500 transition hover:border-gray-300 hover:bg-gray-50 hover:text-gray-800 dark:border-white/12 dark:bg-white/[0.04] dark:text-zinc-400 dark:hover:bg-white/[0.08] dark:hover:text-white"
                        title="更多操作"
                        @click.stop="toggleActionMenu(team, $event)"
                      >
                        <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
                          <path stroke-linecap="round" stroke-linejoin="round" d="M12 6.75a.75.75 0 110-1.5.75.75 0 010 1.5zM12 12.75a.75.75 0 110-1.5.75.75 0 010 1.5zM12 18.75a.75.75 0 110-1.5.75.75 0 010 1.5z" />
                        </svg>
                      </button>
                    </div>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </template>

      <!-- Teleported Overflow Action Menu (never clipped by table scroll container) -->
      <Teleport to="body">
        <div
          v-if="openMenuTeam && menuPosition"
          ref="actionMenuRef"
          :style="{ top: `${menuPosition.top}px`, left: `${menuPosition.left}px` }"
          class="fixed z-[70] w-48 rounded-xl border border-gray-200/90 bg-white p-1.5 shadow-xl shadow-gray-900/10 ring-1 ring-black/5 dark:border-white/12 dark:bg-dark-800 dark:shadow-black/40"
        >
          <div class="border-b border-gray-100 px-2.5 py-1.5 text-[11px] font-medium text-gray-400 dark:border-white/[0.07] dark:text-zinc-500">
            {{ openMenuTeam.name }} (#{{ openMenuTeam.id }})
          </div>
          <div class="mt-1 space-y-0.5 text-xs">
            <button
              type="button"
              :data-test="`admin-team-sub-btn-${openMenuTeam.id}`"
              class="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-gray-700 transition hover:bg-gray-100 dark:text-zinc-200 dark:hover:bg-white/[0.07]"
              @click="triggerMenuAction(() => { subscriptionTeam = openMenuTeam })"
            >
              <svg class="h-3.5 w-3.5 text-indigo-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
                <path stroke-linecap="round" stroke-linejoin="round" d="M15 5v2m0 4v2m0 4v2M5 5a2 2 0 00-2 2v3a2 2 0 110 4v3a2 2 0 002 2h14a2 2 0 002-2v-3a2 2 0 110-4V7a2 2 0 00-2-2H5z" />
              </svg>
              <span>{{ t('team.admin.subscriptionBtn') }}</span>
            </button>
            <button
              v-if="openMenuTeam.status !== 'archived'"
              type="button"
              class="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-gray-700 transition hover:bg-gray-100 dark:text-zinc-200 dark:hover:bg-white/[0.07]"
              @click="triggerMenuAction(() => openGroupsModal(openMenuTeam!))"
            >
              <svg class="h-3.5 w-3.5 text-emerald-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
                <path stroke-linecap="round" stroke-linejoin="round" d="M12 6V4m0 2a2 2 0 100 4m0-4a2 2 0 110 4m-6 8a2 2 0 100-4m0 4a2 2 0 110-4m0 4v2m0-6V4m6 6v10m6-2a2 2 0 100-4m0 4a2 2 0 110-4m0 4v2m0-6V4" />
              </svg>
              <span>{{ t('team.admin.allowedGroupsBtn') }}</span>
            </button>
            <button
              type="button"
              class="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-gray-700 transition hover:bg-gray-100 dark:text-zinc-200 dark:hover:bg-white/[0.07]"
              @click="triggerMenuAction(() => openWalletDrawer(openMenuTeam!))"
            >
              <svg class="h-3.5 w-3.5 text-sky-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
                <path stroke-linecap="round" stroke-linejoin="round" d="M9 5H7a2 2 0 00-2 2v12a2 2 0 002 2h10a2 2 0 002-2V7a2 2 0 00-2-2h-2M9 5a2 2 0 002 2h2a2 2 0 002-2M9 5a2 2 0 012-2h2a2 2 0 012 2" />
              </svg>
              <span>查看钱包流水</span>
            </button>
            <button
              v-if="openMenuTeam.status !== 'archived'"
              type="button"
              class="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-gray-700 transition hover:bg-gray-100 dark:text-zinc-200 dark:hover:bg-white/[0.07]"
              @click="triggerMenuAction(() => openStatusModal(openMenuTeam!))"
            >
              <svg class="h-3.5 w-3.5 text-amber-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
                <path stroke-linecap="round" stroke-linejoin="round" d="M12 9v2m0 4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z" />
              </svg>
              <span>{{ t('team.admin.statusBtn') }}</span>
            </button>
            <template v-if="openMenuTeam.can_delete">
              <div class="my-1 border-t border-gray-100 dark:border-white/[0.07]" />
              <button
                type="button"
                class="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-red-600 transition hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-500/15"
                @click="triggerMenuAction(() => { deleteTeamTarget = openMenuTeam })"
              >
                <svg class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
                </svg>
                <span>{{ t('team.admin.deleteBtn') }}</span>
              </button>
            </template>
          </div>
        </div>
      </Teleport>

      <!-- Team Balance Deposit / Deduct Modal -->
      <BaseDialog :show="!!adjustTeam" :title="t('team.admin.adjustTitle')" width="normal" @close="adjustTeam = null">
        <form v-if="adjustTeam" id="admin-team-adjust-form" class="space-y-4" @submit.prevent="submitAdjust">
          <div class="flex items-center gap-3 rounded-xl bg-gray-50 p-4 dark:bg-dark-900/60">
            <div class="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-emerald-100 text-base font-semibold text-emerald-700 dark:bg-emerald-500/20 dark:text-emerald-300">
              {{ Array.from(adjustTeam.name)[0]?.toUpperCase() || 'T' }}
            </div>
            <div class="min-w-0 flex-1">
              <p class="truncate font-medium text-gray-900 dark:text-white">{{ adjustTeam.name }}</p>
              <p class="mt-0.5 text-xs tabular-nums text-gray-500 dark:text-gray-400">
                当前余额: ${{ formatCredit(currentAdjustBalance) }}
                <span v-if="(adjustWalletSnapshot?.frozen_balance ?? adjustTeam.frozen_balance ?? 0) > 0">
                  · 冻结: ${{ formatCredit(adjustWalletSnapshot?.frozen_balance ?? adjustTeam.frozen_balance) }}
                </span>
              </p>
            </div>
          </div>

          <div class="inline-flex rounded-lg border border-gray-200 bg-gray-50 p-0.5 text-xs dark:border-dark-600 dark:bg-dark-900/60">
            <button
              type="button"
              class="rounded-md px-3.5 py-1.5 font-medium transition"
              :class="adjustForm.mode === 'deposit'
                ? 'bg-emerald-600 text-white shadow-sm'
                : 'text-gray-600 hover:text-gray-900 dark:text-gray-300 dark:hover:text-white'"
              @click="setAdjustMode('deposit')"
            >
              {{ t('team.admin.modeDeposit') }}
            </button>
            <button
              type="button"
              class="rounded-md px-3.5 py-1.5 font-medium transition"
              :class="adjustForm.mode === 'deduct'
                ? 'bg-red-600 text-white shadow-sm'
                : 'text-gray-600 hover:text-gray-900 dark:text-gray-300 dark:hover:text-white'"
              @click="setAdjustMode('deduct')"
            >
              {{ t('team.admin.modeDeduct') }}
            </button>
          </div>

          <div v-if="adjustForm.mode === 'deposit'" class="flex flex-wrap gap-1.5">
            <button
              v-for="preset in [500, 1000, 2000, 5000]"
              :key="preset"
              type="button"
              class="rounded-lg border border-gray-200 px-2.5 py-1 text-xs font-medium tabular-nums transition hover:border-emerald-500 hover:text-emerald-600 dark:border-dark-600"
              @click="applyAdjustPreset(preset)"
            >
              +${{ preset }}
            </button>
          </div>

          <div>
            <label class="input-label">
              {{ adjustForm.mode === 'deposit' ? t('team.admin.adjustAmount') : t('team.admin.deductAmount') }}
            </label>
            <div class="relative mt-1">
              <div class="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 font-medium text-gray-500">$</div>
              <input
                v-model.number="adjustForm.amount"
                type="number"
                step="0.01"
                min="0.01"
                required
                class="input w-full pl-8"
                @input="regenerateAdjustIdem"
              />
            </div>
          </div>

          <div
            v-if="adjustForm.amount > 0"
            class="rounded-xl border border-blue-200 bg-blue-50/80 px-4 py-3 dark:border-blue-800/70 dark:bg-blue-950/40"
          >
            <div class="flex items-center justify-between text-sm">
              <span class="text-gray-700 dark:text-gray-300">{{ t('team.admin.newBalancePreview') }}:</span>
              <span class="font-bold tabular-nums text-gray-900 dark:text-white">
                ${{ formatCredit(estimatedNewBalance) }}
              </span>
            </div>
          </div>

          <div>
            <label class="input-label">{{ t('team.admin.adjustReason') }}</label>
            <input
              v-model.trim="adjustForm.reason"
              required
              maxlength="240"
              class="input mt-1 w-full"
              :placeholder="t('team.admin.adjustReasonPlaceholder')"
            />
          </div>

          <details v-if="adjustForm.mode === 'deposit'" class="rounded-lg border border-gray-200/80 px-3 py-2 text-xs dark:border-dark-600">
            <summary class="cursor-pointer font-medium text-gray-500 dark:text-gray-400">
              {{ t('team.admin.adjustOptionalAccounting') }}
            </summary>
            <div class="mt-3 grid gap-3 sm:grid-cols-2">
              <div>
                <label class="input-label">{{ t('team.admin.adjustPaidNote') }}</label>
                <input v-model.number="adjustForm.paid_amount" type="number" step="0.01" min="0" class="input mt-1 w-full" />
              </div>
              <div>
                <label class="input-label">{{ t('team.admin.adjustBonusNote') }}</label>
                <input v-model.number="adjustForm.bonus_amount" type="number" step="0.01" min="0" class="input mt-1 w-full" />
              </div>
            </div>
          </details>
        </form>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="adjustTeam = null">{{ t('team.common.cancel') }}</button>
            <button
              type="submit"
              form="admin-team-adjust-form"
              class="btn"
              :class="adjustForm.mode === 'deposit' ? 'bg-emerald-600 text-white hover:bg-emerald-700' : 'bg-red-600 text-white hover:bg-red-700'"
              :disabled="submittingAdjust || !(adjustForm.amount > 0) || !adjustForm.reason"
            >
              {{ submittingAdjust ? t('team.common.saving') : t('team.common.confirm') }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <!-- Group Rate Multipliers & Optional Exclusive Grants Modal -->
      <BaseDialog :show="!!groupsTeam" :title="t('team.admin.allowedGroupsTitle')" width="wide" @close="groupsTeam = null">
        <div v-if="groupsTeam" class="space-y-5">
          <div class="flex items-center gap-3 rounded-xl bg-gradient-to-r from-primary-50 to-indigo-50 p-4 dark:from-primary-950/30 dark:to-indigo-950/20">
            <div class="flex h-11 w-11 shrink-0 items-center justify-center rounded-xl bg-white text-base font-semibold text-primary-600 shadow-sm dark:bg-dark-700 dark:text-primary-400">
              {{ Array.from(groupsTeam.name)[0]?.toUpperCase() || 'T' }}
            </div>
            <div class="min-w-0 flex-1">
              <p class="truncate font-semibold text-gray-900 dark:text-white">{{ groupsTeam.name }} (#{{ groupsTeam.id }})</p>
              <p class="mt-0.5 text-xs text-gray-600 dark:text-gray-400">{{ t('team.admin.allowedGroupsHint') }}</p>
            </div>
          </div>

          <div class="rounded-xl border border-indigo-200/80 bg-indigo-50/40 p-4 dark:border-indigo-900/60 dark:bg-indigo-950/20">
            <div class="flex flex-wrap items-start justify-between gap-3">
              <div class="min-w-0 flex-1">
                <div class="flex items-center gap-2">
                  <span class="h-2 w-2 rounded-full bg-indigo-500" />
                  <h4 class="text-xs font-semibold text-indigo-950 dark:text-indigo-200">
                    {{ t('team.admin.globalRateFactorTitle') }}
                  </h4>
                </div>
                <p class="mt-1 text-[11px] leading-5 text-indigo-800/80 dark:text-indigo-300/80">
                  {{ t('team.admin.globalRateFactorHint') }}
                </p>
              </div>
              <div class="flex items-center gap-2 text-xs">
                <label class="whitespace-nowrap font-medium text-indigo-900 dark:text-indigo-200">
                  {{ t('team.admin.globalRateFactorLabel') }}
                </label>
                <input
                  v-model.trim="globalRateFactorInput"
                  type="number"
                  step="0.001"
                  min="0.0001"
                  data-test="team-global-rate-factor-input"
                  class="input !py-1.5 !text-xs w-36 tabular-nums"
                  :placeholder="t('team.admin.globalRateFactorPlaceholder')"
                />
                <button
                  v-if="globalRateFactorInput !== ''"
                  type="button"
                  data-test="team-global-rate-factor-clear"
                  class="btn btn-secondary btn-xs whitespace-nowrap"
                  @click="globalRateFactorInput = ''"
                >
                  {{ t('team.admin.globalRateFactorClear') }}
                </button>
              </div>
            </div>
          </div>

          <div class="max-h-[420px] space-y-5 overflow-y-auto pr-1">
            <div v-if="publicStandardGroups.length > 0" class="space-y-2.5">
              <div class="flex items-center gap-2">
                <span class="h-2 w-2 rounded-full bg-emerald-500" />
                <h4 class="text-xs font-semibold text-gray-700 dark:text-gray-300">
                  {{ t('team.admin.publicGroupsSection') }}
                </h4>
                <span class="text-xs text-gray-400">({{ publicStandardGroups.length }})</span>
              </div>

              <div
                v-for="g in publicStandardGroups"
                :key="g.id"
                class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-emerald-200/80 bg-emerald-50/40 px-4 py-3 dark:border-emerald-900/50 dark:bg-emerald-950/15"
              >
                <div class="flex min-w-0 items-center gap-3">
                  <span class="flex h-5 w-5 shrink-0 items-center justify-center rounded-md bg-emerald-500 text-white">
                    <svg class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="3">
                      <path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" />
                    </svg>
                  </span>
                  <div class="min-w-0">
                    <p class="truncate text-sm font-medium text-gray-900 dark:text-white">{{ g.name }}</p>
                    <p class="text-xs text-gray-500 dark:text-gray-400">
                      {{ g.platform }} · {{ t('team.admin.defaultRateLabel') }}:
                      <span class="font-medium text-gray-700 dark:text-gray-300">{{ g.rate_multiplier }}x</span>
                      · {{ t('team.admin.effectiveRateLabel') }}:
                      <span
                        class="font-semibold tabular-nums"
                        :class="previewEffectiveRate(g).source === 'custom'
                          ? 'text-primary-700 dark:text-primary-300'
                          : previewEffectiveRate(g).source === 'global'
                            ? 'text-indigo-700 dark:text-indigo-300'
                            : 'text-gray-700 dark:text-gray-300'"
                      >
                        {{ previewEffectiveRate(g).rate }}x
                      </span>
                      <span class="ml-1 text-[11px] text-gray-400">
                        ({{ effectiveRateSourceLabel(previewEffectiveRate(g).source) }})
                      </span>
                    </p>
                  </div>
                </div>

                <div class="flex items-center gap-2 text-xs">
                  <label class="text-gray-500 dark:text-gray-400">{{ t('team.admin.customRateLabel') }}</label>
                  <input
                    v-model="groupRateInputs[g.id]"
                    type="number"
                    step="0.001"
                    min="0.001"
                    class="input !py-1.5 !text-xs w-24 tabular-nums"
                    :placeholder="String(previewEffectiveRate(g).globalOrDefaultRate)"
                  />
                </div>
              </div>
            </div>

            <div v-if="exclusiveStandardGroups.length > 0" class="space-y-2.5">
              <div class="flex items-center gap-2">
                <span class="h-2 w-2 rounded-full bg-purple-500" />
                <h4 class="text-xs font-semibold text-gray-700 dark:text-gray-300">
                  {{ t('team.admin.exclusiveGroupsSection') }}
                </h4>
                <span class="text-xs text-gray-400">
                  ({{ selectedExclusiveIds.length }}/{{ exclusiveStandardGroups.length }})
                </span>
              </div>

              <div
                v-for="g in exclusiveStandardGroups"
                :key="g.id"
                class="flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-3 transition"
                :class="selectedExclusiveIds.includes(g.id)
                  ? 'border-primary-400 bg-primary-50/40 dark:border-primary-600 dark:bg-primary-950/20'
                  : 'border-gray-200 bg-white dark:border-dark-600 dark:bg-dark-800'"
              >
                <label class="flex min-w-0 cursor-pointer items-center gap-3">
                  <input
                    v-model="selectedExclusiveIds"
                    type="checkbox"
                    :value="g.id"
                    class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500"
                  />
                  <div class="min-w-0">
                    <div class="flex items-center gap-1.5">
                      <span class="truncate text-sm font-medium text-gray-900 dark:text-white">{{ g.name }}</span>
                      <span class="rounded-full bg-purple-100 px-2 py-0.5 text-[10px] font-medium text-purple-700 dark:bg-purple-900/40 dark:text-purple-300">
                        专属
                      </span>
                    </div>
                    <p class="text-xs text-gray-500 dark:text-gray-400">
                      {{ g.platform }} · {{ t('team.admin.defaultRateLabel') }}:
                      <span class="font-medium text-gray-700 dark:text-gray-300">{{ g.rate_multiplier }}x</span>
                      <template v-if="selectedExclusiveIds.includes(g.id)">
                        · {{ t('team.admin.effectiveRateLabel') }}:
                        <span
                          class="font-semibold tabular-nums"
                          :class="previewEffectiveRate(g).source === 'custom'
                            ? 'text-primary-700 dark:text-primary-300'
                            : previewEffectiveRate(g).source === 'global'
                              ? 'text-indigo-700 dark:text-indigo-300'
                              : 'text-gray-700 dark:text-gray-300'"
                        >
                          {{ previewEffectiveRate(g).rate }}x
                        </span>
                        <span class="ml-1 text-[11px] text-gray-400">
                          ({{ effectiveRateSourceLabel(previewEffectiveRate(g).source) }})
                        </span>
                      </template>
                    </p>
                  </div>
                </label>

                <div v-if="selectedExclusiveIds.includes(g.id)" class="flex items-center gap-2 text-xs">
                  <label class="text-gray-500 dark:text-gray-400">{{ t('team.admin.customRateLabel') }}</label>
                  <input
                    v-model="groupRateInputs[g.id]"
                    type="number"
                    step="0.001"
                    min="0.001"
                    class="input !py-1.5 !text-xs w-24 tabular-nums"
                    :placeholder="String(previewEffectiveRate(g).globalOrDefaultRate)"
                  />
                </div>
              </div>
            </div>
          </div>
        </div>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="groupsTeam = null">{{ t('team.common.cancel') }}</button>
            <button type="button" class="btn btn-primary" :disabled="submittingGroups" @click="submitAllowedGroups">
              {{ submittingGroups ? t('team.common.saving') : t('team.common.save') }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <!-- Status Update Modal -->
      <BaseDialog :show="!!statusTeam" :title="t('team.admin.statusTitle')" width="normal" @close="statusTeam = null">
        <div v-if="statusTeam" class="space-y-4">
          <div class="rounded-xl bg-gray-50 p-3.5 text-xs text-gray-600 dark:bg-dark-900/60 dark:text-zinc-300">
            <p class="font-semibold text-gray-900 dark:text-white">{{ statusTeam.name }} (#{{ statusTeam.id }})</p>
            <p class="mt-1 text-[11px] text-gray-500 dark:text-zinc-400">
              归档团队后，成员名下的统一 API Key 将自动切回个人钱包，不会导致成员密钥失效。
            </p>
          </div>
          <select v-model="nextStatus" class="input w-full">
            <option value="active">{{ t('team.status.active') }}</option>
            <option value="suspended">{{ t('team.status.suspended') }}</option>
            <option value="archived">{{ t('team.status.archived') }}（不可恢复）</option>
          </select>
        </div>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="statusTeam = null">{{ t('team.common.cancel') }}</button>
            <button type="button" class="btn btn-primary" :disabled="submittingStatus" @click="submitStatus">
              {{ submittingStatus ? t('team.common.saving') : t('team.common.confirm') }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <!-- Admin Team Quotas & Concurrency Modal -->
      <BaseDialog :show="!!quotasTeam" title="调整团队配额与并发" width="normal" @close="quotasTeam = null">
        <form v-if="quotasTeam" id="admin-team-quotas-form" class="space-y-4" @submit.prevent="submitQuotas">
          <div class="rounded-xl border border-violet-200/70 bg-violet-50/50 p-3.5 text-xs dark:border-violet-500/20 dark:bg-violet-500/10">
            <div class="flex items-center justify-between gap-2">
              <span class="font-semibold text-gray-900 dark:text-white">{{ quotasTeam.name }} (#{{ quotasTeam.id }})</span>
              <span class="rounded-full bg-white px-2 py-0.5 font-mono text-[11px] font-semibold text-violet-700 shadow-2xs dark:bg-dark-800 dark:text-violet-300">
                实时 {{ quotasTeam.current_concurrency ?? 0 }} / {{ quotasTeam.effective_concurrency ?? quotasTeam.concurrency ?? 50 }}
              </span>
            </div>
            <div class="mt-1.5 text-[11px] text-gray-600 dark:text-zinc-300">
              团队会员等级 Lv.{{ quotasTeam.membership_level ?? 0 }}
              <span v-if="quotasTeam.membership_concurrency"> · 会员保底并发 {{ quotasTeam.membership_concurrency }}</span>
              · 有效声纹上限 {{ quotasTeam.effective_max_custom_voices ?? quotasTeam.max_custom_voices ?? 3 }}（已用 {{ quotasTeam.used_custom_voices ?? 0 }}）
              · 有效云空间 {{ formatStorageMB(quotasTeam.effective_storage_quota_mb ?? quotasTeam.storage_quota_mb ?? 1024) }}（已用 {{ formatStorageBytes(quotasTeam.used_storage_bytes) }}）
            </div>
          </div>

          <div class="grid gap-4 sm:grid-cols-2">
            <div>
              <label class="input-label">团队总并发池（默认 50，1–10000）</label>
              <input v-model.number="quotasForm.concurrency" type="number" min="1" max="10000" required class="input mt-1 w-full font-mono" />
            </div>
            <div>
              <label class="input-label">团队 RPM 上限（0=不限）</label>
              <input v-model.number="quotasForm.rpm_limit" type="number" min="0" max="1000000" required class="input mt-1 w-full font-mono" />
            </div>
            <div>
              <label class="input-label">最大成员数（1–1000）</label>
              <input v-model.number="quotasForm.max_members" type="number" min="1" max="1000" required class="input mt-1 w-full font-mono" />
            </div>
            <div>
              <label class="input-label">最大 API Key 数（1–5000）</label>
              <input v-model.number="quotasForm.max_api_keys" type="number" min="1" max="5000" required class="input mt-1 w-full font-mono" />
            </div>
            <div>
              <label class="input-label">团队共享声纹基础上限（默认 3，0=禁用）</label>
              <input
                v-model.number="quotasForm.max_custom_voices"
                data-test="admin-team-max-custom-voices-input"
                type="number"
                min="0"
                max="200"
                required
                class="input mt-1 w-full font-mono"
              />
            </div>
            <div>
              <label class="input-label">团队云空间基础上限（MB，默认 1024=1GB，0=禁用）</label>
              <input
                v-model.number="quotasForm.storage_quota_mb"
                data-test="admin-team-storage-quota-input"
                type="number"
                min="0"
                max="1048576"
                required
                class="input mt-1 w-full font-mono"
              />
            </div>
          </div>
          <p class="rounded-lg bg-gray-50 px-3 py-2 text-[11px] leading-5 text-gray-500 dark:bg-dark-900/60 dark:text-zinc-400">
            并发、声纹上限与团队云空间采用一致规则：设为 0 表示禁用，否则自动取「团队基础配置」与「团队累计充值等级保底」较高值，且与成员个人空间完全隔离。
          </p>
        </form>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="quotasTeam = null">{{ t('team.common.cancel') }}</button>
            <button type="submit" form="admin-team-quotas-form" class="btn btn-primary" :disabled="submittingQuotas">
              {{ submittingQuotas ? t('team.common.saving') : t('team.common.save') }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <!-- Review Team Voice Capacity Expansion Request Modal -->
      <BaseDialog
        :show="!!capacityReviewTarget"
        :title="capacityReviewAction === 'approve' ? '批准团队声纹上限扩容' : '驳回团队声纹上限扩容'"
        width="normal"
        @close="capacityReviewTarget = null"
      >
        <form
          v-if="capacityReviewTarget"
          id="admin-voice-capacity-review-form"
          class="space-y-4"
          @submit.prevent="submitCapacityReview"
        >
          <div class="rounded-xl bg-gray-50 p-3.5 text-xs text-gray-700 dark:bg-dark-900/60 dark:text-zinc-200">
            <p class="font-semibold text-gray-900 dark:text-white">
              {{ capacityReviewTarget.team_name || `团队 #${capacityReviewTarget.team_id}` }} (#{{ capacityReviewTarget.team_id }})
            </p>
            <p class="mt-1">
              申请人：{{ capacityReviewTarget.requester_name || `#${capacityReviewTarget.requester_user_id}` }}
              · 当前生效上限 <strong class="font-mono">{{ capacityReviewTarget.current_limit }}</strong>
              → 期望上限 <strong class="font-mono text-primary-600 dark:text-primary-400">{{ capacityReviewTarget.requested_limit }}</strong>
            </p>
            <p v-if="capacityReviewTarget.reason" class="mt-1 text-gray-500 dark:text-zinc-400">
              申请说明：{{ capacityReviewTarget.reason }}
            </p>
          </div>

          <div v-if="capacityReviewAction === 'approve'">
            <label class="input-label">实际批准上限（个，{{ capacityReviewTarget.current_limit }}–200）</label>
            <input
              v-model.number="capacityReviewForm.approved_limit"
              data-test="admin-capacity-approved-limit-input"
              type="number"
              :min="capacityReviewTarget.current_limit"
              max="200"
              required
              class="input mt-1 w-full font-mono"
            />
          </div>

          <div>
            <label class="input-label">审批备注（可选）</label>
            <input
              v-model.trim="capacityReviewForm.review_note"
              type="text"
              maxlength="300"
              class="input mt-1 w-full"
              :placeholder="capacityReviewAction === 'approve' ? '例如：已核实业务需求，同意扩容' : '请说明驳回原因'"
            />
          </div>
        </form>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="capacityReviewTarget = null">{{ t('team.common.cancel') }}</button>
            <button
              type="submit"
              form="admin-voice-capacity-review-form"
              class="btn"
              :class="capacityReviewAction === 'approve' ? 'btn-primary' : 'bg-rose-600 text-white hover:bg-rose-700'"
              :disabled="submittingCapacityReview"
            >
              {{ submittingCapacityReview ? t('team.common.saving') : (capacityReviewAction === 'approve' ? '确认批准并扩容' : '确认驳回') }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <!-- Confirm Delete Empty Team Modal -->
      <BaseDialog :show="!!deleteTeamTarget" :title="t('team.admin.deleteTitle')" width="normal" @close="deleteTeamTarget = null">
        <p v-if="deleteTeamTarget" class="text-sm text-gray-700 dark:text-gray-200">
          {{ t('team.admin.deleteConfirm', { name: deleteTeamTarget.name }) }}
        </p>
        <template #footer>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" @click="deleteTeamTarget = null">{{ t('team.common.cancel') }}</button>
            <button
              type="button"
              class="btn bg-red-600 text-white hover:bg-red-700"
              :disabled="deletingTeam"
              @click="submitDeleteTeam"
            >
              {{ deletingTeam ? t('team.common.saving') : t('team.common.confirm') }}
            </button>
          </div>
        </template>
      </BaseDialog>

      <!-- Wallet & Ledger Inspection Modal -->
      <BaseDialog :show="!!ledgerTeam" :title="ledgerTeam ? `${ledgerTeam.name} · 钱包与流水` : ''" width="wide" @close="ledgerTeam = null">
        <div v-if="ledgerTeam" class="space-y-4">
          <div v-if="ledgerWallet" class="grid gap-3 rounded-xl bg-gray-50 p-3.5 text-xs sm:grid-cols-3 dark:bg-dark-900/60">
            <div>余额: <strong class="font-mono tabular-nums">${{ formatCredit(ledgerWallet.balance) }}</strong></div>
            <div>冻结: <strong class="font-mono tabular-nums">${{ formatCredit(ledgerWallet.frozen_balance) }}</strong></div>
            <div>可退实付: <strong class="font-mono tabular-nums">${{ formatCredit(ledgerWallet.wallet_available_paid) }}</strong></div>
          </div>
          <div class="max-h-96 overflow-y-auto">
            <table class="min-w-full divide-y divide-gray-100 text-xs dark:divide-dark-700">
              <thead>
                <tr class="text-left text-gray-500">
                  <th class="py-2 pr-3">时间</th>
                  <th class="py-2 pr-3">类型</th>
                  <th class="py-2 pr-3 text-right">变动额</th>
                  <th class="py-2 pr-3 text-right">余额</th>
                  <th class="py-2">备注</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
                <tr v-if="ledgerEntries.length === 0">
                  <td colspan="5" class="py-6 text-center text-gray-400">{{ t('team.common.noData') }}</td>
                </tr>
                <tr v-for="entry in ledgerEntries" :key="`${entry.source}:${entry.id}`">
                  <td class="py-2 pr-3 text-gray-500 tabular-nums">{{ formatDateTime(entry.created_at) }}</td>
                  <td class="py-2 pr-3">{{ entry.entry_type }}</td>
                  <td class="py-2 pr-3 text-right font-mono font-semibold tabular-nums" :class="entry.amount >= 0 ? 'text-emerald-600' : 'text-red-600'">
                    {{ entry.amount >= 0 ? '+' : '' }}{{ formatCredit(entry.amount) }}
                  </td>
                  <td class="py-2 pr-3 text-right font-mono tabular-nums">{{ formatCredit(entry.balance_after) }}</td>
                  <td class="py-2 text-gray-500">{{ entry.metadata?.reason || entry.ref_id || '—' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
        <template #footer>
          <button type="button" class="btn btn-secondary" @click="ledgerTeam = null">{{ t('team.common.close') }}</button>
        </template>
      </BaseDialog>

      <AdminTeamSubscriptionDialog
        :team="subscriptionTeam"
        @close="subscriptionTeam = null"
        @updated="loadTeams"
      />

      <TotpStepUpDialog :controller="stepUp" />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import AdminTeamRedeemCodesPanel from '@/components/admin/team/AdminTeamRedeemCodesPanel.vue'
import AdminTeamSubscriptionDialog from '@/components/admin/team/AdminTeamSubscriptionDialog.vue'
import { adminTeamAPI } from '@/api/team'
import { formatStorageBytes, formatStorageMB } from '@/api/digitalAsset'
import { getAll as getAllAdminGroups } from '@/api/admin/groups'
import { useAppStore } from '@/stores/app'
import { tryUseReminderStore } from '@/stores/reminders'
import { useStepUp } from '@/composables/useStepUp'
import type { AdminGroup } from '@/types'
import type {
  Team,
  TeamAdminAllowedGroupInput,
  TeamLedgerEntry,
  TeamStatus,
  TeamVoiceCapacityRequest,
  TeamWallet,
} from '@/types/team'
import {
  extractTeamErrorMessage,
  formatCredit,
  formatDateTime,
  generateIdempotencyKey,
  roundRateMultiplier,
} from '@/features/team-workspace/utils'

const { t } = useI18n()
const route = useRoute()
const appStore = useAppStore()
const reminderStore = tryUseReminderStore()
const stepUp = useStepUp()

const adminTab = ref<'teams' | 'voice_capacity' | 'redeem_codes'>('teams')
const subscriptionTeam = ref<Team | null>(null)

const loading = ref(false)
const teams = ref<Team[]>([])
const adminGroups = ref<AdminGroup[]>([])

const loadingCapacityRequests = ref(false)
const voiceCapacityRequests = ref<TeamVoiceCapacityRequest[]>([])
const pendingVoiceCapacityCount = ref(0)
const capacityStatusFilter = ref<'pending' | 'all' | 'approved' | 'rejected'>('pending')
const capacityStatusFilterOptions: Array<{ value: 'pending' | 'all' | 'approved' | 'rejected'; label: string }> = [
  { value: 'pending', label: '待审批' },
  { value: 'all', label: '全部' },
  { value: 'approved', label: '已批准' },
  { value: 'rejected', label: '已驳回' },
]
const capacityReviewTarget = ref<TeamVoiceCapacityRequest | null>(null)
const capacityReviewAction = ref<'approve' | 'reject'>('approve')
const submittingCapacityReview = ref(false)
const capacityReviewForm = reactive({
  approved_limit: 5,
  review_note: '',
})

const searchQuery = ref('')
const statusFilter = ref<'all' | TeamStatus>('all')
const billingModeFilter = ref<'all' | 'balance' | 'seat_subscription'>('all')

const statusFilterOptions: Array<{ value: 'all' | TeamStatus; label: string }> = [
  { value: 'all', label: '全部' },
  { value: 'active', label: '正常' },
  { value: 'suspended', label: '已冻结' },
  { value: 'archived', label: '已归档' },
]

const openMenuTeam = ref<Team | null>(null)
const menuPosition = ref<{ top: number; left: number } | null>(null)
const actionMenuRef = ref<HTMLElement | null>(null)

const teamStats = computed(() => {
  let active = 0
  let suspended = 0
  let archived = 0
  let totalBalance = 0
  let totalFrozen = 0
  let currentConcurrency = 0
  let totalConcurrencyCap = 0
  let totalMembers = 0
  let seatModeCount = 0
  let balanceModeCount = 0

  for (const item of teams.value) {
    if (item.status === 'active') active++
    else if (item.status === 'suspended') suspended++
    else archived++

    totalBalance += Number(item.balance || 0)
    totalFrozen += Number(item.frozen_balance || 0)
    currentConcurrency += Number(item.current_concurrency || 0)
    if (item.status !== 'archived') {
      totalConcurrencyCap += Number(item.effective_concurrency ?? item.concurrency ?? 50)
      totalMembers += Number(item.member_count ?? 1)
    }
    if (item.billing_mode === 'seat_subscription') seatModeCount++
    else balanceModeCount++
  }

  return {
    total: teams.value.length,
    active,
    suspended,
    archived,
    totalBalance,
    totalFrozen,
    currentConcurrency,
    totalConcurrencyCap,
    totalMembers,
    seatModeCount,
    balanceModeCount,
  }
})

const filteredTeams = computed(() => {
  const q = searchQuery.value.toLowerCase()
  return teams.value.filter((team) => {
    if (statusFilter.value !== 'all' && team.status !== statusFilter.value) {
      return false
    }
    const mode = team.billing_mode === 'seat_subscription' ? 'seat_subscription' : 'balance'
    if (billingModeFilter.value !== 'all' && mode !== billingModeFilter.value) {
      return false
    }
    if (!q) return true
    const haystack = [
      team.name,
      team.slug,
      `#${team.id}`,
      String(team.id),
      `#${team.owner_user_id}`,
      String(team.owner_user_id),
      team.owner_username || '',
      team.owner_email || '',
    ]
      .join(' ')
      .toLowerCase()
    return haystack.includes(q)
  })
})

function teamAvatarClass(team: Team): string {
  if (team.status === 'archived') {
    return 'bg-gray-100 text-gray-500 dark:bg-white/[0.06] dark:text-zinc-400'
  }
  if (team.billing_mode === 'seat_subscription') {
    return 'bg-gradient-to-br from-indigo-500 to-violet-600 text-white'
  }
  return 'bg-gradient-to-br from-emerald-500 to-teal-600 text-white'
}

const teamStatsConcurrencyClass = computed(() => {
  const cur = teamStats.value.currentConcurrency
  const cap = teamStats.value.totalConcurrencyCap
  if (cap > 0 && cur >= cap) {
    return 'text-red-600 dark:text-red-400'
  }
  if (cur > 0) {
    return 'text-yellow-600 dark:text-yellow-400'
  }
  return 'text-gray-900 dark:text-white'
})

function teamConcurrencyBadgeClass(team: Team): string {
  const cur = team.current_concurrency ?? 0
  const cap = team.effective_concurrency ?? team.concurrency ?? 50
  if (cap > 0 && cur >= cap) {
    return 'bg-red-100 text-red-700 ring-red-500/25 dark:bg-red-900/30 dark:text-red-400 dark:ring-red-400/25'
  }
  if (cur > 0) {
    return 'bg-yellow-100 text-yellow-700 ring-yellow-500/25 dark:bg-yellow-900/30 dark:text-yellow-400 dark:ring-yellow-400/25'
  }
  return 'bg-gray-100 text-gray-600 ring-gray-500/15 dark:bg-gray-800 dark:text-gray-400 dark:ring-white/10'
}

function toggleActionMenu(team: Team, event: MouseEvent) {
  if (openMenuTeam.value?.id === team.id) {
    closeActionMenu()
    return
  }
  const btn = event.currentTarget as HTMLElement | null
  if (!btn) return
  const rect = btn.getBoundingClientRect()
  const menuWidth = 192
  const estHeight = 230
  const left = Math.max(12, Math.min(rect.right - menuWidth, window.innerWidth - menuWidth - 12))
  const top =
    rect.bottom + estHeight + 12 > window.innerHeight && rect.top > estHeight
      ? Math.max(12, rect.top - estHeight - 6)
      : rect.bottom + 6
  openMenuTeam.value = team
  menuPosition.value = { top, left }
}

function closeActionMenu() {
  openMenuTeam.value = null
  menuPosition.value = null
}

function triggerMenuAction(fn: () => void) {
  fn()
  closeActionMenu()
}

function handleGlobalClick(e: MouseEvent) {
  if (!openMenuTeam.value) return
  const target = e.target as Node | null
  if (actionMenuRef.value && target && actionMenuRef.value.contains(target)) {
    return
  }
  closeActionMenu()
}

function handleGlobalKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && openMenuTeam.value) {
    closeActionMenu()
  }
}

const adjustTeam = ref<Team | null>(null)
const adjustWalletSnapshot = ref<TeamWallet | null>(null)
const submittingAdjust = ref(false)
const adjustIdempotencyKey = ref('')
const adjustForm = reactive({
  mode: 'deposit' as 'deposit' | 'deduct',
  amount: 0,
  paid_amount: undefined as number | undefined,
  bonus_amount: undefined as number | undefined,
  reason: '',
})

const groupsTeam = ref<Team | null>(null)
const globalRateFactorInput = ref('')
const groupRateInputs = reactive<Record<number, string>>({})
const selectedExclusiveIds = ref<number[]>([])
const submittingGroups = ref(false)

const quotasTeam = ref<Team | null>(null)
const submittingQuotas = ref(false)
const quotasForm = reactive({
  concurrency: 50,
  rpm_limit: 0,
  max_members: 50,
  max_api_keys: 200,
  max_custom_voices: 3,
  storage_quota_mb: 1024,
})

const parsedGlobalRateFactor = computed<number | null>(() => {
  const raw = globalRateFactorInput.value.trim()
  if (!raw) return null
  const num = Number(raw)
  if (!Number.isFinite(num) || num <= 0) return null
  return num
})

function previewEffectiveRate(group: AdminGroup): {
  rate: number
  globalOrDefaultRate: number
  source: 'custom' | 'global' | 'default'
} {
  const factor = parsedGlobalRateFactor.value
  const globalOrDefaultRate =
    factor !== null ? roundRateMultiplier(group.rate_multiplier * factor) : group.rate_multiplier
  const customRaw = (groupRateInputs[group.id] || '').trim()
  if (customRaw) {
    const customNum = Number(customRaw)
    if (Number.isFinite(customNum) && customNum > 0) {
      return { rate: roundRateMultiplier(customNum), globalOrDefaultRate, source: 'custom' }
    }
  }
  if (factor !== null) {
    return { rate: globalOrDefaultRate, globalOrDefaultRate, source: 'global' }
  }
  return { rate: group.rate_multiplier, globalOrDefaultRate, source: 'default' }
}

function effectiveRateSourceLabel(source: 'custom' | 'global' | 'default'): string {
  if (source === 'custom') return t('team.admin.effectiveSourceCustom')
  if (source === 'global') return t('team.admin.effectiveSourceGlobal')
  return t('team.admin.effectiveSourceDefault')
}

const statusTeam = ref<Team | null>(null)
const nextStatus = ref<TeamStatus>('active')
const submittingStatus = ref(false)

const deleteTeamTarget = ref<Team | null>(null)
const deletingTeam = ref(false)

const ledgerTeam = ref<Team | null>(null)
const ledgerWallet = ref<TeamWallet | null>(null)
const ledgerEntries = ref<TeamLedgerEntry[]>([])

const standardAdminGroups = computed(() =>
  adminGroups.value.filter((g) => g.subscription_type !== 'subscription' && g.status === 'active')
)
const publicStandardGroups = computed(() => standardAdminGroups.value.filter((g) => !g.is_exclusive))
const exclusiveStandardGroups = computed(() => standardAdminGroups.value.filter((g) => g.is_exclusive))

const currentAdjustBalance = computed(() => adjustWalletSnapshot.value?.balance ?? adjustTeam.value?.balance ?? 0)
const estimatedNewBalance = computed(() => {
  const delta = adjustForm.mode === 'deposit' ? Math.abs(Number(adjustForm.amount) || 0) : -Math.abs(Number(adjustForm.amount) || 0)
  const next = currentAdjustBalance.value + delta
  return Math.abs(next) < 1e-10 ? 0 : next
})

function customRateCount(team: Team): number {
  return Object.keys(team.group_rate_multipliers || {}).length
}

function switchAdminTab(tab: 'teams' | 'voice_capacity' | 'redeem_codes') {
  adminTab.value = tab
  if (tab === 'voice_capacity') {
    void loadVoiceCapacityRequests()
  }
}

function applyRouteTab() {
  const raw = String(route.query?.tab || '').trim().toLowerCase()
  if (raw === 'voice-capacity' || raw === 'voice_capacity') {
    adminTab.value = 'voice_capacity'
  } else if (raw === 'redeem-codes' || raw === 'redeem_codes') {
    adminTab.value = 'redeem_codes'
  }
}

async function loadVoiceCapacityRequests() {
  if (typeof adminTeamAPI.listVoiceCapacityRequests !== 'function') return
  loadingCapacityRequests.value = true
  try {
    const statusParam = capacityStatusFilter.value === 'all' ? 'all' : capacityStatusFilter.value
    const list = await adminTeamAPI.listVoiceCapacityRequests(statusParam)
    voiceCapacityRequests.value = list
    if (capacityStatusFilter.value === 'pending') {
      pendingVoiceCapacityCount.value = list.length
    } else {
      pendingVoiceCapacityCount.value = list.filter((r) => r.status === 'pending').length
    }
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    loadingCapacityRequests.value = false
  }
}

async function refreshPendingVoiceCapacityCount() {
  if (typeof adminTeamAPI.listVoiceCapacityRequests !== 'function') return
  try {
    const pending = await adminTeamAPI.listVoiceCapacityRequests('pending')
    pendingVoiceCapacityCount.value = pending.length
    if (capacityStatusFilter.value === 'pending') {
      voiceCapacityRequests.value = pending
    }
  } catch {
    // non-fatal badge fetch
  }
}

function setCapacityStatusFilter(status: 'pending' | 'all' | 'approved' | 'rejected') {
  capacityStatusFilter.value = status
  void loadVoiceCapacityRequests()
}

function openCapacityReviewModal(req: TeamVoiceCapacityRequest, action: 'approve' | 'reject') {
  capacityReviewTarget.value = req
  capacityReviewAction.value = action
  capacityReviewForm.approved_limit = Math.max(req.requested_limit, req.current_limit)
  capacityReviewForm.review_note = ''
}

async function submitCapacityReview() {
  const target = capacityReviewTarget.value
  if (!target) return
  submittingCapacityReview.value = true
  try {
    const action = capacityReviewAction.value
    await stepUp.run(() =>
      adminTeamAPI.reviewVoiceCapacityRequest(target.id, {
        action,
        ...(action === 'approve'
          ? { approved_limit: Number(capacityReviewForm.approved_limit) || target.requested_limit }
          : {}),
        review_note: capacityReviewForm.review_note,
      })
    )
    appStore.showSuccess(action === 'approve' ? '已批准该团队声纹上限扩容' : '已驳回该声纹扩容申请')
    capacityReviewTarget.value = null
    await Promise.all([loadVoiceCapacityRequests(), loadTeams()])
    void reminderStore?.fetchSummary(true)
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    submittingCapacityReview.value = false
  }
}

function capacityStatusLabel(status: string): string {
  switch (status) {
    case 'pending':
      return '待审批'
    case 'approved':
      return '已批准'
    case 'rejected':
      return '已驳回'
    case 'cancelled':
      return '已取消'
    default:
      return status
  }
}

function capacityStatusClass(status: string): string {
  switch (status) {
    case 'pending':
      return 'bg-amber-500/15 text-amber-700 dark:text-amber-300'
    case 'approved':
      return 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
    case 'rejected':
      return 'bg-rose-500/12 text-rose-600 dark:text-rose-400'
    default:
      return 'bg-gray-100 text-gray-600 dark:bg-white/[0.06] dark:text-gray-300'
  }
}

async function refreshTeamsAndCapacity() {
  await Promise.all([loadTeams(), refreshPendingVoiceCapacityCount()])
}

async function loadTeams() {
  loading.value = true
  try {
    teams.value = await adminTeamAPI.listTeams({ limit: 100 })
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    loading.value = false
  }
}

function regenerateAdjustIdem() {
  adjustIdempotencyKey.value = generateIdempotencyKey('admin-deposit')
}

function setAdjustMode(mode: 'deposit' | 'deduct') {
  adjustForm.mode = mode
  regenerateAdjustIdem()
}

function applyAdjustPreset(val: number) {
  adjustForm.mode = 'deposit'
  adjustForm.amount = val
  regenerateAdjustIdem()
}

async function openAdjustModal(team: Team) {
  adjustTeam.value = team
  adjustForm.mode = 'deposit'
  adjustForm.amount = 0
  adjustForm.paid_amount = undefined
  adjustForm.bonus_amount = undefined
  adjustForm.reason = ''
  regenerateAdjustIdem()
  adjustWalletSnapshot.value = await adminTeamAPI.getWallet(team.id).catch(() => null)
}

async function submitAdjust() {
  if (!adjustTeam.value || !(adjustForm.amount > 0)) return
  submittingAdjust.value = true
  try {
    const signedAmount = adjustForm.mode === 'deposit' ? Math.abs(Number(adjustForm.amount)) : -Math.abs(Number(adjustForm.amount))
    await stepUp.run(() =>
      adminTeamAPI.adjustWallet(adjustTeam.value!.id, {
        amount: signedAmount,
        reason: adjustForm.reason,
        idempotency_key: adjustIdempotencyKey.value || generateIdempotencyKey('admin-deposit'),
        ...(adjustForm.mode === 'deposit' && adjustForm.paid_amount !== undefined && adjustForm.paid_amount !== null && String(adjustForm.paid_amount) !== ''
          ? { paid_amount: Number(adjustForm.paid_amount) }
          : {}),
        ...(adjustForm.mode === 'deposit' && adjustForm.bonus_amount !== undefined && adjustForm.bonus_amount !== null && String(adjustForm.bonus_amount) !== ''
          ? { bonus_amount: Number(adjustForm.bonus_amount) }
          : {}),
      })
    )
    appStore.showSuccess(t('team.admin.adjustSuccess'))
    adjustTeam.value = null
    await loadTeams()
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    submittingAdjust.value = false
  }
}

async function openGroupsModal(team: Team) {
  groupsTeam.value = team
  globalRateFactorInput.value =
    team.group_rate_factor !== undefined && team.group_rate_factor !== null ? String(team.group_rate_factor) : ''
  if (adminGroups.value.length === 0) {
    adminGroups.value = await getAllAdminGroups().catch(() => [])
  }
  for (const k of Object.keys(groupRateInputs)) {
    delete groupRateInputs[Number(k)]
  }
  const existingRates = team.group_rate_multipliers || {}
  for (const g of standardAdminGroups.value) {
    const val = existingRates[String(g.id)]
    groupRateInputs[g.id] = val !== undefined && val !== null ? String(val) : ''
  }
  selectedExclusiveIds.value = [...(team.exclusive_group_ids || [])]
}

async function submitAllowedGroups() {
  if (!groupsTeam.value) return
  const rawFactor = globalRateFactorInput.value.trim()
  let factorOptions: { group_rate_factor?: number; clear_group_rate_factor?: boolean }
  if (rawFactor === '') {
    factorOptions = { clear_group_rate_factor: true }
  } else {
    const parsedFactor = Number(rawFactor)
    if (!Number.isFinite(parsedFactor) || parsedFactor < 0.0001 || parsedFactor >= 1_000_000) {
      appStore.showError(t('team.admin.globalRateFactorInvalid'))
      return
    }
    factorOptions = { group_rate_factor: parsedFactor }
  }

  submittingGroups.value = true
  try {
    const grants: TeamAdminAllowedGroupInput[] = []
    for (const g of publicStandardGroups.value) {
      const raw = (groupRateInputs[g.id] || '').trim()
      if (!raw) continue
      const parsed = Number(raw)
      if (Number.isFinite(parsed) && parsed > 0) {
        grants.push({ group_id: g.id, rate_multiplier: parsed })
      }
    }
    for (const gid of selectedExclusiveIds.value) {
      const raw = (groupRateInputs[gid] || '').trim()
      const parsed = raw ? Number(raw) : undefined
      grants.push({
        group_id: gid,
        ...(parsed && Number.isFinite(parsed) && parsed > 0 ? { rate_multiplier: parsed } : {}),
      })
    }
    await stepUp.run(() => adminTeamAPI.updateAllowedGroups(groupsTeam.value!.id, grants, factorOptions))
    appStore.showSuccess(t('team.admin.allowedGroupsSaved'))
    groupsTeam.value = null
    await loadTeams()
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    submittingGroups.value = false
  }
}

function openQuotasModal(team: Team) {
  quotasTeam.value = team
  quotasForm.concurrency = team.concurrency ?? 50
  quotasForm.rpm_limit = team.rpm_limit ?? 0
  quotasForm.max_members = team.max_members ?? 50
  quotasForm.max_api_keys = team.max_api_keys ?? 200
  quotasForm.max_custom_voices = team.max_custom_voices ?? 3
  quotasForm.storage_quota_mb = team.storage_quota_mb ?? 1024
}

async function submitQuotas() {
  if (!quotasTeam.value) return
  submittingQuotas.value = true
  try {
    await stepUp.run(() =>
      adminTeamAPI.updateQuotas(quotasTeam.value!.id, {
        concurrency: Number(quotasForm.concurrency) || 1,
        rpm_limit: Number(quotasForm.rpm_limit) || 0,
        max_members: Number(quotasForm.max_members) || 1,
        max_api_keys: Number(quotasForm.max_api_keys) || 1,
        max_custom_voices: Math.max(0, Math.min(200, Math.trunc(Number(quotasForm.max_custom_voices) || 0))),
        storage_quota_mb: Math.max(0, Math.min(1048576, Math.trunc(Number(quotasForm.storage_quota_mb) || 0))),
      })
    )
    appStore.showSuccess(t('team.common.save'))
    quotasTeam.value = null
    await loadTeams()
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    submittingQuotas.value = false
  }
}

function openStatusModal(team: Team) {
  statusTeam.value = team
  nextStatus.value = team.status
}

async function submitStatus() {
  if (!statusTeam.value) return
  submittingStatus.value = true
  try {
    await stepUp.run(() => adminTeamAPI.updateStatus(statusTeam.value!.id, nextStatus.value))
    appStore.showSuccess(t('team.admin.statusUpdated'))
    statusTeam.value = null
    await loadTeams()
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    submittingStatus.value = false
  }
}

async function submitDeleteTeam() {
  if (!deleteTeamTarget.value) return
  deletingTeam.value = true
  try {
    await stepUp.run(() => adminTeamAPI.deleteTeam(deleteTeamTarget.value!.id))
    appStore.showSuccess(t('team.admin.deleteSuccess'))
    deleteTeamTarget.value = null
    await loadTeams()
  } catch (err) {
    if ((err as { code?: string })?.code !== 'STEP_UP_CANCELLED') {
      appStore.showError(extractTeamErrorMessage(err))
    }
  } finally {
    deletingTeam.value = false
  }
}

async function openWalletDrawer(team: Team) {
  ledgerTeam.value = team
  ledgerWallet.value = null
  ledgerEntries.value = []
  try {
    const [w, rows] = await Promise.all([
      adminTeamAPI.getWallet(team.id),
      adminTeamAPI.listWalletLedger(team.id, { offset: 0, limit: 50 }),
    ])
    ledgerWallet.value = w
    ledgerEntries.value = rows
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  }
}

watch(
  () => route.query?.tab,
  () => {
    applyRouteTab()
    if (adminTab.value === 'voice_capacity') {
      void loadVoiceCapacityRequests()
    }
  }
)

onMounted(() => {
  applyRouteTab()
  void loadTeams()
  if (adminTab.value === 'voice_capacity') {
    void loadVoiceCapacityRequests()
  } else {
    void refreshPendingVoiceCapacityCount()
  }
  window.addEventListener('click', handleGlobalClick)
  window.addEventListener('keydown', handleGlobalKeydown)
  window.addEventListener('scroll', closeActionMenu, true)
})

onBeforeUnmount(() => {
  window.removeEventListener('click', handleGlobalClick)
  window.removeEventListener('keydown', handleGlobalKeydown)
  window.removeEventListener('scroll', closeActionMenu, true)
})
</script>
