<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Copy, Check, Terminal } from 'lucide-vue-next'

type PlatformTab = 'unix' | 'wget' | 'windows' | 'skill'

const activeTab = ref<PlatformTab>('unix')
const copied = ref(false)
const latestVersion = ref('2.2.2')
const isLive = ref(false)

const baseUrl = 'https://ttapi.cloud'

const commands: Record<PlatformTab, { label: string; note: string; cmd: string }> = {
  unix: {
    label: 'macOS / Linux (curl)',
    note: '自动校验 SHA-256 并安装到 $HOME/.local/bin/ttapi；旧版授权自动沿用。',
    cmd: `(f="$(mktemp)" && trap 'rm -f "$f"' EXIT && curl -fsSL "${baseUrl}/cli/install.sh" -o "$f" && sh "$f")`,
  },
  wget: {
    label: 'Linux (仅 wget)',
    note: '适用于精简容器、BusyBox 或未预装 curl 的 Linux 服务器环境。',
    cmd: `(f="$(mktemp)" && trap 'rm -f "$f"' EXIT && wget -qO "$f" "${baseUrl}/cli/install.sh" && sh "$f")`,
  },
  windows: {
    label: 'Windows PowerShell',
    note: '在 PowerShell 中直接执行，自动下载对应架构二进制并校验哈希。',
    cmd: `irm "${baseUrl}/cli/install.ps1" | iex`,
  },
  skill: {
    label: '托管 Agent Skill',
    note: '将 <host> 替换为 claude-code / codex / cursor / openclaw / antigravity / agents 之一。',
    cmd: `ttapi skill install --host <claude-code|codex|cursor|openclaw|antigravity|agents> --adopt --json`,
  },
}

const current = computed(() => commands[activeTab.value])

async function copyCmd() {
  if (typeof navigator === 'undefined') return
  try {
    await navigator.clipboard.writeText(current.value.cmd)
    copied.value = true
    window.setTimeout(() => {
      copied.value = false
    }, 2000)
  } catch {
    copied.value = false
  }
}

onMounted(async () => {
  try {
    const resp = await fetch('/live-api/cli-manifest', { headers: { accept: 'application/json' } })
    if (!resp.ok) return
    const data = await resp.json()
    if (data?.version) {
      latestVersion.value = String(data.version).replace(/^v/i, '')
      isLive.value = true
    }
  } catch {
    // Keep fallback baseline version silently
  }
})
</script>

<template>
  <div class="tt-cli-box">
    <div class="tt-cli-head">
      <div class="tt-cli-tabs">
        <button
          v-for="(item, key) in commands"
          :key="key"
          type="button"
          class="tt-cli-tab"
          :class="{ 'is-active': activeTab === key }"
          @click="activeTab = key as PlatformTab"
        >
          {{ item.label }}
        </button>
      </div>

      <span class="tt-cli-ver">
        <Terminal :size="13" />
        <span>v{{ latestVersion }}</span>
        <span v-if="isLive" class="tt-cli-live">LIVE</span>
      </span>
    </div>

    <div class="tt-cli-code-row">
      <pre class="tt-cli-pre"><code>{{ current.cmd }}</code></pre>
      <button type="button" class="tt-cli-copy" @click="copyCmd">
        <Check v-if="copied" :size="14" />
        <Copy v-else :size="14" />
        <span>{{ copied ? '已复制' : '复制命令' }}</span>
      </button>
    </div>

    <p class="tt-cli-note">{{ current.note }}</p>
  </div>
</template>

<style scoped>
.tt-cli-box {
  margin: 20px 0 26px;
  border-radius: 16px;
  border: 1px solid var(--tt-border-subtle);
  background: var(--tt-surface-card);
  overflow: hidden;
  box-shadow: var(--tt-shadow-card);
}

.tt-cli-head {
  padding: 12px 14px;
  border-bottom: 1px solid var(--tt-border-subtle);
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.tt-cli-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.tt-cli-tab {
  padding: 5px 11px;
  border-radius: 999px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--tt-text-secondary);
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
}

.tt-cli-tab.is-active {
  color: var(--vp-c-brand-1);
  background: var(--vp-c-brand-soft);
  border-color: rgba(56, 189, 248, 0.28);
}

.tt-cli-ver {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-family: var(--vp-font-family-mono);
  font-size: 12px;
  color: var(--tt-text-secondary);
}

.tt-cli-live {
  padding: 1px 6px;
  border-radius: 999px;
  font-size: 10px;
  font-weight: 700;
  color: #10b981;
  background: rgba(16, 185, 129, 0.14);
}

.tt-cli-code-row {
  padding: 14px 16px;
  display: flex;
  align-items: center;
  gap: 12px;
  background: rgba(11, 14, 20, 0.72);
}

:root:not(.dark) .tt-cli-code-row {
  background: #0f172a;
}

.tt-cli-pre {
  flex: 1;
  margin: 0 !important;
  overflow-x: auto;
  color: #e2e8f0;
  font-family: var(--vp-font-family-mono);
  font-size: 13px;
  line-height: 1.55;
}

.tt-cli-copy {
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 7px 12px;
  border-radius: 10px;
  border: 1px solid rgba(255, 255, 255, 0.16);
  background: rgba(255, 255, 255, 0.08);
  color: #f8fafc;
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  transition: background-color 0.16s ease;
}

.tt-cli-copy:hover {
  background: rgba(56, 189, 248, 0.24);
}

.tt-cli-note {
  margin: 0 !important;
  padding: 10px 16px;
  font-size: 12.5px !important;
  color: var(--tt-text-muted);
  border-top: 1px solid var(--tt-border-subtle);
}

@media (max-width: 640px) {
  .tt-cli-code-row {
    flex-direction: column;
    align-items: stretch;
  }
}
</style>
