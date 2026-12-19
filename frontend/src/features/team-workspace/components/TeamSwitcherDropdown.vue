<template>
  <div ref="rootRef" class="relative inline-block text-left">
    <button
      type="button"
      class="group flex min-w-[230px] max-w-[320px] items-center justify-between gap-3 rounded-xl border border-gray-200/90 bg-white px-3 py-2 text-left shadow-sm transition dark:border-dark-600 dark:bg-dark-800"
      :class="hasDropdown ? 'hover:border-primary-300 hover:shadow dark:hover:border-primary-500/60' : 'cursor-default'"
      :aria-expanded="hasDropdown ? open : undefined"
      :aria-haspopup="hasDropdown ? 'listbox' : undefined"
      @click="toggleOpen"
    >
      <div class="flex min-w-0 items-center gap-2.5">
        <span
          class="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-gradient-to-br from-primary-500 to-indigo-600 text-xs font-semibold text-white shadow-sm"
        >
          {{ teamMonogram(selectedTeam?.name) }}
        </span>
        <div class="min-w-0">
          <div class="flex items-center gap-1.5">
            <span class="truncate text-sm font-semibold text-gray-900 dark:text-white">
              {{ selectedTeam?.name || t('team.switcher.placeholder') }}
            </span>
            <span
              v-if="selectedTeam"
              class="shrink-0 rounded-md px-1.5 py-0.5 text-[10px] font-medium"
              :class="roleBadgeClass(selectedTeam.role)"
            >
              {{ t(`team.roles.${selectedTeam.role}`) }}
            </span>
          </div>
          <p v-if="selectedTeam?.slug" class="truncate font-mono text-[11px] text-gray-400 dark:text-gray-500">
            {{ selectedTeam.slug }}
          </p>
        </div>
      </div>

      <svg
        v-if="hasDropdown"
        class="h-4 w-4 shrink-0 text-gray-400 transition-transform duration-200 group-hover:text-gray-600 dark:group-hover:text-gray-200"
        :class="{ 'rotate-180': open }"
        fill="none"
        viewBox="0 0 24 24"
        stroke="currentColor"
        stroke-width="2"
      >
        <path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" />
      </svg>
    </button>

    <Transition
      enter-active-class="transition duration-150 ease-out"
      enter-from-class="translate-y-1 opacity-0 scale-95"
      enter-to-class="translate-y-0 opacity-100 scale-100"
      leave-active-class="transition duration-100 ease-in"
      leave-from-class="translate-y-0 opacity-100 scale-100"
      leave-to-class="translate-y-1 opacity-0 scale-95"
    >
      <div
        v-if="open && hasDropdown"
        role="listbox"
        class="absolute left-0 z-40 mt-2 w-80 origin-top-left rounded-2xl border border-gray-200 bg-white shadow-xl ring-1 ring-black/5 dark:border-dark-600 dark:bg-dark-800 dark:ring-white/5"
      >
        <div class="rounded-t-2xl border-b border-gray-100 px-3.5 py-2.5 text-[11px] font-medium text-gray-400 dark:border-dark-700 dark:text-gray-500">
          {{ t('team.switcher.activeTeams', { count: teams.length }) }}
        </div>

        <div class="max-h-72 overflow-y-auto p-1.5">
          <button
            v-for="item in teams"
            :key="item.id"
            type="button"
            role="option"
            :aria-selected="item.id === modelValue"
            class="flex w-full items-center gap-3 rounded-xl px-2.5 py-2 text-left transition"
            :class="item.id === modelValue
              ? 'bg-primary-50/90 text-primary-900 dark:bg-primary-900/25 dark:text-white'
              : 'text-gray-700 hover:bg-gray-50 dark:text-gray-200 dark:hover:bg-dark-700/70'"
            @click="selectTeam(item.id)"
          >
            <span
              class="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-xs font-semibold"
              :class="item.id === modelValue
                ? 'bg-primary-600 text-white shadow-sm'
                : 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'"
            >
              {{ teamMonogram(item.name) }}
            </span>

            <div class="min-w-0 flex-1">
              <div class="flex items-center gap-1.5">
                <span class="truncate text-sm font-medium">{{ item.name }}</span>
                <span
                  class="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium"
                  :class="roleBadgeClass(item.role)"
                >
                  {{ t(`team.roles.${item.role}`) }}
                </span>
              </div>
              <div class="mt-0.5 flex items-center gap-1.5 text-[11px] text-gray-400 dark:text-gray-500">
                <span
                  class="inline-block h-1.5 w-1.5 rounded-full"
                  :class="item.status === 'active' ? 'bg-emerald-500' : 'bg-amber-500'"
                />
                <span :class="item.slug ? 'truncate font-mono' : 'truncate'">
                  {{ item.slug || t(`team.status.${item.status}`) }}
                </span>
              </div>
            </div>

            <svg
              v-if="item.id === modelValue"
              class="h-4 w-4 shrink-0 text-primary-600 dark:text-primary-400"
              fill="none"
              viewBox="0 0 24 24"
              stroke="currentColor"
              stroke-width="2.5"
            >
              <path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" />
            </svg>
          </button>
        </div>

        <div
          v-if="allowCreateOrJoin"
          data-test="switcher-create-or-join-actions"
          class="rounded-b-2xl border-t border-gray-100 bg-gray-50/70 p-1.5 dark:border-dark-700 dark:bg-dark-900/50"
        >
          <div
            v-if="writesEnabled"
            class="group/create relative"
            :class="{ 'cursor-not-allowed': !canCreateTeam }"
            :tabindex="!canCreateTeam ? 0 : undefined"
          >
            <button
              type="button"
              :disabled="!canCreateTeam"
              data-test="switcher-create-team-btn"
              class="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-xs font-medium transition"
              :class="canCreateTeam
                ? 'text-primary-600 hover:bg-primary-50 dark:text-primary-400 dark:hover:bg-primary-950/40'
                : 'pointer-events-none text-gray-400 dark:text-gray-500'"
              @click="handleCreate"
            >
              <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
                <path stroke-linecap="round" stroke-linejoin="round" d="M12 4v16m8-8H4" />
              </svg>
              <span>{{ t('team.switcher.createNew') }}</span>
            </button>
            <div
              v-if="!canCreateTeam"
              role="tooltip"
              data-test="switcher-create-team-tooltip"
              class="pointer-events-none absolute bottom-full left-1/2 z-50 mb-1.5 -translate-x-1/2 whitespace-nowrap rounded-lg bg-gray-900 px-2.5 py-1.5 text-xs font-medium text-white opacity-0 shadow-lg transition-opacity duration-150 group-hover/create:opacity-100 group-focus-within/create:opacity-100 dark:bg-dark-600"
            >
              {{ t('team.empty.createPermissionTooltip') }}
              <div class="absolute left-1/2 top-full -translate-x-1/2 border-4 border-transparent border-t-gray-900 dark:border-t-dark-600" />
            </div>
          </div>
          <RouterLink
            to="/teams/join"
            class="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-xs font-medium text-gray-600 transition hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-dark-700"
            @click="open = false"
          >
            <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
              <path stroke-linecap="round" stroke-linejoin="round" d="M18 9v3m0 0v3m0-3h3m-3 0h-3m-2-5a4 4 0 11-8 0 4 4 0 018 0zM3 20a6 6 0 0112 0v1H3v-1z" />
            </svg>
            <span>{{ t('team.switcher.joinByInvite') }}</span>
          </RouterLink>
        </div>
      </div>
    </Transition>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Team, TeamRole } from '@/types/team'

const props = withDefaults(defineProps<{
  teams: Team[]
  modelValue: number
  writesEnabled: boolean
  canCreateTeam?: boolean
  allowCreateOrJoin?: boolean
}>(), {
  canCreateTeam: false,
  allowCreateOrJoin: true,
})

const emit = defineEmits<{
  (event: 'update:modelValue', id: number): void
  (event: 'create'): void
}>()

const { t } = useI18n()
const rootRef = ref<HTMLElement | null>(null)
const open = ref(false)

const selectedTeam = computed(() => props.teams.find((item) => item.id === props.modelValue) || props.teams[0] || null)
const hasDropdown = computed(() => props.teams.length > 1 || props.allowCreateOrJoin)

function teamMonogram(name?: string): string {
  const trimmed = (name || '').trim()
  if (!trimmed) return 'T'
  return Array.from(trimmed)[0].toUpperCase()
}

function roleBadgeClass(role: TeamRole): string {
  if (role === 'owner') return 'bg-indigo-100 text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300'
  if (role === 'admin') return 'bg-sky-100 text-sky-700 dark:bg-sky-950/60 dark:text-sky-300'
  return 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
}

function toggleOpen() {
  if (!hasDropdown.value) return
  open.value = !open.value
}

function selectTeam(id: number) {
  emit('update:modelValue', id)
  open.value = false
}

function handleCreate() {
  if (!props.canCreateTeam) return
  open.value = false
  emit('create')
}

function handleOutsideClick(event: MouseEvent) {
  if (!open.value || !rootRef.value) return
  if (!rootRef.value.contains(event.target as Node)) {
    open.value = false
  }
}

function handleKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape' && open.value) {
    open.value = false
  }
}

onMounted(() => {
  document.addEventListener('mousedown', handleOutsideClick)
  document.addEventListener('keydown', handleKeydown)
})

onBeforeUnmount(() => {
  document.removeEventListener('mousedown', handleOutsideClick)
  document.removeEventListener('keydown', handleKeydown)
})
</script>
