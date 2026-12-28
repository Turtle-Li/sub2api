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
        <slot v-if="standalone" />
        <RouterView v-else v-slot="{ Component, route: viewRoute }">
          <Transition name="shell-page" mode="out-in">
            <!-- Views may have fragment roots or teleports. Animate a single element. -->
            <div v-if="Component" :key="shellRouteKey(viewRoute)">
              <component :is="Component" :key="shellRouteKey(viewRoute)" />
            </div>
          </Transition>
        </RouterView>
      </main>
    </div>

    <!-- Global Collectible Card Album Hardcover Book Modal -->
    <CardAlbumBookModal />
  </div>
</template>

<script setup lang="ts">
import '@/styles/onboarding.css'
import '@/styles/user-shell.css'
import { computed, onBeforeUnmount, onMounted, provide, ref, watchEffect } from 'vue'
import { RouterView, useRoute } from 'vue-router'
import { APP_SHELL_HOST_KEY, shellRouteKey } from '@/composables/useAppShellHost'
import { useAppStore } from '@/stores'
import { useAuthStore } from '@/stores/auth'
import { useOnboardingTour } from '@/composables/useOnboardingTour'
import { useOnboardingStore } from '@/stores/onboarding'
import { useUserShellTheme } from '@/composables/useUserShellTheme'
import { useUserUiVersion } from '@/composables/useUserUiVersion'
import AppSidebar from './AppSidebar.vue'
import AppHeader from './AppHeader.vue'
import CardAlbumBookModal from '@/components/rewards/CardAlbumBookModal.vue'

const props = defineProps<{ standalone?: boolean; compact?: boolean }>()
const viewCompact = ref(false)
const compact = computed(() => props.standalone ? props.compact : viewCompact.value)
if (!props.standalone) provide(APP_SHELL_HOST_KEY, { compact: viewCompact })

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
    root.dataset.activeUserTheme = 'dark'
    root.classList.add('dark')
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
  if (isUserShell.value) {
    document.documentElement.classList.add('dark')
  }
})

defineExpose({ replayTour })
</script>

<style scoped>
.shell-page-leave-active {
  transition: opacity 45ms ease-out;
}

.shell-page-enter-active {
  transition:
    opacity 175ms cubic-bezier(0.22, 1, 0.36, 1),
    transform 175ms cubic-bezier(0.22, 1, 0.36, 1);
  will-change: opacity, transform;
}

.shell-page-enter-from {
  opacity: 0;
  transform: translateY(5px);
}

.shell-page-leave-to {
  opacity: 0;
}

@media (prefers-reduced-motion: reduce) {
  .shell-page-enter-active,
  .shell-page-leave-active {
    transition: none;
    transform: none;
    opacity: 1;
    will-change: auto;
  }
}
</style>
