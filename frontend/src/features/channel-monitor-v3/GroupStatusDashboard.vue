<template>
  <section class="space-y-6" data-testid="model-status-dashboard">
    <!-- Page Header -->
    <header class="flex flex-wrap items-end justify-between gap-4">
      <div>
        <h1 class="text-2xl font-bold tracking-tight text-gray-950 dark:text-white sm:text-3xl">
          {{ t('channelMonitorV3.cards.title') }}
        </h1>
        <p class="mt-1.5 text-sm text-gray-500 dark:text-zinc-400">
          {{ t('channelMonitorV3.cards.description') }}
        </p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <span
          class="rounded-full border border-gray-200/90 bg-white px-3 py-1.5 font-mono text-xs tabular-nums text-gray-500 dark:border-white/10 dark:bg-white/[0.04] dark:text-zinc-400"
          aria-live="off"
        >
          {{ t('channelMonitorV3.cards.refreshIn', { seconds: remaining }) }}
        </span>
        <button
          v-if="auth.isAdmin"
          type="button"
          class="inline-flex items-center gap-1.5 rounded-full border border-gray-200/90 bg-white px-3.5 py-1.5 text-xs font-medium text-gray-700 transition-colors hover:border-gray-300 hover:text-gray-950 dark:border-white/12 dark:bg-white/[0.05] dark:text-zinc-200 dark:hover:border-white/25 dark:hover:text-white"
          :aria-expanded="manageOpen"
          aria-controls="model-status-controls"
          data-testid="status-manage"
          @click="manageOpen = !manageOpen"
        >
          <Icon name="edit" size="xs" />
          {{ t('channelMonitorV3.cards.manage') }}
        </button>
        <button
          type="button"
          class="inline-flex items-center gap-1.5 rounded-full border border-gray-200/90 bg-white px-3.5 py-1.5 text-xs font-medium text-gray-700 transition-colors hover:border-gray-300 hover:text-gray-950 disabled:opacity-50 dark:border-white/12 dark:bg-white/[0.05] dark:text-zinc-200 dark:hover:border-white/25 dark:hover:text-white"
          :disabled="loading"
          @click="load"
        >
          <Icon name="refresh" size="xs" :class="loading ? 'animate-spin' : ''" />
          {{ t('common.refresh') }}
        </button>
      </div>
    </header>

    <!-- Admin Inline Group Controls -->
    <GroupStatusControls
      v-if="auth.isAdmin && manageOpen"
      id="model-status-controls"
      @saved="load"
      @close="manageOpen = false"
    />

    <!-- Error Banner -->
    <p
      v-if="error"
      class="rounded-2xl border border-red-200 bg-red-50/80 px-4 py-3 text-sm text-red-700 dark:border-red-500/25 dark:bg-red-500/10 dark:text-red-200"
      role="alert"
    >
      {{ t('channelMonitorV3.cards.loadFailed') }}
    </p>

    <!-- Loading Skeleton -->
    <div
      v-if="loading && !data"
      class="space-y-4"
      aria-busy="true"
    >
      <div class="h-16 animate-pulse rounded-2xl border border-gray-200/70 bg-gray-100/70 dark:border-white/[0.06] dark:bg-white/[0.03]"></div>
      <div class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
        <div
          v-for="n in 6"
          :key="n"
          class="h-64 animate-pulse rounded-2xl border border-gray-200/70 bg-gray-100/70 dark:border-white/[0.06] dark:bg-white/[0.03]"
        ></div>
      </div>
    </div>

    <!-- Empty State -->
    <div
      v-else-if="allGroups.length === 0"
      class="rounded-2xl border border-dashed border-gray-300/90 px-6 py-16 text-center text-sm text-gray-500 dark:border-white/15 dark:text-zinc-400"
    >
      {{ t('channelMonitorV3.cards.empty') }}
    </div>

    <template v-else>
      <!-- System Health Summary Banner -->
      <div
        class="flex flex-wrap items-center justify-between gap-4 rounded-2xl border px-5 py-4 backdrop-blur-md"
        :class="summaryBannerClass"
        data-testid="status-summary-banner"
      >
        <div class="flex items-center gap-3">
          <span class="relative flex h-3 w-3 shrink-0">
            <span
              class="absolute inline-flex h-full w-full animate-ping rounded-full opacity-55"
              :class="summaryDotClass"
            ></span>
            <span class="relative inline-flex h-3 w-3 rounded-full" :class="summaryDotClass"></span>
          </span>
          <p class="text-sm font-semibold text-gray-950 dark:text-white">
            {{ summaryHeadline }}
          </p>
        </div>

        <div class="flex flex-wrap items-center gap-2 font-mono text-xs tabular-nums">
          <span class="inline-flex items-center gap-1.5 rounded-full border border-emerald-500/25 bg-emerald-500/10 px-2.5 py-1 text-emerald-700 dark:text-emerald-300">
            <span class="h-1.5 w-1.5 rounded-full bg-emerald-500 dark:bg-emerald-400"></span>
            {{ t('channelMonitorV3.cards.summaryHealthyCount', { count: summaryCounts.healthy }) }}
          </span>
          <span
            v-if="summaryCounts.issues > 0"
            class="inline-flex items-center gap-1.5 rounded-full border border-amber-500/30 bg-amber-500/12 px-2.5 py-1 text-amber-800 dark:text-amber-300"
          >
            <span class="h-1.5 w-1.5 rounded-full bg-amber-500"></span>
            {{ t('channelMonitorV3.cards.summaryIssueCount', { count: summaryCounts.issues }) }}
          </span>
          <span class="rounded-full border border-gray-200/80 bg-white/80 px-2.5 py-1 text-gray-600 dark:border-white/10 dark:bg-white/[0.05] dark:text-zinc-300">
            {{ t('channelMonitorV3.cards.summaryTotalCount', { count: allGroups.length }) }}
          </span>
        </div>
      </div>

      <!-- Unified Restrained Filter Toolbar (same language as Model Catalog) -->
      <div class="flex flex-wrap items-center justify-between gap-3">
        <!-- Vendor Pills -->
        <div class="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            data-testid="status-vendor-all"
            class="inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-all"
            :class="
              selectedVendor === 'all'
                ? 'border-gray-900 bg-gray-900 text-white dark:border-white/85 dark:bg-white dark:text-zinc-950'
                : 'border-gray-200/90 bg-white text-gray-600 hover:border-gray-300 hover:text-gray-950 dark:border-white/[0.09] dark:bg-white/[0.03] dark:text-zinc-300 dark:hover:border-white/20 dark:hover:text-white'
            "
            @click="selectedVendor = 'all'"
          >
            {{ t('channelMonitorV3.cards.allVendors') }}
          </button>
          <button
            v-for="v in vendorOptions"
            :key="v.id"
            type="button"
            :data-testid="`status-vendor-${v.id}`"
            class="inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-all"
            :class="
              selectedVendor === v.id
                ? 'border-gray-900 bg-gray-900 text-white dark:border-white/85 dark:bg-white dark:text-zinc-950'
                : 'border-gray-200/90 bg-white text-gray-600 hover:border-gray-300 hover:text-gray-950 dark:border-white/[0.09] dark:bg-white/[0.03] dark:text-zinc-300 dark:hover:border-white/20 dark:hover:text-white'
            "
            @click="selectedVendor = v.id"
          >
            <span class="h-1.5 w-1.5 shrink-0 rounded-full" :style="{ backgroundColor: v.dotColor }"></span>
            <span>{{ v.label }}</span>
            <span class="font-mono text-[10.5px] opacity-65 tabular-nums">{{ v.count }}</span>
          </button>
        </div>

        <!-- Right: Health Focus Switch + Search -->
        <div class="flex flex-wrap items-center gap-2">
          <div class="inline-flex items-center rounded-lg border border-gray-200/80 bg-white p-0.5 text-xs dark:border-white/[0.09] dark:bg-white/[0.03]">
            <button
              type="button"
              data-testid="status-filter-all"
              class="rounded-md px-2.5 py-1 font-medium transition-colors"
              :class="
                healthFilter === 'all'
                  ? 'bg-gray-900 text-white dark:bg-white/15 dark:text-white'
                  : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-zinc-200'
              "
              @click="healthFilter = 'all'"
            >
              {{ t('channelMonitorV3.cards.filterAll') }}
            </button>
            <button
              type="button"
              data-testid="status-filter-healthy"
              class="rounded-md px-2.5 py-1 font-medium transition-colors"
              :class="
                healthFilter === 'healthy'
                  ? 'bg-gray-900 text-white dark:bg-white/15 dark:text-white'
                  : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-zinc-200'
              "
              @click="healthFilter = 'healthy'"
            >
              {{ t('channelMonitorV3.cards.filterHealthy') }}
            </button>
            <button
              type="button"
              data-testid="status-filter-issues"
              class="inline-flex items-center gap-1.5 rounded-md px-2.5 py-1 font-medium transition-colors"
              :class="
                healthFilter === 'issues'
                  ? 'bg-gray-900 text-white dark:bg-white/15 dark:text-white'
                  : 'text-gray-500 hover:text-gray-900 dark:text-zinc-400 dark:hover:text-zinc-200'
              "
              @click="healthFilter = 'issues'"
            >
              <span>{{ t('channelMonitorV3.cards.filterIssues') }}</span>
              <span
                v-if="summaryCounts.issues > 0"
                class="rounded-full bg-amber-500/20 px-1.5 font-mono text-[10px] font-semibold text-amber-700 dark:text-amber-300"
              >
                {{ summaryCounts.issues }}
              </span>
            </button>
          </div>

          <div class="relative w-48 sm:w-56">
            <Icon
              name="search"
              size="xs"
              class="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-gray-400 dark:text-zinc-500"
            />
            <input
              v-model="searchQuery"
              type="text"
              data-testid="status-search-input"
              :placeholder="t('channelMonitorV3.cards.search')"
              class="w-full rounded-lg border border-gray-200/90 bg-white py-1.5 pl-8 pr-7 text-xs text-gray-900 placeholder:text-gray-400 transition-colors focus:border-gray-400 focus:outline-none dark:border-white/[0.09] dark:bg-white/[0.03] dark:text-white dark:placeholder:text-zinc-500 dark:focus:border-white/25"
            />
            <button
              v-if="searchQuery"
              type="button"
              class="absolute right-2 top-1/2 -translate-y-1/2 text-gray-400 hover:text-gray-700 dark:text-zinc-500 dark:hover:text-zinc-200"
              @click="searchQuery = ''"
            >
              <Icon name="x" size="xs" class="h-3 w-3" />
            </button>
          </div>
        </div>
      </div>

      <!-- Uniform 3-Column Card Grid -->
      <div
        v-if="filteredGroups.length > 0"
        class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3"
        data-testid="status-card-grid"
      >
        <GroupStatusCard
          v-for="group in filteredGroups"
          :key="group.id"
          :group="group"
        />
      </div>

      <!-- Filter Empty State -->
      <div
        v-else
        class="flex flex-col items-center justify-center gap-3 rounded-2xl border border-dashed border-gray-300/90 px-6 py-14 text-center dark:border-white/15"
      >
        <p class="text-sm text-gray-500 dark:text-zinc-400">
          {{ t('channelMonitorV3.cards.noMatch') }}
        </p>
        <button
          type="button"
          class="rounded-full border border-gray-300 bg-white px-4 py-1.5 text-xs font-medium text-gray-700 hover:bg-gray-50 dark:border-white/15 dark:bg-white/[0.05] dark:text-zinc-200 dark:hover:bg-white/[0.1]"
          @click="resetFilters"
        >
          {{ t('channelMonitorV3.cards.resetFilters') }}
        </button>
      </div>
    </template>

    <!-- Collapsible Scoring & Legend Footnote -->
    <details class="rounded-xl border border-gray-200/70 bg-white/70 px-4 py-3 text-xs leading-6 text-gray-500 dark:border-white/[0.06] dark:bg-white/[0.02] dark:text-zinc-400">
      <summary class="w-fit cursor-pointer font-medium text-gray-700 focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500 dark:text-zinc-300">
        {{ t('channelMonitorV3.cards.rules') }}
      </summary>
      <p class="mt-2 max-w-4xl">
        {{ t('channelMonitorV3.cards.rulesDetail') }}
      </p>
    </details>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { getModelStatus, type ModelStatusGroup, type ModelStatusResponse } from '@/api/modelStatus'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { useLocaleChange } from '@/composables/useLocaleChange'
import { getVendorMeta, vendorLabel } from '@/features/model-catalog/vendors'
import { quotaNotice } from './statusPresentation'
import GroupStatusCard from './GroupStatusCard.vue'
import GroupStatusControls from './GroupStatusControls.vue'

const { t, locale } = useI18n()
const auth = useAuthStore()
const app = useAppStore()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))

const data = ref<ModelStatusResponse | null>(null)
const loading = ref(false)
const error = ref(false)
const manageOpen = ref(false)
const remaining = ref(60)
const selectedVendor = ref<string>('all')
const healthFilter = ref<'all' | 'healthy' | 'issues'>('all')
const searchQuery = ref('')

const controller = new AbortController()
let timer: ReturnType<typeof setInterval> | undefined

const VENDOR_ORDER = ['openai', 'anthropic', 'google', 'deepseek', 'qwen', 'moonshot', 'minimax', 'zhipu', 'xai', 'bytedance', 'kling', 'suno', 'muse']

function resolveStatusVendor(group: ModelStatusGroup): string {
  const p = (group.platform || '').toLowerCase().trim()
  const name = (group.name || '').toLowerCase()
  switch (p) {
    case 'openai':
      return 'openai'
    case 'anthropic':
      return 'anthropic'
    case 'gemini':
      return 'google'
    case 'deepseek':
      return 'deepseek'
    case 'kimi':
      return 'moonshot'
    case 'minimax':
      return 'minimax'
    case 'zhipu':
      return 'zhipu'
    case 'grok':
      return 'xai'
    case 'qwen':
      return 'qwen'
  }
  if (name.includes('claude') || name.includes('anthropic')) return 'anthropic'
  if (name.includes('gpt') || name.includes('codex') || name.includes('openai')) return 'openai'
  if (name.includes('gemini') || name.includes('banana') || name.includes('google')) return 'google'
  if (name.includes('deepseek')) return 'deepseek'
  if (name.includes('qwen') || name.includes('千问') || name.includes('万相')) return 'qwen'
  if (name.includes('kimi') || name.includes('moonshot')) return 'moonshot'
  if (name.includes('minimax') || name.includes('海螺')) return 'minimax'
  if (name.includes('glm') || name.includes('智谱')) return 'zhipu'
  if (name.includes('grok')) return 'xai'
  if (name.includes('seedance') || name.includes('seedream') || name.includes('即梦')) return 'bytedance'
  if (name.includes('kling') || name.includes('可灵')) return 'kling'
  if (name.includes('suno') || name.includes('bgm')) return 'suno'
  if (name.includes('muse')) return 'muse'
  return 'other'
}

function groupHealthBucket(group: ModelStatusGroup): 'down' | 'degraded' | 'healthy' | 'unknown' {
  const s = group.availability
  if (!s) return 'unknown'
  const q = quotaNotice(s, Date.now())
  if (q?.state === 'exhausted') return 'down'
  if (s.status === 'down') return 'down'
  if (q?.state === 'limited' || s.status === 'degraded' || s.status === 'errors_observed') return 'degraded'
  if (s.status === 'operational' || s.status === 'observed' || s.status === 'collecting') {
    return 'healthy'
  }
  return 'unknown'
}

const allGroups = computed(() => data.value?.groups ?? [])

const summaryCounts = computed(() => {
  let healthy = 0
  let degraded = 0
  let down = 0
  for (const g of allGroups.value) {
    const bucket = groupHealthBucket(g)
    if (bucket === 'healthy') healthy++
    else if (bucket === 'degraded') degraded++
    else if (bucket === 'down') down++
  }
  return { healthy, degraded, down, issues: degraded + down }
})

const overallLevel = computed<'operational' | 'degraded' | 'down' | 'unknown'>(() => {
  if (allGroups.value.length === 0) return 'unknown'
  if (summaryCounts.value.down > 0) return 'down'
  if (summaryCounts.value.degraded > 0) return 'degraded'
  if (summaryCounts.value.healthy > 0) return 'operational'
  return 'unknown'
})

const summaryHeadline = computed(() => {
  switch (overallLevel.value) {
    case 'down':
      return t('channelMonitorV3.cards.summaryDown')
    case 'degraded':
      return t('channelMonitorV3.cards.summaryDegraded')
    case 'operational':
      return t('channelMonitorV3.cards.summaryOperational')
    default:
      return t('channelMonitorV3.cards.summaryUnknown')
  }
})

const summaryBannerClass = computed(() => {
  switch (overallLevel.value) {
    case 'down':
      return 'border-red-500/25 bg-gradient-to-r from-red-500/[0.08] via-red-500/[0.03] to-transparent dark:border-red-400/25 dark:from-red-500/[0.12]'
    case 'degraded':
      return 'border-amber-500/25 bg-gradient-to-r from-amber-500/[0.08] via-amber-500/[0.03] to-transparent dark:border-amber-400/25 dark:from-amber-500/[0.12]'
    case 'operational':
      return 'border-emerald-500/25 bg-gradient-to-r from-emerald-500/[0.08] via-emerald-500/[0.03] to-transparent dark:border-emerald-400/20 dark:from-emerald-500/[0.10]'
    default:
      return 'border-gray-200/80 bg-white/90 dark:border-white/[0.08] dark:bg-white/[0.03]'
  }
})

const summaryDotClass = computed(() => {
  switch (overallLevel.value) {
    case 'down':
      return 'bg-red-500 dark:bg-red-400'
    case 'degraded':
      return 'bg-amber-500 dark:bg-amber-400'
    case 'operational':
      return 'bg-emerald-500 dark:bg-emerald-400'
    default:
      return 'bg-gray-400 dark:bg-zinc-500'
  }
})

const vendorOptions = computed(() => {
  const counts = new Map<string, number>()
  for (const g of allGroups.value) {
    const v = resolveStatusVendor(g)
    counts.set(v, (counts.get(v) ?? 0) + 1)
  }
  return [...counts.entries()]
    .sort(([a], [b]) => {
      const ia = VENDOR_ORDER.includes(a) ? VENDOR_ORDER.indexOf(a) : VENDOR_ORDER.length
      const ib = VENDOR_ORDER.includes(b) ? VENDOR_ORDER.indexOf(b) : VENDOR_ORDER.length
      return ia - ib || a.localeCompare(b)
    })
    .map(([id, count]) => ({
      id,
      label: vendorLabel(id, isEn.value),
      dotColor: getVendorMeta(id).dotColor,
      count,
    }))
})

const filteredGroups = computed(() => {
  const q = searchQuery.value.trim().toLowerCase()
  const list = allGroups.value.filter((g) => {
    const v = resolveStatusVendor(g)
    if (selectedVendor.value !== 'all' && v !== selectedVendor.value) return false
    const bucket = groupHealthBucket(g)
    if (healthFilter.value === 'healthy' && bucket !== 'healthy') return false
    if (healthFilter.value === 'issues' && bucket !== 'down' && bucket !== 'degraded') return false
    if (q) {
      const vLabel = vendorLabel(v, isEn.value).toLowerCase()
      if (!g.name.toLowerCase().includes(q) && !vLabel.includes(q)) return false
    }
    return true
  })

  // Surface disrupted/degraded channels first, then group cleanly by vendor order.
  const severity = (g: ModelStatusGroup) => {
    const b = groupHealthBucket(g)
    if (b === 'down') return 0
    if (b === 'degraded') return 1
    if (b === 'healthy') return 2
    return 3
  }
  return [...list].sort((a, b) => {
    const sa = severity(a)
    const sb = severity(b)
    if (sa !== sb) return sa - sb
    const va = resolveStatusVendor(a)
    const vb = resolveStatusVendor(b)
    const ia = VENDOR_ORDER.includes(va) ? VENDOR_ORDER.indexOf(va) : VENDOR_ORDER.length
    const ib = VENDOR_ORDER.includes(vb) ? VENDOR_ORDER.indexOf(vb) : VENDOR_ORDER.length
    if (ia !== ib) return ia - ib
    return a.name.localeCompare(b.name)
  })
})

function resetFilters() {
  selectedVendor.value = 'all'
  healthFilter.value = 'all'
  searchQuery.value = ''
}

let inFlight = false
async function load(silent: unknown = false) {
  const isSilent = silent === true
  if (inFlight || document.hidden) return
  inFlight = true
  if (!isSilent) loading.value = true
  try {
    const next = await getModelStatus(controller.signal)
    if (controller.signal.aborted) return
    data.value = next
    error.value = false
  } catch {
    if (controller.signal.aborted) return
    if (!isSilent || !data.value) {
      error.value = true
    }
    if (data.value && !isSilent) {
      data.value = {
        ...data.value,
        groups: data.value.groups.map((group) => ({ ...group, availability: null })),
      }
    }
  } finally {
    inFlight = false
    if (!controller.signal.aborted) {
      loading.value = false
      remaining.value = 60
    }
  }
}

useLocaleChange(() => {
  void load(true)
})

function visible() {
  if (!document.hidden) void load()
}

onMounted(() => {
  void app.fetchPublicSettings()
  void load()
  timer = setInterval(() => {
    if (document.hidden || loading.value) return
    remaining.value--
    if (remaining.value <= 0) void load()
  }, 1000)
  document.addEventListener('visibilitychange', visible)
})

onBeforeUnmount(() => {
  controller.abort()
  clearInterval(timer)
  document.removeEventListener('visibilitychange', visible)
})
</script>
