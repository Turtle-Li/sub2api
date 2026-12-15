<template>
  <AppLayout>
    <div class="mx-auto max-w-6xl space-y-4 pb-8">
      <div class="flex items-center justify-between">
        <router-link
          to="/games"
          class="inline-flex items-center gap-1 rounded-full border border-gray-200/80 bg-white px-3.5 py-1.5 text-xs font-medium text-gray-600 transition-colors hover:bg-gray-50 dark:border-white/[0.1] dark:bg-[#1b202e]/90 dark:text-[#c7cedd] dark:hover:bg-white/[0.08] dark:hover:text-white"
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
