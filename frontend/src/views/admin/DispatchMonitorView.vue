<template>
  <AppLayout>
    <div class="space-y-6 pb-10">
      <!-- Header & Controls -->
      <div
        class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-800 dark:bg-dark-900"
      >
        <div class="flex flex-col gap-4 lg:flex-row lg:items-center lg:justify-between">
          <div class="space-y-1">
            <div class="flex items-center gap-2.5">
              <h1 class="text-xl font-semibold tracking-tight text-gray-900 dark:text-white">
                {{ t('admin.dispatchMonitor.title') }}
              </h1>
              <span
                class="inline-flex items-center gap-1.5 rounded-full bg-emerald-50 px-2.5 py-0.5 text-xs font-medium text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300"
              >
                <span class="h-1.5 w-1.5 rounded-full bg-emerald-500"></span>
                Phase 1
              </span>
            </div>
            <p class="text-sm text-gray-500 dark:text-dark-400">
              {{ t('admin.dispatchMonitor.description') }}
            </p>
            <p class="text-xs text-gray-400 dark:text-dark-500">
              {{ t('admin.dispatchMonitor.readOnlyHint') }}
              <span v-if="lastUpdatedLabel" class="ml-2 font-mono">
                · {{ t('admin.dispatchMonitor.lastUpdated') }} {{ lastUpdatedLabel }}
              </span>
            </p>
          </div>

          <div class="flex flex-wrap items-center gap-2">
            <!-- Time range segmented control -->
            <div
              class="inline-flex rounded-xl border border-gray-200 bg-gray-50 p-0.5 dark:border-dark-700 dark:bg-dark-800"
            >
              <button
                v-for="r in timeRanges"
                :key="r"
                type="button"
                class="rounded-lg px-2.5 py-1 text-xs font-medium transition-colors"
                :class="
                  selectedRange === r
                    ? 'bg-white text-gray-900 shadow-sm dark:bg-dark-700 dark:text-white'
                    : 'text-gray-500 hover:text-gray-800 dark:text-dark-400 dark:hover:text-dark-200'
                "
                @click="onRangeChange(r)"
              >
                {{ r }}
              </button>
            </div>

            <!-- Auto refresh selector -->
            <select
              v-model.number="autoRefreshSec"
              class="rounded-xl border border-gray-200 bg-white px-3 py-1.5 text-xs font-medium text-gray-700 focus:border-primary-500 focus:outline-none dark:border-dark-700 dark:bg-dark-800 dark:text-dark-200"
            >
              <option :value="0">{{ t('admin.dispatchMonitor.autoRefreshOff') }}</option>
              <option :value="10">{{ t('admin.dispatchMonitor.autoRefresh10s') }}</option>
              <option :value="30">{{ t('admin.dispatchMonitor.autoRefresh30s') }}</option>
            </select>

            <!-- Manual refresh -->
            <button
              type="button"
              :disabled="loading"
              class="inline-flex items-center gap-1.5 rounded-xl bg-primary-600 px-3.5 py-1.5 text-xs font-medium text-white shadow-sm transition-colors hover:bg-primary-700 disabled:opacity-60"
              @click="refreshAll()"
            >
              <svg
                class="h-3.5 w-3.5"
                :class="{ 'animate-spin': loading }"
                fill="none"
                viewBox="0 0 24 24"
                stroke="currentColor"
                stroke-width="2"
              >
                <path
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15"
                />
              </svg>
              {{ t('admin.dispatchMonitor.refreshNow') }}
            </button>
          </div>
        </div>
      </div>

      <!-- Error banner -->
      <div
        v-if="errorMessage"
        class="rounded-2xl border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-700 dark:border-red-900/50 dark:bg-red-900/20 dark:text-red-300"
      >
        {{ errorMessage }}
      </div>

      <!-- Dependency Health Pills -->
      <div
        v-if="overview"
        class="rounded-2xl border border-gray-200/80 bg-white p-4 shadow-sm dark:border-dark-800 dark:bg-dark-900"
      >
        <div class="mb-3 text-xs font-semibold uppercase tracking-wider text-gray-500 dark:text-dark-400">
          {{ t('admin.dispatchMonitor.dependenciesTitle') }}
        </div>
        <div class="flex flex-wrap gap-2.5">
          <div
            v-for="dep in overview.dependencies"
            :key="dep.key"
            class="inline-flex items-center gap-2 rounded-xl border px-3 py-1.5 text-xs font-medium"
            :class="depBadgeClass(dep.status)"
          >
            <span class="h-2 w-2 rounded-full" :class="depDotClass(dep.status)"></span>
            <span>{{ dep.label }}</span>
            <span class="opacity-75">{{ depStatusText(dep.status) }}</span>
            <span v-if="dep.latency_ms && dep.latency_ms > 0" class="font-mono opacity-75">
              {{ dep.latency_ms }}ms
            </span>
            <span v-if="dep.detail" class="rounded bg-black/5 px-1.5 py-0.5 font-mono text-[11px] dark:bg-white/10">
              {{ dep.detail }}
            </span>
          </div>
        </div>
      </div>

      <!-- 3-Tier Image Upscale Live Status Cards -->
      <div v-if="overview" class="space-y-3">
        <h2 class="text-sm font-semibold text-gray-700 dark:text-dark-200">
          {{ t('admin.dispatchMonitor.layersTitle') }}
        </h2>
        <div class="grid grid-cols-1 gap-4 lg:grid-cols-3">
          <!-- Layer 1: Office Mini -->
          <div
            class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-800 dark:bg-dark-900"
          >
            <div class="flex items-start justify-between gap-2">
              <div>
                <div class="text-sm font-semibold text-gray-900 dark:text-white">
                  {{ t('admin.dispatchMonitor.layer1Title') }}
                </div>
                <div class="text-xs text-gray-500 dark:text-dark-400">
                  {{ t('admin.dispatchMonitor.layer1Role') }}
                </div>
              </div>
              <span
                class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-xs font-medium"
                :class="
                  mini.reachable && mini.comfy_up
                    ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
                    : mini.reachable
                      ? 'bg-amber-50 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300'
                      : 'bg-red-50 text-red-700 dark:bg-red-900/30 dark:text-red-300'
                "
              >
                <span
                  class="h-1.5 w-1.5 rounded-full"
                  :class="mini.reachable && mini.comfy_up ? 'bg-emerald-500' : mini.reachable ? 'bg-amber-500' : 'bg-red-500'"
                ></span>
                {{
                  mini.reachable && mini.comfy_up
                    ? t('admin.dispatchMonitor.comfyReady')
                    : mini.reachable
                      ? t('admin.dispatchMonitor.comfyDown')
                      : t('admin.dispatchMonitor.unreachable')
                }}
              </span>
            </div>

            <div class="mt-4 grid grid-cols-2 gap-3 text-xs">
              <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-800/70">
                <div class="text-gray-500 dark:text-dark-400">{{ t('admin.dispatchMonitor.inFlight') }}</div>
                <div class="mt-1 font-mono text-lg font-semibold tabular-nums text-gray-900 dark:text-white">
                  {{ mini.local_in_flight }} / {{ mini.local_max_concurrent }}
                </div>
              </div>
              <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-800/70">
                <div class="text-gray-500 dark:text-dark-400">{{ t('admin.dispatchMonitor.queueDepth') }}</div>
                <div class="mt-1 font-mono text-lg font-semibold tabular-nums text-gray-900 dark:text-white">
                  {{ mini.remote_queue_depth }}
                </div>
              </div>
            </div>

            <div class="mt-3 space-y-1.5 text-xs text-gray-600 dark:text-dark-300">
              <div class="flex items-center justify-between">
                <span>{{ t('admin.dispatchMonitor.localQueue') }}</span>
                <span class="font-mono tabular-nums">
                  {{ t('admin.dispatchMonitor.interactiveQueue') }} {{ mini.local_queue_interactive }} ·
                  {{ t('admin.dispatchMonitor.batchQueue') }} {{ mini.local_queue_batch }} / {{ mini.local_max_queue }}
                </span>
              </div>
              <div class="flex items-center justify-between">
                <span>{{ t('admin.dispatchMonitor.latencyP50P95') }}</span>
                <span class="font-mono tabular-nums">
                  {{ formatMs(stats.latency.mini_p50_ms) }} / {{ formatMs(stats.latency.mini_p95_ms) }}
                </span>
              </div>
              <div class="flex items-center justify-between">
                <span>RTT</span>
                <span class="font-mono tabular-nums">{{ mini.rtt_ms }}ms</span>
              </div>
              <div v-if="mini.probe_error" class="font-mono text-red-600 dark:text-red-400">
                {{ mini.probe_error }}
              </div>
            </div>
          </div>

          <!-- Layer 2: Tokyo Colab T4 Warm Pool -->
          <div
            class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-800 dark:bg-dark-900"
          >
            <div class="flex items-start justify-between gap-2">
              <div>
                <div class="text-sm font-semibold text-gray-900 dark:text-white">
                  {{ t('admin.dispatchMonitor.layer2Title') }}
                </div>
                <div class="text-xs text-gray-500 dark:text-dark-400">
                  {{ t('admin.dispatchMonitor.layer2Role') }}
                </div>
              </div>
              <span
                class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-xs font-medium"
                :class="colabStateBadgeClass(colab.pool_state)"
              >
                <span class="h-1.5 w-1.5 rounded-full" :class="colabStateDotClass(colab.pool_state)"></span>
                {{ colabStateLabel(colab.pool_state) }}
              </span>
            </div>

            <div class="mt-4 grid grid-cols-2 gap-3 text-xs">
              <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-800/70">
                <div class="text-gray-500 dark:text-dark-400">{{ t('admin.dispatchMonitor.inFlight') }}</div>
                <div class="mt-1 font-mono text-lg font-semibold tabular-nums text-gray-900 dark:text-white">
                  {{ colab.local_in_flight }} / {{ colab.local_max_concurrent }}
                </div>
              </div>
              <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-800/70">
                <div class="text-gray-500 dark:text-dark-400">{{ t('admin.dispatchMonitor.idleCountdown') }}</div>
                <div class="mt-1 font-mono text-lg font-semibold tabular-nums text-gray-900 dark:text-white">
                  {{ colab.idle_remaining_sec > 0 ? formatSec(colab.idle_remaining_sec) : '--' }}
                </div>
              </div>
            </div>

            <div class="mt-3 space-y-1.5 text-xs text-gray-600 dark:text-dark-300">
              <div class="flex items-center justify-between">
                <span>{{ colab.local_circuit_open ? t('admin.dispatchMonitor.localCircuitOpen') : t('admin.dispatchMonitor.localCircuitClosed') }}</span>
                <span
                  class="font-mono tabular-nums"
                  :class="colab.local_circuit_open ? 'font-semibold text-red-600 dark:text-red-400' : 'text-emerald-600 dark:text-emerald-400'"
                >
                  {{ colab.local_circuit_open ? formatSec(colab.local_circuit_remaining_sec) : 'OK' }}
                </span>
              </div>
              <div class="flex items-center justify-between">
                <span>{{ t('admin.dispatchMonitor.activeWorker') }}</span>
                <span class="font-mono">{{ colab.active_worker || '--' }}</span>
              </div>
              <div class="flex items-center justify-between">
                <span>{{ t('admin.dispatchMonitor.remoteCompletedFailed') }}</span>
                <span class="font-mono tabular-nums">
                  {{ colab.remote_total_completed }} / {{ colab.remote_total_failed }}
                </span>
              </div>
              <div class="flex items-center justify-between">
                <span>{{ t('admin.dispatchMonitor.latencyP50P95') }}</span>
                <span class="font-mono tabular-nums">
                  {{ formatMs(stats.latency.colab_p50_ms) }} / {{ formatMs(stats.latency.colab_p95_ms) }}
                </span>
              </div>
              <div v-if="colab.probe_error || colab.remote_last_error_code" class="font-mono text-amber-600 dark:text-amber-400">
                {{ colab.probe_error || colab.remote_last_error_code }}
              </div>
            </div>
          </div>

          <!-- Layer 3: Aliyun Fallback -->
          <div
            class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-800 dark:bg-dark-900"
          >
            <div class="flex items-start justify-between gap-2">
              <div>
                <div class="text-sm font-semibold text-gray-900 dark:text-white">
                  {{ t('admin.dispatchMonitor.layer3Title') }}
                </div>
                <div class="text-xs text-gray-500 dark:text-dark-400">
                  {{ t('admin.dispatchMonitor.layer3Role') }}
                </div>
              </div>
              <span
                class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-xs font-medium"
                :class="
                  !aliyun.enabled
                    ? 'bg-gray-100 text-gray-500 dark:bg-dark-800 dark:text-dark-400'
                    : aliyun.calls_since_boot === 0
                      ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
                      : 'bg-amber-50 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300'
                "
              >
                <span
                  class="h-1.5 w-1.5 rounded-full"
                  :class="!aliyun.enabled ? 'bg-gray-400' : aliyun.calls_since_boot === 0 ? 'bg-emerald-500' : 'bg-amber-500'"
                ></span>
                {{ aliyun.enabled ? t('admin.dispatchMonitor.statusOk') : t('admin.dispatchMonitor.statusDisabled') }}
              </span>
            </div>

            <div class="mt-4 grid grid-cols-2 gap-3 text-xs">
              <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-800/70">
                <div class="text-gray-500 dark:text-dark-400">{{ t('admin.dispatchMonitor.aliyunCallsBoot') }}</div>
                <div class="mt-1 font-mono text-lg font-semibold tabular-nums text-gray-900 dark:text-white">
                  {{ aliyun.calls_since_boot }}
                </div>
              </div>
              <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-800/70">
                <div class="text-gray-500 dark:text-dark-400">{{ t('admin.dispatchMonitor.inFlight') }}</div>
                <div class="mt-1 font-mono text-lg font-semibold tabular-nums text-gray-900 dark:text-white">
                  {{ aliyun.local_in_flight }} ({{ aliyun.local_waiting }})
                </div>
              </div>
            </div>

            <div class="mt-3 space-y-2 text-xs">
              <div class="flex items-center justify-between text-gray-600 dark:text-dark-300">
                <span>{{ t('admin.dispatchMonitor.aliyunFreeQuota') }}</span>
                <span class="font-mono tabular-nums">
                  {{ aliyun.calls_since_boot }} / {{ aliyun.monthly_free_quota }}
                </span>
              </div>
              <div class="h-2 w-full overflow-hidden rounded-full bg-gray-100 dark:bg-dark-800">
                <div
                  class="h-full rounded-full transition-all"
                  :class="aliyunQuotaPct >= 80 ? 'bg-red-500' : aliyunQuotaPct > 0 ? 'bg-amber-500' : 'bg-emerald-500'"
                  :style="{ width: `${Math.min(100, aliyunQuotaPct)}%` }"
                ></div>
              </div>
              <p class="text-[11px] text-gray-500 dark:text-dark-400">
                {{
                  aliyun.calls_since_boot === 0
                    ? t('admin.dispatchMonitor.aliyunSafeHint')
                    : t('admin.dispatchMonitor.aliyunWarnHint')
                }}
              </p>
            </div>
          </div>
        </div>

        <!-- Central Work-Stealing Dispatcher & Makespan Card -->
        <div
          v-if="dispatcher && dispatcher.enabled"
          class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-800 dark:bg-dark-900"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex items-center gap-2">
              <span class="text-sm font-semibold text-gray-900 dark:text-white">
                {{ t('admin.dispatchMonitor.dispatcherTitle') }}
              </span>
              <span
                class="inline-flex items-center gap-1.5 rounded-full bg-indigo-50 px-2.5 py-0.5 text-xs font-medium text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300"
              >
                <span class="h-1.5 w-1.5 rounded-full bg-indigo-500"></span>
                {{ t('admin.dispatchMonitor.dispatcherActive') }}
              </span>
            </div>
            <span class="font-mono text-xs text-gray-500 dark:text-dark-400">
              min_saving ≥ {{ dispatcher.min_saving_sec }}s
            </span>
          </div>

          <div class="mt-4 grid grid-cols-2 gap-3 text-xs lg:grid-cols-4">
            <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-800/70">
              <div class="text-gray-500 dark:text-dark-400">{{ t('admin.dispatchMonitor.dispatcherCentralQueue') }}</div>
              <div class="mt-1 font-mono text-lg font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ dispatcher.central_queue_depth }} / {{ dispatcher.central_max_queue }}
              </div>
              <div class="mt-0.5 font-mono text-[11px] text-gray-500 dark:text-dark-400">
                {{ t('admin.dispatchMonitor.interactiveQueue') }} {{ dispatcher.central_queue_interactive }} ·
                {{ t('admin.dispatchMonitor.batchQueue') }} {{ dispatcher.central_queue_batch }} ·
                requeue {{ dispatcher.central_queue_requeue }}
              </div>
            </div>

            <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-800/70">
              <div class="text-gray-500 dark:text-dark-400">{{ t('admin.dispatchMonitor.dispatcherSourcePermits') }}</div>
              <div class="mt-1 font-mono text-lg font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ dispatcher.source_permits_in_use }} / {{ dispatcher.source_permits_max }}
              </div>
              <div class="mt-0.5 font-mono text-[11px] text-gray-500 dark:text-dark-400">
                Mini {{ dispatcher.mini_in_flight }}/{{ dispatcher.mini_max_concurrent }} ·
                T4 {{ dispatcher.colab_in_flight }}/{{ dispatcher.colab_max_concurrent }}
              </div>
            </div>

            <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-800/70">
              <div class="text-gray-500 dark:text-dark-400">{{ t('admin.dispatchMonitor.dispatcherPrewarmState') }}</div>
              <div class="mt-1 flex items-center gap-1.5 text-sm font-semibold text-gray-900 dark:text-white">
                <span
                  class="h-2 w-2 rounded-full"
                  :class="
                    dispatcher.colab_warm_cached
                      ? 'bg-emerald-500'
                      : dispatcher.colab_prewarming
                        ? 'bg-amber-500'
                        : dispatcher.prewarm_backoff_sec > 0
                          ? 'bg-red-500'
                          : 'bg-sky-500'
                  "
                ></span>
                <span>{{ dispatcherWarmStateText }}</span>
              </div>
              <div class="mt-0.5 font-mono text-[11px] text-gray-500 dark:text-dark-400">
                {{ t('admin.dispatchMonitor.dispatcherPrewarmTriggers') }}: {{ dispatcher.prewarm_triggers_total }}
                <span v-if="dispatcher.colab_warm_cached && dispatcher.colab_warm_remaining_sec > 0">
                  · {{ formatSec(dispatcher.colab_warm_remaining_sec) }}
                </span>
                <span v-else-if="dispatcher.prewarm_backoff_sec > 0">
                  · {{ formatSec(dispatcher.prewarm_backoff_sec) }}
                </span>
              </div>
            </div>

            <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-800/70">
              <div class="text-gray-500 dark:text-dark-400">{{ t('admin.dispatchMonitor.dispatcherLastDecision') }}</div>
              <div class="mt-1 text-sm font-semibold text-gray-900 dark:text-white">
                {{ dispatcherDecisionLabel }}
              </div>
              <div
                v-if="dispatcher.last_decision && dispatcher.last_decision.action"
                class="mt-0.5 font-mono text-[11px] text-gray-500 dark:text-dark-400"
              >
                <template v-if="dispatcher.last_decision.mini_makespan_sec > 0">
                  Mini {{ dispatcher.last_decision.mini_makespan_sec }}s → Hybrid {{ dispatcher.last_decision.hybrid_makespan_sec }}s
                  ({{ t('admin.dispatchMonitor.dispatcherDecisionSaving') }} {{ dispatcher.last_decision.saving_sec }}s)
                </template>
                <template v-else-if="dispatcher.last_decision.at">
                  {{ formatTime(dispatcher.last_decision.at) }}
                </template>
              </div>
            </div>
          </div>

          <div class="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-gray-100 pt-3 text-xs text-gray-600 dark:border-dark-800 dark:text-dark-300">
            <span class="font-medium">{{ t('admin.dispatchMonitor.dispatcherEmaTitle') }}</span>
            <div class="flex flex-wrap gap-3 font-mono text-[11px] tabular-nums">
              <span>Mini 2K: <strong>{{ dispatcher.ema.mini_2k_sec }}s</strong></span>
              <span>Mini 4K: <strong>{{ dispatcher.ema.mini_4k_sec }}s</strong></span>
              <span>T4 Boot: <strong>{{ dispatcher.ema.colab_boot_sec }}s</strong></span>
              <span>T4 2K: <strong>{{ dispatcher.ema.colab_warm_2k_sec }}s</strong></span>
              <span>T4 4K: <strong>{{ dispatcher.ema.colab_warm_4k_sec }}s</strong></span>
            </div>
          </div>
        </div>
      </div>

      <!-- Middle Row: Upscale Routing Distribution + BatchImage Queue & Providers -->
      <div v-if="overview" class="grid grid-cols-1 gap-6 xl:grid-cols-2">
        <!-- Left: Upscale Stats & Route Traces -->
        <div
          class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-800 dark:bg-dark-900"
        >
          <h2 class="text-sm font-semibold text-gray-900 dark:text-white">
            {{ t('admin.dispatchMonitor.upscaleStatsTitle') }}
          </h2>

          <div class="mt-4 grid grid-cols-2 gap-3 sm:grid-cols-5">
            <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-800/70">
              <div class="text-[11px] text-gray-500 dark:text-dark-400">{{ t('admin.dispatchMonitor.totalRequests') }}</div>
              <div class="mt-1 font-mono text-base font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ stats.total_requests }}
              </div>
            </div>
            <div class="rounded-xl bg-emerald-50/70 p-3 dark:bg-emerald-900/20">
              <div class="text-[11px] text-emerald-700 dark:text-emerald-300">{{ t('admin.dispatchMonitor.succeeded') }}</div>
              <div class="mt-1 font-mono text-base font-semibold tabular-nums text-emerald-700 dark:text-emerald-300">
                {{ stats.succeeded }}
              </div>
            </div>
            <div class="rounded-xl bg-amber-50/70 p-3 dark:bg-amber-900/20">
              <div class="text-[11px] text-amber-700 dark:text-amber-300">{{ t('admin.dispatchMonitor.clientRejected4xx') }}</div>
              <div class="mt-1 font-mono text-base font-semibold tabular-nums text-amber-700 dark:text-amber-300">
                {{ stats.client_rejected_4xx }}
              </div>
            </div>
            <div class="rounded-xl bg-red-50/70 p-3 dark:bg-red-900/20">
              <div class="text-[11px] text-red-700 dark:text-red-300">{{ t('admin.dispatchMonitor.failed5xx') }}</div>
              <div class="mt-1 font-mono text-base font-semibold tabular-nums text-red-700 dark:text-red-300">
                {{ stats.failed_5xx }}
              </div>
            </div>
            <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-800/70">
              <div class="text-[11px] text-gray-500 dark:text-dark-400">{{ t('admin.dispatchMonitor.circuitTrips') }}</div>
              <div class="mt-1 font-mono text-base font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ stats.colab_circuit_trips }}
              </div>
            </div>
          </div>

          <!-- Layer Share Bar -->
          <div class="mt-5 space-y-2">
            <div class="flex items-center justify-between text-xs text-gray-600 dark:text-dark-300">
              <span class="font-medium">{{ t('admin.dispatchMonitor.layerDistribution') }}</span>
              <span class="font-mono text-[11px]">
                2K: {{ stats.by_scale['2x'] || 0 }} · 4K: {{ stats.by_scale['4x'] || 0 }}
              </span>
            </div>
            <div class="flex h-3 w-full overflow-hidden rounded-full bg-gray-100 dark:bg-dark-800">
              <div
                class="bg-blue-500 transition-all"
                :style="{ width: `${layerShare.mini}%` }"
                title="Office Mini"
              ></div>
              <div
                class="bg-emerald-500 transition-all"
                :style="{ width: `${layerShare.colab}%` }"
                title="Tokyo Colab T4"
              ></div>
              <div
                class="bg-amber-500 transition-all"
                :style="{ width: `${layerShare.aliyun}%` }"
                title="Aliyun"
              ></div>
            </div>
            <div class="flex flex-wrap gap-4 text-xs text-gray-600 dark:text-dark-300">
              <span class="inline-flex items-center gap-1.5">
                <span class="h-2.5 w-2.5 rounded-sm bg-blue-500"></span>
                Mini: <strong class="font-mono">{{ stats.by_layer.mini || 0 }}</strong> ({{ layerShare.mini }}%)
              </span>
              <span class="inline-flex items-center gap-1.5">
                <span class="h-2.5 w-2.5 rounded-sm bg-emerald-500"></span>
                Colab T4: <strong class="font-mono">{{ stats.by_layer.colab || 0 }}</strong> ({{ layerShare.colab }}%)
              </span>
              <span class="inline-flex items-center gap-1.5">
                <span class="h-2.5 w-2.5 rounded-sm bg-amber-500"></span>
                Aliyun: <strong class="font-mono">{{ stats.by_layer.aliyun || 0 }}</strong> ({{ layerShare.aliyun }}%)
              </span>
            </div>
          </div>

          <!-- Route Path Breakdown -->
          <div class="mt-5">
            <div class="mb-2 text-xs font-medium text-gray-600 dark:text-dark-300">
              {{ t('admin.dispatchMonitor.routeTracesTitle') }}
            </div>
            <div class="divide-y divide-gray-100 rounded-xl border border-gray-100 text-xs dark:divide-dark-800 dark:border-dark-800">
              <div
                v-for="row in routeRows"
                :key="row.key"
                class="flex items-center justify-between px-3 py-2"
              >
                <span class="text-gray-700 dark:text-dark-200">{{ row.label }}</span>
                <span class="font-mono font-semibold tabular-nums text-gray-900 dark:text-white">
                  {{ row.count }}
                </span>
              </div>
            </div>
          </div>
        </div>

        <!-- Right: BatchImage Queue & Provider Stats -->
        <div
          class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-800 dark:bg-dark-900"
        >
          <div class="flex items-center justify-between">
            <h2 class="text-sm font-semibold text-gray-900 dark:text-white">
              {{ t('admin.dispatchMonitor.batchSectionTitle') }}
            </h2>
            <span class="rounded-md bg-gray-100 px-2 py-0.5 font-mono text-[11px] text-gray-600 dark:bg-dark-800 dark:text-dark-300">
              {{ selectedRange }}
            </span>
          </div>

          <div
            v-if="!batch.available"
            class="mt-6 rounded-xl bg-gray-50 p-6 text-center text-xs text-gray-500 dark:bg-dark-800/60 dark:text-dark-400"
          >
            {{ t('admin.dispatchMonitor.batchUnavailable') }}
          </div>

          <template v-else>
            <!-- Live Queue Watermarks -->
            <div class="mt-4 grid grid-cols-2 gap-3 sm:grid-cols-4">
              <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-800/70">
                <div class="text-[11px] text-gray-500 dark:text-dark-400">{{ t('admin.dispatchMonitor.queueQueued') }}</div>
                <div class="mt-1 font-mono text-lg font-semibold tabular-nums text-gray-900 dark:text-white">
                  {{ batch.queue.queued }}
                </div>
              </div>
              <div class="rounded-xl bg-blue-50/70 p-3 dark:bg-blue-900/20">
                <div class="text-[11px] text-blue-700 dark:text-blue-300">{{ t('admin.dispatchMonitor.queueRunning') }}</div>
                <div class="mt-1 font-mono text-lg font-semibold tabular-nums text-blue-700 dark:text-blue-300">
                  {{ batch.queue.running }}
                </div>
              </div>
              <div class="rounded-xl bg-purple-50/70 p-3 dark:bg-purple-900/20">
                <div class="text-[11px] text-purple-700 dark:text-purple-300">{{ t('admin.dispatchMonitor.queueIndexing') }}</div>
                <div class="mt-1 font-mono text-lg font-semibold tabular-nums text-purple-700 dark:text-purple-300">
                  {{ batch.queue.indexing }}
                </div>
              </div>
              <div class="rounded-xl bg-gray-50 p-3 dark:bg-dark-800/70">
                <div class="text-[11px] text-gray-500 dark:text-dark-400">{{ t('admin.dispatchMonitor.queueSettling') }}</div>
                <div class="mt-1 font-mono text-lg font-semibold tabular-nums text-gray-900 dark:text-white">
                  {{ batch.queue.settling }}
                </div>
              </div>
            </div>

            <!-- Window Outcomes -->
            <div class="mt-3 flex flex-wrap items-center gap-x-5 gap-y-1.5 rounded-xl bg-gray-50 px-3.5 py-2.5 text-xs text-gray-600 dark:bg-dark-800/60 dark:text-dark-300">
              <span>
                {{ t('admin.dispatchMonitor.rangeCompleted') }}:
                <strong class="font-mono text-emerald-600 dark:text-emerald-400">{{ batch.queue.completed_in_range }}</strong>
              </span>
              <span>
                {{ t('admin.dispatchMonitor.rangeFailed') }}:
                <strong
                  class="font-mono"
                  :class="batch.queue.failed_in_range > 0 ? 'text-red-600 dark:text-red-400' : 'text-gray-900 dark:text-white'"
                >
                  {{ batch.queue.failed_in_range }}
                </strong>
              </span>
              <span>
                {{ t('admin.dispatchMonitor.rangeItems') }}:
                <strong class="font-mono">{{ batch.queue.items_succeeded_in_range }} / {{ batch.queue.items_failed_in_range }}</strong>
              </span>
              <span
                v-if="batch.queue.unsettled_hold_count > 0"
                class="font-semibold text-red-600 dark:text-red-400"
              >
                {{ t('admin.dispatchMonitor.unsettledHolds') }}: {{ batch.queue.unsettled_hold_count }}
              </span>
            </div>

            <!-- Provider Table -->
            <div class="mt-4 overflow-x-auto">
              <table class="min-w-full divide-y divide-gray-100 text-xs dark:divide-dark-800">
                <thead>
                  <tr class="text-left text-gray-500 dark:text-dark-400">
                    <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.providerTable.provider') }}</th>
                    <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.providerTable.jobs') }}</th>
                    <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.providerTable.items') }}</th>
                    <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.providerTable.avgDuration') }}</th>
                    <th class="pb-2 font-medium">{{ t('admin.dispatchMonitor.providerTable.topError') }}</th>
                  </tr>
                </thead>
                <tbody class="divide-y divide-gray-100 dark:divide-dark-800">
                  <tr v-if="batch.providers.length === 0">
                    <td colspan="5" class="py-6 text-center text-gray-400 dark:text-dark-500">
                      {{ t('admin.dispatchMonitor.providerTable.empty') }}
                    </td>
                  </tr>
                  <tr v-for="p in batch.providers" :key="p.provider">
                    <td class="py-2 pr-3 font-mono font-medium text-gray-900 dark:text-white">{{ p.provider }}</td>
                    <td class="py-2 pr-3 font-mono tabular-nums text-gray-700 dark:text-dark-200">
                      {{ p.jobs_total }} (<span class="text-emerald-600 dark:text-emerald-400">{{ p.jobs_completed }}</span>/<span :class="p.jobs_failed > 0 ? 'text-red-600 dark:text-red-400' : ''">{{ p.jobs_failed }}</span>)
                    </td>
                    <td class="py-2 pr-3 font-mono tabular-nums text-gray-700 dark:text-dark-200">
                      {{ p.items_succeeded }} / {{ p.items_failed }}
                    </td>
                    <td class="py-2 pr-3 font-mono tabular-nums text-gray-600 dark:text-dark-300">
                      {{ formatMs(p.avg_duration_ms) }}
                    </td>
                    <td class="py-2 font-mono text-red-600 dark:text-red-400">
                      {{ p.top_error_code || '--' }}
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </template>
        </div>
      </div>

      <!-- Recent Dispatch Traces & Batch Failures -->
      <div
        class="rounded-2xl border border-gray-200/80 bg-white p-5 shadow-sm dark:border-dark-800 dark:bg-dark-900"
      >
        <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div class="flex items-center gap-2">
            <button
              type="button"
              class="rounded-xl px-3 py-1.5 text-xs font-semibold transition-colors"
              :class="
                activeTab === 'upscale'
                  ? 'bg-primary-50 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
                  : 'text-gray-500 hover:bg-gray-100 dark:text-dark-400 dark:hover:bg-dark-800'
              "
              @click="activeTab = 'upscale'"
            >
              {{ t('admin.dispatchMonitor.tabUpscaleEvents') }} ({{ upscaleEvents.length }})
            </button>
            <button
              type="button"
              class="rounded-xl px-3 py-1.5 text-xs font-semibold transition-colors"
              :class="
                activeTab === 'batch'
                  ? 'bg-primary-50 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
                  : 'text-gray-500 hover:bg-gray-100 dark:text-dark-400 dark:hover:bg-dark-800'
              "
              @click="activeTab = 'batch'"
            >
              {{ t('admin.dispatchMonitor.tabBatchFailures') }} ({{ batchFailures.length }})
            </button>
          </div>

          <div v-if="activeTab === 'upscale'" class="flex flex-wrap items-center gap-1.5">
            <button
              v-for="chip in filterChips"
              :key="chip.id"
              type="button"
              class="rounded-lg px-2.5 py-1 text-xs font-medium transition-colors"
              :class="
                activeFilter === chip.id
                  ? 'bg-gray-900 text-white dark:bg-white dark:text-gray-900'
                  : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-800 dark:text-dark-300 dark:hover:bg-dark-700'
              "
              @click="onFilterChange(chip.id)"
            >
              {{ chip.label }}
            </button>
            <input
              v-model.trim="errorCodeQuery"
              type="text"
              :placeholder="t('admin.dispatchMonitor.errorCodePlaceholder')"
              class="w-36 rounded-lg border border-gray-200 bg-white px-2.5 py-1 text-xs text-gray-700 placeholder:text-gray-400 focus:border-primary-500 focus:outline-none dark:border-dark-700 dark:bg-dark-800 dark:text-dark-200"
              @keyup.enter="fetchEvents()"
            />
          </div>
        </div>

        <!-- Upscale Events Table -->
        <div v-if="activeTab === 'upscale'" class="mt-4 overflow-x-auto">
          <table class="min-w-full divide-y divide-gray-100 text-xs dark:divide-dark-800">
            <thead>
              <tr class="text-left text-gray-500 dark:text-dark-400">
                <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.colTime') }}</th>
                <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.colType') }}</th>
                <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.colSpec') }}</th>
                <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.colTrace') }}</th>
                <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.colLayer') }}</th>
                <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.colLatency') }}</th>
                <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.colStatus') }}</th>
                <th class="pb-2 font-medium">{{ t('admin.dispatchMonitor.colError') }}</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-800">
              <tr v-if="upscaleEvents.length === 0">
                <td colspan="8" class="py-8 text-center text-gray-400 dark:text-dark-500">
                  {{ t('admin.dispatchMonitor.emptyUpscaleEvents') }}
                </td>
              </tr>
              <tr
                v-for="ev in upscaleEvents"
                :key="ev.id"
                class="hover:bg-gray-50/70 dark:hover:bg-dark-800/40"
              >
                <td class="whitespace-nowrap py-2.5 pr-3 font-mono text-gray-500 dark:text-dark-400">
                  {{ formatTime(ev.ts) }}
                </td>
                <td class="whitespace-nowrap py-2.5 pr-3">
                  <span
                    class="rounded-md px-1.5 py-0.5 font-medium"
                    :class="
                      ev.work_class === 'batch'
                        ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300'
                        : 'bg-gray-100 text-gray-700 dark:bg-dark-800 dark:text-dark-300'
                    "
                  >
                    {{ ev.work_class === 'batch' ? t('admin.dispatchMonitor.workBatch') : t('admin.dispatchMonitor.workInteractive') }}
                  </span>
                </td>
                <td class="whitespace-nowrap py-2.5 pr-3 font-mono text-gray-700 dark:text-dark-200">
                  <span v-if="ev.source_width > 0">
                    {{ ev.source_width }}×{{ ev.source_height }} → {{ ev.target_width || '?' }}×{{ ev.target_height || '?' }}
                  </span>
                  <span class="ml-1 text-gray-400">({{ ev.scale }}×)</span>
                </td>
                <td class="py-2.5 pr-3">
                  <div class="flex flex-wrap items-center gap-1">
                    <template v-for="(hop, idx) in ev.route_trace" :key="`${ev.id}-${idx}`">
                      <span v-if="idx > 0" class="text-gray-400">→</span>
                      <span
                        class="rounded px-1.5 py-0.5 font-mono text-[11px]"
                        :class="
                          hop.endsWith(':ok')
                            ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
                            : 'bg-amber-50 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300'
                        "
                      >
                        {{ hop }}
                      </span>
                    </template>
                  </div>
                </td>
                <td class="whitespace-nowrap py-2.5 pr-3 font-mono font-medium text-gray-900 dark:text-white">
                  {{ ev.final_layer }}
                </td>
                <td class="whitespace-nowrap py-2.5 pr-3 font-mono tabular-nums text-gray-600 dark:text-dark-300">
                  {{ formatMs(ev.total_ms) }}
                </td>
                <td class="whitespace-nowrap py-2.5 pr-3">
                  <span
                    class="rounded-full px-2 py-0.5 font-medium"
                    :class="
                      ev.status === 'ok'
                        ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
                        : ev.status === 'client_error'
                          ? 'bg-amber-50 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300'
                          : 'bg-red-50 text-red-700 dark:bg-red-900/30 dark:text-red-300'
                    "
                  >
                    {{ ev.status }}
                  </span>
                </td>
                <td class="whitespace-nowrap py-2.5 font-mono text-red-600 dark:text-red-400">
                  {{ ev.error_code || '--' }}
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <!-- BatchImage Failures Table -->
        <div v-else class="mt-4 overflow-x-auto">
          <table class="min-w-full divide-y divide-gray-100 text-xs dark:divide-dark-800">
            <thead>
              <tr class="text-left text-gray-500 dark:text-dark-400">
                <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.colTime') }}</th>
                <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.batchColId') }}</th>
                <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.providerTable.provider') }}</th>
                <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.batchColModel') }}</th>
                <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.colStatus') }}</th>
                <th class="pb-2 pr-3 font-medium">{{ t('admin.dispatchMonitor.batchColCounts') }}</th>
                <th class="pb-2 font-medium">{{ t('admin.dispatchMonitor.colError') }}</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-800">
              <tr v-if="batchFailures.length === 0">
                <td colspan="7" class="py-8 text-center text-gray-400 dark:text-dark-500">
                  {{ t('admin.dispatchMonitor.emptyBatchFailures') }}
                </td>
              </tr>
              <tr
                v-for="item in batchFailures"
                :key="item.batch_id"
                class="hover:bg-gray-50/70 dark:hover:bg-dark-800/40"
              >
                <td class="whitespace-nowrap py-2.5 pr-3 font-mono text-gray-500 dark:text-dark-400">
                  {{ formatTime(item.updated_at) }}
                </td>
                <td class="whitespace-nowrap py-2.5 pr-3 font-mono text-gray-900 dark:text-white">
                  {{ item.batch_id }}
                </td>
                <td class="whitespace-nowrap py-2.5 pr-3 font-mono text-gray-700 dark:text-dark-200">
                  {{ item.provider }}
                </td>
                <td class="whitespace-nowrap py-2.5 pr-3 font-mono text-gray-700 dark:text-dark-200">
                  {{ item.model }} <span v-if="item.image_size" class="text-gray-400">({{ item.image_size }})</span>
                </td>
                <td class="whitespace-nowrap py-2.5 pr-3">
                  <span class="rounded-full bg-red-50 px-2 py-0.5 font-medium text-red-700 dark:bg-red-900/30 dark:text-red-300">
                    {{ item.status }}
                  </span>
                </td>
                <td class="whitespace-nowrap py-2.5 pr-3 font-mono tabular-nums text-gray-700 dark:text-dark-200">
                  {{ item.success_count }} / {{ item.fail_count }} / {{ item.item_count }}
                </td>
                <td class="whitespace-nowrap py-2.5 font-mono text-red-600 dark:text-red-400">
                  {{ item.error_code || '--' }}
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import dispatchMonitorAPI, {
  type DispatchTimeRange,
  type OpsDispatchBatchFailureItem,
  type OpsDispatchEventsParams,
  type OpsDispatchOverview,
  type UpscaleDispatchEvent,
} from '@/api/admin/dispatchMonitor'

const { t } = useI18n()

const timeRanges: DispatchTimeRange[] = ['15m', '1h', '6h', '24h', '7d']
const selectedRange = ref<DispatchTimeRange>('1h')
const autoRefreshSec = ref<number>(10)
const loading = ref(false)
const errorMessage = ref('')
const overview = ref<OpsDispatchOverview | null>(null)
const upscaleEvents = ref<UpscaleDispatchEvent[]>([])
const batchFailures = ref<OpsDispatchBatchFailureItem[]>([])
const activeTab = ref<'upscale' | 'batch'>('upscale')
const activeFilter = ref<'all' | 'fallback' | 'error' | 'mini' | 'colab' | 'aliyun'>('all')
const errorCodeQuery = ref('')

let refreshTimer: ReturnType<typeof setInterval> | null = null
let activeController: AbortController | null = null

const mini = computed(() => overview.value!.upscale.mini)
const colab = computed(() => overview.value!.upscale.colab)
const aliyun = computed(() => overview.value!.upscale.aliyun)
const stats = computed(() => overview.value!.upscale.stats)
const dispatcher = computed(() => overview.value?.upscale.dispatcher || null)
const batch = computed(() => overview.value!.batch_image)

const dispatcherWarmStateText = computed(() => {
  const d = dispatcher.value
  if (!d) return '--'
  if (d.colab_warm_cached) return t('admin.dispatchMonitor.dispatcherWarmReady')
  if (d.colab_prewarming) return t('admin.dispatchMonitor.dispatcherPrewarming')
  if (d.prewarm_backoff_sec > 0) return t('admin.dispatchMonitor.dispatcherBackoff')
  return t('admin.dispatchMonitor.dispatcherColdStandby')
})

const dispatcherDecisionLabel = computed(() => {
  const action = dispatcher.value?.last_decision?.action
  switch (action) {
    case 'prewarm':
      return t('admin.dispatchMonitor.dispatcherActionPrewarm')
    case 'warm_steal':
      return t('admin.dispatchMonitor.dispatcherActionWarmSteal')
    case 'mini_only':
      return t('admin.dispatchMonitor.dispatcherActionMiniOnly')
    case 'cooldown_skip':
      return t('admin.dispatchMonitor.dispatcherActionCooldownSkip')
    default:
      return t('admin.dispatchMonitor.dispatcherDecisionNone')
  }
})

const lastUpdatedLabel = computed(() => {
  if (!overview.value?.generated_at) return ''
  return formatTime(overview.value.generated_at)
})

const aliyunQuotaPct = computed(() => {
  if (!overview.value) return 0
  const quota = aliyun.value.monthly_free_quota || 100
  return Math.round((aliyun.value.calls_since_boot / quota) * 100)
})

const layerShare = computed(() => {
  if (!overview.value) return { mini: 0, colab: 0, aliyun: 0 }
  const m = stats.value.by_layer.mini || 0
  const c = stats.value.by_layer.colab || 0
  const a = stats.value.by_layer.aliyun || 0
  const total = m + c + a
  if (total === 0) return { mini: 0, colab: 0, aliyun: 0 }
  return {
    mini: Math.round((m / total) * 100),
    colab: Math.round((c / total) * 100),
    aliyun: Math.round((a / total) * 100),
  }
})

const routeRows = computed(() => {
  if (!overview.value) return []
  const r = stats.value.routes || {}
  return [
    { key: 'mini_direct', label: t('admin.dispatchMonitor.routeMiniDirect'), count: r.mini_direct || 0 },
    { key: 'colab_central_steal', label: t('admin.dispatchMonitor.routeColabCentralSteal'), count: r.colab_central_steal || 0 },
    { key: 'colab_batch_overflow', label: t('admin.dispatchMonitor.routeColabOverflow'), count: r.colab_batch_overflow || 0 },
    { key: 'colab_fallback_to_mini', label: t('admin.dispatchMonitor.routeColabFallbackMini'), count: r.colab_fallback_to_mini || 0 },
    { key: 'mini_fallback_to_colab', label: t('admin.dispatchMonitor.routeMiniFallbackColab'), count: r.mini_fallback_to_colab || 0 },
    { key: 'dual_fail_to_aliyun', label: t('admin.dispatchMonitor.routeDualAliyun'), count: r.dual_fail_to_aliyun || 0 },
  ]
})

const filterChips = computed(() => [
  { id: 'all' as const, label: t('admin.dispatchMonitor.filterAll') },
  { id: 'fallback' as const, label: t('admin.dispatchMonitor.filterFallback') },
  { id: 'error' as const, label: t('admin.dispatchMonitor.filterError') },
  { id: 'mini' as const, label: t('admin.dispatchMonitor.filterMini') },
  { id: 'colab' as const, label: t('admin.dispatchMonitor.filterColab') },
  { id: 'aliyun' as const, label: t('admin.dispatchMonitor.filterAliyun') },
])

function buildEventParams(): OpsDispatchEventsParams {
  const params: OpsDispatchEventsParams = { domain: 'all', limit: 100 }
  if (activeFilter.value === 'fallback' || activeFilter.value === 'error') {
    params.status = activeFilter.value
  } else if (activeFilter.value === 'mini' || activeFilter.value === 'colab' || activeFilter.value === 'aliyun') {
    params.layer = activeFilter.value
  }
  if (errorCodeQuery.value) {
    params.error_code = errorCodeQuery.value
  }
  return params
}

async function fetchEvents(signal?: AbortSignal) {
  const res = await dispatchMonitorAPI.getEvents(buildEventParams(), signal)
  upscaleEvents.value = res.upscale_events || []
  batchFailures.value = res.batch_failures || []
}

async function refreshAll() {
  if (activeController) {
    activeController.abort()
  }
  activeController = new AbortController()
  const { signal } = activeController
  loading.value = true
  errorMessage.value = ''
  try {
    const [ov, ev] = await Promise.all([
      dispatchMonitorAPI.getOverview(selectedRange.value, signal),
      dispatchMonitorAPI.getEvents(buildEventParams(), signal),
    ])
    overview.value = ov
    upscaleEvents.value = ev.upscale_events || []
    batchFailures.value = ev.batch_failures || []
  } catch (err: unknown) {
    const aborted =
      (err instanceof Error && err.name === 'CanceledError') ||
      (err instanceof DOMException && err.name === 'AbortError')
    if (!aborted) {
      errorMessage.value = t('admin.dispatchMonitor.loadError')
    }
  } finally {
    loading.value = false
  }
}

function onRangeChange(r: DispatchTimeRange) {
  if (selectedRange.value === r) return
  selectedRange.value = r
  void refreshAll()
}

function onFilterChange(f: typeof activeFilter.value) {
  activeFilter.value = f
  void fetchEvents()
}

function setupTimer() {
  if (refreshTimer) {
    clearInterval(refreshTimer)
    refreshTimer = null
  }
  if (autoRefreshSec.value > 0) {
    refreshTimer = setInterval(() => {
      if (!document.hidden && !loading.value) {
        void refreshAll()
      }
    }, autoRefreshSec.value * 1000)
  }
}

watch(autoRefreshSec, setupTimer)

onMounted(() => {
  void refreshAll()
  setupTimer()
})

onUnmounted(() => {
  if (refreshTimer) clearInterval(refreshTimer)
  if (activeController) activeController.abort()
})

function formatMs(ms?: number): string {
  if (!ms || ms <= 0) return '--'
  if (ms >= 1000) return `${(ms / 1000).toFixed(2)}s`
  return `${Math.round(ms)}ms`
}

function formatSec(sec?: number): string {
  if (!sec || sec <= 0) return '0s'
  const total = Math.round(sec)
  const mins = Math.floor(total / 60)
  const rem = total % 60
  return mins > 0 ? `${mins}m ${rem}s` : `${rem}s`
}

function formatTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleTimeString([], { hour12: false })
}

function depStatusText(status: string): string {
  switch (status) {
    case 'ok':
      return t('admin.dispatchMonitor.statusOk')
    case 'degraded':
      return t('admin.dispatchMonitor.statusDegraded')
    case 'error':
      return t('admin.dispatchMonitor.statusError')
    default:
      return t('admin.dispatchMonitor.statusDisabled')
  }
}

function depBadgeClass(status: string): string {
  switch (status) {
    case 'ok':
      return 'border-emerald-200 bg-emerald-50/70 text-emerald-700 dark:border-emerald-900/50 dark:bg-emerald-900/20 dark:text-emerald-300'
    case 'degraded':
      return 'border-amber-200 bg-amber-50/70 text-amber-700 dark:border-amber-900/50 dark:bg-amber-900/20 dark:text-amber-300'
    case 'error':
      return 'border-red-200 bg-red-50/70 text-red-700 dark:border-red-900/50 dark:bg-red-900/20 dark:text-red-300'
    default:
      return 'border-gray-200 bg-gray-50 text-gray-500 dark:border-dark-700 dark:bg-dark-800 dark:text-dark-400'
  }
}

function depDotClass(status: string): string {
  switch (status) {
    case 'ok':
      return 'bg-emerald-500'
    case 'degraded':
      return 'bg-amber-500'
    case 'error':
      return 'bg-red-500'
    default:
      return 'bg-gray-400'
  }
}

function colabStateLabel(state: string): string {
  switch (state) {
    case 'cold':
      return t('admin.dispatchMonitor.poolStateCold')
    case 'booting':
      return t('admin.dispatchMonitor.poolStateBooting')
    case 'warm':
      return t('admin.dispatchMonitor.poolStateWarm')
    case 'draining':
      return t('admin.dispatchMonitor.poolStateDraining')
    case 'cooldown':
      return t('admin.dispatchMonitor.poolStateCooldown')
    case 'disabled':
      return t('admin.dispatchMonitor.poolStateDisabled')
    default:
      return state || t('admin.dispatchMonitor.unreachable')
  }
}

function colabStateBadgeClass(state: string): string {
  switch (state) {
    case 'warm':
      return 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
    case 'cold':
      return 'bg-sky-50 text-sky-700 dark:bg-sky-900/30 dark:text-sky-300'
    case 'booting':
    case 'draining':
      return 'bg-amber-50 text-amber-700 dark:bg-amber-900/30 dark:text-amber-300'
    case 'disabled':
      return 'bg-gray-100 text-gray-500 dark:bg-dark-800 dark:text-dark-400'
    default:
      return 'bg-red-50 text-red-700 dark:bg-red-900/30 dark:text-red-300'
  }
}

function colabStateDotClass(state: string): string {
  switch (state) {
    case 'warm':
      return 'bg-emerald-500'
    case 'cold':
      return 'bg-sky-500'
    case 'booting':
    case 'draining':
      return 'bg-amber-500'
    case 'disabled':
      return 'bg-gray-400'
    default:
      return 'bg-red-500'
  }
}
</script>
