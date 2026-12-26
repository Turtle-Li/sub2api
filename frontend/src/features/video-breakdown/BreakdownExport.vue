<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { videoBreakdownAPI as api, type VideoBreakdownJob } from '@/api/videoBreakdown'
import { download } from '@/features/media-tools/media'
import { useClipboard } from '@/composables/useClipboard'

const props = defineProps<{ job: VideoBreakdownJob }>()
const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const markdown = ref(props.job.video_md)
const failed = ref(false)
const lifetime = new AbortController()
onBeforeUnmount(() => lifetime.abort())
async function load() {
  if (markdown.value) return
  failed.value = false
  try {
    markdown.value = (await api.markdown(props.job.job_id, lifetime.signal)).video_md
    failed.value = !markdown.value
  } catch { failed.value = true }
}
onMounted(load)
const files = computed(() => [
  { name: 'VIDEO.md', text: markdown.value, type: 'text/markdown' },
  { name: 'breakdown.json', text: JSON.stringify(props.job.breakdown, null, 2), type: 'application/json' },
])
function save(file: typeof files.value[number]) {
  if (file.text) download(new Blob([file.text], { type: file.type }), file.name)
}
</script>

<template>
  <div class="vb-stack">
    <section v-for="file in files" :key="file.name" class="vb-panel">
      <div class="vb-row">
        <h3>{{ file.name }}</h3>
        <button :disabled="!file.text" @click="copyToClipboard(file.text || '')">{{ t('videoBreakdown.copy') }}</button>
        <button :disabled="!file.text" @click="save(file)">{{ t('videoBreakdown.download') }}</button>
      </div>
      <pre v-if="file.text" tabindex="0">{{ file.text }}</pre>
      <div v-else-if="failed" role="alert">{{ t('videoBreakdown.loadError') }} <button @click="load">{{ t('videoBreakdown.retry') }}</button></div>
      <span v-else>{{ t('videoBreakdown.loading') }}</span>
    </section>
    <section class="vb-panel"><h3>{{ t('videoBreakdown.cli') }}</h3><pre>ttapi breakdown --help</pre></section>
  </div>
</template>
