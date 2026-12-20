<template>
  <div
    role="group"
    :aria-label="switcherAriaLabel"
    data-test="locale-switcher"
    class="inline-flex shrink-0 items-center rounded-full border transition-colors"
    :class="[containerSizeClass, containerToneClass]"
  >
    <button
      v-for="item in orderedLocales"
      :key="item.code"
      type="button"
      :disabled="switching"
      :aria-pressed="isLocaleActive(item.code)"
      :title="item.name"
      :data-locale="item.code"
      :data-test="`locale-option-${item.code}`"
      @mouseenter="handlePreloadLocale(item.code)"
      @focus="handlePreloadLocale(item.code)"
      @click="selectLocale(item.code)"
      class="inline-flex items-center justify-center rounded-full font-semibold tracking-[0.01em] transition-all duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-violet-400/70 disabled:cursor-not-allowed disabled:opacity-60"
      :class="[
        itemSizeClass,
        isLocaleActive(item.code) ? activeItemToneClass : inactiveItemToneClass
      ]"
    >
      {{ formatLocaleShortLabel(item.code, item.name) }}
    </button>
  </div>
</template>

<script setup lang="ts">
import { ref, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { setLocale, preloadLocale, availableLocales } from '@/i18n'

const props = withDefaults(
  defineProps<{
    reloadOnChange?: boolean
    tone?: 'auto' | 'dark'
    size?: 'sm' | 'md' | 'lg'
  }>(),
  {
    reloadOnChange: false,
    tone: 'auto',
    size: 'md',
  },
)

const { locale } = useI18n()
const switching = ref(false)

const currentLocaleCode = computed(() => String(locale.value || 'en').toLowerCase())
const isDarkTone = computed(() => props.tone === 'dark')

// Keep Chinese first and English second for clean, predictable left-to-right scanning.
const orderedLocales = computed(() => {
  const priority = (code: string) => {
    if (code === 'zh') return 0
    if (code === 'en') return 1
    return 2
  }
  return [...availableLocales].sort((a, b) => priority(a.code) - priority(b.code))
})

const switcherAriaLabel = computed(() =>
  currentLocaleCode.value.startsWith('en') ? 'Switch language' : '切换界面语言',
)

const containerSizeClass = computed(() => {
  if (props.size === 'sm') return 'h-7 p-[2.5px]'
  if (props.size === 'lg') return 'h-[34px] p-[3px]'
  return 'h-8 p-[3px]'
})

const itemSizeClass = computed(() => {
  if (props.size === 'sm') return 'h-[21px] min-w-[28px] px-2 text-[11px]'
  if (props.size === 'lg') return 'h-[26px] min-w-[34px] px-2.5 text-[12px]'
  return 'h-6 min-w-[30px] px-2.5 text-[11.5px]'
})

const containerToneClass = computed(() =>
  isDarkTone.value
    ? 'border-white/[0.16] bg-[#0d1220]/50 backdrop-blur-md shadow-[inset_0_1px_0_rgba(255,255,255,0.08)]'
    : 'border-gray-200/90 bg-gray-100/85 shadow-[inset_0_1px_0_rgba(255,255,255,0.85)] dark:border-white/[0.14] dark:bg-white/[0.05] dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.06)]',
)

const activeItemToneClass = computed(() =>
  isDarkTone.value
    ? 'bg-white/[0.18] text-white shadow-[inset_0_1px_0_rgba(255,255,255,0.2),0_1px_2px_rgba(0,0,0,0.3)]'
    : 'bg-white text-gray-900 shadow-[0_1px_3px_rgba(15,23,42,0.1)] dark:bg-white/[0.16] dark:text-white dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.18),0_1px_2px_rgba(0,0,0,0.28)]',
)

const inactiveItemToneClass = computed(() =>
  isDarkTone.value
    ? 'text-[#9aa6be] hover:text-white'
    : 'text-gray-500 hover:text-gray-900 dark:text-[#8d98b0] dark:hover:text-white',
)

function isLocaleActive(code: string): boolean {
  return currentLocaleCode.value === code || currentLocaleCode.value.startsWith(`${code}-`)
}

function formatLocaleShortLabel(code: string, fallbackName: string): string {
  if (code === 'zh') return '中'
  if (code === 'en') return 'EN'
  return code ? code.toUpperCase() : fallbackName
}

function handlePreloadLocale(code: string) {
  if (isLocaleActive(code)) return
  preloadLocale?.(code)
}

async function selectLocale(code: string) {
  if (switching.value || isLocaleActive(code)) {
    return
  }
  switching.value = true
  try {
    await setLocale(code)
    if (props.reloadOnChange) {
      // 分组名称等内容由后端按请求语言返回，业务页通过整页刷新拉取新语言数据
      window.location.reload()
    }
  } finally {
    switching.value = false
  }
}
</script>
