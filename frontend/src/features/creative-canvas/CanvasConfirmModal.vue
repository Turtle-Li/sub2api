<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="cc-modal-backdrop cc-glass-backdrop"
      role="presentation"
      @click.self="emit('cancel')"
    >
      <div
        ref="cardRef"
        class="cc-modal-card cc-confirm-card"
        role="alertdialog"
        aria-modal="true"
        :aria-labelledby="titleId"
        :aria-describedby="descId"
        tabindex="-1"
        @keydown.esc.stop.prevent="emit('cancel')"
      >
        <div class="cc-confirm-head">
          <span class="cc-confirm-icon" :class="danger ? 'is-danger' : 'is-warn'" aria-hidden="true">
            <svg v-if="danger" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
              <path d="M3 6h18" />
              <path d="M8 6V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2" />
              <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6" />
              <path d="M10 11v6M14 11v6" />
            </svg>
            <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
              <circle cx="12" cy="12" r="9" />
              <path d="M12 8v5M12 16.2h.01" />
            </svg>
          </span>
          <div class="cc-confirm-copy">
            <h3 :id="titleId">{{ title }}</h3>
            <p :id="descId">{{ message }}</p>
          </div>
        </div>
        <div class="cc-confirm-actions">
          <button
            ref="cancelBtnRef"
            type="button"
            class="cc-btn"
            :disabled="busy"
            @click="emit('cancel')"
          >
            {{ cancelText }}
          </button>
          <button
            type="button"
            class="cc-btn"
            :class="danger ? 'is-danger-solid' : 'is-primary'"
            :disabled="busy"
            @click="emit('confirm')"
          >
            {{ busy ? '处理中…' : confirmText }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { nextTick, ref, useId, watch } from 'vue'

const props = withDefaults(defineProps<{
  open: boolean
  title: string
  message: string
  confirmText?: string
  cancelText?: string
  danger?: boolean
  busy?: boolean
}>(), {
  confirmText: '确认',
  cancelText: '取消',
  danger: false,
  busy: false,
})

const emit = defineEmits<{
  confirm: []
  cancel: []
}>()

const titleId = `cc-confirm-title-${useId()}`
const descId = `cc-confirm-desc-${useId()}`
const cardRef = ref<HTMLElement>()
const cancelBtnRef = ref<HTMLButtonElement>()

watch(() => props.open, async isOpen => {
  if (!isOpen) return
  await nextTick()
  cancelBtnRef.value?.focus()
})
</script>
