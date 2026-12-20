<template>
  <BaseDialog
    :show="!!asset"
    :title="asset ? `${asset.name} · 对象存储素材文件` : '对象存储素材文件'"
    width="wide"
    @close="handleClose"
  >
    <div v-if="asset" class="space-y-4">
      <div class="rounded-xl bg-gray-50 p-3.5 text-xs text-gray-600 dark:bg-dark-900/60 dark:text-gray-300">
        <p>
          文件保存在私有对象存储（严格按归属空间前缀隔离），后续生图/视频/数字人任务可直接凭资产 ID
          <code class="rounded bg-white px-1.5 py-0.5 font-mono text-[11px] dark:bg-white/10">{{ asset.id }}</code>
          自动调用参考图或参考底片，无需重复上传。
        </p>
      </div>

      <!-- Upload Form (Only for asset owner / team manager) -->
      <div
        v-if="canUpload"
        class="rounded-xl border border-gray-200/80 bg-white p-4 dark:border-dark-700 dark:bg-dark-800/80"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="text-xs font-semibold text-gray-900 dark:text-white">上传新槽位素材</span>
          <span v-if="storageQuota" class="font-mono text-[11px] text-gray-500 dark:text-gray-400">
            剩余可用 {{ formatStorageBytes(storageQuota.remaining_bytes) }} / {{ formatStorageMB(storageQuota.effective_quota_mb) }}
          </span>
        </div>

        <div
          v-if="storageQuota && storageQuota.disabled"
          class="mt-2 rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-xs text-rose-800 dark:border-rose-500/30 dark:bg-rose-500/10 dark:text-rose-200"
        >
          当前资产空间已被管理员限制或禁用{{ storageQuota.disabled_reason ? `：${storageQuota.disabled_reason}` : '，暂不可上传新素材。' }}
        </div>

        <div v-else-if="storageQuota && !storageQuota.storage_enabled" class="mt-2 rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:bg-amber-500/10 dark:text-amber-200">
          当前空间暂未开启私有对象存储或配额为 0，暂不可上传文件。
        </div>

        <form v-else class="mt-3 grid gap-3 sm:grid-cols-12" @submit.prevent="submitUpload">
          <div class="sm:col-span-4">
            <label class="input-label">目标槽位</label>
            <select v-model="selectedSlot" data-test="upload-slot-select" class="input mt-1 w-full text-xs">
              <option v-for="s in slots" :key="s.slot" :value="s.slot">
                {{ s.label }}（{{ s.slot }}）
              </option>
            </select>
          </div>
          <div class="sm:col-span-5">
            <label class="input-label">选择文件（{{ activeSlotSpec?.accept_mime || '*/*' }}）</label>
            <input
              ref="fileInputRef"
              type="file"
              data-test="upload-asset-file-input"
              :accept="activeSlotSpec?.accept_mime || 'image/*,video/*,audio/*'"
              class="input mt-1 w-full text-xs"
              @change="handleFileChange"
            />
          </div>
          <div class="flex items-end sm:col-span-3">
            <button
              type="submit"
              data-test="submit-upload-asset-file-btn"
              class="btn btn-primary btn-sm w-full"
              :disabled="uploading || !selectedFile || !selectedSlot"
            >
              {{ uploading ? '上传中…' : '上传至云空间' }}
            </button>
          </div>
        </form>
      </div>

      <!-- Stored Files Table -->
      <div class="overflow-hidden rounded-xl border border-gray-200/80 dark:border-dark-700">
        <div class="border-b border-gray-100 bg-gray-50/70 px-4 py-2.5 text-xs font-semibold text-gray-800 dark:border-dark-700 dark:bg-dark-900/40 dark:text-gray-200">
          已存槽位文件（{{ asset.items?.length ?? 0 }}）
        </div>
        <div v-if="!asset.items || asset.items.length === 0" class="px-4 py-8 text-center text-xs text-gray-400">
          暂无已上传素材文件。上传后该资产即可直接作为参考图或参考视频被工作台免上传调用。
        </div>
        <ul v-else class="divide-y divide-gray-100 dark:divide-dark-700">
          <li
            v-for="item in asset.items"
            :key="item.id"
            class="flex flex-wrap items-center justify-between gap-3 px-4 py-3 text-xs"
          >
            <div class="min-w-0">
              <div class="flex flex-wrap items-center gap-2">
                <span class="rounded bg-primary-50 px-2 py-0.5 font-mono text-[10.5px] font-semibold text-primary-700 dark:bg-primary-500/15 dark:text-primary-300">
                  {{ slotLabel(item.slot) }}
                </span>
                <span class="truncate font-medium text-gray-900 dark:text-white">{{ item.title || item.slot }}</span>
              </div>
              <div class="mt-1 font-mono text-[11px] text-gray-400">
                {{ item.mime_type || 'unknown' }} · {{ formatStorageBytes(item.byte_size) }}
                <span v-if="item.sha256"> · sha256:{{ item.sha256.slice(0, 10) }}</span>
              </div>
              <div class="mt-1 flex flex-wrap items-center gap-1.5 text-[10.5px]">
                <span class="text-gray-400">API / CLI 引用：</span>
                <code class="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-gray-700 dark:bg-white/[0.08] dark:text-gray-200">
                  {{ buildAssetReferenceURI(asset.id, item.slot) }}
                </code>
                <button
                  type="button"
                  class="rounded px-1.5 py-0.5 text-[10px] font-medium text-sky-700 hover:bg-sky-50 dark:text-sky-300 dark:hover:bg-sky-500/15"
                  @click="copyRefURI(buildAssetReferenceURI(asset.id, item.slot))"
                >
                  {{ copiedRef === buildAssetReferenceURI(asset.id, item.slot) ? '已复制' : '复制 URI' }}
                </button>
              </div>
            </div>
            <div class="flex items-center gap-1.5">
              <button
                type="button"
                class="btn btn-secondary btn-xs"
                :disabled="previewLoadingId === item.id"
                @click="openPreview(item)"
              >
                {{ previewLoadingId === item.id ? '读取中…' : '安全预览' }}
              </button>
              <button
                v-if="canUpload"
                type="button"
                class="btn btn-xs border border-red-200 bg-red-50 text-red-700 hover:bg-red-100 dark:border-red-900/60 dark:bg-red-950/30 dark:text-red-300"
                :disabled="deletingItemId === item.id"
                @click="deleteItem(item)"
              >
                {{ deletingItemId === item.id ? '删除中…' : '删除释放空间' }}
              </button>
            </div>
          </li>
        </ul>
      </div>

      <!-- Inline Authenticated Media Preview -->
      <div
        v-if="previewBlobUrl && previewItem"
        class="rounded-xl border border-gray-200/80 bg-gray-950/95 p-3 text-center dark:border-dark-700"
      >
        <div class="mb-2 flex items-center justify-between text-[11px] text-gray-300">
          <span>鉴权直读预览：{{ slotLabel(previewItem.slot) }}（{{ previewItem.mime_type }}）</span>
          <button type="button" class="text-gray-400 hover:text-white" @click="clearPreview">关闭预览</button>
        </div>
        <img
          v-if="previewItem.mime_type?.startsWith('image/')"
          :src="previewBlobUrl"
          :alt="previewItem.title || previewItem.slot"
          class="mx-auto max-h-72 rounded-lg object-contain"
        />
        <video
          v-else-if="previewItem.mime_type?.startsWith('video/')"
          :src="previewBlobUrl"
          controls
          class="mx-auto max-h-72 rounded-lg"
        />
        <audio
          v-else-if="previewItem.mime_type?.startsWith('audio/')"
          :src="previewBlobUrl"
          controls
          class="mx-auto w-full max-w-md"
        />
      </div>
    </div>

    <template #footer>
      <button type="button" class="btn btn-secondary" @click="handleClose">关闭</button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { buildAssetReferenceURI, digitalAssetAPI, formatStorageBytes, formatStorageMB } from '@/api/digitalAsset'
import { useAppStore } from '@/stores/app'
import type {
  DigitalAsset,
  DigitalAssetItem,
  DigitalAssetSlotSpec,
  DigitalAssetStorageQuota,
} from '@/types/digitalAsset'
import { extractTeamErrorMessage } from '@/features/team-workspace/utils'

const props = defineProps<{
  asset: DigitalAsset | null
  slots: DigitalAssetSlotSpec[]
  canUpload: boolean
  storageQuota?: DigitalAssetStorageQuota | null
}>()

const emit = defineEmits<{
  (event: 'close'): void
  (event: 'changed'): void
}>()

const appStore = useAppStore()

const selectedSlot = ref('')
const selectedFile = ref<File | null>(null)
const fileInputRef = ref<HTMLInputElement | null>(null)
const uploading = ref(false)
const deletingItemId = ref(0)

const previewLoadingId = ref(0)
const previewItem = ref<DigitalAssetItem | null>(null)
const previewBlobUrl = ref('')
const copiedRef = ref('')

async function copyRefURI(uri: string) {
  try {
    await navigator.clipboard?.writeText(uri)
    copiedRef.value = uri
    setTimeout(() => {
      if (copiedRef.value === uri) copiedRef.value = ''
    }, 1500)
  } catch {
    // ignore clipboard errors
  }
}

const activeSlotSpec = computed(() => props.slots.find((s) => s.slot === selectedSlot.value) ?? props.slots[0] ?? null)

function slotLabel(slot: string): string {
  return props.slots.find((s) => s.slot === slot)?.label || slot
}

function clearPreview() {
  if (previewBlobUrl.value) {
    URL.revokeObjectURL(previewBlobUrl.value)
    previewBlobUrl.value = ''
  }
  previewItem.value = null
}

function handleClose() {
  clearPreview()
  selectedFile.value = null
  if (fileInputRef.value) fileInputRef.value.value = ''
  emit('close')
}

function handleFileChange(e: Event) {
  const input = e.target as HTMLInputElement | null
  selectedFile.value = input?.files?.[0] ?? null
}

async function submitUpload() {
  if (!props.asset || !selectedFile.value || !selectedSlot.value) return
  uploading.value = true
  try {
    await digitalAssetAPI.uploadItem(props.asset.id, selectedFile.value, selectedSlot.value)
    appStore.showSuccess('素材已上传至私有对象存储')
    selectedFile.value = null
    if (fileInputRef.value) fileInputRef.value.value = ''
    emit('changed')
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    uploading.value = false
  }
}

async function deleteItem(item: DigitalAssetItem) {
  if (!props.asset) return
  deletingItemId.value = item.id
  try {
    await digitalAssetAPI.deleteItem(props.asset.id, item.id)
    if (previewItem.value?.id === item.id) {
      clearPreview()
    }
    appStore.showSuccess('已删除该文件并释放云空间配额')
    emit('changed')
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    deletingItemId.value = 0
  }
}

async function openPreview(item: DigitalAssetItem) {
  if (!props.asset) return
  clearPreview()
  previewLoadingId.value = item.id
  try {
    previewBlobUrl.value = await digitalAssetAPI.fetchItemBlobUrl(props.asset.id, item.id)
    previewItem.value = item
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    previewLoadingId.value = 0
  }
}

watch(
  () => [props.asset?.id, props.slots],
  () => {
    clearPreview()
    selectedFile.value = null
    selectedSlot.value = props.slots[0]?.slot ?? ''
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  clearPreview()
})
</script>
