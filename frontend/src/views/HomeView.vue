<template>
  <!-- Custom Home Content: Full Page Mode (Admin-configured highest priority) -->
  <div v-if="hasHomeContent" class="min-h-screen">
    <!-- iframe mode -->
    <iframe
      v-if="isHomeContentUrl"
      :src="homeContent.trim()"
      class="h-screen w-full border-0"
      allowfullscreen
    ></iframe>
    <!-- HTML mode - SECURITY: homeContent is admin-only setting, XSS risk is acceptable -->
    <div v-else v-html="homeContent"></div>
  </div>

  <!-- Compact Home Page -->
  <div
    v-else-if="compactHomeEnabled"
    data-testid="compact-home"
    class="relative flex min-h-screen flex-col overflow-hidden bg-gray-50 text-gray-900 dark:bg-[#0c1018] dark:text-white"
  >
    <header class="relative z-20 border-b border-gray-200/80 bg-white/80 px-4 py-4 backdrop-blur-md sm:px-6 dark:border-white/10 dark:bg-[#0c1018]/80">
      <nav class="mx-auto flex max-w-6xl flex-wrap items-center justify-between gap-3 sm:gap-4">
        <div class="flex min-w-0 flex-1 items-center gap-3">
          <TtaiBrandMark :src="siteLogo" :alt="siteName" size="md" />
          <span class="min-w-0 truncate text-base font-semibold tracking-tight">{{ siteName }}</span>
        </div>
        <div class="flex max-w-full shrink-0 flex-wrap items-center justify-end gap-2">
          <LocaleSwitcher :reload-on-change="false" />
          <a
            v-if="docUrl"
            :href="docUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl text-gray-500 transition-colors hover:bg-gray-100 dark:text-slate-400 dark:hover:bg-white/10 dark:hover:text-white"
            :title="t('home.viewDocs')"
          >
            <Icon name="book" size="md" />
          </a>
          <router-link
            v-if="showModelPlazaEntry"
            to="/model-plaza"
            class="flex h-10 shrink-0 items-center gap-1.5 rounded-xl px-3 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-slate-300 dark:hover:bg-white/10 dark:hover:text-white"
            :title="t('nav.modelPlaza')"
          >
            <Icon name="grid" size="md" />
            <span class="hidden sm:inline">{{ t('nav.modelPlaza') }}</span>
          </router-link>
          <router-link
            to="/status"
            class="flex h-10 shrink-0 items-center rounded-xl px-3 text-sm text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-slate-300 dark:hover:bg-white/10 dark:hover:text-white"
          >
            {{ t('nav.channelStatus') }}
          </router-link>
          <button
            type="button"
            class="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl text-gray-500 transition-colors hover:bg-gray-100 dark:text-slate-400 dark:hover:bg-white/10 dark:hover:text-white"
            :title="isDark ? t('home.switchToLight') : t('home.switchToDark')"
            @click="toggleTheme"
          >
            <Icon v-if="isDark" name="sun" size="md" />
            <Icon v-else name="moon" size="md" />
          </button>
          <router-link
            :to="isAuthenticated ? dashboardPath : '/login'"
            class="inline-flex min-h-10 shrink-0 items-center justify-center rounded-full bg-gray-900 px-5 py-2 text-sm font-semibold text-white transition-colors hover:bg-gray-800 dark:bg-white dark:text-[#0b0f17] dark:hover:bg-slate-200"
          >
            {{ isAuthenticated ? t('home.dashboard') : t('home.login') }}
          </router-link>
        </div>
      </nav>
    </header>

    <main class="relative z-10 flex min-w-0 flex-1 items-center justify-center px-4 py-16 sm:px-6">
      <div class="min-w-0 max-w-2xl text-center">
        <div class="mx-auto mb-7 flex justify-center">
          <TtaiBrandMark :src="siteLogo" :alt="siteName" size="lg" />
        </div>
        <h1 class="[overflow-wrap:anywhere] text-4xl font-bold tracking-tight md:text-5xl">{{ siteName }}</h1>
        <p class="mt-4 whitespace-pre-wrap [overflow-wrap:anywhere] text-base leading-relaxed text-gray-600 dark:text-slate-400">
          {{ siteSubtitle }}
        </p>
        <router-link
          :to="isAuthenticated ? dashboardPath : '/login'"
          class="mt-8 inline-flex min-h-11 items-center justify-center gap-2 rounded-full bg-gray-900 px-7 py-3 text-sm font-semibold text-white transition-colors hover:bg-gray-800 dark:bg-white dark:text-[#0b0f17] dark:hover:bg-slate-200"
        >
          <span>{{ isAuthenticated ? t('home.goToDashboard') : t('home.login') }}</span>
          <Icon name="arrowRight" size="sm" />
        </router-link>
      </div>
    </main>

    <footer class="relative z-10 min-w-0 border-t border-gray-200/80 px-4 py-5 text-center text-sm text-gray-500 [overflow-wrap:anywhere] sm:px-6 dark:border-white/10 dark:text-slate-500">
      &copy; {{ currentYear }} {{ siteName }}
    </footer>
  </div>

  <!-- Default Home Page: Dedicated 29s Cinematic Backdrop + Floating Console + Raised 4-Case Feed -->
  <div
    v-else
    data-testid="ttai-home"
    class="tt-home-root flex flex-col overflow-x-clip"
    :class="{ 'tt-home-light': !isDark }"
  >
    <!-- Floating Translucent Edge-to-Edge Header -->
    <header class="tt-header fixed inset-x-0 top-0 z-50" :class="{ 'is-scrolled': isScrolled }">
      <nav aria-label="Primary" class="tt-full-bar flex h-[60px] items-center justify-between gap-6">
        <div class="flex min-w-0 items-center gap-8">
          <a href="#top" class="flex shrink-0 items-center gap-2.5 transition-opacity hover:opacity-85">
            <TtaiBrandMark :src="siteLogo" :alt="siteName" size="sm" />
            <span class="text-[15.5px] font-semibold tracking-[-0.025em] text-white">
              {{ siteName }}
            </span>
          </a>

          <div class="hidden items-center gap-6 md:flex">
            <a href="#studios" class="tt-hero-nav-link">{{ t('home.ttai.nav.studios') }}</a>
            <router-link :to="resolveEntryTarget('/library')" data-test="home-nav-library" class="tt-hero-nav-link inline-flex items-center gap-1.5">
              <span>{{ t('home.ttai.nav.library') }}</span>
              <span class="rounded-full border border-emerald-400/35 bg-emerald-400/15 px-1.5 py-[1px] font-mono text-[9.5px] font-semibold leading-tight text-emerald-300">NEW</span>
            </router-link>
            <a href="#cli-workbench" class="tt-hero-nav-link">{{ t('home.ttai.nav.cli') }}</a>
            <a href="#team-workspace" class="tt-hero-nav-link">{{ t('home.ttai.nav.team') }}</a>
            <router-link v-if="showModelPlazaEntry" to="/model-plaza" class="tt-hero-nav-link">
              {{ t('nav.modelPlaza') }}
            </router-link>
            <router-link to="/status" class="tt-hero-nav-link">{{ t('nav.channelStatus') }}</router-link>
            <a
              v-if="docUrl"
              :href="docUrl"
              target="_blank"
              rel="noopener noreferrer"
              data-test="home-nav-docs"
              class="tt-hero-nav-link"
            >
              {{ t('home.docs') }}
            </a>
          </div>
        </div>

        <div class="flex shrink-0 items-center gap-3.5">
          <a
            v-if="docUrl"
            :href="docUrl"
            target="_blank"
            rel="noopener noreferrer"
            data-test="home-mobile-docs"
            class="tt-hero-nav-link md:hidden"
          >
            {{ t('home.docs') }}
          </a>
          <LocaleSwitcher
            :reload-on-change="false"
            :tone="!isDark && isScrolled ? 'auto' : 'dark'"
            size="lg"
          />

          <router-link v-if="isAuthenticated" :to="dashboardPath" class="tt-nav-cta">
            <span>{{ t('home.dashboard') }}</span>
            <Icon name="arrowRight" size="xs" />
          </router-link>
          <template v-else>
            <router-link to="/login" class="tt-hero-nav-link hidden sm:inline">
              {{ t('home.login') }}
            </router-link>
            <router-link to="/login" class="tt-nav-cta">
              <span>{{ t('home.getStarted') }}</span>
            </router-link>
          </template>
        </div>
      </nav>
    </header>

    <!-- ACT 1: Compact-Height 29s Multi-Scene Cinematic Hero Backdrop + Floating Command Console -->
    <section id="top" class="tt-ambient-hero">
      <!-- Dedicated 29s 6-Scene Continuous Ambient Background Film (Decoupled from 4 cards below) -->
      <div class="tt-ambient-bg" aria-hidden="true">
        <img
          :src="HERO_AMBIENT_REEL.poster"
          :alt="siteName"
          decoding="async"
          class="h-full w-full object-cover object-center"
        />
        <video
          v-if="allowVideoPlayback"
          :src="HERO_AMBIENT_REEL.video"
          :poster="HERO_AMBIENT_REEL.poster"
          autoplay
          muted
          loop
          playsinline
          preload="auto"
          class="absolute inset-0 h-full w-full object-cover object-center"
        />

        <!-- Subtle Infinite-Canvas Coordinate Dot Overlay + Cinematic Spatial Feathering -->
        <div class="tt-ambient-grid"></div>
        <div class="tt-ambient-scrim"></div>
      </div>

      <!-- Foreground: Compact Poised Title + Floating Unified Command Bar -->
      <div class="tt-ambient-inner tt-container">
        <div class="mx-auto flex w-full max-w-[820px] flex-col items-center text-center">
          <h1 class="tt-stage-h1">
            {{ t('home.ttai.hero.titleLine1') }}
          </h1>
          <p class="tt-stage-sub mt-2.5">
            {{ heroSubtitleDisplay }}
          </p>

          <!-- Pause auto-rotation ONLY while user deliberately hovers the console itself -->
          <div
            class="tt-command-dock mt-7 w-full text-left"
            @mouseenter="dockPaused = true"
            @mouseleave="dockPaused = false"
          >
            <!-- Top Row: 4 Live Mode Tabs (Continuously rotates & highlights matching gallery card below) -->
            <div class="tt-dock-head">
              <div
                class="flex flex-wrap items-center gap-1"
                role="tablist"
                :aria-label="t('home.ttai.hero.dockAria')"
              >
                <button
                  v-for="item in HERO_SHOWCASE_CASES"
                  :key="item.id"
                  type="button"
                  role="tab"
                  data-test="hero-mode-tab"
                  :aria-selected="item.id === activeSceneId"
                  class="tt-dock-tab"
                  :class="{ 'is-active': item.id === activeSceneId }"
                  @click="selectScene(item.id)"
                >
                  {{ t(item.tabKey) }}
                </button>
              </div>

              <span class="hidden font-mono text-[11px] text-white/60 sm:inline">
                {{ activeCase.badge }}
              </span>
            </div>

            <!-- Middle Row: Live Prompt or Native CLI Command + Direct Studio Launch -->
            <div class="tt-dock-body">
              <div class="min-w-0 flex-1">
                <div v-if="activeCase.cliSnippet" class="flex items-start gap-2.5 font-mono text-[13px] leading-relaxed text-white/95">
                  <span class="select-none font-semibold text-[#34d399]">$</span>
                  <code class="break-all">{{ activeCase.cliSnippet }}</code>
                </div>
                <p v-else class="text-[14px] leading-relaxed text-white/90">
                  {{ t(activeCase.promptKey) }}
                </p>
              </div>

              <div class="flex shrink-0 items-center gap-2">
                <button
                  v-if="activeCase.cliSnippet"
                  type="button"
                  class="tt-dock-copy"
                  @click="copyHeroCli"
                >
                  <Icon :name="heroCliCopied ? 'check' : 'copy'" size="xs" />
                  <span>{{ heroCliCopied ? t('home.ttai.cli.copied') : t('home.ttai.cli.copyCmd') }}</span>
                </button>

                <router-link :to="resolveEntryTarget(activeCase.targetRoute)" class="tt-dock-launch">
                  <span>{{ t(activeCase.ctaKey) }}</span>
                  <Icon name="arrowRight" size="xs" />
                </router-link>
              </div>
            </div>

            <!-- Bottom Row: Current Mode Context + Quiet Shortcuts + Rotation Progress Hairline -->
            <div class="tt-dock-foot relative">
              <div class="flex min-w-0 items-center gap-2 text-[12px] text-white/72">
                <span class="h-1.5 w-1.5 shrink-0 rounded-full bg-[#34d399]"></span>
                <span class="truncate font-medium text-white/88">{{ t(activeCase.titleKey) }}</span>
                <span class="hidden text-white/35 sm:inline">·</span>
                <span class="hidden truncate text-white/60 sm:inline">{{ t(activeCase.subtitleKey) }}</span>
              </div>

              <div class="flex shrink-0 items-center gap-4 text-[12px]">
                <a href="#cli-workbench" class="tt-dock-quick">
                  <span>{{ t('home.ttai.hero.cliCta') }}</span>
                </a>
                <router-link :to="resolveEntryTarget('/teams')" class="tt-dock-quick">
                  <span>{{ t('home.ttai.nav.team') }}</span>
                </router-link>
                <router-link v-if="showModelPlazaEntry" to="/model-plaza" class="tt-dock-quick hidden sm:inline">
                  <span>{{ t('nav.modelPlaza') }}</span>
                </router-link>
              </div>
            </div>
          </div>
        </div>
      </div>
    </section>

    <!-- Below-the-Fold Workbench Space (Raised directly into the lower half of the first screen) -->
    <main class="tt-workbench-canvas flex-1">
      <!-- ACT 2: Independent 4-Case Commercial Video Feed (Visible immediately above the fold) -->
      <section id="studios" class="tt-gallery-section scroll-mt-20">
        <div class="tt-container">
          <div class="flex flex-col justify-between gap-3 sm:flex-row sm:items-end">
            <div class="flex flex-wrap items-baseline gap-x-4 gap-y-1">
              <h2 class="text-[20px] font-semibold tracking-[-0.022em] text-[var(--tt-ink)] sm:text-[22px]">
                {{ t('home.ttai.studios.title') }}
              </h2>
              <span class="font-mono text-[11.5px] text-[var(--tt-ink-faint)]">
                {{ t('home.ttai.hero.showcaseBadge') }}
              </span>
            </div>

            <div class="flex flex-wrap items-center gap-5">
              <router-link :to="resolveEntryTarget('/creative-canvas')" class="tt-link-subtle">
                <span>{{ t('home.ttai.scenes.canvas.cta') }}</span>
                <Icon name="arrowRight" size="xs" />
              </router-link>
              <router-link v-if="showModelPlazaEntry" to="/model-plaza" class="tt-link-subtle">
                <span>{{ t('home.ttai.studios.exploreAll') }}</span>
                <Icon name="arrowRight" size="xs" />
              </router-link>
            </div>
          </div>

          <!-- 4 Independent Commercial Showcase Tiles (Active tile auto-plays in rotation; hover previews any tile) -->
          <div class="mt-5 grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
            <router-link
              v-for="item in HERO_SHOWCASE_CASES"
              :key="item.id"
              :to="resolveEntryTarget(item.targetRoute)"
              class="tt-gallery-card group"
              :class="{ 'is-featured': item.id === activeSceneId }"
              @mouseenter="handleCardHover(item.id, $event)"
              @mouseleave="handleCardLeave(item.id, $event)"
            >
              <img
                :src="item.poster"
                :alt="t(item.titleKey)"
                decoding="async"
                class="tt-gallery-img"
              />
              <video
                v-if="allowVideoPlayback"
                :ref="(el) => setCardVideoRef(item.id, el)"
                :src="item.video"
                :poster="item.poster"
                :autoplay="item.id === activeSceneId"
                muted
                loop
                playsinline
                preload="metadata"
                class="tt-gallery-video"
                :class="{ 'is-playing': item.id === activeSceneId || hoveredCardId === item.id }"
              />
              <div class="tt-gallery-scrim" aria-hidden="true"></div>

              <div class="relative z-10 flex h-full flex-col justify-between p-4">
                <div class="flex items-center justify-between gap-2">
                  <span class="inline-flex items-center gap-1.5 rounded-full border border-white/15 bg-black/40 px-2.5 py-0.5 font-mono text-[10px] text-white/92 backdrop-blur-md">
                    <span
                      v-if="item.id === activeSceneId"
                      class="h-1.5 w-1.5 rounded-full bg-[#34d399]"
                    ></span>
                    <span>{{ t(item.tabKey) }}</span>
                  </span>
                  <span class="tt-gallery-arrow">
                    <Icon name="arrowRight" size="xs" />
                  </span>
                </div>

                <div>
                  <div class="truncate text-[14.5px] font-semibold tracking-tight text-white">
                    {{ t(item.titleKey) }}
                  </div>
                  <div class="mt-0.5 truncate text-[11.5px] text-white/76">
                    {{ t(item.subtitleKey) }}
                  </div>
                </div>
              </div>

              <div v-if="item.id === activeSceneId" class="tt-card-progress-track" aria-hidden="true">
                <div
                  :key="`card-${activeSceneId}-${progressKey}`"
                  class="tt-stage-progress h-full w-full bg-white/90"
                  :class="{ 'is-paused': dockPaused || prefersReducedMotion }"
                ></div>
              </div>
            </router-link>
          </div>
        </div>
      </section>

      <!-- ACT 2.5: Built-In Inspiration & Tested Skill Library Live Preview -->
      <HomeLibraryShowcase :is-authenticated="isAuthenticated" />

      <!-- ACT 3: TTAI CLI Flagship Editorial Workbench -->
      <HomeCliWorkbench :is-authenticated="isAuthenticated" />

      <!-- ACT 4: Team Workspace Editorial Spec List -->
      <HomeTeamShowcase :is-authenticated="isAuthenticated" />

      <!-- ACT 5: Unboxed Minimal Model Directory & Final CTA -->
      <section id="models" class="tt-section scroll-mt-20">
        <div class="tt-container">
          <div class="flex flex-col justify-between gap-5 sm:flex-row sm:items-end">
            <div class="max-w-xl">
              <p class="tt-eyebrow">{{ t('home.ttai.models.eyebrow') }}</p>
              <h2 class="tt-h2 mt-3">{{ t('home.ttai.models.title') }}</h2>
            </div>

            <div class="flex flex-wrap items-center gap-6">
              <router-link v-if="showModelPlazaEntry" to="/model-plaza" class="tt-link-subtle">
                <span>{{ t('home.ttai.models.plazaBtn') }}</span>
                <Icon name="arrowRight" size="xs" />
              </router-link>
              <router-link to="/status" class="tt-link-subtle">
                <span>{{ t('home.ttai.models.statusBtn') }}</span>
                <Icon name="arrowRight" size="xs" />
              </router-link>
            </div>
          </div>

          <div class="mt-9 grid gap-4 sm:grid-cols-2 lg:grid-cols-5">
            <component
              :is="showModelPlazaEntry ? 'router-link' : 'div'"
              v-for="(cat, idx) in MODEL_MATRIX_CATEGORIES"
              :key="cat.id"
              :to="showModelPlazaEntry ? { path: '/model-plaza', query: { tab: cat.catalogTab } } : undefined"
              class="tt-model-card group block"
              :class="`tt-model-tone-${cat.id}`"
            >
              <!-- Custom Visual Cover for Instant Modality Recognition -->
              <div class="tt-model-media">
                <img
                  :src="cat.image"
                  :alt="t(cat.titleKey)"
                  class="tt-model-img"
                />
                <div class="tt-model-media-scrim" aria-hidden="true"></div>
                <div class="absolute inset-x-3 top-3 z-10 flex items-center justify-between">
                  <span class="rounded-full border border-white/15 bg-black/45 px-2 py-0.5 font-mono text-[10px] text-white/85 backdrop-blur-md">
                    0{{ idx + 1 }}
                  </span>
                  <span class="tt-model-dot" aria-hidden="true"></span>
                </div>
              </div>

              <!-- Concise Glass Body -->
              <div class="p-4 pt-3.5">
                <h3 class="tt-h3">{{ t(cat.titleKey) }}</h3>
                <p class="mt-1 text-xs leading-relaxed text-[var(--tt-ink-muted)]">
                  {{ t(cat.descKey) }}
                </p>
                <div class="mt-3.5 flex flex-wrap gap-1.5">
                  <span v-for="model in cat.models" :key="model" class="tt-model-chip">
                    {{ model }}
                  </span>
                </div>
              </div>
            </component>
          </div>
        </div>
      </section>

      <!-- Cinematic Echo Final CTA Banner (Soft-blurred ambient backdrop echoing the hero stage) -->
      <section class="tt-cta-section">
        <div class="tt-container">
          <div class="tt-cta-banner">
            <img
              :src="HERO_AMBIENT_REEL.poster"
              alt=""
              aria-hidden="true"
              decoding="async"
              class="tt-cta-bg-img"
            />
            <div class="tt-cta-scrim" aria-hidden="true"></div>

            <div class="relative z-10 flex flex-col items-start justify-between gap-6 lg:flex-row lg:items-center">
              <div class="max-w-2xl">
                <p class="font-mono text-[11px] uppercase tracking-[0.16em] text-white/65">
                  TTAPI · Studio &amp; CLI
                </p>
                <h2 class="mt-2.5 text-[24px] font-semibold tracking-[-0.028em] text-white sm:text-[32px]">
                  {{ t('home.ttai.finalCta.title') }}
                </h2>
                <p class="mt-2.5 text-[14.5px] leading-relaxed text-white/80">
                  {{ t('home.ttai.finalCta.desc') }}
                </p>
              </div>
              <div class="flex flex-wrap items-center gap-3.5">
                <router-link :to="isAuthenticated ? dashboardPath : '/login'" class="tt-cta-primary">
                  <span>{{ isAuthenticated ? t('home.ttai.finalCta.primaryAuthed') : t('home.ttai.finalCta.primaryGuest') }}</span>
                  <Icon name="arrowRight" size="xs" />
                </router-link>
                <router-link :to="resolveEntryTarget('/settings/cli')" class="tt-cta-ghost">
                  <span>{{ t('home.ttai.finalCta.secondaryCli') }}</span>
                </router-link>
              </div>
            </div>
          </div>
        </div>
      </section>
    </main>

    <!-- Edge-to-Edge Full-Width Footer -->
    <footer class="tt-footer">
      <div class="tt-full-bar flex flex-col items-center justify-between gap-4 py-7 sm:flex-row">
        <div class="flex items-center gap-2.5">
          <TtaiBrandMark :src="siteLogo" :alt="siteName" size="sm" />
          <span class="text-xs text-[var(--tt-ink-faint)]">
            &copy; {{ currentYear }} {{ siteName }}. {{ t('home.footer.allRightsReserved') }}
          </span>
        </div>

        <div class="flex flex-wrap items-center justify-center gap-5 text-xs">
          <router-link v-if="showModelPlazaEntry" to="/model-plaza" class="tt-foot-link">
            {{ t('nav.modelPlaza') }}
          </router-link>
          <router-link to="/status" class="tt-foot-link">
            {{ t('nav.channelStatus') }}
          </router-link>
          <router-link to="/key-usage" class="tt-foot-link">
            {{ t('home.ttai.nav.keyUsage') }}
          </router-link>
          <a
            v-if="docUrl"
            :href="docUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="tt-foot-link"
          >
            {{ t('home.docs') }}
          </a>
          <button
            type="button"
            data-test="home-ui-version-toggle"
            class="tt-foot-link cursor-pointer border-0 bg-transparent p-0"
            @click="handleToggleUiVersion"
          >
            {{ isNextUi ? t('home.ttai.nav.toggleUiClassic') : t('home.ttai.nav.toggleUiNext') }}
          </button>
          <button
            v-if="!isNextUi"
            type="button"
            class="tt-foot-link inline-flex cursor-pointer items-center gap-1 border-0 bg-transparent p-0"
            :title="isDark ? t('home.switchToLight') : t('home.switchToDark')"
            @click="toggleTheme"
          >
            <Icon v-if="isDark" name="sun" size="xs" />
            <Icon v-else name="moon" size="xs" />
          </button>
        </div>
      </div>
    </footer>
  </div>
</template>

<script setup lang="ts">
import '@/components/home/ttai-home.css'
import { ref, computed, watch, onMounted, onBeforeUnmount, type ComponentPublicInstance } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore, useAppStore } from '@/stores'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import Icon from '@/components/icons/Icon.vue'
import TtaiBrandMark from '@/components/home/TtaiBrandMark.vue'
import HomeLibraryShowcase from '@/components/home/HomeLibraryShowcase.vue'
import HomeCliWorkbench from '@/components/home/HomeCliWorkbench.vue'
import HomeTeamShowcase from '@/components/home/HomeTeamShowcase.vue'
import {
  HERO_AMBIENT_REEL,
  HERO_SHOWCASE_CASES,
  MODEL_MATRIX_CATEGORIES,
  type HeroSceneId,
} from '@/components/home/homeShowcaseData'
import { sanitizeUrl } from '@/utils/url'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'
import { useUserUiVersion } from '@/composables/useUserUiVersion'

const SCENE_ROTATE_MS = 5500
const LEGACY_SITE_NAMES = new Set(['Sub2API', 'TTAI'])
const LEGACY_SUBTITLES = new Set(['AI API Gateway Platform', 'Sub2API', 'TTAI'])

const { t } = useI18n()
const { isNextUi, toggleUserUiVersion } = useUserUiVersion()

const authStore = useAuthStore()
const appStore = useAppStore()

const siteName = computed(() => {
  const raw = (appStore.cachedPublicSettings?.site_name || appStore.siteName || '').trim()
  if (!raw || LEGACY_SITE_NAMES.has(raw)) {
    return 'TTAPI'
  }
  return raw
})
const siteLogo = computed(() =>
  sanitizeUrl(appStore.cachedPublicSettings?.site_logo || appStore.siteLogo || '', {
    allowRelative: true,
    allowDataUrl: true,
  }),
)
const siteSubtitle = computed(() => appStore.cachedPublicSettings?.site_subtitle || t('home.ttai.hero.subtitle'))
const heroSubtitleDisplay = computed(() => {
  const custom = (appStore.cachedPublicSettings?.site_subtitle || '').trim()
  if (custom && !LEGACY_SUBTITLES.has(custom)) {
    return custom
  }
  return t('home.ttai.hero.subtitle')
})
const docUrl = computed(() => sanitizeUrl(appStore.cachedPublicSettings?.doc_url || appStore.docUrl || ''))
const homeContent = computed(() => appStore.cachedPublicSettings?.home_content || '')
const hasHomeContent = computed(() => homeContent.value.trim().length > 0)
const compactHomeEnabled = computed(() => appStore.cachedPublicSettings?.compact_home_enabled === true)
const modelPlazaEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.modelPlaza))

const isHomeContentUrl = computed(() => {
  const content = homeContent.value.trim()
  return content.startsWith('http://') || content.startsWith('https://')
})

const isDark = ref(true)
const isScrolled = ref(false)

const isAuthenticated = computed(() => authStore.isAuthenticated)
const modelPlazaRequiresAuth = computed(
  () => appStore.cachedPublicSettings?.model_plaza_require_auth === true,
)
const showModelPlazaEntry = computed(
  () => modelPlazaEnabled.value && (isAuthenticated.value || !modelPlazaRequiresAuth.value),
)
const isAdmin = computed(() => authStore.isAdmin)
const dashboardPath = computed(() => (isAdmin.value ? '/admin/dashboard' : '/dashboard'))
const currentYear = computed(() => new Date().getFullYear())

function resolveEntryTarget(routePath: string) {
  if (isAuthenticated.value) {
    return routePath
  }
  return { path: '/login', query: { redirect: routePath } }
}

const activeSceneId = ref<HeroSceneId>('product')
const hoveredCardId = ref<HeroSceneId | null>(null)
const progressKey = ref(0)
const dockPaused = ref(false)
const prefersReducedMotion = ref(false)
const allowVideoPlayback = ref(true)
const heroCliCopied = ref(false)
const cardVideoRefs = new Map<HeroSceneId, HTMLVideoElement>()
let rotateTimer: number | undefined
let copyTimer: number | undefined

const activeCase = computed(
  () => HERO_SHOWCASE_CASES.find((item) => item.id === activeSceneId.value) || HERO_SHOWCASE_CASES[0],
)

function setCardVideoRef(id: HeroSceneId, el: Element | ComponentPublicInstance | null) {
  if (el instanceof HTMLVideoElement) {
    cardVideoRefs.set(id, el)
  } else {
    cardVideoRefs.delete(id)
  }
}

function safePlayVideo(video: HTMLVideoElement | null | undefined) {
  if (!video || typeof video.play !== 'function') {
    return
  }
  try {
    const res = video.play()
    if (res && typeof res.catch === 'function') {
      void res.catch(() => {})
    }
  } catch {
    // Ignore autoplay or headless test environment restrictions
  }
}

function safePauseVideo(video: HTMLVideoElement | null | undefined) {
  if (!video || typeof video.pause !== 'function') {
    return
  }
  try {
    video.pause()
  } catch {
    // Ignore headless test environment restrictions
  }
}

function syncCardVideos() {
  if (!allowVideoPlayback.value) {
    return
  }
  for (const [id, video] of cardVideoRefs.entries()) {
    const shouldPlay = id === activeSceneId.value || id === hoveredCardId.value
    if (shouldPlay) {
      safePlayVideo(video)
    } else {
      safePauseVideo(video)
    }
  }
}

watch(activeSceneId, () => {
  syncCardVideos()
})

function selectScene(id: HeroSceneId) {
  activeSceneId.value = id
  progressKey.value += 1
}

function advanceScene() {
  if (dockPaused.value || prefersReducedMotion.value || document.hidden) {
    return
  }
  const currentIdx = HERO_SHOWCASE_CASES.findIndex((item) => item.id === activeSceneId.value)
  const next = HERO_SHOWCASE_CASES[(currentIdx + 1) % HERO_SHOWCASE_CASES.length]
  if (next) {
    activeSceneId.value = next.id
    progressKey.value += 1
  }
}

async function copyHeroCli() {
  const snippet = activeCase.value.cliSnippet
  if (!snippet) {
    return
  }
  try {
    if (navigator?.clipboard?.writeText) {
      await navigator.clipboard.writeText(snippet)
    }
    heroCliCopied.value = true
    window.clearTimeout(copyTimer)
    copyTimer = window.setTimeout(() => {
      heroCliCopied.value = false
    }, 1800)
  } catch {
    heroCliCopied.value = false
  }
}

function handleCardHover(id: HeroSceneId, event: MouseEvent) {
  hoveredCardId.value = id
  const target = event.currentTarget as HTMLElement | null
  const video = target?.querySelector('video')
  if (allowVideoPlayback.value) {
    safePlayVideo(video)
  }
}

function handleCardLeave(id: HeroSceneId, event: MouseEvent) {
  if (hoveredCardId.value === id) {
    hoveredCardId.value = null
  }
  if (id !== activeSceneId.value) {
    const target = event.currentTarget as HTMLElement | null
    safePauseVideo(target?.querySelector('video'))
  }
}

function handleScroll() {
  isScrolled.value = window.scrollY > 40
}

function toggleTheme() {
  isDark.value = !isDark.value
  document.documentElement.classList.toggle('dark', isDark.value)
  localStorage.setItem('theme', isDark.value ? 'dark' : 'light')
}

function handleToggleUiVersion() {
  toggleUserUiVersion()
  isDark.value = document.documentElement.classList.contains('dark')
}

function initTheme() {
  const savedTheme = localStorage.getItem('theme')
  if (isNextUi.value) {
    isDark.value = true
    document.documentElement.classList.add('dark')
    return
  }
  const preferDark = savedTheme !== 'light'
  isDark.value = preferDark
  document.documentElement.classList.toggle('dark', preferDark)
}

onMounted(() => {
  initTheme()
  if (siteName.value === 'TTAPI' && (!document.title || document.title.includes('Sub2API') || document.title === 'TTAI')) {
    document.title = 'TTAPI'
  }
  prefersReducedMotion.value =
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches
  const nav = navigator as Navigator & { connection?: { saveData?: boolean } }
  allowVideoPlayback.value = !prefersReducedMotion.value && !nav.connection?.saveData

  window.addEventListener('scroll', handleScroll, { passive: true })
  handleScroll()

  authStore.checkAuth()

  if (!appStore.publicSettingsLoaded) {
    appStore.fetchPublicSettings()
  }

  if (!prefersReducedMotion.value) {
    rotateTimer = window.setInterval(advanceScene, SCENE_ROTATE_MS)
  }
})

onBeforeUnmount(() => {
  window.removeEventListener('scroll', handleScroll)
  window.clearTimeout(copyTimer)
  if (rotateTimer !== undefined) {
    window.clearInterval(rotateTimer)
    rotateTimer = undefined
  }
})
</script>

<style scoped>
/* Always-Frosted Edge-to-Edge Translucent Header (Zero abrupt jump on scroll) */
.tt-header {
  background: var(--tt-header-bg);
  border-bottom: 1px solid rgba(255, 255, 255, 0.08);
  backdrop-filter: blur(20px) saturate(145%);
  -webkit-backdrop-filter: blur(20px) saturate(145%);
  transition: background-color 0.3s ease, border-color 0.3s ease, box-shadow 0.3s ease;
}

.tt-header.is-scrolled {
  background: var(--tt-header-bg-scrolled);
  border-bottom-color: rgba(255, 255, 255, 0.11);
  box-shadow: 0 10px 30px -18px rgba(0, 0, 0, 0.55);
}

.tt-hero-nav-link {
  font-size: 13.5px;
  font-weight: 500;
  color: rgba(255, 255, 255, 0.8);
  transition: color 0.18s ease;
}

.tt-hero-nav-link:hover {
  color: #ffffff;
}

.tt-nav-cta {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 34px;
  padding: 0 16px;
  border-radius: 999px;
  background-color: #ffffff;
  color: #0b0f17;
  font-size: 13px;
  font-weight: 600;
  box-shadow: 0 4px 16px rgba(0, 0, 0, 0.24);
  transition: opacity 0.18s ease, transform 0.18s ease;
}

.tt-nav-cta:hover {
  opacity: 0.92;
  transform: translateY(-0.5px);
}

/* ACT 1: Compact-Height 29s Multi-Scene Cinematic Hero Backdrop (Leaves room for the gallery below above the fold) */
.tt-ambient-hero {
  position: relative;
  min-height: 490px;
  display: flex;
  flex-direction: column;
  justify-content: center;
  overflow: hidden;
  background-color: #0c1018;
}

@media (min-width: 1024px) {
  .tt-ambient-hero {
    min-height: 550px;
  }
}

.tt-ambient-bg {
  position: absolute;
  inset: 0;
  z-index: 0;
  pointer-events: none;
}

/* Subtle Infinite-Canvas Coordinate Dot Overlay Over Film */
.tt-ambient-grid {
  position: absolute;
  inset: 0;
  background-image: radial-gradient(rgba(255, 255, 255, 0.15) 1px, transparent 1px);
  background-size: 32px 32px;
  opacity: 0.22;
  mask-image: radial-gradient(74% 68% at 50% 42%, rgba(0, 0, 0, 0.14) 0%, rgba(0, 0, 0, 0.9) 100%);
  -webkit-mask-image: radial-gradient(74% 68% at 50% 42%, rgba(0, 0, 0, 0.14) 0%, rgba(0, 0, 0, 0.9) 100%);
}

/* Cinematic Spatial Feathering — keeps the 29s epic film luminous and seamlessly blends into the gallery below */
.tt-ambient-scrim {
  position: absolute;
  inset: 0;
  background:
    radial-gradient(66% 56% at 50% 44%, rgba(10, 14, 22, 0.14) 0%, rgba(10, 14, 22, 0.52) 100%),
    linear-gradient(
      180deg,
      rgba(10, 14, 22, 0.56) 0%,
      rgba(10, 14, 22, 0.2) 28%,
      rgba(10, 14, 22, 0.34) 64%,
      rgba(12, 16, 24, 0.88) 88%,
      #0c1018 100%
    );
}

.tt-ambient-inner {
  position: relative;
  z-index: 10;
  padding-top: 96px;
  padding-bottom: 52px;
}

@media (min-width: 1024px) {
  .tt-ambient-inner {
    padding-top: 112px;
    padding-bottom: 62px;
  }
}

.tt-stage-h1 {
  font-size: clamp(30px, 3.8vw, 48px);
  font-weight: 600;
  line-height: 1.14;
  letter-spacing: -0.032em;
  color: #ffffff;
  text-shadow: 0 10px 36px rgba(0, 0, 0, 0.48);
}

.tt-stage-sub {
  max-width: 640px;
  font-size: clamp(13.5px, 1.25vw, 15px);
  line-height: 1.62;
  color: rgba(240, 244, 252, 0.86);
  text-shadow: 0 2px 14px rgba(0, 0, 0, 0.5);
}

/* Floating Liquid-Glass Unified Workbench Command Bar */
.tt-command-dock {
  border-radius: 20px;
  border: 1px solid rgba(255, 255, 255, 0.18);
  background: rgba(12, 17, 28, 0.66);
  backdrop-filter: blur(28px) saturate(145%);
  -webkit-backdrop-filter: blur(28px) saturate(145%);
  box-shadow:
    0 26px 76px -24px rgba(0, 0, 0, 0.72),
    inset 0 1px 0 rgba(255, 255, 255, 0.14);
  overflow: hidden;
}

.tt-dock-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 14px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.09);
  background: rgba(255, 255, 255, 0.03);
}

.tt-dock-tab {
  padding: 5px 12px;
  border-radius: 999px;
  border: 1px solid transparent;
  background: transparent;
  font-size: 12.5px;
  font-weight: 500;
  color: rgba(255, 255, 255, 0.72);
  cursor: pointer;
  transition: background-color 0.18s ease, color 0.18s ease, border-color 0.18s ease;
}

.tt-dock-tab:hover {
  color: #ffffff;
  background: rgba(255, 255, 255, 0.07);
}

.tt-dock-tab.is-active {
  background: rgba(255, 255, 255, 0.15);
  border-color: rgba(255, 255, 255, 0.24);
  color: #ffffff;
}

.tt-dock-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding: 17px 18px;
}

@media (min-width: 640px) {
  .tt-dock-body {
    flex-direction: row;
    align-items: center;
    justify-content: space-between;
    gap: 20px;
    padding: 18px 20px;
  }
}

.tt-dock-copy {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 38px;
  padding: 0 13px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.18);
  background: rgba(255, 255, 255, 0.06);
  color: rgba(255, 255, 255, 0.88);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.18s ease, border-color 0.18s ease;
}

.tt-dock-copy:hover {
  background: rgba(255, 255, 255, 0.12);
  border-color: rgba(255, 255, 255, 0.34);
}

.tt-dock-launch {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
  height: 38px;
  padding: 0 19px;
  border-radius: 999px;
  background: #ffffff;
  color: #0b0f17;
  font-size: 13px;
  font-weight: 600;
  white-space: nowrap;
  box-shadow: 0 6px 20px rgba(0, 0, 0, 0.32);
  transition: opacity 0.18s ease, transform 0.18s ease;
}

.tt-dock-launch:hover {
  opacity: 0.92;
  transform: translateY(-1px);
}

.tt-dock-foot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 16px;
  padding: 10px 18px;
  border-top: 1px solid rgba(255, 255, 255, 0.08);
  background: rgba(255, 255, 255, 0.025);
}

.tt-dock-quick {
  color: rgba(255, 255, 255, 0.72);
  transition: color 0.18s ease;
}

.tt-dock-quick:hover {
  color: #ffffff;
}

.tt-card-progress-track {
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0;
  height: 2px;
  background: rgba(255, 255, 255, 0.12);
}

.tt-stage-progress {
  transform-origin: left center;
  animation: tt-stage-fill 5.5s linear forwards;
}

.tt-stage-progress.is-paused {
  animation-play-state: paused;
}

@keyframes tt-stage-fill {
  from {
    transform: scaleX(0);
  }
  to {
    transform: scaleX(1);
  }
}

/* ACT 2: Raised Independent 4-Case Commercial Feed (Visible inside the initial viewport!) */
.tt-gallery-section {
  position: relative;
  z-index: 15;
  margin-top: -14px;
  padding-top: 10px;
  padding-bottom: 68px;
}

@media (min-width: 1024px) {
  .tt-gallery-section {
    padding-bottom: 84px;
  }
}

.tt-gallery-card {
  position: relative;
  display: block;
  aspect-ratio: 16 / 10;
  border-radius: 15px;
  overflow: hidden;
  border: 1px solid var(--tt-bezel-border);
  background-color: #131a27;
  transition: border-color 0.25s ease, transform 0.22s ease, box-shadow 0.25s ease;
}

.tt-gallery-card:hover {
  border-color: rgba(255, 255, 255, 0.36);
  transform: translateY(-2px);
  box-shadow: 0 20px 44px -20px rgba(0, 0, 0, 0.65);
}

.tt-gallery-card.is-featured {
  border-color: rgba(255, 255, 255, 0.42);
  box-shadow: 0 18px 42px -18px rgba(0, 0, 0, 0.68);
}

.tt-gallery-img,
.tt-gallery-video {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  transition: transform 0.55s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.35s ease;
}

.tt-gallery-video {
  opacity: 0;
}

.tt-gallery-video.is-playing,
.tt-gallery-card:hover .tt-gallery-video {
  opacity: 1;
}

.tt-gallery-card:hover .tt-gallery-img {
  transform: scale(1.04);
}

.tt-gallery-scrim {
  position: absolute;
  inset: 0;
  background: linear-gradient(
    180deg,
    rgba(12, 16, 24, 0.14) 0%,
    rgba(12, 16, 24, 0.06) 44%,
    rgba(12, 16, 24, 0.84) 100%
  );
}

.tt-gallery-arrow {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.2);
  background: rgba(12, 16, 24, 0.45);
  color: rgba(255, 255, 255, 0.85);
  backdrop-filter: blur(8px);
  transition: transform 0.2s ease, background-color 0.2s ease;
}

.tt-gallery-card:hover .tt-gallery-arrow {
  background: #ffffff;
  color: #0b0f17;
  transform: translateX(2px);
}

/* Visual-Led Model Matrix Bento Cards (No heavy backdrop-filter to keep 60fps & crisp decoding) */
.tt-model-card {
  position: relative;
  padding: 0;
  border-radius: 18px;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  border: 1px solid var(--tt-glass-border);
  background: linear-gradient(180deg, rgba(22, 29, 45, 0.92) 0%, rgba(14, 19, 31, 0.96) 100%);
  box-shadow:
    0 20px 54px -26px rgba(0, 0, 0, 0.62),
    inset 0 1px 0 rgba(255, 255, 255, 0.11);
  transition: border-color 0.22s ease, transform 0.22s ease;
}

.tt-home-light .tt-model-card {
  background: #ffffff;
  box-shadow: 0 16px 40px -24px rgba(15, 23, 42, 0.12);
}

.tt-model-card:hover {
  border-color: var(--tt-glass-border-hover);
  transform: translateY(-2px);
}

.tt-model-media {
  position: relative;
  aspect-ratio: 16 / 10;
  overflow: hidden;
  background-color: #101624;
}

.tt-model-img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center;
  transition: transform 0.6s cubic-bezier(0.22, 1, 0.36, 1);
}

.tt-model-card:hover .tt-model-img {
  transform: scale(1.05);
}

.tt-model-media-scrim {
  position: absolute;
  inset: 0;
  background: linear-gradient(
    180deg,
    rgba(10, 14, 24, 0.12) 0%,
    rgba(10, 14, 24, 0.02) 55%,
    rgba(13, 19, 31, 0.62) 100%
  );
}

.tt-model-dot {
  width: 7px;
  height: 7px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.35);
}

.tt-model-tone-chat .tt-model-dot {
  background: #818cf8;
  box-shadow: 0 0 10px rgba(129, 140, 248, 0.7);
}

.tt-model-tone-image .tt-model-dot {
  background: #fbbf24;
  box-shadow: 0 0 10px rgba(251, 191, 36, 0.65);
}

.tt-model-tone-video .tt-model-dot {
  background: #38bdf8;
  box-shadow: 0 0 10px rgba(56, 189, 248, 0.7);
}

.tt-model-tone-digitalHuman .tt-model-dot {
  background: #14b8a6;
  box-shadow: 0 0 10px rgba(20, 184, 166, 0.72);
}

.tt-model-tone-audio .tt-model-dot {
  background: #34d399;
  box-shadow: 0 0 10px rgba(52, 211, 153, 0.7);
}

.tt-model-chip {
  display: inline-flex;
  align-items: center;
  padding: 4px 9px;
  border-radius: 8px;
  border: 1px solid var(--tt-line);
  background: var(--tt-surface-subtle);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 11.5px;
  color: var(--tt-ink-muted);
}

/* Cinematic Echo Final CTA Banner */
.tt-cta-section {
  padding-top: 24px;
  padding-bottom: 84px;
}

.tt-cta-banner {
  position: relative;
  padding: 36px 28px;
  border-radius: 24px;
  overflow: hidden;
  border: 1px solid rgba(255, 255, 255, 0.16);
  background-color: #101625;
  box-shadow:
    0 28px 72px -28px rgba(0, 0, 0, 0.7),
    inset 0 1px 0 rgba(255, 255, 255, 0.14);
}

@media (min-width: 1024px) {
  .tt-cta-banner {
    padding: 46px 48px;
  }
}

.tt-cta-bg-img {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center 35%;
  opacity: 0.42;
  filter: blur(2px) saturate(115%);
  transform: scale(1.04);
  pointer-events: none;
}

.tt-cta-scrim {
  position: absolute;
  inset: 0;
  background:
    radial-gradient(60% 90% at 85% 20%, rgba(56, 189, 248, 0.22), transparent 70%),
    linear-gradient(96deg, rgba(10, 14, 24, 0.92) 0%, rgba(12, 18, 30, 0.74) 55%, rgba(12, 18, 30, 0.56) 100%);
  pointer-events: none;
}

.tt-cta-primary {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  height: 42px;
  padding: 0 22px;
  border-radius: 999px;
  background: #ffffff;
  color: #0b0f17;
  font-size: 13.5px;
  font-weight: 600;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.35);
  transition: opacity 0.18s ease, transform 0.18s ease;
}

.tt-cta-primary:hover {
  opacity: 0.92;
  transform: translateY(-1px);
}

.tt-cta-ghost {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  height: 42px;
  padding: 0 20px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.24);
  background: rgba(255, 255, 255, 0.08);
  color: #ffffff;
  font-size: 13.5px;
  font-weight: 500;
  backdrop-filter: blur(12px);
  transition: background-color 0.18s ease, border-color 0.18s ease;
}

.tt-cta-ghost:hover {
  background: rgba(255, 255, 255, 0.15);
  border-color: rgba(255, 255, 255, 0.42);
}

/* Full-Width Footer */
.tt-footer {
  border-top: 1px solid var(--tt-line-soft);
  background-color: var(--tt-bg);
}

.tt-foot-link {
  color: var(--tt-ink-faint);
  transition: color 0.18s ease;
}

.tt-foot-link:hover {
  color: var(--tt-ink);
}

@media (prefers-reduced-motion: reduce) {
  .tt-stage-progress {
    animation: none;
    transform: scaleX(1);
  }
  .tt-gallery-img,
  .tt-gallery-video {
    transition: none;
  }
}
</style>
