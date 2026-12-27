<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { imageTools, type ImageTool, type MediaTool } from '@/api/mediaTools'
import { useQuota } from './media'
import '@/styles/liquid-glass.css'

const props = defineProps<{ image: boolean; speech?: boolean; studio?: boolean }>()
const emit = defineEmits<{ select: [tool: MediaTool] }>()
const { t } = useI18n()
const { quota, status, loading, refresh, stop } = useQuota()
const hints: Record<ImageTool, string> = { 'remove-bg': 'removeHint', inpaint: 'eraseHint', 'face-restore': 'faceHint', upscale: 'upscaleHint' }
const visibleImageTools = computed<readonly ImageTool[]>(() =>
  imageTools.filter(tool => tool !== 'upscale' || Boolean(quota.value?.upscale?.enabled)),
)
const trigger = ref<HTMLButtonElement>()
const panel = ref<HTMLElement>()
const target = ref<HTMLElement>()
const open = ref(false)
const position = ref({ left: '0px', top: '0px' })

function place() {
  if (!trigger.value || !panel.value) return
  const rect = trigger.value.getBoundingClientRect()
  const { offsetHeight: h, offsetWidth: w } = panel.value
  const above = props.studio || rect.bottom + h + 10 > window.innerHeight
  position.value = {
    left: `${Math.max(8, Math.min(rect.right - w, window.innerWidth - w - 8))}px`,
    top: `${Math.max(8, above ? rect.top - h - 6 : rect.bottom + 6)}px`,
  }
}
function toggle() {
  target.value = trigger.value?.closest('dialog') ?? document.body
  open.value = !open.value
}
function outside(event: Event) {
  if (!panel.value?.contains(event.target as Node) && !trigger.value?.contains(event.target as Node)) open.value = false
}
function keydown(event: KeyboardEvent) {
  if (!open.value || event.key !== 'Escape') return
  event.preventDefault()
  event.stopPropagation()
  open.value = false
  trigger.value?.focus()
}
function select(tool: MediaTool) {
  open.value = false
  trigger.value?.focus()
  emit('select', tool)
}
watch(open, (visible, _, cleanup) => {
  if (!visible) return
  void refresh().then(() => nextTick(place))
  void nextTick(() => { place(); panel.value?.querySelector('button')?.focus({ preventScroll: true }) })
  document.addEventListener('pointerdown', outside, true)
  document.addEventListener('focusin', outside, true)
  document.addEventListener('keydown', keydown, true)
  window.addEventListener('resize', place)
  window.addEventListener('scroll', place, true)
  cleanup(() => {
    stop()
    document.removeEventListener('pointerdown', outside, true)
    document.removeEventListener('focusin', outside, true)
    document.removeEventListener('keydown', keydown, true)
    window.removeEventListener('resize', place)
    window.removeEventListener('scroll', place, true)
  })
})
</script>

<template>
  <button ref="trigger" type="button" :class="studio ? 'studio-detail-action-soft' : 'cc-btn is-sm'"
    :aria-expanded="open" data-media-tools @click="toggle">
    {{ t('mediaTools.menu') }}<Icon name="chevronDown" size="xs" aria-hidden="true" />
  </button>
  <Teleport v-if="open && target" :to="target">
    <div ref="panel" class="media-tools-menu" :style="position" role="group" :aria-label="t('mediaTools.menu')">
      <template v-if="image">
        <button v-for="tool in visibleImageTools" :key="tool" type="button" @click="select(tool)">
          {{ t(`mediaTools.${tool}`) }}<small v-if="!studio">{{ t(`mediaTools.${hints[tool]}`) }}</small>
        </button>
      </template>
      <button v-if="speech" type="button" @click="select('transcribe')">{{ t('mediaTools.extract') }}</button>
      <footer>
        <span v-if="loading || status">{{ t(`mediaTools.${loading ? 'loading' : status}`) }}</span>
        <template v-else-if="quota">
          <span v-if="image && quota.enabled">{{ t('mediaTools.imageLeft', { count: `${quota.image.remaining}/${quota.image.limit}` }) }}</span>
          <span v-if="image && quota.upscale?.enabled">{{ t('mediaTools.upscaleLeft', { count: `${quota.upscale.remaining}/${quota.upscale.limit}` }) }}</span>
          <span v-if="speech && quota.enabled">{{ t('mediaTools.speechLeft', { count: `${quota.stt.remaining}/${quota.stt.limit}` }) }}</span>
        </template>
      </footer>
    </div>
  </Teleport>
</template>

<style scoped>
.media-tools-menu { position: fixed; z-index: 1100; width: min(260px, 94vw); max-height: 85dvh; overflow: auto; padding: 6px; border: 1px solid var(--lg-border-strong); border-radius: 14px; box-shadow: var(--lg-shadow-pop); background: var(--lg-surface-elevated); color: var(--lg-ink); backdrop-filter: blur(16px); }
.media-tools-menu button { display: flex; align-items: center; justify-content: space-between; gap: 8px; font: inherit; font-size: 14px; width: 100%; padding: 10px; border-radius: 8px; text-align: start; }
.media-tools-menu button:is(:hover,:focus-visible) { background: var(--lg-accent-soft); color: var(--lg-accent-strong); }
.media-tools-menu small, .media-tools-menu footer { font-size: 12px; color: var(--lg-muted); }
.media-tools-menu footer { display: grid; padding: 8px 10px 4px; border-top: 1px solid var(--lg-border); }
</style>
