<template>
  <nav
    class="pr-steps"
    aria-label="Password recovery progress"
    data-test="password-recovery-steps"
  >
    <ol class="flex items-center gap-2.5">
      <!-- Step 1: Verify Email -->
      <li class="flex items-center gap-2 min-w-0">
        <span
          class="pr-step-dot"
          :class="step1Class"
          aria-hidden="true"
        >
          <Icon v-if="step1Done" name="check" size="xs" :stroke-width="2.4" />
          <span v-else class="text-[11px] font-semibold tabular-nums">1</span>
        </span>
        <span
          class="truncate text-xs font-medium transition-colors"
          :class="step1LabelClass"
        >
          {{ t('auth.passwordRecovery.stepVerifyEmail') }}
        </span>
      </li>

      <!-- Connector -->
      <li class="flex-1" aria-hidden="true">
        <div class="pr-step-line" :class="{ 'is-complete': step1Done }"></div>
      </li>

      <!-- Step 2: Set New Password -->
      <li class="flex items-center gap-2 min-w-0">
        <span
          class="pr-step-dot"
          :class="step2Class"
          aria-hidden="true"
        >
          <Icon v-if="step2Done" name="check" size="xs" :stroke-width="2.4" />
          <span v-else class="text-[11px] font-semibold tabular-nums">2</span>
        </span>
        <span
          class="truncate text-xs font-medium transition-colors"
          :class="step2LabelClass"
        >
          {{ t('auth.passwordRecovery.stepResetPassword') }}
        </span>
      </li>
    </ol>
  </nav>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'

const props = withDefaults(
  defineProps<{
    currentStep: 1 | 2
    completed?: boolean
    step1Completed?: boolean
  }>(),
  {
    completed: false,
    step1Completed: false
  }
)

const { t } = useI18n()

const step1Done = computed(() => props.completed || props.step1Completed || props.currentStep > 1)
const step2Done = computed(() => props.completed)
const step2Active = computed(() => !props.completed && props.currentStep === 2)

const step1Class = computed(() => {
  if (step1Done.value) return 'is-done'
  return 'is-active'
})

const step1LabelClass = computed(() => {
  if (step1Done.value) return 'pr-step-label--done'
  return 'pr-step-label--active'
})

const step2Class = computed(() => {
  if (step2Done.value) return 'is-done'
  if (step2Active.value) return 'is-active'
  return 'is-idle'
})

const step2LabelClass = computed(() => {
  if (step2Done.value) return 'pr-step-label--done'
  if (step2Active.value) return 'pr-step-label--active'
  return 'pr-step-label--idle'
})
</script>

<style scoped>
.pr-steps {
  padding-bottom: 1rem;
  border-bottom: 1px solid var(--us-border-subtle, rgba(255, 255, 255, 0.085));
}

.pr-step-dot {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.375rem;
  height: 1.375rem;
  flex-shrink: 0;
  border-radius: 999px;
  border: 1px solid transparent;
  transition: background-color 200ms ease, border-color 200ms ease, color 200ms ease;
}

.pr-step-dot.is-active {
  background-color: var(--us-accent-soft, rgba(139, 92, 246, 0.16));
  border-color: var(--us-border-accent, rgba(167, 139, 250, 0.44));
  color: var(--us-accent, #a78bfa);
}

.pr-step-dot.is-done {
  background-color: rgba(52, 211, 153, 0.16);
  border-color: rgba(52, 211, 153, 0.36);
  color: var(--us-ok, #34d399);
}

.pr-step-dot.is-idle {
  background-color: transparent;
  border-color: var(--us-border-strong, rgba(255, 255, 255, 0.16));
  color: var(--us-text-muted, #7f899f);
}

.pr-step-label--active {
  color: var(--us-text-primary, #f4f6fb);
}

.pr-step-label--done {
  color: var(--us-text-secondary, #aeb6c8);
}

.pr-step-label--idle {
  color: var(--us-text-muted, #7f899f);
}

.pr-step-line {
  height: 1px;
  width: 100%;
  background: var(--us-border-subtle, rgba(255, 255, 255, 0.1));
  transition: background-color 240ms ease;
}

.pr-step-line.is-complete {
  background: linear-gradient(90deg, rgba(52, 211, 153, 0.55) 0%, rgba(167, 139, 250, 0.45) 100%);
}

:global([data-user-theme='light']) .pr-step-dot.is-done {
  background-color: rgba(5, 150, 105, 0.1);
  border-color: rgba(5, 150, 105, 0.28);
  color: #059669;
}

:global([data-user-theme='light']) .pr-step-line.is-complete {
  background: linear-gradient(90deg, rgba(5, 150, 105, 0.45) 0%, rgba(99, 102, 241, 0.4) 100%);
}
</style>
