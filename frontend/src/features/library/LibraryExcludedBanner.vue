<template>
  <aside v-if="warnings.length" aria-label="官方避坑提醒" class="excluded" data-test="library-excluded-banner">
    <h2>官方避坑提醒</h2>
    <article v-for="warning in warnings" :key="warning.slug">
      <strong>{{ warning.name || warning.slug }}</strong>
      <small v-if="warning.repo">{{ warning.repo }}</small>
      <p>{{ warning.exclude_reason }}</p>
      <p v-if="warning.verdict && warning.verdict !== warning.exclude_reason">{{ warning.verdict }}</p>
      <p v-if="warning.alternative_guidance">{{ warning.alternative_guidance }}</p>
      <div v-if="warning.alternatives?.length" class="alternatives">
        <span>可替代</span>
        <div v-for="alt in warning.alternatives" :key="alt.id" class="pair">
          <button type="button" @click="emit('open-item', alt.id)">{{ cardHeading(alt, 'skills') }}</button>
          <button
            type="button"
            :disabled="picked.includes(alt.id) || picked.length >= 6"
            :aria-label="`将 ${cardHeading(alt, 'skills')} 加入对比`"
            @click="emit('add-compare', alt)"
          >{{ picked.includes(alt.id) ? '已加入' : picked.length >= 6 ? '已满' : '+ 对比' }}</button>
        </div>
      </div>
    </article>
  </aside>
</template>

<script setup lang="ts">
import type { LibraryExcludedWarning, LibraryItem } from '@/api/library'
import { cardHeading } from './formatters'

withDefaults(defineProps<{ warnings: LibraryExcludedWarning[]; picked?: string[] }>(), {
  picked: () => [],
})
const emit = defineEmits<{
  'open-item': [id: string]
  'add-compare': [item: LibraryItem]
}>()
</script>

<style scoped>
.excluded {
  margin: 12px 0 20px;
  padding: 14px 18px;
  border-left: 3px solid #dc8a21;
  border-radius: 4px 12px 12px 4px;
  background: rgb(235 150 40 / 10%);
  color: var(--lib-ink);
  font-size: 13px;
  line-height: 1.65;
  overflow-wrap: anywhere;
}
h2 { color: color-mix(in srgb, var(--lib-ink) 58%, #e88d16); font-weight: 650; }
article { margin-top: 6px; }
article + article { padding-top: 10px; border-top: 1px solid var(--lib-line-s); }
small { margin-left: 8px; font: 12px var(--lib-mono); color: var(--lib-ink2); }
.alternatives { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; margin-top: 8px; }
.pair { display: inline-flex; border: 1px solid var(--lib-line-s); border-radius: 8px; background: var(--lib-sheet); max-width: 100%; }
button { padding: 5px 9px; font-weight: 550; overflow-wrap: anywhere; }
button + button { border-left: 1px solid var(--lib-line-s); flex-shrink: 0; }
button:hover { background: var(--lib-fill); }
button:disabled { color: var(--lib-ink2); cursor: default; }
</style>
