<template>
  <div
    class="studio-gen-wave"
    data-generation-wave=""
    :data-mode="mode"
    :data-surface="surface"
    :data-density="density"
    aria-hidden="true"
  >
    <canvas ref="canvasRef" class="studio-gen-wave-canvas" />
    <span class="studio-gen-wave-vignette" />
    <span v-if="scrim" class="studio-gen-wave-scrim" />
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  mountGenerationWave,
  type GenerationWaveController,
  type GenerationWaveDensity,
  type GenerationWaveMode,
  type GenerationWaveSurface,
} from './generationWaveEngine'
import './generation-wave.css'

const props = withDefaults(defineProps<{
  mode?: GenerationWaveMode
  surface?: GenerationWaveSurface
  density?: GenerationWaveDensity
  seed?: string | number
  scrim?: boolean
}>(), {
  mode: 'running',
  surface: 'auto',
  density: 'normal',
  seed: undefined,
  scrim: true,
})

const canvasRef = ref<HTMLCanvasElement | null>(null)
let controller: GenerationWaveController | null = null

onMounted(() => {
  if (!canvasRef.value) return
  controller = mountGenerationWave(canvasRef.value, {
    mode: props.mode,
    surface: props.surface,
    density: props.density,
    seed: props.seed,
  })
})

watch(
  () => [props.mode, props.surface, props.density, props.seed] as const,
  ([mode, surface, density, seed]) => {
    controller?.update({ mode, surface, density, seed })
  },
)

onBeforeUnmount(() => {
  controller?.destroy()
  controller = null
})
</script>
