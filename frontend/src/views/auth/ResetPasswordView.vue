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
          v-if="!isInvalidLink && !isTokenExpired"
          :current-step="2"
          :completed="isSuccess"
          :step1-completed="true"
        />
      </div>

      <Transition name="pr-stage" mode="out-in">
        <!-- Invalid or Expired Link State -->
        <div
          v-if="isInvalidLink || isTokenExpired"
          key="invalid"
          class="space-y-5"
          data-test="reset-password-invalid"
        >
          <div class="space-y-3">
            <div class="pr-emblem pr-emblem--amber" aria-hidden="true">
              <Icon name="exclamationTriangle" size="lg" />
            </div>
            <div>
              <h2 class="pr-heading">
                {{ t('auth.passwordRecovery.invalidHeading') }}
              </h2>
              <p class="pr-subheading">
                {{
                  isTokenExpired
                    ? t('auth.passwordRecovery.expiredBanner')
                    : t('auth.passwordRecovery.invalidDescription')
                }}
              </p>
            </div>
          </div>

          <div v-if="email" class="pr-account-box">
            <span class="pr-account-label">{{ t('auth.passwordRecovery.accountLabel') }}</span>
            <div class="mt-1 flex items-center gap-2 min-w-0">
              <Icon name="mail" size="sm" class="pr-account-icon shrink-0" />
              <span class="truncate font-mono text-[13px] font-medium pr-account-email">
                {{ email }}
              </span>
            </div>
          </div>

          <div class="space-y-2.5">
            <router-link
              :to="forgotPasswordLink"
              class="btn btn-primary w-full"
              data-test="request-new-link-btn"
            >
              <Icon name="refresh" size="sm" class="mr-2" />
              <span>{{ t('auth.passwordRecovery.requestNewLink') }}</span>
            </router-link>

            <router-link to="/login" class="btn btn-secondary w-full">
              <Icon name="arrowLeft" size="sm" class="mr-2" />
              <span>{{ t('auth.backToLogin') }}</span>
            </router-link>
          </div>
        </div>

        <!-- Success State -->
        <div
          v-else-if="isSuccess"
          key="success"
          class="space-y-5"
          data-test="reset-password-success"
        >
          <div class="space-y-3">
            <div class="pr-emblem pr-emblem--ok" aria-hidden="true">
              <Icon name="checkCircle" size="lg" />
            </div>
            <div>
              <h2 class="pr-heading">
                {{ t('auth.passwordRecovery.successHeading') }}
              </h2>
              <p class="pr-subheading">
                {{ t('auth.passwordRecovery.successDescription') }}
              </p>
            </div>
          </div>

          <div v-if="email" class="pr-account-box">
            <span class="pr-account-label">{{ t('auth.passwordRecovery.accountLabel') }}</span>
            <div class="mt-1 flex items-center gap-2 min-w-0">
              <Icon name="mail" size="sm" class="pr-account-icon shrink-0" />
              <span class="truncate font-mono text-[13px] font-medium pr-account-email">
                {{ email }}
              </span>
            </div>
          </div>

          <div class="space-y-3">
            <router-link
              to="/login"
              class="btn btn-primary w-full"
              data-test="go-to-login-btn"
            >
              <Icon name="login" size="sm" class="mr-2" />
              <span>{{ t('auth.passwordRecovery.goToLoginNow') }}</span>
            </router-link>

            <p v-if="redirectCountdown > 0" class="text-center text-xs tabular-nums pr-helper-note">
              {{ t('auth.passwordRecovery.redirectingInSeconds', { seconds: redirectCountdown }) }}
            </p>
          </div>
        </div>

        <!-- Form State -->
        <div v-else key="form" class="space-y-5" data-test="reset-password-form-stage">
          <div>
            <h2 class="pr-heading">
              {{ t('auth.passwordRecovery.resetHeading') }}
            </h2>
            <p class="pr-subheading">
              {{ t('auth.passwordRecovery.resetSubheading') }}
            </p>
          </div>

          <!-- Account Identity Context -->
          <div class="pr-account-box" data-test="reset-account-email">
            <span class="pr-account-label">{{ t('auth.passwordRecovery.accountLabel') }}</span>
            <div class="mt-1 flex items-center gap-2 min-w-0">
              <Icon name="mail" size="sm" class="pr-account-icon shrink-0" />
              <span class="truncate font-mono text-[13px] font-medium pr-account-email">
                {{ email }}
              </span>
            </div>
          </div>

          <form @submit.prevent="handleSubmit" class="space-y-4" novalidate>
            <!-- New Password Input -->
            <div>
              <label for="password" class="input-label">
                {{ t('auth.newPassword') }}
              </label>
              <div class="relative">
                <div class="pointer-events-none absolute inset-y-0 left-0 flex items-center pl-3.5">
                  <Icon name="lock" size="md" class="pr-field-icon" />
                </div>
                <input
                  id="password"
                  v-model="formData.password"
                  :type="showPassword ? 'text' : 'password'"
                  required
                  autofocus
                  autocomplete="new-password"
                  :disabled="isLoading"
                  :aria-invalid="Boolean(errors.password)"
                  :aria-describedby="errors.password ? 'reset-password-error' : 'reset-password-strength'"
                  class="input pl-11 pr-11"
                  :class="{ 'input-error': errors.password }"
                  :placeholder="t('auth.newPasswordPlaceholder')"
                  @input="onPasswordInput"
                />
                <button
                  type="button"
                  :aria-label="
                    showPassword
                      ? t('auth.passwordRecovery.hidePassword')
                      : t('auth.passwordRecovery.showPassword')
                  "
                  class="pr-eye-btn absolute inset-y-0 right-0 flex items-center pr-3.5 transition-colors"
                  @click="showPassword = !showPassword"
                >
                  <Icon v-if="showPassword" name="eyeOff" size="md" />
                  <Icon v-else name="eye" size="md" />
                </button>
              </div>

              <p
                v-if="errors.password"
                id="reset-password-error"
                role="alert"
                class="mt-1.5 flex items-center gap-1.5 text-xs pr-inline-error"
              >
                <Icon name="exclamationCircle" size="xs" class="shrink-0" />
                <span>{{ errors.password }}</span>
              </p>

              <!-- Live Strength & Rules Meter -->
              <div
                id="reset-password-strength"
                class="mt-2.5 space-y-2"
                data-test="password-strength-meter"
              >
                <div v-if="formData.password" class="space-y-1.5">
                  <div class="flex items-center justify-between text-[11px]">
                    <span class="pr-helper-note">{{ t('auth.passwordRecovery.strengthLabel') }}</span>
                    <span class="font-medium" :class="strengthToneClass">
                      {{ strengthLabel }}
                    </span>
                  </div>
                  <div class="grid grid-cols-4 gap-1.5" aria-hidden="true">
                    <span
                      v-for="segment in 4"
                      :key="segment"
                      class="h-1 rounded-full transition-colors duration-200"
                      :class="
                        segment <= strength.level ? strengthBarClass : 'pr-strength-track'
                      "
                    ></span>
                  </div>
                </div>

                <ul class="flex flex-wrap gap-x-4 gap-y-1 text-xs">
                  <li
                    class="inline-flex items-center gap-1.5 transition-colors"
                    :class="strength.hasMinLength ? 'pr-rule-pass' : 'pr-rule-idle'"
                  >
                    <Icon
                      :name="strength.hasMinLength ? 'checkCircle' : 'infoCircle'"
                      size="xs"
                      class="shrink-0"
                    />
                    <span>{{ t('auth.passwordRecovery.ruleMinLength') }}</span>
                  </li>
                  <li
                    class="inline-flex items-center gap-1.5 transition-colors"
                    :class="strength.hasLetterAndDigit ? 'pr-rule-pass' : 'pr-rule-idle'"
                  >
                    <Icon
                      :name="strength.hasLetterAndDigit ? 'checkCircle' : 'infoCircle'"
                      size="xs"
                      class="shrink-0"
                    />
                    <span>{{ t('auth.passwordRecovery.ruleMixedChars') }}</span>
                  </li>
                </ul>
              </div>
            </div>

            <!-- Confirm Password Input -->
            <div>
              <label for="confirmPassword" class="input-label">
                {{ t('auth.confirmPassword') }}
              </label>
              <div class="relative">
                <div class="pointer-events-none absolute inset-y-0 left-0 flex items-center pl-3.5">
                  <Icon name="lock" size="md" class="pr-field-icon" />
                </div>
                <input
                  id="confirmPassword"
                  v-model="formData.confirmPassword"
                  :type="showConfirmPassword ? 'text' : 'password'"
                  required
                  autocomplete="new-password"
                  :disabled="isLoading"
                  :aria-invalid="Boolean(errors.confirmPassword)"
                  :aria-describedby="errors.confirmPassword ? 'reset-confirm-error' : undefined"
                  class="input pl-11 pr-11"
                  :class="{ 'input-error': errors.confirmPassword }"
                  :placeholder="t('auth.confirmPasswordPlaceholder')"
                  @input="onConfirmPasswordInput"
                />
                <button
                  type="button"
                  :aria-label="
                    showConfirmPassword
                      ? t('auth.passwordRecovery.hidePassword')
                      : t('auth.passwordRecovery.showPassword')
                  "
                  class="pr-eye-btn absolute inset-y-0 right-0 flex items-center pr-3.5 transition-colors"
                  @click="showConfirmPassword = !showConfirmPassword"
                >
                  <Icon v-if="showConfirmPassword" name="eyeOff" size="md" />
                  <Icon v-else name="eye" size="md" />
                </button>
              </div>

              <p
                v-if="errors.confirmPassword"
                id="reset-confirm-error"
                role="alert"
                class="mt-1.5 flex items-center gap-1.5 text-xs pr-inline-error"
              >
                <Icon name="exclamationCircle" size="xs" class="shrink-0" />
                <span>{{ errors.confirmPassword }}</span>
              </p>
              <p
                v-else-if="passwordsMatched"
                class="mt-1.5 flex items-center gap-1.5 text-xs pr-rule-pass"
              >
                <Icon name="checkCircle" size="xs" class="shrink-0" />
                <span>{{ t('auth.passwordRecovery.passwordsMatch') }}</span>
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
              :disabled="isLoading"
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
              <Icon v-else name="checkCircle" size="sm" class="mr-2" />
              <span>{{ isLoading ? t('auth.resettingPassword') : t('auth.resetPassword') }}</span>
            </button>

            <!-- Security Note -->
            <p class="flex items-start gap-2 text-xs leading-relaxed pr-helper-note">
              <Icon name="shield" size="xs" class="mt-0.5 shrink-0 opacity-80" />
              <span>{{ t('auth.passwordRecovery.sessionRevokeNote') }}</span>
            </p>
          </form>
        </div>
      </Transition>
    </div>

    <!-- Footer -->
    <template v-if="!isSuccess" #footer>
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
import { ref, reactive, computed, onBeforeUnmount, onMounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { AuthLayout } from '@/components/layout'
import PasswordRecoverySteps from '@/components/auth/PasswordRecoverySteps.vue'
import Icon from '@/components/icons/Icon.vue'
import { useAppStore } from '@/stores'
import { resetPassword } from '@/api/auth'
import { assessPasswordStrength } from '@/utils/passwordRecovery'

const SUCCESS_REDIRECT_SECONDS = 5

const { t } = useI18n()

// ==================== Router & Stores ====================

const route = useRoute()
const router = useRouter()
const appStore = useAppStore()

// ==================== State ====================

const isLoading = ref<boolean>(false)
const isSuccess = ref<boolean>(false)
const isTokenExpired = ref<boolean>(false)
const errorMessage = ref<string>('')
const showPassword = ref<boolean>(false)
const showConfirmPassword = ref<boolean>(false)
const redirectCountdown = ref<number>(0)
let redirectTimer: ReturnType<typeof setInterval> | null = null

function readQueryParam(value: unknown): string {
  if (Array.isArray(value)) {
    return typeof value[0] === 'string' ? value[0].trim() : ''
  }
  return typeof value === 'string' ? value.trim() : ''
}

// URL parameters (initialized synchronously to prevent initial invalid flash)
const email = ref<string>(readQueryParam(route.query?.email))
const token = ref<string>(readQueryParam(route.query?.token))

const formData = reactive({
  password: '',
  confirmPassword: ''
})

const errors = reactive({
  password: '',
  confirmPassword: ''
})

const validationToastMessage = computed(
  () => errors.password || errors.confirmPassword || ''
)

watch(validationToastMessage, (value, previousValue) => {
  if (value && value !== previousValue) {
    appStore.showError(value)
  }
})

watch(
  () => [route.query?.email, route.query?.token] as const,
  ([nextEmail, nextToken]) => {
    email.value = readQueryParam(nextEmail)
    token.value = readQueryParam(nextToken)
    isTokenExpired.value = false
  }
)

const isInvalidLink = computed(() => !email.value || !token.value)

const forgotPasswordLink = computed(() =>
  email.value ? { path: '/forgot-password', query: { email: email.value } } : '/forgot-password'
)

const strength = computed(() => assessPasswordStrength(formData.password))

const strengthLabel = computed(() => {
  switch (strength.value.level) {
    case 4:
      return t('auth.passwordRecovery.strengthStrong')
    case 3:
      return t('auth.passwordRecovery.strengthGood')
    case 2:
      return t('auth.passwordRecovery.strengthFair')
    default:
      return t('auth.passwordRecovery.strengthWeak')
  }
})

const strengthToneClass = computed(() => {
  switch (strength.value.level) {
    case 4:
      return 'pr-strength-text--strong'
    case 3:
      return 'pr-strength-text--good'
    case 2:
      return 'pr-strength-text--fair'
    default:
      return 'pr-strength-text--weak'
  }
})

const strengthBarClass = computed(() => {
  switch (strength.value.level) {
    case 4:
      return 'bg-emerald-400'
    case 3:
      return 'bg-sky-400'
    case 2:
      return 'bg-amber-400'
    default:
      return 'bg-rose-400'
  }
})

const passwordsMatched = computed(
  () =>
    Boolean(formData.confirmPassword) &&
    formData.password.length >= 6 &&
    formData.password === formData.confirmPassword
)

// ==================== Helpers ====================

function stopRedirectTimer(): void {
  if (redirectTimer) {
    clearInterval(redirectTimer)
    redirectTimer = null
  }
}

function startRedirectTimer(): void {
  stopRedirectTimer()
  redirectCountdown.value = SUCCESS_REDIRECT_SECONDS
  redirectTimer = setInterval(() => {
    if (redirectCountdown.value <= 1) {
      redirectCountdown.value = 0
      stopRedirectTimer()
      router.push('/login')
      return
    }
    redirectCountdown.value -= 1
  }, 1000)
}

function onPasswordInput(): void {
  if (errors.password) errors.password = ''
  if (errors.confirmPassword && formData.confirmPassword === formData.password) {
    errors.confirmPassword = ''
  }
  if (errorMessage.value) errorMessage.value = ''
}

function onConfirmPasswordInput(): void {
  if (errors.confirmPassword) errors.confirmPassword = ''
  if (errorMessage.value) errorMessage.value = ''
}

// ==================== Lifecycle ====================

onMounted(() => {
  if (!email.value || !token.value) {
    appStore.showError(t('auth.invalidResetLink'))
  }
})

onBeforeUnmount(() => {
  stopRedirectTimer()
})

// ==================== Validation ====================

function validateForm(): boolean {
  errors.password = ''
  errors.confirmPassword = ''

  let isValid = true

  if (!formData.password) {
    errors.password = t('auth.passwordRequired')
    isValid = false
  } else if (formData.password.length < 6) {
    errors.password = t('auth.passwordMinLength')
    isValid = false
  }

  if (!formData.confirmPassword) {
    errors.confirmPassword = t('auth.confirmPasswordRequired')
    isValid = false
  } else if (formData.password !== formData.confirmPassword) {
    errors.confirmPassword = t('auth.passwordsDoNotMatch')
    isValid = false
  }

  return isValid
}

// ==================== Form Handlers ====================

async function handleSubmit(): Promise<void> {
  errorMessage.value = ''

  if (!validateForm()) {
    return
  }

  isLoading.value = true

  try {
    await resetPassword({
      email: email.value,
      token: token.value,
      new_password: formData.password
    })

    isSuccess.value = true
    appStore.showSuccess(t('auth.passwordResetSuccess'))
    startRedirectTimer()
  } catch (error: unknown) {
    const err = error as { message?: string; response?: { data?: { detail?: string; code?: string } } }

    if (err.response?.data?.code === 'INVALID_RESET_TOKEN') {
      isTokenExpired.value = true
      errorMessage.value = t('auth.invalidOrExpiredToken')
    } else if (err.response?.data?.detail) {
      errorMessage.value = err.response.data.detail
    } else if (err.message) {
      errorMessage.value = err.message
    } else {
      errorMessage.value = t('auth.resetPasswordFailed')
    }

    appStore.showError(errorMessage.value)
  } finally {
    isLoading.value = false
  }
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

.pr-account-box {
  display: flex;
  flex-direction: column;
  border-radius: 12px;
  border: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.1));
  background: rgba(255, 255, 255, 0.038);
  padding: 0.68rem 0.9rem;
}

.pr-account-label {
  font-size: 11px;
  font-weight: 500;
  color: var(--us-text-muted, #7f899f);
}

.pr-account-icon {
  color: var(--us-accent, #a78bfa);
}

.pr-account-email {
  color: var(--us-text-primary, #f4f6fb);
}

.pr-field-icon {
  color: var(--us-text-muted, #7f899f);
}

.pr-eye-btn {
  color: var(--us-text-muted, #7f899f);
}

.pr-eye-btn:hover {
  color: var(--us-text-primary, #f4f6fb);
}

.pr-helper-note {
  color: var(--us-text-muted, #7f899f);
}

.pr-strength-track {
  background-color: rgba(255, 255, 255, 0.1);
}

.pr-strength-text--weak {
  color: #fda4af;
}

.pr-strength-text--fair {
  color: #fcd34d;
}

.pr-strength-text--good {
  color: #7dd3fc;
}

.pr-strength-text--strong {
  color: #6ee7b7;
}

.pr-rule-pass {
  color: #34d399;
}

.pr-rule-idle {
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

:global([data-user-theme='light']) .pr-account-box {
  background: rgba(15, 23, 42, 0.03);
  border-color: rgba(15, 23, 42, 0.09);
}

:global([data-user-theme='light']) .pr-strength-track {
  background-color: rgba(15, 23, 42, 0.1);
}

:global([data-user-theme='light']) .pr-strength-text--weak {
  color: #be123c;
}

:global([data-user-theme='light']) .pr-strength-text--fair {
  color: #b45309;
}

:global([data-user-theme='light']) .pr-strength-text--good {
  color: #0369a1;
}

:global([data-user-theme='light']) .pr-strength-text--strong {
  color: #047857;
}

:global([data-user-theme='light']) .pr-rule-pass {
  color: #059669;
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
