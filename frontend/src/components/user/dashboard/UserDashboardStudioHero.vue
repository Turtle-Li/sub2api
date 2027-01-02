<template>
  <section class="space-y-8">
    <!-- Unified Studio Hero Banner -->
    <div
      class="relative overflow-hidden rounded-2xl border border-white/[0.09] bg-[#141824] px-6 py-7 shadow-[inset_0_1px_0_rgba(255,255,255,0.07)] sm:px-8 sm:py-8"
      data-test="workspace-hero"
    >
      <img
        :src="BRAND_MEDIA.dashboardHeroBackdrop"
        alt=""
        aria-hidden="true"
        decoding="async"
        class="pointer-events-none absolute inset-0 h-full w-full object-cover opacity-30"
      />
      <div
        class="pointer-events-none absolute inset-0"
        style="
          background:
            radial-gradient(560px 260px at 14% 0%, rgba(139, 92, 246, 0.22), transparent 64%),
            radial-gradient(480px 240px at 88% 12%, rgba(56, 189, 248, 0.14), transparent 62%),
            linear-gradient(100deg, rgba(13, 16, 24, 0.88) 0%, rgba(13, 16, 24, 0.72) 52%, rgba(13, 16, 24, 0.94) 100%);
        "
      ></div>

      <div class="relative z-10 flex flex-col gap-7 lg:flex-row lg:items-center lg:justify-between">
        <!-- Left: Greeting & Primary Entry Actions -->
        <div class="max-w-xl space-y-3.5">
          <h1 class="text-2xl font-semibold tracking-[-0.025em] text-white sm:text-[32px] sm:leading-[1.16]">
            {{ isEn ? `Welcome back, ${displayName}` : `${displayName}，开始今天的创作与调用` }}
          </h1>
          <p class="max-w-lg text-[14px] leading-relaxed text-[#aeb6c8]">
            {{
              isEn
                ? 'One balance across built-in multimodal studios, native AI CLI workflows, and standard multi-model APIs.'
                : '同一账户余额直连全站多模态网页工坊、AI CLI 与标准多模型 API，即点即用。'
            }}
          </p>

          <div class="flex flex-wrap items-center gap-3 pt-1">
            <router-link
              :to="primaryStudioTarget"
              class="us-cta-light inline-flex items-center gap-2 rounded-full bg-white px-5 py-2.5 text-[13px] font-semibold text-[#0e1118] transition-all active:scale-[0.98]"
            >
              <span>{{ isEn ? 'Open Studio' : '进入创作工坊' }}</span>
              <svg class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.2">
                <path stroke-linecap="round" stroke-linejoin="round" d="M13.5 4.5L21 12m0 0l-7.5 7.5M21 12H3" />
              </svg>
            </router-link>
            <router-link
              to="/settings/cli"
              data-test="hero-cli-entry"
              class="inline-flex items-center gap-2 rounded-full border border-white/[0.14] bg-white/[0.06] px-4 py-2.5 text-[13px] font-medium text-[#e7ebf4] transition-colors hover:border-white/[0.26] hover:bg-white/[0.11] hover:text-white"
            >
              <Icon name="terminal" size="xs" />
              <span>{{ isEn ? 'AI CLI Setup' : 'AI CLI 接入' }}</span>
            </router-link>
            <router-link
              to="/keys"
              class="inline-flex items-center gap-1.5 rounded-full border border-white/[0.1] bg-transparent px-4 py-2.5 text-[13px] font-medium text-[#aeb6c8] transition-colors hover:border-white/[0.2] hover:bg-white/[0.05] hover:text-white"
            >
              <Icon name="key" size="xs" />
              <span>{{ isEn ? 'API Keys' : '密钥管理' }}</span>
            </router-link>
            <a
              v-if="docUrl"
              :href="docUrl"
              target="_blank"
              rel="noopener noreferrer"
              data-test="hero-docs-entry"
              class="inline-flex items-center gap-1.5 rounded-full border border-white/[0.1] bg-transparent px-4 py-2.5 text-[13px] font-medium text-[#aeb6c8] transition-colors hover:border-white/[0.2] hover:bg-white/[0.05] hover:text-white"
            >
              <Icon name="book" size="xs" />
              <span>{{ isEn ? 'Docs' : '使用文档' }}</span>
            </a>
          </div>
        </div>

        <!-- Right: Account Balance & Today Snapshot (No Nested Cards) -->
        <div
          class="flex flex-col gap-4 border-t border-white/[0.09] pt-5 lg:min-w-[332px] lg:border-l lg:border-t-0 lg:pl-7 lg:pt-0"
        >
          <div class="flex items-end justify-between gap-4">
            <div>
              <div class="text-[12px] font-medium text-[#8a94aa]">
                {{ isEn ? 'Available Balance' : '当前可用余额' }}
              </div>
              <div class="mt-1 font-mono text-[28px] font-semibold leading-none tracking-[-0.02em] text-white tabular-nums">
                {{ formatMoney(availableBalance) }}
              </div>
              <div
                v-if="frozenBalance > 0"
                class="mt-1.5 inline-flex items-center gap-1.5 text-[11.5px] font-medium text-amber-300"
              >
                <span class="h-1.5 w-1.5 rounded-full bg-amber-400"></span>
                <span>{{ isEn ? 'Frozen' : '冻结中' }} {{ formatMoney(frozenBalance) }}</span>
              </div>
            </div>

            <router-link
              v-if="paymentEnabled"
              to="/purchase"
              class="inline-flex shrink-0 items-center gap-1 rounded-full border border-violet-400/30 bg-violet-500/15 px-3.5 py-1.5 text-[12px] font-medium text-violet-200 transition-colors hover:border-violet-400/50 hover:bg-violet-500/25 hover:text-white"
            >
              <span>{{ isEn ? 'Top Up' : '充值与套餐' }}</span>
            </router-link>
          </div>

          <div class="grid grid-cols-3 gap-4 border-t border-white/[0.08] pt-3.5">
            <div>
              <div class="text-[11px] text-[#7f899f]">{{ isEn ? 'Today Calls' : '今日调用' }}</div>
              <div class="mt-1 font-mono text-[15px] font-semibold text-[#eef1f8] tabular-nums">
                <span v-if="loadingStats && !stats" class="inline-block h-4 w-10 animate-pulse rounded bg-white/10"></span>
                <template v-else>{{ formatCompactNumber(stats?.today_requests ?? 0) }}</template>
              </div>
            </div>
            <div>
              <div class="text-[11px] text-[#7f899f]">{{ isEn ? 'Today Spend' : '今日消耗' }}</div>
              <div class="mt-1 font-mono text-[15px] font-semibold text-[#eef1f8] tabular-nums">
                <span v-if="loadingStats && !stats" class="inline-block h-4 w-12 animate-pulse rounded bg-white/10"></span>
                <template v-else>{{ formatMoney(stats?.today_actual_cost ?? 0) }}</template>
              </div>
            </div>
            <div>
              <div class="text-[11px] text-[#7f899f]">{{ isEn ? 'Active Keys' : '活跃密钥' }}</div>
              <div class="mt-1 font-mono text-[15px] font-semibold text-[#eef1f8] tabular-nums">
                <span v-if="loadingStats && !stats" class="inline-block h-4 w-8 animate-pulse rounded bg-white/10"></span>
                <template v-else>{{ stats?.active_api_keys ?? 0 }}</template>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- Aggregated Web Studios Poster Showcase -->
    <div class="space-y-4">
      <div class="flex items-end justify-between gap-3">
        <div>
          <h2 class="text-[16px] font-semibold tracking-[-0.015em] text-white">
            {{ isEn ? 'Aggregated Web Studios' : '网页聚合工坊' }}
          </h2>
          <p class="mt-0.5 text-[12.5px] text-[#858fa6]">
            {{ isEn ? 'Multimodal web workspaces sharing your unified balance' : '打开即创作 · 与全站 API / CLI 共享同一余额与配额池' }}
          </p>
        </div>
        <router-link
          v-if="modelPlazaEnabled"
          :to="{ path: '/model-plaza', query: { embedded: '1' } }"
          class="inline-flex items-center gap-1 text-[12.5px] font-medium text-violet-300 transition-colors hover:text-violet-200"
        >
          <span>{{ isEn ? 'All Models & Rates' : '浏览全站模型与倍率' }}</span>
          <svg class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
            <path stroke-linecap="round" stroke-linejoin="round" d="M8.25 4.5l7.5 7.5-7.5 7.5" />
          </svg>
        </router-link>
      </div>

      <div
        class="grid grid-cols-1 gap-4 sm:grid-cols-2"
        :class="
          studioPosters.length >= 5
            ? 'md:grid-cols-3 lg:grid-cols-5'
            : studioPosters.length >= 4
              ? 'lg:grid-cols-4'
              : 'lg:grid-cols-3'
        "
      >
        <router-link
          v-for="item in studioPosters"
          :key="item.key"
          :to="item.to"
          class="group relative flex h-52 flex-col justify-between overflow-hidden rounded-2xl border border-white/[0.1] bg-[#121622] p-4 text-left transition-all duration-300 hover:-translate-y-0.5 hover:border-violet-400/45 hover:shadow-[0_20px_44px_rgba(0,0,0,0.48)] sm:h-56"
          @mouseenter="hoveredStudioKey = item.key"
          @mouseleave="hoveredStudioKey = hoveredStudioKey === item.key ? null : hoveredStudioKey"
          @focusin="hoveredStudioKey = item.key"
          @focusout="hoveredStudioKey = hoveredStudioKey === item.key ? null : hoveredStudioKey"
        >
          <img
            :src="item.image"
            :alt="item.title"
            decoding="async"
            class="absolute inset-0 h-full w-full object-cover opacity-95 transition-transform duration-500 ease-out group-hover:scale-[1.04] group-hover:opacity-100"
          />
          <video
            v-if="enableCardPreviewVideo && item.video && hoveredStudioKey === item.key"
            :src="item.video"
            :poster="item.image"
            autoplay
            muted
            loop
            playsinline
            preload="auto"
            aria-hidden="true"
            class="pointer-events-none absolute inset-0 h-full w-full object-cover opacity-100 transition-opacity duration-300"
          />
          <div
            class="absolute inset-0"
            style="
              background: linear-gradient(
                180deg,
                rgba(10, 12, 19, 0.08) 0%,
                rgba(10, 12, 19, 0.06) 38%,
                rgba(10, 12, 19, 0.64) 72%,
                rgba(10, 12, 19, 0.94) 100%
              );
            "
          ></div>

          <div class="relative z-10 flex items-center justify-between gap-2">
            <span class="rounded-full border border-white/[0.22] bg-black/55 px-2.5 py-0.5 text-[11px] font-medium text-white backdrop-blur-md">
              {{ item.badge }}
            </span>
            <span class="flex h-8 w-8 items-center justify-center rounded-full border border-white/[0.22] bg-black/50 text-white backdrop-blur-md transition-all duration-200 group-hover:border-white group-hover:bg-white group-hover:text-[#0e1118]">
              <svg class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.2">
                <path stroke-linecap="round" stroke-linejoin="round" d="M4.5 19.5l15-15m0 0H8.25m11.25 0v11.25" />
              </svg>
            </span>
          </div>

          <div class="relative z-10">
            <h3 class="text-[16px] font-semibold tracking-[-0.015em] text-white [text-shadow:0_1px_8px_rgba(0,0,0,0.55)]">
              {{ item.title }}
            </h3>
            <p class="mt-1 line-clamp-1 text-[12px] text-[#e2e8f5] [text-shadow:0_1px_6px_rgba(0,0,0,0.5)]">
              {{ item.desc }}
            </p>
          </div>
        </router-link>
      </div>
    </div>

    <!-- Live Inspiration & Tested Skill Library Showcase -->
    <DashboardLibraryShowcase />

    <!-- Compact Developer, CLI & Collaboration Entry Row -->
    <div class="space-y-4">
      <div class="flex items-end justify-between gap-3">
        <div>
          <h2 class="text-[16px] font-semibold tracking-[-0.015em] text-white">
            {{ isEn ? 'CLI, API & Workspace' : 'CLI 接入与常用入口' }}
          </h2>
          <p class="mt-0.5 text-[12.5px] text-[#858fa6]">
            {{ isEn ? 'Direct entry points for coding tools, keys, teams and detailed analytics' : '进入对应页面自动完成授权配置，减少手动复制与重复设置' }}
          </p>
        </div>
        <router-link
          to="/usage"
          class="inline-flex items-center gap-1 text-[12.5px] font-medium text-[#aeb6c8] transition-colors hover:text-white"
        >
          <span>{{ isEn ? 'Full Usage & Trends' : '完整用量与趋势' }}</span>
          <svg class="h-3.5 w-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
            <path stroke-linecap="round" stroke-linejoin="round" d="M8.25 4.5l7.5 7.5-7.5 7.5" />
          </svg>
        </router-link>
      </div>

      <div class="grid grid-cols-1 gap-3.5 md:grid-cols-3">
        <router-link
          v-for="entry in quickEntries"
          :key="entry.key"
          :to="entry.to"
          class="group flex items-center justify-between gap-4 rounded-2xl border border-white/[0.085] bg-[#161a26]/90 px-5 py-4 transition-all duration-200 hover:border-white/[0.18] hover:bg-[#1c2131]"
        >
          <div class="flex min-w-0 items-center gap-3.5">
            <span
              class="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl border border-white/[0.1] bg-white/[0.05] text-[#d6ddf0] transition-colors group-hover:border-violet-400/35 group-hover:bg-violet-500/15 group-hover:text-violet-200"
            >
              <Icon :name="entry.icon" size="sm" />
            </span>
            <div class="min-w-0">
              <div class="truncate text-[14px] font-semibold text-white">
                {{ entry.title }}
              </div>
              <div class="mt-0.5 truncate text-[12px] text-[#8b95ab]">
                {{ entry.desc }}
              </div>
            </div>
          </div>

          <svg
            class="h-4 w-4 shrink-0 text-[#6e778d] transition-all duration-200 group-hover:translate-x-0.5 group-hover:text-white"
            fill="none"
            viewBox="0 0 24 24"
            stroke="currentColor"
            stroke-width="2"
          >
            <path stroke-linecap="round" stroke-linejoin="round" d="M8.25 4.5l7.5 7.5-7.5 7.5" />
          </svg>
        </router-link>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import DashboardLibraryShowcase from './DashboardLibraryShowcase.vue'
import type { UserDashboardStats } from '@/api/usage'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'
import { formatDigitalHumanTierLabel, useFlagshipModels } from '@/features/model-catalog/flagships'
import { sanitizeUrl } from '@/utils/url'
import { BRAND_MEDIA, shouldPlayAmbientVideo } from '@/config/brandMedia'

defineProps<{
  stats?: UserDashboardStats | null
  loadingStats?: boolean
}>()

const { locale } = useI18n()
const { flagships } = useFlagshipModels()
const appStore = useAppStore()
const authStore = useAuthStore()
const enableCardPreviewVideo = ref(false)
const hoveredStudioKey = ref<string | null>(null)
const docUrl = computed(() => sanitizeUrl(appStore.cachedPublicSettings?.doc_url || appStore.docUrl || ''))

onMounted(() => {
  enableCardPreviewVideo.value = shouldPlayAmbientVideo()
})

const isEn = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const displayName = computed(() => authStore.user?.username || authStore.user?.email?.split('@')[0] || 'Creator')

const availableBalance = computed(
  () => Number(authStore.user?.balance || 0) + Math.max(0, Number(authStore.user?.bonus_balance || 0))
)
const frozenBalance = computed(() => Number(authStore.user?.frozen_balance || 0))
const paymentEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.payment))
const modelPlazaEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.modelPlaza))

function formatMoney(value: number): string {
  if (!Number.isFinite(value)) return '$0.00'
  return `$${value.toFixed(2)}`
}

function formatCompactNumber(value: number): string {
  if (!Number.isFinite(value)) return '0'
  if (value >= 1_000_000) return `${(value / 1_000_000).toFixed(1)}M`
  if (value >= 10_000) return `${(value / 1_000).toFixed(1)}K`
  return value.toLocaleString()
}

const studioPosters = computed(() => {
  const cards: Array<{
    key: string
    badge: string
    title: string
    desc: string
    image: string
    video?: string
    to: string | { path: string; query?: Record<string, string> }
  }> = []

  if (isFeatureFlagEnabled(FeatureFlags.creativeCanvas)) {
    cards.push({
      key: 'canvas',
      badge: isEn.value ? 'Infinite Canvas' : '无限画布',
      title: isEn.value ? 'Creative Canvas' : '创意无限画布',
      desc: isEn.value ? 'Node-based storyboard, video & music workflow' : '节点式分镜、图文视频与配乐编排',
      image: BRAND_MEDIA.sceneCanvas,
      video: BRAND_MEDIA.sceneCanvasVideo,
      to: '/creative-canvas',
    })
  }

  cards.push({
    key: 'image',
    badge: isEn.value ? 'Image Gallery' : '图像工坊',
    title: isEn.value ? 'Image Studio' : '生图工作台',
    desc: `${flagships.value.gptImage} · ${flagships.value.seedream}`,
    image: BRAND_MEDIA.sceneImage,
    video: BRAND_MEDIA.sceneImageVideo,
    to: '/image-studio',
  })

  if (isFeatureFlagEnabled(FeatureFlags.videoStudio)) {
    cards.push({
      key: 'video',
      badge: isEn.value ? 'Cinema Shots' : '视频导演',
      title: isEn.value ? 'Video Studio' : '视频工作台',
      desc: `${flagships.value.seedance} · ${isEn.value ? flagships.value.klingEn : flagships.value.klingZh}`,
      image: BRAND_MEDIA.sceneVideo,
      video: BRAND_MEDIA.sceneVideoVideo,
      to: '/video-studio',
    })
    cards.push({
      key: 'digital-human',
      badge: isEn.value ? 'Lip-Sync' : '数字人口播',
      title: isEn.value ? 'Digital Human' : '数字人工作台',
      desc: isEn.value
        ? `${formatDigitalHumanTierLabel(flagships.value.digitalHumanCount, true)} · Custom Voice Lip-Sync`
        : `${formatDigitalHumanTierLabel(flagships.value.digitalHumanCount, false)} · 专属声纹精准口播`,
      image: BRAND_MEDIA.sceneAudio,
      to: { path: '/video-studio', query: { mode: 'digital_human' } },
    })
  }

  if (isFeatureFlagEnabled(FeatureFlags.playground)) {
    cards.push({
      key: 'playground',
      badge: isEn.value ? 'Live Chat' : '模型调试',
      title: isEn.value ? 'Model Playground' : '在线调试台',
      desc: isEn.value ? 'Multi-model streaming compare' : '网页直连多模型流式实测',
      image: BRAND_MEDIA.scenePlayground,
      to: '/playground',
    })
  } else {
    cards.push({
      key: 'plaza',
      badge: isEn.value ? 'Live Pricing' : '透明目录',
      title: isEn.value ? 'Model Plaza' : '模型广场',
      desc: isEn.value ? 'Real-time rates & models' : '全线模型能力与实时倍率',
      image: BRAND_MEDIA.scenePlayground,
      to: { path: '/model-plaza', query: { embedded: '1' } },
    })
  }

  return cards.slice(0, 5)
})

const primaryStudioTarget = computed(() => studioPosters.value[0]?.to || '/image-studio')

const quickEntries = computed(() => {
  const entries: Array<{
    key: string
    icon: 'terminal' | 'key' | 'users' | 'chart'
    title: string
    desc: string
    to: string
  }> = [
    {
      key: 'cli',
      icon: 'terminal',
      title: isEn.value ? 'AI CLI Launchpad' : 'AI CLI 一键接入',
      desc: isEn.value ? 'Claude Code · Codex · Gemini CLI' : 'Claude Code · Codex · Gemini CLI 自动授权',
      to: '/settings/cli',
    },
    {
      key: 'keys',
      icon: 'key',
      title: isEn.value ? 'API Keys & Routing' : 'API 密钥与渠道',
      desc: isEn.value ? 'Manage keys, quotas and endpoints' : '创建专属密钥、分组配额与第三方客户端接入',
      to: '/keys',
    },
  ]

  if (isFeatureFlagEnabled(FeatureFlags.teamWorkspace)) {
    entries.push({
      key: 'teams',
      icon: 'users',
      title: isEn.value ? 'Team Workspace' : '团队工作区',
      desc: isEn.value ? 'Shared pool, seats & billing' : '多人协作、共享配额与席位管理',
      to: '/teams',
    })
  } else {
    entries.push({
      key: 'usage',
      icon: 'chart',
      title: isEn.value ? 'Usage & Analytics' : '使用记录与分析',
      desc: isEn.value ? 'Cost breakdown, trends & logs' : '查看调用趋势、模型消耗与请求明细',
      to: '/usage',
    })
  }

  return entries
})
</script>
