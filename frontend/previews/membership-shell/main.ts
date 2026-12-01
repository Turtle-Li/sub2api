import { createApp, h } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createWebHistory, RouterView } from 'vue-router'
import { i18n, setLocale } from '@/i18n'
import { apiClient } from '@/api/client'
import { useAppStore, useAuthStore } from '@/stores'
import DashboardView from '@/views/user/DashboardView.vue'
import '@/style.css'

const params = new URLSearchParams(location.search)
if (params.get('dark') === '1') document.documentElement.classList.add('dark')
const name = params.get('name') ?? '本地测试用户'
const user = { id: 1, username: name, email: 'member@example.test', role: 'user', balance: 128.5, frozen_balance: 0, concurrency: 2, status: 'active', avatar_url: '' }
const empty = { data: {} }
Object.assign(apiClient, {
  get: (url: string) => Promise.resolve(url.includes('/auth/me') ? { data: user } : url.includes('/usage') && !url.includes('stats') ? { data: { items: [], total: 0, trend: [], models: [] } } : empty),
  post: () => Promise.resolve(empty), put: () => Promise.resolve(empty), delete: () => Promise.resolve(empty),
})

async function start() {
  const pinia = createPinia(); setActivePinia(pinia)
  await setLocale(params.get('lang') === 'en' ? 'en' : 'zh')
  const auth = useAuthStore() as any
  auth.user = user
  auth.refreshUser = async () => user
  const app = useAppStore()
  if (params.get('collapsed') === '1') app.setSidebarCollapsed?.(true)
  const router = createRouter({ history: createWebHistory(), routes: [{ path: '/:p(.*)*', component: DashboardView, meta: { titleKey: 'dashboard.title', descriptionKey: 'dashboard.welcomeMessage' } }] })
  await router.push('/dashboard')
  createApp({ render: () => h(RouterView) }).use(pinia).use(i18n).use(router).mount('#app')
}
void start()
