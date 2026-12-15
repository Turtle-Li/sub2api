<template>
  <AppLayout>
    <div class="cli-studio mx-auto max-w-6xl pb-12">
      <!-- Editorial Hero Zone -->
      <section class="cli-hero" aria-labelledby="cli-handoff-title">
        <div class="cli-hero-meta-bar">
          <span class="cli-live-chip">
            <span class="cli-live-dot" aria-hidden="true" />
            <span>{{ t('cli.heroStatusBadge') }}</span>
          </span>
          <a href="#cli-devices-section" class="cli-device-anchor">
            <span class="cli-anchor-dot" :class="{ 'is-online': activeGrants.length > 0 }" aria-hidden="true" />
            <span>
              {{
                activeGrants.length > 0
                  ? t('cli.heroJumpDevices', { count: activeGrants.length })
                  : t('cli.heroNoDevices')
              }}
            </span>
          </a>
        </div>

        <!-- Floating Agent Ecosystem Dock -->
        <div class="cli-agent-dock" aria-hidden="true">
          <div class="cli-dock-chip">
            <svg viewBox="0 0 24 24" fill="none" class="h-5 w-5">
              <path
                d="M12 3l2.4 6.6L21 12l-6.6 2.4L12 21l-2.4-6.6L3 12l6.6-2.4L12 3z"
                stroke="#d97706"
                stroke-width="1.85"
                stroke-linejoin="round"
              />
            </svg>
          </div>
          <div class="cli-dock-chip">
            <svg viewBox="0 0 24 24" fill="none" class="h-5 w-5">
              <path
                d="M8 9l-3 3 3 3M16 9l3 3-3 3M13.5 6l-3 12"
                stroke="#3b82f6"
                stroke-width="1.85"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </div>
          <div class="cli-dock-chip is-center">
            <svg viewBox="0 0 24 24" fill="none" class="h-6 w-6">
              <path
                d="M4.5 17l6-5-6-5M12.5 18h7"
                stroke="#ffffff"
                stroke-width="2.2"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </div>
          <div class="cli-dock-chip">
            <svg viewBox="0 0 24 24" fill="none" class="h-5 w-5">
              <path
                d="M5.5 4.5l13 6.8-5.8 1.8L10.8 19 5.5 4.5z"
                stroke="currentColor"
                stroke-width="1.75"
                stroke-linejoin="round"
              />
            </svg>
          </div>
          <div class="cli-dock-chip">
            <svg viewBox="0 0 24 24" fill="none" class="h-5 w-5">
              <circle cx="12" cy="12" r="7" stroke="#10b981" stroke-width="1.8" />
              <circle cx="12" cy="12" r="2.3" fill="#10b981" />
            </svg>
          </div>
        </div>

        <h1 id="cli-handoff-title" class="cli-hero-title">
          {{ t('cli.handoffTitle') }}
        </h1>
        <p class="cli-hero-desc">
          {{ t('cli.handoffDescription') }}
        </p>
      </section>

      <!-- Dual Creative Launchpad Cards -->
      <section class="cli-dual-grid" aria-label="CLI launch options">
        <!-- Left Card: All-in-One Creative CLI -->
        <article class="cli-launch-card">
          <div class="cli-launch-head">
            <div class="cli-launch-title-group">
              <span class="cli-launch-icon" aria-hidden="true">
                <Icon name="terminal" size="sm" />
              </span>
              <h2 class="cli-launch-title">{{ t('cli.cardAllTitle') }}</h2>
            </div>
            <button
              data-testid="copy-cli-handoff"
              type="button"
              class="cli-cta-btn"
              :class="{ 'is-copied': copiedAll }"
              @click="handleCopyPrompt"
            >
              <Icon :name="copiedAll ? 'check' : 'clipboard'" size="xs" aria-hidden="true" />
              <span>{{ copiedAll ? t('cli.copiedForAI') : t('cli.copyForAI') }}</span>
            </button>
          </div>

          <div class="cli-launch-sub-row">
            <p class="cli-launch-sub">{{ t('cli.cardAllSub') }}</p>
            <span class="cli-card-badge is-emerald">{{ t('cli.cardAllBadge') }}</span>
          </div>

          <div class="cli-inset-panel">
            <ul class="cli-check-list">
              <li>
                <span class="cli-check-mark" aria-hidden="true">✓</span>
                <span>{{ t('cli.cardAllFeat1') }}</span>
              </li>
              <li>
                <span class="cli-check-mark" aria-hidden="true">✓</span>
                <span>{{ t('cli.cardAllFeat2') }}</span>
              </li>
              <li>
                <span class="cli-check-mark" aria-hidden="true">✓</span>
                <span>{{ t('cli.cardAllFeat3') }}</span>
              </li>
            </ul>
          </div>

          <div class="cli-inset-panel">
            <ul class="cli-check-list">
              <li>
                <span class="cli-check-mark" aria-hidden="true">✓</span>
                <span>{{ t('cli.cardAllFeat4') }}</span>
              </li>
              <li>
                <span class="cli-check-mark" aria-hidden="true">✓</span>
                <span>{{ t('cli.cardAllFeat5') }}</span>
              </li>
            </ul>
          </div>

          <p v-if="copyFallback" role="status" class="cli-copy-fallback">
            {{ t('cli.copyFallback') }}
          </p>

          <details class="cli-prompt-disclosure">
            <summary class="cli-prompt-disclosure-toggle">
              <span>{{ t('cli.viewFullPrompt') }}</span>
              <svg class="cli-disclosure-chevron h-3.5 w-3.5" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <path
                  d="M4.5 6.25L8 9.75L11.5 6.25"
                  stroke="currentColor"
                  stroke-width="1.5"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                />
              </svg>
            </summary>
            <p data-testid="cli-handoff-prompt" class="cli-prompt-code select-all">
              {{ handoffPrompt }}
            </p>
          </details>

          <div class="cli-launch-foot">
            <span>{{ t('cli.cardAllFoot') }}</span>
            <a
              data-testid="preview-cli-skill"
              :href="skillUrl"
              target="_blank"
              rel="noopener noreferrer"
              class="cli-guide-link"
            >
              <span>{{ t('cli.previewSkill') }}</span>
              <Icon name="externalLink" size="xs" aria-hidden="true" />
            </a>
          </div>
        </article>

        <!-- Right Card: Film & Canvas Workflow -->
        <article class="cli-launch-card">
          <div class="cli-launch-head">
            <div class="cli-launch-title-group">
              <span class="cli-launch-icon" aria-hidden="true">
                <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none">
                  <rect x="3" y="4" width="18" height="14" rx="2.5" stroke="currentColor" stroke-width="1.8" />
                  <path
                    d="M8 21h8M10 8.8l5 2.7-5 2.7V8.8z"
                    stroke="currentColor"
                    stroke-width="1.8"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                  />
                </svg>
              </span>
              <h2 class="cli-launch-title">{{ t('cli.cardStudioTitle') }}</h2>
            </div>
            <button
              data-testid="copy-cli-studio-handoff"
              type="button"
              class="cli-cta-btn"
              :class="{ 'is-copied': copiedStudio }"
              @click="handleCopyStudioPrompt"
            >
              <Icon :name="copiedStudio ? 'check' : 'clipboard'" size="xs" aria-hidden="true" />
              <span>{{ copiedStudio ? t('cli.copiedForAI') : t('cli.copyForAI') }}</span>
            </button>
          </div>

          <div class="cli-launch-sub-row">
            <p class="cli-launch-sub">{{ t('cli.cardStudioSub') }}</p>
            <span class="cli-card-badge is-sky">{{ t('cli.cardStudioBadge') }}</span>
          </div>

          <div class="cli-inset-panel">
            <ul class="cli-check-list">
              <li>
                <span class="cli-check-mark" aria-hidden="true">✓</span>
                <span>{{ t('cli.cardStudioFeat1') }}</span>
              </li>
              <li>
                <span class="cli-check-mark" aria-hidden="true">✓</span>
                <span>{{ t('cli.cardStudioFeat2') }}</span>
              </li>
              <li>
                <span class="cli-check-mark" aria-hidden="true">✓</span>
                <span>{{ t('cli.cardStudioFeat3') }}</span>
              </li>
            </ul>
          </div>

          <div class="cli-inset-panel">
            <ul class="cli-check-list">
              <li>
                <span class="cli-check-mark" aria-hidden="true">✓</span>
                <span>{{ t('cli.cardStudioFeat4') }}</span>
              </li>
              <li>
                <span class="cli-check-mark" aria-hidden="true">✓</span>
                <span>{{ t('cli.cardStudioFeat5') }}</span>
              </li>
            </ul>
          </div>

          <div class="cli-launch-foot">
            <span>{{ t('cli.cardStudioFoot') }}</span>
            <a :href="skillUrl" target="_blank" rel="noopener noreferrer" class="cli-guide-link">
              <span>{{ t('cli.previewSkill') }}</span>
              <Icon name="externalLink" size="xs" aria-hidden="true" />
            </a>
          </div>
        </article>
      </section>

      <!-- Cinematic 3-Card Peek Carousel Showcase -->
      <section class="cli-showcase" :aria-label="t('cli.showcaseAriaLabel')">
        <!-- Thumbnail Scene Selector Pills -->
        <div class="cli-scene-tabs" role="tablist" :aria-label="t('cli.showcaseAriaLabel')">
          <button
            v-for="(scene, idx) in showcaseScenes"
            :key="scene.key"
            type="button"
            role="tab"
            :aria-selected="activeSceneIndex === idx"
            :data-testid="`cli-scene-tab-${scene.key}`"
            class="cli-scene-pill"
            :class="{ 'is-active': activeSceneIndex === idx }"
            @click="selectScene(idx)"
          >
            <img :src="scene.image" alt="" class="cli-scene-thumb" loading="lazy" />
            <span>{{ t(scene.tabKey) }}</span>
          </button>
        </div>

        <!-- Horizontal Peek Carousel Stage -->
        <div
          class="cli-carousel-viewport"
          tabindex="0"
          @keydown.left.prevent="stepScene(-1)"
          @keydown.right.prevent="stepScene(1)"
          @pointerdown="onPointerDown"
          @pointerup="onPointerUp"
        >
          <button
            type="button"
            data-testid="cli-carousel-prev"
            class="cli-carousel-arrow is-prev"
            :aria-label="t('cli.showcasePrev')"
            @click="stepScene(-1)"
          >
            <svg class="h-5 w-5" viewBox="0 0 20 20" fill="none" aria-hidden="true">
              <path
                d="M12.5 5L7.5 10L12.5 15"
                stroke="currentColor"
                stroke-width="1.8"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </button>

          <div class="cli-carousel-track">
            <article
              v-for="(scene, idx) in showcaseScenes"
              :key="scene.key"
              :data-testid="`cli-scene-slide-${scene.key}`"
              :aria-hidden="activeSceneIndex !== idx"
              class="cli-slide-card"
              :class="slidePositionClass(idx)"
              @click="handleSlideClick(idx)"
            >
              <img :src="scene.image" :alt="t(scene.titleKey)" class="cli-slide-bg" loading="eager" />
              <div class="cli-slide-scrim" aria-hidden="true" />

              <div class="cli-slide-content">
                <div class="cli-slide-top">
                  <span class="cli-slide-kicker">{{ t(scene.kickerKey) }}</span>
                  <h3 class="cli-slide-title">{{ t(scene.titleKey) }}</h3>
                  <p class="cli-slide-prompt">
                    <span class="cli-slide-mention">@Agent</span>
                    {{ t(scene.promptKey) }}
                  </p>
                </div>

                <div class="cli-slide-footer">
                  <div class="cli-slide-actions">
                    <button
                      :data-testid="`cli-scene-start-${scene.key}`"
                      type="button"
                      class="cli-stage-btn-primary"
                      :tabindex="activeSceneIndex === idx ? 0 : -1"
                      @click.stop="handleCopySceneTask(scene)"
                    >
                      {{
                        copiedSceneKey === `${scene.key}:task`
                          ? t('cli.showcaseCopiedTask')
                          : t('cli.showcaseQuickStart')
                      }}
                    </button>
                    <button
                      :data-testid="`cli-scene-copy-${scene.key}`"
                      type="button"
                      class="cli-stage-btn-ghost"
                      :tabindex="activeSceneIndex === idx ? 0 : -1"
                      @click.stop="handleCopyScenePrompt(scene)"
                    >
                      {{
                        copiedSceneKey === `${scene.key}:prompt`
                          ? t('cli.showcaseCopiedPrompt')
                          : t('cli.showcaseCopyPrompt')
                      }}
                    </button>
                  </div>

                  <div class="cli-slide-price-tag">
                    <span class="cli-price-model">{{ t(scene.modelKey) }}</span>
                    <strong class="cli-price-value">{{ t(scene.priceKey) }}</strong>
                  </div>
                </div>
              </div>
            </article>
          </div>

          <button
            type="button"
            data-testid="cli-carousel-next"
            class="cli-carousel-arrow is-next"
            :aria-label="t('cli.showcaseNext')"
            @click="stepScene(1)"
          >
            <svg class="h-5 w-5" viewBox="0 0 20 20" fill="none" aria-hidden="true">
              <path
                d="M7.5 5L12.5 10L7.5 15"
                stroke="currentColor"
                stroke-width="1.8"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </button>
        </div>

        <!-- Minimal Carousel Dots -->
        <div class="cli-carousel-dots" aria-hidden="true">
          <button
            v-for="(scene, idx) in showcaseScenes"
            :key="scene.key"
            type="button"
            class="cli-dot-bar"
            :class="{ 'is-active': activeSceneIndex === idx }"
            @click="selectScene(idx)"
          />
        </div>
      </section>

      <!-- Why Use CLI: 3-Column Calm Value Grid -->
      <section class="cli-why-section" aria-labelledby="cli-why-title">
        <h2 id="cli-why-title" class="cli-why-title">{{ t('cli.whyTitle') }}</h2>
        <div class="cli-why-grid">
          <article class="cli-why-card">
            <h3>{{ t('cli.why1Title') }}</h3>
            <p>{{ t('cli.why1Desc') }}</p>
          </article>
          <article class="cli-why-card">
            <h3>{{ t('cli.why2Title') }}</h3>
            <p>{{ t('cli.why2Desc') }}</p>
          </article>
          <article class="cli-why-card">
            <h3>{{ t('cli.why3Title') }}</h3>
            <p>{{ t('cli.why3Desc') }}</p>
          </article>
        </div>
      </section>

      <!-- Quiet Authorized Devices Management & Optional Manual Install -->
      <section id="cli-devices-section" class="cli-devices-card" aria-labelledby="cli-grants-title">
        <div class="cli-devices-head">
          <div class="min-w-0">
            <div class="cli-devices-title-row">
              <h2 id="cli-grants-title" class="cli-section-title">
                {{ t('cli.grantsTitle') }}
              </h2>
              <span v-if="!loading && activeGrants.length > 0" class="cli-count-pill">
                <span class="cli-status-dot is-active" aria-hidden="true" />
                <span>{{ t('cli.activeDeviceCount', { count: activeGrants.length }) }}</span>
              </span>
            </div>
            <p class="cli-section-desc">
              {{ t('cli.grantsDescription') }}
            </p>
          </div>
          <div class="cli-devices-head-actions">
            <button
              type="button"
              class="cli-secondary-btn"
              @click="manualInstallOpen = !manualInstallOpen"
            >
              <span>{{ t('cli.manualInstallToggle') }}</span>
              <svg
                class="h-3.5 w-3.5 transition-transform duration-150"
                :class="{ 'rotate-180': manualInstallOpen }"
                viewBox="0 0 16 16"
                fill="none"
                aria-hidden="true"
              >
                <path
                  d="M4.5 6.25L8 9.75L11.5 6.25"
                  stroke="currentColor"
                  stroke-width="1.5"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                />
              </svg>
            </button>
            <button
              data-testid="refresh-cli-grants"
              type="button"
              class="cli-secondary-btn"
              :disabled="loading || revoking"
              @click="loadGrants"
            >
              <svg
                class="h-3.5 w-3.5"
                :class="{ 'animate-spin': loading }"
                viewBox="0 0 16 16"
                fill="none"
                aria-hidden="true"
              >
                <path
                  d="M13.25 8A5.25 5.25 0 1 1 11.71 4.29M13.25 2.75v2.75H10.5"
                  stroke="currentColor"
                  stroke-width="1.5"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                />
              </svg>
              <span>{{ t('common.refresh') }}</span>
            </button>
          </div>
        </div>

        <!-- Optional Manual Install Drawer (Collapsed by default for clean UX) -->
        <div v-if="manualInstallOpen" class="cli-manual-drawer">
          <div class="cli-manual-head">
            <p class="cli-manual-hint">{{ t('cli.manualInstallHint') }}</p>
            <div class="cli-os-tabs">
              <button
                type="button"
                class="cli-os-tab"
                :class="{ 'is-active': installOS === 'unix' }"
                @click="installOS = 'unix'"
              >
                macOS / Linux
              </button>
              <button
                type="button"
                class="cli-os-tab"
                :class="{ 'is-active': installOS === 'win' }"
                @click="installOS = 'win'"
              >
                Windows
              </button>
            </div>
          </div>
          <div class="cli-manual-cmd-row">
            <code class="cli-manual-code">{{ manualInstallCmd }}</code>
            <button type="button" class="cli-secondary-btn shrink-0" @click="handleCopyManualInstall">
              <Icon :name="copiedInstall ? 'check' : 'clipboard'" size="xs" aria-hidden="true" />
              <span>{{ copiedInstall ? t('cli.manualInstallCopied') : t('common.copy') }}</span>
            </button>
          </div>
        </div>

        <div class="cli-devices-body" :aria-busy="loading">
          <div v-if="loadError" role="alert" class="cli-error-banner">
            <svg class="h-4 w-4 shrink-0" viewBox="0 0 20 20" fill="none" aria-hidden="true">
              <path
                d="M10 6.5V10.5M10 13.5H10.01M18 10A8 8 0 1 1 2 10a8 8 0 0 1 16 0Z"
                stroke="currentColor"
                stroke-width="1.6"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
            <span>{{ loadError }}</span>
          </div>

          <div v-else-if="loading" role="status" class="cli-skeleton-list" :aria-label="t('cli.loading')">
            <div v-for="idx in 2" :key="idx" class="cli-skeleton-row">
              <div class="cli-skeleton-avatar" />
              <div class="min-w-0 flex-1 space-y-2">
                <div class="cli-skeleton-bar w-40" />
                <div class="cli-skeleton-bar w-64 opacity-70" />
              </div>
              <div class="cli-skeleton-action" />
            </div>
          </div>

          <div v-else-if="grants.length === 0" class="cli-empty-state">
            <div class="cli-empty-icon" aria-hidden="true">
              <Icon name="terminal" size="md" />
            </div>
            <p class="cli-empty-title">{{ t('cli.empty') }}</p>
            <p class="cli-empty-hint">{{ t('cli.emptyHint') }}</p>
          </div>

          <template v-else>
            <ul v-if="primaryGrants.length > 0" class="cli-grant-list">
              <li
                v-for="grant in primaryGrants"
                :key="grant.id"
                class="cli-grant-row"
                :class="{ 'is-inactive': !isActive(grant) }"
                :data-grant-id="grant.id"
              >
                <div class="cli-grant-main">
                  <div class="cli-device-avatar" :class="{ 'is-active': isActive(grant) }" aria-hidden="true">
                    <svg class="h-4 w-4" viewBox="0 0 20 20" fill="none">
                      <rect x="2.75" y="4" width="14.5" height="10" rx="2" stroke="currentColor" stroke-width="1.5" />
                      <path d="M6.5 16.5H13.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                    </svg>
                  </div>
                  <div class="min-w-0 flex-1">
                    <div class="cli-grant-headline">
                      <span class="cli-grant-name">
                        {{ grant.device_name || grant.client_name }}
                      </span>
                      <span class="cli-status-badge" :class="statusClass(grant)">
                        <span class="cli-status-dot" :class="statusClass(grant)" aria-hidden="true" />
                        <span>{{ grantStatus(grant) }}</span>
                      </span>
                    </div>
                    <div class="cli-grant-meta">
                      <span>
                        {{
                          grant.last_used_at
                            ? t('cli.lastUsedAt', { date: formatDate(grant.last_used_at) })
                            : t('cli.neverUsed')
                        }}
                      </span>
                      <span class="cli-meta-sep" aria-hidden="true">·</span>
                      <span>{{ t('cli.createdAt', { date: formatDate(grant.created_at) }) }}</span>
                      <span class="cli-meta-sep" aria-hidden="true">·</span>
                      <span>{{ t('cli.expiresAt', { date: formatDate(grant.expires_at) }) }}</span>
                    </div>
                  </div>
                </div>

                <button
                  v-if="!grant.revoked_at"
                  type="button"
                  class="cli-revoke-btn"
                  :aria-label="`${t('cli.revoke')} ${grant.device_name || grant.client_name}`"
                  @click="revokeTarget = grant"
                >
                  {{ t('cli.revoke') }}
                </button>
              </li>
            </ul>

            <details v-if="collapsedHistoryGrants.length > 0" class="cli-history-details" data-testid="cli-history-grants">
              <summary class="cli-history-summary">
                <span>{{ t('cli.historyDevicesSummary', { count: collapsedHistoryGrants.length }) }}</span>
                <svg class="cli-history-chevron h-3.5 w-3.5" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                  <path
                    d="M4.5 6.25L8 9.75L11.5 6.25"
                    stroke="currentColor"
                    stroke-width="1.5"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                  />
                </svg>
              </summary>
              <ul class="cli-grant-list is-history">
                <li
                  v-for="grant in collapsedHistoryGrants"
                  :key="grant.id"
                  class="cli-grant-row is-inactive"
                  :data-grant-id="grant.id"
                >
                  <div class="cli-grant-main">
                    <div class="cli-device-avatar" aria-hidden="true">
                      <svg class="h-4 w-4" viewBox="0 0 20 20" fill="none">
                        <rect x="2.75" y="4" width="14.5" height="10" rx="2" stroke="currentColor" stroke-width="1.5" />
                        <path d="M6.5 16.5H13.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
                      </svg>
                    </div>
                    <div class="min-w-0 flex-1">
                      <div class="cli-grant-headline">
                        <span class="cli-grant-name">
                          {{ grant.device_name || grant.client_name }}
                        </span>
                        <span class="cli-status-badge" :class="statusClass(grant)">
                          <span class="cli-status-dot" :class="statusClass(grant)" aria-hidden="true" />
                          <span>{{ grantStatus(grant) }}</span>
                        </span>
                      </div>
                      <div class="cli-grant-meta">
                        <span>
                          {{
                            grant.last_used_at
                              ? t('cli.lastUsedAt', { date: formatDate(grant.last_used_at) })
                              : t('cli.neverUsed')
                          }}
                        </span>
                        <span class="cli-meta-sep" aria-hidden="true">·</span>
                        <span>{{ t('cli.createdAt', { date: formatDate(grant.created_at) }) }}</span>
                        <span class="cli-meta-sep" aria-hidden="true">·</span>
                        <span>{{ t('cli.expiresAt', { date: formatDate(grant.expires_at) }) }}</span>
                      </div>
                    </div>
                  </div>
                </li>
              </ul>
            </details>
          </template>
        </div>

        <p class="cli-security-footnote">{{ t('cli.noKeyNote') }}</p>
      </section>
    </div>

    <BaseDialog
      :show="!!revokeTarget"
      :title="t('cli.revokeTitle')"
      width="narrow"
      :close-on-escape="!revoking"
      :show-close-button="!revoking"
      @close="closeRevoke"
    >
      <p class="text-sm leading-relaxed text-gray-600 dark:text-gray-300">
        {{ t('cli.revokeConfirm', { name: revokeTarget?.device_name || revokeTarget?.client_name || '' }) }}
      </p>
      <p v-if="revokeError" role="alert" class="mt-3 text-sm text-red-600 dark:text-red-400">{{ revokeError }}</p>
      <template #footer>
        <div class="flex justify-end gap-3">
          <button type="button" class="btn btn-secondary" :disabled="revoking" @click="closeRevoke">
            {{ t('common.cancel') }}
          </button>
          <button
            data-testid="confirm-revoke"
            type="button"
            class="btn btn-danger"
            :disabled="revoking || loading"
            @click="revokeGrant"
          >
            {{ revoking ? t('common.processing') : t('cli.revoke') }}
          </button>
        </div>
      </template>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { cliAPI, type CLIGrant } from '@/api/cli'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { Icon } from '@/components/icons'
import AppLayout from '@/components/layout/AppLayout.vue'
import { useClipboard } from '@/composables/useClipboard'
import { useAppStore } from '@/stores/app'
import { buildCLIAgentPrompt, getCLISkillUrl } from '@/utils/cliBootstrap'
import { formatDate } from '@/utils/format'

interface ShowcaseScene {
  key: 'video' | 'image' | 'audio' | 'canvas'
  image: string
  tabKey: string
  kickerKey: string
  titleKey: string
  promptKey: string
  modelKey: string
  priceKey: string
}

const showcaseScenes: ShowcaseScene[] = [
  {
    key: 'video',
    image: '/cli-showcase/scene-video.webp',
    tabKey: 'cli.sceneVideoTab',
    kickerKey: 'cli.sceneVideoKicker',
    titleKey: 'cli.sceneVideoTitle',
    promptKey: 'cli.sceneVideoPrompt',
    modelKey: 'cli.sceneVideoModel',
    priceKey: 'cli.sceneVideoPrice'
  },
  {
    key: 'image',
    image: '/cli-showcase/scene-image.webp',
    tabKey: 'cli.sceneImageTab',
    kickerKey: 'cli.sceneImageKicker',
    titleKey: 'cli.sceneImageTitle',
    promptKey: 'cli.sceneImagePrompt',
    modelKey: 'cli.sceneImageModel',
    priceKey: 'cli.sceneImagePrice'
  },
  {
    key: 'audio',
    image: '/cli-showcase/scene-audio.webp',
    tabKey: 'cli.sceneAudioTab',
    kickerKey: 'cli.sceneAudioKicker',
    titleKey: 'cli.sceneAudioTitle',
    promptKey: 'cli.sceneAudioPrompt',
    modelKey: 'cli.sceneAudioModel',
    priceKey: 'cli.sceneAudioPrice'
  },
  {
    key: 'canvas',
    image: '/cli-showcase/scene-canvas.webp',
    tabKey: 'cli.sceneCanvasTab',
    kickerKey: 'cli.sceneCanvasKicker',
    titleKey: 'cli.sceneCanvasTitle',
    promptKey: 'cli.sceneCanvasPrompt',
    modelKey: 'cli.sceneCanvasModel',
    priceKey: 'cli.sceneCanvasPrice'
  }
]

const { t, locale } = useI18n()
const appStore = useAppStore()
const { copyToClipboard } = useClipboard()

const grants = ref<CLIGrant[]>([])
const loading = ref(false)
const loadError = ref('')
const revokeTarget = ref<CLIGrant | null>(null)
const revoking = ref(false)
const revokeError = ref('')
const copyFallback = ref(false)
const copiedAll = ref(false)
const copiedStudio = ref(false)
const copiedInstall = ref(false)
const copiedSceneKey = ref('')
const activeSceneIndex = ref(0)
const manualInstallOpen = ref(false)
const installOS = ref<'unix' | 'win'>('unix')

let pointerStartX: number | null = null
let unmounted = false
const activeTimers: number[] = []

const skillUrl = computed(() => getCLISkillUrl())
const baseOrigin = computed(() => {
  const url = skillUrl.value
  return url.endsWith('/cli/skill.md') ? url.slice(0, -'/cli/skill.md'.length) : ''
})
const handoffPrompt = computed(() =>
  buildCLIAgentPrompt(skillUrl.value, { locale: locale.value, focus: 'all' })
)
const studioHandoffPrompt = computed(() => `${handoffPrompt.value}\n${t('cli.studioPromptSuffix')}`)
const manualInstallCmd = computed(() => {
  const base = baseOrigin.value || 'https://www.turtleligpt.com'
  return installOS.value === 'unix'
    ? `curl -fsSL ${base}/cli/install.sh | sh`
    : `irm ${base}/cli/install.ps1 | iex`
})

const activeGrants = computed(() => grants.value.filter(grant => isActive(grant)))
const inactiveGrants = computed(() => grants.value.filter(grant => !isActive(grant)))
const primaryGrants = computed(() =>
  activeGrants.value.length > 0 ? activeGrants.value : inactiveGrants.value
)
const collapsedHistoryGrants = computed(() =>
  activeGrants.value.length > 0 ? inactiveGrants.value : []
)

function scheduleReset(fn: () => void, ms = 1800): void {
  const id = window.setTimeout(() => {
    if (!unmounted) fn()
  }, ms)
  activeTimers.push(id)
}

function selectScene(index: number): void {
  const total = showcaseScenes.length
  activeSceneIndex.value = ((index % total) + total) % total
}

function stepScene(delta: number): void {
  selectScene(activeSceneIndex.value + delta)
}

function relativeOffset(index: number): number {
  const total = showcaseScenes.length
  let diff = (index - activeSceneIndex.value + total) % total
  if (diff > total / 2) diff -= total
  return diff
}

function slidePositionClass(index: number): string {
  const offset = relativeOffset(index)
  if (offset === 0) return 'is-active'
  if (offset === -1) return 'is-prev'
  if (offset === 1) return 'is-next'
  return 'is-hidden'
}

function handleSlideClick(index: number): void {
  if (index !== activeSceneIndex.value) {
    selectScene(index)
  }
}

function onPointerDown(event: PointerEvent): void {
  pointerStartX = event.clientX
}

function onPointerUp(event: PointerEvent): void {
  if (pointerStartX === null) return
  const deltaX = event.clientX - pointerStartX
  pointerStartX = null
  if (Math.abs(deltaX) > 48) {
    stepScene(deltaX < 0 ? 1 : -1)
  }
}

async function handleCopyPrompt(): Promise<void> {
  const ok = await copyToClipboard(handoffPrompt.value, t('cli.copiedForAI'))
  copyFallback.value = !ok
  if (ok) {
    copiedAll.value = true
    scheduleReset(() => {
      copiedAll.value = false
    })
  }
}

async function handleCopyStudioPrompt(): Promise<void> {
  const ok = await copyToClipboard(studioHandoffPrompt.value, t('cli.copiedForAI'))
  copyFallback.value = !ok
  if (ok) {
    copiedStudio.value = true
    scheduleReset(() => {
      copiedStudio.value = false
    })
  }
}

async function handleCopySceneTask(scene: ShowcaseScene): Promise<void> {
  const fullTask = `${handoffPrompt.value}\n\n${t(scene.promptKey)}`
  const ok = await copyToClipboard(fullTask, t('cli.showcaseCopiedTask'))
  if (ok) {
    const token = `${scene.key}:task`
    copiedSceneKey.value = token
    scheduleReset(() => {
      if (copiedSceneKey.value === token) copiedSceneKey.value = ''
    })
  }
}

async function handleCopyScenePrompt(scene: ShowcaseScene): Promise<void> {
  const ok = await copyToClipboard(t(scene.promptKey), t('cli.showcaseCopiedPrompt'))
  if (ok) {
    const token = `${scene.key}:prompt`
    copiedSceneKey.value = token
    scheduleReset(() => {
      if (copiedSceneKey.value === token) copiedSceneKey.value = ''
    })
  }
}

async function handleCopyManualInstall(): Promise<void> {
  const ok = await copyToClipboard(manualInstallCmd.value, t('cli.manualInstallCopied'))
  if (ok) {
    copiedInstall.value = true
    scheduleReset(() => {
      copiedInstall.value = false
    })
  }
}

function errorMessage(error: unknown, fallback: string): string {
  const message = (error as { message?: unknown } | null)?.message
  return typeof message === 'string' && message ? message : fallback
}

function isActive(grant: CLIGrant): boolean {
  return !grant.revoked_at && !grant.invalidated && new Date(grant.expires_at).getTime() > Date.now()
}

function grantStatus(grant: CLIGrant): string {
  if (grant.revoked_at) return t('cli.revoked')
  if (grant.invalidated) return t('cli.invalidated')
  if (new Date(grant.expires_at).getTime() <= Date.now()) return t('cli.expired')
  return t('cli.active')
}

function statusClass(grant: CLIGrant): string {
  if (grant.revoked_at) return 'is-revoked'
  if (grant.invalidated || new Date(grant.expires_at).getTime() <= Date.now()) return 'is-muted'
  return 'is-active'
}

async function loadGrants(): Promise<void> {
  loading.value = true
  loadError.value = ''
  try {
    const res = await cliAPI.listGrants()
    if (!unmounted) grants.value = Array.isArray(res) ? res : []
  } catch (error) {
    if (!unmounted) loadError.value = errorMessage(error, t('cli.loadFailed'))
  } finally {
    if (!unmounted) loading.value = false
  }
}

function closeRevoke(): void {
  if (revoking.value) return
  revokeTarget.value = null
  revokeError.value = ''
}

async function revokeGrant(): Promise<void> {
  const target = revokeTarget.value
  if (!target || revoking.value) return
  revoking.value = true
  revokeError.value = ''
  try {
    await cliAPI.revokeGrant(target.id)
    if (unmounted) return
    revokeTarget.value = null
    appStore.showSuccess(t('cli.revokeSuccess'))
    await loadGrants()
  } catch (error) {
    if (!unmounted) revokeError.value = errorMessage(error, t('cli.revokeFailed'))
  } finally {
    if (!unmounted) revoking.value = false
  }
}

onMounted(() => {
  void loadGrants()
})

onBeforeUnmount(() => {
  unmounted = true
  activeTimers.forEach(id => window.clearTimeout(id))
})
</script>

<style scoped>
.cli-studio {
  --cli-canvas: #f6f7f9;
  --cli-dot: rgba(15, 23, 42, 0.065);
  --cli-card: #ffffff;
  --cli-inset: #f4f6f9;
  --cli-inset-hover: #ebeff5;
  --cli-border: rgba(15, 23, 42, 0.08);
  --cli-border-strong: rgba(15, 23, 42, 0.14);
  --cli-text: #111318;
  --cli-text-secondary: #525b6e;
  --cli-text-muted: #7b8496;
  --cli-cta-bg: #111318;
  --cli-cta-fg: #ffffff;
  --cli-cta-hover: #262b36;
  --cli-ghost: rgba(15, 23, 42, 0.045);
  --cli-ghost-hover: rgba(15, 23, 42, 0.085);
  --cli-accent: #059669;
  --cli-accent-soft: rgba(5, 150, 105, 0.1);
  --cli-sky-soft: rgba(2, 132, 199, 0.1);
  --cli-sky-fg: #0369a1;
  --cli-shadow: 0 12px 30px -18px rgba(15, 23, 42, 0.14), 0 1px 2px rgba(15, 23, 42, 0.04);
  --cli-dock-bg: #ffffff;
  --cli-dock-shadow: 0 10px 22px -10px rgba(15, 23, 42, 0.18), 0 1px 3px rgba(15, 23, 42, 0.06);
  --cli-hero-glow: radial-gradient(620px 240px at 50% 0%, rgba(16, 185, 129, 0.11), rgba(14, 165, 233, 0.045) 48%, transparent 78%);
  display: flex;
  flex-direction: column;
  gap: 28px;
  color: var(--cli-text);
}

.dark .cli-studio {
  --cli-canvas: #131620;
  --cli-dot: rgba(255, 255, 255, 0.065);
  --cli-card: rgba(27, 32, 46, 0.90);
  --cli-inset: rgba(255, 255, 255, 0.048);
  --cli-inset-hover: rgba(255, 255, 255, 0.085);
  --cli-border: rgba(255, 255, 255, 0.10);
  --cli-border-strong: rgba(255, 255, 255, 0.18);
  --cli-text: #f5f7fb;
  --cli-text-secondary: #b2b9c9;
  --cli-text-muted: #858ea3;
  --cli-cta-bg: #ffffff;
  --cli-cta-fg: #11141d;
  --cli-cta-hover: #e7ebf0;
  --cli-ghost: rgba(255, 255, 255, 0.065);
  --cli-ghost-hover: rgba(255, 255, 255, 0.12);
  --cli-accent: #a78bfa;
  --cli-accent-soft: rgba(139, 92, 246, 0.18);
  --cli-sky-soft: rgba(56, 189, 248, 0.16);
  --cli-sky-fg: #7dd3fc;
  --cli-shadow: 0 22px 44px -26px rgba(0, 0, 0, 0.55);
  --cli-dock-bg: #222738;
  --cli-dock-shadow: 0 12px 24px -10px rgba(0, 0, 0, 0.45);
  --cli-hero-glow: radial-gradient(680px 280px at 50% 0%, rgba(139, 92, 246, 0.22), rgba(56, 189, 248, 0.11) 50%, transparent 78%);
}

/* Editorial Hero */
.cli-hero {
  position: relative;
  border-radius: 22px;
  border: 1px solid var(--cli-border);
  background-color: var(--cli-card);
  background-image: var(--cli-hero-glow), radial-gradient(var(--cli-dot) 1px, transparent 1px);
  background-size: 100% 100%, 24px 24px;
  padding: 20px 28px 36px;
  text-align: center;
  box-shadow: var(--cli-shadow);
}

.cli-hero-meta-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 18px;
}

.cli-live-chip,
.cli-device-anchor {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  padding: 5px 12px;
  border-radius: 999px;
  border: 1px solid var(--cli-border);
  background: var(--cli-ghost);
  color: var(--cli-text-secondary);
  font-size: 12px;
  font-weight: 550;
  text-decoration: none;
  transition: background 0.15s ease, color 0.15s ease;
}

.cli-device-anchor:hover {
  background: var(--cli-ghost-hover);
  color: var(--cli-text);
}

.cli-live-dot,
.cli-anchor-dot {
  width: 7px;
  height: 7px;
  border-radius: 999px;
  background: var(--cli-text-muted);
}

.cli-live-dot,
.cli-anchor-dot.is-online {
  background: var(--cli-accent);
  box-shadow: 0 0 8px rgba(16, 185, 129, 0.45);
}

.cli-agent-dock {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  margin-bottom: 20px;
}

.cli-dock-chip {
  width: 44px;
  height: 44px;
  border-radius: 13px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: var(--cli-dock-bg);
  border: 1px solid var(--cli-border-strong);
  box-shadow: var(--cli-dock-shadow);
  color: var(--cli-text-secondary);
  margin: 0 -4px;
  position: relative;
}

.cli-dock-chip:nth-child(1) { transform: rotate(-7deg) translateY(3px); z-index: 1; }
.cli-dock-chip:nth-child(2) { transform: rotate(-3.5deg) translateY(1px); z-index: 2; }
.cli-dock-chip.is-center {
  width: 58px;
  height: 58px;
  border-radius: 17px;
  margin: 0 -2px;
  z-index: 5;
  background: linear-gradient(145deg, #10b981 0%, #0ea5e9 100%);
  border: 1px solid rgba(255, 255, 255, 0.42);
  box-shadow: 0 14px 30px -8px rgba(16, 185, 129, 0.48);
}
.cli-dock-chip:nth-child(4) { transform: rotate(3.5deg) translateY(1px); z-index: 2; }
.cli-dock-chip:nth-child(5) { transform: rotate(7deg) translateY(3px); z-index: 1; }

.cli-hero-title {
  margin: 0;
  font-size: clamp(24px, 3vw, 34px);
  line-height: 1.22;
  font-weight: 700;
  letter-spacing: -0.025em;
  color: var(--cli-text);
}

.cli-hero-desc {
  margin: 10px auto 0;
  max-width: 600px;
  font-size: 14.5px;
  line-height: 1.6;
  color: var(--cli-text-secondary);
}

/* Dual Launchpad Grid */
.cli-dual-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 18px;
}

@media (max-width: 820px) {
  .cli-dual-grid {
    grid-template-columns: 1fr;
  }
}

.cli-launch-card {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding: 22px;
  border-radius: 18px;
  border: 1px solid var(--cli-border);
  background: var(--cli-card);
  box-shadow: var(--cli-shadow);
}

.cli-launch-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.cli-launch-title-group {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.cli-launch-icon {
  width: 34px;
  height: 34px;
  border-radius: 10px;
  border: 1px solid var(--cli-border);
  background: var(--cli-inset);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--cli-text);
  flex-shrink: 0;
}

.cli-launch-title {
  margin: 0;
  font-size: 17px;
  font-weight: 650;
  letter-spacing: -0.015em;
  color: var(--cli-text);
}

.cli-cta-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 9px 16px;
  border-radius: 10px;
  border: none;
  background: var(--cli-cta-bg);
  color: var(--cli-cta-fg);
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  white-space: nowrap;
  transition: transform 0.14s ease, background 0.16s ease;
}

.cli-cta-btn:hover {
  background: var(--cli-cta-hover);
  transform: translateY(-1px);
}

.cli-cta-btn.is-copied {
  background: #10b981;
  color: #ffffff;
}

.cli-launch-sub-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}

.cli-launch-sub {
  margin: 0;
  font-size: 13px;
  color: var(--cli-text-secondary);
}

.cli-card-badge {
  font-size: 11.5px;
  font-weight: 600;
  padding: 3px 9px;
  border-radius: 7px;
  white-space: nowrap;
}

.cli-card-badge.is-emerald {
  background: var(--cli-accent-soft);
  color: var(--cli-accent);
}

.cli-card-badge.is-sky {
  background: var(--cli-sky-soft);
  color: var(--cli-sky-fg);
}

.cli-inset-panel {
  border-radius: 13px;
  border: 1px solid var(--cli-border);
  background: var(--cli-inset);
  padding: 14px 16px;
}

.cli-check-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 9px;
}

.cli-check-list li {
  display: flex;
  align-items: flex-start;
  gap: 9px;
  font-size: 13.5px;
  line-height: 1.5;
  color: var(--cli-text);
}

.cli-check-mark {
  color: var(--cli-accent);
  font-weight: 700;
  flex-shrink: 0;
}

.cli-copy-fallback {
  margin: 0;
  font-size: 12.5px;
  color: #d97706;
}

.cli-prompt-disclosure {
  border-radius: 10px;
  border: 1px dashed var(--cli-border-strong);
  background: var(--cli-ghost);
  padding: 8px 12px;
}

.cli-prompt-disclosure-toggle {
  list-style: none;
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 12px;
  font-weight: 550;
  color: var(--cli-text-secondary);
  cursor: pointer;
}

.cli-prompt-disclosure-toggle::-webkit-details-marker {
  display: none;
}

.cli-prompt-disclosure[open] .cli-disclosure-chevron {
  transform: rotate(180deg);
}

.cli-disclosure-chevron {
  transition: transform 0.16s ease;
}

.cli-prompt-code {
  margin: 8px 0 0;
  padding: 10px 12px;
  border-radius: 8px;
  background: var(--cli-card);
  border: 1px solid var(--cli-border);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  line-height: 1.55;
  color: var(--cli-text);
  word-break: break-word;
}

.cli-launch-foot {
  margin-top: auto;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding-top: 4px;
  font-size: 12.5px;
  color: var(--cli-text-muted);
}

.cli-guide-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--cli-text-secondary);
  font-weight: 550;
  text-decoration: none;
  transition: color 0.15s ease;
}

.cli-guide-link:hover {
  color: var(--cli-text);
}

/* 3-Card Peek Carousel Showcase */
.cli-showcase {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.cli-scene-tabs {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-wrap: wrap;
  gap: 10px;
}

.cli-scene-pill {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 6px 15px 6px 7px;
  border-radius: 999px;
  border: 1px solid var(--cli-border);
  background: var(--cli-card);
  color: var(--cli-text-secondary);
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  transition: transform 0.16s ease, background 0.18s ease, color 0.18s ease, border-color 0.18s ease, box-shadow 0.18s ease;
}

.cli-scene-pill:hover {
  color: var(--cli-text);
  border-color: var(--cli-border-strong);
  transform: translateY(-1px);
}

.cli-scene-pill.is-active {
  background: var(--cli-cta-bg);
  color: var(--cli-cta-fg);
  border-color: transparent;
  box-shadow: 0 8px 20px -10px rgba(15, 23, 42, 0.35);
}

.cli-scene-thumb {
  width: 26px;
  height: 26px;
  border-radius: 999px;
  object-fit: cover;
  object-position: 72% 50%;
  border: 1px solid rgba(255, 255, 255, 0.25);
  flex-shrink: 0;
}

.cli-carousel-viewport {
  position: relative;
  width: 100%;
  height: 440px;
  overflow: hidden;
  border-radius: 22px;
  outline: none;
  user-select: none;
  touch-action: pan-y;
}

.cli-carousel-viewport:focus-visible {
  box-shadow: 0 0 0 2px var(--cli-accent);
}

.cli-carousel-track {
  position: relative;
  width: 100%;
  height: 100%;
}

.cli-slide-card {
  position: absolute;
  top: 0;
  left: 50%;
  width: min(82%, 880px);
  height: 100%;
  border-radius: 20px;
  overflow: hidden;
  background: #0a0c10;
  border: 1px solid rgba(255, 255, 255, 0.14);
  box-shadow: 0 28px 56px -24px rgba(0, 0, 0, 0.65);
  will-change: transform, opacity;
  transition:
    transform 0.56s cubic-bezier(0.22, 1, 0.36, 1),
    opacity 0.45s ease,
    filter 0.45s ease,
    border-color 0.3s ease;
}

.cli-slide-card.is-active {
  z-index: 3;
  opacity: 1;
  transform: translate3d(-50%, 0, 0) scale(1);
  filter: brightness(1);
  pointer-events: auto;
}

.cli-slide-card.is-prev {
  z-index: 2;
  opacity: 0.54;
  transform: translate3d(calc(-50% - 88%), 0, 0) scale(0.9);
  filter: brightness(0.68) saturate(0.85);
  cursor: pointer;
}

.cli-slide-card.is-next {
  z-index: 2;
  opacity: 0.54;
  transform: translate3d(calc(-50% + 88%), 0, 0) scale(0.9);
  filter: brightness(0.68) saturate(0.85);
  cursor: pointer;
}

.cli-slide-card.is-prev:hover,
.cli-slide-card.is-next:hover {
  opacity: 0.78;
  filter: brightness(0.84) saturate(0.95);
}

.cli-slide-card.is-hidden {
  z-index: 1;
  opacity: 0;
  transform: translate3d(calc(-50% + 165%), 0, 0) scale(0.82);
  pointer-events: none;
}

.cli-slide-bg {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center;
  transition: transform 0.7s cubic-bezier(0.22, 1, 0.36, 1);
}

.cli-slide-card.is-active:hover .cli-slide-bg {
  transform: scale(1.025);
}

.cli-slide-scrim {
  position: absolute;
  inset: 0;
  background:
    linear-gradient(95deg, rgba(6, 8, 12, 0.92) 0%, rgba(6, 8, 12, 0.72) 45%, rgba(6, 8, 12, 0.16) 76%, rgba(6, 8, 12, 0.08) 100%),
    linear-gradient(180deg, rgba(6, 8, 12, 0.12) 0%, rgba(6, 8, 12, 0) 40%, rgba(6, 8, 12, 0.56) 100%);
}

.cli-slide-content {
  position: relative;
  z-index: 2;
  height: 100%;
  padding: 32px 34px;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  color: #f8fafc;
  opacity: 0;
  transition: opacity 0.36s ease;
}

.cli-slide-card.is-active .cli-slide-content {
  opacity: 1;
}

.cli-slide-top {
  max-width: 440px;
}

.cli-slide-kicker {
  display: inline-flex;
  align-items: center;
  padding: 4px 11px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.12);
  border: 1px solid rgba(255, 255, 255, 0.16);
  backdrop-filter: blur(10px);
  color: #a7f3d0;
  font-size: 11.5px;
  font-weight: 600;
  margin-bottom: 14px;
}

.cli-slide-title {
  margin: 0 0 12px;
  font-size: 26px;
  line-height: 1.2;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: #ffffff;
}

.cli-slide-prompt {
  margin: 0;
  font-size: 14px;
  line-height: 1.68;
  color: rgba(241, 245, 249, 0.9);
}

.cli-slide-mention {
  color: #6ee7b7;
  font-weight: 650;
  margin-right: 4px;
}

.cli-slide-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  flex-wrap: wrap;
}

.cli-slide-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.cli-stage-btn-primary {
  padding: 10px 20px;
  border-radius: 10px;
  border: none;
  background: #ffffff;
  color: #0b0c0f;
  font-size: 13px;
  font-weight: 650;
  cursor: pointer;
  transition: transform 0.14s ease, background 0.16s ease;
}

.cli-stage-btn-primary:hover {
  background: #e9eef4;
  transform: translateY(-1px);
}

.cli-stage-btn-ghost {
  padding: 10px 18px;
  border-radius: 10px;
  border: 1px solid rgba(255, 255, 255, 0.3);
  background: rgba(255, 255, 255, 0.1);
  backdrop-filter: blur(10px);
  color: #ffffff;
  font-size: 13px;
  font-weight: 550;
  cursor: pointer;
  transition: background 0.16s ease, border-color 0.16s ease;
}

.cli-stage-btn-ghost:hover {
  background: rgba(255, 255, 255, 0.18);
  border-color: rgba(255, 255, 255, 0.45);
}

.cli-slide-price-tag {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 7px 13px;
  border-radius: 10px;
  background: rgba(10, 14, 22, 0.62);
  border: 1px solid rgba(255, 255, 255, 0.15);
  backdrop-filter: blur(12px);
  font-size: 12px;
}

.cli-price-model {
  color: rgba(226, 232, 240, 0.85);
}

.cli-price-value {
  color: #6ee7b7;
  font-weight: 650;
}

.cli-carousel-arrow {
  position: absolute;
  top: 50%;
  transform: translateY(-50%);
  z-index: 6;
  width: 40px;
  height: 40px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.22);
  background: rgba(12, 15, 22, 0.62);
  backdrop-filter: blur(10px);
  color: #ffffff;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background 0.16s ease, transform 0.16s ease;
}

.cli-carousel-arrow:hover {
  background: rgba(12, 15, 22, 0.88);
  transform: translateY(-50%) scale(1.06);
}

.cli-carousel-arrow.is-prev { left: 14px; }
.cli-carousel-arrow.is-next { right: 14px; }

.cli-carousel-dots {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
}

.cli-dot-bar {
  width: 18px;
  height: 4px;
  border-radius: 999px;
  border: none;
  background: var(--cli-border-strong);
  cursor: pointer;
  transition: width 0.24s ease, background 0.24s ease;
}

.cli-dot-bar.is-active {
  width: 34px;
  background: var(--cli-text);
}

@media (max-width: 768px) {
  .cli-carousel-viewport {
    height: 420px;
  }
  .cli-slide-card {
    width: 100%;
  }
  .cli-slide-card.is-prev {
    transform: translate3d(-155%, 0, 0) scale(0.92);
    opacity: 0;
  }
  .cli-slide-card.is-next {
    transform: translate3d(55%, 0, 0) scale(0.92);
    opacity: 0;
  }
  .cli-slide-content {
    padding: 22px;
  }
  .cli-slide-title {
    font-size: 21px;
  }
  .cli-slide-prompt {
    font-size: 13px;
  }
  .cli-carousel-arrow {
    display: none;
  }
}

@media (prefers-reduced-motion: reduce) {
  .cli-slide-card,
  .cli-slide-bg,
  .cli-dot-bar {
    transition: none;
  }
}

/* Why Section */
.cli-why-section {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.cli-why-title {
  margin: 0;
  text-align: center;
  font-size: 20px;
  font-weight: 650;
  letter-spacing: -0.02em;
  color: var(--cli-text);
}

.cli-why-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 14px;
}

@media (max-width: 820px) {
  .cli-why-grid {
    grid-template-columns: 1fr;
  }
}

.cli-why-card {
  padding: 20px;
  border-radius: 16px;
  border: 1px solid var(--cli-border);
  background: var(--cli-card);
  box-shadow: var(--cli-shadow);
}

.cli-why-card h3 {
  margin: 0 0 8px;
  font-size: 15px;
  font-weight: 650;
  color: var(--cli-text);
}

.cli-why-card p {
  margin: 0;
  font-size: 13px;
  line-height: 1.62;
  color: var(--cli-text-secondary);
}

/* Quiet Authorized Devices Card */
.cli-devices-card {
  border-radius: 18px;
  border: 1px solid var(--cli-border);
  background: var(--cli-card);
  padding: 22px;
  box-shadow: var(--cli-shadow);
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.cli-devices-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 14px;
  flex-wrap: wrap;
}

.cli-devices-title-row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.cli-section-title {
  margin: 0;
  font-size: 16px;
  font-weight: 650;
  color: var(--cli-text);
}

.cli-section-desc {
  margin: 4px 0 0;
  font-size: 13px;
  color: var(--cli-text-secondary);
}

.cli-count-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 2px 9px;
  border-radius: 999px;
  background: var(--cli-accent-soft);
  color: var(--cli-accent);
  font-size: 12px;
  font-weight: 600;
}

.cli-devices-head-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.cli-secondary-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 7px 12px;
  border-radius: 9px;
  border: 1px solid var(--cli-border);
  background: var(--cli-ghost);
  color: var(--cli-text-secondary);
  font-size: 12.5px;
  font-weight: 550;
  cursor: pointer;
  transition: background 0.15s ease, color 0.15s ease;
}

.cli-secondary-btn:hover:not(:disabled) {
  background: var(--cli-ghost-hover);
  color: var(--cli-text);
}

.cli-secondary-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

/* Optional Manual Install Drawer */
.cli-manual-drawer {
  border-radius: 12px;
  border: 1px solid var(--cli-border);
  background: var(--cli-inset);
  padding: 14px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.cli-manual-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}

.cli-manual-hint {
  margin: 0;
  font-size: 12.5px;
  color: var(--cli-text-secondary);
}

.cli-os-tabs {
  display: inline-flex;
  padding: 3px;
  border-radius: 8px;
  background: var(--cli-card);
  border: 1px solid var(--cli-border);
  gap: 2px;
}

.cli-os-tab {
  border: none;
  background: transparent;
  color: var(--cli-text-secondary);
  font-size: 11.5px;
  font-weight: 600;
  padding: 4px 10px;
  border-radius: 6px;
  cursor: pointer;
}

.cli-os-tab.is-active {
  background: var(--cli-inset-hover);
  color: var(--cli-text);
}

.cli-manual-cmd-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}

.cli-manual-code {
  flex: 1;
  min-width: 0;
  padding: 9px 12px;
  border-radius: 8px;
  border: 1px solid var(--cli-border);
  background: var(--cli-card);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  color: var(--cli-text);
  word-break: break-all;
}

/* Device Rows & States */
.cli-error-banner {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 12px 14px;
  border-radius: 12px;
  border: 1px solid rgba(239, 68, 68, 0.25);
  background: rgba(239, 68, 68, 0.08);
  color: #dc2626;
  font-size: 13px;
}

.dark .cli-error-banner {
  color: #fca5a5;
}

.cli-skeleton-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.cli-skeleton-row {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 14px;
  border-radius: 12px;
  border: 1px solid var(--cli-border);
  background: var(--cli-inset);
}

.cli-skeleton-avatar,
.cli-skeleton-bar,
.cli-skeleton-action {
  border-radius: 8px;
  background: var(--cli-ghost-hover);
}

.cli-skeleton-avatar { width: 36px; height: 36px; flex-shrink: 0; }
.cli-skeleton-bar { height: 12px; }
.cli-skeleton-action { width: 72px; height: 30px; flex-shrink: 0; }

.cli-empty-state {
  text-align: center;
  padding: 28px 16px;
  border-radius: 14px;
  border: 1px dashed var(--cli-border-strong);
  background: var(--cli-inset);
}

.cli-empty-icon {
  width: 42px;
  height: 42px;
  margin: 0 auto 10px;
  border-radius: 12px;
  background: var(--cli-card);
  border: 1px solid var(--cli-border);
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--cli-text-secondary);
}

.cli-empty-title {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
  color: var(--cli-text);
}

.cli-empty-hint {
  margin: 4px 0 0;
  font-size: 12.5px;
  color: var(--cli-text-secondary);
}

.cli-grant-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.cli-grant-list.is-history {
  margin-top: 10px;
}

.cli-grant-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  padding: 14px 16px;
  border-radius: 13px;
  border: 1px solid var(--cli-border);
  background: var(--cli-inset);
  flex-wrap: wrap;
}

.cli-grant-row.is-inactive {
  opacity: 0.72;
}

.cli-grant-main {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
  flex: 1;
}

.cli-device-avatar {
  width: 36px;
  height: 36px;
  border-radius: 10px;
  border: 1px solid var(--cli-border);
  background: var(--cli-card);
  color: var(--cli-text-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.cli-device-avatar.is-active {
  color: var(--cli-accent);
  border-color: rgba(16, 185, 129, 0.3);
}

.cli-grant-headline {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.cli-grant-name {
  font-size: 14px;
  font-weight: 600;
  color: var(--cli-text);
}

.cli-status-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 600;
}

.cli-status-badge.is-active {
  background: var(--cli-accent-soft);
  color: var(--cli-accent);
}

.cli-status-badge.is-revoked {
  background: rgba(239, 68, 68, 0.1);
  color: #dc2626;
}

.dark .cli-status-badge.is-revoked {
  color: #fca5a5;
}

.cli-status-badge.is-muted {
  background: var(--cli-ghost);
  color: var(--cli-text-muted);
}

.cli-status-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: currentColor;
}

.cli-grant-meta {
  margin-top: 3px;
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  font-size: 12px;
  color: var(--cli-text-muted);
}

.cli-meta-sep {
  opacity: 0.5;
}

.cli-revoke-btn {
  padding: 7px 13px;
  border-radius: 9px;
  border: 1px solid rgba(220, 38, 38, 0.26);
  background: rgba(220, 38, 38, 0.06);
  color: #dc2626;
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  transition: background 0.15s ease;
}

.cli-revoke-btn:hover {
  background: rgba(220, 38, 38, 0.14);
}

.dark .cli-revoke-btn {
  color: #f87171;
  border-color: rgba(248, 113, 113, 0.28);
  background: rgba(248, 113, 113, 0.08);
}

.cli-history-details {
  margin-top: 12px;
}

.cli-history-summary {
  list-style: none;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  font-weight: 550;
  color: var(--cli-text-secondary);
  cursor: pointer;
}

.cli-history-summary::-webkit-details-marker {
  display: none;
}

.cli-history-details[open] .cli-history-chevron {
  transform: rotate(180deg);
}

.cli-history-chevron {
  transition: transform 0.16s ease;
}

.cli-security-footnote {
  margin: 0;
  padding-top: 4px;
  border-top: 1px solid var(--cli-border);
  font-size: 12px;
  color: var(--cli-text-muted);
}
</style>
