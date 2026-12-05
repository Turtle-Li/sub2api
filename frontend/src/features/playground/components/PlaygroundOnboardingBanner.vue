<template>
  <div class="space-y-2">
    <!-- Missing Key Onboarding -->
    <div
      v-if="missingKeyGroup"
      class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-teal-500/30 bg-teal-500/8 px-3.5 py-2.5 text-xs dark:border-teal-400/25 dark:bg-teal-500/12"
      data-testid="playground-no-key-banner"
    >
      <div class="min-w-0 flex-1">
        <div class="font-semibold text-teal-900 dark:text-teal-100">
          {{ t('playground.onboarding.noKeyTitle') }}
        </div>
        <p class="mt-0.5 text-[11.5px] text-teal-800/80 dark:text-teal-200/80">
          {{ t('playground.onboarding.noKeyDesc', { group: missingKeyGroup.name }) }}
        </p>
      </div>
      <div class="flex shrink-0 items-center gap-2">
        <button
          type="button"
          class="pg-cta-btn rounded-lg px-3 py-1.5 text-xs font-semibold"
          :disabled="ensuringKey"
          @click="emit('ensure-key')"
        >
          {{ ensuringKey ? t('playground.picker.creatingKey') : t('playground.onboarding.noKeyAction') }}
        </button>
        <router-link
          to="/keys"
          class="rounded-lg border border-teal-500/30 px-2.5 py-1.5 text-xs font-medium text-teal-800 hover:bg-teal-500/10 dark:text-teal-200"
        >
          {{ t('playground.onboarding.goKeys') }}
        </router-link>
      </div>
    </div>

    <!-- Low Balance Warning (only for pay-as-you-go groups outside SimpleMode) -->
    <div
      v-else-if="showLowBalance"
      class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-500/30 bg-amber-500/10 px-3.5 py-2.5 text-xs dark:border-amber-400/25 dark:bg-amber-500/12"
      data-testid="playground-low-balance-banner"
    >
      <div class="min-w-0 flex-1">
        <div class="font-semibold text-amber-900 dark:text-amber-100">
          {{ t('playground.onboarding.lowBalanceTitle') }}
        </div>
        <p class="pg-tabular mt-0.5 text-[11.5px] text-amber-800/85 dark:text-amber-200/85">
          {{ t('playground.onboarding.lowBalanceDesc', { balance: formatCreditAmount(balance) }) }}
        </p>
      </div>
      <div class="flex shrink-0 items-center gap-2">
        <router-link
          v-if="paymentVisible"
          to="/purchase"
          class="rounded-lg bg-amber-600 px-3 py-1.5 text-xs font-semibold text-white hover:bg-amber-700"
        >
          {{ t('playground.onboarding.goRecharge') }}
        </router-link>
        <router-link
          to="/redeem"
          class="rounded-lg border border-amber-500/35 px-2.5 py-1.5 text-xs font-medium text-amber-900 hover:bg-amber-500/10 dark:text-amber-200"
        >
          {{ t('playground.onboarding.goRedeem') }}
        </router-link>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { isPaymentEntryVisible } from '@/utils/featureFlags'
import { formatCreditAmount } from '../pricing'
import type { PlaygroundCatalogGroup } from '../types'

const props = defineProps<{
  missingKeyGroup: PlaygroundCatalogGroup | null
  activeGroup: PlaygroundCatalogGroup | null
  balance: number
  isSimpleMode?: boolean
  ensuringKey?: boolean
}>()

const emit = defineEmits<{ 'ensure-key': [] }>()

const { t } = useI18n()
const paymentVisible = computed(() => isPaymentEntryVisible())

const showLowBalance = computed(() => {
  if (props.isSimpleMode || !props.activeGroup) return false
  if (props.activeGroup.subscription_type === 'subscription') return false
  return props.balance <= 0
})
</script>
