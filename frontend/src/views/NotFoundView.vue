<template>
  <div
    class="relative flex min-h-screen items-center justify-center overflow-hidden bg-gray-50 px-4 py-12 dark:bg-[#131620]"
  >
    <!-- Soft Charcoal Diffused Ambient Glow -->
    <div class="pointer-events-none fixed inset-0 overflow-hidden" aria-hidden="true">
      <div
        class="absolute -left-32 -top-32 h-[420px] w-[420px] rounded-full bg-violet-500/[0.14] blur-[110px] dark:bg-violet-500/[0.2]"
      ></div>
      <div
        class="absolute -bottom-32 -right-32 h-[420px] w-[420px] rounded-full bg-sky-400/[0.11] blur-[110px] dark:bg-sky-400/[0.15]"
      ></div>
    </div>

    <div class="relative z-10 w-full max-w-lg rounded-3xl border border-gray-200/80 bg-white/95 px-7 py-10 text-center shadow-lg shadow-gray-900/[0.04] backdrop-blur-xl dark:border-white/[0.1] dark:bg-[#1b202e]/90 dark:shadow-[0_24px_64px_-24px_rgba(0,0,0,0.6),inset_0_1px_0_rgba(255,255,255,0.07)] sm:px-10">
      <!-- 404 Display -->
      <div class="mb-6">
        <div class="relative inline-block">
          <span class="select-none text-[8.5rem] font-bold leading-none tracking-tighter text-gray-100 dark:text-white/[0.06] sm:text-[10rem]"
            >404</span
          >
          <div class="absolute inset-0 flex items-center justify-center">
            <div
              class="flex h-20 w-20 items-center justify-center rounded-2xl bg-gradient-to-br from-violet-500 to-indigo-500 shadow-lg shadow-violet-500/30"
            >
              <svg
                class="h-10 w-10 text-white"
                fill="none"
                viewBox="0 0 24 24"
                stroke="currentColor"
                stroke-width="1.6"
              >
                <path
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  d="M12 9v3.75m-9.303 3.376c-.866 1.5.217 3.374 1.948 3.374h14.71c1.73 0 2.813-1.874 1.948-3.374L13.949 3.378c-.866-1.5-3.032-1.5-3.898 0L2.697 16.126zM12 15.75h.007v.008H12v-.008z"
                />
              </svg>
            </div>
          </div>
        </div>
      </div>

      <!-- Text Content -->
      <div class="mb-8 space-y-2">
        <h1 class="text-2xl font-bold tracking-tight text-gray-900 dark:text-white">
          {{ t('errors.pageNotFound') }}
        </h1>
        <p class="mx-auto max-w-sm text-sm leading-6 text-gray-500 dark:text-[#98a1b5]">
          {{ isEn ? "The page you are looking for doesn't exist or has been moved." : '你访问的页面不存在，或链接地址已发生变更' }}
        </p>
      </div>

      <!-- Action Buttons -->
      <div class="flex flex-col justify-center gap-3 sm:flex-row">
        <button @click="goBack" class="btn rounded-full border border-gray-200 bg-white px-6 text-gray-700 hover:bg-gray-50 dark:border-white/[0.12] dark:bg-white/[0.06] dark:text-[#e2e7f2] dark:hover:bg-white/[0.12]">
          <Icon name="arrowLeft" size="md" class="mr-2" />
          {{ isEn ? 'Go Back' : '返回上一页' }}
        </button>
        <router-link to="/dashboard" class="btn rounded-full bg-gray-900 px-6 font-semibold text-white hover:bg-gray-800 dark:bg-white dark:text-[#11141d] dark:hover:bg-[#edeff5]">
          <Icon name="home" size="md" class="mr-2" />
          {{ isEn ? 'Go to Dashboard' : '回到工作台' }}
        </router-link>
      </div>

      <!-- Home Link -->
      <p class="mt-7 text-xs text-gray-400 dark:text-[#858ea3]">
        <router-link
          to="/home"
          class="font-medium text-violet-600 transition-colors hover:text-violet-500 dark:text-violet-300 dark:hover:text-violet-200"
        >
          {{ isEn ? 'Back to Home' : '返回站点首页' }}
        </router-link>
      </p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import Icon from '@/components/icons/Icon.vue'

const { t, locale } = useI18n()
const router = useRouter()
const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))

function goBack(): void {
  router.back()
}
</script>
