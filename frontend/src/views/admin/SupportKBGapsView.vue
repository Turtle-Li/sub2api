<template>
  <AppLayout>
    <div class="mx-auto max-w-7xl space-y-6 pb-10">
      <!-- Top Header -->
      <div class="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 class="text-xl font-semibold text-gray-900 dark:text-white">
            AI 客服知识缺口审核
          </h1>
          <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">
            汇总文档站 AI 客服未答出问题、低置信度命中与用户点踩反馈；相同提问自动合并计数，处理后侧边栏红点实时清零。
          </p>
        </div>
        <div class="flex items-center gap-2">
          <button
            type="button"
            class="btn btn-secondary"
            :disabled="loading"
            @click="loadGaps()"
          >
            刷新
          </button>
          <button
            type="button"
            class="btn btn-primary"
            @click="openCreateModal"
          >
            + 手工录入问题
          </button>
        </div>
      </div>

      <!-- Status Summary Cards -->
      <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <button
          v-for="card in summaryCards"
          :key="card.status"
          type="button"
          class="rounded-xl border p-4 text-left transition-all"
          :class="
            filters.status === card.status
              ? 'border-primary-500 bg-primary-50/60 ring-1 ring-primary-500 dark:border-primary-400 dark:bg-primary-900/20'
              : 'border-gray-200 bg-white hover:border-gray-300 dark:border-dark-700 dark:bg-dark-800 dark:hover:border-dark-600'
          "
          @click="selectStatus(card.status)"
        >
          <div class="flex items-center justify-between">
            <span class="text-xs font-medium text-gray-500 dark:text-dark-400">{{ card.label }}</span>
            <span
              v-if="card.status === 'pending' && counts.pending > 0"
              class="h-2 w-2 rounded-full bg-red-500"
            />
          </div>
          <div class="mt-2 text-2xl font-bold tabular-nums" :class="card.valueClass">
            {{ card.value }}
          </div>
        </button>
      </div>

      <!-- Filter Bar -->
      <div class="flex flex-wrap items-center gap-3 rounded-xl border border-gray-200 bg-white p-3.5 dark:border-dark-700 dark:bg-dark-800">
        <input
          v-model="filters.search"
          type="text"
          class="input min-w-[220px] flex-1"
          placeholder="搜索用户提问、反馈原因、文档路径或备注…"
          @keyup.enter="handleSearch"
        />
        <select v-model="filters.gap_type" class="input w-40" @change="handleSearch">
          <option value="all">全部来源类型</option>
          <option value="unanswered_gap">未解答缺口</option>
          <option value="thumbs_down">用户点踩</option>
          <option value="low_confidence">低置信度</option>
          <option value="manual">人工录入</option>
        </select>
        <input
          v-model="filters.kb_id"
          type="text"
          class="input w-36"
          placeholder="知识库 ID (全部)"
          @keyup.enter="handleSearch"
        />
        <button type="button" class="btn btn-secondary" @click="handleSearch">
          筛选
        </button>
      </div>

      <!-- Gaps List -->
      <div class="overflow-hidden rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
        <div v-if="loading && items.length === 0" class="p-10 text-center text-sm text-gray-500 dark:text-dark-400">
          正在加载待审核记录…
        </div>
        <div v-else-if="items.length === 0" class="p-12 text-center">
          <div class="text-sm font-medium text-gray-700 dark:text-dark-200">
            当前筛选条件下暂无 AI 客服缺口记录
          </div>
          <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">
            当用户提问命中业务关键词却未覆盖、或点击「👎 没解决」时，会自动汇总到这里并点亮侧边栏红点。
          </p>
        </div>

        <div v-else class="divide-y divide-gray-100 dark:divide-dark-700">
          <div
            v-for="item in items"
            :key="item.id"
            class="flex flex-col gap-3 p-4 transition-colors hover:bg-gray-50/70 dark:hover:bg-dark-700/40 sm:flex-row sm:items-start sm:justify-between"
          >
            <div class="min-w-0 flex-1 space-y-2">
              <div class="flex flex-wrap items-center gap-2">
                <span class="rounded-full px-2 py-0.5 text-[11px] font-semibold" :class="statusBadgeClass(item.status)">
                  {{ statusLabel(item.status) }}
                </span>
                <span class="rounded-full px-2 py-0.5 text-[11px] font-medium" :class="gapTypeBadgeClass(item.gap_type)">
                  {{ gapTypeLabel(item.gap_type) }}
                </span>
                <span class="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-[11px] text-gray-600 dark:bg-dark-700 dark:text-dark-300">
                  KB: {{ item.kb_id }}
                </span>
                <span
                  class="rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-semibold text-amber-800 dark:bg-amber-900/40 dark:text-amber-300"
                >
                  ×{{ item.hit_count }} 次提问
                </span>
                <span class="text-xs text-gray-400 dark:text-dark-400">
                  {{ formatTime(item.updated_at) }}
                </span>
              </div>

              <div class="text-sm font-semibold text-gray-900 dark:text-white">
                {{ item.user_query }}
              </div>

              <div v-if="item.feedback_reason" class="text-xs text-rose-600 dark:text-rose-400">
                反馈原因：{{ item.feedback_reason }}
              </div>

              <div
                v-if="item.suggested_doc_path || item.admin_note"
                class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-gray-500 dark:text-dark-300"
              >
                <span v-if="item.suggested_doc_path">
                  目标文档：<code class="rounded bg-gray-100 px-1 py-0.5 dark:bg-dark-700">{{ item.suggested_doc_path }}</code>
                </span>
                <span v-if="item.admin_note">备注：{{ item.admin_note }}</span>
              </div>
            </div>

            <div class="flex flex-shrink-0 flex-wrap items-center gap-1.5 sm:justify-end">
              <button type="button" class="btn btn-secondary btn-sm" @click="openReviewModal(item)">
                审校 / 写补丁
              </button>
              <button
                v-if="item.status !== 'resolved'"
                type="button"
                class="btn btn-primary btn-sm"
                :disabled="submittingId === item.id"
                @click="quickStatus(item, 'resolved')"
              >
                标为已入库
              </button>
              <button
                v-if="item.status === 'pending'"
                type="button"
                class="btn btn-secondary btn-sm"
                :disabled="submittingId === item.id"
                @click="quickStatus(item, 'ignored')"
              >
                忽略
              </button>
              <button
                type="button"
                class="rounded-lg px-2 py-1 text-xs text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-900/20"
                :disabled="submittingId === item.id"
                @click="deleteGap(item)"
              >
                删除
              </button>
            </div>
          </div>
        </div>

        <!-- Pagination -->
        <div
          v-if="total > filters.page_size"
          class="flex items-center justify-between border-t border-gray-100 px-4 py-3 text-xs text-gray-500 dark:border-dark-700 dark:text-dark-400"
        >
          <span>共 {{ total }} 条 · 第 {{ filters.page }} / {{ totalPages }} 页</span>
          <div class="flex items-center gap-2">
            <button
              type="button"
              class="btn btn-secondary btn-sm"
              :disabled="filters.page <= 1"
              @click="goPage(filters.page - 1)"
            >
              上一页
            </button>
            <button
              type="button"
              class="btn btn-secondary btn-sm"
              :disabled="filters.page >= totalPages"
              @click="goPage(filters.page + 1)"
            >
              下一页
            </button>
          </div>
        </div>
      </div>
    </div>

    <!-- Review & Patch Draft Modal -->
    <div
      v-if="reviewTarget"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-sm"
      @click.self="reviewTarget = null"
    >
      <div class="max-h-[90vh] w-full max-w-2xl overflow-y-auto rounded-2xl border border-gray-200 bg-white p-6 shadow-2xl dark:border-dark-700 dark:bg-dark-800">
        <div class="flex items-start justify-between gap-4">
          <div>
            <h2 class="text-base font-semibold text-gray-900 dark:text-white">
              审校知识缺口 #{{ reviewTarget.id }}
            </h2>
            <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">
              KB: {{ reviewTarget.kb_id }} · 命中 {{ reviewTarget.hit_count }} 次 · 检索源 {{ reviewTarget.retrieval_source }} (得分 {{ reviewTarget.top_score.toFixed(2) }})
            </p>
          </div>
          <button
            type="button"
            class="rounded-lg px-2 py-1 text-sm text-gray-400 hover:bg-gray-100 dark:hover:bg-dark-700"
            @click="reviewTarget = null"
          >
            ✕
          </button>
        </div>

        <div class="mt-4 space-y-4">
          <div class="rounded-xl bg-gray-50 p-3.5 dark:bg-dark-900/60">
            <div class="text-xs font-medium text-gray-500 dark:text-dark-400">脱敏用户提问</div>
            <div class="mt-1 text-sm font-medium text-gray-900 dark:text-white">
              {{ reviewTarget.user_query }}
            </div>
            <div v-if="reviewTarget.feedback_reason" class="mt-1.5 text-xs text-rose-600 dark:text-rose-400">
              反馈原因：{{ reviewTarget.feedback_reason }}
            </div>
          </div>

          <div v-if="reviewTarget.assistant_reply" class="rounded-xl border border-gray-200 p-3.5 dark:border-dark-700">
            <div class="text-xs font-medium text-gray-500 dark:text-dark-400">当时 AI 回复摘录</div>
            <pre class="mt-1.5 max-h-40 overflow-y-auto whitespace-pre-wrap break-words font-sans text-xs leading-relaxed text-gray-700 dark:text-dark-200">{{ reviewTarget.assistant_reply }}</pre>
          </div>

          <div v-if="reviewTarget.citations && reviewTarget.citations.length > 0" class="space-y-1.5">
            <div class="text-xs font-medium text-gray-500 dark:text-dark-400">当时命中的文档引用</div>
            <div class="flex flex-wrap gap-2">
              <a
                v-for="(cit, i) in reviewTarget.citations"
                :key="i"
                :href="cit.url"
                target="_blank"
                rel="noopener noreferrer"
                class="rounded-lg border border-gray-200 px-2.5 py-1 text-xs text-primary-600 hover:border-primary-400 dark:border-dark-700 dark:text-primary-400"
              >
                {{ cit.title }}{{ cit.section && cit.section !== cit.title ? ` · ${cit.section}` : '' }} ↗
              </a>
            </div>
          </div>

          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label class="mb-1 block text-xs font-medium text-gray-700 dark:text-dark-200">审核状态</label>
              <select v-model="reviewForm.status" class="input w-full">
                <option value="pending">待审核（保持红点）</option>
                <option value="approved">已确认待改文档</option>
                <option value="resolved">已更新入库（消除红点）</option>
                <option value="ignored">忽略 / 无需处理（消除红点）</option>
              </select>
            </div>
            <div>
              <label class="mb-1 block text-xs font-medium text-gray-700 dark:text-dark-200">目标文档路径</label>
              <input
                v-model="reviewForm.suggested_doc_path"
                type="text"
                class="input w-full font-mono text-xs"
                placeholder="例如 docs/account/wallet-routing.md"
              />
            </div>
          </div>

          <div>
            <div class="mb-1 flex items-center justify-between">
              <label class="text-xs font-medium text-gray-700 dark:text-dark-200">建议补充的知识库条款 / FAQ 草案</label>
              <button
                type="button"
                class="text-xs text-primary-600 hover:underline dark:text-primary-400"
                @click="copyFaqYaml"
              >
                {{ copiedFaq ? '已复制 YAML' : '复制为文档 FAQ YAML' }}
              </button>
            </div>
            <textarea
              v-model="reviewForm.suggested_patch"
              rows="4"
              class="input w-full text-xs leading-relaxed"
              placeholder="写下经你核实的准确解答，随后同步进 docs-site/docs/ 并运行 pnpm run kb:sync:weknora 即可更新全库…"
            />
          </div>

          <div>
            <label class="mb-1 block text-xs font-medium text-gray-700 dark:text-dark-200">管理员备注</label>
            <input
              v-model="reviewForm.admin_note"
              type="text"
              class="input w-full text-xs"
              placeholder="可选：记录本次改动原因或关联发布版本"
            />
          </div>
        </div>

        <div class="mt-6 flex items-center justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="reviewTarget = null">
            取消
          </button>
          <button
            type="button"
            class="btn btn-primary"
            :disabled="savingReview"
            @click="saveReview"
          >
            {{ savingReview ? '保存中…' : '保存审核结果' }}
          </button>
        </div>
      </div>
    </div>

    <!-- Manual Create Modal -->
    <div
      v-if="createModalOpen"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4 backdrop-blur-sm"
      @click.self="createModalOpen = false"
    >
      <div class="w-full max-w-lg rounded-2xl border border-gray-200 bg-white p-6 shadow-2xl dark:border-dark-700 dark:bg-dark-800">
        <h2 class="text-base font-semibold text-gray-900 dark:text-white">手工录入客服高频问题</h2>
        <p class="mt-1 text-xs text-gray-500 dark:text-dark-400">
          适合把微信人工客服遇到的新问题或新功能变动快速登记进待审核队列，统一迭代进文档库。
        </p>

        <div class="mt-4 space-y-3">
          <div>
            <label class="mb-1 block text-xs font-medium text-gray-700 dark:text-dark-200">知识库 ID</label>
            <input v-model="createForm.kb_id" type="text" class="input w-full font-mono text-xs" placeholder="ttapi" />
          </div>
          <div>
            <label class="mb-1 block text-xs font-medium text-gray-700 dark:text-dark-200">用户问题（必填）</label>
            <textarea
              v-model="createForm.user_query"
              rows="3"
              class="input w-full text-sm"
              placeholder="例如：团队扩容后原有个人 Key 是否需要重新生成？"
            />
          </div>
          <div>
            <label class="mb-1 block text-xs font-medium text-gray-700 dark:text-dark-200">补充说明 / 场景</label>
            <input
              v-model="createForm.feedback_reason"
              type="text"
              class="input w-full text-xs"
              placeholder="例如：微信人工客服本周被问 4 次"
            />
          </div>
        </div>

        <div class="mt-5 flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="createModalOpen = false">取消</button>
          <button
            type="button"
            class="btn btn-primary"
            :disabled="creating || !createForm.user_query.trim()"
            @click="submitCreate"
          >
            {{ creating ? '提交中…' : '加入待审清单' }}
          </button>
        </div>
      </div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import { useAppStore } from '@/stores/app'
import { useReminderStore } from '@/stores/reminders'
import {
  adminSupportKBGapsAPI,
  type SupportGapStatus,
  type SupportGapType,
  type SupportKBGapCounts,
  type SupportKBGapItem,
} from '@/api/admin/supportKbGaps'

const appStore = useAppStore()
const reminderStore = useReminderStore()

const loading = ref(false)
const submittingId = ref<number | null>(null)
const items = ref<SupportKBGapItem[]>([])
const total = ref(0)
const counts = ref<SupportKBGapCounts>({
  pending: 0,
  approved: 0,
  resolved: 0,
  ignored: 0,
  total: 0,
})

const filters = reactive({
  status: 'pending',
  gap_type: 'all',
  kb_id: '',
  search: '',
  page: 1,
  page_size: 20,
})

const totalPages = computed(() => Math.max(1, Math.ceil(total.value / filters.page_size)))

const summaryCards = computed(() => [
  {
    status: 'pending',
    label: '待审核（红点计数）',
    value: counts.value.pending,
    valueClass: counts.value.pending > 0 ? 'text-red-600 dark:text-red-400' : 'text-gray-900 dark:text-white',
  },
  {
    status: 'approved',
    label: '已确认待更新文档',
    value: counts.value.approved,
    valueClass: 'text-amber-600 dark:text-amber-400',
  },
  {
    status: 'resolved',
    label: '已更新入库',
    value: counts.value.resolved,
    valueClass: 'text-emerald-600 dark:text-emerald-400',
  },
  {
    status: 'all',
    label: '累计全部记录',
    value: counts.value.total,
    valueClass: 'text-gray-900 dark:text-white',
  },
])

const reviewTarget = ref<SupportKBGapItem | null>(null)
const savingReview = ref(false)
const copiedFaq = ref(false)
const reviewForm = reactive({
  status: 'resolved' as SupportGapStatus,
  suggested_doc_path: '',
  suggested_patch: '',
  admin_note: '',
})

const createModalOpen = ref(false)
const creating = ref(false)
const createForm = reactive({
  kb_id: 'ttapi',
  user_query: '',
  feedback_reason: '',
})

function statusLabel(st: SupportGapStatus): string {
  switch (st) {
    case 'pending':
      return '待审核'
    case 'approved':
      return '待改文档'
    case 'resolved':
      return '已入库'
    case 'ignored':
      return '已忽略'
    default:
      return st
  }
}

function statusBadgeClass(st: SupportGapStatus): string {
  switch (st) {
    case 'pending':
      return 'bg-red-100 text-red-700 dark:bg-red-900/40 dark:text-red-300'
    case 'approved':
      return 'bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-300'
    case 'resolved':
      return 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300'
    default:
      return 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-dark-300'
  }
}

function gapTypeLabel(t: SupportGapType): string {
  switch (t) {
    case 'unanswered_gap':
      return '未解答缺口'
    case 'thumbs_down':
      return '用户点踩'
    case 'low_confidence':
      return '低置信度'
    case 'manual':
      return '手工录入'
    default:
      return t
  }
}

function gapTypeBadgeClass(t: SupportGapType): string {
  switch (t) {
    case 'thumbs_down':
      return 'bg-rose-100 text-rose-700 dark:bg-rose-900/40 dark:text-rose-300'
    case 'unanswered_gap':
      return 'bg-indigo-100 text-indigo-700 dark:bg-indigo-900/40 dark:text-indigo-300'
    case 'low_confidence':
      return 'bg-sky-100 text-sky-700 dark:bg-sky-900/40 dark:text-sky-300'
    default:
      return 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-dark-300'
  }
}

function formatTime(iso: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString('zh-CN', { hour12: false })
}

async function loadGaps() {
  loading.value = true
  try {
    const res = await adminSupportKBGapsAPI.list({
      status: filters.status,
      gap_type: filters.gap_type,
      kb_id: filters.kb_id.trim() || undefined,
      search: filters.search.trim() || undefined,
      page: filters.page,
      page_size: filters.page_size,
    })
    items.value = res.items || []
    total.value = res.total || 0
    if (res.counts) counts.value = res.counts
  } catch (err: any) {
    appStore.showError(err?.message || '加载 AI 客服审核列表失败')
  } finally {
    loading.value = false
  }
}

function selectStatus(status: string) {
  filters.status = status
  filters.page = 1
  void loadGaps()
}

function handleSearch() {
  filters.page = 1
  void loadGaps()
}

function goPage(p: number) {
  filters.page = p
  void loadGaps()
}

function openReviewModal(item: SupportKBGapItem) {
  reviewTarget.value = item
  reviewForm.status = item.status === 'pending' ? 'resolved' : item.status
  reviewForm.suggested_doc_path = item.suggested_doc_path || ''
  reviewForm.suggested_patch = item.suggested_patch || ''
  reviewForm.admin_note = item.admin_note || ''
  copiedFaq.value = false
}

async function saveReview() {
  if (!reviewTarget.value) return
  savingReview.value = true
  try {
    await adminSupportKBGapsAPI.review(reviewTarget.value.id, {
      status: reviewForm.status,
      suggested_doc_path: reviewForm.suggested_doc_path,
      suggested_patch: reviewForm.suggested_patch,
      admin_note: reviewForm.admin_note,
    })
    reviewTarget.value = null
    appStore.showSuccess('已保存审核状态')
    await Promise.all([loadGaps(), reminderStore.fetchSummary(true)])
  } catch (err: any) {
    appStore.showError(err?.message || '保存审核状态失败')
  } finally {
    savingReview.value = false
  }
}

async function quickStatus(item: SupportKBGapItem, status: SupportGapStatus) {
  submittingId.value = item.id
  try {
    await adminSupportKBGapsAPI.review(item.id, { status })
    appStore.showSuccess(`已更新为「${statusLabel(status)}」`)
    await Promise.all([loadGaps(), reminderStore.fetchSummary(true)])
  } catch (err: any) {
    appStore.showError(err?.message || '更新失败')
  } finally {
    submittingId.value = null
  }
}

async function deleteGap(item: SupportKBGapItem) {
  submittingId.value = item.id
  try {
    await adminSupportKBGapsAPI.remove(item.id)
    appStore.showSuccess('已删除该条记录')
    await Promise.all([loadGaps(), reminderStore.fetchSummary(true)])
  } catch (err: any) {
    appStore.showError(err?.message || '删除失败')
  } finally {
    submittingId.value = null
  }
}

function openCreateModal() {
  createForm.kb_id = 'ttapi'
  createForm.user_query = ''
  createForm.feedback_reason = ''
  createModalOpen.value = true
}

async function submitCreate() {
  if (!createForm.user_query.trim()) return
  creating.value = true
  try {
    await adminSupportKBGapsAPI.create({
      kb_id: createForm.kb_id.trim() || 'ttapi',
      gap_type: 'manual',
      user_query: createForm.user_query.trim(),
      feedback_reason: createForm.feedback_reason.trim(),
    })
    createModalOpen.value = false
    appStore.showSuccess('已录入待审核清单')
    await Promise.all([loadGaps(), reminderStore.fetchSummary(true)])
  } catch (err: any) {
    appStore.showError(err?.message || '录入失败')
  } finally {
    creating.value = false
  }
}

async function copyFaqYaml() {
  if (!reviewTarget.value || typeof navigator === 'undefined') return
  const q = reviewTarget.value.user_query.replace(/"/g, '\\"')
  const a = (reviewForm.suggested_patch.trim() || '【请补充准确解答】').replace(/"/g, '\\"').replace(/\n+/g, ' ')
  const yaml = `- q: "${q}"\n  a: "${a}"`
  try {
    await navigator.clipboard.writeText(yaml)
    copiedFaq.value = true
    window.setTimeout(() => {
      copiedFaq.value = false
    }, 2000)
  } catch {
    copiedFaq.value = false
  }
}

onMounted(() => {
  void loadGaps()
})
</script>
