<template>
  <AppLayout>
    <div class="cc-studio-page mx-auto max-w-7xl">
      <!-- Frameless Modern Studio Header (Aligned with Audio Studio & Video Breakdown) -->
      <header class="cc-header">
        <div class="cc-brand">
          <span class="cc-brand-mark" aria-hidden="true">
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <circle cx="12" cy="8" r="4" />
              <path d="M5 20a7 7 0 0 1 14 0" />
            </svg>
          </span>
          <div class="cc-title-block">
            <h1 class="cc-title">IP 角色卡与个人数字资产</h1>
            <p class="cc-sub">统一管理角色档案 · 长期数字资产（声纹/三视图/底片/音频）· 临时创作云盘</p>
          </div>
        </div>

        <nav class="cc-mode-tabs" role="tablist" aria-label="资产与角色空间模式">
          <button
            type="button"
            role="tab"
            data-test="space-tier-characters"
            class="cc-mode-tab"
            :class="{ 'is-active': spaceTier === 'characters' }"
            :aria-selected="spaceTier === 'characters'"
            @click="switchSpaceTier('characters')"
          >
            <span>IP 角色卡</span>
            <span class="cc-tab-count">{{ characters.length || typeCounts.character_card || 0 }}</span>
          </button>
          <button
            type="button"
            role="tab"
            data-test="space-tier-persistent"
            class="cc-mode-tab"
            :class="{ 'is-active': spaceTier === 'persistent' }"
            :aria-selected="spaceTier === 'persistent'"
            @click="switchSpaceTier('persistent')"
          >
            <span>长期数字资产</span>
            <span class="cc-tab-count">{{ totalCount }}</span>
          </button>
          <button
            type="button"
            role="tab"
            data-test="space-tier-ephemeral"
            class="cc-mode-tab"
            :class="{ 'is-active': spaceTier === 'ephemeral' }"
            :aria-selected="spaceTier === 'ephemeral'"
            @click="switchSpaceTier('ephemeral')"
          >
            <span>临时创作云盘</span>
            <span v-if="ephemeralView" class="cc-tab-count">{{ ephemeralView.items.length }}</span>
          </button>
        </nav>

        <div class="cc-header-actions">
          <RouterLink to="/teams" class="cc-ghost-btn">
            团队空间 →
          </RouterLink>
          <button
            type="button"
            class="cc-ghost-btn"
            :disabled="loading || loadingEphemeral || loadingCharacters"
            @click="refreshCurrentTier"
          >
            刷新
          </button>
          <button
            v-if="spaceTier === 'characters'"
            type="button"
            class="cc-primary-btn"
            :disabled="Boolean(storageQuota?.disabled)"
            @click="openCharacterDrawer(null)"
          >
            + 新建角色卡
          </button>
          <button
            v-else
            type="button"
            class="cc-primary-btn"
            data-test="open-create-personal-asset-btn"
            :disabled="Boolean(storageQuota?.disabled)"
            @click="openCreateModal()"
          >
            + 新建长期资产
          </button>
        </div>
      </header>

      <!-- Disabled Policy Banner -->
      <div
        v-if="storageQuota?.disabled"
        data-test="personal-space-disabled-banner"
        class="rounded-2xl border border-rose-200 bg-rose-50 px-4 py-3 text-xs text-rose-800 dark:border-rose-500/30 dark:bg-rose-500/10 dark:text-rose-200"
      >
        <strong>个人资产空间已受限或禁用：</strong>
        {{ storageQuota.disabled_reason || '管理员已限制当前账号的新增与上传权限，已有资产的只读查看与清理不受影响。' }}
      </div>

      <!-- Compact Liquid-Glass Dual Quota Strip -->
      <div v-if="storageQuota" class="cc-quota-strip">
        <div data-test="personal-storage-quota-bar" class="cc-quota-card">
          <div class="cc-quota-top">
            <div class="cc-quota-title-wrap">
              <span class="cc-quota-title">个人云空间上限</span>
              <span class="cc-pill-badge">个人会员 Lv.{{ storageQuota.membership_level }}</span>
              <span v-if="storageQuota.retention_days" class="cc-pill-badge is-amber">
                临时云盘保留 {{ storageQuota.retention_days }} 天
              </span>
            </div>
            <div class="font-mono text-xs font-semibold tabular-nums text-[var(--cc-ink)]">
              {{ formatStorageBytes(storageQuota.used_bytes) }} / {{ formatStorageMB(storageQuota.effective_quota_mb) }}
              <span class="ml-1 font-normal text-[var(--cc-muted)]">({{ storageUsedPercent }}%)</span>
            </div>
          </div>
          <div class="cc-quota-bar-track">
            <div
              class="cc-quota-bar-fill"
              :class="{ 'is-warn': storageUsedPercent >= 85 }"
              :style="{ width: `${Math.min(100, storageUsedPercent)}%` }"
            />
          </div>
          <div class="cc-quota-meta">
            <span>长期资产 {{ formatStorageBytes(storageQuota.digital_asset_bytes) }} · 临时创作 {{ formatStorageBytes(storageQuota.ephemeral_bytes ?? Math.max(0, storageQuota.used_bytes - storageQuota.digital_asset_bytes)) }}</span>
            <span>共享给团队的个人资产不占团队空间</span>
          </div>
        </div>

        <div data-test="personal-persistent-count-bar" class="cc-quota-card">
          <div class="cc-quota-top">
            <div class="cc-quota-title-wrap">
              <span class="cc-quota-title">长期资产数量上限</span>
              <span class="cc-pill-badge">永久保留</span>
            </div>
            <div class="font-mono text-xs font-semibold tabular-nums text-[var(--cc-ink)]">
              {{ persistentCountDisplay }} / {{ maxPersistentDisplay }} 个
            </div>
          </div>
          <div class="cc-quota-bar-track">
            <div
              class="cc-quota-bar-fill"
              :class="{ 'is-warn': persistentCountPercent >= 85 }"
              :style="{ width: `${Math.min(100, persistentCountPercent)}%` }"
            />
          </div>
          <div class="cc-quota-meta">
            <span>角色卡、三视图、底片与长期音视频永久保留</span>
            <code class="rounded bg-black/5 px-1.5 py-0.5 font-mono text-[10.5px] dark:bg-white/10">asset://&lt;id&gt;#&lt;slot&gt;</code>
          </div>
        </div>
      </div>

      <div v-else-if="loading" class="cc-quota-strip" aria-hidden="true">
        <div v-for="n in 2" :key="n" class="cc-quota-card">
          <span class="wb-skel cc-quota-top-skel" />
          <span class="wb-skel cc-quota-bar-skel" />
          <span class="wb-skel cc-quota-meta-skel" />
        </div>
      </div>

      <!-- IP Character Cards Studio Tier -->
      <CharacterCastStudio
        v-if="spaceTier === 'characters'"
        :characters="characters"
        :loading="loadingCharacters"
        :disabled="Boolean(storageQuota?.disabled)"
        @create="openCharacterDrawer(null)"
        @select="openCharacterDrawer"
        @launch="launchCharacterToWorkbench"
      />

      <!-- Persistent Assets Section -->
      <template v-if="spaceTier === 'persistent'">
        <!-- Space Boundary Strip (Persistent Modalities) -->
        <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-6">
          <div
            v-for="desc in typeCards"
            :key="desc.type"
            class="cursor-pointer rounded-2xl border p-3.5 transition"
            :class="activeType === desc.type
              ? 'border-teal-500/60 bg-teal-50/50 dark:border-teal-400/60 dark:bg-teal-500/10'
              : 'border-[var(--cc-border)] bg-[var(--cc-surface)] hover:border-[var(--cc-border-strong)]'"
            @click="selectType(activeType === desc.type ? '' : desc.type)"
          >
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-semibold text-[var(--cc-ink)]">{{ desc.label }}</span>
              <span
                class="rounded-full px-1.5 py-0.5 text-[10px] font-medium"
                :class="desc.type === 'character_card'
                  ? 'bg-teal-500/14 text-teal-700 dark:text-teal-300'
                  : desc.pipeline_status === 'active'
                    ? 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
                    : 'bg-indigo-500/12 text-indigo-700 dark:text-indigo-300'"
              >
                {{ desc.type === 'character_card' ? '@召唤' : desc.pipeline_status === 'active' ? '直调可用' : '长期档案' }}
              </span>
            </div>
            <div class="mt-1.5 font-mono text-2xl font-bold tabular-nums text-[var(--cc-ink)]">
              {{ typeCounts[desc.type] ?? 0 }}
            </div>
            <p class="mt-1 line-clamp-2 text-[11px] leading-4 text-[var(--cc-muted)]">
              {{ desc.description }}
            </p>
          </div>
        </div>

      <!-- Filter Bar -->
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="inline-flex flex-wrap items-center gap-1 rounded-2xl border border-gray-200/80 bg-white p-1 dark:border-white/[0.08] dark:bg-dark-800">
          <button
            v-for="tab in filterTabs"
            :key="tab.value || 'all'"
            type="button"
            :data-test="`personal-asset-tab-${tab.value || 'all'}`"
            class="rounded-xl px-3.5 py-1.5 text-xs font-medium transition"
            :class="activeType === tab.value
              ? 'bg-gray-900 text-white shadow-xs dark:bg-white dark:text-zinc-950'
              : 'text-gray-600 hover:text-gray-900 dark:text-gray-400 dark:hover:text-white'"
            @click="selectType(tab.value)"
          >
            {{ tab.label }}
            <span class="ml-1 font-mono text-[10.5px] opacity-75">{{ tab.count }}</span>
          </button>
        </div>

        <div class="flex items-center gap-2">
          <input
            v-model.trim="searchQuery"
            type="search"
            placeholder="搜索资产名称 / ID…"
            class="input w-56 text-xs"
            @keyup.enter="loadAssets"
          />
        </div>
      </div>

      <!-- Asset Cards Grid -->
      <div v-if="loading && items.length === 0" class="rounded-2xl border border-gray-200/80 bg-white p-12 text-center text-xs text-gray-400 dark:border-white/[0.08] dark:bg-dark-800">
        正在加载个人数字资产…
      </div>

      <div
        v-else-if="items.length === 0"
        class="rounded-2xl border border-dashed border-gray-200 bg-white p-12 text-center dark:border-white/10 dark:bg-dark-800"
      >
        <p class="text-sm font-medium text-gray-700 dark:text-gray-200">
          {{ activeType ? `当前分类下暂无个人${assetTypeLabel(activeType)}` : '个人空间暂无数字资产' }}
        </p>
        <p class="mx-auto mt-1.5 max-w-md text-xs text-gray-400 dark:text-gray-500">
          声纹资产可通过 CLI（<code class="rounded bg-gray-100 px-1 font-mono dark:bg-white/10">ttapi voice clone --scope personal</code>）或 API 创建；角色三视图与数字人底片可直接点击下方按钮建档并管理团队共享。
        </p>
        <div class="mt-4 flex justify-center gap-2">
          <button type="button" class="btn btn-primary btn-sm" @click="openCreateModal()">
            新建三视图 / 数字人底片
          </button>
        </div>
      </div>

      <div v-else class="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
        <div
          v-for="asset in items"
          :key="asset.id"
          :data-test="`personal-asset-card-${asset.id}`"
          class="flex flex-col justify-between rounded-2xl border border-gray-200/80 bg-white p-4 shadow-xs transition hover:border-gray-300 dark:border-white/[0.08] dark:bg-dark-800 dark:hover:border-white/15"
        >
          <div>
            <!-- Visual Thumbnail Preview (Image / Video / Audio Waveform) -->
            <div
              class="mb-3"
              :class="asset.asset_type !== 'voice' ? 'cursor-pointer' : ''"
              @click="asset.asset_type !== 'voice' && (filesTarget = asset)"
            >
              <DigitalAssetThumbnail :asset="asset" />
            </div>

            <!-- Top Row: Type & Status -->
            <div class="flex items-start justify-between gap-2">
              <div class="flex flex-wrap items-center gap-1.5">
                <span class="rounded-md px-2 py-0.5 text-[10.5px] font-semibold" :class="assetTypeBadgeClass(asset.asset_type)">
                  {{ assetTypeLabel(asset.asset_type) }}
                </span>
                <span class="rounded-full px-2 py-0.5 text-[10.5px] font-medium" :class="statusBadgeClass(asset.status)">
                  {{ statusLabel(asset.status) }}
                </span>
              </div>
              <span
                v-if="(asset.shares?.length ?? 0) > 0"
                class="inline-flex items-center gap-1 rounded-full bg-violet-500/12 px-2 py-0.5 text-[10.5px] font-medium text-violet-700 dark:text-violet-300"
              >
                已共享给 {{ asset.shares?.length }} 个团队
              </span>
              <span
                v-else
                class="inline-flex items-center rounded-full bg-gray-100 px-2 py-0.5 text-[10.5px] font-medium text-gray-500 dark:bg-white/[0.06] dark:text-gray-400"
              >
                仅本人可用
              </span>
            </div>

            <!-- Title & ID -->
            <h3 class="mt-3 truncate text-sm font-semibold text-gray-900 dark:text-white">
              {{ asset.name || '未命名资产' }}
            </h3>
            <div class="mt-1 flex items-center gap-1.5">
              <code class="truncate font-mono text-[11px] text-gray-500 dark:text-gray-400">
                {{ displayAssetID(asset) }}
              </code>
              <button
                type="button"
                class="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium text-gray-400 hover:bg-gray-100 hover:text-gray-700 dark:hover:bg-white/10 dark:hover:text-gray-200"
                @click="copyID(displayAssetID(asset))"
              >
                {{ copiedId === displayAssetID(asset) ? '已复制' : '复制' }}
              </button>
              <button
                v-if="primaryAssetRefURI(asset)"
                type="button"
                class="shrink-0 rounded px-1.5 py-0.5 text-[10px] font-medium text-sky-700 hover:bg-sky-50 dark:text-sky-300 dark:hover:bg-sky-500/15"
                @click="copyID(primaryAssetRefURI(asset))"
              >
                {{ copiedId === primaryAssetRefURI(asset) ? '已复制 URI' : '复制 asset://' }}
              </button>
            </div>

            <p v-if="asset.description" class="mt-2 line-clamp-2 text-xs leading-5 text-gray-500 dark:text-gray-400">
              {{ asset.description }}
            </p>

            <!-- Tags -->
            <div v-if="asset.tags?.length" class="mt-2.5 flex flex-wrap gap-1">
              <span
                v-for="tag in asset.tags"
                :key="tag"
                class="rounded bg-gray-100 px-1.5 py-0.5 text-[10.5px] text-gray-600 dark:bg-white/[0.06] dark:text-gray-300"
              >
                #{{ tag }}
              </span>
            </div>

            <!-- Slot Summary / Voice Model Info -->
            <div class="mt-3 rounded-xl bg-gray-50/90 px-3 py-2 text-[11px] text-gray-500 dark:bg-dark-900/50 dark:text-gray-400">
              <template v-if="asset.asset_type === 'voice'">
                <div>模型：<span class="font-mono text-gray-700 dark:text-gray-200">{{ String(asset.spec?.target_model || '—') }}</span></div>
                <div class="mt-0.5">平台：<span class="font-mono">{{ String(asset.spec?.provider || '—') }}</span></div>
              </template>
              <template v-else>
                <div class="flex flex-wrap items-center gap-1.5">
                  <span>槽位结构：</span>
                  <span
                    v-for="slot in slotsForType(asset.asset_type)"
                    :key="slot.slot"
                    class="rounded px-1.5 py-0.5 text-[10px]"
                    :class="hasSlot(asset, slot.slot)
                      ? 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
                      : 'bg-gray-200/70 text-gray-500 dark:bg-white/[0.06] dark:text-gray-400'"
                  >
                    {{ slot.label }}
                  </span>
                </div>
              </template>
            </div>

            <!-- Active Team Shares Pills -->
            <div v-if="asset.shares?.length" class="mt-2.5 flex flex-wrap items-center gap-1.5 text-[11px]">
              <span class="text-gray-400">共享团队：</span>
              <span
                v-for="sh in asset.shares"
                :key="sh.team_id"
                class="inline-flex items-center gap-1 rounded-md bg-violet-50 px-2 py-0.5 font-medium text-violet-700 dark:bg-violet-500/15 dark:text-violet-300"
              >
                <span>{{ sh.team_name || `团队 #${sh.team_id}` }}</span>
              </span>
            </div>
          </div>

          <!-- Card Footer Actions -->
          <div class="mt-4 flex flex-wrap items-center justify-between gap-2 border-t border-gray-100 pt-3 dark:border-dark-700">
            <span class="font-mono text-[10.5px] text-gray-400">{{ formatDateTime(asset.created_at) }}</span>
            <div class="flex items-center gap-1.5">
              <button
                v-if="asset.asset_type !== 'voice'"
                type="button"
                class="btn btn-secondary btn-xs"
                :data-test="`manage-files-btn-${asset.id}`"
                @click="filesTarget = asset"
              >
                素材 ({{ asset.items?.length ?? 0 }})
              </button>
              <button
                v-if="canPublishAssetToGallery(asset)"
                type="button"
                class="btn btn-secondary btn-xs"
                :data-test="`publish-gallery-asset-btn-${asset.id}`"
                @click="openPublishAssetGallery(asset)"
              >
                发布到画廊
              </button>
              <button
                type="button"
                class="btn btn-secondary btn-xs"
                :data-test="`share-asset-btn-${asset.id}`"
                @click="openShareModal(asset)"
              >
                团队共享
              </button>
              <button
                type="button"
                class="btn btn-secondary btn-xs"
                @click="openEditModal(asset)"
              >
                编辑
              </button>
              <button
                type="button"
                class="btn btn-xs border border-red-200 bg-red-50 text-red-700 hover:bg-red-100 dark:border-red-900/60 dark:bg-red-950/30 dark:text-red-300"
                @click="deleteTarget = asset"
              >
                删除
              </button>
            </div>
          </div>
        </div>
      </div>
      </template>

      <!-- Ephemeral Cloud Media Section -->
      <template v-else>
        <div
          data-test="ephemeral-cloud-section"
          class="space-y-4"
        >
          <div class="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-amber-200/80 bg-amber-50/40 px-4 py-3 text-xs text-amber-900 dark:border-amber-500/25 dark:bg-amber-500/[0.08] dark:text-amber-200">
            <div>
              <strong>临时创作云盘保留策略：</strong>
              生图、生视频、TTS 与 BGM 临时产出按当前个人会员等级（Lv.{{ ephemeralView?.membership_level ?? storageQuota?.membership_level ?? 0 }}）保留
              <strong>{{ ephemeralView?.retention_days ?? storageQuota?.retention_days ?? 7 }} 天</strong>，到期后系统将自动清理释放云空间。需要长期复用的数字人底片、角色参考图或固定配音/BGM，可点击下方「转存为长期资产」。
            </div>
            <div class="font-mono text-xs font-semibold tabular-nums">
              临时总占用：{{ formatStorageBytes(ephemeralView?.total_bytes ?? 0) }}
            </div>
          </div>

          <div class="inline-flex flex-wrap items-center gap-1 rounded-2xl border border-gray-200/80 bg-white p-1 dark:border-white/[0.08] dark:bg-dark-800">
            <button
              v-for="tab in ephemeralKindTabs"
              :key="tab.value || 'all'"
              type="button"
              :data-test="`ephemeral-kind-tab-${tab.value || 'all'}`"
              class="rounded-xl px-3.5 py-1.5 text-xs font-medium transition"
              :class="ephemeralKind === tab.value
                ? 'bg-gray-900 text-white shadow-xs dark:bg-white dark:text-zinc-950'
                : 'text-gray-600 hover:text-gray-900 dark:text-gray-400 dark:hover:text-white'"
              @click="selectEphemeralKind(tab.value)"
            >
              {{ tab.label }}
              <span class="ml-1 font-mono text-[10.5px] opacity-75">{{ tab.count }}</span>
            </button>
          </div>

          <div v-if="loadingEphemeral && (!ephemeralView || ephemeralView.items.length === 0)" class="rounded-2xl border border-gray-200/80 bg-white p-12 text-center text-xs text-gray-400 dark:border-white/[0.08] dark:bg-dark-800">
            正在加载临时创作云盘记录…
          </div>

          <div
            v-else-if="!ephemeralView || ephemeralView.items.length === 0"
            class="rounded-2xl border border-dashed border-gray-200 bg-white p-12 text-center dark:border-white/10 dark:bg-dark-800"
          >
            <p class="text-sm font-medium text-gray-700 dark:text-gray-200">暂无未过期的临时创作云盘记录</p>
            <p class="mt-1 text-xs text-gray-400">
              在生图工作台、视频工作台或创意画布生成媒体后，会自动归档到此临时云盘并按会员等级定时清理。
            </p>
          </div>

          <div v-else class="overflow-hidden rounded-2xl border border-gray-200/80 bg-white dark:border-white/[0.08] dark:bg-dark-800">
            <div class="overflow-x-auto">
              <table class="min-w-full divide-y divide-gray-100 text-xs dark:divide-dark-700">
                <thead class="bg-gray-50/70 text-left text-[11px] font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
                  <tr>
                    <th class="px-5 py-3">类型 / 名称</th>
                    <th class="px-4 py-3">模型 / 格式</th>
                    <th class="px-4 py-3">占用体积</th>
                    <th class="px-4 py-3">到期清理</th>
                    <th class="px-5 py-3 text-right">操作</th>
                  </tr>
                </thead>
                <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
                  <tr
                    v-for="item in ephemeralView.items"
                    :key="`${item.source_kind}:${item.source_id}`"
                    :data-test="`ephemeral-row-${item.source_id}`"
                    class="hover:bg-gray-50/60 dark:hover:bg-dark-700/30"
                  >
                    <td class="px-5 py-3">
                      <div class="flex items-center gap-3">
                        <DigitalAssetThumbnail
                          :preview-path="item.preview_path"
                          :kind="item.kind"
                          :alt="item.title"
                          compact
                        />
                        <div class="min-w-0">
                          <div class="flex items-center gap-2">
                            <span class="rounded-md px-2 py-0.5 text-[10.5px] font-semibold" :class="ephemeralKindBadgeClass(item.kind)">
                              {{ ephemeralKindLabel(item.kind) }}
                            </span>
                            <span class="max-w-xs truncate font-medium text-gray-900 dark:text-white">{{ item.title || item.source_id }}</span>
                          </div>
                          <div class="mt-1 font-mono text-[10.5px] text-gray-400">
                            {{ item.source_id }} · {{ formatDateTime(item.created_at) }}
                          </div>
                        </div>
                      </div>
                    </td>
                    <td class="px-4 py-3 font-mono text-[11px] text-gray-600 dark:text-gray-300">
                      <div>{{ item.model || '—' }}</div>
                      <div class="text-[10.5px] text-gray-400">
                        {{ item.mime_type || '—' }}
                        <span v-if="item.item_count && item.item_count > 1"> · {{ item.item_count }} 项</span>
                        <span v-if="item.duration_ms"> · {{ (item.duration_ms / 1000).toFixed(1) }}s</span>
                      </div>
                    </td>
                    <td class="px-4 py-3 font-mono tabular-nums text-gray-700 dark:text-gray-200">
                      {{ formatStorageBytes(item.byte_size) }}
                    </td>
                    <td class="px-4 py-3">
                      <span class="rounded-full bg-amber-500/12 px-2 py-0.5 text-[10.5px] font-medium text-amber-700 dark:text-amber-300">
                        {{ formatExpiryCountdown(item.expires_at) }}
                      </span>
                    </td>
                    <td class="px-5 py-3 text-right">
                      <div class="inline-flex items-center gap-1.5">
                        <RouterLink
                          v-if="item.studio_path"
                          :to="item.studio_path"
                          class="btn btn-secondary btn-xs"
                        >
                          查看来源
                        </RouterLink>
                        <button
                          v-if="item.source_kind === 'video_studio' || item.source_kind === 'batch_image'"
                          type="button"
                          class="btn btn-secondary btn-xs"
                          :data-test="`publish-gallery-ephemeral-btn-${item.source_id}`"
                          @click="openPublishEphemeralGallery(item)"
                        >
                          发布到画廊
                        </button>
                        <button
                          v-if="item.can_promote"
                          type="button"
                          class="btn btn-primary btn-xs"
                          :data-test="`promote-ephemeral-btn-${item.source_id}`"
                          :disabled="Boolean(storageQuota?.disabled)"
                          @click="openPromoteModal(item)"
                        >
                          转存为长期资产
                        </button>
                      </div>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>
        </div>
      </template>
    </div>

    <!-- Share Personal Asset To Team Modal -->
    <BaseDialog
      :show="!!shareTarget"
      title="个人资产共享给团队"
      width="normal"
      @close="shareTarget = null"
    >
      <div v-if="shareTarget" class="space-y-4">
        <div class="rounded-xl bg-gray-50 p-3.5 text-xs text-gray-600 dark:bg-dark-900/60 dark:text-gray-300">
          <p class="font-semibold text-gray-900 dark:text-white">{{ shareTarget.name }}</p>
          <p class="mt-1 leading-5">
            开启共享后，目标团队的活跃成员可在工作台、画布或 CLI 中直接调用此资产（<strong>只读调用</strong>，不可修改或删除原资产）；资产归属仍保留在您的个人空间，不占团队配额。若您取消共享或退出该团队，权限将立即收回；团队外用户始终无法访问。
          </p>
        </div>

        <div v-if="shareableTeams.length === 0" class="rounded-xl border border-dashed border-gray-200 p-6 text-center text-xs text-gray-400 dark:border-dark-700">
          您当前尚未加入任何活跃团队，资产默认仅本人私密可用。
        </div>
        <div v-else class="space-y-2">
          <div
            v-for="team in shareableTeams"
            :key="team.team_id"
            class="flex items-center justify-between gap-3 rounded-xl border border-gray-200/80 px-3.5 py-2.5 dark:border-dark-700"
          >
            <div class="min-w-0">
              <div class="truncate text-xs font-semibold text-gray-900 dark:text-white">{{ team.team_name }}</div>
              <div class="text-[11px] text-gray-400">
                团队 #{{ team.team_id }} · {{ isSharedWithTeam(shareTarget, team.team_id) ? '已授权该团队成员调用' : '未共享' }}
              </div>
            </div>
            <button
              type="button"
              :data-test="`toggle-share-team-${team.team_id}`"
              class="btn btn-xs"
              :class="isSharedWithTeam(shareTarget, team.team_id) ? 'btn-secondary' : 'btn-primary'"
              :disabled="busyShareTeamId === team.team_id"
              @click="toggleShare(shareTarget, team.team_id)"
            >
              {{
                busyShareTeamId === team.team_id
                  ? '处理中…'
                  : isSharedWithTeam(shareTarget, team.team_id)
                    ? '取消共享'
                    : '共享给此团队'
              }}
            </button>
          </div>
        </div>
      </div>
      <template #footer>
        <button type="button" class="btn btn-secondary" @click="shareTarget = null">完成</button>
      </template>
    </BaseDialog>

    <!-- Create Personal Digital Asset Modal -->
    <BaseDialog :show="showCreateModal" title="新建个人数字资产档案" width="normal" @close="showCreateModal = false">
      <form id="personal-asset-create-form" class="space-y-4" @submit.prevent="submitCreate">
        <div>
          <label class="input-label">资产类型</label>
          <select v-model="createForm.asset_type" data-test="create-asset-type-select" class="input mt-1 w-full">
            <option value="character_card">IP 角色卡（外观锚点 / 三视图 / 声纹 / 底片统一绑定）</option>
            <option value="character_turnaround">角色三视图（正面/侧面/背面一致性参考）</option>
            <option value="digital_human_plate">数字人底片（口播底片视频/人像底图）</option>
            <option value="audio_asset">长期音频资产（TTS 固定旁白 / BGM 背景音乐）</option>
            <option value="reference_media">长期参考图/视频（商品/场景/风格固定参考）</option>
          </select>
          <p class="mt-1 text-[11px] text-gray-400">
            声纹资产请通过 CLI（<code class="font-mono">ttapi voice clone --scope personal</code>）或 API 创建，创建后会自动出现在本空间。
          </p>
        </div>
        <div>
          <label class="input-label">资产名称</label>
          <input
            v-model.trim="createForm.name"
            data-test="create-asset-name-input"
            type="text"
            maxlength="160"
            required
            class="input mt-1 w-full"
            placeholder="例如：品牌虚拟主播-小夏（标准三视图）"
          />
        </div>
        <div>
          <label class="input-label">用途与设定说明（选填）</label>
          <textarea
            v-model.trim="createForm.description"
            rows="3"
            maxlength="2000"
            class="input mt-1 w-full"
            placeholder="记录角色风格、服装细节、出镜规范或适用镜头说明"
          />
        </div>
        <div>
          <label class="input-label">标签（逗号分隔，选填）</label>
          <input
            v-model.trim="createForm.tagsText"
            type="text"
            class="input mt-1 w-full"
            placeholder="例如：女主播, 科技感, 竖屏口播"
          />
        </div>
        <div class="rounded-xl bg-gray-50 p-3 text-[11px] text-gray-500 dark:bg-dark-900/60 dark:text-gray-400">
          <div class="font-medium text-gray-700 dark:text-gray-200">预置槽位结构：</div>
          <ul class="mt-1 list-disc space-y-0.5 pl-4">
            <li v-for="slot in slotsForType(createForm.asset_type)" :key="slot.slot">
              <strong>{{ slot.label }}</strong>（<code class="font-mono">{{ slot.slot }}</code>）：{{ slot.description }}
            </li>
          </ul>
        </div>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="showCreateModal = false">取消</button>
          <button
            type="submit"
            form="personal-asset-create-form"
            class="btn btn-primary"
            data-test="submit-create-personal-asset-btn"
            :disabled="submittingCreate"
          >
            {{ submittingCreate ? '创建中…' : '创建到个人空间' }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- Edit Digital Asset Modal -->
    <BaseDialog :show="!!editTarget" title="编辑个人数字资产" width="normal" @close="editTarget = null">
      <form v-if="editTarget" id="personal-asset-edit-form" class="space-y-4" @submit.prevent="submitEdit">
        <div>
          <label class="input-label">资产名称</label>
          <input v-model.trim="editForm.name" type="text" maxlength="160" required class="input mt-1 w-full" />
        </div>
        <div>
          <label class="input-label">说明</label>
          <textarea v-model.trim="editForm.description" rows="3" maxlength="2000" class="input mt-1 w-full" />
        </div>
        <div>
          <label class="input-label">标签（逗号分隔）</label>
          <input v-model.trim="editForm.tagsText" type="text" class="input mt-1 w-full" />
        </div>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="editTarget = null">取消</button>
          <button type="submit" form="personal-asset-edit-form" class="btn btn-primary" :disabled="submittingEdit">
            {{ submittingEdit ? '保存中…' : '保存' }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- Confirm Delete Modal -->
    <BaseDialog :show="!!deleteTarget" title="删除个人数字资产" width="normal" @close="deleteTarget = null">
      <div v-if="deleteTarget" class="space-y-2 text-sm text-gray-700 dark:text-gray-200">
        <p>确认删除个人数字资产 <strong>{{ deleteTarget.name || deleteTarget.id }}</strong>？</p>
        <p class="text-xs text-gray-500 dark:text-gray-400">
          删除后，已授予任何团队的共享调用权限会立即自动收回；若为声纹资产，将同步清理上游槽位并释放您的个人声纹配额。
        </p>
      </div>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="deleteTarget = null">取消</button>
          <button
            type="button"
            class="btn bg-red-600 text-white hover:bg-red-700"
            :disabled="deleting"
            @click="confirmDelete"
          >
            {{ deleting ? '删除中…' : '确认删除' }}
          </button>
        </div>
      </template>
    </BaseDialog>
    <!-- Promote Ephemeral Cloud Media To Persistent Asset Modal -->
    <BaseDialog :show="!!promoteTarget" title="转存为长期数字资产（服务端直拷）" width="normal" @close="promoteTarget = null">
      <form v-if="promoteTarget" id="promote-ephemeral-form" class="space-y-4" @submit.prevent="submitPromote">
        <div class="rounded-xl bg-sky-50/70 p-3 text-xs text-sky-900 dark:bg-sky-500/10 dark:text-sky-200">
          将从私有对象存储直接复制 <strong>{{ promoteTarget.title || promoteTarget.source_id }}</strong>（{{ formatStorageBytes(promoteTarget.byte_size) }}）到长期数字资产空间，无需重新上传；转存后不受临时云盘 {{ ephemeralView?.retention_days ?? storageQuota?.retention_days ?? 7 }} 天自动清理影响。
        </div>
        <div v-if="promotableExistingAssets.length > 0">
          <label class="input-label">保存方式</label>
          <select v-model="promoteForm.target_asset_id" data-test="promote-existing-asset-select" class="input mt-1 w-full">
            <option value="">新建一条长期资产（占用 1 个长期件数）</option>
            <option
              v-for="existing in promotableExistingAssets"
              :key="existing.id"
              :value="existing.id"
            >
              追加槽位到已有资产：{{ existing.name }}（{{ assetTypeLabel(existing.asset_type) }} · 不占新件数）
            </option>
          </select>
        </div>
        <template v-if="!promoteForm.target_asset_id">
          <div>
            <label class="input-label">保存至空间</label>
            <select v-model="promoteForm.target_space" class="input mt-1 w-full">
              <option value="personal">个人空间（默认仅本人可用，可按需共享给团队）</option>
              <option
                v-for="team in shareableTeams"
                :key="team.team_id"
                :value="`team:${team.team_id}`"
              >
                团队空间：{{ team.team_name }}（需团队管理权限）
              </option>
            </select>
          </div>
          <div>
            <label class="input-label">目标长期资产类型</label>
            <select v-model="promoteForm.target_asset_type" data-test="promote-asset-type-select" class="input mt-1 w-full">
              <option value="digital_human_plate">数字人底片</option>
              <option value="character_turnaround">角色三视图</option>
              <option value="reference_media">长期参考图/视频</option>
              <option value="audio_asset">长期音频资产（TTS / BGM）</option>
            </select>
          </div>
        </template>
        <div v-if="promoteSlotOptions.length > 0">
          <label class="input-label">目标槽位（选填，默认自动匹配）</label>
          <select v-model="promoteForm.slot" data-test="promote-slot-select" class="input mt-1 w-full">
            <option value="">自动匹配推荐槽位</option>
            <option v-for="s in promoteSlotOptions" :key="s.slot" :value="s.slot">
              {{ s.label }}（{{ s.slot }}）
            </option>
          </select>
        </div>
        <div>
          <label class="input-label">{{ promoteForm.target_asset_id ? '槽位备注名称' : '资产名称' }}</label>
          <input
            v-model.trim="promoteForm.name"
            data-test="promote-asset-name-input"
            type="text"
            maxlength="160"
            required
            class="input mt-1 w-full"
          />
        </div>
        <div>
          <label class="input-label">用途说明（选填）</label>
          <textarea v-model.trim="promoteForm.description" rows="2" maxlength="2000" class="input mt-1 w-full" />
        </div>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="promoteTarget = null">取消</button>
          <button
            type="submit"
            form="promote-ephemeral-form"
            class="btn btn-primary"
            data-test="submit-promote-ephemeral-btn"
            :disabled="submittingPromote"
          >
            {{ submittingPromote ? '转存中…' : '确认转存为长期资产' }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <DigitalAssetFilesModal
      :asset="filesTarget"
      :slots="filesTarget ? slotsForType(filesTarget.asset_type) : []"
      :can-upload="!storageQuota?.disabled"
      :storage-quota="storageQuota"
      @close="filesTarget = null"
      @changed="loadAssets"
    />

    <!-- Slide-Over IP Character Card Studio Drawer -->
    <CharacterCardDrawer
      :open="characterDrawerOpen"
      :bundle="activeCharacterBundle"
      :shareable-teams="shareableTeams"
      :storage-enabled="storageQuota?.storage_enabled !== false"
      @close="characterDrawerOpen = false"
      @saved="onCharacterSaved"
      @deleted="onCharacterDeleted"
      @launch="launchCharacterToWorkbench"
    />
    <GalleryPublishModal
      v-if="galleryPublishSource"
      :open="true"
      :source="galleryPublishSource"
      @close="galleryPublishSource = null"
    />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import '@/styles/studio-workbench.css'
import { useAuthStore } from '@/stores/auth'
import { assetQuota, studioSessionGeneration } from '@/features/studio-ui/sessionCache'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import DigitalAssetFilesModal from '@/components/digital-assets/DigitalAssetFilesModal.vue'
import DigitalAssetThumbnail from '@/components/digital-assets/DigitalAssetThumbnail.vue'
import CharacterCastStudio from '@/features/character-cards/CharacterCastStudio.vue'
import CharacterCardDrawer from '@/features/character-cards/CharacterCardDrawer.vue'
import GalleryPublishModal from '@/features/gallery/GalleryPublishModal.vue'
import type { GalleryPublishSource } from '@/api/gallery'
import { saveCharacterWorkbenchHandoff, type CharacterHandoffTarget } from '@/features/character-cards/handoff'
import '@/features/character-cards/characterStudio.css'
import { buildAssetReferenceURI, digitalAssetAPI, formatStorageBytes, formatStorageMB } from '@/api/digitalAsset'
import { teamAPI } from '@/api/team'
import { useAppStore } from '@/stores/app'
import type {
  CharacterCardBundle,
  DigitalAsset,
  DigitalAssetSlotSpec,
  DigitalAssetStorageQuota,
  DigitalAssetType,
  DigitalAssetTypeDescriptor,
  EphemeralCloudMediaItem,
  EphemeralCloudMediaView,
  ShareableTeamOption,
} from '@/types/digitalAsset'
import { extractTeamErrorMessage, formatDateTime } from '@/features/team-workspace/utils'

const appStore = useAppStore()
const route = useRoute()
const router = useRouter()

const spaceTier = ref<'characters' | 'persistent' | 'ephemeral'>('persistent')
const galleryPublishSource = ref<GalleryPublishSource | null>(null)

function canPublishAssetToGallery(asset: DigitalAsset): boolean {
  if (asset.owner_space !== 'personal' || asset.status !== 'ready') return false
  const promotedFrom = typeof asset.spec?.promoted_from === 'string' ? asset.spec.promoted_from : ''
  if (promotedFrom !== 'video_studio' && promotedFrom !== 'batch_image') return false
  const firstMime = asset.items?.[0]?.mime_type || ''
  return firstMime.startsWith('video/') || firstMime.startsWith('image/')
}

function openPublishAssetGallery(asset: DigitalAsset) {
  if (!canPublishAssetToGallery(asset)) return
  const firstMime = asset.items?.[0]?.mime_type || ''
  const isImage = firstMime.startsWith('image/')
  galleryPublishSource.value = {
    sourceType: 'digital_asset',
    sourceId: asset.id,
    mediaType: isImage ? 'image' : 'video',
    defaultTitle: asset.name || '我的作品',
    defaultChannel: isImage ? 'image' : 'video',
  }
}

function openPublishEphemeralGallery(item: EphemeralCloudMediaItem) {
  if (item.source_kind === 'video_studio') {
    galleryPublishSource.value = {
      sourceType: 'video_job',
      sourceId: item.source_id,
      mediaType: 'video',
      defaultTitle: item.title || '视频作品',
      defaultChannel: 'video',
    }
    return
  }
  if (item.source_kind === 'batch_image') {
    const sourceId = item.source_item_id ? `${item.source_id}:${item.source_item_id}:0` : item.source_id
    galleryPublishSource.value = {
      sourceType: 'image_job',
      sourceId,
      mediaType: 'image',
      defaultTitle: item.title || '生图作品',
      defaultChannel: 'image',
    }
  }
}

const loading = ref(true)
const activeType = ref<DigitalAssetType | ''>('')
const searchQuery = ref('')
const items = ref<DigitalAsset[]>([])
const shareableTeams = ref<ShareableTeamOption[]>([])
const typeRegistry = ref<DigitalAssetTypeDescriptor[]>([])
const auth = useAuthStore()
const storageQuota = ref<DigitalAssetStorageQuota | null>(assetQuota.read(auth.user?.id))
let listRequest = 0
onBeforeUnmount(() => { listRequest++ })
watch(() => auth.user?.id, owner => {
  storageQuota.value = assetQuota.read(owner)
  items.value = []
  if (owner) void loadAssets()
}, { flush: 'sync' })
const filesTarget = ref<DigitalAsset | null>(null)
const typeCounts = ref<Record<DigitalAssetType, number>>({
  character_card: 0,
  voice: 0,
  character_turnaround: 0,
  digital_human_plate: 0,
  audio_asset: 0,
  reference_media: 0,
})
const copiedId = ref('')

const loadingCharacters = ref(false)
const characters = ref<CharacterCardBundle[]>([])
const characterDrawerOpen = ref(false)
const activeCharacterBundle = ref<CharacterCardBundle | null>(null)

const loadingEphemeral = ref(false)
const ephemeralKind = ref('')
const ephemeralView = ref<EphemeralCloudMediaView | null>(null)
const promoteTarget = ref<EphemeralCloudMediaItem | null>(null)
const submittingPromote = ref(false)
const promoteForm = reactive({
  target_asset_id: '',
  target_space: 'personal',
  target_asset_type: 'reference_media' as Exclude<DigitalAssetType, 'voice'>,
  slot: '',
  name: '',
  description: '',
})

const promotableExistingAssets = computed(() =>
  items.value.filter((a) => a.asset_type !== 'voice' && a.can_manage)
)

const promoteSlotOptions = computed(() => {
  if (promoteForm.target_asset_id) {
    const existing = items.value.find((a) => a.id === promoteForm.target_asset_id)
    if (existing) return slotsForType(existing.asset_type)
  }
  return slotsForType(promoteForm.target_asset_type)
})

const storageUsedPercent = computed(() => {
  const q = storageQuota.value
  if (!q || !q.quota_bytes || q.quota_bytes <= 0) return 0
  return Math.min(100, Math.round((q.used_bytes / q.quota_bytes) * 100))
})

const persistentCountDisplay = computed(() => storageQuota.value?.persistent_count ?? totalCount.value)
const maxPersistentDisplay = computed(() => storageQuota.value?.max_persistent_assets ?? 0)
const persistentCountPercent = computed(() => {
  const max = maxPersistentDisplay.value
  if (max <= 0) return persistentCountDisplay.value > 0 ? 100 : 0
  return Math.min(100, Math.round((persistentCountDisplay.value / max) * 100))
})

const defaultTypeRegistry: DigitalAssetTypeDescriptor[] = [
  {
    type: 'character_card',
    label: 'IP 角色卡',
    short_label: '角色卡',
    description: '统一绑定定妆照、三视图、数字人底片与专属声纹，全站工作台一键 @角色 召唤。',
    supports_direct_create: true,
    supports_team_share: true,
    pipeline_status: 'active',
    slots: [
      { slot: 'portrait', label: '主定妆照', required: false, accept_mime: 'image/*', description: '角色选角封面与主面部锚点' },
      { slot: 'front', label: '正面设定图', required: false, accept_mime: 'image/*', description: '标准正面设定图' },
      { slot: 'side', label: '侧面设定图', required: false, accept_mime: 'image/*', description: '侧面轮廓细节参考图' },
      { slot: 'back', label: '背面设定图', required: false, accept_mime: 'image/*', description: '背面服饰参考图' },
      { slot: 'sheet', label: '三视图合集板', required: false, accept_mime: 'image/*', description: '完整角色三视图设定板' },
      { slot: 'plate_video', label: '数字人底片视频', required: false, accept_mime: 'video/*', description: '口播数字人驱动底片视频' },
    ],
  },
  {
    type: 'voice',
    label: '声纹资产',
    short_label: '声纹',
    description: '自定义克隆人声，可用于 TTS 旁白、角色对白与数字人驱动配音。',
    supports_direct_create: false,
    supports_team_share: true,
    pipeline_status: 'active',
    slots: [{ slot: 'reference_audio', label: '参考音频样本', required: false, accept_mime: 'audio/*', description: '原始干声样本' }],
  },
  {
    type: 'character_turnaround',
    label: '角色三视图',
    short_label: '三视图',
    description: '多角度角色设定图（正面/侧面/背面），用于生图与视频工作流保持角色一致性。',
    supports_direct_create: true,
    supports_team_share: true,
    pipeline_status: 'active',
    slots: [
      { slot: 'front', label: '正面视图', required: true, accept_mime: 'image/*', description: '角色正面标准设定图' },
      { slot: 'side', label: '侧面视图', required: false, accept_mime: 'image/*', description: '角色侧面细节参考图' },
      { slot: 'back', label: '背面视图', required: false, accept_mime: 'image/*', description: '角色背面服饰参考图' },
      { slot: 'sheet', label: '三视图合集板', required: false, accept_mime: 'image/*', description: '完整角色三视图设定板' },
    ],
  },
  {
    type: 'digital_human_plate',
    label: '数字人底片',
    short_label: '数字人底片',
    description: '口播/主播视频底片或高精人像底图，可免上传直调生成数字人视频。',
    supports_direct_create: true,
    supports_team_share: true,
    pipeline_status: 'active',
    slots: [
      { slot: 'plate_video', label: '底片视频', required: false, accept_mime: 'video/*', description: '正脸出镜数字人底片视频' },
      { slot: 'portrait_image', label: '人像底片图', required: false, accept_mime: 'image/*', description: 'Talking-Photo 高清人像底图' },
      { slot: 'cover_frame', label: '封面帧', required: false, accept_mime: 'image/*', description: '列表展示封面静帧' },
    ],
  },
  {
    type: 'audio_asset',
    label: '音频资产 (TTS/BGM)',
    short_label: '音频',
    description: '需要长期复用的固定 TTS 口播音频、品牌片头音乐或常用 BGM 音轨。',
    supports_direct_create: true,
    supports_team_share: true,
    pipeline_status: 'active',
    slots: [
      { slot: 'audio_file', label: '音频文件', required: true, accept_mime: 'audio/*', description: 'MP3/WAV/M4A/OGG/FLAC 音频主文件' },
    ],
  },
  {
    type: 'reference_media',
    label: '长期参考素材',
    short_label: '参考素材',
    description: '长期保存的商品白底图、场景/风格参考图或万能镜头参考视频。',
    supports_direct_create: true,
    supports_team_share: true,
    pipeline_status: 'active',
    slots: [
      { slot: 'reference_image', label: '参考图', required: false, accept_mime: 'image/*', description: '品牌/商品/风格固定参考图' },
      { slot: 'reference_video', label: '参考视频', required: false, accept_mime: 'video/*', description: '运镜或动作参考短视频' },
    ],
  },
]

const typeCards = computed(() => (typeRegistry.value.length > 0 ? typeRegistry.value : defaultTypeRegistry))

const totalCount = computed(
  () =>
    (typeCounts.value.character_card ?? 0) +
    (typeCounts.value.voice ?? 0) +
    (typeCounts.value.character_turnaround ?? 0) +
    (typeCounts.value.digital_human_plate ?? 0) +
    (typeCounts.value.audio_asset ?? 0) +
    (typeCounts.value.reference_media ?? 0)
)

const filterTabs = computed<Array<{ value: DigitalAssetType | ''; label: string; count: number }>>(() => [
  { value: '', label: '全部资产', count: totalCount.value },
  { value: 'character_card', label: 'IP 角色卡', count: typeCounts.value.character_card ?? 0 },
  { value: 'voice', label: '声纹', count: typeCounts.value.voice ?? 0 },
  { value: 'character_turnaround', label: '三视图', count: typeCounts.value.character_turnaround ?? 0 },
  { value: 'digital_human_plate', label: '数字人底片', count: typeCounts.value.digital_human_plate ?? 0 },
  { value: 'audio_asset', label: '长期音频', count: typeCounts.value.audio_asset ?? 0 },
  { value: 'reference_media', label: '参考图/视频', count: typeCounts.value.reference_media ?? 0 },
])

const ephemeralKindTabs = computed(() => {
  const counts = ephemeralView.value?.counts || {}
  const all =
    (counts.image || 0) +
    (counts.video || 0) +
    (counts.tts || 0) +
    (counts.bgm || 0) +
    (counts.audio_upload || 0)
  return [
    { value: '', label: '全部临时作品', count: all },
    { value: 'image', label: '生图批次', count: counts.image || 0 },
    { value: 'video', label: '生视频', count: counts.video || 0 },
    { value: 'tts', label: 'TTS 配音', count: counts.tts || 0 },
    { value: 'bgm', label: 'BGM 配乐', count: counts.bgm || 0 },
  ]
})

const shareTarget = ref<DigitalAsset | null>(null)
const busyShareTeamId = ref(0)

const showCreateModal = ref(false)
const submittingCreate = ref(false)
const createForm = reactive({
  asset_type: 'character_turnaround' as Exclude<DigitalAssetType, 'voice'>,
  name: '',
  description: '',
  tagsText: '',
})

const editTarget = ref<DigitalAsset | null>(null)
const submittingEdit = ref(false)
const editForm = reactive({
  name: '',
  description: '',
  tagsText: '',
})

const deleteTarget = ref<DigitalAsset | null>(null)
const deleting = ref(false)

async function loadAssets() {
  const request = ++listRequest
  const owner = auth.user?.id
  const session = studioSessionGeneration()
  const current = () => request === listRequest && owner === auth.user?.id && session === studioSessionGeneration()
  loading.value = true
  try {
    const view = await digitalAssetAPI.listPersonal({
      type: activeType.value || undefined,
      q: searchQuery.value || undefined,
    })
    if (!current()) return
    items.value = view.items
    shareableTeams.value = view.shareable_teams
    storageQuota.value = view.storage_quota ?? null
    assetQuota.write(owner, storageQuota.value)
    if (view.types.length > 0) {
      typeRegistry.value = view.types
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
    if (shareTarget.value) {
      shareTarget.value = items.value.find((i) => i.id === shareTarget.value?.id) ?? shareTarget.value
    }
    if (filesTarget.value) {
      filesTarget.value = items.value.find((i) => i.id === filesTarget.value?.id) ?? null
    }
  } catch (err) {
    if (current()) appStore.showError(extractTeamErrorMessage(err))
  } finally {
    if (current()) loading.value = false
  }
}

async function loadCharacters() {
  if (typeof digitalAssetAPI.listCharacters !== 'function') return
  loadingCharacters.value = true
  try {
    characters.value = await digitalAssetAPI.listCharacters({ limit: 80 })
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    loadingCharacters.value = false
  }
}

function openCharacterDrawer(bundle: CharacterCardBundle | null) {
  activeCharacterBundle.value = bundle
  characterDrawerOpen.value = true
}

function onCharacterSaved(bundle: CharacterCardBundle) {
  activeCharacterBundle.value = bundle
  const idx = characters.value.findIndex((c) => c.asset.id === bundle.asset.id)
  if (idx >= 0) {
    characters.value.splice(idx, 1, bundle)
  } else {
    characters.value.unshift(bundle)
  }
  appStore.showSuccess('角色卡档案已保存')
  void loadAssets()
}

function onCharacterDeleted(assetId: string) {
  characters.value = characters.value.filter((c) => c.asset.id !== assetId)
  characterDrawerOpen.value = false
  activeCharacterBundle.value = null
  appStore.showSuccess('角色卡已删除')
  void loadAssets()
}

function launchCharacterToWorkbench(target: CharacterHandoffTarget, bundle: CharacterCardBundle) {
  saveCharacterWorkbenchHandoff(target, bundle)
  characterDrawerOpen.value = false
  if (target === 'image' || target === 'image_turnaround') {
    void router?.push('/image-studio')
  } else if (target === 'video') {
    void router?.push('/video-studio')
  } else if (target === 'digital_human') {
    void router?.push({ path: '/video-studio', query: { mode: 'digital_human' } })
  } else if (target === 'audio_tts') {
    void router?.push({
      path: '/audio-studio',
      query: {
        tab: 'tts',
        ...(bundle.voice?.accessible && bundle.voice.voice_id ? { voice: bundle.voice.voice_id } : {}),
      },
    })
  }
}

function refreshCurrentTier() {
  if (spaceTier.value === 'ephemeral') {
    void loadEphemeral()
  } else if (spaceTier.value === 'characters') {
    void Promise.all([loadCharacters(), loadAssets()])
  } else {
    void loadAssets()
  }
}

function selectType(t: DigitalAssetType | '') {
  activeType.value = t
  void loadAssets()
}

function switchSpaceTier(tier: 'characters' | 'persistent' | 'ephemeral') {
  spaceTier.value = tier
  if (tier === 'ephemeral' && !ephemeralView.value) {
    void loadEphemeral()
  } else if (tier === 'characters' && characters.value.length === 0) {
    void loadCharacters()
  }
}

async function loadEphemeral() {
  if (typeof digitalAssetAPI.listEphemeral !== 'function') return
  loadingEphemeral.value = true
  try {
    ephemeralView.value = await digitalAssetAPI.listEphemeral({
      kind: ephemeralKind.value || undefined,
      limit: 60,
    })
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    loadingEphemeral.value = false
  }
}

function selectEphemeralKind(kind: string) {
  ephemeralKind.value = kind
  void loadEphemeral()
}

function openPromoteModal(item: EphemeralCloudMediaItem) {
  promoteTarget.value = item
  promoteForm.target_asset_id = ''
  promoteForm.target_space = 'personal'
  promoteForm.slot = ''
  promoteForm.name = (item.title || item.source_id).slice(0, 120)
  promoteForm.description = ''
  if (item.source_kind === 'canvas_audio') {
    promoteForm.target_asset_type = 'audio_asset'
  } else if (item.source_kind === 'video_studio') {
    promoteForm.target_asset_type = 'digital_human_plate'
  } else if (item.source_kind === 'batch_image') {
    promoteForm.target_asset_type = 'character_turnaround'
  } else {
    promoteForm.target_asset_type = 'reference_media'
  }
}

async function submitPromote() {
  const target = promoteTarget.value
  if (!target || typeof digitalAssetAPI.promoteEphemeral !== 'function') return
  submittingPromote.value = true
  try {
    let targetSpace: 'personal' | 'team' = 'personal'
    let teamId: number | undefined
    if (promoteForm.target_space.startsWith('team:')) {
      targetSpace = 'team'
      teamId = Number(promoteForm.target_space.slice('team:'.length))
    }
    const payload: Parameters<typeof digitalAssetAPI.promoteEphemeral>[0] = {
      source_kind: target.source_kind as 'batch_image' | 'video_studio' | 'canvas_audio',
      source_id: target.source_id,
      target_asset_type: promoteForm.target_asset_type,
      name: promoteForm.name,
      description: promoteForm.description,
      target_space: targetSpace,
      team_id: teamId,
    }
    if (target.source_item_id) payload.item_id = target.source_item_id
    if (promoteForm.target_asset_id) payload.target_asset_id = promoteForm.target_asset_id
    if (promoteForm.slot) payload.slot = promoteForm.slot
    await digitalAssetAPI.promoteEphemeral(payload)
    appStore.showSuccess(
      promoteForm.target_asset_id ? '已追加到所选长期资产槽位（不占新件数）' : '已转存为长期数字资产（服务端直拷完成）'
    )
    promoteTarget.value = null
    spaceTier.value = 'persistent'
    await loadAssets()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    submittingPromote.value = false
  }
}

function primaryAssetRefURI(asset: DigitalAsset): string {
  if (asset.asset_type === 'voice') return ''
  const firstSlot = asset.items?.[0]?.slot
  if (!firstSlot) return ''
  return buildAssetReferenceURI(asset.id, firstSlot)
}

function ephemeralKindLabel(kind: string): string {
  switch (kind) {
    case 'image':
      return '生图'
    case 'video':
      return '生视频'
    case 'tts':
      return 'TTS 配音'
    case 'bgm':
      return 'BGM 配乐'
    case 'audio_upload':
      return '上传音频'
    default:
      return kind
  }
}

function ephemeralKindBadgeClass(kind: string): string {
  switch (kind) {
    case 'image':
      return 'bg-amber-500/12 text-amber-700 dark:text-amber-300'
    case 'video':
      return 'bg-fuchsia-500/12 text-fuchsia-700 dark:text-fuchsia-300'
    case 'tts':
      return 'bg-sky-500/12 text-sky-700 dark:text-sky-300'
    case 'bgm':
      return 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
    default:
      return 'bg-gray-100 text-gray-600 dark:bg-white/[0.08] dark:text-gray-300'
  }
}

function formatExpiryCountdown(expiresAt?: string | null): string {
  if (!expiresAt) return '按策略自动清理'
  const ms = new Date(expiresAt).getTime() - Date.now()
  if (!Number.isFinite(ms)) return '按策略自动清理'
  if (ms <= 0) return '即将清理'
  const hours = Math.ceil(ms / (3600 * 1000))
  if (hours < 24) return `约 ${hours} 小时后清理`
  return `剩余约 ${Math.ceil(hours / 24)} 天`
}

function displayAssetID(asset: DigitalAsset): string {
  if (asset.asset_type === 'voice' && asset.source_ref_id) {
    return asset.source_ref_id
  }
  return asset.id
}

function slotsForType(t: DigitalAssetType): DigitalAssetSlotSpec[] {
  return typeCards.value.find((d) => d.type === t)?.slots ?? []
}

function hasSlot(asset: DigitalAsset, slot: string): boolean {
  return Boolean(asset.items?.some((it) => it.slot === slot))
}

function isSharedWithTeam(asset: DigitalAsset, teamId: number): boolean {
  return Boolean(asset.shares?.some((s) => s.team_id === teamId))
}

function openShareModal(asset: DigitalAsset) {
  shareTarget.value = asset
}

async function toggleShare(asset: DigitalAsset, teamId: number) {
  busyShareTeamId.value = teamId
  const alreadyShared = isSharedWithTeam(asset, teamId)
  try {
    if (alreadyShared) {
      await digitalAssetAPI.unshareFromTeam(asset.id, teamId)
      appStore.showSuccess('已取消该团队对此个人资产的调用共享')
    } else {
      await digitalAssetAPI.shareToTeam(asset.id, teamId)
      appStore.showSuccess('已共享给所选团队（团队成员可只读调用，归属仍保留在您的个人空间）')
    }
    await loadAssets()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    busyShareTeamId.value = 0
  }
}

function openCreateModal() {
  if (activeType.value === 'character_card') {
    openCharacterDrawer(null)
    return
  }
  if (
    activeType.value === 'digital_human_plate' ||
    activeType.value === 'audio_asset' ||
    activeType.value === 'reference_media'
  ) {
    createForm.asset_type = activeType.value
  } else {
    createForm.asset_type = 'character_turnaround'
  }
  createForm.name = ''
  createForm.description = ''
  createForm.tagsText = ''
  showCreateModal.value = true
}

function parseTags(raw: string): string[] {
  return raw
    .split(/[,，\s]+/)
    .map((s) => s.trim())
    .filter(Boolean)
}

async function submitCreate() {
  submittingCreate.value = true
  try {
    await digitalAssetAPI.createPersonal({
      asset_type: createForm.asset_type,
      name: createForm.name,
      description: createForm.description,
      tags: parseTags(createForm.tagsText),
    })
    appStore.showSuccess('已创建个人数字资产档案')
    showCreateModal.value = false
    await loadAssets()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    submittingCreate.value = false
  }
}

function openEditModal(asset: DigitalAsset) {
  if (asset.asset_type === 'character_card') {
    const cached = characters.value.find((c) => c.asset.id === asset.id)
    if (cached) {
      openCharacterDrawer(cached)
      return
    }
    if (typeof digitalAssetAPI.getCharacterBundle === 'function') {
      void digitalAssetAPI
        .getCharacterBundle(asset.id)
        .then((bundle) => openCharacterDrawer(bundle))
        .catch(() => {
          editTarget.value = asset
          editForm.name = asset.name || ''
          editForm.description = asset.description || ''
          editForm.tagsText = (asset.tags || []).join(', ')
        })
      return
    }
  }
  editTarget.value = asset
  editForm.name = asset.name || ''
  editForm.description = asset.description || ''
  editForm.tagsText = (asset.tags || []).join(', ')
}

async function submitEdit() {
  if (!editTarget.value) return
  submittingEdit.value = true
  try {
    await digitalAssetAPI.updateAsset(editTarget.value.id, {
      name: editForm.name,
      description: editForm.description,
      tags: parseTags(editForm.tagsText),
    })
    appStore.showSuccess('资产信息已更新')
    editTarget.value = null
    await loadAssets()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    submittingEdit.value = false
  }
}

async function confirmDelete() {
  const target = deleteTarget.value
  if (!target) return
  deleting.value = true
  try {
    if (target.source_kind === 'custom_voice' && target.source_ref_id) {
      await teamAPI.deleteUserCustomVoice(target.source_ref_id)
    } else {
      await digitalAssetAPI.deleteAsset(target.id)
    }
    appStore.showSuccess('已删除该个人数字资产')
    deleteTarget.value = null
    await loadAssets()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    deleting.value = false
  }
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

function assetTypeBadgeClass(t: DigitalAssetType): string {
  switch (t) {
    case 'character_card':
      return 'bg-teal-500/14 text-teal-700 dark:text-teal-300'
    case 'voice':
      return 'bg-sky-500/12 text-sky-700 dark:text-sky-300'
    case 'character_turnaround':
      return 'bg-amber-500/12 text-amber-700 dark:text-amber-300'
    case 'digital_human_plate':
      return 'bg-fuchsia-500/12 text-fuchsia-700 dark:text-fuchsia-300'
    case 'audio_asset':
      return 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
    case 'reference_media':
      return 'bg-indigo-500/12 text-indigo-700 dark:text-indigo-300'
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
    case 'disabled_locally':
      return '待清理'
    case 'failed':
      return '失败'
    default:
      return status
  }
}

function statusBadgeClass(status: string): string {
  if (status === 'ready') return 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300'
  if (status === 'draft') return 'bg-gray-100 text-gray-600 dark:bg-white/[0.08] dark:text-gray-300'
  if (status === 'failed') return 'bg-rose-500/12 text-rose-600 dark:text-rose-400'
  return 'bg-amber-500/12 text-amber-700 dark:text-amber-300'
}

onMounted(() => {
  const tab = String(route?.query?.tab || '').toLowerCase()
  if (tab === 'characters' || tab === 'cast') {
    spaceTier.value = 'characters'
  } else if (tab === 'ephemeral') {
    spaceTier.value = 'ephemeral'
    void loadEphemeral()
  }
  void loadAssets()
  void loadCharacters()
})
</script>
