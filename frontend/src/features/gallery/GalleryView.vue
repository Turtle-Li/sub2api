<template>
  <AppLayout v-if="authStore.isAuthenticated">
    <GalleryFeed />
  </AppLayout>

  <div
    v-else
    data-ui-shell="user"
    :data-user-theme="userTheme"
    :class="[{ dark: userTheme === 'dark' }, 'relative min-h-screen']"
  >
    <div class="user-shell-ambient pointer-events-none fixed inset-0"></div>
    <div class="relative z-10">
      <CatalogNavBar login-redirect="/gallery" />
      <main class="mx-auto max-w-[1440px] px-4 py-6 sm:px-6 lg:px-8 lg:py-8">
        <GalleryFeed />
      </main>
    </div>
  </div>
</template>

<script setup lang="ts">
import '@/styles/user-shell.css'
import AppLayout from '@/components/layout/AppLayout.vue'
import CatalogNavBar from '@/features/model-catalog/components/CatalogNavBar.vue'
import { useAuthStore } from '@/stores/auth'
import { useUserShellTheme } from '@/composables/useUserShellTheme'
import GalleryFeed from './GalleryFeed.vue'

const authStore = useAuthStore()
const { userTheme } = useUserShellTheme()
</script>
