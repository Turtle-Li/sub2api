<template>
  <AppLayout compact>
    <PlaygroundWorkspace
      v-if="auth.isAuthenticated && auth.user && !sessionChanged"
      :key="auth.user.id"
    />
    <div
      v-else
      class="flex min-h-[360px] items-center justify-center rounded-2xl border border-slate-200/80 bg-white/75 p-6 text-sm text-slate-600 dark:border-white/10 dark:bg-slate-900/60 dark:text-slate-300"
      role="status"
    >
      {{ sessionChanged ? t('playground.onboarding.sessionChanged') : t('playground.onboarding.loginRequired') }}
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { getStoredUserID } from '@/api/tokenRefresh'
import AppLayout from '@/components/layout/AppLayout.vue'
import PlaygroundWorkspace from '@/features/playground/components/PlaygroundWorkspace.vue'
import { usePlaygroundStore } from '@/features/playground/usePlaygroundStore'
import type { PlaygroundMode } from '@/features/playground/types'
import { useAuthStore } from '@/stores/auth'

const { t } = useI18n()
const auth = useAuthStore()
const route = useRoute()
const store = usePlaygroundStore()
const sessionChanged = ref(false)

function parseDeepLink() {
  const rawGroupId = Number(route.query.groupId)
  const groupId = Number.isFinite(rawGroupId) && rawGroupId > 0 ? rawGroupId : null
  const modelName =
    typeof route.query.model === 'string' && route.query.model.trim()
      ? route.query.model.trim()
      : null
  const mode: PlaygroundMode | undefined =
    route.query.mode === 'compare' ? 'compare' : undefined
  return { groupId, modelName, mode }
}

function bootForCurrentUser() {
  const userId = auth.user?.id
  if (!auth.isAuthenticated || !userId || sessionChanged.value) return
  void store.initializeForUser(userId, parseDeepLink())
}

watch(
  () => auth.user?.id,
  (nextId, prevId) => {
    if (prevId !== undefined && nextId !== prevId) {
      store.teardownForSessionChange(nextId === undefined)
    }
    sessionChanged.value = false
    if (nextId) {
      bootForCurrentUser()
    }
  },
  { flush: 'sync' }
)

function onStorage(e: StorageEvent) {
  if (
    e.key === null ||
    (e.key === 'auth_token' && !e.newValue) ||
    (e.key === 'auth_user' && getStoredUserID(e.newValue) !== auth.user?.id)
  ) {
    store.teardownForSessionChange(e.key === 'auth_token' && !e.newValue)
    sessionChanged.value = true
  }
}

onMounted(() => {
  window.addEventListener('storage', onStorage)
  bootForCurrentUser()
})

onBeforeUnmount(() => {
  window.removeEventListener('storage', onStorage)
  store.stopAll()
})
</script>
