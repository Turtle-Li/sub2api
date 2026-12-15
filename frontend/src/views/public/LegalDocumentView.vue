<template>
  <div class="relative min-h-screen overflow-x-hidden bg-gray-50 text-gray-900 dark:bg-[#131620] dark:text-white">
    <!-- Soft Charcoal Ambient Glow -->
    <div class="pointer-events-none fixed inset-0 z-0 hidden overflow-hidden dark:block" aria-hidden="true">
      <div class="absolute -left-24 -top-24 h-[400px] w-[400px] rounded-full bg-violet-500/[0.15] blur-[110px]" />
      <div class="absolute -right-20 top-12 h-[360px] w-[360px] rounded-full bg-sky-400/[0.11] blur-[110px]" />
    </div>

    <header class="sticky top-0 z-20 border-b border-gray-200/70 bg-white/80 backdrop-blur-xl dark:border-white/[0.08] dark:bg-[#131620]/80">
      <div class="mx-auto flex max-w-5xl items-center justify-between gap-4 px-4 py-3.5 sm:px-6">
        <RouterLink to="/home" class="flex min-w-0 items-center gap-3">
          <template v-if="settings">
            <span class="flex h-9 w-9 flex-shrink-0 items-center justify-center overflow-hidden rounded-xl border border-gray-200/80 bg-white shadow-sm dark:border-white/[0.12] dark:bg-white/[0.06]">
              <img :src="siteLogo || BRAND_MEDIA.brandMark" alt="Logo" class="h-full w-full object-contain" />
            </span>
            <span class="truncate text-base font-semibold tracking-tight text-gray-950 dark:text-white">
              {{ siteName }}
            </span>
          </template>
          <template v-else>
            <span class="h-9 w-9 flex-shrink-0 animate-pulse rounded-xl bg-gray-200 dark:bg-white/[0.08]" aria-hidden="true"></span>
            <span class="h-5 w-28 animate-pulse rounded bg-gray-200 dark:bg-white/[0.08]" aria-hidden="true"></span>
          </template>
        </RouterLink>
        <RouterLink
          to="/login"
          class="inline-flex flex-shrink-0 items-center justify-center rounded-full bg-gray-900 px-5 py-2 text-sm font-semibold text-white shadow-sm transition hover:bg-gray-800 dark:bg-white dark:text-[#11141d] dark:hover:bg-[#edeff5]"
        >
          {{ t('home.login') }}
        </RouterLink>
      </div>
    </header>

    <main class="relative z-10 mx-auto max-w-4xl px-4 py-8 sm:px-6 lg:py-12">
      <div v-if="loading" class="flex min-h-[320px] items-center justify-center">
        <div class="h-8 w-8 animate-spin rounded-full border-b-2 border-violet-500"></div>
      </div>

      <section
        v-else-if="loadError"
        class="rounded-3xl border border-red-200 bg-red-50/90 p-6 text-red-700 dark:border-red-400/25 dark:bg-red-500/15 dark:text-red-200"
      >
        <h1 class="text-lg font-semibold">{{ t('legal.loadFailed') }}</h1>
        <p class="mt-2 text-sm">{{ t('legal.retryLater') }}</p>
      </section>

      <section
        v-else-if="!currentDocument"
        class="rounded-3xl border border-gray-200/80 bg-white/95 p-6 dark:border-white/[0.095] dark:bg-[#1b202e]/90"
      >
        <div class="flex items-start gap-3">
          <span class="flex h-10 w-10 flex-shrink-0 items-center justify-center rounded-xl bg-gray-100 text-gray-600 dark:bg-white/[0.08] dark:text-[#c7cedd]">
            <Icon name="document" size="sm" />
          </span>
          <div>
            <h1 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('legal.notFound') }}</h1>
            <p class="mt-2 text-sm leading-6 text-gray-600 dark:text-[#b2b9c9]">
              {{ t('legal.notFoundDescription') }}
            </p>
          </div>
        </div>
      </section>

      <article v-else class="rounded-3xl border border-gray-200/80 bg-white/95 p-6 shadow-sm dark:border-white/[0.095] dark:bg-[#1b202e]/90 dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.06)] sm:p-10">
        <div class="mb-8 border-b border-gray-200/80 pb-6 dark:border-white/[0.08]">
          <div class="flex items-start gap-4">
            <span class="flex h-12 w-12 flex-shrink-0 items-center justify-center rounded-2xl border border-violet-200 bg-violet-50 text-violet-700 dark:border-violet-400/25 dark:bg-violet-500/15 dark:text-violet-300">
              <Icon :name="documentIcon" size="md" />
            </span>
            <div class="min-w-0">
              <p class="text-sm font-medium text-violet-700 dark:text-violet-300">{{ documentTypeLabel }}</p>
              <h1 class="mt-2 break-words text-2xl font-bold tracking-tight text-gray-950 dark:text-white sm:text-3xl">
                {{ currentDocument.title }}
              </h1>
              <p v-if="updatedAt" class="mt-3 text-sm text-gray-500 dark:text-[#98a1b5]">
                {{ t('legal.updatedAt', { date: updatedAt }) }}
              </p>
            </div>
          </div>
        </div>

        <div
          v-if="hasContent"
          class="legal-document-content"
          v-html="renderedHtml"
        ></div>
        <div
          v-else
          class="rounded-2xl border border-dashed border-gray-300 bg-gray-50/70 px-6 py-14 text-center text-sm text-gray-500 dark:border-white/[0.12] dark:bg-[#131723]/70 dark:text-[#98a1b5]"
        >
          {{ t('legal.empty') }}
        </div>
      </article>
    </main>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { BRAND_MEDIA } from '@/config/brandMedia'
import { getLocale } from '@/i18n'
import { sanitizeUrl } from '@/utils/url'
import { useAppStore } from '@/stores/app'
import type { LoginAgreementDocument } from '@/types'
import zhAdminCompliance from '../../../../docs/legal/admin-compliance.zh.md?raw'
import enAdminCompliance from '../../../../docs/legal/admin-compliance.en.md?raw'

type LegalDocumentIcon = 'document' | 'shield' | 'globe' | 'cog'

const route = useRoute()
const { t } = useI18n()
const appStore = useAppStore()
const settings = computed(() => appStore.cachedPublicSettings)
const loading = ref(!settings.value)
const loadError = ref(false)

marked.setOptions({
  breaks: true,
  gfm: true,
})

const documentId = computed(() => String(route.params.documentId || ''))
const isAdminComplianceDocument = computed(() => documentId.value === 'admin-compliance')
const documents = computed(() => settings.value?.login_agreement_documents ?? [])
const siteName = computed(() => settings.value?.site_name || 'Sub2API')
const siteLogo = computed(() => sanitizeUrl(settings.value?.site_logo || '', {
  allowRelative: true,
  allowDataUrl: true,
}))
const updatedAt = computed(() =>
  isAdminComplianceDocument.value ? '' : settings.value?.login_agreement_updated_at || ''
)
const documentTypeLabel = computed(() =>
  isAdminComplianceDocument.value ? t('legal.adminCompliance') : t('legal.loginAgreement')
)

const currentDocument = computed<LoginAgreementDocument | null>(() => {
  if (isAdminComplianceDocument.value) {
    return {
      id: 'admin-compliance',
      title: t('adminCompliance.title'),
      content_md: getLocale() === 'zh' ? zhAdminCompliance : enAdminCompliance
    }
  }
  const id = documentId.value
  if (!id) {
    return null
  }
  return documents.value.find((doc) => doc.id === id) ?? null
})

const hasContent = computed(() => Boolean(currentDocument.value?.content_md?.trim()))

const renderedHtml = computed(() => {
  const content = currentDocument.value?.content_md?.trim() || ''
  if (!content) {
    return ''
  }
  const html = marked.parse(content) as string
  return DOMPurify.sanitize(html)
})

const documentIcon = computed<LegalDocumentIcon>(() => {
  const title = currentDocument.value?.title || ''
  if (title.includes('政策') || title.includes('隐私')) {
    return 'shield'
  }
  if (title.includes('国家') || title.includes('地区')) {
    return 'globe'
  }
  if (title.includes('特定')) {
    return 'cog'
  }
  return 'document'
})

onMounted(async () => {
  loadError.value = false
  const loadedSettings = await appStore.fetchPublicSettings()
  if (!loadedSettings) {
    loadError.value = true
  }
  loading.value = false
})
</script>

<style scoped>
.legal-document-content {
  line-height: 1.75;
  overflow-wrap: anywhere;
  color: inherit;
}

.legal-document-content :deep(h1) {
  @apply mb-4 mt-8 border-b border-gray-200 pb-3 text-3xl font-bold dark:border-white/[0.08];
}

.legal-document-content :deep(h2) {
  @apply mb-3 mt-7 text-2xl font-bold;
}

.legal-document-content :deep(h3) {
  @apply mb-2 mt-6 text-xl font-semibold;
}

.legal-document-content :deep(h4) {
  @apply mb-2 mt-5 text-lg font-semibold;
}

.legal-document-content :deep(p) {
  @apply mb-4 text-gray-700 dark:text-[#d5dce8];
}

.legal-document-content :deep(a) {
  @apply text-violet-600 underline underline-offset-4 hover:text-violet-700 dark:text-violet-300 dark:hover:text-violet-200;
}

.legal-document-content :deep(ul) {
  @apply mb-4 list-disc pl-6;
}

.legal-document-content :deep(ol) {
  @apply mb-4 list-decimal pl-6;
}

.legal-document-content :deep(li) {
  @apply mb-1 text-gray-700 dark:text-[#d5dce8];
}

.legal-document-content :deep(blockquote) {
  @apply my-5 border-l-4 border-violet-300/70 pl-4 text-gray-600 dark:border-violet-400/40 dark:text-[#b2b9c9];
}

.legal-document-content :deep(code) {
  @apply rounded-md bg-gray-100 px-1.5 py-0.5 font-mono text-sm dark:bg-white/[0.08];
}

.legal-document-content :deep(pre) {
  @apply my-5 overflow-x-auto rounded-2xl border border-white/[0.08] bg-[#131723] p-4 text-gray-100;
}

.legal-document-content :deep(pre code) {
  @apply bg-transparent p-0 text-inherit;
}

.legal-document-content :deep(table) {
  @apply my-5 block w-full overflow-x-auto border-collapse;
}

.legal-document-content :deep(th) {
  @apply border border-gray-300 bg-gray-50 px-3 py-2 text-left font-semibold dark:border-white/[0.1] dark:bg-[#212636];
}

.legal-document-content :deep(td) {
  @apply border border-gray-300 px-3 py-2 dark:border-white/[0.08];
}

.legal-document-content :deep(img) {
  @apply my-5 h-auto max-w-full rounded-xl;
}

.legal-document-content :deep(hr) {
  @apply my-7 border-gray-200 dark:border-white/[0.08];
}
</style>
