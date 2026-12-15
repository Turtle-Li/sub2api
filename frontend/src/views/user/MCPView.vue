<template>
  <AppLayout>
    <div class="mx-auto max-w-6xl space-y-8 pb-8">
      <!-- Editorial Header -->
      <header class="flex flex-col justify-between gap-5 border-b border-gray-200/80 pb-6 dark:border-white/[0.08] sm:flex-row sm:items-end">
        <div class="space-y-2">
          <div class="inline-flex items-center gap-2 rounded-full border border-violet-500/20 bg-violet-500/10 px-3 py-1 text-xs font-medium text-violet-600 dark:text-violet-300">
            <Icon name="mcp" size="xs" />
            <span>MCP · OAuth 2.1</span>
          </div>
          <h1 id="mcp-connection-title" class="text-2xl font-semibold tracking-tight text-gray-900 dark:text-white sm:text-3xl">
            {{ t('mcp.connectionTitle') }}
          </h1>
          <p class="max-w-2xl text-sm leading-relaxed text-gray-500 dark:text-slate-400">
            {{ t('mcp.connectionDescription') }}
          </p>
        </div>

        <div class="flex shrink-0 items-center gap-6 border-t border-gray-200/70 pt-4 dark:border-white/[0.08] sm:border-t-0 sm:pt-0">
          <div>
            <p class="text-[11px] font-medium uppercase tracking-wider text-gray-400 dark:text-slate-500">{{ t('mcp.grantsTitle') }}</p>
            <p class="mt-0.5 text-2xl font-semibold tabular-nums text-gray-900 dark:text-white">{{ activeGrantCount }}</p>
          </div>
          <div class="h-8 w-px bg-gray-200 dark:bg-white/[0.08]"></div>
          <div>
            <p class="text-[11px] font-medium uppercase tracking-wider text-gray-400 dark:text-slate-500">{{ t('mcp.active') }}</p>
            <p class="mt-0.5 flex items-center gap-1.5 text-sm font-medium text-emerald-600 dark:text-emerald-400">
              <span class="h-2 w-2 rounded-full bg-emerald-500"></span>
              <span>{{ endpoint ? 'Online' : (connectionLoading ? '...' : '—') }}</span>
            </p>
          </div>
        </div>
      </header>

      <!-- MCP Endpoint Spotlight Stage -->
      <section
        class="relative overflow-hidden rounded-3xl border border-gray-200/80 bg-white p-6 shadow-sm dark:border-white/[0.08] dark:bg-[#1b202e]/90 sm:p-8"
        aria-labelledby="mcp-connection-title"
        :aria-busy="connectionLoading"
      >
        <div
          aria-hidden="true"
          class="pointer-events-none absolute -top-24 left-1/2 h-56 w-[520px] -translate-x-1/2 rounded-full opacity-0 blur-3xl dark:opacity-100"
          style="background: radial-gradient(circle, rgba(139, 92, 246, 0.22), rgba(56, 189, 248, 0.08) 55%, transparent 75%)"
        ></div>

        <div class="relative space-y-6">
          <!-- Endpoint Copy Bar -->
          <div>
            <label for="mcp-endpoint" class="mb-2 block text-xs font-medium uppercase tracking-wider text-gray-500 dark:text-slate-400">
              {{ t('mcp.endpoint') }}
            </label>
            <div class="flex flex-col gap-2.5 sm:flex-row sm:items-center">
              <div class="relative flex min-w-0 flex-1 items-center rounded-2xl border border-gray-200 bg-gray-50/80 px-4 py-1 transition-colors focus-within:border-violet-500/50 dark:border-white/[0.1] dark:bg-[#131723]/90">
                <span class="mr-3 inline-flex h-2 w-2 shrink-0 rounded-full" :class="endpoint ? 'bg-violet-400' : 'bg-slate-600'"></span>
                <input
                  id="mcp-endpoint"
                  :value="endpoint"
                  :placeholder="connectionLoading ? t('mcp.connectionLoading') : ''"
                  class="w-full min-w-0 border-0 bg-transparent py-2.5 font-mono text-sm text-gray-900 outline-none placeholder:text-gray-400 dark:text-slate-100 dark:placeholder:text-slate-500"
                  readonly
                />
              </div>
              <button
                data-testid="copy-endpoint"
                class="inline-flex h-12 shrink-0 items-center justify-center gap-2 rounded-2xl bg-gray-900 px-6 text-sm font-semibold text-white transition-all hover:bg-gray-800 disabled:cursor-not-allowed disabled:opacity-40 dark:bg-white dark:text-[#07080c] dark:hover:bg-slate-200"
                type="button"
                :disabled="!endpoint || connectionLoading"
                @click="copyToClipboard(endpoint)"
              >
                <Icon name="copy" size="sm" />
                <span>{{ t('mcp.copyEndpoint') }}</span>
              </button>
            </div>

            <div v-if="connectionError" class="mt-3 flex flex-wrap items-center gap-3 rounded-xl border border-red-500/20 bg-red-500/10 px-4 py-2.5">
              <p role="alert" class="text-sm text-red-600 dark:text-red-300">{{ connectionError }}</p>
              <button data-testid="retry-connection" class="btn btn-secondary btn-sm ml-auto" type="button" :disabled="connectionLoading" @click="loadConnection">
                {{ t('common.refresh') }}
              </button>
            </div>
          </div>

          <!-- 3-Step Horizontal Flow -->
          <ol class="grid grid-cols-1 gap-3 md:grid-cols-3">
            <li
              v-for="(stepKey, idx) in ['mcp.connectStep1', 'mcp.connectStep2', 'mcp.connectStep3']"
              :key="stepKey"
              class="rounded-2xl border border-gray-200/70 bg-gray-50/70 p-4 dark:border-white/[0.06] dark:bg-white/[0.025]"
            >
              <div class="mb-2.5 inline-flex h-6 w-6 items-center justify-center rounded-full border border-violet-500/30 bg-violet-500/10 font-mono text-xs font-semibold text-violet-600 dark:text-violet-300">
                0{{ idx + 1 }}
              </div>
              <p class="text-sm leading-relaxed text-gray-700 dark:text-slate-300">{{ t(stepKey) }}</p>
            </li>
          </ol>

          <p class="flex items-start gap-2.5 border-t border-gray-100 pt-4 text-xs leading-relaxed text-gray-500 dark:border-white/[0.07] dark:text-slate-400">
            <Icon name="infoCircle" size="sm" class="mt-0.5 shrink-0 text-violet-500 dark:text-violet-400" />
            <span>{{ t('mcp.capabilities') }}</span>
          </p>
        </div>
      </section>

      <!-- Authorized Clients Section -->
      <section class="space-y-4" aria-labelledby="mcp-grants-title">
        <div class="flex flex-wrap items-end justify-between gap-4">
          <div class="max-w-xl">
            <h2 id="mcp-grants-title" class="text-lg font-semibold tracking-tight text-gray-900 dark:text-white">
              {{ t('mcp.grantsTitle') }}
            </h2>
            <p class="mt-1 text-sm text-gray-500 dark:text-slate-400">{{ t('mcp.grantsDescription') }}</p>
          </div>
          <button
            data-testid="refresh-grants"
            type="button"
            class="inline-flex items-center gap-2 rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-xs font-medium text-gray-700 transition-colors hover:bg-gray-50 disabled:opacity-50 dark:border-white/[0.1] dark:bg-white/[0.04] dark:text-slate-200 dark:hover:bg-white/[0.08]"
            :disabled="loading || revoking"
            @click="loadGrants"
          >
            <Icon name="refresh" size="sm" :class="loading ? 'animate-spin' : ''" />
            <span>{{ t('common.refresh') }}</span>
          </button>
        </div>

        <div :aria-busy="loading">
          <div v-if="loadError" class="rounded-2xl border border-red-500/20 bg-red-500/10 p-4">
            <p role="alert" class="text-sm text-red-600 dark:text-red-300">{{ loadError }}</p>
          </div>

          <div
            v-else-if="loading"
            role="status"
            class="rounded-2xl border border-gray-200/80 bg-white/60 py-12 text-center text-sm text-gray-500 dark:border-white/[0.07] dark:bg-white/[0.02] dark:text-slate-400"
          >
            {{ t('mcp.loading') }}
          </div>

          <div
            v-else-if="grants.length === 0"
            class="rounded-3xl border border-dashed border-gray-200 bg-gray-50/50 px-6 py-14 text-center dark:border-white/[0.1] dark:bg-white/[0.015]"
          >
            <div class="mx-auto mb-3 inline-flex h-11 w-11 items-center justify-center rounded-2xl border border-gray-200 bg-white text-gray-400 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-slate-400">
              <Icon name="mcp" size="md" />
            </div>
            <p class="text-sm text-gray-500 dark:text-slate-400">{{ t('mcp.empty') }}</p>
          </div>

          <ul v-else class="space-y-3">
            <li
              v-for="grant in grants"
              :key="grant.id"
              class="flex flex-col justify-between gap-4 rounded-2xl border border-gray-200/80 bg-white p-5 transition-colors hover:border-gray-300 dark:border-white/[0.08] dark:bg-[#1b202e]/80 dark:hover:border-white/[0.15] sm:flex-row sm:items-center"
              :data-grant-id="grant.id"
            >
              <div class="min-w-0 space-y-2">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="break-all text-base font-semibold text-gray-900 dark:text-white">{{ grant.client_name }}</span>
                  <span class="rounded-full border border-gray-200 bg-gray-100 px-2.5 py-0.5 text-[11px] font-medium text-gray-600 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-slate-300">
                    {{ grant.scope === 'admin' ? t('mcp.adminScope') : t('mcp.userScope') }}
                  </span>
                  <span class="rounded-full border border-violet-500/20 bg-violet-500/10 px-2.5 py-0.5 text-[11px] font-medium text-violet-700 dark:text-violet-300">
                    {{ grant.read_only ? t('mcp.readOnly') : t('mcp.readWrite') }}
                  </span>
                  <span
                    class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-[11px] font-medium"
                    :class="isActive(grant)
                      ? 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400'
                      : 'bg-gray-100 text-gray-500 dark:bg-white/[0.05] dark:text-slate-400'"
                  >
                    <span class="h-1.5 w-1.5 rounded-full" :class="isActive(grant) ? 'bg-emerald-400' : 'bg-slate-500'"></span>
                    {{ grantStatus(grant) }}
                  </span>
                </div>
                <p class="truncate font-mono text-xs text-gray-500 dark:text-slate-500" :title="grant.client_id">{{ grant.client_id }}</p>
                <div class="flex flex-wrap gap-x-5 gap-y-1 text-xs text-gray-500 dark:text-slate-400">
                  <span>{{ t('mcp.createdAt', { date: formatDate(grant.created_at) }) }}</span>
                  <span>{{ t('mcp.expiresAt', { date: formatDate(grant.expires_at) }) }}</span>
                  <span>{{ grant.last_used_at ? t('mcp.lastUsedAt', { date: formatDate(grant.last_used_at) }) : t('mcp.neverUsed') }}</span>
                </div>
              </div>
              <button
                v-if="!grant.revoked_at"
                type="button"
                class="inline-flex shrink-0 items-center justify-center rounded-xl border border-red-500/25 bg-red-500/10 px-3.5 py-2 text-xs font-semibold text-red-600 transition-colors hover:bg-red-500/20 dark:text-red-400"
                :aria-label="`${t('mcp.revoke')} ${grant.client_name}`"
                @click="revokeTarget = grant"
              >
                {{ t('mcp.revoke') }}
              </button>
            </li>
          </ul>
        </div>
      </section>
    </div>

    <BaseDialog :show="!!revokeTarget" :title="t('mcp.revokeTitle')" width="narrow" :close-on-escape="!revoking" :show-close-button="!revoking" @close="closeRevoke">
      <p class="text-sm text-gray-600 dark:text-slate-300">{{ t('mcp.revokeConfirm', { name: revokeTarget?.client_name || '' }) }}</p>
      <p v-if="revokeError" role="alert" class="mt-3 text-sm text-red-600 dark:text-red-400">{{ revokeError }}</p>
      <template #footer>
        <div class="flex justify-end gap-3">
          <button type="button" class="btn btn-secondary" :disabled="revoking" @click="closeRevoke">{{ t('common.cancel') }}</button>
          <button data-testid="confirm-revoke" type="button" class="btn btn-danger" :disabled="revoking || loading" @click="revokeGrant">{{ revoking ? t('common.processing') : t('mcp.revoke') }}</button>
        </div>
      </template>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { mcpAPI, type MCPGrant } from '@/api/mcp'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { Icon } from '@/components/icons'
import AppLayout from '@/components/layout/AppLayout.vue'
import { useClipboard } from '@/composables/useClipboard'
import { useAppStore } from '@/stores/app'
import { formatDate } from '@/utils/format'

const { t } = useI18n()
const appStore = useAppStore()
const { copyToClipboard } = useClipboard()
const endpoint = ref('')
const connectionLoading = ref(false)
const connectionError = ref('')
const grants = ref<MCPGrant[]>([])
const loading = ref(false)
const loadError = ref('')
const revokeTarget = ref<MCPGrant | null>(null)
const revoking = ref(false)
const revokeError = ref('')
let unmounted = false

const activeGrantCount = computed(() => grants.value.filter(isActive).length)

function errorMessage(error: unknown, fallback: string): string {
  const message = (error as { message?: unknown } | null)?.message
  return typeof message === 'string' && message ? message : fallback
}

async function loadConnection(): Promise<void> {
  if (connectionLoading.value) return
  connectionLoading.value = true
  connectionError.value = ''
  endpoint.value = ''
  try {
    const result = await mcpAPI.getConnectionConfig()
    if (!unmounted) endpoint.value = result.resource
  } catch (error) {
    if (!unmounted) connectionError.value = errorMessage(error, t('mcp.connectionLoadFailed'))
  } finally {
    connectionLoading.value = false
  }
}

function isActive(grant: MCPGrant): boolean {
  return !grant.revoked_at && !grant.invalidated && new Date(grant.expires_at).getTime() > Date.now()
}

function grantStatus(grant: MCPGrant): string {
  if (grant.revoked_at) return t('mcp.revoked')
  if (grant.invalidated) return t('mcp.invalidated')
  return isActive(grant) ? t('mcp.active') : t('mcp.expired')
}

async function loadGrants(): Promise<void> {
  if (loading.value || revoking.value) return
  loading.value = true
  loadError.value = ''
  try {
    const result = await mcpAPI.listGrants()
    if (!unmounted) grants.value = result
  } catch (error) {
    if (!unmounted) loadError.value = errorMessage(error, t('mcp.loadFailed'))
  } finally {
    loading.value = false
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
    await mcpAPI.revokeGrant(id)
    if (unmounted) return
    grants.value = grants.value.map(grant => grant.id === id ? { ...grant, revoked_at: new Date().toISOString() } : grant)
    revokeTarget.value = null
    appStore.showSuccess(t('mcp.revokeSuccess'))
  } catch (error) {
    if (!unmounted) revokeError.value = errorMessage(error, t('mcp.revokeFailed'))
  } finally {
    revoking.value = false
  }
}

onMounted(() => {
  void loadConnection()
  void loadGrants()
})
onBeforeUnmount(() => { unmounted = true })
</script>
