<template>
  <!-- 后台内嵌形态:?embedded=1 且已登录,套完整后台布局 -->
  <AppLayout v-if="isEmbedded">
    <ModelPlazaContent :response="data" :loading="loading" :error="loadFailed" embedded />
  </AppLayout>

  <!-- 独立形态:自带导航条(logo/站名 + 登录/回后台) -->
  <div
    v-else
    data-ui-shell="user"
    :data-user-theme="userTheme"
    class="relative min-h-screen"
  >
    <div class="user-shell-ambient pointer-events-none fixed inset-0"></div>
    <div class="relative z-10">
      <PlazaNavBar />
      <main class="mx-auto max-w-7xl px-4 py-6 sm:px-6 lg:px-8 lg:py-8">
        <ModelPlazaContent :response="data" :loading="loading" :error="loadFailed" />
      </main>
    </div>
  </div>
</template>

<script setup lang="ts">
import '@/styles/user-shell.css'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import PlazaNavBar from '@/components/modelPlaza/PlazaNavBar.vue'
import ModelPlazaContent from '@/components/modelPlaza/ModelPlazaContent.vue'
import { getModelPlaza, type ModelPlazaResponse } from '@/api/modelPlaza'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { useUserShellTheme } from '@/composables/useUserShellTheme'
import { useLocaleChange } from '@/composables/useLocaleChange'

const route = useRoute()
const appStore = useAppStore()
const authStore = useAuthStore()
const { userTheme } = useUserShellTheme()
const props = defineProps<{ embedded?: boolean }>()

// embedded=1 但未登录(如转发的链接)自动降级为独立形态。
const isEmbedded = computed(() => (props.embedded || route.query.embedded === '1') && authStore.isAuthenticated)

const data = ref<ModelPlazaResponse | null>(null)
const loading = ref(true)
const loadFailed = ref(false)

let timer: ReturnType<typeof setInterval> | undefined
const controller = new AbortController()
let refreshing = false
async function refresh() {
  if (refreshing || document.hidden) return
  refreshing = true
  try {
    data.value = await getModelPlaza({ signal: controller.signal })
    loadFailed.value = false
  } catch {
    if (controller.signal.aborted) return
    if (!data.value) loadFailed.value = true
    else data.value = { ...data.value, status_unavailable: true, groups: data.value.groups.map(group => ({ ...group, availability: undefined })) }
  } finally {
    loading.value = false
    refreshing = false
  }
}
function onVisible() { if (!document.hidden) void refresh() }
onMounted(() => {
  // 独立形态导航条需要站点名/Logo;有 __APP_CONFIG__ 注入时同步命中缓存。
  void appStore.fetchPublicSettings()
  void refresh()
  timer = setInterval(() => { void refresh() }, 60_000)
  document.addEventListener('visibilitychange', onVisible)
})
useLocaleChange(() => { void refresh() })
onUnmounted(() => { clearInterval(timer); controller.abort(); document.removeEventListener('visibilitychange', onVisible) })
</script>
