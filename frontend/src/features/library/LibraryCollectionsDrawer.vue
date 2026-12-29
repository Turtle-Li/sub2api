<template>
  <BaseDialog :show="visible" title="我的灵感合集" width="wide" mobile-sheet @close="close">
    <div class="space-y-5 text-sm">
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-200 pb-4 dark:border-dark-700">
        <div>
          <p class="font-medium">我的收藏 · {{ favoriteCount }} / 300</p>
          <p class="mt-1 text-xs text-gray-500">{{ cloudSynced ? '已同步到云端' : '等待云端同步' }}</p>
        </div>
        <button v-if="pendingLocalMigrationCount" class="btn btn-primary" :disabled="busy" @click="run(migrateLocalFavorites)">
          导入本机收藏（{{ pendingLocalMigrationCount }}）
        </button>
        <button v-else class="btn btn-secondary" :disabled="busy" @click="run(refreshFavorites)">刷新收藏</button>
        <p v-if="pendingLocalMigrationCount" class="w-full text-xs">仅将本账号和本机匿名收藏导入当前账号，云端确认后清除对应本机记录。</p>
      </div>
      <p v-if="syncError || error" class="text-red-600" role="alert">{{ error || syncError }}</p>
      <p v-if="notice" role="status">{{ notice }}</p>
      <fieldset :disabled="busy" class="min-w-0 space-y-4">
        <div class="flex items-center gap-2">
          <select class="input min-w-0 flex-1" aria-label="选择合集" :value="current?.id || 0" @change="choose">
            <option value="0">新建合集</option>
            <option v-for="entry in entries" :key="entry.id" :value="entry.id">{{ entry.title }}</option>
          </select>
          <button class="btn btn-secondary" @click="select()">新建合集</button>
        </div>
        <form class="space-y-3" @submit.prevent="run(save)">
          <label class="block">合集名称
            <input v-model.trim="draft.title" required maxlength="120" class="input mt-1" placeholder="例如，产品发布灵感" />
          </label>
          <label class="block">简介
            <textarea v-model="draft.description" maxlength="2000" class="input mt-1" rows="2" />
          </label>
          <div class="flex flex-wrap items-center gap-2">
            <select v-model="draft.visibility" class="input w-auto" aria-label="分享范围">
              <option value="private">私密 · 仅自己</option>
              <option value="unlisted">仅链接可见</option>
              <option value="public">公开</option>
            </select>
            <button class="btn btn-primary" :disabled="!draft.title">{{ current ? '保存更改' : '创建合集' }}</button>
            <button v-if="current" type="button" class="btn btn-secondary text-red-600" @click="run(removeCollection)">删除合集</button>
          </div>
        </form>
        <template v-if="current">
          <div class="flex flex-wrap items-center gap-3 border-t pt-4 dark:border-dark-700">
            <h3 class="mr-auto font-medium">合集条目 · {{ items.length }}</h3>
            <button v-if="current.visibility !== 'private'" class="btn btn-secondary" @click="run(copyShare)">复制分享链接</button>
            <RouterLink v-if="compare" class="btn btn-secondary" :to="compare" @click="close">一键对比</RouterLink>
          </div>
          <form class="flex flex-wrap gap-2" @submit.prevent="run(add)">
            <input v-model.trim="candidate" list="favorite-options" class="input min-w-0 flex-1" placeholder="选择收藏或输入条目 ID" aria-label="要添加的条目" required />
            <datalist id="favorite-options">
              <option v-for="id in favoriteIds" :key="id" :value="id" />
            </datalist>
            <button class="btn btn-primary" :disabled="!candidate">添加条目</button>
          </form>
          <p v-if="!items.length" class="py-3 text-gray-500">从收藏中选一个条目，开始整理合集。</p>
          <ol class="divide-y divide-gray-200 dark:divide-dark-700">
            <li v-for="(item, index) in items" :key="item.item_id" class="space-y-2 py-3">
              <div class="flex flex-wrap items-center gap-3">
                <RouterLink :to="libraryItemLocation(item.item_id)" class="mr-auto break-all font-medium hover:underline" @click="close">
                  {{ item.title || item.item_id }}
                </RouterLink>
                <button class="disabled:opacity-40" :disabled="!index" @click="run(() => move(index, -1))">上移</button>
                <button class="disabled:opacity-40" :disabled="index === items.length - 1" @click="run(() => move(index, 1))">下移</button>
                <button class="text-red-600" @click="run(() => remove(item.item_id))">移除</button>
              </div>
              <form class="flex items-center gap-2" @submit.prevent="run(() => annotate(item))">
                <input v-model="item.note" maxlength="2000" placeholder="写下选择它的理由" :aria-label="item.item_id + ' 备注'" class="input min-w-0 flex-1" />
                <button class="btn btn-secondary">保存备注</button>
              </form>
            </li>
          </ol>
        </template>
      </fieldset>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { libraryCommunityApi as api, compareLocation, communityError, libraryItemLocation, type LibraryCollection, type CollectionDraft, type CollectionItem } from '@/api/libraryCommunity'
import { useLibraryFavorites } from './favorites'

const props = defineProps<{ open?: boolean; show?: boolean; modelValue?: boolean; itemId?: string }>()
const emit = defineEmits<{ close: []; 'update:modelValue': [value: boolean] }>()
const visible = computed(() => props.open || props.show || props.modelValue)
const { favoriteIds, favoriteCount, cloudSynced, pendingLocalMigrationCount, migrateLocalFavorites, refreshFavorites, syncError } = useLibraryFavorites()
const entries = ref<LibraryCollection[]>([])
const current = ref<LibraryCollection>()
const draft = reactive<CollectionDraft>({ title: '', description: '', visibility: 'private' })
const items = computed(() => current.value?.items || [])
const compare = computed(() => compareLocation(items.value))
const candidate = ref('')
const busy = ref(false)
const notice = ref('')
const error = ref('')

function close() {
  emit('close')
  emit('update:modelValue', false)
}
async function run(action: () => Promise<unknown>) {
  if (busy.value) return
  busy.value = true
  error.value = notice.value = ''
  try { await action() } catch (e) { error.value = communityError(e) }
  finally { busy.value = false }
}
function select(entry?: LibraryCollection) {
  current.value = entry
  draft.title = entry?.title || ''
  draft.description = entry?.description || ''
  draft.visibility = entry?.visibility || 'private'
}
async function load() {
  entries.value = await api.collections()
  select(entries.value.length ? await api.collection(entries.value[0].id) : undefined)
}
watch(visible, value => {
  if (value) {
    candidate.value = props.itemId || ''
    select()
    void run(load)
  }
}, { immediate: true })

function choose(event: Event) {
  const id = Number((event.target as HTMLSelectElement).value)
  void run(async () => select(id ? await api.collection(id) : undefined))
}
async function save() {
  const saved = current.value ? await api.updateCollection(current.value.id, draft) : await api.createCollection(draft)
  select(saved)
  entries.value = [saved, ...entries.value.filter(entry => entry.id !== saved.id)]
  notice.value = '合集已保存'
}
async function removeCollection() {
  if (!current.value || !window.confirm('确定删除这个合集和所有备注吗？收藏会保留。')) return
  await api.deleteCollection(current.value.id)
  await load()
}
async function copyShare() {
  await navigator.clipboard.writeText(location.origin + '/library/collections/' + current.value!.share_code)
  notice.value = '分享链接已复制'
}
async function add() {
  const id = candidate.value
  if (items.value.some(item => item.item_id === id)) throw new Error('此条目已在合集中')
  const item = { item_id: id, note: '' }
  await api.putItem(current.value!.id, item)
  current.value!.items = [...items.value, item]
  candidate.value = ''
}
async function annotate(item: CollectionItem) {
  await api.putItem(current.value!.id, item)
  notice.value = '备注已保存'
}
async function remove(id: string) {
  await api.removeItem(current.value!.id, id)
  current.value!.items = items.value.filter(item => item.item_id !== id)
}
async function move(index: number, direction: number) {
  const next = [...items.value]
  next.splice(index + direction, 0, ...next.splice(index, 1))
  await api.reorder(current.value!.id, next.map(item => item.item_id))
  current.value!.items = next
}
</script>
