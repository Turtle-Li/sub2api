<template>
  <section id="cli-workbench" class="tt-section scroll-mt-20">
    <div class="tt-container">
      <!-- Section Header -->
      <div class="flex flex-col justify-between gap-6 lg:flex-row lg:items-end">
        <div class="max-w-2xl">
          <p class="tt-eyebrow">{{ t('home.ttai.cli.eyebrow') }}</p>
          <h2 class="tt-h2 mt-3">{{ t('home.ttai.cli.title') }}</h2>
          <p class="tt-lead mt-3.5">{{ t('home.ttai.cli.desc') }}</p>
        </div>

        <div class="flex flex-wrap items-center gap-3.5">
          <router-link :to="cliEntryTo" class="tt-btn-primary">
            <span>{{ t('home.ttai.cli.primaryCta') }}</span>
            <Icon name="arrowRight" size="xs" />
          </router-link>
          <router-link :to="keysEntryTo" class="tt-btn-ghost">
            <span>{{ t('home.ttai.cli.secondaryCta') }}</span>
          </router-link>
        </div>
      </div>

      <!-- Unified Liquid-Glass CLI Workbench Stage (Matches Hero Glass DNA + Ambient Glow) -->
      <div class="tt-cli-stage mt-9">
        <img
          :src="cliBackdrop"
          alt=""
          aria-hidden="true"
          decoding="async"
          class="tt-cli-backdrop"
        />
        <div class="tt-cli-aura" aria-hidden="true"></div>

        <div class="relative z-10">
          <!-- Integrated Ecosystem Strip -->
          <div class="tt-eco-bar">
            <span class="tt-eco-label">{{ t('home.ttai.cli.ecosystemLabel') }}</span>
            <div class="flex flex-wrap items-center gap-1.5">
              <span v-for="tool in ecosystemTools" :key="tool" class="tt-eco-chip">{{ tool }}</span>
            </div>
          </div>

          <!-- Dual-Column Workbench: Left 4 Glass Mode Selectors x Right Hardware Terminal -->
          <div class="grid items-stretch gap-6 p-5 sm:p-6 lg:grid-cols-12 lg:gap-7">
            <!-- Left Vertical Glass Selector -->
            <div
              class="flex flex-col justify-between gap-2.5 lg:col-span-5"
              role="tablist"
              :aria-label="t('home.ttai.cli.terminalAria')"
            >
              <button
                v-for="mode in terminalModes"
                :key="mode.id"
                type="button"
                role="tab"
                data-test="cli-terminal-tab"
                :aria-selected="activeMode === mode.id"
                class="tt-cli-nav-item"
                :class="{ 'is-active': activeMode === mode.id }"
                @click="activeMode = mode.id"
              >
                <div class="flex items-start gap-3">
                  <span class="tt-cli-num">{{ mode.num }}</span>
                  <div class="min-w-0 flex-1">
                    <div class="flex items-center justify-between gap-2">
                      <span class="tt-cli-item-title">{{ t(mode.tabKey) }}</span>
                      <span
                        v-if="activeMode === mode.id"
                        class="h-1.5 w-1.5 shrink-0 rounded-full bg-[#34d399] shadow-[0_0_8px_rgba(52,211,153,0.8)]"
                      ></span>
                    </div>
                    <p class="tt-cli-item-desc">{{ t(mode.captionKey) }}</p>
                  </div>
                </div>
              </button>
            </div>

            <!-- Right Pure Terminal Stage (Preserves .terminal-container contract) -->
            <div class="lg:col-span-7">
              <div class="terminal-container tt-terminal-bezel h-full w-full">
                <div class="tt-terminal">
                  <!-- Minimal Window Bar -->
                  <div class="tt-terminal-head">
                    <div class="flex items-center gap-2">
                      <span class="tt-dot" aria-hidden="true"></span>
                      <span class="tt-dot" aria-hidden="true"></span>
                      <span class="tt-dot" aria-hidden="true"></span>
                      <span class="ml-2 font-mono text-[11.5px] text-[#9aa5bb]">{{ currentTerminal.meta }}</span>
                    </div>
                    <button type="button" class="tt-copy-btn" @click="copyCommand">
                      <Icon :name="copied ? 'check' : 'copy'" size="xs" />
                      <span>{{ copied ? t('home.ttai.cli.copied') : t('home.ttai.cli.copyCmd') }}</span>
                    </button>
                  </div>

                  <!-- Clean Authentic Terminal Transcript -->
                  <div class="tt-terminal-body">
                    <div
                      v-for="(line, idx) in currentTerminal.lines"
                      :key="`${activeMode}-${idx}`"
                      class="tt-term-line"
                    >
                      <span v-if="line.prefix" class="tt-term-prefix" :class="line.prefixClass">{{ line.prefix }}</span>
                      <span :class="line.textClass">{{ line.text }}</span>
                    </div>

                    <!-- Native Monospace Key-Value Quote Block -->
                    <div class="tt-term-quote">
                      <div v-for="row in currentTerminal.quoteRows" :key="row.key" class="tt-term-qrow">
                        <span class="text-[#78849b]">{{ t(row.labelKey) }}</span>
                        <span class="text-[#dde4f2]">{{ t(row.valueKey) }}</span>
                      </div>
                    </div>

                    <div class="mt-4 flex items-center gap-2">
                      <span class="select-none text-[#34d399]">$</span>
                      <span class="tt-cursor" aria-hidden="true"></span>
                    </div>
                  </div>

                  <!-- Quiet Status Footer -->
                  <div class="tt-terminal-foot">
                    <span>{{ t('home.ttai.cli.securityFoot') }}</span>
                    <span class="font-mono">ttapi · /v1 · MCP</span>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- 2 Visual-Led Bento Highlight Cards (Replacing text-heavy bottom blocks) -->
      <div class="mt-5 grid gap-4 md:grid-cols-2">
        <div
          v-for="card in cliVisualCards"
          :key="card.key"
          class="tt-cli-visual-card group"
        >
          <img
            :src="card.image"
            :alt="t(card.titleKey)"
            class="tt-cli-visual-img"
          />
          <div class="tt-cli-visual-scrim" aria-hidden="true"></div>

          <div class="relative z-10 flex h-full flex-col justify-between p-5 sm:p-6">
            <div class="flex items-center justify-between gap-2">
              <span class="rounded-full border border-white/18 bg-black/40 px-2.5 py-0.5 font-mono text-[10.5px] text-white/90 backdrop-blur-md">
                {{ t(card.badgeKey) }}
              </span>
              <span class="h-1.5 w-1.5 rounded-full bg-[#34d399] shadow-[0_0_8px_rgba(52,211,153,0.8)]"></span>
            </div>

            <div class="max-w-md">
              <h3 class="text-[17px] font-semibold tracking-tight text-white">
                {{ t(card.titleKey) }}
              </h3>
              <p class="mt-1.5 text-[13px] leading-relaxed text-white/78">
                {{ t(card.descKey) }}
              </p>
            </div>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { HERO_SHOWCASE_CASES, HOME_SECTION_VISUALS } from '@/components/home/homeShowcaseData'

const props = defineProps<{
  isAuthenticated: boolean
}>()

const { t } = useI18n()

type TerminalModeId = 'director' | 'image' | 'audio' | 'auth'

const activeMode = ref<TerminalModeId>('director')
const copied = ref(false)
let copyTimer: number | undefined

const cliBackdrop = HERO_SHOWCASE_CASES[3]?.poster || HERO_SHOWCASE_CASES[0].poster
const ecosystemTools = ['Claude Code', 'Codex', 'Cursor', 'OpenClaw', 'Linux SSH', 'POST /v1', 'MCP']

const cliEntryTo = computed(() =>
  props.isAuthenticated ? '/settings/cli' : { path: '/login', query: { redirect: '/settings/cli' } },
)
const keysEntryTo = computed(() =>
  props.isAuthenticated ? '/keys' : { path: '/login', query: { redirect: '/keys' } },
)

const cliVisualCards = [
  {
    key: 'pipeline',
    image: HOME_SECTION_VISUALS.cliPipeline,
    badgeKey: 'home.ttai.cli.summary.directorBadge',
    titleKey: 'home.ttai.cli.pillars.p1Title',
    descKey: 'home.ttai.cli.pillars.p1Desc',
  },
  {
    key: 'security',
    image: HOME_SECTION_VISUALS.cliSecurity,
    badgeKey: 'home.ttai.cli.summary.authBadge',
    titleKey: 'home.ttai.cli.pillars.p3Title',
    descKey: 'home.ttai.cli.pillars.p3Desc',
  },
]

interface TerminalLine {
  prefix?: string
  prefixClass?: string
  text: string
  textClass: string
}

interface QuoteRow {
  key: string
  labelKey: string
  valueKey: string
}

interface TerminalModeSpec {
  id: TerminalModeId
  num: string
  tabKey: string
  captionKey: string
  meta: string
  copyText: string
  lines: TerminalLine[]
  quoteRows: QuoteRow[]
}

const terminalModes = computed<TerminalModeSpec[]>(() => [
  {
    id: 'director',
    num: '01',
    tabKey: 'home.ttai.cli.tabs.director',
    captionKey: 'home.ttai.cli.captions.director',
    meta: 'ttapi director · batch pipeline',
    copyText: 'ttapi director run --storyboard ./brief.md --voice team-brand --export ./dist/final.mp4',
    lines: [
      {
        prefix: '$',
        prefixClass: 'text-[#34d399]',
        text: 'ttapi director run --storyboard ./brief.md --voice team-brand',
        textClass: 'text-[#f3f5f9]',
      },
      {
        prefix: '#',
        prefixClass: 'text-[#6a758c]',
        text: t('home.ttai.cli.output.directorQuote'),
        textClass: 'text-[#9aa5bb]',
      },
      {
        prefix: '✓',
        prefixClass: 'text-[#34d399]',
        text: t('home.ttai.cli.output.directorDone'),
        textClass: 'text-[#e0e8f7]',
      },
    ],
    quoteRows: [
      { key: 'm', labelKey: 'home.ttai.cli.summary.mModel', valueKey: 'home.ttai.cli.summary.directorModel' },
      { key: 'b', labelKey: 'home.ttai.cli.summary.mBilling', valueKey: 'home.ttai.cli.summary.directorBilling' },
      { key: 'o', labelKey: 'home.ttai.cli.summary.mOutput', valueKey: 'home.ttai.cli.summary.directorOutput' },
    ],
  },
  {
    id: 'image',
    num: '02',
    tabKey: 'home.ttai.cli.tabs.image',
    captionKey: 'home.ttai.cli.captions.image',
    meta: 'ttapi image · live pricing',
    copyText: 'ttapi image generate --model gpt-image-2.6 --ref ./product.png --variants 3 --quote-first',
    lines: [
      {
        prefix: '$',
        prefixClass: 'text-[#34d399]',
        text: 'ttapi image generate --model gpt-image-2.6 --ref ./product.png --variants 3',
        textClass: 'text-[#f3f5f9]',
      },
      {
        prefix: '#',
        prefixClass: 'text-[#6a758c]',
        text: t('home.ttai.cli.output.imageQuote'),
        textClass: 'text-[#9aa5bb]',
      },
      {
        prefix: '✓',
        prefixClass: 'text-[#34d399]',
        text: t('home.ttai.cli.output.imageDone'),
        textClass: 'text-[#e0e8f7]',
      },
    ],
    quoteRows: [
      { key: 'm', labelKey: 'home.ttai.cli.summary.mModel', valueKey: 'home.ttai.cli.summary.imageModel' },
      { key: 'b', labelKey: 'home.ttai.cli.summary.mBilling', valueKey: 'home.ttai.cli.summary.imageBilling' },
      { key: 'o', labelKey: 'home.ttai.cli.summary.mOutput', valueKey: 'home.ttai.cli.summary.imageOutput' },
    ],
  },
  {
    id: 'audio',
    num: '03',
    tabKey: 'home.ttai.cli.tabs.audio',
    captionKey: 'home.ttai.cli.captions.audio',
    meta: 'ttapi voice · team shared library',
    copyText: 'ttapi voice clone ./narrator.wav --share team && ttapi tts batch ./lines.json --out ./audio/',
    lines: [
      {
        prefix: '$',
        prefixClass: 'text-[#34d399]',
        text: 'ttapi voice clone ./narrator.wav --share team',
        textClass: 'text-[#f3f5f9]',
      },
      {
        prefix: '#',
        prefixClass: 'text-[#6a758c]',
        text: t('home.ttai.cli.output.audioQuote'),
        textClass: 'text-[#9aa5bb]',
      },
      {
        prefix: '✓',
        prefixClass: 'text-[#34d399]',
        text: t('home.ttai.cli.output.audioDone'),
        textClass: 'text-[#e0e8f7]',
      },
    ],
    quoteRows: [
      { key: 'm', labelKey: 'home.ttai.cli.summary.mModel', valueKey: 'home.ttai.cli.summary.audioModel' },
      { key: 'b', labelKey: 'home.ttai.cli.summary.mBilling', valueKey: 'home.ttai.cli.summary.audioBilling' },
      { key: 'o', labelKey: 'home.ttai.cli.summary.mOutput', valueKey: 'home.ttai.cli.summary.audioOutput' },
    ],
  },
  {
    id: 'auth',
    num: '04',
    tabKey: 'home.ttai.cli.tabs.auth',
    captionKey: 'home.ttai.cli.captions.auth',
    meta: 'RFC 8628 · POST /v1',
    copyText: 'ttapi login --device && ttapi doctor',
    lines: [
      {
        prefix: '$',
        prefixClass: 'text-[#34d399]',
        text: 'ttapi login --device',
        textClass: 'text-[#f3f5f9]',
      },
      {
        prefix: '→',
        prefixClass: 'text-[#9aa5bb]',
        text: t('home.ttai.cli.output.devicePrompt'),
        textClass: 'text-[#d2dbeb]',
      },
      {
        prefix: '$',
        prefixClass: 'text-[#34d399]',
        text: 'curl -X POST /v1/messages -H "x-api-key: $TTAPI_KEY"',
        textClass: 'text-[#f3f5f9]',
      },
      {
        prefix: '✓',
        prefixClass: 'text-[#34d399]',
        text: t('home.ttai.cli.output.deviceApproved'),
        textClass: 'text-[#e0e8f7]',
      },
    ],
    quoteRows: [
      { key: 'a', labelKey: 'home.ttai.cli.summary.mAuth', valueKey: 'home.ttai.cli.summary.authMode' },
      { key: 'g', labelKey: 'home.ttai.cli.summary.mGateway', valueKey: 'home.ttai.cli.summary.authGateway' },
      { key: 'c', labelKey: 'home.ttai.cli.summary.mControl', valueKey: 'home.ttai.cli.summary.authControl' },
    ],
  },
])

const currentTerminal = computed(
  () => terminalModes.value.find((item) => item.id === activeMode.value) || terminalModes.value[0],
)

async function copyCommand() {
  const text = currentTerminal.value.copyText
  try {
    if (navigator?.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
    }
    copied.value = true
    window.clearTimeout(copyTimer)
    copyTimer = window.setTimeout(() => {
      copied.value = false
    }, 1800)
  } catch {
    copied.value = false
  }
}

onBeforeUnmount(() => {
  window.clearTimeout(copyTimer)
})
</script>

<style scoped>
/* Unified Liquid-Glass Stage Container */
.tt-cli-stage {
  position: relative;
  border-radius: 24px;
  overflow: hidden;
  border: 1px solid var(--tt-glass-border);
  background: rgba(13, 18, 30, 0.72);
  backdrop-filter: blur(24px) saturate(135%);
  -webkit-backdrop-filter: blur(24px) saturate(135%);
  box-shadow:
    0 28px 80px -30px rgba(0, 0, 0, 0.72),
    inset 0 1px 0 rgba(255, 255, 255, 0.12);
}

.tt-cli-backdrop {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  opacity: 0.14;
  filter: blur(18px) saturate(125%);
  transform: scale(1.1);
  pointer-events: none;
}

.tt-cli-aura {
  position: absolute;
  inset: 0;
  background:
    radial-gradient(56% 70% at 88% 12%, rgba(52, 211, 153, 0.14), transparent 68%),
    radial-gradient(50% 66% at 14% 88%, rgba(56, 189, 248, 0.14), transparent 70%),
    linear-gradient(180deg, rgba(13, 18, 30, 0.76) 0%, rgba(11, 15, 24, 0.9) 100%);
  pointer-events: none;
}

.tt-eco-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  padding: 14px 20px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.08);
  background: rgba(255, 255, 255, 0.025);
}

.tt-eco-label {
  font-size: 12px;
  color: var(--tt-ink-faint);
}

.tt-eco-chip {
  display: inline-flex;
  align-items: center;
  padding: 3px 9px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.1);
  background: rgba(255, 255, 255, 0.04);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 11px;
  color: rgba(226, 232, 245, 0.85);
}

/* Glass Mode Selector Rows */
.tt-cli-nav-item {
  width: 100%;
  text-align: left;
  padding: 15px 16px;
  border-radius: 14px;
  border: 1px solid rgba(255, 255, 255, 0.06);
  background: rgba(255, 255, 255, 0.025);
  cursor: pointer;
  transition: border-color 0.2s ease, background-color 0.2s ease, transform 0.2s ease;
}

.tt-cli-nav-item:hover {
  border-color: rgba(255, 255, 255, 0.16);
  background: rgba(255, 255, 255, 0.055);
}

.tt-cli-nav-item.is-active {
  border-color: rgba(255, 255, 255, 0.24);
  background: linear-gradient(135deg, rgba(255, 255, 255, 0.1) 0%, rgba(52, 211, 153, 0.06) 100%);
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.12);
}

.tt-cli-num {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 11px;
  color: var(--tt-ink-faint);
  padding-top: 2px;
  flex-shrink: 0;
}

.tt-cli-nav-item.is-active .tt-cli-num {
  color: #34d399;
}

.tt-cli-item-title {
  font-size: 14.5px;
  font-weight: 600;
  letter-spacing: -0.015em;
  color: var(--tt-ink-muted);
  transition: color 0.2s ease;
}

.tt-cli-nav-item.is-active .tt-cli-item-title,
.tt-cli-nav-item:hover .tt-cli-item-title {
  color: #ffffff;
}

.tt-cli-item-desc {
  margin-top: 4px;
  font-size: 12.5px;
  line-height: 1.5;
  color: var(--tt-ink-faint);
}

.tt-cli-nav-item.is-active .tt-cli-item-desc {
  color: rgba(226, 232, 245, 0.8);
}

/* Glass-Bezel Hardware Terminal */
.tt-terminal-bezel {
  padding: 6px;
  border-radius: 17px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: rgba(255, 255, 255, 0.035);
}

.tt-terminal {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 344px;
  border-radius: 12px;
  overflow: hidden;
  border: 1px solid rgba(255, 255, 255, 0.08);
  background: rgba(11, 15, 24, 0.92);
}

.tt-terminal-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 12px 16px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.07);
  background: rgba(255, 255, 255, 0.025);
}

.tt-dot {
  width: 8.5px;
  height: 8.5px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.18);
}

.tt-copy-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: rgba(255, 255, 255, 0.04);
  color: #c5cfe0;
  font-size: 11px;
  cursor: pointer;
  transition: color 0.18s ease, border-color 0.18s ease, background-color 0.18s ease;
}

.tt-copy-btn:hover {
  color: #ffffff;
  border-color: rgba(255, 255, 255, 0.32);
  background: rgba(255, 255, 255, 0.09);
}

.tt-terminal-body {
  flex: 1;
  padding: 22px 22px 18px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 13px;
  line-height: 1.85;
}

.tt-term-line {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  margin-bottom: 8px;
  word-break: break-word;
}

.tt-term-prefix {
  flex-shrink: 0;
  user-select: none;
  font-weight: 600;
}

.tt-term-quote {
  margin-top: 18px;
  padding-top: 15px;
  border-top: 1px dashed rgba(255, 255, 255, 0.1);
  display: flex;
  flex-direction: column;
  gap: 6px;
  font-size: 12px;
}

.tt-term-qrow {
  display: flex;
  justify-content: space-between;
  gap: 16px;
}

.tt-cursor {
  display: inline-block;
  width: 7px;
  height: 15px;
  background: #34d399;
  animation: tt-blink 1.1s step-end infinite;
}

.tt-terminal-foot {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 8px;
  padding: 11px 16px;
  border-top: 1px solid rgba(255, 255, 255, 0.06);
  background: rgba(255, 255, 255, 0.015);
  font-size: 11.5px;
  color: #77839b;
}

.tt-cli-visual-card {
  position: relative;
  min-height: 224px;
  border-radius: 20px;
  overflow: hidden;
  border: 1px solid rgba(255, 255, 255, 0.13);
  background-color: #101624;
  box-shadow:
    0 20px 54px -26px rgba(0, 0, 0, 0.68),
    inset 0 1px 0 rgba(255, 255, 255, 0.12);
  transition: border-color 0.24s ease, transform 0.24s ease;
}

.tt-cli-visual-card:hover {
  border-color: rgba(255, 255, 255, 0.3);
  transform: translateY(-2px);
}

.tt-cli-visual-img {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  object-position: center;
  transition: transform 0.6s cubic-bezier(0.22, 1, 0.36, 1);
}

.tt-cli-visual-card:hover .tt-cli-visual-img {
  transform: scale(1.04);
}

.tt-cli-visual-scrim {
  position: absolute;
  inset: 0;
  background: linear-gradient(
    180deg,
    rgba(10, 14, 24, 0.08) 0%,
    rgba(10, 14, 24, 0.14) 45%,
    rgba(10, 14, 24, 0.86) 100%
  );
}

@keyframes tt-blink {
  0%,
  50% {
    opacity: 1;
  }
  51%,
  100% {
    opacity: 0;
  }
}

@media (prefers-reduced-motion: reduce) {
  .tt-cursor {
    animation: none;
  }
}
</style>
