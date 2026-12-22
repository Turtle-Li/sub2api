<template>
  <article
    class="flex flex-col justify-between rounded-2xl border border-gray-200/80 bg-white p-5 shadow-card transition-all duration-200 hover:border-gray-300 dark:border-white/10 dark:bg-dark-800/60 dark:hover:border-white/20"
    data-testid="plaza-bundle-card"
  >
    <div>
      <!-- Header: Name + Exclusive + Leaf Billing Policy (never displays bundle's own rate_multiplier) -->
      <div class="flex flex-wrap items-start justify-between gap-2">
        <div class="min-w-0">
          <div class="flex flex-wrap items-center gap-2">
            <h3 class="text-base font-semibold tracking-tight text-gray-900 dark:text-white">
              {{ bundle.name }}
            </h3>
            <span
              v-if="bundle.is_exclusive"
              class="inline-flex items-center rounded-md bg-purple-50 px-2 py-0.5 text-[11px] font-medium text-purple-600 dark:bg-purple-900/25 dark:text-purple-300"
            >
              {{ t('modelPlazaMedia.badges.exclusive') }}
            </span>
          </div>
          <p v-if="bundle.description" class="mt-1 text-xs leading-relaxed text-gray-500 dark:text-zinc-400">
            {{ bundle.description }}
          </p>
        </div>

        <span
          class="shrink-0 rounded-full border border-indigo-200 bg-indigo-50 px-2.5 py-0.5 text-[11px] font-medium text-indigo-700 dark:border-indigo-400/30 dark:bg-indigo-500/15 dark:text-indigo-200"
          data-testid="bundle-leaf-billing-badge"
        >
          {{ t('modelPlazaMedia.badges.leafBilling') }}
        </span>
      </div>

      <!-- Capability Slots -> Leaf Group References -->
      <div class="mt-4 space-y-2.5">
        <div
          v-for="slot in bundle.slots"
          :key="`${slot.capability}-${slot.endpoint}-${slot.leaf_group_id}`"
          class="rounded-xl border border-gray-100 bg-gray-50/75 p-3 dark:border-white/[0.07] dark:bg-black/25"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-2">
              <span
                class="inline-flex items-center rounded-md px-2 py-0.5 text-[11px] font-semibold"
                :class="capabilityBadgeClass(slot.capability)"
              >
                {{ capabilityLabel(slot.capability) }}
              </span>
              <span class="text-xs font-medium text-gray-800 dark:text-zinc-200">
                {{ slot.leaf_group_name || `#${slot.leaf_group_id}` }}
              </span>
              <span class="font-mono text-[11px] tabular-nums text-gray-500 dark:text-zinc-400">
                {{ t('modelPlazaMedia.bundle.slotCount', { count: slot.model_count }) }}
              </span>
            </div>

            <button
              v-if="canJumpToLeaf(slot)"
              type="button"
              class="inline-flex items-center gap-1 rounded-full border border-gray-200 bg-white px-2.5 py-0.5 text-[11px] font-medium text-gray-700 transition-colors hover:border-gray-300 hover:text-gray-900 dark:border-white/15 dark:bg-white/[0.06] dark:text-zinc-200 dark:hover:border-white/30"
              :data-testid="`bundle-slot-jump-${slot.leaf_group_id}`"
              @click="emit('jump-leaf', slot)"
            >
              {{ t('modelPlazaMedia.bundle.jumpToLeaf') }} →
            </button>
            <span
              v-else-if="slot.leaf_kind === 'chat'"
              class="text-[11px] text-gray-400 dark:text-zinc-500"
            >
              {{ t('modelPlazaMedia.bundle.chatLeafHint') }}
            </span>
          </div>

          <div v-if="slot.model_preview.length > 0" class="mt-2 flex flex-wrap gap-1.5">
            <span
              v-for="modelId in slot.model_preview"
              :key="modelId"
              class="rounded-md bg-white px-2 py-0.5 font-mono text-[11px] text-gray-600 ring-1 ring-inset ring-gray-200/80 dark:bg-white/[0.04] dark:text-zinc-300 dark:ring-white/10"
            >
              {{ modelId }}
            </span>
          </div>
        </div>
      </div>
    </div>
  </article>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { MediaPlazaBundle, MediaPlazaBundleSlot } from '@/api/modelPlazaMedia'

const props = defineProps<{
  bundle: MediaPlazaBundle
  visibleMediaGroupIds: Set<number>
  visibleChatGroupIds: Set<number>
}>()

const emit = defineEmits<{
  'jump-leaf': [slot: MediaPlazaBundleSlot]
}>()

const { t } = useI18n()

function canJumpToLeaf(slot: MediaPlazaBundleSlot): boolean {
  if (
    slot.leaf_kind === 'image' ||
    slot.leaf_kind === 'video' ||
    slot.leaf_kind === 'digital_human' ||
    slot.leaf_kind === 'tts'
  ) {
    return props.visibleMediaGroupIds.has(slot.leaf_group_id)
  }
  if (slot.leaf_kind === 'chat') {
    return props.visibleChatGroupIds.has(slot.leaf_group_id)
  }
  return false
}

function capabilityLabel(capability: string): string {
  switch (capability) {
    case 'image':
      return t('modelPlazaMedia.kinds.image')
    case 'video':
      return t('modelPlazaMedia.kinds.video')
    case 'digital_human':
      return t('modelPlazaMedia.kinds.digital_human')
    case 'tts':
      return t('modelPlazaMedia.kinds.tts')
    case 'stt':
      return t('modelPlazaMedia.kinds.stt')
    default:
      return t('modelPlazaMedia.kinds.chat')
  }
}

function capabilityBadgeClass(capability: string): string {
  switch (capability) {
    case 'image':
      return 'bg-sky-50 text-sky-700 dark:bg-sky-500/15 dark:text-sky-300'
    case 'video':
      return 'bg-violet-50 text-violet-700 dark:bg-violet-500/15 dark:text-violet-300'
    case 'digital_human':
      return 'bg-teal-50 text-teal-700 dark:bg-teal-500/15 dark:text-teal-300'
    case 'tts':
      return 'bg-amber-50 text-amber-700 dark:bg-amber-500/15 dark:text-amber-300'
    default:
      return 'bg-emerald-50 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300'
  }
}
</script>
