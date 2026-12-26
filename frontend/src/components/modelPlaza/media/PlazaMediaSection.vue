<template>
  <section
    v-if="hasContent"
    class="mt-8 space-y-6 border-t border-gray-200/80 pt-7 dark:border-white/10"
    data-testid="plaza-media-section"
  >
    <!-- Header + Capability Filter Chips -->
    <div class="flex flex-wrap items-end justify-between gap-4">
      <div>
        <h2 class="text-xl font-bold tracking-tight text-gray-900 dark:text-white">
          {{ t('modelPlazaMedia.sectionTitle') }}
        </h2>
        <p class="mt-1 text-xs text-gray-500 dark:text-zinc-400">
          {{ t('modelPlazaMedia.sectionSubtitle') }}
        </p>
      </div>

      <div class="flex flex-wrap items-center gap-1.5" role="tablist">
        <button
          v-for="chip in filterChips"
          :key="chip.key"
          type="button"
          class="rounded-full border px-3 py-1 text-xs font-medium transition-colors"
          :class="
            activeFilter === chip.key
              ? 'border-gray-900 bg-gray-900 text-white dark:border-white dark:bg-white dark:text-zinc-950'
              : 'border-gray-200 bg-white text-gray-600 hover:border-gray-300 hover:text-gray-900 dark:border-white/10 dark:bg-white/[0.04] dark:text-zinc-300 dark:hover:border-white/25'
          "
          :data-testid="`media-filter-${chip.key}`"
          @click="selectFilter(chip.key)"
        >
          {{ chip.label }}
        </button>
      </div>
    </div>

    <!-- Published Bundle Cards (leaf-billed reference suites; no duplicated price cards) -->
    <div v-if="showBundles && filteredBundles.length > 0" class="space-y-3">
      <div>
        <h3 class="text-sm font-semibold text-gray-900 dark:text-white">
          {{ t('modelPlazaMedia.bundle.sectionTitle') }}
        </h3>
        <p class="mt-0.5 text-xs text-gray-500 dark:text-zinc-400">
          {{ t('modelPlazaMedia.bundle.sectionDesc') }}
        </p>
      </div>
      <div class="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <PlazaBundleCard
          v-for="bundle in filteredBundles"
          :key="bundle.id"
          :bundle="bundle"
          :visible-media-group-ids="visibleMediaGroupIds"
          :visible-chat-group-ids="visibleChatGroupIdSet"
          @jump-leaf="handleJumpLeaf"
        />
      </div>
    </div>

    <!-- Media Leaf Groups (image / video / tts) — NO Channel Monitor availability badges -->
    <div v-if="showMediaGroups && filteredGroups.length > 0" class="space-y-5">
      <section
        v-for="group in filteredGroups"
        :id="`plaza-media-group-${group.id}`"
        :key="group.id"
        class="scroll-mt-20 overflow-hidden rounded-2xl border border-gray-200/80 bg-white shadow-card dark:border-white/10 dark:bg-dark-800/50"
        :data-testid="`plaza-media-group-${group.id}`"
      >
        <header class="border-b border-gray-100 px-5 py-4 dark:border-white/[0.07]">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-2">
              <span
                class="inline-flex items-center rounded-md px-2 py-0.5 text-xs font-semibold"
                :class="kindBadgeClass(group.kind)"
              >
                {{ kindLabel(group.kind) }}
              </span>
              <h3 class="text-base font-semibold text-gray-900 dark:text-white">
                {{ group.name }}
              </h3>
              <span
                v-if="group.is_exclusive"
                class="inline-flex items-center rounded-md bg-purple-50 px-2 py-0.5 text-[11px] font-medium text-purple-600 dark:bg-purple-900/25 dark:text-purple-300"
              >
                {{ t('modelPlazaMedia.badges.exclusive') }}
              </span>
              <span
                v-if="group.via_bundle_only"
                class="inline-flex items-center rounded-md bg-indigo-50 px-2 py-0.5 text-[11px] font-medium text-indigo-600 dark:bg-indigo-900/25 dark:text-indigo-300"
                data-testid="via-bundle-only-badge"
              >
                {{ t('modelPlazaMedia.badges.viaBundleOnly') }}
              </span>
            </div>

            <div class="flex items-center gap-2 text-xs">
              <span class="rounded-full border border-gray-200 bg-gray-50 px-2.5 py-0.5 font-mono font-medium tabular-nums text-gray-700 dark:border-white/12 dark:bg-white/[0.05] dark:text-zinc-200">
                {{ rateSourceLabel(group) }} · {{ formatRate(group.rate.effective) }}x
              </span>
            </div>
          </div>
          <p v-if="group.description" class="mt-1.5 text-xs text-gray-500 dark:text-zinc-400">
            {{ group.description }}
          </p>
        </header>

        <div class="grid grid-cols-1 gap-4 p-5 md:grid-cols-2 xl:grid-cols-3">
          <article
            v-for="model in group.models"
            :key="`${group.id}-${model.id}`"
            class="flex flex-col rounded-xl border p-4 transition-colors"
            :class="modelCardClass(model)"
            :data-availability="modelAvailability(model)"
            data-testid="plaza-media-model-card"
          >
            <div class="flex-1 space-y-3">
              <div class="flex items-start justify-between gap-2">
                <div class="min-w-0">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <h4 class="truncate text-sm font-semibold text-gray-900 dark:text-white" :title="model.label">
                      {{ model.label }}
                    </h4>
                    <span
                      v-if="model.recommended"
                      class="inline-flex shrink-0 items-center rounded-md bg-teal-50 px-2 py-0.5 text-[11px] font-semibold text-teal-700 dark:bg-teal-500/20 dark:text-teal-200"
                      data-testid="plaza-model-recommended-badge"
                    >
                      {{ t('modelPlazaMedia.badges.recommended') }}
                    </span>
                    <span
                      v-if="modelAvailability(model) !== 'available'"
                      class="inline-flex shrink-0 items-center rounded-md px-2 py-0.5 text-[11px] font-medium"
                      :class="statusBadgeClass(model)"
                      data-testid="plaza-model-status-badge"
                    >
                      {{ statusLabel(model) }}
                    </span>
                  </div>
                  <p class="mt-0.5 truncate font-mono text-[11px] text-gray-400 dark:text-zinc-500" :title="model.id">
                    {{ model.id }}
                  </p>
                  <p v-if="model.best_for" :title="model.best_for" class="mt-1 break-words text-xs text-gray-500 dark:text-zinc-400">
                    {{ model.best_for }}
                  </p>
                </div>
                <button
                  v-if="modelAvailability(model) !== 'delisted'"
                  type="button"
                  class="shrink-0 rounded-full border border-gray-200 px-2.5 py-0.5 text-[11px] font-medium text-gray-600 transition-colors hover:border-gray-300 hover:text-gray-900 disabled:cursor-not-allowed disabled:opacity-50 dark:border-white/12 dark:text-zinc-300 dark:hover:border-white/25 dark:hover:text-white"
                  :disabled="modelAvailability(model) === 'temporarily_unavailable'"
                  @click="copyModelId(model.id)"
                >
                  {{ copiedId === model.id ? t('modelPlazaMedia.copied') : t('modelPlazaMedia.copyId') }}
                </button>
              </div>

              <p
                v-if="modelAvailability(model) === 'temporarily_unavailable'"
                class="rounded-lg border border-amber-200/70 bg-amber-50/70 px-2.5 py-1.5 text-xs text-amber-800 dark:border-amber-500/25 dark:bg-amber-500/10 dark:text-amber-200"
                data-testid="plaza-model-maintenance-hint"
              >
                {{ t('modelPlazaMedia.status.temporarilyUnavailableHint') }}
              </p>

              <div
                v-if="modelAvailability(model) === 'delisted'"
                class="space-y-2 rounded-lg border border-gray-200/80 bg-gray-100/80 px-3 py-2.5 text-xs text-gray-600 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-zinc-300"
                data-testid="plaza-model-delisted-notice"
              >
                <p>{{ t('modelPlazaMedia.status.delistedHint') }}</p>
                <div
                  v-if="model.replacement_model"
                  class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-primary-200/80 bg-white/90 px-2.5 py-1.5 text-primary-700 dark:border-primary-500/30 dark:bg-dark-900/60 dark:text-primary-300"
                  data-testid="plaza-model-replacement"
                >
                  <span class="font-medium">
                    {{ t('modelPlazaMedia.status.recommendedReplacement', { model: model.replacement_model }) }}
                  </span>
                  <button
                    type="button"
                    class="shrink-0 rounded-full border border-primary-200 px-2 py-0.5 text-[11px] font-medium transition-colors hover:border-primary-400 hover:text-primary-900 dark:border-primary-500/40 dark:hover:text-white"
                    data-testid="copy-replacement-model-btn"
                    @click="copyModelId(model.replacement_model)"
                  >
                    {{
                      copiedId === model.replacement_model
                        ? t('modelPlazaMedia.copied')
                        : t('modelPlazaMedia.status.copyReplacement')
                    }}
                  </button>
                </div>
              </div>
            </div>

            <PlazaMediaPriceCell
              v-if="modelAvailability(model) !== 'delisted' && hasDisplayPricing(model.pricing)"
              class="mt-3"
              :pricing="model.pricing!"
              :example="modelAvailability(model) === 'available' ? model.example : undefined"
              :official="model.official"
            />

            <!-- Capability Limits Footer -->
            <div
              v-if="model.limits"
              class="mt-3 flex flex-wrap items-center gap-1.5 border-t border-gray-100 pt-2.5 text-[11px] text-gray-500 dark:border-white/[0.06] dark:text-zinc-400"
            >
              <span
                v-if="model.limits.min_seconds && model.limits.max_seconds"
                class="rounded bg-gray-100 px-1.5 py-0.5 font-mono tabular-nums dark:bg-white/[0.06]"
              >
                {{ t('modelPlazaMedia.limits.duration', { min: model.limits.min_seconds, max: model.limits.max_seconds }) }}
              </span>
              <span
                v-if="model.limits.supports_plate_video"
                class="rounded bg-teal-50 px-1.5 py-0.5 font-medium text-teal-700 dark:bg-teal-500/15 dark:text-teal-200"
                data-testid="plaza-limit-plate-video"
              >
                {{ isStylizedVideoOnlyModel(model.id) ? t('modelPlazaMedia.limits.animatedPlateVideo') : t('modelPlazaMedia.limits.plateVideo') }}
              </span>
              <span
                v-if="model.limits.supports_portrait_image"
                class="rounded bg-sky-50 px-1.5 py-0.5 font-medium text-sky-700 dark:bg-sky-500/15 dark:text-sky-200"
                data-testid="plaza-limit-portrait-image"
              >
                {{ model.limits.supports_plate_video ? t('modelPlazaMedia.limits.portraitImage') : t('modelCatalog.video.inputPortraitOnly') }}
              </span>
              <span
                v-else-if="model.limits.supports_plate_video && !model.limits.supports_portrait_image"
                class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-white/[0.06]"
                data-testid="plaza-limit-plate-only"
              >
                {{ t('modelPlazaMedia.limits.plateOnly') }}
              </span>
              <span
                v-if="model.limits.sizes?.length"
                class="rounded bg-gray-100 px-1.5 py-0.5 font-mono tabular-nums dark:bg-white/[0.06]"
              >
                {{ t('modelPlazaMedia.limits.framingSizes', { sizes: model.limits.sizes.join(' / ') }) }}
              </span>
              <span
                v-if="model.limits.max_reference_images"
                class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-white/[0.06]"
              >
                {{ t('modelPlazaMedia.limits.maxRefImages', { n: model.limits.max_reference_images }) }}
              </span>
              <span
                v-if="model.limits.char_counting_rule === 'qwen_han2_no_ssml'"
                class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-white/[0.06]"
              >
                {{ t('modelPlazaMedia.limits.qwenHanRule') }}
              </span>
              <span
                v-else-if="model.limits.char_counting_rule === 'unicode_rune'"
                class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-white/[0.06]"
              >
                {{ t('modelPlazaMedia.limits.unicodeRule') }}
              </span>
            </div>
          </article>
        </div>
      </section>
    </div>

    <div
      v-if="filteredGroups.length === 0 && filteredBundles.length === 0 && activeFilter !== 'chat'"
      class="rounded-2xl border border-dashed border-gray-300 px-5 py-8 text-center text-xs text-gray-500 dark:border-dark-600 dark:text-dark-400"
    >
      {{ t('modelPlazaMedia.emptySearch') }}
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { digitalHumanOrderIndex, isStylizedVideoOnlyModel, publicDigitalHumanModel } from '@/features/video-studio/digitalHumanPolicy'
import { useLocaleChange } from '@/composables/useLocaleChange'
import {
  getModelPlazaMedia,
  type MediaPlazaAvailability,
  type MediaPlazaBundleSlot,
  type MediaPlazaCatalog,
  type MediaPlazaGroup,
  type MediaPlazaKind,
  type MediaPlazaModel,
  type MediaPlazaPricing,
} from '@/api/modelPlazaMedia'
import PlazaBundleCard from './PlazaBundleCard.vue'
import PlazaMediaPriceCell from './PlazaMediaPriceCell.vue'

type MediaFilterKey = 'all' | 'chat' | 'image' | 'video' | 'digital_human' | 'tts' | 'bundle'

const props = withDefaults(
  defineProps<{
    search?: string
    chatGroups?: Array<{ id: number }>
  }>(),
  {
    search: '',
    chatGroups: () => [],
  }
)

const emit = defineEmits<{
  'select-group': [groupId: number | 'all']
}>()

const { t } = useI18n()

const catalog = ref<MediaPlazaCatalog | null>(null)
const activeFilter = ref<MediaFilterKey>('all')
const copiedId = ref('')

async function loadMediaCatalog(silent = false) {
  try {
    const res = await getModelPlazaMedia()
    if (res && ((res.groups?.length ?? 0) > 0 || (res.bundles?.length ?? 0) > 0)) {
      catalog.value = res
    }
  } catch {
    // 404 when feature flag is off or transient failures stay completely isolated from main plaza.
    if (!silent) {
      catalog.value = null
    }
  }
}

onMounted(() => {
  void loadMediaCatalog()
})

useLocaleChange(() => {
  void loadMediaCatalog(true)
})

const hasContent = computed(() => {
  if (!catalog.value) return false
  return (catalog.value.groups?.length ?? 0) > 0 || (catalog.value.bundles?.length ?? 0) > 0
})

const visibleMediaGroupIds = computed(
  () => new Set((catalog.value?.groups ?? []).map((g) => g.id))
)
const visibleChatGroupIdSet = computed(() => new Set((props.chatGroups ?? []).map((g) => g.id)))

const filterChips = computed<Array<{ key: MediaFilterKey; label: string }>>(() => {
  const chips: Array<{ key: MediaFilterKey; label: string }> = [
    { key: 'all', label: t('modelPlazaMedia.filters.all') },
    { key: 'chat', label: t('modelPlazaMedia.filters.chat') },
  ]
  const kinds = new Set((catalog.value?.groups ?? []).map((g) => g.kind))
  if (kinds.has('image')) chips.push({ key: 'image', label: t('modelPlazaMedia.filters.image') })
  if (kinds.has('video')) chips.push({ key: 'video', label: t('modelPlazaMedia.filters.video') })
  if (kinds.has('digital_human')) chips.push({ key: 'digital_human', label: t('modelPlazaMedia.filters.digital_human') })
  if (kinds.has('tts')) chips.push({ key: 'tts', label: t('modelPlazaMedia.filters.tts') })
  if ((catalog.value?.bundles?.length ?? 0) > 0) {
    chips.push({ key: 'bundle', label: t('modelPlazaMedia.filters.bundle') })
  }
  return chips
})

const showBundles = computed(() => activeFilter.value === 'all' || activeFilter.value === 'bundle')
const showMediaGroups = computed(
  () =>
    activeFilter.value === 'all' ||
    activeFilter.value === 'image' ||
    activeFilter.value === 'video' ||
    activeFilter.value === 'digital_human' ||
    activeFilter.value === 'tts'
)

const filteredGroups = computed<MediaPlazaGroup[]>(() => {
  const q = props.search.trim().toLowerCase()
  let groups = catalog.value?.groups ?? []
  if (
    activeFilter.value === 'image' ||
    activeFilter.value === 'video' ||
    activeFilter.value === 'digital_human' ||
    activeFilter.value === 'tts'
  ) {
    groups = groups.filter((g) => g.kind === activeFilter.value)
  }
  groups = groups.map(group => group.kind !== 'digital_human' ? group : {
    ...group,
    models: group.models.map(publicDigitalHumanModel)
      .sort((a, b) => digitalHumanOrderIndex(a.id) - digitalHumanOrderIndex(b.id)),
  })
  if (!q) return groups
  return groups
    .map((g) => ({
      ...g,
      models: g.models.filter(
        (m) =>
          m.id.toLowerCase().includes(q) ||
          m.label.toLowerCase().includes(q) ||
          g.name.toLowerCase().includes(q)
      ),
    }))
    .filter((g) => g.models.length > 0)
})

const filteredBundles = computed(() => {
  const q = props.search.trim().toLowerCase()
  const bundles = catalog.value?.bundles ?? []
  if (!q) return bundles
  return bundles.filter(
    (b) =>
      b.name.toLowerCase().includes(q) ||
      b.description.toLowerCase().includes(q) ||
      b.slots.some((s) => s.model_preview.some((m) => m.toLowerCase().includes(q)))
  )
})

function selectFilter(key: MediaFilterKey) {
  if (key === 'chat') {
    emit('select-group', 'all')
    if (typeof window !== 'undefined' && typeof window.scrollTo === 'function') {
      window.scrollTo({ top: 0, behavior: 'smooth' })
    }
    return
  }
  activeFilter.value = key
}

function handleJumpLeaf(slot: MediaPlazaBundleSlot) {
  if (slot.leaf_kind === 'chat') {
    emit('select-group', slot.leaf_group_id)
    if (typeof window !== 'undefined' && typeof window.scrollTo === 'function') {
      window.scrollTo({ top: 0, behavior: 'smooth' })
    }
    return
  }
  // L5: Reset filter whenever current capability filter would hide the target media leaf group.
  if (activeFilter.value !== 'all' && activeFilter.value !== slot.leaf_kind) {
    activeFilter.value = 'all'
  }
  requestAnimationFrame(() => {
    const el = document.getElementById(`plaza-media-group-${slot.leaf_group_id}`)
    el?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  })
}

function modelAvailability(model: MediaPlazaModel): MediaPlazaAvailability {
  if (model.availability === 'delisted' || model.availability === 'temporarily_unavailable') {
    return model.availability
  }
  return 'available'
}

function modelCardClass(model: MediaPlazaModel): string {
  const status = modelAvailability(model)
  if (status === 'delisted') {
    return 'border-gray-200/60 bg-gray-50/90 opacity-75 grayscale-[0.45] dark:border-white/[0.06] dark:bg-dark-900/25'
  }
  if (status === 'temporarily_unavailable') {
    return 'border-gray-200/70 bg-gray-50/75 opacity-80 grayscale-[0.3] dark:border-white/[0.07] dark:bg-dark-900/30'
  }
  return 'border-gray-200/75 bg-white dark:border-white/[0.08] dark:bg-dark-900/40'
}

function statusBadgeClass(model: MediaPlazaModel): string {
  if (modelAvailability(model) === 'delisted') {
    return 'bg-gray-200/90 text-gray-700 dark:bg-white/10 dark:text-zinc-300'
  }
  return 'bg-amber-100/90 text-amber-800 dark:bg-amber-500/20 dark:text-amber-200'
}

function statusLabel(model: MediaPlazaModel): string {
  if (modelAvailability(model) === 'delisted') {
    return t('modelPlazaMedia.status.delisted')
  }
  return t('modelPlazaMedia.status.temporarilyUnavailable')
}

function hasDisplayPricing(pricing?: MediaPlazaPricing): boolean {
  if (!pricing) return false
  if (pricing.mode === 'per_million_chars') {
    return Number.isFinite(pricing.display_per_10k_chars) && pricing.display_per_10k_chars > 0
  }
  return Array.isArray(pricing.tiers) && pricing.tiers.length > 0
}

function kindLabel(kind: MediaPlazaKind): string {
  return t(`modelPlazaMedia.kinds.${kind}`)
}

function kindBadgeClass(kind: MediaPlazaKind): string {
  switch (kind) {
    case 'image':
      return 'bg-sky-50 text-sky-700 dark:bg-sky-500/15 dark:text-sky-300'
    case 'video':
      return 'bg-violet-50 text-violet-700 dark:bg-violet-500/15 dark:text-violet-300'
    case 'digital_human':
      return 'bg-teal-50 text-teal-700 dark:bg-teal-500/15 dark:text-teal-300'
    default:
      return 'bg-amber-50 text-amber-700 dark:bg-amber-500/15 dark:text-amber-300'
  }
}

function rateSourceLabel(group: MediaPlazaGroup): string {
  if (group.rate.media_independent !== null) {
    return t('modelPlazaMedia.badges.independentRate')
  }
  if (group.rate.user !== null) {
    return t('modelPlazaMedia.badges.userRate')
  }
  return t('modelPlazaMedia.badges.groupRate')
}

function formatRate(rate: number): string {
  return Number(rate.toFixed(4)).toString()
}

async function copyModelId(id: string) {
  try {
    await navigator.clipboard?.writeText(id)
    copiedId.value = id
    setTimeout(() => {
      if (copiedId.value === id) copiedId.value = ''
    }, 1500)
  } catch {
    // ignore clipboard restrictions
  }
}
</script>
