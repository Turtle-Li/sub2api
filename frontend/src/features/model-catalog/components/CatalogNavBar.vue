<template>
  <header
    class="sticky top-0 z-30 border-b border-gray-200/70 bg-white/85 backdrop-blur-md dark:border-white/[0.08] dark:bg-[rgba(13,16,24,0.82)]"
  >
    <div class="mx-auto flex max-w-7xl items-center justify-between gap-4 px-4 py-3 sm:px-6 lg:px-8">
      <!-- Left: Site Brand -->
      <RouterLink to="/" class="flex min-w-0 items-center gap-3 transition-opacity hover:opacity-90">
        <template v-if="settings">
          <span
            class="flex h-9 w-9 shrink-0 items-center justify-center overflow-hidden rounded-xl bg-white shadow-sm ring-1 ring-gray-200 dark:bg-white/[0.05] dark:ring-white/10"
          >
            <img :src="siteLogo || BRAND_MEDIA.brandMark" alt="Logo" class="h-full w-full object-contain" />
          </span>
          <span class="truncate text-base font-semibold tracking-tight text-gray-950 dark:text-white">
            {{ siteName }}
          </span>
        </template>
        <template v-else>
          <span class="h-9 w-9 shrink-0 animate-pulse rounded-xl bg-gray-200 dark:bg-white/10" aria-hidden="true"></span>
          <span class="h-5 w-28 animate-pulse rounded bg-gray-200 dark:bg-white/10" aria-hidden="true"></span>
        </template>
      </RouterLink>

      <!-- Center / Right: Unified Public Portal Switcher + Auth CTA -->
      <div class="flex items-center gap-3">
        <nav
          class="inline-flex items-center rounded-full border border-gray-200/80 bg-gray-100/80 p-0.5 text-xs font-medium dark:border-white/10 dark:bg-white/[0.04]"
          aria-label="Public navigation"
        >
          <RouterLink
            to="/gallery"
            data-test="catalog-nav-gallery"
            class="rounded-full px-3.5 py-1.5 transition-colors"
            :class="
              isGalleryRoute
                ? 'bg-gray-900 text-white shadow-sm dark:bg-white dark:text-zinc-950'
                : 'text-gray-600 hover:text-gray-950 dark:text-zinc-400 dark:hover:text-white'
            "
          >
            {{ t('gallery.title') }}
          </RouterLink>
          <RouterLink
            v-if="showModelPlaza"
            to="/model-plaza"
            class="rounded-full px-3.5 py-1.5 transition-colors"
            :class="
              isPlazaRoute
                ? 'bg-gray-900 text-white shadow-sm dark:bg-white dark:text-zinc-950'
                : 'text-gray-600 hover:text-gray-950 dark:text-zinc-400 dark:hover:text-white'
            "
          >
            {{ t('nav.modelPlaza') }}
          </RouterLink>
          <RouterLink
            to="/status"
            class="rounded-full px-3.5 py-1.5 transition-colors"
            :class="
              isStatusRoute
                ? 'bg-gray-900 text-white shadow-sm dark:bg-white dark:text-zinc-950'
                : 'text-gray-600 hover:text-gray-950 dark:text-zinc-400 dark:hover:text-white'
            "
          >
            {{ t('nav.channelStatus') }}
          </RouterLink>
          <a
            v-if="docUrl"
            :href="docUrl"
            target="_blank"
            rel="noopener noreferrer"
            data-test="catalog-nav-docs"
            class="rounded-full px-3.5 py-1.5 text-gray-600 transition-colors hover:text-gray-950 dark:text-zinc-400 dark:hover:text-white"
          >
            {{ t('modelCatalog.nav.docs') }}
          </a>
        </nav>

        <RouterLink
          v-if="isAuthenticated"
          :to="backTarget"
          class="inline-flex shrink-0 items-center justify-center rounded-full bg-gray-900 px-4 py-1.5 text-xs font-semibold text-white shadow-sm transition-all hover:bg-gray-800 active:scale-[0.98] dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200"
        >
          {{ t('modelCatalog.nav.dashboard') }}
        </RouterLink>
        <RouterLink
          v-else
          :to="{ path: '/login', query: { redirect: loginRedirect } }"
          class="inline-flex shrink-0 items-center justify-center rounded-full bg-gray-900 px-4 py-1.5 text-xs font-semibold text-white shadow-sm transition-all hover:bg-gray-800 active:scale-[0.98] dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200"
        >
          {{ t('modelCatalog.nav.login') }}
        </RouterLink>
      </div>
    </div>
  </header>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { sanitizeUrl } from '@/utils/url'
import { BRAND_MEDIA } from '@/config/brandMedia'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'

withDefaults(defineProps<{ loginRedirect?: string }>(), { loginRedirect: '/model-plaza' })

const route = useRoute()
const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()

const settings = computed(() => appStore.cachedPublicSettings)
const siteName = computed(() => settings.value?.site_name || 'Sub2API')
const siteLogo = computed(() =>
  sanitizeUrl(settings.value?.site_logo || '', { allowRelative: true, allowDataUrl: true })
)
const showModelPlaza = computed(() => settings.value?.model_plaza_enabled !== false)
const docUrl = computed(() => sanitizeUrl(settings.value?.doc_url || appStore.docUrl || ''))
const isAuthenticated = computed(() => authStore.isAuthenticated)
const backTarget = computed(() => (authStore.isAdmin ? '/admin/dashboard' : '/dashboard'))
const isGalleryRoute = computed(() => route.path.startsWith('/gallery'))
const isPlazaRoute = computed(() => route.path.startsWith('/model-plaza'))
const isStatusRoute = computed(() => route.path.startsWith('/status'))
</script>
