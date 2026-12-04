<template>
  <aside
    class="flex h-full w-full flex-col border-r border-slate-200/75 bg-slate-50/70 dark:border-white/10 dark:bg-slate-900/45"
    data-testid="playground-sidebar"
  >
    <!-- New Session CTA -->
    <div class="p-3">
      <button
        type="button"
        class="pg-cta-btn flex w-full items-center justify-center gap-1.5 rounded-xl px-3 py-2 text-xs font-semibold"
        :disabled="disabled"
        @click="emit('new-session')"
      >
        <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2">
          <path stroke-linecap="round" stroke-linejoin="round" d="M12 4v16m8-8H4" />
        </svg>
        <span>{{ t('playground.sidebar.newChat') }}</span>
      </button>
    </div>

    <!-- Scrollable Local Sessions List -->
    <div class="flex-1 overflow-y-auto px-2.5 pb-3">
      <div class="mb-1.5 flex items-center justify-between px-1.5">
        <span class="text-[11px] font-medium text-slate-400 dark:text-slate-500">
          {{ t('playground.sidebar.history') }}
        </span>
        <button
          v-if="sessions.length > 0"
          type="button"
          class="text-[11px] text-slate-400 transition-colors hover:text-red-500"
          :disabled="disabled"
          @click="onClearAll"
        >
          {{ t('playground.sidebar.clearAll') }}
        </button>
      </div>

      <p
        v-if="quotaWarned"
        class="mb-2 rounded-lg border border-amber-500/30 bg-amber-500/10 px-2.5 py-1.5 text-[11px] text-amber-700 dark:text-amber-200"
      >
        {{ t('playground.sidebar.quotaWarning') }}
      </p>

      <div v-if="sessions.length === 0" class="px-2 py-6 text-center text-xs text-slate-400">
        {{ t('playground.sidebar.emptyHistory') }}
      </div>

      <div v-else class="space-y-0.5">
        <div
          v-for="session in sessions"
          :key="session.id"
          class="group flex items-center gap-1 rounded-xl px-2.5 py-2 transition-colors"
          :class="
            session.id === activeSessionId
              ? 'bg-teal-500/12 text-teal-900 dark:bg-teal-500/15 dark:text-teal-100'
              : 'text-slate-700 hover:bg-slate-200/55 dark:text-slate-300 dark:hover:bg-white/5'
          "
        >
          <button
            type="button"
            class="min-w-0 flex-1 text-left"
            :disabled="disabled"
            @click="emit('select-session', session.id)"
          >
            <div class="flex items-center gap-1.5">
              <span
                v-if="session.mode === 'compare'"
                class="shrink-0 rounded bg-indigo-500/15 px-1 py-0.5 text-[9.5px] font-bold text-indigo-700 dark:text-indigo-300"
              >
                A/B
              </span>
              <span class="truncate text-xs font-medium">
                {{ session.title || t('playground.sidebar.untitled') }}
              </span>
            </div>
            <div class="mt-0.5 truncate font-mono text-[10px] text-slate-400">
              {{ session.slotA.modelName || '—' }}
            </div>
          </button>
          <button
            type="button"
            class="shrink-0 rounded-md p-1 text-slate-400 opacity-0 transition-opacity hover:bg-red-500/15 hover:text-red-500 group-hover:opacity-100"
            :title="t('playground.sidebar.deleteSession')"
            :aria-label="t('playground.sidebar.deleteSession')"
            :disabled="disabled"
            @click.stop="emit('delete-session', session.id)"
          >
            <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" />
            </svg>
          </button>
        </div>
      </div>
    </div>

    <!-- Minimal Local Privacy Footer -->
    <div class="border-t border-slate-200/70 px-3 py-2.5 text-[11px] text-slate-400 dark:border-white/10">
      <label class="flex cursor-pointer items-center gap-2 text-slate-500 dark:text-slate-400">
        <input
          type="checkbox"
          :checked="clearOnLogout"
          class="h-3.5 w-3.5 rounded border-slate-300 accent-teal-600"
          @change="emit('toggle-clear-on-logout', ($event.target as HTMLInputElement).checked)"
        />
        <span class="truncate">{{ t('playground.sidebar.clearOnLogout') }}</span>
      </label>
    </div>
  </aside>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { PlaygroundSession } from '../types'

defineProps<{
  sessions: PlaygroundSession[]
  activeSessionId: string | null
  disabled?: boolean
  quotaWarned?: boolean
  clearOnLogout?: boolean
}>()

const emit = defineEmits<{
  'new-session': []
  'select-session': [id: string]
  'delete-session': [id: string]
  'clear-all': []
  'toggle-clear-on-logout': [enabled: boolean]
}>()

const { t } = useI18n()

function onClearAll() {
  if (typeof window !== 'undefined' && !window.confirm(t('playground.sidebar.clearConfirm'))) {
    return
  }
  emit('clear-all')
}
</script>
