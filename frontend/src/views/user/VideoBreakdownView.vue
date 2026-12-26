<template>
  <AppLayout compact>
    <VideoBreakdownWorkbench :key="auth.user?.id" :board-id="boardId" />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import VideoBreakdownWorkbench from '@/features/video-breakdown/VideoBreakdownWorkbench.vue'
import { useAuthStore } from '@/stores/auth'

const auth = useAuthStore()
const route = useRoute()
const boardId = computed(() => typeof route.query.board === 'string' ? route.query.board.trim() || undefined : undefined)
</script>
