<template>
  <AppLayout>
    <div class="mx-auto max-w-6xl space-y-4 pb-24">
      <h1 class="text-xl font-semibold text-gray-900 dark:text-white lg:hidden">{{ t('membership.adminTitle') }}</h1>
      <p v-if="loading && !saved" role="status" class="text-sm text-gray-500 dark:text-dark-300">{{ t('common.loading') }}</p>
      <div v-if="error" role="alert" class="rounded-lg bg-amber-50 p-3 text-sm text-amber-900 dark:bg-amber-950 dark:text-amber-200">
        {{ error }} <button type="button" class="ml-2 underline" :disabled="busy" @click="askReload">{{ t('membership.retry') }}</button>
      </div>

      <template v-if="saved">
        <header class="flex flex-wrap items-end justify-between gap-3">
          <div class="max-w-2xl">
            <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('membership.editorTitle') }}</h2>
            <p class="mt-1 text-sm text-gray-600 dark:text-dark-300">{{ t('membership.editorIntro') }}</p>
          </div>
          <nav class="flex flex-wrap gap-x-5 gap-y-1 text-sm font-medium text-primary-700 dark:text-primary-300">
            <RouterLink to="/membership" class="hover:underline">{{ t('membership.testMine') }} <span aria-hidden="true">→</span></RouterLink>
            <RouterLink to="/admin/users" class="hover:underline">{{ t('membership.assignUser') }} <span aria-hidden="true">→</span></RouterLink>
          </nav>
        </header>

        <form id="membership-rules" class="card overflow-hidden" novalidate @submit.prevent="review">
          <div class="rule-head" aria-hidden="true">
            <span>{{ t('membership.level') }}</span><span>{{ t('membership.displayName') }}</span><span>{{ t('membership.threshold') }}</span><span>{{ t('membership.referenceConcurrency') }}</span><span>{{ t('membership.mediaStorageQuota') }}</span><span>{{ t('membership.mediaRetentionDays') }}</span><span>{{ t('membership.maxCustomVoices') }}</span><span>{{ t('membership.benefitNote') }}</span>
          </div>
          <fieldset :disabled="busy" class="divide-y divide-gray-100 dark:divide-dark-700">
            <legend class="sr-only">{{ t('membership.tiers') }}</legend>
            <div v-for="tier in rows" :key="tier.level" class="rule-row" :class="changed(tier) && 'is-dirty'" :data-level="tier.level">
              <div class="rule-id flex items-center gap-2">
                <span class="text-xs font-medium tabular-nums text-gray-500 dark:text-dark-300">{{ levelTag(tier.level) }}</span>
                <span class="rule-name text-sm font-semibold text-gray-900 dark:text-white">{{ name(tier) }}</span>
                <span v-if="changed(tier)" class="rule-change ml-auto text-xs font-medium text-amber-700 dark:text-amber-300">{{ t('membership.unsaved') }}</span>
              </div>
              <label class="rule-field">
                <span class="rule-label">{{ t('membership.displayName') }}</span>
                <input v-model="tier.display_name" class="input" :data-field="`display_name-${tier.level}`" maxlength="32" :placeholder="t(`membership.levels.${tier.level}`)" :aria-invalid="invalid(tier.level, 'display_name')" />
              </label>
              <label class="rule-field">
                <span class="rule-label">{{ t('membership.threshold') }}</span>
                <span v-if="tier.level === 0" class="flex h-[42px] items-center text-sm text-gray-500 dark:text-dark-300">{{ t('membership.registration') }}</span>
                <input v-else v-model="tier.required_recharge" class="input tabular-nums" :data-field="`required_recharge-${tier.level}`" inputmode="decimal" :placeholder="t('membership.notOpen')" :aria-invalid="invalid(tier.level, 'required_recharge')" />
              </label>
              <label class="rule-field">
                <span class="rule-label">{{ t('membership.referenceConcurrency') }}</span>
                <input v-model="tier.reference_concurrency" class="input tabular-nums" :data-field="`reference_concurrency-${tier.level}`" inputmode="numeric" :placeholder="t('membership.notSet')" :aria-invalid="invalid(tier.level, 'reference_concurrency')" />
              </label>
              <label class="rule-field">
                <span class="rule-label">{{ t('membership.mediaStorageQuota') }}</span>
                <input v-model="tier.media_storage_quota_mb" class="input tabular-nums" :data-field="`media_storage_quota_mb-${tier.level}`" inputmode="numeric" :placeholder="t('membership.notSet')" :aria-invalid="invalid(tier.level, 'media_storage_quota_mb')" />
              </label>
              <label class="rule-field">
                <span class="rule-label">{{ t('membership.mediaRetentionDays') }}</span>
                <input v-model="tier.media_retention_days" class="input tabular-nums" :data-field="`media_retention_days-${tier.level}`" inputmode="numeric" :placeholder="t('membership.notSet')" :aria-invalid="invalid(tier.level, 'media_retention_days')" />
              </label>
              <label class="rule-field">
                <span class="rule-label">{{ t('membership.maxCustomVoices') }}</span>
                <input v-model="tier.max_custom_voices" class="input tabular-nums" :data-field="`max_custom_voices-${tier.level}`" inputmode="numeric" :placeholder="String(defaultCustomVoices(tier.level))" :aria-invalid="invalid(tier.level, 'max_custom_voices')" />
              </label>
              <label class="rule-field">
                <span class="rule-label">{{ t('membership.benefitNote') }}</span>
                <textarea v-model="tier.benefit_note" class="input min-h-[42px] resize-y" :data-field="`benefit_note-${tier.level}`" rows="1" maxlength="160" :aria-invalid="invalid(tier.level, 'benefit_note')" />
              </label>
            </div>
          </fieldset>
        </form>

        <ul class="space-y-1 px-1 text-xs leading-relaxed text-gray-500 dark:text-dark-400">
          <li>{{ t('membership.ruleThreshold') }}</li>
          <li>{{ t('membership.ruleConcurrency') }}</li>
          <li>{{ t('membership.ruleCloud') }}</li>
          <li>{{ t('membership.ruleCustomVoices') }}</li>
          <li>{{ t('membership.ruleNote') }}</li>
        </ul>

        <div class="publish-bar">
          <div class="min-w-0 flex-1">
            <p v-if="validation" role="alert" class="text-sm text-red-700 dark:text-red-300">{{ validation }}</p>
            <p v-else role="status" class="text-sm text-gray-600 dark:text-dark-300">{{ dirtyCount ? t('membership.draftCount', { n: dirtyCount }) : t(published ? 'membership.published' : 'membership.noChanges') }}</p>
          </div>
          <button v-if="dirtyCount && !needsReload" type="button" class="btn btn-secondary" :disabled="busy" @click="undo">{{ t('membership.discardDraft') }}</button>
          <button type="submit" form="membership-rules" class="btn btn-primary" :disabled="!dirtyCount || busy || needsReload">{{ t('membership.review') }}</button>
        </div>
      </template>

      <ConfirmDialog :show="dialog !== null" :title="t(dialog === 'reload' ? 'membership.reloadTitle' : 'membership.review')" :message="t(dialog === 'reload' ? 'membership.discard' : 'membership.publishNotice')" :confirm-text="t(dialog === 'reload' ? 'membership.retry' : 'membership.publish')" @confirm="confirm" @cancel="dialog = null">
        <ul v-if="dialog === 'publish'" class="max-h-64 space-y-3 overflow-auto text-sm">
          <li v-for="tier in changedRows" :key="tier.level">
            <b>{{ levelTag(tier.level) }} · {{ name(tier) }}</b>
            <ul><li v-for="entry in changes(tier)" :key="entry.field" class="break-words text-gray-600 dark:text-dark-300">{{ t('membership.' + entry.label) }}：{{ entry.before }} → {{ entry.after }}</li></ul>
          </li>
        </ul>
      </ConfirmDialog>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import { parseTiers, toDraft, type DraftError, type TierDraft } from '@/components/membership/catalogDraft'
import { levelTag } from '@/components/membership/presentation'
import { membershipAPI } from '@/api/membership'
import type { MembershipCatalog, MembershipLevel } from '@/types/membership'

const { t } = useI18n()
const saved = ref<MembershipCatalog | null>(null), rows = ref<TierDraft[]>([])
const loading = ref(false), saving = ref(false), busy = computed(() => loading.value || saving.value)
const needsReload = ref(false), error = ref(''), published = ref(false), issue = ref<DraftError | null>(null)
const dialog = ref<'publish' | 'reload' | null>(null)
const fields = {
  display_name: 'displayName',
  required_recharge: 'threshold',
  reference_concurrency: 'referenceConcurrency',
  media_storage_quota_mb: 'mediaStorageQuota',
  media_retention_days: 'mediaRetentionDays',
  max_custom_voices: 'maxCustomVoices',
  benefit_note: 'benefitNote',
} as const
const defaultCustomVoices = (level: MembershipLevel) => [1, 1, 2, 2, 3, 4, 5][level] ?? 1
const name = (tier: TierDraft) => tier.display_name.trim() || t(`membership.levels.${tier.level}`)
const threshold = (tier: TierDraft) => tier.level === 0 ? t('membership.registration') : tier.required_recharge.trim() ? t('membership.credits', { amount: tier.required_recharge.trim() }) : t('membership.notOpen')
function changes(tier: TierDraft) {
  if (!saved.value) return []
  const baseline = toDraft(saved.value.tiers[tier.level])
  const display = (draft: TierDraft, field: keyof typeof fields) => field === 'display_name' ? name(draft) : field === 'required_recharge' ? threshold(draft) : draft[field].trim() || t('membership.notSet')
  return (Object.keys(fields) as (keyof typeof fields)[]).filter(f => tier[f].trim() !== baseline[f]).map(field => ({ field, label: fields[field], before: display(baseline, field), after: display(tier, field) }))
}
const changed = (tier: TierDraft) => changes(tier).length > 0
const changedRows = computed(() => rows.value.filter(changed))
const dirtyCount = computed(() => changedRows.value.length)
const invalid = (level: MembershipLevel, field: string) => issue.value?.level === level && issue.value.field === field
const validation = computed(() => issue.value ? t(`membership.${issue.value.message}`, { level: issue.value.level }) : '')
function useCatalog(data: MembershipCatalog) {
  saved.value = data; rows.value = data.tiers.map(toDraft); needsReload.value = false; issue.value = null; error.value = ''
}
async function load() {
  loading.value = true; error.value = ''; published.value = false
  try { useCatalog(await membershipAPI.catalog()) } catch { error.value = t('membership.catalogLoadFailed') } finally { loading.value = false }
}
function undo() { if (saved.value) { rows.value = saved.value.tiers.map(toDraft); issue.value = null } }
function askReload() { if (dirtyCount.value) dialog.value = 'reload'; else void load() }
function review() {
  if (busy.value || !saved.value || !dirtyCount.value || needsReload.value) return
  issue.value = parseTiers(rows.value).error ?? null
  if (issue.value) {
    const target = `${issue.value.field}-${issue.value.level}`
    void nextTick(() => document.querySelector<HTMLElement>(`[data-field="${target}"]`)?.focus())
    return
  }
  dialog.value = 'publish'
}
async function confirm() {
  const action = dialog.value; dialog.value = null
  if (action === 'reload') { await load(); return }
  if (action !== 'publish' || !saved.value || busy.value || needsReload.value) return
  const draft = parseTiers(rows.value); if (draft.error) { issue.value = draft.error; return }
  saving.value = true; error.value = ''; published.value = false
  try { useCatalog(await membershipAPI.publish({ revision: saved.value.revision, tiers: draft.tiers })); published.value = true }
  catch (e) {
    const status = (e as { status?: number })?.status
    needsReload.value = status !== 400
    error.value = t(status === 409 ? 'membership.conflict' : 'membership.catalogSaveFailed')
  } finally { saving.value = false }
}
onBeforeRouteLeave(() => !saving.value && (!dirtyCount.value || window.confirm(t('membership.discard'))))
onMounted(load)
</script>

<style scoped>
#membership-rules { container: membership-rules / inline-size; }
.rule-head { display: none; }
.rule-row { display: grid; gap: .75rem; padding: 1rem; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); }
.rule-row > :nth-child(1), .rule-row > :nth-child(2), .rule-row > :nth-child(8) { grid-column: 1 / -1; }
.rule-row.is-dirty { @apply bg-amber-50/60 dark:bg-amber-900/10; box-shadow: inset 3px 0 0 theme('colors.amber.400'); }
.rule-field { display: flex; flex-direction: column; gap: .3rem; min-width: 0; }
.rule-label { @apply text-xs font-medium text-gray-600 dark:text-dark-300; }
.rule-field .input[aria-invalid='true'] { @apply border-red-400 ring-1 ring-red-300 dark:border-red-500; }
@container membership-rules (min-width: 40rem) {
  .rule-row { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .rule-row > :nth-child(2) { grid-column: auto; }
}
@container membership-rules (min-width: 60rem) {
  .rule-head, .rule-row { display: grid; grid-template-columns: 4.25rem minmax(7rem, .9fr) 7.25rem 5.5rem 6.75rem 5.25rem 5.25rem minmax(9rem, 1.4fr); gap: .625rem; align-items: center; }
  .rule-head { @apply border-b border-gray-100 bg-gray-50 px-4 py-2.5 text-xs font-medium text-gray-500 dark:border-dark-700 dark:bg-dark-800 dark:text-dark-300; }
  .rule-row { padding: .75rem 1rem; }
  .rule-row > :nth-child(n) { grid-column: auto; }
  .rule-id { @apply flex-col items-start gap-0.5; }
  .rule-name { display: none; }
  .rule-change { margin-left: 0; }
  .rule-label { @apply sr-only; }
}
.publish-bar { @apply sticky bottom-3 z-10 flex flex-wrap items-center gap-3 rounded-xl border border-gray-200 bg-white/95 px-4 py-3 shadow-lg backdrop-blur dark:border-dark-600 dark:bg-dark-800/95; }
</style>
