<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="cc-modal-backdrop cc-glass-backdrop"
      role="dialog"
      aria-modal="true"
      aria-labelledby="cc-create-board-title"
      @click.self="emit('close')"
    >
      <form
        ref="cardRef"
        class="cc-modal-card cc-create-card"
        @submit.prevent="submit"
        @keydown.esc.stop.prevent="emit('close')"
        @keydown.tab="trapTab"
      >
        <div class="cc-modal-head">
          <h3 id="cc-create-board-title">新建创作画布</h3>
          <button type="button" class="cc-btn is-sm" @click="emit('close')">关闭</button>
        </div>

        <label class="cc-kv" style="display: grid; gap: 4px">
          <b>画布名称</b>
          <input
            ref="inputRef"
            v-model="title"
            type="text"
            class="cc-note-input"
            maxlength="100"
            placeholder="例如：海边灯塔分镜草稿"
            :disabled="busy"
          />
        </label>

        <div class="cc-kv" style="display: grid; gap: 6px">
          <b>起手模板</b>
          <div class="cc-template-grid" role="radiogroup" aria-label="选择起手模板">
            <button
              v-for="tpl in TEMPLATES"
              :key="tpl.id"
              type="button"
              role="radio"
              class="cc-template-card"
              :class="{ 'is-active': selectedTemplate === tpl.id }"
              :aria-checked="selectedTemplate === tpl.id"
              :disabled="busy"
              @click="selectTemplate(tpl.id)"
            >
              <div class="cc-template-card-head">
                <strong>{{ tpl.name }}</strong>
                <span class="cc-pill" :class="tpl.pillClass">{{ tpl.badge }}</span>
              </div>
              <p>{{ tpl.desc }}</p>
            </button>
          </div>
        </div>

        <div class="cc-node-foot" style="justify-content: flex-end">
          <button type="button" class="cc-btn" :disabled="busy" @click="emit('close')">
            取消
          </button>
          <button type="submit" class="cc-btn is-primary" :disabled="busy">
            {{ busy ? '创建中…' : '创建并打开' }}
          </button>
        </div>
      </form>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'

export type CanvasTemplateId = 'blank' | 'three-angles' | 'three-shot-chain'

interface TemplateSpec {
  readonly id: CanvasTemplateId
  readonly name: string
  readonly badge: string
  readonly pillClass: string
  readonly desc: string
  readonly defaultTitle: string
}

const TEMPLATES: readonly TemplateSpec[] = [
  {
    id: 'blank',
    name: '空白画布',
    badge: '自由编排',
    pillClass: '',
    desc: '从空白开始，自由导入原图、视频或新建分镜草稿。',
    defaultTitle: '未命名画布',
  },
  {
    id: 'three-angles',
    name: '一图三运镜对比',
    badge: '3 方案',
    pillClass: 'is-draft',
    desc: '预置 1 个区域标注、3 个并行运镜草稿与使用便签，导入一张原图连线即可并排对照。',
    defaultTitle: '一图三运镜对比',
  },
  {
    id: 'three-shot-chain',
    name: '三镜分镜规划',
    badge: '3 镜草稿',
    pillClass: 'is-vid',
    desc: '预置「起镜 / 承镜 / 收镜」3 张分镜草稿与节奏便签；每镜出片后点右侧 + 号即可用成片尾帧续接下一镜并串片连播。',
    defaultTitle: '三镜分镜规划',
  },
]

const props = defineProps<{
  open: boolean
  busy: boolean
}>()

const emit = defineEmits<{
  close: []
  confirm: [title: string, templateId: CanvasTemplateId]
}>()

const title = ref('')
const selectedTemplate = ref<CanvasTemplateId>('blank')
const inputRef = ref<HTMLInputElement>()
const cardRef = ref<HTMLElement>()
let previousFocus: HTMLElement | null = null

function selectTemplate(id: CanvasTemplateId) {
  selectedTemplate.value = id
}

function trapTab(event: KeyboardEvent) {
  const root = cardRef.value
  if (!root) return
  const focusables = Array.from(
    root.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), [tabindex]:not([tabindex="-1"])'),
  )
  if (!focusables.length) return
  const first = focusables[0]!
  const last = focusables[focusables.length - 1]!
  if (event.shiftKey && document.activeElement === first) {
    event.preventDefault()
    last.focus()
  } else if (!event.shiftKey && document.activeElement === last) {
    event.preventDefault()
    first.focus()
  }
}

watch(
  () => props.open,
  async visible => {
    if (!visible) {
      if (previousFocus?.isConnected) {
        previousFocus.focus({ preventScroll: true })
      }
      previousFocus = null
      return
    }
    previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    title.value = ''
    selectedTemplate.value = 'blank'
    await nextTick()
    inputRef.value?.focus()
  },
)

function submit() {
  if (props.busy) return
  const tpl = TEMPLATES.find(item => item.id === selectedTemplate.value)
  const finalTitle = title.value.trim() || tpl?.defaultTitle || '未命名画布'
  emit('confirm', finalTitle, selectedTemplate.value)
}
</script>
