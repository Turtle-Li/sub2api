<template>
  <BaseDialog
    :show="show"
    :title="isEdit ? t('admin.bundles.editor.editTitle') : t('admin.bundles.editor.createTitle')"
    width="extra-wide"
    @close="emit('close')"
  >
    <div class="space-y-5">
      <!-- Basic info -->
      <section class="space-y-3 rounded-xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-700 dark:bg-dark-800/60">
        <h4 class="text-sm font-semibold text-gray-900 dark:text-white">
          {{ t('admin.bundles.editor.basicSection') }}
        </h4>
        <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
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
        </div>
      </section>

      <!-- Route edges -->
      <section class="space-y-3">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h4 class="text-sm font-semibold text-gray-900 dark:text-white">
              {{ t('admin.bundles.editor.routesSection') }}
            </h4>
            <p class="text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.bundles.editor.routesHint') }}
            </p>
          </div>
          <button type="button" class="btn btn-secondary btn-sm" @click="addRouteRow">
            + {{ t('admin.bundles.actions.addRoute') }}
          </button>
        </div>

        <div
          v-if="routes.length === 0"
          class="rounded-xl border border-dashed border-gray-300 p-6 text-center text-sm text-gray-500 dark:border-dark-600 dark:text-gray-400"
        >
          {{ t('admin.bundles.editor.noRoutesWarning') }}
        </div>

        <div v-else class="space-y-2.5">
          <div
            v-for="(row, index) in routes"
            :key="index"
            class="grid grid-cols-1 gap-2.5 rounded-xl border border-gray-200 bg-white p-3 dark:border-dark-700 dark:bg-dark-800 lg:grid-cols-12 lg:items-end"
          >
            <div class="lg:col-span-2">
              <label class="mb-1 block text-[11px] font-medium text-gray-500 dark:text-gray-400">
                {{ t('admin.bundles.editor.capability') }}
              </label>
              <select
                v-model="row.capability_domain"
                class="input w-full text-xs"
                @change="onCapabilityChanged(row)"
              >
                <option v-for="cap in BUNDLE_CAPABILITY_ORDER" :key="cap" :value="cap">
                  {{ t(`admin.bundles.capabilities.${cap}`) }}
                </option>
              </select>
            </div>

            <div class="lg:col-span-2">
              <label class="mb-1 block text-[11px] font-medium text-gray-500 dark:text-gray-400">
                {{ t('admin.bundles.editor.endpointScope') }}
              </label>
              <select v-model="row.endpoint_scope" class="input w-full text-xs">
                <option
                  v-for="ep in BUNDLE_ENDPOINT_SCOPES_BY_CAPABILITY[row.capability_domain]"
                  :key="ep"
                  :value="ep"
                >
                  {{ t(`admin.bundles.editor.endpoints.${ep}`) }}
                </option>
              </select>
            </div>

            <div class="lg:col-span-3">
              <label class="mb-1 block text-[11px] font-medium text-gray-500 dark:text-gray-400">
                {{ t('admin.bundles.editor.targetGroup') }}
              </label>
              <select v-model.number="row.target_group_id" class="input w-full text-xs">
                <option :value="0">--</option>
                <option v-for="group in selectableTargetGroups" :key="group.id" :value="group.id">
                  #{{ group.id }} {{ group.name }} ({{ group.is_bundle ? 'Bundle' : group.platform }})
                </option>
              </select>
            </div>

            <div class="lg:col-span-2">
              <label class="mb-1 block text-[11px] font-medium text-gray-500 dark:text-gray-400">
                {{ t('admin.bundles.editor.matchType') }}
              </label>
              <select
                v-model="row.model_match_type"
                class="input w-full text-xs"
                @change="onMatchTypeChanged(row)"
              >
                <option value="any">{{ t('admin.bundles.editor.matchTypes.any') }}</option>
                <option value="exact">{{ t('admin.bundles.editor.matchTypes.exact') }}</option>
                <option value="prefix">{{ t('admin.bundles.editor.matchTypes.prefix') }}</option>
              </select>
            </div>

            <div class="lg:col-span-1">
              <label class="mb-1 block text-[11px] font-medium text-gray-500 dark:text-gray-400">
                {{ t('admin.bundles.editor.modelPattern') }}
              </label>
              <input
                v-model.trim="row.model_pattern"
                type="text"
                :disabled="row.model_match_type === 'any'"
                class="input w-full text-xs disabled:opacity-50"
                placeholder="gpt-*"
              />
            </div>

            <div class="lg:col-span-1">
              <label class="mb-1 block text-[11px] font-medium text-gray-500 dark:text-gray-400">
                {{ t('admin.bundles.editor.priority') }}
              </label>
              <input
                v-model.number="row.priority"
                type="number"
                min="0"
                max="100000"
                class="input w-full text-xs"
              />
            </div>

            <div class="flex items-center justify-between gap-2 pb-1 lg:col-span-1 lg:justify-end">
              <label class="inline-flex items-center gap-1 text-xs text-gray-600 dark:text-gray-300">
                <input v-model="row.enabled" type="checkbox" class="rounded border-gray-300 text-primary-600" />
                <span class="lg:hidden">{{ t('admin.bundles.editor.enabled') }}</span>
              </label>
              <button
                type="button"
                class="rounded-lg p-1.5 text-gray-400 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-900/20"
                :aria-label="t('admin.bundles.actions.delete')"
                @click="removeRouteRow(index)"
              >
                ✕
              </button>
            </div>
          </div>
        </div>
      </section>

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
          :disabled="submitting || !form.name.trim()"
          @click="save(false)"
        >
          {{ isEdit ? t('admin.bundles.actions.saveDraft') : t('admin.bundles.actions.createDraft') }}
        </button>
        <button
          type="button"
          class="btn btn-primary"
          :disabled="submitting || !form.name.trim() || validRoutes.length === 0"
          @click="save(true)"
        >
          {{ isEdit ? t('admin.bundles.actions.saveAndPublish') : t('admin.bundles.actions.createAndPublish') }}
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
import {
  BUNDLE_CAPABILITY_ORDER,
  BUNDLE_ENDPOINT_SCOPES_BY_CAPABILITY,
  type BundleCandidateGroup,
  type BundleRoute,
  type BundleTier,
  type VirtualBundle,
} from '@/types/virtualBundle'

interface Props {
  show: boolean
  bundle: VirtualBundle | null
  candidates: BundleCandidateGroup[]
  existingBundles: VirtualBundle[]
  maxDepth: number
}

const props = defineProps<Props>()
const emit = defineEmits<{
  (e: 'close'): void
  (e: 'saved', bundle: VirtualBundle, published: boolean): void
}>()

const { t } = useI18n()

const submitting = ref(false)
const errorMessage = ref('')
const routes = ref<BundleRoute[]>([])
const form = reactive({
  name: '',
  description: '',
  tier: 'scenario_l2' as BundleTier,
  allow_team: true,
  is_exclusive: false,
})

const isEdit = computed(() => props.bundle !== null)

const selectableTargetGroups = computed<BundleCandidateGroup[]>(() => {
  const selfId = props.bundle?.group_id ?? 0
  const items: BundleCandidateGroup[] = [...props.candidates]
  // When maxDepth >= 3, allow referencing other published/draft L1 bundles.
  if (props.maxDepth >= 3) {
    for (const b of props.existingBundles) {
      if (b.group_id === selfId) continue
      items.push({
        id: b.group_id,
        name: b.name,
        platform: b.tier,
        status: b.state,
        is_bundle: true,
        is_exclusive: b.is_exclusive,
        subscription_type: 'standard',
        detected_capabilities: b.capabilities,
      })
    }
  }
  return items
})

const validRoutes = computed(() => routes.value.filter((r) => r.target_group_id > 0 && r.enabled))

watch(
  () => [props.show, props.bundle] as const,
  ([visible, bundle]) => {
    if (!visible) return
    errorMessage.value = ''
    if (bundle) {
      form.name = bundle.name
      form.description = bundle.description
      form.tier = bundle.tier
      form.allow_team = bundle.allow_team
      form.is_exclusive = bundle.is_exclusive
      routes.value = (bundle.draft_routes || []).map((r) => ({ ...r }))
    } else {
      form.name = ''
      form.description = ''
      form.tier = 'scenario_l2'
      form.allow_team = true
      form.is_exclusive = false
      routes.value = []
    }
  },
  { immediate: true }
)

function addRouteRow() {
  routes.value.push({
    slot_key: '',
    capability_domain: 'chat',
    endpoint_scope: 'any',
    model_match_type: 'any',
    model_pattern: '',
    target_group_id: 0,
    priority: (routes.value.length + 1) * 10,
    enabled: true,
  })
}

function removeRouteRow(index: number) {
  routes.value.splice(index, 1)
}

function onCapabilityChanged(row: BundleRoute) {
  const scopes = BUNDLE_ENDPOINT_SCOPES_BY_CAPABILITY[row.capability_domain]
  if (!scopes.includes(row.endpoint_scope)) {
    row.endpoint_scope = scopes[0] ?? 'any'
  }
}

function onMatchTypeChanged(row: BundleRoute) {
  if (row.model_match_type === 'any') {
    row.model_pattern = ''
  }
}

async function save(publishAfter: boolean) {
  errorMessage.value = ''
  const cleanedRoutes = routes.value
    .filter((r) => r.target_group_id > 0)
    .map((r) => ({
      slot_key: r.slot_key || '',
      capability_domain: r.capability_domain,
      endpoint_scope: r.endpoint_scope,
      model_match_type: r.model_match_type,
      model_pattern: r.model_match_type === 'any' ? '' : r.model_pattern.trim(),
      target_group_id: Number(r.target_group_id),
      priority: Number(r.priority) || 0,
      enabled: Boolean(r.enabled),
    }))

  submitting.value = true
  try {
    let saved: VirtualBundle
    if (props.bundle) {
      saved = await virtualBundlesAPI.updateBundle(props.bundle.group_id, {
        name: form.name.trim(),
        description: form.description.trim(),
        tier: form.tier,
        allow_team: form.allow_team,
        is_exclusive: form.is_exclusive,
        routes: cleanedRoutes,
        expected_updated_at: props.bundle.updated_at,
        publish_immediately: publishAfter,
      })
    } else {
      saved = await virtualBundlesAPI.createBundle({
        name: form.name.trim(),
        description: form.description.trim(),
        tier: form.tier,
        allow_team: form.allow_team,
        is_exclusive: form.is_exclusive,
        routes: cleanedRoutes,
        publish_immediately: publishAfter,
      })
    }
    emit('saved', saved, publishAfter)
  } catch (err: any) {
    const reason = err?.response?.data?.reason || err?.reason
    if (reason === 'BUNDLE_CONCURRENT_MODIFICATION') {
      errorMessage.value = t('admin.bundles.editor.conflictError')
    } else {
      errorMessage.value = err?.response?.data?.message || err?.message || 'Save failed'
    }
  } finally {
    submitting.value = false
  }
}
</script>
