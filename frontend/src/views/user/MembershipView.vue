<template>
  <AppLayout>
    <div class="mx-auto max-w-5xl space-y-6 pb-10">
      <header class="border-b border-gray-200/80 pb-5 dark:border-white/[0.08]">
        <h1 class="text-2xl font-semibold tracking-tight text-gray-900 dark:text-white sm:text-3xl">
          {{ t('membership.center') }}
        </h1>
      </header>
      <MembershipPanel v-if="auth.user" :key="auth.user.id" :user-id="auth.user.id" :can-edit="auth.isAdmin" />
    </div>
  </AppLayout>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import AppLayout from '@/components/layout/AppLayout.vue'
import MembershipPanel from '@/components/user/profile/MembershipPanel.vue'
const auth = useAuthStore()
const { t } = useI18n()
</script>
