<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-sm"
      @click.self="handleClose"
    >
      <div
        class="w-full max-w-md rounded-2xl border border-gray-200 bg-white p-6 shadow-2xl dark:border-dark-700 dark:bg-dark-900"
        role="dialog"
        aria-modal="true"
      >
        <div class="flex items-start justify-between gap-3">
          <div>
            <h3 class="text-base font-semibold text-gray-900 dark:text-white">
              {{ title || t('rewards.common.captchaDialogTitle') }}
            </h3>
            <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">
              {{ description || t('rewards.common.captchaDialogDesc') }}
            </p>
          </div>
          <button
            type="button"
            class="rounded-lg p-1 text-gray-400 transition-colors hover:bg-gray-100 hover:text-gray-600 dark:hover:bg-dark-800"
            @click="handleClose"
          >
            <svg class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
              <path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" />
            </svg>
          </button>
        </div>

        <div class="mt-5">
          <div
            v-if="loadingChallenge"
            class="flex items-center justify-center rounded-xl border border-dashed border-gray-200 py-8 text-xs text-gray-500 dark:border-dark-700 dark:text-dark-400"
          >
            {{ t('rewards.common.loading') }}
          </div>

          <div
            v-else-if="captchaRequired && !captchaConfigured"
            class="rounded-xl border border-amber-200 bg-amber-50 p-3.5 text-xs text-amber-800 dark:border-amber-800/60 dark:bg-amber-950/30 dark:text-amber-200"
          >
            {{ t('rewards.common.captchaNotConfigured') }}
          </div>

          <div v-else class="space-y-4">
            <div v-if="captchaRequired && captchaConfigured" class="flex justify-center">
              <CaptchaChallenge
                ref="captchaRef"
                :turnstile-enabled="turnstileEnabled"
                :turnstile-site-key="turnstileSiteKey"
                :tencent-enabled="tencentEnabled"
                :tencent-app-id="tencentAppId"
                :tencent-region="tencentRegion"
                :aliyun-enabled="aliyunEnabled"
                :aliyun-scene-id="aliyunSceneId"
                :aliyun-prefix="aliyunPrefix"
                :aliyun-region="aliyunRegion"
                @verify="handleCaptchaVerify"
                @expire="handleCaptchaExpire"
                @error="handleCaptchaError"
              />
            </div>

            <p v-if="errorMessage" class="rounded-lg bg-red-50 px-3 py-2 text-xs text-red-600 dark:bg-red-950/30 dark:text-red-300">
              {{ errorMessage }}
            </p>
          </div>
        </div>

        <div class="mt-6 flex items-center justify-end gap-2.5">
          <button
            type="button"
            class="rounded-xl border border-gray-200 px-4 py-2 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50 dark:border-dark-700 dark:text-dark-200 dark:hover:bg-dark-800"
            :disabled="submitting"
            @click="handleClose"
          >
            {{ t('rewards.common.cancel') }}
          </button>
          <button
            type="button"
            class="rounded-xl bg-primary-600 px-4 py-2 text-sm font-medium text-white shadow-sm transition-colors hover:bg-primary-700 disabled:cursor-not-allowed disabled:opacity-50"
            :disabled="submitDisabled"
            @click="handleSubmit"
          >
            {{ submitting ? t('common.verifying') : t('rewards.common.confirmSubmit') }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import CaptchaChallenge from '@/components/CaptchaChallenge.vue'
import { getPublicSettings } from '@/api/auth'
import { rewardsAPI } from '@/api/rewards'
import type { CaptchaSubmission, RewardActionType } from '@/types/rewards'

const props = defineProps<{
  open: boolean
  action: RewardActionType
  captchaRequired: boolean
  title?: string
  description?: string
}>()

const emit = defineEmits<{
  close: []
  confirmed: [proof: CaptchaSubmission]
}>()

const { t } = useI18n()
const captchaRef = ref<InstanceType<typeof CaptchaChallenge> | null>(null)

const loadingChallenge = ref(false)
const submitting = ref(false)
const errorMessage = ref('')
const challengeId = ref('')
const challengeIssuedAt = ref(0)
const minDelayMs = ref(800)

const turnstileEnabled = ref(false)
const turnstileSiteKey = ref('')
const tencentEnabled = ref(false)
const tencentAppId = ref('')
const tencentRegion = ref('cn')
const aliyunEnabled = ref(false)
const aliyunSceneId = ref('')
const aliyunPrefix = ref('')
const aliyunRegion = ref('cn')

const turnstileToken = ref('')
const tencentTicket = ref('')
const tencentRandstr = ref('')
const aliyunParam = ref('')

const actionCaptchaEnabled = computed(
  () =>
    (tencentEnabled.value && Boolean(tencentAppId.value)) ||
    (aliyunEnabled.value && Boolean(aliyunSceneId.value) && Boolean(aliyunPrefix.value)),
)

const captchaConfigured = computed(
  () => (turnstileEnabled.value && Boolean(turnstileSiteKey.value)) || actionCaptchaEnabled.value,
)

const submitDisabled = computed(() => {
  if (loadingChallenge.value || submitting.value || !challengeId.value) return true
  if (!props.captchaRequired) return false
  if (!captchaConfigured.value) return true
  if (turnstileEnabled.value && Boolean(turnstileSiteKey.value) && !turnstileToken.value) return true
  return false
})

async function initializeModal() {
  loadingChallenge.value = true
  errorMessage.value = ''
  challengeId.value = ''
  turnstileToken.value = ''
  tencentTicket.value = ''
  tencentRandstr.value = ''
  aliyunParam.value = ''

  try {
    const [settings, challenge] = await Promise.all([
      getPublicSettings(),
      rewardsAPI.createChallenge(props.action),
    ])
    turnstileEnabled.value = Boolean(settings.turnstile_enabled)
    turnstileSiteKey.value = settings.turnstile_site_key || ''
    tencentEnabled.value = settings.tencent_captcha_enabled === true
    tencentAppId.value = settings.tencent_captcha_app_id || ''
    tencentRegion.value = settings.tencent_captcha_region || 'cn'
    aliyunEnabled.value = settings.aliyun_captcha_enabled === true
    aliyunSceneId.value = settings.aliyun_captcha_scene_id || ''
    aliyunPrefix.value = settings.aliyun_captcha_prefix || ''
    aliyunRegion.value = settings.aliyun_captcha_region || 'cn'

    challengeId.value = challenge.challenge_id
    minDelayMs.value = Math.max(0, Number(challenge.min_delay_ms || 0))
    challengeIssuedAt.value = Date.now()
  } catch (err: any) {
    errorMessage.value = err?.message || t('common.unknownError')
  } finally {
    loadingChallenge.value = false
  }
}

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      void initializeModal()
    } else {
      captchaRef.value?.reset()
    }
  },
)

function handleCaptchaVerify(tokenOrTicket: string, randstr = '') {
  errorMessage.value = ''
  if (turnstileEnabled.value && turnstileSiteKey.value) {
    turnstileToken.value = tokenOrTicket
  } else if (tencentEnabled.value && tencentAppId.value) {
    tencentTicket.value = tokenOrTicket
    tencentRandstr.value = randstr
  } else if (aliyunEnabled.value && aliyunSceneId.value && aliyunPrefix.value) {
    aliyunParam.value = tokenOrTicket
  }
}

function handleCaptchaExpire() {
  turnstileToken.value = ''
  tencentTicket.value = ''
  tencentRandstr.value = ''
  aliyunParam.value = ''
}

function handleCaptchaError() {
  errorMessage.value = t('rewards.common.captchaWaitHint')
}

function handleClose() {
  if (submitting.value) return
  emit('close')
}

async function handleSubmit() {
  if (submitDisabled.value) return
  submitting.value = true
  errorMessage.value = ''

  try {
    // Respect server min_challenge_delay_ms gracefully so human users never trip the fast-bot threshold.
    const elapsed = Date.now() - challengeIssuedAt.value
    if (minDelayMs.value > 0 && elapsed < minDelayMs.value) {
      await new Promise((resolve) => setTimeout(resolve, minDelayMs.value - elapsed + 60))
    }

    const proof: CaptchaSubmission = {
      challenge_id: challengeId.value,
    }

    if (props.captchaRequired && captchaConfigured.value) {
      if (turnstileEnabled.value && turnstileSiteKey.value) {
        if (!turnstileToken.value) {
          errorMessage.value = t('rewards.common.captchaWaitHint')
          return
        }
        proof.turnstile_token = turnstileToken.value
      } else if (actionCaptchaEnabled.value) {
        const result = await captchaRef.value?.verifyAction()
        if (!result) {
          return
        }
        if (tencentEnabled.value && tencentAppId.value) {
          proof.tencent_captcha_ticket = result.token
          proof.tencent_captcha_randstr = result.randstr
        } else if (aliyunEnabled.value) {
          proof.aliyun_captcha_param = result.token
        }
      }
    }

    emit('confirmed', proof)
  } finally {
    submitting.value = false
  }
}
</script>
