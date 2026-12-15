<template>
  <!-- Classic Centered Auth Layout (when user chooses Classic UI) -->
  <div
    v-if="!isNextUi"
    data-test="auth-classic-shell"
    class="relative flex min-h-screen flex-col justify-center overflow-hidden bg-gray-50 px-4 py-12 dark:bg-dark-950 sm:px-6 lg:px-8"
  >
    <div class="bg-mesh-gradient pointer-events-none fixed inset-0" aria-hidden="true"></div>

    <!-- Top-Right Switch to New UI -->
    <div class="fixed right-4 top-4 z-20 sm:right-6 sm:top-6">
      <button
        type="button"
        data-test="auth-ui-version-toggle"
        @click="toggleUserUiVersion"
        class="inline-flex items-center gap-1.5 rounded-full border border-violet-500/30 bg-white/90 px-3.5 py-1.5 text-xs font-semibold text-violet-700 shadow-sm backdrop-blur-md transition-all hover:bg-violet-50 dark:border-violet-400/35 dark:bg-dark-800/90 dark:text-violet-200 dark:hover:bg-dark-700"
      >
        <span class="h-1.5 w-1.5 rounded-full bg-violet-500 dark:bg-violet-300"></span>
        <span>{{ isEnglish ? 'Try New UI' : '体验新版界面' }}</span>
      </button>
    </div>

    <div class="relative z-10 mx-auto w-full max-w-[420px]">
      <div v-if="settingsLoaded" class="mb-7 text-center">
        <router-link to="/" class="inline-flex flex-col items-center gap-3">
          <div class="flex h-12 w-12 items-center justify-center overflow-hidden rounded-2xl border border-gray-200/80 bg-white p-1.5 shadow-sm dark:border-dark-700 dark:bg-dark-800">
            <img :src="resolvedBrandLogo" alt="Logo" class="h-full w-full object-contain" />
          </div>
          <h1 class="text-2xl font-bold tracking-tight text-gray-900 dark:text-white">{{ siteName }}</h1>
        </router-link>
        <p v-if="customSubtitle" class="mt-1.5 text-sm text-gray-500 dark:text-dark-400">
          {{ customSubtitle }}
        </p>
      </div>

      <div class="card p-7 shadow-lg sm:p-8">
        <slot />
      </div>

      <div class="mt-5 text-center text-sm text-gray-600 dark:text-dark-400">
        <slot name="footer" />
      </div>

      <p class="mt-6 text-center text-xs text-gray-400 dark:text-dark-500">
        &copy; {{ currentYear }} {{ siteName }}
      </p>
    </div>
  </div>

  <!-- Next-Gen Full-Bleed Jimeng-Style Split Theater Auth Layout -->
  <div
    v-else
    data-ui-shell="auth"
    data-test="auth-next-shell"
    :data-user-theme="userTheme"
    class="us-auth-root relative min-h-screen overflow-hidden"
  >
    <!-- Top-Right Subtle Switch Back to Classic -->
    <div class="fixed right-4 top-4 z-30 sm:right-6 sm:top-6">
      <button
        type="button"
        data-test="auth-ui-version-toggle"
        @click="toggleUserUiVersion"
        class="inline-flex items-center gap-1.5 rounded-full border border-white/15 bg-black/35 px-3 py-1.5 text-xs font-medium text-white/80 backdrop-blur-md transition-colors hover:border-white/30 hover:bg-black/50 hover:text-white"
      >
        <span>{{ isEnglish ? 'Classic UI' : '切回经典旧版' }}</span>
      </button>
    </div>
    <!-- Full-Bleed Jimeng-Style Crossfade Backdrop (Video + Multi-Scene Cinema Stills) -->
    <div class="pointer-events-none fixed inset-0 overflow-hidden" aria-hidden="true">
      <div
        v-for="(slide, idx) in AUTH_SHOWCASE_SLIDES"
        :key="slide.id"
        class="absolute inset-0 transition-opacity duration-1000 ease-out"
        :class="idx === activeSlideIndex ? 'z-[1] opacity-100' : 'z-0 opacity-0'"
      >
        <img
          :src="slide.poster"
          alt=""
          decoding="async"
          class="h-full w-full object-cover object-center"
          :class="[
            userTheme === 'light' ? 'opacity-20 saturate-75' : 'opacity-90',
            idx === activeSlideIndex && slide.type === 'image' ? 'us-slide-active-img' : ''
          ]"
        />
        <video
          v-if="slide.type === 'video' && slide.video && enableAmbientVideo && userTheme !== 'light'"
          :src="slide.video"
          :poster="slide.poster"
          autoplay
          muted
          loop
          playsinline
          preload="metadata"
          class="absolute inset-0 h-full w-full object-cover object-center transition-opacity duration-700"
          :class="videoReady ? 'opacity-95' : 'opacity-0'"
          @canplay="videoReady = true"
        />
      </div>

      <!-- Directional Theater Scrim: Crisp Contrast for Left Stage & Right Auth Card -->
      <div
        v-if="userTheme !== 'light'"
        class="absolute inset-0 z-[2] bg-gradient-to-r from-[#06070c]/88 via-[#06070c]/42 to-[#06070c]/80"
      ></div>
      <div
        v-if="userTheme !== 'light'"
        class="absolute inset-0 z-[2] bg-gradient-to-t from-[#06070c]/92 via-[#06070c]/15 to-[#06070c]/55"
      ></div>
      <div v-else class="us-auth-ambient absolute inset-0 z-[2]"></div>
    </div>

    <div class="relative z-10 grid min-h-screen grid-cols-1 lg:grid-cols-12">
      <!-- Left Showcase Stage (Desktop): Generous Proportion + Interactive Multi-Scene Switcher -->
      <section
        class="hidden flex-col justify-between border-r border-white/[0.08] px-10 py-10 lg:col-span-7 lg:flex xl:px-16 xl:py-12"
      >
        <!-- Brand Header (Uses Custom Site Logo or New TurtleRoute Hexagonal Prism Mark) -->
        <div class="flex items-center justify-between gap-4">
          <router-link to="/" class="inline-flex items-center gap-3.5 transition-opacity hover:opacity-85">
            <div
              v-if="settingsLoaded"
              class="flex h-11 w-11 items-center justify-center overflow-hidden rounded-2xl border border-white/15 bg-[#0d0f19] shadow-[0_0_28px_rgba(139,92,246,0.34)]"
            >
              <img :src="resolvedBrandLogo" alt="Logo" class="h-full w-full object-contain" />
            </div>
            <div v-if="settingsLoaded" class="min-w-0">
              <div class="truncate text-lg font-semibold tracking-tight text-[var(--us-text-primary)]">
                {{ siteName }}
              </div>
              <div
                v-if="customSubtitle"
                class="truncate text-xs text-[var(--us-text-muted)]"
              >
                {{ customSubtitle }}
              </div>
            </div>
          </router-link>
        </div>

        <!-- Generous Headline (Zero Trailing Punctuation) + Live Multi-Modal Showcase -->
        <div class="my-auto w-full max-w-[780px] py-6">
          <h1
            class="text-[2.75rem] font-semibold leading-[1.13] tracking-[-0.03em] text-[var(--us-text-primary)] drop-shadow-[0_6px_28px_rgba(0,0,0,0.48)] xl:text-[3.45rem]"
          >
            <template v-if="isEnglish">
              One Account<br />Every Frontier Model
            </template>
            <template v-else>
              一个账号<br />直连全线 AI 能力
            </template>
          </h1>

          <p class="mt-4 text-[15px] text-white/75 xl:text-base">
            {{
              isEnglish
                ? 'Chat & Code · Image Studio · Video Canvas · Unified API & CLI'
                : '对话编程 · 图像创作 · 视频画布 · API 与 CLI 通用'
            }}
          </p>

          <!-- Active Scene Highlight Glass Bar -->
          <div
            class="mt-8 rounded-2xl border border-white/[0.12] bg-[#1b202e]/78 p-5 backdrop-blur-xl shadow-[inset_0_1px_0_rgba(255,255,255,0.1)]"
          >
            <div class="flex flex-wrap items-center justify-between gap-3">
              <div class="min-w-0">
                <div class="flex items-center gap-2.5">
                  <span class="inline-flex h-2 w-2 rounded-full bg-violet-400 shadow-[0_0_10px_rgba(167,139,250,0.9)]"></span>
                  <span class="text-base font-semibold tracking-tight text-white">
                    {{ isEnglish ? activeSlide.labelEn : activeSlide.labelZh }}
                  </span>
                </div>
                <p class="mt-1.5 text-sm text-white/75">
                  {{ isEnglish ? activeSlide.captionEn : activeSlide.captionZh }}
                </p>
              </div>
              <div class="flex flex-wrap items-center gap-1.5 font-mono text-xs">
                <span
                  v-for="model in activeSlide.models"
                  :key="model"
                  class="rounded-lg border border-white/15 bg-white/[0.08] px-2.5 py-1 text-white/95"
                >
                  {{ model }}
                </span>
              </div>
            </div>

            <!-- 4-Scene Visual Story Switcher (Click or Auto-Crossfade) -->
            <div class="mt-5 grid grid-cols-4 gap-3">
              <button
                v-for="(slide, idx) in AUTH_SHOWCASE_SLIDES"
                :key="slide.id"
                type="button"
                data-test="auth-showcase-slide"
                :aria-pressed="idx === activeSlideIndex"
                class="group relative h-[96px] overflow-hidden rounded-xl border text-left transition-all duration-300"
                :class="
                  idx === activeSlideIndex
                    ? 'border-violet-300/65 shadow-[0_0_0_1px_rgba(196,181,253,0.35),0_12px_28px_rgba(0,0,0,0.4)]'
                    : 'border-white/[0.1] opacity-75 hover:border-white/25 hover:opacity-100'
                "
                @click="selectSlide(idx)"
              >
                <img
                  :src="slide.poster"
                  alt=""
                  decoding="async"
                  class="h-full w-full object-cover object-center transition-transform duration-500 group-hover:scale-105"
                />
                <div class="absolute inset-0 bg-gradient-to-t from-black/88 via-black/25 to-black/15"></div>

                <!-- Media Type Indicator -->
                <span
                  v-if="slide.type === 'video'"
                  class="absolute right-2 top-2 inline-flex h-5 w-5 items-center justify-center rounded-full border border-white/20 bg-black/45 backdrop-blur-sm"
                >
                  <svg class="h-2.5 w-2.5 translate-x-[0.5px] text-white" viewBox="0 0 12 12" fill="currentColor">
                    <path d="M3 2.2v7.6L9.8 6 3 2.2z" />
                  </svg>
                </span>

                <div class="absolute inset-x-2.5 bottom-3">
                  <div class="truncate text-xs font-semibold text-white">
                    {{ isEnglish ? slide.labelEn : slide.labelZh }}
                  </div>
                </div>

                <!-- Story Progress Track -->
                <div class="absolute inset-x-0 bottom-0 h-[2.5px] bg-white/15">
                  <div
                    v-if="idx === activeSlideIndex"
                    :key="`${slide.id}-${progressKey}`"
                    class="us-story-bar-fill h-full w-full bg-gradient-to-r from-violet-400 via-fuchsia-300 to-sky-300"
                  ></div>
                </div>
              </button>
            </div>
          </div>
        </div>

        <!-- Minimal Footer -->
        <div class="flex items-center justify-between text-xs text-white/55">
          <span>&copy; {{ currentYear }} {{ siteName }}</span>
          <span class="font-mono">POST /v1 · Web · CLI · MCP</span>
        </div>
      </section>

      <!-- Right Auth Form Column -->
      <section class="flex flex-col items-center justify-center px-4 py-8 sm:px-8 lg:col-span-5 lg:px-10">
        <!-- Mobile Brand Header -->
        <div v-if="settingsLoaded" class="mb-7 text-center lg:hidden">
          <div class="mb-3 inline-flex h-12 w-12 items-center justify-center overflow-hidden rounded-2xl border border-white/15 bg-[#0d0f19] shadow-[0_0_24px_rgba(139,92,246,0.34)]">
            <img :src="resolvedBrandLogo" alt="Logo" class="h-full w-full object-contain" />
          </div>
          <h1 class="text-2xl font-semibold tracking-tight text-[var(--us-text-primary)]">
            {{ siteName }}
          </h1>
          <p class="mt-1 text-xs text-[var(--us-text-secondary)]">
            {{
              isEnglish
                ? 'Chat & Code · Image · Video · Unified API'
                : '对话编程 · 图像创作 · 视频画布 · API 通用'
            }}
          </p>
        </div>

        <!-- Auth Form Card -->
        <div class="w-full max-w-[440px]">
          <div class="us-auth-card p-7 sm:p-9">
            <slot />
          </div>

          <!-- Footer Links -->
          <div class="mt-5 text-center text-sm text-[var(--us-text-secondary)]">
            <slot name="footer" />
          </div>

          <!-- Mobile Copyright -->
          <div class="mt-6 text-center text-xs text-[var(--us-text-muted)] lg:hidden">
            &copy; {{ currentYear }} {{ siteName }}. All rights reserved.
          </div>
        </div>
      </section>
    </div>
  </div>
</template>

<script setup lang="ts">
import '@/styles/user-shell.css'
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores'
import { sanitizeUrl } from '@/utils/url'
import { useUserShellTheme } from '@/composables/useUserShellTheme'
import { useUserUiVersion } from '@/composables/useUserUiVersion'
import { AUTH_SHOWCASE_SLIDES, BRAND_MEDIA, shouldPlayAmbientVideo } from '@/config/brandMedia'

const SLIDE_INTERVAL_MS = 5500

const appStore = useAppStore()
const { locale } = useI18n()
const { userTheme } = useUserShellTheme()
const { isNextUi, toggleUserUiVersion } = useUserUiVersion()

const enableAmbientVideo = ref(false)
const videoReady = ref(false)
const activeSlideIndex = ref(0)
const progressKey = ref(0)
let slideTimer: ReturnType<typeof setInterval> | null = null

const activeSlide = computed(() => AUTH_SHOWCASE_SLIDES[activeSlideIndex.value] ?? AUTH_SHOWCASE_SLIDES[0])

const siteName = computed(() => appStore.siteName || 'Sub2API')
const siteLogo = computed(() => sanitizeUrl(appStore.siteLogo || '', { allowRelative: true, allowDataUrl: true }))
const resolvedBrandLogo = computed(() => siteLogo.value || BRAND_MEDIA.brandMark)
const customSubtitle = computed(() => {
  const raw = appStore.cachedPublicSettings?.site_subtitle?.trim() || ''
  if (!raw || raw === 'Subscription to API Conversion Platform') return ''
  return raw
})
const settingsLoaded = computed(() => appStore.publicSettingsLoaded)
const isEnglish = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const currentYear = computed(() => new Date().getFullYear())

function stopSlideTimer() {
  if (slideTimer) {
    clearInterval(slideTimer)
    slideTimer = null
  }
}

function startSlideTimer() {
  stopSlideTimer()
  if (typeof window === 'undefined') return
  if (window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) return
  slideTimer = setInterval(() => {
    if (document.hidden) return
    activeSlideIndex.value = (activeSlideIndex.value + 1) % AUTH_SHOWCASE_SLIDES.length
    progressKey.value += 1
  }, SLIDE_INTERVAL_MS)
}

function selectSlide(idx: number) {
  activeSlideIndex.value = idx
  progressKey.value += 1
  startSlideTimer()
}

onMounted(() => {
  appStore.fetchPublicSettings()
  enableAmbientVideo.value = shouldPlayAmbientVideo()
  startSlideTimer()
})

onBeforeUnmount(() => {
  stopSlideTimer()
})
</script>
