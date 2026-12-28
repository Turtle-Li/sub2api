<template>
  <Transition name="cc-panel">
  <section
    v-if="open"
    class="cc-director-dock"
    :class="{ 'is-running': director.isRunning.value, 'cc-production': isBreakdown }"
    role="dialog"
    aria-modal="false"
    aria-label="画布 AI 分镜导演与助手"
    @keydown.esc.stop.prevent="emit('close')"
  >
    <header class="cc-dir-head">
      <div class="cc-dir-brand">
        <span class="cc-dir-spark" aria-hidden="true">
          <svg viewBox="0 0 16 16" width="14" height="14" fill="currentColor">
            <path d="M8 1.2 9.7 6.3 14.8 8 9.7 9.7 8 14.8 6.3 9.7 1.2 8 6.3 6.3Z" />
          </svg>
        </span>
        <strong>AI 导演</strong>
      </div>

      <div class="cc-dir-head-right">
        <CanvasDirectorModelPicker
          v-if="director.modelGroups.value.length"
          :groups="director.modelGroups.value"
          :selected="director.selectedModel.value"
          :disabled="director.isRunning.value"
          @select="director.selectModel($event)"
        />
        <span v-else-if="director.loadingCatalog.value" class="cc-dir-chip is-muted">加载模型…</span>

        <button
          type="button"
          class="cc-dir-icon-btn"
          aria-label="收起 AI 导演"
          title="收起 (Esc)"
          @click="emit('close')"
        >
          <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" aria-hidden="true">
            <path d="M4 4l8 8M12 4l-8 8" />
          </svg>
        </button>
      </div>
    </header>

    <div
      class="cc-dir-tabs"
      :class="{ 'is-three': !hasBoardNodes, 'is-four': hasBoardNodes }"
      role="tablist"
      aria-label="AI 模式切换"
    >
      <button
        type="button"
        role="tab"
        class="cc-dir-tab"
        :class="{ 'is-active': director.mode.value === 'storyboard' }"
        :aria-selected="director.mode.value === 'storyboard'"
        :disabled="director.isRunning.value"
        @click="switchMode('storyboard')"
      >
        {{ hasBoardNodes ? '新建分镜' : '一句话分镜' }}
      </button>
      <button
        type="button" role="tab" class="cc-dir-tab"
        :class="{ 'is-active': isBreakdown }" :aria-selected="isBreakdown"
        :disabled="director.isRunning.value" @click="switchMode('script_breakdown')"
      >小说拆解</button>
      <button
        v-if="hasBoardNodes"
        type="button"
        role="tab"
        class="cc-dir-tab"
        :class="{ 'is-active': director.mode.value === 'optimize' }"
        :aria-selected="director.mode.value === 'optimize'"
        :disabled="director.isRunning.value"
        @click="switchMode('optimize')"
      >
        续写与调优
      </button>
      <button
        type="button"
        role="tab"
        class="cc-dir-tab"
        :class="{ 'is-active': director.mode.value === 'assistant' }"
        :aria-selected="director.mode.value === 'assistant'"
        :disabled="director.isRunning.value"
        @click="switchMode('assistant')"
      >
        {{ hasBoardNodes ? '单卡润色' : '润色与问答' }}
      </button>
    </div>

    <div v-if="director.mode.value === 'optimize' && hasBoardNodes" class="cc-dir-context-bar">
      <span class="cc-dir-context-tag">
        <span class="cc-dir-context-dot" />
        <template v-if="activeOptimizeSelectionIds.length > 0">
          已聚焦所选 <b>{{ activeOptimizeSelectionIds.length }} 个节点</b>及上下游
        </template>
        <template v-else>
          已读取当前画布（<b>{{ boardNodes.length }} 个节点</b>）
        </template>
      </span>
      <button
        v-if="activeOptimizeSelectionIds.length > 0"
        type="button"
        class="cc-dir-context-clear"
        aria-label="改为分析整个画布"
        title="改为分析全画布"
        @click="optimizeScopeDetached = true"
      >
        ×
      </button>
    </div>

    <div v-else-if="activeContextNode && !isBreakdown" class="cc-dir-context-bar">
      <span class="cc-dir-context-tag">
        <span class="cc-dir-context-dot" />
        {{ contextPrefix }}：<b>{{ activeContextNode.title || fallbackKindLabel(activeContextNode.kind) }}</b>
      </span>
      <button
        type="button"
        class="cc-dir-context-clear"
        aria-label="取消关联当前节点"
        title="取消关联"
        @click="contextDetached = true"
      >
        ×
      </button>
    </div>

    <div class="cc-dir-body">
      <div v-if="director.catalogError.value" class="cc-dir-alert is-warn" role="alert">
        <span>{{ director.catalogError.value }}</span>
        <button
          type="button"
          class="cc-btn is-sm"
          :disabled="director.loadingCatalog.value"
          @click="director.ensureReady(true)"
        >
          重试
        </button>
      </div>

      <template v-else-if="isBreakdown">
        <div v-if="director.isRunning.value" role="status" class="cc-dir-streaming-placeholder">
          <span class="cc-dir-pulse-dot" />正在拆解人物、场景和剧情… 已生成 {{ director.rawOutput.value.length }} 字
        </div>
        <div v-else-if="director.runError.value" role="alert" class="cc-dir-alert is-error">{{ director.runError.value }}</div>
        <div v-else-if="breakdown" class="cc-script">
          <div class="script-overview">
            <div class="script-line">
              <h3>{{ breakdown.title || '剧本拆解' }}</h3>
              <span class="cc-tag">{{ breakdown.aspect_ratio }}</span>
            </div>
            <p>{{ breakdown.logline }}</p>
            <div v-if="breakdown.style_bible" class="script-style">
              <b>统一风格</b>{{ breakdown.style_bible }}
            </div>
          </div>

          <nav aria-label="拆解结果">
            <button type="button" class="cc-tag has-dot is-cast" @click="jumpTo(castHeading)">角色卡 {{ breakdown.characters.length }}</button>
            <button type="button" class="cc-tag has-dot is-complete" @click="jumpTo(sceneHeading)">场景锚点 {{ breakdown.scenes.length }}</button>
            <button type="button" class="cc-tag has-dot is-locked" @click="jumpTo(episodeHeading)">场次拆分 {{ breakdown.episodes.length }}</button>
          </nav>

          <h4 ref="castHeading" tabindex="-1">角色卡清单</h4>
          <article v-for="c in breakdown.characters" :key="c.handle">
            <div class="script-line">
              <span class="script-avatar" aria-hidden="true">{{ sliceUnicodeCodePoints(c.name, 1) }}</span>
              <div class="script-identity">
                <strong>{{ c.name }}</strong>
                <span class="cc-tag is-cast">@{{ c.handle }}</span>
              </div>
              <button type="button" class="cc-studio-btn" :disabled="!!cardStatus.get(c.handle)" @click="createCard(c)">
                <ProductionIcon v-if="!cardStatus.has(c.handle)" name="plus" :size="13" />
                {{ cardStatus.get(c.handle) || '一键创建角色卡' }}
              </button>
            </div>
            <p v-if="c.role_title || c.age_range || c.personality" class="script-meta">
              {{ [c.role_title, c.age_range, c.personality].filter(Boolean).join(' · ') }}
            </p>
            <p v-if="c.appearance_prompt" class="script-detail"><b>外貌</b>{{ c.appearance_prompt }}</p>
            <p v-if="c.voice_style_instruction" class="script-detail"><b>声音</b>{{ c.voice_style_instruction }}</p>
          </article>

          <h4 ref="sceneHeading" tabindex="-1">场景锚点</h4>
          <article v-for="scene in breakdown.scenes" :key="scene.key">
            <div class="script-line">
              <div class="script-identity">
                <strong class="has-dot">{{ scene.name }}</strong>
                <span v-if="scene.time_of_day || scene.lighting" class="cc-tag is-complete">
                  {{ [scene.time_of_day, scene.lighting].filter(Boolean).join(' · ') }}
                </span>
              </div>
              <button type="button" class="cc-studio-btn" :disabled="writtenScenes.has(scene.key)" @click="writeScene(scene)">
                <ProductionIcon :name="writtenScenes.has(scene.key) ? 'check' : 'plus'" :size="13" />
                {{ writtenScenes.has(scene.key) ? '已写入' : '写入场景锚点' }}
              </button>
            </div>
            <p>{{ scene.environment_prompt }}</p>
          </article>

          <h4 ref="episodeHeading" tabindex="-1">场次拆分</h4>
          <article v-for="ep in breakdown.episodes" :key="ep.index">
            <div class="script-line">
              <span class="cc-tag is-locked">第 {{ String(ep.index).padStart(2, '0') }} 场</span>
              <strong>{{ ep.title }}</strong>
              <span class="cc-tag" title="建议镜数">{{ ep.target_shots }} 镜</span>
            </div>
            <p>{{ ep.summary || ep.storyboard_brief }}</p>
            <div v-if="ep.character_handles.length" class="script-identity">
              <span v-for="actor in ep.character_handles" :key="actor" class="cc-tag is-cast">@{{ actor }}</span>
            </div>
            <button type="button" class="cc-studio-btn is-primary" @click="prepareEpisode(ep)">
              生成本场分镜 <ProductionIcon name="next" />
            </button>
          </article>
          <p v-if="actionError" class="cc-dir-alert is-error" role="alert">{{ actionError }}</p>
        </div>
        <div v-else class="cc-dir-answer-card">粘贴故事原文，拆出角色卡、场景锚点和场次。可逐场确认后生成分镜。</div>
      </template>

      <!-- 1. 一句话分镜 / 新建分镜 -->
      <template v-else-if="director.mode.value === 'storyboard'">
        <div v-if="director.lastCreated.value" class="cc-dir-success-card" role="status">
          <div class="cc-dir-success-head">
            <span class="cc-dir-success-title">
              已创建 1 组 · {{ director.lastCreated.value.shot_node_ids.length }} 个分镜
            </span>
            <span class="cc-dir-muted-mini">未触发扣费</span>
          </div>
          <div class="cc-dir-action-row">
            <button
              type="button"
              class="cc-btn is-sm"
              @click="emit('focusGroup', director.lastCreated.value.group_id)"
            >
              定位分镜组
            </button>
            <button type="button" class="cc-btn is-sm" @click="emit('openBatchKeyframes', [...director.lastCreated.value.shot_node_ids])">
              先批量定帧首图
            </button>
            <button
              type="button"
              class="cc-btn is-sm is-primary"
              @click="emit('openBatchQueue', [...director.lastCreated.value.shot_node_ids])"
            >
              批量生成视频
            </button>
            <button
              type="button"
              class="cc-btn is-sm"
              @click="emit('openBatchVoiceover', [...director.lastCreated.value.shot_node_ids])"
            >
              批量配音
            </button>
            <button
              type="button"
              class="cc-btn is-sm"
              @click="emit('openExportDrawer')"
            >
              合成导出
            </button>
            <button
              v-if="director.blueprint.value"
              type="button"
              class="cc-dir-adv-toggle"
              @click="showBlueprintAfterApply = !showBlueprintAfterApply"
            >
              {{ showBlueprintAfterApply ? '收起蓝图' : '查看蓝图' }}
            </button>
          </div>
        </div>

        <div
          v-if="director.blueprint.value && (!director.lastCreated.value || showBlueprintAfterApply)"
          class="cc-dir-blueprint"
        >
          <div class="cc-dir-bp-head">
            <input
              class="cc-dir-bp-title-input"
              type="text"
              maxlength="120"
              aria-label="分镜组标题"
              :value="director.blueprint.value.title"
              :disabled="director.isRunning.value || director.applying.value"
              @input="director.updateBlueprintTitle(($event.target as HTMLInputElement).value)"
            />
            <span v-if="isPartialBlueprint" class="cc-dir-chip is-warn">
              未完整 · {{ director.blueprint.value.shots.length }} 镜
            </span>
            <span v-else class="cc-dir-chip">
              {{ director.blueprint.value.shots.length }} 镜
            </span>
          </div>

          <div
            v-if="director.boundStoryboardSource.value"
            class="cc-dir-bound-hint"
            :class="{ 'is-missing': boundSourceMissing }"
          >
            <span v-if="boundSourceMissing">
              原绑定素材「{{ director.boundStoryboardSource.value.title }}」已移除
            </span>
            <span v-else>
              绑定素材：{{ director.boundStoryboardSource.value.title }}（{{
                director.boundStoryboardSource.value.edgeRole === 'reference' ? '参考图模式' : '首帧连贯'
              }}）
            </span>
            <button
              v-if="boundSourceMissing"
              type="button"
              class="cc-dir-adv-toggle"
              @click="director.detachBoundStoryboardSource()"
            >
              解绑素材
            </button>
          </div>

          <div v-if="director.blueprint.value.anchors.length" class="cc-dir-anchor-row">
            <span
              v-for="anchor in director.blueprint.value.anchors"
              :key="anchor.key"
              class="cc-dir-anchor-pill"
              :class="{ 'is-character': Boolean(anchor.character_id) }"
              :title="anchor.content"
            >
              <span v-if="anchor.character_id" class="cc-dir-anchor-badge">IP</span>
              {{ anchor.title }}
            </span>
          </div>

          <div v-if="packagingBadges.length" class="cc-dir-packaging-row" aria-label="AI 导演整片包装建议">
            <span class="cc-dir-packaging-label">成片包装：</span>
            <span v-for="badge in packagingBadges" :key="badge" class="cc-dir-chip">{{ badge }}</span>
          </div>

          <ol class="cc-dir-shot-list">
            <li
              v-for="(shot, idx) in director.blueprint.value.shots"
              :key="`${idx}-${shot.title}`"
              class="cc-dir-shot-item"
              :class="{ 'is-expanded': expandedShotIndex === idx }"
            >
              <button
                type="button"
                class="cc-dir-shot-toggle"
                @click="expandedShotIndex = expandedShotIndex === idx ? null : idx"
              >
                <span class="cc-dir-shot-num">{{ idx + 1 }}</span>
                <span class="cc-dir-shot-main">
                  <strong>{{ shot.title }}</strong>
                  <span v-if="expandedShotIndex !== idx" class="cc-dir-shot-snippet">{{ shot.prompt }}</span>
                  <span v-if="expandedShotIndex !== idx && shot.narration" class="cc-dir-shot-narration">
                    旁白：{{ shot.narration }}
                  </span>
                </span>
                <span class="cc-dir-shot-link-badge">
                  {{ shotLinkBadge(shot.continuity, idx) }}
                </span>
              </button>
              <template v-if="expandedShotIndex === idx">
                <p v-if="shot.shot_size || shot.camera_move || shot.speaker" class="cc-dir-shot-snippet">
                  {{ [shot.shot_size, shot.camera_move, shot.speaker].filter(Boolean).join(' · ') }}
                </p>
                <p v-if="shot.keyframe_prompt" class="cc-dir-shot-snippet">首帧 · {{ shot.keyframe_prompt }}</p>
                <textarea
                  class="cc-dir-shot-edit"
                  rows="3"
                  maxlength="4000"
                  :aria-label="`编辑第 ${idx + 1} 镜提示词`"
                  :value="shot.prompt"
                  :disabled="director.isRunning.value || director.applying.value"
                  @input="director.updateBlueprintShotPrompt(idx, ($event.target as HTMLTextAreaElement).value)"
                />
                <input
                  type="text"
                  class="cc-dir-shot-narration-input"
                  maxlength="600"
                  placeholder="可选旁白/台词（用于 TTS 配音与自动字幕）"
                  :aria-label="`编辑第 ${idx + 1} 镜旁白`"
                  :value="shot.narration || ''"
                  :disabled="director.isRunning.value || director.applying.value"
                  @input="director.updateBlueprintShotNarration(idx, ($event.target as HTMLInputElement).value)"
                />
              </template>
            </li>
          </ol>

          <div v-if="director.runError.value && !director.isRunning.value" class="cc-dir-alert is-warn" role="alert">
            <span>{{ director.runError.value }}</span>
          </div>

          <div v-if="director.applyError.value" class="cc-dir-alert is-error" role="alert">
            <span>{{ director.applyError.value }}</span>
            <button
              v-if="director.applyNeedsReload.value"
              type="button"
              class="cc-btn is-sm"
              @click="emit('reloadBoard')"
            >
              重新加载画布
            </button>
          </div>
        </div>

        <div v-else-if="director.isRunning.value" class="cc-dir-streaming-placeholder" role="status">
          <span class="cc-dir-pulse-dot" />
          <span>{{ statusLabel }}</span>
        </div>

        <div v-else-if="director.runError.value" class="cc-dir-alert is-error" role="alert">
          {{ director.runError.value }}
        </div>

        <div v-else-if="!director.lastCreated.value" class="cc-dir-examples">
          <button
            v-for="sample in STORYBOARD_EXAMPLE_IDEAS"
            :key="sample"
            type="button"
            class="cc-dir-example-chip"
            @click="useExample(sample)"
          >
            {{ sample }}
          </button>
        </div>
      </template>

      <!-- 2. 半途续写与全盘分析调优 -->
      <template v-else-if="director.mode.value === 'optimize'">
        <div v-if="director.lastPatchApplied.value" class="cc-dir-success-card" role="status">
          <div class="cc-dir-success-head">
            <span class="cc-dir-success-title">{{ patchAppliedHeadline }}</span>
            <span class="cc-dir-muted-mini">⌘Z 可撤销</span>
          </div>
          <div class="cc-dir-action-row">
            <button
              v-if="director.lastPatchApplied.value.created_shot_ids.length"
              type="button"
              class="cc-btn is-sm"
              @click="emit('focusGroup', director.lastPatchApplied.value.created_shot_ids[0])"
            >
              定位续写分镜
            </button>
            <button
              v-if="director.lastPatchApplied.value.created_shot_ids.length"
              type="button"
              class="cc-btn is-sm is-primary"
              @click="emit('openBatchQueue', [...director.lastPatchApplied.value.created_shot_ids])"
            >
              批量送往生成
            </button>
            <button
              v-if="director.patchPlan.value"
              type="button"
              class="cc-dir-adv-toggle"
              @click="showPatchAfterApply = !showPatchAfterApply"
            >
              {{ showPatchAfterApply ? '收起清单' : '查看清单' }}
            </button>
          </div>
        </div>

        <div
          v-if="director.patchPlan.value && (!director.lastPatchApplied.value || showPatchAfterApply)"
          class="cc-dir-patch-plan"
        >
          <div class="cc-dir-patch-summary-card">
            <div class="cc-dir-patch-summary-head">
              <span class="cc-dir-patch-summary-label">导演诊断</span>
              <span v-if="isPartialPatch" class="cc-dir-chip is-warn">
                未完整 · {{ totalPatchItemCount }} 项
              </span>
              <span v-else class="cc-dir-chip">
                {{ totalPatchItemCount }} 项建议
              </span>
            </div>
            <p class="cc-dir-patch-summary-text">
              {{ director.patchPlan.value.summary || '已完成当前画布分析，请勾选需要落盘的调整项。' }}
            </p>
          </div>

          <div v-if="totalPatchItemCount > 0" class="cc-dir-patch-toolbar">
            <span class="cc-dir-muted-mini">
              已勾选 {{ selectedPatchItemIds.size }} / {{ totalPatchItemCount }} 项
            </span>
            <button
              type="button"
              class="cc-dir-adv-toggle"
              :disabled="director.isRunning.value || director.applying.value"
              @click="toggleAllPatchItems"
            >
              {{ selectedPatchItemIds.size === totalPatchItemCount ? '取消全选' : '全选' }}
            </button>
          </div>

          <ul v-if="totalPatchItemCount > 0" class="cc-dir-patch-list">
            <!-- Updates -->
            <li
              v-for="item in director.patchPlan.value.updates"
              :key="item.itemId"
              class="cc-dir-patch-item"
              :class="{
                'is-checked': isPatchItemChecked(item.itemId),
                'is-expanded': expandedPatchItemId === item.itemId,
              }"
            >
              <div class="cc-dir-patch-row">
                <input
                  type="checkbox"
                  class="cc-dir-patch-check"
                  :aria-label="`勾选修改 ${item.originalTitle || item.ref}`"
                  :checked="isPatchItemChecked(item.itemId)"
                  :disabled="director.isRunning.value || director.applying.value"
                  @change="togglePatchItem(item.itemId)"
                />
                <button
                  type="button"
                  class="cc-dir-patch-toggle"
                  @click="expandedPatchItemId = expandedPatchItemId === item.itemId ? null : item.itemId"
                >
                  <span class="cc-dir-patch-badge is-update">修改</span>
                  <span class="cc-dir-patch-main">
                    <strong>
                      {{ item.originalTitle || item.ref }}
                      <template v-if="item.nextTitle && item.nextTitle !== item.originalTitle">
                        → {{ item.nextTitle }}
                      </template>
                    </strong>
                    <span class="cc-dir-patch-sub">
                      {{ item.reason || (item.nextPrompt ? '优化分镜提示词细节' : '更新节点标题或配色') }}
                    </span>
                  </span>
                </button>
              </div>
              <div v-if="expandedPatchItemId === item.itemId" class="cc-dir-patch-diff">
                <div v-if="item.nextFields" class="cc-dir-diff-block is-after">
                  <p v-for="(value, key) in item.nextFields" :key="key">{{ fieldLabels[key] }} · {{ value }}</p>
                </div>
                <div v-if="item.nextPrompt !== undefined" class="cc-dir-diff-block is-before">
                  <span class="cc-dir-diff-label">修改前</span>
                  <p>{{ item.originalPrompt || '（原提示词为空）' }}</p>
                </div>
                <div v-if="item.nextPrompt !== undefined" class="cc-dir-diff-block is-after">
                  <span class="cc-dir-diff-label">修改后</span>
                  <p>{{ item.nextPrompt }}</p>
                </div>
                <div v-else-if="item.nextTitle" class="cc-dir-diff-block is-after">
                  <span class="cc-dir-diff-label">新标题</span>
                  <p>{{ item.nextTitle }}</p>
                </div>
              </div>
            </li>

            <!-- Add Anchors -->
            <li
              v-for="item in director.patchPlan.value.addAnchors"
              :key="item.itemId"
              class="cc-dir-patch-item"
              :class="{
                'is-checked': isPatchItemChecked(item.itemId),
                'is-expanded': expandedPatchItemId === item.itemId,
              }"
            >
              <div class="cc-dir-patch-row">
                <input
                  type="checkbox"
                  class="cc-dir-patch-check"
                  :aria-label="`勾选新增设定 ${item.title}`"
                  :checked="isPatchItemChecked(item.itemId)"
                  :disabled="director.isRunning.value || director.applying.value"
                  @change="togglePatchItem(item.itemId)"
                />
                <button
                  type="button"
                  class="cc-dir-patch-toggle"
                  @click="expandedPatchItemId = expandedPatchItemId === item.itemId ? null : item.itemId"
                >
                  <span class="cc-dir-patch-badge is-anchor">设定</span>
                  <span class="cc-dir-patch-main">
                    <strong>{{ item.title }}</strong>
                    <span class="cc-dir-patch-sub">
                      {{
                        item.attachToLabels.length
                          ? `关联：${item.attachToLabels.slice(0, 3).join('、')}`
                          : item.content
                      }}
                    </span>
                  </span>
                </button>
              </div>
              <div v-if="expandedPatchItemId === item.itemId" class="cc-dir-patch-diff">
                <div class="cc-dir-diff-block is-after">
                  <span class="cc-dir-diff-label">设定内容</span>
                  <p>{{ item.content }}</p>
                </div>
              </div>
            </li>

            <!-- Append Shots -->
            <li
              v-for="item in director.patchPlan.value.appendShots"
              :key="item.itemId"
              class="cc-dir-patch-item"
              :class="{
                'is-checked': isPatchItemChecked(item.itemId),
                'is-expanded': expandedPatchItemId === item.itemId,
              }"
            >
              <div class="cc-dir-patch-row">
                <input
                  type="checkbox"
                  class="cc-dir-patch-check"
                  :aria-label="`勾选续写分镜 ${item.title}`"
                  :checked="isPatchItemChecked(item.itemId)"
                  :disabled="director.isRunning.value || director.applying.value"
                  @change="togglePatchItem(item.itemId)"
                />
                <button
                  type="button"
                  class="cc-dir-patch-toggle"
                  @click="expandedPatchItemId = expandedPatchItemId === item.itemId ? null : item.itemId"
                >
                  <span class="cc-dir-patch-badge is-append">续写</span>
                  <span class="cc-dir-patch-main">
                    <strong>{{ item.title }}</strong>
                    <span class="cc-dir-patch-sub">
                      {{
                        item.afterLabel
                          ? `接在「${shortTitle(item.afterLabel)}」右侧 · ${item.prompt}`
                          : item.prompt
                      }}
                    </span>
                  </span>
                </button>
              </div>
              <div v-if="expandedPatchItemId === item.itemId" class="cc-dir-patch-diff">
                <div class="cc-dir-diff-block is-after">
                  <span class="cc-dir-diff-label">
                    {{ item.afterLabel ? `接在「${item.afterLabel}」右侧续写` : '新增分镜提示词' }}
                  </span>
                  <p>{{ item.prompt }}</p>
                </div>
              </div>
            </li>
          </ul>

          <div v-if="patchSelectionIssue && !director.isRunning.value" class="cc-dir-alert is-warn" role="alert">
            <span>{{ patchSelectionIssue }}</span>
          </div>

          <div v-if="director.runError.value && !director.isRunning.value" class="cc-dir-alert is-warn" role="alert">
            <span>{{ director.runError.value }}</span>
          </div>

          <div v-if="director.applyError.value" class="cc-dir-alert is-error" role="alert">
            <span>{{ director.applyError.value }}</span>
            <button
              v-if="director.applyNeedsReload.value"
              type="button"
              class="cc-btn is-sm"
              @click="emit('reloadBoard')"
            >
              重新加载画布
            </button>
          </div>
        </div>

        <div v-else-if="director.isRunning.value" class="cc-dir-streaming-placeholder" role="status">
          <span class="cc-dir-pulse-dot" />
          <span>{{ statusLabel }}</span>
        </div>

        <div v-else-if="director.runError.value" class="cc-dir-alert is-error" role="alert">
          {{ director.runError.value }}
        </div>

        <div v-else-if="!director.lastPatchApplied.value" class="cc-dir-quick-row">
          <button
            v-for="act in CANVAS_ANALYZE_QUICK_ACTIONS"
            :key="act.id"
            type="button"
            class="cc-dir-quick-chip"
            :disabled="director.isRunning.value || director.applying.value || !director.directorEnabled.value"
            @click="handleQuickOptimize(act.instruction)"
          >
            {{ act.label }}
          </button>
        </div>
      </template>

      <!-- 3. 单卡润色与问答 -->
      <template v-else>
        <div v-if="canPolishContextNode" class="cc-dir-quick-row">
          <button
            v-for="act in QUICK_POLISH_ACTIONS"
            :key="act.id"
            type="button"
            class="cc-dir-quick-chip"
            :disabled="director.isRunning.value || !director.directorEnabled.value"
            @click="handleQuickPolish(act.id)"
          >
            {{ act.label }}
          </button>
        </div>

        <div v-if="director.assistantText.value || director.isRunning.value" class="cc-dir-answer-card">
          <div v-if="director.boundAssistantTarget.value" class="cc-dir-bound-hint">
            原润色目标：{{ director.boundAssistantTarget.value.title }}
          </div>
          <div v-if="director.isRunning.value && !director.assistantText.value" class="cc-dir-streaming-placeholder" role="status">
            <span class="cc-dir-pulse-dot" />
            <span>{{ statusLabel }}</span>
          </div>
          <pre v-else class="cc-dir-answer-text">{{ director.assistantText.value }}</pre>

          <div v-if="!director.isRunning.value && director.assistantText.value" class="cc-dir-action-row">
            <template v-if="director.boundAssistantTarget.value">
              <button
                type="button"
                class="cc-btn is-sm is-primary"
                @click="emit('applyNodePrompt', director.boundAssistantTarget.value.id, director.assistantText.value, 'replace')"
              >
                替换「{{ shortTitle(director.boundAssistantTarget.value.title) }}」
              </button>
              <button
                type="button"
                class="cc-btn is-sm"
                @click="emit('applyNodePrompt', director.boundAssistantTarget.value.id, director.assistantText.value, 'append')"
              >
                追加
              </button>
            </template>
            <template v-else>
              <button
                type="button"
                class="cc-btn is-sm is-primary"
                @click="emit('createDraftFromText', director.assistantText.value)"
              >
                建文字分镜
              </button>
              <button
                type="button"
                class="cc-btn is-sm"
                @click="emit('createNoteFromText', director.assistantText.value)"
              >
                存为便签
              </button>
            </template>
            <button type="button" class="cc-btn is-sm" @click="copyAssistantText">
              {{ copied ? '已复制' : '复制' }}
            </button>
          </div>
        </div>

        <div v-else-if="director.runError.value" class="cc-dir-alert is-error" role="alert">
          {{ director.runError.value }}
        </div>
      </template>

      <div v-if="director.usage.value && !director.isRunning.value" class="cc-dir-usage-line">
        <span>{{ formatTokenCount(director.usage.value.inputTokens + director.usage.value.outputTokens) }} tokens</span>
        <span v-if="director.usage.value.costLabel">· {{ director.usage.value.costLabel }}</span>
        <span v-if="director.usage.value.durationMs">· {{ (director.usage.value.durationMs / 1000).toFixed(1) }}s</span>
      </div>
    </div>

    <!-- 固定底部操作栏：新建分镜 -->
    <div
      v-if="
        director.mode.value === 'storyboard' &&
        director.blueprint.value &&
        !director.isRunning.value &&
        !director.lastCreated.value
      "
      class="cc-dir-bp-sticky-bar"
    >
      <button
        type="button"
        class="cc-btn is-sm is-primary"
        :disabled="director.applying.value || director.applySubmissionLocked.value || !director.blueprint.value.shots.length"
        @click="handleApply"
      >
        {{
          director.applying.value
            ? '排版写入中…'
            : isPartialBlueprint
              ? `应用已解析的 ${director.blueprint.value.shots.length} 镜`
              : '放到画布'
        }}
      </button>
      <button
        type="button"
        class="cc-btn is-sm"
        :disabled="director.applying.value || !director.lastIdea.value"
        @click="handleRegenerate"
      >
        重生成
      </button>
      <button
        type="button"
        class="cc-btn is-sm"
        :disabled="director.applying.value"
        @click="director.clearResult()"
      >
        清空
      </button>
    </div>

    <!-- 固定底部操作栏：续写与调优 -->
    <div
      v-else-if="
        director.mode.value === 'optimize' &&
        director.patchPlan.value &&
        !director.isRunning.value &&
        !director.lastPatchApplied.value
      "
      class="cc-dir-bp-sticky-bar"
    >
      <button
        v-if="totalPatchItemCount > 0"
        type="button"
        class="cc-btn is-sm is-primary"
        :disabled="
          director.applying.value ||
          director.applySubmissionLocked.value ||
          selectedPatchItemIds.size === 0 ||
          Boolean(patchSelectionIssue)
        "
        @click="handleApplyPatch"
      >
        {{
          director.applying.value
            ? '写入画布中…'
            : `应用已选（${selectedPatchItemIds.size} 项）`
        }}
      </button>
      <button
        type="button"
        class="cc-btn is-sm"
        :disabled="director.applying.value || !director.lastOptimizeInstruction.value"
        @click="handleRegenerateOptimize"
      >
        重生成
      </button>
      <button
        type="button"
        class="cc-btn is-sm"
        :disabled="director.applying.value"
        @click="director.clearResult()"
      >
        清空
      </button>
    </div>

    <div v-if="advancedOpen && hasAdvancedOptions" class="cc-dir-advanced">
      <div v-if="director.mode.value === 'storyboard' || isBreakdown" class="cc-dir-adv-row">
        <span class="cc-dir-adv-label">镜头数</span>
        <div class="cc-dir-seg-group">
          <button
            v-for="count in shotCountChoices"
            :key="count"
            type="button"
            class="cc-dir-seg"
            :class="{ 'is-active': director.shotCount.value === count }"
            @click="setShotCount(count)"
          >
            {{ count }} 镜
          </button>
        </div>
      </div>

      <div v-if="director.mode.value === 'storyboard' || isBreakdown" class="cc-dir-adv-row">
        <span class="cc-dir-adv-label">风格</span>
        <div class="cc-dir-seg-group">
          <button
            v-for="preset in visiblePresets"
            :key="preset.id"
            type="button"
            class="cc-dir-seg"
            :class="{ 'is-active': director.presetId.value === preset.id }"
            @click="selectPreset(preset.id, preset.defaultShots)"
          >
            {{ preset.label }}
          </button>
        </div>
      </div>

      <div v-if="director.mode.value === 'storyboard' && canAttachMediaSource" class="cc-dir-adv-row">
        <span class="cc-dir-adv-label">连线</span>
        <div class="cc-dir-seg-group">
          <button
            type="button"
            class="cc-dir-seg"
            :class="{ 'is-active': director.sourceEdgeRole.value === 'first_frame' }"
            @click="setSourceEdgeRole('first_frame')"
          >
            首帧连贯
          </button>
          <button
            type="button"
            class="cc-dir-seg"
            :class="{ 'is-active': director.sourceEdgeRole.value === 'reference' }"
            @click="setSourceEdgeRole('reference')"
          >
            参考图
          </button>
        </div>
      </div>

      <label
        v-if="director.mode.value === 'storyboard'"
        class="cc-dir-adv-check"
      >
        <input v-model="includeNarrationModel" type="checkbox" />
        <span>同时生成旁白脚本（可用于 TTS 配音与字幕）</span>
      </label>

      <label
        v-if="director.selectedModel.value?.model.capabilities.supports_thinking"
        class="cc-dir-adv-check"
      >
        <input v-model="thinkingEnabledModel" type="checkbox" />
        <span>深度思考</span>
      </label>
    </div>

    <!-- 演员表（Cast · 最多 4 位 IP 角色卡） -->
    <div
      v-if="director.mode.value === 'storyboard'"
      class="cc-dir-cast-bar"
      data-testid="director-cast-bar"
    >
      <div class="cc-dir-cast-head">
        <span class="cc-dir-cast-label">出场角色（Cast）</span>
        <small class="cc-dir-muted-mini">{{ director.castCharacters.value.length }} / 4</small>
      </div>
      <div v-if="director.castCharacters.value.length" class="cc-dir-cast-chips">
        <span
          v-for="member in director.castCharacters.value"
          :key="member.asset.id"
          class="cc-dir-cast-chip"
          :title="member.appearance_prompt || member.asset.name"
        >
          <strong>{{ member.mention_token || `@${member.handle}` }}</strong>
          <span>{{ member.asset.name }}</span>
          <span v-if="member.voice?.accessible && member.voice?.voice_id" class="cc-dir-cast-voice" title="已绑定专属声纹">音</span>
          <button
            type="button"
            class="cc-dir-cast-remove"
            :disabled="director.isRunning.value"
            :aria-label="`移除角色 ${member.asset.name}`"
            @click="director.removeCastCharacter(member.asset.id)"
          >
            ×
          </button>
        </span>
      </div>
      <CharacterMentionPicker
        v-if="director.castCharacters.value.length < 4"
        mode="video"
        :disabled="director.isRunning.value || director.applying.value"
        :label="director.castCharacters.value.length ? '+ 再添一位角色' : '+ 锁定 IP 出场角色'"
        @select="director.addCastCharacter($event)"
      />
    </div>

    <form class="cc-dir-composer" @submit.prevent="handleSubmit">
      <textarea
        ref="inputRef"
        v-model="promptInput"
        class="cc-dir-input"
        :rows="isBreakdown ? 4 : 2"
        :maxlength="isBreakdown ? 12000 : 2000"
        :placeholder="inputPlaceholder"
        :disabled="director.isRunning.value || !director.directorEnabled.value"
        @keydown="onInputKeydown"
      />
      <div class="cc-dir-composer-foot">
        <button
          v-if="hasAdvancedOptions"
          type="button"
          class="cc-dir-adv-toggle"
          :class="{ 'is-open': advancedOpen }"
          :aria-expanded="advancedOpen"
          @click="advancedOpen = !advancedOpen"
        >
          高级 {{ advancedOpen ? '▴' : '▾' }}
        </button>
        <span v-else class="cc-dir-muted-mini">⌘Enter 发送</span>

        <span v-if="isBreakdown" class="cc-dir-muted-mini">{{ promptInput.length }} / 12000</span>
        <div class="cc-dir-composer-actions">
          <button
            v-if="director.isRunning.value"
            type="button"
            class="cc-btn is-sm is-danger"
            @click="director.abortRun()"
          >
            停止
          </button>
          <button
            v-else
            type="submit"
            :class="isBreakdown ? 'cc-studio-btn is-primary' : 'cc-btn is-sm is-primary'"
            :disabled="!canSubmit"
          >
            {{ submitLabel }}
          </button>
        </div>
      </div>
    </form>
  </section>
  </Transition>
</template>

<script setup lang="ts">
import ProductionIcon from './ProductionIcon.vue'
import { computed, nextTick, ref, watch } from 'vue'
import type { CanvasStoryboardContinuity } from './api'
import {
  CANVAS_ANALYZE_QUICK_ACTIONS,
  validateAndBuildDirectorPatchRequest,
} from './canvasGraphContext'
import {
  QUICK_POLISH_ACTIONS,
  STORYBOARD_EXAMPLE_IDEAS,
  type DirectorMode,
  type PolishActionId,
  type ScriptCharacter,
  type ScriptEpisode,
  type ScriptScene,
} from './directorProtocol'
import { BUILTIN_BGM_PRESET_LABELS, SUBTITLE_STYLE_PRESETS } from './exportApi'
import { BGM_PRESET_TAG_LABELS } from './audioApi'
import type { CanvasEdgeDoc, CanvasNodeDoc, CanvasNodeKind } from './types'
import type { useCanvasDirector } from './useCanvasDirector'
import { digitalAssetAPI } from '@/api/digitalAsset'
import type { CharacterCardBundle } from '@/types/digitalAsset'
import { sliceUnicodeCodePoints } from './document'
import CanvasDirectorModelPicker from './CanvasDirectorModelPicker.vue'
import CharacterMentionPicker from '@/features/character-cards/CharacterMentionPicker.vue'

const SHOT_COUNT_CHOICES = [3, 4, 6, 8] as const

const props = withDefaults(defineProps<{
  open: boolean
  director: ReturnType<typeof useCanvasDirector>
  selectedNode: CanvasNodeDoc | null
  selectedNodeIds?: readonly string[]
  boardNodes?: readonly CanvasNodeDoc[]
  boardEdges?: readonly CanvasEdgeDoc[]
  characterBundles?: readonly CharacterCardBundle[]
  addSceneAnchor?: (scene: ScriptScene) => boolean
}>(), {
  selectedNodeIds: () => [],
  boardNodes: () => [],
  boardEdges: undefined,
})

const emit = defineEmits<{
  characterCreated: [bundle: CharacterCardBundle]
  close: []
  focusGroup: [groupId: string]
  openBatchQueue: [shotIds: string[]]
  openBatchKeyframes: [shotIds: string[]]
  openBatchVoiceover: [shotIds: string[]]
  openExportDrawer: []
  applyNodePrompt: [nodeId: string, text: string, mode: 'replace' | 'append']
  createNoteFromText: [text: string]
  createDraftFromText: [text: string]
  reloadBoard: []
}>()

const packagingBadges = computed(() => {
  const pkg = props.director.blueprint.value?.packaging
  if (!pkg) return [] as string[]
  const badges: string[] = []
  if (pkg.aspect_ratio) badges.push(pkg.aspect_ratio)
  if (pkg.bgm_preset_tag && BGM_PRESET_TAG_LABELS[pkg.bgm_preset_tag]) {
    badges.push(`${BGM_PRESET_TAG_LABELS[pkg.bgm_preset_tag]} AI BGM`)
  } else if (pkg.bgm_mood && BUILTIN_BGM_PRESET_LABELS[pkg.bgm_mood]) {
    badges.push(`${BUILTIN_BGM_PRESET_LABELS[pkg.bgm_mood]} BGM`)
  }
  if (typeof pkg.climax_shot_index === 'number' && pkg.climax_shot_index >= 0) {
    badges.push(`高潮镜 · 第 ${pkg.climax_shot_index + 1} 镜`)
  }
  if (pkg.subtitle_style) {
    const label = SUBTITLE_STYLE_PRESETS.find(s => s.id === pkg.subtitle_style)?.label
    if (label) badges.push(label)
  }
  if (pkg.outro_title || pkg.outro_subtitle) {
    badges.push('含片尾卡')
  }
  return badges
})

const inputRef = ref<HTMLTextAreaElement | null>(null)
const isBreakdown = computed(() => props.director.mode.value === 'script_breakdown')
const breakdown = computed(() => props.director.breakdown.value)
const visiblePresets = computed(() => props.director.presets.value.filter(p =>
  !isBreakdown.value || p.id === 'comic_drama' || p.id === 'short_drama',
))
const fieldLabels = { shot_size: '景别', camera_move: '运镜', keyframe_prompt: '首帧定帧提示词', speaker: '说话人' }
const scriptInput = ref('')
const normalInput = ref('')
const promptInput = computed({
  get: () => isBreakdown.value ? scriptInput.value : normalInput.value,
  set(value: string) {
    if (isBreakdown.value) scriptInput.value = value
    else normalInput.value = value
  },
})
const castHeading = ref<HTMLElement>()
const sceneHeading = ref<HTMLElement>()
const episodeHeading = ref<HTMLElement>()
function jumpTo(heading?: HTMLElement) {
  heading?.focus({ preventScroll: true })
  heading?.scrollIntoView({ block: 'start' })
}

const cardStatus = ref(new Map<string, string>())
const createdCards = new Map<string, CharacterCardBundle>()
const writtenScenes = ref(new Set<string>())
const actionError = ref('')

watch(breakdown, () => {
  cardStatus.value.clear()
  createdCards.clear()
  writtenScenes.value.clear()
  actionError.value = ''
})

async function createCard(character: ScriptCharacter) {
  const source = breakdown.value
  if (!source || cardStatus.value.has(character.handle)) return
  const { name, ...spec } = character
  cardStatus.value.set(spec.handle, '创建中…')
  actionError.value = ''
  try {
    const bundle = await digitalAssetAPI.assembleCharacterCard({
      space: 'personal', name, description: spec.role_title || spec.personality, tags: spec.style_tags, spec,
    })
    if (breakdown.value !== source) return
    cardStatus.value.set(spec.handle, '已创建')
    createdCards.set(spec.handle, bundle)
    emit('characterCreated', bundle)
  } catch {
    if (breakdown.value !== source) return
    cardStatus.value.delete(spec.handle)
    actionError.value = '角色卡创建失败，请检查角色简称或稍后重试。'
  }
}

function writeScene(scene: ScriptScene) {
  actionError.value = ''
  if (props.addSceneAnchor?.(scene)) writtenScenes.value.add(scene.key)
  else actionError.value = '未能写入场景，请检查当前画布和节点上限。'
}

function prepareEpisode(ep: ScriptEpisode) {
  const script = breakdown.value
  if (!script) return
  const handles = ep.character_handles.map(h => '@' + h).join(' ')
  const header = [script.aspect_ratio, handles && '出场角色：' + handles].filter(Boolean).join(' · ')
  const budget = 1950 - Array.from(header).length
  const style = sliceUnicodeCodePoints(script.style_bible, Math.max(0, budget - Math.min(1100, Array.from(ep.storyboard_brief).length)))
  const brief = sliceUnicodeCodePoints(ep.storyboard_brief, budget - Array.from(style).length)
  switchMode('storyboard')
  contextDetached.value = true
  directorState.shotCount.value = ep.target_shots
  if (directorState.presetId.value !== 'short_drama') directorState.presetId.value = 'comic_drama'
  directorState.clearCastCharacters()
  for (const handle of ep.character_handles) {
    const card = createdCards.get(handle) || props.characterBundles?.find(b => b.handle === handle)
    if (card) directorState.addCastCharacter(card)
  }
  useExample([header, style && '统一风格：' + style, '本场分镜：' + brief].filter(Boolean).join('\n'))
}
const advancedOpen = ref(false)
const contextDetached = ref(false)
const optimizeScopeDetached = ref(false)
const expandedShotIndex = ref<number | null>(null)
const expandedPatchItemId = ref<string | null>(null)
const showBlueprintAfterApply = ref(false)
const showPatchAfterApply = ref(false)
const uncheckedPatchItemIds = ref<Set<string>>(new Set())
const copied = ref(false)

const directorState = props.director
const shotCountChoices = computed(() => [...new Set([...SHOT_COUNT_CHOICES, directorState.shotCount.value])].sort((a, b) => a - b))

const thinkingEnabledModel = computed({
  get: () => directorState.thinkingEnabled.value,
  set: (val: boolean) => {
    directorState.thinkingEnabled.value = val
  }
})

const includeNarrationModel = computed({
  get: () => directorState.includeNarration.value,
  set: (val: boolean) => {
    directorState.includeNarration.value = val
  },
})

function setShotCount(count: number): void {
  directorState.shotCount.value = count
}

function setSourceEdgeRole(role: 'first_frame' | 'reference'): void {
  directorState.sourceEdgeRole.value = role
}

const hasBoardNodes = computed(() => props.boardNodes.length > 0)

watch(hasBoardNodes, has => {
  if (!has && directorState.mode.value === 'optimize') {
    directorState.mode.value = 'storyboard'
  }
})

watch(
  () => props.director.lastCreated.value,
  created => {
    if (created) {
      showBlueprintAfterApply.value = false
      promptInput.value = ''
    }
  },
)

watch(
  () => props.director.lastPatchApplied.value,
  applied => {
    if (applied) {
      showPatchAfterApply.value = false
      promptInput.value = ''
    }
  },
)

watch(
  () => props.director.patchPlan.value,
  (next, prev) => {
    if (!next || !prev) {
      uncheckedPatchItemIds.value = new Set()
      expandedPatchItemId.value = null
    }
  },
)

watch(
  () => props.director.isRunning.value,
  running => {
    if (running && props.director.mode.value === 'optimize') {
      uncheckedPatchItemIds.value = new Set()
      expandedPatchItemId.value = null
    }
  },
)

watch(
  () => props.selectedNode?.id,
  () => {
    contextDetached.value = false
  },
)

watch(
  () => props.selectedNodeIds.join(','),
  () => {
    optimizeScopeDetached.value = false
  },
)

watch(
  () => props.open,
  async isOpen => {
    if (!isOpen) return
    void props.director.ensureReady()
    await nextTick()
    inputRef.value?.focus()
  },
)

const activeOptimizeSelectionIds = computed<string[]>(() => {
  if (optimizeScopeDetached.value) return []
  const existingIds = new Set(props.boardNodes.map(n => n.id))
  const raw = props.selectedNodeIds.length
    ? props.selectedNodeIds
    : props.selectedNode
      ? [props.selectedNode.id]
      : []
  return raw.filter(id => existingIds.has(id))
})

const activeContextNode = computed<CanvasNodeDoc | null>(() => {
  if (contextDetached.value || !props.selectedNode) return null
  if (props.selectedNode.kind === 'group') return null
  return props.selectedNode
})

const canAttachMediaSource = computed(() => {
  const n = activeContextNode.value
  return Boolean(n && (n.kind === 'image' || n.kind === 'video' || n.kind === 'video-draft'))
})

const canPolishContextNode = computed(() => {
  const n = activeContextNode.value
  return Boolean(n && (n.kind === 'note' || n.kind === 'video-draft'))
})

const hasAdvancedOptions = computed(() => {
  if (isBreakdown.value || props.director.mode.value === 'storyboard') return true
  return Boolean(props.director.selectedModel.value?.model.capabilities.supports_thinking)
})

const isPartialBlueprint = computed(() =>
  Boolean(
    props.director.blueprint.value &&
      !props.director.isRunning.value &&
      (props.director.blueprintIncomplete.value ||
        !props.director.blueprint.value.complete ||
        props.director.status.value === 'aborted'),
  ),
)

const isPartialPatch = computed(() =>
  Boolean(
    props.director.patchPlan.value &&
      !props.director.isRunning.value &&
      (props.director.patchIncomplete.value ||
        !props.director.patchPlan.value.complete ||
        props.director.status.value === 'aborted'),
  ),
)

const allPatchItemIds = computed<string[]>(() => {
  const plan = props.director.patchPlan.value
  if (!plan) return []
  return [
    ...plan.updates.map(item => item.itemId),
    ...plan.addAnchors.map(item => item.itemId),
    ...plan.appendShots.map(item => item.itemId),
  ]
})

const totalPatchItemCount = computed(() => allPatchItemIds.value.length)

const selectedPatchItemIds = computed<Set<string>>(() => {
  const unchecked = uncheckedPatchItemIds.value
  return new Set(allPatchItemIds.value.filter(id => !unchecked.has(id)))
})

const patchSelectionIssue = computed<string>(() => {
  const plan = props.director.patchPlan.value
  if (!plan || props.director.isRunning.value || props.director.lastPatchApplied.value) return ''
  if (selectedPatchItemIds.value.size === 0) return ''
  const liveDoc = {
    viewport: { x: 0, y: 0, zoom: 1 },
    nodes: [...props.boardNodes],
    edges: props.boardEdges ? [...props.boardEdges] : [],
  }
  const checked = validateAndBuildDirectorPatchRequest(
    plan,
    selectedPatchItemIds.value,
    { revision: 1 },
    liveDoc,
    props.boardEdges ? props.director.getLastPatchGraphContext() : null,
  )
  return checked.ok ? '' : checked.error
})

const patchAppliedHeadline = computed(() => {
  const applied = props.director.lastPatchApplied.value
  if (!applied) return ''
  const parts: string[] = []
  if (applied.updated_node_ids.length) parts.push(`优化 ${applied.updated_node_ids.length} 项`)
  if (applied.created_anchor_ids.length) parts.push(`新增 ${applied.created_anchor_ids.length} 设定`)
  if (applied.created_shot_ids.length) parts.push(`续写 ${applied.created_shot_ids.length} 镜`)
  return parts.length ? `已应用：${parts.join(' · ')}` : '已应用到画布'
})

const contextPrefix = computed(() => {
  if (props.director.mode.value === 'assistant') return '润色目标'
  return canAttachMediaSource.value ? '首帧/参考' : '上下文'
})

const inputPlaceholder = computed(() => {
  if (isBreakdown.value) return '粘贴小说、故事梗概或剧本正文（最多 12000 字）…'
  if (props.director.mode.value === 'storyboard') {
    return '一句话描述画面或故事，生成整组分镜… (⌘Enter)'
  }
  if (props.director.mode.value === 'optimize') {
    return '告诉导演怎么改，如：节奏再紧凑些、接在第 4 镜后续写 2 镜… (⌘Enter)'
  }
  if (canPolishContextNode.value) {
    return '输入改写指令，如：改成手持跟拍、加强雨夜霓虹反光…'
  }
  return '询问运镜建议、提示词扩写或分镜思路…'
})

const submitLabel = computed(() => {
  if (isBreakdown.value) return '拆解剧本'
  if (props.director.mode.value === 'storyboard') return '生成分镜'
  if (props.director.mode.value === 'optimize') return '分析并建议'
  return '发送'
})

const statusLabel = computed(() => {
  if (props.director.status.value === 'thinking') return '深度思考中…'
  if (props.director.status.value === 'streaming') {
    if (props.director.mode.value === 'storyboard') return '正在规划分镜…'
    if (props.director.mode.value === 'optimize') return '正在分析画布并生成调优建议…'
    return '正在生成…'
  }
  return '连接模型中…'
})

const canSubmit = computed(() => {
  return (
    Boolean(promptInput.value.trim()) &&
    !props.director.isRunning.value &&
    !props.director.applying.value &&
    props.director.directorEnabled.value &&
    props.director.modelOptions.value.length > 0
  )
})

const boundSourceMissing = computed(() => {
  const src = props.director.boundStoryboardSource.value
  if (!src) return false
  return !props.boardNodes.some(
    n => n.id === src.id && (n.kind === 'image' || n.kind === 'video' || n.kind === 'video-draft'),
  )
})

function isPatchItemChecked(itemId: string): boolean {
  return !uncheckedPatchItemIds.value.has(itemId)
}

function togglePatchItem(itemId: string): void {
  const next = new Set(uncheckedPatchItemIds.value)
  if (next.has(itemId)) {
    next.delete(itemId)
  } else {
    next.add(itemId)
  }
  uncheckedPatchItemIds.value = next
}

function toggleAllPatchItems(): void {
  if (selectedPatchItemIds.value.size === totalPatchItemCount.value) {
    uncheckedPatchItemIds.value = new Set(allPatchItemIds.value)
  } else {
    uncheckedPatchItemIds.value = new Set()
  }
}

function fallbackKindLabel(kind: CanvasNodeKind): string {
  switch (kind) {
    case 'image':
      return '生图原图'
    case 'video':
      return '视频成片'
    case 'video-draft':
      return '视频分镜'
    case 'note':
      return '设定便签'
    default:
      return '节点'
  }
}

function shortTitle(title: string): string {
  const t = title.trim()
  return t.length > 10 ? `${t.slice(0, 10)}…` : t || '原节点'
}

function shotLinkBadge(continuity: CanvasStoryboardContinuity, idx: number): string {
  const src = props.director.boundStoryboardSource.value
  if (src && !boundSourceMissing.value && src.edgeRole === 'reference') {
    return '参考图'
  }
  return continuity === 'continue_prev' && idx > 0 ? '沿用输入' : '起镜'
}

function formatTokenCount(total: number): string {
  if (total >= 1000) return `${(total / 1000).toFixed(1)}k`
  return String(total)
}

function switchMode(next: DirectorMode): void {
  if (next === 'script_breakdown' && (!breakdown.value || !['short_drama', 'comic_drama'].includes(directorState.presetId.value))) {
    selectPreset(directorState.presetId.value === 'short_drama' ? 'short_drama' : 'comic_drama', 6)
  }
  directorState.runError.value = ''
  directorState.mode.value = next
  expandedShotIndex.value = null
  expandedPatchItemId.value = null
}

function selectPreset(id: string, defaultShots: number): void {
  directorState.presetId.value = id
  if (SHOT_COUNT_CHOICES.includes(defaultShots as (typeof SHOT_COUNT_CHOICES)[number])) {
    directorState.shotCount.value = defaultShots
  }
}

function useExample(sample: string): void {
  promptInput.value = sample
  void nextTick(() => inputRef.value?.focus())
}

async function handleSubmit(): Promise<void> {
  const text = promptInput.value.trim()
  if (!text || !canSubmit.value) return
  expandedShotIndex.value = null
  expandedPatchItemId.value = null
  if (isBreakdown.value) {
    await props.director.generateScriptBreakdown(text)
  } else if (props.director.mode.value === 'storyboard') {
    const source = canAttachMediaSource.value ? activeContextNode.value : null
    await props.director.generateStoryboard(text, source)
  } else if (props.director.mode.value === 'optimize') {
    await props.director.analyzeAndPlanPatch(text, activeOptimizeSelectionIds.value)
  } else {
    const target = canPolishContextNode.value ? activeContextNode.value : null
    await props.director.askAssistant(text, target, 'custom')
  }
}

async function handleRegenerate(): Promise<void> {
  const idea = props.director.lastIdea.value || promptInput.value.trim()
  if (!idea) return
  expandedShotIndex.value = null
  const source = canAttachMediaSource.value ? activeContextNode.value : null
  await props.director.generateStoryboard(idea, source)
}

async function handleQuickOptimize(instruction: string): Promise<void> {
  if (props.director.isRunning.value || props.director.applying.value) return
  expandedPatchItemId.value = null
  await props.director.analyzeAndPlanPatch(instruction, activeOptimizeSelectionIds.value)
}

async function handleRegenerateOptimize(): Promise<void> {
  const instruction = props.director.lastOptimizeInstruction.value || promptInput.value.trim()
  if (!instruction) return
  expandedPatchItemId.value = null
  await props.director.analyzeAndPlanPatch(instruction, activeOptimizeSelectionIds.value)
}

async function handleQuickPolish(action: Exclude<PolishActionId, 'custom'>): Promise<void> {
  const target = activeContextNode.value
  if (!target || !canPolishContextNode.value) return
  await props.director.quickPolishNode(target, action)
}

async function handleApply(): Promise<void> {
  await props.director.applyBlueprintToCanvas()
}

async function handleApplyPatch(): Promise<void> {
  if (selectedPatchItemIds.value.size === 0) return
  await props.director.applyPatchPlanToCanvas(selectedPatchItemIds.value)
}

async function copyAssistantText(): Promise<void> {
  const text = props.director.assistantText.value.trim()
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    copied.value = true
    setTimeout(() => {
      copied.value = false
    }, 1500)
  } catch {
    // Ignore clipboard unavailability
  }
}

function onInputKeydown(event: KeyboardEvent): void {
  if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
    event.preventDefault()
    void handleSubmit()
  }
}

function focusInput(): void {
  void nextTick(() => inputRef.value?.focus())
}

defineExpose({ focusInput })
</script>

<style scoped>
.cc-dir-tabs.is-four { grid-template-columns: repeat(4, minmax(0, 1fr)); }
.cc-dir-tabs.is-four .cc-dir-tab { padding: 0 2px; }
.cc-director-dock.cc-production {
  width: min(420px, calc(100% - 28px));
  max-height: min(830px, calc(100% - 28px));
  background: var(--cc-bg);
  border-radius: 20px;
  border-color: var(--cc-line);
  box-shadow: var(--lg-specular), var(--cc-shadow-strong);
}
.cc-production .cc-dir-body { max-height: none; grid-template-columns: minmax(0, 1fr); padding: 12px; }
.cc-production .cc-dir-composer {
  margin: 0 12px 12px;
  padding: 10px;
  border-radius: 14px;
  border: 1px solid var(--cc-line);
  background: var(--cc-field);
}
.cc-production .cc-dir-composer:focus-within { border-color: var(--lg-accent-border); }
.cc-production .cc-dir-input {
  padding: 4px;
  border: 0;
  background: transparent;
  line-height: 1.6;
  box-shadow: none;
}
.cc-production .cc-dir-composer-foot { flex-wrap: wrap; }
.cc-production .cc-dir-composer-actions { margin-left: auto; }
.cc-script {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 9px;
  font-size: 13px;
  line-height: 1.6;
  overflow-wrap: anywhere;
}
.script-overview, .cc-script article {
  display: grid;
  gap: 8px;
  padding: 12px;
  border-radius: 12px;
  background: var(--cc-surface);
  box-shadow: var(--lg-specular), 0 5px 16px -10px rgba(15,23,42,.18);
  border: 1px solid var(--cc-line);
}
.script-overview {
  padding: 15px;
  border-radius: 14px;
  background: radial-gradient(ellipse at top right, var(--lg-accent-soft), transparent 70%), var(--cc-surface);
}
.script-line, .script-identity, .cc-script nav, .script-line .has-dot {
  display: flex;
  gap: 7px;
  align-items: center;
}
.script-line { justify-content: space-between; }
.script-identity { flex: 1; min-width: 0; flex-wrap: wrap; gap: 4px 7px; }
.script-line > strong { flex: 1; }
.script-line > .cc-tag, .script-line button { flex: none; }
.script-line button { padding: 5px 9px; font-size: 11.5px; }
.script-line button:disabled { color: var(--cc-accent); opacity: 1; background: var(--lg-accent-soft); }
.script-line .has-dot::before { color: var(--cc-accent); }
.cc-script h3 { font-weight: 700; font-size: 16px; letter-spacing: -.02em; }
.cc-script h4 { margin: 7px 2px 0; font-weight: 650; font-size: 13px; scroll-margin-top: 10px; }
.cc-script article p, .script-overview p { color: var(--cc-muted); white-space: pre-wrap; }
.script-style { padding: 10px; border-radius: 10px; background: var(--cc-recess); font-size: 12px; }
.script-style b { display: block; color: var(--cc-accent); margin-bottom: 3px; }
.cc-script nav { flex-wrap: wrap; margin: 3px 0; }
.cc-script nav button { min-height: 30px; flex: 1 0 auto; justify-content: center; }
.cc-script nav button:hover { box-shadow: inset 0 0 0 1px currentColor; }
.script-avatar {
  display: grid;
  flex: none;
  width: 32px;
  height: 32px;
  place-items: center;
  border-radius: 50%;
  color: var(--cc-violet);
  background: color-mix(in srgb, var(--cc-violet) 12%, transparent);
  font-weight: 700;
  box-shadow: var(--lg-specular);
}
.cc-script article .script-meta { color: var(--cc-ink); font-size: 12px; }
.script-detail { display: flex; align-items: baseline; gap: 10px; font-size: 12.5px; }
.script-detail b { flex: none; font-weight: 550; }
.cc-script article > button { margin-top: 4px; }
@media (max-width: 768px) {
  .cc-director-dock.cc-production { width: auto; max-height: calc(100% - 20px); }
  .cc-script nav { gap: 4px; }
  .cc-script nav button { padding-inline: 6px; }
}
@media (max-height: 640px) {
  .cc-production .cc-dir-input { max-height: 60px; }
}
.cc-dir-cast-bar {
  display: grid;
  gap: 6px;
  padding: 8px 12px;
  border-top: 1px solid var(--cc-line, rgba(148, 163, 184, 0.2));
  background: color-mix(in srgb, var(--cc-surface, rgba(255, 255, 255, 0.04)) 82%, transparent);
}
.cc-dir-cast-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.cc-dir-cast-label {
  font-size: 0.72rem;
  font-weight: 700;
  color: var(--cc-ink, inherit);
}
.cc-dir-cast-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}
.cc-dir-cast-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 8px;
  border-radius: 999px;
  border: 1px solid rgba(139, 92, 246, 0.35);
  background: rgba(139, 92, 246, 0.12);
  font-size: 0.72rem;
  color: var(--cc-ink, inherit);
}
.cc-dir-cast-chip strong {
  color: #a78bfa;
  font-weight: 700;
}
.cc-dir-cast-voice {
  padding: 0 4px;
  border-radius: 4px;
  background: rgba(20, 184, 166, 0.18);
  color: #14b8a6;
  font-size: 0.64rem;
  font-weight: 700;
}
.cc-dir-cast-remove {
  border: 0;
  background: transparent;
  color: inherit;
  opacity: 0.7;
  cursor: pointer;
  padding: 0 2px;
  font-size: 0.85rem;
  line-height: 1;
}
.cc-dir-cast-remove:hover {
  opacity: 1;
}
.cc-dir-anchor-pill.is-character {
  border-color: rgba(139, 92, 246, 0.4);
  background: rgba(139, 92, 246, 0.14);
}
.cc-dir-anchor-badge {
  display: inline-block;
  margin-right: 4px;
  padding: 0 4px;
  border-radius: 4px;
  background: rgba(139, 92, 246, 0.25);
  color: #c4b5fd;
  font-size: 0.64rem;
  font-weight: 700;
}
</style>
