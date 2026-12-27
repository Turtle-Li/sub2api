<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { BreakdownModel } from '@/api/videoBreakdown'

defineProps<{ models: BreakdownModel[] }>()
const selected = defineModel<string>({ required: true })
const { t } = useI18n()
const rateFormat = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 4 })

function formatRate(value: number) {
  return rateFormat.format(value)
}
</script>

<template>
  <fieldset class="vb-models">
    <legend class="vb-field-label">{{ t('videoBreakdown.model') }}</legend>
    <div class="vb-model-list">
      <label class="vb-model-card" :class="{ 'is-selected': selected === 'auto' }">
        <input v-model="selected" class="vb-sr-input" type="radio" value="auto" />
        <span class="vb-model-radio" aria-hidden="true" />
        <span class="vb-model-body">
          <span class="vb-model-top">
            <strong>{{ t('videoBreakdown.auto') }}</strong>
            <span class="vb-model-auto-icon" aria-hidden="true">
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
                <path d="M12 3v3m0 12v3M3 12h3m12 0h3M5.6 5.6l2.1 2.1m8.6 8.6 2.1 2.1m0-12.8-2.1 2.1m-8.6 8.6-2.1 2.1" />
              </svg>
            </span>
          </span>
        </span>
      </label>

      <label
        v-for="model in models"
        :key="model.id"
        class="vb-model-card"
        :class="{ 'is-selected': selected === model.id, 'is-disabled': !model.available }"
        :title="model.notes"
      >
        <input v-model="selected" class="vb-sr-input" type="radio" :value="model.id" :disabled="!model.available" />
        <span class="vb-model-radio" aria-hidden="true" />
        <span class="vb-model-body">
          <span class="vb-model-top">
            <span class="vb-model-name">
              <strong>{{ model.label }}</strong>
              <small v-if="!model.available" class="vb-unavail-pill">{{ t('videoBreakdown.unavailable') }}</small>
            </span>
            <span v-if="model.estimated_credits_per_min > 0" class="vb-model-rate">
              {{ t('videoBreakdown.rate', { n: formatRate(model.estimated_credits_per_min) }) }}
            </span>
          </span>
          <span class="vb-model-tags">
            <span class="vb-tier-pill" :class="`is-${model.adapter_tier}`">{{ t(`videoBreakdown.${model.adapter_tier}`) }}</span>
            <span v-if="model.supports_audio" class="vb-audio-pill" :title="t('videoBreakdown.audio')">
              <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" role="img" :aria-label="t('videoBreakdown.audio')">
                <title>{{ t('videoBreakdown.audio') }}</title>
                <path stroke-linecap="round" stroke-linejoin="round" d="M3 9h4l5-4v14l-5-4H3zM16 8.5a5 5 0 0 1 0 7M19 5.5a9 9 0 0 1 0 13" />
              </svg>
            </span>
          </span>
        </span>
      </label>
    </div>
  </fieldset>
</template>
