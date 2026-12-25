<template>
  <div class="mask-image">
    <img :src="src" :alt="t('mediaTools.original')" draggable="false" @load="resize" />
    <canvas ref="surface" :aria-label="t('mediaTools.draw')" @pointerdown="start" @pointermove="move"
      @pointerup="finish" @pointercancel="finish" @lostpointercapture="finish" />
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'

const { t } = useI18n()
const props = defineProps<{ src: string; brush: number; disabled: boolean }>()
const surface = ref<HTMLCanvasElement>()
type Point = [number, number]
type Stroke = { width: number; points: Point[] }
const strokes: Stroke[] = []
const painted = ref(false)
let pointer: number | undefined

function resize(event: Event) {
  const image = event.target as HTMLImageElement
  if (!surface.value) return
  surface.value.width = image.naturalWidth
  surface.value.height = image.naturalHeight
  clear()
}
function point(e: PointerEvent): Point {
  const canvas = surface.value!
  const rect = canvas.getBoundingClientRect()
  return [(e.clientX - rect.left) * canvas.width / rect.width, (e.clientY - rect.top) * canvas.height / rect.height]
}
function draw(width: number, a: Point, b: Point) {
  const ctx = surface.value!.getContext('2d')!
  ctx.strokeStyle = 'white'
  ctx.lineWidth = width
  ctx.lineCap = 'round'
  ctx.beginPath()
  ctx.moveTo(...a)
  ctx.lineTo(...b)
  ctx.stroke()
}
function start(e: PointerEvent) {
  if (props.disabled || pointer !== undefined || e.button !== 0) return
  const canvas = surface.value!
  canvas.setPointerCapture(e.pointerId)
  pointer = e.pointerId
  const p = point(e)
  const width = props.brush * canvas.width / canvas.getBoundingClientRect().width
  strokes.push({ width, points: [p] })
  draw(width, p, p)
  painted.value = true
}
function move(e: PointerEvent) {
  if (props.disabled || e.pointerId !== pointer) return
  const { width, points } = strokes[strokes.length - 1]
  const p = point(e)
  draw(width, points[points.length - 1], p)
  points.push(p)
}
function finish(e: PointerEvent) {
  if (e.pointerId === pointer) pointer = undefined
}
function undo() {
  pointer = undefined
  strokes.pop()
  const canvas = surface.value!
  canvas.getContext('2d')!.clearRect(0, 0, canvas.width, canvas.height)
  for (const { width, points } of strokes) points.forEach((p, i) => draw(width, points[i - 1] ?? p, p))
  painted.value = strokes.length > 0
}
function clear() {
  strokes.length = 0
  undo()
}
async function mask(): Promise<Blob> {
  const canvas = surface.value!
  const output = document.createElement('canvas')
  output.width = canvas.width
  output.height = canvas.height
  // Threshold alpha to remove antialiasing; the uploaded mask never contains the source photo.
  const pixels = canvas.getContext('2d')!.getImageData(0, 0, canvas.width, canvas.height)
  const data = pixels.data
  for (let i = 0; i < data.length; i += 4) {
    data[i] = data[i + 1] = data[i + 2] = data[i + 3] >= 128 ? 255 : 0
    data[i + 3] = 255
  }
  output.getContext('2d')!.putImageData(pixels, 0, 0)
  return new Promise((resolve, reject) => output.toBlob(blob => blob ? resolve(blob) : reject(new Error('PNG')), 'image/png'))
}
defineExpose({ undo, clear, painted, mask })
</script>

<style scoped>
.mask-image { position: relative; max-width: 100%; }
img { display: block; max-width: 100%; max-height: 55vh; }
canvas { position: absolute; inset: 0; width: 100%; height: 100%; cursor: crosshair; touch-action: none; opacity: .7; filter: drop-shadow(0 0 2px var(--lg-accent-strong)); }
</style>
