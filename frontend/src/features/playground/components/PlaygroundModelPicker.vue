<template>
  <div class="flex min-w-0 flex-1 items-center gap-2">
    <span
      v-if="slotLabel"
      class="inline-flex h-7 shrink-0 items-center rounded-lg px-2 text-[11px] font-bold tracking-wide"
      :class="
        slot === 'A'
          ? 'bg-teal-500/15 text-teal-700 dark:bg-teal-400/15 dark:text-teal-300'
          : 'bg-indigo-500/15 text-indigo-700 dark:bg-indigo-400/15 dark:text-indigo-300'
      "
    >
      {{ slotLabel }}
    </span>

    <!-- Platform / Group Selector -->
    <div :class="compactGrid ? 'min-w-0 flex-[1.35]' : 'w-[168px] shrink-0 sm:w-[192px]'">
      <LiquidSelect
        :model-value="slotConfig.groupId ? String(slotConfig.groupId) : ''"
        :options="groupOptions"
        :ariaLabel="isDirectOnly ? t('playground.picker.platform') : t('playground.picker.group')"
        :placeholder="isDirectOnly ? t('playground.picker.selectPlatform') : t('playground.picker.selectGroup')"
        :disabled="disabled || groupOptions.length === 0"
        compact
        @update:model-value="onGroupChange"
      />
    </div>

    <!-- Model Selector -->
    <div :class="compactGrid ? 'min-w-0 flex-1' : 'min-w-[180px] max-w-[260px] flex-1'">
      <LiquidSelect
        :model-value="slotConfig.modelName"
        :options="modelOptions"
        :ariaLabel="t('playground.picker.model')"
        :placeholder="t('playground.picker.selectModel')"
        :disabled="disabled || modelOptions.length === 0"
        compact
        @update:model-value="onModelChange"
      />
    </div>

    <!-- Keyless direct API channel badge (shown in Arena headers; left rail shows dedicated strip below) -->
    <span
      v-if="activeGroup?.is_managed_wallet && (!compactGrid || slotLabel)"
      class="hidden shrink-0 items-center whitespace-nowrap rounded-md border border-teal-500/30 bg-teal-500/10 px-1.5 py-0.5 text-[10.5px] font-semibold text-teal-700 dark:text-teal-300 sm:inline-flex"
      :title="activeGroup.description || t('playground.picker.managedDirectHint')"
      data-testid="playground-managed-wallet-badge"
    >
      {{ t('playground.picker.apiDirectBadge') }}
    </span>

    <!-- Only show one-click enable CTA when the selected ordinary group has no active key yet -->
    <button
      v-else-if="activeGroup && !activeGroup.is_managed_wallet && groupKeys.length === 0"
      type="button"
      class="pg-cta-btn inline-flex h-8 shrink-0 items-center gap-1 whitespace-nowrap rounded-lg px-2.5 text-xs font-semibold"
      :disabled="disabled || ensuringKey"
      @click="emit('ensure-key')"
    >
      <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2">
        <path stroke-linecap="round" stroke-linejoin="round" d="M12 4v16m8-8H4" />
      </svg>
      <span>{{ ensuringKey ? t('playground.picker.creatingKey') : t('playground.picker.createKeyBtn') }}</span>
    </button>

    <span
      v-if="activeGroup?.claude_code_only"
      class="hidden shrink-0 items-center whitespace-nowrap rounded-md border border-amber-500/30 bg-amber-500/10 px-1.5 py-0.5 text-[10.5px] font-medium text-amber-700 dark:text-amber-300 sm:inline-flex"
      :title="t('playground.picker.claudeCodeOnlyHint')"
    >
      CLI-Only
    </span>

    <slot name="trailing" />
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import LiquidSelect, { type LiquidSelectOption } from '@/features/studio-ui/LiquidSelect.vue'
import { resolveEffectiveRateMultiplier } from '../pricing'
import {
  isManagedWalletGroupId,
  type PlaygroundCatalogGroup,
  type PlaygroundKeySummary,
  type PlaygroundSlotConfig,
} from '../types'

const props = defineProps<{
  slot: 'A' | 'B'
  slotLabel?: string
  compactGrid?: boolean
  slotConfig: PlaygroundSlotConfig
  groups: PlaygroundCatalogGroup[]
  groupKeys: PlaygroundKeySummary[]
  disabled?: boolean
  ensuringKey?: boolean
}>()

const emit = defineEmits<{
  'update-group': [groupId: number]
  'update-model': [modelName: string]
  'ensure-key': []
}>()

const { t } = useI18n()

const activeGroup = computed(
  () => props.groups.find((g) => g.id === props.slotConfig.groupId) ?? null
)

const isDirectOnly = computed(
  () => props.groups.length > 0 && props.groups.every((g) => Boolean(g.is_managed_wallet))
)

const groupOptions = computed<LiquidSelectOption[]>(() =>
  props.groups.map((g) => {
    const rate = resolveEffectiveRateMultiplier(g)
    const meta = g.is_managed_wallet
      ? `${t('playground.picker.apiDirectBadge')} · ${rate}x`
      : g.subscription_type === 'subscription'
        ? t('playground.picker.subscriptionBadge')
        : `${rate}x`
    return {
      value: String(g.id),
      label: g.name,
      meta,
    }
  })
)

const modelOptions = computed<LiquidSelectOption[]>(() => {
  if (!activeGroup.value) return []
  return activeGroup.value.models.map((m) => {
    const tags: string[] = []
    if (m.recommended) tags.push('★')
    if (m.capabilities.supports_thinking) tags.push('Think')
    if (m.capabilities.is_coding_featured) tags.push('Code')
    return {
      value: m.name,
      label: m.name,
      meta: tags.join(' · ') || m.platform,
    }
  })
})

function onGroupChange(val: string) {
  const id = Number(val)
  if (Number.isFinite(id) && (id > 0 || isManagedWalletGroupId(id))) {
    emit('update-group', id)
  }
}

function onModelChange(val: string) {
  if (val) emit('update-model', val)
}
</script>
