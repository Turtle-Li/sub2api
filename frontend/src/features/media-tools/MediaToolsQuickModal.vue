<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { MediaTool } from '@/api/mediaTools'
import MediaToolsWorkbench from './MediaToolsWorkbench.vue'
import type { SaveAction, Source } from './media'

defineProps<{ source: Source; initialTool: MediaTool; onSaveToAsset?: SaveAction; onAddToCanvas?: SaveAction; canvasHint?: boolean }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const dialog = ref<HTMLDialogElement>()
// The image detail viewer is itself a modal dialog. Use the browser's top layer above it.
onMounted(() => dialog.value?.showModal())
</script>

<template>
  <Teleport to="body">
    <dialog ref="dialog" class="mt-dialog" :aria-label="t(`mediaTools.${initialTool}`)" @close="emit('close')"
      @keydown.stop @click.self="dialog?.close()">
      <div class="media-tools mt-dialog-body">
        <header class="mt-head">
          <h2>{{ t(`mediaTools.${initialTool}`) }}</h2><span class="mt-free">{{ t('mediaTools.free') }}</span>
          <button class="mt-guide-trigger" @click="dialog?.close()">{{ t('mediaTools.close') }}</button>
        </header>
        <MediaToolsWorkbench :initial-tool="initialTool" :source="source" :on-save-to-asset="onSaveToAsset"
          :on-add-to-canvas="onAddToCanvas" :canvas-hint="canvasHint" />
      </div>
    </dialog>
  </Teleport>
</template>
