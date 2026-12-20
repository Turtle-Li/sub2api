<template>
  <AppLayout>
    <div class="space-y-6 pb-8">
      <!-- Editorial Header & Live Metrics Strip -->
      <header class="flex flex-col justify-between gap-5 border-b border-gray-200/80 pb-6 dark:border-white/[0.08] lg:flex-row lg:items-end">
        <div class="space-y-2">
          <div class="inline-flex items-center gap-2 rounded-full border border-sky-500/20 bg-sky-500/10 px-3 py-1 text-xs font-medium text-sky-600 dark:text-sky-300">
            <Icon name="globe" size="xs" />
            <span>{{ t('availableChannels.columns.platform') }}</span>
          </div>
          <h1 class="text-2xl font-semibold tracking-tight text-gray-900 dark:text-white sm:text-3xl">
            {{ t('availableChannels.title') }}
          </h1>
          <p class="max-w-2xl text-sm text-gray-500 dark:text-slate-400">
            {{ t('availableChannels.description') }}
          </p>
        </div>

        <div class="flex flex-wrap items-center gap-6 border-t border-gray-200/70 pt-4 dark:border-white/[0.08] lg:border-t-0 lg:pt-0">
          <div>
            <p class="text-[11px] font-medium uppercase tracking-wider text-gray-400 dark:text-slate-500">{{ t('availableChannels.columns.name') }}</p>
            <p class="mt-0.5 text-2xl font-semibold tabular-nums text-gray-900 dark:text-white">{{ channels.length }}</p>
          </div>
          <div class="h-8 w-px bg-gray-200 dark:bg-white/[0.08]"></div>
          <div>
            <p class="text-[11px] font-medium uppercase tracking-wider text-gray-400 dark:text-slate-500">{{ t('availableChannels.columns.groups') }}</p>
            <p class="mt-0.5 text-2xl font-semibold tabular-nums text-gray-900 dark:text-white">{{ totalGroupCount }}</p>
          </div>
          <div class="h-8 w-px bg-gray-200 dark:bg-white/[0.08]"></div>
          <div>
            <p class="text-[11px] font-medium uppercase tracking-wider text-gray-400 dark:text-slate-500">{{ t('availableChannels.columns.supportedModels') }}</p>
            <p class="mt-0.5 text-2xl font-semibold tabular-nums text-gray-900 dark:text-white">{{ totalModelCount }}</p>
          </div>
        </div>
      </header>

      <TablePageLayout>
        <template #filters>
          <div class="flex flex-col justify-between gap-3 lg:flex-row lg:items-center">
            <div class="flex flex-1 flex-wrap items-center gap-2.5">
              <div class="relative w-full sm:w-80">
                <Icon
                  name="search"
                  size="md"
                  class="absolute left-3.5 top-1/2 -translate-y-1/2 text-gray-400 dark:text-slate-500"
                />
                <input
                  v-model="searchQuery"
                  type="text"
                  :placeholder="t('availableChannels.searchPlaceholder')"
                  class="input !rounded-xl pl-10"
                />
              </div>

              <!-- Platform Quick Filter Pills -->
              <div v-if="availablePlatforms.length > 1" class="flex flex-wrap items-center gap-1.5">
                <button
                  type="button"
                  class="rounded-full px-3 py-1.5 text-xs font-medium transition-colors"
                  :class="selectedPlatform === ''
                    ? 'bg-gray-900 text-white dark:bg-white dark:text-[#07080c]'
                    : 'border border-gray-200 bg-white text-gray-600 hover:bg-gray-50 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-slate-300 dark:hover:bg-white/[0.07]'"
                  @click="selectedPlatform = ''"
                >
                  {{ t('common.all') }}
                </button>
                <button
                  v-for="plat in availablePlatforms"
                  :key="plat"
                  type="button"
                  class="rounded-full px-3 py-1.5 text-xs font-medium uppercase transition-colors"
                  :class="selectedPlatform === plat
                    ? 'bg-gray-900 text-white dark:bg-white dark:text-[#07080c]'
                    : 'border border-gray-200 bg-white text-gray-600 hover:bg-gray-50 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-slate-300 dark:hover:bg-white/[0.07]'"
                  @click="selectedPlatform = selectedPlatform === plat ? '' : plat"
                >
                  {{ plat }}
                </button>
              </div>
            </div>

            <div class="flex w-full flex-shrink-0 flex-wrap items-center justify-end gap-2 lg:w-auto">
              <button
                @click="loadChannels()"
                :disabled="loading"
                class="btn btn-secondary !rounded-xl"
                :title="t('common.refresh', 'Refresh')"
              >
                <Icon name="refresh" size="md" :class="loading ? 'animate-spin' : ''" />
              </button>
            </div>
          </div>
        </template>

        <template #table>
          <AvailableChannelsTable
            :columns="columnLabels"
            :rows="filteredChannels"
            :loading="loading"
            :user-group-rates="userGroupRates"
            pricing-key-prefix="availableChannels.pricing"
            :no-pricing-label="t('availableChannels.noPricing')"
            :no-models-label="t('availableChannels.noModels')"
            :empty-label="t('availableChannels.empty')"
          />
        </template>
      </TablePageLayout>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import AvailableChannelsTable from '@/components/channels/AvailableChannelsTable.vue'
import userChannelsAPI, { type UserAvailableChannel } from '@/api/channels'
import userGroupsAPI from '@/api/groups'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'
import { useLocaleChange } from '@/composables/useLocaleChange'

const { t } = useI18n()
const appStore = useAppStore()

const channels = ref<UserAvailableChannel[]>([])
const userGroupRates = ref<Record<number, number>>({})
const loading = ref(false)
const searchQuery = ref('')
const selectedPlatform = ref('')

const availablePlatforms = computed(() => {
  const set = new Set<string>()
  for (const ch of channels.value) {
    for (const p of ch.platforms) {
      if (p.platform) set.add(p.platform)
    }
  }
  return Array.from(set)
})

const totalGroupCount = computed(() => {
  const ids = new Set<number>()
  for (const ch of channels.value) {
    for (const p of ch.platforms) {
      for (const g of p.groups) ids.add(g.id)
    }
  }
  return ids.size
})

const totalModelCount = computed(() => {
  const names = new Set<string>()
  for (const ch of channels.value) {
    for (const p of ch.platforms) {
      for (const m of p.supported_models) names.add(m.name)
    }
  }
  return names.size
})

const columnLabels = computed(() => ({
  name: t('availableChannels.columns.name'),
  description: t('availableChannels.columns.description'),
  platform: t('availableChannels.columns.platform'),
  groups: t('availableChannels.columns.groups'),
  supportedModels: t('availableChannels.columns.supportedModels'),
}))

/**
 * 搜索与平台过滤：
 * - 先按选中的平台过滤 sections
 * - 命中渠道名/描述 → 整个渠道（平台过滤后的 sections）都保留
 * - 否则按 platform/group/model 维度在 sections 里过滤，保留有匹配的 section
 * - 所有 sections 都不匹配时，渠道本身被过滤掉
 */
const filteredChannels = computed(() => {
  const q = searchQuery.value.trim().toLowerCase()
  const plat = selectedPlatform.value
  return channels.value
    .map((ch) => {
      const basePlatforms = plat ? ch.platforms.filter((p) => p.platform === plat) : ch.platforms
      if (basePlatforms.length === 0) return null
      if (!q) return { ...ch, platforms: basePlatforms }
      const nameHit = ch.name.toLowerCase().includes(q)
      const descHit = (ch.description || '').toLowerCase().includes(q)
      if (nameHit || descHit) return { ...ch, platforms: basePlatforms }
      const matchingSections = basePlatforms.filter(
        (p) =>
          p.platform.toLowerCase().includes(q) ||
          p.groups.some((g) => g.name.toLowerCase().includes(q)) ||
          p.supported_models.some((m) => m.name.toLowerCase().includes(q)),
      )
      if (matchingSections.length === 0) return null
      return { ...ch, platforms: matchingSections }
    })
    .filter((ch): ch is UserAvailableChannel => ch !== null)
})

async function loadChannels(silent: unknown = false) {
  const isSilent = silent === true
  if (!isSilent) loading.value = true
  try {
    // 渠道列表和用户专属倍率并发拉取。专属倍率失败不阻塞渠道展示——
    // 失败时只是无法渲染专属倍率角标，降级为仅显示默认倍率。
    const [list, rates] = await Promise.all([
      userChannelsAPI.getAvailable(),
      userGroupsAPI.getUserGroupRates().catch((err: unknown) => {
        console.error('Failed to load user group rates:', err)
        return {} as Record<number, number>
      }),
    ])
    channels.value = list
    userGroupRates.value = rates
  } catch (err: unknown) {
    if (!isSilent) {
      appStore.showError(extractApiErrorMessage(err, t('common.error')))
    }
  } finally {
    if (!isSilent) loading.value = false
  }
}

onMounted(() => {
  void loadChannels()
})

useLocaleChange(() => {
  void loadChannels(true)
})
</script>
