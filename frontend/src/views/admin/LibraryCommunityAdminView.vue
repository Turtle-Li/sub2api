<template>
  <AppLayout>
    <div class="space-y-5">
      <header class="flex flex-wrap items-center justify-between gap-3 border-b pb-4 dark:border-dark-700">
        <h1 class="text-xl font-semibold">灵感库社区审核</h1>
        <select v-model="status" class="input w-auto" aria-label="审核状态" @change="load(1)">
          <option v-for="(label, value) in communityStatus" :key="value" :value="value">{{ label }}</option>
        </select>
      </header>
      <p v-if="error" class="text-red-600" role="alert">{{ error }}</p>
      <p v-if="loading" role="status">正在加载…</p>
      <p v-else-if="!results?.items.length">没有{{ communityStatus[status] }}的投稿。</p>
      <ul v-else class="divide-y divide-gray-200 dark:divide-dark-700">
        <li v-for="item in results.items" :key="item.public_id" class="flex flex-wrap items-center justify-between gap-4 py-4">
          <div class="min-w-0 space-y-1">
            <p class="break-all font-medium">{{ item.title }}</p>
            <p class="break-all text-sm text-gray-600 dark:text-gray-300">{{ communityBadge(item.source_type) }} · {{ item.canonical_repo || item.public_id }}</p>
          </div>
          <button class="btn btn-secondary" @click="inspect(item.public_id)">{{ status === 'pending_review' ? '审核投稿' : '查看详情' }}</button>
        </li>
      </ul>
      <div class="flex justify-end gap-2">
        <button v-if="page > 1" class="btn btn-secondary" @click="load(page - 1)">上一页</button>
        <button v-if="results?.has_more" class="btn btn-secondary" @click="load(page + 1)">下一页</button>
      </div>
    </div>
    <BaseDialog :show="!!detail" title="投稿详情" width="wide" mobile-sheet @close="detail = undefined">
      <div v-if="detail" class="space-y-5">
        <p class="break-all text-sm">用户 #{{ detail.user_id }} · {{ detail.public_id }} · 版本 {{ detail.revision }}</p>
        <LibraryCommunityPreviewView :key="detail.public_id" :skill="detail" />
        <div v-if="detail.source_type === 'github'" class="space-y-1 break-all text-sm">
          <p>去重依据 · {{ detail.canonical_repo }} / {{ detail.canonical_skill_key || '默认 Skill' }}</p>
          <p>{{ duplicate }}</p>
        </div>
        <label class="block text-sm">审核意见
          <textarea v-model="note" :readonly="detail.status !== 'pending_review'" class="input mt-2" maxlength="2000" rows="3" />
        </label>
        <p v-if="error" class="text-red-600" role="alert">{{ error }}</p>
        <div v-if="detail.status === 'pending_review'" class="flex justify-end gap-3">
          <button class="btn btn-secondary" :disabled="busy" @click="moderate('reject')">驳回</button>
          <button class="btn btn-primary" :disabled="busy" @click="moderate('approve')">通过并公开</button>
        </div>
      </div>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import LibraryCommunityPreviewView from '@/views/user/LibraryCommunityPreviewView.vue'
import { libraryCommunityApi as api, communityBadge, communityError, communityStatus, type CommunitySkill, type SkillStatus, type SkillPage } from '@/api/libraryCommunity'

const status = ref<SkillStatus>('pending_review')
const results = ref<SkillPage>()
const detail = ref<CommunitySkill>()
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const note = ref('')
const duplicate = ref('')
const page = ref(1)
let request = 0
async function load(target: number) {
  const seq = ++request
  loading.value = true
  error.value = ''
  results.value = undefined
  try {
    const result = await api.adminList(status.value, target)
    if (seq !== request) return
    results.value = result
    page.value = target
  } catch (e) { if (seq === request) error.value = communityError(e) }
  finally { if (seq === request) loading.value = false }
}
async function inspect(id: string) {
  error.value = ''
  try {
    const item = await api.adminSkill(id)
    detail.value = item
    note.value = item.review_note || ''
    if (item.source_type === 'github') {
      duplicate.value = '正在查询重复项…'
      const result = await api.check(item.canonical_repo, item.canonical_skill_key)
      if (detail.value?.public_id !== id) return
      duplicate.value = result.duplicate && result.existing_id !== id
        ? result.message + ' · ' + result.existing_id : '未发现其他重复项'
    }
  } catch (e) { error.value = communityError(e) }
}
async function moderate(decision: 'approve' | 'reject') {
  const item = detail.value
  if (!item || busy.value) return
  busy.value = true
  error.value = ''
  try {
    await api.moderate(item.public_id, decision, note.value, item.revision)
    detail.value = undefined
    await load(results.value?.items.length === 1 ? Math.max(1, page.value - 1) : page.value)
  } catch (e) { error.value = communityError(e) }
  finally { busy.value = false }
}
onMounted(() => load(1))
</script>
