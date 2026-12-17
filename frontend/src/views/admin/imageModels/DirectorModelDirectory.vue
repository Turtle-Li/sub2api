<template>
  <div class="space-y-4">
    <DirectorWalletCard />
    <section class="card overflow-hidden" aria-label="AI 导演可用模型目录">
      <div
        class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-200 px-5 py-4 dark:border-dark-600"
      >
        <div class="space-y-0.5">
          <div class="flex flex-wrap items-center gap-2">
            <h2 class="text-base font-semibold text-gray-900 dark:text-gray-100">AI 导演模型配置</h2>
            <span
              v-if="!loading && !error"
              class="inline-flex items-center rounded-md bg-teal-50 px-2 py-0.5 text-xs font-medium text-teal-700 dark:bg-teal-900/25 dark:text-teal-300"
            >
              已开放 {{ activeSummary.groups }} 个分组 · {{ activeSummary.models }} 个模型
            </span>
          </div>
          <p class="text-xs text-gray-500 dark:text-gray-400">
            仅展示各系列最新两代按量文本模型（GPT 默认置顶），不可用或未开放项在前台直接不显示。
          </p>
        </div>
        <button
          type="button"
          class="btn btn-secondary btn-sm"
          :disabled="loading || saving"
          @click="handleReloadClick"
        >
          刷新
        </button>
      </div>

      <div
        v-if="!loading && catalog && (!catalog.creative_canvas_enabled || !catalog.playground_enabled)"
        role="status"
        class="border-b border-amber-200 bg-amber-50 px-5 py-3 text-xs text-amber-800 dark:border-amber-800/50 dark:bg-amber-900/20 dark:text-amber-200"
      >
        <span v-if="!catalog.creative_canvas_enabled && !catalog.playground_enabled">
          当前服务端尚未开启创作画布与 AI 导演文本通道（需配置 <code>gateway.creative_canvas_enabled</code> 和 <code>gateway.playground_enabled</code>），可先提前配置模型策略。
        </span>
        <span v-else-if="!catalog.playground_enabled">
          当前服务端尚未开启 AI 导演文本通道（需在配置中开启 <code>gateway.playground_enabled: true</code> 并重启生效），可先提前配置模型策略。
        </span>
        <span v-else>
          当前服务端尚未开启创作画布开关（需在配置中开启 <code>gateway.creative_canvas_enabled: true</code> 并重启生效），可先提前配置模型策略。
        </span>
      </div>

      <div
        v-if="saveMessage"
        role="status"
        class="flex flex-wrap items-center justify-between gap-2 border-b border-emerald-200 bg-emerald-50 px-5 py-3 text-xs text-emerald-800 dark:border-emerald-800/50 dark:bg-emerald-900/20 dark:text-emerald-200"
      >
        <span>{{ saveMessage }}</span>
        <button
          type="button"
          class="font-medium underline underline-offset-2 hover:opacity-80"
          @click="saveMessage = ''"
        >
          知道了
        </button>
      </div>

      <div
        v-if="saveError"
        role="alert"
        class="flex flex-wrap items-center justify-between gap-2 border-b border-red-200 bg-red-50 px-5 py-3 text-xs text-red-700 dark:border-red-800/50 dark:bg-red-900/20 dark:text-red-300"
      >
        <span>{{ saveError }}</span>
        <button
          v-if="conflictReloadNeeded"
          type="button"
          class="btn btn-secondary btn-sm"
          :disabled="loading"
          @click="load()"
        >
          重新加载最新配置
        </button>
      </div>

      <p v-if="loading" role="status" class="p-8 text-center text-sm text-gray-500 dark:text-gray-400">
        加载中...
      </p>

      <div
        v-else-if="error"
        role="alert"
        class="m-5 space-y-3 rounded-xl border border-red-200 bg-red-50 p-4 text-sm text-red-700 dark:border-red-800/50 dark:bg-red-900/20 dark:text-red-300"
      >
        <p>{{ error }}</p>
        <button type="button" class="btn btn-secondary btn-sm" @click="load()">重试</button>
      </div>

      <template v-else>
        <!-- 模式切换条 -->
        <div
          class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-200 bg-gray-50/70 px-5 py-3.5 dark:border-dark-600 dark:bg-dark-900/35"
        >
          <div class="flex flex-wrap items-center gap-2" role="radiogroup" aria-label="AI 导演模型开放模式">
            <button
              type="button"
              role="radio"
              :aria-checked="!draftRestricted"
              class="btn btn-sm"
              :class="!draftRestricted ? 'btn-primary' : 'btn-secondary'"
              :disabled="saving"
              @click="setMode(false)"
            >
              全部可用按量模型
            </button>
            <button
              type="button"
              role="radio"
              :aria-checked="draftRestricted"
              class="btn btn-sm"
              :class="draftRestricted ? 'btn-primary' : 'btn-secondary'"
              :disabled="saving"
              @click="setMode(true)"
            >
              自定义勾选开放
            </button>
          </div>

          <div v-if="draftRestricted && groups.length" class="flex flex-wrap items-center gap-2 text-xs">
            <button
              type="button"
              class="text-primary-600 hover:underline dark:text-primary-400"
              :disabled="saving"
              @click="selectAllGroups"
            >
              全选全部
            </button>
            <span class="text-gray-300 dark:text-dark-600">|</span>
            <button
              type="button"
              class="text-gray-500 hover:text-gray-800 hover:underline dark:text-gray-400 dark:hover:text-gray-200"
              :disabled="saving"
              @click="clearAllGroups"
            >
              清空选择
            </button>
          </div>
        </div>

        <div
          v-if="!groups.length"
          class="space-y-3 p-8 text-center text-sm text-gray-500 dark:text-gray-400"
        >
          <p>暂无可供 AI 导演使用的按量文本分组。</p>
          <p class="text-xs">
            请先在「分组管理」和「渠道管理」配置启用的按量（standard）文本分组及渠道模型。
          </p>
        </div>

        <ul v-else class="divide-y divide-gray-200 dark:divide-dark-600">
          <li
            v-for="group in groups"
            :key="group.id"
            class="px-5 py-4 transition-colors"
            :class="draftRestricted && isGroupSelected(group) ? 'bg-primary-50/25 dark:bg-primary-950/10' : ''"
          >
            <div class="flex flex-wrap items-center justify-between gap-3">
              <div class="flex min-w-0 items-center gap-3">
                <input
                  v-if="draftRestricted"
                  type="checkbox"
                  class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500 dark:bg-dark-800"
                  :checked="isGroupFullySelected(group)"
                  :indeterminate.prop="isGroupPartiallySelected(group)"
                  :disabled="saving"
                  :aria-label="`选择分组 ${group.name}`"
                  @change="toggleGroup(group)"
                />
                <div class="min-w-0">
                  <div class="flex flex-wrap items-center gap-2">
                    <strong class="text-sm font-semibold text-gray-900 dark:text-gray-100">
                      {{ group.name }}
                    </strong>
                    <span
                      class="inline-flex items-center rounded-md bg-gray-100 px-2 py-0.5 text-[11px] font-medium text-gray-600 dark:bg-dark-700 dark:text-gray-300"
                    >
                      {{ platformLabel(group.platform) }}
                    </span>
                    <span
                      class="inline-flex items-center rounded-md bg-emerald-50 px-2 py-0.5 text-[11px] font-medium text-emerald-700 dark:bg-emerald-900/25 dark:text-emerald-300"
                    >
                      {{ formatRate(group.rate_multiplier) }}
                    </span>
                    <span
                      v-if="group.is_exclusive"
                      class="inline-flex items-center rounded-md bg-indigo-50 px-2 py-0.5 text-[11px] font-medium text-indigo-700 dark:bg-indigo-900/25 dark:text-indigo-300"
                    >
                      专属分组
                    </span>
                  </div>
                  <p
                    v-if="group.description"
                    class="mt-0.5 truncate text-xs text-gray-500 dark:text-gray-400"
                  >
                    {{ group.description }}
                  </p>
                </div>
              </div>

              <div class="flex shrink-0 items-center gap-3">
                <span class="text-xs text-gray-500 dark:text-gray-400">
                  <template v-if="!draftRestricted">
                    全部 {{ group.models.length }} 个模型
                  </template>
                  <template v-else-if="isGroupAllMode(group.id)">
                    全组同步（{{ group.models.length }}）
                  </template>
                  <template v-else>
                    已选 {{ selectedModelCount(group) }} / {{ group.models.length }}
                  </template>
                </span>
                <button
                  type="button"
                  class="btn btn-secondary btn-sm"
                  :aria-expanded="!collapsedGroupIds.has(group.id)"
                  @click="toggleCollapse(group.id)"
                >
                  {{ collapsedGroupIds.has(group.id) ? '展开模型' : '收起' }}
                </button>
              </div>
            </div>

            <div
              v-if="!collapsedGroupIds.has(group.id)"
              class="mt-3 pl-0 sm:pl-7"
            >
              <div class="flex flex-wrap gap-2">
                <template v-if="draftRestricted">
                  <label
                    v-for="modelName in group.models"
                    :key="modelName"
                    class="inline-flex cursor-pointer items-center gap-2 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors select-none"
                    :class="
                      isModelSelected(group, modelName)
                        ? 'border-primary-300 bg-primary-50 text-primary-800 dark:border-primary-700/70 dark:bg-primary-900/30 dark:text-primary-200'
                        : 'border-gray-200 bg-white text-gray-600 hover:border-gray-300 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-300'
                    "
                  >
                    <input
                      type="checkbox"
                      class="h-3.5 w-3.5 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500 dark:bg-dark-900"
                      :checked="isModelSelected(group, modelName)"
                      :disabled="saving"
                      @change="toggleModel(group, modelName)"
                    />
                    <span class="font-mono">{{ modelName }}</span>
                  </label>
                </template>
                <template v-else>
                  <span
                    v-for="modelName in group.models"
                    :key="modelName"
                    class="inline-flex items-center rounded-lg border border-gray-200 bg-gray-50 px-2.5 py-1.5 font-mono text-xs text-gray-700 dark:border-dark-600 dark:bg-dark-800/80 dark:text-gray-200"
                  >
                    {{ modelName }}
                  </span>
                </template>
              </div>
            </div>
          </li>
        </ul>

        <!-- 底部保存栏 -->
        <div
          class="flex flex-wrap items-center justify-between gap-3 border-t border-gray-200 bg-gray-50/50 px-5 py-3.5 dark:border-dark-600 dark:bg-dark-900/30"
        >
          <p
            role="status"
            class="text-xs"
            :class="dirty ? 'font-medium text-amber-700 dark:text-amber-300' : 'text-gray-500 dark:text-gray-400'"
          >
            <template v-if="dirty">有未保存修改</template>
            <template v-else-if="draftRestricted && activeSummary.models === 0">
              当前已清空模型选择，前台 AI 导演将不展示任何模型。
            </template>
            <template v-else>当前为已保存配置</template>
          </p>
          <div class="flex flex-wrap items-center gap-2">
            <button
              v-if="dirty"
              type="button"
              class="btn btn-secondary btn-sm"
              :disabled="saving"
              @click="resetDraft"
            >
              还原
            </button>
            <button
              type="button"
              class="btn btn-primary btn-sm"
              :disabled="saving || !dirty || !revision"
              @click="savePolicy"
            >
              {{ saving ? '保存中...' : '保存配置' }}
            </button>
          </div>
        </div>
      </template>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import DirectorWalletCard from './DirectorWalletCard.vue'
import {
  getCanvasDirectorModels,
  updateCanvasDirectorModels,
  type CanvasDirectorAdminCatalog,
  type CanvasDirectorAdminGroup,
  type CanvasDirectorGroupRule,
  type CanvasDirectorModelPolicy,
} from '@/api/admin/directorModels'
import { extractApiErrorMessage } from '@/utils/apiError'

interface GroupDraftEntry {
  allModels: boolean
  models: Set<string>
}

const PLATFORM_LABELS: Record<string, string> = {
  openai: 'OpenAI',
  anthropic: 'Anthropic',
  gemini: 'Gemini',
  antigravity: 'Antigravity',
  deepseek: 'DeepSeek',
  zhipu: '智谱 GLM',
  kimi: 'Kimi',
  minimax: 'MiniMax',
  grok: 'Grok',
  composite: '组合分组',
  workbuddy: 'WorkBuddy',
  opencode_go: 'OpenCode',
}

const loading = ref(false)
const saving = ref(false)
const error = ref('')
const saveError = ref('')
const saveMessage = ref('')
const conflictReloadNeeded = ref(false)

const revision = ref('')
const savedPolicy = ref<CanvasDirectorModelPolicy>({ restricted: false, groups: [] })
const catalog = ref<CanvasDirectorAdminCatalog | null>(null)

const draftRestricted = ref(false)
const draftRules = ref<Map<number, GroupDraftEntry>>(new Map())
const collapsedGroupIds = ref<Set<number>>(new Set())

let loadSeq = 0

const groups = computed<readonly CanvasDirectorAdminGroup[]>(() => catalog.value?.groups ?? [])

function platformLabel(platform: string): string {
  return PLATFORM_LABELS[platform] || platform
}

function formatRate(rate: number): string {
  if (!Number.isFinite(rate)) return '按量'
  return `按量 ${Number(rate.toFixed(4))}x`
}

function cloneRulesFromPolicy(
  policy: CanvasDirectorModelPolicy,
  availGroups: readonly CanvasDirectorAdminGroup[],
): Map<number, GroupDraftEntry> {
  const map = new Map<number, GroupDraftEntry>()
  if (!policy.restricted) {
    for (const g of availGroups) {
      map.set(g.id, { allModels: true, models: new Set(g.models) })
    }
    return map
  }
  const groupById = new Map(availGroups.map(g => [g.id, g]))
  for (const rule of policy.groups ?? []) {
    const group = groupById.get(rule.group_id)
    if (!group) continue
    if (rule.all_models) {
      map.set(group.id, { allModels: true, models: new Set(group.models) })
    } else {
      const wanted = new Set((rule.models ?? []).map(m => m.toLowerCase()))
      const matched = group.models.filter(m => wanted.has(m.toLowerCase()))
      if (matched.length > 0) {
        map.set(group.id, {
          allModels: matched.length === group.models.length,
          models: new Set(matched),
        })
      }
    }
  }
  return map
}

function buildPolicyFromDraft(): CanvasDirectorModelPolicy {
  if (!draftRestricted.value) {
    return { restricted: false, groups: [] }
  }
  const rules: CanvasDirectorGroupRule[] = []
  for (const g of groups.value) {
    const entry = draftRules.value.get(g.id)
    if (!entry) continue
    if (entry.allModels) {
      rules.push({ group_id: g.id, all_models: true })
    } else {
      const models = g.models.filter(m => entry.models.has(m))
      if (models.length > 0) {
        rules.push({ group_id: g.id, all_models: false, models })
      }
    }
  }
  return { restricted: true, groups: rules }
}

function serializeComparable(policy: CanvasDirectorModelPolicy): string {
  if (!policy.restricted) {
    return JSON.stringify({ restricted: false, groups: [] })
  }
  const groupById = new Map(groups.value.map(g => [g.id, g]))
  const normalized: CanvasDirectorGroupRule[] = []
  for (const rule of policy.groups ?? []) {
    const g = groupById.get(rule.group_id)
    if (!g) continue
    if (rule.all_models) {
      normalized.push({ group_id: g.id, all_models: true })
    } else {
      const wanted = new Set((rule.models ?? []).map(m => m.toLowerCase()))
      const models = g.models.filter(m => wanted.has(m.toLowerCase()))
      if (models.length === g.models.length && models.length > 0) {
        normalized.push({ group_id: g.id, all_models: true })
      } else if (models.length > 0) {
        normalized.push({ group_id: g.id, all_models: false, models })
      }
    }
  }
  return JSON.stringify({ restricted: true, groups: normalized })
}

const dirty = computed(() => {
  if (!revision.value) return false
  return serializeComparable(buildPolicyFromDraft()) !== serializeComparable(savedPolicy.value)
})

const activeSummary = computed(() => {
  if (!draftRestricted.value) {
    const totalModels = groups.value.reduce((acc, g) => acc + g.models.length, 0)
    return { groups: groups.value.length, models: totalModels }
  }
  let groupCount = 0
  let modelCount = 0
  for (const g of groups.value) {
    const count = selectedModelCount(g)
    if (count > 0) {
      groupCount += 1
      modelCount += count
    }
  }
  return { groups: groupCount, models: modelCount }
})

function isGroupAllMode(groupId: number): boolean {
  return Boolean(draftRules.value.get(groupId)?.allModels)
}

function selectedModelCount(group: CanvasDirectorAdminGroup): number {
  const entry = draftRules.value.get(group.id)
  if (!entry) return 0
  if (entry.allModels) return group.models.length
  return group.models.filter(m => entry.models.has(m)).length
}

function isGroupSelected(group: CanvasDirectorAdminGroup): boolean {
  return selectedModelCount(group) > 0
}

function isGroupFullySelected(group: CanvasDirectorAdminGroup): boolean {
  return group.models.length > 0 && selectedModelCount(group) === group.models.length
}

function isGroupPartiallySelected(group: CanvasDirectorAdminGroup): boolean {
  const count = selectedModelCount(group)
  return count > 0 && count < group.models.length
}

function isModelSelected(group: CanvasDirectorAdminGroup, modelName: string): boolean {
  const entry = draftRules.value.get(group.id)
  if (!entry) return false
  return entry.allModels || entry.models.has(modelName)
}

function setMode(restricted: boolean) {
  saveError.value = ''
  saveMessage.value = ''
  if (draftRestricted.value === restricted) return
  draftRestricted.value = restricted
  if (restricted && draftRules.value.size === 0 && !savedPolicy.value.restricted) {
    const next = new Map<number, GroupDraftEntry>()
    for (const g of groups.value) {
      next.set(g.id, { allModels: true, models: new Set(g.models) })
    }
    draftRules.value = next
  }
}

function toggleGroup(group: CanvasDirectorAdminGroup) {
  saveError.value = ''
  saveMessage.value = ''
  const next = new Map(draftRules.value)
  if (isGroupFullySelected(group)) {
    next.delete(group.id)
  } else {
    next.set(group.id, { allModels: true, models: new Set(group.models) })
  }
  draftRules.value = next
}

function toggleModel(group: CanvasDirectorAdminGroup, modelName: string) {
  saveError.value = ''
  saveMessage.value = ''
  const next = new Map(draftRules.value)
  const existing = next.get(group.id)
  const selected = new Set<string>(
    existing ? (existing.allModels ? group.models : existing.models) : [],
  )
  if (selected.has(modelName)) {
    selected.delete(modelName)
  } else {
    selected.add(modelName)
  }
  if (selected.size === 0) {
    next.delete(group.id)
  } else {
    next.set(group.id, {
      allModels: selected.size === group.models.length,
      models: selected,
    })
  }
  draftRules.value = next
}

function selectAllGroups() {
  saveError.value = ''
  saveMessage.value = ''
  const next = new Map<number, GroupDraftEntry>()
  for (const g of groups.value) {
    next.set(g.id, { allModels: true, models: new Set(g.models) })
  }
  draftRules.value = next
}

function clearAllGroups() {
  saveError.value = ''
  saveMessage.value = ''
  draftRules.value = new Map()
}

function toggleCollapse(groupId: number) {
  const next = new Set(collapsedGroupIds.value)
  if (next.has(groupId)) next.delete(groupId)
  else next.add(groupId)
  collapsedGroupIds.value = next
}

function resetDraft() {
  saveError.value = ''
  saveMessage.value = ''
  conflictReloadNeeded.value = false
  draftRestricted.value = savedPolicy.value.restricted
  draftRules.value = cloneRulesFromPolicy(savedPolicy.value, groups.value)
}

async function load() {
  const seq = ++loadSeq
  loading.value = true
  error.value = ''
  saveError.value = ''
  conflictReloadNeeded.value = false
  try {
    const res = await getCanvasDirectorModels()
    if (seq !== loadSeq) return
    revision.value = res.revision
    savedPolicy.value = res.policy
    catalog.value = res.catalog
    draftRestricted.value = res.policy.restricted
    draftRules.value = cloneRulesFromPolicy(res.policy, res.catalog.groups ?? [])
  } catch (err) {
    if (seq !== loadSeq) return
    error.value = extractApiErrorMessage(err, '加载 AI 导演模型配置失败，请重试。')
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

async function savePolicy() {
  if (saving.value || !revision.value) return
  saving.value = true
  saveError.value = ''
  saveMessage.value = ''
  conflictReloadNeeded.value = false
  try {
    const nextPolicy = buildPolicyFromDraft()
    const snapshot = await updateCanvasDirectorModels({
      expected_revision: revision.value,
      policy: nextPolicy,
    })
    revision.value = snapshot.revision
    savedPolicy.value = snapshot.policy
    draftRestricted.value = snapshot.policy.restricted
    draftRules.value = cloneRulesFromPolicy(snapshot.policy, groups.value)
    saveMessage.value = 'AI 导演模型配置已保存并立即生效。'
  } catch (err: unknown) {
    const status = (err as { status?: number; response?: { status?: number } })?.status ??
      (err as { response?: { status?: number } })?.response?.status
    if (status === 409) {
      conflictReloadNeeded.value = true
      saveError.value = '配置已被其他管理员修改，请先重新加载后再保存。'
    } else {
      saveError.value = extractApiErrorMessage(err, '保存 AI 导演模型配置失败，请重试。')
    }
  } finally {
    saving.value = false
  }
}

function handleReloadClick() {
  if (!canLeave()) return
  void load()
}

function hasDraft(): boolean {
  return dirty.value
}

function canLeave(): boolean {
  if (saving.value) return false
  if (!dirty.value) return true
  return window.confirm('AI 导演模型配置有未保存修改，确定放弃并离开吗？')
}

function reload(): boolean {
  if (!canLeave()) return false
  void load()
  return true
}

defineExpose({ canLeave, hasDraft, reload })

onMounted(() => {
  void load()
})
</script>
