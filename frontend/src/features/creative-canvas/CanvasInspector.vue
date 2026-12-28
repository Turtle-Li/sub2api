<template>
  <aside v-if="node" class="cc-inspector" aria-live="polite" aria-label="节点属性面板">
    <div class="cc-inspector-head">
      <h3>{{ node.title || kindLabel }}</h3>
      <div class="cc-head-badges">
        <button type="button" class="cc-btn is-sm" title="将视口居中到当前节点" @click="emit('locateNode', node.id)">
          定位
        </button>
        <button type="button" class="cc-btn is-sm" aria-label="收起属性面板" @click="emit('close')">
          收起
        </button>
      </div>
    </div>

    <div class="cc-kv"><b>类型：</b>{{ kindLabel }}</div>

    <div v-if="upstreamChain.length" class="cc-upstream-box" role="navigation" aria-label="上游分镜溯源">
      <div class="cc-kv"><b>上游链路：</b></div>
      <div class="cc-upstream-trail">
        <template v-for="(anc, idx) in upstreamChain" :key="anc.id">
          <button
            type="button"
            class="cc-upstream-chip"
            :title="`定位到上游节点：${anc.title || anc.kind}`"
            @click="emit('locateNode', anc.id)"
          >
            {{ anc.title || fallbackTitle(anc.kind) }}
          </button>
          <span v-if="idx < upstreamChain.length" class="cc-upstream-sep" aria-hidden="true">→</span>
        </template>
        <span class="cc-upstream-current">当前节点</span>
      </div>
    </div>

    <label class="cc-kv" style="display: grid; gap: 4px">
      <b>标题</b>
      <input
        class="cc-note-input"
        type="text"
        maxlength="120"
        :value="node.title || ''"
        @input="emit('updateTitle', node.id, ($event.target as HTMLInputElement).value)"
        @blur="emit('commitEdit')"
      />
    </label>

    <template v-if="node.kind === 'image'">
      <div class="cc-kv">
        <b>原图序号：</b>第 {{ (node.image?.index ?? 0) + 1 }} 张
      </div>
      <div class="cc-kv">
        <b>可用状态：</b>{{ imageAvailable ? '可派生视频草稿' : asset?.available === false || !node.image ? '素材已失效（位置保留）' : '正在核验素材权限…' }}
      </div>
      <div class="cc-kv"><b>已派生草稿：</b>{{ branchCount }} 条分支</div>
      <div class="cc-node-foot">
        <button
          type="button"
          class="cc-btn is-primary is-sm"
          :disabled="!imageAvailable"
          @click="emit('createDraft', node.id)"
        >
          + 新建视频草稿
        </button>
        <button
          v-if="imageAvailable"
          type="button"
          class="cc-btn is-sm"
          @click="emit('previewImage', node.id)"
        >
          查看大图
        </button>
        <button
          v-if="branchCount > 0"
          type="button"
          class="cc-btn is-sm"
          @click="emit('compare', node.id)"
        >
          对比分支 ({{ branchCount }})
        </button>
      </div>
    </template>

    <template v-else-if="node.kind === 'video-draft'">
      <div class="cc-kv">
        <b>素材来源：</b>{{ provenanceDetail }}
      </div>
      <div v-if="inputUnavailable" class="cc-hint-box is-warn" role="alert">
        <b>来源不可用：</b>关联原图或固定成片已过期或失去访问权限，不会降级为无图付费提交。
      </div>
      <div v-if="hasUnsupportedMultiRole" class="cc-hint-box is-warn" role="alert">
        <b>暂不支持多输入直接提交：</b>
        {{
          isBound
            ? '当前视频工作台仅自动带入单一主来源，且该分镜已有提交记录不可直接断开输入连线。请先点击下方「复制节点」创建新草稿并重新连线，或直接在视频工作台手动上传素材。'
            : '当前视频工作台仅自动带入单一主来源。请先断开尾帧/参考图连线，或直接在视频工作台手动上传尾帧与参考素材。'
        }}
      </div>
      <div v-if="incomingMediaEdges.length" class="cc-incoming-edges-box">
        <div class="cc-kv"><b>输入连线（{{ incomingMediaEdges.length }}）</b></div>
        <div class="cc-incoming-edge-list">
          <div
            v-for="item in incomingMediaEdges"
            :key="`${item.edge.source}->${item.edge.target}`"
            class="cc-incoming-edge-row"
          >
            <button
              type="button"
              class="cc-upstream-chip"
              :title="`定位到来源：${item.sourceNode.title || fallbackTitle(item.sourceNode.kind)}`"
              @click="emit('locateNode', item.sourceNode.id)"
            >
              {{ item.sourceNode.title || fallbackTitle(item.sourceNode.kind) }}
            </button>
            <span class="cc-pill" :class="item.role === 'first_frame' ? 'is-img' : 'is-warn'">
              {{ roleDisplayLabel(item.role) }}
            </span>
            <button
              type="button"
              class="cc-btn is-sm is-danger"
              :disabled="isBound"
              :title="isBound ? '该分镜已有提交记录，不可断开输入连线' : '断开此输入连线'"
              @click="emit('removeEdge', item.edge.source, item.edge.target)"
            >
              断开
            </button>
          </div>
        </div>
      </div>

      <div class="cc-kv" style="display: grid; gap: 4px">
        <div class="cc-kv-label-row">
          <label :for="draftPromptId"><b>运镜与画面描述</b></label>
          <button
            type="button"
            class="cc-ai-inline-btn"
            :class="{ 'is-open': polishMenuOpen }"
            :disabled="directorBusy"
            :title="directorBusy ? 'AI 正在生成中，请先等待完成或停止' : '使用 AI 润色运镜与画面描述'"
            @click="polishMenuOpen = !polishMenuOpen"
          >
            ✦ AI 润色
          </button>
        </div>
        <div v-if="polishMenuOpen" class="cc-ai-inline-chips" role="group" aria-label="AI 快捷润色">
          <button
            v-for="act in QUICK_POLISH_ACTIONS"
            :key="act.id"
            type="button"
            class="cc-dir-quick-chip"
            :disabled="directorBusy"
            @click="triggerPolish(act.id)"
          >
            {{ act.label }}
          </button>
          <button
            type="button"
            class="cc-dir-quick-chip"
            :disabled="directorBusy"
            @click="triggerPolish('custom')"
          >
            自定义…
          </button>
        </div>
        <textarea
          :id="draftPromptId"
          class="cc-textarea"
          rows="4"
          maxlength="4000"
          placeholder="描述镜头推进、机位、节奏与氛围…"
          :value="node.prompt || ''"
          @input="emit('updatePrompt', node.id, ($event.target as HTMLTextAreaElement).value)"
          @blur="emit('commitEdit')"
        />
      </div>

      <div class="cc-kv cc-inspector-cast" data-testid="canvas-inspector-cast">
        <div class="cc-kv-label-row">
          <b>本镜角色（{{ (node.characters || []).length }} / 4）</b>
        </div>
        <div v-if="node.characters?.length" class="cc-inspector-cast-chips cc-production">
          <span
            v-for="ch in node.characters"
            :key="ch.character_id"
            class="cc-inspector-cast-chip"
            :title="ch.character_id"
          >
            <strong>{{ ch.handle ? `@${ch.handle}` : ch.name || ch.character_id }}</strong>
            <span v-if="ch.name && ch.handle">{{ ch.name }}</span>
            <button
              type="button"
              class="cc-inspector-cast-rm"
              :disabled="isBound"
              :title="isBound ? '该分镜已有提交记录，不可变更绑定角色' : '移除角色'"
              :aria-label="`移除角色 ${ch.name || ch.character_id}`"
              @click="removeNodeCharacter(ch.character_id)"
            >
              ×
            </button>
          </span>
        </div>
        <CharacterMentionPicker
          v-if="!isBound && (node.characters?.length || 0) < 4"
          mode="canvas"
          label="+ 绑定本镜 IP 角色"
          @select="attachNodeCharacter"
        />
      </div>

      <NodeVoiceoverSection
        v-if="boardId"
        :board-id="boardId"
        :node-id="node.id"
        :node-title="node.title"
        :narration="node.narration"
        :voiceover-audio-id="node.voiceover_audio_id"
        @update-narration="(id, text) => emit('updateNarration', id, text)"
        @set-voiceover-audio="(id, audioId) => emit('setVoiceoverAudio', id, audioId)"
        @commit-edit="emit('commitEdit')"
        @open-batch-voiceover="ids => emit('openBatchVoiceover', ids)"
      />

      <NodeDigitalHumanSection
        v-if="boardId"
        :board-id="boardId"
        :node="node"
        :resolved-input="resolvedInput"
        :source-node="sourceNode"
        :prepare-bind="prepareDigitalHumanBind"
        @submitted="job => emit('digitalHumanSubmitted', job)"
      />

      <div v-if="takes.length" style="display: grid; gap: 6px">
        <div class="cc-kv"><b>本分支提交记录（{{ takes.length }}）</b></div>
        <div class="cc-takes-strip">
          <button
            v-for="take in takes"
            :key="take.requestId"
            type="button"
            class="cc-take-chip"
            :class="{ 'is-active': take.isActive }"
            :disabled="!isUsableTake(take)"
            @click="emit('pinTake', node.id, take.requestId)"
          >
            v{{ take.takeNumber }} · {{ takeStatusLabel(take) }}
          </button>
        </div>
      </div>

      <div class="cc-kv"><b>下游续镜：</b>{{ branchCount }} 条子分镜</div>

      <div class="cc-node-foot">
        <button
          v-if="activeCompletedJob"
          type="button"
          class="cc-btn is-primary is-sm"
          @click="emit('previewJob', activeCompletedJob, $event.currentTarget as HTMLElement, node.id)"
        >
          查看当前成片
        </button>
        <button
          type="button"
          class="cc-btn is-sm"
          :class="{ 'is-primary': !activeCompletedJob }"
          :disabled="inputUnavailable"
          @click="emit('openInVideoStudio', node.id)"
        >
          前往视频工作台确认生成
        </button>
        <button
          type="button"
          class="cc-btn is-sm"
          :disabled="inputUnavailable && !activeCompletedJob"
          @click="emit('createDraft', node.id)"
        >
          {{ activeCompletedJob ? `+ 用 v${activeTakeNumber} 尾帧续镜` : '+ 沿用素材建下一镜' }}
        </button>
        <button
          v-if="compareParentId"
          type="button"
          class="cc-btn is-sm"
          @click="emit('compare', compareParentId)"
        >
          同源对比
        </button>
        <button
          v-if="branchCount > 1"
          type="button"
          class="cc-btn is-sm"
          @click="emit('compare', node.id)"
        >
          对比子续镜 ({{ branchCount }})
        </button>
      </div>
    </template>

    <template v-else-if="node.kind === 'video'">
      <div class="cc-kv">
        <b>状态：</b>{{ videoAvailable && asset?.job ? asset.job.status : asset?.available === false ? '素材已失效（位置保留）' : '正在核验素材权限…' }}
      </div>
      <div v-if="videoDuration" class="cc-kv"><b>实际时长：</b>{{ videoDuration }}</div>
      <div class="cc-kv"><b>已派生续镜：</b>{{ branchCount }} 条子分镜</div>
      <NodeVoiceoverSection
        v-if="boardId"
        :board-id="boardId"
        :node-id="node.id"
        :node-title="node.title"
        :narration="node.narration"
        :voiceover-audio-id="node.voiceover_audio_id"
        @update-narration="(id, text) => emit('updateNarration', id, text)"
        @set-voiceover-audio="(id, audioId) => emit('setVoiceoverAudio', id, audioId)"
        @commit-edit="emit('commitEdit')"
        @open-batch-voiceover="ids => emit('openBatchVoiceover', ids)"
      />
      <div v-if="videoAvailable && asset?.job" class="cc-node-foot">
        <button
          type="button"
          class="cc-btn is-primary is-sm"
          @click="emit('previewJob', asset.job, $event.currentTarget as HTMLElement, node.id)"
        >
          查看成片
        </button>
        <button
          v-if="asset.job.status === 'completed'"
          type="button"
          class="cc-btn is-sm"
          @click="emit('createDraft', node.id)"
        >
          + 用尾帧续接下一镜
        </button>
        <button
          v-if="branchCount > 0"
          type="button"
          class="cc-btn is-sm"
          @click="emit('compare', node.id)"
        >
          对比续镜 ({{ branchCount }})
        </button>
      </div>
    </template>

    <template v-else-if="node.kind === 'note'">
      <div class="cc-kv" style="display: grid; gap: 6px">
        <b>便签配色</b>
        <div class="cc-swatch-row" role="group" aria-label="便签配色">
          <button
            v-for="swatch in SWATCHES"
            :key="swatch"
            type="button"
            class="cc-swatch-dot is-lg"
            :class="[`is-${swatch}`, { 'is-active': node.color === swatch }]"
            :aria-label="`设为${SWATCH_LABELS[swatch]}色`"
            :title="SWATCH_LABELS[swatch]"
            @click="emit('updateStyle', node.id, { color: node.color === swatch ? '' : swatch }, true)"
          />
        </div>
      </div>

      <div class="cc-kv" style="display: grid; gap: 4px">
        <div class="cc-kv-label-row">
          <label :for="notePromptId"><b>便签内容</b></label>
          <button
            type="button"
            class="cc-ai-inline-btn"
            :class="{ 'is-open': polishMenuOpen }"
            :disabled="directorBusy"
            :title="directorBusy ? 'AI 正在生成中，请先等待完成或停止' : '使用 AI 润色便签设定'"
            @click="polishMenuOpen = !polishMenuOpen"
          >
            ✦ AI 润色
          </button>
        </div>
        <div v-if="polishMenuOpen" class="cc-ai-inline-chips" role="group" aria-label="AI 快捷润色">
          <button
            v-for="act in QUICK_POLISH_ACTIONS"
            :key="act.id"
            type="button"
            class="cc-dir-quick-chip"
            :disabled="directorBusy"
            @click="triggerPolish(act.id)"
          >
            {{ act.label }}
          </button>
          <button
            type="button"
            class="cc-dir-quick-chip"
            :disabled="directorBusy"
            @click="triggerPolish('custom')"
          >
            自定义…
          </button>
        </div>
        <textarea
          :id="notePromptId"
          class="cc-textarea"
          rows="4"
          maxlength="4000"
          :value="node.prompt || ''"
          @input="emit('updatePrompt', node.id, ($event.target as HTMLTextAreaElement).value)"
          @blur="emit('commitEdit')"
        />
      </div>
    </template>

    <template v-else-if="node.kind === 'group'">
      <div class="cc-kv" style="display: grid; gap: 6px">
        <b>区域配色</b>
        <div class="cc-swatch-row" role="group" aria-label="区域配色">
          <button
            v-for="swatch in SWATCHES"
            :key="swatch"
            type="button"
            class="cc-swatch-dot is-lg"
            :class="[`is-${swatch}`, { 'is-active': (node.color || 'teal') === swatch }]"
            :aria-label="`设为${SWATCH_LABELS[swatch]}色`"
            :title="SWATCH_LABELS[swatch]"
            @click="emit('updateStyle', node.id, { color: swatch }, true)"
          />
        </div>
      </div>
      <div class="cc-kv">
        <b>区域尺寸：</b>{{ Math.round(node.width ?? 520) }} × {{ Math.round(node.height ?? 360) }} px（可拖拽右下角调整）
      </div>
      <div class="cc-hint-box">
        区域标注仅作背景划分与视觉归类，拖动标题只会移动色块本身，不会自动带动内部卡片；如需整体移动请先框选多张卡片。
      </div>
    </template>

    <div v-if="node.kind === 'video-draft' || node.kind === 'video'" :key="node.id" class="cc-shot-fields cc-production">
      <h4><ProductionIcon name="film" />漫剧分镜设定</h4>
      <label v-for="field in shotInputs" :key="field.key">
        <b>{{ field.label }}</b>
        <input
          :aria-label="field.label" :placeholder="field.placeholder"
          :maxlength="SHOT_FIELD_LIMITS[field.key]" :value="node[field.key] || ''"
          @change="emit('updateShotFields', node.id, { [field.key]: ($event.target as HTMLInputElement).value })"
          @blur="emit('commitEdit')"
        />
      </label>
      <label class="cc-shot-prompt">
        <b>首帧定帧提示词</b>
        <textarea
          rows="3" aria-label="首帧定帧提示词" placeholder="描述静止画面的主体、构图和光线"
          :maxlength="SHOT_FIELD_LIMITS.keyframe_prompt" :value="node.keyframe_prompt || ''"
          @change="emit('updateShotFields', node.id, { keyframe_prompt: ($event.target as HTMLTextAreaElement).value })"
          @blur="emit('commitEdit')"
        />
      </label>
    </div>

    <div class="cc-node-foot" style="padding-top: 6px; border-top: 1px solid var(--cc-line)">
      <MediaToolsMenu v-if="imageAvailable || speechAvailable" :key="node.id" :image="imageAvailable" :speech="speechAvailable"
        @select="tool => node && emit('mediaTool', node.id, tool)" />
      <button
        type="button"
        class="cc-btn is-sm"
        title="在旁边复制一份此节点 (⌘D)"
        @click="emit('duplicateNode', node.id)"
      >
        复制节点
      </button>
      <button
        type="button"
        class="cc-btn is-danger is-sm"
        title="仅从画布移除引用，不会删除原作品或取消任务"
        @click="emit('removeNode', node.id)"
      >
        从画布移除
      </button>
    </div>

    <div class="cc-hint-box">
      <b>安全提示：</b>画布移动、连线、切换版本与保存均不产生费用；只有在「视频工作台」核对实时报价并手动确认后才会提交生成。
    </div>
  </aside>
</template>

<script setup lang="ts">
import ProductionIcon from './ProductionIcon.vue'
import { computed, ref, useId, watch } from 'vue'
import MediaToolsMenu from '@/features/media-tools/MediaToolsMenu.vue'
import type { MediaTool } from '@/api/mediaTools'
import type { VideoJob } from '@/features/video-studio/api'
import { formatVideoDuration, measuredDurationMs, type WorkspaceDurationStore } from '@/features/video-studio/mediaDuration'
import { QUICK_POLISH_ACTIONS, type PolishActionId } from './directorProtocol'
import { SHOT_FIELD_LIMITS, type IncomingMediaEdge } from './document'
import NodeDigitalHumanSection, { type PrepareDigitalHumanBindFn } from './NodeDigitalHumanSection.vue'
import NodeVoiceoverSection from './NodeVoiceoverSection.vue'
import CharacterMentionPicker from '@/features/character-cards/CharacterMentionPicker.vue'
import { mergeCharacterPrompt } from '@/features/character-cards/handoff'
import type { CharacterCardBundle } from '@/types/digitalAsset'
import { isUsableTake } from './upstreamAdapter'
import type {
  CanvasAssetStatus,
  CanvasCharacterRef,
  CanvasEdgeRole,
  CanvasNodeColor,
  CanvasNodeDoc,
  CanvasNodeKind,
  CanvasShotFields,
  CanvasResolvedInput,
  CanvasTake,
} from './types'

const shotInputs = [
  { key: 'shot_size', label: '景别', placeholder: '特写' },
  { key: 'camera_move', label: '运镜', placeholder: '缓推' },
  { key: 'speaker', label: '说话人', placeholder: '@角色名' },
] as const

const SWATCHES: readonly CanvasNodeColor[] = ['slate', 'teal', 'blue', 'violet', 'amber', 'rose']
const SWATCH_LABELS: Readonly<Record<CanvasNodeColor, string>> = {
  slate: '石板灰',
  teal: '青玉',
  blue: '海蓝',
  violet: '紫罗兰',
  amber: '琥珀',
  rose: '玫瑰',
}

const props = withDefaults(defineProps<{
  boardId?: string
  node: CanvasNodeDoc | null
  asset?: CanvasAssetStatus
  resolvedInput?: CanvasResolvedInput
  sourceNode: CanvasNodeDoc | null
  incomingMediaEdges?: readonly IncomingMediaEdge[]
  upstreamChain?: readonly CanvasNodeDoc[]
  provenanceDetail?: string
  compareParentId?: string | null
  branchCount: number
  takes: readonly CanvasTake[]
  durations: WorkspaceDurationStore
  directorBusy?: boolean
  prepareDigitalHumanBind?: PrepareDigitalHumanBindFn
}>(), {
  boardId: '',
  incomingMediaEdges: () => [],
  upstreamChain: () => [],
  provenanceDetail: '无（纯文字草稿）',
  compareParentId: null,
  directorBusy: false,
  prepareDigitalHumanBind: undefined,
})

const emit = defineEmits<{
  mediaTool: [nodeId: string, tool: MediaTool]
  close: []
  locateNode: [nodeId: string]
  updateTitle: [nodeId: string, title: string]
  updatePrompt: [nodeId: string, prompt: string]
  updateShotFields: [nodeId: string, fields: CanvasShotFields]
  updateCharacters: [nodeId: string, characters: CanvasCharacterRef[]]
  updateNarration: [nodeId: string, narration: string]
  setVoiceoverAudio: [nodeId: string, audioId: string | null]
  openBatchVoiceover: [shotIds: string[]]
  digitalHumanSubmitted: [job: VideoJob]
  updateStyle: [nodeId: string, patch: { color?: CanvasNodeColor | ''; width?: number; height?: number }, shouldCommit: boolean]
  commitEdit: []
  createDraft: [sourceNodeId: string]
  compare: [parentNodeId: string]
  openInVideoStudio: [draftNodeId: string]
  pinTake: [draftNodeId: string, requestId: string]
  previewJob: [job: VideoJob, trigger: HTMLElement, nodeId?: string]
  previewImage: [nodeId: string]
  duplicateNode: [nodeId: string]
  removeEdge: [sourceId: string, targetId: string]
  removeNode: [nodeId: string]
  aiPolish: [nodeId: string, action: PolishActionId]
}>()

const draftPromptId = useId()
const notePromptId = useId()
const polishMenuOpen = ref(false)
watch(() => props.node?.id, () => {
  polishMenuOpen.value = false
})

function triggerPolish(action: PolishActionId): void {
  if (!props.node || props.directorBusy) return
  polishMenuOpen.value = false
  emit('aiPolish', props.node.id, action)
}

function attachNodeCharacter(bundle: CharacterCardBundle): void {
  if (!props.node || isBound.value) return
  const existing = props.node.characters ? [...props.node.characters] : []
  if (existing.some(item => item.character_id === bundle.asset.id) || existing.length >= 4) return
  const nextRef: CanvasCharacterRef = {
    character_id: bundle.asset.id,
    ...(bundle.handle ? { handle: bundle.handle } : {}),
    ...(bundle.asset.name ? { name: bundle.asset.name } : {}),
    ...(bundle.voice?.accessible && bundle.voice?.voice_id ? { voice_id: bundle.voice.voice_id } : {}),
  }
  emit('updateCharacters', props.node.id, [...existing, nextRef])
  const mergedPrompt = mergeCharacterPrompt(props.node.prompt || '', bundle)
  if (mergedPrompt !== (props.node.prompt || '')) {
    emit('updatePrompt', props.node.id, mergedPrompt)
    emit('commitEdit')
  }
}

function removeNodeCharacter(characterId: string): void {
  if (!props.node || isBound.value) return
  const next = (props.node.characters || []).filter(item => item.character_id !== characterId)
  emit('updateCharacters', props.node.id, next)
}

const isBound = computed(() => props.takes.length > 0)
const hasUnsupportedMultiRole = computed(() =>
  props.incomingMediaEdges.some(item => item.role === 'last_frame' || item.role === 'reference'),
)

function roleDisplayLabel(role: CanvasEdgeRole): string {
  if (role === 'last_frame') return '尾帧'
  if (role === 'reference') return '参考图'
  return '主来源'
}

const kindLabel = computed(() => {
  const kind = props.node?.kind
  if (kind === 'image') return '图片原图'
  if (kind === 'video') return '视频作品'
  if (kind === 'video-draft') return '视频分镜草稿'
  if (kind === 'group') return '区域标注'
  return '灵感便签'
})

function fallbackTitle(kind: CanvasNodeKind): string {
  if (kind === 'image') return '图片原图'
  if (kind === 'video') return '视频作品'
  if (kind === 'video-draft') return '上游分镜'
  if (kind === 'group') return '区域标注'
  return '便签'
}

const imageAvailable = computed(() => props.asset?.available === true && Boolean(props.node?.image))
const videoAvailable = computed(() => props.asset?.available === true && Boolean(props.asset?.job))
const inputUnavailable = computed(() =>
  props.resolvedInput?.available === false ||
  (Boolean(props.sourceNode) && props.asset?.available === false),
)

const activeTake = computed(() => props.takes.find(item => item.isActive) ?? null)
const activeTakeNumber = computed(() => activeTake.value?.takeNumber ?? 1)
const activeCompletedJob = computed(() => {
  const cur = activeTake.value
  if (!cur || cur.unavailable || cur.job?.status !== 'completed') return null
  return cur.job
})

const speechAvailable = computed(() => Boolean(props.node?.voiceover_audio_id || activeCompletedJob.value ||
  (videoAvailable.value && props.asset?.job?.status === 'completed')))
const videoDuration = computed(() => {
  const job = props.asset?.job
  if (!videoAvailable.value || !job) return ''
  return formatVideoDuration(measuredDurationMs(job, props.durations.get(job.id)))
})

function takeStatusLabel(take: CanvasTake): string {
  if (take.unavailable) return '已失效'
  if (!take.job) return '尚无回执'
  const map: Record<VideoJob['status'], string> = {
    submitting: '提交中',
    queued: '排队中',
    running: '生成中',
    completed: '已成片',
    failed: '失败',
    uncertain: '待核实',
    expired: '已过期',
  }
  return map[take.job.status] || take.job.status
}
</script>

<style scoped>
.cc-shot-fields {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px 6px;
  padding: 12px;
  border-radius: 14px;
  background: var(--cc-field);
  box-shadow: var(--lg-specular-field);
}
.cc-shot-fields h4, .cc-shot-prompt { grid-column: 1 / -1; }
.cc-shot-fields h4 { display: flex; align-items: center; gap: 6px; font-size: 13px; font-weight: 650; }
.cc-shot-fields svg { color: var(--cc-accent); }
.cc-shot-fields label { display: grid; gap: 5px; min-width: 0; font-size: 11.5px; color: var(--cc-muted); }
.cc-shot-fields b { padding-left: 4px; font-weight: 550; }
.cc-shot-fields input, .cc-shot-fields textarea {
  width: 100%;
  min-width: 0;
  padding: 6px 8px;
  background: var(--cc-recess);
  border: 0;
  border-radius: 999px;
  color: var(--cc-ink);
  font-size: 12px;
  line-height: 1.6;
}
.cc-shot-fields textarea { resize: vertical; padding: 3px 4px; border-radius: 6px; background: transparent; }
.cc-shot-prompt { padding-top: 10px; border-top: 1px solid var(--cc-line); }
.cc-inspector-cast {
  display: grid;
  gap: 6px;
}
.cc-inspector-cast-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}
.cc-inspector-cast-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 8px;
  border-radius: 999px;
  border: 1px solid rgba(139, 92, 246, 0.34);
  background: rgba(139, 92, 246, 0.12);
  font-size: 0.72rem;
}
.cc-inspector-cast-chip strong {
  color: var(--cc-violet);
  font-weight: 700;
}
.cc-inspector-cast-rm {
  border: 0;
  background: transparent;
  color: inherit;
  opacity: 0.7;
  cursor: pointer;
  padding: 0 2px;
  font-size: 0.85rem;
  line-height: 1;
}
.cc-inspector-cast-rm:hover:not(:disabled) {
  opacity: 1;
}
.cc-inspector-cast-rm:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}
</style>
