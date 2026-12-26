<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { videoBreakdownAPI as api, type CanvasReceipt, type ClonePlan, type VideoBreakdownJob, type VideoBreakdownResult } from '@/api/videoBreakdown'
import BaseDialog from '@/components/common/BaseDialog.vue'
import BreakdownShotCard from './BreakdownShotCard.vue'
import ClonePlanPanel from './ClonePlanPanel.vue'
import BreakdownExport from './BreakdownExport.vue'

const props = defineProps<{ job: VideoBreakdownJob; result: VideoBreakdownResult; boardId?: string }>()
const { t } = useI18n()
const tabs = ['storyboard', 'clone', 'export'] as const
const tab = ref<typeof tabs[number]>('storyboard')
const profile = computed(() => props.result.global_profile)
const sheet = computed(() => {
  const raw = props.job.contact_sheet_b64
  if (!raw) return ''
  if (/^data:image\/(jpeg|webp|png);base64,/.test(raw)) return raw
  return `data:image/${raw.startsWith('iVBOR') ? 'png' : raw.startsWith('UklGR') ? 'webp' : 'jpeg'};base64,${raw}`
})
const zoom = ref(false)
const plan = shallowRef<ClonePlan>()
const usePlan = ref(false)
const importing = ref(false)
const receipt = ref<CanvasReceipt>()
const failed = ref(false)
const lifetime = new AbortController()
onBeforeUnmount(() => lifetime.abort())
watch(plan, next => { usePlan.value = !!next })
watch([plan, usePlan, () => props.boardId], () => { receipt.value = undefined; failed.value = false })

async function send() {
  if (importing.value || receipt.value) return
  importing.value = true
  failed.value = false
  const board = props.boardId
  const clone = usePlan.value ? plan.value : undefined
  try {
    const result = await api.toCanvas(props.job.job_id, {
      ...(board && { board_id: board }), use_clone_plan: !!clone, ...(clone && { clone_plan: clone }),
    }, lifetime.signal)
    if (!lifetime.signal.aborted && board === props.boardId) receipt.value = result
  } catch { failed.value = true }
  finally { importing.value = false }
}
</script>

<template>
  <div class="vb-row vb-between vb-toolbar">
    <div class="vb-row">
      <button v-for="name in tabs" :key="name" :aria-pressed="tab === name" @click="tab = name">{{ t(`videoBreakdown.${name}`) }}</button>
    </div>
    <div class="vb-row">
      <small>{{ t(boardId ? 'videoBreakdown.currentBoard' : 'videoBreakdown.newBoard') }}</small>
      <select v-if="plan" v-model="usePlan" :disabled="importing" :aria-label="t('videoBreakdown.source')">
        <option :value="false">{{ t('videoBreakdown.original') }}</option>
        <option :value="true">{{ t('videoBreakdown.blueprint') }}</option>
      </select>
      <button v-if="!receipt" class="vb-primary" :disabled="importing || !result.shots?.length" @click="send">
        {{ t(importing ? 'videoBreakdown.importing' : 'videoBreakdown.import') }}
      </button>
      <template v-else>
        <span role="status">{{ t('videoBreakdown.imported', { n: receipt.shot_count }) }}</span>
        <RouterLink class="vb-primary" :to="{ path: '/creative-canvas', query: { board: receipt.board_id } }">{{ t('videoBreakdown.open') }} ↗</RouterLink>
      </template>
    </div>
  </div>
  <p v-if="failed" role="alert">{{ t('videoBreakdown.importError') }}</p>
  <template v-if="tab === 'storyboard'">
    <section class="vb-panel vb-overview">
      <div class="vb-stack">
        <h2>{{ profile.category }} · {{ t('videoBreakdown.count', { n: result.shots?.length || 0 }) }}</h2>
        <dl>
          <dt>{{ t('videoBreakdown.hook') }}</dt><dd>{{ profile.hook_0_3s }}</dd>
          <dt>{{ t('videoBreakdown.visual') }}</dt><dd>{{ profile.visual_style }}</dd>
          <dt>{{ t('videoBreakdown.formula') }}</dt><dd>{{ profile.narrative_formula?.join(' → ') }}</dd>
          <template v-if="profile.audio_summary"><dt>{{ t('videoBreakdown.sound') }}</dt><dd>{{ profile.audio_summary }}</dd></template>
        </dl>
      </div>
      <button v-if="sheet" class="vb-sheet" @click="zoom = true">
        <img :src="sheet" :alt="t('videoBreakdown.sheet')" />{{ t('videoBreakdown.zoom') }}
      </button>
      <BaseDialog v-if="zoom" :show="zoom" width="full" :title="t('videoBreakdown.sheet')" @close="zoom = false">
        <img :src="sheet" class="w-full" :alt="t('videoBreakdown.sheet')" />
      </BaseDialog>
    </section>
    <BreakdownShotCard v-for="shot in result.shots" :key="shot.shot_id" :shot="shot" />
  </template>
  <ClonePlanPanel v-show="tab === 'clone'" v-model="plan" :job-id="job.job_id" :disabled="importing" />
  <BreakdownExport v-if="tab === 'export'" :job="job" />
</template>
