<template>
  <div v-if="usage" ref="rootRef" class="studio-cloud-wrap">
    <button
      type="button"
      class="studio-cloud-pill"
      :class="statusClass"
      :aria-expanded="open"
      aria-haspopup="dialog"
      :title="`个人云盘已用 ${usedLabel} / ${quotaLabel}（最长保留 ${usage.retention_days} 天）`"
      @click="toggle"
    >
      <svg class="studio-cloud-icon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <path d="M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z" />
      </svg>
      <span class="studio-cloud-text">{{ usedLabel }} / {{ quotaLabel }}</span>
      <span class="studio-cloud-meter" aria-hidden="true"><i :style="{ width: `${percent}%` }" /></span>
    </button>

    <div v-if="open" class="studio-cloud-popover" role="dialog" aria-label="个人云盘空间详情">
      <div class="studio-cloud-pop-head">
        <strong>个人云盘</strong>
        <span class="studio-cloud-pop-badge">保留 {{ usage.retention_days }} 天</span>
      </div>
      <div class="studio-cloud-bar" role="progressbar" :aria-valuenow="percent" aria-valuemin="0" aria-valuemax="100" aria-label="个人云盘使用率">
        <span :style="{ width: `${percent}%` }" :class="statusClass" />
      </div>
      <div class="studio-cloud-summary">
        <span>已用 <strong>{{ usedLabel }}</strong> / {{ quotaLabel }}</span>
        <span>{{ percent }}%</span>
      </div>
      <dl class="studio-cloud-breakdown">
        <div>
          <dt>图片作品</dt>
          <dd>{{ usage.image_count }} 组 · {{ formatStorageBytes(usage.image_bytes) }}</dd>
        </div>
        <div>
          <dt>视频成片</dt>
          <dd>{{ usage.video_count }} 条 · {{ formatStorageBytes(usage.video_bytes) }}</dd>
        </div>
      </dl>
      <p class="studio-cloud-note">超过保留天数或达到容量上限后，系统将自动从最早的作品开始清理，不会阻断新作品生成。</p>
      <div class="studio-cloud-pop-foot">
        <router-link to="/membership" class="studio-cloud-upgrade" @click="open = false">升级会员扩容 →</router-link>
        <button type="button" class="studio-cloud-refresh" :disabled="loading" @click="load">{{ loading ? '刷新中…' : '刷新' }}</button>
      </div>
    </div>
  </div>
  <span v-else-if="loading" class="wb-skel wb-skel-pill" aria-hidden="true" />
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { studioSessionGeneration } from './sessionCache'
import {
  readCachedCloudUsage,
  writeCachedCloudUsage,
  formatStorageBytes,
  formatStorageQuotaMB,
  mediaCloudAPI,
  mediaCloudUsagePercent,
  type UserMediaCloudUsage,
} from '@/api/mediaCloud'

const props = defineProps<{
  userId?: number
  refreshKey?: number
}>()

const rootRef = ref<HTMLElement | null>(null)
const usage = ref<UserMediaCloudUsage | null>(readCachedCloudUsage(props.userId))
const loading = ref(true)
const open = ref(false)
let seq = 0

const usedLabel = computed(() => (usage.value ? formatStorageBytes(usage.value.used_bytes) : '0 MB'))
const quotaLabel = computed(() => (usage.value ? formatStorageQuotaMB(usage.value.quota_mb) : ''))
const percent = computed(() => (usage.value ? mediaCloudUsagePercent(usage.value) : 0))
const statusClass = computed(() => {
  if (percent.value >= 95) return 'is-high'
  if (percent.value >= 80) return 'is-warn'
  return ''
})

async function load() {
  const token = ++seq
  const session = studioSessionGeneration()
  loading.value = true
  try {
    const data = await mediaCloudAPI.usage(props.userId)
    if (token === seq && session === studioSessionGeneration()) {
      writeCachedCloudUsage(props.userId, data)
      usage.value = data
    }
  } catch {
    if (token === seq && session === studioSessionGeneration()) {
      writeCachedCloudUsage(props.userId, null)
      usage.value = null
      open.value = false
    }
  } finally {
    if (token === seq) loading.value = false
  }
}

function toggle() {
  open.value = !open.value
  if (open.value && !loading.value) {
    void load()
  }
}

function onPointerDown(event: MouseEvent) {
  if (!open.value) return
  if (rootRef.value && !rootRef.value.contains(event.target as Node)) {
    open.value = false
  }
}

function onKeyDown(event: KeyboardEvent) {
  if (event.key === 'Escape' && open.value) {
    open.value = false
  }
}

onMounted(() => {
  void load()
  document.addEventListener('mousedown', onPointerDown)
  document.addEventListener('keydown', onKeyDown)
})

onBeforeUnmount(() => {
  seq++
  document.removeEventListener('mousedown', onPointerDown)
  document.removeEventListener('keydown', onKeyDown)
})

watch(() => props.userId, () => {
  usage.value = readCachedCloudUsage(props.userId)
  open.value = false
  void load()
})

watch(() => props.refreshKey, (next, prev) => {
  if (next !== undefined && next !== prev) {
    void load()
  }
})
</script>

<style scoped>
.studio-cloud-wrap {
  position: relative;
  display: inline-flex;
  align-items: center;
  flex-shrink: 0;
}

.studio-cloud-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 36px;
  min-width: 146px;
  padding: 0 10px;
  border-radius: 10px;
  border: 1px solid var(--vs-line, var(--studio-border, #e2e8f0));
  background: var(--vs-surface, var(--studio-panel, #ffffff));
  color: var(--vs-ink, var(--studio-text, #1f2937));
  font-size: 12px;
  font-weight: 500;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  cursor: pointer;
  transition: border-color 0.16s ease, color 0.16s ease, background-color 0.16s ease;
}

.studio-cloud-pill:hover {
  border-color: var(--vs-accent, var(--studio-accent, #0f766e));
  color: var(--vs-accent, var(--studio-accent, #0f766e));
}

.studio-cloud-pill.is-warn {
  border-color: rgba(217, 119, 6, 0.45);
  color: #b45309;
}

.dark .studio-cloud-pill.is-warn {
  border-color: rgba(251, 191, 36, 0.45);
  color: #fcd34d;
}

.studio-cloud-pill.is-high {
  border-color: rgba(220, 38, 38, 0.45);
  color: #b91c1c;
}

.dark .studio-cloud-pill.is-high {
  border-color: rgba(248, 113, 113, 0.45);
  color: #fca5a5;
}

.studio-cloud-icon {
  flex-shrink: 0;
  opacity: 0.85;
}

.studio-cloud-meter {
  width: 28px;
  height: 5px;
  border-radius: 999px;
  background: rgba(148, 163, 184, 0.28);
  overflow: hidden;
  flex-shrink: 0;
}

.studio-cloud-meter > i {
  display: block;
  height: 100%;
  border-radius: inherit;
  background: var(--vs-accent, var(--studio-accent, #0f766e));
  transition: width 0.25s ease;
}

.studio-cloud-pill.is-warn .studio-cloud-meter > i {
  background: #d97706;
}

.studio-cloud-pill.is-high .studio-cloud-meter > i {
  background: #dc2626;
}

.studio-cloud-popover {
  position: absolute;
  top: calc(100% + 8px);
  right: 0;
  z-index: 40;
  width: 284px;
  padding: 14px;
  border-radius: 14px;
  border: 1px solid var(--vs-line, #e2e8f0);
  background: var(--vs-surface, #ffffff);
  color: var(--vs-ink, #1f2937);
  box-shadow: 0 12px 32px rgba(15, 23, 42, 0.16);
}

.dark .studio-cloud-popover {
  background: #141b24;
  border-color: #293548;
  color: #f1f5f9;
  box-shadow: 0 14px 36px rgba(0, 0, 0, 0.45);
}

.studio-cloud-pop-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 13px;
}

.studio-cloud-pop-badge {
  font-size: 11px;
  font-weight: 600;
  padding: 2px 8px;
  border-radius: 999px;
  background: rgba(15, 118, 110, 0.1);
  color: #0f766e;
}

.dark .studio-cloud-pop-badge {
  background: rgba(94, 234, 212, 0.14);
  color: #5eead4;
}

.studio-cloud-bar {
  margin-top: 10px;
  height: 7px;
  border-radius: 999px;
  background: rgba(148, 163, 184, 0.24);
  overflow: hidden;
}

.studio-cloud-bar > span {
  display: block;
  height: 100%;
  border-radius: inherit;
  background: var(--vs-accent, #0f766e);
  transition: width 0.25s ease;
}

.studio-cloud-bar > span.is-warn {
  background: #d97706;
}

.studio-cloud-bar > span.is-high {
  background: #dc2626;
}

.studio-cloud-summary {
  margin-top: 7px;
  display: flex;
  justify-content: space-between;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
  color: var(--vs-muted, #64748b);
}

.studio-cloud-summary strong {
  color: var(--vs-ink, #0f172a);
}

.dark .studio-cloud-summary strong {
  color: #f8fafc;
}

.studio-cloud-breakdown {
  margin-top: 10px;
  padding-top: 10px;
  border-top: 1px solid rgba(148, 163, 184, 0.2);
  display: grid;
  gap: 6px;
  font-size: 12px;
}

.studio-cloud-breakdown > div {
  display: flex;
  justify-content: space-between;
  align-items: baseline;
  gap: 8px;
}

.studio-cloud-breakdown dt {
  color: var(--vs-muted, #64748b);
}

.studio-cloud-breakdown dd {
  font-weight: 500;
  font-variant-numeric: tabular-nums;
}

.studio-cloud-note {
  margin-top: 10px;
  font-size: 11.5px;
  line-height: 1.5;
  color: var(--vs-muted, #64748b);
}

.studio-cloud-pop-foot {
  margin-top: 10px;
  padding-top: 10px;
  border-top: 1px solid rgba(148, 163, 184, 0.2);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 12px;
}

.studio-cloud-upgrade {
  font-weight: 600;
  color: var(--vs-accent, #0f766e);
  text-decoration: none;
}

.studio-cloud-upgrade:hover {
  text-decoration: underline;
}

.studio-cloud-refresh {
  border: 0;
  background: transparent;
  padding: 2px 4px;
  font-size: 12px;
  color: var(--vs-muted, #64748b);
  cursor: pointer;
}

.studio-cloud-refresh:hover:not(:disabled) {
  color: var(--vs-ink, #0f172a);
}

.dark .studio-cloud-refresh:hover:not(:disabled) {
  color: #f8fafc;
}

@media (max-width: 760px) {
  .studio-cloud-meter {
    display: none;
  }
  .studio-cloud-popover {
    right: -24px;
    width: min(284px, calc(100vw - 24px));
  }
}
</style>
