<template>
  <div class="story-table cc-production" aria-label="分镜表">
    <div v-if="!groups.length" class="story-empty">
      <ProductionIcon name="film" :size="36" />
      <strong>还没有分镜</strong>
      <p>可以在画布添加视频分镜，或让 AI 导演把故事拆成镜头。</p>
      <button type="button" class="cc-studio-btn is-primary" @click="emit('openDirector')">
        打开 AI 导演生成分镜 <ProductionIcon name="next" />
      </button>
    </div>
    <section v-for="group in groups" :key="group.id" :aria-label="group.title">
      <header>
        <div class="story-heading">
          <h3>{{ group.title }}</h3>
          <div class="story-counts">
            <span>{{ group.rows.length }} 镜</span>
            <span class="has-dot">已定帧 {{ group.frames }}</span>
            <span>已成片 {{ group.done }}</span>
          </div>
        </div>
        <div class="story-tools">
          <button type="button" class="cc-studio-btn" :disabled="!group.drafts.length" @click="emit('openBatchKeyframes', group.drafts)">
            <ProductionIcon name="image" />批量定帧图
          </button>
          <button type="button" class="cc-studio-btn" :disabled="!group.drafts.length" @click="emit('openBatchQueue', group.drafts)">
            <ProductionIcon name="video" />批量生视频
          </button>
          <button type="button" class="cc-studio-btn" @click="emit('openBatchVoiceover', group.ids)">
            <ProductionIcon name="wave" />批量分角色配音
          </button>
        </div>
      </header>
      <table :aria-label="group.title + '镜头列表'">
        <tbody>
          <tr v-for="({ node, frame, status, completed, running }, i) in group.rows" :key="node.id"
            class="story-shot" :class="{ selected: node.id === selectedId }">
            <td class="story-monitor">
              <span class="story-number">{{ String(i + 1).padStart(2, '0') }}</span>
              <button v-if="frame" class="story-preview" type="button"
                :aria-label="thumbCache.get(frame.image).status === 'error' ? '首帧暂不可用，重试加载' : '放大预览首帧'"
                @click="previewFrame(frame)">
                <Transition name="cc-thumb">
                  <img v-if="thumbCache.get(frame.image).url" :src="thumbCache.get(frame.image).url" alt="首帧" />
                </Transition>
                <template v-if="!thumbCache.get(frame.image).url">
                  <span v-if="['idle', 'loading'].includes(thumbCache.get(frame.image).status)"
                    class="story-preview-shimmer cc-shimmer" aria-hidden="true" />
                  <span v-else>首帧暂不可用</span>
                </template>
              </button>
              <div v-else class="story-preview">
                <ProductionIcon :name="node.kind === 'video' ? 'film' : 'frame'" :size="28" />
                {{ node.kind === 'video' ? '导入成片' : '待定帧' }}
              </div>
              <button v-if="node.kind === 'video-draft'" type="button" data-frame @click="emit('openBatchKeyframes', [node.id])">
                <ProductionIcon :name="frame ? 'retry' : 'plus'" :size="13" />{{ frame ? '重抽首帧' : '定帧此镜' }}
              </button>
            </td>
            <td class="story-composer">
              <div class="story-meta">
                <input aria-label="镜头标题" :value="node.title" placeholder="分镜标题" :maxlength="MAX_NODE_TITLE_LENGTH"
                  @input="edit(node, 'title', $event)" @blur="emit('commitEdit')" />
                <label v-for="field in shotFields" :key="field.key" class="story-param">
                  {{ field.label }}
                  <input :aria-label="field.label" placeholder="未设置" :value="node[field.key]" :maxlength="SHOT_FIELD_LIMITS[field.key]"
                    @input="edit(node, field.key, $event)" @blur="emit('commitEdit')" />
                </label>
              </div>
              <div class="story-prompts">
                <label v-for="field in promptFields" :key="field.key">
                  <span><ProductionIcon :name="field.key === 'prompt' ? 'video' : 'image'" :size="14" />
                    {{ field.key === 'prompt' ? field.label : '首帧定帧提示词' }}</span>
                  <textarea rows="3" :aria-label="field.label" :value="node[field.key]" :placeholder="field.placeholder"
                    :maxlength="MAX_PROMPT_LENGTH" @input="edit(node, field.key, $event)" @blur="emit('commitEdit')" />
                </label>
              </div>
              <div class="story-dialogue">
                <ProductionIcon name="mic" :size="17" />
                <textarea rows="2" aria-label="台词" :value="node.narration" placeholder="旁白或对白" :maxlength="MAX_NARRATION_LENGTH"
                  @input="edit(node, 'narration', $event)" @blur="emit('commitEdit')" />
                <span v-if="node.voiceover_audio_id" class="cc-tag has-dot is-complete">已配音</span>
                <button type="button" class="cc-studio-btn" @click="emit('openBatchVoiceover', [node.id])">单镜配音</button>
              </div>
            </td>
            <td class="story-production">
              <strong class="cc-tag has-dot" :class="{ 'is-complete': completed, 'is-working': !completed && running }">{{ status }}</strong>
              <div class="story-cast">
                <span v-for="actor in node.characters" :key="actor.character_id" class="cc-tag is-cast">{{ handle(actor) }}</span>
                <span v-if="!node.characters?.length">未绑定角色</span>
              </div>
              <label class="story-param">说话人
                <input aria-label="说话人" placeholder="角色或旁白" :value="node.speaker" :maxlength="SHOT_FIELD_LIMITS.speaker"
                  @input="edit(node, 'speaker', $event)" @blur="emit('commitEdit')" />
              </label>
              <div class="story-actions">
                <button type="button" class="cc-studio-btn" data-locate @click="emit('locateNode', node.id)">
                  <ProductionIcon name="locate" />定位到画布
                </button>
                <button type="button" class="cc-studio-btn" @click="emit('inspectDraft', node.id, $event.currentTarget as HTMLElement)">
                  <ProductionIcon name="edit" />编辑详情
                </button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, watch } from 'vue'
import ProductionIcon from './ProductionIcon.vue'
import type { CharacterCardBundle } from '@/types/digitalAsset'
import { nodeInsideGroup, compareReadingOrder } from './canvasGraphContext'
import { MAX_NODE_TITLE_LENGTH, MAX_NARRATION_LENGTH, MAX_PROMPT_LENGTH, SHOT_FIELD_LIMITS } from './document'
import type { CanvasImageThumbCache } from './imageThumbCache'
import type { CanvasCharacterRef, CanvasDocument, CanvasNodeDoc, CreativeCanvas } from './types'
import { isUsableTake, resolveDraftTakes } from './upstreamAdapter'
import { firstFrameImage } from './useCanvasBatchKeyframes'

const props = defineProps<{
  board: CreativeCanvas
  doc: CanvasDocument
  thumbCache: CanvasImageThumbCache
  characterBundles: readonly CharacterCardBundle[]
  selectedId?: string | null
}>()
type Field = 'title' | 'shot_size' | 'camera_move' | 'speaker' | 'keyframe_prompt' | 'prompt' | 'narration'
const emit = defineEmits<{
  changeNode: [id: string, patch: Partial<Record<Field, string>>]
  commitEdit: []
  openBatchKeyframes: [ids: string[]]
  openBatchQueue: [ids: string[]]
  openBatchVoiceover: [ids: string[]]
  inspectDraft: [id: string, trigger: HTMLElement]
  previewImage: [id: string]
  locateNode: [id: string]
  openDirector: []
}>()
const shotFields = [{ key: 'shot_size', label: '景别' }, { key: 'camera_move', label: '运镜' }] as const
const promptFields = [
  { key: 'keyframe_prompt', label: '首帧提示词', placeholder: '留空时使用视频提示词' },
  { key: 'prompt', label: '视频动态提示词', placeholder: '描述动作、镜头与节奏' },
] as const
function edit(node: CanvasNodeDoc, field: Field, event: Event) {
  emit('changeNode', node.id, { [field]: (event.target as HTMLInputElement).value })
}
function handle(actor: CanvasCharacterRef) {
  const card = props.characterBundles.find(b => b.asset.id === actor.character_id)
  return '@' + (card?.handle || actor.handle || actor.name || actor.character_id).replace(/^@/, '')
}
function previewFrame(frame: CanvasNodeDoc) {
  if (props.thumbCache.get(frame.image).status === 'error') {
    void props.thumbCache.ensure(frame.image)
    return
  }
  emit('previewImage', frame.id)
}
function rowFor(node: CanvasNodeDoc) {
  const { takes } = resolveDraftTakes(node, props.board.attempts)
  const completed = node.kind === 'video' ? Number(props.board.assets[node.id]?.available === true) : takes.filter(isUsableTake).length
  const running = takes.some(t => !t.unavailable && (!t.job || ['queued', 'pending', 'running', 'processing'].includes(t.job.status)))
  const status = completed ? `已成片 ${completed} Take${running ? ' · 生成中' : ''}`
    : running ? '生成中' : node.kind === 'video' ? '成片不可用' : '待拍'
  return { node, frame: firstFrameImage(props.doc, props.board, node.id), status, completed, running }
}

function ordered(nodes: CanvasNodeDoc[]) {
  const remaining = new Map(nodes.sort(compareReadingOrder).map(n => [n.id, n]))
  const parents = new Map<string, string[]>()
  for (const { source, target } of props.doc.edges) {
    if (remaining.has(source) && remaining.has(target)) parents.set(target, [...(parents.get(target) ?? []), source])
  }
  const result: CanvasNodeDoc[] = []
  while (remaining.size) {
    const candidates = [...remaining.values()]
    const next = candidates.find(n => !parents.get(n.id)?.some(id => remaining.has(id))) ?? candidates[0]
    result.push(next)
    remaining.delete(next.id)
  }
  return result
}
const groups = computed(() => {
  const scenes = props.doc.nodes.filter(n => n.kind === 'group').sort(compareReadingOrder)
  const buckets = new Map<string, CanvasNodeDoc[]>([...scenes.map(g => [g.id, []] as [string, CanvasNodeDoc[]]), ['', []]])
  for (const node of props.doc.nodes) {
    if (node.kind !== 'video-draft' && node.kind !== 'video') continue
    const scene = scenes.find(g => nodeInsideGroup(node, g))
    buckets.get(scene?.id ?? '')!.push(node)
  }
  return [...buckets].filter(([, nodes]) => nodes.length).map(([id, nodes]) => {
    const rows = ordered(nodes).map(rowFor)
    const title = id ? scenes.find(g => g.id === id)?.title || '未命名场次' : '未分组镜头'
    return { id, title, rows, ids: rows.map(r => r.node.id), drafts: rows.filter(r => r.node.kind === 'video-draft').map(r => r.node.id),
      frames: rows.filter(r => r.frame).length, done: rows.filter(r => r.completed).length }
  })
})
watch(groups, list => {
  for (const group of list) for (const { frame } of group.rows) {
    if (frame && props.thumbCache.get(frame.image).status === 'idle') void props.thumbCache.ensure(frame.image)
  }
}, { immediate: true })
</script>

<style scoped>
.story-table {
  position: absolute;
  z-index: 14;
  inset: 0;
  isolation: isolate;
  container: sheet / inline-size;
  overflow: auto;
  overscroll-behavior: contain;
  padding: 0 clamp(10px, 2vw, 32px) 72px;
  background: var(--cc-bg);
  font-size: 13px;
}
.story-table::before {
  content: '';
  position: absolute;
  z-index: -1;
  inset: 0 0 auto;
  height: 400px;
  pointer-events: none;
  background: radial-gradient(ellipse at 12% 0%, var(--lg-accent-soft), transparent 61%),
    radial-gradient(ellipse at 88% 0%, color-mix(in srgb, var(--cc-violet) 9%, transparent), transparent 57%);
}
section { max-width: 1420px; margin-inline: auto; }
section + section { margin-top: 12px; }
.story-empty, .story-shot {
  border: 1px solid var(--cc-line);
  border-radius: 16px;
  background: var(--cc-surface);
  box-shadow: var(--lg-specular), 0 8px 22px -16px rgba(15,23,42,.22);
  backdrop-filter: blur(20px);
}
.story-empty {
  display: grid;
  justify-items: center;
  gap: 12px;
  max-width: 420px;
  margin: clamp(32px, 18vh, 220px) auto 0;
  padding: 38px 24px;
  text-align: center;
}
.story-empty > svg { color: var(--cc-accent); }
.story-empty strong { font-size: 18px; }
.story-empty p { max-width: 28em; color: var(--cc-muted); margin-bottom: 8px; }
header, .story-heading, .story-counts, .story-tools, .story-cast, .story-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
header { justify-content: space-between; gap: 12px; padding: 24px 0 14px; }
.story-heading { gap: 12px; }
h3 { font-size: 16px; font-weight: 700; letter-spacing: -.02em; overflow-wrap: anywhere; }
.story-counts {
  padding: 5px 10px;
  background: var(--cc-surface);
  border-radius: 999px;
  color: var(--cc-muted);
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
}
.story-counts span { display: inline-flex; align-items: center; gap: 5px; }
.story-counts .has-dot::before { background: var(--lg-accent); }
.story-counts span:last-child { border-left: 1px solid var(--cc-line); padding-left: 8px; }
.story-tools button { backdrop-filter: blur(16px); }
table { display: block; width: 100%; }
tbody { display: grid; grid-template-columns: minmax(0, 1fr); gap: 12px; }
.story-shot {
  display: grid;
  grid-template-columns: 148px minmax(0, 1fr) 236px;
  gap: 18px;
  padding: 16px;
}
.story-shot:is(.selected, :focus-within) {
  border-color: var(--lg-accent-border);
  box-shadow: var(--lg-specular), 0 6px 23px -12px var(--lg-accent-glow);
}
td { min-width: 0; padding: 0; }
.story-monitor {
  position: relative;
  isolation: isolate;
  align-self: start;
  aspect-ratio: 9 / 14;
  width: 100%;
  border-radius: 12px;
  background: radial-gradient(ellipse at 50% 30%, #202e41, #0b101b);
  color: #b6c3d6;
  font-size: 12px;
}
.story-preview, .story-monitor::after {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  border-radius: inherit;
}
.story-preview { display: grid; justify-items: center; align-content: center; gap: 9px; overflow: hidden; }
button.story-preview { cursor: zoom-in; }
.story-preview-shimmer, .story-preview img { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; }
.story-monitor::after {
  content: '';
  background: linear-gradient(transparent 60%, rgba(3,7,15,.72));
  pointer-events: none;
}
.story-number, [data-frame] {
  position: absolute;
  z-index: 1;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  background: rgba(8,14,25,.72);
  color: #f8fafc;
  border: 1px solid rgba(255,255,255,.18);
  border-radius: 999px;
  backdrop-filter: blur(12px);
}
.story-number { top: 9px; left: 9px; padding: 2px 8px; font-weight: 650; font-variant-numeric: tabular-nums; pointer-events: none; }
[data-frame] { bottom: 12px; left: 50%; transform: translateX(-50%); white-space: nowrap; padding: 6px 11px; }
[data-frame]:hover { background: #134e4a; }
.story-composer { display: grid; grid-template-rows: auto 1fr auto; gap: 10px; }
.story-meta { display: grid; grid-template-columns: minmax(0, 1fr) 110px 130px; gap: 8px; }
input, textarea {
  display: block;
  min-width: 0;
  width: 100%;
  border: 0;
  background: transparent;
  color: var(--cc-ink);
  padding: 0;
  font: inherit;
}
.story-meta > input { padding: 3px 6px; border-radius: 8px; font-size: 15px; font-weight: 650; }
.story-meta > input:is(:hover,:focus) { background: var(--cc-field); }
.story-param {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 11px;
  min-width: 0;
  border-radius: 999px;
  background: var(--cc-recess);
  color: var(--cc-muted);
  font-size: 11.5px;
  white-space: nowrap;
}
.story-param input { font-size: 12px; font-weight: 550; }
.story-prompts, .story-dialogue {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  border: 1px solid var(--cc-line);
  background: var(--cc-field);
  border-radius: 14px;
  transition: border-color .18s, box-shadow .18s;
}
.story-prompts:focus-within, .story-dialogue:focus-within {
  border-color: var(--lg-accent-border);
  box-shadow: 0 0 0 3px var(--lg-accent-soft);
}
.story-prompts label { display: flex; flex-direction: column; gap: 7px; padding: 11px 14px; }
.story-prompts label + label { border-left: 1px solid var(--cc-line); }
.story-prompts span {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--cc-muted);
  font-size: 11.5px;
  font-weight: 600;
}
textarea { line-height: 1.6; resize: vertical; min-height: 3.2em; }
.story-prompts textarea { flex: 1 0 auto; }
.story-dialogue {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 7px 10px 7px 13px;
  border-radius: 12px;
  color: var(--cc-muted);
}
.story-dialogue textarea { flex: 1; }
.story-dialogue button, .story-dialogue span { flex: none; }
.story-production { display: flex; flex-direction: column; align-items: start; gap: 10px; padding: 2px 0; }
.story-production strong { font-size: 12px; }
.story-production .story-param { width: 100%; }
.story-cast { gap: 5px; margin-top: 9px; color: var(--cc-muted); font-size: 12px; }
.story-actions { margin-top: auto; }
.story-actions button { padding-inline: 10px; }
@media (prefers-reduced-motion: no-preference) {
  .story-production .is-complete::before { animation: glow 3s ease-in-out infinite; }
}
@keyframes glow { 50% { box-shadow: 0 0 0 4px var(--lg-accent-soft); } }
@container sheet (max-width: 940px) {
  .story-shot { grid-template-columns: 148px minmax(0, 1fr); gap: 14px; }
  .story-production { grid-column: 1 / -1; flex-direction: row; flex-wrap: wrap; align-items: center; }
  .story-cast { margin: 0; }
  .story-production .story-param { width: 160px; }
  .story-actions { margin: 0 0 0 auto; }
}
@container sheet (max-width: 690px) {
  .story-shot { grid-template-columns: minmax(0, 1fr); padding: 12px; }
  .story-monitor { width: min(100%, 148px); justify-self: center; }
  .story-meta { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .story-meta > input { grid-column: 1 / -1; }
  .story-tools { gap: 5px; }
  .story-tools button { font-size: 11.5px; padding-inline: 8px; min-height: 36px; }
  .story-production .story-param { flex: 1 1 145px; }
  .story-actions { margin-left: 0; }
}
@container sheet (max-width: 490px) {
  header { padding-top: 16px; }
  .story-heading { gap: 8px; }
  .story-prompts { grid-template-columns: minmax(0, 1fr); }
  .story-prompts label + label { border-left: 0; border-top: 1px solid var(--cc-line); }
  .story-dialogue { flex-wrap: wrap; justify-content: flex-end; }
  .story-dialogue textarea { flex-basis: calc(100% - 32px); }
  .story-tools { width: 100%; }
  .story-tools button { flex: 1 0 auto; padding-inline: 5px; gap: 3px; }
}
</style>
