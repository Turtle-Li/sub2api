<template>
  <div
    v-if="publicView"
    data-ui-shell="user"
    :data-user-theme="userTheme"
    :class="[{ dark: userTheme === 'dark' }, 'relative min-h-screen']"
  >
    <div class="user-shell-ambient pointer-events-none fixed inset-0"></div>
    <div class="relative z-10">
      <CatalogNavBar login-redirect="/status" />
      <main class="mx-auto max-w-7xl px-4 py-7 sm:px-6 lg:px-8 lg:py-9">
        <GroupStatusDashboard />
      </main>
    </div>
  </div>
  <AppLayout v-else>
    <GroupStatusDashboard />
  </AppLayout>
</template>

<script setup lang="ts">
import '@/styles/user-shell.css'
import AppLayout from '@/components/layout/AppLayout.vue'
import CatalogNavBar from '@/features/model-catalog/components/CatalogNavBar.vue'
import GroupStatusDashboard from '@/features/channel-monitor-v3/GroupStatusDashboard.vue'
import { useUserShellTheme } from '@/composables/useUserShellTheme'

defineProps<{ publicView?: boolean }>()
const { userTheme } = useUserShellTheme()
</script>
