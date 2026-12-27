<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { videoBreakdownAPI as api, type VideoBreakdownJob } from '@/api/videoBreakdown'
import { download } from '@/features/media-tools/media'
import { useClipboard } from '@/composables/useClipboard'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{ job: VideoBreakdownJob }>()
const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const markdown = ref(props.job.video_md)
const failed = ref(false)
const copied = ref('')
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

const cliSnippet = computed(() => [
  `ttapi breakdown status ${props.job.job_id}`,
  `ttapi breakdown clone ${props.job.job_id} --style organic --character-card @your_handle --apply`,
  'ttapi characters list',
].join('\n'))

function save(file: typeof files.value[number]) {
  if (file.text) download(new Blob([file.text], { type: file.type }), file.name)
}

async function copyText(id: string, text: string) {
  if (!text) return
  await copyToClipboard(text)
  copied.value = id
  setTimeout(() => {
    if (copied.value === id) copied.value = ''
  }, 1400)
}
</script>

<template>
  <div class="vb-export-stage">
    <div class="vb-export-grid">
      <section v-for="file in files" :key="file.name" class="vb-panel vb-code-card">
        <header class="vb-code-head">
          <span class="vb-code-file">
            <Icon name="document" size="xs" />
            <h3>{{ file.name }}</h3>
          </span>
          <div class="vb-code-actions">
            <button type="button" class="vb-copy-btn" :disabled="!file.text" @click="copyText(file.name, file.text || '')">
              <Icon :name="copied === file.name ? 'check' : 'copy'" size="xs" />
              {{ t('videoBreakdown.copy') }}
            </button>
            <button type="button" class="vb-copy-btn" :disabled="!file.text" @click="save(file)">
              <Icon name="download" size="xs" />
              {{ t('videoBreakdown.download') }}
            </button>
          </div>
        </header>
        <pre v-if="file.text" class="vb-code-pre" tabindex="0">{{ file.text }}</pre>
        <div v-else-if="failed" class="vb-banner vb-banner-danger" role="alert">
          <span>{{ t('videoBreakdown.loadError') }}</span>
          <button type="button" class="vb-btn-ghost" @click="load">{{ t('videoBreakdown.retry') }}</button>
        </div>
        <div v-else class="vb-quoting">
          <span class="vb-spinner vb-spinner-sm" aria-hidden="true" />
          <span>{{ t('videoBreakdown.loading') }}</span>
        </div>
      </section>
    </div>

    <section class="vb-panel vb-code-card vb-cli-card">
      <header class="vb-code-head">
        <span class="vb-code-file">
          <Icon name="terminal" size="xs" />
          <h3>{{ t('videoBreakdown.cli') }}</h3>
        </span>
        <button type="button" class="vb-copy-btn" @click="copyText('cli', cliSnippet)">
          <Icon :name="copied === 'cli' ? 'check' : 'copy'" size="xs" />
          {{ t('videoBreakdown.copy') }}
        </button>
      </header>
      <pre class="vb-code-pre vb-cli-pre">{{ cliSnippet }}</pre>
    </section>
  </div>
</template>
