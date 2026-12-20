<template>
  <!-- Embedded inside authenticated user shell (?embedded=1) -->
  <AppLayout v-if="isEmbedded">
    <ModelCatalogContent :catalog="catalog" :loading="loading" :load-failed="loadFailed" @retry="refresh" />
  </AppLayout>

  <!-- Standalone Public Page -->
  <div
    v-else
    data-ui-shell="user"
    :data-user-theme="userTheme"
    :class="[{ dark: userTheme === 'dark' }, 'relative min-h-screen']"
  >
    <div class="user-shell-ambient pointer-events-none fixed inset-0"></div>
    <div class="relative z-10">
      <CatalogNavBar login-redirect="/model-plaza" />
      <main class="mx-auto max-w-7xl px-4 py-7 sm:px-6 lg:px-8 lg:py-9">
        <ModelCatalogContent :catalog="catalog" :loading="loading" :load-failed="loadFailed" @retry="refresh" />
      </main>
    </div>
  </div>
</template>

<script setup lang="ts">
import '@/styles/user-shell.css'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import CatalogNavBar from './components/CatalogNavBar.vue'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { useUserShellTheme } from '@/composables/useUserShellTheme'
import { useLocaleChange } from '@/composables/useLocaleChange'
import { getPublicModelCatalog, type PublicModelCatalog } from './api'
import ModelCatalogContent from './ModelCatalogContent.vue'

const props = defineProps<{ embedded?: boolean }>()

const route = useRoute()
const appStore = useAppStore()
const authStore = useAuthStore()
const { userTheme } = useUserShellTheme()

const isEmbedded = computed(
  () => (props.embedded || route.query.embedded === '1') && authStore.isAuthenticated
)

const catalog = ref<PublicModelCatalog | null>(null)
const loading = ref(true)
const loadFailed = ref(false)

const controller = new AbortController()
let refreshing = false

async function refresh() {
  if (refreshing) return
  refreshing = true
  try {
    catalog.value = await getPublicModelCatalog({ signal: controller.signal })
    loadFailed.value = false
  } catch {
    if (controller.signal.aborted) return
    if (!catalog.value) loadFailed.value = true
  } finally {
    loading.value = false
    refreshing = false
  }
}

onMounted(() => {
  void appStore.fetchPublicSettings()
  void refresh()
})

useLocaleChange(() => {
  void refresh()
})

onUnmounted(() => {
  controller.abort()
})
</script>
