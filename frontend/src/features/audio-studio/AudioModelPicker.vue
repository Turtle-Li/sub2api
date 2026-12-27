<template>
  <div class="mp-picker-root as-model-picker-root">
    <button
      ref="triggerEl"
      type="button"
      class="mp-trigger as-model-trigger"
      :class="{ 'is-single': isSingleOption }"
      :data-model-theme="activeTheme"
      :aria-label="ariaLabel"
      :aria-haspopup="isSingleOption ? undefined : 'listbox'"
      :aria-expanded="isSingleOption ? undefined : isOpen"
      :disabled="disabled || options.length === 0"
      @click="toggle"
      @keydown.down.prevent="openMenu"
    >
      <span class="mp-trigger-mark" aria-hidden="true">
        <svg :viewBox="activeThemeMeta.viewBox" fill="currentColor" focusable="false">
          <path v-for="(d, idx) in activeThemeMeta.paths" :key="idx" :d="d" />
        </svg>
      </span>

      <span class="mp-trigger-copy as-model-trigger-copy">
        <span class="mp-trigger-title-row">
          <strong>{{ activeOption?.name || placeholder }}</strong>
          <span v-if="activeOption?.badge" class="mp-discount-pill">{{ activeOption.badge }}</span>
        </span>
        <small v-if="activeOption?.subtitle">{{ activeOption.subtitle }}</small>
      </span>

      <span v-if="activeOption?.priceMain" class="mp-trigger-price">
        <span class="mp-trigger-price-main">
          <strong>{{ activeOption.priceMain }}</strong>
          <span v-if="activeOption.priceUnit" class="mp-trigger-price-unit">{{ activeOption.priceUnit }}</span>
        </span>
      </span>

      <svg
        v-if="!isSingleOption"
        class="mp-trigger-chevron"
        width="14"
        height="14"
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        stroke-width="2.1"
        stroke-linecap="round"
        stroke-linejoin="round"
        aria-hidden="true"
      >
        <path d="m6 9 6 6 6-6" />
      </svg>
    </button>

    <Teleport to="body">
      <template v-if="isOpen">
        <div class="mp-backdrop" @click="close" />
        <div
          ref="menuEl"
          role="dialog"
          :aria-label="ariaLabel"
          class="mp-dropdown is-single-col as-model-dropdown"
          :class="{ 'is-open-up': menuPos.openUp }"
          :style="{
            top: `${menuPos.top}px`,
            left: `${menuPos.left}px`,
            width: `${menuPos.width}px`,
            maxHeight: `${menuPos.maxHeight}px`,
          }"
          @keydown="onKeydown"
        >
          <div v-if="options.length > 5" class="mp-search-bar">
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" aria-hidden="true">
              <circle cx="11" cy="11" r="7" />
              <path d="m20 20-3.5-3.5" />
            </svg>
            <input
              ref="searchInput"
              v-model="query"
              type="search"
              class="mp-search-input"
              aria-label="搜索模型"
              placeholder="搜索模型名称或特性…"
            />
          </div>

          <div v-else class="as-model-dropdown-head">
            <span>{{ ariaLabel }}</span>
            <span class="as-meta-hint">共 {{ options.length }} 款可用</span>
          </div>

          <div class="mp-menu-body">
            <div v-if="filteredOptions.length > 0" class="mp-cards" role="listbox" :aria-label="ariaLabel">
              <div
                v-for="(item, idx) in filteredOptions"
                :key="item.key"
                class="mp-card-row"
                role="presentation"
                :data-model-theme="themeOf(item)"
              >
                <div
                  role="option"
                  tabindex="0"
                  class="mp-card as-model-option"
                  :data-model-index="idx"
                  :data-model-theme="themeOf(item)"
                  :aria-selected="item.key === modelValue"
                  @click="pick(item)"
                  @keydown.enter.prevent="pick(item)"
                  @keydown.space.prevent="pick(item)"
                >
                  <span class="mp-radio" aria-hidden="true" />
                  <span class="mp-card-copy">
                    <span class="mp-card-title-row">
                      <span class="mp-card-mark" aria-hidden="true">
                        <svg :viewBox="themeMetaOf(item).viewBox" fill="currentColor" focusable="false">
                          <path v-for="(d, pIdx) in themeMetaOf(item).paths" :key="pIdx" :d="d" />
                        </svg>
                      </span>
                      <strong class="mp-card-name">{{ item.name }}</strong>
                      <span v-if="item.badge" class="mp-discount-pill">{{ item.badge }}</span>
                    </span>
                    <span v-if="item.subtitle" class="mp-card-sub" :title="item.subtitle">{{ item.subtitle }}</span>
                    <span v-if="visibleTagsOf(item).length" class="as-model-tags">
                      <span v-for="tag in visibleTagsOf(item)" :key="tag" class="as-model-tag">{{ tag }}</span>
                    </span>
                  </span>
                  <span v-if="item.priceMain" class="mp-card-right">
                    <span class="mp-card-price" data-price-state="ready">
                      <span class="mp-card-price-top">
                        <strong>{{ item.priceMain }}</strong>
                        <small v-if="item.priceUnit">{{ item.priceUnit }}</small>
                      </span>
                    </span>
                  </span>
                </div>
              </div>
            </div>

            <div v-else class="mp-empty" role="status">
              <strong>未找到匹配模型</strong>
              <p>尝试清空关键词查看全部可用模型。</p>
            </div>
          </div>
        </div>
      </template>
    </Teleport>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref } from 'vue'
import '@/styles/model-picker.css'
import {
  getModelThemeMeta,
  resolveAudioModelTheme,
  type ModelThemeKey,
} from '@/features/studio-ui/modelThemes'

export interface AudioModelOption {
  readonly key: string
  readonly id: string
  readonly name: string
  readonly provider?: string
  readonly badge?: string
  readonly subtitle?: string
  readonly tags?: readonly string[]
  readonly priceMain?: string
  readonly priceUnit?: string
  readonly recommended?: boolean
}

const props = withDefaults(
  defineProps<{
    modelValue: string
    options: readonly AudioModelOption[]
    ariaLabel?: string
    placeholder?: string
    disabled?: boolean
  }>(),
  {
    ariaLabel: '选择模型',
    placeholder: '请选择模型',
    disabled: false,
  },
)

const emit = defineEmits<{
  'update:modelValue': [value: string]
}>()

const triggerEl = ref<HTMLButtonElement | null>(null)
const menuEl = ref<HTMLElement | null>(null)
const searchInput = ref<HTMLInputElement | null>(null)
const isOpen = ref(false)
const query = ref('')
const menuPos = ref({ top: 72, left: 16, width: 380, maxHeight: 360, openUp: false })

const activeOption = computed<AudioModelOption | null>(() => {
  return props.options.find(item => item.key === props.modelValue) ?? props.options[0] ?? null
})
const isSingleOption = computed(() => props.options.length <= 1)

function themeOf(item: AudioModelOption | null | undefined): ModelThemeKey {
  if (!item) return 'neutral'
  return resolveAudioModelTheme(item.provider || '', item.id)
}

function themeMetaOf(item: AudioModelOption | null | undefined) {
  return getModelThemeMeta(themeOf(item))
}

function visibleTagsOf(item: AudioModelOption): string[] {
  if (!item.tags?.length) return []
  return item.tags.filter(t => t && t !== item.badge).slice(0, 3)
}

const activeTheme = computed(() => themeOf(activeOption.value))
const activeThemeMeta = computed(() => getModelThemeMeta(activeTheme.value))

const filteredOptions = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return props.options
  return props.options.filter(item => {
    const hay = [item.name, item.id, item.subtitle, item.badge, ...(item.tags ?? [])]
      .filter(Boolean)
      .join(' ')
      .toLowerCase()
    return hay.includes(q)
  })
})

function updatePosition() {
  const rect = triggerEl.value?.getBoundingClientRect()
  if (!rect) return
  const vw = window.innerWidth || 1280
  const vh = window.innerHeight || 800
  const pad = 12
  const width = Math.min(Math.max(rect.width, 340), Math.min(436, vw - pad * 2))
  const left = Math.max(pad, Math.min(rect.left, vw - width - pad))
  const spaceBelow = vh - rect.bottom - pad - 8
  const spaceAbove = rect.top - pad - 8
  const estimatedHeight = Math.min(380, 62 + props.options.length * 74)
  const openUp = spaceBelow < Math.min(240, estimatedHeight) && spaceAbove > spaceBelow
  const maxHeight = Math.max(180, Math.min(400, openUp ? spaceAbove : spaceBelow))
  const renderedHeight = Math.min(menuEl.value?.offsetHeight || estimatedHeight, maxHeight)
  const top = openUp
    ? Math.max(pad, rect.top - renderedHeight - 8)
    : Math.min(vh - pad - renderedHeight, rect.bottom + 8)
  menuPos.value = { top, left, width, maxHeight, openUp }
}

function onViewportChange() {
  if (!isOpen.value) return
  updatePosition()
}

function bindViewportListeners() {
  window.addEventListener('resize', onViewportChange, { passive: true })
  window.addEventListener('scroll', onViewportChange, true)
}

function unbindViewportListeners() {
  window.removeEventListener('resize', onViewportChange)
  window.removeEventListener('scroll', onViewportChange, true)
}

async function openMenu() {
  if (props.disabled || props.options.length <= 1) return
  isOpen.value = true
  query.value = ''
  updatePosition()
  bindViewportListeners()
  await nextTick()
  updatePosition()
  if (searchInput.value) {
    searchInput.value.focus()
  } else {
    const selected = menuEl.value?.querySelector<HTMLElement>('[role="option"][aria-selected="true"]')
    const first = menuEl.value?.querySelector<HTMLElement>('[role="option"]')
    ;(selected ?? first)?.focus()
  }
}

function close() {
  if (!isOpen.value) return
  isOpen.value = false
  unbindViewportListeners()
  triggerEl.value?.focus()
}

function toggle() {
  if (isOpen.value) close()
  else void openMenu()
}

function pick(item: AudioModelOption) {
  emit('update:modelValue', item.key)
  close()
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    event.preventDefault()
    close()
    return
  }
  if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return
  const nodes = Array.from(menuEl.value?.querySelectorAll<HTMLElement>('[role="option"]') ?? [])
  if (nodes.length === 0) return
  event.preventDefault()
  const idx = nodes.indexOf(document.activeElement as HTMLElement)
  const nextIdx =
    event.key === 'ArrowDown'
      ? (idx + 1 + nodes.length) % nodes.length
      : (idx - 1 + nodes.length) % nodes.length
  nodes[nextIdx]?.focus()
}

onBeforeUnmount(() => {
  unbindViewportListeners()
})
</script>
