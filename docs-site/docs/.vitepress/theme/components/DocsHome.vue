<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vitepress'
import {
  Search,
  ArrowRight,
  ExternalLink,
  Sparkles,
  Terminal,
  Clapperboard,
  ShieldAlert,
  BookOpen,
  X,
  FileText,
} from 'lucide-vue-next'
import kbBundle from '../../../../kb-engine/generated/ttapi-kb.mjs'
import { HybridKBRetriever } from '../../../../kb-engine/retriever'
import { TTAPI_KB_PROFILE } from '../../../../kb-engine/profiles/ttapi'
import type { KBChunk, KBFaqItem } from '../../../../kb-engine/types'

interface BentoCard {
  title: string
  badge: string
  desc: string
  image: string
  href: string
  links: Array<{ label: string; href: string }>
}

interface ShowcaseCase {
  id: string
  tag: string
  title: string
  desc: string
  model: string
  image: string
  href: string
}

const quickPills = [
  { label: '3 分钟快速接入', href: '/guide/quickstart' },
  { label: 'CC Switch 一键导入', href: '/integrations/cc-switch' },
  { label: 'Seedance / 可灵视频', href: '/models/video' },
  { label: 'TTAPI CLI 安装', href: '/cli/' },
  { label: '429 / 403 报错排查', href: '/faq/error-codes' },
  { label: '团队钱包与并发', href: '/account/wallet-routing' },
]

const bentoCards: BentoCard[] = [
  {
    title: '快速开始与客户端接入',
    badge: '新手必看',
    desc: '选好模型与分组、创建 API 密钥，通过 CC Switch、Codex、Claude Code、Cherry Studio 或 MCP 几分钟跑通。',
    image: '/docs-art/bento-quickstart.webp',
    href: '/guide/quickstart',
    links: [
      { label: '3 分钟快速接入 & CC Switch', href: '/guide/quickstart' },
      { label: 'Cursor / Cline / OpenCode / SDK', href: '/integrations/third-party-tools' },
      { label: '高阶 API：缓存、推理与批量生图', href: '/integrations/advanced-api' },
    ],
  },
  {
    title: '模型能力与实时计费',
    badge: '实时同步',
    desc: '对话、生图、生视频、配音 TTS、声纹克隆与 AI BGM 五大能力全览，清晰透明的倍率、按秒计费与自动退款机制。',
    image: '/docs-art/bento-models.webp',
    href: '/models/overview',
    links: [
      { label: '全场景模型选型决策矩阵', href: '/models/selection-guide' },
      { label: '生视频模型手册（Seedance / 可灵 / Muse）', href: '/models/video' },
      { label: '模型广场与服务状态页读懂指南', href: '/guide/status-and-plaza' },
    ],
  },
  {
    title: '创意工作台与无限画布',
    badge: '多模态创作',
    desc: '无需写代码，在网页端玩转 Image Studio 连续改图、Video Studio 首尾帧视频、AI 导演分镜与一键成片导出。',
    image: '/docs-art/bento-studio.webp',
    href: '/studio/creative-canvas',
    links: [
      { label: '无限画布 · AI 导演与云端剪辑', href: '/studio/creative-canvas' },
      { label: '三大端到端短片实战配方', href: '/studio/workflow-recipes' },
      { label: '视觉 Prompt 与分镜实战手册', href: '/studio/prompt-playbook' },
    ],
  },
  {
    title: 'TTAPI CLI 与 Agent Skill',
    badge: 'v2.2.2',
    desc: '在终端与 AI Agent 中原生调用生图、生视频、配音、配乐与画布导出，支持 Linux 无头 Device Flow 与零扣费报价。',
    image: '/docs-art/bento-cli.webp',
    href: '/cli/',
    links: [
      { label: 'macOS / Linux / Windows 一键安装', href: '/cli/' },
      { label: 'AI Agent 自动化编排实战', href: '/cli/agent-workflows' },
      { label: 'CLI 命令全集与编排 JSON', href: '/cli/commands' },
    ],
  },
  {
    title: '配音、声纹克隆与 AI BGM',
    badge: 'Audio Studio',
    desc: '统一多平台 TTS 字符计费透明说明、个人与团队共享声纹克隆、以及支持旁白避让和高潮对齐的纯音乐配乐。',
    image: '/docs-art/bento-audio.webp',
    href: '/models/audio',
    links: [
      { label: '千问 vs Gemini TTS 字符计费差异', href: '/models/audio#tts-字符计费规则' },
      { label: '自定义声纹克隆与配额管理', href: '/models/audio#自定义声纹克隆' },
      { label: 'AI BGM 独享纯音乐与画布防冲突静音', href: '/models/audio#ai-bgm-与备胎池' },
    ],
  },
  {
    title: '团队协作、返佣与排障中心',
    badge: '运维与售后',
    desc: '团队统一 API Key 钱包、50 并发池、免登录 Key 查用量、会员与推广返佣，以及全场景错误码与网络排障。',
    image: '/docs-art/bento-team.webp',
    href: '/account/teams',
    links: [
      { label: '团队统一 Key 钱包路由与并发', href: '/account/wallet-routing' },
      { label: '免登录查 Key 用量 & 会员推广返佣', href: '/account/profile-and-security' },
      { label: '错误码 / 客户端 / 账务专项 FAQ', href: '/faq/' },
    ],
  },
]

const showcaseCases: ShowcaseCase[] = [
  {
    id: 'scifi',
    tag: 'AI 导演 + 无限画布',
    title: '暴雨霓虹 · 电影感多镜头短片',
    desc: '一句话生成 4 镜分镜脚本、逐镜配音与防冲突纯音乐，一键云端轻合成成片。',
    model: 'Seedance 2.5 · Creative Canvas',
    image: '/docs-art/case-scifi.webp',
    href: '/studio/creative-canvas',
  },
  {
    id: 'ceramic',
    tag: '电商与静物大片',
    title: '黑釉手冲 · 商品微距运镜',
    desc: '首尾帧精准锁定器物轮廓与晨光流态，杜绝画面漂移与细节畸变。',
    model: 'Kling 4.5 · 首尾帧控制',
    image: '/docs-art/case-ceramic.webp',
    href: '/studio/video-studio',
  },
  {
    id: 'fashion',
    tag: '多图参考一致性',
    title: '银白高定 · 角色与画风统一',
    desc: '用多图参考锁住主体形象与建筑光影，批量产出统一杂志级质感片段。',
    model: 'Seedance 2.5 Portrait · 多图参考',
    image: '/docs-art/case-fashion.webp',
    href: '/studio/prompt-playbook',
  },
  {
    id: 'nature',
    tag: '长时长航拍镜头',
    title: '破晓黑滩 · 4–30s 连续动感',
    desc: '按秒透明计费与超长连贯运动镜头，适配横屏宣传片与竖屏信息流。',
    model: 'Muse Video 2 · 4–30s',
    image: '/docs-art/case-nature.webp',
    href: '/models/video',
  },
]

const hotFaqs = [
  { q: '模型维护、突然下线或 Seedance 排队很久怎么办？', href: '/faq/service-incidents-and-daily-issues' },
  { q: 'Codex 断连、报 1013 或长对话 Compact 报错怎么排查？', href: '/faq/coding-and-chat-daily' },
  { q: 'Seedance 传真人照片被审核拦截怎么办？', href: '/faq/creative-studio-daily' },
  { q: '为什么账户有钱，生视频或配音却提示余额不足？', href: '/faq/account-security-and-billing-daily' },
  { q: '点击“导入到 CCS”没有反应？', href: '/integrations/cc-switch#导入无反应怎么办' },
  { q: '401 / 403 / 429 报错分别怎么查？', href: '/faq/error-codes' },
]

const router = useRouter()

const homeRetriever = new HybridKBRetriever(
  kbBundle.chunks as KBChunk[],
  kbBundle.faqs as KBFaqItem[],
  TTAPI_KB_PROFILE
)

interface InlineSearchItem {
  id: string
  title: string
  section: string
  category: string
  route: string
  snippet: string
}

const searchQuery = ref('')
const searchOpen = ref(false)
const activeIndex = ref(0)
const searchComposing = ref(false)
let searchLastCompEnd = 0
const searchWrapRef = ref<HTMLElement | null>(null)
const searchInputRef = ref<HTMLInputElement | null>(null)

const searchResults = computed<InlineSearchItem[]>(() => {
  const q = searchQuery.value.trim()
  if (!q) return []
  const res = homeRetriever.search(q, { topK: 8 })
  const seen = new Set<string>()
  const items: InlineSearchItem[] = []
  for (const h of res.hits) {
    const key = h.route || h.id
    if (seen.has(key)) continue
    seen.add(key)
    const rawSnippet = h.content
      .replace(/^问：.*\n答：/, '')
      .replace(/```[\s\S]*?```/g, ' ')
      .replace(/[#>*`]/g, ' ')
      .replace(/\s+/g, ' ')
      .trim()
    items.push({
      id: h.id,
      title: h.title,
      section: h.section,
      category: h.category,
      route: h.route,
      snippet: rawSnippet.length > 96 ? `${rawSnippet.slice(0, 96)}…` : rawSnippet,
    })
  }
  return items
})

watch(searchQuery, () => {
  activeIndex.value = 0
  if (searchQuery.value.trim().length > 0) {
    searchOpen.value = true
  }
})

function escapeHtml(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

function highlightMatch(text: string): string {
  const safe = escapeHtml(text)
  const terms = searchQuery.value
    .trim()
    .split(/\s+/)
    .filter((t) => t.length > 0)
    .slice(0, 4)
  if (terms.length === 0) return safe
  const pattern = terms
    .map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))
    .join('|')
  return safe.replace(new RegExp(`(${pattern})`, 'gi'), '<mark class="tt-search-mark">$1</mark>')
}

function goResult(routePath: string) {
  searchOpen.value = false
  void router.go(routePath)
}

function clearSearch() {
  searchQuery.value = ''
  activeIndex.value = 0
  searchInputRef.value?.focus()
}

function askAssistantFromSearch() {
  const q = searchQuery.value.trim()
  searchOpen.value = false
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent('ttapi:open-ai-support', { detail: { query: q } }))
  }
}

function onSearchCompositionStart() {
  searchComposing.value = true
}

function onSearchCompositionEnd() {
  searchComposing.value = false
  searchLastCompEnd = typeof performance !== 'undefined' ? performance.now() : Date.now()
}

function onSearchKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    searchOpen.value = false
    searchInputRef.value?.blur()
    return
  }
  const now = typeof performance !== 'undefined' ? performance.now() : Date.now()
  const isImeEvent = e.isComposing || searchComposing.value || e.keyCode === 229 || now - searchLastCompEnd < 80
  if (isImeEvent) return

  const list = searchResults.value
  if (e.key === 'ArrowDown') {
    if (list.length === 0) return
    e.preventDefault()
    searchOpen.value = true
    activeIndex.value = (activeIndex.value + 1) % list.length
    return
  }
  if (e.key === 'ArrowUp') {
    if (list.length === 0) return
    e.preventDefault()
    searchOpen.value = true
    activeIndex.value = (activeIndex.value - 1 + list.length) % list.length
    return
  }
  if (e.key === 'Enter') {
    if (list.length > 0) {
      e.preventDefault()
      const target = list[activeIndex.value] || list[0]
      if (target) goResult(target.route)
    } else if (searchQuery.value.trim()) {
      e.preventDefault()
      askAssistantFromSearch()
    }
  }
}

function onOutsideClick(e: MouseEvent) {
  const target = e.target as Node | null
  if (!target || !searchWrapRef.value) return
  if (!searchWrapRef.value.contains(target)) {
    searchOpen.value = false
  }
}

function onGlobalShortcut(e: KeyboardEvent) {
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
    e.preventDefault()
    e.stopImmediatePropagation()
    searchOpen.value = true
    searchInputRef.value?.focus()
    searchInputRef.value?.select()
  }
}

onMounted(() => {
  document.addEventListener('mousedown', onOutsideClick)
  window.addEventListener('keydown', onGlobalShortcut, true)
})

onBeforeUnmount(() => {
  document.removeEventListener('mousedown', onOutsideClick)
  window.removeEventListener('keydown', onGlobalShortcut, true)
})
</script>

<template>
  <div class="tt-home">
    <!-- Hero Stage -->
    <section class="tt-hero">
      <div class="tt-hero-ambient" aria-hidden="true"></div>
      <div class="tt-container tt-hero-inner">
        <div class="tt-hero-top-pills">
          <div class="tt-hero-badge">
            <Sparkles :size="14" />
            <span>TTAPI 官方文档中心</span>
          </div>
          <a
            href="https://ttapi.cloud/status"
            target="_blank"
            rel="noopener"
            class="tt-hero-status-pill"
          >
            <span class="tt-live-dot" aria-hidden="true"></span>
            <span>模型服务状态</span>
            <ExternalLink :size="12" class="tt-hero-status-ext" />
          </a>
        </div>

        <h1 class="tt-hero-title">
          一站掌握 <span>TTAPI</span> 全线能力
        </h1>

        <p class="tt-hero-sub">
          覆盖 3 分钟客户端/API 接入、全系列对话与多模态模型计费、创意工作台、TTAPI CLI 自动化、团队钱包与常见报错排障。
        </p>

        <!-- Inline Spotlight Search with Dropdown Results -->
        <div ref="searchWrapRef" class="tt-search-wrap" :class="{ 'is-open': searchOpen }">
          <div class="tt-search-spotlight">
            <Search :size="18" class="tt-search-icon" />
            <input
              ref="searchInputRef"
              v-model="searchQuery"
              type="search"
              autocomplete="off"
              spellcheck="false"
              class="tt-search-input"
              placeholder="搜索指南、模型名称（如 Seedance / GPT / Claude）、CLI 命令或报错码…"
              aria-label="搜索官方文档"
              @focus="searchOpen = true"
              @compositionstart="onSearchCompositionStart"
              @compositionend="onSearchCompositionEnd"
              @keydown="onSearchKeydown"
            />
            <div class="tt-search-suffix">
              <button
                v-if="searchQuery"
                type="button"
                class="tt-search-clear"
                aria-label="清空搜索"
                @click="clearSearch"
              >
                <X :size="15" />
              </button>
              <span v-else class="tt-search-kbd">⌘ K</span>
            </div>
          </div>

          <div
            v-if="searchOpen && (searchQuery.trim().length > 0)"
            class="tt-search-dropdown"
            role="listbox"
            aria-label="搜索结果"
          >
            <div v-if="searchResults.length > 0" class="tt-search-list">
              <button
                v-for="(item, idx) in searchResults"
                :key="item.id + item.route"
                type="button"
                role="option"
                :aria-selected="idx === activeIndex"
                class="tt-search-item"
                :class="{ 'is-active': idx === activeIndex }"
                @mouseenter="activeIndex = idx"
                @mousedown.prevent="goResult(item.route)"
              >
                <div class="tt-search-item-head">
                  <span class="tt-search-item-cat">
                    <FileText :size="12" />
                    {{ item.category }}
                  </span>
                  <span class="tt-search-item-title" v-html="highlightMatch(item.title === item.section ? item.title : `${item.title} · ${item.section}`)"></span>
                </div>
                <p v-if="item.snippet" class="tt-search-item-snippet" v-html="highlightMatch(item.snippet)"></p>
              </button>
            </div>

            <div v-else class="tt-search-empty">
              未找到与「{{ searchQuery.trim() }}」直接匹配的文档内容，试试换个关键词，或直接向智能客服提问。
            </div>

            <div class="tt-search-foot">
              <span class="tt-search-foot-hint">↑↓ 切换 · Enter 打开 · Esc 关闭</span>
              <button type="button" class="tt-search-ask-btn" @mousedown.prevent="askAssistantFromSearch">
                <Sparkles :size="13" />
                <span>直接问智能客服</span>
              </button>
            </div>
          </div>
        </div>

        <div class="tt-quick-pills">
          <span class="tt-quick-label">热门直达：</span>
          <a v-for="pill in quickPills" :key="pill.href" :href="pill.href" class="tt-pill-link">
            {{ pill.label }}
          </a>
        </div>

        <div class="tt-hero-cta">
          <a href="https://ttapi.cloud/model-plaza" target="_blank" rel="noopener" class="tt-btn-secondary">
            <span>查看实时模型广场</span>
            <ExternalLink :size="15" />
          </a>
          <a href="/guide/quickstart" class="tt-btn-primary">
            <BookOpen :size="16" />
            <span>3 分钟快速接入</span>
            <ArrowRight :size="16" />
          </a>
          <a href="https://ttapi.cloud/dashboard" target="_blank" rel="noopener" class="tt-btn-secondary">
            <span>进入 TTAPI 控制台</span>
            <ExternalLink :size="15" />
          </a>
        </div>
      </div>
    </section>

    <!-- Core Documentation Bento Grid -->
    <section class="tt-section">
      <div class="tt-container">
        <div class="tt-section-head">
          <div>
            <p class="tt-eyebrow">DOCUMENTATION HUB</p>
            <h2>按模块快速查阅</h2>
          </div>
          <p class="tt-section-desc">
            每个板块按“快速上手、进阶配置、常见问题”编排，方便随时查阅。
          </p>
        </div>

        <div class="tt-bento-grid">
          <article v-for="card in bentoCards" :key="card.title" class="tt-bento-card">
            <a :href="card.href" class="tt-bento-cover">
              <img :src="card.image" :alt="card.title" loading="lazy" class="no-zoom" />
              <span class="tt-bento-badge">{{ card.badge }}</span>
            </a>
            <div class="tt-bento-body">
              <a :href="card.href" class="tt-bento-title">
                <h3>{{ card.title }}</h3>
                <ArrowRight :size="16" class="tt-bento-arrow" />
              </a>
              <p class="tt-bento-desc">{{ card.desc }}</p>
              <ul class="tt-bento-links">
                <li v-for="link in card.links" :key="link.href">
                  <a :href="link.href">{{ link.label }}</a>
                </li>
              </ul>
            </div>
          </article>
        </div>
      </div>
    </section>

    <!-- Jimeng-Style Creative Showcase Gallery -->
    <section class="tt-section tt-section--alt">
      <div class="tt-container">
        <div class="tt-section-head">
          <div>
            <p class="tt-eyebrow">CREATIVE PLAYBOOK</p>
            <h2>多模态创作实战案例</h2>
          </div>
          <a href="/studio/prompt-playbook" class="tt-link-more">
            查看全部视觉 Prompt 与分镜手册 <ArrowRight :size="15" />
          </a>
        </div>

        <div class="tt-showcase-grid">
          <a
            v-for="item in showcaseCases"
            :key="item.id"
            :href="item.href"
            class="tt-showcase-card"
          >
            <div class="tt-showcase-media">
              <img :src="item.image" :alt="item.title" loading="lazy" class="no-zoom" />
              <span class="tt-showcase-tag">{{ item.tag }}</span>
              <span class="tt-play-chip" aria-hidden="true">
                查看教程 →
              </span>
            </div>
            <div class="tt-showcase-info">
              <div class="tt-showcase-model">{{ item.model }}</div>
              <h3>{{ item.title }}</h3>
              <p>{{ item.desc }}</p>
            </div>
          </a>
        </div>
      </div>
    </section>

    <!-- Dual-Track Workflows: Developer vs Creator -->
    <section class="tt-section">
      <div class="tt-container">
        <div class="tt-dual-grid">
          <div class="tt-track-card">
            <div class="tt-track-icon tt-track-icon--sky">
              <Terminal :size="20" />
            </div>
            <p class="tt-eyebrow">FOR DEVELOPERS & AGENTS</p>
            <h3>开发者与 Agent 接入路径</h3>
            <p class="tt-track-desc">
              一套账户与 API Base URL 统一调度主流对话与多模态模型，同时支持 CLI 与 OAuth 2.1 MCP。
            </p>
            <ol class="tt-track-steps">
              <li>
                <strong>选型与查价</strong>：在 <a href="/models/overview">模型手册</a> 或 <a href="https://ttapi.cloud/model-plaza" target="_blank" rel="noopener">模型广场</a> 确认分组与协议。
              </li>
              <li>
                <strong>创建密钥 / CLI 授权</strong>：用 <a href="/integrations/cc-switch">CC Switch 一键导入</a>，或运行 <a href="/cli/">TTAPI CLI</a> 完成本机/Linux 设备码授权。
              </li>
              <li>
                <strong>接入编码工具</strong>：直连 <a href="/integrations/coding-clients">Codex / Claude Code / Gemini CLI / Cherry Studio</a> 或调用 <a href="/integrations/api-quickstart">/v1 标准协议</a>。
              </li>
            </ol>
          </div>

          <div class="tt-track-card">
            <div class="tt-track-icon tt-track-icon--mint">
              <Clapperboard :size="20" />
            </div>
            <p class="tt-eyebrow">FOR CREATORS & TEAMS</p>
            <h3>视觉创作者与团队工作流</h3>
            <p class="tt-track-desc">
              从灵感脚本到最终 MP4 成片，全部在浏览器工作台或团队共享空间内顺滑完成。
            </p>
            <ol class="tt-track-steps">
              <li>
                <strong>AI 导演搭分镜</strong>：在 <a href="/studio/creative-canvas">无限画布</a> 用一句话生成角色锚点与逐镜提示词。
              </li>
              <li>
                <strong>多模型生图与生视频</strong>：组合 <a href="/studio/image-studio">Image Studio</a> 锁角与 <a href="/studio/video-studio">Seedance / 可灵 / Muse</a> 首尾帧出片。
              </li>
              <li>
                <strong>配音配乐 + 一键成片</strong>：叠加 <a href="/models/audio">TTS 旁白 + 防冲突 BGM</a>，云端轻合成导出成片，团队共享 <a href="/account/wallet-routing">统一钱包与并发池</a>。
              </li>
            </ol>
          </div>
        </div>
      </div>
    </section>

    <!-- Hot FAQ + Knowledge Base Banner -->
    <section class="tt-section tt-section--last">
      <div class="tt-container">
        <div class="tt-faq-banner">
          <div class="tt-faq-left">
            <div class="tt-kb-label">
              <ShieldAlert :size="15" />
              <span>高频问题速查</span>
            </div>
            <h2>卡在哪一步？直接定位解决方案</h2>
            <p>
              整理了客户端接入、接口报错、计费核对与常见使用问题；如果还有疑问，也可以点右下角智能客服直接提问。
            </p>
            <div style="display:flex;flex-wrap:wrap;gap:10px;margin-top:18px;">
              <a href="/faq/" class="tt-btn-primary">
                进入完整 FAQ 中心 <ArrowRight :size="15" />
              </a>
              <a href="/faq/support" class="tt-btn-secondary">
                联系人工客服
              </a>
            </div>
          </div>

          <div class="tt-faq-list">
            <a v-for="item in hotFaqs" :key="item.href" :href="item.href" class="tt-faq-item">
              <span>{{ item.q }}</span>
              <ArrowRight :size="15" class="tt-faq-arrow" />
            </a>
          </div>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.tt-home {
  width: 100%;
  overflow-x: clip;
}

.tt-container {
  max-width: 1280px;
  margin: 0 auto;
  padding: 0 24px;
}

/* Hero */
.tt-hero {
  position: relative;
  z-index: 20;
  padding: 72px 0 60px;
  border-bottom: 1px solid var(--tt-border-subtle);
}

.tt-hero-ambient {
  position: absolute;
  inset: 0;
  background: var(--tt-hero-glow);
  pointer-events: none;
}

.tt-hero-inner {
  position: relative;
  z-index: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
}

.tt-hero-top-pills {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 10px;
  margin-bottom: 22px;
}

.tt-hero-badge {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  padding: 6px 14px;
  border-radius: 999px;
  border: 1px solid rgba(56, 189, 248, 0.28);
  background: var(--vp-c-brand-soft);
  color: var(--vp-c-brand-1);
  font-size: 12.5px;
  font-weight: 600;
}

.tt-hero-status-pill {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 6px 14px;
  border-radius: 999px;
  border: 1px solid rgba(16, 185, 129, 0.28);
  background: rgba(16, 185, 129, 0.08);
  color: var(--tt-text-primary) !important;
  font-size: 12.5px;
  font-weight: 600;
  text-decoration: none !important;
  transition: border-color 0.18s ease, background-color 0.18s ease, transform 0.18s ease;
}

.tt-hero-status-pill:hover {
  border-color: rgba(16, 185, 129, 0.55);
  background: rgba(16, 185, 129, 0.15);
  transform: translateY(-1px);
}

.tt-hero-status-ext {
  color: var(--tt-text-muted);
}

.tt-hero-title {
  margin: 0;
  font-size: clamp(29px, 5vw, 56px);
  line-height: 1.15;
  font-weight: 800;
  letter-spacing: -0.03em;
  text-wrap: balance;
  color: var(--tt-text-primary);
}

.tt-hero-title span {
  background: linear-gradient(120deg, var(--tt-accent-sky), var(--tt-accent-mint));
  -webkit-background-clip: text;
  background-clip: text;
  color: transparent;
}

.tt-hero-sub {
  max-width: 720px;
  margin: 18px auto 30px;
  font-size: 16.5px;
  line-height: 1.7;
  color: var(--tt-text-secondary);
}

.tt-search-wrap {
  position: relative;
  width: min(680px, 100%);
  z-index: 30;
}

.tt-search-spotlight {
  width: 100%;
  height: 52px;
  box-sizing: border-box;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 0 14px 0 16px;
  border-radius: 16px;
  border: 1px solid var(--tt-border-strong);
  background: var(--tt-surface-card);
  box-shadow: var(--tt-shadow-card);
  transition: border-color 0.2s ease, box-shadow 0.2s ease;
  text-align: left;
}

.tt-search-wrap.is-open .tt-search-spotlight,
.tt-search-spotlight:focus-within,
.tt-search-spotlight:hover {
  border-color: var(--vp-c-brand-1);
  box-shadow: var(--tt-shadow-hover);
}

.tt-search-icon {
  color: var(--vp-c-brand-1);
  flex-shrink: 0;
}

.tt-search-input {
  flex: 1;
  min-width: 0;
  height: 100%;
  padding: 0;
  margin: 0;
  border: none;
  outline: none;
  background: transparent;
  color: var(--tt-text-primary);
  font-size: 14.5px;
  line-height: 22px;
  font-family: inherit;
}

.tt-search-input::placeholder {
  color: var(--tt-text-muted);
}

.tt-search-input::-webkit-search-cancel-button {
  -webkit-appearance: none;
  appearance: none;
}

.tt-search-suffix {
  width: 44px;
  height: 28px;
  display: inline-flex;
  align-items: center;
  justify-content: flex-end;
  flex-shrink: 0;
}

.tt-search-clear {
  width: 26px;
  height: 26px;
  border-radius: 999px;
  border: none;
  background: var(--vp-c-bg-soft);
  color: var(--tt-text-muted);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  flex-shrink: 0;
  transition: color 0.15s ease, background-color 0.15s ease;
}

.tt-search-clear:hover {
  color: var(--tt-text-primary);
  background: var(--vp-c-brand-soft);
}

.tt-search-kbd {
  flex-shrink: 0;
  height: 26px;
  line-height: 24px;
  padding: 0 8px;
  box-sizing: border-box;
  border-radius: 7px;
  font-size: 12px;
  font-family: var(--vp-font-family-mono);
  color: var(--tt-text-secondary);
  background: var(--vp-c-bg-soft);
  border: 1px solid var(--tt-border-subtle);
}

.tt-search-dropdown {
  position: absolute;
  top: calc(100% + 8px);
  left: 0;
  right: 0;
  border-radius: 16px;
  border: 1px solid var(--tt-border-strong);
  background: var(--vp-c-bg-elv);
  box-shadow: 0 24px 64px -14px rgba(0, 0, 0, 0.55), 0 0 0 1px var(--tt-border-subtle);
  overflow: hidden;
  overscroll-behavior: contain;
  text-align: left;
  z-index: 40;
}

.tt-search-list {
  max-height: 390px;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 6px;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.tt-search-item {
  width: 100%;
  padding: 10px 12px;
  border-radius: 11px;
  border: 1px solid transparent;
  background: transparent;
  text-align: left;
  cursor: pointer;
  transition: background-color 0.14s ease, border-color 0.14s ease;
}

.tt-search-item:hover,
.tt-search-item.is-active {
  background: var(--vp-c-brand-soft);
  border-color: rgba(56, 189, 248, 0.28);
}

.tt-search-item-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.tt-search-item-cat {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  color: var(--vp-c-brand-1);
  background: var(--vp-c-bg-soft);
  border: 1px solid var(--tt-border-subtle);
  flex-shrink: 0;
}

.tt-search-item-title {
  font-size: 13.5px;
  font-weight: 650;
  color: var(--tt-text-primary);
  line-height: 1.4;
}

.tt-search-item-snippet {
  margin: 4px 0 0;
  font-size: 12.2px;
  line-height: 1.55;
  color: var(--tt-text-secondary);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.tt-search-dropdown :deep(.tt-search-mark) {
  background: rgba(56, 189, 248, 0.22);
  color: var(--vp-c-brand-1);
  border-radius: 3px;
  padding: 0 2px;
}

.tt-search-empty {
  padding: 22px 18px;
  font-size: 13px;
  line-height: 1.6;
  color: var(--tt-text-secondary);
  text-align: center;
}

.tt-search-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 9px 14px;
  border-top: 1px solid var(--tt-border-subtle);
  background: var(--vp-c-bg-soft);
}

.tt-search-foot-hint {
  font-size: 11.5px;
  color: var(--tt-text-muted);
}

.tt-search-ask-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 10px;
  border-radius: 999px;
  border: 1px solid rgba(56, 189, 248, 0.32);
  background: var(--vp-c-brand-soft);
  color: var(--vp-c-brand-1);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  transition: opacity 0.15s ease;
}

.tt-search-ask-btn:hover {
  opacity: 0.88;
}

.tt-quick-pills {
  margin-top: 16px;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 8px;
}

.tt-quick-label {
  font-size: 12.5px;
  color: var(--tt-text-muted);
}

.tt-pill-link {
  padding: 4px 12px;
  border-radius: 999px;
  font-size: 12.5px;
  font-weight: 500;
  color: var(--tt-text-secondary);
  background: var(--vp-c-bg-soft);
  border: 1px solid var(--tt-border-subtle);
  text-decoration: none;
  transition: all 0.16s ease;
}

.tt-pill-link:hover {
  color: var(--vp-c-brand-1);
  border-color: var(--vp-c-brand-1);
  background: var(--vp-c-brand-soft);
}

.tt-hero-cta {
  margin-top: 28px;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 14px;
}

.tt-hero-cta > a {
  min-height: 44px;
  min-width: 196px;
  justify-content: center;
  box-sizing: border-box;
}

.tt-btn-primary {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 11px 22px;
  border-radius: 999px;
  background: linear-gradient(135deg, #0284c7, #0d9488);
  color: #ffffff !important;
  font-size: 14px;
  font-weight: 650;
  text-decoration: none !important;
  box-shadow: 0 10px 26px -10px rgba(14, 165, 233, 0.55);
  transition: transform 0.18s ease, box-shadow 0.18s ease;
}

.tt-btn-primary:hover {
  transform: translateY(-1px);
  box-shadow: 0 14px 32px -10px rgba(45, 212, 191, 0.55);
}

.tt-btn-secondary {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 10px 20px;
  border-radius: 999px;
  border: 1px solid var(--tt-border-strong);
  background: var(--tt-surface-card);
  color: var(--tt-text-primary) !important;
  font-size: 14px;
  font-weight: 600;
  text-decoration: none !important;
  transition: border-color 0.18s ease, background-color 0.18s ease, transform 0.18s ease;
}

.tt-btn-secondary:hover {
  border-color: var(--vp-c-brand-1);
  background: var(--vp-c-brand-soft);
  transform: translateY(-1px);
}

.tt-live-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: #10b981;
  box-shadow: 0 0 0 4px rgba(16, 185, 129, 0.2);
}

/* Sections */
.tt-section {
  padding: 64px 0;
}

.tt-section--alt {
  background: var(--vp-c-bg-alt);
  border-top: 1px solid var(--tt-border-subtle);
  border-bottom: 1px solid var(--tt-border-subtle);
}

.tt-section--last {
  padding-bottom: 84px;
}

.tt-section-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 28px;
}

.tt-eyebrow {
  margin: 0 0 6px;
  font-size: 11.5px;
  font-weight: 700;
  letter-spacing: 0.12em;
  text-transform: uppercase;
  color: var(--vp-c-brand-1);
}

.tt-section-head h2 {
  margin: 0;
  font-size: clamp(24px, 3vw, 32px);
  font-weight: 750;
  letter-spacing: -0.025em;
  color: var(--tt-text-primary);
}

.tt-section-desc {
  max-width: 440px;
  margin: 0;
  font-size: 14.5px;
  line-height: 1.6;
  color: var(--tt-text-secondary);
}

.tt-link-more {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 14px;
  font-weight: 600;
  color: var(--vp-c-brand-1);
  text-decoration: none;
}

.tt-link-more:hover {
  text-decoration: underline;
}

/* Bento Cards */
.tt-bento-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 20px;
}

.tt-bento-card {
  display: flex;
  flex-direction: column;
  border-radius: 20px;
  border: 1px solid var(--tt-border-subtle);
  background: var(--tt-surface-card);
  box-shadow: var(--tt-shadow-card);
  overflow: hidden;
  transition: transform 0.22s ease, border-color 0.22s ease, box-shadow 0.22s ease;
}

.tt-bento-card:hover {
  transform: translateY(-3px);
  border-color: rgba(56, 189, 248, 0.34);
  box-shadow: var(--tt-shadow-hover);
}

.tt-bento-cover {
  position: relative;
  display: block;
  height: 148px;
  overflow: hidden;
  background: #0d121d;
}

.tt-bento-cover img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  transition: transform 0.4s ease;
}

.tt-bento-card:hover .tt-bento-cover img {
  transform: scale(1.04);
}

.tt-bento-badge {
  position: absolute;
  top: 12px;
  left: 12px;
  padding: 4px 10px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 650;
  color: #f8fafc;
  background: rgba(11, 14, 20, 0.72);
  border: 1px solid rgba(255, 255, 255, 0.16);
  backdrop-filter: blur(8px);
}

.tt-bento-body {
  padding: 20px;
  display: flex;
  flex-direction: column;
  flex: 1;
}

.tt-bento-title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  text-decoration: none;
  color: var(--tt-text-primary);
}

.tt-bento-title h3 {
  margin: 0;
  font-size: 17.5px;
  font-weight: 700;
  letter-spacing: -0.015em;
}

.tt-bento-arrow {
  color: var(--tt-text-muted);
  flex-shrink: 0;
  transition: transform 0.18s ease, color 0.18s ease;
}

.tt-bento-card:hover .tt-bento-arrow {
  transform: translateX(3px);
  color: var(--vp-c-brand-1);
}

.tt-bento-desc {
  margin: 10px 0 16px;
  font-size: 13.8px;
  line-height: 1.65;
  color: var(--tt-text-secondary);
}

.tt-bento-links {
  list-style: none;
  margin: auto 0 0;
  padding: 14px 0 0;
  border-top: 1px solid var(--tt-border-subtle);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.tt-bento-links a {
  display: flex;
  align-items: center;
  font-size: 13.2px;
  font-weight: 550;
  color: var(--vp-c-brand-1);
  text-decoration: none;
}

.tt-bento-links a::before {
  content: '›';
  margin-right: 7px;
  color: var(--tt-text-muted);
  font-weight: 700;
}

.tt-bento-links a:hover {
  text-decoration: underline;
}

/* Jimeng Showcase Gallery */
.tt-showcase-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 18px;
}

.tt-showcase-card {
  display: flex;
  flex-direction: column;
  border-radius: 18px;
  border: 1px solid var(--tt-border-subtle);
  background: var(--tt-surface-card);
  overflow: hidden;
  text-decoration: none;
  transition: transform 0.22s ease, border-color 0.22s ease, box-shadow 0.22s ease;
}

.tt-showcase-card:hover {
  transform: translateY(-3px);
  border-color: rgba(45, 212, 191, 0.38);
  box-shadow: var(--tt-shadow-hover);
}

.tt-showcase-media {
  position: relative;
  aspect-ratio: 16 / 10;
  overflow: hidden;
  background: #0a0d14;
}

.tt-showcase-media img {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  transition: transform 0.45s cubic-bezier(0.22, 1, 0.36, 1);
}

.tt-showcase-card:hover .tt-showcase-media img {
  transform: scale(1.06);
}

.tt-showcase-tag {
  position: absolute;
  top: 10px;
  left: 10px;
  z-index: 2;
  padding: 3px 9px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 650;
  color: #f8fafc;
  background: rgba(11, 14, 20, 0.72);
  border: 1px solid rgba(255, 255, 255, 0.14);
  backdrop-filter: blur(8px);
}

.tt-play-chip {
  position: absolute;
  right: 10px;
  bottom: 10px;
  z-index: 2;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 550;
  color: #e2e8f0;
  background: rgba(11, 14, 20, 0.74);
  backdrop-filter: blur(6px);
}

.tt-showcase-info {
  padding: 16px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.tt-showcase-model {
  font-size: 11.5px;
  font-family: var(--vp-font-family-mono);
  color: var(--tt-accent-mint);
}

.tt-showcase-info h3 {
  margin: 0;
  font-size: 15.5px;
  font-weight: 700;
  color: var(--tt-text-primary);
}

.tt-showcase-info p {
  margin: 0;
  font-size: 13px;
  line-height: 1.55;
  color: var(--tt-text-secondary);
}

/* Dual-Track */
.tt-dual-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 22px;
}

.tt-track-card {
  padding: 28px;
  border-radius: 22px;
  border: 1px solid var(--tt-border-subtle);
  background: var(--tt-surface-card);
  box-shadow: var(--tt-shadow-card);
}

.tt-track-icon {
  width: 42px;
  height: 42px;
  border-radius: 12px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  margin-bottom: 16px;
}

.tt-track-icon--sky {
  background: rgba(56, 189, 248, 0.14);
  color: var(--tt-accent-sky);
  border: 1px solid rgba(56, 189, 248, 0.24);
}

.tt-track-icon--mint {
  background: rgba(45, 212, 191, 0.14);
  color: var(--tt-accent-mint);
  border: 1px solid rgba(45, 212, 191, 0.24);
}

.tt-track-card h3 {
  margin: 0 0 8px;
  font-size: 21px;
  font-weight: 750;
  color: var(--tt-text-primary);
}

.tt-track-desc {
  margin: 0 0 18px;
  font-size: 14px;
  line-height: 1.65;
  color: var(--tt-text-secondary);
}

.tt-track-steps {
  margin: 0;
  padding-left: 20px;
  display: flex;
  flex-direction: column;
  gap: 12px;
  font-size: 14px;
  line-height: 1.65;
  color: var(--tt-text-secondary);
}

.tt-track-steps strong {
  color: var(--tt-text-primary);
}

.tt-track-steps a {
  color: var(--vp-c-brand-1);
  font-weight: 550;
  text-decoration: none;
}

.tt-track-steps a:hover {
  text-decoration: underline;
}

/* FAQ & KB Banner */
.tt-faq-banner {
  padding: 32px;
  border-radius: 24px;
  border: 1px solid var(--tt-border-subtle);
  background: linear-gradient(145deg, var(--tt-surface-card), var(--vp-c-bg-soft));
  display: grid;
  grid-template-columns: minmax(0, 1.05fr) minmax(0, 1fr);
  gap: 32px;
  align-items: center;
}

.tt-kb-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 11px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 650;
  color: var(--tt-accent-mint);
  background: rgba(45, 212, 191, 0.12);
  border: 1px solid rgba(45, 212, 191, 0.24);
  margin-bottom: 12px;
}

.tt-faq-left h2 {
  margin: 0 0 12px;
  font-size: 26px;
  font-weight: 750;
  letter-spacing: -0.02em;
  color: var(--tt-text-primary);
}

.tt-faq-left p {
  margin: 0;
  font-size: 14.5px;
  line-height: 1.7;
  color: var(--tt-text-secondary);
}

.tt-faq-left code {
  padding: 2px 6px;
  border-radius: 6px;
  font-size: 12.5px;
  background: var(--vp-c-bg-soft);
  border: 1px solid var(--tt-border-subtle);
}

.tt-faq-list {
  display: grid;
  gap: 10px;
}

.tt-faq-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 13px 16px;
  border-radius: 14px;
  border: 1px solid var(--tt-border-subtle);
  background: var(--tt-surface-card);
  color: var(--tt-text-primary);
  font-size: 14px;
  font-weight: 550;
  text-decoration: none;
  transition: border-color 0.18s ease, transform 0.18s ease, background-color 0.18s ease;
}

.tt-faq-item:hover {
  border-color: var(--vp-c-brand-1);
  background: var(--vp-c-brand-soft);
  transform: translateX(3px);
}

.tt-faq-arrow {
  color: var(--tt-text-muted);
  flex-shrink: 0;
}

@media (max-width: 1120px) {
  .tt-bento-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .tt-showcase-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 820px) {
  .tt-hero {
    padding: 46px 0 42px;
  }
  .tt-dual-grid,
  .tt-faq-banner {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 640px) {
  .tt-container {
    padding: 0 16px;
  }
  .tt-bento-grid,
  .tt-showcase-grid {
    grid-template-columns: 1fr;
  }
  .tt-search-kbd {
    display: none;
  }
  .tt-faq-banner {
    padding: 22px;
  }
}
</style>
