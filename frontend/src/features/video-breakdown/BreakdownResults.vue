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
const shots = computed(() => props.result.shots ?? [])
const totalDurationMs = computed(() => shots.value.reduce((acc, s) => acc + Math.max(s.duration_ms || (s.end_ms - s.start_ms) || 1000, 1), 0))
const activeShotId = ref<string | number | null>(null)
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

function shotDurationSec(durationMs: number, startMs: number, endMs: number) {
  const ms = durationMs > 0 ? durationMs : Math.max(0, endMs - startMs)
  return `${(ms / 1000).toFixed(1)}s`
}

function focusShot(shotId: string | number) {
  activeShotId.value = shotId
  const el = document.getElementById(`vb-shot-${String(shotId)}`)
  if (el && typeof el.scrollIntoView === 'function') {
    el.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
  }
}

function isDissolve(transition?: string) {
  if (!transition) return false
  return /dissolve|fade|叠化/i.test(transition)
}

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
  <div class="vb-toolbar">
    <div class="vb-seg" role="tablist">
      <button
        v-for="name in tabs"
        :key="name"
        type="button"
        :aria-pressed="tab === name"
        @click="tab = name"
      >{{ t(`videoBreakdown.${name}`) }}</button>
    </div>

    <div class="vb-toolbar-actions">
      <span class="vb-board-hint">{{ t(boardId ? 'videoBreakdown.currentBoard' : 'videoBreakdown.newBoard') }}</span>

      <div v-if="plan" class="vb-seg vb-seg-sm" role="group" :aria-label="t('videoBreakdown.source')">
        <button type="button" :disabled="importing" :aria-pressed="!usePlan" @click="usePlan = false">{{ t('videoBreakdown.original') }}</button>
        <button type="button" :disabled="importing" :aria-pressed="usePlan" @click="usePlan = true">{{ t('videoBreakdown.blueprint') }}</button>
      </div>

      <button v-if="!receipt" class="vb-primary" :disabled="importing || !shots.length" @click="send">
        <svg v-if="!importing" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <rect x="3" y="3" width="7" height="7" rx="1.5" />
          <rect x="14" y="3" width="7" height="7" rx="1.5" />
          <rect x="3" y="14" width="7" height="7" rx="1.5" />
          <path d="M17.5 14v7M14 17.5h7" />
        </svg>
        {{ t(importing ? 'videoBreakdown.importing' : 'videoBreakdown.import') }}
      </button>

      <template v-else>
        <span class="vb-receipt-badge" role="status">{{ t('videoBreakdown.imported', { n: receipt.shot_count }) }}</span>
        <RouterLink class="vb-primary" :to="{ path: '/creative-canvas', query: { board: receipt.board_id } }">{{ t('videoBreakdown.open') }} ↗</RouterLink>
      </template>
    </div>
  </div>

  <p v-if="failed" class="vb-banner vb-banner-danger" role="alert">{{ t('videoBreakdown.importError') }}</p>

  <template v-if="tab === 'storyboard'">
    <section class="vb-panel vb-overview">
      <div class="vb-overview-main">
        <div class="vb-overview-head">
          <h2>{{ profile.category }}</h2>
          <div class="vb-overview-pills">
            <span class="vb-chip vb-chip-accent">{{ t('videoBreakdown.count', { n: shots.length }) }}</span>
            <span v-if="shots.length" class="vb-chip">{{ (totalDurationMs / 1000).toFixed(1) }}s</span>
          </div>
        </div>

        <div class="vb-hook-callout">
          <span class="vb-callout-label">{{ t('videoBreakdown.hook') }}</span>
          <p>{{ profile.hook_0_3s }}</p>
        </div>

        <div class="vb-overview-notes">
          <div class="vb-note-block">
            <span class="vb-micro-label">{{ t('videoBreakdown.visual') }}</span>
            <p>{{ profile.visual_style }}</p>
          </div>
          <div v-if="profile.audio_summary" class="vb-note-block">
            <span class="vb-micro-label">{{ t('videoBreakdown.sound') }}</span>
            <p>{{ profile.audio_summary }}</p>
          </div>
        </div>

        <div v-if="profile.narrative_formula?.length" class="vb-formula-row">
          <span class="vb-micro-label">{{ t('videoBreakdown.formula') }}</span>
          <ol class="vb-formula-track">
            <li v-for="(step, idx) in profile.narrative_formula" :key="idx" class="vb-formula-chip">
              <span class="vb-formula-num">{{ String(idx + 1).padStart(2, '0') }}</span>
              <span>{{ step }}</span>
            </li>
          </ol>
        </div>
      </div>

      <button v-if="sheet" type="button" class="vb-sheet" @click="zoom = true">
        <img :src="sheet" :alt="t('videoBreakdown.sheet')" />
        <span class="vb-sheet-overlay">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <circle cx="11" cy="11" r="7" />
            <path d="m20 20-3.5-3.5M11 8v6M8 11h6" />
          </svg>
          <span>{{ t('videoBreakdown.sheet') }} · {{ t('videoBreakdown.zoom') }}</span>
        </span>
      </button>

      <BaseDialog v-if="zoom" :show="zoom" width="full" :title="t('videoBreakdown.sheet')" @close="zoom = false">
        <img :src="sheet" class="w-full" :alt="t('videoBreakdown.sheet')" />
      </BaseDialog>
    </section>

    <div v-if="shots.length" class="vb-timeline" aria-label="Shot timeline">
      <div class="vb-timeline-track">
        <button
          v-for="(shot, index) in shots"
          :key="shot.shot_id"
          type="button"
          class="vb-tl-seg"
          :class="{ 'is-active': activeShotId === shot.shot_id, 'has-dissolve': isDissolve(shot.transition_out) }"
          :style="{ flexGrow: Math.max(shot.duration_ms || (shot.end_ms - shot.start_ms) || 1000, 500) }"
          @click="focusShot(shot.shot_id)"
        >
          <span class="vb-tl-id">{{ String(index + 1).padStart(2, '0') }}</span>
          <span class="vb-tl-dur">{{ shotDurationSec(shot.duration_ms, shot.start_ms, shot.end_ms) }}</span>
          <span v-if="isDissolve(shot.transition_out)" class="vb-tl-trans" aria-hidden="true" />
        </button>
      </div>
    </div>

    <div class="vb-shot-grid">
      <BreakdownShotCard
        v-for="(shot, index) in shots"
        :key="shot.shot_id"
        :shot="shot"
        :sheet="sheet"
        :shot-index="index"
        :total-shots="shots.length"
        :active="activeShotId === shot.shot_id"
        @select="activeShotId = shot.shot_id"
      />
    </div>
  </template>

  <ClonePlanPanel
    v-show="tab === 'clone'"
    v-model="plan"
    :job-id="job.job_id"
    :disabled="importing"
    :sheet="sheet"
    :total-shots="shots.length"
  />

  <BreakdownExport v-if="tab === 'export'" :job="job" />
</template>
