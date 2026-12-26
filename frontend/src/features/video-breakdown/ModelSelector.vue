<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { BreakdownModel } from '@/api/videoBreakdown'

defineProps<{ models: BreakdownModel[] }>()
const selected = defineModel<string>({ required: true })
const { t } = useI18n()
</script>

<template>
  <fieldset class="vb-models">
    <legend>{{ t('videoBreakdown.model') }}</legend>
    <label>
      <input v-model="selected" type="radio" value="auto" />
      {{ t('videoBreakdown.auto') }}
    </label>
    <label v-for="model in models" :key="model.id" :title="model.notes">
      <input v-model="selected" type="radio" :value="model.id" :disabled="!model.available" />
      <span>
        <strong>{{ model.label }}</strong>
        <small v-if="!model.available"> · {{ t('videoBreakdown.unavailable') }}</small>
        <span class="vb-row vb-meta">
          <span class="vb-tag">{{ t(`videoBreakdown.${model.adapter_tier}`) }}</span>
          <span v-if="model.driver === 'local_mlx'" class="vb-tag">{{ t('videoBreakdown.local') }}</span>
          <svg v-if="model.supports_audio" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" role="img" :aria-label="t('videoBreakdown.audio')">
            <title>{{ t('videoBreakdown.audio') }}</title>
            <path d="M3 9h4l5-4v14l-5-4H3zM16 8q4 4 0 8M19 5q7 7 0 14" />
          </svg>
          {{ t('videoBreakdown.rate', { n: model.estimated_credits_per_min }) }}
        </span>
      </span>
    </label>
  </fieldset>
</template>
