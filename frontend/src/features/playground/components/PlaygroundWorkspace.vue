<template>
  <!-- eslint-disable vue/no-deprecated-slot-attribute -->
  <div class="pg-shell">
    <!-- Clean Single-Row Top Bar -->
    <header class="flex min-h-[52px] shrink-0 items-center justify-between gap-2.5 border-b border-slate-200/75 bg-white/75 px-3.5 py-2 dark:border-white/10 dark:bg-slate-900/60">
      <div class="flex min-w-0 flex-1 items-center gap-2">
        <!-- Sidebar Toggle -->
        <button
          type="button"
          class="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-slate-500 transition-colors hover:bg-slate-100 hover:text-slate-800 dark:text-slate-400 dark:hover:bg-white/10 dark:hover:text-slate-100"
          :title="sidebarOpen ? 'Hide history' : 'Show history'"
          @click="sidebarOpen = !sidebarOpen"
        >
          <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9">
            <rect x="3" y="4" width="18" height="16" rx="2" />
            <path d="M9 4v16" />
          </svg>
        </button>

        <!-- Single-Mode Minimal Group + Model Picker -->
        <PlaygroundModelPicker
          v-if="mode === 'single' && activeSession"
          slot="A"
          :slot-config="activeSession.slotA"
          :groups="store.groups"
          :group-keys="store.keysForGroup(activeSession.slotA.groupId)"
          :disabled="store.isRunning"
          :ensuring-key="store.ensuringKeySlot === 'A'"
          @update-group="(gid) => store.updateSlotGroup('A', gid)"
          @update-model="(m) => store.updateSlotModel('A', m)"
          @ensure-key="store.ensureKeyForSlot('A')"
        />

        <!-- Compare Mode Title Chip -->
        <span
          v-else-if="mode === 'compare'"
          class="inline-flex items-center gap-1.5 text-xs font-semibold text-slate-700 dark:text-slate-200"
        >
          <span class="h-2 w-2 rounded-full bg-indigo-500" />
          {{ t('playground.mode.compare') }}
        </span>
      </div>

      <!-- Right Compact Utility Controls -->
      <div class="flex shrink-0 items-center gap-1.5">
        <!-- Compact Chat / Compare Switch -->
        <div
          class="inline-flex shrink-0 rounded-lg border border-slate-200/80 bg-slate-100/75 p-0.5 text-xs dark:border-white/10 dark:bg-white/5"
          role="tablist"
        >
          <button
            type="button"
            role="tab"
            :aria-selected="mode === 'single'"
            class="rounded-md px-2.5 py-1 font-medium transition-all"
            :class="
              mode === 'single'
                ? 'bg-white text-slate-900 shadow-sm dark:bg-slate-800 dark:text-white'
                : 'text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200'
            "
            :disabled="store.isRunning"
            @click="store.setMode('single')"
          >
            {{ t('playground.mode.single') }}
          </button>
          <button
            type="button"
            role="tab"
            :aria-selected="mode === 'compare'"
            class="rounded-md px-2.5 py-1 font-medium transition-all"
            :class="
              mode === 'compare'
                ? 'bg-white text-indigo-700 shadow-sm dark:bg-slate-800 dark:text-indigo-300'
                : 'text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200'
            "
            :disabled="store.isRunning"
            @click="store.setMode('compare')"
          >
            {{ t('playground.mode.compare') }}
          </button>
        </div>

        <!-- Export Code (Quiet Secondary Button) -->
        <button
          type="button"
          class="inline-flex h-8 items-center gap-1.5 rounded-lg px-2.5 text-xs font-medium text-slate-600 transition-colors hover:bg-slate-100 hover:text-slate-900 disabled:opacity-40 dark:text-slate-300 dark:hover:bg-white/10 dark:hover:text-white"
          :disabled="!activeSession?.slotA.modelName"
          :title="t('playground.exportModal.title')"
          data-testid="open-export-modal-btn"
          @click="exportModalOpen = true"
        >
          <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <path stroke-linecap="round" stroke-linejoin="round" d="M10 20l4-16m4 4l4 4-4 4M6 16l-4-4 4-4" />
          </svg>
          <span class="hidden md:inline">{{ t('playground.chat.exportShort') }}</span>
        </button>

        <!-- Advanced Settings Drawer Trigger (Closed by default) -->
        <button
          type="button"
          class="inline-flex h-8 items-center gap-1.5 rounded-lg border px-2.5 text-xs font-medium transition-colors"
          :class="
            paramsOpen
              ? 'border-teal-500/40 bg-teal-500/12 text-teal-700 dark:border-teal-400/40 dark:text-teal-300'
              : 'border-slate-200/80 bg-white/75 text-slate-600 hover:bg-slate-100 hover:text-slate-900 dark:border-white/10 dark:bg-white/5 dark:text-slate-300 dark:hover:bg-white/10'
          "
          data-testid="toggle-params-drawer-btn"
          @click="paramsOpen = !paramsOpen"
        >
          <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <path stroke-linecap="round" stroke-linejoin="round" d="M12 6V4m0 2a2 2 0 100 4m0-4a2 2 0 110 4m-6 8a2 2 0 100-4m0 4a2 2 0 110-4m0 4v2m0-6V4m6 6v10m6-2a2 2 0 100-4m0 4a2 2 0 110-4m0 4v2m0-6V4" />
          </svg>
          <span class="hidden sm:inline">{{ t('playground.params.title') }}</span>
        </button>
      </div>
    </header>

    <!-- Main Workspace Body -->
    <div class="relative flex min-h-0 flex-1 overflow-hidden">
      <!-- Slim Collapsible Left History Sidebar (224px) -->
      <div
        v-if="sidebarOpen"
        class="h-full w-56 shrink-0 overflow-hidden max-lg:absolute max-lg:inset-y-0 max-lg:left-0 max-lg:z-20 max-lg:shadow-xl"
      >
        <PlaygroundSidebar
          :sessions="store.sessions"
          :active-session-id="store.activeSessionId"
          :disabled="store.isRunning"
          :quota-warned="store.storageQuotaWarned"
          :clear-on-logout="store.clearOnLogout"
          @new-session="store.newSession()"
          @select-session="store.selectSession"
          @delete-session="store.removeSession"
          @clear-all="store.clearAllSessions"
          @toggle-clear-on-logout="store.toggleClearOnLogout"
        />
      </div>

      <!-- Center Chat / Compare Stage + Minimal Composer -->
      <section class="flex min-w-0 flex-1 flex-col overflow-hidden">
        <!-- Loading / Error Catalog State -->
        <div
          v-if="store.catalogLoading && !store.catalog"
          class="flex flex-1 items-center justify-center p-8 text-sm text-slate-500 dark:text-slate-400"
        >
          <span class="mr-2 h-4 w-4 animate-spin rounded-full border-2 border-teal-500 border-t-transparent" />
          <span>Loading Playground catalog...</span>
        </div>

        <div
          v-else-if="store.catalogError && !store.catalog"
          class="flex flex-1 flex-col items-center justify-center gap-3 p-8 text-center"
        >
          <p class="text-sm font-medium text-red-600 dark:text-red-300">
            {{ store.catalogError.message }}
          </p>
          <button
            type="button"
            class="pg-cta-btn rounded-lg px-4 py-1.5 text-xs font-semibold"
            @click="store.refreshCatalog()"
          >
            {{ t('playground.chat.retry') }}
          </button>
        </div>

        <template v-else-if="activeSession">
          <!-- Concurrency Serial Notice for Compare Mode -->
          <div
            v-if="mode === 'compare' && store.userSummary.concurrency < 2"
            class="border-b border-amber-500/25 bg-amber-500/10 px-4 py-1.5 text-[11.5px] text-amber-800 dark:text-amber-200"
          >
            {{ t('playground.chat.concurrencyWarning', { concurrency: store.userSummary.concurrency }) }}
          </div>

          <!-- Single or Split Chat Panes -->
          <div
            class="min-h-0 flex-1 overflow-hidden"
            :class="
              mode === 'compare'
                ? 'grid grid-cols-1 divide-y divide-slate-200/80 dark:divide-white/10 lg:grid-cols-2 lg:divide-x lg:divide-y-0'
                : 'flex flex-col'
            "
          >
            <!-- Slot A Pane -->
            <PlaygroundChatPane
              slot="A"
              :messages="activeSession.messagesA"
              :compare-mode="mode === 'compare'"
              :running="store.runningA"
              :is-simple-mode="store.userSummary.is_simple_mode"
              @stop="store.stopSlot('A')"
              @retry="store.retryLastAssistant('A')"
              @keep-single="store.keepSlotAsSingle('A')"
              @create-new-key="store.ensureKeyForSlot('A', true)"
              @apply-preset="handleApplyPreset"
            >
              <template #header>
                <PlaygroundModelPicker
                  slot="A"
                  :slot-label="t('playground.slot.a')"
                  compact-grid
                  :slot-config="activeSession.slotA"
                  :groups="store.groups"
                  :group-keys="store.keysForGroup(activeSession.slotA.groupId)"
                  :disabled="store.isRunning"
                  :ensuring-key="store.ensuringKeySlot === 'A'"
                  @update-group="(gid) => store.updateSlotGroup('A', gid)"
                  @update-model="(m) => store.updateSlotModel('A', m)"
                  @ensure-key="store.ensureKeyForSlot('A')"
                >
                  <template #trailing>
                    <button
                      v-if="store.runningA"
                      type="button"
                      class="inline-flex h-7 shrink-0 items-center gap-1 whitespace-nowrap rounded-lg border border-red-500/30 bg-red-500/10 px-2 text-[11px] font-semibold text-red-600 transition-colors hover:bg-red-500/20 dark:text-red-300"
                      @click="store.stopSlot('A')"
                    >
                      <span class="h-1.5 w-1.5 rounded-sm bg-current" />
                      {{ t('playground.chat.stop') }}
                    </button>
                    <button
                      v-else-if="activeSession.messagesA.length > 0"
                      type="button"
                      class="h-7 shrink-0 whitespace-nowrap rounded-lg px-2 text-[11px] font-medium text-slate-500 transition-colors hover:bg-slate-200/70 hover:text-slate-800 dark:text-slate-400 dark:hover:bg-white/10 dark:hover:text-slate-100"
                      @click="store.keepSlotAsSingle('A')"
                    >
                      {{ t('playground.chat.keepSlotSingle', { slot: 'A' }) }}
                    </button>
                  </template>
                </PlaygroundModelPicker>
              </template>
            </PlaygroundChatPane>

            <!-- Slot B Pane (Compare Mode Only) -->
            <PlaygroundChatPane
              v-if="mode === 'compare'"
              slot="B"
              :messages="activeSession.messagesB"
              :compare-mode="true"
              :running="store.runningB"
              :is-simple-mode="store.userSummary.is_simple_mode"
              @stop="store.stopSlot('B')"
              @retry="store.retryLastAssistant('B')"
              @keep-single="store.keepSlotAsSingle('B')"
              @create-new-key="store.ensureKeyForSlot('B', true)"
              @apply-preset="handleApplyPreset"
            >
              <template #header>
                <PlaygroundModelPicker
                  slot="B"
                  :slot-label="t('playground.slot.b')"
                  compact-grid
                  :slot-config="activeSession.slotB"
                  :groups="store.groups"
                  :group-keys="store.keysForGroup(activeSession.slotB.groupId)"
                  :disabled="store.isRunning"
                  :ensuring-key="store.ensuringKeySlot === 'B'"
                  @update-group="(gid) => store.updateSlotGroup('B', gid)"
                  @update-model="(m) => store.updateSlotModel('B', m)"
                  @ensure-key="store.ensureKeyForSlot('B')"
                >
                  <template #trailing>
                    <button
                      v-if="store.runningB"
                      type="button"
                      class="inline-flex h-7 shrink-0 items-center gap-1 whitespace-nowrap rounded-lg border border-red-500/30 bg-red-500/10 px-2 text-[11px] font-semibold text-red-600 transition-colors hover:bg-red-500/20 dark:text-red-300"
                      @click="store.stopSlot('B')"
                    >
                      <span class="h-1.5 w-1.5 rounded-sm bg-current" />
                      {{ t('playground.chat.stop') }}
                    </button>
                    <button
                      v-else-if="activeSession.messagesB.length > 0"
                      type="button"
                      class="h-7 shrink-0 whitespace-nowrap rounded-lg px-2 text-[11px] font-medium text-slate-500 transition-colors hover:bg-slate-200/70 hover:text-slate-800 dark:text-slate-400 dark:hover:bg-white/10 dark:hover:text-slate-100"
                      @click="store.keepSlotAsSingle('B')"
                    >
                      {{ t('playground.chat.keepSlotSingle', { slot: 'B' }) }}
                    </button>
                  </template>
                </PlaygroundModelPicker>
              </template>
            </PlaygroundChatPane>
          </div>

          <!-- A vs B Latest Turn Benchmark Bar -->
          <div
            v-if="mode === 'compare' && compareBenchmark"
            class="pg-tabular flex flex-wrap items-center justify-between gap-2 border-t border-indigo-500/15 bg-indigo-500/[0.04] px-4 py-1.5 text-[11.5px] dark:border-indigo-400/15"
            data-testid="playground-compare-benchmark"
          >
            <span class="font-medium text-slate-600 dark:text-slate-300">
              {{ t('playground.metrics.compareSummaryTitle') }}
            </span>
            <div class="flex flex-wrap items-center gap-2">
              <span
                v-if="compareBenchmark.fasterTtft"
                class="rounded-full bg-teal-500/12 px-2.5 py-0.5 font-mono text-[11px] font-semibold text-teal-700 dark:text-teal-300"
              >
                {{ compareBenchmark.fasterTtft }}
              </span>
              <span
                v-if="compareBenchmark.fasterTps"
                class="rounded-full bg-indigo-500/12 px-2.5 py-0.5 font-mono text-[11px] font-semibold text-indigo-700 dark:text-indigo-300"
              >
                {{ compareBenchmark.fasterTps }}
              </span>
              <span
                v-if="!store.userSummary.is_simple_mode && compareBenchmark.cheaperCost"
                class="rounded-full bg-emerald-500/12 px-2.5 py-0.5 font-mono text-[11px] font-semibold text-emerald-700 dark:text-emerald-300"
              >
                {{ compareBenchmark.cheaperCost }}
              </span>
            </div>
          </div>

          <!-- Clean Centered ChatGPT / Claude-Style Composer -->
          <div class="px-4 pb-3.5 pt-2">
            <div class="mx-auto" :class="mode === 'compare' ? 'max-w-5xl' : 'max-w-3xl'">
              <!-- Onboarding Banners (Only when key missing or balance <= 0) -->
              <PlaygroundOnboardingBanner
                class="mb-2"
                :missing-key-group="missingKeyGroup"
                :active-group="activeGroupA"
                :balance="store.userSummary.balance"
                :is-simple-mode="store.userSummary.is_simple_mode"
                :ensuring-key="store.ensuringKeySlot !== null"
                @ensure-key="handleEnsureMissingKey"
              />

              <!-- Optional Follow-Up Prompt Pill (e.g., Turn 2 Prompt Cache Proof) -->
              <div v-if="showFollowUpButton" class="mb-2 flex items-center">
                <button
                  type="button"
                  class="inline-flex items-center gap-1.5 rounded-full border border-emerald-500/30 bg-emerald-500/10 px-3 py-1 text-xs font-medium text-emerald-700 transition-colors hover:bg-emerald-500/20 dark:border-emerald-400/30 dark:text-emerald-300"
                  @click="loadFollowUpPrompt"
                >
                  <span>⚡</span>
                  <span>{{ t('playground.chat.useFollowUp') }}</span>
                </button>
              </div>

              <!-- Unified Rounded Composer Box -->
              <div
                class="rounded-2xl border border-slate-200/90 bg-white/90 px-3.5 pb-2.5 pt-2.5 shadow-sm transition-all focus-within:border-teal-500/55 focus-within:ring-2 focus-within:ring-teal-500/15 dark:border-white/12 dark:bg-slate-900/80 dark:focus-within:border-teal-400/50"
              >
                <textarea
                  v-model="draftInput"
                  rows="2"
                  class="max-h-40 min-h-[44px] w-full resize-none bg-transparent text-sm leading-relaxed text-slate-900 placeholder:text-slate-400 focus:outline-none dark:text-slate-100"
                  :placeholder="
                    missingKeyGroup
                      ? t('playground.chat.placeholderNeedKey')
                      : t('playground.chat.placeholder')
                  "
                  :disabled="Boolean(missingKeyGroup)"
                  data-testid="playground-prompt-input"
                  @keydown="handleComposerKeydown"
                />

                <!-- Quiet Bottom Toolbar Inside Composer -->
                <div class="mt-1.5 flex items-center justify-between gap-2">
                  <div class="flex items-center gap-2">
                    <!-- Quick Deep Think Toggle (like Claude / DeepSeek Web) -->
                    <button
                      v-if="showQuickThinkingToggle"
                      type="button"
                      class="inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-[11.5px] font-medium transition-colors"
                      :class="
                        activeSession.slotA.params.thinkingEnabled
                          ? 'border-indigo-500/35 bg-indigo-500/12 text-indigo-700 dark:border-indigo-400/35 dark:bg-indigo-500/15 dark:text-indigo-300'
                          : 'border-slate-200/85 bg-transparent text-slate-500 hover:bg-slate-100 dark:border-white/10 dark:text-slate-400 dark:hover:bg-white/5'
                      "
                      :disabled="store.isRunning"
                      @click="toggleQuickThinking"
                    >
                      <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                        <path stroke-linecap="round" stroke-linejoin="round" d="M9.663 17h4.673M12 3v1m6.364 1.636l-.707.707M21 12h-1M4 12H3m3.343-5.657l-.707-.707m2.828 9.9a5 5 0 117.072 0l-.548.547A3.374 3.374 0 0014 18.469V19a2 2 0 11-4 0v-.531c0-.895-.356-1.754-.988-2.386l-.548-.547z" />
                      </svg>
                      <span>{{ t('playground.chat.thinkingToggle') }}</span>
                    </button>

                    <span
                      v-if="!store.userSummary.is_simple_mode"
                      class="pg-tabular hidden font-mono text-[11px] text-slate-400 sm:inline"
                    >
                      {{ t('playground.chat.statusBalance') }} ${{ store.userSummary.balance.toFixed(2) }}
                    </span>
                  </div>

                  <div class="flex shrink-0 items-center gap-1.5">
                    <button
                      v-if="store.isRunning"
                      type="button"
                      class="inline-flex h-8 items-center gap-1.5 rounded-xl bg-red-600 px-3.5 text-xs font-semibold text-white shadow-sm transition-colors hover:bg-red-700"
                      data-testid="playground-stop-btn"
                      @click="store.stopAll()"
                    >
                      <span class="h-2 w-2 rounded-sm bg-white" />
                      <span>{{ t('playground.chat.stop') }}</span>
                    </button>
                    <button
                      v-else
                      type="button"
                      class="pg-cta-btn inline-flex h-8 items-center gap-1.5 rounded-xl px-4 text-xs font-semibold"
                      :disabled="!canSend"
                      data-testid="playground-send-btn"
                      @click="handleSend"
                    >
                      <span>{{ t('playground.chat.send') }}</span>
                      <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2">
                        <path stroke-linecap="round" stroke-linejoin="round" d="M5 12h14M13 5l7 7-7 7" />
                      </svg>
                    </button>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </template>
      </section>

      <!-- On-Demand Slide-Over Advanced Settings Drawer (Closed by Default) -->
      <template v-if="paramsOpen && activeSession">
        <div
          class="absolute inset-0 z-20 bg-slate-950/20 backdrop-blur-[1px]"
          aria-hidden="true"
          @click="paramsOpen = false"
        />
        <div
          class="absolute inset-y-0 right-0 z-30 h-full w-[316px] max-w-[90vw] overflow-hidden shadow-2xl"
        >
          <PlaygroundParamsDrawer
            :params="activeParamConfig.params"
            :slot-config="activeParamConfig"
            :group="store.findGroup(activeParamConfig.groupId)"
            :model="store.findModel(activeParamConfig.groupId, activeParamConfig.modelName)"
            :group-keys="store.keysForGroup(activeParamConfig.groupId)"
            :disabled="store.isRunning"
            :ensuring-key="store.ensuringKeySlot === paramSlot"
            :compare-mode="mode === 'compare'"
            :active-param-slot="paramSlot"
            :is-simple-mode="store.userSummary.is_simple_mode"
            @patch="(patch) => store.updateSlotParams(paramSlot, patch)"
            @update-protocol="(p) => store.updateSlotProtocol(paramSlot, p)"
            @update-key="(kid) => store.updateSlotKey(paramSlot, kid)"
            @ensure-key="store.ensureKeyForSlot(paramSlot)"
            @reset="store.updateSlotParams(paramSlot, createDefaultParams(store.limits.default_max_tokens))"
            @update-param-slot="(s) => (paramSlot = s)"
            @close="paramsOpen = false"
          />
        </div>
      </template>
    </div>

    <!-- Export Integration Code Modal -->
    <PlaygroundExportModal
      v-if="activeSession"
      :open="exportModalOpen"
      :base-url="gatewayBaseUrl"
      :slot-config="activeSession.slotA"
      :group-platform="activeGroupA?.platform"
      :active-key="activeKeyA"
      :last-user-prompt="lastUserPromptText"
      @close="exportModalOpen = false"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { useLocaleChange } from '@/composables/useLocaleChange'
import { computeCompareBenchmark, formatDurationMs } from '../pricing'
import { createDefaultParams, usePlaygroundStore } from '../usePlaygroundStore'
import type { PlaygroundPreset } from '../types'
import PlaygroundChatPane from './PlaygroundChatPane.vue'
import PlaygroundExportModal from './PlaygroundExportModal.vue'
import PlaygroundModelPicker from './PlaygroundModelPicker.vue'
import PlaygroundOnboardingBanner from './PlaygroundOnboardingBanner.vue'
import PlaygroundParamsDrawer from './PlaygroundParamsDrawer.vue'
import PlaygroundSidebar from './PlaygroundSidebar.vue'
import '../playground.css'

const { t } = useI18n()
const appStore = useAppStore()
const store = usePlaygroundStore()

// Clean-first defaults: slim history sidebar on desktop, advanced params drawer closed by default.
const sidebarOpen = ref(true)
const paramsOpen = ref(false)
const paramSlot = ref<'A' | 'B'>('A')
const exportModalOpen = ref(false)
const draftInput = ref('')

onMounted(() => {
  if (typeof window !== 'undefined' && window.innerWidth < 1200) {
    sidebarOpen.value = false
  }
})

const activeSession = computed(() => store.activeSession)
const mode = computed(() => activeSession.value?.mode ?? 'single')

watch(
  mode,
  (nextMode) => {
    if (typeof window !== 'undefined' && window.innerWidth < 1680) {
      if (nextMode === 'compare') {
        sidebarOpen.value = false
      } else {
        sidebarOpen.value = window.innerWidth >= 1200
      }
    }
  },
  { immediate: true }
)

const activeParamConfig = computed(() => {
  const s = activeSession.value!
  return mode.value === 'compare' && paramSlot.value === 'B' ? s.slotB : s.slotA
})

const activeGroupA = computed(() =>
  store.findGroup(activeSession.value?.slotA.groupId ?? null)
)

const activeModelA = computed(() =>
  store.findModel(
    activeSession.value?.slotA.groupId ?? null,
    activeSession.value?.slotA.modelName ?? ''
  )
)

const showQuickThinkingToggle = computed(() => {
  const caps = activeModelA.value?.capabilities
  return Boolean(caps?.supports_thinking && caps.thinking_mode !== 'deepseek_reasoner')
})

const activeKeyA = computed(() => {
  const keyId = activeSession.value?.slotA.apiKeyId
  if (!keyId) return null
  return store.keys.find((k) => k.id === keyId) ?? null
})

const missingKeySlot = computed<'A' | 'B' | null>(() => {
  const s = activeSession.value
  if (!s) return null
  if (s.slotA.groupId && !s.slotA.apiKeyId) return 'A'
  if (s.mode === 'compare' && s.slotB.groupId && !s.slotB.apiKeyId) return 'B'
  return null
})

const missingKeyGroup = computed(() => {
  const s = activeSession.value
  if (!s || !missingKeySlot.value) return null
  const gid = missingKeySlot.value === 'A' ? s.slotA.groupId : s.slotB.groupId
  return store.findGroup(gid)
})

const canSend = computed(() => {
  const s = activeSession.value
  if (!s || !draftInput.value.trim() || store.isRunning) return false
  if (!s.slotA.groupId || !s.slotA.modelName || !s.slotA.apiKeyId) return false
  if (s.mode === 'compare' && (!s.slotB.groupId || !s.slotB.modelName || !s.slotB.apiKeyId)) {
    return false
  }
  return true
})

const lastUserPromptText = computed(() => {
  const msgs = activeSession.value?.messagesA ?? []
  const last = [...msgs].reverse().find((m) => m.role === 'user')
  return last?.content || draftInput.value || ''
})

const gatewayBaseUrl = computed(() => {
  return appStore.apiBaseUrl || (typeof window !== 'undefined' ? window.location.origin : '')
})

const showFollowUpButton = computed(() => {
  return Boolean(
    store.pendingFollowUpPrompt &&
      !store.isRunning &&
      (activeSession.value?.messagesA.some((m) => m.role === 'assistant' && m.status === 'done') ??
        false)
  )
})

const compareBenchmark = computed(() => {
  const s = activeSession.value
  if (!s || s.mode !== 'compare') return null
  const result = computeCompareBenchmark(s.messagesA, s.messagesB)
  if (!result) return null

  const slotLabel = (slot: 'A' | 'B') =>
    slot === 'A' ? t('playground.slot.a') : t('playground.slot.b')

  return {
    fasterTtft: result.fasterTtft
      ? t('playground.metrics.fasterTtft', {
          slot: slotLabel(result.fasterTtft.winner),
          diff: formatDurationMs(result.fasterTtft.diffMs),
        })
      : '',
    fasterTps: result.fasterTps
      ? t('playground.metrics.fasterTps', {
          slot: slotLabel(result.fasterTps.winner),
          ratio: result.fasterTps.ratio.toFixed(1),
        })
      : '',
    cheaperCost: result.cheaperCost
      ? t('playground.metrics.cheaperCost', {
          slot: slotLabel(result.cheaperCost.winner),
          percent: result.cheaperCost.percent,
        })
      : '',
  }
})

function toggleQuickThinking() {
  const s = activeSession.value
  if (!s) return
  const next = !s.slotA.params.thinkingEnabled
  store.updateSlotParams('A', { thinkingEnabled: next })
  if (s.mode === 'compare') {
    store.updateSlotParams('B', { thinkingEnabled: next })
  }
}

async function handleEnsureMissingKey() {
  if (!missingKeySlot.value) return
  await store.ensureKeyForSlot(missingKeySlot.value)
}

async function handleApplyPreset(preset: PlaygroundPreset) {
  const prompt = await store.applyPreset(preset)
  draftInput.value = prompt
}

function loadFollowUpPrompt() {
  if (!store.pendingFollowUpPrompt) return
  draftInput.value = store.pendingFollowUpPrompt
  store.pendingFollowUpPrompt = ''
}

function handleComposerKeydown(event: KeyboardEvent) {
  if (event.isComposing) return
  if (event.key === 'Enter' && (!event.shiftKey || event.metaKey || event.ctrlKey)) {
    event.preventDefault()
    void handleSend()
  }
}

async function handleSend() {
  if (!canSend.value) return
  const text = draftInput.value.trim()
  draftInput.value = ''
  await store.sendPrompt(text)
}

useLocaleChange(() => {
  void store.refreshCatalog().catch(() => {})
})
</script>
