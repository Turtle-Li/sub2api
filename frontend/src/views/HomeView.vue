<template>
  <!-- Custom Home Content: Full Page Mode (Admin-configured highest priority) -->
  <div v-if="hasHomeContent" class="min-h-screen">
    <iframe
      v-if="isHomeContentUrl"
      :src="homeContent.trim()"
      class="h-screen w-full border-0"
      allowfullscreen
    ></iframe>
    <div v-else v-html="homeContent"></div>
  </div>

  <!-- Compact Home Page -->
  <div
    v-else-if="compactHomeEnabled"
    data-testid="compact-home"
    class="relative flex min-h-screen flex-col overflow-hidden bg-gray-50 text-gray-900 dark:bg-[#080a0f] dark:text-white"
  >
    <header class="relative z-20 border-b border-gray-200/80 bg-white/80 px-4 py-4 backdrop-blur-md sm:px-6 dark:border-white/10 dark:bg-[#080a0f]/80">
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
            class="inline-flex min-h-10 shrink-0 items-center justify-center rounded-full bg-gray-900 px-5 py-2 text-sm font-semibold text-white transition-colors hover:bg-gray-800 dark:bg-white dark:text-[#080a0f] dark:hover:bg-slate-200"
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
          class="mt-8 inline-flex min-h-11 items-center justify-center gap-2 rounded-full bg-gray-900 px-7 py-3 text-sm font-semibold text-white transition-colors hover:bg-gray-800 dark:bg-white dark:text-[#080a0f] dark:hover:bg-slate-200"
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

  <!-- Default Home Page: Living Showreel Cinema Editorial + End-to-End Pipeline + Series Gallery -->
  <div
    v-else
    data-testid="ttai-home"
    class="tt-home-root flex flex-col overflow-x-clip"
    :class="{ 'tt-home-light': !isDark }"
  >
    <!-- Floating Translucent Navigation (Zero promo bar, zero clutter) -->
    <header
      class="tt-header sticky top-0 z-50 w-full"
      :class="{ 'is-scrolled': isScrolled }"
    >
      <nav class="tt-full-bar flex h-16 items-center justify-between gap-4">
        <div class="flex min-w-0 items-center gap-7">
          <a href="#top" class="flex shrink-0 items-center gap-2.5 text-white">
            <TtaiBrandMark :src="siteLogo" :alt="siteName" size="sm" />
            <span class="text-[16px] font-bold tracking-[-0.025em]">{{ siteName }}</span>
          </a>

          <div class="hidden items-center gap-6 lg:flex">
            <a href="#pipeline" class="tt-hero-nav-link">{{ t('home.ttai.nav.pipeline') }}</a>
            <a href="#models" class="tt-hero-nav-link">{{ t('home.ttai.nav.models') }}</a>
            <a href="#cases" class="tt-hero-nav-link">{{ t('home.ttai.nav.cases') }}</a>
            <a href="#library-spotlight" class="tt-hero-nav-link">{{ t('home.ttai.nav.library') }}</a>
            <router-link to="/gallery" data-test="home-nav-gallery" class="tt-hero-nav-link">
              {{ t('home.ttai.nav.gallery') }}
            </router-link>
            <a href="#cli-workbench" class="tt-hero-nav-link">{{ t('home.ttai.nav.cli') }}</a>
            <router-link v-if="showModelPlazaEntry" to="/model-plaza" class="tt-hero-nav-link">
              {{ t('nav.modelPlaza') }}
            </router-link>
            <router-link to="/status" class="tt-hero-nav-link">
              {{ t('nav.channelStatus') }}
            </router-link>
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

        <div class="flex shrink-0 items-center gap-2 sm:gap-2.5">
          <a
            v-if="docUrl"
            :href="docUrl"
            target="_blank"
            rel="noopener noreferrer"
            data-test="home-mobile-docs"
            :title="t('home.viewDocs')"
            class="inline-flex h-9 w-9 items-center justify-center rounded-full border border-white/15 bg-black/25 text-white/85 backdrop-blur-md transition-colors hover:border-white/30 hover:text-white lg:hidden"
          >
            <Icon name="book" size="sm" />
          </a>
          <LocaleSwitcher :reload-on-change="false" />
          <template v-if="isAuthenticated">
            <button
              type="button"
              data-testid="home-ui-version-toggle"
              class="hidden h-9 items-center gap-1.5 rounded-full border border-white/15 bg-black/25 px-3 text-[12px] font-medium text-white/85 backdrop-blur-md transition-colors hover:border-white/30 hover:text-white md:inline-flex"
              @click="handleToggleUiVersion"
            >
              <span>{{ isNextUi ? t('home.ttai.nav.toggleUiClassic') : t('home.ttai.nav.toggleUiNext') }}</span>
            </button>
            <router-link :to="dashboardPath" class="tt-nav-cta">
              <span>{{ t('home.goToDashboard') }}</span>
              <Icon name="arrowRight" size="xs" />
            </router-link>
          </template>
          <template v-else>
            <router-link
              to="/login"
              class="hidden px-2.5 text-[13.5px] font-medium text-white/85 transition-colors hover:text-white sm:inline-flex"
            >
              {{ t('home.login') }}
            </router-link>
            <router-link to="/login" class="tt-nav-cta">
              <span>{{ t('home.getStarted') }}</span>
            </router-link>
          </template>
        </div>
      </nav>
    </header>

    <!-- ACT 1: 100vh Living Showreel Cinema Hero (Asymmetric Poster Editorial — Bright, Unobstructed Motion) -->
    <section
      id="top"
      class="tt-cinema-hero"
      @mouseenter="dockPaused = true"
      @mouseleave="dockPaused = false"
    >
      <!-- Full-Bleed Continuous Living Video Backdrop (Default: 14s multi-scene ambient showreel; switches instantly on reel click) -->
      <div class="tt-cinema-bg" aria-hidden="true">
        <img
          :key="`poster-${activeHeroMedia.key}`"
          :src="activeHeroMedia.poster"
          :alt="siteName"
          decoding="async"
          class="h-full w-full object-cover object-center"
        />
        <video
          v-if="allowVideoPlayback"
          :key="`video-${activeHeroMedia.key}`"
          :src="activeHeroMedia.video"
          :poster="activeHeroMedia.poster"
          autoplay
          muted
          loop
          playsinline
          preload="auto"
          class="absolute inset-0 h-full w-full object-cover object-center"
        />
        <!-- Soft corner & bottom editorial vignette ONLY — upper-middle 70% stays crystal luminous -->
        <div class="tt-cinema-scrim"></div>
      </div>

      <!-- Bottom-Anchored Asymmetric Cinema Poster Composition -->
      <div class="tt-cinema-bottom tt-full-bar">
        <div class="flex flex-col justify-between gap-7 lg:flex-row lg:items-end">
          <!-- Bottom-Left Editorial Lockup (Ultra-concise, zero word bloat) -->
          <div class="max-w-2xl">
            <div class="flex flex-wrap items-center gap-2">
              <button
                type="button"
                class="inline-flex items-center gap-2 rounded-full border border-white/22 bg-black/45 px-3 py-1 font-mono text-[11px] font-medium text-white/95 backdrop-blur-md transition-colors hover:border-white/45"
                @click="useAmbientReel = true"
              >
                <span class="h-1.5 w-1.5 rounded-full bg-emerald-400"></span>
                <span>{{ useAmbientReel ? t('home.ttai.hero.ambientReelTag') : activeCase.badge }}</span>
              </button>
              <router-link
                v-if="!useAmbientReel"
                :to="`/model-plaza/series/${activeCase.seriesSlug}`"
                class="inline-flex items-center gap-1 rounded-full border border-white/18 bg-black/35 px-3 py-1 font-mono text-[11px] text-emerald-300 backdrop-blur-md transition-colors hover:border-emerald-300/60"
              >
                <span>{{ t(activeCase.rateHintKey, flagshipParams) }}</span>
                <span aria-hidden="true">↗</span>
              </router-link>
            </div>

            <h1 class="tt-stage-h1 mt-4">
              <span class="block">{{ t('home.ttai.hero.titleLine1') }}</span>
              <span class="block">{{ t('home.ttai.hero.titleLine2') }}</span>
            </h1>
            <p class="tt-stage-sub mt-3">
              {{ heroSubtitleDisplay }}
            </p>

            <!-- Compact CLI inline strip ONLY when AI CLI scene is selected -->
            <div
              v-if="!useAmbientReel && activeCase.cliSnippet"
              class="mt-4 flex max-w-xl items-center justify-between gap-3 rounded-2xl border border-white/18 bg-black/58 px-4 py-2.5 backdrop-blur-xl"
            >
              <div class="flex min-w-0 items-center gap-2 overflow-x-auto font-mono text-[12px] text-white/92">
                <span class="select-none font-semibold text-emerald-400">$</span>
                <code class="whitespace-nowrap">{{ activeCase.cliSnippet }}</code>
              </div>
              <button
                type="button"
                class="inline-flex shrink-0 items-center gap-1 rounded-full border border-white/18 bg-white/10 px-2.5 py-1 text-[11px] font-medium text-white hover:bg-white/20"
                @click="copyHeroCli"
              >
                <Icon :name="heroCliCopied ? 'check' : 'copy'" size="xs" />
                <span>{{ heroCliCopied ? t('home.ttai.cli.copied') : t('home.ttai.cli.copyCmd') }}</span>
              </button>
            </div>

            <div class="mt-6 flex flex-wrap items-center gap-3">
              <router-link
                :to="isAuthenticated ? dashboardPath : '/login'"
                class="tt-hero-btn-primary"
              >
                <span>{{ isAuthenticated ? t('home.goToDashboard') : t('home.ttai.hero.primaryCta') }}</span>
                <Icon name="arrowRight" size="xs" />
              </router-link>
              <a href="#models" class="tt-hero-btn-glass">
                <span>{{ t('home.ttai.hero.modelsCta') }}</span>
              </a>
            </div>
          </div>

          <!-- Bottom-Right: 4 Live Cinema Scene Filmstrip Switcher -->
          <div class="w-full shrink-0 lg:w-auto">
            <div class="mb-2 flex items-center justify-between text-[11px] font-mono text-white/65">
              <span>{{ t('home.ttai.hero.reelSwitcherLabel') }}</span>
              <button
                v-if="!useAmbientReel"
                type="button"
                class="text-white/75 underline decoration-white/30 underline-offset-4 hover:text-white"
                @click="useAmbientReel = true"
              >
                {{ t('home.ttai.hero.backToShowreel') }}
              </button>
            </div>
            <div
              class="grid grid-cols-2 gap-2.5 sm:grid-cols-4 lg:flex lg:items-center"
              role="tablist"
              :aria-label="t('home.ttai.hero.dockAria')"
            >
              <button
                v-for="item in heroShowcaseCases"
                :key="item.id"
                type="button"
                role="tab"
                data-test="hero-mode-tab"
                :aria-selected="!useAmbientReel && item.id === activeSceneId"
                class="tt-film-thumb group"
                :class="{ 'is-active': !useAmbientReel && item.id === activeSceneId }"
                @click="selectScene(item.id)"
              >
                <img
                  :src="item.poster"
                  :alt="t(item.tabKey)"
                  class="h-full w-full object-cover object-center transition-transform duration-500 group-hover:scale-105"
                />
                <div class="tt-film-thumb-scrim"></div>
                <span class="tt-film-thumb-label">{{ t(item.tabKey) }}</span>
                <span
                  v-if="!useAmbientReel && item.id === activeSceneId"
                  :key="progressKey"
                  class="tt-film-progress"
                  :class="{ 'is-paused': dockPaused || prefersReducedMotion }"
                  aria-hidden="true"
                ></span>
              </button>
            </div>
          </div>
        </div>
      </div>
    </section>

    <!-- ACT 2: End-to-End Connected AI Production Pipeline (5-Step Timeline Driving Full-Width Motion Stage) -->
    <HomePipelineCinema
      :is-authenticated="isAuthenticated"
      :allow-video-playback="allowVideoPlayback"
    />

    <!-- ACT 3: Visual Model Series Gallery (Live /api/v1/catalog Rates -> Click Into /model-plaza/series/:slug) -->
    <HomeModelSeriesGallery
      :show-model-plaza-entry="showModelPlazaEntry"
      :allow-video-playback="allowVideoPlayback"
    />

    <!-- ACT 4: Extensible Featured Case Studies Bento Wall (Comic Drama, Digital Human, Hypercar, Luxury, Film) -->
    <HomeCaseGallery
      :is-authenticated="isAuthenticated"
      :allow-video-playback="allowVideoPlayback"
    />

    <!-- ACT 5: Live Public Inspiration Library (SWR Cache & Real CDN Skills/Ads/ASO) -->
    <HomeLibraryShowcase :is-authenticated="isAuthenticated" />

    <!-- ACT 6: Real AI-Generated Cases (Curated Gallery Showcase -> Full /gallery) -->
    <HomeCaseLibrary :is-authenticated="isAuthenticated" />

    <!-- ACT 7: Native TTAPI CLI Hardware Stage -->
    <HomeCliWorkbench :is-authenticated="isAuthenticated" />

    <!-- ACT 7: Compact Visual-First Team Studio -->
    <HomeTeamShowcase :is-authenticated="isAuthenticated" />

    <!-- ACT 8: Full-Bleed Cinema Echo CTA -->
    <section class="tt-cta-section">
      <div class="tt-cta-bg" aria-hidden="true">
        <img
          :src="FINAL_CTA_REEL.poster"
          alt=""
          loading="lazy"
          decoding="async"
          class="h-full w-full object-cover object-center"
        />
        <video
          v-if="allowVideoPlayback"
          :src="FINAL_CTA_REEL.video"
          :poster="FINAL_CTA_REEL.poster"
          autoplay
          muted
          loop
          playsinline
          preload="none"
          class="absolute inset-0 h-full w-full object-cover object-center"
        />
        <div class="tt-cta-scrim"></div>
      </div>

      <div class="tt-container relative z-10 text-center">
        <div class="mx-auto max-w-2xl">
          <h2 class="text-[30px] font-bold leading-[1.15] tracking-[-0.03em] text-white sm:text-[42px]">
            {{ t('home.ttai.finalCta.title') }}
          </h2>
          <p class="mt-3.5 text-[15px] leading-relaxed text-white/80">
            {{ t('home.ttai.finalCta.desc') }}
          </p>
          <div class="mt-8 flex flex-wrap items-center justify-center gap-3.5">
            <router-link :to="isAuthenticated ? dashboardPath : '/login'" class="tt-hero-btn-primary">
              <span>{{ isAuthenticated ? t('home.ttai.finalCta.primaryAuthed') : t('home.ttai.finalCta.primaryGuest') }}</span>
              <Icon name="arrowRight" size="xs" />
            </router-link>
            <router-link v-if="showModelPlazaEntry" to="/model-plaza" class="tt-hero-btn-glass">
              <span>{{ t('home.ttai.models.plazaBtn') }}</span>
            </router-link>
          </div>
        </div>
      </div>
    </section>

    <!-- Minimal Footer -->
    <footer class="tt-footer">
      <div class="tt-container">
        <div class="flex flex-col items-center justify-between gap-6 sm:flex-row">
          <div class="flex items-center gap-3">
            <TtaiBrandMark :src="siteLogo" :alt="siteName" size="sm" />
            <span class="text-[14px] font-semibold tracking-tight text-[var(--tt-ink)]">{{ siteName }}</span>
            <span class="text-[12.5px] text-[var(--tt-ink-faint)]">·</span>
            <span class="text-[12.5px] text-[var(--tt-ink-faint)]">
              &copy; {{ currentYear }} {{ siteName }}
            </span>
          </div>

          <div class="flex flex-wrap items-center justify-center gap-x-6 gap-y-2 text-[13px] text-[var(--tt-ink-faint)]">
            <a href="#pipeline" class="transition-colors hover:text-[var(--tt-ink)]">
              {{ t('home.ttai.nav.pipeline') }}
            </a>
            <a href="#models" class="transition-colors hover:text-[var(--tt-ink)]">
              {{ t('home.ttai.nav.models') }}
            </a>
            <router-link v-if="showModelPlazaEntry" to="/model-plaza" class="transition-colors hover:text-[var(--tt-ink)]">
              {{ t('nav.modelPlaza') }}
            </router-link>
            <router-link to="/status" class="transition-colors hover:text-[var(--tt-ink)]">
              {{ t('nav.channelStatus') }}
            </router-link>
            <router-link to="/key-usage" class="transition-colors hover:text-[var(--tt-ink)]">
              {{ t('home.ttai.nav.keyUsage') }}
            </router-link>
            <a
              v-if="docUrl"
              :href="docUrl"
              target="_blank"
              rel="noopener noreferrer"
              class="transition-colors hover:text-[var(--tt-ink)]"
            >
              {{ t('home.docs') }}
            </a>
          </div>
        </div>
      </div>
    </footer>
  </div>
</template>

<script setup lang="ts">
import '@/components/home/ttai-home.css'
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import TtaiBrandMark from '@/components/home/TtaiBrandMark.vue'
import HomePipelineCinema from '@/components/home/HomePipelineCinema.vue'
import HomeModelSeriesGallery from '@/components/home/HomeModelSeriesGallery.vue'
import HomeCaseGallery from '@/components/home/HomeCaseGallery.vue'
import HomeLibraryShowcase from '@/components/home/HomeLibraryShowcase.vue'
import HomeCaseLibrary from '@/components/home/HomeCaseLibrary.vue'
import HomeCliWorkbench from '@/components/home/HomeCliWorkbench.vue'
import HomeTeamShowcase from '@/components/home/HomeTeamShowcase.vue'
import {
  FINAL_CTA_REEL,
  HERO_AMBIENT_REEL,
  resolveHeroShowcaseCases,
  type HeroSceneId,
} from '@/components/home/homeShowcaseData'
import { buildFlagshipI18nParams, useFlagshipModels } from '@/features/model-catalog/flagships'
import { useAuthStore, useAppStore } from '@/stores'
import { sanitizeUrl } from '@/utils/url'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'
import { useUserUiVersion } from '@/composables/useUserUiVersion'

const SCENE_ROTATE_MS = 7500
const LEGACY_SITE_NAMES = new Set(['Sub2API', 'TTAI'])
const LEGACY_SUBTITLES = new Set([
  'AI API Gateway Platform',
  'Subscription to API Conversion Platform',
  'Sub2API',
  'TTAI',
  'TTAPI',
])

const { t, locale } = useI18n()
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
const siteSubtitle = computed(() => appStore.cachedPublicSettings?.site_subtitle || t('home.ttai.hero.subtitle', flagshipParams.value))
const heroSubtitleDisplay = computed(() => {
  const custom = (appStore.cachedPublicSettings?.site_subtitle || '').trim()
  if (custom && !LEGACY_SUBTITLES.has(custom) && custom !== siteName.value) {
    return custom
  }
  return t('home.ttai.hero.subtitle', flagshipParams.value)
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
const useAmbientReel = ref(true)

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

const activeSceneId = ref<HeroSceneId>('product')
const progressKey = ref(0)
const dockPaused = ref(false)
const prefersReducedMotion = ref(false)
const allowVideoPlayback = ref(true)
const heroCliCopied = ref(false)
let rotateTimer: number | undefined
let copyTimer: number | undefined

const { flagships } = useFlagshipModels()
const isEnLocale = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const flagshipParams = computed(() => buildFlagshipI18nParams(flagships.value, isEnLocale.value))
const heroShowcaseCases = computed(() => resolveHeroShowcaseCases(flagships.value, isEnLocale.value))

const activeCase = computed(
  () => heroShowcaseCases.value.find((item) => item.id === activeSceneId.value) || heroShowcaseCases.value[0],
)

const activeHeroMedia = computed(() => {
  if (useAmbientReel.value) {
    return {
      key: 'ambient-reel',
      poster: HERO_AMBIENT_REEL.poster,
      video: HERO_AMBIENT_REEL.video,
    }
  }
  return {
    key: activeCase.value.id,
    poster: activeCase.value.poster,
    video: activeCase.value.video,
  }
})

function selectScene(id: HeroSceneId) {
  useAmbientReel.value = false
  activeSceneId.value = id
  progressKey.value += 1
}

function advanceScene() {
  if (useAmbientReel.value || dockPaused.value || prefersReducedMotion.value || document.hidden) {
    return
  }
  const currentIdx = heroShowcaseCases.value.findIndex((item) => item.id === activeSceneId.value)
  const next = heroShowcaseCases.value[(currentIdx + 1) % heroShowcaseCases.value.length]
  if (next) {
    activeSceneId.value = next.id
    progressKey.value += 1
  }
}

async function copyHeroCli() {
  const snippet = activeCase.value.cliSnippet
  if (!snippet) return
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

function handleScroll() {
  isScrolled.value = window.scrollY > 36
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
/* Translucent Floating Header */
.tt-header {
  margin-bottom: -64px;
  background: linear-gradient(180deg, rgba(8, 10, 15, 0.52) 0%, rgba(8, 10, 15, 0) 100%);
  border-bottom: 1px solid transparent;
  transition: background-color 0.28s ease, border-color 0.28s ease, backdrop-filter 0.28s ease;
}

.tt-header.is-scrolled {
  background: rgba(8, 10, 15, 0.86);
  border-bottom-color: rgba(255, 255, 255, 0.09);
  backdrop-filter: blur(20px) saturate(140%);
  -webkit-backdrop-filter: blur(20px) saturate(140%);
}

.tt-hero-nav-link {
  font-size: 13.5px;
  font-weight: 500;
  color: rgba(255, 255, 255, 0.82);
  text-shadow: 0 1px 10px rgba(0, 0, 0, 0.45);
  transition: color 0.18s ease;
}

.tt-hero-nav-link:hover {
  color: #ffffff;
}

.tt-nav-cta {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 36px;
  padding: 0 17px;
  border-radius: 999px;
  background-color: #ffffff;
  color: #080a0f;
  font-size: 13px;
  font-weight: 600;
  box-shadow: 0 6px 20px rgba(0, 0, 0, 0.28);
  transition: opacity 0.18s ease, transform 0.18s ease;
}

.tt-nav-cta:hover {
  opacity: 0.92;
  transform: translateY(-0.5px);
}

/* ACT 1: 100vh Living Showreel Cinema Hero */
.tt-cinema-hero {
  position: relative;
  min-height: 640px;
  display: flex;
  flex-direction: column;
  justify-content: flex-end;
  overflow: hidden;
  background-color: #080a0f;
}

@media (min-width: 1024px) {
  .tt-cinema-hero {
    min-height: min(900px, 100vh);
  }
}

.tt-cinema-bg {
  position: absolute;
  inset: 0;
  z-index: 0;
  pointer-events: none;
}

/* Subtle bottom-left & bottom vignette ONLY — leaves upper/center moving footage luminous */
.tt-cinema-scrim {
  position: absolute;
  inset: 0;
  background:
    radial-gradient(62% 58% at 18% 85%, rgba(8, 10, 15, 0.72) 0%, rgba(8, 10, 15, 0.15) 68%, transparent 100%),
    linear-gradient(
      180deg,
      rgba(8, 10, 15, 0.42) 0%,
      rgba(8, 10, 15, 0.04) 24%,
      rgba(8, 10, 15, 0.14) 58%,
      rgba(8, 10, 15, 0.88) 92%,
      #080a0f 100%
    );
}

.tt-cinema-bottom {
  position: relative;
  z-index: 10;
  padding-top: 180px;
  padding-bottom: 34px;
}

@media (min-width: 1024px) {
  .tt-cinema-bottom {
    padding-top: 260px;
    padding-bottom: 44px;
  }
}

.tt-stage-h1 {
  font-size: clamp(34px, 4.8vw, 64px);
  font-weight: 700;
  line-height: 1.08;
  letter-spacing: -0.038em;
  color: #ffffff;
  text-wrap: balance;
  text-shadow: 0 12px 44px rgba(0, 0, 0, 0.55);
}

.tt-stage-sub {
  max-width: 580px;
  font-size: clamp(14.5px, 1.25vw, 17px);
  line-height: 1.62;
  color: rgba(244, 246, 251, 0.9);
  text-shadow: 0 2px 18px rgba(0, 0, 0, 0.6);
}

.tt-hero-btn-primary {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  height: 44px;
  padding: 0 24px;
  border-radius: 999px;
  background: #ffffff;
  color: #080a0f;
  font-size: 14px;
  font-weight: 600;
  box-shadow: 0 10px 30px rgba(0, 0, 0, 0.35);
  transition: transform 0.2s ease, opacity 0.2s ease;
}

.tt-hero-btn-primary:hover {
  transform: translateY(-1px);
  opacity: 0.94;
}

.tt-hero-btn-glass {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  height: 44px;
  padding: 0 22px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.26);
  background: rgba(8, 10, 15, 0.44);
  color: #ffffff;
  font-size: 14px;
  font-weight: 500;
  backdrop-filter: blur(16px);
  -webkit-backdrop-filter: blur(16px);
  transition: border-color 0.2s ease, background-color 0.2s ease;
}

.tt-hero-btn-glass:hover {
  border-color: rgba(255, 255, 255, 0.55);
  background: rgba(8, 10, 15, 0.68);
}

/* Filmstrip Scene Thumbnails */
.tt-film-thumb {
  position: relative;
  height: 64px;
  width: 100%;
  border-radius: 12px;
  overflow: hidden;
  border: 1px solid rgba(255, 255, 255, 0.2);
  background: #0b0e16;
  cursor: pointer;
  transition: transform 0.22s ease, border-color 0.22s ease, box-shadow 0.22s ease;
}

@media (min-width: 1024px) {
  .tt-film-thumb {
    width: 112px;
    height: 68px;
  }
}

.tt-film-thumb:hover {
  transform: translateY(-2px);
  border-color: rgba(255, 255, 255, 0.52);
}

.tt-film-thumb.is-active {
  border-color: #ffffff;
  box-shadow: 0 0 0 1px rgba(255, 255, 255, 0.4), 0 14px 30px -10px rgba(0, 0, 0, 0.78);
}

.tt-film-thumb-scrim {
  position: absolute;
  inset: 0;
  background: linear-gradient(180deg, rgba(8, 10, 15, 0.05) 0%, rgba(8, 10, 15, 0.8) 100%);
}

.tt-film-thumb-label {
  position: absolute;
  left: 8px;
  right: 8px;
  bottom: 6px;
  text-align: left;
  font-size: 11px;
  font-weight: 600;
  color: rgba(255, 255, 255, 0.94);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.tt-film-progress {
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0;
  height: 2px;
  background: #34d399;
  transform-origin: left center;
  animation: tt-film-sweep 7.5s linear forwards;
}

.tt-film-progress.is-paused {
  animation-play-state: paused;
}

@keyframes tt-film-sweep {
  from {
    transform: scaleX(0);
  }
  to {
    transform: scaleX(1);
  }
}

/* Cinema Echo CTA */
.tt-cta-section {
  position: relative;
  overflow: hidden;
  padding: 96px 0;
  border-top: 1px solid rgba(255, 255, 255, 0.08);
  background-color: #080a0f;
}

.tt-cta-bg {
  position: absolute;
  inset: 0;
  pointer-events: none;
  opacity: 0.65;
}

.tt-cta-scrim {
  position: absolute;
  inset: 0;
  background: radial-gradient(72% 72% at 50% 50%, rgba(8, 10, 15, 0.56) 0%, rgba(8, 10, 15, 0.93) 100%);
}

.tt-footer {
  border-top: 1px solid var(--tt-line-soft);
  padding: 32px 0;
  background-color: var(--tt-bg);
}
</style>
