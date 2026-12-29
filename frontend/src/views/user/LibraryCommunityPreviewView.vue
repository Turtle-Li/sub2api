<template>
  <article class="space-y-5 break-words text-gray-900 dark:text-gray-100" :class="!skill && 'mx-auto max-w-3xl px-5 py-12'">
    <RouterLink v-if="!skill" to="/library/skills" class="text-sm text-primary-600 dark:text-primary-400">返回灵感库</RouterLink>
    <p v-if="feedback" role="status" class="text-sm">{{ feedback }}</p>
    <template v-if="item">
      <header class="space-y-2">
        <div class="flex flex-wrap gap-3 text-sm">
          <span class="font-medium text-primary-700 dark:text-primary-300">{{ communityBadge(item.source_type) }}</span>
          <span>{{ communityStatus[item.status] }}</span>
        </div>
        <h1 class="text-2xl font-semibold">{{ item.title }}</h1>
        <p class="whitespace-pre-wrap leading-7 text-gray-600 dark:text-gray-300">{{ item.description }}</p>
      </header>
      <section v-if="item.source_type === 'github'" class="space-y-3">
        <a :href="'https://github.com/' + item.canonical_repo" target="_blank" rel="noopener noreferrer" class="underline">{{ item.canonical_repo }} ↗</a>
        <code class="block rounded-lg bg-gray-100 p-4 text-sm dark:bg-dark-800">{{ item.install_cmd }}</code>
        <p class="text-sm text-amber-800 dark:text-amber-300">第三方仓库可能包含可执行代码，请核查来源和权限后再安装。</p>
        <button class="btn btn-secondary" @click="copy(item.install_cmd)">复制安装命令</button>
      </section>
      <section v-else class="space-y-3">
        <h2 class="font-medium">SKILL.md</h2>
        <pre class="max-h-[55vh] overflow-auto whitespace-pre-wrap break-words rounded-lg bg-gray-100 p-4 text-sm leading-6 dark:bg-dark-800">{{ item.skill_markdown }}</pre>
        <h2 v-if="item.files?.length" class="font-medium">附件</h2>
        <button v-for="file in item.files" :key="file.id" class="block text-left text-sm underline" @click="download(file)">
          下载 {{ file.rel_path }} · {{ file.size.toLocaleString() }} 字节
        </button>
      </section>
    </template>
    <p v-else-if="!feedback" role="status">正在读取预览…</p>
  </article>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import {
  libraryCommunityApi as api, communityBadge, communityStatus, communityError, copyInstallCommand,
  downloadCommunityFile, type CommunitySkill, type CommunityFile,
} from '@/api/libraryCommunity'

const props = defineProps<{ skill?: CommunitySkill }>()
const route = useRoute()
const preview = ref<CommunitySkill>()
const item = computed(() => props.skill || preview.value)
const token = computed(() => props.skill ? '' : String(route.params.token || ''))
const feedback = ref('')

watch(token, async (value, _, cleanup) => {
  let active = true
  cleanup(() => { active = false })
  preview.value = undefined
  feedback.value = ''
  if (!value) return
  try {
    const result = await api.preview(value)
    if (active) preview.value = result
  } catch (e) {
    if (active) feedback.value = communityError(e)
  }
}, { immediate: true })

async function copy(command: string) {
  try {
    if (await copyInstallCommand(command)) feedback.value = '安装命令已复制'
  } catch { feedback.value = '复制失败，请手动复制上方命令' }
}

async function download(file: CommunityFile) {
  if (!item.value) return
  try {
    await downloadCommunityFile(item.value.public_id, file, token.value)
  } catch (e) { feedback.value = communityError(e) }
}
</script>
