<template>
  <dialog
    ref="board"
    class="compare-board"
    aria-labelledby="compare-heading"
    data-test="library-compare-board"
    @cancel.prevent="emit('close')"
    @click.self="emit('close')"
  >
    <div class="board-body">
      <header>
        <h2 id="compare-heading">对比看板 <small>{{ items.length }} / 6</small></h2>
        <button type="button" @click="copyLink">复制对比链接</button>
        <button type="button" @click="emit('clear')">清空对比</button>
        <button type="button" aria-label="关闭对比看板" class="close" @click="emit('close')">×</button>
      </header>
      <div class="table-scroll" tabindex="0" role="region" aria-label="横向滚动对比各条目">
        <table :style="{ minWidth: `${102 + items.length * 218}px` }">
          <thead>
            <tr>
              <th scope="col">参考条目</th>
              <th v-for="{ item, tab } in items" :key="item.id" scope="col">
                <button type="button" class="preview" @click="emit('open-item', item.id)">
                  <LibraryMedia :src="cardPreviewImage(item, tab)" :alt="cardHeading(item, tab)" position="top center" />
                  <span v-if="hasSkillCompareMedia(item) || item.has_ab_image || item.has_ab_video">A/B 实测</span>
                </button>
                <strong>{{ cardHeading(item, tab) }}</strong>
                <div class="actions">
                  <button type="button" @click="emit('open-item', item.id)">查看详情</button>
                  <button type="button" :aria-label="`移除 ${cardHeading(item, tab)}`" @click="emit('remove', item.id)">移除</button>
                </div>
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in rows" :key="row.label">
              <th scope="row">{{ row.label }}</th>
              <td v-for="{ item } in items" :key="item.id">
                <template v-if="row.read(item)">{{ row.read(item) }}</template>
                <span v-else class="muted">—</span>
              </td>
            </tr>
            <tr>
              <th scope="row">安装命令</th>
              <td v-for="{ item } in items" :key="item.id">
                <template v-if="item.install_cmd">
                  <code>{{ item.install_cmd }}</code>
                  <button type="button" @click="copyToClipboard(item.install_cmd, '已复制安装命令')">复制命令</button>
                </template>
                <span v-else class="muted">—</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </dialog>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import type { LibraryBatchItem, LibraryItem } from '@/api/library'
import { useClipboard } from '@/composables/useClipboard'
import LibraryMedia from './LibraryMedia.vue'
import { cardHeading, cardPreviewImage, hasSkillCompareMedia, itemSummary } from './formatters'

const props = defineProps<{ items: LibraryBatchItem[] }>()
const emit = defineEmits<{
  close: []
  clear: []
  remove: [id: string]
  'open-item': [id: string]
}>()
const board = ref<HTMLDialogElement>()
const { copyToClipboard } = useClipboard()

function format(value?: string | string[]) {
  return Array.isArray(value) ? value.filter(Boolean).join(' · ') : value?.trim()
}

const rows: Array<{ label: string; read: (item: LibraryItem) => string | undefined }> = [
  { label: '官方分层', read: i => [i.card_tier, i.tier, i.badge].filter(Boolean).join(' · ') },
  { label: '适用技术栈', read: i => format(i.stack) },
  { label: '许可证', read: i => i.license },
  { label: '依赖与风险', read: i => format(i.flags) },
  { label: '最适合', read: i => format(i.card_best_for) || format(i.best_for) || i.card_summary || itemSummary(i) },
  { label: '避坑提醒', read: i => format(i.card_avoid) || format(i.avoid_when) },
]

function copyLink() {
  if (!props.items.length) return
  const tab = props.items[0].tab
  const path = props.items.every(entry => entry.tab === tab) ? '/library/' + tab : '/library'
  const ids = props.items.map(entry => entry.item.id).join(',')
  void copyToClipboard(`${location.origin}${path}?pick=${ids}`, '已复制对比链接')
}

onMounted(() => {
  if (board.value?.showModal) board.value.showModal()
  else board.value?.setAttribute('open', '')
})
onBeforeUnmount(() => board.value?.close?.())
</script>

<style scoped>
.compare-board {
  margin: auto;
  padding: 0;
  width: min(1180px, calc(100vw - 32px));
  max-width: none;
  border: 1px solid var(--lib-sheet-line);
  border-radius: 18px;
  background: var(--lib-sheet);
  color: var(--lib-ink);
  box-shadow: var(--lib-pop-sh);
}
.compare-board::backdrop { background: rgb(6 9 16 / 70%); }
.board-body { display: flex; flex-direction: column; max-height: 88dvh; }
header, .actions { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
header { padding: 16px 20px; border-bottom: 1px solid var(--lib-line); }
h2 { margin-right: auto; font-size: 18px; font-weight: 650; }
small, .muted, th[scope='row'] { color: var(--lib-ink2); }
small { margin-left: 6px; font: 13px var(--lib-mono); }
button { font-size: 13px; font-weight: 500; padding: 6px 10px; border-radius: 8px; background: var(--lib-fill); }
button:hover { background: var(--lib-fill-2); }
.close { font-size: 20px; line-height: 20px; }
.table-scroll { overflow: auto; overscroll-behavior: contain; }
table { table-layout: fixed; width: 100%; border-collapse: separate; border-spacing: 0; }
th, td {
  text-align: left;
  vertical-align: top;
  font-size: 13px;
  line-height: 1.6;
  padding: 12px 16px;
  border-bottom: 1px solid var(--lib-line);
  overflow-wrap: anywhere;
}
th:first-child { position: sticky; left: 0; z-index: 1; width: 102px; background: var(--lib-sheet); }
th + th, td { border-left: 1px solid var(--lib-line); }
.preview { display: block; position: relative; width: 100%; height: 125px; padding: 0; overflow: hidden; }
.preview span { position: absolute; left: 8px; bottom: 8px; background: #18181bdb; color: white; padding: 2px 7px; border-radius: 5px; }
strong { display: block; margin: 10px 0; font-size: 15px; }
code { display: block; margin-bottom: 8px; font: 12px/1.6 var(--lib-mono); }
@media (max-width: 600px) {
  .compare-board { width: calc(100vw - 16px); }
  header { padding: 12px; }
  h2 { flex-basis: 100%; }
  .close { position: absolute; top: 10px; right: 12px; }
  th, td { padding: 10px; }
  th:first-child { width: 88px; }
}
</style>
