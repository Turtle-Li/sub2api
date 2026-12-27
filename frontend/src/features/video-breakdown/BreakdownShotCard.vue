<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { BreakdownShot, ClonePlan } from '@/api/videoBreakdown'

const props = defineProps<{
  shot: BreakdownShot | ClonePlan['shots'][number]
  sheet?: string
  shotIndex?: number
  totalShots?: number
  active?: boolean
}>()
const emit = defineEmits<{ select: [] }>()
const { t } = useI18n()

const stripStyle = computed(() => {
  if (!props.sheet || !props.totalShots || props.shotIndex === undefined || props.shotIndex < 0) return undefined
  const n = props.totalShots
  const row = Math.min(props.shotIndex, n - 1)
  const pos = n <= 1 ? 0 : (row / (n - 1)) * 100
  return {
    backgroundImage: `url(${props.sheet})`,
    backgroundSize: `100% ${n * 100}%`,
    backgroundPosition: `0% ${pos}%`,
  }
})

const durationSec = computed(() => {
  const ms = props.shot.duration_ms > 0 ? props.shot.duration_ms : Math.max(0, props.shot.end_ms - props.shot.start_ms)
  return `${(ms / 1000).toFixed(1)}s`
})

const shortSize = computed(() => {
  if (!('clone_blueprint' in props.shot)) return ''
  return props.shot.shot_size?.trim() || ''
})

const transitionOut = computed(() => {
  if (!('clone_blueprint' in props.shot)) return ''
  const raw = props.shot.transition_out?.trim()
  if (!raw || raw === 'none') return ''
  if (/dissolve|fade|叠化/i.test(raw)) return '叠化'
  if (/hard_cut|硬切/i.test(raw)) return '硬切'
  return raw
})

function time(ms: number) {
  const minutes = String(Math.floor(ms / 60000)).padStart(2, '0')
  return `${minutes}:${((ms % 60000) / 1000).toFixed(3).padStart(6, '0')}`
}
</script>

<template>
  <article
    :id="`vb-shot-${String(shot.shot_id)}`"
    class="vb-shot"
    :class="{ 'is-active': active }"
    tabindex="0"
    @click="emit('select')"
    @keydown.enter.prevent="emit('select')"
  >
    <header class="vb-shot-slate">
      <div class="vb-shot-slate-left">
        <span class="vb-shot-badge">{{ t('videoBreakdown.shot', { id: shot.shot_id }) }}</span>
        <span class="vb-time">{{ time(shot.start_ms) }} – {{ time(shot.end_ms) }}</span>
      </div>
      <div class="vb-shot-slate-right">
        <span v-if="shortSize" class="vb-tag">{{ shortSize }}</span>
        <span v-else-if="!('clone_blueprint' in shot)" class="vb-chip vb-chip-accent">{{ shot.recommended_model }}</span>
        <span v-if="transitionOut" class="vb-trans-pill">{{ transitionOut }}</span>
        <span class="vb-dur-pill">{{ durationSec }}</span>
      </div>
    </header>

    <div v-if="stripStyle" class="vb-shot-strip-wrap">
      <div class="vb-shot-strip" :style="stripStyle" role="img" :aria-label="t('videoBreakdown.shot', { id: shot.shot_id })" />
      <div class="vb-strip-dividers" aria-hidden="true"><span /><span /></div>
    </div>

    <div class="vb-shot-compact-body">
      <template v-if="'clone_blueprint' in shot">
        <p class="vb-shot-summary">{{ shot.subject_action }}</p>
        <div v-if="shot.on_screen_text || shot.narration" class="vb-shot-footnote">
          <span v-if="shot.on_screen_text" class="vb-footnote-ocr">{{ shot.on_screen_text }}</span>
          <span v-if="shot.narration" class="vb-footnote-narr">{{ shot.narration }}</span>
        </div>
      </template>
      <template v-else>
        <p class="vb-shot-summary">{{ shot.rewritten_narration || shot.rewritten_video_prompt }}</p>
        <div class="vb-shot-footnote">
          <span class="vb-footnote-ocr">{{ shot.recommended_model }} · {{ shot.recommended_lane }}</span>
          <span class="vb-footnote-narr">{{ shot.reference_strategy }}</span>
        </div>
      </template>
    </div>
  </article>
</template>
