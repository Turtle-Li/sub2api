<script setup lang="ts">
import { useId } from 'vue'
import { useI18n } from 'vue-i18n'

const { t } = useI18n()
const id = useId()
const weight = defineModel<number | ''>({ required: true })
const enabled = defineModel<boolean | null>('enabled', { default: null })
</script>

<template>
  <div>
    <div :class="enabled !== null && 'mb-3 flex items-center justify-between'">
      <label :for="id" class="input-label" :class="enabled !== null && 'mb-0'">
        {{ t('admin.accounts.schedulingWeight') }}
      </label>
      <input
        v-if="enabled !== null"
        id="bulk-edit-scheduling-weight-enabled"
        v-model="enabled"
        type="checkbox"
        :aria-label="t('admin.accounts.schedulingWeight')"
        :aria-controls="id"
        class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
      />
    </div>
    <input
      :id="id"
      v-model.number="weight"
      data-testid="scheduling-weight"
      type="number"
      min="1"
      max="10000"
      step="1"
      :placeholder="t('admin.accounts.schedulingWeightPlaceholder')"
      :disabled="enabled === false"
      :aria-describedby="`${id}-hint`"
      class="input disabled:cursor-not-allowed disabled:opacity-50"
    />
    <p :id="`${id}-hint`" class="input-hint">{{ t('admin.accounts.schedulingWeightHint') }}</p>
  </div>
</template>
