<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/60 p-4 backdrop-blur-sm"
      role="dialog"
      aria-modal="true"
      data-testid="playground-export-modal"
      @click.self="emit('close')"
    >
      <div
        class="flex max-h-[86vh] w-full max-w-3xl flex-col overflow-hidden rounded-2xl border border-slate-200/90 bg-white shadow-2xl dark:border-white/15 dark:bg-slate-900"
      >
        <!-- Header -->
        <div class="flex items-start justify-between gap-3 border-b border-slate-200/80 px-5 py-4 dark:border-white/10">
          <div>
            <h3 class="text-base font-semibold text-slate-900 dark:text-slate-50">
              {{ t('playground.exportModal.title') }}
            </h3>
            <p class="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
              {{ t('playground.exportModal.subtitle') }}
            </p>
          </div>
          <button
            type="button"
            class="rounded-lg p-1.5 text-slate-400 transition-colors hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-white/10 dark:hover:text-slate-200"
            aria-label="Close"
            @click="emit('close')"
          >
            <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" />
            </svg>
          </button>
        </div>

        <!-- Tabs -->
        <div class="flex flex-wrap items-center gap-1.5 border-b border-slate-200/80 bg-slate-50/70 px-5 py-2.5 dark:border-white/10 dark:bg-slate-950/40">
          <button
            v-for="tab in tabs"
            :key="tab"
            type="button"
            class="rounded-lg px-3 py-1.5 text-xs font-semibold transition-colors"
            :class="
              activeTab === tab
                ? 'bg-teal-600 text-white shadow-sm'
                : 'text-slate-600 hover:bg-slate-200/70 dark:text-slate-300 dark:hover:bg-white/10'
            "
            @click="activeTab = tab"
          >
            {{ t(`playground.exportModal.tabs.${tab}`) }}
          </button>
        </div>

        <!-- Body -->
        <div class="flex-1 space-y-3 overflow-y-auto px-5 py-4">
          <!-- Zero-Plaintext Security Notice + KeysView Deep Link -->
          <div class="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-teal-500/25 bg-teal-500/8 px-3.5 py-2.5 text-xs text-teal-900 dark:border-teal-400/25 dark:bg-teal-500/12 dark:text-teal-100">
            <div class="space-y-0.5">
              <div class="font-medium">{{ t('playground.exportModal.securityNotice') }}</div>
              <div v-if="activeKey" class="font-mono text-[11px] opacity-80">
                {{ t('playground.exportModal.activeKeyInfo', { name: activeKey.name, masked: activeKey.masked_key }) }}
              </div>
            </div>
            <router-link
              :to="keysDeepLink"
              class="inline-flex shrink-0 items-center gap-1 rounded-lg bg-teal-600 px-3 py-1.5 text-xs font-semibold text-white transition-colors hover:bg-teal-700"
              @click="emit('close')"
            >
              <span>{{ t('playground.exportModal.openKeysLink') }}</span>
              <span aria-hidden="true">→</span>
            </router-link>
          </div>

          <!-- Code Snippets -->
          <div
            v-for="(file, idx) in snippets"
            :key="`${activeTab}-${idx}`"
            class="overflow-hidden rounded-xl border border-slate-200/90 bg-slate-950 text-slate-100 dark:border-white/10"
          >
            <div class="flex items-center justify-between border-b border-white/10 bg-slate-900/90 px-3.5 py-2 text-xs">
              <span class="font-mono text-slate-300">{{ file.label }}</span>
              <button
                type="button"
                class="inline-flex items-center gap-1 rounded-md border border-white/15 bg-white/5 px-2.5 py-1 text-[11px] font-medium text-slate-200 transition-colors hover:bg-teal-500/20 hover:text-teal-200"
                @click="copySnippet(idx, file.content)"
              >
                {{ copiedIdx === idx ? t('playground.exportModal.copiedSnippet') : t('playground.exportModal.copySnippet') }}
              </button>
            </div>
            <pre class="max-h-72 overflow-auto p-3.5 font-mono text-xs leading-relaxed text-slate-100"><code>{{ file.content }}</code></pre>
          </div>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  buildPlaygroundCodeSnippets,
  type CodeExportTab,
} from '@/utils/keyCodeSnippets'
import type { PlaygroundKeySummary, PlaygroundSlotConfig } from '../types'

const props = defineProps<{
  open: boolean
  baseUrl: string
  slotConfig: PlaygroundSlotConfig
  groupPlatform?: string
  activeKey: PlaygroundKeySummary | null
  lastUserPrompt: string
}>()

const emit = defineEmits<{ close: [] }>()

const { t } = useI18n()

const tabs: readonly CodeExportTab[] = ['curl', 'python', 'node', 'claude_code', 'codex_cli']
const activeTab = ref<CodeExportTab>('curl')
const copiedIdx = ref<number | null>(null)

const snippets = computed(() =>
  buildPlaygroundCodeSnippets(activeTab.value, {
    baseUrl: props.baseUrl,
    modelName: props.slotConfig.modelName || 'claude-sonnet-4-6',
    protocol: props.slotConfig.protocol,
    groupPlatform: props.groupPlatform,
    params: props.slotConfig.params,
    userPrompt: props.lastUserPrompt,
  })
)

const keysDeepLink = computed(() => {
  if (props.activeKey?.id) {
    return { path: '/keys', query: { highlight: String(props.activeKey.id) } }
  }
  return { path: '/keys' }
})

async function copySnippet(idx: number, content: string) {
  try {
    await navigator.clipboard.writeText(content)
    copiedIdx.value = idx
    setTimeout(() => {
      if (copiedIdx.value === idx) copiedIdx.value = null
    }, 1800)
  } catch {
    // Ignore clipboard error
  }
}
</script>
