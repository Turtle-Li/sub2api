<template>
  <section class="mx-auto max-w-[1320px] space-y-4 py-8 text-gray-900 dark:text-gray-100" aria-label="社区 Skill">
    <header class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h2 class="text-xl font-semibold">社区 Skill</h2>
        <p class="mt-1 text-sm text-gray-600 dark:text-gray-400">社区投稿独立审核，不计入官方实测库。</p>
      </div>
      <button class="btn btn-primary" @click="start()">提交 Skill</button>
    </header>
    <nav class="flex gap-6 border-b border-gray-200 dark:border-dark-700" aria-label="投稿范围">
      <button v-for="tab in tabs" :key="tab.label" class="border-b-2 py-3 text-sm font-medium"
        :class="mine === tab.mine ? 'border-primary-600 text-primary-600' : 'border-transparent'"
        :aria-pressed="mine === tab.mine" @click="switchTab(tab.mine)">{{ tab.label }}</button>
    </nav>
    <p v-if="error || syncError" role="alert" class="text-sm text-red-600">{{ error || syncError }}</p>
    <p v-if="notice" role="status" class="text-sm">{{ notice }}</p>
    <p v-if="loading" role="status" class="py-6">正在读取投稿…</p>
    <p v-else-if="!pageData?.items.length" class="py-6 text-sm text-gray-500">
      {{ mine ? '你还没有投稿。提交后可以在这里查看审核进度。' : '暂时没有已通过审核的投稿。' }}
    </p>
    <ul v-else class="divide-y divide-gray-200 dark:divide-dark-700">
      <li v-for="item in pageData.items" :key="item.public_id" class="flex flex-wrap items-center gap-4 py-5">
        <div class="min-w-0 flex-1 basis-64 space-y-1">
          <div class="flex flex-wrap gap-2 text-xs">
            <span :class="item.source_type === 'github' ? 'text-amber-700 dark:text-amber-300' : 'text-primary-700 dark:text-primary-300'">{{ communityBadge(item.source_type) }}</span>
            <span v-if="mine">{{ communityStatus[item.status] }}</span>
          </div>
          <button class="break-all text-left font-semibold hover:underline" @click="inspect(item.public_id)">{{ item.title }}</button>
          <p class="line-clamp-2 break-words text-sm text-gray-600 dark:text-gray-300">{{ item.description }}</p>
          <p v-if="item.review_note" class="break-words text-sm">审核意见 · {{ item.review_note }}</p>
        </div>
        <div class="flex flex-wrap items-center gap-3 text-sm">
          <button class="btn btn-secondary" @click="inspect(item.public_id)">查看详情</button>
          <button :aria-pressed="isFavorite(item.public_id)" @click="toggleFavorite(item.public_id)">{{ isFavorite(item.public_id) ? '取消收藏' : '收藏' }}</button>
          <template v-if="mine">
            <button @click="copyPreview(item)">复制预览链接</button>
            <button @click="inspect(item.public_id, true)">{{ item.status === 'rejected' ? '修改重投' : '编辑' }}</button>
            <button class="text-red-600" @click="remove(item)">删除</button>
          </template>
        </div>
      </li>
    </ul>
    <div class="flex justify-end gap-2">
      <button v-if="page > 1" class="btn btn-secondary" @click="load(page - 1)">上一页</button>
      <button v-if="pageData?.has_more" class="btn btn-secondary" @click="load(page + 1)">下一页</button>
    </div>
    <BaseDialog :show="!!detail" title="社区 Skill 详情" width="wide" mobile-sheet @close="closeDetail">
      <LibraryCommunityPreviewView v-if="detail" :skill="detail" />
    </BaseDialog>
    <LibraryCommunitySubmitModal :open="submitting" :edit="editing" @close="submitting = false" @submitted="switchTab(true)" />
  </section>
</template>

<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import BaseDialog from '@/components/common/BaseDialog.vue'
import LibraryCommunityPreviewView from '@/views/user/LibraryCommunityPreviewView.vue'
import LibraryCommunitySubmitModal from './LibraryCommunitySubmitModal.vue'
import { useLibraryFavorites } from './favorites'
import { libraryCommunityApi as api, communityBadge, communityStatus, communityError, type CommunitySkill, type SkillPage } from '@/api/libraryCommunity'

const { isFavorite, toggleFavorite, syncError } = useLibraryFavorites()
const route = useRoute()
const router = useRouter()
const tabs = [{ label: '社区精选', mine: false }, { label: '我的投稿', mine: true }]
const mine = ref(false)
const submitting = ref(false)
const editing = ref<CommunitySkill>()
const detail = ref<CommunitySkill>()
const page = ref(1)
const pageData = ref<SkillPage>()
const error = ref('')
const notice = ref('')
const loading = ref(false)
let request = 0
let detailRequest = 0

async function load(target = 1) {
  const seq = ++request
  loading.value = true
  error.value = notice.value = ''
  try {
    const result = await (mine.value ? api.mine(target) : api.approved(target))
    if (seq !== request) return
    pageData.value = result
    page.value = target
  } catch (e) { if (seq === request) error.value = communityError(e) }
  finally { if (seq === request) loading.value = false }
}
function switchTab(value: boolean) {
  mine.value = value
  pageData.value = undefined
  page.value = 1
  void load()
}
function start(skill?: CommunitySkill) {
  editing.value = skill
  submitting.value = true
}
async function inspect(id: string, edit = false) {
  const seq = ++detailRequest
  error.value = notice.value = ''
  try {
    const skill = await api.skill(id)
    if (seq !== detailRequest) return
    if (edit) start(skill)
    else detail.value = skill
  } catch (e) { if (seq === detailRequest) error.value = communityError(e) }
}
function closeDetail() {
  detail.value = undefined
  if (route.query.community) void router.replace({ query: { ...route.query, community: undefined } })
}
watch(() => route.query.community, id => {
  if (typeof id === 'string' && id.startsWith('cskill:')) {
    submitting.value = false
    void inspect(id)
  }
}, { immediate: true })
async function copyPreview(item: CommunitySkill) {
  try {
    await navigator.clipboard.writeText(location.origin + '/library/community/preview/' + item.preview_token)
    notice.value = '已复制私密预览链接，请仅分享给信任的人'
  } catch { error.value = '无法复制，请允许浏览器访问剪贴板' }
}
async function remove(item: CommunitySkill) {
  if (!window.confirm('确定删除「' + item.title + '」？预览链接会立即失效。')) return
  try {
    await api.deleteSkill(item.public_id)
    await load(pageData.value?.items.length === 1 ? Math.max(1, page.value - 1) : page.value)
  } catch (e) { error.value = communityError(e) }
}
onMounted(() => load())
</script>
