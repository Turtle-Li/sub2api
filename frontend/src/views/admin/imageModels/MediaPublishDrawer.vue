<template>
  <div class="space-y-5" data-testid="media-publish-drawer">
    <!-- Console Write Gate Notice -->
    <div
      v-if="!writeEnabled"
      role="status"
      class="rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-xs text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-200"
      data-testid="publish-readonly-banner"
    >
      当前仅开放只读诊断与 Dry-run Diff 预览。如需执行单事务原子写入，请在系统设置中启用
      <code class="font-mono font-semibold">media_publish_console_enabled</code>。
    </div>

    <!-- Step 1: Summary & Quick Fill -->
    <section class="rounded-xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-600 dark:bg-dark-800/50">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div>
          <p class="text-xs text-gray-500 dark:text-gray-400">
            目标分组：#{{ item.group_id }} {{ item.group_name || '未命名' }} · 类型：{{ item.kind }}
          </p>
          <p class="mt-0.5 font-mono text-xs text-gray-600 dark:text-gray-300">
            模型 ID：{{ item.model }}
          </p>
        </div>
        <button
          type="button"
          class="btn btn-secondary btn-sm"
          data-testid="publish-quickfill-btn"
          @click="applyQuickFill"
        >
          一键补齐缺失项
        </button>
      </div>
      <MediaPublishReadiness :item="item" />
    </section>

    <!-- Step 2: Phase Selection -->
    <section class="space-y-2">
      <label class="block text-xs font-semibold text-gray-700 dark:text-gray-200">发布动作</label>
      <div class="grid grid-cols-3 gap-2">
        <button
          v-for="opt in phaseOptions"
          :key="opt.value"
          type="button"
          class="rounded-xl border px-3 py-2 text-left transition-colors"
          :class="
            phase === opt.value
              ? 'border-primary-500 bg-primary-50 text-primary-800 dark:border-primary-400 dark:bg-primary-900/30 dark:text-primary-200'
              : 'border-gray-200 bg-white text-gray-700 hover:border-gray-300 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-300'
          "
          :data-testid="`phase-btn-${opt.value}`"
          @click="selectPhase(opt.value)"
        >
          <div class="text-xs font-semibold">{{ opt.title }}</div>
          <div class="mt-0.5 text-[11px] opacity-75">{{ opt.desc }}</div>
        </button>
      </div>
    </section>

    <!-- Step 3: Pricing & Upstream SKU Inputs (hidden during unlist) -->
    <template v-if="phase !== 'unlist'">
      <section v-if="editableTiers.length > 0" class="space-y-2">
        <div class="flex items-center justify-between">
          <label class="text-xs font-semibold text-gray-700 dark:text-gray-200">
            本站售价档位（{{ item.checks.pricing.currency || (item.kind === 'tts' ? 'USD' : 'CNY') }}）
          </label>
          <span class="text-[11px] text-gray-500 dark:text-gray-400">
            存储：{{ item.checks.pricing.storage || 'model_pricing' }}
          </span>
        </div>
        <div class="grid grid-cols-2 gap-2.5">
          <label
            v-for="tier in editableTiers"
            :key="tier"
            class="block rounded-lg border border-gray-200 bg-white p-2.5 dark:border-dark-600 dark:bg-dark-800"
          >
            <span class="block font-mono text-[11px] font-medium text-gray-600 dark:text-gray-300">{{ tier }}</span>
            <input
              v-model="tierInputs[tier]"
              type="number"
              step="0.01"
              min="0"
              placeholder="输入正数价格"
              class="input mt-1 w-full font-mono text-xs"
              :data-testid="`tier-input-${tier}`"
              @input="onTierInput"
            />
          </label>
        </div>
      </section>

      <section v-if="item.checks.upstream.accounts.length > 0" class="space-y-2">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <label class="text-xs font-semibold text-gray-700 dark:text-gray-200">上游账号 SKU 同步</label>
          <select
            v-model="upstreamMode"
            class="input py-1 text-xs"
            data-testid="upstream-mode-select"
            @change="invalidatePlan"
          >
            <option value="keep">保持现状</option>
            <option value="sync_explicit">托管显式白名单（一键补齐缺失 SKU，保留无关键）</option>
            <option value="auto_all">清空映射全放行（需通过毛利守卫）</option>
          </select>
        </div>

        <div class="space-y-1.5">
          <label
            v-for="acc in item.checks.upstream.accounts"
            :key="acc.id"
            class="flex items-start gap-2 rounded-lg border border-gray-200 bg-white p-2.5 text-xs dark:border-dark-600 dark:bg-dark-800"
          >
            <input
              v-model="selectedAccountIds"
              type="checkbox"
              :value="acc.id"
              :disabled="upstreamMode === 'keep'"
              class="mt-0.5"
              @change="invalidatePlan"
            />
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-1.5">
                <span class="font-medium text-gray-900 dark:text-gray-100">#{{ acc.id }} {{ acc.name || acc.platform }}</span>
                <span class="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-[10px] dark:bg-dark-700">{{ acc.mode }}</span>
                <span
                  v-if="!acc.schedulable"
                  class="rounded bg-red-50 px-1.5 py-0.5 text-[10px] text-red-600 dark:bg-red-900/30 dark:text-red-300"
                >
                  不可调度
                </span>
                <span
                  v-if="acc.shared_groups"
                  class="rounded bg-amber-50 px-1.5 py-0.5 text-[10px] text-amber-700 dark:bg-amber-900/30 dark:text-amber-300"
                >
                  多组共享（已保护）
                </span>
              </div>
              <p v-if="acc.missing_skus.length > 0" class="mt-1 font-mono text-[11px] text-amber-700 dark:text-amber-300">
                缺失 SKU：{{ acc.missing_skus.join(', ') }}
              </p>
              <p v-if="acc.delisted_skus.length > 0" class="mt-0.5 font-mono text-[11px] text-red-600 dark:text-red-300">
                已下架 SKU（将清理）：{{ acc.delisted_skus.join(', ') }}
              </p>
            </div>
          </label>
        </div>

        <label
          v-if="showConvertEmptyOption"
          class="flex items-start gap-2 rounded-lg border border-amber-200 bg-amber-50/80 p-2.5 text-xs text-amber-900 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-200"
        >
          <input
            v-model="convertEmptyToExplicit"
            type="checkbox"
            class="mt-0.5"
            data-testid="convert-empty-to-explicit-checkbox"
            @change="invalidatePlan"
          />
          <span>
            确认将空映射（全放行）账号转换为显式白名单（自动写入全量活跃 CC SKU，单组账号可用）
          </span>
        </label>

        <p
          v-if="upstreamMode !== 'keep' && selectedAccountIds.length === 0"
          class="text-[11px] text-amber-700 dark:text-amber-300"
          data-testid="upstream-select-required-hint"
        >
          请至少勾选一个目标账号，或将模式切换为「保持现状」。
        </p>
      </section>
    </template>

    <!-- Action: Generate Dry-Run Plan -->
    <div class="flex flex-wrap items-center gap-2">
      <button
        type="button"
        class="btn btn-secondary btn-sm"
        :disabled="planning || applying || (phase !== 'unlist' && upstreamMode !== 'keep' && selectedAccountIds.length === 0)"
        data-testid="publish-plan-btn"
        @click="generatePlan"
      >
        {{ planning ? '计算 Diff 中...' : '预览变更计划 (Dry-run)' }}
      </button>
      <button
        type="button"
        class="btn btn-ghost btn-sm"
        :disabled="planning || applying"
        @click="emit('cancel')"
      >
        取消
      </button>
    </div>

    <!-- Error banner -->
    <div
      v-if="errorMsg"
      role="alert"
      class="rounded-xl border border-red-200 bg-red-50 px-4 py-3 text-xs text-red-700 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300"
      data-testid="publish-error"
    >
      {{ errorMsg }}
    </div>

    <!-- Step 4: Plan Diff Preview & Apply Confirmation -->
    <section
      v-if="plan"
      class="space-y-3 rounded-xl border border-gray-200 bg-white p-4 dark:border-dark-600 dark:bg-dark-800/80"
      data-testid="publish-plan-result"
    >
      <div class="flex flex-wrap items-center justify-between gap-2">
        <h4 class="text-xs font-semibold text-gray-900 dark:text-gray-100">Dry-run 变更预览</h4>
        <span class="font-mono text-[10px] text-gray-400">plan: {{ plan.plan_id.slice(0, 12) }}</span>
      </div>

      <!-- Blockers -->
      <div
        v-if="plan.blockers.length > 0"
        class="rounded-lg border border-red-200 bg-red-50 p-3 text-xs text-red-700 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300"
        data-testid="plan-blockers"
      >
        <p class="font-semibold">存在阻断项（需解决后才可应用）：</p>
        <p class="mt-1 font-mono">{{ plan.blockers.join(', ') }}</p>
      </div>

      <!-- Warnings -->
      <div
        v-if="plan.warnings.length > 0"
        class="rounded-lg border border-amber-200 bg-amber-50 p-3 text-xs text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-200"
        data-testid="plan-warnings"
      >
        <p class="font-semibold">告警提示：</p>
        <p class="mt-1 font-mono">{{ plan.warnings.join(', ') }}</p>
      </div>

      <!-- Diff list -->
      <div v-if="plan.diffs.length > 0" class="space-y-2" data-testid="plan-diffs">
        <div
          v-for="(diff, idx) in plan.diffs"
          :key="`${diff.entity}-${diff.entity_id}-${diff.field}-${idx}`"
          class="rounded-lg border border-gray-200 bg-gray-50 p-2.5 font-mono text-[11px] dark:border-dark-600 dark:bg-dark-900/60"
        >
          <div class="font-semibold text-gray-800 dark:text-gray-200">
            {{ diff.entity }} #{{ diff.entity_id }} · {{ diff.field }}
          </div>
          <div class="mt-1 grid grid-cols-1 gap-1 sm:grid-cols-2">
            <pre class="overflow-x-auto rounded bg-red-50/70 p-1.5 text-[10px] text-red-800 dark:bg-red-950/40 dark:text-red-200">- {{ formatJson(diff.before) }}</pre>
            <pre class="overflow-x-auto rounded bg-emerald-50/70 p-1.5 text-[10px] text-emerald-800 dark:bg-emerald-950/40 dark:text-emerald-200">+ {{ formatJson(diff.after) }}</pre>
          </div>
        </div>
      </div>
      <p v-else class="text-xs text-gray-500 dark:text-gray-400">
        当前配置与目标状态完全一致，无需写入。
      </p>

      <!-- Apply Button -->
      <div class="flex flex-wrap items-center justify-end gap-2 border-t border-gray-100 pt-3 dark:border-dark-700">
        <button
          type="button"
          class="btn btn-primary btn-sm"
          :disabled="!canApply || applying"
          data-testid="publish-apply-btn"
          @click="confirmApply"
        >
          {{ applying ? '单事务同步中...' : applyButtonLabel }}
        </button>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import {
  applyMediaPublish,
  planMediaPublish,
  type MediaPublishApplyResponse,
  type MediaPublishPhase,
  type MediaPublishPlanRequest,
  type MediaPublishPlanResponse,
  type MediaPublishReadinessItem,
  type MediaPublishUpstreamMode,
} from '@/api/admin/mediaPublish'
import { extractApiErrorMessage } from '@/utils/apiError'
import MediaPublishReadiness from './MediaPublishReadiness.vue'

const props = defineProps<{
  item: MediaPublishReadinessItem
  writeEnabled: boolean
}>()

const emit = defineEmits<{
  applied: [res: MediaPublishApplyResponse]
  cancel: []
}>()

const phaseOptions: Array<{ value: MediaPublishPhase; title: string; desc: string }> = [
  { value: 'stage', title: '暂存 (Stage)', desc: '只写价格与 SKU，对外隐藏' },
  { value: 'live', title: '一键上线 (Live)', desc: '加白名单并启策略，五端同步' },
  { value: 'unlist', title: '一键下架', desc: '暂停策略并移出白名单' },
]

const phase = ref<MediaPublishPhase>(props.item.checks.allowlist.in_allowlist ? 'live' : 'stage')
const upstreamMode = ref<MediaPublishUpstreamMode>('keep')
const selectedAccountIds = ref<number[]>([])
const convertEmptyToExplicit = ref(false)
const pricingDirty = ref(false)
const dirty = ref(false)
const tierInputs = reactive<Record<string, string>>({})

const planning = ref(false)
const applying = ref(false)
const errorMsg = ref('')
const plan = ref<MediaPublishPlanResponse | null>(null)

const showConvertEmptyOption = computed(() => {
  if (upstreamMode.value !== 'sync_explicit') return false
  const selected = new Set(selectedAccountIds.value)
  return props.item.checks.upstream.accounts.some(
    (a) => a.mode === 'auto_all' && !a.shared_groups && selected.has(a.id)
  )
})

const editableTiers = computed<string[]>(() => {
  const set = new Set<string>([
    ...(props.item.checks.pricing.required_tiers ?? []),
    ...Object.keys(props.item.checks.pricing.current_tiers ?? {}),
  ])
  return [...set]
})

function syncFromItem(item: MediaPublishReadinessItem) {
  for (const key of Object.keys(tierInputs)) {
    delete tierInputs[key]
  }
  for (const tier of editableTiers.value) {
    const existing = item.checks.pricing.current_tiers?.[tier]
    tierInputs[tier] = existing !== undefined && existing > 0 ? String(existing) : ''
  }
  // B1: Only default-select sync_explicit for single-group accounts already in explicit mode with missing/delisted SKUs.
  const explicitPatchable = item.checks.upstream.accounts.filter(
    (a) =>
      a.mode === 'explicit' &&
      !a.shared_groups &&
      (a.missing_skus.length > 0 || a.delisted_skus.length > 0)
  )
  upstreamMode.value = explicitPatchable.length > 0 ? 'sync_explicit' : 'keep'
  selectedAccountIds.value = explicitPatchable.map((a) => a.id)
  convertEmptyToExplicit.value = false
  pricingDirty.value = false
  dirty.value = false
  plan.value = null
  errorMsg.value = ''
}

watch(() => props.item, syncFromItem, { immediate: true })

function selectPhase(next: MediaPublishPhase) {
  phase.value = next
  dirty.value = true
  invalidatePlan()
}

function onTierInput() {
  pricingDirty.value = true
  invalidatePlan()
}

function invalidatePlan() {
  dirty.value = true
  plan.value = null
  errorMsg.value = ''
}

function applyQuickFill() {
  phase.value = 'live'
  const explicitPatchable = props.item.checks.upstream.accounts.filter(
    (a) =>
      a.mode === 'explicit' &&
      !a.shared_groups &&
      (a.missing_skus.length > 0 || a.delisted_skus.length > 0)
  )
  if (explicitPatchable.length > 0) {
    upstreamMode.value = 'sync_explicit'
    selectedAccountIds.value = explicitPatchable.map((a) => a.id)
  } else {
    upstreamMode.value = 'keep'
    selectedAccountIds.value = []
  }
  dirty.value = true
  invalidatePlan()
}

function buildPlanRequest(): MediaPublishPlanRequest {
  const req: MediaPublishPlanRequest = {
    kind: props.item.kind,
    model: props.item.model,
    group_id: props.item.group_id,
    phase: phase.value,
  }
  if (phase.value !== 'unlist') {
    // H-NEW-1: Only send pricing when pricing is missing/invalid or explicitly edited by the operator,
    // and always preserve the item's diagnosed currency (USD for fallback/TTS/non-CC video, CNY for CC/image).
    const shouldSendPricing = pricingDirty.value || props.item.checks.pricing.status !== 'ok'
    if (shouldSendPricing) {
      const tiers: Record<string, number> = {}
      for (const tier of editableTiers.value) {
        const parsed = Number(tierInputs[tier])
        if (Number.isFinite(parsed) && parsed > 0) {
          tiers[tier] = parsed
        }
      }
      if (Object.keys(tiers).length > 0) {
        const defaultCurrency =
          props.item.checks.pricing.currency ||
          (props.item.kind === 'tts' ? 'USD' : 'CNY')
        req.pricing = {
          currency: defaultCurrency,
          tiers,
        }
      }
    }
    if (upstreamMode.value !== 'keep') {
      req.upstream = {
        account_ids: [...selectedAccountIds.value],
        mode: upstreamMode.value,
        ...(convertEmptyToExplicit.value ? { convert_empty_to_explicit: true } : {}),
      }
    }
  }
  return req
}

function hasDraft(): boolean {
  return dirty.value || Boolean(plan.value)
}

function canClose(): boolean {
  if (!hasDraft() || applying.value) return !applying.value
  if (typeof window === 'undefined' || typeof window.confirm !== 'function') return true
  return window.confirm('当前发布台有尚未提交的更改或预览计划，确认放弃并关闭吗？')
}

defineExpose({ hasDraft, canClose })

const canApply = computed(() => {
  if (!props.writeEnabled || !plan.value) return false
  if (plan.value.blockers.length > 0) return false
  return plan.value.diffs.length > 0
})

const applyButtonLabel = computed(() => {
  if (phase.value === 'stage') return '确认执行 Stage 暂存'
  if (phase.value === 'unlist') return '确认暂停并移出白名单'
  return '确认原子同步到五端'
})

async function generatePlan() {
  planning.value = true
  errorMsg.value = ''
  try {
    plan.value = await planMediaPublish(buildPlanRequest())
  } catch (err) {
    plan.value = null
    errorMsg.value = extractApiErrorMessage(err, '生成发布计划失败')
  } finally {
    planning.value = false
  }
}

async function confirmApply() {
  if (!plan.value || !canApply.value) return
  applying.value = true
  errorMsg.value = ''
  try {
    const res = await applyMediaPublish({
      ...buildPlanRequest(),
      plan_id: plan.value.plan_id,
      confirm: true,
    })
    emit('applied', res)
  } catch (err) {
    const status = (err as { status?: number; response?: { status?: number } })?.status ??
      (err as { response?: { status?: number } })?.response?.status
    if (status === 409) {
      plan.value = null
      errorMsg.value = '底层配置已发生并发变更（409 冲突），请重新生成发布计划后再提交。'
    } else {
      errorMsg.value = extractApiErrorMessage(err, '执行发布失败')
    }
  } finally {
    applying.value = false
  }
}

function formatJson(value: unknown): string {
  try {
    return JSON.stringify(value, null, 2)
  } catch {
    return String(value)
  }
}
</script>
