<template>
  <section class="membership-panel space-y-4" :aria-label="t('membership.title')" :aria-busy="busy">
    <p v-if="!membership && busy" class="text-sm text-gray-500 dark:text-dark-300">{{ t('common.loading') }}</p>
    <div v-if="error" role="alert" class="text-sm text-red-600 dark:text-red-400">
      {{ error }}
      <button type="button" :disabled="busy" class="ml-2 underline" @click="load(true)">{{ t('membership.retry') }}</button>
    </div>

    <template v-if="membership">
      <MembershipSummary v-if="compact" :data="membership" />
      <MembershipStatus v-else-if="!adminView" :data="membership" :seen-key="`sub2.membership.seen.${userId}`" />

      <!-- Admin view of another account: complete facts, no member-facing layout. -->
      <dl v-if="adminView && adminDetails" class="grid grid-cols-2 gap-x-6 gap-y-3 text-sm sm:grid-cols-3" data-test="admin-facts">
        <div><dt class="fact-label">{{ t('membership.current') }}</dt><dd class="fact-value flex items-center gap-1.5" data-test="current-title"><MembershipBadge :level="membership.level" class="h-5 w-5 shrink-0" />{{ title(membership.level, adminDetails.tiers) }} <span class="text-xs font-normal text-gray-500">{{ levelTag(membership.level) }}</span></dd></div>
        <div><dt class="fact-label">{{ t('membership.levelSource') }}</dt><dd class="fact-value">{{ t(membership.manual_level === null ? 'membership.modeAuto' : 'membership.modeManual') }}</dd></div>
        <div><dt class="fact-label">{{ t('membership.historyTotal') }}</dt><dd class="fact-value tabular-nums">{{ t('membership.credits', { amount: amount(membership.total_recharged) }) }}</dd></div>
        <div>
          <dt class="fact-label">{{ t('membership.actualConcurrency') }}</dt>
          <dd class="fact-value tabular-nums">
            {{ membership.effective_concurrency ?? membership.account_concurrency }}
            <span
              v-if="(membership.effective_concurrency ?? membership.account_concurrency) > membership.account_concurrency"
              class="ml-1 text-xs font-normal text-gray-500 dark:text-dark-300"
            >({{ t('membership.baseConcurrencyInline', { base: membership.account_concurrency }) }})</span>
          </dd>
        </div>
        <div v-if="membership.manual_level !== null" class="col-span-2"><dt class="fact-label">{{ t('membership.automaticLevel') }}</dt><dd class="fact-value">{{ title(adminDetails.automatic_level, adminDetails.tiers) }} <span class="text-xs font-normal text-gray-500">{{ levelTag(adminDetails.automatic_level) }}</span></dd></div>
        <div v-else-if="membership.next_upgrade" class="col-span-2"><dt class="fact-label">{{ t('membership.nextLevel') }}</dt><dd class="fact-value">{{ t('membership.untilNext', { title: title(membership.next_upgrade.level, adminDetails.tiers), amount: amount(membership.next_upgrade.remaining) }) }}</dd></div>
        <div v-if="adminDetails.assignment_reason" class="col-span-full"><dt class="sr-only">{{ t('membership.reason') }}</dt><dd class="break-words text-gray-600 dark:text-dark-300">{{ t('membership.currentReason', { reason: adminDetails.assignment_reason }) }}</dd></div>
      </dl>

      <form v-if="canEdit && adminDetails && !compact" :class="adminView ? 'space-y-4 border-t border-gray-100 pt-4 dark:border-dark-700' : 'card space-y-4 border-dashed p-5 sm:p-6'" data-test="assign-form" @submit.prevent="submit(false)">
        <div v-if="!adminView">
          <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('membership.selfTest') }}</h3>
          <p class="mt-1 text-xs leading-relaxed text-gray-500 dark:text-dark-300">{{ t('membership.selfTestIntro') }}</p>
          <p class="mt-2 text-xs text-gray-600 dark:text-dark-300">
            {{ t('membership.levelSource') }}：{{ t(membership.manual_level === null ? 'membership.modeAuto' : 'membership.modeManual') }}
            <template v-if="membership.manual_level !== null"> · {{ t('membership.automaticTitle', { title: title(adminDetails.automatic_level, adminDetails.tiers) }) }}</template>
          </p>
        </div>
        <fieldset :disabled="busy">
          <legend class="mb-2 text-sm font-medium text-gray-900 dark:text-white">{{ t('membership.assignLevel') }}</legend>
          <div class="level-picker">
            <label v-for="level in membershipLevels" :key="level" class="level-option" :class="selected === level && 'is-selected'" :style="tierVars(level)">
              <input v-model="selected" type="radio" class="sr-only" name="membership-level" :value="level" />
              <span class="flex items-center justify-between gap-1 text-xs tabular-nums"><span class="opacity-70">{{ levelTag(level) }}</span><span v-if="level === membership.level" class="rounded bg-primary-100 px-1 text-[11px] text-primary-800 dark:bg-primary-900/50 dark:text-primary-200">{{ t('membership.current') }}</span></span>
              <span class="flex min-w-0 items-center gap-1.5"><MembershipBadge :level="level" class="h-6 w-6 shrink-0" /><span class="truncate text-sm font-medium">{{ title(level, adminDetails.tiers) }}</span></span>
            </label>
          </div>
          <label v-if="adminView" class="mt-4 block text-sm font-medium text-gray-900 dark:text-white">{{ t('membership.reason') }}
            <input v-model="reason" name="reason" class="input mt-1" required maxlength="200" :placeholder="t('membership.reasonPlaceholder')" />
          </label>
        </fieldset>
        <p class="text-xs leading-relaxed text-gray-500 dark:text-dark-300">{{ t('membership.overrideNote') }}</p>
        <div class="flex flex-wrap items-center gap-2">
          <button type="submit" class="btn btn-primary" :disabled="busy || !reason.trim()">{{ t('membership.assign') }}</button>
          <button v-if="membership.manual_level !== null" type="button" class="btn btn-secondary" data-test="restore" :disabled="busy" @click="submit(true)">{{ t('membership.restore') }}</button>
          <p v-if="notice" role="status" class="text-sm text-green-700 dark:text-green-400">{{ notice }}</p>
        </div>
      </form>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { membershipAPI } from '@/api/membership'
import { membershipLevels, type AdminMembership, type MembershipLevel } from '@/types/membership'
import { useSelfMembershipStore } from '@/stores/selfMembership'
import MembershipStatus from '@/components/membership/MembershipStatus.vue'
import MembershipSummary from '@/components/membership/MembershipSummary.vue'
import MembershipBadge from '@/components/membership/MembershipBadge.vue'
import { tierVars } from '@/components/membership/tierArt'
import { levelTag, useTierLabels } from '@/components/membership/presentation'

// Hosts key the panel by user ID so a pending request never populates a different user.
// compact: a read-only one-line summary of the signed-in member (profile, recharge page).
const props = defineProps<{ userId: number; canEdit: boolean; adminView?: boolean; compact?: boolean }>()
const emit = defineEmits<{ changed: [] }>()
const { t } = useI18n()
const { title, amount } = useTierLabels()
const self = useSelfMembershipStore()
const usesAdminEndpoint = computed(() => !props.compact && (props.canEdit || !!props.adminView))
const adminDetails = ref<AdminMembership | null>(null)
const membership = computed(() => usesAdminEndpoint.value ? adminDetails.value : self.owner === props.userId ? self.data : null)
const selected = ref<MembershipLevel>(0)
const reason = ref(props.adminView ? '' : t('membership.selfTestReason'))
const adminBusy = ref(false)
const adminError = ref('')
const busy = computed(() => usesAdminEndpoint.value ? adminBusy.value : self.loading)
const error = computed(() => usesAdminEndpoint.value ? adminError.value : self.failed ? t('membership.loadFailed') : '')
const notice = ref('')

function show(data: AdminMembership) {
  adminDetails.value = data
  selected.value = data.level
}

async function load(retry = false) {
  if (!usesAdminEndpoint.value) return self.read(props.userId, retry)
  adminBusy.value = true
  adminError.value = notice.value = ''
  try {
    show(await membershipAPI.forUser(props.userId))
  } catch {
    adminError.value = t('membership.loadFailed')
  } finally {
    adminBusy.value = false
  }
}

async function submit(restore: boolean) {
  if (!props.canEdit || busy.value || (!restore && !reason.value.trim())) return
  adminBusy.value = true
  adminError.value = notice.value = ''
  try {
    show(await (restore ? membershipAPI.restore(props.userId) : membershipAPI.assign(props.userId, selected.value, reason.value.trim())))
    notice.value = t(restore ? 'membership.restored' : 'membership.saved')
    emit('changed')
  } catch {
    adminError.value = t('membership.saveFailed')
  } finally {
    adminBusy.value = false
  }
}

onMounted(() => load())
watch(() => self.revision, () => { if (!usesAdminEndpoint.value) void self.read(props.userId) })
</script>

<style scoped>
.membership-panel { container-type: inline-size; }
.fact-label { @apply text-xs text-gray-500 dark:text-dark-300; }
.fact-value { @apply mt-0.5 font-medium text-gray-900 dark:text-white; }
.level-picker { display: grid; gap: .5rem; grid-template-columns: repeat(auto-fill, minmax(7.5rem, 1fr)); }
.level-option { @apply flex min-w-0 cursor-pointer flex-col rounded-lg border border-gray-200 px-3 py-2 text-gray-700 transition-colors hover:border-gray-300 dark:border-dark-600 dark:text-dark-200 dark:hover:border-dark-500; }
.level-option.is-selected { @apply text-gray-900 dark:text-white; border-color: var(--tier-core); background: color-mix(in srgb, var(--tier-light) 55%, transparent); box-shadow: 0 0 0 1px var(--tier-core); }
.dark .level-option.is-selected { background: color-mix(in srgb, var(--tier-core) 22%, transparent); border-color: var(--tier-glow); box-shadow: 0 0 0 1px var(--tier-glow); }
.level-option:focus-within { @apply ring-2 ring-primary-500/40; }
fieldset:disabled .level-option { @apply cursor-not-allowed opacity-60; }
</style>
