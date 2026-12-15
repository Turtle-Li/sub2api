<template>
  <section class="space-y-6">
    <!-- Top Immersive Hub Stage: Primary CLI/API Integration + Quick Launch -->
    <div
      class="relative overflow-hidden rounded-3xl border border-gray-200/80 bg-white p-6 sm:p-8 dark:border-white/[0.11] dark:bg-[#1b202e]"
    >
      <!-- Ambient Cinema Poster Backdrop -->
      <img
        :src="BRAND_MEDIA.dashboardHeroBackdrop"
        alt=""
        aria-hidden="true"
        class="pointer-events-none absolute inset-0 hidden h-full w-full object-cover opacity-35 dark:block"
      />
      <div
        class="pointer-events-none absolute inset-0 hidden dark:block"
        style="
          background:
            radial-gradient(640px 260px at 18% 0%, rgba(139, 92, 246, 0.24), transparent 64%),
            radial-gradient(520px 260px at 88% 12%, rgba(56, 189, 248, 0.16), transparent 62%),
            linear-gradient(180deg, rgba(11, 12, 20, 0.42) 0%, rgba(11, 12, 20, 0.94) 100%);
        "
      ></div>

      <div class="relative z-10 flex flex-col gap-6 lg:flex-row lg:items-end lg:justify-between">
        <div class="max-w-2xl space-y-3">
          <div class="inline-flex items-center gap-2 rounded-full border border-violet-400/25 bg-violet-500/10 px-3 py-1 text-[11px] font-medium text-violet-700 dark:text-violet-300">
            <span class="h-1.5 w-1.5 rounded-full bg-emerald-400"></span>
            <span>{{ isEn ? 'Unified AI Routing & Multi-Studio Hub' : '全协议 AI 聚合路由 · CLI 与网页工坊一体工作站' }}</span>
          </div>

          <h1 class="text-2xl font-bold tracking-tight text-gray-900 sm:text-[32px] sm:leading-[1.15] dark:text-white">
            {{ isEn ? `Welcome back, ${displayName}` : `${displayName}，全线 AI 能力已就绪` }}
          </h1>
          <p class="text-sm leading-relaxed text-gray-500 dark:text-zinc-400">
            {{
              isEn
                ? 'Connect Claude Code, Codex or any OpenAI-compatible CLI in seconds, or jump straight into Infinite Canvas, Image and Video Studios below.'
                : '一套余额直接接入 Claude Code、Codex、Gemini CLI 与任意客户端，下方同步聚合无限画布、生图、视频与模型调试工坊。'
            }}
          </p>
        </div>

        <div class="flex shrink-0 flex-wrap items-center gap-2.5">
          <router-link
            to="/settings/cli"
            class="inline-flex items-center gap-2 rounded-full bg-gray-900 px-5 py-2.5 text-xs font-semibold text-white shadow-sm transition-all hover:bg-gray-800 active:scale-[0.98] dark:bg-white dark:text-zinc-950 dark:hover:bg-zinc-200"
          >
            <span>{{ isEn ? 'One-Click CLI Setup' : 'CLI 一键接入' }}</span>
            <span aria-hidden="true">→</span>
          </router-link>
          <router-link
            to="/keys"
            class="inline-flex items-center gap-1.5 rounded-full border border-gray-200 bg-white/90 px-4 py-2.5 text-xs font-medium text-gray-800 transition-colors hover:border-gray-300 hover:bg-gray-50 dark:border-white/14 dark:bg-white/[0.06] dark:text-zinc-100 dark:hover:border-white/28 dark:hover:bg-white/[0.11]"
          >
            {{ isEn ? 'Manage API Keys' : '管理 API 密钥' }}
          </router-link>
        </div>
      </div>

      <!-- Interactive Quick CLI / Endpoint Switcher Dock (Primary Business C-Position) -->
      <div
        class="relative z-10 mt-6 rounded-2xl border border-gray-200/80 bg-gray-50/90 p-3 sm:px-4 sm:py-3.5 dark:border-white/[0.10] dark:bg-black/40 dark:backdrop-blur-md"
      >
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="flex flex-wrap items-center gap-1.5">
            <button
              v-for="preset in cliPresets"
              :key="preset.id"
              type="button"
              class="rounded-full px-3 py-1 text-[11.5px] font-medium transition-colors"
              :class="
                activePresetId === preset.id
                  ? 'bg-gray-900 text-white dark:bg-white dark:text-zinc-950'
                  : 'text-gray-500 hover:bg-gray-200/70 hover:text-gray-900 dark:text-zinc-400 dark:hover:bg-white/[0.07] dark:hover:text-white'
              "
              @click="activePresetId = preset.id"
            >
              {{ preset.label }}
            </button>
          </div>
          <span class="hidden font-mono text-[11px] text-gray-400 dark:text-zinc-500 md:inline">
            {{ activePreset.hint }}
          </span>
        </div>

        <div class="mt-2.5 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-gray-200/80 bg-white px-3.5 py-2.5 dark:border-white/[0.07] dark:bg-white/[0.03]">
          <code class="min-w-0 flex-1 truncate font-mono text-xs text-gray-800 dark:text-violet-200">
            {{ activePreset.snippet }}
          </code>
          <button
            type="button"
            class="shrink-0 rounded-full border border-gray-200 bg-gray-50 px-3 py-1 text-[11px] font-medium text-gray-700 transition-colors hover:border-gray-300 hover:text-gray-900 dark:border-white/14 dark:bg-white/[0.06] dark:text-zinc-200 dark:hover:border-white/30 dark:hover:text-white"
            @click="copySnippet"
          >
            {{ copied ? (isEn ? 'Copied' : '已复制') : (isEn ? 'Copy' : '复制命令') }}
          </button>
        </div>
      </div>
    </div>

    <!-- Jimeng-style Aggregated Web Studios Visual Poster Row -->
    <div class="space-y-3">
      <div class="flex items-center justify-between gap-2">
        <div class="flex items-center gap-2.5">
          <h2 class="text-sm font-semibold tracking-tight text-gray-900 dark:text-white">
            {{ isEn ? 'Aggregated Web Studios' : '网页聚合工坊' }}
          </h2>
          <span class="text-xs text-gray-400 dark:text-zinc-500">
            {{ isEn ? 'All built-in AI workspaces unified under one balance' : '即点即用 · 与 CLI 共享同一账户余额与配额池' }}
          </span>
        </div>
        <router-link
          :to="{ path: '/model-plaza', query: { embedded: '1' } }"
          class="text-xs font-medium text-violet-600 transition-colors hover:text-violet-500 dark:text-violet-300 dark:hover:text-violet-200"
        >
          {{ isEn ? 'Browse All Models →' : '浏览全部模型 →' }}
        </router-link>
      </div>

      <div
        class="grid grid-cols-1 gap-3.5 sm:grid-cols-2"
        :class="studioPosters.length >= 4 ? 'lg:grid-cols-4' : 'lg:grid-cols-3'"
      >
        <router-link
          v-for="item in studioPosters"
          :key="item.key"
          :to="item.to"
          class="group relative flex h-44 flex-col justify-between overflow-hidden rounded-2xl border border-gray-200/80 bg-zinc-950 p-4 text-left transition-all duration-300 hover:-translate-y-0.5 hover:border-violet-400/50 hover:shadow-[0_18px_42px_rgba(0,0,0,0.45)] dark:border-white/[0.10]"
        >
          <img
            :src="item.image"
            :alt="item.title"
            class="absolute inset-0 h-full w-full object-cover opacity-75 transition-transform duration-500 group-hover:scale-105 group-hover:opacity-90"
          />
          <div
            class="absolute inset-0"
            style="background: linear-gradient(180deg, rgba(7,8,13,0.18) 0%, rgba(7,8,13,0.45) 45%, rgba(7,8,13,0.94) 100%);"
          ></div>

          <div class="relative z-10 flex items-center justify-between gap-2">
            <span class="rounded-full border border-white/15 bg-black/45 px-2.5 py-0.5 text-[10.5px] font-medium text-white/90 backdrop-blur-md">
              {{ item.badge }}
            </span>
            <span class="flex h-7 w-7 items-center justify-center rounded-full border border-white/15 bg-black/40 text-xs text-white/80 backdrop-blur-md transition-all group-hover:bg-white group-hover:text-zinc-950">
              ↗
            </span>
          </div>

          <div class="relative z-10">
            <h3 class="text-[15px] font-bold tracking-tight text-white">
              {{ item.title }}
            </h3>
            <p class="mt-0.5 line-clamp-1 text-xs text-zinc-300/85">
              {{ item.desc }}
            </p>
          </div>
        </router-link>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'
import { BRAND_MEDIA } from '@/config/brandMedia'

const { locale } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()

const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const displayName = computed(() => authStore.user?.username || authStore.user?.email?.split('@')[0] || 'Creator')

const baseOrigin = computed(() => {
  const configured = appStore.cachedPublicSettings?.api_base_url?.trim()
  if (configured) return configured.replace(/\/+$/, '')
  if (typeof window !== 'undefined' && window.location?.origin) return window.location.origin
  return 'https://api.turtleroute.ai'
})

const cliPresets = computed(() => [
  {
    id: 'claude',
    label: 'Claude Code',
    hint: 'Anthropic Messages · Prompt Cache',
    snippet: `export ANTHROPIC_BASE_URL="${baseOrigin.value}" && export ANTHROPIC_AUTH_TOKEN="sk-..." && claude`,
  },
  {
    id: 'codex',
    label: 'Codex CLI',
    hint: 'OpenAI Responses · WebSocket',
    snippet: `export OPENAI_BASE_URL="${baseOrigin.value}/v1" && export OPENAI_API_KEY="sk-..." && codex`,
  },
  {
    id: 'gemini',
    label: 'Gemini CLI',
    hint: 'Gemini Native · 1M Context',
    snippet: `export GOOGLE_GEMINI_BASE_URL="${baseOrigin.value}" && export GEMINI_API_KEY="sk-..." && gemini`,
  },
  {
    id: 'endpoint',
    label: 'OpenAI Base URL',
    hint: 'Cursor · Cherry Studio · SDK',
    snippet: `${baseOrigin.value}/v1`,
  },
])

const activePresetId = ref('claude')
const activePreset = computed(() => cliPresets.value.find((p) => p.id === activePresetId.value) || cliPresets.value[0])
const copied = ref(false)

async function copySnippet() {
  try {
    await navigator.clipboard.writeText(activePreset.value.snippet)
    copied.value = true
    window.setTimeout(() => {
      copied.value = false
    }, 1800)
  } catch {
    // ignore clipboard errors
  }
}

const studioPosters = computed(() => {
  const cards: Array<{
    key: string
    badge: string
    title: string
    desc: string
    image: string
    to: string | { path: string; query?: Record<string, string> }
  }> = []

  if (isFeatureFlagEnabled(FeatureFlags.creativeCanvas)) {
    cards.push({
      key: 'canvas',
      badge: isEn.value ? 'Infinite Canvas' : '无限画布',
      title: isEn.value ? 'Creative Canvas' : '创意无限画布',
      desc: isEn.value ? 'Node-based multi-modal workflow' : '节点式图文视频串联编排',
      image: BRAND_MEDIA.sceneCanvas,
      to: '/creative-canvas',
    })
  }

  cards.push({
    key: 'image',
    badge: isEn.value ? 'Image Gallery' : '图像工坊',
    title: isEn.value ? 'Image Studio' : '生图工作台',
    desc: 'GPT Image 2.5 · Seedream 5.5',
    image: BRAND_MEDIA.sceneImage,
    to: '/image-studio',
  })

  if (isFeatureFlagEnabled(FeatureFlags.videoStudio)) {
    cards.push({
      key: 'video',
      badge: isEn.value ? 'Cinema Shots' : '视频导演',
      title: isEn.value ? 'Video Studio' : '视频工作台',
      desc: 'Seedance 2.5 · Kling 4.0',
      image: BRAND_MEDIA.sceneVideo,
      to: '/video-studio',
    })
  }

  if (isFeatureFlagEnabled(FeatureFlags.playground)) {
    cards.push({
      key: 'playground',
      badge: isEn.value ? 'Live Chat' : '模型调试',
      title: isEn.value ? 'Model Playground' : '在线调试台',
      desc: isEn.value ? 'Multi-model streaming compare' : '网页直连多模型流式实测',
      image: BRAND_MEDIA.sceneAudio,
      to: '/playground',
    })
  } else {
    cards.push({
      key: 'plaza',
      badge: isEn.value ? 'Live Pricing' : '透明目录',
      title: isEn.value ? 'Model Plaza' : '模型广场',
      desc: isEn.value ? 'Real-time rates & models' : '全线模型能力与实时倍率',
      image: BRAND_MEDIA.sceneAudio,
      to: { path: '/model-plaza', query: { embedded: '1' } },
    })
  }

  return cards.slice(0, 4)
})
</script>
