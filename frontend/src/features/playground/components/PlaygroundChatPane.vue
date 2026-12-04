<template>
  <div class="flex h-full min-h-0 flex-col">
    <!-- Optional Compare Column Header -->
    <div
      v-if="compareMode"
      class="border-b border-slate-200/75 bg-slate-50/75 px-3 py-2 dark:border-white/10 dark:bg-slate-900/45"
    >
      <slot name="header" />
    </div>

    <!-- Scrollable Message List -->
    <div
      ref="scrollRef"
      class="flex-1 overflow-y-auto px-4 py-4 sm:px-5"
      @click="handleMarkdownClick"
    >
      <!-- Empty Hero State -->
      <div
        v-if="messages.length === 0"
        class="mx-auto flex h-full max-w-2xl flex-col items-center justify-center py-8 text-center"
      >
        <div
          class="mb-4 inline-flex h-11 w-11 items-center justify-center rounded-2xl border border-teal-500/20 bg-teal-500/10 text-teal-600 dark:border-teal-400/20 dark:text-teal-300"
        >
          <svg class="h-5 w-5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
            <path stroke-linecap="round" stroke-linejoin="round" d="M8 9l3 3-3 3m5 0h3M5 20h14a2 2 0 002-2V6a2 2 0 00-2-2H5a2 2 0 00-2 2v12a2 2 0 002 2z" />
          </svg>
        </div>
        <h2 class="text-xl font-semibold tracking-tight text-slate-900 dark:text-slate-50">
          {{ t('playground.chat.emptyTitle') }}
        </h2>

        <!-- Clean 2x2 Starter Cards in Empty State -->
        <div
          v-if="!compareMode || slot === 'A'"
          class="mt-6 grid w-full grid-cols-1 gap-2.5 text-left sm:grid-cols-2"
        >
          <button
            v-for="preset in presets"
            :key="preset.id"
            type="button"
            class="group rounded-2xl border border-slate-200/80 bg-white/75 px-4 py-3 text-left transition-all hover:border-teal-500/40 hover:bg-white dark:border-white/10 dark:bg-white/[0.03] dark:hover:border-teal-400/35 dark:hover:bg-white/[0.06]"
            @click="emit('apply-preset', preset)"
          >
            <div class="text-xs font-medium text-slate-800 group-hover:text-teal-700 dark:text-slate-100 dark:group-hover:text-teal-300">
              {{ t(preset.titleKey) }}
            </div>
            <p class="mt-0.5 truncate text-[11px] text-slate-400 dark:text-slate-500">
              {{ t(preset.descKey) }}
            </p>
          </button>
        </div>
      </div>

      <!-- Messages Feed -->
      <div
        v-else
        class="mx-auto space-y-5"
        :class="compareMode ? 'max-w-none' : 'max-w-3xl'"
      >
        <template v-for="(msg, index) in messages" :key="msg.id">
          <!-- User Turn -->
          <div v-if="msg.role === 'user'" class="flex justify-end">
            <div
              class="max-w-[82%] rounded-2xl rounded-tr-sm bg-teal-500/12 px-4 py-2.5 text-sm leading-relaxed text-slate-900 dark:bg-teal-500/16 dark:text-slate-50"
            >
              <div class="whitespace-pre-wrap break-words">{{ msg.content }}</div>
            </div>
          </div>

          <!-- Assistant Turn -->
          <article
            v-else
            class="group/msg rounded-2xl px-1 py-1"
            :class="
              compareMode
                ? 'border border-slate-200/70 bg-white/75 px-4 py-3.5 dark:border-white/8 dark:bg-slate-900/55'
                : ''
            "
          >
            <!-- Clean Minimal Message Header -->
            <div class="mb-2 flex items-center justify-between gap-2">
              <div class="flex min-w-0 items-center gap-2 overflow-hidden">
                <span
                  class="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-full text-[11px] font-bold"
                  :class="
                    slot === 'A'
                      ? 'bg-teal-500/15 text-teal-700 dark:bg-teal-400/15 dark:text-teal-300'
                      : 'bg-indigo-500/15 text-indigo-700 dark:bg-indigo-400/15 dark:text-indigo-300'
                  "
                >
                  {{ (msg.modelName || 'AI').slice(0, 1).toUpperCase() }}
                </span>
                <span class="truncate font-mono text-xs font-semibold text-slate-800 dark:text-slate-100">
                  {{ msg.modelName }}
                </span>
                <span
                  v-if="msg.groupName && compareMode"
                  class="shrink-0 whitespace-nowrap text-[11px] text-slate-400"
                >
                  · {{ msg.groupName }}
                </span>
              </div>

              <!-- Subtle Message Actions -->
              <div class="flex shrink-0 items-center gap-1 whitespace-nowrap opacity-65 transition-opacity group-hover/msg:opacity-100">
                <button
                  v-if="msg.content"
                  type="button"
                  class="rounded-md px-2 py-0.5 text-[11px] text-slate-500 transition-colors hover:bg-slate-100 hover:text-slate-800 dark:text-slate-400 dark:hover:bg-white/10 dark:hover:text-slate-100"
                  @click="copyPlainText(msg.id, msg.content)"
                >
                  {{ copiedId === msg.id ? t('playground.chat.copied') : t('playground.chat.copyMessage') }}
                </button>
                <button
                  v-if="index === messages.length - 1 && !running"
                  type="button"
                  class="rounded-md px-2 py-0.5 text-[11px] text-slate-500 transition-colors hover:bg-slate-100 hover:text-slate-800 dark:text-slate-400 dark:hover:bg-white/10 dark:hover:text-slate-100"
                  @click="emit('retry')"
                >
                  {{ t('playground.chat.retry') }}
                </button>
              </div>
            </div>

            <!-- Waiting First Token Pulse -->
            <div
              v-if="msg.status === 'waiting_first_token'"
              class="flex items-center gap-2 py-2 text-xs text-slate-500 dark:text-slate-400"
            >
              <span class="inline-block h-2 w-2 rounded-full bg-teal-500 animate-ping" />
              <span>{{ t('playground.chat.waitingFirstToken') }}</span>
            </div>

            <!-- Thinking / Reasoning Collapsible Panel -->
            <div
              v-if="msg.thinking"
              class="mb-3 overflow-hidden rounded-xl border border-indigo-500/20 bg-indigo-500/[0.04] dark:border-indigo-400/20 dark:bg-indigo-500/[0.07]"
            >
              <button
                type="button"
                class="flex w-full items-center justify-between gap-2 px-3 py-2 text-left text-xs font-medium text-indigo-700 transition-colors hover:bg-indigo-500/10 dark:text-indigo-300"
                @click="toggleThinking(msg.id)"
              >
                <span class="inline-flex items-center gap-2">
                  <span
                    class="h-2 w-2 rounded-full"
                    :class="
                      msg.status === 'thinking'
                        ? 'bg-indigo-500 animate-pulse'
                        : 'bg-indigo-400/70'
                    "
                  />
                  <span class="pg-tabular">
                    {{
                      msg.status === 'thinking'
                        ? t('playground.chat.thinkingLive', { duration: formatDurationMs(msg.metrics?.thinkingDurationMs) })
                        : msg.metrics?.thinkingDurationMs
                          ? t('playground.chat.thinkingDone', { duration: formatDurationMs(msg.metrics.thinkingDurationMs) })
                          : t('playground.chat.thinkingCollapsed')
                    }}
                  </span>
                </span>
                <span
                  class="text-[11px] transition-transform"
                  :class="isThinkingOpen(msg) ? 'rotate-180' : ''"
                >
                  ▾
                </span>
              </button>
              <div
                v-if="isThinkingOpen(msg)"
                class="pg-markdown pg-thinking-text max-h-72 overflow-y-auto border-t border-indigo-500/15 px-3 py-2.5 dark:border-indigo-400/15"
                v-html="renderSafeMarkdown(msg.thinking)"
              />
            </div>

            <!-- Sanitized Markdown Body -->
            <div
              v-if="msg.content"
              class="pg-markdown"
              v-html="renderSafeMarkdown(msg.content)"
            />
            <span
              v-if="msg.status === 'streaming'"
              class="pg-cursor"
              aria-hidden="true"
            />

            <!-- User-Consented External Image Lightbox Preview -->
            <div
              v-if="approvedImages[msg.id]?.length"
              class="mt-2.5 flex flex-wrap gap-2"
            >
              <div
                v-for="img in approvedImages[msg.id]"
                :key="img.url"
                class="overflow-hidden rounded-lg border border-slate-200 dark:border-white/10"
              >
                <img
                  :src="img.url"
                  :alt="img.alt"
                  referrerpolicy="no-referrer"
                  class="max-h-56 max-w-xs object-contain"
                />
              </div>
            </div>

            <!-- Aborted Notice (Explicit Billing Settlement Transparency) -->
            <div
              v-if="msg.status === 'aborted'"
              class="mt-2.5 rounded-lg border border-amber-500/25 bg-amber-500/10 px-2.5 py-1.5 text-[11.5px] text-amber-800 dark:text-amber-200"
            >
              {{ t('playground.chat.stopHint') }}
            </div>

            <!-- Normalized Error Banner with Action Recovery -->
            <div
              v-if="msg.error"
              class="mt-2.5 rounded-xl border border-red-500/30 bg-red-500/10 px-3 py-2.5 text-xs text-red-700 dark:border-red-400/30 dark:bg-red-500/14 dark:text-red-200"
            >
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="font-medium">
                  <span class="mr-1.5 rounded bg-red-500/15 px-1.5 py-0.5 font-mono text-[10.5px]">
                    {{ msg.error.code }}
                  </span>
                  <span>{{ msg.error.message }}</span>
                </div>
                <div class="flex items-center gap-1.5">
                  <router-link
                    v-if="msg.error.action === 'recharge'"
                    to="/purchase"
                    class="rounded-md bg-red-600 px-2.5 py-1 text-[11px] font-semibold text-white hover:bg-red-700"
                  >
                    {{ t('playground.onboarding.goRecharge') }}
                  </router-link>
                  <router-link
                    v-else-if="msg.error.action === 'subscribe'"
                    to="/subscriptions"
                    class="rounded-md bg-red-600 px-2.5 py-1 text-[11px] font-semibold text-white hover:bg-red-700"
                  >
                    {{ t('playground.onboarding.goSubscriptions') }}
                  </router-link>
                  <button
                    v-else-if="msg.error.action === 'switch_key' || msg.error.action === 'create_key'"
                    type="button"
                    class="rounded-md bg-teal-600 px-2.5 py-1 text-[11px] font-semibold text-white hover:bg-teal-700"
                    @click="emit('create-new-key')"
                  >
                    {{ t('playground.onboarding.createNewKeyNoIp') }}
                  </button>
                  <button
                    v-else-if="msg.error.action === 'retry' && !running"
                    type="button"
                    class="rounded-md border border-red-400/40 px-2.5 py-1 text-[11px] font-semibold hover:bg-red-500/15"
                    @click="emit('retry')"
                  >
                    {{ t('playground.chat.retry') }}
                  </button>
                </div>
              </div>
            </div>

            <!-- Live & Reconciled Observability Metrics Card -->
            <PlaygroundMetricsCard
              v-if="msg.metrics && msg.status !== 'waiting_first_token'"
              :metrics="msg.metrics"
              :is-simple-mode="isSimpleMode"
            />
          </article>
        </template>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { nextTick, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { isSafeHttpUrl, renderSafeMarkdown } from '../markdown'
import { formatDurationMs } from '../pricing'
import { PLAYGROUND_PRESETS } from '../presets'
import type { PlaygroundMessage, PlaygroundPreset } from '../types'
import PlaygroundMetricsCard from './PlaygroundMetricsCard.vue'

const props = defineProps<{
  slot: 'A' | 'B'
  messages: PlaygroundMessage[]
  compareMode?: boolean
  running?: boolean
  isSimpleMode?: boolean
}>()

const emit = defineEmits<{
  stop: []
  retry: []
  'keep-single': []
  'create-new-key': []
  'apply-preset': [preset: PlaygroundPreset]
}>()

const { t } = useI18n()
const presets = PLAYGROUND_PRESETS

const scrollRef = ref<HTMLElement | null>(null)
const copiedId = ref<string | null>(null)
const thinkingOverrides = reactive<Record<string, boolean>>({})
const approvedImages = reactive<Record<string, Array<{ url: string; alt: string }>>>({})

function isThinkingOpen(msg: PlaygroundMessage): boolean {
  if (msg.id in thinkingOverrides) {
    return thinkingOverrides[msg.id]
  }
  // Auto-open while actively thinking; auto-collapse once content streams/finishes.
  return msg.status === 'thinking'
}

function toggleThinking(msgId: string) {
  const msg = props.messages.find((m) => m.id === msgId)
  const current = msg ? isThinkingOpen(msg) : false
  thinkingOverrides[msgId] = !current
}

async function copyPlainText(id: string, text: string) {
  try {
    await navigator.clipboard.writeText(text)
    copiedId.value = id
    setTimeout(() => {
      if (copiedId.value === id) copiedId.value = null
    }, 1600)
  } catch {
    // Ignore clipboard failure
  }
}

async function handleMarkdownClick(event: MouseEvent) {
  const target = event.target as HTMLElement | null
  if (!target) return

  const copyEl = target.closest('[data-pg-copy-code]') as HTMLElement | null
  if (copyEl) {
    const encoded = copyEl.getAttribute('data-pg-copy-code') || ''
    try {
      const code = decodeURIComponent(encoded)
      await navigator.clipboard.writeText(code)
      const original = copyEl.textContent
      copyEl.textContent = t('playground.chat.copied')
      setTimeout(() => {
        copyEl.textContent = original || 'Copy'
      }, 1500)
    } catch {
      // Ignore
    }
    return
  }

  const imgEl = target.closest('[data-pg-image-url]') as HTMLElement | null
  if (imgEl) {
    const url = imgEl.getAttribute('data-pg-image-url') || ''
    const alt = imgEl.getAttribute('data-pg-image-alt') || 'External image'
    if (!isSafeHttpUrl(url)) return
    const article = imgEl.closest('article')
    const allArticles = scrollRef.value?.querySelectorAll('article')
    let targetMsgId = props.messages[props.messages.length - 1]?.id
    if (article && allArticles) {
      const assistantMsgs = props.messages.filter((m) => m.role === 'assistant')
      const idx = Array.from(allArticles).indexOf(article)
      if (idx >= 0 && assistantMsgs[idx]) {
        targetMsgId = assistantMsgs[idx].id
      }
    }
    if (!targetMsgId) return
    const list = approvedImages[targetMsgId] || []
    if (!list.some((item) => item.url === url)) {
      approvedImages[targetMsgId] = [...list, { url, alt }]
    }
  }
}

watch(
  () => {
    const last = props.messages[props.messages.length - 1]
    return `${props.messages.length}:${last?.content.length ?? 0}:${last?.thinking?.length ?? 0}`
  },
  async () => {
    await nextTick()
    if (scrollRef.value) {
      scrollRef.value.scrollTop = scrollRef.value.scrollHeight
    }
  }
)
</script>
