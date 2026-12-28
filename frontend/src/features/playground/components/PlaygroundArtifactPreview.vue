<template>
  <section class="lab-artifact-pane" data-testid="playground-artifact-preview">
    <!-- Header Toolbar -->
    <header class="lab-pane-head">
      <div class="lab-pane-head-left">
        <span class="lab-pane-badge" :class="badgeToneClass">
          {{ activeArtifact ? kindLabel(activeArtifact.kind) : 'SANDBOX' }}
        </span>
        <div class="min-w-0">
          <h3 class="lab-pane-title">
            {{ activeArtifact ? activeArtifact.title : t('playground.artifacts.emptyHeading') }}
          </h3>
        </div>
        <span
          v-if="activeArtifact && !activeArtifact.complete"
          class="lab-streaming-pill"
        >
          <span class="lab-live-dot" aria-hidden="true" />
          {{ t('playground.artifacts.streaming') }}
        </span>
      </div>

      <div v-if="activeArtifact" class="lab-pane-actions">
        <!-- Prominent Fullscreen Preview Button -->
        <button
          type="button"
          class="lab-ghost-btn is-accent"
          :title="t('playground.artifacts.fullscreenHint')"
          data-testid="artifact-fullscreen-btn"
          @click="openFullscreen"
        >
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M15 3h6v6M9 21H3v-6M21 3l-7 7M3 21l7-7" />
          </svg>
          <span>{{ t('playground.artifacts.fullscreen') }}</span>
        </button>

        <!-- View Mode: Preview vs Source -->
        <div v-if="canRenderLive || activeArtifact.kind === 'json'" class="lab-seg-pill">
          <button
            type="button"
            class="lab-seg-btn"
            :class="{ 'is-active': viewTab === 'preview' }"
            @click="viewTab = 'preview'"
          >
            {{ activeArtifact.kind === 'json' ? t('playground.artifacts.formatted') : t('playground.artifacts.preview') }}
          </button>
          <button
            type="button"
            class="lab-seg-btn"
            :class="{ 'is-active': viewTab === 'source' }"
            @click="viewTab = 'source'"
          >
            {{ t('playground.artifacts.source') }}
          </button>
        </div>

        <!-- Viewport Switcher for HTML -->
        <div v-if="viewTab === 'preview' && activeArtifact.kind === 'html'" class="lab-seg-pill hidden xl:inline-flex">
          <button
            v-for="vp in inlineViewports"
            :key="vp.id"
            type="button"
            class="lab-seg-btn"
            :class="{ 'is-active': viewport === vp.id }"
            :title="vp.label"
            @click="viewport = vp.id"
          >
            {{ vp.short }}
          </button>
        </div>

        <!-- Canvas Theme Switcher for SVG / HTML -->
        <div v-if="viewTab === 'preview' && canRenderLive" class="lab-seg-pill">
          <button
            type="button"
            class="lab-seg-btn"
            :class="{ 'is-active': canvasMode === 'dark' }"
            :title="t('playground.artifacts.canvasDark')"
            @click="canvasMode = 'dark'"
          >
            D
          </button>
          <button
            type="button"
            class="lab-seg-btn"
            :class="{ 'is-active': canvasMode === 'light' }"
            :title="t('playground.artifacts.canvasLight')"
            @click="canvasMode = 'light'"
          >
            L
          </button>
          <button
            v-if="activeArtifact.kind === 'svg'"
            type="button"
            class="lab-seg-btn"
            :class="{ 'is-active': canvasMode === 'checker' }"
            :title="t('playground.artifacts.canvasChecker')"
            @click="canvasMode = 'checker'"
          >
            #
          </button>
        </div>

        <button
          v-if="viewTab === 'preview' && canRenderLive"
          type="button"
          class="lab-icon-btn"
          :title="t('playground.artifacts.reload')"
          @click="reloadCounter += 1"
        >
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M21 12a9 9 0 1 1-2.64-6.36" />
            <path d="M21 3v6h-6" />
          </svg>
        </button>

        <button
          type="button"
          class="lab-ghost-btn"
          @click="copyArtifact"
        >
          {{ copied ? t('playground.chat.copied') : t('playground.chat.copyMessage') }}
        </button>

        <button
          type="button"
          class="lab-ghost-btn"
          @click="downloadArtifact"
        >
          {{ t('playground.artifacts.download') }}
        </button>

        <button
          v-if="closable"
          type="button"
          class="lab-icon-btn"
          :title="t('playground.artifacts.close')"
          @click="emit('close')"
        >
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" />
          </svg>
        </button>
      </div>
    </header>

    <!-- Artifact Switcher Strip when multiple deliverables exist -->
    <div v-if="artifacts.length > 1" class="lab-artifact-strip">
      <button
        v-for="item in artifacts"
        :key="item.id"
        type="button"
        class="lab-artifact-chip"
        :class="{ 'is-active': item.id === activeArtifact?.id }"
        @click="emit('select', item.id)"
      >
        <span class="lab-artifact-chip-dot" :class="`is-${item.kind}`" />
        <span class="truncate">{{ item.title }}</span>
      </button>
    </div>

    <!-- Stage Body -->
    <div class="lab-artifact-body">
      <!-- Empty Showcase Guidance -->
      <div v-if="!activeArtifact" class="lab-artifact-empty">
        <div class="lab-artifact-empty-orb" aria-hidden="true">
          <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <rect x="3" y="4" width="18" height="14" rx="2.5" />
            <path d="M8 21h8M12 18v3" />
            <path d="m9.5 10-2 2 2 2m5-4 2 2-2 2" />
          </svg>
        </div>
        <h4>{{ t('playground.artifacts.emptyTitle') }}</h4>
        <p>{{ t('playground.artifacts.emptyDesc') }}</p>
        <div class="mt-4 flex flex-wrap items-center justify-center gap-2">
          <span class="lab-pane-badge is-teal">{{ t('playground.presets.badges.artifact') }}</span>
          <span class="lab-pane-badge is-violet">{{ t('playground.presets.badges.svg') }}</span>
          <span class="lab-pane-badge is-amber">{{ t('playground.presets.badges.json') }}</span>
        </div>
        <div class="mt-5 inline-flex items-center gap-1.5 rounded-full border border-emerald-500/25 bg-emerald-500/8 px-3 py-1 text-[11px] font-medium text-emerald-600 dark:text-emerald-300">
          <span class="h-1.5 w-1.5 rounded-full bg-emerald-400" />
          <span>{{ t('playground.artifacts.sandboxShield') }}</span>
        </div>
      </div>

      <!-- Sandboxed Live HTML / SVG Preview -->
      <div
        v-else-if="viewTab === 'preview' && canRenderLive"
        class="lab-sandbox-stage"
      >
        <div
          class="lab-sandbox-frame-wrap"
          :style="viewportWrapStyle"
        >
          <iframe
            :key="`${activeArtifact.id}:${activeArtifact.complete ? 'done' : 'live'}:${canvasMode}:${reloadCounter}`"
            class="lab-sandbox-iframe"
            sandbox="allow-scripts"
            referrerpolicy="no-referrer"
            :title="activeArtifact.title"
            :srcdoc="throttledSandboxSrcdoc"
          />
        </div>
        <footer class="lab-sandbox-footer">
          <span class="inline-flex items-center gap-1.5">
            <span class="h-1.5 w-1.5 rounded-full bg-emerald-400" />
            {{ t('playground.artifacts.sandboxShield') }}
          </span>
          <div class="flex items-center gap-2.5">
            <span class="pg-tabular font-mono">{{ formatBytes(activeArtifact.byteLength) }}</span>
            <button
              type="button"
              class="lab-sandbox-fs-link"
              @click="openFullscreen"
            >
              {{ t('playground.artifacts.fullscreenExpand') }} ⤢
            </button>
          </div>
        </footer>
      </div>

      <!-- Structured JSON Inspector -->
      <div
        v-else-if="viewTab === 'preview' && activeArtifact.kind === 'json'"
        class="lab-json-stage"
      >
        <div class="lab-json-status" :class="parsedJson.valid ? 'is-valid' : 'is-invalid'">
          <span class="font-semibold">
            {{ parsedJson.valid ? t('playground.artifacts.jsonValid') : t('playground.artifacts.jsonInvalid') }}
          </span>
          <span v-if="parsedJson.valid && parsedJson.entryCount !== undefined" class="font-mono text-[11px] opacity-80">
            {{ parsedJson.topLevelType }} · {{ parsedJson.entryCount }} items
          </span>
          <span v-else-if="parsedJson.error" class="truncate font-mono text-[11px] opacity-85">
            {{ parsedJson.error }}
          </span>
        </div>
        <pre class="lab-code-surface"><code>{{ parsedJson.formatted }}</code></pre>
      </div>

      <!-- Raw Source Viewer -->
      <div v-else class="lab-source-stage">
        <div class="lab-source-meta">
          <span class="font-mono uppercase">{{ activeArtifact.language }}</span>
          <span class="pg-tabular font-mono">{{ lineCount }} lines · {{ formatBytes(activeArtifact.byteLength) }}</span>
        </div>
        <pre class="lab-code-surface"><code>{{ activeArtifact.content }}</code></pre>
      </div>
    </div>

    <!-- True Fullscreen Immersive Sandbox Modal (100vw x 100dvh) -->
    <Teleport to="body">
      <div
        v-if="isFullscreen && activeArtifact"
        class="lab-fs-backdrop"
        role="dialog"
        aria-modal="true"
        :aria-label="activeArtifact.title"
        data-testid="artifact-fullscreen-modal"
      >
        <header class="lab-fs-topbar">
          <div class="lab-fs-title-group">
            <span class="lab-pane-badge" :class="badgeToneClass">
              {{ kindLabel(activeArtifact.kind) }}
            </span>
            <h3 class="lab-fs-title">{{ activeArtifact.title }}</h3>
            <span class="lab-fs-shield">
              <span class="h-1.5 w-1.5 rounded-full bg-emerald-400" />
              {{ t('playground.artifacts.sandboxShield') }}
            </span>
          </div>

          <div class="lab-fs-controls">
            <!-- View Mode -->
            <div v-if="canRenderLive || activeArtifact.kind === 'json'" class="lab-fs-seg">
              <button
                type="button"
                class="lab-fs-seg-btn"
                :class="{ 'is-active': viewTab === 'preview' }"
                @click="viewTab = 'preview'"
              >
                {{ activeArtifact.kind === 'json' ? t('playground.artifacts.formatted') : t('playground.artifacts.preview') }}
              </button>
              <button
                type="button"
                class="lab-fs-seg-btn"
                :class="{ 'is-active': viewTab === 'source' }"
                @click="viewTab = 'source'"
              >
                {{ t('playground.artifacts.source') }}
              </button>
            </div>

            <!-- Full Viewport Switcher (100% / 1280 / 768 / 390) -->
            <div v-if="viewTab === 'preview' && activeArtifact.kind === 'html'" class="lab-fs-seg">
              <button
                v-for="vp in fullscreenViewports"
                :key="vp.id"
                type="button"
                class="lab-fs-seg-btn"
                :class="{ 'is-active': fullscreenViewport === vp.id }"
                :title="vp.label"
                @click="fullscreenViewport = vp.id"
              >
                {{ vp.short }}
              </button>
            </div>

            <!-- Canvas Mode -->
            <div v-if="viewTab === 'preview' && canRenderLive" class="lab-fs-seg">
              <button
                type="button"
                class="lab-fs-seg-btn"
                :class="{ 'is-active': canvasMode === 'dark' }"
                @click="canvasMode = 'dark'"
              >
                D
              </button>
              <button
                type="button"
                class="lab-fs-seg-btn"
                :class="{ 'is-active': canvasMode === 'light' }"
                @click="canvasMode = 'light'"
              >
                L
              </button>
              <button
                v-if="activeArtifact.kind === 'svg'"
                type="button"
                class="lab-fs-seg-btn"
                :class="{ 'is-active': canvasMode === 'checker' }"
                @click="canvasMode = 'checker'"
              >
                #
              </button>
            </div>

            <button
              v-if="viewTab === 'preview' && canRenderLive"
              type="button"
              class="lab-fs-btn"
              :title="t('playground.artifacts.reload')"
              @click="reloadCounter += 1"
            >
              ↻
            </button>

            <button type="button" class="lab-fs-btn" @click="copyArtifact">
              {{ copied ? t('playground.chat.copied') : t('playground.chat.copyMessage') }}
            </button>

            <button type="button" class="lab-fs-btn" @click="downloadArtifact">
              {{ t('playground.artifacts.download') }}
            </button>

            <button
              type="button"
              class="lab-fs-exit-btn"
              data-testid="artifact-exit-fullscreen-btn"
              @click="closeFullscreen"
            >
              <span>{{ t('playground.artifacts.exitFullscreen') }}</span>
              <kbd>Esc</kbd>
            </button>
          </div>
        </header>

        <!-- Multi-artifact switcher inside fullscreen -->
        <div v-if="artifacts.length > 1" class="lab-fs-strip">
          <button
            v-for="item in artifacts"
            :key="`fs-${item.id}`"
            type="button"
            class="lab-artifact-chip"
            :class="{ 'is-active': item.id === activeArtifact?.id }"
            @click="emit('select', item.id)"
          >
            <span class="lab-artifact-chip-dot" :class="`is-${item.kind}`" />
            <span class="truncate">{{ item.title }}</span>
          </button>
        </div>

        <div class="lab-fs-stage">
          <div
            v-if="viewTab === 'preview' && canRenderLive"
            class="lab-fs-frame-wrap"
            :class="{ 'is-constrained': fullscreenViewport !== 'full' }"
            :style="fullscreenWrapStyle"
          >
            <iframe
              :key="`fs:${activeArtifact.id}:${activeArtifact.complete ? 'done' : 'live'}:${canvasMode}:${reloadCounter}`"
              class="lab-sandbox-iframe"
              sandbox="allow-scripts"
              referrerpolicy="no-referrer"
              :title="`${activeArtifact.title} (Fullscreen)`"
              :srcdoc="throttledSandboxSrcdoc"
            />
          </div>

          <div v-else-if="viewTab === 'preview' && activeArtifact.kind === 'json'" class="lab-fs-code-box">
            <pre class="lab-code-surface"><code>{{ parsedJson.formatted }}</code></pre>
          </div>

          <div v-else class="lab-fs-code-box">
            <pre class="lab-code-surface"><code>{{ activeArtifact.content }}</code></pre>
          </div>
        </div>
      </div>
    </Teleport>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  buildSafeSandboxHtml,
  isLiveRenderableArtifact,
  parseJsonArtifact,
  suggestArtifactFilename,
  type PlaygroundArtifact,
  type PlaygroundArtifactKind,
} from '../artifacts'

const props = defineProps<{
  artifacts: PlaygroundArtifact[]
  activeArtifactId: string | null
  closable?: boolean
}>()

const emit = defineEmits<{
  select: [id: string]
  close: []
}>()

const { t } = useI18n()

const viewTab = ref<'preview' | 'source'>('preview')
const viewport = ref<'full' | 'tablet' | 'mobile'>('full')
const fullscreenViewport = ref<'full' | 'desktop' | 'tablet' | 'mobile'>('full')
const canvasMode = ref<'dark' | 'light' | 'checker'>('dark')
const reloadCounter = ref(0)
const copied = ref(false)
const isFullscreen = ref(false)

const inlineViewports = [
  { id: 'full' as const, short: '100%', label: '100%' },
  { id: 'tablet' as const, short: '768', label: 'Tablet 768px' },
  { id: 'mobile' as const, short: '390', label: 'Mobile 390px' },
]

const fullscreenViewports = [
  { id: 'full' as const, short: '100%', label: 'Full viewport width' },
  { id: 'desktop' as const, short: '1280', label: 'Desktop 1280px' },
  { id: 'tablet' as const, short: '768', label: 'Tablet 768px' },
  { id: 'mobile' as const, short: '390', label: 'Mobile 390px' },
]

const activeArtifact = computed<PlaygroundArtifact | null>(() => {
  if (!props.artifacts.length) return null
  if (props.activeArtifactId) {
    const hit = props.artifacts.find((a) => a.id === props.activeArtifactId)
    if (hit) return hit
  }
  return props.artifacts[props.artifacts.length - 1] ?? null
})

const canRenderLive = computed(() => isLiveRenderableArtifact(activeArtifact.value))

watch(
  () => activeArtifact.value?.id,
  () => {
    viewTab.value = canRenderLive.value || activeArtifact.value?.kind === 'json' ? 'preview' : 'source'
    viewport.value = 'full'
    fullscreenViewport.value = 'full'
  }
)

watch(activeArtifact, (next) => {
  if (!next && isFullscreen.value) {
    closeFullscreen()
  }
})

const sandboxSrcdoc = computed(() => {
  if (!activeArtifact.value || !canRenderLive.value) return ''
  return buildSafeSandboxHtml(activeArtifact.value, canvasMode.value)
})

const throttledSandboxSrcdoc = ref('')
let srcdocTimer: ReturnType<typeof setTimeout> | null = null

watch(
  [sandboxSrcdoc, () => activeArtifact.value?.complete, () => activeArtifact.value?.id, canvasMode, reloadCounter],
  ([nextHtml, isComplete]) => {
    if (srcdocTimer) {
      clearTimeout(srcdocTimer)
      srcdocTimer = null
    }
    if (!nextHtml || isComplete) {
      throttledSandboxSrcdoc.value = nextHtml
      return
    }
    srcdocTimer = setTimeout(() => {
      throttledSandboxSrcdoc.value = sandboxSrcdoc.value
      srcdocTimer = null
    }, 450)
  },
  { immediate: true }
)

const parsedJson = computed(() => {
  if (!activeArtifact.value || activeArtifact.value.kind !== 'json') {
    return { valid: true, formatted: '' }
  }
  return parseJsonArtifact(activeArtifact.value.content)
})

const lineCount = computed(() => {
  if (!activeArtifact.value) return 0
  return activeArtifact.value.content.split('\n').length
})

const viewportWrapStyle = computed(() => {
  if (viewport.value === 'mobile') {
    return { width: '390px', maxWidth: '100%' }
  }
  if (viewport.value === 'tablet') {
    return { width: '768px', maxWidth: '100%' }
  }
  return { width: '100%' }
})

const fullscreenWrapStyle = computed(() => {
  if (fullscreenViewport.value === 'mobile') {
    return { width: '390px', maxWidth: '100%' }
  }
  if (fullscreenViewport.value === 'tablet') {
    return { width: '768px', maxWidth: '100%' }
  }
  if (fullscreenViewport.value === 'desktop') {
    return { width: '1280px', maxWidth: '100%' }
  }
  return { width: '100%' }
})

const badgeToneClass = computed(() => {
  const kind = activeArtifact.value?.kind
  if (kind === 'html') return 'is-teal'
  if (kind === 'svg') return 'is-violet'
  if (kind === 'json') return 'is-amber'
  return 'is-neutral'
})

function kindLabel(kind: PlaygroundArtifactKind): string {
  const map: Record<PlaygroundArtifactKind, string> = {
    html: 'HTML',
    svg: 'SVG',
    json: 'JSON',
    mermaid: 'MERMAID',
    code: 'CODE',
  }
  return map[kind]
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  return `${(bytes / 1024).toFixed(1)} KB`
}

function openFullscreen() {
  if (!activeArtifact.value) return
  isFullscreen.value = true
  if (typeof document !== 'undefined') {
    document.body.style.overflow = 'hidden'
  }
}

function closeFullscreen() {
  isFullscreen.value = false
  if (typeof document !== 'undefined') {
    document.body.style.overflow = ''
  }
}

function handleKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape' && isFullscreen.value) {
    event.preventDefault()
    closeFullscreen()
  }
}

async function copyArtifact() {
  if (!activeArtifact.value) return
  try {
    await navigator.clipboard.writeText(activeArtifact.value.content)
    copied.value = true
    setTimeout(() => {
      copied.value = false
    }, 1500)
  } catch {
    // Ignore clipboard failure
  }
}

function downloadArtifact() {
  if (!activeArtifact.value) return
  const blob = new Blob([activeArtifact.value.content], { type: 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = suggestArtifactFilename(activeArtifact.value)
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(url)
}

onMounted(() => {
  if (typeof window !== 'undefined') {
    window.addEventListener('keydown', handleKeydown)
  }
})

onBeforeUnmount(() => {
  if (srcdocTimer) {
    clearTimeout(srcdocTimer)
    srcdocTimer = null
  }
  if (typeof window !== 'undefined') {
    window.removeEventListener('keydown', handleKeydown)
  }
  if (isFullscreen.value && typeof document !== 'undefined') {
    document.body.style.overflow = ''
  }
})
</script>
