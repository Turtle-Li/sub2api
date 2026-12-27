<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="cc-drawer-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="IP 角色卡工作室"
      @click.self="emit('close')"
    >
      <div class="cc-drawer" data-test="character-card-drawer">
        <!-- Drawer Topbar -->
        <header class="cc-drawer-head">
          <div class="min-w-0 flex items-center gap-3">
            <span class="cc-brand-mark" style="width: 34px; height: 34px; border-radius: 10px" aria-hidden="true">
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1">
                <circle cx="12" cy="8" r="4" />
                <path d="M5 20a7 7 0 0 1 14 0" stroke-linecap="round" />
              </svg>
            </span>
            <div class="min-w-0">
              <div class="flex flex-wrap items-center gap-2">
                <h2 class="truncate text-[15px] font-bold tracking-tight text-[var(--cc-ink)]">
                  {{ isCreate ? '新建 / 组装 IP 角色卡' : bundle?.asset.name || '角色卡详情' }}
                </h2>
                <span v-if="!isCreate && bundle" class="cc-pill-badge font-mono">
                  {{ bundle.mention_token || `@${bundle.handle}` }}
                </span>
                <span v-if="!isCreate && bundle" class="cc-pill-badge is-neutral">
                  完整度 {{ bundle.completeness?.score ?? 0 }}%
                </span>
                <span v-if="!isCreate && bundle && !canManage" class="cc-pill-badge is-amber">
                  只读共享
                </span>
              </div>
              <p class="mt-0.5 truncate text-[11.5px] text-[var(--cc-muted)]">
                {{ isCreate ? '统一绑定角色定妆照、三视图、数字人底片与专属声纹，全站工作台可 @角色 一键召唤' : `资产 ID：${bundle?.asset.id} · 支持 asset:// 免上传直调` }}
              </p>
            </div>
          </div>

          <div class="flex items-center gap-2">
            <button
              v-if="!isCreate && bundle"
              type="button"
              class="cc-ghost-btn"
              style="height: 30px; font-size: 11.5px"
              @click="copyPrimaryURI"
            >
              {{ copiedURI ? '已复制 asset://' : '复制 asset://' }}
            </button>
            <button
              type="button"
              class="cc-ghost-btn"
              style="height: 30px; padding: 0 10px"
              aria-label="关闭角色档案"
              @click="emit('close')"
            >
              ✕
            </button>
          </div>
        </header>

        <!-- Drawer 2-Column Body -->
        <div class="cc-drawer-body">
          <!-- Left Column: Visual Media Slots & Turnaround Stage -->
          <aside class="cc-drawer-visual">
            <!-- Create Mode: Optional First Portrait Dropzone -->
            <div v-if="isCreate" class="cc-section-card">
              <div class="cc-section-title">
                <span>主定妆照（选填，创建时自动上传）</span>
                <span class="text-[11px] font-normal text-[var(--cc-muted)]">PNG / JPG / WebP</span>
              </div>
              <label
                class="relative flex cursor-pointer flex-col items-center justify-center overflow-hidden rounded-2xl border border-dashed border-[var(--cc-border-strong)] bg-[var(--cc-surface-solid)] transition hover:border-[var(--cc-accent)]"
                style="aspect-ratio: 4 / 3.4"
              >
                <img
                  v-if="pendingPortraitPreview"
                  :src="pendingPortraitPreview"
                  alt="主定妆照预览"
                  class="h-full w-full object-cover object-top"
                />
                <div v-else class="flex flex-col items-center gap-2 px-4 text-center">
                  <span class="cc-create-plus" style="width: 42px; height: 42px; border-radius: 13px">
                    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                      <path d="M12 5v14M5 12h14" stroke-linecap="round" />
                    </svg>
                  </span>
                  <span class="text-xs font-semibold text-[var(--cc-ink)]">点击选择主定妆照</span>
                  <span class="text-[11px] text-[var(--cc-muted)]">也可稍后在档案中补充三视图与底片，或直接复用右侧已有数字资产</span>
                </div>
                <input
                  type="file"
                  accept="image/png,image/jpeg,image/webp"
                  class="hidden"
                  @change="onPickPendingPortrait"
                />
              </label>
              <button
                v-if="pendingPortraitFile"
                type="button"
                class="cc-slot-action is-danger self-end"
                @click="clearPendingPortrait"
              >
                移除已选图片
              </button>
            </div>

            <!-- Edit Mode: Full 6-Slot Visual Board -->
            <template v-else-if="bundle">
              <div class="cc-section-card">
                <div class="cc-section-title">
                  <span>多角度视觉定妆台</span>
                  <span class="text-[11px] font-normal text-[var(--cc-muted)]">
                    {{ bundle.reference_images.length }} 张可用参考图
                  </span>
                </div>

                <div class="cc-slot-grid">
                  <div
                    v-for="(spec, idx) in CHARACTER_SLOT_SPECS"
                    :key="spec.slot"
                    class="cc-slot-tile"
                    :class="{ 'is-primary': idx === 0 }"
                  >
                    <div class="cc-slot-preview">
                      <template v-if="slotPreviewUrl(spec.slot)">
                        <video
                          v-if="spec.kind === 'video'"
                          :src="slotPreviewUrl(spec.slot)"
                          controls
                          muted
                          playsinline
                        />
                        <img
                          v-else
                          :src="slotPreviewUrl(spec.slot)"
                          :alt="spec.label"
                        />
                      </template>
                      <div v-else class="cc-slot-empty">
                        <span class="font-semibold text-[var(--cc-ink-2)]">{{ spec.label }}</span>
                        <span>{{ spec.hint }}</span>
                      </div>

                      <span
                        v-if="slotMediaInfo(spec.slot)?.source_kind && slotMediaInfo(spec.slot)?.source_kind !== 'self'"
                        class="absolute left-2 top-2 rounded-full bg-black/65 px-2 py-0.5 text-[10px] font-medium text-teal-200 backdrop-blur"
                      >
                        {{ slotMediaInfo(spec.slot)?.source_kind === 'turnaround' ? '来自绑定三视图' : '来自绑定底片' }}
                      </span>
                    </div>

                    <div class="cc-slot-bar">
                      <div class="cc-slot-bar-top">
                        <span class="truncate font-semibold text-[var(--cc-ink)]">{{ spec.label }}</span>
                        <span class="font-mono text-[10px] text-[var(--cc-muted)]">#{{ spec.slot }}</span>
                      </div>
                      <div class="cc-slot-bar-actions">
                        <button
                          v-if="slotMediaInfo(spec.slot)"
                          type="button"
                          class="cc-slot-action"
                          title="复制此槽位 asset:// URI"
                          @click="copySlotURI(slotMediaInfo(spec.slot)!.asset_uri)"
                        >
                          复制 URI
                        </button>
                        <label
                          v-if="canManage && storageEnabled"
                          class="cc-slot-action"
                          :class="{ 'opacity-50 pointer-events-none': uploadingSlot === spec.slot }"
                        >
                          <span>{{ uploadingSlot === spec.slot ? '上传中…' : selfSlotItem(spec.slot) ? '替换' : '上传' }}</span>
                          <input
                            type="file"
                            :accept="spec.accept"
                            class="hidden"
                            :disabled="uploadingSlot !== ''"
                            @change="onUploadSlotFile(spec.slot, $event)"
                          />
                        </label>
                        <button
                          v-if="canManage && selfSlotItem(spec.slot)"
                          type="button"
                          class="cc-slot-action is-danger"
                          :disabled="deletingItemId === selfSlotItem(spec.slot)!.id"
                          @click="onDeleteSlotItem(selfSlotItem(spec.slot)!.id)"
                        >
                          删
                        </button>
                      </div>
                    </div>
                  </div>
                </div>

                <p v-if="slotError" class="rounded-xl bg-rose-50 px-3 py-2 text-xs text-rose-600 dark:bg-rose-500/10 dark:text-rose-300">
                  {{ slotError }}
                </p>

                <!-- Quick Turnaround Generation Assistant -->
                <button
                  type="button"
                  class="cc-ghost-btn w-full justify-center"
                  @click="emit('launch', 'image_turnaround', bundle)"
                >
                  <span>✦ 去生图工作台一键生成标准三视图设定板</span>
                </button>
              </div>
            </template>

            <!-- Missing Bindings Warning -->
            <div
              v-if="!isCreate && bundle?.missing_bindings?.length"
              class="rounded-2xl border border-amber-300/60 bg-amber-50/80 px-3.5 py-2.5 text-xs text-amber-800 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-200"
            >
              <strong>部分外部绑定资产当前不可访问：</strong>
              {{ bundle.missing_bindings.map(missingBindingLabel).join('、') }}。若该角色已共享给团队，请确保对应外部资产也已共享，或直接上传到角色卡自身槽位。
            </div>
          </aside>

          <!-- Right Column: Identity, Appearance Anchor, Cross-Asset Bindings & Launchpad -->
          <div class="cc-drawer-form">
            <!-- Quick Launch Bar (Existing Character) -->
            <div v-if="!isCreate && bundle" class="cc-section-card">
              <div class="cc-section-title">
                <span>一键带入工作台创作</span>
                <span class="text-[11px] font-normal text-[var(--cc-muted)]">自动注入外观词、参考图与专属声纹</span>
              </div>
              <div class="cc-launch-dock">
                <button type="button" class="cc-dock-btn" @click="emit('launch', 'image', bundle)">
                  <strong>✦ 去生图</strong>
                  <span>外观词 + 参考图</span>
                </button>
                <button type="button" class="cc-dock-btn" @click="emit('launch', 'video', bundle)">
                  <strong>▶ 去拍视频</strong>
                  <span>外观词 + 首帧图</span>
                </button>
                <button type="button" class="cc-dock-btn" @click="emit('launch', 'audio_tts', bundle)">
                  <strong>♪ 去配音</strong>
                  <span>{{ bundle.voice?.accessible ? bundle.voice.name || '专属声纹' : '选择配音音色' }}</span>
                </button>
                <button type="button" class="cc-dock-btn" @click="emit('launch', 'digital_human', bundle)">
                  <strong>◉ 做数字人</strong>
                  <span>{{ bundle.plate_video ? '底片视频就绪' : '人像口播驱动' }}</span>
                </button>
              </div>
            </div>

            <!-- 1. Identity Section -->
            <div class="cc-section-card">
              <div class="cc-section-title">
                <span>角色档案与身份</span>
                <span v-if="isCreate" class="text-[11px] font-normal text-[var(--cc-muted)]">带 * 为必填</span>
              </div>

              <div class="cc-field-grid-2">
                <label class="cc-field">
                  <span class="cc-field-label">角色名称 *</span>
                  <input
                    v-model.trim="form.name"
                    type="text"
                    maxlength="160"
                    class="cc-input"
                    :disabled="!canManage"
                    placeholder="如：林小雅 / 品牌首席主播"
                  />
                </label>

                <label class="cc-field">
                  <span class="cc-field-label">
                    <span>@召唤短名（Handle）</span>
                    <span class="font-mono text-[10.5px] text-[var(--cc-accent)]">@{{ normalizedHandlePreview }}</span>
                  </span>
                  <input
                    v-model.trim="form.handle"
                    type="text"
                    maxlength="32"
                    class="cc-input font-mono"
                    :disabled="!canManage"
                    placeholder="留空自动使用角色名"
                  />
                </label>
              </div>

              <div class="cc-field-grid-2">
                <label class="cc-field">
                  <span class="cc-field-label">角色定位 / 头衔</span>
                  <input
                    v-model.trim="form.role_title"
                    type="text"
                    maxlength="80"
                    class="cc-input"
                    :disabled="!canManage"
                    placeholder="如：赛博都市女侦探 / 科技好物测评官"
                  />
                </label>

                <div class="cc-field-grid-2" style="gap: 8px">
                  <label class="cc-field">
                    <span class="cc-field-label">性别</span>
                    <select v-model="form.gender" class="cc-select" :disabled="!canManage">
                      <option value="">不限</option>
                      <option value="female">女性</option>
                      <option value="male">男性</option>
                      <option value="neutral">中性</option>
                      <option value="other">其他</option>
                    </select>
                  </label>
                  <label class="cc-field">
                    <span class="cc-field-label">年龄段</span>
                    <input
                      v-model.trim="form.age_range"
                      type="text"
                      maxlength="40"
                      class="cc-input"
                      :disabled="!canManage"
                      placeholder="如：24岁 / 青年"
                    />
                  </label>
                </div>
              </div>

              <label class="cc-field">
                <span class="cc-field-label">
                  <span>视觉风格标签（逗号分隔，最多 8 个）</span>
                </span>
                <input
                  v-model="form.style_tags_raw"
                  type="text"
                  class="cc-input"
                  :disabled="!canManage"
                  placeholder="如：电影写实, 35mm胶片, 清冷高级感, 暖逆光"
                />
              </label>

              <div v-if="isCreate && teamOptions.length > 0" class="cc-field-grid-2">
                <label class="cc-field">
                  <span class="cc-field-label">归属空间</span>
                  <select v-model="form.space" class="cc-select">
                    <option value="personal">个人空间（仅自己管理，可按需共享）</option>
                    <option value="team">团队空间（团队公有长期资产）</option>
                  </select>
                </label>
                <label v-if="form.space === 'team'" class="cc-field">
                  <span class="cc-field-label">目标团队</span>
                  <select v-model.number="form.team_id" class="cc-select">
                    <option v-for="t in teamOptions" :key="t.team_id" :value="t.team_id">
                      {{ t.team_name }}
                    </option>
                  </select>
                </label>
              </div>
            </div>

            <!-- 2. Appearance Anchor Prompt -->
            <div class="cc-section-card">
              <div class="cc-section-title">
                <span>外观锚点与人设提示词</span>
                <span class="font-mono text-[10.5px] text-[var(--cc-muted)]">{{ form.appearance_prompt.length }} / 1200</span>
              </div>

              <label class="cc-field">
                <span class="cc-field-label">
                  <span>核心外观锁定词（生图 / 生视频召唤 @角色 时自动注入）</span>
                </span>
                <textarea
                  v-model="form.appearance_prompt"
                  rows="3"
                  maxlength="1200"
                  class="cc-textarea"
                  :disabled="!canManage"
                  placeholder="精确描述五官特征、发型发色、固定服饰配饰与质感。例如：东亚年轻女性，齐肩黑直发配轻薄空气刘海，琥珀色眼眸，左耳佩戴细银环，身着米白色廓形风衣与炭灰高领针织衫，自然通透皮肤质感…"
                />
              </label>

              <div class="cc-field-grid-2">
                <label class="cc-field">
                  <span class="cc-field-label">避坑词（选填）</span>
                  <textarea
                    v-model="form.negative_prompt"
                    rows="2"
                    maxlength="600"
                    class="cc-textarea"
                    :disabled="!canManage"
                    placeholder="如：避免夸张浓妆、避免更换发色、避免畸形手指"
                  />
                </label>
                <label class="cc-field">
                  <span class="cc-field-label">性格与说话风格（供 AI 导演与台词参考）</span>
                  <textarea
                    v-model="form.personality"
                    rows="2"
                    maxlength="500"
                    class="cc-textarea"
                    :disabled="!canManage"
                    placeholder="如：冷静克制、专业利落，偶尔带一点冷幽默"
                  />
                </label>
              </div>
            </div>

            <!-- 3. Cross-Asset Bindings (Voice + Turnaround + Digital Human Plate) -->
            <div class="cc-section-card">
              <div class="cc-section-title">
                <span>跨模态数字资产绑定（零重复上传）</span>
                <span class="text-[11px] font-normal text-[var(--cc-muted)]">复用已有声纹 / 三视图 / 数字人底片</span>
              </div>

              <div class="cc-field-grid-2">
                <label class="cc-field">
                  <span class="cc-field-label">专属绑定声纹 / 音色</span>
                  <select
                    v-model="selectedVoiceKey"
                    class="cc-select"
                    :disabled="!canManage"
                  >
                    <option value="">暂不绑定声纹</option>
                    <optgroup v-if="usableVoiceAssets.length > 0" label="我的 / 团队克隆声纹资产">
                      <option
                        v-for="va in usableVoiceAssets"
                        :key="va.id"
                        :value="`asset:${va.id}`"
                      >
                        {{ va.name }}（{{ va.access_scope === 'team' ? '团队' : va.access_scope === 'team_shared' ? '共享' : '个人' }}）
                      </option>
                    </optgroup>
                    <optgroup v-if="systemVoices.length > 0" label="系统精选音色">
                      <option
                        v-for="sv in systemVoices"
                        :key="sv.id"
                        :value="`system:${sv.id}`"
                      >
                        {{ sv.name }}{{ sv.description ? ` · ${sv.description}` : '' }}
                      </option>
                    </optgroup>
                  </select>
                </label>

                <label class="cc-field">
                  <span class="cc-field-label">默认配音语气指令</span>
                  <input
                    v-model.trim="form.voice_style_instruction"
                    type="text"
                    maxlength="240"
                    class="cc-input"
                    :disabled="!canManage"
                    placeholder="如：温柔笃定、语速略慢、纪录片讲述感"
                  />
                </label>
              </div>

              <div class="cc-field-grid-2">
                <label class="cc-field">
                  <span class="cc-field-label">关联已有「角色三视图」资产</span>
                  <select
                    v-model="form.bound_turnaround_asset_id"
                    class="cc-select"
                    :disabled="!canManage"
                  >
                    <option value="">不关联外部三视图（仅使用本卡槽位）</option>
                    <option
                      v-for="ta in usableTurnarounds"
                      :key="ta.id"
                      :value="ta.id"
                    >
                      {{ ta.name }}（{{ ta.items?.length || 0 }} 张 · {{ ta.id }}）
                    </option>
                  </select>
                </label>

                <label class="cc-field">
                  <span class="cc-field-label">关联已有「数字人底片」资产</span>
                  <select
                    v-model="form.bound_plate_asset_id"
                    class="cc-select"
                    :disabled="!canManage"
                  >
                    <option value="">不关联外部底片（仅使用本卡槽位）</option>
                    <option
                      v-for="pa in usablePlates"
                      :key="pa.id"
                      :value="pa.id"
                    >
                      {{ pa.name }}（{{ pa.items?.length || 0 }} 项 · {{ pa.id }}）
                    </option>
                  </select>
                </label>
              </div>
            </div>

            <!-- 4. Team Share Management (Personal Owned Only) -->
            <div
              v-if="!isCreate && bundle && bundle.asset.can_share && shareableTeams.length > 0"
              class="cc-section-card"
            >
              <div class="cc-section-title">
                <span>个人 → 团队只读共享</span>
                <span class="text-[11px] font-normal text-[var(--cc-muted)]">不占用团队云空间配额</span>
              </div>
              <div class="flex flex-wrap items-center gap-2">
                <span
                  v-for="sh in bundle.asset.shares || []"
                  :key="sh.id"
                  class="inline-flex items-center gap-1.5 rounded-full border border-emerald-400/35 bg-emerald-500/10 px-2.5 py-1 text-xs text-emerald-700 dark:text-emerald-300"
                >
                  <span>已共享给：{{ sh.team_name || `团队 #${sh.team_id}` }}</span>
                  <button
                    type="button"
                    class="text-rose-500 hover:underline"
                    @click="onToggleShare(sh.team_id, false)"
                  >
                    撤销
                  </button>
                </span>
                <select
                  v-model.number="selectedShareTeamId"
                  class="cc-select"
                  style="width: auto; min-width: 170px; height: 32px; padding: 4px 10px"
                >
                  <option :value="0">选择活跃团队共享…</option>
                  <option v-for="t in unsharedTeams" :key="t.team_id" :value="t.team_id">
                    {{ t.team_name }}
                  </option>
                </select>
                <button
                  type="button"
                  class="cc-ghost-btn"
                  style="height: 32px"
                  :disabled="!selectedShareTeamId || sharing"
                  @click="onToggleShare(selectedShareTeamId, true)"
                >
                  {{ sharing ? '共享中…' : '共享给团队' }}
                </button>
              </div>
            </div>

            <div
              v-if="formError"
              class="rounded-2xl border border-rose-300/60 bg-rose-50 px-3.5 py-2.5 text-xs text-rose-700 dark:border-rose-500/30 dark:bg-rose-500/10 dark:text-rose-200"
              role="alert"
            >
              {{ formError }}
            </div>
          </div>
        </div>

        <!-- Drawer Footer -->
        <footer class="cc-drawer-foot">
          <div>
            <button
              v-if="!isCreate && bundle && canManage"
              type="button"
              class="cc-slot-action is-danger"
              style="height: 32px; padding: 0 12px"
              :disabled="saving || deleting"
              @click="onDeleteCharacter"
            >
              {{ deleting ? '删除中…' : '删除此角色卡' }}
            </button>
          </div>
          <div class="flex items-center gap-2">
            <button type="button" class="cc-ghost-btn" @click="emit('close')">
              取消
            </button>
            <button
              v-if="canManage"
              type="button"
              class="cc-primary-btn"
              data-test="save-character-card-btn"
              :disabled="saving || !form.name.trim()"
              @click="onSubmit"
            >
              {{ saving ? '保存中…' : isCreate ? '创建角色卡' : '保存角色档案' }}
            </button>
          </div>
        </footer>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { buildAssetReferenceURI, digitalAssetAPI } from '@/api/digitalAsset'
import { audioStudioApi, type AudioStudioVoiceOption } from '@/features/creative-canvas/audioApi'
import type {
  CharacterCardBundle,
  CharacterCardGender,
  CharacterCardMediaRef,
  CharacterCardSpec,
  DigitalAsset,
  DigitalAssetItem,
  ShareableTeamOption,
} from '@/types/digitalAsset'
import { CHARACTER_SLOT_SPECS, type CharacterHandoffTarget } from './handoff'

const props = defineProps<{
  open: boolean
  bundle: CharacterCardBundle | null
  shareableTeams: ShareableTeamOption[]
  storageEnabled?: boolean
  defaultSpace?: 'personal' | 'team'
  defaultTeamId?: number
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'saved', bundle: CharacterCardBundle): void
  (e: 'deleted', assetId: string): void
  (e: 'launch', target: CharacterHandoffTarget, bundle: CharacterCardBundle): void
}>()

const isCreate = computed(() => !props.bundle)
const canManage = computed(() => (isCreate.value ? true : Boolean(props.bundle?.asset.can_manage)))

const form = reactive({
  name: '',
  handle: '',
  role_title: '',
  gender: '' as CharacterCardGender,
  age_range: '',
  style_tags_raw: '',
  appearance_prompt: '',
  negative_prompt: '',
  personality: '',
  voice_style_instruction: '',
  bound_turnaround_asset_id: '',
  bound_plate_asset_id: '',
  space: 'personal' as 'personal' | 'team',
  team_id: 0,
})

const selectedVoiceKey = ref('')
const pendingPortraitFile = ref<File | null>(null)
const pendingPortraitPreview = ref('')

const usableVoiceAssets = ref<DigitalAsset[]>([])
const usableTurnarounds = ref<DigitalAsset[]>([])
const usablePlates = ref<DigitalAsset[]>([])
const systemVoices = ref<AudioStudioVoiceOption[]>([])

const saving = ref(false)
const deleting = ref(false)
const sharing = ref(false)
const uploadingSlot = ref('')
const deletingItemId = ref<number | null>(null)
const formError = ref('')
const slotError = ref('')
const copiedURI = ref(false)
const selectedShareTeamId = ref(0)

const slotPreviewUrls = reactive<Record<string, string>>({})

const teamOptions = computed(() =>
  (props.shareableTeams || []).filter(t => t.role === 'owner' || t.role === 'admin' || t.role === 'site_admin')
)

const unsharedTeams = computed(() => {
  const shared = new Set((props.bundle?.asset.shares || []).map(s => s.team_id))
  return (props.shareableTeams || []).filter(t => !shared.has(t.team_id))
})

const normalizedHandlePreview = computed(() => {
  const raw = (form.handle || form.name || '角色').trim().replace(/^@+/, '').replace(/\s+/g, '')
  return Array.from(raw).slice(0, 32).join('') || '角色'
})

function extractErrorMessage(err: unknown, fallback: string): string {
  const e = err as { response?: { data?: { message?: string; error?: { message?: string } } }; message?: string }
  return e?.response?.data?.message || e?.response?.data?.error?.message || e?.message || fallback
}

function missingBindingLabel(code: string): string {
  switch (code) {
    case 'turnaround_inaccessible':
      return '外部三视图资产无权访问或已删除'
    case 'plate_inaccessible':
      return '外部数字人底片无权访问或已删除'
    case 'voice_inaccessible':
      return '外部克隆声纹无权访问或已删除'
    default:
      return code
  }
}

function selfSlotItem(slot: string): DigitalAssetItem | undefined {
  return props.bundle?.asset.items?.find(it => it.slot === slot)
}

function slotMediaInfo(slot: string): CharacterCardMediaRef | undefined {
  if (!props.bundle) return undefined
  if (slot === 'plate_video') return props.bundle.plate_video || undefined
  const selfRef = props.bundle.reference_images.find(r => r.source_kind === 'self' && r.slot === slot)
  if (selfRef) return selfRef
  return props.bundle.reference_images.find(r => r.slot === slot)
}

function slotPreviewUrl(slot: string): string {
  return slotPreviewUrls[slot] || ''
}

function revokeAllSlotPreviews() {
  for (const k of Object.keys(slotPreviewUrls)) {
    URL.revokeObjectURL(slotPreviewUrls[k])
    delete slotPreviewUrls[k]
  }
}

async function hydrateSlotPreviews() {
  revokeAllSlotPreviews()
  if (!props.bundle) return
  for (const spec of CHARACTER_SLOT_SPECS) {
    const media = slotMediaInfo(spec.slot)
    if (!media) continue
    try {
      const url = await digitalAssetAPI.fetchAuthorizedBlobUrl(media.content_path)
      if (url) slotPreviewUrls[spec.slot] = url
    } catch {
      // ignore
    }
  }
}

async function loadBindableSources() {
  try {
    const [voices, turnarounds, plates] = await Promise.all([
      digitalAssetAPI.listUsable({ type: 'voice', limit: 60 }).catch(() => []),
      digitalAssetAPI.listUsable({ type: 'character_turnaround', limit: 60 }).catch(() => []),
      digitalAssetAPI.listUsable({ type: 'digital_human_plate', limit: 60 }).catch(() => []),
    ])
    usableVoiceAssets.value = voices
    usableTurnarounds.value = turnarounds
    usablePlates.value = plates
  } catch {
    // ignore
  }
  try {
    const cat = await audioStudioApi.catalog()
    systemVoices.value = [...(cat.system_voices || [])]
  } catch {
    systemVoices.value = []
  }
}

function syncFormFromProps() {
  formError.value = ''
  slotError.value = ''
  selectedShareTeamId.value = 0
  clearPendingPortrait()

  if (!props.bundle) {
    form.name = ''
    form.handle = ''
    form.role_title = ''
    form.gender = ''
    form.age_range = ''
    form.style_tags_raw = ''
    form.appearance_prompt = ''
    form.negative_prompt = ''
    form.personality = ''
    form.voice_style_instruction = ''
    form.bound_turnaround_asset_id = ''
    form.bound_plate_asset_id = ''
    form.space = props.defaultSpace || 'personal'
    form.team_id = props.defaultTeamId || teamOptions.value[0]?.team_id || 0
    selectedVoiceKey.value = ''
    revokeAllSlotPreviews()
    return
  }

  const b = props.bundle
  const spec = (b.asset.spec || {}) as CharacterCardSpec
  form.name = b.asset.name || ''
  form.handle = b.handle || spec.handle || ''
  form.role_title = b.role_title || spec.role_title || ''
  form.gender = (b.gender || spec.gender || '') as CharacterCardGender
  form.age_range = b.age_range || spec.age_range || ''
  form.style_tags_raw = (b.style_tags || spec.style_tags || []).join(', ')
  form.appearance_prompt = b.appearance_prompt || spec.appearance_prompt || ''
  form.negative_prompt = b.negative_prompt || spec.negative_prompt || ''
  form.personality = b.personality || spec.personality || ''
  form.voice_style_instruction = b.voice?.style_instruction || spec.voice_style_instruction || ''
  form.bound_turnaround_asset_id = spec.bound_turnaround_asset_id || ''
  form.bound_plate_asset_id = spec.bound_plate_asset_id || ''

  if (spec.bound_voice_asset_id) {
    selectedVoiceKey.value = `asset:${spec.bound_voice_asset_id}`
  } else if (spec.bound_voice_id) {
    selectedVoiceKey.value = `system:${spec.bound_voice_id}`
  } else {
    selectedVoiceKey.value = ''
  }

  void hydrateSlotPreviews()
}

function onPickPendingPortrait(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  clearPendingPortrait()
  pendingPortraitFile.value = file
  pendingPortraitPreview.value = URL.createObjectURL(file)
}

function clearPendingPortrait() {
  if (pendingPortraitPreview.value) {
    URL.revokeObjectURL(pendingPortraitPreview.value)
  }
  pendingPortraitPreview.value = ''
  pendingPortraitFile.value = null
}

function buildSpecPayload(): CharacterCardSpec {
  const styleTags = form.style_tags_raw
    .split(/[,，、\s]+/)
    .map(s => s.trim())
    .filter(Boolean)
    .slice(0, 8)

  let boundVoiceId = ''
  let boundVoiceAssetId = ''
  let boundVoiceName = ''
  if (selectedVoiceKey.value.startsWith('asset:')) {
    boundVoiceAssetId = selectedVoiceKey.value.slice('asset:'.length)
    const found = usableVoiceAssets.value.find(v => v.id === boundVoiceAssetId)
    if (found) {
      boundVoiceId = String(found.source_ref_id || (found.spec?.voice_id as string) || '')
      boundVoiceName = found.name
    }
  } else if (selectedVoiceKey.value.startsWith('system:')) {
    boundVoiceId = selectedVoiceKey.value.slice('system:'.length)
    const found = systemVoices.value.find(v => v.id === boundVoiceId)
    boundVoiceName = found?.name || boundVoiceId
  }

  return {
    handle: form.handle.trim().replace(/^@+/, ''),
    role_title: form.role_title.trim(),
    gender: form.gender,
    age_range: form.age_range.trim(),
    style_tags: styleTags,
    appearance_prompt: form.appearance_prompt.trim(),
    negative_prompt: form.negative_prompt.trim(),
    personality: form.personality.trim(),
    voice_style_instruction: form.voice_style_instruction.trim(),
    bound_voice_id: boundVoiceId,
    bound_voice_asset_id: boundVoiceAssetId,
    bound_voice_name: boundVoiceName,
    bound_turnaround_asset_id: form.bound_turnaround_asset_id.trim(),
    bound_plate_asset_id: form.bound_plate_asset_id.trim(),
    default_reference_slots: ['portrait', 'front', 'sheet', 'side', 'back'],
  }
}

async function onSubmit() {
  if (!canManage.value || !form.name.trim()) return
  saving.value = true
  formError.value = ''
  try {
    const spec = buildSpecPayload()
    let updated: CharacterCardBundle
    if (isCreate.value) {
      const created = await digitalAssetAPI.assembleCharacterCard({
        space: form.space,
        team_id: form.space === 'team' ? form.team_id : undefined,
        name: form.name.trim(),
        description: form.role_title.trim() || form.personality.trim(),
        tags: spec.style_tags || [],
        spec,
      })
      if (pendingPortraitFile.value && props.storageEnabled !== false) {
        await digitalAssetAPI.uploadItem(created.asset.id, pendingPortraitFile.value, 'portrait')
        updated = await digitalAssetAPI.getCharacterBundle(created.asset.id)
      } else {
        updated = created
      }
    } else if (props.bundle) {
      await digitalAssetAPI.updateAsset(props.bundle.asset.id, {
        name: form.name.trim(),
        description: form.role_title.trim() || form.personality.trim(),
        tags: spec.style_tags || [],
        spec: spec as unknown as Record<string, unknown>,
      })
      updated = await digitalAssetAPI.getCharacterBundle(props.bundle.asset.id)
    } else {
      return
    }
    emit('saved', updated)
  } catch (err) {
    formError.value = extractErrorMessage(err, '保存角色卡失败，请稍后重试')
  } finally {
    saving.value = false
  }
}

async function onUploadSlotFile(slot: string, event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || !props.bundle) return
  uploadingSlot.value = slot
  slotError.value = ''
  try {
    const existing = selfSlotItem(slot)
    await digitalAssetAPI.uploadItem(props.bundle.asset.id, file, slot)
    if (existing) {
      await digitalAssetAPI.deleteItem(props.bundle.asset.id, existing.id).catch(() => {})
    }
    const refreshed = await digitalAssetAPI.getCharacterBundle(props.bundle.asset.id)
    emit('saved', refreshed)
  } catch (err) {
    slotError.value = extractErrorMessage(err, '上传槽位素材失败')
  } finally {
    uploadingSlot.value = ''
  }
}

async function onDeleteSlotItem(itemId: number) {
  if (!props.bundle) return
  deletingItemId.value = itemId
  slotError.value = ''
  try {
    await digitalAssetAPI.deleteItem(props.bundle.asset.id, itemId)
    const refreshed = await digitalAssetAPI.getCharacterBundle(props.bundle.asset.id)
    emit('saved', refreshed)
  } catch (err) {
    slotError.value = extractErrorMessage(err, '删除槽位素材失败')
  } finally {
    deletingItemId.value = null
  }
}

async function onToggleShare(teamId: number, share: boolean) {
  if (!props.bundle || !teamId) return
  sharing.value = true
  formError.value = ''
  try {
    if (share) {
      await digitalAssetAPI.shareToTeam(props.bundle.asset.id, teamId)
      selectedShareTeamId.value = 0
    } else {
      await digitalAssetAPI.unshareFromTeam(props.bundle.asset.id, teamId)
    }
    const refreshed = await digitalAssetAPI.getCharacterBundle(props.bundle.asset.id)
    emit('saved', refreshed)
  } catch (err) {
    formError.value = extractErrorMessage(err, share ? '共享给团队失败' : '撤销共享失败')
  } finally {
    sharing.value = false
  }
}

async function onDeleteCharacter() {
  if (!props.bundle) return
  if (!window.confirm(`确定删除角色卡「${props.bundle.asset.name}」吗？其直接上传的定妆照也将一并清理（外部关联资产不受影响）。`)) {
    return
  }
  deleting.value = true
  formError.value = ''
  try {
    const id = props.bundle.asset.id
    await digitalAssetAPI.deleteAsset(id)
    emit('deleted', id)
  } catch (err) {
    formError.value = extractErrorMessage(err, '删除角色卡失败')
  } finally {
    deleting.value = false
  }
}

async function copySlotURI(uri: string) {
  try {
    await navigator.clipboard.writeText(uri)
    copiedURI.value = true
    setTimeout(() => {
      copiedURI.value = false
    }, 1800)
  } catch {
    // ignore clipboard failures
  }
}

function copyPrimaryURI() {
  if (!props.bundle) return
  const uri =
    props.bundle.cover_media?.asset_uri ||
    props.bundle.reference_images?.[0]?.asset_uri ||
    buildAssetReferenceURI(props.bundle.asset.id, 'portrait')
  void copySlotURI(uri)
}

watch(
  () => [props.open, props.bundle] as const,
  ([isOpen]) => {
    if (isOpen) {
      void loadBindableSources()
      syncFormFromProps()
    } else {
      revokeAllSlotPreviews()
      clearPendingPortrait()
    }
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  revokeAllSlotPreviews()
  clearPendingPortrait()
})
</script>
