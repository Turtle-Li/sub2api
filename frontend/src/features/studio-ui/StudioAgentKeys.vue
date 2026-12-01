<template>
  <div class="space-y-4 text-sm text-gray-800 dark:text-dark-200">
    <!-- 一次性新密钥展示区：仅在内存中短暂展示，与指南复制完全隔离，关窗或切回指南立即清除 -->
    <section
      v-if="createdToken !== null"
      role="region"
      aria-label="新创建的专用密钥"
      class="rounded-lg border border-amber-300 bg-amber-50 p-3 dark:border-amber-700/60 dark:bg-amber-950/30"
    >
      <div class="flex flex-wrap items-center justify-between gap-2">
        <p class="font-semibold text-amber-900 dark:text-amber-200">
          {{ label }}专用 Key 已创建<span v-if="createdKeyId !== null">（#{{ createdKeyId }}）</span>
        </p>
        <span class="rounded bg-amber-200/80 px-2 py-0.5 text-xs font-medium text-amber-900 dark:bg-amber-900/60 dark:text-amber-200">
          仅展示一次
        </span>
      </div>
      <p class="mt-1.5 text-xs leading-relaxed text-amber-900/90 dark:text-amber-200/90">
        请立即复制并保存到你自己的 Agent 密钥配置中，关闭此窗口或切换回指南后将无法再次查看。真实 Key 只能填入密钥配置，切勿复制进调用指南或粘贴到聊天对话中。
      </p>
      <div class="mt-2.5 flex flex-col gap-2 sm:flex-row sm:items-center">
        <input
          ref="tokenInput"
          type="text"
          readonly
          :value="createdToken"
          aria-label="一次性密钥"
          class="min-w-0 flex-1 rounded-md border border-amber-300 bg-white px-2.5 py-1.5 font-mono text-xs text-gray-900 focus:outline-none focus:ring-2 focus:ring-primary-500 dark:border-dark-600 dark:bg-dark-900 dark:text-dark-100"
        />
        <button
          type="button"
          class="btn btn-primary btn-sm w-full shrink-0 sm:w-auto"
          @click="copyToken"
        >
          <Icon :name="tokenCopied ? 'check' : 'clipboard'" size="sm" aria-hidden="true" />
          {{ tokenCopied ? '已复制密钥' : '复制密钥' }}
        </button>
      </div>
      <p v-if="tokenManual" role="status" class="mt-2 text-xs text-amber-900 dark:text-amber-200">
        无法使用剪贴板，已选中密钥。请手动复制并保存到 Agent 密钥配置，切勿粘贴给聊天 AI。
      </p>
    </section>

    <!-- 加载中状态 -->
    <div
      v-if="loading"
      role="status"
      class="flex items-center justify-center rounded-lg border border-gray-200 bg-gray-50 px-4 py-8 text-sm text-gray-600 dark:border-dark-700 dark:bg-dark-900/60 dark:text-dark-300"
    >
      正在加载{{ label }}授权渠道与 Key 状态...
    </div>

    <!-- 初始读取失败 -->
    <div
      v-else-if="loadError"
      role="alert"
      class="rounded-lg border border-red-200 bg-red-50 p-3.5 text-red-800 dark:border-red-800/60 dark:bg-red-950/30 dark:text-red-200"
    >
      <p class="break-words font-medium">{{ loadError }}</p>
      <div class="mt-3 flex flex-wrap gap-2">
        <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="loadSettings">
          重新加载
        </button>
      </div>
    </div>

    <!-- 已加载面板内容 -->
    <template v-else-if="settings">
      <!-- 操作失败提示 -->
      <div
        v-if="actionError"
        role="alert"
        class="rounded-lg border border-red-200 bg-red-50 p-3 text-xs text-red-800 dark:border-red-800/60 dark:bg-red-950/30 dark:text-red-200"
      >
        <p class="break-words">{{ actionError }}</p>
      </div>

      <!-- 已有有效 Key：每种最多 1 把，不静默撤销 -->
      <section
        v-if="settings.key"
        class="rounded-lg border border-gray-200 bg-gray-50 p-3.5 dark:border-dark-700 dark:bg-dark-900/60"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex min-w-0 flex-wrap items-center gap-2">
            <h3 class="font-semibold text-gray-900 dark:text-dark-100">
              当前生效的{{ label }} Key
            </h3>
            <span class="rounded bg-gray-200 px-1.5 py-0.5 font-mono text-xs text-gray-700 dark:bg-dark-700 dark:text-dark-200">
              #{{ settings.key.id }}
            </span>
          </div>
          <span class="rounded-full bg-emerald-100 px-2 py-0.5 text-xs font-medium text-emerald-800 dark:bg-emerald-950/60 dark:text-emerald-300">
            生效中（上限 1 把）
          </span>
        </div>

        <p class="mt-1.5 text-xs leading-relaxed text-gray-600 dark:text-dark-400">
          每种工作台同一时间最多保留 1 把有效 Key。如需调整授权渠道，请先手动撤销当前 Key 再重新创建（不会静默撤销；撤销后历史计费记录仍会保留）。
        </p>

        <div class="mt-3">
          <p class="text-xs font-medium text-gray-600 dark:text-dark-400">已授权渠道</p>
          <div v-if="settings.key.channels.length > 0" class="mt-1.5 flex flex-wrap gap-1.5">
            <span
              v-for="ch in settings.key.channels"
              :key="ch.id"
              class="max-w-full break-words rounded-md border border-gray-200 bg-white px-2 py-1 text-xs text-gray-800 dark:border-dark-600 dark:bg-dark-800 dark:text-dark-200"
            >
              {{ ch.name }}
            </span>
          </div>
          <p v-else class="mt-1 text-xs text-gray-500 dark:text-dark-400">暂无关联渠道</p>
        </div>

        <!-- 显式撤销与内联二次确认（避免嵌套弹窗） -->
        <div v-if="!confirmRevoke" class="mt-4 flex flex-wrap items-center justify-end gap-2">
          <button
            type="button"
            class="btn btn-secondary btn-sm w-full text-red-600 hover:text-red-700 sm:w-auto dark:text-red-400"
            :disabled="revoking"
            @click="openRevokeConfirm"
          >
            撤销当前 Key
          </button>
        </div>

        <div
          v-else
          role="region"
          aria-label="确认撤销当前 Key"
          class="mt-4 rounded-lg border border-red-200 bg-red-50 p-3 dark:border-red-800/60 dark:bg-red-950/30"
        >
          <p class="text-xs font-semibold text-red-900 dark:text-red-200">
            确认撤销{{ label }} Key（#{{ settings.key.id }}）？
          </p>
          <p class="mt-1 text-xs leading-relaxed text-red-800 dark:text-red-300">
            撤销后该密钥将立即失效且无法恢复，使用此 Key 的 Agent 将无法继续调用；历史计费与用量记录会继续保留。
          </p>
          <div class="mt-3 flex flex-wrap items-center justify-end gap-2">
            <button
              type="button"
              class="btn btn-secondary btn-sm w-full sm:w-auto"
              :disabled="revoking"
              @click="cancelRevokeConfirm"
            >
              取消
            </button>
            <button
              type="button"
              class="btn btn-primary btn-sm w-full bg-red-600 hover:bg-red-700 sm:w-auto"
              :disabled="revoking"
              @click="handleRevokeConfirm"
            >
              {{ revoking ? '撤销中...' : '确认撤销' }}
            </button>
          </div>
        </div>
      </section>

      <!-- 无有效 Key：可选择渠道创建 -->
      <section v-else class="space-y-3">
        <!-- 无可用授权渠道：准确反馈，不引导借用网页钱包 / JWT -->
        <div
          v-if="settings.channels.length === 0"
          role="status"
          class="rounded-lg border border-gray-200 bg-gray-50 p-4 text-gray-700 dark:border-dark-700 dark:bg-dark-900/60 dark:text-dark-300"
        >
          <p class="font-semibold text-gray-900 dark:text-dark-100">暂无可授权的{{ label }}渠道</p>
          <p class="mt-1.5 text-xs leading-relaxed text-gray-600 dark:text-dark-400">
            当前账号下没有可用于「{{ label }}」的授权渠道，因此暂时无法创建{{ label }}专用 Key。请联系管理员为你分配或启用对应的{{ label }}服务渠道后再试。
          </p>
        </div>

        <!-- 渠道勾选列表（最多 12 个） -->
        <template v-else>
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div>
              <h3 class="font-semibold text-gray-900 dark:text-dark-100">选择授权渠道</h3>
              <p class="text-xs text-gray-500 dark:text-dark-400">
                勾选允许此{{ label }} Key 调用的渠道（最多 {{ MAX_CHANNELS }} 个）。点击「确认创建 Key」后才会生成。
              </p>
            </div>
            <span class="shrink-0 rounded bg-gray-100 px-2 py-0.5 text-xs font-medium text-gray-700 dark:bg-dark-800 dark:text-dark-200">
              已选 {{ selectedGroupIds.length }} / {{ MAX_CHANNELS }}
            </span>
          </div>

          <div class="grid max-h-60 grid-cols-1 gap-2 overflow-y-auto pr-0.5 sm:grid-cols-2">
            <label
              v-for="ch in settings.channels"
              :key="ch.id"
              :class="[
                'flex min-w-0 cursor-pointer items-start gap-2.5 rounded-lg border p-2.5 transition-colors',
                isSelected(ch.id)
                  ? 'border-primary-500 bg-primary-50/70 dark:border-primary-500 dark:bg-primary-950/20'
                  : 'border-gray-200 bg-white hover:bg-gray-50 dark:border-dark-700 dark:bg-dark-900 dark:hover:bg-dark-800',
                creating || (!isSelected(ch.id) && selectedGroupIds.length >= MAX_CHANNELS)
                  ? 'cursor-not-allowed opacity-60'
                  : ''
              ]"
            >
              <input
                type="checkbox"
                class="mt-0.5 h-4 w-4 shrink-0 rounded border-gray-300 text-primary-600 focus:ring-primary-500"
                :value="ch.id"
                :checked="isSelected(ch.id)"
                :disabled="creating || (!isSelected(ch.id) && selectedGroupIds.length >= MAX_CHANNELS)"
                @change="toggleChannel(ch.id)"
              />
              <span class="min-w-0 break-words text-xs font-medium leading-5 text-gray-800 dark:text-dark-200">
                {{ ch.name }}
              </span>
            </label>
          </div>

          <div class="flex flex-col gap-2 pt-1 sm:flex-row sm:items-center sm:justify-between">
            <p class="text-xs text-gray-500 dark:text-dark-400">
              <template v-if="selectedGroupIds.length === 0">请至少勾选 1 个授权渠道。</template>
              <template v-else-if="selectedGroupIds.length >= MAX_CHANNELS">
                已达单把 Key 最多 {{ MAX_CHANNELS }} 个渠道上限。
              </template>
              <template v-else>每种工作台最多 1 把有效 Key，密钥仅创建时显示一次。</template>
            </p>
            <button
              type="button"
              class="btn btn-primary btn-sm w-full shrink-0 sm:w-auto"
              :disabled="!canCreate"
              @click="handleCreate"
            >
              {{ creating ? '创建中...' : '确认创建 Key' }}
            </button>
          </div>
        </template>
      </section>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { useClipboard } from '@/composables/useClipboard'
import type { StudioGuideKind } from './guides'
import {
  STUDIO_AGENT_MAX_CHANNELS,
  createStudioAgentKey,
  deleteStudioAgentKey,
  extractStudioAgentError,
  getStudioAgentSettings,
  type StudioAgentSettings
} from './studioAgentApi'

const props = withDefaults(
  defineProps<{
    kind: StudioGuideKind
    active?: boolean
  }>(),
  { active: true }
)

const MAX_CHANNELS = STUDIO_AGENT_MAX_CHANNELS
const { copyToClipboard, copied: tokenCopied } = useClipboard()

const loading = ref(false)
const loadError = ref<string | null>(null)
const actionError = ref<string | null>(null)
const settings = ref<StudioAgentSettings | null>(null)
const selectedGroupIds = ref<number[]>([])
const creating = ref(false)
const revoking = ref(false)
const confirmRevoke = ref(false)

// 仅保存在内存中的一次性密钥，绝不写入本地存储，关闭/切走/卸载立即清零
const createdToken = ref<string | null>(null)
const createdKeyId = ref<number | null>(null)
const tokenManual = ref(false)
const tokenInput = ref<HTMLInputElement>()

let epoch = 0
let loadSeq = 0
let disposed = false

const label = computed(() => (props.kind === 'image' ? '生图' : '生视频'))
const canCreate = computed(
  () =>
    !creating.value &&
    !loading.value &&
    Boolean(settings.value) &&
    settings.value?.key === null &&
    selectedGroupIds.value.length > 0 &&
    selectedGroupIds.value.length <= MAX_CHANNELS
)

function resetTransientState() {
  epoch += 1
  loading.value = false
  loadError.value = null
  actionError.value = null
  settings.value = null
  selectedGroupIds.value = []
  creating.value = false
  revoking.value = false
  confirmRevoke.value = false
  createdToken.value = null
  createdKeyId.value = null
  tokenManual.value = false
}

function isStale(requestEpoch: number): boolean {
  return disposed || !props.active || requestEpoch !== epoch
}

async function loadSettings() {
  if (!props.active || disposed) return
  const requestEpoch = epoch
  const seq = ++loadSeq
  loading.value = true
  loadError.value = null
  actionError.value = null

  try {
    const res = await getStudioAgentSettings(props.kind)
    if (isStale(requestEpoch) || seq !== loadSeq) return
    settings.value = res
    selectedGroupIds.value = []
    confirmRevoke.value = false
  } catch (err) {
    if (isStale(requestEpoch) || seq !== loadSeq) return
    loadError.value = extractStudioAgentError(err, `读取${label.value} Key 配置失败，请重试`)
  } finally {
    if (!isStale(requestEpoch) && seq === loadSeq) {
      loading.value = false
    }
  }
}

function isSelected(id: number): boolean {
  return selectedGroupIds.value.includes(id)
}

function toggleChannel(id: number) {
  if (creating.value) return
  if (isSelected(id)) {
    selectedGroupIds.value = selectedGroupIds.value.filter((item) => item !== id)
    return
  }
  if (selectedGroupIds.value.length >= MAX_CHANNELS) return
  selectedGroupIds.value = [...selectedGroupIds.value, id]
}

async function handleCreate() {
  if (!canCreate.value || !settings.value) return
  const requestEpoch = epoch
  const chosenIds = [...selectedGroupIds.value]
  const chosenChannels = settings.value.channels.filter((ch) => chosenIds.includes(ch.id))

  creating.value = true
  actionError.value = null

  try {
    const res = await createStudioAgentKey(props.kind, chosenIds)
    if (isStale(requestEpoch)) return
    createdToken.value = res.token
    createdKeyId.value = res.id
    tokenManual.value = false
    settings.value = {
      channels: settings.value?.channels ?? chosenChannels,
      key: {
        id: res.id,
        channels: chosenChannels
      }
    }
    selectedGroupIds.value = []
    confirmRevoke.value = false
  } catch (err) {
    if (isStale(requestEpoch)) return
    actionError.value = extractStudioAgentError(err, `创建${label.value} Key 失败，请稍后重试`)
  } finally {
    if (!isStale(requestEpoch)) {
      creating.value = false
    }
  }
}

function openRevokeConfirm() {
  if (revoking.value || !settings.value?.key) return
  actionError.value = null
  confirmRevoke.value = true
}

function cancelRevokeConfirm() {
  if (revoking.value) return
  confirmRevoke.value = false
}

async function handleRevokeConfirm() {
  if (revoking.value || !settings.value?.key) return
  const requestEpoch = epoch
  const targetId = settings.value.key.id

  revoking.value = true
  actionError.value = null

  try {
    await deleteStudioAgentKey(props.kind, targetId)
    if (isStale(requestEpoch)) return
    settings.value = {
      channels: settings.value?.channels ?? [],
      key: null
    }
    confirmRevoke.value = false
    createdToken.value = null
    createdKeyId.value = null
    tokenManual.value = false
    selectedGroupIds.value = []
  } catch (err) {
    if (isStale(requestEpoch)) return
    actionError.value = extractStudioAgentError(err, `撤销${label.value} Key 失败，请稍后重试`)
  } finally {
    if (!isStale(requestEpoch)) {
      revoking.value = false
    }
  }
}

async function copyToken() {
  if (!createdToken.value) return
  const ok = await copyToClipboard(createdToken.value, '已复制密钥，请粘贴到 Agent 密钥配置中')
  tokenManual.value = !ok
  if (!ok) {
    tokenInput.value?.focus()
    tokenInput.value?.select()
  }
}

watch(
  [() => props.active, () => props.kind],
  ([isActive]) => {
    resetTransientState()
    if (isActive) {
      void loadSettings()
    }
  },
  { immediate: true }
)

onUnmounted(() => {
  disposed = true
  resetTransientState()
})
</script>
