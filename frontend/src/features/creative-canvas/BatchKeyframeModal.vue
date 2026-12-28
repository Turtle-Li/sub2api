<template>
  <div class="cc-modal-backdrop" role="dialog" aria-modal="true" aria-label="批量定帧图"
    @click.self="close" @keydown.esc.stop.prevent="close">
    <div class="cc-modal-card cc-batch-modal cc-production cc-production-dialog" @keydown.tab="trapFocus">
      <header class="cc-modal-head">
        <div>
          <h3>批量定帧图</h3>
          <p class="cc-batch-guard-note">先确认每镜首帧，再选择视频模型。重抽只替换首帧连线。</p>
        </div>
        <button ref="closeButton" type="button" class="cc-studio-btn" @click="close">关闭</button>
      </header>
      <section class="kf-config">
        <div v-if="loading" class="cc-batch-config-grid cc-production-config">
          <span v-for="slot in 3" :key="slot" class="cc-config-placeholder" aria-hidden="true">
            <span class="cc-shimmer" />
            <span class="cc-shimmer" />
          </span>
          <span class="cc-sr-only" role="status">正在读取可用生图模型…</span>
        </div>
        <div v-else-if="model" class="cc-batch-config-grid cc-production-config">
          <label class="cc-batch-field">
            <span>生图模型</span>
            <select class="cc-batch-select" v-model="index" :disabled="busy">
              <option v-for="(choice, i) in choices" :key="i" :value="i">{{ choice.model.id }} · {{ choice.model.provider }}</option>
            </select>
          </label>
          <label class="cc-batch-field">
            <span>画幅比例</span>
            <select class="cc-batch-select" v-model="aspect" :disabled="busy || !aspect">
              <option v-if="!aspect" value="">模型默认</option>
              <option v-for="a in model.capabilities?.aspect_ratios" :key="a">{{ a }}</option>
            </select>
          </label>
          <label class="cc-batch-field">
            <span>清晰度</span>
            <select class="cc-batch-select" v-model="size" :disabled="busy">
              <option v-for="s in model.capabilities?.image_sizes?.length ? model.capabilities.image_sizes : ['1K']" :key="s">{{ s }}</option>
            </select>
          </label>
        </div>
      </section>
      <p v-if="!rows.length" class="cc-batch-config-status">暂无视频分镜，请先在画布添加草稿。</p>
      <ul class="kf-list">
        <li v-for="{ shot, frame, blocked: reason, text, source } in rows" :key="shot.id">
          <label>
            <input v-model="selected" type="checkbox" :value="shot.id" :disabled="busy || !!reason || !!progress[shot.id]?.finished" />
            <span class="kf-preview">
              <Transition name="cc-thumb">
                <img v-if="frame && thumbCache.get(frame.image).url" :src="thumbCache.get(frame.image).url" alt="首帧" />
              </Transition>
              <ProductionIcon v-if="!frame" name="frame" :size="21" />
              <span v-else-if="['idle', 'loading'].includes(thumbCache.get(frame.image).status)"
                class="cc-shimmer" aria-hidden="true" />
              <span v-else-if="!thumbCache.get(frame.image).url" class="kf-unavailable">暂不可用</span>
            </span>
            <span class="kf-detail">
              <strong>{{ shot.title || '分镜' }}</strong>
              <small :title="text">{{ text }}</small>
              <span v-if="reason" class="kf-warn">{{ reason }}</span>
              <span v-if="progress[shot.id]?.warning" class="kf-warn">{{ progress[shot.id].warning }}</span>
            </span>
          </label>
          <div class="kf-state">
            <span class="cc-tag has-dot" :class="stateClass(shot.id, reason, !!frame)">
              {{ progress[shot.id]?.label || (reason ? '已锁定' : frame ? '已定帧' : source ? '勾选将替换原输入' : '待开始') }}
            </span>
            <button v-if="progress[shot.id]?.retry" type="button" class="cc-studio-btn" data-retry :disabled="busy" @click="retry(shot.id)">单镜重试</button>
          </div>
        </li>
      </ul>
      <p v-if="error || blocked" role="alert" class="cc-dir-alert is-warn">{{ blocked || error }}</p>
      <footer class="cc-settlement">
        <p v-if="busy" class="kf-warn" role="status">关闭后停止跟踪和回写，已提交的任务仍可能扣费。可在生图工作台查看结果。</p>
        <div v-else-if="loading" class="kf-quote cc-shimmer" aria-hidden="true" />
        <div v-else-if="model" class="kf-quote" aria-live="polite">
          <span>已选 {{ count }} 张 · 预估 <strong>{{ quote || '待报价' }}</strong></span>
          <span v-if="official">官方参考 {{ official }}</span>
        </div>
        <div class="kf-actions">
          <button v-if="videoIds.length" data-video type="button" class="cc-studio-btn" :disabled="busy" @click="next">
            确认首帧，进入批量图生视频 <ProductionIcon name="next" />
          </button>
          <button data-confirm type="button" class="cc-studio-btn is-primary" :disabled="!canSubmit" @click="confirm">
            {{ busy ? '生成中…' : `确认生成 ${count} 张首帧图` }}
          </button>
        </div>
      </footer>
    </div>
  </div>
</template>

<script setup lang="ts">
import ProductionIcon from './ProductionIcon.vue'
import { onMounted, ref, watch } from 'vue'
import type { CanvasImageThumbCache } from './imageThumbCache'
import { useCanvasBatchKeyframes, type KeyframeEditor } from './useCanvasBatchKeyframes'

const props = defineProps<{
  editor: KeyframeEditor
  getOwnerId: () => number | undefined
  focusIds?: readonly string[]
  thumbCache: CanvasImageThumbCache
}>()
const emit = defineEmits<{ close: []; openBatchQueue: [ids: string[]] }>()
const closeButton = ref<HTMLButtonElement>()
onMounted(() => closeButton.value?.focus())
const { rows, selected, count, choices, index, model, size, aspect, quote, official, loading, busy, blocked,
  canSubmit, error, progress, confirm, retry, videoIds, stop } =
  useCanvasBatchKeyframes(props.editor, props.getOwnerId, props.focusIds, () => emit('close'))
watch(rows, list => {
  for (const row of list) {
    if (row.frame && props.thumbCache.get(row.frame.image).status === 'idle') void props.thumbCache.ensure(row.frame.image)
  }
}, { immediate: true })
function stateClass(id: string, reason: string, hasFrame: boolean) {
  const state = progress.value[id]
  if (state?.retry || reason || (state?.finished && state.label !== '已定帧')) return 'is-locked'
  if (state && !state.finished) return busy.value ? 'is-working' : 'is-locked'
  return hasFrame || state?.finished ? 'is-complete' : ''
}
function trapFocus(event: KeyboardEvent) {
  const card = event.currentTarget as HTMLElement
  const controls = card.querySelectorAll<HTMLElement>('button:enabled, select:enabled, input:enabled')
  const first = controls[0]
  const last = controls[controls.length - 1]
  if (event.shiftKey ? event.target === first : event.target === last) {
    event.preventDefault()
    const target = event.shiftKey ? last : first
    target?.focus()
  }
}
function close() {
  stop()
  emit('close')
}
function next() {
  const ids = [...videoIds.value]
  close()
  emit('openBatchQueue', ids)
}
</script>

<style scoped>
.kf-config { flex: none; min-height: 76px; }
.kf-config .cc-batch-field { min-width: 0; }
.kf-list { display: grid; gap: 8px; min-height: 98px; overflow: auto; margin: 0; padding: 0; }
.kf-list:empty { display: none; }
.kf-list li, .kf-list label, .kf-actions { display: flex; align-items: center; gap: 12px; }
.kf-list li {
  min-width: 0;
  padding: 12px;
  border: 1px solid var(--cc-line);
  border-radius: 12px;
  background: var(--cc-field);
}
.kf-list li:has(input:checked) { border-color: var(--lg-accent-border); }
.kf-list label { flex: 1; min-width: 0; cursor: pointer; }
.kf-list label:has(input:disabled) { cursor: default; }
.kf-list input { flex: none; width: 15px; height: 15px; }
.kf-preview {
  display: grid;
  flex: none;
  width: 52px;
  height: 72px;
  place-items: center;
  background: var(--cc-recess);
  color: var(--cc-muted);
  border-radius: 8px;
}
.kf-preview .cc-shimmer { width: 100%; height: 100%; border-radius: inherit; }
.kf-unavailable { font-size: 11px; text-align: center; }
.kf-preview img { width: 100%; height: 72px; object-fit: cover; border-radius: inherit; }
.kf-detail { min-width: 0; }
.kf-detail small {
  display: -webkit-box;
  margin-top: 3px;
  overflow: hidden;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  color: var(--cc-muted);
  font-size: 12px;
}
.kf-state { display: grid; justify-items: end; gap: 6px; max-width: 36%; }
.kf-warn { display: block; color: var(--cc-amber); font-size: 12px; }
.kf-quote { display: grid; gap: 3px; min-height: 42px; align-content: center; }
.kf-quote.cc-shimmer { width: 142px; border-radius: 8px; }
.kf-quote strong { text-shadow: 0 2px 12px var(--lg-accent-glow); }
.kf-actions { margin-left: auto; flex-wrap: wrap; gap: 8px; }
@media (max-width: 600px) {
  .kf-list li { flex-wrap: wrap; gap: 6px; }
  .kf-list label { flex-basis: 100%; gap: 8px; }
  .kf-state { max-width: 100%; margin-left: 83px; }
}
</style>
