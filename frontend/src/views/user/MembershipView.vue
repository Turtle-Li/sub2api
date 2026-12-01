<template>
  <AppLayout>
    <div class="mx-auto max-w-3xl space-y-4">
      <h1 class="text-xl font-semibold text-gray-900 dark:text-white lg:hidden">{{ t('membership.center') }}</h1>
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
