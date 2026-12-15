<template>
  <div class="us-stat-tile flex h-full flex-col overflow-hidden">
    <div class="flex items-center justify-between border-b border-gray-100 px-5 py-4 dark:border-white/[0.07]">
      <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('dashboard.quickActions') }}</h2>
      <span class="font-mono text-[11px] text-gray-400 dark:text-zinc-500">Shortcuts</span>
    </div>
    <div class="flex-1 space-y-2.5 p-4">
      <button
        type="button"
        @click="router.push('/settings/cli')"
        class="group flex w-full items-center justify-between gap-3 rounded-xl border border-gray-100 bg-gray-50/70 px-4 py-3 text-left transition-all duration-150 hover:border-gray-200 hover:bg-gray-100/70 dark:border-white/[0.07] dark:bg-white/[0.025] dark:hover:border-white/[0.16] dark:hover:bg-white/[0.06]"
      >
        <div class="min-w-0">
          <p class="text-[13px] font-medium text-gray-900 dark:text-white">{{ t('cli.headerNavLabel') }} / CC Switch</p>
          <p class="mt-0.5 truncate text-xs text-gray-500 dark:text-zinc-400">Codex · Claude Code · Gemini CLI</p>
        </div>
        <span class="text-sm text-gray-400 transition-transform group-hover:translate-x-0.5 group-hover:text-white dark:text-zinc-500">→</span>
      </button>

      <button
        type="button"
        @click="router.push({ path: '/model-plaza', query: { embedded: '1' } })"
        class="group flex w-full items-center justify-between gap-3 rounded-xl border border-gray-100 bg-gray-50/70 px-4 py-3 text-left transition-all duration-150 hover:border-gray-200 hover:bg-gray-100/70 dark:border-white/[0.07] dark:bg-white/[0.025] dark:hover:border-white/[0.16] dark:hover:bg-white/[0.06]"
      >
        <div class="min-w-0">
          <p class="text-[13px] font-medium text-gray-900 dark:text-white">{{ t('nav.modelPlaza') }}</p>
          <p class="mt-0.5 truncate text-xs text-gray-500 dark:text-zinc-400">{{ t('dashboard.checkDetailedLogs') }}</p>
        </div>
        <span class="text-sm text-gray-400 transition-transform group-hover:translate-x-0.5 group-hover:text-white dark:text-zinc-500">→</span>
      </button>

      <button
        v-if="canUseBatchImage"
        type="button"
        @click="router.push('/image-studio')"
        class="group flex w-full items-center justify-between gap-3 rounded-xl border border-gray-100 bg-gray-50/70 px-4 py-3 text-left transition-all duration-150 hover:border-gray-200 hover:bg-gray-100/70 dark:border-white/[0.07] dark:bg-white/[0.025] dark:hover:border-white/[0.16] dark:hover:bg-white/[0.06]"
      >
        <div class="min-w-0">
          <p class="text-[13px] font-medium text-gray-900 dark:text-white">{{ t('dashboard.batchImageAgent') }}</p>
          <p class="mt-0.5 truncate text-xs text-gray-500 dark:text-zinc-400">{{ t('dashboard.batchImageAgentDesc') }}</p>
        </div>
        <span class="text-sm text-gray-400 transition-transform group-hover:translate-x-0.5 group-hover:text-white dark:text-zinc-500">→</span>
      </button>

      <button
        type="button"
        @click="router.push('/keys')"
        class="group flex w-full items-center justify-between gap-3 rounded-xl border border-gray-100 bg-gray-50/70 px-4 py-3 text-left transition-all duration-150 hover:border-gray-200 hover:bg-gray-100/70 dark:border-white/[0.07] dark:bg-white/[0.025] dark:hover:border-white/[0.16] dark:hover:bg-white/[0.06]"
      >
        <div class="min-w-0">
          <p class="text-[13px] font-medium text-gray-900 dark:text-white">{{ t('dashboard.createApiKey') }}</p>
          <p class="mt-0.5 truncate text-xs text-gray-500 dark:text-zinc-400">{{ t('dashboard.generateNewKey') }}</p>
        </div>
        <span class="text-sm text-gray-400 transition-transform group-hover:translate-x-0.5 group-hover:text-white dark:text-zinc-500">→</span>
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useBatchImageAccess } from '@/composables/useBatchImageAccess'

const router = useRouter()
const { t } = useI18n()
const { canUseBatchImage, refreshBatchImageAccess } = useBatchImageAccess()

onMounted(() => {
  void refreshBatchImageAccess()
})
</script>
