<template>
  <BaseDialog
    :show="!!source"
    title="存为长期数字资产（免重复上传）"
    width="normal"
    @close="handleClose"
  >
    <div v-if="savedURI" data-test="save-persistent-success" class="space-y-4">
      <div class="rounded-xl border border-emerald-200 bg-emerald-50/70 p-4 text-xs text-emerald-900 dark:border-emerald-500/30 dark:bg-emerald-500/10 dark:text-emerald-200">
        <div class="font-semibold">已成功转存为长期数字资产！</div>
        <p class="mt-1 leading-5">
          该资产已永久保存至私有对象存储，不会随临时云盘到期清理；后续生图、视频工作台、API Key 或 CLI 可直接凭以下引用 URI 免上传调用：
        </p>
        <div class="mt-2.5 flex items-center gap-2">
          <code class="flex-1 truncate rounded-lg bg-white px-2.5 py-1.5 font-mono text-[11px] text-gray-800 dark:bg-dark-900 dark:text-gray-100">
            {{ savedURI }}
          </code>
          <button type="button" class="btn btn-secondary btn-xs shrink-0" @click="copySavedURI">
            {{ copied ? '已复制' : '复制 URI' }}
          </button>
        </div>
      </div>
    </div>

    <form v-else-if="source" id="quick-save-persistent-form" class="space-y-4" @submit.prevent="submitSave">
      <div class="rounded-xl bg-sky-50/70 p-3 text-xs text-sky-900 dark:bg-sky-500/10 dark:text-sky-200">
        将从私有云存储直接复制当前作品至长期数字资产空间（不重新上传）。
        <span v-if="quota" class="ml-1 font-mono font-semibold">
          当前个人长期件数：{{ quota.persistent_count ?? 0 }} / {{ quota.max_persistent_assets ?? 0 }}
        </span>
      </div>

      <div
        v-if="quota?.disabled"
        class="rounded-xl border border-rose-200 bg-rose-50 px-3 py-2 text-xs text-rose-800 dark:border-rose-500/30 dark:bg-rose-500/10 dark:text-rose-200"
      >
        当前空间已被管理员限制写入{{ quota.disabled_reason ? `：${quota.disabled_reason}` : '' }}
      </div>

      <div v-if="existingAssets.length > 0">
        <label class="input-label">保存方式</label>
        <select v-model="form.target_asset_id" data-test="quick-save-existing-select" class="input mt-1 w-full">
          <option value="">新建一条长期资产（占用 1 个长期件数）</option>
          <option v-for="asset in existingAssets" :key="asset.id" :value="asset.id">
            追加槽位到已有资产：{{ asset.name }}（不占新件数）
          </option>
        </select>
      </div>

      <template v-if="!form.target_asset_id">
        <div>
          <label class="input-label">保存至空间</label>
          <select v-model="form.target_space" class="input mt-1 w-full">
            <option value="personal">个人空间（默认仅本人可用，可在 /assets 共享给团队）</option>
            <option v-for="team in shareableTeams" :key="team.team_id" :value="`team:${team.team_id}`">
              团队空间：{{ team.team_name }}（需团队管理权限）
            </option>
          </select>
        </div>

        <div>
          <label class="input-label">资产类型</label>
          <select v-model="form.target_asset_type" data-test="quick-save-type-select" class="input mt-1 w-full">
            <option v-if="source.source_kind !== 'canvas_audio'" value="character_card">IP 角色卡（定妆照 / 三视图 / 数字人底片）</option>
            <option v-if="source.source_kind === 'batch_image'" value="character_turnaround">角色三视图（正面/侧面/背面）</option>
            <option value="digital_human_plate">数字人底片（视频底片 / 人像底图）</option>
            <option value="reference_media">长期参考图/视频</option>
            <option v-if="source.source_kind === 'canvas_audio'" value="audio_asset">长期音频资产（TTS / BGM）</option>
          </select>
        </div>
      </template>

      <div v-if="slotOptions.length > 0">
        <label class="input-label">目标槽位（选填，默认自动匹配）</label>
        <select v-model="form.slot" class="input mt-1 w-full">
          <option value="">自动匹配推荐槽位</option>
          <option v-for="s in slotOptions" :key="s.slot" :value="s.slot">
            {{ s.label }}（{{ s.slot }}）
          </option>
        </select>
      </div>

      <div>
        <label class="input-label">{{ form.target_asset_id ? '槽位备注名称' : '资产名称' }}</label>
        <input
          v-model.trim="form.name"
          data-test="quick-save-name-input"
          type="text"
          maxlength="160"
          required
          class="input mt-1 w-full"
          placeholder="例如：主角小夏-正面三视图 或 主播万能底片"
        />
      </div>
    </form>

    <template #footer>
      <div class="flex justify-end gap-2">
        <template v-if="savedURI">
          <RouterLink to="/assets" class="btn btn-secondary btn-sm" @click="handleClose">
            前往个人云资产空间 →
          </RouterLink>
          <button type="button" class="btn btn-primary btn-sm" @click="handleClose">完成</button>
        </template>
        <template v-else>
          <button type="button" class="btn btn-secondary" @click="handleClose">取消</button>
          <button
            type="submit"
            form="quick-save-persistent-form"
            class="btn btn-primary"
            data-test="quick-save-submit-btn"
            :disabled="submitting || Boolean(quota?.disabled)"
          >
            {{ submitting ? '转存中…' : '确认存为长期资产' }}
          </button>
        </template>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { buildAssetReferenceURI, digitalAssetAPI } from '@/api/digitalAsset'
import { useAppStore } from '@/stores/app'
import { extractTeamErrorMessage } from '@/features/team-workspace/utils'
import type {
  DigitalAsset,
  DigitalAssetSlotSpec,
  DigitalAssetStorageQuota,
  DigitalAssetType,
  ShareableTeamOption,
} from '@/types/digitalAsset'

export interface QuickSavePersistentSource {
  source_kind: 'batch_image' | 'video_studio' | 'canvas_audio'
  source_id: string
  item_id?: string
  image_index?: number
  title?: string
}

const props = defineProps<{
  source: QuickSavePersistentSource | null
}>()

const emit = defineEmits<{
  (event: 'close'): void
  (event: 'saved', asset: DigitalAsset): void
}>()

const appStore = useAppStore()
const submitting = ref(false)
const savedURI = ref('')
const copied = ref(false)
const existingAssets = ref<DigitalAsset[]>([])
const shareableTeams = ref<ShareableTeamOption[]>([])
const quota = ref<DigitalAssetStorageQuota | null>(null)

const form = reactive({
  target_asset_id: '',
  target_space: 'personal',
  target_asset_type: 'character_turnaround' as Exclude<DigitalAssetType, 'voice'>,
  slot: '',
  name: '',
})

const fallbackSlots: Record<Exclude<DigitalAssetType, 'voice'>, DigitalAssetSlotSpec[]> = {
  character_card: [
    { slot: 'portrait', label: '主定妆照', required: false, accept_mime: 'image/*', description: '' },
    { slot: 'front', label: '正面设定图', required: false, accept_mime: 'image/*', description: '' },
    { slot: 'side', label: '侧面设定图', required: false, accept_mime: 'image/*', description: '' },
    { slot: 'back', label: '背面设定图', required: false, accept_mime: 'image/*', description: '' },
    { slot: 'sheet', label: '三视图合集板', required: false, accept_mime: 'image/*', description: '' },
    { slot: 'plate_video', label: '数字人底片视频', required: false, accept_mime: 'video/*', description: '' },
  ],
  character_turnaround: [
    { slot: 'front', label: '正面视图', required: true, accept_mime: 'image/*', description: '' },
    { slot: 'side', label: '侧面视图', required: false, accept_mime: 'image/*', description: '' },
    { slot: 'back', label: '背面视图', required: false, accept_mime: 'image/*', description: '' },
    { slot: 'sheet', label: '三视图合集板', required: false, accept_mime: 'image/*', description: '' },
  ],
  digital_human_plate: [
    { slot: 'plate_video', label: '底片视频', required: false, accept_mime: 'video/*', description: '' },
    { slot: 'portrait_image', label: '人像底片图', required: false, accept_mime: 'image/*', description: '' },
    { slot: 'cover_frame', label: '封面帧', required: false, accept_mime: 'image/*', description: '' },
  ],
  audio_asset: [
    { slot: 'audio_file', label: '音频文件', required: true, accept_mime: 'audio/*', description: '' },
  ],
  reference_media: [
    { slot: 'reference_image', label: '参考图', required: false, accept_mime: 'image/*', description: '' },
    { slot: 'reference_video', label: '参考视频', required: false, accept_mime: 'video/*', description: '' },
  ],
}

const slotOptions = computed(() => {
  if (form.target_asset_id) {
    const existing = existingAssets.value.find((a) => a.id === form.target_asset_id)
    if (existing && existing.asset_type !== 'voice') {
      return fallbackSlots[existing.asset_type] || []
    }
  }
  return fallbackSlots[form.target_asset_type] || []
})

watch(
  () => props.source,
  async (src) => {
    savedURI.value = ''
    copied.value = false
    if (!src) return
    form.target_asset_id = ''
    form.target_space = 'personal'
    form.slot = ''
    form.name = (src.title || src.source_id).slice(0, 120)
    if (src.source_kind === 'video_studio') {
      form.target_asset_type = 'digital_human_plate'
    } else if (src.source_kind === 'canvas_audio') {
      form.target_asset_type = 'audio_asset'
    } else {
      form.target_asset_type = 'character_turnaround'
    }
    try {
      const view = await digitalAssetAPI.listPersonal({ limit: 50 })
      existingAssets.value = (view.items || []).filter((a) => a.asset_type !== 'voice' && a.can_manage)
      shareableTeams.value = view.shareable_teams || []
      quota.value = view.storage_quota ?? null
    } catch {
      existingAssets.value = []
      shareableTeams.value = []
      quota.value = null
    }
  }
)

function handleClose() {
  savedURI.value = ''
  emit('close')
}

async function copySavedURI() {
  if (!savedURI.value) return
  try {
    await navigator.clipboard?.writeText(savedURI.value)
    copied.value = true
    setTimeout(() => {
      copied.value = false
    }, 1500)
  } catch {
    // ignore
  }
}

async function submitSave() {
  const src = props.source
  if (!src) return
  submitting.value = true
  try {
    let targetSpace: 'personal' | 'team' = 'personal'
    let teamId: number | undefined
    if (form.target_space.startsWith('team:')) {
      targetSpace = 'team'
      teamId = Number(form.target_space.slice('team:'.length))
    }
    const asset = await digitalAssetAPI.promoteEphemeral({
      source_kind: src.source_kind,
      source_id: src.source_id,
      item_id: src.item_id,
      image_index: src.image_index,
      target_asset_id: form.target_asset_id || undefined,
      target_asset_type: form.target_asset_id ? undefined : form.target_asset_type,
      slot: form.slot || undefined,
      name: form.name,
      target_space: targetSpace,
      team_id: teamId,
    })
    const latestSlot = asset.items?.[asset.items.length - 1]?.slot || form.slot || ''
    savedURI.value = buildAssetReferenceURI(asset.id, latestSlot)
    appStore.showSuccess('已保存为长期数字资产')
    emit('saved', asset)
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    submitting.value = false
  }
}
</script>
