<template>
  <AppLayout>
    <div class="mx-auto max-w-6xl space-y-4 pb-8">
      <div class="flex items-center justify-between">
        <router-link
          to="/games"
          class="inline-flex items-center gap-1 rounded-lg border border-gray-200 bg-white px-2.5 py-1 text-xs font-medium text-gray-600 transition-colors hover:bg-gray-50 dark:border-dark-700 dark:bg-dark-800 dark:text-dark-300 dark:hover:bg-dark-700"
        >
          ← {{ t('rewards.common.backToHub') }}
        </router-link>
      </div>

      <CardAlbumBook :is-modal="false" />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import CardAlbumBook from '@/components/rewards/CardAlbumBook.vue'

const { t } = useI18n()
</script>
