<template>
  <BaseDialog :show="open" :title="created ? '投稿已送审' : edit ? '编辑并重新送审' : '提交社区 Skill'" width="wide" mobile-sheet @close="close">
    <div v-if="created" class="space-y-4">
      <h3 class="text-lg font-medium">{{ created.title }}</h3>
      <p class="text-sm">通过审核后会出现在社区。持有下方链接的人现在就能查看正文和附件，请仅分享给信任的人。</p>
      <a class="block break-all text-sm underline" :href="previewUrl" target="_blank" rel="noreferrer">{{ previewUrl }}</a>
      <button class="btn btn-primary" @click="copy">{{ copied ? '已复制' : '复制私密预览链接' }}</button>
    </div>
    <form v-else @submit.prevent="submit">
      <fieldset :disabled="busy" class="min-w-0 space-y-4 text-sm">
        <div class="flex flex-wrap gap-2">
          <button v-for="option in sources" :key="option" type="button"
            :disabled="!!edit && edit.source_type !== option" :aria-pressed="source === option"
            :class="['btn', source === option ? 'btn-primary' : 'btn-secondary']" @click="source = option">
            {{ option === 'github' ? 'GitHub 推荐' : '原创托管' }} · {{ option === 'github' ? githubUsed + '/10' : originalUsed + '/5' }}
          </button>
        </div>
        <p class="text-gray-600 dark:text-gray-300">{{ communityBadge(source) }}。待审和已通过的投稿占用名额。</p>
        <p v-if="full" class="text-amber-700 dark:text-amber-300">名额已满，请在「我的投稿」中删除不再需要的条目。</p>
        <label class="block">名称
          <input v-model.trim="title" class="input mt-1" required maxlength="120" placeholder="Skill 名称" />
        </label>
        <label class="block">简介
          <textarea v-model="description" class="input mt-1" rows="2" maxlength="2000" placeholder="它能帮你完成什么任务？" />
        </label>
        <template v-if="source === 'github'">
          <label class="block">GitHub 仓库
            <input v-model.trim="repo" class="input mt-1" required placeholder="https://github.com/owner/repo" />
          </label>
          <label class="block">Skill 名称参数（可选）
            <input v-model.trim="key" class="input mt-1" placeholder="同一仓库有多个 Skill 时填写 --skill 参数值" />
          </label>
          <div aria-live="polite" class="space-y-2 break-words">
            <p v-if="checking">正在检查官方库与社区投稿…</p>
            <p v-else-if="checkError" class="text-red-600">{{ checkError }}</p>
            <template v-else-if="check">
              <code class="block rounded-lg bg-gray-100 p-3 dark:bg-dark-800">{{ check.install_cmd }}</code>
              <p v-if="check.duplicate" class="text-amber-800 dark:text-amber-300">
                {{ check.message }}
                <RouterLink v-if="check.existing_id && check.source !== 'official_excluded'" :to="libraryItemLocation(check.existing_id)" class="underline" @click="close">查看已有条目</RouterLink>
              </p>
              <p v-else class="text-green-700 dark:text-green-300">未发现重复条目</p>
            </template>
          </div>
        </template>
        <template v-else>
          <label class="block">SKILL.md
            <textarea v-model="markdown" class="input mt-1 font-mono text-sm" rows="10" required placeholder="粘贴 Markdown 原文" />
          </label>
          <div class="space-y-2">
            <div class="flex flex-wrap justify-between gap-2" :class="tooLarge && 'text-red-600'">
              <span>附件 {{ existing.length + files.length }}/10</span>
              <span>{{ bytes.toLocaleString() }} 字节 / 5 MiB（含正文）</span>
            </div>
            <progress class="block h-2 w-full accent-primary-600" :value="bytes" :max="maxBytes" aria-label="已用空间" />
            <input type="file" class="w-full text-sm" aria-label="添加附件" multiple :accept="accept" @change="chooseFiles" />
            <p class="text-xs text-gray-500">{{ accept }}，请勿上传密钥或个人信息。</p>
            <div v-for="file in existing" :key="file.id" class="flex justify-between gap-3">
              <span class="break-all">{{ file.rel_path }}</span>
              <button type="button" class="text-red-600" @click="deleteFile(file.id)">删除</button>
            </div>
            <div v-for="(file, index) in files" :key="file.name" class="flex justify-between gap-3">
              <span class="break-all">{{ file.name }}</span>
              <button type="button" class="text-red-600" @click="files.splice(index, 1)">移除</button>
            </div>
          </div>
        </template>
        <button class="btn btn-primary" :disabled="disabled">{{ busy ? '正在提交…' : '提交审核' }}</button>
      </fieldset>
    </form>
    <p v-if="error" class="mt-3 text-sm text-red-600" role="alert">{{ error }}</p>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import {
  libraryCommunityApi as api, libraryItemLocation, communityBadge, communityError,
  type SkillSource, type CommunitySkill, type CommunityFile, type DuplicateCheck, type SkillDraft,
} from '@/api/libraryCommunity'

const props = defineProps<{ open: boolean; edit?: CommunitySkill }>()
const emit = defineEmits<{ close: []; submitted: [skill: CommunitySkill] }>()
const sources: SkillSource[] = ['github', 'original']
const accept = '.md,.txt,.json,.yaml,.yml,.png,.jpg,.jpeg,.webp,.gif'
const maxBytes = 5 << 20
const source = ref<SkillSource>('github')
const title = ref('')
const description = ref('')
const repo = ref('')
const key = ref('')
const markdown = ref('')
const existing = ref<CommunityFile[]>([])
const files = ref<File[]>([])
const githubUsed = ref<number | string>('–')
const originalUsed = ref<number | string>('–')
const busy = ref(false)
const error = ref('')
const checkError = ref('')
const check = ref<DuplicateCheck>()
const checking = ref(false)
const created = ref<CommunitySkill>()
const copied = ref(false)
const previewUrl = computed(() => location.origin + '/library/community/preview/' + created.value?.preview_token)
const bytes = computed(() => new TextEncoder().encode(markdown.value).length
  + existing.value.reduce((sum, f) => sum + f.size, 0) + files.value.reduce((sum, f) => sum + f.size, 0))
const tooLarge = computed(() => bytes.value > maxBytes || existing.value.length + files.value.length > 10)
const full = computed(() => (!props.edit || props.edit.status === 'rejected')
  && (source.value === 'github' ? Number(githubUsed.value) >= 10 : Number(originalUsed.value) >= 5))
const disabled = computed(() => busy.value || !title.value || full.value || (source.value === 'github'
  ? checking.value || !check.value || check.value.duplicate : !markdown.value.trim() || tooLarge.value))

watch(() => props.open, async (open, _, cleanup) => {
  if (!open) return
  let active = true
  cleanup(() => { active = false })
  const old = props.edit
  created.value = undefined
  copied.value = false
  error.value = ''
  source.value = old?.source_type || 'github'
  title.value = old?.title || ''
  description.value = old?.description || ''
  repo.value = old?.canonical_repo || ''
  key.value = old?.canonical_skill_key || ''
  markdown.value = old?.skill_markdown || ''
  existing.value = [...(old?.files || [])]
  files.value = []
  try {
    const quotas = await api.mine()
    if (active) {
      githubUsed.value = quotas.github_used
      originalUsed.value = quotas.original_used
    }
  } catch (e) { if (active) error.value = communityError(e) }
}, { immediate: true })

watch([() => props.open, source, repo, key], ([open, type, raw, arg], _, cleanup) => {
  check.value = undefined
  checking.value = false
  checkError.value = ''
  if (!open || type !== 'github' || !raw) return
  checking.value = true
  let active = true
  const timer = setTimeout(async () => {
    try {
      const result = await api.check(raw, arg, props.edit?.public_id)
      if (active) check.value = result
    } catch (e) { if (active) checkError.value = communityError(e) }
    finally { if (active) checking.value = false }
  }, 350)
  cleanup(() => { active = false; clearTimeout(timer) })
}, { immediate: true })

function close() { if (!busy.value) emit('close') }
function chooseFiles(event: Event) {
  const input = event.target as HTMLInputElement
  const next = [...files.value, ...Array.from(input.files || [])]
  input.value = ''
  error.value = ''
  const names = [...existing.value.map(f => f.rel_path), ...next.map(f => f.name)]
  if (new Set(names).size !== names.length || names.some(name => name.toLowerCase() === 'skill.md')) {
    error.value = '附件不能重名或覆盖 SKILL.md'
  } else if (next.some(file => !accept.split(',').includes(file.name.slice(file.name.lastIndexOf('.')).toLowerCase()))) {
    error.value = '请选择允许的文本或图片文件'
  } else files.value = next
}
async function deleteFile(id: number) {
  if (!props.edit || !window.confirm('立即删除此附件？已通过的投稿将重新进入待审。')) return
  busy.value = true
  try {
    await api.deleteFile(props.edit.public_id, id)
    existing.value = existing.value.filter(file => file.id !== id)
  } catch (e) { error.value = communityError(e) }
  finally { busy.value = false }
}
function encodeFile(file: File) {
  return new Promise<{ rel_path: string; content: string }>((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve({ rel_path: file.name, content: String(reader.result).split(',')[1] })
    reader.onerror = () => reject(new Error('无法读取附件，请重新选择'))
    reader.readAsDataURL(file)
  })
}
async function submit() {
  if (disabled.value) return
  busy.value = true
  error.value = ''
  try {
    const draft: SkillDraft = { source_type: source.value, title: title.value, description: description.value }
    if (source.value === 'github') {
      draft.repo = repo.value
      draft.skill_key = key.value
    } else {
      draft.skill_markdown = markdown.value
      draft.files = await Promise.all(files.value.map(encodeFile))
    }
    created.value = props.edit ? await api.edit(props.edit.public_id, draft) : await api.submit(draft)
    emit('submitted', created.value)
  } catch (e) {
    error.value = communityError(e)
    const metadata = (e as { metadata?: Partial<DuplicateCheck> }).metadata
    if (check.value && metadata?.source) {
      check.value = { ...check.value, ...metadata, duplicate: true, message: error.value }
    }
  } finally { busy.value = false }
}
async function copy() {
  try { await navigator.clipboard.writeText(previewUrl.value); copied.value = true }
  catch { error.value = '复制失败，请直接选择链接复制' }
}
</script>
