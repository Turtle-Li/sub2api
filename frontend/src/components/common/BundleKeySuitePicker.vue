<template>
  <div v-if="bundleGroups.length > 0 || selectedBundle" class="space-y-3">
    <!-- Recommended All-in-One Suites cards (create mode or when bundles exist) -->
    <div
      v-if="showCards && bundleGroups.length > 0"
      class="space-y-2.5 rounded-xl border border-primary-200/80 bg-primary-50/40 p-3.5 dark:border-primary-800/60 dark:bg-primary-950/20"
    >
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2">
          <span class="rounded-full bg-primary-600 px-2 py-0.5 text-[10px] font-semibold text-white">
            {{ t('admin.bundles.userKey.suiteBadge') }}
          </span>
          <span class="text-xs font-semibold text-gray-900 dark:text-white">
            {{ t('admin.bundles.userKey.recommendedSuitesTitle') }}
          </span>
        </div>
      </div>

      <p class="text-[11px] leading-relaxed text-gray-600 dark:text-gray-400">
        {{ t('admin.bundles.userKey.recommendedSuitesHint') }}
      </p>

      <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
        <button
          v-for="suite in bundleGroups"
          :key="suite.id"
          type="button"
          @click="emit('select-group', suite.id)"
          :class="[
            'flex flex-col items-start gap-1.5 rounded-xl border p-3 text-left transition-all',
            selectedGroupId === suite.id
              ? 'border-primary-500 bg-white ring-2 ring-primary-500/20 dark:border-primary-400 dark:bg-dark-800'
              : 'border-gray-200 bg-white/80 hover:border-primary-300 dark:border-dark-700 dark:bg-dark-800/80 dark:hover:border-primary-600'
          ]"
        >
          <div class="flex w-full items-center justify-between gap-2">
            <span class="truncate text-xs font-semibold text-gray-900 dark:text-white">
              {{ suite.name }}
            </span>
            <span
              v-if="selectedGroupId === suite.id"
              class="shrink-0 rounded-full bg-primary-600 px-1.5 py-0.5 text-[10px] font-bold text-white"
            >
              ✓
            </span>
          </div>
          <p v-if="suite.description" class="line-clamp-2 text-[11px] text-gray-500 dark:text-gray-400">
            {{ suite.description }}
          </p>
          <div class="flex flex-wrap gap-1 pt-0.5">
            <span
              v-for="cap in suite.bundle_capabilities || []"
              :key="cap"
              :class="[
                'inline-flex items-center rounded px-1.5 py-0.5 text-[10px] font-medium ring-1 ring-inset',
                capabilityBadgeClass(cap)
              ]"
            >
              {{ t(`admin.bundles.capabilities.${cap}`) }}
            </span>
          </div>
        </button>
      </div>
    </div>

    <!-- Optional capability scope restriction when a bundle group is currently selected -->
    <div
      v-if="selectedBundle && declaredCapabilities.length > 0"
      class="space-y-2.5 rounded-xl border border-gray-200 bg-gray-50/80 p-3.5 dark:border-dark-700 dark:bg-dark-800/70"
    >
      <div class="flex flex-wrap items-center justify-between gap-2">
        <span class="text-xs font-semibold text-gray-800 dark:text-gray-200">
          {{ t('admin.bundles.userKey.capabilityScopeTitle') }}
        </span>
        <span class="text-[11px] text-gray-500 dark:text-gray-400">
          {{
            restrictEnabled
              ? t('admin.bundles.userKey.capabilityScopeSelected', {
                  caps: selectedCapabilities
                    .map((c) => t(`admin.bundles.capabilities.${c}`))
                    .join(' · '),
                })
              : t('admin.bundles.userKey.allInherited')
          }}
        </span>
      </div>

      <div class="flex flex-col gap-1.5 text-xs text-gray-700 dark:text-gray-300">
        <label class="inline-flex cursor-pointer items-center gap-2">
          <input
            type="radio"
            :checked="!restrictEnabled"
            class="text-primary-600"
            @change="setRestrictMode(false)"
          />
          <span>{{ t('admin.bundles.userKey.capabilityScopeInherit') }}</span>
        </label>
        <label class="inline-flex cursor-pointer items-center gap-2">
          <input
            type="radio"
            :checked="restrictEnabled"
            class="text-primary-600"
            @change="setRestrictMode(true)"
          />
          <span>{{ t('admin.bundles.userKey.capabilityScopeCustom') }}</span>
        </label>
      </div>

      <div v-if="restrictEnabled" class="flex flex-wrap gap-2 pt-1">
        <label
          v-for="cap in declaredCapabilities"
          :key="cap"
          :class="[
            'inline-flex cursor-pointer items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors',
            selectedCapabilities.includes(cap)
              ? 'border-primary-500 bg-primary-50 text-primary-700 dark:border-primary-400 dark:bg-primary-900/20 dark:text-primary-300'
              : 'border-gray-200 bg-white text-gray-500 dark:border-dark-600 dark:bg-dark-900 dark:text-gray-400'
          ]"
        >
          <input
            type="checkbox"
            :checked="selectedCapabilities.includes(cap)"
            class="rounded border-gray-300 text-primary-600"
            @change="toggleCapability(cap)"
          />
          <span>{{ t(`admin.bundles.capabilities.${cap}`) }}</span>
        </label>
      </div>

      <p
        v-if="isTeam"
        class="rounded-lg bg-amber-50 px-2.5 py-1.5 text-[11px] text-amber-800 dark:bg-amber-950/40 dark:text-amber-300"
      >
        {{ t('admin.bundles.userKey.teamSyncHint') }}
      </p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  capabilityBadgeClass,
  normalizeKeyCapabilitiesPayload,
} from '@/utils/bundleCapabilities'

export interface BundleSuiteOption {
  id: number
  name: string
  description?: string | null
  is_bundle?: boolean
  bundle_capabilities?: string[]
}

interface Props {
  groups: BundleSuiteOption[]
  selectedGroupId: number | null
  modelValue: string[]
  showCards?: boolean
  isTeam?: boolean
}

const props = withDefaults(defineProps<Props>(), {
  showCards: true,
  isTeam: false,
})

const emit = defineEmits<{
  (e: 'select-group', groupId: number): void
  (e: 'update:modelValue', capabilities: string[]): void
  (e: 'user-change', capabilities: string[]): void
}>()

const { t } = useI18n()

const bundleGroups = computed(() => props.groups.filter((g) => g.is_bundle === true))
const selectedBundle = computed(() =>
  bundleGroups.value.find((g) => g.id === props.selectedGroupId) ?? null
)
const declaredCapabilities = computed(() => selectedBundle.value?.bundle_capabilities ?? [])

const restrictEnabled = ref(false)
const selectedCapabilities = ref<string[]>([])

watch(
  () => [props.selectedGroupId, props.modelValue, declaredCapabilities.value] as const,
  ([groupId, value, declared], prev) => {
    const prevGroupId = prev?.[0]
    if (prevGroupId !== undefined && groupId !== prevGroupId) {
      restrictEnabled.value = false
      selectedCapabilities.value = []
      if (value.length > 0) {
        emit('update:modelValue', [])
      }
      return
    }
    if (declared.length === 0) {
      return
    }
    const valid = (value || []).filter((c) => declared.includes(c))
    if (valid.length > 0 && valid.length < declared.length) {
      restrictEnabled.value = true
      selectedCapabilities.value = valid
    } else if (value.length === 0 && !restrictEnabled.value) {
      selectedCapabilities.value = []
    }
  },
  { immediate: true }
)

function setRestrictMode(restricted: boolean) {
  restrictEnabled.value = restricted
  if (!restricted) {
    selectedCapabilities.value = []
    emit('update:modelValue', [])
    emit('user-change', [])
    return
  }
  const next =
    selectedCapabilities.value.length > 0
      ? [...selectedCapabilities.value]
      : [...declaredCapabilities.value]
  selectedCapabilities.value = next
  const payload = normalizeKeyCapabilitiesPayload(declaredCapabilities.value, next, true)
  emit('update:modelValue', payload)
  emit('user-change', payload)
}

function toggleCapability(cap: string) {
  const exists = selectedCapabilities.value.includes(cap)
  const next = exists
    ? selectedCapabilities.value.filter((c) => c !== cap)
    : [...selectedCapabilities.value, cap]
  if (next.length === 0) {
    // Prevent empty selection from silently leaving invalid state; switch back to full inherit.
    setRestrictMode(false)
    return
  }
  selectedCapabilities.value = next
  const payload = normalizeKeyCapabilitiesPayload(declaredCapabilities.value, next, true)
  emit('update:modelValue', payload)
  emit('user-change', payload)
}
</script>
