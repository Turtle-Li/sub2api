<template>
  <AuthLayout>
    <div class="space-y-6">
      <!-- Top Back Action & Progress -->
      <div class="space-y-4">
        <router-link
          to="/login"
          class="pr-back-link inline-flex items-center gap-1.5 text-xs font-medium transition-colors"
        >
          <Icon name="arrowLeft" size="xs" />
          <span>{{ t('auth.backToLogin') }}</span>
        </router-link>

        <PasswordRecoverySteps
          v-if="!isRecoveryDisabled"
          :current-step="1"
          :step1-completed="isSubmitted"
        />
      </div>

      <Transition name="pr-stage" mode="out-in">
        <!-- Disabled State (only when public settings explicitly report disabled) -->
        <div
          v-if="isRecoveryDisabled"
          key="disabled"
          class="space-y-5"
          data-test="forgot-password-disabled"
        >
          <div class="space-y-3">
            <div class="pr-emblem pr-emblem--amber" aria-hidden="true">
              <Icon name="lock" size="lg" />
            </div>
            <div>
              <h2 class="pr-heading">
                {{ t('auth.passwordRecovery.disabledHeading') }}
              </h2>
              <p class="pr-subheading">
                {{ t('auth.passwordRecovery.disabledDescription') }}
              </p>
            </div>
          </div>

          <router-link to="/login" class="btn btn-primary w-full">
            <Icon name="arrowLeft" size="sm" class="mr-2" />
            {{ t('auth.backToLogin') }}
          </router-link>
        </div>

        <!-- Submitted State -->
        <div
          v-else-if="isSubmitted"
          key="submitted"
          class="space-y-5"
          data-test="forgot-password-submitted"
        >
          <div class="space-y-3">
            <div class="pr-emblem pr-emblem--ok" aria-hidden="true">
              <Icon name="mail" size="lg" />
            </div>
            <div>
              <h2 class="pr-heading">
                {{ t('auth.passwordRecovery.sentHeading') }}
              </h2>
              <p class="pr-subheading">
                {{ t('auth.passwordRecovery.sentLead') }}
              </p>
            </div>
          </div>

          <!-- Sent Email Pill -->
          <div class="pr-email-chip" data-test="submitted-email-display">
            <Icon name="mail" size="sm" class="pr-email-chip-icon shrink-0" />
            <span class="truncate font-mono text-[13px] font-medium">{{ submittedEmail }}</span>
          </div>

          <!-- Actionable Checklist -->
          <div class="pr-surface-panel space-y-2.5">
            <p class="text-xs font-semibold pr-panel-title">
              {{ t('auth.passwordRecovery.sentChecklistTitle') }}
            </p>
            <ul class="space-y-1.5 text-xs leading-relaxed pr-panel-list">
              <li class="flex items-start gap-2">
                <Icon name="infoCircle" size="xs" class="mt-0.5 shrink-0 opacity-75" />
                <span>{{ t('auth.passwordRecovery.sentChecklistSpam') }}</span>
              </li>
              <li class="flex items-start gap-2">
                <Icon name="clock" size="xs" class="mt-0.5 shrink-0 opacity-75" />
                <span>{{ t('auth.passwordRecovery.sentChecklistValidity') }}</span>
              </li>
            </ul>
          </div>

          <!-- Captcha Widget when resending -->
          <div v-if="captchaEnabled">
            <TurnstileWidget
              ref="turnstileRef"
              :turnstile-enabled="turnstileEnabled"
              :turnstile-site-key="turnstileSiteKey"
              :tencent-enabled="tencentCaptchaEnabled"
              :tencent-app-id="tencentCaptchaAppId"
              :tencent-region="tencentCaptchaRegion"
              :aliyun-enabled="aliyunCaptchaEnabled"
              :aliyun-scene-id="aliyunCaptchaSceneId"
              :aliyun-prefix="aliyunCaptchaPrefix"
              :aliyun-region="aliyunCaptchaRegion"
              @verify="onTurnstileVerify"
              @expire="onTurnstileExpire"
              @error="onTurnstileError"
            />
          </div>

          <!-- Inline Error on Resend -->
          <div v-if="errorMessage" role="alert" class="pr-alert pr-alert--error">
            <Icon name="exclamationCircle" size="sm" class="mt-0.5 shrink-0" />
            <span>{{ errorMessage }}</span>
          </div>

          <!-- Primary & Secondary Actions -->
          <div class="space-y-2.5">
            <a
              v-if="webmailProvider"
              :href="webmailProvider.url"
              target="_blank"
              rel="noopener noreferrer"
              class="btn btn-primary w-full"
              data-test="open-webmail-btn"
            >
              <span>{{ t('auth.passwordRecovery.openInbox', { provider: webmailProvider.name }) }}</span>
              <Icon name="externalLink" size="sm" class="ml-2" />
            </a>

            <router-link v-else to="/login" class="btn btn-primary w-full">
              <Icon name="arrowLeft" size="sm" class="mr-2" />
              {{ t('auth.backToLogin') }}
            </router-link>

            <div class="grid grid-cols-2 gap-2.5">
              <button
                type="button"
                class="btn btn-secondary w-full text-xs"
                :disabled="isLoading || resendCooldown > 0 || (turnstileEnabled && !turnstileToken)"
                data-test="resend-reset-email-btn"
                @click="handleResend"
              >
                <Icon
                  name="refresh"
                  size="xs"
                  class="mr-1.5"
                  :class="{ 'animate-spin': isLoading }"
                />
                <span>
                  {{
                    resendCooldown > 0
                      ? t('auth.passwordRecovery.resendInSeconds', { seconds: resendCooldown })
                      : t('auth.passwordRecovery.resendEmail')
                  }}
                </span>
              </button>

              <button
                type="button"
                class="btn btn-secondary w-full text-xs"
                :disabled="isLoading"
                data-test="change-email-btn"
                @click="handleChangeEmail"
              >
                <Icon name="edit" size="xs" class="mr-1.5" />
                <span>{{ t('auth.passwordRecovery.changeEmail') }}</span>
              </button>
            </div>
          </div>
        </div>

        <!-- Form State -->
        <div v-else key="form" class="space-y-5">
          <!-- Title -->
          <div>
            <h2 class="pr-heading">
              {{ t('auth.passwordRecovery.forgotHeading') }}
            </h2>
            <p class="pr-subheading">
              {{ t('auth.passwordRecovery.forgotSubheading') }}
            </p>
          </div>

          <form @submit.prevent="handleSubmit" class="space-y-4" novalidate>
            <!-- Email Input -->
            <div>
              <label for="email" class="input-label">
                {{ t('auth.emailLabel') }}
              </label>
              <div class="relative">
                <div class="pointer-events-none absolute inset-y-0 left-0 flex items-center pl-3.5">
                  <Icon name="mail" size="md" class="pr-field-icon" />
                </div>
                <input
                  id="email"
                  v-model="formData.email"
                  type="email"
                  required
                  autofocus
                  autocomplete="email"
                  :disabled="isLoading"
                  :aria-invalid="Boolean(errors.email)"
                  :aria-describedby="errors.email ? 'forgot-email-error' : 'forgot-email-note'"
                  class="input pl-11"
                  :class="[
                    formData.email ? 'pr-10' : '',
                    { 'input-error': errors.email }
                  ]"
                  :placeholder="t('auth.passwordRecovery.emailPlaceholder')"
                  @input="onEmailInput"
                />
                <button
                  v-if="formData.email && !isLoading"
                  type="button"
                  class="pr-clear-btn absolute inset-y-0 right-0 flex items-center pr-3 transition-colors"
                  :aria-label="t('auth.passwordRecovery.clearEmail')"
                  @click="clearEmail"
                >
                  <Icon name="x" size="sm" />
                </button>
              </div>

              <p
                v-if="errors.email"
                id="forgot-email-error"
                role="alert"
                class="mt-1.5 flex items-center gap-1.5 text-xs pr-inline-error"
              >
                <Icon name="exclamationCircle" size="xs" class="shrink-0" />
                <span>{{ errors.email }}</span>
              </p>
              <p v-else id="forgot-email-note" class="mt-1.5 text-xs pr-helper-note">
                {{ t('auth.passwordRecovery.linkValidityNote') }}
              </p>
            </div>

            <!-- Captcha Widget -->
            <div v-if="captchaEnabled">
              <TurnstileWidget
                ref="turnstileRef"
                :turnstile-enabled="turnstileEnabled"
                :turnstile-site-key="turnstileSiteKey"
                :tencent-enabled="tencentCaptchaEnabled"
                :tencent-app-id="tencentCaptchaAppId"
                :tencent-region="tencentCaptchaRegion"
                :aliyun-enabled="aliyunCaptchaEnabled"
                :aliyun-scene-id="aliyunCaptchaSceneId"
                :aliyun-prefix="aliyunCaptchaPrefix"
                :aliyun-region="aliyunCaptchaRegion"
                @verify="onTurnstileVerify"
                @expire="onTurnstileExpire"
                @error="onTurnstileError"
              />
              <p
                v-if="errors.turnstile"
                role="alert"
                class="mt-1.5 flex items-center gap-1.5 text-xs pr-inline-error"
              >
                <Icon name="exclamationCircle" size="xs" class="shrink-0" />
                <span>{{ errors.turnstile }}</span>
              </p>
            </div>

            <!-- Inline Server Error -->
            <div v-if="errorMessage" role="alert" class="pr-alert pr-alert--error">
              <Icon name="exclamationCircle" size="sm" class="mt-0.5 shrink-0" />
              <span>{{ errorMessage }}</span>
            </div>

            <!-- Submit Button -->
            <button
              type="submit"
              :disabled="isLoading || (turnstileEnabled && !turnstileToken)"
              class="btn btn-primary w-full"
            >
              <svg
                v-if="isLoading"
                class="-ml-1 mr-2 h-4 w-4 animate-spin"
                fill="none"
                viewBox="0 0 24 24"
                aria-hidden="true"
              >
                <circle
                  class="opacity-25"
                  cx="12"
                  cy="12"
                  r="10"
                  stroke="currentColor"
                  stroke-width="4"
                ></circle>
                <path
                  class="opacity-75"
                  fill="currentColor"
                  d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"
                ></path>
              </svg>
              <Icon v-else name="mail" size="sm" class="mr-2" />
              <span>{{ isLoading ? t('auth.sendingResetLink') : t('auth.sendResetLink') }}</span>
            </button>
          </form>
        </div>
      </Transition>
    </div>

    <!-- Footer -->
    <template #footer>
      <p class="pr-footer-copy">
        {{ t('auth.rememberedPassword') }}
        <router-link
          to="/login"
          class="font-medium text-violet-600 transition-colors hover:text-violet-500 dark:text-violet-300 dark:hover:text-violet-200"
        >
          {{ t('auth.signIn') }}
        </router-link>
      </p>
    </template>
  </AuthLayout>
</template>

<script setup lang="ts">
import { computed, ref, reactive, onBeforeUnmount, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { AuthLayout } from '@/components/layout'
import PasswordRecoverySteps from '@/components/auth/PasswordRecoverySteps.vue'
import Icon from '@/components/icons/Icon.vue'
import TurnstileWidget from '@/components/CaptchaChallenge.vue'
import { useAppStore } from '@/stores'
import { getPublicSettings, forgotPassword } from '@/api/auth'
import { isValidRecoveryEmail, resolveWebmailProvider } from '@/utils/passwordRecovery'

const RESEND_COOLDOWN_SECONDS = 60

const { t, locale } = useI18n()

// ==================== Stores ====================

const appStore = useAppStore()

// ==================== State ====================

const isLoading = ref<boolean>(false)
const isSubmitted = ref<boolean>(false)
const submittedEmail = ref<string>('')
const errorMessage = ref<string>('')
const resendCooldown = ref<number>(0)
let cooldownTimer: ReturnType<typeof setInterval> | null = null

// Public settings
const settingsLoaded = ref<boolean>(false)
const passwordResetEnabled = ref<boolean | null>(null)
const backendModeEnabled = ref<boolean>(false)
const turnstileEnabled = ref<boolean>(false)
const turnstileSiteKey = ref<string>('')
const tencentCaptchaEnabled = ref<boolean>(false)
const tencentCaptchaAppId = ref<string>('')
const tencentCaptchaRegion = ref<string>('cn')
const aliyunCaptchaEnabled = ref<boolean>(false)
const aliyunCaptchaSceneId = ref<string>('')
const aliyunCaptchaPrefix = ref<string>('')
const aliyunCaptchaRegion = ref<string>('cn')

// Captcha
const turnstileRef = ref<InstanceType<typeof TurnstileWidget> | null>(null)
const turnstileToken = ref<string>('')
const tencentCaptchaRandstr = ref<string>('')

const isRecoveryDisabled = computed(
  () => settingsLoaded.value && (passwordResetEnabled.value === false || backendModeEnabled.value)
)

const aliyunCaptchaReady = computed(
  () =>
    aliyunCaptchaEnabled.value &&
    Boolean(aliyunCaptchaSceneId.value) &&
    Boolean(aliyunCaptchaPrefix.value)
)

// 动作触发式验证码（腾讯/阿里云）：提交时弹窗验证
const actionCaptchaEnabled = computed(
  () =>
    (tencentCaptchaEnabled.value && Boolean(tencentCaptchaAppId.value)) ||
    aliyunCaptchaReady.value
)

const captchaEnabled = computed(
  () =>
    (turnstileEnabled.value && Boolean(turnstileSiteKey.value)) || actionCaptchaEnabled.value
)

const formData = reactive({
  email: ''
})

const errors = reactive({
  email: '',
  turnstile: ''
})

const webmailProvider = computed(() =>
  resolveWebmailProvider(submittedEmail.value, locale?.value)
)

const validationToastMessage = computed(() => errors.email || errors.turnstile || '')

watch(validationToastMessage, (value, previousValue) => {
  if (value && value !== previousValue) {
    appStore.showError(value)
  }
})

// ==================== Helpers ====================

function stopCooldownTimer(): void {
  if (cooldownTimer) {
    clearInterval(cooldownTimer)
    cooldownTimer = null
  }
}

function startCooldownTimer(): void {
  stopCooldownTimer()
  resendCooldown.value = RESEND_COOLDOWN_SECONDS
  cooldownTimer = setInterval(() => {
    if (resendCooldown.value <= 1) {
      resendCooldown.value = 0
      stopCooldownTimer()
      return
    }
    resendCooldown.value -= 1
  }, 1000)
}

function readPrefilledEmail(): string {
  if (typeof window === 'undefined') return ''
  try {
    const raw = new URLSearchParams(window.location.search).get('email') || ''
    return raw.trim()
  } catch {
    return ''
  }
}

function onEmailInput(): void {
  if (errors.email) errors.email = ''
  if (errorMessage.value) errorMessage.value = ''
}

function clearEmail(): void {
  formData.email = ''
  errors.email = ''
  errorMessage.value = ''
}

// ==================== Lifecycle ====================

onMounted(async () => {
  const prefilled = readPrefilledEmail()
  if (prefilled && !formData.email) {
    formData.email = prefilled
  }

  try {
    const settings = await getPublicSettings()
    if (typeof settings.password_reset_enabled === 'boolean') {
      passwordResetEnabled.value = settings.password_reset_enabled
    }
    backendModeEnabled.value = settings.backend_mode_enabled === true
    turnstileEnabled.value = settings.turnstile_enabled === true
    turnstileSiteKey.value = settings.turnstile_site_key || ''
    tencentCaptchaEnabled.value = settings.tencent_captcha_enabled === true
    tencentCaptchaAppId.value = settings.tencent_captcha_app_id || ''
    tencentCaptchaRegion.value = settings.tencent_captcha_region || 'cn'
    aliyunCaptchaEnabled.value = settings.aliyun_captcha_enabled === true
    aliyunCaptchaSceneId.value = settings.aliyun_captcha_scene_id || ''
    aliyunCaptchaPrefix.value = settings.aliyun_captcha_prefix || ''
    aliyunCaptchaRegion.value = settings.aliyun_captcha_region || 'cn'
    settingsLoaded.value = true
  } catch (error) {
    console.error('Failed to load public settings:', error)
  }
})

onBeforeUnmount(() => {
  stopCooldownTimer()
})

// ==================== Captcha Handlers ====================

function onTurnstileVerify(token: string, randstr = ''): void {
  turnstileToken.value = token
  tencentCaptchaRandstr.value = randstr
  errors.turnstile = ''
}

function onTurnstileExpire(): void {
  turnstileToken.value = ''
  tencentCaptchaRandstr.value = ''
  errors.turnstile = t('auth.turnstileExpired')
}

function onTurnstileError(): void {
  turnstileToken.value = ''
  tencentCaptchaRandstr.value = ''
  errors.turnstile = t('auth.turnstileFailed')
}

function resetCaptchaProof(): void {
  turnstileRef.value?.reset()
  turnstileToken.value = ''
  tencentCaptchaRandstr.value = ''
  errors.turnstile = ''
}

async function acquireActionProof(): Promise<boolean> {
  if (!actionCaptchaEnabled.value) return true

  const proof = await turnstileRef.value?.verifyAction()
  if (!proof) return false

  turnstileToken.value = proof.token
  tencentCaptchaRandstr.value = proof.randstr
  return true
}

// ==================== Validation ====================

function validateForm(): boolean {
  errors.email = ''
  errors.turnstile = ''

  let isValid = true
  const trimmedEmail = formData.email.trim()

  if (!trimmedEmail) {
    errors.email = t('auth.emailRequired')
    isValid = false
  } else if (!isValidRecoveryEmail(trimmedEmail)) {
    errors.email = t('auth.invalidEmail')
    isValid = false
  }

  if (turnstileEnabled.value && !turnstileToken.value) {
    errors.turnstile = t('auth.completeVerification')
    isValid = false
  }

  return isValid
}

// ==================== Form Handlers ====================

async function submitResetRequest(targetEmail: string): Promise<void> {
  errorMessage.value = ''

  if (!(await acquireActionProof())) {
    return
  }

  isLoading.value = true

  try {
    await forgotPassword({
      email: targetEmail,
      turnstile_token:
        turnstileEnabled.value || aliyunCaptchaEnabled.value ? turnstileToken.value : undefined,
      tencent_captcha_ticket: tencentCaptchaEnabled.value ? turnstileToken.value : undefined,
      tencent_captcha_randstr: tencentCaptchaEnabled.value ? tencentCaptchaRandstr.value : undefined
    })

    submittedEmail.value = targetEmail
    isSubmitted.value = true
    startCooldownTimer()
    appStore.showSuccess(t('auth.resetEmailSent'))
  } catch (error: unknown) {
    const err = error as { message?: string; response?: { data?: { detail?: string } } }

    if (err.response?.data?.detail) {
      errorMessage.value = err.response.data.detail
    } else if (err.message) {
      errorMessage.value = err.message
    } else {
      errorMessage.value = t('auth.sendResetLinkFailed')
    }

    appStore.showError(errorMessage.value)
  } finally {
    if (captchaEnabled.value) {
      resetCaptchaProof()
    }
    isLoading.value = false
  }
}

async function handleSubmit(): Promise<void> {
  errorMessage.value = ''

  if (!validateForm()) {
    return
  }

  const normalizedEmail = formData.email.trim()
  formData.email = normalizedEmail
  await submitResetRequest(normalizedEmail)
}

async function handleResend(): Promise<void> {
  if (isLoading.value || resendCooldown.value > 0) return
  if (turnstileEnabled.value && !turnstileToken.value) {
    errors.turnstile = t('auth.completeVerification')
    return
  }
  await submitResetRequest(submittedEmail.value || formData.email.trim())
}

function handleChangeEmail(): void {
  errorMessage.value = ''
  errors.email = ''
  isSubmitted.value = false
  stopCooldownTimer()
  resendCooldown.value = 0
}
</script>

<style scoped>
.pr-back-link {
  color: var(--us-text-secondary, #aeb6c8);
}

.pr-back-link:hover {
  color: var(--us-text-primary, #f4f6fb);
}

.pr-heading {
  font-size: 1.45rem;
  line-height: 1.28;
  font-weight: 600;
  letter-spacing: -0.02em;
  color: var(--us-text-primary, #f4f6fb);
}

.pr-subheading {
  margin-top: 0.45rem;
  font-size: 0.875rem;
  line-height: 1.55;
  color: var(--us-text-secondary, #aeb6c8);
}

.pr-emblem {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2.75rem;
  height: 2.75rem;
  border-radius: 14px;
  border: 1px solid transparent;
}

.pr-emblem--ok {
  background-color: rgba(52, 211, 153, 0.14);
  border-color: rgba(52, 211, 153, 0.3);
  color: #34d399;
}

.pr-emblem--amber {
  background-color: rgba(251, 191, 36, 0.13);
  border-color: rgba(251, 191, 36, 0.28);
  color: #fbbf24;
}

.pr-email-chip {
  display: flex;
  align-items: center;
  gap: 0.625rem;
  padding: 0.7rem 0.9rem;
  border-radius: 12px;
  border: 1px solid var(--us-border-accent, rgba(167, 139, 250, 0.36));
  background: rgba(139, 92, 246, 0.1);
  color: var(--us-text-primary, #f4f6fb);
}

.pr-email-chip-icon {
  color: var(--us-accent, #a78bfa);
}

.pr-surface-panel {
  border-radius: 14px;
  border: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.09));
  background: rgba(255, 255, 255, 0.035);
  padding: 0.9rem 1rem;
}

.pr-panel-title {
  color: var(--us-text-primary, #f4f6fb);
}

.pr-panel-list {
  color: var(--us-text-secondary, #aeb6c8);
}

.pr-field-icon {
  color: var(--us-text-muted, #7f899f);
}

.pr-clear-btn {
  color: var(--us-text-muted, #7f899f);
}

.pr-clear-btn:hover {
  color: var(--us-text-primary, #f4f6fb);
}

.pr-helper-note {
  color: var(--us-text-muted, #7f899f);
}

.pr-inline-error {
  color: #fda4af;
}

.pr-alert {
  display: flex;
  align-items: flex-start;
  gap: 0.55rem;
  border-radius: 12px;
  border: 1px solid transparent;
  padding: 0.7rem 0.85rem;
  font-size: 0.8125rem;
  line-height: 1.45;
}

.pr-alert--error {
  background: rgba(244, 63, 94, 0.12);
  border-color: rgba(251, 113, 133, 0.28);
  color: #fecdd3;
}

.pr-footer-copy {
  color: var(--us-text-secondary, #aeb6c8);
}

/* Light theme refinements */
:global([data-user-theme='light']) .pr-emblem--ok {
  background-color: rgba(5, 150, 105, 0.1);
  border-color: rgba(5, 150, 105, 0.24);
  color: #059669;
}

:global([data-user-theme='light']) .pr-emblem--amber {
  background-color: rgba(217, 119, 6, 0.1);
  border-color: rgba(217, 119, 6, 0.24);
  color: #b45309;
}

:global([data-user-theme='light']) .pr-email-chip {
  background: rgba(99, 102, 241, 0.07);
  border-color: rgba(99, 102, 241, 0.22);
}

:global([data-user-theme='light']) .pr-surface-panel {
  background: rgba(15, 23, 42, 0.03);
  border-color: rgba(15, 23, 42, 0.08);
}

:global([data-user-theme='light']) .pr-inline-error {
  color: #be123c;
}

:global([data-user-theme='light']) .pr-alert--error {
  background: rgba(244, 63, 94, 0.08);
  border-color: rgba(225, 29, 72, 0.22);
  color: #9f1239;
}

/* Smooth stage transition */
.pr-stage-enter-active,
.pr-stage-leave-active {
  transition: opacity 220ms cubic-bezier(0.16, 1, 0.3, 1), transform 220ms cubic-bezier(0.16, 1, 0.3, 1);
}

.pr-stage-enter-from {
  opacity: 0;
  transform: translateY(6px);
}

.pr-stage-leave-to {
  opacity: 0;
  transform: translateY(-4px);
}

@media (prefers-reduced-motion: reduce) {
  .pr-stage-enter-active,
  .pr-stage-leave-active {
    transition: none;
  }
}
</style>
