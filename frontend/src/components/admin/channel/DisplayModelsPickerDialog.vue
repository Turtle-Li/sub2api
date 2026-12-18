<template>
  <BaseDialog
    :show="show"
    :title="t('admin.channels.form.accountDisplayPickerTitle', { platform: platformLabel })"
    width="wide"
    :z-index="70"
    @close="emit('close')"
  >
    <div class="space-y-3.5" data-testid="display-models-picker">
      <!-- Friendly guidance -->
      <p class="rounded-lg border border-blue-200/70 bg-blue-50/70 px-3 py-2 text-xs leading-5 text-blue-900 dark:border-blue-500/25 dark:bg-blue-500/10 dark:text-blue-200">
        {{ t('admin.channels.form.accountDisplayPickerHint') }}
      </p>

      <!-- Group switcher (only shown when multiple groups exist) -->
      <div v-if="groups.length > 1" class="flex flex-wrap gap-1.5" role="tablist">
        <button
          v-for="group in groups"
          :key="group.id"
          type="button"
          role="tab"
          :aria-selected="activeGroupId === group.id"
          class="inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors"
          :class="
            activeGroupId === group.id
              ? 'border-primary-500 bg-primary-50 text-primary-700 dark:border-primary-400 dark:bg-primary-900/30 dark:text-primary-200'
              : 'border-gray-200 bg-white text-gray-600 hover:border-gray-300 hover:text-gray-900 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-300 dark:hover:border-dark-500'
          "
          @click="activeGroupId = group.id"
        >
          <span>{{ group.name }}</span>
          <span class="rounded bg-black/5 px-1.5 py-0.2 font-mono text-[10.5px] dark:bg-white/10">
            {{ selectedCountFor(group.id) }}
          </span>
        </button>
      </div>

      <!-- Active Group Header & Search -->
      <div v-if="activeGroup" class="space-y-2.5">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="text-xs font-medium text-gray-700 dark:text-gray-200">
            {{ activeGroup.name }}
            <span class="ml-1.5 font-normal text-gray-400 dark:text-gray-500">
              {{ t('admin.channels.form.accountDisplayPickerSelectedCount', { selected: activeSelectedSet.size, total: activeItems.length }) }}
            </span>
          </div>
          <div class="flex flex-wrap items-center gap-1.5">
            <button
              v-if="activePreviousCount > 0"
              type="button"
              data-testid="picker-select-current"
              class="rounded-md border border-gray-200 bg-white px-2 py-1 text-[11px] font-medium text-gray-700 transition-colors hover:border-primary-400 hover:text-primary-600 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-200 dark:hover:border-primary-500 dark:hover:text-primary-300"
              @click="selectCurrentlyShown"
            >
              {{ t('admin.channels.form.accountDisplayPickerSelectCurrent') }}
            </button>
            <button
              type="button"
              data-testid="picker-select-visible"
              class="rounded-md border border-gray-200 bg-white px-2 py-1 text-[11px] font-medium text-gray-700 transition-colors hover:border-gray-300 hover:text-gray-900 disabled:opacity-40 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-200 dark:hover:border-dark-500"
              :disabled="!filteredItems.length"
              @click="selectAllVisible"
            >
              {{ t('admin.channels.form.accountDisplayPickerSelectVisible') }}
            </button>
            <button
              type="button"
              data-testid="picker-clear"
              class="rounded-md border border-gray-200 bg-white px-2 py-1 text-[11px] font-medium text-gray-500 transition-colors hover:border-gray-300 hover:text-gray-800 disabled:opacity-40 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-400 dark:hover:border-dark-500 dark:hover:text-gray-200"
              :disabled="activeSelectedSet.size === 0"
              @click="clearActiveGroup"
            >
              {{ t('admin.channels.form.accountDisplayPickerClear') }}
            </button>
          </div>
        </div>

        <!-- Search input + Filter pills -->
        <div class="flex flex-col gap-2 sm:flex-row sm:items-center">
          <div class="relative flex-1">
            <input
              v-model="searchQuery"
              type="text"
              data-testid="picker-search"
              :placeholder="t('admin.channels.form.accountDisplayPickerSearch')"
              class="input w-full py-1.5 pl-3 pr-7 text-xs"
            />
            <button
              v-if="searchQuery"
              type="button"
              class="absolute right-2 top-1/2 -translate-y-1/2 text-xs text-gray-400 hover:text-gray-600 dark:hover:text-gray-200"
              aria-label="Clear search"
              @click="searchQuery = ''"
            >
              ×
            </button>
          </div>
          <div class="flex flex-wrap items-center gap-1">
            <button
              v-for="tab in filterTabs"
              :key="tab.key"
              type="button"
              class="rounded-md px-2 py-1 text-[11px] font-medium transition-colors"
              :class="
                filterMode === tab.key
                  ? 'bg-gray-900 text-white dark:bg-white dark:text-gray-900'
                  : 'bg-gray-100 text-gray-600 hover:bg-gray-200 dark:bg-dark-700 dark:text-gray-300 dark:hover:bg-dark-600'
              "
              @click="filterMode = tab.key"
            >
              {{ tab.label }}
            </button>
          </div>
        </div>

        <!-- Scrollable model checkbox grid -->
        <div
          v-if="filteredItems.length"
          class="max-h-80 overflow-y-auto rounded-xl border border-gray-200/90 bg-gray-50/50 p-2 dark:border-dark-600 dark:bg-dark-900/40"
        >
          <div class="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
            <label
              v-for="item in filteredItems"
              :key="item.name"
              :data-testid="`picker-item-${item.name}`"
              class="flex cursor-pointer items-center justify-between gap-2 rounded-lg border px-2.5 py-2 text-xs transition-colors select-none"
              :class="
                activeSelectedSet.has(item.name)
                  ? 'border-primary-500/70 bg-primary-50/70 text-gray-950 dark:border-primary-400/60 dark:bg-primary-900/25 dark:text-white'
                  : 'border-gray-200/80 bg-white text-gray-700 hover:border-gray-300 dark:border-dark-700 dark:bg-dark-800 dark:text-gray-200 dark:hover:border-dark-500'
              "
            >
              <span class="flex min-w-0 items-center gap-2">
                <input
                  type="checkbox"
                  class="h-3.5 w-3.5 shrink-0 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500 dark:bg-dark-700"
                  :checked="activeSelectedSet.has(item.name)"
                  @change="toggleModel(item.name)"
                />
                <span class="truncate font-mono text-[11.5px]" :title="item.name">{{ item.name }}</span>
              </span>
              <span
                v-if="item.kind === 'new'"
                class="shrink-0 rounded-full bg-emerald-100 px-1.5 py-0.5 text-[10px] font-medium text-emerald-700 dark:bg-emerald-500/20 dark:text-emerald-300"
              >
                {{ t('admin.channels.form.accountDisplayPickerBadgeNew') }}
              </span>
              <span
                v-else-if="item.kind === 'current'"
                class="shrink-0 rounded-full bg-gray-100 px-1.5 py-0.5 text-[10px] font-medium text-gray-500 dark:bg-white/10 dark:text-gray-300"
              >
                {{ t('admin.channels.form.accountDisplayPickerBadgeCurrent') }}
              </span>
              <span
                v-else
                class="shrink-0 rounded-full bg-amber-100 px-1.5 py-0.5 text-[10px] font-medium text-amber-700 dark:bg-amber-500/20 dark:text-amber-300"
              >
                {{ t('admin.channels.form.accountDisplayPickerBadgePreviousOnly') }}
              </span>
            </label>
          </div>
        </div>
        <div
          v-else
          class="rounded-xl border border-dashed border-gray-200 px-4 py-8 text-center text-xs text-gray-500 dark:border-dark-600 dark:text-gray-400"
        >
          {{ t('admin.channels.form.accountDisplayPickerEmpty') }}
        </div>

        <!-- Clear warning when active group had models before and now has 0 selected -->
        <p
          v-if="activePreviousCount > 0 && activeSelectedSet.size === 0"
          class="text-[11px] text-amber-700 dark:text-amber-300"
        >
          {{ t('admin.channels.form.accountDisplayPickerClearWarning') }}
        </p>
      </div>
    </div>

    <template #footer>
      <div class="flex w-full flex-wrap items-center justify-between gap-3">
        <div class="text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.channels.form.accountDisplayPickerDiff', totalDiff) }}
        </div>
        <div class="flex items-center gap-2">
          <button
            type="button"
            class="btn btn-secondary px-3 py-1.5 text-xs"
            data-testid="picker-cancel"
            @click="emit('close')"
          >
            {{ t('common.cancel') }}
          </button>
          <button
            type="button"
            class="btn btn-primary px-3.5 py-1.5 text-xs"
            data-testid="picker-confirm"
            @click="confirmSelection"
          >
            {{ t('admin.channels.form.accountDisplayPickerConfirm', { count: totalSelectedCount }) }}
          </button>
        </div>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import type { DisplayModelsByGroup } from '@/api/admin/channels'

export interface DisplayPickerGroup {
  id: string
  name: string
  discovered: string[]
  previous: string[]
}

interface PickerModelItem {
  name: string
  kind: 'new' | 'current' | 'previous_only'
}

type FilterMode = 'all' | 'new' | 'current' | 'selected'

const props = defineProps<{
  show: boolean
  platformLabel: string
  groups: DisplayPickerGroup[]
  initialSelection?: DisplayModelsByGroup | null
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'confirm', selectedByGroup: DisplayModelsByGroup): void
}>()

const { t } = useI18n()

const activeGroupId = ref('')
const searchQuery = ref('')
const filterMode = ref<FilterMode>('all')
const selections = ref<Record<string, string[]>>({})

function resetState() {
  searchQuery.value = ''
  filterMode.value = 'all'
  activeGroupId.value = props.groups[0]?.id ?? ''
  const next: Record<string, string[]> = {}
  for (const g of props.groups) {
    // Default to empty selection unless explicitly reopening a user-confirmed selection.
    const seed = props.initialSelection?.[g.id]
    next[g.id] = seed ? [...seed] : []
  }
  selections.value = next
}

watch(
  () => [props.show, props.groups] as const,
  ([visible]) => {
    if (visible) resetState()
  },
  { immediate: true }
)

const activeGroup = computed(() => props.groups.find(g => g.id === activeGroupId.value) ?? props.groups[0] ?? null)

const activeItems = computed<PickerModelItem[]>(() => {
  const g = activeGroup.value
  if (!g) return []
  const discSet = new Set(g.discovered)
  const prevSet = new Set(g.previous)
  const names = [...new Set([...g.discovered, ...g.previous])]
  const kindOrder: Record<PickerModelItem['kind'], number> = {
    new: 0,
    current: 1,
    previous_only: 2,
  }
  return names
    .map<PickerModelItem>(name => {
      const inDisc = discSet.has(name)
      const inPrev = prevSet.has(name)
      const kind: PickerModelItem['kind'] = inDisc && !inPrev ? 'new' : inDisc && inPrev ? 'current' : 'previous_only'
      return { name, kind }
    })
    .sort((a, b) => {
      if (kindOrder[a.kind] !== kindOrder[b.kind]) return kindOrder[a.kind] - kindOrder[b.kind]
      return a.name.localeCompare(b.name)
    })
})

const activeSelectedSet = computed(() => new Set(selections.value[activeGroup.value?.id ?? ''] ?? []))

const activePreviousCount = computed(() => activeGroup.value?.previous.length ?? 0)
const activeNewCount = computed(() => activeItems.value.filter(item => item.kind === 'new').length)

const filterTabs = computed(() => [
  { key: 'all' as const, label: t('admin.channels.form.accountDisplayPickerFilterAll', { count: activeItems.value.length }) },
  { key: 'new' as const, label: t('admin.channels.form.accountDisplayPickerFilterNew', { count: activeNewCount.value }) },
  { key: 'current' as const, label: t('admin.channels.form.accountDisplayPickerFilterCurrent', { count: activePreviousCount.value }) },
  { key: 'selected' as const, label: t('admin.channels.form.accountDisplayPickerFilterSelected', { count: activeSelectedSet.value.size }) },
])

const filteredItems = computed(() => {
  const q = searchQuery.value.trim().toLowerCase()
  return activeItems.value.filter(item => {
    if (filterMode.value === 'new' && item.kind !== 'new') return false
    if (filterMode.value === 'current' && item.kind === 'new') return false
    if (filterMode.value === 'selected' && !activeSelectedSet.value.has(item.name)) return false
    if (q && !item.name.toLowerCase().includes(q)) return false
    return true
  })
})

function selectedCountFor(groupId: string): number {
  return selections.value[groupId]?.length ?? 0
}

function setGroupSelection(groupId: string, list: string[]) {
  selections.value = {
    ...selections.value,
    [groupId]: [...new Set(list)].sort((a, b) => a.localeCompare(b)),
  }
}

function toggleModel(name: string) {
  const g = activeGroup.value
  if (!g) return
  const set = new Set(selections.value[g.id] ?? [])
  if (set.has(name)) set.delete(name)
  else set.add(name)
  setGroupSelection(g.id, [...set])
}

function selectCurrentlyShown() {
  const g = activeGroup.value
  if (!g) return
  const merged = new Set([...(selections.value[g.id] ?? []), ...g.previous])
  setGroupSelection(g.id, [...merged])
}

function selectAllVisible() {
  const g = activeGroup.value
  if (!g) return
  const merged = new Set([...(selections.value[g.id] ?? []), ...filteredItems.value.map(i => i.name)])
  setGroupSelection(g.id, [...merged])
}

function clearActiveGroup() {
  const g = activeGroup.value
  if (!g) return
  setGroupSelection(g.id, [])
}

const totalSelectedCount = computed(() =>
  props.groups.reduce((sum, g) => sum + (selections.value[g.id]?.length ?? 0), 0)
)

const totalDiff = computed(() => {
  let added = 0
  let removed = 0
  for (const g of props.groups) {
    const before = new Set(g.previous)
    const after = new Set(selections.value[g.id] ?? [])
    for (const m of after) if (!before.has(m)) added++
    for (const m of before) if (!after.has(m)) removed++
  }
  return { added, removed }
})

function confirmSelection() {
  const out: DisplayModelsByGroup = {}
  for (const g of props.groups) {
    out[g.id] = [...(selections.value[g.id] ?? [])].sort((a, b) => a.localeCompare(b))
  }
  emit('confirm', out)
}
</script>
