<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { useClipboard } from '@/composables/useClipboard'
import { buildGatewayUrl } from '@/api/url'
import { getCLISkillUrl } from '@/utils/cliBootstrap'

const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const open = ref(false)
const tab = ref('cli')
const prompt = computed(() => t('mediaTools.prompt', { url: getCLISkillUrl() }))
const cli = `ttapi guide --topic tools
ttapi tools quota --json
ttapi tools remove-bg --image photo.jpg --out cutout.png
ttapi tools inpaint --image photo.png --mask mask.png --out repaired.png
ttapi tools face-restore --image portrait.webp --weight 0.75 --out restored.png
ttapi tools transcribe --file speech.m4a --engine whisper --lang auto --words=true --srt speech.srt --out speech.txt`
const examples = ['whisper-turbo-free', 'sensevoice-free'].map(model =>
  `curl -X POST '${buildGatewayUrl('/v1/audio/transcriptions')}' \\
  -H "Authorization: Bearer $SUB2_API_KEY" \\
  -F 'file=@speech.m4a' -F 'model=${model}' \\
  -F 'response_format=verbose_json' -F 'timestamp_granularities[]=word'`)
</script>

<template>
  <button aria-haspopup="dialog" class="mt-guide-trigger" @click="open = true; tab = 'cli'">
    <Icon name="book" size="sm" />{{ t('mediaTools.guide') }}
  </button>
  <BaseDialog :show="open" :title="t('mediaTools.guide')" width="wide" mobile-sheet @close="open = false">
    <div class="media-tools mt-guide">
      <div class="mt-actions">
        <button v-for="key in ['cli', 'api']" :key="key" :aria-pressed="tab === key" @click="tab = key">{{ t(`mediaTools.${key}`) }}</button>
      </div>
      <template v-if="tab === 'cli'">
        <p>{{ prompt }}</p>
        <button class="mt-primary" @click="copyToClipboard(prompt)">{{ t('mediaTools.copyPrompt') }}</button>
        <p>{{ t('mediaTools.cliNote') }}</p>
        <pre>{{ cli }}</pre>
      </template>
      <template v-else>
        <p>{{ t('mediaTools.apiNote') }}</p>
        <div v-for="example in examples" :key="example">
          <pre>{{ example }}</pre>
          <button @click="copyToClipboard(example)">{{ t('mediaTools.copy') }}</button>
        </div>
      </template>
    </div>
  </BaseDialog>
</template>
