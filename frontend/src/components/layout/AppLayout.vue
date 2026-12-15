<template>
  <div
    class="min-h-screen"
    :data-ui-shell="isUserShell ? 'user' : undefined"
    :data-user-theme="isUserShell ? userTheme : undefined"
    :class="isUserShell ? 'us-app-root' : 'bg-gray-50 dark:bg-dark-950'"
  >
    <!-- Background Decoration -->
    <div
      class="pointer-events-none fixed inset-0"
      :class="isUserShell ? 'user-shell-ambient' : 'bg-mesh-gradient'"
    ></div>

    <!-- Sidebar -->
    <AppSidebar />

    <!-- Main Content Area -->
    <div
      class="relative min-h-screen min-w-0 transition-all duration-300"
      :class="[
        isUserTopShell
          ? ''
          : sidebarCollapsed
            ? 'lg:ml-[72px]'
            : 'lg:ml-64'
      ]"
    >
      <!-- Header -->
      <AppHeader />

      <!-- Main Content -->
      <main
        :class="
          compact
            ? 'px-3 pt-2.5 pb-4 md:px-5 md:pt-3 md:pb-5 lg:px-6 lg:pt-3.5 lg:pb-6'
            : isUserTopShell
              ? 'mx-auto w-full max-w-[1380px] px-4 py-6 sm:px-6 lg:px-8 lg:py-7'
              : 'p-4 md:p-6 lg:p-8'
        "
      >
        <slot />
      </main>
    </div>

    <!-- Global Collectible Card Album Hardcover Book Modal -->
    <CardAlbumBookModal />
  </div>
</template>

<script setup lang="ts">
import '@/styles/onboarding.css'
import '@/styles/user-shell.css'
import { computed, onBeforeUnmount, onMounted, watchEffect } from 'vue'
import { useRoute } from 'vue-router'
import { useAppStore } from '@/stores'
import { useAuthStore } from '@/stores/auth'
import { useOnboardingTour } from '@/composables/useOnboardingTour'
import { useOnboardingStore } from '@/stores/onboarding'
import { useUserShellTheme } from '@/composables/useUserShellTheme'
import { useUserUiVersion } from '@/composables/useUserUiVersion'
import AppSidebar from './AppSidebar.vue'
import AppHeader from './AppHeader.vue'
import CardAlbumBookModal from '@/components/rewards/CardAlbumBookModal.vue'

withDefaults(defineProps<{ compact?: boolean }>(), { compact: false })

const route = useRoute()
const appStore = useAppStore()
const authStore = useAuthStore()
const { userTheme } = useUserShellTheme()
const { isNextUi } = useUserUiVersion()
const sidebarCollapsed = computed(() => appStore.sidebarCollapsed)
const isAdmin = computed(() => authStore.user?.role === 'admin')
const isUserShell = computed(() => !route.path.startsWith('/admin') && isNextUi.value)
const isUserTopShell = computed(() => isUserShell.value)

const { replayTour } = useOnboardingTour({
  storageKey: isAdmin.value ? 'admin_guide' : 'user_guide',
  autoStart: true
})

const onboardingStore = useOnboardingStore()

watchEffect(() => {
  if (typeof document === 'undefined') return
  const root = document.documentElement
  if (isUserShell.value) {
    root.dataset.activeShell = 'user'
    root.dataset.activeUserTheme = userTheme.value
  } else {
    delete root.dataset.activeShell
    delete root.dataset.activeUserTheme
    if (typeof window !== 'undefined') {
      const savedTheme = (() => {
        try {
          return window.localStorage?.getItem('theme')
        } catch {
          return null
        }
      })()
      if (savedTheme === 'dark') {
        root.classList.add('dark')
      } else if (savedTheme === 'light') {
        root.classList.remove('dark')
      } else {
        const prefersDark =
          typeof window.matchMedia === 'function' &&
          window.matchMedia('(prefers-color-scheme: dark)').matches
        root.classList.toggle('dark', prefersDark)
      }
    }
  }
})

onBeforeUnmount(() => {
  if (typeof document === 'undefined') return
  delete document.documentElement.dataset.activeShell
  delete document.documentElement.dataset.activeUserTheme
})

onMounted(() => {
  onboardingStore.setReplayCallback(replayTour)
  // Style A user shell defaults to dark theater when no explicit user preference exists
  if (isUserShell.value && typeof window !== 'undefined' && !window.localStorage?.getItem('theme')) {
    document.documentElement.classList.add('dark')
  }
})

defineExpose({ replayTour })
</script>
