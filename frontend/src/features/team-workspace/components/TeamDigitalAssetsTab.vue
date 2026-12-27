<template>
  <div class="space-y-5">
    <!-- Team Space Digital Asset Header -->
    <div class="rounded-2xl border border-gray-200/80 bg-white p-5 dark:border-white/[0.08] dark:bg-dark-800">
      <div class="flex flex-wrap items-start justify-between gap-4">
        <div>
          <div class="flex flex-wrap items-center gap-2">
            <span class="inline-flex items-center rounded-full bg-violet-500/12 px-2.5 py-0.5 text-[11px] font-semibold text-violet-700 dark:text-violet-300">
              团队空间
            </span>
            <h3 class="text-base font-semibold text-gray-900 dark:text-white">
              团队数字资产库
            </h3>
          </div>
          <p class="mt-1 text-xs leading-5 text-gray-500 dark:text-gray-400">
            严格区分<strong>团队自有资产</strong>（归团队空间所有、全员可用）与<strong>成员共享的个人资产</strong>（仍归个人空间、仅本团队活跃成员只读调用，不占团队配额，外人不可访问）。
          </p>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <RouterLink
            to="/assets"
            data-test="goto-personal-assets-link"
            class="btn btn-secondary btn-sm"
          >
            管理我的个人空间 / 共享给团队 →
          </RouterLink>
          <button
            v-if="assetTypeTab !== 'voice' && canManage && writesEnabled && team.status === 'active'"
            type="button"
            class="btn btn-primary btn-sm"
            data-test="open-create-team-asset-btn"
            :disabled="Boolean(storageQuota?.disabled)"
            @click="openCreateModal"
          >
            新建团队{{ assetTypeLabel(assetTypeTab) }}
          </button>
        </div>
      </div>

      <!-- Team Asset Space Disabled Banner -->
      <div
        v-if="storageQuota?.disabled"
        data-test="team-assets-disabled-banner"
        class="mt-4 rounded-xl border border-rose-200 bg-rose-50 px-4 py-2.5 text-xs text-rose-800 dark:border-rose-500/30 dark:bg-rose-500/10 dark:text-rose-200"
      >
        <strong>团队资产空间已受限或禁用：</strong>
        {{ storageQuota.disabled_reason || '管理员已限制当前团队的新增与上传权限，已有资产仍可查看与清理。' }}
      </div>

      <!-- Team Cloud Storage & Persistent Asset Count Quota Bar -->
      <div
        v-if="storageQuota"
        data-test="team-storage-quota-bar"
        class="mt-4 rounded-xl border border-violet-200/70 bg-violet-50/40 px-4 py-3 dark:border-violet-500/20 dark:bg-violet-500/[0.06]"
      >
        <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
          <div class="flex flex-wrap items-center gap-2">
            <span class="font-semibold text-gray-800 dark:text-gray-100">团队云空间上限</span>
            <span class="rounded-full bg-violet-500/12 px-2 py-0.5 text-[10.5px] font-medium text-violet-700 dark:text-violet-300">
              基础 {{ formatStorageMB(storageQuota.base_quota_mb) }} · 充值等级 Lv.{{ storageQuota.membership_level }} 保底 {{ formatStorageMB(storageQuota.membership_quota_mb) }}
            </span>
            <span
              v-if="storageQuota.max_persistent_assets !== undefined"
              class="rounded-full bg-emerald-500/12 px-2 py-0.5 font-mono text-[10.5px] font-medium text-emerald-700 dark:text-emerald-300"
            >
              长期资产 {{ storageQuota.persistent_count ?? 0 }} / {{ storageQuota.max_persistent_assets }} 个
            </span>
            <span class="text-[11px] text-gray-500 dark:text-gray-400">
              仅统计团队自有资产 · 随团队累计充值自动升档
            </span>
          </div>
          <div class="font-mono text-xs font-semibold tabular-nums text-gray-900 dark:text-white">
            {{ formatStorageBytes(storageQuota.used_bytes) }} / {{ formatStorageMB(storageQuota.effective_quota_mb) }}
            <span class="ml-1 font-normal text-gray-400">({{ storageUsedPercent }}%)</span>
          </div>
        </div>
        <div class="mt-2 h-1.5 w-full overflow-hidden rounded-full bg-violet-200/60 dark:bg-white/10">
          <div
            class="h-full rounded-full transition-all"
            :class="storageUsedPercent >= 85 ? 'bg-amber-500' : 'bg-violet-500'"
            :style="{ width: `${Math.min(100, storageUsedPercent)}%` }"
          />
        </div>
      </div>

      <!-- Asset Modality Switcher -->
      <div class="mt-4 flex flex-wrap items-center gap-2">
        <button
          v-for="tab in assetTabs"
          :key="tab.type"
          type="button"
          :data-test="`team-asset-modality-${tab.type}`"
          class="inline-flex items-center gap-2 rounded-xl border px-3.5 py-2 text-xs font-medium transition"
          :class="assetTypeTab === tab.type
            ? 'border-violet-500 bg-violet-50/80 text-violet-800 dark:border-violet-400 dark:bg-violet-500/15 dark:text-violet-200'
            : 'border-gray-200/80 bg-gray-50/60 text-gray-600 hover:border-gray-300 hover:text-gray-900 dark:border-white/[0.08] dark:bg-dark-900/50 dark:text-gray-400 dark:hover:text-white'"
          @click="selectModality(tab.type)"
        >
          <span>{{ tab.label }}</span>
          <span class="rounded-md bg-white/80 px-1.5 py-0.5 font-mono text-[10.5px] tabular-nums text-gray-700 dark:bg-white/10 dark:text-gray-200">
            自有 {{ typeCounts[tab.type] ?? 0 }}
          </span>
          <span
            v-if="(sharedTypeCounts[tab.type] ?? 0) > 0"
            class="rounded-md bg-sky-500/12 px-1.5 py-0.5 font-mono text-[10.5px] tabular-nums text-sky-700 dark:text-sky-300"
          >
            成员共享 {{ sharedTypeCounts[tab.type] ?? 0 }}
          </span>
        </button>
      </div>
    </div>

    <!-- Voice Modality: Full TeamVoicesTab + Member-Shared Personal Voices Section -->
    <template v-if="assetTypeTab === 'voice'">
      <TeamVoicesTab
        :team="team"
        :writes-enabled="writesEnabled"
        @reminders-changed="(n) => emit('reminders-changed', n)"
      />

      <!-- Member-Shared Personal Voices (Strictly Separated from Team-Owned Pool) -->
      <div
        data-test="team-shared-voices-section"
        class="overflow-hidden rounded-2xl border border-sky-200/80 bg-white dark:border-sky-500/25 dark:bg-dark-800"
      >
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-sky-100 bg-sky-50/40 px-5 py-3.5 dark:border-sky-500/20 dark:bg-sky-500/[0.06]">
          <div>
            <h4 class="text-sm font-semibold text-gray-900 dark:text-white">
              成员共享给本团队的个人声纹（{{ sharedFromMembers.length }}）
            </h4>
            <p class="mt-0.5 text-[11px] text-gray-500 dark:text-gray-400">
              归属于成员个人空间、不占团队声纹上限；团队活跃成员可直接只读调用，若共享人取消共享或离开团队将自动失效。
            </p>
          </div>
          <RouterLink to="/assets" class="text-xs font-medium text-sky-700 hover:underline dark:text-sky-300">
            去个人空间共享我的声纹 →
          </RouterLink>
        </div>

        <div v-if="loadingAssets && sharedFromMembers.length === 0" class="px-5 py-8 text-center text-xs text-gray-400">
          正在加载成员共享声纹…
        </div>
        <div v-else-if="sharedFromMembers.length === 0" class="px-5 py-8 text-center text-xs text-gray-400">
          暂无成员将个人声纹共享给本团队。如需在不占用团队配额的前提下共享个人声纹，请前往「个人数字资产」开启共享。
        </div>
        <div v-else class="overflow-x-auto">
          <table class="min-w-full divide-y divide-gray-100 text-xs dark:divide-dark-700">
            <thead class="bg-gray-50/70 text-left text-[11px] font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
              <tr>
                <th class="px-5 py-2.5">声纹名称 / ID</th>
                <th class="px-4 py-2.5">共享成员（归属方）</th>
                <th class="px-4 py-2.5">模型与平台</th>
                <th class="px-4 py-2.5">权限边界</th>
                <th class="px-5 py-2.5 text-right">操作</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
              <tr v-for="asset in sharedFromMembers" :key="asset.id" class="hover:bg-gray-50/60 dark:hover:bg-dark-700/30">
                <td class="px-5 py-3">
                  <div class="font-medium text-gray-900 dark:text-white">{{ asset.name || '未命名声纹' }}</div>
                  <div class="mt-0.5 flex items-center gap-1.5">
                    <code class="font-mono text-[11px] text-gray-500 dark:text-gray-400">{{ displayAssetID(asset) }}</code>
                    <button
                      type="button"
                      class="rounded px-1 py-0.5 text-[10px] font-medium text-gray-400 hover:bg-gray-100 hover:text-gray-700 dark:hover:bg-white/10"
                      @click="copyID(displayAssetID(asset))"
                    >
                      {{ copiedId === displayAssetID(asset) ? '已复制' : '复制' }}
                    </button>
                  </div>
                </td>
                <td class="px-4 py-3 text-gray-700 dark:text-gray-200">
                  {{ asset.owner_user_name || (asset.owner_user_id ? `#${asset.owner_user_id}` : '团队成员') }}
                </td>
                <td class="px-4 py-3 font-mono text-[11px] text-gray-600 dark:text-gray-300">
                  <div>{{ String(asset.spec?.target_model || '—') }}</div>
                  <div class="text-[10.5px] text-gray-400">{{ String(asset.spec?.provider || '—') }}</div>
                </td>
                <td class="px-4 py-3">
                  <span class="inline-flex rounded-full bg-sky-500/12 px-2 py-0.5 text-[10.5px] font-medium text-sky-700 dark:text-sky-300">
                    仅本团队只读调用
                  </span>
                </td>
                <td class="px-5 py-3 text-right">
                  <button
                    v-if="(canManage || asset.can_share) && writesEnabled"
                    type="button"
                    class="btn btn-secondary btn-xs"
                    :disabled="busyUnshareId === asset.id"
                    @click="unshareFromThisTeam(asset)"
                  >
                    {{ busyUnshareId === asset.id ? '处理中…' : '移出团队共享' }}
                  </button>
                  <span v-else class="text-gray-400">—</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </template>

    <!-- Non-Voice Modalities: Character Turnaround & Digital Human Plate -->
    <template v-else>
      <!-- Section 1: Team-Owned Assets -->
      <div class="overflow-hidden rounded-2xl border border-gray-200/80 bg-white dark:border-white/[0.08] dark:bg-dark-800">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-gray-100 px-5 py-3.5 dark:border-dark-700">
          <div>
            <h4 class="text-sm font-semibold text-gray-900 dark:text-white">
              团队自有{{ assetTypeLabel(assetTypeTab) }}（{{ teamOwned.length }}）
            </h4>
            <p class="mt-0.5 text-[11px] text-gray-400 dark:text-gray-500">
              归属于本团队空间，全员可调用，由团队管理员维护。
            </p>
          </div>
          <button
            v-if="canManage && writesEnabled && team.status === 'active'"
            type="button"
            class="btn btn-primary btn-xs"
            @click="openCreateModal"
          >
            新建团队{{ assetTypeLabel(assetTypeTab) }}
          </button>
        </div>

        <div v-if="loadingAssets && teamOwned.length === 0" class="px-5 py-10 text-center text-xs text-gray-400">
          正在加载团队资产…
        </div>
        <div v-else-if="teamOwned.length === 0" class="px-5 py-10 text-center text-xs text-gray-400">
          暂无团队自有{{ assetTypeLabel(assetTypeTab) }}。
          <span v-if="canManage">管理员可点击上方按钮建立团队资产档案（支持后续直接对接上传与生成管线）。</span>
        </div>
        <div v-else class="grid gap-4 p-5 sm:grid-cols-2 lg:grid-cols-3">
          <div
            v-for="asset in teamOwned"
            :key="asset.id"
            class="flex flex-col justify-between rounded-2xl border border-gray-200/80 bg-gray-50/40 p-4 dark:border-white/[0.06] dark:bg-dark-900/40"
          >
            <div>
              <div class="mb-3 cursor-pointer" @click="openFilesModal(asset, canManage && writesEnabled)">
                <DigitalAssetThumbnail :asset="asset" />
              </div>
              <div class="flex items-center justify-between gap-2">
                <span class="rounded-md bg-violet-500/12 px-2 py-0.5 text-[10.5px] font-semibold text-violet-700 dark:text-violet-300">
                  团队自有
                </span>
                <span class="rounded-full bg-gray-100 px-2 py-0.5 text-[10.5px] text-gray-600 dark:bg-white/[0.08] dark:text-gray-300">
                  {{ statusLabel(asset.status) }}
                </span>
              </div>
              <h5 class="mt-2.5 truncate text-sm font-semibold text-gray-900 dark:text-white">{{ asset.name }}</h5>
              <div class="mt-1 flex items-center gap-1.5">
                <code class="truncate font-mono text-[11px] text-gray-500">{{ asset.id }}</code>
                <button
                  type="button"
                  class="rounded px-1 py-0.5 text-[10px] text-gray-400 hover:bg-gray-100 hover:text-gray-700 dark:hover:bg-white/10"
                  @click="copyID(asset.id)"
                >
                  {{ copiedId === asset.id ? '已复制' : '复制' }}
                </button>
                <button
                  v-if="primaryAssetRefURI(asset)"
                  type="button"
                  class="rounded px-1 py-0.5 text-[10px] font-medium text-sky-700 hover:bg-sky-50 dark:text-sky-300 dark:hover:bg-sky-500/15"
                  @click="copyID(primaryAssetRefURI(asset))"
                >
                  {{ copiedId === primaryAssetRefURI(asset) ? '已复制 URI' : 'asset://' }}
                </button>
              </div>
              <p v-if="asset.description" class="mt-2 line-clamp-2 text-xs text-gray-500 dark:text-gray-400">{{ asset.description }}</p>
              <div v-if="asset.tags?.length" class="mt-2 flex flex-wrap gap-1">
                <span
                  v-for="tag in asset.tags"
                  :key="tag"
                  class="rounded bg-white px-1.5 py-0.5 text-[10px] text-gray-600 dark:bg-white/[0.06] dark:text-gray-300"
                >
                  #{{ tag }}
                </span>
              </div>
            </div>
            <div class="mt-3 flex items-center justify-between border-t border-gray-200/60 pt-2.5 dark:border-dark-700">
              <span class="font-mono text-[10.5px] text-gray-400">{{ formatDateTime(asset.created_at) }}</span>
              <div class="flex items-center gap-1.5">
                <button
                  type="button"
                  class="btn btn-secondary btn-xs"
                  @click="openFilesModal(asset, canManage && writesEnabled)"
                >
                  素材 ({{ asset.items?.length ?? 0 }})
                </button>
                <button
                  v-if="canManage && writesEnabled"
                  type="button"
                  class="btn btn-xs border border-red-200 bg-red-50 text-red-700 hover:bg-red-100 dark:border-red-900/60 dark:bg-red-950/30 dark:text-red-300"
                  :disabled="busyDeleteId === asset.id"
                  @click="deleteTeamOwnedAsset(asset)"
                >
                  {{ busyDeleteId === asset.id ? '删除中…' : '删除' }}
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- Section 2: Member-Shared Personal Assets -->
      <div class="overflow-hidden rounded-2xl border border-sky-200/80 bg-white dark:border-sky-500/25 dark:bg-dark-800">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-sky-100 bg-sky-50/40 px-5 py-3.5 dark:border-sky-500/20 dark:bg-sky-500/[0.06]">
          <div>
            <h4 class="text-sm font-semibold text-gray-900 dark:text-white">
              成员共享给本团队的个人{{ assetTypeLabel(assetTypeTab) }}（{{ sharedFromMembers.length }}）
            </h4>
            <p class="mt-0.5 text-[11px] text-gray-500 dark:text-gray-400">
              归属于成员个人空间，团队成员可只读调用，团队外用户无法访问。
            </p>
          </div>
          <RouterLink to="/assets" class="text-xs font-medium text-sky-700 hover:underline dark:text-sky-300">
            去个人空间共享我的资产 →
          </RouterLink>
        </div>

        <div v-if="sharedFromMembers.length === 0" class="px-5 py-8 text-center text-xs text-gray-400">
          暂无成员共享给本团队的个人{{ assetTypeLabel(assetTypeTab) }}。
        </div>
        <div v-else class="grid gap-4 p-5 sm:grid-cols-2 lg:grid-cols-3">
          <div
            v-for="asset in sharedFromMembers"
            :key="asset.id"
            class="flex flex-col justify-between rounded-2xl border border-sky-200/70 bg-sky-50/20 p-4 dark:border-sky-500/20 dark:bg-sky-500/[0.04]"
          >
            <div>
              <div class="mb-3 cursor-pointer" @click="openFilesModal(asset, false)">
                <DigitalAssetThumbnail :asset="asset" />
              </div>
              <div class="flex items-center justify-between gap-2">
                <span class="rounded-md bg-sky-500/12 px-2 py-0.5 text-[10.5px] font-semibold text-sky-700 dark:text-sky-300">
                  来自 {{ asset.owner_user_name || `#${asset.owner_user_id}` }} 共享
                </span>
                <span class="text-[10.5px] text-gray-400">只读调用</span>
              </div>
              <h5 class="mt-2.5 truncate text-sm font-semibold text-gray-900 dark:text-white">{{ asset.name }}</h5>
              <div class="mt-1 flex items-center gap-1.5">
                <code class="truncate font-mono text-[11px] text-gray-500">{{ asset.id }}</code>
                <button
                  type="button"
                  class="rounded px-1 py-0.5 text-[10px] text-gray-400 hover:bg-gray-100 hover:text-gray-700 dark:hover:bg-white/10"
                  @click="copyID(asset.id)"
                >
                  {{ copiedId === asset.id ? '已复制' : '复制' }}
                </button>
                <button
                  v-if="primaryAssetRefURI(asset)"
                  type="button"
                  class="rounded px-1 py-0.5 text-[10px] font-medium text-sky-700 hover:bg-sky-50 dark:text-sky-300 dark:hover:bg-sky-500/15"
                  @click="copyID(primaryAssetRefURI(asset))"
                >
                  {{ copiedId === primaryAssetRefURI(asset) ? '已复制 URI' : 'asset://' }}
                </button>
              </div>
              <p v-if="asset.description" class="mt-2 line-clamp-2 text-xs text-gray-500 dark:text-gray-400">{{ asset.description }}</p>
            </div>
            <div class="mt-3 flex items-center justify-between border-t border-sky-100 pt-2.5 dark:border-sky-500/20">
              <span class="font-mono text-[10.5px] text-gray-400">{{ formatDateTime(asset.created_at) }}</span>
              <div class="flex items-center gap-1.5">
                <button
                  type="button"
                  class="btn btn-secondary btn-xs"
                  @click="openFilesModal(asset, false)"
                >
                  查看素材 ({{ asset.items?.length ?? 0 }})
                </button>
                <button
                  v-if="(canManage || asset.can_share) && writesEnabled"
                  type="button"
                  class="btn btn-secondary btn-xs"
                  :disabled="busyUnshareId === asset.id"
                  @click="unshareFromThisTeam(asset)"
                >
                  {{ busyUnshareId === asset.id ? '处理中…' : '移出共享' }}
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </template>

    <!-- Create Team-Owned Asset Modal -->
    <BaseDialog
      :show="showCreateModal"
      :title="`新建团队自有${assetTypeLabel(createForm.asset_type)}`"
      width="normal"
      @close="showCreateModal = false"
    >
      <form id="team-digital-asset-create-form" class="space-y-4" @submit.prevent="submitCreateTeamAsset">
        <div class="rounded-lg bg-violet-50/70 p-3 text-xs text-violet-900 dark:bg-violet-500/10 dark:text-violet-200">
          该资产将创建在<strong>团队空间</strong>内，归属于「{{ team.name }}」，全员可直接调用，与成员个人空间严格隔离。
        </div>
        <div>
          <label class="input-label">资产名称</label>
          <input
            v-model.trim="createForm.name"
            type="text"
            maxlength="160"
            required
            class="input mt-1 w-full"
            :placeholder="createForm.asset_type === 'character_turnaround' ? '例如：品牌官方IP-三视图' : '例如：官方数字人主播底片-竖屏'"
          />
        </div>
        <div>
          <label class="input-label">设定与使用说明（选填）</label>
          <textarea v-model.trim="createForm.description" rows="3" maxlength="2000" class="input mt-1 w-full" />
        </div>
        <div>
          <label class="input-label">标签（逗号分隔，选填）</label>
          <input v-model.trim="createForm.tagsText" type="text" class="input mt-1 w-full" placeholder="例如：官方IP, 竖屏, 直播带货" />
        </div>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="showCreateModal = false">取消</button>
          <button type="submit" form="team-digital-asset-create-form" class="btn btn-primary" :disabled="submittingCreate">
            {{ submittingCreate ? '创建中…' : '创建到团队空间' }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <DigitalAssetFilesModal
      :asset="filesTarget"
      :slots="filesTarget ? slotsForType(filesTarget.asset_type) : []"
      :can-upload="filesCanUpload"
      :storage-quota="storageQuota"
      @close="filesTarget = null"
      @changed="loadTeamAssets"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import BaseDialog from '@/components/common/BaseDialog.vue'
import DigitalAssetFilesModal from '@/components/digital-assets/DigitalAssetFilesModal.vue'
import DigitalAssetThumbnail from '@/components/digital-assets/DigitalAssetThumbnail.vue'
import TeamVoicesTab from './TeamVoicesTab.vue'
import { buildAssetReferenceURI, digitalAssetAPI, formatStorageBytes, formatStorageMB } from '@/api/digitalAsset'
import { useAppStore } from '@/stores/app'
import type { Team } from '@/types/team'
import type {
  DigitalAsset,
  DigitalAssetSlotSpec,
  DigitalAssetStorageQuota,
  DigitalAssetType,
  DigitalAssetTypeDescriptor,
} from '@/types/digitalAsset'
import { extractTeamErrorMessage, formatDateTime } from '@/features/team-workspace/utils'

const props = defineProps<{
  team: Team
  writesEnabled: boolean
}>()

const emit = defineEmits<{
  (event: 'reminders-changed', pendingCount: number): void
}>()

const appStore = useAppStore()

const assetTabs: Array<{ type: DigitalAssetType; label: string }> = [
  { type: 'character_card', label: 'IP 角色卡' },
  { type: 'voice', label: '声纹资产' },
  { type: 'character_turnaround', label: '角色三视图' },
  { type: 'digital_human_plate', label: '数字人底片' },
  { type: 'audio_asset', label: '长期音频' },
  { type: 'reference_media', label: '参考图/视频' },
]

const assetTypeTab = ref<DigitalAssetType>('voice')
const loadingAssets = ref(false)
const canManage = ref(false)
const teamOwned = ref<DigitalAsset[]>([])
const sharedFromMembers = ref<DigitalAsset[]>([])
const storageQuota = ref<DigitalAssetStorageQuota | null>(null)
const typeRegistry = ref<DigitalAssetTypeDescriptor[]>([])
const filesTarget = ref<DigitalAsset | null>(null)
const filesCanUpload = ref(false)

const storageUsedPercent = computed(() => {
  const q = storageQuota.value
  if (!q || !q.quota_bytes || q.quota_bytes <= 0) return 0
  return Math.min(100, Math.round((q.used_bytes / q.quota_bytes) * 100))
})

function slotsForType(t: DigitalAssetType): DigitalAssetSlotSpec[] {
  const found = typeRegistry.value.find((d) => d.type === t)
  if (found?.slots?.length) return found.slots
  if (t === 'character_card') {
    return [
      { slot: 'portrait', label: '主定妆照', required: false, accept_mime: 'image/*', description: '角色选角封面与主面部锚点' },
      { slot: 'front', label: '正面设定图', required: false, accept_mime: 'image/*', description: '正面设定图' },
      { slot: 'side', label: '侧面设定图', required: false, accept_mime: 'image/*', description: '侧面设定图' },
      { slot: 'back', label: '背面设定图', required: false, accept_mime: 'image/*', description: '背面设定图' },
      { slot: 'sheet', label: '三视图合集板', required: false, accept_mime: 'image/*', description: '完整角色三视图设定板' },
      { slot: 'plate_video', label: '数字人底片视频', required: false, accept_mime: 'video/*', description: '数字人驱动底片视频' },
    ]
  }
  if (t === 'digital_human_plate') {
    return [
      { slot: 'plate_video', label: '底片视频', required: false, accept_mime: 'video/*', description: '数字人驱动底片视频' },
      { slot: 'portrait_image', label: '人像底片图', required: false, accept_mime: 'image/*', description: '人像底图' },
      { slot: 'cover_frame', label: '封面帧', required: false, accept_mime: 'image/*', description: '封面静帧' },
    ]
  }
  if (t === 'audio_asset') {
    return [
      { slot: 'audio_file', label: '音频文件', required: true, accept_mime: 'audio/*', description: 'MP3/WAV/M4A/OGG/FLAC 音频主文件' },
    ]
  }
  if (t === 'reference_media') {
    return [
      { slot: 'reference_image', label: '参考图', required: false, accept_mime: 'image/*', description: '品牌/商品/风格固定参考图' },
      { slot: 'reference_video', label: '参考视频', required: false, accept_mime: 'video/*', description: '运镜或动作参考视频' },
    ]
  }
  return [
    { slot: 'front', label: '正面视图', required: true, accept_mime: 'image/*', description: '正面设定图' },
    { slot: 'side', label: '侧面视图', required: false, accept_mime: 'image/*', description: '侧面设定图' },
    { slot: 'back', label: '背面视图', required: false, accept_mime: 'image/*', description: '背面设定图' },
    { slot: 'sheet', label: '三视图合集板', required: false, accept_mime: 'image/*', description: '完整三视图合集板' },
  ]
}

function openFilesModal(asset: DigitalAsset, allowUpload: boolean) {
  filesTarget.value = asset
  filesCanUpload.value = allowUpload && !storageQuota.value?.disabled
}
const typeCounts = ref<Record<DigitalAssetType, number>>({
  character_card: 0,
  voice: 0,
  character_turnaround: 0,
  digital_human_plate: 0,
  audio_asset: 0,
  reference_media: 0,
})
const sharedTypeCounts = ref<Record<DigitalAssetType, number>>({
  character_card: 0,
  voice: 0,
  character_turnaround: 0,
  digital_human_plate: 0,
  audio_asset: 0,
  reference_media: 0,
})
const copiedId = ref('')
const busyUnshareId = ref('')
const busyDeleteId = ref('')

const showCreateModal = ref(false)
const submittingCreate = ref(false)
const createForm = reactive({
  asset_type: 'character_turnaround' as Exclude<DigitalAssetType, 'voice'>,
  name: '',
  description: '',
  tagsText: '',
})

let loadGen = 0

async function loadTeamAssets() {
  const teamId = props.team?.id
  if (!teamId || typeof digitalAssetAPI.listTeamAssets !== 'function') return
  const gen = ++loadGen
  loadingAssets.value = true
  try {
    const view = await digitalAssetAPI.listTeamAssets(teamId, { type: assetTypeTab.value })
    if (gen !== loadGen) return
    canManage.value = view.can_manage
    teamOwned.value = view.team_owned
    sharedFromMembers.value = view.shared_from_members
    storageQuota.value = view.storage_quota ?? null
    if (view.types?.length) {
      typeRegistry.value = view.types
    }
    if (filesTarget.value) {
      filesTarget.value =
        teamOwned.value.find((a) => a.id === filesTarget.value?.id) ??
        sharedFromMembers.value.find((a) => a.id === filesTarget.value?.id) ??
        null
    }
    if (view.type_counts) {
      typeCounts.value = {
        character_card: view.type_counts.character_card ?? 0,
        voice: view.type_counts.voice ?? 0,
        character_turnaround: view.type_counts.character_turnaround ?? 0,
        digital_human_plate: view.type_counts.digital_human_plate ?? 0,
        audio_asset: view.type_counts.audio_asset ?? 0,
        reference_media: view.type_counts.reference_media ?? 0,
      }
    }
    if (view.shared_type_counts) {
      sharedTypeCounts.value = {
        character_card: view.shared_type_counts.character_card ?? 0,
        voice: view.shared_type_counts.voice ?? 0,
        character_turnaround: view.shared_type_counts.character_turnaround ?? 0,
        digital_human_plate: view.shared_type_counts.digital_human_plate ?? 0,
        audio_asset: view.shared_type_counts.audio_asset ?? 0,
        reference_media: view.shared_type_counts.reference_media ?? 0,
      }
    }
  } catch (err) {
    if (gen !== loadGen) return
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    if (gen === loadGen) loadingAssets.value = false
  }
}

function selectModality(type: DigitalAssetType) {
  assetTypeTab.value = type
  void loadTeamAssets()
}

function openCreateModal() {
  if (
    assetTypeTab.value === 'character_card' ||
    assetTypeTab.value === 'digital_human_plate' ||
    assetTypeTab.value === 'audio_asset' ||
    assetTypeTab.value === 'reference_media'
  ) {
    createForm.asset_type = assetTypeTab.value
  } else {
    createForm.asset_type = 'character_turnaround'
  }
  createForm.name = ''
  createForm.description = ''
  createForm.tagsText = ''
  showCreateModal.value = true
}

function primaryAssetRefURI(asset: DigitalAsset): string {
  if (asset.asset_type === 'voice') return ''
  const firstSlot = asset.items?.[0]?.slot
  if (!firstSlot) return ''
  return buildAssetReferenceURI(asset.id, firstSlot)
}

async function submitCreateTeamAsset() {
  const teamId = props.team?.id
  if (!teamId) return
  submittingCreate.value = true
  try {
    await digitalAssetAPI.createTeamAsset(teamId, {
      asset_type: createForm.asset_type,
      name: createForm.name,
      description: createForm.description,
      tags: createForm.tagsText
        .split(/[,，\s]+/)
        .map((s) => s.trim())
        .filter(Boolean),
    })
    appStore.showSuccess('已创建团队数字资产档案')
    showCreateModal.value = false
    await loadTeamAssets()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    submittingCreate.value = false
  }
}

async function unshareFromThisTeam(asset: DigitalAsset) {
  const teamId = props.team?.id
  if (!teamId) return
  busyUnshareId.value = asset.id
  try {
    await digitalAssetAPI.unshareFromTeam(asset.id, teamId)
    appStore.showSuccess('已从本团队共享列表中移出该个人资产')
    await loadTeamAssets()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    busyUnshareId.value = ''
  }
}

async function deleteTeamOwnedAsset(asset: DigitalAsset) {
  busyDeleteId.value = asset.id
  try {
    await digitalAssetAPI.deleteAsset(asset.id)
    appStore.showSuccess('已删除该团队数字资产')
    await loadTeamAssets()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    busyDeleteId.value = ''
  }
}

function displayAssetID(asset: DigitalAsset): string {
  if (asset.asset_type === 'voice' && asset.source_ref_id) {
    return asset.source_ref_id
  }
  return asset.id
}

async function copyID(id: string) {
  try {
    await navigator.clipboard?.writeText(id)
    copiedId.value = id
    setTimeout(() => {
      if (copiedId.value === id) copiedId.value = ''
    }, 1500)
  } catch {
    // ignore clipboard errors
  }
}

function assetTypeLabel(t: DigitalAssetType): string {
  switch (t) {
    case 'character_card':
      return 'IP 角色卡'
    case 'voice':
      return '声纹资产'
    case 'character_turnaround':
      return '角色三视图'
    case 'digital_human_plate':
      return '数字人底片'
    case 'audio_asset':
      return '长期音频'
    case 'reference_media':
      return '参考图/视频'
  }
}

function statusLabel(status: string): string {
  switch (status) {
    case 'ready':
      return '可用'
    case 'draft':
      return '待上传素材'
    case 'processing':
      return '处理中'
    default:
      return status
  }
}

watch(
  () => props.team?.id,
  () => {
    teamOwned.value = []
    sharedFromMembers.value = []
    void loadTeamAssets()
  }
)

onMounted(() => {
  void loadTeamAssets()
})
</script>
