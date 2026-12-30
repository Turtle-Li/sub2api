<template>
  <div class="vs-inline-wrap">
    <div
      :id="inputId"
      ref="editorEl"
      class="vs-inline-editor"
      :class="{ 'is-disabled': disabled, 'is-invalid': invalid }"
      :contenteditable="!disabled"
      role="textbox"
      aria-multiline="true"
      :aria-label="ariaLabel"
      :aria-invalid="invalid"
      :data-placeholder="placeholder"
      data-test="vs-inline-storyboard-editor"
      spellcheck="false"
      @input="onEditorInput"
      @click="onEditorClick"
      @keydown="onEditorKeydown"
      @paste="onEditorPaste"
      @compositionstart="isComposing = true"
      @compositionend="onCompositionEnd"
      @focus="emit('focus')"
      @blur="onEditorBlur"
    />

    <!-- Liquid Glass Inline Timecode Popover (Teleported to body so it is never clipped) -->
    <Teleport to="body">
      <div
        v-if="popover.open"
        ref="popoverEl"
        class="vs-tc-popover"
        :data-user-theme="themeMode"
        :class="{ dark: themeMode === 'dark' }"
        :style="popoverStyle"
        role="dialog"
        aria-label="调整时间轴"
        data-test="vs-tc-popover"
        @mousedown.stop
      >
        <div class="vs-tc-pop-head">
          <span class="vs-tc-pop-title">
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <circle cx="12" cy="12" r="9" />
              <path d="M12 7v5l3 2" />
            </svg>
            调整时间轴
          </span>
          <span v-if="popover.isRange" class="vs-tc-pop-dur">
            时长 {{ Math.max(1, Math.round((draftEnd - draftStart) * 10) / 10) }}s
          </span>
        </div>

        <template v-if="popover.isRange">
          <div class="vs-tc-range-row">
            <label class="vs-tc-num-field">
              <span>开始</span>
              <div class="vs-tc-stepper">
                <button type="button" aria-label="开始减1秒" @click="stepStart(-1)">−</button>
                <input
                  v-model.number="draftStart"
                  type="number"
                  min="0"
                  max="300"
                  step="1"
                  aria-label="开始秒数"
                  @change="normalizeRangeAndApply"
                />
                <button type="button" aria-label="开始加1秒" @click="stepStart(1)">+</button>
              </div>
            </label>
            <span class="vs-tc-dash" aria-hidden="true">→</span>
            <label class="vs-tc-num-field">
              <span>结束</span>
              <div class="vs-tc-stepper">
                <button type="button" aria-label="结束减1秒" @click="stepEnd(-1)">−</button>
                <input
                  v-model.number="draftEnd"
                  type="number"
                  min="1"
                  max="360"
                  step="1"
                  aria-label="结束秒数"
                  @change="normalizeRangeAndApply"
                />
                <button type="button" aria-label="结束加1秒" @click="stepEnd(1)">+</button>
              </div>
            </label>
          </div>

          <div class="vs-tc-presets" role="group" aria-label="快捷时长">
            <button
              v-for="dur in QUICK_DURATIONS"
              :key="dur"
              type="button"
              class="vs-tc-preset-chip"
              :class="{ 'is-active': Math.abs(draftEnd - draftStart - dur) < 0.01 }"
              @click="applyQuickDuration(dur)"
            >
              {{ dur }}s
            </button>
          </div>

          <label v-if="popover.hasFollowingRanges" class="vs-tc-cascade">
            <input v-model="cascadeFollowing" type="checkbox" />
            <span>联动顺延后续时间轴</span>
          </label>
        </template>

        <template v-else>
          <div class="vs-tc-label-row">
            <input
              v-model="draftLabel"
              type="text"
              class="vs-tc-label-input"
              aria-label="分镜标记"
              placeholder="如 第1镜 或 0到5秒"
              @keydown.enter.prevent="applyLabelAndClose"
            />
            <button type="button" class="vs-tc-preset-chip" @click="convertToSeconds">
              改为秒数
            </button>
          </div>
        </template>

        <div class="vs-tc-pop-foot">
          <button
            type="button"
            class="vs-tc-pop-remove"
            data-test="vs-tc-remove"
            @click="removeCurrentTimecode"
          >
            移除时间轴
          </button>
          <button
            type="button"
            class="vs-tc-pop-done"
            data-test="vs-tc-done"
            @click="commitAndClose"
          >
            完成
          </button>
        </div>
      </div>
    </Teleport>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import {
  formatStoryboardPrompt,
  tokenizeStoryboardSegments,
  updateInlineTimecode,
} from '@/features/gallery/promptFormat'

const QUICK_DURATIONS = [3, 5, 6, 8, 10] as const

const props = withDefaults(
  defineProps<{
    modelValue: string
    inputId?: string
    ariaLabel?: string
    placeholder?: string
    disabled?: boolean
    invalid?: boolean
  }>(),
  {
    inputId: 'vs-prompt-textarea',
    ariaLabel: '画面与运动',
    placeholder: '描述画面主体、镜头运动、光影节奏与氛围…',
    disabled: false,
    invalid: false,
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: string]
  focus: []
  blur: []
}>()

const editorEl = ref<HTMLElement | null>(null)
const popoverEl = ref<HTMLElement | null>(null)
const isComposing = ref(false)
const themeMode = ref<'dark' | 'light'>('dark')
const cascadeFollowing = ref(true)
const draftStart = ref(0)
const draftEnd = ref(5)
const draftLabel = ref('')

let lastEmittedValue = ''

const popover = reactive({
  open: false,
  tokenIndex: -1,
  isRange: true,
  hasFollowingRanges: false,
  top: 0,
  left: 0,
})

const popoverStyle = ref<Record<string, string>>({})

function detectTheme() {
  const el = editorEl.value
  if (el) {
    const host = el.closest('[data-user-theme]') as HTMLElement | null
    if (host?.dataset.userTheme === 'light' || host?.dataset.userTheme === 'dark') {
      themeMode.value = host.dataset.userTheme
      return
    }
  }
  if (typeof document !== 'undefined') {
    themeMode.value = document.documentElement.classList.contains('dark') ? 'dark' : 'light'
  }
}

function buildChipElement(seg: {
  readonly text: string
  readonly label?: string
  readonly tokenIndex?: number
  readonly range?: { readonly start: number; readonly end: number } | null
}): HTMLSpanElement {
  const span = document.createElement('span')
  span.className = 'vs-tc-link'
  if (popover.open && popover.tokenIndex === seg.tokenIndex) {
    span.classList.add('is-active')
  }
  span.setAttribute('contenteditable', 'false')
  span.setAttribute('role', 'button')
  span.setAttribute('tabindex', '0')
  span.dataset.tcRaw = seg.text
  span.dataset.tcIndex = String(seg.tokenIndex ?? 0)
  span.dataset.test = `vs-tc-chip-${seg.tokenIndex ?? 0}`
  span.title = '点击快速调整时间轴'

  const icon = document.createElementNS('http://www.w3.org/2000/svg', 'svg')
  icon.setAttribute('viewBox', '0 0 24 24')
  icon.setAttribute('width', '11')
  icon.setAttribute('height', '11')
  icon.setAttribute('fill', 'none')
  icon.setAttribute('stroke', 'currentColor')
  icon.setAttribute('stroke-width', '2.2')
  icon.setAttribute('stroke-linecap', 'round')
  icon.setAttribute('stroke-linejoin', 'round')
  icon.setAttribute('aria-hidden', 'true')
  icon.setAttribute('class', 'vs-tc-link-icon')
  const circle = document.createElementNS('http://www.w3.org/2000/svg', 'circle')
  circle.setAttribute('cx', '12')
  circle.setAttribute('cy', '12')
  circle.setAttribute('r', '9')
  const path = document.createElementNS('http://www.w3.org/2000/svg', 'path')
  path.setAttribute('d', 'M12 7v5l3 2')
  icon.appendChild(circle)
  icon.appendChild(path)

  const labelEl = document.createElement('span')
  labelEl.className = 'vs-tc-link-label'
  labelEl.textContent = seg.label || seg.text

  span.appendChild(icon)
  span.appendChild(labelEl)
  return span
}

function renderDomFromValue(value: string) {
  const el = editorEl.value
  if (!el) return
  const segments = tokenizeStoryboardSegments(value)
  const frag = document.createDocumentFragment()

  for (const seg of segments) {
    if (seg.kind === 'timecode') {
      frag.appendChild(buildChipElement(seg))
      // Zero-width space after atomic chip keeps caret navigation smooth across browsers
      frag.appendChild(document.createTextNode(' '))
    } else {
      const parts = seg.text.split('\n')
      for (let i = 0; i < parts.length; i += 1) {
        const piece = parts[i]
        if (piece) {
          frag.appendChild(document.createTextNode(piece))
        }
        if (i < parts.length - 1) {
          frag.appendChild(document.createElement('br'))
        }
      }
    }
  }

  el.innerHTML = ''
  el.appendChild(frag)
  lastEmittedValue = serializeDom(el)
}

function serializeNode(node: Node, out: string[]) {
  if (node.nodeType === Node.TEXT_NODE) {
    const raw = (node.textContent || '').replace(/\u200B/g, '')
    out.push(raw)
    return
  }
  if (node.nodeType !== Node.ELEMENT_NODE) return
  const el = node as HTMLElement
  if (el.classList.contains('vs-tc-link')) {
    out.push(el.dataset.tcRaw || el.textContent || '')
    return
  }
  if (el.tagName === 'BR') {
    out.push('\n')
    return
  }
  const isBlock = el.tagName === 'DIV' || el.tagName === 'P'
  if (isBlock && out.length > 0 && !out[out.length - 1].endsWith('\n')) {
    out.push('\n')
  }
  for (const child of Array.from(el.childNodes)) {
    serializeNode(child, out)
  }
}

function serializeDom(root: HTMLElement): string {
  const out: string[] = []
  for (const child of Array.from(root.childNodes)) {
    serializeNode(child, out)
  }
  // Remove single space right after a colon-terminated timecode token injected for visual breathing room
  return out
    .join('')
    .replace(/([：:]) (?=\S)/g, '$1')
    .replace(/\r\n?/g, '\n')
    .replace(/\n+$/, (m) => (m.length > 1 ? '\n' : ''))
}

function onEditorInput() {
  if (isComposing.value || !editorEl.value) return
  const nextVal = serializeDom(editorEl.value)
  lastEmittedValue = nextVal
  emit('update:modelValue', nextVal)
}

function onCompositionEnd() {
  isComposing.value = false
  onEditorInput()
}

function onEditorBlur() {
  if (!editorEl.value) {
    emit('blur')
    return
  }
  const currentVal = serializeDom(editorEl.value)
  const formatted = formatStoryboardPrompt(currentVal)
  if (formatted !== currentVal) {
    lastEmittedValue = formatted
    emit('update:modelValue', formatted)
    renderDomFromValue(formatted)
  }
  emit('blur')
}

function onEditorPaste(event: ClipboardEvent) {
  event.preventDefault()
  const pasted = event.clipboardData?.getData('text/plain') ?? ''
  if (!pasted || !editorEl.value) return
  const formatted = formatStoryboardPrompt(pasted)
  const sel = window.getSelection()
  if (sel && sel.rangeCount > 0) {
    const range = sel.getRangeAt(0)
    range.deleteContents()
    range.insertNode(document.createTextNode(formatted))
    range.collapse(false)
  } else {
    editorEl.value.appendChild(document.createTextNode(formatted))
  }
  const nextVal = formatStoryboardPrompt(serializeDom(editorEl.value))
  lastEmittedValue = nextVal
  emit('update:modelValue', nextVal)
  renderDomFromValue(nextVal)
}

function onEditorKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape' && popover.open) {
    event.preventDefault()
    closePopover()
    return
  }
  if (event.key === 'Enter' && !event.shiftKey) {
    // Allow normal newline inside prompt box
    return
  }
}

function positionPopoverForChip(chipEl: HTMLElement) {
  const rect = chipEl.getBoundingClientRect()
  const popW = 264
  const popH = 176
  const vw = window.innerWidth
  const vh = window.innerHeight
  const spaceBelow = vh - rect.bottom
  const top = spaceBelow >= popH + 14 ? rect.bottom + 8 : Math.max(12, rect.top - popH - 8)
  const left = Math.max(12, Math.min(vw - popW - 12, rect.left))
  popover.top = top
  popover.left = left
  popoverStyle.value = {
    top: `${Math.round(top)}px`,
    left: `${Math.round(left)}px`,
  }
}

function openPopoverForChip(chipEl: HTMLElement) {
  if (props.disabled) return
  const idx = Number(chipEl.dataset.tcIndex ?? -1)
  if (!Number.isInteger(idx) || idx < 0) return

  const segments = tokenizeStoryboardSegments(props.modelValue)
  const seg = segments.find((s) => s.kind === 'timecode' && s.tokenIndex === idx)
  if (!seg) return

  detectTheme()
  popover.tokenIndex = idx
  popover.isRange = Boolean(seg.range)
  popover.hasFollowingRanges = segments.some(
    (s) => s.kind === 'timecode' && (s.tokenIndex ?? -1) > idx && Boolean(s.range),
  )

  if (seg.range) {
    draftStart.value = seg.range.start
    draftEnd.value = seg.range.end
  } else {
    draftLabel.value = seg.label || ''
  }

  positionPopoverForChip(chipEl)
  popover.open = true
  refreshChipActiveClass()
}

function refreshChipActiveClass() {
  const el = editorEl.value
  if (!el) return
  for (const chip of Array.from(el.querySelectorAll<HTMLElement>('.vs-tc-link'))) {
    const idx = Number(chip.dataset.tcIndex ?? -1)
    chip.classList.toggle('is-active', popover.open && idx === popover.tokenIndex)
  }
}

function onEditorClick(event: MouseEvent) {
  const target = event.target as HTMLElement | null
  const chip = target?.closest('.vs-tc-link') as HTMLElement | null
  if (chip) {
    event.preventDefault()
    event.stopPropagation()
    if (popover.open && popover.tokenIndex === Number(chip.dataset.tcIndex)) {
      closePopover()
    } else {
      openPopoverForChip(chip)
    }
  }
}

function applyRangeUpdate() {
  if (popover.tokenIndex < 0) return
  const nextVal = updateInlineTimecode(props.modelValue, popover.tokenIndex, {
    mode: 'range',
    start: draftStart.value,
    end: draftEnd.value,
    cascade: cascadeFollowing.value,
  })
  if (nextVal !== props.modelValue) {
    lastEmittedValue = nextVal
    emit('update:modelValue', nextVal)
    renderDomFromValue(nextVal)
  }
}

function normalizeRangeAndApply() {
  const s = Number.isFinite(draftStart.value) ? Math.max(0, Math.round(draftStart.value * 10) / 10) : 0
  const e = Number.isFinite(draftEnd.value) ? Math.max(s + 1, Math.round(draftEnd.value * 10) / 10) : s + 5
  draftStart.value = s
  draftEnd.value = e
  applyRangeUpdate()
}

function stepStart(delta: number) {
  const dur = Math.max(1, draftEnd.value - draftStart.value)
  const nextStart = Math.max(0, Math.round((draftStart.value + delta) * 10) / 10)
  draftStart.value = nextStart
  if (draftEnd.value <= nextStart) {
    draftEnd.value = nextStart + dur
  }
  applyRangeUpdate()
}

function stepEnd(delta: number) {
  const nextEnd = Math.max(draftStart.value + 1, Math.round((draftEnd.value + delta) * 10) / 10)
  draftEnd.value = nextEnd
  applyRangeUpdate()
}

function applyQuickDuration(dur: number) {
  draftEnd.value = Math.round((draftStart.value + dur) * 10) / 10
  applyRangeUpdate()
}

function convertToSeconds() {
  draftStart.value = 0
  draftEnd.value = 5
  popover.isRange = true
  applyRangeUpdate()
}

function applyLabelAndClose() {
  if (popover.tokenIndex < 0) {
    closePopover()
    return
  }
  const clean = draftLabel.value.trim()
  if (clean) {
    const nextVal = updateInlineTimecode(props.modelValue, popover.tokenIndex, {
      mode: 'label',
      label: clean,
    })
    lastEmittedValue = nextVal
    emit('update:modelValue', nextVal)
    renderDomFromValue(nextVal)
  }
  closePopover()
}

function commitAndClose() {
  if (popover.isRange) {
    normalizeRangeAndApply()
    closePopover()
  } else {
    applyLabelAndClose()
  }
}

function removeCurrentTimecode() {
  if (popover.tokenIndex < 0) return
  const nextVal = updateInlineTimecode(props.modelValue, popover.tokenIndex, { mode: 'remove' })
  lastEmittedValue = nextVal
  emit('update:modelValue', nextVal)
  closePopover()
  renderDomFromValue(nextVal)
}

function closePopover() {
  popover.open = false
  popover.tokenIndex = -1
  refreshChipActiveClass()
}

function onDocumentPointerDown(event: MouseEvent) {
  if (!popover.open) return
  const target = event.target as HTMLElement | null
  if (popoverEl.value?.contains(target)) return
  if (target?.closest('.vs-tc-link')) return
  closePopover()
}

function onWindowKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape' && popover.open) {
    closePopover()
  }
}

function focus() {
  editorEl.value?.focus()
}

watch(
  () => props.modelValue,
  (next) => {
    if (isComposing.value) return
    if (next !== lastEmittedValue) {
      renderDomFromValue(next)
    }
  },
)

onMounted(() => {
  detectTheme()
  renderDomFromValue(props.modelValue)
  document.addEventListener('mousedown', onDocumentPointerDown)
  window.addEventListener('keydown', onWindowKeydown)
  window.addEventListener('scroll', closePopover, true)
})

onBeforeUnmount(() => {
  document.removeEventListener('mousedown', onDocumentPointerDown)
  window.removeEventListener('keydown', onWindowKeydown)
  window.removeEventListener('scroll', closePopover, true)
})

defineExpose({
  focus,
  el: editorEl,
})
</script>
