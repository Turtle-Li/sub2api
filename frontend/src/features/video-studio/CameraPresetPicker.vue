<template>
  <details class="vs-cam-box" :open="expanded" @toggle="onToggle">
    <summary class="vs-label-row wb-label-row vs-cam-head">
      <span class="wb-label">运镜预设</span>
      <span class="vs-cam-summary-right">
        <span v-if="activePreset" class="vs-cam-active-pill">{{ activePreset.label }}</span>
        <small v-else class="wb-label-meta">可视化选镜 · 一键嵌入描述</small>
      </span>
    </summary>
    <div class="vs-cam-grid" role="group" aria-label="可视化运镜预设">
      <button
        v-for="preset in CAMERA_PRESETS"
        :key="preset.id"
        type="button"
        class="vs-cam-card"
        :class="{ 'is-active': activeId === preset.id }"
        :aria-pressed="activeId === preset.id"
        :disabled="disabled"
        :title="preset.clause"
        @click="togglePreset(preset)"
      >
        <span class="vs-cam-icon" aria-hidden="true">
          <svg viewBox="0 0 28 20" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
            <path v-for="(d, idx) in preset.paths" :key="idx" :d="d" />
          </svg>
        </span>
        <span class="vs-cam-label">{{ preset.label }}</span>
      </button>
    </div>
  </details>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'

export interface CameraPreset {
  readonly id: string
  readonly label: string
  readonly clause: string
  readonly paths: readonly string[]
}

const CAMERA_PRESETS: readonly CameraPreset[] = [
  {
    id: 'static',
    label: '固定机位',
    clause: '固定三脚架机位，画面稳定无晃动',
    paths: ['M5 5h18v10H5z', 'M14 8v4', 'M12 10h4'],
  },
  {
    id: 'push_in',
    label: '缓慢推进',
    clause: '镜头缓慢平滑推进至主体特写',
    paths: ['M3 3h22v14H3z', 'M9 7h10v6H9z', 'M5 5l3 2', 'M23 5l-3 2', 'M5 15l3-2', 'M23 15l-3-2'],
  },
  {
    id: 'pull_out',
    label: '平滑拉远',
    clause: '镜头平稳拉远，逐步展现完整环境景深',
    paths: ['M8 6h12v8H8z', 'M7 5L4 3', 'M21 5l3-2', 'M7 15l-3 2', 'M21 15l3 2'],
  },
  {
    id: 'pan_left',
    label: '水平左摇',
    clause: '镜头平稳水平向左摇移扫过画面',
    paths: ['M22 10H6', 'M10 6l-4 4 4 4', 'M22 6v8'],
  },
  {
    id: 'pan_right',
    label: '水平右摇',
    clause: '镜头平稳水平向右摇移扫过画面',
    paths: ['M6 10h16', 'M18 6l4 4-4 4', 'M6 6v8'],
  },
  {
    id: 'orbit',
    label: '环绕主体',
    clause: '镜头围绕主体 180 度弧形环绕运镜，景深柔和变化',
    paths: ['M14 8a2 2 0 1 0 0 4 2 2 0 0 0 0-4z', 'M5 11c0 3.5 4 5.5 9 5.5s9-2 9-5.5c0-2.4-2.2-4.3-5.5-5', 'M19 4l-2 2 2.5 1.5'],
  },
  {
    id: 'follow',
    label: '平稳跟拍',
    clause: '镜头与主体保持等距平稳跟拍，突出行进动感',
    paths: ['M4 13c4-5 8-5 12-1s6 1 8-2', 'M21 9l3 1-1 3'],
  },
  {
    id: 'low_tilt_up',
    label: '低角仰摇',
    clause: '低角度机位由下向上缓慢仰摇，营造宏大纵深感',
    paths: ['M14 16V4', 'M10 8l4-4 4 4', 'M6 16h16'],
  },
  {
    id: 'aerial_dive',
    label: '航拍俯冲',
    clause: '高空航拍视角流畅向前俯冲推进，视野开阔震撼',
    paths: ['M5 5c6 0 10 3 16 10', 'M17 15h4v-4'],
  },
  {
    id: 'dolly_zoom',
    label: '希区柯克',
    clause: '希区柯克式滑动变焦运镜，主体大小不变而背景剧烈拉伸',
    paths: ['M11 7h6v6h-6z', 'M3 10h5', 'M5 8l-2 2 2 2', 'M25 10h-5', 'M23 8l2 2-2 2'],
  },
]

const props = defineProps<{
  prompt: string
  disabled?: boolean
}>()

const emit = defineEmits<{
  updatePrompt: [next: string]
}>()

const expanded = ref(false)

const activePreset = computed(() =>
  CAMERA_PRESETS.find(p => props.prompt.includes(p.clause)) ?? null,
)
const activeId = computed(() => activePreset.value?.id ?? '')

function onToggle(event: Event) {
  expanded.value = (event.currentTarget as HTMLDetailsElement).open
}

function stripExistingClause(raw: string): string {
  let out = raw
  for (const p of CAMERA_PRESETS) {
    if (out.includes(p.clause)) {
      out = out
        .replace(new RegExp(`[，,。；;\\s]*${escapeRegExp(p.clause)}[，,。；;\\s]*`, 'g'), '，')
        .replace(/^[，,。；;\s]+|[，,。；;\s]+$/g, '')
    }
  }
  return out.trim()
}

function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

function togglePreset(preset: CameraPreset) {
  if (props.disabled) return
  const already = activeId.value === preset.id
  const stripped = stripExistingClause(props.prompt)
  if (already) {
    emit('updatePrompt', stripped)
    return
  }
  if (!stripped) {
    emit('updatePrompt', `${preset.clause}。`)
    return
  }
  const sep = /[。！？!?]$/.test(stripped) ? '' : '，'
  emit('updatePrompt', `${stripped}${sep}${preset.clause}。`)
}
</script>

<style scoped>
.vs-cam-box {
  border: 1px solid var(--vs-line, var(--lg-border));
  border-radius: 14px;
  background: color-mix(in srgb, var(--vs-surface, var(--lg-surface)) 82%, transparent);
  backdrop-filter: blur(12px);
  padding: 9px 12px;
  transition: border-color 0.16s ease;
}

.vs-cam-box[open] {
  border-color: var(--lg-border-strong);
}

.vs-cam-head {
  cursor: pointer;
  list-style: none;
  user-select: none;
}

.vs-cam-head::-webkit-details-marker {
  display: none;
}

.vs-cam-summary-right {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.vs-cam-active-pill {
  padding: 2px 9px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 700;
  background: var(--lg-accent-soft);
  color: var(--lg-accent);
  border: 1px solid var(--lg-accent-border);
}

.vs-cam-grid {
  display: grid;
  grid-template-columns: repeat(5, minmax(0, 1fr));
  gap: 6px;
  margin-top: 10px;
}

.vs-cam-card {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 5px;
  padding: 9px 4px;
  border: 1px solid var(--vs-line, var(--lg-border));
  border-radius: 11px;
  background: color-mix(in srgb, var(--lg-surface-strong) 90%, transparent);
  color: var(--lg-ink-2);
  font: inherit;
  cursor: pointer;
  transition: border-color 0.16s ease, background-color 0.16s ease, color 0.16s ease, transform 0.14s ease, box-shadow 0.16s ease;
}

.vs-cam-card:hover:not(:disabled) {
  border-color: var(--lg-accent-border);
  background: var(--lg-accent-soft);
  color: var(--lg-accent);
  transform: translateY(-1px);
}

.vs-cam-card.is-active {
  border-color: var(--lg-accent);
  background: var(--lg-accent-soft);
  color: var(--lg-accent);
  font-weight: 700;
  box-shadow: 0 6px 16px -8px var(--lg-accent-glow);
}

.vs-cam-card:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.vs-cam-icon {
  display: inline-flex;
  width: 26px;
  height: 18px;
}

.vs-cam-icon svg {
  width: 100%;
  height: 100%;
}

.vs-cam-label {
  font-size: 11px;
  line-height: 1.2;
  white-space: nowrap;
}

@media (max-width: 440px) {
  .vs-cam-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}
</style>
