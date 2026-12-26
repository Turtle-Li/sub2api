<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { BreakdownShot, ClonePlan } from '@/api/videoBreakdown'
import { useClipboard } from '@/composables/useClipboard'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{ shot: BreakdownShot | ClonePlan['shots'][number] }>()
const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const prompts = computed(() => {
  const shot = props.shot
  return 'clone_blueprint' in shot
    ? { firstFrame: shot.clone_blueprint.first_frame_prompt, video: shot.clone_blueprint.video_prompt }
    : { firstFrame: shot.rewritten_first_frame_prompt, video: shot.rewritten_video_prompt }
})
function time(ms: number) {
  const minutes = String(Math.floor(ms / 60000)).padStart(2, '0')
  return `${minutes}:${((ms % 60000) / 1000).toFixed(3).padStart(6, '0')}`
}
</script>

<template>
  <article class="vb-panel vb-shot">
    <header class="vb-row">
      <h3>{{ t('videoBreakdown.shot', { id: shot.shot_id }) }}</h3>
      <span class="vb-time">{{ time(shot.start_ms) }} – {{ time(shot.end_ms) }}</span>
      <small>{{ shot.duration_ms }} ms</small>
    </header>
    <template v-if="'clone_blueprint' in shot">
      <div class="vb-row">
        <span v-for="(tag, index) in [shot.source_type, shot.shot_size, shot.camera_angle, shot.camera_movement, shot.transition_in, shot.transition_out].filter(Boolean)" :key="index" class="vb-tag">{{ tag }}</span>
      </div>
      <p>{{ shot.subject_action }}</p>
      <dl>
        <dt>{{ t('videoBreakdown.lighting') }}</dt><dd>{{ shot.lighting_color || '—' }}</dd>
        <dt>{{ t('videoBreakdown.ocr') }}</dt><dd>{{ shot.on_screen_text || '—' }}</dd>
        <dt>{{ t('videoBreakdown.narration') }}</dt><dd>{{ shot.narration || '—' }}</dd>
        <template v-if="shot.sfx_cue"><dt>{{ t('videoBreakdown.sfx') }}</dt><dd>{{ shot.sfx_cue }}</dd></template>
        <template v-if="shot.clone_blueprint.replaceable_slots?.length">
          <dt>{{ t('videoBreakdown.slots') }}</dt><dd>{{ shot.clone_blueprint.replaceable_slots.join(' / ') }}</dd>
        </template>
      </dl>
    </template>
    <dl v-else>
      <dt>Video Studio</dt><dd>{{ shot.recommended_model }} · {{ shot.recommended_lane }}</dd>
      <dt>{{ t('videoBreakdown.strategy') }}</dt><dd>{{ shot.reference_strategy }}</dd>
      <dt>{{ t('videoBreakdown.narration') }}</dt><dd>{{ shot.rewritten_narration || '—' }}</dd>
    </dl>
    <div v-for="(prompt, kind) in prompts" :key="kind" class="vb-prompt">
      <div class="vb-row vb-between">
        <strong>{{ t(`videoBreakdown.${kind}`) }}</strong>
        <button class="vb-quiet" :disabled="!prompt" @click="copyToClipboard(prompt)"><Icon name="copy" size="sm" />{{ t('videoBreakdown.copy') }}</button>
      </div>
      <p>{{ prompt }}</p>
    </div>
  </article>
</template>
