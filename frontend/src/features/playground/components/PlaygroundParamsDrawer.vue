<template>
  <aside
    class="flex h-full w-full flex-col border-l border-slate-200/80 bg-white/75 dark:border-white/10 dark:bg-slate-900/55"
    data-testid="playground-params-drawer"
  >
    <!-- Drawer Header -->
    <div class="flex items-center justify-between border-b border-slate-200/75 px-4 py-3 dark:border-white/10">
      <div class="flex items-center gap-2">
        <span class="text-xs font-semibold uppercase tracking-wider text-slate-700 dark:text-slate-200">
          {{ t('playground.params.title') }}
        </span>
        <!-- Compare Mode Slot Switcher inside Params Drawer -->
        <div
          v-if="compareMode"
          class="inline-flex rounded-lg border border-slate-200 bg-slate-100/80 p-0.5 text-[11px] dark:border-white/10 dark:bg-white/5"
        >
          <button
            type="button"
            class="rounded-md px-2 py-0.5 font-semibold transition-colors"
            :class="
              activeParamSlot === 'A'
                ? 'bg-white text-teal-700 shadow-sm dark:bg-slate-800 dark:text-teal-300'
                : 'text-slate-500 dark:text-slate-400'
            "
            @click="emit('update-param-slot', 'A')"
          >
            A
          </button>
          <button
            type="button"
            class="rounded-md px-2 py-0.5 font-semibold transition-colors"
            :class="
              activeParamSlot === 'B'
                ? 'bg-white text-indigo-700 shadow-sm dark:bg-slate-800 dark:text-indigo-300'
                : 'text-slate-500 dark:text-slate-400'
            "
            @click="emit('update-param-slot', 'B')"
          >
            B
          </button>
        </div>
      </div>

      <button
        type="button"
        class="rounded-md p-1 text-slate-400 transition-colors hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-white/10 dark:hover:text-slate-200"
        aria-label="Close parameters"
        @click="emit('close')"
      >
        <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
          <path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" />
        </svg>
      </button>
    </div>

    <!-- Scrollable Params Body -->
    <div class="flex-1 space-y-4 overflow-y-auto px-4 py-3.5">
      <!-- Connection & Protocol (Advanced, hidden from main chat bar) -->
      <div class="rounded-xl border border-slate-200/80 bg-slate-50/70 p-3 dark:border-white/10 dark:bg-white/[0.03]">
        <div class="mb-2.5 flex items-center justify-between gap-2">
          <span class="text-[11px] font-semibold text-slate-600 dark:text-slate-300">
            {{ t('playground.params.connectionTitle') }}
          </span>
          <span
            v-if="group?.availability?.ttft_p50_ms"
            class="pg-tabular inline-flex items-center gap-1 rounded-md bg-emerald-500/10 px-1.5 py-0.5 font-mono text-[10px] text-emerald-700 dark:text-emerald-300"
          >
            <span class="h-1.5 w-1.5 rounded-full bg-emerald-500" />
            P50 {{ group.availability.ttft_p50_ms }}ms
          </span>
        </div>

        <div class="space-y-2.5">
          <!-- Protocol Selector -->
          <div v-if="protocolOptions.length > 0">
            <div class="mb-1 text-[11px] text-slate-500 dark:text-slate-400">
              {{ t('playground.picker.protocol') }}
            </div>
            <LiquidSelect
              v-if="protocolOptions.length > 1"
              :model-value="slotConfig.protocol"
              :options="protocolOptions"
              :ariaLabel="t('playground.picker.protocol')"
              :disabled="disabled"
              compact
              @update:model-value="(val) => emit('update-protocol', val as PlaygroundProtocol)"
            />
            <div
              v-else
              class="rounded-lg border border-slate-200/80 bg-white/80 px-2.5 py-1.5 font-mono text-xs text-slate-700 dark:border-white/10 dark:bg-slate-950/50 dark:text-slate-200"
            >
              {{ t(`playground.protocols.${slotConfig.protocol}`) }}
            </div>
          </div>

          <!-- API Key Selector (or Managed Keyless Channel Notice) -->
          <div>
            <div class="mb-1 text-[11px] text-slate-500 dark:text-slate-400">
              {{ t('playground.picker.key') }}
            </div>
            <div
              v-if="group?.is_managed_wallet"
              class="rounded-lg border border-teal-500/25 bg-teal-500/8 px-2.5 py-2 text-[11px] leading-relaxed text-teal-800 dark:border-teal-400/25 dark:bg-teal-500/12 dark:text-teal-200"
            >
              <div class="font-semibold">{{ group.name || t('playground.picker.managedDirectTitle') }}</div>
              <p class="mt-0.5 opacity-85">{{ group.description || t('playground.picker.managedDirectHint') }}</p>
            </div>
            <LiquidSelect
              v-else-if="groupKeys.length > 0"
              :model-value="slotConfig.apiKeyId ? String(slotConfig.apiKeyId) : ''"
              :options="keyOptions"
              :ariaLabel="t('playground.picker.key')"
              :placeholder="t('playground.picker.noKey')"
              :disabled="disabled"
              compact
              @update:model-value="onKeySelect"
            />
            <button
              v-else-if="group"
              type="button"
              class="pg-cta-btn flex w-full items-center justify-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-semibold"
              :disabled="disabled || ensuringKey"
              @click="emit('ensure-key')"
            >
              <span>{{ ensuringKey ? t('playground.picker.creatingKey') : t('playground.picker.createKeyBtn') }}</span>
            </button>
          </div>
        </div>
      </div>

      <!-- Live Group Pricing Card -->
      <div
        v-if="!isSimpleMode"
        class="rounded-xl border border-slate-200/80 bg-slate-50/80 p-3 dark:border-white/10 dark:bg-slate-950/40"
      >
        <div class="flex items-center justify-between">
          <span class="text-[11px] font-semibold text-slate-600 dark:text-slate-300">
            {{ t('playground.params.pricingCardTitle') }}
          </span>
          <span
            v-if="group"
            class="pg-tabular rounded-full bg-teal-500/12 px-2 py-0.5 font-mono text-[10.5px] font-semibold text-teal-700 dark:text-teal-300"
          >
            {{
              group.subscription_type === 'subscription'
                ? t('playground.picker.subscriptionBadge')
                : t('playground.picker.rateBadge', { rate: effectiveRate })
            }}
          </span>
        </div>

        <div v-if="unitPrices" class="pg-tabular mt-2.5 grid grid-cols-3 gap-2">
          <div class="rounded-lg bg-white/80 px-2 py-1.5 dark:bg-white/5">
            <div class="text-[10px] text-slate-400">{{ t('playground.picker.inputPrice') }}</div>
            <div class="mt-0.5 font-mono text-xs font-semibold text-slate-900 dark:text-slate-100">
              {{ formatPerMillionPrice(unitPrices.input) }}
            </div>
          </div>
          <div class="rounded-lg bg-white/80 px-2 py-1.5 dark:bg-white/5">
            <div class="text-[10px] text-slate-400">{{ t('playground.picker.outputPrice') }}</div>
            <div class="mt-0.5 font-mono text-xs font-semibold text-slate-900 dark:text-slate-100">
              {{ formatPerMillionPrice(unitPrices.output) }}
            </div>
          </div>
          <div class="rounded-lg bg-emerald-500/8 px-2 py-1.5 dark:bg-emerald-500/10">
            <div class="text-[10px] text-emerald-700 dark:text-emerald-300">
              {{ t('playground.picker.cacheReadPrice') }}
            </div>
            <div class="mt-0.5 font-mono text-xs font-semibold text-emerald-700 dark:text-emerald-300">
              {{ formatPerMillionPrice(unitPrices.cacheRead) }}
            </div>
          </div>
        </div>
        <p v-else class="mt-2 text-[11px] text-slate-400">
          {{ t('playground.params.pricingUnavailable') }}
        </p>

        <p
          v-if="group?.peak_rate_enabled"
          class="pg-tabular mt-2 text-[10.5px] text-amber-600 dark:text-amber-300"
        >
          {{
            t('playground.params.peakRateHint', {
              start: group.peak_start,
              end: group.peak_end,
              rate: group.peak_rate_multiplier,
            })
          }}
        </p>
      </div>

      <!-- System Prompt -->
      <div>
        <label class="mb-1.5 block text-xs font-medium text-slate-700 dark:text-slate-200">
          {{ t('playground.params.systemPrompt') }}
        </label>
        <textarea
          :value="params.systemPrompt"
          rows="4"
          class="w-full resize-y rounded-xl border border-slate-200 bg-white/90 px-3 py-2 text-xs leading-relaxed text-slate-800 placeholder:text-slate-400 focus:border-teal-500 focus:outline-none focus:ring-2 focus:ring-teal-500/20 dark:border-white/10 dark:bg-slate-950/60 dark:text-slate-100"
          :placeholder="t('playground.params.systemPromptPlaceholder')"
          @input="onPatch({ systemPrompt: ($event.target as HTMLTextAreaElement).value })"
        />
      </div>

      <!-- Thinking / Reasoning -->
      <div
        v-if="capabilities?.supports_thinking && capabilities.thinking_mode !== 'deepseek_reasoner'"
        class="rounded-xl border border-slate-200/80 bg-slate-50/70 p-3 dark:border-white/10 dark:bg-white/[0.03]"
      >
        <div class="flex items-center justify-between gap-2">
          <span class="text-xs font-medium text-slate-800 dark:text-slate-100">
            {{ t('playground.params.thinking') }}
          </span>
          <button
            type="button"
            role="switch"
            :aria-checked="params.thinkingEnabled"
            class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors"
            :class="params.thinkingEnabled ? 'bg-teal-500' : 'bg-slate-300 dark:bg-slate-700'"
            @click="onPatch({ thinkingEnabled: !params.thinkingEnabled })"
          >
            <span
              class="inline-block h-3.5 w-3.5 transform rounded-full bg-white shadow transition-transform"
              :class="params.thinkingEnabled ? 'translate-x-[18px]' : 'translate-x-0.5'"
            />
          </button>
        </div>

        <div v-if="params.thinkingEnabled" class="mt-3 space-y-2.5">
          <!-- Reasoning Effort Selector -->
          <div v-if="usesEffortSelector">
            <div class="mb-1 text-[11px] text-slate-500 dark:text-slate-400">
              {{ t('playground.params.reasoningEffort') }}
            </div>
            <div
              class="grid gap-1"
              :class="
                availableEffortLevels.length === 2
                  ? 'grid-cols-2'
                  : availableEffortLevels.length === 3
                    ? 'grid-cols-3'
                    : 'grid-cols-4'
              "
            >
              <button
                v-for="effort in availableEffortLevels"
                :key="effort"
                type="button"
                class="rounded-lg border px-2 py-1 text-[11px] font-medium transition-colors"
                :class="
                  activeEffortLevel === effort
                    ? 'border-teal-500 bg-teal-500/15 text-teal-700 dark:border-teal-400 dark:text-teal-300'
                    : 'border-slate-200 bg-white text-slate-600 hover:border-slate-300 dark:border-white/10 dark:bg-slate-900/60 dark:text-slate-300'
                "
                @click="onPatch({ reasoningEffort: effort })"
              >
                {{ effort }}
              </button>
            </div>
          </div>

          <!-- Thinking Budget Slider -->
          <div v-else>
            <div class="mb-1 flex items-center justify-between text-[11px]">
              <span class="text-slate-500 dark:text-slate-400">{{ t('playground.params.thinkingBudget') }}</span>
              <span class="pg-tabular font-mono font-semibold text-teal-700 dark:text-teal-300">
                {{ params.thinkingBudget.toLocaleString() }}
              </span>
            </div>
            <input
              type="range"
              min="1024"
              max="32768"
              step="1024"
              :value="params.thinkingBudget"
              class="w-full accent-teal-500"
              @input="onPatch({ thinkingBudget: Number(($event.target as HTMLInputElement).value) })"
            />
          </div>
        </div>
      </div>

      <!-- Prompt Caching -->
      <div
        v-if="capabilities?.supports_prompt_cache"
        class="rounded-xl border border-emerald-500/20 bg-emerald-500/[0.04] p-3 dark:border-emerald-400/20 dark:bg-emerald-500/[0.06]"
      >
        <div class="flex items-center justify-between gap-2">
          <span class="text-xs font-medium text-slate-800 dark:text-slate-100">
            {{ t('playground.params.promptCaching') }}
          </span>
          <button
            type="button"
            role="switch"
            :aria-checked="params.promptCachingEnabled"
            class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors"
            :class="params.promptCachingEnabled ? 'bg-emerald-500' : 'bg-slate-300 dark:bg-slate-700'"
            @click="onPatch({ promptCachingEnabled: !params.promptCachingEnabled })"
          >
            <span
              class="inline-block h-3.5 w-3.5 transform rounded-full bg-white shadow transition-transform"
              :class="params.promptCachingEnabled ? 'translate-x-[18px]' : 'translate-x-0.5'"
            />
          </button>
        </div>

        <div
          v-if="params.promptCachingEnabled && capabilities.prompt_cache_mode === 'anthropic_explicit'"
          class="mt-2.5 flex items-center justify-between gap-2"
        >
          <span class="text-[11px] text-slate-500 dark:text-slate-400">{{ t('playground.params.cacheTTL') }}</span>
          <div class="inline-flex rounded-lg border border-slate-200 bg-white p-0.5 text-[11px] dark:border-white/10 dark:bg-slate-900">
            <button
              type="button"
              class="rounded-md px-2.5 py-0.5 font-mono font-medium transition-colors"
              :class="
                params.cacheTTL === '5m'
                  ? 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300'
                  : 'text-slate-500'
              "
              @click="onPatch({ cacheTTL: '5m' })"
            >
              5m
            </button>
            <button
              type="button"
              class="rounded-md px-2.5 py-0.5 font-mono font-medium transition-colors"
              :class="
                params.cacheTTL === '1h'
                  ? 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300'
                  : 'text-slate-500'
              "
              @click="onPatch({ cacheTTL: '1h' })"
            >
              1h
            </button>
          </div>
        </div>
      </div>

      <!-- Max Tokens -->
      <div>
        <div class="mb-1 flex items-center justify-between text-xs">
          <label class="font-medium text-slate-700 dark:text-slate-200">
            {{ t('playground.params.maxTokens') }}
          </label>
          <input
            type="number"
            min="64"
            max="65536"
            step="256"
            :value="params.maxTokens"
            class="pg-tabular w-20 rounded-md border border-slate-200 bg-white px-2 py-0.5 text-right font-mono text-xs text-slate-800 dark:border-white/10 dark:bg-slate-950/60 dark:text-slate-100"
            @change="onPatch({ maxTokens: Math.max(64, Number(($event.target as HTMLInputElement).value) || 4096) })"
          />
        </div>
        <input
          type="range"
          min="256"
          max="32768"
          step="256"
          :value="Math.min(32768, params.maxTokens)"
          class="w-full accent-teal-500"
          @input="onPatch({ maxTokens: Number(($event.target as HTMLInputElement).value) })"
        />
      </div>

      <!-- Temperature & Top-P -->
      <div class="space-y-3">
        <p
          v-if="samplingLockedByThinking"
          class="rounded-lg border border-slate-200 bg-slate-100/70 px-2.5 py-1.5 text-[11px] text-slate-500 dark:border-white/10 dark:bg-white/5 dark:text-slate-400"
        >
          {{ t('playground.params.samplingDisabledHint') }}
        </p>

        <div :class="{ 'opacity-45 pointer-events-none': !temperatureAvailable }">
          <div class="mb-1 flex items-center justify-between text-xs">
            <span class="font-medium text-slate-700 dark:text-slate-200">
              {{ t('playground.params.temperature') }}
            </span>
            <span class="pg-tabular font-mono text-xs text-slate-600 dark:text-slate-300">
              {{ params.temperature !== null ? params.temperature.toFixed(2) : 'Auto' }}
            </span>
          </div>
          <input
            type="range"
            min="0"
            max="2"
            step="0.05"
            :value="params.temperature ?? 0.7"
            class="w-full accent-teal-500"
            @input="onTemperatureChange(Number(($event.target as HTMLInputElement).value))"
          />
        </div>

        <div :class="{ 'opacity-45 pointer-events-none': !topPAvailable }">
          <div class="mb-1 flex items-center justify-between text-xs">
            <span class="font-medium text-slate-700 dark:text-slate-200">
              {{ t('playground.params.topP') }}
            </span>
            <span class="pg-tabular font-mono text-xs text-slate-600 dark:text-slate-300">
              {{ params.topP !== null ? params.topP.toFixed(2) : 'Auto' }}
            </span>
          </div>
          <input
            type="range"
            min="0"
            max="1"
            step="0.05"
            :value="params.topP ?? 1"
            class="w-full accent-teal-500"
            @input="onTopPChange(Number(($event.target as HTMLInputElement).value))"
          />
        </div>

        <p
          v-if="capabilities?.forbid_temp_and_top_p_together && !samplingLockedByThinking"
          class="text-[10.5px] text-slate-400"
        >
          {{ t('playground.params.tempTopPMutexHint') }}
        </p>
      </div>
    </div>

    <!-- Footer Reset -->
    <div class="border-t border-slate-200/75 px-4 py-2.5 dark:border-white/10">
      <button
        type="button"
        class="w-full rounded-lg border border-slate-200 py-1.5 text-xs font-medium text-slate-600 transition-colors hover:bg-slate-100 dark:border-white/10 dark:text-slate-300 dark:hover:bg-white/5"
        @click="emit('reset')"
      >
        {{ t('playground.params.resetDefaults') }}
      </button>
    </div>
  </aside>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import LiquidSelect, { type LiquidSelectOption } from '@/features/studio-ui/LiquidSelect.vue'
import {
  formatPerMillionPrice,
  resolveEffectiveRateMultiplier,
  resolveModelUnitPrices,
} from '../pricing'
import { resolveGeminiThinkingLevel } from '../protocols'
import type {
  PlaygroundCatalogGroup,
  PlaygroundCatalogModel,
  PlaygroundKeySummary,
  PlaygroundParams,
  PlaygroundProtocol,
  PlaygroundReasoningEffort,
  PlaygroundSlotConfig,
} from '../types'

const props = defineProps<{
  params: PlaygroundParams
  slotConfig: PlaygroundSlotConfig
  group: PlaygroundCatalogGroup | null
  model: PlaygroundCatalogModel | null
  groupKeys: PlaygroundKeySummary[]
  disabled?: boolean
  ensuringKey?: boolean
  compareMode?: boolean
  activeParamSlot?: 'A' | 'B'
  isSimpleMode?: boolean
}>()

const emit = defineEmits<{
  patch: [patch: Partial<PlaygroundParams>]
  'update-protocol': [protocol: PlaygroundProtocol]
  'update-key': [keyId: number]
  'ensure-key': []
  reset: []
  close: []
  'update-param-slot': [slot: 'A' | 'B']
}>()

const { t } = useI18n()

const effortLevels: readonly PlaygroundReasoningEffort[] = ['low', 'medium', 'high', 'xhigh']

const capabilities = computed(() => props.model?.capabilities ?? null)
const effectiveRate = computed(() => resolveEffectiveRateMultiplier(props.group))
const unitPrices = computed(() => resolveModelUnitPrices(props.group, props.model))

const protocolOptions = computed<LiquidSelectOption[]>(() => {
  const protos = props.model?.supported_protocols ?? []
  return protos.map((p) => ({
    value: p,
    label: t(`playground.protocols.${p}`),
  }))
})

const keyOptions = computed<LiquidSelectOption[]>(() =>
  props.groupKeys.map((k) => ({
    value: String(k.id),
    label: k.name,
    meta: k.has_ip_restriction
      ? `${k.masked_key} · ${t('playground.picker.ipRestricted')}`
      : k.masked_key,
    disabled: k.status !== 'active',
  }))
)

function onKeySelect(val: string) {
  const id = Number(val)
  if (Number.isFinite(id) && id > 0) {
    emit('update-key', id)
  }
}

const availableEffortLevels = computed<readonly PlaygroundReasoningEffort[]>(() => {
  if (capabilities.value?.thinking_mode === 'gemini_level') {
    const rawSupported = capabilities.value.supported_thinking_levels ?? []
    const valid = effortLevels.filter((lv) =>
      rawSupported.some((item) => item.trim().toLowerCase() === lv)
    )
    if (valid.length > 0) {
      return valid
    }
    const lowerName = (props.model?.name ?? '').trim().toLowerCase().replace(/^models\//, '')
    const supportsMedium =
      lowerName.includes('flash') ||
      lowerName.startsWith('gemini-3.1-pro') ||
      lowerName === 'gemini-4-carbon'
    return supportsMedium ? (['low', 'medium', 'high'] as const) : (['low', 'high'] as const)
  }
  return effortLevels
})

const activeEffortLevel = computed<PlaygroundReasoningEffort>(() => {
  const current = props.params.reasoningEffort
  if (availableEffortLevels.value.includes(current)) {
    return current
  }
  if (capabilities.value?.thinking_mode === 'gemini_level') {
    const resolved = resolveGeminiThinkingLevel(
      props.model?.name ?? '',
      current,
      capabilities.value.supported_thinking_levels
    ).toLowerCase()
    if (availableEffortLevels.value.includes(resolved as PlaygroundReasoningEffort)) {
      return resolved as PlaygroundReasoningEffort
    }
  }
  return availableEffortLevels.value[availableEffortLevels.value.length - 1] ?? 'high'
})

const usesEffortSelector = computed(() => {
  const mode = capabilities.value?.thinking_mode
  return mode === 'openai_effort' || mode === 'anthropic_adaptive' || mode === 'gemini_level'
})

const samplingLockedByThinking = computed(() =>
  Boolean(
    props.params.thinkingEnabled &&
      capabilities.value?.supports_thinking &&
      capabilities.value?.forbid_sampling_when_thinking
  )
)

const temperatureAvailable = computed(
  () => Boolean(capabilities.value?.allows_temperature ?? true) && !samplingLockedByThinking.value
)

const topPAvailable = computed(
  () => Boolean(capabilities.value?.allows_top_p ?? true) && !samplingLockedByThinking.value
)

function onPatch(patch: Partial<PlaygroundParams>) {
  emit('patch', patch)
}

function onTemperatureChange(value: number) {
  if (capabilities.value?.forbid_temp_and_top_p_together) {
    emit('patch', { temperature: value, topP: null })
  } else {
    emit('patch', { temperature: value })
  }
}

function onTopPChange(value: number) {
  if (capabilities.value?.forbid_temp_and_top_p_together) {
    emit('patch', { topP: value, temperature: null })
  } else {
    emit('patch', { topP: value })
  }
}
</script>
