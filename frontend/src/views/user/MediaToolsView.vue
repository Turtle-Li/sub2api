<template>
  <AppLayout compact>
    <MediaToolsWorkbench :key="auth.user?.id" :on-save-to-asset="save" />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import { useAuthStore } from '@/stores/auth'
import MediaToolsWorkbench from '@/features/media-tools/MediaToolsWorkbench.vue'
import { personalAssetSaver } from '@/features/media-tools/media'

const auth = useAuthStore()
const save = computed(() => auth.user?.id ? personalAssetSaver() : undefined)
</script>
