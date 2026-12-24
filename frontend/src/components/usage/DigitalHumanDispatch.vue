<template>
  <div v-if="compact" class="mb-1 flex min-w-0 flex-wrap items-center gap-1 text-[11px]">
    <span class="break-words font-medium text-teal-800 dark:text-teal-200">{{ channel }}<template v-if="data.gpu_name"> · {{ data.gpu_name }}</template></span>
    <span class="text-gray-600 dark:text-zinc-300">{{ stage }}</span>
    <span v-if="overdue" class="rounded bg-amber-100 px-1 font-medium text-amber-900 dark:bg-amber-900 dark:text-amber-100">
      {{ isEn ? 'Overdue' : '超出预估' }}
    </span>
  </div>
  <section v-else class="mb-4 space-y-3 rounded-lg border border-gray-200 p-3 text-xs text-gray-700 dark:border-white/10 dark:text-zinc-300" data-testid="dh-dispatch-detail">
    <header class="flex flex-wrap items-center justify-between gap-2">
      <h4 class="font-semibold text-gray-900 dark:text-white">{{ isEn ? 'Digital Human dispatch & compute' : '数字人调度与算力详情' }}</h4>
      <button v-if="refreshable" type="button" class="btn btn-secondary btn-sm text-xs" :disabled="loading" data-testid="dh-refresh" @click.stop="$emit('refresh')">
        {{ loading ? (isEn ? 'Refreshing…' : '刷新中…') : (isEn ? 'Refresh live status' : '刷新实时状态') }}
      </button>
    </header>
    <dl class="grid gap-3 md:grid-cols-2">
      <div class="min-w-0 space-y-1">
        <dt>{{ running ? (isEn ? 'Current channel' : '当前渠道') : (isEn ? 'Final channel' : '最终渠道') }}</dt>
        <dd class="font-medium text-gray-900 dark:text-white">{{ channel }} · {{ stage }} <span v-if="data.colab_live_stage">({{ data.colab_live_stage }})</span></dd>
        <dd v-if="data.external_job_id" class="break-all">
          {{ isEn ? 'Upstream ID' : '上游任务 ID' }}
          <button type="button" class="font-mono text-violet-700 underline dark:text-violet-300" @click.stop="$emit('copy', data.external_job_id)">
            {{ data.external_job_id }} · {{ copied ? (isEn ? 'Copied' : '已复制') : (isEn ? 'Copy' : '复制') }}
          </button>
        </dd>
        <dd v-if="data.failure_code || data.review_reason" class="break-all text-amber-800 dark:text-amber-300">{{ [data.failure_code, data.review_reason].filter(Boolean).join(' · ') }}</dd>
      </div>
      <div class="min-w-0 space-y-1 break-words">
        <dt>{{ isEn ? 'Machine / GPU' : '分配机器 / GPU' }}</dt>
        <dd v-if="data.gpu_confirmed" class="font-semibold text-teal-800 dark:text-teal-200">{{ data.gpu_name }}</dd>
        <dd v-else>{{ data.gpu_pool_hint || '—' }} · {{ running ? (isEn ? 'Awaiting worker report' : '等待机器回传') : (isEn ? 'Not reported' : '未回传') }}</dd>
        <dd v-if="data.worker_name || data.cold_start">{{ data.worker_name ? `Worker: ${data.worker_name}` : '' }} {{ data.cold_start ? (isEn ? 'Cold start' : '冷启动') : '' }}</dd>
      </div>
    </dl>
    <dl class="grid grid-cols-2 gap-3 border-t border-gray-200 pt-3 tabular-nums dark:border-white/10 lg:grid-cols-4">
      <div><dt>{{ isEn ? 'Channel elapsed' : '当前渠道已耗时' }}</dt><dd class="font-medium">{{ duration(data.elapsed_sec) }}</dd></div>
      <div><dt>{{ isEn ? 'Total elapsed' : '任务总耗时' }}</dt><dd class="font-medium">{{ duration(data.total_elapsed_sec) }}</dd></div>
      <div><dt>{{ isEn ? 'Estimated total' : '预计总耗时' }}</dt><dd class="font-medium">{{ duration(data.estimated_sec) }}</dd><dd>{{ range(data.estimated_min_sec, data.estimated_max_sec) }}</dd></div>
      <div v-if="running"><dt>{{ isEn ? 'Remaining' : '预计剩余耗时' }}</dt>
        <dd v-if="overdue" class="font-semibold text-amber-800 dark:text-amber-300">{{ isEn ? 'Overdue' : '已超出预估耗时' }}</dd>
        <dd v-else class="font-medium">{{ range(data.remaining_min_sec, data.remaining_max_sec) }}</dd>
      </div>
    </dl>
    <p v-if="data.estimate_basis" class="break-words text-gray-600 dark:text-zinc-400">{{ isEn ? 'Estimate basis' : '估算依据' }} · {{ estimateBasis }}</p>
    <div v-if="data.fallback_trace?.length">
      <h5 class="mb-1.5 font-medium">{{ isEn ? 'Waterfall trace' : '降级轨迹' }}</h5>
      <ol class="ml-1 border-l border-gray-300 dark:border-white/20">
        <li v-for="(hop, i) in data.fallback_trace" :key="i" class="relative flex flex-wrap items-baseline gap-x-2 gap-y-1 py-1 pl-3 tabular-nums">
          <span class="absolute -left-[3.5px] top-2 h-1.5 w-1.5 rounded-full bg-teal-600" />
          <span v-if="hop.segment_index != null">#{{ hop.segment_index + 1 }}</span>
          <strong>{{ provider(hop.provider) }}</strong><span>{{ status(hop.status) }}</span>
          <code v-if="hop.code" class="break-all text-amber-800 dark:text-amber-300">{{ hop.code }}</code>
          <span>{{ timestamp(hop.started_at) }} → {{ timestamp(hop.ended_at) }}</span>
          <span v-if="hop.ended_at">{{ hop.duration_ms || 0 }} ms</span><span v-if="hop.gpu_name">{{ hop.gpu_name }}</span>
        </li>
      </ol>
    </div>
    <div v-if="data.is_segmented">
      <h5 class="font-medium">{{ isEn ? 'Segment progress' : '分段进度' }} · {{ data.segments?.length || '—' }} {{ isEn ? 'segments' : '段' }}</h5>
      <ol class="mt-1 grid gap-1 sm:grid-cols-2">
        <li v-for="seg in data.segments" :key="seg.index" class="break-words">#{{ seg.index + 1 }} · {{ status(seg.state) }} · {{ provider(seg.provider) }} · {{ seg.gpu_name || '—' }}</li>
      </ol>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { MediaActivityDigitalHumanDispatch } from '@/api/mediaActivity'

const props = defineProps<{
  data: MediaActivityDigitalHumanDispatch
  isEn: boolean
  compact?: boolean
  loading?: boolean
  refreshable?: boolean
  copied?: boolean
}>()
defineEmits<{ refresh: []; copy: [id: string] }>()

const running = computed(() => ['pending', 'submitting'].includes(props.data.state || ''))
const overdue = computed(() => running.value && props.data.overdue)
const stage = computed(() => status(props.data.dispatch_stage || props.data.state))
const channel = computed(() => provider(props.data.active_provider || props.data.final_provider, props.data.provider_label))
const estimateBasis = computed(() => {
  const basis = props.data.estimate_basis || ''
  if (!props.isEn) return basis
  return basis.replace('通用池', 'general pool').replace('大卡池', 'large pool')
    .replace('参考区间', 'reference range').replace('区间', 'range')
    .replace(/(\d+) 段 \/ (\d+) 批（按并发 (\d+)）/, '$1 segments / $2 batches (concurrency $3)')
    .replace('拼接', 'stitching')
})

function provider(key?: string, label?: string) {
  const names: Record<string, string> = {
    colab_l4: props.isEn ? 'Google Colab (general)' : 'Google Colab (通用池)',
    colab_big: props.isEn ? 'Google Colab (large)' : 'Google Colab (大卡池)',
    modal: 'Modal', runninghub: 'RunningHub', ppio: 'PPIO', ai302: '302.ai',
  }
  return names[key || ''] || label || key || '—'
}

const states: Record<string, [string, string]> = {
  preparing: ['准备中', 'Preparing'], dispatching: ['调度中', 'Dispatching'], running: ['执行中', 'Running'],
  archiving: ['归档中', 'Archiving'], completed: ['已完成', 'Completed'], failed: ['失败', 'Failed'],
  review: ['待核实', 'Needs review'], start: ['已开始', 'Started'], skipped: ['跳过', 'Skipped'],
  submitted: ['已受理', 'Submitted'], succeeded: ['成功', 'Succeeded'], planned: ['等待中', 'Planned'],
  generated: ['已生成', 'Generated'], staged: ['已暂存', 'Staged'], pending: ['进行中', 'Pending'], submitting: ['提交中', 'Submitting'],
}
function status(key?: string) {
  return key ? states[key]?.[props.isEn ? 1 : 0] || key : '—'
}
function timestamp(value?: string) {
  return value ? new Date(value).toLocaleString(props.isEn ? 'en-US' : 'zh-CN', { hour12: false }) : '—'
}
function duration(sec = 0) {
  return sec < 60 ? `${sec}s` : `${Math.floor(sec / 60)}m ${sec % 60}s`
}
function range(lo = 0, hi = 0) {
  return `${duration(lo)} – ${duration(hi)}`
}
</script>
