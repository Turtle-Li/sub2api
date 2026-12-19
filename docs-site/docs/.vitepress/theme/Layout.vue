<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import DefaultTheme from 'vitepress/theme'
import { useData, useRoute } from 'vitepress'
import {
  Sparkles,
  Copy,
  Check,
  ThumbsUp,
  ThumbsDown,
  ExternalLink,
  BookOpen,
} from 'lucide-vue-next'
import AiSupportDrawer from './components/AiSupportDrawer.vue'

const { Layout } = DefaultTheme
const { frontmatter, page } = useData()
const route = useRoute()

const copiedPage = ref(false)
const feedbackChoice = ref<'yes' | 'no' | null>(null)
const aiDrawerOpen = ref(false)
const pendingAiQuery = ref('')
const lightboxSrc = ref('')
const lightboxAlt = ref('')

const isDocPage = computed(() => frontmatter.value.layout !== 'page' && frontmatter.value.layout !== 'home')

const categoryLabel = computed(() => frontmatter.value.category || '')

watch(
  () => route.path,
  () => {
    feedbackChoice.value = null
    copiedPage.value = false
  }
)

async function copyPageForAi() {
  if (typeof window === 'undefined') return
  const mainEl = document.querySelector('.vp-doc')
  const title = frontmatter.value.title || page.value.title || 'TTAPI 文档'
  const url = window.location.href
  const textContent = (mainEl?.textContent || '').replace(/\n{3,}/g, '\n\n').trim()
  const payload = `# ${title}\n来源：${url}\n\n${textContent}`
  try {
    await navigator.clipboard.writeText(payload)
    copiedPage.value = true
    window.setTimeout(() => {
      copiedPage.value = false
    }, 2200)
  } catch {
    copiedPage.value = false
  }
}

function handleDocumentClick(event: MouseEvent) {
  const target = event.target as HTMLElement | null
  if (!target || target.tagName !== 'IMG') return
  if (target.classList.contains('no-zoom')) return
  if (!target.closest('.vp-doc')) return
  const img = target as HTMLImageElement
  lightboxSrc.value = img.currentSrc || img.src
  lightboxAlt.value = img.alt || ''
}

function handleKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    lightboxSrc.value = ''
    aiDrawerOpen.value = false
  }
}

function handleOpenAiSupport(event: Event) {
  const custom = event as CustomEvent<{ query?: string }>
  const q = custom?.detail?.query?.trim() || ''
  if (q) {
    pendingAiQuery.value = q
  }
  aiDrawerOpen.value = true
}

onMounted(() => {
  document.addEventListener('click', handleDocumentClick)
  document.addEventListener('keydown', handleKeydown)
  window.addEventListener('ttapi:open-ai-support', handleOpenAiSupport)
})

onUnmounted(() => {
  document.removeEventListener('click', handleDocumentClick)
  document.removeEventListener('keydown', handleKeydown)
  window.removeEventListener('ttapi:open-ai-support', handleOpenAiSupport)
})
</script>

<template>
  <Layout>
    <template #doc-before>
      <div v-if="isDocPage" class="tt-doc-meta-bar">
        <div class="tt-doc-meta-left">
          <span v-if="categoryLabel" class="tt-doc-pill tt-doc-pill--brand">
            <BookOpen :size="12" />
            {{ categoryLabel }}
          </span>
        </div>

        <div class="tt-doc-actions">
          <button type="button" class="tt-mini-btn" @click="copyPageForAi">
            <Check v-if="copiedPage" :size="13" />
            <Copy v-else :size="13" />
            <span>{{ copiedPage ? '已复制给 AI' : '复制本页给 AI' }}</span>
          </button>
          <a
            class="tt-mini-btn"
            href="https://ttapi.cloud/model-plaza"
            target="_blank"
            rel="noopener"
          >
            <span>模型广场</span>
            <ExternalLink :size="12" />
          </a>
        </div>
      </div>
    </template>

    <template #doc-after>
      <div v-if="isDocPage" class="tt-feedback-card">
        <div class="tt-feedback-row">
          <div>
            <div class="tt-feedback-title">这篇文档解决了你的问题吗？</div>
            <div class="tt-feedback-sub">你的反馈会帮助我们持续完善文档内容</div>
          </div>
          <div class="tt-feedback-btns">
            <button
              type="button"
              class="tt-feedback-btn"
              :class="{ 'is-active': feedbackChoice === 'yes' }"
              @click="feedbackChoice = 'yes'"
            >
              <ThumbsUp :size="14" />
              <span>有帮助</span>
            </button>
            <button
              type="button"
              class="tt-feedback-btn"
              :class="{ 'is-active': feedbackChoice === 'no' }"
              @click="feedbackChoice = 'no'"
            >
              <ThumbsDown :size="14" />
              <span>还需补充</span>
            </button>
          </div>
        </div>

        <div v-if="feedbackChoice === 'yes'" class="tt-feedback-note">
          <span>感谢反馈！继续探索相关教程，或在控制台直接发起调用。</span>
          <a class="tt-mini-btn" href="https://ttapi.cloud/dashboard" target="_blank" rel="noopener">
            前往控制台 <ExternalLink :size="12" />
          </a>
        </div>

        <div v-else-if="feedbackChoice === 'no'" class="tt-feedback-note">
          <span>如果遇到报错、扣费核对或配置未生效，可直接按标准排障模板联系客服处理。</span>
          <a class="tt-mini-btn" href="/faq/support">
            查看客服与排障模板
          </a>
        </div>
      </div>
    </template>

    <template #layout-bottom>
      <!-- Phase 2 Live AI Support Assistant FAB & Drawer -->
      <button
        type="button"
        class="tt-ai-fab"
        aria-label="打开 TTAPI AI 智能客服"
        @click="aiDrawerOpen = !aiDrawerOpen"
      >
        <span class="tt-ai-dot" aria-hidden="true"></span>
        <Sparkles :size="15" />
        <span>问 AI 客服</span>
      </button>

      <ClientOnly>
        <AiSupportDrawer
          :open="aiDrawerOpen"
          :initial-query="pendingAiQuery"
          @close="aiDrawerOpen = false"
          @consumed-initial-query="pendingAiQuery = ''"
        />
      </ClientOnly>

      <!-- Click-to-zoom image lightbox -->
      <div
        v-if="lightboxSrc"
        class="tt-lightbox"
        role="dialog"
        aria-label="图片放大预览"
        @click="lightboxSrc = ''"
      >
        <img :src="lightboxSrc" :alt="lightboxAlt" class="no-zoom" />
        <p v-if="lightboxAlt" class="tt-lightbox-caption">{{ lightboxAlt }}</p>
      </div>
    </template>
  </Layout>
</template>
