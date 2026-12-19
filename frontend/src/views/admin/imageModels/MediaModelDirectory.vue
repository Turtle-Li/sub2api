<template>
  <div class="space-y-4">
    <section class="card overflow-hidden" :aria-label="title">
      <div
        class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-200 px-5 py-4 dark:border-dark-600"
      >
        <h2 class="text-base font-semibold text-gray-900 dark:text-gray-100">{{ title }}</h2>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="load">
          刷新
        </button>
      </div>

      <p v-if="refreshPending" role="status" class="border-b border-gray-200 px-5 py-3 text-sm text-gray-600 dark:border-dark-600 dark:text-gray-400">
        高级配置已更新。当前编辑仍对应打开时的模型和分组，关闭编辑后会刷新目录。
      </p>

      <div
        v-if="!loading && priceSavedNotice"
        role="status"
        class="flex flex-wrap items-center justify-between gap-2 border-b border-emerald-200 bg-emerald-50 px-5 py-3 text-xs text-emerald-800 dark:border-emerald-800/50 dark:bg-emerald-900/20 dark:text-emerald-200"
      >
        <span>{{ priceSavedNotice }}</span>
        <button
          type="button"
          class="font-medium underline underline-offset-2 hover:opacity-80"
          @click="priceSavedNotice = ''"
        >
          知道了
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
        <button type="button" class="btn btn-secondary btn-sm" @click="load">重试</button>
      </div>
      <p
        v-else-if="!rows.length"
        class="p-8 text-center text-sm text-gray-500 dark:text-gray-400"
      >
        {{ emptyMessage }}
      </p>
      <ul v-else class="divide-y divide-gray-200 dark:divide-dark-600">
        <li
          v-for="row in rows"
          :key="row.key"
          class="flex flex-col gap-3 px-5 py-4 transition-colors sm:flex-row sm:items-center sm:justify-between"
          :class="activePolicyRow?.key === row.key || activePriceRow?.key === row.key || activePublishRow?.key === row.key
            ? 'bg-primary-50/50 ring-1 ring-inset ring-primary-200/70 dark:bg-primary-950/20 dark:ring-primary-800/40'
            : 'hover:bg-gray-50/70 dark:hover:bg-dark-800/40'"
        >
          <div class="min-w-0 break-words text-sm text-gray-900 dark:text-gray-100">
            <strong class="font-semibold">{{ row.label }}</strong><template v-if="row.meta"><span class="text-xs text-gray-500 dark:text-gray-400"> ({{ row.meta }})</span></template>
            —
            <span
              class="inline-flex items-center rounded-md px-2 py-0.5 text-xs font-medium"
              :class="statusBadgeClass(row.statusTone)"
            >
              {{ row.status }}
            </span>
            <MediaPublishReadiness
              v-if="readinessForRow(row)"
              :item="readinessForRow(row)!"
            />
          </div>
          <div class="flex flex-wrap items-center gap-2 sm:shrink-0 sm:justify-end">
            <button
              v-if="readinessForRow(row)"
              type="button"
              class="btn btn-sm"
              :class="activePublishRow?.key === row.key ? 'btn-primary' : 'btn-secondary'"
              :disabled="refreshPending && activePublishRow?.key !== row.key"
              :aria-expanded="activePublishRow?.key === row.key"
              :aria-label="`发布台：${row.label}`"
              :data-testid="`open-publish-drawer-${row.id}`"
              @click="togglePublishDrawer(row)"
            >
              发布台
            </button>
            <button
              :ref="(el) => setTriggerRef(policyTriggerRefs, row.key, el)"
              type="button"
              class="btn btn-sm"
              :class="activePolicyRow?.key === row.key ? 'btn-primary' : 'btn-secondary'"
              :disabled="!policySnapshot?.revision || (refreshPending && activePolicyRow?.key !== row.key)"
              :aria-expanded="activePolicyRow?.key === row.key"
              :aria-controls="activePolicyRow?.key === row.key ? policyEditorRegionId : undefined"
              :aria-label="`编辑启停与原价：${row.label}`"
              @click="togglePolicyEditor(row)"
            >
              启停与原价
            </button>
            <span
              v-if="row.priceDisabledReason"
              :id="priceReasonId(row.key)"
              class="text-xs text-gray-500 dark:text-gray-400"
            >
              {{ row.priceDisabledReason }}
            </span>
            <button
              :ref="(el) => setTriggerRef(priceTriggerRefs, row.key, el)"
              type="button"
              class="btn btn-sm"
              :class="activePriceRow?.key === row.key ? 'btn-primary' : 'btn-secondary'"
              :disabled="!row.priceTarget || (refreshPending && activePriceRow?.key !== row.key)"
              :aria-expanded="row.priceTarget ? activePriceRow?.key === row.key : undefined"
              :aria-controls="
                row.priceTarget && activePriceRow?.key === row.key ? priceEditorRegionId : undefined
              "
              :aria-describedby="row.priceDisabledReason ? priceReasonId(row.key) : undefined"
              :aria-label="`编辑本站价：${row.label}`"
              @click="togglePriceEditor(row)"
            >
              编辑本站价
            </button>
          </div>
        </li>
      </ul>
    </section>

    <div
      v-if="(activePolicyRow && policySnapshot) || activePriceRow?.priceTarget || (activePublishRow && activePublishReadiness)"
      class="fixed inset-0 z-50 flex justify-end bg-slate-950/35 backdrop-blur-sm transition-opacity dark:bg-slate-950/60"
      @click.self="closeActiveDrawer"
      @keydown.esc.prevent="closeActiveDrawer"
    >
      <aside
        v-if="activePolicyRow && policySnapshot"
        :id="policyEditorRegionId"
        ref="policyEditorRegionRef"
        :aria-label="`启停与官方原价：${activePolicyRow.label}`"
        role="region"
        tabindex="-1"
        class="media-glass-drawer flex h-full w-full max-w-[560px] flex-col border-l border-white/60 bg-white/90 shadow-2xl outline-none backdrop-blur-2xl dark:border-white/10 dark:bg-dark-900/90"
      >
        <div class="flex items-center justify-between gap-3 border-b border-gray-200/80 px-5 py-4 dark:border-dark-700/80">
          <div class="min-w-0">
            <span class="inline-flex items-center rounded-full bg-primary-50 px-2 py-0.5 text-[11px] font-semibold text-primary-700 dark:bg-primary-900/40 dark:text-primary-300">
              启停与官方原价
            </span>
            <h3 class="mt-1 truncate text-base font-semibold text-gray-900 dark:text-gray-100">
              {{ activePolicyRow.label }}
            </h3>
          </div>
          <button
            type="button"
            class="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-gray-200/80 bg-white/70 text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:border-dark-600 dark:bg-dark-800/70 dark:text-gray-400 dark:hover:bg-dark-700 dark:hover:text-gray-100"
            aria-label="关闭编辑抽屉"
            @click="closeActiveDrawer"
          >
            ✕
          </button>
        </div>
        <div class="flex-1 overflow-y-auto p-5">
          <MediaModelPolicyEditor
            :key="activePolicyRow.key"
            ref="policyEditorRef"
            :kind="activePolicyRow.kind"
            :model="activePolicyRow.id"
            :label="activePolicyRow.label"
            :tiers="activePolicyRow.officialPriceTiers"
            :policy="policySnapshot"
            :replacement-options="activePolicyRow.kind === 'video' ? videoReplacementOptions : undefined"
            @saved="onPolicySnapshot"
            @reloaded="onPolicySnapshot"
            @cancel="closePolicyEditor"
          />
        </div>
      </aside>

      <aside
        v-else-if="activePriceRow?.priceTarget"
        :id="priceEditorRegionId"
        ref="priceEditorRegionRef"
        :aria-label="`编辑本站价：${activePriceRow.label}`"
        role="region"
        tabindex="-1"
        class="media-glass-drawer flex h-full w-full max-w-[560px] flex-col border-l border-white/60 bg-white/90 shadow-2xl outline-none backdrop-blur-2xl dark:border-white/10 dark:bg-dark-900/90"
      >
        <div class="flex items-center justify-between gap-3 border-b border-gray-200/80 px-5 py-4 dark:border-dark-700/80">
          <div class="min-w-0">
            <span class="inline-flex items-center rounded-full bg-emerald-50 px-2 py-0.5 text-[11px] font-semibold text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300">
              本站配置价
            </span>
            <h3 class="mt-1 truncate text-base font-semibold text-gray-900 dark:text-gray-100">
              {{ activePriceRow.label }}
            </h3>
          </div>
          <button
            type="button"
            class="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-gray-200/80 bg-white/70 text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:border-dark-600 dark:bg-dark-800/70 dark:text-gray-400 dark:hover:bg-dark-700 dark:hover:text-gray-100"
            aria-label="关闭编辑抽屉"
            @click="closeActiveDrawer"
          >
            ✕
          </button>
        </div>
        <div class="flex-1 overflow-y-auto p-5">
          <MediaModelPriceEditor
            ref="priceEditorRef"
            :target="activePriceRow.priceTarget"
            :label="activePriceRow.label"
            @saved="onPriceSaved"
            @cancel="closePriceEditor(true)"
          />
        </div>
      </aside>

      <aside
        v-else-if="activePublishRow && activePublishReadiness"
        :aria-label="`一站式发布台：${activePublishRow.label}`"
        role="region"
        tabindex="-1"
        class="media-glass-drawer flex h-full w-full max-w-[640px] flex-col border-l border-white/60 bg-white/95 shadow-2xl outline-none backdrop-blur-2xl dark:border-white/10 dark:bg-dark-900/95"
      >
        <div class="flex items-center justify-between gap-3 border-b border-gray-200/80 px-5 py-4 dark:border-dark-700/80">
          <div class="min-w-0">
            <span class="inline-flex items-center rounded-full bg-indigo-50 px-2 py-0.5 text-[11px] font-semibold text-indigo-700 dark:bg-indigo-900/40 dark:text-indigo-300">
              一站式五端发布台
            </span>
            <h3 class="mt-1 truncate text-base font-semibold text-gray-900 dark:text-gray-100">
              {{ activePublishRow.label }}
            </h3>
          </div>
          <button
            type="button"
            class="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-gray-200/80 bg-white/70 text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:border-dark-600 dark:bg-dark-800/70 dark:text-gray-400 dark:hover:bg-dark-700 dark:hover:text-gray-100"
            aria-label="关闭发布台抽屉"
            @click="closePublishDrawer"
          >
            ✕
          </button>
        </div>
        <div class="flex-1 overflow-y-auto p-5">
          <MediaPublishDrawer
            :key="activePublishRow.key"
            ref="publishDrawerRef"
            :item="activePublishReadiness"
            :write-enabled="publishWriteEnabled"
            @applied="onPublishApplied"
            @cancel="closePublishDrawer"
          />
        </div>
      </aside>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref, useId, watch, type ComponentPublicInstance } from 'vue'
import {
  getImageModels,
  getImageStudioWalletGroup,
  type AdminImageModel,
  type ImageModelCatalogue,
  type ImageStudioWalletConfig,
} from '@/api/admin/imageModels'
import {
  getMediaStudioModelPolicy,
  type MediaStudioModelKind,
  type MediaStudioModelPolicyEntry,
  type MediaStudioModelPolicySnapshot,
  type MediaStudioVideoModel as VideoModel,
} from '@/api/admin/mediaStudio'
import type { AdminGroup } from '@/types'
import { extractApiErrorMessage } from '@/utils/apiError'
import MediaModelPolicyEditor from './MediaModelPolicyEditor.vue'
import MediaModelPriceEditor from './MediaModelPriceEditor.vue'
import MediaPublishReadiness from './MediaPublishReadiness.vue'
import MediaPublishDrawer from './MediaPublishDrawer.vue'
import {
  getMediaPublishReadiness,
  type MediaPublishApplyResponse,
  type MediaPublishReadinessItem,
} from '@/api/admin/mediaPublish'
import type { MediaPriceTarget } from './mediaGroupPrice'

type PolicyResponse = Awaited<ReturnType<typeof getMediaStudioModelPolicy>>
type RowStatusTone = 'ready' | 'paused' | 'delisted' | 'muted'

interface MediaModelDirectoryRow {
  readonly key: string
  readonly kind: MediaStudioModelKind
  readonly id: string
  readonly label: string
  readonly meta: string
  readonly status: string
  readonly statusTone: RowStatusTone
  readonly priceTarget: MediaPriceTarget | null
  readonly priceDisabledReason: string
  readonly officialPriceTiers: readonly string[]
}

const DEFAULT_IMAGE_PRICE_TIERS = ['1K', '2K', '4K'] as const
const SUPPORTED_IMAGE_PRICE_TIERS = new Set<string>(DEFAULT_IMAGE_PRICE_TIERS)

const props = withDefaults(defineProps<{ kind?: MediaStudioModelKind; refreshToken?: number }>(), {
  kind: 'video',
})

const emit = defineEmits<{
  'price-saved': [payload: { target: MediaPriceTarget; group: AdminGroup }]
  'policy-snapshot': [snapshot: MediaStudioModelPolicySnapshot]
}>()

const idPrefix = useId()
const priceEditorRegionId = `${idPrefix}-price-editor`
const policyEditorRegionId = `${idPrefix}-policy-editor`

const data = ref<PolicyResponse | null>(null)
const walletGroup = ref<ImageStudioWalletConfig | null>(null)
const imageCatalogue = ref<ImageModelCatalogue | null>(null)
const loading = ref(false)
const error = ref('')
const activePriceRowKey = ref<string | null>(null)
const priceSavedNotice = ref('')
const priceEditorRegionRef = ref<HTMLElement | null>(null)
const priceEditorRef = ref<InstanceType<typeof MediaModelPriceEditor> | null>(null)
const priceTriggerRefs = new Map<string, HTMLButtonElement>()
const activePolicyRowKey = ref<string | null>(null)
const policyEditorRegionRef = ref<HTMLElement | null>(null)
const policyEditorRef = ref<InstanceType<typeof MediaModelPolicyEditor> | null>(null)
const policyTriggerRefs = new Map<string, HTMLButtonElement>()
const activePublishRowKey = ref<string | null>(null)
const publishDrawerRef = ref<InstanceType<typeof MediaPublishDrawer> | null>(null)
const readinessByKey = ref<Record<string, MediaPublishReadinessItem>>({})
const publishWriteEnabled = ref(false)
const refreshPending = ref(false)
const hasOpenEditors = computed(() =>
  Boolean(activePriceRowKey.value || activePolicyRowKey.value || activePublishRowKey.value)
)
let loadSeq = 0

const isImage = computed(() => props.kind === 'image')
const title = computed(() => (isImage.value ? '图片模型目录' : '视频模型目录'))
const policySnapshot = computed<MediaStudioModelPolicySnapshot | null>(() => data.value?.policy ?? null)

function isValidGroupId(groupId: unknown): groupId is number {
  return typeof groupId === 'number' && Number.isSafeInteger(groupId) && groupId > 0
}

function getPolicyEntry(
  kind: MediaStudioModelKind,
  id: string,
): MediaStudioModelPolicyEntry | null {
  const map = data.value?.policy?.models?.[kind]
  if (!map) return null
  return map[id] ?? map[id.trim().toLowerCase()] ?? null
}

function resolveVideoPriceTiers(item: VideoModel): string[] {
  const seen = new Set<string>()
  const tiers: string[] = []
  const route = item.upstream_routing
  const source = item.price_tiers?.length ? item.price_tiers : route?.price_tiers?.length ? route.price_tiers : Object.keys(route?.tiers ?? {})
  for (const raw of source) {
    const tier = raw.trim()
    if (tier && !seen.has(tier)) {
      seen.add(tier)
      tiers.push(tier)
    }
  }
  return tiers
}

function resolveImagePriceTiers(item: AdminImageModel): string[] {
  if (!item.capabilities) {
    return [...DEFAULT_IMAGE_PRICE_TIERS]
  }
  const seen = new Set<string>()
  const tiers: string[] = []
  for (const raw of item.capabilities.image_sizes ?? []) {
    const tier = raw.trim().toUpperCase()
    if (SUPPORTED_IMAGE_PRICE_TIERS.has(tier) && !seen.has(tier)) {
      seen.add(tier)
      tiers.push(tier)
    }
  }
  return tiers
}

function buildVideoPriceState(item: VideoModel): {
  target: MediaPriceTarget | null
  reason: string
} {
  if (!isValidGroupId(item.group_id)) {
    return { target: null, reason: '未绑定固定分组' }
  }
  if (item.price_storage !== 'model_pricing' && item.price_storage !== 'video_model_prices') {
    return { target: null, reason: '价卡存储方式不支持' }
  }
  const tiers = resolveVideoPriceTiers(item)
  if (!tiers.length) {
    return { target: null, reason: '无可编辑档位' }
  }
  return {
    target: {
      kind: 'video',
      id: item.id,
      groupId: item.group_id,
      storage: item.price_storage,
      tiers,
      upstreamRouting: item.upstream_routing,
      price_tiers: item.price_storage === 'model_pricing' ? tiers : undefined,
      provider: item.provider,
      currency: item.currency,
      pricing_mode: item.pricing_mode,
      billing_strategy: item.billing_strategy,
      min_seconds: item.min_seconds,
      managed_by: item.managed_by,
    },
    reason: '',
  }
}

function buildImagePriceState(
  item: AdminImageModel,
  groupId: number,
  tiers: readonly string[],
): { target: MediaPriceTarget | null; reason: string } {
  if (!isValidGroupId(groupId)) {
    return { target: null, reason: '未绑定固定分组' }
  }
  if (!tiers.length) {
    return { target: null, reason: '无可编辑档位' }
  }
  return {
    target: {
      kind: 'image',
      id: item.id,
      groupId,
      storage: 'model_pricing',
      tiers,
    },
    reason: '',
  }
}

function getVideoStatus(item: VideoModel): { text: string; tone: RowStatusTone } {
  const policy = getPolicyEntry('video', item.id)
  const repl = (policy?.replacement_model || item.replacement_model || '').trim()
  if (policy?.plaza_status === 'hidden') {
    if (item.registry_status === 'delisted') {
      return { text: '已下架 · 广场已隐藏', tone: 'delisted' }
    }
    return { text: policy.disabled ? '暂停 · 广场已隐藏' : '广场已隐藏', tone: 'muted' }
  }
  if (policy?.plaza_status === 'delisted' || item.registry_status === 'delisted') {
    return { text: repl ? `已下架（替代：${repl}）` : '已下架', tone: 'delisted' }
  }
  if (policy?.disabled) return { text: '暂停', tone: 'paused' }
  if (!data.value?.video?.enabled) return { text: '运行配置未启用', tone: 'muted' }
  if (!item.group_id) {
    return {
      text: item.id === 'muse-video' ? '未绑组（Muse 可按用户授权选组）' : '未绑组',
      tone: 'muted',
    }
  }
  if (!item.dispatch_enabled) return { text: '运行配置未启用', tone: 'muted' }
  return { text: '配置允许未实测', tone: 'ready' }
}

function modelProviderKey(id: string, provider: string): string {
  return `${id}\0${provider}`
}

function formatImageMeta(item: AdminImageModel): string {
  const sizes = item.capabilities?.image_sizes ?? []
  return [item.provider, sizes.length ? sizes.join('/') : ''].filter(Boolean).join(' · ')
}

function getImageStatus(
  item: AdminImageModel,
  availableKeys: Set<string>,
  hasAccounts: boolean,
): { text: string; tone: RowStatusTone } {
  if (getPolicyEntry('image', item.id)?.disabled) return { text: '暂停', tone: 'paused' }
  if (!hasAccounts) return { text: '未配置可用账号', tone: 'muted' }
  if (availableKeys.has(modelProviderKey(item.id, item.provider))) {
    return { text: '配置允许未实测', tone: 'ready' }
  }
  const reason = imageCatalogue.value?.unavailable_reason
  return {
    text: reason ? `当前分组不可用（${reason}）` : '当前分组不可用',
    tone: 'muted',
  }
}

function statusBadgeClass(tone: RowStatusTone): string {
  if (tone === 'ready') {
    return 'bg-teal-50 text-teal-700 dark:bg-teal-900/20 dark:text-teal-300'
  }
  if (tone === 'paused') {
    return 'bg-amber-50 text-amber-800 dark:bg-amber-900/25 dark:text-amber-200'
  }
  if (tone === 'delisted') {
    return 'bg-rose-50 text-rose-700 dark:bg-rose-900/25 dark:text-rose-200'
  }
  return 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
}

const videoReplacementOptions = computed(() =>
  (data.value?.video?.models ?? [])
    .filter((item) => {
      const policy = getPolicyEntry('video', item.id)
      return item.registry_status !== 'delisted' && policy?.plaza_status !== 'delisted'
    })
    .map((item) => item.id),
)

const rows = computed<MediaModelDirectoryRow[]>(() => {
  if (!isImage.value) {
    return (data.value?.video?.models ?? []).map((item) => {
      const status = getVideoStatus(item)
      const priceState = buildVideoPriceState(item)
      return {
        key: item.id,
        kind: 'video',
        id: item.id,
        label: item.label || item.id,
        meta: item.id,
        status: status.text,
        statusTone: status.tone,
        priceTarget: priceState.target,
        priceDisabledReason: priceState.reason,
        officialPriceTiers: item.official_price_tiers ?? [],
      }
    })
  }

  const walletGroupId = walletGroup.value?.group_id ?? 0
  if (!isValidGroupId(walletGroupId)) return []

  const candidates = imageCatalogue.value?.candidates ?? []
  const availableKeys = new Set(
    (imageCatalogue.value?.models ?? []).map((item) => modelProviderKey(item.id, item.provider)),
  )
  const hasAccounts = (walletGroup.value?.account_ids?.length ?? 0) > 0

  return candidates.map((item) => {
    const status = getImageStatus(item, availableKeys, hasAccounts)
    const tiers = resolveImagePriceTiers(item)
    const priceState = buildImagePriceState(item, walletGroupId, tiers)
    return {
      key: `${item.id}::${item.provider}`,
      kind: 'image',
      id: item.id,
      label: item.id,
      meta: formatImageMeta(item),
      status: status.text,
      statusTone: status.tone,
      priceTarget: priceState.target,
      priceDisabledReason: priceState.reason,
      officialPriceTiers: tiers,
    }
  })
})

const activePriceRow = computed<MediaModelDirectoryRow | null>(() => {
  if (!activePriceRowKey.value) return null
  return rows.value.find((row) => row.key === activePriceRowKey.value) ?? null
})
const activePolicyRow = computed(() => rows.value.find(row => row.key === activePolicyRowKey.value))

const emptyMessage = computed(() => {
  if (!isImage.value) return '暂无视频模型'
  if ((walletGroup.value?.group_id ?? 0) <= 0) return '未绑定图片工作室分组'
  const reason = imageCatalogue.value?.unavailable_reason
  return reason ? `暂无图片模型（${reason}）` : '暂无图片模型'
})

function priceReasonId(rowKey: string): string {
  return `${idPrefix}-price-reason-${rowKey.replace(/[^a-zA-Z0-9_-]/g, '_')}`
}

function setTriggerRef(
  refs: Map<string, HTMLButtonElement>,
  key: string,
  el: Element | ComponentPublicInstance | null,
) {
  if (el instanceof HTMLButtonElement) {
    refs.set(key, el)
  } else {
    refs.delete(key)
  }
}

function canClosePriceEditor(): boolean {
  if (!activePriceRow.value?.priceTarget) return true
  return priceEditorRef.value?.canClose?.() ?? true
}

function canLeave(): boolean {
  return (
    (policyEditorRef.value?.canClose() ?? true) &&
    canClosePriceEditor() &&
    (publishDrawerRef.value?.canClose() ?? true)
  )
}

function hasDraft(): boolean {
  return Boolean(
    policyEditorRef.value?.hasDraft() ||
      priceEditorRef.value?.hasDraft() ||
      publishDrawerRef.value?.hasDraft()
  )
}

async function focusEditor(region: Readonly<{ value: HTMLElement | null }>) {
  await nextTick()
  region.value?.focus({ preventScroll: true })
}

async function closeActiveDrawer() {
  if (activePublishRowKey.value) {
    closePublishDrawer()
    return
  }
  if (activePolicyRowKey.value) {
    if (policyEditorRef.value?.canClose() === false) return
    await closePolicyEditor()
    return
  }
  if (activePriceRowKey.value) {
    if (!canClosePriceEditor()) return
    await closePriceEditor(true)
  }
}

async function togglePriceEditor(row: MediaModelDirectoryRow) {
  if (!row.priceTarget) return
  if (activePolicyRowKey.value) {
    if (policyEditorRef.value?.canClose() === false) return
    activePolicyRowKey.value = null
  }
  if (!canClosePriceEditor()) return
  if (activePriceRowKey.value === row.key) {
    await closePriceEditor(true)
    return
  }
  priceSavedNotice.value = ''
  activePublishRowKey.value = null
  activePriceRowKey.value = row.key
  await focusEditor(priceEditorRegionRef)
}

async function closePriceEditor(restoreFocus = true) {
  const rowKey = activePriceRowKey.value
  activePriceRowKey.value = null
  if (!restoreFocus || !rowKey) return
  await nextTick()
  priceTriggerRefs.get(rowKey)?.focus()
}

function onPriceSaved(group: AdminGroup) {
  const current = activePriceRow.value
  if (!current?.priceTarget) return
  priceSavedNotice.value = `已保存「${current.label}」的本站配置价（分组 #${group.id}），未修改启停或官方原价。`
  emit('price-saved', { target: current.priceTarget, group })
}

async function togglePolicyEditor(row: MediaModelDirectoryRow) {
  if (!policySnapshot.value?.revision || policyEditorRef.value?.canClose() === false) return
  if (activePriceRowKey.value) {
    if (!canClosePriceEditor()) return
    activePriceRowKey.value = null
  }
  if (activePolicyRowKey.value === row.key) {
    await closePolicyEditor()
    return
  }
  activePublishRowKey.value = null
  activePolicyRowKey.value = row.key
  await focusEditor(policyEditorRegionRef)
}

async function closePolicyEditor() {
  const rowKey = activePolicyRowKey.value
  activePolicyRowKey.value = null
  if (!rowKey) return
  await nextTick()
  policyTriggerRefs.get(rowKey)?.focus()
}

function onPolicySnapshot(snapshot: MediaStudioModelPolicySnapshot) {
  applyPolicySnapshot(snapshot)
  emit('policy-snapshot', snapshot)
}

function applyPolicySnapshot(snapshot: MediaStudioModelPolicySnapshot) {
  if (data.value && !loading.value) {
    data.value = { ...data.value, policy: snapshot }
  }
}

function readinessKey(kind: string, model: string): string {
  const normalizedKind = kind === 'audio' ? 'tts' : kind
  return `${normalizedKind}:${model}`
}

function readinessForRow(row: MediaModelDirectoryRow): MediaPublishReadinessItem | null {
  return readinessByKey.value[readinessKey(row.kind, row.id)] ?? null
}

const activePublishRow = computed<MediaModelDirectoryRow | null>(
  () => rows.value.find((row) => row.key === activePublishRowKey.value) ?? null
)
const activePublishReadiness = computed<MediaPublishReadinessItem | null>(() => {
  const row = activePublishRow.value
  return row ? readinessForRow(row) : null
})

function togglePublishDrawer(row: MediaModelDirectoryRow) {
  if (activePolicyRowKey.value && policyEditorRef.value?.canClose() === false) return
  if (activePriceRowKey.value && !canClosePriceEditor()) return
  if (activePublishRowKey.value && activePublishRowKey.value !== row.key && publishDrawerRef.value?.canClose() === false) return
  if (activePublishRowKey.value === row.key) {
    closePublishDrawer()
    return
  }
  activePolicyRowKey.value = null
  activePriceRowKey.value = null
  activePublishRowKey.value = row.key
}

function closePublishDrawer() {
  if (publishDrawerRef.value?.canClose() === false) return
  activePublishRowKey.value = null
}

function onPublishApplied(res: MediaPublishApplyResponse) {
  activePublishRowKey.value = null
  priceSavedNotice.value = res.noop
    ? `「${res.model}」已是最新目标状态，无需重复写入。`
    : `已完成「${res.model}」单事务发布同步（phase=${res.phase}，分组 #${res.group_id}）。`
  void fetchDirectory(true)
}

async function fetchReadinessSilently(seq: number, targetKind: MediaStudioModelKind) {
  try {
    const res = await getMediaPublishReadiness(targetKind)
    if (seq !== loadSeq || !res) return
    publishWriteEnabled.value = Boolean(res.write_enabled)
    const map: Record<string, MediaPublishReadinessItem> = {}
    for (const item of res.items ?? []) {
      map[readinessKey(item.kind, item.model)] = item
    }
    readinessByKey.value = map
  } catch {
    if (seq !== loadSeq) return
    readinessByKey.value = {}
    publishWriteEnabled.value = false
  }
}

async function fetchDirectory(force = false) {
  if (loading.value && !force) return
  const seq = ++loadSeq
  const targetKind = props.kind
  loading.value = true
  error.value = ''
  try {
    if (targetKind === 'image') {
      const wallet = await getImageStudioWalletGroup()
      if (seq !== loadSeq) return
      walletGroup.value = wallet
      if ((wallet?.group_id ?? 0) > 0) {
        const [policyRes, catalogueRes] = await Promise.all([
          getMediaStudioModelPolicy(),
          getImageModels(wallet.group_id),
        ])
        if (seq !== loadSeq) return
        data.value = policyRes
        imageCatalogue.value = catalogueRes
      } else {
        data.value = null
        imageCatalogue.value = null
      }
    } else {
      const policyRes = await getMediaStudioModelPolicy()
      if (seq !== loadSeq) return
      data.value = policyRes
      walletGroup.value = null
      imageCatalogue.value = null
    }
    void fetchReadinessSilently(seq, targetKind)
  } catch (err) {
    if (seq !== loadSeq) return
    error.value = extractApiErrorMessage(
      err,
      targetKind === 'image' ? '加载图片模型目录失败' : '加载视频模型目录失败',
    )
  } finally {
    if (seq === loadSeq) {
      loading.value = false
    }
  }
}

function load() {
  if (loading.value || !canLeave()) return false
  activePriceRowKey.value = null
  activePolicyRowKey.value = null
  activePublishRowKey.value = null
  priceSavedNotice.value = ''
  refreshPending.value = false
  void fetchDirectory()
  return true
}

watch(() => props.refreshToken, () => {
  if (hasOpenEditors.value) refreshPending.value = true
  else void fetchDirectory(true)
})

watch(hasOpenEditors, open => {
  if (!open && refreshPending.value) {
    refreshPending.value = false
    void fetchDirectory(true)
  }
})

watch([activePriceRow, loading], ([row, isLoading]) => {
  if (!isLoading && activePriceRowKey.value && !row?.priceTarget) {
    activePriceRowKey.value = null
  }
})

defineExpose({
  reload: load,
  applyPolicySnapshot,
  canLeave,
  hasDraft,
})

onMounted(load)
</script>
