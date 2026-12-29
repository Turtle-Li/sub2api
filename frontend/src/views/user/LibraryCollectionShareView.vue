<template>
  <main class="mx-auto max-w-3xl space-y-6 px-5 py-10 text-gray-900 dark:text-white sm:py-16">
    <RouterLink to="/library" class="text-sm text-primary-600 dark:text-primary-400">返回灵感库</RouterLink>
    <p v-if="loading" role="status">正在读取合集…</p>
    <p v-if="error" role="alert" class="text-red-600">{{ error }}</p>
    <template v-if="collection">
      <header class="space-y-3">
        <h1 class="break-words text-3xl font-semibold">{{ collection.title }}</h1>
        <p class="whitespace-pre-wrap break-words text-gray-600 dark:text-gray-300">{{ collection.description }}</p>
        <div class="flex flex-wrap items-center gap-3 pt-2">
          <button class="btn btn-primary" :disabled="cloning || cloned" @click="clone">
            {{ cloned ? '已克隆到我的私密合集' : cloning ? '正在克隆…' : '克隆到我的合集' }}
          </button>
          <RouterLink v-if="compare" :to="compare" class="btn btn-secondary">一键对比</RouterLink>
          <span class="text-sm text-gray-500">共 {{ collection.items?.length || 0 }} 条</span>
        </div>
      </header>
      <ol class="divide-y divide-gray-200 border-t border-gray-200 dark:divide-dark-700 dark:border-dark-700">
        <li v-for="(item, index) in collection.items" :key="item.item_id" class="flex gap-4 py-5">
          <span class="font-mono text-sm text-gray-500">{{ String(index + 1).padStart(2, '0') }}</span>
          <div class="min-w-0 space-y-2">
            <RouterLink :to="libraryItemLocation(item.item_id)" class="break-all font-medium hover:underline">
              {{ item.title || item.item_id }} ↗
            </RouterLink>
            <p v-if="item.note" class="whitespace-pre-wrap break-words text-sm leading-6 text-gray-600 dark:text-gray-300">{{ item.note }}</p>
          </div>
        </li>
      </ol>
      <p v-if="!collection.items?.length">这个合集还没有条目。</p>
    </template>
  </main>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { libraryCommunityApi as api, libraryItemLocation, communityError, compareLocation, type LibraryCollection } from '@/api/libraryCommunity'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const collection = ref<LibraryCollection>()
const error = ref('')
const loading = ref(true)
const cloning = ref(false)
const cloned = ref(false)
const compare = computed(() => compareLocation(collection.value?.items || []))

watch(() => route.params.code, async (code, _, cleanup) => {
  let active = true
  cleanup(() => { active = false })
  loading.value = true
  collection.value = undefined
  error.value = ''
  cloned.value = false
  try {
    const result = await api.share(String(code))
    if (active) collection.value = result
  } catch (e) {
    if (active) error.value = communityError(e)
  } finally {
    if (active) loading.value = false
  }
}, { immediate: true })

async function clone() {
  if (!auth.isAuthenticated) {
    await router.push({ path: '/login', query: { redirect: route.fullPath } })
    return
  }
  const source = collection.value
  if (!source || cloning.value) return
  cloning.value = true
  error.value = ''
  try {
    await api.clone(source.share_code)
    if (source === collection.value) cloned.value = true
  } catch (e) {
    error.value = communityError(e)
  } finally {
    cloning.value = false
  }
}
</script>
