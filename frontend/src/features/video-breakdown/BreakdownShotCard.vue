<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { BreakdownShot, ClonePlan } from '@/api/videoBreakdown'
import { useClipboard } from '@/composables/useClipboard'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{
  shot: BreakdownShot | ClonePlan['shots'][number]
  sheet?: string
  shotIndex?: number
  totalShots?: number
  active?: boolean
}>()
const emit = defineEmits<{ select: [] }>()
const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const copiedKey = ref('')

const prompts = computed(() => {
  const shot = props.shot
  return 'clone_blueprint' in shot
    ? { firstFrame: shot.clone_blueprint.first_frame_prompt, video: shot.clone_blueprint.video_prompt }
    : { firstFrame: shot.rewritten_first_frame_prompt, video: shot.rewritten_video_prompt }
})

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

const cameraTags = computed(() => {
  if (!('clone_blueprint' in props.shot)) return []
  const raw = [
    props.shot.source_type,
    props.shot.shot_size,
    props.shot.camera_angle,
    props.shot.transition_in,
  ].filter(Boolean) as string[]
  return [...new Set(raw)]
})

const cameraMovement = computed(() => {
  if (!('clone_blueprint' in props.shot)) return ''
  return props.shot.camera_movement?.trim() || ''
})

const durationSec = computed(() => {
  const ms = props.shot.duration_ms > 0 ? props.shot.duration_ms : Math.max(0, props.shot.end_ms - props.shot.start_ms)
  return `${(ms / 1000).toFixed(1)}s`
})

const transitionOut = computed(() => {
  if (!('clone_blueprint' in props.shot)) return ''
  const raw = props.shot.transition_out?.trim()
  return raw && raw !== 'none' ? raw : ''
})

function time(ms: number) {
  const minutes = String(Math.floor(ms / 60000)).padStart(2, '0')
  return `${minutes}:${((ms % 60000) / 1000).toFixed(3).padStart(6, '0')}`
}

async function copyPrompt(kind: string, text: string) {
  if (!text) return
  await copyToClipboard(text)
  copiedKey.value = kind
  setTimeout(() => {
    if (copiedKey.value === kind) copiedKey.value = ''
  }, 1400)
}
</script>

<template>
  <article
    :id="`vb-shot-${String(shot.shot_id)}`"
    class="vb-shot"
    :class="{ 'is-active': active, 'has-strip': !!stripStyle }"
    @click="emit('select')"
  >
    <header class="vb-shot-slate">
      <div class="vb-shot-slate-left">
        <span class="vb-shot-badge">{{ t('videoBreakdown.shot', { id: shot.shot_id }) }}</span>
        <span class="vb-time">{{ time(shot.start_ms) }} – {{ time(shot.end_ms) }}</span>
      </div>
      <div class="vb-shot-slate-right">
        <span v-if="transitionOut" class="vb-trans-pill" :title="transitionOut">{{ transitionOut }}</span>
        <span class="vb-dur-pill">{{ durationSec }}</span>
      </div>
    </header>

    <div v-if="stripStyle" class="vb-shot-strip-wrap">
      <div class="vb-shot-strip" :style="stripStyle" role="img" :aria-label="t('videoBreakdown.shot', { id: shot.shot_id })" />
      <div class="vb-strip-dividers" aria-hidden="true">
        <span />
        <span />
      </div>
    </div>

    <div class="vb-shot-body">
      <template v-if="'clone_blueprint' in shot">
        <div v-if="cameraTags.length" class="vb-tag-row">
          <span v-for="(tag, index) in cameraTags" :key="index" class="vb-tag">{{ tag }}</span>
        </div>

        <p v-if="cameraMovement" class="vb-shot-camera">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <rect x="2.5" y="6.5" width="13.5" height="11" rx="2" />
            <path d="m16 10.5 5.5-3v9l-5.5-3" />
          </svg>
          <span>{{ cameraMovement }}</span>
        </p>

        <p class="vb-shot-action">{{ shot.subject_action }}</p>

        <div class="vb-shot-specs">
          <div v-if="shot.on_screen_text" class="vb-spec-item">
            <span class="vb-micro-label">{{ t('videoBreakdown.ocr') }}</span>
            <p class="vb-spec-val is-ocr">{{ shot.on_screen_text }}</p>
          </div>
          <div v-if="shot.narration" class="vb-spec-item">
            <span class="vb-micro-label">{{ t('videoBreakdown.narration') }}</span>
            <p class="vb-spec-val">{{ shot.narration }}</p>
          </div>
          <div v-if="shot.lighting_color" class="vb-spec-item">
            <span class="vb-micro-label">{{ t('videoBreakdown.lighting') }}</span>
            <p class="vb-spec-val">{{ shot.lighting_color }}</p>
          </div>
          <div v-if="shot.sfx_cue" class="vb-spec-item">
            <span class="vb-micro-label">{{ t('videoBreakdown.sfx') }}</span>
            <p class="vb-spec-val">{{ shot.sfx_cue }}</p>
          </div>
        </div>

        <div v-if="shot.clone_blueprint.replaceable_slots?.length" class="vb-slots-row">
          <span class="vb-micro-label">{{ t('videoBreakdown.slots') }}</span>
          <div class="vb-slot-chips">
            <span v-for="(slot, idx) in shot.clone_blueprint.replaceable_slots" :key="idx" class="vb-slot-chip">@{{ slot }}</span>
          </div>
        </div>
      </template>

      <template v-else>
        <div class="vb-clone-model-bar">
          <div class="vb-clone-model-main">
            <span class="vb-micro-label">Video Studio</span>
            <strong>{{ shot.recommended_model }} · {{ shot.recommended_lane }}</strong>
          </div>
          <span class="vb-chip vb-chip-accent">{{ shot.reference_strategy }}</span>
        </div>
        <div v-if="shot.rewritten_narration" class="vb-spec-item">
          <span class="vb-micro-label">{{ t('videoBreakdown.narration') }}</span>
          <p class="vb-spec-val">{{ shot.rewritten_narration }}</p>
        </div>
      </template>

      <div class="vb-prompts-group">
        <div v-for="(prompt, kind) in prompts" :key="kind" class="vb-prompt">
          <div class="vb-prompt-head">
            <strong>{{ t(`videoBreakdown.${kind}`) }}</strong>
            <button
              type="button"
              class="vb-copy-btn"
              :class="{ 'is-copied': copiedKey === kind }"
              :disabled="!prompt"
              @click.stop="copyPrompt(kind, prompt)"
            >
              <Icon :name="copiedKey === kind ? 'check' : 'copy'" size="xs" />
              {{ t('videoBreakdown.copy') }}
            </button>
          </div>
          <p>{{ prompt }}</p>
        </div>
      </div>
    </div>
  </article>
</template>
