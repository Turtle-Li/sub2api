<template>
  <slot v-if="shellHost" />
  <PersistentAppShell v-else ref="standaloneShell" standalone :compact="compact">
    <slot />
  </PersistentAppShell>
</template>

<script setup lang="ts">
import { inject, ref, watch } from 'vue'
import { APP_SHELL_HOST_KEY } from '@/composables/useAppShellHost'
import PersistentAppShell from './PersistentAppShell.vue'

const props = withDefaults(defineProps<{ compact?: boolean }>(), { compact: false })
const shellHost = inject(APP_SHELL_HOST_KEY, null)
const standaloneShell = ref<InstanceType<typeof PersistentAppShell> | null>(null)

if (shellHost) {
  // Keep the outgoing page's padding until the incoming layout registers.
  watch(() => props.compact, (value) => { shellHost.compact.value = value }, { immediate: true })
}

defineExpose({ replayTour: () => standaloneShell.value?.replayTour() })
</script>
