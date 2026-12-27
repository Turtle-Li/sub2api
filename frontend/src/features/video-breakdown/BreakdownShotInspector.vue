<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { BreakdownShot, ClonePlan } from '@/api/videoBreakdown'
import { useClipboard } from '@/composables/useClipboard'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{
  shot: BreakdownShot | ClonePlan['shots'][number]
  sheet?: string
  shotIndex: number
  totalShots: number
}>()
const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const frameSlot = ref<0 | 1 | 2>(1)
const copiedKey = ref('')

watch(() => props.shot.shot_id, () => {
  frameSlot.value = 1
})

const prompts = computed(() => {
  const shot = props.shot
  return 'clone_blueprint' in shot
    ? { firstFrame: shot.clone_blueprint.first_frame_prompt, video: shot.clone_blueprint.video_prompt }
    : { firstFrame: shot.rewritten_first_frame_prompt, video: shot.rewritten_video_prompt }
})

const frameStyle = computed(() => {
  if (!props.sheet || !props.totalShots) return undefined
  const n = props.totalShots
  const row = Math.min(Math.max(props.shotIndex, 0), n - 1)
  const posY = n <= 1 ? 0 : (row / (n - 1)) * 100
  const posX = frameSlot.value * 50
  return {
    backgroundImage: `url(${props.sheet})`,
    backgroundSize: `300% ${n * 100}%`,
    backgroundPosition: `${posX}% ${posY}%`,
  }
})

const durationSec = computed(() => {
  const ms = props.shot.duration_ms > 0 ? props.shot.duration_ms : Math.max(0, props.shot.end_ms - props.shot.start_ms)
  return `${(ms / 1000).toFixed(1)}s`
})

const cameraTags = computed(() => {
  if (!('clone_blueprint' in props.shot)) return []
  const raw = [
    props.shot.source_type,
    props.shot.shot_size,
    props.shot.camera_angle,
    props.shot.transition_in,
    props.shot.transition_out && props.shot.transition_out !== 'none' ? props.shot.transition_out : '',
  ].filter(Boolean) as string[]
  return [...new Set(raw)]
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
  <aside class="vb-panel vb-inspector" aria-live="polite">
    <header class="vb-ins-head">
      <div class="vb-ins-title">
        <span class="vb-shot-badge">{{ t('videoBreakdown.shot', { id: shot.shot_id }) }}</span>
        <span class="vb-time">{{ time(shot.start_ms) }} – {{ time(shot.end_ms) }}</span>
      </div>
      <span class="vb-dur-pill">{{ durationSec }}</span>
    </header>

    <div v-if="frameStyle" class="vb-ins-monitor">
      <div class="vb-ins-frame" :style="frameStyle" role="img" :aria-label="t('videoBreakdown.shot', { id: shot.shot_id })" />
      <div class="vb-frame-switcher" role="group">
        <button type="button" :aria-pressed="frameSlot === 0" @click="frameSlot = 0">START</button>
        <button type="button" :aria-pressed="frameSlot === 1" @click="frameSlot = 1">MID</button>
        <button type="button" :aria-pressed="frameSlot === 2" @click="frameSlot = 2">END</button>
      </div>
    </div>

    <template v-if="'clone_blueprint' in shot">
      <div v-if="cameraTags.length" class="vb-tag-row">
        <span v-for="(tag, index) in cameraTags" :key="index" class="vb-tag">{{ tag }}</span>
      </div>

      <p v-if="shot.camera_movement" class="vb-shot-camera">
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <rect x="2.5" y="6.5" width="13.5" height="11" rx="2" />
          <path d="m16 10.5 5.5-3v9l-5.5-3" />
        </svg>
        <span>{{ shot.camera_movement }}</span>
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
            @click="copyPrompt(kind, prompt)"
          >
            <Icon :name="copiedKey === kind ? 'check' : 'copy'" size="xs" />
            {{ t('videoBreakdown.copy') }}
          </button>
        </div>
        <p>{{ prompt }}</p>
      </div>
    </div>
  </aside>
</template>
