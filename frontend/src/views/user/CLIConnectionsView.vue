<template>
  <AppLayout>
    <div class="mx-auto max-w-5xl space-y-6">
      <section class="card p-5 sm:p-6" aria-labelledby="cli-handoff-title">
        <div class="flex items-start gap-3">
          <div class="rounded-xl bg-primary-50 p-3 text-primary-600 dark:bg-primary-900/20 dark:text-primary-400">
            <Icon name="terminal" size="lg" />
          </div>
          <div class="min-w-0 flex-1">
            <h2 id="cli-handoff-title" class="text-lg font-semibold text-gray-900 dark:text-white">
              {{ t('cli.handoffTitle') }}
            </h2>
            <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
              {{ t('cli.handoffDescription') }}
            </p>
          </div>
        </div>

        <div class="mt-5 rounded-xl border border-gray-200/80 bg-gray-50/80 p-4 dark:border-dark-700 dark:bg-dark-900/60">
          <p
            data-testid="cli-handoff-prompt"
            class="select-all break-words text-sm leading-relaxed text-gray-800 dark:text-gray-200"
          >
            {{ handoffPrompt }}
          </p>
        </div>

        <div class="mt-4 flex flex-wrap items-center gap-3">
          <button
            data-testid="copy-cli-handoff"
            class="btn btn-primary inline-flex items-center gap-2"
            type="button"
            @click="handleCopyPrompt"
          >
            <Icon :name="copied ? 'check' : 'clipboard'" size="sm" aria-hidden="true" />
            <span>{{ copied ? t('cli.copiedForAI') : t('cli.copyForAI') }}</span>
          </button>
          <a
            data-testid="preview-cli-skill"
            :href="skillUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="btn btn-secondary inline-flex items-center gap-1.5"
          >
            <span>{{ t('cli.previewSkill') }}</span>
            <Icon name="externalLink" size="xs" aria-hidden="true" />
          </a>
        </div>

        <p v-if="copyFallback" role="status" class="mt-3 text-xs text-amber-600 dark:text-amber-400">
          {{ t('cli.copyFallback') }}
        </p>

        <p class="mt-5 border-t border-gray-100 pt-4 text-sm text-gray-500 dark:border-dark-700 dark:text-gray-400">
          {{ t('cli.noKeyNote') }}
        </p>
      </section>

      <section class="card" aria-labelledby="cli-grants-title">
        <div class="flex flex-wrap items-start justify-between gap-4 border-b border-gray-100 p-5 dark:border-dark-700 sm:p-6">
          <div class="max-w-xl">
            <h2 id="cli-grants-title" class="text-lg font-semibold text-gray-900 dark:text-white">
              {{ t('cli.grantsTitle') }}
            </h2>
            <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
              {{ t('cli.grantsDescription') }}
            </p>
          </div>
          <button
            data-testid="refresh-cli-grants"
            type="button"
            class="btn btn-secondary"
            :disabled="loading || revoking"
            @click="loadGrants"
          >
            {{ t('common.refresh') }}
          </button>
        </div>

        <div class="p-5 sm:p-6" :aria-busy="loading">
          <p v-if="loadError" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ loadError }}</p>
          <p v-else-if="loading" role="status" class="py-8 text-center text-sm text-gray-500 dark:text-gray-400">
            {{ t('cli.loading') }}
          </p>
          <p
            v-else-if="grants.length === 0"
            class="rounded-xl border border-dashed border-gray-200 px-4 py-10 text-center text-sm text-gray-500 dark:border-dark-700 dark:text-gray-400"
          >
            {{ t('cli.empty') }}
          </p>
          <ul v-else class="divide-y divide-gray-100 dark:divide-dark-700">
            <li
              v-for="grant in grants"
              :key="grant.id"
              class="flex items-start justify-between gap-4 py-5 first:pt-0 last:pb-0"
              :data-grant-id="grant.id"
            >
              <div class="min-w-0 space-y-2">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="break-all font-medium text-gray-900 dark:text-white">
                    {{ grant.device_name || grant.client_name }}
                  </span>
                  <span
                    class="text-xs font-medium"
                    :class="isActive(grant) ? 'text-emerald-600 dark:text-emerald-400' : 'text-gray-500 dark:text-gray-400'"
                  >
                    {{ grantStatus(grant) }}
                  </span>
                </div>
                <div class="flex flex-wrap gap-1.5">
                  <span
                    v-for="scopeId in grant.scopes"
                    :key="scopeId"
                    class="rounded-md bg-gray-100 px-2 py-0.5 font-mono text-xs text-gray-700 dark:bg-dark-700 dark:text-gray-300"
                  >
                    {{ scopeId }}
                  </span>
                </div>
                <div class="flex flex-wrap gap-x-4 gap-y-1 text-xs text-gray-500 dark:text-gray-400">
                  <span>{{ t('cli.createdAt', { date: formatDate(grant.created_at) }) }}</span>
                  <span>{{ t('cli.expiresAt', { date: formatDate(grant.expires_at) }) }}</span>
                  <span>
                    {{ grant.last_used_at ? t('cli.lastUsedAt', { date: formatDate(grant.last_used_at) }) : t('cli.neverUsed') }}
                  </span>
                </div>
              </div>
              <button
                v-if="!grant.revoked_at"
                type="button"
                class="btn btn-ghost btn-sm shrink-0 text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-950/20"
                :aria-label="`${t('cli.revoke')} ${grant.device_name || grant.client_name}`"
                @click="revokeTarget = grant"
              >
                {{ t('cli.revoke') }}
              </button>
            </li>
          </ul>
        </div>
      </section>
    </div>

    <BaseDialog
      :show="!!revokeTarget"
      :title="t('cli.revokeTitle')"
      width="narrow"
      :close-on-escape="!revoking"
      :show-close-button="!revoking"
      @close="closeRevoke"
    >
      <p class="text-sm text-gray-600 dark:text-gray-300">
        {{ t('cli.revokeConfirm', { name: revokeTarget?.device_name || revokeTarget?.client_name || '' }) }}
      </p>
      <p v-if="revokeError" role="alert" class="mt-3 text-sm text-red-600 dark:text-red-400">{{ revokeError }}</p>
      <template #footer>
        <div class="flex justify-end gap-3">
          <button type="button" class="btn btn-secondary" :disabled="revoking" @click="closeRevoke">
            {{ t('common.cancel') }}
          </button>
          <button
            data-testid="confirm-revoke"
            type="button"
            class="btn btn-danger"
            :disabled="revoking || loading"
            @click="revokeGrant"
          >
            {{ revoking ? t('common.processing') : t('cli.revoke') }}
          </button>
        </div>
      </template>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { cliAPI, type CLIGrant } from '@/api/cli'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { Icon } from '@/components/icons'
import AppLayout from '@/components/layout/AppLayout.vue'
import { useClipboard } from '@/composables/useClipboard'
import { useAppStore } from '@/stores/app'
import { buildCLIAgentPrompt, getCLISkillUrl } from '@/utils/cliBootstrap'
import { formatDate } from '@/utils/format'

const { t, locale } = useI18n()
const appStore = useAppStore()
const { copyToClipboard, copied } = useClipboard()

const grants = ref<CLIGrant[]>([])
const loading = ref(false)
const loadError = ref('')
const revokeTarget = ref<CLIGrant | null>(null)
const revoking = ref(false)
const revokeError = ref('')
const copyFallback = ref(false)
let unmounted = false

const skillUrl = computed(() => getCLISkillUrl())
const handoffPrompt = computed(() =>
  buildCLIAgentPrompt(skillUrl.value, { locale: locale.value, focus: 'all' })
)

async function handleCopyPrompt(): Promise<void> {
  const ok = await copyToClipboard(handoffPrompt.value, t('cli.copiedForAI'))
  copyFallback.value = !ok
}

function errorMessage(error: unknown, fallback: string): string {
  const message = (error as { message?: unknown } | null)?.message
  return typeof message === 'string' && message ? message : fallback
}

function isActive(grant: CLIGrant): boolean {
  return !grant.revoked_at && !grant.invalidated && new Date(grant.expires_at).getTime() > Date.now()
}

function grantStatus(grant: CLIGrant): string {
  if (grant.revoked_at) return t('cli.revoked')
  if (grant.invalidated) return t('cli.invalidated')
  return isActive(grant) ? t('cli.active') : t('cli.expired')
}

async function loadGrants(): Promise<void> {
  if (loading.value || revoking.value) return
  loading.value = true
  loadError.value = ''
  try {
    const result = await cliAPI.listGrants()
    if (!unmounted) grants.value = result
  } catch (error) {
    if (!unmounted) loadError.value = errorMessage(error, t('cli.loadFailed'))
  } finally {
    if (!unmounted) loading.value = false
  }
}

function closeRevoke(): void {
  if (revoking.value) return
  revokeTarget.value = null
  revokeError.value = ''
}

async function revokeGrant(): Promise<void> {
  if (!revokeTarget.value || revoking.value || loading.value) return
  revoking.value = true
  revokeError.value = ''
  const id = revokeTarget.value.id
  try {
    await cliAPI.revokeGrant(id)
    if (unmounted) return
    revokeTarget.value = null
    appStore.showSuccess(t('cli.revokeSuccess'))
  } catch (error) {
    if (!unmounted) revokeError.value = errorMessage(error, t('cli.revokeFailed'))
  } finally {
    revoking.value = false
  }
  if (!unmounted && !revokeTarget.value) {
    await loadGrants()
  }
}

onMounted(() => {
  void loadGrants()
})

onBeforeUnmount(() => {
  unmounted = true
})
</script>
