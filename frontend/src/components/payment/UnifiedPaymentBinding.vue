<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { useStepUp, isStepUpCancelled } from '@/composables/useStepUp'
import { getUnifiedPaymentBinding, bindUnifiedPayment, useManualUnifiedPayment, type UnifiedPaymentBindingStatus, type UnifiedPaymentRuntimeState } from '@/api/admin/unifiedPaymentBinding'
import { createIdempotencyKey } from '@/utils/idempotency'

const bindingMessages = {
 zh: { title: '绑定与配置同步', domain: '统一支付域名', code: '一次性授权码（首次登记时填写）', hint: '已登记的产品可直接同步。授权码由统一支付管理员签发，产品私钥由后端托管。', save: '验证并保存配置', manual: '使用手工配置', busy: '正在验证…', loadError: '无法读取接入状态，请重试。', failed: '操作未完成，请检查授权码、管理员二次认证和服务器接入配置后重试。', retry: '重试', bootstrap: '服务器尚未配置产品身份或签名密钥，请先完成一次产品初始化。', pending: '配置已保存，重启服务后加载。当前支付和退款继续使用现有配置。', disabled: '统一支付运行时尚未启用；完成验收后由管理员启用。', configured: '已保存公共接入配置', manualHint: '手工模式读取服务器中已有的接入配置；运行时已启用时保存或切换会即时生效，仅未启用或应用失败时需重启。', app: '产品应用', returns: '付款返回地址', webhook: '付款通知地址', runtimeState: '运行状态', webhookKeys: '验签公钥', stateReady: '就绪', stateUnavailableVault: 'Vault 私钥暂不可用', stateUnavailableConfig: '公共配置异常', stateBindingMetadataMismatch: '绑定元数据冲突', stateDisabled: '未启用', saved: '配置已验证并保存，已在当前实例即时生效。', manualApplied: '已切换为手工配置，并在当前实例即时生效。' },
 en: { title: 'Binding and configuration sync', domain: 'Unified payment domain', code: 'One-time authorization code (first registration)', hint: 'Registered products can sync directly. The payment administrator issues the code; private keys stay on the backend.', save: 'Verify and save', manual: 'Use manual configuration', busy: 'Verifying…', loadError: 'Unable to load binding status. Please retry.', failed: 'Action failed. Check authorization, administrator MFA and server configuration, then retry.', retry: 'Retry', bootstrap: 'Initialize the product identity and signing key on the server first.', pending: 'Configuration saved. Restart the service to load it. Current payments and refunds keep using the existing configuration.', disabled: 'The unified payment runtime is disabled. An administrator can enable it after acceptance testing.', configured: 'Public integration configuration saved', manualHint: 'Manual mode uses the existing server configuration. Changes apply immediately while the runtime is enabled; a restart is only needed when disabled or if live apply fails.', app: 'Product application', returns: 'Payment return URL', webhook: 'Payment webhook URL', runtimeState: 'Runtime state', webhookKeys: 'Webhook keys', stateReady: 'Ready', stateUnavailableVault: 'Vault signer unavailable', stateUnavailableConfig: 'Public configuration unavailable', stateBindingMetadataMismatch: 'Binding metadata mismatch', stateDisabled: 'Disabled', saved: 'Configuration verified, saved, and applied on this instance.', manualApplied: 'Switched to manual configuration and applied on this instance.' }
}
const { locale } = useI18n()
type BindingMessageKey = keyof typeof bindingMessages.en

function bindingText(key: BindingMessageKey): string {
 const messages = locale.value.toLowerCase().startsWith('zh') ? bindingMessages.zh : bindingMessages.en
 return messages[key]
}

function runtimeStateLabel(state: UnifiedPaymentRuntimeState): string {
 switch (state) {
  case 'ready': return bindingText('stateReady')
  case 'unavailable_vault': return bindingText('stateUnavailableVault')
  case 'unavailable_config': return bindingText('stateUnavailableConfig')
  case 'binding_metadata_mismatch': return bindingText('stateBindingMetadataMismatch')
  default: return bindingText('stateDisabled')
 }
}

function runtimeStateTone(state: UnifiedPaymentRuntimeState): string {
 if (state === 'ready') return 'text-emerald-700 dark:text-emerald-300'
 if (state === 'disabled') return 'text-gray-600 dark:text-gray-400'
 return 'text-amber-800 dark:text-amber-300'
}

interface PendingSaveMutation {
 idempotencyKey: string
 revision: number
 baseURL: string
 bindingCode: string
}

interface PendingManualMutation {
 idempotencyKey: string
 revision: number
}

const status = ref<UnifiedPaymentBindingStatus | null>(null)
const baseURL = ref('https://pay.totools.cn')
const code = ref('')
const busy = ref(false)
const error = ref('')
const notice = ref('')
const pendingSaveMutation = ref<PendingSaveMutation | null>(null)
const pendingManualMutation = ref<PendingManualMutation | null>(null)
const stepUp = useStepUp()

function clearPendingMutations() {
 pendingSaveMutation.value = null
 pendingManualMutation.value = null
}

function saveMutationFor(revision: number, nextBaseURL: string, bindingCode: string): PendingSaveMutation {
 const current = pendingSaveMutation.value
 if (current && current.revision === revision && current.baseURL === nextBaseURL && current.bindingCode === bindingCode) {
  return current
 }
 const mutation = {
  idempotencyKey: createIdempotencyKey('unified-payment-binding-save'),
  revision,
  baseURL: nextBaseURL,
  bindingCode,
 }
 pendingSaveMutation.value = mutation
 return mutation
}

function manualMutationFor(revision: number): PendingManualMutation {
 const current = pendingManualMutation.value
 if (current && current.revision === revision) return current
 const mutation = { idempotencyKey: createIdempotencyKey('unified-payment-binding-manual'), revision }
 pendingManualMutation.value = mutation
 return mutation
}

async function load() {
 error.value = ''
 try {
  const nextStatus = await getUnifiedPaymentBinding()
  status.value = nextStatus
  baseURL.value = nextStatus.base_url
  // A fresh status may carry a new optimistic-concurrency revision, so neither
  // mutation key remains valid for a future request payload.
  clearPendingMutations()
 }
 catch { error.value = bindingText('loadError') }
}
async function save() {
 const loadedStatus = status.value
 if (busy.value || !loadedStatus?.bootstrap_ready) return
 busy.value = true; error.value = ''; notice.value = ''
 const mutation = saveMutationFor(loadedStatus.revision, baseURL.value.trim(), code.value.trim())
 try {
  status.value = await stepUp.run(() => bindUnifiedPayment(mutation.baseURL, mutation.bindingCode, mutation.revision, mutation.idempotencyKey))
  code.value = ''; clearPendingMutations(); notice.value = bindingText('saved')
 } catch (err) { if (!isStepUpCancelled(err)) error.value = bindingText('failed') }
 finally { busy.value = false }
}
async function manual() {
 const loadedStatus = status.value
 if (busy.value || !loadedStatus) return
 busy.value = true; error.value = ''; notice.value = ''
 const mutation = manualMutationFor(loadedStatus.revision)
 try {
  status.value = await stepUp.run(() => useManualUnifiedPayment(mutation.revision, mutation.idempotencyKey))
  code.value = ''; clearPendingMutations(); notice.value = bindingText('manualApplied')
 }
 catch (err) { if (!isStepUpCancelled(err)) error.value = bindingText('failed') }
 finally { busy.value = false }
}
onMounted(load)
</script>

<template>
 <section class="mt-4 min-w-0 border-t border-primary-200 pt-4 dark:border-primary-900/60" aria-labelledby="unified-binding-title">
  <h4 id="unified-binding-title" class="text-sm font-medium text-gray-900 dark:text-white">{{ bindingText('title') }}</h4>
  <p class="mt-1 text-xs text-gray-600 dark:text-gray-400">{{ bindingText('hint') }}</p>
  <p v-if="error" role="alert" class="mt-2 text-sm text-red-700 dark:text-red-300">{{ error }} <button v-if="!status" type="button" class="underline" @click="load">{{ bindingText('retry') }}</button></p>
  <template v-if="status">
   <p v-if="!status.bootstrap_ready" class="mt-2 text-sm text-amber-800 dark:text-amber-300">{{ bindingText('bootstrap') }}</p>
   <div class="mt-3 grid min-w-0 gap-3 sm:grid-cols-2">
    <label class="min-w-0 text-sm text-gray-700 dark:text-gray-300" for="unified-binding-domain">{{ bindingText('domain') }}
     <input id="unified-binding-domain" v-model="baseURL" type="url" :disabled="busy" class="input mt-1 w-full" spellcheck="false" autocomplete="off" />
    </label>
    <label class="min-w-0 text-sm text-gray-700 dark:text-gray-300" for="unified-binding-code">{{ bindingText('code') }}
     <input id="unified-binding-code" v-model="code" type="password" :disabled="busy" class="input mt-1 w-full" autocomplete="off" maxlength="43" />
    </label>
   </div>
   <dl class="mt-3 space-y-1 break-all text-xs text-gray-600 dark:text-gray-400">
    <div><dt class="inline font-medium">{{ bindingText('app') }}: </dt><dd class="inline">{{ status.app_id || '—' }} · {{ status.environment || '—' }}</dd></div>
    <div v-if="status.runtime_state"><dt class="inline font-medium">{{ bindingText('runtimeState') }}: </dt><dd class="inline font-medium" :class="runtimeStateTone(status.runtime_state)">{{ runtimeStateLabel(status.runtime_state) }}<span v-if="status.runtime_reason" class="ml-1 font-mono text-[11px] opacity-80">({{ status.runtime_reason }})</span></dd></div>
    <div v-if="status.webhook_key_ids?.length"><dt class="inline font-medium">{{ bindingText('webhookKeys') }}: </dt><dd class="inline font-mono text-[11px]">{{ status.webhook_key_ids.join(', ') }}</dd></div>
    <div><dt class="inline font-medium">{{ bindingText('returns') }}: </dt><dd class="inline">{{ (status.return_urls?.length ? status.return_urls.join(', ') : status.return_url) || '—' }}</dd></div>
    <div><dt class="inline font-medium">{{ bindingText('webhook') }}: </dt><dd class="inline">{{ status.webhook_url || '—' }}</dd></div>
   </dl>
   <div class="mt-3 flex flex-wrap gap-2">
    <button type="button" class="btn btn-primary" :disabled="busy || !status.bootstrap_ready" @click="save">{{ busy ? bindingText('busy') : bindingText('save') }}</button>
    <button v-if="status.configured" type="button" class="btn btn-secondary" :disabled="busy" @click="manual">{{ bindingText('manual') }}</button>
   </div>
   <p v-if="status.pending_restart" role="status" class="mt-3 text-sm text-amber-800 dark:text-amber-300">{{ bindingText('pending') }}</p>
   <p v-else-if="notice" role="status" class="mt-3 text-sm text-emerald-800 dark:text-emerald-300">{{ notice }}</p>
   <p v-else-if="status.configured" class="mt-3 text-xs text-gray-600 dark:text-gray-400">{{ bindingText('configured') }}</p>
   <p v-if="!status.runtime_enabled" class="mt-2 text-xs text-gray-600 dark:text-gray-400">{{ bindingText('disabled') }}</p>
   <p class="mt-2 text-xs text-gray-500 dark:text-gray-400">{{ bindingText('manualHint') }}</p>
  </template>
  <TotpStepUpDialog :controller="stepUp" />
 </section>
</template>
