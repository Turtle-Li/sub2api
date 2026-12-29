<template>
  <!-- eslint-disable vue/no-deprecated-slot-attribute -->
  <div
    class="ai-lab"
    :class="{
      'is-arena-glow': labTab === 'arena',
    }"
    data-testid="playground-workspace"
  >
    <!-- 1. Frameless Studio Topbar (DESIGN.md §2.2) -->
    <header class="lab-header">
      <div class="lab-brand">
        <span class="lab-brand-mark" aria-hidden="true">
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 3l8 4.5v9L12 21l-8-4.5v-9L12 3z" />
            <path d="M12 12l8-4.5M12 12v9M12 12L4 7.5" />
          </svg>
        </span>
        <div class="lab-title-block">
          <h1 class="lab-title">{{ t('playground.title') }}</h1>
          <p class="lab-sub">{{ t('playground.subtitle') }}</p>
        </div>
      </div>

      <div class="lab-header-actions">
        <span
          v-if="!store.userSummary.is_simple_mode"
          class="lab-balance-pill pg-tabular"
        >
          <span>{{ t('playground.chat.statusBalance') }}</span>
          <strong>${{ store.userSummary.balance.toFixed(2) }}</strong>
        </span>

        <router-link
          :to="{ path: '/model-plaza', query: { embedded: '1' } }"
          class="lab-ghost-link hidden sm:inline-flex"
        >
          {{ t('nav.modelPlaza') }}
        </router-link>

        <router-link
          to="/library"
          class="lab-ghost-link hidden md:inline-flex"
        >
          {{ t('playground.header.libraryLink') }}
        </router-link>

        <button
          type="button"
          class="lab-ghost-btn"
          :class="{ 'is-active': historyOpen }"
          @click="historyOpen = !historyOpen"
        >
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <path stroke-linecap="round" stroke-linejoin="round" d="M12 8v4l3 3m6-3a9 9 0 11-18 0 9 9 0 0118 0z" />
          </svg>
          <span>{{ t('playground.sidebar.history') }}</span>
          <span v-if="store.sessions.length > 0" class="pg-tabular font-mono text-[10.5px] opacity-75">
            {{ store.sessions.length }}
          </span>
        </button>

        <button
          type="button"
          class="lab-ghost-btn"
          :disabled="!activeSession?.slotA.modelName"
          :title="t('playground.exportModal.title')"
          data-testid="open-export-modal-btn"
          @click="exportModalOpen = true"
        >
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <path stroke-linecap="round" stroke-linejoin="round" d="M10 20l4-16m4 4l4 4-4 4M6 16l-4-4 4-4" />
          </svg>
          <span class="hidden sm:inline">{{ t('playground.chat.exportShort') }}</span>
        </button>

        <button
          type="button"
          class="lab-ghost-btn"
          :class="{ 'is-active': paramsOpen }"
          data-testid="toggle-params-drawer-btn"
          @click="paramsOpen = !paramsOpen"
        >
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <path stroke-linecap="round" stroke-linejoin="round" d="M12 6V4m0 2a2 2 0 100 4m0-4a2 2 0 110 4m-6 8a2 2 0 100-4m0 4a2 2 0 110-4m0 4v2m0-6V4m6 6v10m6-2a2 2 0 100-4m0 4a2 2 0 110-4m0 4v2m0-6V4" />
          </svg>
          <span>{{ t('playground.params.title') }}</span>
        </button>
      </div>
    </header>

    <!-- 2. Focused 2-Mode Studio Switcher (Inspiration Studio + Model Compare) -->
    <nav class="lab-mode-tabs" role="tablist" :aria-label="t('playground.title')">
      <button
        type="button"
        role="tab"
        class="lab-mode-tab is-studio"
        :class="{ 'is-active': labTab === 'studio' }"
        :aria-selected="labTab === 'studio'"
        :disabled="store.isRunning"
        data-testid="lab-tab-studio"
        @click="switchLabTab('studio')"
      >
        <span class="lab-mode-tab-icon is-studio" aria-hidden="true">
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <rect x="3" y="4" width="18" height="14" rx="2.5" />
            <path d="M8 21h8M12 18v3" />
            <path d="m9.5 10-2 2 2 2m5-4 2 2-2 2" />
          </svg>
        </span>
        <span class="lab-mode-tab-text">
          <strong>{{ t('playground.tabs.studio.title') }}</strong>
          <span>{{ t('playground.tabs.studio.desc') }}</span>
        </span>
      </button>

      <button
        type="button"
        role="tab"
        class="lab-mode-tab is-arena"
        :class="{ 'is-active': labTab === 'arena' }"
        :aria-selected="labTab === 'arena'"
        :disabled="store.isRunning"
        data-testid="lab-tab-arena"
        @click="switchLabTab('arena')"
      >
        <span class="lab-mode-tab-icon is-arena" aria-hidden="true">
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M16 3h5v5M4 20L21 3M21 16v5h-5M15 15l6 6M4 4l5 5" />
          </svg>
        </span>
        <span class="lab-mode-tab-text">
          <strong>{{ t('playground.tabs.arena.title') }}</strong>
          <span>{{ t('playground.tabs.arena.desc') }}</span>
        </span>
      </button>
    </nav>

    <!-- Loading / Error States -->
    <div
      v-if="store.catalogLoading && !store.catalog"
      class="lab-stage flex min-h-[420px] items-center justify-center p-8 text-sm text-slate-500 dark:text-slate-400"
    >
      <span class="mr-2 h-4 w-4 animate-spin rounded-full border-2 border-teal-500 border-t-transparent" />
      <span>{{ t('playground.header.loadingCatalog') }}</span>
    </div>

    <div
      v-else-if="store.catalogError && !store.catalog"
      class="lab-stage flex min-h-[420px] flex-col items-center justify-center gap-3 p-8 text-center"
    >
      <p class="text-sm font-medium text-red-600 dark:text-red-300">
        {{ store.catalogError.message }}
      </p>
      <button
        type="button"
        class="pg-cta-btn rounded-xl px-4 py-2 text-xs font-semibold"
        @click="store.refreshCatalog()"
      >
        {{ t('playground.chat.retry') }}
      </button>
    </div>

    <!-- 3. Main Studio Body -->
    <div
      v-else-if="activeSession"
      class="lab-body"
      :class="{
        'is-rail-collapsed': railCollapsed && labTab !== 'arena',
        'is-arena-full': labTab === 'arena',
      }"
    >
      <!-- Left Sticky Creation & Inspiration Library Rail (Studio Mode) -->
      <aside
        v-if="labTab !== 'arena' && !railCollapsed"
        class="lab-rail"
        :aria-label="t('playground.studio.railTitle')"
      >
        <!-- Rail Top Bar: Compose vs Inspiration Library Switcher -->
        <div class="lab-rail-top">
          <div class="lab-rail-switcher" role="tablist" :aria-label="t('playground.studio.railTitle')">
            <button
              type="button"
              role="tab"
              class="lab-rail-switch-btn"
              :class="{ 'is-active': railMode === 'compose' }"
              :aria-selected="railMode === 'compose'"
              data-testid="rail-tab-compose"
              @click="railMode = 'compose'"
            >
              <span class="lab-live-dot" aria-hidden="true" />
              <span>{{ t('playground.studio.composeTab') }}</span>
            </button>
            <button
              type="button"
              role="tab"
              class="lab-rail-switch-btn"
              :class="{ 'is-active': railMode === 'library' }"
              :aria-selected="railMode === 'library'"
              data-testid="rail-tab-library"
              @click="railMode = 'library'"
            >
              <span aria-hidden="true">✦</span>
              <span>{{ t('playground.library.title') }}</span>
            </button>
          </div>

          <div class="flex items-center gap-1.5">
            <button
              type="button"
              class="lab-icon-btn"
              :title="t('playground.sidebar.newChat')"
              :disabled="store.isRunning"
              @click="handleNewSession"
            >
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1">
                <path stroke-linecap="round" stroke-linejoin="round" d="M12 4v16m8-8H4" />
              </svg>
            </button>
            <button
              type="button"
              class="lab-icon-btn"
              :title="t('playground.header.collapseRail')"
              @click="railCollapsed = true"
            >
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <path d="m15 18-6-6 6-6" />
              </svg>
            </button>
          </div>
        </div>

        <!-- Embedded Inspiration Library Browser -->
        <div v-if="railMode === 'library'" class="lab-rail-library-wrap">
          <PlaygroundLibraryPanel
            :attached-item="attachedLibrary"
            :running="store.isRunning"
            @select-blueprint="handleApplyLibraryBlueprint"
          />
        </div>

        <!-- Prompt Studio Composer View -->
        <template v-else>
          <div class="lab-rail-scroll">
            <!-- Model & Channel Picker -->
            <div class="lab-rail-section">
              <div class="lab-section-label">
                <span>{{ store.isPlatformDirectMode ? t('playground.picker.platform') : t('playground.picker.group') }} & {{ t('playground.picker.model') }}</span>
                <span
                  v-if="activeGroupA?.is_managed_wallet"
                  class="font-mono text-[10.5px] font-semibold text-teal-600 dark:text-teal-300"
                >
                  {{ t('playground.picker.apiDirectBadge') }}
                </span>
                <span
                  v-else-if="activeGroupA?.availability?.ttft_p50_ms"
                  class="pg-tabular font-mono text-[10.5px] text-emerald-500"
                >
                  P50 {{ activeGroupA.availability.ttft_p50_ms }}ms
                </span>
              </div>

              <PlaygroundModelPicker
                slot="A"
                compact-grid
                :slot-config="activeSession.slotA"
                :groups="store.groups"
                :group-keys="store.keysForGroup(activeSession.slotA.groupId)"
                :disabled="store.isRunning"
                :ensuring-key="store.ensuringKeySlot === 'A'"
                @update-group="(gid) => store.updateSlotGroup('A', gid)"
                @update-model="(m) => store.updateSlotModel('A', m)"
                @ensure-key="store.ensureKeyForSlot('A')"
              />

              <!-- Direct API Channel Pill OR Live Unit Pricing Summary -->
              <div
                v-if="activeGroupA?.is_managed_wallet"
                class="lab-wallet-strip"
                data-testid="playground-wallet-strip"
              >
                <span class="lab-wallet-dot" aria-hidden="true" />
                <span class="truncate">{{ activeGroupA.description || t('playground.picker.managedDirectHint') }}</span>
              </div>

              <div v-if="!store.userSummary.is_simple_mode && unitPricesA" class="lab-price-strip pg-tabular">
                <span>{{ t('playground.picker.inputPrice') }} <strong>{{ formatPerMillionPrice(unitPricesA.input) }}</strong></span>
                <span>{{ t('playground.picker.outputPrice') }} <strong>{{ formatPerMillionPrice(unitPricesA.output) }}</strong></span>
                <span>{{ t('playground.picker.cacheReadPrice') }} <strong>{{ formatPerMillionPrice(unitPricesA.cacheRead) }}</strong></span>
              </div>
            </div>

            <!-- Attached Inspiration Library Card -->
            <div
              v-if="attachedLibrary"
              class="lab-attached-lib"
              data-testid="playground-attached-library"
            >
              <div class="lab-attached-lib-head">
                <span class="lab-attached-lib-tag">
                  ✦ {{ libraryTabLabel(attachedLibrary.tab) }}
                </span>
                <div class="flex items-center gap-1.5">
                  <button
                    type="button"
                    class="lab-attached-lib-action"
                    :disabled="store.isRunning"
                    @click="railMode = 'library'"
                  >
                    {{ t('playground.library.swapItem') }}
                  </button>
                  <button
                    type="button"
                    class="lab-attached-lib-action"
                    :disabled="store.isRunning"
                    @click="clearAttachedLibrary"
                  >
                    {{ t('playground.library.clearItem') }}
                  </button>
                </div>
              </div>
              <div class="lab-attached-lib-body">
                <img
                  v-if="attachedLibrary.thumb"
                  :src="attachedLibrary.thumb"
                  :alt="attachedLibrary.title"
                  class="lab-attached-lib-thumb"
                />
                <div class="min-w-0 flex-1">
                  <div class="truncate text-xs font-semibold">{{ attachedLibrary.title }}</div>
                  <p class="mt-0.5 line-clamp-2 text-[11px] opacity-75">
                    {{ attachedLibrary.summary || t('playground.library.injectedHint') }}
                  </p>
                </div>
              </div>
            </div>

            <!-- Quick Inspiration Launcher & Scene Recipes -->
            <div v-else class="lab-rail-section">
              <div class="lab-section-label">
                <span>{{ t('playground.recipes.heading') }}</span>
                <button
                  type="button"
                  class="lab-link-mini"
                  @click="railMode = 'library'"
                >
                  ✦ {{ t('playground.library.pickFromLibrary') }} →
                </button>
              </div>
              <div class="lab-recipe-list">
                <button
                  v-for="preset in railPresets"
                  :key="preset.id"
                  type="button"
                  class="lab-recipe-pill"
                  :class="{ 'is-active': selectedPresetId === preset.id }"
                  :disabled="store.isRunning"
                  @click="handleApplyPreset(preset)"
                >
                  <span>{{ t(preset.titleKey) }}</span>
                </button>
              </div>
            </div>

            <!-- Dynamic {{variable}} Auto-Detected Form -->
            <div v-if="detectedVariables.length > 0" class="lab-vars-box" data-testid="playground-vars-form">
              <div class="lab-section-label">
                <span class="text-teal-600 dark:text-teal-300">{{ t('playground.recipes.variablesTitle') }}</span>
                <span class="font-mono text-[10px] opacity-75">{{ detectedVariables.length }} vars</span>
              </div>
              <div
                v-for="varName in detectedVariables"
                :key="varName"
                class="lab-var-field"
              >
                <label :for="`lab-var-${varName}`">{{ `\{\{${varName}\}\}` }}</label>
                <input
                  :id="`lab-var-${varName}`"
                  :value="templateVars[varName] ?? ''"
                  type="text"
                  :placeholder="t('playground.recipes.varPlaceholder', { name: varName })"
                  @input="templateVars[varName] = ($event.target as HTMLInputElement).value"
                />
              </div>
            </div>

            <!-- Onboarding Warning (only for ordinary groups missing key or low balance) -->
            <PlaygroundOnboardingBanner
              :missing-key-group="missingKeyGroup"
              :active-group="activeGroupA"
              :balance="store.userSummary.balance"
              :is-simple-mode="store.userSummary.is_simple_mode"
              :ensuring-key="store.ensuringKeySlot !== null"
              @ensure-key="handleEnsureMissingKey"
            />

            <!-- Unified Composer Canvas (DESIGN.md §2.5) -->
            <div class="lab-canvas-box is-elastic">
              <div class="lab-canvas-head">
                <span class="font-medium">{{ t('playground.studio.promptCanvasLabel') }}</span>
                <button
                  type="button"
                  class="text-[11px] font-medium text-teal-600 hover:underline dark:text-teal-300"
                  @click="showSystemPromptInline = !showSystemPromptInline"
                >
                  {{ showSystemPromptInline ? t('playground.studio.hideSystem') : t('playground.studio.editSystem') }}
                </button>
              </div>

              <div v-if="showSystemPromptInline" class="lab-canvas-sys">
                <textarea
                  :value="activeSession.slotA.params.systemPrompt"
                  :placeholder="t('playground.params.systemPromptPlaceholder')"
                  @input="store.updateSlotParams('A', { systemPrompt: ($event.target as HTMLTextAreaElement).value })"
                />
              </div>

              <textarea
                v-model="draftInput"
                class="lab-canvas-input"
                :placeholder="
                  missingKeyGroup
                    ? t('playground.chat.placeholderNeedKey')
                    : t('playground.chat.placeholder')
                "
                :disabled="Boolean(missingKeyGroup)"
                data-testid="playground-prompt-input"
                @keydown="handleComposerKeydown"
              />

              <div class="lab-canvas-foot">
                <div class="flex flex-wrap items-center gap-1.5">
                  <button
                    v-if="showQuickThinkingToggle"
                    type="button"
                    class="lab-toggle-chip"
                    :class="{ 'is-active': activeSession.slotA.params.thinkingEnabled }"
                    :disabled="store.isRunning"
                    @click="toggleQuickThinking"
                  >
                    <span>{{ t('playground.chat.thinkingToggle') }}</span>
                  </button>
                  <button
                    v-if="activeModelA?.capabilities.supports_prompt_cache"
                    type="button"
                    class="lab-toggle-chip"
                    :class="{ 'is-active': activeSession.slotA.params.promptCachingEnabled }"
                    :disabled="store.isRunning"
                    @click="store.updateSlotParams('A', { promptCachingEnabled: !activeSession.slotA.params.promptCachingEnabled })"
                  >
                    <span>Cache {{ activeSession.slotA.params.promptCachingEnabled ? 'ON' : 'OFF' }}</span>
                  </button>
                </div>
                <span class="font-mono text-[10px] opacity-60">↵ Send</span>
              </div>
            </div>
          </div>

          <!-- Bottom Pinned CTA Footer -->
          <div class="lab-rail-footer">
            <button
              v-if="showFollowUpButton"
              type="button"
              class="lab-ghost-btn is-emerald w-full justify-center"
              @click="loadFollowUpPrompt"
            >
              <span>⚡ {{ t('playground.chat.useFollowUp') }}</span>
            </button>

            <button
              v-if="store.isRunning"
              type="button"
              class="lab-stop-btn"
              data-testid="playground-stop-btn"
              @click="store.stopAll()"
            >
              <span class="h-2 w-2 rounded-sm bg-white" />
              <span>{{ t('playground.chat.stop') }}</span>
            </button>
            <button
              v-else
              type="button"
              class="pg-cta-btn lab-submit-btn"
              :disabled="!canSend"
              data-testid="playground-send-btn"
              @click="handleSend"
            >
              <span>{{ t('playground.studio.runGenerate') }}</span>
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2">
                <path stroke-linecap="round" stroke-linejoin="round" d="M5 12h14M13 5l7 7-7 7" />
              </svg>
            </button>
          </div>
        </template>
      </aside>

      <!-- Right Elastic Stage -->
      <section class="lab-stage">
        <!-- Stage Top Utility Bar -->
        <div class="lab-stage-bar">
          <div class="flex min-w-0 items-center gap-2">
            <button
              v-if="labTab !== 'arena' && railCollapsed"
              type="button"
              class="lab-ghost-btn is-accent"
              @click="railCollapsed = false"
            >
              <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <path d="m9 18 6-6-6-6" />
              </svg>
              <span>{{ t('playground.header.expandRail') }}</span>
            </button>

            <span class="truncate text-xs font-semibold">
              {{ activeSession.title || t('playground.sidebar.untitled') }}
            </span>

            <span
              v-if="labTab === 'studio' && sessionArtifacts.length > 0"
              class="lab-pane-badge is-teal"
            >
              {{ sessionArtifacts.length }} {{ t('playground.artifacts.countBadge') }}
            </span>
          </div>

          <div class="flex flex-wrap items-center gap-2">
            <!-- Studio View Switcher: Split / Chat / Sandbox -->
            <div v-if="labTab === 'studio'" class="lab-seg-pill">
              <button
                type="button"
                class="lab-seg-btn"
                :class="{ 'is-active': studioLayout === 'split' }"
                @click="studioLayout = 'split'"
              >
                {{ t('playground.studio.layoutSplit') }}
              </button>
              <button
                type="button"
                class="lab-seg-btn"
                :class="{ 'is-active': studioLayout === 'chat' }"
                @click="studioLayout = 'chat'"
              >
                {{ t('playground.studio.layoutChat') }}
              </button>
              <button
                type="button"
                class="lab-seg-btn"
                :class="{ 'is-active': studioLayout === 'preview' }"
                @click="studioLayout = 'preview'"
              >
                {{ t('playground.studio.layoutPreview') }}
              </button>
            </div>

            <!-- Arena Quick Actions -->
            <template v-else>
              <button
                type="button"
                class="lab-ghost-btn"
                :disabled="store.isRunning"
                @click="openLibraryFromArena"
              >
                ✦ {{ t('playground.library.pickFromLibrary') }}
              </button>
              <button
                type="button"
                class="lab-ghost-btn"
                :disabled="store.isRunning"
                @click="swapArenaModels"
              >
                ⇄ {{ t('playground.arena.swapSlots') }}
              </button>
              <button
                type="button"
                class="lab-ghost-btn"
                :disabled="store.isRunning"
                @click="handleNewSession"
              >
                + {{ t('playground.sidebar.newChat') }}
              </button>
            </template>
          </div>
        </div>

        <!-- ============================================================== -->
        <!-- MODE 1: INSPIRATION & ARTIFACTS STUDIO STAGE                   -->
        <!-- ============================================================== -->
        <div
          v-if="labTab === 'studio'"
          class="lab-split-stage"
          :class="{
            'is-chat-only': studioLayout === 'chat',
            'is-preview-only': studioLayout === 'preview',
          }"
        >
          <div v-if="studioLayout !== 'preview'" class="lab-split-left">
            <PlaygroundChatPane
              slot="A"
              lab-tab="studio"
              :messages="activeSession.messagesA"
              :running="store.runningA"
              :is-simple-mode="store.userSummary.is_simple_mode"
              :active-artifact-id="activeArtifactId"
              @stop="store.stopSlot('A')"
              @retry="store.retryLastAssistant('A')"
              @create-new-key="store.ensureKeyForSlot('A', true)"
              @apply-preset="handleApplyPreset"
              @open-artifact="handleOpenArtifact"
              @open-library="openLibraryRail"
              @handoff-studio="handleDownstreamStudioHandoff"
            />
          </div>

          <div v-if="studioLayout !== 'chat'" class="lab-split-right">
            <PlaygroundArtifactPreview
              :artifacts="sessionArtifacts"
              :active-artifact-id="activeArtifactId"
              @select="(id) => (activeArtifactId = id)"
            />
          </div>
        </div>

        <!-- ============================================================== -->
        <!-- MODE 2: DUAL MODEL COMPARE STAGE                               -->
        <!-- ============================================================== -->
        <template v-else>
          <!-- Serial Concurrency Notice -->
          <div
            v-if="store.userSummary.concurrency < 2"
            class="border-b border-amber-500/25 bg-amber-500/10 px-4 py-1.5 text-[11.5px] text-amber-700 dark:text-amber-200"
          >
            {{ t('playground.chat.concurrencyWarning', { concurrency: store.userSummary.concurrency }) }}
          </div>

          <!-- Visual Benchmark & Human Verdict Bar -->
          <PlaygroundArenaBar
            v-if="latestMetricsA || latestMetricsB"
            :metrics-a="latestMetricsA"
            :metrics-b="latestMetricsB"
            :summary="compareBenchmark"
            :vote="arenaVote"
            :is-simple-mode="store.userSummary.is_simple_mode"
            @vote="handleArenaVote"
            @keep-winner="handleKeepArenaWinner"
          />

          <!-- Side-by-Side Battle Columns -->
          <div class="grid min-h-0 flex-1 grid-cols-1 divide-y divide-slate-200/80 overflow-hidden dark:divide-white/[0.08] lg:grid-cols-2 lg:divide-x lg:divide-y-0">
            <!-- Slot A Pane -->
            <PlaygroundChatPane
              slot="A"
              lab-tab="arena"
              compare-mode
              :is-winner="arenaVote === 'A'"
              :messages="activeSession.messagesA"
              :running="store.runningA"
              :is-simple-mode="store.userSummary.is_simple_mode"
              :active-artifact-id="arenaPreviewArtifact?.id ?? null"
              @stop="store.stopSlot('A')"
              @retry="store.retryLastAssistant('A')"
              @keep-single="handleKeepArenaWinner('A')"
              @create-new-key="store.ensureKeyForSlot('A', true)"
              @apply-preset="handleApplyPreset"
              @open-artifact="handleOpenArenaArtifact"
              @handoff-studio="handleDownstreamStudioHandoff"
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
                      class="inline-flex h-7 shrink-0 items-center gap-1 whitespace-nowrap rounded-lg border border-red-500/30 bg-red-500/10 px-2 text-[11px] font-semibold text-red-600 hover:bg-red-500/20 dark:text-red-300"
                      @click="store.stopSlot('A')"
                    >
                      <span class="h-1.5 w-1.5 rounded-sm bg-current" />
                      {{ t('playground.chat.stop') }}
                    </button>
                    <button
                      v-else-if="activeSession.messagesA.length > 0"
                      type="button"
                      class="h-7 shrink-0 whitespace-nowrap rounded-lg px-2 text-[11px] font-medium text-slate-500 hover:bg-slate-200/70 hover:text-slate-800 dark:text-slate-400 dark:hover:bg-white/10 dark:hover:text-slate-100"
                      @click="handleKeepArenaWinner('A')"
                    >
                      {{ t('playground.chat.keepSlotSingle', { slot: 'A' }) }}
                    </button>
                  </template>
                </PlaygroundModelPicker>
              </template>
            </PlaygroundChatPane>

            <!-- Slot B Pane -->
            <PlaygroundChatPane
              slot="B"
              lab-tab="arena"
              compare-mode
              :is-winner="arenaVote === 'B'"
              :messages="activeSession.messagesB"
              :running="store.runningB"
              :is-simple-mode="store.userSummary.is_simple_mode"
              :active-artifact-id="arenaPreviewArtifact?.id ?? null"
              @stop="store.stopSlot('B')"
              @retry="store.retryLastAssistant('B')"
              @keep-single="handleKeepArenaWinner('B')"
              @create-new-key="store.ensureKeyForSlot('B', true)"
              @apply-preset="handleApplyPreset"
              @open-artifact="handleOpenArenaArtifact"
              @handoff-studio="handleDownstreamStudioHandoff"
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
                      class="inline-flex h-7 shrink-0 items-center gap-1 whitespace-nowrap rounded-lg border border-red-500/30 bg-red-500/10 px-2 text-[11px] font-semibold text-red-600 hover:bg-red-500/20 dark:text-red-300"
                      @click="store.stopSlot('B')"
                    >
                      <span class="h-1.5 w-1.5 rounded-sm bg-current" />
                      {{ t('playground.chat.stop') }}
                    </button>
                    <button
                      v-else-if="activeSession.messagesB.length > 0"
                      type="button"
                      class="h-7 shrink-0 whitespace-nowrap rounded-lg px-2 text-[11px] font-medium text-slate-500 hover:bg-slate-200/70 hover:text-slate-800 dark:text-slate-400 dark:hover:bg-white/10 dark:hover:text-slate-100"
                      @click="handleKeepArenaWinner('B')"
                    >
                      {{ t('playground.chat.keepSlotSingle', { slot: 'B' }) }}
                    </button>
                  </template>
                </PlaygroundModelPicker>
              </template>
            </PlaygroundChatPane>
          </div>

          <!-- Centered Arena Composer -->
          <div class="border-t border-slate-200/75 px-4 py-3 dark:border-white/[0.08]">
            <div class="mx-auto max-w-4xl">
              <div
                v-if="attachedLibrary"
                class="mb-2 flex items-center justify-between gap-2 rounded-xl border border-teal-500/25 bg-teal-500/8 px-3 py-1.5 text-xs text-teal-900 dark:border-teal-400/25 dark:bg-teal-500/12 dark:text-teal-100"
              >
                <span class="truncate">
                  ✦ {{ t('playground.library.arenaActiveBanner', { title: attachedLibrary.title }) }}
                </span>
                <button
                  type="button"
                  class="shrink-0 text-[11px] font-semibold hover:underline"
                  @click="clearAttachedLibrary"
                >
                  {{ t('playground.library.clearItem') }}
                </button>
              </div>

              <PlaygroundOnboardingBanner
                class="mb-2"
                :missing-key-group="missingKeyGroup"
                :active-group="activeGroupA"
                :balance="store.userSummary.balance"
                :is-simple-mode="store.userSummary.is_simple_mode"
                :ensuring-key="store.ensuringKeySlot !== null"
                @ensure-key="handleEnsureMissingKey"
              />

              <div class="lab-canvas-box">
                <textarea
                  v-model="draftInput"
                  rows="2"
                  class="lab-canvas-input !min-h-[52px]"
                  :placeholder="
                    missingKeyGroup
                      ? t('playground.chat.placeholderNeedKey')
                      : t('playground.arena.placeholder')
                  "
                  :disabled="Boolean(missingKeyGroup)"
                  data-testid="playground-prompt-input"
                  @keydown="handleComposerKeydown"
                />
                <div class="lab-canvas-foot">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <button
                      v-if="showQuickThinkingToggle"
                      type="button"
                      class="lab-toggle-chip"
                      :class="{ 'is-active': activeSession.slotA.params.thinkingEnabled }"
                      :disabled="store.isRunning"
                      @click="toggleQuickThinking"
                    >
                      <span>{{ t('playground.chat.thinkingToggle') }}</span>
                    </button>
                    <button
                      v-for="preset in arenaPresets"
                      :key="preset.id"
                      type="button"
                      class="lab-recipe-pill !py-0.5 text-[11px]"
                      :disabled="store.isRunning"
                      @click="handleApplyPreset(preset)"
                    >
                      {{ t(preset.titleKey) }}
                    </button>
                  </div>

                  <div class="flex shrink-0 items-center gap-2">
                    <button
                      v-if="store.isRunning"
                      type="button"
                      class="inline-flex h-8 items-center gap-1.5 rounded-xl bg-red-600 px-3.5 text-xs font-semibold text-white hover:bg-red-700"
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
                      <span>{{ t('playground.arena.sendBattle') }}</span>
                      <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2">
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

      <!-- Slide-Over Session History Drawer -->
      <template v-if="historyOpen">
        <div
          class="absolute inset-0 z-20 rounded-[20px] bg-slate-950/35 backdrop-blur-[2px]"
          aria-hidden="true"
          @click="historyOpen = false"
        />
        <div class="absolute inset-y-0 left-0 z-30 h-full w-[264px] max-w-[85vw] overflow-hidden rounded-l-[20px] shadow-2xl">
          <PlaygroundSidebar
            :sessions="store.sessions"
            :active-session-id="store.activeSessionId"
            :disabled="store.isRunning"
            :quota-warned="store.storageQuotaWarned"
            :clear-on-logout="store.clearOnLogout"
            @new-session="handleNewSession(); historyOpen = false"
            @select-session="(id) => { store.selectSession(id); historyOpen = false }"
            @delete-session="store.removeSession"
            @clear-all="store.clearAllSessions"
            @toggle-clear-on-logout="store.toggleClearOnLogout"
          />
        </div>
      </template>

      <!-- Slide-Over Arena Artifact Preview Drawer -->
      <template v-if="arenaPreviewArtifact">
        <div
          class="absolute inset-0 z-20 rounded-[20px] bg-slate-950/40 backdrop-blur-[2px]"
          aria-hidden="true"
          @click="arenaPreviewArtifact = null"
        />
        <div class="absolute inset-y-0 right-0 z-30 h-full w-[min(640px,92vw)] overflow-hidden rounded-r-[20px] border-l border-white/10 bg-[#0f1522] shadow-2xl">
          <PlaygroundArtifactPreview
            :artifacts="[arenaPreviewArtifact]"
            :active-artifact-id="arenaPreviewArtifact.id"
            closable
            @close="arenaPreviewArtifact = null"
          />
        </div>
      </template>

      <!-- Slide-Over Advanced Settings Drawer -->
      <template v-if="paramsOpen">
        <div
          class="absolute inset-0 z-20 rounded-[20px] bg-slate-950/35 backdrop-blur-[2px]"
          aria-hidden="true"
          @click="paramsOpen = false"
        />
        <div class="absolute inset-y-0 right-0 z-30 h-full w-[328px] max-w-[90vw] overflow-hidden rounded-r-[20px] shadow-2xl">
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
      :slot-config="exportSlotConfig"
      :group-platform="exportGroupPlatform"
      :active-key="exportActiveKey"
      :last-user-prompt="lastUserPromptText"
      @close="exportModalOpen = false"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { getLibraryItem, type LibraryTab } from '@/api/library'
import { consumeLibraryWorkbenchHandoff } from '@/features/library/handoff'
import { useAppStore } from '@/stores/app'
import { useLocaleChange } from '@/composables/useLocaleChange'
import {
  extractArtifactsFromMarkdown,
  extractTemplateVariables,
  interpolateTemplate,
  isLiveRenderableArtifact,
  type PlaygroundArtifact,
} from '../artifacts'
import {
  buildBlueprintFromStagedHandoff,
  buildLibraryTryoutBlueprint,
  downstreamStudioRoute,
  libraryTabLabel,
  stagePlaygroundReplyHandoff,
  type DownstreamStudioTarget,
  type LibraryTryoutBlueprint,
} from '../libraryBridge'
import {
  computeCompareBenchmark,
  formatDurationMs,
  formatPerMillionPrice,
  resolveModelUnitPrices,
} from '../pricing'
import { PLAYGROUND_PRESETS } from '../presets'
import { createDefaultParams, usePlaygroundStore } from '../usePlaygroundStore'
import type {
  PlaygroundArenaVote,
  PlaygroundAttachedLibraryItem,
  PlaygroundLabTab,
  PlaygroundPreset,
} from '../types'
import PlaygroundArenaBar from './PlaygroundArenaBar.vue'
import PlaygroundArtifactPreview from './PlaygroundArtifactPreview.vue'
import PlaygroundChatPane from './PlaygroundChatPane.vue'
import PlaygroundExportModal from './PlaygroundExportModal.vue'
import PlaygroundLibraryPanel from './PlaygroundLibraryPanel.vue'
import PlaygroundModelPicker from './PlaygroundModelPicker.vue'
import PlaygroundOnboardingBanner from './PlaygroundOnboardingBanner.vue'
import PlaygroundParamsDrawer from './PlaygroundParamsDrawer.vue'
import PlaygroundSidebar from './PlaygroundSidebar.vue'
import '../playground.css'

const props = defineProps<{
  initialTab?: PlaygroundLabTab
  initialRailMode?: 'compose' | 'library'
  initialLibraryRef?: { tab: LibraryTab; id: string } | null
  openParamsOnMount?: boolean
}>()

const { t } = useI18n()
const router = useRouter()
const appStore = useAppStore()
const store = usePlaygroundStore()

const labTab = ref<PlaygroundLabTab>(props.initialTab ?? 'studio')
const railMode = ref<'compose' | 'library'>(props.initialRailMode ?? 'compose')
const railCollapsed = ref(false)
const historyOpen = ref(false)
const paramsOpen = ref(Boolean(props.openParamsOnMount))
const paramSlot = ref<'A' | 'B'>('A')
const exportModalOpen = ref(false)
const showSystemPromptInline = ref(false)
const draftInput = ref('')
const selectedPresetId = ref<string | null>(null)
const attachedLibrary = ref<PlaygroundAttachedLibraryItem | null>(null)
const pendingLibraryBlueprint = ref<LibraryTryoutBlueprint | null>(null)
const templateVars = reactive<Record<string, string>>({})

const studioLayout = ref<'split' | 'chat' | 'preview'>('split')
const activeArtifactId = ref<string | null>(null)
const arenaPreviewArtifact = ref<PlaygroundArtifact | null>(null)
const arenaVotes = reactive<Record<string, PlaygroundArenaVote>>({})

const activeSession = computed(() => store.activeSession)
const mode = computed(() => activeSession.value?.mode ?? 'single')

watch(
  () => activeSession.value?.mode,
  (nextMode) => {
    if (nextMode === 'compare' && labTab.value !== 'arena') {
      labTab.value = 'arena'
    } else if (nextMode === 'single' && labTab.value === 'arena') {
      labTab.value = 'studio'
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

const unitPricesA = computed(() =>
  resolveModelUnitPrices(activeGroupA.value, activeModelA.value)
)

const showQuickThinkingToggle = computed(() => {
  const caps = activeModelA.value?.capabilities
  return Boolean(caps?.supports_thinking && caps.thinking_mode !== 'deepseek_reasoner')
})

const arenaVote = computed<PlaygroundArenaVote>(() => {
  const sid = activeSession.value?.id
  return sid ? (arenaVotes[sid] ?? null) : null
})

const exportSlotConfig = computed(() => {
  const s = activeSession.value!
  if (labTab.value === 'arena' && arenaVote.value === 'B') {
    return s.slotB
  }
  return s.slotA
})

const exportGroupPlatform = computed(() => {
  return store.findGroup(exportSlotConfig.value.groupId)?.platform
})

const exportActiveKey = computed(() => {
  const kid = exportSlotConfig.value.apiKeyId
  return kid ? (store.keys.find((k) => k.id === kid) ?? null) : null
})

const railPresets = computed(() =>
  PLAYGROUND_PRESETS.filter((p) => p.labTab === 'studio').slice(0, 4)
)

const arenaPresets = computed(() =>
  PLAYGROUND_PRESETS.filter((p) => p.labTab === 'arena').slice(0, 2)
)

const detectedVariables = computed(() =>
  extractTemplateVariables(draftInput.value)
)

const resolvedPromptDraft = computed(() =>
  interpolateTemplate(draftInput.value, templateVars)
)

const sessionArtifacts = computed<PlaygroundArtifact[]>(() => {
  const msgs = activeSession.value?.messagesA ?? []
  const list: PlaygroundArtifact[] = []
  for (const m of msgs) {
    if (m.role !== 'assistant' || !m.content) continue
    list.push(...extractArtifactsFromMarkdown(m.content, m.id))
  }
  return list
})

// Auto-focus latest live-renderable or JSON artifact as it streams in Studio mode
watch(
  () => sessionArtifacts.value.length,
  (nextLen, prevLen) => {
    if (nextLen > (prevLen ?? 0)) {
      const newest = sessionArtifacts.value[nextLen - 1]
      if (newest) {
        activeArtifactId.value = newest.id
        if (
          labTab.value === 'studio' &&
          studioLayout.value === 'chat' &&
          (isLiveRenderableArtifact(newest) || newest.kind === 'json')
        ) {
          studioLayout.value = 'split'
        }
      }
    } else if (nextLen === 0) {
      activeArtifactId.value = null
    }
  }
)

const latestMetricsA = computed(() => {
  const msgs = activeSession.value?.messagesA ?? []
  for (let i = msgs.length - 1; i >= 0; i -= 1) {
    if (msgs[i].role === 'assistant' && msgs[i].metrics) return msgs[i].metrics!
  }
  return null
})

const latestMetricsB = computed(() => {
  const msgs = activeSession.value?.messagesB ?? []
  for (let i = msgs.length - 1; i >= 0; i -= 1) {
    if (msgs[i].role === 'assistant' && msgs[i].metrics) return msgs[i].metrics!
  }
  return null
})

const missingKeySlot = computed<'A' | 'B' | null>(() => {
  const s = activeSession.value
  if (!s) return null
  if (s.slotA.groupId && !store.isGroupManagedWallet(s.slotA.groupId) && !s.slotA.apiKeyId) {
    return 'A'
  }
  if (
    s.mode === 'compare' &&
    s.slotB.groupId &&
    !store.isGroupManagedWallet(s.slotB.groupId) &&
    !s.slotB.apiKeyId
  ) {
    return 'B'
  }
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
  if (!s || !resolvedPromptDraft.value.trim() || store.isRunning) return false
  const slotAReady =
    Boolean(s.slotA.groupId && s.slotA.modelName) &&
    (store.isGroupManagedWallet(s.slotA.groupId) || Boolean(s.slotA.apiKeyId))
  if (!slotAReady) return false
  if (s.mode === 'compare') {
    const slotBReady =
      Boolean(s.slotB.groupId && s.slotB.modelName) &&
      (store.isGroupManagedWallet(s.slotB.groupId) || Boolean(s.slotB.apiKeyId))
    if (!slotBReady) return false
  }
  return true
})

const lastUserPromptText = computed(() => {
  const msgs = activeSession.value?.messagesA ?? []
  const last = [...msgs].reverse().find((m) => m.role === 'user')
  return last?.content || resolvedPromptDraft.value || ''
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

function switchLabTab(nextTab: PlaygroundLabTab) {
  if (store.isRunning) return
  labTab.value = nextTab
  arenaPreviewArtifact.value = null
  if (nextTab === 'arena') {
    store.setMode('compare')
  } else {
    store.setMode('single')
  }
}

function openLibraryRail() {
  railCollapsed.value = false
  railMode.value = 'library'
}

function openLibraryFromArena() {
  if (store.isRunning) return
  switchLabTab('studio')
  railCollapsed.value = false
  railMode.value = 'library'
}

function applyBlueprintToActiveSession(blueprint: LibraryTryoutBlueprint) {
  attachedLibrary.value = blueprint.attached
  selectedPresetId.value = null
  for (const key of Object.keys(templateVars)) {
    delete templateVars[key]
  }
  for (const [k, v] of Object.entries(blueprint.defaultVars)) {
    templateVars[k] = v
  }
  draftInput.value = blueprint.prompt
  if (activeSession.value) {
    store.updateSlotParams('A', { systemPrompt: blueprint.systemPrompt })
    store.updateSlotParams('B', { systemPrompt: blueprint.systemPrompt })
    pendingLibraryBlueprint.value = null
  } else {
    pendingLibraryBlueprint.value = blueprint
  }
  railMode.value = 'compose'
  railCollapsed.value = false
  if (blueprint.attached.recommendsSandbox && studioLayout.value === 'chat') {
    studioLayout.value = 'split'
  }
}

async function handleApplyLibraryBlueprint(blueprint: LibraryTryoutBlueprint) {
  if (activeSession.value && activeSession.value.messagesA.length > 0) {
    await store.newSession(labTab.value === 'arena' ? 'compare' : 'single')
  }
  applyBlueprintToActiveSession(blueprint)
}

function clearAttachedLibrary() {
  attachedLibrary.value = null
  pendingLibraryBlueprint.value = null
  if (activeSession.value) {
    store.updateSlotParams('A', { systemPrompt: '' })
    store.updateSlotParams('B', { systemPrompt: '' })
  }
}

function handleDownstreamStudioHandoff(payload: {
  target: DownstreamStudioTarget
  content: string
}) {
  const staged = stagePlaygroundReplyHandoff({
    title: attachedLibrary.value?.title || activeSession.value?.title || t('playground.title'),
    content: payload.content,
    attachedLibrary: attachedLibrary.value,
  })
  void router.push({
    path: downstreamStudioRoute(payload.target),
    query: { from_library: staged.ref_id },
  })
}

function handleNewSession() {
  selectedPresetId.value = null
  attachedLibrary.value = null
  pendingLibraryBlueprint.value = null
  activeArtifactId.value = null
  arenaPreviewArtifact.value = null
  draftInput.value = ''
  store.newSession()
  if (labTab.value === 'arena') {
    store.setMode('compare')
  }
}

function swapArenaModels() {
  const s = activeSession.value
  if (!s || store.isRunning) return
  const prevA = { groupId: s.slotA.groupId, modelName: s.slotA.modelName }
  const prevB = { groupId: s.slotB.groupId, modelName: s.slotB.modelName }
  if (prevB.groupId !== null) {
    store.updateSlotGroup('A', prevB.groupId)
    if (prevB.modelName) store.updateSlotModel('A', prevB.modelName)
  }
  if (prevA.groupId !== null) {
    store.updateSlotGroup('B', prevA.groupId)
    if (prevA.modelName) store.updateSlotModel('B', prevA.modelName)
  }
}

function handleArenaVote(winner: PlaygroundArenaVote) {
  const sid = activeSession.value?.id
  if (!sid) return
  arenaVotes[sid] = winner
}

function handleKeepArenaWinner(slot: 'A' | 'B') {
  store.keepSlotAsSingle(slot)
  labTab.value = 'studio'
}

function handleOpenArtifact(artifact: PlaygroundArtifact) {
  activeArtifactId.value = artifact.id
  if (studioLayout.value === 'chat') {
    studioLayout.value = 'split'
  }
}

function handleOpenArenaArtifact(artifact: PlaygroundArtifact) {
  arenaPreviewArtifact.value = artifact
}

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
  selectedPresetId.value = preset.id
  attachedLibrary.value = null
  pendingLibraryBlueprint.value = null
  if (preset.labTab) {
    labTab.value = preset.labTab
  }
  for (const key of Object.keys(templateVars)) {
    delete templateVars[key]
  }
  if (preset.defaultVars) {
    for (const [k, v] of Object.entries(preset.defaultVars)) {
      templateVars[k] = v
    }
  }
  const prompt = await store.applyPreset(preset)
  draftInput.value = prompt
  railMode.value = 'compose'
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
  const text = resolvedPromptDraft.value.trim()
  draftInput.value = ''
  await store.sendPrompt(text)
}

// Apply staged Library handoff once activeSession becomes ready.
watch(
  () => activeSession.value?.id,
  (sid) => {
    if (sid && pendingLibraryBlueprint.value) {
      applyBlueprintToActiveSession(pendingLibraryBlueprint.value)
    }
  },
  { immediate: true }
)

onMounted(async () => {
  const staged = consumeLibraryWorkbenchHandoff()
  if (staged) {
    applyBlueprintToActiveSession(buildBlueprintFromStagedHandoff(staged))
  }
  if (props.initialLibraryRef) {
    try {
      const detail = await getLibraryItem(props.initialLibraryRef.id)
      applyBlueprintToActiveSession(buildLibraryTryoutBlueprint(detail))
    } catch {
      // Keep staged fallback if detail fetch fails
    }
  }
})

useLocaleChange(() => {
  void store.refreshCatalog().catch(() => {})
})
</script>
