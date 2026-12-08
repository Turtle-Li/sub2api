<template>
  <!-- Unauthenticated Landing Page (Seamless Login / Register Handoff) -->
  <AuthLayout v-if="!isAuthenticated">
    <div class="space-y-6 text-center" data-test="invite-guest-landing">
      <div class="mx-auto flex h-14 w-14 items-center justify-center rounded-2xl bg-gradient-to-br from-primary-500 to-indigo-600 text-white shadow-lg shadow-primary-500/25">
        <svg class="h-7 w-7" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
          <path
            stroke-linecap="round"
            stroke-linejoin="round"
            d="M17 20h5v-2a3 3 0 00-5.356-1.857M17 20H7m10 0v-2c0-.656-.126-1.283-.356-1.857M7 20H2v-2a3 3 0 015.356-1.857M7 20v-2c0-.656.126-1.283.356-1.857m0 0a5.002 5.002 0 019.288 0M15 7a3 3 0 11-6 0 3 3 0 016 0zm6 3a2 2 0 11-4 0 2 2 0 014 0zM7 10a2 2 0 11-4 0 2 2 0 014 0z"
          />
        </svg>
      </div>

      <div>
        <span class="inline-flex items-center rounded-full bg-primary-50 px-3 py-1 text-xs font-medium text-primary-700 dark:bg-primary-950/50 dark:text-primary-300">
          {{ t('team.join.badge') }}
        </span>
        <h2 class="mt-3 text-balance text-xl font-semibold tracking-tight text-gray-900 dark:text-white">
          {{ t('team.join.guestTitle') }}
        </h2>
        <p class="mt-2 text-balance text-sm leading-6 text-gray-500 dark:text-dark-400">
          {{ t('team.join.guestDesc') }}
        </p>
      </div>

      <div
        v-if="extractedToken"
        data-test="guest-token-saved-banner"
        class="flex items-start gap-2.5 rounded-xl border border-emerald-200 bg-emerald-50/80 px-3.5 py-2.5 text-left text-xs leading-5 text-emerald-800 dark:border-emerald-900/50 dark:bg-emerald-950/30 dark:text-emerald-200"
      >
        <svg class="mt-0.5 h-4 w-4 shrink-0 text-emerald-600 dark:text-emerald-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
          <path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" />
        </svg>
        <span>{{ t('team.join.guestTokenReady') }}</span>
      </div>

      <div class="space-y-2.5 pt-1">
        <RouterLink
          v-if="registrationEnabled"
          :to="{ path: '/register', query: { redirect: '/teams/join' } }"
          data-test="guest-register-link"
          class="btn btn-primary w-full py-2.5"
        >
          {{ t('team.join.guestRegisterBtn') }}
        </RouterLink>
        <RouterLink
          :to="{ path: '/login', query: { redirect: '/teams/join' } }"
          data-test="guest-login-link"
          class="btn w-full py-2.5"
          :class="registrationEnabled ? 'btn-secondary' : 'btn-primary'"
        >
          {{ t('team.join.guestLoginBtn') }}
        </RouterLink>
      </div>
    </div>
  </AuthLayout>

  <!-- Authenticated Join Experience -->
  <AppLayout v-else>
    <div class="mx-auto max-w-2xl py-2 sm:py-6">
      <div class="relative overflow-hidden rounded-2xl border border-gray-200/90 bg-white p-6 shadow-sm sm:p-10 dark:border-dark-700 dark:bg-dark-800">
        <!-- Subtle ambient accents -->
        <div class="pointer-events-none absolute -right-24 -top-24 h-60 w-60 rounded-full bg-primary-500/10 blur-3xl dark:bg-primary-500/15" />
        <div class="pointer-events-none absolute -bottom-24 -left-24 h-60 w-60 rounded-full bg-indigo-500/10 blur-3xl dark:bg-indigo-500/15" />

        <!-- State 1: Verifying -->
        <div v-if="previewing" class="relative py-10 text-center" data-test="invite-verifying">
          <div class="mx-auto flex h-14 w-14 items-center justify-center rounded-2xl bg-primary-50 text-primary-600 dark:bg-primary-950/50 dark:text-primary-400">
            <svg class="h-7 w-7 animate-spin" fill="none" viewBox="0 0 24 24">
              <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="3.5" />
              <path class="opacity-80" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
            </svg>
          </div>
          <h2 class="mt-4 text-lg font-semibold text-gray-900 dark:text-white">
            {{ t('team.join.verifyingTitle') }}
          </h2>
          <p class="mt-1.5 text-sm text-gray-500 dark:text-gray-400">
            {{ t('team.join.verifyingDesc') }}
          </p>
        </div>

        <!-- State 2: Verified & Already a Member -->
        <div v-else-if="preview && preview.already_member" class="relative text-center" data-test="invite-already-member">
          <div class="mx-auto flex h-16 w-16 items-center justify-center rounded-2xl bg-gradient-to-br from-emerald-500 to-teal-600 text-2xl font-bold text-white shadow-lg shadow-emerald-500/20">
            {{ teamMonogram(preview.team_name) }}
          </div>
          <h2 class="mt-5 text-balance text-2xl font-semibold tracking-tight text-gray-900 dark:text-white">
            {{ t('team.join.alreadyMemberTitle', { team: preview.team_name }) }}
          </h2>
          <p class="mx-auto mt-2 max-w-md text-balance text-sm leading-6 text-gray-500 dark:text-gray-400">
            {{ t('team.join.alreadyMemberDesc') }}
          </p>
          <div class="mt-7 flex flex-wrap justify-center gap-3">
            <button type="button" class="btn btn-primary px-6 py-2.5" @click="goToTeam(preview.team_id)">
              {{ t('team.join.goToWorkspaceBtn') }}
            </button>
          </div>
        </div>

        <!-- State 3: Verified Invitation Ready to Confirm -->
        <div v-else-if="preview" class="relative" data-test="invite-preview-card">
          <div class="text-center">
            <div class="mx-auto flex h-16 w-16 items-center justify-center rounded-2xl bg-gradient-to-br from-primary-500 to-indigo-600 text-2xl font-bold text-white shadow-lg shadow-primary-500/25">
              {{ teamMonogram(preview.team_name) }}
            </div>

            <div class="mt-4 inline-flex items-center gap-1.5 rounded-full bg-emerald-50 px-3 py-1 text-xs font-medium text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300">
              <span class="h-1.5 w-1.5 rounded-full bg-emerald-500" />
              <span>{{ t('team.join.readyBadge') }}</span>
            </div>

            <h2 class="mt-3 text-balance text-2xl font-semibold tracking-tight text-gray-900 dark:text-white">
              {{ t('team.join.readyTitle', { team: preview.team_name }) }}
            </h2>
            <p class="mx-auto mt-2 max-w-lg text-balance text-sm leading-6 text-gray-500 dark:text-gray-400">
              {{ preview.team_description || t('team.join.readySubtitle') }}
            </p>
          </div>

          <!-- Structured Meta Grid -->
          <div class="mt-7 grid gap-3 rounded-xl border border-gray-100 bg-gray-50/80 p-4 sm:grid-cols-2 dark:border-dark-700 dark:bg-dark-900/50">
            <div class="rounded-lg bg-white/90 px-3.5 py-2.5 dark:bg-dark-800/80">
              <p class="text-[11px] font-medium text-gray-400 dark:text-gray-500">{{ t('team.join.roleLabel') }}</p>
              <div class="mt-1 flex items-center gap-2">
                <span
                  class="inline-flex rounded-full px-2.5 py-0.5 text-xs font-medium"
                  :class="preview.role === 'admin'
                    ? 'bg-sky-100 text-sky-700 dark:bg-sky-950/60 dark:text-sky-300'
                    : 'bg-primary-50 text-primary-700 dark:bg-primary-950/50 dark:text-primary-300'"
                >
                  {{ t(`team.roles.${preview.role}`) }}
                </span>
                <span v-if="preview.team_slug" class="truncate font-mono text-xs text-gray-400 dark:text-gray-500">{{ preview.team_slug }}</span>
              </div>
            </div>

            <div class="rounded-lg bg-white/90 px-3.5 py-2.5 dark:bg-dark-800/80">
              <p class="text-[11px] font-medium text-gray-400 dark:text-gray-500">{{ t('team.join.inviteTypeLabel') }}</p>
              <p class="mt-1 text-xs font-medium text-gray-800 dark:text-gray-200">
                {{ preview.invite_type === 'email' ? t('team.join.inviteTypeEmailBadge') : t('team.join.inviteTypeLinkBadge') }}
              </p>
            </div>

            <div class="rounded-lg bg-white/90 px-3.5 py-2.5 dark:bg-dark-800/80">
              <p class="text-[11px] font-medium text-gray-400 dark:text-gray-500">{{ t('team.join.seatsLabel') }}</p>
              <p class="mt-1 text-xs font-medium tabular-nums text-gray-800 dark:text-gray-200">
                {{ seatsSummary }}
              </p>
            </div>

            <div class="rounded-lg bg-white/90 px-3.5 py-2.5 dark:bg-dark-800/80">
              <p class="text-[11px] font-medium text-gray-400 dark:text-gray-500">{{ t('team.join.expiresLabel') }}</p>
              <p class="mt-1 text-xs font-medium tabular-nums text-gray-800 dark:text-gray-200">
                {{ formatDateTime(preview.expires_at) }}
              </p>
            </div>
          </div>

          <!-- Perks Strip -->
          <div class="mt-4 flex flex-wrap items-center justify-center gap-2 text-xs text-gray-500 dark:text-gray-400">
            <span class="inline-flex items-center gap-1 rounded-full border border-gray-200/80 bg-white px-2.5 py-1 dark:border-dark-600 dark:bg-dark-900/40">
              <span class="h-1.5 w-1.5 rounded-full bg-emerald-500" />
              {{ t('team.join.perkWallet') }}
            </span>
            <span class="inline-flex items-center gap-1 rounded-full border border-gray-200/80 bg-white px-2.5 py-1 dark:border-dark-600 dark:bg-dark-900/40">
              <span class="h-1.5 w-1.5 rounded-full bg-primary-500" />
              {{ t('team.join.perkGroups') }}
            </span>
            <span class="inline-flex items-center gap-1 rounded-full border border-gray-200/80 bg-white px-2.5 py-1 dark:border-dark-600 dark:bg-dark-900/40">
              <span class="h-1.5 w-1.5 rounded-full bg-indigo-500" />
              {{ t('team.join.perkKeys') }}
            </span>
          </div>

          <!-- Actions -->
          <div class="mt-7 flex flex-col items-center gap-3 sm:flex-row sm:justify-center">
            <button
              type="button"
              class="btn btn-primary w-full px-6 py-2.5 sm:w-auto"
              :disabled="accepting"
              data-test="confirm-join-btn"
              @click="handleAccept"
            >
              {{ accepting ? t('team.common.saving') : t('team.join.acceptBtn') }}
            </button>
            <button
              type="button"
              class="btn btn-secondary w-full px-5 py-2.5 sm:w-auto"
              :disabled="accepting"
              @click="handleSkip"
            >
              {{ t('team.join.skipBtn') }}
            </button>
          </div>

          <div class="mt-4 text-center">
            <button
              type="button"
              class="text-xs text-gray-400 underline-offset-4 transition hover:text-gray-600 hover:underline dark:text-gray-500 dark:hover:text-gray-300"
              @click="resetToManualInput"
            >
              {{ t('team.join.switchTokenBtn') }}
            </button>
          </div>
        </div>

        <!-- State 4: Invalid / Expired / Mismatched Invitation -->
        <div v-else-if="previewError" class="relative text-center" data-test="invite-error-state">
          <div class="mx-auto flex h-14 w-14 items-center justify-center rounded-2xl bg-amber-50 text-amber-600 dark:bg-amber-950/50 dark:text-amber-400">
            <svg class="h-7 w-7" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
              <path stroke-linecap="round" stroke-linejoin="round" d="M12 9v3.75m9-.75a9 9 0 11-18 0 9 9 0 0118 0zm-9 3.75h.008v.008H12v-.008z" />
            </svg>
          </div>
          <h2 class="mt-4 text-xl font-semibold text-gray-900 dark:text-white">
            {{ t('team.join.invalidTitle') }}
          </h2>
          <p class="mx-auto mt-2 max-w-md text-balance text-sm leading-6 text-gray-600 dark:text-gray-300">
            {{ previewError }}
          </p>
          <p class="mx-auto mt-1.5 max-w-md text-balance text-xs leading-5 text-gray-400 dark:text-gray-500">
            {{ t('team.join.invalidHint') }}
          </p>
          <div class="mt-6 flex flex-wrap justify-center gap-3">
            <button type="button" class="btn btn-primary px-5 py-2.5" @click="resetToManualInput">
              {{ t('team.join.tryAnotherBtn') }}
            </button>
            <button type="button" class="btn btn-secondary px-5 py-2.5" @click="handleSkip">
              {{ t('team.join.backToWorkspaceBtn') }}
            </button>
          </div>
        </div>

        <!-- State 5: Manual Token / Link Input -->
        <div v-else class="relative" data-test="invite-manual-form">
          <div class="text-center">
            <div class="mx-auto flex h-14 w-14 items-center justify-center rounded-2xl bg-gradient-to-br from-primary-500 to-indigo-600 text-white shadow-lg shadow-primary-500/20">
              <svg class="h-7 w-7" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8">
                <path stroke-linecap="round" stroke-linejoin="round" d="M18 9v3m0 0v3m0-3h3m-3 0h-3m-2-5a4 4 0 11-8 0 4 4 0 018 0zM3 20a6 6 0 0112 0v1H3v-1z" />
              </svg>
            </div>
            <h2 class="mt-4 text-balance text-xl font-semibold text-gray-900 dark:text-white">
              {{ t('team.join.title') }}
            </h2>
            <p class="mx-auto mt-2 max-w-md text-balance text-sm leading-6 text-gray-500 dark:text-gray-400">
              {{ t('team.join.desc') }}
            </p>
          </div>

          <form class="mx-auto mt-7 max-w-lg space-y-4" @submit.prevent="handlePreview">
            <div>
              <label class="input-label">{{ t('team.join.tokenLabel') }}</label>
              <input
                v-model.trim="rawInput"
                required
                class="input mt-1.5 w-full font-mono text-xs"
                :placeholder="t('team.join.tokenPlaceholder')"
              />
            </div>
            <div class="flex flex-wrap justify-end gap-2.5 pt-1">
              <RouterLink to="/teams" class="btn btn-secondary px-4 py-2">
                {{ t('team.common.cancel') }}
              </RouterLink>
              <button type="submit" class="btn btn-primary px-5 py-2" :disabled="previewing || !extractedToken">
                {{ previewing ? t('common.loading') : t('team.join.previewBtn') }}
              </button>
            </div>
          </form>
        </div>
      </div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import AuthLayout from '@/components/layout/AuthLayout.vue'
import { teamAPI } from '@/api/team'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import type { TeamInvitePreview } from '@/types/team'
import {
  clearPendingTeamInviteToken,
  extractInviteTokenFromInput,
  extractTeamErrorMessage,
  formatDateTime,
  loadPendingTeamInviteToken,
  savePendingTeamInviteToken,
} from '@/features/team-workspace/utils'

const { t } = useI18n()
const router = useRouter()
const appStore = useAppStore()
const authStore = useAuthStore()

const isAuthenticated = computed(() => authStore.isAuthenticated)
const registrationEnabled = computed(() => appStore.cachedPublicSettings?.registration_enabled !== false)

const rawInput = ref('')
const previewing = ref(false)
const accepting = ref(false)
const preview = ref<TeamInvitePreview | null>(null)
const previewError = ref('')

const extractedToken = computed(() => extractInviteTokenFromInput(rawInput.value))

const seatsSummary = computed(() => {
  const max = preview.value?.max_uses
  const remaining = preview.value?.remaining_uses
  if (preview.value?.invite_type === 'email' || max === 1) {
    return t('team.join.seatsSingle')
  }
  if (typeof max === 'number' && max > 1) {
    return t('team.join.seatsRemaining', { remaining: typeof remaining === 'number' ? remaining : max, max })
  }
  return t('team.join.seatsSingle')
})

function teamMonogram(name?: string): string {
  const trimmed = (name || '').trim()
  if (!trimmed) return 'T'
  return Array.from(trimmed)[0].toUpperCase()
}

async function handlePreview() {
  const token = extractedToken.value
  if (!token) return
  previewing.value = true
  preview.value = null
  previewError.value = ''
  try {
    preview.value = await teamAPI.previewInvitation(token)
  } catch (err) {
    clearPendingTeamInviteToken()
    previewError.value = extractTeamErrorMessage(err)
  } finally {
    previewing.value = false
  }
}

async function handleAccept() {
  const token = extractedToken.value
  if (!token) return
  accepting.value = true
  try {
    const joined = await teamAPI.acceptInvitation(token)
    clearPendingTeamInviteToken()
    appStore.showSuccess(t('team.join.joinedSuccess'))
    await router.push({ path: '/teams', query: joined?.id ? { team: String(joined.id) } : undefined })
  } catch (err) {
    const message = extractTeamErrorMessage(err)
    appStore.showError(message)
    previewError.value = message
    preview.value = null
    clearPendingTeamInviteToken()
  } finally {
    accepting.value = false
  }
}

async function goToTeam(teamId: number) {
  clearPendingTeamInviteToken()
  await router.push({ path: '/teams', query: teamId ? { team: String(teamId) } : undefined })
}

async function handleSkip() {
  clearPendingTeamInviteToken()
  await router.push('/teams')
}

function resetToManualInput() {
  clearPendingTeamInviteToken()
  rawInput.value = ''
  preview.value = null
  previewError.value = ''
}

onMounted(async () => {
  if (!appStore.publicSettingsLoaded) {
    await appStore.fetchPublicSettings().catch(() => {})
  }

  let initialToken = ''
  if (typeof window !== 'undefined' && window.location.hash) {
    const fromHash = extractInviteTokenFromInput(window.location.hash)
    if (fromHash) {
      initialToken = fromHash
      savePendingTeamInviteToken(fromHash)
      // Strip hash fragment from browser history bar after extraction
      window.history.replaceState(null, '', window.location.pathname)
    }
  }
  if (!initialToken) {
    initialToken = loadPendingTeamInviteToken()
  }

  if (initialToken) {
    rawInput.value = initialToken
    if (isAuthenticated.value) {
      await handlePreview()
    }
  }
})
</script>
