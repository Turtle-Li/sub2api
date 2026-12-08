<template>
  <BaseDialog
    :show="show"
    :title="t('admin.bundles.wizard.title')"
    width="extra-wide"
    @close="emit('close')"
  >
    <div class="space-y-6">
      <!-- Step 1: Select preset template -->
      <section class="space-y-3">
        <h4 class="text-sm font-semibold text-gray-900 dark:text-white">
          {{ t('admin.bundles.wizard.stepSelectTemplate') }}
        </h4>
        <div class="grid grid-cols-1 gap-3 md:grid-cols-2">
          <button
            v-for="tmpl in templates"
            :key="tmpl.code"
            type="button"
            @click="selectTemplate(tmpl)"
            :class="[
              'flex flex-col items-start gap-2 rounded-xl border p-4 text-left transition-all',
              selectedCode === tmpl.code
                ? 'border-primary-500 bg-primary-50/60 ring-2 ring-primary-500/20 dark:border-primary-400 dark:bg-primary-900/20'
                : 'border-gray-200 bg-white hover:border-gray-300 dark:border-dark-700 dark:bg-dark-800 dark:hover:border-dark-600'
            ]"
          >
            <div class="flex w-full items-center justify-between gap-2">
              <span class="text-sm font-semibold text-gray-900 dark:text-white">
                {{ tmpl.name }}
              </span>
              <div class="flex items-center gap-1.5">
                <span
                  v-if="tmpl.code === 'video_editing_suite'"
                  class="rounded-full bg-primary-600 px-2 py-0.5 text-[11px] font-medium text-white"
                >
                  {{ t('admin.bundles.wizard.recommended') }}
                </span>
                <span class="rounded-full bg-gray-100 px-2 py-0.5 text-[11px] font-medium text-gray-600 dark:bg-dark-700 dark:text-gray-300">
                  {{ t(`admin.bundles.tiers.${tmpl.default_tier}`) }}
                </span>
              </div>
            </div>
            <p class="text-xs leading-relaxed text-gray-600 dark:text-gray-400">
              {{ tmpl.description }}
            </p>
            <div class="flex flex-wrap gap-1.5 pt-1">
              <span
                v-for="slot in tmpl.slots"
                :key="slot.slot_key"
                :class="[
                  'inline-flex items-center rounded-md px-2 py-0.5 text-[11px] font-medium ring-1 ring-inset',
                  capabilityBadgeClass(slot.capability_domain),
                  slot.upcoming ? 'opacity-65' : ''
                ]"
              >
                {{ t(`admin.bundles.capabilities.${slot.capability_domain}`) }}
                <template v-if="slot.upcoming"> · {{ t('admin.bundles.wizard.upcomingBadge') }}</template>
              </span>
            </div>
          </button>
        </div>
      </section>

      <!-- Step 2: Basic fields & slot bindings -->
      <template v-if="activeTemplate">
        <section class="grid grid-cols-1 gap-4 rounded-xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-700 dark:bg-dark-800/60 md:grid-cols-2">
          <div>
            <label class="input-label">{{ t('admin.bundles.wizard.nameLabel') }}</label>
            <input v-model.trim="form.name" type="text" class="input mt-1 w-full" maxlength="100" />
          </div>
          <div>
            <label class="input-label">{{ t('admin.bundles.wizard.tierLabel') }}</label>
            <select v-model="form.tier" class="input mt-1 w-full">
              <option value="scenario_l2">{{ t('admin.bundles.tiers.scenario_l2') }}</option>
              <option value="domain_l1">{{ t('admin.bundles.tiers.domain_l1') }}</option>
            </select>
          </div>
          <div class="md:col-span-2">
            <label class="input-label">{{ t('admin.bundles.wizard.descLabel') }}</label>
            <input v-model.trim="form.description" type="text" class="input mt-1 w-full" maxlength="240" />
          </div>
          <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
            <input v-model="form.allow_team" type="checkbox" class="rounded border-gray-300 text-primary-600 focus:ring-primary-500" />
            <span>{{ t('admin.bundles.wizard.allowTeamLabel') }}</span>
          </label>
          <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
            <input v-model="form.is_exclusive" type="checkbox" class="rounded border-gray-300 text-primary-600 focus:ring-primary-500" />
            <span>{{ t('admin.bundles.wizard.exclusiveLabel') }}</span>
          </label>
        </section>

        <section class="space-y-3">
          <div class="flex items-center justify-between">
            <h4 class="text-sm font-semibold text-gray-900 dark:text-white">
              {{ t('admin.bundles.wizard.stepBindSlots') }}
            </h4>
            <span class="text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.bundles.wizard.publishNote') }}
            </span>
          </div>

          <div class="space-y-2.5">
            <div
              v-for="slot in activeTemplate.slots"
              :key="slot.slot_key"
              class="flex flex-col gap-3 rounded-xl border border-gray-200 bg-white p-3.5 dark:border-dark-700 dark:bg-dark-800 md:flex-row md:items-center md:justify-between"
            >
              <div class="space-y-1">
                <div class="flex flex-wrap items-center gap-2">
                  <span
                    :class="[
                      'inline-flex items-center rounded-md px-2 py-0.5 text-xs font-medium ring-1 ring-inset',
                      capabilityBadgeClass(slot.capability_domain)
                    ]"
                  >
                    {{ t(`admin.bundles.capabilities.${slot.capability_domain}`) }}
                  </span>
                  <span class="text-sm font-medium text-gray-900 dark:text-white">
                    {{ slot.label }}
                  </span>
                  <span
                    v-if="slot.upcoming"
                    class="rounded-full bg-rose-50 px-2 py-0.5 text-[11px] font-medium text-rose-700 dark:bg-rose-900/30 dark:text-rose-300"
                  >
                    {{ t('admin.bundles.wizard.upcomingBadge') }}
                  </span>
                  <span
                    v-else-if="slot.optional"
                    class="rounded-full bg-gray-100 px-2 py-0.5 text-[11px] font-medium text-gray-600 dark:bg-dark-700 dark:text-gray-300"
                  >
                    {{ t('admin.bundles.wizard.optionalBadge') }}
                  </span>
                  <span
                    v-else
                    class="rounded-full bg-primary-50 px-2 py-0.5 text-[11px] font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300"
                  >
                    {{ t('admin.bundles.wizard.requiredBadge') }}
                  </span>
                </div>
                <p class="text-xs text-gray-500 dark:text-gray-400">
                  <template v-if="slot.upcoming">
                    {{ t('admin.bundles.wizard.upcomingHint') }}
                  </template>
                  <template v-else-if="slot.suggested_group_ids.length === 1">
                    {{ t('admin.bundles.wizard.autoMatched') }}
                  </template>
                  <template v-else-if="slot.suggested_group_ids.length > 1">
                    {{ t('admin.bundles.wizard.multiCandidatesHint', { count: slot.suggested_group_ids.length }) }}
                  </template>
                  <template v-else>
                    {{ t('admin.bundles.wizard.noCandidateHint') }}
                  </template>
                </p>
              </div>

              <div class="w-full md:w-72">
                <select
                  v-model.number="slotBindings[slot.slot_key]"
                  :disabled="slot.upcoming"
                  class="input w-full text-sm disabled:cursor-not-allowed disabled:opacity-60"
                >
                  <option :value="0">{{ t('admin.bundles.wizard.selectGroupPlaceholder') }}</option>
                  <option
                    v-for="group in sortedCandidatesForSlot(slot)"
                    :key="group.id"
                    :value="group.id"
                  >
                    {{ formatCandidateLabel(group, slot) }}
                  </option>
                </select>
              </div>
            </div>
          </div>
        </section>
      </template>

      <div
        v-if="errorMessage"
        class="rounded-lg border border-red-200 bg-red-50 px-3.5 py-2.5 text-sm text-red-700 dark:border-red-900/50 dark:bg-red-950/40 dark:text-red-300"
      >
        {{ errorMessage }}
      </div>
    </div>

    <template #footer>
      <div class="flex flex-wrap items-center justify-end gap-2.5">
        <button type="button" class="btn btn-secondary" :disabled="submitting" @click="emit('close')">
          {{ t('admin.bundles.actions.cancel') }}
        </button>
        <button
          type="button"
          class="btn btn-secondary"
          :disabled="submitting || !canSubmitDraft"
          @click="submit(false)"
        >
          {{ t('admin.bundles.actions.createDraft') }}
        </button>
        <button
          type="button"
          class="btn btn-primary"
          :disabled="submitting || !canPublishImmediately"
          @click="submit(true)"
        >
          {{ t('admin.bundles.actions.createAndPublish') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import virtualBundlesAPI from '@/api/admin/virtualBundles'
import { capabilityBadgeClass } from '@/utils/bundleCapabilities'
import type {
  BundleCandidateGroup,
  BundleRoute,
  BundleTemplate,
  BundleTemplateSlot,
  BundleTier,
  VirtualBundle,
} from '@/types/virtualBundle'

interface Props {
  show: boolean
  templates: BundleTemplate[]
  candidates: BundleCandidateGroup[]
}

const props = defineProps<Props>()
const emit = defineEmits<{
  (e: 'close'): void
  (e: 'created', bundle: VirtualBundle, published: boolean): void
}>()

const { t } = useI18n()

const selectedCode = ref('')
const submitting = ref(false)
const errorMessage = ref('')
const slotBindings = reactive<Record<string, number>>({})
const form = reactive({
  name: '',
  description: '',
  tier: 'scenario_l2' as BundleTier,
  allow_team: true,
  is_exclusive: false,
})

const activeTemplate = computed<BundleTemplate | undefined>(() =>
  props.templates.find((item) => item.code === selectedCode.value)
)

const boundRoutes = computed<BundleRoute[]>(() => {
  const tmpl = activeTemplate.value
  if (!tmpl) return []
  const routes: BundleRoute[] = []
  for (const slot of tmpl.slots) {
    const targetId = Number(slotBindings[slot.slot_key] || 0)
    if (slot.upcoming || targetId <= 0) continue
    routes.push({
      slot_key: slot.slot_key,
      capability_domain: slot.capability_domain,
      endpoint_scope: slot.endpoint_scope,
      model_match_type: slot.model_match_type,
      model_pattern: slot.model_pattern,
      target_group_id: targetId,
      priority: slot.priority,
      enabled: true,
    })
  }
  return routes
})

const allRequiredSlotsBound = computed(() => {
  const tmpl = activeTemplate.value
  if (!tmpl) return false
  for (const slot of tmpl.slots) {
    if (slot.upcoming || slot.optional) continue
    if (Number(slotBindings[slot.slot_key] || 0) <= 0) {
      return false
    }
  }
  return true
})

const canSubmitDraft = computed(() => Boolean(activeTemplate.value && form.name.trim().length > 0))
const canPublishImmediately = computed(
  () => canSubmitDraft.value && allRequiredSlotsBound.value && boundRoutes.value.length > 0
)

function selectTemplate(tmpl: BundleTemplate) {
  selectedCode.value = tmpl.code
  form.name = tmpl.name
  form.description = tmpl.description
  form.tier = tmpl.default_tier
  form.allow_team = true
  form.is_exclusive = false
  errorMessage.value = ''
  for (const key of Object.keys(slotBindings)) {
    delete slotBindings[key]
  }
  for (const slot of tmpl.slots) {
    if (!slot.upcoming && slot.suggested_group_ids.length === 1) {
      slotBindings[slot.slot_key] = slot.suggested_group_ids[0]
    } else {
      slotBindings[slot.slot_key] = 0
    }
  }
}

watch(
  () => [props.show, props.templates] as const,
  ([visible, templates]) => {
    if (!visible) return
    errorMessage.value = ''
    if (templates.length > 0 && (!selectedCode.value || !templates.some((x) => x.code === selectedCode.value))) {
      const preferred = templates.find((x) => x.code === 'video_editing_suite') ?? templates[0]
      selectTemplate(preferred)
    }
  },
  { immediate: true }
)

function sortedCandidatesForSlot(slot: BundleTemplateSlot): BundleCandidateGroup[] {
  const suggested = new Set(slot.suggested_group_ids)
  return [...props.candidates].sort((a, b) => {
    const aSuggested = suggested.has(a.id) ? 0 : 1
    const bSuggested = suggested.has(b.id) ? 0 : 1
    if (aSuggested !== bSuggested) return aSuggested - bSuggested
    return a.id - b.id
  })
}

function formatCandidateLabel(group: BundleCandidateGroup, slot: BundleTemplateSlot): string {
  const star = slot.suggested_group_ids.includes(group.id) ? '★ ' : ''
  const caps = group.detected_capabilities.length > 0 ? ` [${group.detected_capabilities.join('/')}]` : ''
  return `${star}#${group.id} ${group.name} (${group.platform})${caps}`
}

async function submit(publishImmediately: boolean) {
  if (!activeTemplate.value || !form.name.trim()) return
  submitting.value = true
  errorMessage.value = ''
  try {
    const created = await virtualBundlesAPI.createBundle({
      name: form.name.trim(),
      description: form.description.trim(),
      tier: form.tier,
      template_code: activeTemplate.value.code,
      allow_team: form.allow_team,
      is_exclusive: form.is_exclusive,
      routes: boundRoutes.value,
      publish_immediately: publishImmediately,
    })
    emit('created', created, publishImmediately)
  } catch (err: any) {
    errorMessage.value =
      err?.response?.data?.message || err?.message || 'Failed to create virtual bundle'
  } finally {
    submitting.value = false
  }
}
</script>
