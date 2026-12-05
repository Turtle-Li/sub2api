<template>
  <AppLayout>
    <div class="mx-auto max-w-xl space-y-6">
      <div class="rounded-2xl border border-gray-200 bg-white p-6 dark:border-dark-700 dark:bg-dark-800">
        <h1 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('team.join.title') }}</h1>
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('team.join.desc') }}</p>

        <form class="mt-5 space-y-4" @submit.prevent="handlePreview">
          <div>
            <label class="input-label">{{ t('team.join.tokenLabel') }}</label>
            <input
              v-model.trim="rawInput"
              required
              class="input mt-1 w-full font-mono text-xs"
              :placeholder="t('team.join.tokenPlaceholder')"
            />
          </div>
          <div class="flex justify-end gap-2">
            <RouterLink to="/teams" class="btn btn-secondary btn-sm">{{ t('team.common.cancel') }}</RouterLink>
            <button type="submit" class="btn btn-primary btn-sm" :disabled="previewing || !extractedToken">
              {{ previewing ? t('common.loading') : t('team.join.previewBtn') }}
            </button>
          </div>
        </form>

        <div
          v-if="preview"
          class="mt-6 space-y-4 rounded-xl border border-primary-200 bg-primary-50/50 p-4 dark:border-primary-900/50 dark:bg-primary-950/20"
        >
          <div>
            <p class="text-sm font-semibold text-gray-900 dark:text-white">
              {{ t('team.join.inviteMeta', { team: preview.team_name, role: t(`team.roles.${preview.role}`) }) }}
            </p>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              Slug: <span class="font-mono">{{ preview.team_slug }}</span> · {{ t('team.join.expiresAt', { time: formatDateTime(preview.expires_at) }) }}
            </p>
          </div>
          <div class="flex justify-end">
            <button type="button" class="btn btn-primary btn-sm" :disabled="accepting" @click="handleAccept">
              {{ accepting ? t('team.common.saving') : t('team.join.acceptBtn') }}
            </button>
          </div>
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
import { teamAPI } from '@/api/team'
import { useAppStore } from '@/stores/app'
import type { TeamInvitePreview } from '@/types/team'
import { extractTeamErrorMessage, formatDateTime } from '@/features/team-workspace/utils'

const { t } = useI18n()
const router = useRouter()
const appStore = useAppStore()

const rawInput = ref('')
const previewing = ref(false)
const accepting = ref(false)
const preview = ref<TeamInvitePreview | null>(null)

function extractTokenFromInput(val: string): string {
  const trimmed = val.trim()
  if (!trimmed) return ''
  const hashMatch = trimmed.match(/[#&]token=([^&]+)/i)
  if (hashMatch?.[1]) {
    try {
      return decodeURIComponent(hashMatch[1])
    } catch {
      return hashMatch[1]
    }
  }
  return trimmed
}

const extractedToken = computed(() => extractTokenFromInput(rawInput.value))

async function handlePreview() {
  const token = extractedToken.value
  if (!token) return
  previewing.value = true
  preview.value = null
  try {
    preview.value = await teamAPI.previewInvitation(token)
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    previewing.value = false
  }
}

async function handleAccept() {
  const token = extractedToken.value
  if (!token) return
  accepting.value = true
  try {
    await teamAPI.acceptInvitation(token)
    appStore.showSuccess(t('team.join.joinedSuccess'))
    await router.push('/teams')
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    accepting.value = false
  }
}

onMounted(() => {
  if (typeof window !== 'undefined' && window.location.hash) {
    const token = extractTokenFromInput(window.location.hash)
    if (token) {
      rawInput.value = token
      // Strip hash fragment from browser history bar after extraction
      window.history.replaceState(null, '', window.location.pathname)
      void handlePreview()
    }
  }
})
</script>
