<template>
  <!-- Next-Gen Full-Bleed Jimeng-Style Split Theater Auth Layout -->
  <div
    data-ui-shell="auth"
    data-test="auth-next-shell"
    :data-user-theme="userTheme"
    class="us-auth-root relative min-h-screen overflow-hidden"
  >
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
          :ref="(el) => setSlideVideoRef(slide.id, el as HTMLVideoElement | null)"
          :src="slide.video"
          :poster="slide.poster"
          :autoplay="idx === activeSlideIndex"
          muted
          loop
          playsinline
          :preload="idx === activeSlideIndex ? 'auto' : 'metadata'"
          class="absolute inset-0 h-full w-full object-cover object-center transition-opacity duration-700"
          :class="readySlideVideos[slide.id] ? 'opacity-95' : 'opacity-0'"
          @canplay="markSlideVideoReady(slide.id)"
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
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores'
import { sanitizeUrl } from '@/utils/url'
import { useUserShellTheme } from '@/composables/useUserShellTheme'
import { AUTH_SHOWCASE_SLIDES, BRAND_MEDIA, shouldPlayAmbientVideo } from '@/config/brandMedia'

const SLIDE_INTERVAL_MS = 5500

const appStore = useAppStore()
const { locale } = useI18n()
const { userTheme } = useUserShellTheme()

const enableAmbientVideo = ref(false)
const readySlideVideos = ref<Record<string, boolean>>({})
const slideVideoEls = new Map<string, HTMLVideoElement>()
const activeSlideIndex = ref(0)
const progressKey = ref(0)
let slideTimer: ReturnType<typeof setInterval> | null = null

function setSlideVideoRef(id: string, el: HTMLVideoElement | null) {
  if (el) {
    slideVideoEls.set(id, el)
  } else {
    slideVideoEls.delete(id)
  }
}

function markSlideVideoReady(id: string) {
  if (!readySlideVideos.value[id]) {
    readySlideVideos.value = { ...readySlideVideos.value, [id]: true }
  }
}

function syncActiveSlidePlayback() {
  const activeId = activeSlide.value?.id
  const canPlay = enableAmbientVideo.value && userTheme.value !== 'light'
  for (const [id, video] of slideVideoEls.entries()) {
    if (canPlay && id === activeId) {
      Promise.resolve(video.play?.()).catch(() => {})
    } else {
      video.pause?.()
    }
  }
}

const activeSlide = computed(() => AUTH_SHOWCASE_SLIDES[activeSlideIndex.value] ?? AUTH_SHOWCASE_SLIDES[0])

const siteName = computed(() => appStore.siteName || 'TTAPI')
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

watch([activeSlideIndex, enableAmbientVideo, userTheme], () => {
  void nextTick(syncActiveSlidePlayback)
})

onMounted(() => {
  if (typeof document !== 'undefined') {
    document.documentElement.classList.add('dark')
  }
  appStore.fetchPublicSettings()
  enableAmbientVideo.value = shouldPlayAmbientVideo()
  startSlideTimer()
  void nextTick(syncActiveSlidePlayback)
})

onBeforeUnmount(() => {
  stopSlideTimer()
  for (const video of slideVideoEls.values()) {
    video.pause?.()
  }
  slideVideoEls.clear()
})
</script>
