<template>
  <AppLayout>
    <div class="space-y-6">
      <!-- Top header & rollout gate banner -->
      <div class="flex flex-col justify-between gap-4 sm:flex-row sm:items-center">
        <div>
          <div class="flex flex-wrap items-center gap-2.5">
            <h1 class="text-xl font-bold text-gray-900 dark:text-white">
              {{ t('admin.bundles.title') }}
            </h1>
            <span class="rounded-full bg-gray-100 px-2.5 py-0.5 text-xs font-medium text-gray-600 dark:bg-dark-700 dark:text-gray-300">
              {{ t('admin.bundles.statusBanner.maxDepthTag', { depth: maxDepth }) }}
            </span>
          </div>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
            {{ t('admin.bundles.description') }}
          </p>
        </div>

        <div class="flex flex-wrap items-center gap-2.5">
          <button type="button" class="btn btn-secondary" :disabled="loading" @click="reloadAll">
            {{ t('admin.bundles.actions.refresh') }}
          </button>
          <button
            v-if="activeTab === 'bundles'"
            type="button"
            class="btn btn-secondary"
            @click="openCustomEditor(null)"
          >
            {{ t('admin.bundles.actions.createCustom') }}
          </button>
          <button
            v-if="activeTab === 'bundles'"
            type="button"
            class="btn btn-primary"
            @click="showWizard = true"
          >
            {{ t('admin.bundles.actions.createFromTemplate') }}
          </button>
          <button
            v-else
            type="button"
            class="btn btn-primary"
            @click="openProfileEditor(null)"
          >
            + {{ t('admin.bundles.actions.addProfile') }}
          </button>
        </div>
      </div>

      <!-- Rollout gate warning when site flag is off -->
      <div
        v-if="!bundlesEnabled"
        class="flex flex-col justify-between gap-3 rounded-xl border border-amber-200 bg-amber-50/80 px-4 py-3.5 dark:border-amber-900/50 dark:bg-amber-950/30 sm:flex-row sm:items-center"
      >
        <div>
          <p class="text-sm font-semibold text-amber-900 dark:text-amber-200">
            {{ t('admin.bundles.statusBanner.disabledTitle') }}
          </p>
          <p class="mt-0.5 text-xs text-amber-800 dark:text-amber-300">
            {{ t('admin.bundles.statusBanner.disabledDesc') }}
          </p>
        </div>
        <router-link
          to="/admin/settings"
          class="btn btn-secondary btn-sm shrink-0 self-start sm:self-center"
        >
          {{ t('admin.bundles.statusBanner.goSettings') }} →
        </router-link>
      </div>

      <!-- Tabs -->
      <div class="border-b border-gray-200 dark:border-dark-700">
        <nav class="-mb-px flex gap-6" aria-label="Virtual bundle tabs">
          <button
            type="button"
            @click="activeTab = 'bundles'"
            :class="[
              'border-b-2 pb-3 text-sm font-medium transition-colors',
              activeTab === 'bundles'
                ? 'border-primary-500 text-primary-600 dark:border-primary-400 dark:text-primary-400'
                : 'border-transparent text-gray-500 hover:border-gray-300 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200'
            ]"
          >
            {{ t('admin.bundles.tabs.bundles') }} ({{ bundles.length }})
          </button>
          <button
            type="button"
            @click="activeTab = 'profiles'"
            :class="[
              'border-b-2 pb-3 text-sm font-medium transition-colors',
              activeTab === 'profiles'
                ? 'border-primary-500 text-primary-600 dark:border-primary-400 dark:text-primary-400'
                : 'border-transparent text-gray-500 hover:border-gray-300 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200'
            ]"
          >
            {{ t('admin.bundles.tabs.clientProfiles') }} ({{ profiles.length }})
          </button>
        </nav>
      </div>

      <!-- Tab 1: Virtual Bundles -->
      <section v-if="activeTab === 'bundles'" class="space-y-4">
        <div class="flex flex-wrap items-center gap-3">
          <input
            v-model.trim="filters.search"
            type="text"
            class="input w-full sm:w-72"
            :placeholder="t('admin.bundles.list.searchPlaceholder')"
          />
          <select v-model="filters.state" class="input w-40">
            <option value="">{{ t('admin.bundles.list.allStates') }}</option>
            <option value="published">{{ t('admin.bundles.states.published') }}</option>
            <option value="draft">{{ t('admin.bundles.states.draft') }}</option>
            <option value="disabled">{{ t('admin.bundles.states.disabled') }}</option>
          </select>
          <select v-model="filters.tier" class="input w-44">
            <option value="">{{ t('admin.bundles.list.allTiers') }}</option>
            <option value="scenario_l2">{{ t('admin.bundles.tiers.scenario_l2') }}</option>
            <option value="domain_l1">{{ t('admin.bundles.tiers.domain_l1') }}</option>
          </select>
        </div>

        <div
          v-if="!loading && filteredBundles.length === 0"
          class="card flex flex-col items-center justify-center gap-3 py-14 text-center"
        >
          <p class="text-base font-semibold text-gray-900 dark:text-white">
            {{ t('admin.bundles.list.emptyTitle') }}
          </p>
          <p class="max-w-md text-sm text-gray-500 dark:text-gray-400">
            {{ t('admin.bundles.list.emptyDesc') }}
          </p>
          <button type="button" class="btn btn-primary mt-1" @click="showWizard = true">
            {{ t('admin.bundles.actions.createFromTemplate') }}
          </button>
        </div>

        <div v-else class="grid grid-cols-1 gap-4 xl:grid-cols-2">
          <article
            v-for="bundle in filteredBundles"
            :key="bundle.group_id"
            class="card flex flex-col justify-between gap-4 p-5"
          >
            <div class="space-y-3">
              <div class="flex flex-wrap items-start justify-between gap-2">
                <div>
                  <div class="flex flex-wrap items-center gap-2">
                    <h3 class="text-base font-semibold text-gray-900 dark:text-white">
                      #{{ bundle.group_id }} {{ bundle.name }}
                    </h3>
                    <span
                      :class="[
                        'rounded-full px-2 py-0.5 text-[11px] font-semibold',
                        stateBadgeClass(bundle.state)
                      ]"
                    >
                      {{ t(`admin.bundles.states.${bundle.state}`) }}
                    </span>
                    <span class="rounded-full bg-gray-100 px-2 py-0.5 font-mono text-[11px] text-gray-600 dark:bg-dark-700 dark:text-gray-300">
                      {{ t('admin.bundles.list.revision', { rev: bundle.published_revision }) }}
                    </span>
                    <span
                      v-if="bundle.has_unpublished_changes"
                      class="rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-medium text-amber-800 dark:bg-amber-900/40 dark:text-amber-300"
                    >
                      {{ t('admin.bundles.list.unpublishedBadge') }}
                    </span>
                  </div>
                  <p v-if="bundle.description" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                    {{ bundle.description }}
                  </p>
                </div>

                <div class="flex flex-wrap items-center gap-1.5 text-[11px]">
                  <span class="rounded-md bg-gray-100 px-2 py-0.5 text-gray-600 dark:bg-dark-700 dark:text-gray-300">
                    {{ t(`admin.bundles.tiers.${bundle.tier}`) }}
                  </span>
                  <span
                    v-if="bundle.allow_team"
                    class="rounded-md bg-indigo-50 px-2 py-0.5 font-medium text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300"
                  >
                    {{ t('admin.bundles.list.teamAllowed') }}
                  </span>
                  <span
                    v-if="bundle.is_exclusive"
                    class="rounded-md bg-amber-50 px-2 py-0.5 font-medium text-amber-700 dark:bg-amber-900/30 dark:text-amber-300"
                  >
                    {{ t('admin.bundles.list.exclusive') }}
                  </span>
                </div>
              </div>

              <!-- Capability badges -->
              <div class="flex flex-wrap items-center gap-1.5">
                <span
                  v-for="cap in bundle.capabilities"
                  :key="cap"
                  :class="[
                    'inline-flex items-center rounded-md px-2 py-0.5 text-xs font-medium ring-1 ring-inset',
                    capabilityBadgeClass(cap)
                  ]"
                >
                  {{ t(`admin.bundles.capabilities.${cap}`) }}
                </span>
                <span
                  v-if="!bundle.capabilities?.length"
                  class="text-xs italic text-gray-400"
                >
                  {{ t('admin.bundles.list.noCapabilities') }}
                </span>
              </div>

              <div class="flex flex-wrap items-center gap-4 text-xs text-gray-500 dark:text-gray-400">
                <span>
                  {{
                    t('admin.bundles.list.routesSummary', {
                      published: bundle.published_route_count,
                      draft: bundle.draft_route_count,
                    })
                  }}
                </span>
                <span>{{ t('admin.bundles.list.activeKeys', { count: bundle.active_key_count }) }}</span>
                <span v-if="bundle.template_code" class="font-mono">{{ bundle.template_code }}</span>
              </div>
            </div>

            <!-- Action bar -->
            <div class="flex flex-wrap items-center justify-end gap-2 border-t border-gray-100 pt-3 dark:border-dark-700">
              <button type="button" class="btn btn-secondary btn-sm" @click="openExplain(bundle)">
                {{ t('admin.bundles.actions.explain') }}
              </button>
              <button type="button" class="btn btn-secondary btn-sm" @click="openCustomEditor(bundle)">
                {{ t('admin.bundles.actions.edit') }}
              </button>
              <button
                type="button"
                class="btn btn-primary btn-sm"
                :disabled="busyId === bundle.group_id"
                @click="handlePublish(bundle)"
              >
                {{ t('admin.bundles.actions.publish') }}
              </button>
              <button
                v-if="bundle.state === 'published'"
                type="button"
                class="btn btn-secondary btn-sm"
                :disabled="busyId === bundle.group_id"
                @click="handleSetState(bundle, 'disabled')"
              >
                {{ t('admin.bundles.actions.disable') }}
              </button>
              <button
                v-else-if="bundle.state === 'disabled'"
                type="button"
                class="btn btn-secondary btn-sm"
                :disabled="busyId === bundle.group_id"
                @click="handleSetState(bundle, 'published')"
              >
                {{ t('admin.bundles.actions.enable') }}
              </button>
              <button
                type="button"
                class="btn btn-secondary btn-sm text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-900/20"
                :disabled="busyId === bundle.group_id"
                @click="confirmDeleteBundle(bundle)"
              >
                {{ t('admin.bundles.actions.delete') }}
              </button>
            </div>
          </article>
        </div>
      </section>

      <!-- Tab 2: Editable Client Model Filter Rules + Live Simulator -->
      <section v-else class="grid grid-cols-1 gap-6 xl:grid-cols-12">
        <div class="space-y-3 xl:col-span-8">
          <div class="card p-4">
            <h2 class="text-base font-semibold text-gray-900 dark:text-white">
              {{ t('admin.bundles.profiles.title') }}
            </h2>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.bundles.profiles.subtitle') }}
            </p>
          </div>

          <article
            v-for="profile in profiles"
            :key="profile.id"
            class="card space-y-3 p-4"
          >
            <div class="flex flex-wrap items-start justify-between gap-2">
              <div class="space-y-1">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="text-sm font-semibold text-gray-900 dark:text-white">
                    {{ profile.name }}
                  </span>
                  <span class="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-[11px] text-gray-600 dark:bg-dark-700 dark:text-gray-300">
                    {{ profile.code }}
                  </span>
                  <span
                    :class="[
                      'rounded-full px-2 py-0.5 text-[11px] font-medium',
                      profile.is_builtin
                        ? 'bg-sky-50 text-sky-700 dark:bg-sky-900/30 dark:text-sky-300'
                        : 'bg-purple-50 text-purple-700 dark:bg-purple-900/30 dark:text-purple-300'
                    ]"
                  >
                    {{ profile.is_builtin ? t('admin.bundles.profiles.builtinBadge') : t('admin.bundles.profiles.customBadge') }}
                  </span>
                  <span class="rounded-full bg-gray-100 px-2 py-0.5 text-[11px] text-gray-600 dark:bg-dark-700 dark:text-gray-300">
                    {{ t('admin.bundles.profiles.priorityBadge', { priority: profile.priority }) }}
                  </span>
                  <span
                    :class="[
                      'rounded-full px-2 py-0.5 text-[11px] font-semibold',
                      profile.enabled
                        ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/30 dark:text-emerald-300'
                        : 'bg-gray-200 text-gray-600 dark:bg-dark-700 dark:text-gray-400'
                    ]"
                  >
                    {{ profile.enabled ? t('admin.bundles.states.published') : t('admin.bundles.states.disabled') }}
                  </span>
                </div>
                <p v-if="profile.description" class="text-xs text-gray-500 dark:text-gray-400">
                  {{ profile.description }}
                </p>
              </div>

              <div class="flex flex-wrap items-center gap-2">
                <button type="button" class="btn btn-secondary btn-sm" @click="toggleProfileEnabled(profile)">
                  {{ profile.enabled ? t('admin.bundles.actions.disable') : t('admin.bundles.actions.enable') }}
                </button>
                <button type="button" class="btn btn-secondary btn-sm" @click="openProfileEditor(profile)">
                  {{ t('admin.bundles.actions.edit') }}
                </button>
                <button
                  v-if="profile.is_builtin"
                  type="button"
                  class="btn btn-secondary btn-sm"
                  @click="confirmResetProfile(profile)"
                >
                  {{ t('admin.bundles.actions.resetDefault') }}
                </button>
                <button
                  v-else
                  type="button"
                  class="btn btn-secondary btn-sm text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-900/20"
                  @click="confirmDeleteProfile(profile)"
                >
                  {{ t('admin.bundles.actions.delete') }}
                </button>
              </div>
            </div>

            <div class="grid grid-cols-1 gap-3 border-t border-gray-100 pt-3 text-xs dark:border-dark-700 md:grid-cols-2">
              <div class="space-y-1">
                <span class="font-medium text-gray-600 dark:text-gray-300">{{ t('admin.bundles.profiles.matchSummary') }}</span>
                <div class="flex flex-wrap gap-1">
                  <span
                    v-for="ua in profile.match_rules.user_agent_prefixes"
                    :key="`ua-${ua}`"
                    class="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-[11px] text-gray-700 dark:bg-dark-700 dark:text-gray-200"
                  >
                    UA: {{ ua }}*
                  </span>
                  <span
                    v-for="ori in profile.match_rules.originator_values"
                    :key="`ori-${ori}`"
                    class="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-[11px] text-gray-700 dark:bg-dark-700 dark:text-gray-200"
                  >
                    Originator: {{ ori }}
                  </span>
                  <span
                    v-for="p in profile.match_rules.paths"
                    :key="`path-${p}`"
                    class="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-[11px] text-gray-700 dark:bg-dark-700 dark:text-gray-200"
                  >
                    Path: {{ p }}
                  </span>
                  <span
                    v-for="h in profile.match_rules.header_equals"
                    :key="`hdr-${h.key}`"
                    class="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-[11px] text-gray-700 dark:bg-dark-700 dark:text-gray-200"
                  >
                    {{ h.key }}={{ h.value }}
                  </span>
                </div>
              </div>

              <div class="space-y-1">
                <span class="font-medium text-gray-600 dark:text-gray-300">{{ t('admin.bundles.profiles.filterSummary') }}</span>
                <div class="flex flex-wrap items-center gap-1.5">
                  <span
                    v-for="cap in profile.filter_policy.allowed_capabilities"
                    :key="cap"
                    :class="[
                      'rounded-md px-1.5 py-0.5 text-[11px] font-medium ring-1 ring-inset',
                      capabilityBadgeClass(cap)
                    ]"
                  >
                    {{ t(`admin.bundles.capabilities.${cap}`) }}
                  </span>
                  <span class="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-[11px] text-gray-600 dark:bg-dark-700 dark:text-gray-300">
                    {{
                      profile.filter_policy.response_format === 'codex_manifest'
                        ? t('admin.bundles.profiles.formatCodex')
                        : t('admin.bundles.profiles.formatOpenAI')
                    }}
                  </span>
                </div>
              </div>
            </div>
          </article>
        </div>

        <!-- Simulator Panel -->
        <aside class="xl:col-span-4">
          <div class="card sticky top-6 space-y-4 p-4">
            <div>
              <h3 class="text-sm font-semibold text-gray-900 dark:text-white">
                {{ t('admin.bundles.profiles.simulatorTitle') }}
              </h3>
              <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">
                {{ t('admin.bundles.profiles.simulatorDesc') }}
              </p>
            </div>

            <div class="flex flex-wrap gap-1.5">
              <button
                v-for="preset in simPresets"
                :key="preset.key"
                type="button"
                class="rounded-lg border border-gray-200 bg-gray-50 px-2 py-1 text-xs font-medium text-gray-700 hover:border-primary-400 hover:text-primary-600 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-300"
                @click="applySimPreset(preset)"
              >
                {{ preset.label }}
              </button>
            </div>

            <div class="space-y-3">
              <div>
                <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                  {{ t('admin.bundles.profiles.simPath') }}
                </label>
                <input v-model.trim="simForm.path" type="text" class="input w-full font-mono text-xs" />
              </div>
              <div>
                <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                  {{ t('admin.bundles.profiles.simUserAgent') }}
                </label>
                <input v-model.trim="simForm.user_agent" type="text" class="input w-full font-mono text-xs" />
              </div>
              <div>
                <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                  {{ t('admin.bundles.profiles.simOriginator') }}
                </label>
                <input v-model.trim="simForm.originator" type="text" class="input w-full font-mono text-xs" />
              </div>
              <div class="grid grid-cols-2 gap-2">
                <div>
                  <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                    {{ t('admin.bundles.profiles.simScope') }}
                  </label>
                  <input v-model.trim="simForm.query_scope" type="text" class="input w-full font-mono text-xs" placeholder="all" />
                </div>
                <div>
                  <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                    {{ t('admin.bundles.profiles.simFormat') }}
                  </label>
                  <input v-model.trim="simForm.query_format" type="text" class="input w-full font-mono text-xs" placeholder="codex / openai" />
                </div>
              </div>
              <div class="grid grid-cols-2 gap-2">
                <div>
                  <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                    Query (k=v)
                  </label>
                  <input v-model.trim="simForm.extra_query" type="text" class="input w-full font-mono text-xs" placeholder="client=opencode" />
                </div>
                <div>
                  <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">
                    Header (K=V)
                  </label>
                  <input v-model.trim="simForm.extra_headers" type="text" class="input w-full font-mono text-xs" placeholder="X-Client-App=cursor" />
                </div>
              </div>
              <button type="button" class="btn btn-primary w-full" :disabled="simulating" @click="runSimulate">
                {{ t('admin.bundles.actions.simulate') }}
              </button>
            </div>

            <div
              v-if="simResult"
              class="space-y-1.5 rounded-xl border border-gray-200 bg-gray-50 p-3 text-xs dark:border-dark-700 dark:bg-dark-800/70"
            >
              <div>
                <span class="text-gray-500">{{ t('admin.bundles.profiles.simMatched') }}: </span>
                <span class="font-semibold text-gray-900 dark:text-white">
                  {{ simResult.matched_profile_name || t('admin.bundles.profiles.simNoMatch') }}
                </span>
              </div>
              <div>
                <span class="text-gray-500">{{ t('admin.bundles.profiles.simReason') }}: </span>
                <span class="font-mono text-gray-800 dark:text-gray-200">{{ simResult.reason }}</span>
              </div>
              <div>
                <span class="text-gray-500">{{ t('admin.bundles.profiles.simOutputFormat') }}: </span>
                <span class="font-mono text-gray-800 dark:text-gray-200">{{ simResult.response_format }}</span>
              </div>
            </div>
          </div>
        </aside>
      </section>
    </div>

    <!-- Modals -->
    <BundleTemplateWizardModal
      :show="showWizard"
      :templates="templates"
      :candidates="candidates"
      @close="showWizard = false"
      @created="onBundleCreated"
    />

    <BundleEditorModal
      :show="showEditor"
      :bundle="editingBundle"
      :candidates="candidates"
      :existing-bundles="bundles"
      :max-depth="maxDepth"
      @close="showEditor = false"
      @saved="onBundleSaved"
    />

    <BundleClientProfileModal
      :show="showProfileModal"
      :profile="editingProfile"
      @close="showProfileModal = false"
      @saved="onProfileSaved"
    />

    <BundleExplainModal
      :show="showExplainModal"
      :bundle="explainingBundle"
      @close="showExplainModal = false"
    />

    <ConfirmDialog
      :show="confirmState.show"
      :title="confirmState.title"
      :message="confirmState.message"
      :danger="confirmState.danger"
      @confirm="executeConfirm"
      @cancel="confirmState.show = false"
    />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import BundleTemplateWizardModal from '@/components/admin/bundle/BundleTemplateWizardModal.vue'
import BundleEditorModal from '@/components/admin/bundle/BundleEditorModal.vue'
import BundleClientProfileModal from '@/components/admin/bundle/BundleClientProfileModal.vue'
import BundleExplainModal from '@/components/admin/bundle/BundleExplainModal.vue'
import virtualBundlesAPI from '@/api/admin/virtualBundles'
import { useAppStore } from '@/stores/app'
import { capabilityBadgeClass } from '@/utils/bundleCapabilities'
import type {
  BundleCandidateGroup,
  BundleClientProfile,
  BundleClientSelection,
  BundleState,
  BundleTemplate,
  VirtualBundle,
} from '@/types/virtualBundle'

const { t } = useI18n()
const appStore = useAppStore()

const activeTab = ref<'bundles' | 'profiles'>('bundles')
const loading = ref(false)
const busyId = ref<number | null>(null)
const bundles = ref<VirtualBundle[]>([])
const templates = ref<BundleTemplate[]>([])
const candidates = ref<BundleCandidateGroup[]>([])
const profiles = ref<BundleClientProfile[]>([])

const filters = reactive({
  search: '',
  state: '',
  tier: '',
})

const showWizard = ref(false)
const showEditor = ref(false)
const editingBundle = ref<VirtualBundle | null>(null)
const showProfileModal = ref(false)
const editingProfile = ref<BundleClientProfile | null>(null)
const showExplainModal = ref(false)
const explainingBundle = ref<VirtualBundle | null>(null)

const confirmState = reactive<{
  show: boolean
  title: string
  message: string
  danger: boolean
  action: null | (() => Promise<void>)
}>({
  show: false,
  title: '',
  message: '',
  danger: false,
  action: null,
})

const simulating = ref(false)
const simResult = ref<BundleClientSelection | null>(null)
const simForm = reactive({
  path: '/v1/models',
  user_agent: 'codex_cli_rs/0.146.0',
  originator: 'codex_cli_rs',
  query_scope: '',
  query_format: '',
  extra_query: '',
  extra_headers: '',
})

function parseKeyValuePairs(raw: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const part of raw.split(/[;\n,]/)) {
    const trimmed = part.trim()
    const idx = trimmed.indexOf('=')
    if (idx <= 0) continue
    const k = trimmed.slice(0, idx).trim()
    const v = trimmed.slice(idx + 1).trim()
    if (k && v) out[k] = v
  }
  return out
}

const bundlesEnabled = computed(() => appStore.cachedPublicSettings?.virtual_bundle_groups_enabled === true)
const maxDepth = computed(() => (appStore.cachedPublicSettings?.virtual_bundle_max_depth === 3 ? 3 : 2))

const filteredBundles = computed(() => {
  const q = filters.search.toLowerCase()
  return bundles.value.filter((b) => {
    if (filters.state && b.state !== filters.state) return false
    if (filters.tier && b.tier !== filters.tier) return false
    if (q && !`${b.name} ${b.description} ${b.template_code}`.toLowerCase().includes(q)) return false
    return true
  })
})

const simPresets = computed(() => [
  {
    key: 'codex',
    label: t('admin.bundles.profiles.simPresets.codex'),
    path: '/backend-api/codex/models',
    user_agent: 'codex_cli_rs/0.146.0',
    originator: 'codex_cli_rs',
    query_scope: '',
    query_format: '',
  },
  {
    key: 'claude',
    label: t('admin.bundles.profiles.simPresets.claudeCode'),
    path: '/v1/models',
    user_agent: 'claude-cli/1.0.42',
    originator: '',
    query_scope: '',
    query_format: '',
  },
  {
    key: 'cursor',
    label: t('admin.bundles.profiles.simPresets.cursor'),
    path: '/v1/models',
    user_agent: 'Cursor/0.49.1',
    originator: '',
    query_scope: '',
    query_format: '',
  },
  {
    key: 'skill',
    label: t('admin.bundles.profiles.simPresets.skillApi'),
    path: '/v1/models',
    user_agent: 'python-httpx/0.27.0',
    originator: '',
    query_scope: '',
    query_format: '',
  },
  {
    key: 'scopeAll',
    label: t('admin.bundles.profiles.simPresets.scopeAll'),
    path: '/v1/models',
    user_agent: 'codex_cli_rs/0.146.0',
    originator: 'codex_cli_rs',
    query_scope: 'all',
    query_format: '',
  },
])

function stateBadgeClass(state: BundleState): string {
  switch (state) {
    case 'published':
      return 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/30 dark:text-emerald-300'
    case 'disabled':
      return 'bg-gray-200 text-gray-600 dark:bg-dark-700 dark:text-gray-400'
    default:
      return 'bg-sky-100 text-sky-800 dark:bg-sky-900/30 dark:text-sky-300'
  }
}

async function reloadAll() {
  loading.value = true
  try {
    const [bundleList, tmplResp, profileList] = await Promise.all([
      virtualBundlesAPI.listBundles(),
      virtualBundlesAPI.getTemplates(),
      virtualBundlesAPI.listClientProfiles(),
    ])
    bundles.value = bundleList
    templates.value = tmplResp.templates ?? []
    candidates.value = tmplResp.candidate_groups ?? []
    profiles.value = profileList
  } catch (err: any) {
    appStore.showError(err?.response?.data?.message || err?.message || 'Failed to load virtual bundles')
  } finally {
    loading.value = false
  }
}

function openCustomEditor(bundle: VirtualBundle | null) {
  editingBundle.value = bundle
  showEditor.value = true
}

function openExplain(bundle: VirtualBundle) {
  explainingBundle.value = bundle
  showExplainModal.value = true
}

function openProfileEditor(profile: BundleClientProfile | null) {
  editingProfile.value = profile
  showProfileModal.value = true
}

async function onBundleCreated(_bundle: VirtualBundle, published: boolean) {
  showWizard.value = false
  appStore.showSuccess(
    published ? t('admin.bundles.messages.createdAndPublished') : t('admin.bundles.messages.created')
  )
  await reloadAll()
}

async function onBundleSaved(_bundle: VirtualBundle, published: boolean) {
  showEditor.value = false
  appStore.showSuccess(
    published ? t('admin.bundles.messages.published') : t('admin.bundles.messages.updated')
  )
  await reloadAll()
}

async function handlePublish(bundle: VirtualBundle) {
  busyId.value = bundle.group_id
  try {
    await virtualBundlesAPI.publishBundle(bundle.group_id)
    appStore.showSuccess(t('admin.bundles.messages.published'))
    await reloadAll()
  } catch (err: any) {
    appStore.showError(err?.response?.data?.message || err?.message || 'Publish failed')
  } finally {
    busyId.value = null
  }
}

async function handleSetState(bundle: VirtualBundle, state: 'published' | 'disabled') {
  busyId.value = bundle.group_id
  try {
    await virtualBundlesAPI.setBundleState(bundle.group_id, state)
    appStore.showSuccess(t('admin.bundles.messages.stateUpdated'))
    await reloadAll()
  } catch (err: any) {
    appStore.showError(err?.response?.data?.message || err?.message || 'Update state failed')
  } finally {
    busyId.value = null
  }
}

function confirmDeleteBundle(bundle: VirtualBundle) {
  confirmState.title = t('admin.bundles.confirm.deleteBundleTitle')
  confirmState.message = t('admin.bundles.confirm.deleteBundleMessage', { name: bundle.name })
  confirmState.danger = true
  confirmState.action = async () => {
    busyId.value = bundle.group_id
    try {
      await virtualBundlesAPI.deleteBundle(bundle.group_id)
      appStore.showSuccess(t('admin.bundles.messages.deleted'))
      await reloadAll()
    } finally {
      busyId.value = null
    }
  }
  confirmState.show = true
}

async function toggleProfileEnabled(profile: BundleClientProfile) {
  try {
    await virtualBundlesAPI.updateClientProfile(profile.id, {
      code: profile.code,
      name: profile.name,
      description: profile.description,
      enabled: !profile.enabled,
      priority: profile.priority,
      revision: profile.revision,
      match_rules: profile.match_rules,
      filter_policy: profile.filter_policy,
    })
    appStore.showSuccess(t('admin.bundles.messages.profileUpdated'))
    await reloadAll()
  } catch (err: any) {
    const reason = err?.response?.data?.reason || err?.reason
    if (reason === 'BUNDLE_CONCURRENT_MODIFICATION') {
      appStore.showError(t('admin.bundles.editor.conflictError'))
      await reloadAll()
    } else {
      appStore.showError(err?.response?.data?.message || err?.message || 'Update failed')
    }
  }
}

async function onProfileSaved() {
  showProfileModal.value = false
  appStore.showSuccess(
    editingProfile.value ? t('admin.bundles.messages.profileUpdated') : t('admin.bundles.messages.profileCreated')
  )
  await reloadAll()
}

function confirmResetProfile(profile: BundleClientProfile) {
  confirmState.title = t('admin.bundles.confirm.resetProfileTitle')
  confirmState.message = t('admin.bundles.confirm.resetProfileMessage', { name: profile.name })
  confirmState.danger = false
  confirmState.action = async () => {
    await virtualBundlesAPI.resetClientProfile(profile.id)
    appStore.showSuccess(t('admin.bundles.messages.profileReset'))
    await reloadAll()
  }
  confirmState.show = true
}

function confirmDeleteProfile(profile: BundleClientProfile) {
  confirmState.title = t('admin.bundles.confirm.deleteProfileTitle')
  confirmState.message = t('admin.bundles.confirm.deleteProfileMessage', { name: profile.name })
  confirmState.danger = true
  confirmState.action = async () => {
    await virtualBundlesAPI.deleteClientProfile(profile.id)
    appStore.showSuccess(t('admin.bundles.messages.profileDeleted'))
    await reloadAll()
  }
  confirmState.show = true
}

async function executeConfirm() {
  const fn = confirmState.action
  confirmState.show = false
  if (!fn) return
  try {
    await fn()
  } catch (err: any) {
    appStore.showError(err?.response?.data?.message || err?.message || 'Operation failed')
  }
}

function applySimPreset(preset: {
  path: string
  user_agent: string
  originator: string
  query_scope: string
  query_format: string
}) {
  simForm.path = preset.path
  simForm.user_agent = preset.user_agent
  simForm.originator = preset.originator
  simForm.query_scope = preset.query_scope
  simForm.query_format = preset.query_format
  void runSimulate()
}

async function runSimulate() {
  simulating.value = true
  try {
    const query = parseKeyValuePairs(simForm.extra_query)
    const headers = parseKeyValuePairs(simForm.extra_headers)
    simResult.value = await virtualBundlesAPI.simulateClientProfile({
      path: simForm.path || '/v1/models',
      user_agent: simForm.user_agent,
      originator: simForm.originator,
      query_scope: simForm.query_scope,
      query_format: simForm.query_format,
      ...(Object.keys(query).length > 0 ? { query } : {}),
      ...(Object.keys(headers).length > 0 ? { headers } : {}),
    })
  } catch (err: any) {
    appStore.showError(err?.response?.data?.message || err?.message || 'Simulate failed')
  } finally {
    simulating.value = false
  }
}

onMounted(() => {
  void reloadAll()
})
</script>
