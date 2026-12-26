<script setup lang="ts">
import { onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { videoBreakdownAPI as api, type ClonePlan, type CloneRequest } from '@/api/videoBreakdown'
import BreakdownShotCard from './BreakdownShotCard.vue'

const props = defineProps<{ jobId: string; disabled: boolean }>()
const plan = defineModel<ClonePlan>()
const { t } = useI18n()
const styles = ['faithful', 'organic', 'paid'] as const
const fields = ['target_product', 'target_character', 'brand_tone'] as const
const form = reactive<CloneRequest>({ style: 'faithful', use_source_video_ref: false })
const busy = ref(false)
const failed = ref(false)
const lifetime = new AbortController()
onBeforeUnmount(() => lifetime.abort())
watch(form, () => { plan.value = undefined; failed.value = false })

async function generate() {
  if (busy.value || props.disabled) return
  busy.value = true
  failed.value = false
  plan.value = undefined
  try {
    const result = await api.clonePlan(props.jobId, { ...form }, lifetime.signal)
    if (result.job_id !== props.jobId || !result.shots?.length) throw new Error('Invalid clone plan')
    if (!lifetime.signal.aborted) plan.value = result
  } catch { failed.value = true }
  finally { busy.value = false }
}
</script>

<template>
  <section class="vb-stack">
    <form class="vb-panel" @submit.prevent="generate">
      <fieldset class="vb-stack" :disabled="busy || disabled">
        <legend>{{ t('videoBreakdown.style') }}</legend>
        <div class="vb-row">
          <label v-for="style in styles" :key="style"><input v-model="form.style" type="radio" :value="style" /> {{ t(`videoBreakdown.${style}`) }}</label>
        </div>
        <div class="vb-fields">
          <label v-for="name in fields" :key="name">{{ t(`videoBreakdown.${name}`) }}<input v-model.trim="form[name]" type="text" :name="name" /></label>
        </div>
        <div class="vb-row vb-between">
          <label><input v-model="form.use_source_video_ref" type="checkbox" /> {{ t('videoBreakdown.useSource') }}</label>
          <button type="submit" class="vb-primary">{{ t(busy ? 'videoBreakdown.generating' : 'videoBreakdown.generate') }}</button>
        </div>
        <p v-if="failed" role="alert">{{ t('videoBreakdown.planError') }}</p>
      </fieldset>
    </form>
    <template v-if="plan">
      <p class="vb-estimate">{{ plan.summary }}</p>
      <BreakdownShotCard v-for="shot in plan.shots" :key="shot.shot_id" :shot="shot" />
    </template>
  </section>
</template>
